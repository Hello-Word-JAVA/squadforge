package kv

import (
	"fmt"
	"sync"
	"time"
)

type entry struct {
	val       string
	expiresAt time.Time
}

type StreamEntry struct {
	ID     string
	Fields map[string]string
}

// Store defines AutoWonder's shared distributed/local KV, Set, PubSub, and Stream contract.
type Store interface {
	Set(key, value string, ttl time.Duration)
	Get(key string) (string, bool)
	SetNX(key, value string, ttl time.Duration) bool
	Del(keys ...string)
	Expire(key string, ttl time.Duration) bool
	SAdd(key string, members ...string)
	SRem(key string, members ...string)
	SMembers(key string) []string
	Publish(channel, payload string)
	Subscribe(channel string, buffer int) (<-chan string, func())
	XAdd(stream string, maxLen int, fields map[string]string) string
	XRange(stream string) []StreamEntry
	Close() error
}

// MemoryStore provides a fast, goroutine-safe Redis-compatible primitive layer (KV with TTL,
// SetNX locks, Sets for `agent:execs:{id}`, PubSub for cross-node/realtime broadcast, and bounded Streams for DLQ).
type MemoryStore struct {
	mu      sync.RWMutex
	kv      map[string]entry
	sets    map[string]map[string]struct{}
	subs    map[string][]chan string
	streams map[string][]StreamEntry
	seq     uint64
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		kv:      make(map[string]entry),
		sets:    make(map[string]map[string]struct{}),
		subs:    make(map[string][]chan string),
		streams: make(map[string][]StreamEntry),
	}
}

func (s *MemoryStore) Set(key, value string, ttl time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var exp time.Time
	if ttl > 0 {
		exp = time.Now().Add(ttl)
	}
	s.kv[key] = entry{val: value, expiresAt: exp}
}

func (s *MemoryStore) Get(key string) (string, bool) {
	s.mu.RLock()
	e, ok := s.kv[key]
	s.mu.RUnlock()
	if !ok {
		return "", false
	}
	if !e.expiresAt.IsZero() && time.Now().After(e.expiresAt) {
		s.Del(key)
		return "", false
	}
	return e.val, true
}

func (s *MemoryStore) SetNX(key, value string, ttl time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.kv[key]; ok {
		if e.expiresAt.IsZero() || time.Now().Before(e.expiresAt) {
			return false
		}
	}
	var exp time.Time
	if ttl > 0 {
		exp = time.Now().Add(ttl)
	}
	s.kv[key] = entry{val: value, expiresAt: exp}
	return true
}

func (s *MemoryStore) Del(keys ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range keys {
		delete(s.kv, k)
		delete(s.sets, k)
	}
}

func (s *MemoryStore) Expire(key string, ttl time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.kv[key]
	if !ok {
		return false
	}
	if !e.expiresAt.IsZero() && time.Now().After(e.expiresAt) {
		delete(s.kv, key)
		return false
	}
	e.expiresAt = time.Now().Add(ttl)
	s.kv[key] = e
	return true
}

func (s *MemoryStore) SAdd(key string, members ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	set, ok := s.sets[key]
	if !ok {
		set = make(map[string]struct{})
		s.sets[key] = set
	}
	for _, m := range members {
		set[m] = struct{}{}
	}
}

func (s *MemoryStore) SRem(key string, members ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	set, ok := s.sets[key]
	if !ok {
		return
	}
	for _, m := range members {
		delete(set, m)
	}
	if len(set) == 0 {
		delete(s.sets, key)
	}
}

func (s *MemoryStore) SMembers(key string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	set := s.sets[key]
	out := make([]string, 0, len(set))
	for m := range set {
		out = append(out, m)
	}
	return out
}

func (s *MemoryStore) Publish(channel, payload string) {
	s.mu.RLock()
	listeners := append([]chan string(nil), s.subs[channel]...)
	s.mu.RUnlock()
	for _, ch := range listeners {
		select {
		case ch <- payload:
		default:
		}
	}
}

func (s *MemoryStore) Subscribe(channel string, buffer int) (<-chan string, func()) {
	if buffer <= 0 {
		buffer = 64
	}
	ch := make(chan string, buffer)
	s.mu.Lock()
	s.subs[channel] = append(s.subs[channel], ch)
	s.mu.Unlock()
	unsub := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		list := s.subs[channel]
		for i, item := range list {
			if item == ch {
				s.subs[channel] = append(list[:i], list[i+1:]...)
				close(ch)
				break
			}
		}
	}
	return ch, unsub
}

func (s *MemoryStore) XAdd(stream string, maxLen int, fields map[string]string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	id := fmt.Sprintf("%d-%d", time.Now().UnixMilli(), s.seq)
	copied := make(map[string]string, len(fields))
	for k, v := range fields {
		copied[k] = v
	}
	list := append(s.streams[stream], StreamEntry{ID: id, Fields: copied})
	if maxLen > 0 && len(list) > maxLen {
		list = list[len(list)-maxLen:]
	}
	s.streams[stream] = list
	return id
}

func (s *MemoryStore) XRange(stream string) []StreamEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	src := s.streams[stream]
	out := make([]StreamEntry, len(src))
	copy(out, src)
	return out
}

func (s *MemoryStore) Close() error {
	return nil
}
