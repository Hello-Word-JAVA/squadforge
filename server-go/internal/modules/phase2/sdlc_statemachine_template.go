package phase2

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

type StatusNodeVO struct {
	ID             int64   `json:"id"`
	TemplateID     int64   `json:"templateId"`
	Code           string  `json:"code"`
	Name           string  `json:"name"`
	SystemLabelKey *string `json:"systemLabelKey"`
	Category       string  `json:"category"`
	Sort           int     `json:"sort"`
	GmtCreate      string  `json:"gmtCreate"`
}

type StatusTransitionVO struct {
	ID             int64   `json:"id"`
	TemplateID     int64   `json:"templateId"`
	FromNodeID     int64   `json:"fromNodeId"`
	FromNodeCode   string  `json:"fromNodeCode"`
	FromNodeName   string  `json:"fromNodeName"`
	ToNodeID       int64   `json:"toNodeId"`
	ToNodeCode     string  `json:"toNodeCode"`
	ToNodeName     string  `json:"toNodeName"`
	Name           string  `json:"name"`
	SystemLabelKey *string `json:"systemLabelKey"`
	GmtCreate      string  `json:"gmtCreate"`
}

type StatusTemplateVO struct {
	ID             int64                `json:"id"`
	WorkType       string               `json:"workType"`
	Name           string               `json:"name"`
	SystemLabelKey *string              `json:"systemLabelKey"`
	IsDefault      int                  `json:"isDefault"`
	Version        int                  `json:"version"`
	GmtCreate      string               `json:"gmtCreate"`
	GmtModified    string               `json:"gmtModified"`
	Nodes          []StatusNodeVO       `json:"nodes"`
	Transitions    []StatusTransitionVO `json:"transitions"`
}

type SdlcStepVO struct {
	ID                int64   `json:"id"`
	SdlcID            int64   `json:"sdlcId"`
	StepOrder         int     `json:"stepOrder"`
	Name              string  `json:"name"`
	Kind              string  `json:"kind"`
	InstructionMd     *string `json:"instructionMd"`
	ChecklistJSON     *string `json:"checklistJson"`
	GatePolicyJSON    *string `json:"gatePolicyJson"`
	Required          bool    `json:"required"`
	TimeoutSeconds    *int    `json:"timeoutSeconds"`
	RetryBudget       *int    `json:"retryBudget"`
	Code              *string `json:"code"`
	HandlerType       *string `json:"handlerType"`
	HandlerRoleRef    *string `json:"handlerRoleRef"`
	StatusOnEnterCode *string `json:"statusOnEnterCode"`
	OnSuccess         *string `json:"onSuccess"`
	OnFail            *string `json:"onFail"`
}

type SdlcVO struct {
	ID                 int64        `json:"id"`
	Name               string       `json:"name"`
	Description        *string      `json:"description"`
	WorkType           *string      `json:"workType"`
	StageTimingEnabled bool         `json:"stageTimingEnabled"`
	Status             string       `json:"status"`
	IsDefault          int          `json:"isDefault"`
	EntryStepID        *int64       `json:"entryStepId"`
	Version            int          `json:"version"`
	GmtCreate          string       `json:"gmtCreate"`
	Steps              []SdlcStepVO `json:"steps"`
	StepCount          int          `json:"stepCount"`
	SquadIDs           []int64      `json:"squadIds"`
	SquadNames         []string     `json:"squadNames"`
}

type SquadTemplateVO struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Description *string  `json:"description"`
	SquadSize   int      `json:"squadSize"`
	Icon        *string  `json:"icon"`
	Tags        []string `json:"tags"`
	System      bool     `json:"system"`
}

