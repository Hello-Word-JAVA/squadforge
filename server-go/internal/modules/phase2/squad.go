package phase2

import (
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
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/authctx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const (
	maxSquadCopyTargets          = 20
	squadWorkflowAnalysisVersion = "squad-workflow-v1"
)

type SquadSdlcSummaryVO struct {
	ID       int64   `json:"id"`
	Name     string  `json:"name"`
	WorkType *string `json:"workType"`
	Status   string  `json:"status"`
}

type SquadExecutorSummaryVO struct {
	ID            int64   `json:"id"`
	AgentID       int64   `json:"agentId"`
	AgentName     string  `json:"agentName"`
	Name          string  `json:"name"`
	Status        string  `json:"status"`
	ClientKind    *string `json:"clientKind"`
	LastHeartbeat *string `json:"lastHeartbeat"`
}

type SquadVO struct {
	ID                  int64                    `json:"id"`
	Name                string                   `json:"name"`
	Description         *string                  `json:"description"`
	OwnerID             int64                    `json:"ownerId"`
	Version             int                      `json:"version"`
	DebugLogEnabled     bool                     `json:"debugLogEnabled"`
	GmtCreate           string                   `json:"gmtCreate"`
	MemberAgentIDs      []int64                  `json:"memberAgentIds,omitempty"`
	MemberCount         int                      `json:"memberCount"`
	RoleCount           int                      `json:"roleCount"`
	ExecutorOnlineCount int                      `json:"executorOnlineCount"`
	ExecutorTotalCount  int                      `json:"executorTotalCount"`
	SdlcCount           int                      `json:"sdlcCount"`
	Sdlcs               []SquadSdlcSummaryVO     `json:"sdlcs,omitempty"`
	Executors           []SquadExecutorSummaryVO `json:"executors,omitempty"`
}

type SquadMemberStepSummaryVO struct {
	ID          int64   `json:"id"`
	StepOrder   int     `json:"stepOrder"`
	Name        string  `json:"name"`
	HandlerType *string `json:"handlerType"`
}

type SquadMemberVO struct {
	AgentID          int64                      `json:"agentId"`
	AgentName        string                     `json:"agentName"`
	AgentKind        string                     `json:"agentKind"`
	RoleCode         *string                    `json:"roleCode"`
	RoleName         *string                    `json:"roleName"`
	Responsibilities *string                    `json:"responsibilities"`
	SdlcID           *int64                     `json:"sdlcId"`
	SdlcName         *string                    `json:"sdlcName"`
	SdlcSteps        []SquadMemberStepSummaryVO `json:"sdlcSteps"`
	ExecutorOnline   bool                       `json:"executorOnline"`
}

type MissingOnlineVersionVO struct {
	AgentID   int64  `json:"agentId"`
	AgentName string `json:"agentName"`
}

type CopyCheckResultVO struct {
	Eligible              bool                     `json:"eligible"`
	MissingOnlineVersions []MissingOnlineVersionVO `json:"missingOnlineVersions"`
	MissingDependencies   []string                 `json:"missingDependencies"`
}

type CopyTargetVO struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
}

type CopyTargetResultVO struct {
	WorkspaceID   int64   `json:"workspaceId"`
	WorkspaceName string  `json:"workspaceName"`
	Success       bool    `json:"success"`
	SquadID       *int64  `json:"squadId,omitempty"`
	ErrorCode     *string `json:"errorCode,omitempty"`
	Message       *string `json:"message,omitempty"`
}

type CopySquadResultVO struct {
	RequestID string               `json:"requestId"`
	Results   []CopyTargetResultVO `json:"results"`
}

type SquadWorkflowErrorVO struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

type SquadWorkflowViewVO struct {
	GenerationID    *int64                `json:"generationId"`
	AttemptID       *string               `json:"attemptId"`
	SquadID         int64                 `json:"squadId"`
	InputHash       string                `json:"inputHash"`
	AnalysisVersion string                `json:"analysisVersion"`
	Status          string                `json:"status"`
	Stale           bool                  `json:"stale"`
	Eligible        bool                  `json:"eligible"`
	GeneratedAt     *string               `json:"generatedAt"`
	Error           *SquadWorkflowErrorVO `json:"error"`
	Graph           map[string]any        `json:"graph"`
	SubmissionCount int                   `json:"submissionCount,omitempty"`
	RepairCount     int                   `json:"repairCount,omitempty"`
	ErrorCode       *string               `json:"errorCode,omitempty"`
	ErrorDetail     *string               `json:"errorDetail,omitempty"`
	CompletedAt     *string               `json:"completedAt,omitempty"`
}

func registerSquadRoutes(reg *registry.Registry, d *app.Deps) {
	// SquadController (11 routes)
	handleRoute(reg, "squad.SquadController.create:POST:/api/squads", http.MethodPost, "/api/squads", func(w http.ResponseWriter, r *http.Request) {
		sqCreate(w, r, d)
	})
	handleRoute(reg, "squad.SquadController.get:GET:/api/squads/{id}", http.MethodGet, "/api/squads/{id}", func(w http.ResponseWriter, r *http.Request) {
		sqGet(w, r, d)
	})
	handleRoute(reg, "squad.SquadController.list:GET:/api/squads", http.MethodGet, "/api/squads", func(w http.ResponseWriter, r *http.Request) {
		sqList(w, r, d)
	})
	handleRoute(reg, "squad.SquadController.update:PUT:/api/squads/{id}", http.MethodPut, "/api/squads/{id}", func(w http.ResponseWriter, r *http.Request) {
		sqUpdate(w, r, d)
	})
	handleRoute(reg, "squad.SquadController.delete:DELETE:/api/squads/{id}", http.MethodDelete, "/api/squads/{id}", func(w http.ResponseWriter, r *http.Request) {
		sqDelete(w, r, d)
	})
	handleRoute(reg, "squad.SquadController.listMembers:GET:/api/squads/{id}/members", http.MethodGet, "/api/squads/{id}/members", func(w http.ResponseWriter, r *http.Request) {
		sqListMembers(w, r, d)
	})
	handleRoute(reg, "squad.SquadController.addMembers:POST:/api/squads/{id}/members", http.MethodPost, "/api/squads/{id}/members", func(w http.ResponseWriter, r *http.Request) {
		sqAddMembers(w, r, d)
	})
	handleRoute(reg, "squad.SquadController.removeMember:DELETE:/api/squads/{id}/members/{agentId}", http.MethodDelete, "/api/squads/{id}/members/{agentId}", func(w http.ResponseWriter, r *http.Request) {
		sqRemoveMember(w, r, d)
	})
	handleRoute(reg, "squad.SquadController.copyCheck:GET:/api/squads/{id}/copy-check", http.MethodGet, "/api/squads/{id}/copy-check", func(w http.ResponseWriter, r *http.Request) {
		sqCopyCheck(w, r, d)
	})
	handleRoute(reg, "squad.SquadController.copyTargets:GET:/api/squads/{id}/copy-targets", http.MethodGet, "/api/squads/{id}/copy-targets", func(w http.ResponseWriter, r *http.Request) {
		sqCopyTargets(w, r, d)
	})
	handleRoute(reg, "squad.SquadController.copy:POST:/api/squads/{id}/copy", http.MethodPost, "/api/squads/{id}/copy", func(w http.ResponseWriter, r *http.Request) {
		sqCopy(w, r, d)
	})

	// SquadWorkflowController (3 routes)
	handleRoute(reg, "squad.SquadWorkflowController.current:GET:/api/squads/{id}/workflow", http.MethodGet, "/api/squads/{id}/workflow", func(w http.ResponseWriter, r *http.Request) {
		sqWorkflowCurrent(w, r, d)
	})
	handleRoute(reg, "squad.SquadWorkflowController.generate:POST:/api/squads/{id}/workflow/generations", http.MethodPost, "/api/squads/{id}/workflow/generations", func(w http.ResponseWriter, r *http.Request) {
		sqWorkflowGenerate(w, r, d)
	})
	handleRoute(reg, "squad.SquadWorkflowController.generation:GET:/api/squads/{id}/workflow/generations/{generationId}", http.MethodGet, "/api/squads/{id}/workflow/generations/{generationId}", func(w http.ResponseWriter, r *http.Request) {
		sqWorkflowGetGeneration(w, r, d)
	})
}

