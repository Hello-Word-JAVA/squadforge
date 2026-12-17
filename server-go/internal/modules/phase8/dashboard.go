package phase8

import (
	"context"
	"database/sql"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const dashboardFeedLimit = 10

var reworkIdempKeyRe = regexp.MustCompile(`^(?:WORKITEM:)?[0-9]+:[0-9]+:[0-9]+$`)

type creditSourceMeta struct {
	source string
	key    string
	name   string
}

var dashboardCreditSourceMetas = []creditSourceMeta{
	{source: "DISPATCH", key: "WORKITEM_EXECUTION", name: "工单执行"},
	{source: "WORKITEM_CLARIFICATION", key: "REQUIREMENT_CLARIFY", name: "需求澄清"},
	{source: "PLATFORM_ASSISTANT", key: "CHIEF_OF_STAFF", name: "平台管家（Chief Of Staff）"},
	{source: "IM", key: "IM", name: "IM（钉钉 / 飞书）"},
	{source: "OTHER_CONVERSATION", key: "OTHER_CONVERSATION", name: "其他对话（记忆整理、流程优化分析等）"},
}

type RealtimeDashboardVO struct {
	Kpi             KpiVO             `json:"kpi"`
	CostComposition CostCompositionVO `json:"costComposition"`
	Inventory       InventoryVO       `json:"inventory"`
	Squads          []SquadLineVO     `json:"squads"`
	Workstations    []WorkstationVO   `json:"workstations"`
	Health          HealthVO          `json:"health"`
	RunningFeed     []RunningTaskVO   `json:"runningFeed"`
	RecentFeed      []RecentTaskVO    `json:"recentFeed"`
	GeneratedAt     string            `json:"generatedAt"`
}

type KpiVO struct {
	RunningDispatches      int       `json:"runningDispatches"`
	TodayCompletedTasks    int       `json:"todayCompletedTasks"`
	WeekCompletedTasks     int       `json:"weekCompletedTasks"`
	AvgTaskDurationMinutes int       `json:"avgTaskDurationMinutes"`
	InProgressWorkitems    int       `json:"inProgressWorkitems"`
	QueuedDispatches       int       `json:"queuedDispatches"`
	ActiveSquads           int       `json:"activeSquads"`
	OnlineAgents           int       `json:"onlineAgents"`
	AvgLoad                float64   `json:"avgLoad"`
	Cost                   CostKpiVO `json:"cost"`
}

type CostKpiVO struct {
	Range   int          `json:"range"`
	AgentID string       `json:"agentId"`
	Total   FixedDecimal `json:"total"`
	PerTask FixedDecimal `json:"perTask"`
	PerDay  FixedDecimal `json:"perDay"`
}

type CostCompositionVO struct {
	Range   int                     `json:"range"`
	Scope   string                  `json:"scope"`
	Total   FixedDecimal            `json:"total"`
	Sources []CostCompositionSource `json:"sources"`
}

type CostCompositionSource struct {
	Key     string       `json:"key"`
	Name    string       `json:"name"`
	Credits FixedDecimal `json:"credits"`
	Share   FixedDecimal `json:"share"`
}

type InventoryVO struct {
	ByLifecycle InventoryLifecycleVO `json:"byLifecycle"`
	ByType      InventoryTypeVO      `json:"byType"`
}

type InventoryLifecycleVO struct {
	Init       int `json:"init"`
	InProgress int `json:"inProgress"`
	Done       int `json:"done"`
	Canceled   int `json:"canceled"`
}

type InventoryTypeVO struct {
	Req  int `json:"req"`
	Task int `json:"task"`
	Bug  int `json:"bug"`
}

type SquadLineVO struct {
	SquadID             int64   `json:"squadId"`
	Name                string  `json:"name"`
	Members             int     `json:"members"`
	Online              int     `json:"online"`
	Busy                int     `json:"busy"`
	RunningTasks        int     `json:"runningTasks"`
	InProgressWorkitems int     `json:"inProgressWorkitems"`
	Load                float64 `json:"load"`
}

type WorkstationVO struct {
	AgentID      int64   `json:"agentId"`
	Name         string  `json:"name"`
	AvatarURL    *string `json:"avatarUrl"`
	RunningTasks int     `json:"runningTasks"`
	Busy         bool    `json:"busy"`
}

type HealthVO struct {
	SuccessRate        float64 `json:"successRate"`
	FailedOrTimeout    int     `json:"failedOrTimeout"`
	Retries            int     `json:"retries"`
	AvgDurationMinutes int     `json:"avgDurationMinutes"`
}

type RunningTaskVO struct {
	DispatchID     int64   `json:"dispatchId"`
	AgentID        int64   `json:"agentId"`
	AgentName      *string `json:"agentName"`
	WorkitemID     *int64  `json:"workitemId"`
	WorkitemTitle  *string `json:"workitemTitle"`
	StepName       *string `json:"stepName"`
	RunningMinutes int     `json:"runningMinutes"`
}

type RecentTaskVO struct {
	DispatchID      int64   `json:"dispatchId"`
	AgentName       *string `json:"agentName"`
	WorkitemTitle   *string `json:"workitemTitle"`
	Status          string  `json:"status"`
	DurationMinutes int     `json:"durationMinutes"`
	FinishedAt      string  `json:"finishedAt"`
}

type OverviewVO struct {
	Kpi         OverviewKpiVO `json:"kpi"`
	Inventory   InventoryVO   `json:"inventory"`
	GeneratedAt string        `json:"generatedAt"`
}

type OverviewKpiVO struct {
	TodayCreatedWorkitems int `json:"todayCreatedWorkitems"`
	RunningWorkitems      int `json:"runningWorkitems"`
	TodayCompletedTasks   int `json:"todayCompletedTasks"`
	WeekCompletedTasks    int `json:"weekCompletedTasks"`
}

type PipelineHealthVO struct {
	Range                      string       `json:"range"`
	SuccessRate                *float64     `json:"successRate"`
	SuccessSub                 SuccessSubVO `json:"successSub"`
	FailedOrTimeout            int          `json:"failedOrTimeout"`
	Rework                     ReworkVO     `json:"rework"`
	AvgWorkitemDurationMinutes *int         `json:"avgWorkitemDurationMinutes"`
	GeneratedAt                string       `json:"generatedAt"`
}

type SuccessSubVO struct {
	Succeeded int `json:"succeeded"`
	Total     int `json:"total"`
}

type ReworkVO struct {
	Rate              *float64 `json:"rate"`
	ReworkedWorkitems int      `json:"reworkedWorkitems"`
	ExecutedWorkitems int      `json:"executedWorkitems"`
	RetryCount        int      `json:"retryCount"`
}

type CompletedWorkitemVO struct {
	WorkitemID int64  `json:"workitemId"`
	Title      string `json:"title"`
}

type TodayCreatedWorkitemVO struct {
	WorkitemID int64  `json:"workitemId"`
	Title      string `json:"title"`
}

type RunningWorkitemVO struct {
	WorkitemID           int64   `json:"workitemId"`
	Title                *string `json:"title"`
	AgentName            *string `json:"agentName"`
	StepName             *string `json:"stepName"`
	RunningMinutes       int     `json:"runningMinutes"`
	RunningDispatchCount int     `json:"runningDispatchCount"`
}

func (e *Engine) registerDashboardRoutes(reg *registry.Registry) {
	handlePhase8(reg, "dashboard.DashboardController.getRealtime:GET:/api/dashboard/realtime", http.MethodGet, "/api/dashboard/realtime", e.handleDashboardRealtime)
	handlePhase8(reg, "dashboard.DashboardController.getOverview:GET:/api/dashboard/overview", http.MethodGet, "/api/dashboard/overview", e.handleDashboardOverview)
	handlePhase8(reg, "dashboard.DashboardController.getPipelineHealth:GET:/api/dashboard/pipeline-health", http.MethodGet, "/api/dashboard/pipeline-health", e.handleDashboardPipelineHealth)
	handlePhase8(reg, "dashboard.DashboardController.getAgentRunning:GET:/api/dashboard/agents/{id}/running", http.MethodGet, "/api/dashboard/agents/{id}/running", e.handleDashboardAgentRunning)
	handlePhase8(reg, "dashboard.DashboardController.getTodayCompleted:GET:/api/dashboard/completed/today", http.MethodGet, "/api/dashboard/completed/today", e.handleDashboardTodayCompleted)
	handlePhase8(reg, "dashboard.DashboardController.getTodayCreated:GET:/api/dashboard/created/today", http.MethodGet, "/api/dashboard/created/today", e.handleDashboardTodayCreated)
	handlePhase8(reg, "dashboard.DashboardController.getWeekCompleted:GET:/api/dashboard/completed/week", http.MethodGet, "/api/dashboard/completed/week", e.handleDashboardWeekCompleted)
	handlePhase8(reg, "dashboard.DashboardController.getRunning:GET:/api/dashboard/running", http.MethodGet, "/api/dashboard/running", e.handleDashboardRunning)
}

func (e *Engine) handleDashboardRealtime(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看仪表盘")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	effectiveRange := 7
	if rawRange := strings.TrimSpace(r.URL.Query().Get("range")); rawRange != "" {
		parsed, err := strconv.Atoi(rawRange)
		if err != nil || (parsed != 7 && parsed != 30 && parsed != 90) {
			result.WriteError(w, r, result.NewKeyedError(
				result.ErrParamInvalid.Code,
				"dashboard.realtime_range_invalid",
				[]any{rawRange},
				"unsupported dashboard realtime range: "+rawRange,
				http.StatusBadRequest,
				nil,
			))
			return
		}
		effectiveRange = parsed
	}

	var effectiveAgentID *int64
	rawAgent := strings.TrimSpace(r.URL.Query().Get("agentId"))
	if rawAgent != "" && rawAgent != "all" {
		aid, err := strconv.ParseInt(rawAgent, 10, 64)
		if err != nil || aid <= 0 {
			result.WriteError(w, r, result.NewKeyedError(
				result.ErrParamInvalid.Code,
				"dashboard.realtime_agent_invalid",
				[]any{rawAgent},
				"unsupported dashboard realtime agent: "+rawAgent,
				http.StatusBadRequest,
				nil,
			))
			return
		}
		effectiveAgentID = &aid
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	since := time.Now().UTC().AddDate(0, 0, -effectiveRange)

	scopedTotal := e.queryTotalCredits(ctx, wsID, since, effectiveAgentID).Rescale(2)
	allAgentsTotal := scopedTotal
	if effectiveAgentID != nil {
		allAgentsTotal = e.queryTotalCredits(ctx, wsID, since, nil).Rescale(2)
	}
	creditUsageWIs := e.queryCreditUsageWorkitemCount(ctx, wsID, since, effectiveAgentID)
	sourcesByAll := e.queryCreditsBySource(ctx, wsID, since, nil)

	kpi := e.buildDashboardKpi(ctx, wsID)
	kpi.Cost = buildDashboardCostKpi(effectiveRange, effectiveAgentID, scopedTotal, creditUsageWIs)

	vo := RealtimeDashboardVO{
		Kpi:             kpi,
		CostComposition: buildDashboardCostComposition(effectiveRange, allAgentsTotal, sourcesByAll),
		Inventory:       e.buildDashboardInventory(ctx, wsID),
		Squads:          e.buildDashboardSquads(ctx, wsID),
		Workstations:    e.buildDashboardWorkstations(ctx, wsID),
		Health:          e.buildDashboardHealth(ctx, wsID),
		RunningFeed:     e.listRunningFeed(ctx, wsID, nil, dashboardFeedLimit),
		RecentFeed:      e.listRecentFeed(ctx, wsID, dashboardFeedLimit),
		GeneratedAt:     nowISOInstant(),
	}
	result.WriteOK(w, vo)
}

func buildDashboardCostKpi(rangeDays int, agentID *int64, total FixedDecimal, creditUsageWIs int) CostKpiVO {
	aidStr := "all"
	if agentID != nil {
		aidStr = strconv.FormatInt(*agentID, 10)
	}
	perTask := ZeroDecimal(2)
	if creditUsageWIs > 0 {
		perTask = total.DivInt64(int64(creditUsageWIs), 2)
	}
	return CostKpiVO{
		Range:   rangeDays,
		AgentID: aidStr,
		Total:   total.Rescale(2),
		PerTask: perTask,
		PerDay:  total.DivInt64(int64(rangeDays), 2),
	}
}

func buildDashboardCostComposition(rangeDays int, total FixedDecimal, bySource map[string]FixedDecimal) CostCompositionVO {
	vo := CostCompositionVO{
		Range:   rangeDays,
		Scope:   "ALL_AGENTS",
		Total:   total.Rescale(2),
		Sources: make([]CostCompositionSource, 0),
	}
	if total.Sign() <= 0 {
		return vo
	}
	sources := make([]CostCompositionSource, 0, len(dashboardCreditSourceMetas))
	for _, meta := range dashboardCreditSourceMetas {
		cred, ok := bySource[meta.source]
		if !ok || cred.Sign() <= 0 {
			continue
		}
		sources = append(sources, CostCompositionSource{
			Key:     meta.key,
			Name:    meta.name,
			Credits: cred.Rescale(2),
		})
	}
	sort.SliceStable(sources, func(i, j int) bool {
		return sources[i].Credits.Cmp(sources[j].Credits) > 0
	})
	if len(sources) > 0 {
		roundedSum := ZeroDecimal(2)
		for _, s := range sources {
			roundedSum = roundedSum.Add(s.Credits).Rescale(2)
		}
		delta := total.Sub(roundedSum).Rescale(2)
		if delta.Sign() != 0 {
			sources[0].Credits = sources[0].Credits.Add(delta).Rescale(2)
		}
		for i := range sources {
			sources[i].Share = sources[i].Credits.DivDecimal(total, 4)
		}
	}
	vo.Sources = sources
	return vo
}

func (e *Engine) handleDashboardOverview(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看仪表盘")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	todayCreated := e.listTodayCreatedWorkitems(ctx, wsID)
	runningWIs := e.countRunningWorkitems(ctx, wsID)
	todayCompleted, weekCompleted, _ := e.computeSuccessfulWorkitemMetrics(ctx, wsID)

	vo := OverviewVO{
		Kpi: OverviewKpiVO{
			TodayCreatedWorkitems: len(todayCreated),
			RunningWorkitems:      runningWIs,
			TodayCompletedTasks:   len(todayCompleted),
			WeekCompletedTasks:    len(weekCompleted),
		},
		Inventory:   e.buildDashboardInventory(ctx, wsID),
		GeneratedAt: nowISOInstant(),
	}
	result.WriteOK(w, vo)
}

func (e *Engine) handleDashboardPipelineHealth(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看仪表盘")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	rangeParam := strings.TrimSpace(r.URL.Query().Get("range"))
	today := todayShanghai()
	var startDate, endDateInclusive LocalDate
	var startInstant, endInstant time.Time
	switch rangeParam {
	case "today":
		startDate = today
		endDateInclusive = today
		startInstant = today.StartOfDay()
		endInstant = today.AddDate(0, 0, 1).StartOfDay()
	case "7d":
		startDate = today.AddDate(0, 0, -7)
		endDateInclusive = today.AddDate(0, 0, -1)
		startInstant = startDate.StartOfDay()
		endInstant = today.StartOfDay()
	case "30d":
		startDate = today.AddDate(0, 0, -30)
		endDateInclusive = today.AddDate(0, 0, -1)
		startInstant = startDate.StartOfDay()
		endInstant = today.StartOfDay()
	case "90d":
		startDate = today.AddDate(0, 0, -90)
		endDateInclusive = today.AddDate(0, 0, -1)
		startInstant = startDate.StartOfDay()
		endInstant = today.StartOfDay()
	default:
		result.WriteError(w, r, result.NewKeyedError(
			result.ErrParamInvalid.Code,
			"dashboard.pipeline_health_range_invalid",
			[]any{rangeParam},
			"unsupported dashboard pipeline-health range: "+rangeParam,
			http.StatusBadRequest,
			nil,
		))
		return
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT workitem_id, status, attempt, idempotency_key, resume_mode, gmt_create
		 FROM dispatch
		 WHERE tenant_id = ? AND is_deleted = 0 AND source_type = 'WORKITEM'`,
		wsID,
	)
	var succeeded, total, failedOrTimeout, retryCount int
	executedSet := make(map[int64]bool)
	reworkedSet := make(map[int64]bool)
	if err == nil {
		for rows.Next() {
			var wid int64
			var st, idemp, gmtCreate string
			var attempt int
			var resumeMode sql.NullString
			if err := rows.Scan(&wid, &st, &attempt, &idemp, &resumeMode, &gmtCreate); err != nil {
				continue
			}
			rm := strings.TrimSpace(resumeMode.String)
			if rm == "COMMENT_INTERACTION" || rm == "SIDE_INTERACTION" || rm == "CANONICAL_INTERACTION" {
				continue
			}
			ct, ok := parseDBTime(gmtCreate)
			if !ok || ct.Before(startInstant) || !ct.Before(endInstant) {
				continue
			}
			switch st {
			case "SUCCEEDED":
				succeeded++
				total++
			case "FAILED", "TIMEOUT":
				failedOrTimeout++
				total++
			}
			executedSet[wid] = true
			if isReworkDispatch(resumeMode, attempt, idemp) {
				reworkedSet[wid] = true
				retryCount++
			}
		}
		_ = rows.Close()
	}

	var successRate *float64
	if total > 0 {
		sr := round1(float64(succeeded) / float64(total) * 100.0)
		successRate = &sr
	}
	var reworkRate *float64
	if len(executedSet) > 0 {
		rr := round1(float64(len(reworkedSet)) / float64(len(executedSet)) * 100.0)
		reworkRate = &rr
	}

	var avgMinutes *int
	if strings.EqualFold(e.avgSource, "SUCCESS_AT") {
		avgMinutes = e.avgPipelineSuccessAtMinutes(ctx, wsID, startInstant, endInstant)
	} else {
		avgMinutes = e.completionFactAverageMinutes(ctx, wsID, startDate, endDateInclusive)
	}

	vo := PipelineHealthVO{
		Range:       rangeParam,
		SuccessRate: successRate,
		SuccessSub: SuccessSubVO{
			Succeeded: succeeded,
			Total:     total,
		},
		FailedOrTimeout: failedOrTimeout,
		Rework: ReworkVO{
			Rate:              reworkRate,
			ReworkedWorkitems: len(reworkedSet),
			ExecutedWorkitems: len(executedSet),
			RetryCount:        retryCount,
		},
		AvgWorkitemDurationMinutes: avgMinutes,
		GeneratedAt:                nowISOInstant(),
	}
	result.WriteOK(w, vo)
}

func isReworkDispatch(resumeMode sql.NullString, attempt int, idempotencyKey string) bool {
	if resumeMode.Valid && resumeMode.String == "COMMENT_REWORK" {
		return true
	}
	if (!resumeMode.Valid || resumeMode.String == "") && attempt >= 2 {
		return reworkIdempKeyRe.MatchString(strings.TrimSpace(idempotencyKey))
	}
	return false
}

func (e *Engine) handleDashboardAgentRunning(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看仪表盘")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	agentID, pathErr := httpx.PathInt64(r, "id")
	if pathErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	ctx := r.Context()
	var exists int
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM agent WHERE tenant_id = ? AND id = ? AND is_deleted = 0`,
		p.CurrentWorkspaceID, agentID,
	).Scan(&exists)
	if exists == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentNotFound, http.StatusOK))
		return
	}
	result.WriteOK(w, e.listRunningFeed(ctx, p.CurrentWorkspaceID, &agentID, 0))
}

