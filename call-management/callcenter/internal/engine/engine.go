// Package engine runs every call on the Asterisk nodes. Asterisk keeps no business rules: each call enters our ARI
// application, and this package decides every step (whom to ring, which trunk to use, when to join and end legs).
//
// Each node's event stream is owned by exactly one replica at a time (a lease in Redis). Its events are handled one after
// another, so a call's state never races with itself; the state is saved to Redis after each step so another replica can
// take over the node if this one dies.
package engine

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"callcenter/internal/calls"
	"callcenter/internal/config"
	"callcenter/internal/directory"
	"callcenter/internal/engine/ari"
	"callcenter/internal/limits"
	"callcenter/internal/routing"
	"callcenter/internal/store"
)

// ARI is the part of the Asterisk REST Interface the engine uses (ari.Client in production, a fake in tests).
type ARI interface {
	Create(ctx context.Context, id, endpoint string, args ...string) error
	SetVar(ctx context.Context, ch, name, value string) error
	Dial(ctx context.Context, ch, caller string, timeout int) error
	Answer(ctx context.Context, ch string) error
	Ring(ctx context.Context, ch string) error
	Hangup(ctx context.Context, ch, reason string) error
	Bridge(ctx context.Context, id string, channels ...string) error
	DestroyBridge(ctx context.Context, id string) error
	Play(ctx context.Context, ch, playbackID, media string) error
	MOH(ctx context.Context, ch string, on bool) error
	Join(ctx context.Context, bridge, ch string) error
	Leave(ctx context.Context, bridge, ch string) error
	Record(ctx context.Context, bridge, name string) error
	RecordChannel(ctx context.Context, ch, name string, maxSec int) error
	StopPlay(ctx context.Context, playbackID string) error
	Channels(ctx context.Context) ([]ari.Channel, error)
	Events(ctx context.Context, out chan<- ari.Event) error
}

type Engine struct {
	Cfg     *config.Config
	St      *store.Store
	Calls   *calls.Store
	Router  *routing.Router
	Dir     *directory.Service
	Limits  *limits.Limits
	R       *redis.Client
	Replica string
	Now     func() time.Time
	Ring    Ringer
	Trunks  Provisioner
	Rec     Recorder
	Menus   Menus      // nil: no phone menus (numbers ring as routed)
	VM      Voicemails // nil: no voicemail
	nodes   map[string]*node
}

// Recorder takes a recording a node finished (in the background) and keeps it encrypted.
type Recorder interface {
	Save(src ari.Storage, name string, org, call uuid.UUID, callStarted time.Time, part, seconds int)
}

// Provisioner pushes the organisations' own trunks to a node (they live in its memory) each time a replica starts serving it.
type Provisioner interface {
	Sync(ctx context.Context, c ari.Configurer) error
}

// Configurers are the nodes whose PJSIP objects can be changed (every node, whichever replica serves it).
func (e *Engine) Configurers() []ari.Configurer {
	var out []ari.Configurer
	for _, n := range e.nodes {
		if c, ok := n.ari.(ari.Configurer); ok {
			out = append(out, c)
		}
	}
	return out
}

// Ringer wakes the phone of a person whose extension is ringing (a push through Hub).
type Ringer interface {
	Ring(org, person, call uuid.UUID, from string)
}

type node struct {
	e      *Engine
	name   string
	ari    ARI
	calls  map[string]*state // call id → state
	byChan map[string]*state // channel id → state
	cmds   chan command
}

func (e *Engine) AddNode(name string, a ARI) {
	if e.nodes == nil {
		e.nodes = map[string]*node{}
	}
	e.nodes[name] = &node{e: e, name: name, ari: a, calls: map[string]*state{}, byChan: map[string]*state{}, cmds: make(chan command, 64)}
}

// Run keeps trying to own every node and serve its events until ctx ends.
func (e *Engine) Run(ctx context.Context) {
	for _, n := range e.nodes {
		go n.run(ctx)
	}
	<-ctx.Done()
}

const (
	leaseTTL   = 15 * time.Second
	leaseRenew = 5 * time.Second
)

var renew = redis.NewScript(`if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('PEXPIRE', KEYS[1], ARGV[2]) end return 0`)

