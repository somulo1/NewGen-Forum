// Package ops is the operator's API on the private listener: carrier trunks, which organisation owns which public number,
// and each organisation's limits. Organisations cannot change these themselves.
package ops

import (
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"callcenter/internal/audit"
	"callcenter/internal/httpx"
	"callcenter/internal/store"
)

var (
	endpointRe = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
	e164Re     = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)
)

type API struct{ St *store.Store }

func (a *API) Routes(r chi.Router) {
	r.Put("/trunks/{name}", httpx.Wrap(a.putTrunk))
	r.Put("/numbers/{e164}", httpx.Wrap(a.putNumber))
	r.Put("/orgs/{org}/limits", httpx.Wrap(a.putLimits))
}

func (a *API) putTrunk(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Endpoint string `json:"endpoint"`
		Priority int    `json:"priority"`
		Active   bool   `json:"active"`
	}
	if err := httpx.Decode(r, &in, 1<<10); err != nil {
		return err
	}
	name := strings.TrimSpace(chi.URLParam(r, "name"))
	if name == "" || len(name) > 60 || !endpointRe.MatchString(in.Endpoint) {
		return httpx.Bad("A trunk needs a name and an Asterisk endpoint (a-z, 0-9, dashes).")
	}
	var id uuid.UUID
	err := a.St.Owner.QueryRow(r.Context(), `insert into cc.trunks (name, endpoint, priority, active) values ($1, $2, $3, $4)
		on conflict (name) where org_id is null do update set endpoint = excluded.endpoint, priority = excluded.priority, active = excluded.active
		returning id`, name, in.Endpoint, in.Priority, in.Active).Scan(&id)
	if err == nil {
		httpx.JSON(w, 200, map[string]any{"id": id})
	}
	return err
}

// putNumber assigns a public number to an organisation (org_id null takes it back) on a trunk.
func (a *API) putNumber(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Org   *uuid.UUID `json:"org_id"`
		Trunk string     `json:"trunk"`
		Label string     `json:"label"`
	}
	if err := httpx.Decode(r, &in, 1<<10); err != nil {
		return err
	}
	e164 := chi.URLParam(r, "e164")
	if !e164Re.MatchString(e164) {
		return httpx.Bad("The number must be in E.164 form, e.g. +254709000200.")
	}
	return pgx.BeginFunc(r.Context(), a.St.Owner, func(tx pgx.Tx) error {
		var trunk *uuid.UUID
		if in.Trunk != "" {
			var t uuid.UUID
			if err := tx.QueryRow(r.Context(), `select id from cc.trunks where name = $1 and org_id is null`, in.Trunk).Scan(&t); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return httpx.Bad("Unknown trunk.")
				}
				return err
			}
			trunk = &t
		}
		var id uuid.UUID
		// a number changing hands loses its route and opening hours
		if err := tx.QueryRow(r.Context(), `insert into cc.dids (e164, org_id, trunk_id, label, verified_at) values ($1, $2, $3, $4, now())
			on conflict (e164) do update set trunk_id = excluded.trunk_id, label = excluded.label, verified_at = now(),
			  route = case when cc.dids.org_id is distinct from excluded.org_id then '{"type": "none"}' else cc.dids.route end,
			  hours_id = case when cc.dids.org_id is distinct from excluded.org_id then null else cc.dids.hours_id end,
			  org_id = excluded.org_id
			returning id`, e164, in.Org, trunk, in.Label).Scan(&id); err != nil {
			return err
		}
		if in.Org != nil {
			if err := audit.Write(r.Context(), tx, audit.Entry{Org: *in.Org, Actor: "operator", Action: "number.assign", Target: e164}); err != nil {
				return err
			}
		}
		httpx.JSON(w, 200, map[string]any{"id": id})
		return nil
	})
}

func (a *API) putLimits(w http.ResponseWriter, r *http.Request) error {
	org, err := uuid.Parse(chi.URLParam(r, "org"))
	if err != nil {
		return httpx.NotFound("Organisation")
	}
	var in struct {
		Channels int    `json:"channel_limit"`
		Minutes  int    `json:"daily_minutes_cap"`
		Status   string `json:"status"`
	}
	if err := httpx.Decode(r, &in, 1<<10); err != nil {
		return err
	}
	if in.Channels < 1 || in.Minutes < 0 || (in.Status != "active" && in.Status != "suspended") {
		return httpx.Bad("Give channel_limit ≥ 1, daily_minutes_cap ≥ 0 and status active or suspended.")
	}
	return pgx.BeginFunc(r.Context(), a.St.Owner, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `update cc.orgs set channel_limit = $2, daily_minutes_cap = $3, status = $4 where org_id = $1`,
			org, in.Channels, in.Minutes, in.Status)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound("Organisation")
		}
		if err := audit.Write(r.Context(), tx, audit.Entry{Org: org, Actor: "operator", Action: "org.limits",
			Details: map[string]any{"channel_limit": in.Channels, "daily_minutes_cap": in.Minutes, "status": in.Status}}); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	})
}
