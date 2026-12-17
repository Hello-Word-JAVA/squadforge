package phase4

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/authctx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/crypto"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/i18n"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const (
	phaseNumber          = 4
	broadcastChannel     = "node:dispatch:broadcast"
	presenceTTL          = 90 * time.Second
	tokenSalt            = "autowonder-executor"
	tokenPrefixB64       = "b64:"
	tokenPrefixSHA256    = "sha256:"
	defaultMaxConcurrent = 5
)

var (
	envVarNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	reservedEnv  = map[string]bool{
		"PATH": true, "HOME": true, "USER": true, "SHELL": true,
		"PWD": true, "TMPDIR": true, "TEMP": true, "TMP": true,
		"LD_PRELOAD": true, "LD_LIBRARY_PATH": true, "DYLD_INSERT_LIBRARIES": true,
		"NODE_OPTIONS": true, "JAVA_TOOL_OPTIONS": true,
		"SQUADFORGE_EXECUTOR_TOKEN": true, "SQUADFORGE_EXECUTOR_ID": true,
		"SQUADFORGE_SERVER_WS_URL": true, "SQUADFORGE_DISPATCH_MCP_TOKEN": true,
		"AUTOWONDER_EXECUTOR_TOKEN": true, "AUTOWONDER_EXECUTOR_ID": true,
		"AUTOWONDER_SERVER_WS_URL": true, "AUTOWONDER_DISPATCH_MCP_TOKEN": true,
	}
)

// Engine coordinates all Phase 4 Executor, WebSocket, Realtime, Dispatch, Guidance, Recovery, Trace, and DebugLog services.
type Engine struct {
	d         *app.Deps
	nodeID    string
	sessions  *SessionRegistry
	presence  *PresenceManager
	scheduler *InboundFrameScheduler
	realtime  *RealtimeHub

	hbPersistMu   sync.Mutex
	hbPersistedAt map[int64]time.Time

	judgedVerMu    sync.Mutex
	judgedVersions map[int64]string

	rrMu     sync.Mutex
	rrCursor map[int64]int
}

func newEngine(d *app.Deps) *Engine {
	nodeID := "node-" + uuid.NewString()[:8]
	sessions := NewSessionRegistry()
	presence := NewPresenceManager(d, nodeID)
	e := &Engine{
		d:              d,
		nodeID:         nodeID,
		sessions:       sessions,
		presence:       presence,
		realtime:       NewRealtimeHub(d),
		hbPersistedAt:  make(map[int64]time.Time),
		judgedVersions: make(map[int64]string),
		rrCursor:       make(map[int64]int),
	}
	e.scheduler = NewInboundFrameScheduler(sessions)
	return e
}

