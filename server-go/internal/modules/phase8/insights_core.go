package phase8

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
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
	participationSnapPrefix = "autowonder:insights:human-agent:v2:"
	participationTailPrefix = "autowonder:insights:human-agent:tail:v1:"
	maxParticipationDays    = 180
	slowTailSize            = 10
)

var (
	digitsOnlyRe        = regexp.MustCompile(`^[0-9]+$`)
	insightsSourceOrder = []string{"DISPATCH", "WORKITEM_CLARIFICATION", "PLATFORM_ASSISTANT", "IM", "OTHER_CONVERSATION"}
)

type InsightWorkerVO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type InsightMetricsVO struct {
	Cost       InsightCostMetricsVO       `json:"cost"`
	Efficiency InsightEfficiencyMetricsVO `json:"efficiency"`
	Stability  InsightStabilityMetricsVO  `json:"stability"`
	Security   InsightSecurityMetricsVO   `json:"security"`
}

type InsightCostMetricsVO struct {
	TotalTokens       int64                 `json:"totalTokens"`
	AvgTokensPerTask  int64                 `json:"avgTokensPerTask"`
	DailyAvg          int64                 `json:"dailyAvg"`
	Trend             []int                 `json:"trend"`
	TotalCredits      FixedDecimal          `json:"totalCredits"`
	AvgCreditsPerTask FixedDecimal          `json:"avgCreditsPerTask"`
	DailyAvgCredits   FixedDecimal          `json:"dailyAvgCredits"`
	CreditsTrend      []FixedDecimal        `json:"creditsTrend"`
	ByWorker          []InsightWorkerCostVO `json:"byWorker"`
	BySource          []InsightCreditSource `json:"bySource"`
}

type InsightWorkerCostVO struct {
	AgentID             int64        `json:"agentId"`
	AgentName           *string      `json:"agentName"`
	Credits             FixedDecimal `json:"credits"`
	ConversationCredits FixedDecimal `json:"conversationCredits"`
}

type InsightCreditSource struct {
	Source  string       `json:"source"`
	Credits FixedDecimal `json:"credits"`
}

type InsightEfficiencyMetricsVO struct {
	CompletionRate     float64 `json:"completionRate"`
	TotalTasks         int     `json:"totalTasks"`
	CompletedTasks     int     `json:"completedTasks"`
	AvgDurationMinutes int     `json:"avgDurationMinutes"`
	Trend              []int   `json:"trend"`
}

type InsightStabilityMetricsVO struct {
	SuccessRate  float64 `json:"successRate"`
	RetryCount   int     `json:"retryCount"`
	BlockedCount int     `json:"blockedCount"`
	Trend        []int   `json:"trend"`
}

type InsightSecurityMetricsVO struct {
	HighRiskOps    int     `json:"highRiskOps"`
	ComplianceRate float64 `json:"complianceRate"`
	AuditBlocks    int     `json:"auditBlocks"`
	Trend          []int   `json:"trend"`
}

type InsightAuditItemVO struct {
	Timestamp    string `json:"timestamp"`
	Worker       string `json:"worker"`
	OperatorType string `json:"operatorType"`
	EventType    string `json:"eventType"`
	Detail       string `json:"detail"`
	RiskLevel    string `json:"riskLevel"`
}

type InsightAuditPageVO struct {
	Items []InsightAuditItemVO `json:"items"`
	Total int64                `json:"total"`
}

type DispatchAiUsageBackfillResult struct {
	Scanned   int `json:"scanned"`
	Succeeded int `json:"succeeded"`
	Skipped   int `json:"skipped"`
	Failed    int `json:"failed"`
}

type HumanAgentParticipationVO struct {
	MedianTotalSeconds       float64                       `json:"medianTotalSeconds"`
	AgentWorkitemCount       int64                         `json:"agentWorkitemCount"`
	IdentifiedCompletedCount int                           `json:"identifiedCompletedCount"`
	InferredAssignmentCount  int                           `json:"inferredAssignmentCount"`
	Exclusions               map[string]int                `json:"exclusions"`
	Available                bool                          `json:"available"`
	GeneratedAt              string                        `json:"generatedAt,omitempty"`
	DataThrough              string                        `json:"dataThrough,omitempty"`
	RefreshTriggered         bool                          `json:"refreshTriggered"`
	SampleSize               int                           `json:"sampleSize"`
	Average                  *ParticipationDurationSummary `json:"average"`
	P90                      *ParticipationP90Workitem     `json:"p90"`
	Trend                    []ParticipationTrendEntry     `json:"trend"`
	AverageTotalMinutes      *int                          `json:"averageTotalMinutes"`
	RealtimeTail             bool                          `json:"realtimeTail"`
}

type ParticipationDurationSummary struct {
	HumanShare           *float64 `json:"humanShare"`
	TotalDurationSeconds int64    `json:"totalDurationSeconds"`
	HumanDurationSeconds int64    `json:"humanDurationSeconds"`
	AgentDurationSeconds int64    `json:"agentDurationSeconds"`
}

type ParticipationP90Workitem struct {
	WorkitemID           int64  `json:"workitemId"`
	Title                string `json:"title"`
	CompletedAt          string `json:"completedAt"`
	TotalDurationSeconds int64  `json:"totalDurationSeconds"`
	HumanDurationSeconds int64  `json:"humanDurationSeconds"`
	AgentDurationSeconds int64  `json:"agentDurationSeconds"`
}

type ParticipationTrendEntry struct {
	SampleSize          int      `json:"sampleSize"`
	HumanShare          *float64 `json:"humanShare"`
	Label               string   `json:"label"`
	AverageTotalSeconds int64    `json:"averageTotalSeconds"`
	AverageHumanSeconds int64    `json:"averageHumanSeconds"`
	AverageAgentSeconds int64    `json:"averageAgentSeconds"`
}

type HumanAgentSlowTailVO struct {
	Items []ParticipationP90Workitem `json:"items"`
}

type DeliveryOverviewVO struct {
	StartDate   string                    `json:"startDate"`
	EndDate     string                    `json:"endDate"`
	Timezone    string                    `json:"timezone"`
	DataThrough string                    `json:"dataThrough"`
	DaysInRange int                       `json:"daysInRange"`
	Created     DeliveryOverviewCreated   `json:"created"`
	Delivered   DeliveryOverviewDelivered `json:"delivered"`
}

type DeliveryOverviewDailyCount struct {
	Date  string `json:"date"`
	Count int64  `json:"count"`
}

type DeliveryOverviewCreated struct {
	Count int64                        `json:"count"`
	Daily []DeliveryOverviewDailyCount `json:"daily"`
}

type DeliveryOverviewPeriod struct {
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
	Count     int64  `json:"count"`
}

type DeliveryOverviewDelivered struct {
	Count         int64                        `json:"count"`
	Daily         []DeliveryOverviewDailyCount `json:"daily"`
	DailyAverage  float64                      `json:"dailyAverage"`
	Previous      DeliveryOverviewPeriod       `json:"previous"`
	ChangePercent *float64                     `json:"changePercent"`
}

type CreatedWorkitemVO struct {
	ID             int64   `json:"id"`
	Title          string  `json:"title"`
	StatusName     *string `json:"statusName"`
	StatusLabelKey *string `json:"statusLabelKey"`
	StatusCategory *string `json:"statusCategory"`
	Priority       int     `json:"priority"`
	CreatedAt      string  `json:"createdAt"`
}

type PendingWorkitemVO struct {
	ID             int64   `json:"id"`
	Title          string  `json:"title"`
	StatusName     *string `json:"statusName"`
	StatusLabelKey *string `json:"statusLabelKey"`
	StatusCategory string  `json:"statusCategory"`
	Priority       int     `json:"priority"`
	Reason         string  `json:"reason"`
	GmtModified    string  `json:"gmtModified"`
}

type MemberDeliveryCountsVO struct {
	MemberID        *int64 `json:"memberId"`
	Created         int64  `json:"created"`
	Total           int64  `json:"total"`
	Completed       int64  `json:"completed"`
	InProgress      int64  `json:"inProgress"`
	NotStarted      int64  `json:"notStarted"`
	PendingDecision int64  `json:"pendingDecision"`
	Requirements    int64  `json:"requirements"`
}

func (c *MemberDeliveryCountsVO) add(o MemberDeliveryCountsVO) {
	c.Created += o.Created
	c.Total += o.Total
	c.Completed += o.Completed
	c.InProgress += o.InProgress
	c.NotStarted += o.NotStarted
	c.PendingDecision += o.PendingDecision
	c.Requirements += o.Requirements
}

type MemberDeliveryMemberVO struct {
	MemberDeliveryCountsVO
	MemberName     string  `json:"memberName"`
	MemberNameKind *string `json:"memberNameKind,omitempty"`
}

type MemberDeliveryReportVO struct {
	StartDate string                 `json:"startDate"`
	EndDate   string                 `json:"endDate"`
	Timezone  string                 `json:"timezone"`
	Summary   MemberDeliveryCountsVO `json:"summary"`
	Members   []MemberDeliveryMemberVO `json:"members"`
}

type RequirementDurationStatsVO struct {
	AverageDurationSeconds *int64   `json:"averageDurationSeconds"`
	MedianDurationSeconds  *int64   `json:"medianDurationSeconds"`
	ValidSampleCount       int      `json:"validSampleCount"`
	MissingSampleCount     int      `json:"missingSampleCount"`
	MetTargetCount         *int     `json:"metTargetCount"`
	GoalRatio              *float64 `json:"goalRatio"`
}

type RequirementPeriodVO struct {
	StartDate      string `json:"startDate"`
	EndDate        string `json:"endDate"`
	DeliveredCount int64  `json:"deliveredCount"`
}

type RequirementSummaryVO struct {
	RequirementDurationStatsVO
	DeliveredCount int64               `json:"deliveredCount"`
	Previous       RequirementPeriodVO `json:"previous"`
	ChangePercent  *float64            `json:"changePercent"`
}

type RequirementWeekVO struct {
	RequirementDurationStatsVO
	WeekStart      string `json:"weekStart"`
	WeekEnd        string `json:"weekEnd"`
	CoveredFrom    string `json:"coveredFrom"`
	CoveredTo      string `json:"coveredTo"`
	Partial        bool   `json:"partial"`
	DeliveredCount int64  `json:"deliveredCount"`
}

type RequirementSampleVO struct {
	WorkitemID        int64   `json:"workitemId"`
	Title             string  `json:"title"`
	DeliveredAt       string  `json:"deliveredAt"`
	DeliveryStartedAt *string `json:"deliveryStartedAt"`
	DurationSeconds   *int64  `json:"durationSeconds"`
	MetTarget         *bool   `json:"metTarget"`
	MissingReason     *string `json:"missingReason"`
}

type RequirementDeliveryVO struct {
	StartDate   string                `json:"startDate"`
	EndDate     string                `json:"endDate"`
	Timezone    string                `json:"timezone"`
	DataThrough string                `json:"dataThrough"`
	TargetHours *int64                `json:"targetHours"`
	Summary     RequirementSummaryVO  `json:"summary"`
	Weeks       []RequirementWeekVO   `json:"weeks"`
	Samples     []RequirementSampleVO `json:"samples"`
}

