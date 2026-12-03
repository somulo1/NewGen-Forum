package engine_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"callcenter/internal/engine/ari"
	"callcenter/internal/testenv"
)

// liveARI is a node whose events arrive over its stream, as from a real Asterisk.
type liveARI struct {
	fakeARI
	events chan ari.Event
	amu    sync.Mutex
	alive  []ari.Channel
}

func (f *liveARI) Events(ctx context.Context, out chan<- ari.Event) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev := <-f.events:
			out <- ev
		}
	}
}

func (f *liveARI) Channels(context.Context) ([]ari.Channel, error) {
	f.amu.Lock()
	defer f.amu.Unlock()
	return f.alive, nil
}

func (f *liveARI) lastLeg() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.legs) == 0 {
		return ""
	}
	return f.legs[len(f.legs)-1]
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 300; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestARunningEngineServesItsNodeTakesCommandsAndRecoversCalls(t *testing.T) {
	e := testenv.New(t)
	f := &liveARI{events: make(chan ari.Event, 8)}
	e.Engine.AddNode("ast1", f)
	o := e.NewOrg("1001")
	run := func() context.CancelFunc {
		ctx, cancel := context.WithCancel(context.Background())
		go e.Engine.Run(ctx)
		waitFor(t, "the lease", func() bool { return e.Mini.Exists("cc:lease:ast1") })
		return cancel
	}
	callFrom := func(id string) {
		before := f.lastLeg()
		f.events <- ari.Event{Type: "StasisStart", Args: []string{"inbound"}, Channel: &ari.Channel{ID: id,
			Caller: ari.Party{Number: "+254712000555"}, Vars: map[string]string{"HUB_DID": o.DID}}}
		waitFor(t, "the agent's phone to ring", func() bool { return f.lastLeg() != before })
	}

	stop := run()
	callFrom("carrier-run-1")
	f.events <- ari.Event{Type: "Dial", Peer: &ari.Channel{ID: f.lastLeg()}, DialStatus: "ANSWER"}
	waitFor(t, "the bridge", func() bool { return f.contains("bridge carrier-run-1," + f.lastLeg()) })
	var call string
	waitFor(t, "the call row", func() bool {
		return e.St.Owner.QueryRow(context.Background(), `select id from cc.calls where org_id = $1 and answered_at is not null`, o.ID).Scan(&call) == nil
	})
	cmd, _ := json.Marshal(map[string]any{"call": call, "action": "hangup", "by": uuid.New()})
	e.Engine.R.Publish(context.Background(), "cc:cmd:ast1", "not json")
	e.Engine.R.Publish(context.Background(), "cc:cmd:ast1", cmd)
	waitFor(t, "the hangup command", func() bool { return f.contains("hangup carrier-run-1 normal") })

	callFrom("carrier-run-2")
	stop()
	waitFor(t, "the lease to be given back", func() bool { return !e.Mini.Exists("cc:lease:ast1") })

	f.amu.Lock()
	f.alive = []ari.Channel{{ID: "carrier-run-2"}}
	f.amu.Unlock()
	leg := f.lastLeg()
	stop = run()
	waitFor(t, "the lost ringing leg to be released", func() bool { return f.contains("hangup " + leg + " normal") || f.contains("hangup "+leg+" no_answer") })
	f.amu.Lock()
	f.alive = nil
	f.amu.Unlock()
	stop()
	waitFor(t, "the lease to be given back", func() bool { return !e.Mini.Exists("cc:lease:ast1") })
	stop = run()
	defer stop()
	waitFor(t, "the vanished call to end", func() bool {
		var n int
		_ = e.St.Owner.QueryRow(context.Background(), `select count(*) from cc.calls where org_id = $1 and result = 'lost'`, o.ID).Scan(&n)
		return n == 1
	})
}
