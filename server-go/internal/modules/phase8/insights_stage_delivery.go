package phase8

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/db"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const (
	stageMaxExecutions       = 5000
	stageVersionSampleLimit  = 30
	stageSingleReqExecutions = 200
	stageOversizedExecutions = 500
	maxTimingOpGroups        = 32
	snapshotMaxEntryBytes    = 2 * 1024 * 1024
	snapshotMaxArchiveBytes  = 64 * 1024 * 1024
)

var (
	operationLabelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

	validDispatchStatusFilters = map[string]bool{
		"PENDING": true, "PACKAGING": true, "DISPATCHED": true, "ACKED": true, "RUNNING": true,
		"PAUSING": true, "PAUSED": true, "PAUSE_FAILED": true, "WAITING_FOR_PAUSE": true,
		"SUCCEEDED": true, "FAILED": true, "TIMEOUT": true, "CANCELED": true,
	}

	dispatchRunningStatuses = map[string]bool{
		"DISPATCHED": true, "ACKED": true, "RUNNING": true,
		"PAUSING": true, "PAUSE_FAILED": true, "WAITING_FOR_PAUSE": true,
	}

	dispatchTerminalStatuses = map[string]bool{
		"SUCCEEDED": true, "FAILED": true, "TIMEOUT": true, "CANCELED": true,
	}

	stageQueryEventTypes = map[string]bool{
		"step.started": true, "step.completed": true, "step.failed": true, "step.fix_required": true,
		"step.reused": true, "step.skipped": true, "step.stale": true, "step.cancelled": true,
		"step.blocked": true, "step.timing": true,
		"session.interrupted": true, "session.failed": true, "session.cancelled": true, "session.resumed": true,
		"dispatch.paused": true, "dispatch.resumed": true, "dispatch.recovered": true,
		"dispatch.executor_failover": true, "dispatch.failed": true, "dispatch.cancelled": true, "dispatch.completed": true,
	}

	activityEventTypes = map[string]bool{
		"step.started": true, "step.completed": true, "step.failed": true, "step.fix_required": true,
		"step.cancelled": true, "step.blocked": true, "step.reused": true, "step.stale": true, "step.skipped": true,
		"step.checklist_updated": true, "step.completion_requested": true, "completion_requested": true,
		"step.gate_started": true, "step.gate_finished": true, "step.gate_failed": true,
		"artifact.discovered": true, "artifact.hashed": true, "artifact.sealed": true,
		"session.started": true, "session.interrupted": true, "session.resumed": true, "session.forked": true,
		"session.completed": true, "session.failed": true, "session.cancelled": true,
		"dispatch.paused": true, "dispatch.resumed": true, "dispatch.recovered": true,
		"dispatch.executor_failover": true, "dispatch.failed": true, "dispatch.cancelled": true, "dispatch.completed": true,
		"turn.started": true, "turn.completed": true, "turn.failed": true, "turn.interrupted": true,
		"llm.started": true, "llm.completed": true, "llm.failed": true,
		"llm.thinking_started": true, "llm.thinking_completed": true,
		"mcp.call": true, "mcp.result": true, "cli.call": true, "cli.result": true, "bash.call": true, "bash.result": true,
		"skill.loaded": true, "skill.invoked": true, "plugin.loaded": true,
		"subagent.requested": true, "subagent.started": true, "subagent.completed": true, "subagent.failed": true, "subagent.cancelled": true,
		"context.compact_started": true, "context.compact_completed": true, "task.failed": true, "runtime.failed": true,
		"agent.started": true, "agent.message": true, "agent.tool_use": true, "agent.tool_result": true, "agent.progress": true,
		"runtime.wait_started": true, "runtime.wait_finished": true, "runtime.last_activity": true,
	}

	timelineTerminalEvents = map[string]bool{
		"step.completed": true, "step.failed": true, "step.reused": true, "step.stale": true,
		"step.skipped": true, "step.cancelled": true, "step.blocked": true,
		"dispatch.failed": true, "dispatch.cancelled": true, "dispatch.completed": true,
	}
	timelineStopEvents = map[string]bool{
		"session.interrupted": true, "session.failed": true, "session.cancelled": true, "dispatch.paused": true,
	}
	timelineResumeEvents = map[string]bool{
		"session.resumed": true, "dispatch.resumed": true, "dispatch.recovered": true,
	}
)

type StepTimingOperationVO struct {
	Target     string `json:"target"`
	Operation  string `json:"operation"`
	Kind       string `json:"kind"`
	Count      int64  `json:"count"`
	DurationMs int64  `json:"durationMs"`
}

type StepTimingVO struct {
	StepID                 *int64                  `json:"stepId"`
	Name                   string                  `json:"name"`
	Status                 string                  `json:"status"`
	DurationMs             *int64                  `json:"durationMs"`
	ExternalWaitMs         *int64                  `json:"externalWaitMs"`
	OtherWaitMs            int64                   `json:"otherWaitMs"`
	UnknownMs              *int64                  `json:"unknownMs"`
	AfterKnownWaitMs       *int64                  `json:"afterKnownWaitMs"`
	UnobservedTailMs       int64                   `json:"unobservedTailMs"`
	ProcessingMs           *int64                  `json:"processingMs"`
	Instrumented           bool                    `json:"instrumented"`
	ObservationDelayMs     int64                   `json:"observationDelayMs"`
	OmittedOperationGroups int                     `json:"omittedOperationGroups"`
	Operations             []StepTimingOperationVO `json:"operations"`
}

type StageDurationAgentVersionVO struct {
	AgentVersionID      int64 `json:"agentVersionId"`
	AgentVersionNo      *int  `json:"agentVersionNo"`
	CurrentAgentVersion bool  `json:"currentAgentVersion"`
	ExecutionCount      int64 `json:"executionCount"`
}

type StageDurationSampleVO struct {
	DispatchID          int64        `json:"dispatchId"`
	WorkitemID          int64        `json:"workitemId"`
	Title               string       `json:"title"`
	AgentName           *string      `json:"agentName"`
	AgentID             int64        `json:"agentId"`
	AgentVersionID      *int64       `json:"agentVersionId"`
	AgentVersionNo      *int         `json:"agentVersionNo"`
	DispatchStatus      string       `json:"dispatchStatus"`
	CurrentAgentVersion bool         `json:"currentAgentVersion"`
	CreatedAt           string       `json:"createdAt"`
	Status              string       `json:"status"`
	DurationMs          *int64       `json:"durationMs"`
	Timing              StepTimingVO `json:"timing"`
}

type StageDurationStageSampleVO struct {
	Key        string       `json:"key"`
	StepID     *int64       `json:"stepId"`
	StepOrder  *int         `json:"stepOrder"`
	Name       string       `json:"name"`
	Status     string       `json:"status"`
	DurationMs *int64       `json:"durationMs"`
	Timing     StepTimingVO `json:"timing"`
}

type StageDurationVersionSampleVO struct {
	DispatchID          int64                        `json:"dispatchId"`
	WorkitemID          int64                        `json:"workitemId"`
	Title               string                       `json:"title"`
	AgentName           *string                      `json:"agentName"`
	AgentID             int64                        `json:"agentId"`
	AgentVersionID      *int64                       `json:"agentVersionId"`
	AgentVersionNo      *int                         `json:"agentVersionNo"`
	DispatchStatus      string                       `json:"dispatchStatus"`
	CurrentAgentVersion bool                         `json:"currentAgentVersion"`
	CreatedAt           string                       `json:"createdAt"`
	Status              string                       `json:"status"`
	DurationMs          *int64                       `json:"durationMs"`
	Timing              *StepTimingVO                `json:"timing"`
	SdlcID              *int64                       `json:"sdlcId"`
	SdlcName            *string                      `json:"sdlcName"`
	SnapshotID          *int64                       `json:"snapshotId"`
	SnapshotSource      *string                      `json:"snapshotSource"`
	Complete            bool                         `json:"complete"`
	Stages              []StageDurationStageSampleVO `json:"stages"`
}

type StageDurationStageVO struct {
	Key                     string                  `json:"key"`
	AgentID                 *int64                  `json:"agentId"`
	AgentName               *string                 `json:"agentName"`
	AgentVersionID          *int64                  `json:"agentVersionId"`
	AgentVersionNo          *int                    `json:"agentVersionNo"`
	CurrentAgentVersion     *bool                   `json:"currentAgentVersion"`
	SdlcID                  *int64                  `json:"sdlcId"`
	SnapshotID              *int64                  `json:"snapshotId"`
	SdlcName                *string                 `json:"sdlcName"`
	StepID                  *int64                  `json:"stepId"`
	StepOrder               *int                    `json:"stepOrder"`
	Name                    string                  `json:"name"`
	CurrentDefinition       bool                    `json:"currentDefinition"`
	SampleCount             int                     `json:"sampleCount"`
	CompletedCount          int                     `json:"completedCount"`
	ActiveCount             int                     `json:"activeCount"`
	IncompleteCount         int                     `json:"incompleteCount"`
	ReusedCount             int                     `json:"reusedCount"`
	SkippedCount            int                     `json:"skippedCount"`
	MissingDurationCount    int                     `json:"missingDurationCount"`
	TotalDurationMs         int64                   `json:"totalDurationMs"`
	AverageDurationMs       *int64                  `json:"averageDurationMs"`
	MedianDurationMs        *int64                  `json:"medianDurationMs"`
	P90DurationMs           *int64                  `json:"p90DurationMs"`
	ExternalWaitMs          *int64                  `json:"externalWaitMs"`
	OtherWaitMs             int64                   `json:"otherWaitMs"`
	UnknownMs               int64                   `json:"unknownMs"`
	ProcessingMs            int64                   `json:"processingMs"`
	UnobservedTailMs        int64                   `json:"unobservedTailMs"`
	AfterKnownWaitMs        int64                   `json:"afterKnownWaitMs"`
	ObservationDelayMs      int64                   `json:"observationDelayMs"`
	OmittedOperationGroups  int                     `json:"omittedOperationGroups"`
	InstrumentedSampleCount int                     `json:"instrumentedSampleCount"`
	CoveredSampleCount      int                     `json:"coveredSampleCount"`
	AfterKnownWaitMedianMs  *int64                  `json:"afterKnownWaitMedianMs"`
	AfterKnownWaitP90Ms     *int64                  `json:"afterKnownWaitP90Ms"`
	Operations              []StepTimingOperationVO `json:"operations"`
	Slowest                 []StageDurationSampleVO `json:"slowest"`
}

type StageFlowSnapshotVO struct {
	ID            int64          `json:"id"`
	SdlcID        int64          `json:"sdlcId"`
	ContentHash   string         `json:"contentHash"`
	CapturedAt    string         `json:"capturedAt"`
	Configuration map[string]any `json:"configuration"`
}

type StageDurationRecoveryVO struct {
	Checked              int    `json:"checked"`
	Recovered            int    `json:"recovered"`
	Unavailable          int    `json:"unavailable"`
	Failed               int    `json:"failed"`
	Remaining            int    `json:"remaining"`
	NextBeforeDispatchID *int64 `json:"nextBeforeDispatchId"`
}

type StageDurationVO struct {
	StartDate                   string                         `json:"startDate"`
	EndDate                     string                         `json:"endDate"`
	Timezone                    string                         `json:"timezone"`
	CalculatedAt                string                         `json:"calculatedAt"`
	ExecutionCount              int                            `json:"executionCount"`
	WorkitemCount               int64                          `json:"workitemCount"`
	MeasuredExecutionCount      int                            `json:"measuredExecutionCount"`
	StageExecutionCount         int                            `json:"stageExecutionCount"`
	NoStageExecutionCount       int                            `json:"noStageExecutionCount"`
	NotApplicableExecutionCount int                            `json:"notApplicableExecutionCount"`
	MissingDurationCount        int                            `json:"missingDurationCount"`
	TotalDurationMs             int64                          `json:"totalDurationMs"`
	Stages                      []StageDurationStageVO         `json:"stages"`
	VersionSamples              []StageDurationVersionSampleVO `json:"versionSamples"`
	FlowSnapshots               []StageFlowSnapshotVO          `json:"flowSnapshots"`
	RecoverableSnapshotCount    int                            `json:"recoverableSnapshotCount"`
	SampleLimit                 *int                           `json:"sampleLimit"`
}

type StageDurationPlanSnapshotVO struct {
	MaxDispatchID *int64 `json:"maxDispatchId"`
	CalculatedAt  string `json:"calculatedAt"`
}

type StageDurationPlanShardVO struct {
	SdlcID         int64   `json:"sdlcId"`
	SdlcName       *string `json:"sdlcName"`
	ExecutionCount int     `json:"executionCount"`
	Oversized      bool    `json:"oversized"`
}

type StageDurationPlanVO struct {
	Snapshot                    StageDurationPlanSnapshotVO `json:"snapshot"`
	Mode                        string                      `json:"mode"`
	ExecutionCount              int                         `json:"executionCount"`
	WorkitemCount               int64                       `json:"workitemCount"`
	NotApplicableExecutionCount int                         `json:"notApplicableExecutionCount"`
	RecoverableSnapshotCount    int                         `json:"recoverableSnapshotCount"`
	FirstExecutionDate          string                      `json:"firstExecutionDate"`
	LastExecutionDate           string                      `json:"lastExecutionDate"`
	Shards                      []StageDurationPlanShardVO  `json:"shards"`
}

func (e *Engine) registerStageAndAnalyticsRoutes(reg *registry.Registry) {
	handlePhase8(reg, "insights.StageDurationController.workers:GET:/api/insights/stage-duration/workers", http.MethodGet, "/api/insights/stage-duration/workers", e.handleStageDurationWorkers)
	handlePhase8(reg, "insights.StageDurationController.get:GET:/api/insights/stage-duration", http.MethodGet, "/api/insights/stage-duration", e.handleStageDurationGet)
	handlePhase8(reg, "insights.StageDurationController.plan:GET:/api/insights/stage-duration/plan", http.MethodGet, "/api/insights/stage-duration/plan", e.handleStageDurationPlan)
	handlePhase8(reg, "insights.StageDurationController.versions:GET:/api/insights/stage-duration/versions", http.MethodGet, "/api/insights/stage-duration/versions", e.handleStageDurationVersions)
	handlePhase8(reg, "insights.StageDurationController.versionSamples:GET:/api/insights/stage-duration/version-samples", http.MethodGet, "/api/insights/stage-duration/version-samples", e.handleStageDurationVersionSamples)
	handlePhase8(reg, "insights.StageDurationController.recover:POST:/api/insights/stage-duration/recover-snapshots", http.MethodPost, "/api/insights/stage-duration/recover-snapshots", e.handleStageDurationRecover)

	handlePhase8(reg, "insights.DeliveryAnalyticsController.get:GET:/api/insights/delivery-analysis", http.MethodGet, "/api/insights/delivery-analysis", e.handleDeliveryAnalyticsGet)
}

func parseExcludeCanceled(r *http.Request) bool {
	b, err := strconv.ParseBool(strings.TrimSpace(r.URL.Query().Get("exclude_canceled_workitems")))
	return err == nil && b
}

