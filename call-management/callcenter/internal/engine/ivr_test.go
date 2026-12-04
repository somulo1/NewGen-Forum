package engine_test

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"callcenter/internal/engine/ari"
)

// menuRig is an organisation with the standard script, read by the voice, and its number answered by the main menu.
func menuRig(t *testing.T, exts ...string) (*rig, *orgT) {
	r := newRig(t)
	r.e.WithMenus()
	o := r.e.NewOrg(exts...)
	r.e.Must(200, "GET", "/v1/routing/menus", o.Admin, nil)
	for i := 0; ; i++ {
		var left int
		_ = r.e.St.Owner.QueryRow(r.ctx, `select count(*) from cc.prompts where org_id = $1 and wav is null`, o.ID).Scan(&left)
		if left == 0 {
			break
		}
		if i > 150 {
			t.Fatal("prompts not voiced")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return r, o
}

func (r *rig) played(id string) {
	r.ev("PlaybackFinished", nil, func(e *ari.Event) {
		e.Playback = &struct {
			ID string `json:"id"`
		}{ID: id}
	})
}

func (r *rig) press(ch, digit string) {
	r.ev("ChannelDtmfReceived", &ari.Channel{ID: ch}, func(e *ari.Event) { e.Digit = digit })
}

func (f *fakeARI) playedTo(t *testing.T, ch string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.HasPrefix(f.log[len(f.log)-1], "play "+ch+" sound:http://media.test/media/") {
		t.Fatalf("want a prompt played to %s, last: %q", ch, f.log[len(f.log)-1])
	}
}

func (r *rig) journey(t *testing.T, call uuid.UUID) string {
	t.Helper()
	var steps []string
	if err := r.e.St.Owner.QueryRow(r.ctx, `select journey from cc.calls where id = $1`, call).Scan(&steps); err != nil {
		t.Fatal(err)
	}
	return strings.Join(steps, " | ")
}

func TestCallerHearsTheMenuAndTheirChoiceRingsTheDesk(t *testing.T) {
	r, o := menuRig(t, "1001")
	r.e.Must(204, "PUT", "/v1/routing/numbers/"+o.DIDID, o.Admin, map[string]any{"route": map[string]any{"type": "none"}})
	r.start("inbound", &ari.Channel{ID: "m-1", Caller: ari.Party{Number: "+254712000555"}, Vars: map[string]string{"HUB_DID": o.DID}})
	r.ari.has(t, "answer m-1")
	r.ari.playedTo(t, "m-1")
	call := r.lastCall(t, o.ID).ID.String()
	if len(r.ari.legs) != 0 {
		t.Fatal("nobody rings before the caller chooses")
	}

	r.press("m-1", "7")
	r.ari.has(t, "stop iv1-"+call)
	r.ari.playedTo(t, "m-1")
	r.played("iv2-" + call)
	r.press("m-1", "2")
	r.played("iv3-" + call)
	r.press("m-1", "9")
	r.press("m-1", "2")
	r.press("m-1", "1")
	r.ari.has(t, "create PJSIP/kamailio/sip:1001@"+o.Slug+".sip.test")
	r.played("qa6-" + call)
	r.ari.has(t, "moh m-1 true")
	leg := r.ari.legs[0]
	r.dial(leg, "ANSWER")
	r.ari.has(t, "bridge m-1,"+leg)
	r.press("m-1", "1") // talking: keys are the conversation's, not a menu's
	r.gone(leg, 16)
	r.gone("m-1", 16)
	if c := r.lastCall(t, o.ID); c.Result != "answered" {
		t.Fatalf("result %q", c.Result)
	}
	want := "Heard Main menu | Main menu: pressed 7 (not an option) | Main menu: pressed 2, Account and wallet | Heard Accounts | " +
		"Accounts: pressed 9, Main menu | Heard Main menu | Main menu: pressed 2, Account and wallet | Heard Accounts | " +
		"Accounts: pressed 1, Balance and statements | Waiting in Customer care, number 1"
	if got := r.journey(t, r.lastCall(t, o.ID).ID); got != want {
		t.Fatalf("journey:\n%s", got)
	}
}

func TestNobodyAnswersSoTheCallerLeavesAMessageSavedBeforeTheCallEnds(t *testing.T) {
	r, o := menuRig(t, "1001")
	r.start("inbound", &ari.Channel{ID: "v-1", Caller: ari.Party{Number: "+254712000666"}, Vars: map[string]string{"HUB_DID": o.DID}})
	leg := r.ari.legs[0]
	r.dial(leg, "NOANSWER")
	r.gone(leg, 19)
	r.ari.playedTo(t, "v-1")
	c := r.lastCall(t, o.ID)
	call := c.ID.String()
	r.played("vm1-" + call)
	r.ari.has(t, "record v-1 vm-"+call)
	r.press("v-1", "#")
	r.ev("RecordingFinished", nil, func(e *ari.Event) { e.Recording = &ari.Recording{Name: "vm-" + call, Duration: 7} })
	r.ari.playedTo(t, "v-1")

	r.e.Now = r.e.Now.Add(time.Second)
	r.e.Engine.Tick(r.ctx, "ast1")
	if r.ari.contains("hangup v-1 normal") {
		t.Fatal("the caller first hears that the message is saved")
	}
	r.e.Now = r.e.Now.Add(time.Second)
	r.e.Engine.Tick(r.ctx, "ast1")
	r.ari.has(t, "hangup v-1 normal")
	r.gone("v-1", 16)
	if c := r.lastCall(t, o.ID); c.Result != "voicemail" {
		t.Fatalf("result %q", c.Result)
	}

	agent := o.People["1001"].Token
	var list []any
	for i := 0; i < 100 && len(list) == 0; i++ {
		time.Sleep(20 * time.Millisecond)
		list = r.e.Must(200, "GET", "/v1/voicemail", agent, nil)["voicemail"].([]any)
	}
	if len(list) != 1 || list[0].(map[string]any)["from"] != "+254712000666" || list[0].(map[string]any)["duration_ms"].(float64) != 7000 {
		t.Fatalf("voicemail: %v", list)
	}
	id := list[0].(map[string]any)["id"].(string)
	req := httptest.NewRequest("GET", "/v1/voicemail/"+id+"/audio", nil)
	req.Header.Set("Authorization", "Bearer "+agent)
	rec := httptest.NewRecorder()
	r.e.Public.ServeHTTP(rec, req)
	if body, _ := io.ReadAll(rec.Body); rec.Code != 200 || string(body) != "RIFF audio of vm-"+call {
		t.Fatalf("play: %d %q", rec.Code, body)
	}
	r.e.Must(404, "GET", "/v1/voicemail/"+id+"/audio", r.e.NewOrg("2001").People["2001"].Token, nil)
	r.e.Must(204, "POST", "/v1/voicemail/"+id+"/heard", agent, nil)
	r.e.Must(204, "DELETE", "/v1/voicemail/"+id, agent, nil)
	r.e.Must(404, "DELETE", "/v1/voicemail/"+id, agent, nil)
	if j := r.journey(t, c.ID); !strings.Contains(j, "Nobody answered | Asked to leave a message for General | Left a 7 s message for General") {
		t.Fatalf("journey: %s", j)
	}
}

func TestQueueCallerAsksForACallBackOrRunsOutOfTime(t *testing.T) {
	r, o := menuRig(t)
	r.e.Must(204, "PUT", "/v1/routing/numbers/"+o.DIDID, o.Admin, map[string]any{"route": map[string]any{"type": "none"}})
	r.start("inbound", &ari.Channel{ID: "cb-1", Caller: ari.Party{Number: "+254712000777"}, Vars: map[string]string{"HUB_DID": o.DID}})
	call := r.lastCall(t, o.ID).ID.String()
	r.press("cb-1", "3")
	r.press("cb-1", "1")
	r.ari.has(t, "stop qa2-"+call)
	r.played("pb-" + call)
	r.ari.has(t, "hangup cb-1 normal")
	r.gone("cb-1", 16)
	if c := r.lastCall(t, o.ID); c.Result != "callback" {
		t.Fatalf("result %q", c.Result)
	}
	if list := r.e.Must(200, "GET", "/v1/callbacks", o.Admin, nil)["callbacks"].([]any); len(list) != 1 || list[0].(map[string]any)["queue"] != "Fraud" {
		t.Fatalf("callbacks: %v", list)
	}

	r.start("inbound", &ari.Channel{ID: "cb-2", Caller: ari.Party{Number: "+254712000778"}, Vars: map[string]string{"HUB_DID": o.DID}})
	call = r.lastCall(t, o.ID).ID.String()
	r.played("iv1-" + call)
	r.e.Now = r.e.Now.Add(9 * time.Second)
	r.e.Engine.Tick(r.ctx, "ast1") // no key: the menu again
	r.played("iv2-" + call)
	r.e.Now = r.e.Now.Add(9 * time.Second)
	r.e.Engine.Tick(r.ctx, "ast1")
	r.played("iv3-" + call)
	r.e.Now = r.e.Now.Add(9 * time.Second)
	r.e.Engine.Tick(r.ctx, "ast1") // still nothing: key 0, someone to speak to
	r.e.Now = r.e.Now.Add(time.Hour)
	r.e.Engine.Tick(r.ctx, "ast1") // nobody free all along: leave a message for the queue
	r.played("vm5-" + call)
	r.ari.has(t, "record cb-2 vm-"+call)
	r.ev("RecordingFinished", nil, func(e *ari.Event) { e.Recording = &ari.Recording{Name: "vm-" + call} })
	r.played("pb-" + call)
	r.ari.has(t, "hangup cb-2 normal")
	r.gone("cb-2", 16)
	if j := r.journey(t, r.lastCall(t, o.ID).ID); !strings.Contains(j, "Main menu: no key, sent on to Speak to someone") || !strings.Contains(j, "Left no message") {
		t.Fatalf("journey: %s", j)
	}
}

func TestAgentCallsTheTestLineToHearTheMenu(t *testing.T) {
	r, o := menuRig(t, "1001")
	p := o.People["1001"]
	ok := r.e.Must(201, "POST", "/v1/calls", p.Token, map[string]any{"to": "0"})
	r.start("outbound", outboundChannel("t-1", p, ok["call_id"].(string), "0"))
	r.ari.has(t, "answer t-1")
	r.ari.playedTo(t, "t-1")
	r.press("t-1", "5")
	r.press("t-1", "5")
	r.press("t-1", "5") // three wrong keys: goodbye
	r.played("pb-" + ok["call_id"].(string))
	r.ari.has(t, "hangup t-1 normal")
	r.gone("t-1", 16)
	if c := r.lastCall(t, o.ID); c.Result != "no_choice" {
		t.Fatalf("result %q", c.Result)
	}
}
