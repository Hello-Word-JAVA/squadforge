package phase6

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const (
	cliUploadTokenPrefix     = "awupload_"
	cliDownloadTokenPrefix   = "awdownload_"
	shareTokenPrefix         = "awshare_"
	cliUploadPurpose         = "workitem-requirement-upload"
	cliUploadTurnPurpose     = "conversation-turn-workitem-upload"
	cliDownloadPurpose       = "workitem-requirement-download"
	cliDownloadTurnPurpose   = "conversation-turn-workitem-download"
	cliTokenTTLSeconds       = int64(1800)
	cliUploadEnvName         = "AUTOWONDER_UPLOAD_TOKEN"
	cliDownloadEnvName       = "AUTOWONDER_DOWNLOAD_TOKEN"
)

type cliTokenKVRecord struct {
	UserID      int64  `json:"userId"`
	WorkspaceID int64  `json:"workspaceId"`
	WorkitemID  *int64 `json:"workitemId,omitempty"`
	Purpose     string `json:"purpose"`
}

func (e *Engine) registerWorkitemAndProjectMcpTools() {
	// Group 1: Projects, Users & Workspace Members (4 tools)
	e.addTool("autowonder.list_projects", accessReadOnly, false, "",
		"List the AutoWonder workspaces you can access, with your access level in each. Call this first to discover the workspaceId required by workspace-scoped tools.",
		objSchema(nil),
		e.toolListProjects)

	e.addTool("autowonder.get_current_user", accessReadOnly, false, "",
		"Get the personal profile of the credential owner: userId, username, nickname, email, phone and whether that user may create a workspace.",
		objSchema(nil),
		e.toolGetCurrentUser)

	e.addTool("autowonder.get_workspace_membership", accessReadOnly, true, "WORKSPACE_MEMBERS",
		"Get the credential owner's membership in the given workspace: effective access level, role, owner flag, identity tags, join time and read-only restricted domains.",
		objSchema(nil),
		e.toolGetWorkspaceMembership)

	e.addTool("autowonder.list_workspace_members", accessReadOnly, true, "WORKSPACE_MEMBERS",
		"List the human members of the given workspace with their access level, role and joined time.",
		objSchema(nil,
			pStr("keyword", "Optional. Only return members whose username, nickname or email contains this text."),
			pInt("userId", "Optional. Return only this workspace member."),
			pInt("page", "Optional. Page number, 1-based; defaults to 1."),
			pInt("size", "Optional. Page size between 1-100; defaults to 20."),
		),
		e.toolListWorkspaceMembers)

	// Group 2: Workitems, Comments, Tags, Watchers, Timeline, Participants, Delivery Progress, Task Data, External Operation, Clarification (22 tools)
	e.addTool("autowonder.create_workitem", accessReadWrite, true, "WORKITEM",
		"Create an AutoWonder workitem in the given workspace (workType: REQ, BUG, or TASK). Optionally assign to HUMAN or AGENT.",
		objSchema([]string{"workType", "title"},
			pEnum("workType", []string{"REQ", "BUG", "TASK"}, "Required. Workitem type: REQ, BUG, or TASK."),
			pStr("title", "Required. Concise workitem title."),
			pStr("contentMd", "Optional. Detailed Markdown requirement or defect description."),
			pInt("priority", "Optional. Priority 0 (P0) to 3 (P3); defaults to 2."),
			pEnum("assigneeType", []string{"HUMAN", "AGENT"}, "Optional. Assignee type; defaults to HUMAN (creator)."),
			pInt("assigneeRef", "Optional. User id or digital worker agent id."),
			pInt("sdlcId", "Optional. Explicit SDLC flow id when assigning to an AGENT."),
			pInt("squadId", "Optional. Squad id when assigning to an AGENT."),
			pStr("scheduledStartAt", "Optional. ISO-8601 UTC deferred scheduling timestamp."),
		),
		e.toolCreateWorkitem)

	e.addTool("autowonder.list_workitems", accessReadOnly, true, "WORKITEM",
		"List AutoWonder workitems in the given workspace with optional filtering by type, status, assignee, keyword, tag, mineScope, and squad.",
		objSchema(nil,
			pEnum("mineScope", []string{"CREATED", "ASSIGNED", "WATCHED", "COMMENTED"}, "Optional. Filter relative to current user."),
			pStr("keyword", "Optional. Fuzzy search on workitem title or id."),
			pEnum("workType", []string{"REQ", "BUG", "TASK"}, "Optional. Filter by workitem type."),
			pInt("statusNodeId", "Optional. Filter by status node id."),
			pStr("statusCategory", "Optional. Filter by status category (NEW, IN_PROGRESS, DONE)."),
			pEnum("assigneeType", []string{"HUMAN", "AGENT"}, "Optional. Filter by assignee type."),
			pInt("assigneeRef", "Optional. Filter by assignee id."),
			pBool("pendingDecisionOnly", "Optional. Only return workitems awaiting human decision."),
			pStr("tag", "Optional. Filter by workitem tag."),
			pArr("squadIds", "integer", "Optional. Filter by squad ids."),
			pBool("unassignedSquad", "Optional. Only return workitems without squad affiliation."),
			pInt("page", "Optional. 1-based page number; defaults to 1."),
			pInt("size", "Optional. Page size; defaults to 20."),
		),
		e.toolListWorkitems)

	e.addTool("autowonder.get_workitem", accessReadOnly, true, "WORKITEM",
		"Read full details of one AutoWonder workitem by id.",
		objSchema([]string{"id"}, pInt("id", "Required. Workitem id.")),
		e.toolGetWorkitem)

	e.addTool("autowonder.get_workitem_metadata", accessReadOnly, true, "WORKITEM",
		"Batch read compact status, assignee, version, and external collaboration metadata for multiple workitem ids.",
		objSchema([]string{"ids"}, pArr("ids", "integer", "Required. Workitem ids to inspect.")),
		e.toolGetWorkitemMetadata)

	e.addTool("autowonder.external_operation", accessReadWrite, true, "WORKITEM",
		"Coordinate idempotent external side-effect claims and receipts for a workitem delivery.",
		objSchema([]string{"action"},
			pEnum("action", []string{"CLAIM", "RECORD_RECEIPT", "GET", "LIST"}, "Required. External operation action."),
			pInt("workitemId", "Optional. Target workitem id."),
			pStr("operationKey", "Optional. Idempotent operation key within the workitem."),
			pStr("kind", "Optional. External operation kind, e.g. GIT_PUSH, PR_CREATE, DEPLOY."),
			pStr("requestSha256", "Optional. SHA-256 digest of canonical external request payload."),
			pStr("claimToken", "Optional. Claim token returned by CLAIM."),
			pEnum("status", []string{"CLAIMED", "SUCCEEDED", "FAILED", "ABANDONED"}, "Optional. Receipt status."),
			pStr("receiptRef", "Optional. External receipt reference."),
			pInt("expectedVersion", "Optional. Optimistic lock version."),
			pStr("evidenceRef", "Optional. Readback verification reference."),
		),
		e.toolExternalOperation)

	e.addTool("autowonder.update_workitem", accessReadWrite, true, "WORKITEM",
		"Update the title and/or Markdown description of an AutoWonder workitem.",
		objSchema([]string{"id"},
			pInt("id", "Required. Workitem id."),
			pStr("title", "Optional. Updated workitem title."),
			pStr("contentMd", "Optional. Updated Markdown content."),
		),
		e.toolUpdateWorkitem)

	e.addTool("autowonder.list_task_data", accessAdmin, true, "WORKITEM",
		"List structured task-data records in a workspace namespace with cursor pagination.",
		objSchema([]string{"namespace"},
			pStr("namespace", "Required. Task data namespace."),
			pInt("afterId", "Optional. Exclusive lower-bound record id cursor."),
			pInt("limit", "Optional. Maximum records to return (1-100; default 50)."),
		),
		e.toolListTaskData)

	e.addTool("autowonder.put_task_data", accessAdmin, true, "WORKITEM",
		"Create or update a structured task-data record in a workspace namespace using optimistic locking.",
		objSchema([]string{"namespace", "key", "ownerWorkitemId", "value", "expectedVersion"},
			pStr("namespace", "Required. Task data namespace."),
			pStr("key", "Required. Record key within the namespace."),
			pInt("ownerWorkitemId", "Required. Owning workitem id."),
			pAny("value", "Required. JSON-serializable record value."),
			pInt("expectedVersion", "Required. 0 to create a new record, or current version to update."),
		),
		e.toolPutTaskData)

	e.addTool("autowonder.update_workitem_tags", accessReadWrite, true, "WORKITEM",
		"Add, remove, or replace tags on an AutoWonder workitem.",
		objSchema([]string{"id", "action", "tags"},
			pInt("id", "Required. Workitem id."),
			pEnum("action", []string{"ADD", "REMOVE", "SET"}, "Required. Tag mutation action."),
			pArr("tags", "string", "Required. Tag strings to add, remove, or set."),
		),
		e.toolUpdateWorkitemTags)

	e.addTool("autowonder.delete_workitem", accessReadWrite, true, "WORKITEM",
		"Move an AutoWonder workitem to the recycle bin (soft delete).",
		objSchema([]string{"id"}, pInt("id", "Required. Workitem id.")),
		e.toolDeleteWorkitem)

	e.addTool("autowonder.assign_workitem", accessReadWrite, true, "WORKITEM",
		"Assign an AutoWonder workitem to a HUMAN user or an online AGENT digital worker (triggering dispatch scheduling).",
		objSchema([]string{"id", "assigneeType"},
			pInt("id", "Required. Workitem id."),
			pEnum("assigneeType", []string{"HUMAN", "AGENT"}, "Required. Assignee type."),
			pInt("assigneeRef", "Optional. Target user id or digital worker agent id."),
			pInt("sdlcId", "Optional. Explicit SDLC flow id."),
			pInt("squadId", "Optional. Squad id context."),
			pStr("scheduledStartAt", "Optional. ISO-8601 UTC deferred start time."),
		),
		e.toolAssignWorkitem)

	e.addTool("autowonder.add_workitem_comment", accessReadWrite, true, "WORKITEM_COMMENT",
		"Post a Markdown comment on an AutoWonder workitem, optionally mentioning agents or human members.",
		objSchema([]string{"id", "contentMd"},
			pInt("id", "Required. Workitem id."),
			pStr("contentMd", "Required. Markdown comment content."),
			pArr("targetAgentIds", "integer", "Optional. Mentioned digital worker ids."),
			pArr("targetHumanIds", "integer", "Optional. Mentioned human user ids."),
		),
		e.toolAddWorkitemComment)

	e.addTool("autowonder.list_workitem_comments", accessReadOnly, true, "WORKITEM_COMMENT",
		"List comments on a workitem or scheduled task run, with optional bounded snapshot pagination.",
		objSchema([]string{"id"},
			pInt("id", "Required. Workitem id (or run id when sourceType=SCHEDULED_TASK_RUN)."),
			pInt("limit", "Optional. Bounded page size (1-10)."),
			pInt("beforeId", "Optional. Exclusive upper comment id cursor."),
			pInt("snapshotMaxId", "Optional. Fixed snapshot upper comment id."),
			pEnum("sourceType", []string{"WORKITEM", "SCHEDULED_TASK_RUN"}, "Optional. Comment owner source type; defaults to WORKITEM."),
		),
		e.toolListWorkitemComments)

	e.addTool("autowonder.start_workitem_clarification", accessReadWrite, true, "WORKITEM_CLARIFICATION",
		"Start or resume a clarification conversation on a workitem with a digital worker and optionally submit an initial message.",
		objSchema([]string{"id", "agentId"},
			pInt("id", "Required. Workitem id."),
			pInt("agentId", "Required. Target digital worker id."),
			pStr("content", "Optional. Initial clarification message to send."),
			pStr("clientMessageId", "Optional. Idempotency client message id."),
			pArr("attachmentIds", "integer", "Optional. Pre-uploaded clarification attachment ids."),
		),
		e.toolStartWorkitemClarification)

	e.addTool("autowonder.transition_workitem", accessReadWrite, true, "WORKITEM",
		"Transition an AutoWonder workitem to a new status node.",
		objSchema([]string{"id", "toNodeId"},
			pInt("id", "Required. Workitem id."),
			pInt("toNodeId", "Required. Target status node id."),
		),
		e.toolTransitionWorkitem)

	e.addTool("autowonder.pause_workitem", accessReadWrite, true, "WORKITEM",
		"Pause active execution on an AutoWonder workitem and transition it to the specified status node.",
		objSchema([]string{"id", "toNodeId"},
			pInt("id", "Required. Workitem id."),
			pInt("toNodeId", "Required. Target paused status node id."),
		),
		e.toolPauseWorkitem)

	e.addTool("autowonder.resume_workitem", accessReadWrite, true, "WORKITEM",
		"Resume execution on a paused AutoWonder workitem and transition it to the specified status node.",
		objSchema([]string{"id", "toNodeId"},
			pInt("id", "Required. Workitem id."),
			pInt("toNodeId", "Required. Target active status node id."),
		),
		e.toolResumeWorkitem)

	e.addTool("autowonder.watch_workitem", accessReadOnly, true, "WORKITEM",
		"Follow or unfollow one AutoWonder workitem as the authenticated user.",
		objSchema([]string{"id", "action"},
			pInt("id", "Required. Workitem id."),
			pEnum("action", []string{"watch", "unwatch"}, "Required. watch or unwatch."),
		),
		e.toolWatchWorkitem)

	e.addTool("autowonder.list_workitem_watchers", accessReadOnly, true, "WORKITEM",
		"List the effective workspace-member watchers of one AutoWonder workitem.",
		objSchema([]string{"id"}, pInt("id", "Required. Workitem id.")),
		e.toolListWorkitemWatchers)

	e.addTool("autowonder.get_workitem_timeline", accessReadOnly, true, "WORKITEM",
		"Read the unified timeline of one AutoWonder workitem (events, comments, clarification turns, and dispatches).",
		objSchema([]string{"id"}, pInt("id", "Required. Workitem id.")),
		e.toolGetWorkitemTimeline)

	e.addTool("autowonder.get_workitem_participants", accessReadOnly, true, "WORKITEM",
		"List human and digital worker participants of one AutoWonder workitem with roles and online presence.",
		objSchema([]string{"id"}, pInt("id", "Required. Workitem id.")),
		e.toolGetWorkitemParticipants)

	e.addTool("autowonder.get_workitem_delivery_progress", accessReadOnly, true, "WORKITEM",
		"Read delivery progress for one AutoWonder workitem: executions, SDLC steps, agent progress, duration, usage, and closure state.",
		objSchema([]string{"id"}, pInt("id", "Required. Workitem id.")),
		e.toolGetWorkitemDeliveryProgress)

	// Group 3: Workitem Documents, CLI Upload/Download Tokens & Artifact Exposure (6 tools)
	e.addTool("autowonder.upload_workitem_document", accessReadWrite, true, "ARTIFACT",
		"Upload a requirement or design document to an AutoWonder workitem or scheduled task.",
		objSchema([]string{"id", "filename"},
			pInt("id", "Required. Workitem id (or scheduled task id when sourceType=SCHEDULED_TASK)."),
			pEnum("sourceType", []string{"WORKITEM", "SCHEDULED_TASK"}, "Optional. Owner source type; defaults to WORKITEM."),
			pStr("filename", "Required. Document filename."),
			pStr("contentMd", "Optional. UTF-8 Markdown/text content."),
			pStr("contentBase64", "Optional. Base64-encoded document bytes."),
			pStr("sourcePath", "Optional. Original relative path metadata."),
		),
		e.toolUploadWorkitemDocument)

	e.addTool("autowonder.workitem_cli_upload_token", accessReadWrite, true, "ARTIFACT",
		"Mint a short-lived 30-minute awupload_ token and ready-to-run CLI commands for uploading workitem attachments.",
		objSchema([]string{"id"}, pInt("id", "Required. Workitem id.")),
		e.toolWorkitemCliUploadToken)

	e.addTool("autowonder.workitem_cli_download_token", accessReadOnly, true, "ARTIFACT",
		"Mint a short-lived 30-minute awdownload_ token and ready-to-run CLI commands for downloading workitem documents.",
		objSchema([]string{"id"}, pInt("id", "Required. Workitem id.")),
		e.toolWorkitemCliDownloadToken)

	e.addTool("autowonder.list_workitem_documents", accessReadOnly, true, "ARTIFACT",
		"List uploaded requirement and design documents attached to a workitem or scheduled task.",
		objSchema([]string{"id"},
			pInt("id", "Required. Workitem id (or scheduled task id when sourceType=SCHEDULED_TASK)."),
			pEnum("sourceType", []string{"WORKITEM", "SCHEDULED_TASK"}, "Optional. Owner source type; defaults to WORKITEM."),
		),
		e.toolListWorkitemDocuments)

	e.addTool("autowonder.delete_workitem_document", accessReadWrite, true, "ARTIFACT",
		"Delete an uploaded requirement or design document from a workitem or scheduled task.",
		objSchema([]string{"id", "artifactId"},
			pInt("id", "Required. Workitem id (or scheduled task id when sourceType=SCHEDULED_TASK)."),
			pEnum("sourceType", []string{"WORKITEM", "SCHEDULED_TASK"}, "Optional. Owner source type; defaults to WORKITEM."),
			pInt("artifactId", "Required. Document artifact id."),
		),
		e.toolDeleteWorkitemDocument)

	e.addTool("autowonder.expose_workitem_artifact", accessReadWrite, true, "ARTIFACT",
		"Expose a workitem deliverable artifact on a stable read-only share URL.",
		objSchema([]string{"id"},
			pInt("id", "Required. Workitem id."),
			pInt("artifactId", "Optional. Existing artifact id to expose."),
			pStr("name", "Optional. Logical artifact path when reserving by sha256."),
			pStr("sha256", "Optional. Expected SHA-256 content hash."),
			pInt("dispatchId", "Optional. Producing dispatch id."),
		),
		e.toolExposeWorkitemArtifact)
}