func (e *Engine) handleStageDurationWorkers(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看阶段耗时")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	excludeCanceled := parseExcludeCanceled(r)
	q := `SELECT DISTINCT d.agent_id, COALESCE(a.name, '')
	      FROM dispatch d
	      JOIN workitem w ON w.id = d.workitem_id AND w.tenant_id = d.tenant_id AND w.is_deleted = 0
	      LEFT JOIN agent a ON a.id = d.agent_id AND a.tenant_id = d.tenant_id
	      WHERE d.tenant_id = ? AND d.is_deleted = 0 AND d.source_type = 'WORKITEM' AND d.agent_id IS NOT NULL`
	if excludeCanceled {
		q += ` AND NOT EXISTS (SELECT 1 FROM status_node node WHERE node.id = w.status_node_id AND node.tenant_id = w.tenant_id AND UPPER(COALESCE(node.category, '')) = 'CANCELED')`
	}
	q += ` ORDER BY a.name ASC, d.agent_id ASC`

	rows, err := e.d.Store.Conn(r.Context()).QueryContext(r.Context(), q, p.CurrentWorkspaceID)
	out := make([]InsightWorkerVO, 0)
	if err != nil {
		result.WriteOK(w, out)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var aid int64
		var name string
		if err := rows.Scan(&aid, &name); err == nil {
			out = append(out, InsightWorkerVO{ID: strconv.FormatInt(aid, 10), Name: name})
		}
	}
	result.WriteOK(w, out)
}

type stageExecutionRow struct {
	id                  int64
	tenantID            int64
	workitemID          int64
	sdlcStepID          *int64
	status              string
	gmtCreate           time.Time
	gmtModified         time.Time
	packageOssRef       string
	agentID             int64
	agentVersionID      *int64
	agentVersionNo      *int
	snapshotID          *int64
	snapshotSource      *string
	currentAgentVersion bool
	title               string
	agentName           *string
	sdlcID              *int64
	sdlcName            *string
	version             int
}

func isExecutionRecoverable(ex stageExecutionRow) bool {
	if ex.snapshotID != nil {
		return false
	}
	if ex.snapshotSource != nil && *ex.snapshotSource != "UNAVAILABLE" && *ex.snapshotSource != "UNVERIFIED" {
		return false
	}
	if strings.TrimSpace(ex.packageOssRef) == "" {
		return false
	}
	return dispatchTerminalStatuses[ex.status]
}

func validateStageWindowAndFilters(start, end LocalDate, squadID, sdlcID, agentID, agentVersionID *int64, statusFilter string) *result.BizError {
	today := todayShanghai()
	if start.After(end) || end.After(today) || daysBetween(start, end) >= 366 {
		return result.NewKeyedError(result.ErrParamInvalid.Code, "insights.invalid_date_range", nil, "Invalid stage duration range", http.StatusOK, nil)
	}
	if (squadID != nil && *squadID <= 0) || (sdlcID != nil && *sdlcID <= 0) || (agentID != nil && *agentID <= 0) || (agentVersionID != nil && *agentVersionID <= 0) {
		return result.NewKeyedError(result.ErrParamInvalid.Code, "error.param_invalid", nil, "Invalid stage duration filter", http.StatusOK, nil)
	}
	if statusFilter != "" && !validDispatchStatusFilters[statusFilter] {
		return result.NewKeyedError(result.ErrParamInvalid.Code, "error.param_invalid", nil, "Invalid stage duration status filter", http.StatusOK, nil)
	}
	return nil
}

func (e *Engine) handleStageDurationGet(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看阶段耗时")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	start, ok1 := parseLocalDate(r.URL.Query().Get("start_date"))
	end, ok2 := parseLocalDate(r.URL.Query().Get("end_date"))
	if !ok1 || !ok2 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	squadID := httpx.QueryInt64Ptr(r, "squad_id")
	sdlcID := httpx.QueryInt64Ptr(r, "sdlc_id")
	agentID := httpx.QueryInt64Ptr(r, "agent_id")
	agentVersionID := httpx.QueryInt64Ptr(r, "agent_version_id")
	maxDispatchID := httpx.QueryInt64Ptr(r, "max_dispatch_id")
	statusFilter := strings.TrimSpace(r.URL.Query().Get("status"))
	groupBy := strings.TrimSpace(r.URL.Query().Get("group_by"))
	if groupBy == "" {
		groupBy = "stage"
	}
	excludeCanceled := parseExcludeCanceled(r)

	if vErr := validateStageWindowAndFilters(start, end, squadID, sdlcID, agentID, agentVersionID, statusFilter); vErr != nil {
		result.WriteError(w, r, vErr)
		return
	}
	if groupBy != "stage" && groupBy != "agent_version" && groupBy != "sdlc_snapshot" {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "error.param_invalid", nil, "Unknown stage duration grouping", http.StatusOK, nil))
		return
	}

	from := start.StartOfDay()
	to := end.AddDate(0, 0, 1).StartOfDay()
	execs, loadErr := e.loadStageExecutions(r.Context(), p.CurrentWorkspaceID, &from, &to, squadID, sdlcID, agentID, agentVersionID, statusFilter, excludeCanceled, maxDispatchID, stageMaxExecutions+1)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	if len(execs) > stageMaxExecutions {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "insights.stage_duration_range_too_large", []any{stageMaxExecutions}, "Stage duration query exceeds limit", http.StatusOK, nil))
		return
	}

	report := e.aggregateStageDurations(r.Context(), p.CurrentWorkspaceID, execs, groupBy)
	report.StartDate = start.String()
	report.EndDate = end.String()
	result.WriteOK(w, report)
}

func (e *Engine) handleStageDurationPlan(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看阶段耗时")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	start, ok1 := parseLocalDate(r.URL.Query().Get("start_date"))
	end, ok2 := parseLocalDate(r.URL.Query().Get("end_date"))
	if !ok1 || !ok2 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	squadID := httpx.QueryInt64Ptr(r, "squad_id")
	sdlcID := httpx.QueryInt64Ptr(r, "sdlc_id")
	agentID := httpx.QueryInt64Ptr(r, "agent_id")
	agentVersionID := httpx.QueryInt64Ptr(r, "agent_version_id")
	statusFilter := strings.TrimSpace(r.URL.Query().Get("status"))
	excludeCanceled := parseExcludeCanceled(r)

	if vErr := validateStageWindowAndFilters(start, end, squadID, sdlcID, agentID, agentVersionID, statusFilter); vErr != nil {
		result.WriteError(w, r, vErr)
		return
	}

	from := start.StartOfDay()
	to := end.AddDate(0, 0, 1).StartOfDay()
	execs, loadErr := e.loadStageExecutions(r.Context(), p.CurrentWorkspaceID, &from, &to, squadID, sdlcID, agentID, agentVersionID, statusFilter, excludeCanceled, nil, stageMaxExecutions+1)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	if len(execs) > stageMaxExecutions {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "insights.stage_duration_range_too_large", []any{stageMaxExecutions}, "Stage duration query exceeds limit", http.StatusOK, nil))
		return
	}

	bySdlc := make(map[int64]*StageDurationPlanShardVO)
	notApplicable := 0
	recoverableCount := 0
	wiSet := make(map[int64]bool)
	var maxDispID *int64
	var minDate, maxDate *LocalDate

	for _, ex := range execs {
		wiSet[ex.workitemID] = true
		if maxDispID == nil || ex.id > *maxDispID {
			idCopy := ex.id
			maxDispID = &idCopy
		}
		d := localDateOfTime(ex.gmtCreate)
		if minDate == nil || d.Before(*minDate) {
			dCopy := d
			minDate = &dCopy
		}
		if maxDate == nil || d.After(*maxDate) {
			dCopy := d
			maxDate = &dCopy
		}
		if isExecutionRecoverable(ex) {
			recoverableCount++
		}
		if ex.sdlcID == nil {
			notApplicable++
			continue
		}
		sh, exists := bySdlc[*ex.sdlcID]
		if !exists {
			sh = &StageDurationPlanShardVO{
				SdlcID:   *ex.sdlcID,
				SdlcName: ex.sdlcName,
			}
			bySdlc[*ex.sdlcID] = sh
		}
		if sh.SdlcName == nil && ex.sdlcName != nil {
			sh.SdlcName = ex.sdlcName
		}
		sh.ExecutionCount++
	}

	shards := make([]StageDurationPlanShardVO, 0, len(bySdlc))
	for _, sh := range bySdlc {
		sh.Oversized = sh.ExecutionCount > stageOversizedExecutions
		shards = append(shards, *sh)
	}
	sort.SliceStable(shards, func(i, j int) bool {
		if shards[i].ExecutionCount != shards[j].ExecutionCount {
			return shards[i].ExecutionCount > shards[j].ExecutionCount
		}
		return shards[i].SdlcID < shards[j].SdlcID
	})

	mode := "sharded"
	if sdlcID != nil || len(shards) <= 1 || len(execs) <= stageSingleReqExecutions {
		mode = "single"
	}
	firstDateStr, lastDateStr := "", ""
	if minDate != nil {
		firstDateStr = minDate.String()
	}
	if maxDate != nil {
		lastDateStr = maxDate.String()
	}

	result.WriteOK(w, StageDurationPlanVO{
		Snapshot: StageDurationPlanSnapshotVO{
			MaxDispatchID: maxDispID,
			CalculatedAt:  nowISOInstant(),
		},
		Mode:                        mode,
		ExecutionCount:              len(execs),
		WorkitemCount:               int64(len(wiSet)),
		NotApplicableExecutionCount: notApplicable,
		RecoverableSnapshotCount:    recoverableCount,
		FirstExecutionDate:          firstDateStr,
		LastExecutionDate:           lastDateStr,
		Shards:                      shards,
	})
}

func (e *Engine) handleStageDurationVersions(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看阶段耗时")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	agentIDPtr := httpx.QueryInt64Ptr(r, "agent_id")
	if agentIDPtr == nil || *agentIDPtr <= 0 {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "error.param_invalid", nil, "Employee id must be positive", http.StatusOK, nil))
		return
	}
	excludeCanceled := parseExcludeCanceled(r)
	q := `SELECT d.agent_version_id, av.version_no,
	             CASE WHEN av.id IS NOT NULL AND a.online_version_id IS NOT NULL AND av.id = a.online_version_id THEN 1 ELSE 0 END AS is_cur,
	             COUNT(1)
	      FROM dispatch d
	      JOIN workitem w ON w.id = d.workitem_id AND w.tenant_id = d.tenant_id AND w.is_deleted = 0
	      LEFT JOIN agent_version av ON av.id = d.agent_version_id AND av.tenant_id = d.tenant_id AND av.agent_id = d.agent_id
	      LEFT JOIN agent a ON a.id = d.agent_id AND a.tenant_id = d.tenant_id
	      WHERE d.tenant_id = ? AND d.is_deleted = 0 AND d.source_type = 'WORKITEM'
	        AND d.agent_id = ? AND d.agent_version_id IS NOT NULL`
	if excludeCanceled {
		q += ` AND NOT EXISTS (SELECT 1 FROM status_node node WHERE node.id = w.status_node_id AND node.tenant_id = w.tenant_id AND UPPER(COALESCE(node.category, '')) = 'CANCELED')`
	}
	q += ` GROUP BY d.agent_version_id, av.version_no, av.id, a.online_version_id ORDER BY av.version_no DESC, d.agent_version_id DESC`

	rows, err := e.d.Store.Conn(r.Context()).QueryContext(r.Context(), q, p.CurrentWorkspaceID, *agentIDPtr)
	out := make([]StageDurationAgentVersionVO, 0)
	if err != nil {
		result.WriteOK(w, out)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var vo StageDurationAgentVersionVO
		var verNo sql.NullInt64
		var isCur int
		if err := rows.Scan(&vo.AgentVersionID, &verNo, &isCur, &vo.ExecutionCount); err == nil {
			if verNo.Valid {
				vn := int(verNo.Int64)
				vo.AgentVersionNo = &vn
			}
			vo.CurrentAgentVersion = isCur == 1
			out = append(out, vo)
		}
	}
	result.WriteOK(w, out)
}

func (e *Engine) handleStageDurationVersionSamples(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看阶段耗时")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	agentIDPtr := httpx.QueryInt64Ptr(r, "agent_id")
	if agentIDPtr == nil || *agentIDPtr <= 0 {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "error.param_invalid", nil, "Employee id must be positive", http.StatusOK, nil))
		return
	}
	var versionIDs []int64
	seenV := make(map[int64]bool)
	invalidV := false
	for _, rawVal := range r.URL.Query()["version_ids"] {
		for _, tok := range strings.Split(rawVal, ",") {
			s := strings.TrimSpace(tok)
			if s == "" {
				continue
			}
			vid, err := strconv.ParseInt(s, 10, 64)
			if err != nil || vid <= 0 || seenV[vid] {
				invalidV = true
				break
			}
			seenV[vid] = true
			versionIDs = append(versionIDs, vid)
		}
	}
	if invalidV || len(versionIDs) == 0 || len(versionIDs) > 2 {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "error.param_invalid", nil, "Select one or two distinct employee version ids", http.StatusOK, nil))
		return
	}

	rawStart := strings.TrimSpace(r.URL.Query().Get("start_date"))
	rawEnd := strings.TrimSpace(r.URL.Query().Get("end_date"))
	var fromPtr, toPtr *time.Time
	var startDate, endDate LocalDate
	hasWindow := rawStart != "" || rawEnd != ""
	if hasWindow {
		var ok1, ok2 bool
		startDate, ok1 = parseLocalDate(rawStart)
		endDate, ok2 = parseLocalDate(rawEnd)
		if !ok1 || !ok2 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		if vErr := validateStageWindowAndFilters(startDate, endDate, nil, nil, nil, nil, ""); vErr != nil {
			result.WriteError(w, r, vErr)
			return
		}
		f := startDate.StartOfDay()
		t := endDate.AddDate(0, 0, 1).StartOfDay()
		fromPtr = &f
		toPtr = &t
	}
	excludeCanceled := parseExcludeCanceled(r)

	var allExecs []stageExecutionRow
	for _, vid := range versionIDs {
		vidCopy := vid
		part, loadErr := e.loadStageExecutions(r.Context(), p.CurrentWorkspaceID, fromPtr, toPtr, nil, nil, agentIDPtr, &vidCopy, "", excludeCanceled, nil, stageVersionSampleLimit)
		if loadErr != nil {
			result.WriteError(w, r, loadErr)
			return
		}
		allExecs = append(allExecs, part...)
	}

	report := e.aggregateStageDurations(r.Context(), p.CurrentWorkspaceID, allExecs, "agent_version")
	lim := stageVersionSampleLimit
	report.SampleLimit = &lim
	if hasWindow {
		report.StartDate = startDate.String()
		report.EndDate = endDate.String()
	}
	result.WriteOK(w, report)
}

