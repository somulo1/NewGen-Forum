package engine

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"callcenter/internal/calls"
	"callcenter/internal/directory"
	"callcenter/internal/engine/ari"
	"callcenter/internal/ivr"
	"callcenter/internal/routing"
)

const (
	soundClosed   = "sound:vm-nobodyavail" // replaced by the organisation's own recordings in phase 3
	soundNoAgent  = "sound:vm-nobodyavail"
	soundVerified = "sound:auth-thankyou"
)

// inbound: a carrier delivered a call to one of our numbers. Ring every available extension the route names, on all of
// their devices, and join the caller to whoever answers first.
func (n *node) inbound(ctx context.Context, a *ari.Channel) {
	did := a.Vars["HUB_DID"]
	d, err := n.e.Router.Decide(ctx, did, a.Vars["HUB_TRUNK"])
	if errors.Is(err, routing.ErrUnknownNumber) {
		_ = n.ari.Hangup(ctx, a.ID, "unallocated")
		return
	}
	if err != nil {
		slog.Error("engine: route", "did", did, "err", err)
		_ = n.ari.Hangup(ctx, a.ID, "congestion")
		return
	}
	org, err := n.org(ctx, d.Org)
	if err != nil {
		slog.Error("engine: load org", "org", d.Org, "err", err)
		_ = n.ari.Hangup(ctx, a.ID, "congestion")
		return
	}
	c := &calls.Call{Org: d.Org, Direction: "in", From: a.Caller.Number, To: did, DID: did, Status: calls.Ringing, Node: n.name}
	st := &state{Call: c, Org: org, A: a.ID, Legs: map[string]*leg{}, RingStart: n.e.Now()}
	if err := n.e.Calls.Create(ctx, c); err != nil {
		slog.Error("engine: record call", "err", err)
		_ = n.ari.Hangup(ctx, a.ID, "congestion")
		return
	}
	n.track(st)
	if !n.holdLine(ctx, st) {
		return
	}
	if d.Checked {
		st.Result = "number_verified"
		n.announce(ctx, st, soundVerified)
		return
	}
	if d.Menu && n.e.Menus != nil {
		n.startMenu(ctx, st, d.MenuID, true)
		return
	}
	if d.Queue != nil {
		n.enqueue(ctx, st, d)
		return
	}
	if len(d.Ring) == 0 {
		st.Result = "no_agents"
		if d.Closed {
			st.Result = "closed"
		}
		if n.e.Menus != nil {
			n.voicemail(ctx, st, "General", nil, map[bool]string{true: ivr.Closed, false: ivr.Greeting}[d.Closed])
			return
		}
		n.announce(ctx, st, map[bool]string{true: soundClosed, false: soundNoAgent}[d.Closed])
		return
	}
	_ = n.ari.Ring(ctx, a.ID)
	if n.ringTargets(ctx, st, d.Slug, d.Ring, d.RingSec, 0) == 0 {
		st.Result = "no_agents"
		n.announce(ctx, st, soundNoAgent)
		return
	}
	n.save(ctx, st)
}

// ringTargets rings targets that are free (up to limit of them; 0 for all), on all of their devices, marking each busy
// while it rings. It returns how many it started ringing.
func (n *node) ringTargets(ctx context.Context, st *state, slug string, targets []routing.Target, ringSec, limit int) int {
	started := 0
	ttl := time.Duration(ringSec+10) * time.Second
	for _, t := range targets {
		if !n.e.Dir.Presence.Claim(ctx, t.Extension, st.Call.ID, ttl) {
			continue
		}
		ch := newChannelID()
		if err := n.dialLeg(ctx, st, ch, n.e.edgeURI(t.Number, slug), ringSec, st.Call.From, true); err != nil {
			slog.Warn("engine: ring extension", "ext", t.Number, "err", err)
			n.e.Dir.Presence.Free(ctx, st.Org.ID, t.Extension, st.Call.ID, 0, false)
			continue
		}
		ext := t.Extension
		st.Legs[ch] = &leg{Extension: &ext, Person: t.Person, Claimed: true}
		n.byChan[ch] = st
		if t.Person != nil && n.e.Ring != nil {
			n.e.Ring.Ring(st.Org.ID, *t.Person, st.Call.ID, st.Call.From)
		}
		if started++; started == limit {
			break
		}
	}
	return started
}

// dialLeg creates a channel in our application, sets the number shown to the called side, and dials it. Only legs to our
// own devices carry the call id (X-Hub-Call); it never goes to a carrier.
func (n *node) dialLeg(ctx context.Context, st *state, ch, endpoint string, timeout int, callerNum string, toDevice bool) error {
	if err := n.ari.Create(ctx, ch, endpoint, "leg", st.id()); err != nil {
		return err
	}
	var vars [][2]string
	if toDevice {
		vars = append(vars, [2]string{"PJSIP_HEADER(add,X-Hub-Call)", st.id()})
	}
	if callerNum != "" {
		vars = append(vars, [2]string{"CALLERID(num)", callerNum})
	}
	for _, v := range vars {
		if err := n.ari.SetVar(ctx, ch, v[0], v[1]); err != nil {
			_ = n.ari.Hangup(ctx, ch, "normal")
			return err
		}
	}
	if err := n.ari.Dial(ctx, ch, st.A, timeout); err != nil {
		_ = n.ari.Hangup(ctx, ch, "normal")
		return err
	}
	return nil
}

// announce answers the caller, plays a message, and hangs up when it finishes (played).
func (n *node) announce(ctx context.Context, st *state, media string) {
	n.save(ctx, st)
	if err := n.up(ctx, st); err == nil {
		if err = n.ari.Play(ctx, st.A, "pb-"+st.id(), media); err == nil {
			return
		}
	}
	_ = n.ari.Hangup(ctx, st.A, "normal")
}

// up answers the caller's side once.
func (n *node) up(ctx context.Context, st *state) error {
	if st.AUp {
		return nil
	}
	if err := n.ari.Answer(ctx, st.A); err != nil {
		return err
	}
	st.AUp = true
	return nil
}

func (n *node) played(ctx context.Context, playback string) {
	id, ok := strings.CutPrefix(playback, "pb-")
	if !ok {
		n.ivrPlayed(ctx, playback)
		return
	}
	if st := n.calls[id]; st != nil {
		_ = n.ari.Hangup(ctx, st.A, "normal")
	}
}

// holdLine takes one of the organisation's lines; when all are busy the caller hears busy and the call is recorded as such.
func (n *node) holdLine(ctx context.Context, st *state) bool {
	ok, err := n.e.Limits.Acquire(ctx, st.Org.ID, st.Call.ID, st.Org.ChannelLimit)
	if err != nil {
		slog.Warn("engine: line limit unavailable, allowing call", "err", err)
		ok = true // a Redis outage must not stop calls; limits catch up when it is back
	}
	if !ok {
		st.Result = "all_lines_busy"
		_ = n.ari.Hangup(ctx, st.A, "congestion")
		n.save(ctx, st)
		return false
	}
	st.Holds = true
	return true
}

func (n *node) org(ctx context.Context, id uuid.UUID) (*directory.Org, error) {
	var o *directory.Org
	err := n.e.St.WithOrg(ctx, id, func(tx pgx.Tx) error {
		var err error
		o, err = n.e.Dir.LoadOrg(ctx, tx, id)
		return err
	})
	return o, err
}
