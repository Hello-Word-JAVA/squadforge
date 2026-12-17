package phase7

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/smtp"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/i18n"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/jwt"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const (
	EmailRestrictedTokenPrefix = "awev_"
	EmailProofTokenPrefix      = "awevp_"

	kvRestrictedPrefix = "aw:email:restricted:"
	kvProofPrefix      = "aw:email:proof:"
	kvChallengePrefix  = "aw:email:code:"
	kvLatestPrefix     = "aw:email:latest:"
	kvCooldownPrefix   = "aw:email:cooldown:"
	kvRateEmailPrefix  = "aw:email:rate:email:"
	kvRateUserPrefix   = "aw:email:rate:user:"
	kvRateIPPrefix     = "aw:email:rate:ip:"
	kvRatePlatformKey  = "aw:email:rate:platform"

	emailCodeLength            = 6
	emailCodeTTLSeconds        = 600
	emailResendIntervalSeconds = 60
	emailMaxCodeAttempts       = 5
	emailProofTTLSeconds       = 600
	emailRestrictedTTLSeconds  = 900
)

var (
	reValidEmail  = regexp.MustCompile(`^[A-Za-z0-9+_.-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)
	reValidDomain = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
)

type MailConfig struct {
	Host        string  `json:"host"`
	Port        int     `json:"port"`
	Security    string  `json:"security"`
	FromAddress string  `json:"fromAddress"`
	FromName    *string `json:"fromName,omitempty"`
	AuthMode    string  `json:"authMode"`
	Username    *string `json:"username,omitempty"`
}

type MailSettingsVO struct {
	Host             *string `json:"host"`
	Port             *int    `json:"port"`
	Security         *string `json:"security"`
	FromAddress      *string `json:"fromAddress"`
	FromName         *string `json:"fromName"`
	AuthMode         *string `json:"authMode"`
	Username         *string `json:"username"`
	SecretConfigured bool    `json:"secretConfigured"`
	ActiveConfigured bool    `json:"activeConfigured"`
	DraftVersion     int64   `json:"draftVersion"`
	ActiveVersion    int64   `json:"activeVersion"`
	Tested           bool    `json:"tested"`
	TestSuccess      bool    `json:"testSuccess"`
	TestedAt         *string `json:"testedAt"`
	TestResult       *string `json:"testResult"`
	ActiveTested     bool    `json:"activeTested"`
}

type MailTestResultVO struct {
	Success     bool           `json:"success"`
	FailureCode *string        `json:"failureCode"`
	Fingerprint string         `json:"fingerprint"`
	TestedAt    string         `json:"testedAt"`
	Settings    MailSettingsVO `json:"settings"`
}

type EmailVerificationPolicyVO struct {
	VerificationEnabled      bool     `json:"verificationEnabled"`
	ForceExistingEnabled     bool     `json:"forceExistingEnabled"`
	SuffixRestrictionEnabled bool     `json:"suffixRestrictionEnabled"`
	AllowedSuffixes          []string `json:"allowedSuffixes"`
	VerificationEnabledAt    *string  `json:"verificationEnabledAt"`
	Version                  int64    `json:"version"`
	MailSettingsTested       bool     `json:"mailSettingsTested"`
}

type EmailVerificationPolicyPublicVO struct {
	VerificationEnabled      bool     `json:"verificationEnabled"`
	SuffixRestrictionEnabled bool     `json:"suffixRestrictionEnabled"`
	AllowedSuffixes          []string `json:"allowedSuffixes"`
	CodeLength               int      `json:"codeLength"`
	CodeTtlSeconds           int      `json:"codeTtlSeconds"`
	ResendIntervalSeconds    int      `json:"resendIntervalSeconds"`
	MaxAttempts              int      `json:"maxAttempts"`
}

type EmailProofPayload struct {
	Purpose string `json:"purpose"`
	UserID  *int64 `json:"userId"`
	Email   string `json:"email"`
}

type storedEmailChallenge struct {
	Purpose  string `json:"purpose"`
	Email    string `json:"email"`
	Owner    string `json:"owner"`
	CodeHash string `json:"codeHash"`
	Failures int    `json:"failures"`
}

type mailSettingsRow struct {
	Exists              bool
	DraftConfig         sql.NullString
	ActiveConfig        sql.NullString
	DraftSecretRef      sql.NullString
	ActiveSecretRef     sql.NullString
	DraftSecretVersion  int64
	ActiveSecretVersion int64
	DraftVersion        int64
	ActiveVersion       int64
	TestedFingerprint   sql.NullString
	TestedAt            sql.NullString
	TestSuccess         int
	TestResult          sql.NullString
}

type emailPolicyRow struct {
	Exists                   bool
	VerificationEnabled      bool
	ForceExistingEnabled     bool
	SuffixRestrictionEnabled bool
	AllowedSuffixes          []string
	PeriodStartedAt          sql.NullString
	PolicyVersion            int64
}

func registerEmailRoutes(reg *registry.Registry, d *app.Deps) {
	// 1. EmailVerificationController (4 routes under /api/auth/email-verification)
	handleRoute(reg, "email.EmailVerificationController.policy:GET:/api/auth/email-verification/policy", http.MethodGet, "/api/auth/email-verification/policy", func(w http.ResponseWriter, r *http.Request) {
		row := loadEmailPolicyRow(r.Context(), d)
		result.WriteOK(w, EmailVerificationPolicyPublicVO{
			VerificationEnabled:      row.VerificationEnabled,
			SuffixRestrictionEnabled: row.SuffixRestrictionEnabled,
			AllowedSuffixes:          row.AllowedSuffixes,
			CodeLength:               emailCodeLength,
			CodeTtlSeconds:           emailCodeTTLSeconds,
			ResendIntervalSeconds:    emailResendIntervalSeconds,
			MaxAttempts:              emailMaxCodeAttempts,
		})
	})

	handleRoute(reg, "email.EmailVerificationController.sendCode:POST:/api/auth/email-verification/codes", http.MethodPost, "/api/auth/email-verification/codes", func(w http.ResponseWriter, r *http.Request) {
		handleEmailSendCode(w, r, d)
	})

	handleRoute(reg, "email.EmailVerificationController.verify:POST:/api/auth/email-verification/verify", http.MethodPost, "/api/auth/email-verification/verify", func(w http.ResponseWriter, r *http.Request) {
		handleEmailVerifyCode(w, r, d)
	})

	handleRoute(reg, "email.EmailVerificationController.signOut:POST:/api/auth/email-verification/sign-out", http.MethodPost, "/api/auth/email-verification/sign-out", func(w http.ResponseWriter, r *http.Request) {
		tok := extractBearerToken(r)
		if strings.HasPrefix(tok, EmailRestrictedTokenPrefix) && d != nil && d.KV != nil {
			d.KV.Del(kvRestrictedPrefix + tok)
		}
		result.WriteOK[any](w, nil)
	})

	// 2. MailSettingsController (3 routes under /api/platform/mail-settings)
	handleRoute(reg, "email.MailSettingsController.get:GET:/api/platform/mail-settings", http.MethodGet, "/api/platform/mail-settings", func(w http.ResponseWriter, r *http.Request) {
		if _, be := requireSystemAdmin(r, d); be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, buildMailSettingsVO(r.Context(), d))
	})

	handleRoute(reg, "email.MailSettingsController.save:PUT:/api/platform/mail-settings", http.MethodPut, "/api/platform/mail-settings", func(w http.ResponseWriter, r *http.Request) {
		p, be := requireSystemAdmin(r, d)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleSaveMailSettings(w, r, d, p.UserID)
	})

	handleRoute(reg, "email.MailSettingsController.test:POST:/api/platform/mail-settings/test", http.MethodPost, "/api/platform/mail-settings/test", func(w http.ResponseWriter, r *http.Request) {
		p, be := requireSystemAdmin(r, d)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleTestMailSettings(w, r, d, p.UserID)
	})

	// 3. PlatformEmailPolicyController (3 routes under /api/platform/email-verification/policy)
	handleRoute(reg, "email.PlatformEmailPolicyController.get:GET:/api/platform/email-verification/policy", http.MethodGet, "/api/platform/email-verification/policy", func(w http.ResponseWriter, r *http.Request) {
		if _, be := requireSystemAdmin(r, d); be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, buildEmailPolicyVO(r.Context(), d))
	})

	handleRoute(reg, "email.PlatformEmailPolicyController.update:PUT:/api/platform/email-verification/policy", http.MethodPut, "/api/platform/email-verification/policy", func(w http.ResponseWriter, r *http.Request) {
		p, be := requireSystemAdmin(r, d)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleUpdateEmailPolicy(w, r, d, p.UserID)
	})

	handleRoute(reg, "email.PlatformEmailPolicyController.replayNotifications:POST:/api/platform/email-verification/policy/notifications/{policyVersion}/replay", http.MethodPost, "/api/platform/email-verification/policy/notifications/{policyVersion}/replay", func(w http.ResponseWriter, r *http.Request) {
		if _, be := requireSystemAdmin(r, d); be != nil {
			result.WriteError(w, r, be)
			return
		}
		policyVer, be := httpx.PathInt64(r, "policyVersion")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		broadcastForceVerificationNotices(r.Context(), d, policyVer, true)
		result.WriteOK[any](w, nil)
	})
}

// --- Mail Settings Service ---

type mailSettingsInput struct {
	Host            string  `json:"host"`
	Port            *int    `json:"port"`
	Security        string  `json:"security"`
	FromAddress     string  `json:"fromAddress"`
	FromName        *string `json:"fromName"`
	AuthMode        string  `json:"authMode"`
	Username        *string `json:"username"`
	Password        string  `json:"password"`
	ExpectedVersion *int64  `json:"expectedVersion"`
	Recipient       string  `json:"recipient"`
}

func loadMailSettingsRow(ctx context.Context, d *app.Deps) mailSettingsRow {
	var row mailSettingsRow
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT draft_config, active_config, draft_secret_ref, active_secret_ref,
		        draft_secret_version, active_secret_version, draft_version, active_version,
		        tested_fingerprint, tested_at, test_success, test_result
		 FROM platform_mail_settings WHERE id = 1 LIMIT 1`,
	).Scan(
		&row.DraftConfig, &row.ActiveConfig, &row.DraftSecretRef, &row.ActiveSecretRef,
		&row.DraftSecretVersion, &row.ActiveSecretVersion, &row.DraftVersion, &row.ActiveVersion,
		&row.TestedFingerprint, &row.TestedAt, &row.TestSuccess, &row.TestResult,
	)
	if err == nil {
		row.Exists = true
	}
	return row
}