func (e *Engine) handleStageDurationRecover(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_WRITE", "恢复历史流程快照")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	start, ok1 := parseLocalDate(r.URL.Query().Get("start_date"))
	end, ok2 := parseLocalDate(r.URL.Query().Get("end_date"))
	if !ok1 || !ok2 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	squadID := httpx.QueryInt64Ptr(r, "squad_id")
	sdlcID := httpx.QueryInt64Ptr(r, "sdlc_id")
	beforeDispatchID := httpx.QueryInt64Ptr(r, "before_dispatch_id")
	if vErr := validateStageWindowAndFilters(start, end, squadID, sdlcID, nil, nil, ""); vErr != nil {
		result.WriteError(w, r, vErr)
		return
	}
	if beforeDispatchID != nil && *beforeDispatchID <= 0 {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "error.param_invalid", nil, "Recovery cursor must be a positive dispatch id", http.StatusOK, nil))
		return
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	from := start.StartOfDay()
	to := end.AddDate(0, 0, 1).StartOfDay()
	allExecs, loadErr := e.loadStageExecutions(ctx, wsID, &from, &to, squadID, sdlcID, nil, nil, "", false, nil, 0)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}

	var candidates []stageExecutionRow
	for _, ex := range allExecs {
		if beforeDispatchID != nil && ex.id >= *beforeDispatchID {
			continue
		}
		if ex.snapshotID != nil {
			continue
		}
		if ex.snapshotSource != nil && *ex.snapshotSource != "UNAVAILABLE" && *ex.snapshotSource != "UNVERIFIED" && *ex.snapshotSource != "RECOVERED" {
			continue
		}
		if !dispatchTerminalStatuses[ex.status] || strings.TrimSpace(ex.packageOssRef) == "" {
			continue
		}
		candidates = append(candidates, ex)
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].id > candidates[j].id
	})
	if len(candidates) == 0 {
		result.WriteOK(w, StageDurationRecoveryVO{})
		return
	}
	totalCandidates := len(candidates)
	pending := candidates
	if len(pending) > 20 {
		pending = pending[:20]
	}

	firstEvents := e.loadFirstEventTimes(ctx, wsID, pending)
	recovered, unavailable, failed := 0, 0, 0
	for _, ex := range pending {
		ok, err := e.recoverOneExecutionSnapshot(ctx, ex, firstEvents[ex.id])
		if err != nil {
			failed++
		} else if ok {
			recovered++
		} else {
			unavailable++
		}
	}
	left := totalCandidates - len(pending)
	if left < 0 {
		left = 0
	}
	var nextCursor *int64
	if left > 0 {
		lastID := pending[len(pending)-1].id
		nextCursor = &lastID
	}
	result.WriteOK(w, StageDurationRecoveryVO{
		Checked:              len(pending),
		Recovered:            recovered,
		Unavailable:          unavailable,
		Failed:               failed,
		Remaining:            left,
		NextBeforeDispatchID: nextCursor,
	})
}

func (e *Engine) loadStageExecutions(
	ctx context.Context,
	tenantID int64,
	from, to *time.Time,
	squadID, sdlcID, agentID, agentVersionID *int64,
	statusFilter string,
	excludeCanceled bool,
	maxDispatchID *int64,
	limit int,
) ([]stageExecutionRow, *result.BizError) {
	q := `SELECT d.id, d.tenant_id, d.workitem_id, d.sdlc_step_id, d.status, d.gmt_create, d.gmt_modified, COALESCE(d.package_oss_ref, ''),
	             d.agent_id, d.agent_version_id, av.version_no,
	             snap.id,
	             CASE bound.source WHEN 'RECOVERED' THEN 'UNVERIFIED' WHEN 'RECOVERED_FROZEN' THEN 'RECOVERED' ELSE bound.source END,
	             CASE WHEN av.id IS NOT NULL AND a.online_version_id IS NOT NULL AND av.id = a.online_version_id THEN 1 ELSE 0 END,
	             w.title, a.name, COALESCE(snap.sdlc_id, entry.sdlc_id, av.sdlc_id), s.name, d.version
	      FROM dispatch d
	      JOIN workitem w ON w.id = d.workitem_id AND w.tenant_id = d.tenant_id AND w.is_deleted = 0
	      LEFT JOIN sdlc_step entry ON entry.id = d.sdlc_step_id AND entry.tenant_id = d.tenant_id
	      LEFT JOIN agent_version av ON av.id = d.agent_version_id AND av.tenant_id = d.tenant_id AND av.agent_id = d.agent_id
	      LEFT JOIN dispatch_sdlc_snapshot bound ON bound.dispatch_id = d.id AND bound.workspace_id = d.tenant_id
	      LEFT JOIN sdlc_execution_snapshot snap ON snap.id = bound.snapshot_id AND snap.workspace_id = d.tenant_id AND bound.source IN ('CAPTURED', 'RECOVERED_FROZEN')
	      LEFT JOIN sdlc s ON s.id = COALESCE(snap.sdlc_id, entry.sdlc_id, av.sdlc_id) AND s.tenant_id = d.tenant_id
	      LEFT JOIN agent a ON a.id = d.agent_id AND a.tenant_id = d.tenant_id
	      WHERE d.tenant_id = ? AND d.is_deleted = 0 AND d.source_type = 'WORKITEM'`
	args := []any{tenantID}
	if excludeCanceled {
		q += ` AND NOT EXISTS (SELECT 1 FROM status_node node WHERE node.id = w.status_node_id AND node.tenant_id = w.tenant_id AND UPPER(COALESCE(node.category, '')) = 'CANCELED')`
	}
	if agentID != nil {
		q += ` AND d.agent_id = ?`
		args = append(args, *agentID)
	}
	if agentVersionID != nil {
		q += ` AND d.agent_version_id = ?`
		args = append(args, *agentVersionID)
	}
	if statusFilter != "" {
		q += ` AND d.status = ?`
		args = append(args, statusFilter)
	}
	if squadID != nil {
		q += ` AND EXISTS (SELECT 1 FROM squad_member sm JOIN squad sq ON sq.id = sm.squad_id AND sq.tenant_id = sm.tenant_id WHERE sm.tenant_id = d.tenant_id AND sm.agent_id = d.agent_id AND sm.squad_id = ? AND sq.is_deleted = 0)`
		args = append(args, *squadID)
	}
	if sdlcID != nil {
		q += ` AND COALESCE(snap.sdlc_id, entry.sdlc_id, av.sdlc_id) = ?`
		args = append(args, *sdlcID)
	}
	if maxDispatchID != nil {
		q += ` AND d.id <= ?`
		args = append(args, *maxDispatchID)
	}

	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusOK)
	}
	defer rows.Close()

	var out []stageExecutionRow
	for rows.Next() {
		var r stageExecutionRow
		var stepID, avID, verNo, snapID, resolvedSdlcID sql.NullInt64
		var cStr, mStr string
		var snapSrc, aName, sName sql.NullString
		var isCur int
		if err := rows.Scan(
			&r.id, &r.tenantID, &r.workitemID, &stepID, &r.status, &cStr, &mStr, &r.packageOssRef,
			&r.agentID, &avID, &verNo, &snapID, &snapSrc, &isCur,
			&r.title, &aName, &resolvedSdlcID, &sName, &r.version,
		); err != nil {
			continue
		}
		ct, okC := parseDBTime(cStr)
		if !okC {
			continue
		}
		if from != nil && ct.Before(*from) {
			continue
		}
		if to != nil && !ct.Before(*to) {
			continue
		}
		mt, _ := parseDBTime(mStr)
		r.gmtCreate = ct
		r.gmtModified = mt
		r.sdlcStepID = nullInt64Ptr(stepID)
		r.agentVersionID = nullInt64Ptr(avID)
		if verNo.Valid {
			vn := int(verNo.Int64)
			r.agentVersionNo = &vn
		}
		r.snapshotID = nullInt64Ptr(snapID)
		r.snapshotSource = nullStrPtr(snapSrc)
		r.currentAgentVersion = isCur == 1
		r.agentName = nullStrPtr(aName)
		r.sdlcID = nullInt64Ptr(resolvedSdlcID)
		r.sdlcName = nullStrPtr(sName)
		out = append(out, r)
	}

	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].gmtCreate.Equal(out[j].gmtCreate) {
			return out[i].gmtCreate.After(out[j].gmtCreate)
		}
		return out[i].id > out[j].id
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

type runtimeEventRow struct {
	id               int64
	dispatchID       int64
	stepID           *int64
	stepKey          string
	stepOrder        *int
	stepName         string
	eventType        string
	eventTime        *time.Time
	gmtCreate        time.Time
	detailJSON       string
	errorStr         string
	fallbackStepName string
}

func (ev runtimeEventRow) effectiveTime() time.Time {
	if ev.eventTime != nil && !ev.eventTime.IsZero() {
		return *ev.eventTime
	}
	return ev.gmtCreate
}

type stepDef struct {
	identity  string
	id        *int64
	code      string
	stepOrder int
	name      string
}

