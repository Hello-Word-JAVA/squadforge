package phase6

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const maxDaemonUsageEntries = 1000

// --- AI Session DTOs ---

type CreateSessionRequest struct {
	Scene      string `json:"scene"`
	BizRefType string `json:"bizRefType"`
	BizRefID   *int64 `json:"bizRefId"`
	Input      string `json:"input"`
}

type AppendMessageRequest struct {
	Content string `json:"content"`
}

type ConfirmResultRequest struct {
	ResultJSON string `json:"resultJson"`
}

type AiMessageVO struct {
	ID        int64   `json:"id"`
	TenantID  int64   `json:"tenantId"`
	SessionID int64   `json:"sessionId"`
	Seq       int     `json:"seq"`
	Role      string  `json:"role"`
	Content   string  `json:"content"`
	MetaJSON  *string `json:"metaJson,omitempty"`
	GmtCreate string  `json:"gmtCreate"`
}

type AiSessionVO struct {
	ID         int64         `json:"id"`
	Scene      string        `json:"scene"`
	BizRefType *string       `json:"bizRefType"`
	BizRefID   *int64        `json:"bizRefId"`
	Status     string        `json:"status"`
	ResultJSON *string       `json:"resultJson"`
	Error      *string       `json:"error"`
	GmtCreate  string        `json:"gmtCreate"`
	Messages   []AiMessageVO `json:"messages"`
}

// --- AI Usage & Quota DTOs ---

type AiUsageVO struct {
	Period       string `json:"period"`
	Scene        string `json:"scene"`
	CallCount    int64  `json:"callCount"`
	InputTokens  int64  `json:"inputTokens"`
	OutputTokens int64  `json:"outputTokens"`
}

type AiQuotaVO struct {
	PeriodType       string `json:"periodType"`
	MaxCalls         int64  `json:"maxCalls"`
	MaxTokens        int64  `json:"maxTokens"`
	ConcurrencyLimit int    `json:"concurrencyLimit"`
}

type UpdateQuotaRequest struct {
	MaxCalls         *int64 `json:"maxCalls"`
	MaxTokens        *int64 `json:"maxTokens"`
	ConcurrencyLimit *int   `json:"concurrencyLimit"`
}

// TaskUsageEntry preserves upstream snake_case wire compatibility on daemon usage endpoints.
type TaskUsageEntry struct {
	Provider         string   `json:"provider"`
	Model            string   `json:"model"`
	StepID           string   `json:"step_id"`
	InputTokens      *int64   `json:"input_tokens"`
	OutputTokens     *int64   `json:"output_tokens"`
	CacheReadTokens  *int64   `json:"cache_read_tokens"`
	CacheWriteTokens *int64   `json:"cache_write_tokens"`
	ReasoningTokens  *int64   `json:"reasoning_tokens"`
	Credits          *float64 `json:"credits"`
}

type TaskUsageReportRequest struct {
	Usage []TaskUsageEntry `json:"usage"`
}

// --- Route Registration ---

func (e *Engine) registerAiRoutes(reg *registry.Registry) {
	handleRoute(reg, "ai.AiSessionController.create:POST:/api/ai/sessions", http.MethodPost, "/api/ai/sessions", e.handleAiSessionCreate)
	handleRoute(reg, "ai.AiSessionController.get:GET:/api/ai/sessions/{id}", http.MethodGet, "/api/ai/sessions/{id}", e.handleAiSessionGet)
	handleRoute(reg, "ai.AiSessionController.appendMessage:POST:/api/ai/sessions/{id}/messages", http.MethodPost, "/api/ai/sessions/{id}/messages", e.handleAiSessionAppendMessage)
	handleRoute(reg, "ai.AiSessionController.confirm:POST:/api/ai/sessions/{id}/confirm", http.MethodPost, "/api/ai/sessions/{id}/confirm", e.handleAiSessionConfirm)
	handleRoute(reg, "ai.AiSessionController.cancel:POST:/api/ai/sessions/{id}/cancel", http.MethodPost, "/api/ai/sessions/{id}/cancel", e.handleAiSessionCancel)
}

