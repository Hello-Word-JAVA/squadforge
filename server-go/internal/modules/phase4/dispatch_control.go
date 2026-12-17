package phase4

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

var (
	guidanceKeyRe   = regexp.MustCompile(`^[a-zA-Z0-9-]{1,64}$`)
	requestKeyRe    = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,191}$`)
	hex64Re         = regexp.MustCompile(`^[0-9a-f]{64}$`)
	diagnosticArtRe = regexp.MustCompile(`^(?:artifacts/output/)?observability/runtime/hooks/receipts/[a-f0-9]{64}\.json$`)
)

// --- Dispatch Routes Registration (20 routes here + 8 RuntimeTrace + 2 DebugLog = 30 total) ---

func (e *Engine) registerDispatchRoutes(reg *registry.Registry) {
	// DispatchController (2)
	route(reg, "dispatch.DispatchController.list:GET:/api/dispatches", http.MethodGet, "/api/dispatches", e.handleDispatchList)
	route(reg, "dispatch.DispatchController.get:GET:/api/dispatches/{id}", http.MethodGet, "/api/dispatches/{id}", e.handleDispatchGet)

	// DaemonCheckpointController (2)
	route(reg, "dispatch.DaemonCheckpointController.upload:POST:/api/daemon/dispatches/{dispatchId}/checkpoint", http.MethodPost, "/api/daemon/dispatches/{dispatchId}/checkpoint", e.handleDaemonCheckpointUpload)
	route(reg, "dispatch.DaemonCheckpointController.refreshDownloadUrl:POST:/api/daemon/dispatches/{dispatchId}/checkpoint-url", http.MethodPost, "/api/daemon/dispatches/{dispatchId}/checkpoint-url", e.handleDaemonCheckpointRefreshURL)

	// DaemonRecoveryClaimController (1)
	route(reg, "dispatch.DaemonRecoveryClaimController.claim:POST:/api/daemon/dispatches/{dispatchId}/recovery-claim", http.MethodPost, "/api/daemon/dispatches/{dispatchId}/recovery-claim", e.handleDaemonRecoveryClaim)

	// DaemonDispatchRequestController (3)
	route(reg, "dispatch.DaemonDispatchRequestController.create:POST:/api/daemon/dispatches/{dispatchId}/requests", http.MethodPost, "/api/daemon/dispatches/{dispatchId}/requests", e.handleDaemonDispatchRequestCreate)
	route(reg, "dispatch.DaemonDispatchRequestController.get:GET:/api/daemon/dispatches/{dispatchId}/requests/{id}", http.MethodGet, "/api/daemon/dispatches/{dispatchId}/requests/{id}", e.handleDaemonDispatchRequestGet)
	route(reg, "dispatch.DaemonDispatchRequestController.cancel:POST:/api/daemon/dispatches/{dispatchId}/requests/{id}/cancel", http.MethodPost, "/api/daemon/dispatches/{dispatchId}/requests/{id}/cancel", e.handleDaemonDispatchRequestCancel)

	// DispatchRequestController (2)
	route(reg, "dispatch.DispatchRequestController.list:GET:/api/workitems/{workitemId}/dispatch-requests", http.MethodGet, "/api/workitems/{workitemId}/dispatch-requests", e.handleDispatchRequestList)
	route(reg, "dispatch.DispatchRequestController.reply:POST:/api/workitems/{workitemId}/dispatch-requests/{id}/reply", http.MethodPost, "/api/workitems/{workitemId}/dispatch-requests/{id}/reply", e.handleDispatchRequestReply)

	// DispatchRecoveryController (5)
	route(reg, "dispatch.DispatchRecoveryController.restartLatest:POST:/api/workitems/{workitemId}/dispatches/{dispatchId}/restart-latest", http.MethodPost, "/api/workitems/{workitemId}/dispatches/{dispatchId}/restart-latest", e.handleDispatchRestartLatest)
	route(reg, "dispatch.DispatchRecoveryController.recovery:GET:/api/workitems/{workitemId}/recovery", http.MethodGet, "/api/workitems/{workitemId}/recovery", e.handleWorkitemRecoveryState)
	route(reg, "dispatch.DispatchRecoveryController.control:POST:/api/workitems/{workitemId}/recovery", http.MethodPost, "/api/workitems/{workitemId}/recovery", e.handleWorkitemRecoveryControl)
	route(reg, "dispatch.DispatchRecoveryController.pauseDispatch:POST:/api/workitems/{workitemId}/dispatches/{dispatchId}/pause", http.MethodPost, "/api/workitems/{workitemId}/dispatches/{dispatchId}/pause", e.handleDispatchPause)
	route(reg, "dispatch.DispatchRecoveryController.continueDispatch:POST:/api/workitems/{workitemId}/dispatches/{dispatchId}/continue", http.MethodPost, "/api/workitems/{workitemId}/dispatches/{dispatchId}/continue", e.handleDispatchContinue)

	// DispatchGuidanceController (2)
	route(reg, "dispatch.DispatchGuidanceController.list:GET:/api/dispatches/{dispatchId}/guidance", http.MethodGet, "/api/dispatches/{dispatchId}/guidance", e.handleDispatchGuidanceList)
	route(reg, "dispatch.DispatchGuidanceController.create:POST:/api/dispatches/{dispatchId}/guidance", http.MethodPost, "/api/dispatches/{dispatchId}/guidance", e.handleDispatchGuidanceCreate)

	// DispatchDiagnosticController (3)
	route(reg, "dispatch.DispatchDiagnosticController.list:GET:/api/dispatches/{dispatchId}/diagnostics", http.MethodGet, "/api/dispatches/{dispatchId}/diagnostics", e.handleDispatchDiagnosticsList)
	route(reg, "dispatch.DispatchDiagnosticController.read:GET:/api/dispatches/{dispatchId}/diagnostics/{artifactId}", http.MethodGet, "/api/dispatches/{dispatchId}/diagnostics/{artifactId}", e.handleDispatchDiagnosticsRead)
	route(reg, "dispatch.DispatchDiagnosticController.download:GET:/api/dispatches/{dispatchId}/diagnostics/{artifactId}/download", http.MethodGet, "/api/dispatches/{dispatchId}/diagnostics/{artifactId}/download", e.handleDispatchDiagnosticsDownload)
}

// --- Daemon Dispatch Token Authentication ---

type daemonAuthStatus int

const (
	daemonAuthOK daemonAuthStatus = iota
	daemonAuthDispatchNotFound
	daemonAuthTokenInvalid
)

func (e *Engine) authenticateDaemonDispatchDetailed(ctx context.Context, dispatchID int64, plainToken string) (daemonAuthStatus, *dispatchRow) {
	if e.d == nil || e.d.Store == nil || dispatchID <= 0 {
		return daemonAuthDispatchNotFound, nil
	}
	d, err := e.loadDispatchByID(ctx, dispatchID)
	if err != nil || d == nil {
		return daemonAuthDispatchNotFound, nil
	}
	if !d.ExecutorID.Valid || d.ExecutorID.Int64 <= 0 || strings.TrimSpace(plainToken) == "" {
		return daemonAuthTokenInvalid, d
	}
	if _, ok := e.authenticateExecutor(ctx, d.ExecutorID.Int64, strings.TrimSpace(plainToken)); !ok {
		return daemonAuthTokenInvalid, d
	}
	return daemonAuthOK, d
}

func (e *Engine) authenticateDaemonBearer(r *http.Request, dispatchID int64) (*dispatchRow, *result.BizError) {
	authHeader := r.Header.Get("Authorization")
	if !strings.HasPrefix(authHeader, "Bearer ") {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	tok := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
	st, d := e.authenticateDaemonDispatchDetailed(r.Context(), dispatchID, tok)
	if st != daemonAuthOK || d == nil {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	return d, nil
}

// --- Checkpoints (DaemonCheckpointController + Resume Descriptor) ---

func (e *Engine) handleDaemonCheckpointUpload(w http.ResponseWriter, r *http.Request) {
	dispatchID, bizErr := httpx.PathInt64(r, "dispatchId")
	if bizErr != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if err := r.ParseMultipartForm(52 * 1024 * 1024); err != nil {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid checkpoint"})
		return
	}
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if token == "" {
		token = strings.TrimSpace(r.FormValue("token"))
	}
	st, d := e.authenticateDaemonDispatchDetailed(r.Context(), dispatchID, token)
	if st != daemonAuthOK || d == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	seqStr := strings.TrimSpace(r.URL.Query().Get("checkpointSeq"))
	if seqStr == "" {
		seqStr = strings.TrimSpace(r.FormValue("checkpointSeq"))
	}
	checkpointSeq, err := strconv.ParseInt(seqStr, 10, 64)
	if err != nil || checkpointSeq <= 0 {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid checkpoint"})
		return
	}
	purpose := strings.TrimSpace(r.FormValue("purpose"))
	if purpose == "" {
		purpose = strings.TrimSpace(r.URL.Query().Get("purpose"))
	}
	resultID := strings.TrimSpace(r.FormValue("resultId"))
	if resultID == "" {
		resultID = strings.TrimSpace(r.URL.Query().Get("resultId"))
	}
	completion := purpose == "COMPLETION"
	if (purpose != "" && !completion && purpose != "RECOVERY") ||
		(completion && len(resultID) != 36) ||
		(!completion && resultID != "") {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid completion identity"})
		return
	}

	file, _, err := r.FormFile("checkpoint")
	if err != nil {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid checkpoint"})
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 50*1024*1024+1))
	if err != nil || len(data) == 0 || len(data) > 50*1024*1024 {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid checkpoint"})
		return
	}

	sum := sha256.Sum256(data)
	shaHex := hex.EncodeToString(sum[:])

	// Check existing checkpoint sequence for idempotency / conflict
	var existingSha string
	var existingSize int64
	var existingResID sql.NullString
	qErr := e.d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT sha256, size_bytes, completion_result_id FROM dispatch_recovery_checkpoint WHERE tenant_id = ? AND dispatch_id = ? AND checkpoint_seq = ? LIMIT 1`,
		d.TenantID, d.ID, checkpointSeq,
	).Scan(&existingSha, &existingSize, &existingResID)
	if qErr == nil {
		if !strings.EqualFold(existingSha, shaHex) {
			result.WriteJSON(w, http.StatusConflict, map[string]any{"error": "checkpoint identity conflict"})
			return
		}
		if completion {
			if existingResID.Valid && existingResID.String != resultID {
				result.WriteJSON(w, http.StatusConflict, map[string]any{"error": "checkpoint identity conflict"})
				return
			}
			_, _ = e.d.Store.Conn(r.Context()).ExecContext(
				r.Context(),
				`UPDATE dispatch_recovery_checkpoint SET completion_result_id = ? WHERE tenant_id = ? AND dispatch_id = ? AND checkpoint_seq = ?`,
				resultID, d.TenantID, d.ID, checkpointSeq,
			)
			result.WriteJSON(w, http.StatusOK, map[string]any{
				"checkpointSeq": checkpointSeq,
				"sha256":        "sha256:" + existingSha,
				"sizeBytes":     existingSize,
				"purpose":       "COMPLETION",
				"resultId":      resultID,
			})
			return
		}
		result.WriteJSON(w, http.StatusOK, map[string]any{
			"checkpointSeq": checkpointSeq,
			"sha256":        "sha256:" + existingSha,
			"sizeBytes":     existingSize,
		})
		return
	}

	bucket := e.d.Config.ArtifactBucket
	if strings.TrimSpace(bucket) == "" {
		bucket = "autowonder-local"
	}
	key := fmt.Sprintf("t/%d/workitem/%d/recovery/dispatch/%d/checkpoint-%d-%s.tar.gz", d.TenantID, d.WorkitemID, d.ID, checkpointSeq, shaHex)
	stored, pErr := e.d.Storage.Put(bucket, key, data)
	if pErr != nil {
		result.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "checkpoint upload temporarily unavailable"})
		return
	}

	provider := optFormVal(r, "provider", 32)
	provSess := optFormVal(r, "providerSessionId", 256)
	rtID := optFormVal(r, "runtimeId", 128)
	activeStep := optFormVal(r, "activeStepId", 128)
	var compResPtr *string
	if completion {
		compResPtr = &resultID
	}

	_, iErr := e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO dispatch_recovery_checkpoint (
			tenant_id, workitem_id, dispatch_id, agent_id, checkpoint_seq,
			provider, provider_session_id, runtime_id, executor_id, active_step_id,
			oss_ref, sha256, size_bytes, gmt_create, completion_result_id, gc_pending
		 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
		d.TenantID, d.WorkitemID, d.ID, d.AgentID, checkpointSeq,
		provider, provSess, rtID, nullInt64Ptr(d.ExecutorID), activeStep,
		stored.OssRef, shaHex, stored.Size, nowDBString(), compResPtr,
	)
	if iErr != nil {
		result.WriteJSON(w, http.StatusConflict, map[string]any{"error": "checkpoint identity conflict"})
		return
	}
	if completion {
		result.WriteJSON(w, http.StatusOK, map[string]any{
			"checkpointSeq": checkpointSeq,
			"sha256":        "sha256:" + shaHex,
			"sizeBytes":     stored.Size,
			"purpose":       "COMPLETION",
			"resultId":      resultID,
		})
		return
	}
	result.WriteJSON(w, http.StatusOK, map[string]any{
		"checkpointSeq": checkpointSeq,
		"sha256":        "sha256:" + shaHex,
		"sizeBytes":     stored.Size,
	})
}