// --- Group 1 Implementations ---

func (e *Engine) toolListProjects(ctx context.Context, ec *mcpExecCtx, _ map[string]any) (any, *result.BizError) {
	all := e.loadUserWorkspaces(ctx, ec.UserID)
	if !ec.HasWorkspace {
		if all == nil {
			return []wsSummary{}, nil
		}
		return all, nil
	}
	for _, w := range all {
		if w.ID == ec.WorkspaceID {
			w.AccessLevel = ec.AccessLevel
			return []wsSummary{w}, nil
		}
	}
	return []wsSummary{}, nil
}

func (e *Engine) toolGetCurrentUser(ctx context.Context, ec *mcpExecCtx, _ map[string]any) (any, *result.BizError) {
	var id int64
	var username string
	var email, nickname, phone, avatar sql.NullString
	var isAdmin, wsCreateGranted int
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, username, email, nickname, phone, avatar_url, is_admin, COALESCE(workspace_creation_granted, 0)
		 FROM user WHERE id = ? AND is_deleted = 0 LIMIT 1`,
		ec.UserID,
	).Scan(&id, &username, &email, &nickname, &phone, &avatar, &isAdmin, &wsCreateGranted)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	canCreateWS := isAdmin == 1 || wsCreateGranted == 1
	if !canCreateWS {
		var allowDefault int
		if err := e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COALESCE(allow_user_workspace_creation, 1) FROM platform_feature_switch WHERE id = 1`).Scan(&allowDefault); err == nil {
			canCreateWS = allowDefault == 1
		} else {
			canCreateWS = true
		}
	}
	out := map[string]any{
		"userId":             id,
		"id":                 id,
		"username":           username,
		"nickname":           nullStrPtr(nickname),
		"email":              nullStrPtr(email),
		"phone":              nullStrPtr(phone),
		"avatarUrl":          nullStrPtr(avatar),
		"isAdmin":            isAdmin == 1,
		"canCreateWorkspace": canCreateWS,
	}
	if ec.HasWorkspace {
		out["workspaceId"] = ec.WorkspaceID
		out["accessLevel"] = ec.AccessLevel
	}
	return out, nil
}