func (e *Engine) registerInsightsRoutes(reg *registry.Registry) {
	handlePhase8(reg, "insights.DeliveryOverviewController.get:GET:/api/insights/delivery-overview", http.MethodGet, "/api/insights/delivery-overview", e.handleDeliveryOverviewGet)
	handlePhase8(reg, "insights.DeliveryOverviewController.created:GET:/api/insights/delivery-overview/created", http.MethodGet, "/api/insights/delivery-overview/created", e.handleDeliveryOverviewCreated)
	handlePhase8(reg, "insights.DeliveryOverviewController.pending:GET:/api/insights/delivery-overview/pending", http.MethodGet, "/api/insights/delivery-overview/pending", e.handleDeliveryOverviewPending)

	handlePhase8(reg, "insights.InsightsController.getMetrics:GET:/api/insights/metrics", http.MethodGet, "/api/insights/metrics", e.handleInsightsGetMetrics)
	handlePhase8(reg, "insights.InsightsController.getAudit:GET:/api/insights/audit", http.MethodGet, "/api/insights/audit", e.handleInsightsGetAudit)
	handlePhase8(reg, "insights.InsightsController.getWorkers:GET:/api/insights/workers", http.MethodGet, "/api/insights/workers", e.handleInsightsGetWorkers)
	handlePhase8(reg, "insights.InsightsController.backfillUsage:POST:/api/insights/usage/backfill", http.MethodPost, "/api/insights/usage/backfill", e.handleInsightsBackfillUsage)
	handlePhase8(reg, "insights.InsightsController.getParticipation:GET:/api/insights/human-agent-participation", http.MethodGet, "/api/insights/human-agent-participation", e.handleInsightsGetParticipation)
	handlePhase8(reg, "insights.InsightsController.getSlowTail:GET:/api/insights/human-agent-participation/slowest", http.MethodGet, "/api/insights/human-agent-participation/slowest", e.handleInsightsGetSlowTail)
	handlePhase8(reg, "insights.InsightsController.forceRefreshParticipation:POST:/api/insights/human-agent-participation/refresh", http.MethodPost, "/api/insights/human-agent-participation/refresh", e.handleInsightsForceRefreshParticipation)

	handlePhase8(reg, "insights.MemberDeliveryController.get:GET:/api/insights/member-delivery", http.MethodGet, "/api/insights/member-delivery", e.handleMemberDeliveryGet)
	handlePhase8(reg, "insights.RequirementDeliveryController.get:GET:/api/insights/requirement-delivery", http.MethodGet, "/api/insights/requirement-delivery", e.handleRequirementDeliveryGet)
}

func daysFromInsightsRange(tr string) int {
	switch strings.TrimSpace(tr) {
	case "7d":
		return 7
	case "90d":
		return 90
	default:
		return 30
	}
}

func (e *Engine) handleInsightsGetMetrics(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看洞察")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	workerID := httpx.QueryInt64Ptr(r, "worker_id")
	timeRange := strings.TrimSpace(r.URL.Query().Get("time_range"))
	if timeRange == "" {
		timeRange = "30d"
	}
	days := daysFromInsightsRange(timeRange)
	since := time.Now().UTC().AddDate(0, 0, -days)
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID

	totalTokens, usageWIs, tokenTrend := e.queryTokenStats(ctx, wsID, since, workerID)
	totalTasks, completedTasks := e.queryInsightsWorkitemCounts(ctx, wsID, since)
	totalCredits := e.queryTotalCredits(ctx, wsID, since, workerID).Rescale(4)
	creditUsageWIs := e.queryCreditUsageWorkitemCount(ctx, wsID, since, workerID)
	creditsTrend := e.queryDailyCreditsTrend(ctx, wsID, since, workerID)
	workerCosts := e.queryWorkerCredits(ctx, wsID, since, workerID)
	bySourceMap := e.queryCreditsBySource(ctx, wsID, since, workerID)

	bySource := make([]InsightCreditSource, 0)
	for _, src := range insightsSourceOrder {
		if cred, ok := bySourceMap[src]; ok && cred.Sign() > 0 {
			bySource = append(bySource, InsightCreditSource{Source: src, Credits: cred.Rescale(4)})
		}
	}

	var avgTokensPerTask int64
	if usageWIs > 0 {
		avgTokensPerTask = totalTokens / int64(usageWIs)
	}
	var dailyAvg int64
	if days > 0 {
		dailyAvg = totalTokens / int64(days)
	}
	avgCreditsPerTask := ZeroDecimal(2)
	if creditUsageWIs > 0 {
		avgCreditsPerTask = totalCredits.DivInt64(int64(creditUsageWIs), 2)
	}
	dailyAvgCredits := ZeroDecimal(2)
	if days > 0 {
		dailyAvgCredits = totalCredits.DivInt64(int64(days), 2)
	}

	compRate := 0.0
	if totalTasks > 0 {
		compRate = round1(float64(completedTasks) / float64(totalTasks) * 100.0)
	}
	avgDur, firstPass, totalDispatches, retryDispatches, blockedDispatches := e.queryInsightsDispatchStats(ctx, wsID, since, workerID)

	succRate := 100.0
	if totalDispatches > 0 {
		succRate = round1(float64(firstPass) / float64(totalDispatches) * 100.0)
	}

	highRisk, totalAudit, auditBlocks := e.queryInsightsSecurityStats(ctx, wsID, since)
	complianceRate := 100.0
	if totalAudit > 0 {
		complianceRate = round1(float64(totalAudit-highRisk) / float64(totalAudit) * 100.0)
	}

	vo := InsightMetricsVO{
		Cost: InsightCostMetricsVO{
			TotalTokens:       totalTokens,
			AvgTokensPerTask:  avgTokensPerTask,
			DailyAvg:          dailyAvg,
			Trend:             tokenTrend,
			TotalCredits:      totalCredits,
			AvgCreditsPerTask: avgCreditsPerTask,
			DailyAvgCredits:   dailyAvgCredits,
			CreditsTrend:      creditsTrend,
			ByWorker:          workerCosts,
			BySource:          bySource,
		},
		Efficiency: InsightEfficiencyMetricsVO{
			CompletionRate:     compRate,
			TotalTasks:         totalTasks,
			CompletedTasks:     completedTasks,
			AvgDurationMinutes: avgDur,
			Trend:              repeatInt(7, int(math.Round(compRate))),
		},
		Stability: InsightStabilityMetricsVO{
			SuccessRate:  succRate,
			RetryCount:   retryDispatches,
			BlockedCount: blockedDispatches,
			Trend:        repeatInt(7, int(math.Round(succRate))),
		},
		Security: InsightSecurityMetricsVO{
			HighRiskOps:    highRisk,
			ComplianceRate: complianceRate,
			AuditBlocks:    auditBlocks,
			Trend:          repeatInt(7, highRisk),
		},
	}
	result.WriteOK(w, vo)
}

func repeatInt(n, val int) []int {
	s := make([]int, n)
	for i := range s {
		s[i] = val
	}
	return s
}

func (e *Engine) queryTotalCredits(ctx context.Context, tenantID int64, since time.Time, agentID *int64) FixedDecimal {
	sum := ZeroDecimal(4)
	for _, tbl := range []string{"dispatch_ai_usage", "agent_conversation_usage"} {
		q := fmt.Sprintf(`SELECT credits, usage_at FROM %s WHERE tenant_id = ?`, tbl)
		args := []any{tenantID}
		if agentID != nil {
			q += ` AND agent_id = ?`
			args = append(args, *agentID)
		}
		rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var cred sql.NullString
			var uStr string
			if err := rows.Scan(&cred, &uStr); err != nil {
				continue
			}
			ut, ok := parseDBTime(uStr)
			if !ok || ut.Before(since) {
				continue
			}
			sum = sum.Add(scanNullDecimal(cred, 4)).Rescale(4)
		}
		_ = rows.Close()
	}
	return sum
}

func (e *Engine) queryCreditUsageWorkitemCount(ctx context.Context, tenantID int64, since time.Time, agentID *int64) int {
	wiSet := make(map[int64]bool)
	for _, spec := range []struct {
		tbl     string
		notNull bool
	}{
		{tbl: "dispatch_ai_usage", notNull: false},
		{tbl: "agent_conversation_usage", notNull: true},
	} {
		q := fmt.Sprintf(`SELECT workitem_id, usage_at FROM %s WHERE tenant_id = ?`, spec.tbl)
		if spec.notNull {
			q += ` AND workitem_id IS NOT NULL`
		}
		args := []any{tenantID}
		if agentID != nil {
			q += ` AND agent_id = ?`
			args = append(args, *agentID)
		}
		rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var wid sql.NullInt64
			var uStr string
			if err := rows.Scan(&wid, &uStr); err != nil || !wid.Valid {
				continue
			}
			if ut, ok := parseDBTime(uStr); ok && !ut.Before(since) {
				wiSet[wid.Int64] = true
			}
		}
		_ = rows.Close()
	}
	return len(wiSet)
}

func (e *Engine) queryCreditsBySource(ctx context.Context, tenantID int64, since time.Time, agentID *int64) map[string]FixedDecimal {
	res := make(map[string]FixedDecimal)
	add := func(src string, val FixedDecimal) {
		if existing, ok := res[src]; ok {
			res[src] = existing.Add(val).Rescale(4)
		} else {
			res[src] = val.Rescale(4)
		}
	}

	q1 := `SELECT credits, usage_at FROM dispatch_ai_usage WHERE tenant_id = ?`
	args1 := []any{tenantID}
	if agentID != nil {
		q1 += ` AND agent_id = ?`
		args1 = append(args1, *agentID)
	}
	if rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q1, args1...); err == nil {
		for rows.Next() {
			var cred sql.NullString
			var uStr string
			if err := rows.Scan(&cred, &uStr); err == nil {
				if ut, ok := parseDBTime(uStr); ok && !ut.Before(since) {
					add("DISPATCH", scanNullDecimal(cred, 4))
				}
			}
		}
		_ = rows.Close()
	}

	q2 := `SELECT channel, credits, usage_at FROM agent_conversation_usage WHERE tenant_id = ?`
	args2 := []any{tenantID}
	if agentID != nil {
		q2 += ` AND agent_id = ?`
		args2 = append(args2, *agentID)
	}
	if rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q2, args2...); err == nil {
		for rows.Next() {
			var ch string
			var cred sql.NullString
			var uStr string
			if err := rows.Scan(&ch, &cred, &uStr); err == nil {
				if ut, ok := parseDBTime(uStr); ok && !ut.Before(since) {
					src := "OTHER_CONVERSATION"
					switch ch {
					case "WORKITEM_CLARIFICATION":
						src = "WORKITEM_CLARIFICATION"
					case "PLATFORM_ASSISTANT":
						src = "PLATFORM_ASSISTANT"
					case "DINGTALK", "FEISHU":
						src = "IM"
					}
					add(src, scanNullDecimal(cred, 4))
				}
			}
		}
		_ = rows.Close()
	}
	return res
}

func (e *Engine) queryTokenStats(ctx context.Context, tenantID int64, since time.Time, agentID *int64) (int64, int, []int) {
	q := `SELECT workitem_id, total_tokens, usage_at FROM dispatch_ai_usage WHERE tenant_id = ?`
	args := []any{tenantID}
	if agentID != nil {
		q += ` AND agent_id = ?`
		args = append(args, *agentID)
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return 0, 0, repeatInt(7, 0)
	}
	defer rows.Close()

	var totalTokens int64
	wiSet := make(map[int64]bool)
	byDay := make(map[string]int)
	for rows.Next() {
		var wid, toks int64
		var uStr string
		if err := rows.Scan(&wid, &toks, &uStr); err != nil {
			continue
		}
		ut, ok := parseDBTime(uStr)
		if !ok || ut.Before(since) {
			continue
		}
		totalTokens += toks
		wiSet[wid] = true
		dayKey := localDateOfTime(ut).String()
		byDay[dayKey] += int(toks)
	}
	if len(byDay) == 0 {
		return totalTokens, len(wiSet), repeatInt(7, 0)
	}
	days := make([]string, 0, len(byDay))
	for d := range byDay {
		days = append(days, d)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(days)))
	if len(days) > 7 {
		days = days[:7]
	}
	trend := make([]int, len(days))
	for i, d := range days {
		trend[i] = byDay[d]
	}
	return totalTokens, len(wiSet), trend
}

func (e *Engine) queryDailyCreditsTrend(ctx context.Context, tenantID int64, since time.Time, agentID *int64) []FixedDecimal {
	byDay := make(map[string]FixedDecimal)
	for _, tbl := range []string{"dispatch_ai_usage", "agent_conversation_usage"} {
		q := fmt.Sprintf(`SELECT credits, usage_at FROM %s WHERE tenant_id = ?`, tbl)
		args := []any{tenantID}
		if agentID != nil {
			q += ` AND agent_id = ?`
			args = append(args, *agentID)
		}
		rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var cred sql.NullString
			var uStr string
			if err := rows.Scan(&cred, &uStr); err == nil {
				if ut, ok := parseDBTime(uStr); ok && !ut.Before(since) {
					dayKey := localDateOfTime(ut).String()
					v := scanNullDecimal(cred, 4)
					if cur, exists := byDay[dayKey]; exists {
						byDay[dayKey] = cur.Add(v).Rescale(4)
					} else {
						byDay[dayKey] = v
					}
				}
			}
		}
		_ = rows.Close()
	}
	if len(byDay) == 0 {
		out := make([]FixedDecimal, 7)
		for i := range out {
			out[i] = ZeroDecimal(0)
		}
		return out
	}
	days := make([]string, 0, len(byDay))
	for d := range byDay {
		days = append(days, d)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(days)))
	if len(days) > 7 {
		days = days[:7]
	}
	out := make([]FixedDecimal, len(days))
	for i, d := range days {
		out[i] = byDay[d]
	}
	return out
}

