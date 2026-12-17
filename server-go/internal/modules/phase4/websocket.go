package phase4

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
)

const (
	maxExecutorWSMessageBytes = 256 * 1024
	executorReplacedCloseCode = 4001
	executorReplacedReason    = "executor connection replaced"
	wsWriteTimeout            = 10 * time.Second
)

var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  16 * 1024,
	WriteBufferSize: 16 * 1024,
	CheckOrigin: func(_ *http.Request) bool {
		return true
	},
}

var dispatchOrderedFrameTypes = map[string]bool{
	"TASK_ACK":          true,
	"TASK_PROGRESS":     true,
	"TASK_RESULT":       true,
	"TASK_BUSY":         true,
	"TASK_PAUSED":       true,
	"TASK_PAUSE_FAILED": true,
	"TASK_GUIDANCE_ACK": true,
	"TASK_STEER_ACK":    true,
	"ARTIFACT_UPLOADED": true,
	"TASK_HANDOFF":      true,
}

// --- ExecutorSession & SessionRegistry ---

type ExecutorSession struct {
	SessionID               string
	ExecutorID              int64
	AgentID                 int64
	TenantID                int64
	MaxConcurrentDispatches int
	Conn                    *websocket.Conn

	writeMu sync.Mutex
	closed  atomic.Bool
	hbRev   atomic.Int64
}

func (s *ExecutorSession) IsOpen() bool {
	return s != nil && s.Conn != nil && !s.closed.Load()
}

func (s *ExecutorSession) SendText(payload string) error {
	if !s.IsOpen() {
		return fmt.Errorf("executor session closed")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.closed.Load() {
		return fmt.Errorf("executor session closed")
	}
	_ = s.Conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
	return s.Conn.WriteMessage(websocket.TextMessage, []byte(payload))
}

func (s *ExecutorSession) SendJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.SendText(string(b))
}

func (s *ExecutorSession) NextHeartbeatRev() int64 {
	return s.hbRev.Add(1)
}

func (s *ExecutorSession) IsLatestHeartbeat(rev int64) bool {
	return s.hbRev.Load() == rev
}

func (s *ExecutorSession) CloseWithReason(code int, reason string) {
	if s == nil || !s.closed.CompareAndSwap(false, true) {
		return
	}
	if s.Conn != nil {
		s.writeMu.Lock()
		_ = s.Conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		_ = s.Conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason))
		_ = s.Conn.Close()
		s.writeMu.Unlock()
	}
}

func (s *ExecutorSession) Close() {
	s.CloseWithReason(websocket.CloseNormalClosure, "closed")
}

type SessionRegistry struct {
	mu           sync.RWMutex
	byExecutorID map[int64]*ExecutorSession
	bySessionID  map[string]int64
}

func NewSessionRegistry() *SessionRegistry {
	return &SessionRegistry{
		byExecutorID: make(map[int64]*ExecutorSession),
		bySessionID:  make(map[string]int64),
	}
}

func (r *SessionRegistry) Register(sess *ExecutorSession) {
	r.mu.Lock()
	prev := r.byExecutorID[sess.ExecutorID]
	if prev != nil && prev != sess {
		delete(r.bySessionID, prev.SessionID)
	}
	r.byExecutorID[sess.ExecutorID] = sess
	r.bySessionID[sess.SessionID] = sess.ExecutorID
	r.mu.Unlock()

	if prev != nil && prev != sess {
		prev.CloseWithReason(executorReplacedCloseCode, executorReplacedReason)
	}
}

func (r *SessionRegistry) FindByExecutorID(executorID int64) *ExecutorSession {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.byExecutorID[executorID]
}

func (r *SessionRegistry) IsCurrent(sess *ExecutorSession) bool {
	if sess == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.byExecutorID[sess.ExecutorID] == sess
}

func (r *SessionRegistry) RemoveBySessionID(sessionID string) *ExecutorSession {
	r.mu.Lock()
	defer r.mu.Unlock()
	exID, ok := r.bySessionID[sessionID]
	if !ok {
		return nil
	}
	delete(r.bySessionID, sessionID)
	cur := r.byExecutorID[exID]
	if cur != nil && cur.SessionID == sessionID {
		delete(r.byExecutorID, exID)
		return cur
	}
	return nil
}

// --- PresenceManager (KV backed) ---

type PresenceSnapshot struct {
	SessionID          string   `json:"sessionId"`
	Capacity           int      `json:"capacity"`
	InventoryReady     bool     `json:"inventoryReady"`
	RunningDispatchIDs []int64  `json:"runningDispatchIds"`
	OwnedDispatchIDs   []int64  `json:"ownedDispatchIds"`
	ProtocolFeatures   []string `json:"protocolFeatures"`
	ReportedAt         int64    `json:"reportedAt"`
}

type ExecutorPresenceState struct {
	Online   bool
	Features map[string]bool
	Version  string
	Model    string
	Capacity int
	Snapshot *PresenceSnapshot
}

type PresenceManager struct {
	d      *app.Deps
	nodeID string
}

func NewPresenceManager(d *app.Deps, nodeID string) *PresenceManager {
	return &PresenceManager{d: d, nodeID: nodeID}
}

func onlineKVKey(id int64) string   { return fmt.Sprintf("exec:online:%d", id) }
func routeKVKey(id int64) string    { return fmt.Sprintf("exec:route:%d", id) }
func sessionKVKey(id int64) string  { return fmt.Sprintf("exec:session:%d", id) }
func capacityKVKey(id int64) string { return fmt.Sprintf("exec:capacity:%d", id) }
func featuresKVKey(id int64) string { return fmt.Sprintf("exec:protocol-features:%d", id) }
func versionKVKey(id int64) string  { return fmt.Sprintf("exec:version:%d", id) }
func modelKVKey(id int64) string    { return fmt.Sprintf("exec:model:%d", id) }
func snapshotKVKey(id int64) string { return fmt.Sprintf("exec:snapshot:%d", id) }
func runningKVKey(id int64) string  { return fmt.Sprintf("exec:running-dispatches:%d", id) }
func deletedKVKey(id int64) string  { return fmt.Sprintf("exec:deleted:%d", id) }
func agentExecsKey(agentID int64) string {
	return fmt.Sprintf("agent:execs:%d", agentID)
}

