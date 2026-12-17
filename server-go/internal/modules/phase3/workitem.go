package phase3

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/authctx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/db"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/i18n"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const (
	maxTagsPerWorkitem        = 50
	maxTagLength              = 64
	maxTagOptions             = 200
	maxTagConditions          = 30
	maxTagConditionsRawLen    = 4000
	maxTransitionReasonLength = 500
	outOfTemplateWarningZh    = "该流转不在模板推荐范围内"
	stuckThresholdMillis      = 3600000
)

type WorkitemOriginVO struct {
	Type              string  `json:"type"`
	ID                int64   `json:"id"`
	ScheduledTaskID   *int64  `json:"scheduledTaskId,omitempty"`
	ScheduledTaskName *string `json:"scheduledTaskName,omitempty"`
}

type WorkitemVO struct {
	ID                        int64              `json:"id"`
	WorkType                  string             `json:"workType"`
	Title                     string             `json:"title"`
	ExecutionStatus           *string            `json:"executionStatus"`
	ContentMd                 *string            `json:"contentMd"`
	TemplateID                *int64             `json:"templateId"`
	StatusNodeID              *int64             `json:"statusNodeId"`
	StatusName                *string            `json:"statusName"`
	StatusLabelKey            *string            `json:"statusLabelKey"`
	StatusCategory            string             `json:"statusCategory"`
	TransitionWarning         *string            `json:"transitionWarning"`
	TransitionWarningCode     *string            `json:"transitionWarningCode"`
	SdlcID                    *int64             `json:"sdlcId"`
	SdlcName                  *string            `json:"sdlcName"`
	AssigneeType              *string            `json:"assigneeType"`
	AssigneeRef               *int64             `json:"assigneeRef"`
	AssigneeName              *string            `json:"assigneeName"`
	AssigneeDisplayName       *string            `json:"assigneeDisplayName"`
	RoundStartedAt            *string            `json:"roundStartedAt"`
	RoundEndedAt              *string            `json:"roundEndedAt"`
	AssigneeSquadName         *string            `json:"assigneeSquadName"`
	CreatorID                 *int64             `json:"creatorId"`
	CreatorName               *string            `json:"creatorName"`
	CreatorDisplayName        *string            `json:"creatorDisplayName"`
	Priority                  int                `json:"priority"`
	Version                   int                `json:"version"`
	GmtCreate                 string             `json:"gmtCreate"`
	GmtModified               string             `json:"gmtModified"`
	DeletedAt                 *string            `json:"deletedAt"`
	Health                    string             `json:"health"`
	HealthReason              *string            `json:"healthReason"`
	HealthStalledMinutes      *int64             `json:"healthStalledMinutes"`
	PendingDecision           bool               `json:"pendingDecision"`
	SourceType                string             `json:"sourceType"`
	SourceProvider            *string            `json:"sourceProvider"`
	SourceURL                 *string            `json:"sourceUrl"`
	DuplicateWarnings         []DuplicateMatchVO `json:"duplicateWarnings,omitempty"`
	DuplicateWarningTotal     *int64             `json:"duplicateWarningTotal,omitempty"`
	DuplicateWarningTruncated *bool              `json:"duplicateWarningTruncated,omitempty"`
	Deletable                 bool               `json:"deletable"`
	DeletableReason           *string            `json:"deletableReason"`
	Origin                    *WorkitemOriginVO  `json:"origin"`
	ExternalCollaboration     any                `json:"externalCollaboration"`
	SourceCreator             any                `json:"sourceCreator"`
	ScheduledStartAt          *string            `json:"scheduledStartAt"`
	ScheduledStartTriggeredAt *string            `json:"scheduledStartTriggeredAt"`
	ScheduledPhase            *string            `json:"scheduledPhase"`
	Tags                      []string           `json:"tags"`
	Watched                   *bool              `json:"watched"`
	MyLastCommentAt           *string            `json:"myLastCommentAt"`
}

type CommentVO struct {
	ID         int64   `json:"id"`
	WorkitemID int64   `json:"workitemId"`
	AuthorType string  `json:"authorType"`
	AuthorRef  int64   `json:"authorRef"`
	ContentMd  *string `json:"contentMd"`
	GmtCreate  string  `json:"gmtCreate"`
}

type EventVO struct {
	ID               int64   `json:"id"`
	EventType        string  `json:"eventType"`
	FromVal          *string `json:"fromVal"`
	ToVal            *string `json:"toVal"`
	ActorType        *string `json:"actorType"`
	ActorRef         *int64  `json:"actorRef"`
	ActorName        *string `json:"actorName"`
	ActorDisplayName *string `json:"actorDisplayName"`
	FromValDisplay   *string `json:"fromValDisplay"`
	ToValDisplay     *string `json:"toValDisplay"`
	DetailJSON       *string `json:"detailJson"`
	GmtCreate        string  `json:"gmtCreate"`
}

type CommentInteractionVO struct {
	ID            int64   `json:"id"`
	TargetAgentID int64   `json:"targetAgentId"`
	AgentName     *string `json:"agentName"`
	DispatchID    *int64  `json:"dispatchId"`
	Status        string  `json:"status"`
	Error         *string `json:"error"`
}

type TimelineItemVO struct {
	ID                       int64                  `json:"id"`
	Type                     string                 `json:"type"`
	AuthorID                 *int64                 `json:"authorId"`
	AuthorName               *string                `json:"authorName"`
	AuthorType               *string                `json:"authorType"`
	IsAgent                  bool                   `json:"isAgent"`
	Content                  *string                `json:"content"`
	EventType                *string                `json:"eventType"`
	FromValDisplay           *string                `json:"fromValDisplay"`
	ToValDisplay             *string                `json:"toValDisplay"`
	OperatorDisplayName      *string                `json:"operatorDisplayName"`
	Note                     *string                `json:"note,omitempty"`
	ExecutionControl         any                    `json:"executionControl,omitempty"`
	DeliveryControl          any                    `json:"deliveryControl,omitempty"`
	GmtCreate                string                 `json:"gmtCreate"`
	SourceProvider           *string                `json:"sourceProvider"`
	SourceExternalWorkitemID *string                `json:"sourceExternalWorkitemId"`
	SourceExternalURL        *string                `json:"sourceExternalUrl"`
	Interactions             []CommentInteractionVO `json:"interactions"`
}

type ParticipantVO struct {
	UserID         int64   `json:"userId"`
	TargetType     string  `json:"targetType"`
	Name           string  `json:"name"`
	DisplayID      string  `json:"displayId"`
	Role           string  `json:"role"`
	RoleName       string  `json:"roleName"`
	IsAgent        bool    `json:"isAgent"`
	Online         bool    `json:"online"`
	Status         *string `json:"status"`
	ExecutorStatus *string `json:"executorStatus"`
	SquadName      *string `json:"squadName"`
	CurrentSquad   bool    `json:"currentSquad"`
}

type WatchStateVO struct {
	WorkitemID   int64 `json:"workitemId"`
	Watched      bool  `json:"watched"`
	WatcherCount int   `json:"watcherCount"`
}

type SubStepVO struct {
	FallbackCode string `json:"fallbackCode"`
	Name         string `json:"name"`
	Status       string `json:"status"`
}

type DispatchAttemptVO struct {
	DispatchID   int64       `json:"dispatchId"`
	AgentID      int64       `json:"agentId"`
	AgentName    *string     `json:"agentName"`
	StepID       *int64      `json:"stepId"`
	StepName     *string     `json:"stepName"`
	ExecutorID   *int64      `json:"executorId"`
	ExecutorName *string     `json:"executorName"`
	Attempt      int         `json:"attempt"`
	Status       string      `json:"status"`
	Error        *string     `json:"error"`
	StartedAt    string      `json:"startedAt"`
	UpdatedAt    string      `json:"updatedAt"`
	DurationMs   int64       `json:"durationMs"`
	SubSteps     []SubStepVO `json:"subSteps"`
}

type DeliveryStepVO struct {
	StepID            int64               `json:"stepId"`
	StepKey           *string             `json:"stepKey"`
	Name              string              `json:"name"`
	Status            string              `json:"status"`
	ExecutionStatus   *string             `json:"executionStatus"`
	CurrentDispatchID *int64              `json:"currentDispatchId"`
	AgentName         *string             `json:"agentName"`
	ExecutorID        *int64              `json:"executorId"`
	ExecutorName      *string             `json:"executorName"`
	Error             *string             `json:"error"`
	SubSteps          []SubStepVO         `json:"subSteps"`
	Attempts          []DispatchAttemptVO `json:"attempts"`
}

type AgentDeliveryProgressVO struct {
	AgentID   int64            `json:"agentId"`
	AgentName *string          `json:"agentName"`
	RoleCode  *string          `json:"roleCode"`
	RoleName  *string          `json:"roleName"`
	Status    string           `json:"status"`
	Steps     []DeliveryStepVO `json:"steps"`
	Duration  int64            `json:"durationMs"`
}

type ProcessGraphNodeVO struct {
	Key        string  `json:"key"`
	DispatchID *int64  `json:"dispatchId,omitempty"`
	AgentID    *int64  `json:"agentId,omitempty"`
	AgentName  *string `json:"agentName,omitempty"`
	StepID     *int64  `json:"stepId,omitempty"`
	StepName   *string `json:"stepName,omitempty"`
	Status     string  `json:"status"`
	StartedAt  *string `json:"startedAt,omitempty"`
	DurationMs *int64  `json:"durationMs,omitempty"`
	Error      *string `json:"error,omitempty"`
}

type ProcessGraphEdgeVO struct {
	SourceKey        string `json:"sourceKey"`
	TargetKey        string `json:"targetKey"`
	Type             string `json:"type"`
	SourceDispatchID *int64 `json:"sourceDispatchId,omitempty"`
	TargetDispatchID *int64 `json:"targetDispatchId,omitempty"`
	CommentID        *int64 `json:"commentId,omitempty"`
	Label            string `json:"label"`
}

type ProcessGraphVO struct {
	Nodes []ProcessGraphNodeVO `json:"nodes"`
	Edges []ProcessGraphEdgeVO `json:"edges"`
}

type DeliveryProgressVO struct {
	Executions       []DispatchAttemptVO       `json:"executions"`
	Steps            []DeliveryStepVO          `json:"steps"`
	Agents           []AgentDeliveryProgressVO `json:"agents"`
	WorkflowPlan     any                       `json:"workflowPlan"`
	ProcessGraph     ProcessGraphVO            `json:"processGraph"`
	TotalDurationMs  int64                     `json:"totalDurationMs"`
	TotalUsage       any                       `json:"totalUsage"`
	Closed           bool                      `json:"closed"`
	CanReopen        bool                      `json:"canReopen"`
	ReopenReasonKey  *string                   `json:"reopenReasonKey"`
	ReopenReasonArgs []string                  `json:"reopenReasonArgs"`
}

type workitemRow struct {
	ID                        int64
	TenantID                  int64
	OriginType                sql.NullString
	OriginID                  sql.NullInt64
	WorkType                  string
	Title                     string
	ContentMd                 sql.NullString
	TemplateID                sql.NullInt64
	StatusNodeID              sql.NullInt64
	SdlcID                    sql.NullInt64
	CurrentStepID             sql.NullInt64
	AssigneeType              sql.NullString
	AssigneeRef               sql.NullInt64
	AssignOperatorID          sql.NullInt64
	Priority                  int
	GmtCreate                 string
	GmtModified               string
	CreatorID                 sql.NullInt64
	ModifierID                sql.NullInt64
	IsDeleted                 int
	DeletedAt                 sql.NullString
	Version                   int
	ScheduledStartAt          sql.NullString
	ScheduledStartTriggeredAt sql.NullString
	Tags                      sql.NullString
	ExternalShareToken        sql.NullString
}

const workitemSelectCols = `id, tenant_id, origin_type, origin_id, work_type, title, content_md, template_id, status_node_id, sdlc_id, current_step_id, assignee_type, assignee_ref, assign_operator_id, priority, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted, deleted_at, version, scheduled_start_at, scheduled_start_triggered_at, tags, external_share_token`

func scanWorkitemRow(scanner interface{ Scan(dest ...any) error }) (*workitemRow, error) {
	var w workitemRow
	err := scanner.Scan(
		&w.ID, &w.TenantID, &w.OriginType, &w.OriginID, &w.WorkType, &w.Title, &w.ContentMd,
		&w.TemplateID, &w.StatusNodeID, &w.SdlcID, &w.CurrentStepID, &w.AssigneeType, &w.AssigneeRef,
		&w.AssignOperatorID, &w.Priority, &w.GmtCreate, &w.GmtModified, &w.CreatorID, &w.ModifierID,
		&w.IsDeleted, &w.DeletedAt, &w.Version, &w.ScheduledStartAt, &w.ScheduledStartTriggeredAt,
		&w.Tags, &w.ExternalShareToken,
	)
	if err != nil {
		return nil, err
	}
	return &w, nil
}

func loadActiveWorkitem(ctx context.Context, d *app.Deps, id int64) (*workitemRow, error) {
	row := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT `+workitemSelectCols+` FROM workitem WHERE id = ? AND is_deleted = 0`, id)
	w, err := scanWorkitemRow(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return w, err
}

func loadWorkitemIncludingDeleted(ctx context.Context, d *app.Deps, id int64) (*workitemRow, error) {
	row := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT `+workitemSelectCols+` FROM workitem WHERE id = ?`, id)
	w, err := scanWorkitemRow(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return w, err
}

