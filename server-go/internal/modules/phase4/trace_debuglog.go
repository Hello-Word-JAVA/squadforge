package phase4

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/storage"
)

var (
	sha256HexRe = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
)

// --- Route Registration (8 RuntimeTrace + 2 DebugLog = 10 routes) ---

func (e *Engine) registerTraceAndDebugLogRoutes(reg *registry.Registry) {
	// RuntimeTraceController (8)
	route(reg, "dispatch.RuntimeTraceController.get:GET:/api/dispatches/{id}/runtime-trace", http.MethodGet, "/api/dispatches/{id}/runtime-trace", e.handleRuntimeTraceGet)
	route(reg, "dispatch.RuntimeTraceController.eventWindow:GET:/api/dispatches/{id}/runtime-trace/events/window", http.MethodGet, "/api/dispatches/{id}/runtime-trace/events/window", e.handleRuntimeTraceEventWindow)
	route(reg, "dispatch.RuntimeTraceController.events:GET:/api/dispatches/{id}/runtime-trace/events", http.MethodGet, "/api/dispatches/{id}/runtime-trace/events", e.handleRuntimeTraceEvents)
	route(reg, "dispatch.RuntimeTraceController.activities:GET:/api/dispatches/{id}/runtime-trace/activities", http.MethodGet, "/api/dispatches/{id}/runtime-trace/activities", e.handleRuntimeTraceActivities)
	route(reg, "dispatch.RuntimeTraceController.getTurn:GET:/api/dispatches/{id}/runtime-trace/turns/{traceId}", http.MethodGet, "/api/dispatches/{id}/runtime-trace/turns/{traceId}", e.handleRuntimeTraceGetTurn)
	route(reg, "dispatch.RuntimeTraceController.getObservation:GET:/api/dispatches/{id}/runtime-trace/observations/{observationId}", http.MethodGet, "/api/dispatches/{id}/runtime-trace/observations/{observationId}", e.handleRuntimeTraceGetObservation)
	route(reg, "dispatch.RuntimeTraceController.getContext:GET:/api/dispatches/{id}/runtime-trace/context", http.MethodGet, "/api/dispatches/{id}/runtime-trace/context", e.handleRuntimeTraceGetContext)
	route(reg, "dispatch.RuntimeTraceController.getLiveActivity:GET:/api/dispatches/{id}/live-activity", http.MethodGet, "/api/dispatches/{id}/live-activity", e.handleDispatchLiveActivity)

	// DebugLogController & DebugLogUploadController (2)
	route(reg, "debuglog.DebugLogController.list:GET:/api/debug-logs", http.MethodGet, "/api/debug-logs", e.handleDebugLogList)
	route(reg, "debuglog.DebugLogUploadController.requestUpload:POST:/api/daemon/dispatches/{dispatchId}/debug-log-upload", http.MethodPost, "/api/daemon/dispatches/{dispatchId}/debug-log-upload", e.handleDaemonDebugLogUpload)
}

// --- Runtime Events Persistence & Live Activity Projection ---

type runtimeEventRow struct {
	ID         int64
	TenantID   int64
	WorkitemID int64
	DispatchID int64
	AgentID    int64
	EventID    sql.NullString
	Seq        sql.NullInt64
	EventType  string
	StepID     sql.NullInt64
	StepKey    sql.NullString
	StepOrder  sql.NullInt64
	StepName   sql.NullString
	Message    sql.NullString
	Error      sql.NullString
	DetailJSON sql.NullString
	EventTime  sql.NullString
	GmtCreate  sql.NullString
}

var runtimeEventPrefixes = []string{
	"step.", "workflow.", "agent.", "package.", "workspace.", "bootstrap.",
	"repo.", "artifact.", "upload.", "dispatch.", "runtime.", "session.",
	"turn.", "llm.", "mcp.", "cli.", "bash.", "skill.", "plugin.",
	"subagent.", "task.", "sdlc.", "handoff.",
}

func isPersistableRuntimeEventType(et string) bool {
	et = strings.TrimSpace(et)
	if et == "" {
		return false
	}
	if et == "context.compact_started" || et == "context.compact_completed" || et == "completion_requested" || et == "operation.timing" {
		return true
	}
	for _, pref := range runtimeEventPrefixes {
		if strings.HasPrefix(et, pref) {
			return true
		}
	}
	return false
}

func extractRuntimeEventDetail(frame map[string]any) map[string]any {
	if frame == nil {
		return nil
	}
	if re, ok := frame["runtimeEvent"].(map[string]any); ok && re != nil {
		cp := make(map[string]any, len(re))
		for k, v := range re {
			cp[k] = v
		}
		return cp
	}
	if det, ok := frame["detail"].(map[string]any); ok && det != nil {
		cp := make(map[string]any, len(det))
		for k, v := range det {
			cp[k] = v
		}
		return cp
	}
	cp := make(map[string]any, len(frame))
	for k, v := range frame {
		cp[k] = v
	}
	if logRaw, ok := frame["log"].(string); ok && strings.HasPrefix(strings.TrimSpace(logRaw), "{") {
		var parsed map[string]any
		if json.Unmarshal([]byte(logRaw), &parsed) == nil {
			for k, v := range parsed {
				cp[k] = v
			}
		}
	}
	return cp
}

func firstNonBlankStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func firstInt64Ptr(m map[string]any, keys ...string) *int64 {
	for _, k := range keys {
		if v := jsonInt64(m[k]); v != 0 {
			val := v
			return &val
		}
	}
	return nil
}

func (e *Engine) recordRuntimeEventFromFrame(ctx context.Context, d *dispatchRow, frame map[string]any) {
	detail := extractRuntimeEventDetail(frame)
	if detail == nil {
		return
	}
	eventType := firstNonBlankStr(detail, "eventType", "event", "resultSummary")
	if !isPersistableRuntimeEventType(eventType) {
		t2 := firstNonBlankStr(detail, "type")
		if isPersistableRuntimeEventType(t2) {
			eventType = t2
		} else {
			n2 := firstNonBlankStr(detail, "name")
			if isPersistableRuntimeEventType(n2) {
				eventType = n2
			}
		}
	}
	if !isPersistableRuntimeEventType(eventType) {
		return
	}

	var eventIDPtr *string
	if rawEID := firstNonBlankStr(detail, "eventId"); rawEID != "" {
		if d.ExecutorID.Valid {
			sum := sha256.Sum256([]byte(rawEID))
			scoped := fmt.Sprintf("runtime:%d:%s", d.ExecutorID.Int64, hex.EncodeToString(sum[:]))
			eventIDPtr = &scoped
		} else {
			eventIDPtr = &rawEID
		}
	}

	seqPtr := firstInt64Ptr(detail, "seq")
	stepIDPtr := firstInt64Ptr(detail, "stepId")
	stepOrderPtr := firstInt64Ptr(detail, "stepOrder", "order")
	var stepKeyPtr, stepNamePtr, msgPtr, errPtr *string
	if sk := firstNonBlankStr(detail, "stepKey", "stepCode", "code", "step"); sk != "" {
		sk = truncateRunes(sk, 128)
		stepKeyPtr = &sk
	}
	if sn := firstNonBlankStr(detail, "stepName", "name", "title"); sn != "" {
		sn = truncateRunes(sn, 128)
		stepNamePtr = &sn
	}
	if msg := firstNonBlankStr(detail, "message", "summary", "text", "resultSummary", "log"); msg != "" {
		msg = truncateRunes(msg, 1024)
		msgPtr = &msg
	}
	if er := firstNonBlankStr(detail, "error", "errorMessage"); er != "" {
		er = truncateRunes(er, 1024)
		errPtr = &er
	}

	now := nowDBString()
	evtTime := now
	if rawT := firstNonBlankStr(detail, "eventTime"); rawT != "" {
		if parsedT, ok := parseDBTime(rawT); ok {
			evtTime = timeToDBString(parsedT)
		}
	}

	detailJSON := mustJSON(detail)
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO dispatch_runtime_event (
			tenant_id, workitem_id, dispatch_id, agent_id, event_id, seq, event_type,
			step_id, step_key, step_order, step_name, message, error, detail_json, event_time, gmt_create
		 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.TenantID, d.WorkitemID, d.ID, d.AgentID, eventIDPtr, seqPtr, eventType,
		stepIDPtr, stepKeyPtr, stepOrderPtr, stepNamePtr, msgPtr, errPtr, detailJSON, evtTime, now,
	)
	if err != nil {
		return
	}
	insertedID, _ := res.LastInsertId()

	evRow := &runtimeEventRow{
		ID:         insertedID,
		TenantID:   d.TenantID,
		WorkitemID: d.WorkitemID,
		DispatchID: d.ID,
		AgentID:    d.AgentID,
		EventType:  eventType,
		DetailJSON: sql.NullString{String: detailJSON, Valid: true},
		EventTime:  sql.NullString{String: evtTime, Valid: true},
		GmtCreate:  sql.NullString{String: now, Valid: true},
	}
	if eventIDPtr != nil {
		evRow.EventID = sql.NullString{String: *eventIDPtr, Valid: true}
	}
	if stepIDPtr != nil {
		evRow.StepID = sql.NullInt64{Int64: *stepIDPtr, Valid: true}
	}
	if stepKeyPtr != nil {
		evRow.StepKey = sql.NullString{String: *stepKeyPtr, Valid: true}
	}
	if stepNamePtr != nil {
		evRow.StepName = sql.NullString{String: *stepNamePtr, Valid: true}
	}
	if msgPtr != nil {
		evRow.Message = sql.NullString{String: *msgPtr, Valid: true}
	}
	if errPtr != nil {
		evRow.Error = sql.NullString{String: *errPtr, Valid: true}
	}

	if action := projectLiveActivityAction(d, evRow); action != nil && e.realtime != nil {
		e.realtime.BroadcastRealtime(d.TenantID, fmt.Sprintf("dispatch:%d", d.ID), map[string]any{
			"frameType":       "live-activity",
			"dispatchId":      d.ID,
			"agentId":         d.AgentID,
			"workitemId":      d.WorkitemID,
			"sourceType":      d.SourceType,
			"lastSeq":         insertedID,
			"reportLatencyMs": 0,
			"action":          action,
		})
	}
}