func normalizeCapacity(raw string) int {
	if strings.TrimSpace(raw) == "" {
		return 3
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return 1
	}
	if n > 50 {
		return 50
	}
	return n
}

func (p *PresenceManager) AnnounceAndRegister(sess *ExecutorSession) bool {
	if p.d == nil || p.d.KV == nil || sess == nil || sess.SessionID == "" {
		return false
	}
	if _, deleted := p.d.KV.Get(deletedKVKey(sess.ExecutorID)); deleted {
		return false
	}
	p.d.KV.Set(sessionKVKey(sess.ExecutorID), sess.SessionID, presenceTTL)
	p.d.KV.Set(onlineKVKey(sess.ExecutorID), p.nodeID, presenceTTL)
	p.d.KV.Set(routeKVKey(sess.ExecutorID), p.nodeID, presenceTTL)
	p.d.KV.Set(capacityKVKey(sess.ExecutorID), strconv.Itoa(sess.MaxConcurrentDispatches), presenceTTL)
	snap := PresenceSnapshot{
		SessionID:          sess.SessionID,
		Capacity:           sess.MaxConcurrentDispatches,
		InventoryReady:     false,
		RunningDispatchIDs: []int64{},
		OwnedDispatchIDs:   []int64{},
		ProtocolFeatures:   []string{},
		ReportedAt:         time.Now().UnixMilli(),
	}
	p.d.KV.Set(snapshotKVKey(sess.ExecutorID), mustJSON(snap), presenceTTL)
	p.d.KV.SAdd(agentExecsKey(sess.AgentID), strconv.FormatInt(sess.ExecutorID, 10))
	p.d.KV.Publish(broadcastChannel, fmt.Sprintf(`{"type":"SESSION_REPLACED","executorId":%d,"sessionId":%q}`, sess.ExecutorID, sess.SessionID))
	return true
}

func (p *PresenceManager) PublishHeartbeat(sess *ExecutorSession, features []string, version, model string, runningIDs, ownedIDs []int64, invReady bool, capacity int) string {
	if p.d == nil || p.d.KV == nil || sess == nil {
		return "STALE_SESSION"
	}
	if _, deleted := p.d.KV.Get(deletedKVKey(sess.ExecutorID)); deleted {
		return "DELETED"
	}
	curSess, ok := p.d.KV.Get(sessionKVKey(sess.ExecutorID))
	if ok && curSess != "" && curSess != sess.SessionID {
		return "STALE_SESSION"
	}
	if capacity <= 0 {
		capacity = sess.MaxConcurrentDispatches
	}
	if capacity > 50 {
		capacity = 50
	}

	uniqFeatures := make([]string, 0, len(features))
	seenF := make(map[string]bool)
	for _, f := range features {
		f = strings.TrimSpace(f)
		if f != "" && !seenF[f] {
			seenF[f] = true
			uniqFeatures = append(uniqFeatures, f)
		}
	}
	sort.Strings(uniqFeatures)

	if runningIDs == nil {
		runningIDs = []int64{}
	}
	if ownedIDs == nil {
		ownedIDs = runningIDs
	}

	snap := PresenceSnapshot{
		SessionID:          sess.SessionID,
		Capacity:           capacity,
		InventoryReady:     invReady,
		RunningDispatchIDs: runningIDs,
		OwnedDispatchIDs:   ownedIDs,
		ProtocolFeatures:   uniqFeatures,
		ReportedAt:         time.Now().UnixMilli(),
	}
	p.d.KV.Set(sessionKVKey(sess.ExecutorID), sess.SessionID, presenceTTL)
	p.d.KV.Set(onlineKVKey(sess.ExecutorID), p.nodeID, presenceTTL)
	p.d.KV.Set(routeKVKey(sess.ExecutorID), p.nodeID, presenceTTL)
	p.d.KV.Set(capacityKVKey(sess.ExecutorID), strconv.Itoa(capacity), presenceTTL)
	p.d.KV.Set(featuresKVKey(sess.ExecutorID), mustJSON(uniqFeatures), presenceTTL)
	p.d.KV.Set(runningKVKey(sess.ExecutorID), mustJSON(runningIDs), presenceTTL)
	p.d.KV.Set(snapshotKVKey(sess.ExecutorID), mustJSON(snap), presenceTTL)
	if strings.TrimSpace(version) != "" {
		p.RecordVersion(sess.ExecutorID, version)
	}
	if strings.TrimSpace(model) != "" {
		p.RecordModel(sess.ExecutorID, model)
	}
	p.d.KV.SAdd(agentExecsKey(sess.AgentID), strconv.FormatInt(sess.ExecutorID, 10))
	return "APPLIED"
}

func (p *PresenceManager) RecordVersion(executorID int64, version string) {
	if p.d == nil || p.d.KV == nil {
		return
	}
	v := truncateRunes(strings.TrimSpace(version), 64)
	if v != "" {
		p.d.KV.Set(versionKVKey(executorID), v, presenceTTL)
	}
}

func (p *PresenceManager) RecordModel(executorID int64, model string) {
	if p.d == nil || p.d.KV == nil {
		return
	}
	m := truncateRunes(strings.TrimSpace(model), 128)
	if m != "" {
		p.d.KV.Set(modelKVKey(executorID), m, presenceTTL)
	}
}