func ensureDefaultStatusTemplateAndInitNode(ctx context.Context, d *app.Deps, tenantID int64, workType string, actorID int64) (templateID int64, initNodeID int64, initNodeCode string, be *result.BizError) {
	wt := strings.ToUpper(strings.TrimSpace(workType))
	if wt != "REQ" && wt != "TASK" && wt != "BUG" {
		return 0, 0, "", result.FromErrorDef(result.ErrWorkTypeInvalid, http.StatusOK)
	}
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM status_template WHERE tenant_id = ? AND work_type = ? AND is_default = 1 AND is_deleted = 0 ORDER BY id ASC LIMIT 1`,
		tenantID, wt,
	).Scan(&templateID)
	if err != nil {
		err = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id FROM status_template WHERE tenant_id = ? AND work_type = ? AND is_deleted = 0 ORDER BY id ASC LIMIT 1`,
			tenantID, wt,
		).Scan(&templateID)
	}
	if err != nil || templateID == 0 {
		tplName := "默认" + wt + "状态模版"
		res, insErr := d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO status_template (tenant_id, work_type, name, is_default, creator_id, modifier_id, is_deleted, version)
			 VALUES (?, ?, ?, 1, ?, ?, 0, 0)`,
			tenantID, wt, tplName, actorID, actorID,
		)
		if insErr != nil {
			return 0, 0, "", result.FromErrorDef(result.ErrStatusTemplateNotFound, http.StatusOK)
		}
		templateID, _ = res.LastInsertId()
		seedNodes := []struct {
			code     string
			name     string
			labelKey string
			category string
			sortOrd  int
		}{
			{"new", "待处理", "status.node.new", "INIT", 10},
			{"in_progress", "进行中", "status.node.in_progress", "IN_PROGRESS", 20},
			{"done", "已完成", "status.node.done", "DONE", 30},
			{"canceled", "已取消", "status.node.canceled", "CANCELED", 40},
		}
		nodeIDs := make([]int64, 0, len(seedNodes))
		for _, sn := range seedNodes {
			nr, nErr := d.Store.Conn(ctx).ExecContext(
				ctx,
				`INSERT INTO status_node (tenant_id, template_id, code, name, system_label_key, category, sort)
				 VALUES (?, ?, ?, ?, ?, ?, ?)`,
				tenantID, templateID, sn.code, sn.name, sn.labelKey, sn.category, sn.sortOrd,
			)
			if nErr == nil {
				nid, _ := nr.LastInsertId()
				nodeIDs = append(nodeIDs, nid)
			}
		}
		for i := 0; i < len(nodeIDs); i++ {
			for j := 0; j < len(nodeIDs); j++ {
				if i == j {
					continue
				}
				_, _ = d.Store.Conn(ctx).ExecContext(
					ctx,
					`INSERT INTO status_transition (tenant_id, template_id, from_node_id, to_node_id, name)
					 VALUES (?, ?, ?, ?, ?)`,
					tenantID, templateID, nodeIDs[i], nodeIDs[j], "流转",
				)
			}
		}
	}

	err = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, code FROM status_node WHERE template_id = ? AND category = 'INIT' ORDER BY sort ASC, id ASC LIMIT 1`,
		templateID,
	).Scan(&initNodeID, &initNodeCode)
	if err != nil || initNodeID == 0 {
		nr, nErr := d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO status_node (tenant_id, template_id, code, name, system_label_key, category, sort)
			 VALUES (?, ?, 'new', '待处理', 'status.node.new', 'INIT', 10)`,
			tenantID, templateID,
		)
		if nErr != nil {
			return 0, 0, "", result.FromErrorDef(result.ErrStatusTemplateNotFound, http.StatusOK)
		}
		initNodeID, _ = nr.LastInsertId()
		initNodeCode = "new"
	}
	return templateID, initNodeID, initNodeCode, nil
}

func writeWorkitemEvent(ctx context.Context, d *app.Deps, tenantID, workitemID int64, eventType string, fromVal, toVal *string, actorType string, actorRef *int64, detailJSON *string) int64 {
	var fromArg, toArg, actorTypeArg, actorRefArg, detailArg any
	if fromVal != nil {
		fromArg = *fromVal
	}
	if toVal != nil {
		toArg = *toVal
	}
	if actorType != "" {
		actorTypeArg = actorType
	}
	if actorRef != nil {
		actorRefArg = *actorRef
	}
	if detailJSON != nil {
		detailArg = *detailJSON
	}
	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO workitem_event (tenant_id, workitem_id, event_type, from_val, to_val, actor_type, actor_ref, detail_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		tenantID, workitemID, eventType, fromArg, toArg, actorTypeArg, actorRefArg, detailArg,
	)
	if err != nil {
		return 0
	}
	id, _ := res.LastInsertId()
	return id
}

func resolveActorName(ctx context.Context, d *app.Deps, actorType string, actorRef int64) string {
	if actorRef <= 0 {
		return ""
	}
	switch strings.ToUpper(actorType) {
	case "AGENT":
		var name string
		if err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT name FROM agent WHERE id = ?`, actorRef).Scan(&name); err == nil {
			return name
		}
	case "HUMAN":
		var username string
		var nick, delUser sql.NullString
		var isDel int
		if err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT username, nickname, is_deleted, deleted_username FROM user WHERE id = ?`, actorRef).Scan(&username, &nick, &isDel, &delUser); err == nil {
			if nick.Valid && strings.TrimSpace(nick.String) != "" {
				return strings.TrimSpace(nick.String)
			}
			if isDel == 1 && delUser.Valid && strings.TrimSpace(delUser.String) != "" {
				return strings.TrimSpace(delUser.String)
			}
			return username
		}
	}
	return ""
}

func resolveActorDisplayName(ctx context.Context, d *app.Deps, actorType string, actorRef int64) string {
	if actorRef <= 0 {
		return ""
	}
	name := resolveActorName(ctx, d, actorType, actorRef)
	if strings.TrimSpace(name) == "" {
		return strconv.FormatInt(actorRef, 10)
	}
	return fmt.Sprintf("%s(%d)", name, actorRef)
}

func parseTagsSlice(raw sql.NullString) []string {
	if !raw.Valid || strings.TrimSpace(raw.String) == "" {
		return []string{}
	}
	var out []string
	if err := json.Unmarshal([]byte(raw.String), &out); err != nil || out == nil {
		return []string{}
	}
	return out
}

func isDispatchTerminal(status string) bool {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "SUCCEEDED", "FAILED", "TIMEOUT", "CANCELED":
		return true
	default:
		return false
	}
}

func isDispatchActiveForDelete(status string) bool {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "PACKAGING", "DISPATCHED", "ACKED", "RUNNING":
		return true
	default:
		return false
	}
}

func classifyWorkitemStatus(nodeCategory, assigneeType string, assigneeRef sql.NullInt64, dispatches []dispatchLite, pendingHumanReq bool) string {
	cat := strings.ToUpper(strings.TrimSpace(nodeCategory))
	if cat == "CANCELED" {
		return "CANCELED"
	}
	if cat == "DONE" {
		return "DONE"
	}
	started := false
	active := false
	for _, dp := range dispatches {
		st := strings.ToUpper(strings.TrimSpace(dp.Status))
		if st != "" && st != "PENDING" && st != "PACKAGING" {
			started = true
			if !isDispatchTerminal(st) {
				active = true
			}
		}
	}
	isHuman := strings.EqualFold(assigneeType, "HUMAN") && assigneeRef.Valid && assigneeRef.Int64 > 0
	decisionAssignee := pendingHumanReq || isHuman || (strings.EqualFold(assigneeType, "EXTERNAL") && !active)
	inFlight := cat == "INIT" || cat == "IN_PROGRESS"
	if inFlight && decisionAssignee && started {
		return "PENDING_DECISION"
	}
	if active || cat == "IN_PROGRESS" {
		return "IN_PROGRESS"
	}
	return "NEW"
}

type dispatchLite struct {
	ID          int64
	AgentID     int64
	SdlcStepID  sql.NullInt64
	ExecutorID  sql.NullInt64
	Attempt     int
	Status      string
	Error       sql.NullString
	ResumeMode  sql.NullString
	IdempKey    string
	ResultSum   sql.NullString
	ResumeFrom  sql.NullInt64
	DelivSource sql.NullInt64
	GmtCreate   string
	GmtModified string
}

func listWorkitemDispatches(ctx context.Context, d *app.Deps, tenantID, workitemID int64) []dispatchLite {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, agent_id, sdlc_step_id, executor_id, attempt, status, error, resume_mode, idempotency_key, result_summary, resume_from_dispatch_id, delivery_source_dispatch_id, gmt_create, gmt_modified
		 FROM dispatch WHERE tenant_id = ? AND source_type = 'WORKITEM' AND workitem_id = ? AND is_deleted = 0 ORDER BY id ASC`,
		tenantID, workitemID,
	)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []dispatchLite
	for rows.Next() {
		var dp dispatchLite
		if err := rows.Scan(&dp.ID, &dp.AgentID, &dp.SdlcStepID, &dp.ExecutorID, &dp.Attempt, &dp.Status, &dp.Error, &dp.ResumeMode, &dp.IdempKey, &dp.ResultSum, &dp.ResumeFrom, &dp.DelivSource, &dp.GmtCreate, &dp.GmtModified); err == nil {
			out = append(out, dp)
		}
	}
	return out
}

func buildWorkitemVO(ctx context.Context, d *app.Deps, w *workitemRow, includeRecycledDeletedAt bool) WorkitemVO {
	vo := WorkitemVO{
		ID:                        w.ID,
		WorkType:                  w.WorkType,
		Title:                     w.Title,
		ContentMd:                 nullStrPtr(w.ContentMd),
		TemplateID:                nullInt64Ptr(w.TemplateID),
		StatusNodeID:              nullInt64Ptr(w.StatusNodeID),
		SdlcID:                    nullInt64Ptr(w.SdlcID),
		AssigneeType:              nullStrPtr(w.AssigneeType),
		AssigneeRef:               nullInt64Ptr(w.AssigneeRef),
		CreatorID:                 nullInt64Ptr(w.CreatorID),
		Priority:                  w.Priority,
		Version:                   w.Version,
		GmtCreate:                 formatDBTime(w.GmtCreate),
		GmtModified:               formatDBTime(w.GmtModified),
		Health:                    "OK",
		SourceType:                "NATIVE",
		Deletable:                 true,
		ScheduledStartAt:          formatNullTimePtr(w.ScheduledStartAt),
		ScheduledStartTriggeredAt: formatNullTimePtr(w.ScheduledStartTriggeredAt),
		Tags:                      parseTagsSlice(w.Tags),
	}
	if includeRecycledDeletedAt {
		vo.DeletedAt = formatNullTimePtr(w.DeletedAt)
	}
	if w.CreatorID.Valid {
		cn := resolveActorName(ctx, d, "HUMAN", w.CreatorID.Int64)
		if cn != "" {
			vo.CreatorName = &cn
		}
		cdn := resolveActorDisplayName(ctx, d, "HUMAN", w.CreatorID.Int64)
		if cdn != "" {
			vo.CreatorDisplayName = &cdn
		}
	}
	if w.AssigneeType.Valid && w.AssigneeRef.Valid {
		an := resolveActorName(ctx, d, w.AssigneeType.String, w.AssigneeRef.Int64)
		if an != "" {
			vo.AssigneeName = &an
		}
		adn := resolveActorDisplayName(ctx, d, w.AssigneeType.String, w.AssigneeRef.Int64)
		if adn != "" {
			vo.AssigneeDisplayName = &adn
		}
	}

	var nodeCategory string
	if w.StatusNodeID.Valid {
		var sName string
		var sLabel sql.NullString
		if err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT name, system_label_key, category FROM status_node WHERE id = ?`, w.StatusNodeID.Int64).Scan(&sName, &sLabel, &nodeCategory); err == nil {
			vo.StatusName = &sName
			vo.StatusLabelKey = nullStrPtr(sLabel)
		}
	}
	if w.SdlcID.Valid {
		var sdlcName string
		if err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT name FROM sdlc WHERE id = ?`, w.SdlcID.Int64).Scan(&sdlcName); err == nil {
			vo.SdlcName = &sdlcName
		}
	}
	if w.OriginType.Valid && w.OriginID.Valid {
		orig := &WorkitemOriginVO{Type: w.OriginType.String, ID: w.OriginID.Int64}
		if w.OriginType.String == "SCHEDULED_TASK_RUN" {
			var stID int64
			var stName string
			if err := d.Store.Conn(ctx).QueryRowContext(
				ctx,
				`SELECT t.id, t.name FROM scheduled_task_run r JOIN scheduled_task t ON t.id = r.scheduled_task_id
				 WHERE r.workspace_id = ? AND r.id = ?`,
				w.TenantID, w.OriginID.Int64,
			).Scan(&stID, &stName); err == nil {
				orig.ScheduledTaskID = &stID
				orig.ScheduledTaskName = &stName
			}
		}
		vo.Origin = orig
	}

	dispatches := listWorkitemDispatches(ctx, d, w.TenantID, w.ID)
	var latest *dispatchLite
	if len(dispatches) > 0 {
		latest = &dispatches[len(dispatches)-1]
		st := latest.Status
		vo.ExecutionStatus = &st
	}

	var extProv, extURL sql.NullString
	var extCount int
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM external_workitem_link WHERE tenant_id = ? AND workitem_id = ?`, w.TenantID, w.ID).Scan(&extCount)
	if extCount > 0 {
		vo.SourceType = "EXTERNAL"
		vo.Deletable = false
		reason := result.ErrWorkitemExternalNoDelete.DefaultZh
		vo.DeletableReason = &reason
		if err := d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT provider, external_url FROM external_workitem_link WHERE tenant_id = ? AND workitem_id = ? ORDER BY CASE WHEN provider = 'AONE' THEN 0 ELSE 1 END, id ASC LIMIT 1`,
			w.TenantID, w.ID,
		).Scan(&extProv, &extURL); err == nil {
			vo.SourceProvider = nullStrPtr(extProv)
			vo.SourceURL = nullStrPtr(extURL)
		}
	} else {
		for _, dp := range dispatches {
			if isDispatchActiveForDelete(dp.Status) {
				vo.Deletable = false
				reason := result.ErrWorkitemRunningNoDelete.DefaultZh
				vo.DeletableReason = &reason
				break
			}
		}
	}

	var pendingReqCount int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM dispatch_request dr JOIN dispatch dp ON dp.id = dr.dispatch_id
		 WHERE dr.tenant_id = ? AND dp.workitem_id = ? AND dr.status = 'PENDING'`,
		w.TenantID, w.ID,
	).Scan(&pendingReqCount)
	cat := classifyWorkitemStatus(nodeCategory, w.AssigneeType.String, w.AssigneeRef, dispatches, pendingReqCount > 0)
	vo.StatusCategory = cat
	vo.PendingDecision = cat == "PENDING_DECISION"

	// Health evaluation
	if latest != nil && (strings.EqualFold(nodeCategory, "INIT") || strings.EqualFold(nodeCategory, "IN_PROGRESS")) {
		lst := strings.ToUpper(latest.Status)
		if lst == "FAILED" || lst == "TIMEOUT" || lst == "CANCELED" {
			vo.Health = "STUCK"
			hr := "最新执行状态为 " + lst
			vo.HealthReason = &hr
		} else if !isDispatchTerminal(lst) {
			if modTime, ok := parseTimeAny(latest.GmtModified); ok {
				elapsedMs := time.Since(modTime).Milliseconds()
				if elapsedMs >= stuckThresholdMillis {
					mins := elapsedMs / 60000
					vo.Health = "STUCK"
					vo.HealthStalledMinutes = &mins
					hr := fmt.Sprintf("执行已停滞 %d 分钟", mins)
					vo.HealthReason = &hr
				}
			}
		}
	}

	// Scheduled phase derivation
	if w.ScheduledStartAt.Valid || w.ScheduledStartTriggeredAt.Valid {
		now := time.Now().UTC()
		if w.ScheduledStartAt.Valid {
			if stTime, ok := parseTimeAny(w.ScheduledStartAt.String); ok && stTime.After(now) {
				ph := "PENDING"
				vo.ScheduledPhase = &ph
			}
		}
		if vo.ScheduledPhase == nil {
			upCat := strings.ToUpper(nodeCategory)
			if upCat == "DONE" || upCat == "CANCELED" {
				ph := "DONE"
				vo.ScheduledPhase = &ph
			} else if latest != nil && !isDispatchTerminal(latest.Status) {
				ph := "RUNNING"
				vo.ScheduledPhase = &ph
			} else {
				ph := "READY"
				vo.ScheduledPhase = &ph
			}
		}
	}

	return vo
}

func applyWatchedToVO(ctx context.Context, d *app.Deps, vo *WorkitemVO, tenantID, userID int64) {
	var cnt int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM workitem_watcher WHERE tenant_id = ? AND workitem_id = ? AND user_id = ?`,
		tenantID, vo.ID, userID,
	).Scan(&cnt)
	watched := cnt > 0
	vo.Watched = &watched
}

