package phase4

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/google/uuid"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/clispec"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const (
	clientKindQoderCLI   = "QODER_CLI"
	clientKindQoderCNCLI = "QODER_CN_CLI"
	providerQoder        = "qoder"
	providerQoderCN      = "qodercn"
	providerClaude       = "claude"
	providerCodex        = "codex"
	providerCursor       = "cursor"

	memoryModePlatform      = "platform"
	memoryModeProviderLocal = "provider-local"
	memoryModeNone          = "none"

	defaultModel           = "qmodel_latest"
	autoModel              = "auto"
	ultimateModel          = "ultimate"
	defaultContextWindow   = "260000"
	defaultReasoningEffort = "medium"

	osPosix         = "posix"
	osWindows       = "windows"
	shellBash       = "bash"
	shellPowerShell = "powershell"

	psUTF8Preamble = "[Console]::OutputEncoding = [System.Text.Encoding]::UTF8; $OutputEncoding = [System.Text.Encoding]::UTF8; "
)

var (
	safeShellArgRe   = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)
	stableSemverRe   = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	policyModelIDRe  = regexp.MustCompile(`^[A-Za-z0-9_.:/+-]+$`)
	fallbackModelIDs = []ModelCatalogItemVO{
		{ID: "auto", Name: "Auto (default)"},
		{ID: "ultimate", Name: "Ultimate"},
		{ID: "performance", Name: "Performance"},
		{ID: "efficient", Name: "Efficient"},
		{ID: "lite", Name: "Lite"},
		{ID: "qmodel_38max", Name: "Qwen3.8-Max"},
		{ID: "qfmodel", Name: "Qwen3.8-Flash"},
		{ID: "qmodel_latest", Name: "Qwen3.7-Max"},
		{ID: "qmodel", Name: "Qwen3.7-Plus"},
		{ID: "kmodel_latest", Name: "Kimi-K3"},
		{ID: "kmodel", Name: "Kimi-K2.7-Code"},
		{ID: "gmodel", Name: "GLM-5.3"},
		{ID: "gfmodel", Name: "GLM-5.3-Flash"},
		{ID: "dmodel", Name: "DeepSeek-V4-Pro"},
		{ID: "dfmodel", Name: "DeepSeek-V4-Flash"},
		{ID: "mmodel", Name: "MiniMax-M3"},
	}
	allowedMemoryModes      = []string{memoryModePlatform, memoryModeProviderLocal, memoryModeNone}
	allowedContextWindows   = []string{"1000000", "400000", "260000"}
	allowedReasoningEfforts = []string{"max", "xhigh", "high", "medium", "low", "none"}
)

// --- DTOs ---

type ModelUpgradeLevel struct {
	EntryCount *int   `json:"entryCount"`
	Model      string `json:"model"`
}

type ModelUpgradePolicy struct {
	Enabled bool                `json:"enabled"`
	Levels  []ModelUpgradeLevel `json:"levels"`
}

type StoredLaunchConfig struct {
	ModelUpgradePolicy      *ModelUpgradePolicy `json:"modelUpgradePolicy,omitempty"`
	Model                   *string             `json:"model,omitempty"`
	ReasoningEffort         *string             `json:"reasoningEffort,omitempty"`
	ContextWindow           *string             `json:"contextWindow,omitempty"`
	MemoryMode              *string             `json:"memoryMode,omitempty"`
	MaxConcurrentDispatches *int                `json:"maxConcurrentDispatches,omitempty"`
	RuntimeLauncher         *string             `json:"runtimeLauncher,omitempty"`
	RuntimeVersion          *string             `json:"runtimeVersion,omitempty"`
	RuntimeVersionPinned    *bool               `json:"runtimeVersionPinned,omitempty"`
	WorkspaceRoot           *string             `json:"workspaceRoot,omitempty"`
	DaemonName              *string             `json:"daemonName,omitempty"`
	Debug                   *bool               `json:"debug,omitempty"`
}

type ExecutorLaunchConfigVO struct {
	Model                   *string             `json:"model"`
	ReasoningEffort         *string             `json:"reasoningEffort"`
	ContextWindow           *string             `json:"contextWindow"`
	MemoryMode              *string             `json:"memoryMode"`
	MaxConcurrentDispatches *int                `json:"maxConcurrentDispatches"`
	RuntimeLauncher         *string             `json:"runtimeLauncher,omitempty"`
	RuntimeVersion          *string             `json:"runtimeVersion"`
	RuntimeVersionPinned    *bool               `json:"runtimeVersionPinned"`
	WorkspaceRoot           *string             `json:"workspaceRoot"`
	DaemonName              *string             `json:"daemonName"`
	Debug                   *bool               `json:"debug"`
	ModelUpgradePolicy      *ModelUpgradePolicy `json:"modelUpgradePolicy"`
	Version                 int                 `json:"version"`
}

type IssuedExecutorVO struct {
	ID                      int64   `json:"id"`
	AgentID                 int64   `json:"agentId"`
	Name                    string  `json:"name"`
	Token                   *string `json:"token"`
	ClientKind              string  `json:"clientKind"`
	MemoryMode              string  `json:"memoryMode"`
	MaxConcurrentDispatches int     `json:"maxConcurrentDispatches"`
	Model                   *string `json:"model"`
	ReasoningEffort         *string `json:"reasoningEffort"`
	ContextWindow           *string `json:"contextWindow"`
	ConfigVersion           int     `json:"configVersion"`
}

type ExecutorUpdateVO struct {
	TaskID         int64   `json:"taskId"`
	RequestID      string  `json:"requestId"`
	Status         string  `json:"status"`
	CurrentVersion *string `json:"currentVersion"`
	TargetVersion  string  `json:"targetVersion"`
	AttemptCount   int     `json:"attemptCount"`
	MaxAttempts    int     `json:"maxAttempts"`
	LastError      *string `json:"lastError"`
	Source         string  `json:"source"`
	RequestedAt    *string `json:"requestedAt"`
	NextAttemptAt  *string `json:"nextAttemptAt"`
	CompletedAt    *string `json:"completedAt"`
}

type ExecutorUpdateSkipVO struct {
	ExecutorID   int64  `json:"executorId"`
	ExecutorName string `json:"executorName"`
	Reason       string `json:"reason"`
	ReasonCode   string `json:"reasonCode"`
}

type ExecutorUpdateAllResultVO struct {
	TargetVersion   string                 `json:"targetVersion"`
	Total           int                    `json:"total"`
	Scheduled       int                    `json:"scheduled"`
	AlreadyUpToDate int                    `json:"alreadyUpToDate"`
	Skipped         []ExecutorUpdateSkipVO `json:"skipped"`
}

type ExecutorVO struct {
	ID                     int64             `json:"id"`
	AgentID                int64             `json:"agentId"`
	AgentName              *string           `json:"agentName"`
	Name                   string            `json:"name"`
	Status                 string            `json:"status"`
	ClientKind             *string           `json:"clientKind"`
	LastConnectIP          *string           `json:"lastConnectIp"`
	LastConnectHostname    *string           `json:"lastConnectHostname"`
	LastHeartbeat          *string           `json:"lastHeartbeat"`
	LastStartedAt          *string           `json:"lastStartedAt"`
	Version                *string           `json:"version"`
	Model                  *string           `json:"model"`
	ModelName              *string           `json:"modelName"`
	GmtCreate              *string           `json:"gmtCreate"`
	RestartSupported       bool              `json:"restartSupported"`
	UpdateRestartSupported bool              `json:"updateRestartSupported"`
	LaunchCommandSupported bool              `json:"launchCommandSupported"`
	RestartPolicySupported bool              `json:"restartPolicySupported"`
	Restart                map[string]any    `json:"restart"`
	UpgradeSupported       bool              `json:"upgradeSupported"`
	UpgradeAvailable       bool              `json:"upgradeAvailable"`
	VersionComparable      bool              `json:"versionComparable"`
	TargetVersion          string            `json:"targetVersion"`
	Update                 *ExecutorUpdateVO `json:"update"`
	SquadIDs               []int64           `json:"squadIds"`
	SquadNames             []string          `json:"squadNames"`
}

type ExecutorLaunchCommandVO struct {
	ExecutorID              int64   `json:"executorId"`
	ClientKind              string  `json:"clientKind"`
	Provider                string  `json:"provider"`
	RuntimeLauncher         string  `json:"runtimeLauncher"`
	MemoryMode              string  `json:"memoryMode"`
	MaxConcurrentDispatches int     `json:"maxConcurrentDispatches"`
	Model                   *string `json:"model"`
	ReasoningEffort         *string `json:"reasoningEffort"`
	ContextWindow           *string `json:"contextWindow"`
	WsURL                   string  `json:"wsUrl"`
	RuntimeVersion          string  `json:"runtimeVersion"`
	WorkspaceRoot           *string `json:"workspaceRoot"`
	DaemonName              *string `json:"daemonName"`
	OS                      string  `json:"os"`
	Debug                   bool    `json:"debug"`
	Shell                   *string `json:"shell"`
	Command                 string  `json:"command"`
	RustCommand             string  `json:"rustCommand"`
	NpmCommand              string  `json:"npmCommand"`
}

type ModelCatalogItemVO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ProviderModelCatalogVO struct {
	Provider         string               `json:"provider"`
	Models           []ModelCatalogItemVO `json:"models"`
	LastSuccessfulAt *string              `json:"lastSuccessfulAt"`
}

type RuntimeAutoUpdateVO struct {
	ExecutorAutoUpdateEnabled bool   `json:"executorAutoUpdateEnabled"`
	TargetVersion             string `json:"targetVersion"`
}

// --- Route Registration (19 routes) ---

func (e *Engine) registerExecutorRoutes(reg *registry.Registry) {
	route(reg, "executor.ExecutorController.restart:POST:/api/executors/{id}/restart", http.MethodPost, "/api/executors/{id}/restart", e.handleExecutorRestart)
	route(reg, "executor.ExecutorController.update:POST:/api/executors/{id}/update", http.MethodPost, "/api/executors/{id}/update", e.handleExecutorUpdate)
	route(reg, "executor.ExecutorController.updateAll:POST:/api/executors/update-all", http.MethodPost, "/api/executors/update-all", e.handleExecutorUpdateAll)
	route(reg, "executor.ExecutorController.create:POST:/api/agents/{agentId}/executors", http.MethodPost, "/api/agents/{agentId}/executors", e.handleExecutorCreate)
	route(reg, "executor.ExecutorController.list:GET:/api/agents/{agentId}/executors", http.MethodGet, "/api/agents/{agentId}/executors", e.handleExecutorListByAgent)
	route(reg, "executor.ExecutorController.listAll:GET:/api/executors", http.MethodGet, "/api/executors", e.handleExecutorListAll)
	route(reg, "executor.ExecutorController.getModelCatalog:GET:/api/executor-model-catalogs/{provider}", http.MethodGet, "/api/executor-model-catalogs/{provider}", e.handleGetModelCatalog)
	route(reg, "executor.ExecutorController.getToken:GET:/api/executors/{id}/token", http.MethodGet, "/api/executors/{id}/token", e.handleExecutorGetToken)
	route(reg, "executor.ExecutorController.getLaunchConfig:GET:/api/executors/{id}/launch-config", http.MethodGet, "/api/executors/{id}/launch-config", e.handleExecutorGetLaunchConfig)
	route(reg, "executor.ExecutorController.getModelUpgradePolicy:GET:/api/executors/{id}/model-upgrade-policy", http.MethodGet, "/api/executors/{id}/model-upgrade-policy", e.handleExecutorGetModelUpgradePolicy)
	route(reg, "executor.ExecutorController.updateModelUpgradePolicy:PUT:/api/executors/{id}/model-upgrade-policy", http.MethodPut, "/api/executors/{id}/model-upgrade-policy", e.handleExecutorUpdateModelUpgradePolicy)
	route(reg, "executor.ExecutorController.updateLaunchConfig:PUT:/api/executors/{id}/launch-config", http.MethodPut, "/api/executors/{id}/launch-config", e.handleExecutorUpdateLaunchConfig)
	route(reg, "executor.ExecutorController.buildLaunchCommand:POST:/api/executors/{id}/launch-command", http.MethodPost, "/api/executors/{id}/launch-command", e.handleExecutorBuildLaunchCommand)
	route(reg, "executor.ExecutorController.saveLaunchCommand:PUT:/api/executors/{id}/launch-command", http.MethodPut, "/api/executors/{id}/launch-command", e.handleExecutorSaveLaunchCommand)
	route(reg, "executor.ExecutorController.previewLaunchCommand:POST:/api/executors/{id}/launch-command/preview", http.MethodPost, "/api/executors/{id}/launch-command/preview", e.handleExecutorPreviewLaunchCommand)
	route(reg, "executor.ExecutorController.applyLaunchCommand:POST:/api/executors/{id}/launch-command/apply", http.MethodPost, "/api/executors/{id}/launch-command/apply", e.handleExecutorApplyLaunchCommand)
	route(reg, "executor.ExecutorController.delete:DELETE:/api/executors/{id}", http.MethodDelete, "/api/executors/{id}", e.handleExecutorDelete)

	route(reg, "executor.DaemonExecutorEnvironmentController.environmentVariables:GET:/api/daemon/executors/{executorId}/environment-variables", http.MethodGet, "/api/daemon/executors/{executorId}/environment-variables", e.handleDaemonExecutorEnvVars)
	route(reg, "executor.PlatformRuntimeAutoUpdateController.view:GET:/api/platform/runtime-auto-update", http.MethodGet, "/api/platform/runtime-auto-update", e.handlePlatformRuntimeAutoUpdateView)
}