func isActiveMailSettingsTested(row mailSettingsRow) bool {
	if !row.Exists || !row.ActiveConfig.Valid || !row.TestedFingerprint.Valid {
		return false
	}
	var cfg MailConfig
	if err := json.Unmarshal([]byte(row.ActiveConfig.String), &cfg); err != nil {
		return false
	}
	return mailConfigFingerprint(cfg, row.ActiveSecretVersion) == row.TestedFingerprint.String
}

func buildMailSettingsVO(ctx context.Context, d *app.Deps) MailSettingsVO {
	row := loadMailSettingsRow(ctx, d)
	if !row.Exists {
		return MailSettingsVO{DraftVersion: 0, ActiveVersion: 0}
	}
	vo := MailSettingsVO{
		SecretConfigured: row.DraftSecretRef.Valid && strings.TrimSpace(row.DraftSecretRef.String) != "",
		ActiveConfigured: row.ActiveConfig.Valid && strings.TrimSpace(row.ActiveConfig.String) != "",
		DraftVersion:     row.DraftVersion,
		ActiveVersion:    row.ActiveVersion,
		Tested:           row.TestedFingerprint.Valid && strings.TrimSpace(row.TestedFingerprint.String) != "",
		TestSuccess:      row.TestSuccess == 1,
		TestedAt:         nullTimePtr(row.TestedAt),
		TestResult:       nullStrPtr(row.TestResult),
		ActiveTested:     isActiveMailSettingsTested(row),
	}
	if row.DraftConfig.Valid && strings.TrimSpace(row.DraftConfig.String) != "" {
		var cfg MailConfig
		if json.Unmarshal([]byte(row.DraftConfig.String), &cfg) == nil {
			h := cfg.Host
			p := cfg.Port
			sec := cfg.Security
			fa := cfg.FromAddress
			am := cfg.AuthMode
			vo.Host = &h
			vo.Port = &p
			vo.Security = &sec
			vo.FromAddress = &fa
			vo.FromName = cfg.FromName
			vo.AuthMode = &am
			vo.Username = cfg.Username
		}
	}
	return vo
}