func registerWorkitemRoutes(reg *registry.Registry, d *app.Deps) {
	// 1. POST /api/workitems
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.create:POST:/api/workitems",
		Phase:    3, Method: "POST", Path: "/api/workitems",
	}, "/api/workitems", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "创建工作项")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			WorkType         string  `json:"workType"`
			Title            string  `json:"title"`
			ContentMd        *string `json:"contentMd"`
			Priority         *int    `json:"priority"`
			AssigneeType     *string `json:"assigneeType"`
			AssigneeRef      *int64  `json:"assigneeRef"`
			SdlcID           *int64  `json:"sdlcId"`
			SquadID          *int64  `json:"squadId"`
			ScheduledStartAt *string `json:"scheduledStartAt"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		wt := strings.ToUpper(strings.TrimSpace(req.WorkType))
		if wt != "REQ" && wt != "TASK" && wt != "BUG" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkTypeInvalid, http.StatusOK))
			return
		}
		priority := 2
		if req.Priority != nil {
			priority = *req.Priority
		}

		var createdVO WorkitemVO
		var bizErr *result.BizError
		_ = d.Store.WithTx(r.Context(), func(txCtx context.Context) error {
			tplID, initNodeID, initCode, tplErr := ensureDefaultStatusTemplateAndInitNode(txCtx, d, wsID, wt, p.UserID)
			if tplErr != nil {
				bizErr = tplErr
				return tplErr
			}
			var contentArg any
			if req.ContentMd != nil {
				contentArg = *req.ContentMd
			}
			res, err := d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`INSERT INTO workitem (tenant_id, work_type, title, content_md, template_id, status_node_id, assignee_type, assignee_ref, priority, creator_id, modifier_id, is_deleted, version)
				 VALUES (?, ?, ?, ?, ?, ?, 'HUMAN', ?, ?, ?, ?, 0, 0)`,
				wsID, wt, req.Title, contentArg, tplID, initNodeID, p.UserID, priority, p.UserID, p.UserID,
			)
			if err != nil {
				bizErr = result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
				return err
			}
			newID, _ := res.LastInsertId()
			uid := p.UserID
			writeWorkitemEvent(txCtx, d, wsID, newID, "CREATE", nil, &initCode, "HUMAN", &uid, nil)

			if req.AssigneeType != nil && strings.TrimSpace(*req.AssigneeType) != "" {
				vo, aErr := assignWorkitemTx(txCtx, d, newID, *req.AssigneeType, req.AssigneeRef, req.SdlcID, req.SquadID, req.ScheduledStartAt, nil, wsID, p.UserID)
				if aErr != nil {
					bizErr = aErr
					return aErr
				}
				createdVO = vo
			} else {
				loaded, _ := loadActiveWorkitem(txCtx, d, newID)
				createdVO = buildWorkitemVO(txCtx, d, loaded, false)
			}
			db.AfterCommit(txCtx, func() {
				enqueueDuplicateCheckAfterSave(context.Background(), d, wsID, p.UserID, createdVO.ID, createdVO.Title)
			})
			return nil
		})
		if bizErr != nil {
			result.WriteError(w, r, bizErr)
			return
		}
		result.WriteOK(w, createdVO)
	})

	// 2. GET /api/workitems/tag-options
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.listTagOptions:GET:/api/workitems/tag-options",
		Phase:    3, Method: "GET", Path: "/api/workitems/tag-options",
	}, "/api/workitems/tag-options", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSRead(r, "查看工作项")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		rows, err := d.Store.Conn(r.Context()).QueryContext(
			r.Context(),
			`SELECT tags FROM workitem WHERE tenant_id = ? AND is_deleted = 0 AND tags IS NOT NULL ORDER BY id DESC`,
			wsID,
		)
		seen := make(map[string]bool)
		out := make([]string, 0)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var raw sql.NullString
				if rows.Scan(&raw) == nil {
					for _, tg := range parseTagsSlice(raw) {
						if tg != "" && !seen[tg] {
							seen[tg] = true
							out = append(out, tg)
							if len(out) >= maxTagOptions {
								break
							}
						}
					}
				}
				if len(out) >= maxTagOptions {
					break
				}
			}
		}
		sort.Strings(out)
		result.WriteOK(w, out)
	})

	// 3. GET /api/workitems/recycled
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.listRecycled:GET:/api/workitems/recycled",
		Phase:    3, Method: "GET", Path: "/api/workitems/recycled",
	}, "/api/workitems/recycled", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSWrite(r, "查看回收站")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		page, size, offset := httpx.PageParams(r)
		q := r.URL.Query()
		where := []string{"tenant_id = ?", "is_deleted = 1"}
		args := []any{wsID}
		if wt := strings.TrimSpace(q.Get("workType")); wt != "" {
			where = append(where, "work_type = ?")
			args = append(args, wt)
		}
		if at := strings.TrimSpace(q.Get("assigneeType")); at != "" {
			where = append(where, "assignee_type = ?")
			args = append(args, at)
		}
		if ar := httpx.QueryInt64Ptr(r, "assigneeRef"); ar != nil {
			where = append(where, "assignee_ref = ?")
			args = append(args, *ar)
		}
		if kw := strings.TrimSpace(q.Get("keyword")); kw != "" {
			if kwID, err := strconv.ParseInt(kw, 10, 64); err == nil {
				where = append(where, "(title LIKE ? OR id = ?)")
				args = append(args, "%"+kw+"%", kwID)
			} else {
				where = append(where, "title LIKE ?")
				args = append(args, "%"+kw+"%")
			}
		}
		whereSQL := strings.Join(where, " AND ")
		var total int64
		_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT COUNT(1) FROM workitem WHERE `+whereSQL, args...).Scan(&total)
		listArgs := append(append([]any(nil), args...), size, offset)
		rows, err := d.Store.Conn(r.Context()).QueryContext(
			r.Context(),
			`SELECT `+workitemSelectCols+` FROM workitem WHERE `+whereSQL+` ORDER BY deleted_at DESC, id DESC LIMIT ? OFFSET ?`,
			listArgs...,
		)
		items := make([]WorkitemVO, 0)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				if row, sErr := scanWorkitemRow(rows); sErr == nil {
					items = append(items, buildWorkitemVO(r.Context(), d, row, true))
				}
			}
		}
		result.WriteOK(w, result.NewPage(items, total, page, size))
	})

	// 4. GET /api/workitems
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.list:GET:/api/workitems",
		Phase:    3, Method: "GET", Path: "/api/workitems",
	}, "/api/workitems", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSRead(r, "查看工作项")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleListWorkitems(w, r, d, p, wsID)
	})

	// 5. GET /api/workitems/{id}
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.get:GET:/api/workitems/{id}",
		Phase:    3, Method: "GET", Path: "/api/workitems/{id}",
	}, "/api/workitems/{id}", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSRead(r, "查看工作项")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		row, err := loadActiveWorkitem(r.Context(), d, id)
		if err != nil || row == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		if row.TenantID != wsID {
			var orgName string
			var memberOK int
			if p.IsAdmin {
				memberOK = 1
			} else {
				_ = d.Store.Conn(r.Context()).QueryRowContext(
					r.Context(),
					`SELECT COUNT(1) FROM org_member WHERE tenant_id = ? AND user_id = ? AND status = 0 AND is_deleted = 0`,
					row.TenantID, p.UserID,
				).Scan(&memberOK)
			}
			if memberOK > 0 && d.Store.Conn(r.Context()).QueryRowContext(
				r.Context(),
				`SELECT name FROM org WHERE id = ? AND status = 0 AND is_deleted = 0`,
				row.TenantID,
			).Scan(&orgName) == nil {
				otherErr := result.NewKeyedError(
					result.ErrWorkitemInOtherWorkspace.Code,
					result.ErrWorkitemInOtherWorkspace.MessageKey,
					[]any{orgName},
					fmt.Sprintf("该工单属于工作空间「%s」，是否切换到该项目并打开？", orgName),
					http.StatusOK,
					nil,
				)
				otherErr.Data = map[string]any{
					"workitemId":    id,
					"workspaceId":   row.TenantID,
					"workspaceName": orgName,
				}
				result.WriteError(w, r, otherErr)
				return
			}
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		vo := buildWorkitemVO(r.Context(), d, row, false)
		applyWatchedToVO(r.Context(), d, &vo, wsID, p.UserID)
		result.WriteOK(w, vo)
	})

	// 6. POST /api/workitems/{id}/transition
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.transition:POST:/api/workitems/{id}/transition",
		Phase:    3, Method: "POST", Path: "/api/workitems/{id}/transition",
	}, "/api/workitems/{id}/transition", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "流转工作项")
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
			ToNodeID        *int64  `json:"toNodeId"`
			FromNodeID      *int64  `json:"fromNodeId"`
			ExpectedVersion *int    `json:"expectedVersion"`
			Reason          *string `json:"reason"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		if req.ToNodeID == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrIllegalTransition, http.StatusOK))
			return
		}
		var reason *string
		if req.Reason != nil {
			trimmed := strings.TrimSpace(*req.Reason)
			if len([]rune(trimmed)) > maxTransitionReasonLength {
				result.WriteError(w, r, result.NewKeyedError("10001", "workitem.transition.reason_too_long", []any{maxTransitionReasonLength}, "流转原因过长", http.StatusBadRequest, nil))
				return
			}
			if trimmed != "" {
				reason = &trimmed
			}
		}
		vo, tErr := transitionWorkitem(r.Context(), d, id, *req.ToNodeID, wsID, "HUMAN", p.UserID, "HUMAN", req.FromNodeID, req.ExpectedVersion, reason, authctx.LocaleFromRequest(r))
		if tErr != nil {
			result.WriteError(w, r, tErr)
			return
		}
		result.WriteOK(w, vo)
	})

	// 7. PUT /api/workitems/{id}/assignee
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.assign:PUT:/api/workitems/{id}/assignee",
		Phase:    3, Method: "PUT", Path: "/api/workitems/{id}/assignee",
	}, "/api/workitems/{id}/assignee", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "指派工作项")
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
			AssigneeType     string  `json:"assigneeType"`
			AssigneeRef      *int64  `json:"assigneeRef"`
			SdlcID           *int64  `json:"sdlcId"`
			SquadID          *int64  `json:"squadId"`
			ScheduledStartAt *string `json:"scheduledStartAt"`
			RestartToken     *string `json:"restartToken"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		var outVO WorkitemVO
		var bizErr *result.BizError
		_ = d.Store.WithTx(r.Context(), func(txCtx context.Context) error {
			vo, aErr := assignWorkitemTx(txCtx, d, id, req.AssigneeType, req.AssigneeRef, req.SdlcID, req.SquadID, req.ScheduledStartAt, req.RestartToken, wsID, p.UserID)
			if aErr != nil {
				bizErr = aErr
				return aErr
			}
			outVO = vo
			return nil
		})
		if bizErr != nil {
			result.WriteError(w, r, bizErr)
			return
		}
		result.WriteOK(w, outVO)
	})

	// 8. PUT /api/workitems/{id}/scheduled-start
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.updateScheduledStart:PUT:/api/workitems/{id}/scheduled-start",
		Phase:    3, Method: "PUT", Path: "/api/workitems/{id}/scheduled-start",
	}, "/api/workitems/{id}/scheduled-start", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "调整工作项计划执行时间")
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
			ScheduledStartAt *string `json:"scheduledStartAt"`
			ExecuteNow       *bool   `json:"executeNow"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		execNow := req.ExecuteNow != nil && *req.ExecuteNow
		var outVO WorkitemVO
		var bizErr *result.BizError
		_ = d.Store.WithTx(r.Context(), func(txCtx context.Context) error {
			row, err := loadActiveWorkitem(txCtx, d, id)
			if err != nil || row == nil || row.TenantID != wsID {
				bizErr = result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK)
				return bizErr
			}
			if execNow || req.ScheduledStartAt == nil || strings.TrimSpace(*req.ScheduledStartAt) == "" {
				var res sql.Result
				if execNow {
					res, err = d.Store.Conn(txCtx).ExecContext(
						txCtx,
						`UPDATE workitem SET scheduled_start_at = NULL, scheduled_start_triggered_at = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
						 WHERE id = ? AND tenant_id = ? AND is_deleted = 0 AND version = ?`,
						nowMillisStr(), p.UserID, id, wsID, row.Version,
					)
				} else {
					res, err = d.Store.Conn(txCtx).ExecContext(
						txCtx,
						`UPDATE workitem SET scheduled_start_at = NULL, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
						 WHERE id = ? AND tenant_id = ? AND is_deleted = 0 AND version = ?`,
						p.UserID, id, wsID, row.Version,
					)
				}
				if err != nil {
					bizErr = result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
					return err
				}
				if aff, _ := res.RowsAffected(); aff == 0 {
					bizErr = result.FromErrorDef(result.ErrWorkitemVersionConflict, http.StatusOK)
					return bizErr
				}
				fresh, _ := loadActiveWorkitem(txCtx, d, id)
				outVO = buildWorkitemVO(txCtx, d, fresh, false)
				if execNow && fresh != nil && strings.EqualFold(fresh.AssigneeType.String, "AGENT") && fresh.AssigneeRef.Valid {
					agID := fresh.AssigneeRef.Int64
					sdlcPtr := nullInt64Ptr(fresh.SdlcID)
					db.AfterCommit(txCtx, func() {
						if d.OnWorkitemAssigned != nil {
							_, _ = d.OnWorkitemAssigned(context.Background(), wsID, id, agID, sdlcPtr, "WORKITEM")
						}
					})
				}
				return nil
			}
			if !strings.EqualFold(row.AssigneeType.String, "AGENT") || !row.AssigneeRef.Valid {
				bizErr = result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
				return bizErr
			}
			parsedT, ok := parseTimeAny(*req.ScheduledStartAt)
			if !ok || !parsedT.After(time.Now().UTC()) {
				bizErr = result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
				return bizErr
			}
			schedStr := parsedT.Format("2006-01-02T15:04:05.000Z")
			res, err := d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`UPDATE workitem SET scheduled_start_at = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
				 WHERE id = ? AND tenant_id = ? AND is_deleted = 0 AND version = ?`,
				schedStr, p.UserID, id, wsID, row.Version,
			)
			if err != nil {
				bizErr = result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
				return err
			}
			if aff, _ := res.RowsAffected(); aff == 0 {
				bizErr = result.FromErrorDef(result.ErrWorkitemVersionConflict, http.StatusOK)
				return bizErr
			}
			fresh, _ := loadActiveWorkitem(txCtx, d, id)
			outVO = buildWorkitemVO(txCtx, d, fresh, false)
			return nil
		})
		if bizErr != nil {
			result.WriteError(w, r, bizErr)
			return
		}
		result.WriteOK(w, outVO)
	})

	// 9. PUT /api/workitems/{id}/tags
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.updateTags:PUT:/api/workitems/{id}/tags",
		Phase:    3, Method: "PUT", Path: "/api/workitems/{id}/tags",
	}, "/api/workitems/{id}/tags", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "更新工作项标签")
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
			Tags []string `json:"tags"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		row, err := loadActiveWorkitem(r.Context(), d, id)
		if err != nil || row == nil || row.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		seen := make(map[string]bool)
		normalized := make([]string, 0, len(req.Tags))
		for _, tg := range req.Tags {
			trimmed := strings.TrimSpace(tg)
			if trimmed == "" {
				continue
			}
			if len([]rune(trimmed)) > maxTagLength {
				result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
				return
			}
			if !seen[trimmed] {
				seen[trimmed] = true
				normalized = append(normalized, trimmed)
				if len(normalized) > maxTagsPerWorkitem {
					result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
					return
				}
			}
		}
		current := parseTagsSlice(row.Tags)
		curSet := make(map[string]bool, len(current))
		for _, c := range current {
			curSet[c] = true
		}
		same := len(curSet) == len(seen)
		if same {
			for k := range seen {
				if !curSet[k] {
					same = false
					break
				}
			}
		}
		if same {
			result.WriteOK(w, buildWorkitemVO(r.Context(), d, row, false))
			return
		}
		added := make([]string, 0)
		for _, n := range normalized {
			if !curSet[n] {
				added = append(added, n)
			}
		}
		removed := make([]string, 0)
		for _, c := range current {
			if !seen[c] {
				removed = append(removed, c)
			}
		}
		var tagsArg any
		if len(normalized) > 0 {
			b, _ := json.Marshal(normalized)
			tagsArg = string(b)
		}
		res, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE workitem SET tags = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ? AND tenant_id = ? AND is_deleted = 0 AND version = ?`,
			tagsArg, p.UserID, id, wsID, row.Version,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
			return
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemVersionConflict, http.StatusOK))
			return
		}
		detBytes, _ := json.Marshal(map[string]any{"added": added, "removed": removed})
		detStr := string(detBytes)
		var fromPtr, toPtr *string
		if len(removed) > 0 {
			s := summarizeTags(removed)
			fromPtr = &s
		}
		if len(added) > 0 {
			s := summarizeTags(added)
			toPtr = &s
		}
		uid := p.UserID
		writeWorkitemEvent(r.Context(), d, wsID, id, "TAG_CHANGE", fromPtr, toPtr, "HUMAN", &uid, &detStr)
		fresh, _ := loadActiveWorkitem(r.Context(), d, id)
		result.WriteOK(w, buildWorkitemVO(r.Context(), d, fresh, false))
	})

	// 10. PUT /api/workitems/{id}/content
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.updateContent:PUT:/api/workitems/{id}/content",
		Phase:    3, Method: "PUT", Path: "/api/workitems/{id}/content",
	}, "/api/workitems/{id}/content", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "更新工作项内容")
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
			Title     *string `json:"title"`
			ContentMd *string `json:"contentMd"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		row, err := loadActiveWorkitem(r.Context(), d, id)
		if err != nil || row == nil || row.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		var extCnt int
		_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT COUNT(1) FROM external_workitem_link WHERE tenant_id = ? AND workitem_id = ?`, wsID, id).Scan(&extCnt)
		if extCnt > 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemExternalContentReadOnly, http.StatusOK))
			return
		}
		effTitle := row.Title
		if req.Title != nil {
			effTitle = *req.Title
		}
		var effContent *string
		if req.ContentMd != nil {
			effContent = req.ContentMd
		} else if row.ContentMd.Valid {
			c := row.ContentMd.String
			effContent = &c
		}
		sameContent := (!row.ContentMd.Valid && effContent == nil) || (row.ContentMd.Valid && effContent != nil && row.ContentMd.String == *effContent)
		if effTitle == row.Title && sameContent {
			result.WriteOK(w, buildWorkitemVO(r.Context(), d, row, false))
			return
		}
		var contentArg any
		if effContent != nil {
			contentArg = *effContent
		}
		res, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE workitem SET title = ?, content_md = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ? AND tenant_id = ? AND is_deleted = 0 AND version = ?`,
			effTitle, contentArg, p.UserID, id, wsID, row.Version,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
			return
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemVersionConflict, http.StatusOK))
			return
		}
		uid := p.UserID
		writeWorkitemEvent(r.Context(), d, wsID, id, "EDIT", nil, nil, "HUMAN", &uid, nil)
		if effTitle != row.Title {
			enqueueDuplicateCheckAfterSave(r.Context(), d, wsID, p.UserID, id, effTitle)
		}
		fresh, _ := loadActiveWorkitem(r.Context(), d, id)
		result.WriteOK(w, buildWorkitemVO(r.Context(), d, fresh, false))
	})

	// 11. DELETE /api/workitems/{id}
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.delete:DELETE:/api/workitems/{id}",
		Phase:    3, Method: "DELETE", Path: "/api/workitems/{id}",
	}, "/api/workitems/{id}", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "删除工作项")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		row, err := loadActiveWorkitem(r.Context(), d, id)
		if err != nil || row == nil || row.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		var extCnt int
		_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT COUNT(1) FROM external_workitem_link WHERE tenant_id = ? AND workitem_id = ?`, wsID, id).Scan(&extCnt)
		if extCnt > 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemExternalNoDelete, http.StatusOK))
			return
		}
		for _, dp := range listWorkitemDispatches(r.Context(), d, wsID, id) {
			if isDispatchActiveForDelete(dp.Status) {
				result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemRunningNoDelete, http.StatusOK))
				return
			}
		}
		res, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE workitem SET is_deleted = 1, deleted_at = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ? AND tenant_id = ? AND is_deleted = 0 AND version = ?`,
			nowMillisStr(), p.UserID, id, wsID, row.Version,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
			return
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemVersionConflict, http.StatusOK))
			return
		}
		uid := p.UserID
		writeWorkitemEvent(r.Context(), d, wsID, id, "DELETE", nil, nil, "HUMAN", &uid, nil)
		result.WriteOK[any](w, nil)
	})

	// 12. POST /api/workitems/{id}/restore
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.restore:POST:/api/workitems/{id}/restore",
		Phase:    3, Method: "POST", Path: "/api/workitems/{id}/restore",
	}, "/api/workitems/{id}/restore", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "恢复工作项")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		row, err := loadWorkitemIncludingDeleted(r.Context(), d, id)
		if err != nil || row == nil || row.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		if row.IsDeleted == 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotRecycled, http.StatusOK))
			return
		}
		res, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE workitem SET is_deleted = 0, deleted_at = NULL, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ? AND tenant_id = ? AND is_deleted = 1 AND version = ?`,
			p.UserID, id, wsID, row.Version,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
			return
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemVersionConflict, http.StatusOK))
			return
		}
		uid := p.UserID
		writeWorkitemEvent(r.Context(), d, wsID, id, "RESTORE", nil, nil, "HUMAN", &uid, nil)
		fresh, _ := loadActiveWorkitem(r.Context(), d, id)
		result.WriteOK(w, buildWorkitemVO(r.Context(), d, fresh, false))
	})

	// 13. POST /api/workitems/{id}/comments
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.addComment:POST:/api/workitems/{id}/comments",
		Phase:    3, Method: "POST", Path: "/api/workitems/{id}/comments",
	}, "/api/workitems/{id}/comments", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "添加工作项评论")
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
			ContentMd      string  `json:"contentMd"`
			TargetHumanIDs []int64 `json:"targetHumanIds"`
			TargetAgentIDs []int64 `json:"targetAgentIds"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		vo, cErr := addWorkitemComment(r.Context(), d, wsID, id, "HUMAN", p.UserID, req.ContentMd, req.TargetHumanIDs, req.TargetAgentIDs)
		if cErr != nil {
			result.WriteError(w, r, cErr)
			return
		}
		result.WriteOK(w, vo)
	})

	// 14. GET /api/workitems/{id}/comments
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.listComments:GET:/api/workitems/{id}/comments",
		Phase:    3, Method: "GET", Path: "/api/workitems/{id}/comments",
	}, "/api/workitems/{id}/comments", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSRead(r, "查看工作项")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		row, err := loadActiveWorkitem(r.Context(), d, id)
		if err != nil || row == nil || row.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		result.WriteOK(w, queryCommentsByWorkitem(r.Context(), d, wsID, id))
	})

	// 15. GET /api/workitems/{id}/timeline
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.timeline:GET:/api/workitems/{id}/timeline",
		Phase:    3, Method: "GET", Path: "/api/workitems/{id}/timeline",
	}, "/api/workitems/{id}/timeline", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSRead(r, "查看工作项")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		row, err := loadActiveWorkitem(r.Context(), d, id)
		if err != nil || row == nil || row.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		result.WriteOK(w, queryTimelineEvents(r.Context(), d, wsID, id))
	})

	// 16. GET /api/workitems/{id}/unified-timeline
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.unifiedTimeline:GET:/api/workitems/{id}/unified-timeline",
		Phase:    3, Method: "GET", Path: "/api/workitems/{id}/unified-timeline",
	}, "/api/workitems/{id}/unified-timeline", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSRead(r, "查看工作项")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		row, err := loadActiveWorkitem(r.Context(), d, id)
		if err != nil || row == nil || row.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		items := buildUnifiedTimeline(r.Context(), d, wsID, id, authctx.LocaleFromRequest(r))
		result.WriteOK(w, items)
	})

	// 17. GET /api/workitems/{id}/unified-timeline/window
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.timelineWindow:GET:/api/workitems/{id}/unified-timeline/window",
		Phase:    3, Method: "GET", Path: "/api/workitems/{id}/unified-timeline/window",
	}, "/api/workitems/{id}/unified-timeline/window", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSRead(r, "查看工作项")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		row, err := loadActiveWorkitem(r.Context(), d, id)
		if err != nil || row == nil || row.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		page := httpx.QueryInt(r, "page", 0)
		if page < 0 {
			page = 0
		}
		winSize := httpx.QueryInt(r, "limit", httpx.QueryInt(r, "size", 50))
		if winSize < 1 || winSize > 200 {
			winSize = 50
		}
		all := buildUnifiedTimeline(r.Context(), d, wsID, id, authctx.LocaleFromRequest(r))
		start := page * winSize
		var window []TimelineItemVO
		hasMore := false
		if start < len(all) {
			end := start + winSize
			if end < len(all) {
				hasMore = true
				window = all[start:end]
			} else {
				window = all[start:]
			}
		} else {
			window = []TimelineItemVO{}
		}
		w.Header().Set("X-Timeline-Has-More", strconv.FormatBool(hasMore))
		result.WriteOK(w, window)
	})

	// 18. GET /api/workitems/{id}/delivery-progress
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.deliveryProgress:GET:/api/workitems/{id}/delivery-progress",
		Phase:    3, Method: "GET", Path: "/api/workitems/{id}/delivery-progress",
	}, "/api/workitems/{id}/delivery-progress", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSRead(r, "查看工作项")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		row, err := loadActiveWorkitem(r.Context(), d, id)
		if err != nil || row == nil || row.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		result.WriteOK(w, buildDeliveryProgress(r.Context(), d, wsID, row))
	})

	// 19. GET /api/workitems/{id}/participants
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.participants:GET:/api/workitems/{id}/participants",
		Phase:    3, Method: "GET", Path: "/api/workitems/{id}/participants",
	}, "/api/workitems/{id}/participants", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSRead(r, "查看工作项")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		row, err := loadActiveWorkitem(r.Context(), d, id)
		if err != nil || row == nil || row.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		result.WriteOK(w, buildParticipants(r.Context(), d, wsID, row))
	})

	// 20. GET /api/workitems/{id}/mention-candidates
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.mentionCandidates:GET:/api/workitems/{id}/mention-candidates",
		Phase:    3, Method: "GET", Path: "/api/workitems/{id}/mention-candidates",
	}, "/api/workitems/{id}/mention-candidates", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSRead(r, "查看工作项")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		row, err := loadActiveWorkitem(r.Context(), d, id)
		if err != nil || row == nil || row.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		lim := httpx.QueryInt(r, "limit", 50)
		if lim <= 0 {
			lim = 50
		}
		if lim > 100 {
			lim = 100
		}
		result.WriteOK(w, buildMentionCandidates(r.Context(), d, wsID, row, q, lim))
	})

	// 21. POST /api/workitems/{id}/watch
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.watch:POST:/api/workitems/{id}/watch",
		Phase:    3, Method: "POST", Path: "/api/workitems/{id}/watch",
	}, "/api/workitems/{id}/watch", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSRead(r, "查看工作项")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		row, err := loadActiveWorkitem(r.Context(), d, id)
		if err != nil || row == nil || row.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		if d.Store.Dialect == db.DialectSQLite {
			_, _ = d.Store.Conn(r.Context()).ExecContext(
				r.Context(),
				`INSERT OR IGNORE INTO workitem_watcher (tenant_id, workitem_id, user_id) VALUES (?, ?, ?)`,
				wsID, id, p.UserID,
			)
		} else {
			_, _ = d.Store.Conn(r.Context()).ExecContext(
				r.Context(),
				`INSERT IGNORE INTO workitem_watcher (tenant_id, workitem_id, user_id) VALUES (?, ?, ?)`,
				wsID, id, p.UserID,
			)
		}
		result.WriteOK(w, currentWatchState(r.Context(), d, wsID, id, p.UserID))
	})

	// 22. DELETE /api/workitems/{id}/watch
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.unwatch:DELETE:/api/workitems/{id}/watch",
		Phase:    3, Method: "DELETE", Path: "/api/workitems/{id}/watch",
	}, "/api/workitems/{id}/watch", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSRead(r, "查看工作项")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		row, err := loadActiveWorkitem(r.Context(), d, id)
		if err != nil || row == nil || row.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`DELETE FROM workitem_watcher WHERE tenant_id = ? AND workitem_id = ? AND user_id = ?`,
			wsID, id, p.UserID,
		)
		result.WriteOK(w, currentWatchState(r.Context(), d, wsID, id, p.UserID))
	})

	// 23. GET /api/workitems/{id}/watchers
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.WorkitemController.watchers:GET:/api/workitems/{id}/watchers",
		Phase:    3, Method: "GET", Path: "/api/workitems/{id}/watchers",
	}, "/api/workitems/{id}/watchers", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSRead(r, "查看工作项")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		row, err := loadActiveWorkitem(r.Context(), d, id)
		if err != nil || row == nil || row.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		result.WriteOK(w, listValidWatchers(r.Context(), d, wsID, id))
	})

	// 24. POST /api/daemon/dispatches/{dispatchId}/comments
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.DaemonCommentController.comment:POST:/api/daemon/dispatches/{dispatchId}/comments",
		Phase:    3, Method: "POST", Path: "/api/daemon/dispatches/{dispatchId}/comments",
	}, "/api/daemon/dispatches/{dispatchId}/comments", func(w http.ResponseWriter, r *http.Request) {
		dispatchID, be := httpx.PathInt64(r, "dispatchId")
		if be != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		token := r.URL.Query().Get("token")
		auth := AuthenticateDaemon(r.Context(), d, dispatchID, token)
		if !auth.Success || isDaemonMutationFenced(r.Context(), d, dispatchID) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if auth.IsInteractionDispatch() {
			result.WriteJSON(w, http.StatusConflict, map[string]any{"error": "interaction dispatch replies are delivered through TASK_GUIDANCE_ACK"})
			return
		}
		var body struct {
			ContentMd      string  `json:"contentMd"`
			TargetHumanIDs []int64 `json:"targetHumanIds"`
		}
		if be := httpx.ReadJSON(r, &body); be != nil || strings.TrimSpace(body.ContentMd) == "" {
			result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "contentMd required"})
			return
		}
		if auth.SourceType == "SCHEDULED_TASK_RUN" {
			res, err := d.Store.Conn(r.Context()).ExecContext(
				r.Context(),
				`INSERT INTO workitem_comment (tenant_id, source_type, workitem_id, author_type, author_ref, content_md)
				 VALUES (?, 'SCHEDULED_TASK_RUN', ?, 'AGENT', ?, ?)`,
				auth.TenantID, auth.WorkitemID, auth.AgentID, body.ContentMd,
			)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			cid, _ := res.LastInsertId()
			cm := body.ContentMd
			vo := CommentVO{
				ID: cid, WorkitemID: auth.WorkitemID, AuthorType: "AGENT", AuthorRef: auth.AgentID,
				ContentMd: &cm, GmtCreate: nowMillisStr(),
			}
			recordAuditLog(r.Context(), d, auth.TenantID, auth.AgentID, "SCHEDULED_TASK", "CREATE_WORKITEM_COMMENT", "scheduled_task_run", auth.WorkitemID, map[string]any{
				"actorType": "AGENT", "dispatchId": dispatchID, "contentLength": len(body.ContentMd),
			})
			result.WriteJSON(w, http.StatusOK, vo)
			return
		}
		vo, cErr := addWorkitemComment(r.Context(), d, auth.TenantID, auth.WorkitemID, "AGENT", auth.AgentID, body.ContentMd, body.TargetHumanIDs, nil)
		if cErr != nil {
			result.WriteError(w, r, cErr)
			return
		}
		recordAuditLog(r.Context(), d, auth.TenantID, auth.AgentID, "WORKITEM", "CREATE_WORKITEM_COMMENT", "workitem", auth.WorkitemID, map[string]any{
			"actorType": "AGENT", "dispatchId": dispatchID, "contentLength": len(body.ContentMd),
		})
		result.WriteJSON(w, http.StatusOK, vo)
	})

	// 25. POST /api/daemon/dispatches/{dispatchId}/workitem-status
	reg.Handle(registry.RouteMeta{
		LedgerID: "workitem.DaemonCommentController.workitemStatus:POST:/api/daemon/dispatches/{dispatchId}/workitem-status",
		Phase:    3, Method: "POST", Path: "/api/daemon/dispatches/{dispatchId}/workitem-status",
	}, "/api/daemon/dispatches/{dispatchId}/workitem-status", func(w http.ResponseWriter, r *http.Request) {
		dispatchID, be := httpx.PathInt64(r, "dispatchId")
		if be != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		token := r.URL.Query().Get("token")
		auth := AuthenticateDaemon(r.Context(), d, dispatchID, token)
		if !auth.Success || isDaemonMutationFenced(r.Context(), d, dispatchID) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if auth.SourceType == "SCHEDULED_TASK_RUN" {
			result.WriteJSON(w, http.StatusConflict, map[string]any{"error": "scheduled task runs do not support workitem status mutation"})
			return
		}
		if auth.IsInteractionDispatch() {
			result.WriteJSON(w, http.StatusConflict, map[string]any{"error": "interaction dispatch replies are delivered through TASK_GUIDANCE_ACK"})
			return
		}
		var body struct {
			Status string `json:"status"`
		}
		if be := httpx.ReadJSON(r, &body); be != nil || strings.TrimSpace(body.Status) == "" {
			result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "status required"})
			return
		}
		row, err := loadActiveWorkitem(r.Context(), d, auth.WorkitemID)
		if err != nil || row == nil || row.TenantID != auth.TenantID || !row.TemplateID.Valid {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusNotFound))
			return
		}
		var toNodeID int64
		err = d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT id FROM status_node WHERE template_id = ? AND code = ?`,
			row.TemplateID.Int64, strings.TrimSpace(body.Status),
		).Scan(&toNodeID)
		if err != nil || toNodeID == 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrIllegalTransition, http.StatusBadRequest))
			return
		}
		vo, tErr := transitionWorkitem(r.Context(), d, auth.WorkitemID, toNodeID, auth.TenantID, "AGENT", auth.AgentID, "AGENT", nil, nil, nil, i18n.LocaleZhCN)
		if tErr != nil {
			result.WriteError(w, r, tErr)
			return
		}
		recordAuditLog(r.Context(), d, auth.TenantID, auth.AgentID, "WORKITEM", "UPDATE_WORKITEM_STATUS", "workitem", auth.WorkitemID, map[string]any{
			"actorType": "AGENT", "dispatchId": dispatchID, "status": strings.TrimSpace(body.Status),
		})
		result.WriteJSON(w, http.StatusOK, vo)
	})
}

func summarizeTags(tags []string) string {
	limit := len(tags)
	if limit > 5 {
		limit = 5
	}
	joined := strings.Join(tags[:limit], "、")
	runes := []rune(joined)
	if len(runes) > 256 {
		return string(runes[:256])
	}
	return joined
}

func transitionWorkitem(ctx context.Context, d *app.Deps, id, toNodeID, tenantID int64, actorType string, actorRef int64, source string, expectedFrom *int64, expectedVer *int, reason *string, loc i18n.Locale) (WorkitemVO, *result.BizError) {
	row, err := loadActiveWorkitem(ctx, d, id)
	if err != nil || row == nil || row.TenantID != tenantID {
		return WorkitemVO{}, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK)
	}
	if (expectedFrom != nil && (!row.StatusNodeID.Valid || row.StatusNodeID.Int64 != *expectedFrom)) ||
		(expectedVer != nil && row.Version != *expectedVer) {
		return WorkitemVO{}, result.FromErrorDef(result.ErrWorkitemVersionConflict, http.StatusOK)
	}
	if !row.TemplateID.Valid || !row.StatusNodeID.Valid {
		return WorkitemVO{}, result.FromErrorDef(result.ErrIllegalTransition, http.StatusOK)
	}
	var toTenant, toTpl int64
	var toCode string
	err = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT tenant_id, template_id, code FROM status_node WHERE id = ?`,
		toNodeID,
	).Scan(&toTenant, &toTpl, &toCode)
	if err != nil || toTenant != tenantID || toTpl != row.TemplateID.Int64 {
		return WorkitemVO{}, result.FromErrorDef(result.ErrIllegalTransition, http.StatusOK)
	}
	var fromCode string
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT code FROM status_node WHERE id = ?`, row.StatusNodeID.Int64).Scan(&fromCode)

	var transCount int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM status_transition WHERE template_id = ? AND from_node_id = ? AND to_node_id = ?`,
		row.TemplateID.Int64, row.StatusNodeID.Int64, toNodeID,
	).Scan(&transCount)
	inTemplate := transCount > 0

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workitem SET status_node_id = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0 AND version = ?`,
		toNodeID, actorRef, id, tenantID, row.Version,
	)
	if err != nil {
		return WorkitemVO{}, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		return WorkitemVO{}, result.FromErrorDef(result.ErrWorkitemVersionConflict, http.StatusOK)
	}

	detail := map[string]any{"source": source}
	if reason != nil && *reason != "" {
		detail["reason"] = *reason
	}
	if !inTemplate {
		detail["outOfTemplate"] = true
	}
	detBytes, _ := json.Marshal(detail)
	detStr := string(detBytes)
	var fromPtr *string
	if fromCode != "" {
		fromPtr = &fromCode
	}
	writeWorkitemEvent(ctx, d, tenantID, id, "STATUS_CHANGE", fromPtr, &toCode, actorType, &actorRef, &detStr)

	fresh, _ := loadActiveWorkitem(ctx, d, id)
	vo := buildWorkitemVO(ctx, d, fresh, false)
	if !inTemplate {
		code := "OUT_OF_TEMPLATE"
		warn := i18n.Render("workitem.transition.outside_template", nil, outOfTemplateWarningZh, loc)
		vo.TransitionWarningCode = &code
		vo.TransitionWarning = &warn
	}
	return vo, nil
}

func assignWorkitemTx(txCtx context.Context, d *app.Deps, id int64, assigneeType string, assigneeRef *int64, sdlcID *int64, squadID *int64, scheduledStartRaw *string, restartToken *string, tenantID, modifierUserID int64) (WorkitemVO, *result.BizError) {
	row, err := loadActiveWorkitem(txCtx, d, id)
	if err != nil || row == nil || row.TenantID != tenantID {
		return WorkitemVO{}, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK)
	}
	if restartToken != nil && len(*restartToken) > 64 {
		return WorkitemVO{}, result.NewKeyedError("10001", "workitem.restart_token_limit", []any{64}, "restartToken 长度不能超过 64 个字符", http.StatusOK, nil)
	}
	at := strings.ToUpper(strings.TrimSpace(assigneeType))
	if at != "HUMAN" && at != "AGENT" {
		return WorkitemVO{}, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}
	sameAssignee := row.AssigneeType.Valid && strings.EqualFold(row.AssigneeType.String, at) &&
		((!row.AssigneeRef.Valid && assigneeRef == nil) || (row.AssigneeRef.Valid && assigneeRef != nil && row.AssigneeRef.Int64 == *assigneeRef))
	agentAssign := at == "AGENT" && assigneeRef != nil && *assigneeRef > 0

	var closedFlag int
	_ = d.Store.Conn(txCtx).QueryRowContext(txCtx, `SELECT closed FROM workitem_execution_control WHERE tenant_id = ? AND workitem_id = ?`, tenantID, id).Scan(&closedFlag)
	if agentAssign && closedFlag == 1 && (restartToken == nil || strings.TrimSpace(*restartToken) == "") {
		return WorkitemVO{}, result.FromErrorDef(result.ErrWorkitemDeliveryClosed, http.StatusConflict)
	}

	var resolvedSdlcID *int64
	var resolvedEntryStepID *int64
	if agentAssign {
		var agentTenant int64
		var agentStatus string
		var onlineVerID sql.NullInt64
		if err := d.Store.Conn(txCtx).QueryRowContext(
			txCtx,
			`SELECT tenant_id, status, online_version_id FROM agent WHERE id = ? AND is_deleted = 0`,
			*assigneeRef,
		).Scan(&agentTenant, &agentStatus, &onlineVerID); err != nil || agentTenant != tenantID {
			return WorkitemVO{}, result.FromErrorDef(result.ErrAgentNotFound, http.StatusOK)
		}
		if strings.EqualFold(agentStatus, "OFFLINE") {
			return WorkitemVO{}, result.FromErrorDef(result.ErrExecutionAgentOffline, http.StatusOK)
		}
		if squadID != nil {
			var sqCnt int
			_ = d.Store.Conn(txCtx).QueryRowContext(
				txCtx,
				`SELECT COUNT(1) FROM squad_member WHERE tenant_id = ? AND squad_id = ? AND agent_id = ?`,
				tenantID, *squadID, *assigneeRef,
			).Scan(&sqCnt)
			if sqCnt == 0 {
				return WorkitemVO{}, result.FromErrorDef(result.ErrSquadNotFound, http.StatusOK)
			}
		}
		if sdlcID != nil {
			var sdlcTenant int64
			var sdlcStatus string
			if err := d.Store.Conn(txCtx).QueryRowContext(
				txCtx,
				`SELECT tenant_id, status FROM sdlc WHERE id = ? AND is_deleted = 0`,
				*sdlcID,
			).Scan(&sdlcTenant, &sdlcStatus); err != nil || sdlcTenant != tenantID {
				return WorkitemVO{}, result.FromErrorDef(result.ErrSdlcNotFound, http.StatusOK)
			}
			if strings.EqualFold(sdlcStatus, "DISABLED") {
				return WorkitemVO{}, result.FromErrorDef(result.ErrExecutionSdlcDisabled, http.StatusOK)
			}
			var stepID int64
			if err := d.Store.Conn(txCtx).QueryRowContext(
				txCtx,
				`SELECT id FROM sdlc_step WHERE tenant_id = ? AND sdlc_id = ? AND is_deleted = 0 AND step_order > 0 ORDER BY step_order ASC, id ASC LIMIT 1`,
				tenantID, *sdlcID,
			).Scan(&stepID); err != nil || stepID == 0 {
				return WorkitemVO{}, result.FromErrorDef(result.ErrSdlcStepNotFound, http.StatusOK)
			}
			sid := *sdlcID
			resolvedSdlcID = &sid
			resolvedEntryStepID = &stepID
		} else {
			var candidateSdlc sql.NullInt64
			if onlineVerID.Valid {
				_ = d.Store.Conn(txCtx).QueryRowContext(txCtx, `SELECT sdlc_id FROM agent_version WHERE id = ? AND tenant_id = ? AND is_deleted = 0`, onlineVerID.Int64, tenantID).Scan(&candidateSdlc)
			}
			if !candidateSdlc.Valid && row.SdlcID.Valid {
				candidateSdlc = row.SdlcID
			}
			if !candidateSdlc.Valid {
				_ = d.Store.Conn(txCtx).QueryRowContext(
					txCtx,
					`SELECT id FROM sdlc WHERE tenant_id = ? AND is_deleted = 0 AND is_default = 1 AND (work_type = ? OR work_type IS NULL) ORDER BY CASE WHEN work_type = ? THEN 0 ELSE 1 END, id ASC LIMIT 1`,
					tenantID, row.WorkType, row.WorkType,
				).Scan(&candidateSdlc)
			}
			if candidateSdlc.Valid && candidateSdlc.Int64 > 0 {
				sid := candidateSdlc.Int64
				resolvedSdlcID = &sid
				var stepID int64
				if d.Store.Conn(txCtx).QueryRowContext(
					txCtx,
					`SELECT id FROM sdlc_step WHERE tenant_id = ? AND sdlc_id = ? AND is_deleted = 0 AND step_order > 0 ORDER BY step_order ASC, id ASC LIMIT 1`,
					tenantID, sid,
				).Scan(&stepID) == nil && stepID > 0 {
					resolvedEntryStepID = &stepID
				}
			}
		}
	}

	curVer := row.Version
	if !sameAssignee {
		var refArg any
		if assigneeRef != nil {
			refArg = *assigneeRef
		}
		res, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE workitem SET assignee_type = ?, assignee_ref = ?, assign_operator_id = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ? AND tenant_id = ? AND is_deleted = 0 AND version = ?`,
			at, refArg, modifierUserID, modifierUserID, id, tenantID, curVer,
		)
		if err != nil {
			return WorkitemVO{}, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			return WorkitemVO{}, result.FromErrorDef(result.ErrWorkitemVersionConflict, http.StatusOK)
		}
		curVer++
		var fromPtr, toPtr *string
		if row.AssigneeRef.Valid {
			fv := strconv.FormatInt(row.AssigneeRef.Int64, 10)
			fromPtr = &fv
		}
		if assigneeRef != nil {
			tv := strconv.FormatInt(*assigneeRef, 10)
			toPtr = &tv
		}
		det := map[string]string{}
		if row.AssigneeType.Valid && (row.AssigneeType.String == "HUMAN" || row.AssigneeType.String == "AGENT") {
			det["fromType"] = row.AssigneeType.String
		}
		det["toType"] = at
		detBytes, _ := json.Marshal(det)
		detStr := string(detBytes)
		writeWorkitemEvent(txCtx, d, tenantID, id, "ASSIGN", fromPtr, toPtr, "HUMAN", &modifierUserID, &detStr)
	}

	if agentAssign && resolvedSdlcID != nil && resolvedEntryStepID != nil {
		if !row.SdlcID.Valid || row.SdlcID.Int64 != *resolvedSdlcID || !row.CurrentStepID.Valid || row.CurrentStepID.Int64 != *resolvedEntryStepID {
			res, err := d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`UPDATE workitem SET sdlc_id = ?, current_step_id = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
				 WHERE id = ? AND tenant_id = ? AND is_deleted = 0 AND version = ?`,
				*resolvedSdlcID, *resolvedEntryStepID, modifierUserID, id, tenantID, curVer,
			)
			if err != nil {
				return WorkitemVO{}, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
			}
			if aff, _ := res.RowsAffected(); aff == 0 {
				return WorkitemVO{}, result.FromErrorDef(result.ErrWorkitemVersionConflict, http.StatusOK)
			}
			curVer++
		}
	}

	deferred := false
	if agentAssign && scheduledStartRaw != nil && strings.TrimSpace(*scheduledStartRaw) != "" {
		if parsedT, ok := parseTimeAny(*scheduledStartRaw); ok && parsedT.After(time.Now().UTC()) {
			schedStr := parsedT.Format("2006-01-02T15:04:05.000Z")
			res, err := d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`UPDATE workitem SET scheduled_start_at = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
				 WHERE id = ? AND tenant_id = ? AND is_deleted = 0 AND version = ?`,
				schedStr, modifierUserID, id, tenantID, curVer,
			)
			if err != nil {
				return WorkitemVO{}, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
			}
			if aff, _ := res.RowsAffected(); aff == 0 {
				return WorkitemVO{}, result.FromErrorDef(result.ErrWorkitemVersionConflict, http.StatusOK)
			}
			curVer++
			deferred = true
		} else if row.ScheduledStartAt.Valid {
			_, _ = d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`UPDATE workitem SET scheduled_start_at = NULL, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
				 WHERE id = ? AND tenant_id = ? AND is_deleted = 0 AND version = ?`,
				id, tenantID, curVer,
			)
			curVer++
		}
	}

	reloaded, _ := loadActiveWorkitem(txCtx, d, id)
	if !deferred && reloaded != nil && reloaded.ScheduledStartAt.Valid {
		if parsedT, ok := parseTimeAny(reloaded.ScheduledStartAt.String); ok && parsedT.After(time.Now().UTC()) {
			deferred = true
		}
	}

	if agentAssign && !deferred {
		agID := *assigneeRef
		sdlcCopy := resolvedSdlcID
		db.AfterCommit(txCtx, func() {
			if d.OnWorkitemAssigned != nil {
				_, _ = d.OnWorkitemAssigned(context.Background(), tenantID, id, agID, sdlcCopy, "WORKITEM")
			}
		})
	}
	return buildWorkitemVO(txCtx, d, reloaded, false), nil
}