func (e *Engine) registerAiUsageRoutes(reg *registry.Registry) {
	handleRoute(reg, "aiusage.AiUsageController.listUsage:GET:/api/ai-usage", http.MethodGet, "/api/ai-usage", e.handleAiUsageList)
	handleRoute(reg, "aiusage.AiUsageController.getQuota:GET:/api/ai-usage/quota", http.MethodGet, "/api/ai-usage/quota", e.handleAiQuotaGet)
	handleRoute(reg, "aiusage.AiUsageController.updateQuota:PUT:/api/ai-usage/quota", http.MethodPut, "/api/ai-usage/quota", e.handleAiQuotaUpdate)
	handleRoute(reg, "aiusage.DaemonTaskUsageController.reportUsage:POST:/api/daemon/tasks/{taskId}/usage", http.MethodPost, "/api/daemon/tasks/{taskId}/usage", e.handleDaemonTaskReportUsage)
	handleRoute(reg, "aiusage.DaemonTaskUsageController.reportDispatchUsage:POST:/api/daemon/dispatches/{dispatchId}/usage", http.MethodPost, "/api/daemon/dispatches/{dispatchId}/usage", e.handleDaemonDispatchReportUsage)
}

func (e *Engine) registerJobs(reg *registry.Registry) {
	specs := []struct {
		id       string
		interval time.Duration
		run      func(ctx context.Context) error
	}{
		{"job:ai.AiCompensationTask", 30 * time.Second, e.runAiCompensationJob},
		{"job:conversation.AgentConversationRecoveryTask", 30 * time.Second, e.runConversationRecoveryJob},
		{"job:conversation.AgentConversationService", 30 * time.Second, e.runActionPlanExpiryJob},
		{"job:conversation.ClarificationAttachmentCleanupTask", 60 * time.Second, e.runClarifAttachmentCleanupJob},
		{"job:conversation.ConversationAnswerDeliveryTask", 5 * time.Second, e.runAnswerDeliveryJob},
		{"job:conversation.ConversationElicitationExpiryTask", 15 * time.Second, e.runElicitationExpiryJob},
		{"job:conversation.ConversationEventDisplayWorker", 2 * time.Second, func(ctx context.Context) error {
			e.projectPendingTurnEvents(ctx)
			return nil
		}},
		{"job:conversation.ConversationTurnEventCleanupTask", 5 * time.Minute, e.runTurnEventCleanupJob},
		{"job:conversation.ImReplyDeliveryService", 5 * time.Second, e.runImReplyDeliveryJob},
		{"job:mcp.McpSseService", 15 * time.Second, e.runMcpSseSweepJob},
	}
	for _, sp := range specs {
		reg.RegisterJob(registry.JobMeta{
			LedgerID: sp.id,
			Phase:    phaseNumber,
			Interval: sp.interval,
			Run:      sp.run,
		})
	}
}

// --- AiSessionController Handlers ---

