package kv

import (
	"testing"
	"time"
)

func TestMemoryStorePrimitives(t *testing.T) {
	s := NewMemoryStore()
	if !s.SetNX("dispatch:lock:1", "node-a", time.Second) {
		t.Fatalf("first SetNX must succeed")
	}
	if s.SetNX("dispatch:lock:1", "node-b", time.Second) {
		t.Fatalf("second SetNX must fail while locked")
	}
	s.SAdd("agent:execs:42", "9001", "9002")
	if len(s.SMembers("agent:execs:42")) != 2 {
		t.Fatalf("expected 2 members")
	}
	ch, unsub := s.Subscribe("node:dispatch:broadcast", 4)
	defer unsub()
	s.Publish("node:dispatch:broadcast", `{"dispatchId":1}`)
	if msg := <-ch; msg != `{"dispatchId":1}` {
		t.Fatalf("unexpected pubsub message: %s", msg)
	}
	s.XAdd("autowonder:im-notification:dlq", 2, map[string]string{"id": "1"})
	s.XAdd("autowonder:im-notification:dlq", 2, map[string]string{"id": "2"})
	s.XAdd("autowonder:im-notification:dlq", 2, map[string]string{"id": "3"})
	if len(s.XRange("autowonder:im-notification:dlq")) != 2 {
		t.Fatalf("expected bounded stream length 2")
	}
}