func (e *Engine) queryWorkerCredits(ctx context.Context, tenantID int64, since time.Time, agentID *int64) []InsightWorkerCostVO {
	type workerAcc struct {
		credits     FixedDecimal
		convCredits FixedDecimal
	}
	byAgent := make(map[int64]*workerAcc)
	getAcc := func(aid int64) *workerAcc {
		if a, ok := byAgent[aid]; ok {
			return a
		}
		a := &workerAcc{credits: ZeroDecimal(4), convCredits: ZeroDecimal(4)}
		byAgent[aid] = a
		return a
	}

	for _, spec := range []struct {
		tbl    string
		isConv bool
	}{
		{tbl: "dispatch_ai_usage", isConv: false},
		{tbl: "agent_conversation_usage", isConv: true},
	} {
		q := fmt.Sprintf(`SELECT agent_id, credits, usage_at FROM %s WHERE tenant_id = ? AND agent_id IS NOT NULL`, spec.tbl)
		args := []any{tenantID}
		if agentID != nil {
			q += ` AND agent_id = ?`
			args = append(args, *agentID)
		}
		rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var aid int64
			var cred sql.NullString
			var uStr string
			if err := rows.Scan(&aid, &cred, &uStr); err == nil {
				if ut, ok := parseDBTime(uStr); ok && !ut.Before(since) {
					v := scanNullDecimal(cred, 4)
					acc := getAcc(aid)
					acc.credits = acc.credits.Add(v).Rescale(4)
					if spec.isConv {
						acc.convCredits = acc.convCredits.Add(v).Rescale(4)
					}
				}
			}
		}
		_ = rows.Close()
	}

	if len(byAgent) == 0 {
		return make([]InsightWorkerCostVO, 0)
	}
	agentNames := make(map[int64]string)
	if aRows, err := e.d.Store.Conn(ctx).QueryContext(ctx, `SELECT id, name FROM agent WHERE tenant_id = ? AND is_deleted = 0`, tenantID); err == nil {
		for aRows.Next() {
			var id int64
			var name string
			if err := aRows.Scan(&id, &name); err == nil {
				agentNames[id] = name
			}
		}
		_ = aRows.Close()
	}

	aids := make([]int64, 0, len(byAgent))
	for aid := range byAgent {
		aids = append(aids, aid)
	}
	sort.Slice(aids, func(i, j int) bool { return aids[i] < aids[j] })

	out := make([]InsightWorkerCostVO, 0)
	for _, aid := range aids {
		acc := byAgent[aid]
		if acc.credits.Sign() <= 0 {
			continue
		}
		var namePtr *string
		if n, ok := agentNames[aid]; ok {
			nCopy := n
			namePtr = &nCopy
		}
		out = append(out, InsightWorkerCostVO{
			AgentID:             aid,
			AgentName:           namePtr,
			Credits:             acc.credits,
			ConversationCredits: acc.convCredits,
		})
	}
	return out
}

func (e *Engine) queryInsightsWorkitemCounts(ctx context.Context, tenantID int64, since time.Time) (total int, completed int) {
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx,
		`SELECT w.gmt_create, COALESCE(sn.category, '')
		 FROM workitem w
		 LEFT JOIN status_node sn ON w.status_node_id = sn.id
		 WHERE w.tenant_id = ? AND w.is_deleted = 0`, tenantID,
	)
	if err != nil {
		return 0, 0
	}
	defer rows.Close()
	for rows.Next() {
		var cStr, cat string
		if err := rows.Scan(&cStr, &cat); err != nil {
			continue
		}
		if ct, ok := parseDBTime(cStr); ok && !ct.Before(since) {
			total++
			if cat == "DONE" {
				completed++
			}
		}
	}
	return total, completed
}

func (e *Engine) queryInsightsDispatchStats(ctx context.Context, tenantID int64, since time.Time, agentID *int64) (avgDur, firstPass, total, retries, blocked int) {
	q := `SELECT status, attempt, gmt_create, gmt_modified FROM dispatch WHERE tenant_id = ? AND is_deleted = 0`
	args := []any{tenantID}
	if agentID != nil {
		q += ` AND agent_id = ?`
		args = append(args, *agentID)
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return 0, 0, 0, 0, 0
	}
	defer rows.Close()
	var succCount, sumMins int
	for rows.Next() {
		var st, cStr, mStr string
		var attempt int
		if err := rows.Scan(&st, &attempt, &cStr, &mStr); err != nil {
			continue
		}
		ct, ok := parseDBTime(cStr)
		if !ok || ct.Before(since) {
			continue
		}
		total++
		if attempt > 0 {
			retries++
		}
		switch st {
		case "SUCCEEDED":
			succCount++
			if attempt == 0 {
				firstPass++
			}
			if mt, okM := parseDBTime(mStr); okM {
				sumMins += int(mt.Sub(ct) / time.Minute)
			}
		case "FAILED", "TIMEOUT":
			blocked++
		}
	}
	if succCount > 0 {
		avgDur = sumMins / succCount
	}
	return avgDur, firstPass, total, retries, blocked
}

func (e *Engine) queryInsightsSecurityStats(ctx context.Context, tenantID int64, since time.Time) (highRisk, total, blocks int) {
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx,
		`SELECT action, gmt_create FROM audit_log WHERE tenant_id = ?`, tenantID,
	)
	if err != nil {
		return 0, 0, 0
	}
	defer rows.Close()
	for rows.Next() {
		var action, cStr string
		if err := rows.Scan(&action, &cStr); err != nil {
			continue
		}
		if ct, ok := parseDBTime(cStr); ok && !ct.Before(since) {
			total++
			switch action {
			case "DELETE", "FORCE_PUBLISH", "ROLE_CHANGE", "PERMISSION_GRANT":
				highRisk++
			case "BLOCK", "REJECT", "DENY":
				blocks++
			}
		}
	}
	return highRisk, total, blocks
}

func auditRiskLevel(action string) string {
	switch action {
	case "DELETE", "FORCE_PUBLISH", "ROLE_CHANGE":
		return "high"
	case "UPDATE", "REJECT", "RETRY":
		return "medium"
	default:
		return "low"
	}
}

func (e *Engine) handleInsightsGetAudit(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看洞察")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	page := httpx.QueryInt(r, "page", 1)
	if page < 1 {
		page = 1
	}
	pageSize := httpx.QueryInt(r, "page_size", 50)
	if pageSize < 1 {
		pageSize = 50
	}
	riskLevel := strings.TrimSpace(r.URL.Query().Get("risk_level"))
	workerID := httpx.QueryInt64Ptr(r, "worker_id")
	timeRange := strings.TrimSpace(r.URL.Query().Get("time_range"))
	if timeRange == "" {
		timeRange = "30d"
	}
	since := time.Now().UTC().AddDate(0, 0, -daysFromInsightsRange(timeRange))

	ctx := r.Context()
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx,
		`SELECT al.id, al.actor_id, al.action, al.target_type, al.target_id, al.detail_json, al.gmt_create,
		        a.id, a.name, u.username, u.nickname
		 FROM audit_log al
		 LEFT JOIN agent a ON al.actor_id = a.id AND al.tenant_id = a.tenant_id
		 LEFT JOIN user u ON al.actor_id = u.id AND u.is_deleted = 0
		 WHERE al.tenant_id = ?`, p.CurrentWorkspaceID,
	)
	if err != nil {
		result.WriteOK(w, InsightAuditPageVO{Items: make([]InsightAuditItemVO, 0), Total: 0})
		return
	}
	defer rows.Close()

	type parsedItem struct {
		vo      InsightAuditItemVO
		created time.Time
		id      int64
	}
	var all []parsedItem
	for rows.Next() {
		var id int64
		var actorID, targetID, agentRowID sql.NullInt64
		var action, cStr string
		var targetType, detailJSON, agentName, username, nickname sql.NullString
		if err := rows.Scan(&id, &actorID, &action, &targetType, &targetID, &detailJSON, &cStr, &agentRowID, &agentName, &username, &nickname); err != nil {
			continue
		}
		ct, ok := parseDBTime(cStr)
		if !ok || ct.Before(since) {
			continue
		}
		rl := auditRiskLevel(action)
		if riskLevel != "" && rl != riskLevel {
			continue
		}

		var detailMap map[string]any
		if detailJSON.Valid && strings.TrimSpace(detailJSON.String) != "" {
			_ = json.Unmarshal([]byte(detailJSON.String), &detailMap)
		}
		actorTypeRaw := ""
		summaryRaw := ""
		if detailMap != nil {
			if at, ok := detailMap["actorType"].(string); ok {
				actorTypeRaw = at
			}
			if sm, ok := detailMap["summary"].(string); ok {
				summaryRaw = sm
			}
		}

		if workerID != nil {
			effActorType := actorTypeRaw
			if effActorType == "" {
				effActorType = "HUMAN"
			}
			if !agentRowID.Valid || agentRowID.Int64 != *workerID || effActorType != "AGENT" {
				continue
			}
		}

		isHuman := actorTypeRaw == "HUMAN" || (actorTypeRaw == "" && !agentRowID.Valid)
		opType := "AGENT"
		var workerName string
		if isHuman {
			opType = "HUMAN"
			if nickname.Valid && strings.TrimSpace(nickname.String) != "" {
				workerName = nickname.String
			} else if username.Valid && strings.TrimSpace(username.String) != "" {
				workerName = username.String
			} else {
				workerName = fmt.Sprintf("user-%d", actorID.Int64)
			}
		} else {
			if agentName.Valid && strings.TrimSpace(agentName.String) != "" {
				workerName = agentName.String
			} else {
				workerName = fmt.Sprintf("agent-%d", actorID.Int64)
			}
		}

		detail := summaryRaw
		if detail == "" {
			detail = fmt.Sprintf("%s#%d", targetType.String, targetID.Int64)
		}
		all = append(all, parsedItem{
			vo: InsightAuditItemVO{
				Timestamp:    formatShanghaiDateTime(ct),
				Worker:       workerName,
				OperatorType: opType,
				EventType:    action,
				Detail:       detail,
				RiskLevel:    rl,
			},
			created: ct,
			id:      id,
		})
	}

	sort.SliceStable(all, func(i, j int) bool {
		if !all[i].created.Equal(all[j].created) {
			return all[i].created.After(all[j].created)
		}
		return all[i].id > all[j].id
	})

	total := int64(len(all))
	offset := (page - 1) * pageSize
	items := make([]InsightAuditItemVO, 0)
	if offset < len(all) {
		end := offset + pageSize
		if end > len(all) {
			end = len(all)
		}
		for _, it := range all[offset:end] {
			items = append(items, it.vo)
		}
	}
	result.WriteOK(w, InsightAuditPageVO{Items: items, Total: total})
}

func (e *Engine) handleInsightsGetWorkers(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看洞察")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	rows, err := e.d.Store.Conn(r.Context()).QueryContext(
		r.Context(),
		`SELECT a.id, a.name
		 FROM agent a
		 WHERE a.tenant_id = ? AND a.is_deleted = 0
		   AND (
		     EXISTS (SELECT 1 FROM dispatch d WHERE d.agent_id = a.id AND d.tenant_id = a.tenant_id AND d.is_deleted = 0)
		     OR EXISTS (SELECT 1 FROM agent_conversation_usage u WHERE u.agent_id = a.id AND u.tenant_id = a.tenant_id)
		   )
		 ORDER BY a.name ASC`,
		p.CurrentWorkspaceID,
	)
	out := make([]InsightWorkerVO, 0)
	if err != nil {
		result.WriteOK(w, out)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err == nil {
			out = append(out, InsightWorkerVO{ID: strconv.FormatInt(id, 10), Name: name})
		}
	}
	result.WriteOK(w, out)
}

func (e *Engine) handleInsightsBackfillUsage(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_WRITE", "回填AI用量数据")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	res := e.backfillUsageArtifacts(r.Context(), p.CurrentWorkspaceID)
	result.WriteOK(w, res)
}

