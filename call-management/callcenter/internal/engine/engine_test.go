package engine_test

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"callcenter/internal/calls"
	"callcenter/internal/engine/ari"
	"callcenter/internal/testenv"
)

// fakeARI records every command the engine sends to Asterisk.
type fakeARI struct {
	mu   sync.Mutex
	log  []string
	legs []string // channels created, in order
}

func (f *fakeARI) rec(s string) { f.mu.Lock(); f.log = append(f.log, s); f.mu.Unlock() }

func (f *fakeARI) Create(_ context.Context, id, endpoint string, _ ...string) error {
	f.mu.Lock()
	f.legs = append(f.legs, id)
	f.log = append(f.log, "create "+endpoint)
	f.mu.Unlock()
	return nil
}
func (f *fakeARI) SetVar(_ context.Context, ch, n, v string) error {
	f.rec("set " + n + "=" + v)
	return nil
}
func (f *fakeARI) Dial(_ context.Context, ch, caller string, t int) error {
	f.rec(fmt.Sprintf("dial %s %d", ch, t))
	return nil
}
func (f *fakeARI) Answer(_ context.Context, ch string) error { f.rec("answer " + ch); return nil }
func (f *fakeARI) Ring(_ context.Context, ch string) error   { f.rec("ring " + ch); return nil }
func (f *fakeARI) Hangup(_ context.Context, ch, reason string) error {
	f.rec("hangup " + ch + " " + reason)
	return nil
}
func (f *fakeARI) Bridge(_ context.Context, id string, chans ...string) error {
	f.rec("bridge " + strings.Join(chans, ","))
	return nil
}
func (f *fakeARI) DestroyBridge(_ context.Context, id string) error { f.rec("unbridge"); return nil }
func (f *fakeARI) Play(_ context.Context, ch, id, media string) error {
	f.rec("play " + ch + " " + media)
	return nil
}
func (f *fakeARI) MOH(_ context.Context, ch string, on bool) error {
	f.rec(fmt.Sprintf("moh %s %v", ch, on))
	return nil
}
func (f *fakeARI) Join(_ context.Context, br, ch string) error     { f.rec("join " + ch); return nil }
func (f *fakeARI) Leave(_ context.Context, br, ch string) error    { f.rec("leave " + ch); return nil }
func (f *fakeARI) Channels(context.Context) ([]ari.Channel, error) { return nil, nil }
func (f *fakeARI) Record(_ context.Context, br, name string) error {
	f.rec("record " + name)
	return nil
}
func (f *fakeARI) RecordChannel(_ context.Context, ch, name string, maxSec int) error {
	f.rec("record " + ch + " " + name)
	return nil
}
func (f *fakeARI) StopPlay(_ context.Context, id string) error { f.rec("stop " + id); return nil }
func (f *fakeARI) Stored(_ context.Context, name string, w io.Writer) error {
	_, err := w.Write([]byte("RIFF audio of " + name))
	return err
}
func (f *fakeARI) DeleteStored(_ context.Context, name string) error {
	f.rec("delete stored " + name)
	return nil
}
func (f *fakeARI) PutConfig(_ context.Context, class, typ, id string, fields []ari.Field) error {
	f.rec("put " + typ + " " + id)
	return nil
}
func (f *fakeARI) DeleteConfig(_ context.Context, class, typ, id string) error {
	f.rec("drop " + typ + " " + id)
	return nil
}
func (f *fakeARI) Events(ctx context.Context, _ chan<- ari.Event) error {
	<-ctx.Done()
	return ctx.Err()
}

func (f *fakeARI) contains(want string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.log {
		if l == want {
			return true
		}
	}
	return false
}

func (f *fakeARI) has(t *testing.T, want string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.log {
		if l == want {
			return
		}
	}
	t.Fatalf("missing %q in\n%s", want, strings.Join(f.log, "\n"))
}

type rig struct {
	e   *testenv.Env
	ari *fakeARI
	ctx context.Context
}

func newRig(t *testing.T) *rig {
	e := testenv.New(t)
	f := &fakeARI{}
	e.Engine.AddNode("ast1", f)
	return &rig{e: e, ari: f, ctx: context.Background()}
}

