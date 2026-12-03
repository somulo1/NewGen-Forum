package carriers

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"callcenter/internal/audit"
	"callcenter/internal/auth"
	"callcenter/internal/httpx"
	"callcenter/internal/store"
)

const checkFor = 10 * time.Minute

var e164Re = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)

type Number struct {
	ID       uuid.UUID  `json:"id"`
	E164     string     `json:"e164"`
	Label    string     `json:"label"`
	Trunk    *uuid.UUID `json:"trunk_id"`
	Own      bool       `json:"own_carrier"` // on one of the organisation's own trunks (else assigned by the operator)
	Verified bool       `json:"verified"`
	Checking bool       `json:"checking"`
}

func (s *Service) listNumbers(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	return s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `select d.id, d.e164, d.label, d.trunk_id, t.org_id is not null, d.verified_at is not null,
			exists (select 1 from cc.number_checks c where c.did_id = d.id and c.expires_at > now())
			from cc.dids d left join cc.trunks t on t.id = d.trunk_id order by d.e164`)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Number, error) {
			var n Number
			return n, r.Scan(&n.ID, &n.E164, &n.Label, &n.Trunk, &n.Own, &n.Verified, &n.Checking)
		})
		if err == nil {
			httpx.JSON(w, 200, map[string]any{"numbers": list})
		}
		return err
	})
}

// claimNumber adds a number the organisation holds at its own carrier; it stays unusable until verified.
func (s *Service) claimNumber(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	var in struct {
		E164  string    `json:"e164"`
		Trunk uuid.UUID `json:"trunk_id"`
		Label string    `json:"label"`
	}
	if err := httpx.Decode(r, &in, 1<<10); err != nil {
		return err
	}
	in.Label = strings.TrimSpace(in.Label)
	if !e164Re.MatchString(in.E164) || len(in.Label) > 80 {
		return httpx.Bad("The number must be in E.164 form, e.g. +254709000200, with a label of up to 80 characters.")
	}
	n := Number{E164: in.E164, Label: in.Label, Trunk: &in.Trunk, Own: true}
	err := s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		err := tx.QueryRow(r.Context(), `select cc.claim_number($1, $2, $3, $4)`, p.Org, in.E164, in.Trunk, in.Label).Scan(&n.ID)
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "42501" {
			return httpx.Bad("Choose one of your organisation's trunks.")
		}
		if err != nil {
			return store.Taken(err, "That number is already in use.")
		}
		return audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "number.claim", Target: in.E164})
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 201, n)
	return nil
}

// verifyNumber opens a ten-minute window: a call to the number that reaches us through the organisation's own trunk proves
// the carrier delivers it there, and verifies it.
func (s *Service) verifyNumber(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return httpx.NotFound("Number")
	}
	var e164 string
	err = s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		var verified bool
		err := tx.QueryRow(r.Context(), `select d.e164, d.verified_at is not null from cc.dids d join cc.trunks t on t.id = d.trunk_id
			where d.id = $1 and t.org_id = $2`, id, p.Org).Scan(&e164, &verified)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("Number")
		}
		if err != nil {
			return err
		}
		if verified {
			return httpx.Err(409, "verified", "This number is already verified.")
		}
		_, err = tx.Exec(r.Context(), `insert into cc.number_checks (did_id, org_id, expires_at) values ($1, $2, now() + make_interval(secs => $3))
			on conflict (did_id) do update set expires_at = excluded.expires_at`, id, p.Org, checkFor.Seconds())
		return err
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 202, map[string]any{"call_within_s": int(checkFor.Seconds()),
		"message": "Call " + e164 + " from any phone within 10 minutes. When the call reaches us through your trunk, the number is verified."})
	return nil
}

func (s *Service) releaseNumber(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return httpx.NotFound("Number")
	}
	return s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		var e164 string
		err := tx.QueryRow(r.Context(), `delete from cc.dids where id = $1 and trunk_id in (select id from cc.trunks where org_id = $2) returning e164`, id, p.Org).Scan(&e164)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("Number")
		}
		if err != nil {
			return err
		}
		if err := audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "number.release", Target: e164}); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	})
}