func (e *Engine) aggregateStageDurations(ctx context.Context, tenantID int64, executions []stageExecutionRow, groupBy string) StageDurationVO {
	byVersion := groupBy == "agent_version"
	comparison := groupBy != "stage"
	now := time.Now().UTC()

	type currentStepMeta struct {
		sdlcID    int64
		stepOrder int
	}
	currentSteps := make(map[int64]currentStepMeta)
	flowIDSet := make(map[int64]bool)
	for _, ex := range executions {
		if ex.sdlcID != nil {
			flowIDSet[*ex.sdlcID] = true
		}
	}
	if len(flowIDSet) > 0 {
		args := []any{tenantID}
		for fid := range flowIDSet {
			args = append(args, fid)
		}
		sq := fmt.Sprintf(`SELECT step.id, step.sdlc_id, step.step_order FROM sdlc_step step JOIN sdlc flow ON flow.id = step.sdlc_id AND flow.tenant_id = step.tenant_id WHERE step.tenant_id = ? AND step.is_deleted = 0 AND flow.is_deleted = 0 AND step.sdlc_id IN (%s)`, inPlaceholders(len(flowIDSet)))
		if sRows, err := e.d.Store.Conn(ctx).QueryContext(ctx, sq, args...); err == nil {
			for sRows.Next() {
				var sid, fid int64
				var ord int
				if err := sRows.Scan(&sid, &fid, &ord); err == nil {
					currentSteps[sid] = currentStepMeta{sdlcID: fid, stepOrder: ord}
				}
			}
			_ = sRows.Close()
		}
	}

	var snapshotOrder []int64
	snapshots := make(map[int64]StageFlowSnapshotVO)
	if comparison {
		snapSet := make(map[int64]bool)
		var snapIDs []int64
		for _, ex := range executions {
			if ex.snapshotID != nil && !snapSet[*ex.snapshotID] {
				snapSet[*ex.snapshotID] = true
				snapIDs = append(snapIDs, *ex.snapshotID)
			}
		}
		if len(snapIDs) > 0 {
			args := []any{tenantID}
			for _, id := range snapIDs {
				args = append(args, id)
			}
			sq := fmt.Sprintf(`SELECT id, sdlc_id, content_hash, configuration_json, gmt_create FROM sdlc_execution_snapshot WHERE workspace_id = ? AND id IN (%s)`, inPlaceholders(len(snapIDs)))
			if sRows, err := e.d.Store.Conn(ctx).QueryContext(ctx, sq, args...); err == nil {
				for sRows.Next() {
					var id, fid int64
					var hash, cfgStr, cStr string
					if err := sRows.Scan(&id, &fid, &hash, &cfgStr, &cStr); err == nil {
						var cfg map[string]any
						_ = json.Unmarshal([]byte(cfgStr), &cfg)
						capAt := cStr
						if ct, ok := parseDBTime(cStr); ok {
							capAt = formatISOInstant(ct)
						}
						snapshotOrder = append(snapshotOrder, id)
						snapshots[id] = StageFlowSnapshotVO{
							ID:            id,
							SdlcID:        fid,
							ContentHash:   hash,
							CapturedAt:    capAt,
							Configuration: cfg,
						}
					}
				}
				_ = sRows.Close()
			}
		}
	}

	eventsByDisp := e.loadStageEvents(ctx, tenantID, executions)
	lastActByDisp := e.loadStageLastActivities(ctx, tenantID, executions)

	var stageOrder []string
	stagesMap := make(map[string]*StageDurationStageVO)
	samplesByStage := make(map[string][]StageDurationSampleVO)
	versionSamples := make([]StageDurationVersionSampleVO, 0)
	measured := 0
	withStages := 0
	notApplicable := 0
	recoverableCount := 0
	wiSet := make(map[int64]bool)
	var minDate, maxDate *LocalDate

	for _, ex := range executions {
		wiSet[ex.workitemID] = true
		d := localDateOfTime(ex.gmtCreate)
		if minDate == nil || d.Before(*minDate) {
			dc := d
			minDate = &dc
		}
		if maxDate == nil || d.After(*maxDate) {
			dc := d
			maxDate = &dc
		}
		if isExecutionRecoverable(ex) {
			recoverableCount++
		}

		var vSample *StageDurationVersionSampleVO
		if comparison {
			vs := StageDurationVersionSampleVO{
				DispatchID:          ex.id,
				WorkitemID:          ex.workitemID,
				Title:               ex.title,
				AgentName:           ex.agentName,
				AgentID:             ex.agentID,
				AgentVersionID:      ex.agentVersionID,
				AgentVersionNo:      ex.agentVersionNo,
				DispatchStatus:      ex.status,
				CurrentAgentVersion: ex.currentAgentVersion,
				CreatedAt:           formatISOInstant(ex.gmtCreate),
				Status:              ex.status,
				SdlcID:              ex.sdlcID,
				SdlcName:            ex.sdlcName,
				SnapshotID:          ex.snapshotID,
				SnapshotSource:      ex.snapshotSource,
				Stages:              make([]StageDurationStageSampleVO, 0),
			}
			versionSamples = append(versionSamples, vs)
			vSample = &versionSamples[len(versionSamples)-1]
		}

		if ex.sdlcID == nil {
			notApplicable++
			continue
		}

		normEvents, defs, recOrders := normalizeStageExecutionEvents(ex, eventsByDisp[ex.id])
		if la, ok := lastActByDisp[ex.id]; ok {
			normEvents = append(normEvents, la)
		}
		timings := buildDispatchStepTimings(ex, normEvents, defs, now)
		if len(defs) > 0 {
			withStages++
		}

		var snapPtr *StageFlowSnapshotVO
		var verifiedSnapID *int64
		if ex.snapshotID != nil {
			if sn, ok := snapshots[*ex.snapshotID]; ok {
				snCopy := sn
				snapPtr = &snCopy
				if sn.SdlcID == *ex.sdlcID {
					idCopy := sn.ID
					verifiedSnapID = &idCopy
				}
			}
		}

		hasMeasurement := false
		for idx, def := range defs {
			timing := timings[idx]
			stageIdentity := fmt.Sprintf("%d:%s", *ex.sdlcID, def.identity)
			key := stageIdentity
			if byVersion {
				avStr := "null"
				if ex.agentVersionID != nil {
					avStr = strconv.FormatInt(*ex.agentVersionID, 10)
				}
				key += fmt.Sprintf(":agent:%d:version:%s", ex.agentID, avStr)
			} else if groupBy == "sdlc_snapshot" {
				snapStr := "unknown"
				if verifiedSnapID != nil {
					snapStr = strconv.FormatInt(*verifiedSnapID, 10)
				}
				key += ":snapshot:" + snapStr
			}

			stg, exists := stagesMap[key]
			if !exists {
				isCurDef := false
				var curOrd *int
				if ord, ok := recOrders[def.identity]; ok {
					oc := ord
					curOrd = &oc
				}
				if def.id != nil {
					if cm, ok := currentSteps[*def.id]; ok && cm.sdlcID == *ex.sdlcID {
						isCurDef = true
						if groupBy == "stage" {
							oc := cm.stepOrder
							curOrd = &oc
						}
					}
				}
				stg = &StageDurationStageVO{
					Key:               key,
					SdlcID:            ex.sdlcID,
					SdlcName:          ex.sdlcName,
					StepID:            def.id,
					StepOrder:         curOrd,
					Name:              timing.Name,
					CurrentDefinition: isCurDef,
					Operations:        make([]StepTimingOperationVO, 0),
					Slowest:           make([]StageDurationSampleVO, 0),
				}
				if groupBy == "sdlc_snapshot" {
					stg.SnapshotID = verifiedSnapID
				}
				if byVersion {
					aidCopy := ex.agentID
					curVerCopy := ex.currentAgentVersion
					stg.AgentID = &aidCopy
					stg.AgentName = ex.agentName
					stg.AgentVersionID = ex.agentVersionID
					stg.AgentVersionNo = ex.agentVersionNo
					stg.CurrentAgentVersion = &curVerCopy
				}
				stageOrder = append(stageOrder, key)
				stagesMap[key] = stg
			}

			smp := StageDurationSampleVO{
				DispatchID:          ex.id,
				WorkitemID:          ex.workitemID,
				Title:               ex.title,
				AgentName:           ex.agentName,
				AgentID:             ex.agentID,
				AgentVersionID:      ex.agentVersionID,
				AgentVersionNo:      ex.agentVersionNo,
				DispatchStatus:      ex.status,
				CurrentAgentVersion: ex.currentAgentVersion,
				CreatedAt:           formatISOInstant(ex.gmtCreate),
				Status:              timing.Status,
				DurationMs:          timing.DurationMs,
				Timing:              timing,
			}
			samplesByStage[key] = append(samplesByStage[key], smp)

			if vSample != nil {
				var recOrdPtr *int
				if ord, ok := recOrders[def.identity]; ok {
					oc := ord
					recOrdPtr = &oc
				}
				vSample.Stages = append(vSample.Stages, StageDurationStageSampleVO{
					Key:        stageIdentity,
					StepID:     def.id,
					StepOrder:  recOrdPtr,
					Name:       timing.Name,
					Status:     timing.Status,
					DurationMs: timing.DurationMs,
					Timing:     timing,
				})
			}

			stg.SampleCount++
			switch timing.Status {
			case "reused":
				stg.ReusedCount++
			case "skipped":
				stg.SkippedCount++
			default:
				switch timing.Status {
				case "done":
					stg.CompletedCount++
				case "active":
					stg.ActiveCount++
				default:
					stg.IncompleteCount++
				}
				if timing.DurationMs == nil {
					stg.MissingDurationCount++
				}
			}

			if timing.DurationMs != nil {
				stg.TotalDurationMs += *timing.DurationMs
				stg.OtherWaitMs += timing.OtherWaitMs
				if timing.UnknownMs != nil {
					stg.UnknownMs += *timing.UnknownMs
				}
				if timing.AfterKnownWaitMs != nil {
					stg.AfterKnownWaitMs += *timing.AfterKnownWaitMs
				}
				stg.UnobservedTailMs += timing.UnobservedTailMs
				stg.ObservationDelayMs += timing.ObservationDelayMs
				stg.OmittedOperationGroups += timing.OmittedOperationGroups
				if timing.Instrumented {
					stg.InstrumentedSampleCount++
					prevExt := int64(0)
					if stg.ExternalWaitMs != nil {
						prevExt = *stg.ExternalWaitMs
					}
					if timing.ExternalWaitMs != nil {
						extSum := prevExt + *timing.ExternalWaitMs
						stg.ExternalWaitMs = &extSum
					} else {
						stg.ExternalWaitMs = &prevExt
					}
					if timing.ProcessingMs != nil {
						stg.ProcessingMs += *timing.ProcessingMs
					}
					if (timing.UnknownMs == nil || *timing.UnknownMs == 0) && timing.UnobservedTailMs == 0 {
						stg.CoveredSampleCount++
					}
				}
				hasMeasurement = true
			}
		}

		if hasMeasurement {
			measured++
		}
		if vSample != nil && hasMeasurement {
			var sumDur int64
			for _, ss := range vSample.Stages {
				if ss.DurationMs != nil {
					sumDur += *ss.DurationMs
				}
			}
			vSample.DurationMs = &sumDur
			vSample.Complete = isVersionSampleComplete(ex, vSample.Stages, snapPtr)
		}
	}

	var totalDurationMs int64
	missingDurTotal := 0
	stagesOut := make([]StageDurationStageVO, 0, len(stageOrder))
	for _, key := range stageOrder {
		stg := stagesMap[key]
		allSmp := samplesByStage[key]

		var compDurs []int64
		var afterWaits []int64
		for _, s := range allSmp {
			if s.Status == "done" && s.DurationMs != nil {
				compDurs = append(compDurs, *s.DurationMs)
			}
			if s.Status == "done" && s.Timing.AfterKnownWaitMs != nil {
				afterWaits = append(afterWaits, *s.Timing.AfterKnownWaitMs)
			}
		}
		sort.Slice(compDurs, func(i, j int) bool { return compDurs[i] < compDurs[j] })
		sort.Slice(afterWaits, func(i, j int) bool { return afterWaits[i] < afterWaits[j] })

		if len(compDurs) > 0 {
			var sum int64
			for _, v := range compDurs {
				sum += v
			}
			avg := int64(math.Round(float64(sum) / float64(len(compDurs))))
			stg.AverageDurationMs = &avg
			med := percentileMedian(compDurs)
			stg.MedianDurationMs = &med
			p90 := percentile90(compDurs)
			stg.P90DurationMs = &p90
			if len(afterWaits) == len(compDurs) {
				awMed := percentileMedian(afterWaits)
				awP90 := percentile90(afterWaits)
				stg.AfterKnownWaitMedianMs = &awMed
				stg.AfterKnownWaitP90Ms = &awP90
			}
		}

		opMap := make(map[string]*StepTimingOperationVO)
		for _, s := range allSmp {
			for _, op := range s.Timing.Operations {
				ok := op.Target + "/" + op.Operation + "/" + op.Kind
				cur, exists := opMap[ok]
				if !exists {
					cur = &StepTimingOperationVO{Target: op.Target, Operation: op.Operation, Kind: op.Kind}
					opMap[ok] = cur
				}
				cur.Count += op.Count
				cur.DurationMs += op.DurationMs
			}
		}
		opKeys := make([]string, 0, len(opMap))
		for k := range opMap {
			opKeys = append(opKeys, k)
		}
		sort.Strings(opKeys)
		for _, k := range opKeys {
			stg.Operations = append(stg.Operations, *opMap[k])
		}

		slowCopy := make([]StageDurationSampleVO, len(allSmp))
		copy(slowCopy, allSmp)
		sort.SliceStable(slowCopy, func(i, j int) bool {
			di, dj := slowCopy[i].DurationMs, slowCopy[j].DurationMs
			if di == nil && dj != nil {
				return false
			}
			if di != nil && dj == nil {
				return true
			}
			if di != nil && dj != nil && *di != *dj {
				return *di > *dj
			}
			return slowCopy[i].DispatchID < slowCopy[j].DispatchID
		})
		if len(slowCopy) > 10 {
			slowCopy = slowCopy[:10]
		}
		stg.Slowest = slowCopy

		totalDurationMs += stg.TotalDurationMs
		missingDurTotal += stg.MissingDurationCount
		stagesOut = append(stagesOut, *stg)
	}

	sort.SliceStable(stagesOut, func(i, j int) bool {
		if stagesOut[i].TotalDurationMs != stagesOut[j].TotalDurationMs {
			return stagesOut[i].TotalDurationMs > stagesOut[j].TotalDurationMs
		}
		return stagesOut[i].Key < stagesOut[j].Key
	})

	flowSnapshotsOut := make([]StageFlowSnapshotVO, 0, len(snapshotOrder))
	for _, sid := range snapshotOrder {
		flowSnapshotsOut = append(flowSnapshotsOut, snapshots[sid])
	}

	startStr, endStr := "", ""
	if minDate != nil {
		startStr = minDate.String()
	}
	if maxDate != nil {
		endStr = maxDate.String()
	}

	return StageDurationVO{
		StartDate:                   startStr,
		EndDate:                     endStr,
		Timezone:                    "Asia/Shanghai",
		CalculatedAt:                formatISOInstant(now),
		ExecutionCount:              len(executions),
		WorkitemCount:               int64(len(wiSet)),
		MeasuredExecutionCount:      measured,
		StageExecutionCount:         withStages,
		NoStageExecutionCount:       len(executions) - withStages - notApplicable,
		NotApplicableExecutionCount: notApplicable,
		MissingDurationCount:        missingDurTotal,
		TotalDurationMs:             totalDurationMs,
		Stages:                      stagesOut,
		VersionSamples:              versionSamples,
		FlowSnapshots:               flowSnapshotsOut,
		RecoverableSnapshotCount:    recoverableCount,
	}
}

func percentileMedian(sorted []int64) int64 {
	n := len(sorted)
	if n%2 == 1 {
		return sorted[n/2]
	}
	return int64(math.Round(float64(sorted[n/2-1]+sorted[n/2]) / 2.0))
}

func percentile90(sorted []int64) int64 {
	idx := int(math.Ceil(float64(len(sorted))*0.90)) - 1
	if idx < 0 {
		idx = 0
	}
	return sorted[idx]
}

