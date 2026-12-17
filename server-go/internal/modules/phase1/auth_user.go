package phase1

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/authctx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/jwt"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

var (
	reEmailFormat = regexp.MustCompile(`^[A-Za-z0-9+_.-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)
	rePhoneFormat = regexp.MustCompile(`^\+?[0-9][0-9 -]*$`)
)

type userRow struct {
	ID                       int64
	Username                 string
	Email                    sql.NullString
	PasswordHash             sql.NullString
	Nickname                 sql.NullString
	Phone                    sql.NullString
	Status                   int
	IsAdmin                  int
	WorkspaceCreationGranted int
	VerifiedEmail            sql.NullString
	VerifiedAt               sql.NullString
	LastLoginAt              sql.NullString
	GmtCreate                string
	IsDeleted                int
	DeletedUsername          sql.NullString
	DeletedEmail             sql.NullString
	DeletedAt                sql.NullString
	DeletedBy                sql.NullInt64
}

type AdministratorContactVO struct {
	Nickname string  `json:"nickname"`
	Email    *string `json:"email"`
}

type UserVO struct {
	ID       int64   `json:"id"`
	Username string  `json:"username"`
	Nickname *string `json:"nickname"`
	Email    *string `json:"email"`
	IsAdmin  bool    `json:"isAdmin"`
}

type LoginResponse struct {
	UserID              int64   `json:"userId"`
	AccessToken         *string `json:"accessToken"`
	RefreshToken        *string `json:"refreshToken"`
	User                UserVO  `json:"user"`
	SessionPurpose      *string `json:"sessionPurpose"`
	RestrictedToken     *string `json:"restrictedToken"`
	RestrictedExpiresAt *string `json:"restrictedExpiresAt"`
}

type UserProfileVO struct {
	ID                 int64   `json:"id"`
	Username           string  `json:"username"`
	Nickname           *string `json:"nickname"`
	Email              *string `json:"email"`
	Phone              *string `json:"phone"`
	CanCreateWorkspace bool    `json:"canCreateWorkspace"`
	EmailVerified      bool    `json:"emailVerified"`
	EmailVerifiedAt    *string `json:"emailVerifiedAt"`
}

type UserSettingVO struct {
	Key       string  `json:"key"`
	ValueJSON *string `json:"valueJson"`
}

func nullStrPtr(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	v := ns.String
	return &v
}

const userSelectCols = `id, username, email, password_hash, nickname, phone, status, is_admin, workspace_creation_granted, verified_email, verified_at, last_login_at, gmt_create, is_deleted, deleted_username, deleted_email, deleted_at, deleted_by`

func scanUserRow(scanner interface{ Scan(dest ...any) error }) (*userRow, error) {
	var u userRow
	err := scanner.Scan(
		&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.Nickname, &u.Phone,
		&u.Status, &u.IsAdmin, &u.WorkspaceCreationGranted, &u.VerifiedEmail,
		&u.VerifiedAt, &u.LastLoginAt, &u.GmtCreate, &u.IsDeleted,
		&u.DeletedUsername, &u.DeletedEmail, &u.DeletedAt, &u.DeletedBy,
	)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func loadActiveUserByID(ctx context.Context, d *app.Deps, id int64) (*userRow, error) {
	row := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT `+userSelectCols+` FROM user WHERE id = ? AND is_deleted = 0`, id)
	u, err := scanUserRow(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return u, err
}

func loadAnyUserByID(ctx context.Context, d *app.Deps, id int64) (*userRow, error) {
	row := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT `+userSelectCols+` FROM user WHERE id = ?`, id)
	u, err := scanUserRow(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return u, err
}

func ensureSystemAdmin(ctx context.Context, d *app.Deps) bool {
	var adminCount int
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(*) FROM user WHERE is_deleted = 0 AND is_admin = 1`).Scan(&adminCount)
	if adminCount > 0 {
		return false
	}
	var firstID int64
	err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT id FROM user WHERE is_deleted = 0 AND status = 0 ORDER BY id ASC LIMIT 1`).Scan(&firstID)
	if err != nil {
		return false
	}
	res, err := d.Store.Conn(ctx).ExecContext(ctx, `UPDATE user SET is_admin = 1 WHERE id = ? AND is_deleted = 0 AND is_admin = 0`, firstID)
	if err != nil {
		return false
	}
	aff, _ := res.RowsAffected()
	return aff > 0
}

func listAdminContacts(ctx context.Context, d *app.Deps) []AdministratorContactVO {
	rows, err := d.Store.Conn(ctx).QueryContext(ctx, `SELECT username, nickname, email FROM user WHERE is_deleted = 0 AND status = 0 AND is_admin = 1 ORDER BY id ASC`)
	if err != nil {
		return []AdministratorContactVO{}
	}
	defer rows.Close()
	out := make([]AdministratorContactVO, 0)
	for rows.Next() {
		var uname string
		var nick, email sql.NullString
		if err := rows.Scan(&uname, &nick, &email); err == nil {
			display := uname
			if nick.Valid && strings.TrimSpace(nick.String) != "" {
				display = nick.String
			}
			out = append(out, AdministratorContactVO{
				Nickname: display,
				Email:    nullStrPtr(email),
			})
		}
	}
	return out
}

func issueSessionForUser(ctx context.Context, d *app.Deps, u *userRow) (LoginResponse, error) {
	nowStr := time.Now().UTC().Format(time.RFC3339)
	_, _ = d.Store.Conn(ctx).ExecContext(ctx, `UPDATE user SET last_login_at = ?, gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`, nowStr, u.ID)

	jti := uuid.NewString()
	accessTok, err := d.JWT.SignAccess(jwt.TokenPayload{
		JTI:                jti,
		UserID:             u.ID,
		CurrentWorkspaceID: nil,
	})
	if err != nil {
		return LoginResponse{}, err
	}
	refreshTok := uuid.NewString()
	d.KV.Set("auth:refresh:"+refreshTok, fmt.Sprintf("%d", u.ID), time.Duration(d.JWT.RefreshTTLSeconds())*time.Second)

	return LoginResponse{
		UserID:       u.ID,
		AccessToken:  &accessTok,
		RefreshToken: &refreshTok,
		User: UserVO{
			ID:       u.ID,
			Username: u.Username,
			Nickname: nullStrPtr(u.Nickname),
			Email:    nullStrPtr(u.Email),
			IsAdmin:  u.IsAdmin == 1,
		},
	}, nil
}

func buildUserProfileVO(ctx context.Context, d *app.Deps, u *userRow) UserProfileVO {
	globalAllowed := getFeatureSwitchBool(ctx, d, "workspaceCreationDefaultAllowed", true)
	canCreate := u.IsAdmin == 1 || globalAllowed || u.WorkspaceCreationGranted == 1
	emailVerified := u.Email.Valid && u.VerifiedEmail.Valid && u.Email.String != "" && u.Email.String == u.VerifiedEmail.String
	var verifiedAt *string
	if emailVerified {
		verifiedAt = nullStrPtr(u.VerifiedAt)
	}
	return UserProfileVO{
		ID:                 u.ID,
		Username:           u.Username,
		Nickname:           nullStrPtr(u.Nickname),
		Email:              nullStrPtr(u.Email),
		Phone:              nullStrPtr(u.Phone),
		CanCreateWorkspace: canCreate,
		EmailVerified:      emailVerified,
		EmailVerifiedAt:    verifiedAt,
	}
}

func checkPlatformEmailPolicyAndProof(ctx context.Context, d *app.Deps, purpose string, userID *int64, email, proof string) (verified bool, bizErr *result.BizError) {
	if d == nil || d.Store == nil {
		return false, nil
	}
	var verEnabled, suffixEnabled int
	var allowedRaw sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT verification_enabled, suffix_restriction_enabled, allowed_suffixes
		 FROM platform_email_policy WHERE id = 1 LIMIT 1`,
	).Scan(&verEnabled, &suffixEnabled, &allowedRaw)
	if err != nil {
		return false, nil
	}

	em := strings.TrimSpace(email)
	if suffixEnabled == 1 {
		if em == "" {
			return false, result.FromErrorDef(result.ErrEmailSuffixNotAllowed, http.StatusOK)
		}
		atIdx := strings.LastIndexByte(em, '@')
		domain := ""
		if atIdx >= 0 {
			domain = strings.ToLower(strings.TrimSpace(em[atIdx+1:]))
		}
		allowedMatch := false
		for _, part := range strings.Split(allowedRaw.String, ",") {
			suf := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(part)), "@")
			if suf != "" && domain == suf {
				allowedMatch = true
				break
			}
		}
		if !allowedMatch {
			return false, result.FromErrorDef(result.ErrEmailSuffixNotAllowed, http.StatusOK)
		}
	}

	if verEnabled == 1 {
		if em == "" {
			return false, result.FromErrorDef(result.ErrEmailVerificationRequired, http.StatusOK)
		}
		p := strings.TrimSpace(proof)
		if !strings.HasPrefix(p, "awevp_") || d.KV == nil {
			return false, result.FromErrorDef(result.ErrEmailVerificationProofInvalid, http.StatusOK)
		}
		kvKey := "aw:email:proof:" + p
		rawPayload, ok := d.KV.Get(kvKey)
		if !ok || strings.TrimSpace(rawPayload) == "" {
			return false, result.FromErrorDef(result.ErrEmailVerificationProofInvalid, http.StatusOK)
		}
		d.KV.Del(kvKey)
		var parsed struct {
			Purpose string `json:"purpose"`
			UserID  *int64 `json:"userId"`
			Email   string `json:"email"`
		}
		if json.Unmarshal([]byte(rawPayload), &parsed) != nil ||
			parsed.Purpose != purpose ||
			!strings.EqualFold(strings.TrimSpace(parsed.Email), em) ||
			(userID == nil) != (parsed.UserID == nil) ||
			(userID != nil && *userID != *parsed.UserID) {
			return false, result.FromErrorDef(result.ErrEmailVerificationProofInvalid, http.StatusOK)
		}
		return true, nil
	}
	return false, nil
}

