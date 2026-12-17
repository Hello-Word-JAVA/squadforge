package kv

import (
	"bufio"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type miniRespServer struct {
	ln net.Listener

	mu      sync.Mutex
	kv      map[string]entry
	sets    map[string]map[string]struct{}
	streams map[string][]StreamEntry
	subs    map[string]map[*bufio.Writer]struct{}
	seq     int64
}

func startMiniRespServer(t *testing.T) *miniRespServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	srv := &miniRespServer{
		ln:      ln,
		kv:      make(map[string]entry),
		sets:    make(map[string]map[string]struct{}),
		streams: make(map[string][]StreamEntry),
		subs:    make(map[string]map[*bufio.Writer]struct{}),
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.handleConn(conn)
		}
	}()
	return srv
}

func (m *miniRespServer) handleConn(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	w := bufio.NewWriter(conn)
	var subscribedChannels []string
	defer func() {
		if len(subscribedChannels) > 0 {
			m.mu.Lock()
			for _, ch := range subscribedChannels {
				delete(m.subs[ch], w)
			}
			m.mu.Unlock()
		}
	}()

	for {
		val, err := readRespValue(r)
		if err != nil || len(val.arr) == 0 {
			return
		}
		args := make([]string, len(val.arr))
		for i, a := range val.arr {
			args[i] = a.str
		}
		cmd := strings.ToUpper(args[0])
		m.mu.Lock()
		switch cmd {
		case "PING":
			_, _ = w.WriteString("+PONG\r\n")
		case "AUTH", "SELECT":
			_, _ = w.WriteString("+OK\r\n")
		case "SET":
			key, value := args[1], args[2]
			nx := false
			var ttl time.Duration
			for i := 3; i < len(args); i++ {
				switch strings.ToUpper(args[i]) {
				case "NX":
					nx = true
				case "PX":
					if i+1 < len(args) {
						ms, _ := strconv.ParseInt(args[i+1], 10, 64)
						ttl = time.Duration(ms) * time.Millisecond
						i++
					}
				}
			}
			if nx {
				if cur, ok := m.kv[key]; ok && (cur.expiresAt.IsZero() || time.Now().Before(cur.expiresAt)) {
					_, _ = w.WriteString("$-1\r\n")
					break
				}
			}
			var exp time.Time
			if ttl > 0 {
				exp = time.Now().Add(ttl)
			}
			m.kv[key] = entry{val: value, expiresAt: exp}
			_, _ = w.WriteString("+OK\r\n")
		case "GET":
			cur, ok := m.kv[args[1]]
			if !ok || (!cur.expiresAt.IsZero() && time.Now().After(cur.expiresAt)) {
				delete(m.kv, args[1])
				_, _ = w.WriteString("$-1\r\n")
			} else {
				_, _ = fmt.Fprintf(w, "$%d\r\n%s\r\n", len(cur.val), cur.val)
			}
		case "DEL":
			var removed int
			for _, k := range args[1:] {
				if _, ok := m.kv[k]; ok {
					delete(m.kv, k)
					removed++
				}
				delete(m.sets, k)
			}
			_, _ = fmt.Fprintf(w, ":%d\r\n", removed)
		case "PEXPIRE":
			cur, ok := m.kv[args[1]]
			if !ok {
				_, _ = w.WriteString(":0\r\n")
			} else {
				ms, _ := strconv.ParseInt(args[2], 10, 64)
				cur.expiresAt = time.Now().Add(time.Duration(ms) * time.Millisecond)
				m.kv[args[1]] = cur
				_, _ = w.WriteString(":1\r\n")
			}
		case "SADD":
			set := m.sets[args[1]]
			if set == nil {
				set = make(map[string]struct{})
				m.sets[args[1]] = set
			}
			var added int
			for _, mem := range args[2:] {
				if _, ok := set[mem]; !ok {
					set[mem] = struct{}{}
					added++
				}
			}
			_, _ = fmt.Fprintf(w, ":%d\r\n", added)
		case "SREM":
			set := m.sets[args[1]]
			var removed int
			for _, mem := range args[2:] {
				if _, ok := set[mem]; ok {
					delete(set, mem)
					removed++
				}
			}
			_, _ = fmt.Fprintf(w, ":%d\r\n", removed)
		case "SMEMBERS":
			set := m.sets[args[1]]
			_, _ = fmt.Fprintf(w, "*%d\r\n", len(set))
			for mem := range set {
				_, _ = fmt.Fprintf(w, "$%d\r\n%s\r\n", len(mem), mem)
			}
		case "SUBSCRIBE":
			ch := args[1]
			if m.subs[ch] == nil {
				m.subs[ch] = make(map[*bufio.Writer]struct{})
			}
			m.subs[ch][w] = struct{}{}
			subscribedChannels = append(subscribedChannels, ch)
			_, _ = fmt.Fprintf(w, "*3\r\n$9\r\nsubscribe\r\n$%d\r\n%s\r\n:1\r\n", len(ch), ch)
		case "PUBLISH":
			ch, payload := args[1], args[2]
			var delivered int
			for subW := range m.subs[ch] {
				_, _ = fmt.Fprintf(subW, "*3\r\n$7\r\nmessage\r\n$%d\r\n%s\r\n$%d\r\n%s\r\n", len(ch), ch, len(payload), payload)
				_ = subW.Flush()
				delivered++
			}
			_, _ = fmt.Fprintf(w, ":%d\r\n", delivered)
		case "XADD":
			stream := args[1]
			idx := 2
			maxLen := 0
			if idx+1 < len(args) && strings.EqualFold(args[idx], "MAXLEN") {
				maxLen, _ = strconv.Atoi(args[idx+1])
				idx += 2
			}
			if idx < len(args) && args[idx] == "*" {
				idx++
			}
			fields := make(map[string]string)
			for idx+1 < len(args) {
				fields[args[idx]] = args[idx+1]
				idx += 2
			}
			m.seq++
			id := fmt.Sprintf("%d-%d", time.Now().UnixMilli(), m.seq)
			list := append(m.streams[stream], StreamEntry{ID: id, Fields: fields})
			if maxLen > 0 && len(list) > maxLen {
				list = list[len(list)-maxLen:]
			}
			m.streams[stream] = list
			_, _ = fmt.Fprintf(w, "$%d\r\n%s\r\n", len(id), id)
		case "XRANGE":
			list := m.streams[args[1]]
			_, _ = fmt.Fprintf(w, "*%d\r\n", len(list))
			for _, item := range list {
				_, _ = fmt.Fprintf(w, "*2\r\n$%d\r\n%s\r\n*%d\r\n", len(item.ID), item.ID, len(item.Fields)*2)
				for fk, fv := range item.Fields {
					_, _ = fmt.Fprintf(w, "$%d\r\n%s\r\n$%d\r\n%s\r\n", len(fk), fk, len(fv), fv)
				}
			}
		default:
			_, _ = fmt.Fprintf(w, "-ERR unknown command %s\r\n", cmd)
		}
		_ = w.Flush()
		m.mu.Unlock()
	}
}

