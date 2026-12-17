package phase7

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/authctx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const (
	sourceTypeScheduledTask    = "SCHEDULED_TASK"
	sourceTypeScheduledTaskRun = "SCHEDULED_TASK_RUN"
	requirementDocArtifactType = "REQUIREMENT_DOC"
	scheduledSnapshotSchema    = "autowonder.scheduledTaskExecutionSnapshot.v1"

	reasonDatabaseUpgradeRequired = "DATABASE_UPGRADE_REQUIRED"
	reasonFeatureDisabled         = "FEATURE_DISABLED"
	reasonClusterNotReady         = "CLUSTER_NOT_READY"
)

type ScheduledTaskCapabilityVO struct {
	Available    bool    `json:"available"`
	Mode         string  `json:"mode"`
	ClusterReady bool    `json:"clusterReady"`
	Reason       *string `json:"reason"`
}

type ScheduledTaskVO struct {
	ID                     int64   `json:"id"`
	Name                   string  `json:"name"`
	InstructionMd          string  `json:"instructionMd"`
	SquadID                int64   `json:"squadId"`
	InitialAgentID         int64   `json:"initialAgentId"`
	ScheduleType           string  `json:"scheduleType"`
	RunAt                  *string `json:"runAt"`
	CronExpression         *string `json:"cronExpression"`
	Timezone               string  `json:"timezone"`
	SessionMode            string  `json:"sessionMode"`
	OverlapPolicy          string  `json:"overlapPolicy"`
	MisfirePolicy          string  `json:"misfirePolicy"`
	StartDeadlineSeconds   int     `json:"startDeadlineSeconds"`
	AffinityTimeoutSeconds int     `json:"affinityTimeoutSeconds"`
	Status                 string  `json:"status"`
	NextFireAt             *string `json:"nextFireAt"`
	LastFireAt             *string `json:"lastFireAt"`
	GmtCreate              string  `json:"gmtCreate"`
	GmtModified            string  `json:"gmtModified"`
	CreatorID              int64   `json:"creatorId"`
	ModifierID             *int64  `json:"modifierId"`
	Version                int     `json:"version"`
}

type ScheduledTaskSummaryVO struct {
	Running      int64 `json:"running"`
	Today        int64 `json:"today"`
	Success30d   int64 `json:"success30d"`
	Completed30d int64 `json:"completed30d"`
	Attention    int64 `json:"attention"`
}

type ScheduledTaskHealthVO struct {
	Completed30d int64 `json:"completed30d"`
	Success30d   int64 `json:"success30d"`
}

type ScheduledTaskRunVO struct {
	ID              int64   `json:"id"`
	ScheduledTaskID int64   `json:"scheduledTaskId"`
	TriggerType     string  `json:"triggerType"`
	ScheduledAt     string  `json:"scheduledAt"`
	StartedAt       *string `json:"startedAt"`
	FinishedAt      *string `json:"finishedAt"`
	Status          string  `json:"status"`
	SkipReason      *string `json:"skipReason"`
	CurrentAgentID  *int64  `json:"currentAgentId"`
	SdlcID          *int64  `json:"sdlcId"`
	CurrentStepID   *int64  `json:"currentStepId"`
	DegradedResume  bool    `json:"degradedResume"`
	DegradedReason  *string `json:"degradedReason"`
	ResultSummary   *string `json:"resultSummary"`
	Error           *string `json:"error"`
	Version         int     `json:"version"`
	GmtCreate       string  `json:"gmtCreate"`
	GmtModified     string  `json:"gmtModified"`
}

type ScheduledTaskRunDetailVO struct {
	ScheduledTaskRunVO
	SquadID         int64          `json:"squadId"`
	InitialAgentID  int64          `json:"initialAgentId"`
	SessionMode     string         `json:"sessionMode"`
	ResumeFromRunID *int64         `json:"resumeFromRunId"`
	OwnerID         int64          `json:"ownerId"`
	Snapshot        map[string]any `json:"snapshot"`
	ExecutorID      *int64         `json:"executorId"`
}

type ScheduledRunMentionCandidateVO struct {
	UserID                    int64   `json:"userId"`
	TargetType                string  `json:"targetType"`
	Name                      string  `json:"name"`
	DisplayID                 string  `json:"displayId"`
	IsAgent                   bool    `json:"isAgent"`
	Online                    bool    `json:"online"`
	ExecutorStatus            string  `json:"executorStatus"`
	SquadName                 *string `json:"squadName"`
	CurrentSquad              bool    `json:"currentSquad"`
	Mentionable               bool    `json:"mentionable"`
	MentionDisabledReason     *string `json:"mentionDisabledReason"`
	MentionDisabledReasonCode *string `json:"mentionDisabledReasonCode"`
}

type scheduledArtifactVO struct {
	ID              int64   `json:"id"`
	TenantID        int64   `json:"tenantId"`
	SourceType      string  `json:"sourceType"`
	WorkitemID      int64   `json:"workitemId"`
	DispatchID      *int64  `json:"dispatchId"`
	Name            string  `json:"name"`
	Type            string  `json:"type"`
	OssRef          string  `json:"ossRef"`
	DownloadURL     string  `json:"downloadUrl,omitempty"`
	Size            *int64  `json:"size"`
	MetaJSON        *string `json:"metaJson"`
	ExternalExposed bool    `json:"externalExposed"`
	GmtCreate       string  `json:"gmtCreate"`
}

type scheduledCommentVO struct {
	ID         int64            `json:"id"`
	WorkitemID int64            `json:"workitemId"`
	SourceType string           `json:"sourceType"`
	AuthorType string           `json:"authorType"`
	AuthorRef  int64            `json:"authorRef"`
	AuthorName string           `json:"authorName"`
	ContentMd  string           `json:"contentMd"`
	GmtCreate  string           `json:"gmtCreate"`
	Mentions   []map[string]any `json:"mentions"`
}

func registerScheduledTaskRoutes(reg *registry.Registry, d *app.Deps) {
	// 1. Capability endpoint (never fails with 30006; inspects live config + schema)
	handleRoute(reg, "scheduledtask.ScheduledTaskCapabilityController.get:GET:/api/capabilities/scheduled-task", http.MethodGet, "/api/capabilities/scheduled-task", func(w http.ResponseWriter, r *http.Request) {
		if _, _, be := requireWorkspace(r, d, "READ_ONLY", "查看定时任务能力"); be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, inspectScheduledTaskCapability(r.Context(), d))
	})

	// 2. ScheduledTaskController (13 routes)
	handleRoute(reg, "scheduledtask.ScheduledTaskController.list:GET:/api/scheduled-tasks", http.MethodGet, "/api/scheduled-tasks", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireScheduledWorkspace(r, d, "READ_ONLY", "查看定时任务")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleScheduledTaskList(w, r, d, wsID)
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskController.preview:GET:/api/scheduled-tasks/preview", http.MethodGet, "/api/scheduled-tasks/preview", func(w http.ResponseWriter, r *http.Request) {
		_, _, be := requireScheduledWorkspace(r, d, "READ_ONLY", "查看定时任务")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		cronExpr := strings.TrimSpace(r.URL.Query().Get("cronExpression"))
		tz := strings.TrimSpace(r.URL.Query().Get("timezone"))
		if tz == "" {
			tz = "Asia/Shanghai"
		}
		count := httpx.QueryInt(r, "count", 5)
		if count < 1 {
			count = 1
		}
		if count > 20 {
			count = 20
		}
		times, cErr := previewCronSchedule(cronExpr, tz, nowUTC(), count)
		if cErr != nil {
			result.WriteError(w, r, cErr)
			return
		}
		out := make([]string, 0, len(times))
		for _, t := range times {
			out = append(out, t.UTC().Format("2006-01-02T15:04:05Z"))
		}
		result.WriteOK(w, out)
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskController.summary:GET:/api/scheduled-tasks/summary", http.MethodGet, "/api/scheduled-tasks/summary", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireScheduledWorkspace(r, d, "READ_ONLY", "查看定时任务")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleScheduledTaskSummary(w, r, d, wsID)
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskController.create:POST:/api/scheduled-tasks", http.MethodPost, "/api/scheduled-tasks", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireScheduledWorkspace(r, d, "READ_WRITE", "创建定时任务", "SCHEDULED_TASK")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleScheduledTaskCreate(w, r, d, p, wsID)
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskController.get:GET:/api/scheduled-tasks/{id}", http.MethodGet, "/api/scheduled-tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireScheduledWorkspace(r, d, "READ_ONLY", "查看定时任务")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		vo, be := loadScheduledTaskVO(r.Context(), d, wsID, id)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, vo)
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskController.update:PUT:/api/scheduled-tasks/{id}", http.MethodPut, "/api/scheduled-tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireScheduledWorkspace(r, d, "READ_WRITE", "更新定时任务", "SCHEDULED_TASK")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleScheduledTaskUpdate(w, r, d, p, wsID)
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskController.enable:POST:/api/scheduled-tasks/{id}/enable", http.MethodPost, "/api/scheduled-tasks/{id}/enable", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireScheduledWorkspace(r, d, "READ_WRITE", "启用定时任务", "SCHEDULED_TASK")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleScheduledTaskTransition(w, r, d, p, wsID, "ENABLE")
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskController.pause:POST:/api/scheduled-tasks/{id}/pause", http.MethodPost, "/api/scheduled-tasks/{id}/pause", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireScheduledWorkspace(r, d, "READ_WRITE", "暂停定时任务", "SCHEDULED_TASK")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleScheduledTaskTransition(w, r, d, p, wsID, "PAUSE")
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskController.archive:POST:/api/scheduled-tasks/{id}/archive", http.MethodPost, "/api/scheduled-tasks/{id}/archive", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireScheduledWorkspace(r, d, "READ_WRITE", "归档定时任务", "SCHEDULED_TASK")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleScheduledTaskTransition(w, r, d, p, wsID, "ARCHIVE")
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskController.delete:DELETE:/api/scheduled-tasks/{id}", http.MethodDelete, "/api/scheduled-tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireScheduledWorkspace(r, d, "READ_WRITE", "删除定时任务", "SCHEDULED_TASK")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleScheduledTaskDelete(w, r, d, p, wsID)
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskController.runNow:POST:/api/scheduled-tasks/{id}/run-now", http.MethodPost, "/api/scheduled-tasks/{id}/run-now", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireScheduledWorkspace(r, d, "READ_WRITE", "立即运行定时任务", "SCHEDULED_TASK")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleScheduledTaskRunNow(w, r, d, p, wsID)
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskController.runs:GET:/api/scheduled-tasks/{id}/runs", http.MethodGet, "/api/scheduled-tasks/{id}/runs", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireScheduledWorkspace(r, d, "READ_ONLY", "查看定时任务")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if _, be := loadScheduledTaskVO(r.Context(), d, wsID, id); be != nil {
			result.WriteError(w, r, be)
			return
		}
		size := httpx.QueryInt(r, "size", 20)
		if size < 1 {
			size = 1
		}
		if size > 100 {
			size = 100
		}
		offset := httpx.QueryInt(r, "offset", 0)
		if offset < 0 {
			offset = 0
		}
		runs, err := listScheduledRunsByTask(r.Context(), d, wsID, id, size, offset)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		result.WriteOK(w, runs)
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskController.health:GET:/api/scheduled-tasks/{id}/health", http.MethodGet, "/api/scheduled-tasks/{id}/health", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireScheduledWorkspace(r, d, "READ_ONLY", "查看定时任务")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if _, be := loadScheduledTaskVO(r.Context(), d, wsID, id); be != nil {
			result.WriteError(w, r, be)
			return
		}
		since := toDBTime(nowUTC().Add(-30 * 24 * time.Hour))
		var completed, succeeded int64
		_ = d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT COUNT(1) FROM scheduled_task_run
			 WHERE workspace_id = ? AND scheduled_task_id = ? AND status IN ('SUCCEEDED','FAILED','TIMED_OUT','CANCELED') AND gmt_create >= ?`,
			wsID, id, since,
		).Scan(&completed)
		_ = d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT COUNT(1) FROM scheduled_task_run
			 WHERE workspace_id = ? AND scheduled_task_id = ? AND status = 'SUCCEEDED' AND gmt_create >= ?`,
			wsID, id, since,
		).Scan(&succeeded)
		result.WriteOK(w, ScheduledTaskHealthVO{Completed30d: completed, Success30d: succeeded})
	})

	// 3. ScheduledTaskDocumentController (3 routes)
	handleRoute(reg, "scheduledtask.ScheduledTaskDocumentController.list:GET:/api/scheduled-tasks/{id}/documents", http.MethodGet, "/api/scheduled-tasks/{id}/documents", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireScheduledWorkspace(r, d, "READ_ONLY", "查看定时任务文档")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if _, be := loadScheduledTaskVO(r.Context(), d, wsID, id); be != nil {
			result.WriteError(w, r, be)
			return
		}
		docs, err := listArtifactsByOwner(r.Context(), d, wsID, sourceTypeScheduledTask, id, requirementDocArtifactType)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		result.WriteOK(w, docs)
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskDocumentController.upload:POST:/api/scheduled-tasks/{id}/documents", http.MethodPost, "/api/scheduled-tasks/{id}/documents", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireScheduledWorkspace(r, d, "READ_WRITE", "上传定时任务需求文档", "SCHEDULED_TASK")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleScheduledTaskDocUpload(w, r, d, p, wsID)
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskDocumentController.delete:DELETE:/api/scheduled-tasks/{id}/documents/{artifactId}", http.MethodDelete, "/api/scheduled-tasks/{id}/documents/{artifactId}", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireScheduledWorkspace(r, d, "READ_WRITE", "删除定时任务需求文档", "SCHEDULED_TASK")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleScheduledTaskDocDelete(w, r, d, p, wsID)
	})

	// 4. ScheduledTaskRunController (12 routes)
	handleRoute(reg, "scheduledtask.ScheduledTaskRunController.get:GET:/api/scheduled-task-runs/{runId}", http.MethodGet, "/api/scheduled-task-runs/{runId}", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireScheduledWorkspace(r, d, "READ_ONLY", "查看定时任务运行记录")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		runID, be := httpx.PathInt64(r, "runId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		detail, be := loadScheduledTaskRunDetail(r.Context(), d, wsID, runID)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, detail)
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskRunController.pause:POST:/api/scheduled-task-runs/{runId}/pause", http.MethodPost, "/api/scheduled-task-runs/{runId}/pause", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireScheduledWorkspace(r, d, "READ_WRITE", "暂停定时任务运行", "SCHEDULED_TASK")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleScheduledRunControl(w, r, d, p, wsID, "PAUSE")
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskRunController.resume:POST:/api/scheduled-task-runs/{runId}/resume", http.MethodPost, "/api/scheduled-task-runs/{runId}/resume", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireScheduledWorkspace(r, d, "READ_WRITE", "恢复定时任务运行", "SCHEDULED_TASK")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleScheduledRunControl(w, r, d, p, wsID, "RESUME")
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskRunController.cancel:POST:/api/scheduled-task-runs/{runId}/cancel", http.MethodPost, "/api/scheduled-task-runs/{runId}/cancel", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireScheduledWorkspace(r, d, "READ_WRITE", "取消定时任务运行", "SCHEDULED_TASK")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleScheduledRunControl(w, r, d, p, wsID, "CANCEL")
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskRunController.comments:GET:/api/scheduled-task-runs/{runId}/comments", http.MethodGet, "/api/scheduled-task-runs/{runId}/comments", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireScheduledWorkspace(r, d, "READ_ONLY", "查看定时任务运行记录")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		runID, be := httpx.PathInt64(r, "runId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if _, be := loadScheduledTaskRunDetail(r.Context(), d, wsID, runID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		comments, err := listScheduledRunComments(r.Context(), d, wsID, runID)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		result.WriteOK(w, comments)
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskRunController.comment:POST:/api/scheduled-task-runs/{runId}/comments", http.MethodPost, "/api/scheduled-task-runs/{runId}/comments", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireScheduledWorkspace(r, d, "READ_WRITE", "评论定时任务运行", "SCHEDULED_TASK")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleScheduledRunAddComment(w, r, d, p, wsID)
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskRunController.mentionCandidates:GET:/api/scheduled-task-runs/{runId}/mention-candidates", http.MethodGet, "/api/scheduled-task-runs/{runId}/mention-candidates", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireScheduledWorkspace(r, d, "READ_ONLY", "查看定时任务运行记录")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		runID, be := httpx.PathInt64(r, "runId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		detail, be := loadScheduledTaskRunDetail(r.Context(), d, wsID, runID)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
		limit := httpx.QueryInt(r, "limit", 50)
		if limit < 1 {
			limit = 1
		}
		if limit > 200 {
			limit = 200
		}
		result.WriteOK(w, listScheduledRunMentionCandidates(r.Context(), d, wsID, detail, q, limit))
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskRunController.artifacts:GET:/api/scheduled-task-runs/{runId}/artifacts", http.MethodGet, "/api/scheduled-task-runs/{runId}/artifacts", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireScheduledWorkspace(r, d, "READ_ONLY", "查看定时任务运行记录")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		runID, be := httpx.PathInt64(r, "runId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if _, be := loadScheduledTaskRunDetail(r.Context(), d, wsID, runID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		arts, err := listArtifactsByOwner(r.Context(), d, wsID, sourceTypeScheduledTaskRun, runID, "")
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		result.WriteOK(w, arts)
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskRunController.events:GET:/api/scheduled-task-runs/{runId}/events", http.MethodGet, "/api/scheduled-task-runs/{runId}/events", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireScheduledWorkspace(r, d, "READ_ONLY", "查看定时任务运行记录")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		runID, be := httpx.PathInt64(r, "runId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if _, be := loadScheduledTaskRunDetail(r.Context(), d, wsID, runID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, listScheduledRunEvents(r.Context(), d, wsID, runID))
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskRunController.derivedWorkitems:GET:/api/scheduled-task-runs/{runId}/derived-workitems", http.MethodGet, "/api/scheduled-task-runs/{runId}/derived-workitems", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireScheduledWorkspace(r, d, "READ_ONLY", "查看定时任务运行记录")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		runID, be := httpx.PathInt64(r, "runId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if _, be := loadScheduledTaskRunDetail(r.Context(), d, wsID, runID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, listDerivedWorkitemsForRun(r.Context(), d, wsID, runID))
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskRunController.participants:GET:/api/scheduled-task-runs/{runId}/participants", http.MethodGet, "/api/scheduled-task-runs/{runId}/participants", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireScheduledWorkspace(r, d, "READ_ONLY", "查看定时任务运行记录")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		runID, be := httpx.PathInt64(r, "runId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		detail, be := loadScheduledTaskRunDetail(r.Context(), d, wsID, runID)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, listScheduledRunParticipants(r.Context(), d, wsID, detail))
	})

	handleRoute(reg, "scheduledtask.ScheduledTaskRunController.deliveryProgress:GET:/api/scheduled-task-runs/{runId}/delivery-progress", http.MethodGet, "/api/scheduled-task-runs/{runId}/delivery-progress", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireScheduledWorkspace(r, d, "READ_ONLY", "查看定时任务运行记录")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		runID, be := httpx.PathInt64(r, "runId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		detail, be := loadScheduledTaskRunDetail(r.Context(), d, wsID, runID)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, buildScheduledRunDeliveryProgress(r.Context(), d, wsID, detail))
	})
}

