package phase3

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
	"strings"
	"time"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/modules/phase1"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/authctx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const (
	CliUploadTokenPrefix   = "awupload_"
	CliDownloadTokenPrefix = "awdownload_"
	ShareTokenPrefix       = "awshare_"

	cliUploadPurpose       = "workitem-requirement-upload"
	cliUploadTurnPurpose   = "conversation-turn-workitem-upload"
	cliDownloadPurpose     = "workitem-requirement-download"
	cliDownloadTurnPurpose = "conversation-turn-workitem-download"
	cliTokenTTLSeconds     = int64(1800)
	cliUploadEnvName       = "AUTOWONDER_UPLOAD_TOKEN"
	cliDownloadEnvName     = "AUTOWONDER_DOWNLOAD_TOKEN"
)

// Register wires all 78 Phase 3 HTTP routes, 1 scheduled job, background workers, and d.BuildTaskPackage.
func Register(reg *registry.Registry, d *app.Deps) {
	signer, err := NewTaskPackageSigner()
	if err == nil && d != nil {
		packager := NewTaskPackager(d, signer)
		d.BuildTaskPackage = packager.BuildTaskPackage
	}

	registerWorkitemRoutes(reg, d)
	registerDuplicateAndClarificationRoutes(reg, d)
	registerArtifactRoutes(reg, d)
	registerPrdRoutes(reg, d)
	registerTaskDataAndPackageRoutes(reg, d, signer)

	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:artifact.DispatchShareListener",
		Phase:    3,
		Interval: 5 * time.Second,
		Run: func(ctx context.Context) error {
			if d == nil || d.Store == nil {
				return nil
			}
			ProcessPendingShareRequests(ctx, d)
			return nil
		},
	})
	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:workitem.WorkitemScheduledStartScanner",
		Phase:    3,
		Interval: 2 * time.Second,
		Run: func(ctx context.Context) error {
			return RunWorkitemScheduledStartScanner(ctx, d)
		},
	})
	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:workitem.WorkitemDuplicateIntentWorker",
		Phase:    3,
		Interval: 5 * time.Second,
		Run: func(ctx context.Context) error {
			return RunWorkitemDuplicateIntentWorker(ctx, d)
		},
	})
}

// RunWorkitemScheduledStartScanner triggers dispatches for deferred workitems whose `scheduled_start_at` has arrived.
func RunWorkitemScheduledStartScanner(ctx context.Context, d *app.Deps) error {
	if d == nil || d.Store == nil {
		return nil
	}
	nowStr := time.Now().UTC().Format("2006-01-02 15:04:05.000")
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, tenant_id, COALESCE(assignee_ref, 0), sdlc_id, COALESCE(version, 0)
		 FROM workitem
		 WHERE is_deleted = 0
		   AND assignee_type = 'AGENT'
		   AND COALESCE(assignee_ref, 0) > 0
		   AND scheduled_start_at IS NOT NULL
		   AND scheduled_start_triggered_at IS NULL
		   AND scheduled_start_at <= ?
		 ORDER BY scheduled_start_at ASC, id ASC
		 LIMIT 50`,
		nowStr,
	)
	if err != nil {
		return err
	}
	type dueWI struct {
		id, tenantID, agentID int64
		sdlcID                sql.NullInt64
		version               int
	}
	var due []dueWI
	for rows.Next() {
		var item dueWI
		if rows.Scan(&item.id, &item.tenantID, &item.agentID, &item.sdlcID, &item.version) == nil {
			due = append(due, item)
		}
	}
	_ = rows.Close()

	for _, item := range due {
		res, uErr := d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE workitem
			 SET scheduled_start_triggered_at = ?, gmt_modified = ?, version = version + 1
			 WHERE id = ? AND tenant_id = ? AND scheduled_start_triggered_at IS NULL AND version = ?`,
			nowStr, nowStr, item.id, item.tenantID, item.version,
		)
		if uErr != nil {
			continue
		}
		if aff, _ := res.RowsAffected(); aff != 1 {
			continue
		}
		var sdlcPtr *int64
		if item.sdlcID.Valid && item.sdlcID.Int64 > 0 {
			v := item.sdlcID.Int64
			sdlcPtr = &v
		}
		if d.OnWorkitemAssigned != nil {
			_, _ = d.OnWorkitemAssigned(ctx, item.tenantID, item.id, item.agentID, sdlcPtr, "WORKITEM")
		}
	}
	return nil
}

