package phase6

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/jwt"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const workspaceIDDescription = "Required. Target workspace id. Use autowonder.list_projects to discover the workspaces you can access; your permission follows your live membership access level in this workspace."

type mcpToolHandler func(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError)

type mcpToolDef struct {
	Name            string
	Description     string
	InputSchema     map[string]any
	BaseInputSchema map[string]any
	RequiredLevel   string
	WorkspaceScoped bool
	Domain          string
	Handler         mcpToolHandler
}

type mcpExecCtx struct {
	WorkspaceID    int64
	HasWorkspace   bool
	UserID         int64
	AccessLevel    string
	TokenID        int64
	CredentialType mcpCredentialType
	DispatchID     int64
	DispatchAgent  int64
	DispatchSource string
	DispatchRefID  int64
	ExecutionScope *jwt.ExecutionScope
}

// --- JSON Schema Draft 2020-12 Builder Helpers ---

type propDef struct {
	Name   string
	Schema map[string]any
}

func pStr(name, desc string) propDef {
	return propDef{Name: name, Schema: map[string]any{"type": "string", "description": desc}}
}

func pInt(name, desc string) propDef {
	return propDef{Name: name, Schema: map[string]any{"type": "integer", "description": desc}}
}

func pBool(name, desc string) propDef {
	return propDef{Name: name, Schema: map[string]any{"type": "boolean", "description": desc}}
}

func pEnum(name string, values []string, desc string) propDef {
	return propDef{Name: name, Schema: map[string]any{"type": "string", "enum": values, "description": desc}}
}

func pArr(name, itemType, desc string) propDef {
	return propDef{Name: name, Schema: map[string]any{"type": "array", "items": map[string]any{"type": itemType}, "description": desc}}
}

func pObj(name, desc string) propDef {
	return propDef{Name: name, Schema: map[string]any{"type": "object", "additionalProperties": true, "description": desc}}
}

func pAny(name, desc string) propDef {
	return propDef{Name: name, Schema: map[string]any{"description": desc}}
}

func pNullInt(name, desc string) propDef {
	return propDef{Name: name, Schema: map[string]any{"type": []string{"integer", "null"}, "description": desc}}
}

func objSchema(required []string, props ...propDef) map[string]any {
	pm := make(map[string]any, len(props))
	for _, p := range props {
		pm[p.Name] = p.Schema
	}
	out := map[string]any{
		"type":       "object",
		"properties": pm,
	}
	if len(required) > 0 {
		reqCopy := make([]string, len(required))
		copy(reqCopy, required)
		out["required"] = reqCopy
	}
	return out
}

func withWorkspaceIDSchema(base map[string]any, wsScoped bool) map[string]any {
	cloned := cloneSchemaMap(base)
	if !wsScoped {
		return cloned
	}
	props, _ := cloned["properties"].(map[string]any)
	if props == nil {
		props = make(map[string]any)
	}
	props["workspaceId"] = map[string]any{
		"type":        "integer",
		"description": workspaceIDDescription,
	}
	cloned["properties"] = props

	req := []string{"workspaceId"}
	switch existing := cloned["required"].(type) {
	case []string:
		for _, v := range existing {
			if v != "workspaceId" {
				req = append(req, v)
			}
		}
	case []any:
		for _, v := range existing {
			s := fmt.Sprint(v)
			if s != "" && s != "workspaceId" {
				req = append(req, s)
			}
		}
	}
	cloned["required"] = req
	return cloned
}

func (e *Engine) addTool(name, level string, wsScoped bool, domain, desc string, baseSchema map[string]any, fn mcpToolHandler) {
	if baseSchema == nil {
		baseSchema = objSchema(nil)
	}
	fullSchema := withWorkspaceIDSchema(baseSchema, wsScoped)
	e.tools[name] = &mcpToolDef{
		Name:            name,
		Description:     desc,
		InputSchema:     fullSchema,
		BaseInputSchema: baseSchema,
		RequiredLevel:   level,
		WorkspaceScoped: wsScoped,
		Domain:          domain,
		Handler:         fn,
	}
	e.toolOrder = append(e.toolOrder, name)
}

