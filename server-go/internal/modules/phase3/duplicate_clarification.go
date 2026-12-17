package phase3

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
	"github.com/google/uuid"
)

const (
	duplicateScanCap          = 100
	duplicateCandidateCap     = 50
	duplicateDefaultPageSize  = 20
	duplicateIntentDeadline   = 30 * time.Second
	duplicateFeatureSwitchKey = "duplicateWorkitemIntentEnabled"
)

// DuplicateMatchVO matches upstream DuplicateMatchVO wire JSON.
type DuplicateMatchVO struct {
	ID             int64   `json:"id"`
	Title          string  `json:"title"`
	StatusName     *string `json:"statusName"`
	StatusLabelKey *string `json:"statusLabelKey"`
	StatusCategory string  `json:"statusCategory"`
	URL            *string `json:"url"`
	MatchType      string  `json:"matchType"`
}

// DuplicateCheckVO matches upstream DuplicateCheckVO wire JSON.
type DuplicateCheckVO struct {
	CheckID        *int64             `json:"checkId"`
	Title          string             `json:"title"`
	ExactMatches   []DuplicateMatchVO `json:"exactMatches"`
	ExactTotal     int64              `json:"exactTotal"`
	ExactTruncated bool               `json:"exactTruncated"`
	IntentEnabled  bool               `json:"intentEnabled"`
	IntentStatus   *string            `json:"intentStatus"`
	IntentMatches  []DuplicateMatchVO `json:"intentMatches"`
	IntentPartial  bool               `json:"intentPartial"`
}

// ClarificationVO matches upstream ClarificationVO wire JSON.
type ClarificationVO struct {
	WorkitemID  int64   `json:"workitemId"`
	ContentMd   *string `json:"contentMd"`
	Version     int     `json:"version"`
	GmtModified *string `json:"gmtModified"`
}

type duplicateCandidateSnapshot struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

func normalizeDuplicateTitle(raw string) string {
	fields := strings.FieldsFunc(strings.TrimSpace(raw), unicode.IsSpace)
	return strings.ToLower(strings.Join(fields, " "))
}

func isDuplicateIntentEnabled(ctx context.Context, d *app.Deps) bool {
	if d == nil || d.Store == nil {
		return false
	}
	var enabled int
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT enabled FROM platform_feature_switch WHERE switch_key = ? LIMIT 1`,
		duplicateFeatureSwitchKey,
	).Scan(&enabled)
	if err != nil {
		return false
	}
	return enabled == 1
}

func buildWorkitemFullURL(ctx context.Context, d *app.Deps, workitemID int64) *string {
	base := effectivePublicBaseURL(ctx, d)
	if strings.TrimSpace(base) == "" || workitemID <= 0 {
		return nil
	}
	u := fmt.Sprintf("%s/workitems/%d", strings.TrimRight(base, "/"), workitemID)
	return &u
}

func buildDuplicateMatchVO(ctx context.Context, d *app.Deps, w *workitemRow, matchType string) DuplicateMatchVO {
	var sName *string
	var sLabel *string
	var nodeCat string
	if w.StatusNodeID.Valid {
		var rawName string
		var rawLabel sql.NullString
		if d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT name, system_label_key, category FROM status_node WHERE id = ?`, w.StatusNodeID.Int64).Scan(&rawName, &rawLabel, &nodeCat) == nil {
			sName = &rawName
			sLabel = nullStrPtr(rawLabel)
		}
	}
	dispatches := listWorkitemDispatches(ctx, d, w.TenantID, w.ID)
	var pendingReq int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM dispatch_request dr JOIN dispatch dp ON dp.id = dr.dispatch_id
		 WHERE dr.tenant_id = ? AND dp.workitem_id = ? AND dr.status = 'PENDING'`,
		w.TenantID, w.ID,
	).Scan(&pendingReq)
	cat := classifyWorkitemStatus(nodeCat, w.AssigneeType.String, w.AssigneeRef, dispatches, pendingReq > 0)
	return DuplicateMatchVO{
		ID:             w.ID,
		Title:          w.Title,
		StatusName:     sName,
		StatusLabelKey: sLabel,
		StatusCategory: cat,
		URL:            buildWorkitemFullURL(ctx, d, w.ID),
		MatchType:      matchType,
	}
}

func findExactTitleMatches(ctx context.Context, d *app.Deps, tenantID int64, title string, excludeID *int64, page, size int) ([]DuplicateMatchVO, int64, bool) {
	norm := normalizeDuplicateTitle(title)
	if norm == "" || d == nil || d.Store == nil {
		return []DuplicateMatchVO{}, 0, false
	}
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT `+workitemSelectCols+` FROM workitem WHERE tenant_id = ? AND is_deleted = 0 ORDER BY id DESC LIMIT ?`,
		tenantID, duplicateScanCap*5,
	)
	if err != nil {
		return []DuplicateMatchVO{}, 0, false
	}
	defer rows.Close()

	matchedRows := make([]*workitemRow, 0)
	truncated := false
	for rows.Next() {
		w, sErr := scanWorkitemRow(rows)
		if sErr != nil {
			continue
		}
		if excludeID != nil && w.ID == *excludeID {
			continue
		}
		if normalizeDuplicateTitle(w.Title) == norm {
			if len(matchedRows) >= duplicateScanCap {
				truncated = true
				break
			}
			matchedRows = append(matchedRows, w)
		}
	}
	total := int64(len(matchedRows))
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = duplicateDefaultPageSize
	}
	if size > 100 {
		size = 100
	}
	start := (page - 1) * size
	if start >= len(matchedRows) {
		return []DuplicateMatchVO{}, total, truncated
	}
	end := start + size
	if end > len(matchedRows) {
		end = len(matchedRows)
	}
	out := make([]DuplicateMatchVO, 0, end-start)
	for _, mr := range matchedRows[start:end] {
		out = append(out, buildDuplicateMatchVO(ctx, d, mr, "EXACT_TITLE"))
	}
	return out, total, truncated
}

