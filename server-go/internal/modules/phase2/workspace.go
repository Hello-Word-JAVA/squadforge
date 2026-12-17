package phase2

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/modules/phase1"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/authctx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/jwt"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

type WorkspaceVO struct {
	ID            int64   `json:"id"`
	Name          string  `json:"name"`
	Description   *string `json:"description"`
	Background    *string `json:"background"`
	OwnerID       int64   `json:"ownerId"`
	OwnerName     string  `json:"ownerName"`
	AccessLevel   string  `json:"accessLevel"`
	RoleID        *int64  `json:"roleId,omitempty"`
	RoleName      *string `json:"roleName,omitempty"`
	MemberCount   int64   `json:"memberCount"`
	WorkitemCount int64   `json:"workitemCount"`
	IsOwner       bool    `json:"isOwner"`
	CanManage     bool    `json:"canManage"`
	Version       int     `json:"version"`
	CreatedAt     string  `json:"createdAt,omitempty"`
}

type WorkspaceListItemVO struct {
	ID               int64   `json:"id"`
	Name             string  `json:"name"`
	Description      *string `json:"description"`
	Background       *string `json:"background"`
	OwnerID          int64   `json:"ownerId"`
	OwnerName        string  `json:"ownerName"`
	MemberCount      int64   `json:"memberCount"`
	WorkitemCount    int64   `json:"workitemCount"`
	MembershipStatus string  `json:"membershipStatus"`
	AccessLevel      *string `json:"accessLevel"`
	PendingRequestID *int64  `json:"pendingRequestId"`
	IsOwner          bool    `json:"isOwner"`
	CanManage        bool    `json:"canManage"`
	Version          int     `json:"version"`
}

type WorkspaceRecycleBinItemVO struct {
	ID            int64   `json:"id"`
	Name          string  `json:"name"`
	Description   *string `json:"description"`
	OwnerID       int64   `json:"ownerId"`
	OwnerName     string  `json:"ownerName"`
	DeletedAt     *string `json:"deletedAt"`
	DeletedByID   *int64  `json:"deletedById"`
	DeletedByName *string `json:"deletedByName"`
	Restorable    bool    `json:"restorable"`
	Version       int     `json:"version"`
}

type AdminContactVO struct {
	UserID   int64   `json:"userId"`
	Username string  `json:"username"`
	Nickname *string `json:"nickname"`
	Email    *string `json:"email"`
}

type WorkspaceCreationRequestVO struct {
	CanCreate             bool             `json:"canCreate"`
	Pending               bool             `json:"pending"`
	RequestID             *int64           `json:"requestId"`
	AdministratorContacts []AdminContactVO `json:"administratorContacts"`
}

type WorkspaceMembershipVO struct {
	WorkspaceID       int64    `json:"workspaceId"`
	UserID            int64    `json:"userId"`
	AccessLevel       string   `json:"accessLevel"`
	RoleID            *int64   `json:"roleId"`
	RoleCode          *string  `json:"roleCode"`
	RoleName          *string  `json:"roleName"`
	IsOwner           bool     `json:"isOwner"`
	IsPlatformAdmin   bool     `json:"isPlatformAdmin"`
	CanManage         bool     `json:"canManage"`
	ReadOnlyDomains   []string `json:"readOnlyDomains"`
	IdentityTags      []string `json:"identityTags"`
}

type WorkspaceMemberVO struct {
	UserID          int64    `json:"userId"`
	Username        string   `json:"username"`
	Nickname        *string  `json:"nickname"`
	Email           *string  `json:"email"`
	AvatarURL       *string  `json:"avatarUrl"`
	AccessLevel     string   `json:"accessLevel"`
	RoleID          *int64   `json:"roleId"`
	RoleCode        *string  `json:"roleCode"`
	RoleName        *string  `json:"roleName"`
	ReadOnlyDomains []string `json:"readOnlyDomains"`
	IdentityTags    []string `json:"identityTags"`
	IsOwner         bool     `json:"isOwner"`
	JoinedAt        string   `json:"joinedAt"`
}

type MemberCandidateVO struct {
	UserID        int64   `json:"userId"`
	Username      string  `json:"username"`
	Nickname      *string `json:"nickname"`
	Email         *string `json:"email"`
	AvatarURL     *string `json:"avatarUrl"`
	AlreadyMember bool    `json:"alreadyMember"`
}

type WorkspaceAccessRequestVO struct {
	ID             int64   `json:"id"`
	WorkspaceID    int64   `json:"workspaceId"`
	WorkspaceName  string  `json:"workspaceName"`
	RequesterID    int64   `json:"requesterId"`
	RequesterName  string  `json:"requesterName"`
	RequesterEmail *string `json:"requesterEmail"`
	RequestedLevel string  `json:"requestedLevel"`
	Status         string  `json:"status"`
	ReviewerID     *int64  `json:"reviewerId"`
	ReviewerName   *string `json:"reviewerName"`
	RejectReason   *string `json:"rejectReason"`
	CreatedAt      string  `json:"createdAt"`
	UpdatedAt      string  `json:"updatedAt"`
}

type WorkspaceRoleVO struct {
	ID              int64    `json:"id"`
	Code            *string  `json:"code"`
	Name            string   `json:"name"`
	AccessLevel     string   `json:"accessLevel"`
	Builtin         bool     `json:"builtin"`
	ReadOnlyDomains []string `json:"readOnlyDomains"`
	MemberCount     int64    `json:"memberCount"`
	Version         int      `json:"version"`
}

type WorkspaceGuideVO struct {
	WorkspaceID     int64   `json:"workspaceId"`
	UserID          int64   `json:"userId"`
	Eligible        bool    `json:"eligible"`
	Status          string  `json:"status"`
	Stage           int     `json:"stage"`
	Substep         int     `json:"substep"`
	ConversationID  *int64  `json:"conversationId"`
	ClientMessageID *string `json:"clientMessageId"`
	Version         int     `json:"version"`
}

