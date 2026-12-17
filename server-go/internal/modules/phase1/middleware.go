package phase1

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/authctx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/i18n"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

var (
	reWorkspaceSwitch          = regexp.MustCompile(`^/api/workspaces/[0-9]+/switch$`)
	reWorkspaceLifecycle       = regexp.MustCompile(`^/api/workspaces/[0-9]+$`)
	reWorkspaceRestore         = regexp.MustCompile(`^/api/workspaces/[0-9]+/restore$`)
	reCliWorkitemUpload        = regexp.MustCompile(`^/api/cli/workitems/[0-9]+/requirement-documents$`)
	reCliScheduledUpload       = regexp.MustCompile(`^/api/cli/scheduled-tasks/[0-9]+/documents$`)
	reCliWorkitemDownloadIndex = regexp.MustCompile(`^/api/cli/workitems/[0-9]+/requirement-documents/index$`)
	reCliWorkitemDownloadBody  = regexp.MustCompile(`^/api/cli/workitems/[0-9]+/requirement-documents/[0-9]+/content$`)
	reShareWorkitem            = regexp.MustCompile(`^/api/share/workitems/awshare_[A-Za-z0-9_-]{43}(/(artifacts|requests)/[0-9]+)?$`)
	rePersonalMcpPathToken     = regexp.MustCompile(`^/api/mcp/awmcp_[A-Za-z0-9_-]{43}(?:/(?:rpc/?)?)?$`)

	reConvEventDetail  = regexp.MustCompile(`^/api/(?:platform/conversations/[^/]+|workitems/[^/]+/(?:clarification-conversations|prd/conversation)/[^/]+)/(?:events(?:/page)?|turns/page|turns/[^/]+/(?:content|questions/(?:page|[^/]+/content)|events(?:/page)?|event-summaries(?:/[^/]+/content)?))$`)
	reConvEventHistory = regexp.MustCompile(`^/api/(?:platform/conversations/[^/]+|workitems/[^/]+/clarification-conversations/[^/]+|workitems/[^/]+/prd/conversation)$`)
)

func isWhitelisted(r *http.Request) bool {
	p := r.URL.Path
	if !strings.HasPrefix(p, "/api/") {
		return true
	}
	if p == "/api/mcp" || p == "/api/integrations/dingtalk/callback" ||
		p == "/api/integrations/feishu/callback" || p == "/api/integrations/feishu/group-callback" ||
		p == "/api/integrations/capabilities" ||
		(r.Method == http.MethodGet && (p == "/api/platform/branding/public" || p == "/api/platform/branding/logo")) {
		return true
	}
	for _, pref := range []string{"/api/auth/", "/api/hello", "/api/daemon/", "/api/mcp/rpc", "/api/mcp/tools"} {
		if strings.HasPrefix(p, pref) {
			return true
		}
	}
	if rePersonalMcpPathToken.MatchString(p) ||
		reCliWorkitemUpload.MatchString(p) ||
		reCliScheduledUpload.MatchString(p) ||
		reCliWorkitemDownloadIndex.MatchString(p) ||
		reCliWorkitemDownloadBody.MatchString(p) ||
		(r.Method == http.MethodGet && reShareWorkitem.MatchString(p)) {
		return true
	}
	return false
}

func ignoresTokenWorkspace(r *http.Request) bool {
	p := r.URL.Path
	if strings.HasPrefix(p, "/api/users/me/") ||
		strings.HasPrefix(p, "/api/mcp/tokens") ||
		strings.HasPrefix(p, "/api/space-dashboard/") ||
		strings.HasPrefix(p, "/api/platform/users") ||
		strings.HasPrefix(p, "/api/workspaces/creation-requests") {
		return true
	}
	if p == "/api/workspaces" && r.Method == http.MethodPost {
		return true
	}
	if r.Method == http.MethodGet && (p == "/api/workspaces/mine" || p == "/api/workspaces/all" || p == "/api/workspaces/recycle-bin") {
		return true
	}
	if reWorkspaceSwitch.MatchString(p) || reWorkspaceRestore.MatchString(p) {
		return true
	}
	if reWorkspaceLifecycle.MatchString(p) && (r.Method == http.MethodPut || r.Method == http.MethodDelete) {
		return true
	}
	return false
}