// RunWorkitemDuplicateIntentWorker expires timed-out duplicate checks and completes queued title-similarity evaluations.
func RunWorkitemDuplicateIntentWorker(ctx context.Context, d *app.Deps) error {
	if d == nil || d.Store == nil {
		return nil
	}
	nowStr := time.Now().UTC().Format("2006-01-02 15:04:05.000")
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workitem_duplicate_check
		 SET status = 'FAILED', error = 'duplicate check deadline exceeded', gmt_modified = ?
		 WHERE status IN ('PENDING', 'RUNNING') AND deadline_at IS NOT NULL AND deadline_at < ?`,
		nowStr, nowStr,
	)
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workitem_duplicate_check
		 SET status = 'CANCELED', gmt_modified = ?
		 WHERE status IN ('PENDING', 'RUNNING') AND cancel_pending = 1`,
		nowStr,
	)
	return nil
}

func nowMillisStr() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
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

func formatNullTimePtr(ns sql.NullString) *string {
	if !ns.Valid || strings.TrimSpace(ns.String) == "" {
		return nil
	}
	formatted := formatDBTime(ns.String)
	return &formatted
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

func sha256HexBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func sha256HexString(s string) string {
	return sha256HexBytes([]byte(s))
}

func requireWSRead(r *http.Request, action string) (*authctx.Principal, int64, *result.BizError) {
	p, be := phase1.RequireWorkspaceAccess(r, "READ_ONLY", action)
	if be != nil {
		return nil, 0, be
	}
	if p.CurrentWorkspaceID <= 0 {
		return nil, 0, result.FromErrorDef(result.ErrWorkspaceNotMember, http.StatusForbidden)
	}
	return p, p.CurrentWorkspaceID, nil
}

func requireWSWrite(r *http.Request, action string) (*authctx.Principal, int64, *result.BizError) {
	p, be := phase1.RequireWorkspaceAccess(r, "READ_WRITE", action)
	if be != nil {
		return nil, 0, be
	}
	if p.CurrentWorkspaceID <= 0 {
		return nil, 0, result.FromErrorDef(result.ErrWorkspaceNotMember, http.StatusForbidden)
	}
	return p, p.CurrentWorkspaceID, nil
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

func taskPkgBucketOf(d *app.Deps) string {
	if d != nil && strings.TrimSpace(d.Config.TaskPkgBucket) != "" {
		return strings.TrimSpace(d.Config.TaskPkgBucket)
	}
	if d != nil && strings.TrimSpace(d.Config.DefaultBucket) != "" {
		return strings.TrimSpace(d.Config.DefaultBucket)
	}
	return "autowonder-local"
}

func recordAuditLog(ctx context.Context, d *app.Deps, tenantID int64, actorID int64, module, action, targetType string, targetID int64, detail map[string]any) {
	if d == nil || d.Store == nil || tenantID <= 0 {
		return
	}
	var detailArg any
	if len(detail) > 0 {
		if b, err := json.Marshal(detail); err == nil {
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

// DaemonAuthResult represents a verified executor daemon callback context.
type DaemonAuthResult struct {
	Success                bool
	TenantID               int64
	WorkitemID             int64
	AgentID                int64
	ExecutorID             int64
	Status                 string
	SourceType             string
	ResumeMode             string
	PackageOssRef          string
	RuntimeArchiveIdentity string
}

func (a DaemonAuthResult) IsInteractionDispatch() bool {
	rm := strings.ToUpper(strings.TrimSpace(a.ResumeMode))
	return rm == "COMMENT_INTERACTION" || rm == "SIDE_INTERACTION" || rm == "CANONICAL_INTERACTION"
}

func validateExecutorToken(d *app.Deps, tokenRef, plaintext string) bool {
	if strings.TrimSpace(tokenRef) == "" || strings.TrimSpace(plaintext) == "" {
		return false
	}
	if strings.HasPrefix(tokenRef, "b64:") {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(tokenRef, "b64:"))
		if err != nil {
			return false
		}
		return subtle.ConstantTimeCompare(raw, []byte(plaintext)) == 1
	}
	if strings.HasPrefix(tokenRef, "sha256:") {
		expected := "sha256:" + sha256HexString("autowonder-executor"+plaintext)
		return subtle.ConstantTimeCompare([]byte(expected), []byte(tokenRef)) == 1
	}
	if strings.HasPrefix(tokenRef, "enc:v1:") && d != nil && d.Crypto != nil {
		dec, err := d.Crypto.Decrypt(tokenRef)
		if err != nil {
			return false
		}
		return subtle.ConstantTimeCompare([]byte(dec), []byte(plaintext)) == 1
	}
	return subtle.ConstantTimeCompare([]byte(tokenRef), []byte(plaintext)) == 1
}

// AuthenticateDaemon validates a `/api/daemon/dispatches/{dispatchId}/...` token against the dispatch's assigned executor.
func AuthenticateDaemon(ctx context.Context, d *app.Deps, dispatchID int64, token string) DaemonAuthResult {
	if d == nil || d.Store == nil || dispatchID <= 0 || strings.TrimSpace(token) == "" {
		return DaemonAuthResult{}
	}
	var (
		tenantID   int64
		sourceType sql.NullString
		workitemID int64
		agentID    int64
		executorID sql.NullInt64
		pkgOssRef  sql.NullString
		status     string
		resumeMode sql.NullString
	)
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT tenant_id, source_type, workitem_id, agent_id, executor_id, package_oss_ref, status, resume_mode
		 FROM dispatch WHERE id = ? AND is_deleted = 0`,
		dispatchID,
	).Scan(&tenantID, &sourceType, &workitemID, &agentID, &executorID, &pkgOssRef, &status, &resumeMode)
	if err != nil || !executorID.Valid || executorID.Int64 <= 0 {
		return DaemonAuthResult{}
	}
	var tokenRef sql.NullString
	err = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT token_ref FROM executor WHERE id = ? AND is_deleted = 0`,
		executorID.Int64,
	).Scan(&tokenRef)
	if err != nil || !tokenRef.Valid || !validateExecutorToken(d, tokenRef.String, token) {
		return DaemonAuthResult{}
	}
	var failoverEvent sql.NullString
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT event_id FROM dispatch_runtime_event
		 WHERE tenant_id = ? AND dispatch_id = ? AND event_type = 'dispatch.executor_failover'
		 ORDER BY id DESC LIMIT 1`,
		tenantID, dispatchID,
	).Scan(&failoverEvent)
	fev := "none"
	if failoverEvent.Valid && failoverEvent.String != "" {
		fev = failoverEvent.String
	}
	st := "WORKITEM"
	if sourceType.Valid && strings.TrimSpace(sourceType.String) != "" {
		st = strings.ToUpper(strings.TrimSpace(sourceType.String))
	}
	return DaemonAuthResult{
		Success:                true,
		TenantID:               tenantID,
		WorkitemID:             workitemID,
		AgentID:                agentID,
		ExecutorID:             executorID.Int64,
		Status:                 status,
		SourceType:             st,
		ResumeMode:             resumeMode.String,
		PackageOssRef:          pkgOssRef.String,
		RuntimeArchiveIdentity: fmt.Sprintf("%d:%s", executorID.Int64, fev),
	}
}

func isDaemonMutationFenced(ctx context.Context, d *app.Deps, dispatchID int64) bool {
	if d == nil || d.Store == nil || dispatchID <= 0 {
		return true
	}
	var tenantID int64
	var status string
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT tenant_id, status FROM dispatch WHERE id = ? AND is_deleted = 0`,
		dispatchID,
	).Scan(&tenantID, &status)
	if err != nil || strings.EqualFold(status, "CANCELED") {
		return true
	}
	var fencedCount int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM dispatch_recovery
		 WHERE tenant_id = ? AND dispatch_id = ? AND (cancel_requested = 1 OR stop_pending = 1)`,
		tenantID, dispatchID,
	).Scan(&fencedCount)
	return fencedCount > 0
}

// WorkitemCliUploadTokenVO matches upstream WorkitemCliUploadTokenVO JSON shape for MCP CLI token issuance.
type WorkitemCliUploadTokenVO struct {
	Token              string   `json:"token"`
	TokenType          string   `json:"tokenType"`
	ExpiresInSeconds   int64    `json:"expiresInSeconds"`
	ExpiresAt          string   `json:"expiresAt"`
	ServerURL          string   `json:"serverUrl"`
	RuntimeVersion     string   `json:"runtimeVersion"`
	TokenEnvName       string   `json:"tokenEnvName"`
	Command            string   `json:"command"`
	PowershellCommand  string   `json:"powershellCommand"`
	SupportedExts      []string `json:"supportedExtensions"`
	MaxFiles           int      `json:"maxFiles"`
	MaxFileSizeBytes   int64    `json:"maxFileSizeBytes"`
	MaxTotalSizeBytes  int64    `json:"maxTotalSizeBytes"`
}

// WorkitemCliDownloadTokenVO matches upstream WorkitemCliDownloadTokenVO JSON shape for MCP CLI token issuance.
type WorkitemCliDownloadTokenVO struct {
	Token             string   `json:"token"`
	TokenType         string   `json:"tokenType"`
	ExpiresInSeconds  int64    `json:"expiresInSeconds"`
	ExpiresAt         string   `json:"expiresAt"`
	ServerURL         string   `json:"serverUrl"`
	RuntimeVersion    string   `json:"runtimeVersion"`
	TokenEnvName      string   `json:"tokenEnvName"`
	Command           string   `json:"command"`
	PowershellCommand string   `json:"powershellCommand"`
	SupportedExts     []string `json:"supportedExtensions"`
}

type cliTokenRecord struct {
	UserID      int64  `json:"userId"`
	WorkspaceID int64  `json:"workspaceId"`
	WorkitemID  *int64 `json:"workitemId,omitempty"`
	Purpose     string `json:"purpose"`
}

// MintWorkitemCliUploadToken issues a 30-minute `awupload_` token backed by both JWT and `d.KV` so Phase 6 MCP tools and CLI uploads interoperate seamlessly.
func MintWorkitemCliUploadToken(ctx context.Context, d *app.Deps, userID, workitemID int64) (*WorkitemCliUploadTokenVO, *result.BizError) {
	if d == nil || d.Store == nil || d.JWT == nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	var tenantID int64
	err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT tenant_id FROM workitem WHERE id = ? AND is_deleted = 0`, workitemID).Scan(&tenantID)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusNotFound)
	}
	if be := requireLiveCliMembership(ctx, d, tenantID, userID, true, "ARTIFACT"); be != nil {
		return nil, be
	}
	signed, err := d.JWT.SignUserPurpose(userID, cliUploadPurpose, cliTokenTTLSeconds)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	tok := CliUploadTokenPrefix + signed
	if d.KV != nil {
		rec, _ := json.Marshal(cliTokenRecord{UserID: userID, WorkspaceID: tenantID, Purpose: cliUploadPurpose})
		d.KV.Set("aw:cli:upload:"+tok, string(rec), time.Duration(cliTokenTTLSeconds)*time.Second)
	}
	baseURL := effectivePublicBaseURL(ctx, d)
	rtVer := d.Config.RecommendedRuntimeVersion
	if rtVer == "" {
		rtVer = "0.3.48"
	}
	pkgSpec := "@autowonder/cli@" + rtVer
	expAt := time.Now().UTC().Add(time.Duration(cliTokenTTLSeconds) * time.Second).Format(time.RFC3339)
	return &WorkitemCliUploadTokenVO{
		Token:            tok,
		TokenType:        "Bearer",
		ExpiresInSeconds: cliTokenTTLSeconds,
		ExpiresAt:        expAt,
		ServerURL:        baseURL,
		RuntimeVersion:   rtVer,
		TokenEnvName:     cliUploadEnvName,
		Command: fmt.Sprintf("export %s='%s'\n\nnpx -y %s workitem upload \\\n  --server-url '%s' \\\n  --workitem-id %d \\\n  --file <filepath-1> \\\n  --json",
			cliUploadEnvName, tok, pkgSpec, baseURL, workitemID),
		PowershellCommand: fmt.Sprintf("$env:%s='%s'\n\nnpx -y %s workitem upload `\n  --server-url '%s' `\n  --workitem-id %d `\n  --file <filepath-1> `\n  --json",
			cliUploadEnvName, tok, pkgSpec, baseURL, workitemID),
		SupportedExts:     []string{"*"},
		MaxFiles:          10,
		MaxFileSizeBytes:  5 * 1024 * 1024,
		MaxTotalSizeBytes: 20 * 1024 * 1024,
	}, nil
}

