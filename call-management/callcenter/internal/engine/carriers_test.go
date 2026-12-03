package engine_test

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"callcenter/internal/engine/ari"
)

// carrierIP is a public test address no earlier run used (the test database keeps every run's trunks).
func carrierIP() string {
	return fmt.Sprintf("2001:db8:%x:%x::1", rand.IntN(0xffff), rand.IntN(0xffff))
}

func TestOwnCarrierTrunkIsCheckedAndProvisioned(t *testing.T) {
	r := newRig(t)
	o := r.e.NewOrg("1001")
	ip := carrierIP()
	bad := []map[string]any{
		{"name": "Inside", "host": "inside.example", "port": 5061, "transport": "tls", "inbound_ips": []string{"203.0.113.10"}},
		{"name": "Private", "host": "10.1.2.3", "port": 5061, "transport": "tls", "inbound_ips": []string{"203.0.113.10"}},
		{"name": "Wide", "host": "sip.carrier.example", "port": 5061, "transport": "tls", "inbound_ips": []string{"203.0.0.0/16"}},
		{"name": "Nowhere", "host": "sip.carrier.example", "port": 5061, "transport": "tls"},
		{"name": "No pass", "host": "sip.carrier.example", "port": 5061, "transport": "tls", "register": true, "username": "acme"},
		{"name": "Odd", "host": "sip.carrier.example", "port": 5061, "transport": "sctp", "inbound_ips": []string{"203.0.113.10"}},
	}
	for _, b := range bad {
		r.e.Must(400, "POST", "/v1/admin/trunks", o.Admin, b)
	}
	tr := r.e.Must(200, "POST", "/v1/admin/trunks", o.Admin, map[string]any{"name": "Acme", "host": "sip.carrier.example", "port": 5061,
		"transport": "tls", "register": true, "username": "acme", "password": "s3cret-pass", "inbound_ips": []string{ip}})
	ep := tr["endpoint"].(string)
	if tr["password"] != nil || tr["has_password"] != true {
		t.Fatalf("the password must never come back: %v", tr)
	}
	r.ari.has(t, "put auth "+ep+"-auth")
	r.ari.has(t, "put endpoint "+ep)
	r.ari.has(t, "put identify "+ep)
	r.ari.has(t, "put registration "+ep)
	var sealed []byte
	if err := r.e.St.Owner.QueryRow(r.ctx, `select secret_enc from cc.trunks where endpoint = $1`, ep).Scan(&sealed); err != nil || string(sealed) == "s3cret-pass" {
		t.Fatalf("password stored in the clear: %v", err)
	}

	other := r.e.NewOrg()
	r.e.Must(409, "POST", "/v1/admin/trunks", other.Admin, map[string]any{"name": "Same carrier", "host": "sip.carrier.example", "port": 5060,
		"transport": "udp", "inbound_ips": []string{ip}})
	r.e.Must(404, "PUT", "/v1/admin/trunks/"+tr["id"].(string), other.Admin, map[string]any{"name": "Mine now", "host": "sip.carrier.example",
		"port": 5061, "transport": "tls", "inbound_ips": []string{carrierIP()}})
	list := r.e.Must(200, "GET", "/v1/admin/trunks", other.Admin, nil)["trunks"].([]any)
	if len(list) != 0 {
		t.Fatalf("another organisation's trunks are visible: %v", list)
	}

	r.e.Must(200, "PUT", "/v1/admin/trunks/"+tr["id"].(string), o.Admin, map[string]any{"name": "Acme", "host": "sip.carrier.example", "port": 5061,
		"transport": "tls", "register": true, "username": "acme", "inbound_ips": []string{ip}, "active": false})
	r.ari.has(t, "drop endpoint "+ep)
	if err := r.e.Carriers.Sync(r.ctx, r.ari); err != nil {
		t.Fatal(err)
	}
}