func optFormVal(r *http.Request, name string, maxLen int) *string {
	v := strings.TrimSpace(r.URL.Query().Get(name))
	if v == "" {
		v = strings.TrimSpace(r.FormValue(name))
	}
	if v == "" {
		return nil
	}
	v = truncateRunes(v, maxLen)
	return &v
}

func (e *Engine) handleDaemonCheckpointRefreshURL(w http.ResponseWriter, r *http.Request) {
	dispatchID, bizErr := httpx.PathInt64(r, "dispatchId")
	if bizErr != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	st, d := e.authenticateDaemonDispatchDetailed(r.Context(), dispatchID, token)
	if st != daemonAuthOK || d == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	seq, err := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("checkpointSeq")), 10, 64)
	if err != nil || seq <= 0 {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"code": "daemon.checkpoint.url.invalid_request", "error": "invalid checkpoint identity"})
		return
	}
	if !isPauseableDispatchStatus(d.Status) {
		result.WriteJSON(w, http.StatusConflict, map[string]any{"code": "daemon.checkpoint.url.not_refreshable", "error": "checkpoint URL is not refreshable"})
		return
	}
	if !d.ResumeFromDispatchID.Valid || d.ResumeFromDispatchID.Int64 <= 0 {
		result.WriteJSON(w, http.StatusForbidden, map[string]any{"code": "daemon.checkpoint.url.not_restorable", "error": "checkpoint is not a restore candidate"})
		return
	}
	var ossRef, shaHex string
	qErr := e.d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT oss_ref, sha256 FROM dispatch_recovery_checkpoint WHERE tenant_id = ? AND dispatch_id = ? AND checkpoint_seq = ? AND gc_pending = 0 LIMIT 1`,
		d.TenantID, d.ResumeFromDispatchID.Int64, seq,
	).Scan(&ossRef, &shaHex)
	if qErr != nil {
		result.WriteJSON(w, http.StatusNotFound, map[string]any{"code": "daemon.checkpoint.url.not_found", "error": "checkpoint not found"})
		return
	}
	if _, gErr := e.d.Storage.Get(ossRef); gErr != nil {
		result.WriteJSON(w, http.StatusGone, map[string]any{"code": "daemon.checkpoint.url.object_missing", "error": "checkpoint object not found"})
		return
	}
	dlURL, pErr := e.d.Storage.PresignGet(ossRef, 600)
	if pErr != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	result.WriteJSON(w, http.StatusOK, map[string]any{
		"checkpointSeq":    seq,
		"downloadUrl":      dlURL,
		"expiresAt":        time.Now().UTC().Add(600 * time.Second).Format(time.RFC3339),
		"expiresInSeconds": 600,
		"sha256":           "sha256:" + shaHex,
	})
}

func (e *Engine) attachResumeDescriptor(ctx context.Context, d *dispatchRow, frame map[string]any) {
	srcID := d.ResumeFromDispatchID.Int64
	mode := d.ResumeMode.String
	if mode == "CANONICAL_INTERACTION" {
		frame["resumeMode"] = "SIDE_INTERACTION"
		frame["resumeSessionBehavior"] = "CANONICAL"
	} else {
		frame["resumeMode"] = mode
		if mode == "SIDE_INTERACTION" {
			frame["resumeSessionBehavior"] = "FORK"
		}
	}
	frame["resumeFromDispatchId"] = srcID

	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT checkpoint_seq, provider, provider_session_id, oss_ref, sha256
		 FROM dispatch_recovery_checkpoint
		 WHERE tenant_id = ? AND dispatch_id = ? AND gc_pending = 0
		 ORDER BY checkpoint_seq DESC LIMIT 2`,
		d.TenantID, srcID,
	)
	if err != nil {
		return
	}
	defer rows.Close()

	var candidates []map[string]any
	first := true
	for rows.Next() {
		var seq int64
		var prov, sessID sql.NullString
		var ossRef, shaHex string
		if rows.Scan(&seq, &prov, &sessID, &ossRef, &shaHex) != nil {
			continue
		}
		dlURL, pErr := e.d.Storage.PresignGet(ossRef, 600)
		if pErr != nil {
			continue
		}
		if first {
			first = false
			if prov.Valid {
				frame["resumeProvider"] = prov.String
			}
			if sessID.Valid && mode != "DEGRADED_CONTINUOUS" {
				frame["resumeSessionId"] = sessID.String
			}
			frame["resumeCheckpointUrl"] = dlURL
			frame["resumeCheckpointSha256"] = "sha256:" + shaHex
			frame["resumeCheckpointSeq"] = seq
		}
		candidates = append(candidates, map[string]any{
			"downloadUrl":   dlURL,
			"sha256":        "sha256:" + shaHex,
			"checkpointSeq": seq,
		})
	}
	if len(candidates) > 0 {
		frame["resumeCheckpointCandidates"] = candidates
	}
}

