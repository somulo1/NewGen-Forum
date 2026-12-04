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
)

// AdminRoutes are for people with calls.routing.manage.
func (rt *Router) AdminRoutes(r chi.Router) {
	r.Get("/numbers", httpx.Wrap(rt.listNumbers))
	r.Put("/numbers/{id}", httpx.Wrap(rt.putNumber))
	r.Get("/hours", httpx.Wrap(rt.listHours))
	r.Post("/hours", httpx.Wrap(rt.saveHours))
	r.Put("/hours/{id}", httpx.Wrap(rt.saveHours))
	r.Delete("/hours/{id}", httpx.Wrap(rt.deleteHours))
	r.Get("/queues", httpx.Wrap(rt.listQueues))
	r.Post("/queues", httpx.Wrap(rt.saveQueue))
	r.Put("/queues/{id}", httpx.Wrap(rt.saveQueue))
	r.Delete("/queues/{id}", httpx.Wrap(rt.deleteQueue))
}

type number struct {
	ID    uuid.UUID  `json:"id"`
	E164  string     `json:"e164"`
	Label string     `json:"label"`
	Route Route      `json:"route"`
	Hours *uuid.UUID `json:"hours_id"`
}

func (rt *Router) listNumbers(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	return rt.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `select id, e164, label, route, hours_id from cc.dids order by e164`)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (number, error) {
			var n number
			return n, r.Scan(&n.ID, &n.E164, &n.Label, &n.Route, &n.Hours)
		})
		if err == nil {
			httpx.JSON(w, 200, map[string]any{"numbers": list})
		}
		return err
	})
}

type numberIn struct {
	Label string     `json:"label"`
	Route Route      `json:"route"`
	Hours *uuid.UUID `json:"hours_id"`
}

func (rt *Router) putNumber(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return httpx.NotFound("Number")
	}
	var in numberIn
	if err := httpx.Decode(r, &in, 8<<10); err != nil {
		return err
	}
	in.Label = strings.TrimSpace(in.Label)
	if len(in.Label) > 80 {
		return httpx.Bad("The label is up to 80 characters.")
	}
	if err := in.Route.Validate(); err != nil {
		return httpx.Bad(err.Error())
	}
	return rt.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		if err := ownExtensions(r.Context(), tx, in.Route.all()); err != nil {
			return err
		}
		if err := owns(r.Context(), tx, "hours", in.Hours, "Those opening hours do not exist."); err != nil {
			return err
		}
		if err := owns(r.Context(), tx, "queues", in.Route.Queue, "That queue does not exist."); err != nil {
			return err
		}
		if err := owns(r.Context(), tx, "menus", in.Route.Menu, "That menu does not exist."); err != nil {
			return err
		}
		tag, err := tx.Exec(r.Context(), `update cc.dids set label = $2, route = $3, hours_id = $4 where id = $1`, id, in.Label, in.Route, in.Hours)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound("Number")
		}
		if err := audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "number.route", Target: id.String(),
			Details: map[string]any{"route": in.Route, "hours": in.Hours}}); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	})
}

type hoursRow struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Hours
}

func (rt *Router) listHours(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	return rt.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `select id, name, weekly, holidays from cc.hours order by name`)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (hoursRow, error) {
			var h hoursRow
			return h, r.Scan(&h.ID, &h.Name, &h.Weekly, &h.Holidays)
		})
		if err == nil {
			httpx.JSON(w, 200, map[string]any{"hours": list})
		}
		return err
	})
}

func (rt *Router) saveHours(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	var in hoursRow
	if err := httpx.Decode(r, &in, 32<<10); err != nil {
		return err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		return httpx.Bad("Give the opening hours a name of up to 80 characters.")
	}
	if in.Weekly == nil {
		in.Weekly = map[string][][2]string{}
	}
	if in.Holidays == nil {
		in.Holidays = []string{}
	}
	if err := in.Validate(); err != nil {
		return httpx.Bad(err.Error())
	}
	return rt.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		var err error
		if idParam := chi.URLParam(r, "id"); idParam == "" {
			err = tx.QueryRow(r.Context(), `insert into cc.hours (org_id, name, weekly, holidays) values ($1, $2, $3, $4) returning id`,
				p.Org, in.Name, in.Weekly, in.Holidays).Scan(&in.ID)
		} else if in.ID, err = uuid.Parse(idParam); err == nil {
			err = tx.QueryRow(r.Context(), `update cc.hours set name = $2, weekly = $3, holidays = $4 where id = $1 returning id`,
				in.ID, in.Name, in.Weekly, in.Holidays).Scan(&in.ID)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("Opening hours")
		}
		if err != nil {
			return err
		}
		if err := audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "hours.save", Target: in.ID.String()}); err != nil {
			return err
		}
		httpx.JSON(w, 200, in)
		return nil
	})
}

func (rt *Router) deleteHours(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return httpx.NotFound("Opening hours")
	}
	return rt.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `delete from cc.hours where id = $1`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound("Opening hours")
		}
		if err := audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "hours.delete", Target: id.String()}); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	})
}

func unique(ids []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]bool, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// ownExtensions fails unless every id is an extension of the organisation in tx.
func ownExtensions(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) error {
	ids = unique(ids)
	var n int
	if err := tx.QueryRow(ctx, `select count(*) from cc.extensions where id = any($1)`, ids).Scan(&n); err != nil {
		return err
	}
	if n != len(ids) {
		return httpx.Bad("Some of those extensions are not in your organisation.")
	}
	return nil
}

// owns fails with msg unless a row with id exists in table (visible to the organisation in tx).
func owns(ctx context.Context, tx pgx.Tx, table string, id *uuid.UUID, msg string) error {
	if id == nil {
		return nil
	}
	var ok bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from cc.`+table+` where id = $1)`, *id).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return httpx.Bad(msg)
	}
	return nil
}