func isVersionSampleComplete(ex stageExecutionRow, stages []StageDurationStageSampleVO, snap *StageFlowSnapshotVO) bool {
	if ex.status != "SUCCEEDED" || snap == nil || ex.sdlcID == nil || *ex.sdlcID != snap.SdlcID || len(stages) == 0 {
		return false
	}
	for _, s := range stages {
		if s.Status != "done" && s.Status != "reused" && s.Status != "skipped" {
			return false
		}
		if s.Status == "done" && s.DurationMs == nil {
			return false
		}
	}
	stepsRaw, ok := snap.Configuration["steps"].([]any)
	if !ok {
		return false
	}
	for _, item := range stepsRaw {
		stepMap, ok := item.(map[string]any)
		if !ok {
			return false
		}
		if req, ok := stepMap["required"].(bool); ok && !req {
			continue
		}
		expID := strings.TrimSpace(anyToString(stepMap["id"]))
		if expID == "" {
			return false
		}
		found := false
		for _, s := range stages {
			if (s.StepID != nil && strconv.FormatInt(*s.StepID, 10) == expID) || s.Key == fmt.Sprintf("%d:key:%s", *ex.sdlcID, expID) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func (e *Engine) loadStageEvents(ctx context.Context, tenantID int64, executions []stageExecutionRow) map[int64][]runtimeEventRow {
	res := make(map[int64][]runtimeEventRow)
	if len(executions) == 0 {
		return res
	}
	for offset := 0; offset < len(executions); offset += 100 {
		end := offset + 100
		if end > len(executions) {
			end = len(executions)
		}
		batch := executions[offset:end]
		args := make([]any, 0, len(batch)+1)
		args = append(args, tenantID)
		for _, ex := range batch {
			args = append(args, ex.id)
		}
		q := fmt.Sprintf(
			`SELECT e.id, e.dispatch_id, e.step_id, COALESCE(e.step_key, ''), e.step_order, COALESCE(e.step_name, ''),
			        e.event_type, e.event_time, e.gmt_create, COALESCE(e.detail_json, ''), COALESCE(e.error, ''), COALESCE(s.name, '')
			 FROM dispatch_runtime_event e
			 LEFT JOIN sdlc_step s ON s.id = e.step_id AND s.tenant_id = e.tenant_id
			 WHERE e.tenant_id = ? AND e.dispatch_id IN (%s)
			 ORDER BY e.dispatch_id ASC, e.id ASC`,
			inPlaceholders(len(batch)),
		)
		rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var ev runtimeEventRow
			var stepID, stepOrd sql.NullInt64
			var evTimeStr sql.NullString
			var gmtStr string
			if err := rows.Scan(
				&ev.id, &ev.dispatchID, &stepID, &ev.stepKey, &stepOrd, &ev.stepName,
				&ev.eventType, &evTimeStr, &gmtStr, &ev.detailJSON, &ev.errorStr, &ev.fallbackStepName,
			); err != nil {
				continue
			}
			if !stageQueryEventTypes[ev.eventType] {
				continue
			}
			if ev.eventType != "step.timing" && ev.eventType != "step.started" {
				ev.detailJSON = ""
			}
			ev.stepID = nullInt64Ptr(stepID)
			if stepOrd.Valid {
				so := int(stepOrd.Int64)
				ev.stepOrder = &so
			}
			if et, ok := parseDBTime(evTimeStr); ok {
				ev.eventTime = &et
			}
			if gt, ok := parseDBTime(gmtStr); ok {
				ev.gmtCreate = gt
			}
			res[ev.dispatchID] = append(res[ev.dispatchID], ev)
		}
		_ = rows.Close()
	}
	return res
}

func (e *Engine) loadStageLastActivities(ctx context.Context, tenantID int64, executions []stageExecutionRow) map[int64]runtimeEventRow {
	res := make(map[int64]runtimeEventRow)
	var closedExecs []stageExecutionRow
	for _, ex := range executions {
		if !dispatchRunningStatuses[ex.status] {
			closedExecs = append(closedExecs, ex)
		}
	}
	if len(closedExecs) == 0 {
		return res
	}
	for offset := 0; offset < len(closedExecs); offset += 100 {
		end := offset + 100
		if end > len(closedExecs) {
			end = len(closedExecs)
		}
		batch := closedExecs[offset:end]
		args := make([]any, 0, len(batch)+1)
		args = append(args, tenantID)
		for _, ex := range batch {
			args = append(args, ex.id)
		}
		q := fmt.Sprintf(`SELECT dispatch_id, event_type, event_time, gmt_create FROM dispatch_runtime_event WHERE tenant_id = ? AND dispatch_id IN (%s)`, inPlaceholders(len(batch)))
		rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
		if err != nil {
			continue
		}
		maxTimeByDisp := make(map[int64]time.Time)
		for rows.Next() {
			var did int64
			var evType, gmtStr string
			var evTimeStr sql.NullString
			if err := rows.Scan(&did, &evType, &evTimeStr, &gmtStr); err != nil {
				continue
			}
			if !activityEventTypes[evType] {
				continue
			}
			var t time.Time
			if et, ok := parseDBTime(evTimeStr); ok {
				t = et
			} else if gt, ok := parseDBTime(gmtStr); ok {
				t = gt
			} else {
				continue
			}
			if cur, exists := maxTimeByDisp[did]; !exists || t.After(cur) {
				maxTimeByDisp[did] = t
			}
		}
		_ = rows.Close()
		for did, mt := range maxTimeByDisp {
			mtCopy := mt
			res[did] = runtimeEventRow{
				dispatchID: did,
				eventType:  "runtime.last_activity",
				eventTime:  &mtCopy,
				gmtCreate:  mtCopy,
			}
		}
	}
	return res
}

func eventIdentity(ev runtimeEventRow) string {
	if ev.stepID != nil {
		return fmt.Sprintf("id:%d", *ev.stepID)
	}
	if strings.TrimSpace(ev.stepKey) != "" {
		return "key:" + strings.TrimSpace(ev.stepKey)
	}
	if ev.stepOrder != nil {
		return fmt.Sprintf("order:%d", *ev.stepOrder)
	}
	if strings.TrimSpace(ev.stepName) != "" {
		return "name:" + strings.TrimSpace(ev.stepName)
	}
	return ""
}

func normalizeStageExecutionEvents(ex stageExecutionRow, ownEvents []runtimeEventRow) ([]runtimeEventRow, []stepDef, map[string]int) {
	aliases := make(map[string]map[string]bool)
	addAlias := func(alias, target string) {
		if aliases[alias] == nil {
			aliases[alias] = make(map[string]bool)
		}
		aliases[alias][target] = true
	}
	for _, ev := range ownEvents {
		key := eventIdentity(ev)
		if key == "" {
			continue
		}
		if ev.stepID != nil && strings.TrimSpace(ev.stepKey) != "" {
			addAlias("key:"+strings.TrimSpace(ev.stepKey), key)
		}
		if (ev.stepID != nil || strings.TrimSpace(ev.stepKey) != "") && ev.stepOrder != nil {
			addAlias(fmt.Sprintf("order:%d", *ev.stepOrder), key)
		}
	}

	var defOrder []string
	defMap := make(map[string]*stepDef)
	recOrders := make(map[string]int)
	normalized := make([]runtimeEventRow, 0, len(ownEvents))

	for _, ev := range ownEvents {
		ident := eventIdentity(ev)
		if ident == "" {
			normalized = append(normalized, ev)
			continue
		}
		if cands := aliases[ident]; len(cands) == 1 {
			for single := range cands {
				ident = single
			}
		}
		def, exists := defMap[ident]
		if !exists {
			def = &stepDef{
				identity:  ident,
				id:        ev.stepID,
				stepOrder: len(defOrder) + 1,
			}
			defOrder = append(defOrder, ident)
			defMap[ident] = def
		}
		if ev.stepID != nil {
			def.id = ev.stepID
		}
		if strings.TrimSpace(ev.stepName) != "" {
			def.name = ev.stepName
		} else if def.name == "" {
			def.name = ev.fallbackStepName
		}
		if ev.stepOrder != nil {
			recOrders[ident] = *ev.stepOrder
		}
		soCopy := def.stepOrder
		cp := ev
		cp.dispatchID = ex.id
		cp.stepID = nil
		cp.stepKey = ""
		cp.stepOrder = &soCopy
		normalized = append(normalized, cp)
	}

	defs := make([]stepDef, len(defOrder))
	for i, idStr := range defOrder {
		defs[i] = *defMap[idStr]
	}
	return normalized, defs, recOrders
}

type stepDurationState struct {
	total     int64
	otherWait int64
	openStart *time.Time
	stoppedAt *time.Time
	attempt   *int
	paused    bool
}

func (sd *stepDurationState) resume(t time.Time) {
	if sd.stoppedAt == nil {
		return
	}
	wait := positiveMillis(*sd.stoppedAt, t)
	sd.total += wait
	sd.otherWait += wait
	tCopy := t
	sd.openStart = &tCopy
	sd.stoppedAt = nil
}

func (sd *stepDurationState) accept(evType string, t time.Time) {
	if timelineStopEvents[evType] {
		sd.paused = (sd.openStart != nil || sd.paused) && (evType == "dispatch.paused" || evType == "session.interrupted")
		if sd.openStart != nil {
			sd.total += positiveMillis(*sd.openStart, t)
			sd.openStart = nil
			tCopy := t
			sd.stoppedAt = &tCopy
		}
	} else if timelineResumeEvents[evType] {
		sd.resume(t)
	} else {
		if sd.openStart != nil {
			sd.total += positiveMillis(*sd.openStart, t)
		}
		sd.openStart = nil
		sd.stoppedAt = nil
	}
}

func positiveMillis(from, to time.Time) int64 {
	if from.IsZero() || to.IsZero() {
		return 0
	}
	d := to.Sub(from).Milliseconds()
	if d > 0 {
		return d
	}
	return 0
}

func isTimingBoundary(t string) bool {
	return t == "step.started" || t == "dispatch.executor_failover" || timelineTerminalEvents[t] || timelineStopEvents[t] || timelineResumeEvents[t]
}

func buildDispatchStepTimings(ex stageExecutionRow, events []runtimeEventRow, steps []stepDef, now time.Time) []StepTimingVO {
	running := dispatchRunningStatuses[ex.status]

	observedEnd := now
	hasObservedEnd := running
	if !running {
		var maxObs time.Time
		for _, ev := range events {
			if activityEventTypes[ev.eventType] {
				t := ev.effectiveTime()
				if !t.IsZero() && (maxObs.IsZero() || t.After(maxObs)) {
					maxObs = t
				}
			}
		}
		if !maxObs.IsZero() {
			if maxObs.After(now) {
				observedEnd = now
			} else {
				observedEnd = maxObs
			}
			hasObservedEnd = true
		}
	}

	stepsByOrder := make(map[int]stepDef, len(steps))
	orderByID := make(map[int64]int)
	orderByName := make(map[string]int)
	for _, s := range steps {
		stepsByOrder[s.stepOrder] = s
		if s.id != nil {
			orderByID[*s.id] = s.stepOrder
		}
		if strings.TrimSpace(s.name) != "" {
			orderByName[strings.TrimSpace(s.name)] = s.stepOrder
		}
	}
	resolveOrd := func(ev runtimeEventRow) (int, bool) {
		if ev.stepOrder != nil {
			if _, ok := stepsByOrder[*ev.stepOrder]; ok {
				return *ev.stepOrder, true
			}
		}
		if ev.stepID != nil {
			if o, ok := orderByID[*ev.stepID]; ok {
				return o, true
			}
		}
		if strings.TrimSpace(ev.stepName) != "" {
			if o, ok := orderByName[strings.TrimSpace(ev.stepName)]; ok {
				return o, true
			}
		}
		return 0, false
	}

	lastByOrd := make(map[int]runtimeEventRow)
	stateByOrd := make(map[int]runtimeEventRow)
	durByOrd := make(map[int]*stepDurationState)
	var boundaries []runtimeEventRow
	hasLatest := false
	latestOrder := 0
	var latestID int64 = math.MinInt64

	for _, ev := range events {
		if ev.eventType == "step.timing" || ev.eventType == "operation.timing" {
			continue
		}
		if isTimingBoundary(ev.eventType) {
			boundaries = append(boundaries, ev)
		}
		if ev.eventType == "dispatch.executor_failover" {
			lastByOrd = make(map[int]runtimeEventRow)
			stateByOrd = make(map[int]runtimeEventRow)
			hasLatest = false
			latestOrder = 0
			latestID = math.MinInt64
			continue
		}
		ord, ok := resolveOrd(ev)
		if !ok {
			continue
		}
		lastByOrd[ord] = ev
		isFail := strings.TrimSpace(ev.errorStr) != "" || ev.eventType == "step.failed" || ev.eventType == "dispatch.failed"
		if strings.HasPrefix(ev.eventType, "step.") || ev.eventType == "completion_requested" || ev.eventType == "dispatch.completed" || isFail {
			stateByOrd[ord] = ev
		}
		if !hasLatest || ev.id >= latestID {
			hasLatest = true
			latestID = ev.id
			latestOrder = ord
		}
	}

	sort.SliceStable(boundaries, func(i, j int) bool {
		if boundaries[i].id != boundaries[j].id {
			return boundaries[i].id < boundaries[j].id
		}
		return boundaries[i].effectiveTime().Before(boundaries[j].effectiveTime())
	})
	for _, ev := range boundaries {
		ord, hasOrd := resolveOrd(ev)
		t := ev.effectiveTime()
		if ev.eventType == "step.started" {
			if !hasOrd {
				continue
			}
			for other, st := range durByOrd {
				if other != ord {
					st.stoppedAt = nil
				}
			}
			st, exists := durByOrd[ord]
			if !exists {
				st = &stepDurationState{}
				durByOrd[ord] = st
			}
			if st.openStart == nil {
				att := parseStepAttempt(ev.detailJSON)
				sameAtt := (att == nil && st.attempt == nil) || (att != nil && st.attempt != nil && *att == *st.attempt && *att > 0)
				if st.paused && sameAtt {
					st.resume(t)
				}
				st.attempt = att
				tCopy := t
				st.openStart = &tCopy
				st.stoppedAt = nil
			}
		} else if strings.HasPrefix(ev.eventType, "dispatch.") || (strings.HasPrefix(ev.eventType, "session.") && !hasOrd) {
			for _, st := range durByOrd {
				st.accept(ev.eventType, t)
			}
		} else if hasOrd {
			if st, ok := durByOrd[ord]; ok {
				st.accept(ev.eventType, t)
			}
		}
	}

	openSteps := make(map[int]bool)
	for ord, st := range durByOrd {
		if st.openStart != nil {
			openSteps[ord] = true
			if hasObservedEnd {
				st.total += positiveMillis(*st.openStart, observedEnd)
			}
		}
	}

	summariesByOrd := indexStepTimingSummaries(events, steps)

	out := make([]StepTimingVO, len(steps))
	for i, step := range steps {
		vo := StepTimingVO{
			StepID:     step.id,
			Name:       step.name,
			Operations: make([]StepTimingOperationVO, 0),
		}
		if st, ok := durByOrd[step.stepOrder]; ok {
			totCopy := st.total
			vo.DurationMs = &totCopy
			vo.OtherWaitMs = st.otherWait
			unk := totCopy - st.otherWait
			if unk < 0 {
				unk = 0
			}
			unkCopy := unk
			akwCopy := unk
			vo.UnknownMs = &unkCopy
			vo.AfterKnownWaitMs = &akwCopy
		}
		if !running && openSteps[step.stepOrder] && hasObservedEnd && !ex.gmtModified.IsZero() {
			endBound := ex.gmtModified
			if now.Before(endBound) {
				endBound = now
			}
			vo.UnobservedTailMs = positiveMillis(observedEnd, endBound)
		}

		applyStepTimingSummaries(&vo, summariesByOrd[step.stepOrder])

		var status string
		if hasLatest {
			if se, ok := stateByOrd[step.stepOrder]; ok {
				isFail := strings.TrimSpace(se.errorStr) != "" || se.eventType == "step.failed" || se.eventType == "dispatch.failed"
				if se.eventType == "step.completed" || se.eventType == "step.reused" || se.eventType == "dispatch.completed" {
					status = "done"
				} else if se.eventType == "step.stale" {
					status = "pending"
				} else if isFail {
					status = "failed"
				}
			}
			if status == "" {
				if step.stepOrder == latestOrder {
					status = "active"
				} else {
					status = "pending"
				}
			}
		}
		if lastEv, ok := lastByOrd[step.stepOrder]; ok {
			if strings.TrimSpace(lastEv.stepName) != "" {
				vo.Name = lastEv.stepName
			}
			if lastEv.eventType == "step.reused" {
				status = "reused"
			} else if lastEv.eventType == "step.skipped" {
				status = "skipped"
			}
		}
		if status == "active" && !running {
			switch ex.status {
			case "PAUSED":
				status = "paused"
			case "CANCELED":
				status = "cancelled"
			case "FAILED", "TIMEOUT":
				status = "failed"
			default:
				status = "interrupted"
			}
		}
		if status == "" {
			status = "pending"
		}
		vo.Status = status
		out[i] = vo
	}
	return out
}

func parseStepAttempt(detailJSON string) *int {
	if strings.TrimSpace(detailJSON) == "" {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(detailJSON), &m); err != nil {
		neg := -1
		return &neg
	}
	raw, exists := m["stepAttempt"]
	if !exists || raw == nil {
		return nil
	}
	if f, ok := raw.(float64); ok {
		v := int(f)
		return &v
	}
	return nil
}

type parsedTimingSegment struct {
	segmentID              string
	complete               bool
	elapsedMs              int64
	externalWaitMs         int64
	otherWaitMs            int64
	unknownMs              int64
	processingMs           int64
	observationDelayMs     int64
	omittedOperationGroups int
	operations             []any
}

func indexStepTimingSummaries(events []runtimeEventRow, steps []stepDef) map[int][]parsedTimingSegment {
	validOrders := make(map[int]bool, len(steps))
	for _, s := range steps {
		validOrders[s.stepOrder] = true
	}
	byOrd := make(map[int]map[string]parsedTimingSegment)
	byOrdKeys := make(map[int][]string)

	for _, ev := range events {
		if ev.eventType != "step.timing" || ev.stepOrder == nil || !validOrders[*ev.stepOrder] || strings.TrimSpace(ev.detailJSON) == "" {
			continue
		}
		seg, ok := parseValidTimingSegment(ev.detailJSON)
		if !ok {
			continue
		}
		ord := *ev.stepOrder
		if byOrd[ord] == nil {
			byOrd[ord] = make(map[string]parsedTimingSegment)
		}
		prev, exists := byOrd[ord][seg.segmentID]
		if !exists {
			byOrdKeys[ord] = append(byOrdKeys[ord], seg.segmentID)
			byOrd[ord][seg.segmentID] = seg
		} else if seg.elapsedMs > prev.elapsedMs || (seg.elapsedMs == prev.elapsedMs && seg.complete) {
			byOrd[ord][seg.segmentID] = seg
		}
	}

	out := make(map[int][]parsedTimingSegment)
	for ord, keys := range byOrdKeys {
		for _, k := range keys {
			out[ord] = append(out[ord], byOrd[ord][k])
		}
	}
	return out
}

func parseValidTimingSegment(detailJSON string) (parsedTimingSegment, bool) {
	dec := json.NewDecoder(strings.NewReader(detailJSON))
	dec.UseNumber()
	var root map[string]any
	if err := dec.Decode(&root); err != nil {
		return parsedTimingSegment{}, false
	}
	tMap, ok := root["timing"].(map[string]any)
	if !ok {
		return parsedTimingSegment{}, false
	}
	ver, ok := jsonNonNegInt64(tMap["version"])
	if !ok || ver != 1 {
		return parsedTimingSegment{}, false
	}
	segID, _ := tMap["segmentId"].(string)
	if strings.TrimSpace(segID) == "" || len(segID) > 512 {
		return parsedTimingSegment{}, false
	}
	el, ok1 := jsonNonNegInt64(tMap["elapsedMs"])
	ext, ok2 := jsonNonNegInt64(tMap["externalWaitMs"])
	unk, ok3 := jsonNonNegInt64(tMap["unknownMs"])
	proc, ok4 := jsonNonNegInt64(tMap["processingMs"])
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return parsedTimingSegment{}, false
	}
	oth := int64(0)
	if rawOth, exists := tMap["otherWaitMs"]; exists {
		var okO bool
		oth, okO = jsonNonNegInt64(rawOth)
		if !okO {
			return parsedTimingSegment{}, false
		}
	}
	delay := int64(0)
	if rawDel, exists := tMap["observationDelayMs"]; exists {
		var okD bool
		delay, okD = jsonNonNegInt64(rawDel)
		if !okD {
			return parsedTimingSegment{}, false
		}
	}
	omitted := int64(0)
	if rawOm, exists := tMap["omittedOperationGroups"]; exists {
		var okOm bool
		omitted, okOm = jsonNonNegInt64(rawOm)
		if !okOm || omitted > math.MaxInt32 {
			return parsedTimingSegment{}, false
		}
	}
	if ext+oth+unk+proc != el || delay > proc {
		return parsedTimingSegment{}, false
	}
	comp, _ := tMap["complete"].(bool)
	ops, _ := tMap["operations"].([]any)
	return parsedTimingSegment{
		segmentID:              segID,
		complete:               comp,
		elapsedMs:              el,
		externalWaitMs:         ext,
		otherWaitMs:            oth,
		unknownMs:              unk,
		processingMs:           proc,
		observationDelayMs:     delay,
		omittedOperationGroups: int(omitted),
		operations:             ops,
	}, true
}

func jsonNonNegInt64(v any) (int64, bool) {
	num, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	n, err := num.Int64()
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func applyStepTimingSummaries(timing *StepTimingVO, segs []parsedTimingSegment) {
	if timing.DurationMs == nil || len(segs) == 0 {
		return
	}
	remaining := *timing.DurationMs - timing.OtherWaitMs
	if remaining < 0 {
		remaining = 0
	}
	unallocated := remaining
	summariesFit := true
	for _, s := range segs {
		if s.elapsedMs > unallocated {
			summariesFit = false
			break
		}
		unallocated -= s.elapsedMs
	}

	omitted := 0
	accepted := false
	var opOrder []string
	opsMap := make(map[string]*StepTimingOperationVO)
	var external, other, processing, delay int64

	for _, s := range segs {
		omitted += s.omittedOperationGroups
		if !summariesFit {
			omitted += len(s.operations)
			continue
		}
		accepted = true
		external += s.externalWaitMs
		other += s.otherWaitMs
		processing += s.processingMs
		remaining -= (s.externalWaitMs + s.otherWaitMs + s.processingMs)
		delay += s.observationDelayMs

		if len(s.operations) > maxTimingOpGroups {
			omitted += len(s.operations) - maxTimingOpGroups
		}
		lim := len(s.operations)
		if lim > maxTimingOpGroups {
			lim = maxTimingOpGroups
		}
		for i := 0; i < lim; i++ {
			gMap, ok := s.operations[i].(map[string]any)
			if !ok {
				omitted++
				continue
			}
			tgt, _ := gMap["target"].(string)
			op, _ := gMap["operation"].(string)
			knd, _ := gMap["kind"].(string)
			cnt, okC := jsonNonNegInt64(gMap["count"])
			dur, okD := jsonNonNegInt64(gMap["durationMs"])
			if !okC || !okD || !operationLabelRe.MatchString(tgt) || !operationLabelRe.MatchString(op) || !operationLabelRe.MatchString(knd) {
				omitted++
				continue
			}
			key := tgt + "/" + op + "/" + knd
			cur, exists := opsMap[key]
			if !exists {
				if len(opsMap) == maxTimingOpGroups {
					omitted++
					continue
				}
				cur = &StepTimingOperationVO{Target: tgt, Operation: op, Kind: knd}
				opOrder = append(opOrder, key)
				opsMap[key] = cur
			}
			cur.Count += cnt
			cur.DurationMs += dur
		}
	}
	timing.OmittedOperationGroups = omitted
	if !accepted {
		return
	}
	timing.Instrumented = true
	timing.ExternalWaitMs = &external
	timing.OtherWaitMs += other
	timing.ProcessingMs = &processing
	remCopy := remaining
	akwCopy := processing + remaining
	timing.UnknownMs = &remCopy
	timing.AfterKnownWaitMs = &akwCopy
	timing.ObservationDelayMs = delay
	opsOut := make([]StepTimingOperationVO, len(opOrder))
	for i, k := range opOrder {
		opsOut[i] = *opsMap[k]
	}
	timing.Operations = opsOut
}

func (e *Engine) loadFirstEventTimes(ctx context.Context, tenantID int64, pending []stageExecutionRow) map[int64]*time.Time {
	res := make(map[int64]*time.Time)
	if len(pending) == 0 {
		return res
	}
	args := make([]any, 0, len(pending)+1)
	args = append(args, tenantID)
	for _, ex := range pending {
		args = append(args, ex.id)
	}
	q := fmt.Sprintf(`SELECT dispatch_id, event_time, gmt_create FROM dispatch_runtime_event WHERE tenant_id = ? AND dispatch_id IN (%s)`, inPlaceholders(len(pending)))
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return res
	}
	defer rows.Close()
	for rows.Next() {
		var did int64
		var evStr sql.NullString
		var gmtStr string
		if err := rows.Scan(&did, &evStr, &gmtStr); err != nil {
			continue
		}
		gt, okG := parseDBTime(gmtStr)
		if !okG {
			continue
		}
		chosen := gt
		if et, okE := parseDBTime(evStr); okE && et.Before(gt) {
			chosen = et
		}
		if cur, exists := res[did]; !exists || chosen.Before(*cur) {
			cCopy := chosen
			res[did] = &cCopy
		}
	}
	return res
}

func (e *Engine) recoverOneExecutionSnapshot(ctx context.Context, ex stageExecutionRow, firstEventAt *time.Time) (bool, error) {
	expectedSuffix := fmt.Sprintf("/%d/%d/%d.zip", ex.tenantID, ex.workitemID, ex.id)
	if strings.TrimSpace(ex.packageOssRef) == "" || !strings.HasSuffix(ex.packageOssRef, expectedSuffix) || firstEventAt == nil {
		return e.markRecoveredBinding(ctx, ex, nil, nil, "UNVERIFIED")
	}
	workflowHash := e.lookupFrozenWorkflowHash(ctx, ex, *firstEventAt)
	if workflowHash == "" {
		return e.markRecoveredBinding(ctx, ex, nil, nil, "UNVERIFIED")
	}
	if e.d.Storage == nil {
		return e.markRecoveredBinding(ctx, ex, nil, nil, "UNAVAILABLE")
	}
	archiveBytes, err := e.d.Storage.Get(ex.packageOssRef)
	if err != nil || len(archiveBytes) == 0 || len(archiveBytes) > snapshotMaxArchiveBytes {
		return e.markRecoveredBinding(ctx, ex, nil, nil, "UNAVAILABLE")
	}
	sdlcID, contentHash, canonicalJSON, ok := parseAndVerifySnapshotArchive(ex, *firstEventAt, archiveBytes, workflowHash)
	if !ok {
		return e.markRecoveredBinding(ctx, ex, nil, nil, "UNVERIFIED")
	}
	snapID, err := e.saveSdlcExecutionSnapshot(ctx, ex.tenantID, sdlcID, contentHash, canonicalJSON)
	if err != nil {
		return false, err
	}
	sum := sha256.Sum256(archiveBytes)
	pkgSha := hex.EncodeToString(sum[:])
	return e.markRecoveredBinding(ctx, ex, &snapID, &pkgSha, "RECOVERED_FROZEN")
}

func (e *Engine) lookupFrozenWorkflowHash(ctx context.Context, ex stageExecutionRow, firstEventAt time.Time) string {
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT snapshot_sha256, gmt_create FROM dispatch_workflow_snapshot WHERE tenant_id = ? AND dispatch_id = ? AND workitem_id = ?`,
		ex.tenantID, ex.id, ex.workitemID,
	)
	if err != nil {
		return ""
	}
	defer rows.Close()
	for rows.Next() {
		var hash, cStr string
		if err := rows.Scan(&hash, &cStr); err == nil {
			if ct, ok := parseDBTime(cStr); ok && !ct.After(firstEventAt) {
				return hash
			}
		}
	}
	return ""
}

func parseAndVerifySnapshotArchive(ex stageExecutionRow, firstEventAt time.Time, archiveBytes []byte, workflowHash string) (int64, string, string, bool) {
	zr, err := zip.NewReader(bytes.NewReader(archiveBytes), int64(len(archiveBytes)))
	if err != nil || len(zr.File) > 10000 {
		return 0, "", "", false
	}
	entries := make(map[string][]byte)
	for _, zf := range zr.File {
		if zf.Name != "manifest.json" && zf.Name != "sdlc.json" {
			continue
		}
		if _, dup := entries[zf.Name]; dup {
			return 0, "", "", false
		}
		rc, err := zf.Open()
		if err != nil {
			return 0, "", "", false
		}
		data, err := io.ReadAll(io.LimitReader(rc, snapshotMaxEntryBytes+1))
		_ = rc.Close()
		if err != nil || len(data) > snapshotMaxEntryBytes {
			return 0, "", "", false
		}
		entries[zf.Name] = data
	}
	manifestRaw, okM := entries["manifest.json"]
	sdlcRaw, okS := entries["sdlc.json"]
	if !okM || !okS {
		return 0, "", "", false
	}
	var manifest, sdlc map[string]any
	if json.Unmarshal(manifestRaw, &manifest) != nil || json.Unmarshal(sdlcRaw, &sdlc) != nil {
		return 0, "", "", false
	}
	if mTid, ok := anyToInt64(manifest["tenantId"]); !ok || mTid != ex.tenantID {
		return 0, "", "", false
	}
	if mDid, ok := anyToInt64(manifest["dispatchId"]); !ok || mDid != ex.id {
		return 0, "", "", false
	}
	if mWid, ok := anyToInt64(manifest["workitemId"]); !ok || mWid != ex.workitemID {
		return 0, "", "", false
	}
	if mAid, ok := anyToInt64(manifest["agentId"]); !ok || mAid != ex.agentID {
		return 0, "", "", false
	}
	if !matchOptionalManifestID(manifest["sdlcStepId"], ex.sdlcStepID) || !matchOptionalManifestID(manifest["agentVersionId"], ex.agentVersionID) {
		return 0, "", "", false
	}
	if ex.sdlcStepID != nil && anyToString(sdlc["currentStepId"]) != strconv.FormatInt(*ex.sdlcStepID, 10) {
		return 0, "", "", false
	}
	createdAtStr, _ := manifest["createdAt"].(string)
	createdAt, okC := parseDBTimeString(createdAtStr)
	if !okC || createdAt.Before(ex.gmtCreate.Add(-time.Second)) || createdAt.After(firstEventAt.Add(time.Second)) {
		return 0, "", "", false
	}
	sdlcSha := sha256.Sum256(sdlcRaw)
	sdlcShaHex := hex.EncodeToString(sdlcSha[:])
	digests, _ := manifest["fileDigests"].(map[string]any)
	if workflowHash == "" || anyToString(manifest["workflowSnapshotSha256"]) != workflowHash || sdlcShaHex != workflowHash || digests == nil || anyToString(digests["sdlc.json"]) != "sha256:"+workflowHash {
		return 0, "", "", false
	}
	flowID, okF := anyToInt64(sdlc["sdlcId"])
	if !okF || flowID <= 0 {
		return 0, "", "", false
	}
	stepsList, okSt := sdlc["steps"].([]any)
	if !okSt || len(stepsList) == 0 {
		return 0, "", "", false
	}
	seenIDs := make(map[string]bool)
	for _, rawSt := range stepsList {
		sm, ok := rawSt.(map[string]any)
		if !ok {
			return 0, "", "", false
		}
		sid, ok := sm["id"].(string)
		if !ok || strings.TrimSpace(sid) == "" || seenIDs[sid] {
			return 0, "", "", false
		}
		seenIDs[sid] = true
	}

	stable := make(map[string]any, len(sdlc))
	for k, v := range sdlc {
		if k == "currentStepId" || k == "stageTimingEnabled" || k == "sdlcId" || k == "id" {
			continue
		}
		stable[k] = v
	}
	canonBytes, err := json.Marshal(stable)
	if err != nil {
		return 0, "", "", false
	}
	cSha := sha256.Sum256(canonBytes)
	return flowID, hex.EncodeToString(cSha[:]), string(canonBytes), true
}

func matchOptionalManifestID(raw any, expected *int64) bool {
	if raw == nil || raw == "" {
		return expected == nil
	}
	v, ok := anyToInt64(raw)
	if !ok || expected == nil {
		return false
	}
	return v == *expected
}

func (e *Engine) saveSdlcExecutionSnapshot(ctx context.Context, wsID, sdlcID int64, contentHash, configJSON string) (int64, error) {
	if e.d.Store.Dialect == db.DialectSQLite {
		_, err := e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO sdlc_execution_snapshot (workspace_id, sdlc_id, content_hash, configuration_json, gmt_create)
			 VALUES (?, ?, ?, ?, ?)
			 ON CONFLICT(workspace_id, sdlc_id, content_hash) DO NOTHING`,
			wsID, sdlcID, contentHash, configJSON, nowMillisStr(),
		)
		if err != nil {
			return 0, err
		}
	} else {
		_, err := e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO sdlc_execution_snapshot (workspace_id, sdlc_id, content_hash, configuration_json)
			 VALUES (?, ?, ?, ?)
			 ON DUPLICATE KEY UPDATE id = id`,
			wsID, sdlcID, contentHash, configJSON,
		)
		if err != nil {
			return 0, err
		}
	}
	var id int64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM sdlc_execution_snapshot WHERE workspace_id = ? AND sdlc_id = ? AND content_hash = ?`,
		wsID, sdlcID, contentHash,
	).Scan(&id)
	return id, err
}

