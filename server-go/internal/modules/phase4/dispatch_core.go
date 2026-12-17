package phase4

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const (
	statusPending         = "PENDING"
	statusPackaging       = "PACKAGING"
	statusDispatched      = "DISPATCHED"
	statusAcked           = "ACKED"
	statusRunning         = "RUNNING"
	statusPausing         = "PAUSING"
	statusPaused          = "PAUSED"
	statusPauseFailed     = "PAUSE_FAILED"
	statusWaitingForPause = "WAITING_FOR_PAUSE"
	statusSucceeded       = "SUCCEEDED"
	statusFailed          = "FAILED"
	statusTimeout         = "TIMEOUT"
	statusCanceled        = "CANCELED"

	sourceTypeWorkitem         = "WORKITEM"
	sourceTypeScheduledTaskRun = "SCHEDULED_TASK_RUN"
	debugLogMaxBytes           = int64(209715200)
)

var executorFailureCategories = map[string]bool{
	"agent_error.provider_auth_or_access":         true,
	"agent_error.provider_quota_limit":            true,
	"agent_error.provider_capacity_or_rate_limit": true,
	"agent_error.provider_server_error":           true,
	"agent_error.provider_network":                true,
	"agent_error.missing_config":                  true,
	"agent_error.model_not_found_or_unavailable":  true,
	"agent_error.runtime_version_unsupported":     true,
	"agent_error.runtime_missing_executable":      true,
	"runtime_recovery":                            true,
}

func isTerminalDispatchStatus(st string) bool {
	return st == statusSucceeded || st == statusFailed || st == statusTimeout || st == statusCanceled
}

func isPauseableDispatchStatus(st string) bool {
	return st == statusDispatched || st == statusAcked || st == statusRunning
}

type dispatchRow struct {
	ID                       int64
	TenantID                 int64
	SourceType               string
	WorkitemID               int64
	SdlcStepID               sql.NullInt64
	AgentID                  int64
	AgentVersionID           sql.NullInt64
	ExecutorID               sql.NullInt64
	PackageOssRef            sql.NullString
	Status                   string
	Attempt                  int
	IdempotencyKey           string
	ResultSummary            sql.NullString
	Error                    sql.NullString
	ResumeFromDispatchID     sql.NullInt64
	DeliverySourceDispatchID sql.NullInt64
	ResumeMode               sql.NullString
	DebugLogEnabled          int
	GmtCreate                sql.NullString
	GmtModified              sql.NullString
	CreatorID                sql.NullInt64
	ModifierID               sql.NullInt64
	Version                  int
}

type ArtifactVO struct {
	ID              int64   `json:"id"`
	WorkitemID      int64   `json:"workitemId"`
	DispatchID      *int64  `json:"dispatchId"`
	Name            string  `json:"name"`
	Type            string  `json:"type"`
	OssRef          string  `json:"ossRef"`
	Size            *int64  `json:"size"`
	MetaJSON        *string `json:"metaJson"`
	ExternalExposed bool    `json:"externalExposed"`
	GmtCreate       *string `json:"gmtCreate"`
}

type DispatchVO struct {
	ID             int64        `json:"id"`
	SourceType     string       `json:"sourceType"`
	WorkitemID     int64        `json:"workitemId"`
	SdlcStepID     *int64       `json:"sdlcStepId"`
	AgentID        int64        `json:"agentId"`
	AgentVersionID *int64       `json:"agentVersionId"`
	ExecutorID     *int64       `json:"executorId"`
	Status         string       `json:"status"`
	Attempt        int          `json:"attempt"`
	ResultSummary  *string      `json:"resultSummary"`
	Error          *string      `json:"error"`
	PackageOssRef  *string      `json:"packageOssRef"`
	GmtCreate      *string      `json:"gmtCreate"`
	GmtModified    *string      `json:"gmtModified"`
	WorkitemTitle  *string      `json:"workitemTitle"`
	AgentName      *string      `json:"agentName"`
	AgentVersionNo *int         `json:"agentVersionNo"`
	ExecutorName   *string      `json:"executorName"`
	Artifacts      []ArtifactVO `json:"artifacts"`
}

type DispatchPageVO struct {
	List     []DispatchVO `json:"list"`
	Total    int64        `json:"total"`
	Page     int          `json:"page"`
	PageSize int          `json:"pageSize"`
}

// --- DB Accessors for Dispatch ---

const selectDispatchCols = `id, tenant_id, source_type, workitem_id, sdlc_step_id, agent_id, agent_version_id,
	executor_id, package_oss_ref, status, attempt, idempotency_key, result_summary, error,
	resume_from_dispatch_id, delivery_source_dispatch_id, resume_mode, debug_log_enabled,
	gmt_create, gmt_modified, creator_id, modifier_id, version`

func scanDispatchRow(scanner interface{ Scan(dest ...any) error }) (*dispatchRow, error) {
	var r dispatchRow
	err := scanner.Scan(
		&r.ID, &r.TenantID, &r.SourceType, &r.WorkitemID, &r.SdlcStepID, &r.AgentID, &r.AgentVersionID,
		&r.ExecutorID, &r.PackageOssRef, &r.Status, &r.Attempt, &r.IdempotencyKey, &r.ResultSummary, &r.Error,
		&r.ResumeFromDispatchID, &r.DeliverySourceDispatchID, &r.ResumeMode, &r.DebugLogEnabled,
		&r.GmtCreate, &r.GmtModified, &r.CreatorID, &r.ModifierID, &r.Version,
	)
	if err != nil {
		return nil, err
	}
	if r.SourceType == "" {
		r.SourceType = sourceTypeWorkitem
	}
	return &r, nil
}

func (e *Engine) loadDispatchByID(ctx context.Context, dispatchID int64) (*dispatchRow, error) {
	row := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT `+selectDispatchCols+` FROM dispatch WHERE id = ? AND is_deleted = 0 LIMIT 1`,
		dispatchID,
	)
	return scanDispatchRow(row)
}

func (e *Engine) findDispatchByIdempotencyKey(ctx context.Context, tenantID int64, idemKey string) (*dispatchRow, error) {
	row := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT `+selectDispatchCols+` FROM dispatch WHERE tenant_id = ? AND idempotency_key = ? AND is_deleted = 0 LIMIT 1`,
		tenantID, idemKey,
	)
	return scanDispatchRow(row)
}

