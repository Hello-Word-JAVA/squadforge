package phase7

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/modules/phase1"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/authctx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/i18n"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const phaseNumber = 7

// MailSendFunc overrides network SMTP delivery when set in tests or custom transports.
type MailSendFunc func(cfg MailConfig, password, recipient, subject, body string) error

// ImDeliverFunc overrides external IM HTTP push when set in tests or custom transports.
type ImDeliverFunc func(provider, externalUserID, title, markdown string) error

var (
	hookMu         sync.RWMutex
	customMailSend MailSendFunc
	customImSend   ImDeliverFunc
)

// SetMailSenderHook installs an optional custom SMTP delivery hook (pass nil to restore default net/smtp).
func SetMailSenderHook(fn MailSendFunc) {
	hookMu.Lock()
	defer hookMu.Unlock()
	customMailSend = fn
}

// SetImDeliveryHook installs an optional custom IM provider send hook (pass nil to restore default sender).
func SetImDeliveryHook(fn ImDeliverFunc) {
	hookMu.Lock()
	defer hookMu.Unlock()
	customImSend = fn
}

func getMailSenderHook() MailSendFunc {
	hookMu.RLock()
	defer hookMu.RUnlock()
	return customMailSend
}

func getImDeliveryHook() ImDeliverFunc {
	hookMu.RLock()
	defer hookMu.RUnlock()
	return customImSend
}

// Register mounts all 106 Phase 7 HTTP routes and registers all 6 Phase 7 scheduled jobs.
func Register(reg *registry.Registry, d *app.Deps) {
	registerScheduledTaskRoutes(reg, d)
	registerNotificationRoutes(reg, d)
	registerImRoutes(reg, d)
	registerEmailRoutes(reg, d)
	registerIntegrationRoutes(reg, d)
	registerEvolutionRoutes(reg, d)
	registerPhase7Jobs(reg, d)
}

func handleRoute(reg *registry.Registry, ledgerID, method, path string, fn http.HandlerFunc) {
	reg.Handle(registry.RouteMeta{
		LedgerID: ledgerID,
		Phase:    phaseNumber,
		Method:   method,
		Path:     path,
	}, path, fn)
}

func registerPhase7Jobs(reg *registry.Registry, d *app.Deps) {
	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:scheduledtask.ScheduledTaskScannerLifecycle",
		Phase:    phaseNumber,
		Interval: 1 * time.Second,
		Run: func(ctx context.Context) error {
			RunScheduledTaskScanner(ctx, d)
			return nil
		},
	})
	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:scheduledtask.ScheduledTaskRunCompensationTask",
		Phase:    phaseNumber,
		Interval: 2 * time.Second,
		Run: func(ctx context.Context) error {
			RunScheduledTaskCompensation(ctx, d)
			return nil
		},
	})
	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:im.ImSchedulerConfiguration",
		Phase:    phaseNumber,
		Interval: 2 * time.Second,
		Run: func(ctx context.Context) error {
			RunImNotificationQueueSweep(ctx, d)
			return nil
		},
	})
	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:integration.AoneInboundPoller",
		Phase:    phaseNumber,
		Interval: 30 * time.Second,
		Run: func(_ context.Context) error {
			if d != nil && d.KV != nil {
				d.KV.Set("metrics:aone_inbound:heartbeat", fmt.Sprintf("%d", time.Now().UTC().Unix()), 2*time.Minute)
			}
			return nil
		},
	})
	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:integration.AoneOutboxDispatcher",
		Phase:    phaseNumber,
		Interval: 10 * time.Second,
		Run: func(ctx context.Context) error {
			if d == nil || d.Store == nil {
				return nil
			}
			RunAoneOutboxDispatch(ctx, d, 50)
			return nil
		},
	})
	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:integration.DingTalkStreamLifecycle",
		Phase:    phaseNumber,
		Interval: 30 * time.Second,
		Run: func(_ context.Context) error {
			if d != nil && d.KV != nil {
				d.KV.Set("metrics:dingtalk_stream:heartbeat", fmt.Sprintf("%d", time.Now().UTC().Unix()), 2*time.Minute)
			}
			return nil
		},
	})
	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:integration.FeishuInbox",
		Phase:    phaseNumber,
		Interval: 10 * time.Second,
		Run: func(ctx context.Context) error {
			if d == nil || d.Store == nil {
				return nil
			}
			RunFeishuInboxDrain(ctx, d, 50)
			return nil
		},
	})
	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:integration.ExternalOperationRecoveryJob",
		Phase:    phaseNumber,
		Interval: 30 * time.Second,
		Run: func(ctx context.Context) error {
			if d == nil || d.Store == nil {
				return nil
			}
			RunExternalOperationRecovery(ctx, d)
			return nil
		},
	})
}

// --- Authentication & Workspace Access Helpers ---

