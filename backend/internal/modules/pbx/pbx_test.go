package pbx_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"hub/internal/realtime"
	"hub/internal/testkit"
)

func TestPassFollowsTheWidgetAndRights(t *testing.T) {
	t.Setenv("HUB_PBX_URL", "https://calls.example.com")
	e := testkit.New(t)
	ownerU, slug := e.NewOrg("Olivia Owner")
	sam := e.Join(ownerU, slug, "Sam", "staff")
	e.MustDo(403, "POST", "/pbx/token", nil, ownerU.Access) // the widget is off

	e.MustDo(204, "PUT", "/settings/widgets", map[string]any{"pbx": map[string]any{"enabled": true, "title": "Calls"}}, ownerU.Access)
	e.MustDo(403, "POST", "/pbx/token", nil, sam.Access) // staff do not hold "Use phone"

	out := e.MustDo(200, "POST", "/pbx/token", nil, ownerU.Access)
	pub := ed25519.NewKeyFromSeed(e.A.Cfg.PBXSeed).Public()
	claims := jwt.MapClaims{}
	if _, err := jwt.ParseWithClaims(out["token"].(string), claims, func(*jwt.Token) (any, error) { return pub, nil },
		jwt.WithValidMethods([]string{"EdDSA"}), jwt.WithAudience("callcenter"), jwt.WithIssuer("hub")); err != nil {
		t.Fatal(err)
	}
	if claims["org"] != e.OrgID(slug) || out["url"] != "https://calls.example.com" {
		t.Fatalf("pass: %v %v", claims, out)
	}
	perms := map[string]bool{}
	for _, p := range claims["perms"].([]any) {
		perms[p.(string)] = true
	}
	if !perms["calls.use"] || !perms["calls.admin"] {
		t.Fatalf("the owner's permissions: %v", claims["perms"])
	}
}

func TestRingWakesThePersonOnly(t *testing.T) {
	token := strings.Repeat("r", 40)
	t.Setenv("HUB_PBX_RING_TOKEN", token)
	e := testkit.New(t)
	ownerU, slug := e.NewOrg("Olivia Owner")
	sam := e.Join(ownerU, slug, "Sam", "staff")
	got := make(chan realtime.Event, 4)
	e.A.OnPublish = func(_ context.Context, ev realtime.Event) {
		if ev.Type == "pbx.ringing" {
			got <- ev
		}
	}
	call := uuid.NewString()
	ring := func(tok string, body map[string]any) int {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", e.Srv.URL+"/v1/pbx/ring", bytes.NewReader(b))
		req.Header.Set("X-Ring-Token", tok)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	body := map[string]any{"org": e.OrgID(slug), "person": sam.Person, "call": call, "from": "+254700000001"}
	if c := ring("wrong", body); c != 403 {
		t.Fatalf("wrong token: %d", c)
	}
	if c := ring(token, map[string]any{"org": e.OrgID(slug), "person": uuid.NewString(), "call": call}); c != 404 {
		t.Fatalf("unknown person: %d", c)
	}
	if c := ring(token, map[string]any{"org": e.OrgID(slug), "person": sam.Person, "call": call, "from": "<script>"}); c != 400 {
		t.Fatalf("bad caller: %d", c)
	}
	if c := ring(token, body); c != 202 {
		t.Fatalf("ring: %d", c)
	}
	select {
	case ev := <-got:
		if ev.Channel != realtime.AcctChannel(uuid.MustParse(sam.Acct)) || !strings.Contains(string(ev.Data), call) {
			t.Fatalf("event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no ringing event")
	}
}