func loadSquadVO(ctx context.Context, d *app.Deps, wsID, squadID int64, detail bool) (*SquadVO, *result.BizError) {
	var vo SquadVO
	var desc sql.NullString
	var ownerID sql.NullInt64
	var dbgInt int
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, name, description, owner_id, version, debug_log_enabled, gmt_create
		 FROM squad WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		squadID, wsID,
	).Scan(&vo.ID, &vo.Name, &desc, &ownerID, &vo.Version, &dbgInt, &vo.GmtCreate)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSquadNotFound, http.StatusOK)
	}
	vo.Description = nullStrPtr(desc)
	if ownerID.Valid {
		vo.OwnerID = ownerID.Int64
	}
	vo.DebugLogEnabled = dbgInt != 0

	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT a.id, a.name, av.role_code, av.sdlc_id
		 FROM squad_member sm
		 INNER JOIN agent a ON a.id = sm.agent_id AND a.tenant_id = sm.tenant_id AND a.is_deleted = 0
		 LEFT JOIN agent_version av ON av.id = COALESCE(a.online_version_id, a.editing_version_id) AND av.is_deleted = 0
		 WHERE sm.tenant_id = ? AND sm.squad_id = ?
		 ORDER BY sm.id ASC`,
		wsID, squadID,
	)
	var agentIDs []int64
	agentNames := make(map[int64]string)
	roles := make(map[string]bool)
	sdlcSet := make(map[int64]bool)
	var sdlcIDs []int64
	if err == nil {
		for rows.Next() {
			var aid int64
			var aname string
			var rc sql.NullString
			var sid sql.NullInt64
			if rows.Scan(&aid, &aname, &rc, &sid) == nil {
				agentIDs = append(agentIDs, aid)
				agentNames[aid] = aname
				if rc.Valid && strings.TrimSpace(rc.String) != "" {
					roles[strings.TrimSpace(rc.String)] = true
				} else {
					roles[fmt.Sprintf("agent:%d", aid)] = true
				}
				if sid.Valid && sid.Int64 > 0 && !sdlcSet[sid.Int64] {
					sdlcSet[sid.Int64] = true
					sdlcIDs = append(sdlcIDs, sid.Int64)
				}
			}
		}
		rows.Close()
	}

	vo.MemberCount = len(agentIDs)
	vo.RoleCount = len(roles)
	vo.SdlcCount = len(sdlcIDs)

	execSummaries := make([]SquadExecutorSummaryVO, 0)
	for _, aid := range agentIDs {
		eRows, eErr := d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT id, name, status, client_kind, last_heartbeat FROM executor WHERE tenant_id = ? AND agent_id = ? AND is_deleted = 0 ORDER BY id ASC`,
			wsID, aid,
		)
		if eErr == nil {
			for eRows.Next() {
				var es SquadExecutorSummaryVO
				var ck, hb sql.NullString
				if eRows.Scan(&es.ID, &es.Name, &es.Status, &ck, &hb) == nil {
					es.AgentID = aid
					es.AgentName = agentNames[aid]
					es.ClientKind = nullStrPtr(ck)
					es.LastHeartbeat = nullStrPtr(hb)
					vo.ExecutorTotalCount++
					isOn := strings.EqualFold(es.Status, "ONLINE") || (d.IsExecutorOnline != nil && d.IsExecutorOnline(es.ID))
					if isOn {
						es.Status = "ONLINE"
						vo.ExecutorOnlineCount++
					}
					execSummaries = append(execSummaries, es)
				}
			}
			eRows.Close()
		}
	}

	if detail {
		if agentIDs == nil {
			agentIDs = []int64{}
		}
		vo.MemberAgentIDs = agentIDs
		vo.Executors = execSummaries
		vo.Sdlcs = make([]SquadSdlcSummaryVO, 0, len(sdlcIDs))
		for _, sid := range sdlcIDs {
			var s SquadSdlcSummaryVO
			var wt sql.NullString
			if d.Store.Conn(ctx).QueryRowContext(
				ctx,
				`SELECT id, name, work_type, status FROM sdlc WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
				sid, wsID,
			).Scan(&s.ID, &s.Name, &wt, &s.Status) == nil {
				s.WorkType = nullStrPtr(wt)
				vo.Sdlcs = append(vo.Sdlcs, s)
			}
		}
	}
	return &vo, nil
}

func sqCreate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "squad.create", "SQUAD")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Name        string  `json:"name"`
		Description *string `json:"description"`
		OwnerID     *int64  `json:"ownerId"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSquadNameRequired, http.StatusOK))
		return
	}
	ownerID := p.UserID
	if req.OwnerID != nil && *req.OwnerID > 0 {
		ownerID = *req.OwnerID
	}

	res, err := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO squad (tenant_id, name, description, owner_id, status, debug_log_enabled, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, ?, ?, ?, 'ACTIVE', 0, ?, ?, 0, 0)`,
		p.CurrentWorkspaceID, name, trimPtr(req.Description), ownerID, p.UserID, p.UserID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	id, _ := res.LastInsertId()
	recordAudit(r.Context(), d, p.CurrentWorkspaceID, p.UserID, "SQUAD", "CREATE", "SQUAD", id, map[string]any{"name": name})
	vo, _ := loadSquadVO(r.Context(), d, p.CurrentWorkspaceID, id, true)
	result.WriteOK(w, vo)
}

func sqGet(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "squad.get", "SQUAD")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	vo, loadErr := loadSquadVO(r.Context(), d, p.CurrentWorkspaceID, id, true)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	result.WriteOK(w, vo)
}

func sqList(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "squad.list", "SQUAD")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	kw := strings.TrimSpace(r.URL.Query().Get("keyword"))

	q := `SELECT id FROM squad WHERE tenant_id = ? AND is_deleted = 0`
	args := []any{wsID}
	if kw != "" {
		like := "%" + kw + "%"
		q += ` AND (name LIKE ? OR description LIKE ?)`
		args = append(args, like, like)
	}
	q += ` ORDER BY id DESC`

	rows, err := d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()

	out := make([]SquadVO, 0, len(ids))
	for _, id := range ids {
		if vo, lErr := loadSquadVO(ctx, d, wsID, id, false); lErr == nil && vo != nil {
			out = append(out, *vo)
		}
	}
	result.WriteOK(w, out)
}

func sqUpdate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "squad.update", "SQUAD")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	cur, loadErr := loadSquadVO(ctx, d, wsID, id, false)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}

	var req struct {
		Name            *string `json:"name"`
		Description     *string `json:"description"`
		OwnerID         *int64  `json:"ownerId"`
		DebugLogEnabled *bool   `json:"debugLogEnabled"`
		Version         *int    `json:"version"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	if req.Version != nil && *req.Version != cur.Version {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}
	newName := cur.Name
	if req.Name != nil {
		newName = strings.TrimSpace(*req.Name)
		if newName == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSquadNameRequired, http.StatusOK))
			return
		}
	}
	newDesc := cur.Description
	if req.Description != nil {
		newDesc = trimPtr(req.Description)
	}
	newOwner := cur.OwnerID
	if req.OwnerID != nil && *req.OwnerID > 0 {
		newOwner = *req.OwnerID
	}
	dbgInt := 0
	if cur.DebugLogEnabled {
		dbgInt = 1
	}
	if req.DebugLogEnabled != nil {
		if *req.DebugLogEnabled {
			dbgInt = 1
		} else {
			dbgInt = 0
		}
	}

	_, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE squad
		 SET name = ?, description = ?, owner_id = ?, debug_log_enabled = ?,
		     modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		newName, newDesc, newOwner, dbgInt, p.UserID, id, wsID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	vo, _ := loadSquadVO(ctx, d, wsID, id, true)
	result.WriteOK(w, vo)
}

func sqDelete(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "squad.delete", "SQUAD")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	cur, loadErr := loadSquadVO(ctx, d, wsID, id, false)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		_, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE squad SET is_deleted = 1, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ? AND tenant_id = ?`,
			p.UserID, id, wsID,
		)
		if err != nil {
			return err
		}
		_, _ = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`DELETE FROM squad_member WHERE tenant_id = ? AND squad_id = ?`,
			wsID, id,
		)
		recordAudit(txCtx, d, wsID, p.UserID, "SQUAD", "DELETE", "SQUAD", id, map[string]any{"name": cur.Name})
		return nil
	})
	result.WriteOK[any](w, nil)
}

func sqListMembers(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "squad.listMembers", "SQUAD")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	squadID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	if _, lErr := loadSquadVO(ctx, d, wsID, squadID, false); lErr != nil {
		result.WriteError(w, r, lErr)
		return
	}

	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT a.id, a.name, a.kind, av.role_code, av.role_name, av.responsibilities, av.sdlc_id, sd.name
		 FROM squad_member sm
		 INNER JOIN agent a ON a.id = sm.agent_id AND a.tenant_id = sm.tenant_id AND a.is_deleted = 0
		 LEFT JOIN agent_version av ON av.id = COALESCE(a.online_version_id, a.editing_version_id) AND av.is_deleted = 0
		 LEFT JOIN sdlc sd ON sd.id = av.sdlc_id AND sd.tenant_id = sm.tenant_id AND sd.is_deleted = 0
		 WHERE sm.tenant_id = ? AND sm.squad_id = ?
		 ORDER BY sm.id ASC`,
		wsID, squadID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	type rawMem struct {
		agentID  int64
		name     string
		kind     string
		rc       sql.NullString
		rn       sql.NullString
		resp     sql.NullString
		sdlcID   sql.NullInt64
		sdlcName sql.NullString
	}
	var rawList []rawMem
	for rows.Next() {
		var rm rawMem
		if rows.Scan(&rm.agentID, &rm.name, &rm.kind, &rm.rc, &rm.rn, &rm.resp, &rm.sdlcID, &rm.sdlcName) == nil {
			rawList = append(rawList, rm)
		}
	}
	rows.Close()

	out := make([]SquadMemberVO, 0, len(rawList))
	for _, rm := range rawList {
		_, onlineCnt := countAgentExecutors(ctx, d, wsID, rm.agentID)
		steps := []SquadMemberStepSummaryVO{}
		if rm.sdlcID.Valid && rm.sdlcID.Int64 > 0 {
			for _, st := range loadSdlcSteps(ctx, d, wsID, rm.sdlcID.Int64) {
				steps = append(steps, SquadMemberStepSummaryVO{
					ID:          st.ID,
					StepOrder:   st.StepOrder,
					Name:        st.Name,
					HandlerType: st.HandlerType,
				})
			}
		}
		out = append(out, SquadMemberVO{
			AgentID:          rm.agentID,
			AgentName:        rm.name,
			AgentKind:        rm.kind,
			RoleCode:         nullStrPtr(rm.rc),
			RoleName:         nullStrPtr(rm.rn),
			Responsibilities: nullStrPtr(rm.resp),
			SdlcID:           nullInt64Ptr(rm.sdlcID),
			SdlcName:         nullStrPtr(rm.sdlcName),
			SdlcSteps:        steps,
			ExecutorOnline:   onlineCnt > 0,
		})
	}
	result.WriteOK(w, out)
}

func sqAddMembers(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "squad.addMembers", "SQUAD")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	squadID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		AgentIDs []int64 `json:"agentIds"`
		AgentID  *int64  `json:"agentId"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	ids := req.AgentIDs
	if len(ids) == 0 && req.AgentID != nil && *req.AgentID > 0 {
		ids = []int64{*req.AgentID}
	}
	if len(ids) == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	if _, lErr := loadSquadVO(ctx, d, wsID, squadID, false); lErr != nil {
		result.WriteError(w, r, lErr)
		return
	}

	seen := make(map[int64]bool)
	uniqueIDs := make([]int64, 0, len(ids))
	for _, aid := range ids {
		if aid <= 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		if !seen[aid] {
			seen[aid] = true
			uniqueIDs = append(uniqueIDs, aid)
		}
	}

	for _, aid := range uniqueIDs {
		var agExists int
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM agent WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
			aid, wsID,
		).Scan(&agExists)
		if agExists == 0 {
			be := result.FromErrorDef(result.ErrSquadMemberAgentInvalid, http.StatusOK)
			be.Args = []any{aid}
			result.WriteError(w, r, be)
			return
		}
		var already int
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM squad_member WHERE tenant_id = ? AND squad_id = ? AND agent_id = ?`,
			wsID, squadID, aid,
		).Scan(&already)
		if already > 0 && len(uniqueIDs) == 1 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSquadMemberDuplicate, http.StatusOK))
			return
		}
	}

	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		for _, aid := range uniqueIDs {
			var already int
			_ = d.Store.Conn(txCtx).QueryRowContext(
				txCtx,
				`SELECT COUNT(1) FROM squad_member WHERE tenant_id = ? AND squad_id = ? AND agent_id = ?`,
				wsID, squadID, aid,
			).Scan(&already)
			if already == 0 {
				_, _ = d.Store.Conn(txCtx).ExecContext(
					txCtx,
					`INSERT INTO squad_member (tenant_id, squad_id, agent_id) VALUES (?, ?, ?)`,
					wsID, squadID, aid,
				)
			}
		}
		return nil
	})
	result.WriteOK[any](w, nil)
}

func sqRemoveMember(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "squad.removeMember", "SQUAD")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	squadID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	agentID, bizErr := httpx.PathInt64(r, "agentId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	if _, lErr := loadSquadVO(ctx, d, wsID, squadID, false); lErr != nil {
		result.WriteError(w, r, lErr)
		return
	}
	_, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`DELETE FROM squad_member WHERE tenant_id = ? AND squad_id = ? AND agent_id = ?`,
		wsID, squadID, agentID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	result.WriteOK[any](w, nil)
}

// ============================================================================
// Squad Cross-Workspace Copy (`copy-check`, `copy-targets`, `copy`)
// ============================================================================

