package engine

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"time"

	"github.com/google/uuid"

	"callcenter/internal/engine/ari"
)

const recMetaTTL = 48 * time.Hour

// recMeta says whose a node's recording is; the call may be long gone when the node reports the file finished.
type recMeta struct {
	Org     uuid.UUID `json:"org"`
	Call    uuid.UUID `json:"call"`
	Started time.Time `json:"started"`
	Part    int       `json:"part"`
}

func recKey(name string) string { return "cc:rec:" + name }

// startRecording records the conversation on the call's bridge when the organisation records calls. A transfer makes a
// new bridge, so one call may have several parts.
func (n *node) startRecording(ctx context.Context, st *state) {
	if n.e.Rec == nil || st.Org == nil || !st.Org.RecordCalls {
		return
	}
	st.RecParts++
	name := st.id() + "-" + strconv.Itoa(st.RecParts)
	meta, _ := json.Marshal(recMeta{Org: st.Org.ID, Call: st.Call.ID, Started: st.Call.StartedAt, Part: st.RecParts})
	if err := n.e.R.Set(ctx, recKey(name), meta, recMetaTTL).Err(); err != nil {
		slog.Error("engine: recording not started", "call", st.id(), "err", err)
		return
	}
	if err := n.ari.Record(ctx, st.Bridge, name); err != nil {
		slog.Error("engine: recording not started", "call", st.id(), "err", err)
		return
	}
	n.record(ctx, st, "recording", map[string]any{"part": st.RecParts})
}

// recorded hands a finished recording to the recorder (a failed one is only logged).
func (n *node) recorded(ctx context.Context, name string, seconds int, ok bool) {
	raw, err := n.e.R.GetDel(ctx, recKey(name)).Bytes()
	var m recMeta
	if err != nil || json.Unmarshal(raw, &m) != nil {
		slog.Warn("engine: recording of unknown call", "recording", name, "err", err)
		return
	}
	src, canFetch := n.ari.(ari.Storage)
	if !ok || !canFetch || n.e.Rec == nil {
		slog.Error("engine: recording failed", "recording", name, "call", m.Call)
		return
	}
	n.e.Rec.Save(src, name, m.Org, m.Call, m.Started, m.Part, seconds)
}