var (
	dispatchForbiddenScheduledTaskTools = map[string]bool{
		"autowonder.create_scheduled_task":     true,
		"autowonder.list_scheduled_tasks":      true,
		"autowonder.update_scheduled_task":     true,
		"autowonder.transition_scheduled_task": true,
		"autowonder.delete_scheduled_task":     true,
	}
	dispatchForbiddenExecutorTools = map[string]bool{
		"autowonder.create_executor":                 true,
		"autowonder.get_executor_token":              true,
		"autowonder.delete_executor":                 true,
		"autowonder.build_executor_launch_command":   true,
		"autowonder.get_executor_launch_config":      true,
		"autowonder.update_executor_launch_config":   true,
		"autowonder.preview_executor_launch_command": true,
	}
	conversationPreparationTools = map[string]bool{
		"autowonder.prepare_workspace_onboarding":     true,
		"autowonder.preview_harness_initialization":   true,
		"autowonder.preview_workspace_configuration":  true,
		"autowonder.preview_workspace_initialization": true,
	}
)

// --- Catalog Listing & Dynamic Workspace Descriptions ---

func (e *Engine) listPersonalTools() []McpToolVO {
	out := make([]McpToolVO, 0, len(e.toolOrder))
	for _, name := range e.toolOrder {
		td := e.tools[name]
		out = append(out, McpToolVO{
			Name:        td.Name,
			Description: td.Description,
			InputSchema: cloneSchemaMap(td.InputSchema),
		})
	}
	return out
}

func (e *Engine) listToolsForPrincipal(ctx context.Context, p *mcpPrincipal) []McpToolVO {
	if p == nil {
		return e.listPersonalTools()
	}
	if !p.isWorkspaceScoped() {
		tools := e.listPersonalTools()
		if e.d != nil && e.d.Store != nil {
			workspaces := e.loadUserWorkspaces(ctx, p.UserID)
			readDesc := compactWorkspaceDesc(workspaces, false)
			writeDesc := compactWorkspaceDesc(workspaces, true)
			if readDesc != "" {
				applyWorkspaceDescriptions(tools, e.tools, readDesc, writeDesc)
			}
		}
		return tools
	}

	wsID := *p.WorkspaceID
	scopeLevel := p.AccessLevel
	out := make([]McpToolVO, 0, len(e.toolOrder)+1)
	for _, name := range e.toolOrder {
		td := e.tools[name]
		if accessAllows(scopeLevel, td.RequiredLevel) {
			out = append(out, McpToolVO{
				Name:        td.Name,
				Description: td.Description,
				InputSchema: cloneSchemaMap(td.InputSchema),
			})
		}
	}

	if p.CredentialType == credConversation && e.isPlatformConversationOwner(ctx, wsID, p.UserID, p.TokenID) {
		out = append(out, McpToolVO{
			Name:        proposePlatformActionsTool,
			Description: "Propose frozen platform changes requiring owner confirmation in the platform UI through an action plan.",
			InputSchema: objSchema([]string{"actions"}, propDef{
				Name: "actions",
				Schema: map[string]any{
					"type":     "array",
					"minItems": 1,
					"maxItems": 10,
					"items": objSchema([]string{"tool", "arguments"},
						pStr("tool", "Target write tool name."),
						pObj("arguments", "Tool arguments map."),
					),
				},
			}),
		})
		if ownerLevel, be := resolveLiveWorkspaceAccess(ctx, e.d, wsID, p.UserID); be == nil {
			for _, name := range e.toolOrder {
				td := e.tools[name]
				if td.RequiredLevel != accessReadOnly && accessAllows(ownerLevel, td.RequiredLevel) {
					out = append(out, McpToolVO{
						Name:        td.Name,
						Description: td.Description,
						InputSchema: cloneSchemaMap(td.InputSchema),
					})
				}
			}
		}
	}

	wsName := fmtInt64(wsID)
	if e.d != nil && e.d.Store != nil {
		_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT name FROM org WHERE id = ? LIMIT 1`, wsID).Scan(&wsName)
	}
	desc := fmt.Sprintf("Workspace: %d=%s", wsID, wsName)
	applyWorkspaceDescriptions(out, e.tools, desc, desc)
	return out
}

type wsSummary struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	Description string `json:"description,omitempty"`
	OwnerID     int64  `json:"ownerId"`
	AccessLevel string `json:"accessLevel"`
	GmtCreate   string `json:"gmtCreate,omitempty"`
}

func (e *Engine) loadUserWorkspaces(ctx context.Context, userID int64) []wsSummary {
	if e.d == nil || e.d.Store == nil {
		return nil
	}
	var isAdmin int
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT is_admin FROM user WHERE id = ? AND is_deleted = 0`, userID).Scan(&isAdmin)

	var rows *sql.Rows
	var err error
	if isAdmin == 1 {
		rows, err = e.d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT o.id, o.name, COALESCE(o.slug, ''), COALESCE(o.description, ''), COALESCE(o.owner_id, 0),
			        COALESCE(m.access_level, 'ADMIN'), COALESCE(o.gmt_create, '')
			 FROM org o
			 LEFT JOIN org_member m ON m.tenant_id = o.id AND m.user_id = ? AND m.status = 0 AND m.is_deleted = 0
			 WHERE o.status = 0 AND o.is_deleted = 0
			 ORDER BY o.id ASC`,
			userID,
		)
	} else {
		rows, err = e.d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT o.id, o.name, COALESCE(o.slug, ''), COALESCE(o.description, ''), COALESCE(o.owner_id, 0),
			        m.access_level, COALESCE(o.gmt_create, '')
			 FROM org o
			 JOIN org_member m ON m.tenant_id = o.id AND m.user_id = ? AND m.status = 0 AND m.is_deleted = 0
			 WHERE o.status = 0 AND o.is_deleted = 0
			 ORDER BY o.id ASC`,
			userID,
		)
	}
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := make([]wsSummary, 0)
	for rows.Next() {
		var w wsSummary
		var rawLvl, created string
		if err := rows.Scan(&w.ID, &w.Name, &w.Slug, &w.Description, &w.OwnerID, &rawLvl, &created); err != nil {
			continue
		}
		w.AccessLevel = normalizeAccessLevel(rawLvl)
		w.GmtCreate = formatDBTime(created)
		out = append(out, w)
	}
	return out
}