func (e *Engine) toolGetWorkspaceMembership(ctx context.Context, ec *mcpExecCtx, _ map[string]any) (any, *result.BizError) {
	var ownerID sql.NullInt64
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT owner_id FROM org WHERE id = ?`, ec.WorkspaceID).Scan(&ownerID)

	var accessLvl, roleCode, roleName, identityTags, joinedAt sql.NullString
	var roleID sql.NullInt64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT m.access_level, m.role_id, r.code, r.name, m.identity_tags, m.joined_at
		 FROM org_member m
		 LEFT JOIN workspace_role r ON r.id = m.role_id AND r.is_deleted = 0
		 WHERE m.tenant_id = ? AND m.user_id = ? AND m.status = 0 AND m.is_deleted = 0
		 LIMIT 1`,
		ec.WorkspaceID, ec.UserID,
	).Scan(&accessLvl, &roleID, &roleCode, &roleName, &identityTags, &joinedAt)
	if err != nil {
		// Platform admin fallback
		return map[string]any{
			"workspaceId":     ec.WorkspaceID,
			"userId":          ec.UserID,
			"accessLevel":     ec.AccessLevel,
			"owner":           ownerID.Valid && ownerID.Int64 == ec.UserID,
			"roleId":          nil,
			"roleCode":        "ADMIN",
			"roleName":        "Administrator",
			"identityTags":    []string{},
			"readOnlyDomains": []string{},
			"joinedAt":        nil,
		}, nil
	}
	tags := []string{}
	if identityTags.Valid && strings.TrimSpace(identityTags.String) != "" {
		_ = json.Unmarshal([]byte(identityTags.String), &tags)
	}
	roMap := loadMemberReadOnlyDomains(ctx, e.d, ec.WorkspaceID, ec.UserID)
	roList := make([]string, 0, len(roMap))
	for k := range roMap {
		roList = append(roList, k)
	}
	return map[string]any{
		"workspaceId":     ec.WorkspaceID,
		"userId":          ec.UserID,
		"accessLevel":     normalizeAccessLevel(accessLvl.String),
		"owner":           ownerID.Valid && ownerID.Int64 == ec.UserID,
		"roleId":          nullInt64Ptr(roleID),
		"roleCode":        nullStrPtr(roleCode),
		"roleName":        nullStrPtr(roleName),
		"identityTags":    tags,
		"readOnlyDomains": roList,
		"joinedAt":        formatNullTimePtr(joinedAt),
	}, nil
}

func (e *Engine) toolListWorkspaceMembers(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	kw := strings.TrimSpace(argStr(args, "keyword"))
	filterUID, be := optInt64(args, "userId")
	if be != nil {
		return nil, be
	}
	page := optInt(args, "page", 1)
	if page < 1 {
		page = 1
	}
	size := optInt(args, "size", 20)
	if size < 1 {
		size = 20
	}
	if size > 100 {
		size = 100
	}

	where := `WHERE m.tenant_id = ? AND m.status = 0 AND m.is_deleted = 0 AND u.is_deleted = 0`
	qArgs := []any{ec.WorkspaceID}
	if filterUID != nil {
		where += ` AND m.user_id = ?`
		qArgs = append(qArgs, *filterUID)
	}
	if kw != "" {
		like := "%" + kw + "%"
		where += ` AND (u.username LIKE ? OR COALESCE(u.nickname, '') LIKE ? OR COALESCE(u.email, '') LIKE ?)`
		qArgs = append(qArgs, like, like, like)
	}

	var total int
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM org_member m JOIN user u ON u.id = m.user_id `+where,
		qArgs...,
	).Scan(&total)

	pageArgs := append(append([]any{}, qArgs...), size, (page-1)*size)
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT m.user_id, u.username, u.nickname, u.email, m.access_level, r.code, r.name, m.joined_at
		 FROM org_member m
		 JOIN user u ON u.id = m.user_id
		 LEFT JOIN workspace_role r ON r.id = m.role_id AND r.is_deleted = 0
		 `+where+`
		 ORDER BY m.id ASC LIMIT ? OFFSET ?`,
		pageArgs...,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	defer rows.Close()
	items := make([]map[string]any, 0)
	for rows.Next() {
		var uid int64
		var uname string
		var nick, email, lvl, rCode, rName, joined sql.NullString
		if err := rows.Scan(&uid, &uname, &nick, &email, &lvl, &rCode, &rName, &joined); err != nil {
			continue
		}
		items = append(items, map[string]any{
			"userId":      uid,
			"username":    uname,
			"nickname":    nullStrPtr(nick),
			"email":       nullStrPtr(email),
			"accessLevel": normalizeAccessLevel(lvl.String),
			"roleCode":    nullStrPtr(rCode),
			"roleName":    nullStrPtr(rName),
			"joinedAt":    formatNullTimePtr(joined),
		})
	}
	return map[string]any{
		"items": items,
		"page":  page,
		"size":  size,
		"total": total,
	}, nil
}

// --- Group 2 Implementations (Workitems) ---

func (e *Engine) ensureDefaultStatusTemplate(ctx context.Context, tenantID int64, workType string, userID int64) (int64, int64, error) {
	var tplID, nodeID int64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT t.id, n.id
		 FROM status_template t
		 JOIN status_node n ON n.template_id = t.id
		 WHERE t.tenant_id = ? AND t.work_type = ? AND t.is_deleted = 0
		 ORDER BY t.is_default DESC, n.sort ASC, n.id ASC
		 LIMIT 1`,
		tenantID, workType,
	).Scan(&tplID, &nodeID)
	if err == nil && tplID > 0 && nodeID > 0 {
		return tplID, nodeID, nil
	}

	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO status_template (tenant_id, work_type, name, is_default, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, ?, ?, 1, ?, ?, 0, 0)`,
		tenantID, workType, workType+" Default Template", userID, userID,
	)
	if err != nil {
		return 0, 0, err
	}
	tplID, _ = res.LastInsertId()
	nodes := []struct {
		code, name, cat string
		sort            int
	}{
		{"OPEN", "待处理", "NEW", 1},
		{"IN_PROGRESS", "进行中", "IN_PROGRESS", 2},
		{"DONE", "已完成", "DONE", 3},
	}
	var nodeIDs []int64
	for _, nd := range nodes {
		nr, err := e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO status_node (tenant_id, template_id, code, name, category, sort) VALUES (?, ?, ?, ?, ?, ?)`,
			tenantID, tplID, nd.code, nd.name, nd.cat, nd.sort,
		)
		if err != nil {
			return 0, 0, err
		}
		nid, _ := nr.LastInsertId()
		nodeIDs = append(nodeIDs, nid)
	}
	for i := 0; i < len(nodeIDs); i++ {
		for j := 0; j < len(nodeIDs); j++ {
			if i == j {
				continue
			}
			_, _ = e.d.Store.Conn(ctx).ExecContext(
				ctx,
				`INSERT INTO status_transition (tenant_id, template_id, from_node_id, to_node_id, name) VALUES (?, ?, ?, ?, ?)`,
				tenantID, tplID, nodeIDs[i], nodeIDs[j], "流转",
			)
		}
	}
	return tplID, nodeIDs[0], nil
}

func (e *Engine) loadWorkitemVO(ctx context.Context, tenantID, workitemID, viewerUserID int64) (map[string]any, *result.BizError) {
	var id, tplID, nodeID, creatorID int64
	var workType, title, gmtCreate, gmtModified string
	var contentMd, assigneeType, tagsRaw, shareTok, schedStart sql.NullString
	var sdlcID, stepID, assigneeRef, priority, originID sql.NullInt64
	var originType sql.NullString
	var version int
	var statusName, statusCat, statusCode sql.NullString

	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT w.id, w.work_type, w.title, w.content_md, w.template_id, w.status_node_id,
		        w.sdlc_id, w.current_step_id, w.assignee_type, w.assignee_ref, w.priority,
		        w.creator_id, w.version, w.tags, w.external_share_token, w.scheduled_start_at,
		        w.origin_type, w.origin_id, COALESCE(w.gmt_create, ''), COALESCE(w.gmt_modified, ''),
		        n.name, n.category, n.code
		 FROM workitem w
		 LEFT JOIN status_node n ON n.id = w.status_node_id
		 WHERE w.id = ? AND w.tenant_id = ? AND w.is_deleted = 0
		 LIMIT 1`,
		workitemID, tenantID,
	).Scan(
		&id, &workType, &title, &contentMd, &tplID, &nodeID,
		&sdlcID, &stepID, &assigneeType, &assigneeRef, &priority,
		&creatorID, &version, &tagsRaw, &shareTok, &schedStart,
		&originType, &originID, &gmtCreate, &gmtModified,
		&statusName, &statusCat, &statusCode,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK)
	}

	tags := []string{}
	if tagsRaw.Valid && strings.TrimSpace(tagsRaw.String) != "" {
		if json.Unmarshal([]byte(tagsRaw.String), &tags) != nil {
			for _, part := range strings.Split(tagsRaw.String, ",") {
				if t := strings.TrimSpace(part); t != "" {
					tags = append(tags, t)
				}
			}
		}
	}

	var assigneeName *string
	if assigneeType.Valid && assigneeRef.Valid {
		var nm sql.NullString
		if assigneeType.String == "AGENT" {
			_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT name FROM agent WHERE id = ?`, assigneeRef.Int64).Scan(&nm)
		} else {
			_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COALESCE(nickname, username) FROM user WHERE id = ?`, assigneeRef.Int64).Scan(&nm)
		}
		assigneeName = nullStrPtr(nm)
	}

	var watched int
	if viewerUserID > 0 {
		_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM workitem_watcher WHERE tenant_id = ? AND workitem_id = ? AND user_id = ?`, tenantID, id, viewerUserID).Scan(&watched)
	}

	prio := int64(2)
	if priority.Valid {
		prio = priority.Int64
	}

	return map[string]any{
		"id":                  id,
		"tenantId":            tenantID,
		"workspaceId":         tenantID,
		"workType":            workType,
		"title":               title,
		"contentMd":           nullStrPtr(contentMd),
		"templateId":          tplID,
		"statusNodeId":        nodeID,
		"statusCode":          nullStrPtr(statusCode),
		"statusName":          nullStrPtr(statusName),
		"statusCategory":      nullStrPtr(statusCat),
		"sdlcId":              nullInt64Ptr(sdlcID),
		"currentStepId":       nullInt64Ptr(stepID),
		"assigneeType":        nullStrPtr(assigneeType),
		"assigneeRef":         nullInt64Ptr(assigneeRef),
		"assigneeName":        assigneeName,
		"assigneeDisplayName": assigneeName,
		"priority":            prio,
		"creatorId":           creatorID,
		"version":             version,
		"tags":                tags,
		"watched":             watched > 0,
		"pendingDecision":     false,
		"originType":          nullStrPtr(originType),
		"originId":            nullInt64Ptr(originID),
		"scheduledStartAt":    formatNullTimePtr(schedStart),
		"gmtCreate":           formatDBTime(gmtCreate),
		"gmtModified":         formatDBTime(gmtModified),
	}, nil
}

func (e *Engine) toolCreateWorkitem(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	workType := strings.ToUpper(strings.TrimSpace(argStr(args, "workType")))
	if workType != "REQ" && workType != "BUG" && workType != "TASK" {
		return nil, result.FromErrorDef(result.ErrWorkTypeInvalid, http.StatusOK)
	}
	title, be := reqStr(args, "title")
	if be != nil {
		return nil, be
	}
	contentMd := argStr(args, "contentMd")
	prio := optInt(args, "priority", 2)
	assigneeType := strings.ToUpper(strings.TrimSpace(argStr(args, "assigneeType")))
	if assigneeType == "" {
		assigneeType = "HUMAN"
	}
	if assigneeType != "HUMAN" && assigneeType != "AGENT" {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	assigneeRefPtr, be := optInt64(args, "assigneeRef")
	if be != nil {
		return nil, be
	}
	assigneeRef := ec.UserID
	if assigneeRefPtr != nil && *assigneeRefPtr > 0 {
		assigneeRef = *assigneeRefPtr
	}
	sdlcIDPtr, be := optInt64(args, "sdlcId")
	if be != nil {
		return nil, be
	}
	schedStart := strings.TrimSpace(argStr(args, "scheduledStartAt"))
	var schedVal any
	if schedStart != "" {
		schedVal = schedStart
	}

	if assigneeType == "AGENT" {
		var onlineVer sql.NullInt64
		var agStatus string
		err := e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT status, online_version_id FROM agent WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
			assigneeRef, ec.WorkspaceID,
		).Scan(&agStatus, &onlineVer)
		if err != nil {
			return nil, result.FromErrorDef(result.ErrAgentNotFound, http.StatusOK)
		}
		if agStatus != "ONLINE" || !onlineVer.Valid {
			return nil, result.FromErrorDef(result.ErrAgentNotOnline, http.StatusOK)
		}
		if sdlcIDPtr == nil {
			var defSdlc sql.NullInt64
			_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT sdlc_id FROM agent_version WHERE id = ?`, onlineVer.Int64).Scan(&defSdlc)
			if defSdlc.Valid && defSdlc.Int64 > 0 {
				v := defSdlc.Int64
				sdlcIDPtr = &v
			}
		}
	}

	tplID, nodeID, err := e.ensureDefaultStatusTemplate(ctx, ec.WorkspaceID, workType, ec.UserID)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}

	var originType any
	var originID any
	if ec.CredentialType == credDispatch && ec.DispatchSource == "SCHEDULED_TASK_RUN" && ec.DispatchRefID > 0 {
		originType = "SCHEDULED_TASK_RUN"
		originID = ec.DispatchRefID
	}

	var sdlcVal any
	if sdlcIDPtr != nil {
		sdlcVal = *sdlcIDPtr
	}

	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO workitem (
			tenant_id, origin_type, origin_id, work_type, title, content_md,
			template_id, status_node_id, sdlc_id, assignee_type, assignee_ref,
			assign_operator_id, priority, creator_id, modifier_id, is_deleted, version,
			scheduled_start_at, gmt_create, gmt_modified
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0, ?, ?, ?)`,
		ec.WorkspaceID, originType, originID, workType, title, contentMd,
		tplID, nodeID, sdlcVal, assigneeType, assigneeRef,
		ec.UserID, prio, ec.UserID, ec.UserID,
		schedVal, nowStr, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	wiID, _ := res.LastInsertId()

	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO workitem_event (tenant_id, workitem_id, event_type, to_val, actor_type, actor_ref, detail_json, gmt_create)
		 VALUES (?, ?, 'CREATE', ?, 'HUMAN', ?, '{}', ?)`,
		ec.WorkspaceID, wiID, title, ec.UserID, nowStr,
	)

	if assigneeType == "AGENT" && schedStart == "" && e.d.OnWorkitemAssigned != nil {
		_, _ = e.d.OnWorkitemAssigned(ctx, ec.WorkspaceID, wiID, assigneeRef, sdlcIDPtr, "WORKITEM")
	}

	return e.loadWorkitemVO(ctx, ec.WorkspaceID, wiID, ec.UserID)
}