func parseAndValidateMailConfig(req *mailSettingsInput) (MailConfig, *result.BizError) {
	if req == nil {
		return MailConfig{}, result.FromErrorDef(result.ErrMailSettingsInvalid, http.StatusOK)
	}
	host := strings.TrimSpace(req.Host)
	if host == "" || hasLineBreak(host) {
		return MailConfig{}, result.FromErrorDef(result.ErrMailSettingsInvalid, http.StatusOK)
	}
	if req.Port == nil || *req.Port < 1 || *req.Port > 65535 {
		return MailConfig{}, result.FromErrorDef(result.ErrMailSettingsInvalid, http.StatusOK)
	}
	security := strings.ToUpper(strings.TrimSpace(req.Security))
	if security != "STARTTLS" && security != "SSL" && security != "NONE" {
		return MailConfig{}, result.FromErrorDef(result.ErrMailSettingsInvalid, http.StatusOK)
	}
	fromAddr := strings.TrimSpace(req.FromAddress)
	if fromAddr == "" || hasLineBreak(fromAddr) || !reValidEmail.MatchString(fromAddr) {
		return MailConfig{}, result.FromErrorDef(result.ErrMailSettingsInvalid, http.StatusOK)
	}
	var fromName *string
	if req.FromName != nil {
		if hasLineBreak(*req.FromName) {
			return MailConfig{}, result.FromErrorDef(result.ErrMailSettingsInvalid, http.StatusOK)
		}
		if fn := strings.TrimSpace(*req.FromName); fn != "" {
			fromName = &fn
		}
	}
	authMode := strings.ToUpper(strings.TrimSpace(req.AuthMode))
	if authMode != "PASSWORD" && authMode != "NONE" {
		return MailConfig{}, result.FromErrorDef(result.ErrMailSettingsInvalid, http.StatusOK)
	}
	if authMode == "PASSWORD" && security == "NONE" {
		return MailConfig{}, result.FromErrorDef(result.ErrMailSettingsInvalid, http.StatusOK)
	}
	var username *string
	if authMode == "PASSWORD" {
		if req.Username == nil {
			return MailConfig{}, result.FromErrorDef(result.ErrMailSettingsInvalid, http.StatusOK)
		}
		u := strings.TrimSpace(*req.Username)
		if u == "" || hasLineBreak(u) {
			return MailConfig{}, result.FromErrorDef(result.ErrMailSettingsInvalid, http.StatusOK)
		}
		username = &u
	}
	return MailConfig{
		Host:        host,
		Port:        *req.Port,
		Security:    security,
		FromAddress: fromAddr,
		FromName:    fromName,
		AuthMode:    authMode,
		Username:    username,
	}, nil
}

func mailConfigFingerprint(cfg MailConfig, secretVersion int64) string {
	fn := ""
	if cfg.FromName != nil {
		fn = *cfg.FromName
	}
	un := ""
	if cfg.Username != nil {
		un = *cfg.Username
	}
	canonical := strings.Join([]string{
		cfg.Host,
		strconv.Itoa(cfg.Port),
		cfg.Security,
		cfg.FromAddress,
		fn,
		cfg.AuthMode,
		un,
		strconv.FormatInt(secretVersion, 10),
	}, "\n")
	return sha256Hex([]byte(canonical))
}

func handleSaveMailSettings(w http.ResponseWriter, r *http.Request, d *app.Deps, userID int64) {
	var req mailSettingsInput
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	cfg, be := parseAndValidateMailConfig(&req)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	row := loadMailSettingsRow(r.Context(), d)
	if req.ExpectedVersion != nil && *req.ExpectedVersion != row.DraftVersion {
		result.WriteError(w, r, result.FromErrorDef(result.ErrMailSettingsVersionConflict, http.StatusOK))
		return
	}

	secretVer := row.DraftSecretVersion
	secretRef := ""
	if row.DraftSecretRef.Valid {
		secretRef = row.DraftSecretRef.String
	}
	if pw := strings.TrimSpace(req.Password); pw != "" {
		if d.Crypto == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		enc, err := d.Crypto.Encrypt(pw)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		secretRef = enc
		secretVer++
	}
	if cfg.AuthMode == "PASSWORD" && strings.TrimSpace(secretRef) == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrMailSettingsInvalid, http.StatusOK))
		return
	}
	if cfg.AuthMode == "NONE" {
		secretRef = ""
	}

	fp := mailConfigFingerprint(cfg, secretVer)
	tested := row.Exists && row.TestSuccess == 1 && row.TestedFingerprint.Valid && row.TestedFingerprint.String == fp

	policy := loadEmailPolicyRow(r.Context(), d)
	if policy.VerificationEnabled && !tested {
		result.WriteError(w, r, result.FromErrorDef(result.ErrMailSettingsTestRequired, http.StatusOK))
		return
	}

	draftJSON := mustJSONString(cfg)
	newDraftVer := row.DraftVersion + 1
	activeJSON := nullableSQLStr(row.ActiveConfig)
	activeSec := nullableSQLStr(row.ActiveSecretRef)
	activeSecVer := row.ActiveSecretVersion
	activeVer := row.ActiveVersion
	var testedFpArg, testedAtArg, testResArg any
	testSucc := 0
	if tested {
		activeJSON = draftJSON
		activeSec = nullableStr(secretRef)
		activeSecVer = secretVer
		activeVer = row.ActiveVersion + 1
		testedFpArg = row.TestedFingerprint.String
		testedAtArg = nullableSQLStr(row.TestedAt)
		testSucc = row.TestSuccess
		testResArg = nullableSQLStr(row.TestResult)
	}

	nowStr := nowDBTime()
	if !row.Exists {
		_, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO platform_mail_settings
			 (id, draft_config, active_config, draft_secret_ref, active_secret_ref, draft_secret_version, active_secret_version,
			  draft_version, active_version, tested_fingerprint, tested_at, test_success, test_result, updated_by, gmt_create, gmt_modified)
			 VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			draftJSON, activeJSON, nullableStr(secretRef), activeSec, secretVer, activeSecVer,
			newDraftVer, activeVer, testedFpArg, testedAtArg, testSucc, testResArg, userID, nowStr, nowStr,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrMailSettingsVersionConflict, http.StatusOK))
			return
		}
	} else {
		res, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE platform_mail_settings
			 SET draft_config = ?, active_config = ?, draft_secret_ref = ?, active_secret_ref = ?,
			     draft_secret_version = ?, active_secret_version = ?, draft_version = ?, active_version = ?,
			     tested_fingerprint = ?, tested_at = ?, test_success = ?, test_result = ?, updated_by = ?, gmt_modified = ?
			 WHERE id = 1 AND draft_version = ?`,
			draftJSON, activeJSON, nullableStr(secretRef), activeSec, secretVer, activeSecVer,
			newDraftVer, activeVer, testedFpArg, testedAtArg, testSucc, testResArg, userID, nowStr, row.DraftVersion,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		if aff, _ := res.RowsAffected(); aff != 1 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrMailSettingsVersionConflict, http.StatusOK))
			return
		}
	}
	result.WriteOK(w, buildMailSettingsVO(r.Context(), d))
}

func handleTestMailSettings(w http.ResponseWriter, r *http.Request, d *app.Deps, userID int64) {
	var req mailSettingsInput
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	cfg, be := parseAndValidateMailConfig(&req)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	recipient := strings.TrimSpace(req.Recipient)
	if recipient == "" || !reValidEmail.MatchString(recipient) {
		result.WriteError(w, r, result.FromErrorDef(result.ErrMailSettingsInvalid, http.StatusOK))
		return
	}

	row := ensureMailSettingsRow(r.Context(), d)
	secretVer := row.DraftSecretVersion
	secretRef := ""
	if row.DraftSecretRef.Valid {
		secretRef = row.DraftSecretRef.String
	}
	if pw := strings.TrimSpace(req.Password); pw != "" {
		if d.Crypto == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		enc, err := d.Crypto.Encrypt(pw)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		secretRef = enc
		secretVer++
		res, uErr := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE platform_mail_settings SET draft_secret_ref = ?, draft_secret_version = ?, updated_by = ?, gmt_modified = ?
			 WHERE id = 1 AND draft_version = ?`,
			secretRef, secretVer, userID, nowDBTime(), row.DraftVersion,
		)
		if uErr != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		if aff, _ := res.RowsAffected(); aff != 1 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrMailSettingsVersionConflict, http.StatusOK))
			return
		}
	}
	if cfg.AuthMode == "PASSWORD" && strings.TrimSpace(secretRef) == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrMailSettingsInvalid, http.StatusOK))
		return
	}

	plainSecret := ""
	if cfg.AuthMode == "PASSWORD" {
		dec, dErr := d.Crypto.Decrypt(secretRef)
		if dErr != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrEmailSendFailed, http.StatusOK))
			return
		}
		plainSecret = dec
	}

	fp := mailConfigFingerprint(cfg, secretVer)
	sendErr := deliverSMTPMail(cfg, plainSecret, recipient,
		"SquadForge 邮件配置测试 / Mail settings test",
		"This is a test message from SquadForge platform mail settings. SMTP acceptance does not guarantee final delivery.")

	nowStr := nowDBTime()
	success := sendErr == nil
	var failureCode *string
	var fpArg, failArg any
	if success {
		fpArg = fp
	} else {
		fc := "SMTP_FAILED"
		failureCode = &fc
		failArg = fc
	}
	res, err := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE platform_mail_settings
		 SET tested_fingerprint = ?, tested_at = ?, test_success = ?, test_result = ?, updated_by = ?, gmt_modified = ?
		 WHERE id = 1 AND draft_version = ?`,
		fpArg, nowStr, boolToInt(success), failArg, userID, nowStr, row.DraftVersion,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
		return
	}
	if aff, _ := res.RowsAffected(); aff != 1 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrMailSettingsVersionConflict, http.StatusOK))
		return
	}
	result.WriteOK(w, MailTestResultVO{
		Success:     success,
		FailureCode: failureCode,
		Fingerprint: fp,
		TestedAt:    formatDBTimeISO(nowStr),
		Settings:    buildMailSettingsVO(r.Context(), d),
	})
}

func ensureMailSettingsRow(ctx context.Context, d *app.Deps) mailSettingsRow {
	row := loadMailSettingsRow(ctx, d)
	if row.Exists {
		return row
	}
	nowStr := nowDBTime()
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO platform_mail_settings
		 (id, draft_secret_version, active_secret_version, draft_version, active_version, test_success, gmt_create, gmt_modified)
		 VALUES (1, 0, 0, 0, 0, 0, ?, ?)`,
		nowStr, nowStr,
	)
	return loadMailSettingsRow(ctx, d)
}