func (e *Engine) handleAiSessionCreate(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadWrite, "创建AI会话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req CreateSessionRequest
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	scene := strings.ToUpper(strings.TrimSpace(req.Scene))
	if scene == "" {
		scene = "PRD_ASSIST"
	}
	var bizRefType any
	if strings.TrimSpace(req.BizRefType) != "" {
		bizRefType = strings.TrimSpace(req.BizRefType)
	}
	var bizRefID any
	if req.BizRefID != nil && *req.BizRefID > 0 {
		bizRefID = *req.BizRefID
	}

	// Enforce quota check if configured
	if be := e.checkAiQuota(r.Context(), p.CurrentWorkspaceID); be != nil {
		result.WriteError(w, r, be)
		return
	}

	nowStr := nowSQL()
	synthesizedResult, _ := json.Marshal(map[string]any{
		"scene":   scene,
		"summary": strings.TrimSpace(req.Input),
		"ready":   true,
	})
	status := "READY"
	if strings.TrimSpace(req.Input) == "" {
		status = "WAITING_INPUT"
	}
	res, err := e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO ai_session (tenant_id, scene, biz_ref_type, biz_ref_id, status, result_json, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0)`,
		p.CurrentWorkspaceID, scene, bizRefType, bizRefID, status, string(synthesizedResult), nowStr, nowStr, p.UserID, p.UserID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	sessionID, _ := res.LastInsertId()

	inputText := strings.TrimSpace(req.Input)
	if inputText != "" {
		_, _ = e.d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO ai_message (tenant_id, session_id, seq, role, content, gmt_create) VALUES (?, ?, 1, 'USER', ?, ?)`,
			p.CurrentWorkspaceID, sessionID, inputText, nowStr,
		)
		reply := fmt.Sprintf("[%s] Structured draft prepared for: %s", scene, inputText)
		_, _ = e.d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO ai_message (tenant_id, session_id, seq, role, content, gmt_create) VALUES (?, ?, 2, 'ASSISTANT', ?, ?)`,
			p.CurrentWorkspaceID, sessionID, reply, nowStr,
		)
		e.incrementAiUsage(r.Context(), p.CurrentWorkspaceID, scene, int64(len(inputText)/4+1), int64(len(reply)/4+1))
	} else {
		e.incrementAiUsage(r.Context(), p.CurrentWorkspaceID, scene, 0, 0)
	}

	result.WriteOK(w, sessionID)
}

func (e *Engine) handleAiSessionGet(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看AI会话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	id, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	vo, be := e.loadAiSessionVO(r.Context(), p.CurrentWorkspaceID, id)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK(w, vo)
}

func (e *Engine) handleAiSessionAppendMessage(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadWrite, "追加AI会话消息")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	id, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req AppendMessageRequest
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	vo, be := e.loadAiSessionVO(r.Context(), p.CurrentWorkspaceID, id)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if vo.Status == "CANCELLED" || vo.Status == "CONFIRMED" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAiSessionNotRunning, http.StatusBadRequest))
		return
	}
	if be := e.checkAiQuota(r.Context(), p.CurrentWorkspaceID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	var maxSeq int
	_ = e.d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT COALESCE(MAX(seq), 0) FROM ai_message WHERE tenant_id = ? AND session_id = ?`,
		p.CurrentWorkspaceID, id,
	).Scan(&maxSeq)
	nowStr := nowSQL()
	_, _ = e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO ai_message (tenant_id, session_id, seq, role, content, gmt_create) VALUES (?, ?, ?, 'USER', ?, ?)`,
		p.CurrentWorkspaceID, id, maxSeq+1, content, nowStr,
	)
	reply := fmt.Sprintf("[%s] Updated result with: %s", vo.Scene, content)
	_, _ = e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO ai_message (tenant_id, session_id, seq, role, content, gmt_create) VALUES (?, ?, ?, 'ASSISTANT', ?, ?)`,
		p.CurrentWorkspaceID, id, maxSeq+2, reply, nowStr,
	)
	updatedResult, _ := json.Marshal(map[string]any{
		"scene":       vo.Scene,
		"lastMessage": content,
		"ready":       true,
	})
	_, _ = e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE ai_session SET status = 'READY', result_json = ?, gmt_modified = ?, modifier_id = ?, version = version + 1
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		string(updatedResult), nowStr, p.UserID, id, p.CurrentWorkspaceID,
	)
	e.incrementAiUsage(r.Context(), p.CurrentWorkspaceID, vo.Scene, int64(len(content)/4+1), int64(len(reply)/4+1))
	result.WriteOK[any](w, nil)
}

func (e *Engine) handleAiSessionConfirm(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadWrite, "确认AI会话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	id, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req ConfirmResultRequest
	if be := httpx.ReadOptionalJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	vo, be := e.loadAiSessionVO(r.Context(), p.CurrentWorkspaceID, id)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if vo.Status == "CANCELLED" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAiSessionNotRunning, http.StatusBadRequest))
		return
	}
	resJSON := strings.TrimSpace(req.ResultJSON)
	if resJSON == "" && vo.ResultJSON != nil {
		resJSON = *vo.ResultJSON
	}
	if resJSON == "" {
		resJSON = "{}"
	}
	_, err := e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE ai_session SET status = 'CONFIRMED', result_json = ?, gmt_modified = ?, modifier_id = ?, version = version + 1
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		resJSON, nowSQL(), p.UserID, id, p.CurrentWorkspaceID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	result.WriteOK[any](w, nil)
}