// BuildAuthMiddleware enforces AutoWonder's AuthFilter contract (JWT / restricted token, blacklist, live user status, and workspace membership).
func BuildAuthMiddleware(d *app.Deps) registry.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			loc := i18n.ParseAcceptLanguage(r.Header.Get("Accept-Language"))
			if isWhitelisted(r) {
				next.ServeHTTP(w, r)
				return
			}
			authHeader := r.Header.Get("Authorization")
			if !strings.HasPrefix(authHeader, "Bearer ") {
				result.WriteError(w, r, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized))
				return
			}
			rawToken := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
			if rawToken == "" {
				result.WriteError(w, r, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized))
				return
			}

			// Restricted email verification credential (`awev_*`)
			if strings.HasPrefix(rawToken, "awev_") {
				uidStr, ok := d.KV.Get("aw:email:restricted:" + rawToken)
				if !ok {
					result.WriteError(w, r, result.FromErrorDef(result.ErrEmailVerificationTokenInvalid, http.StatusUnauthorized))
					return
				}
				if !(r.Method == http.MethodGet && r.URL.Path == "/api/users/me/profile") && !strings.HasPrefix(r.URL.Path, "/api/email/") {
					result.WriteError(w, r, result.FromErrorDef(result.ErrEmailRestrictedCredentialRequired, http.StatusForbidden))
					return
				}
				var uid int64
				_, _ = fmt.Sscan(uidStr, &uid)
				u, err := loadActiveUserByID(r.Context(), d, uid)
				if err != nil || u == nil {
					result.WriteError(w, r, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized))
					return
				}
				p := &authctx.Principal{
					UserID:          u.ID,
					Username:        u.Username,
					IsAdmin:         u.IsAdmin == 1,
					Locale:          loc,
					RawToken:        rawToken,
					RestrictedEmail: true,
				}
				next.ServeHTTP(w, r.WithContext(authctx.WithPrincipal(r.Context(), p)))
				return
			}

			payload, err := d.JWT.Parse(rawToken)
			if err != nil {
				result.WriteError(w, r, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized))
				return
			}
			if payload.JTI != "" {
				if _, blacklisted := d.KV.Get("jwt:blacklist:" + payload.JTI); blacklisted {
					result.WriteError(w, r, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized))
					return
				}
			}
			if revStr, hasRev := d.KV.Get(fmt.Sprintf("jwt:revoked_after:%d", payload.UserID)); hasRev {
				if revTS, pErr := strconv.ParseInt(strings.TrimSpace(revStr), 10, 64); pErr == nil && payload.IssuedAtNs <= revTS {
					result.WriteError(w, r, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized))
					return
				}
			}

			u, err := loadActiveUserByID(r.Context(), d, payload.UserID)
			if err != nil || u == nil {
				result.WriteError(w, r, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized))
				return
			}
			if u.Status == 1 && (!u.PasswordHash.Valid || u.PasswordHash.String == "DEACTIVATED") {
				result.WriteError(w, r, result.FromErrorDef(result.ErrDeactivationAccountDisabled, http.StatusUnauthorized))
				return
			}
			if u.Status == 2 {
				result.WriteError(w, r, result.FromErrorDef(result.ErrUserRegistrationPendingReview, http.StatusUnauthorized))
				return
			}

			p := &authctx.Principal{
				UserID:   u.ID,
				Username: u.Username,
				IsAdmin:  u.IsAdmin == 1,
				Locale:   loc,
				JTI:      payload.JTI,
				RawToken: rawToken,
			}

			if payload.CurrentWorkspaceID != nil && !ignoresTokenWorkspace(r) {
				wsID := *payload.CurrentWorkspaceID
				var usable int
				_ = d.Store.Conn(r.Context()).QueryRowContext(
					r.Context(),
					`SELECT COUNT(1) FROM org WHERE id = ? AND is_deleted = 0 AND status = 0`,
					wsID,
				).Scan(&usable)
				if usable == 0 {
					result.WriteError(w, r, result.FromErrorDef(result.ErrOrgDeletedOrDisabled, http.StatusOK))
					return
				}
				var accessLvl sql.NullString
				err := d.Store.Conn(r.Context()).QueryRowContext(
					r.Context(),
					`SELECT access_level FROM org_member WHERE tenant_id = ? AND user_id = ? AND is_deleted = 0 AND status = 0 LIMIT 1`,
					wsID, u.ID,
				).Scan(&accessLvl)
				if err != nil {
					if u.IsAdmin == 1 {
						p.CurrentWorkspaceID = wsID
						p.WorkspaceRole = "ADMIN"
					} else {
						result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceNotMember, http.StatusForbidden))
						return
					}
				} else {
					p.CurrentWorkspaceID = wsID
					p.WorkspaceRole = normalizeAccessRole(accessLvl.String)
				}
			}

			next.ServeHTTP(w, r.WithContext(authctx.WithPrincipal(r.Context(), p)))
		})
	}
}

func normalizeAccessRole(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "OWNER", "ADMIN":
		return "ADMIN"
	case "MEMBER", "DEVELOPER", "READ_WRITE":
		return "READ_WRITE"
	default:
		return "READ_ONLY"
	}
}

// RequireSystemAdmin returns a BizError (HTTP 403 / 10403) if the caller is not a platform administrator.
func RequireSystemAdmin(r *http.Request) (*authctx.Principal, *result.BizError) {
	p := authctx.FromRequest(r)
	if p == nil {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	if !p.IsAdmin {
		return nil, result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden)
	}
	return p, nil
}