// --- Live Activity DTO & Projection ---

type LiveActivityActionVO struct {
	EventID       *string `json:"eventId"`
	Seq           int64   `json:"seq"`
	EventTime     *string `json:"eventTime"`
	EventType     string  `json:"eventType"`
	ActionType    string  `json:"actionType"`
	Summary       string  `json:"summary"`
	SummaryOrigin *string `json:"summaryOrigin,omitempty"`
	SummaryTarget *string `json:"summaryTarget,omitempty"`
	Status        string  `json:"status"`
	StepID        *int64  `json:"stepId"`
	StepKey       *string `json:"stepKey"`
	StepName      *string `json:"stepName"`
	AgentID       int64   `json:"agentId"`
	DispatchID    int64   `json:"dispatchId"`
	Attempt       int     `json:"attempt"`
}

type DispatchLiveActivityVO struct {
	SchemaVersion   string                 `json:"schemaVersion"`
	DispatchID      int64                  `json:"dispatchId"`
	AgentID         int64                  `json:"agentId"`
	WorkitemID      int64                  `json:"workitemId"`
	SourceType      string                 `json:"sourceType"`
	Attempt         int                    `json:"attempt"`
	DispatchStatus  string                 `json:"dispatchStatus"`
	RuntimeState    *string                `json:"runtimeState"`
	Changed         bool                   `json:"changed"`
	LastSeq         int64                  `json:"lastSeq"`
	LastUpdatedAt   *string                `json:"lastUpdatedAt"`
	CurrentAction   *LiveActivityActionVO  `json:"currentAction"`
	Actions         []LiveActivityActionVO `json:"actions"`
	TotalActions    int                    `json:"totalActions"`
	Truncated       bool                   `json:"truncated"`
	AwaitingRuntime bool                   `json:"awaitingRuntime"`
}

var liveAllowedPrefixes = []string{
	"package.", "bootstrap.", "workspace.", "repo.",
	"step.", "sdlc.", "dispatch.", "artifact.", "upload.",
	"agent.", "bash.", "cli.", "mcp.", "skill.", "plugin.",
	"session.", "turn.", "task.", "subagent.", "handoff.",
}

func classifyLiveActionType(eventType string, detail map[string]any) string {
	low := strings.ToLower(strings.TrimSpace(eventType))
	if low == "" || low == "agent.message" || strings.HasPrefix(low, "llm.") || strings.HasPrefix(low, "guidance.") || strings.HasPrefix(low, "comment.") {
		return ""
	}
	for _, sub := range []string{"thinking", "reasoning", "chain_of_thought", "chainofthought"} {
		if strings.Contains(low, sub) {
			return ""
		}
	}
	allowed := low == "completion_requested"
	if !allowed {
		for _, p := range liveAllowedPrefixes {
			if strings.HasPrefix(low, p) {
				allowed = true
				break
			}
		}
	}
	if !allowed {
		return ""
	}
	switch {
	case strings.HasPrefix(low, "package.") || strings.HasPrefix(low, "bootstrap.") || strings.HasPrefix(low, "workspace."):
		return "CONTEXT_PREPARE"
	case strings.HasPrefix(low, "repo."):
		return "REPO_PREPARE"
	case strings.HasPrefix(low, "step.") || strings.HasPrefix(low, "sdlc.") || low == "completion_requested":
		return "SDLC_STEP"
	case strings.HasPrefix(low, "dispatch."):
		return "DISPATCH"
	case strings.HasPrefix(low, "handoff."):
		return "HANDOFF"
	case strings.HasPrefix(low, "artifact.") || strings.HasPrefix(low, "upload."):
		return "ARTIFACT"
	case strings.HasPrefix(low, "bash.") || strings.HasPrefix(low, "cli."):
		return "COMMAND"
	case low == "skill.loaded":
		return "SKILL_LOAD"
	case low == "plugin.loaded":
		return "PLUGIN_LOAD"
	case low == "mcp.loaded":
		return "MCP_LOAD"
	case strings.HasPrefix(low, "mcp."):
		return "MCP_CALL"
	case strings.HasPrefix(low, "skill.") || strings.HasPrefix(low, "plugin."):
		return "SKILL"
	case strings.HasPrefix(low, "session."):
		return "SESSION"
	case strings.HasPrefix(low, "turn."):
		return "MODEL_TURN"
	case strings.HasPrefix(low, "task.") || strings.HasPrefix(low, "subagent."):
		return "SUBAGENT"
	case strings.HasPrefix(low, "agent.tool_use") || strings.HasPrefix(low, "agent.tool_result"):
		tool := strings.ToLower(firstNonBlankStr(detail, "tool"))
		switch tool {
		case "read", "grep", "glob", "ls", "search", "webfetch", "websearch", "view":
			return "SEARCH_READ"
		case "edit", "write", "multiedit", "notebookedit", "apply_patch", "create_file":
			return "FILE_EDIT"
		case "bash", "shell", "run", "execute", "runcommand":
			return "COMMAND"
		default:
			if strings.HasPrefix(tool, "mcp__") || strings.HasPrefix(tool, "mcp.") {
				return "MCP_CALL"
			}
			return "TOOL"
		}
	default:
		return "AGENT"
	}
}