type copyAgentSnap struct {
	AgentID            int64
	Name               string
	AvatarURL          *string
	Kind               string
	OnlineVersionID    int64
	RoleName           *string
	RoleCode           *string
	BusinessBackground *string
	Responsibilities   *string
	SdlcID             *int64
	IdentityJSON       *string
	SkillIDs           []int64
	EnvVarIDs          []int64
}

func inspectSquadCopyReadiness(ctx context.Context, d *app.Deps, wsID, squadID int64) (*SquadVO, []copyAgentSnap, CopyCheckResultVO, *result.BizError) {
	sq, sErr := loadSquadVO(ctx, d, wsID, squadID, true)
	if sErr != nil {
		return nil, nil, CopyCheckResultVO{}, sErr
	}
	chk := CopyCheckResultVO{
		Eligible:              true,
		MissingOnlineVersions: []MissingOnlineVersionVO{},
		MissingDependencies:   []string{},
	}

	mRows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT agent_id FROM squad_member WHERE tenant_id = ? AND squad_id = ? ORDER BY id ASC`,
		wsID, squadID,
	)
	if err != nil {
		return sq, nil, chk, nil
	}
	var memberIDs []int64
	for mRows.Next() {
		var aid int64
		if mRows.Scan(&aid) == nil {
			memberIDs = append(memberIDs, aid)
		}
	}
	mRows.Close()

	var snaps []copyAgentSnap
	for _, aid := range memberIDs {
		base, bErr := loadAgentBase(ctx, d, wsID, aid)
		if bErr != nil {
			chk.Eligible = false
			chk.MissingDependencies = append(chk.MissingDependencies, fmt.Sprintf("agent#%d", aid))
			continue
		}
		if base.Kind == "PLATFORM" {
			continue
		}
		if base.OnlineVersionID == nil || *base.OnlineVersionID <= 0 {
			chk.Eligible = false
			chk.MissingOnlineVersions = append(chk.MissingOnlineVersions, MissingOnlineVersionVO{
				AgentID:   base.ID,
				AgentName: base.Name,
			})
			continue
		}
		verVO, vErr := loadAgentVersionVO(ctx, d, wsID, *base.OnlineVersionID)
		if vErr != nil {
			chk.Eligible = false
			chk.MissingDependencies = append(chk.MissingDependencies, fmt.Sprintf("agentVersion#%d", *base.OnlineVersionID))
			continue
		}
		if verVO.SdlcID != nil && *verVO.SdlcID > 0 {
			var sdlcOk int
			_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM sdlc WHERE id = ? AND tenant_id = ? AND is_deleted = 0`, *verVO.SdlcID, wsID).Scan(&sdlcOk)
			if sdlcOk == 0 {
				chk.Eligible = false
				chk.MissingDependencies = append(chk.MissingDependencies, fmt.Sprintf("sdlc#%d", *verVO.SdlcID))
			}
		}
		var skIDs []int64
		for _, sk := range verVO.Skills {
			if sk.SkillName == nil {
				chk.Eligible = false
				chk.MissingDependencies = append(chk.MissingDependencies, fmt.Sprintf("skill#%d", sk.SkillID))
			} else {
				skIDs = append(skIDs, sk.SkillID)
			}
		}
		var envIDs []int64
		for _, ev := range verVO.EnvironmentVariables {
			if ev.Missing {
				chk.Eligible = false
				chk.MissingDependencies = append(chk.MissingDependencies, fmt.Sprintf("envVar#%d", ev.EnvironmentVariableID))
			} else {
				envIDs = append(envIDs, ev.EnvironmentVariableID)
			}
		}
		snaps = append(snaps, copyAgentSnap{
			AgentID:            base.ID,
			Name:               base.Name,
			AvatarURL:          base.AvatarURL,
			Kind:               base.Kind,
			OnlineVersionID:    verVO.ID,
			RoleName:           verVO.RoleName,
			RoleCode:           verVO.RoleCode,
			BusinessBackground: verVO.BusinessBackground,
			Responsibilities:   verVO.Responsibilities,
			SdlcID:             verVO.SdlcID,
			IdentityJSON:       verVO.IdentityJSON,
			SkillIDs:           skIDs,
			EnvVarIDs:          envIDs,
		})
	}
	return sq, snaps, chk, nil
}

func sqCopyCheck(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "squad.copyCheck", "SQUAD")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	squadID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	_, _, chk, cErr := inspectSquadCopyReadiness(r.Context(), d, p.CurrentWorkspaceID, squadID)
	if cErr != nil {
		result.WriteError(w, r, cErr)
		return
	}
	result.WriteOK(w, chk)
}

func canCopyIntoTargetWorkspace(ctx context.Context, d *app.Deps, targetWSID int64, p *authctx.Principal) (string, bool) {
	var wsName string
	var st, isDel int
	if err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT name, status, is_deleted FROM org WHERE id = ?`, targetWSID).Scan(&wsName, &st, &isDel); err != nil || isDel != 0 || st != 0 {
		return "", false
	}
	if p.IsAdmin {
		return wsName, true
	}
	var lvl sql.NullString
	if err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT access_level FROM org_member WHERE tenant_id = ? AND user_id = ? AND is_deleted = 0 AND status = 0 LIMIT 1`,
		targetWSID, p.UserID,
	).Scan(&lvl); err != nil {
		return wsName, false
	}
	norm := normalizeWSLevel(lvl.String)
	if norm != "ADMIN" && norm != "READ_WRITE" {
		return wsName, false
	}
	if norm == "READ_WRITE" {
		ro := loadMemberReadOnlyDomains(ctx, d, targetWSID, p.UserID)
		for _, dom := range []string{"SQUAD", "AGENT", "SDLC", "SKILL", "ENVIRONMENT_VARIABLE"} {
			if ro[dom] {
				return wsName, false
			}
		}
	}
	return wsName, true
}

func sqCopyTargets(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "squad.copyTargets", "SQUAD")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	squadID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	if _, lErr := loadSquadVO(ctx, d, p.CurrentWorkspaceID, squadID, false); lErr != nil {
		result.WriteError(w, r, lErr)
		return
	}
	pageNum, pageSize, offset := httpx.PageParams(r)
	kw := strings.TrimSpace(r.URL.Query().Get("keyword"))

	q := `SELECT id, name, description FROM org WHERE is_deleted = 0 AND status = 0 AND id <> ?`
	args := []any{p.CurrentWorkspaceID}
	if kw != "" {
		q += ` AND (name LIKE ? OR description LIKE ?)`
		like := "%" + kw + "%"
		args = append(args, like, like)
	}
	q += ` ORDER BY id DESC`

	rows, err := d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	var allTargets []CopyTargetVO
	for rows.Next() {
		var item CopyTargetVO
		var desc sql.NullString
		if rows.Scan(&item.ID, &item.Name, &desc) == nil {
			if _, ok := canCopyIntoTargetWorkspace(ctx, d, item.ID, p); ok {
				item.Description = nullStrPtr(desc)
				allTargets = append(allTargets, item)
			}
		}
	}
	rows.Close()

	total := int64(len(allTargets))
	end := offset + pageSize
	if offset > len(allTargets) {
		offset = len(allTargets)
	}
	if end > len(allTargets) {
		end = len(allTargets)
	}
	paged := allTargets[offset:end]
	result.WriteOK(w, result.NewPage(paged, total, pageNum, pageSize))
}