// Register wires all 49 Phase 4 HTTP routes, 2 WebSocket endpoints, 5 scheduled jobs, and cross-module app.Deps hooks.
func Register(reg *registry.Registry, d *app.Deps) {
	e := newEngine(d)

	// Populate cross-module hooks on app.Deps
	d.OnWorkitemAssigned = e.OnWorkitemAssigned
	d.SendExecutorFrame = e.SendExecutorFrame
	d.IsExecutorOnline = e.presence.IsOnline
	d.OnlineExecutorIDs = e.presence.OnlineExecutorIDs
	d.BroadcastRealtime = e.realtime.BroadcastRealtime

	// Subscribe to cross-node executor mailbox if KV is available
	if d.KV != nil {
		e.startMailboxSubscriber()
	}

	// Register WebSocket endpoints
	reg.RegisterWS(registry.WsMeta{Path: "/ws", Phase: phaseNumber}, e.handleBrowserRealtimeWS)
	reg.RegisterWS(registry.WsMeta{Path: "/ws/executor", Phase: phaseNumber}, e.handleExecutorWS)

	// Register Scheduled Jobs with supervised periodic runners (managed centrally by reg.StartJobs)
	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:debuglog.DebugLogReconciliationTask",
		Phase:    phaseNumber,
		Interval: 2 * time.Minute,
		Run: func(ctx context.Context) error {
			e.SweepDebugLogReconciliation(ctx)
			return nil
		},
	})
	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:dispatch.DispatchCompensationTask",
		Phase:    phaseNumber,
		Interval: 15 * time.Second,
		Run: func(ctx context.Context) error {
			e.SweepDispatchCompensation(ctx)
			return nil
		},
	})
	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:dispatch.DispatchGuidanceService",
		Phase:    phaseNumber,
		Interval: 5 * time.Second,
		Run: func(ctx context.Context) error {
			e.SweepGuidanceDelivery(ctx)
			return nil
		},
	})
	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:executor.ExecutorUpdateScheduler",
		Phase:    phaseNumber,
		Interval: 30 * time.Second,
		Run: func(ctx context.Context) error {
			e.SweepExecutorUpdates(ctx)
			return nil
		},
	})
	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:executor.ProviderModelCatalogScheduler",
		Phase:    phaseNumber,
		Interval: 5 * time.Minute,
		Run: func(ctx context.Context) error {
			e.SweepModelCatalogs(ctx)
			return nil
		},
	})

	// Register all 49 HTTP routes
	e.registerExecutorRoutes(reg)
	e.registerDispatchRoutes(reg)
	e.registerTraceAndDebugLogRoutes(reg)
}

func route(reg *registry.Registry, id, method, path string, h http.HandlerFunc) {
	reg.Handle(registry.RouteMeta{
		LedgerID: id,
		Phase:    phaseNumber,
		Method:   method,
		Path:     path,
	}, path, h)
}

// --- Authentication & Authorization Helpers ---