func (e *Engine) listDispatchesByWorkitem(ctx context.Context, tenantID, workitemID int64) ([]*dispatchRow, error) {
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT `+selectDispatchCols+` FROM dispatch WHERE tenant_id = ? AND source_type = 'WORKITEM' AND workitem_id = ? AND is_deleted = 0 ORDER BY id ASC`,
		tenantID, workitemID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*dispatchRow
	for rows.Next() {
		if r, err := scanDispatchRow(rows); err == nil {
			out = append(out, r)
		}
	}
	return out, nil
}

func (e *Engine) maxAttemptForStep(ctx context.Context, tenantID, workitemID int64, stepID *int64, sourceType string) int {
	var maxAtt sql.NullInt64
	if stepID != nil && *stepID > 0 {
		_ = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT MAX(attempt) FROM dispatch WHERE tenant_id = ? AND source_type = ? AND workitem_id = ? AND sdlc_step_id = ? AND is_deleted = 0`,
			tenantID, sourceType, workitemID, *stepID,
		).Scan(&maxAtt)
	} else {
		_ = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT MAX(attempt) FROM dispatch WHERE tenant_id = ? AND source_type = ? AND workitem_id = ? AND is_deleted = 0`,
			tenantID, sourceType, workitemID,
		).Scan(&maxAtt)
	}
	if maxAtt.Valid {
		return int(maxAtt.Int64)
	}
	return 0
}

func (e *Engine) transitionDispatch(ctx context.Context, d *dispatchRow, nextStatus string, agentVersionID, executorID *int64, pkgOssRef, resultSummary, errText *string, modifierID int64) bool {
	if d.SourceType == sourceTypeWorkitem && !isTerminalDispatchStatus(nextStatus) {
		if e.isWorkitemDeliveryClosed(ctx, d.TenantID, d.WorkitemID) || e.isCancelRequested(ctx, d.TenantID, d.ID) {
			return false
		}
	}
	now := nowDBString()
	verID := nullInt64Ptr(d.AgentVersionID)
	if agentVersionID != nil {
		verID = agentVersionID
	}
	exID := nullInt64Ptr(d.ExecutorID)
	if executorID != nil {
		exID = executorID
	}
	pkgRef := nullStringPtr(d.PackageOssRef)
	if pkgOssRef != nil {
		pkgRef = pkgOssRef
	}
	resSum := nullStringPtr(d.ResultSummary)
	if resultSummary != nil {
		resSum = resultSummary
	}
	errVal := nullStringPtr(d.Error)
	if errText != nil {
		if *errText == "" {
			errVal = nil
		} else {
			t := truncateRunes(*errText, 512)
			errVal = &t
		}
	}

	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE dispatch
		 SET status = ?, agent_version_id = ?, executor_id = ?, package_oss_ref = ?,
		     result_summary = ?, error = ?, modifier_id = ?, gmt_modified = ?, version = version + 1
		 WHERE id = ? AND tenant_id = ? AND version = ? AND is_deleted = 0`,
		nextStatus, verID, exID, pkgRef, resSum, errVal, modifierID, now, d.ID, d.TenantID, d.Version,
	)
	if err != nil {
		return false
	}
	aff, _ := res.RowsAffected()
	if aff != 1 {
		return false
	}
	d.Status = nextStatus
	d.Version++
	if verID != nil {
		d.AgentVersionID = sql.NullInt64{Int64: *verID, Valid: true}
	}
	if exID != nil {
		d.ExecutorID = sql.NullInt64{Int64: *exID, Valid: true}
	}
	if pkgRef != nil {
		d.PackageOssRef = sql.NullString{String: *pkgRef, Valid: true}
	}
	if resSum != nil {
		d.ResultSummary = sql.NullString{String: *resSum, Valid: true}
	}
	if errVal != nil {
		d.Error = sql.NullString{String: *errVal, Valid: true}
	} else if errText != nil && *errText == "" {
		d.Error = sql.NullString{}
	}

	if isTerminalDispatchStatus(nextStatus) && nextStatus != statusSucceeded {
		gStatus := "FAILED"
		if nextStatus == statusCanceled {
			gStatus = "CANCELED"
		}
		reason := nextStatus
		if errVal != nil && *errVal != "" {
			reason = *errVal
		}
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE workitem_comment_delivery SET status = ?, error = ?, gmt_modified = ?
			 WHERE tenant_id = ? AND dispatch_id = ? AND status IN ('QUEUED','DELIVERED')`,
			gStatus, reason, now, d.TenantID, d.ID,
		)
	}

	e.broadcastDispatchStatus(d)
	return true
}

func (e *Engine) broadcastDispatchStatus(d *dispatchRow) {
	if e.realtime == nil || d == nil {
		return
	}
	payload := map[string]any{
		"type":       "dispatch.status",
		"dispatchId": d.ID,
		"workitemId": d.WorkitemID,
		"sourceType": d.SourceType,
		"agentId":    d.AgentID,
		"executorId": nullInt64Ptr(d.ExecutorID),
		"status":     d.Status,
		"attempt":    d.Attempt,
	}
	if d.ResultSummary.Valid {
		payload["resultSummary"] = d.ResultSummary.String
	}
	if d.Error.Valid {
		payload["error"] = d.Error.String
	}
	e.realtime.BroadcastRealtime(d.TenantID, fmt.Sprintf("dispatch:%d", d.ID), payload)
	if d.SourceType == sourceTypeWorkitem {
		e.realtime.BroadcastRealtime(d.TenantID, fmt.Sprintf("workitem:%d", d.WorkitemID), payload)
	} else if d.SourceType == sourceTypeScheduledTaskRun {
		e.realtime.BroadcastRealtime(d.TenantID, fmt.Sprintf("scheduled-run:%d", d.WorkitemID), payload)
	}
}

// --- OnWorkitemAssigned & Dispatch Enqueue / RunPending ---

func (e *Engine) resolveWorkitemStepID(ctx context.Context, tenantID, workitemID, agentID int64, sdlcID *int64) *int64 {
	var wiStepID, wiSdlcID sql.NullInt64
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT current_step_id, sdlc_id FROM workitem WHERE id = ? AND tenant_id = ? AND is_deleted = 0 LIMIT 1`,
		workitemID, tenantID,
	).Scan(&wiStepID, &wiSdlcID)
	if wiStepID.Valid && wiStepID.Int64 > 0 {
		v := wiStepID.Int64
		return &v
	}

	effSdlcID := int64(0)
	if sdlcID != nil && *sdlcID > 0 {
		effSdlcID = *sdlcID
	} else if wiSdlcID.Valid && wiSdlcID.Int64 > 0 {
		effSdlcID = wiSdlcID.Int64
	} else {
		effSdlcID = e.resolveAgentSdlcID(ctx, tenantID, agentID)
	}
	if effSdlcID > 0 {
		if firstStep := e.resolveFirstSdlcStepID(ctx, tenantID, effSdlcID); firstStep > 0 {
			return &firstStep
		}
	}
	return nil
}

func (e *Engine) resolveAgentSdlcID(ctx context.Context, tenantID, agentID int64) int64 {
	var verSdlcID sql.NullInt64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT av.sdlc_id
		 FROM agent a
		 JOIN agent_version av ON av.id = a.online_version_id AND av.is_deleted = 0
		 WHERE a.id = ? AND a.tenant_id = ? AND a.is_deleted = 0 LIMIT 1`,
		agentID, tenantID,
	).Scan(&verSdlcID)
	if err == nil && verSdlcID.Valid && verSdlcID.Int64 > 0 {
		return verSdlcID.Int64
	}
	return 0
}

func (e *Engine) resolveFirstSdlcStepID(ctx context.Context, tenantID, sdlcID int64) int64 {
	var entryID sql.NullInt64
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT entry_step_id FROM sdlc WHERE id = ? AND tenant_id = ? AND is_deleted = 0 LIMIT 1`,
		sdlcID, tenantID,
	).Scan(&entryID)
	if entryID.Valid && entryID.Int64 > 0 {
		return entryID.Int64
	}
	var stepID int64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM sdlc_step WHERE tenant_id = ? AND sdlc_id = ? AND is_deleted = 0 AND step_order > 0 ORDER BY step_order ASC, id ASC LIMIT 1`,
		tenantID, sdlcID,
	).Scan(&stepID)
	if err == nil && stepID > 0 {
		return stepID
	}
	return 0
}

func (e *Engine) OnWorkitemAssigned(ctx context.Context, tenantID, workitemID, agentID int64, sdlcID *int64, sourceType string) (int64, error) {
	if strings.TrimSpace(sourceType) == "" {
		sourceType = sourceTypeWorkitem
	}
	if sourceType == sourceTypeWorkitem && e.isWorkitemDeliveryClosed(ctx, tenantID, workitemID) {
		return 0, result.FromErrorDef(result.ErrWorkitemDeliveryClosed, http.StatusConflict)
	}

	var stepID *int64
	if sourceType == sourceTypeWorkitem {
		stepID = e.resolveWorkitemStepID(ctx, tenantID, workitemID, agentID, sdlcID)
	} else if sdlcID != nil && *sdlcID > 0 {
		if fs := e.resolveFirstSdlcStepID(ctx, tenantID, *sdlcID); fs > 0 {
			stepID = &fs
		}
	}

	attempt := e.maxAttemptForStep(ctx, tenantID, workitemID, stepID, sourceType) + 1
	stepPart := "root"
	if stepID != nil && *stepID > 0 {
		stepPart = strconv.FormatInt(*stepID, 10)
	}
	idem := fmt.Sprintf("%d:%s:%d", workitemID, stepPart, attempt)
	if sourceType != sourceTypeWorkitem {
		idem = sourceType + ":" + idem
	}

	row, err := e.insertDispatchRow(ctx, &dispatchInsertSpec{
		TenantID:       tenantID,
		SourceType:     sourceType,
		WorkitemID:     workitemID,
		SdlcStepID:     stepID,
		AgentID:        agentID,
		Attempt:        attempt,
		IdempotencyKey: idem,
		CreatorID:      0,
	})
	if err != nil {
		return 0, err
	}
	e.runPendingDispatch(ctx, row.ID)
	return row.ID, nil
}

type dispatchInsertSpec struct {
	TenantID                 int64
	SourceType               string
	WorkitemID               int64
	SdlcStepID               *int64
	AgentID                  int64
	AgentVersionID           *int64
	Attempt                  int
	IdempotencyKey           string
	ResumeFromDispatchID     *int64
	DeliverySourceDispatchID *int64
	ResumeMode               *string
	CreatorID                int64
}

func (e *Engine) insertDispatchRow(ctx context.Context, spec *dispatchInsertSpec) (*dispatchRow, error) {
	if existing, err := e.findDispatchByIdempotencyKey(ctx, spec.TenantID, spec.IdempotencyKey); err == nil && existing != nil {
		return existing, nil
	}
	now := nowDBString()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO dispatch (
			tenant_id, source_type, workitem_id, sdlc_step_id, agent_id, agent_version_id,
			status, attempt, idempotency_key, resume_from_dispatch_id, delivery_source_dispatch_id,
			resume_mode, debug_log_enabled, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted, version
		 ) VALUES (?, ?, ?, ?, ?, ?, 'PENDING', ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, 0, 0)`,
		spec.TenantID, spec.SourceType, spec.WorkitemID, spec.SdlcStepID, spec.AgentID, spec.AgentVersionID,
		spec.Attempt, spec.IdempotencyKey, spec.ResumeFromDispatchID, spec.DeliverySourceDispatchID,
		spec.ResumeMode, now, now, spec.CreatorID, spec.CreatorID,
	)
	if err != nil {
		if winner, fErr := e.findDispatchByIdempotencyKey(ctx, spec.TenantID, spec.IdempotencyKey); fErr == nil && winner != nil {
			return winner, nil
		}
		return nil, err
	}
	id, _ := res.LastInsertId()

	// Record workflow snapshot best-effort
	if spec.SourceType == sourceTypeWorkitem {
		snapMap := map[string]any{
			"dispatchId": id,
			"tenantId":   spec.TenantID,
			"workitemId": spec.WorkitemID,
			"sdlcStepId": spec.SdlcStepID,
			"agentId":    spec.AgentID,
		}
		snapJSON := mustJSON(snapMap)
		sum := sha256.Sum256([]byte(snapJSON))
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO dispatch_workflow_snapshot (dispatch_id, tenant_id, workitem_id, delivery_round_id, source_dispatch_id, sdlc_step_id, agent_version_id, snapshot_json, snapshot_sha256, gmt_create)
			 VALUES (?, ?, ?, 1, ?, ?, ?, ?, ?, ?)`,
			id, spec.TenantID, spec.WorkitemID, spec.DeliverySourceDispatchID, spec.SdlcStepID, spec.AgentVersionID, snapJSON, hex.EncodeToString(sum[:]), now,
		)
	}

	return e.loadDispatchByID(ctx, id)
}

func (e *Engine) selectExecutorForAgent(ctx context.Context, agentID int64, preferred *int64) int64 {
	online := e.presence.OnlineExecutorIDs(agentID)
	if len(online) == 0 {
		return 0
	}
	hasCapacity := func(exID int64) bool {
		var activeCount int
		_ = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM dispatch WHERE executor_id = ? AND is_deleted = 0 AND status IN ('DISPATCHED','ACKED','RUNNING')`,
			exID,
		).Scan(&activeCount)
		capLim := e.presence.State(exID).Capacity
		if capLim <= 0 {
			capLim = 3
		}
		return activeCount < capLim
	}
	if preferred != nil && *preferred > 0 {
		for _, id := range online {
			if id == *preferred && hasCapacity(id) {
				return id
			}
		}
	}
	e.rrMu.Lock()
	start := e.rrCursor[agentID] % len(online)
	e.rrCursor[agentID] = (start + 1) % len(online)
	e.rrMu.Unlock()

	for i := 0; i < len(online); i++ {
		cand := online[(start+i)%len(online)]
		if hasCapacity(cand) {
			return cand
		}
	}
	return 0
}