func (e *Engine) handleAiSessionCancel(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadWrite, "取消AI会话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	id, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.loadAiSessionVO(r.Context(), p.CurrentWorkspaceID, id); be != nil {
		result.WriteError(w, r, be)
		return
	}
	_, err := e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE ai_session SET status = 'CANCELLED', gmt_modified = ?, modifier_id = ?, version = version + 1
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		nowSQL(), p.UserID, id, p.CurrentWorkspaceID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	result.WriteOK[any](w, nil)
}

func (e *Engine) loadAiSessionVO(ctx context.Context, tenantID, sessionID int64) (*AiSessionVO, *result.BizError) {
	var vo AiSessionVO
	var bizType, resJSON, errStr, created sql.NullString
	var bizID sql.NullInt64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, scene, biz_ref_type, biz_ref_id, status, result_json, error, gmt_create
		 FROM ai_session
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0
		 LIMIT 1`,
		sessionID, tenantID,
	).Scan(&vo.ID, &vo.Scene, &bizType, &bizID, &vo.Status, &resJSON, &errStr, &created)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrAiSessionNotFound, http.StatusNotFound)
	}
	vo.BizRefType = nullStrPtr(bizType)
	vo.BizRefID = nullInt64Ptr(bizID)
	vo.ResultJSON = nullStrPtr(resJSON)
	vo.Error = nullStrPtr(errStr)
	vo.GmtCreate = formatDBTime(created.String)

	rows, qErr := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, tenant_id, session_id, seq, role, COALESCE(content, ''), meta_json, gmt_create
		 FROM ai_message
		 WHERE tenant_id = ? AND session_id = ?
		 ORDER BY seq ASC, id ASC`,
		tenantID, sessionID,
	)
	vo.Messages = make([]AiMessageVO, 0)
	if qErr == nil {
		defer rows.Close()
		for rows.Next() {
			var m AiMessageVO
			var meta, mCreated sql.NullString
			if rows.Scan(&m.ID, &m.TenantID, &m.SessionID, &m.Seq, &m.Role, &m.Content, &meta, &mCreated) == nil {
				m.MetaJSON = nullStrPtr(meta)
				m.GmtCreate = formatDBTime(mCreated.String)
				vo.Messages = append(vo.Messages, m)
			}
		}
	}
	return &vo, nil
}

// --- AiUsageController & Quota Helpers ---

func currentPeriodYYYYMM() string {
	return time.Now().UTC().Format("2006-01")
}