type SquadTemplateStepSummaryVO struct {
	Order int    `json:"order"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
}

type SquadTemplateSdlcDetailVO struct {
	Name        string                       `json:"name"`
	Description *string                      `json:"description"`
	Steps       []SquadTemplateStepSummaryVO `json:"steps"`
}

type SquadTemplateAgentDetailVO struct {
	Name             string                     `json:"name"`
	RoleCode         string                     `json:"roleCode"`
	RoleName         string                     `json:"roleName"`
	Responsibilities string                     `json:"responsibilities"`
	Sdlc             *SquadTemplateSdlcDetailVO `json:"sdlc"`
}

type SquadTemplateSquadInfoVO struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
}

type SquadTemplateDetailVO struct {
	ID          int64                        `json:"id"`
	Name        string                       `json:"name"`
	Description *string                      `json:"description"`
	SquadSize   int                          `json:"squadSize"`
	Icon        *string                      `json:"icon"`
	Tags        []string                     `json:"tags"`
	System      bool                         `json:"system"`
	Squad       SquadTemplateSquadInfoVO     `json:"squad"`
	Agents      []SquadTemplateAgentDetailVO `json:"agents"`
}

type ApplyTemplateAgentInfoVO struct {
	AgentID  int64  `json:"agentId"`
	RoleName string `json:"roleName"`
	RoleCode string `json:"roleCode"`
}

type ApplyResultVO struct {
	SquadID int64                      `json:"squadId"`
	Agents  []ApplyTemplateAgentInfoVO `json:"agents"`
}

func registerSdlcStateTemplateRoutes(reg *registry.Registry, d *app.Deps) {
	// StatusTemplateController (13 routes)
	handleRoute(reg, "statemachine.StatusTemplateController.list:GET:/api/status-templates", http.MethodGet, "/api/status-templates", func(w http.ResponseWriter, r *http.Request) {
		stList(w, r, d)
	})
	handleRoute(reg, "statemachine.StatusTemplateController.get:GET:/api/status-templates/{id}", http.MethodGet, "/api/status-templates/{id}", func(w http.ResponseWriter, r *http.Request) {
		stGet(w, r, d)
	})
	handleRoute(reg, "statemachine.StatusTemplateController.create:POST:/api/status-templates", http.MethodPost, "/api/status-templates", func(w http.ResponseWriter, r *http.Request) {
		stCreate(w, r, d)
	})
	handleRoute(reg, "statemachine.StatusTemplateController.update:PUT:/api/status-templates/{id}", http.MethodPut, "/api/status-templates/{id}", func(w http.ResponseWriter, r *http.Request) {
		stUpdate(w, r, d)
	})
	handleRoute(reg, "statemachine.StatusTemplateController.delete:DELETE:/api/status-templates/{id}", http.MethodDelete, "/api/status-templates/{id}", func(w http.ResponseWriter, r *http.Request) {
		stDelete(w, r, d)
	})
	handleRoute(reg, "statemachine.StatusTemplateController.listNodes:GET:/api/status-templates/{id}/nodes", http.MethodGet, "/api/status-templates/{id}/nodes", func(w http.ResponseWriter, r *http.Request) {
		stListNodes(w, r, d)
	})
	handleRoute(reg, "statemachine.StatusTemplateController.createNode:POST:/api/status-templates/{id}/nodes", http.MethodPost, "/api/status-templates/{id}/nodes", func(w http.ResponseWriter, r *http.Request) {
		stCreateNode(w, r, d)
	})
	handleRoute(reg, "statemachine.StatusTemplateController.updateNode:PUT:/api/status-templates/{id}/nodes/{nodeId}", http.MethodPut, "/api/status-templates/{id}/nodes/{nodeId}", func(w http.ResponseWriter, r *http.Request) {
		stUpdateNode(w, r, d)
	})
	handleRoute(reg, "statemachine.StatusTemplateController.deleteNode:DELETE:/api/status-templates/{id}/nodes/{nodeId}", http.MethodDelete, "/api/status-templates/{id}/nodes/{nodeId}", func(w http.ResponseWriter, r *http.Request) {
		stDeleteNode(w, r, d)
	})
	handleRoute(reg, "statemachine.StatusTemplateController.listTransitions:GET:/api/status-templates/{id}/transitions", http.MethodGet, "/api/status-templates/{id}/transitions", func(w http.ResponseWriter, r *http.Request) {
		stListTransitions(w, r, d)
	})
	handleRoute(reg, "statemachine.StatusTemplateController.createTransition:POST:/api/status-templates/{id}/transitions", http.MethodPost, "/api/status-templates/{id}/transitions", func(w http.ResponseWriter, r *http.Request) {
		stCreateTransition(w, r, d)
	})
	handleRoute(reg, "statemachine.StatusTemplateController.updateTransition:PUT:/api/status-templates/{id}/transitions/{tid}", http.MethodPut, "/api/status-templates/{id}/transitions/{tid}", func(w http.ResponseWriter, r *http.Request) {
		stUpdateTransition(w, r, d)
	})
	handleRoute(reg, "statemachine.StatusTemplateController.deleteTransition:DELETE:/api/status-templates/{id}/transitions/{tid}", http.MethodDelete, "/api/status-templates/{id}/transitions/{tid}", func(w http.ResponseWriter, r *http.Request) {
		stDeleteTransition(w, r, d)
	})

	// SdlcController (12 routes)
	handleRoute(reg, "sdlc.SdlcController.create:POST:/api/sdlcs", http.MethodPost, "/api/sdlcs", func(w http.ResponseWriter, r *http.Request) {
		sdlcCreate(w, r, d)
	})
	handleRoute(reg, "sdlc.SdlcController.get:GET:/api/sdlcs/{id}", http.MethodGet, "/api/sdlcs/{id}", func(w http.ResponseWriter, r *http.Request) {
		sdlcGet(w, r, d)
	})
	handleRoute(reg, "sdlc.SdlcController.list:GET:/api/sdlcs", http.MethodGet, "/api/sdlcs", func(w http.ResponseWriter, r *http.Request) {
		sdlcList(w, r, d, false)
	})
	handleRoute(reg, "sdlc.SdlcController.listPage:GET:/api/sdlcs/page", http.MethodGet, "/api/sdlcs/page", func(w http.ResponseWriter, r *http.Request) {
		sdlcList(w, r, d, true)
	})
	handleRoute(reg, "sdlc.SdlcController.update:PUT:/api/sdlcs/{id}", http.MethodPut, "/api/sdlcs/{id}", func(w http.ResponseWriter, r *http.Request) {
		sdlcUpdate(w, r, d)
	})
	handleRoute(reg, "sdlc.SdlcController.delete:DELETE:/api/sdlcs/{id}", http.MethodDelete, "/api/sdlcs/{id}", func(w http.ResponseWriter, r *http.Request) {
		sdlcDelete(w, r, d)
	})
	handleRoute(reg, "sdlc.SdlcController.addStep:POST:/api/sdlcs/{id}/steps", http.MethodPost, "/api/sdlcs/{id}/steps", func(w http.ResponseWriter, r *http.Request) {
		sdlcAddStep(w, r, d)
	})
	handleRoute(reg, "sdlc.SdlcController.updateStep:PUT:/api/sdlcs/{id}/steps/{stepId}", http.MethodPut, "/api/sdlcs/{id}/steps/{stepId}", func(w http.ResponseWriter, r *http.Request) {
		sdlcUpdateStep(w, r, d)
	})
	handleRoute(reg, "sdlc.SdlcController.deleteStep:DELETE:/api/sdlcs/{id}/steps/{stepId}", http.MethodDelete, "/api/sdlcs/{id}/steps/{stepId}", func(w http.ResponseWriter, r *http.Request) {
		sdlcDeleteStep(w, r, d)
	})
	handleRoute(reg, "sdlc.SdlcController.reorder:PUT:/api/sdlcs/{id}/steps/reorder", http.MethodPut, "/api/sdlcs/{id}/steps/reorder", func(w http.ResponseWriter, r *http.Request) {
		sdlcReorderSteps(w, r, d)
	})
	handleRoute(reg, "sdlc.SdlcController.enable:POST:/api/sdlcs/{id}/enable", http.MethodPost, "/api/sdlcs/{id}/enable", func(w http.ResponseWriter, r *http.Request) {
		sdlcEnable(w, r, d)
	})
	handleRoute(reg, "sdlc.SdlcController.disable:POST:/api/sdlcs/{id}/disable", http.MethodPost, "/api/sdlcs/{id}/disable", func(w http.ResponseWriter, r *http.Request) {
		sdlcDisable(w, r, d)
	})

	// SquadTemplateController (3 routes)
	handleRoute(reg, "template.SquadTemplateController.list:GET:/api/squad-templates", http.MethodGet, "/api/squad-templates", func(w http.ResponseWriter, r *http.Request) {
		squadTplList(w, r, d)
	})
	handleRoute(reg, "template.SquadTemplateController.getDetail:GET:/api/squad-templates/{id}", http.MethodGet, "/api/squad-templates/{id}", func(w http.ResponseWriter, r *http.Request) {
		squadTplGetDetail(w, r, d)
	})
	handleRoute(reg, "template.SquadTemplateController.apply:POST:/api/squad-templates/{id}/apply", http.MethodPost, "/api/squad-templates/{id}/apply", func(w http.ResponseWriter, r *http.Request) {
		squadTplApply(w, r, d)
	})
}

// ============================================================================
// StatusTemplateController (13 routes)
// ============================================================================

func loadTemplateNodes(ctx context.Context, d *app.Deps, wsID, tplID int64) []StatusNodeVO {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, template_id, code, name, system_label_key, category, sort, gmt_create
		 FROM status_node WHERE tenant_id = ? AND template_id = ? ORDER BY sort ASC, id ASC`,
		wsID, tplID,
	)
	if err != nil {
		return []StatusNodeVO{}
	}
	defer rows.Close()
	out := make([]StatusNodeVO, 0)
	for rows.Next() {
		var n StatusNodeVO
		var lk sql.NullString
		if rows.Scan(&n.ID, &n.TemplateID, &n.Code, &n.Name, &lk, &n.Category, &n.Sort, &n.GmtCreate) == nil {
			n.SystemLabelKey = nullStrPtr(lk)
			out = append(out, n)
		}
	}
	return out
}