func (e *Engine) matchesCheckpointReceipt(ctx context.Context, tenantID, dispatchID, seq int64, shaRaw string) bool {
	if seq <= 0 || strings.TrimSpace(shaRaw) == "" {
		return false
	}
	clean := strings.TrimSpace(shaRaw)
	if strings.HasPrefix(strings.ToLower(clean), "sha256:") {
		clean = clean[7:]
	}
	var storedSha string
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT sha256 FROM dispatch_recovery_checkpoint WHERE tenant_id = ? AND dispatch_id = ? AND checkpoint_seq = ? AND gc_pending = 0 LIMIT 1`,
		tenantID, dispatchID, seq,
	).Scan(&storedSha)
	return err == nil && strings.EqualFold(storedSha, clean)
}

// --- DaemonRecoveryClaimController ---

func (e *Engine) handleDaemonRecoveryClaim(w http.ResponseWriter, r *http.Request) {
	dispatchID, bizErr := httpx.PathInt64(r, "dispatchId")
	if bizErr != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	st, d := e.authenticateDaemonDispatchDetailed(r.Context(), dispatchID, token)
	if st != daemonAuthOK || d == nil || d.Status == statusCanceled || e.isFenced(r.Context(), d) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if !isPauseableDispatchStatus(d.Status) || !d.ExecutorID.Valid {
		result.WriteJSON(w, http.StatusConflict, map[string]any{
			"allowed": false,
			"error":   "dispatch is no longer recoverable",
		})
		return
	}
	_, _ = e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE dispatch SET gmt_modified = ? WHERE id = ? AND tenant_id = ? AND executor_id = ?`,
		nowDBString(), d.ID, d.TenantID, d.ExecutorID.Int64,
	)
	envVars, err := e.resolveAgentEnvironmentVariables(r.Context(), d.TenantID, nullInt64Ptr(d.AgentVersionID))
	if err != nil {
		w.WriteHeader(http.StatusConflict)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	result.WriteJSON(w, http.StatusOK, map[string]any{
		"allowed":              true,
		"status":               d.Status,
		"environmentVariables": envVars,
	})
}

// --- Dispatch Requests (INPUT / APPROVAL) ---

type daemonCreateRequestInput struct {
	Kind           string         `json:"kind"`
	Key            string         `json:"key"`
	StepID         string         `json:"stepId"`
	StepAttempt    int            `json:"stepAttempt"`
	Message        string         `json:"message"`
	Schema         map[string]any `json:"schema"`
	Context        map[string]any `json:"context"`
	TimeoutSeconds int            `json:"timeoutSeconds"`
}

func (e *Engine) handleDaemonDispatchRequestCreate(w http.ResponseWriter, r *http.Request) {
	dispatchID, bizErr := httpx.PathInt64(r, "dispatchId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	d, bizErr := e.authenticateDaemonBearer(r, dispatchID)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if d.SourceType != sourceTypeWorkitem || (d.Status != statusAcked && d.Status != statusRunning) || e.isFenced(r.Context(), d) {
		result.WriteError(w, r, result.NewKeyedError(result.ErrConflict.Code, "dispatch_request.dispatch_inactive", nil, "执行已结束或正在暂停", http.StatusConflict, nil))
		return
	}
	var in daemonCreateRequestInput
	if bizErr := httpx.ReadJSON(r, &in); bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if (in.Kind != "INPUT" && in.Kind != "APPROVAL") ||
		!requestKeyRe.MatchString(in.Key) ||
		strings.TrimSpace(in.Message) == "" || len(in.Message) > 1024 ||
		in.StepAttempt < 1 || strings.TrimSpace(in.StepID) == "" {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "dispatch_request.invalid_request", nil, "请求参数不合法", http.StatusBadRequest, nil))
		return
	}

	stepName := ""
	var gatePolicy map[string]any
	if stepIDNum, pErr := strconv.ParseInt(strings.TrimSpace(in.StepID), 10, 64); pErr == nil && stepIDNum > 0 {
		var gpRaw sql.NullString
		_ = e.d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT name, gate_policy_json FROM sdlc_step WHERE id = ? AND tenant_id = ? AND is_deleted = 0 LIMIT 1`,
			stepIDNum, d.TenantID,
		).Scan(&stepName, &gpRaw)
		if gpRaw.Valid && strings.TrimSpace(gpRaw.String) != "" {
			_ = json.Unmarshal([]byte(gpRaw.String), &gatePolicy)
		}
	}

	if in.Kind == "APPROVAL" {
		fp := ""
		if in.Context != nil {
			fp, _ = in.Context["fingerprint"].(string)
		}
		if gatePolicy != nil {
			if reqFlag, ok := gatePolicy["humanApprovalRequired"].(bool); ok && !reqFlag {
				result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "dispatch_request.approval_not_configured", nil, "步骤未配置人工确认", http.StatusBadRequest, nil))
				return
			}
		}
		if fp != "" && !hex64Re.MatchString(fp) {
			result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "dispatch_request.approval_not_configured", nil, "产物指纹不合法", http.StatusBadRequest, nil))
			return
		}
	} else if in.Kind == "INPUT" {
		if in.Schema == nil || in.Schema["type"] != "object" {
			result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "dispatch_request.schema_required", nil, "问题必须提供包含字段的 object 类型表单 schema", http.StatusBadRequest, nil))
			return
		}
		props, _ := in.Schema["properties"].(map[string]any)
		if len(props) == 0 {
			result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "dispatch_request.schema_required", nil, "问题必须提供包含字段的 object 类型表单 schema", http.StatusBadRequest, nil))
			return
		}
	}

	timeout := in.TimeoutSeconds
	if timeout == 0 {
		timeout = 1800
	}
	if timeout < 1 || timeout > 1800 {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "dispatch_request.timeout_out_of_range", nil, "等待超时超出允许范围", http.StatusBadRequest, nil))
		return
	}

	if existing, err := e.loadDispatchRequestByKey(r.Context(), d.TenantID, dispatchID, in.Key); err == nil && existing != nil {
		result.WriteJSON(w, http.StatusOK, existing)
		return
	}

	bodyMap := map[string]any{
		"kind":           in.Kind,
		"key":            in.Key,
		"stepId":         in.StepID,
		"stepAttempt":    in.StepAttempt,
		"message":        in.Message,
		"schema":         in.Schema,
		"context":        in.Context,
		"timeoutSeconds": timeout,
		"stepName":       stepName,
	}
	if in.Kind == "APPROVAL" {
		approvers := e.resolveWorkspaceApprovers(r.Context(), d.TenantID, d.WorkitemID)
		bodyMap["approvers"] = approvers
	}
	var expPtr *string
	if in.Kind == "INPUT" {
		exp := timeToDBString(time.Now().UTC().Add(time.Duration(timeout) * time.Second))
		expPtr = &exp
	}
	now := nowDBString()
	_, iErr := e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO dispatch_request (tenant_id, dispatch_id, kind, request_key, body_json, status, expires_at, suspend_requested, gmt_create, gmt_modified)
		 VALUES (?, ?, ?, ?, ?, 'PENDING', ?, 0, ?, ?)`,
		d.TenantID, dispatchID, in.Kind, in.Key, mustJSON(bodyMap), expPtr, now, now,
	)
	if iErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}
	created, _ := e.loadDispatchRequestByKey(r.Context(), d.TenantID, dispatchID, in.Key)
	if e.realtime != nil {
		e.realtime.BroadcastRealtime(d.TenantID, fmt.Sprintf("workitem:%d", d.WorkitemID), map[string]any{
			"type":       "dispatch.request.created",
			"workitemId": d.WorkitemID,
			"dispatchId": dispatchID,
			"request":    created,
		})
	}
	result.WriteJSON(w, http.StatusOK, created)
}

func (e *Engine) resolveWorkspaceApprovers(ctx context.Context, tenantID, workitemID int64) []map[string]any {
	var out []map[string]any
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT u.id, COALESCE(u.nickname, u.username)
		 FROM org_member om
		 JOIN user u ON u.id = om.user_id AND u.is_deleted = 0
		 WHERE om.tenant_id = ? AND om.is_deleted = 0 AND om.status = 0 AND om.access_level IN ('OWNER','ADMIN','MEMBER','DEVELOPER','READ_WRITE')
		 ORDER BY om.id ASC`,
		tenantID,
	)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var uid int64
			var name string
			if rows.Scan(&uid, &name) == nil {
				out = append(out, map[string]any{"userId": uid, "name": name})
			}
		}
	}
	if len(out) == 0 {
		var creatorID sql.NullInt64
		_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT creator_id FROM workitem WHERE id = ? LIMIT 1`, workitemID).Scan(&creatorID)
		if creatorID.Valid && creatorID.Int64 > 0 {
			out = append(out, map[string]any{"userId": creatorID.Int64, "name": fmt.Sprintf("用户 %d", creatorID.Int64)})
		}
	}
	return out
}

func (e *Engine) loadDispatchRequestByKey(ctx context.Context, tenantID, dispatchID int64, key string) (map[string]any, error) {
	row := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, dispatch_id, kind, request_key, body_json, status, answer_json, actor_id, expires_at, suspend_requested, resume_dispatch_id, gmt_modified
		 FROM dispatch_request WHERE tenant_id = ? AND dispatch_id = ? AND request_key = ? LIMIT 1`,
		tenantID, dispatchID, key,
	)
	return scanDispatchRequestMap(row)
}

func (e *Engine) loadDispatchRequestByID(ctx context.Context, tenantID, dispatchID, id int64) (map[string]any, error) {
	row := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, dispatch_id, kind, request_key, body_json, status, answer_json, actor_id, expires_at, suspend_requested, resume_dispatch_id, gmt_modified
		 FROM dispatch_request WHERE tenant_id = ? AND dispatch_id = ? AND id = ? LIMIT 1`,
		tenantID, dispatchID, id,
	)
	return scanDispatchRequestMap(row)
}