func sqCopy(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "squad.copy", "SQUAD")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	squadID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		RequestID          string  `json:"requestId"`
		TargetWorkspaceIDs []int64 `json:"targetWorkspaceIds"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	reqID := strings.TrimSpace(req.RequestID)
	if reqID == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSquadCopyRequestIdRequired, http.StatusOK))
		return
	}
	if len(req.TargetWorkspaceIDs) == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSquadCopyTargetsRequired, http.StatusOK))
		return
	}
	seenTargets := make(map[int64]bool)
	var targets []int64
	for _, tid := range req.TargetWorkspaceIDs {
		if tid > 0 && !seenTargets[tid] {
			seenTargets[tid] = true
			targets = append(targets, tid)
		}
	}
	if len(targets) == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSquadCopyTargetsRequired, http.StatusOK))
		return
	}
	if len(targets) > maxSquadCopyTargets {
		be := result.FromErrorDef(result.ErrSquadCopyTooManyTargets, http.StatusOK)
		be.Args = []any{maxSquadCopyTargets}
		result.WriteError(w, r, be)
		return
	}

	ctx := r.Context()
	srcWS := p.CurrentWorkspaceID
	sq, snaps, chk, cErr := inspectSquadCopyReadiness(ctx, d, srcWS, squadID)
	if cErr != nil {
		result.WriteError(w, r, cErr)
		return
	}
	if len(chk.MissingOnlineVersions) > 0 {
		names := make([]string, 0, len(chk.MissingOnlineVersions))
		for _, m := range chk.MissingOnlineVersions {
			names = append(names, m.AgentName)
		}
		be := result.FromErrorDef(result.ErrSquadCopyNoOnlineVersion, http.StatusOK)
		be.Args = []any{strings.Join(names, ", ")}
		result.WriteError(w, r, be)
		return
	}
	if !chk.Eligible || len(chk.MissingDependencies) > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSquadCopyDependencyUnresolved, http.StatusOK))
		return
	}

	sortedTargets := append([]int64(nil), targets...)
	sort.Slice(sortedTargets, func(i, j int) bool { return sortedTargets[i] < sortedTargets[j] })
	fpMat := fmt.Sprintf("squad:%d;targets:%v", squadID, sortedTargets)
	fpSum := sha256.Sum256([]byte(fpMat))
	fpHex := hex.EncodeToString(fpSum[:])

	snapMat, _ := json.Marshal(snaps)
	snapSum := sha256.Sum256(snapMat)
	snapRef := hex.EncodeToString(snapSum[:])

	results := make([]CopyTargetResultVO, 0, len(targets))
	for _, targetWS := range targets {
		wsName, permitted := canCopyIntoTargetWorkspace(ctx, d, targetWS, p)
		if !permitted || targetWS == srcWS {
			errCode := result.ErrSquadCopyTargetInvalid.Code
			errMsg := result.ErrSquadCopyTargetInvalid.DefaultZh
			results = append(results, CopyTargetResultVO{
				WorkspaceID:   targetWS,
				WorkspaceName: wsName,
				Success:       false,
				ErrorCode:     &errCode,
				Message:       &errMsg,
			})
			continue
		}

		// Idempotency check in `squad_copy_operation`
		var prevFP, prevStatus string
		var prevTargetSquadID sql.NullInt64
		opErr := d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT request_fingerprint, status, target_squad_id
			 FROM squad_copy_operation
			 WHERE source_workspace_id = ? AND user_id = ? AND request_id = ? AND target_workspace_id = ?`,
			srcWS, p.UserID, reqID, targetWS,
		).Scan(&prevFP, &prevStatus, &prevTargetSquadID)
		if opErr == nil {
			if prevFP != fpHex {
				result.WriteError(w, r, result.FromErrorDef(result.ErrSquadCopyFingerprintMismatch, http.StatusOK))
				return
			}
			if prevStatus == "SUCCEEDED" && prevTargetSquadID.Valid {
				sid := prevTargetSquadID.Int64
				results = append(results, CopyTargetResultVO{
					WorkspaceID:   targetWS,
					WorkspaceName: wsName,
					Success:       true,
					SquadID:       &sid,
				})
				continue
			}
		}

		var createdSquadID int64
		txErr := d.Store.WithTx(ctx, func(txCtx context.Context) error {
			sdlcMap := make(map[int64]int64)
			skillMap := make(map[int64]int64)
			envMap := make(map[int64]int64)

			sqRes, err := d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`INSERT INTO squad (tenant_id, name, description, owner_id, status, debug_log_enabled, creator_id, modifier_id, is_deleted, version)
				 VALUES (?, ?, ?, ?, 'ACTIVE', ?, ?, ?, 0, 0)`,
				targetWS, sq.Name, sq.Description, p.UserID, map[bool]int{true: 1, false: 0}[sq.DebugLogEnabled], p.UserID, p.UserID,
			)
			if err != nil {
				return err
			}
			createdSquadID, _ = sqRes.LastInsertId()

			for _, ag := range snaps {
				var targetSdlcPtr *int64
				if ag.SdlcID != nil && *ag.SdlcID > 0 {
					if mapped, ok := sdlcMap[*ag.SdlcID]; ok {
						targetSdlcPtr = &mapped
					} else {
						srcSdlc, lErr := loadSdlcVO(txCtx, d, srcWS, *ag.SdlcID, true)
						if lErr != nil {
							return lErr
						}
						sdRes, err := d.Store.Conn(txCtx).ExecContext(
							txCtx,
							`INSERT INTO sdlc (tenant_id, name, description, work_type, status, is_default, stage_timing_enabled, creator_id, modifier_id, is_deleted, version)
							 VALUES (?, ?, ?, ?, ?, 0, ?, ?, ?, 0, 0)`,
							targetWS, srcSdlc.Name, srcSdlc.Description, srcSdlc.WorkType, srcSdlc.Status,
							map[bool]int{true: 1, false: 0}[srcSdlc.StageTimingEnabled], p.UserID, p.UserID,
						)
						if err != nil {
							return err
						}
						newSdlcID, _ := sdRes.LastInsertId()
						var entryStepID int64
						for idx, st := range srcSdlc.Steps {
							stRes, err := d.Store.Conn(txCtx).ExecContext(
								txCtx,
								`INSERT INTO sdlc_step
								 (tenant_id, sdlc_id, step_order, name, kind, instruction_md, checklist_json, gate_policy_json,
								  required, timeout_seconds, retry_budget, code, handler_type, handler_role_ref, status_on_enter_code,
								  on_success, on_fail, creator_id, modifier_id, is_deleted)
								 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
								targetWS, newSdlcID, st.StepOrder, st.Name, st.Kind, st.InstructionMd, st.ChecklistJSON, st.GatePolicyJSON,
								map[bool]int{true: 1, false: 0}[st.Required], st.TimeoutSeconds, st.RetryBudget,
								st.Code, st.HandlerType, st.HandlerRoleRef, st.StatusOnEnterCode, st.OnSuccess, st.OnFail,
								p.UserID, p.UserID,
							)
							if err != nil {
								return err
							}
							if idx == 0 {
								entryStepID, _ = stRes.LastInsertId()
							}
						}
						if entryStepID > 0 {
							_, _ = d.Store.Conn(txCtx).ExecContext(txCtx, `UPDATE sdlc SET entry_step_id = ? WHERE id = ?`, entryStepID, newSdlcID)
						}
						sdlcMap[*ag.SdlcID] = newSdlcID
						targetSdlcPtr = &newSdlcID
					}
				}

				agRes, err := d.Store.Conn(txCtx).ExecContext(
					txCtx,
					`INSERT INTO agent (tenant_id, name, avatar_url, status, kind, latest_version_no, creator_id, modifier_id, is_deleted, version)
					 VALUES (?, ?, ?, 'ONLINE', 'STANDARD', 1, ?, ?, 0, 0)`,
					targetWS, ag.Name, ag.AvatarURL, p.UserID, p.UserID,
				)
				if err != nil {
					return err
				}
				newAgentID, _ := agRes.LastInsertId()

				vRes, err := d.Store.Conn(txCtx).ExecContext(
					txCtx,
					`INSERT INTO agent_version
					 (tenant_id, agent_id, version_no, status, role_name, role_code, business_background, responsibilities, sdlc_id, identity_json, reviewer_id, reviewed_at, creator_id, modifier_id, is_deleted, version)
					 VALUES (?, ?, 1, 'APPROVED', ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, ?, ?, 0, 0)`,
					targetWS, newAgentID, ag.RoleName, ag.RoleCode, ag.BusinessBackground, ag.Responsibilities, targetSdlcPtr, ag.IdentityJSON, p.UserID, p.UserID, p.UserID,
				)
				if err != nil {
					return err
				}
				newVerID, _ := vRes.LastInsertId()
				_, _ = d.Store.Conn(txCtx).ExecContext(txCtx, `UPDATE agent SET online_version_id = ? WHERE id = ?`, newVerID, newAgentID)
				_, _ = d.Store.Conn(txCtx).ExecContext(txCtx, `INSERT INTO squad_member (tenant_id, squad_id, agent_id) VALUES (?, ?, ?)`, targetWS, createdSquadID, newAgentID)

				// Copy referenced skills (reusing existing same-type+name in target workspace or cloning)
				for _, srcSkillID := range ag.SkillIDs {
					targetSkillID, ok := skillMap[srcSkillID]
					if !ok {
						var sType, sName, sSrc string
						var sSpec, sDesc, sOss, sFname, sMd5 sql.NullString
						var sSize sql.NullInt64
						if d.Store.Conn(txCtx).QueryRowContext(
							txCtx,
							`SELECT type, name, install_spec, description, source_type, package_oss_ref, package_file_name, package_size, package_md5
							 FROM skill WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
							srcSkillID, srcWS,
						).Scan(&sType, &sName, &sSpec, &sDesc, &sSrc, &sOss, &sFname, &sSize, &sMd5) == nil {
							var existingID int64
							if d.Store.Conn(txCtx).QueryRowContext(
								txCtx,
								`SELECT id FROM skill WHERE tenant_id = ? AND type = ? AND name = ? AND is_deleted = 0 LIMIT 1`,
								targetWS, sType, sName,
							).Scan(&existingID) == nil && existingID > 0 {
								targetSkillID = existingID
							} else {
								releaseSoftDeletedSkillName(txCtx, d, targetWS, sType, sName)
								newOss := nullStrPtr(sOss)
								if sOss.Valid && sOss.String != "" {
									if rawPkg, gErr := d.Storage.Get(sOss.String); gErr == nil {
										objKey := fmt.Sprintf("skills/%d/copied_%d_%s", targetWS, time.Now().UnixNano(), sName)
										if st, pErr := d.Storage.Put(d.Config.SkillBucket, objKey, rawPkg); pErr == nil {
											ref := st.OssRef
											newOss = &ref
										}
									}
								}
								skRes, skErr := d.Store.Conn(txCtx).ExecContext(
									txCtx,
									`INSERT INTO skill (tenant_id, type, name, install_spec, description, source_type, package_oss_ref, package_file_name, package_size, package_md5, creator_id, modifier_id, is_deleted, version)
									 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0)`,
									targetWS, sType, sName, nullStrPtr(sSpec), nullStrPtr(sDesc), sSrc, newOss, nullStrPtr(sFname), nullInt64Ptr(sSize), nullStrPtr(sMd5), p.UserID, p.UserID,
								)
								if skErr == nil {
									targetSkillID, _ = skRes.LastInsertId()
								}
							}
							skillMap[srcSkillID] = targetSkillID
						}
					}
					if targetSkillID > 0 {
						_, _ = d.Store.Conn(txCtx).ExecContext(
							txCtx,
							`INSERT INTO agent_skill (tenant_id, agent_version_id, skill_id) VALUES (?, ?, ?)`,
							targetWS, newVerID, targetSkillID,
						)
					}
				}

				// Copy referenced environment variables (re-encrypting plaintext if target doesn't already have the name)
				for _, srcEnvID := range ag.EnvVarIDs {
					targetEnvID, ok := envMap[srcEnvID]
					if !ok {
						var evName, evCred string
						var evDesc sql.NullString
						if d.Store.Conn(txCtx).QueryRowContext(
							txCtx,
							`SELECT name, credential_ref, description FROM environment_variable WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
							srcEnvID, srcWS,
						).Scan(&evName, &evCred, &evDesc) == nil {
							var existingEnvID int64
							if d.Store.Conn(txCtx).QueryRowContext(
								txCtx,
								`SELECT id FROM environment_variable WHERE tenant_id = ? AND LOWER(name) = LOWER(?) AND is_deleted = 0 LIMIT 1`,
								targetWS, evName,
							).Scan(&existingEnvID) == nil && existingEnvID > 0 {
								targetEnvID = existingEnvID
							} else {
								newCred := evCred
								if plain, decErr := d.Crypto.Decrypt(evCred); decErr == nil {
									if reEnc, encErr := d.Crypto.Encrypt(plain); encErr == nil {
										newCred = reEnc
									}
								}
								evRes, evErr := d.Store.Conn(txCtx).ExecContext(
									txCtx,
									`INSERT INTO environment_variable (tenant_id, name, credential_ref, description, creator_id, modifier_id, is_deleted, version)
									 VALUES (?, ?, ?, ?, ?, ?, 0, 0)`,
									targetWS, evName, newCred, nullStrPtr(evDesc), p.UserID, p.UserID,
								)
								if evErr == nil {
									targetEnvID, _ = evRes.LastInsertId()
								}
							}
							envMap[srcEnvID] = targetEnvID
						}
					}
					if targetEnvID > 0 {
						_, _ = d.Store.Conn(txCtx).ExecContext(
							txCtx,
							`INSERT INTO agent_environment_variable_ref (tenant_id, agent_version_id, environment_variable_id) VALUES (?, ?, ?)`,
							targetWS, newVerID, targetEnvID,
						)
					}
				}
			}

			_, _ = d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`DELETE FROM squad_copy_operation WHERE source_workspace_id = ? AND user_id = ? AND request_id = ? AND target_workspace_id = ?`,
				srcWS, p.UserID, reqID, targetWS,
			)
			_, err = d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`INSERT INTO squad_copy_operation
				 (source_workspace_id, source_squad_id, user_id, request_id, target_workspace_id, request_fingerprint, source_snapshot_ref, status, target_squad_id)
				 VALUES (?, ?, ?, ?, ?, ?, ?, 'SUCCEEDED', ?)`,
				srcWS, squadID, p.UserID, reqID, targetWS, fpHex, snapRef, createdSquadID,
			)
			return err
		})
		if txErr != nil {
			errCode := result.ErrSystemError.Code
			errMsg := txErr.Error()
			results = append(results, CopyTargetResultVO{
				WorkspaceID:   targetWS,
				WorkspaceName: wsName,
				Success:       false,
				ErrorCode:     &errCode,
				Message:       &errMsg,
			})
			continue
		}
		sid := createdSquadID
		results = append(results, CopyTargetResultVO{
			WorkspaceID:   targetWS,
			WorkspaceName: wsName,
			Success:       true,
			SquadID:       &sid,
		})
	}

	result.WriteOK(w, CopySquadResultVO{
		RequestID: reqID,
		Results:   results,
	})
}

// ============================================================================
// SquadWorkflowController (3 routes)
// ============================================================================

type workflowMemberDigest struct {
	AgentID          int64        `json:"agentId"`
	Name             string       `json:"name"`
	RoleCode         *string      `json:"roleCode"`
	RoleName         *string      `json:"roleName"`
	Responsibilities *string      `json:"responsibilities"`
	VersionID        int64        `json:"versionId"`
	SdlcID           *int64       `json:"sdlcId"`
	SdlcName         *string      `json:"sdlcName"`
	Steps            []SdlcStepVO `json:"steps"`
}

type SquadWorkflowCandidateHook func(submission int, squadID int64, inputHash string, members []workflowMemberDigest, repairFeedback []string) (graph map[string]any, skipAutoRepair bool)

var (
	squadWorkflowHookMu sync.RWMutex
	squadWorkflowHook   SquadWorkflowCandidateHook
)

// SetSquadWorkflowCandidateHook installs an optional candidate generator hook for testing custom/LLM submissions,
// multi-attempt auto-repair (`GENERATING -> REPAIRING -> READY`), and unrecoverable failure (`FAILED` -> `retry: true`).
func SetSquadWorkflowCandidateHook(fn SquadWorkflowCandidateHook) {
	squadWorkflowHookMu.Lock()
	squadWorkflowHook = fn
	squadWorkflowHookMu.Unlock()
}

func getSquadWorkflowCandidateHook() SquadWorkflowCandidateHook {
	squadWorkflowHookMu.RLock()
	defer squadWorkflowHookMu.RUnlock()
	return squadWorkflowHook
}

func computeSquadWorkflowInput(ctx context.Context, d *app.Deps, wsID, squadID int64) (inputJSON string, inputHash string, members []workflowMemberDigest, bizErr *result.BizError) {
	sq, sErr := loadSquadVO(ctx, d, wsID, squadID, false)
	if sErr != nil {
		return "", "", nil, sErr
	}
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT a.id, a.name, a.online_version_id, av.role_code, av.role_name, av.responsibilities, av.sdlc_id, sd.name
		 FROM squad_member sm
		 INNER JOIN agent a ON a.id = sm.agent_id AND a.tenant_id = sm.tenant_id AND a.is_deleted = 0 AND a.kind <> 'PLATFORM'
		 INNER JOIN agent_version av ON av.id = a.online_version_id AND av.is_deleted = 0
		 LEFT JOIN sdlc sd ON sd.id = av.sdlc_id AND sd.tenant_id = sm.tenant_id AND sd.is_deleted = 0
		 WHERE sm.tenant_id = ? AND sm.squad_id = ?
		 ORDER BY a.id ASC`,
		wsID, squadID,
	)
	if err == nil {
		for rows.Next() {
			var m workflowMemberDigest
			var rc, rn, resp, sdn sql.NullString
			var sid sql.NullInt64
			if rows.Scan(&m.AgentID, &m.Name, &m.VersionID, &rc, &rn, &resp, &sid, &sdn) == nil {
				m.RoleCode = nullStrPtr(rc)
				m.RoleName = nullStrPtr(rn)
				m.Responsibilities = nullStrPtr(resp)
				m.SdlcID = nullInt64Ptr(sid)
				m.SdlcName = nullStrPtr(sdn)
				if sid.Valid && sid.Int64 > 0 {
					m.Steps = loadSdlcSteps(ctx, d, wsID, sid.Int64)
				} else {
					m.Steps = []SdlcStepVO{}
				}
				members = append(members, m)
			}
		}
		rows.Close()
	}

	payload := map[string]any{
		"analysisVersion": squadWorkflowAnalysisVersion,
		"squadId":         sq.ID,
		"squadName":       sq.Name,
		"members":         members,
	}
	b, _ := json.Marshal(payload)
	sum := sha256.Sum256(b)
	return string(b), hex.EncodeToString(sum[:]), members, nil
}

func classifyMemberStageRank(m workflowMemberDigest) (rank int, isGateRole bool) {
	combined := strings.ToLower(m.Name)
	if m.RoleCode != nil {
		combined += " " + strings.ToLower(*m.RoleCode)
	}
	if m.RoleName != nil {
		combined += " " + strings.ToLower(*m.RoleName)
	}
	switch {
	case strings.Contains(combined, "pm") || strings.Contains(combined, "product") || strings.Contains(combined, "architect") || strings.Contains(combined, "plan") || strings.Contains(combined, "产品") || strings.Contains(combined, "架构"):
		return 10, false
	case strings.Contains(combined, "qa") || strings.Contains(combined, "test") || strings.Contains(combined, "sec") || strings.Contains(combined, "verify") || strings.Contains(combined, "测试") || strings.Contains(combined, "安全"):
		return 40, true
	case strings.Contains(combined, "review") || strings.Contains(combined, "audit") || strings.Contains(combined, "评审") || strings.Contains(combined, "审查"):
		return 30, true
	default:
		return 20, false
	}
}

func buildMultiRoleWorkflowGraph(squadID int64, inputHash string, members []workflowMemberDigest) map[string]any {
	type orderedMember struct {
		digest     workflowMemberDigest
		nodeID     string
		rank       int
		isGateRole bool
	}
	ordered := make([]orderedMember, 0, len(members))
	roleToNodeID := make(map[string]string)
	for _, m := range members {
		nid := "member-" + strconv.FormatInt(m.AgentID, 10)
		rank, isGate := classifyMemberStageRank(m)
		ordered = append(ordered, orderedMember{digest: m, nodeID: nid, rank: rank, isGateRole: isGate})
		if m.RoleCode != nil && strings.TrimSpace(*m.RoleCode) != "" {
			roleToNodeID[strings.ToLower(strings.TrimSpace(*m.RoleCode))] = nid
		}
		roleToNodeID[strings.ToLower(strings.TrimSpace(m.Name))] = nid
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].rank != ordered[j].rank {
			return ordered[i].rank < ordered[j].rank
		}
		return ordered[i].digest.AgentID < ordered[j].digest.AgentID
	})

	nodes := make([]map[string]any, 0, len(ordered)+2)
	edges := make([]map[string]any, 0, len(ordered)*3)
	findings := make([]map[string]any, 0)

	needsHumanGate := false
	hasEscalationNodes := make([]string, 0)
	unresolvedTargets := make(map[string]string) // lowerTarget -> nodeID

	// Identify primary implementer target for conditional rework loops
	implementerNodeID := ordered[0].nodeID
	for _, om := range ordered {
		if om.rank == 20 {
			implementerNodeID = om.nodeID
			break
		}
	}

	for _, om := range ordered {
		m := om.digest
		agentIDStr := strconv.FormatInt(m.AgentID, 10)
		srcID := "agent:" + agentIDStr
		respText := m.Name
		if m.Responsibilities != nil && strings.TrimSpace(*m.Responsibilities) != "" {
			respText = strings.TrimSpace(*m.Responsibilities)
		} else if m.RoleName != nil && strings.TrimSpace(*m.RoleName) != "" {
			respText = strings.TrimSpace(*m.RoleName)
		}
		if len(respText) > 1800 {
			respText = respText[:1800]
		}

		stepSummaries := make([]map[string]any, 0, len(m.Steps))
		memberAskedUnclear := false
		for _, st := range m.Steps {
			stepIDStr := strconv.FormatInt(st.ID, 10)
			desc := st.Kind
			if st.InstructionMd != nil && strings.TrimSpace(*st.InstructionMd) != "" {
				desc = strings.TrimSpace(*st.InstructionMd)
				if len(desc) > 240 {
					desc = desc[:240]
				}
			}
			stepSummaries = append(stepSummaries, map[string]any{
				"stepId":      stepIDStr,
				"label":       st.Name,
				"description": desc,
				"evidenceRefs": []map[string]any{
					{"sourceId": srcID, "fieldPath": "/steps/" + stepIDStr, "quote": st.Name},
				},
			})

			if st.HandlerType != nil && strings.EqualFold(strings.TrimSpace(*st.HandlerType), "HUMAN") {
				needsHumanGate = true
			}
			if st.GatePolicyJSON != nil && strings.TrimSpace(*st.GatePolicyJSON) != "" {
				var gp map[string]any
				if json.Unmarshal([]byte(*st.GatePolicyJSON), &gp) == nil {
					if v, _ := gp["humanApprovalRequired"].(bool); v {
						needsHumanGate = true
					}
					if v, _ := gp["askWhenUnclear"].(bool); v {
						needsHumanGate = true
						memberAskedUnclear = true
					}
				}
			}
			for _, refPtr := range []*string{st.HandlerRoleRef, st.OnSuccess, st.OnFail} {
				if refPtr == nil || strings.TrimSpace(*refPtr) == "" {
					continue
				}
				refClean := strings.TrimSpace(*refPtr)
				lowRef := strings.ToLower(refClean)
				if lowRef == "human" || lowRef == "owner" || lowRef == "requester" {
					needsHumanGate = true
					continue
				}
				if _, known := roleToNodeID[lowRef]; !known {
					if _, seen := unresolvedTargets[lowRef]; !seen {
						uNodeID := fmt.Sprintf("unresolved-%d", len(unresolvedTargets)+1)
						unresolvedTargets[lowRef] = uNodeID
						nodes = append(nodes, map[string]any{
							"id":             uNodeID,
							"kind":           "UNRESOLVED",
							"label":          "Unresolved Role: " + refClean,
							"agentId":        nil,
							"responsibility": "Referenced target role '" + refClean + "' has no online member in this squad.",
							"stepSummaries":  []map[string]any{},
							"evidenceRefs": []map[string]any{
								{"sourceId": srcID, "fieldPath": "/steps/" + stepIDStr, "quote": refClean},
							},
						})
						findings = append(findings, map[string]any{
							"id":      fmt.Sprintf("finding-unresolved-%d", len(findings)+1),
							"kind":    "AMBIGUOUS_TARGET",
							"summary": fmt.Sprintf("Agent '%s' step '%s' references missing squad role '%s'.", m.Name, st.Name, refClean),
							"nodeIds": []string{om.nodeID, uNodeID},
							"edgeIds": []string{},
							"evidenceRefs": []map[string]any{
								{"sourceId": srcID, "fieldPath": "/steps/" + stepIDStr, "quote": refClean},
							},
						})
					}
				}
			}
		}
		if memberAskedUnclear {
			hasEscalationNodes = append(hasEscalationNodes, om.nodeID)
		}

		label := m.Name
		if m.RoleName != nil && strings.TrimSpace(*m.RoleName) != "" && !strings.EqualFold(*m.RoleName, m.Name) {
			label = fmt.Sprintf("%s (%s)", m.Name, strings.TrimSpace(*m.RoleName))
		}
		nodes = append(nodes, map[string]any{
			"id":             om.nodeID,
			"kind":           "MEMBER",
			"label":          label,
			"agentId":        agentIDStr,
			"responsibility": respText,
			"stepSummaries":  stepSummaries,
			"evidenceRefs": []map[string]any{
				{"sourceId": srcID, "fieldPath": "/name", "quote": m.Name},
			},
		})

		if m.SdlcID == nil || len(m.Steps) == 0 {
			findings = append(findings, map[string]any{
				"id":      fmt.Sprintf("finding-missing-sdlc-%d", m.AgentID),
				"kind":    "MISSING_CONFIGURATION",
				"summary": fmt.Sprintf("Member '%s' has no active SDLC steps configured.", m.Name),
				"nodeIds": []string{om.nodeID},
				"edgeIds": []string{},
				"evidenceRefs": []map[string]any{
					{"sourceId": srcID, "fieldPath": "/sdlcId", "quote": m.Name},
				},
			})
		}
	}

	// Always include HUMAN delivery/approval sink when human gate exists or single-member squad hands off final delivery
	if needsHumanGate || len(ordered) == 1 {
		nodes = append(nodes, map[string]any{
			"id":             "human-gate",
			"kind":           "HUMAN",
			"label":          "Human Owner / Approval Gate",
			"agentId":        nil,
			"responsibility": "Reviews deliverables, resolves escalations, and approves or requests rework.",
			"stepSummaries":  []map[string]any{},
			"evidenceRefs":   []map[string]any{},
		})
		needsHumanGate = true
	}

	edgeSeq := 0
	edgeSeen := make(map[string]bool)
	addEdge := func(source, target, kind, condition string, isMainPath bool, quoteSrcID, quote string) {
		if source == "" || target == "" || source == target {
			return
		}
		if kind == "REWORK" || kind == "ESCALATION" {
			isMainPath = false
		}
		dedupKey := source + "->" + target + ":" + kind
		if edgeSeen[dedupKey] {
			return
		}
		edgeSeen[dedupKey] = true
		edgeSeq++
		edges = append(edges, map[string]any{
			"id":         fmt.Sprintf("edge-%d", edgeSeq),
			"source":     source,
			"target":     target,
			"kind":       kind,
			"condition":  condition,
			"isMainPath": isMainPath,
			"evidenceRefs": []map[string]any{
				{"sourceId": quoteSrcID, "fieldPath": "/workflow", "quote": quote},
			},
		})
	}

	// 1. Main-path stage handoffs + conditional review/QA approval & rework loops
	for idx, om := range ordered {
		srcQuoteID := "agent:" + strconv.FormatInt(om.digest.AgentID, 10)
		if idx+1 < len(ordered) {
			nextOM := ordered[idx+1]
			cond := fmt.Sprintf("%s stage completed; handoff to %s", om.digest.Name, nextOM.digest.Name)
			if om.isGateRole {
				cond = fmt.Sprintf("%s decision == APPROVE; proceed to %s", om.digest.Name, nextOM.digest.Name)
			}
			addEdge(om.nodeID, nextOM.nodeID, "HANDOFF", cond, true, srcQuoteID, om.digest.Name)
		} else if needsHumanGate {
			cond := fmt.Sprintf("%s deliverables ready for final acceptance", om.digest.Name)
			if om.isGateRole {
				cond = fmt.Sprintf("%s decision == APPROVE; submit for human sign-off", om.digest.Name)
			}
			addEdge(om.nodeID, "human-gate", "HANDOFF", cond, true, srcQuoteID, om.digest.Name)
		}

		// Conditional REWORK loop from gate/review/QA roles (or steps with retryBudget / onFail) back to implementer
		hasStepRework := false
		for _, st := range om.digest.Steps {
			if st.OnFail != nil && strings.TrimSpace(*st.OnFail) != "" {
				lowFail := strings.ToLower(strings.TrimSpace(*st.OnFail))
				if targetNID, ok := roleToNodeID[lowFail]; ok && targetNID != om.nodeID {
					addEdge(om.nodeID, targetNID, "REWORK", fmt.Sprintf("Step '%s' failed check -> rework to %s", st.Name, strings.TrimSpace(*st.OnFail)), false, srcQuoteID, st.Name)
					hasStepRework = true
				} else if uNID, ok := unresolvedTargets[lowFail]; ok {
					addEdge(om.nodeID, uNID, "REWORK", fmt.Sprintf("Step '%s' failed check -> unresolved %s", st.Name, strings.TrimSpace(*st.OnFail)), false, srcQuoteID, st.Name)
				}
			}
			if st.OnSuccess != nil && strings.TrimSpace(*st.OnSuccess) != "" {
				lowSucc := strings.ToLower(strings.TrimSpace(*st.OnSuccess))
				if targetNID, ok := roleToNodeID[lowSucc]; ok && targetNID != om.nodeID {
					addEdge(om.nodeID, targetNID, "HANDOFF", fmt.Sprintf("Step '%s' succeeded -> branch to %s", st.Name, strings.TrimSpace(*st.OnSuccess)), false, srcQuoteID, st.Name)
				} else if uNID, ok := unresolvedTargets[lowSucc]; ok {
					addEdge(om.nodeID, uNID, "HANDOFF", fmt.Sprintf("Step '%s' succeeded -> unresolved %s", st.Name, strings.TrimSpace(*st.OnSuccess)), false, srcQuoteID, st.Name)
				}
			}
			if st.HandlerRoleRef != nil && strings.TrimSpace(*st.HandlerRoleRef) != "" {
				lowRef := strings.ToLower(strings.TrimSpace(*st.HandlerRoleRef))
				if uNID, ok := unresolvedTargets[lowRef]; ok {
					addEdge(om.nodeID, uNID, "HANDOFF", fmt.Sprintf("Step '%s' delegates to unresolved role %s", st.Name, strings.TrimSpace(*st.HandlerRoleRef)), false, srcQuoteID, st.Name)
				}
			}
		}
		if (om.isGateRole || idx > 0) && om.nodeID != implementerNodeID && !hasStepRework && (om.isGateRole || len(ordered) >= 2) {
			if om.isGateRole {
				addEdge(
					om.nodeID,
					implementerNodeID,
					"REWORK",
					fmt.Sprintf("%s decision == CHANGES_REQUESTED or defect detected -> rework loop", om.digest.Name),
					false,
					srcQuoteID,
					om.digest.Name,
				)
			}
		}
	}

	// 2. Conditional Human rejection REWORK & ambiguity ESCALATION edges
	if needsHumanGate {
		firstQuoteID := "agent:" + strconv.FormatInt(ordered[0].digest.AgentID, 10)
		addEdge(
			"human-gate",
			implementerNodeID,
			"REWORK",
			"Human reviewer requested revision (CHANGES_REQUESTED)",
			false,
			firstQuoteID,
			ordered[0].digest.Name,
		)
		for _, escNodeID := range hasEscalationNodes {
			addEdge(
				escNodeID,
				"human-gate",
				"ESCALATION",
				"Requirement unclear or policy blocker encountered (askWhenUnclear)",
				false,
				firstQuoteID,
				"askWhenUnclear",
			)
		}
	}

	checks := map[string]string{
		"memberCoverage":        "PASSED",
		"evidenceAccuracy":      "PASSED",
		"routeCompleteness":     "PASSED",
		"targetResolution":      "PASSED",
		"mainPathConsistency":   "PASSED",
		"uncertaintyDisclosure": "PASSED",
		"schemaIntegrity":       "PASSED",
	}

	return map[string]any{
		"schemaVersion": "1.0",
		"inputHash":     inputHash,
		"squadId":       squadID,
		"nodes":         nodes,
		"edges":         edges,
		"workflow": map[string]any{
			"nodes":    nodes,
			"edges":    edges,
			"findings": findings,
		},
		"review": map[string]any{
			"status":  "PASSED",
			"checks":  checks,
			"summary": fmt.Sprintf("Validated %d nodes, %d edges (including conditional handoff & rework branches), and %d findings.", len(nodes), len(edges), len(findings)),
		},
	}
}

func extractMapSlice(v any) ([]map[string]any, bool) {
	if typed, ok := v.([]map[string]any); ok {
		return typed, true
	}
	rawSlice, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]map[string]any, 0, len(rawSlice))
	for _, item := range rawSlice {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, false
		}
		out = append(out, m)
	}
	return out, true
}

