package phase6

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/i18n"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/jwt"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const (
	personalMcpPrefix     = "awmcp_"
	dispatchMcpPrefix     = "awdispatch_"
	conversationMcpPrefix = "awconversation_"

	dispatchMcpPurpose         = "dispatch-mcp"
	conversationMcpPurpose     = "conversation-mcp"
	conversationTurnMcpPurpose = "conversation-turn-mcp"
)

var rePersonalMcpToken = regexp.MustCompile(`^awmcp_[A-Za-z0-9_-]{43}$`)

type mcpCredentialType string

const (
	credLongLived    mcpCredentialType = "LONG_LIVED"
	credDispatch     mcpCredentialType = "DISPATCH"
	credConversation mcpCredentialType = "CONVERSATION"
)

type mcpPrincipal struct {
	WorkspaceID    *int64
	UserID         int64
	TokenID        int64
	AccessLevel    string
	CredentialType mcpCredentialType
	ExecutionScope *jwt.ExecutionScope
}

func (p *mcpPrincipal) isWorkspaceScoped() bool {
	return p != nil && p.CredentialType != credLongLived
}

// --- DTOs ---

type CreateMcpTokenRequest struct {
	Name string `json:"name"`
}

type McpAccessTokenVO struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	UserID      int64   `json:"userId"`
	TokenPrefix string  `json:"tokenPrefix"`
	LastUsedAt  *string `json:"lastUsedAt"`
	RevokedAt   *string `json:"revokedAt"`
	GmtCreate   string  `json:"gmtCreate"`
}

type IssuedMcpTokenVO struct {
	McpAccessTokenVO
	Token string `json:"token"`
}

type McpToolVO struct {
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	InputSchema  map[string]any `json:"inputSchema"`
	OutputSchema map[string]any `json:"outputSchema,omitempty"`
}

type PlatformSkillVO struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Name        string `json:"name"`
	Description string `json:"description"`
	InstallSpec string `json:"installSpec"`
}

type McpToolCallRequest struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

type McpRpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type McpRpcResponse struct {
	JSONRPC string       `json:"jsonrpc"`
	ID      any          `json:"id"`
	Result  any          `json:"result,omitempty"`
	Error   *McpRpcError `json:"error,omitempty"`
}

func mcpRpcOK(id, res any) McpRpcResponse {
	return McpRpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  res,
	}
}

func mcpRpcFail(id any, code int, msg string) McpRpcResponse {
	return McpRpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error: &McpRpcError{
			Code:    code,
			Message: msg,
		},
	}
}

// --- PlatformSkillCatalog ---