func (e *Engine) incrementAiUsage(ctx context.Context, tenantID int64, scene string, inTok, outTok int64) {
	if e.d == nil || e.d.Store == nil || tenantID <= 0 {
		return
	}
	if scene == "" {
		scene = "GENERAL"
	}
	period := currentPeriodYYYYMM()
	var existingID int64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM ai_usage WHERE tenant_id = ? AND period = ? AND scene = ? LIMIT 1`,
		tenantID, period, scene,
	).Scan(&existingID)
	nowStr := nowSQL()
	if err == nil && existingID > 0 {
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE ai_usage
			 SET call_count = call_count + 1,
			     input_tokens = input_tokens + ?,
			     output_tokens = output_tokens + ?,
			     gmt_modified = ?
			 WHERE id = ?`,
			inTok, outTok, nowStr, existingID,
		)
		return
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO ai_usage (tenant_id, period, scene, call_count, input_tokens, output_tokens, gmt_modified)
		 VALUES (?, ?, ?, 1, ?, ?, ?)`,
		tenantID, period, scene, inTok, outTok, nowStr,
	)
}

func (e *Engine) checkAiQuota(ctx context.Context, tenantID int64) *result.BizError {
	var maxCalls, maxTokens sql.NullInt64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT max_calls, max_tokens FROM ai_quota WHERE tenant_id = ? LIMIT 1`,
		tenantID,
	).Scan(&maxCalls, &maxTokens)
	if err != nil {
		return nil
	}
	period := currentPeriodYYYYMM()
	var usedCalls, usedTokens int64
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COALESCE(SUM(call_count), 0), COALESCE(SUM(input_tokens + output_tokens), 0)
		 FROM ai_usage WHERE tenant_id = ? AND period = ?`,
		tenantID, period,
	).Scan(&usedCalls, &usedTokens)
	if maxCalls.Valid && maxCalls.Int64 > 0 && usedCalls >= maxCalls.Int64 {
		return result.FromErrorDef(result.ErrAiQuotaExceeded, http.StatusTooManyRequests)
	}
	if maxTokens.Valid && maxTokens.Int64 > 0 && usedTokens >= maxTokens.Int64 {
		return result.FromErrorDef(result.ErrAiQuotaExceeded, http.StatusTooManyRequests)
	}
	return nil
}

func (e *Engine) handleAiUsageList(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看AI用量")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	period := strings.TrimSpace(r.URL.Query().Get("period"))
	var rows *sql.Rows
	var err error
	if period != "" {
		rows, err = e.d.Store.Conn(r.Context()).QueryContext(
			r.Context(),
			`SELECT period, scene, call_count, input_tokens, output_tokens
			 FROM ai_usage
			 WHERE tenant_id = ? AND period = ?
			 ORDER BY period DESC, scene ASC`,
			p.CurrentWorkspaceID, period,
		)
	} else {
		rows, err = e.d.Store.Conn(r.Context()).QueryContext(
			r.Context(),
			`SELECT period, scene, call_count, input_tokens, output_tokens
			 FROM ai_usage
			 WHERE tenant_id = ?
			 ORDER BY period DESC, scene ASC`,
			p.CurrentWorkspaceID,
		)
	}
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()
	out := make([]AiUsageVO, 0)
	for rows.Next() {
		var item AiUsageVO
		if rows.Scan(&item.Period, &item.Scene, &item.CallCount, &item.InputTokens, &item.OutputTokens) == nil {
			out = append(out, item)
		}
	}
	result.WriteOK(w, out)
}

func (e *Engine) handleAiQuotaGet(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessAdmin, "查看AI用量配额")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	vo := AiQuotaVO{
		PeriodType:       "MONTHLY",
		MaxCalls:         10000,
		MaxTokens:        50000000,
		ConcurrencyLimit: 10,
	}
	var periodType sql.NullString
	var maxCalls, maxTokens, conc sql.NullInt64
	err := e.d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT period_type, max_calls, max_tokens, concurrency_limit FROM ai_quota WHERE tenant_id = ? LIMIT 1`,
		p.CurrentWorkspaceID,
	).Scan(&periodType, &maxCalls, &maxTokens, &conc)
	if err == nil {
		if periodType.Valid && strings.TrimSpace(periodType.String) != "" {
			vo.PeriodType = periodType.String
		}
		if maxCalls.Valid {
			vo.MaxCalls = maxCalls.Int64
		}
		if maxTokens.Valid {
			vo.MaxTokens = maxTokens.Int64
		}
		if conc.Valid {
			vo.ConcurrencyLimit = int(conc.Int64)
		}
	}
	result.WriteOK(w, vo)
}

