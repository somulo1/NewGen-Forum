package engine

import (
	"context"
	"log/slog"

	"callcenter/internal/calls"
)

// dialed records a leg's progress; the first leg to answer is joined to the caller and the others stop ringing.
func (n *node) dialed(ctx context.Context, ch, status string) {
	st := n.byChan[ch]
	if st == nil || ch == st.A {
		return
	}
	l := st.Legs[ch]
	if l == nil {
		return
	}
	l.Status = status
	if status == "ANSWER" && st.Winner == "" && !st.ADone {
		n.connect(ctx, st, ch)
	}
	n.save(ctx, st)
}

func (n *node) connect(ctx context.Context, st *state, ch string) {
	st.Winner = ch
	st.Bridge = "br-" + st.id()
	if q := st.Queue; q != nil {
		queueWaitSeconds.Observe(n.e.Now().Sub(q.Since).Seconds())
		n.leaveQueue(ctx, st)
	}
	n.music(ctx, st, "")
	n.stopSounds(ctx, st)
	if err := n.up(ctx, st); err != nil {
		slog.Warn("engine: answer caller", "err", err)
		n.hangupAll(ctx, st, "normal")
		return
	}
	if err := n.ari.Bridge(ctx, st.Bridge, st.A, ch); err != nil {
		slog.Error("engine: bridge", "err", err)
		n.hangupAll(ctx, st, "normal")
		return
	}
	n.startRecording(ctx, st)
	for other := range st.Legs {
		if other != ch {
			_ = n.ari.Hangup(ctx, other, "answered_elsewhere")
		}
	}
	st.Trunks = nil
	now := n.e.Now()
	c := st.Call
	c.Status = calls.Talking
	if c.AnsweredAt == nil {
		c.AnsweredAt, c.RingMs = &now, int(now.Sub(st.RingStart).Milliseconds())
		observeAnswer(c.Direction, now.Sub(st.RingStart))
	}
	l := st.Legs[ch]
	if l.Extension != nil {
		c.Extension, c.Person = l.Extension, l.Person
		n.e.Dir.Presence.Talking(ctx, *l.Extension, c.ID)
	}
	if err := n.e.Calls.Update(ctx, c, "answered", nil); err != nil {
		slog.Error("engine: record answer", "err", err)
	}
}

// destroyed: one of the call's channels is gone. When the caller's side and every leg are gone, the call ends.
func (n *node) destroyed(ctx context.Context, ch string, cause int) {
	st := n.byChan[ch]
	if st == nil {
		return
	}
	delete(n.byChan, ch)
	if ch == st.A {
		st.ADone = true
		if st.HungUpBy == "" {
			st.HungUpBy = st.side(true)
		}
		for other := range st.Legs {
			_ = n.ari.Hangup(ctx, other, "normal")
		}
	} else if l := st.Legs[ch]; l != nil {
		delete(st.Legs, ch)
		n.release(ctx, st, l)
		switch {
		case ch == st.Winner:
			if st.HungUpBy == "" {
				st.HungUpBy = st.side(false)
			}
			_ = n.ari.Hangup(ctx, st.A, "normal")
		case st.Winner == "" && !st.ADone && len(st.Legs) == 0:
			n.unanswered(ctx, st, l, cause)
		}
	}
	if st.ADone && len(st.Legs) == 0 {
		n.end(ctx, st, "")
		return
	}
	n.save(ctx, st)
}

// unanswered: every leg rang out or failed. Outbound tries the next trunk when the failure was the carrier's.
func (n *node) unanswered(ctx context.Context, st *state, l *leg, cause int) {
	result, reason, retry := outcome(l.Status, cause)
	if st.AIsAgent {
		if retry && n.nextTrunk(ctx, st) {
			return
		}
		st.Result = result
		_ = n.ari.Hangup(ctx, st.A, reason)
		return
	}
	if st.Queue != nil || st.Closing { // back to waiting (the next tick offers the next agent), or already saying goodbye
		return
	}
	st.Result = first(st.Result, "no_answer")
	if n.e.Menus != nil {
		n.step(st, "Nobody answered")
		n.voicemail(ctx, st, first(st.Box, "General"), nil)
		return
	}
	n.announce(ctx, st, soundNoAgent)
}

// outcome maps a Dial status (or, without one, a Q.850 cause) to the call's result, the reason given to the caller's
// side, and whether another trunk may succeed.
func outcome(status string, cause int) (result, reason string, retry bool) {
	switch status {
	case "BUSY":
		return "busy", "busy", false
	case "NOANSWER":
		return "no_answer", "no_answer", false
	case "CANCEL":
		return "cancelled", "normal", false
	case "CONGESTION", "CHANUNAVAIL":
		return "failed", "congestion", true
	}
	switch cause {
	case 17:
		return "busy", "busy", false
	case 18, 19:
		return "no_answer", "no_answer", false
	case 21:
		return "rejected", "rejected", false
	case 1, 28:
		return "invalid_number", "unallocated", false
	case 20:
		return "unreachable", "congestion", false
	case 34, 38, 41, 42, 47:
		return "failed", "congestion", true
	}
	return "failed", "normal", false
}

func (n *node) hangupAll(ctx context.Context, st *state, reason string) {
	for ch := range st.Legs {
		_ = n.ari.Hangup(ctx, ch, reason)
	}
	if !st.ADone {
		_ = n.ari.Hangup(ctx, st.A, reason)
	}
}

// end closes the call: bridge removed, line released, minutes counted, record finished, state dropped.
func (n *node) end(ctx context.Context, st *state, result string) {
	if st.Ending {
		return
	}
	st.Ending = true
	if st.Bridge != "" {
		_ = n.ari.DestroyBridge(ctx, st.Bridge)
	}
	abandoned := st.Queue != nil
	n.leaveQueue(ctx, st)
	if st.Agent != nil && st.Org != nil {
		n.e.Dir.Presence.Free(ctx, st.Org.ID, *st.Agent, st.Call.ID, 0, st.Call.AnsweredAt != nil)
	}
	if abandoned {
		st.Result = first(st.Result, "abandoned")
	}
	if st.Holds && st.Org != nil {
		if err := n.e.Limits.Release(ctx, st.Org.ID, st.Call.ID); err != nil {
			slog.Warn("engine: release line", "err", err)
		}
	}
	now := n.e.Now()
	c := st.Call
	c.Status, c.EndedAt, c.HungUpBy = calls.Ended, &now, st.HungUpBy
	if c.AnsweredAt != nil {
		c.Result, c.TalkMs = "answered", int(now.Sub(*c.AnsweredAt).Milliseconds())
		if c.Direction == "out" && st.Org != nil {
			if err := n.e.Limits.AddTalk(ctx, st.Org, c.TalkMs/1000); err != nil {
				slog.Warn("engine: count minutes", "err", err)
			}
		}
	} else {
		c.RingMs = int(now.Sub(st.RingStart).Milliseconds())
		c.Result = first(result, st.Result, map[string]string{"in": "missed", "out": "cancelled"}[c.Direction])
	}
	observeEnd(c.Direction, c.Result)
	if err := n.e.Calls.Update(ctx, c, "ended", map[string]any{"result": c.Result}); err != nil {
		slog.Error("engine: record end", "call", st.id(), "err", err)
	}
	n.forget(ctx, st)
}

func first(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// side names who a channel's hang-up came from: the first channel (a) or the answered leg.
func (st *state) side(a bool) string {
	if a == st.AIsAgent {
		return "agent"
	}
	return map[string]string{"in": "caller", "out": "contact"}[st.Call.Direction]
}