type rawUsageEntry struct {
	Provider         string   `json:"provider"`
	Model            string   `json:"model"`
	StepID           string   `json:"stepId"`
	InputTokens      int64    `json:"inputTokens"`
	OutputTokens     int64    `json:"outputTokens"`
	CacheReadTokens  int64    `json:"cacheReadTokens"`
	CacheWriteTokens int64    `json:"cacheWriteTokens"`
	ReasoningTokens  int64    `json:"reasoningTokens"`
	Credits          *float64 `json:"credits"`
}

func (e *Engine) backfillUsageArtifacts(ctx context.Context, tenantID int64) DispatchAiUsageBackfillResult {
	var out DispatchAiUsageBackfillResult
	if e.d.Storage == nil {
		return out
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, workitem_id, dispatch_id, name, oss_ref, size, gmt_create
		 FROM artifact
		 WHERE tenant_id = ?
		 ORDER BY id ASC`,
		tenantID,
	)
	if err != nil {
		return out
	}
	type artRow struct {
		id, workitemID int64
		dispatchID     sql.NullInt64
		name, ossRef   string
		size           sql.NullInt64
		gmtCreate      string
	}
	var artifacts []artRow
	for rows.Next() {
		var a artRow
		if err := rows.Scan(&a.id, &a.workitemID, &a.dispatchID, &a.name, &a.ossRef, &a.size, &a.gmtCreate); err == nil {
			normName := strings.ReplaceAll(a.name, "\\", "/")
			if normName == "observability/usage.json" || strings.HasSuffix(normName, "/observability/usage.json") {
				artifacts = append(artifacts, a)
			}
		}
	}
	_ = rows.Close()

	for _, art := range artifacts {
		out.Scanned++
		if art.size.Valid && art.size.Int64 > (50<<20) {
			out.Skipped++
			continue
		}
		if !art.dispatchID.Valid || art.workitemID <= 0 {
			out.Skipped++
			continue
		}
		rawBytes, err := e.d.Storage.Get(art.ossRef)
		if err != nil || len(rawBytes) == 0 {
			out.Skipped++
			continue
		}
		entries, parseErr := parseBackfillUsageEntries(rawBytes)
		if parseErr != nil {
			out.Failed++
			continue
		}
		if len(entries) == 0 {
			out.Skipped++
			continue
		}

		var dispTenantID, dispWorkitemID, dispAgentID int64
		var dispExecutorID sql.NullInt64
		err = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT tenant_id, workitem_id, agent_id, executor_id FROM dispatch WHERE id = ?`,
			art.dispatchID.Int64,
		).Scan(&dispTenantID, &dispWorkitemID, &dispAgentID, &dispExecutorID)
		if err != nil || dispTenantID != tenantID {
			out.Skipped++
			continue
		}

		usageAt := art.gmtCreate
		if strings.TrimSpace(usageAt) == "" {
			usageAt = nowMillisStr()
		}
		failedWrite := false
		for _, entry := range entries {
			if err := e.upsertDispatchUsage(ctx, tenantID, dispWorkitemID, art.dispatchID.Int64, dispAgentID, dispExecutorID, art.id, entry, usageAt); err != nil {
				failedWrite = true
				break
			}
		}
		if failedWrite {
			out.Failed++
		} else {
			out.Succeeded++
		}
	}
	return out
}

func parseBackfillUsageEntries(data []byte) ([]rawUsageEntry, error) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return nil, nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var arr []rawUsageEntry
		if err := json.Unmarshal(data, &arr); err != nil {
			return nil, err
		}
		return arr, nil
	}
	var wrapper struct {
		Usage   []rawUsageEntry `json:"usage"`
		Entries []rawUsageEntry `json:"entries"`
	}
	if err := json.Unmarshal(data, &wrapper); err != nil {
		return nil, err
	}
	if len(wrapper.Usage) > 0 {
		return wrapper.Usage, nil
	}
	return wrapper.Entries, nil
}

func (e *Engine) upsertDispatchUsage(ctx context.Context, tenantID, workitemID, dispatchID, agentID int64, executorID sql.NullInt64, artifactID int64, entry rawUsageEntry, usageAt string) error {
	provider := strings.TrimSpace(entry.Provider)
	if provider == "" {
		provider = "unknown"
	}
	model := strings.TrimSpace(entry.Model)
	if model == "" {
		model = "unknown"
	}
	nonNeg := func(v int64) int64 {
		if v < 0 {
			return 0
		}
		return v
	}
	inTok := nonNeg(entry.InputTokens)
	outTok := nonNeg(entry.OutputTokens)
	crTok := nonNeg(entry.CacheReadTokens)
	cwTok := nonNeg(entry.CacheWriteTokens)
	rsTok := nonNeg(entry.ReasoningTokens)
	totTok := inTok + outTok + crTok + cwTok + rsTok
	var creditsVal any
	if entry.Credits != nil {
		creditsVal = fmt.Sprintf("%.4f", *entry.Credits)
	}
	rawJSONBytes, _ := json.Marshal(entry)
	var execVal any
	if executorID.Valid {
		execVal = executorID.Int64
	}

	if e.d.Store.Dialect == db.DialectSQLite {
		_, err := e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO dispatch_ai_usage
			 (tenant_id, workitem_id, dispatch_id, agent_id, executor_id, artifact_id, step_id, provider, model,
			  input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens, credits, total_tokens, raw_json, usage_at, gmt_create, gmt_modified)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT(tenant_id, dispatch_id, step_id, provider, model) DO UPDATE SET
			  artifact_id = excluded.artifact_id,
			  input_tokens = excluded.input_tokens,
			  output_tokens = excluded.output_tokens,
			  cache_read_tokens = excluded.cache_read_tokens,
			  cache_write_tokens = excluded.cache_write_tokens,
			  reasoning_tokens = excluded.reasoning_tokens,
			  credits = excluded.credits,
			  total_tokens = excluded.total_tokens,
			  raw_json = excluded.raw_json,
			  gmt_modified = excluded.gmt_modified`,
			tenantID, workitemID, dispatchID, agentID, execVal, artifactID, entry.StepID, provider, model,
			inTok, outTok, crTok, cwTok, rsTok, creditsVal, totTok, string(rawJSONBytes), usageAt, nowMillisStr(), nowMillisStr(),
		)
		return err
	}
	_, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO dispatch_ai_usage
		 (tenant_id, workitem_id, dispatch_id, agent_id, executor_id, artifact_id, step_id, provider, model,
		  input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens, credits, total_tokens, raw_json, usage_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON DUPLICATE KEY UPDATE
		  artifact_id = VALUES(artifact_id),
		  input_tokens = VALUES(input_tokens),
		  output_tokens = VALUES(output_tokens),
		  cache_read_tokens = VALUES(cache_read_tokens),
		  cache_write_tokens = VALUES(cache_write_tokens),
		  reasoning_tokens = VALUES(reasoning_tokens),
		  credits = VALUES(credits),
		  total_tokens = VALUES(total_tokens),
		  raw_json = VALUES(raw_json)`,
		tenantID, workitemID, dispatchID, agentID, execVal, artifactID, entry.StepID, provider, model,
		inTok, outTok, crTok, cwTok, rsTok, creditsVal, totTok, string(rawJSONBytes), usageAt,
	)
	return err
}

// --- Human-Agent Participation & CompletionFactQuery ---

type participationFact struct {
	WorkitemID           int64     `json:"workitemId"`
	Title                string    `json:"title"`
	WorkType             string    `json:"workType"`
	CompletedAt          time.Time `json:"completedAt"`
	CreatedAt            time.Time `json:"createdAt"`
	TotalDurationSeconds int64     `json:"totalDurationSeconds"`
	HumanDurationSeconds int64     `json:"humanDurationSeconds"`
	AgentDurationSeconds int64     `json:"agentDurationSeconds"`
	AgentParticipated    bool      `json:"agentParticipated"`
	InferredAssignment   bool      `json:"inferredAssignment"`
	ExclusionReason      string    `json:"exclusionReason,omitempty"`
	ChainQuality         string    `json:"chainQuality"`
}

type storedParticipationSnapshot struct {
	SchemaVersion int                 `json:"schemaVersion"`
	Caliber       string              `json:"caliber"`
	GeneratedAt   string              `json:"generatedAt"`
	DataThrough   string              `json:"dataThrough"`
	Items         []participationFact `json:"items"`
}

type rawParticipationEvent struct {
	workitemID     int64
	title          string
	workType       string
	eventID        int64
	eventType      string
	toVal          string
	inferredToType string
	detailJSON     string
	eventAt        time.Time
	terminal       bool
}

func (e *Engine) handleInsightsGetParticipation(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看洞察")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	startDate, ok1 := parseLocalDate(r.URL.Query().Get("start_date"))
	endDate, ok2 := parseLocalDate(r.URL.Query().Get("end_date"))
	if !ok1 || !ok2 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	today := todayShanghai()
	if !validParticipationRange(startDate, endDate, today) {
		result.WriteError(w, r, result.NewKeyedError(
			result.ErrParamInvalid.Code,
			"insights.invalid_date_range",
			nil,
			"Invalid date range: start_date must be <= end_date and end_date <= today",
			http.StatusOK,
			nil,
		))
		return
	}
	workType := r.URL.Query().Get("work_type")
	snap := e.ensureParticipationSnapshot(r.Context(), p.CurrentWorkspaceID)
	facts := e.queryCompletionFactsRange(r.Context(), snap, p.CurrentWorkspaceID, startDate, endDate, workType)
	realtimeTail := endDate.Equal(today)

	eligible, avgTot, avgHum, avgAgt, sumHum, sumAgt, p90Fact, trend := summarizeParticipationFacts(facts, startDate, endDate)

	exclusions := make(map[string]int)
	for _, f := range facts {
		if f.ExclusionReason != "" {
			exclusions[f.ExclusionReason]++
		}
	}
	exclTotal := 0
	for _, cnt := range exclusions {
		exclTotal += cnt
	}
	inferredCnt := 0
	var agentWICnt int64
	for _, f := range eligible {
		if f.InferredAssignment {
			inferredCnt++
		}
		if f.AgentParticipated {
			agentWICnt++
		}
	}

	genAt := snap.GeneratedAt
	dataThrough := snap.DataThrough
	if realtimeTail {
		genAt = nowISOInstant()
		dataThrough = today.String()
	}

	avgSummary := &ParticipationDurationSummary{
		HumanShare:           computeHumanShare(sumHum, sumAgt),
		TotalDurationSeconds: avgTot,
		HumanDurationSeconds: avgHum,
		AgentDurationSeconds: avgAgt,
	}

	var p90VO *ParticipationP90Workitem
	if p90Fact != nil {
		item := toP90WorkitemVO(*p90Fact)
		p90VO = &item
	}

	vo := HumanAgentParticipationVO{
		MedianTotalSeconds:       computeMedianSeconds(eligible),
		AgentWorkitemCount:       agentWICnt,
		IdentifiedCompletedCount: len(eligible) + exclTotal,
		InferredAssignmentCount:  inferredCnt,
		Exclusions:               exclusions,
		Available:                true,
		GeneratedAt:              genAt,
		DataThrough:              dataThrough,
		RefreshTriggered:         false,
		SampleSize:               len(eligible),
		Average:                  avgSummary,
		P90:                      p90VO,
		Trend:                    trend,
		AverageTotalMinutes:      averageParticipationMinutes(eligible),
		RealtimeTail:             realtimeTail,
	}
	result.WriteOK(w, vo)
}

func (e *Engine) handleInsightsGetSlowTail(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看洞察")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	startDate, ok1 := parseLocalDate(r.URL.Query().Get("start_date"))
	endDate, ok2 := parseLocalDate(r.URL.Query().Get("end_date"))
	if !ok1 || !ok2 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	today := todayShanghai()
	if !validParticipationRange(startDate, endDate, today) {
		result.WriteError(w, r, result.NewKeyedError(
			result.ErrParamInvalid.Code,
			"insights.invalid_date_range",
			nil,
			"Invalid date range: start_date must be <= end_date and end_date <= today",
			http.StatusOK,
			nil,
		))
		return
	}
	workType := r.URL.Query().Get("work_type")
	snap := e.ensureParticipationSnapshot(r.Context(), p.CurrentWorkspaceID)
	facts := e.queryCompletionFactsRange(r.Context(), snap, p.CurrentWorkspaceID, startDate, endDate, workType)

	eligible := make([]participationFact, 0)
	for _, f := range facts {
		if isEligibleParticipationInRange(f, startDate, endDate) {
			eligible = append(eligible, f)
		}
	}
	sort.SliceStable(eligible, func(i, j int) bool {
		if eligible[i].TotalDurationSeconds != eligible[j].TotalDurationSeconds {
			return eligible[i].TotalDurationSeconds > eligible[j].TotalDurationSeconds
		}
		if !eligible[i].CompletedAt.Equal(eligible[j].CompletedAt) {
			return eligible[i].CompletedAt.After(eligible[j].CompletedAt)
		}
		return eligible[i].WorkitemID > eligible[j].WorkitemID
	})
	if len(eligible) > slowTailSize {
		eligible = eligible[:slowTailSize]
	}
	items := make([]ParticipationP90Workitem, len(eligible))
	for i, f := range eligible {
		items[i] = toP90WorkitemVO(f)
	}
	result.WriteOK(w, HumanAgentSlowTailVO{Items: items})
}