func registerWorkspaceRoutes(reg *registry.Registry, d *app.Deps) {
	// WorkspaceController (24 routes)
	handleRoute(reg, "workspace.WorkspaceController.create:POST:/api/workspaces", http.MethodPost, "/api/workspaces", func(w http.ResponseWriter, r *http.Request) {
		wsCreate(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.myCreationRequest:GET:/api/workspaces/creation-requests/me", http.MethodGet, "/api/workspaces/creation-requests/me", func(w http.ResponseWriter, r *http.Request) {
		wsMyCreationRequest(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.requestCreationPermission:POST:/api/workspaces/creation-requests", http.MethodPost, "/api/workspaces/creation-requests", func(w http.ResponseWriter, r *http.Request) {
		wsRequestCreationPermission(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.mine:GET:/api/workspaces/mine", http.MethodGet, "/api/workspaces/mine", func(w http.ResponseWriter, r *http.Request) {
		wsMine(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.switchWorkspace:POST:/api/workspaces/{id}/switch", http.MethodPost, "/api/workspaces/{id}/switch", func(w http.ResponseWriter, r *http.Request) {
		wsSwitch(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.listAllWorkspaces:GET:/api/workspaces/all", http.MethodGet, "/api/workspaces/all", func(w http.ResponseWriter, r *http.Request) {
		wsListAll(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.update:PUT:/api/workspaces/{id}", http.MethodPut, "/api/workspaces/{id}", func(w http.ResponseWriter, r *http.Request) {
		wsUpdate(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.delete:DELETE:/api/workspaces/{id}", http.MethodDelete, "/api/workspaces/{id}", func(w http.ResponseWriter, r *http.Request) {
		wsDelete(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.recycleBin:GET:/api/workspaces/recycle-bin", http.MethodGet, "/api/workspaces/recycle-bin", func(w http.ResponseWriter, r *http.Request) {
		wsRecycleBin(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.restore:POST:/api/workspaces/{id}/restore", http.MethodPost, "/api/workspaces/{id}/restore", func(w http.ResponseWriter, r *http.Request) {
		wsRestore(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.submitAccessRequest:POST:/api/workspaces/{id}/access-requests", http.MethodPost, "/api/workspaces/{id}/access-requests", func(w http.ResponseWriter, r *http.Request) {
		wsSubmitAccessRequest(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.cancelAccessRequest:POST:/api/workspaces/{id}/access-requests/{requestId}/cancel", http.MethodPost, "/api/workspaces/{id}/access-requests/{requestId}/cancel", func(w http.ResponseWriter, r *http.Request) {
		wsCancelAccessRequest(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.current:GET:/api/workspaces/current", http.MethodGet, "/api/workspaces/current", func(w http.ResponseWriter, r *http.Request) {
		wsCurrent(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.currentMembership:GET:/api/workspaces/current/membership", http.MethodGet, "/api/workspaces/current/membership", func(w http.ResponseWriter, r *http.Request) {
		wsCurrentMembership(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.listMembers:GET:/api/workspaces/current/members", http.MethodGet, "/api/workspaces/current/members", func(w http.ResponseWriter, r *http.Request) {
		wsListMembers(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.searchMemberCandidates:GET:/api/workspaces/current/member-candidates", http.MethodGet, "/api/workspaces/current/member-candidates", func(w http.ResponseWriter, r *http.Request) {
		wsSearchCandidates(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.addMember:POST:/api/workspaces/current/members", http.MethodPost, "/api/workspaces/current/members", func(w http.ResponseWriter, r *http.Request) {
		wsAddMember(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.removeMember:DELETE:/api/workspaces/current/members/{userId}", http.MethodDelete, "/api/workspaces/current/members/{userId}", func(w http.ResponseWriter, r *http.Request) {
		wsRemoveMember(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.updateMemberRole:PUT:/api/workspaces/current/members/{userId}/role", http.MethodPut, "/api/workspaces/current/members/{userId}/role", func(w http.ResponseWriter, r *http.Request) {
		wsUpdateMemberRole(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.updateMemberIdentityTags:PUT:/api/workspaces/current/members/{userId}/identity-tags", http.MethodPut, "/api/workspaces/current/members/{userId}/identity-tags", func(w http.ResponseWriter, r *http.Request) {
		wsUpdateMemberIdentityTags(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.transferOwner:POST:/api/workspaces/current/owner/transfer", http.MethodPost, "/api/workspaces/current/owner/transfer", func(w http.ResponseWriter, r *http.Request) {
		wsTransferOwner(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.listAccessRequests:GET:/api/workspaces/current/access-requests", http.MethodGet, "/api/workspaces/current/access-requests", func(w http.ResponseWriter, r *http.Request) {
		wsListAccessRequests(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.approveAccessRequest:POST:/api/workspaces/current/access-requests/{requestId}/approve", http.MethodPost, "/api/workspaces/current/access-requests/{requestId}/approve", func(w http.ResponseWriter, r *http.Request) {
		wsApproveAccessRequest(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceController.rejectAccessRequest:POST:/api/workspaces/current/access-requests/{requestId}/reject", http.MethodPost, "/api/workspaces/current/access-requests/{requestId}/reject", func(w http.ResponseWriter, r *http.Request) {
		wsRejectAccessRequest(w, r, d)
	})

	// WorkspaceRoleController (4 routes)
	handleRoute(reg, "workspace.WorkspaceRoleController.list:GET:/api/workspaces/current/roles", http.MethodGet, "/api/workspaces/current/roles", func(w http.ResponseWriter, r *http.Request) {
		wsRoleList(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceRoleController.create:POST:/api/workspaces/current/roles", http.MethodPost, "/api/workspaces/current/roles", func(w http.ResponseWriter, r *http.Request) {
		wsRoleCreate(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceRoleController.update:PUT:/api/workspaces/current/roles/{id}", http.MethodPut, "/api/workspaces/current/roles/{id}", func(w http.ResponseWriter, r *http.Request) {
		wsRoleUpdate(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceRoleController.delete:DELETE:/api/workspaces/current/roles/{id}", http.MethodDelete, "/api/workspaces/current/roles/{id}", func(w http.ResponseWriter, r *http.Request) {
		wsRoleDelete(w, r, d)
	})

	// WorkspaceGuideController (3 routes)
	handleRoute(reg, "workspace.WorkspaceGuideController.get:GET:/api/workspace-guide", http.MethodGet, "/api/workspace-guide", func(w http.ResponseWriter, r *http.Request) {
		wsGuideGet(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceGuideController.advance:PUT:/api/workspace-guide", http.MethodPut, "/api/workspace-guide", func(w http.ResponseWriter, r *http.Request) {
		wsGuideAdvance(w, r, d)
	})
	handleRoute(reg, "workspace.WorkspaceGuideController.skip:POST:/api/workspace-guide/skip", http.MethodPost, "/api/workspace-guide/skip", func(w http.ResponseWriter, r *http.Request) {
		wsGuideSkip(w, r, d)
	})
}

func loadAdministratorContacts(ctx context.Context, d *app.Deps) []AdminContactVO {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, username, nickname, email FROM user WHERE is_admin = 1 AND is_deleted = 0 AND status = 0 ORDER BY id ASC LIMIT 20`,
	)
	if err != nil {
		return []AdminContactVO{}
	}
	defer rows.Close()
	out := make([]AdminContactVO, 0)
	for rows.Next() {
		var c AdminContactVO
		var nick, email sql.NullString
		if err := rows.Scan(&c.UserID, &c.Username, &nick, &email); err == nil {
			c.Nickname = nullStrPtr(nick)
			c.Email = nullStrPtr(email)
			out = append(out, c)
		}
	}
	return out
}

func canUserCreateWorkspace(ctx context.Context, d *app.Deps, p *authctx.Principal) bool {
	if p.IsAdmin {
		return true
	}
	if getFeatureSwitchBool(ctx, d, "workspaceCreationDefaultAllowed", true) {
		return true
	}
	var granted int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT workspace_creation_granted FROM user WHERE id = ? AND is_deleted = 0`,
		p.UserID,
	).Scan(&granted)
	return granted == 1
}

func wsMyCreationRequest(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireAuth(r)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	canCreate := canUserCreateWorkspace(ctx, d, p)
	var reqID sql.NullInt64
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM workspace_creation_request WHERE user_id = ? AND status = 'PENDING' ORDER BY id DESC LIMIT 1`,
		p.UserID,
	).Scan(&reqID)
	vo := WorkspaceCreationRequestVO{
		CanCreate:             canCreate,
		Pending:               reqID.Valid && !canCreate,
		RequestID:             nullInt64Ptr(reqID),
		AdministratorContacts: loadAdministratorContacts(ctx, d),
	}
	if canCreate {
		vo.RequestID = nil
	}
	result.WriteOK(w, vo)
}

func wsRequestCreationPermission(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireAuth(r)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	if canUserCreateWorkspace(ctx, d, p) {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceCreationRequestAlreadyGranted, http.StatusOK))
		return
	}
	var existingID int64
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM workspace_creation_request WHERE user_id = ? AND status = 'PENDING' LIMIT 1`,
		p.UserID,
	).Scan(&existingID)
	if err != nil {
		res, insErr := d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO workspace_creation_request (user_id, status, pending_marker) VALUES (?, 'PENDING', 1)`,
			p.UserID,
		)
		if insErr == nil {
			existingID, _ = res.LastInsertId()
		} else {
			_ = d.Store.Conn(ctx).QueryRowContext(
				ctx,
				`SELECT id FROM workspace_creation_request WHERE user_id = ? AND status = 'PENDING' LIMIT 1`,
				p.UserID,
			).Scan(&existingID)
		}
	}
	var ridPtr *int64
	if existingID > 0 {
		ridPtr = &existingID
	}
	result.WriteOK(w, WorkspaceCreationRequestVO{
		CanCreate:             false,
		Pending:               existingID > 0,
		RequestID:             ridPtr,
		AdministratorContacts: loadAdministratorContacts(ctx, d),
	})
}

func wsCreate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireAuth(r)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	if !canUserCreateWorkspace(ctx, d, p) {
		be := result.FromErrorDef(result.ErrWorkspaceCreationPermissionDenied, http.StatusForbidden)
		be.Data = map[string]any{"administratorContacts": loadAdministratorContacts(ctx, d)}
		result.WriteError(w, r, be)
		return
	}

	var req struct {
		Name        string  `json:"name"`
		Description *string `json:"description"`
		Background  *string `json:"background"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceNameRequired, http.StatusOK))
		return
	}
	if len([]rune(name)) > 128 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}

	var dupCount int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM org WHERE active_name_key = ?`,
		name,
	).Scan(&dupCount)
	if dupCount > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceNameDuplicate, http.StatusOK))
		return
	}

	desc := trimPtr(req.Description)
	bg := trimPtr(req.Background)
	slug := "ws-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]

	var wsID int64
	var adminRoleID int64
	txErr := d.Store.WithTx(ctx, func(txCtx context.Context) error {
		res, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`INSERT INTO org (name, active_name_key, slug, description, background, owner_id, status, creator_id, modifier_id, is_deleted, version)
			 VALUES (?, ?, ?, ?, ?, ?, 0, ?, ?, 0, 0)`,
			name, name, slug, desc, bg, p.UserID, p.UserID, p.UserID,
		)
		if err != nil {
			return err
		}
		wsID, err = res.LastInsertId()
		if err != nil {
			return err
		}

		roles, err := phase1.EnsureWorkspaceBuiltinRoles(txCtx, d, wsID, p.UserID)
		if err != nil {
			return err
		}
		adminRoleID = roles["ADMIN"]

		_, err = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`INSERT INTO org_member (tenant_id, user_id, status, access_level, role_id, identity_tags, creator_id, modifier_id, is_deleted)
			 VALUES (?, ?, 0, 'ADMIN', ?, '[]', ?, ?, 0)`,
			wsID, p.UserID, adminRoleID, p.UserID, p.UserID,
		)
		if err != nil {
			return err
		}

		if err := seedDefaultStatusTemplates(txCtx, d, wsID, p.UserID); err != nil {
			return err
		}
		if _, err := seedPlatformAgent(txCtx, d, wsID, p.UserID); err != nil {
			return err
		}

		_, err = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`INSERT INTO workspace_guide_progress (workspace_id, user_id, status, stage, substep, version, creator_id, modifier_id)
			 VALUES (?, ?, 'PENDING', 1, 0, 0, ?, ?)`,
			wsID, p.UserID, p.UserID, p.UserID,
		)
		if err != nil {
			return err
		}

		_, _ = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE workspace_creation_request SET status = 'APPROVED', pending_marker = NULL, gmt_modified = CURRENT_TIMESTAMP
			 WHERE user_id = ? AND status = 'PENDING'`,
			p.UserID,
		)
		recordAudit(txCtx, d, wsID, p.UserID, "WORKSPACE", "CREATE", "WORKSPACE", wsID, map[string]any{"name": name})
		return nil
	})
	if txErr != nil {
		if strings.Contains(strings.ToLower(txErr.Error()), "unique") || strings.Contains(strings.ToLower(txErr.Error()), "duplicate") {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceNameDuplicate, http.StatusOK))
			return
		}
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}

	vo, loadErr := loadWorkspaceVO(ctx, d, wsID, p)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	result.WriteOK(w, vo)
}

func loadWorkspaceVO(ctx context.Context, d *app.Deps, wsID int64, p *authctx.Principal) (*WorkspaceVO, *result.BizError) {
	var id, ownerID int64
	var name, createdAt string
	var desc, bg sql.NullString
	var ver, status, isDel int
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, name, description, background, owner_id, status, is_deleted, version, gmt_create FROM org WHERE id = ?`,
		wsID,
	).Scan(&id, &name, &desc, &bg, &ownerID, &status, &isDel, &ver, &createdAt)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrOrgNotFoundOrNoPermission, http.StatusOK)
	}
	if isDel != 0 || status != 0 {
		return nil, result.FromErrorDef(result.ErrOrgDeletedOrDisabled, http.StatusOK)
	}

	var accessLvl sql.NullString
	var roleID sql.NullInt64
	var roleName sql.NullString
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT m.access_level, m.role_id, wr.name
		 FROM org_member m
		 LEFT JOIN workspace_role wr ON wr.id = m.role_id AND wr.is_deleted = 0
		 WHERE m.tenant_id = ? AND m.user_id = ? AND m.is_deleted = 0 AND m.status = 0 LIMIT 1`,
		wsID, p.UserID,
	).Scan(&accessLvl, &roleID, &roleName)

	effLevel := "READ_ONLY"
	if accessLvl.Valid && accessLvl.String != "" {
		effLevel = normalizeWSLevel(accessLvl.String)
	} else if p.IsAdmin {
		effLevel = "ADMIN"
	}

	var memberCount, workitemCount int64
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM org_member WHERE tenant_id = ? AND is_deleted = 0 AND status = 0`, wsID).Scan(&memberCount)
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM workitem WHERE tenant_id = ? AND is_deleted = 0`, wsID).Scan(&workitemCount)

	isOwner := ownerID == p.UserID
	canManage := p.IsAdmin || isOwner || effLevel == "ADMIN"
	return &WorkspaceVO{
		ID:            id,
		Name:          name,
		Description:   nullStrPtr(desc),
		Background:    nullStrPtr(bg),
		OwnerID:       ownerID,
		OwnerName:     userDisplayName(ctx, d, ownerID),
		AccessLevel:   effLevel,
		RoleID:        nullInt64Ptr(roleID),
		RoleName:      nullStrPtr(roleName),
		MemberCount:   memberCount,
		WorkitemCount: workitemCount,
		IsOwner:       isOwner,
		CanManage:     canManage,
		Version:       ver,
		CreatedAt:     createdAt,
	}, nil
}

func normalizeWSLevel(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "ADMIN", "OWNER":
		return "ADMIN"
	case "READ_WRITE", "MEMBER", "DEVELOPER":
		return "READ_WRITE"
	default:
		return "READ_ONLY"
	}
}

func wsMine(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireAuth(r)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT o.id
		 FROM org o
		 INNER JOIN org_member m ON m.tenant_id = o.id AND m.user_id = ? AND m.is_deleted = 0 AND m.status = 0
		 WHERE o.is_deleted = 0 AND o.status = 0
		 ORDER BY o.id DESC`,
		p.UserID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()

	list := make([]WorkspaceVO, 0, len(ids))
	for _, id := range ids {
		if vo, err := loadWorkspaceVO(ctx, d, id, p); err == nil && vo != nil {
			list = append(list, *vo)
		}
	}
	result.WriteOK(w, list)
}

func wsListAll(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireAuth(r)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	pageNum, pageSize, offset := httpx.PageParams(r)
	kw := strings.TrimSpace(r.URL.Query().Get("keyword"))

	where := `WHERE o.is_deleted = 0 AND o.status = 0`
	args := []any{}
	if kw != "" {
		where += ` AND (o.name LIKE ? OR o.description LIKE ?)`
		like := "%" + kw + "%"
		args = append(args, like, like)
	}

	var total int64
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM org o `+where, args...).Scan(&total)

	qArgs := append(append([]any{}, args...), pageSize, offset)
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT o.id, o.name, o.description, o.background, o.owner_id, o.version
		 FROM org o `+where+` ORDER BY o.id DESC LIMIT ? OFFSET ?`,
		qArgs...,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	type orgBase struct {
		id      int64
		name    string
		desc    sql.NullString
		bg      sql.NullString
		ownerID int64
		ver     int
	}
	var bases []orgBase
	for rows.Next() {
		var b orgBase
		if rows.Scan(&b.id, &b.name, &b.desc, &b.bg, &b.ownerID, &b.ver) == nil {
			bases = append(bases, b)
		}
	}
	rows.Close()

	items := make([]WorkspaceListItemVO, 0, len(bases))
	for _, b := range bases {
		var memberCount, workitemCount int64
		_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM org_member WHERE tenant_id = ? AND is_deleted = 0 AND status = 0`, b.id).Scan(&memberCount)
		_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM workitem WHERE tenant_id = ? AND is_deleted = 0`, b.id).Scan(&workitemCount)

		var accessLvl sql.NullString
		memErr := d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT access_level FROM org_member WHERE tenant_id = ? AND user_id = ? AND is_deleted = 0 AND status = 0 LIMIT 1`,
			b.id, p.UserID,
		).Scan(&accessLvl)

		var pendingReqID sql.NullInt64
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id FROM workspace_access_request WHERE tenant_id = ? AND requester_id = ? AND status = 'PENDING' ORDER BY id DESC LIMIT 1`,
			b.id, p.UserID,
		).Scan(&pendingReqID)

		memStatus := "NOT_MEMBER"
		var lvlPtr *string
		if memErr == nil && accessLvl.Valid {
			memStatus = "MEMBER"
			norm := normalizeWSLevel(accessLvl.String)
			lvlPtr = &norm
		} else if pendingReqID.Valid {
			memStatus = "PENDING"
		} else if p.IsAdmin {
			adm := "ADMIN"
			lvlPtr = &adm
		}

		isOwner := b.ownerID == p.UserID
		canManage := p.IsAdmin || isOwner || (lvlPtr != nil && *lvlPtr == "ADMIN")
		items = append(items, WorkspaceListItemVO{
			ID:               b.id,
			Name:             b.name,
			Description:      nullStrPtr(b.desc),
			Background:       nullStrPtr(b.bg),
			OwnerID:          b.ownerID,
			OwnerName:        userDisplayName(ctx, d, b.ownerID),
			MemberCount:      memberCount,
			WorkitemCount:    workitemCount,
			MembershipStatus: memStatus,
			AccessLevel:      lvlPtr,
			PendingRequestID: nullInt64Ptr(pendingReqID),
			IsOwner:          isOwner,
			CanManage:        canManage,
			Version:          b.ver,
		})
	}
	result.WriteOK(w, result.NewPage(items, total, pageNum, pageSize))
}

func wsSwitch(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireAuth(r)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	wsID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()

	var status, isDel int
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT status, is_deleted FROM org WHERE id = ?`,
		wsID,
	).Scan(&status, &isDel)
	if err != nil || isDel != 0 || status != 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrOrgDeletedOrDisabled, http.StatusOK))
		return
	}

	var accessLvl sql.NullString
	err = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT access_level FROM org_member WHERE tenant_id = ? AND user_id = ? AND is_deleted = 0 AND status = 0 LIMIT 1`,
		wsID, p.UserID,
	).Scan(&accessLvl)
	effLevel := "ADMIN"
	if err != nil {
		if !p.IsAdmin {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceNotMember, http.StatusForbidden))
			return
		}
	} else {
		effLevel = normalizeWSLevel(accessLvl.String)
	}

	tok, signErr := d.JWT.SignAccess(jwt.TokenPayload{
		JTI:                uuid.NewString(),
		UserID:             p.UserID,
		CurrentWorkspaceID: &wsID,
	})
	if signErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}

	vo, _ := loadWorkspaceVO(ctx, d, wsID, p)
	result.WriteOK(w, map[string]any{
		"accessToken": tok,
		"accessLevel": effLevel,
		"workspaceId": wsID,
		"workspace":   vo,
	})
}

func canManageSpecificWorkspace(ctx context.Context, d *app.Deps, wsID int64, p *authctx.Principal, allowDeleted bool) (ownerID int64, curName string, curVer int, isDel int, bizErr *result.BizError) {
	var status int
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT owner_id, name, version, status, is_deleted FROM org WHERE id = ?`,
		wsID,
	).Scan(&ownerID, &curName, &curVer, &status, &isDel)
	if err != nil {
		return 0, "", 0, 0, result.FromErrorDef(result.ErrOrgNotFoundOrNoPermission, http.StatusOK)
	}
	if !allowDeleted && (isDel != 0 || status != 0) {
		return 0, "", 0, isDel, result.FromErrorDef(result.ErrOrgDeletedOrDisabled, http.StatusOK)
	}
	if p.IsAdmin || ownerID == p.UserID {
		return ownerID, curName, curVer, isDel, nil
	}
	var lvl sql.NullString
	mErr := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT access_level FROM org_member WHERE tenant_id = ? AND user_id = ? AND is_deleted = 0 AND status = 0 LIMIT 1`,
		wsID, p.UserID,
	).Scan(&lvl)
	if mErr != nil || normalizeWSLevel(lvl.String) != "ADMIN" {
		return 0, "", 0, isDel, result.FromErrorDef(result.ErrOrgNotFoundOrNoPermission, http.StatusOK)
	}
	return ownerID, curName, curVer, isDel, nil
}

func wsUpdate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireAuth(r)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	wsID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	_, curName, curVer, _, mErr := canManageSpecificWorkspace(ctx, d, wsID, p, false)
	if mErr != nil {
		result.WriteError(w, r, mErr)
		return
	}

	var req struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
		Background  *string `json:"background"`
		Version     *int    `json:"version"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	if req.Version != nil && *req.Version != curVer {
		result.WriteError(w, r, result.FromErrorDef(result.ErrOrgVersionConflict, http.StatusOK))
		return
	}
	newName := curName
	if req.Name != nil {
		newName = strings.TrimSpace(*req.Name)
		if newName == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceNameRequired, http.StatusOK))
			return
		}
	}
	if newName != curName {
		var dup int
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM org WHERE active_name_key = ? AND id <> ?`,
			newName, wsID,
		).Scan(&dup)
		if dup > 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceNameDuplicate, http.StatusOK))
			return
		}
	}

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE org
		 SET name = ?, active_name_key = ?,
		     description = COALESCE(?, description),
		     background = COALESCE(?, background),
		     modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND version = ? AND is_deleted = 0`,
		newName, newName, req.Description, req.Background, p.UserID, wsID, curVer,
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") || strings.Contains(strings.ToLower(err.Error()), "duplicate") {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceNameDuplicate, http.StatusOK))
			return
		}
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrOrgVersionConflict, http.StatusOK))
		return
	}
	recordAudit(ctx, d, wsID, p.UserID, "WORKSPACE", "UPDATE", "WORKSPACE", wsID, map[string]any{"name": newName})
	vo, loadErr := loadWorkspaceVO(ctx, d, wsID, p)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	result.WriteOK(w, vo)
}

