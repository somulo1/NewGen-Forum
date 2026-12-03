package routing

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"callcenter/internal/audit"
	"callcenter/internal/auth"
	"callcenter/internal/httpx"
	"callcenter/internal/store"
)

// Queue is a waiting line: callers hear music until one of its agents is ready, and leave by overflow after MaxWait.
type Queue struct {
	ID         uuid.UUID   `json:"id"`
	Name       string      `json:"name"`
	Strategy   string      `json:"strategy"` // ring_all | longest_idle | round_robin
	RingSec    int         `json:"ring_sec"`
	MaxWaitSec int         `json:"max_wait_sec"`
	WrapSec    int         `json:"wrap_sec"`
	MaxCallers int         `json:"max_callers"`
	Overflow   Closed      `json:"overflow"`
	MemberIDs  []uuid.UUID `json:"members"`
	Members    []Target    `json:"-"`
}

const queueCols = `id, name, strategy, ring_sec, max_wait_sec, wrap_sec, max_callers, overflow,
	coalesce((select array_agg(m.extension_id) from cc.queue_members m where m.queue_id = q.id), '{}')`

func scanQueue(r pgx.Row) (*Queue, error) {
	q := &Queue{}
	return q, r.Scan(&q.ID, &q.Name, &q.Strategy, &q.RingSec, &q.MaxWaitSec, &q.WrapSec, &q.MaxCallers, &q.Overflow, &q.MemberIDs)
}

// loadQueue reads a queue with its active members, for the engine.
func loadQueue(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*Queue, error) {
	q, err := scanQueue(tx.QueryRow(ctx, `select `+queueCols+` from cc.queues q where id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUnknownNumber
	}
	if err != nil {
		return nil, err
	}
	q.Members, err = targetsOf(ctx, tx, `id in (select extension_id from cc.queue_members where queue_id = $1)`, id)
	return q, err
}

func (q *Queue) validate() error {
	q.Name = strings.TrimSpace(q.Name)
	switch {
	case q.Name == "" || len(q.Name) > 80:
		return errors.New("the queue name is 1 to 80 characters")
	case q.Strategy != "ring_all" && q.Strategy != "longest_idle" && q.Strategy != "round_robin":
		return errors.New("ring all agents, the longest idle first, or in turn")
	case q.RingSec < 5 || q.RingSec > 120:
		return errors.New("ring time is 5 to 120 seconds")
	case q.MaxWaitSec < 10 || q.MaxWaitSec > 3600:
		return errors.New("the longest wait is 10 seconds to an hour")
	case q.WrapSec < 0 || q.WrapSec > 600:
		return errors.New("wrap-up time is 0 to 600 seconds")
	case q.MaxCallers < 1 || q.MaxCallers > 10000:
		return errors.New("1 to 10000 callers may wait")
	case len(q.MemberIDs) > 500:
		return errors.New("a queue has up to 500 agents")
	}
	o := &q.Overflow
	if o.Action == "" {
		o.Action = "message"
	}
	if o.Action != "message" && o.Action != "extensions" || o.Action == "extensions" && (len(o.Targets) == 0 || len(o.Targets) > maxTargets) {
		return errors.New("after the longest wait, play a message or ring 1 to 50 extensions")
	}
	return nil
}

func (rt *Router) listQueues(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	return rt.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `select `+queueCols+` from cc.queues q order by name`)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Queue, error) { q, err := scanQueue(r); return *q, err })
		if err == nil {
			httpx.JSON(w, 200, map[string]any{"queues": list})
		}
		return err
	})
}

func (rt *Router) saveQueue(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	q := Queue{Strategy: "longest_idle", RingSec: 20, MaxWaitSec: 300, WrapSec: 10, MaxCallers: 50}
	if err := httpx.Decode(r, &q, 32<<10); err != nil {
		return err
	}
	if err := q.validate(); err != nil {
		return httpx.Bad(err.Error())
	}
	q.MemberIDs = unique(q.MemberIDs)
	if s := chi.URLParam(r, "id"); s != "" {
		var err error
		if q.ID, err = uuid.Parse(s); err != nil {
			return httpx.NotFound("Queue")
		}
	}
	return rt.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		if err := ownExtensions(r.Context(), tx, append(append([]uuid.UUID{}, q.MemberIDs...), q.Overflow.Targets...)); err != nil {
			return err
		}
		args := []any{q.Name, q.Strategy, q.RingSec, q.MaxWaitSec, q.WrapSec, q.MaxCallers, q.Overflow, p.Org}
		sql := `insert into cc.queues (name, strategy, ring_sec, max_wait_sec, wrap_sec, max_callers, overflow, org_id)
			values ($1, $2, $3, $4, $5, $6, $7, $8) returning id`
		if q.ID != uuid.Nil {
			sql = `update cc.queues set name = $1, strategy = $2, ring_sec = $3, max_wait_sec = $4, wrap_sec = $5, max_callers = $6,
				overflow = $7 where org_id = $8 and id = $9 returning id`
			args = append(args, q.ID)
		}
		err := tx.QueryRow(r.Context(), sql, args...).Scan(&q.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("Queue")
		}
		if err != nil {
			return store.Taken(err, "Another queue already has that name.")
		}
		if _, err := tx.Exec(r.Context(), `delete from cc.queue_members where queue_id = $1`, q.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `insert into cc.queue_members (queue_id, org_id, extension_id) select $1, $2, unnest($3::uuid[])`, q.ID, p.Org, q.MemberIDs); err != nil {
			return err
		}
		if err := audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "queue.save", Target: q.ID.String(),
			Details: map[string]any{"queue": q}}); err != nil {
			return err
		}
		httpx.JSON(w, 200, q)
		return nil
	})
}

func (rt *Router) deleteQueue(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return httpx.NotFound("Queue")
	}
	return rt.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		var used bool
		if err := tx.QueryRow(r.Context(), `select exists (select 1 from cc.dids where route->>'queue_id' = $1::text)`, id).Scan(&used); err != nil {
			return err
		}
		if used {
			return httpx.Err(409, "in_use", "A number still sends callers to this queue. Change its route first.")
		}
		tag, err := tx.Exec(r.Context(), `delete from cc.queues where id = $1`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound("Queue")
		}
		if err := audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "queue.delete", Target: id.String()}); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	})
}