func (e *Engine) handleInsightsForceRefreshParticipation(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_WRITE", "强制刷新人机协作数据")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if e.d.KV != nil {
		e.d.KV.Del(participationTailPrefix + strconv.FormatInt(p.CurrentWorkspaceID, 10))
	}
	dataThrough := todayShanghai().AddDate(0, 0, -1)
	e.refreshParticipationSnapshot(r.Context(), p.CurrentWorkspaceID, dataThrough)
	result.WriteOK[any](w, nil)
}

func validParticipationRange(start, end, today LocalDate) bool {
	if start.After(end) || end.After(today) {
		return false
	}
	return daysBetween(start, end) <= maxParticipationDays
}

func (e *Engine) completionFactAverageMinutes(ctx context.Context, tenantID int64, startInclusive, endInclusive LocalDate) *int {
	if startInclusive.After(endInclusive) {
		return nil
	}
	snap := e.ensureParticipationSnapshot(ctx, tenantID)
	facts := e.queryCompletionFactsRange(ctx, snap, tenantID, startInclusive, endInclusive, "")
	return averageParticipationMinutes(facts)
}

func (e *Engine) ensureParticipationSnapshot(ctx context.Context, tenantID int64) storedParticipationSnapshot {
	key := participationSnapPrefix + strconv.FormatInt(tenantID, 10)
	if e.d.KV != nil {
		if raw, ok := e.d.KV.Get(key); ok && strings.TrimSpace(raw) != "" {
			var snap storedParticipationSnapshot
			if err := json.Unmarshal([]byte(raw), &snap); err == nil && (snap.SchemaVersion == 2 || snap.SchemaVersion == 3) {
				return snap
			}
		}
	}
	dataThrough := todayShanghai().AddDate(0, 0, -1)
	return e.refreshParticipationSnapshot(ctx, tenantID, dataThrough)
}

func (e *Engine) refreshParticipationSnapshot(ctx context.Context, tenantID int64, dataThrough LocalDate) storedParticipationSnapshot {
	cutoff := dataThrough.AddDate(0, 0, 1).StartOfDay()
	events := e.loadParticipationEvents(ctx, tenantID, cutoff, nil)
	facts := reconstructParticipationFacts(events, cutoff)
	e.markParticipationDispatchParticipants(ctx, tenantID, facts, cutoff)

	snap := storedParticipationSnapshot{
		SchemaVersion: 3,
		Caliber:       "COMPLETION_FIRST_DONE",
		GeneratedAt:   nowISOInstant(),
		DataThrough:   dataThrough.String(),
		Items:         facts,
	}
	if e.d.KV != nil {
		if b, err := json.Marshal(snap); err == nil {
			e.d.KV.Set(participationSnapPrefix+strconv.FormatInt(tenantID, 10), string(b), 24*time.Hour)
		}
	}
	return snap
}