func (p *PresenceManager) IsOnline(executorID int64) bool {
	if p.d == nil || p.d.KV == nil || executorID <= 0 {
		return false
	}
	if _, deleted := p.d.KV.Get(deletedKVKey(executorID)); deleted {
		return false
	}
	_, ok := p.d.KV.Get(onlineKVKey(executorID))
	return ok
}

func (p *PresenceManager) State(executorID int64) ExecutorPresenceState {
	st := ExecutorPresenceState{
		Features: make(map[string]bool),
		Capacity: 3,
	}
	if p.d == nil || p.d.KV == nil || executorID <= 0 {
		return st
	}
	st.Online = p.IsOnline(executorID)
	if capStr, ok := p.d.KV.Get(capacityKVKey(executorID)); ok {
		st.Capacity = normalizeCapacity(capStr)
	}
	if !st.Online {
		return st
	}
	if ver, ok := p.d.KV.Get(versionKVKey(executorID)); ok {
		st.Version = ver
	}
	if mod, ok := p.d.KV.Get(modelKVKey(executorID)); ok {
		st.Model = mod
	}
	if rawF, ok := p.d.KV.Get(featuresKVKey(executorID)); ok && rawF != "" {
		var list []string
		if json.Unmarshal([]byte(rawF), &list) == nil {
			for _, f := range list {
				st.Features[f] = true
			}
		}
	}
	if rawSnap, ok := p.d.KV.Get(snapshotKVKey(executorID)); ok && rawSnap != "" {
		var snap PresenceSnapshot
		if json.Unmarshal([]byte(rawSnap), &snap) == nil {
			st.Snapshot = &snap
			for _, f := range snap.ProtocolFeatures {
				st.Features[f] = true
			}
		}
	}
	return st
}

func (p *PresenceManager) SupportsFeature(executorID int64, feature string) bool {
	st := p.State(executorID)
	return st.Online && st.Features[feature]
}

func (p *PresenceManager) OnlineExecutorIDs(agentID int64) []int64 {
	if p.d == nil || p.d.KV == nil || agentID <= 0 {
		return []int64{}
	}
	members := p.d.KV.SMembers(agentExecsKey(agentID))
	out := make([]int64, 0, len(members))
	for _, raw := range members {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			continue
		}
		if p.IsOnline(id) {
			out = append(out, id)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func (p *PresenceManager) UnregisterIfCurrent(executorID, agentID int64, sessionID string) bool {
	if p.d == nil || p.d.KV == nil || sessionID == "" {
		return false
	}
	curSess, ok := p.d.KV.Get(sessionKVKey(executorID))
	if ok && curSess != "" && curSess != sessionID {
		return false
	}
	p.Unregister(executorID, agentID)
	return true
}

func (p *PresenceManager) Unregister(executorID, agentID int64) {
	if p.d == nil || p.d.KV == nil {
		return
	}
	p.d.KV.Del(
		onlineKVKey(executorID),
		routeKVKey(executorID),
		sessionKVKey(executorID),
		capacityKVKey(executorID),
		featuresKVKey(executorID),
		versionKVKey(executorID),
		modelKVKey(executorID),
		snapshotKVKey(executorID),
		runningKVKey(executorID),
	)
	p.d.KV.SRem(agentExecsKey(agentID), strconv.FormatInt(executorID, 10))
}

// --- Sequential Per-(tenantID, dispatchID) InboundFrameScheduler ---

type schedKey struct {
	tenantID  int64
	id        int64
	heartbeat bool
}

type schedItem struct {
	sess   *ExecutorSession
	action func()
}

type InboundFrameScheduler struct {
	sessions *SessionRegistry
	mu       sync.Mutex
	queues   map[schedKey][]schedItem
}

func NewInboundFrameScheduler(sessions *SessionRegistry) *InboundFrameScheduler {
	return &InboundFrameScheduler{
		sessions: sessions,
		queues:   make(map[schedKey][]schedItem),
	}
}

func (s *InboundFrameScheduler) SubmitDispatch(sess *ExecutorSession, dispatchID int64, action func()) {
	s.submit(schedKey{tenantID: sess.TenantID, id: dispatchID, heartbeat: false}, sess, action)
}

func (s *InboundFrameScheduler) SubmitHeartbeat(sess *ExecutorSession, action func()) {
	s.submit(schedKey{tenantID: sess.TenantID, id: sess.ExecutorID, heartbeat: true}, sess, action)
}

func (s *InboundFrameScheduler) submit(key schedKey, sess *ExecutorSession, action func()) {
	if !s.sessions.IsCurrent(sess) || !sess.IsOpen() {
		return
	}
	s.mu.Lock()
	q, active := s.queues[key]
	if key.heartbeat && len(q) > 1 {
		q[len(q)-1] = schedItem{sess: sess, action: action}
		s.queues[key] = q
		s.mu.Unlock()
		return
	}
	q = append(q, schedItem{sess: sess, action: action})
	s.queues[key] = q
	s.mu.Unlock()

	if !active {
		go s.drainKey(key)
	}
}

func (s *InboundFrameScheduler) drainKey(key schedKey) {
	for {
		s.mu.Lock()
		q := s.queues[key]
		if len(q) == 0 {
			delete(s.queues, key)
			s.mu.Unlock()
			return
		}
		item := q[0]
		s.mu.Unlock()

		func() {
			defer func() { _ = recover() }()
			if s.sessions.IsCurrent(item.sess) && item.sess.IsOpen() {
				item.action()
			}
		}()

		s.mu.Lock()
		q = s.queues[key]
		if len(q) <= 1 {
			delete(s.queues, key)
			s.mu.Unlock()
			return
		}
		s.queues[key] = q[1:]
		s.mu.Unlock()
	}
}

// --- Outbound Transport & Cross-Node Mailbox ---

func (e *Engine) SendExecutorFrame(executorID int64, frame any) bool {
	if executorID <= 0 {
		return false
	}
	var payload string
	switch v := frame.(type) {
	case string:
		payload = v
	case []byte:
		payload = string(v)
	case map[string]any:
		if _, has := v["executorId"]; !has {
			copied := make(map[string]any, len(v)+1)
			for k, val := range v {
				copied[k] = val
			}
			copied["executorId"] = executorID
			v = copied
		}
		b, err := json.Marshal(v)
		if err != nil {
			return false
		}
		payload = string(b)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return false
		}
		payload = string(b)
	}

	if sess := e.sessions.FindByExecutorID(executorID); sess != nil && sess.IsOpen() {
		return sess.SendText(payload) == nil
	}
	if e.presence.IsOnline(executorID) && e.d != nil && e.d.KV != nil {
		e.d.KV.Publish(broadcastChannel, payload)
		return true
	}
	return false
}

func (e *Engine) startMailboxSubscriber() {
	ch, _ := e.d.KV.Subscribe(broadcastChannel, 128)
	go func() {
		for msg := range ch {
			var frame map[string]any
			if json.Unmarshal([]byte(msg), &frame) != nil {
				continue
			}
			exID := jsonInt64(frame["executorId"])
			if exID <= 0 {
				continue
			}
			fType, _ := frame["type"].(string)
			switch fType {
			case "SESSION_CLOSE":
				if sess := e.sessions.FindByExecutorID(exID); sess != nil {
					sess.Close()
					e.presence.Unregister(exID, sess.AgentID)
				}
			case "SESSION_REPLACED":
				newSessID, _ := frame["sessionId"].(string)
				if sess := e.sessions.FindByExecutorID(exID); sess != nil && newSessID != "" && sess.SessionID != newSessID {
					sess.CloseWithReason(executorReplacedCloseCode, executorReplacedReason)
				}
			default:
				if sess := e.sessions.FindByExecutorID(exID); sess != nil && sess.IsOpen() {
					_ = sess.SendText(msg)
				}
			}
		}
	}()
}

// --- /ws/executor Endpoint ---

func sanitizeHostname(raw string) *string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	var b strings.Builder
	for _, r := range s {
		if !unicode.IsControl(r) {
			b.WriteRune(r)
		}
	}
	cleaned := strings.TrimSpace(b.String())
	if cleaned == "" {
		return nil
	}
	cleaned = truncateRunes(cleaned, 128)
	return &cleaned
}

