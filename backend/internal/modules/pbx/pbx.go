// Package pbx issues the short-lived pass a person's device shows the call management service (call-management/callcenter).
// The pass is signed with Hub's Ed25519 key; the service holds only the public key, so it can check a pass but never make one.
package pbx

import (
	"crypto/ed25519"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"hub/internal/app"
	"hub/internal/authz"
	"hub/internal/httpx"
	"hub/internal/tenant"
	"hub/internal/widgetaccess"
)

const (
	module = "pbx"
	ttl    = 5 * time.Minute
)

// perms maps each Roles & permissions right to the permission callcenter enforces.
var perms = map[string]string{
	"Use phone":            "calls.use",
	"Supervise calls":      "calls.supervise",
	"Manage call routing":  "calls.routing.manage",
	"Manage phone system":  "calls.admin",
	"View call reports":    "calls.reports",
	"View call audit log":  "calls.audit",
	"Play call recordings": "calls.recordings",
}

var errOff = httpx.Err(503, "pbx_off", "The phone system is not set up yet.")

type Module struct {
	A   *app.App
	key ed25519.PrivateKey
}

func New(a *app.App) *Module {
	m := &Module{A: a}
	if len(a.Cfg.PBXSeed) == ed25519.SeedSize {
		m.key = ed25519.NewKeyFromSeed(a.Cfg.PBXSeed)
	}
	return m
}

func (m *Module) Public(r chi.Router) { r.Post("/pbx/ring", httpx.Wrap(m.ring)) }

func (m *Module) Private(r chi.Router) {
	r.Post("/pbx/token", httpx.Wrap(m.token))
}

// Rights lists the permissions the person holds for the phone system (empty when the widget is not theirs).
func (m *Module) Rights(r *http.Request, p *tenant.Principal) ([]string, error) {
	var out []string
	err := m.A.DB.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		ok, err := widgetaccess.Allowed(r.Context(), m.A, tx, p)
		if err != nil || !ok[module] {
			return err
		}
		names := make([]string, 0, len(perms))
		for n := range perms {
			names = append(names, n)
		}
		held, err := authz.Effective(r.Context(), tx, p.Person, map[string][]string{module: names})
		for _, n := range held[module] {
			out = append(out, perms[n])
		}
		return err
	})
	return out, err
}

func (m *Module) token(w http.ResponseWriter, r *http.Request) error {
	p, err := tenant.Must(r.Context())
	if err != nil {
		return err
	}
	if m.key == nil || m.A.Cfg.PBXURL == "" {
		return errOff
	}
	granted, err := m.Rights(r, p)
	if err != nil {
		return err
	}
	if len(granted) == 0 {
		return httpx.ErrForbidden
	}
	now := time.Now()
	exp := now.Add(ttl)
	tok, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.MapClaims{
		"iss": "hub", "aud": "callcenter", "sub": p.Person.String(), "org": p.Org.String(), "perms": granted,
		"iat": now.Unix(), "exp": exp.Unix(), "jti": uuid.NewString(),
	}).SignedString(m.key)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"token": tok, "expires_at": exp.UTC(), "url": m.A.Cfg.PBXURL})
	return nil
}