func deliverActiveMail(ctx context.Context, d *app.Deps, recipient, subject, body string) *result.BizError {
	row := loadMailSettingsRow(ctx, d)
	if !row.Exists || !row.ActiveConfig.Valid || strings.TrimSpace(row.ActiveConfig.String) == "" {
		return result.FromErrorDef(result.ErrEmailSendFailed, http.StatusOK)
	}
	var cfg MailConfig
	if err := json.Unmarshal([]byte(row.ActiveConfig.String), &cfg); err != nil {
		return result.FromErrorDef(result.ErrEmailSendFailed, http.StatusOK)
	}
	plainPw := ""
	if cfg.AuthMode == "PASSWORD" {
		if !row.ActiveSecretRef.Valid || d.Crypto == nil {
			return result.FromErrorDef(result.ErrEmailSendFailed, http.StatusOK)
		}
		dec, err := d.Crypto.Decrypt(row.ActiveSecretRef.String)
		if err != nil {
			return result.FromErrorDef(result.ErrEmailSendFailed, http.StatusOK)
		}
		plainPw = dec
	}
	if err := deliverSMTPMail(cfg, plainPw, recipient, subject, body); err != nil {
		return result.FromErrorDef(result.ErrEmailSendFailed, http.StatusOK)
	}
	return nil
}

func deliverSMTPMail(cfg MailConfig, password, recipient, subject, body string) error {
	if hook := getMailSenderHook(); hook != nil {
		return hook(cfg, password, recipient, subject, body)
	}
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	var client *smtp.Client
	if cfg.Security == "SSL" {
		tlsConn, err := tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{
			ServerName: cfg.Host,
			MinVersion: tls.VersionTLS12,
		})
		if err != nil {
			return err
		}
		c, err := smtp.NewClient(tlsConn, cfg.Host)
		if err != nil {
			_ = tlsConn.Close()
			return err
		}
		client = c
	} else {
		conn, err := dialer.Dial("tcp", addr)
		if err != nil {
			return err
		}
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		c, err := smtp.NewClient(conn, cfg.Host)
		if err != nil {
			_ = conn.Close()
			return err
		}
		client = c
	}
	defer client.Close()

	if cfg.Security == "STARTTLS" {
		if err := client.StartTLS(&tls.Config{
			ServerName: cfg.Host,
			MinVersion: tls.VersionTLS12,
		}); err != nil {
			return err
		}
	}
	if cfg.AuthMode == "PASSWORD" && cfg.Username != nil {
		auth := smtp.PlainAuth("", *cfg.Username, password, cfg.Host)
		if err := client.Auth(auth); err != nil {
			return err
		}
	}
	if err := client.Mail(cfg.FromAddress); err != nil {
		return err
	}
	if err := client.Rcpt(recipient); err != nil {
		return err
	}
	wc, err := client.Data()
	if err != nil {
		return err
	}
	fromHeader := cfg.FromAddress
	if cfg.FromName != nil && strings.TrimSpace(*cfg.FromName) != "" {
		fromHeader = fmt.Sprintf("%s <%s>", *cfg.FromName, cfg.FromAddress)
	}
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s\r\n",
		fromHeader, recipient, subject, body)
	if _, err := wc.Write([]byte(msg)); err != nil {
		_ = wc.Close()
		return err
	}
	if err := wc.Close(); err != nil {
		return err
	}
	return client.Quit()
}