func wsDelete(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireAuth(r)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	wsID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	_, curName, _, _, mErr := canManageSpecificWorkspace(ctx, d, wsID, p, false)
	if mErr != nil {
		result.WriteError(w, r, mErr)
		return
	}

	err := d.Store.WithTx(ctx, func(txCtx context.Context) error {
		res, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE org
			 SET is_deleted = 1, active_name_key = NULL, deleted_at = CURRENT_TIMESTAMP, deleted_by = ?,
			     modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ? AND is_deleted = 0`,
			p.UserID, p.UserID, wsID,
		)
		if err != nil {
			return err
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			return fmt.Errorf("already deleted")
		}
		_, _ = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE scheduled_task SET status = 'PAUSED', gmt_modified = CURRENT_TIMESTAMP
			 WHERE workspace_id = ? AND is_deleted = 0 AND status = 'ENABLED'`,
			wsID,
		)
		recordAudit(txCtx, d, wsID, p.UserID, "WORKSPACE", "DELETE", "WORKSPACE", wsID, map[string]any{"name": curName})
		return nil
	})
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrOrgDeletedOrDisabled, http.StatusOK))
		return
	}
	result.WriteOK[any](w, nil)
}

func wsRecycleBin(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireAuth(r)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	pageNum, pageSize, offset := httpx.PageParams(r)
	kw := strings.TrimSpace(r.URL.Query().Get("keyword"))

	where := `WHERE o.is_deleted = 1`
	args := []any{}
	if !p.IsAdmin {
		where += ` AND (o.owner_id = ? OR EXISTS (SELECT 1 FROM org_member m WHERE m.tenant_id = o.id AND m.user_id = ? AND m.access_level = 'ADMIN' AND m.is_deleted = 0 AND m.status = 0))`
		args = append(args, p.UserID, p.UserID)
	}
	if kw != "" {
		where += ` AND o.name LIKE ?`
		args = append(args, "%"+kw+"%")
	}

	var total int64
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM org o `+where, args...).Scan(&total)

	qArgs := append(append([]any{}, args...), pageSize, offset)
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT o.id, o.name, o.description, o.owner_id, o.deleted_at, o.deleted_by, o.version
		 FROM org o `+where+` ORDER BY o.deleted_at DESC, o.id DESC LIMIT ? OFFSET ?`,
		qArgs...,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	type delRow struct {
		id        int64
		name      string
		desc      sql.NullString
		ownerID   int64
		deletedAt sql.NullString
		deletedBy sql.NullInt64
		ver       int
	}
	var listRows []delRow
	for rows.Next() {
		var dr delRow
		if rows.Scan(&dr.id, &dr.name, &dr.desc, &dr.ownerID, &dr.deletedAt, &dr.deletedBy, &dr.ver) == nil {
			listRows = append(listRows, dr)
		}
	}
	rows.Close()

	items := make([]WorkspaceRecycleBinItemVO, 0, len(listRows))
	for _, dr := range listRows {
		var taken int
		_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM org WHERE active_name_key = ?`, dr.name).Scan(&taken)
		var delByName *string
		if dr.deletedBy.Valid {
			nm := userDisplayName(ctx, d, dr.deletedBy.Int64)
			if nm != "" {
				delByName = &nm
			}
		}
		items = append(items, WorkspaceRecycleBinItemVO{
			ID:            dr.id,
			Name:          dr.name,
			Description:   nullStrPtr(dr.desc),
			OwnerID:       dr.ownerID,
			OwnerName:     userDisplayName(ctx, d, dr.ownerID),
			DeletedAt:     nullStrPtr(dr.deletedAt),
			DeletedByID:   nullInt64Ptr(dr.deletedBy),
			DeletedByName: delByName,
			Restorable:    taken == 0,
			Version:       dr.ver,
		})
	}
	result.WriteOK(w, result.NewPage(items, total, pageNum, pageSize))
}

func wsRestore(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireAuth(r)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	wsID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	_, curName, _, isDel, mErr := canManageSpecificWorkspace(ctx, d, wsID, p, true)
	if mErr != nil {
		result.WriteError(w, r, mErr)
		return
	}
	if isDel == 0 {
		vo, loadErr := loadWorkspaceVO(ctx, d, wsID, p)
		if loadErr != nil {
			result.WriteError(w, r, loadErr)
			return
		}
		result.WriteOK(w, vo)
		return
	}

	var req struct {
		NewName *string `json:"newName"`
		Name    *string `json:"name"`
	}
	if err := httpx.ReadOptionalJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	targetName := curName
	if req.NewName != nil {
		targetName = strings.TrimSpace(*req.NewName)
		if targetName == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceNameRequired, http.StatusOK))
			return
		}
	} else if req.Name != nil {
		targetName = strings.TrimSpace(*req.Name)
		if targetName == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceNameRequired, http.StatusOK))
			return
		}
	}

	var taken int
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM org WHERE active_name_key = ?`, targetName).Scan(&taken)
	if taken > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrOrgRestoreNameConflict, http.StatusOK))
		return
	}

	_, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE org
		 SET name = ?, active_name_key = ?, is_deleted = 0, status = 0,
		     deleted_at = NULL, deleted_by = NULL, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND is_deleted = 1`,
		targetName, targetName, p.UserID, wsID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrOrgRestoreNameConflict, http.StatusOK))
		return
	}
	recordAudit(ctx, d, wsID, p.UserID, "WORKSPACE", "RESTORE", "WORKSPACE", wsID, map[string]any{"name": targetName})
	vo, loadErr := loadWorkspaceVO(ctx, d, wsID, p)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	result.WriteOK(w, vo)
}

func wsSubmitAccessRequest(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireAuth(r)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	wsID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()

	var wsName string
	var status, isDel int
	if err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT name, status, is_deleted FROM org WHERE id = ?`, wsID).Scan(&wsName, &status, &isDel); err != nil || isDel != 0 || status != 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrOrgDeletedOrDisabled, http.StatusOK))
		return
	}

	var req struct {
		RequestedLevel string `json:"requestedLevel"`
		AccessLevel    string `json:"accessLevel"`
	}
	_ = httpx.ReadOptionalJSON(r, &req)
	lvl := strings.ToUpper(strings.TrimSpace(req.RequestedLevel))
	if lvl == "" {
		lvl = strings.ToUpper(strings.TrimSpace(req.AccessLevel))
	}
	if lvl == "" {
		lvl = "READ_ONLY"
	}
	if lvl != "READ_ONLY" && lvl != "READ_WRITE" && lvl != "ADMIN" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceAccessRequestLevelInvalid, http.StatusOK))
		return
	}

	var alreadyMember int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM org_member WHERE tenant_id = ? AND user_id = ? AND is_deleted = 0 AND status = 0`,
		wsID, p.UserID,
	).Scan(&alreadyMember)
	if alreadyMember > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceAccessRequestAlreadyMember, http.StatusOK))
		return
	}

	var pendingCount int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM workspace_access_request WHERE tenant_id = ? AND requester_id = ? AND status = 'PENDING'`,
		wsID, p.UserID,
	).Scan(&pendingCount)
	if pendingCount > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceAccessRequestDuplicate, http.StatusOK))
		return
	}

	// Note: pending_marker is GENERATED ALWAYS STORED in workspace_access_request; never include it in INSERT.
	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO workspace_access_request (tenant_id, requester_id, requested_level, status)
		 VALUES (?, ?, ?, 'PENDING')`,
		wsID, p.UserID, lvl,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceAccessRequestDuplicate, http.StatusOK))
		return
	}
	reqID, _ := res.LastInsertId()
	vo, _ := loadAccessRequestVO(ctx, d, reqID)
	result.WriteOK(w, vo)
}

func wsCancelAccessRequest(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireAuth(r)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	wsID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	reqID, bizErr := httpx.PathInt64(r, "requestId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()

	var requesterID int64
	var st string
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT requester_id, status FROM workspace_access_request WHERE id = ? AND tenant_id = ?`,
		reqID, wsID,
	).Scan(&requesterID, &st)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceAccessRequestNotFound, http.StatusOK))
		return
	}
	if requesterID != p.UserID {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceAccessRequestNotRequester, http.StatusForbidden))
		return
	}
	if st != "PENDING" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceAccessRequestNotPending, http.StatusOK))
		return
	}
	_, err = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workspace_access_request SET status = 'CANCELLED', gmt_modified = CURRENT_TIMESTAMP WHERE id = ? AND status = 'PENDING'`,
		reqID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceAccessRequestNotPending, http.StatusOK))
		return
	}
	result.WriteOK[any](w, nil)
}

func loadAccessRequestVO(ctx context.Context, d *app.Deps, reqID int64) (*WorkspaceAccessRequestVO, error) {
	var vo WorkspaceAccessRequestVO
	var reviewerID sql.NullInt64
	var rejectReason sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT ar.id, ar.tenant_id, COALESCE(o.name, ''), ar.requester_id, ar.requested_level, ar.status,
		        ar.reviewer_id, ar.reject_reason, ar.gmt_create, ar.gmt_modified
		 FROM workspace_access_request ar
		 LEFT JOIN org o ON o.id = ar.tenant_id
		 WHERE ar.id = ?`,
		reqID,
	).Scan(&vo.ID, &vo.WorkspaceID, &vo.WorkspaceName, &vo.RequesterID, &vo.RequestedLevel, &vo.Status,
		&reviewerID, &rejectReason, &vo.CreatedAt, &vo.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if reqUser := loadUserSummary(ctx, d, vo.RequesterID); reqUser != nil {
		vo.RequesterName = userDisplayName(ctx, d, vo.RequesterID)
		vo.RequesterEmail = reqUser.Email
	}
	vo.ReviewerID = nullInt64Ptr(reviewerID)
	if reviewerID.Valid {
		nm := userDisplayName(ctx, d, reviewerID.Int64)
		vo.ReviewerName = &nm
	}
	vo.RejectReason = nullStrPtr(rejectReason)
	return &vo, nil
}

