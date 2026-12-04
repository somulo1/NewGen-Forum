package routing

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"callcenter/internal/presence"
	"callcenter/internal/store"
)

// Route is what a number does: play a phone menu, ring a set of extensions together, or hand the caller to a queue; when
// closed, play a message or ring other extensions. A number with no route plays the organisation's main menu.
type Route struct {
	Type    string      `json:"type"` // "menu", "extensions", "queue" or "none"
	Targets []uuid.UUID `json:"targets,omitempty"`
	Queue   *uuid.UUID  `json:"queue_id,omitempty"`
	Menu    *uuid.UUID  `json:"menu_id,omitempty"` // "menu": this menu (none: the main menu)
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
		r.Targets, r.Closed, r.Queue, r.Menu = nil, nil, nil, nil
		return nil
	case "menu":
		r.Targets, r.Queue = nil, nil
	case "queue":
		if r.Queue == nil {
			return errors.New("choose the queue callers wait in")
		}
		r.Targets, r.Menu = nil, nil
	case "extensions":
		r.Queue, r.Menu = nil, nil
		if len(r.Targets) == 0 || len(r.Targets) > maxTargets {
			return errors.New("choose 1 to 50 extensions to ring")
		}
	default:
		return errors.New("a route plays a menu, rings extensions, uses a queue, or does nothing")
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
	Ring    []Target // empty (and no Queue): play the message and hang up
	RingSec int
	Closed  bool
	Queue   *Queue // the caller waits in this queue instead of ringing Ring
	Checked bool   // the call verified the number (it came through the organisation's own trunk): thank the caller and hang up
	Menu    bool   // play a phone menu (MenuID, or the main menu when nil) instead of ringing
	MenuID  *uuid.UUID
}

type Router struct {
	St       *store.Store
	Presence *presence.Store
	Now      func() time.Time
}

var ErrUnknownNumber = errors.New("routing: number not in service")

// OrgTrunk says an Asterisk endpoint is one of the organisations' own trunks.
func OrgTrunk(endpoint string) bool { return strings.HasPrefix(endpoint, "org-") }

// Decide reads the number's route and returns whom to ring now. via is the Asterisk endpoint the call came in on: a number
// on an organisation's own trunk is only reached through that trunk, and platform numbers never through an organisation's.
func (rt *Router) Decide(ctx context.Context, did, via string) (*Decision, error) {
	var org, didID uuid.UUID
	var hoursID *uuid.UUID
	var raw []byte
	var slug, tz, status, trunk string
	var own, verified, checking bool
	err := rt.St.App.QueryRow(ctx, `select org_id, did_id, route, hours_id, slug, timezone, status, trunk, own_trunk, verified, checking
		from cc.route_for_did($1)`, did).Scan(&org, &didID, &raw, &hoursID, &slug, &tz, &status, &trunk, &own, &verified, &checking)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (status != "active" || own && via != trunk || !own && OrgTrunk(via))) {
		return nil, ErrUnknownNumber
	}
	if err != nil {
		return nil, err
	}
	if !verified {
		if !checking || !own {
			return nil, ErrUnknownNumber
		}
		_, err := rt.St.App.Exec(ctx, `select cc.verify_number($1)`, didID)
		return &Decision{Org: org, Slug: slug, DID: did, Checked: true}, err
	}
	var rt0 Route
	if err := json.Unmarshal(raw, &rt0); err != nil {
		return nil, ErrUnknownNumber
	}
	d := &Decision{Org: org, Slug: slug, DID: did, RingSec: rt0.RingSec, Menu: rt0.Type == "menu", MenuID: rt0.Menu}
	if rt0.Type == "none" {
		var hasMenu bool
		if err := rt.St.WithOrg(ctx, org, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `select exists (select 1 from cc.menus where main)`).Scan(&hasMenu)
		}); err != nil || !hasMenu {
			return nil, ErrUnknownNumber
		}
		d.Menu = true
	}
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
				d.Closed, d.Menu = true, false
				targets, rt0.Queue = nil, nil
				if rt0.Closed != nil && rt0.Closed.Action == "extensions" {
					targets = rt0.Closed.Targets
				}
			}
		}
		if d.Menu {
			return nil
		}
		if rt0.Queue != nil {
			q, err := loadQueue(ctx, tx, *rt0.Queue)
			d.Queue = q
			return err
		}
		all, err := targetsOf(ctx, tx, `id = any($1)`, targets)
		for _, t := range all {
			if rt.Presence.Ready(ctx, org, t.Extension) {
				d.Ring = append(d.Ring, t)
			}
		}
		return err
	})
	return d, err
}

// Queue loads one of the organisation's queues with its members (a key of the phone menu leads there).
func (rt *Router) Queue(ctx context.Context, org, id uuid.UUID) (*Queue, error) {
	var q *Queue
	err := rt.St.WithOrg(ctx, org, func(tx pgx.Tx) error {
		var err error
		q, err = loadQueue(ctx, tx, id)
		return err
	})
	return q, err
}

// Targets loads the organisation's active extensions among ids.
func (rt *Router) Targets(ctx context.Context, org uuid.UUID, ids []uuid.UUID) ([]Target, error) {
	var out []Target
	err := rt.St.WithOrg(ctx, org, func(tx pgx.Tx) error {
		var err error
		out, err = targetsOf(ctx, tx, `id = any($1)`, ids)
		return err
	})
	return out, err
}

// ByNumber finds the organisation's active extension with that number (nil when there is none).
func (rt *Router) ByNumber(ctx context.Context, org uuid.UUID, number string) (*Target, error) {
	var out []Target
	err := rt.St.WithOrg(ctx, org, func(tx pgx.Tx) error {
		var err error
		out, err = targetsOf(ctx, tx, `number = $1`, number)
		return err
	})
	if err != nil || len(out) == 0 {
		return nil, err
	}
	return &out[0], nil
}

func targetsOf(ctx context.Context, tx pgx.Tx, where string, arg any) ([]Target, error) {
	rows, err := tx.Query(ctx, `select id, number, person_id from cc.extensions where active and `+where+` order by number`, arg)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Target, error) {
		var t Target
		return t, r.Scan(&t.Extension, &t.Number, &t.Person)
	})
}