func (e *Engine) markRecoveredBinding(ctx context.Context, ex stageExecutionRow, snapID *int64, pkgSha *string, source string) (bool, error) {
	if e.d.Store.Dialect == db.DialectSQLite {
		_, err := e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO dispatch_sdlc_snapshot (workspace_id, dispatch_id, snapshot_id, package_sha256, source, gmt_create)
			 VALUES (?, ?, ?, ?, ?, ?)
			 ON CONFLICT(workspace_id, dispatch_id) DO UPDATE SET
			  snapshot_id = CASE WHEN dispatch_sdlc_snapshot.source IN ('UNAVAILABLE','UNVERIFIED','RECOVERED') THEN excluded.snapshot_id ELSE dispatch_sdlc_snapshot.snapshot_id END,
			  package_sha256 = CASE WHEN dispatch_sdlc_snapshot.source IN ('UNAVAILABLE','UNVERIFIED','RECOVERED') THEN excluded.package_sha256 ELSE dispatch_sdlc_snapshot.package_sha256 END,
			  source = CASE WHEN dispatch_sdlc_snapshot.source IN ('UNAVAILABLE','UNVERIFIED','RECOVERED') THEN excluded.source ELSE dispatch_sdlc_snapshot.source END`,
			ex.tenantID, ex.id, snapID, pkgSha, source, nowMillisStr(),
		)
		if err != nil {
			return false, err
		}
	} else {
		_, err := e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO dispatch_sdlc_snapshot (workspace_id, dispatch_id, snapshot_id, package_sha256, source)
			 VALUES (?, ?, ?, ?, ?)
			 ON DUPLICATE KEY UPDATE
			  snapshot_id = CASE WHEN source IN ('UNAVAILABLE','UNVERIFIED','RECOVERED') THEN VALUES(snapshot_id) ELSE snapshot_id END,
			  package_sha256 = CASE WHEN source IN ('UNAVAILABLE','UNVERIFIED','RECOVERED') THEN VALUES(package_sha256) ELSE package_sha256 END,
			  source = CASE WHEN source IN ('UNAVAILABLE','UNVERIFIED','RECOVERED') THEN VALUES(source) ELSE source END`,
			ex.tenantID, ex.id, snapID, pkgSha, source,
		)
		if err != nil {
			return false, err
		}
	}
	var cnt int
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM dispatch_sdlc_snapshot WHERE workspace_id = ? AND dispatch_id = ? AND snapshot_id IS NOT NULL AND source IN ('CAPTURED','RECOVERED_FROZEN')`,
		ex.tenantID, ex.id,
	).Scan(&cnt)
	return cnt > 0, nil
}

// --- DeliveryAnalyticsController (/api/insights/delivery-analysis) ---

type DeliveryAnalyticsResponseVO struct {
	Status    string                     `json:"status"`
	Report    *DeliveryAnalyticsReportVO `json:"report"`
	ErrorCode *string                    `json:"errorCode"`
}

type DeliveryAnalyticsReportVO struct {
	Days               int                         `json:"days"`
	Start              string                      `json:"start"`
	End                string                      `json:"end"`
	Summary            DeliveryAnalyticsMetricsVO  `json:"summary"`
	Weeks              []DeliveryAnalyticsBucketVO `json:"weeks"`
	UnclosedSessions   int                         `json:"unclosedSessions"`
	UnclassifiedEvents int64                       `json:"unclassifiedEvents"`
}

type DeliveryAnalyticsBucketVO struct {
	Start        string                     `json:"start"`
	End          string                     `json:"end"`
	Partial      bool                       `json:"partial"`
	DisplayStart string                     `json:"displayStart"`
	DisplayEnd   string                     `json:"displayEnd"`
	Metrics      DeliveryAnalyticsMetricsVO `json:"metrics"`
}

type DeliveryAnalyticsMetricsVO struct {
	Delivered              int64            `json:"delivered"`
	Human                  *float64         `json:"human"`
	HumanTotal             int64            `json:"humanTotal"`
	HumanStartedDeliveries int64            `json:"humanStartedDeliveries"`
	Autonomous             int64            `json:"autonomous"`
	AutonomousRequirements int64            `json:"autonomousRequirements"`
	Duration               *float64         `json:"duration"`
	DurationSamples        int64            `json:"durationSamples"`
	DurationMissing        int64            `json:"durationMissing"`
	Resolution             *float64         `json:"resolution"`
	ResolutionEligible     int64            `json:"resolutionEligible"`
	ResolutionSolved       int64            `json:"resolutionSolved"`
	ResolutionObserving    int64            `json:"resolutionObserving"`
	Night                  int64            `json:"night"`
	Holiday                int64            `json:"holiday"`
	Workhours              float64          `json:"workhours"`
	Offhours               float64          `json:"offhours"`
	Regularhours           float64          `json:"regularhours"`
	Skill                  int64            `json:"skill"`
	Versions               int64            `json:"versions"`
	VersionTypes           map[string]int64 `json:"versionTypes"`
}

type deliveryAnalyticsState struct {
	expires time.Time
	reports map[int]DeliveryAnalyticsReportVO
	errCode *string
}

var (
	mainlandHolidays2026 = buildDateRangeSet([]string{
		"2026-01-01/2026-01-03", "2026-02-15/2026-02-23",
		"2026-04-04/2026-04-06", "2026-05-01/2026-05-05",
		"2026-06-19/2026-06-21", "2026-09-25/2026-09-27",
		"2026-10-01/2026-10-07",
	})
	mainlandWorking2026 = map[string]bool{
		"2026-01-04": true, "2026-02-14": true, "2026-02-28": true,
		"2026-05-09": true, "2026-09-20": true, "2026-10-10": true,
	}
)

func buildDateRangeSet(ranges []string) map[string]bool {
	set := make(map[string]bool)
	for _, r := range ranges {
		parts := strings.Split(r, "/")
		if len(parts) != 2 {
			continue
		}
		s, ok1 := parseLocalDate(parts[0])
		e, ok2 := parseLocalDate(parts[1])
		if !ok1 || !ok2 {
			continue
		}
		for d := s; !d.After(e); d = d.AddDate(0, 0, 1) {
			set[d.String()] = true
		}
	}
	return set
}

func isMainlandNonWorking(d LocalDate) bool {
	ds := d.String()
	if d.Year == 2026 {
		if mainlandWorking2026[ds] {
			return false
		}
		if mainlandHolidays2026[ds] {
			return true
		}
	}
	wd := d.Weekday()
	return wd == time.Saturday || wd == time.Sunday
}

func (e *Engine) handleDeliveryAnalyticsGet(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看洞察")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	days := 90
	if rawDays := strings.TrimSpace(r.URL.Query().Get("days")); rawDays != "" {
		parsed, err := strconv.Atoi(rawDays)
		if err != nil || (parsed != 30 && parsed != 60 && parsed != 90) {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		days = parsed
	}

	wsID := p.CurrentWorkspaceID
	nowWall := time.Now()
	e.analyticsMu.Lock()
	st, exists := e.analyticsCache[wsID]
	if exists && nowWall.Before(st.expires) {
		e.analyticsMu.Unlock()
		if st.errCode != nil {
			result.WriteOK(w, DeliveryAnalyticsResponseVO{Status: "ERROR", Report: nil, ErrorCode: st.errCode})
			return
		}
		rep := st.reports[days]
		result.WriteOK(w, DeliveryAnalyticsResponseVO{Status: "READY", Report: &rep, ErrorCode: nil})
		return
	}
	e.analyticsMu.Unlock()

	reports, buildErr := e.buildAllDeliveryAnalyticsReports(r.Context(), wsID)
	e.analyticsMu.Lock()
	if buildErr != nil {
		code := "BUILD_FAILED"
		e.analyticsCache[wsID] = &deliveryAnalyticsState{
			expires: nowWall.Add(60 * time.Second),
			errCode: &code,
		}
		e.analyticsMu.Unlock()
		result.WriteOK(w, DeliveryAnalyticsResponseVO{Status: "ERROR", Report: nil, ErrorCode: &code})
		return
	}
	e.analyticsCache[wsID] = &deliveryAnalyticsState{
		expires: nowWall.Add(5 * time.Minute),
		reports: reports,
	}
	e.analyticsMu.Unlock()

	rep := reports[days]
	result.WriteOK(w, DeliveryAnalyticsResponseVO{Status: "READY", Report: &rep, ErrorCode: nil})
}

type daEvent struct {
	id         int64
	workitemID int64
	evType     string
	actor      string
	fromCat    string
	toCat      string
	source     string
	at         time.Time
}

type daDispatch struct {
	id         int64
	workitemID int64
	at         time.Time
}

type daEdge struct {
	id         int64
	dispatchID int64
	workitemID int64
	evType     string
	at         time.Time
	session    string
}

type daWait struct {
	dispatchID int64
	start      time.Time
	end        time.Time
}

type daEntry struct {
	workitemID int64
	at         time.Time
}

type daSkill struct {
	skillType string
	deleted   bool
	version   int
	created   time.Time
	modified  time.Time
}

type daRound struct {
	workitemID      int64
	start           *time.Time
	end             time.Time
	humanHandoffs   int64
	formallyStarted bool
}

type daSpan struct {
	workitemID int64
	start      time.Time
	end        time.Time
}

func formatLocalDateTimeShanghai(t time.Time) string {
	return t.In(shanghaiLoc).Format("2006-01-02T15:04:05")
}

func (e *Engine) buildAllDeliveryAnalyticsReports(ctx context.Context, tenantID int64) (map[int]DeliveryAnalyticsReportVO, error) {
	now := time.Now().In(shanghaiLoc)
	start90 := localDateOfTime(now).AddDate(0, 0, -89).StartOfDay()

	type nodeMeta struct {
		templateID int64
		code       string
		name       string
		category   string
	}
	var statusNodes []nodeMeta
	if nRows, err := e.d.Store.Conn(ctx).QueryContext(ctx, `SELECT template_id, code, name, category FROM status_node WHERE tenant_id = ?`, tenantID); err == nil {
		for nRows.Next() {
			var nm nodeMeta
			if err := nRows.Scan(&nm.templateID, &nm.code, &nm.name, &nm.category); err == nil {
				statusNodes = append(statusNodes, nm)
			}
		}
		_ = nRows.Close()
	}
	resolveStatusCat := func(tplID int64, val string) string {
		if val == "" {
			return ""
		}
		for _, nm := range statusNodes {
			if nm.templateID == tplID && nm.code == val {
				return nm.category
			}
		}
		for _, nm := range statusNodes {
			if nm.templateID == tplID && nm.name == val {
				return nm.category
			}
		}
		return ""
	}

	evRows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT e.id, e.workitem_id, e.event_type, COALESCE(e.actor_type, ''), COALESCE(e.from_val, ''), COALESCE(e.to_val, ''), COALESCE(e.detail_json, ''), e.gmt_create, COALESCE(w.template_id, 0)
		 FROM workitem_event e
		 JOIN workitem w ON w.id = e.workitem_id AND w.tenant_id = e.tenant_id
		 WHERE e.tenant_id = ?`,
		tenantID,
	)
	if err != nil {
		return nil, err
	}
	var allWorkEvents []daEvent
	var entries []daEntry
	firstEntryByWI := make(map[int64]time.Time)

	for evRows.Next() {
		var id, wid, tplID int64
		var evType, actor, fromVal, toVal, detailStr, gmtStr string
		if err := evRows.Scan(&id, &wid, &evType, &actor, &fromVal, &toVal, &detailStr, &gmtStr, &tplID); err != nil {
			continue
		}
		at, ok := parseDBTime(gmtStr)
		if !ok || !at.Before(now) {
			continue
		}
		atLocal := at.In(shanghaiLoc)
		if evType == "CREATE" || evType == "AONE_IMPORT" || evType == "EXTERNAL_IMPORT" {
			if cur, exists := firstEntryByWI[wid]; !exists || atLocal.Before(cur) {
				firstEntryByWI[wid] = atLocal
			}
		}
		if evType != "ASSIGN" && evType != "STATUS_CHANGE" {
			continue
		}
		var detailMap map[string]any
		if strings.TrimSpace(detailStr) != "" {
			_ = json.Unmarshal([]byte(detailStr), &detailMap)
		}
		src, _ := detailMap["source"].(string)
		var fromCat, toCat string
		if evType == "ASSIGN" {
			fromCat, _ = detailMap["fromType"].(string)
			toCat, _ = detailMap["toType"].(string)
		} else {
			fromCat = resolveStatusCat(tplID, fromVal)
			toCat = resolveStatusCat(tplID, toVal)
		}
		allWorkEvents = append(allWorkEvents, daEvent{
			id: id, workitemID: wid, evType: evType, actor: actor,
			fromCat: fromCat, toCat: toCat, source: src, at: atLocal,
		})
	}
	_ = evRows.Close()

	for wid, firstAt := range firstEntryByWI {
		if !firstAt.Before(start90) && firstAt.Before(now) {
			entries = append(entries, daEntry{workitemID: wid, at: firstAt})
		}
	}

	doneRecentWIs := make(map[int64]bool)
	var historyEvents []daEvent
	for _, ev := range allWorkEvents {
		if ev.evType == "STATUS_CHANGE" && !ev.at.Before(start90) && ev.source != "MIGRATION" {
			if ev.toCat == "DONE" && ev.fromCat != "DONE" {
				doneRecentWIs[ev.workitemID] = true
			}
			if ev.toCat == "" {
				historyEvents = append(historyEvents, ev)
			}
		}
	}
	for _, ev := range allWorkEvents {
		if doneRecentWIs[ev.workitemID] {
			historyEvents = append(historyEvents, ev)
		}
	}

	platformAgents := make(map[int64]bool)
	if aRows, err := e.d.Store.Conn(ctx).QueryContext(ctx, `SELECT id FROM agent WHERE tenant_id = ? AND kind = 'PLATFORM'`, tenantID); err == nil {
		for aRows.Next() {
			var aid int64
			if err := aRows.Scan(&aid); err == nil {
				platformAgents[aid] = true
			}
		}
		_ = aRows.Close()
	}

	dispatchesMap := make(map[int64]daDispatch)
	var activeDispIDs []int64
	if dRows, err := e.d.Store.Conn(ctx).QueryContext(ctx,
		`SELECT id, workitem_id, agent_id, COALESCE(resume_mode, ''), gmt_create, gmt_modified
		 FROM dispatch WHERE tenant_id = ? AND source_type = 'WORKITEM'`, tenantID,
	); err == nil {
		for dRows.Next() {
			var did, wid, aid int64
			var rm, cStr, mStr string
			if err := dRows.Scan(&did, &wid, &aid, &rm, &cStr, &mStr); err != nil {
				continue
			}
			if rm == "COMMENT_INTERACTION" || rm == "SIDE_INTERACTION" || rm == "CANONICAL_INTERACTION" || platformAgents[aid] {
				continue
			}
			ct, okC := parseDBTime(cStr)
			if !okC || !ct.Before(now) {
				continue
			}
			ctLocal := ct.In(shanghaiLoc)
			mt, okM := parseDBTime(mStr)
			if doneRecentWIs[wid] {
				dispatchesMap[did] = daDispatch{id: did, workitemID: wid, at: ctLocal}
			}
			if okM && !mt.In(shanghaiLoc).Before(start90) {
				dispatchesMap[did] = daDispatch{id: did, workitemID: wid, at: ctLocal}
				activeDispIDs = append(activeDispIDs, did)
			}
		}
		_ = dRows.Close()
	}

	var edges []daEdge
	var waits []daWait
	if len(activeDispIDs) > 0 {
		args := []any{tenantID}
		for _, did := range activeDispIDs {
			args = append(args, did)
		}
		eq := fmt.Sprintf(`SELECT id, dispatch_id, workitem_id, event_type, event_time, gmt_create, COALESCE(detail_json, '') FROM dispatch_runtime_event WHERE tenant_id = ? AND dispatch_id IN (%s)`, inPlaceholders(len(activeDispIDs)))
		if eRows, err := e.d.Store.Conn(ctx).QueryContext(ctx, eq, args...); err == nil {
			for eRows.Next() {
				var id, did, wid int64
				var evType, gmtStr, detStr string
				var evStr sql.NullString
				if err := eRows.Scan(&id, &did, &wid, &evType, &evStr, &gmtStr, &detStr); err != nil {
					continue
				}
				if !isAnalyticsEdgeType(evType) {
					continue
				}
				gt, okG := parseDBTime(gmtStr)
				if !okG || !gt.Before(now) {
					continue
				}
				at := gt
				if et, okE := parseDBTime(evStr); okE {
					at = et
				}
				sess := ""
				if strings.TrimSpace(detStr) != "" {
					var dm map[string]any
					if json.Unmarshal([]byte(detStr), &dm) == nil {
						sess, _ = dm["sessionId"].(string)
					}
				}
				edges = append(edges, daEdge{id: id, dispatchID: did, workitemID: wid, evType: evType, at: at.In(shanghaiLoc), session: sess})
			}
			_ = eRows.Close()
		}

		wq := fmt.Sprintf(`SELECT dispatch_id, gmt_create, gmt_modified, status, expires_at FROM dispatch_request WHERE tenant_id = ? AND dispatch_id IN (%s) AND kind IN ('INPUT', 'APPROVAL')`, inPlaceholders(len(activeDispIDs)))
		if wRows, err := e.d.Store.Conn(ctx).QueryContext(ctx, wq, args...); err == nil {
			for wRows.Next() {
				var did int64
				var cStr, mStr, st string
				var expStr sql.NullString
				if err := wRows.Scan(&did, &cStr, &mStr, &st, &expStr); err != nil {
					continue
				}
				ct, okC := parseDBTime(cStr)
				if !okC || !ct.Before(now) {
					continue
				}
				endAt := now
				if st != "PENDING" {
					if mt, okM := parseDBTime(mStr); okM {
						endAt = mt.In(shanghaiLoc)
					}
				}
				if st == "EXPIRED" {
					if et, okE := parseDBTime(expStr); okE && et.In(shanghaiLoc).Before(endAt) {
						endAt = et.In(shanghaiLoc)
					}
				}
				waits = append(waits, daWait{dispatchID: did, start: ct.In(shanghaiLoc), end: endAt})
			}
			_ = wRows.Close()
		}
	}

	var skills []daSkill
	if sRows, err := e.d.Store.Conn(ctx).QueryContext(ctx, `SELECT type, is_deleted, version, gmt_create, gmt_modified FROM skill WHERE tenant_id = ?`, tenantID); err == nil {
		for sRows.Next() {
			var st, cStr, mStr string
			var isDel, ver int
			if err := sRows.Scan(&st, &isDel, &ver, &cStr, &mStr); err == nil {
				ct, okC := parseDBTime(cStr)
				mt, okM := parseDBTime(mStr)
				if okC && ct.Before(now) {
					if !okM {
						mt = ct
					}
					skills = append(skills, daSkill{
						skillType: st, deleted: isDel != 0, version: ver,
						created: ct.In(shanghaiLoc), modified: mt.In(shanghaiLoc),
					})
				}
			}
		}
		_ = sRows.Close()
	}

	dispatches := make([]daDispatch, 0, len(dispatchesMap))
	for _, d := range dispatchesMap {
		dispatches = append(dispatches, d)
	}

	out := make(map[int]DeliveryAnalyticsReportVO, 3)
	for _, days := range []int{30, 60, 90} {
		out[days] = calculateDeliveryAnalyticsReport(historyEvents, dispatches, edges, waits, entries, skills, now, days)
	}
	return out, nil
}