func loadTemplateTransitions(ctx context.Context, d *app.Deps, wsID, tplID int64) []StatusTransitionVO {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT tr.id, tr.template_id, tr.from_node_id, COALESCE(nf.code, ''), COALESCE(nf.name, ''),
		        tr.to_node_id, COALESCE(nt.code, ''), COALESCE(nt.name, ''),
		        tr.name, tr.system_label_key, tr.gmt_create
		 FROM status_transition tr
		 LEFT JOIN status_node nf ON nf.id = tr.from_node_id
		 LEFT JOIN status_node nt ON nt.id = tr.to_node_id
		 WHERE tr.tenant_id = ? AND tr.template_id = ?
		 ORDER BY tr.id ASC`,
		wsID, tplID,
	)
	if err != nil {
		return []StatusTransitionVO{}
	}
	defer rows.Close()
	out := make([]StatusTransitionVO, 0)
	for rows.Next() {
		var t StatusTransitionVO
		var lk sql.NullString
		if rows.Scan(&t.ID, &t.TemplateID, &t.FromNodeID, &t.FromNodeCode, &t.FromNodeName,
			&t.ToNodeID, &t.ToNodeCode, &t.ToNodeName, &t.Name, &lk, &t.GmtCreate) == nil {
			t.SystemLabelKey = nullStrPtr(lk)
			out = append(out, t)
		}
	}
	return out
}

func loadStatusTemplateVO(ctx context.Context, d *app.Deps, wsID, id int64) (*StatusTemplateVO, *result.BizError) {
	var vo StatusTemplateVO
	var lk sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, work_type, name, system_label_key, is_default, version, gmt_create, gmt_modified
		 FROM status_template WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		id, wsID,
	).Scan(&vo.ID, &vo.WorkType, &vo.Name, &lk, &vo.IsDefault, &vo.Version, &vo.GmtCreate, &vo.GmtModified)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrStatusTemplateNotFound, http.StatusOK)
	}
	vo.SystemLabelKey = nullStrPtr(lk)
	vo.Nodes = loadTemplateNodes(ctx, d, wsID, vo.ID)
	vo.Transitions = loadTemplateTransitions(ctx, d, wsID, vo.ID)
	return &vo, nil
}

func stList(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "statusTemplate.list", "STATUS_TEMPLATE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	wt := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("workType")))

	q := `SELECT id FROM status_template WHERE tenant_id = ? AND is_deleted = 0`
	args := []any{wsID}
	if wt != "" {
		q += ` AND work_type = ?`
		args = append(args, wt)
	}
	q += ` ORDER BY is_default DESC, id ASC`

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

	out := make([]StatusTemplateVO, 0, len(ids))
	for _, id := range ids {
		if vo, lErr := loadStatusTemplateVO(ctx, d, wsID, id); lErr == nil && vo != nil {
			out = append(out, *vo)
		}
	}
	result.WriteOK(w, out)
}

func stGet(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "statusTemplate.get", "STATUS_TEMPLATE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	vo, loadErr := loadStatusTemplateVO(r.Context(), d, p.CurrentWorkspaceID, id)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	result.WriteOK(w, vo)
}

func stCreate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "statusTemplate.create", "STATUS_TEMPLATE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		WorkType  string `json:"workType"`
		Name      string `json:"name"`
		IsDefault *bool  `json:"isDefault"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusTemplateNameRequired, http.StatusOK))
		return
	}
	wt := strings.ToUpper(strings.TrimSpace(req.WorkType))
	if wt == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusTemplateWorkTypeRequired, http.StatusOK))
		return
	}
	if wt != "REQ" && wt != "TASK" && wt != "BUG" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkTypeInvalid, http.StatusOK))
		return
	}
	isDef := 0
	if req.IsDefault != nil && *req.IsDefault {
		isDef = 1
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	if isDef == 1 {
		_, _ = d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE status_template SET is_default = 0 WHERE tenant_id = ? AND work_type = ? AND is_deleted = 0`,
			wsID, wt,
		)
	}
	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO status_template (tenant_id, work_type, name, is_default, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, ?, ?, ?, ?, ?, 0, 0)`,
		wsID, wt, name, isDef, p.UserID, p.UserID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	id, _ := res.LastInsertId()
	vo, _ := loadStatusTemplateVO(ctx, d, wsID, id)
	result.WriteOK(w, vo)
}

func stUpdate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "statusTemplate.update", "STATUS_TEMPLATE")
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
	cur, loadErr := loadStatusTemplateVO(ctx, d, wsID, id)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}

	var req struct {
		Name      *string `json:"name"`
		IsDefault *bool   `json:"isDefault"`
		Version   *int    `json:"version"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	if req.Version != nil && *req.Version != cur.Version {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusTemplateVersionConflict, http.StatusOK))
		return
	}
	newName := cur.Name
	clearLabel := false
	if req.Name != nil {
		newName = strings.TrimSpace(*req.Name)
		if newName == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrStatusTemplateNameRequired, http.StatusOK))
			return
		}
		if newName != cur.Name {
			clearLabel = true
		}
	}
	isDef := cur.IsDefault
	if req.IsDefault != nil {
		if *req.IsDefault {
			isDef = 1
			_, _ = d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE status_template SET is_default = 0 WHERE tenant_id = ? AND work_type = ? AND id <> ? AND is_deleted = 0`,
				wsID, cur.WorkType, id,
			)
		} else {
			isDef = 0
		}
	}
	labelKey := cur.SystemLabelKey
	if clearLabel {
		labelKey = nil
	}

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE status_template
		 SET name = ?, system_label_key = ?, is_default = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND version = ? AND is_deleted = 0`,
		newName, labelKey, isDef, p.UserID, id, wsID, cur.Version,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusTemplateVersionConflict, http.StatusOK))
		return
	}
	vo, _ := loadStatusTemplateVO(ctx, d, wsID, id)
	result.WriteOK(w, vo)
}

func stDelete(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "statusTemplate.delete", "STATUS_TEMPLATE")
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
	if _, loadErr := loadStatusTemplateVO(ctx, d, wsID, id); loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	var inUse int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM workitem WHERE tenant_id = ? AND template_id = ? AND is_deleted = 0`,
		wsID, id,
	).Scan(&inUse)
	if inUse > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusTemplateDeleteInUse, http.StatusOK))
		return
	}
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE status_template SET is_deleted = 1, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ?`,
		p.UserID, id, wsID,
	)
	result.WriteOK[any](w, nil)
}

func stListNodes(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "statusTemplate.listNodes", "STATUS_TEMPLATE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	tplID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if _, lErr := loadStatusTemplateVO(r.Context(), d, p.CurrentWorkspaceID, tplID); lErr != nil {
		result.WriteError(w, r, lErr)
		return
	}
	result.WriteOK(w, loadTemplateNodes(r.Context(), d, p.CurrentWorkspaceID, tplID))
}

func stCreateNode(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "statusTemplate.createNode", "STATUS_TEMPLATE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	tplID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	if _, lErr := loadStatusTemplateVO(ctx, d, wsID, tplID); lErr != nil {
		result.WriteError(w, r, lErr)
		return
	}

	var req struct {
		Code     string `json:"code"`
		Name     string `json:"name"`
		Category string `json:"category"`
		Sort     *int   `json:"sort"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	code := strings.ToUpper(strings.TrimSpace(req.Code))
	if code == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusNodeCodeRequired, http.StatusOK))
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusNodeNameRequired, http.StatusOK))
		return
	}
	cat := strings.ToUpper(strings.TrimSpace(req.Category))
	if cat == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusNodeCategoryRequired, http.StatusOK))
		return
	}

	var dup int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM status_node WHERE tenant_id = ? AND template_id = ? AND UPPER(code) = ?`,
		wsID, tplID, code,
	).Scan(&dup)
	if dup > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusNodeCodeDuplicate, http.StatusOK))
		return
	}

	sortOrder := 1
	if req.Sort != nil {
		sortOrder = *req.Sort
	} else {
		_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COALESCE(MAX(sort), 0) + 1 FROM status_node WHERE tenant_id = ? AND template_id = ?`, wsID, tplID).Scan(&sortOrder)
	}

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO status_node (tenant_id, template_id, code, name, category, sort) VALUES (?, ?, ?, ?, ?, ?)`,
		wsID, tplID, code, name, cat, sortOrder,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusNodeCodeDuplicate, http.StatusOK))
		return
	}
	nid, _ := res.LastInsertId()
	result.WriteOK(w, StatusNodeVO{
		ID:         nid,
		TemplateID: tplID,
		Code:       code,
		Name:       name,
		Category:   cat,
		Sort:       sortOrder,
		GmtCreate:  nowISO(),
	})
}

func stUpdateNode(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "statusTemplate.updateNode", "STATUS_TEMPLATE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	tplID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	nodeID, bizErr := httpx.PathInt64(r, "nodeId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID

	var cur StatusNodeVO
	var lk sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, template_id, code, name, system_label_key, category, sort, gmt_create
		 FROM status_node WHERE id = ? AND template_id = ? AND tenant_id = ?`,
		nodeID, tplID, wsID,
	).Scan(&cur.ID, &cur.TemplateID, &cur.Code, &cur.Name, &lk, &cur.Category, &cur.Sort, &cur.GmtCreate)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusNodeNotFound, http.StatusOK))
		return
	}

	var req struct {
		Code     *string `json:"code"`
		Name     *string `json:"name"`
		Category *string `json:"category"`
		Sort     *int    `json:"sort"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	newCode := cur.Code
	if req.Code != nil {
		newCode = strings.ToUpper(strings.TrimSpace(*req.Code))
		if newCode == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrStatusNodeCodeRequired, http.StatusOK))
			return
		}
		if newCode != cur.Code {
			var dup int
			_ = d.Store.Conn(ctx).QueryRowContext(
				ctx,
				`SELECT COUNT(1) FROM status_node WHERE tenant_id = ? AND template_id = ? AND UPPER(code) = ? AND id <> ?`,
				wsID, tplID, newCode, nodeID,
			).Scan(&dup)
			if dup > 0 {
				result.WriteError(w, r, result.FromErrorDef(result.ErrStatusNodeCodeDuplicate, http.StatusOK))
				return
			}
		}
	}
	newName := cur.Name
	labelKey := nullStrPtr(lk)
	if req.Name != nil {
		newName = strings.TrimSpace(*req.Name)
		if newName == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrStatusNodeNameRequired, http.StatusOK))
			return
		}
		if newName != cur.Name {
			labelKey = nil
		}
	}
	newCat := cur.Category
	if req.Category != nil {
		newCat = strings.ToUpper(strings.TrimSpace(*req.Category))
		if newCat == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrStatusNodeCategoryRequired, http.StatusOK))
			return
		}
	}
	newSort := cur.Sort
	if req.Sort != nil {
		newSort = *req.Sort
	}

	_, err = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE status_node SET code = ?, name = ?, system_label_key = ?, category = ?, sort = ?
		 WHERE id = ? AND template_id = ? AND tenant_id = ?`,
		newCode, newName, labelKey, newCat, newSort, nodeID, tplID, wsID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusNodeCodeDuplicate, http.StatusOK))
		return
	}
	result.WriteOK(w, StatusNodeVO{
		ID:             nodeID,
		TemplateID:     tplID,
		Code:           newCode,
		Name:           newName,
		SystemLabelKey: labelKey,
		Category:       newCat,
		Sort:           newSort,
		GmtCreate:      cur.GmtCreate,
	})
}

