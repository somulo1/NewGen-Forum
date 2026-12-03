package server_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"callcenter/internal/auth"
	"callcenter/internal/routing"
	"callcenter/internal/testenv"
)

func TestExtensionsAndDevicesAdmin(t *testing.T) {
	e := testenv.New(t)
	o := e.NewOrg("1001", "1002")
	if got := e.Must(200, "GET", "/v1/admin/org", o.Admin, nil); got["slug"] != o.Slug || got["record_calls"] != false {
		t.Fatalf("org: %v", got)
	}
	ext := o.People["1002"].ExtID
	e.Must(404, "PATCH", "/v1/admin/extensions/nope", o.Admin, map[string]any{})
	e.Must(404, "PATCH", "/v1/admin/extensions/"+uuid.NewString(), o.Admin, map[string]any{"display_name": "Ghost"})
	e.Must(409, "PATCH", "/v1/admin/extensions/"+ext, o.Admin, map[string]any{"number": "1001"})
	up := e.Must(200, "PATCH", "/v1/admin/extensions/"+ext, o.Admin, map[string]any{"display_name": "Night desk", "active": false, "direct_did": o.DIDID})
	if up["display_name"] != "Night desk" || up["active"] != false || up["direct_did"] != o.DIDID {
		t.Fatalf("update: %v", up)
	}
	e.Must(200, "PATCH", "/v1/admin/extensions/"+ext, o.Admin, map[string]any{"clear_direct_did": true, "active": true})

	devs := e.Must(200, "GET", "/v1/admin/extensions/"+ext+"/devices", o.Admin, nil)["devices"].([]any)
	if len(devs) != 1 {
		t.Fatalf("devices: %v", devs)
	}
	e.Must(404, "GET", "/v1/admin/extensions/nope/devices", o.Admin, nil)
	dev := devs[0].(map[string]any)["id"].(string)
	e.Must(404, "DELETE", "/v1/admin/devices/nope", o.Admin, nil)
	e.Must(204, "DELETE", "/v1/admin/devices/"+dev, o.Admin, nil)
	e.Must(410, "POST", "/v1/me/devices/"+dev+"/credentials", o.People["1002"].Token, nil)

	other := e.NewOrg()
	e.Must(404, "DELETE", "/v1/admin/extensions/"+ext, other.Admin, nil)
	e.Must(404, "DELETE", "/v1/admin/extensions/nope", o.Admin, nil)
	e.Must(204, "DELETE", "/v1/admin/extensions/"+ext, o.Admin, nil)
	e.Must(404, "DELETE", "/v1/admin/extensions/"+ext, o.Admin, nil)
}

func TestOpeningHoursQueuesAndNumbersAdmin(t *testing.T) {
	e := testenv.New(t)
	o := e.NewOrg("1001")
	e.Must(400, "POST", "/v1/routing/hours", o.Admin, map[string]any{"name": ""})
	e.Must(400, "POST", "/v1/routing/hours", o.Admin, map[string]any{"name": "Bad", "weekly": map[string]any{"mon": [][]string{{"17:00", "08:00"}}}})
	e.Must(400, "POST", "/v1/routing/hours", o.Admin, map[string]any{"name": "Bad", "holidays": []string{"25/12"}})
	h := e.Must(200, "POST", "/v1/routing/hours", o.Admin, map[string]any{"name": "Office", "weekly": map[string]any{"mon": [][]string{{"08:00", "17:00"}}}})
	hid := h["id"].(string)
	e.Must(200, "PUT", "/v1/routing/hours/"+hid, o.Admin, map[string]any{"name": "Office hours", "holidays": []string{"2026-12-25"}})
	e.Must(404, "PUT", "/v1/routing/hours/"+uuid.NewString(), o.Admin, map[string]any{"name": "Ghost"})
	if list := e.Must(200, "GET", "/v1/routing/hours", o.Admin, nil)["hours"].([]any); len(list) != 1 {
		t.Fatalf("hours: %v", list)
	}
	e.Must(404, "DELETE", "/v1/routing/hours/nope", o.Admin, nil)
	e.Must(204, "DELETE", "/v1/routing/hours/"+hid, o.Admin, nil)
	e.Must(404, "DELETE", "/v1/routing/hours/"+hid, o.Admin, nil)

	q := e.Must(200, "POST", "/v1/routing/queues", o.Admin, map[string]any{"name": "Care", "members": []string{o.People["1001"].ExtID}})
	qid := q["id"].(string)
	e.Must(400, "POST", "/v1/routing/queues", o.Admin, map[string]any{"name": "Bad", "strategy": "random"})
	e.Must(409, "POST", "/v1/routing/queues", o.Admin, map[string]any{"name": "Care"})
	e.Must(400, "POST", "/v1/routing/queues", o.Admin, map[string]any{"name": "Foreign", "members": []string{uuid.NewString()}})
	if list := e.Must(200, "GET", "/v1/routing/queues", o.Admin, nil)["queues"].([]any); len(list) != 1 {
		t.Fatalf("queues: %v", list)
	}
	e.Must(204, "PUT", "/v1/routing/numbers/"+o.DIDID, o.Admin, map[string]any{"label": "Main", "route": map[string]any{"type": "queue", "queue_id": qid}})
	e.Must(409, "DELETE", "/v1/routing/queues/"+qid, o.Admin, nil)
	nums := e.Must(200, "GET", "/v1/routing/numbers", o.Admin, nil)["numbers"].([]any)
	if len(nums) != 1 || nums[0].(map[string]any)["e164"] != o.DID {
		t.Fatalf("numbers: %v", nums)
	}
	e.Must(204, "PUT", "/v1/routing/numbers/"+o.DIDID, o.Admin, map[string]any{"label": "Main", "route": map[string]any{"type": "none"}})
	e.Must(404, "DELETE", "/v1/routing/queues/nope", o.Admin, nil)
	e.Must(204, "DELETE", "/v1/routing/queues/"+qid, o.Admin, nil)
	e.Must(404, "DELETE", "/v1/routing/queues/"+qid, o.Admin, nil)
	e.Must(403, "GET", "/v1/routing/queues", e.Token(uuid.New(), o.ID, auth.Use), nil)
}

func TestOpeningHoursTimetable(t *testing.T) {
	nbo, _ := time.LoadLocation("Africa/Nairobi")
	h := routing.Hours{Weekly: map[string][][2]string{"mon": {{"08:00", "12:00"}, {"13:00", "17:00"}}}, Holidays: []string{"2026-12-07"}}
	at := func(s string) time.Time { t, _ := time.ParseInLocation("2006-01-02 15:04", s, nbo); return t }
	for when, open := range map[string]bool{
		"2026-11-30 08:00": true, "2026-11-30 12:30": false, "2026-11-30 16:59": true, "2026-11-30 17:00": false,
		"2026-12-01 09:00": false, "2026-12-07 09:00": false,
	} {
		if h.Open(at(when), nbo) != open {
			t.Errorf("%s: want open=%v", when, open)
		}
	}
	if (&routing.Hours{Weekly: map[string][][2]string{"funday": nil}}).Validate() == nil {
		t.Fatal("unknown day accepted")
	}
}