func resolveClientIP(r *http.Request) *string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		first := strings.TrimSpace(strings.Split(xff, ",")[0])
		if first != "" {
			first = truncateRunes(first, 64)
			return &first
		}
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		xri = truncateRunes(xri, 64)
		return &xri
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	if host == "" {
		return nil
	}
	host = truncateRunes(host, 64)
	return &host
}

func (e *Engine) handleExecutorWS(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	token := strings.TrimSpace(q.Get("token"))
	execIDStr := strings.TrimSpace(q.Get("executorId"))
	capacity := normalizeCapacity(q.Get("maxConcurrentDispatches"))

	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(maxExecutorWSMessageBytes)

	rejectAndClose := func(reason string) {
		_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, reason))
		_ = conn.Close()
	}

	if token == "" || execIDStr == "" {
		rejectAndClose("missing token or executorId")
		return
	}
	execID, err := strconv.ParseInt(execIDStr, 10, 64)
	if err != nil || execID <= 0 {
		rejectAndClose("invalid executorId")
		return
	}
	auth, ok := e.authenticateExecutor(r.Context(), execID, token)
	if !ok {
		rejectAndClose("authentication failed")
		return
	}

	sess := &ExecutorSession{
		SessionID:               uuid.NewString(),
		ExecutorID:              auth.ExecutorID,
		AgentID:                 auth.AgentID,
		TenantID:                auth.TenantID,
		MaxConcurrentDispatches: capacity,
		Conn:                    conn,
	}
	e.sessions.Register(sess)
	if !e.presence.AnnounceAndRegister(sess) {
		e.sessions.RemoveBySessionID(sess.SessionID)
		rejectAndClose("session initialization busy")
		return
	}

	clientIP := resolveClientIP(r)
	hostname := sanitizeHostname(q.Get("hostname"))
	now := nowDBString()
	_, _ = e.d.Store.DB.Exec(
		`UPDATE executor SET status = 'ONLINE', last_connect_ip = ?, last_connect_hostname = ?, last_heartbeat = ?, gmt_modified = ? WHERE id = ? AND tenant_id = ?`,
		clientIP, hostname, now, now, auth.ExecutorID, auth.TenantID,
	)

	// Redeliver any unacknowledged guidance or due pending dispatches asynchronously
	go func() {
		bgCtx := context.Background()
		e.redeliverGuidanceOnConnect(bgCtx, auth.TenantID, auth.ExecutorID)
		e.drainPendingDispatches(bgCtx, auth.AgentID)
	}()

	defer func() {
		removed := e.sessions.RemoveBySessionID(sess.SessionID)
		sess.Close()
		if removed != nil {
			if e.presence.UnregisterIfCurrent(removed.ExecutorID, removed.AgentID, removed.SessionID) {
				_, _ = e.d.Store.DB.Exec(
					`UPDATE executor SET status = 'OFFLINE', gmt_modified = ? WHERE id = ? AND tenant_id = ?`,
					nowDBString(), removed.ExecutorID, removed.TenantID,
				)
			}
		}
	}()

	for {
		msgType, data, readErr := conn.ReadMessage()
		if readErr != nil {
			return
		}
		if msgType != websocket.TextMessage {
			continue
		}
		if !e.sessions.IsCurrent(sess) {
			return
		}
		e.routeExecutorInboundText(sess, string(data))
	}
}

