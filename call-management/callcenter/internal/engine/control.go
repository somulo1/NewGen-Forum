package engine

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/google/uuid"

	"callcenter/internal/calls"
	"callcenter/internal/httpx"
	"callcenter/internal/routing"
)

const transferRingSec = 25

type command struct {
	Call   uuid.UUID `json:"call"`
	Action string    `json:"action"` // hangup | hold | resume | transfer
	By     uuid.UUID `json:"by"`
	Target string    `json:"target,omitempty"`
}

var errNotLive = httpx.Err(409, "not_connected", "The call is not connected yet.")

// Act implements calls.Controller: the replica that owns the call's node carries out the action.
func (e *Engine) Act(ctx context.Context, c *calls.Call, by uuid.UUID, action, target string) error {
	if c.Node == "" { // approved but never dialled
		if action != "hangup" {
			return errNotLive
		}
		now := e.Now()
		c.Status, c.Result, c.EndedAt, c.HungUpBy = calls.Ended, "cancelled", &now, "agent:"+by.String()
		return e.Calls.Update(ctx, c, "cancelled", nil)
	}
	b, _ := json.Marshal(command{Call: c.ID, Action: action, By: by, Target: target})
	return e.R.Publish(ctx, "cc:cmd:"+c.Node, b).Err()
}

func (n *node) command(ctx context.Context, c command) {
	st := n.calls[c.Call.String()]
	if st == nil || st.Ending {
		return
	}
	switch c.Action {
	case "hangup":
		st.HungUpBy = "agent:" + c.By.String()
		n.hangupAll(ctx, st, "normal")
	case "hold", "resume":
		n.hold(ctx, st, c.Action == "hold", c.By)
	case "transfer":
		n.transfer(ctx, st, c.Target, c.By)
	}
	n.save(ctx, st)
}

// parties are the two sides of a connected call: our agent's channel and the caller's or contact's.
func (st *state) parties() (agent, other string) {
	if st.AIsAgent {
		return st.A, st.Winner
	}
	return st.Winner, st.A
}

// music plays hold music to one channel of the call (none when ch is "").
func (n *node) music(ctx context.Context, st *state, ch string) {
	if st.Music == ch {
		return
	}
	if st.Music != "" {
		_ = n.ari.MOH(ctx, st.Music, false)
	}
	if ch != "" {
		_ = n.ari.MOH(ctx, ch, true)
	}
	st.Music = ch
}

// hold takes the other side out of the conversation and plays it music; resume brings it back.
func (n *node) hold(ctx context.Context, st *state, on bool, by uuid.UUID) {
	if st.Winner == "" || st.Bridge == "" || st.Held == on {
		return
	}
	_, other := st.parties()
	if on {
		_ = n.ari.Leave(ctx, st.Bridge, other)
		n.music(ctx, st, other)
	} else {
		n.music(ctx, st, "")
		if err := n.ari.Join(ctx, st.Bridge, other); err != nil {
			slog.Warn("engine: resume", "err", err)
		}
	}
	st.Held = on
	n.record(ctx, st, map[bool]string{true: "held", false: "resumed"}[on], map[string]any{"by": by})
}

// transfer hands the caller (or contact) to another extension without staying on the line: the target rings while the
// other side hears music, and our agent leaves. If the target cannot ring, nothing changes.
func (n *node) transfer(ctx context.Context, st *state, number string, by uuid.UUID) {
	if st.Winner == "" {
		return
	}
	t, err := n.e.Router.ByNumber(ctx, st.Org.ID, number)
	if err != nil || t == nil || !n.e.Dir.Presence.Ready(ctx, st.Org.ID, t.Extension) || n.ringTargets(ctx, st, st.Org.Slug, []routing.Target{*t}, transferRingSec, 1) == 0 {
		n.record(ctx, st, "transfer_failed", map[string]any{"to": number, "by": by})
		return
	}
	agent, other := st.parties()
	_ = n.ari.DestroyBridge(ctx, st.Bridge)
	st.Bridge, st.Held, st.Trunks = "", false, nil
	if st.AIsAgent { // outbound: the contact becomes the call's first channel, our agent's device a leg to end
		st.Legs[agent] = &leg{Extension: st.Agent, Person: st.Call.Person, Claimed: st.Agent != nil, Status: "ANSWER"}
		delete(st.Legs, other)
		st.A, st.AIsAgent, st.Agent, st.AUp = other, false, nil, true
	}
	st.Winner = ""
	n.music(ctx, st, st.A)
	_ = n.ari.Hangup(ctx, agent, "normal")
	n.record(ctx, st, "transferred", map[string]any{"to": number, "by": by})
}

func (n *node) record(ctx context.Context, st *state, step string, payload map[string]any) {
	st.Call.Held = st.Held
	if err := n.e.Calls.Update(ctx, st.Call, step, payload); err != nil {
		slog.Error("engine: record "+step, "call", st.id(), "err", err)
	}
}
