package engine

import (
	"context"
	"log/slog"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"callcenter/internal/routing"
)

const (
	missPause = 15 * time.Second // an agent who lets a queue call ring out is skipped this long
	tickEvery = time.Second
)

// queueKey orders a queue's waiting callers (across every node) by when they joined.
func queueKey(id uuid.UUID) string { return "cc:q:" + id.String() }

// enqueue answers the caller, plays music, and offers the call to the queue's agents as they become ready.
func (n *node) enqueue(ctx context.Context, st *state, d *routing.Decision) {
	q := d.Queue
	now := n.e.Now()
	st.Queue = &queued{ID: q.ID, Name: q.Name, Strategy: q.Strategy, RingSec: q.RingSec, MaxWaitSec: q.MaxWaitSec, WrapSec: q.WrapSec,
		Overflow: q.Overflow, Members: q.Members, Slug: d.Slug, Since: now}
	if waiting, err := n.e.R.ZCard(ctx, queueKey(q.ID)).Result(); err == nil && waiting >= int64(q.MaxCallers) {
		st.Result = "queue_full"
		n.overflow(ctx, st)
		return
	}
	n.e.R.ZAdd(ctx, queueKey(q.ID), redis.Z{Score: float64(now.UnixMilli()), Member: st.id()})
	if err := n.up(ctx, st); err != nil {
		slog.Warn("engine: answer queued caller", "err", err)
		n.hangupAll(ctx, st, "normal")
		return
	}
	if !n.announceQueue(ctx, st) {
		n.music(ctx, st, st.A)
	}
	n.offer(ctx, st)
	n.save(ctx, st)
}

// tick offers every waiting caller on this node to agents who became ready.
func (n *node) tick(ctx context.Context) {
	waiting := 0
	for _, st := range n.calls {
		if st.ADone {
			continue
		}
		n.menuTick(ctx, st)
		n.hangTick(ctx, st)
		if st.Queue == nil || st.Closing {
			continue
		}
		waiting++
		if st.Winner == "" && len(st.Legs) == 0 {
			n.offer(ctx, st)
			n.save(ctx, st)
		}
	}
	activeCalls.WithLabelValues(n.name).Set(float64(len(n.calls)))
	waitingCalls.WithLabelValues(n.name).Set(float64(waiting))
}

// offer rings the next ready agent (every ready agent for ring_all). Callers ahead in the queue get ready agents first.
func (n *node) offer(ctx context.Context, st *state) {
	q := st.Queue
	if n.e.Now().Sub(q.Since) >= time.Duration(q.MaxWaitSec)*time.Second {
		st.Result = "queue_timeout"
		n.overflow(ctx, st)
		return
	}
	ready := n.order(ctx, st)
	rank, err := n.e.R.ZRank(ctx, queueKey(q.ID), st.id()).Result()
	if err != nil || int(rank) >= len(ready) {
		return
	}
	limit := 1
	if q.Strategy == "ring_all" {
		limit = 0
	}
	n.ringTargets(ctx, st, q.Slug, ready, q.RingSec, limit)
}

// order lists the queue's ready agents in the order its strategy rings them.
func (n *node) order(ctx context.Context, st *state) []routing.Target {
	q := st.Queue
	members := q.Members
	if q.Strategy == "round_robin" && len(members) > 0 {
		turn, _ := n.e.R.Incr(ctx, "cc:rr:"+q.ID.String()).Result()
		i := int(turn % int64(len(members)))
		members = append(append([]routing.Target{}, members[i:]...), members[:i]...)
	}
	var ready []routing.Target
	for _, t := range members {
		if n.e.Dir.Presence.Ready(ctx, st.Org.ID, t.Extension) {
			ready = append(ready, t)
		}
	}
	if q.Strategy == "longest_idle" {
		ids := make([]uuid.UUID, len(ready))
		for i, t := range ready {
			ids[i] = t.Extension
		}
		idle := n.e.Dir.Presence.IdleSince(ctx, st.Org.ID, ids)
		sort.SliceStable(ready, func(i, j int) bool { return idle[ready[i].Extension] < idle[ready[j].Extension] })
	}
	return ready
}

// overflow: the caller waited too long or the queue is full. Ring the overflow extensions, or play the message.
func (n *node) overflow(ctx context.Context, st *state) {
	q := st.Queue
	n.leaveQueue(ctx, st)
	n.music(ctx, st, "")
	if q.Overflow.Action == "extensions" {
		if n.ringTargets(ctx, st, q.Slug, n.readyOf(ctx, st, q.Overflow.Targets), q.RingSec, 0) > 0 {
			n.save(ctx, st)
			return
		}
	}
	if n.e.Menus != nil {
		n.voicemail(ctx, st, q.Name, &q.ID)
		return
	}
	n.announce(ctx, st, soundNoAgent)
}

// leaveQueue takes the caller out of the waiting line (answered, overflowed or gone).
func (n *node) leaveQueue(ctx context.Context, st *state) {
	if st.Queue == nil {
		return
	}
	n.e.R.ZRem(ctx, queueKey(st.Queue.ID), st.id())
	st.Wrap = st.Queue.WrapSec
	st.Queue = nil
}

// readyOf resolves extension ids to ready targets (for overflow and transfers).
func (n *node) readyOf(ctx context.Context, st *state, ids []uuid.UUID) []routing.Target {
	all, err := n.e.Router.Targets(ctx, st.Org.ID, ids)
	if err != nil {
		slog.Warn("engine: load extensions", "err", err)
		return nil
	}
	var out []routing.Target
	for _, t := range all {
		if n.e.Dir.Presence.Ready(ctx, st.Org.ID, t.Extension) {
			out = append(out, t)
		}
	}
	return out
}