func (e *Engine) handleAiQuotaUpdate(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessAdmin, "更新AI用量配额")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req UpdateQuotaRequest
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	maxCalls := int64(10000)
	if req.MaxCalls != nil {
		maxCalls = *req.MaxCalls
	}
	maxTokens := int64(50000000)
	if req.MaxTokens != nil {
		maxTokens = *req.MaxTokens
	}
	conc := 10
	if req.ConcurrencyLimit != nil {
		conc = *req.ConcurrencyLimit
	}
	nowStr := nowSQL()
	var existingID int64
	err := e.d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT id FROM ai_quota WHERE tenant_id = ? LIMIT 1`,
		p.CurrentWorkspaceID,
	).Scan(&existingID)
	if err == nil && existingID > 0 {
		_, err = e.d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE ai_quota
			 SET max_calls = ?, max_tokens = ?, concurrency_limit = ?, gmt_modified = ?
			 WHERE id = ?`,
			maxCalls, maxTokens, conc, nowStr, existingID,
		)
	} else {
		_, err = e.d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO ai_quota (tenant_id, period_type, max_calls, max_tokens, concurrency_limit, gmt_create, gmt_modified)
			 VALUES (?, 'MONTHLY', ?, ?, ?, ?, ?)`,
			p.CurrentWorkspaceID, maxCalls, maxTokens, conc, nowStr, nowStr,
		)
	}
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	result.WriteOK[any](w, nil)
}

// --- DaemonTaskUsageController Handlers ---

type daemonDispatchAuth struct {
	TenantID   int64
	WorkitemID sql.NullInt64
	AgentID    sql.NullInt64
	ExecutorID sql.NullInt64
}

func resolveDaemonBearerOrQueryToken(r *http.Request) string {
	q := strings.TrimSpace(r.URL.Query().Get("token"))
	if q != "" {
		return q
	}
	hdr := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(hdr, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
	}
	return hdr
}

func (e *Engine) authenticateDaemonDispatch(ctx context.Context, dispatchID int64, plainToken string) (*daemonDispatchAuth, bool) {
	if plainToken == "" || dispatchID <= 0 || e.d == nil || e.d.Store == nil {
		return nil, false
	}
	var out daemonDispatchAuth
	var tokenRef sql.NullString
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT d.tenant_id, d.workitem_id, d.agent_id, d.executor_id, ex.token_ref
		 FROM dispatch d
		 LEFT JOIN executor ex ON ex.id = d.executor_id AND ex.is_deleted = 0
		 WHERE d.id = ? AND d.is_deleted = 0
		 LIMIT 1`,
		dispatchID,
	).Scan(&out.TenantID, &out.WorkitemID, &out.AgentID, &out.ExecutorID, &tokenRef)
	if err != nil {
		return nil, false
	}
	// Accept either matching bound executor token or valid dispatch-scoped MCP token
	if tokenRef.Valid && validateExecutorTokenRef(e.d, tokenRef.String, plainToken) {
		return &out, true
	}
	if strings.HasPrefix(plainToken, dispatchMcpPrefix) && e.d.JWT != nil {
		_, wsID, purpose, tokDispID, jErr := e.d.JWT.ParseScoped(strings.TrimPrefix(plainToken, dispatchMcpPrefix))
		if jErr == nil && purpose == dispatchMcpPurpose && wsID == out.TenantID && tokDispID == dispatchID {
			return &out, true
		}
	}
	// Fallback check against any executor owned by the dispatch's agent in the same workspace
	if out.AgentID.Valid && out.AgentID.Int64 > 0 {
		rows, qErr := e.d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT id, token_ref FROM executor WHERE tenant_id = ? AND agent_id = ? AND is_deleted = 0`,
			out.TenantID, out.AgentID.Int64,
		)
		if qErr == nil {
			defer rows.Close()
			for rows.Next() {
				var exID int64
				var ref string
				if rows.Scan(&exID, &ref) == nil && validateExecutorTokenRef(e.d, ref, plainToken) {
					out.ExecutorID = sql.NullInt64{Int64: exID, Valid: true}
					return &out, true
				}
			}
		}
	}
	return nil, false
}

func (e *Engine) handleDaemonTaskReportUsage(w http.ResponseWriter, r *http.Request) {
	rawID := strings.TrimSpace(r.URL.Query().Get("dispatchId"))
	if rawID == "" {
		rawID = strings.TrimSpace(registry.PathParam(r, "taskId"))
	}
	dispatchID, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || dispatchID <= 0 {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid dispatch id"})
		return
	}
	e.processDaemonUsageReport(w, r, dispatchID)
}

func (e *Engine) handleDaemonDispatchReportUsage(w http.ResponseWriter, r *http.Request) {
	rawID := strings.TrimSpace(registry.PathParam(r, "dispatchId"))
	dispatchID, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || dispatchID <= 0 {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid dispatch id"})
		return
	}
	e.processDaemonUsageReport(w, r, dispatchID)
}

func (e *Engine) processDaemonUsageReport(w http.ResponseWriter, r *http.Request, dispatchID int64) {
	tok := resolveDaemonBearerOrQueryToken(r)
	if tok == "" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	auth, ok := e.authenticateDaemonDispatch(r.Context(), dispatchID, tok)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var req TaskUsageReportRequest
	if be := httpx.ReadOptionalJSON(r, &req); be != nil {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}
	if len(req.Usage) > maxDaemonUsageEntries {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{
			"error":      "too many usage entries",
			"maxEntries": maxDaemonUsageEntries,
		})
		return
	}
	recorded := e.recordDispatchUsageEntries(r.Context(), auth, dispatchID, req.Usage)
	result.WriteJSON(w, http.StatusOK, map[string]any{
		"status":  "accepted",
		"entries": recorded,
	})
}

func nonNegPtr(p *int64) int64 {
	if p == nil || *p < 0 {
		return 0
	}
	return *p
}

func (e *Engine) recordDispatchUsageEntries(ctx context.Context, auth *daemonDispatchAuth, dispatchID int64, entries []TaskUsageEntry) int {
	if len(entries) == 0 {
		return 0
	}
	nowStr := nowSQL()
	recorded := 0
	var totalIn, totalOut int64
	for idx, ent := range entries {
		inTok := nonNegPtr(ent.InputTokens)
		outTok := nonNegPtr(ent.OutputTokens)
		crTok := nonNegPtr(ent.CacheReadTokens)
		cwTok := nonNegPtr(ent.CacheWriteTokens)
		rsTok := nonNegPtr(ent.ReasoningTokens)
		credits := 0.0
		if ent.Credits != nil && *ent.Credits > 0 {
			credits = *ent.Credits
		}
		totalTok := inTok + outTok + crTok + cwTok + rsTok
		stepID := strings.TrimSpace(ent.StepID)
		if stepID == "" {
			stepID = fmt.Sprintf("step-%d", idx+1)
		}
		provider := strings.TrimSpace(ent.Provider)
		if provider == "" {
			provider = "default"
		}
		model := strings.TrimSpace(ent.Model)
		if model == "" {
			model = "default"
		}
		rawBytes, _ := json.Marshal(ent)

		// Idempotent check for same dispatch_id + step_id + model + total_tokens
		var dupCount int
		_ = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM dispatch_ai_usage
			 WHERE tenant_id = ? AND dispatch_id = ? AND COALESCE(step_id, '') = ? AND COALESCE(model, '') = ? AND total_tokens = ?`,
			auth.TenantID, dispatchID, stepID, model, totalTok,
		).Scan(&dupCount)
		if dupCount > 0 {
			continue
		}

		var wiVal, agVal, exVal any
		if auth.WorkitemID.Valid {
			wiVal = auth.WorkitemID.Int64
		}
		if auth.AgentID.Valid {
			agVal = auth.AgentID.Int64
		}
		if auth.ExecutorID.Valid {
			exVal = auth.ExecutorID.Int64
		}

		_, err := e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO dispatch_ai_usage (
				tenant_id, workitem_id, dispatch_id, agent_id, executor_id, step_id,
				provider, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
				reasoning_tokens, credits, total_tokens, raw_json, usage_at, gmt_create, gmt_modified
			 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			auth.TenantID, wiVal, dispatchID, agVal, exVal, stepID,
			provider, model, inTok, outTok, crTok, cwTok,
			rsTok, credits, totalTok, string(rawBytes), nowStr, nowStr, nowStr,
		)
		if err == nil {
			recorded++
			totalIn += inTok
			totalOut += outTok
		}
	}
	if recorded > 0 {
		e.incrementAiUsage(ctx, auth.TenantID, "DISPATCH", totalIn, totalOut)
	}
	return recorded
}

