package phase1

import (
	"context"
	"database/sql"
	"net/http"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/authctx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/i18n"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

type UserAdminUserVO struct {
	ID                                    int64   `json:"id"`
	Username                              string  `json:"username"`
	Nickname                              *string `json:"nickname"`
	Email                                 *string `json:"email"`
	Phone                                 *string `json:"phone"`
	Status                                string  `json:"status"`
	IsAdmin                               bool    `json:"isAdmin"`
	CreatedAt                             string  `json:"createdAt"`
	LastLoginAt                           *string `json:"lastLoginAt"`
	DeletedAt                             *string `json:"deletedAt"`
	DeletedByID                           *int64  `json:"deletedById"`
	DeletedByName                         *string `json:"deletedByName"`
	Editable                              bool    `json:"editable"`
	Restorable                            bool    `json:"restorable"`
	CanCreateWorkspace                    bool    `json:"canCreateWorkspace"`
	WorkspaceCreationEditable             bool    `json:"workspaceCreationEditable"`
	WorkspaceCreationGlobalDefaultAllowed bool    `json:"workspaceCreationGlobalDefaultAllowed"`
	WorkspaceCreationAdminLocked          bool    `json:"workspaceCreationAdminLocked"`
}

type UserAdminWorkspaceVO struct {
	WorkspaceID int64  `json:"workspaceId"`
	Name        string `json:"name"`
	AccessLevel string `json:"accessLevel"`
	IsOwner     bool   `json:"isOwner"`
	JoinedAt    string `json:"joinedAt"`
}

type UserImIdentityVO struct {
	Provider       string  `json:"provider"`
	ExternalUserID *string `json:"externalUserId"`
	Configured     bool    `json:"configured"`
	PlatformReady  bool    `json:"platformReady"`
	TestAvailable  bool    `json:"testAvailable"`
}

type PlatformAdminVO struct {
	UserID               int64   `json:"userId"`
	Username             string  `json:"username"`
	Nickname             *string `json:"nickname"`
	Email                *string `json:"email"`
	Active               bool    `json:"active"`
	Self                 bool    `json:"self"`
	Removable            bool    `json:"removable"`
	RemoveDisabledReason *string `json:"removeDisabledReason"`
}

type PlatformAdminListVO struct {
	Admins    []PlatformAdminVO `json:"admins"`
	CanManage bool              `json:"canManage"`
}

func userAccountStatusString(u *userRow) string {
	if u.IsDeleted == 1 {
		return "DELETED"
	}
	if u.Status == 2 {
		return "PENDING_REVIEW"
	}
	if u.Status == 1 && (!u.PasswordHash.Valid || u.PasswordHash.String == "DEACTIVATED") {
		return "DEACTIVATED"
	}
	return "NORMAL"
}

func toUserAdminVO(ctx context.Context, d *app.Deps, u *userRow, globalWSAllowed bool) UserAdminUserVO {
	st := userAccountStatusString(u)
	uname := u.Username
	emailPtr := nullStrPtr(u.Email)
	var delAt *string
	var delByID *int64
	var delByName *string
	if st == "DELETED" {
		if u.DeletedUsername.Valid {
			uname = u.DeletedUsername.String
		}
		emailPtr = nullStrPtr(u.DeletedEmail)
		delAt = nullStrPtr(u.DeletedAt)
		if u.DeletedBy.Valid {
			id := u.DeletedBy.Int64
			delByID = &id
			if actor, _ := loadAnyUserByID(ctx, d, id); actor != nil {
				nm := actor.Username
				if actor.IsDeleted == 1 && actor.DeletedUsername.Valid {
					nm = actor.DeletedUsername.String
				}
				delByName = &nm
			}
		}
	}
	isAdm := u.IsAdmin == 1
	canCreate := isAdm || globalWSAllowed || u.WorkspaceCreationGranted == 1
	return UserAdminUserVO{
		ID:                                    u.ID,
		Username:                              uname,
		Nickname:                              nullStrPtr(u.Nickname),
		Email:                                 emailPtr,
		Phone:                                 nullStrPtr(u.Phone),
		Status:                                st,
		IsAdmin:                               isAdm,
		CreatedAt:                             u.GmtCreate,
		LastLoginAt:                           nullStrPtr(u.LastLoginAt),
		DeletedAt:                             delAt,
		DeletedByID:                           delByID,
		DeletedByName:                         delByName,
		Editable:                              st == "NORMAL",
		Restorable:                            st == "DELETED",
		CanCreateWorkspace:                    canCreate,
		WorkspaceCreationEditable:             st == "NORMAL" && !isAdm && !globalWSAllowed,
		WorkspaceCreationGlobalDefaultAllowed: globalWSAllowed,
		WorkspaceCreationAdminLocked:          isAdm,
	}
}

func EnsureWorkspaceBuiltinRoles(ctx context.Context, d *app.Deps, workspaceID, actorID int64) (map[string]int64, error) {
	defs := []struct {
		code  string
		name  string
		level string
	}{
		{"ADMIN", "管理员", "ADMIN"},
		{"READ_WRITE", "读写成员", "READ_WRITE"},
		{"READ_ONLY", "只读成员", "READ_ONLY"},
	}
	out := make(map[string]int64, 3)
	for _, def := range defs {
		var rid int64
		err := d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id FROM workspace_role WHERE tenant_id = ? AND code = ? AND is_deleted = 0`,
			workspaceID, def.code,
		).Scan(&rid)
		if err != nil {
			res, insErr := d.Store.Conn(ctx).ExecContext(
				ctx,
				`INSERT INTO workspace_role (tenant_id, code, name, active_name_key, access_level, version, creator_id, modifier_id, is_deleted)
				 VALUES (?, ?, ?, ?, ?, 0, ?, ?, 0)`,
				workspaceID, def.code, def.name, def.code, def.level, actorID, actorID,
			)
			if insErr != nil {
				return nil, insErr
			}
			rid, _ = res.LastInsertId()
		}
		out[def.code] = rid
	}
	return out, nil
}

func listUserWorkspaces(ctx context.Context, d *app.Deps, userID int64) []UserAdminWorkspaceVO {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT o.id, o.name, m.access_level, o.owner_id, m.joined_at
		 FROM org_member m
		 JOIN org o ON o.id = m.tenant_id
		 WHERE m.user_id = ? AND m.is_deleted = 0 AND m.status = 0 AND o.is_deleted = 0 AND o.status = 0
		 ORDER BY o.id ASC`,
		userID,
	)
	if err != nil {
		return []UserAdminWorkspaceVO{}
	}
	defer rows.Close()
	out := make([]UserAdminWorkspaceVO, 0)
	for rows.Next() {
		var wsID, ownerID int64
		var name, lvl, joined string
		if err := rows.Scan(&wsID, &name, &lvl, &ownerID, &joined); err == nil {
			out = append(out, UserAdminWorkspaceVO{
				WorkspaceID: wsID,
				Name:        name,
				AccessLevel: normalizeAccessRole(lvl),
				IsOwner:     ownerID == userID,
				JoinedAt:    joined,
			})
		}
	}
	return out
}

func buildPlatformAdminList(ctx context.Context, d *app.Deps, callerID int64, isCallerAdmin bool, loc i18n.Locale) PlatformAdminListVO {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, username, nickname, email, status FROM user WHERE is_deleted = 0 AND is_admin = 1 ORDER BY id ASC`,
	)
	if err != nil {
		return PlatformAdminListVO{Admins: []PlatformAdminVO{}, CanManage: isCallerAdmin}
	}
	defer rows.Close()
	type rawAdm struct {
		id     int64
		uname  string
		nick   sql.NullString
		email  sql.NullString
		status int
	}
	var raws []rawAdm
	for rows.Next() {
		var item rawAdm
		if err := rows.Scan(&item.id, &item.uname, &item.nick, &item.email, &item.status); err == nil {
			raws = append(raws, item)
		}
	}
	admins := make([]PlatformAdminVO, 0, len(raws))
	for _, item := range raws {
		self := item.id == callerID
		removable := !self && len(raws) > 1
		var reason *string
		if !removable {
			if self {
				msg := i18n.Render(result.ErrSystemAdminSelfRemovalForbidden.MessageKey, nil, result.ErrSystemAdminSelfRemovalForbidden.DefaultZh, loc)
				reason = &msg
			} else {
				msg := i18n.Render(result.ErrSystemAdminLastOneForbidden.MessageKey, nil, result.ErrSystemAdminLastOneForbidden.DefaultZh, loc)
				reason = &msg
			}
		}
		admins = append(admins, PlatformAdminVO{
			UserID:               item.id,
			Username:             item.uname,
			Nickname:             nullStrPtr(item.nick),
			Email:                nullStrPtr(item.email),
			Active:               item.status == 0,
			Self:                 self,
			Removable:            removable,
			RemoveDisabledReason: reason,
		})
	}
	return PlatformAdminListVO{
		Admins:    admins,
		CanManage: isCallerAdmin,
	}
}

func registerAdminAndAccessRoutes(reg *registry.Registry, d *app.Deps) {
	// === PlatformAdminController (`/api/platform/admins`) ===
	reg.Handle(registry.RouteMeta{
		LedgerID: "access.PlatformAdminController.list:GET:/api/platform/admins",
		Phase:    1, Method: "GET", Path: "/api/platform/admins",
	}, "/api/platform/admins", func(w http.ResponseWriter, r *http.Request) {
		p := authctx.FromRequest(r)
		result.WriteOK(w, buildPlatformAdminList(r.Context(), d, p.UserID, p.IsAdmin, authctx.LocaleFromRequest(r)))
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "access.PlatformAdminController.candidates:GET:/api/platform/admins/candidates",
		Phase:    1, Method: "GET", Path: "/api/platform/admins/candidates",
	}, "/api/platform/admins/candidates", func(w http.ResponseWriter, r *http.Request) {
		if _, be := RequireSystemAdmin(r); be != nil {
			result.WriteError(w, r, be)
			return
		}
		kw := strings.TrimSpace(r.URL.Query().Get("keyword"))
		query := `SELECT id, username, nickname, email FROM user WHERE is_deleted = 0 AND status = 0 AND is_admin = 0`
		var args []any
		if kw != "" {
			like := "%" + kw + "%"
			query += ` AND (username LIKE ? OR COALESCE(email,'') LIKE ? OR COALESCE(nickname,'') LIKE ?)`
			args = append(args, like, like, like)
		}
		query += ` ORDER BY id ASC LIMIT 20`
		rows, err := d.Store.Conn(r.Context()).QueryContext(r.Context(), query, args...)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		defer rows.Close()
		out := make([]map[string]any, 0)
		for rows.Next() {
			var id int64
			var uname string
			var nick, email sql.NullString
			if err := rows.Scan(&id, &uname, &nick, &email); err == nil {
				out = append(out, map[string]any{
					"userId":   id,
					"username": uname,
					"nickname": nullStrPtr(nick),
					"email":    nullStrPtr(email),
				})
			}
		}
		result.WriteOK(w, out)
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "access.PlatformAdminController.add:POST:/api/platform/admins",
		Phase:    1, Method: "POST", Path: "/api/platform/admins",
	}, "/api/platform/admins", func(w http.ResponseWriter, r *http.Request) {
		p, be := RequireSystemAdmin(r)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			UserID *int64 `json:"userId"`
		}
		_ = httpx.ReadOptionalJSON(r, &req)
		if req.UserID == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemAdminUserRequired, http.StatusOK))
			return
		}
		u, _ := loadActiveUserByID(r.Context(), d, *req.UserID)
		if u == nil || u.Status != 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemAdminTargetNotFound, http.StatusOK))
			return
		}
		_, _ = d.Store.Conn(r.Context()).ExecContext(r.Context(), `UPDATE user SET is_admin = 1, gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`, u.ID)
		result.WriteOK(w, buildPlatformAdminList(r.Context(), d, p.UserID, true, authctx.LocaleFromRequest(r)))
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "access.PlatformAdminController.remove:DELETE:/api/platform/admins/{userId}",
		Phase:    1, Method: "DELETE", Path: "/api/platform/admins/{userId}",
	}, "/api/platform/admins/{userId}", func(w http.ResponseWriter, r *http.Request) {
		p, be := RequireSystemAdmin(r)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		targetID, be := httpx.PathInt64(r, "userId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if targetID == p.UserID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemAdminSelfRemovalForbidden, http.StatusOK))
			return
		}
		u, _ := loadActiveUserByID(r.Context(), d, targetID)
		if u == nil || u.IsAdmin != 1 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemAdminTargetNotAdmin, http.StatusOK))
			return
		}
		var cnt int
		_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT COUNT(*) FROM user WHERE is_deleted = 0 AND is_admin = 1`).Scan(&cnt)
		if cnt <= 1 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemAdminLastOneForbidden, http.StatusOK))
			return
		}
		_, _ = d.Store.Conn(r.Context()).ExecContext(r.Context(), `UPDATE user SET is_admin = 0, gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`, targetID)
		result.WriteOK(w, buildPlatformAdminList(r.Context(), d, p.UserID, true, authctx.LocaleFromRequest(r)))
	})

	// === UserAdminController (`/api/platform/users`, 15 routes) ===
	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserAdminController.list:GET:/api/platform/users",
		Phase:    1, Method: "GET", Path: "/api/platform/users",
	}, "/api/platform/users", func(w http.ResponseWriter, r *http.Request) {
		if _, be := RequireSystemAdmin(r); be != nil {
			result.WriteError(w, r, be)
			return
		}
		q := r.URL.Query()
		statusFilter := strings.ToUpper(strings.TrimSpace(q.Get("status")))
		if statusFilter != "" && statusFilter != "ALL" && statusFilter != "NORMAL" && statusFilter != "PENDING_REVIEW" && statusFilter != "DEACTIVATED" && statusFilter != "DELETED" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		typeFilter := strings.ToUpper(strings.TrimSpace(q.Get("type")))
		if typeFilter != "" && typeFilter != "ALL" && typeFilter != "ADMIN" && typeFilter != "USER" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		kw := strings.ToLower(strings.TrimSpace(q.Get("keyword")))
		canCreateParam := strings.TrimSpace(q.Get("canCreateWorkspace"))

		page := httpx.QueryInt(r, "page", 1)
		if page < 1 {
			page = 1
		}
		size := httpx.QueryInt(r, "size", 20)
		if size < 1 {
			size = 20
		}
		if size > 100 {
			size = 100
		}

		globalAllowed := getFeatureSwitchBool(r.Context(), d, "workspaceCreationDefaultAllowed", true)
		rows, err := d.Store.Conn(r.Context()).QueryContext(r.Context(), `SELECT `+userSelectCols+` FROM user ORDER BY id DESC`)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		defer rows.Close()

		var totalAll int64
		var filtered []UserAdminUserVO
		for rows.Next() {
			u, err := scanUserRow(rows)
			if err != nil {
				continue
			}
			totalAll++
			vo := toUserAdminVO(r.Context(), d, u, globalAllowed)
			if statusFilter != "" && statusFilter != "ALL" && vo.Status != statusFilter {
				continue
			}
			if typeFilter == "ADMIN" && !vo.IsAdmin {
				continue
			}
			if typeFilter == "USER" && vo.IsAdmin {
				continue
			}
			if canCreateParam == "true" && !vo.CanCreateWorkspace {
				continue
			}
			if canCreateParam == "false" && vo.CanCreateWorkspace {
				continue
			}
			if kw != "" {
				hay := strings.ToLower(vo.Username)
				if vo.Nickname != nil {
					hay += " " + strings.ToLower(*vo.Nickname)
				}
				if vo.Email != nil {
					hay += " " + strings.ToLower(*vo.Email)
				}
				if vo.Phone != nil {
					hay += " " + strings.ToLower(*vo.Phone)
				}
				if !strings.Contains(hay, kw) {
					continue
				}
			}
			filtered = append(filtered, vo)
		}

		total := int64(len(filtered))
		start := (page - 1) * size
		var pageSlice []UserAdminUserVO
		if start < len(filtered) {
			end := start + size
			if end > len(filtered) {
				end = len(filtered)
			}
			pageSlice = filtered[start:end]
		} else {
			pageSlice = []UserAdminUserVO{}
		}

		result.WriteOK(w, map[string]any{
			"totalAll": totalAll,
			"total":    total,
			"pageNum":  page,
			"pageSize": size,
			"list":     pageSlice,
		})
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserAdminController.detail:GET:/api/platform/users/{id}",
		Phase:    1, Method: "GET", Path: "/api/platform/users/{id}",
	}, "/api/platform/users/{id}", func(w http.ResponseWriter, r *http.Request) {
		if _, be := RequireSystemAdmin(r); be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		u, _ := loadAnyUserByID(r.Context(), d, id)
		if u == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
			return
		}
		globalAllowed := getFeatureSwitchBool(r.Context(), d, "workspaceCreationDefaultAllowed", true)
		result.WriteOK(w, toUserAdminVO(r.Context(), d, u, globalAllowed))
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserAdminController.updateProfile:PUT:/api/platform/users/{id}/profile",
		Phase:    1, Method: "PUT", Path: "/api/platform/users/{id}/profile",
	}, "/api/platform/users/{id}/profile", func(w http.ResponseWriter, r *http.Request) {
		if _, be := RequireSystemAdmin(r); be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		u, _ := loadAnyUserByID(r.Context(), d, id)
		if u == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
			return
		}
		if userAccountStatusString(u) != "NORMAL" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrUserAdminReadonly, http.StatusOK))
			return
		}
		var req struct {
			Nickname string  `json:"nickname"`
			Email    *string `json:"email"`
			Phone    *string `json:"phone"`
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
		var emailArg, phoneArg any
		if req.Email != nil && strings.TrimSpace(*req.Email) != "" {
			emailArg = strings.TrimSpace(*req.Email)
		}
		if req.Phone != nil && strings.TrimSpace(*req.Phone) != "" {
			phoneArg = strings.TrimSpace(*req.Phone)
		}
		if _, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE user SET nickname = ?, email = ?, phone = ?, gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`,
			nick, emailArg, phoneArg, id,
		); err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
			return
		}
		u2, _ := loadAnyUserByID(r.Context(), d, id)
		result.WriteOK(w, toUserAdminVO(r.Context(), d, u2, getFeatureSwitchBool(r.Context(), d, "workspaceCreationDefaultAllowed", true)))
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserAdminController.resetPassword:POST:/api/platform/users/{id}/password",
		Phase:    1, Method: "POST", Path: "/api/platform/users/{id}/password",
	}, "/api/platform/users/{id}/password", func(w http.ResponseWriter, r *http.Request) {
		if _, be := RequireSystemAdmin(r); be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			NewPassword     string `json:"newPassword"`
			ConfirmPassword string `json:"confirmPassword"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		if len(req.NewPassword) < 6 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		if req.NewPassword != req.ConfirmPassword {
			result.WriteError(w, r, result.FromErrorDef(result.ErrUserAdminPasswordMismatch, http.StatusOK))
			return
		}
		u, _ := loadAnyUserByID(r.Context(), d, id)
		if u == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
			return
		}
		if userAccountStatusString(u) != "NORMAL" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrUserAdminReadonly, http.StatusOK))
			return
		}
		hashBytes, _ := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
		_, _ = d.Store.Conn(r.Context()).ExecContext(r.Context(), `UPDATE user SET password_hash = ?, gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`, string(hashBytes), id)
		result.WriteOK[any](w, nil)
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserAdminController.delete:POST:/api/platform/users/{id}/delete",
		Phase:    1, Method: "POST", Path: "/api/platform/users/{id}/delete",
	}, "/api/platform/users/{id}/delete", func(w http.ResponseWriter, r *http.Request) {
		p, be := RequireSystemAdmin(r)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			ConfirmUsername string `json:"confirmUsername"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		if be := logicalDeleteUser(r.Context(), d, id, p.UserID, req.ConfirmUsername, true); be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK[any](w, nil)
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserAdminController.restore:POST:/api/platform/users/{id}/restore",
		Phase:    1, Method: "POST", Path: "/api/platform/users/{id}/restore",
	}, "/api/platform/users/{id}/restore", func(w http.ResponseWriter, r *http.Request) {
		if _, be := RequireSystemAdmin(r); be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		u, _ := loadAnyUserByID(r.Context(), d, id)
		if u == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
			return
		}
		if u.IsDeleted != 1 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrUserAdminNotDeleted, http.StatusOK))
			return
		}
		origUname := u.Username
		if u.DeletedUsername.Valid && u.DeletedUsername.String != "" {
			origUname = u.DeletedUsername.String
		}
		var origEmail any
		if u.DeletedEmail.Valid && u.DeletedEmail.String != "" {
			origEmail = u.DeletedEmail.String
		}
		_, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE user
			 SET is_deleted = 0, status = 0, username = ?, email = ?, deleted_username = NULL,
			     deleted_email = NULL, deleted_at = NULL, deleted_by = NULL, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ? AND is_deleted = 1`,
			origUname, origEmail, id,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrUserAdminRestoreConflict, http.StatusOK))
			return
		}
		result.WriteOK[any](w, nil)
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserAdminController.reviewRegistration:POST:/api/platform/users/{id}/registration-review",
		Phase:    1, Method: "POST", Path: "/api/platform/users/{id}/registration-review",
	}, "/api/platform/users/{id}/registration-review", func(w http.ResponseWriter, r *http.Request) {
		p, be := RequireSystemAdmin(r)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			Decision string `json:"decision"`
		}
		_ = httpx.ReadOptionalJSON(r, &req)
		dec := strings.ToUpper(strings.TrimSpace(req.Decision))
		if dec != "APPROVE" && dec != "REJECT" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrUserRegistrationReviewDecisionInvalid, http.StatusOK))
			return
		}
		u, _ := loadAnyUserByID(r.Context(), d, id)
		if u == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
			return
		}
		if u.IsDeleted == 1 || u.Status != 2 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrUserRegistrationReviewAlreadyHandled, http.StatusOK))
			return
		}
		if dec == "APPROVE" {
			res, _ := d.Store.Conn(r.Context()).ExecContext(r.Context(), `UPDATE user SET status = 0, gmt_modified = CURRENT_TIMESTAMP WHERE id = ? AND is_deleted = 0 AND status = 2`, id)
			if aff, _ := res.RowsAffected(); aff == 0 {
				result.WriteError(w, r, result.FromErrorDef(result.ErrUserRegistrationReviewAlreadyHandled, http.StatusOK))
				return
			}
		} else {
			if be := logicalDeleteUser(r.Context(), d, id, p.UserID, u.Username, true); be != nil {
				result.WriteError(w, r, be)
				return
			}
		}
		u2, _ := loadAnyUserByID(r.Context(), d, id)
		result.WriteOK(w, toUserAdminVO(r.Context(), d, u2, getFeatureSwitchBool(r.Context(), d, "workspaceCreationDefaultAllowed", true)))
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserAdminController.updateWorkspaceCreationPermission:PUT:/api/platform/users/{id}/workspace-creation-permission",
		Phase:    1, Method: "PUT", Path: "/api/platform/users/{id}/workspace-creation-permission",
	}, "/api/platform/users/{id}/workspace-creation-permission", func(w http.ResponseWriter, r *http.Request) {
		if _, be := RequireSystemAdmin(r); be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			Allowed *bool `json:"allowed"`
		}
		_ = httpx.ReadOptionalJSON(r, &req)
		if req.Allowed == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		if getFeatureSwitchBool(r.Context(), d, "workspaceCreationDefaultAllowed", true) {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceCreationPermissionGlobalOverride, http.StatusOK))
			return
		}
		u, _ := loadAnyUserByID(r.Context(), d, id)
		if u == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
			return
		}
		if u.IsDeleted == 1 || u.Status != 0 || u.IsAdmin == 1 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceCreationPermissionReadonly, http.StatusOK))
			return
		}
		flag := 0
		if *req.Allowed {
			flag = 1
		}
		_, _ = d.Store.Conn(r.Context()).ExecContext(r.Context(), `UPDATE user SET workspace_creation_granted = ?, gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`, flag, id)
		u2, _ := loadAnyUserByID(r.Context(), d, id)
		result.WriteOK(w, toUserAdminVO(r.Context(), d, u2, false))
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserAdminController.listWorkspaces:GET:/api/platform/users/{id}/workspaces",
		Phase:    1, Method: "GET", Path: "/api/platform/users/{id}/workspaces",
	}, "/api/platform/users/{id}/workspaces", func(w http.ResponseWriter, r *http.Request) {
		if _, be := RequireSystemAdmin(r); be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, listUserWorkspaces(r.Context(), d, id))
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserAdminController.addWorkspace:POST:/api/platform/users/{id}/workspaces",
		Phase:    1, Method: "POST", Path: "/api/platform/users/{id}/workspaces",
	}, "/api/platform/users/{id}/workspaces", func(w http.ResponseWriter, r *http.Request) {
		p, be := RequireSystemAdmin(r)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		uid, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			WorkspaceID int64  `json:"workspaceId"`
			AccessLevel string `json:"accessLevel"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		lvl := strings.ToUpper(strings.TrimSpace(req.AccessLevel))
		if lvl == "" {
			lvl = "READ_ONLY"
		}
		if lvl != "READ_ONLY" && lvl != "READ_WRITE" && lvl != "ADMIN" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceAccessLevelInvalid, http.StatusBadRequest))
			return
		}
		roleMap, err := EnsureWorkspaceBuiltinRoles(r.Context(), d, req.WorkspaceID, p.UserID)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		roleID := roleMap[lvl]
		res, _ := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE org_member SET access_level = ?, role_id = ?, status = 0, is_deleted = 0, modifier_id = ?, gmt_modified = CURRENT_TIMESTAMP WHERE tenant_id = ? AND user_id = ?`,
			lvl, roleID, p.UserID, req.WorkspaceID, uid,
		)
		if aff, _ := res.RowsAffected(); aff == 0 {
			_, _ = d.Store.Conn(r.Context()).ExecContext(
				r.Context(),
				`INSERT INTO org_member (tenant_id, user_id, status, access_level, role_id, joined_at, creator_id, modifier_id, is_deleted) VALUES (?, ?, 0, ?, ?, CURRENT_TIMESTAMP, ?, ?, 0)`,
				req.WorkspaceID, uid, lvl, roleID, p.UserID, p.UserID,
			)
		}
		result.WriteOK(w, listUserWorkspaces(r.Context(), d, uid))
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserAdminController.updateWorkspaceLevel:PUT:/api/platform/users/{id}/workspaces/{workspaceId}",
		Phase:    1, Method: "PUT", Path: "/api/platform/users/{id}/workspaces/{workspaceId}",
	}, "/api/platform/users/{id}/workspaces/{workspaceId}", func(w http.ResponseWriter, r *http.Request) {
		p, be := RequireSystemAdmin(r)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		uid, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		wsID, be := httpx.PathInt64(r, "workspaceId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			AccessLevel string `json:"accessLevel"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		lvl := strings.ToUpper(strings.TrimSpace(req.AccessLevel))
		if lvl != "READ_ONLY" && lvl != "READ_WRITE" && lvl != "ADMIN" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceAccessLevelInvalid, http.StatusBadRequest))
			return
		}
		var ownerID int64
		_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT owner_id FROM org WHERE id = ?`, wsID).Scan(&ownerID)
		if ownerID == uid {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceOwnerMutationProtected, http.StatusConflict))
			return
		}
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE org_member SET access_level = ?, modifier_id = ?, gmt_modified = CURRENT_TIMESTAMP WHERE tenant_id = ? AND user_id = ? AND is_deleted = 0`,
			lvl, p.UserID, wsID, uid,
		)
		result.WriteOK(w, listUserWorkspaces(r.Context(), d, uid))
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserAdminController.removeWorkspace:DELETE:/api/platform/users/{id}/workspaces/{workspaceId}",
		Phase:    1, Method: "DELETE", Path: "/api/platform/users/{id}/workspaces/{workspaceId}",
	}, "/api/platform/users/{id}/workspaces/{workspaceId}", func(w http.ResponseWriter, r *http.Request) {
		p, be := RequireSystemAdmin(r)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		uid, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		wsID, be := httpx.PathInt64(r, "workspaceId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var ownerID int64
		_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT owner_id FROM org WHERE id = ?`, wsID).Scan(&ownerID)
		if ownerID == uid {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceOwnerMutationProtected, http.StatusConflict))
			return
		}
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE org_member SET is_deleted = 1, modifier_id = ?, gmt_modified = CURRENT_TIMESTAMP WHERE tenant_id = ? AND user_id = ?`,
			p.UserID, wsID, uid,
		)
		result.WriteOK(w, listUserWorkspaces(r.Context(), d, uid))
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserAdminController.listImIdentities:GET:/api/platform/users/{id}/im-identity",
		Phase:    1, Method: "GET", Path: "/api/platform/users/{id}/im-identity",
	}, "/api/platform/users/{id}/im-identity", func(w http.ResponseWriter, r *http.Request) {
		if _, be := RequireSystemAdmin(r); be != nil {
			result.WriteError(w, r, be)
			return
		}
		uid, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		byProv := map[string]string{}
		rows, err := d.Store.Conn(r.Context()).QueryContext(r.Context(), `SELECT provider, external_user_id FROM user_im_identity WHERE user_id = ? AND is_deleted = 0`, uid)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var prov string
				var ext sql.NullString
				if rows.Scan(&prov, &ext) == nil && ext.Valid {
					byProv[strings.ToUpper(prov)] = ext.String
				}
			}
		}
		out := make([]UserImIdentityVO, 0, 2)
		for _, prov := range []string{"DINGTALK", "FEISHU"} {
			extVal, ok := byProv[prov]
			var ptr *string
			if ok && extVal != "" {
				v := extVal
				ptr = &v
			}
			out = append(out, UserImIdentityVO{
				Provider:       prov,
				ExternalUserID: ptr,
				Configured:     ptr != nil,
				PlatformReady:  false,
				TestAvailable:  false,
			})
		}
		result.WriteOK(w, out)
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserAdminController.updateImIdentity:PUT:/api/platform/users/{id}/im-identity/{provider}",
		Phase:    1, Method: "PUT", Path: "/api/platform/users/{id}/im-identity/{provider}",
	}, "/api/platform/users/{id}/im-identity/{provider}", func(w http.ResponseWriter, r *http.Request) {
		p, be := RequireSystemAdmin(r)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		uid, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		prov := strings.ToUpper(strings.TrimSpace(registry.PathParam(r, "provider")))
		if prov != "DINGTALK" && prov != "FEISHU" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		var req struct {
			ExternalUserID string `json:"externalUserId"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		ext := strings.TrimSpace(req.ExternalUserID)
		if len(ext) > 256 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		var extArg any
		var extPtr *string
		if ext != "" {
			extArg = ext
			extPtr = &ext
		}
		res, _ := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE user_im_identity SET external_user_id = ?, is_deleted = 0, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP WHERE user_id = ? AND provider = ?`,
			extArg, p.UserID, uid, prov,
		)
		if aff, _ := res.RowsAffected(); aff == 0 {
			_, _ = d.Store.Conn(r.Context()).ExecContext(
				r.Context(),
				`INSERT INTO user_im_identity (user_id, provider, external_user_id, creator_id, modifier_id, is_deleted, version) VALUES (?, ?, ?, ?, ?, 0, 1)`,
				uid, prov, extArg, p.UserID, p.UserID,
			)
		}
		result.WriteOK(w, UserImIdentityVO{
			Provider:       prov,
			ExternalUserID: extPtr,
			Configured:     extPtr != nil,
			PlatformReady:  false,
			TestAvailable:  false,
		})
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "user.UserAdminController.sendTestIm:POST:/api/platform/users/{id}/im-identity/{provider}/test",
		Phase:    1, Method: "POST", Path: "/api/platform/users/{id}/im-identity/{provider}/test",
	}, "/api/platform/users/{id}/im-identity/{provider}/test", func(w http.ResponseWriter, r *http.Request) {
		if _, be := RequireSystemAdmin(r); be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK[any](w, nil)
	})
}