// --- Email Verification Policy Service ---

func loadEmailPolicyRow(ctx context.Context, d *app.Deps) emailPolicyRow {
	out := emailPolicyRow{AllowedSuffixes: make([]string, 0)}
	if d == nil || d.Store == nil {
		return out
	}
	var ver, force, suff int
	var allowed, period sql.NullString
	var pVer int64
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT verification_enabled, force_existing_enabled, suffix_restriction_enabled, allowed_suffixes, period_started_at, policy_version
		 FROM platform_email_policy WHERE id = 1 LIMIT 1`,
	).Scan(&ver, &force, &suff, &allowed, &period, &pVer)
	if err != nil {
		return out
	}
	out.Exists = true
	out.VerificationEnabled = ver == 1
	out.ForceExistingEnabled = force == 1
	out.SuffixRestrictionEnabled = suff == 1
	out.AllowedSuffixes = parseStoredSuffixes(allowed.String)
	out.PeriodStartedAt = period
	out.PolicyVersion = pVer
	return out
}

func buildEmailPolicyVO(ctx context.Context, d *app.Deps) EmailVerificationPolicyVO {
	row := loadEmailPolicyRow(ctx, d)
	mailRow := loadMailSettingsRow(ctx, d)
	return EmailVerificationPolicyVO{
		VerificationEnabled:      row.VerificationEnabled,
		ForceExistingEnabled:     row.ForceExistingEnabled,
		SuffixRestrictionEnabled: row.SuffixRestrictionEnabled,
		AllowedSuffixes:          row.AllowedSuffixes,
		VerificationEnabledAt:    nullTimePtr(row.PeriodStartedAt),
		Version:                  row.PolicyVersion,
		MailSettingsTested:       isActiveMailSettingsTested(mailRow),
	}
}

func handleUpdateEmailPolicy(w http.ResponseWriter, r *http.Request, d *app.Deps, userID int64) {
	var req struct {
		VerificationEnabled        *bool    `json:"verificationEnabled"`
		ForceExistingEnabled       *bool    `json:"forceExistingEnabled"`
		SuffixRestrictionEnabled   *bool    `json:"suffixRestrictionEnabled"`
		AllowedSuffixes            []string `json:"allowedSuffixes"`
		HasAllowedSuffixes         bool     `json:"-"`
		ConfirmDisableVerification *bool    `json:"confirmDisableVerification"`
		ExpectedVersion            *int64   `json:"expectedVersion"`
	}
	var rawMap map[string]json.RawMessage
	if be := httpx.ReadJSON(r, &rawMap); be != nil {
		result.WriteError(w, r, be)
		return
	}
	rawBytes, _ := json.Marshal(rawMap)
	_ = json.Unmarshal(rawBytes, &req)
	_, req.HasAllowedSuffixes = rawMap["allowedSuffixes"]

	cur := loadEmailPolicyRow(r.Context(), d)
	if req.ExpectedVersion != nil && *req.ExpectedVersion != cur.PolicyVersion {
		result.WriteError(w, r, result.FromErrorDef(result.ErrEmailPolicyVersionConflict, http.StatusOK))
		return
	}

	newVer := cur.VerificationEnabled
	if req.VerificationEnabled != nil {
		newVer = *req.VerificationEnabled
	}
	newForce := cur.ForceExistingEnabled
	if req.ForceExistingEnabled != nil {
		newForce = *req.ForceExistingEnabled
	}
	newSuffix := cur.SuffixRestrictionEnabled
	if req.SuffixRestrictionEnabled != nil {
		newSuffix = *req.SuffixRestrictionEnabled
	}
	newSuffixes := cur.AllowedSuffixes
	if req.HasAllowedSuffixes {
		norm, sErr := normalizeDomainSuffixes(req.AllowedSuffixes)
		if sErr != nil {
			result.WriteError(w, r, sErr)
			return
		}
		newSuffixes = norm
	}

	if cur.VerificationEnabled && !newVer && (req.ConfirmDisableVerification == nil || !*req.ConfirmDisableVerification) {
		result.WriteError(w, r, result.FromErrorDef(result.ErrEmailPolicyDisableConfirmRequired, http.StatusOK))
		return
	}
	if req.ForceExistingEnabled != nil && *req.ForceExistingEnabled && !newVer {
		result.WriteError(w, r, result.FromErrorDef(result.ErrEmailPolicyForceRequiresVerification, http.StatusOK))
		return
	}
	if !newVer {
		newForce = false
	}
	if newSuffix && len(newSuffixes) == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrEmailSuffixPolicyInvalid, http.StatusOK))
		return
	}
	enablingVer := !cur.VerificationEnabled && newVer
	if enablingVer && !isActiveMailSettingsTested(loadMailSettingsRow(r.Context(), d)) {
		result.WriteError(w, r, result.FromErrorDef(result.ErrMailSettingsTestRequired, http.StatusOK))
		return
	}

	nowStr := nowDBTime()
	var periodArg any
	if enablingVer {
		periodArg = nowStr
	} else if cur.PeriodStartedAt.Valid {
		periodArg = cur.PeriodStartedAt.String
	}
	var suffixesArg any
	if len(newSuffixes) > 0 {
		suffixesArg = strings.Join(newSuffixes, ",")
	}
	nextPolicyVer := cur.PolicyVersion + 1

	if !cur.Exists {
		_, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO platform_email_policy
			 (id, verification_enabled, force_existing_enabled, suffix_restriction_enabled, allowed_suffixes,
			  period_started_at, policy_version, updated_by, gmt_create, gmt_modified)
			 VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			boolToInt(newVer), boolToInt(newForce), boolToInt(newSuffix), suffixesArg,
			periodArg, nextPolicyVer, userID, nowStr, nowStr,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrEmailPolicyVersionConflict, http.StatusOK))
			return
		}
	} else {
		res, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE platform_email_policy
			 SET verification_enabled = ?, force_existing_enabled = ?, suffix_restriction_enabled = ?,
			     allowed_suffixes = ?, period_started_at = ?, policy_version = ?, updated_by = ?, gmt_modified = ?
			 WHERE id = 1 AND policy_version = ?`,
			boolToInt(newVer), boolToInt(newForce), boolToInt(newSuffix), suffixesArg,
			periodArg, nextPolicyVer, userID, nowStr, cur.PolicyVersion,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		if aff, _ := res.RowsAffected(); aff != 1 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrEmailPolicyVersionConflict, http.StatusOK))
			return
		}
	}

	if newSuffix && (enablingVer || !cur.SuffixRestrictionEnabled || !equalStringSlices(cur.AllowedSuffixes, newSuffixes)) {
		invalidateNonCompliantUsers(r.Context(), d, newSuffixes)
	}
	if !cur.ForceExistingEnabled && newForce {
		broadcastForceVerificationNotices(r.Context(), d, nextPolicyVer, false)
	}

	result.WriteOK(w, buildEmailPolicyVO(r.Context(), d))
}