// --- Handlers ---

type createExecutorReq struct {
	Name                    string  `json:"name"`
	ClientKind              string  `json:"clientKind"`
	MemoryMode              *string `json:"memoryMode"`
	Model                   *string `json:"model"`
	ReasoningEffort         *string `json:"reasoningEffort"`
	ContextWindow           *string `json:"contextWindow"`
	MaxConcurrentDispatches *int    `json:"maxConcurrentDispatches"`
}

type updateLaunchConfigReq struct {
	Version                 *int                `json:"version"`
	ClientKind              *string             `json:"clientKind"`
	MemoryMode              *string             `json:"memoryMode"`
	Model                   *string             `json:"model"`
	ReasoningEffort         *string             `json:"reasoningEffort"`
	ContextWindow           *string             `json:"contextWindow"`
	MaxConcurrentDispatches *int                `json:"maxConcurrentDispatches"`
	ModelUpgradePolicy      *ModelUpgradePolicy `json:"modelUpgradePolicy"`
	RuntimeLauncher         *string             `json:"runtimeLauncher"`
	RuntimeVersion          *string             `json:"runtimeVersion"`
	WorkspaceRoot           *string             `json:"workspaceRoot"`
	DaemonName              *string             `json:"daemonName"`
	Debug                   *bool               `json:"debug"`
}

func (e *Engine) handleExecutorCreate(w http.ResponseWriter, r *http.Request) {
	p, tenantID, bizErr := e.requireWorkspace(r, "READ_WRITE", "创建执行器")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	agentID, bizErr := httpx.PathInt64(r, "agentId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req createExecutorReq
	if bizErr := httpx.ReadJSON(r, &req); bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrExecutorNameRequired, http.StatusOK))
		return
	}
	kind, bizErr := requireCreatableClientKind(req.ClientKind, result.ErrExecutorClientKindInvalid)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	explicitModel := req.Model != nil && strings.TrimSpace(*req.Model) != ""
	cfg, bizErr := e.resolveLaunchConfigValues(tenantID, kind, req.MemoryMode, req.Model, req.ReasoningEffort, req.ContextWindow, explicitModel)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	maxConc, bizErr := resolveMaxConcurrent(req.MaxConcurrentDispatches)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	cfg.MaxConcurrentDispatches = &maxConc
	cfgJSON := mustJSON(cfg)
	now := nowDBString()

	var execID int64
	var plainTok string
	txErr := e.d.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		res, err := e.d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`INSERT INTO executor (tenant_id, agent_id, name, status, client_kind, launch_config, config_version, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted)
			 VALUES (?, ?, ?, 'OFFLINE', ?, ?, 1, ?, ?, ?, ?, 0)`,
			tenantID, agentID, name, kind, cfgJSON, now, now, p.UserID, p.UserID,
		)
		if err != nil {
			return err
		}
		execID, err = res.LastInsertId()
		if err != nil {
			return err
		}
		var tokRef string
		plainTok, tokRef, err = e.issueExecutorToken(execID)
		if err != nil {
			return err
		}
		_, err = e.d.Store.Conn(txCtx).ExecContext(txCtx, `UPDATE executor SET token_ref = ? WHERE id = ?`, tokRef, execID)
		return err
	})
	if txErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}

	var tokenPtr *string
	if p.IsAdmin || strings.EqualFold(p.WorkspaceRole, "ADMIN") {
		tokenPtr = &plainTok
	}
	memMode := memoryModePlatform
	if cfg.MemoryMode != nil {
		memMode = *cfg.MemoryMode
	}
	result.WriteOK(w, IssuedExecutorVO{
		ID:                      execID,
		AgentID:                 agentID,
		Name:                    name,
		Token:                   tokenPtr,
		ClientKind:              kind,
		MemoryMode:              memMode,
		MaxConcurrentDispatches: maxConc,
		Model:                   cfg.Model,
		ReasoningEffort:         cfg.ReasoningEffort,
		ContextWindow:           cfg.ContextWindow,
		ConfigVersion:           1,
	})
}

func (e *Engine) handleExecutorGetToken(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "ADMIN", "获取执行器令牌")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	tok, bizErr := e.getExecutorTokenForTenant(r.Context(), id, tenantID)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	result.WriteOK(w, tok)
}

func (e *Engine) getExecutorTokenForTenant(ctx context.Context, id, tenantID int64) (string, *result.BizError) {
	var tokenRef sql.NullString
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT token_ref FROM executor WHERE id = ? AND tenant_id = ? AND is_deleted = 0 LIMIT 1`,
		id, tenantID,
	).Scan(&tokenRef)
	if err != nil {
		return "", result.FromErrorDef(result.ErrExecutorNotFound, http.StatusOK)
	}
	plain := e.resolveExecutorToken(tokenRef.String)
	if strings.TrimSpace(plain) == "" {
		return "", result.FromErrorDef(result.ErrExecutorTokenNotRetrievable, http.StatusOK)
	}
	return plain, nil
}

func (e *Engine) handleExecutorListByAgent(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看执行器")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	agentID, bizErr := httpx.PathInt64(r, "agentId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	list, err := e.queryExecutors(r.Context(), tenantID, &agentID, nil)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	result.WriteOK(w, list)
}

func (e *Engine) handleExecutorListAll(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看执行器")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	squadIDs := parseSquadIDsQuery(r)
	list, err := e.queryExecutors(r.Context(), tenantID, nil, squadIDs)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	result.WriteOK(w, list)
}

func parseSquadIDsQuery(r *http.Request) []int64 {
	var out []int64
	for _, raw := range r.URL.Query()["squadIds"] {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if id, err := strconv.ParseInt(part, 10, 64); err == nil && id > 0 {
				out = append(out, id)
			}
		}
	}
	return out
}

type executorDBRow struct {
	ID                  int64
	TenantID            int64
	AgentID             int64
	AgentName           sql.NullString
	Name                string
	TokenRef            sql.NullString
	Status              string
	LastHeartbeat       sql.NullString
	LastStartedAt       sql.NullString
	LastConnectIP       sql.NullString
	LastConnectHostname sql.NullString
	ClientKind          sql.NullString
	LaunchConfig        sql.NullString
	ConfigVersion       int
	GmtCreate           sql.NullString
}

func (e *Engine) loadExecutorRow(ctx context.Context, id, tenantID int64) (*executorDBRow, *result.BizError) {
	var row executorDBRow
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT e.id, e.tenant_id, e.agent_id, a.name, e.name, e.token_ref, e.status,
		        e.last_heartbeat, e.last_started_at, e.last_connect_ip, e.last_connect_hostname,
		        e.client_kind, e.launch_config, e.config_version, e.gmt_create
		 FROM executor e
		 LEFT JOIN agent a ON a.id = e.agent_id AND a.is_deleted = 0
		 WHERE e.id = ? AND e.tenant_id = ? AND e.is_deleted = 0 LIMIT 1`,
		id, tenantID,
	).Scan(
		&row.ID, &row.TenantID, &row.AgentID, &row.AgentName, &row.Name, &row.TokenRef, &row.Status,
		&row.LastHeartbeat, &row.LastStartedAt, &row.LastConnectIP, &row.LastConnectHostname,
		&row.ClientKind, &row.LaunchConfig, &row.ConfigVersion, &row.GmtCreate,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrExecutorNotFound, http.StatusOK)
	}
	if row.ConfigVersion <= 0 {
		row.ConfigVersion = 1
	}
	return &row, nil
}

func (e *Engine) queryExecutors(ctx context.Context, tenantID int64, agentID *int64, squadIDs []int64) ([]ExecutorVO, error) {
	query := `SELECT e.id, e.tenant_id, e.agent_id, a.name, e.name, e.token_ref, e.status,
	                 e.last_heartbeat, e.last_started_at, e.last_connect_ip, e.last_connect_hostname,
	                 e.client_kind, e.launch_config, e.config_version, e.gmt_create
	          FROM executor e
	          LEFT JOIN agent a ON a.id = e.agent_id AND a.is_deleted = 0
	          WHERE e.tenant_id = ? AND e.is_deleted = 0`
	args := []any{tenantID}
	if agentID != nil {
		query += ` AND e.agent_id = ?`
		args = append(args, *agentID)
	}
	if len(squadIDs) > 0 {
		placeholders := make([]string, len(squadIDs))
		for i, sid := range squadIDs {
			placeholders[i] = "?"
			args = append(args, sid)
		}
		query += ` AND EXISTS (SELECT 1 FROM squad_member sm JOIN squad s ON s.id = sm.squad_id AND s.is_deleted = 0 WHERE sm.tenant_id = e.tenant_id AND sm.agent_id = e.agent_id AND sm.squad_id IN (` + strings.Join(placeholders, ",") + `))`
	}
	query += ` ORDER BY e.id DESC`

	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rawRows []executorDBRow
	for rows.Next() {
		var r executorDBRow
		if err := rows.Scan(
			&r.ID, &r.TenantID, &r.AgentID, &r.AgentName, &r.Name, &r.TokenRef, &r.Status,
			&r.LastHeartbeat, &r.LastStartedAt, &r.LastConnectIP, &r.LastConnectHostname,
			&r.ClientKind, &r.LaunchConfig, &r.ConfigVersion, &r.GmtCreate,
		); err != nil {
			return nil, err
		}
		rawRows = append(rawRows, r)
	}

	out := make([]ExecutorVO, 0, len(rawRows))
	targetVer := e.targetRuntimeVersion()
	for _, r := range rawRows {
		pres := e.presence.State(r.ID)
		statusStr := "OFFLINE"
		if pres.Online {
			statusStr = "ONLINE"
		}
		var verPtr, modelPtr, modelNamePtr *string
		if pres.Version != "" {
			v := pres.Version
			verPtr = &v
		}
		if pres.Model != "" {
			m := pres.Model
			modelPtr = &m
			if prov := providerForClientKind(r.ClientKind.String); prov != "" {
				if mName := e.lookupModelDisplayName(tenantID, prov, m); mName != "" {
					modelNamePtr = &mName
				}
			}
		}
		cmp, comparable := compareSemver(pres.Version, targetVer)
		sids, snames := e.lookupAgentSquads(ctx, tenantID, r.AgentID)
		vo := ExecutorVO{
			ID:                     r.ID,
			AgentID:                r.AgentID,
			AgentName:              nullStringPtr(r.AgentName),
			Name:                   r.Name,
			Status:                 statusStr,
			ClientKind:             nullStringPtr(r.ClientKind),
			LastConnectIP:          nullStringPtr(r.LastConnectIP),
			LastConnectHostname:    nullStringPtr(r.LastConnectHostname),
			LastHeartbeat:          nullTimeISO(r.LastHeartbeat),
			LastStartedAt:          nullTimeISO(r.LastStartedAt),
			Version:                verPtr,
			Model:                  modelPtr,
			ModelName:              modelNamePtr,
			GmtCreate:              nullTimeISO(r.GmtCreate),
			RestartSupported:       pres.Features["EXECUTOR_RESTART_V1"],
			UpdateRestartSupported: pres.Features["EXECUTOR_UPDATE_RESTART_V1"],
			LaunchCommandSupported: pres.Features["EXECUTOR_LAUNCH_COMMAND_V1"],
			RestartPolicySupported: pres.Features["EXECUTOR_RESTART_POLICY_V1"],
			Restart:                e.readRestartStatus(r.ID),
			UpgradeSupported:       pres.Features["EXECUTOR_UPDATE_V1"],
			UpgradeAvailable:       comparable && cmp < 0,
			VersionComparable:      comparable,
			TargetVersion:          targetVer,
			Update:                 e.loadLatestExecutorUpdateVO(ctx, tenantID, r.ID),
			SquadIDs:               sids,
			SquadNames:             snames,
		}
		out = append(out, vo)
	}
	return out, nil
}