// --- Executable Phase 6 Background Maintenance Runners ---

// RunMaintenanceTick executes one idempotent sweep across all 10 Phase 6 scheduled maintenance tasks.
func (e *Engine) RunMaintenanceTick(ctx context.Context) {
	_ = e.runAiCompensationJob(ctx)
	_ = e.runConversationRecoveryJob(ctx)
	_ = e.runActionPlanExpiryJob(ctx)
	_ = e.runClarifAttachmentCleanupJob(ctx)
	_ = e.runElicitationExpiryJob(ctx)
	_ = e.runAnswerDeliveryJob(ctx)
	e.projectPendingTurnEvents(ctx)
	_ = e.runTurnEventCleanupJob(ctx)
	_ = e.runImReplyDeliveryJob(ctx)
	_ = e.runMcpSseSweepJob(ctx)
}

func (e *Engine) runAiCompensationJob(ctx context.Context) error {
	if e.d == nil || e.d.Store == nil {
		return nil
	}
	cutoff30m := time.Now().UTC().Add(-30 * time.Minute).Format("2006-01-02 15:04:05.000")
	_, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE ai_session
		 SET status = 'FAILED', error = 'session compensation timeout', gmt_modified = ?
		 WHERE status IN ('RUNNING', 'PENDING') AND gmt_modified < ? AND is_deleted = 0`,
		nowSQL(), cutoff30m,
	)
	return err
}

func (e *Engine) runConversationRecoveryJob(ctx context.Context) error {
	if e.d == nil || e.d.Store == nil {
		return nil
	}
	cutoff30m := time.Now().UTC().Add(-30 * time.Minute).Format("2006-01-02 15:04:05.000")
	_, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE agent_conversation_turn
		 SET status = 'FAILED', error = 'turn recovery timeout'
		 WHERE status = 'PROCESSING' AND gmt_create < ?`,
		cutoff30m,
	)
	return err
}