func (r *rig) ev(typ string, ch *ari.Channel, mod func(*ari.Event)) {
	ev := ari.Event{Type: typ, Channel: ch}
	if mod != nil {
		mod(&ev)
	}
	r.e.Engine.Handle(r.ctx, "ast1", ev)
}

func (r *rig) start(kind string, ch *ari.Channel) {
	r.ev("StasisStart", ch, func(e *ari.Event) { e.Args = []string{kind} })
}
func (r *rig) dial(peer, status string) {
	r.ev("Dial", nil, func(e *ari.Event) { e.Peer, e.DialStatus = &ari.Channel{ID: peer}, status })
}
func (r *rig) gone(ch string, cause int) {
	r.ev("ChannelDestroyed", &ari.Channel{ID: ch}, func(e *ari.Event) { e.Cause = cause })
}

func (r *rig) lastCall(t *testing.T, org uuid.UUID) *calls.Call {
	t.Helper()
	var c calls.Call
	err := r.e.St.Owner.QueryRow(r.ctx, `select id, status, result, hung_up_by, person_id, answered_at is not null
		from cc.calls where org_id = $1 order by started_at desc limit 1`, org).Scan(&c.ID, &c.Status, &c.Result, &c.HungUpBy, &c.Person, new(bool))
	if err != nil {
		t.Fatal(err)
	}
	return &c
}

func TestInboundRingsEveryoneAndJoinsTheFirstToAnswer(t *testing.T) {
	r := newRig(t)
	o := r.e.NewOrg("1001", "1002")
	a := &ari.Channel{ID: "carrier-1", Caller: ari.Party{Number: "+254712000111"}, Vars: map[string]string{"HUB_DID": o.DID}}
	r.start("inbound", a)
	r.ari.has(t, "ring carrier-1")
	r.ari.has(t, "create PJSIP/kamailio/sip:1001@"+o.Slug+".sip.test")
	r.ari.has(t, "create PJSIP/kamailio/sip:1002@"+o.Slug+".sip.test")
	r.ari.has(t, "set CALLERID(num)=+254712000111")
	l1, l2 := r.ari.legs[0], r.ari.legs[1]
	r.dial(l2, "RINGING")
	r.dial(l2, "ANSWER")
	r.ari.has(t, "answer carrier-1")
	r.ari.has(t, "bridge carrier-1,"+l2)
	r.ari.has(t, "hangup "+l1+" answered_elsewhere")
	if c := r.lastCall(t, o.ID); c.Status != calls.Talking || c.Person == nil || *c.Person != o.People["1002"].ID {
		t.Fatalf("answered call: %+v", c)
	}
	r.gone(l1, 26)
	r.gone(l2, 16)
	r.ari.has(t, "hangup carrier-1 normal")
	r.gone("carrier-1", 16)
	c := r.lastCall(t, o.ID)
	if c.Status != calls.Ended || c.Result != "answered" || c.HungUpBy != "agent" {
		t.Fatalf("ended call: %+v", c)
	}
	if n, _ := r.e.R.ZCard(r.ctx, "cc:active:"+o.ID.String()).Result(); n != 0 {
		t.Fatal("the line was not released")
	}
}

func TestInboundNobodyAnswers(t *testing.T) {
	r := newRig(t)
	o := r.e.NewOrg("1001")
	r.start("inbound", &ari.Channel{ID: "carrier-2", Caller: ari.Party{Number: "+254712000222"}, Vars: map[string]string{"HUB_DID": o.DID}})
	leg := r.ari.legs[0]
	r.dial(leg, "NOANSWER")
	r.gone(leg, 19)
	r.ari.has(t, "answer carrier-2")
	r.ari.has(t, "play carrier-2 sound:vm-nobodyavail")
	c := r.lastCall(t, o.ID)
	r.ev("PlaybackFinished", nil, func(e *ari.Event) {
		e.Playback = &struct {
			ID string `json:"id"`
		}{ID: "pb-" + c.ID.String()}
	})
	r.ari.has(t, "hangup carrier-2 normal")
	r.gone("carrier-2", 16)
	if c := r.lastCall(t, o.ID); c.Result != "no_answer" {
		t.Fatalf("result %q", c.Result)
	}
}