func scanDispatchRequestMap(scanner interface{ Scan(dest ...any) error }) (map[string]any, error) {
	var id, dID int64
	var kind, reqKey, bodyStr, status string
	var ansStr, expStr, gmtMod sql.NullString
	var actorID, resumeID sql.NullInt64
	var suspend int
	if err := scanner.Scan(&id, &dID, &kind, &reqKey, &bodyStr, &status, &ansStr, &actorID, &expStr, &suspend, &resumeID, &gmtMod); err != nil {
		return nil, err
	}
	var bodyObj any
	_ = json.Unmarshal([]byte(bodyStr), &bodyObj)
	var ansObj any
	if ansStr.Valid && ansStr.String != "" {
		_ = json.Unmarshal([]byte(ansStr.String), &ansObj)
	}
	var answeredAt *string
	if status == "RESOLVED" {
		answeredAt = nullTimeISO(gmtMod)
	}
	return map[string]any{
		"id":               id,
		"dispatchId":       dID,
		"kind":             kind,
		"key":              reqKey,
		"body":             bodyObj,
		"status":           status,
		"answer":           ansObj,
		"actorId":          nullInt64Ptr(actorID),
		"expiresAt":        nullTimeISO(expStr),
		"suspendRequested": suspend == 1,
		"resumeDispatchId": nullInt64Ptr(resumeID),
		"answeredAt":       answeredAt,
	}, nil
}

func (e *Engine) handleDaemonDispatchRequestGet(w http.ResponseWriter, r *http.Request) {
	dispatchID, bizErr := httpx.PathInt64(r, "dispatchId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	d, bizErr := e.authenticateDaemonBearer(r, dispatchID)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	reqMap, err := e.loadDispatchRequestByID(r.Context(), d.TenantID, dispatchID, id)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusNotFound))
		return
	}
	if reqMap["status"] == "PENDING" {
		newSt := ""
		if (d.Status != statusAcked && d.Status != statusRunning) || e.isFenced(r.Context(), d) {
			newSt = "CANCELED"
		} else if expISO, ok := reqMap["expiresAt"].(*string); ok && expISO != nil {
			if expT, pOK := parseDBTime(*expISO); pOK && !expT.After(time.Now().UTC()) {
				newSt = "EXPIRED"
			}
		}
		if newSt != "" {
			_, _ = e.d.Store.Conn(r.Context()).ExecContext(
				r.Context(),
				`UPDATE dispatch_request SET status = ?, gmt_modified = ? WHERE id = ? AND status = 'PENDING'`,
				newSt, nowDBString(), id,
			)
			reqMap, _ = e.loadDispatchRequestByID(r.Context(), d.TenantID, dispatchID, id)
		}
	}
	result.WriteJSON(w, http.StatusOK, reqMap)
}

func (e *Engine) handleDaemonDispatchRequestCancel(w http.ResponseWriter, r *http.Request) {
	dispatchID, bizErr := httpx.PathInt64(r, "dispatchId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	d, bizErr := e.authenticateDaemonBearer(r, dispatchID)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if _, err := e.loadDispatchRequestByID(r.Context(), d.TenantID, dispatchID, id); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusNotFound))
		return
	}
	_, _ = e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE dispatch_request SET status = 'CANCELED', gmt_modified = ? WHERE tenant_id = ? AND dispatch_id = ? AND id = ? AND resume_dispatch_id IS NULL AND status = 'PENDING'`,
		nowDBString(), d.TenantID, dispatchID, id,
	)
	result.WriteJSON(w, http.StatusOK, map[string]any{"status": "CANCELED"})
}

func (e *Engine) handleDispatchRequestList(w http.ResponseWriter, r *http.Request) {
	p, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看执行等待")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	workitemID, bizErr := httpx.PathInt64(r, "workitemId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	rows, err := e.d.Store.Conn(r.Context()).QueryContext(
		r.Context(),
		`SELECT r.id, r.dispatch_id, r.kind, r.request_key, r.body_json, r.status, r.answer_json, r.actor_id, r.expires_at, r.suspend_requested, r.resume_dispatch_id, r.gmt_modified
		 FROM dispatch_request r
		 JOIN dispatch d ON d.id = r.dispatch_id AND d.tenant_id = r.tenant_id
		 WHERE r.tenant_id = ? AND d.workitem_id = ? AND d.source_type = 'WORKITEM' AND r.kind <> 'EXTERNAL' AND d.is_deleted = 0
		 ORDER BY r.id DESC LIMIT 100`,
		tenantID, workitemID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()

	canUserWrite := p.IsAdmin || roleRank(p.WorkspaceRole) >= roleRank("READ_WRITE")
	out := make([]map[string]any, 0)
	for rows.Next() {
		m, sErr := scanDispatchRequestMap(rows)
		if sErr != nil {
			continue
		}
		if aid, ok := m["actorId"].(*int64); ok && aid != nil {
			var actorName sql.NullString
			_ = e.d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT COALESCE(nickname, username) FROM user WHERE id = ? LIMIT 1`, *aid).Scan(&actorName)
			if actorName.Valid {
				m["actorName"] = actorName.String
			}
		}
		m["canReply"] = m["status"] == "PENDING" && canUserWrite
		out = append(out, m)
	}
	result.WriteOK(w, out)
}

type dispatchRequestReplyInput struct {
	Action  string         `json:"action"`
	Content map[string]any `json:"content"`
}

func (e *Engine) handleDispatchRequestReply(w http.ResponseWriter, r *http.Request) {
	p, tenantID, bizErr := e.requireWorkspace(r, "READ_WRITE", "回答或批准执行请求")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	workitemID, bizErr := httpx.PathInt64(r, "workitemId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var in dispatchRequestReplyInput
	if bizErr := httpx.ReadJSON(r, &in); bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}

	var dispatchID int64
	var kind, status string
	var expStr sql.NullString
	err := e.d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT r.dispatch_id, r.kind, r.status, r.expires_at
		 FROM dispatch_request r
		 JOIN dispatch d ON d.id = r.dispatch_id AND d.tenant_id = r.tenant_id
		 WHERE r.tenant_id = ? AND d.workitem_id = ? AND d.source_type = 'WORKITEM' AND r.id = ? AND d.is_deleted = 0 LIMIT 1`,
		tenantID, workitemID, id,
	).Scan(&dispatchID, &kind, &status, &expStr)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
		return
	}
	if kind == "APPROVAL" {
		if in.Action != "approve" && in.Action != "reject" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
			return
		}
		if in.Action == "reject" {
			note, _ := in.Content["note"].(string)
			if strings.TrimSpace(note) == "" {
				result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "dispatch_request.revision_note_required", nil, "要求修改时必须填写修改意见", http.StatusOK, nil))
				return
			}
		}
	} else {
		if (in.Action != "accept" && in.Action != "decline") || (in.Action == "accept" && in.Content == nil) {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
			return
		}
	}
	if status != "PENDING" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}
	if expStr.Valid {
		if expT, ok := parseDBTime(expStr.String); ok && !expT.After(time.Now().UTC()) {
			result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
			return
		}
	}

	ansJSON := mustJSON(map[string]any{"action": in.Action, "content": in.Content})
	res, uErr := e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE dispatch_request SET status = 'RESOLVED', answer_json = ?, actor_id = ?, gmt_modified = ?
		 WHERE id = ? AND tenant_id = ? AND status = 'PENDING'`,
		ansJSON, p.UserID, nowDBString(), id, tenantID,
	)
	if uErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	if aff, _ := res.RowsAffected(); aff != 1 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}
	result.WriteOK(w, map[string]any{"status": "RESOLVED"})
}

// --- Dispatch Recovery, Pause, Continue, Restart-Latest ---

func (e *Engine) isWorkitemDeliveryClosed(ctx context.Context, tenantID, workitemID int64) bool {
	var closed int
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT closed FROM workitem_execution_control WHERE tenant_id = ? AND workitem_id = ? LIMIT 1`,
		tenantID, workitemID,
	).Scan(&closed)
	return err == nil && closed == 1
}

func (e *Engine) setWorkitemDeliveryClosed(ctx context.Context, tenantID, workitemID, userID int64, closed int) error {
	now := nowDBString()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workitem_execution_control SET closed = ?, modifier_id = ?, gmt_modified = ? WHERE tenant_id = ? AND workitem_id = ?`,
		closed, userID, now, tenantID, workitemID,
	)
	if err == nil {
		if aff, _ := res.RowsAffected(); aff > 0 {
			return nil
		}
	}
	_, err = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO workitem_execution_control (tenant_id, workitem_id, closed, modifier_id, gmt_modified) VALUES (?, ?, ?, ?, ?)`,
		tenantID, workitemID, closed, userID, now,
	)
	return err
}

func (e *Engine) isCancelRequested(ctx context.Context, tenantID, dispatchID int64) bool {
	var c int
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT cancel_requested FROM dispatch_recovery WHERE tenant_id = ? AND dispatch_id = ? LIMIT 1`,
		tenantID, dispatchID,
	).Scan(&c)
	return err == nil && c == 1
}