// --- Capability Detection & Fail-Closed 30006 Guard ---

func inspectScheduledTaskCapability(ctx context.Context, d *app.Deps) ScheduledTaskCapabilityVO {
	if d == nil {
		reason := reasonFeatureDisabled
		return ScheduledTaskCapabilityVO{
			Available:    false,
			Mode:         "LEGACY",
			ClusterReady: false,
			Reason:       &reason,
		}
	}
	mode := detectV037SchemaMode(ctx, d)
	schemaReady := mode == "V037_READY"
	available := schemaReady && d.Config.ScheduledTaskEnabled && d.Config.ScheduledClusterReady
	var reason *string
	if !schemaReady {
		r := reasonDatabaseUpgradeRequired
		reason = &r
	} else if !d.Config.ScheduledTaskEnabled {
		r := reasonFeatureDisabled
		reason = &r
	} else if !d.Config.ScheduledClusterReady {
		r := reasonClusterNotReady
		reason = &r
	}
	return ScheduledTaskCapabilityVO{
		Available:    available,
		Mode:         mode,
		ClusterReady: d.Config.ScheduledClusterReady,
		Reason:       reason,
	}
}

func detectV037SchemaMode(ctx context.Context, d *app.Deps) string {
	if d == nil || d.Store == nil {
		return "LEGACY"
	}
	checks := []string{
		`SELECT 1 FROM scheduled_task WHERE 1 = 0`,
		`SELECT 1 FROM scheduled_task_run WHERE 1 = 0`,
		`SELECT source_type FROM dispatch WHERE 1 = 0`,
		`SELECT source_type FROM workitem_comment WHERE 1 = 0`,
		`SELECT source_type FROM artifact WHERE 1 = 0`,
	}
	okCount := 0
	for _, q := range checks {
		rows, err := d.Store.Conn(ctx).QueryContext(ctx, q)
		if err == nil {
			okCount++
			_ = rows.Close()
		}
	}
	switch {
	case okCount == len(checks):
		return "V037_READY"
	case okCount == 0:
		return "LEGACY"
	default:
		return "V037_PARTIAL"
	}
}

func requireScheduledWorkspace(r *http.Request, d *app.Deps, requiredLevel, action string, domains ...string) (*authctx.Principal, int64, *result.BizError) {
	p, wsID, be := requireWorkspace(r, d, requiredLevel, action, domains...)
	if be != nil {
		return nil, 0, be
	}
	snap := inspectScheduledTaskCapability(r.Context(), d)
	if !snap.Available {
		return nil, 0, result.FromErrorDef(result.ErrScheduledTaskSchemaNotReady, http.StatusOK)
	}
	return p, wsID, nil
}

func requireTaskOwnerOrWSAdmin(p *authctx.Principal, ownerID int64) *result.BizError {
	if p == nil {
		return result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	if p.IsAdmin || p.UserID == ownerID || strings.EqualFold(p.WorkspaceRole, "ADMIN") {
		return nil
	}
	return result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
}

// --- ScheduledTask CRUD & Lifecycle Handlers ---

type scheduledTaskUpsertInput struct {
	Version                *int    `json:"version"`
	Name                   string  `json:"name"`
	InstructionMd          string  `json:"instructionMd"`
	SquadID                int64   `json:"squadId"`
	InitialAgentID         int64   `json:"initialAgentId"`
	ScheduleType           string  `json:"scheduleType"`
	RunAt                  *string `json:"runAt"`
	CronExpression         *string `json:"cronExpression"`
	Timezone               string  `json:"timezone"`
	SessionMode            string  `json:"sessionMode"`
	OverlapPolicy          string  `json:"overlapPolicy"`
	MisfirePolicy          string  `json:"misfirePolicy"`
	StartDeadlineSeconds   *int    `json:"startDeadlineSeconds"`
	AffinityTimeoutSeconds *int    `json:"affinityTimeoutSeconds"`
	InitialStatus          string  `json:"initialStatus"`
}

func handleScheduledTaskList(w http.ResponseWriter, r *http.Request, d *app.Deps, wsID int64) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && status != "ACTIVE" && status != "PAUSED" && status != "EXHAUSTED" && status != "ARCHIVED" {
		result.WriteError(w, r, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.query_invalid", nil, "查询条件不合法", http.StatusOK, nil))
		return
	}
	creatorID := httpx.QueryInt64Ptr(r, "creatorId")
	if creatorID != nil && *creatorID <= 0 {
		result.WriteError(w, r, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.query_invalid", nil, "查询条件不合法", http.StatusOK, nil))
		return
	}
	squadID := httpx.QueryInt64Ptr(r, "squadId")
	keyword := strings.TrimSpace(r.URL.Query().Get("keyword"))
	size := httpx.QueryInt(r, "size", 20)
	if size < 1 {
		size = 1
	}
	if size > 100 {
		size = 100
	}
	offset := httpx.QueryInt(r, "offset", 0)
	if offset < 0 {
		offset = 0
	}

	where := `WHERE workspace_id = ? AND is_deleted = 0`
	args := []any{wsID}
	if status != "" {
		where += ` AND status = ?`
		args = append(args, status)
	}
	if creatorID != nil {
		where += ` AND creator_id = ?`
		args = append(args, *creatorID)
	}
	if squadID != nil {
		where += ` AND squad_id = ?`
		args = append(args, *squadID)
	}
	if keyword != "" {
		where += ` AND name LIKE ?`
		args = append(args, "%"+keyword+"%")
	}

	var total int64
	_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT COUNT(1) FROM scheduled_task `+where, args...).Scan(&total)

	qArgs := append([]any{}, args...)
	qArgs = append(qArgs, size, offset)
	rows, err := d.Store.Conn(r.Context()).QueryContext(
		r.Context(),
		`SELECT id, name, instruction_md, squad_id, initial_agent_id, schedule_type, run_at, cron_expression, timezone,
		        session_mode, overlap_policy, misfire_policy, start_deadline_seconds, affinity_timeout_seconds,
		        status, next_fire_at, last_fire_at, gmt_create, gmt_modified, creator_id, modifier_id, version
		 FROM scheduled_task `+where+` ORDER BY id DESC LIMIT ? OFFSET ?`,
		qArgs...,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
		return
	}
	defer rows.Close()
	list := make([]ScheduledTaskVO, 0)
	for rows.Next() {
		vo, sErr := scanScheduledTaskVO(rows)
		if sErr == nil {
			list = append(list, vo)
		}
	}
	pageNum := offset/size + 1
	result.WriteOK(w, result.NewPage(list, total, pageNum, size))
}

func handleScheduledTaskSummary(w http.ResponseWriter, r *http.Request, d *app.Deps, wsID int64) {
	now := nowUTC()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	since30d := toDBTime(now.Add(-30 * 24 * time.Hour))
	todayStr := toDBTime(dayStart)

	var sum ScheduledTaskSummaryVO
	_ = d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT COUNT(1) FROM scheduled_task_run WHERE workspace_id = ? AND status IN ('QUEUED','STARTING','WAITING_EXECUTOR','RUNNING','WAITING_HUMAN')`,
		wsID,
	).Scan(&sum.Running)
	_ = d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT COUNT(1) FROM scheduled_task_run WHERE workspace_id = ? AND gmt_create >= ?`,
		wsID, todayStr,
	).Scan(&sum.Today)
	_ = d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT COUNT(1) FROM scheduled_task_run WHERE workspace_id = ? AND status = 'SUCCEEDED' AND gmt_create >= ?`,
		wsID, since30d,
	).Scan(&sum.Success30d)
	_ = d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT COUNT(1) FROM scheduled_task_run WHERE workspace_id = ? AND status IN ('SUCCEEDED','FAILED','TIMED_OUT','CANCELED') AND gmt_create >= ?`,
		wsID, since30d,
	).Scan(&sum.Completed30d)
	_ = d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT COUNT(1) FROM scheduled_task_run WHERE workspace_id = ? AND status IN ('FAILED','TIMED_OUT','WAITING_HUMAN','PAUSED') AND gmt_create >= ?`,
		wsID, since30d,
	).Scan(&sum.Attention)
	result.WriteOK(w, sum)
}

