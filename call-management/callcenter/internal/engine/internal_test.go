package engine_test

import (
	"testing"
)

func TestColleaguesCallEachOthersExtensions(t *testing.T) {
	r := newRig(t)
	o := r.e.NewOrg("1001", "1002", "1003")
	a := o.People["1001"]
	r.e.Must(400, "POST", "/v1/calls", a.Token, map[string]any{"to": "1001"})
	r.e.Must(204, "PUT", "/v1/me/status", o.People["1003"].Token, map[string]any{"status": "dnd"})

	ok := r.e.Must(201, "POST", "/v1/calls", a.Token, map[string]any{"to": "1002"})
	if ok["to"] != "1002" || ok["caller_id"] != "1001" {
		t.Fatalf("approval: %v", ok)
	}
	r.start("outbound", outboundChannel("int-1", a, ok["call_id"].(string), "1002"))
	r.ari.has(t, "create PJSIP/kamailio/sip:1002@"+o.Slug+".sip.test")
	r.ari.has(t, "set CALLERID(num)=1001")
	leg := r.ari.legs[len(r.ari.legs)-1]
	r.dial(leg, "ANSWER")
	r.ari.has(t, "bridge int-1,"+leg)
	r.gone(leg, 16)
	r.gone("int-1", 16)
	if c := r.lastCall(t, o.ID); c.Result != "answered" || c.Trunk != nil {
		t.Fatalf("internal call: %+v", c)
	}

	busy := r.e.Must(201, "POST", "/v1/calls", a.Token, map[string]any{"to": "1003"})
	r.start("outbound", outboundChannel("int-2", a, busy["call_id"].(string), "1003"))
	r.ari.has(t, "hangup int-2 busy") // 1003 does not want calls
	r.gone("int-2", 17)
	if c := r.lastCall(t, o.ID); c.Result != "busy" {
		t.Fatalf("busy colleague: %+v", c)
	}
}