type tagCond struct {
	Op   string   `json:"op"`
	Tags []string `json:"tags"`
}

func parseWorkitemTagConditions(raw string) ([]tagCond, *result.BizError) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, nil
	}
	if len(s) > maxTagConditionsRawLen {
		return nil, result.NewKeyedError("10001", "workitem.list.tag_conditions.too_long", []any{maxTagConditionsRawLen}, "tagConditions too long", http.StatusBadRequest, nil)
	}
	var parsed []map[string]any
	if err := json.Unmarshal([]byte(s), &parsed); err != nil {
		return nil, result.NewKeyedError("10001", "workitem.list.tag_conditions.invalid", nil, "invalid tagConditions JSON", http.StatusBadRequest, err)
	}
	if len(parsed) == 0 {
		return nil, nil
	}
	if len(parsed) > maxTagConditions {
		return nil, result.NewKeyedError("10001", "workitem.list.tag_conditions.too_many", []any{maxTagConditions}, "too many tagConditions", http.StatusBadRequest, nil)
	}
	out := make([]tagCond, 0, len(parsed))
	for _, elem := range parsed {
		opRaw, _ := elem["op"].(string)
		op := strings.ToUpper(strings.TrimSpace(opRaw))
		if op != "AND" && op != "OR" && op != "IN" && op != "NOT" {
			return nil, result.NewKeyedError("10001", "workitem.list.tag_conditions.invalid", nil, "unknown op", http.StatusBadRequest, nil)
		}
		rawArr, ok := elem["tags"].([]any)
		if !ok {
			return nil, result.NewKeyedError("10001", "workitem.list.tag_conditions.invalid", nil, "tags must be array", http.StatusBadRequest, nil)
		}
		seen := make(map[string]bool)
		tags := make([]string, 0, len(rawArr))
		for _, item := range rawArr {
			txt, isStr := item.(string)
			if !isStr {
				return nil, result.NewKeyedError("10001", "workitem.list.tag_conditions.invalid", nil, "tag must be string", http.StatusBadRequest, nil)
			}
			tv := strings.TrimSpace(txt)
			if tv == "" {
				continue
			}
			if len([]rune(tv)) > maxTagLength {
				return nil, result.NewKeyedError("10001", "workitem.list.tag_conditions.tag_too_long", []any{maxTagLength}, "tag too long", http.StatusBadRequest, nil)
			}
			if !seen[tv] {
				seen[tv] = true
				tags = append(tags, tv)
			}
		}
		if len(tags) == 0 {
			return nil, result.NewKeyedError("10001", "workitem.list.tag_conditions.empty", nil, "empty tag condition", http.StatusBadRequest, nil)
		}
		out = append(out, tagCond{Op: op, Tags: tags})
	}
	return out, nil
}