func handleScheduledTaskCreate(w http.ResponseWriter, r *http.Request, d *app.Deps, p *authctx.Principal, wsID int64) {
	var req scheduledTaskUpsertInput
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	norm, nextFire, be := validateAndNormalizeScheduledTask(r.Context(), d, wsID, &req, true)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var runAtArg, cronArg, nextFireArg any
	if norm.runAtDB != "" {
		runAtArg = norm.runAtDB
	}
	if norm.cronExpr != "" {
		cronArg = norm.cronExpr
	}
	if nextFire != nil {
		nextFireArg = toDBTime(*nextFire)
	}
	nowStr := nowDBTime()
	res, err := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO scheduled_task
		 (workspace_id, name, instruction_md, squad_id, initial_agent_id, schedule_type, run_at, cron_expression,
		  timezone, session_mode, overlap_policy, misfire_policy, start_deadline_seconds, affinity_timeout_seconds,
		  status, next_fire_at, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0)`,
		wsID, norm.name, norm.instructionMd, norm.squadID, norm.initialAgentID, norm.scheduleType,
		runAtArg, cronArg, norm.timezone, norm.sessionMode, norm.overlapPolicy, norm.misfirePolicy,
		norm.startDeadlineSeconds, norm.affinityTimeoutSeconds, norm.status, nextFireArg,
		nowStr, nowStr, p.UserID, p.UserID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
		return
	}
	newID, _ := res.LastInsertId()
	recordAudit(r.Context(), d, wsID, p.UserID, "SCHEDULED_TASK", "CREATE", "SCHEDULED_TASK", newID, map[string]any{
		"scheduleType":   norm.scheduleType,
		"status":         norm.status,
		"squadId":        norm.squadID,
		"initialAgentId": norm.initialAgentID,
		"version":        0,
	})
	vo, be := loadScheduledTaskVO(r.Context(), d, wsID, newID)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK(w, vo)
}

func handleScheduledTaskUpdate(w http.ResponseWriter, r *http.Request, d *app.Deps, p *authctx.Principal, wsID int64) {
	id, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req scheduledTaskUpsertInput
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	if req.Version == nil || *req.Version < 0 {
		result.WriteError(w, r, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.version_required", nil, "version 必须提供且不能为负数", http.StatusOK, nil))
		return
	}
	existing, be := loadScheduledTaskVO(r.Context(), d, wsID, id)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if be := requireTaskOwnerOrWSAdmin(p, existing.CreatorID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	if existing.Version != *req.Version {
		result.WriteError(w, r, result.FromErrorDef(result.ErrScheduledTaskVersionConflict, http.StatusOK))
		return
	}
	if existing.Status == "ARCHIVED" {
		result.WriteError(w, r, result.NewKeyedError(result.ErrScheduledTaskInvalidState.Code, "scheduled_task.state.archived_immutable", nil, "归档任务不可修改", http.StatusOK, nil))
		return
	}
	norm, nextFire, be := validateAndNormalizeScheduledTask(r.Context(), d, wsID, &req, false)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var runAtArg, cronArg, nextFireArg any
	if norm.runAtDB != "" {
		runAtArg = norm.runAtDB
	}
	if norm.cronExpr != "" {
		cronArg = norm.cronExpr
	}
	if nextFire != nil {
		nextFireArg = toDBTime(*nextFire)
	}
	res, err := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE scheduled_task
		 SET name = ?, instruction_md = ?, squad_id = ?, initial_agent_id = ?, schedule_type = ?,
		     run_at = ?, cron_expression = ?, timezone = ?, session_mode = ?, overlap_policy = ?, misfire_policy = ?,
		     start_deadline_seconds = ?, affinity_timeout_seconds = ?, next_fire_at = ?,
		     modifier_id = ?, gmt_modified = ?, version = version + 1
		 WHERE workspace_id = ? AND id = ? AND is_deleted = 0 AND version = ?`,
		norm.name, norm.instructionMd, norm.squadID, norm.initialAgentID, norm.scheduleType,
		runAtArg, cronArg, norm.timezone, norm.sessionMode, norm.overlapPolicy, norm.misfirePolicy,
		norm.startDeadlineSeconds, norm.affinityTimeoutSeconds, nextFireArg,
		p.UserID, nowDBTime(), wsID, id, *req.Version,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
		return
	}
	if aff, _ := res.RowsAffected(); aff != 1 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrScheduledTaskVersionConflict, http.StatusOK))
		return
	}
	recordAudit(r.Context(), d, wsID, p.UserID, "SCHEDULED_TASK", "UPDATE", "SCHEDULED_TASK", id, map[string]any{
		"status":  existing.Status,
		"version": *req.Version + 1,
	})
	vo, _ := loadScheduledTaskVO(r.Context(), d, wsID, id)
	result.WriteOK(w, vo)
}

func handleScheduledTaskTransition(w http.ResponseWriter, r *http.Request, d *app.Deps, p *authctx.Principal, wsID int64, action string) {
	id, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	verRaw := strings.TrimSpace(r.URL.Query().Get("version"))
	ver, vErr := strconv.Atoi(verRaw)
	if verRaw == "" || vErr != nil || ver < 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrScheduledTaskVersionConflict, http.StatusOK))
		return
	}
	existing, be := loadScheduledTaskVO(r.Context(), d, wsID, id)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if be := requireTaskOwnerOrWSAdmin(p, existing.CreatorID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	if existing.Version != ver {
		result.WriteError(w, r, result.FromErrorDef(result.ErrScheduledTaskVersionConflict, http.StatusOK))
		return
	}

	var targetStatus string
	var nextFireArg any
	switch action {
	case "ENABLE":
		if existing.Status != "PAUSED" {
			result.WriteError(w, r, result.NewKeyedError(result.ErrScheduledTaskInvalidState.Code, "scheduled_task.state.enable_requires_paused", nil, "只有暂停任务可以启用", http.StatusOK, nil))
			return
		}
		if be := validateScheduledTaskReferences(r.Context(), d, wsID, existing.SquadID, existing.InitialAgentID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		targetStatus = "ACTIVE"
		if existing.ScheduleType == "ONCE" && existing.RunAt != nil {
			if t, ok := parseTimeAny(*existing.RunAt); ok {
				nextFireArg = toDBTime(t)
			}
		} else if existing.ScheduleType == "CRON" && existing.CronExpression != nil {
			if nf, cErr := nextCronTime(*existing.CronExpression, existing.Timezone, nowUTC()); cErr == nil {
				nextFireArg = toDBTime(nf)
			}
		}
	case "PAUSE":
		if existing.Status != "ACTIVE" {
			result.WriteError(w, r, result.NewKeyedError(result.ErrScheduledTaskInvalidState.Code, "scheduled_task.state.source_status_invalid", nil, "任务来源状态不允许该操作", http.StatusOK, nil))
			return
		}
		targetStatus = "PAUSED"
		if existing.NextFireAt != nil {
			if t, ok := parseTimeAny(*existing.NextFireAt); ok {
				nextFireArg = toDBTime(t)
			}
		}
	case "ARCHIVE":
		if existing.Status != "PAUSED" && existing.Status != "EXHAUSTED" {
			result.WriteError(w, r, result.NewKeyedError(result.ErrScheduledTaskInvalidState.Code, "scheduled_task.state.archive_requires_inactive", nil, "只有暂停或已耗尽任务可以归档", http.StatusOK, nil))
			return
		}
		targetStatus = "ARCHIVED"
	}

	res, err := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE scheduled_task
		 SET status = ?, next_fire_at = ?, modifier_id = ?, gmt_modified = ?, version = version + 1
		 WHERE workspace_id = ? AND id = ? AND is_deleted = 0 AND status = ? AND version = ?`,
		targetStatus, nextFireArg, p.UserID, nowDBTime(), wsID, id, existing.Status, ver,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
		return
	}
	if aff, _ := res.RowsAffected(); aff != 1 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrScheduledTaskVersionConflict, http.StatusOK))
		return
	}
	recordAudit(r.Context(), d, wsID, p.UserID, "SCHEDULED_TASK", action, "SCHEDULED_TASK", id, map[string]any{
		"previousStatus": existing.Status,
		"status":         targetStatus,
		"version":        ver + 1,
	})
	vo, _ := loadScheduledTaskVO(r.Context(), d, wsID, id)
	result.WriteOK(w, vo)
}

func handleScheduledTaskDelete(w http.ResponseWriter, r *http.Request, d *app.Deps, p *authctx.Principal, wsID int64) {
	id, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	verRaw := strings.TrimSpace(r.URL.Query().Get("version"))
	ver, vErr := strconv.Atoi(verRaw)
	if verRaw == "" || vErr != nil || ver < 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrScheduledTaskVersionConflict, http.StatusOK))
		return
	}
	existing, be := loadScheduledTaskVO(r.Context(), d, wsID, id)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if be := requireTaskOwnerOrWSAdmin(p, existing.CreatorID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	if existing.Version != ver {
		result.WriteError(w, r, result.FromErrorDef(result.ErrScheduledTaskVersionConflict, http.StatusOK))
		return
	}
	var activeRuns int
	_ = d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT COUNT(1) FROM scheduled_task_run
		 WHERE workspace_id = ? AND scheduled_task_id = ?
		   AND status IN ('QUEUED','STARTING','WAITING_EXECUTOR','RUNNING','WAITING_HUMAN','PAUSED')`,
		wsID, id,
	).Scan(&activeRuns)
	if activeRuns > 0 {
		result.WriteError(w, r, result.NewKeyedError(result.ErrScheduledTaskInvalidState.Code, "scheduled_task.state.delete_requires_finished_runs", nil, "存在未结束的运行实例，请先取消后再删除", http.StatusOK, nil))
		return
	}
	res, err := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE scheduled_task
		 SET status = 'ARCHIVED', next_fire_at = NULL, is_deleted = 1, modifier_id = ?, gmt_modified = ?, version = version + 1
		 WHERE workspace_id = ? AND id = ? AND is_deleted = 0 AND version = ?`,
		p.UserID, nowDBTime(), wsID, id, ver,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
		return
	}
	if aff, _ := res.RowsAffected(); aff != 1 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrScheduledTaskVersionConflict, http.StatusOK))
		return
	}
	recordAudit(r.Context(), d, wsID, p.UserID, "SCHEDULED_TASK", "DELETE", "SCHEDULED_TASK", id, map[string]any{
		"previousStatus": existing.Status,
		"version":        ver + 1,
	})
	result.WriteOK[any](w, nil)
}

// --- Run Triggering (`runNow`) & Dispatch Isolation (`source_type = SCHEDULED_TASK_RUN`) ---

func handleScheduledTaskRunNow(w http.ResponseWriter, r *http.Request, d *app.Deps, p *authctx.Principal, wsID int64) {
	id, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req struct {
		Version   *int   `json:"version"`
		RequestID string `json:"requestId"`
	}
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	reqID := strings.TrimSpace(req.RequestID)
	if reqID == "" {
		result.WriteError(w, r, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.request_id_required", nil, "requestId 必须提供", http.StatusOK, nil))
		return
	}
	task, be := loadScheduledTaskVO(r.Context(), d, wsID, id)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if be := requireTaskOwnerOrWSAdmin(p, task.CreatorID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	if req.Version == nil || *req.Version != task.Version {
		result.WriteError(w, r, result.FromErrorDef(result.ErrScheduledTaskVersionConflict, http.StatusOK))
		return
	}
	if task.Status != "ACTIVE" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrScheduledTaskInvalidState, http.StatusOK))
		return
	}

	triggerKey := fmt.Sprintf("task:%d:manual:%s", task.ID, reqID)
	// Idempotent replay lookup if the same manual requestId was already triggered
	if existingRun, err := findScheduledRunByTriggerKey(r.Context(), d, wsID, triggerKey); err == nil && existingRun != nil {
		result.WriteOK(w, *existingRun)
		return
	}

	now := nowUTC()
	nowStr := toDBTime(now)

	// Overlap detection
	var activeCount int
	_ = d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT COUNT(1) FROM scheduled_task_run
		 WHERE workspace_id = ? AND scheduled_task_id = ?
		   AND status IN ('QUEUED','STARTING','WAITING_EXECUTOR','RUNNING','WAITING_HUMAN','PAUSED')`,
		wsID, task.ID,
	).Scan(&activeCount)

	var skipReasonArg any
	initialRunStatus := "QUEUED"
	if activeCount > 0 && (task.OverlapPolicy == "SKIP" || task.SessionMode == "CONTINUOUS") {
		skipReasonArg = "OVERLAP"
		initialRunStatus = "SKIPPED"
	}

	snapshotJSON, sdlcID, firstStepID, frozenAgentVerID, snapErr := buildScheduledExecutionSnapshot(r.Context(), d, wsID, task, "MANUAL", now)
	if snapErr != nil {
		result.WriteError(w, r, snapErr)
		return
	}

	var sdlcArg, stepArg any
	if sdlcID != nil {
		sdlcArg = *sdlcID
	}
	if firstStepID != nil {
		stepArg = *firstStepID
	}

	insRes, err := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO scheduled_task_run
		 (workspace_id, scheduled_task_id, trigger_key, trigger_type, scheduled_at, status, skip_reason,
		  squad_id, initial_agent_id, current_agent_id, sdlc_id, current_step_id, session_mode,
		  degraded_resume, execution_snapshot_json, owner_id, gmt_create, gmt_modified, creator_id, modifier_id, version)
		 VALUES (?, ?, ?, 'MANUAL', ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, 0)`,
		wsID, task.ID, triggerKey, nowStr, initialRunStatus, skipReasonArg,
		task.SquadID, task.InitialAgentID, task.InitialAgentID, sdlcArg, stepArg, task.SessionMode,
		snapshotJSON, task.CreatorID, nowStr, nowStr, task.CreatorID, task.CreatorID,
	)
	if err != nil {
		if isDuplicateErr(err) {
			if existingRun, fErr := findScheduledRunByTriggerKey(r.Context(), d, wsID, triggerKey); fErr == nil && existingRun != nil {
				result.WriteOK(w, *existingRun)
				return
			}
		}
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
		return
	}
	runID, _ := insRes.LastInsertId()

	if initialRunStatus == "QUEUED" && !(activeCount > 0 && task.OverlapPolicy == "QUEUE") {
		startScheduledTaskRunExecution(r.Context(), d, wsID, runID, task.InitialAgentID, frozenAgentVerID, sdlcID, firstStepID, p.UserID)
	}

	runVO, be := loadScheduledTaskRunVO(r.Context(), d, wsID, runID)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK(w, *runVO)
}

func startScheduledTaskRunExecution(ctx context.Context, d *app.Deps, wsID, runID, agentID, frozenAgentVerID int64, sdlcID, stepID *int64, actorID int64) {
	nowStr := nowDBTime()
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE scheduled_task_run
		 SET status = 'WAITING_EXECUTOR', started_at = COALESCE(started_at, ?), modifier_id = ?, gmt_modified = ?, version = version + 1
		 WHERE workspace_id = ? AND id = ? AND status IN ('QUEUED','STARTING')`,
		nowStr, actorID, nowStr, wsID, runID,
	)

	var dispatchID int64
	if d.OnWorkitemAssigned != nil {
		dispID, err := d.OnWorkitemAssigned(ctx, wsID, runID, agentID, sdlcID, sourceTypeScheduledTaskRun)
		if err == nil && dispID > 0 {
			dispatchID = dispID
		}
	}
	if dispatchID == 0 {
		var stepArg any
		stepVal := int64(0)
		if stepID != nil && *stepID > 0 {
			stepArg = *stepID
			stepVal = *stepID
		}
		var verArg any
		if frozenAgentVerID > 0 {
			verArg = frozenAgentVerID
		}
		idempKey := fmt.Sprintf("SCHEDULED_TASK_RUN:%d:%d:1", runID, stepVal)
		res, err := d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO dispatch
			 (tenant_id, source_type, workitem_id, sdlc_step_id, agent_id, agent_version_id, status, attempt, idempotency_key, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted, version)
			 VALUES (?, ?, ?, ?, ?, ?, 'PENDING', 1, ?, ?, ?, ?, ?, 0, 0)`,
			wsID, sourceTypeScheduledTaskRun, runID, stepArg, agentID, verArg, idempKey, nowStr, nowStr, actorID, actorID,
		)
		if err == nil {
			dispatchID, _ = res.LastInsertId()
		}
	} else if frozenAgentVerID > 0 {
		_, _ = d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE dispatch SET agent_version_id = ? WHERE tenant_id = ? AND id = ? AND source_type = ?`,
			frozenAgentVerID, wsID, dispatchID, sourceTypeScheduledTaskRun,
		)
	}
	if d.BroadcastRealtime != nil {
		d.BroadcastRealtime(wsID, "scheduled_task_run.updated", map[string]any{
			"runId":      runID,
			"dispatchId": dispatchID,
			"status":     "WAITING_EXECUTOR",
		})
	}
}

