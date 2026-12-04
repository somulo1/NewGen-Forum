package recordings

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"callcenter/internal/audit"
	"callcenter/internal/auth"
	"callcenter/internal/engine/ari"
	"callcenter/internal/httpx"
)

// Voicemail is a message a caller left after the tone. Its audio is encrypted with the organisation's key like a recording,
// and kept for the organisation's recording retention.
type Voicemail struct {
	ID         uuid.UUID  `json:"id"`
	Call       uuid.UUID  `json:"call_id"`
	Box        string     `json:"box"`
	Queue      *uuid.UUID `json:"queue_id"`
	From       string     `json:"from"`
	DurationMs int        `json:"duration_ms"`
	HeardAt    *time.Time `json:"heard_at"`
	CreatedAt  time.Time  `json:"created_at"`
	path       string
}

const vmCols = `id, call_id, box, queue_id, from_e164, duration_ms, heard_at, created_at, path`

func scanVM(r pgx.Row) (Voicemail, error) {
	var v Voicemail
	return v, r.Scan(&v.ID, &v.Call, &v.Box, &v.Queue, &v.From, &v.DurationMs, &v.HeardAt, &v.CreatedAt, &v.path)
}

// SaveVoicemail stores a finished message from the node at once (in the background, never blocking the call) and then
// deletes the node's copy. done, when given, runs after the message is safely stored.
func (s *Service) SaveVoicemail(src ari.Storage, name string, v Voicemail, org uuid.UUID, done func(error)) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), saveWithin)
		defer cancel()
		err := s.saveVoicemail(ctx, src, name, v, org)
		if err != nil {
			slog.Error("voicemail: not saved (kept on the node)", "recording", name, "err", err)
		} else if derr := src.DeleteStored(ctx, name); derr != nil {
			slog.Warn("voicemail: node copy not deleted", "recording", name, "err", derr)
		}
		if done != nil {
			done(err)
		}
	}()
}

func (s *Service) saveVoicemail(ctx context.Context, src ari.Storage, name string, v Voicemail, org uuid.UUID) error {
	id := uuid.Must(uuid.NewV7())
	rel := s.path(org, id)
	full := filepath.Join(s.Dir, rel)
	var days int
	var key []byte
	err := s.St.WithOrg(ctx, org, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `select recording_days from cc.orgs where org_id = $1`, org).Scan(&days); err != nil {
			return err
		}
		var err error
		key, err = s.key(ctx, tx, org)
		return err
	})
	if err != nil {
		return err
	}
	size, err := s.write(ctx, src, name, full, key, id)
	if err != nil {
		return err
	}
	err = s.St.WithOrg(ctx, org, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `insert into cc.voicemails (id, org_id, call_id, box, queue_id, from_e164, duration_ms, bytes, path, expires_at)
			values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) on conflict (call_id) do nothing`,
			id, org, v.Call, v.Box, v.Queue, v.From, v.DurationMs, size, rel, s.Now().AddDate(0, 0, days))
		return err
	})
	if err != nil {
		_ = os.Remove(full)
	}
	return err
}

// VoicemailRoutes are for agents (calls.use), under /v1/voicemail.
func (s *Service) VoicemailRoutes(r chi.Router) {
	r.Get("/", httpx.Wrap(s.listVoicemail))
	r.Get("/{id}/audio", httpx.Wrap(s.playVoicemail))
	r.Post("/{id}/heard", httpx.Wrap(s.heardVoicemail))
	r.Delete("/{id}", httpx.Wrap(s.removeVoicemail))
}

func (s *Service) listVoicemail(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	return s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `select `+vmCols+` from cc.voicemails order by created_at desc limit 500`)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Voicemail, error) { return scanVM(r) })
		if err == nil {
			httpx.JSON(w, 200, map[string]any{"voicemail": list})
		}
		return err
	})
}

// findVM loads one message (and its organisation's key to play it); every play is audited.
func (s *Service) findVM(r *http.Request, p *auth.Principal, action string) (Voicemail, []byte, error) {
	var v Voicemail
	var key []byte
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return v, nil, httpx.NotFound("Voicemail")
	}
	err = s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		v, err = scanVM(tx.QueryRow(r.Context(), `select `+vmCols+` from cc.voicemails where id = $1`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("Voicemail")
		}
		if err != nil {
			return err
		}
		if action == "voicemail.play" {
			if key, err = s.key(r.Context(), tx, p.Org); err != nil {
				return err
			}
		}
		return audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: action, Target: id.String(),
			Details: map[string]any{"call": v.Call}})
	})
	return v, key, err
}

func (s *Service) playVoicemail(w http.ResponseWriter, r *http.Request) error {
	v, key, err := s.findVM(r, auth.From(r.Context()), "voicemail.play")
	if err != nil {
		return err
	}
	rd, f, err := s.open(v.path, key, v.ID)
	if err != nil {
		return err
	}
	defer f.Close()
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Cache-Control", "no-store")
	if _, err := io.Copy(w, rd); err != nil {
		slog.Warn("voicemail: play interrupted", "voicemail", v.ID, "err", err)
	}
	return nil
}

func (s *Service) heardVoicemail(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	v, _, err := s.findVM(r, p, "voicemail.heard")
	if err != nil {
		return err
	}
	err = s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `update cc.voicemails set heard_at = coalesce(heard_at, now()) where id = $1`, v.ID)
		return err
	})
	if err == nil {
		w.WriteHeader(204)
	}
	return err
}

func (s *Service) removeVoicemail(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	v, _, err := s.findVM(r, p, "voicemail.delete")
	if err != nil {
		return err
	}
	err = s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `delete from cc.voicemails where id = $1`, v.ID)
		return err
	})
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(s.Dir, v.path)); err != nil && !os.IsNotExist(err) {
		slog.Warn("voicemail: file not removed", "voicemail", v.ID, "err", err)
	}
	w.WriteHeader(204)
	return nil
}