func invalidateNonCompliantUsers(ctx context.Context, d *app.Deps, suffixes []string) {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, verified_email FROM user WHERE is_deleted = 0 AND verification_invalidated = 0 AND verified_email IS NOT NULL`,
	)
	if err != nil {
		return
	}
	var ids []int64
	for rows.Next() {
		var uid int64
		var ve sql.NullString
		if rows.Scan(&uid, &ve) == nil && ve.Valid && !isEmailDomainAllowed(ve.String, suffixes) {
			ids = append(ids, uid)
		}
	}
	_ = rows.Close()
	nowStr := nowDBTime()
	for _, uid := range ids {
		_, _ = d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE user SET verification_invalidated = 1, gmt_modified = ? WHERE id = ?`,
			nowStr, uid,
		)
	}
}

func broadcastForceVerificationNotices(ctx context.Context, d *app.Deps, policyVersion int64, allowReplay bool) {
	if policyVersion <= 0 || d == nil || d.Store == nil {
		return
	}
	var exists int
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM platform_email_verification_notice WHERE policy_version = ?`, policyVersion).Scan(&exists)
	if exists > 0 && !allowReplay {
		return
	}
	rows, err := d.Store.Conn(ctx).QueryContext(ctx, `SELECT id FROM user WHERE is_deleted = 0 AND status = 0`)
	if err != nil {
		return
	}
	var uids []int64
	for rows.Next() {
		var uid int64
		if rows.Scan(&uid) == nil {
			uids = append(uids, uid)
		}
	}
	_ = rows.Close()

	sent := 0
	failed := 0
	for _, uid := range uids {
		_, _, nErr := CreateBilingualNotification(ctx, d, CreateNotificationInput{
			TenantID:    0,
			Scope:       "PLATFORM",
			RecipientID: uid,
			Type:        "EMAIL_VERIFICATION_REQUIRED",
			TitleKey:    "email.notice.force_verification.title",
			TitleRaw:    "请完成平台邮箱验证",
			ContentKey:  "email.notice.force_verification.content",
			ContentRaw:  "平台已开启强制邮箱验证，请尽快完成邮箱验证。",
		})
		if nErr != nil {
			failed++
		} else {
			sent++
		}
	}
	nowStr := nowDBTime()
	if exists > 0 {
		_, _ = d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE platform_email_verification_notice SET notified_at = ?, recipient_count = ?, failure_count = ? WHERE policy_version = ?`,
			nowStr, sent, failed, policyVersion,
		)
	} else {
		_, _ = d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO platform_email_verification_notice (policy_version, notified_at, recipient_count, failure_count)
			 VALUES (?, ?, ?, ?)`,
			policyVersion, nowStr, sent, failed,
		)
	}
}

// --- Verification Code, `awevp_*` Proof & `awev_*` Restricted Session Flow ---

func resolveEmailVerificationCaller(r *http.Request, d *app.Deps, purpose string) (userID *int64, restrictedTok string, bizErr *result.BizError) {
	tok := extractBearerToken(r)
	if strings.HasPrefix(tok, EmailRestrictedTokenPrefix) {
		if d == nil || d.KV == nil {
			return nil, "", result.FromErrorDef(result.ErrEmailVerificationTokenInvalid, http.StatusUnauthorized)
		}
		uidStr, ok := d.KV.Get(kvRestrictedPrefix + tok)
		if !ok || strings.TrimSpace(uidStr) == "" {
			return nil, "", result.FromErrorDef(result.ErrEmailVerificationTokenInvalid, http.StatusUnauthorized)
		}
		uid, err := strconv.ParseInt(strings.TrimSpace(uidStr), 10, 64)
		if err != nil || uid <= 0 {
			return nil, "", result.FromErrorDef(result.ErrEmailVerificationTokenInvalid, http.StatusUnauthorized)
		}
		if purpose != "RESTRICTED" {
			return nil, "", result.FromErrorDef(result.ErrEmailRestrictedCredentialRequired, http.StatusForbidden)
		}
		return &uid, tok, nil
	}
	if purpose == "REGISTER" {
		return nil, "", nil
	}
	if tok == "" || d == nil || d.JWT == nil || d.Store == nil {
		return nil, "", result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	payload, err := d.JWT.Parse(tok)
	if err != nil {
		return nil, "", result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	if payload.JTI != "" && d.KV != nil {
		if _, bl := d.KV.Get("jwt:blacklist:" + payload.JTI); bl {
			return nil, "", result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
		}
	}
	var uid int64
	if qErr := d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT id FROM user WHERE id = ? AND is_deleted = 0 LIMIT 1`,
		payload.UserID,
	).Scan(&uid); qErr != nil {
		return nil, "", result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	if purpose == "RESTRICTED" {
		return nil, "", result.FromErrorDef(result.ErrEmailRestrictedCredentialRequired, http.StatusForbidden)
	}
	return &uid, "", nil
}

func parseEmailPurpose(raw string) (string, *result.BizError) {
	up := strings.ToUpper(strings.TrimSpace(raw))
	if up == "REGISTER" || up == "PROFILE_EMAIL" || up == "RESTRICTED" {
		return up, nil
	}
	return "", result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
}

