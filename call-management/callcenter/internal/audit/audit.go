// Package audit writes the tamper-evident log: each entry carries the hash of the organisation's previous entry, so a
// removed or edited row breaks the chain. The application role can insert but never update or delete.
package audit

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type Entry struct {
	Org     uuid.UUID
	Actor   string // "person:<id>", "system", "operator"
	Action  string
	Target  string
	Details map[string]any
}

// Write appends e inside tx (which must be scoped to e.Org).
func Write(ctx context.Context, tx pgx.Tx, e Entry) error {
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended('cc-audit:' || $1, 0))`, e.Org.String()); err != nil {
		return err
	}
	var prev []byte
	err := tx.QueryRow(ctx, `select hash from cc.audit_events where org_id = $1 order by id desc limit 1`, e.Org).Scan(&prev)
	if err != nil && err != pgx.ErrNoRows {
		return err
	}
	details, err := json.Marshal(e.Details)
	if err != nil {
		return err
	}
	at := time.Now().UTC().Truncate(time.Microsecond)
	h := Hash(prev, e.Org, at, e.Actor, e.Action, e.Target, details)
	_, err = tx.Exec(ctx, `insert into cc.audit_events (org_id, at, actor, action, target, details, prev_hash, hash)
		values ($1, $2, $3, $4, $5, $6, $7, $8)`, e.Org, at, e.Actor, e.Action, e.Target, details, prev, h)
	return err
}

// Hash is the chain link; the daily checker recomputes it for every row.
func Hash(prev []byte, org uuid.UUID, at time.Time, actor, action, target string, details []byte) []byte {
	h := sha256.New()
	for _, part := range [][]byte{prev, org[:], []byte(at.Format(time.RFC3339Nano)), []byte(actor), []byte(action), []byte(target), details} {
		var n [4]byte
		l := len(part)
		n[0], n[1], n[2], n[3] = byte(l>>24), byte(l>>16), byte(l>>8), byte(l)
		h.Write(n[:])
		h.Write(part)
	}
	return h.Sum(nil)
}

func Person(id uuid.UUID) string { return "person:" + id.String() }