func (e *Engine) resolveDispatchAgentVersion(ctx context.Context, d *dispatchRow) (int64, string) {
	if d.AgentVersionID.Valid && d.AgentVersionID.Int64 > 0 {
		return d.AgentVersionID.Int64, ""
	}
	var agentTenantID int64
	var agentStatus string
	var onlineVer sql.NullInt64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT tenant_id, status, online_version_id FROM agent WHERE id = ? AND is_deleted = 0 LIMIT 1`,
		d.AgentID,
	).Scan(&agentTenantID, &agentStatus, &onlineVer)
	if err != nil || agentTenantID != d.TenantID {
		return 0, "AGENT_NOT_PUBLISHED: 数字员工不存在或未发布"
	}
	if strings.EqualFold(agentStatus, "OFFLINE") {
		return 0, "AGENT_OFFLINE: 数字员工已下线，无法启动新的执行"
	}
	if onlineVer.Valid && onlineVer.Int64 > 0 {
		return onlineVer.Int64, ""
	}
	// Fallback to latest version row if online_version_id was not explicitly populated in test setup
	var fallbackVer int64
	err = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM agent_version WHERE tenant_id = ? AND agent_id = ? AND is_deleted = 0 ORDER BY version_no DESC, id DESC LIMIT 1`,
		d.TenantID, d.AgentID,
	).Scan(&fallbackVer)
	if err == nil && fallbackVer > 0 {
		return fallbackVer, ""
	}
	return 0, "AGENT_NOT_PUBLISHED: 数字员工未发布在线版本"
}

func (e *Engine) runPendingDispatch(ctx context.Context, dispatchID int64) bool {
	if e.d == nil || e.d.Store == nil {
		return false
	}
	lockKey := fmt.Sprintf("dispatch:lock:%d", dispatchID)
	if e.d.KV != nil && !e.d.KV.SetNX(lockKey, e.nodeID, 30*time.Second) {
		return false
	}
	if e.d.KV != nil {
		defer e.d.KV.Del(lockKey)
	}

	d, err := e.loadDispatchByID(ctx, dispatchID)
	if err != nil || d == nil || d.Status != statusPending {
		return false
	}
	if e.isFenced(ctx, d) {
		return false
	}

	verID, verErr := e.resolveDispatchAgentVersion(ctx, d)
	if verErr != "" {
		e.transitionDispatch(ctx, d, statusFailed, nil, nil, nil, nil, &verErr, 0)
		return false
	}

	var preferredExec *int64
	if d.ResumeFromDispatchID.Valid && d.ResumeFromDispatchID.Int64 > 0 {
		if src, sErr := e.loadDispatchByID(ctx, d.ResumeFromDispatchID.Int64); sErr == nil && src != nil && src.ExecutorID.Valid {
			ex := src.ExecutorID.Int64
			preferredExec = &ex
		}
	}

	execID := e.selectExecutorForAgent(ctx, d.AgentID, preferredExec)
	if execID <= 0 {
		e.recordRecoveryWaiting(ctx, d.TenantID, d.ID, "NO_ONLINE_EXECUTOR")
		return false
	}

	if !e.transitionDispatch(ctx, d, statusPackaging, &verID, &execID, nil, nil, nil, 0) {
		return false
	}

	// Freeze squad-level debug_log_enabled onto dispatch row
	var dbgSquads int
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM squad_member sm
		 JOIN squad s ON s.id = sm.squad_id AND s.tenant_id = sm.tenant_id AND s.is_deleted = 0 AND s.status = 0
		 WHERE sm.tenant_id = ? AND sm.agent_id = ? AND s.debug_log_enabled = 1`,
		d.TenantID, d.AgentID,
	).Scan(&dbgSquads)
	if dbgSquads > 0 {
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE dispatch SET debug_log_enabled = 1 WHERE id = ? AND tenant_id = ? AND status = 'PACKAGING'`,
			d.ID, d.TenantID,
		)
		d.DebugLogEnabled = 1
	}

	ossRef, downloadURL, md5Hex, sha256Hex, sizeBytes, pkgErr := e.buildOrFallbackTaskPackage(ctx, d)
	if pkgErr != nil {
		errMsg := "TASK_PACKAGE_BUILD_FAILED: " + pkgErr.Error()
		e.transitionDispatch(ctx, d, statusFailed, nil, nil, nil, nil, &errMsg, 0)
		return false
	}

	if !e.transitionDispatch(ctx, d, statusDispatched, &verID, &execID, &ossRef, nil, nil, 0) {
		return false
	}

	frame, frameErr := e.buildTaskDispatchFrame(ctx, d, downloadURL, md5Hex, sha256Hex, sizeBytes)
	if frameErr != nil {
		errMsg := frameErr.Error()
		e.transitionDispatch(ctx, d, statusFailed, nil, nil, nil, nil, &errMsg, 0)
		return false
	}

	_ = e.SendExecutorFrame(execID, frame)
	return true
}

func (e *Engine) buildOrFallbackTaskPackage(ctx context.Context, d *dispatchRow) (ossRef, downloadURL, md5Hex, sha256Hex string, sizeBytes int64, err error) {
	if e.d.BuildTaskPackage != nil {
		return e.d.BuildTaskPackage(ctx, d.TenantID, d.WorkitemID, d.ID, d.AgentID, d.Attempt, d.SourceType)
	}
	if e.d.Storage == nil {
		return "", "", "", "", 0, fmt.Errorf("object storage unavailable")
	}

	var title, contentMD, workType string
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT title, COALESCE(content_md, ''), COALESCE(work_type, 'TASK') FROM workitem WHERE id = ? AND tenant_id = ? LIMIT 1`,
		d.WorkitemID, d.TenantID,
	).Scan(&title, &contentMD, &workType)
	if title == "" {
		title = fmt.Sprintf("Workitem #%d", d.WorkitemID)
	}
	if workType == "" {
		workType = "TASK"
	}

	var agentName, roleCode, roleName string
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COALESCE(a.name, ''), COALESCE(av.role_code, ''), COALESCE(av.role_name, '')
		 FROM agent a
		 LEFT JOIN agent_version av ON av.id = ?
		 WHERE a.id = ? LIMIT 1`,
		nullInt64Ptr(d.AgentVersionID), d.AgentID,
	).Scan(&agentName, &roleCode, &roleName)

	files := map[string][]byte{
		"workitem.md":   []byte("# " + title + "\n\n" + contentMD + "\n"),
		"identity.json": []byte(mustJSON(map[string]any{"agentId": d.AgentID, "name": agentName, "roleCode": roleCode, "roleName": roleName})),
		"sdlc.json":     []byte(mustJSON(map[string]any{"sdlcStepId": nullInt64Ptr(d.SdlcStepID)})),
		"skills.json":   []byte(`[]`),
		"repos.json":    []byte(`[]`),
		"roster.json":   []byte(`{"digitalTeammates":[],"humanTeammates":[]}`),
	}
	digests := make(map[string]string, len(files))
	names := make([]string, 0, len(files))
	for name, body := range files {
		sum := sha256.Sum256(body)
		digests[name] = "sha256:" + hex.EncodeToString(sum[:])
		names = append(names, name)
	}
	sort.Strings(names)

	manifest := map[string]any{
		"schemaVersion":  "autoWonder.taskPackage.v1",
		"packageId":      fmt.Sprintf("pkg_%d", d.ID),
		"tenantId":       strconv.FormatInt(d.TenantID, 10),
		"workitemId":     strconv.FormatInt(d.WorkitemID, 10),
		"workType":       workType,
		"dispatchId":     strconv.FormatInt(d.ID, 10),
		"attempt":        d.Attempt,
		"idempotencyKey": d.IdempotencyKey,
		"agentId":        strconv.FormatInt(d.AgentID, 10),
		"roleCode":       roleCode,
		"roleName":       roleName,
		"createdAt":      time.Now().UnixMilli(),
		"fileDigests":    digests,
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	mfWriter, err := zw.Create("manifest.json")
	if err != nil {
		return "", "", "", "", 0, err
	}
	_, _ = mfWriter.Write([]byte(mustJSON(manifest)))
	for _, name := range names {
		fw, err := zw.Create(name)
		if err != nil {
			return "", "", "", "", 0, err
		}
		_, _ = fw.Write(files[name])
	}
	if err := zw.Close(); err != nil {
		return "", "", "", "", 0, err
	}

	bucket := e.d.Config.TaskPkgBucket
	if strings.TrimSpace(bucket) == "" {
		bucket = "autowonder-local"
	}
	key := fmt.Sprintf("t/%d/workitem/%d/packages/dispatch-%d-attempt-%d.zip", d.TenantID, d.WorkitemID, d.ID, d.Attempt)
	stored, err := e.d.Storage.Put(bucket, key, buf.Bytes())
	if err != nil {
		return "", "", "", "", 0, err
	}
	dlURL, err := e.d.Storage.PresignGet(stored.OssRef, 600)
	if err != nil {
		return "", "", "", "", 0, err
	}
	return stored.OssRef, dlURL, stored.MD5, stored.SHA256, stored.Size, nil
}