func (e *Engine) toolListWorkitems(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	mineScope := strings.ToUpper(strings.TrimSpace(argStr(args, "mineScope")))
	if mineScope != "" && mineScope != "CREATED" && mineScope != "ASSIGNED" && mineScope != "WATCHED" && mineScope != "COMMENTED" {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	squadIDs, be := optInt64Slice(args, "squadIds")
	if be != nil {
		return nil, be
	}
	unassignedSquad, be := optBool(args, "unassignedSquad", false)
	if be != nil {
		return nil, be
	}
	if unassignedSquad && len(squadIDs) > 0 {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}

	page := optInt(args, "page", 1)
	if page < 1 {
		page = 1
	}
	size := optInt(args, "size", 20)
	if size < 1 {
		size = 20
	}
	if size > 100 {
		size = 100
	}

	where := `WHERE w.tenant_id = ? AND w.is_deleted = 0`
	qArgs := []any{ec.WorkspaceID}

	if wt := strings.ToUpper(strings.TrimSpace(argStr(args, "workType"))); wt != "" {
		where += ` AND w.work_type = ?`
		qArgs = append(qArgs, wt)
	}
	if snID, be := optInt64(args, "statusNodeId"); be != nil {
		return nil, be
	} else if snID != nil {
		where += ` AND w.status_node_id = ?`
		qArgs = append(qArgs, *snID)
	}
	if sc := strings.ToUpper(strings.TrimSpace(argStr(args, "statusCategory"))); sc != "" {
		where += ` AND EXISTS (SELECT 1 FROM status_node sn WHERE sn.id = w.status_node_id AND sn.category = ?)`
		qArgs = append(qArgs, sc)
	}
	if at := strings.ToUpper(strings.TrimSpace(argStr(args, "assigneeType"))); at != "" {
		where += ` AND w.assignee_type = ?`
		qArgs = append(qArgs, at)
	}
	if ar, be := optInt64(args, "assigneeRef"); be != nil {
		return nil, be
	} else if ar != nil {
		where += ` AND w.assignee_ref = ?`
		qArgs = append(qArgs, *ar)
	}
	if kw := strings.TrimSpace(argStr(args, "keyword")); kw != "" {
		where += ` AND (w.title LIKE ? OR CAST(w.id AS CHAR) = ?)`
		qArgs = append(qArgs, "%"+kw+"%", kw)
	}
	if tg := strings.TrimSpace(argStr(args, "tag")); tg != "" {
		where += ` AND COALESCE(w.tags, '') LIKE ?`
		qArgs = append(qArgs, "%"+tg+"%")
	}
	switch mineScope {
	case "CREATED":
		where += ` AND w.creator_id = ?`
		qArgs = append(qArgs, ec.UserID)
	case "ASSIGNED":
		where += ` AND w.assignee_type = 'HUMAN' AND w.assignee_ref = ?`
		qArgs = append(qArgs, ec.UserID)
	case "WATCHED":
		where += ` AND EXISTS (SELECT 1 FROM workitem_watcher ww WHERE ww.tenant_id = w.tenant_id AND ww.workitem_id = w.id AND ww.user_id = ?)`
		qArgs = append(qArgs, ec.UserID)
	case "COMMENTED":
		where += ` AND EXISTS (SELECT 1 FROM workitem_comment wc WHERE wc.tenant_id = w.tenant_id AND wc.workitem_id = w.id AND wc.author_type = 'HUMAN' AND wc.author_ref = ?)`
		qArgs = append(qArgs, ec.UserID)
	}

	qArgs = append(qArgs, size, (page-1)*size)
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT w.id FROM workitem w `+where+` ORDER BY w.id DESC LIMIT ? OFFSET ?`,
		qArgs...,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()

	items := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		if vo, be := e.loadWorkitemVO(ctx, ec.WorkspaceID, id, ec.UserID); be == nil {
			items = append(items, vo)
		}
	}
	return items, nil
}

func (e *Engine) toolGetWorkitem(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	return e.loadWorkitemVO(ctx, ec.WorkspaceID, id, ec.UserID)
}

func (e *Engine) toolGetWorkitemMetadata(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	ids, be := reqInt64Slice(args, "ids")
	if be != nil {
		return nil, be
	}
	items := make([]map[string]any, 0, len(ids))
	missing := make([]int64, 0)
	for _, id := range ids {
		vo, errVO := e.loadWorkitemVO(ctx, ec.WorkspaceID, id, ec.UserID)
		if errVO != nil {
			missing = append(missing, id)
			continue
		}
		items = append(items, map[string]any{
			"id":                    vo["id"],
			"workType":              vo["workType"],
			"title":                 vo["title"],
			"templateId":            vo["templateId"],
			"statusNodeId":          vo["statusNodeId"],
			"statusName":            vo["statusName"],
			"statusCategory":        vo["statusCategory"],
			"version":               vo["version"],
			"pendingDecision":       vo["pendingDecision"],
			"assigneeType":          vo["assigneeType"],
			"assigneeRef":           vo["assigneeRef"],
			"assigneeName":          vo["assigneeName"],
			"assigneeDisplayName":   vo["assigneeDisplayName"],
			"externalCollaboration": nil,
		})
	}
	return map[string]any{
		"items":      items,
		"missingIds": missing,
	}, nil
}

func (e *Engine) toolExternalOperation(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	action := strings.ToUpper(strings.TrimSpace(argStr(args, "action")))
	wiPtr, be := optInt64(args, "workitemId")
	if be != nil {
		return nil, be
	}
	wiID := int64(0)
	if wiPtr != nil {
		wiID = *wiPtr
	} else if ec.DispatchRefID > 0 {
		wiID = ec.DispatchRefID
	}
	if wiID <= 0 {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}

	switch action {
	case "CLAIM":
		opKey, be := reqStr(args, "operationKey")
		if be != nil {
			return nil, be
		}
		kind := strings.TrimSpace(argStr(args, "kind"))
		if kind == "" {
			kind = "EXTERNAL"
		}
		reqHash := strings.TrimSpace(argStr(args, "requestSha256"))
		if reqHash == "" {
			reqHash = sha256Hex(opKey)
		}
		claimTok := uuid.NewString()
		var existingStatus, existingClaim string
		var existingVer int
		err := e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT status, COALESCE(claim_token, ''), version FROM delivery_external_operation WHERE tenant_id = ? AND workitem_id = ? AND operation_key = ?`,
			ec.WorkspaceID, wiID, opKey,
		).Scan(&existingStatus, &existingClaim, &existingVer)
		if err == nil {
			return map[string]any{
				"workitemId":   wiID,
				"operationKey": opKey,
				"status":       existingStatus,
				"claimToken":   existingClaim,
				"version":      existingVer,
				"reused":       true,
			}, nil
		}
		_, err = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO delivery_external_operation (tenant_id, workitem_id, operation_key, operation_kind, request_sha256, status, owner_dispatch_id, claim_token, version, gmt_create, gmt_modified)
			 VALUES (?, ?, ?, ?, ?, 'CLAIMED', ?, ?, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
			ec.WorkspaceID, wiID, opKey, kind, reqHash, ec.DispatchID, claimTok,
		)
		if err != nil {
			return nil, result.FromErrorDef(result.ErrConflict, http.StatusConflict)
		}
		return map[string]any{
			"workitemId":   wiID,
			"operationKey": opKey,
			"status":       "CLAIMED",
			"claimToken":   claimTok,
			"version":      1,
			"reused":       false,
		}, nil

	case "RECORD_RECEIPT":
		opKey, be := reqStr(args, "operationKey")
		if be != nil {
			return nil, be
		}
		st := strings.ToUpper(strings.TrimSpace(argStr(args, "status")))
		if st == "" {
			st = "SUCCEEDED"
		}
		receiptRef := argStr(args, "receiptRef")
		evidenceRef := argStr(args, "evidenceRef")
		_, err := e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE delivery_external_operation
			 SET status = ?, receipt_ref = ?, readback_ref = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE tenant_id = ? AND workitem_id = ? AND operation_key = ?`,
			st, receiptRef, evidenceRef, ec.WorkspaceID, wiID, opKey,
		)
		if err != nil {
			return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
		}
		return map[string]any{"workitemId": wiID, "operationKey": opKey, "status": st, "receiptRef": receiptRef}, nil

	case "GET":
		opKey, be := reqStr(args, "operationKey")
		if be != nil {
			return nil, be
		}
		var kind, reqSha, st string
		var receipt, readback sql.NullString
		var ver int
		err := e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT operation_kind, request_sha256, status, receipt_ref, readback_ref, version
			 FROM delivery_external_operation WHERE tenant_id = ? AND workitem_id = ? AND operation_key = ?`,
			ec.WorkspaceID, wiID, opKey,
		).Scan(&kind, &reqSha, &st, &receipt, &readback, &ver)
		if err != nil {
			return nil, result.FromErrorDef(result.ErrNotFound, http.StatusOK)
		}
		return map[string]any{
			"workitemId":    wiID,
			"operationKey":  opKey,
			"kind":          kind,
			"requestSha256": reqSha,
			"status":        st,
			"receiptRef":    nullStrPtr(receipt),
			"evidenceRef":   nullStrPtr(readback),
			"version":       ver,
		}, nil

	case "LIST":
		rows, err := e.d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT operation_key, operation_kind, status, receipt_ref, version
			 FROM delivery_external_operation WHERE tenant_id = ? AND workitem_id = ? ORDER BY gmt_create ASC`,
			ec.WorkspaceID, wiID,
		)
		if err != nil {
			return []map[string]any{}, nil
		}
		defer rows.Close()
		list := make([]map[string]any, 0)
		for rows.Next() {
			var k, kind, st string
			var rec sql.NullString
			var ver int
			if rows.Scan(&k, &kind, &st, &rec, &ver) == nil {
				list = append(list, map[string]any{
					"operationKey": k,
					"kind":         kind,
					"status":       st,
					"receiptRef":   nullStrPtr(rec),
					"version":      ver,
				})
			}
		}
		return list, nil

	default:
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
}

func (e *Engine) toolUpdateWorkitem(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadWorkitemVO(ctx, ec.WorkspaceID, id, ec.UserID); be != nil {
		return nil, be
	}
	if _, hasTitle := args["title"]; hasTitle {
		t, be := reqStr(args, "title")
		if be != nil {
			return nil, be
		}
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE workitem SET title = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, t, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	if _, hasContent := args["contentMd"]; hasContent {
		c := argStr(args, "contentMd")
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE workitem SET content_md = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, c, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	return e.loadWorkitemVO(ctx, ec.WorkspaceID, id, ec.UserID)
}

func (e *Engine) toolListTaskData(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	ns, be := reqStr(args, "namespace")
	if be != nil {
		return nil, be
	}
	afterID := int64(0)
	if ptr, be := optInt64(args, "afterId"); be != nil {
		return nil, be
	} else if ptr != nil && *ptr > 0 {
		afterID = *ptr
	}
	limit := optInt(args, "limit", 50)
	if limit < 1 || limit > 100 {
		limit = 50
	}

	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, namespace, record_key, owner_workitem_id, value_json, version, COALESCE(gmt_create, ''), COALESCE(gmt_modified, '')
		 FROM task_data_record
		 WHERE workspace_id = ? AND namespace = ? AND id > ?
		 ORDER BY id ASC LIMIT ?`,
		ec.WorkspaceID, ns, afterID, limit+1,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	defer rows.Close()
	items := make([]map[string]any, 0)
	var nextAfter *int64
	for rows.Next() {
		var id, ownerWI int64
		var namespace, recKey, valJSON, created, modified string
		var ver int
		if rows.Scan(&id, &namespace, &recKey, &ownerWI, &valJSON, &ver, &created, &modified) != nil {
			continue
		}
		if len(items) == limit {
			lastID := items[len(items)-1]["id"].(int64)
			nextAfter = &lastID
			break
		}
		var parsed any
		if json.Unmarshal([]byte(valJSON), &parsed) != nil {
			parsed = valJSON
		}
		items = append(items, map[string]any{
			"id":              id,
			"namespace":       namespace,
			"recordKey":       recKey,
			"ownerWorkitemId": ownerWI,
			"value":           parsed,
			"version":         ver,
			"gmtCreate":       formatDBTime(created),
			"gmtModified":     formatDBTime(modified),
		})
	}
	return map[string]any{
		"items":       items,
		"nextAfterId": nextAfter,
	}, nil
}