func classifyLiveActionStatus(eventType string, detail map[string]any, errText string) string {
	if strings.TrimSpace(errText) != "" {
		return "FAILED"
	}
	low := strings.ToLower(strings.TrimSpace(eventType))
	if st := strings.ToLower(firstNonBlankStr(detail, "status")); st != "" {
		switch st {
		case "failed", "error", "failure", "timeout":
			return "FAILED"
		case "cancelled", "canceled", "aborted":
			return "CANCELLED"
		case "paused", "pausing", "interrupted":
			return "PAUSED"
		}
	}
	switch {
	case strings.HasSuffix(low, ".failed") || strings.HasSuffix(low, ".error") || strings.HasSuffix(low, ".timeout"):
		return "FAILED"
	case strings.HasSuffix(low, ".cancelled") || strings.HasSuffix(low, ".canceled"):
		return "CANCELLED"
	case low == "session.interrupted" || strings.HasSuffix(low, ".paused") || strings.HasSuffix(low, ".pausing"):
		return "PAUSED"
	case low == "session.resumed" || strings.HasSuffix(low, ".resumed") || strings.HasSuffix(low, ".resume"):
		return "RESUMED"
	case strings.HasSuffix(low, ".started") || strings.HasSuffix(low, ".call") || strings.HasSuffix(low, ".tool_use") ||
		strings.HasSuffix(low, ".invoked") || strings.HasSuffix(low, ".received") || strings.HasSuffix(low, ".progress") ||
		strings.HasSuffix(low, ".gate_started") || strings.HasSuffix(low, ".requested"):
		return "RUNNING"
	case strings.HasSuffix(low, ".completed") || strings.HasSuffix(low, ".result") || strings.HasSuffix(low, ".tool_result") ||
		strings.HasSuffix(low, ".applied") || strings.HasSuffix(low, ".finished") || strings.HasSuffix(low, ".uploaded") ||
		strings.HasSuffix(low, ".gate_finished") || strings.HasSuffix(low, ".loaded") || low == "completion_requested":
		return "COMPLETED"
	default:
		return "INFO"
	}
}

func projectLiveActivityAction(d *dispatchRow, ev *runtimeEventRow) *LiveActivityActionVO {
	var detail map[string]any
	if ev.DetailJSON.Valid && ev.DetailJSON.String != "" {
		_ = json.Unmarshal([]byte(ev.DetailJSON.String), &detail)
	}
	if detail == nil {
		detail = make(map[string]any)
	}
	actType := classifyLiveActionType(ev.EventType, detail)
	if actType == "" {
		return nil
	}
	summary := firstNonBlankStr(detail, "message", "summary", "text", "resultSummary", "inputSummary", "outputSummary", "reason")
	if summary == "" && ev.Message.Valid {
		summary = strings.TrimSpace(ev.Message.String)
	}
	if ev.Error.Valid && strings.TrimSpace(ev.Error.String) != "" {
		if summary == "" {
			summary = strings.TrimSpace(ev.Error.String)
		} else {
			summary = summary + " · " + strings.TrimSpace(ev.Error.String)
		}
	}
	var originPtr, targetPtr *string
	if summary == "" {
		orig := "SYSTEM_FALLBACK"
		originPtr = &orig
		if tgt := firstNonBlankStr(detail, "tool", "name", "stepName"); tgt != "" {
			t := truncateRunes(tgt, 48)
			targetPtr = &t
			summary = actType + " · " + t
		} else {
			summary = actType
		}
	} else {
		summary = truncateRunes(summary, 240)
	}

	evtTime := nullTimeISO(ev.EventTime)
	if evtTime == nil {
		evtTime = nullTimeISO(ev.GmtCreate)
	}

	return &LiveActivityActionVO{
		EventID:       nullStringPtr(ev.EventID),
		Seq:           ev.ID,
		EventTime:     evtTime,
		EventType:     ev.EventType,
		ActionType:    actType,
		Summary:       summary,
		SummaryOrigin: originPtr,
		SummaryTarget: targetPtr,
		Status:        classifyLiveActionStatus(ev.EventType, detail, ev.Error.String),
		StepID:        nullInt64Ptr(ev.StepID),
		StepKey:       nullStringPtr(ev.StepKey),
		StepName:      nullStringPtr(ev.StepName),
		AgentID:       d.AgentID,
		DispatchID:    d.ID,
		Attempt:       d.Attempt,
	}
}

func (e *Engine) queryRuntimeEvents(ctx context.Context, tenantID, dispatchID int64, afterID, beforeID *int64, limit int) ([]*runtimeEventRow, error) {
	q := `SELECT id, tenant_id, workitem_id, dispatch_id, agent_id, event_id, seq, event_type,
	             step_id, step_key, step_order, step_name, message, error, detail_json, event_time, gmt_create
	      FROM dispatch_runtime_event WHERE tenant_id = ? AND dispatch_id = ?`
	args := []any{tenantID, dispatchID}
	if afterID != nil {
		q += ` AND id > ?`
		args = append(args, *afterID)
	}
	if beforeID != nil {
		q += ` AND id < ?`
		args = append(args, *beforeID)
	}
	if limit > 0 {
		q += fmt.Sprintf(` ORDER BY id DESC LIMIT %d`, limit)
	} else {
		q += ` ORDER BY id ASC`
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*runtimeEventRow
	for rows.Next() {
		var r runtimeEventRow
		if rows.Scan(
			&r.ID, &r.TenantID, &r.WorkitemID, &r.DispatchID, &r.AgentID, &r.EventID, &r.Seq, &r.EventType,
			&r.StepID, &r.StepKey, &r.StepOrder, &r.StepName, &r.Message, &r.Error, &r.DetailJSON, &r.EventTime, &r.GmtCreate,
		) == nil {
			out = append(out, &r)
		}
	}
	return out, nil
}

func (e *Engine) handleDispatchLiveActivity(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看调度运行轨迹")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	dispatchID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	d, err := e.loadDispatchByID(r.Context(), dispatchID)
	if err != nil || d == nil || d.TenantID != tenantID {
		result.WriteError(w, r, result.FromErrorDef(result.ErrDispatchNotFound, http.StatusOK))
		return
	}
	afterSeq := httpx.QueryInt64Ptr(r, "afterSeq")
	limit := httpx.QueryInt(r, "limit", 50)
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}

	events, err := e.queryRuntimeEvents(r.Context(), tenantID, dispatchID, afterSeq, nil, 0)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	lastSeq := int64(0)
	if afterSeq != nil {
		lastSeq = *afterSeq
	}
	for _, ev := range events {
		if ev.ID > lastSeq {
			lastSeq = ev.ID
		}
	}

	var rtState *string
	if isPauseableDispatchStatus(d.Status) {
		stVal := "UNKNOWN"
		if d.ExecutorID.Valid {
			pres := e.presence.State(d.ExecutorID.Int64)
			if pres.Snapshot != nil {
				for _, rid := range pres.Snapshot.RunningDispatchIDs {
					if rid == d.ID {
						stVal = "RUNNING"
						break
					}
				}
			}
		}
		rtState = &stVal
	}

	vo := DispatchLiveActivityVO{
		SchemaVersion:  "1",
		DispatchID:     d.ID,
		AgentID:        d.AgentID,
		WorkitemID:     d.WorkitemID,
		SourceType:     d.SourceType,
		Attempt:        d.Attempt,
		DispatchStatus: d.Status,
		RuntimeState:   rtState,
		Changed:        true,
		LastSeq:        lastSeq,
		Actions:        make([]LiveActivityActionVO, 0),
	}
	if afterSeq != nil && lastSeq <= *afterSeq {
		vo.Changed = false
		result.WriteOK(w, vo)
		return
	}

	var displayable []LiveActivityActionVO
	for _, ev := range events {
		if act := projectLiveActivityAction(d, ev); act != nil {
			displayable = append(displayable, *act)
		}
	}
	vo.TotalActions = len(displayable)
	vo.AwaitingRuntime = afterSeq == nil && len(displayable) == 0

	from := 0
	if len(displayable) > limit {
		from = len(displayable) - limit
		vo.Truncated = true
	}
	windowed := make([]LiveActivityActionVO, 0, len(displayable)-from)
	for i := len(displayable) - 1; i >= from; i-- {
		windowed = append(windowed, displayable[i])
	}
	vo.Actions = windowed
	if len(displayable) > 0 {
		vo.LastUpdatedAt = displayable[len(displayable)-1].EventTime
		for i := len(displayable) - 1; i >= 0; i-- {
			if displayable[i].Status == "RUNNING" {
				cur := displayable[i]
				vo.CurrentAction = &cur
				break
			}
		}
	}
	result.WriteOK(w, vo)
}