func wsCurrent(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "workspace.current")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	vo, loadErr := loadWorkspaceVO(r.Context(), d, p.CurrentWorkspaceID, p)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	result.WriteOK(w, vo)
}

func parseJSONStrings(raw sql.NullString) []string {
	if !raw.Valid || strings.TrimSpace(raw.String) == "" {
		return []string{}
	}
	var arr []string
	if json.Unmarshal([]byte(raw.String), &arr) != nil || arr == nil {
		return []string{}
	}
	return arr
}

func wsCurrentMembership(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "workspace.currentMembership")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID

	var ownerID int64
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT owner_id FROM org WHERE id = ?`, wsID).Scan(&ownerID)

	var accessLvl, idTags, roDomains, roleCode, roleName sql.NullString
	var roleID sql.NullInt64
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT m.access_level, m.role_id, m.identity_tags, wr.code, wr.name, wr.read_only_domains
		 FROM org_member m
		 LEFT JOIN workspace_role wr ON wr.id = m.role_id AND wr.is_deleted = 0
		 WHERE m.tenant_id = ? AND m.user_id = ? AND m.is_deleted = 0 AND m.status = 0 LIMIT 1`,
		wsID, p.UserID,
	).Scan(&accessLvl, &roleID, &idTags, &roleCode, &roleName, &roDomains)

	effLevel := "READ_ONLY"
	if err == nil && accessLvl.Valid {
		effLevel = normalizeWSLevel(accessLvl.String)
	} else if p.IsAdmin {
		effLevel = "ADMIN"
	}
	roList := []string{}
	if !p.IsAdmin && effLevel == "READ_WRITE" {
		roMap := loadMemberReadOnlyDomains(ctx, d, wsID, p.UserID)
		for k := range roMap {
			roList = append(roList, k)
		}
		sort.Strings(roList)
	}
	isOwner := ownerID == p.UserID
	result.WriteOK(w, WorkspaceMembershipVO{
		WorkspaceID:     wsID,
		UserID:          p.UserID,
		AccessLevel:     effLevel,
		RoleID:          nullInt64Ptr(roleID),
		RoleCode:        nullStrPtr(roleCode),
		RoleName:        nullStrPtr(roleName),
		IsOwner:         isOwner,
		IsPlatformAdmin: p.IsAdmin,
		CanManage:       p.IsAdmin || isOwner || effLevel == "ADMIN",
		ReadOnlyDomains: roList,
		IdentityTags:    parseJSONStrings(idTags),
	})
}