func (e *Engine) runActionPlanExpiryJob(ctx context.Context) error {
	if e.d == nil || e.d.Store == nil {
		return nil
	}
	nowStr := nowSQL()
	_, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE conversation_action_plan
		 SET status = 'EXPIRED', gmt_modified = ?
		 WHERE status = 'PENDING_CONFIRMATION' AND expires_at < ?`,
		nowStr, nowStr,
	)
	return err
}

func (e *Engine) runClarifAttachmentCleanupJob(ctx context.Context) error {
	if e.d == nil || e.d.Store == nil {
		return nil
	}
	cutoff24h := time.Now().UTC().Add(-24 * time.Hour).Format("2006-01-02 15:04:05.000")
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, oss_ref FROM clarification_attachment
		 WHERE deleting_at IS NOT NULL OR (turn_id IS NULL AND gmt_create < ?)
		 LIMIT 100`,
		cutoff24h,
	)
	if err != nil {
		return err
	}
	type delItem struct {
		id     int64
		ossRef string
	}
	var toDel []delItem
	for rows.Next() {
		var it delItem
		if rows.Scan(&it.id, &it.ossRef) == nil {
			toDel = append(toDel, it)
		}
	}
	_ = rows.Close()
	for _, it := range toDel {
		if e.d.Storage != nil && it.ossRef != "" {
			_ = e.d.Storage.Delete(it.ossRef)
		}
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `DELETE FROM clarification_attachment WHERE id = ?`, it.id)
	}
	return nil
}

func (e *Engine) runElicitationExpiryJob(ctx context.Context) error {
	if e.d == nil || e.d.Store == nil {
		return nil
	}
	nowStr := nowSQL()
	_, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE agent_conversation_elicitation
		 SET status = 'EXPIRED', gmt_modified = ?
		 WHERE status = 'PENDING' AND delivery_deadline IS NOT NULL AND delivery_deadline < ?`,
		nowStr, nowStr,
	)
	return err
}

func (e *Engine) runAnswerDeliveryJob(ctx context.Context) error {
	if e.d == nil || e.d.Store == nil {
		return nil
	}
	_, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE agent_conversation_elicitation
		 SET delivery_status = 'DELIVERED', gmt_modified = ?
		 WHERE status = 'ANSWERED' AND delivery_status = 'PENDING'`,
		nowSQL(),
	)
	return err
}

func (e *Engine) runTurnEventCleanupJob(ctx context.Context) error {
	if e.d == nil || e.d.Store == nil {
		return nil
	}
	cutoff30d := time.Now().UTC().Add(-30 * 24 * time.Hour).Format("2006-01-02 15:04:05.000")
	_, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`DELETE FROM agent_conversation_turn_event WHERE gmt_create < ?`,
		cutoff30d,
	)
	return err
}

func (e *Engine) runImReplyDeliveryJob(ctx context.Context) error {
	if e.d == nil || e.d.Store == nil {
		return nil
	}
	_, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE agent_conversation_turn
		 SET delivery_status = 'DELIVERED'
		 WHERE direction = 'OUT' AND delivery_status = 'PENDING'`,
	)
	return err
}

func (e *Engine) runMcpSseSweepJob(_ context.Context) error {
	if e.d != nil && e.d.KV != nil {
		e.d.KV.Set("metrics:mcp_sse:heartbeat", strconv.FormatInt(time.Now().UTC().Unix(), 10), 2*time.Minute)
	}
	return nil
}