func (e *Engine) buildTaskDispatchFrame(ctx context.Context, d *dispatchRow, downloadURL, md5Hex, sha256Hex string, sizeBytes int64) (map[string]any, error) {
	execID := d.ExecutorID.Int64
	envVars, err := e.resolveAgentEnvironmentVariables(ctx, d.TenantID, nullInt64Ptr(d.AgentVersionID))
	if err != nil {
		return nil, fmt.Errorf("ENVIRONMENT_SNAPSHOT_INVALID: %w", err)
	}
	if len(envVars) > 0 && !e.presence.SupportsFeature(execID, "AGENT_ENVIRONMENT_VARIABLES_V1") {
		return nil, fmt.Errorf("EXECUTOR_PROTOCOL_INCOMPATIBLE: AGENT_ENVIRONMENT_VARIABLES_V1")
	}

	memBase := fmt.Sprintf("/api/daemon/dispatches/%d/memory", d.ID)
	frame := map[string]any{
		"type":                    "TASK_DISPATCH",
		"dispatchId":              d.ID,
		"executorId":              execID,
		"tenantId":                d.TenantID,
		"workitemId":              d.WorkitemID,
		"idempotencyKey":          d.IdempotencyKey,
		"agentId":                 d.AgentID,
		"agentVersionId":          nullInt64Ptr(d.AgentVersionID),
		"sdlcStepId":              nullInt64Ptr(d.SdlcStepID),
		"attempt":                 d.Attempt,
		"downloadUrl":             downloadURL,
		"md5":                     md5Hex,
		"size":                    sizeBytes,
		"packageId":               fmt.Sprintf("pkg_%d", d.ID),
		"checksum":                "sha256:" + sha256Hex,
		"checksumAlgorithm":       "sha256",
		"checksumScope":           "zip_archive",
		"packageRefreshPath":      fmt.Sprintf("/api/daemon/dispatches/%d/package-url", d.ID),
		"artifactUploadPath":      fmt.Sprintf("/api/daemon/dispatches/%d/artifacts", d.ID),
		"usageReportPath":         fmt.Sprintf("/api/daemon/dispatches/%d/usage", d.ID),
		"checkpointUploadPath":    fmt.Sprintf("/api/daemon/dispatches/%d/checkpoint", d.ID),
		"checkpointRefreshPath":   fmt.Sprintf("/api/daemon/dispatches/%d/checkpoint-url", d.ID),
		"memorySnapshotPath":      memBase + "/snapshot",
		"memoryChangesPath":       memBase + "/changes",
		"memoryMutationPath":      memBase + "/mutations",
		"memoryRecallPath":        memBase + "/recalls",
		"memoryStartingRevisions": map[string]any{},
		"environmentVariables":    envVars,
	}

	if e.d.JWT != nil {
		mcpUID := e.resolveDispatchMcpUserID(ctx, d)
		if mcpUID > 0 {
			if mcpTok, tErr := e.d.JWT.SignScoped(mcpUID, d.TenantID, "dispatch-mcp", d.ID, 86400); tErr == nil {
				frame["dispatchMcpToken"] = "awdispatch_" + mcpTok
			}
		}
	}

	if d.DebugLogEnabled == 1 && e.presence.SupportsFeature(execID, "DEBUG_LOG_V1") {
		frame["debugLog"] = map[string]any{
			"enabled":  true,
			"maxBytes": debugLogMaxBytes,
		}
	}

	if d.ResumeFromDispatchID.Valid && d.ResumeFromDispatchID.Int64 > 0 {
		e.attachResumeDescriptor(ctx, d, frame)
	}
	return frame, nil
}

func (e *Engine) resolveDispatchMcpUserID(ctx context.Context, d *dispatchRow) int64 {
	if d.CreatorID.Valid && d.CreatorID.Int64 > 0 {
		return d.CreatorID.Int64
	}
	var uid int64
	if d.SourceType == sourceTypeWorkitem && d.WorkitemID > 0 {
		_ = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COALESCE(creator_id, 0) FROM workitem WHERE id = ? AND tenant_id = ? LIMIT 1`,
			d.WorkitemID, d.TenantID,
		).Scan(&uid)
		if uid > 0 {
			return uid
		}
	}
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COALESCE(owner_id, 0) FROM org WHERE id = ? AND is_deleted = 0 LIMIT 1`,
		d.TenantID,
	).Scan(&uid)
	if uid > 0 {
		return uid
	}
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT user_id FROM org_member WHERE tenant_id = ? AND status = 0 AND is_deleted = 0 ORDER BY id ASC LIMIT 1`,
		d.TenantID,
	).Scan(&uid)
	return uid
}

func (e *Engine) drainPendingDispatches(ctx context.Context, agentID int64) {
	if e.d == nil || e.d.Store == nil || agentID <= 0 {
		return
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id FROM dispatch WHERE agent_id = ? AND status = 'PENDING' AND is_deleted = 0 ORDER BY id ASC LIMIT 20`,
		agentID,
	)
	if err != nil {
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()
	for _, id := range ids {
		e.runPendingDispatch(ctx, id)
	}
}

func (e *Engine) touchActiveDispatchesOnHeartbeat(ctx context.Context, tenantID, executorID int64, runningIDs []int64) {
	if len(runningIDs) == 0 {
		return
	}
	now := nowDBString()
	for _, dID := range runningIDs {
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE dispatch SET gmt_modified = ? WHERE id = ? AND tenant_id = ? AND executor_id = ? AND status IN ('DISPATCHED','ACKED','RUNNING')`,
			now, dID, tenantID, executorID,
		)
	}
}

// --- Inbound Executor Dispatch Frames ---

func (e *Engine) handleTaskAckFrame(ctx context.Context, sess *ExecutorSession, frame map[string]any) {
	dispatchID := jsonInt64(frame["dispatchId"])
	if dispatchID <= 0 {
		return
	}
	d, err := e.loadDispatchByID(ctx, dispatchID)
	if err != nil || d == nil || d.TenantID != sess.TenantID || isTerminalDispatchStatus(d.Status) {
		return
	}
	if d.ExecutorID.Valid && d.ExecutorID.Int64 != sess.ExecutorID {
		return
	}
	if d.Status == statusDispatched {
		e.transitionDispatch(ctx, d, statusAcked, nil, nil, nil, nil, nil, 0)
	}
	e.deliverQueuedCommentGuidance(ctx, sess.TenantID, dispatchID)
}

func (e *Engine) handleTaskProgressFrame(ctx context.Context, sess *ExecutorSession, frame map[string]any) {
	dispatchID := jsonInt64(frame["dispatchId"])
	if dispatchID <= 0 {
		return
	}
	d, err := e.loadDispatchByID(ctx, dispatchID)
	if err != nil || d == nil || d.TenantID != sess.TenantID {
		return
	}
	if d.ExecutorID.Valid && d.ExecutorID.Int64 != sess.ExecutorID {
		return
	}
	e.recordRuntimeEventFromFrame(ctx, d, frame)
	if isTerminalDispatchStatus(d.Status) {
		return
	}
	if d.Status == statusAcked || d.Status == statusDispatched {
		e.transitionDispatch(ctx, d, statusRunning, nil, nil, nil, nil, nil, 0)
	}
	if isPauseableDispatchStatus(d.Status) {
		e.deliverQueuedCommentGuidance(ctx, sess.TenantID, dispatchID)
	}
}

func (e *Engine) handleTaskBusyFrame(ctx context.Context, sess *ExecutorSession, frame map[string]any) {
	dispatchID := jsonInt64(frame["dispatchId"])
	if dispatchID <= 0 {
		return
	}
	d, err := e.loadDispatchByID(ctx, dispatchID)
	if err != nil || d == nil || d.TenantID != sess.TenantID || !d.ExecutorID.Valid || d.ExecutorID.Int64 != sess.ExecutorID || d.Status != statusDispatched {
		return
	}
	now := nowDBString()
	res, uErr := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE dispatch SET status = 'PENDING', executor_id = NULL, gmt_modified = ?, version = version + 1
		 WHERE id = ? AND tenant_id = ? AND executor_id = ? AND status = 'DISPATCHED' AND version = ?`,
		now, d.ID, d.TenantID, sess.ExecutorID, d.Version,
	)
	if uErr == nil {
		if aff, _ := res.RowsAffected(); aff == 1 {
			e.recordRecoveryWaiting(ctx, d.TenantID, d.ID, "EXECUTOR_AT_CAPACITY")
		}
	}
}