func wsListMembers(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "workspace.listMembers")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	var ownerID int64
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT owner_id FROM org WHERE id = ?`, wsID).Scan(&ownerID)

	kw := strings.TrimSpace(r.URL.Query().Get("keyword"))
	q := `SELECT m.user_id, u.username, u.nickname, u.email, u.avatar_url,
	             m.access_level, m.role_id, m.identity_tags, m.joined_at,
	             wr.code, wr.name, wr.read_only_domains
	      FROM org_member m
	      INNER JOIN user u ON u.id = m.user_id AND u.is_deleted = 0
	      LEFT JOIN workspace_role wr ON wr.id = m.role_id AND wr.is_deleted = 0
	      WHERE m.tenant_id = ? AND m.is_deleted = 0 AND m.status = 0`
	args := []any{wsID}
	if kw != "" {
		like := "%" + kw + "%"
		q += ` AND (u.username LIKE ? OR u.nickname LIKE ? OR u.email LIKE ?)`
		args = append(args, like, like, like)
	}
	q += ` ORDER BY CASE WHEN m.user_id = ? THEN 0 ELSE 1 END, m.id ASC`
	args = append(args, ownerID)

	rows, err := d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()

	out := make([]WorkspaceMemberVO, 0)
	for rows.Next() {
		var m WorkspaceMemberVO
		var nick, email, avatar, accessLvl, idTags, joinedAt, rCode, rName, roDom sql.NullString
		var rID sql.NullInt64
		if err := rows.Scan(&m.UserID, &m.Username, &nick, &email, &avatar, &accessLvl, &rID, &idTags, &joinedAt, &rCode, &rName, &roDom); err == nil {
			m.Nickname = nullStrPtr(nick)
			m.Email = nullStrPtr(email)
			m.AvatarURL = nullStrPtr(avatar)
			m.AccessLevel = normalizeWSLevel(accessLvl.String)
			m.RoleID = nullInt64Ptr(rID)
			m.RoleCode = nullStrPtr(rCode)
			m.RoleName = nullStrPtr(rName)
			m.ReadOnlyDomains = parseJSONStrings(roDom)
			m.IdentityTags = parseJSONStrings(idTags)
			m.IsOwner = m.UserID == ownerID
			m.JoinedAt = joinedAt.String
			out = append(out, m)
		}
	}
	result.WriteOK(w, out)
}

func wsSearchCandidates(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "workspace.searchMemberCandidates")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	kw := strings.TrimSpace(r.URL.Query().Get("keyword"))
	limit := httpx.QueryInt(r, "limit", 20)
	if limit < 1 || limit > 100 {
		limit = 20
	}

	q := `SELECT u.id, u.username, u.nickname, u.email, u.avatar_url,
	             EXISTS(SELECT 1 FROM org_member m WHERE m.tenant_id = ? AND m.user_id = u.id AND m.is_deleted = 0 AND m.status = 0) AS is_mem
	      FROM user u
	      WHERE u.is_deleted = 0 AND u.status = 0`
	args := []any{p.CurrentWorkspaceID}
	if kw != "" {
		like := "%" + kw + "%"
		q += ` AND (u.username LIKE ? OR u.nickname LIKE ? OR u.email LIKE ?)`
		args = append(args, like, like, like)
	}
	q += ` ORDER BY u.id ASC LIMIT ?`
	args = append(args, limit)

	rows, err := d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()
	out := make([]MemberCandidateVO, 0)
	for rows.Next() {
		var c MemberCandidateVO
		var nick, email, avatar sql.NullString
		var isMem int
		if err := rows.Scan(&c.UserID, &c.Username, &nick, &email, &avatar, &isMem); err == nil {
			c.Nickname = nullStrPtr(nick)
			c.Email = nullStrPtr(email)
			c.AvatarURL = nullStrPtr(avatar)
			c.AlreadyMember = isMem != 0
			out = append(out, c)
		}
	}
	result.WriteOK(w, out)
}

func resolveRoleAndLevel(ctx context.Context, d *app.Deps, wsID, actorID int64, reqRoleID *int64, reqLevel string) (int64, string, *result.BizError) {
	builtins, err := phase1.EnsureWorkspaceBuiltinRoles(ctx, d, wsID, actorID)
	if err != nil {
		return 0, "", result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	if reqRoleID != nil && *reqRoleID > 0 {
		var lvl string
		err := d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT access_level FROM workspace_role WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
			*reqRoleID, wsID,
		).Scan(&lvl)
		if err != nil {
			return 0, "", result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
		return *reqRoleID, normalizeWSLevel(lvl), nil
	}
	lvl := strings.ToUpper(strings.TrimSpace(reqLevel))
	if lvl == "" {
		lvl = "READ_WRITE"
	}
	if lvl != "ADMIN" && lvl != "READ_WRITE" && lvl != "READ_ONLY" {
		return 0, "", result.FromErrorDef(result.ErrWorkspaceAccessLevelInvalid, http.StatusBadRequest)
	}
	return builtins[lvl], lvl, nil
}

func upsertWorkspaceMember(ctx context.Context, d *app.Deps, wsID, targetUserID, roleID int64, accessLevel string, actorID int64) error {
	var memID int64
	var isDel int
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, is_deleted FROM org_member WHERE tenant_id = ? AND user_id = ? LIMIT 1`,
		wsID, targetUserID,
	).Scan(&memID, &isDel)
	if err != nil {
		_, insErr := d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO org_member (tenant_id, user_id, status, access_level, role_id, identity_tags, creator_id, modifier_id, is_deleted)
			 VALUES (?, ?, 0, ?, ?, '[]', ?, ?, 0)`,
			wsID, targetUserID, accessLevel, roleID, actorID, actorID,
		)
		return insErr
	}
	_, updErr := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE org_member
		 SET status = 0, is_deleted = 0, access_level = ?, role_id = ?, modifier_id = ?, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ?`,
		accessLevel, roleID, actorID, memID,
	)
	return updErr
}