func buildPlatformSkillCatalog() []PlatformSkillVO {
	mk := func(id, name, desc string, tools []string) PlatformSkillVO {
		specBytes, _ := json.Marshal(map[string]any{
			"kind":         "codex-skill",
			"id":           id,
			"mcpServer":    "autowonder",
			"tools":        tools,
			"instructions": desc,
		})
		return PlatformSkillVO{
			ID:          id,
			Type:        "SKILL",
			Name:        name,
			Description: desc,
			InstallSpec: string(specBytes),
		}
	}
	return []PlatformSkillVO{
		mk("autowonder-workitem-operator", "SquadForge Workitem Operator",
			"Create, inspect, update, assign, comment, watch, pause, resume and transition SquadForge workitems through MCP tools, including timeline, participant and delivery-progress reads.",
			[]string{
				"autowonder.create_workitem", "autowonder.list_workitems", "autowonder.get_workitem",
				"autowonder.add_workitem_comment", "autowonder.list_workitem_comments", "autowonder.update_workitem",
				"autowonder.update_workitem_tags", "autowonder.delete_workitem", "autowonder.assign_workitem",
				"autowonder.transition_workitem", "autowonder.pause_workitem", "autowonder.resume_workitem",
				"autowonder.workitem_cli_upload_token", "autowonder.workitem_cli_download_token",
				"autowonder.start_workitem_clarification", "autowonder.watch_workitem", "autowonder.list_workitem_watchers",
				"autowonder.get_workitem_timeline", "autowonder.get_workitem_participants", "autowonder.get_workitem_delivery_progress",
			}),
		mk("autowonder-sdlc-manager", "SquadForge SDLC Manager",
			"Manage SquadForge SDLC flows, steps, enablement and workitem status templates.",
			[]string{
				"autowonder.create_sdlc", "autowonder.list_sdlcs", "autowonder.get_sdlc",
				"autowonder.update_sdlc", "autowonder.delete_sdlc", "autowonder.add_sdlc_step",
				"autowonder.update_sdlc_step", "autowonder.delete_sdlc_step", "autowonder.reorder_sdlc_steps",
				"autowonder.enable_sdlc", "autowonder.disable_sdlc", "autowonder.list_status_templates",
				"autowonder.get_status_template",
			}),
		mk("autowonder-agent-manager", "SquadForge Digital Worker Manager",
			"Create, update, list and inspect SquadForge digital workers from MCP clients, including memory and environment-variable bindings on the editing draft.",
			[]string{
				"autowonder.create_agent", "autowonder.update_agent", "autowonder.list_agents", "autowonder.get_agent",
				"autowonder.bind_agent_memories", "autowonder.unbind_agent_memories",
				"autowonder.bind_agent_environment_variables", "autowonder.unbind_agent_environment_variables",
			}),
		mk("autowonder-project-navigator", "SquadForge Project Navigator",
			"List SquadForge projects available to the token owner before selecting an MCP workspace.",
			[]string{"autowonder.list_projects"}),
		mk("autowonder-user-directory", "SquadForge 用户与成员信息",
			"Query the token owner's personal profile and workspace membership, and list the human members of a workspace through MCP tools.",
			[]string{"autowonder.get_current_user", "autowonder.get_workspace_membership", "autowonder.list_workspace_members"}),
		mk("autowonder-skill-manager", "SquadForge Skill Manager",
			"Manage skills, MCP server records and plugin records, upload Skill packages, browse and download package files, test MCP connections, install reusable SquadForge platform skills, and organize skills with project-level categories.",
			[]string{
				"autowonder.list_platform_skills", "autowonder.install_platform_skill", "autowonder.create_skill",
				"autowonder.list_skills", "autowonder.get_skill", "autowonder.update_skill", "autowonder.delete_skill",
				"autowonder.inspect_skill_package", "autowonder.upload_skill_package", "autowonder.create_skill_from_package",
				"autowonder.update_skill_package", "autowonder.list_skill_package_files", "autowonder.get_skill_package_file",
				"autowonder.download_skill_package", "autowonder.test_skill_connection", "autowonder.list_categories",
				"autowonder.get_category", "autowonder.create_category", "autowonder.update_category",
				"autowonder.delete_category", "autowonder.set_skill_category", "autowonder.batch_set_skill_category",
			}),
		mk("autowonder-scheduled-task-operator", "SquadForge Scheduled Task Operator",
			"Create, inspect, update, delete and transition 7x24 scheduled tasks and their runs through MCP tools.",
			[]string{
				"autowonder.create_scheduled_task", "autowonder.list_scheduled_tasks", "autowonder.get_scheduled_task",
				"autowonder.update_scheduled_task", "autowonder.transition_scheduled_task", "autowonder.delete_scheduled_task",
				"autowonder.get_scheduled_task_run", "autowonder.list_scheduled_task_runs", "autowonder.add_scheduled_task_run_comment",
			}),
		mk("autowonder-workbench-create-workitem", "SquadForge 工作台智能新建工单",
			"在个人工作台通过 Chief 对话完成工单创建：收集目标、检索并查重、按需核对代码、生成草稿，经一次冻结参数确认后按既有 create_workitem 能力创建并可选指派与启动。",
			[]string{
				"autowonder.create_workitem", "autowonder.list_workitems", "autowonder.get_workitem",
				"autowonder.list_workitem_comments", "autowonder.add_workitem_comment", "autowonder.assign_workitem",
				"autowonder.list_squads", "autowonder.get_squad", "autowonder.list_agents", "autowonder.get_agent",
				"autowonder.list_repos", "autowonder.get_repo",
			}),
		mk("optimize-squad-workflow", "SquadForge 小队效率与成本优化",
			"Use when optimizing squad workflow efficiency, credits cost, repeated failures, conflicting configuration or stale memory. 小队效率、成本与异常优化。",
			[]string{
				"autowonder.list_squads", "autowonder.get_squad", "autowonder.list_workitems", "autowonder.get_workitem",
				"autowonder.get_delivery_recovery", "autowonder.get_dispatch_activities", "autowonder.get_dispatch_runtime_trace",
				"autowonder.get_dispatch_turn", "autowonder.get_dispatch_observation", "autowonder.get_dispatch_diagnostics",
				"autowonder.read_dispatch_diagnostic", "autowonder.get_agent", "autowonder.get_agent_version_status",
				"autowonder.get_agent_version", "autowonder.get_sdlc", "autowonder.get_skill",
				"autowonder.inspect_skill_package", "autowonder.search_memories", "autowonder.get_memory",
				"autowonder.get_workitem_delivery_progress", "autowonder.get_workitem_timeline",
				"autowonder.get_workitem_participants", "autowonder.get_executor_model_upgrade_policy",
			}),
		mk("initialize-autowonder-workspace", "SquadForge 工作空间初始化",
			"在 SquadForge Chief 中完成当前工作空间的初始化配置：初始化交付模板，引导配置项目变量、部署 Skill、仓库权限及执行器，直到具备创建工单交付的条件。",
			[]string{
				"autowonder.list_harness_templates", "autowonder.get_harness_template",
				"autowonder.prepare_workspace_onboarding", "autowonder.get_workspace_onboarding",
				"autowonder.preview_workspace_initialization", "autowonder.initialize_workspace",
				"autowonder.get_workspace_initialization", "autowonder.resume_workspace_initialization",
				"autowonder.preview_harness_initialization", "autowonder.initialize_harness",
				"autowonder.get_harness_initialization", "autowonder.resume_harness_initialization",
				"autowonder.preview_workspace_configuration", "autowonder.apply_workspace_configuration",
				"autowonder.get_workspace_configuration", "autowonder.resume_workspace_configuration",
				"autowonder.check_workspace_readiness",
			}),
	}
}

