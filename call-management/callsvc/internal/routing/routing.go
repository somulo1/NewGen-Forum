package routing

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"callsvc/internal/presence"
	"callsvc/internal/store"
)

// Route is what a number does. Phase 1: ring a set of extensions together, with a different set or a message when closed.
type Route struct {
	Type    string      `json:"type"` // "extensions" or "none"
	Targets []uuid.UUID `json:"targets,omitempty"`
	RingSec int         `json:"ring_sec,omitempty"`
	Closed  *Closed     `json:"closed,omitempty"`
}

type Closed struct {
	Action  string      `json:"action"` // "message" or "extensions"
	Targets []uuid.UUID `json:"targets,omitempty"`
}

const (
	defaultRing = 25
	maxTargets  = 50
)

func (r *Route) Validate() error {
	switch r.Type {
	case "none":
		r.Targets, r.Closed = nil, nil
		return nil
	case "extensions":
	default:
		return errors.New("a route rings extensions or does nothing")
	}
	if len(r.Targets) == 0 || len(r.Targets) > maxTargets {
		return errors.New("choose 1 to 50 extensions to ring")
	}
	if r.RingSec == 0 {
		r.RingSec = defaultRing
	}
	if r.RingSec < 5 || r.RingSec > 120 {
		return errors.New("ring time is 5 to 120 seconds")
	}
	if c := r.Closed; c != nil {
		if c.Action != "message" && c.Action != "extensions" {
			return errors.New("when closed, play a message or ring other extensions")
		}
		if c.Action == "extensions" && (len(c.Targets) == 0 || len(c.Targets) > maxTargets) {
			return errors.New("choose 1 to 50 extensions to ring when closed")
		}
	}
	return nil
}

func (r *Route) all() []uuid.UUID {
	out := append([]uuid.UUID{}, r.Targets...)
	if r.Closed != nil {
		out = append(out, r.Closed.Targets...)
	}
	return out
}

// Target is one extension to ring.
type Target struct {
	Extension uuid.UUID
	Number    string
	Person    *uuid.UUID
}

// Decision is what to do with one inbound call.
type Decision struct {
	Org     uuid.UUID
	Slug    string
	DID     string
	Ring    []Target // empty: play the message and hang up
	RingSec int
	Closed  bool
}

type Router struct {
	St       *store.Store
	Presence *presence.Store
	Now      func() time.Time
}

var ErrUnknownNumber = errors.New("routing: number not in service")

// Decide reads the number's route and returns whom to ring now.
func (rt *Router) Decide(ctx context.Context, did string) (*Decision, error) {
	var org, didID uuid.UUID
	var hoursID *uuid.UUID
	var raw []byte
	var slug, tz, status string
	err := rt.St.App.QueryRow(ctx, `select org_id, did_id, route, hours_id, slug, timezone, status from cc.route_for_did($1)`, did).
		Scan(&org, &didID, &raw, &hoursID, &slug, &tz, &status)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && status != "active") {
		return nil, ErrUnknownNumber
	}
	if err != nil {
		return nil, err
	}
	var rt0 Route
	if err := json.Unmarshal(raw, &rt0); err != nil || rt0.Type != "extensions" {
		return nil, ErrUnknownNumber
	}
	d := &Decision{Org: org, Slug: slug, DID: did, RingSec: rt0.RingSec}
	targets := rt0.Targets
	err = rt.St.WithOrg(ctx, org, func(tx pgx.Tx) error {
		if hoursID != nil {
			var h Hours
			if err := tx.QueryRow(ctx, `select jsonb_build_object('weekly', weekly, 'holidays', holidays) from cc.hours where id = $1`, *hoursID).Scan(&h); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			loc, lerr := time.LoadLocation(tz)
			if lerr != nil {
				loc = time.UTC
			}
			if !h.Open(rt.Now(), loc) {
				d.Closed = true
				targets = nil
				if rt0.Closed != nil && rt0.Closed.Action == "extensions" {
					targets = rt0.Closed.Targets
				}
			}
		}
		rows, err := tx.Query(ctx, `select id, number, person_id from cc.extensions where id = any($1) and active order by number`, targets)
		if err != nil {
			return err
		}
		all, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Target, error) {
			var t Target
			return t, r.Scan(&t.Extension, &t.Number, &t.Person)
		})
		for _, t := range all {
			if s := rt.Presence.Get(ctx, org, t.Extension); s == "available" {
				d.Ring = append(d.Ring, t)
			}
		}
		return err
	})
	return d, err
}