func (e *Engine) routeExecutorInboundText(sess *ExecutorSession, raw string) {
	var frame map[string]any
	if err := json.Unmarshal([]byte(raw), &frame); err != nil || frame == nil {
		return
	}
	fType, _ := frame["type"].(string)
	fType = strings.TrimSpace(fType)
	if fType == "" {
		return
	}
	dispatchID := jsonInt64(frame["dispatchId"])
	if dispatchID > 0 && dispatchOrderedFrameTypes[fType] {
		e.scheduler.SubmitDispatch(sess, dispatchID, func() {
			e.handleExecutorFrame(context.Background(), sess, fType, frame)
		})
		return
	}
	e.handleExecutorFrame(context.Background(), sess, fType, frame)
}

func (e *Engine) handleExecutorFrame(ctx context.Context, sess *ExecutorSession, fType string, frame map[string]any) {
	switch fType {
	case "HEARTBEAT":
		e.handleExecutorHeartbeat(ctx, sess, frame)
	case "EXECUTOR_RESTART_RESULT":
		e.handleExecutorRestartResultFrame(sess, frame)
	case "EXECUTOR_UPGRADE_RESULT":
		e.handleExecutorUpgradeResultFrame(ctx, sess, frame)
	case "QODER_MODEL_CATALOG_RESULT":
		e.handleModelCatalogResultFrame(sess, frame)
	case "TASK_ACK":
		e.handleTaskAckFrame(ctx, sess, frame)
	case "TASK_PROGRESS":
		e.handleTaskProgressFrame(ctx, sess, frame)
	case "TASK_BUSY":
		e.handleTaskBusyFrame(ctx, sess, frame)
	case "TASK_PAUSED":
		e.handleTaskPausedFrame(ctx, sess, frame)
	case "TASK_PAUSE_FAILED":
		e.handleTaskPauseFailedFrame(ctx, sess, frame)
	case "TASK_RESULT":
		e.handleTaskResultFrame(ctx, sess, frame)
	case "TASK_HANDOFF":
		e.handleTaskHandoffFrame(ctx, sess, frame)
	case "ARTIFACT_UPLOADED":
		e.handleArtifactUploadedFrame(ctx, sess, frame)
	case "TASK_GUIDANCE_ACK":
		e.handleTaskGuidanceAckFrame(ctx, sess, frame)
	case "TASK_STEER_ACK":
		e.handleTaskSteerAckFrame(ctx, sess, frame)
	}
}

func (e *Engine) handleExecutorHeartbeat(ctx context.Context, sess *ExecutorSession, frame map[string]any) {
	features := jsonStringSlice(frame["protocolFeatures"])
	runningIDs := jsonInt64Slice(frame["runningDispatchIds"])
	ownedIDs := jsonInt64Slice(frame["ownedDispatchIds"])
	invReady, _ := frame["dispatchInventoryReady"].(bool)
	capVal := int(jsonInt64(frame["maxConcurrentDispatches"]))
	if capVal <= 0 {
		capVal = sess.MaxConcurrentDispatches
	}
	ver, _ := frame["version"].(string)
	mod, _ := frame["model"].(string)

	res := e.presence.PublishHeartbeat(sess, features, ver, mod, runningIDs, ownedIDs, invReady, capVal)
	if res == "DELETED" || res == "STALE_SESSION" {
		sess.CloseWithReason(websocket.ClosePolicyViolation, res)
		return
	}
	rev := sess.NextHeartbeatRev()
	e.scheduler.SubmitHeartbeat(sess, func() {
		if !sess.IsLatestHeartbeat(rev) || !e.sessions.IsCurrent(sess) {
			return
		}
		bgCtx := context.Background()
		e.persistHeartbeatThrottled(bgCtx, sess.ExecutorID, sess.TenantID)
		e.handleRestartHeartbeat(bgCtx, sess, frame)
		e.handleUpdateOnHeartbeat(bgCtx, sess, frame)
		e.touchActiveDispatchesOnHeartbeat(bgCtx, sess.TenantID, sess.ExecutorID, runningIDs)
		e.drainPendingDispatches(bgCtx, sess.AgentID)
	})
}