func isAnalyticsEdgeType(t string) bool {
	switch t {
	case "agent.started", "session.started", "session.resumed", "session.forked",
		"session.completed", "session.failed", "session.interrupted", "session.cancelled",
		"dispatch.completed", "dispatch.failed", "dispatch.cancelled", "turn.started":
		return true
	default:
		return false
	}
}

func calculateDeliveryAnalyticsReport(
	events []daEvent,
	dispatches []daDispatch,
	edges []daEdge,
	waits []daWait,
	entries []daEntry,
	skills []daSkill,
	now time.Time,
	days int,
) DeliveryAnalyticsReportVO {
	start := localDateOfTime(now).AddDate(0, 0, -(days - 1)).StartOfDay()
	allRounds := computeAnalyticsRounds(events, dispatches)
	var completed []daRound
	for _, r := range allRounds {
		if insideWindow(r.end, start, now) {
			completed = append(completed, r)
		}
	}
	spans, activityEdges, unclosed := computeAnalyticsRuntime(edges, waits, now)

	var buckets []DeliveryAnalyticsBucketVO
	for end := now; end.After(start); {
		anchorDate := localDateOfTime(end.Add(-time.Second))
		weekStart := anchorDate.PreviousOrSameMonday().StartOfDay()
		left := weekStart
		if left.Before(start) {
			left = start
		}
		partial := !left.Equal(weekStart) || !end.Equal(weekStart.AddDate(0, 0, 7))
		buckets = append(buckets, DeliveryAnalyticsBucketVO{
			Start:        formatLocalDateTimeShanghai(left),
			End:          formatLocalDateTimeShanghai(end),
			Partial:      partial,
			DisplayStart: localDateOfTime(left).String(),
			DisplayEnd:   anchorDate.String(),
			Metrics:      computeAnalyticsMetrics(allRounds, completed, spans, activityEdges, entries, skills, left, end, now, false),
		})
		end = left
	}
	for i, j := 0, len(buckets)-1; i < j; i, j = i+1, j-1 {
		buckets[i], buckets[j] = buckets[j], buckets[i]
	}

	unclassifiedSet := make(map[int64]bool)
	for _, ev := range events {
		if ev.evType == "STATUS_CHANGE" && ev.toCat == "" && ev.source != "MIGRATION" {
			unclassifiedSet[ev.id] = true
		}
	}

	return DeliveryAnalyticsReportVO{
		Days:               days,
		Start:              formatLocalDateTimeShanghai(start),
		End:                formatLocalDateTimeShanghai(now),
		Summary:            computeAnalyticsMetrics(allRounds, completed, spans, activityEdges, entries, skills, start, now, now, true),
		Weeks:              buckets,
		UnclosedSessions:   unclosed,
		UnclassifiedEvents: int64(len(unclassifiedSet)),
	}
}