func matchesTagConditions(itemTags []string, conds []tagCond) bool {
	if len(conds) == 0 {
		return true
	}
	set := make(map[string]bool, len(itemTags))
	for _, t := range itemTags {
		set[t] = true
	}
	for _, c := range conds {
		switch c.Op {
		case "AND":
			for _, t := range c.Tags {
				if !set[t] {
					return false
				}
			}
		case "OR", "IN":
			matched := false
			for _, t := range c.Tags {
				if set[t] {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		case "NOT":
			for _, t := range c.Tags {
				if set[t] {
					return false
				}
			}
		}
	}
	return true
}

func handleListWorkitems(w http.ResponseWriter, r *http.Request, d *app.Deps, p *authctx.Principal, wsID int64) {
	q := r.URL.Query()
	page, size, _ := httpx.PageParams(r)

	tagConds, be := parseWorkitemTagConditions(q.Get("tagConditions"))
	if be != nil {
		result.WriteError(w, r, be)
		return
	}

	unassignedSquad := strings.EqualFold(q.Get("unassignedSquad"), "true")
	var squadIDList []int64
	if rawSquads := strings.TrimSpace(q.Get("squadIds")); rawSquads != "" {
		seenSq := make(map[int64]bool)
		for _, part := range strings.Split(rawSquads, ",") {
			tok := strings.TrimSpace(part)
			if tok == "" {
				continue
			}
			sid, err := strconv.ParseInt(tok, 10, 64)
			if err != nil || sid <= 0 {
				result.WriteError(w, r, result.NewKeyedError("10001", "workitem.list.squad_filter.invalid", nil, "invalid squadIds", http.StatusOK, nil))
				return
			}
			if !seenSq[sid] {
				seenSq[sid] = true
				squadIDList = append(squadIDList, sid)
			}
		}
	}
	if unassignedSquad && len(squadIDList) > 0 {
		result.WriteError(w, r, result.NewKeyedError("10001", "workitem.list.squad_filter.exclusive", nil, "unassignedSquad cannot combine with squadIds", http.StatusOK, nil))
		return
	}

	where := []string{"tenant_id = ?", "is_deleted = 0"}
	args := []any{wsID}
	if wt := strings.TrimSpace(q.Get("workType")); wt != "" {
		where = append(where, "work_type = ?")
		args = append(args, wt)
	}
	if sn := httpx.QueryInt64Ptr(r, "statusNodeId"); sn != nil {
		where = append(where, "status_node_id = ?")
		args = append(args, *sn)
	}
	if at := strings.TrimSpace(q.Get("assigneeType")); at != "" {
		where = append(where, "assignee_type = ?")
		args = append(args, at)
	}
	if ar := httpx.QueryInt64Ptr(r, "assigneeRef"); ar != nil {
		where = append(where, "assignee_ref = ?")
		args = append(args, *ar)
	}
	if kw := strings.TrimSpace(q.Get("keyword")); kw != "" {
		if kwID, err := strconv.ParseInt(kw, 10, 64); err == nil {
			where = append(where, "(title LIKE ? OR id = ?)")
			args = append(args, "%"+kw+"%", kwID)
		} else {
			where = append(where, "title LIKE ?")
			args = append(args, "%"+kw+"%")
		}
	}
	if rawCreators := strings.TrimSpace(q.Get("creatorIds")); rawCreators != "" {
		var cids []any
		var ph []string
		for _, part := range strings.Split(rawCreators, ",") {
			if cid, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64); err == nil && cid > 0 {
				cids = append(cids, cid)
				ph = append(ph, "?")
			}
		}
		if len(cids) > 0 {
			where = append(where, "creator_id IN ("+strings.Join(ph, ",")+")")
			args = append(args, cids...)
		}
	}

	sortBy := strings.ToUpper(strings.TrimSpace(q.Get("sortBy")))
	orderSQL := "id DESC"
	if sortBy == "UPDATED" {
		orderSQL = "gmt_modified DESC, id DESC"
	}

	rows, err := d.Store.Conn(r.Context()).QueryContext(
		r.Context(),
		`SELECT `+workitemSelectCols+` FROM workitem WHERE `+strings.Join(where, " AND ")+` ORDER BY `+orderSQL,
		args...,
	)
	if err != nil {
		result.WriteOK(w, result.NewPage([]WorkitemVO{}, 0, page, size))
		return
	}
	defer rows.Close()
	allRows := make([]*workitemRow, 0)
	for rows.Next() {
		if rw, sErr := scanWorkitemRow(rows); sErr == nil {
			allRows = append(allRows, rw)
		}
	}

	watchedSet := make(map[int64]bool)
	if wRows, wErr := d.Store.Conn(r.Context()).QueryContext(r.Context(), `SELECT workitem_id FROM workitem_watcher WHERE tenant_id = ? AND user_id = ?`, wsID, p.UserID); wErr == nil {
		defer wRows.Close()
		for wRows.Next() {
			var wid int64
			if wRows.Scan(&wid) == nil {
				watchedSet[wid] = true
			}
		}
	}

	commentedMap := make(map[int64]string)
	if cRows, cErr := d.Store.Conn(r.Context()).QueryContext(
		r.Context(),
		`SELECT workitem_id, MAX(gmt_create) FROM workitem_comment WHERE tenant_id = ? AND source_type = 'WORKITEM' AND author_type = 'HUMAN' AND author_ref = ? GROUP BY workitem_id`,
		wsID, p.UserID,
	); cErr == nil {
		defer cRows.Close()
		for cRows.Next() {
			var wid int64
			var lastAt sql.NullString
			if cRows.Scan(&wid, &lastAt) == nil && lastAt.Valid {
				commentedMap[wid] = formatDBTime(lastAt.String)
			}
		}
	}

	statusCategory := strings.ToUpper(strings.TrimSpace(q.Get("statusCategory")))
	validCats := map[string]bool{"NEW": true, "IN_PROGRESS": true, "PENDING_DECISION": true, "DONE": true, "CANCELED": true}
	if !validCats[statusCategory] {
		statusCategory = ""
	}
	statusCatSet := make(map[string]bool)
	if rawCats := strings.TrimSpace(q.Get("statusCategories")); rawCats != "" {
		for _, part := range strings.Split(rawCats, ",") {
			c := strings.ToUpper(strings.TrimSpace(part))
			if validCats[c] {
				statusCatSet[c] = true
			}
		}
	}
	pendingDecisionOnly := strings.EqualFold(q.Get("pendingDecisionOnly"), "true")
	mineScope := strings.ToUpper(strings.TrimSpace(q.Get("mineScope")))
	mineScopeSet := make(map[string]bool)
	if rawScopes := strings.TrimSpace(q.Get("mineScopes")); rawScopes != "" {
		for _, part := range strings.Split(rawScopes, ",") {
			ms := strings.ToUpper(strings.TrimSpace(part))
			if ms == "CREATED" || ms == "ASSIGNED" || ms == "WATCHED" || ms == "COMMENTED" {
				mineScopeSet[ms] = true
			}
		}
	}
	tagFilter := strings.TrimSpace(q.Get("tag"))
	schedFilter := strings.ToUpper(strings.TrimSpace(q.Get("scheduledStart")))
	createdFromT, hasCreatedFrom := parseTimeAny(q.Get("createdFrom"))
	createdToT, hasCreatedTo := parseTimeAny(q.Get("createdTo"))

	filtered := make([]WorkitemVO, 0, len(allRows))
	for _, rw := range allRows {
		if hasCreatedFrom || hasCreatedTo {
			if ct, ok := parseTimeAny(rw.GmtCreate); ok {
				if hasCreatedFrom && ct.Before(createdFromT) {
					continue
				}
				if hasCreatedTo && !ct.Before(createdToT) {
					continue
				}
			}
		}
		vo := buildWorkitemVO(r.Context(), d, rw, false)
		watched := watchedSet[vo.ID]
		vo.Watched = &watched
		if mineScope == "COMMENTED" {
			if lastAt, ok := commentedMap[vo.ID]; ok {
				vo.MyLastCommentAt = &lastAt
			}
		}

		// Category filter (hide CANCELED by default unless explicitly requested)
		if len(statusCatSet) > 0 {
			if !statusCatSet[vo.StatusCategory] {
				continue
			}
		} else if statusCategory != "" {
			if vo.StatusCategory != statusCategory {
				continue
			}
		} else if vo.StatusCategory == "CANCELED" {
			continue
		}

		if pendingDecisionOnly && !vo.PendingDecision {
			continue
		}

		matchScope := func(sc string) bool {
			switch sc {
			case "CREATED":
				return rw.CreatorID.Valid && rw.CreatorID.Int64 == p.UserID
			case "ASSIGNED":
				return strings.EqualFold(rw.AssigneeType.String, "HUMAN") && rw.AssigneeRef.Valid && rw.AssigneeRef.Int64 == p.UserID
			case "WATCHED":
				return watchedSet[vo.ID]
			case "COMMENTED":
				_, ok := commentedMap[vo.ID]
				return ok
			default:
				return true
			}
		}
		if len(mineScopeSet) > 0 {
			okAny := false
			for sc := range mineScopeSet {
				if matchScope(sc) {
					okAny = true
					break
				}
			}
			if !okAny {
				continue
			}
		} else if mineScope != "" && !matchScope(mineScope) {
			continue
		}

		if tagFilter != "" {
			hasTag := false
			for _, t := range vo.Tags {
				if t == tagFilter {
					hasTag = true
					break
				}
			}
			if !hasTag {
				continue
			}
		}
		if !matchesTagConditions(vo.Tags, tagConds) {
			continue
		}
		if schedFilter != "" {
			if schedFilter == "ALL" {
				if vo.ScheduledPhase == nil {
					continue
				}
			} else if vo.ScheduledPhase == nil || *vo.ScheduledPhase != schedFilter {
				continue
			}
		}
		if len(squadIDList) > 0 || unassignedSquad {
			itemSquads := workitemSquadIDs(r.Context(), d, wsID, rw)
			if unassignedSquad && len(itemSquads) > 0 {
				continue
			}
			if len(squadIDList) > 0 {
				matchedSq := false
				for _, wanted := range squadIDList {
					if itemSquads[wanted] {
						matchedSq = true
						break
					}
				}
				if !matchedSq {
					continue
				}
			}
		}

		filtered = append(filtered, vo)
	}

	total := int64(len(filtered))
	start := (page - 1) * size
	var pageItems []WorkitemVO
	if start < len(filtered) {
		end := start + size
		if end > len(filtered) {
			end = len(filtered)
		}
		pageItems = filtered[start:end]
	} else {
		pageItems = []WorkitemVO{}
	}
	result.WriteOK(w, result.NewPage(pageItems, total, page, size))
}

func workitemSquadIDs(ctx context.Context, d *app.Deps, tenantID int64, rw *workitemRow) map[int64]bool {
	agentIDs := make(map[int64]bool)
	if strings.EqualFold(rw.AssigneeType.String, "AGENT") && rw.AssigneeRef.Valid {
		agentIDs[rw.AssigneeRef.Int64] = true
	}
	for _, dp := range listWorkitemDispatches(ctx, d, tenantID, rw.ID) {
		if dp.AgentID > 0 {
			agentIDs[dp.AgentID] = true
		}
	}
	out := make(map[int64]bool)
	for agID := range agentIDs {
		rows, err := d.Store.Conn(ctx).QueryContext(ctx, `SELECT squad_id FROM squad_member WHERE tenant_id = ? AND agent_id = ?`, tenantID, agID)
		if err == nil {
			for rows.Next() {
				var sqID int64
				if rows.Scan(&sqID) == nil {
					out[sqID] = true
				}
			}
			_ = rows.Close()
		}
	}
	return out
}

func addWorkitemComment(ctx context.Context, d *app.Deps, tenantID, workitemID int64, authorType string, authorRef int64, contentMd string, targetHumanIDs, targetAgentIDs []int64) (CommentVO, *result.BizError) {
	row, err := loadActiveWorkitem(ctx, d, workitemID)
	if err != nil || row == nil || row.TenantID != tenantID {
		return CommentVO{}, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK)
	}

	type mentionedHuman struct {
		ID   int64
		Name string
	}
	mentions := make([]mentionedHuman, 0)
	seenHuman := make(map[int64]bool)
	for _, hid := range targetHumanIDs {
		if hid <= 0 || seenHuman[hid] {
			continue
		}
		var memberCnt int
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM org_member WHERE tenant_id = ? AND user_id = ? AND status = 0 AND is_deleted = 0`,
			tenantID, hid,
		).Scan(&memberCnt)
		if memberCnt == 0 {
			return CommentVO{}, result.FromErrorDef(result.ErrWorkspaceNotMember, http.StatusForbidden)
		}
		uname := resolveActorName(ctx, d, "HUMAN", hid)
		if uname == "" {
			return CommentVO{}, result.FromErrorDef(result.ErrWorkspaceNotMember, http.StatusForbidden)
		}
		seenHuman[hid] = true
		mentions = append(mentions, mentionedHuman{ID: hid, Name: uname})
	}
	if len(mentions) == 0 && strings.TrimSpace(contentMd) != "" {
		cands := buildMentionCandidates(ctx, d, tenantID, row, "", 100)
		byName := make(map[string][]ParticipantVO)
		for _, c := range cands {
			if c.TargetType == "HUMAN" && c.Name != "" {
				byName[c.Name] = append(byName[c.Name], c)
			}
		}
		for name, list := range byName {
			if len(list) == 1 && containsPlainMention(contentMd, name) && !seenHuman[list[0].UserID] {
				seenHuman[list[0].UserID] = true
				mentions = append(mentions, mentionedHuman{ID: list[0].UserID, Name: name})
			}
		}
	}

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO workitem_comment (tenant_id, source_type, workitem_id, author_type, author_ref, content_md)
		 VALUES (?, 'WORKITEM', ?, ?, ?, ?)`,
		tenantID, workitemID, authorType, authorRef, contentMd,
	)
	if err != nil {
		return CommentVO{}, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	cid, _ := res.LastInsertId()

	for _, mh := range mentions {
		_, _ = d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO workitem_comment_mention (tenant_id, source_type, workitem_id, comment_id, target_type, target_ref, display_name_snapshot)
			 VALUES (?, 'WORKITEM', ?, ?, 'HUMAN', ?, ?)`,
			tenantID, workitemID, cid, mh.ID, mh.Name,
		)
	}
	seenAgent := make(map[int64]bool)
	for _, agID := range targetAgentIDs {
		if agID <= 0 || seenAgent[agID] {
			continue
		}
		seenAgent[agID] = true
		agName := resolveActorName(ctx, d, "AGENT", agID)
		_, _ = d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO workitem_comment_mention (tenant_id, source_type, workitem_id, comment_id, target_type, target_ref, display_name_snapshot)
			 VALUES (?, 'WORKITEM', ?, ?, 'AGENT', ?, ?)`,
			tenantID, workitemID, cid, agID, agName,
		)
		_, _ = d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO workitem_comment_delivery (tenant_id, source_type, workitem_id, comment_id, target_agent_id, status)
			 VALUES (?, 'WORKITEM', ?, ?, ?, 'PENDING')`,
			tenantID, workitemID, cid, agID,
		)
	}

	writeWorkitemEvent(ctx, d, tenantID, workitemID, "COMMENT", nil, nil, authorType, &authorRef, nil)
	var gmtCreate string
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT gmt_create FROM workitem_comment WHERE id = ?`, cid).Scan(&gmtCreate)
	if gmtCreate == "" {
		gmtCreate = nowMillisStr()
	}
	cm := contentMd
	return CommentVO{
		ID:         cid,
		WorkitemID: workitemID,
		AuthorType: authorType,
		AuthorRef:  authorRef,
		ContentMd:  &cm,
		GmtCreate:  formatDBTime(gmtCreate),
	}, nil
}