func buildScheduledExecutionSnapshot(ctx context.Context, d *app.Deps, wsID int64, task *ScheduledTaskVO, triggerType string, scheduledAt time.Time) (string, *int64, *int64, int64, *result.BizError) {
	// Load online squad agent contexts
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT a.id, a.online_version_id, av.role_code, av.role_name, av.identity_json, av.sdlc_id
		 FROM squad_member sm
		 JOIN agent a ON a.id = sm.agent_id AND a.tenant_id = sm.tenant_id AND a.is_deleted = 0
		 JOIN agent_version av ON av.id = a.online_version_id AND av.tenant_id = a.tenant_id
		 WHERE sm.tenant_id = ? AND sm.squad_id = ?
		 ORDER BY sm.id ASC`,
		wsID, task.SquadID,
	)
	if err != nil {
		return "", nil, nil, 0, result.FromErrorDef(result.ErrSystemError, http.StatusOK)
	}
	defer rows.Close()

	agentContexts := make([]map[string]any, 0)
	var initialFound bool
	var initialVerID int64
	var initialSdlcID *int64
	seenAgents := make(map[int64]bool)

	for rows.Next() {
		var agID, verID int64
		var roleCode, roleName, identJSON sql.NullString
		var sdlcID sql.NullInt64
		if err := rows.Scan(&agID, &verID, &roleCode, &roleName, &identJSON, &sdlcID); err != nil {
			continue
		}
		if seenAgents[agID] {
			continue
		}
		seenAgents[agID] = true
		ident := map[string]any{}
		if identJSON.Valid && strings.TrimSpace(identJSON.String) != "" {
			_ = json.Unmarshal([]byte(identJSON.String), &ident)
		}
		if _, ok := ident["name"]; !ok && roleName.Valid {
			ident["name"] = roleName.String
		}
		if _, ok := ident["roleCode"]; !ok && roleCode.Valid {
			ident["roleCode"] = roleCode.String
		}
		ctxObj := map[string]any{
			"agentId":        agID,
			"agentVersionId": verID,
			"identity":       ident,
			"repos":          []any{},
			"repoMap":        map[string]any{"boundRepoIds": []any{}, "relations": []any{}},
			"skills":         []any{},
			"memory":         map[string]any{},
			"roster":         map[string]any{"digitalTeammates": []any{}, "humanTeammates": []any{}},
		}
		agentContexts = append(agentContexts, ctxObj)
		if agID == task.InitialAgentID {
			initialFound = true
			initialVerID = verID
			if sdlcID.Valid && sdlcID.Int64 > 0 {
				v := sdlcID.Int64
				initialSdlcID = &v
			}
		}
	}
	if !initialFound {
		return "", nil, nil, 0, result.NewKeyedError(result.ErrScheduledTaskInvalidState.Code, "scheduled_task.trigger.initial_agent_not_executable", nil, "initial agent is not an executable squad member", http.StatusOK, nil)
	}

	var sdlcObj any
	var firstStepID *int64
	if initialSdlcID != nil {
		sRows, sErr := d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT id, name, kind, instruction_md, step_order FROM sdlc_step
			 WHERE tenant_id = ? AND sdlc_id = ? AND is_deleted = 0
			 ORDER BY step_order ASC, id ASC`,
			wsID, *initialSdlcID,
		)
		if sErr == nil {
			steps := make([]map[string]any, 0)
			for sRows.Next() {
				var stID int64
				var stName, stKind string
				var stInstr sql.NullString
				var stOrder sql.NullInt64
				if sRows.Scan(&stID, &stName, &stKind, &stInstr, &stOrder) == nil {
					if firstStepID == nil {
						v := stID
						firstStepID = &v
					}
					steps = append(steps, map[string]any{
						"id":          strconv.FormatInt(stID, 10),
						"name":        stName,
						"kind":        stKind,
						"required":    true,
						"instruction": nullStrPtr(stInstr),
						"checklist":   []any{},
						"gatePolicy":  map[string]any{},
					})
				}
			}
			_ = sRows.Close()
			if firstStepID != nil {
				sdlcObj = map[string]any{
					"id":             *initialSdlcID,
					"workflow":       "agent-internal-workflow",
					"currentStepId":  *firstStepID,
					"steps":          steps,
					"outputContract": map[string]any{"reviewerHandoffRequired": false},
				}
			}
		}
	}

	// Frozen requirement documents attached to this SCHEDULED_TASK
	reqDocs := make([]map[string]any, 0)
	arts, _ := listArtifactsByOwner(ctx, d, wsID, sourceTypeScheduledTask, task.ID, requirementDocArtifactType)
	for _, a := range arts {
		digest := ""
		if d.Storage != nil {
			if rawBytes, gErr := d.Storage.Get(a.OssRef); gErr == nil {
				digest = "sha256:" + sha256Hex(rawBytes)
			}
		}
		if digest == "" {
			digest = "sha256:" + sha256Hex([]byte(a.OssRef))
		}
		reqDocs = append(reqDocs, map[string]any{
			"artifactId": a.ID,
			"name":       a.Name,
			"ossRef":     a.OssRef,
			"sha256":     digest,
		})
	}

	root := map[string]any{
		"schemaVersion": scheduledSnapshotSchema,
		"task": map[string]any{
			"id":            task.ID,
			"name":          task.Name,
			"instructionMd": task.InstructionMd,
		},
		"assignment": map[string]any{
			"squadId":        task.SquadID,
			"initialAgentId": task.InitialAgentID,
		},
		"sdlc":                 sdlcObj,
		"agentContexts":        agentContexts,
		"requirementDocuments": reqDocs,
		"policies": map[string]any{
			"sessionMode":            task.SessionMode,
			"overlapPolicy":          task.OverlapPolicy,
			"misfirePolicy":          task.MisfirePolicy,
			"startDeadlineSeconds":   task.StartDeadlineSeconds,
			"affinityTimeoutSeconds": task.AffinityTimeoutSeconds,
			"scheduleType":           task.ScheduleType,
			"timezone":               task.Timezone,
		},
		"trigger": map[string]any{
			"type":        triggerType,
			"scheduledAt": scheduledAt.UTC().Format(time.RFC3339Nano),
		},
	}
	return mustJSONString(root), initialSdlcID, firstStepID, initialVerID, nil
}

// --- ScheduledTask Documents (`source_type = SCHEDULED_TASK`) ---

func handleScheduledTaskDocUpload(w http.ResponseWriter, r *http.Request, d *app.Deps, p *authctx.Principal, wsID int64) {
	id, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := loadScheduledTaskVO(r.Context(), d, wsID, id); be != nil {
		result.WriteError(w, r, be)
		return
	}
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	files := r.MultipartForm.File["files"]
	if len(files) == 0 {
		files = r.MultipartForm.File["file"]
	}
	if len(files) == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	bucket := artifactBucketOf(d)
	created := make([]scheduledArtifactVO, 0, len(files))
	for _, fh := range files {
		f, err := fh.Open()
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		data, rErr := io.ReadAll(io.LimitReader(f, 32<<20))
		_ = f.Close()
		if rErr != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrStorageError, http.StatusOK))
			return
		}
		safeName := strings.TrimSpace(fh.Filename)
		if safeName == "" {
			safeName = "document.md"
		}
		objKey := fmt.Sprintf("scheduled-tasks/%d/%d/%d_%s", wsID, id, time.Now().UnixNano(), safeName)
		ossRef := bucket + "/" + objKey
		if d.Storage != nil {
			stored, sErr := d.Storage.Put(bucket, objKey, data)
			if sErr != nil {
				result.WriteError(w, r, result.FromErrorDef(result.ErrStorageError, http.StatusOK))
				return
			}
			ossRef = stored.OssRef
		}
		sz := int64(len(data))
		meta := mustJSONString(map[string]any{"uploaderId": p.UserID, "sha256": sha256Hex(data)})
		nowStr := nowDBTime()
		res, iErr := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO artifact (tenant_id, source_type, workitem_id, name, type, oss_ref, size, meta_json, external_exposed, gmt_create)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, ?)`,
			wsID, sourceTypeScheduledTask, id, safeName, requirementDocArtifactType, ossRef, sz, meta, nowStr,
		)
		if iErr != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		artID, _ := res.LastInsertId()
		dlURL := ""
		if d.Storage != nil {
			dlURL, _ = d.Storage.PresignGet(ossRef, 600)
		}
		created = append(created, scheduledArtifactVO{
			ID:          artID,
			TenantID:    wsID,
			SourceType:  sourceTypeScheduledTask,
			WorkitemID:  id,
			Name:        safeName,
			Type:        requirementDocArtifactType,
			OssRef:      ossRef,
			DownloadURL: dlURL,
			Size:        &sz,
			MetaJSON:    &meta,
			GmtCreate:   formatDBTimeISO(nowStr),
		})
	}
	result.WriteOK(w, created)
}

func handleScheduledTaskDocDelete(w http.ResponseWriter, r *http.Request, d *app.Deps, p *authctx.Principal, wsID int64) {
	id, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	artifactID, be := httpx.PathInt64(r, "artifactId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var ossRef string
	err := d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT oss_ref FROM artifact
		 WHERE tenant_id = ? AND source_type = ? AND workitem_id = ? AND id = ? AND type = ? LIMIT 1`,
		wsID, sourceTypeScheduledTask, id, artifactID, requirementDocArtifactType,
	).Scan(&ossRef)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrArtifactNotFound, http.StatusOK))
		return
	}
	_, _ = d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`DELETE FROM artifact WHERE tenant_id = ? AND source_type = ? AND workitem_id = ? AND id = ?`,
		wsID, sourceTypeScheduledTask, id, artifactID,
	)
	if d.Storage != nil && ossRef != "" {
		_ = d.Storage.Delete(ossRef)
	}
	recordAudit(r.Context(), d, wsID, p.UserID, "SCHEDULED_TASK", "DELETE_DOCUMENT", "ARTIFACT", artifactID, map[string]any{"taskId": id})
	result.WriteOK(w, true)
}

func listArtifactsByOwner(ctx context.Context, d *app.Deps, wsID int64, sourceType string, ownerID int64, artType string) ([]scheduledArtifactVO, error) {
	q := `SELECT id, tenant_id, source_type, workitem_id, dispatch_id, name, type, oss_ref, size, meta_json, external_exposed, gmt_create
	      FROM artifact WHERE tenant_id = ? AND source_type = ? AND workitem_id = ?`
	args := []any{wsID, sourceType, ownerID}
	if artType != "" {
		q += ` AND type = ?`
		args = append(args, artType)
	}
	q += ` ORDER BY id ASC`
	rows, err := d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]scheduledArtifactVO, 0)
	for rows.Next() {
		var item scheduledArtifactVO
		var dispID, sz sql.NullInt64
		var meta sql.NullString
		var exposed int
		var gmtCreate string
		if err := rows.Scan(&item.ID, &item.TenantID, &item.SourceType, &item.WorkitemID, &dispID, &item.Name, &item.Type, &item.OssRef, &sz, &meta, &exposed, &gmtCreate); err != nil {
			continue
		}
		item.DispatchID = nullInt64Ptr(dispID)
		item.Size = nullInt64Ptr(sz)
		item.MetaJSON = nullStrPtr(meta)
		item.ExternalExposed = exposed == 1
		item.GmtCreate = formatDBTimeISO(gmtCreate)
		if d.Storage != nil && item.OssRef != "" {
			item.DownloadURL, _ = d.Storage.PresignGet(item.OssRef, 600)
		}
		out = append(out, item)
	}
	return out, nil
}