func (e *Engine) handleDashboardTodayCompleted(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看仪表盘")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	todayList, _, _ := e.computeSuccessfulWorkitemMetrics(r.Context(), p.CurrentWorkspaceID)
	result.WriteOK(w, todayList)
}

func (e *Engine) handleDashboardTodayCreated(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看仪表盘")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	result.WriteOK(w, e.listTodayCreatedWorkitems(r.Context(), p.CurrentWorkspaceID))
}

func (e *Engine) handleDashboardWeekCompleted(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看仪表盘")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	_, weekList, _ := e.computeSuccessfulWorkitemMetrics(r.Context(), p.CurrentWorkspaceID)
	result.WriteOK(w, weekList)
}

func (e *Engine) handleDashboardRunning(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看仪表盘")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	result.WriteOK(w, e.listRunningWorkitems(r.Context(), p.CurrentWorkspaceID))
}

type successfulWorkitemRow struct {
	id        int64
	title     string
	createdAt time.Time
	successAt time.Time
}

func (e *Engine) loadEndToEndSuccessfulWorkitems(ctx context.Context, tenantID int64) []successfulWorkitemRow {
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT w.id, w.title, w.gmt_create, w.gmt_modified, COALESCE(w.assignee_type, ''), COALESCE(sn.category, ''),
		        ld.status, ld.gmt_modified
		 FROM workitem w
		 LEFT JOIN status_node sn ON w.status_node_id = sn.id AND sn.tenant_id = w.tenant_id
		 LEFT JOIN dispatch ld ON ld.id = (
		     SELECT MAX(d.id) FROM dispatch d
		     WHERE d.tenant_id = w.tenant_id AND d.source_type = 'WORKITEM' AND d.workitem_id = w.id AND d.is_deleted = 0
		 )
		 WHERE w.tenant_id = ? AND w.is_deleted = 0`,
		tenantID,
	)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var out []successfulWorkitemRow
	for rows.Next() {
		var wid int64
		var title, wCreate, wMod, assigneeType, cat string
		var ldStatus, ldMod sql.NullString
		if err := rows.Scan(&wid, &title, &wCreate, &wMod, &assigneeType, &cat, &ldStatus, &ldMod); err != nil {
			continue
		}
		isDone := cat == "DONE"
		isPendingHumanSuccess := assigneeType == "HUMAN" && cat != "DONE" && ldStatus.Valid && ldStatus.String == "SUCCEEDED"
		if !isDone && !isPendingHumanSuccess {
			continue
		}
		ct, ok1 := parseDBTime(wCreate)
		var st time.Time
		var ok2 bool
		if isDone {
			st, ok2 = parseDBTime(wMod)
		} else {
			st, ok2 = parseDBTime(ldMod)
		}
		if !ok1 || !ok2 {
			continue
		}
		out = append(out, successfulWorkitemRow{
			id:        wid,
			title:     title,
			createdAt: ct,
			successAt: st,
		})
	}
	return out
}

func (e *Engine) computeSuccessfulWorkitemMetrics(ctx context.Context, tenantID int64) (todayList []CompletedWorkitemVO, weekList []CompletedWorkitemVO, avgTodayMins int) {
	all := e.loadEndToEndSuccessfulWorkitems(ctx, tenantID)
	todayStart := todayShanghai().StartOfDay()
	weekStart := todayShanghai().PreviousOrSameMonday().StartOfDay()

	sort.SliceStable(all, func(i, j int) bool {
		if !all[i].successAt.Equal(all[j].successAt) {
			return all[i].successAt.After(all[j].successAt)
		}
		return all[i].id > all[j].id
	})

	todayList = make([]CompletedWorkitemVO, 0)
	weekList = make([]CompletedWorkitemVO, 0)
	var sumTodayMins float64
	for _, r := range all {
		if !r.successAt.Before(weekStart) {
			weekList = append(weekList, CompletedWorkitemVO{WorkitemID: r.id, Title: r.title})
		}
		if !r.successAt.Before(todayStart) {
			todayList = append(todayList, CompletedWorkitemVO{WorkitemID: r.id, Title: r.title})
			mins := int(r.successAt.Sub(r.createdAt) / time.Minute)
			sumTodayMins += float64(mins)
		}
	}
	if len(todayList) > 0 {
		avgTodayMins = int(math.Round(sumTodayMins / float64(len(todayList))))
	}
	return todayList, weekList, avgTodayMins
}

func (e *Engine) avgPipelineSuccessAtMinutes(ctx context.Context, tenantID int64, start, end time.Time) *int {
	all := e.loadEndToEndSuccessfulWorkitems(ctx, tenantID)
	var sum float64
	var cnt int
	for _, r := range all {
		if !r.successAt.Before(start) && r.successAt.Before(end) {
			sum += float64(int(r.successAt.Sub(r.createdAt) / time.Minute))
			cnt++
		}
	}
	if cnt == 0 {
		return nil
	}
	v := int(math.Round(sum / float64(cnt)))
	return &v
}

func (e *Engine) buildDashboardKpi(ctx context.Context, tenantID int64) KpiVO {
	var running, inProg, queued, activeSquads, online int
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx,
		`SELECT COUNT(1) FROM dispatch WHERE tenant_id = ? AND is_deleted = 0 AND status = 'RUNNING'`, tenantID,
	).Scan(&running)
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx,
		`SELECT COUNT(1) FROM workitem w JOIN status_node sn ON w.status_node_id = sn.id WHERE w.tenant_id = ? AND w.is_deleted = 0 AND sn.category = 'IN_PROGRESS'`, tenantID,
	).Scan(&inProg)
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx,
		`SELECT COUNT(1) FROM dispatch WHERE tenant_id = ? AND is_deleted = 0 AND status IN ('PENDING','PACKAGING','DISPATCHED','ACKED')`, tenantID,
	).Scan(&queued)
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT sm.squad_id)
		 FROM squad_member sm
		 JOIN squad s ON s.id = sm.squad_id AND s.tenant_id = sm.tenant_id
		 JOIN dispatch d ON d.agent_id = sm.agent_id AND d.tenant_id = sm.tenant_id
		 WHERE sm.tenant_id = ? AND s.is_deleted = 0 AND s.status = 0 AND d.is_deleted = 0 AND d.status = 'RUNNING'`, tenantID,
	).Scan(&activeSquads)
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx,
		`SELECT COUNT(1) FROM agent WHERE tenant_id = ? AND is_deleted = 0 AND status = 'ONLINE'`, tenantID,
	).Scan(&online)

	todayCompleted, weekCompleted, avgTaskDur := e.computeSuccessfulWorkitemMetrics(ctx, tenantID)
	avgLoad := 0.0
	if online > 0 {
		avgLoad = round2(float64(running) / float64(online))
	}
	return KpiVO{
		RunningDispatches:      running,
		TodayCompletedTasks:    len(todayCompleted),
		WeekCompletedTasks:     len(weekCompleted),
		AvgTaskDurationMinutes: avgTaskDur,
		InProgressWorkitems:    inProg,
		QueuedDispatches:       queued,
		ActiveSquads:           activeSquads,
		OnlineAgents:           online,
		AvgLoad:                avgLoad,
	}
}

