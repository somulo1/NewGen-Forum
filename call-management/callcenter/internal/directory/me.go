package directory

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"callcenter/internal/audit"
	"callcenter/internal/auth"
	"callcenter/internal/httpx"
	"callcenter/internal/sipcred"
)

// Statuses a person can choose; "on a call", "ringing" and "offline" come from the engine and the edge.
var choosable = map[string]bool{"available": true, "away": true, "dnd": true}

// MeRoutes are for anyone with calls.use.
func (s *Service) MeRoutes(r chi.Router) {
	r.Get("/", httpx.Wrap(s.me))
	r.Post("/devices", httpx.Wrap(s.addDevice))
	r.Post("/devices/{id}/credentials", httpx.Wrap(s.renewDevice))
	r.Delete("/devices/{id}", httpx.Wrap(s.removeDevice))
	r.Put("/status", httpx.Wrap(s.setStatus))
}

func (s *Service) me(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	return s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		o, err := s.LoadOrg(r.Context(), tx, p.Org)
		if err != nil {
			return err
		}
		e, err := s.ExtensionOf(r.Context(), tx, p.Person)
		if err != nil {
			return err
		}
		devices, err := s.Devices(r.Context(), tx, e.ID)
		if err != nil {
			return err
		}
		httpx.JSON(w, 200, map[string]any{
			"extension": e, "sip_uri": "sip:" + e.Number + "@" + o.Domain, "domain": o.Domain, "wss": s.Cfg.SIPWSS,
			"devices": devices, "status": s.Presence.Get(r.Context(), p.Org, e.ID), "country": o.Country,
		})
		return nil
	})
}

type deviceIn struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
}

// addDevice signs a new device in to the person's extension and returns its credentials.
func (s *Service) addDevice(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	var in deviceIn
	if err := httpx.Decode(r, &in, 1<<10); err != nil {
		return err
	}
	in.Label = strings.TrimSpace(in.Label)
	if (in.Kind != "web" && in.Kind != "app") || len(in.Label) > 80 {
		return httpx.Bad("A device is web or app, with a label of up to 80 characters.")
	}
	return s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		o, e, err := s.liveExtension(r, tx, p)
		if err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(r.Context(), `select count(*) from cc.devices where extension_id = $1 and revoked_at is null`, e.ID).Scan(&n); err != nil {
			return err
		}
		if n >= s.Cfg.MaxDevices {
			return httpx.Err(409, "too_many_devices", "You are signed in on too many devices. Sign one out first.")
		}
		var id uuid.UUID
		if err := tx.QueryRow(r.Context(), `insert into cc.devices (org_id, extension_id, kind, label) values ($1, $2, $3, $4) returning id`,
			p.Org, e.ID, in.Kind, in.Label).Scan(&id); err != nil {
			return err
		}
		if err := audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "device.add", Target: id.String(),
			Details: map[string]any{"kind": in.Kind, "extension": e.Number}}); err != nil {
			return err
		}
		httpx.JSON(w, 201, s.credentials(id, e, o))
		return nil
	})
}

// renewDevice gives a signed-in device fresh credentials before the old ones expire.
func (s *Service) renewDevice(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return httpx.NotFound("Device")
	}
	return s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		o, e, err := s.liveExtension(r, tx, p)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(r.Context(), `update cc.devices set last_seen = now() where id = $1 and extension_id = $2 and revoked_at is null`, id, e.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.Err(410, "device_signed_out", "This device was signed out. Sign in again.")
		}
		httpx.JSON(w, 200, s.credentials(id, e, o))
		return nil
	})
}

func (s *Service) removeDevice(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return httpx.NotFound("Device")
	}
	err = s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		e, err := s.ExtensionOf(r.Context(), tx, p.Person)
		if err != nil {
			return err
		}
		ok, err := s.Revoke(r.Context(), tx, id, &e.ID)
		if err != nil || !ok {
			return err
		}
		return audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "device.remove", Target: id.String()})
	})
	if err != nil {
		return err
	}
	s.Edge.Forget(r.Context(), id)
	w.WriteHeader(204)
	return nil
}

func (s *Service) setStatus(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	var in struct {
		Status string `json:"status"`
	}
	if err := httpx.Decode(r, &in, 256); err != nil {
		return err
	}
	if !choosable[in.Status] {
		return httpx.Bad("Status is available, away or dnd.")
	}
	return s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		e, err := s.ExtensionOf(r.Context(), tx, p.Person)
		if err != nil {
			return err
		}
		if err := s.Presence.Set(r.Context(), p.Org, e.ID, p.Person, in.Status); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	})
}

func (s *Service) liveExtension(r *http.Request, tx pgx.Tx, p *auth.Principal) (*Org, *Extension, error) {
	o, err := s.LoadOrg(r.Context(), tx, p.Org)
	if err != nil {
		return nil, nil, err
	}
	if o.Status != "active" {
		return nil, nil, httpx.Err(403, "suspended", "Calls are paused for your organisation.")
	}
	e, err := s.ExtensionOf(r.Context(), tx, p.Person)
	if err != nil {
		return nil, nil, err
	}
	if !e.Active {
		return nil, nil, httpx.Err(403, "extension_off", "Your extension is switched off.")
	}
	return o, e, nil
}

type ice struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

func (s *Service) credentials(device uuid.UUID, e *Extension, o *Org) map[string]any {
	now := s.Now()
	out := map[string]any{
		"device_id": device, "sip": sipcred.SIP(s.Cfg.SIPSecret, device, s.Cfg.SIPCredTTL, now),
		"uri": "sip:" + e.Number + "@" + o.Domain, "display_name": e.DisplayName, "wss": s.Cfg.SIPWSS, "ice": []ice{},
	}
	if len(s.Cfg.TurnURLs) > 0 {
		t := sipcred.TURN(s.Cfg.TurnSecret, device, s.Cfg.SIPCredTTL, now)
		out["ice"] = []ice{{URLs: s.Cfg.TurnURLs, Username: t.Username, Credential: t.Password}}
	}
	return out
}