func collectIntentCandidates(ctx context.Context, d *app.Deps, tenantID int64, normTitle string, excludeID *int64, since time.Time) ([]duplicateCandidateSnapshot, int) {
	sinceStr := since.UTC().Format("2006-01-02 15:04:05.000")
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, title FROM workitem WHERE tenant_id = ? AND is_deleted = 0 AND gmt_create >= ? ORDER BY id DESC LIMIT ?`,
		tenantID, sinceStr, duplicateCandidateCap*3,
	)
	if err != nil {
		return []duplicateCandidateSnapshot{}, 0
	}
	defer rows.Close()

	snaps := make([]duplicateCandidateSnapshot, 0)
	total := 0
	for rows.Next() {
		var id int64
		var t string
		if rows.Scan(&id, &t) != nil {
			continue
		}
		if excludeID != nil && id == *excludeID {
			continue
		}
		if normalizeDuplicateTitle(t) == normTitle {
			continue
		}
		total++
		if len(snaps) < duplicateCandidateCap {
			snaps = append(snaps, duplicateCandidateSnapshot{ID: id, Title: t})
		}
	}
	return snaps, total
}

func enqueueOrCreateDuplicateIntentCheck(ctx context.Context, d *app.Deps, tenantID, operatorID int64, workitemID *int64, excludeID *int64, formReqID string, title string) (int64, string, []DuplicateMatchVO, bool) {
	norm := normalizeDuplicateTitle(title)
	fp := sha256HexString(norm)

	if formReqID != "" {
		var existingID int64
		var existingFP, existingStatus string
		var existingMatch sql.NullString
		var existingCandTotal int
		err := d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id, title_fingerprint, status, match_json, candidate_total
			 FROM workitem_duplicate_check
			 WHERE tenant_id = ? AND operator_id = ? AND form_request_id = ? ORDER BY id DESC LIMIT 1`,
			tenantID, operatorID, formReqID,
		).Scan(&existingID, &existingFP, &existingStatus, &existingMatch, &existingCandTotal)
		if err == nil {
			if existingFP == fp && existingStatus != "CANCELED" {
				matches := hydrateIntentMatches(ctx, d, tenantID, existingMatch.String)
				return existingID, existingStatus, matches, existingCandTotal > duplicateCandidateCap
			}
			_, _ = d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE workitem_duplicate_check SET cancel_pending = 1, status = CASE WHEN status IN ('PENDING','RUNNING') THEN 'CANCELED' ELSE status END, gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`,
				existingID,
			)
		}
	}

	since := time.Now().UTC().Add(-90 * 24 * time.Hour)
	effExclude := excludeID
	if effExclude == nil && workitemID != nil {
		effExclude = workitemID
	}
	snaps, candTotal := collectIntentCandidates(ctx, d, tenantID, norm, effExclude, since)
	snapJSONBytes, _ := json.Marshal(snaps)
	deadlineStr := time.Now().UTC().Add(duplicateIntentDeadline).Format("2006-01-02 15:04:05.000")
	sinceStr := since.Format("2006-01-02 15:04:05.000")
	reqUUID := uuid.NewString()

	status := "PENDING"
	var matchJSONArg any
	var errCodeArg any
	if len(snaps) == 0 {
		status = "SUCCEEDED"
		matchJSONArg = "[]"
	}

	var widArg, exArg, formArg any
	if workitemID != nil {
		widArg = *workitemID
	}
	if effExclude != nil {
		exArg = *effExclude
	}
	if formReqID != "" {
		formArg = formReqID
	}

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO workitem_duplicate_check
		 (tenant_id, operator_id, workitem_id, form_request_id, title, title_fingerprint, exclude_workitem_id,
		  candidate_since, candidate_total, candidate_snapshot_json, next_batch_index, request_id, status,
		  match_json, error, cancel_pending, deadline_at, attempt)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, 0, ?, 0)`,
		tenantID, operatorID, widArg, formArg, strings.TrimSpace(title), fp, exArg,
		sinceStr, candTotal, string(snapJSONBytes), reqUUID, status,
		matchJSONArg, errCodeArg, deadlineStr,
	)
	if err != nil {
		return 0, "FAILED", []DuplicateMatchVO{}, false
	}
	chkID, _ := res.LastInsertId()
	if status == "PENDING" {
		RunDuplicateIntentWorkerOnce(ctx, d)
		_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT status, match_json FROM workitem_duplicate_check WHERE id = ?`, chkID).Scan(&status, &matchJSONArg)
	}
	var rawMatch string
	if s, ok := matchJSONArg.(string); ok {
		rawMatch = s
	}
	return chkID, status, hydrateIntentMatches(ctx, d, tenantID, rawMatch), candTotal > duplicateCandidateCap
}

func hydrateIntentMatches(ctx context.Context, d *app.Deps, tenantID int64, rawJSON string) []DuplicateMatchVO {
	if strings.TrimSpace(rawJSON) == "" {
		return []DuplicateMatchVO{}
	}
	var ids []int64
	if json.Unmarshal([]byte(rawJSON), &ids) != nil {
		var objs []struct {
			ID int64 `json:"id"`
		}
		if json.Unmarshal([]byte(rawJSON), &objs) == nil {
			for _, o := range objs {
				if o.ID > 0 {
					ids = append(ids, o.ID)
				}
			}
		}
	}
	out := make([]DuplicateMatchVO, 0, len(ids))
	for _, id := range ids {
		w, err := loadActiveWorkitem(ctx, d, id)
		if err == nil && w != nil && w.TenantID == tenantID {
			out = append(out, buildDuplicateMatchVO(ctx, d, w, "SAME_INTENT"))
		}
	}
	return out
}

func enqueueDuplicateCheckAfterSave(ctx context.Context, d *app.Deps, tenantID, operatorID, workitemID int64, title string) {
	if d == nil || d.Store == nil || !isDuplicateIntentEnabled(ctx, d) {
		return
	}
	if strings.TrimSpace(title) == "" {
		return
	}
	wid := workitemID
	_, _, _, _ = enqueueOrCreateDuplicateIntentCheck(ctx, d, tenantID, operatorID, &wid, &wid, "", title)
}

// RunDuplicateIntentWorkerOnce processes pending duplicate-intent check records deterministically.
func RunDuplicateIntentWorkerOnce(ctx context.Context, d *app.Deps) {
	if d == nil || d.Store == nil {
		return
	}
	nowStr := time.Now().UTC().Format("2006-01-02 15:04:05.000")
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workitem_duplicate_check
		 SET status = 'FAILED', error = 'deadline-exceeded', gmt_modified = CURRENT_TIMESTAMP
		 WHERE status IN ('PENDING', 'RUNNING') AND deadline_at IS NOT NULL AND deadline_at < ?`,
		nowStr,
	)

	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, tenant_id, title, candidate_snapshot_json, cancel_pending
		 FROM workitem_duplicate_check
		 WHERE status = 'PENDING' ORDER BY id ASC LIMIT 20`,
	)
	if err != nil {
		return
	}
	type pendingItem struct {
		id            int64
		tenantID      int64
		title         string
		snapJSON      sql.NullString
		cancelPending int
	}
	var items []pendingItem
	for rows.Next() {
		var it pendingItem
		if rows.Scan(&it.id, &it.tenantID, &it.title, &it.snapJSON, &it.cancelPending) == nil {
			items = append(items, it)
		}
	}
	rows.Close()

	for _, it := range items {
		if it.cancelPending == 1 {
			_, _ = d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE workitem_duplicate_check SET status = 'CANCELED', gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`,
				it.id,
			)
			continue
		}
		var chiefAgentID int64
		err := d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id FROM agent WHERE tenant_id = ? AND is_deleted = 0 AND kind = 'PLATFORM' AND online_version_id IS NOT NULL ORDER BY id ASC LIMIT 1`,
			it.tenantID,
		).Scan(&chiefAgentID)
		hasOnlineChief := false
		if err == nil && chiefAgentID > 0 {
			if d.OnlineExecutorIDs != nil && len(d.OnlineExecutorIDs(chiefAgentID)) > 0 {
				hasOnlineChief = true
			} else {
				var onlineExecCnt int
				_ = d.Store.Conn(ctx).QueryRowContext(
					ctx,
					`SELECT COUNT(1) FROM executor WHERE agent_id = ? AND is_deleted = 0 AND status IN ('ONLINE', 'BUSY')`,
					chiefAgentID,
				).Scan(&onlineExecCnt)
				hasOnlineChief = onlineExecCnt > 0
			}
		}
		if !hasOnlineChief {
			_, _ = d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE workitem_duplicate_check SET status = 'SKIPPED', error = 'chief-unavailable', match_json = '[]', gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`,
				it.id,
			)
			continue
		}

		// Evaluate lightweight token-jaccard intent similarity when Chief is available locally
		var snaps []duplicateCandidateSnapshot
		_ = json.Unmarshal([]byte(it.snapJSON.String), &snaps)
		matchedIDs := evaluateTitleIntentSimilarity(it.title, snaps)
		b, _ := json.Marshal(matchedIDs)
		_, _ = d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE workitem_duplicate_check SET status = 'SUCCEEDED', match_json = ?, attempt = attempt + 1, gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`,
			string(b), it.id,
		)
	}
}

func evaluateTitleIntentSimilarity(target string, candidates []duplicateCandidateSnapshot) []int64 {
	tNorm := normalizeDuplicateTitle(target)
	if len([]rune(tNorm)) < 4 {
		return []int64{}
	}
	tRunes := make(map[rune]bool)
	for _, r := range tNorm {
		if !unicode.IsSpace(r) && !unicode.IsPunct(r) {
			tRunes[r] = true
		}
	}
	if len(tRunes) == 0 {
		return []int64{}
	}
	out := make([]int64, 0)
	for _, c := range candidates {
		cNorm := normalizeDuplicateTitle(c.Title)
		if cNorm == "" || cNorm == tNorm {
			continue
		}
		cRunes := make(map[rune]bool)
		for _, r := range cNorm {
			if !unicode.IsSpace(r) && !unicode.IsPunct(r) {
				cRunes[r] = true
			}
		}
		if len(cRunes) == 0 {
			continue
		}
		inter := 0
		union := len(tRunes)
		for r := range cRunes {
			if tRunes[r] {
				inter++
			} else {
				union++
			}
		}
		if union > 0 && float64(inter)/float64(union) >= 0.72 {
			out = append(out, c.ID)
		}
	}
	return out
}

func registerDuplicateAndClarificationRoutes(reg *registry.Registry, d *app.Deps) {
	// 1. POST /api/workitems/duplicate-checks
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.DuplicateCheckController.precheck:POST:/api/workitems/duplicate-checks",
		Phase:    3, Method: "POST", Path: "/api/workitems/duplicate-checks",
	}, "/api/workitems/duplicate-checks", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSRead(r, "检查重复工单")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			Title             string `json:"title"`
			ExcludeWorkitemID *int64 `json:"excludeWorkitemId"`
			FormRequestID     string `json:"formRequestId"`
			Page              *int   `json:"page"`
			Size              *int   `json:"size"`
		}
		if be := httpx.ReadOptionalJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		trimmedTitle := strings.TrimSpace(req.Title)
		page := 1
		if req.Page != nil && *req.Page > 0 {
			page = *req.Page
		}
		size := duplicateDefaultPageSize
		if req.Size != nil && *req.Size > 0 {
			size = *req.Size
		}

		intentEnabled := isDuplicateIntentEnabled(r.Context(), d)
		if trimmedTitle == "" {
			vo := DuplicateCheckVO{
				Title:         "",
				ExactMatches:  []DuplicateMatchVO{},
				ExactTotal:    0,
				IntentEnabled: intentEnabled,
				IntentMatches: []DuplicateMatchVO{},
			}
			result.WriteOK(w, vo)
			return
		}

		exactMatches, exactTotal, exactTrunc := findExactTitleMatches(r.Context(), d, wsID, trimmedTitle, req.ExcludeWorkitemID, page, size)
		vo := DuplicateCheckVO{
			Title:          trimmedTitle,
			ExactMatches:   exactMatches,
			ExactTotal:     exactTotal,
			ExactTruncated: exactTrunc,
			IntentEnabled:  intentEnabled,
			IntentMatches:  []DuplicateMatchVO{},
		}
		if intentEnabled {
			chkID, status, intentMatches, partial := enqueueOrCreateDuplicateIntentCheck(
				r.Context(), d, wsID, p.UserID, nil, req.ExcludeWorkitemID, strings.TrimSpace(req.FormRequestID), trimmedTitle,
			)
			if chkID > 0 {
				vo.CheckID = &chkID
			}
			vo.IntentStatus = &status
			vo.IntentMatches = intentMatches
			vo.IntentPartial = partial
		}
		result.WriteOK(w, vo)
	})

	// 2. GET /api/workitems/duplicate-checks/{checkId}
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.DuplicateCheckController.get:GET:/api/workitems/duplicate-checks/{checkId}",
		Phase:    3, Method: "GET", Path: "/api/workitems/duplicate-checks/{checkId}",
	}, "/api/workitems/duplicate-checks/{checkId}", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSRead(r, "检查重复工单")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		checkID, be := httpx.PathInt64(r, "checkId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		RunDuplicateIntentWorkerOnce(r.Context(), d)

		var (
			operatorID int64
			title      string
			excludeID  sql.NullInt64
			candTotal  int
			status     string
			matchJSON  sql.NullString
		)
		err := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT operator_id, title, exclude_workitem_id, candidate_total, status, match_json
			 FROM workitem_duplicate_check WHERE id = ? AND tenant_id = ?`,
			checkID, wsID,
		).Scan(&operatorID, &title, &excludeID, &candTotal, &status, &matchJSON)
		if err != nil || operatorID != p.UserID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrDuplicateCheckNotFound, http.StatusOK))
			return
		}
		var exPtr *int64
		if excludeID.Valid {
			v := excludeID.Int64
			exPtr = &v
		}
		exactMatches, exactTotal, exactTrunc := findExactTitleMatches(r.Context(), d, wsID, title, exPtr, 1, duplicateDefaultPageSize)
		vo := DuplicateCheckVO{
			CheckID:        &checkID,
			Title:          title,
			ExactMatches:   exactMatches,
			ExactTotal:     exactTotal,
			ExactTruncated: exactTrunc,
			IntentEnabled:  isDuplicateIntentEnabled(r.Context(), d),
			IntentStatus:   &status,
			IntentMatches:  hydrateIntentMatches(r.Context(), d, wsID, matchJSON.String),
			IntentPartial:  candTotal > duplicateCandidateCap,
		}
		result.WriteOK(w, vo)
	})

	// 3. GET /api/workitems/{workitemId}/clarification
	reg.Handle(registry.RouteMeta{
		LedgerID: "clarification.ClarificationController.get:GET:/api/workitems/{workitemId}/clarification",
		Phase:    3, Method: "GET", Path: "/api/workitems/{workitemId}/clarification",
	}, "/api/workitems/{workitemId}/clarification", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSRead(r, "查看澄清信息")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		wi, err := loadActiveWorkitem(r.Context(), d, workitemID)
		if err != nil || wi == nil || wi.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		vo := loadClarificationVO(r.Context(), d, wsID, workitemID)
		result.WriteOK(w, vo)
	})

	// 4. PUT /api/workitems/{workitemId}/clarification
	reg.Handle(registry.RouteMeta{
		LedgerID: "clarification.ClarificationController.put:PUT:/api/workitems/{workitemId}/clarification",
		Phase:    3, Method: "PUT", Path: "/api/workitems/{workitemId}/clarification",
	}, "/api/workitems/{workitemId}/clarification", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "更新澄清信息")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			ContentMd *string `json:"contentMd"`
		}
		if be := httpx.ReadOptionalJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		wi, err := loadActiveWorkitem(r.Context(), d, workitemID)
		if err != nil || wi == nil || wi.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		var vo ClarificationVO
		var txBizErr *result.BizError
		_ = d.Store.WithTx(r.Context(), func(txCtx context.Context) error {
			var existingID int64
			err := d.Store.Conn(txCtx).QueryRowContext(
				txCtx,
				`SELECT id FROM clarification WHERE tenant_id = ? AND workitem_id = ?`,
				wsID, workitemID,
			).Scan(&existingID)
			var contentArg any
			if req.ContentMd != nil {
				contentArg = *req.ContentMd
			}
			if err == sql.ErrNoRows {
				_, insErr := d.Store.Conn(txCtx).ExecContext(
					txCtx,
					`INSERT INTO clarification (tenant_id, workitem_id, content_md, version) VALUES (?, ?, ?, 0)`,
					wsID, workitemID, contentArg,
				)
				if insErr != nil {
					txBizErr = result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
					return insErr
				}
			} else if err == nil {
				_, updErr := d.Store.Conn(txCtx).ExecContext(
					txCtx,
					`UPDATE clarification SET content_md = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP WHERE id = ? AND tenant_id = ?`,
					contentArg, existingID, wsID,
				)
				if updErr != nil {
					txBizErr = result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
					return updErr
				}
			} else {
				txBizErr = result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
				return err
			}
			vo = loadClarificationVO(txCtx, d, wsID, workitemID)
			return nil
		})
		if txBizErr != nil {
			result.WriteError(w, r, txBizErr)
			return
		}
		recordAuditLog(r.Context(), d, wsID, p.UserID, "CLARIFICATION", "PUT", "WORKITEM", workitemID, nil)
		result.WriteOK(w, vo)
	})
}

func loadClarificationVO(ctx context.Context, d *app.Deps, tenantID, workitemID int64) ClarificationVO {
	var contentMd sql.NullString
	var version int
	var gmtMod sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT content_md, version, gmt_modified FROM clarification WHERE tenant_id = ? AND workitem_id = ?`,
		tenantID, workitemID,
	).Scan(&contentMd, &version, &gmtMod)
	if err != nil {
		return ClarificationVO{
			WorkitemID:  workitemID,
			ContentMd:   nil,
			Version:     0,
			GmtModified: nil,
		}
	}
	return ClarificationVO{
		WorkitemID:  workitemID,
		ContentMd:   nullStrPtr(contentMd),
		Version:     version,
		GmtModified: formatNullTimePtr(gmtMod),
	}
}