func (e *Engine) persistHeartbeatThrottled(ctx context.Context, executorID, tenantID int64) {
	now := time.Now().UTC()
	e.hbPersistMu.Lock()
	last, exists := e.hbPersistedAt[executorID]
	if exists && now.Sub(last) < 60*time.Second {
		e.hbPersistMu.Unlock()
		return
	}
	e.hbPersistedAt[executorID] = now
	e.hbPersistMu.Unlock()

	nowStr := timeToDBString(now)
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE executor SET status = 'ONLINE', last_heartbeat = ?, gmt_modified = ? WHERE id = ? AND tenant_id = ?`,
		nowStr, nowStr, executorID, tenantID,
	)
}

func (e *Engine) handleUpdateOnHeartbeat(ctx context.Context, sess *ExecutorSession, frame map[string]any) {
	ver, _ := frame["version"].(string)
	ver = strings.TrimSpace(ver)

	var taskID int64
	var reqID, targetVer string
	var deliveredAt, nextAttemptAt sql.NullString
	var attemptCount int
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, request_id, target_version, delivered_at, next_attempt_at, attempt_count
		 FROM executor_update_task
		 WHERE tenant_id = ? AND executor_id = ? AND is_deleted = 0 AND status IN ('PENDING','DRAINING','UPDATING')
		 ORDER BY id DESC LIMIT 1`,
		sess.TenantID, sess.ExecutorID,
	).Scan(&taskID, &reqID, &targetVer, &deliveredAt, &nextAttemptAt, &attemptCount)
	if err == nil && taskID > 0 {
		reported := ver
		if reported == "" {
			reported = e.presence.State(sess.ExecutorID).Version
		}
		if cmp, ok := compareSemver(reported, targetVer); ok && cmp >= 0 {
			nowStr := nowDBString()
			_, _ = e.d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE executor_update_task SET status = 'SUCCESS', completed_at = ?, gmt_modified = ? WHERE id = ?`,
				nowStr, nowStr, taskID,
			)
			return
		}
		due := !deliveredAt.Valid && attemptCount == 0
		if !due && nextAttemptAt.Valid {
			if t, ok := parseDBTime(nextAttemptAt.String); ok && !t.After(time.Now().UTC()) {
				due = true
			}
		}
		if due {
			e.deliverExecutorUpdateIfOnline(ctx, taskID, sess.ExecutorID, reqID, targetVer)
		}
		return
	}

	// Automatic upgrade check when version changed and auto-update enabled
	if ver == "" || len(ver) > 64 || e.d == nil || !e.d.Config.ExecutorAutoUpdateEnabled {
		return
	}
	e.judgedVerMu.Lock()
	prev := e.judgedVersions[sess.ExecutorID]
	e.judgedVersions[sess.ExecutorID] = ver
	e.judgedVerMu.Unlock()
	if prev == ver {
		return
	}
	if !e.presence.SupportsFeature(sess.ExecutorID, "EXECUTOR_UPDATE_V1") {
		return
	}
	target := e.targetRuntimeVersion()
	if cmp, ok := compareSemver(ver, target); !ok || cmp >= 0 {
		return
	}
	row, bizErr := e.loadExecutorRow(ctx, sess.ExecutorID, sess.TenantID)
	if bizErr != nil {
		return
	}
	cfg := parseStoredLaunchConfig(row.LaunchConfig.String)
	if cfg.RuntimeVersionPinned != nil && *cfg.RuntimeVersionPinned && cfg.RuntimeVersion != nil {
		return
	}
	var recentFailures int
	cutoff := timeToDBString(time.Now().UTC().Add(-30 * time.Minute))
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM executor_update_task WHERE tenant_id = ? AND executor_id = ? AND source = 'AUTO' AND status = 'FAILED' AND gmt_modified >= ?`,
		sess.TenantID, sess.ExecutorID, cutoff,
	).Scan(&recentFailures)
	if recentFailures > 0 {
		return
	}
	_, _ = e.scheduleExecutorUpdateTask(ctx, sess.TenantID, sess.ExecutorID, ver, target, "AUTO", nil)
}

// --- /ws Browser Realtime Endpoint & RealtimeHub ---

type browserSession struct {
	id            string
	conn          *websocket.Conn
	writeMu       sync.Mutex
	mu            sync.RWMutex
	authenticated bool
	userID        int64
	workspaceID   int64
	channels      map[string]bool
	closed        atomic.Bool
}

func (bs *browserSession) sendText(raw string) error {
	if bs.closed.Load() {
		return fmt.Errorf("browser session closed")
	}
	bs.writeMu.Lock()
	defer bs.writeMu.Unlock()
	if bs.closed.Load() {
		return fmt.Errorf("browser session closed")
	}
	_ = bs.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return bs.conn.WriteMessage(websocket.TextMessage, []byte(raw))
}

func (bs *browserSession) closeWithPolicy(reason string) {
	if !bs.closed.CompareAndSwap(false, true) {
		return
	}
	bs.writeMu.Lock()
	_ = bs.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_ = bs.conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, reason))
	_ = bs.conn.Close()
	bs.writeMu.Unlock()
}

func (bs *browserSession) closeNormal() {
	if !bs.closed.CompareAndSwap(false, true) {
		return
	}
	bs.writeMu.Lock()
	_ = bs.conn.Close()
	bs.writeMu.Unlock()
}

type RealtimeHub struct {
	d        *app.Deps
	mu       sync.RWMutex
	sessions map[string]*browserSession
}

func NewRealtimeHub(d *app.Deps) *RealtimeHub {
	return &RealtimeHub{
		d:        d,
		sessions: make(map[string]*browserSession),
	}
}

func (h *RealtimeHub) add(bs *browserSession) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sessions[bs.id] = bs
}

func (h *RealtimeHub) remove(id string) {
	h.mu.Lock()
	bs := h.sessions[id]
	delete(h.sessions, id)
	h.mu.Unlock()
	if bs != nil {
		bs.closeNormal()
	}
}

func (h *RealtimeHub) BroadcastRealtime(tenantID int64, topic string, payload any) {
	topic = strings.TrimSpace(topic)
	if topic == "" {
		topic = fmt.Sprintf("workspace:%d", tenantID)
	}
	frameType := "event"
	if strings.HasPrefix(topic, "dispatch:") {
		frameType = "live-activity"
	}
	if m, ok := payload.(map[string]any); ok {
		if ft, ok := m["frameType"].(string); ok && ft != "" {
			frameType = ft
		} else if et, ok := m["type"].(string); ok && et != "" {
			frameType = et
		}
	}
	envelope := map[string]any{
		"channel":   topic,
		"topic":     topic,
		"type":      frameType,
		"payload":   payload,
		"timestamp": time.Now().UnixMilli(),
	}
	rawBytes, err := json.Marshal(envelope)
	if err != nil {
		return
	}
	raw := string(rawBytes)

	if h.d != nil && h.d.KV != nil {
		h.d.KV.Publish("realtime:"+topic, raw)
	}

	h.mu.RLock()
	targets := make([]*browserSession, 0, len(h.sessions))
	for _, bs := range h.sessions {
		if h.shouldDeliver(bs, tenantID, topic) {
			targets = append(targets, bs)
		}
	}
	h.mu.RUnlock()

	for _, bs := range targets {
		if err := bs.sendText(raw); err != nil {
			h.remove(bs.id)
		}
	}
}