// --- ScheduledTaskRun Control, Comments (`source_type = SCHEDULED_TASK_RUN`), Events & Progress ---

func handleScheduledRunControl(w http.ResponseWriter, r *http.Request, d *app.Deps, p *authctx.Principal, wsID int64, action string) {
	runID, be := httpx.PathInt64(r, "runId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	verRaw := strings.TrimSpace(r.URL.Query().Get("version"))
	ver, vErr := strconv.Atoi(verRaw)
	if verRaw == "" || vErr != nil || ver < 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrScheduledTaskVersionConflict, http.StatusOK))
		return
	}
	detail, be := loadScheduledTaskRunDetail(r.Context(), d, wsID, runID)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if be := requireTaskOwnerOrWSAdmin(p, detail.OwnerID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	if detail.Version != ver {
		result.WriteError(w, r, result.FromErrorDef(result.ErrScheduledTaskVersionConflict, http.StatusOK))
		return
	}

	nowStr := nowDBTime()
	switch action {
	case "PAUSE":
		if detail.Status != "QUEUED" && detail.Status != "STARTING" && detail.Status != "WAITING_EXECUTOR" && detail.Status != "RUNNING" && detail.Status != "WAITING_HUMAN" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrScheduledTaskInvalidState, http.StatusOK))
			return
		}
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE dispatch SET status = 'PAUSED', gmt_modified = ?, modifier_id = ?, version = version + 1
			 WHERE tenant_id = ? AND source_type = ? AND workitem_id = ?
			   AND status IN ('PENDING','PACKAGING','DISPATCHED','ACKED','RUNNING')`,
			nowStr, p.UserID, wsID, sourceTypeScheduledTaskRun, runID,
		)
		res, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE scheduled_task_run SET status = 'PAUSED', gmt_modified = ?, modifier_id = ?, version = version + 1
			 WHERE workspace_id = ? AND id = ? AND version = ?`,
			nowStr, p.UserID, wsID, runID, ver,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		if aff, _ := res.RowsAffected(); aff != 1 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrScheduledTaskVersionConflict, http.StatusOK))
			return
		}
	case "RESUME":
		if detail.Status != "PAUSED" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrScheduledTaskInvalidState, http.StatusOK))
			return
		}
		res, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE scheduled_task_run SET status = 'QUEUED', gmt_modified = ?, modifier_id = ?, version = version + 1
			 WHERE workspace_id = ? AND id = ? AND version = ?`,
			nowStr, p.UserID, wsID, runID, ver,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		if aff, _ := res.RowsAffected(); aff != 1 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrScheduledTaskVersionConflict, http.StatusOK))
			return
		}
		agID := detail.InitialAgentID
		if detail.CurrentAgentID != nil && *detail.CurrentAgentID > 0 {
			agID = *detail.CurrentAgentID
		}
		startScheduledTaskRunExecution(r.Context(), d, wsID, runID, agID, 0, detail.SdlcID, detail.CurrentStepID, p.UserID)
	case "CANCEL":
		if detail.Status == "SUCCEEDED" || detail.Status == "FAILED" || detail.Status == "TIMED_OUT" || detail.Status == "CANCELED" || detail.Status == "SKIPPED" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrScheduledTaskInvalidState, http.StatusOK))
			return
		}
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE dispatch SET status = 'CANCELED', gmt_modified = ?, modifier_id = ?, version = version + 1
			 WHERE tenant_id = ? AND source_type = ? AND workitem_id = ?
			   AND status NOT IN ('SUCCEEDED','FAILED','TIMEOUT','CANCELED')`,
			nowStr, p.UserID, wsID, sourceTypeScheduledTaskRun, runID,
		)
		res, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE scheduled_task_run SET status = 'CANCELED', finished_at = ?, gmt_modified = ?, modifier_id = ?, version = version + 1
			 WHERE workspace_id = ? AND id = ? AND version = ?`,
			nowStr, nowStr, p.UserID, wsID, runID, ver,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		if aff, _ := res.RowsAffected(); aff != 1 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrScheduledTaskVersionConflict, http.StatusOK))
			return
		}
	}
	vo, _ := loadScheduledTaskRunVO(r.Context(), d, wsID, runID)
	result.WriteOK(w, *vo)
}

func handleScheduledRunAddComment(w http.ResponseWriter, r *http.Request, d *app.Deps, p *authctx.Principal, wsID int64) {
	runID, be := httpx.PathInt64(r, "runId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := loadScheduledTaskRunDetail(r.Context(), d, wsID, runID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req struct {
		ContentMd      string  `json:"contentMd"`
		TargetAgentIDs []int64 `json:"targetAgentIds"`
		TargetHumanIDs []int64 `json:"targetHumanIds"`
	}
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	content := strings.TrimSpace(req.ContentMd)
	if content == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	nowStr := nowDBTime()
	res, err := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO workitem_comment (tenant_id, source_type, workitem_id, author_type, author_ref, content_md, gmt_create)
		 VALUES (?, ?, ?, 'HUMAN', ?, ?, ?)`,
		wsID, sourceTypeScheduledTaskRun, runID, p.UserID, content, nowStr,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
		return
	}
	commentID, _ := res.LastInsertId()

	mentions := make([]map[string]any, 0)
	seenAgent := make(map[int64]bool)
	for _, agID := range req.TargetAgentIDs {
		if agID <= 0 || seenAgent[agID] {
			continue
		}
		seenAgent[agID] = true
		agName := lookupAgentDisplayName(r.Context(), d, wsID, agID)
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO workitem_comment_mention (tenant_id, source_type, workitem_id, comment_id, target_type, target_ref, display_name_snapshot, gmt_create)
			 VALUES (?, ?, ?, ?, 'AGENT', ?, ?, ?)`,
			wsID, sourceTypeScheduledTaskRun, runID, commentID, agID, agName, nowStr,
		)
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO workitem_comment_delivery (tenant_id, source_type, workitem_id, comment_id, target_agent_id, status, gmt_create, gmt_modified, retry_dispatch_id)
			 VALUES (?, ?, ?, ?, ?, 'QUEUED', ?, ?, 0)`,
			wsID, sourceTypeScheduledTaskRun, runID, commentID, agID, nowStr, nowStr,
		)
		mentions = append(mentions, map[string]any{
			"targetType":  "AGENT",
			"targetRef":   agID,
			"displayName": agName,
		})
	}

	seenHuman := make(map[int64]bool)
	for _, huID := range req.TargetHumanIDs {
		if huID <= 0 || seenHuman[huID] {
			continue
		}
		seenHuman[huID] = true
		huName := lookupUserDisplayName(r.Context(), d, huID)
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO workitem_comment_mention (tenant_id, source_type, workitem_id, comment_id, target_type, target_ref, display_name_snapshot, gmt_create)
			 VALUES (?, ?, ?, ?, 'HUMAN', ?, ?, ?)`,
			wsID, sourceTypeScheduledTaskRun, runID, commentID, huID, huName, nowStr,
		)
		mentions = append(mentions, map[string]any{
			"targetType":  "HUMAN",
			"targetRef":   huID,
			"displayName": huName,
		})
	}

	result.WriteOK(w, scheduledCommentVO{
		ID:         commentID,
		WorkitemID: runID,
		SourceType: sourceTypeScheduledTaskRun,
		AuthorType: "HUMAN",
		AuthorRef:  p.UserID,
		AuthorName: p.Username,
		ContentMd:  content,
		GmtCreate:  formatDBTimeISO(nowStr),
		Mentions:   mentions,
	})
}

func listScheduledRunComments(ctx context.Context, d *app.Deps, wsID, runID int64) ([]scheduledCommentVO, error) {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, workitem_id, source_type, author_type, author_ref, content_md, gmt_create
		 FROM workitem_comment
		 WHERE tenant_id = ? AND source_type = ? AND workitem_id = ?
		 ORDER BY id ASC`,
		wsID, sourceTypeScheduledTaskRun, runID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]scheduledCommentVO, 0)
	for rows.Next() {
		var c scheduledCommentVO
		var content sql.NullString
		var gmtCreate string
		if err := rows.Scan(&c.ID, &c.WorkitemID, &c.SourceType, &c.AuthorType, &c.AuthorRef, &content, &gmtCreate); err != nil {
			continue
		}
		if content.Valid {
			c.ContentMd = content.String
		}
		c.GmtCreate = formatDBTimeISO(gmtCreate)
		if c.AuthorType == "AGENT" {
			c.AuthorName = lookupAgentDisplayName(ctx, d, wsID, c.AuthorRef)
		} else {
			c.AuthorName = lookupUserDisplayName(ctx, d, c.AuthorRef)
		}
		c.Mentions = loadCommentMentions(ctx, d, wsID, sourceTypeScheduledTaskRun, c.ID)
		out = append(out, c)
	}
	return out, nil
}

func loadCommentMentions(ctx context.Context, d *app.Deps, wsID int64, sourceType string, commentID int64) []map[string]any {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT target_type, target_ref, display_name_snapshot FROM workitem_comment_mention
		 WHERE tenant_id = ? AND source_type = ? AND comment_id = ? ORDER BY id ASC`,
		wsID, sourceType, commentID,
	)
	if err != nil {
		return []map[string]any{}
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var tType string
		var tRef int64
		var snap sql.NullString
		if rows.Scan(&tType, &tRef, &snap) == nil {
			out = append(out, map[string]any{
				"targetType":  tType,
				"targetRef":   tRef,
				"displayName": nullStrPtr(snap),
			})
		}
	}
	return out
}

func listScheduledRunMentionCandidates(ctx context.Context, d *app.Deps, wsID int64, detail *ScheduledTaskRunDetailVO, q string, limit int) []ScheduledRunMentionCandidateVO {
	out := make([]ScheduledRunMentionCandidateVO, 0)
	if detail.Snapshot != nil {
		if ctxs, ok := detail.Snapshot["agentContexts"].([]any); ok {
			for _, item := range ctxs {
				if len(out) >= limit {
					break
				}
				m, _ := item.(map[string]any)
				if m == nil {
					continue
				}
				agID := anyToInt64(m["agentId"])
				name := fmt.Sprintf("agent-%d", agID)
				if idm, ok := m["identity"].(map[string]any); ok {
					if n, ok := idm["name"].(string); ok && strings.TrimSpace(n) != "" {
						name = n
					}
				}
				if q != "" && !strings.Contains(strings.ToLower(name), q) {
					continue
				}
				online := true
				execStatus := "READY"
				if d.OnlineExecutorIDs != nil {
					online = len(d.OnlineExecutorIDs(agID)) > 0
					if !online {
						execStatus = "OFFLINE"
					}
				}
				out = append(out, ScheduledRunMentionCandidateVO{
					UserID:         agID,
					TargetType:     "AGENT",
					Name:           name,
					DisplayID:      fmt.Sprintf("agent:%d", agID),
					IsAgent:        true,
					Online:         online,
					ExecutorStatus: execStatus,
					CurrentSquad:   true,
					Mentionable:    true,
				})
			}
		}
	}
	// Workspace human members
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT u.id, u.username, u.nickname
		 FROM org_member om
		 JOIN user u ON u.id = om.user_id AND u.is_deleted = 0 AND u.status = 0
		 WHERE om.tenant_id = ? AND om.is_deleted = 0 AND om.status = 0
		 ORDER BY u.id ASC LIMIT ?`,
		wsID, limit,
	)
	if err == nil {
		defer rows.Close()
		for rows.Next() && len(out) < limit {
			var uid int64
			var uname string
			var nick sql.NullString
			if rows.Scan(&uid, &uname, &nick) == nil {
				disp := uname
				if nick.Valid && strings.TrimSpace(nick.String) != "" {
					disp = nick.String
				}
				if q != "" && !strings.Contains(strings.ToLower(disp), q) && !strings.Contains(strings.ToLower(uname), q) {
					continue
				}
				out = append(out, ScheduledRunMentionCandidateVO{
					UserID:         uid,
					TargetType:     "HUMAN",
					Name:           disp,
					DisplayID:      uname,
					IsAgent:        false,
					Online:         true,
					ExecutorStatus: "ONLINE",
					CurrentSquad:   false,
					Mentionable:    true,
				})
			}
		}
	}
	return out
}