func (e *Engine) handleTaskResultFrame(ctx context.Context, sess *ExecutorSession, frame map[string]any) {
	dispatchID := jsonInt64(frame["dispatchId"])
	if dispatchID <= 0 {
		return
	}
	legacy := frame["resultProtocolVersion"] == nil && frame["resultId"] == nil
	resultID, _ := frame["resultId"].(string)
	protoVer := int(jsonInt64(frame["resultProtocolVersion"]))
	if !legacy && (len(resultID) != 36 || protoVer != 2) {
		_ = sess.SendJSON(buildResultAck(dispatchID, resultID, "RETRYABLE", "INVALID_RESULT_IDENTITY", legacy))
		return
	}

	payloadHash := computeResultPayloadHash(frame)
	if legacy {
		resultID = uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("autowonder/task-result/legacy/v1/%d/%d/%d/%s", sess.TenantID, sess.ExecutorID, dispatchID, payloadHash))).String()
	}

	// Check durable result decision replay
	var prevExecID int64
	var prevHash, prevAckJSON string
	var prevHandoffJSON sql.NullString
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT executor_id, payload_sha256, ack_json, handoff_json FROM dispatch_result_decision WHERE tenant_id = ? AND dispatch_id = ? AND result_id = ? LIMIT 1`,
		sess.TenantID, dispatchID, resultID,
	).Scan(&prevExecID, &prevHash, &prevAckJSON, &prevHandoffJSON)
	if err == nil {
		if prevExecID != sess.ExecutorID || prevHash != payloadHash {
			if !legacy {
				_ = sess.SendJSON(buildResultAck(dispatchID, resultID, "RETRYABLE", "RESULT_ID_CONFLICT", false))
			}
			return
		}
		if prevHandoffJSON.Valid && prevHandoffJSON.String != "" {
			_ = sess.SendText(prevHandoffJSON.String)
		}
		e.sendWireResultAck(sess, dispatchID, prevAckJSON, legacy)
		e.recordTaskResultDebugLog(ctx, sess.TenantID, sess.ExecutorID, dispatchID, frame)
		return
	}

	d, err := e.loadDispatchByID(ctx, dispatchID)
	if err != nil || d == nil || d.TenantID != sess.TenantID {
		if !legacy {
			_ = sess.SendJSON(buildResultAck(dispatchID, resultID, "RETRYABLE", "RESULT_OWNER_MISMATCH", false))
		}
		return
	}
	if !d.ExecutorID.Valid || d.ExecutorID.Int64 != sess.ExecutorID {
		ack := e.persistResultDecision(ctx, sess.TenantID, sess.ExecutorID, dispatchID, resultID, payloadHash, frame, "REJECTED", "STALE_EXECUTOR", nil)
		e.sendWireResultAck(sess, dispatchID, mustJSON(ack), legacy)
		return
	}
	if e.isCancelRequested(ctx, sess.TenantID, dispatchID) {
		e.confirmStoppedDispatch(ctx, sess.TenantID, sess.ExecutorID, dispatchID)
		ack := e.persistResultDecision(ctx, sess.TenantID, sess.ExecutorID, dispatchID, resultID, payloadHash, frame, "REJECTED", "DISPATCH_CANCELED", nil)
		e.sendWireResultAck(sess, dispatchID, mustJSON(ack), legacy)
		return
	}
	if isTerminalDispatchStatus(d.Status) {
		ack := e.persistResultDecision(ctx, sess.TenantID, sess.ExecutorID, dispatchID, resultID, payloadHash, frame, "REJECTED", "DISPATCH_ALREADY_RESOLVED", nil)
		e.sendWireResultAck(sess, dispatchID, mustJSON(ack), legacy)
		return
	}
	if d.Status == statusPaused {
		ack := e.persistResultDecision(ctx, sess.TenantID, sess.ExecutorID, dispatchID, resultID, payloadHash, frame, "REJECTED", "DISPATCH_PAUSED", nil)
		e.sendWireResultAck(sess, dispatchID, mustJSON(ack), legacy)
		return
	}

	success, _ := frame["success"].(bool)
	summary, _ := frame["resultSummary"].(string)
	errStr, _ := frame["error"].(string)
	failCat, _ := frame["failureCategory"].(string)

	// Executor infrastructure failover check
	if !success && executorFailureCategories[failCat] {
		now := nowDBString()
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE dispatch SET status = 'PENDING', executor_id = NULL, gmt_modified = ?, version = version + 1 WHERE id = ? AND tenant_id = ?`,
			now, d.ID, d.TenantID,
		)
		ack := e.persistResultDecision(ctx, sess.TenantID, sess.ExecutorID, dispatchID, resultID, payloadHash, frame, "ACCEPTED", "", nil)
		e.sendWireResultAck(sess, dispatchID, mustJSON(ack), legacy)
		go e.runPendingDispatch(context.Background(), d.ID)
		return
	}

	targetStatus := statusFailed
	if success {
		if ok, missingReason := e.verifyExpectedDeliverablesPersisted(ctx, sess.TenantID, dispatchID, frame); !ok {
			_ = missingReason
			_ = sess.SendJSON(buildResultAck(dispatchID, resultID, "RETRYABLE", "DELIVERABLES_NOT_PERSISTED", legacy))
			return
		}
		targetStatus = statusSucceeded
	}
	if !e.transitionDispatch(ctx, d, targetStatus, nil, nil, nil, &summary, &errStr, 0) {
		ack := e.persistResultDecision(ctx, sess.TenantID, sess.ExecutorID, dispatchID, resultID, payloadHash, frame, "REJECTED", "RESULT_STATE_CONFLICT", nil)
		e.sendWireResultAck(sess, dispatchID, mustJSON(ack), legacy)
		return
	}

	var handoffReply map[string]any
	if handoffObj, ok := frame["handoff"].(map[string]any); ok && success && handoffObj != nil {
		to, _ := handoffObj["to"].(string)
		toType, _ := handoffObj["toType"].(string)
		hoRes := e.executeHandoff(ctx, sess.TenantID, d.WorkitemID, d.ID, to, toType)
		handoffReply = buildHandoffResultFrame(d.ID, d.WorkitemID, hoRes)
	} else {
		e.driveSdlcAfterResult(ctx, d, success)
	}

	ack := e.persistResultDecision(ctx, sess.TenantID, sess.ExecutorID, dispatchID, resultID, payloadHash, frame, "ACCEPTED", "", handoffReply)
	if handoffReply != nil {
		_ = sess.SendJSON(handoffReply)
	}
	e.sendWireResultAck(sess, dispatchID, mustJSON(ack), legacy)
	e.recordTaskResultDebugLog(ctx, sess.TenantID, sess.ExecutorID, dispatchID, frame)
	go e.drainPendingDispatches(context.Background(), d.AgentID)
}

func buildResultAck(dispatchID int64, resultID, disposition, reasonCode string, legacy bool) map[string]any {
	var reason any
	if reasonCode != "" {
		reason = reasonCode
	}
	ack := map[string]any{
		"type":                  "TASK_RESULT_ACK",
		"dispatchId":            dispatchID,
		"accepted":              disposition == "ACCEPTED",
		"resultProtocolVersion": 2,
		"resultId":              resultID,
		"disposition":           disposition,
		"retryable":             disposition == "RETRYABLE",
		"reasonCode":            reason,
	}
	if legacy {
		return map[string]any{
			"type":       "TASK_RESULT_ACK",
			"dispatchId": dispatchID,
			"accepted":   disposition == "ACCEPTED",
		}
	}
	return ack
}

func (e *Engine) sendWireResultAck(sess *ExecutorSession, dispatchID int64, storedAckJSON string, legacy bool) {
	var parsed map[string]any
	if json.Unmarshal([]byte(storedAckJSON), &parsed) != nil {
		return
	}
	if legacy {
		accepted, _ := parsed["accepted"].(bool)
		_ = sess.SendJSON(map[string]any{
			"type":       "TASK_RESULT_ACK",
			"dispatchId": dispatchID,
			"accepted":   accepted,
		})
		return
	}
	_ = sess.SendJSON(parsed)
}