func TestInboundUnknownNumberAndClosedLines(t *testing.T) {
	r := newRig(t)
	r.start("inbound", &ari.Channel{ID: "carrier-3", Vars: map[string]string{"HUB_DID": "+254700000001"}})
	r.ari.has(t, "hangup carrier-3 unallocated")

	o := r.e.NewOrg("1001")
	r.e.Must(204, "PUT", "/internal/ops/orgs/"+o.ID.String()+"/limits", "internal", map[string]any{"channel_limit": 1, "daily_minutes_cap": 100, "status": "active"})
	r.start("inbound", &ari.Channel{ID: "carrier-4", Vars: map[string]string{"HUB_DID": o.DID}})
	r.start("inbound", &ari.Channel{ID: "carrier-5", Vars: map[string]string{"HUB_DID": o.DID}})
	r.ari.has(t, "hangup carrier-5 congestion")
	r.gone("carrier-5", 34)
	if c := r.lastCall(t, o.ID); c.Result != "all_lines_busy" {
		t.Fatalf("result %q", c.Result)
	}
}

func outboundChannel(id string, p testenv.Person, call, to string) *ari.Channel {
	ch := &ari.Channel{ID: id, Vars: map[string]string{"HUB_CALL": call, "HUB_DEVICE": p.DeviceID}}
	ch.Dialplan.Exten = to
	return ch
}

func TestOutboundOnlyConnectsApprovedCalls(t *testing.T) {
	r := newRig(t)
	o := r.e.NewOrg("1001", "1002")
	p, q := o.People["1001"], o.People["1002"]
	backup := func(on bool) {
		r.e.Must(200, "PUT", "/internal/ops/trunks/backup-"+o.Slug, "internal", map[string]any{"endpoint": "bk-" + o.Slug, "priority": 0, "active": on})
	}
	backup(true)
	t.Cleanup(func() { backup(false) })

	r.start("outbound", outboundChannel("dev-1", p, uuid.NewString(), "+254712345678"))
	r.ari.has(t, "hangup dev-1 rejected")

	ok := r.e.Must(201, "POST", "/v1/calls", p.Token, map[string]any{"to": "0712345678"})
	r.start("outbound", outboundChannel("dev-2", q, ok["call_id"].(string), "+254712345678"))
	r.ari.has(t, "hangup dev-2 rejected") // another extension's device cannot use this approval
	r.gone("dev-2", 21)

	ok = r.e.Must(201, "POST", "/v1/calls", p.Token, map[string]any{"to": "0712345678"})
	r.start("outbound", outboundChannel("dev-3", p, ok["call_id"].(string), "+254712345678"))
	r.ari.has(t, "create PJSIP/+254712345678@"+o.Trunk)
	r.ari.has(t, "set CALLERID(num)="+o.DID)
	first := r.ari.legs[len(r.ari.legs)-1]
	r.dial(first, "CHANUNAVAIL")
	r.gone(first, 34)
	r.ari.has(t, "create PJSIP/+254712345678@bk-"+o.Slug)
	second := r.ari.legs[len(r.ari.legs)-1]
	r.e.Now = r.e.Now.Add(time.Second)
	r.dial(second, "ANSWER")
	r.ari.has(t, "bridge dev-3,"+second)
	r.e.Now = r.e.Now.Add(90 * time.Second)
	r.gone(second, 16)
	r.gone("dev-3", 16)
	c := r.lastCall(t, o.ID)
	if c.Result != "answered" || c.HungUpBy != "contact" {
		t.Fatalf("outbound: %+v", c)
	}
	r.start("outbound", outboundChannel("dev-4", p, ok["call_id"].(string), "+254712345678"))
	r.ari.has(t, "hangup dev-4 rejected") // an approval is used once
	nairobi, _ := time.LoadLocation("Africa/Nairobi")
	if sec, _ := r.e.R.Get(r.ctx, "cc:sec:"+o.ID.String()+":"+r.e.Now.In(nairobi).Format("20060102")).Int(); sec != 90 {
		t.Fatalf("talk seconds counted: %d", sec)
	}
}
