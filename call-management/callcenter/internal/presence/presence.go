// Package presence keeps each extension's chosen status (available, away, do not disturb) in Redis, where every
// replica and the engine read it when deciding whom to ring.
package presence

import (
	"context"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

type Publisher interface {
	Publish(ctx context.Context, org uuid.UUID, person *uuid.UUID, typ string, data any)
}

type Store struct {
	R    *redis.Client
	Live Publisher
}

func key(org uuid.UUID) string { return "cc:presence:" + org.String() }

func (s *Store) Set(ctx context.Context, org, ext, person uuid.UUID, status string) error {
	if err := s.R.HSet(ctx, key(org), ext.String(), status).Err(); err != nil {
		return err
	}
	s.Live.Publish(ctx, org, &person, "agent.status", map[string]any{"extension_id": ext, "status": status})
	return nil
}

// Get returns the chosen status, "available" when none was set or Redis cannot answer (calls must still ring).
func (s *Store) Get(ctx context.Context, org, ext uuid.UUID) string {
	v, err := s.R.HGet(ctx, key(org), ext.String()).Result()
	if err != nil || v == "" {
		return "available"
	}
	return v
}