func (e *Engine) lookupAgentSquads(ctx context.Context, tenantID, agentID int64) ([]int64, []string) {
	ids := make([]int64, 0)
	names := make([]string, 0)
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT s.id, s.name FROM squad_member sm
		 JOIN squad s ON s.id = sm.squad_id AND s.tenant_id = sm.tenant_id AND s.is_deleted = 0
		 WHERE sm.tenant_id = ? AND sm.agent_id = ? ORDER BY s.id ASC`,
		tenantID, agentID,
	)
	if err != nil {
		return ids, names
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name string
		if rows.Scan(&id, &name) == nil {
			ids = append(ids, id)
			names = append(names, name)
		}
	}
	return ids, names
}

func (e *Engine) handleExecutorDelete(w http.ResponseWriter, r *http.Request) {
	p, tenantID, bizErr := e.requireWorkspace(r, "READ_WRITE", "删除执行器")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	row, bizErr := e.loadExecutorRow(r.Context(), id, tenantID)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	now := nowDBString()
	_, err := e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE executor SET is_deleted = 1, modifier_id = ?, gmt_modified = ? WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		p.UserID, now, id, tenantID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	if e.d.KV != nil {
		e.d.KV.SetNX(fmt.Sprintf("exec:deleted:%d", id), "1", 24*time.Hour)
	}
	e.presence.Unregister(id, row.AgentID)
	if sess := e.sessions.FindByExecutorID(id); sess != nil {
		sess.Close()
	}
	if e.d.KV != nil {
		e.d.KV.Publish(broadcastChannel, fmt.Sprintf(`{"type":"SESSION_CLOSE","executorId":%d}`, id))
	}
	result.WriteOK[any](w, nil)
}

// --- Model Catalog ---

type catalogSnapshot struct {
	TenantID         int64                `json:"tenantId"`
	Provider         string               `json:"provider"`
	Models           []ModelCatalogItemVO `json:"models"`
	SourceExecutorID int64                `json:"sourceExecutorId"`
	LastSuccessfulAt string               `json:"lastSuccessfulAt"`
}

func catalogSnapshotKey(tenantID int64, provider string) string {
	return fmt.Sprintf("model-catalog:v2:%d:%s:snapshot", tenantID, provider)
}

func toModelCatalogVOs(opts []clispec.ModelOption) []ModelCatalogItemVO {
	out := make([]ModelCatalogItemVO, len(opts))
	for i, o := range opts {
		out[i] = ModelCatalogItemVO{ID: o.ID, Name: o.Name}
	}
	return out
}

func toCliSpecModelOptions(items []ModelCatalogItemVO) []clispec.ModelOption {
	out := make([]clispec.ModelOption, len(items))
	for i, it := range items {
		out[i] = clispec.ModelOption{ID: it.ID, Name: it.Name}
	}
	return out
}

func (e *Engine) readProviderModelCatalog(tenantID int64, provider string) (*ProviderModelCatalogVO, *result.BizError) {
	spec, ok := clispec.LookupByProvider(provider)
	if !ok {
		return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.catalog.provider_invalid", nil, "不支持该 CLI provider 的模型目录", http.StatusOK, nil)
	}
	canonicalProv := spec.Provider()
	if tenantID <= 0 {
		return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.catalog.workspace_required", nil, "缺少有效工作空间，无法读取模型目录", http.StatusOK, nil)
	}
	if e.d != nil && e.d.KV != nil {
		if raw, ok := e.d.KV.Get(catalogSnapshotKey(tenantID, canonicalProv)); ok && raw != "" {
			var snap catalogSnapshot
			if json.Unmarshal([]byte(raw), &snap) == nil && snap.TenantID == tenantID && snap.Provider == canonicalProv && len(snap.Models) > 0 {
				ts := snap.LastSuccessfulAt
				return &ProviderModelCatalogVO{
					Provider:         canonicalProv,
					Models:           snap.Models,
					LastSuccessfulAt: &ts,
				}, nil
			}
		}
	}
	models := make([]ModelCatalogItemVO, 0)
	if !spec.SupportsLiveModelCatalog() {
		models = toModelCatalogVOs(spec.FallbackModels())
	}
	return &ProviderModelCatalogVO{
		Provider:         canonicalProv,
		Models:           models,
		LastSuccessfulAt: nil,
	}, nil
}

func (e *Engine) availableModelsForProvider(tenantID int64, provider string) []ModelCatalogItemVO {
	spec, ok := clispec.LookupByProvider(provider)
	if !ok {
		return nil
	}
	if spec.SupportsLiveModelCatalog() {
		cat, err := e.readProviderModelCatalog(tenantID, spec.Provider())
		if err == nil && cat != nil && len(cat.Models) > 0 {
			return cat.Models
		}
	}
	return toModelCatalogVOs(spec.FallbackModels())
}

func (e *Engine) lookupModelDisplayName(tenantID int64, provider, modelID string) string {
	for _, m := range e.availableModelsForProvider(tenantID, provider) {
		if m.ID == modelID {
			return m.Name
		}
	}
	return ""
}

func (e *Engine) handleGetModelCatalog(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看执行器")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	provider := strings.TrimSpace(registry.PathParam(r, "provider"))
	vo, bizErr := e.readProviderModelCatalog(tenantID, provider)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	result.WriteOK(w, vo)
}

func (e *Engine) handleModelCatalogResultFrame(sess *ExecutorSession, frame map[string]any) {
	if e.d == nil || e.d.KV == nil {
		return
	}
	provider, _ := frame["provider"].(string)
	spec, ok := clispec.LookupByProvider(provider)
	if !ok || !spec.SupportsLiveModelCatalog() {
		return
	}
	provider = spec.Provider()
	success, _ := frame["success"].(bool)
	if !success {
		return
	}
	rawModels, _ := frame["models"].([]any)
	var items []ModelCatalogItemVO
	seen := make(map[string]bool)
	for _, rm := range rawModels {
		mMap, ok := rm.(map[string]any)
		if !ok {
			continue
		}
		id, _ := mMap["id"].(string)
		name, _ := mMap["name"].(string)
		id = strings.TrimSpace(id)
		name = strings.TrimSpace(name)
		if id == "" || name == "" || seen[id] {
			continue
		}
		seen[id] = true
		items = append(items, ModelCatalogItemVO{ID: id, Name: name})
	}
	if len(items) == 0 {
		return
	}
	snap := catalogSnapshot{
		TenantID:         sess.TenantID,
		Provider:         provider,
		Models:           items,
		SourceExecutorID: sess.ExecutorID,
		LastSuccessfulAt: time.Now().UTC().Format(time.RFC3339),
	}
	e.d.KV.Set(catalogSnapshotKey(sess.TenantID, provider), mustJSON(snap), 0)
}

// --- Launch Config & Model Upgrade Policy ---

func parseStoredLaunchConfig(raw string) StoredLaunchConfig {
	if strings.TrimSpace(raw) == "" {
		return StoredLaunchConfig{}
	}
	var cfg StoredLaunchConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return StoredLaunchConfig{}
	}
	if cfg.MaxConcurrentDispatches == nil && cfg.MemoryMode != nil && strings.TrimSpace(*cfg.MemoryMode) != "" {
		def := defaultMaxConcurrent
		cfg.MaxConcurrentDispatches = &def
	}
	return cfg
}

func toLaunchConfigVOForKind(cfg StoredLaunchConfig, version int, clientKind string) ExecutorLaunchConfigVO {
	vo := ExecutorLaunchConfigVO{
		MemoryMode:              cfg.MemoryMode,
		MaxConcurrentDispatches: cfg.MaxConcurrentDispatches,
		RuntimeLauncher:         cfg.RuntimeLauncher,
		RuntimeVersion:          cfg.RuntimeVersion,
		RuntimeVersionPinned:    cfg.RuntimeVersionPinned,
		WorkspaceRoot:           cfg.WorkspaceRoot,
		DaemonName:              cfg.DaemonName,
		Debug:                   cfg.Debug,
		ModelUpgradePolicy:      cfg.ModelUpgradePolicy,
		Version:                 version,
	}
	if spec, ok := clispec.LookupByKind(clientKind); ok {
		exposed := spec.ExposeConfigFieldsInVO(spec, clispec.ResolvedLaunchFields{
			MemoryMode:      cfg.MemoryMode,
			Model:           cfg.Model,
			ReasoningEffort: cfg.ReasoningEffort,
			ContextWindow:   cfg.ContextWindow,
		})
		vo.Model = exposed.Model
		vo.ReasoningEffort = exposed.ReasoningEffort
		vo.ContextWindow = exposed.ContextWindow
	}
	return vo
}

func resolveProviderForKind(clientKind string) string {
	return clispec.ResolveProvider(clientKind)
}

func providerForClientKind(clientKind string) string {
	if spec, ok := clispec.LookupByKind(clientKind); ok {
		return spec.Provider()
	}
	return ""
}

func isQoderProvider(provider string) bool {
	return provider == providerQoder || provider == providerQoderCN
}

func requireCreatableClientKind(raw string, errDef result.ErrorDef) (string, *result.BizError) {
	canonical, _, bizErr := clispec.RequireCreatableKind(raw, errDef)
	return canonical, bizErr
}

func resolveMaxConcurrent(val *int) (int, *result.BizError) {
	if val == nil {
		return defaultMaxConcurrent, nil
	}
	if *val < 1 || *val > 10 {
		return 0, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.config.concurrency_invalid", nil, "最大并发任务数必须为 1 到 10 的整数", http.StatusOK, nil)
	}
	return *val, nil
}

func (e *Engine) resolveLaunchConfigValues(tenantID int64, clientKind string, memReq, modelReq, reasonReq, ctxWinReq *string, requireKnownModel bool) (StoredLaunchConfig, *result.BizError) {
	var cfg StoredLaunchConfig
	spec, ok := clispec.LookupByKind(clientKind)
	if !ok {
		return cfg, result.FromErrorDef(result.ErrExecutorClientKindInvalid, http.StatusOK)
	}
	models := toCliSpecModelOptions(e.availableModelsForProvider(tenantID, spec.Provider()))
	fields, bizErr := spec.ResolveLaunchFields(spec, models, memReq, modelReq, reasonReq, ctxWinReq, requireKnownModel)
	if bizErr != nil {
		return cfg, bizErr
	}
	cfg.MemoryMode = fields.MemoryMode
	cfg.Model = fields.Model
	cfg.ReasoningEffort = fields.ReasoningEffort
	cfg.ContextWindow = fields.ContextWindow
	return cfg, nil
}

func (e *Engine) validateModelUpgradePolicy(tenantID int64, policy *ModelUpgradePolicy, clientKind string) (*ModelUpgradePolicy, *result.BizError) {
	if policy == nil {
		return nil, invalidPolicyErr()
	}
	if policy.Levels == nil {
		policy.Levels = make([]ModelUpgradeLevel, 0)
	}
	if policy.Enabled && len(policy.Levels) == 0 {
		return nil, invalidPolicyErr()
	}
	if len(policy.Levels) > 20 {
		return nil, invalidPolicyErr()
	}
	spec, hasSpec := clispec.LookupByKind(clientKind)
	var modelIDs []string
	if hasSpec && spec.StrictCatalogValidation() {
		for _, m := range e.availableModelsForProvider(tenantID, spec.Provider()) {
			modelIDs = append(modelIDs, m.ID)
		}
	}
	prev := 1
	seen := make(map[string]bool)
	for _, lvl := range policy.Levels {
		m := strings.TrimSpace(lvl.Model)
		if lvl.EntryCount == nil || *lvl.EntryCount <= prev || m == "" || len(m) > 200 || !policyModelIDRe.MatchString(m) || seen[m] {
			return nil, invalidPolicyErr()
		}
		seen[m] = true
		if policy.Enabled && hasSpec && spec.StrictCatalogValidation() && !containsStr(modelIDs, m) {
			return nil, result.FromErrorDef(result.ErrExecutorLaunchConfigModelInvalid, http.StatusOK)
		}
		prev = *lvl.EntryCount
	}
	return policy, nil
}

func invalidPolicyErr() *result.BizError {
	return result.NewKeyedError(result.ErrParamInvalid.Code, "executor.config.upgrade_policy_invalid", nil, "模型升级策略必须包含递增且不小于 2 的进入次数，以及不重复的有效模型 ID", http.StatusOK, nil)
}

func validateLaunchText(raw *string, maxLen int) (*string, *result.BizError) {
	if raw == nil {
		return nil, nil
	}
	if strings.TrimSpace(*raw) == "" {
		return nil, nil
	}
	val := *raw
	if len(val) > maxLen {
		return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.command.parameter_invalid", nil, "启动参数过长或包含控制字符", http.StatusOK, nil)
	}
	for _, r := range val {
		if unicode.IsControl(r) {
			return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.command.parameter_invalid", nil, "启动参数过长或包含控制字符", http.StatusOK, nil)
		}
	}
	return &val, nil
}

func validateRuntimeVersionPtr(raw *string) (*string, *result.BizError) {
	txt, err := validateLaunchText(raw, 64)
	if err != nil || txt == nil {
		return txt, err
	}
	if !stableSemverRe.MatchString(*txt) {
		return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.command.version_invalid", nil, "执行器版本必须是 X.Y.Z 格式的稳定发布版本", http.StatusOK, nil)
	}
	return txt, nil
}

func (e *Engine) handleExecutorGetLaunchConfig(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "READ_ONLY", "查看执行器启动配置")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	row, bizErr := e.loadExecutorRow(r.Context(), id, tenantID)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	cfg := parseStoredLaunchConfig(row.LaunchConfig.String)
	result.WriteOK(w, toLaunchConfigVOForKind(cfg, row.ConfigVersion, row.ClientKind.String))
}

func (e *Engine) handleExecutorGetModelUpgradePolicy(w http.ResponseWriter, r *http.Request) {
	e.handleExecutorGetLaunchConfig(w, r)
}

func (e *Engine) handleExecutorUpdateModelUpgradePolicy(w http.ResponseWriter, r *http.Request) {
	p, tenantID, bizErr := e.requireWorkspace(r, "READ_WRITE", "更新模型升级策略")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req updateLaunchConfigReq
	if bizErr := httpx.ReadJSON(r, &req); bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if req.Version == nil {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.config.version_required", nil, "缺少启动配置版本号", http.StatusOK, nil))
		return
	}
	row, bizErr := e.loadExecutorRow(r.Context(), id, tenantID)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	validPolicy, bizErr := e.validateModelUpgradePolicy(tenantID, req.ModelUpgradePolicy, row.ClientKind.String)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	stored := parseStoredLaunchConfig(row.LaunchConfig.String)
	stored.ModelUpgradePolicy = validPolicy
	res, err := e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE executor SET launch_config = ?, config_version = config_version + 1, modifier_id = ?, gmt_modified = ?
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0 AND config_version = ?`,
		mustJSON(stored), p.UserID, nowDBString(), id, tenantID, *req.Version,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrExecutorLaunchConfigVersionConflict, http.StatusOK))
		return
	}
	result.WriteOK(w, toLaunchConfigVOForKind(stored, *req.Version+1, row.ClientKind.String))
}