func TestOwnNumberIsVerifiedThroughItsTrunkBeforeUse(t *testing.T) {
	r := newRig(t)
	o := r.e.NewOrg("1001")
	tr := r.e.Must(200, "POST", "/v1/admin/trunks", o.Admin, map[string]any{"name": "Acme", "host": "sip.carrier.example", "port": 5060,
		"transport": "udp", "inbound_ips": []string{carrierIP()}})
	ep := tr["endpoint"].(string)
	num := fmt.Sprintf("+2547%08d", rand.IntN(1e8))
	r.e.Must(400, "POST", "/v1/admin/numbers", o.Admin, map[string]any{"e164": "0700", "trunk_id": tr["id"]})
	r.e.Must(400, "POST", "/v1/admin/numbers", r.e.NewOrg().Admin, map[string]any{"e164": num, "trunk_id": tr["id"]})
	n := r.e.Must(201, "POST", "/v1/admin/numbers", o.Admin, map[string]any{"e164": num, "trunk_id": tr["id"], "label": "Own line"})
	r.e.Must(409, "POST", "/v1/admin/numbers", o.Admin, map[string]any{"e164": num, "trunk_id": tr["id"]})

	agent := o.People["1001"]
	r.e.Must(400, "POST", "/v1/calls", agent.Token, map[string]any{"to": "0712345678", "as": n["id"]}) // not verified yet

	call := func(id, via string) { // a call to the number arriving on a trunk
		r.start("inbound", &ari.Channel{ID: id, Caller: ari.Party{Number: "+254712000999"}, Vars: map[string]string{"HUB_DID": num, "HUB_TRUNK": via}})
	}
	call("byoc-1", ep)
	r.ari.has(t, "hangup byoc-1 unallocated") // no check open
	r.e.Must(202, "POST", "/v1/admin/numbers/"+n["id"].(string)+"/verify", o.Admin, nil)
	call("byoc-2", o.Trunk)
	r.ari.has(t, "hangup byoc-2 unallocated") // a platform trunk cannot verify it
	call("byoc-3", ep)
	r.ari.has(t, "play byoc-3 sound:auth-thankyou")
	r.ev("PlaybackFinished", nil, func(e *ari.Event) {
		e.Playback = &struct {
			ID string `json:"id"`
		}{ID: "pb-" + r.lastCall(t, o.ID).ID.String()}
	})
	r.gone("byoc-3", 16)
	if c := r.lastCall(t, o.ID); c.Result != "number_verified" {
		t.Fatalf("verification call: %+v", c)
	}
	r.e.Must(409, "POST", "/v1/admin/numbers/"+n["id"].(string)+"/verify", o.Admin, nil)
	nums := r.e.Must(200, "GET", "/v1/admin/numbers", o.Admin, nil)["numbers"].([]any)
	if len(nums) != 2 {
		t.Fatalf("numbers: %v", nums)
	}

	ok := r.e.Must(201, "POST", "/v1/calls", agent.Token, map[string]any{"to": "0712345678", "as": n["id"]})
	if ok["caller_id"] != num {
		t.Fatalf("caller id: %v", ok)
	}
	r.start("outbound", &ari.Channel{ID: "dev-byoc", Dialplan: struct {
		Exten string `json:"exten"`
	}{Exten: ok["to"].(string)}, Vars: map[string]string{"HUB_CALL": ok["call_id"].(string), "HUB_DEVICE": agent.DeviceID}})
	r.ari.has(t, "create PJSIP/"+ok["to"].(string)+"@"+ep) // its own trunk only, never the platform's

	call("byoc-4", o.Trunk)
	r.ari.has(t, "hangup byoc-4 unallocated") // the number only arrives through its own trunk
	r.e.Must(409, "DELETE", "/v1/admin/trunks/"+tr["id"].(string), o.Admin, nil)
	r.e.Must(404, "DELETE", "/v1/admin/numbers/"+o.DIDID, o.Admin, nil) // platform numbers are the operator's
	r.e.Must(204, "DELETE", "/v1/admin/numbers/"+n["id"].(string), o.Admin, nil)
	r.e.Must(204, "DELETE", "/v1/admin/trunks/"+tr["id"].(string), o.Admin, nil)
	r.ari.has(t, "drop registration "+ep)
}
