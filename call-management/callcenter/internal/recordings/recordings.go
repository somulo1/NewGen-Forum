// Package recordings keeps call recordings encrypted per organisation: Asterisk records the conversation, the engine hands
// the finished file here, and it is fetched, encrypted with the organisation's data key, stored, and deleted from the node.
// Only people allowed to play recordings can hear them, every play is audited, and each file is deleted at the end of the
// organisation's retention.
package recordings

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"callcenter/internal/engine/ari"
	"callcenter/internal/seal"
	"callcenter/internal/store"
)

const saveWithin = 30 * time.Minute

type Service struct {
	St  *store.Store
	KEK []byte
	Dir string
	Now func() time.Time
}

func keyContext(org uuid.UUID) string { return "recording-key:" + org.String() }

// key returns the organisation's data key, making it on first use (tx scoped to org).
func (s *Service) key(ctx context.Context, tx pgx.Tx, org uuid.UUID) ([]byte, error) {
	var sealed []byte
	err := tx.QueryRow(ctx, `select dek_enc from cc.org_keys where org_id = $1`, org).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		dek := make([]byte, 32)
		if _, err := rand.Read(dek); err != nil {
			return nil, err
		}
		if sealed, err = seal.Seal(s.KEK, dek, keyContext(org)); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `insert into cc.org_keys (org_id, dek_enc) values ($1, $2) on conflict do nothing`, org, sealed); err != nil {
			return nil, err
		}
		err = tx.QueryRow(ctx, `select dek_enc from cc.org_keys where org_id = $1`, org).Scan(&sealed)
	}
	if err != nil {
		return nil, err
	}
	return seal.Open(s.KEK, sealed, keyContext(org))
}

func (s *Service) path(org, id uuid.UUID) string {
	return filepath.Join(org.String(), id.String()[:8], id.String()+".ccr")
}

// Save is called by the engine when a recording finished on a node. It runs in the background and never blocks a call.
func (s *Service) Save(src ari.Storage, name string, org, call uuid.UUID, callStarted time.Time, part, seconds int) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), saveWithin)
		defer cancel()
		if err := s.save(ctx, src, name, org, call, callStarted, part, seconds); err != nil {
			slog.Error("recordings: not saved (kept on the node)", "recording", name, "err", err)
			return
		}
		if err := src.DeleteStored(ctx, name); err != nil {
			slog.Warn("recordings: node copy not deleted", "recording", name, "err", err)
		}
	}()
}

func (s *Service) save(ctx context.Context, src ari.Storage, name string, org, call uuid.UUID, callStarted time.Time, part, seconds int) error {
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
		_, err := tx.Exec(ctx, `insert into cc.recordings (id, org_id, call_id, call_started, part, duration_ms, bytes, path, expires_at)
			values ($1, $2, $3, $4, $5, $6, $7, $8, $9) on conflict (call_id, part) do nothing`,
			id, org, call, callStarted, part, seconds*1000, size, rel, s.Now().AddDate(0, 0, days))
		return err
	})
	if err != nil {
		_ = os.Remove(full)
	}
	return err
}

// write fetches the node's file straight into the encrypting writer (the audio never touches disk in the clear).
func (s *Service) write(ctx context.Context, src ari.Storage, name, full string, key []byte, id uuid.UUID) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".part-*")
	if err != nil {
		return 0, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	w, err := NewWriter(tmp, key, id[:])
	if err != nil {
		return 0, err
	}
	if err := src.Stored(ctx, name, w); err != nil {
		return 0, err
	}
	if err := w.Close(); err != nil {
		return 0, err
	}
	if err := tmp.Sync(); err != nil {
		return 0, err
	}
	info, err := tmp.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), os.Rename(tmp.Name(), full)
}

// open decrypts a stored recording with its organisation's key.
func (s *Service) open(rel string, key []byte, id uuid.UUID) (*Reader, *os.File, error) {
	f, err := os.Open(filepath.Join(s.Dir, rel))
	if err != nil {
		return nil, nil, err
	}
	r, err := NewReader(f, key, id[:])
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return r, f, nil
}

// Purge deletes recordings and voicemail past their organisation's retention (all organisations: owner connection).
func (s *Service) Purge(ctx context.Context) (int, error) {
	rows, err := s.St.Owner.Query(ctx, `with rec as (delete from cc.recordings where id in
		(select id from cc.recordings where expires_at < now() limit 1000) returning path),
		vm as (delete from cc.voicemails where id in (select id from cc.voicemails where expires_at < now() limit 1000) returning path)
		select path from rec union all select path from vm`)
	if err != nil {
		return 0, err
	}
	paths, err := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, p := range paths {
		if rerr := os.Remove(filepath.Join(s.Dir, p)); rerr != nil && !os.IsNotExist(rerr) {
			err = errors.Join(err, fmt.Errorf("remove %s: %w", p, rerr))
		}
	}
	return len(paths), err
}

// PurgeLoop runs Purge every hour until ctx ends.
func (s *Service) PurgeLoop(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if n, err := s.Purge(ctx); err != nil {
			slog.Warn("recordings: purge", "deleted", n, "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