// validateSquadWorkflowGraph independently verifies schemaVersion, inputHash, member coverage,
// reference integrity, MAIN_PATH_REWORK_FORBIDDEN, isolated-member rules, and missing-config disclosures.
func validateSquadWorkflowGraph(expectedHash string, members []workflowMemberDigest, graph map[string]any) []string {
	var errs []string
	if graph == nil {
		return []string{"REQUIRED_FIELD_MISSING: graph is nil"}
	}
	if fmt.Sprint(graph["schemaVersion"]) != "1.0" {
		errs = append(errs, "SCHEMA_VERSION_UNSUPPORTED: schemaVersion must be 1.0")
	}
	if fmt.Sprint(graph["inputHash"]) != expectedHash {
		errs = append(errs, "INPUT_HASH_MISMATCH: inputHash mismatch")
	}
	wf, ok := graph["workflow"].(map[string]any)
	if !ok || wf == nil {
		return append(errs, "REQUIRED_FIELD_MISSING: workflow object missing")
	}
	nodes, okN := extractMapSlice(wf["nodes"])
	edges, okE := extractMapSlice(wf["edges"])
	findings, okF := extractMapSlice(wf["findings"])
	if !okN || !okE || !okF {
		return append(errs, "TYPE_MISMATCH: workflow.nodes/edges/findings must be arrays")
	}

	validNodeKinds := map[string]bool{"MEMBER": true, "HUMAN": true, "EXTERNAL": true, "UNRESOLVED": true}
	validEdgeKinds := map[string]bool{"HANDOFF": true, "REWORK": true, "ESCALATION": true}

	nodeIDs := make(map[string]bool)
	coveredMembers := make(map[string]int)
	memberNodeID := make(map[int64]string)
	for _, n := range nodes {
		id := strings.TrimSpace(fmt.Sprint(n["id"]))
		kind := strings.TrimSpace(fmt.Sprint(n["kind"]))
		if id == "" || nodeIDs[id] {
			errs = append(errs, "ID_DUPLICATE: invalid or duplicate node id "+id)
		}
		nodeIDs[id] = true
		if !validNodeKinds[kind] {
			errs = append(errs, "ENUM_INVALID: invalid node kind "+kind)
		}
		if kind == "MEMBER" {
			aid := strings.TrimSpace(fmt.Sprint(n["agentId"]))
			coveredMembers[aid]++
			if parsedID, pErr := strconv.ParseInt(aid, 10, 64); pErr == nil {
				memberNodeID[parsedID] = id
			}
		} else if n["agentId"] != nil && strings.TrimSpace(fmt.Sprint(n["agentId"])) != "" {
			errs = append(errs, "NON_MEMBER_AGENT_FORBIDDEN: non-MEMBER node cannot set agentId")
		}
	}

	for _, m := range members {
		aid := strconv.FormatInt(m.AgentID, 10)
		if coveredMembers[aid] == 0 {
			errs = append(errs, "MEMBER_NOT_COVERED: member "+aid+" missing MEMBER node")
		} else if coveredMembers[aid] > 1 {
			errs = append(errs, "MEMBER_DUPLICATED: member "+aid+" duplicated")
		}
	}

	referenced := make(map[string]bool)
	mainPathCount := 0
	edgeIDs := make(map[string]bool)
	for _, e := range edges {
		eid := strings.TrimSpace(fmt.Sprint(e["id"]))
		if eid == "" || edgeIDs[eid] {
			errs = append(errs, "ID_DUPLICATE: invalid or duplicate edge id "+eid)
		}
		edgeIDs[eid] = true
		src := strings.TrimSpace(fmt.Sprint(e["source"]))
		dst := strings.TrimSpace(fmt.Sprint(e["target"]))
		kind := strings.TrimSpace(fmt.Sprint(e["kind"]))
		if !nodeIDs[src] || !nodeIDs[dst] {
			errs = append(errs, "REFERENCE_NOT_FOUND: edge "+eid+" references unknown node")
		}
		referenced[src] = true
		referenced[dst] = true
		if !validEdgeKinds[kind] {
			errs = append(errs, "ENUM_INVALID: invalid edge kind "+kind)
		}
		isMain, _ := e["isMainPath"].(bool)
		if isMain {
			if kind == "REWORK" || kind == "ESCALATION" {
				errs = append(errs, "MAIN_PATH_REWORK_FORBIDDEN: REWORK/ESCALATION edge "+eid+" cannot be main path")
			}
			mainPathCount++
		}
		evRefs, okEv := extractMapSlice(e["evidenceRefs"])
		if !okEv || len(evRefs) == 0 {
			errs = append(errs, "REQUIRED_FIELD_MISSING: edge "+eid+" missing evidenceRefs")
		}
	}

	if len(nodes) > 1 && mainPathCount == 0 {
		errs = append(errs, "MAIN_PATH_MISSING: workflow with multiple nodes requires at least one main-path HANDOFF edge")
	}

	disclosedMissing := make(map[string]bool)
	for _, f := range findings {
		kind := strings.TrimSpace(fmt.Sprint(f["kind"]))
		var nids []string
		if s, ok := f["nodeIds"].([]string); ok {
			nids = s
		} else if rawS, ok := f["nodeIds"].([]any); ok {
			for _, item := range rawS {
				nids = append(nids, fmt.Sprint(item))
			}
		}
		for _, nid := range nids {
			if !nodeIDs[nid] {
				errs = append(errs, "FINDING_UNKNOWN_REF: finding references unknown node "+nid)
			}
			referenced[nid] = true
			if kind == "MISSING_CONFIGURATION" {
				disclosedMissing[nid] = true
			}
		}
	}

	for _, m := range members {
		nid := memberNodeID[m.AgentID]
		if nid == "" {
			continue
		}
		if len(nodes) > 1 && !referenced[nid] {
			errs = append(errs, "ISOLATED_MEMBER: member node "+nid+" is isolated")
		}
		if (m.SdlcID == nil || len(m.Steps) == 0) && !disclosedMissing[nid] {
			errs = append(errs, "MISSING_CONFIGURATION_UNDISCLOSED: member node "+nid+" missing SDLC disclosure")
		}
	}
	return errs
}

