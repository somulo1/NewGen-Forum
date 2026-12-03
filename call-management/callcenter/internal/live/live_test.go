package live

import (
	"context"
	"crypto/ed25519"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/coder/websocket"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"callcenter/internal/auth"
)

type rig struct {
	t   *testing.T
	hub *Hub
	key ed25519.PrivateKey
	url string
	ctx context.Context
}

func newRig(t *testing.T) *rig {
	pub, priv, _ := ed25519.GenerateKey(nil)
	r := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	h := New(r, auth.NewVerifier(pub))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go h.Run(ctx)
	srv := httptest.NewServer(h.Handler([]string{"https://hub.example", "::bad"}))
	t.Cleanup(srv.Close)
	return &rig{t: t, hub: h, key: priv, url: "ws" + strings.TrimPrefix(srv.URL, "http"), ctx: ctx}
}

func (r *rig) token(person, org uuid.UUID, perms ...string) string {
	now := time.Now()
	s, _ := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.MapClaims{"iss": "hub", "aud": "callcenter", "sub": person.String(),
		"org": org.String(), "perms": perms, "iat": now.Unix(), "exp": now.Add(time.Minute).Unix()}).SignedString(r.key)
	return s
}

func (r *rig) open(first string) *websocket.Conn {
	ws, _, err := websocket.Dial(r.ctx, r.url, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { ws.CloseNow() })
	if first != "" {
		ws.Write(r.ctx, websocket.MessageText, []byte(first))
	}
	return ws
}

func (r *rig) next(ws *websocket.Conn) string {
	ctx, cancel := context.WithTimeout(r.ctx, 2*time.Second)
	defer cancel()
	_, b, err := ws.Read(ctx)
	if err != nil {
		return "closed:" + websocket.CloseStatus(err).String()
	}
	return string(b)
}

func (r *rig) settle(org uuid.UUID, n int) {
	for i := 0; i < 100; i++ {
		r.hub.mu.RLock()
		got := len(r.hub.by[org])
		r.hub.mu.RUnlock()
		if got == n {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	r.t.Fatalf("want %d connections", n)
}

func TestEventsReachThePersonAndSupervisorsOnly(t *testing.T) {
	r := newRig(t)
	org, me, boss, other := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	agent := r.open(`{"type":"auth","token":"` + r.token(me, org, auth.Use) + `"}`)
	sup := r.open(`{"type":"auth","token":"` + r.token(boss, org, auth.Use, auth.Supervise) + `"}`)
	peer := r.open(`{"type":"auth","token":"` + r.token(other, org, auth.Use) + `"}`)
	for _, ws := range []*websocket.Conn{agent, sup, peer} {
		if got := r.next(ws); !strings.Contains(got, `"ready"`) {
			t.Fatalf("ready: %s", got)
		}
	}
	r.settle(org, 3)
	r.hub.Publish(r.ctx, org, &me, "call.ringing", map[string]string{"call": "1"})
	r.hub.Publish(r.ctx, org, nil, "queue.stats", nil)
	r.hub.R.Publish(r.ctx, channelPrefix+"not-an-org", "{}")
	r.hub.R.Publish(r.ctx, channelPrefix+org.String(), "not json")
	if got := r.next(agent); !strings.Contains(got, `"seq":1,"type":"call.ringing"`) {
		t.Fatalf("agent: %s", got)
	}
	if a, b := r.next(sup), r.next(sup); !strings.Contains(a, "call.ringing") || !strings.Contains(b, "queue.stats") {
		t.Fatalf("supervisor: %s %s", a, b)
	}
	ws := peer
	ctx, cancel := context.WithTimeout(r.ctx, 200*time.Millisecond)
	defer cancel()
	if _, b, err := ws.Read(ctx); err == nil {
		t.Fatalf("another agent saw %s", b)
	}

	agent.Write(r.ctx, websocket.MessageText, []byte(`{"type":"auth","token":"`+r.token(me, org, auth.Use)+`"}`))
	agent.Write(r.ctx, websocket.MessageText, []byte(`{"type":"auth","token":"`+r.token(other, org, auth.Use)+`"}`))
	if got := r.next(agent); !strings.HasPrefix(got, "closed") {
		t.Fatalf("a token for someone else must end the connection: %s", got)
	}
	r.settle(org, 2)
}

func TestConnectionsMustSignInFirst(t *testing.T) {
	r := newRig(t)
	for _, first := range []string{`{"type":"hello"}`, `{"type":"auth","token":"forged"}`,
		`{"type":"auth","token":"` + r.token(uuid.New(), uuid.New()) + `"}`} {
		if got := r.next(r.open(first)); got != "closed:StatusCode(4001)" {
			t.Fatalf("%s: %s", first, got)
		}
	}
}

func TestSlowScreensAreDropped(t *testing.T) {
	c := &conn{p: &auth.Principal{}, out: make(chan []byte, 1)}
	c.send([]byte("a"))
	c.send([]byte("b"))
	if c.principal() != nil {
		t.Fatal("a full buffer must sign the screen out")
	}
}