func TestRedisStoreDualNodeCrossReadWriteLocksPubSubAndStreams(t *testing.T) {
	srv := startMiniRespServer(t)
	addr := srv.ln.Addr().String()

	nodeA, err := NewRedisStore(RedisConfig{Addr: addr})
	if err != nil {
		t.Fatalf("connect nodeA: %v", err)
	}
	defer nodeA.Close()

	nodeB, err := NewRedisStore(RedisConfig{Addr: addr})
	if err != nil {
		t.Fatalf("connect nodeB: %v", err)
	}
	defer nodeB.Close()

	// 1. Cross-node Set / Get
	nodeA.Set("cluster:session:42", "active-user-42", 10*time.Second)
	got, ok := nodeB.Get("cluster:session:42")
	if !ok || got != "active-user-42" {
		t.Fatalf("expected nodeB to read nodeA value, got ok=%v val=%q", ok, got)
	}

	// 2. Cross-node SetNX distributed lock deduplication
	if !nodeA.SetNX("lock:scheduler:tick", "nodeA", 10*time.Second) {
		t.Fatalf("expected nodeA to win SetNX")
	}
	if nodeB.SetNX("lock:scheduler:tick", "nodeB", 10*time.Second) {
		t.Fatalf("expected nodeB SetNX to fail while nodeA holds lock")
	}
	nodeA.Del("lock:scheduler:tick")
	if !nodeB.SetNX("lock:scheduler:tick", "nodeB", 10*time.Second) {
		t.Fatalf("expected nodeB to acquire lock after nodeA Del")
	}

	// 3. Cross-node Executor online sets
	nodeA.SAdd("agent:execs:9", "101", "102")
	nodeB.SAdd("agent:execs:9", "103")
	members := nodeB.SMembers("agent:execs:9")
	sort.Strings(members)
	if strings.Join(members, ",") != "101,102,103" {
		t.Fatalf("unexpected shared set members: %v", members)
	}
	nodeA.SRem("agent:execs:9", "102")
	membersAfter := nodeB.SMembers("agent:execs:9")
	sort.Strings(membersAfter)
	if strings.Join(membersAfter, ",") != "101,103" {
		t.Fatalf("unexpected shared set after SRem: %v", membersAfter)
	}

	// 4. Cross-node PubSub delivery
	subCh, unsub := nodeB.Subscribe("ws:tenant:1", 8)
	defer unsub()
	nodeA.Publish("ws:tenant:1", `{"topic":"dispatch.updated","id":77}`)
	select {
	case msg := <-subCh:
		if !strings.Contains(msg, `"id":77`) {
			t.Fatalf("unexpected pubsub payload: %s", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for cross-node PubSub message")
	}

	// 5. Cross-node DLQ stream
	id := nodeA.XAdd("dlq:im", 10, map[string]string{"eventId": "ev-1", "reason": "webhook_503"})
	if id == "" {
		t.Fatalf("expected non-empty stream entry id")
	}
	entries := nodeB.XRange("dlq:im")
	if len(entries) != 1 || entries[0].Fields["eventId"] != "ev-1" {
		t.Fatalf("expected nodeB to read DLQ stream entry from nodeA, got %+v", entries)
	}
}