func compactWorkspaceDesc(list []wsSummary, writeOnly bool) string {
	parts := make([]string, 0, len(list))
	for _, w := range list {
		if writeOnly && !accessAllows(w.AccessLevel, accessReadWrite) {
			continue
		}
		parts = append(parts, fmt.Sprintf("%d=%s", w.ID, w.Name))
	}
	if len(parts) == 0 {
		return ""
	}
	return "Workspace: " + strings.Join(parts, ";")
}

func applyWorkspaceDescriptions(tools []McpToolVO, defs map[string]*mcpToolDef, readDesc, writeDesc string) {
	for i := range tools {
		td := defs[tools[i].Name]
		if td == nil || !td.WorkspaceScoped {
			continue
		}
		desc := readDesc
		if accessAllows(td.RequiredLevel, accessReadWrite) {
			desc = writeDesc
		}
		if desc == "" {
			desc = "Workspace: none"
		}
		if props, ok := tools[i].InputSchema["properties"].(map[string]any); ok {
			if wsProp, ok := props["workspaceId"].(map[string]any); ok {
				wsProp["description"] = desc
			}
		}
	}
}

// --- Execution Authorization & Invocation ---

func (e *Engine) callMcpTool(ctx context.Context, principal *mcpPrincipal, name string, args map[string]any) (any, *result.BizError) {
	if principal == nil {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	if args == nil {
		args = map[string]any{}
	}
	if strings.HasPrefix(name, "squadforge.") {
		name = "autowonder." + strings.TrimPrefix(name, "squadforge.")
	}

	if name == proposePlatformActionsTool {
		return e.handleProposePlatformActions(ctx, principal, args)
	}

	td, exists := e.tools[name]
	if !exists {
		return nil, result.FromErrorDef(result.ErrMcpToolNotFound, http.StatusOK)
	}

	ec, be := e.resolveToolExecContext(ctx, principal, td, args)
	if be != nil {
		return nil, be
	}
	if ec.CredentialType == credDispatch && (dispatchForbiddenScheduledTaskTools[name] || dispatchForbiddenExecutorTools[name]) {
		return nil, result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden)
	}

	val, callErr := td.Handler(ctx, ec, args)
	if callErr == nil && ec.HasWorkspace && td.RequiredLevel != accessReadOnly {
		insertAuditLog(ctx, e.d, ec.WorkspaceID, ec.UserID, td.Domain, "MCP_"+strings.ToUpper(strings.TrimPrefix(name, "autowonder.")), "mcp_tool", 0, map[string]any{
			"tool":           name,
			"credentialType": string(ec.CredentialType),
		})
	}
	return val, callErr
}