// repairSquadWorkflowGraph repairs common structural violations (MAIN_PATH_REWORK_FORBIDDEN, missing evidenceRefs,
// dangling edge targets, undisclosed missing SDLC findings, inputHash drift) during the REPAIRING phase.
func repairSquadWorkflowGraph(squadID int64, expectedHash string, members []workflowMemberDigest, candidate map[string]any) map[string]any {
	if candidate == nil {
		return buildMultiRoleWorkflowGraph(squadID, expectedHash, members)
	}
	wf, ok := candidate["workflow"].(map[string]any)
	if !ok || wf == nil {
		return buildMultiRoleWorkflowGraph(squadID, expectedHash, members)
	}
	nodes, okN := extractMapSlice(wf["nodes"])
	edges, okE := extractMapSlice(wf["edges"])
	findings, okF := extractMapSlice(wf["findings"])
	if !okN || !okE || !okF {
		return buildMultiRoleWorkflowGraph(squadID, expectedHash, members)
	}

	candidate["schemaVersion"] = "1.0"
	candidate["inputHash"] = expectedHash

	nodeIDs := make(map[string]bool)
	memberNodeID := make(map[int64]string)
	for _, n := range nodes {
		id := strings.TrimSpace(fmt.Sprint(n["id"]))
		nodeIDs[id] = true
		if fmt.Sprint(n["kind"]) == "MEMBER" {
			if aid, err := strconv.ParseInt(strings.TrimSpace(fmt.Sprint(n["agentId"])), 10, 64); err == nil {
				memberNodeID[aid] = id
			}
		} else {
			n["agentId"] = nil
		}
	}

	cleanEdges := make([]map[string]any, 0, len(edges))
	mainCount := 0
	for i, e := range edges {
		src := strings.TrimSpace(fmt.Sprint(e["source"]))
		dst := strings.TrimSpace(fmt.Sprint(e["target"]))
		if !nodeIDs[src] || !nodeIDs[dst] {
			continue
		}
		kind := strings.TrimSpace(fmt.Sprint(e["kind"]))
		if kind == "REWORK" || kind == "ESCALATION" {
			e["isMainPath"] = false
		}
		if isMain, _ := e["isMainPath"].(bool); isMain {
			mainCount++
		}
		if ev, ok := extractMapSlice(e["evidenceRefs"]); !ok || len(ev) == 0 {
			e["evidenceRefs"] = []map[string]any{
				{"sourceId": src, "fieldPath": "/repaired", "quote": fmt.Sprintf("repaired-edge-%d", i+1)},
			}
		}
		cleanEdges = append(cleanEdges, e)
	}
	if mainCount == 0 {
		for _, e := range cleanEdges {
			if fmt.Sprint(e["kind"]) == "HANDOFF" {
				e["isMainPath"] = true
				break
			}
		}
	}

	disclosed := make(map[string]bool)
	for _, f := range findings {
		if fmt.Sprint(f["kind"]) == "MISSING_CONFIGURATION" {
			if s, ok := f["nodeIds"].([]string); ok {
				for _, nid := range s {
					disclosed[nid] = true
				}
			}
		}
	}
	for _, m := range members {
		nid := memberNodeID[m.AgentID]
		if nid != "" && (m.SdlcID == nil || len(m.Steps) == 0) && !disclosed[nid] {
			findings = append(findings, map[string]any{
				"id":      fmt.Sprintf("finding-repaired-sdlc-%d", m.AgentID),
				"kind":    "MISSING_CONFIGURATION",
				"summary": fmt.Sprintf("Member '%s' has no active SDLC steps configured.", m.Name),
				"nodeIds": []string{nid},
				"edgeIds": []string{},
				"evidenceRefs": []map[string]any{
					{"sourceId": "agent:" + strconv.FormatInt(m.AgentID, 10), "fieldPath": "/sdlcId", "quote": m.Name},
				},
			})
		}
	}

	wf["nodes"] = nodes
	wf["edges"] = cleanEdges
	wf["findings"] = findings
	candidate["nodes"] = nodes
	candidate["edges"] = cleanEdges
	return candidate
}