func (e *Engine) findPlatformSkill(id string) (*PlatformSkillVO, *result.BizError) {
	for i := range e.platformSkills {
		if e.platformSkills[i].ID == id {
			return &e.platformSkills[i], nil
		}
	}
	return nil, result.FromErrorDef(result.ErrSkillNotFound, http.StatusOK)
}

// --- Route Registration ---

func (e *Engine) registerMcpRoutes(reg *registry.Registry) {
	// McpController (6 routes in phase_6.json)
	handleRoute(reg, "mcp.McpController.stream:GET:/api/mcp", http.MethodGet, "/api/mcp", func(w http.ResponseWriter, r *http.Request) {
		e.handleMcpStream(w, r, "")
	})
	handleRoute(reg, "mcp.McpController.stream:GET:/api/mcp/rpc", http.MethodGet, "/api/mcp/rpc", func(w http.ResponseWriter, r *http.Request) {
		e.handleMcpStream(w, r, "")
	})
	handleRoute(reg, "mcp.McpController.listTools:GET:/api/mcp/tools", http.MethodGet, "/api/mcp/tools", e.handleMcpListTools)
	handleRoute(reg, "mcp.McpController.callTool:POST:/api/mcp/tools/call", http.MethodPost, "/api/mcp/tools/call", e.handleMcpCallTool)
	handleRoute(reg, "mcp.McpController.rpc:POST:/api/mcp", http.MethodPost, "/api/mcp", func(w http.ResponseWriter, r *http.Request) {
		e.handleMcpRPC(w, r, "")
	})
	handleRoute(reg, "mcp.McpController.rpc:POST:/api/mcp/rpc", http.MethodPost, "/api/mcp/rpc", func(w http.ResponseWriter, r *http.Request) {
		e.handleMcpRPC(w, r, "")
	})

	// Path-token variants (`/api/mcp/{pathToken}`, `/api/mcp/{pathToken}/`, `/api/mcp/{pathToken}/rpc`, `/api/mcp/{pathToken}/rpc/`)
	reg.MountPrefix("/api/mcp/aw", http.HandlerFunc(e.handlePathTokenMcp))

	// McpTokenController (5 routes in phase_6.json)
	handleRoute(reg, "mcp.McpTokenController.issue:POST:/api/mcp/tokens", http.MethodPost, "/api/mcp/tokens", e.handleMcpTokenIssue)
	handleRoute(reg, "mcp.McpTokenController.list:GET:/api/mcp/tokens", http.MethodGet, "/api/mcp/tokens", e.handleMcpTokenList)
	handleRoute(reg, "mcp.McpTokenController.tools:GET:/api/mcp/tokens/tools", http.MethodGet, "/api/mcp/tokens/tools", e.handleMcpTokenTools)
	handleRoute(reg, "mcp.McpTokenController.platformSkills:GET:/api/mcp/tokens/platform-skills", http.MethodGet, "/api/mcp/tokens/platform-skills", e.handleMcpTokenPlatformSkills)
	handleRoute(reg, "mcp.McpTokenController.revoke:DELETE:/api/mcp/tokens/{id}", http.MethodDelete, "/api/mcp/tokens/{id}", e.handleMcpTokenRevoke)
}

