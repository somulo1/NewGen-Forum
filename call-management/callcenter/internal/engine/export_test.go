package engine

import (
	"context"

	"github.com/google/uuid"

	"callcenter/internal/engine/ari"
)

// Handle, Tick and Command drive one node as Asterisk, the queue ticker and the command relay would (tests only).
func (e *Engine) Handle(ctx context.Context, name string, ev ari.Event) {
	e.nodes[name].handle(ctx, ev)
}

func (e *Engine) Tick(ctx context.Context, name string) { e.nodes[name].tick(ctx) }

func (e *Engine) Command(ctx context.Context, name string, call, by uuid.UUID, action, target string) {
	e.nodes[name].command(ctx, command{Call: call, Action: action, By: by, Target: target})
}
