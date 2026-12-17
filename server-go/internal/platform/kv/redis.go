package kv

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type RedisConfig struct {
	Addr        string
	Password    string
	DB          int
	DialTimeout time.Duration
	PoolSize    int
}

type respVal struct {
	kind   byte
	str    string
	num    int64
	arr    []respVal
	isNull bool
}

type redisConn struct {
	raw net.Conn
	r   *bufio.Reader
	w   *bufio.Writer
}

func (c *redisConn) close() error {
	return c.raw.Close()
}

// RedisStore implements Store over Redis 6/7+ using pure-Go RESP2 TCP connections
// so multi-node AutoWonder clusters share distributed locks, executor sets, PubSub, and DLQ streams.
type RedisStore struct {
	cfg    RedisConfig
	pool   chan *redisConn
	closed atomic.Bool

	subMu sync.Mutex
	subs  map[net.Conn]struct{}
}

func NewRedisStore(cfg RedisConfig) (*RedisStore, error) {
	addr := strings.TrimSpace(cfg.Addr)
	if addr == "" {
		return nil, errors.New("redis address is required")
	}
	if cfg.DialTimeout <= 0 {
		cfg.DialTimeout = 5 * time.Second
	}
	if cfg.PoolSize <= 0 {
		cfg.PoolSize = 16
	}
	s := &RedisStore{
		cfg:  cfg,
		pool: make(chan *redisConn, cfg.PoolSize),
		subs: make(map[net.Conn]struct{}),
	}
	if err := s.Ping(); err != nil {
		return nil, fmt.Errorf("redis ping (%s) failed: %w", addr, err)
	}
	return s, nil
}

func (s *RedisStore) dial() (*redisConn, error) {
	if s.closed.Load() {
		return nil, errors.New("redis store is closed")
	}
	raw, err := net.DialTimeout("tcp", s.cfg.Addr, s.cfg.DialTimeout)
	if err != nil {
		return nil, err
	}
	rc := &redisConn{
		raw: raw,
		r:   bufio.NewReaderSize(raw, 16*1024),
		w:   bufio.NewWriterSize(raw, 16*1024),
	}
	if s.cfg.Password != "" {
		res, err := execOnConn(rc, 5*time.Second, "AUTH", s.cfg.Password)
		if err != nil {
			_ = rc.close()
			return nil, err
		}
		if res.kind == '-' {
			_ = rc.close()
			return nil, errors.New(res.str)
		}
	}
	if s.cfg.DB > 0 {
		res, err := execOnConn(rc, 5*time.Second, "SELECT", strconv.Itoa(s.cfg.DB))
		if err != nil {
			_ = rc.close()
			return nil, err
		}
		if res.kind == '-' {
			_ = rc.close()
			return nil, errors.New(res.str)
		}
	}
	return rc, nil
}

func (s *RedisStore) acquire() (*redisConn, error) {
	select {
	case rc := <-s.pool:
		return rc, nil
	default:
		return s.dial()
	}
}

func (s *RedisStore) release(rc *redisConn) {
	if rc == nil {
		return
	}
	if s.closed.Load() {
		_ = rc.close()
		return
	}
	select {
	case s.pool <- rc:
	default:
		_ = rc.close()
	}
}

func (s *RedisStore) do(args ...string) (respVal, error) {
	for attempt := 0; attempt < 2; attempt++ {
		rc, err := s.acquire()
		if err != nil {
			return respVal{}, err
		}
		res, err := execOnConn(rc, 10*time.Second, args...)
		if err != nil {
			_ = rc.close()
			if attempt == 0 {
				continue
			}
			return respVal{}, err
		}
		s.release(rc)
		if res.kind == '-' {
			return res, errors.New(res.str)
		}
		return res, nil
	}
	return respVal{}, errors.New("redis command retry exhausted")
}

func execOnConn(rc *redisConn, timeout time.Duration, args ...string) (respVal, error) {
	if timeout > 0 {
		_ = rc.raw.SetDeadline(time.Now().Add(timeout))
		defer func() { _ = rc.raw.SetDeadline(time.Time{}) }()
	}
	if err := writeRespCommand(rc.w, args...); err != nil {
		return respVal{}, err
	}
	return readRespValue(rc.r)
}