func (e *Engine) resolveToolExecContext(ctx context.Context, principal *mcpPrincipal, td *mcpToolDef, args map[string]any) (*mcpExecCtx, *result.BizError) {
	reqWS, hasReqWS, be := optWorkspaceIDArg(args)
	if be != nil {
		return nil, be
	}

	if principal.isWorkspaceScoped() {
		scopeWS := *principal.WorkspaceID
		if hasReqWS && reqWS != scopeWS {
			return nil, result.NewKeyedError(result.ErrNoPermission.Code, "mcp.argument.scope_workspace_mismatch", nil, "任务作用域令牌不能访问其他工作空间", http.StatusForbidden, nil)
		}
		scopeLvl := principal.AccessLevel
		if scopeLvl == "" {
			return nil, result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden)
		}
		isPrep := principal.CredentialType == credConversation && conversationPreparationTools[td.Name]
		if principal.CredentialType == credConversation {
			memberLvl, be := resolveLiveWorkspaceAccess(ctx, e.d, scopeWS, principal.UserID)
			if be != nil {
				return nil, be
			}
			isDirectOwnerInit := (td.Name == "autowonder.initialize_harness" ||
				td.Name == "autowonder.initialize_workspace" ||
				td.Name == "autowonder.resume_workspace_initialization" ||
				td.Name == "autowonder.build_executor_launch_command") &&
				e.isPlatformConversationOwner(ctx, scopeWS, principal.UserID, principal.TokenID)
			if isDirectOwnerInit {
				scopeLvl = memberLvl
			} else {
				scopeLvl = minAccessLevel(scopeLvl, memberLvl)
			}
			if !isPrep && td.RequiredLevel != accessReadOnly && !strings.EqualFold(memberLvl, accessAdmin) {
				if be := e.checkDomainWritable(ctx, scopeWS, principal.UserID, td, args); be != nil {
					return nil, be
				}
			}
		}
		if !accessAllows(scopeLvl, td.RequiredLevel) && !isPrep {
			return nil, result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden)
		}
		ec := &mcpExecCtx{
			WorkspaceID:    scopeWS,
			HasWorkspace:   true,
			UserID:         principal.UserID,
			AccessLevel:    scopeLvl,
			TokenID:        principal.TokenID,
			CredentialType: principal.CredentialType,
			ExecutionScope: principal.ExecutionScope,
		}
		if principal.CredentialType == credDispatch {
			dispID := -principal.TokenID
			var tenantID, agentID, wiID int64
			var srcType sql.NullString
			err := e.d.Store.Conn(ctx).QueryRowContext(
				ctx,
				`SELECT tenant_id, COALESCE(agent_id, 0), source_type, COALESCE(workitem_id, 0) FROM dispatch WHERE id = ? AND is_deleted = 0`,
				dispID,
			).Scan(&tenantID, &agentID, &srcType, &wiID)
			if err != nil || tenantID != scopeWS || agentID <= 0 {
				return nil, result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden)
			}
			ec.DispatchID = dispID
			ec.DispatchAgent = agentID
			ec.DispatchSource = "WORKITEM"
			if srcType.Valid && strings.TrimSpace(srcType.String) != "" {
				ec.DispatchSource = srcType.String
			}
			ec.DispatchRefID = wiID
		}
		return ec, nil
	}

	if !td.WorkspaceScoped {
		return &mcpExecCtx{
			HasWorkspace:   false,
			UserID:         principal.UserID,
			TokenID:        principal.TokenID,
			CredentialType: principal.CredentialType,
			ExecutionScope: principal.ExecutionScope,
		}, nil
	}
	if !hasReqWS {
		return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "mcp.argument.workspace_required", nil, "工作空间域工具必须传入 workspaceId，可通过 autowonder.list_projects 获取", http.StatusBadRequest, nil)
	}
	memberLvl, be := resolveLiveWorkspaceAccess(ctx, e.d, reqWS, principal.UserID)
	if be != nil {
		return nil, be
	}
	if td.RequiredLevel != accessReadOnly && !strings.EqualFold(memberLvl, accessAdmin) {
		if be := e.checkDomainWritable(ctx, reqWS, principal.UserID, td, args); be != nil {
			return nil, be
		}
	}
	if !accessAllows(memberLvl, td.RequiredLevel) {
		return nil, result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden)
	}
	return &mcpExecCtx{
		WorkspaceID:    reqWS,
		HasWorkspace:   true,
		UserID:         principal.UserID,
		AccessLevel:    memberLvl,
		TokenID:        principal.TokenID,
		CredentialType: principal.CredentialType,
		ExecutionScope: principal.ExecutionScope,
	}, nil
}