func (e *Engine) buildUpdatedLaunchConfig(tenantID int64, row *executorDBRow, req *updateLaunchConfigReq) (StoredLaunchConfig, string, *result.BizError) {
	if req == nil || req.Version == nil {
		return StoredLaunchConfig{}, "", result.NewKeyedError(result.ErrParamInvalid.Code, "executor.config.version_required", nil, "缺少启动配置版本号", http.StatusOK, nil)
	}
	curKind := strings.TrimSpace(row.ClientKind.String)
	reqKind := ""
	if req.ClientKind != nil {
		reqKind = strings.TrimSpace(*req.ClientKind)
	}
	effectiveKind := curKind
	recoveredKind := ""
	if curKind != "" {
		if reqKind != "" && !strings.EqualFold(curKind, reqKind) {
			return StoredLaunchConfig{}, "", result.NewKeyedError(result.ErrParamInvalid.Code, "executor.config.client_kind_immutable", []any{curKind}, "执行器客户端类型已存在，不允许修改", http.StatusOK, nil)
		}
	} else {
		if reqKind == "" {
			return StoredLaunchConfig{}, "", result.FromErrorDef(result.ErrExecutorClientKindMissing, http.StatusOK)
		}
		ck, bizErr := requireCreatableClientKind(reqKind, result.ErrExecutorClientKindInvalid)
		if bizErr != nil {
			return StoredLaunchConfig{}, "", bizErr
		}
		effectiveKind = ck
		recoveredKind = ck
	}

	prev := parseStoredLaunchConfig(row.LaunchConfig.String)
	next, bizErr := e.resolveLaunchConfigValues(tenantID, effectiveKind, req.MemoryMode, req.Model, req.ReasoningEffort, req.ContextWindow, true)
	if bizErr != nil {
		return StoredLaunchConfig{}, "", bizErr
	}
	concSrc := prev.MaxConcurrentDispatches
	if req.MaxConcurrentDispatches != nil {
		concSrc = req.MaxConcurrentDispatches
	}
	maxConc, bizErr := resolveMaxConcurrent(concSrc)
	if bizErr != nil {
		return StoredLaunchConfig{}, "", bizErr
	}
	next.MaxConcurrentDispatches = &maxConc

	if req.ModelUpgradePolicy == nil {
		next.ModelUpgradePolicy = prev.ModelUpgradePolicy
	} else {
		pol, bizErr := e.validateModelUpgradePolicy(tenantID, req.ModelUpgradePolicy, effectiveKind)
		if bizErr != nil {
			return StoredLaunchConfig{}, "", bizErr
		}
		next.ModelUpgradePolicy = pol
	}

	if req.RuntimeLauncher == nil {
		next.RuntimeLauncher = prev.RuntimeLauncher
	} else {
		rl := strings.ToLower(strings.TrimSpace(*req.RuntimeLauncher))
		if rl == "" {
			next.RuntimeLauncher = nil
		} else if rl == "rust" || rl == "npm" {
			next.RuntimeLauncher = &rl
		} else {
			return StoredLaunchConfig{}, "", result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
	}

	if req.RuntimeVersion == nil {
		next.RuntimeVersion = prev.RuntimeVersion
		next.RuntimeVersionPinned = prev.RuntimeVersionPinned
	} else {
		rv, bizErr := validateRuntimeVersionPtr(req.RuntimeVersion)
		if bizErr != nil {
			return StoredLaunchConfig{}, "", bizErr
		}
		next.RuntimeVersion = rv
		if rv != nil {
			tr := true
			next.RuntimeVersionPinned = &tr
		}
	}

	if req.WorkspaceRoot == nil {
		next.WorkspaceRoot = prev.WorkspaceRoot
	} else {
		wr, bizErr := validateLaunchText(req.WorkspaceRoot, 4096)
		if bizErr != nil {
			return StoredLaunchConfig{}, "", bizErr
		}
		next.WorkspaceRoot = wr
	}

	if req.DaemonName == nil {
		next.DaemonName = prev.DaemonName
	} else {
		dn, bizErr := validateLaunchText(req.DaemonName, 200)
		if bizErr != nil {
			return StoredLaunchConfig{}, "", bizErr
		}
		next.DaemonName = dn
	}

	if req.Debug == nil {
		next.Debug = prev.Debug
	} else {
		next.Debug = req.Debug
	}
	return next, recoveredKind, nil
}

func (e *Engine) handleExecutorUpdateLaunchConfig(w http.ResponseWriter, r *http.Request) {
	p, tenantID, bizErr := e.requireWorkspace(r, "READ_WRITE", "更新执行器启动配置")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req updateLaunchConfigReq
	if bizErr := httpx.ReadJSON(r, &req); bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	vo, bizErr := e.persistLaunchConfigUpdate(r.Context(), id, tenantID, p.UserID, &req)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	result.WriteOK(w, vo)
}

func (e *Engine) persistLaunchConfigUpdate(ctx context.Context, id, tenantID, userID int64, req *updateLaunchConfigReq) (*ExecutorLaunchConfigVO, *result.BizError) {
	row, bizErr := e.loadExecutorRow(ctx, id, tenantID)
	if bizErr != nil {
		return nil, bizErr
	}
	next, recoveredKind, bizErr := e.buildUpdatedLaunchConfig(tenantID, row, req)
	if bizErr != nil {
		return nil, bizErr
	}
	now := nowDBString()
	var res sql.Result
	var err error
	if recoveredKind != "" {
		res, err = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE executor SET launch_config = ?, client_kind = ?, config_version = config_version + 1, modifier_id = ?, gmt_modified = ?
			 WHERE id = ? AND tenant_id = ? AND is_deleted = 0 AND config_version = ?`,
			mustJSON(next), recoveredKind, userID, now, id, tenantID, *req.Version,
		)
	} else {
		res, err = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE executor SET launch_config = ?, config_version = config_version + 1, modifier_id = ?, gmt_modified = ?
			 WHERE id = ? AND tenant_id = ? AND is_deleted = 0 AND config_version = ?`,
			mustJSON(next), userID, now, id, tenantID, *req.Version,
		)
	}
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return nil, result.FromErrorDef(result.ErrExecutorLaunchConfigVersionConflict, http.StatusOK)
	}
	effKind := row.ClientKind.String
	if recoveredKind != "" {
		effKind = recoveredKind
	}
	vo := toLaunchConfigVOForKind(next, *req.Version+1, effKind)
	return &vo, nil
}

// --- Launch Command Builder, Parser, Preview, Save, Apply ---