func containsPlainMention(text, name string) bool {
	needle := "@" + name
	idx := 0
	for idx < len(text) {
		pos := strings.Index(text[idx:], needle)
		if pos < 0 {
			return false
		}
		abs := idx + pos
		end := abs + len(needle)
		leftOK := abs == 0
		if !leftOK {
			r := []rune(text[:abs])
			leftOK = isMentionBoundaryRune(r[len(r)-1])
		}
		rightOK := end == len(text)
		if !rightOK {
			r := []rune(text[end:])
			rightOK = isMentionBoundaryRune(r[0])
		}
		if leftOK && rightOK {
			return true
		}
		idx = abs + 1
	}
	return false
}

func isMentionBoundaryRune(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case ',', '.', ';', ':', '!', '?', ')', ']', '}', '，', '。', '；', '：', '！', '？', '）', '】', '」':
		return true
	default:
		return false
	}
}

func queryCommentsByWorkitem(ctx context.Context, d *app.Deps, tenantID, workitemID int64) []CommentVO {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, workitem_id, author_type, author_ref, content_md, gmt_create
		 FROM workitem_comment WHERE tenant_id = ? AND source_type = 'WORKITEM' AND workitem_id = ? ORDER BY id ASC`,
		tenantID, workitemID,
	)
	out := make([]CommentVO, 0)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var c CommentVO
		var cm sql.NullString
		var gc string
		if rows.Scan(&c.ID, &c.WorkitemID, &c.AuthorType, &c.AuthorRef, &cm, &gc) == nil {
			c.ContentMd = nullStrPtr(cm)
			c.GmtCreate = formatDBTime(gc)
			out = append(out, c)
		}
	}
	return out
}

func queryTimelineEvents(ctx context.Context, d *app.Deps, tenantID, workitemID int64) []EventVO {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, event_type, from_val, to_val, actor_type, actor_ref, detail_json, gmt_create
		 FROM workitem_event WHERE tenant_id = ? AND workitem_id = ? ORDER BY id ASC`,
		tenantID, workitemID,
	)
	out := make([]EventVO, 0)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id                           int64
			evType                       string
			fromVal, toVal, actType, det sql.NullString
			actRef                       sql.NullInt64
			gc                           string
		)
		if rows.Scan(&id, &evType, &fromVal, &toVal, &actType, &actRef, &det, &gc) == nil {
			vo := EventVO{
				ID:         id,
				EventType:  evType,
				FromVal:    nullStrPtr(fromVal),
				ToVal:      nullStrPtr(toVal),
				ActorType:  nullStrPtr(actType),
				ActorRef:   nullInt64Ptr(actRef),
				DetailJSON: nullStrPtr(det),
				GmtCreate:  formatDBTime(gc),
			}
			if actType.Valid && actRef.Valid {
				an := resolveActorName(ctx, d, actType.String, actRef.Int64)
				if an != "" {
					vo.ActorName = &an
				}
				adn := resolveActorDisplayName(ctx, d, actType.String, actRef.Int64)
				if adn != "" {
					vo.ActorDisplayName = &adn
				}
			}
			vo.FromValDisplay = resolveEventValDisplay(ctx, d, evType, fromVal, det, "fromType")
			vo.ToValDisplay = resolveEventValDisplay(ctx, d, evType, toVal, det, "toType")
			out = append(out, vo)
		}
	}
	return out
}