func registerAuthAndUserRoutes(reg *registry.Registry, d *app.Deps) {
	// 1. POST /api/auth/register
	reg.Handle(registry.RouteMeta{
		LedgerID: "user.AuthController.register:POST:/api/auth/register",
		Phase:    1, Method: "POST", Path: "/api/auth/register",
	}, "/api/auth/register", func(w http.ResponseWriter, r *http.Request) {
		if !isRegistrationEnabled(r.Context(), d) {
			result.WriteError(w, r, result.FromErrorDef(result.ErrUserRegistrationDisabled, 0))
			return
		}
		var req struct {
			Username               string `json:"username"`
			Password               string `json:"password"`
			Email                  string `json:"email"`
			Nickname               string `json:"nickname"`
			EmailVerificationProof string `json:"emailVerificationProof"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		uname := strings.TrimSpace(req.Username)
		if uname == "" || len(uname) > 64 || strings.TrimSpace(req.Password) == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		if strings.HasPrefix(uname, "#") {
			result.WriteError(w, r, result.FromErrorDef(result.ErrUserAdminUsernameReserved, http.StatusOK))
			return
		}
		var emailArg any
		var emailPtr *string
		if em := strings.TrimSpace(req.Email); em != "" {
			if len(em) > 128 || !reEmailFormat.MatchString(em) {
				result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
				return
			}
			emailArg = em
			emailPtr = &em
		}
		var nickArg any
		var nickPtr *string
		if nk := strings.TrimSpace(req.Nickname); nk != "" {
			nickArg = nk
			nickPtr = &nk
		}

		emailStr := ""
		if emailPtr != nil {
			emailStr = *emailPtr
		}
		verifiedByProof, polErr := checkPlatformEmailPolicyAndProof(r.Context(), d, "REGISTER", nil, emailStr, req.EmailVerificationProof)
		if polErr != nil {
			result.WriteError(w, r, polErr)
			return
		}

		// Duplicate checks
		var dup int
		_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT COUNT(1) FROM user WHERE username = ?`, uname).Scan(&dup)
		if dup > 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
			return
		}
		if emailPtr != nil {
			_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT COUNT(1) FROM user WHERE email = ?`, *emailPtr).Scan(&dup)
			if dup > 0 {
				result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
				return
			}
		}

		hashBytes, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}

		reviewRequired := getFeatureSwitchBool(r.Context(), d, "userRegistrationReviewEnabled", false)
		status := 0
		if reviewRequired {
			status = 2
		}

		var verifiedEmailArg, verifiedAtArg any
		if verifiedByProof && emailPtr != nil {
			nowVer := time.Now().UTC().Format("2006-01-02 15:04:05.000")
			verifiedEmailArg = *emailPtr
			verifiedAtArg = nowVer
		}
		res, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO user (username, email, verified_email, verified_at, first_verified_at, password_hash, nickname, status, is_admin, is_deleted) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, 0)`,
			uname, emailArg, verifiedEmailArg, verifiedAtArg, verifiedAtArg, string(hashBytes), nickArg, status,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
			return
		}
		newID, _ := res.LastInsertId()
		if !reviewRequired {
			ensureSystemAdmin(r.Context(), d)
		}

		var contacts []AdministratorContactVO
		if reviewRequired {
			contacts = listAdminContacts(r.Context(), d)
		}
		result.WriteOK(w, map[string]any{
			"id":                    newID,
			"username":              uname,
			"nickname":              nickPtr,
			"email":                 emailPtr,
			"reviewRequired":        reviewRequired,
			"administratorContacts": contacts,
		})
	})

	// 2. POST /api/auth/login
	reg.Handle(registry.RouteMeta{
		LedgerID: "user.AuthController.login:POST:/api/auth/login",
		Phase:    1, Method: "POST", Path: "/api/auth/login",
	}, "/api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		row := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT `+userSelectCols+` FROM user WHERE username = ? AND is_deleted = 0`,
			strings.TrimSpace(req.Username),
		)
		u, err := scanUserRow(row)
		if err != nil || u == nil || !u.PasswordHash.Valid || u.PasswordHash.String == "" || u.PasswordHash.String == "DEACTIVATED" {
			if u != nil && u.Status == 1 && (!u.PasswordHash.Valid || u.PasswordHash.String == "DEACTIVATED") {
				result.WriteError(w, r, result.FromErrorDef(result.ErrDeactivationAccountDisabled, http.StatusOK))
				return
			}
			result.WriteError(w, r, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized))
			return
		}
		if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash.String), []byte(req.Password)) != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized))
			return
		}
		if u.Status == 1 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrDeactivationAccountDisabled, http.StatusOK))
			return
		}
		if u.Status == 2 {
			be := result.FromErrorDef(result.ErrUserRegistrationPendingReview, http.StatusOK)
			be.Data = map[string]any{"administratorContacts": listAdminContacts(r.Context(), d)}
			result.WriteError(w, r, be)
			return
		}
		resp, err := issueSessionForUser(r.Context(), d, u)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		result.WriteOK(w, resp)
	})

	// 3. POST /api/auth/logout
	reg.Handle(registry.RouteMeta{
		LedgerID: "user.AuthController.logout:POST:/api/auth/logout",
		Phase:    1, Method: "POST", Path: "/api/auth/logout",
	}, "/api/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			RefreshToken string `json:"refreshToken"`
		}
		_ = httpx.ReadOptionalJSON(r, &req)
		if rt := strings.TrimSpace(req.RefreshToken); rt != "" {
			d.KV.Del("auth:refresh:"+rt, "auth:refresh:renew:"+rt)
		}
		if authHdr := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(authHdr, "Bearer ") {
			rawAccess := strings.TrimSpace(strings.TrimPrefix(authHdr, "Bearer "))
			if parsed, pErr := d.JWT.Parse(rawAccess); pErr == nil && parsed.JTI != "" {
				d.KV.Set("jwt:blacklist:"+parsed.JTI, "1", time.Duration(d.JWT.AccessTTLSeconds())*time.Second)
			}
		}
		result.WriteOK[any](w, nil)
	})

	// 4. POST /api/auth/refresh
	reg.Handle(registry.RouteMeta{
		LedgerID: "user.AuthController.refresh:POST:/api/auth/refresh",
		Phase:    1, Method: "POST", Path: "/api/auth/refresh",
	}, "/api/auth/refresh", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			RefreshToken string `json:"refreshToken"`
			WorkspaceID  *int64 `json:"workspaceId"`
			UserActivity bool   `json:"userActivity"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		rt := strings.TrimSpace(req.RefreshToken)
		if rt == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		uidStr, ok := d.KV.Get("auth:refresh:" + rt)
		if !ok {
			result.WriteError(w, r, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized))
			return
		}
		var uid int64
		_, _ = fmt.Sscan(uidStr, &uid)
		u, err := loadActiveUserByID(r.Context(), d, uid)
		if err != nil || u == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized))
			return
		}
		if u.Status == 1 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrDeactivationAccountDisabled, http.StatusOK))
			return
		}
		if u.Status == 2 {
			be := result.FromErrorDef(result.ErrUserRegistrationPendingReview, http.StatusOK)
			be.Data = map[string]any{"administratorContacts": listAdminContacts(r.Context(), d)}
			result.WriteError(w, r, be)
			return
		}

		var resolvedWS *int64
		if req.WorkspaceID != nil {
			wsID := *req.WorkspaceID
			var usable int
			_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT COUNT(1) FROM org WHERE id = ? AND is_deleted = 0 AND status = 0`, wsID).Scan(&usable)
			if usable == 0 {
				result.WriteError(w, r, result.FromErrorDef(result.ErrOrgDeletedOrDisabled, http.StatusOK))
				return
			}
			var memCnt int
			_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT COUNT(1) FROM org_member WHERE tenant_id = ? AND user_id = ? AND is_deleted = 0 AND status = 0`, wsID, u.ID).Scan(&memCnt)
			if memCnt > 0 {
				resolvedWS = &wsID
			}
		}

		if req.UserActivity {
			if d.KV.SetNX("auth:refresh:renew:"+rt, "1", 2*time.Hour) {
				d.KV.Expire("auth:refresh:"+rt, time.Duration(d.JWT.RefreshTTLSeconds())*time.Second)
			}
		}

		accessTok, err := d.JWT.SignAccess(jwt.TokenPayload{
			JTI:                uuid.NewString(),
			UserID:             u.ID,
			CurrentWorkspaceID: resolvedWS,
		})
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		result.WriteOK(w, map[string]any{"accessToken": accessTok})
	})

	// 5. GET /api/users/me/profile
	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserAccountController.getProfile:GET:/api/users/me/profile",
		Phase:    1, Method: "GET", Path: "/api/users/me/profile",
	}, "/api/users/me/profile", func(w http.ResponseWriter, r *http.Request) {
		p := authctx.FromRequest(r)
		u, err := loadActiveUserByID(r.Context(), d, p.UserID)
		if err != nil || u == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized))
			return
		}
		result.WriteOK(w, buildUserProfileVO(r.Context(), d, u))
	})

	// 6. PUT /api/users/me/profile
	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserAccountController.updateProfile:PUT:/api/users/me/profile",
		Phase:    1, Method: "PUT", Path: "/api/users/me/profile",
	}, "/api/users/me/profile", func(w http.ResponseWriter, r *http.Request) {
		p := authctx.FromRequest(r)
		var req struct {
			Nickname               string  `json:"nickname"`
			Email                  *string `json:"email"`
			Phone                  *string `json:"phone"`
			EmailVerificationProof string  `json:"emailVerificationProof"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		nick := strings.TrimSpace(req.Nickname)
		if nick == "" || len([]rune(nick)) > 64 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		curUser, _ := loadActiveUserByID(r.Context(), d, p.UserID)
		curEmail := ""
		if curUser != nil && curUser.Email.Valid {
			curEmail = strings.TrimSpace(curUser.Email.String)
		}
		var emailArg any
		newEmail := ""
		if req.Email != nil && strings.TrimSpace(*req.Email) != "" {
			em := strings.TrimSpace(*req.Email)
			if len(em) > 128 || !reEmailFormat.MatchString(em) {
				result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
				return
			}
			newEmail = em
			emailArg = em
		}
		emailChanged := !strings.EqualFold(curEmail, newEmail) && newEmail != ""
		verifiedProfileEmail := false
		if emailChanged {
			uidCopy := p.UserID
			verOK, polErr := checkPlatformEmailPolicyAndProof(r.Context(), d, "PROFILE_EMAIL", &uidCopy, newEmail, req.EmailVerificationProof)
			if polErr != nil {
				result.WriteError(w, r, polErr)
				return
			}
			verifiedProfileEmail = verOK
		}
		var phoneArg any
		if req.Phone != nil && strings.TrimSpace(*req.Phone) != "" {
			ph := strings.TrimSpace(*req.Phone)
			if len(ph) > 32 || !rePhoneFormat.MatchString(ph) {
				result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
				return
			}
			phoneArg = ph
		}
		if verifiedProfileEmail {
			nowVer := time.Now().UTC().Format("2006-01-02 15:04:05.000")
			if _, err := d.Store.Conn(r.Context()).ExecContext(
				r.Context(),
				`UPDATE user SET nickname = ?, email = ?, verified_email = ?, verified_at = ?, first_verified_at = COALESCE(first_verified_at, ?), verification_invalidated = 0, phone = ?, gmt_modified = CURRENT_TIMESTAMP WHERE id = ? AND is_deleted = 0`,
				nick, emailArg, newEmail, nowVer, nowVer, phoneArg, p.UserID,
			); err != nil {
				result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
				return
			}
		} else {
			if _, err := d.Store.Conn(r.Context()).ExecContext(
				r.Context(),
				`UPDATE user SET nickname = ?, email = ?, phone = ?, gmt_modified = CURRENT_TIMESTAMP WHERE id = ? AND is_deleted = 0`,
				nick, emailArg, phoneArg, p.UserID,
			); err != nil {
				result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
				return
			}
		}
		u, _ := loadActiveUserByID(r.Context(), d, p.UserID)
		result.WriteOK(w, buildUserProfileVO(r.Context(), d, u))
	})

	// 7. PUT /api/users/me/password
	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserAccountController.changePassword:PUT:/api/users/me/password",
		Phase:    1, Method: "PUT", Path: "/api/users/me/password",
	}, "/api/users/me/password", func(w http.ResponseWriter, r *http.Request) {
		p := authctx.FromRequest(r)
		var req struct {
			OldPassword string `json:"oldPassword"`
			NewPassword string `json:"newPassword"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		if strings.TrimSpace(req.OldPassword) == "" || len(strings.TrimSpace(req.NewPassword)) < 6 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		u, _ := loadActiveUserByID(r.Context(), d, p.UserID)
		if u == nil || !u.PasswordHash.Valid || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash.String), []byte(req.OldPassword)) != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized))
			return
		}
		hashBytes, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		_, _ = d.Store.Conn(r.Context()).ExecContext(r.Context(), `UPDATE user SET password_hash = ?, gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`, string(hashBytes), p.UserID)
		if d.KV != nil {
			if p.JTI != "" {
				d.KV.Set("jwt:blacklist:"+p.JTI, "1", time.Duration(d.JWT.AccessTTLSeconds())*time.Second)
			}
			d.KV.Set(fmt.Sprintf("jwt:revoked_after:%d", p.UserID), strconv.FormatInt(jwt.NextTimestampNs(), 10), time.Duration(d.JWT.AccessTTLSeconds()+60)*time.Second)
		}
		result.WriteOK[any](w, nil)
	})

	// 8. POST /api/users/me/deactivation
	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserAccountController.initiateDeactivation:POST:/api/users/me/deactivation",
		Phase:    1, Method: "POST", Path: "/api/users/me/deactivation",
	}, "/api/users/me/deactivation", func(w http.ResponseWriter, r *http.Request) {
		p := authctx.FromRequest(r)
		var req struct {
			ConfirmUsername string `json:"confirmUsername"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		if be := logicalDeleteUser(r.Context(), d, p.UserID, p.UserID, req.ConfirmUsername, false); be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK[any](w, nil)
	})

	// 9..12. UserSettingController (`/api/users/me/settings`)
	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserSettingController.list:GET:/api/users/me/settings",
		Phase:    1, Method: "GET", Path: "/api/users/me/settings",
	}, "/api/users/me/settings", func(w http.ResponseWriter, r *http.Request) {
		p := authctx.FromRequest(r)
		rows, err := d.Store.Conn(r.Context()).QueryContext(
			r.Context(),
			`SELECT setting_key, value_json FROM user_setting WHERE user_id = ? AND is_deleted = 0 ORDER BY id ASC`,
			p.UserID,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		defer rows.Close()
		out := make([]UserSettingVO, 0)
		for rows.Next() {
			var k string
			var v sql.NullString
			if err := rows.Scan(&k, &v); err == nil {
				out = append(out, UserSettingVO{Key: k, ValueJSON: nullStrPtr(v)})
			}
		}
		result.WriteOK(w, out)
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserSettingController.get:GET:/api/users/me/settings/{key}",
		Phase:    1, Method: "GET", Path: "/api/users/me/settings/{key}",
	}, "/api/users/me/settings/{key}", func(w http.ResponseWriter, r *http.Request) {
		p := authctx.FromRequest(r)
		key := strings.TrimSpace(registry.PathParam(r, "key"))
		if key == "" || len(key) > 128 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		var v sql.NullString
		err := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT value_json FROM user_setting WHERE user_id = ? AND setting_key = ? AND is_deleted = 0`,
			p.UserID, key,
		).Scan(&v)
		if err == sql.ErrNoRows {
			result.WriteOK(w, UserSettingVO{Key: key, ValueJSON: nil})
			return
		}
		result.WriteOK(w, UserSettingVO{Key: key, ValueJSON: nullStrPtr(v)})
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserSettingController.upsert:PUT:/api/users/me/settings/{key}",
		Phase:    1, Method: "PUT", Path: "/api/users/me/settings/{key}",
	}, "/api/users/me/settings/{key}", func(w http.ResponseWriter, r *http.Request) {
		p := authctx.FromRequest(r)
		key := strings.TrimSpace(registry.PathParam(r, "key"))
		if key == "" || len(key) > 128 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		var req struct {
			ValueJSON *string `json:"valueJson"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		var valArg any
		var outPtr *string
		if req.ValueJSON != nil {
			trimmed := strings.TrimSpace(*req.ValueJSON)
			if trimmed == "" || len(trimmed) > 65536 || !json.Valid([]byte(trimmed)) {
				result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
				return
			}
			valArg = trimmed
			outPtr = &trimmed
		}
		res, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE user_setting SET value_json = ?, modifier_id = ?, is_deleted = 0, gmt_modified = CURRENT_TIMESTAMP WHERE user_id = ? AND setting_key = ?`,
			valArg, p.UserID, p.UserID, key,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			_, _ = d.Store.Conn(r.Context()).ExecContext(
				r.Context(),
				`INSERT INTO user_setting (user_id, setting_key, value_json, creator_id, modifier_id, is_deleted) VALUES (?, ?, ?, ?, ?, 0)`,
				p.UserID, key, valArg, p.UserID, p.UserID,
			)
		}
		result.WriteOK(w, UserSettingVO{Key: key, ValueJSON: outPtr})
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserSettingController.delete:DELETE:/api/users/me/settings/{key}",
		Phase:    1, Method: "DELETE", Path: "/api/users/me/settings/{key}",
	}, "/api/users/me/settings/{key}", func(w http.ResponseWriter, r *http.Request) {
		p := authctx.FromRequest(r)
		key := strings.TrimSpace(registry.PathParam(r, "key"))
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE user_setting SET is_deleted = 1, modifier_id = ?, gmt_modified = CURRENT_TIMESTAMP WHERE user_id = ? AND setting_key = ?`,
			p.UserID, p.UserID, key,
		)
		result.WriteOK[any](w, nil)
	})
}