// RequireWorkspaceAccess checks that the caller has an active workspace context with at least requiredLevel ("READ_ONLY" | "READ_WRITE" | "ADMIN").
func RequireWorkspaceAccess(r *http.Request, requiredLevel, action string) (*authctx.Principal, *result.BizError) {
	p := authctx.FromRequest(r)
	if p == nil {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	if p.CurrentWorkspaceID <= 0 {
		if p.IsAdmin {
			return p, nil
		}
		return nil, result.FromErrorDef(result.ErrWorkspaceNotMember, http.StatusForbidden)
	}
	if p.IsAdmin {
		return p, nil
	}
	if levelRank(p.WorkspaceRole) < levelRank(requiredLevel) {
		be := result.FromErrorDef(result.ErrWorkspaceAccessInsufficient, http.StatusForbidden)
		be.Data = map[string]any{
			"current":  p.WorkspaceRole,
			"required": requiredLevel,
			"action":   action,
		}
		return nil, be
	}
	return p, nil
}

func levelRank(lvl string) int {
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

type admissionLimiter struct {
	mu          sync.Mutex
	globalLimit int
	userLimit   int
	wsLimit     int
	globalInUse int
	byUser      map[int64]int
	byWS        map[int64]int
}

func newAdmissionLimiter(globalMax int) *admissionLimiter {
	if globalMax < 1 {
		globalMax = 32
	}
	uLim := 2
	if globalMax < uLim {
		uLim = globalMax
	}
	wLim := 8
	if globalMax < wLim {
		wLim = globalMax
	}
	return &admissionLimiter{
		globalLimit: globalMax,
		userLimit:   uLim,
		wsLimit:     wLim,
		byUser:      make(map[int64]int),
		byWS:        make(map[int64]int),
	}
}

func (l *admissionLimiter) tryAcquire(uid, wsID int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.globalInUse >= l.globalLimit {
		return false
	}
	if uid > 0 && l.byUser[uid] >= l.userLimit {
		return false
	}
	if wsID > 0 && l.byWS[wsID] >= l.wsLimit {
		return false
	}
	l.globalInUse++
	if uid > 0 {
		l.byUser[uid]++
	}
	if wsID > 0 {
		l.byWS[wsID]++
	}
	return true
}

func (l *admissionLimiter) release(uid, wsID int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.globalInUse > 0 {
		l.globalInUse--
	}
	if uid > 0 {
		if l.byUser[uid] <= 1 {
			delete(l.byUser, uid)
		} else {
			l.byUser[uid]--
		}
	}
	if wsID > 0 {
		if l.byWS[wsID] <= 1 {
			delete(l.byWS, wsID)
		} else {
			l.byWS[wsID]--
		}
	}
}

// BuildConversationAdmissionMiddleware enforces ConversationEventReadAdmissionFilter & bounded write protection.
func BuildConversationAdmissionMiddleware() registry.Middleware {
	lim := newAdmissionLimiter(32)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || (!reConvEventDetail.MatchString(r.URL.Path) && !reConvEventHistory.MatchString(r.URL.Path)) {
				next.ServeHTTP(w, r)
				return
			}
			var uid, wsID int64
			if p := authctx.FromRequest(r); p != nil {
				uid = p.UserID
				wsID = p.CurrentWorkspaceID
			}
			if !lim.tryAcquire(uid, wsID) {
				loc := authctx.LocaleFromRequest(r)
				msg := i18n.Render(result.ErrRateLimited.MessageKey, nil, result.ErrRateLimited.DefaultZh, loc)
				w.Header().Set("Retry-After", "3")
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("Content-Type", "application/json;charset=UTF-8")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = fmt.Fprintf(w, `{"success":false,"code":"10429","message":%q,"data":null}`, msg)
				return
			}
			defer lim.release(uid, wsID)
			w.Header().Set("Cache-Control", "no-store")
			next.ServeHTTP(w, r)
		})
	}
}

// EnsurePlatformAdminInitialized implements SystemAdminBootstrap one-time `platform_admin_init` promotion on startup.
func EnsurePlatformAdminInitialized(ctx context.Context, d *app.Deps) error {
	var initCount int
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM platform_admin_init WHERE id = 1 AND initialized = 1`).Scan(&initCount)
	if initCount > 0 {
		return nil
	}
	_ = ensureSystemAdmin(ctx, d)
	if d.Store.Dialect == "sqlite" {
		_, err := d.Store.Conn(ctx).ExecContext(ctx, `INSERT INTO platform_admin_init (id, initialized) VALUES (1, 1) ON CONFLICT(id) DO UPDATE SET initialized = 1`)
		return err
	}
	_, err := d.Store.Conn(ctx).ExecContext(ctx, `INSERT INTO platform_admin_init (id, initialized) VALUES (1, 1) ON DUPLICATE KEY UPDATE initialized = 1`)
	return err
}
