package ivr

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"callcenter/internal/audit"
	"callcenter/internal/auth"
	"callcenter/internal/httpx"
	"callcenter/internal/store"
)

// AdminRoutes are for people with calls.routing.manage (mounted under /v1/routing).
func (s *Service) AdminRoutes(r chi.Router) {
	r.Get("/menus", httpx.Wrap(s.listMenus))
	r.Post("/menus", httpx.Wrap(s.saveMenu))
	r.Put("/menus/{id}", httpx.Wrap(s.saveMenu))
	r.Delete("/menus/{id}", httpx.Wrap(s.deleteMenu))
	r.Put("/prompts/{name}", httpx.Wrap(s.putPrompt))
	r.Get("/prompts/{name}/audio", httpx.Wrap(s.promptAudio))
}

type prompt struct {
	Name   string `json:"name"`
	Text   string `json:"text"`
	Voiced bool   `json:"voiced"`
}

// listMenus gives the menus and the standard prompts, seeding the standard script the first time.
func (s *Service) listMenus(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	if err := s.Seed(r.Context(), p.Org); err != nil {
		return err
	}
	return s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		menus, err := listMenus(r.Context(), tx, ``)
		if err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `select name, body, wav is not null from cc.prompts where name not like 'menu:%' order by name`)
		if err != nil {
			return err
		}
		prompts, err := pgx.CollectRows(rows, pgx.RowToStructByPos[prompt])
		if err == nil {
			httpx.JSON(w, 200, map[string]any{"menus": menus, "prompts": prompts})
		}
		return err
	})
}

func (s *Service) saveMenu(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	var m Menu
	if err := httpx.Decode(r, &m, 64<<10); err != nil {
		return err
	}
	editing := chi.URLParam(r, "id") != ""
	if editing {
		id, err := uuid.Parse(chi.URLParam(r, "id"))
		if err != nil {
			return httpx.NotFound("Menu")
		}
		m.ID = id
	} else {
		m.ID = uuid.Must(uuid.NewV7())
	}
	if err := m.Validate(); err != nil {
		return httpx.Bad(err.Error())
	}
	err := s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		if err := m.owned(r.Context(), tx); err != nil {
			return httpx.Bad(err.Error())
		}
		var err error
		if editing {
			err = tx.QueryRow(r.Context(), `update cc.menus set name = $2, timeout_sec = $3, retries = $4, options = $5 where id = $1 returning main`,
				m.ID, m.Name, m.TimeoutSec, m.Retries, m.Options).Scan(&m.Main)
		} else {
			m.Main = false
			_, err = tx.Exec(r.Context(), `insert into cc.menus (id, org_id, name, timeout_sec, retries, options) values ($1, $2, $3, $4, $5, $6)`,
				m.ID, p.Org, m.Name, m.TimeoutSec, m.Retries, m.Options)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("Menu")
		}
		if err != nil {
			return store.Taken(err, "Another menu already has that name.")
		}
		if err := putPrompt(r.Context(), tx, p.Org, m.Prompt(), m.Text); err != nil {
			return err
		}
		return audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "menu.save", Target: m.ID.String(),
			Details: map[string]any{"name": m.Name}})
	})
	if err != nil {
		return err
	}
	s.readSoon(p.Org)
	httpx.JSON(w, 200, m)
	return nil
}

// deleteMenu removes a sub-menu; keys that led to it now repeat their own menu.
func (s *Service) deleteMenu(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return httpx.NotFound("Menu")
	}
	return s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `delete from cc.menus where id = $1 and not main`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.Bad("That menu does not exist, or it is the main menu (which stays).")
		}
		if _, err := tx.Exec(r.Context(), `update cc.menus set options = (select coalesce(jsonb_agg(case when o->>'menu_id' = $1
			then jsonb_build_object('key', o->'key', 'label', o->'label', 'type', 'repeat') else o end), '[]') from jsonb_array_elements(options) o)
			where options @> jsonb_build_array(jsonb_build_object('menu_id', $1::text))`, id.String()); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `delete from cc.prompts where name = $1`, "menu:"+id.String()); err != nil {
			return err
		}
		if err := audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "menu.delete", Target: id.String()}); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	})
}

func (s *Service) putPrompt(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	name := chi.URLParam(r, "name")
	if _, ok := Standard[name]; !ok {
		return httpx.NotFound("Prompt")
	}
	var in struct {
		Text string `json:"text"`
	}
	if err := httpx.Decode(r, &in, 8<<10); err != nil {
		return err
	}
	if in.Text = strings.TrimSpace(in.Text); in.Text == "" || len(in.Text) > 2000 {
		return httpx.Bad("Write what callers hear, up to 2000 characters.")
	}
	err := s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		if err := putPrompt(r.Context(), tx, p.Org, name, in.Text); err != nil {
			return err
		}
		return audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "prompt.save", Target: name})
	})
	if err == nil {
		s.readSoon(p.Org)
		w.WriteHeader(204)
	}
	return err
}

// promptAudio lets the person editing hear exactly what callers hear.
func (s *Service) promptAudio(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	var wav []byte
	err := s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(), `select wav from cc.prompts where name = $1 and wav is not null`, chi.URLParam(r, "name")).Scan(&wav)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.Err(409, "not_voiced", "The voice has not read this yet. Try again in a few seconds.")
	}
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Cache-Control", "no-store")
	_, err = w.Write(wav)
	return err
}

// Callback is a caller who asked to be called back instead of waiting.
type Callback struct {
	ID        uuid.UUID  `json:"id"`
	Call      uuid.UUID  `json:"call_id"`
	Number    string     `json:"number"`
	Queue     string     `json:"queue"`
	Status    string     `json:"status"`
	CreatedAt time.Time  `json:"created_at"`
	DoneAt    *time.Time `json:"done_at"`
}

// CallbackRoutes are for agents (calls.use), under /v1/callbacks.
func (s *Service) CallbackRoutes(r chi.Router) {
	r.Get("/", httpx.Wrap(s.listCallbacks))
	r.Patch("/{id}", httpx.Wrap(s.markCallback))
}

func (s *Service) listCallbacks(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	return s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `select id, call_id, number, queue_name, status, created_at, done_at from cc.callbacks
			where status = 'waiting' or created_at > now() - interval '7 days' order by status = 'waiting' desc, created_at desc limit 500`)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Callback])
		if err == nil {
			httpx.JSON(w, 200, map[string]any{"callbacks": list})
		}
		return err
	})
}

func (s *Service) markCallback(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return httpx.NotFound("Call-back")
	}
	var in struct {
		Status string `json:"status"`
	}
	if err := httpx.Decode(r, &in, 1<<10); err != nil {
		return err
	}
	if in.Status != "called" && in.Status != "dropped" && in.Status != "waiting" {
		return httpx.Bad("A call-back is waiting, called or dropped.")
	}
	return s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `update cc.callbacks set status = $2, done_at = case when $2 = 'waiting' then null else now() end where id = $1`, id, in.Status)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound("Call-back")
		}
		if err := audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "callback." + in.Status, Target: id.String()}); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	})
}

// AddCallback records a caller's request to be called back (the engine, while they wait in a queue).
func (s *Service) AddCallback(ctx context.Context, org, call uuid.UUID, number string, queue *uuid.UUID) error {
	return s.St.WithOrg(ctx, org, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `insert into cc.callbacks (org_id, call_id, number, queue_id, queue_name)
			values ($1, $2, $3, $4, coalesce((select name from cc.queues where id = $4), '')) on conflict (call_id) do nothing`, org, call, number, queue)
		return err
	})
}