func writeRespCommand(w *bufio.Writer, args ...string) error {
	if _, err := fmt.Fprintf(w, "*%d\r\n", len(args)); err != nil {
		return err
	}
	for _, a := range args {
		if _, err := fmt.Fprintf(w, "$%d\r\n%s\r\n", len(a), a); err != nil {
			return err
		}
	}
	return w.Flush()
}

func readRespLine(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"), nil
}

func readRespValue(r *bufio.Reader) (respVal, error) {
	prefix, err := r.ReadByte()
	if err != nil {
		return respVal{}, err
	}
	line, err := readRespLine(r)
	if err != nil {
		return respVal{}, err
	}
	switch prefix {
	case '+', '-':
		return respVal{kind: prefix, str: line}, nil
	case ':':
		n, err := strconv.ParseInt(line, 10, 64)
		if err != nil {
			return respVal{}, err
		}
		return respVal{kind: ':', num: n}, nil
	case '$':
		length, err := strconv.Atoi(line)
		if err != nil {
			return respVal{}, err
		}
		if length < 0 {
			return respVal{kind: '$', isNull: true}, nil
		}
		buf := make([]byte, length+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return respVal{}, err
		}
		return respVal{kind: '$', str: string(buf[:length])}, nil
	case '*':
		count, err := strconv.Atoi(line)
		if err != nil {
			return respVal{}, err
		}
		if count < 0 {
			return respVal{kind: '*', isNull: true}, nil
		}
		items := make([]respVal, count)
		for i := 0; i < count; i++ {
			item, err := readRespValue(r)
			if err != nil {
				return respVal{}, err
			}
			items[i] = item
		}
		return respVal{kind: '*', arr: items}, nil
	default:
		return respVal{}, fmt.Errorf("unexpected RESP prefix byte %q", prefix)
	}
}

func (s *RedisStore) Ping() error {
	res, err := s.do("PING")
	if err != nil {
		return err
	}
	if strings.ToUpper(res.str) != "PONG" {
		return fmt.Errorf("unexpected PING response: %q", res.str)
	}
	return nil
}

func (s *RedisStore) Set(key, value string, ttl time.Duration) {
	if ttl > 0 {
		ms := ttl.Milliseconds()
		if ms <= 0 {
			ms = 1
		}
		_, _ = s.do("SET", key, value, "PX", strconv.FormatInt(ms, 10))
		return
	}
	_, _ = s.do("SET", key, value)
}

func (s *RedisStore) Get(key string) (string, bool) {
	res, err := s.do("GET", key)
	if err != nil || res.isNull {
		return "", false
	}
	return res.str, true
}

func (s *RedisStore) SetNX(key, value string, ttl time.Duration) bool {
	var res respVal
	var err error
	if ttl > 0 {
		ms := ttl.Milliseconds()
		if ms <= 0 {
			ms = 1
		}
		res, err = s.do("SET", key, value, "NX", "PX", strconv.FormatInt(ms, 10))
	} else {
		res, err = s.do("SET", key, value, "NX")
	}
	if err != nil || res.isNull {
		return false
	}
	return res.kind == '+' && strings.EqualFold(res.str, "OK")
}

func (s *RedisStore) Del(keys ...string) {
	if len(keys) == 0 {
		return
	}
	args := make([]string, 0, 1+len(keys))
	args = append(args, "DEL")
	args = append(args, keys...)
	_, _ = s.do(args...)
}

func (s *RedisStore) Expire(key string, ttl time.Duration) bool {
	ms := ttl.Milliseconds()
	if ms <= 0 {
		ms = 1
	}
	res, err := s.do("PEXPIRE", key, strconv.FormatInt(ms, 10))
	return err == nil && res.num == 1
}

func (s *RedisStore) SAdd(key string, members ...string) {
	if len(members) == 0 {
		return
	}
	args := make([]string, 0, 2+len(members))
	args = append(args, "SADD", key)
	args = append(args, members...)
	_, _ = s.do(args...)
}