// MintWorkitemCliDownloadToken issues a 30-minute `awdownload_` token backed by both JWT and `d.KV`.
func MintWorkitemCliDownloadToken(ctx context.Context, d *app.Deps, userID, workitemID int64) (*WorkitemCliDownloadTokenVO, *result.BizError) {
	if d == nil || d.Store == nil || d.JWT == nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	var tenantID int64
	err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT tenant_id FROM workitem WHERE id = ? AND is_deleted = 0`, workitemID).Scan(&tenantID)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusNotFound)
	}
	if be := requireLiveCliMembership(ctx, d, tenantID, userID, false, "ARTIFACT"); be != nil {
		return nil, be
	}
	signed, err := d.JWT.SignUserPurpose(userID, cliDownloadPurpose, cliTokenTTLSeconds)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	tok := CliDownloadTokenPrefix + signed
	if d.KV != nil {
		rec, _ := json.Marshal(cliTokenRecord{UserID: userID, WorkspaceID: tenantID, Purpose: cliDownloadPurpose})
		d.KV.Set("aw:cli:download:"+tok, string(rec), time.Duration(cliTokenTTLSeconds)*time.Second)
	}
	baseURL := effectivePublicBaseURL(ctx, d)
	rtVer := d.Config.RecommendedRuntimeVersion
	if rtVer == "" {
		rtVer = "0.3.48"
	}
	pkgSpec := "@autowonder/cli@" + rtVer
	expAt := time.Now().UTC().Add(time.Duration(cliTokenTTLSeconds) * time.Second).Format(time.RFC3339)
	return &WorkitemCliDownloadTokenVO{
		Token:            tok,
		TokenType:        "Bearer",
		ExpiresInSeconds: cliTokenTTLSeconds,
		ExpiresAt:        expAt,
		ServerURL:        baseURL,
		RuntimeVersion:   rtVer,
		TokenEnvName:     cliDownloadEnvName,
		Command: fmt.Sprintf("export %s='%s'\n\nnpx -y %s workitem download \\\n  --server-url '%s' \\\n  --workitem-id %d \\\n  --file <name-or-id> \\\n  --output-dir <dir> \\\n  --json",
			cliDownloadEnvName, tok, pkgSpec, baseURL, workitemID),
		PowershellCommand: fmt.Sprintf("$env:%s='%s'\n\nnpx -y %s workitem download `\n  --server-url '%s' `\n  --workitem-id %d `\n  --file <name-or-id> `\n  --output-dir <dir> `\n  --json",
			cliDownloadEnvName, tok, pkgSpec, baseURL, workitemID),
		SupportedExts: []string{"*"},
	}, nil
}

