package engine_test

import (
	"strings"
	"testing"
	"time"

	"callcenter/internal/calls"
	"callcenter/internal/engine/ari"
	"callcenter/internal/testenv"
)

type orgT = testenv.Org

func (r *rig) queue(t *testing.T, o *orgT, body map[string]any) {
	t.Helper()
	q := r.e.Must(200, "POST", "/v1/routing/queues", o.Admin, body)
	r.e.Must(204, "PUT", "/v1/routing/numbers/"+o.DIDID, o.Admin, map[string]any{"route": map[string]any{"type": "queue", "queue_id": q["id"]}})
}

func (f *fakeARI) lastCreate() string {
	for i := len(f.log) - 1; i >= 0; i-- {
		if strings.HasPrefix(f.log[i], "create ") {
			return f.log[i]
		}
	}
	return ""
}

func (r *rig) newLegs(from int) []string { return append([]string{}, r.ari.legs[from:]...) }

func (r *rig) rang(t *testing.T, o *orgT, ext string, legs []string) {
	t.Helper()
	if len(legs) != 1 {
		t.Fatalf("want one agent rung, got %d legs", len(legs))
	}
	r.ari.has(t, "create PJSIP/kamailio/sip:"+ext+"@"+o.Slug+".sip.test")
}

func TestQueueRingsReadyAgentsInTurnAndOverflows(t *testing.T) {
	r := newRig(t)
	o := r.e.NewOrg("1001", "1002")
	a, b := o.People["1001"], o.People["1002"]
	r.queue(t, o, map[string]any{"name": "Support", "strategy": "longest_idle", "ring_sec": 10, "max_wait_sec": 60, "wrap_sec": 5,
		"members": []string{a.ExtID, b.ExtID}})

	r.start("inbound", &ari.Channel{ID: "q-1", Caller: ari.Party{Number: "+254712000001"}, Vars: map[string]string{"HUB_DID": o.DID}})
	r.ari.has(t, "answer q-1")
	r.ari.has(t, "moh q-1 true")
	first := r.newLegs(0)
	r.rang(t, o, "1001", first)

	r.dial(first[0], "NOANSWER") // 1001 lets it ring out: paused, the caller goes back to waiting
	r.gone(first[0], 19)
	n := len(r.ari.legs)
	r.e.Engine.Tick(r.ctx, "ast1")
	second := r.newLegs(n)
	if len(second) != 1 || !strings.Contains(r.ari.lastCreate(), "sip:1002@") {
		t.Fatalf("the next agent should ring: %q", r.ari.lastCreate())
	}
	r.dial(second[0], "ANSWER")
	r.ari.has(t, "moh q-1 false")
	r.ari.has(t, "bridge q-1,"+second[0])
	if c := r.lastCall(t, o.ID); c.Status != calls.Talking || *c.Person != b.ID {
		t.Fatalf("answered by: %+v", c)
	}

	r.start("inbound", &ari.Channel{ID: "q-2", Vars: map[string]string{"HUB_DID": o.DID}})
	n = len(r.ari.legs)
	r.e.Engine.Tick(r.ctx, "ast1")
	if len(r.newLegs(n)) != 0 {
		t.Fatal("1001 is paused and 1002 is talking: nobody should ring")
	}
	r.e.Mini.FastForward(16 * time.Second)
	r.e.Engine.Tick(r.ctx, "ast1")
	r.rang(t, o, "1001", r.newLegs(n))

	r.gone(second[0], 16) // the first call ends; 1002 wraps up
	r.gone("q-1", 16)
	if v, _ := r.e.R.Get(r.ctx, "cc:agent:"+b.ExtID).Result(); v != "wrap" {
		t.Fatalf("1002 after a queue call: %q", v)
	}

	r.start("inbound", &ari.Channel{ID: "q-3", Vars: map[string]string{"HUB_DID": o.DID}})
	r.e.Now = r.e.Now.Add(2 * time.Minute)
	r.e.Engine.Tick(r.ctx, "ast1") // nobody was free for longer than the queue's longest wait
	r.ari.has(t, "moh q-3 false")
	r.ari.has(t, "play q-3 sound:vm-nobodyavail")
	r.ev("PlaybackFinished", nil, func(e *ari.Event) {
		e.Playback = &struct {
			ID string `json:"id"`
		}{ID: "pb-" + r.lastCall(t, o.ID).ID.String()}
	})
	r.gone("q-3", 16)
	if c := r.lastCall(t, o.ID); c.Result != "queue_timeout" {
		t.Fatalf("result %q", c.Result)
	}
}

