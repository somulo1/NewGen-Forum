package server_test

import (
	"context"
	"crypto/ed25519"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"callcenter/internal/auth"
	"callcenter/internal/testenv"
)

func TestTokensAndPermissions(t *testing.T) {
	e := testenv.New(t)
	o := e.NewOrg("1001")
	e.Must(401, "GET", "/v1/me", "", nil)
	e.Must(403, "GET", "/v1/admin/extensions", o.People["1001"].Token, nil)

	_, other, _ := ed25519.GenerateKey(nil)
	forged, _ := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.MapClaims{"iss": "hub", "aud": "callcenter", "sub": uuid.NewString(),
		"org": o.ID.String(), "perms": []string{auth.Admin}, "iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix()}).SignedString(other)
	e.Must(401, "GET", "/v1/admin/extensions", forged, nil)

	long, _ := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.MapClaims{"iss": "hub", "aud": "callcenter", "sub": uuid.NewString(),
		"org": o.ID.String(), "perms": []string{auth.Admin}, "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()}).SignedString(e.Key)
	e.Must(401, "GET", "/v1/admin/extensions", long, nil) // longer-lived than Hub ever issues
	req := httptest.NewRequest("PUT", "/internal/ops/trunks/x", strings.NewReader(`{"endpoint":"x","active":true}`))
	rec := httptest.NewRecorder()
	e.Internal.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("operator API without the internal token: %d", rec.Code)
	}
}

func TestOrganisationsAreSeparated(t *testing.T) {
	e := testenv.New(t)
	a, b := e.NewOrg("1001"), e.NewOrg("1001")
	list := e.Must(200, "GET", "/v1/admin/extensions", b.Admin, nil)["extensions"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["id"] == a.People["1001"].ExtID {
		t.Fatalf("organisation b sees %v", list)
	}
	e.Must(404, "PATCH", "/v1/admin/extensions/"+a.People["1001"].ExtID, b.Admin, map[string]any{"active": false})
	e.Must(400, "PUT", "/v1/routing/numbers/"+b.DIDID, b.Admin, map[string]any{"route": map[string]any{"type": "extensions", "targets": []string{a.People["1001"].ExtID}}})
	e.Must(404, "PUT", "/v1/routing/numbers/"+a.DIDID, b.Admin, map[string]any{"route": map[string]any{"type": "none"}})
	e.Must(409, "PUT", "/v1/admin/org", b.Admin, map[string]any{"slug": a.Slug, "country": "KE", "timezone": "Africa/Nairobi"})
	e.Must(409, "POST", "/v1/admin/extensions", a.Admin, map[string]any{"number": "1001", "display_name": "Twin"})
}

func TestDevicesAndTheEdgeCheck(t *testing.T) {
	e := testenv.New(t)
	o := e.NewOrg("1001", "1002")
	p := o.People["1001"]
	check := func(q string) (int, string) {
		req := httptest.NewRequest("GET", "/internal/sip/device?"+q, nil)
		req.Header.Set("X-Internal-Token", e.Cfg.InternalTk)
		rec := httptest.NewRecorder()
		e.Internal.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	code, body := check("au=" + p.SIPUser + "&user=1001&domain=" + p.Domain)
	if code != 200 || !strings.Contains(body, "ext=1001") || !strings.Contains(body, "org="+o.ID.String()) {
		t.Fatalf("valid device refused: %d %s", code, body)
	}
	if code, _ := check("au=" + p.SIPUser + "&user=1002&domain=" + p.Domain); code != 403 {
		t.Fatal("a device may not register as another extension")
	}
	if code, _ := check("au=" + p.SIPUser + "&user=1001&domain=other.sip.test"); code != 403 {
		t.Fatal("a device may not use another organisation's domain")
	}
	if code, _ := check("au=1:" + p.DeviceID); code != 403 {
		t.Fatal("expired credentials accepted")
	}
	for range 2 {
		e.Must(201, "POST", "/v1/me/devices", p.Token, map[string]any{"kind": "app", "label": "phone"})
	}
	e.Must(409, "POST", "/v1/me/devices", p.Token, map[string]any{"kind": "app", "label": "one too many"})
	e.Must(204, "DELETE", "/v1/me/devices/"+p.DeviceID, p.Token, nil)
	if code, _ := check("dev=" + p.DeviceID); code != 403 {
		t.Fatal("a signed-out device still passes")
	}
	e.Must(410, "POST", "/v1/me/devices/"+p.DeviceID+"/credentials", p.Token, nil)
	me := e.Must(200, "GET", "/v1/me", p.Token, nil)
	if me["sip_uri"] != "sip:1001@"+p.Domain || len(me["devices"].([]any)) != 2 {
		t.Fatalf("me: %v", me)
	}
}

func TestOutboundChecks(t *testing.T) {
	e := testenv.New(t)
	o := e.NewOrg("1001")
	p := o.People["1001"]
	ok := e.Must(201, "POST", "/v1/calls", p.Token, map[string]any{"to": "0712 345 678"})
	if ok["to"] != "+254712345678" || ok["caller_id"] != o.DID {
		t.Fatalf("approved call: %v", ok)
	}
	e.Must(400, "POST", "/v1/calls", p.Token, map[string]any{"to": "07123"})
	e.Must(403, "POST", "/v1/calls", p.Token, map[string]any{"to": "+44 20 7946 0958"})
	e.Must(403, "POST", "/v1/calls", p.Token, map[string]any{"to": "0900 123 456"})
	var refusals int
	_ = e.St.Owner.QueryRow(context.Background(), `select count(*) from cc.audit_events where org_id = $1 and action = 'call.refused'`, o.ID).Scan(&refusals)
	if refusals != 2 {
		t.Fatalf("refusals logged: %d", refusals)
	}
	for range 5 {
		e.Must(201, "POST", "/v1/calls", p.Token, map[string]any{"to": "0712345678"})
	}
	e.Must(429, "POST", "/v1/calls", p.Token, map[string]any{"to": "0712345678"})

	list := e.Must(200, "GET", "/v1/calls", p.Token, nil)["calls"].([]any)
	if len(list) != 6 {
		t.Fatalf("own history: %d calls", len(list))
	}
	other := e.Token(uuid.New(), o.ID, auth.Use)
	if l := e.Must(200, "GET", "/v1/calls?scope=org", other, nil)["calls"].([]any); len(l) != 0 {
		t.Fatal("a person without supervise sees others' calls")
	}
	if l := e.Must(200, "GET", "/v1/calls?scope=org&size=4", o.Admin, nil); len(l["calls"].([]any)) != 4 || l["next"] == nil {
		t.Fatalf("supervisor page: %v", l)
	}
	e.Must(404, "GET", "/v1/calls/"+ok["call_id"].(string), other, nil)
	e.Must(202, "POST", "/v1/calls/"+ok["call_id"].(string)+"/hangup", p.Token, nil)
	if c := e.Must(200, "GET", "/v1/calls/"+ok["call_id"].(string), p.Token, nil); c["status"] != "ended" || c["result"] != "cancelled" {
		t.Fatalf("cancelled before dialling: %v", c)
	}
}

func TestHoursValidation(t *testing.T) {
	e := testenv.New(t)
	o := e.NewOrg()
	e.Must(400, "POST", "/v1/routing/hours", o.Admin, map[string]any{"name": "Bad", "weekly": map[string]any{"mon": [][]string{{"17:00", "08:00"}}}})
	e.Must(400, "POST", "/v1/routing/hours", o.Admin, map[string]any{"name": "Bad", "weekly": map[string]any{"funday": [][]string{{"08:00", "17:00"}}}})
	h := e.Must(200, "POST", "/v1/routing/hours", o.Admin, map[string]any{"name": "Office", "weekly": map[string]any{"mon": [][]string{{"08:00", "17:00"}}}, "holidays": []string{"2026-12-25"}})
	if h["id"] == nil {
		t.Fatal("no id")
	}
}

func TestOrganisationBrakes(t *testing.T) {
	e := testenv.New(t)
	o := e.NewOrg("1001", "1002")
	a, b := o.People["1001"], o.People["1002"]
	rules := e.Must(200, "GET", "/v1/admin/outbound-rules", o.Admin, nil)
	if rules["allow"].(map[string]any)["international"] != false {
		t.Fatalf("international is off by default: %v", rules)
	}
	e.Must(400, "PUT", "/v1/admin/outbound-rules", o.Admin, map[string]any{"allow": map[string]bool{"satellite": true}, "per_person_per_min": 5, "org_per_min": 3})
	e.Must(403, "PUT", "/v1/admin/outbound-rules", a.Token, map[string]any{})
	e.Must(200, "PUT", "/v1/admin/outbound-rules", o.Admin, map[string]any{"allow": map[string]bool{"mobile": true, "international": true},
		"per_person_per_min": 5, "org_per_min": 3, "intl_per_day": 1})
	e.Must(201, "POST", "/v1/calls", a.Token, map[string]any{"to": "+44 20 7946 0958"})
	e.Must(429, "POST", "/v1/calls", b.Token, map[string]any{"to": "+44 20 7946 0959"}) // one international call a day
	e.Must(201, "POST", "/v1/calls", b.Token, map[string]any{"to": "0712345678"})
	e.Must(429, "POST", "/v1/calls", a.Token, map[string]any{"to": "0712345679"})  // the organisation's 4th call this minute
	e.Must(403, "POST", "/v1/calls", a.Token, map[string]any{"to": "020 1234567"}) // landlines now off
}