func (e *Engine) todayParticipationFacts(ctx context.Context, tenantID int64) []participationFact {
	tailKey := participationTailPrefix + strconv.FormatInt(tenantID, 10)
	if e.d.KV != nil {
		if raw, ok := e.d.KV.Get(tailKey); ok && strings.TrimSpace(raw) != "" {
			var snap storedParticipationSnapshot
			if err := json.Unmarshal([]byte(raw), &snap); err == nil {
				return snap.Items
			}
		}
	}
	today := todayShanghai()
	todayStart := today.StartOfDay()
	now := time.Now().UTC()

	// Find workitem IDs completed between [todayStart, now)
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT w.id, e.gmt_create
		 FROM workitem w
		 JOIN workitem_event e ON e.tenant_id = w.tenant_id AND e.workitem_id = w.id
		 JOIN status_node sn ON sn.template_id = w.template_id AND sn.code = e.to_val
		 WHERE w.tenant_id = ? AND w.is_deleted = 0
		   AND e.event_type = 'STATUS_CHANGE' AND sn.category = 'DONE'`,
		tenantID,
	)
	wiSet := make(map[int64]bool)
	if err == nil {
		for rows.Next() {
			var wid int64
			var evStr string
			if err := rows.Scan(&wid, &evStr); err == nil {
				if et, ok := parseDBTime(evStr); ok && !et.Before(todayStart) && et.Before(now) {
					wiSet[wid] = true
				}
			}
		}
		_ = rows.Close()
	}

	var facts []participationFact
	if len(wiSet) > 0 {
		ids := make([]int64, 0, len(wiSet))
		for id := range wiSet {
			ids = append(ids, id)
		}
		events := e.loadParticipationEvents(ctx, tenantID, now, ids)
		facts = reconstructParticipationFacts(events, now)
		e.markParticipationDispatchParticipants(ctx, tenantID, facts, now)
	} else {
		facts = make([]participationFact, 0)
	}

	if e.d.KV != nil {
		snap := storedParticipationSnapshot{
			SchemaVersion: 3,
			Caliber:       "COMPLETION_FIRST_DONE",
			GeneratedAt:   nowISOInstant(),
			DataThrough:   today.String(),
			Items:         facts,
		}
		if b, err := json.Marshal(snap); err == nil {
			e.d.KV.Set(tailKey, string(b), 60*time.Second)
		}
	}
	return facts
}

func (e *Engine) loadParticipationEvents(ctx context.Context, tenantID int64, cutoffExclusive time.Time, filterWorkitemIDs []int64) []rawParticipationEvent {
	agentIDs := make(map[int64]bool)
	if aRows, err := e.d.Store.Conn(ctx).QueryContext(ctx, `SELECT id FROM agent WHERE tenant_id = ? AND is_deleted = 0`, tenantID); err == nil {
		for aRows.Next() {
			var id int64
			if err := aRows.Scan(&id); err == nil {
				agentIDs[id] = true
			}
		}
		_ = aRows.Close()
	}

	q := `SELECT w.id, w.title, w.work_type, e.id, e.event_type, COALESCE(e.to_val, ''), COALESCE(e.detail_json, ''), e.gmt_create, COALESCE(sn.category, '')
	      FROM workitem w
	      JOIN workitem_event e ON e.tenant_id = w.tenant_id AND e.workitem_id = w.id
	      LEFT JOIN status_node sn ON sn.template_id = w.template_id AND sn.code = e.to_val
	      WHERE w.tenant_id = ? AND w.is_deleted = 0
	        AND e.event_type IN ('CREATE', 'ASSIGN', 'STATUS_CHANGE')`
	args := []any{tenantID}
	if len(filterWorkitemIDs) > 0 {
		q += fmt.Sprintf(` AND w.id IN (%s)`, inPlaceholders(len(filterWorkitemIDs)))
		for _, id := range filterWorkitemIDs {
			args = append(args, id)
		}
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var out []rawParticipationEvent
	for rows.Next() {
		var r rawParticipationEvent
		var evStr, cat string
		if err := rows.Scan(&r.workitemID, &r.title, &r.workType, &r.eventID, &r.eventType, &r.toVal, &r.detailJSON, &evStr, &cat); err != nil {
			continue
		}
		et, ok := parseDBTime(evStr)
		if !ok || !et.Before(cutoffExclusive) {
			continue
		}
		r.eventAt = et
		r.terminal = cat == "DONE"
		if r.eventType == "ASSIGN" && digitsOnlyRe.MatchString(strings.TrimSpace(r.toVal)) {
			if targetID, err := strconv.ParseInt(strings.TrimSpace(r.toVal), 10, 64); err == nil {
				if agentIDs[targetID] {
					r.inferredToType = "AGENT"
				} else {
					r.inferredToType = "HUMAN"
				}
			}
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].workitemID != out[j].workitemID {
			return out[i].workitemID < out[j].workitemID
		}
		if !out[i].eventAt.Equal(out[j].eventAt) {
			return out[i].eventAt.Before(out[j].eventAt)
		}
		return out[i].eventID < out[j].eventID
	})
	return out
}

func reconstructParticipationFacts(rows []rawParticipationEvent, cutoff time.Time) []participationFact {
	var order []int64
	grouped := make(map[int64][]rawParticipationEvent)
	for _, r := range rows {
		if _, exists := grouped[r.workitemID]; !exists {
			order = append(order, r.workitemID)
		}
		grouped[r.workitemID] = append(grouped[r.workitemID], r)
	}
	facts := make([]participationFact, 0, len(order))
	for _, wid := range order {
		evs := grouped[wid]
		if fact, ok := reconstructOneWorkitem(evs, cutoff); ok {
			facts = append(facts, fact)
		} else {
			for _, ev := range evs {
				if ev.eventType == "STATUS_CHANGE" && ev.terminal && ev.eventAt.Before(cutoff) {
					reason := "MISSING_CREATE"
					if len(evs) > 0 && evs[0].eventType == "CREATE" {
						reason = "INVALID_TIMELINE"
					}
					facts = append(facts, participationFact{
						WorkitemID:      ev.workitemID,
						Title:           ev.title,
						WorkType:        ev.workType,
						CompletedAt:     ev.eventAt,
						CreatedAt:       ev.eventAt,
						ExclusionReason: reason,
						ChainQuality:    reason,
					})
					break
				}
			}
		}
	}
	return facts
}

func reconstructOneWorkitem(events []rawParticipationEvent, cutoff time.Time) (participationFact, bool) {
	if len(events) == 0 || events[0].eventType != "CREATE" {
		return participationFact{}, false
	}
	first := events[0]
	createdAt := first.eventAt
	owner := "HUMAN"
	cursor := createdAt
	var agentSecs, humanSecs int64
	foundTerminal := false
	var terminalAt time.Time
	agentParticipated := false
	inferredAssignment := false
	unknownAssignment := false

	for i := 1; i < len(events); i++ {
		e := events[i]
		if e.eventType == "ASSIGN" {
			toType := parseAssignmentDetailType(e.detailJSON)
			if toType == "" {
				if e.inferredToType == "HUMAN" || e.inferredToType == "AGENT" {
					toType = e.inferredToType
					inferredAssignment = true
				}
			}
			if toType == "" {
				unknownAssignment = true
				continue
			}
			if toType == "AGENT" {
				agentParticipated = true
			}
			if e.eventAt.Before(cursor) {
				return participationFact{}, false
			}
			delta := int64(e.eventAt.Sub(cursor) / time.Second)
			if owner == "AGENT" {
				agentSecs += delta
			} else {
				humanSecs += delta
			}
			owner = toType
			cursor = e.eventAt
		} else if e.eventType == "STATUS_CHANGE" && e.terminal {
			if foundTerminal {
				continue
			}
			if !e.eventAt.Before(cutoff) || e.eventAt.Before(cursor) {
				return participationFact{}, false
			}
			delta := int64(e.eventAt.Sub(cursor) / time.Second)
			if owner == "AGENT" {
				agentSecs += delta
			} else {
				humanSecs += delta
			}
			foundTerminal = true
			terminalAt = e.eventAt
			break
		}
	}
	if !foundTerminal {
		return participationFact{}, false
	}
	totSecs := int64(terminalAt.Sub(createdAt) / time.Second)
	fact := participationFact{
		WorkitemID:           first.workitemID,
		Title:                first.title,
		WorkType:             first.workType,
		CompletedAt:          terminalAt,
		CreatedAt:            createdAt,
		TotalDurationSeconds: totSecs,
		HumanDurationSeconds: humanSecs,
		AgentDurationSeconds: agentSecs,
		AgentParticipated:    agentParticipated || agentSecs > 0,
		InferredAssignment:   inferredAssignment,
		ChainQuality:         "OK",
	}
	if unknownAssignment {
		fact.ExclusionReason = "UNKNOWN_ASSIGNEE"
		fact.ChainQuality = "UNKNOWN_ASSIGNEE"
	}
	return fact, true
}

func parseAssignmentDetailType(detailJSON string) string {
	if strings.TrimSpace(detailJSON) == "" {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(detailJSON), &m); err != nil {
		return ""
	}
	if v, ok := m["toType"].(string); ok {
		if v == "HUMAN" || v == "AGENT" {
			return v
		}
	}
	return ""
}

func (e *Engine) markParticipationDispatchParticipants(ctx context.Context, tenantID int64, facts []participationFact, cutoff time.Time) {
	if len(facts) == 0 {
		return
	}
	idxByWI := make(map[int64][]int)
	var ids []int64
	for i := range facts {
		if facts[i].ExclusionReason != "" {
			continue
		}
		wid := facts[i].WorkitemID
		if _, exists := idxByWI[wid]; !exists {
			ids = append(ids, wid)
		}
		idxByWI[wid] = append(idxByWI[wid], i)
	}
	if len(ids) == 0 {
		return
	}
	args := make([]any, 0, len(ids)+1)
	args = append(args, tenantID)
	for _, id := range ids {
		args = append(args, id)
	}
	q := fmt.Sprintf(
		`SELECT workitem_id, gmt_create FROM dispatch
		 WHERE tenant_id = ? AND is_deleted = 0 AND source_type = 'WORKITEM' AND workitem_id IN (%s)`,
		inPlaceholders(len(ids)),
	)
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return
	}
	defer rows.Close()

	firstByWI := make(map[int64]time.Time)
	for rows.Next() {
		var wid int64
		var cStr string
		if err := rows.Scan(&wid, &cStr); err == nil {
			if ct, ok := parseDBTime(cStr); ok && ct.Before(cutoff) {
				if cur, exists := firstByWI[wid]; !exists || ct.Before(cur) {
					firstByWI[wid] = ct
				}
			}
		}
	}
	for wid, firstDisp := range firstByWI {
		for _, idx := range idxByWI[wid] {
			if firstDisp.Before(facts[idx].CompletedAt) {
				facts[idx].AgentParticipated = true
			}
		}
	}
}

func (e *Engine) queryCompletionFactsRange(ctx context.Context, snap storedParticipationSnapshot, tenantID int64, startInc, endInc LocalDate, workType string) []participationFact {
	merged := make(map[int64]participationFact)
	addIfInRange := func(f participationFact) {
		cd := localDateOfTime(f.CompletedAt)
		if cd.Before(startInc) || cd.After(endInc) {
			return
		}
		if _, exists := merged[f.WorkitemID]; !exists {
			merged[f.WorkitemID] = f
		}
	}
	for _, f := range snap.Items {
		addIfInRange(f)
	}
	today := todayShanghai()
	if !endInc.Before(today) {
		for _, f := range e.todayParticipationFacts(ctx, tenantID) {
			addIfInRange(f)
		}
	}
	facts := make([]participationFact, 0, len(merged))
	for _, f := range merged {
		facts = append(facts, f)
	}
	sort.SliceStable(facts, func(i, j int) bool {
		if !facts[i].CompletedAt.Equal(facts[j].CompletedAt) {
			return facts[i].CompletedAt.Before(facts[j].CompletedAt)
		}
		return facts[i].WorkitemID < facts[j].WorkitemID
	})

	wtNorm := strings.ToUpper(strings.TrimSpace(workType))
	if wtNorm != "REQ" && wtNorm != "BUG" && wtNorm != "TASK" {
		return facts
	}
	out := make([]participationFact, 0)
	for _, f := range facts {
		if strings.TrimSpace(f.WorkType) == "" || strings.EqualFold(strings.TrimSpace(f.WorkType), wtNorm) {
			out = append(out, f)
		}
	}
	return out
}

func isEligibleParticipationInRange(f participationFact, start, end LocalDate) bool {
	if f.ExclusionReason != "" {
		return false
	}
	cd := localDateOfTime(f.CompletedAt)
	return !cd.Before(start) && !cd.After(end)
}

func summarizeParticipationFacts(allFacts []participationFact, start, end LocalDate) (
	eligible []participationFact,
	avgTot, avgHum, avgAgt, sumHum, sumAgt int64,
	p90 *participationFact,
	trend []ParticipationTrendEntry,
) {
	eligible = make([]participationFact, 0)
	for _, f := range allFacts {
		if isEligibleParticipationInRange(f, start, end) {
			eligible = append(eligible, f)
		}
	}
	if len(eligible) == 0 {
		return eligible, 0, 0, 0, 0, 0, nil, make([]ParticipationTrendEntry, 0)
	}
	var sumTot int64
	for _, f := range eligible {
		sumTot += f.TotalDurationSeconds
		sumHum += f.HumanDurationSeconds
		sumAgt += f.AgentDurationSeconds
	}
	n := int64(len(eligible))
	avgTot = sumTot / n
	avgHum = sumHum / n
	avgAgt = sumAgt / n

	sortedAsc := make([]participationFact, len(eligible))
	copy(sortedAsc, eligible)
	sort.SliceStable(sortedAsc, func(i, j int) bool {
		if sortedAsc[i].TotalDurationSeconds != sortedAsc[j].TotalDurationSeconds {
			return sortedAsc[i].TotalDurationSeconds < sortedAsc[j].TotalDurationSeconds
		}
		if !sortedAsc[i].CompletedAt.Equal(sortedAsc[j].CompletedAt) {
			return sortedAsc[i].CompletedAt.Before(sortedAsc[j].CompletedAt)
		}
		return sortedAsc[i].WorkitemID < sortedAsc[j].WorkitemID
	})
	p90Rank := int(math.Ceil(float64(len(sortedAsc)) * 0.90))
	if p90Rank < 1 {
		p90Rank = 1
	}
	picked := sortedAsc[p90Rank-1]
	p90 = &picked

	buckets := make(map[string][]participationFact)
	for _, f := range eligible {
		lbl := localDateOfTime(f.CompletedAt).String()
		buckets[lbl] = append(buckets[lbl], f)
	}
	daysCount := daysBetween(start, end) + 1
	trend = make([]ParticipationTrendEntry, 0, daysCount)
	for i := 0; i < daysCount; i++ {
		lbl := start.AddDate(0, 0, i).String()
		bf := buckets[lbl]
		var bTot, bHum, bAgt int64
		for _, f := range bf {
			bTot += f.TotalDurationSeconds
			bHum += f.HumanDurationSeconds
			bAgt += f.AgentDurationSeconds
		}
		var bAvgTot, bAvgHum, bAvgAgt int64
		if len(bf) > 0 {
			cnt := int64(len(bf))
			bAvgTot = bTot / cnt
			bAvgHum = bHum / cnt
			bAvgAgt = bAgt / cnt
		}
		trend = append(trend, ParticipationTrendEntry{
			SampleSize:          len(bf),
			HumanShare:          computeHumanShare(bHum, bAgt),
			Label:               lbl,
			AverageTotalSeconds: bAvgTot,
			AverageHumanSeconds: bAvgHum,
			AverageAgentSeconds: bAvgAgt,
		})
	}
	return eligible, avgTot, avgHum, avgAgt, sumHum, sumAgt, p90, trend
}

func computeHumanShare(human, agent int64) *float64 {
	if human+agent == 0 {
		return nil
	}
	v := float64(human) / float64(human+agent)
	return &v
}

func computeMedianSeconds(eligible []participationFact) float64 {
	if len(eligible) == 0 {
		return 0
	}
	durs := make([]int64, len(eligible))
	for i, f := range eligible {
		durs[i] = f.TotalDurationSeconds
	}
	sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
	n := len(durs)
	return float64(durs[n/2])/2.0 + float64(durs[(n-1)/2])/2.0
}

func averageParticipationMinutes(facts []participationFact) *int {
	var totalSecs int64
	var cnt int64
	for _, f := range facts {
		if f.ExclusionReason != "" {
			continue
		}
		totalSecs += f.TotalDurationSeconds
		cnt++
	}
	if cnt == 0 {
		return nil
	}
	avgSecs := totalSecs / cnt
	v := int(math.Round(float64(avgSecs) / 60.0))
	return &v
}

func toP90WorkitemVO(f participationFact) ParticipationP90Workitem {
	return ParticipationP90Workitem{
		WorkitemID:           f.WorkitemID,
		Title:                f.Title,
		CompletedAt:          formatISOInstant(f.CompletedAt),
		TotalDurationSeconds: f.TotalDurationSeconds,
		HumanDurationSeconds: f.HumanDurationSeconds,
		AgentDurationSeconds: f.AgentDurationSeconds,
	}
}

// --- DeliveryOverviewController ---

func (e *Engine) handleDeliveryOverviewGet(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看交付总览")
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
	today := todayShanghai()
	if start.After(end) || end.After(today) || daysBetween(start, end) > 366 {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "insights.invalid_date_range", nil, "Invalid delivery overview range", http.StatusOK, nil))
		return
	}
	daysInRange := daysBetween(start, end) + 1
	spanDays := daysInRange - 1
	prevEnd := start.AddDate(0, 0, -1)
	prevStart := prevEnd.AddDate(0, 0, -spanDays)

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	from := start.StartOfDay()
	to := end.AddDate(0, 0, 1).StartOfDay()
	prevFrom := prevStart.StartOfDay()

	createdTimes := e.loadCreatedWorkitemTimes(ctx, wsID, from, to)
	deliveredTimes := e.loadDeliveredWorkitemTimes(ctx, wsID, from, to, "")
	prevCount := int64(len(e.loadDeliveredWorkitemTimes(ctx, wsID, prevFrom, from, "")))

	createdDailyMap := make(map[string]int64)
	for _, ct := range createdTimes {
		createdDailyMap[localDateOfTime(ct).String()]++
	}
	delivDailyMap := make(map[string]int64)
	for _, dt := range deliveredTimes {
		delivDailyMap[localDateOfTime(dt).String()]++
	}
	curCount := int64(len(deliveredTimes))

	vo := DeliveryOverviewVO{
		StartDate:   start.String(),
		EndDate:     end.String(),
		Timezone:    "Asia/Shanghai",
		DataThrough: today.String(),
		DaysInRange: daysInRange,
		Created: DeliveryOverviewCreated{
			Count: int64(len(createdTimes)),
			Daily: buildDailyBuckets(start, daysInRange, createdDailyMap),
		},
		Delivered: DeliveryOverviewDelivered{
			Count:        curCount,
			Daily:        buildDailyBuckets(start, daysInRange, delivDailyMap),
			DailyAverage: math.Round(float64(curCount)*10.0/float64(daysInRange)) / 10.0,
			Previous: DeliveryOverviewPeriod{
				StartDate: prevStart.String(),
				EndDate:   prevEnd.String(),
				Count:     prevCount,
			},
			ChangePercent: computeChangePercent(curCount, prevCount),
		},
	}
	result.WriteOK(w, vo)
}

func buildDailyBuckets(start LocalDate, daysInRange int, counts map[string]int64) []DeliveryOverviewDailyCount {
	out := make([]DeliveryOverviewDailyCount, daysInRange)
	for i := 0; i < daysInRange; i++ {
		d := start.AddDate(0, 0, i).String()
		out[i] = DeliveryOverviewDailyCount{Date: d, Count: counts[d]}
	}
	return out
}

func computeChangePercent(cur, prev int64) *float64 {
	if prev <= 0 {
		return nil
	}
	v := math.Round(float64(cur-prev)*1000.0/float64(prev)) / 10.0
	return &v
}

func (e *Engine) loadCreatedWorkitemTimes(ctx context.Context, tenantID int64, from, to time.Time) []time.Time {
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx,
		`SELECT gmt_create FROM workitem WHERE tenant_id = ? AND is_deleted = 0`, tenantID,
	)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []time.Time
	for rows.Next() {
		var cStr string
		if err := rows.Scan(&cStr); err == nil {
			if ct, ok := parseDBTime(cStr); ok && !ct.Before(from) && ct.Before(to) {
				out = append(out, ct)
			}
		}
	}
	return out
}

func (e *Engine) loadDeliveredWorkitemTimes(ctx context.Context, tenantID int64, from, to time.Time, onlyWorkType string) []time.Time {
	q := `SELECT w.id, e.gmt_create
	      FROM workitem w
	      JOIN status_node sn ON sn.id = w.status_node_id AND sn.tenant_id = w.tenant_id
	      JOIN workitem_event e ON e.tenant_id = w.tenant_id AND e.workitem_id = w.id AND e.event_type = 'STATUS_CHANGE'
	      JOIN status_node dn ON dn.tenant_id = e.tenant_id AND dn.template_id = w.template_id AND dn.code = e.to_val AND dn.category = 'DONE'
	      WHERE w.tenant_id = ? AND w.is_deleted = 0 AND sn.category = 'DONE'`
	args := []any{tenantID}
	if onlyWorkType != "" {
		q += ` AND w.work_type = ?`
		args = append(args, onlyWorkType)
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()

	latestByWI := make(map[int64]time.Time)
	for rows.Next() {
		var wid int64
		var evStr string
		if err := rows.Scan(&wid, &evStr); err == nil {
			if et, ok := parseDBTime(evStr); ok {
				if cur, exists := latestByWI[wid]; !exists || et.After(cur) {
					latestByWI[wid] = et
				}
			}
		}
	}
	var out []time.Time
	for _, dt := range latestByWI {
		if !dt.Before(from) && dt.Before(to) {
			out = append(out, dt)
		}
	}
	return out
}

func (e *Engine) handleDeliveryOverviewCreated(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看交付总览")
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
	today := todayShanghai()
	if start.After(end) || end.After(today) || daysBetween(start, end) > 366 {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "insights.invalid_date_range", nil, "Invalid delivery overview range", http.StatusOK, nil))
		return
	}
	pageNum, pageSize, offset := httpx.PageParams(r)
	from := start.StartOfDay()
	to := end.AddDate(0, 0, 1).StartOfDay()

	rows, err := e.d.Store.Conn(r.Context()).QueryContext(r.Context(),
		`SELECT w.id, w.title, sn.name, sn.system_label_key, sn.category, w.priority, w.gmt_create
		 FROM workitem w
		 LEFT JOIN status_node sn ON sn.id = w.status_node_id AND sn.tenant_id = w.tenant_id
		 WHERE w.tenant_id = ? AND w.is_deleted = 0`, p.CurrentWorkspaceID,
	)
	if err != nil {
		result.WriteOK(w, result.NewPage([]CreatedWorkitemVO{}, 0, pageNum, pageSize))
		return
	}
	defer rows.Close()

	type itemRow struct {
		vo      CreatedWorkitemVO
		created time.Time
	}
	var matched []itemRow
	for rows.Next() {
		var vo CreatedWorkitemVO
		var sName, sKey, sCat sql.NullString
		var cStr string
		if err := rows.Scan(&vo.ID, &vo.Title, &sName, &sKey, &sCat, &vo.Priority, &cStr); err != nil {
			continue
		}
		ct, ok := parseDBTime(cStr)
		if !ok || ct.Before(from) || !ct.Before(to) {
			continue
		}
		vo.StatusName = nullStrPtr(sName)
		vo.StatusLabelKey = nullStrPtr(sKey)
		vo.StatusCategory = nullStrPtr(sCat)
		vo.CreatedAt = formatISOInstant(ct)
		matched = append(matched, itemRow{vo: vo, created: ct})
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if !matched[i].created.Equal(matched[j].created) {
			return matched[i].created.After(matched[j].created)
		}
		return matched[i].vo.ID > matched[j].vo.ID
	})

	total := int64(len(matched))
	pageList := make([]CreatedWorkitemVO, 0)
	if offset < len(matched) {
		endIdx := offset + pageSize
		if endIdx > len(matched) {
			endIdx = len(matched)
		}
		for _, it := range matched[offset:endIdx] {
			pageList = append(pageList, it.vo)
		}
	}
	result.WriteOK(w, result.NewPage(pageList, total, pageNum, pageSize))
}

func (e *Engine) handleDeliveryOverviewPending(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看交付总览")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	pageNum, pageSize, offset := httpx.PageParams(r)
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	facts := loadWorkitemDispatchFacts(ctx, e.d, wsID)

	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx,
		`SELECT w.id, w.title, COALESCE(w.assignee_type, ''), w.assignee_ref, w.priority, w.gmt_modified,
		        sn.name, sn.system_label_key, COALESCE(sn.category, '')
		 FROM workitem w
		 LEFT JOIN status_node sn ON sn.id = w.status_node_id AND sn.tenant_id = w.tenant_id
		 WHERE w.tenant_id = ? AND w.is_deleted = 0 AND w.assignee_type = 'HUMAN' AND w.assignee_ref = ?`,
		wsID, p.UserID,
	)
	if err != nil {
		result.WriteOK(w, result.NewPage([]PendingWorkitemVO{}, 0, pageNum, pageSize))
		return
	}
	defer rows.Close()

	type pendingRow struct {
		vo  PendingWorkitemVO
		mod time.Time
	}
	var matched []pendingRow
	for rows.Next() {
		var id int64
		var title, aType, modStr, rawCat string
		var aRef sql.NullInt64
		var priority int
		var sName, sKey sql.NullString
		if err := rows.Scan(&id, &title, &aType, &aRef, &priority, &modStr, &sName, &sKey, &rawCat); err != nil {
			continue
		}
		kCat := classifyKanbanCategory(rawCat, aType, aRef.Valid, facts.started[id], facts.active[id], facts.pendingHumanReq[id])
		if kCat != "NEW" && kCat != "IN_PROGRESS" && kCat != "PENDING_DECISION" {
			continue
		}
		reason := "IN_PROGRESS"
		if kCat == "PENDING_DECISION" {
			reason = "AWAITING_DECISION"
		} else if kCat == "NEW" {
			reason = "AWAITING_HANDLING"
		}
		mt, ok := parseDBTime(modStr)
		modISO := modStr
		if ok {
			modISO = formatISOInstant(mt)
		}
		matched = append(matched, pendingRow{
			vo: PendingWorkitemVO{
				ID:             id,
				Title:          title,
				StatusName:     nullStrPtr(sName),
				StatusLabelKey: nullStrPtr(sKey),
				StatusCategory: kCat,
				Priority:       priority,
				Reason:         reason,
				GmtModified:    modISO,
			},
			mod: mt,
		})
	}
	sort.SliceStable(matched, func(i, j int) bool {
		pi := 1
		if matched[i].vo.StatusCategory == "PENDING_DECISION" {
			pi = 0
		}
		pj := 1
		if matched[j].vo.StatusCategory == "PENDING_DECISION" {
			pj = 0
		}
		if pi != pj {
			return pi < pj
		}
		if matched[i].vo.Priority != matched[j].vo.Priority {
			return matched[i].vo.Priority < matched[j].vo.Priority
		}
		if !matched[i].mod.Equal(matched[j].mod) {
			return matched[i].mod.After(matched[j].mod)
		}
		return matched[i].vo.ID > matched[j].vo.ID
	})

	total := int64(len(matched))
	pageList := make([]PendingWorkitemVO, 0)
	if offset < len(matched) {
		endIdx := offset + pageSize
		if endIdx > len(matched) {
			endIdx = len(matched)
		}
		for _, it := range matched[offset:endIdx] {
			pageList = append(pageList, it.vo)
		}
	}
	result.WriteOK(w, result.NewPage(pageList, total, pageNum, pageSize))
}

// --- MemberDeliveryController ---

func (e *Engine) handleMemberDeliveryGet(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看项目工单交付统计")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	today := todayShanghai()
	var start, end LocalDate
	if rawFrom := strings.TrimSpace(r.URL.Query().Get("start_date")); rawFrom == "" {
		start = today.AddDate(0, 0, -29)
	} else {
		var ok bool
		start, ok = parseLocalDate(rawFrom)
		if !ok {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
	}
	if rawTo := strings.TrimSpace(r.URL.Query().Get("end_date")); rawTo == "" {
		end = today
	} else {
		var ok bool
		end, ok = parseLocalDate(rawTo)
		if !ok {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
	}
	if start.After(end) || end.After(today) || start.Before(today.AddDate(0, 0, -180)) {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	wtFilter := strings.TrimSpace(r.URL.Query().Get("work_type"))
	if wtFilter == "ALL" {
		wtFilter = ""
	}
	if wtFilter != "" && wtFilter != "REQ" && wtFilter != "BUG" && wtFilter != "TASK" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	from := start.StartOfDay()
	to := end.AddDate(0, 0, 1).StartOfDay()

	type memberKey struct {
		hasID bool
		id    int64
	}
	var memberOrder []memberKey
	membersMap := make(map[memberKey]*MemberDeliveryMemberVO)

	mRows, err := e.d.Store.Conn(ctx).QueryContext(ctx,
		`SELECT m.user_id, u.nickname, u.username
		 FROM org_member m
		 LEFT JOIN user u ON u.id = m.user_id
		 WHERE m.tenant_id = ? AND m.is_deleted = 0 AND m.status = 0`, wsID,
	)
	if err == nil {
		for mRows.Next() {
			var uid int64
			var nick, uname sql.NullString
			if err := mRows.Scan(&uid, &nick, &uname); err == nil {
				mk := memberKey{hasID: true, id: uid}
				if _, exists := membersMap[mk]; exists {
					continue
				}
				var name string
				var kind *string
				if nick.Valid && strings.TrimSpace(nick.String) != "" {
					name = nick.String
				} else if uname.Valid && strings.TrimSpace(uname.String) != "" {
					name = uname.String
				} else {
					name = fmt.Sprintf("成员 #%d", uid)
					k := "MEMBER_ID_FALLBACK"
					kind = &k
				}
				uidCopy := uid
				memberOrder = append(memberOrder, mk)
				membersMap[mk] = &MemberDeliveryMemberVO{
					MemberDeliveryCountsVO: MemberDeliveryCountsVO{MemberID: &uidCopy},
					MemberName:             name,
					MemberNameKind:         kind,
				}
			}
		}
		_ = mRows.Close()
	}

	successList := e.loadEndToEndSuccessfulWorkitems(ctx, wsID)
	successAtByWI := make(map[int64]time.Time, len(successList))
	for _, s := range successList {
		successAtByWI[s.id] = s.successAt
	}

	activeEventWIs := make(map[int64]bool)
	if eRows, err := e.d.Store.Conn(ctx).QueryContext(ctx, `SELECT workitem_id, gmt_create FROM workitem_event WHERE tenant_id = ?`, wsID); err == nil {
		for eRows.Next() {
			var wid int64
			var cStr string
			if err := eRows.Scan(&wid, &cStr); err == nil {
				if ct, ok := parseDBTime(cStr); ok && !ct.Before(from) && ct.Before(to) {
					activeEventWIs[wid] = true
				}
			}
		}
		_ = eRows.Close()
	}

	activeDispWIs := make(map[int64]bool)
	if dRows, err := e.d.Store.Conn(ctx).QueryContext(ctx,
		`SELECT workitem_id, status, gmt_create, gmt_modified FROM dispatch
		 WHERE tenant_id = ? AND is_deleted = 0 AND source_type = 'WORKITEM'`, wsID,
	); err == nil {
		for dRows.Next() {
			var wid int64
			var st, cStr, mStr string
			if err := dRows.Scan(&wid, &st, &cStr, &mStr); err == nil {
				ct, okC := parseDBTime(cStr)
				if !okC || !ct.Before(to) {
					continue
				}
				mt, okM := parseDBTime(mStr)
				inFlight := st == "PENDING" || st == "PACKAGING" || st == "DISPATCHED" || st == "ACKED" || st == "RUNNING" || st == "PAUSING"
				if inFlight || (okM && !mt.Before(from)) {
					activeDispWIs[wid] = true
				}
			}
		}
		_ = dRows.Close()
	}

	facts := loadWorkitemDispatchFacts(ctx, e.d, wsID)
	var summary MemberDeliveryCountsVO

	wRows, err := e.d.Store.Conn(ctx).QueryContext(ctx,
		`SELECT w.id, w.work_type, COALESCE(w.assignee_type, ''), w.assignee_ref, w.assign_operator_id, w.gmt_create, COALESCE(sn.category, '')
		 FROM workitem w
		 LEFT JOIN status_node sn ON sn.id = w.status_node_id AND sn.tenant_id = w.tenant_id
		 WHERE w.tenant_id = ? AND w.is_deleted = 0`, wsID,
	)
	if err == nil {
		for wRows.Next() {
			var wid int64
			var wType, aType, cStr, rawCat string
			var aRef, opID sql.NullInt64
			if err := wRows.Scan(&wid, &wType, &aType, &aRef, &opID, &cStr, &rawCat); err != nil {
				continue
			}
			if strings.ToUpper(strings.TrimSpace(rawCat)) == "CANCELED" {
				continue
			}
			ct, okC := parseDBTime(cStr)
			createdInPeriod := okC && !ct.Before(from) && ct.Before(to)
			succAt, hasSucc := successAtByWI[wid]
			successInPeriod := hasSucc && !succAt.Before(from) && succAt.Before(to)

			if !createdInPeriod && !successInPeriod && !activeEventWIs[wid] && !activeDispWIs[wid] {
				continue
			}

			var mk memberKey
			if aType == "HUMAN" {
				if aRef.Valid {
					mk = memberKey{hasID: true, id: aRef.Int64}
				}
			} else if opID.Valid {
				mk = memberKey{hasID: true, id: opID.Int64}
			}

			kCat := classifyKanbanCategory(rawCat, aType, aRef.Valid, facts.started[wid], facts.active[wid], facts.pendingHumanReq[wid])
			var delta MemberDeliveryCountsVO
			delta.Total = 1
			if createdInPeriod {
				delta.Created = 1
			}
			if successInPeriod {
				delta.Completed = 1
				if wType == "REQ" {
					delta.Requirements = 1
				}
			} else {
				switch kCat {
				case "IN_PROGRESS":
					delta.InProgress = 1
				case "NEW":
					delta.NotStarted = 1
				case "PENDING_DECISION":
					delta.PendingDecision = 1
				}
			}

			mem, exists := membersMap[mk]
			if !exists {
				var midPtr *int64
				name := "未归属成员"
				var kindPtr *string
				if mk.hasID {
					idCopy := mk.id
					midPtr = &idCopy
					name = fmt.Sprintf("历史成员 #%d", mk.id)
					k := "HISTORICAL_MEMBER_FALLBACK"
					kindPtr = &k
				}
				mem = &MemberDeliveryMemberVO{
					MemberDeliveryCountsVO: MemberDeliveryCountsVO{MemberID: midPtr},
					MemberName:             name,
					MemberNameKind:         kindPtr,
				}
				memberOrder = append(memberOrder, mk)
				membersMap[mk] = mem
			}
			mem.add(delta)
			if wtFilter == "" || wtFilter == wType {
				summary.add(delta)
			}
		}
		_ = wRows.Close()
	}

	membersOut := make([]MemberDeliveryMemberVO, 0, len(memberOrder))
	for _, mk := range memberOrder {
		membersOut = append(membersOut, *membersMap[mk])
	}
	result.WriteOK(w, MemberDeliveryReportVO{
		StartDate: start.String(),
		EndDate:   end.String(),
		Timezone:  "Asia/Shanghai",
		Summary:   summary,
		Members:   membersOut,
	})
}

// --- RequirementDeliveryController ---

func (e *Engine) handleRequirementDeliveryGet(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "READ_ONLY", "查看需求交付指标")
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
	today := todayShanghai()
	if start.After(end) || end.After(today) || daysBetween(start, end) > 366 {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "insights.invalid_date_range", nil, "Invalid requirement delivery range", http.StatusOK, nil))
		return
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	targetHours := e.readRequirementTargetHours(ctx, p.UserID)

	spanDays := daysBetween(start, end)
	prevEnd := start.AddDate(0, 0, -1)
	prevStart := prevEnd.AddDate(0, 0, -spanDays)

	from := start.StartOfDay()
	to := end.AddDate(0, 0, 1).StartOfDay()
	prevFrom := prevStart.StartOfDay()

	currentRows := e.loadDeliveredReqRows(ctx, wsID, from, to)
	prevRows := e.loadDeliveredReqRows(ctx, wsID, prevFrom, from)

	firstWeekStart := start.PreviousOrSameMonday()
	weeks := buildRequirementWeeks(start, end, firstWeekStart)
	buckets := make([][]RequirementSampleVO, len(weeks))

	samples := make([]RequirementSampleVO, 0, len(currentRows))
	for _, row := range currentRows {
		smp := toRequirementSample(row, targetHours)
		samples = append(samples, smp)
		delivDate := localDateOfTime(row.deliveredAt)
		idx := daysBetween(firstWeekStart, delivDate) / 7
		if idx >= 0 && idx < len(buckets) {
			buckets[idx] = append(buckets[idx], smp)
		}
	}
	for i := range weeks {
		weeks[i].DeliveredCount = int64(len(buckets[i]))
		weeks[i].RequirementDurationStatsVO = computeRequirementDurationStats(buckets[i], targetHours)
	}

	summary := RequirementSummaryVO{
		RequirementDurationStatsVO: computeRequirementDurationStats(samples, targetHours),
		DeliveredCount:             int64(len(samples)),
		Previous: RequirementPeriodVO{
			StartDate:      prevStart.String(),
			EndDate:        prevEnd.String(),
			DeliveredCount: int64(len(prevRows)),
		},
		ChangePercent: computeChangePercent(int64(len(samples)), int64(len(prevRows))),
	}

	result.WriteOK(w, RequirementDeliveryVO{
		StartDate:   start.String(),
		EndDate:     end.String(),
		Timezone:    "Asia/Shanghai",
		DataThrough: today.String(),
		TargetHours: targetHours,
		Summary:     summary,
		Weeks:       weeks,
		Samples:     samples,
	})
}

type deliveredReqRow struct {
	workitemID  int64
	title       string
	deliveredAt time.Time
	startedAt   *time.Time
}

func (e *Engine) loadDeliveredReqRows(ctx context.Context, tenantID int64, from, to time.Time) []deliveredReqRow {
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx,
		`SELECT w.id, w.title, e.gmt_create
		 FROM workitem w
		 JOIN status_node sn ON sn.id = w.status_node_id AND sn.tenant_id = w.tenant_id
		 JOIN workitem_event e ON e.tenant_id = w.tenant_id AND e.workitem_id = w.id AND e.event_type = 'STATUS_CHANGE'
		 JOIN status_node dn ON dn.tenant_id = e.tenant_id AND dn.template_id = w.template_id AND dn.code = e.to_val AND dn.category = 'DONE'
		 WHERE w.tenant_id = ? AND w.is_deleted = 0 AND w.work_type = 'REQ' AND sn.category = 'DONE'`,
		tenantID,
	)
	if err != nil {
		return nil
	}
	defer rows.Close()

	type wiMeta struct {
		title       string
		deliveredAt time.Time
	}
	latest := make(map[int64]wiMeta)
	for rows.Next() {
		var wid int64
		var title, evStr string
		if err := rows.Scan(&wid, &title, &evStr); err == nil {
			if et, ok := parseDBTime(evStr); ok {
				if cur, exists := latest[wid]; !exists || et.After(cur.deliveredAt) {
					latest[wid] = wiMeta{title: title, deliveredAt: et}
				}
			}
		}
	}

	var matchedIDs []int64
	for wid, m := range latest {
		if !m.deliveredAt.Before(from) && m.deliveredAt.Before(to) {
			matchedIDs = append(matchedIDs, wid)
		}
	}
	if len(matchedIDs) == 0 {
		return nil
	}

	firstDispByWI := make(map[int64]time.Time)
	args := make([]any, 0, len(matchedIDs)+1)
	args = append(args, tenantID)
	for _, id := range matchedIDs {
		args = append(args, id)
	}
	dq := fmt.Sprintf(`SELECT workitem_id, gmt_create FROM dispatch WHERE tenant_id = ? AND is_deleted = 0 AND source_type = 'WORKITEM' AND workitem_id IN (%s)`, inPlaceholders(len(matchedIDs)))
	if dRows, err := e.d.Store.Conn(ctx).QueryContext(ctx, dq, args...); err == nil {
		for dRows.Next() {
			var wid int64
			var cStr string
			if err := dRows.Scan(&wid, &cStr); err == nil {
				if ct, ok := parseDBTime(cStr); ok {
					if cur, exists := firstDispByWI[wid]; !exists || ct.Before(cur) {
						firstDispByWI[wid] = ct
					}
				}
			}
		}
		_ = dRows.Close()
	}

	out := make([]deliveredReqRow, 0, len(matchedIDs))
	for _, wid := range matchedIDs {
		m := latest[wid]
		var stPtr *time.Time
		if st, ok := firstDispByWI[wid]; ok {
			stCopy := st
			stPtr = &stCopy
		}
		out = append(out, deliveredReqRow{
			workitemID:  wid,
			title:       m.title,
			deliveredAt: m.deliveredAt,
			startedAt:   stPtr,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].deliveredAt.Equal(out[j].deliveredAt) {
			return out[i].deliveredAt.Before(out[j].deliveredAt)
		}
		return out[i].workitemID < out[j].workitemID
	})
	return out
}

func (e *Engine) readRequirementTargetHours(ctx context.Context, userID int64) *int64 {
	if userID <= 0 {
		return nil
	}
	var valJSON sql.NullString
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT value_json FROM user_setting WHERE user_id = ? AND setting_key = 'insights.requirementDelivery.targetHours' AND is_deleted = 0`,
		userID,
	).Scan(&valJSON)
	if err != nil || !valJSON.Valid || strings.TrimSpace(valJSON.String) == "" {
		return nil
	}
	var num json.Number
	dec := json.NewDecoder(strings.NewReader(strings.TrimSpace(valJSON.String)))
	dec.UseNumber()
	if err := dec.Decode(&num); err != nil {
		return nil
	}
	v, err := num.Int64()
	if err != nil || v <= 0 || v > 10000 {
		return nil
	}
	return &v
}