func (e *Engine) isFenced(ctx context.Context, d *dispatchRow) bool {
	if d == nil {
		return true
	}
	if e.isCancelRequested(ctx, d.TenantID, d.ID) {
		return true
	}
	if d.SourceType == sourceTypeWorkitem && e.isWorkitemDeliveryClosed(ctx, d.TenantID, d.WorkitemID) {
		return true
	}
	return false
}

func (e *Engine) recordRecoveryWaiting(ctx context.Context, tenantID, dispatchID int64, reason string) {
	now := nowDBString()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE dispatch_recovery SET phase = 'PENDING', reason = ?, gmt_modified = ? WHERE tenant_id = ? AND dispatch_id = ? AND cancel_requested = 0`,
		reason, now, tenantID, dispatchID,
	)
	if err == nil {
		if aff, _ := res.RowsAffected(); aff > 0 {
			return
		}
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO dispatch_recovery (tenant_id, dispatch_id, phase, reason, gmt_modified) VALUES (?, ?, 'PENDING', ?, ?)`,
		tenantID, dispatchID, reason, now,
	)
}

func (e *Engine) upsertCancelRecovery(ctx context.Context, tenantID, dispatchID, userID int64, stopPending, force bool, reason string) {
	now := nowDBString()
	sp := 0
	if stopPending {
		sp = 1
	}
	fc := 0
	if force {
		fc = 1
	}
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE dispatch_recovery
		 SET cancel_requested = 1, stop_pending = ?, forced = CASE WHEN forced > ? THEN forced ELSE ? END,
		     requested_at = COALESCE(requested_at, ?), modifier_id = ?, reason = ?, gmt_modified = ?
		 WHERE tenant_id = ? AND dispatch_id = ?`,
		sp, fc, fc, now, userID, reason, now, tenantID, dispatchID,
	)
	if err == nil {
		if aff, _ := res.RowsAffected(); aff > 0 {
			return
		}
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO dispatch_recovery (tenant_id, dispatch_id, cancel_requested, stop_pending, forced, requested_at, modifier_id, reason, gmt_modified)
		 VALUES (?, ?, 1, ?, ?, ?, ?, ?, ?)`,
		tenantID, dispatchID, sp, fc, now, userID, reason, now,
	)
}

func (e *Engine) confirmStoppedDispatch(ctx context.Context, tenantID, executorID, dispatchID int64) bool {
	d, err := e.loadDispatchByID(ctx, dispatchID)
	if err != nil || d == nil || d.TenantID != tenantID || !d.ExecutorID.Valid || d.ExecutorID.Int64 != executorID {
		return false
	}
	now := nowDBString()
	if !isTerminalDispatchStatus(d.Status) {
		reason := "USER_CANCELED"
		e.transitionDispatch(ctx, d, statusCanceled, nil, nil, nil, nil, &reason, 0)
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE dispatch_recovery SET stop_pending = 0, gmt_modified = ? WHERE tenant_id = ? AND dispatch_id = ?`,
		now, tenantID, dispatchID,
	)
	return true
}

func (e *Engine) buildWorkitemRecoveryState(ctx context.Context, tenantID, workitemID int64) (map[string]any, *result.BizError) {
	var wiExists int
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM workitem WHERE id = ? AND tenant_id = ? AND is_deleted = 0`, workitemID, tenantID).Scan(&wiExists)
	if wiExists == 0 {
		return nil, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK)
	}
	dispatches, _ := e.listDispatchesByWorkitem(ctx, tenantID, workitemID)
	executions := make([]map[string]any, 0, len(dispatches))
	allTerminal := true
	for _, d := range dispatches {
		if !isTerminalDispatchStatus(d.Status) {
			allTerminal = false
		}
		detail := map[string]any{"max_retries": 3}
		var cancelReq, stopPend, forced, retryCnt int
		var nextRetry, phase, reason, reqAt sql.NullString
		var ctrlEvtID int64
		if e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT cancel_requested, stop_pending, forced, retry_count, next_retry_at, phase, reason, requested_at, control_event_id
			 FROM dispatch_recovery WHERE tenant_id = ? AND dispatch_id = ? LIMIT 1`,
			tenantID, d.ID,
		).Scan(&cancelReq, &stopPend, &forced, &retryCnt, &nextRetry, &phase, &reason, &reqAt, &ctrlEvtID) == nil {
			detail["cancel_requested"] = cancelReq
			detail["stop_pending"] = stopPend
			detail["forced"] = forced
			detail["retry_count"] = retryCnt
			detail["next_retry_at"] = nullTimeISO(nextRetry)
			detail["phase"] = nullStringPtr(phase)
			detail["reason"] = nullStringPtr(reason)
			detail["requested_at"] = nullTimeISO(reqAt)
			detail["control_event_id"] = ctrlEvtID
		}
		errReason := d.Error.String
		if errReason == "" && reason.Valid {
			errReason = reason.String
		}
		var errCode any
		if errReason != "" {
			errCode = strings.SplitN(errReason, ":", 2)[0]
		}
		executions = append(executions, map[string]any{
			"dispatchId": d.ID,
			"status":     d.Status,
			"error":      nullStringPtr(d.Error),
			"agentId":    d.AgentID,
			"attempt":    d.Attempt,
			"updatedAt":  nullTimeISO(d.GmtModified),
			"resumeMode": nullStringPtr(d.ResumeMode),
			"recovery":   detail,
			"phase":      d.Status,
			"errorCode":  errCode,
			"retryable":  d.Status == statusFailed || d.Status == statusTimeout || d.Status == statusCanceled || d.Status == statusPaused,
		})
	}
	closed := e.isWorkitemDeliveryClosed(ctx, tenantID, workitemID)
	var reopenReason any
	if !allTerminal {
		reopenReason = "dispatch.recovery.cancel_pending"
	}
	return map[string]any{
		"closed":          closed,
		"executions":      executions,
		"restarts":        []any{},
		"canReopen":       closed && allTerminal,
		"reopenReasonKey": reopenReason,
	}, nil
}

func (e *Engine) handleWorkitemRecoveryState(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看调度恢复")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	workitemID, bizErr := httpx.PathInt64(r, "workitemId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	st, bizErr := e.buildWorkitemRecoveryState(r.Context(), tenantID, workitemID)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	result.WriteOK(w, st)
}

type recoveryControlReq struct {
	Action     string `json:"action"`
	DispatchID int64  `json:"dispatchId"`
	Force      bool   `json:"force"`
}

func (e *Engine) handleWorkitemRecoveryControl(w http.ResponseWriter, r *http.Request) {
	p, tenantID, bizErr := e.requireWorkspace(r, "READ_WRITE", "恢复或关闭交付")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	workitemID, bizErr := httpx.PathInt64(r, "workitemId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req recoveryControlReq
	if bizErr := httpx.ReadJSON(r, &req); bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if strings.TrimSpace(req.Action) == "" {
		result.WriteError(w, r, result.NewKeyedError(result.ErrConflict.Code, "dispatch.recovery.action_required", nil, "action required", http.StatusConflict, nil))
		return
	}

	cancelOne := func(d *dispatchRow, force bool) {
		if isTerminalDispatchStatus(d.Status) {
			return
		}
		pendingStop := d.ExecutorID.Valid && d.Status != statusPending && d.Status != statusPackaging && d.Status != statusWaitingForPause && d.Status != statusPaused
		target := statusCanceled
		if pendingStop && !force {
			target = statusPausing
		}
		reason := "USER_CANCELED"
		if pendingStop {
			if force {
				reason = "CANCELED_STOP_UNCONFIRMED: 平台已结束，执行器停止未确认"
			} else {
				reason = "CANCEL_REQUESTED: 正在取消"
			}
		}
		e.upsertCancelRecovery(r.Context(), tenantID, d.ID, p.UserID, pendingStop, force, reason)
		_, _ = e.d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE dispatch SET status = ?, error = ?, modifier_id = ?, gmt_modified = ?, version = version + 1 WHERE id = ? AND tenant_id = ?`,
			target, reason, p.UserID, nowDBString(), d.ID, tenantID,
		)
		if pendingStop && d.ExecutorID.Valid {
			_ = e.SendExecutorFrame(d.ExecutorID.Int64, map[string]any{
				"type":       "TASK_PAUSE",
				"dispatchId": d.ID,
				"executorId": d.ExecutorID.Int64,
				"cancel":     true,
			})
		}
	}

	switch req.Action {
	case "cancel":
		d, err := e.loadDispatchByID(r.Context(), req.DispatchID)
		if err != nil || d == nil || d.TenantID != tenantID || d.WorkitemID != workitemID || d.SourceType != sourceTypeWorkitem {
			result.WriteError(w, r, result.FromErrorDef(result.ErrDispatchNotFound, http.StatusOK))
			return
		}
		cancelOne(d, req.Force)
	case "close":
		if _, bizErr := e.buildWorkitemRecoveryState(r.Context(), tenantID, workitemID); bizErr != nil {
			result.WriteError(w, r, bizErr)
			return
		}
		_ = e.setWorkitemDeliveryClosed(r.Context(), tenantID, workitemID, p.UserID, 1)
		dispatches, _ := e.listDispatchesByWorkitem(r.Context(), tenantID, workitemID)
		for _, d := range dispatches {
			cancelOne(d, req.Force)
		}
	case "reopen":
		dispatches, _ := e.listDispatchesByWorkitem(r.Context(), tenantID, workitemID)
		for _, d := range dispatches {
			if !isTerminalDispatchStatus(d.Status) {
				result.WriteError(w, r, result.NewKeyedError(result.ErrConflict.Code, "dispatch.recovery.cancel_pending", nil, "请先结束未完成的取消操作", http.StatusConflict, nil))
				return
			}
		}
		_ = e.setWorkitemDeliveryClosed(r.Context(), tenantID, workitemID, p.UserID, 0)
	default:
		result.WriteError(w, r, result.NewKeyedError(result.ErrConflict.Code, "dispatch.recovery.unsupported", nil, "不支持的恢复操作", http.StatusConflict, nil))
		return
	}

	st, bizErr := e.buildWorkitemRecoveryState(r.Context(), tenantID, workitemID)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	result.WriteOK(w, st)
}