func listScheduledRunEvents(ctx context.Context, d *app.Deps, wsID, runID int64) []map[string]any {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT e.id, e.tenant_id, e.workitem_id, e.dispatch_id, e.agent_id, e.event_id, e.seq,
		        e.event_type, e.step_id, e.step_key, e.step_order, e.step_name, e.message, e.error, e.detail_json, e.event_time, e.gmt_create
		 FROM dispatch_runtime_event e
		 JOIN dispatch dp ON dp.id = e.dispatch_id AND dp.tenant_id = e.tenant_id
		 WHERE dp.tenant_id = ? AND dp.source_type = ? AND dp.workitem_id = ?
		 ORDER BY e.id ASC`,
		wsID, sourceTypeScheduledTaskRun, runID,
	)
	if err != nil {
		return []map[string]any{}
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var id, tID, wID, dispID, agID int64
		var seq, stepID, stepOrder sql.NullInt64
		var evID, evType, stepKey, stepName, msg, errStr, detailJSON, evTime sql.NullString
		var gmtCreate string
		if rows.Scan(&id, &tID, &wID, &dispID, &agID, &evID, &seq, &evType, &stepID, &stepKey, &stepOrder, &stepName, &msg, &errStr, &detailJSON, &evTime, &gmtCreate) == nil {
			out = append(out, map[string]any{
				"id":         id,
				"tenantId":   tID,
				"workitemId": wID,
				"dispatchId": dispID,
				"agentId":    agID,
				"eventId":    nullStrPtr(evID),
				"seq":        nullInt64Ptr(seq),
				"eventType":  nullStrPtr(evType),
				"stepId":     nullInt64Ptr(stepID),
				"stepKey":    nullStrPtr(stepKey),
				"stepOrder":  nullIntPtr(stepOrder),
				"stepName":   nullStrPtr(stepName),
				"message":    nullStrPtr(msg),
				"error":      nullStrPtr(errStr),
				"detailJson": nullStrPtr(detailJSON),
				"eventTime":  nullTimePtr(evTime),
				"gmtCreate":  formatDBTimeISO(gmtCreate),
			})
		}
	}
	return out
}

func listDerivedWorkitemsForRun(ctx context.Context, d *app.Deps, wsID, runID int64) []map[string]any {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, tenant_id, origin_type, origin_id, work_type, title, content_md, priority, gmt_create, gmt_modified, creator_id, version
		 FROM workitem
		 WHERE tenant_id = ? AND origin_type = ? AND origin_id = ? AND is_deleted = 0
		 ORDER BY id ASC`,
		wsID, sourceTypeScheduledTaskRun, runID,
	)
	if err != nil {
		return []map[string]any{}
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var id, tID, origID int64
		var origType, wType, title string
		var content sql.NullString
		var prio, ver int
		var creatorID sql.NullInt64
		var gCreate, gMod string
		if rows.Scan(&id, &tID, &origType, &origID, &wType, &title, &content, &prio, &gCreate, &gMod, &creatorID, &ver) == nil {
			out = append(out, map[string]any{
				"id":          id,
				"tenantId":    tID,
				"originType":  origType,
				"originId":    origID,
				"workType":    wType,
				"title":       title,
				"contentMd":   nullStrPtr(content),
				"priority":    prio,
				"creatorId":   nullInt64Ptr(creatorID),
				"version":     ver,
				"gmtCreate":   formatDBTimeISO(gCreate),
				"gmtModified": formatDBTimeISO(gMod),
			})
		}
	}
	return out
}

func listScheduledRunParticipants(ctx context.Context, d *app.Deps, wsID int64, detail *ScheduledTaskRunDetailVO) []map[string]any {
	out := make([]map[string]any, 0)
	out = append(out, map[string]any{
		"participantType": "HUMAN",
		"participantId":   detail.OwnerID,
		"name":            lookupUserDisplayName(ctx, d, detail.OwnerID),
		"role":            "OWNER",
	})
	out = append(out, map[string]any{
		"participantType": "AGENT",
		"participantId":   detail.InitialAgentID,
		"name":            lookupAgentDisplayName(ctx, d, wsID, detail.InitialAgentID),
		"role":            "INITIAL_AGENT",
	})
	return out
}

func buildScheduledRunDeliveryProgress(ctx context.Context, d *app.Deps, wsID int64, detail *ScheduledTaskRunDetailVO) map[string]any {
	steps := make([]any, 0)
	if detail.Snapshot != nil {
		if sdlc, ok := detail.Snapshot["sdlc"].(map[string]any); ok {
			if rawSteps, ok := sdlc["steps"].([]any); ok {
				steps = rawSteps
			}
		}
	}
	var dispatchCount int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM dispatch WHERE tenant_id = ? AND source_type = ? AND workitem_id = ?`,
		wsID, sourceTypeScheduledTaskRun, detail.ID,
	).Scan(&dispatchCount)

	return map[string]any{
		"runId":          detail.ID,
		"status":         detail.Status,
		"currentAgentId": detail.CurrentAgentID,
		"sdlcId":         detail.SdlcID,
		"currentStepId":  detail.CurrentStepID,
		"steps":          steps,
		"dispatchCount":  dispatchCount,
	}
}

// --- ScheduledTaskRunCompensationTask (Job Runner) ---

// RunScheduledTaskCompensation reconciles terminal dispatches for active scheduled task runs.
func RunScheduledTaskCompensation(ctx context.Context, d *app.Deps) int {
	if d == nil || d.Store == nil || !inspectScheduledTaskCapability(ctx, d).Available {
		return 0
	}
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT r.workspace_id, r.id, dp.status, dp.result_summary, dp.error
		 FROM scheduled_task_run r
		 JOIN dispatch dp ON dp.tenant_id = r.workspace_id AND dp.source_type = 'SCHEDULED_TASK_RUN' AND dp.workitem_id = r.id
		 WHERE r.status IN ('STARTING','WAITING_EXECUTOR','RUNNING')
		   AND dp.status IN ('SUCCEEDED','FAILED','TIMEOUT','CANCELED')`,
	)
	if err != nil {
		return 0
	}
	type reconcileItem struct {
		wsID, runID int64
		dispStatus  string
		summary     sql.NullString
		errMsg      sql.NullString
	}
	var items []reconcileItem
	for rows.Next() {
		var it reconcileItem
		if rows.Scan(&it.wsID, &it.runID, &it.dispStatus, &it.summary, &it.errMsg) == nil {
			items = append(items, it)
		}
	}
	_ = rows.Close()

	nowStr := nowDBTime()
	reconciled := 0
	for _, it := range items {
		target := "FAILED"
		switch it.dispStatus {
		case "SUCCEEDED":
			target = "SUCCEEDED"
		case "TIMEOUT":
			target = "TIMED_OUT"
		case "CANCELED":
			target = "CANCELED"
		}
		res, uErr := d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE scheduled_task_run
			 SET status = ?, result_summary = COALESCE(?, result_summary), error = COALESCE(?, error),
			     finished_at = ?, gmt_modified = ?, version = version + 1
			 WHERE workspace_id = ? AND id = ? AND status IN ('STARTING','WAITING_EXECUTOR','RUNNING')`,
			target, nullStrPtr(it.summary), nullStrPtr(it.errMsg), nowStr, nowStr, it.wsID, it.runID,
		)
		if uErr == nil {
			if aff, _ := res.RowsAffected(); aff > 0 {
				reconciled++
			}
		}
	}

	// Promote oldest QUEUED runs when overlap_policy=QUEUE and no active run remains for that task
	qRows, qErr := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT r.workspace_id, r.id, r.scheduled_task_id, r.initial_agent_id, r.sdlc_id, r.current_step_id, r.owner_id
		 FROM scheduled_task_run r
		 WHERE r.status = 'QUEUED'
		 ORDER BY r.id ASC
		 LIMIT 50`,
	)
	if qErr == nil {
		type queuedItem struct {
			wsID, runID, taskID, agentID, ownerID int64
			sdlcID, stepID                        sql.NullInt64
		}
		var queued []queuedItem
		for qRows.Next() {
			var q queuedItem
			if qRows.Scan(&q.wsID, &q.runID, &q.taskID, &q.agentID, &q.sdlcID, &q.stepID, &q.ownerID) == nil {
				queued = append(queued, q)
			}
		}
		_ = qRows.Close()

		for _, q := range queued {
			var runningOther int
			_ = d.Store.Conn(ctx).QueryRowContext(
				ctx,
				`SELECT COUNT(1) FROM scheduled_task_run
				 WHERE workspace_id = ? AND scheduled_task_id = ? AND id <> ?
				   AND status IN ('STARTING','WAITING_EXECUTOR','RUNNING','WAITING_HUMAN','PAUSED')`,
				q.wsID, q.taskID, q.runID,
			).Scan(&runningOther)
			if runningOther == 0 {
				var verID int64
				_ = d.Store.Conn(ctx).QueryRowContext(
					ctx,
					`SELECT COALESCE(online_version_id, 0) FROM agent WHERE tenant_id = ? AND id = ? LIMIT 1`,
					q.wsID, q.agentID,
				).Scan(&verID)
				startScheduledTaskRunExecution(ctx, d, q.wsID, q.runID, q.agentID, verID, nullInt64Ptr(q.sdlcID), nullInt64Ptr(q.stepID), q.ownerID)
				reconciled++
			}
		}
	}

	return reconciled
}

// RunScheduledTaskScanner scans due ACTIVE ONCE and CRON scheduled tasks (`next_fire_at <= now`),
// claims due fire windows atomically via SQL optimistic-version CAS (guaranteeing zero duplicate runs
// across multi-node clusters and restarts), evaluates misfire & overlap policies, advances `next_fire_at` /
// `last_fire_at` (or marks ONCE tasks `EXHAUSTED`), creates `scheduled_task_run`, and dispatches execution.
func RunScheduledTaskScanner(ctx context.Context, d *app.Deps) int {
	return RunScheduledTaskScannerAt(ctx, d, nowUTC())
}

// RunScheduledTaskScannerAt runs one scanner pass at an explicit reference UTC timestamp (enabling deterministic clock tests).
func RunScheduledTaskScannerAt(ctx context.Context, d *app.Deps, refNow time.Time) int {
	if d == nil || d.Store == nil || !d.Config.ScheduledScannerEnabled || !inspectScheduledTaskCapability(ctx, d).Available {
		return 0
	}
	now := refNow.UTC()
	nowStr := toDBTime(now)

	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT workspace_id, id, name, instruction_md, squad_id, initial_agent_id, schedule_type,
		        run_at, cron_expression, timezone, session_mode, overlap_policy, misfire_policy,
		        start_deadline_seconds, affinity_timeout_seconds, status, next_fire_at, last_fire_at,
		        gmt_create, gmt_modified, creator_id, modifier_id, version
		 FROM scheduled_task
		 WHERE is_deleted = 0 AND status = 'ACTIVE' AND next_fire_at IS NOT NULL AND next_fire_at <= ?
		 ORDER BY next_fire_at ASC, id ASC
		 LIMIT 100`,
		nowStr,
	)
	if err != nil {
		return 0
	}

	type dueTask struct {
		wsID       int64
		rawNextStr string
		vo         ScheduledTaskVO
	}
	var candidates []dueTask
	for rows.Next() {
		var wsID int64
		var vo ScheduledTaskVO
		var runAt, cronExpr, nextFire, lastFire sql.NullString
		var gmtCreate, gmtMod string
		var modID sql.NullInt64
		if sErr := rows.Scan(
			&wsID, &vo.ID, &vo.Name, &vo.InstructionMd, &vo.SquadID, &vo.InitialAgentID, &vo.ScheduleType,
			&runAt, &cronExpr, &vo.Timezone, &vo.SessionMode, &vo.OverlapPolicy, &vo.MisfirePolicy,
			&vo.StartDeadlineSeconds, &vo.AffinityTimeoutSeconds, &vo.Status, &nextFire, &lastFire,
			&gmtCreate, &gmtMod, &vo.CreatorID, &modID, &vo.Version,
		); sErr == nil && nextFire.Valid {
			vo.RunAt = nullTimePtr(runAt)
			vo.CronExpression = nullStrPtr(cronExpr)
			vo.NextFireAt = nullTimePtr(nextFire)
			vo.LastFireAt = nullTimePtr(lastFire)
			vo.GmtCreate = formatDBTimeISO(gmtCreate)
			vo.GmtModified = formatDBTimeISO(gmtMod)
			vo.ModifierID = nullInt64Ptr(modID)
			candidates = append(candidates, dueTask{
				wsID:       wsID,
				rawNextStr: nextFire.String,
				vo:         vo,
			})
		}
	}
	_ = rows.Close()

	triggeredTotal := 0
	for _, item := range candidates {
		dueAt, ok := parseTimeAny(item.rawNextStr)
		if !ok || dueAt.After(now) {
			continue
		}

		task := item.vo
		newStatus := "ACTIVE"
		var newNextArg any
		var slotsToProcess []time.Time
		var skipAllMisfire bool

		deadlineDur := time.Duration(task.StartDeadlineSeconds) * time.Second
		if deadlineDur <= 0 {
			deadlineDur = 5 * time.Minute
		}

		if task.ScheduleType == "ONCE" {
			newStatus = "EXHAUSTED"
			newNextArg = nil
			slotsToProcess = []time.Time{dueAt}
			if task.MisfirePolicy == "SKIP_ALL" && now.Sub(dueAt) > deadlineDur {
				skipAllMisfire = true
			}
		} else {
			cronExpr := ""
			if task.CronExpression != nil {
				cronExpr = *task.CronExpression
			}
			loc, locErr := time.LoadLocation(strings.TrimSpace(task.Timezone))
			pc, cronErr := parseSpringCron(cronExpr)
			if locErr != nil || cronErr != nil {
				// Invalid persisted cron: pause task safely so scanner never spins
				_, _ = d.Store.Conn(ctx).ExecContext(
					ctx,
					`UPDATE scheduled_task SET status = 'PAUSED', next_fire_at = NULL, gmt_modified = ?, version = version + 1
					 WHERE workspace_id = ? AND id = ? AND version = ?`,
					nowStr, item.wsID, task.ID, task.Version,
				)
				continue
			}

			// Collect due slots from `dueAt` up to `now` (bounded to 32 catch-up slots) and compute next future fire > `now`.
			dueSlots := []time.Time{dueAt}
			cursor := dueAt
			var futureNext time.Time
			foundFuture := false
			for step := 0; step < 64; step++ {
				nxt, okNxt := pc.next(cursor, loc)
				if !okNxt {
					break
				}
				if !nxt.After(now) {
					if len(dueSlots) < 32 {
						dueSlots = append(dueSlots, nxt)
					} else {
						dueSlots[len(dueSlots)-1] = nxt
					}
					cursor = nxt
				} else {
					futureNext = nxt
					foundFuture = true
					break
				}
			}
			if !foundFuture {
				if nxt, okNxt := pc.next(now, loc); okNxt {
					futureNext = nxt
					foundFuture = true
				}
			}
			if foundFuture {
				newNextArg = toDBTime(futureNext)
			} else {
				newStatus = "EXHAUSTED"
				newNextArg = nil
			}

			switch task.MisfirePolicy {
			case "FIRE_ALL":
				slotsToProcess = dueSlots
			case "SKIP_ALL":
				latest := dueSlots[len(dueSlots)-1]
				slotsToProcess = []time.Time{latest}
				if len(dueSlots) > 1 || now.Sub(latest) > deadlineDur {
					skipAllMisfire = true
				}
			default: // FIRE_LATEST
				slotsToProcess = []time.Time{dueSlots[len(dueSlots)-1]}
			}
		}

		lastSlot := slotsToProcess[len(slotsToProcess)-1]
		lastFireStr := toDBTime(lastSlot)

		// Atomic optimistic-lock CAS: in a multi-node cluster, at most ONE node wins this task version!
		casRes, casErr := d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE scheduled_task
			 SET status = ?, next_fire_at = ?, last_fire_at = ?, gmt_modified = ?, version = version + 1
			 WHERE workspace_id = ? AND id = ? AND is_deleted = 0 AND status = 'ACTIVE' AND version = ?`,
			newStatus, newNextArg, lastFireStr, nowStr, item.wsID, task.ID, task.Version,
		)
		if casErr != nil {
			continue
		}
		if aff, _ := casRes.RowsAffected(); aff != 1 {
			continue
		}

		for _, slot := range slotsToProcess {
			slotStr := toDBTime(slot)
			triggerKey := fmt.Sprintf("task:%d:schedule:%d", task.ID, slot.UTC().UnixMilli())
			if existingRun, fErr := findScheduledRunByTriggerKey(ctx, d, item.wsID, triggerKey); fErr == nil && existingRun != nil {
				continue
			}

			var activeCount int
			_ = d.Store.Conn(ctx).QueryRowContext(
				ctx,
				`SELECT COUNT(1) FROM scheduled_task_run
				 WHERE workspace_id = ? AND scheduled_task_id = ?
				   AND status IN ('QUEUED','STARTING','WAITING_EXECUTOR','RUNNING','WAITING_HUMAN','PAUSED')`,
				item.wsID, task.ID,
			).Scan(&activeCount)

			var skipReasonArg any
			runStatus := "QUEUED"
			if skipAllMisfire {
				skipReasonArg = "MISFIRE"
				runStatus = "SKIPPED"
			} else if activeCount > 0 && (task.OverlapPolicy == "SKIP" || task.SessionMode == "CONTINUOUS") {
				skipReasonArg = "OVERLAP"
				runStatus = "SKIPPED"
			}

			snapJSON, sdlcID, firstStepID, frozenVerID, snapErr := buildScheduledExecutionSnapshot(ctx, d, item.wsID, &task, "SCHEDULE", slot)
			if snapErr != nil {
				skipReasonArg = "SNAPSHOT_INVALID"
				runStatus = "FAILED"
				snapJSON = `{"schemaVersion":"autowonder.scheduledTaskExecutionSnapshot.v1","degraded":true}`
			}

			var sdlcArg, stepArg any
			if sdlcID != nil {
				sdlcArg = *sdlcID
			}
			if firstStepID != nil {
				stepArg = *firstStepID
			}
			var finArg any
			if runStatus == "SKIPPED" || runStatus == "FAILED" {
				finArg = nowStr
			}

			insRes, insErr := d.Store.Conn(ctx).ExecContext(
				ctx,
				`INSERT INTO scheduled_task_run
				 (workspace_id, scheduled_task_id, trigger_key, trigger_type, scheduled_at, finished_at, status, skip_reason,
				  squad_id, initial_agent_id, current_agent_id, sdlc_id, current_step_id, session_mode,
				  degraded_resume, execution_snapshot_json, owner_id, gmt_create, gmt_modified, creator_id, modifier_id, version)
				 VALUES (?, ?, ?, 'SCHEDULE', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, 0)`,
				item.wsID, task.ID, triggerKey, slotStr, finArg, runStatus, skipReasonArg,
				task.SquadID, task.InitialAgentID, task.InitialAgentID, sdlcArg, stepArg, task.SessionMode,
				snapJSON, task.CreatorID, nowStr, nowStr, task.CreatorID, task.CreatorID,
			)
			if insErr != nil {
				continue
			}
			runID, _ := insRes.LastInsertId()
			triggeredTotal++

			if runStatus == "QUEUED" && !(activeCount > 0 && task.OverlapPolicy == "QUEUE") {
				startScheduledTaskRunExecution(ctx, d, item.wsID, runID, task.InitialAgentID, frozenVerID, sdlcID, firstStepID, task.CreatorID)
			}
		}
	}

	return triggeredTotal
}