func buildRequirementWeeks(start, end, firstWeekStart LocalDate) []RequirementWeekVO {
	var weeks []RequirementWeekVO
	for ws := firstWeekStart; !ws.After(end); ws = ws.AddDate(0, 0, 7) {
		we := ws.AddDate(0, 0, 6)
		covFrom := ws
		if covFrom.Before(start) {
			covFrom = start
		}
		covTo := we
		if covTo.After(end) {
			covTo = end
		}
		weeks = append(weeks, RequirementWeekVO{
			WeekStart:   ws.String(),
			WeekEnd:     we.String(),
			CoveredFrom: covFrom.String(),
			CoveredTo:   covTo.String(),
			Partial:     !covFrom.Equal(ws) || !covTo.Equal(we),
		})
	}
	return weeks
}

func toRequirementSample(row deliveredReqRow, targetHours *int64) RequirementSampleVO {
	smp := RequirementSampleVO{
		WorkitemID:  row.workitemID,
		Title:       row.title,
		DeliveredAt: formatISOInstant(row.deliveredAt),
	}
	if row.startedAt == nil {
		r := "MISSING_DELIVERY_START"
		smp.MissingReason = &r
		return smp
	}
	stISO := formatISOInstant(*row.startedAt)
	smp.DeliveryStartedAt = &stISO
	if row.startedAt.After(row.deliveredAt) {
		r := "INVALID_TIMELINE"
		smp.MissingReason = &r
		return smp
	}
	dur := int64(row.deliveredAt.Sub(*row.startedAt) / time.Second)
	smp.DurationSeconds = &dur
	if targetHours != nil {
		met := dur <= (*targetHours)*3600
		smp.MetTarget = &met
	}
	return smp
}

