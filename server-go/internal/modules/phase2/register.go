package phase2

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/modules/phase1"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/authctx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

// Register mounts all 185 Phase 2 HTTP routes and registers all 6 Phase 2 scheduled jobs.
func Register(reg *registry.Registry, d *app.Deps) {
	registerWorkspaceRoutes(reg, d)
	registerCategoryAndEnvRoutes(reg, d)
	registerRepoRoutes(reg, d)
	registerSkillRoutes(reg, d)
	registerMemoryRoutes(reg, d)
	registerSdlcStateTemplateRoutes(reg, d)
	registerAgentRoutes(reg, d)
	registerSquadRoutes(reg, d)
	registerPhase2Jobs(reg, d)
}

func handleRoute(reg *registry.Registry, ledgerID, method, path string, fn http.HandlerFunc) {
	reg.Handle(registry.RouteMeta{
		LedgerID: ledgerID,
		Phase:    2,
		Method:   method,
		Path:     path,
	}, path, fn)
}

var allWorkspaceDomains = map[string]bool{
	"WORKSPACE_OVERVIEW":      true,
	"WORKSPACE_SETTINGS":      true,
	"WORKSPACE_MEMBERS":       true,
	"WORKSPACE_ROLES":         true,
	"WORKITEM":                true,
	"WORKITEM_COMMENT":        true,
	"WORKITEM_CLARIFICATION":  true,
	"WORKITEM_PRD":            true,
	"DISPATCH":                true,
	"ARTIFACT":                true,
	"SCHEDULED_TASK":          true,
	"AGENT":                   true,
	"AGENT_REVIEW":            true,
	"EXECUTOR":                true,
	"SQUAD":                   true,
	"SQUAD_TEMPLATE":          true,
	"SDLC":                    true,
	"STATUS_TEMPLATE":         true,
	"REPO":                    true,
	"FRONTEND_PROJECT":        true,
	"SKILL":                   true,
	"CATEGORY":                true,
	"MEMORY":                  true,
	"MEMORY_STORE":            true,
	"MEMORY_IMPORT":           true,
	"ENVIRONMENT_VARIABLE":    true,
	"PLATFORM_CONVERSATION":   true,
	"INTEGRATION":             true,
	"AUDIT_LOG":               true,
	"NOTIFICATION":            true,
	"DASHBOARD":               true,
	"HARNESS_ONBOARDING":      true,
}

