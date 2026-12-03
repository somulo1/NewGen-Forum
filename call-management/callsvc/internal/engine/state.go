package engine

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"callsvc/internal/calls"
	"callsvc/internal/directory"
)

// leg is one channel we dialled for a call: an extension being rung, or a carrier trunk.
type leg struct {
	Extension *uuid.UUID `json:"ext,omitempty"`
	Person    *uuid.UUID `json:"person,omitempty"`
	Trunk     *uuid.UUID `json:"trunk,omitempty"`
	Status    string     `json:"status,omitempty"` // last Dial status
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
		for ch := range st.Legs {
			if !live[ch] {
				delete(st.Legs, ch)
			}
		}
		n.track(st)
		if !live[st.A] {
			st.ADone = true
			n.end(ctx, st, "lost")
		}
	}
}