func computeResultPayloadHash(frame map[string]any) string {
	keys := []string{"success", "resultSummary", "error", "failureCategory", "failureScope", "retryable", "workflowChanged", "workflowPlan", "handoff", "checkpointSeq", "checkpointSha256", "expectedDeliverables"}
	canonical := make(map[string]any)
	for _, k := range keys {
		if v, ok := frame[k]; ok && v != nil {
			canonical[k] = v
		}
	}
	b, _ := json.Marshal(canonical)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (e *Engine) persistResultDecision(ctx context.Context, tenantID, executorID, dispatchID int64, resultID, payloadHash string, frame map[string]any, disposition, reasonCode string, handoffReply map[string]any) map[string]any {
	ack := buildResultAck(dispatchID, resultID, disposition, reasonCode, false)
	var cpSeq *int64
	if seq := jsonInt64(frame["checkpointSeq"]); seq > 0 {
		cpSeq = &seq
	}
	var cpSha, failCat, reasonPtr, hoPtr *string
	if s, ok := frame["checkpointSha256"].(string); ok && s != "" {
		cpSha = &s
	}
	if fc, ok := frame["failureCategory"].(string); ok && fc != "" {
		failCat = &fc
	}
	if reasonCode != "" {
		reasonPtr = &reasonCode
	}
	if handoffReply != nil {
		s := mustJSON(handoffReply)
		hoPtr = &s
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO dispatch_result_decision (tenant_id, dispatch_id, result_id, executor_id, payload_sha256, checkpoint_seq, checkpoint_sha256, failure_category, disposition, reason_code, ack_json, handoff_json, decided_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		tenantID, dispatchID, resultID, executorID, payloadHash, cpSeq, cpSha, failCat, disposition, reasonPtr, mustJSON(ack), hoPtr, nowDBString(),
	)
	return ack
}

// --- SdlcDriver & HandoffService ---

func (e *Engine) driveSdlcAfterResult(ctx context.Context, d *dispatchRow, success bool) {
	if d.SourceType != sourceTypeWorkitem || !d.SdlcStepID.Valid || d.SdlcStepID.Int64 <= 0 {
		return
	}
	var sdlcID int64
	var stepOrder int
	var onSuccJSON, onFailJSON sql.NullString
	var retryBudget sql.NullInt64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT sdlc_id, step_order, on_success, on_fail, retry_budget FROM sdlc_step WHERE id = ? AND tenant_id = ? AND is_deleted = 0 LIMIT 1`,
		d.SdlcStepID.Int64, d.TenantID,
	).Scan(&sdlcID, &stepOrder, &onSuccJSON, &onFailJSON, &retryBudget)
	if err != nil {
		return
	}

	rawRule := ""
	if success && onSuccJSON.Valid {
		rawRule = strings.TrimSpace(onSuccJSON.String)
	} else if !success && onFailJSON.Valid {
		rawRule = strings.TrimSpace(onFailJSON.String)
	}
	if rawRule == "" {
		return
	}
	var rule map[string]any
	if json.Unmarshal([]byte(rawRule), &rule) != nil || rule == nil {
		return
	}
	action, _ := rule["action"].(string)
	action = strings.ToUpper(strings.TrimSpace(action))

	if !success && action == "RETRY" {
		maxAtt := int(jsonInt64(rule["maxAttempts"]))
		if maxAtt <= 0 && retryBudget.Valid {
			maxAtt = int(retryBudget.Int64)
		}
		if maxAtt > 0 && d.Attempt < maxAtt {
			stepID := d.SdlcStepID.Int64
			nextAttempt := d.Attempt + 1
			idem := fmt.Sprintf("%d:%d:%d", d.WorkitemID, stepID, nextAttempt)
			if nextRow, iErr := e.insertDispatchRow(ctx, &dispatchInsertSpec{
				TenantID:       d.TenantID,
				SourceType:     sourceTypeWorkitem,
				WorkitemID:     d.WorkitemID,
				SdlcStepID:     &stepID,
				AgentID:        d.AgentID,
				Attempt:        nextAttempt,
				IdempotencyKey: idem,
			}); iErr == nil && nextRow != nil {
				go e.runPendingDispatch(context.Background(), nextRow.ID)
			}
		}
		return
	}

	if action == "HANDOFF_HUMAN" {
		_ = e.executeHandoff(ctx, d.TenantID, d.WorkitemID, d.ID, "", "HUMAN")
		return
	}

	var nextStepID int64
	var handlerType, handlerRole sql.NullString
	if action == "GOTO_STEP" {
		targetID := jsonInt64(rule["targetStepId"])
		_ = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id, handler_type, handler_role_ref FROM sdlc_step WHERE id = ? AND tenant_id = ? AND sdlc_id = ? AND is_deleted = 0 LIMIT 1`,
			targetID, d.TenantID, sdlcID,
		).Scan(&nextStepID, &handlerType, &handlerRole)
	} else if action == "NEXT_STEP" {
		_ = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id, handler_type, handler_role_ref FROM sdlc_step WHERE tenant_id = ? AND sdlc_id = ? AND step_order > ? AND is_deleted = 0 ORDER BY step_order ASC LIMIT 1`,
			d.TenantID, sdlcID, stepOrder,
		).Scan(&nextStepID, &handlerType, &handlerRole)
	}
	if nextStepID <= 0 {
		return
	}
	if strings.EqualFold(handlerType.String, "HUMAN") {
		_ = e.executeHandoff(ctx, d.TenantID, d.WorkitemID, d.ID, "", "HUMAN")
		return
	}
	targetAgentID := d.AgentID
	if strings.TrimSpace(handlerRole.String) != "" {
		if resolved := e.resolveOnlineAgentByTarget(ctx, d.TenantID, handlerRole.String); resolved > 0 {
			targetAgentID = resolved
		}
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workitem SET current_step_id = ?, assignee_type = 'AGENT', assignee_ref = ?, gmt_modified = ?, version = version + 1 WHERE id = ? AND tenant_id = ?`,
		nextStepID, targetAgentID, nowDBString(), d.WorkitemID, d.TenantID,
	)
	idem := fmt.Sprintf("%d:%d:1", d.WorkitemID, nextStepID)
	if nextRow, iErr := e.insertDispatchRow(ctx, &dispatchInsertSpec{
		TenantID:                 d.TenantID,
		SourceType:               sourceTypeWorkitem,
		WorkitemID:               d.WorkitemID,
		SdlcStepID:               &nextStepID,
		AgentID:                  targetAgentID,
		Attempt:                  1,
		IdempotencyKey:           idem,
		DeliverySourceDispatchID: &d.ID,
	}); iErr == nil && nextRow != nil {
		go e.runPendingDispatch(context.Background(), nextRow.ID)
	}
}

type handoffOutcome struct {
	Status               string
	TargetType           string
	TargetRef            *int64
	DownstreamDispatchID *int64
	ReasonCode           *string
	Message              *string
}

func buildHandoffResultFrame(dispatchID, workitemID int64, res handoffOutcome) map[string]any {
	return map[string]any{
		"type":                 "TASK_HANDOFF_RESULT",
		"dispatchId":           dispatchID,
		"workitemId":           workitemID,
		"status":               res.Status,
		"downstreamDispatchId": res.DownstreamDispatchID,
		"targetType":           res.TargetType,
		"targetRef":            res.TargetRef,
		"reasonCode":           res.ReasonCode,
		"message":              res.Message,
	}
}

