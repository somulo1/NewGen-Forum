// Package auth checks the short-lived token Hub issues for the call service and the permissions it carries. Hub signs with
// its Ed25519 private key; this service holds only the public key, so it can verify tokens but never mint them.
package auth

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"callcenter/internal/httpx"
)

// Permissions Hub may grant (Roles & permissions → Calls management).
const (
	Use        = "calls.use"
	Supervise  = "calls.supervise"
	Admin      = "calls.admin"
	Routing    = "calls.routing.manage"
	Reports    = "calls.reports"
	AuditRead  = "calls.audit"
	Recordings = "calls.recordings"
	maxLife    = 10 * time.Minute
	tokenIssue = "hub"
	audience   = "callcenter"
)

type Principal struct {
	Person  uuid.UUID
	Org     uuid.UUID
	Perms   map[string]bool
	Expires time.Time
}

func (p *Principal) Can(perm string) bool { return p != nil && p.Perms[perm] }

type claims struct {
	jwt.RegisteredClaims
	Org   string   `json:"org"`
	Perms []string `json:"perms"`
}

var ErrInvalid = errors.New("auth: invalid token")

type Verifier struct{ key ed25519.PublicKey }

func NewVerifier(key ed25519.PublicKey) *Verifier { return &Verifier{key: key} }

func (v *Verifier) Verify(token string) (*Principal, error) {
	var c claims
	_, err := jwt.ParseWithClaims(token, &c, func(*jwt.Token) (any, error) { return v.key, nil },
		jwt.WithValidMethods([]string{"EdDSA"}), jwt.WithIssuer(tokenIssue), jwt.WithAudience(audience),
		jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithLeeway(5*time.Second))
	if err != nil || c.IssuedAt == nil || c.ExpiresAt.Sub(c.IssuedAt.Time) > maxLife {
		return nil, ErrInvalid
	}
	person, err1 := uuid.Parse(c.Subject)
	org, err2 := uuid.Parse(c.Org)
	if err1 != nil || err2 != nil {
		return nil, ErrInvalid
	}
	p := &Principal{Person: person, Org: org, Perms: make(map[string]bool, len(c.Perms)), Expires: c.ExpiresAt.Time}
	for _, perm := range c.Perms {
		p.Perms[perm] = true
	}
	return p, nil
}

type ctxKey struct{}

func From(ctx context.Context) *Principal { p, _ := ctx.Value(ctxKey{}).(*Principal); return p }

func With(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// Require accepts only requests with a valid token holding perm.
func (v *Verifier) Require(perm string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := r.Header.Get("Authorization")
			tok, ok := strings.CutPrefix(h, "Bearer ")
			p, err := v.Verify(tok)
			if !ok || err != nil {
				httpx.Wrap(func(http.ResponseWriter, *http.Request) error {
					return httpx.Err(401, "unauthorized", "Sign in again to use calls.")
				})(w, r)
				return
			}
			if !p.Can(perm) {
				httpx.Wrap(func(http.ResponseWriter, *http.Request) error { return httpx.Forbidden() })(w, r)
				return
			}
			next.ServeHTTP(w, r.WithContext(With(r.Context(), p)))
		})
	}
}