func (n *node) leaseKey() string { return "cc:lease:" + n.name }

func (n *node) run(ctx context.Context) {
	for ctx.Err() == nil {
		ok, err := n.e.R.SetNX(ctx, n.leaseKey(), n.e.Replica, leaseTTL).Result()
		if err != nil || !ok {
			sleep(ctx, leaseRenew)
			continue
		}
		slog.Info("engine: serving node", "node", n.name, "replica", n.e.Replica)
		n.serve(ctx)
		n.e.R.Eval(context.WithoutCancel(ctx), `if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('DEL', KEYS[1]) end return 0`, []string{n.leaseKey()}, n.e.Replica)
		sleep(ctx, time.Second)
	}
}

// serve handles the node's events while this replica holds the lease and the event stream is up.
func (n *node) serve(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	events := make(chan ari.Event, 256)
	go func() {
		defer cancel()
		if err := n.ari.Events(ctx, events); err != nil && ctx.Err() == nil {
			slog.Warn("engine: event stream ended", "node", n.name, "err", err)
		}
	}()
	sub := n.e.R.Subscribe(ctx, "cc:cmd:"+n.name)
	defer sub.Close()
	go n.relay(ctx, sub.Channel())
	n.calls, n.byChan = map[string]*state{}, map[string]*state{}
	n.restore(ctx)
	if c, ok := n.ari.(ari.Configurer); ok && n.e.Trunks != nil {
		go func() {
			if err := n.e.Trunks.Sync(ctx, c); err != nil {
				slog.Warn("engine: organisation trunks not all pushed", "node", n.name, "err", err)
			}
		}()
	}
	tick := time.NewTicker(leaseRenew)
	defer tick.Stop()
	queues := time.NewTicker(tickEvery)
	defer queues.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-events:
			n.handle(ctx, ev)
		case c := <-n.cmds:
			n.command(ctx, c)
		case <-queues.C:
			n.tick(ctx)
		case <-tick.C:
			if v, err := renew.Run(ctx, n.e.R, []string{n.leaseKey()}, n.e.Replica, leaseTTL.Milliseconds()).Int(); err != nil || v == 0 {
				slog.Warn("engine: lost node lease", "node", n.name, "err", err)
				return
			}
		}
	}
}

func (n *node) relay(ctx context.Context, msgs <-chan *redis.Message) {
	for {
		select {
		case <-ctx.Done():
			return
		case m, ok := <-msgs:
			if !ok {
				return
			}
			var c command
			if json.Unmarshal([]byte(m.Payload), &c) == nil {
				select {
				case n.cmds <- c:
				case <-ctx.Done():
					return
				}
			}
		}
	}
}

func (n *node) handle(ctx context.Context, ev ari.Event) {
	switch ev.Type {
	case "StasisStart":
		if ev.Channel == nil || len(ev.Args) == 0 {
			return
		}
		switch ev.Args[0] {
		case "inbound":
			n.inbound(ctx, ev.Channel)
		case "outbound":
			n.outbound(ctx, ev.Channel)
		}
	case "Dial":
		if ev.Peer != nil {
			n.dialed(ctx, ev.Peer.ID, ev.DialStatus)
		}
	case "ChannelDestroyed":
		if ev.Channel != nil {
			n.destroyed(ctx, ev.Channel.ID, ev.Cause)
		}
	case "PlaybackFinished":
		if ev.Playback != nil {
			n.played(ctx, ev.Playback.ID)
		}
	case "ChannelDtmfReceived":
		if ev.Channel != nil {
			n.dtmf(ctx, ev.Channel.ID, ev.Digit)
		}
	case "RecordingFinished", "RecordingFailed":
		if ev.Recording != nil {
			n.recorded(ctx, ev.Recording.Name, ev.Recording.Duration, ev.Type == "RecordingFinished")
		}
	}
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// edgeURI is the dial string that reaches every registered device of an extension through Kamailio.
func (e *Engine) edgeURI(number, slug string) string {
	return "PJSIP/" + e.Cfg.EdgeTrunk + "/sip:" + number + "@" + slug + "." + e.Cfg.SIPBaseDomain
}

func newChannelID() string { return "cc-" + uuid.Must(uuid.NewV7()).String() }
