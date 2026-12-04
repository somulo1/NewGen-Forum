// Package testenv builds a complete service against a real Postgres (CC_TEST_OWNER_URL, CC_TEST_APP_URL) and an
// in-memory Redis, with a Hub signing key so tests can act as any person. Tests are skipped when no database is given.
package testenv

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"callcenter/internal/auth"
	"callcenter/internal/calls"
	"callcenter/internal/carriers"
	"callcenter/internal/config"
	"callcenter/internal/directory"
	"callcenter/internal/edge"
	"callcenter/internal/engine"
	"callcenter/internal/ivr"
	"callcenter/internal/limits"
	"callcenter/internal/live"
	"callcenter/internal/ops"
	"callcenter/internal/outbound"
	"callcenter/internal/presence"
	"callcenter/internal/recordings"
	"callcenter/internal/routing"
	"callcenter/internal/server"
	"callcenter/internal/store"
)

type Env struct {
	T        *testing.T
	Cfg      *config.Config
	St       *store.Store
	R        *redis.Client
	Mini     *miniredis.Miniredis
	Key      ed25519.PrivateKey
	Engine   *engine.Engine
	Calls    *calls.Store
	Carriers *carriers.Service
	Rec      *recordings.Service
	IVR      *ivr.Service
	Hosts    map[string][]netip.Addr // what carrier host names resolve to
	Public   http.Handler
	Internal http.Handler
	Now      time.Time
}

type nopForget struct{}

func (nopForget) Forget(context.Context, uuid.UUID) {}

func New(t *testing.T) *Env {
	t.Helper()
	ownerURL, appURL := os.Getenv("CC_TEST_OWNER_URL"), os.Getenv("CC_TEST_APP_URL")
	if ownerURL == "" || appURL == "" {
		t.Skip("set CC_TEST_OWNER_URL and CC_TEST_APP_URL to run database tests")
	}
	slog.SetDefault(slog.New(slog.DiscardHandler))
	ctx := context.Background()
	st, err := store.Open(ctx, appURL, ownerURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	mini := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	pub, key, _ := ed25519.GenerateKey(nil)
	cfg := &config.Config{
		Env: "test", HubKey: pub, Origins: []string{"https://hub.test"}, InternalTk: strings.Repeat("i", 32),
		SIPSecret: bytes.Repeat([]byte("s"), 32), SIPBaseDomain: "sip.test", SIPWSS: "wss://sip.test", SIPCredTTL: time.Hour,
		ARIApp: "callcenter", EdgeTrunk: "kamailio", MaxDevices: 3, CallClaimTT: time.Minute,
		KEK: bytes.Repeat([]byte("k"), 32), RecordingsDir: t.TempDir(),
	}
	e := &Env{T: t, Cfg: cfg, St: st, R: rdb, Mini: mini, Key: key, Now: time.Now().UTC()}
	now := func() time.Time { return e.Now }
	hub := live.New(rdb, auth.NewVerifier(pub))
	pres := &presence.Store{R: rdb, Live: hub}
	e.Calls = &calls.Store{St: st, Live: hub}
	lim := &limits.Limits{R: rdb, Now: now}
	dir := &directory.Service{St: st, Cfg: cfg, Edge: nopForget{}, Presence: pres, Now: now}
	router := &routing.Router{St: st, Presence: pres, Now: now}
	e.Engine = &engine.Engine{Cfg: cfg, St: st, Calls: e.Calls, Router: router, Dir: dir, Limits: lim, R: rdb, Replica: "test", Now: now}
	e.Carriers = carriers.New(st, cfg.KEK, e.Engine.Configurers)
	e.Hosts = map[string][]netip.Addr{"sip.carrier.example": {netip.MustParseAddr("203.0.113.10")}, "inside.example": {netip.MustParseAddr("10.0.0.5")}}
	e.Carriers.Resolve = func(_ context.Context, host string) ([]netip.Addr, error) { return e.Hosts[host], nil }
	e.Rec = &recordings.Service{St: st, KEK: cfg.KEK, Dir: cfg.RecordingsDir, Now: now}
	e.Engine.Trunks, e.Engine.Rec = e.Carriers, e.Rec
	voice := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Text string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		_, _ = w.Write([]byte("RIFF voice: " + in.Text))
	}))
	t.Cleanup(voice.Close)
	e.IVR = &ivr.Service{St: st, Voice: &ivr.Voice{URL: voice.URL, HTTP: voice.Client()}, Media: &ivr.Media{Base: "http://media.test", Key: []byte("media-key")}}
	d := server.Deps{Origins: cfg.Origins, Verifier: auth.NewVerifier(pub), Dir: dir, Router: router, Calls: e.Calls, Control: e.Engine,
		Live: hub, Outbound: &outbound.Service{Dir: dir, Calls: e.Calls, Limits: lim, Claim: cfg.CallClaimTT},
		Checker: &edge.Checker{DB: st.App, BaseDomain: cfg.SIPBaseDomain, Now: now}, Ops: &ops.API{St: st}, Token: cfg.InternalTk,
		Carriers: e.Carriers, Rec: e.Rec, IVR: e.IVR,
		Ready: func(*http.Request) error { return nil }}
	e.Public, e.Internal = server.Public(d), server.Internal(d)
	return e
}

// WithMenus switches the phone menus and voicemail on for the engine (numbers without a route play the main menu).
func (e *Env) WithMenus() { e.Engine.Menus, e.Engine.VM = e.IVR, e.Rec }

// Token is what Hub would issue for person in org with perms.
func (e *Env) Token(person, org uuid.UUID, perms ...string) string {
	now := time.Now()
	c := jwt.MapClaims{"iss": "hub", "aud": "callcenter", "sub": person.String(), "org": org.String(), "perms": perms,
		"iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix()}
	s, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, c).SignedString(e.Key)
	if err != nil {
		e.T.Fatal(err)
	}
	return s
}

// Do calls the public API (or the internal one when token is "internal") and decodes a JSON answer.
func (e *Env) Do(method, path, token string, body any) (int, map[string]any) {
	e.T.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rd)
	h := e.Public
	if token == "internal" {
		req.Header.Set("X-Internal-Token", e.Cfg.InternalTk)
		h = e.Internal
	} else if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// Must is Do that fails the test unless the status is want.
func (e *Env) Must(want int, method, path, token string, body any) map[string]any {
	e.T.Helper()
	code, out := e.Do(method, path, token, body)
	if code != want {
		e.T.Fatalf("%s %s: got %d, want %d: %v", method, path, code, want, out)
	}
	return out
}