func (e *Engine) buildDashboardInventory(ctx context.Context, tenantID int64) InventoryVO {
	var inv InventoryVO
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx,
		`SELECT sn.category, COUNT(1) FROM workitem w JOIN status_node sn ON w.status_node_id = sn.id WHERE w.tenant_id = ? AND w.is_deleted = 0 GROUP BY sn.category`, tenantID,
	)
	if err == nil {
		for rows.Next() {
			var cat string
			var cnt int
			if err := rows.Scan(&cat, &cnt); err == nil {
				switch cat {
				case "INIT":
					inv.ByLifecycle.Init = cnt
				case "IN_PROGRESS":
					inv.ByLifecycle.InProgress = cnt
				case "DONE":
					inv.ByLifecycle.Done = cnt
				case "CANCELED":
					inv.ByLifecycle.Canceled = cnt
				}
			}
		}
		_ = rows.Close()
	}

	tRows, err := e.d.Store.Conn(ctx).QueryContext(ctx,
		`SELECT work_type, COUNT(1) FROM workitem WHERE tenant_id = ? AND is_deleted = 0 GROUP BY work_type`, tenantID,
	)
	if err == nil {
		for tRows.Next() {
			var wt string
			var cnt int
			if err := tRows.Scan(&wt, &cnt); err == nil {
				switch wt {
				case "REQ":
					inv.ByType.Req = cnt
				case "TASK":
					inv.ByType.Task = cnt
				case "BUG":
					inv.ByType.Bug = cnt
				}
			}
		}
		_ = tRows.Close()
	}
	return inv
}

