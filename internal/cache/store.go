package cache

import (
	"context"
	"time"
)

// Entry is a cached HTTP response.
type Entry struct {
	Status  int
	Headers map[string][]string
	Body    []byte
	Expires time.Time
}

// Store abstracts cache backends.
type Store interface {
	Get(ctx context.Context, key string) (*Entry, bool, error)
	Set(ctx context.Context, key string, entry *Entry, ttl time.Duration) error
	Delete(ctx context.Context, key string) error
	DeletePrefix(ctx context.Context, prefix string) error
	Close() error
}

// NopStore is a no-op cache.
type NopStore struct{}

func (NopStore) Get(context.Context, string) (*Entry, bool, error) { return nil, false, nil }
func (NopStore) Set(context.Context, string, *Entry, time.Duration) error { return nil }
func (NopStore) Delete(context.Context, string) error                     { return nil }
func (NopStore) DeletePrefix(context.Context, string) error               { return nil }
func (NopStore) Close() error                                             { return nil }