func extractBearerToken(r *http.Request) string {
	if r == nil {
		return ""
	}
	hdr := r.Header.Get("Authorization")
	if !strings.HasPrefix(hdr, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
}

// resolvePrincipal extracts the authenticated Principal installed by phase1.BuildAuthMiddleware,
// or falls back to direct JWT verification when Phase 7 routes are tested standalone.
func resolvePrincipal(r *http.Request, d *app.Deps) (*authctx.Principal, *result.BizError) {
	if p := authctx.FromRequest(r); p != nil && p.UserID > 0 {
		if p.RestrictedEmail {
			return nil, result.FromErrorDef(result.ErrEmailRestrictedCredentialRequired, http.StatusForbidden)
		}
		return p, nil
	}
	rawToken := extractBearerToken(r)
	if rawToken == "" || d == nil || d.JWT == nil || d.Store == nil {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	if strings.HasPrefix(rawToken, "awev_") {
		if d.KV != nil {
			if _, ok := d.KV.Get("aw:email:restricted:" + rawToken); ok {
				return nil, result.FromErrorDef(result.ErrEmailRestrictedCredentialRequired, http.StatusForbidden)
			}
		}
		return nil, result.FromErrorDef(result.ErrEmailVerificationTokenInvalid, http.StatusUnauthorized)
	}
	payload, err := d.JWT.Parse(rawToken)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	if payload.JTI != "" && d.KV != nil {
		if _, blacklisted := d.KV.Get("jwt:blacklist:" + payload.JTI); blacklisted {
			return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
		}
	}
	var uid int64
	var username string
	var status, isAdmin int
	err = d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT id, username, status, is_admin FROM user WHERE id = ? AND is_deleted = 0 LIMIT 1`,
		payload.UserID,
	).Scan(&uid, &username, &status, &isAdmin)
	if err != nil || status != 0 {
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
	if payload.CurrentWorkspaceID != nil && !strings.HasPrefix(r.URL.Path, "/api/users/me/") {
		wsID := *payload.CurrentWorkspaceID
		var usable int
		_ = d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT COUNT(1) FROM org WHERE id = ? AND is_deleted = 0 AND status = 0`,
			wsID,
		).Scan(&usable)
		if usable == 0 {
			return nil, result.FromErrorDef(result.ErrOrgDeletedOrDisabled, http.StatusOK)
		}
		var accessLvl sql.NullString
		mErr := d.Store.Conn(r.Context()).QueryRowContext(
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

func requireSignedIn(r *http.Request, d *app.Deps) (*authctx.Principal, *result.BizError) {
	return resolvePrincipal(r, d)
}

func requireSystemAdmin(r *http.Request, d *app.Deps) (*authctx.Principal, *result.BizError) {
	if p := authctx.FromRequest(r); p != nil {
		return phase1.RequireSystemAdmin(r)
	}
	p, be := resolvePrincipal(r, d)
	if be != nil {
		return nil, be
	}
	if !p.IsAdmin {
		return nil, result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden)
	}
	return p, nil
}

func requireWorkspace(r *http.Request, d *app.Deps, requiredLevel, action string, domains ...string) (*authctx.Principal, int64, *result.BizError) {
	p, be := resolvePrincipal(r, d)
	if be != nil {
		return nil, 0, be
	}
	if p.CurrentWorkspaceID <= 0 {
		return nil, 0, result.FromErrorDef(result.ErrWorkspaceNotMember, http.StatusForbidden)
	}
	if !p.IsAdmin && roleRank(p.WorkspaceRole) < roleRank(requiredLevel) {
		errOut := result.FromErrorDef(result.ErrWorkspaceAccessInsufficient, http.StatusForbidden)
		errOut.Data = map[string]any{
			"current":  p.WorkspaceRole,
			"required": requiredLevel,
			"action":   action,
		}
		return nil, 0, errOut
	}
	if !p.IsAdmin && strings.EqualFold(requiredLevel, "READ_WRITE") && !strings.EqualFold(p.WorkspaceRole, "ADMIN") && len(domains) > 0 && d != nil && d.Store != nil {
		ro := loadMemberRestrictedDomains(r.Context(), d, p.CurrentWorkspaceID, p.UserID)
		for _, dom := range domains {
			if ro[strings.ToUpper(strings.TrimSpace(dom))] {
				errOut := result.FromErrorDef(result.ErrWorkspaceAccessInsufficient, http.StatusForbidden)
				errOut.Data = map[string]any{
					"current":  "READ_ONLY",
					"required": requiredLevel,
					"action":   action,
					"domain":   dom,
				}
				return nil, 0, errOut
			}
		}
	}
	return p, p.CurrentWorkspaceID, nil
}

func loadMemberRestrictedDomains(ctx context.Context, d *app.Deps, workspaceID, userID int64) map[string]bool {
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

// --- Bilingual Recipient Locale Snapshot Helper ---

// ResolveRecipientLocaleSnapshot reads `user_setting` (`setting_key = 'ui.locale'`) ONCE at enqueue/persist time
// and returns an immutable supported locale tag ("zh-CN" or "en-US", defaulting to "zh-CN").
func ResolveRecipientLocaleSnapshot(ctx context.Context, d *app.Deps, userID int64) string {
	if d == nil || d.Store == nil || userID <= 0 {
		return string(i18n.LocaleZhCN)
	}
	var valJSON sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT value_json FROM user_setting WHERE user_id = ? AND setting_key = 'ui.locale' AND is_deleted = 0 LIMIT 1`,
		userID,
	).Scan(&valJSON)
	if err != nil || !valJSON.Valid {
		return string(i18n.LocaleZhCN)
	}
	raw := strings.TrimSpace(valJSON.String)
	if raw == "" {
		return string(i18n.LocaleZhCN)
	}
	var unquoted string
	if json.Unmarshal([]byte(raw), &unquoted) == nil {
		raw = unquoted
	} else {
		raw = strings.Trim(raw, `"'`)
	}
	return string(i18n.NormalizeLocale(raw))
}

func snapshotToLocale(snapshot string) i18n.Locale {
	if !i18n.IsSupportedSnapshot(snapshot) {
		return i18n.LocaleZhCN
	}
	return i18n.NormalizeLocale(snapshot)
}

// --- Shared DB, Time, Audit & Crypto Helpers ---

func nowUTC() time.Time {
	return time.Now().UTC()
}

func nowDBTime() string {
	return time.Now().UTC().Format("2006-01-02 15:04:05.000")
}

func toDBTime(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04:05.000")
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
		"2006-01-02T15:04:05.999999999Z",
		"2006-01-02T15:04:05.000Z",
		"2006-01-02T15:04:05Z",
		"2006-01-02T15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func formatDBTimeISO(raw string) string {
	if t, ok := parseTimeAny(raw); ok {
		return t.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	return strings.TrimSpace(raw)
}

func nullTimePtr(ns sql.NullString) *string {
	if !ns.Valid || strings.TrimSpace(ns.String) == "" {
		return nil
	}
	iso := formatDBTimeISO(ns.String)
	return &iso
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

func nullIntPtr(ni sql.NullInt64) *int {
	if !ni.Valid {
		return nil
	}
	v := int(ni.Int64)
	return &v
}

func nullFloat64Ptr(nf sql.NullFloat64) *float64 {
	if !nf.Valid {
		return nil
	}
	v := nf.Float64
	return &v
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func randomURLToken(prefix string, numBytes int) string {
	if numBytes <= 0 {
		numBytes = 32
	}
	buf := make([]byte, numBytes)
	_, _ = io.ReadFull(rand.Reader, buf)
	return prefix + base64.RawURLEncoding.EncodeToString(buf)
}

func effectivePublicBaseURL(ctx context.Context, d *app.Deps) string {
	if d != nil && d.Store != nil {
		var domain sql.NullString
		_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT domain FROM platform_branding_config WHERE id = 1`).Scan(&domain)
		if domain.Valid && strings.TrimSpace(domain.String) != "" {
			dom := strings.TrimRight(strings.TrimSpace(domain.String), "/")
			if strings.HasPrefix(dom, "http://") || strings.HasPrefix(dom, "https://") {
				return dom
			}
			return "https://" + dom
		}
	}
	if d != nil && strings.TrimSpace(d.Config.PublicBaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(d.Config.PublicBaseURL), "/")
	}
	return "http://127.0.0.1:7001"
}

func artifactBucketOf(d *app.Deps) string {
	if d != nil && strings.TrimSpace(d.Config.ArtifactBucket) != "" {
		return strings.TrimSpace(d.Config.ArtifactBucket)
	}
	if d != nil && strings.TrimSpace(d.Config.DefaultBucket) != "" {
		return strings.TrimSpace(d.Config.DefaultBucket)
	}
	return "autowonder-local"
}

func recordAudit(ctx context.Context, d *app.Deps, tenantID, actorID int64, module, action, targetType string, targetID int64, detail any) {
	if d == nil || d.Store == nil || tenantID <= 0 {
		return
	}
	var detailArg any
	if detail != nil {
		if s, ok := detail.(string); ok {
			detailArg = s
		} else if b, err := json.Marshal(detail); err == nil {
			detailArg = string(b)
		}
	}
	var actorArg any
	if actorID > 0 {
		actorArg = actorID
	}
	var targetArg any
	if targetID > 0 {
		targetArg = targetID
	}
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO audit_log (tenant_id, actor_id, module, action, target_type, target_id, detail_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		tenantID, actorArg, module, action, targetType, targetArg, detailArg,
	)
}

func isDuplicateErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate") || strings.Contains(msg, "1062")
}

func mustJSONString(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func fmtInt64(v int64) string {
	return fmt.Sprintf("%d", v)
}