func computeRequirementDurationStats(samples []RequirementSampleVO, targetHours *int64) RequirementDurationStatsVO {
	var durs []int64
	met := 0
	for _, s := range samples {
		if s.DurationSeconds != nil {
			durs = append(durs, *s.DurationSeconds)
		}
		if s.MetTarget != nil && *s.MetTarget {
			met++
		}
	}
	stats := RequirementDurationStatsVO{
		ValidSampleCount:   len(durs),
		MissingSampleCount: len(samples) - len(durs),
	}
	if len(durs) > 0 {
		var sum int64
		for _, d := range durs {
			sum += d
		}
		avg := int64(math.Round(float64(sum) / float64(len(durs))))
		stats.AverageDurationSeconds = &avg

		sorted := make([]int64, len(durs))
		copy(sorted, durs)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
		n := len(sorted)
		var med int64
		if n%2 == 1 {
			med = sorted[n/2]
		} else {
			med = int64(math.Round(float64(sorted[n/2-1]+sorted[n/2]) / 2.0))
		}
		stats.MedianDurationSeconds = &med
	}
	if targetHours != nil {
		metCopy := met
		stats.MetTargetCount = &metCopy
		if len(durs) > 0 {
			gr := math.Round(float64(met)*1000.0/float64(len(durs))) / 10.0
			stats.GoalRatio = &gr
		}
	}
	return stats
}