func (e *Engine) toolPutTaskData(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	ns, be := reqStr(args, "namespace")
	if be != nil {
		return nil, be
	}
	key, be := reqStr(args, "key")
	if be != nil {
		return nil, be
	}
	ownerWI, be := reqInt64(args, "ownerWorkitemId")
	if be != nil {
		return nil, be
	}
	expVer, be := reqInt64(args, "expectedVersion")
	if be != nil || expVer < 0 {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	rawVal, hasVal := args["value"]
	if !hasVal {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	valBytes, err := json.Marshal(rawVal)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	nowStr := nowSQL()

	if expVer == 0 {
		res, err := e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO task_data_record (workspace_id, namespace, record_key, owner_workitem_id, value_json, version, creator_id, modifier_id, gmt_create, gmt_modified)
			 VALUES (?, ?, ?, ?, ?, 1, ?, ?, ?, ?)`,
			ec.WorkspaceID, ns, key, ownerWI, string(valBytes), ec.UserID, ec.UserID, nowStr, nowStr,
		)
		if err != nil {
			return nil, result.FromErrorDef(result.ErrConflict, http.StatusConflict)
		}
		id, _ := res.LastInsertId()
		return map[string]any{
			"id":              id,
			"namespace":       ns,
			"recordKey":       key,
			"ownerWorkitemId": ownerWI,
			"value":           rawVal,
			"version":         1,
			"gmtCreate":       formatDBTime(nowStr),
			"gmtModified":     formatDBTime(nowStr),
		}, nil
	}

	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE task_data_record
		 SET value_json = ?, owner_workitem_id = ?, version = version + 1, modifier_id = ?, gmt_modified = ?
		 WHERE workspace_id = ? AND namespace = ? AND record_key = ? AND version = ?`,
		string(valBytes), ownerWI, ec.UserID, nowStr, ec.WorkspaceID, ns, key, expVer,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	if aff, _ := res.RowsAffected(); aff != 1 {
		return nil, result.FromErrorDef(result.ErrConflict, http.StatusConflict)
	}
	var id int64
	var created string
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, COALESCE(gmt_create, '') FROM task_data_record WHERE workspace_id = ? AND namespace = ? AND record_key = ?`,
		ec.WorkspaceID, ns, key,
	).Scan(&id, &created)
	return map[string]any{
		"id":              id,
		"namespace":       ns,
		"recordKey":       key,
		"ownerWorkitemId": ownerWI,
		"value":           rawVal,
		"version":         expVer + 1,
		"gmtCreate":       formatDBTime(created),
		"gmtModified":     formatDBTime(nowStr),
	}, nil
}

func (e *Engine) toolUpdateWorkitemTags(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	action := strings.ToUpper(strings.TrimSpace(argStr(args, "action")))
	inputTags, be := reqStrSlice(args, "tags")
	if be != nil {
		return nil, be
	}
	vo, be := e.loadWorkitemVO(ctx, ec.WorkspaceID, id, ec.UserID)
	if be != nil {
		return nil, be
	}
	curTags, _ := vo["tags"].([]string)
	var finalTags []string
	seen := make(map[string]bool)
	switch action {
	case "SET":
		for _, t := range inputTags {
			t = strings.TrimSpace(t)
			if t != "" && !seen[t] {
				seen[t] = true
				finalTags = append(finalTags, t)
			}
		}
	case "ADD":
		for _, t := range curTags {
			if !seen[t] {
				seen[t] = true
				finalTags = append(finalTags, t)
			}
		}
		for _, t := range inputTags {
			t = strings.TrimSpace(t)
			if t != "" && !seen[t] {
				seen[t] = true
				finalTags = append(finalTags, t)
			}
		}
	case "REMOVE":
		rem := make(map[string]bool)
		for _, t := range inputTags {
			rem[strings.TrimSpace(t)] = true
		}
		for _, t := range curTags {
			if !rem[t] && !seen[t] {
				seen[t] = true
				finalTags = append(finalTags, t)
			}
		}
	default:
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	if finalTags == nil {
		finalTags = []string{}
	}
	tagsJSON, _ := json.Marshal(finalTags)
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workitem SET tags = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`,
		string(tagsJSON), ec.UserID, nowSQL(), id, ec.WorkspaceID,
	)
	return e.loadWorkitemVO(ctx, ec.WorkspaceID, id, ec.UserID)
}

func (e *Engine) toolDeleteWorkitem(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workitem SET is_deleted = 1, deleted_at = ?, modifier_id = ?, version = version + 1, gmt_modified = ?
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		nowSQL(), ec.UserID, nowSQL(), id, ec.WorkspaceID,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		return nil, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK)
	}
	return map[string]any{"deleted": true}, nil
}

