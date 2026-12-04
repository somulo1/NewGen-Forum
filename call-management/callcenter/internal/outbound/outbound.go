// Package outbound approves every outbound call before it is dialled: the person's permission and extension, a valid and
// allowed destination, a caller ID the organisation owns, and the rate, spending and channel limits that stop toll fraud.
// The engine only connects a call this package approved (calls.Claim).
package outbound

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"callcenter/internal/audit"
	"callcenter/internal/auth"
	"callcenter/internal/calls"
	"callcenter/internal/directory"
	"callcenter/internal/httpx"
	"callcenter/internal/ivr"
	"callcenter/internal/limits"
	"callcenter/internal/phone"
)

type Service struct {
	Dir    *directory.Service
	Calls  *calls.Store
	Limits *limits.Limits
	Claim  time.Duration // how long the approval waits for the device's INVITE
}

type request struct {
	To string     `json:"to"`
	As *uuid.UUID `json:"as"` // caller ID: one of the organisation's verified numbers (default: the person's direct line, else the first)
}

type rules struct {
	Allow map[string]bool
	limits.Rules
}

// Handle serves POST /v1/calls.
func (s *Service) Handle(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	var in request
	if err := httpx.Decode(r, &in, 1<<10); err != nil {
		return err
	}
	var call *calls.Call
	var refused map[string]any
	err := s.Dir.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		org, err := s.Dir.LoadOrg(r.Context(), tx, p.Org)
		if err != nil {
			return err
		}
		if org.Status != "active" {
			return httpx.Err(403, "suspended", "Calls are paused for your organisation.")
		}
		ext, err := s.Dir.ExtensionOf(r.Context(), tx, p.Person)
		if err != nil {
			return err
		}
		if !ext.Active {
			return httpx.Err(403, "extension_off", "Your extension is switched off.")
		}
		if internal, err := colleague(r.Context(), tx, in.To, ext); internal || err != nil {
			if err == nil {
				call = &calls.Call{Org: p.Org, Direction: "out", From: ext.Number, To: in.To, CallerID: ext.Number, Extension: &ext.ID,
					Person: &p.Person, Status: calls.Dialling}
				err = calls.Insert(r.Context(), tx, call)
			}
			return err
		}
		to, kind, err := phone.Parse(in.To, org.Country)
		if err != nil {
			return httpx.Bad("That is not a phone number we can call.")
		}
		var ru rules
		if err := tx.QueryRow(r.Context(), `select allow, per_person_per_min, org_per_min, intl_per_day from cc.outbound_rules where org_id = $1`, p.Org).
			Scan(&ru.Allow, &ru.PerPersonPerMin, &ru.OrgPerMin, &ru.IntlPerDay); err != nil {
			return err
		}
		if !ru.Allow[string(kind)] {
			refused = map[string]any{"reason": "destination", "kind": kind, "to": mask(to)}
			return httpx.Err(403, "destination_blocked", "Your organisation does not allow calls to "+string(kind)+" numbers.")
		}
		callerID, err := pickCallerID(r.Context(), tx, in.As, ext)
		if err != nil {
			return err
		}
		if err := s.Limits.Admit(r.Context(), org, p.Person, ru.Rules, kind == phone.International); err != nil {
			refused = map[string]any{"reason": "limit", "to": mask(to), "error": err.Error()}
			if errors.Is(err, limits.ErrOrgRate) {
				s.Calls.Live.Publish(r.Context(), p.Org, nil, "alert.calling_burst", map[string]any{"person_id": p.Person})
			}
			return err
		}
		call = &calls.Call{Org: p.Org, Direction: "out", From: callerID, To: to, CallerID: callerID, Extension: &ext.ID,
			Person: &p.Person, Status: calls.Dialling}
		return calls.Insert(r.Context(), tx, call)
	})
	if refused != nil {
		s.refused(r.Context(), p, refused)
	}
	if err != nil {
		return err
	}
	s.Calls.Live.Publish(r.Context(), p.Org, &p.Person, "call.updated", call)
	httpx.JSON(w, 201, map[string]any{"call_id": call.ID, "to": call.To, "caller_id": call.CallerID,
		"dial": call.To, "header": map[string]string{"X-Hub-Call": call.ID.String()}, "valid_for_s": int(s.Claim.Seconds())})
	return nil
}

func pickCallerID(ctx context.Context, tx pgx.Tx, as *uuid.UUID, ext *directory.Extension) (string, error) {
	var e164 string
	var err error
	switch {
	case as != nil:
		err = tx.QueryRow(ctx, `select e164 from cc.dids where id = $1 and verified_at is not null`, *as).Scan(&e164)
	case ext.DirectDID != nil:
		err = tx.QueryRow(ctx, `select e164 from cc.dids where id = $1 and verified_at is not null`, *ext.DirectDID).Scan(&e164)
	default:
		err = tx.QueryRow(ctx, `select e164 from cc.dids where verified_at is not null order by created_at limit 1`).Scan(&e164)
	}
	if err == pgx.ErrNoRows && as != nil {
		return "", httpx.Bad("That number is not one of your organisation's verified numbers.")
	}
	if err == pgx.ErrNoRows {
		return "", httpx.Err(409, "no_caller_id", "Your organisation has no phone number to call out from yet.")
	}
	return e164, err
}

// refused records a refusal in the audit log (outside the refused request's transaction, which rolled back).
func (s *Service) refused(ctx context.Context, p *auth.Principal, details map[string]any) {
	err := s.Dir.St.WithOrg(ctx, p.Org, func(tx pgx.Tx) error {
		return audit.Write(ctx, tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "call.refused", Details: details})
	})
	if err != nil {
		slog.Error("outbound: audit refusal", "err", err)
	}
}

// mask keeps the country code and the last three digits, for logs and refusals.
func mask(e164 string) string {
	if len(e164) < 7 {
		return "***"
	}
	return e164[:4] + strings.Repeat("•", len(e164)-7) + e164[len(e164)-3:]
}

var extNumber = regexp.MustCompile(`^[1-9][0-9]{1,5}$`)

// colleague says whether to is another active extension of the organisation (an internal call: no carrier, no limits).
func colleague(ctx context.Context, tx pgx.Tx, to string, own *directory.Extension) (bool, error) {
	if to == ivr.TestLine {
		return true, nil // the phone menu, heard as a customer hears it
	}
	if !extNumber.MatchString(to) {
		return false, nil
	}
	if to == own.Number {
		return true, httpx.Bad("You cannot call your own extension.")
	}
	var ok bool
	err := tx.QueryRow(ctx, `select exists (select 1 from cc.extensions where number = $1 and active)`, to).Scan(&ok)
	return ok, err
}