func wsAddMember(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "workspace.addMember")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		UserID      int64  `json:"userId"`
		RoleID      *int64 `json:"roleId"`
		AccessLevel string `json:"accessLevel"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	if req.UserID <= 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	ctx := r.Context()
	var userOk int
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM user WHERE id = ? AND is_deleted = 0 AND status = 0`, req.UserID).Scan(&userOk)
	if userOk == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
		return
	}

	roleID, lvl, rErr := resolveRoleAndLevel(ctx, d, p.CurrentWorkspaceID, p.UserID, req.RoleID, req.AccessLevel)
	if rErr != nil {
		result.WriteError(w, r, rErr)
		return
	}
	if err := upsertWorkspaceMember(ctx, d, p.CurrentWorkspaceID, req.UserID, roleID, lvl, p.UserID); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workspace_access_request SET status = 'APPROVED', reviewer_id = ?, gmt_modified = CURRENT_TIMESTAMP
		 WHERE tenant_id = ? AND requester_id = ? AND status = 'PENDING'`,
		p.UserID, p.CurrentWorkspaceID, req.UserID,
	)
	recordAudit(ctx, d, p.CurrentWorkspaceID, p.UserID, "WORKSPACE_MEMBER", "ADD", "USER", req.UserID, map[string]any{"accessLevel": lvl, "roleId": roleID})
	result.WriteOK[any](w, nil)
}

func wsRemoveMember(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "workspace.removeMember")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	targetUID, bizErr := httpx.PathInt64(r, "userId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID

	var ownerID int64
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT owner_id FROM org WHERE id = ?`, wsID).Scan(&ownerID)
	if targetUID == ownerID {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceOwnerMutationProtected, http.StatusConflict))
		return
	}
	if targetUID == p.UserID && !p.IsAdmin {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceSelfLevelMutationForbidden, http.StatusConflict))
		return
	}

	_, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE org_member SET is_deleted = 1, status = 1, modifier_id = ?, gmt_modified = CURRENT_TIMESTAMP
		 WHERE tenant_id = ? AND user_id = ? AND is_deleted = 0`,
		p.UserID, wsID, targetUID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	recordAudit(ctx, d, wsID, p.UserID, "WORKSPACE_MEMBER", "REMOVE", "USER", targetUID, nil)
	result.WriteOK[any](w, nil)
}

func wsUpdateMemberRole(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "workspace.updateMemberRole")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	targetUID, bizErr := httpx.PathInt64(r, "userId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		RoleID      *int64 `json:"roleId"`
		AccessLevel string `json:"accessLevel"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID

	var ownerID int64
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT owner_id FROM org WHERE id = ?`, wsID).Scan(&ownerID)
	if targetUID == ownerID {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceOwnerMutationProtected, http.StatusConflict))
		return
	}
	if targetUID == p.UserID && !p.IsAdmin {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceSelfLevelMutationForbidden, http.StatusConflict))
		return
	}

	roleID, lvl, rErr := resolveRoleAndLevel(ctx, d, wsID, p.UserID, req.RoleID, req.AccessLevel)
	if rErr != nil {
		result.WriteError(w, r, rErr)
		return
	}
	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE org_member SET access_level = ?, role_id = ?, modifier_id = ?, gmt_modified = CURRENT_TIMESTAMP
		 WHERE tenant_id = ? AND user_id = ? AND is_deleted = 0 AND status = 0`,
		lvl, roleID, p.UserID, wsID, targetUID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
		return
	}
	recordAudit(ctx, d, wsID, p.UserID, "WORKSPACE_MEMBER", "UPDATE_ROLE", "USER", targetUID, map[string]any{"accessLevel": lvl, "roleId": roleID})
	result.WriteOK[any](w, nil)
}

