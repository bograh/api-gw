package ratelimit

import (
	"context"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// Result of a Take attempt.
type Result struct {
	Allowed   bool
	Limit     int64
	Remaining int64
	ResetAt   time.Time
	RetryAfter time.Duration
}

// Limiter is a token bucket rate limiter.
type Limiter interface {
	Take(ctx context.Context, key string, rate float64, burst int64) (Result, error)
}

const luaScript = `
local key = KEYS[1]
local rate = tonumber(ARGV[1])
local burst = tonumber(ARGV[2])
local now = tonumber(ARGV[3])
local requested = tonumber(ARGV[4])

local data = redis.call('HMGET', key, 'tokens', 'ts')
local tokens = tonumber(data[1])
local ts = tonumber(data[2])

if tokens == nil then
  tokens = burst
  ts = now
end

local delta = math.max(0, now - ts)
local filled = math.min(burst, tokens + delta * rate)
local allowed = 0
local remaining = filled
if filled >= requested then
  remaining = filled - requested
  allowed = 1
end

redis.call('HMSET', key, 'tokens', remaining, 'ts', now)
local ttl = math.ceil(burst / rate * 2)
if ttl < 1 then ttl = 1 end
redis.call('EXPIRE', key, ttl)

local reset = 0
if rate > 0 then
  reset = math.ceil((burst - remaining) / rate)
end
return {allowed, remaining, burst, reset}
`

// RedisLimiter implements token bucket via Redis Lua.
type RedisLimiter struct {
	client redis.UniversalClient
	script *redis.Script
	prefix string
}

func NewRedisLimiter(client redis.UniversalClient) *RedisLimiter {
	return &RedisLimiter{
		client: client,
		script: redis.NewScript(luaScript),
		prefix: "gw:rl:",
	}
}

func (l *RedisLimiter) Take(ctx context.Context, key string, rate float64, burst int64) (Result, error) {
	now := float64(time.Now().UnixMilli()) / 1000.0
	res, err := l.script.Run(ctx, l.client, []string{l.prefix + key}, rate, burst, now, 1).Slice()
	if err != nil {
		return Result{}, err
	}
	allowed := toInt64(res[0]) == 1
	remaining := toInt64(res[1])
	limit := toInt64(res[2])
	resetSec := toInt64(res[3])
	r := Result{
		Allowed:   allowed,
		Limit:     limit,
		Remaining: remaining,
		ResetAt:   time.Now().Add(time.Duration(resetSec) * time.Second),
	}
	if !allowed && rate > 0 {
		r.RetryAfter = time.Duration(float64(time.Second) / rate)
	}
	return r, nil
}

func toInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	default:
		return 0
	}
}

// LocalLimiter is an in-memory token bucket fallback.
type LocalLimiter struct {
	mu      sync.Mutex
	buckets map[string]*localBucket
}

type localBucket struct {
	tokens float64
	ts     time.Time
}

func NewLocalLimiter() *LocalLimiter {
	return &LocalLimiter{buckets: make(map[string]*localBucket)}
}

func (l *LocalLimiter) Take(_ context.Context, key string, rate float64, burst int64) (Result, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	b, ok := l.buckets[key]
	if !ok {
		b = &localBucket{tokens: float64(burst), ts: now}
		l.buckets[key] = b
	}
	elapsed := now.Sub(b.ts).Seconds()
	b.tokens = min(float64(burst), b.tokens+elapsed*rate)
	b.ts = now
	r := Result{Limit: burst, ResetAt: now.Add(time.Second)}
	if b.tokens >= 1 {
		b.tokens--
		r.Allowed = true
		r.Remaining = int64(b.tokens)
		return r, nil
	}
	r.Remaining = 0
	if rate > 0 {
		r.RetryAfter = time.Duration((1 - b.tokens) / rate * float64(time.Second))
	}
	return r, nil
}

// FallbackLimiter tries Redis then falls back to local.
type FallbackLimiter struct {
	Redis    *RedisLimiter
	Local    *LocalLimiter
	FailOpen bool
}

func (f *FallbackLimiter) Take(ctx context.Context, key string, rate float64, burst int64) (Result, error) {
	if f.Redis != nil {
		res, err := f.Redis.Take(ctx, key, rate, burst)
		if err == nil {
			return res, nil
		}
		if !f.FailOpen {
			return Result{}, err
		}
	}
	return f.Local.Take(ctx, key, rate, burst)
}