func (e *Engine) requireCompleteLaunchConfig(row *executorDBRow, tenantID int64, expectedVer *int) (StoredLaunchConfig, *result.BizError) {
	if expectedVer != nil && *expectedVer != row.ConfigVersion {
		return StoredLaunchConfig{}, result.FromErrorDef(result.ErrExecutorLaunchConfigVersionConflict, http.StatusOK)
	}
	if strings.TrimSpace(row.ClientKind.String) == "" {
		return StoredLaunchConfig{}, result.FromErrorDef(result.ErrExecutorClientKindMissing, http.StatusOK)
	}
	cfg := parseStoredLaunchConfig(row.LaunchConfig.String)
	spec, ok := clispec.LookupByKind(row.ClientKind.String)
	if !ok {
		return StoredLaunchConfig{}, result.FromErrorDef(result.ErrExecutorClientKindInvalid, http.StatusOK)
	}
	models := toCliSpecModelOptions(e.availableModelsForProvider(tenantID, spec.Provider()))
	validated, bizErr := spec.ValidateCompleteFields(spec, clispec.ResolvedLaunchFields{
		MemoryMode:      cfg.MemoryMode,
		Model:           cfg.Model,
		ReasoningEffort: cfg.ReasoningEffort,
		ContextWindow:   cfg.ContextWindow,
	}, models)
	if bizErr != nil {
		return StoredLaunchConfig{}, bizErr
	}
	cfg.MemoryMode = validated.MemoryMode
	cfg.Model = validated.Model
	cfg.ReasoningEffort = validated.ReasoningEffort
	cfg.ContextWindow = validated.ContextWindow
	return cfg, nil
}

func runtimeNpmSpec(version string) string {
	parts := strings.Split(strings.Split(version, "-")[0], ".")
	if len(parts) == 3 {
		maj, _ := strconv.Atoi(parts[0])
		min, _ := strconv.Atoi(parts[1])
		pat, _ := strconv.Atoi(parts[2])
		scoped := maj > 0 || min > 3 || (min == 3 && pat >= 33)
		if scoped {
			return "@alicloud/autowonder@" + version
		}
	}
	return "autowonder@" + version
}