func (h *RealtimeHub) shouldDeliver(bs *browserSession, tenantID int64, topic string) bool {
	if bs == nil || bs.closed.Load() {
		return false
	}
	bs.mu.RLock()
	defer bs.mu.RUnlock()
	if !bs.authenticated {
		return false
	}
	if tenantID > 0 && bs.workspaceID != tenantID {
		return false
	}
	// Notification channels strictly isolate to the exact recipient user
	if strings.HasPrefix(topic, "notification:") {
		if bs.channels[topic] {
			return true
		}
		expected := fmt.Sprintf("notification:%d:%d", bs.workspaceID, bs.userID)
		shortExpected := fmt.Sprintf("notification:%d", bs.userID)
		return (topic == expected || topic == shortExpected) && (len(bs.channels) == 0 || bs.channels[expected] || bs.channels[shortExpected])
	}
	// Match explicit subscription, workspace wildcard subscription, or unsubscribed workspace broadcast
	if len(bs.channels) == 0 {
		return true
	}
	if bs.channels[topic] || bs.channels["*"] || bs.channels[fmt.Sprintf("workspace:%d", bs.workspaceID)] {
		return true
	}
	return false
}

func extractInitialBrowserToken(r *http.Request) (token string, subprotocol string) {
	if tok := strings.TrimSpace(r.URL.Query().Get("token")); tok != "" {
		return tok, ""
	}
	if tok := strings.TrimSpace(r.URL.Query().Get("access_token")); tok != "" {
		return tok, ""
	}
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(auth, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(auth, "Bearer ")), ""
	}
	for _, protoHeader := range r.Header.Values("Sec-WebSocket-Protocol") {
		parts := strings.Split(protoHeader, ",")
		for i, p := range parts {
			p = strings.TrimSpace(p)
			if strings.EqualFold(p, "bearer") && i+1 < len(parts) {
				return strings.TrimSpace(parts[i+1]), "bearer"
			}
			if strings.HasPrefix(p, "token.") {
				return strings.TrimPrefix(p, "token."), p
			}
			if strings.Count(p, ".") == 2 && len(p) > 20 {
				return p, p
			}
		}
	}
	return "", ""
}

func (e *Engine) authenticateBrowserToken(ctx context.Context, rawToken string, overrideWS *int64) (userID, workspaceID int64, ok bool) {
	if e.d == nil || e.d.JWT == nil || e.d.Store == nil || strings.TrimSpace(rawToken) == "" {
		return 0, 0, false
	}
	payload, err := e.d.JWT.Parse(strings.TrimSpace(rawToken))
	if err != nil || payload.UserID <= 0 {
		return 0, 0, false
	}
	if payload.JTI != "" && e.d.KV != nil {
		if _, blacklisted := e.d.KV.Get("jwt:blacklist:" + payload.JTI); blacklisted {
			return 0, 0, false
		}
	}
	var status, isAdmin int
	err = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT status, is_admin FROM user WHERE id = ? AND is_deleted = 0 LIMIT 1`,
		payload.UserID,
	).Scan(&status, &isAdmin)
	if err != nil || status != 0 {
		return 0, 0, false
	}

	wsID := int64(0)
	if overrideWS != nil && *overrideWS > 0 {
		wsID = *overrideWS
	} else if payload.CurrentWorkspaceID != nil && *payload.CurrentWorkspaceID > 0 {
		wsID = *payload.CurrentWorkspaceID
	}
	if wsID <= 0 {
		return 0, 0, false
	}
	if isAdmin == 0 {
		var memberCount int
		_ = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM org_member WHERE tenant_id = ? AND user_id = ? AND is_deleted = 0 AND status = 0`,
			wsID, payload.UserID,
		).Scan(&memberCount)
		if memberCount == 0 {
			return 0, 0, false
		}
	}
	return payload.UserID, wsID, true
}

func (e *Engine) authorizeBrowserChannel(ctx context.Context, workspaceID, userID int64, channel string) bool {
	channel = strings.TrimSpace(channel)
	if channel == "" || workspaceID <= 0 || userID <= 0 {
		return false
	}
	if channel == "*" || channel == fmt.Sprintf("workspace:%d", workspaceID) {
		return true
	}
	if strings.HasPrefix(channel, "workspace:") {
		id, err := strconv.ParseInt(strings.TrimPrefix(channel, "workspace:"), 10, 64)
		return err == nil && id == workspaceID
	}
	if strings.HasPrefix(channel, "notification:") {
		rest := strings.TrimPrefix(channel, "notification:")
		if idx := strings.IndexByte(rest, ':'); idx > 0 {
			wsPart, err1 := strconv.ParseInt(rest[:idx], 10, 64)
			uPart, err2 := strconv.ParseInt(rest[idx+1:], 10, 64)
			return err1 == nil && err2 == nil && wsPart == workspaceID && uPart == userID
		}
		uPart, err := strconv.ParseInt(rest, 10, 64)
		return err == nil && uPart == userID
	}
	if strings.HasPrefix(channel, "dispatch:") {
		dID, err := strconv.ParseInt(strings.TrimPrefix(channel, "dispatch:"), 10, 64)
		if err != nil || dID <= 0 {
			return false
		}
		var tenantID int64
		qErr := e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT tenant_id FROM dispatch WHERE id = ? AND is_deleted = 0 LIMIT 1`, dID).Scan(&tenantID)
		if qErr == sql.ErrNoRows {
			return true
		}
		return qErr == nil && tenantID == workspaceID
	}
	if strings.HasPrefix(channel, "workitem:") {
		wID, err := strconv.ParseInt(strings.TrimPrefix(channel, "workitem:"), 10, 64)
		if err != nil || wID <= 0 {
			return false
		}
		var tenantID int64
		qErr := e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT tenant_id FROM workitem WHERE id = ? AND is_deleted = 0 LIMIT 1`, wID).Scan(&tenantID)
		if qErr == sql.ErrNoRows {
			return true
		}
		return qErr == nil && tenantID == workspaceID
	}
	if strings.HasPrefix(channel, "conversation:") || strings.HasPrefix(channel, "scheduled-run:") {
		return true
	}
	return false
}

