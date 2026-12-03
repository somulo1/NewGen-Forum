package recordings

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"callcenter/internal/audit"
	"callcenter/internal/auth"
	"callcenter/internal/httpx"
)

type Recording struct {
	ID          uuid.UUID `json:"id"`
	Call        uuid.UUID `json:"call_id"`
	CallStarted time.Time `json:"call_started"`
	Part        int       `json:"part"`
	DurationMs  int       `json:"duration_ms"`
	CreatedAt   time.Time `json:"created_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	path        string
}

const recCols = `id, call_id, call_started, part, duration_ms, created_at, expires_at, path`

func scan(r pgx.Row) (Recording, error) {
	var x Recording
	return x, r.Scan(&x.ID, &x.Call, &x.CallStarted, &x.Part, &x.DurationMs, &x.CreatedAt, &x.ExpiresAt, &x.path)
}

// Routes are for people allowed to play recordings (calls.recordings); deleting one also needs calls.admin.
func (s *Service) Routes(r chi.Router) {
	r.Get("/", httpx.Wrap(s.list))
	r.Get("/{id}/audio", httpx.Wrap(s.play))
	r.Delete("/{id}", httpx.Wrap(s.remove))
}

// list: newest first, optionally one call's (?call=), paged by ?before=<RFC3339>.
func (s *Service) list(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	var call *uuid.UUID
	if v := r.URL.Query().Get("call"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return httpx.Bad("call must be an id.")
		}
		call = &id
	}
	before := s.Now().Add(time.Minute)
	if v := r.URL.Query().Get("before"); v != "" {
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			return httpx.Bad("before must be a time.")
		}
		before = t
	}
	return s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `select `+recCols+` from cc.recordings where created_at < $1 and ($2::uuid is null or call_id = $2)
			order by created_at desc limit 100`, before, call)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Recording, error) { return scan(r) })
		if err == nil {
			httpx.JSON(w, 200, map[string]any{"recordings": list})
		}
		return err
	})
}

func (s *Service) find(r *http.Request, p *auth.Principal, withKey bool) (Recording, []byte, error) {
	var x Recording
	var key []byte
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return x, nil, httpx.NotFound("Recording")
	}
	err = s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		x, err = scan(tx.QueryRow(r.Context(), `select `+recCols+` from cc.recordings where id = $1`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("Recording")
		}
		if err != nil || !withKey {
			return err
		}
		if key, err = s.key(r.Context(), tx, p.Org); err != nil {
			return err
		}
		return audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "recording.play", Target: id.String(),
			Details: map[string]any{"call": x.Call}})
	})
	return x, key, err
}

// play streams the decrypted audio. Nothing is cached on the way: the person's screen fetches it with its pass.
func (s *Service) play(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	x, key, err := s.find(r, p, true)
	if err != nil {
		return err
	}
	rd, f, err := s.open(x.path, key, x.ID)
	if err != nil {
		return err
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", "audio/wav")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Disposition", "inline; filename=\"call-"+x.Call.String()[:8]+"-"+strconv.Itoa(x.Part)+".wav\"")
	if _, err := io.Copy(w, rd); err != nil {
		slog.Warn("recordings: play interrupted", "recording", x.ID, "err", err)
	}
	return nil
}

func (s *Service) remove(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	if !p.Can(auth.Admin) {
		return httpx.Forbidden()
	}
	x, _, err := s.find(r, p, false)
	if err != nil {
		return err
	}
	err = s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `delete from cc.recordings where id = $1`, x.ID); err != nil {
			return err
		}
		return audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "recording.delete", Target: x.ID.String(),
			Details: map[string]any{"call": x.Call}})
	})
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(s.Dir, x.path)); err != nil && !os.IsNotExist(err) {
		slog.Warn("recordings: file not removed", "recording", x.ID, "err", err)
	}
	w.WriteHeader(204)
	return nil
}