func resolveEventValDisplay(ctx context.Context, d *app.Deps, evType string, val, det sql.NullString, typeKey string) *string {
	if !val.Valid || strings.TrimSpace(val.String) == "" {
		return nil
	}
	v := val.String
	if evType != "ASSIGN" {
		return &v
	}
	ref, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return &v
	}
	if det.Valid && det.String != "" {
		var m map[string]any
		if json.Unmarshal([]byte(det.String), &m) == nil {
			if tStr, ok := m[typeKey].(string); ok && (tStr == "HUMAN" || tStr == "AGENT") {
				disp := resolveActorDisplayName(ctx, d, tStr, ref)
				if disp != "" {
					return &disp
				}
			}
		}
	}
	disp := resolveActorDisplayName(ctx, d, "HUMAN", ref)
	if disp != "" {
		return &disp
	}
	return &v
}

func buildUnifiedTimeline(ctx context.Context, d *app.Deps, tenantID, workitemID int64, _ i18n.Locale) []TimelineItemVO {
	comments := queryCommentsByWorkitem(ctx, d, tenantID, workitemID)
	events := queryTimelineEvents(ctx, d, tenantID, workitemID)

	interactionsByComment := make(map[int64][]CommentInteractionVO)
	if iRows, iErr := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, comment_id, target_agent_id, dispatch_id, status, error FROM workitem_comment_delivery WHERE tenant_id = ? AND source_type = 'WORKITEM' AND workitem_id = ? ORDER BY id ASC`,
		tenantID, workitemID,
	); iErr == nil {
		defer iRows.Close()
		for iRows.Next() {
			var cid int64
			var iv CommentInteractionVO
			var dpID sql.NullInt64
			var errStr sql.NullString
			if iRows.Scan(&iv.ID, &cid, &iv.TargetAgentID, &dpID, &iv.Status, &errStr) == nil {
				iv.DispatchID = nullInt64Ptr(dpID)
				iv.Error = nullStrPtr(errStr)
				an := resolveActorName(ctx, d, "AGENT", iv.TargetAgentID)
				if an != "" {
					iv.AgentName = &an
				}
				interactionsByComment[cid] = append(interactionsByComment[cid], iv)
			}
		}
	}

	items := make([]TimelineItemVO, 0, len(comments)+len(events))
	for _, c := range comments {
		aid := c.AuthorRef
		at := c.AuthorType
		an := resolveActorDisplayName(ctx, d, c.AuthorType, c.AuthorRef)
		var anPtr *string
		if an != "" {
			anPtr = &an
		}
		ints := interactionsByComment[c.ID]
		if ints == nil {
			ints = []CommentInteractionVO{}
		}
		items = append(items, TimelineItemVO{
			ID:           c.ID,
			Type:         "comment",
			AuthorID:     &aid,
			AuthorName:   anPtr,
			AuthorType:   &at,
			IsAgent:      c.AuthorType == "AGENT",
			Content:      c.ContentMd,
			GmtCreate:    c.GmtCreate,
			Interactions: ints,
		})
	}
	for _, e := range events {
		et := e.EventType
		var notePtr *string
		if et == "STATUS_CHANGE" && e.DetailJSON != nil {
			var det map[string]any
			if json.Unmarshal([]byte(*e.DetailJSON), &det) == nil {
				if src, _ := det["source"].(string); src == "HUMAN" {
					if rsn, _ := det["reason"].(string); strings.TrimSpace(rsn) != "" {
						tr := strings.TrimSpace(rsn)
						notePtr = &tr
					}
				}
			}
		}
		var opPtr *string
		if (et == "STATUS_CHANGE" || et == "ASSIGN" || et == "TAG_CHANGE" || et == "EXECUTION_CONTROL" || et == "DELIVERY_CONTROL") &&
			e.ActorType != nil && *e.ActorType != "SYSTEM" && e.ActorRef != nil && *e.ActorRef > 0 && e.ActorDisplayName != nil {
			opPtr = e.ActorDisplayName
		}
		content := formatEventContent(et, e.FromValDisplay, e.ToValDisplay, opPtr)
		items = append(items, TimelineItemVO{
			ID:                  e.ID,
			Type:                "system",
			AuthorID:            e.ActorRef,
			AuthorName:          e.ActorDisplayName,
			AuthorType:          e.ActorType,
			IsAgent:             e.ActorType != nil && *e.ActorType == "AGENT",
			Content:             &content,
			EventType:           &et,
			FromValDisplay:      e.FromValDisplay,
			ToValDisplay:        e.ToValDisplay,
			OperatorDisplayName: opPtr,
			Note:                notePtr,
			GmtCreate:           e.GmtCreate,
			Interactions:        []CommentInteractionVO{},
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].GmtCreate != items[j].GmtCreate {
			return items[i].GmtCreate > items[j].GmtCreate
		}
		if items[i].ID != items[j].ID {
			return items[i].ID > items[j].ID
		}
		return items[i].Type > items[j].Type
	})
	return items
}

func formatEventContent(eventType string, fromVal, toVal, operator *string) string {
	labelMap := map[string]string{
		"CREATE":        "创建工单",
		"EDIT":          "更新内容",
		"STATUS_CHANGE": "状态流转",
		"ASSIGN":        "变更负责人",
		"COMMENT":       "发表评论",
		"TAG_CHANGE":    "变更标签",
		"DELETE":        "删除工单",
		"RESTORE":       "恢复工单",
	}
	base := labelMap[eventType]
	if base == "" {
		base = eventType
	}
	if fromVal != nil && toVal != nil {
		base += ": " + *fromVal + " → " + *toVal
	} else if toVal != nil {
		base += ": " + *toVal
	}
	if operator != nil && *operator != "" {
		base += " （操作人：" + *operator + "）"
	}
	return base
}

func buildDeliveryProgress(ctx context.Context, d *app.Deps, tenantID int64, w *workitemRow) DeliveryProgressVO {
	dispatches := listWorkitemDispatches(ctx, d, tenantID, w.ID)
	executions := make([]DispatchAttemptVO, 0, len(dispatches))
	nodes := make([]ProcessGraphNodeVO, 0, len(dispatches))
	edges := make([]ProcessGraphEdgeVO, 0)
	var totalDur int64
	allTerminal := true

	for _, dp := range dispatches {
		if !isDispatchTerminal(dp.Status) {
			allTerminal = false
		}
		var dur int64
		tStart, ok1 := parseTimeAny(dp.GmtCreate)
		tEnd, ok2 := parseTimeAny(dp.GmtModified)
		if ok1 {
			if isDispatchTerminal(dp.Status) && ok2 && tEnd.After(tStart) {
				dur = tEnd.Sub(tStart).Milliseconds()
			} else if !isDispatchTerminal(dp.Status) {
				dur = time.Since(tStart).Milliseconds()
			}
		}
		totalDur += dur
		var agName *string
		if an := resolveActorName(ctx, d, "AGENT", dp.AgentID); an != "" {
			agName = &an
		}
		var stepName *string
		if dp.SdlcStepID.Valid {
			var sn string
			if d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT name FROM sdlc_step WHERE id = ?`, dp.SdlcStepID.Int64).Scan(&sn) == nil {
				stepName = &sn
			}
		}
		var execName *string
		if dp.ExecutorID.Valid {
			var en string
			if d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT name FROM executor WHERE id = ?`, dp.ExecutorID.Int64).Scan(&en) == nil {
				execName = &en
			}
		}
		executions = append(executions, DispatchAttemptVO{
			DispatchID:   dp.ID,
			AgentID:      dp.AgentID,
			AgentName:    agName,
			StepID:       nullInt64Ptr(dp.SdlcStepID),
			StepName:     stepName,
			ExecutorID:   nullInt64Ptr(dp.ExecutorID),
			ExecutorName: execName,
			Attempt:      dp.Attempt,
			Status:       dp.Status,
			Error:        nullStrPtr(dp.Error),
			StartedAt:    formatDBTime(dp.GmtCreate),
			UpdatedAt:    formatDBTime(dp.GmtModified),
			DurationMs:   dur,
			SubSteps:     []SubStepVO{},
		})
		dpID := dp.ID
		agID := dp.AgentID
		stAt := formatDBTime(dp.GmtCreate)
		durCopy := dur
		nodes = append(nodes, ProcessGraphNodeVO{
			Key:        fmt.Sprintf("dispatch:%d", dp.ID),
			DispatchID: &dpID,
			AgentID:    &agID,
			AgentName:  agName,
			StepID:     nullInt64Ptr(dp.SdlcStepID),
			StepName:   stepName,
			Status:     dp.Status,
			StartedAt:  &stAt,
			DurationMs: &durCopy,
			Error:      nullStrPtr(dp.Error),
		})
	}

	steps := make([]DeliveryStepVO, 0)
	if w.SdlcID.Valid {
		sRows, err := d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT id, code, name FROM sdlc_step WHERE tenant_id = ? AND sdlc_id = ? AND is_deleted = 0 AND step_order > 0 ORDER BY step_order ASC`,
			tenantID, w.SdlcID.Int64,
		)
		if err == nil {
			defer sRows.Close()
			for sRows.Next() {
				var sid int64
				var scode sql.NullString
				var sname string
				if sRows.Scan(&sid, &scode, &sname) == nil {
					st := "pending"
					if w.CurrentStepID.Valid && w.CurrentStepID.Int64 == sid {
						st = "active"
					}
					steps = append(steps, DeliveryStepVO{
						StepID:   sid,
						StepKey:  nullStrPtr(scode),
						Name:     sname,
						Status:   st,
						SubSteps: []SubStepVO{},
						Attempts: []DispatchAttemptVO{},
					})
				}
			}
		}
	}

	var closedInt int
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT closed FROM workitem_execution_control WHERE tenant_id = ? AND workitem_id = ?`, tenantID, w.ID).Scan(&closedInt)
	closed := closedInt == 1
	var reopenKey *string
	if !allTerminal {
		rk := "dispatch.recovery.cancel_pending"
		reopenKey = &rk
	}

	return DeliveryProgressVO{
		Executions:       executions,
		Steps:            steps,
		Agents:           []AgentDeliveryProgressVO{},
		ProcessGraph:     ProcessGraphVO{Nodes: nodes, Edges: edges},
		TotalDurationMs:  totalDur,
		Closed:           closed,
		CanReopen:        closed && allTerminal,
		ReopenReasonKey:  reopenKey,
		ReopenReasonArgs: []string{},
	}
}

func toHumanParticipant(ctx context.Context, d *app.Deps, uid int64, roleName string) *ParticipantVO {
	var username string
	var nick, delUser sql.NullString
	var status, isDel int
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT username, nickname, status, is_deleted, deleted_username FROM user WHERE id = ?`,
		uid,
	).Scan(&username, &nick, &status, &isDel, &delUser)
	if err != nil {
		return nil
	}
	name := username
	if nick.Valid && strings.TrimSpace(nick.String) != "" {
		name = strings.TrimSpace(nick.String)
	} else if isDel == 1 && delUser.Valid && strings.TrimSpace(delUser.String) != "" {
		name = strings.TrimSpace(delUser.String)
	}
	stStr := strconv.Itoa(status)
	return &ParticipantVO{
		UserID:     uid,
		TargetType: "HUMAN",
		Name:       name,
		DisplayID:  strconv.FormatInt(uid, 10),
		Role:       "HUMAN",
		RoleName:   roleName,
		IsAgent:    false,
		Online:     false,
		Status:     &stStr,
	}
}