func stDeleteNode(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "statusTemplate.deleteNode", "STATUS_TEMPLATE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	tplID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	nodeID, bizErr := httpx.PathInt64(r, "nodeId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	var exists int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM status_node WHERE id = ? AND template_id = ? AND tenant_id = ?`,
		nodeID, tplID, wsID,
	).Scan(&exists)
	if exists == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusNodeNotFound, http.StatusOK))
		return
	}
	var inUse int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM workitem WHERE tenant_id = ? AND status_node_id = ? AND is_deleted = 0`,
		wsID, nodeID,
	).Scan(&inUse)
	if inUse > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusNodeDeleteInUse, http.StatusOK))
		return
	}
	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		_, _ = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`DELETE FROM status_transition WHERE tenant_id = ? AND template_id = ? AND (from_node_id = ? OR to_node_id = ?)`,
			wsID, tplID, nodeID, nodeID,
		)
		_, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`DELETE FROM status_node WHERE id = ? AND template_id = ? AND tenant_id = ?`,
			nodeID, tplID, wsID,
		)
		return err
	})
	result.WriteOK[any](w, nil)
}

func stListTransitions(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "statusTemplate.listTransitions", "STATUS_TEMPLATE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	tplID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if _, lErr := loadStatusTemplateVO(r.Context(), d, p.CurrentWorkspaceID, tplID); lErr != nil {
		result.WriteError(w, r, lErr)
		return
	}
	result.WriteOK(w, loadTemplateTransitions(r.Context(), d, p.CurrentWorkspaceID, tplID))
}

func stCreateTransition(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "statusTemplate.createTransition", "STATUS_TEMPLATE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	tplID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		FromNodeID int64  `json:"fromNodeId"`
		ToNodeID   int64  `json:"toNodeId"`
		Name       string `json:"name"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusTransitionNameRequired, http.StatusOK))
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	if _, lErr := loadStatusTemplateVO(ctx, d, wsID, tplID); lErr != nil {
		result.WriteError(w, r, lErr)
		return
	}

	var fCode, fName, tCode, tName string
	if err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT code, name FROM status_node WHERE id = ? AND template_id = ? AND tenant_id = ?`, req.FromNodeID, tplID, wsID).Scan(&fCode, &fName); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusNodeNotFound, http.StatusOK))
		return
	}
	if err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT code, name FROM status_node WHERE id = ? AND template_id = ? AND tenant_id = ?`, req.ToNodeID, tplID, wsID).Scan(&tCode, &tName); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusNodeNotFound, http.StatusOK))
		return
	}

	var dup int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM status_transition WHERE tenant_id = ? AND template_id = ? AND from_node_id = ? AND to_node_id = ?`,
		wsID, tplID, req.FromNodeID, req.ToNodeID,
	).Scan(&dup)
	if dup > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusTransitionDuplicate, http.StatusOK))
		return
	}

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO status_transition (tenant_id, template_id, from_node_id, to_node_id, name) VALUES (?, ?, ?, ?, ?)`,
		wsID, tplID, req.FromNodeID, req.ToNodeID, name,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusTransitionDuplicate, http.StatusOK))
		return
	}
	tid, _ := res.LastInsertId()
	result.WriteOK(w, StatusTransitionVO{
		ID:           tid,
		TemplateID:   tplID,
		FromNodeID:   req.FromNodeID,
		FromNodeCode: fCode,
		FromNodeName: fName,
		ToNodeID:     req.ToNodeID,
		ToNodeCode:   tCode,
		ToNodeName:   tName,
		Name:         name,
		GmtCreate:    nowISO(),
	})
}

func stUpdateTransition(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "statusTemplate.updateTransition", "STATUS_TEMPLATE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	tplID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	tid, bizErr := httpx.PathInt64(r, "tid")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Name       string `json:"name"`
		FromNodeID *int64 `json:"fromNodeId"`
		ToNodeID   *int64 `json:"toNodeId"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusTransitionNameRequired, http.StatusOK))
		return
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	var curFrom, curTo int64
	var created string
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT from_node_id, to_node_id, gmt_create FROM status_transition WHERE id = ? AND template_id = ? AND tenant_id = ?`,
		tid, tplID, wsID,
	).Scan(&curFrom, &curTo, &created)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusTransitionNotFound, http.StatusOK))
		return
	}
	if req.FromNodeID != nil && *req.FromNodeID > 0 {
		curFrom = *req.FromNodeID
	}
	if req.ToNodeID != nil && *req.ToNodeID > 0 {
		curTo = *req.ToNodeID
	}

	var fCode, fName, tCode, tName string
	if err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT code, name FROM status_node WHERE id = ? AND template_id = ? AND tenant_id = ?`, curFrom, tplID, wsID).Scan(&fCode, &fName); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusNodeNotFound, http.StatusOK))
		return
	}
	if err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT code, name FROM status_node WHERE id = ? AND template_id = ? AND tenant_id = ?`, curTo, tplID, wsID).Scan(&tCode, &tName); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusNodeNotFound, http.StatusOK))
		return
	}

	var dup int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM status_transition WHERE tenant_id = ? AND template_id = ? AND from_node_id = ? AND to_node_id = ? AND id <> ?`,
		wsID, tplID, curFrom, curTo, tid,
	).Scan(&dup)
	if dup > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusTransitionDuplicate, http.StatusOK))
		return
	}

	_, err = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE status_transition SET from_node_id = ?, to_node_id = ?, name = ?, system_label_key = NULL
		 WHERE id = ? AND template_id = ? AND tenant_id = ?`,
		curFrom, curTo, name, tid, tplID, wsID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusTransitionDuplicate, http.StatusOK))
		return
	}
	result.WriteOK(w, StatusTransitionVO{
		ID:           tid,
		TemplateID:   tplID,
		FromNodeID:   curFrom,
		FromNodeCode: fCode,
		FromNodeName: fName,
		ToNodeID:     curTo,
		ToNodeCode:   tCode,
		ToNodeName:   tName,
		Name:         name,
		GmtCreate:    created,
	})
}

func stDeleteTransition(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "statusTemplate.deleteTransition", "STATUS_TEMPLATE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	tplID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	tid, bizErr := httpx.PathInt64(r, "tid")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	res, err := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`DELETE FROM status_transition WHERE id = ? AND template_id = ? AND tenant_id = ?`,
		tid, tplID, p.CurrentWorkspaceID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStatusTransitionNotFound, http.StatusOK))
		return
	}
	result.WriteOK[any](w, nil)
}

// ============================================================================
// SdlcController (12 routes)
// ============================================================================

func loadSdlcSteps(ctx context.Context, d *app.Deps, wsID, sdlcID int64) []SdlcStepVO {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, sdlc_id, step_order, name, kind, instruction_md, checklist_json, gate_policy_json,
		        required, timeout_seconds, retry_budget, code, handler_type, handler_role_ref,
		        status_on_enter_code, on_success, on_fail
		 FROM sdlc_step
		 WHERE tenant_id = ? AND sdlc_id = ? AND is_deleted = 0
		 ORDER BY step_order ASC, id ASC`,
		wsID, sdlcID,
	)
	if err != nil {
		return []SdlcStepVO{}
	}
	defer rows.Close()

	out := make([]SdlcStepVO, 0)
	for rows.Next() {
		var s SdlcStepVO
		var inst, cl, gp, code, ht, hrr, soe, osuc, ofail sql.NullString
		var reqInt int
		var toSec, rb sql.NullInt64
		if err := rows.Scan(
			&s.ID, &s.SdlcID, &s.StepOrder, &s.Name, &s.Kind, &inst, &cl, &gp,
			&reqInt, &toSec, &rb, &code, &ht, &hrr, &soe, &osuc, &ofail,
		); err == nil {
			s.InstructionMd = nullStrPtr(inst)
			s.ChecklistJSON = nullStrPtr(cl)
			s.GatePolicyJSON = nullStrPtr(gp)
			s.Required = reqInt != 0
			if toSec.Valid {
				v := int(toSec.Int64)
				s.TimeoutSeconds = &v
			}
			if rb.Valid {
				v := int(rb.Int64)
				s.RetryBudget = &v
			}
			s.Code = nullStrPtr(code)
			s.HandlerType = nullStrPtr(ht)
			s.HandlerRoleRef = nullStrPtr(hrr)
			s.StatusOnEnterCode = nullStrPtr(soe)
			s.OnSuccess = nullStrPtr(osuc)
			s.OnFail = nullStrPtr(ofail)
			out = append(out, s)
		}
	}
	return out
}

