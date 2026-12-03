package calls

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"callcenter/internal/auth"
	"callcenter/internal/httpx"
)

// Controller asks the engine replica that holds a call to act on it.
type Controller interface {
	Act(ctx context.Context, c *Call, by uuid.UUID, action, target string) error
}

var extNumber = regexp.MustCompile(`^[1-9][0-9]{1,5}$`)

// Routes are for anyone with calls.use; supervisors (calls.supervise) also see and act on their organisation's calls.
func (s *Store) Routes(r chi.Router, ctl Controller) {
	r.Get("/", httpx.Wrap(s.list))
	r.Get("/{id}", httpx.Wrap(s.get))
	for _, action := range []string{"hangup", "hold", "resume", "transfer"} {
		r.Post("/{id}/"+action, httpx.Wrap(func(w http.ResponseWriter, r *http.Request) error {
			p := auth.From(r.Context())
			c, err := s.visible(r, p)
			if err != nil {
				return err
			}
			if c.Status == Ended {
				return httpx.Err(409, "ended", "The call has already ended.")
			}
			if action != "hangup" && c.Status != Talking {
				return httpx.Err(409, "not_connected", "The call is not connected yet.")
			}
			var in struct {
				To string `json:"to"`
			}
			if action == "transfer" {
				if err := httpx.Decode(r, &in, 1<<10); err != nil {
					return err
				}
				if !extNumber.MatchString(in.To) {
					return httpx.Bad("Transfer to an extension number.")
				}
			}
			if err := ctl.Act(r.Context(), c, p.Person, action, in.To); err != nil {
				return err
			}
			w.WriteHeader(202)
			return nil
		}))
	}
}

func (s *Store) visible(r *http.Request, p *auth.Principal) (*Call, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return nil, httpx.NotFound("Call")
	}
	var c *Call
	err = s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		c, err = s.Get(r.Context(), tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	if c == nil || !(p.Can(auth.Supervise) || (c.Person != nil && *c.Person == p.Person)) {
		return nil, httpx.NotFound("Call")
	}
	return c, nil
}

func (s *Store) get(w http.ResponseWriter, r *http.Request) error {
	c, err := s.visible(r, auth.From(r.Context()))
	if err == nil {
		httpx.JSON(w, 200, c)
	}
	return err
}

// list pages by (started_at, id) descending: ?before=<RFC3339>&before_id=<uuid>&size=50&scope=org&dir=in|out
func (s *Store) list(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	q := r.URL.Query()
	size, _ := strconv.Atoi(q.Get("size"))
	if size <= 0 || size > 100 {
		size = 50
	}
	before := time.Now().Add(time.Minute)
	if v := q.Get("before"); v != "" {
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			return httpx.Bad("before must be a time.")
		}
		before = t
	}
	beforeID := uuid.Max
	if v := q.Get("before_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return httpx.Bad("before_id must be an id.")
		}
		beforeID = id
	}
	var person *uuid.UUID
	if q.Get("scope") != "org" || !p.Can(auth.Supervise) {
		person = &p.Person
	}
	dir := q.Get("dir")
	if dir != "" && dir != "in" && dir != "out" {
		return httpx.Bad("dir is in or out.")
	}
	return s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `select `+cols+` from cc.calls
			where (started_at, id) < ($1, $2) and ($3::uuid is null or person_id = $3) and ($4 = '' or direction = $4)
			and started_at > $1 - interval '400 days'
			order by started_at desc, id desc limit $5`, before, beforeID, person, dir, size)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Call, error) { c, err := scan(r); return *c, err })
		if err != nil {
			return err
		}
		out := map[string]any{"calls": list}
		if len(list) == size {
			last := list[len(list)-1]
			out["next"] = map[string]any{"before": last.StartedAt.Format(time.RFC3339Nano), "before_id": last.ID}
		}
		httpx.JSON(w, 200, out)
		return nil
	})
}
