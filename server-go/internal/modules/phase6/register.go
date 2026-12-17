package phase6

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/authctx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/crypto"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const (
	phaseNumber = 6

	accessReadOnly  = "READ_ONLY"
	accessReadWrite = "READ_WRITE"
	accessAdmin     = "ADMIN"

	executorTokenSalt         = "autowonder-executor"
	executorTokenPrefixB64    = "b64:"
	executorTokenPrefixSHA256 = "sha256:"

	channelPlatformAssistant     = "PLATFORM_ASSISTANT"
	channelPlatformIntelligence  = "PLATFORM_INTELLIGENCE"
	channelWorkitemClarification = "WORKITEM_CLARIFICATION"
	channelSquadWorkflow         = "SQUAD_WORKFLOW"
)

// Engine coordinates all Phase 6 MCP, Conversation, AI Session, AI Usage, and Scheduled Job services.
type Engine struct {
	d              *app.Deps
	tools          map[string]*mcpToolDef
	toolOrder      []string
	platformSkills []PlatformSkillVO
}

func newEngine(d *app.Deps) *Engine {
	e := &Engine{
		d:              d,
		tools:          make(map[string]*mcpToolDef, 160),
		toolOrder:      make([]string, 0, 160),
		platformSkills: buildPlatformSkillCatalog(),
	}
	e.initMcpToolCatalog()
	return e
}

// Register wires all 63 Phase 6 HTTP routes, all 157 MCP tools, and all 9 scheduled jobs.
func Register(reg *registry.Registry, d *app.Deps) {
	e := newEngine(d)

	// 1. Register all 63 HTTP routes with exact phase_6.json LedgerIDs
	e.registerAiRoutes(reg)
	e.registerAiUsageRoutes(reg)
	e.registerConversationRoutes(reg)
	e.registerMcpRoutes(reg)

	// 2. Register all 157 MCP tools into the manifest registry
	for _, name := range e.toolOrder {
		td := e.tools[name]
		reg.RegisterMcpTool(registry.McpToolMeta{
			Name:        td.Name,
			Phase:       phaseNumber,
			Description: td.Description,
			InputSchema: cloneSchemaMap(td.InputSchema),
		})
	}

	// 3. Register all 9 Phase 6 scheduled jobs
	e.registerJobs(reg)
}

func handleRoute(reg *registry.Registry, ledgerID, method, path string, fn http.HandlerFunc) {
	reg.Handle(registry.RouteMeta{
		LedgerID: ledgerID,
		Phase:    phaseNumber,
		Method:   method,
		Path:     path,
	}, path, fn)
}

func requireAuth(r *http.Request) (*authctx.Principal, *result.BizError) {
	p := authctx.FromRequest(r)
	if p == nil || p.UserID <= 0 {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	return p, nil
}

func levelRank(lvl string) int {
	switch strings.ToUpper(strings.TrimSpace(lvl)) {
	case "OWNER", "ADMIN":
		return 3
	case "MEMBER", "DEVELOPER", "READ_WRITE":
		return 2
	case "READ_ONLY":
		return 1
	default:
		return 0
	}
}

func normalizeAccessLevel(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "OWNER", "ADMIN":
		return accessAdmin
	case "MEMBER", "DEVELOPER", "READ_WRITE":
		return accessReadWrite
	case "READ_ONLY":
		return accessReadOnly
	default:
		return accessReadOnly
	}
}

func minAccessLevel(a, b string) string {
	if levelRank(a) <= levelRank(b) {
		return normalizeAccessLevel(a)
	}
	return normalizeAccessLevel(b)
}

func accessAllows(have, required string) bool {
	return levelRank(have) >= levelRank(required)
}