// --- Validation, SQL Readers & 6-Field Spring Cron Evaluator ---

type normalizedScheduledTask struct {
	name                   string
	instructionMd          string
	squadID                int64
	initialAgentID         int64
	scheduleType           string
	runAtDB                string
	cronExpr               string
	timezone               string
	sessionMode            string
	overlapPolicy          string
	misfirePolicy          string
	startDeadlineSeconds   int
	affinityTimeoutSeconds int
	status                 string
}

func validateAndNormalizeScheduledTask(ctx context.Context, d *app.Deps, wsID int64, req *scheduledTaskUpsertInput, isCreate bool) (*normalizedScheduledTask, *time.Time, *result.BizError) {
	if req == nil {
		return nil, nil, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.request_required", nil, "请求不能为空", http.StatusOK, nil)
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > 256 {
		return nil, nil, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.name_invalid", []any{256}, "任务名称不能为空且不能超过 256 个字符", http.StatusOK, nil)
	}
	instr := strings.TrimSpace(req.InstructionMd)
	if instr == "" || len(instr) > 16_777_215 {
		return nil, nil, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.instruction_invalid", nil, "任务指令不能为空或过长", http.StatusOK, nil)
	}
	if req.SquadID <= 0 || req.InitialAgentID <= 0 {
		return nil, nil, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.assignment_ids_positive", nil, "小队和初始 Agent ID 必须为正数", http.StatusOK, nil)
	}
	tz := strings.TrimSpace(req.Timezone)
	if tz == "" {
		return nil, nil, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.timezone_required", nil, "timezone 不能为空", http.StatusOK, nil)
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return nil, nil, result.FromErrorDef(result.ErrScheduledTaskCronInvalid, http.StatusOK)
	}

	schedType := strings.ToUpper(strings.TrimSpace(req.ScheduleType))
	var runAtDB, cronExpr string
	var nextFire *time.Time
	hasCron := req.CronExpression != nil && strings.TrimSpace(*req.CronExpression) != ""
	hasRunAt := req.RunAt != nil && strings.TrimSpace(*req.RunAt) != ""

	switch schedType {
	case "ONCE":
		if !hasRunAt || hasCron {
			return nil, nil, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.once_fields_invalid", nil, "ONCE 必须且只能设置 runAt", http.StatusOK, nil)
		}
		t, ok := parseTimeAny(*req.RunAt)
		if !ok {
			return nil, nil, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.once_fields_invalid", nil, "runAt 时间格式不合法", http.StatusOK, nil)
		}
		runAtDB = toDBTime(t)
		nextFire = &t
	case "CRON":
		if !hasCron || hasRunAt {
			return nil, nil, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.cron_fields_invalid", nil, "CRON 必须且只能设置 cronExpression", http.StatusOK, nil)
		}
		cronExpr = strings.Join(strings.Fields(*req.CronExpression), " ")
		nf, cErr := nextCronTime(cronExpr, tz, nowUTC())
		if cErr != nil {
			return nil, nil, cErr
		}
		nextFire = &nf
	default:
		return nil, nil, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.schedule_type_invalid", nil, "scheduleType 仅支持 ONCE/CRON", http.StatusOK, nil)
	}

	sessionMode := strings.ToUpper(strings.TrimSpace(req.SessionMode))
	if sessionMode == "" && isCreate {
		sessionMode = "ISOLATED"
	}
	if sessionMode != "ISOLATED" && sessionMode != "CONTINUOUS" {
		return nil, nil, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.session_mode_invalid", nil, "sessionMode 不合法", http.StatusOK, nil)
	}
	overlapPolicy := strings.ToUpper(strings.TrimSpace(req.OverlapPolicy))
	if overlapPolicy == "" && isCreate {
		overlapPolicy = "SKIP"
	}
	if overlapPolicy != "SKIP" && overlapPolicy != "QUEUE" && overlapPolicy != "ALLOW" {
		return nil, nil, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.overlap_policy_invalid", nil, "overlapPolicy 不合法", http.StatusOK, nil)
	}
	if sessionMode == "CONTINUOUS" && overlapPolicy == "ALLOW" {
		return nil, nil, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.continuous_parallel_forbidden", nil, "CONTINUOUS 模式不能并行执行", http.StatusOK, nil)
	}
	misfirePolicy := strings.ToUpper(strings.TrimSpace(req.MisfirePolicy))
	if misfirePolicy == "" && isCreate {
		misfirePolicy = "FIRE_LATEST"
	}
	if misfirePolicy != "FIRE_LATEST" && misfirePolicy != "FIRE_ALL" && misfirePolicy != "SKIP_ALL" {
		return nil, nil, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.misfire_policy_invalid", nil, "misfirePolicy 不合法", http.StatusOK, nil)
	}

	deadline := 21600
	if req.StartDeadlineSeconds != nil {
		deadline = *req.StartDeadlineSeconds
	} else if !isCreate {
		return nil, nil, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.start_deadline_positive", nil, "startDeadlineSeconds 必须为正数", http.StatusOK, nil)
	}
	if deadline <= 0 {
		return nil, nil, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.start_deadline_positive", nil, "startDeadlineSeconds 必须为正数", http.StatusOK, nil)
	}

	affinity := 1800
	if req.AffinityTimeoutSeconds != nil {
		affinity = *req.AffinityTimeoutSeconds
	} else if !isCreate {
		return nil, nil, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.affinity_timeout_required", nil, "affinityTimeoutSeconds 不能为空", http.StatusOK, nil)
	}
	if sessionMode == "CONTINUOUS" && affinity <= 0 {
		return nil, nil, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.continuous_affinity_positive", nil, "CONTINUOUS 模式的 affinityTimeoutSeconds 必须为正数", http.StatusOK, nil)
	}

	initStatus := "ACTIVE"
	if isCreate && strings.TrimSpace(req.InitialStatus) != "" {
		initStatus = strings.ToUpper(strings.TrimSpace(req.InitialStatus))
		if initStatus != "ACTIVE" && initStatus != "PAUSED" {
			return nil, nil, result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.initial_status_invalid", nil, "initialStatus 仅支持 ACTIVE/PAUSED", http.StatusOK, nil)
		}
	}

	if be := validateScheduledTaskReferences(ctx, d, wsID, req.SquadID, req.InitialAgentID); be != nil {
		return nil, nil, be
	}

	return &normalizedScheduledTask{
		name:                   name,
		instructionMd:          instr,
		squadID:                req.SquadID,
		initialAgentID:         req.InitialAgentID,
		scheduleType:           schedType,
		runAtDB:                runAtDB,
		cronExpr:               cronExpr,
		timezone:               tz,
		sessionMode:            sessionMode,
		overlapPolicy:          overlapPolicy,
		misfirePolicy:          misfirePolicy,
		startDeadlineSeconds:   deadline,
		affinityTimeoutSeconds: affinity,
		status:                 initStatus,
	}, nextFire, nil
}

func validateScheduledTaskReferences(ctx context.Context, d *app.Deps, wsID, squadID, agentID int64) *result.BizError {
	var sqCount int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM squad WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		squadID, wsID,
	).Scan(&sqCount)
	if sqCount == 0 {
		return result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.squad_unavailable", nil, "小队不存在或不属于当前工作空间", http.StatusOK, nil)
	}

	var onlineVer sql.NullInt64
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT online_version_id FROM agent WHERE id = ? AND tenant_id = ? AND is_deleted = 0 LIMIT 1`,
		agentID, wsID,
	).Scan(&onlineVer)
	if err != nil || !onlineVer.Valid || onlineVer.Int64 <= 0 {
		return result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.initial_agent_unavailable", nil, "初始 Agent 不存在、未上线或不属于当前工作空间", http.StatusOK, nil)
	}

	var memCount int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM squad_member WHERE tenant_id = ? AND squad_id = ? AND agent_id = ?`,
		wsID, squadID, agentID,
	).Scan(&memCount)
	if memCount == 0 {
		return result.NewKeyedError(result.ErrScheduledTaskValidationFailed.Code, "scheduled_task.validation.initial_agent_not_member", nil, "初始 Agent 不是该小队成员", http.StatusOK, nil)
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanScheduledTaskVO(s rowScanner) (ScheduledTaskVO, error) {
	var vo ScheduledTaskVO
	var runAt, cronExpr, nextFire, lastFire sql.NullString
	var gmtCreate, gmtMod string
	var modID sql.NullInt64
	err := s.Scan(
		&vo.ID, &vo.Name, &vo.InstructionMd, &vo.SquadID, &vo.InitialAgentID, &vo.ScheduleType,
		&runAt, &cronExpr, &vo.Timezone, &vo.SessionMode, &vo.OverlapPolicy, &vo.MisfirePolicy,
		&vo.StartDeadlineSeconds, &vo.AffinityTimeoutSeconds, &vo.Status, &nextFire, &lastFire,
		&gmtCreate, &gmtMod, &vo.CreatorID, &modID, &vo.Version,
	)
	if err != nil {
		return vo, err
	}
	vo.RunAt = nullTimePtr(runAt)
	vo.CronExpression = nullStrPtr(cronExpr)
	vo.NextFireAt = nullTimePtr(nextFire)
	vo.LastFireAt = nullTimePtr(lastFire)
	vo.GmtCreate = formatDBTimeISO(gmtCreate)
	vo.GmtModified = formatDBTimeISO(gmtMod)
	vo.ModifierID = nullInt64Ptr(modID)
	return vo, nil
}

func loadScheduledTaskVO(ctx context.Context, d *app.Deps, wsID, id int64) (*ScheduledTaskVO, *result.BizError) {
	if wsID <= 0 || id <= 0 {
		return nil, result.FromErrorDef(result.ErrScheduledTaskNotFound, http.StatusOK)
	}
	row := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, name, instruction_md, squad_id, initial_agent_id, schedule_type, run_at, cron_expression, timezone,
		        session_mode, overlap_policy, misfire_policy, start_deadline_seconds, affinity_timeout_seconds,
		        status, next_fire_at, last_fire_at, gmt_create, gmt_modified, creator_id, modifier_id, version
		 FROM scheduled_task WHERE workspace_id = ? AND id = ? AND is_deleted = 0 LIMIT 1`,
		wsID, id,
	)
	vo, err := scanScheduledTaskVO(row)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrScheduledTaskNotFound, http.StatusOK)
	}
	return &vo, nil
}

func scanScheduledRunVO(s rowScanner) (ScheduledTaskRunVO, error) {
	var vo ScheduledTaskRunVO
	var schedAt, gCreate, gMod string
	var startedAt, finishedAt, skipReason, degReason, resSum, errStr sql.NullString
	var curAg, sdlcID, curStep sql.NullInt64
	var deg int
	err := s.Scan(
		&vo.ID, &vo.ScheduledTaskID, &vo.TriggerType, &schedAt, &startedAt, &finishedAt,
		&vo.Status, &skipReason, &curAg, &sdlcID, &curStep, &deg, &degReason,
		&resSum, &errStr, &vo.Version, &gCreate, &gMod,
	)
	if err != nil {
		return vo, err
	}
	vo.ScheduledAt = formatDBTimeISO(schedAt)
	vo.StartedAt = nullTimePtr(startedAt)
	vo.FinishedAt = nullTimePtr(finishedAt)
	vo.SkipReason = nullStrPtr(skipReason)
	vo.CurrentAgentID = nullInt64Ptr(curAg)
	vo.SdlcID = nullInt64Ptr(sdlcID)
	vo.CurrentStepID = nullInt64Ptr(curStep)
	vo.DegradedResume = deg == 1
	vo.DegradedReason = nullStrPtr(degReason)
	vo.ResultSummary = nullStrPtr(resSum)
	vo.Error = nullStrPtr(errStr)
	vo.GmtCreate = formatDBTimeISO(gCreate)
	vo.GmtModified = formatDBTimeISO(gMod)
	return vo, nil
}

const selectRunVOCols = `id, scheduled_task_id, trigger_type, scheduled_at, started_at, finished_at,
	status, skip_reason, current_agent_id, sdlc_id, current_step_id, degraded_resume, degraded_reason,
	result_summary, error, version, gmt_create, gmt_modified`

func loadScheduledTaskRunVO(ctx context.Context, d *app.Deps, wsID, runID int64) (*ScheduledTaskRunVO, *result.BizError) {
	row := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT `+selectRunVOCols+` FROM scheduled_task_run WHERE workspace_id = ? AND id = ? LIMIT 1`,
		wsID, runID,
	)
	vo, err := scanScheduledRunVO(row)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrScheduledTaskNotFound, http.StatusOK)
	}
	return &vo, nil
}