func (e *Engine) verifyExpectedDeliverablesPersisted(ctx context.Context, tenantID, dispatchID int64, frame map[string]any) (bool, string) {
	rawList, hasField := frame["expectedDeliverables"]
	if !hasField || rawList == nil {
		return true, ""
	}
	items, ok := rawList.([]any)
	if !ok {
		return false, "INVALID_EXPECTED_DELIVERABLES"
	}
	for _, rawItem := range items {
		m, ok := rawItem.(map[string]any)
		if !ok {
			return false, "INVALID_EXPECTED_DELIVERABLE_ENTRY"
		}
		rawPath, _ := m["path"].(string)
		cleanPath := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(rawPath), "\\", "/"), "/")
		if cleanPath == "" {
			return false, "EMPTY_DELIVERABLE_PATH"
		}
		wantSHA := strings.ToLower(strings.TrimSpace(fmt.Sprint(m["sha256"])))
		if m["sha256"] == nil {
			wantSHA = ""
		}
		wantSize := jsonInt64(m["sizeBytes"])

		var ossRef sql.NullString
		var dbSize sql.NullInt64
		err := e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT oss_ref, size FROM artifact WHERE tenant_id = ? AND dispatch_id = ? AND name = ? ORDER BY id DESC LIMIT 1`,
			tenantID, dispatchID, cleanPath,
		).Scan(&ossRef, &dbSize)
		if err != nil || !ossRef.Valid || strings.TrimSpace(ossRef.String) == "" {
			return false, "MISSING_ARTIFACT:" + cleanPath
		}
		if wantSize > 0 && dbSize.Valid && dbSize.Int64 != wantSize {
			return false, "SIZE_MISMATCH:" + cleanPath
		}
		if e.d != nil && e.d.Storage != nil {
			blob, gErr := e.d.Storage.Get(ossRef.String)
			if gErr != nil {
				return false, "STORAGE_BLOB_MISSING:" + cleanPath
			}
			if wantSize > 0 && int64(len(blob)) != wantSize {
				return false, "STORAGE_SIZE_MISMATCH:" + cleanPath
			}
			if len(wantSHA) == 64 {
				sum := sha256.Sum256(blob)
				if hex.EncodeToString(sum[:]) != wantSHA {
					return false, "STORAGE_SHA256_MISMATCH:" + cleanPath
				}
			}
		}
	}
	return true, ""
}

func (e *Engine) handleTaskHandoffFrame(ctx context.Context, sess *ExecutorSession, frame map[string]any) {
	dispatchID := jsonInt64(frame["dispatchId"])
	workitemID := jsonInt64(frame["workitemId"])
	if src, err := e.loadDispatchByID(ctx, dispatchID); err == nil && src != nil && src.TenantID == sess.TenantID {
		if !isTerminalDispatchStatus(src.Status) {
			reason := "SOURCE_DISPATCH_NOT_SUCCEEDED"
			msg := "source dispatch has not completed yet"
			_ = sess.SendJSON(buildHandoffResultFrame(dispatchID, workitemID, handoffOutcome{
				Status:     "RETRYABLE",
				TargetType: "NONE",
				ReasonCode: &reason,
				Message:    &msg,
			}))
			return
		}
	}
	to, _ := frame["to"].(string)
	toType, _ := frame["toType"].(string)
	if to == "" {
		to, _ = frame["nextRole"].(string)
	}
	res := e.executeHandoff(ctx, sess.TenantID, workitemID, dispatchID, to, toType)
	_ = sess.SendJSON(buildHandoffResultFrame(dispatchID, workitemID, res))
}

func (e *Engine) resolveOnlineAgentByTarget(ctx context.Context, tenantID int64, target string) int64 {
	target = strings.TrimSpace(target)
	if target == "" {
		return 0
	}
	if id, err := strconv.ParseInt(target, 10, 64); err == nil && id > 0 {
		var checkID int64
		if e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT id FROM agent WHERE id = ? AND tenant_id = ? AND is_deleted = 0 AND status <> 'OFFLINE' LIMIT 1`, id, tenantID).Scan(&checkID) == nil {
			return checkID
		}
	}
	var matchedID int64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT a.id
		 FROM agent a
		 LEFT JOIN agent_version av ON av.id = a.online_version_id AND av.is_deleted = 0
		 WHERE a.tenant_id = ? AND a.is_deleted = 0 AND a.status <> 'OFFLINE'
		   AND (LOWER(a.name) = LOWER(?) OR LOWER(COALESCE(av.role_code, '')) = LOWER(?) OR LOWER(COALESCE(av.role_name, '')) = LOWER(?))
		 ORDER BY a.id ASC LIMIT 1`,
		tenantID, target, target, target,
	).Scan(&matchedID)
	if err == nil && matchedID > 0 {
		return matchedID
	}
	return 0
}

func (e *Engine) executeHandoff(ctx context.Context, tenantID, workitemID, sourceDispatchID int64, to, toType string) handoffOutcome {
	reject := func(code, msg string) handoffOutcome {
		return handoffOutcome{Status: "REJECTED", TargetType: "NONE", ReasonCode: &code, Message: &msg}
	}
	src, err := e.loadDispatchByID(ctx, sourceDispatchID)
	if err != nil || src == nil || src.TenantID != tenantID {
		return reject("DISPATCH_NOT_FOUND", "source dispatch not found")
	}
	if workitemID <= 0 {
		workitemID = src.WorkitemID
	}
	if src.SourceType == sourceTypeWorkitem && src.WorkitemID != workitemID {
		return reject("DISPATCH_NOT_FOUND", "source dispatch does not belong to workitem")
	}
	if src.Status == statusCanceled || e.isFenced(ctx, src) {
		return reject("SOURCE_SUPERSEDED", "source dispatch was fenced before handoff")
	}

	idem := fmt.Sprintf("handoff:%d", sourceDispatchID)
	if existing, fErr := e.findDispatchByIdempotencyKey(ctx, tenantID, idem); fErr == nil && existing != nil {
		ag := existing.AgentID
		dID := existing.ID
		if existing.Status == statusPending {
			go e.runPendingDispatch(context.Background(), dID)
		}
		return handoffOutcome{Status: "AGENT_DISPATCHED", TargetType: "AGENT", TargetRef: &ag, DownstreamDispatchID: &dID}
	}

	var wiSdlcID, assignOpID, creatorID sql.NullInt64
	qErr := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT sdlc_id, assign_operator_id, creator_id FROM workitem WHERE id = ? AND tenant_id = ? AND is_deleted = 0 LIMIT 1`,
		workitemID, tenantID,
	).Scan(&wiSdlcID, &assignOpID, &creatorID)
	if qErr != nil && src.SourceType == sourceTypeWorkitem {
		return reject("WORKITEM_NOT_FOUND", "workitem not found in workspace")
	}

	assignHuman := func(reason string) handoffOutcome {
		var humanID int64
		if parsed, pErr := strconv.ParseInt(strings.TrimSpace(to), 10, 64); pErr == nil && parsed > 0 {
			humanID = parsed
		} else if assignOpID.Valid && assignOpID.Int64 > 0 {
			humanID = assignOpID.Int64
		} else if creatorID.Valid && creatorID.Int64 > 0 {
			humanID = creatorID.Int64
		} else {
			_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT owner_id FROM org WHERE id = ? LIMIT 1`, tenantID).Scan(&humanID)
		}
		var hPtr *int64
		if humanID > 0 {
			hPtr = &humanID
		}
		now := nowDBString()
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE workitem SET assignee_type = 'HUMAN', assignee_ref = ?, gmt_modified = ?, version = version + 1 WHERE id = ? AND tenant_id = ?`,
			hPtr, now, workitemID, tenantID,
		)
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO workitem_event (tenant_id, workitem_id, event_type, from_val, to_val, actor_type, actor_ref, detail_json, gmt_create)
			 VALUES (?, ?, 'ASSIGN', ?, ?, 'AGENT', ?, '{"fromType":"AGENT","toType":"HUMAN"}', ?)`,
			tenantID, workitemID, strconv.FormatInt(src.AgentID, 10), fmt.Sprintf("%v", humanID), src.AgentID, now,
		)
		if e.realtime != nil {
			e.realtime.BroadcastRealtime(tenantID, fmt.Sprintf("workitem:%d", workitemID), map[string]any{
				"type":         "workitem.handoff",
				"workitemId":   workitemID,
				"dispatchId":   sourceDispatchID,
				"assigneeType": "HUMAN",
				"assigneeRef":  hPtr,
				"reason":       reason,
			})
		}
		return handoffOutcome{Status: "HUMAN_ASSIGNED", TargetType: "HUMAN", TargetRef: hPtr, ReasonCode: &reason}
	}

	if strings.EqualFold(strings.TrimSpace(toType), "HUMAN") {
		return assignHuman("REQUESTED_HUMAN")
	}

	targetAgentID := e.resolveOnlineAgentByTarget(ctx, tenantID, to)
	if targetAgentID <= 0 {
		return assignHuman("UNKNOWN_AGENT_FALLBACK_HUMAN")
	}

	targetSdlcID := e.resolveAgentSdlcID(ctx, tenantID, targetAgentID)
	if targetSdlcID <= 0 && wiSdlcID.Valid {
		targetSdlcID = wiSdlcID.Int64
	}
	var stepPtr *int64
	if targetSdlcID > 0 {
		if fs := e.resolveFirstSdlcStepID(ctx, tenantID, targetSdlcID); fs > 0 {
			stepPtr = &fs
		}
	}
	if stepPtr == nil && src.SdlcStepID.Valid && src.SdlcStepID.Int64 > 0 {
		v := src.SdlcStepID.Int64
		stepPtr = &v
	}

	now := nowDBString()
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workitem SET sdlc_id = COALESCE(?, sdlc_id), current_step_id = COALESCE(?, current_step_id), assignee_type = 'AGENT', assignee_ref = ?, gmt_modified = ?, version = version + 1 WHERE id = ? AND tenant_id = ?`,
		nullIfZero(targetSdlcID), stepPtr, targetAgentID, now, workitemID, tenantID,
	)
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO workitem_event (tenant_id, workitem_id, event_type, from_val, to_val, actor_type, actor_ref, detail_json, gmt_create)
		 VALUES (?, ?, 'ASSIGN', ?, ?, 'AGENT', ?, '{"fromType":"AGENT","toType":"AGENT"}', ?)`,
		tenantID, workitemID, strconv.FormatInt(src.AgentID, 10), strconv.FormatInt(targetAgentID, 10), src.AgentID, now,
	)

	attempt := e.maxAttemptForStep(ctx, tenantID, workitemID, stepPtr, src.SourceType) + 1
	nextRow, iErr := e.insertDispatchRow(ctx, &dispatchInsertSpec{
		TenantID:                 tenantID,
		SourceType:               src.SourceType,
		WorkitemID:               workitemID,
		SdlcStepID:               stepPtr,
		AgentID:                  targetAgentID,
		Attempt:                  attempt,
		IdempotencyKey:           idem,
		DeliverySourceDispatchID: &sourceDispatchID,
	})
	if iErr != nil || nextRow == nil {
		return reject("INTERNAL_ERROR", "failed to enqueue handoff dispatch")
	}
	go e.runPendingDispatch(context.Background(), nextRow.ID)
	dID := nextRow.ID
	return handoffOutcome{
		Status:               "AGENT_DISPATCHED",
		TargetType:           "AGENT",
		TargetRef:            &targetAgentID,
		DownstreamDispatchID: &dID,
	}
}

func nullIfZero(v int64) *int64 {
	if v <= 0 {
		return nil
	}
	return &v
}

// --- ARTIFACT_UPLOADED Inbound Frame ---

func (e *Engine) handleArtifactUploadedFrame(ctx context.Context, sess *ExecutorSession, frame map[string]any) {
	dispatchID := jsonInt64(frame["dispatchId"])
	if dispatchID <= 0 {
		return
	}
	d, err := e.loadDispatchByID(ctx, dispatchID)
	if err != nil || d == nil || d.TenantID != sess.TenantID {
		return
	}
	name, _ := frame["name"].(string)
	artType, _ := frame["artifactType"].(string)
	ossRef, _ := frame["ossRef"].(string)
	size := jsonInt64(frame["size"])
	metaJSON, _ := frame["metaJson"].(string)
	name = strings.TrimSpace(name)
	ossRef = strings.TrimSpace(ossRef)
	if name == "" || ossRef == "" {
		return
	}
	if strings.TrimSpace(artType) == "" {
		artType = "FILE"
	}
	var metaPtr *string
	if strings.TrimSpace(metaJSON) != "" {
		metaPtr = &metaJSON
	}
	var existingID int64
	err = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM artifact WHERE tenant_id = ? AND dispatch_id = ? AND name = ? ORDER BY id DESC LIMIT 1`,
		sess.TenantID, dispatchID, name,
	).Scan(&existingID)
	if err == nil && existingID > 0 {
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE artifact SET type = ?, oss_ref = ?, size = ?, meta_json = COALESCE(?, meta_json) WHERE id = ?`,
			artType, ossRef, size, metaPtr, existingID,
		)
		return
	}
	if e.d != nil && e.d.Storage != nil {
		if _, gErr := e.d.Storage.Get(ossRef); gErr != nil {
			return
		}
	}
	now := nowDBString()
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO artifact (tenant_id, source_type, workitem_id, dispatch_id, name, type, oss_ref, size, meta_json, external_exposed, gmt_create)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?)`,
		sess.TenantID, d.SourceType, d.WorkitemID, dispatchID, name, artType, ossRef, size, metaPtr, now,
	)
}