func loadSdlcSquadAffiliations(ctx context.Context, d *app.Deps, wsID, sdlcID int64) ([]int64, []string) {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT DISTINCT sq.id, sq.name
		 FROM squad sq
		 INNER JOIN squad_member sm ON sm.squad_id = sq.id AND sm.tenant_id = sq.tenant_id
		 INNER JOIN agent a ON a.id = sm.agent_id AND a.tenant_id = sq.tenant_id AND a.is_deleted = 0
		 INNER JOIN agent_version av ON av.id = a.online_version_id AND av.sdlc_id = ? AND av.is_deleted = 0
		 WHERE sq.tenant_id = ? AND sq.is_deleted = 0
		 ORDER BY sq.id ASC`,
		sdlcID, wsID,
	)
	if err != nil {
		return []int64{}, []string{}
	}
	defer rows.Close()
	ids := make([]int64, 0)
	names := make([]string, 0)
	for rows.Next() {
		var id int64
		var nm string
		if rows.Scan(&id, &nm) == nil {
			ids = append(ids, id)
			names = append(names, nm)
		}
	}
	return ids, names
}

func loadSdlcVO(ctx context.Context, d *app.Deps, wsID, id int64, includeSteps bool) (*SdlcVO, *result.BizError) {
	var vo SdlcVO
	var desc, wt sql.NullString
	var entryID sql.NullInt64
	var stEnabled int
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, name, description, work_type, stage_timing_enabled, status, is_default, entry_step_id, version, gmt_create
		 FROM sdlc WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		id, wsID,
	).Scan(&vo.ID, &vo.Name, &desc, &wt, &stEnabled, &vo.Status, &vo.IsDefault, &entryID, &vo.Version, &vo.GmtCreate)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSdlcNotFound, http.StatusOK)
	}
	vo.Description = nullStrPtr(desc)
	vo.WorkType = nullStrPtr(wt)
	vo.StageTimingEnabled = stEnabled != 0
	vo.EntryStepID = nullInt64Ptr(entryID)

	if includeSteps {
		vo.Steps = loadSdlcSteps(ctx, d, wsID, id)
		vo.StepCount = len(vo.Steps)
	} else {
		_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM sdlc_step WHERE tenant_id = ? AND sdlc_id = ? AND is_deleted = 0`, wsID, id).Scan(&vo.StepCount)
	}
	vo.SquadIDs, vo.SquadNames = loadSdlcSquadAffiliations(ctx, d, wsID, id)
	return &vo, nil
}

func sdlcCreate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "sdlc.create", "SDLC")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Name               string  `json:"name"`
		Description        *string `json:"description"`
		WorkType           *string `json:"workType"`
		StageTimingEnabled bool    `json:"stageTimingEnabled"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcNameRequired, http.StatusOK))
		return
	}
	var wtPtr *string
	if req.WorkType != nil && strings.TrimSpace(*req.WorkType) != "" {
		u := strings.ToUpper(strings.TrimSpace(*req.WorkType))
		if u != "REQ" && u != "TASK" && u != "BUG" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkTypeInvalid, http.StatusOK))
			return
		}
		wtPtr = &u
	}
	stInt := 0
	if req.StageTimingEnabled {
		stInt = 1
	}

	res, err := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO sdlc (tenant_id, name, description, work_type, status, is_default, stage_timing_enabled, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, ?, ?, ?, 'DRAFT', 0, ?, ?, ?, 0, 0)`,
		p.CurrentWorkspaceID, name, trimPtr(req.Description), wtPtr, stInt, p.UserID, p.UserID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	id, _ := res.LastInsertId()
	vo, _ := loadSdlcVO(r.Context(), d, p.CurrentWorkspaceID, id, true)
	result.WriteOK(w, vo)
}

func sdlcGet(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "sdlc.get", "SDLC")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	vo, loadErr := loadSdlcVO(r.Context(), d, p.CurrentWorkspaceID, id, true)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	result.WriteOK(w, vo)
}

func sdlcList(w http.ResponseWriter, r *http.Request, d *app.Deps, paged bool) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "sdlc.list", "SDLC")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	pageNum, pageSize, offset := httpx.PageParams(r)

	where := `WHERE tenant_id = ? AND is_deleted = 0`
	args := []any{wsID}
	if wt := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("workType"))); wt != "" {
		where += ` AND (work_type = ? OR work_type IS NULL)`
		args = append(args, wt)
	}
	if st := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("status"))); st != "" {
		where += ` AND status = ?`
		args = append(args, st)
	}
	if kw := strings.TrimSpace(r.URL.Query().Get("keyword")); kw != "" {
		like := "%" + kw + "%"
		where += ` AND (name LIKE ? OR description LIKE ?)`
		args = append(args, like, like)
	}
	if rawSquadIDs := r.URL.Query()["squadIds"]; len(rawSquadIDs) > 0 {
		var sids []int64
		for _, raw := range rawSquadIDs {
			for _, part := range strings.Split(raw, ",") {
				if v, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64); err == nil && v > 0 {
					sids = append(sids, v)
				}
			}
		}
		if len(sids) > 0 {
			ph := make([]string, len(sids))
			for i, sid := range sids {
				ph[i] = "?"
				args = append(args, sid)
			}
			where += ` AND EXISTS (
				SELECT 1 FROM squad_member sm
				INNER JOIN agent a ON a.id = sm.agent_id AND a.is_deleted = 0
				INNER JOIN agent_version av ON av.id = a.online_version_id AND av.sdlc_id = sdlc.id AND av.is_deleted = 0
				WHERE sm.tenant_id = sdlc.tenant_id AND sm.squad_id IN (` + strings.Join(ph, ",") + `))`
		}
	}

	var total int64
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM sdlc `+where, args...).Scan(&total)

	qArgs := append(append([]any{}, args...), pageSize, offset)
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id FROM sdlc `+where+` ORDER BY id DESC LIMIT ? OFFSET ?`,
		qArgs...,
	)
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

	items := make([]SdlcVO, 0, len(ids))
	for _, id := range ids {
		if vo, lErr := loadSdlcVO(ctx, d, wsID, id, false); lErr == nil && vo != nil {
			items = append(items, *vo)
		}
	}
	if paged {
		result.WriteOK(w, result.NewPage(items, total, pageNum, pageSize))
		return
	}
	result.WriteOK(w, items)
}

func sdlcUpdate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "sdlc.update", "SDLC")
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
	cur, loadErr := loadSdlcVO(ctx, d, wsID, id, false)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}

	var req struct {
		Name               *string `json:"name"`
		Description        *string `json:"description"`
		WorkType           *string `json:"workType"`
		StageTimingEnabled *bool   `json:"stageTimingEnabled"`
		Version            *int    `json:"version"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	if req.Version != nil && *req.Version != cur.Version {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcVersionConflict, http.StatusOK))
		return
	}

	newName := cur.Name
	if req.Name != nil {
		newName = strings.TrimSpace(*req.Name)
		if newName == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcNameRequired, http.StatusOK))
			return
		}
	}
	newDesc := cur.Description
	if req.Description != nil {
		newDesc = trimPtr(req.Description)
	}
	newWT := cur.WorkType
	if req.WorkType != nil {
		if strings.TrimSpace(*req.WorkType) == "" {
			newWT = nil
		} else {
			u := strings.ToUpper(strings.TrimSpace(*req.WorkType))
			if u != "REQ" && u != "TASK" && u != "BUG" {
				result.WriteError(w, r, result.FromErrorDef(result.ErrWorkTypeInvalid, http.StatusOK))
				return
			}
			newWT = &u
		}
	}
	stInt := 0
	if cur.StageTimingEnabled {
		stInt = 1
	}
	if req.StageTimingEnabled != nil {
		if *req.StageTimingEnabled {
			stInt = 1
		} else {
			stInt = 0
		}
	}

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE sdlc
		 SET name = ?, description = ?, work_type = ?, stage_timing_enabled = ?,
		     modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND version = ? AND is_deleted = 0`,
		newName, newDesc, newWT, stInt, p.UserID, id, wsID, cur.Version,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcVersionConflict, http.StatusOK))
		return
	}
	vo, _ := loadSdlcVO(ctx, d, wsID, id, true)
	result.WriteOK(w, vo)
}