func (e *Engine) handleDispatchPause(w http.ResponseWriter, r *http.Request) {
	p, tenantID, bizErr := e.requireWorkspace(r, "READ_WRITE", "暂停调度")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	workitemID, bizErr := httpx.PathInt64(r, "workitemId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	dispatchID, bizErr := httpx.PathInt64(r, "dispatchId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	d, err := e.loadDispatchByID(r.Context(), dispatchID)
	if err != nil || d == nil || d.TenantID != tenantID || d.WorkitemID != workitemID || d.SourceType != sourceTypeWorkitem {
		result.WriteError(w, r, result.FromErrorDef(result.ErrDispatchNotFound, http.StatusOK))
		return
	}
	if d.Status == statusPaused || d.Status == statusPausing {
		result.WriteOK(w, map[string]any{"dispatchId": d.ID, "status": d.Status})
		return
	}
	if (!isPauseableDispatchStatus(d.Status) && d.Status != statusPauseFailed) || !d.ExecutorID.Valid || !e.presence.IsOnline(d.ExecutorID.Int64) {
		result.WriteError(w, r, result.NewKeyedError(result.ErrConflict.Code, "dispatch.pause.invalid_state", nil, "当前执行状态不能暂停", http.StatusConflict, nil))
		return
	}
	emptyErr := ""
	if !e.transitionDispatch(r.Context(), d, statusPausing, nil, nil, nil, nil, &emptyErr, p.UserID) {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}
	_ = e.SendExecutorFrame(d.ExecutorID.Int64, map[string]any{
		"type":       "TASK_PAUSE",
		"dispatchId": d.ID,
		"executorId": d.ExecutorID.Int64,
	})
	result.WriteOK(w, map[string]any{
		"dispatchId": d.ID,
		"status":     d.Status,
	})
}

func (e *Engine) handleTaskPausedFrame(ctx context.Context, sess *ExecutorSession, frame map[string]any) {
	dispatchID := jsonInt64(frame["dispatchId"])
	cpSeq := jsonInt64(frame["checkpointSeq"])
	cpSha, _ := frame["checkpointSha256"].(string)
	if dispatchID <= 0 {
		return
	}
	if e.isCancelRequested(ctx, sess.TenantID, dispatchID) {
		stopped := e.confirmStoppedDispatch(ctx, sess.TenantID, sess.ExecutorID, dispatchID)
		_ = sess.SendJSON(map[string]any{"type": "TASK_RESULT_ACK", "dispatchId": dispatchID, "accepted": stopped})
		return
	}
	d, err := e.loadDispatchByID(ctx, dispatchID)
	paused := false
	if err == nil && d != nil && d.TenantID == sess.TenantID && d.ExecutorID.Valid && d.ExecutorID.Int64 == sess.ExecutorID {
		if d.Status == statusPaused {
			paused = cpSeq <= 0 || e.matchesCheckpointReceipt(ctx, sess.TenantID, dispatchID, cpSeq, cpSha)
		} else if d.Status == statusPausing || d.Status == statusPauseFailed {
			if cpSeq <= 0 || e.matchesCheckpointReceipt(ctx, sess.TenantID, dispatchID, cpSeq, cpSha) {
				emptyErr := ""
				paused = e.transitionDispatch(ctx, d, statusPaused, nil, nil, nil, nil, &emptyErr, 0)
			}
		}
	}
	ack := map[string]any{
		"type":       "TASK_RESULT_ACK",
		"dispatchId": dispatchID,
		"accepted":   paused,
	}
	if paused {
		ack["pauseCheckpointConfirmed"] = true
		ack["checkpointSeq"] = cpSeq
		ack["checkpointSha256"] = cpSha
	}
	_ = sess.SendJSON(ack)
}

func (e *Engine) handleTaskPauseFailedFrame(ctx context.Context, sess *ExecutorSession, frame map[string]any) {
	dispatchID := jsonInt64(frame["dispatchId"])
	errStr, _ := frame["error"].(string)
	d, err := e.loadDispatchByID(ctx, dispatchID)
	accepted := false
	if err == nil && d != nil && d.TenantID == sess.TenantID && d.ExecutorID.Valid && d.ExecutorID.Int64 == sess.ExecutorID && d.Status == statusPausing {
		accepted = e.transitionDispatch(ctx, d, statusPauseFailed, nil, nil, nil, nil, &errStr, 0)
	}
	_ = sess.SendJSON(map[string]any{
		"type":       "TASK_RESULT_ACK",
		"dispatchId": dispatchID,
		"accepted":   accepted,
	})
}

func (e *Engine) handleDispatchContinue(w http.ResponseWriter, r *http.Request) {
	p, tenantID, bizErr := e.requireWorkspace(r, "READ_WRITE", "继续调度")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	workitemID, bizErr := httpx.PathInt64(r, "workitemId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	dispatchID, bizErr := httpx.PathInt64(r, "dispatchId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	src, err := e.loadDispatchByID(r.Context(), dispatchID)
	if err != nil || src == nil || src.TenantID != tenantID || src.WorkitemID != workitemID || src.SourceType != sourceTypeWorkitem {
		result.WriteError(w, r, result.FromErrorDef(result.ErrDispatchNotFound, http.StatusOK))
		return
	}
	if e.isWorkitemDeliveryClosed(r.Context(), tenantID, workitemID) {
		result.WriteError(w, r, result.NewKeyedError(result.ErrConflict.Code, "dispatch.recovery.closed", nil, "工单已关闭，请先重新打开交付", http.StatusConflict, nil))
		return
	}
	if src.Status == statusSucceeded || (!isTerminalDispatchStatus(src.Status) && src.Status != statusPaused && src.ExecutorID.Valid && e.presence.IsOnline(src.ExecutorID.Int64)) {
		result.WriteError(w, r, result.NewKeyedError(result.ErrConflict.Code, "dispatch.recovery.executor_online", nil, "原执行器仍在线或已成功，不能创建并行恢复执行", http.StatusConflict, nil))
		return
	}
	idem := fmt.Sprintf("continue:%d", src.ID)
	if existing, fErr := e.findDispatchByIdempotencyKey(r.Context(), tenantID, idem); fErr == nil && existing != nil {
		result.WriteOK(w, map[string]any{
			"dispatchId": existing.ID,
			"attempt":    existing.Attempt,
			"status":     existing.Status,
		})
		return
	}
	if !isTerminalDispatchStatus(src.Status) {
		reason := "MANUAL_CONTINUE"
		e.transitionDispatch(r.Context(), src, statusCanceled, nil, nil, nil, nil, &reason, p.UserID)
	}
	stepPtr := nullInt64Ptr(src.SdlcStepID)
	attempt := e.maxAttemptForStep(r.Context(), tenantID, workitemID, stepPtr, sourceTypeWorkitem) + 1
	resumeMode := "RECOVERY"
	created, iErr := e.insertDispatchRow(r.Context(), &dispatchInsertSpec{
		TenantID:             tenantID,
		SourceType:           sourceTypeWorkitem,
		WorkitemID:           workitemID,
		SdlcStepID:           stepPtr,
		AgentID:              src.AgentID,
		Attempt:              attempt,
		IdempotencyKey:       idem,
		ResumeFromDispatchID: &src.ID,
		ResumeMode:           &resumeMode,
		CreatorID:            p.UserID,
	})
	if iErr != nil || created == nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	e.runPendingDispatch(r.Context(), created.ID)
	reloaded, _ := e.loadDispatchByID(r.Context(), created.ID)
	if reloaded != nil {
		created = reloaded
	}
	result.WriteOK(w, map[string]any{
		"dispatchId": created.ID,
		"attempt":    created.Attempt,
		"status":     created.Status,
	})
}

func (e *Engine) handleDispatchRestartLatest(w http.ResponseWriter, r *http.Request) {
	p, tenantID, bizErr := e.requireWorkspace(r, "READ_WRITE", "按最新流程重启交付")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	workitemID, bizErr := httpx.PathInt64(r, "workitemId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	sourceID, bizErr := httpx.PathInt64(r, "dispatchId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	src, err := e.loadDispatchByID(r.Context(), sourceID)
	if err != nil || src == nil || src.TenantID != tenantID || src.WorkitemID != workitemID || src.SourceType != sourceTypeWorkitem {
		result.WriteError(w, r, result.FromErrorDef(result.ErrDispatchNotFound, http.StatusOK))
		return
	}
	if src.Status != statusPaused || e.isFenced(r.Context(), src) {
		result.WriteError(w, r, result.NewKeyedError(result.ErrConflict.Code, "dispatch.restart_latest.paused_required", nil, "仅支持暂停状态的最新执行按最新流程重启", http.StatusConflict, nil))
		return
	}
	sdlcID := e.resolveAgentSdlcID(r.Context(), tenantID, src.AgentID)
	if sdlcID <= 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcNotFound, http.StatusOK))
		return
	}
	firstStepID := e.resolveFirstSdlcStepID(r.Context(), tenantID, sdlcID)
	if firstStepID <= 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcStepNotFound, http.StatusOK))
		return
	}

	reason := "RESTART_LATEST_WORKFLOW"
	e.transitionDispatch(r.Context(), src, statusCanceled, nil, nil, nil, nil, &reason, p.UserID)

	var maxRound sql.NullInt64
	_ = e.d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT MAX(restart_round) FROM workitem_delivery_restart WHERE tenant_id = ? AND workitem_id = ?`, tenantID, workitemID).Scan(&maxRound)
	round := int(maxRound.Int64) + 1
	token := fmt.Sprintf("latest-workflow:%d", sourceID)
	now := nowDBString()

	attempt := e.maxAttemptForStep(r.Context(), tenantID, workitemID, &firstStepID, sourceTypeWorkitem) + 1
	created, iErr := e.insertDispatchRow(r.Context(), &dispatchInsertSpec{
		TenantID:       tenantID,
		SourceType:     sourceTypeWorkitem,
		WorkitemID:     workitemID,
		SdlcStepID:     &firstStepID,
		AgentID:        src.AgentID,
		Attempt:        attempt,
		IdempotencyKey: fmt.Sprintf("restart:%d:%d", workitemID, round),
		CreatorID:      p.UserID,
	})
	if iErr != nil || created == nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	_, _ = e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO workitem_delivery_restart (tenant_id, workitem_id, restart_round, restart_token, requested_by, operator_type, sdlc_step_id, agent_id, status, dispatch_id, gmt_create, gmt_modified)
		 VALUES (?, ?, ?, ?, ?, 'HUMAN', ?, ?, 'STARTED', ?, ?, ?)`,
		tenantID, workitemID, round, token, p.UserID, firstStepID, src.AgentID, created.ID, now, now,
	)
	_, _ = e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE workitem SET sdlc_id = ?, current_step_id = ?, assignee_type = 'AGENT', assignee_ref = ?, gmt_modified = ?, version = version + 1 WHERE id = ? AND tenant_id = ?`,
		sdlcID, firstStepID, src.AgentID, now, workitemID, tenantID,
	)
	e.runPendingDispatch(r.Context(), created.ID)
	result.WriteOK(w, map[string]any{
		"restartRound":     round,
		"sourceDispatchId": sourceID,
		"sdlcId":           sdlcID,
		"sdlcStepId":       firstStepID,
		"status":           "STARTED",
	})
}

// --- Dispatch Guidance (TASK_STEER & TASK_GUIDANCE) ---

func (e *Engine) listDispatchGuidanceRows(ctx context.Context, tenantID, dispatchID int64) ([]map[string]any, error) {
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, workitem_id, dispatch_id, actor_id, content, status, error, gmt_create, applied_at
		 FROM dispatch_guidance WHERE workspace_id = ? AND dispatch_id = ? ORDER BY id ASC`,
		tenantID, dispatchID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var id, wiID, dID, actorID int64
		var content, status string
		var errStr, gmtC, appAt sql.NullString
		if rows.Scan(&id, &wiID, &dID, &actorID, &content, &status, &errStr, &gmtC, &appAt) == nil {
			out = append(out, map[string]any{
				"id":         id,
				"workitemId": wiID,
				"dispatchId": dID,
				"actorId":    actorID,
				"content":    content,
				"status":     status,
				"error":      nullStringPtr(errStr),
				"createdAt":  nullTimeISO(gmtC),
				"appliedAt":  nullTimeISO(appAt),
			})
		}
	}
	return out, nil
}

