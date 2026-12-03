package presence

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// An agent (extension) is busy while a key holds the call it is ringing for or talking on, then for its wrap-up time after
// a queue call. Keys expire on their own, so a lost engine replica can never leave an agent busy for good.

const talkTTL = 4 * time.Hour

func busyKey(ext uuid.UUID) string { return "cc:agent:" + ext.String() }
func idleKey(org uuid.UUID) string { return "cc:idle:" + org.String() }

// Claim marks the agent busy for call; false when another call already has the agent.
func (s *Store) Claim(ctx context.Context, ext, call uuid.UUID, ttl time.Duration) bool {
	ok, err := s.R.SetNX(ctx, busyKey(ext), call.String(), ttl).Result()
	return ok || err != nil && err != redis.Nil // Redis down: ring anyway rather than strand callers
}

var keep = redis.NewScript(`if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('PEXPIRE', KEYS[1], ARGV[2]) end return 0`)

// Talking extends the claim of the agent who answered for the length of a call.
func (s *Store) Talking(ctx context.Context, ext, call uuid.UUID) {
	keep.Run(ctx, s.R, []string{busyKey(ext)}, call.String(), talkTTL.Milliseconds())
}

var release = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
if tonumber(ARGV[2]) > 0 then redis.call('SET', KEYS[1], 'wrap', 'PX', ARGV[2]) else redis.call('DEL', KEYS[1]) end
if ARGV[4] == '1' then redis.call('ZADD', KEYS[2], ARGV[3], ARGV[5]) redis.call('EXPIRE', KEYS[2], 604800) end
return 1`)

// Free lets the agent take calls again after wrap; talked says the agent finished a conversation (for longest-idle order).
func (s *Store) Free(ctx context.Context, org, ext, call uuid.UUID, wrap time.Duration, talked bool) {
	t := "0"
	if talked {
		t = "1"
	}
	release.Run(ctx, s.R, []string{busyKey(ext), idleKey(org)}, call.String(), wrap.Milliseconds(), time.Now().UnixMilli(), t, ext.String())
}

// Ready says the agent chose to be available and is not on, ringing for, or wrapping up a call.
func (s *Store) Ready(ctx context.Context, org, ext uuid.UUID) bool {
	if s.Get(ctx, org, ext) != "available" {
		return false
	}
	n, err := s.R.Exists(ctx, busyKey(ext)).Result()
	return err != nil || n == 0
}

// IdleSince is when each agent last finished a call (zero when never), for the longest-idle strategy.
func (s *Store) IdleSince(ctx context.Context, org uuid.UUID, exts []uuid.UUID) map[uuid.UUID]int64 {
	out := make(map[uuid.UUID]int64, len(exts))
	if len(exts) == 0 {
		return out
	}
	ids := make([]string, len(exts))
	for i, e := range exts {
		ids[i] = e.String()
	}
	scores, err := s.R.ZMScore(ctx, idleKey(org), ids...).Result()
	if err != nil {
		return out
	}
	for i, e := range exts {
		out[e] = int64(scores[i])
	}
	return out
}
