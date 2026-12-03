package directory

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"callcenter/internal/audit"
	"callcenter/internal/auth"
	"callcenter/internal/httpx"
	"callcenter/internal/phone"
	"callcenter/internal/store"
)

var (
	slugRe   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)
	numberRe = regexp.MustCompile(`^[1-9][0-9]{1,5}$`)
)

// AdminRoutes are for people with calls.admin (Manage phone system).
func (s *Service) AdminRoutes(r chi.Router) {
	r.Get("/org", httpx.Wrap(s.getOrg))
	r.Put("/org", httpx.Wrap(s.putOrg))
	r.Get("/extensions", httpx.Wrap(s.listExtensions))
	r.Post("/extensions", httpx.Wrap(s.createExtension))
	r.Patch("/extensions/{id}", httpx.Wrap(s.updateExtension))
	r.Delete("/extensions/{id}", httpx.Wrap(s.deleteExtension))
	r.Get("/extensions/{id}/devices", httpx.Wrap(s.extensionDevices))
	r.Delete("/devices/{id}", httpx.Wrap(s.adminRevoke))
	r.Get("/outbound-rules", httpx.Wrap(s.getRules))
	r.Put("/outbound-rules", httpx.Wrap(s.putRules))
}

func (s *Service) getOrg(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	return s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		o, err := s.LoadOrg(r.Context(), tx, p.Org)
		if err == nil {
			httpx.JSON(w, 200, o)
		}
		return err
	})
}

type orgIn struct {
	Slug          string `json:"slug"`
	Country       string `json:"country"`
	Timezone      string `json:"timezone"`
	RecordCalls   bool   `json:"record_calls"`
	RecordingDays int    `json:"recording_days"`
}

// putOrg sets up calls for the organisation, or changes its address, country or time zone. Limits (channels, minutes)
// are the operator's and cannot be raised here.
func (s *Service) putOrg(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	in := orgIn{RecordingDays: 90}
	if err := httpx.Decode(r, &in, 1<<10); err != nil {
		return err
	}
	if in.RecordingDays < 1 || in.RecordingDays > 3650 {
		return httpx.Bad("Recordings are kept 1 to 3650 days.")
	}
	in.Slug, in.Country = strings.ToLower(strings.TrimSpace(in.Slug)), strings.ToUpper(strings.TrimSpace(in.Country))
	if !slugRe.MatchString(in.Slug) {
		return httpx.Bad("The address may use lower-case letters, digits and dashes (up to 32).")
	}
	if !phone.Supported(in.Country) {
		return httpx.Bad("That country is not supported yet.")
	}
	if _, err := time.LoadLocation(in.Timezone); err != nil || in.Timezone == "" {
		return httpx.Bad("Unknown time zone.")
	}
	err := s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `insert into cc.orgs (org_id, slug, country, timezone, record_calls, recording_days)
			values ($1, $2, $3, $4, $5, $6) on conflict (org_id) do update set slug = excluded.slug, country = excluded.country,
			timezone = excluded.timezone, record_calls = excluded.record_calls, recording_days = excluded.recording_days`,
			p.Org, in.Slug, in.Country, in.Timezone, in.RecordCalls, in.RecordingDays); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `insert into cc.outbound_rules (org_id) values ($1) on conflict do nothing`, p.Org); err != nil {
			return err
		}
		if err := audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "org.set",
			Details: map[string]any{"slug": in.Slug, "country": in.Country, "timezone": in.Timezone, "record_calls": in.RecordCalls,
				"recording_days": in.RecordingDays}}); err != nil {
			return err
		}
		o, err := s.LoadOrg(r.Context(), tx, p.Org)
		if err == nil {
			httpx.JSON(w, 200, o)
		}
		return err
	})
	return store.Taken(err, "That address is taken. Choose another.")
}

func (s *Service) listExtensions(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	return s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		list, err := s.Extensions(r.Context(), tx)
		if err == nil {
			httpx.JSON(w, 200, map[string]any{"extensions": list})
		}
		return err
	})
}

type extIn struct {
	Number      *string    `json:"number"`
	Person      *uuid.UUID `json:"person_id"`
	DisplayName *string    `json:"display_name"`
	DirectDID   *uuid.UUID `json:"direct_did"`
	Active      *bool      `json:"active"`
	ClearPerson bool       `json:"clear_person"`
	ClearDID    bool       `json:"clear_direct_did"`
}