func sdlcDelete(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "sdlc.delete", "SDLC")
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
	if _, loadErr := loadSdlcVO(ctx, d, wsID, id, false); loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}

	var agentRefs, wiRefs int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM agent_version av
		 INNER JOIN agent a ON a.id = av.agent_id AND a.is_deleted = 0
		 WHERE av.tenant_id = ? AND av.sdlc_id = ? AND av.is_deleted = 0`,
		wsID, id,
	).Scan(&agentRefs)
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM workitem WHERE tenant_id = ? AND sdlc_id = ? AND is_deleted = 0`,
		wsID, id,
	).Scan(&wiRefs)
	if agentRefs > 0 || wiRefs > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcDeleteInUse, http.StatusOK))
		return
	}

	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE sdlc SET is_deleted = 1, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ?`,
		p.UserID, id, wsID,
	)
	result.WriteOK[any](w, nil)
}

func sdlcAddStep(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "sdlc.addStep", "SDLC")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	sdlcID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	cur, loadErr := loadSdlcVO(ctx, d, wsID, sdlcID, true)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	if cur.Status == "ENABLED" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcNotDraft, http.StatusOK))
		return
	}

	var req struct {
		StepOrder         *int    `json:"stepOrder"`
		Name              string  `json:"name"`
		Kind              string  `json:"kind"`
		InstructionMd     *string `json:"instructionMd"`
		ChecklistJSON     *string `json:"checklistJson"`
		GatePolicyJSON    *string `json:"gatePolicyJson"`
		Required          *bool   `json:"required"`
		TimeoutSeconds    *int    `json:"timeoutSeconds"`
		RetryBudget       *int    `json:"retryBudget"`
		Code              *string `json:"code"`
		HandlerType       *string `json:"handlerType"`
		HandlerRoleRef    *string `json:"handlerRoleRef"`
		StatusOnEnterCode *string `json:"statusOnEnterCode"`
		OnSuccess         *string `json:"onSuccess"`
		OnFail            *string `json:"onFail"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	kind := strings.ToUpper(strings.TrimSpace(req.Kind))
	if kind == "" {
		kind = "AGENT_EXEC"
	}
	reqFlag := 1
	if req.Required != nil && !*req.Required {
		reqFlag = 0
	}

	stepOrder := len(cur.Steps) + 1
	if req.StepOrder != nil && *req.StepOrder > 0 {
		stepOrder = *req.StepOrder
		for _, st := range cur.Steps {
			if st.StepOrder == stepOrder {
				result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcStepOrderDuplicate, http.StatusOK))
				return
			}
		}
	}

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO sdlc_step
		 (tenant_id, sdlc_id, step_order, name, kind, instruction_md, checklist_json, gate_policy_json,
		  required, timeout_seconds, retry_budget, code, handler_type, handler_role_ref, status_on_enter_code,
		  on_success, on_fail, creator_id, modifier_id, is_deleted)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
		wsID, sdlcID, stepOrder, name, kind,
		req.InstructionMd, trimPtr(req.ChecklistJSON), trimPtr(req.GatePolicyJSON),
		reqFlag, req.TimeoutSeconds, req.RetryBudget,
		trimPtr(req.Code), trimPtr(req.HandlerType), trimPtr(req.HandlerRoleRef), trimPtr(req.StatusOnEnterCode),
		trimPtr(req.OnSuccess), trimPtr(req.OnFail),
		p.UserID, p.UserID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcStepOrderDuplicate, http.StatusOK))
		return
	}
	stepID, _ := res.LastInsertId()
	steps := loadSdlcSteps(ctx, d, wsID, sdlcID)
	for _, s := range steps {
		if s.ID == stepID {
			result.WriteOK(w, s)
			return
		}
	}
	result.WriteOK[any](w, nil)
}

func sdlcUpdateStep(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "sdlc.updateStep", "SDLC")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	sdlcID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	stepID, bizErr := httpx.PathInt64(r, "stepId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	curSdlc, loadErr := loadSdlcVO(ctx, d, wsID, sdlcID, true)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}

	var target *SdlcStepVO
	for i := range curSdlc.Steps {
		if curSdlc.Steps[i].ID == stepID {
			target = &curSdlc.Steps[i]
			break
		}
	}
	if target == nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcStepNotFound, http.StatusOK))
		return
	}

	if r.Body == nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	defer r.Body.Close()
	rawBytes, err := io.ReadAll(io.LimitReader(r.Body, 4*1024*1024))
	if err != nil || len(strings.TrimSpace(string(rawBytes))) == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(rawBytes, &rawMap); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	var req struct {
		Name              *string `json:"name"`
		Kind              *string `json:"kind"`
		InstructionMd     *string `json:"instructionMd"`
		ChecklistJSON     *string `json:"checklistJson"`
		GatePolicyJSON    *string `json:"gatePolicyJson"`
		Required          *bool   `json:"required"`
		TimeoutSeconds    *int    `json:"timeoutSeconds"`
		RetryBudget       *int    `json:"retryBudget"`
		Code              *string `json:"code"`
		HandlerType       *string `json:"handlerType"`
		HandlerRoleRef    *string `json:"handlerRoleRef"`
		StatusOnEnterCode *string `json:"statusOnEnterCode"`
		OnSuccess         *string `json:"onSuccess"`
		OnFail            *string `json:"onFail"`
	}
	_ = json.Unmarshal(rawBytes, &req)

	newName := target.Name
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		newName = strings.TrimSpace(*req.Name)
	}
	newKind := target.Kind
	if req.Kind != nil && strings.TrimSpace(*req.Kind) != "" {
		newKind = strings.ToUpper(strings.TrimSpace(*req.Kind))
	}
	newInst := target.InstructionMd
	if _, has := rawMap["instructionMd"]; has {
		newInst = req.InstructionMd
	}
	newCl := target.ChecklistJSON
	if _, has := rawMap["checklistJson"]; has {
		newCl = trimPtr(req.ChecklistJSON)
	}
	newGp := target.GatePolicyJSON
	if _, has := rawMap["gatePolicyJson"]; has {
		newGp = trimPtr(req.GatePolicyJSON)
	}
	reqFlag := 0
	if target.Required {
		reqFlag = 1
	}
	if req.Required != nil {
		if *req.Required {
			reqFlag = 1
		} else {
			reqFlag = 0
		}
	}
	newTimeout := target.TimeoutSeconds
	if _, has := rawMap["timeoutSeconds"]; has {
		newTimeout = req.TimeoutSeconds
	}
	newRetry := target.RetryBudget
	if _, has := rawMap["retryBudget"]; has {
		newRetry = req.RetryBudget
	}
	newCode := target.Code
	if _, has := rawMap["code"]; has {
		newCode = trimPtr(req.Code)
	}
	newHT := target.HandlerType
	if _, has := rawMap["handlerType"]; has {
		newHT = trimPtr(req.HandlerType)
	}
	newHRR := target.HandlerRoleRef
	if _, has := rawMap["handlerRoleRef"]; has {
		newHRR = trimPtr(req.HandlerRoleRef)
	}
	newSOE := target.StatusOnEnterCode
	if _, has := rawMap["statusOnEnterCode"]; has {
		newSOE = trimPtr(req.StatusOnEnterCode)
	}
	newOS := target.OnSuccess
	if _, has := rawMap["onSuccess"]; has {
		newOS = trimPtr(req.OnSuccess)
	}
	newOF := target.OnFail
	if _, has := rawMap["onFail"]; has {
		newOF = trimPtr(req.OnFail)
	}

	_, err = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE sdlc_step
		 SET name = ?, kind = ?, instruction_md = ?, checklist_json = ?, gate_policy_json = ?,
		     required = ?, timeout_seconds = ?, retry_budget = ?, code = ?, handler_type = ?,
		     handler_role_ref = ?, status_on_enter_code = ?, on_success = ?, on_fail = ?,
		     modifier_id = ?, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND sdlc_id = ? AND tenant_id = ? AND is_deleted = 0`,
		newName, newKind, newInst, newCl, newGp,
		reqFlag, newTimeout, newRetry, newCode, newHT,
		newHRR, newSOE, newOS, newOF, p.UserID,
		stepID, sdlcID, wsID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	steps := loadSdlcSteps(ctx, d, wsID, sdlcID)
	for _, s := range steps {
		if s.ID == stepID {
			result.WriteOK(w, s)
			return
		}
	}
	result.WriteOK[any](w, nil)
}

func sdlcDeleteStep(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "sdlc.deleteStep", "SDLC")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	sdlcID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	stepID, bizErr := httpx.PathInt64(r, "stepId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	cur, loadErr := loadSdlcVO(ctx, d, wsID, sdlcID, true)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	if cur.Status == "ENABLED" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcNotDraft, http.StatusOK))
		return
	}
	found := false
	var remaining []int64
	for _, s := range cur.Steps {
		if s.ID == stepID {
			found = true
		} else {
			remaining = append(remaining, s.ID)
		}
	}
	if !found {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcStepNotFound, http.StatusOK))
		return
	}

	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		// Move deleted step to high positive order (1000000 + id) to vacate 1..N without hitting UNSIGNED negative limits.
		_, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE sdlc_step SET is_deleted = 1, step_order = ?, modifier_id = ?, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ? AND sdlc_id = ? AND tenant_id = ?`,
			1000000+int(stepID), p.UserID, stepID, sdlcID, wsID,
		)
		if err != nil {
			return err
		}
		for i, rid := range remaining {
			_, _ = d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`UPDATE sdlc_step SET step_order = ? WHERE id = ? AND sdlc_id = ? AND tenant_id = ?`,
				500000+i+1, rid, sdlcID, wsID,
			)
		}
		for i, rid := range remaining {
			_, _ = d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`UPDATE sdlc_step SET step_order = ? WHERE id = ? AND sdlc_id = ? AND tenant_id = ?`,
				i+1, rid, sdlcID, wsID,
			)
		}
		return nil
	})
	result.WriteOK[any](w, nil)
}