func (s *RedisStore) SRem(key string, members ...string) {
	if len(members) == 0 {
		return
	}
	args := make([]string, 0, 2+len(members))
	args = append(args, "SREM", key)
	args = append(args, members...)
	_, _ = s.do(args...)
}

func (s *RedisStore) SMembers(key string) []string {
	res, err := s.do("SMEMBERS", key)
	if err != nil || res.isNull {
		return nil
	}
	out := make([]string, 0, len(res.arr))
	for _, item := range res.arr {
		if !item.isNull {
			out = append(out, item.str)
		}
	}
	return out
}

func (s *RedisStore) Publish(channel, payload string) {
	_, _ = s.do("PUBLISH", channel, payload)
}

func (s *RedisStore) Subscribe(channel string, buffer int) (<-chan string, func()) {
	if buffer <= 0 {
		buffer = 64
	}
	ch := make(chan string, buffer)
	rc, err := s.dial()
	if err != nil {
		close(ch)
		return ch, func() {}
	}
	if err := writeRespCommand(rc.w, "SUBSCRIBE", channel); err != nil {
		_ = rc.close()
		close(ch)
		return ch, func() {}
	}
	// Wait synchronously for the initial `["subscribe", channel, N]` ACK so callers never miss an immediate Publish.
	_ = rc.raw.SetReadDeadline(time.Now().Add(5 * time.Second))
	ack, err := readRespValue(rc.r)
	_ = rc.raw.SetReadDeadline(time.Time{})
	if err != nil || len(ack.arr) < 2 || !strings.EqualFold(ack.arr[0].str, "subscribe") {
		_ = rc.close()
		close(ch)
		return ch, func() {}
	}

	s.subMu.Lock()
	s.subs[rc.raw] = struct{}{}
	s.subMu.Unlock()

	var unsubOnce sync.Once
	var stopped atomic.Bool
	unsub := func() {
		unsubOnce.Do(func() {
			stopped.Store(true)
			s.subMu.Lock()
			delete(s.subs, rc.raw)
			s.subMu.Unlock()
			_ = rc.close()
		})
	}

	go func() {
		defer close(ch)
		for !stopped.Load() && !s.closed.Load() {
			frame, err := readRespValue(rc.r)
			if err != nil {
				return
			}
			if len(frame.arr) >= 3 && strings.EqualFold(frame.arr[0].str, "message") {
				select {
				case ch <- frame.arr[2].str:
				default:
				}
			}
		}
	}()

	return ch, unsub
}

func (s *RedisStore) XAdd(stream string, maxLen int, fields map[string]string) string {
	if len(fields) == 0 {
		return ""
	}
	args := make([]string, 0, 5+len(fields)*2)
	args = append(args, "XADD", stream)
	if maxLen > 0 {
		args = append(args, "MAXLEN", strconv.Itoa(maxLen))
	}
	args = append(args, "*")
	for k, v := range fields {
		args = append(args, k, v)
	}
	res, err := s.do(args...)
	if err != nil {
		return ""
	}
	return res.str
}

func (s *RedisStore) XRange(stream string) []StreamEntry {
	res, err := s.do("XRANGE", stream, "-", "+")
	if err != nil || res.isNull {
		return nil
	}
	out := make([]StreamEntry, 0, len(res.arr))
	for _, row := range res.arr {
		if len(row.arr) < 2 {
			continue
		}
		id := row.arr[0].str
		kvArr := row.arr[1].arr
		fields := make(map[string]string, len(kvArr)/2)
		for i := 0; i+1 < len(kvArr); i += 2 {
			fields[kvArr[i].str] = kvArr[i+1].str
		}
		out = append(out, StreamEntry{ID: id, Fields: fields})
	}
	return out
}

func (s *RedisStore) Close() error {
	if !s.closed.CompareAndSwap(false, true) {
		return nil
	}
	s.subMu.Lock()
	for conn := range s.subs {
		_ = conn.Close()
	}
	s.subs = make(map[net.Conn]struct{})
	s.subMu.Unlock()

	for {
		select {
		case rc := <-s.pool:
			_ = rc.close()
		default:
			return nil
		}
	}
}
