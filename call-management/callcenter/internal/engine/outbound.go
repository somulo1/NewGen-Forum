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
	"callcenter/internal/edge"
	"callcenter/internal/engine/ari"
	"callcenter/internal/ivr"
	"callcenter/internal/routing"
)

const (
	trunkRingSec    = 60
	internalRingSec = 30
)

// outbound: a device sent an INVITE through the edge. It is connected only if it carries the id of a call the outbound
// checks approved moments ago for this same extension and number; anything else is refused and logged.
func (n *node) outbound(ctx context.Context, a *ari.Channel) {
	callID, err1 := uuid.Parse(a.Vars["HUB_CALL"])
	device, err2 := uuid.Parse(a.Vars["HUB_DEVICE"])
	if err1 != nil || err2 != nil {
		n.refuse(ctx, a, "missing call or device id")
		return
	}
	id, err := edge.Lookup(ctx, n.e.St.App, device)
	if err != nil || id == nil || !id.Live {
		n.refuse(ctx, a, "device not live")
		return
	}
	c, err := n.e.Calls.Claim(ctx, id.Org, callID, device, n.name, n.e.Cfg.CallClaimTT)
	if err != nil {
		if !errors.Is(err, calls.ErrNotApproved) {
			slog.Error("engine: claim call", "err", err)
		}
		n.refuse(ctx, a, "call not approved")
		return
	}
	org, err := n.org(ctx, id.Org)
	st := &state{Call: c, Org: org, A: a.ID, Legs: map[string]*leg{}, RingStart: n.e.Now(), Dest: c.To, CallerID: c.CallerID, AIsAgent: true}
	n.track(st)
	if err != nil || c.Extension == nil || *c.Extension != id.Extension || a.Dialplan.Exten != c.To {
		st.Result = "refused"
		_ = n.ari.Hangup(ctx, a.ID, "rejected")
		n.save(ctx, st)
		return
	}
	if c.To == ivr.TestLine && n.e.Menus != nil {
		n.testLine(ctx, st, id.Extension)
		return
	}
	if !strings.HasPrefix(c.To, "+") {
		n.internal(ctx, st, id.Extension)
		return
	}
	if !n.holdLine(ctx, st) {
		return
	}
	n.e.Dir.Presence.Claim(ctx, id.Extension, c.ID, 4*time.Hour) // queues skip an agent on an outbound call
	st.Agent = &id.Extension
	if st.Trunks, err = n.trunks(ctx, c); err != nil || len(st.Trunks) == 0 {
		slog.Error("engine: no trunk", "err", err)
		st.Result = "failed"
		_ = n.ari.Hangup(ctx, a.ID, "congestion")
		n.save(ctx, st)
		return
	}
	_ = n.ari.Ring(ctx, a.ID)
	c.Status = calls.Ringing
	if !n.nextTrunk(ctx, st) {
		st.Result = "failed"
		_ = n.ari.Hangup(ctx, a.ID, "congestion")
	}
	if err := n.e.Calls.Update(ctx, c, "dialling", nil); err != nil {
		slog.Error("engine: record dialling", "err", err)
	}
	n.save(ctx, st)
}

// internal rings a colleague's extension: no carrier, no line used. A colleague who is not available gets no call.
func (n *node) internal(ctx context.Context, st *state, self uuid.UUID) {
	c := st.Call
	n.e.Dir.Presence.Claim(ctx, self, c.ID, 4*time.Hour)
	st.Agent = &self
	t, err := n.e.Router.ByNumber(ctx, c.Org, c.To)
	free := err == nil && t != nil && t.Extension != self && n.e.Dir.Presence.Ready(ctx, c.Org, t.Extension)
	_ = n.ari.Ring(ctx, st.A)
	c.Status = calls.Ringing
	if !free || n.ringTargets(ctx, st, st.Org.Slug, []routing.Target{*t}, internalRingSec, 1) == 0 {
		st.Result = "busy"
		_ = n.ari.Hangup(ctx, st.A, "busy")
	}
	if err := n.e.Calls.Update(ctx, c, "dialling", nil); err != nil {
		slog.Error("engine: record dialling", "err", err)
	}
	n.save(ctx, st)
}

// nextTrunk dials the destination on the next trunk still untried.
func (n *node) nextTrunk(ctx context.Context, st *state) bool {
	for len(st.Trunks) > 0 {
		t := st.Trunks[0]
		st.Trunks = st.Trunks[1:]
		ch := newChannelID()
		if err := n.dialLeg(ctx, st, ch, "PJSIP/"+st.Dest+"@"+t.Endpoint, trunkRingSec, st.CallerID, false); err != nil {
			slog.Warn("engine: trunk dial", "trunk", t.Endpoint, "err", err)
			continue
		}
		tid := t.ID
		st.Legs[ch] = &leg{Trunk: &tid}
		st.Call.Trunk = &tid
		n.byChan[ch] = st
		return true
	}
	return false
}

// trunks lists the active trunks that may carry the caller ID: a number the organisation holds at its own carrier goes out
// only through its own trunks, a platform number only through the platform's. The number's own trunk is tried first.
func (n *node) trunks(ctx context.Context, c *calls.Call) ([]trunk, error) {
	var out []trunk
	err := n.e.St.WithOrg(ctx, c.Org, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `with cid as (select d.trunk_id, t.org_id is not null as own from cc.dids d
				left join cc.trunks t on t.id = d.trunk_id where d.e164 = $1)
			select t.id, t.endpoint from cc.trunks t
			where t.active and (t.org_id is not null) = coalesce((select own from cid), false)
			order by (t.id = (select trunk_id from cid)) desc nulls last, t.priority, t.name`, c.CallerID)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (trunk, error) {
			var t trunk
			return t, r.Scan(&t.ID, &t.Endpoint)
		})
		return err
	})
	return out, err
}

func (n *node) refuse(ctx context.Context, a *ari.Channel, why string) {
	slog.Warn("engine: outbound refused", "node", n.name, "channel", a.ID, "why", why)
	_ = n.ari.Hangup(ctx, a.ID, "rejected")
}