func (e *Engine) buildDashboardSquads(ctx context.Context, tenantID int64) []SquadLineVO {
	inProgBySquad := make(map[int64]int)
	ipRows, err := e.d.Store.Conn(ctx).QueryContext(ctx,
		`SELECT sm.squad_id, COUNT(DISTINCT d.workitem_id)
		 FROM squad_member sm
		 JOIN dispatch d ON d.agent_id = sm.agent_id AND d.tenant_id = sm.tenant_id AND d.is_deleted = 0
		 JOIN workitem w ON w.id = d.workitem_id AND w.tenant_id = sm.tenant_id AND w.is_deleted = 0
		 JOIN status_node sn ON w.status_node_id = sn.id
		 WHERE sm.tenant_id = ? AND d.source_type = 'WORKITEM' AND sn.category = 'IN_PROGRESS'
		 GROUP BY sm.squad_id`, tenantID,
	)
	if err == nil {
		for ipRows.Next() {
			var sid int64
			var cnt int
			if err := ipRows.Scan(&sid, &cnt); err == nil {
				inProgBySquad[sid] = cnt
			}
		}
		_ = ipRows.Close()
	}

	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx,
		`SELECT s.id, s.name,
		        COUNT(DISTINCT sm.agent_id) AS members,
		        COUNT(DISTINCT CASE WHEN a.status = 'ONLINE' THEN a.id END) AS online,
		        COUNT(DISTINCT CASE WHEN d.status = 'RUNNING' THEN d.agent_id END) AS busy,
		        COUNT(DISTINCT CASE WHEN d.status = 'RUNNING' THEN d.id END) AS runningTasks
		 FROM squad s
		 LEFT JOIN squad_member sm ON sm.squad_id = s.id AND sm.tenant_id = s.tenant_id
		 LEFT JOIN agent a ON a.id = sm.agent_id AND a.tenant_id = s.tenant_id AND a.is_deleted = 0
		 LEFT JOIN dispatch d ON d.agent_id = sm.agent_id AND d.tenant_id = s.tenant_id AND d.is_deleted = 0
		 WHERE s.tenant_id = ? AND s.is_deleted = 0 AND s.status = 0
		 GROUP BY s.id, s.name
		 ORDER BY runningTasks DESC, members DESC`, tenantID,
	)
	out := make([]SquadLineVO, 0)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var vo SquadLineVO
		if err := rows.Scan(&vo.SquadID, &vo.Name, &vo.Members, &vo.Online, &vo.Busy, &vo.RunningTasks); err == nil {
			vo.InProgressWorkitems = inProgBySquad[vo.SquadID]
			if vo.Members > 0 {
				vo.Load = round2(float64(vo.RunningTasks) / float64(vo.Members))
			}
			out = append(out, vo)
		}
	}
	return out
}