func extractBearer(authHeader string) (string, *result.BizError) {
	if len(authHeader) < 7 || !strings.EqualFold(authHeader[:7], "Bearer ") {
		return "", result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	tok := strings.TrimSpace(authHeader[7:])
	if tok == "" {
		return "", result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	return tok, nil
}

func authenticateCliToken(d *app.Deps, authHeader, prefix, expectedPurpose, expectedTurnPurpose, kvPrefix string, workitemID *int64) (int64, *result.BizError) {
	tok, be := extractBearer(authHeader)
	if be != nil {
		return 0, be
	}
	if !strings.HasPrefix(tok, prefix) {
		return 0, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	if d != nil && d.KV != nil {
		for _, k := range []string{kvPrefix + tok, tok} {
			if raw, ok := d.KV.Get(k); ok && strings.TrimSpace(raw) != "" {
				var rec cliTokenRecord
				if json.Unmarshal([]byte(raw), &rec) == nil && rec.UserID > 0 {
					if rec.WorkitemID != nil && workitemID != nil && *rec.WorkitemID != *workitemID {
						return 0, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
					}
					return rec.UserID, nil
				}
				var plainUID int64
				if _, err := fmt.Sscan(raw, &plainUID); err == nil && plainUID > 0 {
					return plainUID, nil
				}
			}
		}
	}
	if d == nil || d.JWT == nil {
		return 0, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	rawJWT := strings.TrimPrefix(tok, prefix)
	uid, purpose, _, err := d.JWT.ParseUserPurpose(rawJWT)
	if err != nil {
		return 0, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	if purpose == expectedPurpose {
		return uid, nil
	}
	if purpose == expectedTurnPurpose && workitemID != nil {
		claims, err := d.JWT.ParseConversationTurn(rawJWT)
		if err != nil || claims.WorkitemID == nil || *claims.WorkitemID != *workitemID {
			return 0, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
		}
		return claims.UserID, nil
	}
	return 0, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
}

func requireLiveCliMembership(ctx context.Context, d *app.Deps, tenantID, userID int64, requireWrite bool, domain string) *result.BizError {
	var isAdmin, status, isDeleted int
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT is_admin, status, is_deleted FROM user WHERE id = ?`,
		userID,
	).Scan(&isAdmin, &status, &isDeleted)
	if err != nil || isDeleted != 0 || status != 0 {
		return result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	var accessLevel string
	var roleID int64
	var forbiddenJSON sql.NullString
	err = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT access_level, role_id, forbidden_domains FROM org_member
		 WHERE tenant_id = ? AND user_id = ? AND status = 0 AND is_deleted = 0`,
		tenantID, userID,
	).Scan(&accessLevel, &roleID, &forbiddenJSON)
	if err != nil {
		if isAdmin == 1 {
			return nil
		}
		return result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden)
	}
	if forbiddenJSON.Valid && strings.Contains(strings.ToUpper(forbiddenJSON.String), `"`+strings.ToUpper(domain)+`"`) {
		return result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden)
	}
	lvl := strings.ToUpper(strings.TrimSpace(accessLevel))
	var roleLvl sql.NullString
	var roDomains sql.NullString
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT access_level, read_only_domains FROM workspace_role WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		roleID, tenantID,
	).Scan(&roleLvl, &roDomains)
	if roleLvl.Valid && strings.TrimSpace(roleLvl.String) != "" {
		lvl = strings.ToUpper(strings.TrimSpace(roleLvl.String))
	}
	if lvl == "OWNER" {
		lvl = "ADMIN"
	} else if lvl == "MEMBER" || lvl == "DEVELOPER" {
		lvl = "READ_WRITE"
	}
	if requireWrite {
		if lvl != "READ_WRITE" && lvl != "ADMIN" {
			return result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden)
		}
		if lvl != "ADMIN" && roDomains.Valid && strings.Contains(strings.ToUpper(roDomains.String), `"`+strings.ToUpper(domain)+`"`) {
			return result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden)
		}
	} else {
		if lvl != "READ_ONLY" && lvl != "READ_WRITE" && lvl != "ADMIN" {
			return result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden)
		}
	}
	return nil
}