func sdlcReorderSteps(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "sdlc.reorder", "SDLC")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	sdlcID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		StepIDs []int64 `json:"stepIds"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	cur, loadErr := loadSdlcVO(ctx, d, wsID, sdlcID, true)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	if cur.Status == "ENABLED" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcNotDraft, http.StatusOK))
		return
	}
	if len(req.StepIDs) != len(cur.Steps) {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	validSet := make(map[int64]bool, len(cur.Steps))
	for _, s := range cur.Steps {
		validSet[s.ID] = true
	}
	seen := make(map[int64]bool, len(req.StepIDs))
	for _, sid := range req.StepIDs {
		if !validSet[sid] || seen[sid] {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		seen[sid] = true
	}

	txErr := d.Store.WithTx(ctx, func(txCtx context.Context) error {
		for i, sid := range req.StepIDs {
			if _, err := d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`UPDATE sdlc_step SET step_order = ? WHERE id = ? AND sdlc_id = ? AND tenant_id = ?`,
				500000+i+1, sid, sdlcID, wsID,
			); err != nil {
				return err
			}
		}
		for i, sid := range req.StepIDs {
			if _, err := d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`UPDATE sdlc_step SET step_order = ?, modifier_id = ?, gmt_modified = CURRENT_TIMESTAMP WHERE id = ? AND sdlc_id = ? AND tenant_id = ?`,
				i+1, p.UserID, sid, sdlcID, wsID,
			); err != nil {
				return err
			}
		}
		return nil
	})
	if txErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	vo, _ := loadSdlcVO(ctx, d, wsID, sdlcID, true)
	result.WriteOK(w, vo)
}

func sdlcEnable(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "sdlc.enable", "SDLC")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	sdlcID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	cur, loadErr := loadSdlcVO(ctx, d, wsID, sdlcID, true)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	if cur.Status == "ENABLED" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcAlreadyEnabled, http.StatusOK))
		return
	}
	if len(cur.Steps) == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcEnableNoSteps, http.StatusOK))
		return
	}

	// Validate step target codes (`NEXT` / `END` / `RETRY` / matching step code) if set.
	stepCodes := make(map[string]bool)
	for _, s := range cur.Steps {
		if s.Code != nil && strings.TrimSpace(*s.Code) != "" {
			stepCodes[strings.TrimSpace(*s.Code)] = true
		}
	}
	checkTarget := func(tgt *string) bool {
		if tgt == nil || strings.TrimSpace(*tgt) == "" {
			return true
		}
		v := strings.TrimSpace(*tgt)
		if v == "NEXT" || v == "END" || v == "RETRY" || v == "FAIL" {
			return true
		}
		if strings.HasPrefix(v, "GOTO:") {
			code := strings.TrimSpace(strings.TrimPrefix(v, "GOTO:"))
			return stepCodes[code]
		}
		return stepCodes[v]
	}
	for _, s := range cur.Steps {
		if !checkTarget(s.OnSuccess) || !checkTarget(s.OnFail) {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcEnableInvalidTarget, http.StatusOK))
			return
		}
	}

	entryStepID := cur.Steps[0].ID
	_, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE sdlc SET status = 'ENABLED', entry_step_id = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		entryStepID, p.UserID, sdlcID, wsID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}

	// Persist immutable execution snapshot for auditability / delivery binding.
	snapPayload, _ := json.Marshal(map[string]any{
		"sdlcId":      sdlcID,
		"name":        cur.Name,
		"entryStepId": entryStepID,
		"steps":       cur.Steps,
	})
	sum := sha256.Sum256(snapPayload)
	hashHex := hex.EncodeToString(sum[:])
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO sdlc_execution_snapshot (workspace_id, sdlc_id, content_hash, configuration_json) VALUES (?, ?, ?, ?)`,
		wsID, sdlcID, hashHex, string(snapPayload),
	)

	vo, _ := loadSdlcVO(ctx, d, wsID, sdlcID, true)
	result.WriteOK(w, vo)
}

func sdlcDisable(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "sdlc.disable", "SDLC")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	sdlcID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	cur, loadErr := loadSdlcVO(ctx, d, wsID, sdlcID, false)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	if cur.Status != "ENABLED" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcNotEnabled, http.StatusOK))
		return
	}
	_, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE sdlc SET status = 'DISABLED', modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		p.UserID, sdlcID, wsID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	vo, _ := loadSdlcVO(ctx, d, wsID, sdlcID, true)
	result.WriteOK(w, vo)
}

// ============================================================================
// SquadTemplateController (3 routes)
// ============================================================================

func splitTemplateTags(raw sql.NullString) []string {
	if !raw.Valid || strings.TrimSpace(raw.String) == "" {
		return []string{}
	}
	parts := strings.Split(raw.String, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		t := strings.TrimSpace(p)
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

func squadTplList(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "squadTemplate.list", "SQUAD_TEMPLATE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	rows, err := d.Store.Conn(r.Context()).QueryContext(
		r.Context(),
		`SELECT id, tenant_id, name, description, squad_size, icon, tags
		 FROM squad_template
		 WHERE is_deleted = 0 AND status = 'ACTIVE' AND (tenant_id IS NULL OR tenant_id = ?)
		 ORDER BY CASE WHEN tenant_id IS NULL THEN 0 ELSE 1 END, id ASC`,
		p.CurrentWorkspaceID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()

	out := make([]SquadTemplateVO, 0)
	for rows.Next() {
		var vo SquadTemplateVO
		var tid sql.NullInt64
		var desc, icon, tags sql.NullString
		var sz sql.NullInt64
		if err := rows.Scan(&vo.ID, &tid, &vo.Name, &desc, &sz, &icon, &tags); err == nil {
			vo.Description = nullStrPtr(desc)
			if sz.Valid {
				vo.SquadSize = int(sz.Int64)
			}
			vo.Icon = nullStrPtr(icon)
			vo.Tags = splitTemplateTags(tags)
			vo.System = !tid.Valid
			out = append(out, vo)
		}
	}
	result.WriteOK(w, out)
}

type rawSquadTplContent struct {
	Squad struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	} `json:"squad"`
	Agents []struct {
		Name               string `json:"name"`
		RoleCode           string `json:"roleCode"`
		RoleName           string `json:"roleName"`
		BusinessBackground string `json:"businessBackground"`
		Responsibilities   string `json:"responsibilities"`
		Sdlc               *struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Steps       []struct {
				Order         int     `json:"order"`
				StepOrder     int     `json:"stepOrder"`
				Name          string  `json:"name"`
				Kind          string  `json:"kind"`
				Instruction   string  `json:"instruction"`
				InstructionMd string  `json:"instructionMd"`
				Required      *bool   `json:"required"`
				Code          *string `json:"code"`
			} `json:"steps"`
		} `json:"sdlc"`
	} `json:"agents"`
}