func (e *Engine) buildDashboardWorkstations(ctx context.Context, tenantID int64) []WorkstationVO {
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx,
		`SELECT a.id, a.name, a.avatar_url,
		        COUNT(DISTINCT CASE WHEN d.status = 'RUNNING' THEN d.id END) AS runningTasks
		 FROM agent a
		 LEFT JOIN dispatch d ON d.agent_id = a.id AND d.tenant_id = a.tenant_id AND d.is_deleted = 0
		 WHERE a.tenant_id = ? AND a.is_deleted = 0 AND a.status = 'ONLINE'
		 GROUP BY a.id, a.name, a.avatar_url
		 ORDER BY runningTasks DESC, a.name ASC`, tenantID,
	)
	out := make([]WorkstationVO, 0)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var vo WorkstationVO
		var avatar sql.NullString
		if err := rows.Scan(&vo.AgentID, &vo.Name, &avatar, &vo.RunningTasks); err == nil {
			vo.AvatarURL = nullStrPtr(avatar)
			vo.Busy = vo.RunningTasks > 0
			out = append(out, vo)
		}
	}
	return out
}

func (e *Engine) buildDashboardHealth(ctx context.Context, tenantID int64) HealthVO {
	todayStart := todayShanghai().StartOfDay()
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx,
		`SELECT status, attempt, gmt_create, gmt_modified FROM dispatch WHERE tenant_id = ? AND is_deleted = 0`, tenantID,
	)
	var succeeded, failedOrTimeout, retries, sumDurMins int
	if err == nil {
		for rows.Next() {
			var st, cStr, mStr string
			var attempt int
			if err := rows.Scan(&st, &attempt, &cStr, &mStr); err != nil {
				continue
			}
			ct, ok := parseDBTime(cStr)
			if !ok || ct.Before(todayStart) {
				continue
			}
			if attempt > 0 {
				retries++
			}
			switch st {
			case "SUCCEEDED":
				succeeded++
				if mt, okM := parseDBTime(mStr); okM {
					sumDurMins += int(mt.Sub(ct) / time.Minute)
				}
			case "FAILED", "TIMEOUT":
				failedOrTimeout++
			}
		}
		_ = rows.Close()
	}
	terminal := succeeded + failedOrTimeout
	sr := 0.0
	if terminal > 0 {
		sr = round1(float64(succeeded) / float64(terminal) * 100.0)
	}
	avgDur := 0
	if succeeded > 0 {
		avgDur = sumDurMins / succeeded
	}
	return HealthVO{
		SuccessRate:        sr,
		FailedOrTimeout:    failedOrTimeout,
		Retries:            retries,
		AvgDurationMinutes: avgDur,
	}
}