func (e *Engine) effectivePublicBaseURL(ctx context.Context) string {
	if e.d != nil && e.d.Store != nil {
		var domain sql.NullString
		err := e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT domain FROM platform_branding_config WHERE id = 1 LIMIT 1`).Scan(&domain)
		if err == nil && domain.Valid && strings.TrimSpace(domain.String) != "" {
			d := strings.TrimSpace(domain.String)
			if strings.HasPrefix(d, "http://") || strings.HasPrefix(d, "https://") {
				return strings.TrimRight(d, "/")
			}
			return "https://" + strings.TrimRight(d, "/")
		}
	}
	if e.d != nil && strings.TrimSpace(e.d.Config.PublicBaseURL) != "" {
		return strings.TrimRight(e.d.Config.PublicBaseURL, "/")
	}
	return "http://127.0.0.1:7001"
}

func (e *Engine) targetRuntimeVersion() string {
	if e.d != nil && strings.TrimSpace(e.d.Config.RecommendedRuntimeVersion) != "" {
		return strings.TrimSpace(e.d.Config.RecommendedRuntimeVersion)
	}
	return "0.3.48"
}

func buildWsURLFromBase(baseURL string) (string, *result.BizError) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Host == "" {
		return "", result.NewKeyedError(result.ErrParamInvalid.Code, "executor.mcp_address_invalid", nil, "MCP 地址格式不合法", http.StatusOK, nil)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", result.NewKeyedError(result.ErrParamInvalid.Code, "executor.mcp_address_invalid", nil, "MCP 地址格式不合法", http.StatusOK, nil)
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	secure := scheme == "https"
	authority := host
	if port != "" && port != (map[bool]string{true: "443", false: "80"}[secure]) {
		authority = host + ":" + port
	}
	wsScheme := "ws://"
	if secure {
		wsScheme = "wss://"
	}
	return wsScheme + authority + "/ws/executor", nil
}

func quotePosixArg(v string) string {
	if safeShellArgRe.MatchString(v) {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

func quotePowerShellArg(v string) string {
	if safeShellArgRe.MatchString(v) {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", "''") + "'"
}

func encodePowerShellUTF16LE(psCommand string) string {
	script := psUTF8Preamble + psCommand
	u16 := utf16.Encode([]rune(script))
	buf := make([]byte, len(u16)*2)
	for i, v := range u16 {
		buf[i*2] = byte(v)
		buf[i*2+1] = byte(v >> 8)
	}
	return "powershell -NoProfile -EncodedCommand " + base64.StdEncoding.EncodeToString(buf)
}

func (e *Engine) resolveEffectiveLauncher(override string, cfg StoredLaunchConfig) (string, *result.BizError) {
	if strings.TrimSpace(override) != "" {
		low := strings.ToLower(strings.TrimSpace(override))
		if low != "rust" && low != "npm" {
			return "", result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
		return low, nil
	}
	if cfg.RuntimeLauncher != nil && strings.TrimSpace(*cfg.RuntimeLauncher) != "" {
		low := strings.ToLower(strings.TrimSpace(*cfg.RuntimeLauncher))
		if low == "rust" || low == "npm" {
			return low, nil
		}
	}
	if e.d != nil && strings.EqualFold(strings.TrimSpace(e.d.Config.ExecutorLauncher), "npm") {
		return "npm", nil
	}
	return "rust", nil
}

func (e *Engine) renderLaunchCommand(ctx context.Context, executorID int64, token, clientKind string, cfg StoredLaunchConfig, osParam string, debugReq bool, shellParam, launcherParam string) (*ExecutorLaunchCommandVO, *result.BizError) {
	if strings.TrimSpace(clientKind) == "" {
		return nil, result.FromErrorDef(result.ErrExecutorClientKindMissing, http.StatusOK)
	}
	launcher, bizErr := e.resolveEffectiveLauncher(launcherParam, cfg)
	if bizErr != nil {
		return nil, bizErr
	}
	resolvedOS := osPosix
	if strings.TrimSpace(osParam) != "" {
		low := strings.ToLower(strings.TrimSpace(osParam))
		if low != osPosix && low != osWindows {
			return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
		resolvedOS = low
	}
	var resolvedShell *string
	if debugReq {
		sh := shellBash
		if resolvedOS == osWindows {
			sh = shellPowerShell
		}
		if strings.TrimSpace(shellParam) != "" {
			low := strings.ToLower(strings.TrimSpace(shellParam))
			if low != shellBash && low != shellPowerShell {
				return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
			}
			sh = low
		}
		resolvedShell = &sh
	}

	wsURL, bizErr := buildWsURLFromBase(e.effectivePublicBaseURL(ctx))
	if bizErr != nil {
		return nil, bizErr
	}
	rtVer := e.targetRuntimeVersion()
	if cfg.RuntimeVersionPinned != nil && *cfg.RuntimeVersionPinned && cfg.RuntimeVersion != nil && *cfg.RuntimeVersion != "" {
		rtVer = *cfg.RuntimeVersion
	}
	spec, hasSpec := clispec.LookupByKind(clientKind)
	provider := resolveProviderForKind(clientKind)
	if hasSpec {
		provider = spec.Provider()
	}
	maxConc, bizErr := resolveMaxConcurrent(cfg.MaxConcurrentDispatches)
	if bizErr != nil {
		return nil, bizErr
	}
	memMode := memoryModePlatform
	if cfg.MemoryMode != nil {
		memMode = *cfg.MemoryMode
	}

	commonFlags := []string{
		"--ws-url", wsURL,
		"--token", token,
		"--executor-id", strconv.FormatInt(executorID, 10),
		"--provider", provider,
		"--memory-mode", memMode,
		"--max-tasks", strconv.Itoa(maxConc),
	}
	if hasSpec {
		commonFlags = append(commonFlags, spec.BuildExtraConnectFlags(spec, clispec.ResolvedLaunchFields{
			MemoryMode:      &memMode,
			Model:           cfg.Model,
			ReasoningEffort: cfg.ReasoningEffort,
			ContextWindow:   cfg.ContextWindow,
		})...)
	}
	if cfg.WorkspaceRoot != nil && *cfg.WorkspaceRoot != "" {
		commonFlags = append(commonFlags, "--workspace-root", *cfg.WorkspaceRoot)
	}
	if cfg.DaemonName != nil && *cfg.DaemonName != "" {
		commonFlags = append(commonFlags, "--name", *cfg.DaemonName)
	}
	effDebug := debugReq || (cfg.Debug != nil && *cfg.Debug)
	if effDebug {
		commonFlags = append(commonFlags, "--debug")
	}

	rustBin := "squadforge"
	if resolvedOS == osWindows {
		rustBin = "squadforge.exe"
	}
	rustArgv := append([]string{rustBin, "connect"}, commonFlags...)
	npmArgv := append([]string{"npx", "-y", runtimeNpmSpec(rtVer), "connect"}, commonFlags...)

	joinPosix := func(args []string) string {
		q := make([]string, len(args))
		for i, a := range args {
			q[i] = quotePosixArg(a)
		}
		return strings.Join(q, " ")
	}
	joinPS := func(args []string) string {
		q := make([]string, len(args))
		for i, a := range args {
			q[i] = quotePowerShellArg(a)
		}
		return strings.Join(q, " ")
	}
	formatForTarget := func(args []string) string {
		if debugReq {
			if resolvedShell != nil && *resolvedShell == shellPowerShell {
				return encodePowerShellUTF16LE(joinPS(args))
			}
			return joinPosix(args)
		}
		if resolvedOS == osWindows {
			return encodePowerShellUTF16LE(joinPS(args))
		}
		return joinPosix(args)
	}

	rustCmd := formatForTarget(rustArgv)
	npmCmd := formatForTarget(npmArgv)
	cmd := rustCmd
	if launcher == "npm" {
		cmd = npmCmd
	}

	var modelOut, effortOut, cwOut *string
	if hasSpec {
		exposed := spec.ExposeConfigFieldsInVO(spec, clispec.ResolvedLaunchFields{
			MemoryMode:      &memMode,
			Model:           cfg.Model,
			ReasoningEffort: cfg.ReasoningEffort,
			ContextWindow:   cfg.ContextWindow,
		})
		modelOut = exposed.Model
		effortOut = exposed.ReasoningEffort
		cwOut = exposed.ContextWindow
	}

	return &ExecutorLaunchCommandVO{
		ExecutorID:              executorID,
		ClientKind:              clientKind,
		Provider:                provider,
		RuntimeLauncher:         launcher,
		MemoryMode:              memMode,
		MaxConcurrentDispatches: maxConc,
		Model:                   modelOut,
		ReasoningEffort:         effortOut,
		ContextWindow:           cwOut,
		WsURL:                   wsURL,
		RuntimeVersion:          rtVer,
		WorkspaceRoot:           cfg.WorkspaceRoot,
		DaemonName:              cfg.DaemonName,
		OS:                      resolvedOS,
		Debug:                   effDebug,
		Shell:                   resolvedShell,
		Command:                 cmd,
		RustCommand:             rustCmd,
		NpmCommand:              npmCmd,
	}, nil
}

type launchCommandReq struct {
	OS              string `json:"os"`
	Debug           *bool  `json:"debug"`
	Shell           string `json:"shell"`
	RuntimeLauncher string `json:"runtimeLauncher"`
}

func (e *Engine) handleExecutorBuildLaunchCommand(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "ADMIN", "生成执行器启动命令")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req launchCommandReq
	if bizErr := httpx.ReadOptionalJSON(r, &req); bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	row, bizErr := e.loadExecutorRow(r.Context(), id, tenantID)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	tok, bizErr := e.getExecutorTokenForTenant(r.Context(), id, tenantID)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	cfg, bizErr := e.requireCompleteLaunchConfig(row, tenantID, nil)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	dbg := req.Debug != nil && *req.Debug
	vo, bizErr := e.renderLaunchCommand(r.Context(), id, tok, row.ClientKind.String, cfg, req.OS, dbg, req.Shell, req.RuntimeLauncher)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	result.WriteOK(w, vo)
}

type previewLaunchCommandReq struct {
	Config          *updateLaunchConfigReq `json:"config"`
	OS              string                 `json:"os"`
	Debug           *bool                  `json:"debug"`
	Shell           string                 `json:"shell"`
	RuntimeLauncher string                 `json:"runtimeLauncher"`
}

func (e *Engine) handleExecutorPreviewLaunchCommand(w http.ResponseWriter, r *http.Request) {
	_, tenantID, bizErr := e.requireWorkspace(r, "ADMIN", "生成执行器启动命令")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req previewLaunchCommandReq
	if bizErr := httpx.ReadJSON(r, &req); bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	row, bizErr := e.loadExecutorRow(r.Context(), id, tenantID)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if req.Config == nil || req.Config.Version == nil {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.config.version_required", nil, "缺少启动配置版本号", http.StatusOK, nil))
		return
	}
	if *req.Config.Version != row.ConfigVersion {
		result.WriteError(w, r, result.FromErrorDef(result.ErrExecutorLaunchConfigVersionConflict, http.StatusOK))
		return
	}
	cfg, recoveredKind, bizErr := e.buildUpdatedLaunchConfig(tenantID, row, req.Config)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	tok, bizErr := e.getExecutorTokenForTenant(r.Context(), id, tenantID)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	effKind := row.ClientKind.String
	if recoveredKind != "" {
		effKind = recoveredKind
	}
	dbg := req.Debug != nil && *req.Debug
	vo, bizErr := e.renderLaunchCommand(r.Context(), id, tok, effKind, cfg, req.OS, dbg, req.Shell, req.RuntimeLauncher)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	result.WriteOK(w, vo)
}

type updateLaunchCommandReq struct {
	Command     string  `json:"command"`
	Version     *int    `json:"version"`
	RestartMode *string `json:"restartMode"`
}

func (e *Engine) handleExecutorSaveLaunchCommand(w http.ResponseWriter, r *http.Request) {
	p, tenantID, bizErr := e.requireWorkspace(r, "ADMIN", "更新执行器启动命令")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req updateLaunchCommandReq
	if bizErr := httpx.ReadJSON(r, &req); bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if req.Version == nil {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.config.version_required", nil, "缺少启动配置版本号", http.StatusOK, nil))
		return
	}
	row, bizErr := e.loadExecutorRow(r.Context(), id, tenantID)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	tok, bizErr := e.getExecutorTokenForTenant(r.Context(), id, tenantID)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	baseCfg, bizErr := e.requireCompleteLaunchConfig(row, tenantID, nil)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	baselineVO, bizErr := e.renderLaunchCommand(r.Context(), id, tok, row.ClientKind.String, baseCfg, osPosix, false, "", "")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	parsedReq, bizErr := parseEditableConnectCommand(req.Command, baselineVO.Command, req.Version)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	updatedVO, bizErr := e.persistLaunchConfigUpdate(r.Context(), id, tenantID, p.UserID, parsedReq)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	result.WriteOK(w, updatedVO)
}

func parseEditableConnectCommand(command, baseline string, version *int) (*updateLaunchConfigReq, *result.BizError) {
	inv := func() *result.BizError {
		return result.NewKeyedError(result.ErrParamInvalid.Code, "executor.command.invalid", nil, "启动命令格式无效，请使用 squadforge connect（Rust 客户端）或固定版本的 npx connect（npm 客户端）及受支持的启动参数", http.StatusOK, nil)
	}
	argv, ok := splitCommandWords(command)
	if !ok {
		return nil, inv()
	}
	flags, launcher, pkgArg, ok := parseConnectFlagsWithLauncher(argv)
	if !ok {
		return nil, inv()
	}
	baseArgv, ok := splitCommandWords(baseline)
	if !ok {
		return nil, inv()
	}
	expected, baseLauncher, basePkgArg, ok := parseConnectFlagsWithLauncher(baseArgv)
	if !ok {
		return nil, inv()
	}
	for _, k := range []string{"ws-url", "token", "executor-id", "provider", "token-aware-enable"} {
		if flags[k] != expected[k] {
			return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.command.identity_changed", nil, "连接地址、Token、执行器 ID、客户端类型和 Token 代理参数不允许通过在线命令修改", http.StatusOK, nil)
		}
	}
	reqFlags := []string{"memory-mode", "max-tasks"}
	if spec, ok := clispec.LookupByProvider(expected["provider"]); ok {
		reqFlags = spec.RequiredEditableConnectFlags(spec)
	}
	for _, k := range reqFlags {
		if _, hasExp := expected[k]; hasExp {
			if _, hasCur := flags[k]; !hasCur {
				return nil, inv()
			}
		}
	}

	var rtVerPtr *string
	if launcher == "npm" {
		var rtVer string
		if strings.HasPrefix(pkgArg, "@alicloud/autowonder@") {
			rtVer = strings.TrimPrefix(pkgArg, "@alicloud/autowonder@")
		} else if strings.HasPrefix(pkgArg, "squadforge@") {
			rtVer = strings.TrimPrefix(pkgArg, "squadforge@")
		} else if strings.HasPrefix(pkgArg, "autowonder@") {
			rtVer = strings.TrimPrefix(pkgArg, "autowonder@")
		} else {
			return nil, inv()
		}
		if !stableSemverRe.MatchString(rtVer) {
			return nil, inv()
		}
		if baseLauncher != "npm" || !strings.HasSuffix(basePkgArg, "@"+rtVer) {
			rtVerPtr = &rtVer
		}
	}

	maxTasks, err := strconv.Atoi(flags["max-tasks"])
	if err != nil {
		return nil, inv()
	}
	wr := flags["workspace-root"]
	dn := flags["name"]
	_, dbg := flags["debug"]
	mem := flags["memory-mode"]

	out := &updateLaunchConfigReq{
		Version:                 version,
		RuntimeLauncher:         &launcher,
		RuntimeVersion:          rtVerPtr,
		WorkspaceRoot:           &wr,
		DaemonName:              &dn,
		Debug:                   &dbg,
		MemoryMode:              &mem,
		MaxConcurrentDispatches: &maxTasks,
	}
	if v, ok := flags["model"]; ok {
		out.Model = &v
	}
	if v, ok := flags["reasoning-effort"]; ok {
		out.ReasoningEffort = &v
	}
	if v, ok := flags["context-window"]; ok {
		out.ContextWindow = &v
	}
	return out, nil
}

func isRustBinaryInvocation(arg0 string) bool {
	cleaned := strings.ReplaceAll(strings.TrimSpace(arg0), "\\", "/")
	base := cleaned
	if idx := strings.LastIndexByte(cleaned, '/'); idx >= 0 {
		base = cleaned[idx+1:]
	}
	low := strings.ToLower(base)
	return low == "squadforge" || low == "squadforge.exe" || low == "autowonder" || low == "autowonder.exe"
}

func parseConnectFlags(argv []string) (map[string]string, bool) {
	flags, _, _, ok := parseConnectFlagsWithLauncher(argv)
	return flags, ok
}

func parseConnectFlagsWithLauncher(argv []string) (map[string]string, string, string, bool) {
	var launcher, pkgArg string
	var flagStart int
	if len(argv) >= 2 && isRustBinaryInvocation(argv[0]) && argv[1] == "connect" {
		launcher = "rust"
		flagStart = 2
	} else if len(argv) >= 4 && argv[0] == "npx" && (argv[1] == "-y" || argv[1] == "--yes") &&
		(strings.HasPrefix(argv[2], "squadforge@") || strings.HasPrefix(argv[2], "autowonder@") || strings.HasPrefix(argv[2], "@alicloud/autowonder@")) &&
		argv[3] == "connect" {
		launcher = "npm"
		pkgArg = argv[2]
		flagStart = 4
	} else {
		return nil, "", "", false
	}

	valFlags := map[string]bool{
		"ws-url": true, "server-ws-url": true, "token": true, "executor-id": true, "provider": true, "name": true,
		"max-tasks": true, "model": true, "reasoning-effort": true, "context-window": true,
		"memory-mode": true, "workspace-root": true,
	}
	boolFlags := map[string]bool{"debug": true, "token-aware-enable": true}
	res := make(map[string]string)
	for i := flagStart; i < len(argv); i++ {
		arg := argv[i]
		if !strings.HasPrefix(arg, "--") {
			return nil, "", "", false
		}
		pair := strings.SplitN(arg[2:], "=", 2)
		key := pair[0]
		if key == "server-ws-url" {
			key = "ws-url"
		}
		var val string
		if boolFlags[key] && len(pair) == 1 {
			val = "true"
		} else if valFlags[key] {
			if len(pair) == 2 {
				val = pair[1]
			} else if i+1 < len(argv) && !strings.HasPrefix(argv[i+1], "--") {
				i++
				val = argv[i]
			} else {
				return nil, "", "", false
			}
			if strings.TrimSpace(val) == "" {
				return nil, "", "", false
			}
		} else {
			return nil, "", "", false
		}
		if _, dup := res[key]; dup {
			return nil, "", "", false
		}
		res[key] = val
	}
	return res, launcher, pkgArg, true
}

func splitCommandWords(cmd string) ([]string, bool) {
	if strings.TrimSpace(cmd) == "" || len(cmd) > 16384 {
		return nil, false
	}
	var out []string
	var cur strings.Builder
	var quote rune
	started := false
	runes := []rune(cmd)
	for i := 0; i < len(runes); i++ {
		ch := runes[i]
		if ch == 0 || (unicode.IsControl(ch) && !unicode.IsSpace(ch)) {
			return nil, false
		}
		if quote == '\'' {
			if ch == '\'' {
				quote = 0
			} else {
				cur.WriteRune(ch)
			}
		} else if ch == '\\' {
			i++
			if i >= len(runes) {
				return nil, false
			}
			esc := runes[i]
			if quote == '"' && !strings.ContainsRune("\\\"$`\n\r", esc) {
				cur.WriteRune('\\')
			}
			if esc != '\n' && esc != '\r' {
				cur.WriteRune(esc)
				started = true
			}
		} else if quote != 0 && ch == quote {
			quote = 0
		} else if ch == '$' || ch == '`' || (quote == 0 && strings.ContainsRune("|;&<>#", ch)) {
			return nil, false
		} else if quote == 0 && (ch == '\'' || ch == '"') {
			quote = ch
			started = true
		} else if quote == 0 && unicode.IsSpace(ch) {
			if started {
				out = append(out, cur.String())
			}
			cur.Reset()
			started = false
		} else {
			cur.WriteRune(ch)
			started = true
		}
	}
	if quote != 0 {
		return nil, false
	}
	if started {
		out = append(out, cur.String())
	}
	return out, true
}

// --- Executor Restart, Online Apply, & Auto-Update ---

func restartStateKey(id int64) string { return fmt.Sprintf("exec:restart:%d", id) }
func restartLockKey(id int64) string  { return fmt.Sprintf("exec:restart-lock:%d", id) }

type restartReq struct {
	Update bool `json:"update"`
}

func (e *Engine) handleExecutorRestart(w http.ResponseWriter, r *http.Request) {
	p, tenantID, bizErr := e.requireWorkspace(r, "READ_WRITE", "重启执行器")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req restartReq
	if bizErr := httpx.ReadOptionalJSON(r, &req); bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	resp, bizErr := e.requestExecutorRestart(r.Context(), id, tenantID, p.UserID, req.Update, nil, nil, nil)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	result.WriteOK(w, resp)
}