func (e *Engine) handleDispatchGuidanceList(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看执行引导")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	dispatchID, bizErr := httpx.PathInt64(r, "dispatchId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	d, err := e.loadDispatchByID(r.Context(), dispatchID)
	if err != nil || d == nil || d.TenantID != tenantID || d.SourceType != sourceTypeWorkitem {
		result.WriteError(w, r, result.FromErrorDef(result.ErrDispatchNotFound, http.StatusOK))
		return
	}
	list, err := e.listDispatchGuidanceRows(r.Context(), tenantID, dispatchID)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	result.WriteOK(w, list)
}

type createGuidanceInput struct {
	Content    string `json:"content"`
	RequestKey string `json:"requestKey"`
}

func (e *Engine) handleDispatchGuidanceCreate(w http.ResponseWriter, r *http.Request) {
	p, tenantID, bizErr := e.requireWorkspace(r, "READ_WRITE", "引导执行")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	dispatchID, bizErr := httpx.PathInt64(r, "dispatchId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	d, err := e.loadDispatchByID(r.Context(), dispatchID)
	if err != nil || d == nil || d.TenantID != tenantID || d.SourceType != sourceTypeWorkitem {
		result.WriteError(w, r, result.FromErrorDef(result.ErrDispatchNotFound, http.StatusOK))
		return
	}
	var in createGuidanceInput
	if bizErr := httpx.ReadJSON(r, &in); bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if strings.TrimSpace(in.RequestKey) == "" {
		in.RequestKey = uuid.NewString()
	}
	if strings.TrimSpace(in.Content) == "" || len(in.Content) > 16000 || !guidanceKeyRe.MatchString(in.RequestKey) {
		result.WriteError(w, r, result.NewKeyedError(result.ErrConflict.Code, "dispatch.guidance.invalid", nil, "A non-empty instruction and valid request key are required", http.StatusConflict, nil))
		return
	}

	var prevActor int64
	var prevContent string
	if e.d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT actor_id, content FROM dispatch_guidance WHERE workspace_id = ? AND dispatch_id = ? AND request_key = ? LIMIT 1`,
		tenantID, dispatchID, in.RequestKey,
	).Scan(&prevActor, &prevContent) == nil {
		if prevActor != p.UserID || prevContent != in.Content {
			result.WriteError(w, r, result.NewKeyedError(result.ErrConflict.Code, "dispatch.guidance.key_conflict", nil, "Request key already used", http.StatusConflict, nil))
			return
		}
		list, _ := e.listDispatchGuidanceRows(r.Context(), tenantID, dispatchID)
		result.WriteOK(w, list)
		return
	}

	if d.Status != statusRunning || !d.ExecutorID.Valid || !e.presence.IsOnline(d.ExecutorID.Int64) || !e.presence.SupportsFeature(d.ExecutorID.Int64, "terminal_steer_v1") {
		result.WriteError(w, r, result.NewKeyedError(result.ErrConflict.Code, "dispatch.guidance.unavailable", nil, "The dispatch must be running on an online Runtime supporting terminal steering", http.StatusConflict, nil))
		return
	}

	now := nowDBString()
	_, iErr := e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO dispatch_guidance (workspace_id, workitem_id, dispatch_id, executor_id, actor_id, request_key, content, status, gmt_create, gmt_modified)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 'QUEUED', ?, ?)`,
		tenantID, d.WorkitemID, dispatchID, d.ExecutorID.Int64, p.UserID, in.RequestKey, in.Content, now, now,
	)
	if iErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}
	e.SweepGuidanceDelivery(r.Context())
	list, _ := e.listDispatchGuidanceRows(r.Context(), tenantID, dispatchID)
	result.WriteOK(w, list)
}