func (e *Engine) handlePathTokenMcp(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/api/mcp/")
	var pathToken string
	switch {
	case strings.HasSuffix(rel, "/rpc/"):
		pathToken = strings.TrimSuffix(rel, "/rpc/")
	case strings.HasSuffix(rel, "/rpc"):
		pathToken = strings.TrimSuffix(rel, "/rpc")
	case strings.HasSuffix(rel, "/"):
		pathToken = strings.TrimSuffix(rel, "/")
	default:
		pathToken = rel
	}
	if strings.Contains(pathToken, "/") || pathToken == "" {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		e.handleMcpStream(w, r, pathToken)
	case http.MethodPost:
		e.handleMcpRPC(w, r, pathToken)
	default:
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
	}
}

// --- McpTokenController Handlers ---

func (e *Engine) handleMcpTokenIssue(w http.ResponseWriter, r *http.Request) {
	p, be := requireAuth(r)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req CreateMcpTokenRequest
	if be := httpx.ReadOptionalJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "MCP Token"
	}
	rawBytes := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, rawBytes); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	tok := personalMcpPrefix + base64.RawURLEncoding.EncodeToString(rawBytes)
	tokHash := sha256Hex(tok)
	tokPrefix := tok
	if len(tokPrefix) > 16 {
		tokPrefix = tokPrefix[:16]
	}

	nowStr := nowSQL()
	res, err := e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO mcp_access_token (user_id, name, token_hash, token_prefix, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, 0)`,
		p.UserID, name, tokHash, tokPrefix, nowStr, nowStr, p.UserID, p.UserID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	id, _ := res.LastInsertId()
	result.WriteOK(w, IssuedMcpTokenVO{
		McpAccessTokenVO: McpAccessTokenVO{
			ID:          id,
			Name:        name,
			UserID:      p.UserID,
			TokenPrefix: tokPrefix,
			LastUsedAt:  nil,
			RevokedAt:   nil,
			GmtCreate:   formatDBTime(nowStr),
		},
		Token: tok,
	})
}

func (e *Engine) handleMcpTokenList(w http.ResponseWriter, r *http.Request) {
	p, be := requireAuth(r)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	rows, err := e.d.Store.Conn(r.Context()).QueryContext(
		r.Context(),
		`SELECT id, name, user_id, token_prefix, last_used_at, revoked_at, gmt_create
		 FROM mcp_access_token
		 WHERE user_id = ? AND is_deleted = 0
		 ORDER BY id DESC`,
		p.UserID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()
	list := make([]McpAccessTokenVO, 0)
	for rows.Next() {
		var item McpAccessTokenVO
		var lastUsed, revoked, created sql.NullString
		if err := rows.Scan(&item.ID, &item.Name, &item.UserID, &item.TokenPrefix, &lastUsed, &revoked, &created); err != nil {
			continue
		}
		item.LastUsedAt = formatNullTimePtr(lastUsed)
		item.RevokedAt = formatNullTimePtr(revoked)
		item.GmtCreate = formatDBTime(created.String)
		list = append(list, item)
	}
	result.WriteOK(w, list)
}

func (e *Engine) handleMcpTokenTools(w http.ResponseWriter, r *http.Request) {
	if _, be := requireAuth(r); be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK(w, e.listPersonalTools())
}

func (e *Engine) handleMcpTokenPlatformSkills(w http.ResponseWriter, r *http.Request) {
	if _, be := requireAuth(r); be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK(w, e.platformSkills)
}

func (e *Engine) handleMcpTokenRevoke(w http.ResponseWriter, r *http.Request) {
	p, be := requireAuth(r)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	id, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	res, err := e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE mcp_access_token
		 SET revoked_at = ?, gmt_modified = ?, modifier_id = ?, version = version + 1
		 WHERE id = ? AND user_id = ? AND revoked_at IS NULL AND is_deleted = 0`,
		nowSQL(), nowSQL(), p.UserID, id, p.UserID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	affected, _ := res.RowsAffected()
	if affected != 1 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrMcpTokenNotFound, http.StatusOK))
		return
	}
	result.WriteOK[any](w, nil)
}