func (e *Engine) toolAssignWorkitem(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadWorkitemVO(ctx, ec.WorkspaceID, id, ec.UserID); be != nil {
		return nil, be
	}
	assigneeType := strings.ToUpper(strings.TrimSpace(argStr(args, "assigneeType")))
	if assigneeType != "HUMAN" && assigneeType != "AGENT" {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	refPtr, be := optInt64(args, "assigneeRef")
	if be != nil {
		return nil, be
	}
	assigneeRef := ec.UserID
	if refPtr != nil && *refPtr > 0 {
		assigneeRef = *refPtr
	}
	sdlcPtr, be := optInt64(args, "sdlcId")
	if be != nil {
		return nil, be
	}

	if assigneeType == "AGENT" {
		var onlineVer sql.NullInt64
		var agStatus string
		if err := e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT status, online_version_id FROM agent WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
			assigneeRef, ec.WorkspaceID,
		).Scan(&agStatus, &onlineVer); err != nil {
			return nil, result.FromErrorDef(result.ErrAgentNotFound, http.StatusOK)
		}
		if agStatus != "ONLINE" || !onlineVer.Valid {
			return nil, result.FromErrorDef(result.ErrAgentNotOnline, http.StatusOK)
		}
		if sdlcPtr == nil {
			var defSdlc sql.NullInt64
			_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT sdlc_id FROM agent_version WHERE id = ?`, onlineVer.Int64).Scan(&defSdlc)
			if defSdlc.Valid && defSdlc.Int64 > 0 {
				v := defSdlc.Int64
				sdlcPtr = &v
			}
		}
	}

	var sdlcVal any
	if sdlcPtr != nil {
		sdlcVal = *sdlcPtr
	}
	nowStr := nowSQL()
	_, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workitem
		 SET assignee_type = ?, assignee_ref = ?, sdlc_id = COALESCE(?, sdlc_id), assign_operator_id = ?, modifier_id = ?, version = version + 1, gmt_modified = ?
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		assigneeType, assigneeRef, sdlcVal, ec.UserID, ec.UserID, nowStr, id, ec.WorkspaceID,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO workitem_event (tenant_id, workitem_id, event_type, to_val, actor_type, actor_ref, detail_json, gmt_create)
		 VALUES (?, ?, 'ASSIGN', ?, 'HUMAN', ?, '{}', ?)`,
		ec.WorkspaceID, id, fmt.Sprintf("%s:%d", assigneeType, assigneeRef), ec.UserID, nowStr,
	)
	if assigneeType == "AGENT" && e.d.OnWorkitemAssigned != nil {
		_, _ = e.d.OnWorkitemAssigned(ctx, ec.WorkspaceID, id, assigneeRef, sdlcPtr, "WORKITEM")
	}
	return e.loadWorkitemVO(ctx, ec.WorkspaceID, id, ec.UserID)
}

func (e *Engine) transitionWorkitemStatus(ctx context.Context, ec *mcpExecCtx, id, toNodeID int64, eventType string) (any, *result.BizError) {
	var curNodeID, tplID int64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT status_node_id, template_id FROM workitem WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		id, ec.WorkspaceID,
	).Scan(&curNodeID, &tplID)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK)
	}
	var targetTpl int64
	if err := e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT template_id FROM status_node WHERE id = ?`, toNodeID).Scan(&targetTpl); err != nil {
		return nil, result.FromErrorDef(result.ErrStatusNodeNotFound, http.StatusOK)
	}
	if targetTpl != tplID {
		return nil, result.FromErrorDef(result.ErrIllegalTransition, http.StatusOK)
	}
	nowStr := nowSQL()
	_, err = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workitem SET status_node_id = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`,
		toNodeID, ec.UserID, nowStr, id, ec.WorkspaceID,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO workitem_event (tenant_id, workitem_id, event_type, from_val, to_val, actor_type, actor_ref, detail_json, gmt_create)
		 VALUES (?, ?, ?, ?, ?, 'HUMAN', ?, '{}', ?)`,
		ec.WorkspaceID, id, eventType, fmtInt64(curNodeID), fmtInt64(toNodeID), ec.UserID, nowStr,
	)
	return e.loadWorkitemVO(ctx, ec.WorkspaceID, id, ec.UserID)
}

func (e *Engine) toolTransitionWorkitem(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	toNodeID, be := reqInt64(args, "toNodeId")
	if be != nil {
		return nil, be
	}
	return e.transitionWorkitemStatus(ctx, ec, id, toNodeID, "STATUS_CHANGE")
}

func (e *Engine) toolPauseWorkitem(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	toNodeID, be := reqInt64(args, "toNodeId")
	if be != nil {
		return nil, be
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE dispatch SET status = 'PAUSED', gmt_modified = ? WHERE tenant_id = ? AND workitem_id = ? AND status IN ('PENDING', 'DISPATCHED', 'ACKED', 'RUNNING', 'PAUSING')`,
		nowSQL(), ec.WorkspaceID, id,
	)
	return e.transitionWorkitemStatus(ctx, ec, id, toNodeID, "PAUSE")
}

func (e *Engine) toolResumeWorkitem(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	toNodeID, be := reqInt64(args, "toNodeId")
	if be != nil {
		return nil, be
	}
	return e.transitionWorkitemStatus(ctx, ec, id, toNodeID, "RESUME")
}