// --- RuntimeTraceController (7 trace routes) ---

func (e *Engine) buildRuntimeTraceFromDB(ctx context.Context, tenantID, dispatchID int64, afterSeq *int64) (map[string]any, *result.BizError) {
	d, err := e.loadDispatchByID(ctx, dispatchID)
	if err != nil || d == nil || d.TenantID != tenantID {
		return nil, result.FromErrorDef(result.ErrDispatchNotFound, http.StatusOK)
	}
	rows, err := e.queryRuntimeEvents(ctx, tenantID, dispatchID, nil, nil, 0)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	lastSeq := int64(0)
	for _, r := range rows {
		if r.ID > lastSeq {
			lastSeq = r.ID
		}
	}
	emptyUsage := func() map[string]any {
		return map[string]any{
			"available":        false,
			"inputTokens":      int64(0),
			"outputTokens":     int64(0),
			"reasoningTokens":  int64(0),
			"cacheReadTokens":  int64(0),
			"cacheWriteTokens": int64(0),
			"totalTokens":      int64(0),
		}
	}
	if afterSeq != nil && lastSeq <= *afterSeq {
		return map[string]any{
			"dispatchId": dispatchID,
			"changed":    false,
			"lastSeq":    lastSeq,
			"tokenUsage": emptyUsage(),
			"events":     []any{},
			"sessions":   []any{},
		}, nil
	}

	eventsOut := make([]map[string]any, 0, len(rows))
	var runtimeID, provider *string
	sessionOrder := make([]string, 0)
	sessionsByID := make(map[string]map[string]any)
	turnsByKey := make(map[string]map[string]any)

	for _, r := range rows {
		detail := make(map[string]any)
		if r.DetailJSON.Valid && r.DetailJSON.String != "" {
			_ = json.Unmarshal([]byte(r.DetailJSON.String), &detail)
		}
		evtTime := nullTimeISO(r.EventTime)
		eventsOut = append(eventsOut, map[string]any{
			"eventId":   nullStringPtr(r.EventID),
			"seq":       r.ID,
			"eventType": r.EventType,
			"eventTime": evtTime,
			"detail":    detail,
		})
		if runtimeID == nil {
			if rt := firstNonBlankStr(detail, "runtimeId"); rt != "" {
				runtimeID = &rt
			}
		}
		if provider == nil {
			if pv := firstNonBlankStr(detail, "provider"); pv != "" {
				provider = &pv
			}
		}
		sessID := firstNonBlankStr(detail, "sessionId")
		if sessID == "" {
			continue
		}
		sessObj, exists := sessionsByID[sessID]
		if !exists {
			sessObj = map[string]any{
				"sessionId":  sessID,
				"status":     "RUNNING",
				"startedAt":  evtTime,
				"tokenUsage": emptyUsage(),
				"eventIds":   []string{},
				"boundaries": []any{},
				"turns":      []any{},
			}
			sessionsByID[sessID] = sessObj
			sessionOrder = append(sessionOrder, sessID)
		}
		if r.EventID.Valid {
			sessObj["eventIds"] = append(sessObj["eventIds"].([]string), r.EventID.String)
		}
		switch r.EventType {
		case "session.completed":
			sessObj["status"] = "COMPLETED"
			sessObj["endedAt"] = evtTime
		case "session.failed":
			sessObj["status"] = "FAILED"
			sessObj["endedAt"] = evtTime
		case "session.interrupted":
			sessObj["status"] = "INTERRUPTED"
			sessObj["endedAt"] = evtTime
		}

		turnID := firstNonBlankStr(detail, "turnId")
		if turnID == "" {
			continue
		}
		tKey := sessID + "::" + turnID
		turnObj, tExists := turnsByKey[tKey]
		if !tExists {
			turnObj = map[string]any{
				"turnId":       turnID,
				"status":       "RUNNING",
				"startedAt":    evtTime,
				"tokenUsage":   emptyUsage(),
				"usage":        emptyUsage(),
				"contextFiles": []any{},
				"observations": []any{},
				"eventIds":     []string{},
				"spans":        []any{},
			}
			turnsByKey[tKey] = turnObj
			sessObj["turns"] = append(sessObj["turns"].([]any), turnObj)
		}
		if r.EventType == "turn.completed" {
			turnObj["status"] = "COMPLETED"
			turnObj["endedAt"] = evtTime
		} else if r.EventType == "turn.failed" {
			turnObj["status"] = "FAILED"
			turnObj["endedAt"] = evtTime
		}
	}

	sessionsOut := make([]map[string]any, 0, len(sessionOrder))
	for _, sid := range sessionOrder {
		sessionsOut = append(sessionsOut, sessionsByID[sid])
	}

	return map[string]any{
		"dispatchId": dispatchID,
		"runtimeId":  runtimeID,
		"provider":   provider,
		"changed":    true,
		"lastSeq":    lastSeq,
		"tokenUsage": emptyUsage(),
		"events":     eventsOut,
		"sessions":   sessionsOut,
	}, nil
}

