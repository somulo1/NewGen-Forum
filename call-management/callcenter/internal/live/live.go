// Package live pushes call events to open Hub screens over one WebSocket per screen. Any replica may publish; Redis
// carries the event to every replica, and each one delivers it to the connections it holds that may see it: the person
// the event is about, and supervisors of the same organisation.
package live

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"callcenter/internal/auth"
)

const channelPrefix = "cc:live:"

type Event struct {
	Seq  int64  `json:"seq"`
	Type string `json:"type"`
	Data any    `json:"data"`
}

type envelope struct {
	To          *uuid.UUID      `json:"to,omitempty"` // the person the event is about (nil: supervisors only)
	Supervisors bool            `json:"sup"`
	Event       json.RawMessage `json:"ev"`
}

type Hub struct {
	R  *redis.Client
	V  *auth.Verifier
	mu sync.RWMutex
	by map[uuid.UUID]map[*conn]struct{} // org → open connections
}

func New(r *redis.Client, v *auth.Verifier) *Hub {
	return &Hub{R: r, V: v, by: map[uuid.UUID]map[*conn]struct{}{}}
}

// Publish sends an event about person (or, with person nil, for supervisors only) in org.
func (h *Hub) Publish(ctx context.Context, org uuid.UUID, person *uuid.UUID, typ string, data any) {
	seq, err := h.R.Incr(ctx, "cc:seq:"+org.String()).Result()
	if err != nil {
		slog.Warn("live: sequence", "err", err)
	}
	ev, err := json.Marshal(Event{Seq: seq, Type: typ, Data: data})
	if err != nil {
		slog.Error("live: encode", "type", typ, "err", err)
		return
	}
	b, _ := json.Marshal(envelope{To: person, Supervisors: true, Event: ev})
	if err := h.R.Publish(ctx, channelPrefix+org.String(), b).Err(); err != nil {
		slog.Warn("live: publish", "type", typ, "err", err)
	}
}

// Run delivers published events to this replica's connections until ctx ends.
func (h *Hub) Run(ctx context.Context) {
	sub := h.R.PSubscribe(ctx, channelPrefix+"*")
	defer sub.Close()
	ch := sub.Channel()
	for {
		select {
		case <-ctx.Done():
			return
		case m, ok := <-ch:
			if !ok {
				return
			}
			org, err := uuid.Parse(strings.TrimPrefix(m.Channel, channelPrefix))
			if err != nil {
				continue
			}
			var env envelope
			if json.Unmarshal([]byte(m.Payload), &env) != nil {
				continue
			}
			h.deliver(org, env)
		}
	}
}

func (h *Hub) deliver(org uuid.UUID, env envelope) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.by[org] {
		p := c.principal()
		if p == nil {
			continue
		}
		mine := env.To != nil && *env.To == p.Person
		if mine || (env.Supervisors && p.Can(auth.Supervise)) {
			c.send(env.Event)
		}
	}
}

func (h *Hub) add(org uuid.UUID, c *conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.by[org] == nil {
		h.by[org] = map[*conn]struct{}{}
	}
	h.by[org][c] = struct{}{}
}

func (h *Hub) remove(org uuid.UUID, c *conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.by[org], c)
	if len(h.by[org]) == 0 {
		delete(h.by, org)
	}
}