func (e *Engine) listRunningFeed(ctx context.Context, tenantID int64, filterAgentID *int64, limit int) []RunningTaskVO {
	q := `SELECT d.id, d.agent_id, a.name, d.workitem_id, w.title, st.name, d.gmt_modified
	      FROM dispatch d
	      LEFT JOIN agent a ON a.id = d.agent_id AND a.tenant_id = d.tenant_id
	      LEFT JOIN workitem w ON w.id = d.workitem_id AND w.tenant_id = d.tenant_id
	      LEFT JOIN sdlc_step st ON st.id = d.sdlc_step_id
	      WHERE d.tenant_id = ? AND d.source_type = 'WORKITEM' AND d.is_deleted = 0 AND d.status = 'RUNNING'`
	args := []any{tenantID}
	if filterAgentID != nil {
		q += ` AND d.agent_id = ?`
		args = append(args, *filterAgentID)
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	out := make([]RunningTaskVO, 0)
	if err != nil {
		return out
	}
	defer rows.Close()

	type itemWithTime struct {
		vo  RunningTaskVO
		mod time.Time
	}
	var raw []itemWithTime
	now := time.Now().UTC()
	for rows.Next() {
		var vo RunningTaskVO
		var aName, wTitle, sName, modStr sql.NullString
		var wid sql.NullInt64
		if err := rows.Scan(&vo.DispatchID, &vo.AgentID, &aName, &wid, &wTitle, &sName, &modStr); err != nil {
			continue
		}
		vo.AgentName = nullStrPtr(aName)
		vo.WorkitemID = nullInt64Ptr(wid)
		vo.WorkitemTitle = nullStrPtr(wTitle)
		vo.StepName = nullStrPtr(sName)
		mt, ok := parseDBTime(modStr)
		if ok {
			vo.RunningMinutes = int(now.Sub(mt) / time.Minute)
		}
		raw = append(raw, itemWithTime{vo: vo, mod: mt})
	}
	sort.SliceStable(raw, func(i, j int) bool {
		if !raw[i].mod.Equal(raw[j].mod) {
			return raw[i].mod.Before(raw[j].mod)
		}
		return raw[i].vo.DispatchID < raw[j].vo.DispatchID
	})
	if limit > 0 && len(raw) > limit {
		raw = raw[:limit]
	}
	for _, r := range raw {
		out = append(out, r.vo)
	}
	return out
}

func (e *Engine) listRecentFeed(ctx context.Context, tenantID int64, limit int) []RecentTaskVO {
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx,
		`SELECT d.id, a.name, w.title, d.status, d.gmt_create, d.gmt_modified
		 FROM dispatch d
		 LEFT JOIN agent a ON a.id = d.agent_id AND a.tenant_id = d.tenant_id
		 LEFT JOIN workitem w ON w.id = d.workitem_id AND w.tenant_id = d.tenant_id
		 WHERE d.tenant_id = ? AND d.is_deleted = 0 AND d.source_type = 'WORKITEM'
		   AND d.status IN ('SUCCEEDED','FAILED','TIMEOUT','CANCELED')`, tenantID,
	)
	out := make([]RecentTaskVO, 0)
	if err != nil {
		return out
	}
	defer rows.Close()

	type itemWithTime struct {
		vo  RecentTaskVO
		mod time.Time
	}
	var raw []itemWithTime
	for rows.Next() {
		var vo RecentTaskVO
		var aName, wTitle sql.NullString
		var cStr, mStr string
		if err := rows.Scan(&vo.DispatchID, &aName, &wTitle, &vo.Status, &cStr, &mStr); err != nil {
			continue
		}
		vo.AgentName = nullStrPtr(aName)
		vo.WorkitemTitle = nullStrPtr(wTitle)
		ct, okC := parseDBTime(cStr)
		mt, okM := parseDBTime(mStr)
		if okC && okM {
			vo.DurationMinutes = int(mt.Sub(ct) / time.Minute)
		}
		if okM {
			vo.FinishedAt = formatShanghaiDateTime(mt)
		} else {
			vo.FinishedAt = mStr
		}
		raw = append(raw, itemWithTime{vo: vo, mod: mt})
	}
	sort.SliceStable(raw, func(i, j int) bool {
		if !raw[i].mod.Equal(raw[j].mod) {
			return raw[i].mod.After(raw[j].mod)
		}
		return raw[i].vo.DispatchID > raw[j].vo.DispatchID
	})
	if limit > 0 && len(raw) > limit {
		raw = raw[:limit]
	}
	for _, r := range raw {
		out = append(out, r.vo)
	}
	return out
}

