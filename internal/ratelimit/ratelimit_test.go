package ratelimit_test

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"dev.ograh/internal/ratelimit"
)

func TestLocalLimiter(t *testing.T) {
	l := ratelimit.NewLocalLimiter()
	ctx := context.Background()
	allowed := 0
	for i := 0; i < 5; i++ {
		r, err := l.Take(ctx, "k", 1, 3)
		if err != nil {
			t.Fatal(err)
		}
		if r.Allowed {
			allowed++
		}
	}
	if allowed != 3 {
		t.Fatalf("allowed=%d", allowed)
	}
}

func TestRedisLimiter(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatal(err)
	}
	defer mr.Close()
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	l := ratelimit.NewRedisLimiter(client)
	ctx := context.Background()
	allowed := 0
	for i := 0; i < 5; i++ {
		r, err := l.Take(ctx, "user1", 10, 2)
		if err != nil {
			t.Fatal(err)
		}
		if r.Allowed {
			allowed++
		}
	}
	if allowed != 2 {
		t.Fatalf("allowed=%d", allowed)
	}
}