func (e *Engine) handleExecutorApplyLaunchCommand(w http.ResponseWriter, r *http.Request) {
	p, tenantID, bizErr := e.requireWorkspace(r, "READ_WRITE", "在线应用执行器启动命令")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req updateLaunchCommandReq
	if bizErr := httpx.ReadJSON(r, &req); bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if req.RestartMode != nil && *req.RestartMode != "WHEN_IDLE" && *req.RestartMode != "FORCE" {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.restart.invalid_mode", nil, "无效的在线应用重启方式", http.StatusOK, nil))
		return
	}
	if req.Version == nil {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.config.version_required", nil, "缺少启动配置版本号", http.StatusOK, nil))
		return
	}
	row, bizErr := e.loadExecutorRow(r.Context(), id, tenantID)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	cfg, bizErr := e.requireCompleteLaunchConfig(row, tenantID, req.Version)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	targetVer := e.presence.State(id).Version
	if cfg.RuntimeVersionPinned != nil && *cfg.RuntimeVersionPinned && cfg.RuntimeVersion != nil {
		targetVer = *cfg.RuntimeVersion
	}
	if strings.TrimSpace(targetVer) == "" {
		targetVer = e.targetRuntimeVersion()
	}
	maxConc, _ := resolveMaxConcurrent(cfg.MaxConcurrentDispatches)
	launch := map[string]any{
		"runtimeVersion":          targetVer,
		"workspaceRoot":           cfg.WorkspaceRoot,
		"daemonName":              cfg.DaemonName,
		"debug":                   cfg.Debug != nil && *cfg.Debug,
		"memoryMode":              cfg.MemoryMode,
		"maxConcurrentDispatches": maxConc,
		"model":                   cfg.Model,
		"reasoningEffort":         cfg.ReasoningEffort,
		"contextWindow":           cfg.ContextWindow,
	}
	if req.RestartMode != nil {
		launch["restartMode"] = *req.RestartMode
	}
	resp, bizErr := e.requestExecutorRestart(r.Context(), id, tenantID, p.UserID, false, launch, req.Version, req.RestartMode)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	result.WriteOK(w, resp)
}

func (e *Engine) requestExecutorRestart(ctx context.Context, id, tenantID, userID int64, update bool, launch map[string]any, version *int, restartMode *string) (map[string]any, *result.BizError) {
	row, bizErr := e.loadExecutorRow(ctx, id, tenantID)
	if bizErr != nil {
		return nil, bizErr
	}
	if !e.presence.IsOnline(id) {
		return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.restart.offline", nil, "执行器离线，无法远程重启", http.StatusOK, nil)
	}
	pres := e.presence.State(id)
	reqFeature := "EXECUTOR_RESTART_V1"
	if launch != nil {
		reqFeature = "EXECUTOR_LAUNCH_COMMAND_V1"
	} else if update {
		reqFeature = "EXECUTOR_UPDATE_RESTART_V1"
	}
	if !pres.Features[reqFeature] {
		return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.restart.unsupported", nil, "当前客户端不支持远程重启，请先在本地升级客户端", http.StatusOK, nil)
	}
	if restartMode != nil && !pres.Features["EXECUTOR_RESTART_POLICY_V1"] {
		return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.restart.policy_unsupported", nil, "当前客户端不支持选择重启方式，请先升级客户端", http.StatusOK, nil)
	}
	if !row.LastStartedAt.Valid || strings.TrimSpace(row.LastStartedAt.String) == "" {
		return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.restart.started_at_required", nil, "等待客户端首次上报启动时间后再重试", http.StatusOK, nil)
	}
	reqID := uuid.NewString()
	lockVal := "1"
	if restartMode != nil {
		lockVal = reqID
	}
	if e.d.KV != nil && !e.d.KV.SetNX(restartLockKey(id), lockVal, 600*time.Second) {
		return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.restart.active", nil, "已有重启请求，请等待结果", http.StatusOK, nil)
	}
	var prevStartedMillis any
	if t, ok := parseDBTime(row.LastStartedAt.String); ok {
		prevStartedMillis = t.UnixMilli()
	}
	state := map[string]any{
		"requestId":         reqID,
		"status":            "REQUESTED",
		"message":           "已发送，等待客户端响应",
		"messageOrigin":     "SYSTEM",
		"issuedAt":          time.Now().UTC().Format(time.RFC3339),
		"update":            update,
		"requestedBy":       userID,
		"previousStartedAt": prevStartedMillis,
	}
	if restartMode != nil {
		state["restartMode"] = *restartMode
	}
	if launch != nil && version != nil {
		state["launchConfigVersion"] = *version
		state["targetRuntimeVersion"] = launch["runtimeVersion"]
	}
	if e.d.KV != nil {
		e.d.KV.Set(restartStateKey(id), mustJSON(state), 24*time.Hour)
	}

	frame := make(map[string]any, len(state)+2)
	for k, v := range state {
		if k != "messageOrigin" {
			frame[k] = v
		}
	}
	frame["type"] = "EXECUTOR_RESTART"
	frame["executorId"] = id
	if launch != nil {
		frame["launch"] = launch
	}
	if !e.SendExecutorFrame(id, frame) {
		state["status"] = "FAILED"
		state["message"] = "发送失败，请稍后重试"
		if e.d.KV != nil {
			e.d.KV.Set(restartStateKey(id), mustJSON(state), 24*time.Hour)
			e.d.KV.Del(restartLockKey(id))
		}
	}
	return state, nil
}

func (e *Engine) readRestartStatus(executorID int64) map[string]any {
	if e.d == nil || e.d.KV == nil {
		return nil
	}
	raw, ok := e.d.KV.Get(restartStateKey(executorID))
	if !ok || raw == "" {
		return nil
	}
	var state map[string]any
	if json.Unmarshal([]byte(raw), &state) != nil {
		return nil
	}
	st, _ := state["status"].(string)
	if st == "REQUESTED" || st == "WAITING_IDLE" || st == "UPDATING" || st == "RESTARTING" {
		tsStr, _ := state["progressAt"].(string)
		if tsStr == "" {
			tsStr, _ = state["issuedAt"].(string)
		}
		if t, ok := parseDBTime(tsStr); ok && time.Since(t) > 600*time.Second {
			state["status"] = "TIMED_OUT"
			state["message"] = "未收到重启后的心跳，请检查客户端"
			state["messageOrigin"] = "SYSTEM"
		}
	}
	return state
}

func (e *Engine) handleExecutorRestartResultFrame(sess *ExecutorSession, frame map[string]any) {
	if e.d == nil || e.d.KV == nil {
		return
	}
	cur := e.readRestartStatus(sess.ExecutorID)
	if cur == nil {
		return
	}
	curReqID, _ := cur["requestId"].(string)
	inReqID, _ := frame["requestId"].(string)
	curSt, _ := cur["status"].(string)
	if curReqID == "" || curReqID != inReqID {
		return
	}
	if curSt != "REQUESTED" && curSt != "WAITING_IDLE" && curSt != "UPDATING" && curSt != "RESTARTING" {
		return
	}
	nextSt, _ := frame["status"].(string)
	if nextSt != "WAITING_IDLE" && nextSt != "UPDATING" && nextSt != "RESTARTING" && nextSt != "FAILED" {
		return
	}
	msg, _ := frame["message"].(string)
	cur["status"] = nextSt
	cur["messageOrigin"] = "CLIENT"
	cur["message"] = truncateRunes(msg, 1000)
	cur["progressAt"] = time.Now().UTC().Format(time.RFC3339)
	e.d.KV.Set(restartStateKey(sess.ExecutorID), mustJSON(cur), 24*time.Hour)
	if nextSt == "FAILED" {
		e.d.KV.Del(restartLockKey(sess.ExecutorID))
	}
}

func (e *Engine) handleRestartHeartbeat(ctx context.Context, sess *ExecutorSession, frame map[string]any) {
	startedRaw, _ := frame["startedAt"].(string)
	if strings.TrimSpace(startedRaw) == "" {
		return
	}
	startedAt, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(startedRaw))
	if err != nil {
		return
	}
	if startedAt.After(time.Now().Add(5*time.Minute)) || startedAt.Before(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)) {
		return
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE executor SET last_started_at = ?, gmt_modified = ? WHERE id = ? AND tenant_id = ?`,
		timeToDBString(startedAt), nowDBString(), sess.ExecutorID, sess.TenantID,
	)
	cur := e.readRestartStatus(sess.ExecutorID)
	if cur == nil {
		return
	}
	curSt, _ := cur["status"].(string)
	if curSt != "REQUESTED" && curSt != "WAITING_IDLE" && curSt != "UPDATING" && curSt != "RESTARTING" {
		return
	}
	reqID, _ := cur["requestId"].(string)
	hbReqID, _ := frame["restartRequestId"].(string)
	if reqID == "" || reqID != hbReqID {
		return
	}
	cur["status"] = "COMPLETED"
	cur["message"] = "客户端已重新启动并上线"
	cur["messageOrigin"] = "SYSTEM"
	cur["completedAt"] = time.Now().UTC().Format(time.RFC3339)
	if e.d.KV != nil {
		e.d.KV.Set(restartStateKey(sess.ExecutorID), mustJSON(cur), 24*time.Hour)
		e.d.KV.Del(restartLockKey(sess.ExecutorID))
	}
}

// --- Executor Upgrade Service ---

func compareSemver(left, right string) (int, bool) {
	l := strings.TrimSpace(left)
	r := strings.TrimSpace(right)
	if !stableSemverRe.MatchString(l) || !stableSemverRe.MatchString(r) {
		return 0, false
	}
	lp := strings.Split(l, ".")
	rp := strings.Split(r, ".")
	for i := 0; i < 3; i++ {
		li, _ := strconv.Atoi(lp[i])
		ri, _ := strconv.Atoi(rp[i])
		if li < ri {
			return -1, true
		}
		if li > ri {
			return 1, true
		}
	}
	return 0, true
}

func (e *Engine) loadLatestExecutorUpdateVO(ctx context.Context, tenantID, executorID int64) *ExecutorUpdateVO {
	var vo ExecutorUpdateVO
	var curVer, lastErr, reqAt, nextAt, compAt sql.NullString
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, request_id, status, current_version, target_version, attempt_count, max_attempts, last_error, source, requested_at, next_attempt_at, completed_at
		 FROM executor_update_task
		 WHERE tenant_id = ? AND executor_id = ? AND is_deleted = 0
		 ORDER BY id DESC LIMIT 1`,
		tenantID, executorID,
	).Scan(&vo.TaskID, &vo.RequestID, &vo.Status, &curVer, &vo.TargetVersion, &vo.AttemptCount, &vo.MaxAttempts, &lastErr, &vo.Source, &reqAt, &nextAt, &compAt)
	if err != nil {
		return nil
	}
	vo.CurrentVersion = nullStringPtr(curVer)
	vo.LastError = nullStringPtr(lastErr)
	vo.RequestedAt = nullTimeISO(reqAt)
	vo.NextAttemptAt = nullTimeISO(nextAt)
	vo.CompletedAt = nullTimeISO(compAt)
	return &vo
}