func requireWS(r *http.Request, d *app.Deps, requiredLevel, action string, domains ...string) (*authctx.Principal, *result.BizError) {
	p, be := requireAuth(r)
	if be != nil {
		return nil, be
	}
	if p.CurrentWorkspaceID <= 0 {
		return nil, result.FromErrorDef(result.ErrWorkspaceNotMember, http.StatusForbidden)
	}
	if p.IsAdmin {
		return p, nil
	}
	if !accessAllows(p.WorkspaceRole, requiredLevel) {
		errOut := result.FromErrorDef(result.ErrWorkspaceAccessInsufficient, http.StatusForbidden)
		errOut.Data = map[string]any{
			"current":  p.WorkspaceRole,
			"required": requiredLevel,
			"action":   action,
		}
		return nil, errOut
	}
	if strings.EqualFold(requiredLevel, accessReadWrite) && !strings.EqualFold(p.WorkspaceRole, accessAdmin) && len(domains) > 0 && d != nil && d.Store != nil {
		roDomains := loadMemberReadOnlyDomains(r.Context(), d, p.CurrentWorkspaceID, p.UserID)
		for _, dom := range domains {
			key := strings.ToUpper(strings.TrimSpace(dom))
			if roDomains[key] {
				errOut := result.FromErrorDef(result.ErrWorkspaceAccessInsufficient, http.StatusForbidden)
				errOut.Data = map[string]any{
					"current":  accessReadOnly,
					"required": requiredLevel,
					"action":   action,
					"domain":   dom,
				}
				return nil, errOut
			}
		}
	}
	return p, nil
}

func loadMemberReadOnlyDomains(ctx context.Context, d *app.Deps, workspaceID, userID int64) map[string]bool {
	out := make(map[string]bool)
	if d == nil || d.Store == nil {
		return out
	}
	var roJSON, forbiddenJSON sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT r.read_only_domains, m.forbidden_domains
		 FROM org_member m
		 LEFT JOIN workspace_role r ON r.id = m.role_id AND r.is_deleted = 0
		 WHERE m.tenant_id = ? AND m.user_id = ? AND m.status = 0 AND m.is_deleted = 0
		 LIMIT 1`,
		workspaceID, userID,
	).Scan(&roJSON, &forbiddenJSON)
	if err != nil {
		return out
	}
	parseDomainsInto := func(raw sql.NullString) {
		if !raw.Valid || strings.TrimSpace(raw.String) == "" {
			return
		}
		var arr []string
		if json.Unmarshal([]byte(raw.String), &arr) == nil {
			for _, item := range arr {
				k := strings.ToUpper(strings.TrimSpace(item))
				if k != "" {
					out[k] = true
				}
			}
		}
	}
	parseDomainsInto(roJSON)
	parseDomainsInto(forbiddenJSON)
	return out
}

func resolveLiveWorkspaceAccess(ctx context.Context, d *app.Deps, workspaceID, userID int64) (string, *result.BizError) {
	if d == nil || d.Store == nil {
		return "", result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	var orgCount int
	if err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM org WHERE id = ? AND status = 0 AND is_deleted = 0`,
		workspaceID,
	).Scan(&orgCount); err != nil || orgCount == 0 {
		return "", result.FromErrorDef(result.ErrOrgNotFoundOrNoPermission, http.StatusForbidden)
	}

	var isAdmin int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT is_admin FROM user WHERE id = ? AND is_deleted = 0 LIMIT 1`,
		userID,
	).Scan(&isAdmin)

	var accessLvl sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT access_level FROM org_member WHERE tenant_id = ? AND user_id = ? AND status = 0 AND is_deleted = 0 LIMIT 1`,
		workspaceID, userID,
	).Scan(&accessLvl)
	if err != nil {
		if isAdmin == 1 {
			return accessAdmin, nil
		}
		return "", result.FromErrorDef(result.ErrWorkspaceNotMember, http.StatusForbidden)
	}
	return normalizeAccessLevel(accessLvl.String), nil
}