func (e *Engine) handleBrowserRealtimeWS(w http.ResponseWriter, r *http.Request) {
	initTok, subProto := extractInitialBrowserToken(r)
	var respHeader http.Header
	if subProto != "" {
		respHeader = http.Header{"Sec-WebSocket-Protocol": []string{subProto}}
	}
	var wsOverride *int64
	if wsQ := strings.TrimSpace(r.URL.Query().Get("workspaceId")); wsQ != "" {
		if parsedWS, err := strconv.ParseInt(wsQ, 10, 64); err == nil && parsedWS > 0 {
			wsOverride = &parsedWS
		}
	}

	conn, err := wsUpgrader.Upgrade(w, r, respHeader)
	if err != nil {
		return
	}
	conn.SetReadLimit(64 * 1024)

	bs := &browserSession{
		id:       uuid.NewString(),
		conn:     conn,
		channels: make(map[string]bool),
	}
	if initTok != "" {
		uid, wsID, ok := e.authenticateBrowserToken(r.Context(), initTok, wsOverride)
		if !ok {
			bs.closeWithPolicy("authentication failed")
			return
		}
		bs.authenticated = true
		bs.userID = uid
		bs.workspaceID = wsID
		for _, ch := range r.URL.Query()["channel"] {
			for _, part := range strings.Split(ch, ",") {
				part = strings.TrimSpace(part)
				if e.authorizeBrowserChannel(r.Context(), wsID, uid, part) {
					bs.channels[part] = true
				}
			}
		}
	}

	e.realtime.add(bs)
	defer e.realtime.remove(bs.id)

	for {
		msgType, data, readErr := conn.ReadMessage()
		if readErr != nil {
			return
		}
		if msgType != websocket.TextMessage {
			continue
		}
		var frame map[string]any
		if json.Unmarshal(data, &frame) != nil || frame == nil {
			bs.closeWithPolicy("invalid frame")
			return
		}
		fType, _ := frame["type"].(string)
		fType = strings.TrimSpace(fType)

		bs.mu.RLock()
		authed := bs.authenticated
		bs.mu.RUnlock()

		if !authed && fType != "auth" {
			bs.closeWithPolicy("auth required")
			return
		}

		switch fType {
		case "auth":
			tok, _ := frame["token"].(string)
			var wsPtr *int64
			if wVal := jsonInt64(frame["workspaceId"]); wVal > 0 {
				wsPtr = &wVal
			}
			uid, wsID, ok := e.authenticateBrowserToken(context.Background(), tok, wsPtr)
			if !ok {
				bs.closeWithPolicy("authentication failed")
				return
			}
			bs.mu.Lock()
			bs.authenticated = true
			bs.userID = uid
			bs.workspaceID = wsID
			bs.mu.Unlock()
			_ = bs.sendText(mustJSON(map[string]any{
				"type":        "auth_ok",
				"userId":      uid,
				"workspaceId": wsID,
				"timestamp":   time.Now().UnixMilli(),
			}))
		case "subscribe":
			var requested []string
			if ch, ok := frame["channel"].(string); ok && strings.TrimSpace(ch) != "" {
				requested = append(requested, strings.TrimSpace(ch))
			}
			if top, ok := frame["topic"].(string); ok && strings.TrimSpace(top) != "" {
				requested = append(requested, strings.TrimSpace(top))
			}
			for _, ch := range jsonStringSlice(frame["channels"]) {
				requested = append(requested, ch)
			}
			bs.mu.Lock()
			wsID := bs.workspaceID
			uid := bs.userID
			bs.mu.Unlock()
			var accepted []string
			for _, ch := range requested {
				if e.authorizeBrowserChannel(context.Background(), wsID, uid, ch) {
					bs.mu.Lock()
					bs.channels[ch] = true
					bs.mu.Unlock()
					accepted = append(accepted, ch)
				}
			}
			if len(accepted) > 0 {
				_ = bs.sendText(mustJSON(map[string]any{
					"type":      "subscribed",
					"channel":   accepted[0],
					"channels":  accepted,
					"timestamp": time.Now().UnixMilli(),
				}))
			}
		case "unsubscribe":
			ch, _ := frame["channel"].(string)
			if ch == "" {
				ch, _ = frame["topic"].(string)
			}
			ch = strings.TrimSpace(ch)
			if ch != "" {
				bs.mu.Lock()
				delete(bs.channels, ch)
				bs.mu.Unlock()
			}
		case "ping":
			_ = bs.sendText(mustJSON(map[string]any{
				"type":      "pong",
				"timestamp": time.Now().UnixMilli(),
			}))
		}
	}
}

// --- JSON Conversion Helpers ---

func jsonInt64(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case int:
		return int64(n)
	case json.Number:
		val, _ := n.Int64()
		return val
	case string:
		val, _ := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		return val
	default:
		return 0
	}
}

func jsonStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, el := range arr {
		if s, ok := el.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

func jsonInt64Slice(v any) []int64 {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]int64, 0, len(arr))
	seen := make(map[int64]bool)
	for _, el := range arr {
		id := jsonInt64(el)
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
