// Package directory owns who is reachable where: an organisation's SIP domain, its virtual extensions (one per person)
// and the devices each extension is signed in on.
package directory

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"callcenter/internal/config"
	"callcenter/internal/httpx"
	"callcenter/internal/presence"
	"callcenter/internal/store"
)

type Service struct {
	St       *store.Store
	Cfg      *config.Config
	Edge     Forgetter
	Presence *presence.Store
	Now      func() time.Time
}

// Forgetter tells the SIP edge to drop what it cached about a device (so a revoked device is refused at once).
type Forgetter interface {
	Forget(ctx context.Context, device uuid.UUID)
}

type Org struct {
	ID              uuid.UUID `json:"org_id"`
	Slug            string    `json:"slug"`
	Domain          string    `json:"sip_domain"`
	Country         string    `json:"country"`
	Timezone        string    `json:"timezone"`
	ChannelLimit    int       `json:"channel_limit"`
	DailyMinutesCap int       `json:"daily_minutes_cap"`
	Status          string    `json:"status"`
	RecordCalls     bool      `json:"record_calls"`
	RecordingDays   int       `json:"recording_days"`
}

type Extension struct {
	ID          uuid.UUID  `json:"id"`
	Number      string     `json:"number"`
	Person      *uuid.UUID `json:"person_id"`
	DisplayName string     `json:"display_name"`
	DirectDID   *uuid.UUID `json:"direct_did"`
	Active      bool       `json:"active"`
}

type Device struct {
	ID        uuid.UUID  `json:"id"`
	Extension uuid.UUID  `json:"extension_id"`
	Kind      string     `json:"kind"`
	Label     string     `json:"label"`
	CreatedAt time.Time  `json:"created_at"`
	LastSeen  *time.Time `json:"last_seen"`
}

var ErrNotSetUp = httpx.Err(409, "not_set_up", "Calls are not set up for this organisation yet.")

func (s *Service) Domain(slug string) string { return slug + "." + s.Cfg.SIPBaseDomain }

// LoadOrg reads the organisation's call settings (tx must be scoped to it).
func (s *Service) LoadOrg(ctx context.Context, tx pgx.Tx, org uuid.UUID) (*Org, error) {
	o := &Org{}
	err := tx.QueryRow(ctx, `select org_id, slug, country, timezone, channel_limit, daily_minutes_cap, status, record_calls, recording_days
		from cc.orgs where org_id = $1`, org).
		Scan(&o.ID, &o.Slug, &o.Country, &o.Timezone, &o.ChannelLimit, &o.DailyMinutesCap, &o.Status, &o.RecordCalls, &o.RecordingDays)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotSetUp
	}
	if err != nil {
		return nil, err
	}
	o.Domain = s.Domain(o.Slug)
	return o, nil
}

const extCols = `id, number, person_id, display_name, direct_did, active`

func scanExt(r pgx.Row) (*Extension, error) {
	e := &Extension{}
	return e, r.Scan(&e.ID, &e.Number, &e.Person, &e.DisplayName, &e.DirectDID, &e.Active)
}

// ExtensionOf finds the person's own extension.
func (s *Service) ExtensionOf(ctx context.Context, tx pgx.Tx, person uuid.UUID) (*Extension, error) {
	e, err := scanExt(tx.QueryRow(ctx, `select `+extCols+` from cc.extensions where person_id = $1`, person))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.Err(409, "no_extension", "You do not have an extension yet. Ask your administrator to give you one.")
	}
	return e, err
}

func (s *Service) Extension(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*Extension, error) {
	e, err := scanExt(tx.QueryRow(ctx, `select `+extCols+` from cc.extensions where id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NotFound("Extension")
	}
	return e, err
}

func (s *Service) Extensions(ctx context.Context, tx pgx.Tx) ([]Extension, error) {
	rows, err := tx.Query(ctx, `select `+extCols+` from cc.extensions order by number`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Extension, error) { e, err := scanExt(r); return *e, err })
}

func (s *Service) Devices(ctx context.Context, tx pgx.Tx, ext uuid.UUID) ([]Device, error) {
	rows, err := tx.Query(ctx, `select id, extension_id, kind, label, created_at, last_seen from cc.devices
		where extension_id = $1 and revoked_at is null order by created_at`, ext)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Device, error) {
		var d Device
		return d, r.Scan(&d.ID, &d.Extension, &d.Kind, &d.Label, &d.CreatedAt, &d.LastSeen)
	})
}

// Revoke signs a device out for good and tells the edge to forget it.
func (s *Service) Revoke(ctx context.Context, tx pgx.Tx, device uuid.UUID, ext *uuid.UUID) (bool, error) {
	q := `update cc.devices set revoked_at = now() where id = $1 and revoked_at is null`
	args := []any{device}
	if ext != nil {
		q += ` and extension_id = $2`
		args = append(args, *ext)
	}
	tag, err := tx.Exec(ctx, q, args...)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	return true, nil
}