// --- McpAccessTokenService Authentication ---

func (e *Engine) authenticateMcp(ctx context.Context, authHeader, pathOrQueryToken string) (*mcpPrincipal, *result.BizError) {
	tok := strings.TrimSpace(pathOrQueryToken)
	if tok == "" {
		if !strings.HasPrefix(authHeader, "Bearer ") {
			return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
		}
		tok = strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
	}
	if tok == "" {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	return e.authenticatePlainMcpToken(ctx, tok)
}

func (e *Engine) authenticatePlainMcpToken(ctx context.Context, tok string) (*mcpPrincipal, *result.BizError) {
	if e.d == nil || e.d.Store == nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}

	// 1. Dispatch MCP Token (`awdispatch_<jwt>`)
	if strings.HasPrefix(tok, dispatchMcpPrefix) {
		if e.d.JWT == nil {
			return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
		}
		uid, wsID, purpose, dispatchID, err := e.d.JWT.ParseScoped(strings.TrimPrefix(tok, dispatchMcpPrefix))
		if err != nil || purpose != dispatchMcpPurpose || uid <= 0 || wsID <= 0 || dispatchID <= 0 {
			return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
		}
		var tenantID int64
		var status string
		err = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT tenant_id, status FROM dispatch WHERE id = ? AND is_deleted = 0 LIMIT 1`,
			dispatchID,
		).Scan(&tenantID, &status)
		if err != nil || tenantID != wsID {
			return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
		}
		switch status {
		case "PACKAGING", "PENDING", "DISPATCHED", "ACKED", "RUNNING", "PAUSING":
		default:
			return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
		}
		lvl := accessReadWrite
		if liveLvl, be := resolveLiveWorkspaceAccess(ctx, e.d, wsID, uid); be == nil && liveLvl != "" {
			lvl = liveLvl
		}
		return &mcpPrincipal{
			WorkspaceID:    &wsID,
			UserID:         uid,
			TokenID:        -dispatchID,
			AccessLevel:    lvl,
			CredentialType: credDispatch,
		}, nil
	}

	// 2. Conversation MCP Token (`awconversation_<jwt>`)
	if strings.HasPrefix(tok, conversationMcpPrefix) {
		if e.d.JWT == nil {
			return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
		}
		jwtBody := strings.TrimPrefix(tok, conversationMcpPrefix)
		claims, err := e.d.JWT.ParseConversation(jwtBody)
		if err != nil {
			return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
		}
		if claims.Purpose == conversationTurnMcpPurpose {
			tc, err := e.d.JWT.ParseConversationTurn(jwtBody)
			if err != nil {
				return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
			}
			return e.validateConversationTurnExecution(ctx, tc.UserID, tc.WorkspaceID, tc.Scope)
		}
		if claims.Purpose != conversationMcpPurpose {
			return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
		}
		var ownerUID, agentID, agentVerID sql.NullInt64
		var channel, status string
		err = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT owner_user_id, agent_id, agent_version_id, channel, status
			 FROM agent_conversation
			 WHERE id = ? AND tenant_id = ? AND deleted_at IS NULL
			 LIMIT 1`,
			claims.ConversationID, claims.TenantID,
		).Scan(&ownerUID, &agentID, &agentVerID, &channel, &status)
		if err != nil || status != "ACTIVE" {
			return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
		}
		if !agentID.Valid || agentID.Int64 != claims.AgentID || !agentVerID.Valid || agentVerID.Int64 != claims.AgentVersionID {
			return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
		}
		isOwnerBound := channel == channelPlatformAssistant || channel == "PLATFORM" || channel == channelSquadWorkflow
		if isOwnerBound && (!ownerUID.Valid || ownerUID.Int64 != claims.UserID) {
			return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
		}
		ceiling := accessReadWrite
		if isOwnerBound || channel == channelPlatformIntelligence {
			ceiling = accessReadOnly
		}
		wsID := claims.TenantID
		return &mcpPrincipal{
			WorkspaceID:    &wsID,
			UserID:         claims.UserID,
			TokenID:        claims.ConversationID,
			AccessLevel:    ceiling,
			CredentialType: credConversation,
		}, nil
	}

	// 3. Personal MCP Token (`awmcp_<43-char-base64url>`)
	if !rePersonalMcpToken.MatchString(tok) {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	tokHash := sha256Hex(tok)
	var tokID, userID int64
	var revokedAt sql.NullString
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, user_id, revoked_at
		 FROM mcp_access_token
		 WHERE token_hash = ? AND is_deleted = 0
		 LIMIT 1`,
		tokHash,
	).Scan(&tokID, &userID, &revokedAt)
	if err != nil || revokedAt.Valid {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	var userStatus, isDeleted int
	var pwHash sql.NullString
	err = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT status, is_deleted, password_hash FROM user WHERE id = ? LIMIT 1`,
		userID,
	).Scan(&userStatus, &isDeleted, &pwHash)
	if err != nil || isDeleted != 0 || userStatus == 2 || (userStatus == 1 && (!pwHash.Valid || pwHash.String == "DEACTIVATED")) {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE mcp_access_token SET last_used_at = ? WHERE id = ? AND revoked_at IS NULL`,
		nowSQL(), tokID,
	)
	return &mcpPrincipal{
		WorkspaceID:    nil,
		UserID:         userID,
		TokenID:        tokID,
		AccessLevel:    "",
		CredentialType: credLongLived,
	}, nil
}

func (e *Engine) validateConversationTurnExecution(ctx context.Context, userID, workspaceID int64, scope jwt.ExecutionScope) (*mcpPrincipal, *result.BizError) {
	if userID <= 0 || workspaceID <= 0 || scope.ConversationID <= 0 || scope.TurnID <= 0 || scope.DispatchAttempt <= 0 || scope.ExecutorID <= 0 || scope.AgentID <= 0 || scope.AgentVersionID <= 0 {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	var userStatus, isDeleted int
	var pwHash sql.NullString
	if err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT status, is_deleted, password_hash FROM user WHERE id = ? LIMIT 1`,
		userID,
	).Scan(&userStatus, &isDeleted, &pwHash); err != nil || isDeleted != 0 || (userStatus == 1 && (!pwHash.Valid || pwHash.String == "DEACTIVATED")) {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}

	var ownerUID, agentID, agentVerID, execID sql.NullInt64
	var channel, convStatus string
	if err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT owner_user_id, agent_id, agent_version_id, executor_id, channel, status
		 FROM agent_conversation
		 WHERE id = ? AND tenant_id = ? AND deleted_at IS NULL
		 LIMIT 1`,
		scope.ConversationID, workspaceID,
	).Scan(&ownerUID, &agentID, &agentVerID, &execID, &channel, &convStatus); err != nil || convStatus != "ACTIVE" {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	if !agentID.Valid || agentID.Int64 != scope.AgentID || !agentVerID.Valid || agentVerID.Int64 != scope.AgentVersionID || !execID.Valid || execID.Int64 != scope.ExecutorID {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	isOwnerBound := channel == channelPlatformAssistant || channel == "PLATFORM" || channel == channelSquadWorkflow
	if isOwnerBound && (!ownerUID.Valid || ownerUID.Int64 != userID) {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}

	var direction, turnStatus string
	var subUID, dispAttempt sql.NullInt64
	if err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT direction, status, submitted_user_id, dispatch_attempt
		 FROM agent_conversation_turn
		 WHERE id = ? AND conversation_id = ? AND tenant_id = ?
		 LIMIT 1`,
		scope.TurnID, scope.ConversationID, workspaceID,
	).Scan(&direction, &turnStatus, &subUID, &dispAttempt); err != nil || direction != "IN" || turnStatus != "PROCESSING" || !subUID.Valid || subUID.Int64 != userID || !dispAttempt.Valid || int(dispAttempt.Int64) != scope.DispatchAttempt {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}

	ceiling := accessReadWrite
	if isOwnerBound || channel == channelPlatformIntelligence {
		ceiling = accessReadOnly
	}
	wsCopy := workspaceID
	scopeCopy := scope
	return &mcpPrincipal{
		WorkspaceID:    &wsCopy,
		UserID:         userID,
		TokenID:        scope.ConversationID,
		AccessLevel:    ceiling,
		CredentialType: credConversation,
		ExecutionScope: &scopeCopy,
	}, nil
}