func logicalDeleteUser(ctx context.Context, d *app.Deps, targetID, actorID int64, confirmUsername string, adminInitiated bool) *result.BizError {
	if adminInitiated && targetID == actorID {
		return result.FromErrorDef(result.ErrUserAdminDeleteSelfForbidden, http.StatusOK)
	}
	u, err := loadActiveUserByID(ctx, d, targetID)
	if err != nil || u == nil {
		return result.FromErrorDef(result.ErrNotFound, http.StatusOK)
	}
	if confirmUsername != u.Username {
		return result.FromErrorDef(result.ErrDeactivationConfirmMismatch, http.StatusOK)
	}
	if u.IsAdmin == 1 {
		var adminCnt int
		_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(*) FROM user WHERE is_deleted = 0 AND is_admin = 1`).Scan(&adminCnt)
		if adminCnt <= 1 {
			return result.FromErrorDef(result.ErrUserAdminSolePlatformAdminBlocked, http.StatusOK)
		}
	}
	var ownedOrgs int
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(*) FROM org WHERE owner_id = ? AND is_deleted = 0`, targetID).Scan(&ownedOrgs)
	if ownedOrgs > 0 {
		return result.FromErrorDef(result.ErrUserAdminOwnerBlocked, http.StatusOK)
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	tombstone := fmt.Sprintf("#deleted-%d", targetID)
	var oldEmail any
	if u.Email.Valid {
		oldEmail = u.Email.String
	}
	_, err = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE user
		 SET is_deleted = 1, deleted_username = ?, username = ?, deleted_email = ?, email = NULL,
		     deleted_at = ?, deleted_by = ?, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND is_deleted = 0`,
		u.Username, tombstone, oldEmail, nowStr, actorID, targetID,
	)
	if err != nil {
		return result.FromErrorDef(result.ErrSystemError, http.StatusOK)
	}
	_, _ = d.Store.Conn(ctx).ExecContext(ctx, `UPDATE org_member SET is_deleted = 1 WHERE user_id = ?`, targetID)
	if d.KV != nil && d.JWT != nil {
		d.KV.Set(fmt.Sprintf("jwt:revoked_after:%d", targetID), strconv.FormatInt(jwt.NextTimestampNs(), 10), time.Duration(d.JWT.AccessTTLSeconds()+60)*time.Second)
	}
	return nil
}