func effectivePublicBaseURL(ctx context.Context, d *app.Deps) string {
	base := "http://127.0.0.1:7001"
	if d != nil && strings.TrimSpace(d.Config.PublicBaseURL) != "" {
		base = strings.TrimRight(strings.TrimSpace(d.Config.PublicBaseURL), "/")
	}
	if d != nil && d.Store != nil {
		var custom sql.NullString
		err := d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT domain FROM platform_branding_config WHERE id = 1 LIMIT 1`,
		).Scan(&custom)
		if err == nil && custom.Valid && strings.TrimSpace(custom.String) != "" {
			base = strings.TrimRight(strings.TrimSpace(custom.String), "/")
		}
	}
	return base
}

func effectiveRuntimeVersion(d *app.Deps) string {
	if d != nil && strings.TrimSpace(d.Config.RecommendedRuntimeVersion) != "" {
		return strings.TrimSpace(d.Config.RecommendedRuntimeVersion)
	}
	return "0.3.48"
}

func nowISO() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
}

func nowSQL() string {
	return time.Now().UTC().Format("2006-01-02 15:04:05.000")
}

func formatDBTime(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05.000",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Format("2006-01-02T15:04:05.000Z")
		}
	}
	return s
}

func parseTimeAny(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05.000",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05.000Z",
		"2006-01-02T15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func formatNullTimePtr(ns sql.NullString) *string {
	if !ns.Valid || strings.TrimSpace(ns.String) == "" {
		return nil
	}
	v := formatDBTime(ns.String)
	return &v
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

func resolvePlainExecutorToken(d *app.Deps, tokenRef string) string {
	if strings.HasPrefix(tokenRef, crypto.EnvelopePrefix) {
		if d != nil && d.Crypto != nil {
			if plain, err := d.Crypto.Decrypt(tokenRef); err == nil {
				return plain
			}
		}
		return ""
	}
	if strings.HasPrefix(tokenRef, executorTokenPrefixB64) {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(tokenRef, executorTokenPrefixB64))
		if err != nil {
			return ""
		}
		return string(raw)
	}
	return ""
}

func validateExecutorTokenRef(d *app.Deps, tokenRef, plainToken string) bool {
	if tokenRef == "" || plainToken == "" {
		return false
	}
	if strings.HasPrefix(tokenRef, crypto.EnvelopePrefix) || strings.HasPrefix(tokenRef, executorTokenPrefixB64) {
		stored := resolvePlainExecutorToken(d, tokenRef)
		return stored != "" && subtle.ConstantTimeCompare([]byte(stored), []byte(plainToken)) == 1
	}
	sum := sha256.Sum256([]byte(executorTokenSalt + plainToken))
	expected := executorTokenPrefixSHA256 + hex.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(expected), []byte(tokenRef)) == 1
}

func isExecutorLiveOnline(ctx context.Context, d *app.Deps, executorID int64) bool {
	if executorID <= 0 || d == nil {
		return false
	}
	if d.IsExecutorOnline != nil && d.IsExecutorOnline(executorID) {
		return true
	}
	if d.KV != nil {
		if _, ok := d.KV.Get("exec:presence:" + strconv.FormatInt(executorID, 10)); ok {
			return true
		}
	}
	if d.Store != nil {
		var status string
		err := d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT status FROM executor WHERE id = ? AND is_deleted = 0 LIMIT 1`,
			executorID,
		).Scan(&status)
		if err == nil && (status == "ONLINE" || status == "BUSY") {
			return true
		}
	}
	return false
}

func insertAuditLog(ctx context.Context, d *app.Deps, tenantID, actorID int64, module, action, targetType string, targetID int64, detail map[string]any) {
	if d == nil || d.Store == nil || tenantID <= 0 {
		return
	}
	detailBytes := []byte("{}")
	if len(detail) > 0 {
		if b, err := json.Marshal(detail); err == nil {
			detailBytes = b
		}
	}
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO audit_log (tenant_id, actor_id, module, action, target_type, target_id, detail_json, gmt_create)
		 VALUES (?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)`,
		tenantID, actorID, module, action, targetType, targetID, string(detailBytes),
	)
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func writeBoundedJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func cloneSchemaMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	raw, err := json.Marshal(src)
	if err != nil {
		out := make(map[string]any, len(src))
		for k, v := range src {
			out[k] = v
		}
		return out
	}
	var dst map[string]any
	if err := json.Unmarshal(raw, &dst); err != nil {
		return src
	}
	return dst
}

func fmtInt64(v int64) string {
	return fmt.Sprintf("%d", v)
}