func wsUpdateMemberIdentityTags(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "workspace.updateMemberIdentityTags")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	targetUID, bizErr := httpx.PathInt64(r, "userId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		IdentityTags []string `json:"identityTags"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	cleaned := make([]string, 0, len(req.IdentityTags))
	seen := make(map[string]bool)
	for _, t := range req.IdentityTags {
		s := strings.TrimSpace(t)
		if s == "" {
			continue
		}
		if len([]rune(s)) > 32 || len(cleaned) >= 10 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		if !seen[s] {
			seen[s] = true
			cleaned = append(cleaned, s)
		}
	}
	tagBytes, _ := json.Marshal(cleaned)
	res, err := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE org_member SET identity_tags = ?, modifier_id = ?, gmt_modified = CURRENT_TIMESTAMP
		 WHERE tenant_id = ? AND user_id = ? AND is_deleted = 0 AND status = 0`,
		string(tagBytes), p.UserID, p.CurrentWorkspaceID, targetUID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
		return
	}
	result.WriteOK(w, cleaned)
}

func wsTransferOwner(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "workspace.transferOwner")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		NewOwnerUserID int64 `json:"newOwnerUserId"`
		TargetUserID   int64 `json:"targetUserId"`
		UserID         int64 `json:"userId"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	newOwnerID := req.NewOwnerUserID
	if newOwnerID <= 0 {
		newOwnerID = req.TargetUserID
	}
	if newOwnerID <= 0 {
		newOwnerID = req.UserID
	}
	if newOwnerID <= 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceOwnerTransferInvalid, http.StatusConflict))
		return
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	var curOwnerID int64
	if err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT owner_id FROM org WHERE id = ? AND is_deleted = 0`, wsID).Scan(&curOwnerID); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrOrgNotFoundOrNoPermission, http.StatusOK))
		return
	}
	if !p.IsAdmin && curOwnerID != p.UserID {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceAccessInsufficient, http.StatusForbidden))
		return
	}
	if newOwnerID == curOwnerID {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceOwnerTransferInvalid, http.StatusConflict))
		return
	}

	var isMem int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM org_member WHERE tenant_id = ? AND user_id = ? AND is_deleted = 0 AND status = 0`,
		wsID, newOwnerID,
	).Scan(&isMem)
	if isMem == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceOwnerTransferInvalid, http.StatusConflict))
		return
	}

	err := d.Store.WithTx(ctx, func(txCtx context.Context) error {
		roles, err := phase1.EnsureWorkspaceBuiltinRoles(txCtx, d, wsID, p.UserID)
		if err != nil {
			return err
		}
		if _, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE org SET owner_id = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`,
			newOwnerID, p.UserID, wsID,
		); err != nil {
			return err
		}
		_, err = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE org_member SET access_level = 'ADMIN', role_id = ?, modifier_id = ?, gmt_modified = CURRENT_TIMESTAMP
			 WHERE tenant_id = ? AND user_id = ? AND is_deleted = 0`,
			roles["ADMIN"], p.UserID, wsID, newOwnerID,
		)
		recordAudit(txCtx, d, wsID, p.UserID, "WORKSPACE", "TRANSFER_OWNER", "USER", newOwnerID, map[string]any{"previousOwnerId": curOwnerID})
		return err
	})
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	result.WriteOK[any](w, nil)
}

func wsListAccessRequests(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "workspace.listAccessRequests")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	st := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("status")))
	q := `SELECT id FROM workspace_access_request WHERE tenant_id = ?`
	args := []any{p.CurrentWorkspaceID}
	if st != "" {
		q += ` AND status = ?`
		args = append(args, st)
	}
	q += ` ORDER BY id DESC LIMIT 200`

	rows, err := d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()

	out := make([]WorkspaceAccessRequestVO, 0, len(ids))
	for _, id := range ids {
		if vo, err := loadAccessRequestVO(ctx, d, id); err == nil && vo != nil {
			out = append(out, *vo)
		}
	}
	result.WriteOK(w, out)
}

func wsApproveAccessRequest(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "workspace.approveAccessRequest")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	reqID, bizErr := httpx.PathInt64(r, "requestId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var body struct {
		RoleID      *int64 `json:"roleId"`
		AccessLevel string `json:"accessLevel"`
	}
	_ = httpx.ReadOptionalJSON(r, &body)

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	var requesterID int64
	var reqLevel, status string
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT requester_id, requested_level, status FROM workspace_access_request WHERE id = ? AND tenant_id = ?`,
		reqID, wsID,
	).Scan(&requesterID, &reqLevel, &status)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceAccessRequestNotFound, http.StatusOK))
		return
	}
	if status != "PENDING" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceAccessRequestNotPending, http.StatusOK))
		return
	}

	chosenLevel := body.AccessLevel
	if strings.TrimSpace(chosenLevel) == "" {
		chosenLevel = reqLevel
	}
	roleID, effLevel, rErr := resolveRoleAndLevel(ctx, d, wsID, p.UserID, body.RoleID, chosenLevel)
	if rErr != nil {
		result.WriteError(w, r, rErr)
		return
	}

	txErr := d.Store.WithTx(ctx, func(txCtx context.Context) error {
		res, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE workspace_access_request SET status = 'APPROVED', reviewer_id = ?, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ? AND status = 'PENDING'`,
			p.UserID, reqID,
		)
		if err != nil {
			return err
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			return fmt.Errorf("not pending")
		}
		return upsertWorkspaceMember(txCtx, d, wsID, requesterID, roleID, effLevel, p.UserID)
	})
	if txErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceAccessRequestNotPending, http.StatusOK))
		return
	}
	vo, _ := loadAccessRequestVO(ctx, d, reqID)
	result.WriteOK(w, vo)
}

func wsRejectAccessRequest(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "workspace.rejectAccessRequest")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	reqID, bizErr := httpx.PathInt64(r, "requestId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var body struct {
		Reason       *string `json:"reason"`
		RejectReason *string `json:"rejectReason"`
	}
	_ = httpx.ReadOptionalJSON(r, &body)
	reason := trimPtr(body.RejectReason)
	if reason == nil {
		reason = trimPtr(body.Reason)
	}

	ctx := r.Context()
	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workspace_access_request SET status = 'REJECTED', reviewer_id = ?, reject_reason = ?, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND status = 'PENDING'`,
		p.UserID, reason, reqID, p.CurrentWorkspaceID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		var exists int
		_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM workspace_access_request WHERE id = ? AND tenant_id = ?`, reqID, p.CurrentWorkspaceID).Scan(&exists)
		if exists == 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceAccessRequestNotFound, http.StatusOK))
		} else {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceAccessRequestNotPending, http.StatusOK))
		}
		return
	}
	vo, _ := loadAccessRequestVO(ctx, d, reqID)
	result.WriteOK(w, vo)
}

// --- WorkspaceRoleController ---