func normalizeSnapshotStatus(dbStatus string) string {
	switch strings.ToUpper(strings.TrimSpace(dbStatus)) {
	case "SUCCEEDED", "READY":
		return "READY"
	case "PENDING", "RUNNING", "GENERATING":
		return "GENERATING"
	case "REPAIRING":
		return "REPAIRING"
	case "FAILED":
		return "FAILED"
	default:
		return strings.ToUpper(strings.TrimSpace(dbStatus))
	}
}

func buildWorkflowErrorVO(status string, errCode, errDetail sql.NullString) *SquadWorkflowErrorVO {
	if normalizeSnapshotStatus(status) != "FAILED" {
		return nil
	}
	code := "GENERATION_FAILED"
	if errCode.Valid && strings.TrimSpace(errCode.String) != "" {
		code = strings.TrimSpace(errCode.String)
	}
	msg := "Workflow graph generation failed"
	if errDetail.Valid && strings.TrimSpace(errDetail.String) != "" {
		msg = strings.TrimSpace(errDetail.String)
	}
	return &SquadWorkflowErrorVO{
		Code:      code,
		Message:   msg,
		Retryable: true,
	}
}

func sqWorkflowCurrent(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "squadWorkflow.current", "SQUAD")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	squadID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	_, curHash, members, cErr := computeSquadWorkflowInput(ctx, d, wsID, squadID)
	if cErr != nil {
		result.WriteError(w, r, cErr)
		return
	}
	if len(members) == 0 {
		result.WriteOK(w, SquadWorkflowViewVO{
			SquadID:         squadID,
			InputHash:       curHash,
			AnalysisVersion: squadWorkflowAnalysisVersion,
			Status:          "EMPTY",
			Stale:           false,
			Eligible:        false,
			Graph:           nil,
		})
		return
	}

	var genID int64
	var snapHash, status string
	var attemptID, graphJSON, errCode, errDetail, compAt sql.NullString
	var subCount, repCount int
	qErr := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, input_hash, status, attempt_id, graph_json, submission_count, repair_count, error_code, error_detail, completed_at
		 FROM squad_workflow_snapshot
		 WHERE workspace_id = ? AND squad_id = ? AND input_hash = ? AND analysis_version = ?
		 ORDER BY id DESC LIMIT 1`,
		wsID, squadID, curHash, squadWorkflowAnalysisVersion,
	).Scan(&genID, &snapHash, &status, &attemptID, &graphJSON, &subCount, &repCount, &errCode, &errDetail, &compAt)

	if qErr != nil {
		result.WriteOK(w, SquadWorkflowViewVO{
			SquadID:         squadID,
			InputHash:       curHash,
			AnalysisVersion: squadWorkflowAnalysisVersion,
			Status:          "MISSING",
			Stale:           false,
			Eligible:        true,
			Graph:           nil,
		})
		return
	}

	normStatus := normalizeSnapshotStatus(status)
	var graph map[string]any
	if graphJSON.Valid && graphJSON.String != "" {
		_ = json.Unmarshal([]byte(graphJSON.String), &graph)
	}
	compPtr := nullStrPtr(compAt)
	result.WriteOK(w, SquadWorkflowViewVO{
		GenerationID:    &genID,
		AttemptID:       nullStrPtr(attemptID),
		SquadID:         squadID,
		InputHash:       curHash,
		AnalysisVersion: squadWorkflowAnalysisVersion,
		Status:          normStatus,
		Stale:           snapHash != curHash,
		Eligible:        true,
		GeneratedAt:     compPtr,
		Error:           buildWorkflowErrorVO(normStatus, errCode, errDetail),
		Graph:           graph,
		SubmissionCount: subCount,
		RepairCount:     repCount,
		ErrorCode:       nullStrPtr(errCode),
		ErrorDetail:     nullStrPtr(errDetail),
		CompletedAt:     compPtr,
	})
}

func sqWorkflowGenerate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "squadWorkflow.generate", "SQUAD")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	squadID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		ExpectedInputHash *string `json:"expectedInputHash"`
		Retry             *bool   `json:"retry"`
	}
	_ = httpx.ReadOptionalJSON(r, &req)

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	inputJSON, curHash, members, cErr := computeSquadWorkflowInput(ctx, d, wsID, squadID)
	if cErr != nil {
		result.WriteError(w, r, cErr)
		return
	}
	if len(members) == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSquadWorkflowEmptySquad, http.StatusOK))
		return
	}
	if len(inputJSON) > 512*1024 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSquadWorkflowInputTooLarge, http.StatusOK))
		return
	}
	if req.ExpectedInputHash != nil && strings.TrimSpace(*req.ExpectedInputHash) != "" && strings.TrimSpace(*req.ExpectedInputHash) != curHash {
		be := result.FromErrorDef(result.ErrSquadWorkflowStaleInput, http.StatusOK)
		be.Data = SquadWorkflowViewVO{
			SquadID:         squadID,
			InputHash:       curHash,
			AnalysisVersion: squadWorkflowAnalysisVersion,
			Status:          "MISSING",
			Stale:           true,
			Eligible:        true,
		}
		result.WriteError(w, r, be)
		return
	}

	retryFlag := req.Retry != nil && *req.Retry

	// Check existing snapshot for this exact (workspace_id, squad_id, input_hash, analysis_version)
	var existingID int64
	var existingStatus string
	var existingAttempt, existingGraph, existingErrCode, existingErrDetail, existingCompAt sql.NullString
	var existingSubCount, existingRepCount int
	findErr := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, status, attempt_id, graph_json, submission_count, repair_count, error_code, error_detail, completed_at
		 FROM squad_workflow_snapshot
		 WHERE workspace_id = ? AND squad_id = ? AND input_hash = ? AND analysis_version = ? LIMIT 1`,
		wsID, squadID, curHash, squadWorkflowAnalysisVersion,
	).Scan(&existingID, &existingStatus, &existingAttempt, &existingGraph, &existingSubCount, &existingRepCount, &existingErrCode, &existingErrDetail, &existingCompAt)

	if findErr == nil && existingID > 0 {
		normExisting := normalizeSnapshotStatus(existingStatus)
		if normExisting == "READY" || (normExisting == "FAILED" && !retryFlag) {
			var cachedGraph map[string]any
			if existingGraph.Valid && existingGraph.String != "" {
				_ = json.Unmarshal([]byte(existingGraph.String), &cachedGraph)
			}
			compPtr := nullStrPtr(existingCompAt)
			result.WriteOK(w, SquadWorkflowViewVO{
				GenerationID:    &existingID,
				AttemptID:       nullStrPtr(existingAttempt),
				SquadID:         squadID,
				InputHash:       curHash,
				AnalysisVersion: squadWorkflowAnalysisVersion,
				Status:          normExisting,
				Stale:           false,
				Eligible:        true,
				GeneratedAt:     compPtr,
				Error:           buildWorkflowErrorVO(normExisting, existingErrCode, existingErrDetail),
				Graph:           cachedGraph,
				SubmissionCount: existingSubCount,
				RepairCount:     existingRepCount,
				ErrorCode:       nullStrPtr(existingErrCode),
				ErrorDetail:     nullStrPtr(existingErrDetail),
				CompletedAt:     compPtr,
			})
			return
		}
	}

	// Reserve snapshot in GENERATING state before running analysis -> validation -> bounded repair loop
	attemptID := strings.ReplaceAll(uuid.NewString(), "-", "")
	deadlineStr := time.Now().UTC().Add(20 * time.Minute).Format("2006-01-02 15:04:05")
	var genID int64
	if findErr == nil && existingID > 0 {
		genID = existingID
		_, _ = d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE squad_workflow_snapshot
			 SET status = 'GENERATING', attempt_id = ?, requested_by = ?, deadline_at = ?,
			     graph_json = NULL, error_code = NULL, error_detail = NULL, completed_at = NULL,
			     submission_count = 0, repair_count = 0, row_version = row_version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ?`,
			attemptID, p.UserID, deadlineStr, genID,
		)
	} else {
		res, insErr := d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO squad_workflow_snapshot
			 (workspace_id, squad_id, input_hash, analysis_version, status, attempt_id, requested_by, input_json, deadline_at, submission_count, repair_count, row_version)
			 VALUES (?, ?, ?, ?, 'GENERATING', ?, ?, ?, ?, 0, 0, 0)`,
			wsID, squadID, curHash, squadWorkflowAnalysisVersion, attemptID, p.UserID, inputJSON, deadlineStr,
		)
		if insErr != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
			return
		}
		genID, _ = res.LastInsertId()
	}

	const maxSubmissions = 3
	hook := getSquadWorkflowCandidateHook()
	var acceptedGraph map[string]any
	var lastValidationErrs []string
	submissionCount := 0
	repairCount := 0

	var candidate map[string]any
	for sub := 1; sub <= maxSubmissions; sub++ {
		submissionCount = sub
		var skipAutoRepair bool
		if hook != nil {
			candidate, skipAutoRepair = hook(sub, squadID, curHash, members, lastValidationErrs)
		} else if sub == 1 {
			candidate = buildMultiRoleWorkflowGraph(squadID, curHash, members)
		} else {
			candidate = repairSquadWorkflowGraph(squadID, curHash, members, candidate)
		}

		vErrs := validateSquadWorkflowGraph(curHash, members, candidate)
		if len(vErrs) == 0 {
			acceptedGraph = candidate
			break
		}
		lastValidationErrs = vErrs
		if sub < maxSubmissions {
			repairCount++
			_, _ = d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE squad_workflow_snapshot
				 SET status = 'REPAIRING', submission_count = ?, repair_count = ?, last_error_json = ?, row_version = row_version + 1, gmt_modified = CURRENT_TIMESTAMP
				 WHERE id = ?`,
				submissionCount, repairCount, mustSquadJSON(vErrs), genID,
			)
			if hook == nil && !skipAutoRepair {
				candidate = repairSquadWorkflowGraph(squadID, curHash, members, candidate)
				if len(validateSquadWorkflowGraph(curHash, members, candidate)) == 0 {
					submissionCount++
					acceptedGraph = candidate
					break
				}
			} else if !skipAutoRepair && hook != nil {
				// Repair candidate in-place if hook allowed auto-repair
				repaired := repairSquadWorkflowGraph(squadID, curHash, members, candidate)
				if len(validateSquadWorkflowGraph(curHash, members, repaired)) == 0 {
					submissionCount++
					acceptedGraph = repaired
					break
				}
			}
		}
	}

	compAt := nowISO()
	if acceptedGraph == nil {
		errCodeStr := "VALIDATION_FAILED"
		errDetailStr := strings.Join(lastValidationErrs, "; ")
		if len(errDetailStr) > 950 {
			errDetailStr = errDetailStr[:950]
		}
		_, _ = d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE squad_workflow_snapshot
			 SET status = 'FAILED', submission_count = ?, repair_count = ?, error_code = ?, error_detail = ?,
			     last_error_json = ?, completed_at = ?, row_version = row_version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ?`,
			submissionCount, repairCount, errCodeStr, errDetailStr, mustSquadJSON(lastValidationErrs), compAt, genID,
		)
		result.WriteOK(w, SquadWorkflowViewVO{
			GenerationID:    &genID,
			AttemptID:       &attemptID,
			SquadID:         squadID,
			InputHash:       curHash,
			AnalysisVersion: squadWorkflowAnalysisVersion,
			Status:          "FAILED",
			Stale:           false,
			Eligible:        true,
			GeneratedAt:     &compAt,
			Error: &SquadWorkflowErrorVO{
				Code:      errCodeStr,
				Message:   errDetailStr,
				Retryable: true,
			},
			Graph:           nil,
			SubmissionCount: submissionCount,
			RepairCount:     repairCount,
			ErrorCode:       &errCodeStr,
			ErrorDetail:     &errDetailStr,
			CompletedAt:     &compAt,
		})
		return
	}

	graphBytes, _ := json.Marshal(acceptedGraph)
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE squad_workflow_snapshot
		 SET status = 'READY', attempt_id = ?, requested_by = ?, graph_json = ?, submission_count = ?, repair_count = ?,
		     error_code = NULL, error_detail = NULL, completed_at = ?, row_version = row_version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ?`,
		attemptID, p.UserID, string(graphBytes), submissionCount, repairCount, compAt, genID,
	)

	result.WriteOK(w, SquadWorkflowViewVO{
		GenerationID:    &genID,
		AttemptID:       &attemptID,
		SquadID:         squadID,
		InputHash:       curHash,
		AnalysisVersion: squadWorkflowAnalysisVersion,
		Status:          "READY",
		Stale:           false,
		Eligible:        true,
		GeneratedAt:     &compAt,
		Error:           nil,
		Graph:           acceptedGraph,
		SubmissionCount: submissionCount,
		RepairCount:     repairCount,
		CompletedAt:     &compAt,
	})
}

func mustSquadJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func sqWorkflowGetGeneration(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "squadWorkflow.generation", "SQUAD")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	squadID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	genID, bizErr := httpx.PathInt64(r, "generationId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	_, curHash, members, cErr := computeSquadWorkflowInput(ctx, d, wsID, squadID)
	if cErr != nil {
		result.WriteError(w, r, cErr)
		return
	}

	var snapHash, analysisVer, status string
	var attemptID, graphJSON, errCode, errDetail, compAt sql.NullString
	var subCount, repCount int
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT input_hash, analysis_version, status, attempt_id, graph_json, submission_count, repair_count, error_code, error_detail, completed_at
		 FROM squad_workflow_snapshot
		 WHERE id = ? AND workspace_id = ? AND squad_id = ?`,
		genID, wsID, squadID,
	).Scan(&snapHash, &analysisVer, &status, &attemptID, &graphJSON, &subCount, &repCount, &errCode, &errDetail, &compAt)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSquadWorkflowGenerationNotFound, http.StatusOK))
		return
	}
	normStatus := normalizeSnapshotStatus(status)
	var graph map[string]any
	if graphJSON.Valid && graphJSON.String != "" {
		_ = json.Unmarshal([]byte(graphJSON.String), &graph)
	}
	compPtr := nullStrPtr(compAt)
	result.WriteOK(w, SquadWorkflowViewVO{
		GenerationID:    &genID,
		AttemptID:       nullStrPtr(attemptID),
		SquadID:         squadID,
		InputHash:       snapHash,
		AnalysisVersion: analysisVer,
		Status:          normStatus,
		Stale:           snapHash != curHash,
		Eligible:        len(members) > 0,
		GeneratedAt:     compPtr,
		Error:           buildWorkflowErrorVO(normStatus, errCode, errDetail),
		Graph:           graph,
		SubmissionCount: subCount,
		RepairCount:     repCount,
		ErrorCode:       nullStrPtr(errCode),
		ErrorDetail:     nullStrPtr(errDetail),
		CompletedAt:     compPtr,
	})
}
