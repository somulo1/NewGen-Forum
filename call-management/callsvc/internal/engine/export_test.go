package engine

import (
	"context"

	"callsvc/internal/engine/ari"
)

// Handle feeds one event to a node as if it came from Asterisk (tests only).
func (e *Engine) Handle(ctx context.Context, name string, ev ari.Event) {
	e.nodes[name].handle(ctx, ev)
}