func (e *Engine) listTodayCreatedWorkitems(ctx context.Context, tenantID int64) []TodayCreatedWorkitemVO {
	todayStart := todayShanghai().StartOfDay()
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx,
		`SELECT w.id, w.title, w.gmt_create, sn.category
		 FROM workitem w
		 LEFT JOIN status_node sn ON sn.id = w.status_node_id AND sn.tenant_id = w.tenant_id
		 WHERE w.tenant_id = ? AND w.is_deleted = 0`, tenantID,
	)
	out := make([]TodayCreatedWorkitemVO, 0)
	if err != nil {
		return out
	}
	defer rows.Close()

	type rowItem struct {
		id      int64
		title   string
		created time.Time
	}
	var list []rowItem
	for rows.Next() {
		var id int64
		var title, cStr string
		var cat sql.NullString
		if err := rows.Scan(&id, &title, &cStr, &cat); err != nil {
			continue
		}
		if cat.Valid && cat.String == "CANCELED" {
			continue
		}
		ct, ok := parseDBTime(cStr)
		if !ok || ct.Before(todayStart) {
			continue
		}
		list = append(list, rowItem{id: id, title: title, created: ct})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if !list[i].created.Equal(list[j].created) {
			return list[i].created.After(list[j].created)
		}
		return list[i].id > list[j].id
	})
	for _, it := range list {
		out = append(out, TodayCreatedWorkitemVO{WorkitemID: it.id, Title: it.title})
	}
	return out
}