func (e *Engine) loadArchivedTraceJSON(ctx context.Context, tenantID, dispatchID int64) (map[string]any, bool) {
	if e.d.Storage == nil {
		return nil, false
	}
	var ossRef string
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT oss_ref FROM artifact WHERE tenant_id = ? AND dispatch_id = ? AND (name = 'observability/trace.json' OR name LIKE '%/observability/trace.json') ORDER BY id DESC LIMIT 1`,
		tenantID, dispatchID,
	).Scan(&ossRef)
	if err != nil || ossRef == "" {
		return nil, false
	}
	raw, gErr := e.d.Storage.Get(ossRef)
	if gErr != nil {
		return nil, false
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil || doc == nil {
		return nil, false
	}
	doc["dispatchId"] = dispatchID
	doc["source"] = "OSS"
	return doc, true
}

func (e *Engine) handleRuntimeTraceGet(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看调度运行轨迹")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	dispatchID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	d, err := e.loadDispatchByID(r.Context(), dispatchID)
	if err != nil || d == nil || d.TenantID != tenantID {
		result.WriteError(w, r, result.FromErrorDef(result.ErrDispatchNotFound, http.StatusOK))
		return
	}
	if isTerminalDispatchStatus(d.Status) || d.Status == statusPaused {
		if archived, ok := e.loadArchivedTraceJSON(r.Context(), tenantID, dispatchID); ok {
			result.WriteOK(w, archived)
			return
		}
	}
	trace, bizErr := e.buildRuntimeTraceFromDB(r.Context(), tenantID, dispatchID, httpx.QueryInt64Ptr(r, "afterSeq"))
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	result.WriteOK(w, trace)
}

func (e *Engine) handleRuntimeTraceEvents(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看调度运行轨迹")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	dispatchID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	trace, bizErr := e.buildRuntimeTraceFromDB(r.Context(), tenantID, dispatchID, httpx.QueryInt64Ptr(r, "afterSeq"))
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	result.WriteOK(w, trace)
}

func (e *Engine) handleRuntimeTraceEventWindow(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看调度运行轨迹")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	dispatchID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if d, err := e.loadDispatchByID(r.Context(), dispatchID); err != nil || d == nil || d.TenantID != tenantID {
		result.WriteError(w, r, result.FromErrorDef(result.ErrDispatchNotFound, http.StatusOK))
		return
	}
	afterSeq := httpx.QueryInt64Ptr(r, "afterSeq")
	beforeID := httpx.QueryInt64Ptr(r, "beforeId")
	rows, err := e.queryRuntimeEvents(r.Context(), tenantID, dispatchID, nil, beforeID, 201)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	latest := int64(0)
	if len(rows) > 0 {
		latest = rows[0].ID
	}
	if beforeID == nil && afterSeq != nil && latest <= *afterSeq {
		result.WriteOK(w, map[string]any{
			"dispatchId": dispatchID,
			"changed":    false,
			"lastSeq":    latest,
			"events":     []any{},
			"sessions":   []any{},
		})
		return
	}
	size := len(rows)
	var nextBeforeID *int64
	if size > 200 {
		size = 200
		nb := rows[size-1].ID
		nextBeforeID = &nb
	}
	events := make([]map[string]any, 0, size)
	for i := size - 1; i >= 0; i-- {
		ev := rows[i]
		detail := make(map[string]any)
		if ev.DetailJSON.Valid && ev.DetailJSON.String != "" {
			_ = json.Unmarshal([]byte(ev.DetailJSON.String), &detail)
		}
		events = append(events, map[string]any{
			"eventId":   nullStringPtr(ev.EventID),
			"seq":       ev.ID,
			"eventType": ev.EventType,
			"eventTime": nullTimeISO(ev.EventTime),
			"detail":    detail,
		})
	}
	result.WriteOK(w, map[string]any{
		"dispatchId":   dispatchID,
		"changed":      true,
		"lastSeq":      latest,
		"nextBeforeId": nextBeforeID,
		"events":       events,
		"sessions":     []any{},
	})
}

func (e *Engine) handleRuntimeTraceActivities(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看调度运行轨迹")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	dispatchID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if d, err := e.loadDispatchByID(r.Context(), dispatchID); err != nil || d == nil || d.TenantID != tenantID {
		result.WriteError(w, r, result.FromErrorDef(result.ErrDispatchNotFound, http.StatusOK))
		return
	}
	rows, err := e.queryRuntimeEvents(r.Context(), tenantID, dispatchID, nil, nil, 0)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}

	activities := make([]map[string]any, 0)
	for _, ev := range rows {
		detail := make(map[string]any)
		if ev.DetailJSON.Valid && ev.DetailJSON.String != "" {
			_ = json.Unmarshal([]byte(ev.DetailJSON.String), &detail)
		}
		evtTime := nullTimeISO(ev.EventTime)
		if evtTime == nil {
			evtTime = nullTimeISO(ev.GmtCreate)
		}
		hasErr := strings.TrimSpace(ev.Error.String) != "" || ev.EventType == "step.failed" || ev.EventType == "session.failed" || ev.EventType == "dispatch.failed"
		if hasErr {
			content := strings.TrimSpace(ev.Error.String)
			if content == "" {
				content = firstNonBlankStr(detail, "reason", "error", "message")
			}
			if content == "" {
				content = strings.TrimSpace(ev.Message.String)
			}
			if content != "" {
				activities = append(activities, map[string]any{
					"eventId":   nullStringPtr(ev.EventID),
					"seq":       ev.ID,
					"eventTime": evtTime,
					"eventType": ev.EventType,
					"level":     "ERROR",
					"content":   content,
				})
			}
			continue
		}
		if ev.EventType == "agent.message" {
			content := firstNonBlankStr(detail, "content")
			if content == "" {
				content = strings.TrimSpace(ev.Message.String)
			}
			if content != "" {
				activities = append(activities, map[string]any{
					"eventId":   nullStringPtr(ev.EventID),
					"seq":       ev.ID,
					"eventTime": evtTime,
					"eventType": ev.EventType,
					"level":     "INFO",
					"content":   content,
				})
			}
		}
	}
	result.WriteOK(w, map[string]any{
		"dispatchId": dispatchID,
		"activities": activities,
	})
}

func (e *Engine) handleRuntimeTraceGetTurn(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看调度运行轨迹")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	dispatchID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	traceID := strings.TrimSpace(registry.PathParam(r, "traceId"))
	doc, ok := e.loadArchivedTraceJSON(r.Context(), tenantID, dispatchID)
	if !ok {
		result.WriteError(w, r, result.FromErrorDef(result.ErrArtifactNotFound, http.StatusOK))
		return
	}
	sessions, _ := doc["sessions"].([]any)
	for _, sRaw := range sessions {
		sMap, _ := sRaw.(map[string]any)
		turns, _ := sMap["turns"].([]any)
		for _, tRaw := range turns {
			tMap, _ := tRaw.(map[string]any)
			if tMap["traceId"] == traceID || tMap["turnId"] == traceID {
				result.WriteOK(w, tMap)
				return
			}
		}
	}
	result.WriteError(w, r, result.FromErrorDef(result.ErrArtifactNotFound, http.StatusOK))
}

func (e *Engine) handleRuntimeTraceGetObservation(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看调度运行轨迹")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	dispatchID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	obsID := strings.TrimSpace(registry.PathParam(r, "observationId"))
	doc, ok := e.loadArchivedTraceJSON(r.Context(), tenantID, dispatchID)
	if !ok {
		result.WriteError(w, r, result.FromErrorDef(result.ErrArtifactNotFound, http.StatusOK))
		return
	}
	var findObs func(list []any) map[string]any
	findObs = func(list []any) map[string]any {
		for _, item := range list {
			m, _ := item.(map[string]any)
			if m == nil {
				continue
			}
			if m["observationId"] == obsID {
				return m
			}
			if children, ok := m["children"].([]any); ok {
				if found := findObs(children); found != nil {
					return found
				}
			}
		}
		return nil
	}
	sessions, _ := doc["sessions"].([]any)
	for _, sRaw := range sessions {
		sMap, _ := sRaw.(map[string]any)
		turns, _ := sMap["turns"].([]any)
		for _, tRaw := range turns {
			tMap, _ := tRaw.(map[string]any)
			obsList, _ := tMap["observations"].([]any)
			if found := findObs(obsList); found != nil {
				result.WriteOK(w, found)
				return
			}
		}
	}
	result.WriteError(w, r, result.FromErrorDef(result.ErrArtifactNotFound, http.StatusOK))
}

func (e *Engine) handleRuntimeTraceGetContext(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看调度运行轨迹")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	dispatchID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ref := strings.TrimSpace(r.URL.Query().Get("ref"))
	if !strings.HasPrefix(ref, "context/files/") || strings.Contains(ref, "..") || strings.Contains(ref, "\\") {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	logicalName := "observability/" + ref
	var ossRef string
	err := e.d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT oss_ref FROM artifact WHERE tenant_id = ? AND dispatch_id = ? AND (name = ? OR name LIKE ?) ORDER BY id DESC LIMIT 1`,
		tenantID, dispatchID, logicalName, "%/"+logicalName,
	).Scan(&ossRef)
	if err != nil || ossRef == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrArtifactNotFound, http.StatusOK))
		return
	}
	data, gErr := e.d.Storage.Get(ossRef)
	if gErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrArtifactNotFound, http.StatusOK))
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// --- DebugLog Service & Endpoints ---

type DebugLogVO struct {
	ID             int64   `json:"id"`
	SourceType     string  `json:"sourceType"`
	SourceID       int64   `json:"sourceId"`
	DispatchID     int64   `json:"dispatchId"`
	AgentID        int64   `json:"agentId"`
	RunNo          int     `json:"runNo"`
	DispatchStatus string  `json:"dispatchStatus"`
	ObjectKey      string  `json:"objectKey"`
	SizeBytes      *int64  `json:"sizeBytes"`
	Sha256         *string `json:"sha256"`
	Truncated      bool    `json:"truncated"`
	UploadChannel  *string `json:"uploadChannel"`
	Status         string  `json:"status"`
	ErrorMessage   *string `json:"errorMessage"`
	GmtCreate      *string `json:"gmtCreate"`
	DownloadURL    *string `json:"downloadUrl"`
}

func (e *Engine) debugLogBucket() string {
	if e.d != nil && strings.TrimSpace(e.d.Config.ArtifactBucket) != "" {
		return strings.TrimSpace(e.d.Config.ArtifactBucket)
	}
	return "autowonder-local"
}