func handleEmailSendCode(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	var req struct {
		Purpose string `json:"purpose"`
		Email   string `json:"email"`
	}
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	purpose, be := parseEmailPurpose(req.Purpose)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	callerUID, _, be := resolveEmailVerificationCaller(r, d, purpose)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}

	policy := loadEmailPolicyRow(r.Context(), d)
	if !policy.VerificationEnabled {
		result.WriteError(w, r, result.FromErrorDef(result.ErrEmailVerificationDisabled, http.StatusOK))
		return
	}
	targetEmail := strings.TrimSpace(req.Email)
	if targetEmail == "" || !reValidEmail.MatchString(targetEmail) {
		result.WriteError(w, r, result.FromErrorDef(result.ErrEmailSuffixNotAllowed, http.StatusOK))
		return
	}
	if policy.SuffixRestrictionEnabled && !isEmailDomainAllowed(targetEmail, policy.AllowedSuffixes) {
		result.WriteError(w, r, result.FromErrorDef(result.ErrEmailSuffixNotAllowed, http.StatusOK))
		return
	}

	cooldownKey := kvCooldownPrefix + purpose + ":" + strings.ToLower(targetEmail)
	if _, cooling := d.KV.Get(cooldownKey); cooling {
		result.WriteError(w, r, result.FromErrorDef(result.ErrEmailCodeRateLimited, http.StatusOK))
		return
	}
	if incrKVRate(d, kvRateEmailPrefix+strings.ToLower(targetEmail), time.Hour) > 10 ||
		(callerUID != nil && incrKVRate(d, kvRateUserPrefix+fmtInt64(*callerUID), time.Hour) > 10) ||
		incrKVRate(d, kvRatePlatformKey, time.Hour) > 1000 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrEmailCodeRateLimited, http.StatusOK))
		return
	}
	if host, _, sErr := net.SplitHostPort(r.RemoteAddr); sErr == nil && host != "" {
		if incrKVRate(d, kvRateIPPrefix+host, time.Hour) > 30 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrEmailCodeRateLimited, http.StatusOK))
			return
		}
	}

	code := randomSixDigitCode()
	challengeID := strings.ReplaceAll(uuid.NewString(), "-", "")
	owner := "anonymous"
	if callerUID != nil {
		owner = fmtInt64(*callerUID)
	}
	latestKey := kvLatestPrefix + purpose + ":" + owner + ":" + strings.ToLower(targetEmail)
	prevChallengeID, _ := d.KV.Get(latestKey)

	chData := storedEmailChallenge{
		Purpose:  purpose,
		Email:    strings.ToLower(targetEmail),
		Owner:    owner,
		CodeHash: hashEmailCode(challengeID, code),
		Failures: 0,
	}
	d.KV.Set(kvChallengePrefix+challengeID, mustJSONString(chData), emailCodeTTLSeconds*time.Second)

	loc := i18n.LocaleZhCN
	if callerUID != nil {
		loc = snapshotToLocale(ResolveRecipientLocaleSnapshot(r.Context(), d, *callerUID))
	}
	subject := i18n.Render("email.code_email.subject", nil, "SquadForge verification code", loc)
	body := i18n.Render("email.code_email.body", []any{code, emailCodeTTLSeconds / 60}, "Your verification code is "+code, loc)
	if sendErr := deliverActiveMail(r.Context(), d, targetEmail, subject, body); sendErr != nil {
		d.KV.Del(kvChallengePrefix + challengeID)
		d.KV.Set(cooldownKey, "1", emailResendIntervalSeconds*time.Second)
		result.WriteError(w, r, sendErr)
		return
	}

	if prevChallengeID != "" && prevChallengeID != challengeID {
		d.KV.Del(kvChallengePrefix + prevChallengeID)
	}
	d.KV.Set(latestKey, challengeID, emailCodeTTLSeconds*time.Second)
	d.KV.Set(cooldownKey, "1", emailResendIntervalSeconds*time.Second)

	now := nowUTC()
	result.WriteOK(w, map[string]any{
		"challengeId": challengeID,
		"resendAt":    now.Add(emailResendIntervalSeconds * time.Second).Format("2006-01-02T15:04:05.000Z"),
		"expiresAt":   now.Add(emailCodeTTLSeconds * time.Second).Format("2006-01-02T15:04:05.000Z"),
	})
}

func handleEmailVerifyCode(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	var req struct {
		Purpose     string `json:"purpose"`
		Email       string `json:"email"`
		ChallengeID string `json:"challengeId"`
		Code        string `json:"code"`
	}
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	purpose, be := parseEmailPurpose(req.Purpose)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	callerUID, restrictedTok, be := resolveEmailVerificationCaller(r, d, purpose)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	targetEmail := strings.TrimSpace(req.Email)
	if targetEmail == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}

	if purpose == "RESTRICTED" {
		policy := loadEmailPolicyRow(r.Context(), d)
		if policy.SuffixRestrictionEnabled && !isEmailDomainAllowed(targetEmail, policy.AllowedSuffixes) {
			result.WriteError(w, r, result.FromErrorDef(result.ErrEmailSuffixNotAllowed, http.StatusOK))
			return
		}
	}

	if be := verifyAndConsumeEmailChallenge(d, purpose, targetEmail, callerUID, req.ChallengeID, req.Code); be != nil {
		result.WriteError(w, r, be)
		return
	}

	if purpose == "RESTRICTED" {
		sessionResp, be := completeRestrictedEmailVerification(r.Context(), d, *callerUID, targetEmail)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if restrictedTok != "" && d.KV != nil {
			d.KV.Del(kvRestrictedPrefix + restrictedTok)
		}
		result.WriteOK(w, map[string]any{
			"proof":   nil,
			"session": sessionResp,
		})
		return
	}

	proof := IssueEmailVerificationProof(d, purpose, callerUID, targetEmail)
	result.WriteOK(w, map[string]any{
		"proof":   proof,
		"session": nil,
	})
}

func verifyAndConsumeEmailChallenge(d *app.Deps, purpose, email string, userID *int64, challengeID, code string) *result.BizError {
	chID := strings.TrimSpace(challengeID)
	cd := strings.TrimSpace(code)
	normEmail := strings.ToLower(strings.TrimSpace(email))
	if normEmail == "" || chID == "" || cd == "" || d == nil || d.KV == nil {
		return result.FromErrorDef(result.ErrEmailCodeInvalid, http.StatusOK)
	}
	owner := "anonymous"
	if userID != nil {
		owner = fmtInt64(*userID)
	}
	latestKey := kvLatestPrefix + purpose + ":" + owner + ":" + normEmail
	latest, ok := d.KV.Get(latestKey)
	if !ok || latest != chID {
		return result.FromErrorDef(result.ErrEmailCodeInvalid, http.StatusOK)
	}
	chKey := kvChallengePrefix + chID
	raw, ok := d.KV.Get(chKey)
	if !ok || strings.TrimSpace(raw) == "" {
		return result.FromErrorDef(result.ErrEmailCodeInvalid, http.StatusOK)
	}
	var stored storedEmailChallenge
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		d.KV.Del(chKey)
		return result.FromErrorDef(result.ErrEmailCodeInvalid, http.StatusOK)
	}
	if stored.Purpose != purpose || stored.Email != normEmail || stored.Owner != owner {
		return result.FromErrorDef(result.ErrEmailCodeInvalid, http.StatusOK)
	}
	if stored.CodeHash != hashEmailCode(chID, cd) {
		stored.Failures++
		if stored.Failures >= emailMaxCodeAttempts {
			d.KV.Del(chKey)
		} else {
			d.KV.Set(chKey, mustJSONString(stored), emailCodeTTLSeconds*time.Second)
		}
		return result.FromErrorDef(result.ErrEmailCodeInvalid, http.StatusOK)
	}
	d.KV.Del(chKey)
	d.KV.Del(latestKey)
	return nil
}