func computeAnalyticsRounds(events []daEvent, dispatches []daDispatch) []daRound {
	byWork := make(map[int64][]daEvent)
	for _, e := range events {
		byWork[e.workitemID] = append(byWork[e.workitemID], e)
	}
	for _, d := range dispatches {
		byWork[d.workitemID] = append(byWork[d.workitemID], daEvent{
			id: -d.id, workitemID: d.workitemID, evType: "START", actor: "SYSTEM", at: d.at,
		})
	}
	var out []daRound
	for _, evs := range byWork {
		sort.SliceStable(evs, func(i, j int) bool {
			if !evs[i].at.Equal(evs[j].at) {
				return evs[i].at.Before(evs[j].at)
			}
			return evs[i].id < evs[j].id
		})
		var start *time.Time
		var handoffs int64
		formallyStarted := false
		seen := make(map[int64]bool)
		for _, e := range evs {
			if seen[e.id] {
				continue
			}
			seen[e.id] = true
			if e.evType == "STATUS_CHANGE" && e.source == "MIGRATION" {
				continue
			}
			if e.evType == "STATUS_CHANGE" && e.toCat == "DONE" && e.fromCat != "DONE" {
				hh := handoffs - 1
				if hh < 0 {
					hh = 0
				}
				out = append(out, daRound{
					workitemID: e.workitemID, start: start, end: e.at,
					humanHandoffs: hh, formallyStarted: formallyStarted,
				})
				start = nil
				handoffs = 0
				formallyStarted = false
				continue
			}
			if e.evType == "START" {
				formallyStarted = true
			}
			began := e.evType == "START" || (e.evType == "ASSIGN" && e.toCat == "AGENT") || (e.evType == "STATUS_CHANGE" && e.toCat == "IN_PROGRESS")
			if start == nil && began {
				atCopy := e.at
				start = &atCopy
			}
			if e.evType == "ASSIGN" && e.actor == "AGENT" && e.fromCat == "AGENT" && e.toCat == "HUMAN" {
				handoffs++
			}
		}
	}
	return out
}

func mergeAnalyticsSpans(input []daSpan) []daSpan {
	var valid []daSpan
	for _, s := range input {
		if s.end.After(s.start) {
			valid = append(valid, s)
		}
	}
	sort.SliceStable(valid, func(i, j int) bool { return valid[i].start.Before(valid[j].start) })
	var out []daSpan
	for _, s := range valid {
		if len(out) == 0 || out[len(out)-1].end.Before(s.start) {
			out = append(out, s)
			continue
		}
		prev := out[len(out)-1]
		end := prev.end
		if s.end.After(end) {
			end = s.end
		}
		out[len(out)-1] = daSpan{workitemID: s.workitemID, start: prev.start, end: end}
	}
	return out
}

func computeAnalyticsRuntime(edges []daEdge, waits []daWait, now time.Time) ([]daSpan, []daEdge, int) {
	startsSet := map[string]bool{"agent.started": true, "session.started": true, "session.resumed": true, "session.forked": true}
	endsSet := map[string]bool{"session.completed": true, "session.failed": true, "session.interrupted": true, "session.cancelled": true, "dispatch.completed": true, "dispatch.failed": true, "dispatch.cancelled": true}

	byDisp := make(map[int64][]daEdge)
	for _, e := range edges {
		if !e.at.IsZero() && e.at.Before(now) {
			byDisp[e.dispatchID] = append(byDisp[e.dispatchID], e)
		}
	}
	waitsByDisp := make(map[int64][]daSpan)
	for _, w := range waits {
		waitsByDisp[w.dispatchID] = append(waitsByDisp[w.dispatchID], daSpan{start: w.start, end: w.end})
	}
	for did, list := range waitsByDisp {
		waitsByDisp[did] = mergeAnalyticsSpans(list)
	}

	var spans []daSpan
	var activity []daEdge
	unclosed := 0
	for did, list := range byDisp {
		sort.SliceStable(list, func(i, j int) bool {
			if !list[i].at.Equal(list[j].at) {
				return list[i].at.Before(list[j].at)
			}
			return list[i].id < list[j].id
		})
		sessionEv := false
		for _, e := range list {
			if strings.HasPrefix(e.evType, "session.") && startsSet[e.evType] {
				sessionEv = true
				break
			}
		}
		active := make(map[string]time.Time)
		seen := make(map[int64]bool)
		var closed []daSpan
		for _, e := range list {
			if seen[e.id] {
				continue
			}
			seen[e.id] = true
			if startsSet[e.evType] || e.evType == "turn.started" {
				activity = append(activity, e)
			}
			if e.evType == "agent.started" && sessionEv {
				continue
			}
			sess := strings.TrimSpace(e.session)
			if sess == "" {
				sess = "legacy"
			}
			if startsSet[e.evType] {
				if _, exists := active[sess]; !exists {
					active[sess] = e.at
				}
			}
			if endsSet[e.evType] {
				if strings.HasPrefix(e.evType, "dispatch.") {
					for _, st := range active {
						closed = append(closed, daSpan{workitemID: e.workitemID, start: st, end: e.at})
					}
					active = make(map[string]time.Time)
				} else if st, exists := active[sess]; exists {
					delete(active, sess)
					closed = append(closed, daSpan{workitemID: e.workitemID, start: st, end: e.at})
				}
			}
		}
		unclosed += len(active)
		merged := mergeAnalyticsSpans(closed)
		waiting := waitsByDisp[did]
		cursor := 0
		for _, sp := range merged {
			left := sp.start
			for cursor < len(waiting) && !waiting[cursor].end.After(left) {
				cursor++
			}
			j := cursor
			for j < len(waiting) && waiting[j].start.Before(sp.end) {
				wt := waiting[j]
				if wt.start.After(left) {
					spans = append(spans, daSpan{workitemID: sp.workitemID, start: left, end: wt.start})
				}
				if wt.end.After(left) {
					left = wt.end
				}
				if !left.Before(sp.end) {
					break
				}
				j++
			}
			cursor = j
			if left.Before(sp.end) {
				spans = append(spans, daSpan{workitemID: sp.workitemID, start: left, end: sp.end})
			}
		}
	}
	return spans, activity, unclosed
}

func insideWindow(t, a, b time.Time) bool {
	return !t.Before(a) && t.Before(b)
}

func computeAnalyticsMetrics(
	allRounds, cohort []daRound,
	spans []daSpan,
	activity []daEdge,
	entries []daEntry,
	skills []daSkill,
	a, b, now time.Time,
	isSummary bool,
) DeliveryAnalyticsMetricsVO {
	var done, durCohort []daRound
	for _, r := range cohort {
		if insideWindow(r.end, a, b) {
			done = append(done, r)
		}
		if r.start != nil && insideWindow(*r.start, a, b) {
			durCohort = append(durCohort, r)
		}
	}
	started := durCohort
	if isSummary {
		started = done
	}
	var humanSum int64
	for _, r := range started {
		humanSum += r.humanHandoffs
	}

	completions := make(map[int64][]time.Time)
	for _, r := range allRounds {
		completions[r.workitemID] = append(completions[r.workitemID], r.end)
	}
	var eligible, solved, observing int64
	for _, ent := range entries {
		if !insideWindow(ent.at, a, b) {
			continue
		}
		due := ent.at.AddDate(0, 0, 7)
		if due.After(now) {
			observing++
			continue
		}
		eligible++
		for _, compTime := range completions[ent.workitemID] {
			if !compTime.Before(ent.at) && !compTime.After(due) {
				solved++
				break
			}
		}
	}

	nightSet := make(map[int64]bool)
	holidaySet := make(map[int64]bool)
	for _, e := range activity {
		if insideWindow(e.at, a, b) {
			hr := e.at.In(shanghaiLoc).Hour()
			if hr < 9 || hr >= 21 {
				nightSet[e.workitemID] = true
			}
			if isMainlandNonWorking(localDateOfTime(e.at)) {
				holidaySet[e.workitemID] = true
			}
		}
	}

	var totalSecs, offSecs float64
	for _, sp := range spans {
		left := sp.start
		if a.After(left) {
			left = a
		}
		right := sp.end
		if b.Before(right) {
			right = b
		}
		for left.Before(right) {
			day := localDateOfTime(left)
			mid := day.StartOfDay()
			nextMid := day.AddDate(0, 0, 1).StartOfDay()
			stop := right
			if nextMid.Before(stop) {
				stop = nextMid
			}
			elapsed := float64(stop.Sub(left).Milliseconds()) / 1000.0
			totalSecs += elapsed
			if isMainlandNonWorking(day) {
				holidaySet[sp.workitemID] = true
				offSecs += elapsed
			} else {
				nineAM := mid.Add(9 * time.Hour)
				ninePM := mid.Add(21 * time.Hour)
				l := left
				if nineAM.After(l) {
					l = nineAM
				}
				r := stop
				if ninePM.Before(r) {
					r = ninePM
				}
				regSecs := 0.0
				if r.After(l) {
					regSecs = float64(r.Sub(l).Milliseconds()) / 1000.0
				}
				offSecs += elapsed - regSecs
			}
			if left.Before(mid.Add(9*time.Hour)) || stop.After(mid.Add(21*time.Hour)) {
				nightSet[sp.workitemID] = true
			}
			left = stop
		}
	}

	var stock, totalVersions int64
	versionTypes := make(map[string]int64)
	for _, sk := range skills {
		if sk.created.Before(b) && (!sk.deleted || !sk.modified.Before(b)) {
			stock++
		}
		vCnt := int64(sk.version) + 1
		if sk.deleted {
			vCnt--
		}
		if vCnt < 1 {
			vCnt = 1
		}
		versionTypes[sk.skillType] += vCnt
		totalVersions += vCnt
	}

	var humanAvg *float64
	if len(started) > 0 {
		hv := float64(humanSum) / float64(len(started))
		humanAvg = &hv
	}
	var autonomous int64
	autoReqSet := make(map[int64]bool)
	for _, r := range done {
		if r.humanHandoffs == 0 && r.formallyStarted {
			autonomous++
			autoReqSet[r.workitemID] = true
		}
	}

	var durAvg *float64
	if len(durCohort) > 0 {
		var sumHours float64
		for _, r := range durCohort {
			sumHours += float64(r.end.Sub(*r.start).Milliseconds()) / 3600000.0
		}
		dv := sumHours / float64(len(durCohort))
		durAvg = &dv
	}
	var durMissing int64
	if isSummary {
		for _, r := range done {
			if r.start == nil {
				durMissing++
			}
		}
	} else {
		durMissing = int64(len(started) - len(durCohort))
	}

	var resRate *float64
	if eligible > 0 {
		rv := 100.0 * float64(solved) / float64(eligible)
		resRate = &rv
	}

	return DeliveryAnalyticsMetricsVO{
		Delivered:              int64(len(done)),
		Human:                  humanAvg,
		HumanTotal:             humanSum,
		HumanStartedDeliveries: int64(len(started)),
		Autonomous:             autonomous,
		AutonomousRequirements: int64(len(autoReqSet)),
		Duration:               durAvg,
		DurationSamples:        int64(len(durCohort)),
		DurationMissing:        durMissing,
		Resolution:             resRate,
		ResolutionEligible:     eligible,
		ResolutionSolved:       solved,
		ResolutionObserving:    observing,
		Night:                  int64(len(nightSet)),
		Holiday:                int64(len(holidaySet)),
		Workhours:              totalSecs / 3600.0,
		Offhours:               offSecs / 3600.0,
		Regularhours:           (totalSecs - offSecs) / 3600.0,
		Skill:                  stock,
		Versions:               totalVersions,
		VersionTypes:           versionTypes,
	}
}