func requireAuth(r *http.Request) (*authctx.Principal, *result.BizError) {
	p := authctx.FromRequest(r)
	if p == nil || p.UserID <= 0 {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	return p, nil
}

// requireWS verifies an active workspace context (`CurrentWorkspaceID > 0`), checks base access level via
// `phase1.RequireWorkspaceAccess`, and enforces custom role `read_only_domains` restrictions for `READ_WRITE` operations.
func requireWS(r *http.Request, d *app.Deps, requiredLevel, action string, domains ...string) (*authctx.Principal, *result.BizError) {
	p := authctx.FromRequest(r)
	if p == nil || p.UserID <= 0 {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	if p.CurrentWorkspaceID <= 0 {
		return nil, result.FromErrorDef(result.ErrWorkspaceNotMember, http.StatusForbidden)
	}
	p, bizErr := phase1.RequireWorkspaceAccess(r, requiredLevel, action)
	if bizErr != nil {
		return nil, bizErr
	}
	if !p.IsAdmin && strings.EqualFold(requiredLevel, "READ_WRITE") && !strings.EqualFold(p.WorkspaceRole, "ADMIN") && len(domains) > 0 {
		roDomains := loadMemberReadOnlyDomains(r.Context(), d, p.CurrentWorkspaceID, p.UserID)
		if len(roDomains) > 0 {
			for _, dom := range domains {
				if roDomains[strings.ToUpper(strings.TrimSpace(dom))] {
					be := result.FromErrorDef(result.ErrWorkspaceAccessInsufficient, http.StatusForbidden)
					be.Data = map[string]any{
						"current":  "READ_ONLY",
						"required": requiredLevel,
						"action":   action,
						"domain":   dom,
					}
					return nil, be
				}
			}
		}
	}
	return p, nil
}

func loadMemberReadOnlyDomains(ctx context.Context, d *app.Deps, workspaceID, userID int64) map[string]bool {
	var roJSON, forbiddenJSON sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT wr.read_only_domains, m.forbidden_domains
		 FROM org_member m
		 LEFT JOIN workspace_role wr ON wr.id = m.role_id AND wr.is_deleted = 0
		 WHERE m.tenant_id = ? AND m.user_id = ? AND m.is_deleted = 0 AND m.status = 0
		 LIMIT 1`,
		workspaceID, userID,
	).Scan(&roJSON, &forbiddenJSON)
	if err != nil {
		return nil
	}
	out := make(map[string]bool)
	for _, raw := range []sql.NullString{roJSON, forbiddenJSON} {
		if !raw.Valid || strings.TrimSpace(raw.String) == "" {
			continue
		}
		var arr []string
		if json.Unmarshal([]byte(raw.String), &arr) == nil {
			for _, item := range arr {
				u := strings.ToUpper(strings.TrimSpace(item))
				if u != "" {
					out[u] = true
				}
			}
		}
	}
	return out
}

func getFeatureSwitchBool(ctx context.Context, d *app.Deps, key string, def bool) bool {
	var enabled int
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT enabled FROM platform_feature_switch WHERE switch_key = ?`,
		key,
	).Scan(&enabled)
	if err != nil {
		return def
	}
	return enabled != 0
}

func recordAudit(ctx context.Context, d *app.Deps, tenantID, actorID int64, module, action, targetType string, targetID int64, detail any) {
	var detailStr any
	if detail != nil {
		if s, ok := detail.(string); ok {
			detailStr = s
		} else if b, err := json.Marshal(detail); err == nil {
			detailStr = string(b)
		}
	}
	var tid any
	if targetID > 0 {
		tid = targetID
	}
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO audit_log (tenant_id, actor_id, module, action, target_type, target_id, detail_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		tenantID, actorID, module, action, targetType, tid, detailStr,
	)
}

func nullStrPtr(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	v := ns.String
	return &v
}

func nullInt64Ptr(ni sql.NullInt64) *int64 {
	if !ni.Valid {
		return nil
	}
	v := ni.Int64
	return &v
}

func strPtrOrNil(s string) *string {
	t := strings.TrimSpace(s)
	if t == "" {
		return nil
	}
	return &t
}

func trimPtr(p *string) *string {
	if p == nil {
		return nil
	}
	t := strings.TrimSpace(*p)
	if t == "" {
		return nil
	}
	return &t
}

func nowISO() string {
	return time.Now().UTC().Format("2006-01-02 15:04:05")
}

type simpleUserInfo struct {
	ID       int64
	Username string
	Nickname *string
	Email    *string
	Avatar   *string
	IsAdmin  bool
}

func loadUserSummary(ctx context.Context, d *app.Deps, userID int64) *simpleUserInfo {
	if userID <= 0 {
		return nil
	}
	var u simpleUserInfo
	var nick, email, avatar, delUser sql.NullString
	var isAdm, isDel int
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, username, nickname, email, avatar_url, is_admin, is_deleted, deleted_username
		 FROM user WHERE id = ? LIMIT 1`,
		userID,
	).Scan(&u.ID, &u.Username, &nick, &email, &avatar, &isAdm, &isDel, &delUser)
	if err != nil {
		return nil
	}
	if isDel == 1 && delUser.Valid && delUser.String != "" {
		u.Username = delUser.String
	}
	u.Nickname = nullStrPtr(nick)
	u.Email = nullStrPtr(email)
	u.Avatar = nullStrPtr(avatar)
	u.IsAdmin = isAdm == 1
	return &u
}

func userDisplayName(ctx context.Context, d *app.Deps, userID int64) string {
	u := loadUserSummary(ctx, d, userID)
	if u == nil {
		return ""
	}
	if u.Nickname != nil && strings.TrimSpace(*u.Nickname) != "" {
		return strings.TrimSpace(*u.Nickname)
	}
	return u.Username
}

// seedDefaultStatusTemplates initializes the three builtin REQ / TASK / BUG status templates for a new workspace.
func seedDefaultStatusTemplates(ctx context.Context, d *app.Deps, wsID, actorID int64) error {
	type nodeSeed struct {
		code     string
		name     string
		labelKey string
		category string
		sort     int
	}
	type transSeed struct {
		from     string
		to       string
		name     string
		labelKey string
	}
	type tplSeed struct {
		workType string
		name     string
		labelKey string
		nodes    []nodeSeed
		trans    []transSeed
	}

	seeds := []tplSeed{
		{
			workType: "REQ",
			name:     "默认需求状态模版",
			labelKey: "status.template.req.default",
			nodes: []nodeSeed{
				{"OPEN", "待处理", "status.node.req.open", "INIT", 1},
				{"CLARIFYING", "需求澄清中", "status.node.req.clarifying", "IN_PROGRESS", 2},
				{"DEVELOPING", "研发中", "status.node.req.developing", "IN_PROGRESS", 3},
				{"REVIEWING", "待验收", "status.node.req.reviewing", "IN_PROGRESS", 4},
				{"DONE", "已完成", "status.node.req.done", "DONE", 5},
				{"CLOSED", "已关闭", "status.node.req.closed", "CLOSED", 6},
			},
			trans: []transSeed{
				{"OPEN", "CLARIFYING", "开始澄清", "status.transition.start_clarify"},
				{"OPEN", "DEVELOPING", "开始研发", "status.transition.start_dev"},
				{"CLARIFYING", "DEVELOPING", "澄清完成", "status.transition.finish_clarify"},
				{"DEVELOPING", "REVIEWING", "提交验收", "status.transition.submit_review"},
				{"REVIEWING", "DEVELOPING", "打回修改", "status.transition.rework"},
				{"REVIEWING", "DONE", "验收通过", "status.transition.accept"},
				{"OPEN", "CLOSED", "关闭", "status.transition.close"},
				{"CLARIFYING", "CLOSED", "关闭", "status.transition.close"},
				{"DEVELOPING", "CLOSED", "关闭", "status.transition.close"},
			},
		},
		{
			workType: "TASK",
			name:     "默认任务状态模版",
			labelKey: "status.template.task.default",
			nodes: []nodeSeed{
				{"OPEN", "待开始", "status.node.task.open", "INIT", 1},
				{"IN_PROGRESS", "进行中", "status.node.task.in_progress", "IN_PROGRESS", 2},
				{"DONE", "已完成", "status.node.task.done", "DONE", 3},
				{"CLOSED", "已取消", "status.node.task.closed", "CLOSED", 4},
			},
			trans: []transSeed{
				{"OPEN", "IN_PROGRESS", "开始执行", "status.transition.start"},
				{"IN_PROGRESS", "DONE", "完成任务", "status.transition.complete"},
				{"DONE", "IN_PROGRESS", "重新打开", "status.transition.reopen"},
				{"OPEN", "CLOSED", "取消", "status.transition.cancel"},
				{"IN_PROGRESS", "CLOSED", "取消", "status.transition.cancel"},
			},
		},
		{
			workType: "BUG",
			name:     "默认缺陷状态模版",
			labelKey: "status.template.bug.default",
			nodes: []nodeSeed{
				{"OPEN", "待修复", "status.node.bug.open", "INIT", 1},
				{"FIXING", "修复中", "status.node.bug.fixing", "IN_PROGRESS", 2},
				{"VERIFYING", "待验证", "status.node.bug.verifying", "IN_PROGRESS", 3},
				{"RESOLVED", "已解决", "status.node.bug.resolved", "DONE", 4},
				{"CLOSED", "已关闭", "status.node.bug.closed", "CLOSED", 5},
			},
			trans: []transSeed{
				{"OPEN", "FIXING", "开始修复", "status.transition.start_fix"},
				{"FIXING", "VERIFYING", "提交验证", "status.transition.submit_verify"},
				{"VERIFYING", "FIXING", "验证未通过", "status.transition.reopen"},
				{"VERIFYING", "RESOLVED", "验证通过", "status.transition.resolve"},
				{"RESOLVED", "CLOSED", "关闭缺陷", "status.transition.close"},
				{"OPEN", "CLOSED", "直接关闭", "status.transition.close"},
			},
		},
	}

	for _, s := range seeds {
		var existing int
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM status_template WHERE tenant_id = ? AND work_type = ? AND is_deleted = 0`,
			wsID, s.workType,
		).Scan(&existing)
		if existing > 0 {
			continue
		}
		res, err := d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO status_template (tenant_id, work_type, name, system_label_key, is_default, creator_id, modifier_id, is_deleted, version)
			 VALUES (?, ?, ?, ?, 1, ?, ?, 0, 0)`,
			wsID, s.workType, s.name, s.labelKey, actorID, actorID,
		)
		if err != nil {
			return err
		}
		tplID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		nodeIDs := make(map[string]int64, len(s.nodes))
		for _, n := range s.nodes {
			nRes, err := d.Store.Conn(ctx).ExecContext(
				ctx,
				`INSERT INTO status_node (tenant_id, template_id, code, name, system_label_key, category, sort)
				 VALUES (?, ?, ?, ?, ?, ?, ?)`,
				wsID, tplID, n.code, n.name, n.labelKey, n.category, n.sort,
			)
			if err != nil {
				return err
			}
			nid, _ := nRes.LastInsertId()
			nodeIDs[n.code] = nid
		}
		for _, tr := range s.trans {
			fromID := nodeIDs[tr.from]
			toID := nodeIDs[tr.to]
			if fromID == 0 || toID == 0 {
				continue
			}
			_, err := d.Store.Conn(ctx).ExecContext(
				ctx,
				`INSERT INTO status_transition (tenant_id, template_id, from_node_id, to_node_id, name, system_label_key)
				 VALUES (?, ?, ?, ?, ?, ?)`,
				wsID, tplID, fromID, toID, tr.name, tr.labelKey,
			)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// seedPlatformAgent ensures the builtin Chief of Staff (`kind = 'PLATFORM'`) exists and is ONLINE with an APPROVED v1.
func seedPlatformAgent(ctx context.Context, d *app.Deps, wsID, actorID int64) (int64, error) {
	var existingID int64
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM agent WHERE tenant_id = ? AND kind = 'PLATFORM' AND is_deleted = 0 LIMIT 1`,
		wsID,
	).Scan(&existingID)
	if err == nil && existingID > 0 {
		return existingID, nil
	}

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO agent (tenant_id, name, status, kind, latest_version_no, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, 'Chief of Staff', 'ONLINE', 'PLATFORM', 1, ?, ?, 0, 0)`,
		wsID, actorID, actorID,
	)
	if err != nil {
		return 0, err
	}
	agentID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}

	identityObj := map[string]any{
		"name":               "Chief of Staff",
		"roleName":           "Chief of Staff",
		"roleCode":           "chief_of_staff",
		"evolutionMode":      "ASSISTED",
		"businessBackground": "Workspace Chief of Staff responsible for orchestrating squads, agents, and workspace governance.",
		"responsibilities":   "Coordinate delivery workflows, review workspace assets, and assist members.",
	}
	idBytes, _ := json.Marshal(identityObj)

	vRes, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO agent_version (tenant_id, agent_id, version_no, status, role_name, role_code, business_background, responsibilities, identity_json, reviewer_id, reviewed_at, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, ?, 1, 'APPROVED', 'Chief of Staff', 'chief_of_staff', ?, ?, ?, ?, CURRENT_TIMESTAMP, ?, ?, 0, 0)`,
		wsID, agentID,
		identityObj["businessBackground"],
		identityObj["responsibilities"],
		string(idBytes),
		actorID, actorID, actorID,
	)
	if err != nil {
		return 0, err
	}
	verID, err := vRes.LastInsertId()
	if err != nil {
		return 0, err
	}

	_, err = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE agent SET online_version_id = ? WHERE id = ?`,
		verID, agentID,
	)
	if err != nil {
		return 0, err
	}
	return agentID, nil
}