func (e *Engine) checkDomainWritable(ctx context.Context, workspaceID, userID int64, td *mcpToolDef, args map[string]any) *result.BizError {
	dom := td.Domain
	if (td.Name == "autowonder.upload_workitem_document" || td.Name == "autowonder.list_workitem_documents" || td.Name == "autowonder.delete_workitem_document") &&
		strings.EqualFold(argStr(args, "sourceType"), "SCHEDULED_TASK") {
		dom = "SCHEDULED_TASK"
	}
	if dom == "" {
		return nil
	}
	ro := loadMemberReadOnlyDomains(ctx, e.d, workspaceID, userID)
	if ro[dom] || (dom == "SCHEDULED_TASK" && ro["SCHEDULEDTASK"]) || (dom == "ENVIRONMENT_VARIABLE" && ro["ENVIRONMENT"]) || (dom == "STATUS_TEMPLATE" && ro["STATEMACHINE"]) {
		return result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden)
	}
	return nil
}

// --- Argument Parsing Helpers ---

func optWorkspaceIDArg(args map[string]any) (int64, bool, *result.BizError) {
	raw, exists := args["workspaceId"]
	if !exists || raw == nil {
		return 0, false, nil
	}
	n, ok := parseInt64Val(raw)
	if !ok {
		return 0, false, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	if n <= 0 {
		return 0, false, result.NewKeyedError(result.ErrParamInvalid.Code, "mcp.argument.workspace_id_invalid", nil, "workspaceId 必须是正整数", http.StatusBadRequest, nil)
	}
	return n, true, nil
}

func parseInt64Val(raw any) (int64, bool) {
	switch v := raw.(type) {
	case int:
		return int64(v), true
	case int64:
		return v, true
	case float64:
		if float64(int64(v)) != v {
			return 0, false
		}
		return int64(v), true
	case json.Number:
		n, err := v.Int64()
		return n, err == nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}

func argStr(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func reqStr(args map[string]any, key string) (string, *result.BizError) {
	s := strings.TrimSpace(argStr(args, key))
	if s == "" {
		return "", result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	return s, nil
}

func optInt64(args map[string]any, key string) (*int64, *result.BizError) {
	raw, exists := args[key]
	if !exists || raw == nil {
		return nil, nil
	}
	n, ok := parseInt64Val(raw)
	if !ok {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	return &n, nil
}

func reqInt64(args map[string]any, key string) (int64, *result.BizError) {
	ptr, be := optInt64(args, key)
	if be != nil || ptr == nil {
		return 0, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	return *ptr, nil
}

func optInt(args map[string]any, key string, def int) int {
	ptr, be := optInt64(args, key)
	if be != nil || ptr == nil {
		return def
	}
	return int(*ptr)
}

func optBool(args map[string]any, key string, def bool) (bool, *result.BizError) {
	raw, exists := args[key]
	if !exists || raw == nil {
		return def, nil
	}
	switch v := raw.(type) {
	case bool:
		return v, nil
	case string:
		if strings.EqualFold(v, "true") {
			return true, nil
		}
		if strings.EqualFold(v, "false") {
			return false, nil
		}
	}
	return false, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
}

func reqInt64Slice(args map[string]any, key string) ([]int64, *result.BizError) {
	raw, exists := args[key]
	if !exists || raw == nil {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	arr, ok := raw.([]any)
	if !ok {
		if typed, ok2 := raw.([]int64); ok2 && len(typed) > 0 {
			return typed, nil
		}
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	if len(arr) == 0 {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	seen := make(map[int64]bool, len(arr))
	out := make([]int64, 0, len(arr))
	for _, item := range arr {
		n, ok := parseInt64Val(item)
		if !ok {
			return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out, nil
}

func optInt64Slice(args map[string]any, key string) ([]int64, *result.BizError) {
	raw, exists := args[key]
	if !exists || raw == nil {
		return nil, nil
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	if len(arr) == 0 {
		return nil, nil
	}
	seen := make(map[int64]bool, len(arr))
	out := make([]int64, 0, len(arr))
	for _, item := range arr {
		n, ok := parseInt64Val(item)
		if !ok || n <= 0 {
			return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out, nil
}

func reqStrSlice(args map[string]any, key string) ([]string, *result.BizError) {
	raw, exists := args[key]
	if !exists || raw == nil {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	switch arr := raw.(type) {
	case []string:
		return arr, nil
	case []any:
		out := make([]string, 0, len(arr))
		for _, it := range arr {
			out = append(out, fmt.Sprint(it))
		}
		return out, nil
	default:
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
}

// initMcpToolCatalog registers all 157 canonical autowonder.* MCP tools across all 14 domains.
func (e *Engine) initMcpToolCatalog() {
	e.registerWorkitemAndProjectMcpTools()
	e.registerAssetMcpTools()
	e.registerOpsAndOnboardingMcpTools()
}