func (e *Engine) toolAddWorkitemComment(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	contentMd, be := reqStr(args, "contentMd")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadWorkitemVO(ctx, ec.WorkspaceID, id, ec.UserID); be != nil {
		return nil, be
	}
	authorType := "HUMAN"
	authorRef := ec.UserID
	if ec.CredentialType == credDispatch && ec.DispatchAgent > 0 {
		authorType = "AGENT"
		authorRef = ec.DispatchAgent
	}
	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO workitem_comment (tenant_id, source_type, workitem_id, author_type, author_ref, content_md, gmt_create)
		 VALUES (?, 'WORKITEM', ?, ?, ?, ?, ?)`,
		ec.WorkspaceID, id, authorType, authorRef, contentMd, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	cid, _ := res.LastInsertId()
	return map[string]any{
		"id":         cid,
		"workitemId": id,
		"sourceType": "WORKITEM",
		"authorType": authorType,
		"authorRef":  authorRef,
		"contentMd":  contentMd,
		"gmtCreate":  formatDBTime(nowStr),
	}, nil
}

func (e *Engine) toolListWorkitemComments(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	sourceType := strings.ToUpper(strings.TrimSpace(argStr(args, "sourceType")))
	if sourceType == "" {
		sourceType = "WORKITEM"
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, author_type, author_ref, content_md, COALESCE(gmt_create, '')
		 FROM workitem_comment
		 WHERE tenant_id = ? AND source_type = ? AND workitem_id = ?
		 ORDER BY id ASC`,
		ec.WorkspaceID, sourceType, id,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	defer rows.Close()
	comments := make([]map[string]any, 0)
	for rows.Next() {
		var cid, aRef int64
		var aType, body, created string
		if rows.Scan(&cid, &aType, &aRef, &body, &created) == nil {
			comments = append(comments, map[string]any{
				"id":         cid,
				"workitemId": id,
				"sourceType": sourceType,
				"authorType": aType,
				"authorRef":  aRef,
				"contentMd":  body,
				"gmtCreate":  formatDBTime(created),
			})
		}
	}

	_, hasLim := args["limit"]
	_, hasBef := args["beforeId"]
	_, hasSnap := args["snapshotMaxId"]
	if !hasLim && !hasBef && !hasSnap {
		return comments, nil
	}
	limPtr, be := optInt64(args, "limit")
	if be != nil || limPtr == nil || *limPtr < 1 || *limPtr > 10 {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	limit := int(*limPtr)
	var beforeID int64 = 1<<62 - 1
	if hasBef {
		bp, be := optInt64(args, "beforeId")
		if be != nil || bp == nil || !hasSnap {
			return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
		beforeID = *bp
	}
	var snapMax *int64
	var upper int64 = 1<<62 - 1
	if hasSnap {
		sp, be := optInt64(args, "snapshotMaxId")
		if be != nil || sp == nil {
			return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
		upper = *sp
		snapMax = sp
	} else if len(comments) > 0 {
		top := comments[len(comments)-1]["id"].(int64)
		snapMax = &top
	}
	page := make([]map[string]any, 0, limit+1)
	for i := len(comments) - 1; i >= 0; i-- {
		cid := comments[i]["id"].(int64)
		if cid <= upper && cid < beforeID {
			page = append(page, comments[i])
			if len(page) > limit {
				break
			}
		}
	}
	var nextBefore *int64
	if len(page) > limit {
		page = page[:limit]
		last := page[len(page)-1]["id"].(int64)
		nextBefore = &last
	}
	return map[string]any{
		"items":         page,
		"nextBeforeId":  nextBefore,
		"snapshotMaxId": snapMax,
	}, nil
}

func (e *Engine) toolStartWorkitemClarification(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	wiID, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	agentID, be := reqInt64(args, "agentId")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadWorkitemVO(ctx, ec.WorkspaceID, wiID, ec.UserID); be != nil {
		return nil, be
	}
	conv, be := e.getOrCreateClarificationConversation(ctx, ec.WorkspaceID, wiID, agentID)
	if be != nil {
		return nil, be
	}
	turnSubmitted := false
	content := strings.TrimSpace(argStr(args, "content"))
	attIDs, be := optInt64Slice(args, "attachmentIds")
	if be != nil {
		return nil, be
	}
	if content != "" || len(attIDs) > 0 {
		if be := e.submitClarificationTurn(ctx, ec.WorkspaceID, wiID, conv.ID, ec.UserID, content, argStr(args, "clientMessageId"), attIDs, true); be != nil {
			return nil, be
		}
		turnSubmitted = true
	}
	return map[string]any{
		"conversationId": conv.ID,
		"agentId":        conv.AgentID,
		"agentName":      conv.AgentName,
		"status":         conv.Status,
		"executorOnline": conv.ExecutorOnline,
		"turnSubmitted":  turnSubmitted,
	}, nil
}

func (e *Engine) toolWatchWorkitem(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	action := strings.ToLower(strings.TrimSpace(argStr(args, "action")))
	if _, be := e.loadWorkitemVO(ctx, ec.WorkspaceID, id, ec.UserID); be != nil {
		return nil, be
	}
	switch action {
	case "watch":
		var cnt int
		_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM workitem_watcher WHERE tenant_id = ? AND workitem_id = ? AND user_id = ?`, ec.WorkspaceID, id, ec.UserID).Scan(&cnt)
		if cnt == 0 {
			_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `INSERT INTO workitem_watcher (tenant_id, workitem_id, user_id, gmt_create) VALUES (?, ?, ?, ?)`, ec.WorkspaceID, id, ec.UserID, nowSQL())
		}
	case "unwatch":
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `DELETE FROM workitem_watcher WHERE tenant_id = ? AND workitem_id = ? AND user_id = ?`, ec.WorkspaceID, id, ec.UserID)
	default:
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	var total int
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM workitem_watcher ww
		 JOIN org_member m ON m.tenant_id = ww.tenant_id AND m.user_id = ww.user_id AND m.status = 0 AND m.is_deleted = 0
		 WHERE ww.tenant_id = ? AND ww.workitem_id = ?`,
		ec.WorkspaceID, id,
	).Scan(&total)
	return map[string]any{
		"workitemId":   id,
		"watched":      action == "watch",
		"watcherCount": total,
	}, nil
}

func (e *Engine) toolListWorkitemWatchers(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT u.id, u.username, u.nickname, COALESCE(ww.gmt_create, '')
		 FROM workitem_watcher ww
		 JOIN org_member m ON m.tenant_id = ww.tenant_id AND m.user_id = ww.user_id AND m.status = 0 AND m.is_deleted = 0
		 JOIN user u ON u.id = ww.user_id AND u.is_deleted = 0
		 WHERE ww.tenant_id = ? AND ww.workitem_id = ?
		 ORDER BY ww.id ASC`,
		ec.WorkspaceID, id,
	)
	if err != nil {
		return []map[string]any{}, nil
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var uid int64
		var uname, created string
		var nick sql.NullString
		if rows.Scan(&uid, &uname, &nick, &created) == nil {
			out = append(out, map[string]any{
				"userId":    uid,
				"username":  uname,
				"nickname":  nullStrPtr(nick),
				"gmtCreate": formatDBTime(created),
			})
		}
	}
	return out, nil
}

func (e *Engine) toolGetWorkitemTimeline(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadWorkitemVO(ctx, ec.WorkspaceID, id, ec.UserID); be != nil {
		return nil, be
	}
	timeline := make([]map[string]any, 0)
	evRows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, event_type, from_val, to_val, actor_type, actor_ref, COALESCE(gmt_create, '')
		 FROM workitem_event WHERE tenant_id = ? AND workitem_id = ? ORDER BY id ASC`,
		ec.WorkspaceID, id,
	)
	if err == nil {
		for evRows.Next() {
			var eid int64
			var eType, created string
			var fVal, tVal, aType sql.NullString
			var aRef sql.NullInt64
			if evRows.Scan(&eid, &eType, &fVal, &tVal, &aType, &aRef, &created) == nil {
				timeline = append(timeline, map[string]any{
					"id":             eid,
					"type":           "event",
					"eventType":      eType,
					"fromValDisplay": nullStrPtr(fVal),
					"toValDisplay":   nullStrPtr(tVal),
					"authorType":     nullStrPtr(aType),
					"authorId":       nullInt64Ptr(aRef),
					"isAgent":        aType.String == "AGENT",
					"gmtCreate":      formatDBTime(created),
					"interactions":   []any{},
				})
			}
		}
		evRows.Close()
	}

	cmRows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, author_type, author_ref, content_md, COALESCE(gmt_create, '')
		 FROM workitem_comment WHERE tenant_id = ? AND source_type = 'WORKITEM' AND workitem_id = ? ORDER BY id ASC`,
		ec.WorkspaceID, id,
	)
	if err == nil {
		for cmRows.Next() {
			var cid, aRef int64
			var aType, body, created string
			if cmRows.Scan(&cid, &aType, &aRef, &body, &created) == nil {
				timeline = append(timeline, map[string]any{
					"id":           cid,
					"type":         "comment",
					"authorId":     aRef,
					"authorType":   aType,
					"isAgent":      aType == "AGENT",
					"content":      body,
					"gmtCreate":    formatDBTime(created),
					"interactions": []any{},
				})
			}
		}
		cmRows.Close()
	}
	return timeline, nil
}

func (e *Engine) toolGetWorkitemParticipants(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	vo, be := e.loadWorkitemVO(ctx, ec.WorkspaceID, id, ec.UserID)
	if be != nil {
		return nil, be
	}
	participants := make([]map[string]any, 0)
	creatorID, _ := vo["creatorId"].(int64)
	if creatorID > 0 {
		var uname string
		var nick sql.NullString
		if e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT username, nickname FROM user WHERE id = ?`, creatorID).Scan(&uname, &nick) == nil {
			disp := uname
			if nick.Valid && nick.String != "" {
				disp = nick.String
			}
			participants = append(participants, map[string]any{
				"userId":       creatorID,
				"targetType":   "HUMAN",
				"name":         disp,
				"displayId":    fmt.Sprintf("HUMAN:%d", creatorID),
				"role":         "CREATOR",
				"roleName":     "Creator",
				"isAgent":      false,
				"online":       true,
				"currentSquad": false,
			})
		}
	}
	if aType, _ := vo["assigneeType"].(*string); aType != nil && *aType == "AGENT" {
		if aRef, _ := vo["assigneeRef"].(*int64); aRef != nil && *aRef > 0 {
			var agName string
			_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT name FROM agent WHERE id = ?`, *aRef).Scan(&agName)
			participants = append(participants, map[string]any{
				"userId":       *aRef,
				"targetType":   "AGENT",
				"name":         agName,
				"displayId":    fmt.Sprintf("AGENT:%d", *aRef),
				"role":         "ASSIGNEE",
				"roleName":     "Assignee",
				"isAgent":      true,
				"online":       true,
				"currentSquad": true,
			})
		}
	}
	return participants, nil
}

func (e *Engine) toolGetWorkitemDeliveryProgress(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadWorkitemVO(ctx, ec.WorkspaceID, id, ec.UserID); be != nil {
		return nil, be
	}
	execs := make([]map[string]any, 0)
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, agent_id, executor_id, status, attempt, result_summary, error, COALESCE(gmt_create, '')
		 FROM dispatch WHERE tenant_id = ? AND workitem_id = ? AND is_deleted = 0 ORDER BY id ASC`,
		ec.WorkspaceID, id,
	)
	if err == nil {
		for rows.Next() {
			var did int64
			var agID, exID sql.NullInt64
			var st, created string
			var att int
			var sum, errMsg sql.NullString
			if rows.Scan(&did, &agID, &exID, &st, &att, &sum, &errMsg, &created) == nil {
				execs = append(execs, map[string]any{
					"dispatchId":    did,
					"agentId":       nullInt64Ptr(agID),
					"executorId":    nullInt64Ptr(exID),
					"status":        st,
					"attempt":       att,
					"resultSummary": nullStrPtr(sum),
					"error":         nullStrPtr(errMsg),
					"gmtCreate":     formatDBTime(created),
				})
			}
		}
		rows.Close()
	}
	var closed int
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COALESCE(closed, 0) FROM workitem_execution_control WHERE workitem_id = ?`, id).Scan(&closed)
	return map[string]any{
		"executions":      execs,
		"steps":           []any{},
		"agents":          []any{},
		"workflowPlan":    nil,
		"processGraph":    map[string]any{"nodes": []any{}, "edges": []any{}},
		"totalDurationMs": nil,
		"totalUsage":      nil,
		"closed":          closed == 1,
		"canReopen":       closed == 1,
	}, nil
}

// --- Group 3 Implementations (Documents, CLI Tokens & Artifact Exposure) ---

func (e *Engine) toolUploadWorkitemDocument(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	ownerID, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	sourceType := strings.ToUpper(strings.TrimSpace(argStr(args, "sourceType")))
	if sourceType == "" {
		sourceType = "WORKITEM"
	}
	filename, be := reqStr(args, "filename")
	if be != nil {
		return nil, be
	}
	cleanName := filepath.Base(strings.ReplaceAll(filename, "\\", "/"))
	var data []byte
	if b64 := strings.TrimSpace(argStr(args, "contentBase64")); b64 != "" {
		decoded, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
		data = decoded
	} else if _, hasMd := args["contentMd"]; hasMd {
		data = []byte(argStr(args, "contentMd"))
	} else {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}

	bucket := e.d.Config.ArtifactBucket
	if bucket == "" {
		bucket = "autowonder-local"
	}
	objKey := fmt.Sprintf("t/%d/docs/%s/%d/%s-%s", ec.WorkspaceID, strings.ToLower(sourceType), ownerID, uuid.NewString()[:8], cleanName)
	ossRef := bucket + "/" + objKey
	if e.d.Storage != nil {
		stored, err := e.d.Storage.Put(bucket, objKey, data)
		if err != nil {
			return nil, result.FromErrorDef(result.ErrStorageError, http.StatusInternalServerError)
		}
		ossRef = stored.OssRef
	}
	metaBytes, _ := json.Marshal(map[string]any{
		"sourcePath": argStr(args, "sourcePath"),
		"uploadedBy": ec.UserID,
	})
	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO artifact (tenant_id, source_type, workitem_id, name, type, oss_ref, size, meta_json, external_exposed, gmt_create)
		 VALUES (?, ?, ?, ?, 'REQUIREMENT_DOC', ?, ?, ?, 0, ?)`,
		ec.WorkspaceID, sourceType, ownerID, cleanName, ossRef, int64(len(data)), string(metaBytes), nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	artID, _ := res.LastInsertId()
	return map[string]any{
		"id":         artID,
		"workitemId": ownerID,
		"sourceType": sourceType,
		"name":       cleanName,
		"type":       "REQUIREMENT_DOC",
		"size":       int64(len(data)),
		"gmtCreate":  formatDBTime(nowStr),
	}, nil
}

func (e *Engine) toolWorkitemCliUploadToken(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	workitemID, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	var tenantID int64
	if err := e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT tenant_id FROM workitem WHERE id = ? AND is_deleted = 0`, workitemID).Scan(&tenantID); err != nil {
		return nil, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK)
	}
	if tenantID != ec.WorkspaceID {
		return nil, result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden)
	}
	var signed string
	var err error
	purpose := cliUploadPurpose
	var wiScope *int64
	if ec.ExecutionScope != nil {
		purpose = cliUploadTurnPurpose
		wiCopy := workitemID
		wiScope = &wiCopy
		signed, err = e.d.JWT.SignConversationTurn(ec.UserID, ec.WorkspaceID, purpose, *ec.ExecutionScope, wiScope, cliTokenTTLSeconds)
	} else {
		signed, err = e.d.JWT.SignUserPurpose(ec.UserID, purpose, cliTokenTTLSeconds)
	}
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	tok := cliUploadTokenPrefix + signed
	if e.d.KV != nil {
		recBytes, _ := json.Marshal(cliTokenKVRecord{
			UserID:      ec.UserID,
			WorkspaceID: ec.WorkspaceID,
			WorkitemID:  wiScope,
			Purpose:     purpose,
		})
		e.d.KV.Set("aw:cli:upload:"+tok, string(recBytes), time.Duration(cliTokenTTLSeconds)*time.Second)
	}
	baseURL := effectivePublicBaseURL(ctx, e.d)
	rtVer := effectiveRuntimeVersion(e.d)
	pkgSpec := "@autowonder/cli@" + rtVer
	expAt := time.Now().UTC().Add(time.Duration(cliTokenTTLSeconds) * time.Second).Format(time.RFC3339)
	return map[string]any{
		"token":            tok,
		"tokenType":        "Bearer",
		"expiresInSeconds": cliTokenTTLSeconds,
		"expiresAt":        expAt,
		"serverUrl":        baseURL,
		"runtimeVersion":   rtVer,
		"tokenEnvName":     cliUploadEnvName,
		"command": fmt.Sprintf("export %s='%s'\n\nnpx -y %s workitem upload \\\n  --server-url '%s' \\\n  --workitem-id %d \\\n  --file <filepath-1> \\\n  --json",
			cliUploadEnvName, tok, pkgSpec, baseURL, workitemID),
		"powershellCommand": fmt.Sprintf("$env:%s='%s'\n\nnpx -y %s workitem upload `\n  --server-url '%s' `\n  --workitem-id %d `\n  --file <filepath-1> `\n  --json",
			cliUploadEnvName, tok, pkgSpec, baseURL, workitemID),
		"supportedExtensions": []string{"*"},
		"maxFiles":            10,
		"maxFileSizeBytes":    int64(5 * 1024 * 1024),
		"maxTotalSizeBytes":   int64(20 * 1024 * 1024),
	}, nil
}

func (e *Engine) toolWorkitemCliDownloadToken(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	workitemID, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	var tenantID int64
	if err := e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT tenant_id FROM workitem WHERE id = ? AND is_deleted = 0`, workitemID).Scan(&tenantID); err != nil {
		return nil, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK)
	}
	if tenantID != ec.WorkspaceID {
		return nil, result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden)
	}
	var signed string
	var err error
	purpose := cliDownloadPurpose
	var wiScope *int64
	if ec.ExecutionScope != nil {
		purpose = cliDownloadTurnPurpose
		wiCopy := workitemID
		wiScope = &wiCopy
		signed, err = e.d.JWT.SignConversationTurn(ec.UserID, ec.WorkspaceID, purpose, *ec.ExecutionScope, wiScope, cliTokenTTLSeconds)
	} else {
		signed, err = e.d.JWT.SignUserPurpose(ec.UserID, purpose, cliTokenTTLSeconds)
	}
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	tok := cliDownloadTokenPrefix + signed
	if e.d.KV != nil {
		recBytes, _ := json.Marshal(cliTokenKVRecord{
			UserID:      ec.UserID,
			WorkspaceID: ec.WorkspaceID,
			WorkitemID:  wiScope,
			Purpose:     purpose,
		})
		e.d.KV.Set("aw:cli:download:"+tok, string(recBytes), time.Duration(cliTokenTTLSeconds)*time.Second)
	}
	baseURL := effectivePublicBaseURL(ctx, e.d)
	rtVer := effectiveRuntimeVersion(e.d)
	pkgSpec := "@autowonder/cli@" + rtVer
	expAt := time.Now().UTC().Add(time.Duration(cliTokenTTLSeconds) * time.Second).Format(time.RFC3339)
	return map[string]any{
		"token":            tok,
		"tokenType":        "Bearer",
		"expiresInSeconds": cliTokenTTLSeconds,
		"expiresAt":        expAt,
		"serverUrl":        baseURL,
		"runtimeVersion":   rtVer,
		"tokenEnvName":     cliDownloadEnvName,
		"command": fmt.Sprintf("export %s='%s'\n\nnpx -y %s workitem download \\\n  --server-url '%s' \\\n  --workitem-id %d \\\n  --file <name-or-id> \\\n  --output-dir <dir> \\\n  --json",
			cliDownloadEnvName, tok, pkgSpec, baseURL, workitemID),
		"powershellCommand": fmt.Sprintf("$env:%s='%s'\n\nnpx -y %s workitem download `\n  --server-url '%s' `\n  --workitem-id %d `\n  --file <name-or-id> `\n  --output-dir <dir> `\n  --json",
			cliDownloadEnvName, tok, pkgSpec, baseURL, workitemID),
		"supportedExtensions": []string{"*"},
	}, nil
}