func toAgentParticipant(ctx context.Context, d *app.Deps, tenantID, agentID int64) *ParticipantVO {
	var name, status string
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT name, status FROM agent WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		agentID, tenantID,
	).Scan(&name, &status)
	if err != nil {
		return nil
	}
	execStatus := "OFFLINE"
	if d.OnlineExecutorIDs != nil && len(d.OnlineExecutorIDs(agentID)) > 0 {
		execStatus = "ONLINE"
	} else {
		var onlineCnt int
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM executor WHERE tenant_id = ? AND agent_id = ? AND is_deleted = 0 AND status IN ('ONLINE', 'BUSY')`,
			tenantID, agentID,
		).Scan(&onlineCnt)
		if onlineCnt > 0 {
			execStatus = "ONLINE"
		}
	}
	return &ParticipantVO{
		UserID:         agentID,
		TargetType:     "AGENT",
		Name:           name,
		DisplayID:      strconv.FormatInt(agentID, 10),
		Role:           "AGENT",
		RoleName:       "开发小队成员",
		IsAgent:        true,
		Online:         execStatus == "ONLINE" || execStatus == "BUSY",
		Status:         &status,
		ExecutorStatus: &execStatus,
	}
}

func buildParticipants(ctx context.Context, d *app.Deps, tenantID int64, w *workitemRow) []ParticipantVO {
	humanOrder := make([]int64, 0)
	seenHuman := make(map[int64]bool)
	addH := func(uid int64) {
		if uid > 0 && !seenHuman[uid] {
			seenHuman[uid] = true
			humanOrder = append(humanOrder, uid)
		}
	}
	if w.CreatorID.Valid {
		addH(w.CreatorID.Int64)
	}
	if strings.EqualFold(w.AssigneeType.String, "HUMAN") && w.AssigneeRef.Valid {
		addH(w.AssigneeRef.Int64)
	}
	for _, c := range queryCommentsByWorkitem(ctx, d, tenantID, w.ID) {
		if c.AuthorType == "HUMAN" {
			addH(c.AuthorRef)
		}
	}
	if mRows, mErr := d.Store.Conn(ctx).QueryContext(ctx, `SELECT target_ref FROM workitem_comment_mention WHERE tenant_id = ? AND workitem_id = ? AND target_type = 'HUMAN'`, tenantID, w.ID); mErr == nil {
		defer mRows.Close()
		for mRows.Next() {
			var hid int64
			if mRows.Scan(&hid) == nil {
				addH(hid)
			}
		}
	}

	out := make([]ParticipantVO, 0)
	for _, hid := range humanOrder {
		if hp := toHumanParticipant(ctx, d, hid, "真人"); hp != nil {
			out = append(out, *hp)
		}
	}

	agentOrder := make([]int64, 0)
	seenAgent := make(map[int64]bool)
	addA := func(aid int64) {
		if aid > 0 && !seenAgent[aid] {
			seenAgent[aid] = true
			agentOrder = append(agentOrder, aid)
		}
	}
	for _, dp := range listWorkitemDispatches(ctx, d, tenantID, w.ID) {
		addA(dp.AgentID)
	}
	if strings.EqualFold(w.AssigneeType.String, "AGENT") && w.AssigneeRef.Valid {
		addA(w.AssigneeRef.Int64)
	}
	for _, aid := range agentOrder {
		if ap := toAgentParticipant(ctx, d, tenantID, aid); ap != nil {
			out = append(out, *ap)
		}
	}
	return out
}

func buildMentionCandidates(ctx context.Context, d *app.Deps, tenantID int64, w *workitemRow, query string, limit int) []ParticipantVO {
	qLower := strings.ToLower(strings.TrimSpace(query))
	matches := func(pv ParticipantVO) bool {
		if qLower == "" {
			return true
		}
		return strings.Contains(strings.ToLower(pv.Name), qLower) ||
			strings.Contains(strings.ToLower(pv.DisplayID), qLower) ||
			strings.Contains(strings.ToLower(pv.RoleName), qLower)
	}
	seen := make(map[string]bool)
	out := make([]ParticipantVO, 0)
	push := func(pv ParticipantVO) {
		key := pv.TargetType + ":" + strconv.FormatInt(pv.UserID, 10)
		if !seen[key] && pv.Name != "" && matches(pv) {
			seen[key] = true
			out = append(out, pv)
		}
	}
	for _, pv := range buildParticipants(ctx, d, tenantID, w) {
		push(pv)
	}
	if aRows, aErr := d.Store.Conn(ctx).QueryContext(ctx, `SELECT id FROM agent WHERE tenant_id = ? AND is_deleted = 0 AND online_version_id IS NOT NULL ORDER BY id ASC`, tenantID); aErr == nil {
		defer aRows.Close()
		for aRows.Next() {
			var aid int64
			if aRows.Scan(&aid) == nil {
				if ap := toAgentParticipant(ctx, d, tenantID, aid); ap != nil {
					push(*ap)
				}
			}
		}
	}
	if mRows, mErr := d.Store.Conn(ctx).QueryContext(ctx, `SELECT user_id FROM org_member WHERE tenant_id = ? AND status = 0 AND is_deleted = 0 ORDER BY id ASC`, tenantID); mErr == nil {
		defer mRows.Close()
		for mRows.Next() {
			var uid int64
			if mRows.Scan(&uid) == nil {
				if hp := toHumanParticipant(ctx, d, uid, "真人"); hp != nil {
					push(*hp)
				}
			}
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func listValidWatchers(ctx context.Context, d *app.Deps, tenantID, workitemID int64) []ParticipantVO {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT w.user_id FROM workitem_watcher w
		 JOIN org_member m ON m.tenant_id = w.tenant_id AND m.user_id = w.user_id AND m.status = 0 AND m.is_deleted = 0
		 JOIN user u ON u.id = w.user_id AND u.is_deleted = 0
		 WHERE w.tenant_id = ? AND w.workitem_id = ? ORDER BY w.id ASC`,
		tenantID, workitemID,
	)
	out := make([]ParticipantVO, 0)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var uid int64
		if rows.Scan(&uid) == nil {
			if hp := toHumanParticipant(ctx, d, uid, "关注人"); hp != nil {
				out = append(out, *hp)
			}
		}
	}
	return out
}

func currentWatchState(ctx context.Context, d *app.Deps, tenantID, workitemID, userID int64) WatchStateVO {
	var cnt int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM workitem_watcher WHERE tenant_id = ? AND workitem_id = ? AND user_id = ?`,
		tenantID, workitemID, userID,
	).Scan(&cnt)
	watchers := listValidWatchers(ctx, d, tenantID, workitemID)
	return WatchStateVO{
		WorkitemID:   workitemID,
		Watched:      cnt > 0,
		WatcherCount: len(watchers),
	}
}