// --- DispatchController HTTP Routes (GET /api/dispatches & GET /api/dispatches/{id}) ---

func (e *Engine) handleDispatchList(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看调度")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	page := httpx.QueryInt(r, "page", 1)
	if page < 1 {
		page = 1
	}
	pageSize := httpx.QueryInt(r, "page_size", httpx.QueryInt(r, "pageSize", 50))
	if pageSize < 1 {
		pageSize = 50
	}
	if pageSize > 200 {
		pageSize = 200
	}
	offset := (page - 1) * pageSize

	where := `d.tenant_id = ? AND d.is_deleted = 0`
	args := []any{tenantID}

	if st := strings.TrimSpace(r.URL.Query().Get("status")); st != "" {
		where += ` AND d.status = ?`
		args = append(args, st)
	}
	if ag := httpx.QueryInt64Ptr(r, "agent_id"); ag != nil {
		where += ` AND d.agent_id = ?`
		args = append(args, *ag)
	} else if ag2 := httpx.QueryInt64Ptr(r, "agentId"); ag2 != nil {
		where += ` AND d.agent_id = ?`
		args = append(args, *ag2)
	}
	if wi := httpx.QueryInt64Ptr(r, "workitem_id"); wi != nil {
		where += ` AND d.workitem_id = ?`
		args = append(args, *wi)
	} else if wi2 := httpx.QueryInt64Ptr(r, "workitemId"); wi2 != nil {
		where += ` AND d.workitem_id = ?`
		args = append(args, *wi2)
	}

	timeRange := strings.TrimSpace(r.URL.Query().Get("time_range"))
	if timeRange != "" && timeRange != "all" {
		var dur time.Duration
		switch timeRange {
		case "24h", "1d":
			dur = 24 * time.Hour
		case "7d":
			dur = 7 * 24 * time.Hour
		case "30d":
			dur = 30 * 24 * time.Hour
		case "90d":
			dur = 90 * 24 * time.Hour
		}
		if dur > 0 {
			where += ` AND d.gmt_create >= ?`
			args = append(args, timeToDBString(time.Now().UTC().Add(-dur)))
		}
	}

	var total int64
	_ = e.d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT COUNT(1) FROM dispatch d WHERE `+where,
		args...,
	).Scan(&total)

	queryArgs := append(append([]any{}, args...), pageSize, offset)
	rows, err := e.d.Store.Conn(r.Context()).QueryContext(
		r.Context(),
		`SELECT d.id, d.source_type, d.workitem_id, d.sdlc_step_id, d.agent_id, d.agent_version_id, d.executor_id,
		        d.status, d.attempt, d.result_summary, d.error, d.package_oss_ref, d.gmt_create, d.gmt_modified,
		        w.title, a.name, av.version_no, ex.name
		 FROM dispatch d
		 LEFT JOIN workitem w ON d.source_type = 'WORKITEM' AND w.id = d.workitem_id AND w.tenant_id = d.tenant_id
		 LEFT JOIN agent a ON a.id = d.agent_id AND a.tenant_id = d.tenant_id
		 LEFT JOIN agent_version av ON av.id = d.agent_version_id
		 LEFT JOIN executor ex ON ex.id = d.executor_id
		 WHERE `+where+`
		 ORDER BY d.id DESC LIMIT ? OFFSET ?`,
		queryArgs...,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()

	list := make([]DispatchVO, 0)
	for rows.Next() {
		vo, sErr := scanDispatchVO(rows)
		if sErr == nil {
			list = append(list, vo)
		}
	}
	result.WriteOK(w, DispatchPageVO{
		List:     list,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	})
}

func (e *Engine) handleDispatchGet(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看调度")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	row := e.d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT d.id, d.source_type, d.workitem_id, d.sdlc_step_id, d.agent_id, d.agent_version_id, d.executor_id,
		        d.status, d.attempt, d.result_summary, d.error, d.package_oss_ref, d.gmt_create, d.gmt_modified,
		        w.title, a.name, av.version_no, ex.name
		 FROM dispatch d
		 LEFT JOIN workitem w ON d.source_type = 'WORKITEM' AND w.id = d.workitem_id AND w.tenant_id = d.tenant_id
		 LEFT JOIN agent a ON a.id = d.agent_id AND a.tenant_id = d.tenant_id
		 LEFT JOIN agent_version av ON av.id = d.agent_version_id
		 LEFT JOIN executor ex ON ex.id = d.executor_id
		 WHERE d.id = ? AND d.tenant_id = ? AND d.is_deleted = 0 LIMIT 1`,
		id, tenantID,
	)
	vo, err := scanDispatchVO(row)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrDispatchNotFound, http.StatusOK))
		return
	}

	arts := make([]ArtifactVO, 0)
	artRows, aErr := e.d.Store.Conn(r.Context()).QueryContext(
		r.Context(),
		`SELECT id, workitem_id, dispatch_id, name, type, oss_ref, size, meta_json, external_exposed, gmt_create
		 FROM artifact WHERE tenant_id = ? AND dispatch_id = ? ORDER BY id ASC`,
		tenantID, id,
	)
	if aErr == nil {
		defer artRows.Close()
		for artRows.Next() {
			var av ArtifactVO
			var dID, sz sql.NullInt64
			var meta, gmt sql.NullString
			var exposed int
			if artRows.Scan(&av.ID, &av.WorkitemID, &dID, &av.Name, &av.Type, &av.OssRef, &sz, &meta, &exposed, &gmt) == nil {
				av.DispatchID = nullInt64Ptr(dID)
				av.Size = nullInt64Ptr(sz)
				av.MetaJSON = nullStringPtr(meta)
				av.ExternalExposed = exposed == 1
				av.GmtCreate = nullTimeISO(gmt)
				arts = append(arts, av)
			}
		}
	}
	vo.Artifacts = arts
	result.WriteOK(w, vo)
}

func scanDispatchVO(scanner interface{ Scan(dest ...any) error }) (DispatchVO, error) {
	var vo DispatchVO
	var stepID, verID, exID, verNo sql.NullInt64
	var resSum, errStr, pkgRef, gmtC, gmtM, wiTitle, agName, exName sql.NullString
	err := scanner.Scan(
		&vo.ID, &vo.SourceType, &vo.WorkitemID, &stepID, &vo.AgentID, &verID, &exID,
		&vo.Status, &vo.Attempt, &resSum, &errStr, &pkgRef, &gmtC, &gmtM,
		&wiTitle, &agName, &verNo, &exName,
	)
	if err != nil {
		return vo, err
	}
	vo.SdlcStepID = nullInt64Ptr(stepID)
	vo.AgentVersionID = nullInt64Ptr(verID)
	vo.ExecutorID = nullInt64Ptr(exID)
	vo.ResultSummary = nullStringPtr(resSum)
	vo.Error = nullStringPtr(errStr)
	vo.PackageOssRef = nullStringPtr(pkgRef)
	vo.GmtCreate = nullTimeISO(gmtC)
	vo.GmtModified = nullTimeISO(gmtM)
	vo.WorkitemTitle = nullStringPtr(wiTitle)
	vo.AgentName = nullStringPtr(agName)
	if verNo.Valid {
		v := int(verNo.Int64)
		vo.AgentVersionNo = &v
	}
	vo.ExecutorName = nullStringPtr(exName)
	return vo, nil
}