func (e *Engine) toolListWorkitemDocuments(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	ownerID, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	sourceType := strings.ToUpper(strings.TrimSpace(argStr(args, "sourceType")))
	if sourceType == "" {
		sourceType = "WORKITEM"
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, name, type, COALESCE(size, 0), COALESCE(gmt_create, '')
		 FROM artifact
		 WHERE tenant_id = ? AND source_type = ? AND workitem_id = ? AND type = 'REQUIREMENT_DOC'
		 ORDER BY id ASC`,
		ec.WorkspaceID, sourceType, ownerID,
	)
	if err != nil {
		return []map[string]any{}, nil
	}
	defer rows.Close()
	list := make([]map[string]any, 0)
	for rows.Next() {
		var aid, sz int64
		var nm, tp, created string
		if rows.Scan(&aid, &nm, &tp, &sz, &created) == nil {
			list = append(list, map[string]any{
				"id":         aid,
				"workitemId": ownerID,
				"sourceType": sourceType,
				"name":       nm,
				"type":       tp,
				"size":       sz,
				"gmtCreate":  formatDBTime(created),
			})
		}
	}
	return list, nil
}

func (e *Engine) toolDeleteWorkitemDocument(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	ownerID, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	artID, be := reqInt64(args, "artifactId")
	if be != nil {
		return nil, be
	}
	sourceType := strings.ToUpper(strings.TrimSpace(argStr(args, "sourceType")))
	if sourceType == "" {
		sourceType = "WORKITEM"
	}
	var ossRef sql.NullString
	if err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT oss_ref FROM artifact WHERE id = ? AND tenant_id = ? AND source_type = ? AND workitem_id = ?`,
		artID, ec.WorkspaceID, sourceType, ownerID,
	).Scan(&ossRef); err != nil {
		return nil, result.FromErrorDef(result.ErrArtifactNotFound, http.StatusOK)
	}
	if ossRef.Valid && e.d.Storage != nil {
		_ = e.d.Storage.Delete(ossRef.String)
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`DELETE FROM artifact WHERE id = ? AND tenant_id = ? AND source_type = ? AND workitem_id = ?`,
		artID, ec.WorkspaceID, sourceType, ownerID,
	)
	return map[string]any{"deleted": true}, nil
}

func (e *Engine) toolExposeWorkitemArtifact(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	wiID, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	var shareTok sql.NullString
	if err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT external_share_token FROM workitem WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		wiID, ec.WorkspaceID,
	).Scan(&shareTok); err != nil {
		return nil, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK)
	}
	tokenStr := ""
	if shareTok.Valid && strings.TrimSpace(shareTok.String) != "" {
		tokenStr = shareTok.String
	} else {
		buf := make([]byte, 32)
		_, _ = io.ReadFull(rand.Reader, buf)
		tokenStr = shareTokenPrefix + base64.RawURLEncoding.EncodeToString(buf)
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE workitem SET external_share_token = ? WHERE id = ? AND tenant_id = ?`, tokenStr, wiID, ec.WorkspaceID)
	}
	baseURL := effectivePublicBaseURL(ctx, e.d)
	dirURL := fmt.Sprintf("%s/api/share/workitems/%s", baseURL, tokenStr)

	artIDPtr, be := optInt64(args, "artifactId")
	if be != nil {
		return nil, be
	}
	if artIDPtr != nil && *artIDPtr > 0 {
		var nm, tp string
		if err := e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT name, type FROM artifact WHERE id = ? AND tenant_id = ? AND workitem_id = ?`,
			*artIDPtr, ec.WorkspaceID, wiID,
		).Scan(&nm, &tp); err != nil {
			return nil, result.FromErrorDef(result.ErrArtifactNotFound, http.StatusOK)
		}
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE artifact SET external_exposed = 1 WHERE id = ? AND tenant_id = ?`, *artIDPtr, ec.WorkspaceID)
		return map[string]any{
			"status":       "SHARED",
			"artifactId":   *artIDPtr,
			"name":         nm,
			"type":         tp,
			"artifactUrl":  fmt.Sprintf("%s/artifacts/%d", dirURL, *artIDPtr),
			"directoryUrl": dirURL,
		}, nil
	}

	nm, be := reqStr(args, "name")
	if be != nil {
		return nil, be
	}
	sha, be := reqStr(args, "sha256")
	if be != nil {
		return nil, be
	}
	dispID := ec.DispatchID
	if dp, _ := optInt64(args, "dispatchId"); dp != nil && *dp > 0 {
		dispID = *dp
	}
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO artifact_share_request (tenant_id, workitem_id, dispatch_id, name, sha256, status, gmt_create)
		 VALUES (?, ?, ?, ?, ?, 'PENDING', ?)`,
		ec.WorkspaceID, wiID, dispID, nm, sha, nowSQL(),
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	reqID, _ := res.LastInsertId()
	return map[string]any{
		"requestId":    reqID,
		"status":       "PENDING",
		"sha256":       sha,
		"name":         nm,
		"artifactUrl":  fmt.Sprintf("%s/requests/%d", dirURL, reqID),
		"directoryUrl": dirURL,
	}, nil
}