func (in *extIn) check(create bool) error {
	if create && (in.Number == nil || in.DisplayName == nil) {
		return httpx.Bad("Number and display name are required.")
	}
	if in.Number != nil && !numberRe.MatchString(*in.Number) {
		return httpx.Bad("An extension number has 2 to 6 digits and does not start with 0.")
	}
	if in.DisplayName != nil {
		n := strings.TrimSpace(*in.DisplayName)
		if n == "" || len(n) > 80 {
			return httpx.Bad("The display name must be 1 to 80 characters.")
		}
		in.DisplayName = &n
	}
	return nil
}

func (s *Service) createExtension(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	var in extIn
	if err := httpx.Decode(r, &in, 1<<10); err != nil {
		return err
	}
	if err := in.check(true); err != nil {
		return err
	}
	err := s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		if _, err := s.LoadOrg(r.Context(), tx, p.Org); err != nil {
			return err
		}
		if err := ownsDID(r, tx, in.DirectDID); err != nil {
			return err
		}
		e, err := scanExt(tx.QueryRow(r.Context(), `insert into cc.extensions (org_id, number, person_id, display_name, direct_did)
			values ($1, $2, $3, $4, $5) returning `+extCols, p.Org, *in.Number, in.Person, *in.DisplayName, in.DirectDID))
		if err != nil {
			return err
		}
		if err := audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "extension.create", Target: e.ID.String(),
			Details: map[string]any{"number": e.Number, "person": e.Person}}); err != nil {
			return err
		}
		httpx.JSON(w, 201, e)
		return nil
	})
	return store.Taken(err, "That number or person already has an extension.")
}

func (s *Service) updateExtension(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return httpx.NotFound("Extension")
	}
	var in extIn
	if err := httpx.Decode(r, &in, 1<<10); err != nil {
		return err
	}
	if err := in.check(false); err != nil {
		return err
	}
	err = s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		if err := ownsDID(r, tx, in.DirectDID); err != nil {
			return err
		}
		e, err := scanExt(tx.QueryRow(r.Context(), `update cc.extensions set
			number = coalesce($2, number), display_name = coalesce($3, display_name), active = coalesce($4, active),
			person_id = case when $5 then null else coalesce($6, person_id) end,
			direct_did = case when $7 then null else coalesce($8, direct_did) end
			where id = $1 returning `+extCols, id, in.Number, in.DisplayName, in.Active, in.ClearPerson, in.Person, in.ClearDID, in.DirectDID))
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("Extension")
		}
		if err != nil {
			return err
		}
		if err := audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "extension.update", Target: id.String(),
			Details: map[string]any{"number": e.Number, "person": e.Person, "active": e.Active}}); err != nil {
			return err
		}
		httpx.JSON(w, 200, e)
		return nil
	})
	return store.Taken(err, "That number or person already has an extension.")
}

func (s *Service) deleteExtension(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return httpx.NotFound("Extension")
	}
	var devices []uuid.UUID
	err = s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `select id from cc.devices where extension_id = $1 and revoked_at is null`, id)
		if err != nil {
			return err
		}
		if devices, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID]); err != nil {
			return err
		}
		tag, err := tx.Exec(r.Context(), `delete from cc.extensions where id = $1`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound("Extension")
		}
		return audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "extension.delete", Target: id.String()})
	})
	if err != nil {
		return err
	}
	for _, d := range devices {
		s.Edge.Forget(r.Context(), d)
	}
	w.WriteHeader(204)
	return nil
}

func (s *Service) extensionDevices(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return httpx.NotFound("Extension")
	}
	return s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		list, err := s.Devices(r.Context(), tx, id)
		if err == nil {
			httpx.JSON(w, 200, map[string]any{"devices": list})
		}
		return err
	})
}

func (s *Service) adminRevoke(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return httpx.NotFound("Device")
	}
	err = s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		ok, err := s.Revoke(r.Context(), tx, id, nil)
		if err != nil {
			return err
		}
		if !ok {
			return httpx.NotFound("Device")
		}
		return audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "device.revoke", Target: id.String()})
	})
	if err != nil {
		return err
	}
	s.Edge.Forget(r.Context(), id)
	w.WriteHeader(204)
	return nil
}

func ownsDID(r *http.Request, tx pgx.Tx, did *uuid.UUID) error {
	if did == nil {
		return nil
	}
	var ok bool
	if err := tx.QueryRow(r.Context(), `select exists (select 1 from cc.dids where id = $1)`, *did).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return httpx.Bad("That number does not belong to your organisation.")
	}
	return nil
}

// uniqueAs turns a unique-constraint violation into a clear 409.