// --- McpController Handlers ---

func isCorsRequest(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return true
	}
	reqScheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		reqScheme = "https"
	}
	reqHost := r.Host
	if fwdHost := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); fwdHost != "" {
		reqHost = fwdHost
	}
	return !strings.EqualFold(u.Scheme, reqScheme) || !strings.EqualFold(normalizeHostPort(u.Scheme, u.Host), normalizeHostPort(reqScheme, reqHost))
}

func normalizeHostPort(scheme, hostport string) string {
	h := strings.ToLower(strings.TrimSpace(hostport))
	if scheme == "http" && !strings.Contains(h, ":") {
		return h + ":80"
	}
	if scheme == "https" && !strings.Contains(h, ":") {
		return h + ":443"
	}
	if scheme == "http" && strings.HasSuffix(h, ":80") {
		return h
	}
	if scheme == "https" && strings.HasSuffix(h, ":443") {
		return h
	}
	return h
}

func resolveMcpTokenParam(r *http.Request, pathToken string) string {
	if strings.TrimSpace(pathToken) != "" {
		return strings.TrimSpace(pathToken)
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
}

func (e *Engine) handleMcpStream(w http.ResponseWriter, r *http.Request, pathToken string) {
	if isCorsRequest(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	tok := resolveMcpTokenParam(r, pathToken)
	_, be := e.authenticateMcp(r.Context(), r.Header.Get("Authorization"), tok)
	if be != nil {
		rejected := be.Code == result.ErrUnauthorized.Code
		status := http.StatusInternalServerError
		if rejected {
			status = http.StatusUnauthorized
			w.Header().Set("WWW-Authenticate", "Bearer")
		}
		loc := i18n.ParseAcceptLanguage(r.Header.Get("Accept-Language"))
		env := result.Fail[any](be, loc)
		result.WriteJSON(w, status, env)
		return
	}

	flusher, ok := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream;charset=UTF-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ":connected\n\n")
	if ok {
		flusher.Flush()
	}

	// Short test probe mode when X-Mcp-Stream-Probe=1 is passed or client cancels context
	if r.Header.Get("X-Mcp-Stream-Probe") == "1" {
		return
	}

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	lifetime := time.NewTimer(5 * time.Minute)
	defer lifetime.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-lifetime.C:
			return
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ":heartbeat\n\n"); err != nil {
				return
			}
			if ok {
				flusher.Flush()
			}
		}
	}
}