func TestHoldAndTransfer(t *testing.T) {
	r := newRig(t)
	o := r.e.NewOrg("1001", "1002")
	a, b := o.People["1001"], o.People["1002"]
	r.e.Must(204, "PUT", "/v1/me/status", b.Token, map[string]any{"status": "away"})
	r.start("inbound", &ari.Channel{ID: "c-1", Caller: ari.Party{Number: "+254712000009"}, Vars: map[string]string{"HUB_DID": o.DID}})
	leg := r.ari.legs[0]
	c := r.lastCall(t, o.ID)
	r.e.Must(409, "POST", "/v1/calls/"+c.ID.String()+"/hold", o.Admin, nil) // still ringing
	r.dial(leg, "ANSWER")

	r.e.Must(202, "POST", "/v1/calls/"+c.ID.String()+"/hold", a.Token, nil)
	r.e.Engine.Command(r.ctx, "ast1", c.ID, a.ID, "hold", "")
	r.ari.has(t, "leave c-1")
	r.ari.has(t, "moh c-1 true")
	r.e.Engine.Command(r.ctx, "ast1", c.ID, a.ID, "resume", "")
	r.ari.has(t, "moh c-1 false")
	r.ari.has(t, "join c-1")

	r.e.Must(400, "POST", "/v1/calls/"+c.ID.String()+"/transfer", a.Token, map[string]any{"to": "+254712000009"})
	r.e.Engine.Command(r.ctx, "ast1", c.ID, a.ID, "transfer", "1002") // 1002 is away: nothing changes
	r.ari.has(t, "bridge c-1,"+leg)
	if len(r.ari.legs) != 1 {
		t.Fatal("an away agent was rung")
	}

	r.e.Must(204, "PUT", "/v1/me/status", b.Token, map[string]any{"status": "available"})
	r.e.Engine.Command(r.ctx, "ast1", c.ID, a.ID, "transfer", "1002")
	target := r.ari.legs[1]
	r.ari.has(t, "hangup "+leg+" normal")
	r.gone(leg, 16)
	r.dial(target, "ANSWER")
	r.ari.has(t, "bridge c-1,"+target)
	got := r.lastCall(t, o.ID)
	if got.Status != calls.Talking || *got.Person != b.ID {
		t.Fatalf("after transfer: %+v", got)
	}
	if ok, _ := r.e.R.Exists(r.ctx, "cc:agent:"+a.ExtID).Result(); ok != 0 {
		t.Fatal("the transferring agent is still busy")
	}
	r.gone(target, 16)
	r.gone("c-1", 16)
	if got := r.lastCall(t, o.ID); got.Result != "answered" || got.HungUpBy != "agent" {
		t.Fatalf("ended: %+v", got)
	}
}

func TestQueueOverflowsToOtherExtensions(t *testing.T) {
	r := newRig(t)
	o := r.e.NewOrg("1001", "1002", "1003")
	r.e.Must(204, "PUT", "/v1/me/status", o.People["1001"].Token, map[string]any{"status": "away"})
	r.e.Must(204, "PUT", "/v1/me/status", o.People["1003"].Token, map[string]any{"status": "away"})
	r.queue(t, o, map[string]any{"name": "Sales", "max_wait_sec": 30, "members": []string{o.People["1001"].ExtID},
		"overflow": map[string]any{"action": "extensions", "targets": []string{o.People["1002"].ExtID, o.People["1003"].ExtID}}})
	r.start("inbound", &ari.Channel{ID: "ov-1", Vars: map[string]string{"HUB_DID": o.DID}})
	if len(r.ari.legs) != 0 {
		t.Fatal("the only member is away")
	}
	r.e.Now = r.e.Now.Add(time.Minute)
	r.e.Engine.Tick(r.ctx, "ast1")
	r.rang(t, o, "1002", r.newLegs(0))
	r.ari.has(t, "moh ov-1 false")
}
