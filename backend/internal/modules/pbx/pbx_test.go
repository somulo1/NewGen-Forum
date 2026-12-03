package pbx_test

import (
	"crypto/ed25519"
	"testing"

	"github.com/golang-jwt/jwt/v5"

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