func (e *Engine) resolvePrincipal(r *http.Request) (*authctx.Principal, *result.BizError) {
	if p := authctx.FromRequest(r); p != nil {
		return p, nil
	}
	if e.d == nil || e.d.JWT == nil || e.d.Store == nil {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	authHeader := r.Header.Get("Authorization")
	if !strings.HasPrefix(authHeader, "Bearer ") {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	rawToken := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
	if rawToken == "" {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	payload, err := e.d.JWT.Parse(rawToken)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	if payload.JTI != "" && e.d.KV != nil {
		if _, blacklisted := e.d.KV.Get("jwt:blacklist:" + payload.JTI); blacklisted {
			return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
		}
	}
	var uid int64
	var username string
	var status, isAdmin int
	err = e.d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT id, username, status, is_admin FROM user WHERE id = ? AND is_deleted = 0 LIMIT 1`,
		payload.UserID,
	).Scan(&uid, &username, &status, &isAdmin)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	if status != 0 {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	loc := i18n.ParseAcceptLanguage(r.Header.Get("Accept-Language"))
	p := &authctx.Principal{
		UserID:   uid,
		Username: username,
		IsAdmin:  isAdmin == 1,
		Locale:   loc,
		JTI:      payload.JTI,
		RawToken: rawToken,
	}
	if payload.CurrentWorkspaceID != nil {
		wsID := *payload.CurrentWorkspaceID
		var usable int
		_ = e.d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT COUNT(1) FROM org WHERE id = ? AND is_deleted = 0 AND status = 0`,
			wsID,
		).Scan(&usable)
		if usable == 0 {
			return nil, result.FromErrorDef(result.ErrOrgDeletedOrDisabled, http.StatusOK)
		}
		var accessLvl sql.NullString
		mErr := e.d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT access_level FROM org_member WHERE tenant_id = ? AND user_id = ? AND is_deleted = 0 AND status = 0 LIMIT 1`,
			wsID, uid,
		).Scan(&accessLvl)
		if mErr != nil {
			if isAdmin == 1 {
				p.CurrentWorkspaceID = wsID
				p.WorkspaceRole = "ADMIN"
			} else {
				return nil, result.FromErrorDef(result.ErrWorkspaceNotMember, http.StatusForbidden)
			}
		} else {
			p.CurrentWorkspaceID = wsID
			p.WorkspaceRole = normalizeRole(accessLvl.String)
		}
	}
	return p, nil
}

func normalizeRole(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "OWNER", "ADMIN":
		return "ADMIN"
	case "MEMBER", "DEVELOPER", "READ_WRITE":
		return "READ_WRITE"
	default:
		return "READ_ONLY"
	}
}

func roleRank(lvl string) int {
	switch strings.ToUpper(lvl) {
	case "ADMIN":
		return 3
	case "READ_WRITE":
		return 2
	case "READ_ONLY":
		return 1
	default:
		return 0
	}
}

func (e *Engine) requireSignedIn(r *http.Request) (*authctx.Principal, *result.BizError) {
	return e.resolvePrincipal(r)
}

func (e *Engine) requireWorkspace(r *http.Request, requiredLevel, action string) (*authctx.Principal, int64, *result.BizError) {
	p, err := e.resolvePrincipal(r)
	if err != nil {
		return nil, 0, err
	}
	if p.CurrentWorkspaceID <= 0 {
		return nil, 0, result.FromErrorDef(result.ErrWorkspaceNotMember, http.StatusForbidden)
	}
	if !p.IsAdmin && roleRank(p.WorkspaceRole) < roleRank(requiredLevel) {
		be := result.FromErrorDef(result.ErrWorkspaceAccessInsufficient, http.StatusForbidden)
		be.Data = map[string]any{
			"current":  p.WorkspaceRole,
			"required": requiredLevel,
			"action":   action,
		}
		return nil, 0, be
	}
	return p, p.CurrentWorkspaceID, nil
}

// --- Executor Token Issuing, Encryption & Validation ---

func (e *Engine) issueExecutorToken(executorID int64) (plaintext, tokenRef string, err error) {
	buf := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", "", err
	}
	plaintext = fmt.Sprintf("exec_%d_%s", executorID, base64.RawURLEncoding.EncodeToString(buf))
	if e.d != nil && e.d.Crypto != nil {
		enc, encErr := e.d.Crypto.Encrypt(plaintext)
		if encErr == nil {
			return plaintext, enc, nil
		}
	}
	tokenRef = tokenPrefixB64 + base64.StdEncoding.EncodeToString([]byte(plaintext))
	return plaintext, tokenRef, nil
}

func (e *Engine) resolveExecutorToken(tokenRef string) string {
	if tokenRef == "" {
		return ""
	}
	if strings.HasPrefix(tokenRef, crypto.EnvelopePrefix) && e.d != nil && e.d.Crypto != nil {
		plain, err := e.d.Crypto.Decrypt(tokenRef)
		if err == nil {
			return plain
		}
		return ""
	}
	if strings.HasPrefix(tokenRef, tokenPrefixB64) {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(tokenRef, tokenPrefixB64))
		if err != nil {
			return ""
		}
		return string(raw)
	}
	return ""
}

func (e *Engine) validateExecutorToken(tokenRef, plainToken string) bool {
	if tokenRef == "" || plainToken == "" {
		return false
	}
	if strings.HasPrefix(tokenRef, crypto.EnvelopePrefix) || strings.HasPrefix(tokenRef, tokenPrefixB64) {
		stored := e.resolveExecutorToken(tokenRef)
		return stored != "" && subtle.ConstantTimeCompare([]byte(stored), []byte(plainToken)) == 1
	}
	sum := sha256.Sum256([]byte(tokenSalt + plainToken))
	expected := tokenPrefixSHA256 + hex.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(expected), []byte(tokenRef)) == 1
}

type executorAuthInfo struct {
	ExecutorID int64
	AgentID    int64
	TenantID   int64
}

func (e *Engine) authenticateExecutor(ctx context.Context, executorID int64, plainToken string) (*executorAuthInfo, bool) {
	if e.d == nil || e.d.Store == nil || executorID <= 0 || plainToken == "" {
		return nil, false
	}
	var id, tenantID, agentID int64
	var tokenRef sql.NullString
	var isDeleted int
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, tenant_id, agent_id, token_ref, is_deleted FROM executor WHERE id = ? LIMIT 1`,
		executorID,
	).Scan(&id, &tenantID, &agentID, &tokenRef, &isDeleted)
	if err != nil || isDeleted != 0 || !tokenRef.Valid {
		return nil, false
	}
	if !e.validateExecutorToken(tokenRef.String, plainToken) {
		return nil, false
	}
	return &executorAuthInfo{
		ExecutorID: id,
		AgentID:    agentID,
		TenantID:   tenantID,
	}, true
}

// resolveAgentEnvironmentVariables decrypts environment variables bound to an agent_version_id.
func (e *Engine) resolveAgentEnvironmentVariables(ctx context.Context, tenantID int64, agentVersionID *int64) (map[string]string, error) {
	out := make(map[string]string)
	if agentVersionID == nil || *agentVersionID <= 0 || e.d == nil || e.d.Store == nil {
		return out, nil
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT r.tenant_id, r.agent_version_id, r.environment_variable_id,
		        v.id, v.tenant_id, v.name, v.credential_ref
		 FROM agent_environment_variable_ref r
		 LEFT JOIN environment_variable v ON v.id = r.environment_variable_id AND v.is_deleted = 0
		 WHERE r.tenant_id = ? AND r.agent_version_id = ?
		 ORDER BY v.name ASC`,
		tenantID, *agentVersionID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	seenUpper := make(map[string]bool)
	for rows.Next() {
		var refTenantID, refVerID, refEnvID int64
		var varID, varTenantID sql.NullInt64
		var name, credRef sql.NullString
		if err := rows.Scan(&refTenantID, &refVerID, &refEnvID, &varID, &varTenantID, &name, &credRef); err != nil {
			return nil, err
		}
		if !varID.Valid || varID.Int64 != refEnvID || !varTenantID.Valid || varTenantID.Int64 != tenantID || !name.Valid || !credRef.Valid {
			return nil, fmt.Errorf("agent environment variable reference is unavailable")
		}
		envName := name.String
		if len(envName) == 0 || len(envName) > 128 || !envVarNameRe.MatchString(envName) || reservedEnv[strings.ToUpper(envName)] {
			return nil, fmt.Errorf("agent environment variable name is invalid or reserved: %s", envName)
		}
		up := strings.ToUpper(envName)
		if seenUpper[up] {
			return nil, fmt.Errorf("duplicate environment variable name: %s", envName)
		}
		seenUpper[up] = true

		val := credRef.String
		if strings.HasPrefix(val, crypto.EnvelopePrefix) {
			if e.d.Crypto == nil {
				return nil, fmt.Errorf("secret crypto unavailable")
			}
			dec, decErr := e.d.Crypto.Decrypt(val)
			if decErr != nil {
				return nil, fmt.Errorf("environment variable decryption failed")
			}
			val = dec
		}
		out[envName] = val
	}
	return out, nil
}

// --- Common Time & JSON Helpers ---

func nowDBString() string {
	return time.Now().UTC().Format("2006-01-02 15:04:05.000")
}

func timeToDBString(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04:05.000")
}

func parseDBTime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05.000",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05.000Z",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func nullTimeISO(ns sql.NullString) *string {
	if !ns.Valid || strings.TrimSpace(ns.String) == "" {
		return nil
	}
	if t, ok := parseDBTime(ns.String); ok {
		iso := t.UTC().Format("2006-01-02T15:04:05.000Z")
		return &iso
	}
	v := ns.String
	return &v
}

func nullStringPtr(ns sql.NullString) *string {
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

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || s == "" {
		return s
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}