func (e *Engine) handleMcpListTools(w http.ResponseWriter, r *http.Request) {
	principal, be := e.authenticateMcp(r.Context(), r.Header.Get("Authorization"), r.URL.Query().Get("token"))
	if be != nil {
		if be.Code == result.ErrUnauthorized.Code {
			w.Header().Set("WWW-Authenticate", "Bearer")
		}
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK(w, e.listToolsForPrincipal(r.Context(), principal))
}

func (e *Engine) handleMcpCallTool(w http.ResponseWriter, r *http.Request) {
	principal, be := e.authenticateMcp(r.Context(), r.Header.Get("Authorization"), r.URL.Query().Get("token"))
	if be != nil {
		if be.Code == result.ErrUnauthorized.Code {
			w.Header().Set("WWW-Authenticate", "Bearer")
		}
		result.WriteError(w, r, be)
		return
	}
	var req McpToolCallRequest
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	out, be := e.callMcpTool(r.Context(), principal, req.Name, req.Arguments)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK(w, out)
}

func acceptsEventStreamOnly(accept string) bool {
	s := strings.ToLower(strings.TrimSpace(accept))
	if s == "" {
		return false
	}
	parts := strings.Split(s, ",")
	acceptsJSON := false
	acceptsSSE := false
	for _, part := range parts {
		mt := strings.TrimSpace(strings.Split(part, ";")[0])
		switch mt {
		case "application/json", "application/*", "*/*":
			acceptsJSON = true
		}
		switch mt {
		case "text/event-stream", "text/*", "*/*":
			if mt == "text/event-stream" {
				acceptsSSE = true
			}
		}
	}
	return acceptsSSE && !acceptsJSON
}

func (e *Engine) handleMcpRPC(w http.ResponseWriter, r *http.Request, pathToken string) {
	tok := resolveMcpTokenParam(r, pathToken)
	var reqMap map[string]any
	if be := httpx.ReadJSON(r, &reqMap); be != nil {
		result.WriteError(w, r, be)
		return
	}

	id, hasID := reqMap["id"]
	if !hasID {
		// JSON-RPC 2.0 notification (e.g. `notifications/initialized`)
		if _, be := e.authenticateMcp(r.Context(), r.Header.Get("Authorization"), tok); be != nil {
			if be.Code == result.ErrUnauthorized.Code {
				w.Header().Set("WWW-Authenticate", "Bearer")
			}
			result.WriteError(w, r, be)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		return
	}

	loc := i18n.ParseAcceptLanguage(r.Header.Get("Accept-Language"))
	rpcResp := e.executeMcpRPC(r.Context(), loc, r.Header.Get("Authorization"), tok, id, reqMap)

	if acceptsEventStreamOnly(r.Header.Get("Accept")) {
		raw, _ := json.Marshal(rpcResp)
		w.Header().Set("Content-Type", "text/event-stream;charset=UTF-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data:"))
		_, _ = w.Write(raw)
		_, _ = w.Write([]byte("\n\n"))
		return
	}
	w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(rpcResp)
}

func (e *Engine) executeMcpRPC(ctx context.Context, loc i18n.Locale, authHeader, tok string, id any, reqMap map[string]any) McpRpcResponse {
	principal, be := e.authenticateMcp(ctx, authHeader, tok)
	if be != nil {
		return bizErrToRpcResponse(id, be, loc)
	}

	method, _ := reqMap["method"].(string)
	switch method {
	case "initialize":
		return mcpRpcOK(id, map[string]any{
			"protocolVersion": "2025-06-18",
			"serverInfo": map[string]any{
				"name":    "squadforge",
				"version": "1.0.0",
			},
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
		})

	case "tools/list":
		return mcpRpcOK(id, map[string]any{
			"tools": e.listToolsForPrincipal(ctx, principal),
		})

	case "tools/call":
		params, _ := reqMap["params"].(map[string]any)
		if params == nil {
			params = map[string]any{}
		}
		toolName, _ := params["name"].(string)
		var toolArgs map[string]any
		if rawArgs, ok := params["arguments"].(map[string]any); ok {
			toolArgs = rawArgs
		} else {
			toolArgs = map[string]any{}
		}
		val, be := e.callMcpTool(ctx, principal, toolName, toolArgs)
		if be != nil {
			return bizErrToRpcResponse(id, be, loc)
		}
		structured := wrapSliceAsItems(val)
		textBytes, _ := json.Marshal(structured)
		return mcpRpcOK(id, map[string]any{
			"content": []map[string]any{
				{
					"type": "text",
					"text": string(textBytes),
				},
			},
			"structuredContent": structured,
			"isError":           false,
		})

	default:
		return mcpRpcFail(id, -32601, "Method not found")
	}
}

func bizErrToRpcResponse(id any, be *result.BizError, loc i18n.Locale) McpRpcResponse {
	code := -32000
	if be.Code == result.ErrSystemError.Code {
		code = -32603
	}
	msg := be.Diagnostic
	if be.MessageKey != "" {
		msg = i18n.Render(be.MessageKey, be.Args, be.Diagnostic, loc)
	}
	return mcpRpcFail(id, code, msg)
}

func wrapSliceAsItems(val any) any {
	if val == nil {
		return map[string]any{}
	}
	rv := reflect.ValueOf(val)
	if rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array {
		if rv.IsNil() {
			return map[string]any{"items": []any{}}
		}
		return map[string]any{"items": val}
	}
	return val
}
