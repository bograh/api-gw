package cache_test

import (
	"context"
	"testing"
	"time"

	"dev.ograh/internal/cache"
)

func TestMemoryStore(t *testing.T) {
	s := cache.NewMemoryStore(10, 2)
	ctx := context.Background()
	entry := &cache.Entry{Status: 200, Body: []byte("hi")}
	if err := s.Set(ctx, "k1", entry, time.Hour); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Get(ctx, "k1")
	if err != nil || !ok || string(got.Body) != "hi" {
		t.Fatalf("got=%v ok=%v err=%v", got, ok, err)
	}
	_ = s.Set(ctx, "prefix:a", entry, time.Hour)
	_ = s.Set(ctx, "prefix:b", entry, time.Hour)
	_ = s.DeletePrefix(ctx, "prefix:")
	_, ok, _ = s.Get(ctx, "prefix:a")
	if ok {
		t.Fatal("expected purged")
	}
}

func TestMemoryExpiry(t *testing.T) {
	s := cache.NewMemoryStore(10, 1)
	ctx := context.Background()
	_ = s.Set(ctx, "k", &cache.Entry{Status: 200, Body: []byte("x")}, 10*time.Millisecond)
	time.Sleep(20 * time.Millisecond)
	_, ok, _ := s.Get(ctx, "k")
	if ok {
		t.Fatal("expected expired")
	}
}