func loadSquadTemplateRow(ctx context.Context, d *app.Deps, wsID, tplID int64) (vo SquadTemplateVO, contentJSON string, bizErr *result.BizError) {
	var tid, sz sql.NullInt64
	var desc, icon, tags sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, tenant_id, name, description, squad_size, icon, tags, content_json
		 FROM squad_template
		 WHERE id = ? AND is_deleted = 0 AND status = 'ACTIVE' AND (tenant_id IS NULL OR tenant_id = ?)`,
		tplID, wsID,
	).Scan(&vo.ID, &tid, &vo.Name, &desc, &sz, &icon, &tags, &contentJSON)
	if err != nil {
		return vo, "", result.FromErrorDef(result.ErrSquadTemplateNotFound, http.StatusOK)
	}
	vo.Description = nullStrPtr(desc)
	if sz.Valid {
		vo.SquadSize = int(sz.Int64)
	}
	vo.Icon = nullStrPtr(icon)
	vo.Tags = splitTemplateTags(tags)
	vo.System = !tid.Valid
	return vo, contentJSON, nil
}

func squadTplGetDetail(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "squadTemplate.getDetail", "SQUAD_TEMPLATE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	tplID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	base, contentJSON, lErr := loadSquadTemplateRow(r.Context(), d, p.CurrentWorkspaceID, tplID)
	if lErr != nil {
		result.WriteError(w, r, lErr)
		return
	}

	var parsed rawSquadTplContent
	_ = json.Unmarshal([]byte(contentJSON), &parsed)

	agents := make([]SquadTemplateAgentDetailVO, 0, len(parsed.Agents))
	for _, a := range parsed.Agents {
		ad := SquadTemplateAgentDetailVO{
			Name:             a.Name,
			RoleCode:         a.RoleCode,
			RoleName:         a.RoleName,
			Responsibilities: a.Responsibilities,
		}
		if a.Sdlc != nil {
			steps := make([]SquadTemplateStepSummaryVO, 0, len(a.Sdlc.Steps))
			for idx, st := range a.Sdlc.Steps {
				ord := st.Order
				if ord <= 0 {
					ord = st.StepOrder
				}
				if ord <= 0 {
					ord = idx + 1
				}
				steps = append(steps, SquadTemplateStepSummaryVO{
					Order: ord,
					Name:  st.Name,
					Kind:  st.Kind,
				})
			}
			ad.Sdlc = &SquadTemplateSdlcDetailVO{
				Name:        a.Sdlc.Name,
				Description: strPtrOrNil(a.Sdlc.Description),
				Steps:       steps,
			}
		}
		agents = append(agents, ad)
	}

	detail := SquadTemplateDetailVO{
		ID:          base.ID,
		Name:        base.Name,
		Description: base.Description,
		SquadSize:   base.SquadSize,
		Icon:        base.Icon,
		Tags:        base.Tags,
		System:      base.System,
		Squad: SquadTemplateSquadInfoVO{
			Name:        parsed.Squad.Name,
			Description: strPtrOrNil(parsed.Squad.Description),
		},
		Agents: agents,
	}
	result.WriteOK(w, detail)
}

func squadTplApply(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "squadTemplate.apply", "SQUAD", "AGENT", "SDLC")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	tplID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	base, contentJSON, lErr := loadSquadTemplateRow(ctx, d, wsID, tplID)
	if lErr != nil {
		result.WriteError(w, r, lErr)
		return
	}

	var parsed rawSquadTplContent
	if err := json.Unmarshal([]byte(contentJSON), &parsed); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	squadName := strings.TrimSpace(parsed.Squad.Name)
	if squadName == "" {
		squadName = base.Name
	}

	// Collect existing workspace repos so newly created template agents get WRITE permission on them (matching upstream).
	var repoIDs []int64
	rRows, err := d.Store.Conn(ctx).QueryContext(ctx, `SELECT id FROM repo WHERE tenant_id = ? AND is_deleted = 0 ORDER BY id ASC LIMIT 200`, wsID)
	if err == nil {
		for rRows.Next() {
			var rid int64
			if rRows.Scan(&rid) == nil {
				repoIDs = append(repoIDs, rid)
			}
		}
		rRows.Close()
	}

	var out ApplyResultVO
	txErr := d.Store.WithTx(ctx, func(txCtx context.Context) error {
		sqRes, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`INSERT INTO squad (tenant_id, name, description, owner_id, status, debug_log_enabled, creator_id, modifier_id, is_deleted, version)
			 VALUES (?, ?, ?, ?, 'ACTIVE', 0, ?, ?, 0, 0)`,
			wsID, squadName, strPtrOrNil(parsed.Squad.Description), p.UserID, p.UserID, p.UserID,
		)
		if err != nil {
			return err
		}
		squadID, err := sqRes.LastInsertId()
		if err != nil {
			return err
		}
		out.SquadID = squadID
		out.Agents = make([]ApplyTemplateAgentInfoVO, 0, len(parsed.Agents))

		for idx, agTpl := range parsed.Agents {
			agName := strings.TrimSpace(agTpl.Name)
			if agName == "" {
				agName = strings.TrimSpace(agTpl.RoleName)
			}
			if agName == "" {
				agName = "Agent-" + strconv.Itoa(idx+1)
			}

			var sdlcIDPtr *int64
			if agTpl.Sdlc != nil {
				sdlcName := strings.TrimSpace(agTpl.Sdlc.Name)
				if sdlcName == "" {
					sdlcName = agName + " SDLC"
				}
				sdRes, err := d.Store.Conn(txCtx).ExecContext(
					txCtx,
					`INSERT INTO sdlc (tenant_id, name, description, status, is_default, stage_timing_enabled, creator_id, modifier_id, is_deleted, version)
					 VALUES (?, ?, ?, 'ENABLED', 0, 0, ?, ?, 0, 0)`,
					wsID, sdlcName, strPtrOrNil(agTpl.Sdlc.Description), p.UserID, p.UserID,
				)
				if err != nil {
					return err
				}
				sdlcID, _ := sdRes.LastInsertId()
				var entryStepID int64
				for j, st := range agTpl.Sdlc.Steps {
					ord := st.Order
					if ord <= 0 {
						ord = st.StepOrder
					}
					if ord <= 0 {
						ord = j + 1
					}
					kind := strings.ToUpper(strings.TrimSpace(st.Kind))
					if kind == "" {
						kind = "AGENT_EXEC"
					}
					inst := st.Instruction
					if inst == "" {
						inst = st.InstructionMd
					}
					reqInt := 1
					if st.Required != nil && !*st.Required {
						reqInt = 0
					}
					stRes, err := d.Store.Conn(txCtx).ExecContext(
						txCtx,
						`INSERT INTO sdlc_step (tenant_id, sdlc_id, step_order, name, kind, instruction_md, required, code, creator_id, modifier_id, is_deleted)
						 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
						wsID, sdlcID, ord, st.Name, kind, strPtrOrNil(inst), reqInt, trimPtr(st.Code), p.UserID, p.UserID,
					)
					if err != nil {
						return err
					}
					if j == 0 {
						entryStepID, _ = stRes.LastInsertId()
					}
				}
				if entryStepID > 0 {
					_, _ = d.Store.Conn(txCtx).ExecContext(
						txCtx,
						`UPDATE sdlc SET entry_step_id = ? WHERE id = ?`,
						entryStepID, sdlcID,
					)
				}
				sdlcIDPtr = &sdlcID
			}

			agRes, err := d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`INSERT INTO agent (tenant_id, name, status, kind, latest_version_no, creator_id, modifier_id, is_deleted, version)
				 VALUES (?, ?, 'ONLINE', 'STANDARD', 1, ?, ?, 0, 0)`,
				wsID, agName, p.UserID, p.UserID,
			)
			if err != nil {
				return err
			}
			agentID, _ := agRes.LastInsertId()

			idMap := map[string]any{
				"name":               agName,
				"roleName":           agTpl.RoleName,
				"roleCode":           agTpl.RoleCode,
				"businessBackground": agTpl.BusinessBackground,
				"responsibilities":   agTpl.Responsibilities,
				"sdlcId":             sdlcIDPtr,
			}
			idBytes, _ := json.Marshal(idMap)

			vRes, err := d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`INSERT INTO agent_version
				 (tenant_id, agent_id, version_no, status, role_name, role_code, business_background, responsibilities, sdlc_id, identity_json, reviewer_id, reviewed_at, creator_id, modifier_id, is_deleted, version)
				 VALUES (?, ?, 1, 'APPROVED', ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, ?, ?, 0, 0)`,
				wsID, agentID, strPtrOrNil(agTpl.RoleName), strPtrOrNil(agTpl.RoleCode),
				strPtrOrNil(agTpl.BusinessBackground), strPtrOrNil(agTpl.Responsibilities),
				sdlcIDPtr, string(idBytes), p.UserID, p.UserID, p.UserID,
			)
			if err != nil {
				return err
			}
			verID, _ := vRes.LastInsertId()

			_, err = d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`UPDATE agent SET online_version_id = ? WHERE id = ?`,
				verID, agentID,
			)
			if err != nil {
				return err
			}

			_, err = d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`INSERT INTO squad_member (tenant_id, squad_id, agent_id) VALUES (?, ?, ?)`,
				wsID, squadID, agentID,
			)
			if err != nil {
				return err
			}

			for _, rid := range repoIDs {
				_, _ = d.Store.Conn(txCtx).ExecContext(
					txCtx,
					`INSERT INTO agent_repo_perm (tenant_id, agent_version_id, repo_id, perm_level) VALUES (?, ?, ?, 'WRITE')`,
					wsID, verID, rid,
				)
			}

			out.Agents = append(out.Agents, ApplyTemplateAgentInfoVO{
				AgentID:  agentID,
				RoleName: agTpl.RoleName,
				RoleCode: agTpl.RoleCode,
			})
		}

		recordAudit(txCtx, d, wsID, p.UserID, "SQUAD_TEMPLATE", "APPLY", "SQUAD", squadID, map[string]any{"templateId": tplID, "squadName": squadName})
		return nil
	})
	if txErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	result.WriteOK(w, out)
}