func (e *Engine) computeDebugLogRunNoAndObjectKey(ctx context.Context, d *dispatchRow) (int, string) {
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id FROM dispatch WHERE tenant_id = ? AND source_type = ? AND workitem_id = ? AND agent_id = ? AND is_deleted = 0 ORDER BY gmt_create ASC, id ASC`,
		d.TenantID, d.SourceType, d.WorkitemID, d.AgentID,
	)
	runNo := 0
	if err == nil {
		idx := 0
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil {
				idx++
				if id == d.ID {
					runNo = idx
				}
			}
		}
		_ = rows.Close()
		if runNo == 0 {
			runNo = idx + 1
		}
	}
	if runNo <= 0 {
		runNo = 1
	}

	var roleCode sql.NullString
	if d.AgentVersionID.Valid && d.AgentVersionID.Int64 > 0 {
		_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT role_code FROM agent_version WHERE id = ? AND tenant_id = ? LIMIT 1`, d.AgentVersionID.Int64, d.TenantID).Scan(&roleCode)
	}
	role := sanitizeDebugRoleCode(roleCode.String, d.AgentID)
	fileName := fmt.Sprintf("%s-run-%d.log.gz", role, runNo)
	if d.SourceType == sourceTypeScheduledTaskRun {
		var taskID int64
		_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT scheduled_task_id FROM scheduled_task_run WHERE id = ? AND workspace_id = ? LIMIT 1`, d.WorkitemID, d.TenantID).Scan(&taskID)
		return runNo, fmt.Sprintf("debug/scheduled-%d-run-%d/%s", taskID, d.WorkitemID, fileName)
	}
	return runNo, fmt.Sprintf("debug/%d/%s", d.WorkitemID, fileName)
}

func sanitizeDebugRoleCode(raw string, agentID int64) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return fmt.Sprintf("agent-%d", agentID)
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if count >= 64 {
			break
		}
		count++
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

type debugLogUploadReq struct {
	SizeBytes      *int64  `json:"sizeBytes"`
	Sha256         *string `json:"sha256"`
	Truncated      *bool   `json:"truncated"`
	DispatchStatus string  `json:"dispatchStatus"`
}

func (e *Engine) handleDaemonDebugLogUpload(w http.ResponseWriter, r *http.Request) {
	dispatchID, bizErr := httpx.PathInt64(r, "dispatchId")
	if bizErr != nil {
		result.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "dispatch_not_found"})
		return
	}
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	st, d := e.authenticateDaemonDispatchDetailed(r.Context(), dispatchID, token)
	// Fixed contractual status order: 404 -> 403 -> 409 -> 422 -> 400
	if st == daemonAuthDispatchNotFound {
		result.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "dispatch_not_found"})
		return
	}
	if st == daemonAuthTokenInvalid || d == nil {
		result.WriteJSON(w, http.StatusForbidden, map[string]any{"error": "token_invalid"})
		return
	}

	var req debugLogUploadReq
	hasValidBody := httpx.ReadOptionalJSON(r, &req) == nil
	validReportableStatus := req.DispatchStatus == statusSucceeded || req.DispatchStatus == statusFailed || req.DispatchStatus == statusTimeout || req.DispatchStatus == statusCanceled
	closingPhase := isPauseableDispatchStatus(d.Status) && hasValidBody && validReportableStatus

	if !isTerminalDispatchStatus(d.Status) && !closingPhase {
		result.WriteJSON(w, http.StatusConflict, map[string]any{"error": "dispatch_not_terminal"})
		return
	}
	if d.DebugLogEnabled != 1 {
		result.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "debug_log_disabled"})
		return
	}
	if !hasValidBody || !validReportableStatus {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_dispatch_status"})
		return
	}
	if req.SizeBytes != nil && *req.SizeBytes < 0 {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_size_bytes"})
		return
	}
	var shaPtr *string
	if req.Sha256 != nil && strings.TrimSpace(*req.Sha256) != "" {
		s := strings.TrimSpace(*req.Sha256)
		if !sha256HexRe.MatchString(s) {
			result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_sha256"})
			return
		}
		shaPtr = &s
	}

	var existingID int64
	var existingKey, existingStatus string
	err := e.d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT id, object_key, status FROM debug_log WHERE dispatch_id = ? LIMIT 1`,
		d.ID,
	).Scan(&existingID, &existingKey, &existingStatus)
	if err == nil && existingStatus == "UPLOADED" {
		result.WriteJSON(w, http.StatusOK, map[string]any{
			"objectKey":       existingKey,
			"uploadUrl":       nil,
			"expiresAt":       nil,
			"alreadyUploaded": true,
		})
		return
	}

	runNo, objectKey := e.computeDebugLogRunNoAndObjectKey(r.Context(), d)
	truncInt := 0
	if req.Truncated != nil && *req.Truncated {
		truncInt = 1
	}
	now := nowDBString()
	if err == nil && existingID > 0 {
		_, uErr := e.d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE debug_log SET run_no = ?, object_key = ?, size_bytes = ?, sha256 = ?, truncated = ?, dispatch_status = ?, status = 'PENDING', error_message = NULL, gmt_modified = ?
			 WHERE id = ? AND status <> 'UPLOADED'`,
			runNo, objectKey, req.SizeBytes, shaPtr, truncInt, req.DispatchStatus, now, existingID,
		)
		if uErr != nil {
			result.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "issue_failed"})
			return
		}
	} else {
		_, iErr := e.d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO debug_log (
				tenant_id, source_type, source_id, dispatch_id, agent_id, agent_version_id,
				run_no, dispatch_status, object_key, size_bytes, sha256, truncated, status, gmt_create, gmt_modified
			 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'PENDING', ?, ?)`,
			d.TenantID, d.SourceType, d.WorkitemID, d.ID, d.AgentID, nullInt64Ptr(d.AgentVersionID),
			runNo, req.DispatchStatus, objectKey, req.SizeBytes, shaPtr, truncInt, now, now,
		)
		if iErr != nil {
			result.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "issue_failed"})
			return
		}
	}

	expiresAt := time.Now().UTC().Add(20 * time.Minute)
	uploadURL, pErr := e.d.Storage.PresignPut(e.debugLogBucket(), objectKey, 1200)
	if pErr != nil {
		result.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "issue_failed"})
		return
	}
	result.WriteJSON(w, http.StatusOK, map[string]any{
		"objectKey":       objectKey,
		"uploadUrl":       uploadURL,
		"expiresAt":       expiresAt.Format(time.RFC3339),
		"alreadyUploaded": false,
	})
}

func sanitizeDebugSha(raw string) *string {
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
	cleaned := truncateRunes(b.String(), 80)
	if cleaned == "" {
		return nil
	}
	return &cleaned
}

func (e *Engine) recordTaskResultDebugLog(ctx context.Context, tenantID, executorID, dispatchID int64, frame map[string]any) {
	dbgMap, ok := frame["debugLog"].(map[string]any)
	if !ok || dbgMap == nil {
		return
	}
	d, err := e.loadDispatchByID(ctx, dispatchID)
	if err != nil || d == nil || d.TenantID != tenantID || !d.ExecutorID.Valid || d.ExecutorID.Int64 != executorID || d.DebugLogEnabled != 1 {
		return
	}
	st, _ := dbgMap["status"].(string)
	if st != "UPLOADED" && st != "FAILED" {
		return
	}
	var chPtr *string
	if ch, _ := dbgMap["channel"].(string); ch == "DIRECT" || ch == "RELAY" {
		chPtr = &ch
	}
	var sizePtr *int64
	if _, hasSz := dbgMap["sizeBytes"]; hasSz {
		sz := jsonInt64(dbgMap["sizeBytes"])
		sizePtr = &sz
	}
	rawSha, _ := dbgMap["sha256"].(string)
	shaPtr := sanitizeDebugSha(rawSha)
	truncInt := 0
	if tr, ok := dbgMap["truncated"].(bool); ok && tr {
		truncInt = 1
	}
	var errPtr *string
	if er, ok := dbgMap["error"].(string); ok && strings.TrimSpace(er) != "" {
		t := truncateRunes(strings.TrimSpace(er), 1024)
		errPtr = &t
	}
	now := nowDBString()

	var existingID int64
	qErr := e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT id FROM debug_log WHERE dispatch_id = ? LIMIT 1`, dispatchID).Scan(&existingID)
	if qErr == nil && existingID > 0 {
		dispSt := d.Status
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE debug_log
			 SET status = ?, upload_channel = COALESCE(?, upload_channel), size_bytes = COALESCE(?, size_bytes),
			     sha256 = COALESCE(?, sha256), truncated = ?, dispatch_status = ?, error_message = ?, gmt_modified = ?
			 WHERE id = ? AND status <> 'UPLOADED'`,
			st, chPtr, sizePtr, shaPtr, truncInt, dispSt, errPtr, now, existingID,
		)
		return
	}
	if !isTerminalDispatchStatus(d.Status) {
		return
	}
	runNo, objectKey := e.computeDebugLogRunNoAndObjectKey(ctx, d)
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO debug_log (
			tenant_id, source_type, source_id, dispatch_id, agent_id, agent_version_id,
			run_no, dispatch_status, object_key, size_bytes, sha256, truncated, upload_channel, status, error_message, gmt_create, gmt_modified
		 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.TenantID, d.SourceType, d.WorkitemID, d.ID, d.AgentID, nullInt64Ptr(d.AgentVersionID),
		runNo, d.Status, objectKey, sizePtr, shaPtr, truncInt, chPtr, st, errPtr, now, now,
	)
}