func (e *Engine) countRunningWorkitems(ctx context.Context, tenantID int64) int {
	var cnt int
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT d.workitem_id)
		 FROM dispatch d
		 WHERE d.tenant_id = ? AND d.is_deleted = 0 AND d.status = 'RUNNING'
		   AND d.workitem_id IS NOT NULL AND d.source_type = 'WORKITEM'`, tenantID,
	).Scan(&cnt)
	return cnt
}

func (e *Engine) listRunningWorkitems(ctx context.Context, tenantID int64) []RunningWorkitemVO {
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx,
		`SELECT d.id, d.workitem_id, d.gmt_modified, w.title, a.name, st.name
		 FROM dispatch d
		 LEFT JOIN workitem w ON w.id = d.workitem_id AND w.tenant_id = d.tenant_id
		 LEFT JOIN agent a ON a.id = d.agent_id AND a.tenant_id = d.tenant_id
		 LEFT JOIN sdlc_step st ON st.id = d.sdlc_step_id
		 WHERE d.tenant_id = ? AND d.is_deleted = 0 AND d.status = 'RUNNING'
		   AND d.workitem_id IS NOT NULL AND d.source_type = 'WORKITEM'`, tenantID,
	)
	out := make([]RunningWorkitemVO, 0)
	if err != nil {
		return out
	}
	defer rows.Close()

	type agg struct {
		workitemID       int64
		count            int
		latestDispatchID int64
		maxRunningMins   int
		title            *string
		agentName        *string
		stepName         *string
	}
	byWI := make(map[int64]*agg)
	now := time.Now().UTC()
	for rows.Next() {
		var did, wid int64
		var modStr string
		var wTitle, aName, sName sql.NullString
		if err := rows.Scan(&did, &wid, &modStr, &wTitle, &aName, &sName); err != nil {
			continue
		}
		mins := 0
		if mt, ok := parseDBTime(modStr); ok {
			mins = int(now.Sub(mt) / time.Minute)
		}
		entry, exists := byWI[wid]
		if !exists {
			entry = &agg{
				workitemID:       wid,
				count:            1,
				latestDispatchID: did,
				maxRunningMins:   mins,
				title:            nullStrPtr(wTitle),
				agentName:        nullStrPtr(aName),
				stepName:         nullStrPtr(sName),
			}
			byWI[wid] = entry
			continue
		}
		entry.count++
		if mins > entry.maxRunningMins {
			entry.maxRunningMins = mins
		}
		if did > entry.latestDispatchID {
			entry.latestDispatchID = did
			entry.agentName = nullStrPtr(aName)
			entry.stepName = nullStrPtr(sName)
			entry.title = nullStrPtr(wTitle)
		}
	}
	for _, entry := range byWI {
		out = append(out, RunningWorkitemVO{
			WorkitemID:           entry.workitemID,
			Title:                entry.title,
			AgentName:            entry.agentName,
			StepName:             entry.stepName,
			RunningMinutes:       entry.maxRunningMins,
			RunningDispatchCount: entry.count,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].RunningMinutes != out[j].RunningMinutes {
			return out[i].RunningMinutes > out[j].RunningMinutes
		}
		return out[i].WorkitemID < out[j].WorkitemID
	})
	return out
}