// IssueRestrictedEmailToken issues a 15-minute `awev_*` restricted verification token in KV.
func IssueRestrictedEmailToken(d *app.Deps, userID int64) string {
	tok := randomURLToken(EmailRestrictedTokenPrefix, 32)
	if d != nil && d.KV != nil {
		d.KV.Set(kvRestrictedPrefix+tok, fmtInt64(userID), emailRestrictedTTLSeconds*time.Second)
	}
	return tok
}

// IssueEmailVerificationProof issues a single-use `awevp_*` proof in `d.KV` (`aw:email:proof:<token>`).
func IssueEmailVerificationProof(d *app.Deps, purpose string, userID *int64, email string) string {
	tok := randomURLToken(EmailProofTokenPrefix, 32)
	payload := EmailProofPayload{
		Purpose: purpose,
		UserID:  userID,
		Email:   strings.TrimSpace(email),
	}
	if d != nil && d.KV != nil {
		d.KV.Set(kvProofPrefix+tok, mustJSONString(payload), emailProofTTLSeconds*time.Second)
	}
	return tok
}

// ConsumeEmailVerificationProof atomically reads, validates, and deletes a single-use `awevp_*` proof from `d.KV`.
func ConsumeEmailVerificationProof(d *app.Deps, proof, expectedPurpose string, expectedUserID *int64, expectedEmail string) *result.BizError {
	p := strings.TrimSpace(proof)
	if !strings.HasPrefix(p, EmailProofTokenPrefix) || d == nil || d.KV == nil {
		return result.FromErrorDef(result.ErrEmailVerificationProofInvalid, http.StatusOK)
	}
	key := kvProofPrefix + p
	raw, ok := d.KV.Get(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return result.FromErrorDef(result.ErrEmailVerificationProofInvalid, http.StatusOK)
	}
	d.KV.Del(key)
	var payload EmailProofPayload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return result.FromErrorDef(result.ErrEmailVerificationProofInvalid, http.StatusOK)
	}
	if payload.Purpose != expectedPurpose || !strings.EqualFold(strings.TrimSpace(payload.Email), strings.TrimSpace(expectedEmail)) {
		return result.FromErrorDef(result.ErrEmailVerificationProofInvalid, http.StatusOK)
	}
	if (expectedUserID == nil) != (payload.UserID == nil) {
		return result.FromErrorDef(result.ErrEmailVerificationProofInvalid, http.StatusOK)
	}
	if expectedUserID != nil && *expectedUserID != *payload.UserID {
		return result.FromErrorDef(result.ErrEmailVerificationProofInvalid, http.StatusOK)
	}
	return nil
}

func completeRestrictedEmailVerification(ctx context.Context, d *app.Deps, userID int64, email string) (map[string]any, *result.BizError) {
	var uname string
	var nick sql.NullString
	var status, isAdmin int
	var firstVer sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT username, nickname, status, is_admin, first_verified_at FROM user WHERE id = ? AND is_deleted = 0 LIMIT 1`,
		userID,
	).Scan(&uname, &nick, &status, &isAdmin, &firstVer)
	if err != nil || status != 0 {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	nowStr := nowDBTime()
	firstAt := nowStr
	if firstVer.Valid && strings.TrimSpace(firstVer.String) != "" {
		firstAt = firstVer.String
	}
	_, uErr := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE user
		 SET email = ?, verified_email = ?, verified_at = ?, first_verified_at = ?, verification_invalidated = 0, gmt_modified = ?
		 WHERE id = ? AND is_deleted = 0`,
		email, email, nowStr, firstAt, nowStr, userID,
	)
	if uErr != nil {
		if isDuplicateErr(uErr) {
			return nil, result.NewKeyedError(result.ErrConflict.Code, "user.email_in_use", nil, "邮箱已被使用", http.StatusConflict, uErr)
		}
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusOK)
	}
	jti := strings.ReplaceAll(uuid.NewString(), "-", "")
	accessTok, sErr := d.JWT.SignAccess(jwt.TokenPayload{
		JTI:    jti,
		UserID: userID,
	})
	if sErr != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusOK)
	}
	refreshTok := randomURLToken("awrt_", 32)
	return map[string]any{
		"accessToken":  accessTok,
		"refreshToken": refreshTok,
		"userId":       userID,
		"user": map[string]any{
			"id":       userID,
			"username": uname,
			"nickname": nullStrPtr(nick),
			"email":    email,
			"isAdmin":  isAdmin == 1,
		},
	}, nil
}

// --- Email & Suffix Helpers ---

func normalizeDomainSuffixes(raw []string) ([]string, *result.BizError) {
	seen := make(map[string]bool)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		c := strings.ToLower(strings.TrimSpace(item))
		c = strings.TrimPrefix(c, "@")
		if c == "" {
			continue
		}
		if strings.Contains(c, "@") || strings.Contains(c, "*") || strings.Contains(c, " ") || !reValidDomain.MatchString(c) {
			return nil, result.FromErrorDef(result.ErrEmailSuffixPolicyInvalid, http.StatusOK)
		}
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out, nil
}

func parseStoredSuffixes(stored string) []string {
	out := make([]string, 0)
	if strings.TrimSpace(stored) == "" {
		return out
	}
	for _, part := range strings.Split(stored, ",") {
		t := strings.ToLower(strings.TrimSpace(part))
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

func isEmailDomainAllowed(email string, suffixes []string) bool {
	em := strings.TrimSpace(email)
	at := strings.LastIndexByte(em, '@')
	if at <= 0 || at >= len(em)-1 {
		return false
	}
	dom := strings.ToLower(em[at+1:])
	for _, s := range suffixes {
		if dom == s {
			return true
		}
	}
	return false
}

func hasLineBreak(s string) bool {
	return strings.ContainsAny(s, "\r\n")
}

func nullableSQLStr(ns sql.NullString) any {
	if !ns.Valid || strings.TrimSpace(ns.String) == "" {
		return nil
	}
	return ns.String
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func randomSixDigitCode() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "123456"
	}
	return fmt.Sprintf("%06d", n.Int64())
}

func hashEmailCode(challengeID, code string) string {
	return sha256Hex([]byte(challengeID + ":" + code))
}

func incrKVRate(d *app.Deps, key string, window time.Duration) int {
	if d == nil || d.KV == nil {
		return 1
	}
	cur := 0
	if raw, ok := d.KV.Get(key); ok {
		cur, _ = strconv.Atoi(raw)
	}
	cur++
	d.KV.Set(key, strconv.Itoa(cur), window)
	return cur
}