func (e *Engine) handleTaskSteerAckFrame(ctx context.Context, sess *ExecutorSession, frame map[string]any) {
	guidanceID := jsonInt64(frame["guidanceId"])
	dispatchID := jsonInt64(frame["dispatchId"])
	status, _ := frame["status"].(string)
	errStr, _ := frame["error"].(string)
	if guidanceID <= 0 || (status != "APPLIED" && status != "FAILED") {
		return
	}
	now := nowDBString()
	var appliedAt *string
	if status == "APPLIED" {
		appliedAt = &now
	}
	var errPtr *string
	if strings.TrimSpace(errStr) != "" {
		errPtr = &errStr
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE dispatch_guidance SET status = ?, error = ?, applied_at = ?, gmt_modified = ?
		 WHERE workspace_id = ? AND executor_id = ? AND dispatch_id = ? AND id = ? AND status = 'QUEUED'`,
		status, errPtr, appliedAt, now, sess.TenantID, sess.ExecutorID, dispatchID, guidanceID,
	)
}

func (e *Engine) deliverQueuedCommentGuidance(ctx context.Context, tenantID, dispatchID int64) {
	d, err := e.loadDispatchByID(ctx, dispatchID)
	if err != nil || d == nil || !d.ExecutorID.Valid {
		return
	}
	if d.ResumeMode.String != "SIDE_INTERACTION" && d.ResumeMode.String != "CANONICAL_INTERACTION" {
		return
	}
	rows, qErr := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT g.id, g.workitem_id, g.target_agent_id, COALESCE(c.content_md, '')
		 FROM workitem_comment_delivery g
		 JOIN workitem_comment c ON c.id = g.comment_id AND c.tenant_id = g.tenant_id
		 WHERE g.tenant_id = ? AND g.dispatch_id = ? AND g.status = 'QUEUED' ORDER BY g.id ASC`,
		tenantID, dispatchID,
	)
	if qErr != nil {
		return
	}
	type gItem struct {
		id         int64
		workitemID int64
		agentID    int64
		content    string
	}
	var items []gItem
	for rows.Next() {
		var it gItem
		if rows.Scan(&it.id, &it.workitemID, &it.agentID, &it.content) == nil {
			items = append(items, it)
		}
	}
	_ = rows.Close()

	now := nowDBString()
	for _, it := range items {
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE workitem_comment_delivery SET executor_id = ?, status = 'DELIVERED', delivered_at = ?, gmt_modified = ?
			 WHERE id = ? AND tenant_id = ? AND status = 'QUEUED'`,
			d.ExecutorID.Int64, now, now, it.id, tenantID,
		)
		_ = e.SendExecutorFrame(d.ExecutorID.Int64, map[string]any{
			"type":          "TASK_GUIDANCE",
			"executorId":    d.ExecutorID.Int64,
			"guidanceId":    it.id,
			"dispatchId":    dispatchID,
			"workitemId":    it.workitemID,
			"targetAgentId": it.agentID,
			"content":       it.content,
			"mode":          "SAFE_STEER",
		})
	}
}

func (e *Engine) redeliverGuidanceOnConnect(ctx context.Context, tenantID, executorID int64) {
	if e.d == nil || e.d.Store == nil {
		return
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT g.id, g.dispatch_id, g.workitem_id, g.target_agent_id, COALESCE(c.content_md, '')
		 FROM workitem_comment_delivery g
		 JOIN workitem_comment c ON c.id = g.comment_id AND c.tenant_id = g.tenant_id
		 WHERE g.tenant_id = ? AND g.executor_id = ? AND g.status = 'DELIVERED' ORDER BY g.id ASC`,
		tenantID, executorID,
	)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var gid, did, wid, aid int64
		var content string
		if rows.Scan(&gid, &did, &wid, &aid, &content) == nil {
			_ = e.SendExecutorFrame(executorID, map[string]any{
				"type":          "TASK_GUIDANCE",
				"executorId":    executorID,
				"guidanceId":    gid,
				"dispatchId":    did,
				"workitemId":    wid,
				"targetAgentId": aid,
				"content":       content,
				"mode":          "SAFE_STEER",
			})
		}
	}
}

func (e *Engine) handleTaskGuidanceAckFrame(ctx context.Context, sess *ExecutorSession, frame map[string]any) {
	guidanceID := jsonInt64(frame["guidanceId"])
	status, _ := frame["status"].(string)
	errStr, _ := frame["error"].(string)
	replyMD, _ := frame["replyMarkdown"].(string)
	if guidanceID <= 0 {
		return
	}
	// Also check if this ack targets dispatch_guidance (terminal steering compatibility)
	if status == "APPLIED" || status == "FAILED" {
		dispatchID := jsonInt64(frame["dispatchId"])
		now := nowDBString()
		var appliedAt *string
		if status == "APPLIED" {
			appliedAt = &now
		}
		var errPtr *string
		if strings.TrimSpace(errStr) != "" {
			errPtr = &errStr
		}
		if dispatchID > 0 {
			_, _ = e.d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE dispatch_guidance SET status = ?, error = ?, applied_at = ?, gmt_modified = ?
				 WHERE workspace_id = ? AND executor_id = ? AND dispatch_id = ? AND id = ? AND status = 'QUEUED'`,
				status, errPtr, appliedAt, now, sess.TenantID, sess.ExecutorID, dispatchID, guidanceID,
			)
		}
		var wiID, targetAgentID int64
		var sourceType string
		if e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT workitem_id, target_agent_id, source_type FROM workitem_comment_delivery WHERE id = ? AND tenant_id = ? AND executor_id = ? LIMIT 1`,
			guidanceID, sess.TenantID, sess.ExecutorID,
		).Scan(&wiID, &targetAgentID, &sourceType) == nil {
			var replyIDPtr *int64
			if status == "APPLIED" && strings.TrimSpace(replyMD) != "" {
				res, cErr := e.d.Store.Conn(ctx).ExecContext(
					ctx,
					`INSERT INTO workitem_comment (tenant_id, source_type, workitem_id, author_type, author_ref, content_md, gmt_create)
					 VALUES (?, ?, ?, 'AGENT', ?, ?, ?)`,
					sess.TenantID, sourceType, wiID, targetAgentID, replyMD, now,
				)
				if cErr == nil {
					rid, _ := res.LastInsertId()
					replyIDPtr = &rid
				}
			}
			_, _ = e.d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE workitem_comment_delivery SET status = ?, error = ?, applied_at = ?, reply_comment_id = COALESCE(?, reply_comment_id), gmt_modified = ?
				 WHERE id = ? AND tenant_id = ?`,
				status, errPtr, appliedAt, replyIDPtr, now, guidanceID, sess.TenantID,
			)
		}
	}
}

// --- DispatchDiagnosticController (3 routes) ---

func (e *Engine) handleDispatchDiagnosticsList(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看调度运行轨迹")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	dispatchID, bizErr := httpx.PathInt64(r, "dispatchId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if d, err := e.loadDispatchByID(r.Context(), dispatchID); err != nil || d == nil || d.TenantID != tenantID {
		result.WriteError(w, r, result.FromErrorDef(result.ErrDispatchNotFound, http.StatusOK))
		return
	}
	rows, err := e.d.Store.Conn(r.Context()).QueryContext(
		r.Context(),
		`SELECT id, name, COALESCE(size, 0) FROM artifact WHERE tenant_id = ? AND dispatch_id = ? ORDER BY id ASC`,
		tenantID, dispatchID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()

	seen := make(map[string]bool)
	out := make([]map[string]any, 0)
	for rows.Next() {
		var id, size int64
		var name string
		if rows.Scan(&id, &name, &size) == nil && diagnosticArtRe.MatchString(name) && !seen[name] {
			seen[name] = true
			out = append(out, map[string]any{
				"id":        id,
				"name":      name,
				"sizeBytes": size,
			})
		}
	}
	result.WriteOK(w, out)
}

func (e *Engine) loadDiagnosticArtifact(ctx context.Context, tenantID, dispatchID, artifactID int64) (string, int64, *result.BizError) {
	if d, err := e.loadDispatchByID(ctx, dispatchID); err != nil || d == nil || d.TenantID != tenantID {
		return "", 0, result.FromErrorDef(result.ErrDispatchNotFound, http.StatusOK)
	}
	var name, ossRef string
	var size sql.NullInt64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT name, oss_ref, size FROM artifact WHERE id = ? AND tenant_id = ? AND dispatch_id = ? LIMIT 1`,
		artifactID, tenantID, dispatchID,
	).Scan(&name, &ossRef, &size)
	if err != nil || !diagnosticArtRe.MatchString(name) {
		return "", 0, result.FromErrorDef(result.ErrArtifactNotFound, http.StatusOK)
	}
	return ossRef, size.Int64, nil
}

func (e *Engine) handleDispatchDiagnosticsRead(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看调度运行轨迹")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	dispatchID, bizErr := httpx.PathInt64(r, "dispatchId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	artifactID, bizErr := httpx.PathInt64(r, "artifactId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	offset := httpx.QueryInt(r, "offset", 0)
	limit := httpx.QueryInt(r, "limit", 8000)
	if offset < 0 || limit < 1 || limit > 16000 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
		return
	}
	ossRef, sz, bizErr := e.loadDiagnosticArtifact(r.Context(), tenantID, dispatchID, artifactID)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if sz > 32*1024*1024 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
		return
	}
	raw, err := e.d.Storage.Get(ossRef)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrArtifactNotFound, http.StatusOK))
		return
	}
	runes := []rune(string(raw))
	if offset > len(runes) {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
		return
	}
	end := offset + limit
	if end > len(runes) {
		end = len(runes)
	}
	var nextOffset *int
	if end < len(runes) {
		n := end
		nextOffset = &n
	}
	result.WriteOK(w, map[string]any{
		"artifactId": artifactID,
		"text":       string(runes[offset:end]),
		"offset":     offset,
		"nextOffset": nextOffset,
		"totalChars": len(runes),
		"truncated":  end < len(runes),
	})
}

func (e *Engine) handleDispatchDiagnosticsDownload(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看调度运行轨迹")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	dispatchID, bizErr := httpx.PathInt64(r, "dispatchId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	artifactID, bizErr := httpx.PathInt64(r, "artifactId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ossRef, _, bizErr := e.loadDiagnosticArtifact(r.Context(), tenantID, dispatchID, artifactID)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	dlURL, err := e.d.Storage.PresignGet(ossRef, 600)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStorageError, http.StatusOK))
		return
	}
	result.WriteOK(w, dlURL)
}
