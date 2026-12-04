package engine

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"callcenter/internal/calls"
	"callcenter/internal/directory"
	"callcenter/internal/routing"
)

// leg is one channel we dialled for a call: an extension being rung, or a carrier trunk.
type leg struct {
	Extension *uuid.UUID `json:"ext,omitempty"`
	Person    *uuid.UUID `json:"person,omitempty"`
	Trunk     *uuid.UUID `json:"trunk,omitempty"`
	Status    string     `json:"status,omitempty"`  // last Dial status
	Claimed   bool       `json:"claimed,omitempty"` // holds the agent's busy mark (released when the leg ends)
}

type trunk struct {
	ID       uuid.UUID `json:"id"`
	Endpoint string    `json:"endpoint"`
}

// state is everything the engine knows about one call in progress. It is saved to Redis after every change, so another
// replica taking over the node carries on with it.
type state struct {
	Call      *calls.Call     `json:"call"`
	Org       *directory.Org  `json:"org"`
	A         string          `json:"a"` // the channel that started the call (carrier for inbound, device for outbound)
	Legs      map[string]*leg `json:"legs"`
	Winner    string          `json:"winner,omitempty"`
	Bridge    string          `json:"bridge,omitempty"`
	ADone     bool            `json:"a_done,omitempty"`
	Holds     bool            `json:"holds"`            // holds one of the organisation's lines
	Trunks    []trunk         `json:"trunks,omitempty"` // trunks still to try (outbound)
	Dest      string          `json:"dest,omitempty"`
	CallerID  string          `json:"caller_id,omitempty"`
	RingStart time.Time       `json:"ring_start"`
	Ending    bool            `json:"ending,omitempty"`
	Result    string          `json:"result,omitempty"`
	HungUpBy  string          `json:"hung_up_by,omitempty"`
	AUp       bool            `json:"a_up,omitempty"`       // the caller's side was answered (queue, message)
	AIsAgent  bool            `json:"a_is_agent,omitempty"` // the first channel is our agent's device (outbound, until a transfer)
	Agent     *uuid.UUID      `json:"agent,omitempty"`      // that agent's extension, marked busy for the call
	Queue     *queued         `json:"queue,omitempty"`      // waiting in a queue
	Wrap      int             `json:"wrap,omitempty"`       // wrap-up seconds for the agent who answers (queue calls)
	Held      bool            `json:"held,omitempty"`
	Music     string          `json:"music,omitempty"` // the channel hearing hold music
	RecParts  int             `json:"rec_parts,omitempty"`
	IVR       *atMenu         `json:"ivr,omitempty"`     // in a phone menu
	VM        *atVM           `json:"vm,omitempty"`      // leaving a message
	Box       string          `json:"box,omitempty"`     // whose voicemail takes the call when nobody answers
	PB        string          `json:"pb,omitempty"`      // the prompt playing to the caller
	Plays     int             `json:"plays,omitempty"`   // prompts played so far (makes each playback id new)
	Closing   bool            `json:"closing,omitempty"` // saying goodbye: the call ends when the words do
	HangAt    time.Time       `json:"hang_at,omitempty"` // end the call at this time
	Private   private         `json:"private"`
}

// private keeps the call's fields the API never shows (so its JSON drops them) across a takeover by another replica.
type private struct {
	Org    uuid.UUID  `json:"org"`
	Trunk  *uuid.UUID `json:"trunk,omitempty"`
	Device *uuid.UUID `json:"device,omitempty"`
}

// queued is a caller waiting in a queue, with the queue as it was when they joined.
type queued struct {
	ID         uuid.UUID        `json:"id"`
	Name       string           `json:"name"`
	Strategy   string           `json:"strategy"`
	RingSec    int              `json:"ring_sec"`
	MaxWaitSec int              `json:"max_wait_sec"`
	WrapSec    int              `json:"wrap_sec"`
	Overflow   routing.Closed   `json:"overflow"`
	Members    []routing.Target `json:"members"`
	Slug       string           `json:"slug"`
	Since      time.Time        `json:"since"`
}

func (st *state) id() string { return st.Call.ID.String() }

func stateKey(node string) string { return "cc:state:" + node }

// track indexes a call's channels so events find it.
func (n *node) track(st *state) {
	n.calls[st.id()] = st
	n.byChan[st.A] = st
	for ch := range st.Legs {
		n.byChan[ch] = st
	}
}

func (n *node) save(ctx context.Context, st *state) {
	st.Private = private{Org: st.Call.Org, Trunk: st.Call.Trunk, Device: st.Call.Device}
	b, err := json.Marshal(st)
	if err == nil {
		err = n.e.R.HSet(ctx, stateKey(n.name), st.id(), b).Err()
	}
	if err != nil {
		slog.Error("engine: save state", "call", st.id(), "err", err)
	}
}

func (n *node) forget(ctx context.Context, st *state) {
	delete(n.calls, st.id())
	for ch, s := range n.byChan {
		if s == st {
			delete(n.byChan, ch)
		}
	}
	if err := n.e.R.HDel(ctx, stateKey(n.name), st.id()).Err(); err != nil {
		slog.Error("engine: drop state", "call", st.id(), "err", err)
	}
}

// restore loads the calls a previous owner of this node left, and ends those whose channels are gone.
func (n *node) restore(ctx context.Context) {
	all, err := n.e.R.HGetAll(ctx, stateKey(n.name)).Result()
	if err != nil {
		slog.Error("engine: restore", "node", n.name, "err", err)
		return
	}
	live := map[string]bool{}
	chans, err := n.ari.Channels(ctx)
	if err != nil {
		slog.Error("engine: list channels", "node", n.name, "err", err)
		return
	}
	for _, c := range chans {
		live[c.ID] = true
	}
	for _, raw := range all {
		st := &state{}
		if json.Unmarshal([]byte(raw), st) != nil || st.Call == nil {
			continue
		}
		st.Call.Org, st.Call.Trunk, st.Call.Device, st.Call.Node = st.Private.Org, st.Private.Trunk, st.Private.Device, n.name
		var dropped *leg
		for ch, l := range st.Legs {
			if !live[ch] {
				n.release(ctx, st, l)
				delete(st.Legs, ch)
				dropped = l
			}
		}
		n.track(st)
		switch {
		case !live[st.A]:
			st.ADone = true
			n.end(ctx, st, "lost")
		case dropped == nil:
		case st.Winner != "" && st.Legs[st.Winner] == nil: // the agent's side vanished mid-call
			st.HungUpBy = first(st.HungUpBy, st.side(false))
			_ = n.ari.Hangup(ctx, st.A, "normal")
			n.save(ctx, st)
		case st.Winner == "" && len(st.Legs) == 0: // nobody is ringing any more
			n.unanswered(ctx, st, dropped, 0)
			n.save(ctx, st)
		}
	}
}

// release frees the agent a leg was holding: after wrap-up when they talked on a queue call, after a short pause when they
// let a queue call ring out, at once otherwise.
func (n *node) release(ctx context.Context, st *state, l *leg) {
	if !l.Claimed || l.Extension == nil {
		return
	}
	l.Claimed = false
	talked := l.Status == "ANSWER"
	var wrap time.Duration
	switch {
	case talked:
		wrap = time.Duration(st.Wrap) * time.Second
	case st.Queue != nil:
		wrap = missPause
	}
	n.e.Dir.Presence.Free(ctx, st.Org.ID, *l.Extension, st.Call.ID, wrap, talked)
}