func findScheduledRunByTriggerKey(ctx context.Context, d *app.Deps, wsID int64, triggerKey string) (*ScheduledTaskRunVO, error) {
	row := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT `+selectRunVOCols+` FROM scheduled_task_run WHERE workspace_id = ? AND trigger_key = ? LIMIT 1`,
		wsID, triggerKey,
	)
	vo, err := scanScheduledRunVO(row)
	if err != nil {
		return nil, err
	}
	return &vo, nil
}

func listScheduledRunsByTask(ctx context.Context, d *app.Deps, wsID, taskID int64, limit, offset int) ([]ScheduledTaskRunVO, error) {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT `+selectRunVOCols+` FROM scheduled_task_run
		 WHERE workspace_id = ? AND scheduled_task_id = ?
		 ORDER BY id DESC LIMIT ? OFFSET ?`,
		wsID, taskID, limit, offset,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ScheduledTaskRunVO, 0)
	for rows.Next() {
		if vo, sErr := scanScheduledRunVO(rows); sErr == nil {
			out = append(out, vo)
		}
	}
	return out, nil
}

func loadScheduledTaskRunDetail(ctx context.Context, d *app.Deps, wsID, runID int64) (*ScheduledTaskRunDetailVO, *result.BizError) {
	base, be := loadScheduledTaskRunVO(ctx, d, wsID, runID)
	if be != nil {
		return nil, be
	}
	var squadID, initAgentID, ownerID int64
	var sessionMode, snapJSON string
	var resumeFrom sql.NullInt64
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT squad_id, initial_agent_id, session_mode, resume_from_run_id, owner_id, execution_snapshot_json
		 FROM scheduled_task_run WHERE workspace_id = ? AND id = ? LIMIT 1`,
		wsID, runID,
	).Scan(&squadID, &initAgentID, &sessionMode, &resumeFrom, &ownerID, &snapJSON)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrScheduledTaskNotFound, http.StatusOK)
	}
	snapMap := make(map[string]any)
	if strings.TrimSpace(snapJSON) != "" {
		_ = json.Unmarshal([]byte(snapJSON), &snapMap)
		// Sanitize frozen memory from observability detail view per ScheduledTaskRunDetailVO contract
		if ctxs, ok := snapMap["agentContexts"].([]any); ok {
			for _, item := range ctxs {
				if m, ok := item.(map[string]any); ok {
					delete(m, "memory")
				}
			}
		}
	}
	var execID sql.NullInt64
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT executor_id FROM dispatch
		 WHERE tenant_id = ? AND source_type = ? AND workitem_id = ?
		 ORDER BY id DESC LIMIT 1`,
		wsID, sourceTypeScheduledTaskRun, runID,
	).Scan(&execID)

	return &ScheduledTaskRunDetailVO{
		ScheduledTaskRunVO: *base,
		SquadID:            squadID,
		InitialAgentID:     initAgentID,
		SessionMode:        sessionMode,
		ResumeFromRunID:    nullInt64Ptr(resumeFrom),
		OwnerID:            ownerID,
		Snapshot:           snapMap,
		ExecutorID:         nullInt64Ptr(execID),
	}, nil
}

func lookupAgentDisplayName(ctx context.Context, d *app.Deps, wsID, agentID int64) string {
	var name sql.NullString
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT name FROM agent WHERE tenant_id = ? AND id = ? LIMIT 1`,
		wsID, agentID,
	).Scan(&name)
	if name.Valid && strings.TrimSpace(name.String) != "" {
		return name.String
	}
	return fmt.Sprintf("agent-%d", agentID)
}

func lookupUserDisplayName(ctx context.Context, d *app.Deps, userID int64) string {
	var uname string
	var nick sql.NullString
	if err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT username, nickname FROM user WHERE id = ? LIMIT 1`,
		userID,
	).Scan(&uname, &nick); err == nil {
		if nick.Valid && strings.TrimSpace(nick.String) != "" {
			return nick.String
		}
		return uname
	}
	return fmt.Sprintf("user-%d", userID)
}

func anyToInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case float64:
		return int64(x)
	case int:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(x, 10, 64)
		return n
	default:
		return 0
	}
}

// --- 6-Field Spring Cron Expression Evaluator ---

type parsedCron struct {
	sec        [60]bool
	min        [60]bool
	hour       [24]bool
	dom        [32]bool
	month      [13]bool
	dow        [7]bool
	domWild    bool
	dowWild    bool
}

var monthAliases = map[string]int{
	"JAN": 1, "FEB": 2, "MAR": 3, "APR": 4, "MAY": 5, "JUN": 6,
	"JUL": 7, "AUG": 8, "SEP": 9, "OCT": 10, "NOV": 11, "DEC": 12,
}

var dowAliases = map[string]int{
	"SUN": 0, "MON": 1, "TUE": 2, "WED": 3, "THU": 4, "FRI": 5, "SAT": 6,
}

func parseSpringCron(expr string) (*parsedCron, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) == 5 {
		fields = append([]string{"0"}, fields...)
	}
	if len(fields) != 6 {
		return nil, fmt.Errorf("cron requires 5 or 6 fields")
	}
	var pc parsedCron
	if err := parseCronField(fields[0], 0, 59, nil, pc.sec[:], false); err != nil {
		return nil, err
	}
	if err := parseCronField(fields[1], 0, 59, nil, pc.min[:], false); err != nil {
		return nil, err
	}
	if err := parseCronField(fields[2], 0, 23, nil, pc.hour[:], false); err != nil {
		return nil, err
	}
	pc.domWild = fields[3] == "*" || fields[3] == "?"
	if err := parseCronField(fields[3], 1, 31, nil, pc.dom[:], true); err != nil {
		return nil, err
	}
	if err := parseCronField(fields[4], 1, 12, monthAliases, pc.month[:], false); err != nil {
		return nil, err
	}
	pc.dowWild = fields[5] == "*" || fields[5] == "?"
	var dowTmp [8]bool
	if err := parseCronField(fields[5], 0, 7, dowAliases, dowTmp[:], true); err != nil {
		return nil, err
	}
	for i := 0; i < 7; i++ {
		pc.dow[i] = dowTmp[i]
	}
	if dowTmp[7] {
		pc.dow[0] = true
	}
	return &pc, nil
}

func parseCronField(raw string, minVal, maxVal int, aliases map[string]int, bits []bool, allowQ bool) error {
	if raw == "*" || (allowQ && raw == "?") {
		for i := minVal; i <= maxVal; i++ {
			bits[i] = true
		}
		return nil
	}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return fmt.Errorf("empty cron segment")
		}
		step := 1
		rangePart := part
		if slash := strings.IndexByte(part, '/'); slash != -1 {
			s, err := strconv.Atoi(part[slash+1:])
			if err != nil || s <= 0 {
				return fmt.Errorf("invalid cron step")
			}
			step = s
			rangePart = part[:slash]
		}
		start, end := minVal, maxVal
		if rangePart != "*" && !(allowQ && rangePart == "?") {
			if dash := strings.IndexByte(rangePart, '-'); dash != -1 {
				a, err1 := parseCronAtom(rangePart[:dash], aliases)
				b, err2 := parseCronAtom(rangePart[dash+1:], aliases)
				if err1 != nil || err2 != nil || a < minVal || b > maxVal || a > b {
					return fmt.Errorf("invalid cron range")
				}
				start, end = a, b
			} else {
				v, err := parseCronAtom(rangePart, aliases)
				if err != nil || v < minVal || v > maxVal {
					return fmt.Errorf("invalid cron value")
				}
				start = v
				if strings.Contains(part, "/") {
					end = maxVal
				} else {
					end = v
				}
			}
		}
		for v := start; v <= end; v += step {
			bits[v] = true
		}
	}
	return nil
}

func parseCronAtom(tok string, aliases map[string]int) (int, error) {
	up := strings.ToUpper(strings.TrimSpace(tok))
	if aliases != nil {
		if v, ok := aliases[up]; ok {
			return v, nil
		}
	}
	return strconv.Atoi(up)
}

func (pc *parsedCron) dayMatches(t time.Time) bool {
	domOK := pc.dom[t.Day()]
	dowOK := pc.dow[int(t.Weekday())]
	switch {
	case pc.domWild && pc.dowWild:
		return true
	case pc.domWild:
		return dowOK
	case pc.dowWild:
		return domOK
	default:
		return domOK || dowOK
	}
}

func (pc *parsedCron) next(after time.Time, loc *time.Location) (time.Time, bool) {
	t := after.In(loc).Truncate(time.Second).Add(time.Second)
	limit := t.AddDate(5, 0, 0)
	for t.Before(limit) {
		if !pc.month[int(t.Month())] {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, loc)
			continue
		}
		if !pc.dayMatches(t) {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, loc)
			continue
		}
		if !pc.hour[t.Hour()] {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, loc)
			continue
		}
		if !pc.min[t.Minute()] {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute()+1, 0, 0, loc)
			continue
		}
		if !pc.sec[t.Second()] {
			t = t.Add(time.Second)
			continue
		}
		return t.UTC(), true
	}
	return time.Time{}, false
}

func nextCronTime(cronExpr, timezone string, after time.Time) (time.Time, *result.BizError) {
	loc, err := time.LoadLocation(strings.TrimSpace(timezone))
	if err != nil {
		return time.Time{}, result.FromErrorDef(result.ErrScheduledTaskCronInvalid, http.StatusOK)
	}
	pc, err := parseSpringCron(cronExpr)
	if err != nil {
		return time.Time{}, result.FromErrorDef(result.ErrScheduledTaskCronInvalid, http.StatusOK)
	}
	nxt, ok := pc.next(after, loc)
	if !ok {
		return time.Time{}, result.FromErrorDef(result.ErrScheduledTaskCronInvalid, http.StatusOK)
	}
	return nxt, nil
}

func previewCronSchedule(cronExpr, timezone string, after time.Time, count int) ([]time.Time, *result.BizError) {
	loc, err := time.LoadLocation(strings.TrimSpace(timezone))
	if err != nil {
		return nil, result.FromErrorDef(result.ErrScheduledTaskCronInvalid, http.StatusOK)
	}
	pc, err := parseSpringCron(cronExpr)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrScheduledTaskCronInvalid, http.StatusOK)
	}
	out := make([]time.Time, 0, count)
	cur := after
	for i := 0; i < count; i++ {
		nxt, ok := pc.next(cur, loc)
		if !ok {
			return nil, result.FromErrorDef(result.ErrScheduledTaskCronInvalid, http.StatusOK)
		}
		out = append(out, nxt)
		cur = nxt
	}
	return out, nil
}