func (e *Engine) handleDebugLogList(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看 Debug 日志")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	sourceType := strings.TrimSpace(r.URL.Query().Get("sourceType"))
	if sourceType != sourceTypeWorkitem && sourceType != sourceTypeScheduledTaskRun {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
		return
	}
	sourceIDPtr := httpx.QueryInt64Ptr(r, "sourceId")
	if sourceIDPtr == nil || *sourceIDPtr <= 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
		return
	}
	page := httpx.QueryInt(r, "page", 1)
	if page < 1 {
		page = 1
	}
	size := httpx.QueryInt(r, "size", 50)
	if size < 1 {
		size = 50
	}
	if size > 200 {
		size = 200
	}
	offset := (page - 1) * size

	q := `SELECT id, source_type, source_id, dispatch_id, agent_id, run_no, dispatch_status, object_key,
	             size_bytes, sha256, truncated, upload_channel, status, error_message, gmt_create
	      FROM debug_log WHERE tenant_id = ? AND source_type = ? AND source_id = ?`
	args := []any{tenantID, sourceType, *sourceIDPtr}
	if ag := httpx.QueryInt64Ptr(r, "agentId"); ag != nil {
		q += ` AND agent_id = ?`
		args = append(args, *ag)
	}
	if sinceMs := httpx.QueryInt64Ptr(r, "since"); sinceMs != nil && *sinceMs > 0 {
		q += ` AND gmt_create >= ?`
		args = append(args, timeToDBString(time.UnixMilli(*sinceMs).UTC()))
	}
	q += ` ORDER BY id DESC LIMIT ? OFFSET ?`
	args = append(args, size, offset)

	rows, err := e.d.Store.Conn(r.Context()).QueryContext(r.Context(), q, args...)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()

	out := make([]DebugLogVO, 0)
	bucket := e.debugLogBucket()
	for rows.Next() {
		var vo DebugLogVO
		var sz sql.NullInt64
		var sha, ch, errMsg, gmt sql.NullString
		var trunc int
		if rows.Scan(&vo.ID, &vo.SourceType, &vo.SourceID, &vo.DispatchID, &vo.AgentID, &vo.RunNo, &vo.DispatchStatus, &vo.ObjectKey, &sz, &sha, &trunc, &ch, &vo.Status, &errMsg, &gmt) == nil {
			vo.SizeBytes = nullInt64Ptr(sz)
			vo.Sha256 = nullStringPtr(sha)
			vo.Truncated = trunc == 1
			vo.UploadChannel = nullStringPtr(ch)
			vo.ErrorMessage = nullStringPtr(errMsg)
			vo.GmtCreate = nullTimeISO(gmt)
			if vo.Status == "UPLOADED" && e.d.Storage != nil {
				if dl, pErr := e.d.Storage.PresignGet(storage.FormatOssRef(bucket, vo.ObjectKey), 600); pErr == nil {
					vo.DownloadURL = &dl
				}
			}
			out = append(out, vo)
		}
	}
	result.WriteOK(w, out)
}

// --- 5 Scheduled Jobs ---

func (e *Engine) startBackgroundJobs() {
	runTicker := func(interval time.Duration, fn func(context.Context)) {
		go func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for range ticker.C {
				if e.d == nil || e.d.Store == nil || e.d.Store.DB == nil {
					return
				}
				if err := e.d.Store.DB.Ping(); err != nil {
					return
				}
				fn(context.Background())
			}
		}()
	}

	runTicker(5*time.Second, e.SweepGuidanceDelivery)
	runTicker(30*time.Second, e.SweepDispatchCompensation)
	runTicker(60*time.Second, e.SweepExecutorUpdates)
	runTicker(5*time.Minute, e.SweepModelCatalogs)
	runTicker(10*time.Minute, e.SweepDebugLogReconciliation)
}

// 1. job:dispatch.DispatchGuidanceService
func (e *Engine) SweepGuidanceDelivery(ctx context.Context) {
	if e.d == nil || e.d.Store == nil {
		return
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, workspace_id, dispatch_id, executor_id, content FROM dispatch_guidance WHERE status = 'QUEUED' ORDER BY id ASC LIMIT 100`,
	)
	if err != nil {
		return
	}
	type gRow struct {
		id         int64
		tenantID   int64
		dispatchID int64
		executorID int64
		content    string
	}
	var pending []gRow
	for rows.Next() {
		var r gRow
		if rows.Scan(&r.id, &r.tenantID, &r.dispatchID, &r.executorID, &r.content) == nil {
			pending = append(pending, r)
		}
	}
	_ = rows.Close()

	now := nowDBString()
	for _, r := range pending {
		d, dErr := e.loadDispatchByID(ctx, r.dispatchID)
		if dErr != nil || d == nil || d.TenantID != r.tenantID || !d.ExecutorID.Valid || d.ExecutorID.Int64 != r.executorID || d.Status != statusRunning {
			_, _ = e.d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE dispatch_guidance SET status = 'FAILED', error = 'Dispatch ended or changed executor before steering acknowledgement', gmt_modified = ? WHERE id = ? AND status = 'QUEUED'`,
				now, r.id,
			)
			continue
		}
		_ = e.SendExecutorFrame(r.executorID, map[string]any{
			"type":       "TASK_STEER",
			"guidanceId": r.id,
			"dispatchId": r.dispatchID,
			"executorId": r.executorID,
			"content":    r.content,
		})
	}
}