func (e *Engine) hasActiveExecutorUpdate(ctx context.Context, tenantID, executorID int64) bool {
	var count int
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM executor_update_task WHERE tenant_id = ? AND executor_id = ? AND is_deleted = 0 AND status IN ('PENDING','DRAINING','UPDATING')`,
		tenantID, executorID,
	).Scan(&count)
	return count > 0
}

func (e *Engine) scheduleExecutorUpdateTask(ctx context.Context, tenantID, executorID int64, reportedVer, targetVer, source string, userID *int64) (*ExecutorUpdateVO, error) {
	reqID := uuid.NewString()
	now := nowDBString()
	var curVer any
	if strings.TrimSpace(reportedVer) != "" {
		curVer = strings.TrimSpace(reportedVer)
	}
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO executor_update_task (tenant_id, executor_id, request_id, current_version, target_version, status, attempt_count, max_attempts, next_attempt_at, source, requested_by, requested_at, gmt_create, gmt_modified, creator_id, is_deleted)
		 VALUES (?, ?, ?, ?, ?, 'PENDING', 0, 3, ?, ?, ?, ?, ?, ?, ?, 0)`,
		tenantID, executorID, reqID, curVer, targetVer, now, source, userID, now, now, now, userID,
	)
	if err != nil {
		return nil, err
	}
	taskID, _ := res.LastInsertId()
	e.deliverExecutorUpdateIfOnline(ctx, taskID, executorID, reqID, targetVer)
	return e.loadLatestExecutorUpdateVO(ctx, tenantID, executorID), nil
}

func (e *Engine) deliverExecutorUpdateIfOnline(ctx context.Context, taskID, executorID int64, reqID, targetVer string) bool {
	if !e.presence.IsOnline(executorID) {
		return false
	}
	frame := map[string]any{
		"type":             "EXECUTOR_UPGRADE",
		"executorId":       executorID,
		"requestId":        reqID,
		"targetVersion":    targetVer,
		"resultReceiptAck": true,
		"issuedAt":         time.Now().UTC().Format(time.RFC3339),
	}
	if !e.SendExecutorFrame(executorID, frame) {
		return false
	}
	now := time.Now().UTC()
	deadline := now.Add(30 * time.Minute)
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE executor_update_task SET delivered_at = ?, next_attempt_at = ?, gmt_modified = ? WHERE id = ?`,
		timeToDBString(now), timeToDBString(deadline), timeToDBString(now), taskID,
	)
	return true
}

func (e *Engine) handleExecutorUpdate(w http.ResponseWriter, r *http.Request) {
	p, tenantID, bizErr := e.requireWorkspace(r, "READ_WRITE", "升级执行器")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if _, bizErr := e.loadExecutorRow(r.Context(), id, tenantID); bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	target := e.targetRuntimeVersion()
	pres := e.presence.State(id)
	if cmp, ok := compareSemver(pres.Version, target); ok && cmp >= 0 {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.update.up_to_date", []any{target}, "执行器版本不低于目标版本，无需升级", http.StatusOK, nil))
		return
	}
	if pres.Online && !pres.Features["EXECUTOR_UPDATE_V1"] {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.update.unsupported", nil, "当前客户端不支持远程升级", http.StatusOK, nil))
		return
	}
	if e.hasActiveExecutorUpdate(r.Context(), tenantID, id) {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "executor.update.active", nil, "已有升级任务进行中，请等待结果", http.StatusOK, nil))
		return
	}
	uid := p.UserID
	vo, err := e.scheduleExecutorUpdateTask(r.Context(), tenantID, id, pres.Version, target, "MANUAL", &uid)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	result.WriteOK(w, vo)
}

func (e *Engine) handleExecutorUpdateAll(w http.ResponseWriter, r *http.Request) {
	p, tenantID, bizErr := e.requireWorkspace(r, "READ_WRITE", "批量升级执行器")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	squadIDs := parseSquadIDsQuery(r)
	execs, err := e.queryExecutors(r.Context(), tenantID, nil, squadIDs)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	target := e.targetRuntimeVersion()
	res := ExecutorUpdateAllResultVO{
		TargetVersion: target,
		Total:         len(execs),
		Skipped:       make([]ExecutorUpdateSkipVO, 0),
	}
	uid := p.UserID
	for _, ex := range execs {
		ver := ""
		if ex.Version != nil {
			ver = *ex.Version
		}
		if cmp, ok := compareSemver(ver, target); ok && cmp >= 0 {
			res.AlreadyUpToDate++
			continue
		}
		if e.hasActiveExecutorUpdate(r.Context(), tenantID, ex.ID) {
			res.Skipped = append(res.Skipped, ExecutorUpdateSkipVO{
				ExecutorID:   ex.ID,
				ExecutorName: ex.Name,
				Reason:       "已有升级任务进行中",
				ReasonCode:   "ACTIVE_TASK",
			})
			continue
		}
		pres := e.presence.State(ex.ID)
		if pres.Online && !pres.Features["EXECUTOR_UPDATE_V1"] {
			res.Skipped = append(res.Skipped, ExecutorUpdateSkipVO{
				ExecutorID:   ex.ID,
				ExecutorName: ex.Name,
				Reason:       "客户端不支持远程升级",
				ReasonCode:   "UNSUPPORTED_CLIENT",
			})
			continue
		}
		if _, err := e.scheduleExecutorUpdateTask(r.Context(), tenantID, ex.ID, ver, target, "BATCH", &uid); err == nil {
			res.Scheduled++
		}
	}
	result.WriteOK(w, res)
}

func (e *Engine) handleExecutorUpgradeResultFrame(ctx context.Context, sess *ExecutorSession, frame map[string]any) {
	reqID, _ := frame["requestId"].(string)
	if strings.TrimSpace(reqID) == "" {
		return
	}
	var taskID, tenantID, executorID int64
	var targetVer, status string
	var attempts, maxAttempts int
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, tenant_id, executor_id, target_version, status, attempt_count, max_attempts
		 FROM executor_update_task WHERE request_id = ? AND is_deleted = 0 LIMIT 1`,
		reqID,
	).Scan(&taskID, &tenantID, &executorID, &targetVer, &status, &attempts, &maxAttempts)
	if err != nil || tenantID != sess.TenantID || executorID != sess.ExecutorID {
		return
	}
	phase, _ := frame["phase"].(string)
	phase = strings.ToLower(strings.TrimSpace(phase))
	if phase == "" {
		stRaw, _ := frame["status"].(string)
		switch strings.ToUpper(strings.TrimSpace(stRaw)) {
		case "UPGRADING", "UPDATING":
			phase = "applying"
		case "SUCCESS":
			phase = "success"
		case "FAILED":
			phase = "failed"
		case "ACCEPTED":
			phase = "accepted"
		case "DRAINING":
			phase = "draining"
		}
	}
	receiptID, hasReceipt := frame["receiptId"].(string)
	validReceipt := hasReceipt && strings.TrimSpace(receiptID) != "" && len(receiptID) <= 128

	sendAck := func(ackType string) {
		if validReceipt {
			_ = sess.SendJSON(map[string]any{
				"type":      ackType,
				"requestId": reqID,
				"receiptId": receiptID,
			})
		}
	}

	if phase == "receipt_probe" {
		sendAck("EXECUTOR_UPGRADE_RESULT_SUPPORT")
		return
	}
	terminalFlag, _ := frame["terminal"].(bool)
	terminalFailure := (validReceipt || terminalFlag) && phase == "failed" && terminalFlag
	receiptResult := validReceipt && (phase == "success" || (phase == "failed" && terminalFlag))
	if _, exists := frame["receiptId"]; exists && !receiptResult {
		return
	}
	isActive := status == "PENDING" || status == "DRAINING" || status == "UPDATING"
	if !isActive {
		if receiptResult {
			sendAck("EXECUTOR_UPGRADE_RESULT_ACK")
		}
		return
	}
	now := time.Now().UTC()
	deadline := timeToDBString(now.Add(30 * time.Minute))
	switch phase {
	case "accepted":
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE executor_update_task SET next_attempt_at = ?, gmt_modified = ? WHERE id = ?`, deadline, timeToDBString(now), taskID)
	case "draining":
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE executor_update_task SET status = 'DRAINING', next_attempt_at = ?, gmt_modified = ? WHERE id = ?`, deadline, timeToDBString(now), taskID)
	case "downloading", "applying":
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE executor_update_task SET status = 'UPDATING', next_attempt_at = ?, gmt_modified = ? WHERE id = ?`, deadline, timeToDBString(now), taskID)
	case "success":
		curVer, _ := frame["currentVersion"].(string)
		if strings.TrimSpace(curVer) == "" {
			curVer, _ = frame["version"].(string)
		}
		if cmp, ok := compareSemver(curVer, targetVer); !ok || cmp < 0 {
			_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE executor_update_task SET status = 'UPDATING', next_attempt_at = ?, gmt_modified = ? WHERE id = ?`, deadline, timeToDBString(now), taskID)
			return
		}
		e.presence.RecordVersion(executorID, strings.TrimSpace(curVer))
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE executor_update_task SET status = 'SUCCESS', completed_at = ?, gmt_modified = ? WHERE id = ?`, timeToDBString(now), timeToDBString(now), taskID)
	case "failed":
		errMsg, _ := frame["error"].(string)
		if strings.TrimSpace(errMsg) == "" {
			errMsg = "客户端升级失败"
		}
		errMsg = truncateRunes(errMsg, 1000)
		nextAttemptCount := attempts + 1
		if maxAttempts <= 0 {
			maxAttempts = 3
		}
		exhausted := terminalFailure || nextAttemptCount >= maxAttempts
		if exhausted {
			_, _ = e.d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE executor_update_task SET status = 'FAILED', attempt_count = ?, last_error = ?, next_attempt_at = NULL, delivered_at = NULL, completed_at = ?, gmt_modified = ? WHERE id = ?`,
				nextAttemptCount, errMsg, timeToDBString(now), timeToDBString(now), taskID,
			)
		} else {
			backoffSec := 60
			if nextAttemptCount > 1 {
				backoffSec = 300
			}
			_, _ = e.d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE executor_update_task SET status = 'PENDING', attempt_count = ?, last_error = ?, next_attempt_at = ?, delivered_at = NULL, gmt_modified = ? WHERE id = ?`,
				nextAttemptCount, errMsg, timeToDBString(now.Add(time.Duration(backoffSec)*time.Second)), timeToDBString(now), taskID,
			)
		}
	default:
		return
	}
	if receiptResult {
		sendAck("EXECUTOR_UPGRADE_RESULT_ACK")
	}
}

// --- Daemon Executor Environment Variables & Platform Runtime Auto-Update ---

func (e *Engine) handleDaemonExecutorEnvVars(w http.ResponseWriter, r *http.Request) {
	execID, bizErr := httpx.PathInt64(r, "executorId")
	if bizErr != nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	authHeader := r.Header.Get("Authorization")
	if !strings.HasPrefix(authHeader, "Bearer ") {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	plainToken := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
	if plainToken == "" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	auth, ok := e.authenticateExecutor(r.Context(), execID, plainToken)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var agentTenantID int64
	var onlineVer sql.NullInt64
	err := e.d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT tenant_id, online_version_id FROM agent WHERE id = ? AND is_deleted = 0 LIMIT 1`,
		auth.AgentID,
	).Scan(&agentTenantID, &onlineVer)
	if err != nil || agentTenantID != auth.TenantID {
		w.WriteHeader(http.StatusConflict)
		return
	}
	envVars, err := e.resolveAgentEnvironmentVariables(r.Context(), auth.TenantID, nullInt64Ptr(onlineVer))
	if err != nil {
		w.WriteHeader(http.StatusConflict)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	result.WriteJSON(w, http.StatusOK, map[string]any{
		"environmentVariables": envVars,
	})
}

func (e *Engine) handlePlatformRuntimeAutoUpdateView(w http.ResponseWriter, r *http.Request) {
	if _, bizErr := e.requireSignedIn(r); bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	enabled := true
	if e.d != nil {
		enabled = e.d.Config.ExecutorAutoUpdateEnabled
	}
	result.WriteOK(w, RuntimeAutoUpdateVO{
		ExecutorAutoUpdateEnabled: enabled,
		TargetVersion:             e.targetRuntimeVersion(),
	})
}

func containsStr(slice []string, target string) bool {
	for _, s := range slice {
		if s == target {
			return true
		}
	}
	return false
}
