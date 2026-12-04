// Package calls keeps the record of every call: one row per call, with its timeline in call_events, written as the
// engine reports each step and pushed live to the screens allowed to see it.
package calls

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"callcenter/internal/store"
)

const (
	Dialling   = "dialling" // approved; waiting for the device's INVITE
	Ringing    = "ringing"
	Talking    = "talking"
	Ended      = "ended"
	connecting = "connecting"
)

type Call struct {
	ID         uuid.UUID  `json:"id"`
	Org        uuid.UUID  `json:"-"`
	StartedAt  time.Time  `json:"started_at"`
	Direction  string     `json:"direction"`
	From       string     `json:"from"`
	To         string     `json:"to"`
	DID        string     `json:"did"`
	CallerID   string     `json:"caller_id"`
	Trunk      *uuid.UUID `json:"-"`
	Extension  *uuid.UUID `json:"extension_id"`
	Person     *uuid.UUID `json:"person_id"`
	Device     *uuid.UUID `json:"-"`
	Status     string     `json:"status"`
	Result     string     `json:"result"`
	AnsweredAt *time.Time `json:"answered_at"`
	EndedAt    *time.Time `json:"ended_at"`
	RingMs     int        `json:"ring_ms"`
	TalkMs     int        `json:"talk_ms"`
	HungUpBy   string     `json:"hung_up_by"`
	Node       string     `json:"-"`
	Journey    []string   `json:"journey"`        // the caller's way through the phone menus, step by step
	Held       bool       `json:"held,omitempty"` // live only: the other side is on hold
}

const cols = `id, org_id, started_at, direction, from_e164, to_e164, did, caller_id, trunk_id, extension_id, person_id,
	device_id, status, result, answered_at, ended_at, ring_ms, talk_ms, hung_up_by, engine_node, journey`

func scan(r pgx.Row) (*Call, error) {
	c := &Call{}
	return c, r.Scan(&c.ID, &c.Org, &c.StartedAt, &c.Direction, &c.From, &c.To, &c.DID, &c.CallerID, &c.Trunk, &c.Extension,
		&c.Person, &c.Device, &c.Status, &c.Result, &c.AnsweredAt, &c.EndedAt, &c.RingMs, &c.TalkMs, &c.HungUpBy, &c.Node, &c.Journey)
}

// steps is the journey as stored (never null).
func (c *Call) steps() []string {
	if c.Journey == nil {
		return []string{}
	}
	return c.Journey
}

type Publisher interface {
	Publish(ctx context.Context, org uuid.UUID, person *uuid.UUID, typ string, data any)
}

type Store struct {
	St   *store.Store
	Live Publisher
}

// Insert stores a new call (inside tx, scoped to c.Org).
func Insert(ctx context.Context, tx pgx.Tx, c *Call) error {
	if c.ID == uuid.Nil {
		c.ID = uuid.Must(uuid.NewV7())
	}
	if c.StartedAt.IsZero() {
		c.StartedAt = time.Now().UTC()
	}
	_, err := tx.Exec(ctx, `insert into cc.calls (`+cols+`) values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)`,
		c.ID, c.Org, c.StartedAt, c.Direction, c.From, c.To, c.DID, c.CallerID, c.Trunk, c.Extension, c.Person, c.Device,
		c.Status, c.Result, c.AnsweredAt, c.EndedAt, c.RingMs, c.TalkMs, c.HungUpBy, c.Node, c.steps())
	return err
}

// Create stores a call the engine just received and tells the screens.
func (s *Store) Create(ctx context.Context, c *Call) error {
	err := s.St.WithOrg(ctx, c.Org, func(tx pgx.Tx) error {
		if err := Insert(ctx, tx, c); err != nil {
			return err
		}
		return event(ctx, tx, c, "created", nil)
	})
	if err == nil {
		s.Live.Publish(ctx, c.Org, c.Person, "call.updated", c)
	}
	return err
}

var ErrNotApproved = errors.New("calls: outbound call not approved")

// Claim takes an approved outbound call for the device's INVITE, once; an unknown, used or stale call is refused.
func (s *Store) Claim(ctx context.Context, org, id, device uuid.UUID, node string, maxAge time.Duration) (*Call, error) {
	var c *Call
	err := s.St.WithOrg(ctx, org, func(tx pgx.Tx) error {
		var err error
		c, err = scan(tx.QueryRow(ctx, `update cc.calls set status = $4, device_id = $3, engine_node = $5
			where id = $1 and started_at > now() - make_interval(secs => $2) and status = $6 and direction = 'out'
			and (device_id is null or device_id = $3) returning `+cols, id, maxAge.Seconds(), device, connecting, node, Dialling))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotApproved
		}
		return err
	})
	return c, err
}

// Update saves the call's progress (status, result, times) and its timeline entry, then tells the screens.
func (s *Store) Update(ctx context.Context, c *Call, step string, payload map[string]any) error {
	err := s.St.WithOrg(ctx, c.Org, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `update cc.calls set status = $3, result = $4, answered_at = $5, ended_at = $6, ring_ms = $7,
			talk_ms = $8, hung_up_by = $9, trunk_id = $10, extension_id = $11, person_id = $12, engine_node = $13, journey = $14
			where id = $1 and started_at = $2`, c.ID, c.StartedAt, c.Status, c.Result, c.AnsweredAt, c.EndedAt, c.RingMs,
			c.TalkMs, c.HungUpBy, c.Trunk, c.Extension, c.Person, c.Node, c.steps()); err != nil {
			return err
		}
		return event(ctx, tx, c, step, payload)
	})
	if err == nil {
		typ := "call.updated"
		if c.Status == Ended {
			typ = "call.ended"
		}
		s.Live.Publish(ctx, c.Org, c.Person, typ, c)
	}
	return err
}

// Get reads one call; the caller checks who may see it.
func (s *Store) Get(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*Call, error) {
	c, err := scan(tx.QueryRow(ctx, `select `+cols+` from cc.calls where id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return c, err
}

func event(ctx context.Context, tx pgx.Tx, c *Call, typ string, payload map[string]any) error {
	if payload == nil {
		payload = map[string]any{}
	}
	_, err := tx.Exec(ctx, `insert into cc.call_events (org_id, call_id, type, payload) values ($1, $2, $3, $4)`, c.Org, c.ID, typ, payload)
	return err
}
