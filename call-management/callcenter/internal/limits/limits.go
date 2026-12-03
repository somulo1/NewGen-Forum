// Package limits holds the counters that stop runaway or fraudulent calling: calls per person per minute, an organisation's
// minutes per day, and its calls in progress (channels). They live in Redis so every replica and engine node share them.
package limits

import (
	"context"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"callcenter/internal/directory"
	"callcenter/internal/httpx"
)

type Limits struct {
	R   *redis.Client
	Now func() time.Time
}

const staleCall = 12 * time.Hour // a slot older than this belongs to a call whose end was never reported

var (
	ErrRate     = httpx.Err(429, "too_many_calls", "You are calling too fast. Wait a minute and try again.")
	ErrOrgRate  = httpx.Err(429, "org_too_many_calls", "Your organisation is calling unusually fast, so new calls are paused for a minute.")
	ErrIntl     = httpx.Err(429, "international_used", "Your organisation has made today's allowed international calls.")
	ErrMinutes  = httpx.Err(429, "minutes_used", "Your organisation has used today's calling minutes.")
	ErrChannels = httpx.Err(429, "all_lines_busy", "All of your organisation's lines are busy. Try again shortly.")
)

// Rules are an organisation's outbound brakes (cc.outbound_rules).
type Rules struct {
	PerPersonPerMin int
	OrgPerMin       int
	IntlPerDay      int
}

// dayOf is the organisation's calendar day (its own time zone), for daily counters.
func dayOf(org *directory.Org, now time.Time) string {
	loc, err := time.LoadLocation(org.Timezone)
	if err != nil {
		loc = time.UTC
	}
	return now.In(loc).Format("20060102")
}

func minutesKey(org *directory.Org, now time.Time) string {
	return "cc:sec:" + org.ID.String() + ":" + dayOf(org, now)
}

func activeKey(org uuid.UUID) string { return "cc:active:" + org.String() }

// Admit is the early check when a person asks to call (the engine's Acquire is the one that holds a line). The counters
// stop a stolen account or a runaway script: per person and per organisation each minute, international calls each day.
func (l *Limits) Admit(ctx context.Context, org *directory.Org, person uuid.UUID, ru Rules, international bool) error {
	now := l.Now()
	minute := strconv.FormatInt(now.Unix()/60, 10)
	pk, ok := "cc:rate:"+person.String()+":"+minute, "cc:orate:"+org.ID.String()+":"+minute
	ik := "cc:intl:" + org.ID.String() + ":" + dayOf(org, now)
	pipe := l.R.TxPipeline()
	n := pipe.Incr(ctx, pk)
	pipe.Expire(ctx, pk, 2*time.Minute)
	on := pipe.Incr(ctx, ok)
	pipe.Expire(ctx, ok, 2*time.Minute)
	var intl *redis.IntCmd
	if international {
		intl = pipe.Incr(ctx, ik)
		pipe.Expire(ctx, ik, 48*time.Hour)
	}
	used := pipe.Get(ctx, minutesKey(org, now))
	active := pipe.ZCount(ctx, activeKey(org.ID), strconv.FormatInt(now.Add(-staleCall).Unix(), 10), "+inf")
	if _, err := pipe.Exec(ctx); err != nil && err != redis.Nil {
		return err
	}
	switch {
	case n.Val() > int64(ru.PerPersonPerMin):
		return ErrRate
	case on.Val() > int64(ru.OrgPerMin):
		return ErrOrgRate
	case intl != nil && intl.Val() > int64(ru.IntlPerDay):
		return ErrIntl
	}
	if sec, _ := used.Int64(); sec >= int64(org.DailyMinutesCap)*60 {
		return ErrMinutes
	}
	if active.Val() >= int64(org.ChannelLimit) {
		return ErrChannels
	}
	return nil
}

var acquire = redis.NewScript(`
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', ARGV[3])
if redis.call('ZSCORE', KEYS[1], ARGV[1]) then return 1 end
if redis.call('ZCARD', KEYS[1]) >= tonumber(ARGV[4]) then return 0 end
redis.call('ZADD', KEYS[1], ARGV[2], ARGV[1])
redis.call('EXPIRE', KEYS[1], 86400)
return 1`)

// Acquire holds one of the organisation's lines for a call; false when all are in use.
func (l *Limits) Acquire(ctx context.Context, org uuid.UUID, call uuid.UUID, limit int) (bool, error) {
	now := l.Now()
	n, err := acquire.Run(ctx, l.R, []string{activeKey(org)}, call.String(), now.Unix(), now.Add(-staleCall).Unix(), limit).Int()
	return n == 1, err
}

func (l *Limits) Release(ctx context.Context, org, call uuid.UUID) error {
	return l.R.ZRem(ctx, activeKey(org), call.String()).Err()
}

// AddTalk counts a finished call's seconds against the organisation's daily minutes.
func (l *Limits) AddTalk(ctx context.Context, org *directory.Org, seconds int) error {
	if seconds <= 0 {
		return nil
	}
	k := minutesKey(org, l.Now())
	pipe := l.R.TxPipeline()
	pipe.IncrBy(ctx, k, int64(seconds))
	pipe.Expire(ctx, k, 48*time.Hour)
	_, err := pipe.Exec(ctx)
	return err
}