// 2. job:debuglog.DebugLogReconciliationTask
func (e *Engine) SweepDebugLogReconciliation(ctx context.Context) {
	if e.d == nil || e.d.Store == nil || e.d.Storage == nil {
		return
	}
	cutoff := timeToDBString(time.Now().UTC().Add(-24 * time.Hour))
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, object_key FROM debug_log WHERE status = 'PENDING' AND gmt_modified <= ? ORDER BY id ASC LIMIT 200`,
		cutoff,
	)
	if err != nil {
		return
	}
	type item struct {
		id  int64
		key string
	}
	var stale []item
	for rows.Next() {
		var it item
		if rows.Scan(&it.id, &it.key) == nil {
			stale = append(stale, it)
		}
	}
	_ = rows.Close()

	bucket := e.debugLogBucket()
	now := nowDBString()
	for _, it := range stale {
		if _, gErr := e.d.Storage.Get(storage.FormatOssRef(bucket, it.key)); gErr == nil {
			_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE debug_log SET status = 'UPLOADED', error_message = NULL, gmt_modified = ? WHERE id = ? AND status = 'PENDING'`, now, it.id)
		} else {
			_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE debug_log SET status = 'FAILED', error_message = 'PENDING_TIMEOUT: object missing after 24h', gmt_modified = ? WHERE id = ? AND status = 'PENDING'`, now, it.id)
		}
	}
}

// 3. job:dispatch.DispatchCompensationTask
func (e *Engine) SweepDispatchCompensation(ctx context.Context) {
	if e.d == nil || e.d.Store == nil {
		return
	}
	if e.d.KV != nil && !e.d.KV.SetNX("dispatch:compensation:lock", e.nodeID, 60*time.Second) {
		return
	}
	if e.d.KV != nil {
		defer e.d.KV.Del("dispatch:compensation:lock")
	}
	now := time.Now().UTC()
	nowStr := timeToDBString(now)

	// Expire pending dispatch_requests whose expires_at elapsed
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE dispatch_request SET status = 'EXPIRED', answer_json = '{"outcome":"TIMEOUT"}', gmt_modified = ? WHERE status = 'PENDING' AND expires_at IS NOT NULL AND expires_at <= ?`,
		nowStr, nowStr,
	)

	// Re-drive stuck PENDING dispatches older than 1 minute
	pendingCutoff := timeToDBString(now.Add(-1 * time.Minute))
	pRows, err := e.d.Store.Conn(ctx).QueryContext(ctx, `SELECT id FROM dispatch WHERE status = 'PENDING' AND is_deleted = 0 AND gmt_modified <= ? ORDER BY id ASC LIMIT 50`, pendingCutoff)
	if err == nil {
		var pIDs []int64
		for pRows.Next() {
			var id int64
			if pRows.Scan(&id) == nil {
				pIDs = append(pIDs, id)
			}
		}
		_ = pRows.Close()
		for _, id := range pIDs {
			e.runPendingDispatch(ctx, id)
		}
	}

	// Timeout unacknowledged DISPATCHED rows older than 2 minutes
	unackCutoff := timeToDBString(now.Add(-2 * time.Minute))
	uRows, err := e.d.Store.Conn(ctx).QueryContext(ctx, `SELECT id FROM dispatch WHERE status = 'DISPATCHED' AND is_deleted = 0 AND gmt_modified <= ? ORDER BY id ASC LIMIT 50`, unackCutoff)
	if err == nil {
		var uIDs []int64
		for uRows.Next() {
			var id int64
			if uRows.Scan(&id) == nil {
				uIDs = append(uIDs, id)
			}
		}
		_ = uRows.Close()
		for _, id := range uIDs {
			if d, lErr := e.loadDispatchByID(ctx, id); lErr == nil && d != nil && d.Status == statusDispatched {
				reason := "DISPATCH_ACK_TIMEOUT: 接单确认超时"
				e.transitionDispatch(ctx, d, statusTimeout, nil, nil, nil, nil, &reason, 0)
			}
		}
	}

	// Expire stuck PAUSING rows older than 2 minutes
	zRows, err := e.d.Store.Conn(ctx).QueryContext(ctx, `SELECT id FROM dispatch WHERE status = 'PAUSING' AND is_deleted = 0 AND gmt_modified <= ? ORDER BY id ASC LIMIT 50`, unackCutoff)
	if err == nil {
		var zIDs []int64
		for zRows.Next() {
			var id int64
			if zRows.Scan(&id) == nil {
				zIDs = append(zIDs, id)
			}
		}
		_ = zRows.Close()
		for _, id := range zIDs {
			if d, lErr := e.loadDispatchByID(ctx, id); lErr == nil && d != nil && d.Status == statusPausing && !e.isCancelRequested(ctx, d.TenantID, d.ID) {
				reason := "PAUSE_CONFIRMATION_MISSING: 暂停确认超时"
				e.transitionDispatch(ctx, d, statusPauseFailed, nil, nil, nil, nil, &reason, 0)
			}
		}
	}
}

// 4. job:executor.ExecutorUpdateScheduler
func (e *Engine) SweepExecutorUpdates(ctx context.Context) {
	if e.d == nil || e.d.Store == nil {
		return
	}
	now := time.Now().UTC()
	nowStr := timeToDBString(now)
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, executor_id, request_id, target_version, attempt_count, max_attempts, delivered_at
		 FROM executor_update_task
		 WHERE is_deleted = 0 AND status IN ('PENDING','DRAINING','UPDATING')
		   AND (next_attempt_at IS NULL OR next_attempt_at <= ?)
		 ORDER BY id ASC LIMIT 100`,
		nowStr,
	)
	if err != nil {
		return
	}
	type uTask struct {
		id          int64
		executorID  int64
		reqID       string
		targetVer   string
		attempts    int
		maxAttempts int
		delivered   bool
	}
	var list []uTask
	for rows.Next() {
		var t uTask
		var deliv sql.NullString
		if rows.Scan(&t.id, &t.executorID, &t.reqID, &t.targetVer, &t.attempts, &t.maxAttempts, &deliv) == nil {
			t.delivered = deliv.Valid && deliv.String != ""
			list = append(list, t)
		}
	}
	_ = rows.Close()

	for _, t := range list {
		if !e.presence.IsOnline(t.executorID) {
			_, _ = e.d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE executor_update_task SET next_attempt_at = ?, gmt_modified = ? WHERE id = ?`,
				timeToDBString(now.Add(5*time.Minute)), nowStr, t.id,
			)
			continue
		}
		if !e.presence.SupportsFeature(t.executorID, "EXECUTOR_UPDATE_V1") {
			_, _ = e.d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE executor_update_task SET status = 'FAILED', last_error = '客户端不支持远程升级', completed_at = ?, gmt_modified = ? WHERE id = ?`,
				nowStr, nowStr, t.id,
			)
			continue
		}
		if !t.delivered {
			e.deliverExecutorUpdateIfOnline(ctx, t.id, t.executorID, t.reqID, t.targetVer)
			continue
		}
		nextAttempts := t.attempts + 1
		maxAtt := t.maxAttempts
		if maxAtt <= 0 {
			maxAtt = 3
		}
		if nextAttempts >= maxAtt {
			_, _ = e.d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE executor_update_task SET status = 'FAILED', attempt_count = ?, last_error = '等待客户端响应超时', completed_at = ?, gmt_modified = ? WHERE id = ?`,
				nextAttempts, nowStr, nowStr, t.id,
			)
		} else {
			_, _ = e.d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE executor_update_task SET status = 'PENDING', attempt_count = ?, last_error = '等待客户端响应超时', delivered_at = NULL, next_attempt_at = ?, gmt_modified = ? WHERE id = ?`,
				nextAttempts, timeToDBString(now.Add(5*time.Minute)), nowStr, t.id,
			)
		}
	}
}

// 5. job:executor.ProviderModelCatalogScheduler
func (e *Engine) SweepModelCatalogs(ctx context.Context) {
	if e.d == nil || e.d.Store == nil {
		return
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, tenant_id, client_kind FROM executor WHERE is_deleted = 0 AND client_kind IN ('QODER_CLI', 'QODER_CN_CLI') ORDER BY id ASC`,
	)
	if err != nil {
		return
	}
	type cand struct {
		id       int64
		tenantID int64
		provider string
	}
	var cands []cand
	seenScope := make(map[string]bool)
	for rows.Next() {
		var id, tid int64
		var ck string
		if rows.Scan(&id, &tid, &ck) == nil {
			prov := providerForClientKind(ck)
			if prov == "" {
				continue
			}
			scope := fmt.Sprintf("%d:%s", tid, prov)
			if seenScope[scope] {
				continue
			}
			if e.presence.IsOnline(id) && e.presence.SupportsFeature(id, "QODER_MODEL_CATALOG_V1") {
				seenScope[scope] = true
				cands = append(cands, cand{id: id, tenantID: tid, provider: prov})
			}
		}
	}
	_ = rows.Close()

	for _, c := range cands {
		_ = e.SendExecutorFrame(c.id, map[string]any{
			"type":       "QODER_MODEL_CATALOG_REQUEST",
			"requestId":  uuid.NewString(),
			"executorId": c.id,
			"provider":   c.provider,
		})
	}
}