func validateReadOnlyDomains(raw []string) ([]string, *result.BizError) {
	cleaned := make([]string, 0, len(raw))
	seen := make(map[string]bool)
	for _, item := range raw {
		u := strings.ToUpper(strings.TrimSpace(item))
		if u == "" {
			continue
		}
		if !allWorkspaceDomains[u] {
			return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
		if !seen[u] {
			seen[u] = true
			cleaned = append(cleaned, u)
		}
	}
	sort.Strings(cleaned)
	return cleaned, nil
}

func wsRoleList(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "workspaceRole.list")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	_, _ = phase1.EnsureWorkspaceBuiltinRoles(ctx, d, wsID, p.UserID)

	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT wr.id, wr.code, wr.name, wr.access_level, wr.read_only_domains, wr.version,
		        (SELECT COUNT(1) FROM org_member m WHERE m.tenant_id = wr.tenant_id AND m.role_id = wr.id AND m.is_deleted = 0 AND m.status = 0) AS cnt
		 FROM workspace_role wr
		 WHERE wr.tenant_id = ? AND wr.is_deleted = 0
		 ORDER BY CASE WHEN wr.code IS NOT NULL THEN 0 ELSE 1 END, wr.id ASC`,
		wsID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()

	out := make([]WorkspaceRoleVO, 0)
	for rows.Next() {
		var vo WorkspaceRoleVO
		var code, roDom sql.NullString
		if err := rows.Scan(&vo.ID, &code, &vo.Name, &vo.AccessLevel, &roDom, &vo.Version, &vo.MemberCount); err == nil {
			vo.Code = nullStrPtr(code)
			vo.Builtin = code.Valid && code.String != ""
			vo.ReadOnlyDomains = parseJSONStrings(roDom)
			out = append(out, vo)
		}
	}
	result.WriteOK(w, out)
}

func wsRoleCreate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "workspaceRole.create")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Name            string   `json:"name"`
		ReadOnlyDomains []string `json:"readOnlyDomains"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > 64 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	roDomains, dErr := validateReadOnlyDomains(req.ReadOnlyDomains)
	if dErr != nil {
		result.WriteError(w, r, dErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	_, _ = phase1.EnsureWorkspaceBuiltinRoles(ctx, d, wsID, p.UserID)

	nameKey := strings.ToLower(name)
	var dup int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM workspace_role WHERE tenant_id = ? AND is_deleted = 0 AND (LOWER(name) = ? OR LOWER(active_name_key) = ?)`,
		wsID, nameKey, nameKey,
	).Scan(&dup)
	if dup > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}

	roBytes, _ := json.Marshal(roDomains)
	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO workspace_role (tenant_id, code, name, active_name_key, access_level, read_only_domains, version, creator_id, modifier_id, is_deleted)
		 VALUES (?, NULL, ?, ?, 'READ_WRITE', ?, 0, ?, ?, 0)`,
		wsID, name, nameKey, string(roBytes), p.UserID, p.UserID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}
	id, _ := res.LastInsertId()
	result.WriteOK(w, WorkspaceRoleVO{
		ID:              id,
		Code:            nil,
		Name:            name,
		AccessLevel:     "READ_WRITE",
		Builtin:         false,
		ReadOnlyDomains: roDomains,
		MemberCount:     0,
		Version:         0,
	})
}

func wsRoleUpdate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "workspaceRole.update")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	roleID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Name            string   `json:"name"`
		ReadOnlyDomains []string `json:"readOnlyDomains"`
		Version         *int     `json:"version"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > 64 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	roDomains, dErr := validateReadOnlyDomains(req.ReadOnlyDomains)
	if dErr != nil {
		result.WriteError(w, r, dErr)
		return
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	var code sql.NullString
	var curVer int
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT code, version FROM workspace_role WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		roleID, wsID,
	).Scan(&code, &curVer)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
		return
	}
	if code.Valid && code.String != "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	if req.Version != nil && *req.Version != curVer {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}

	nameKey := strings.ToLower(name)
	var dup int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM workspace_role WHERE tenant_id = ? AND is_deleted = 0 AND id <> ? AND (LOWER(name) = ? OR LOWER(active_name_key) = ?)`,
		wsID, roleID, nameKey, nameKey,
	).Scan(&dup)
	if dup > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}

	roBytes, _ := json.Marshal(roDomains)
	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workspace_role
		 SET name = ?, active_name_key = ?, read_only_domains = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND version = ? AND is_deleted = 0`,
		name, nameKey, string(roBytes), p.UserID, roleID, wsID, curVer,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}
	var cnt int64
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM org_member WHERE tenant_id = ? AND role_id = ? AND is_deleted = 0 AND status = 0`, wsID, roleID).Scan(&cnt)
	result.WriteOK(w, WorkspaceRoleVO{
		ID:              roleID,
		Name:            name,
		AccessLevel:     "READ_WRITE",
		Builtin:         false,
		ReadOnlyDomains: roDomains,
		MemberCount:     cnt,
		Version:         curVer + 1,
	})
}

func wsRoleDelete(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "workspaceRole.delete")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	roleID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	var code sql.NullString
	var curVer int
	if err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT code, version FROM workspace_role WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		roleID, wsID,
	).Scan(&code, &curVer); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
		return
	}
	if code.Valid && code.String != "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	if vStr := strings.TrimSpace(r.URL.Query().Get("version")); vStr != "" {
		if qVer := httpx.QueryInt(r, "version", -1); qVer >= 0 && qVer != curVer {
			result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
			return
		}
	}
	var inUse int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM org_member WHERE tenant_id = ? AND role_id = ? AND is_deleted = 0 AND status = 0`,
		wsID, roleID,
	).Scan(&inUse)
	if inUse > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}
	_, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workspace_role SET is_deleted = 1, active_name_key = NULL, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		p.UserID, roleID, wsID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	result.WriteOK[any](w, nil)
}

// --- WorkspaceGuideController ---

func loadWorkspaceGuide(ctx context.Context, d *app.Deps, wsID, userID int64) (*WorkspaceGuideVO, error) {
	var vo WorkspaceGuideVO
	var convID sql.NullInt64
	var clientMsgID sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT workspace_id, user_id, status, stage, substep, conversation_id, client_message_id, version
		 FROM workspace_guide_progress
		 WHERE workspace_id = ? AND user_id = ? LIMIT 1`,
		wsID, userID,
	).Scan(&vo.WorkspaceID, &vo.UserID, &vo.Status, &vo.Stage, &vo.Substep, &convID, &clientMsgID, &vo.Version)
	if err != nil {
		return nil, err
	}
	vo.Eligible = true
	vo.ConversationID = nullInt64Ptr(convID)
	vo.ClientMessageID = nullStrPtr(clientMsgID)
	return &vo, nil
}

func wsGuideGet(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "workspaceGuide.get")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	vo, err := loadWorkspaceGuide(r.Context(), d, p.CurrentWorkspaceID, p.UserID)
	if err != nil {
		result.WriteOK(w, WorkspaceGuideVO{
			WorkspaceID: p.CurrentWorkspaceID,
			UserID:      p.UserID,
			Eligible:    false,
			Status:      "SKIPPED",
			Stage:       1,
			Substep:     0,
			Version:     0,
		})
		return
	}
	result.WriteOK(w, vo)
}

func wsGuideAdvance(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "workspaceGuide.advance")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	cur, err := loadWorkspaceGuide(ctx, d, p.CurrentWorkspaceID, p.UserID)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceGuideNotEligible, http.StatusOK))
		return
	}

	var req struct {
		Status          string  `json:"status"`
		Stage           int     `json:"stage"`
		Substep         int     `json:"substep"`
		ConversationID  *int64  `json:"conversationId"`
		ClientMessageID *string `json:"clientMessageId"`
		Version         *int    `json:"version"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	if req.Version != nil && *req.Version != cur.Version {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceGuideVersionConflict, http.StatusOK))
		return
	}
	if cur.Status == "COMPLETED" || cur.Status == "SKIPPED" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceGuideStateInvalid, http.StatusOK))
		return
	}
	if req.Stage < 1 || req.Stage > 4 || req.Substep < 0 || req.Substep > 5 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceGuideStateInvalid, http.StatusOK))
		return
	}
	// Forward-only progression: stage can advance by at most +1; within same stage substep cannot move backwards.
	if req.Stage < cur.Stage || req.Stage > cur.Stage+1 || (req.Stage == cur.Stage && req.Substep < cur.Substep) {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceGuideStateInvalid, http.StatusOK))
		return
	}
	nextStatus := strings.ToUpper(strings.TrimSpace(req.Status))
	if nextStatus == "" {
		nextStatus = "IN_PROGRESS"
	}
	if nextStatus != "IN_PROGRESS" && nextStatus != "COMPLETED" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceGuideStateInvalid, http.StatusOK))
		return
	}
	if nextStatus == "COMPLETED" && req.Stage != 4 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceGuideStateInvalid, http.StatusOK))
		return
	}

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workspace_guide_progress
		 SET status = ?, stage = ?, substep = ?,
		     conversation_id = COALESCE(?, conversation_id),
		     client_message_id = COALESCE(?, client_message_id),
		     modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE workspace_id = ? AND user_id = ? AND version = ?`,
		nextStatus, req.Stage, req.Substep, req.ConversationID, trimPtr(req.ClientMessageID),
		p.UserID, p.CurrentWorkspaceID, p.UserID, cur.Version,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceGuideVersionConflict, http.StatusOK))
		return
	}
	updated, _ := loadWorkspaceGuide(ctx, d, p.CurrentWorkspaceID, p.UserID)
	result.WriteOK(w, updated)
}

func wsGuideSkip(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "workspaceGuide.skip")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	cur, err := loadWorkspaceGuide(ctx, d, p.CurrentWorkspaceID, p.UserID)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceGuideNotEligible, http.StatusOK))
		return
	}
	var req struct {
		Version *int `json:"version"`
	}
	_ = httpx.ReadOptionalJSON(r, &req)
	if req.Version != nil && *req.Version != cur.Version {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceGuideVersionConflict, http.StatusOK))
		return
	}
	if cur.Status == "COMPLETED" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceGuideStateInvalid, http.StatusOK))
		return
	}
	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workspace_guide_progress
		 SET status = 'SKIPPED', modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE workspace_id = ? AND user_id = ? AND version = ?`,
		p.UserID, p.CurrentWorkspaceID, p.UserID, cur.Version,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrWorkspaceGuideVersionConflict, http.StatusOK))
		return
	}
	updated, _ := loadWorkspaceGuide(ctx, d, p.CurrentWorkspaceID, p.UserID)
	result.WriteOK(w, updated)
}
