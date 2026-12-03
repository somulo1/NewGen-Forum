package directory

import (
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"

	"callcenter/internal/audit"
	"callcenter/internal/auth"
	"callcenter/internal/httpx"
)

// Rules are what an organisation lets its people dial, and the brakes against a stolen account or runaway script. The
// ceilings an operator sets (lines, daily minutes) are on the organisation itself and are not editable here.
type Rules struct {
	Allow           map[string]bool `json:"allow"`
	PerPersonPerMin int             `json:"per_person_per_min"`
	OrgPerMin       int             `json:"org_per_min"`
	IntlPerDay      int             `json:"intl_per_day"`
}

var kinds = []string{"mobile", "landline", "tollfree", "emergency", "international", "premium"}

func (s *Service) getRules(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	return s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		var ru Rules
		err := tx.QueryRow(r.Context(), `select allow, per_person_per_min, org_per_min, intl_per_day from cc.outbound_rules where org_id = $1`, p.Org).
			Scan(&ru.Allow, &ru.PerPersonPerMin, &ru.OrgPerMin, &ru.IntlPerDay)
		if err == pgx.ErrNoRows {
			return ErrNotSetUp
		}
		if err == nil {
			httpx.JSON(w, 200, ru)
		}
		return err
	})
}

func (s *Service) putRules(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	var in Rules
	if err := httpx.Decode(r, &in, 2<<10); err != nil {
		return err
	}
	for k := range in.Allow {
		if !slices.Contains(kinds, k) {
			return httpx.Bad("Unknown kind of number: " + k + ".")
		}
	}
	allow := make(map[string]bool, len(kinds))
	for _, k := range kinds {
		allow[k] = in.Allow[k]
	}
	switch {
	case in.PerPersonPerMin < 1 || in.PerPersonPerMin > 120:
		return httpx.Bad("Calls a person may start each minute: 1 to 120.")
	case in.OrgPerMin < 1 || in.OrgPerMin > 100000:
		return httpx.Bad("Calls the organisation may start each minute: 1 to 100000.")
	case in.IntlPerDay < 0 || in.IntlPerDay > 1000000:
		return httpx.Bad("International calls a day: 0 to 1000000.")
	}
	in.Allow = allow
	return s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `update cc.outbound_rules set allow = $2, per_person_per_min = $3, org_per_min = $4, intl_per_day = $5
			where org_id = $1`, p.Org, in.Allow, in.PerPersonPerMin, in.OrgPerMin, in.IntlPerDay)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotSetUp
		}
		if err := audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "outbound.rules",
			Details: map[string]any{"rules": in}}); err != nil {
			return err
		}
		httpx.JSON(w, 200, in)
		return nil
	})
}
