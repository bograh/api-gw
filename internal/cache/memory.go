package cache

import (
	"context"
	"container/list"
	"hash/fnv"
	"sync"
	"time"
)

type memItem struct {
	key   string
	entry *Entry
}

// MemoryStore is a sharded LRU cache.
type MemoryStore struct {
	shards []*memShard
}

type memShard struct {
	mu       sync.Mutex
	capacity int
	ll       *list.List
	items    map[string]*list.Element
}

func NewMemoryStore(capacity int, shards int) *MemoryStore {
	if capacity <= 0 {
		capacity = 1024
	}
	if shards <= 0 {
		shards = 16
	}
	per := capacity / shards
	if per < 1 {
		per = 1
	}
	s := &MemoryStore{shards: make([]*memShard, shards)}
	for i := range s.shards {
		s.shards[i] = &memShard{
			capacity: per,
			ll:       list.New(),
			items:    make(map[string]*list.Element),
		}
	}
	return s
}

func (s *MemoryStore) shard(key string) *memShard {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return s.shards[int(h.Sum32())%len(s.shards)]
}

func (s *MemoryStore) Get(_ context.Context, key string) (*Entry, bool, error) {
	sh := s.shard(key)
	sh.mu.Lock()
	defer sh.mu.Unlock()
	el, ok := sh.items[key]
	if !ok {
		return nil, false, nil
	}
	item := el.Value.(*memItem)
	if time.Now().After(item.entry.Expires) {
		sh.removeElement(el)
		return nil, false, nil
	}
	sh.ll.MoveToFront(el)
	return item.entry, true, nil
}

func (s *MemoryStore) Set(_ context.Context, key string, entry *Entry, ttl time.Duration) error {
	sh := s.shard(key)
	sh.mu.Lock()
	defer sh.mu.Unlock()
	entry.Expires = time.Now().Add(ttl)
	if el, ok := sh.items[key]; ok {
		sh.ll.MoveToFront(el)
		el.Value.(*memItem).entry = entry
		return nil
	}
	el := sh.ll.PushFront(&memItem{key: key, entry: entry})
	sh.items[key] = el
	for sh.ll.Len() > sh.capacity {
		sh.removeElement(sh.ll.Back())
	}
	return nil
}

func (s *MemoryStore) Delete(_ context.Context, key string) error {
	sh := s.shard(key)
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if el, ok := sh.items[key]; ok {
		sh.removeElement(el)
	}
	return nil
}

func (s *MemoryStore) DeletePrefix(_ context.Context, prefix string) error {
	for _, sh := range s.shards {
		sh.mu.Lock()
		var toDel []*list.Element
		for e := sh.ll.Front(); e != nil; e = e.Next() {
			if len(e.Value.(*memItem).key) >= len(prefix) && e.Value.(*memItem).key[:len(prefix)] == prefix {
				toDel = append(toDel, e)
			}
		}
		for _, e := range toDel {
			sh.removeElement(e)
		}
		sh.mu.Unlock()
	}
	return nil
}

func (s *MemoryStore) Close() error { return nil }

func (sh *memShard) removeElement(el *list.Element) {
	if el == nil {
		return
	}
	sh.ll.Remove(el)
	delete(sh.items, el.Value.(*memItem).key)
}
