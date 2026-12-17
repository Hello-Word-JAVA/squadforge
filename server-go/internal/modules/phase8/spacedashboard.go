package phase8

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const spaceDashboardMaxWindowDays = 181

var spaceDashboardAllWorkTypes = []string{"REQ", "BUG", "TASK"}

type SpaceDashboardVO struct {
	PlatformAdmin  bool                          `json:"platformAdmin"`
	WorkspaceCount int                           `json:"workspaceCount"`
	Workspaces     []SpaceWorkspaceItemVO        `json:"workspaces"`
	Agents         SpaceDashboardAgentsVO        `json:"agents"`
	Delivery       SpaceDashboardDeliveryVO      `json:"delivery"`
	Cost           SpaceDashboardCostVO          `json:"cost"`
}

type SpaceWorkspaceItemVO struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type SpaceWindowVO struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type SpaceDeliveryWindowVO struct {
	Start     string   `json:"start"`
	End       string   `json:"end"`
	WorkTypes []string `json:"workTypes"`
}

type SpaceCompletedRankItemVO struct {
	WorkspaceID   int64  `json:"workspaceId"`
	WorkspaceName string `json:"workspaceName"`
	Value         int64  `json:"value"`
}

type SpaceCreditsRankItemVO struct {
	WorkspaceID   int64        `json:"workspaceId"`
	WorkspaceName string       `json:"workspaceName"`
	Value         FixedDecimal `json:"value"`
}

type SpaceDashboardAgentsVO struct {
	WorkspaceCount int   `json:"workspaceCount"`
	AgentCount     int64 `json:"agentCount"`
	HumanCount     int64 `json:"humanCount"`
	SquadCount     int64 `json:"squadCount"`
}

type SpaceDashboardDeliveryVO struct {
	Window               SpaceDeliveryWindowVO      `json:"window"`
	WorkitemCount        int64                      `json:"workitemCount"`
	CompletedCount       int64                      `json:"completedCount"`
	InProgressCount      int64                      `json:"inProgressCount"`
	TopCompleted         []SpaceCompletedRankItemVO `json:"topCompleted"`
	TopCompletedTotal    int                        `json:"topCompletedTotal"`
	BottomCompleted      []SpaceCompletedRankItemVO `json:"bottomCompleted"`
	BottomCompletedTotal int                        `json:"bottomCompletedTotal"`
}

type SpaceDashboardCostVO struct {
	Window                 SpaceWindowVO            `json:"window"`
	TotalCredits           FixedDecimal             `json:"totalCredits"`
	DailyAverage           FixedDecimal             `json:"dailyAverage"`
	CompletedWorkitemCount int64                    `json:"completedWorkitemCount"`
	PerCompletedWorkitem   *FixedDecimal            `json:"perCompletedWorkitem"`
	TopCredits             []SpaceCreditsRankItemVO `json:"topCredits"`
	TopCreditsTotal        int                      `json:"topCreditsTotal"`
	BottomCredits          []SpaceCreditsRankItemVO `json:"bottomCredits"`
	BottomCreditsTotal     int                      `json:"bottomCreditsTotal"`
}

func (e *Engine) registerSpaceDashboardRoutes(reg *registry.Registry) {
	handlePhase8(
		reg,
		"spacedashboard.SpaceDashboardController.overview:GET:/api/space-dashboard/overview",
		http.MethodGet,
		"/api/space-dashboard/overview",
		e.handleSpaceDashboardOverview,
	)
}

func (e *Engine) handleSpaceDashboardOverview(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireAuth(r)
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	q := r.URL.Query()
	deliveryStart, ok1 := parseLocalDate(q.Get("deliveryStart"))
	deliveryEnd, ok2 := parseLocalDate(q.Get("deliveryEnd"))
	costStart, ok3 := parseLocalDate(q.Get("costStart"))
	costEnd, ok4 := parseLocalDate(q.Get("costEnd"))
	if !ok1 || !ok2 || !ok3 || !ok4 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	if !validSpaceWindow(deliveryStart, deliveryEnd) || !validSpaceWindow(costStart, costEnd) {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	typeFilter, validTypes := normalizeSpaceWorkTypes(q.Get("workTypes"))
	if !validTypes {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}

	ctx := r.Context()
	platformAdmin := p.IsAdmin
	if !platformAdmin {
		var isAdmin int
		if err := e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT is_admin FROM user WHERE id = ? AND is_deleted = 0`,
			p.UserID,
		).Scan(&isAdmin); err == nil && isAdmin == 1 {
			platformAdmin = true
		}
	}

	scope, err := e.listScopedWorkspaces(ctx, p.UserID, platformAdmin)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
		return
	}
	if len(scope) == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden))
		return
	}

	scopeIDs := make([]int64, len(scope))
	for i, ws := range scope {
		scopeIDs[i] = ws.ID
	}

	deliveryFrom := deliveryStart.StartOfDay()
	deliveryTo := deliveryEnd.AddDate(0, 0, 1).StartOfDay()
	costFrom := costStart.StartOfDay()
	costTo := costEnd.AddDate(0, 0, 1).StartOfDay()

	agentsMap := e.countStandardAgentsByWS(ctx, scopeIDs)
	squadsMap := e.countActiveSquadsByWS(ctx, scopeIDs)
	humanCount := e.countDistinctHumansAcrossWS(ctx, scopeIDs)

	createdMap, inProgressMap := e.countCreatedAndInProgressByWS(ctx, scopeIDs, deliveryFrom, deliveryTo, typeFilter)
	completedMap := e.countCompletedByWS(ctx, scopeIDs, deliveryFrom, deliveryTo, typeFilter)
	completedAllTypes := completedMap
	if len(typeFilter) > 0 {
		completedAllTypes = e.countCompletedByWS(ctx, scopeIDs, deliveryFrom, deliveryTo, nil)
	}
	creditsMap := e.sumCreditsByWS(ctx, scopeIDs, costFrom, costTo)

	effectiveWorkTypes := spaceDashboardAllWorkTypes
	if len(typeFilter) > 0 {
		effectiveWorkTypes = typeFilter
	}

	topComp, topCompTotal := rankCompletedWorkspaces(scope, completedMap, true)
	botComp, botCompTotal := rankCompletedWorkspaces(scope, completedMap, false)

	totalCredits := sumScopeCredits(scope, creditsMap)
	windowDays := int64(daysBetween(costStart, costEnd) + 1)
	dailyAvg := totalCredits.DivInt64(windowDays, 4)
	completedForCost := sumScopeCounts(scope, completedAllTypes)
	var perCompleted *FixedDecimal
	if completedForCost > 0 {
		v := totalCredits.DivInt64(completedForCost, 4)
		perCompleted = &v
	}
	topCred, topCredTotal := rankCreditsWorkspaces(scope, creditsMap, true)
	botCred, botCredTotal := rankCreditsWorkspaces(scope, creditsMap, false)

	vo := SpaceDashboardVO{
		PlatformAdmin:  platformAdmin,
		WorkspaceCount: len(scope),
		Workspaces:     scope,
		Agents: SpaceDashboardAgentsVO{
			WorkspaceCount: len(scope),
			AgentCount:     sumScopeCounts(scope, agentsMap),
			HumanCount:     humanCount,
			SquadCount:     sumScopeCounts(scope, squadsMap),
		},
		Delivery: SpaceDashboardDeliveryVO{
			Window: SpaceDeliveryWindowVO{
				Start:     deliveryStart.String(),
				End:       deliveryEnd.String(),
				WorkTypes: effectiveWorkTypes,
			},
			WorkitemCount:        sumScopeCounts(scope, createdMap),
			CompletedCount:       sumScopeCounts(scope, completedMap),
			InProgressCount:      sumScopeCounts(scope, inProgressMap),
			TopCompleted:         topComp,
			TopCompletedTotal:    topCompTotal,
			BottomCompleted:      botComp,
			BottomCompletedTotal: botCompTotal,
		},
		Cost: SpaceDashboardCostVO{
			Window: SpaceWindowVO{
				Start: costStart.String(),
				End:   costEnd.String(),
			},
			TotalCredits:           totalCredits,
			DailyAverage:           dailyAvg,
			CompletedWorkitemCount: completedForCost,
			PerCompletedWorkitem:   perCompleted,
			TopCredits:             topCred,
			TopCreditsTotal:        topCredTotal,
			BottomCredits:          botCred,
			BottomCreditsTotal:     botCredTotal,
		},
	}
	result.WriteOK(w, vo)
}

func validSpaceWindow(start, end LocalDate) bool {
	if start.After(end) {
		return false
	}
	return daysBetween(start, end)+1 <= spaceDashboardMaxWindowDays
}

func normalizeSpaceWorkTypes(raw string) ([]string, bool) {
	if strings.TrimSpace(raw) == "" {
		return nil, true
	}
	seen := make(map[string]bool)
	out := make([]string, 0, 3)
	for _, tok := range strings.Split(raw, ",") {
		v := strings.ToUpper(strings.TrimSpace(tok))
		if v == "" {
			continue
		}
		if v != "REQ" && v != "BUG" && v != "TASK" {
			return nil, false
		}
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out, true
}

func (e *Engine) listScopedWorkspaces(ctx context.Context, userID int64, platformAdmin bool) ([]SpaceWorkspaceItemVO, error) {
	var rows *sql.Rows
	var err error
	if platformAdmin {
		rows, err = e.d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT id, name FROM org WHERE is_deleted = 0 AND status = 0 ORDER BY id DESC`,
		)
	} else {
		rows, err = e.d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT DISTINCT o.id, o.name
			 FROM org o
			 LEFT JOIN org_member m
			   ON m.tenant_id = o.id
			  AND m.user_id = ?
			  AND m.status = 0
			  AND m.is_deleted = 0
			 LEFT JOIN workspace_role r
			   ON r.id = m.role_id
			  AND r.tenant_id = m.tenant_id
			  AND r.is_deleted = 0
			 WHERE o.is_deleted = 0
			   AND o.status = 0
			   AND (o.owner_id = ? OR r.access_level = 'ADMIN')
			 ORDER BY o.id DESC`,
			userID, userID,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]SpaceWorkspaceItemVO, 0)
	for rows.Next() {
		var item SpaceWorkspaceItemVO
		if err := rows.Scan(&item.ID, &item.Name); err == nil {
			out = append(out, item)
		}
	}
	return out, rows.Err()
}

func (e *Engine) countStandardAgentsByWS(ctx context.Context, wsIDs []int64) map[int64]int64 {
	res := make(map[int64]int64)
	if len(wsIDs) == 0 {
		return res
	}
	args := make([]any, len(wsIDs))
	for i, id := range wsIDs {
		args[i] = id
	}
	q := fmt.Sprintf(`SELECT tenant_id, COUNT(1) FROM agent WHERE tenant_id IN (%s) AND is_deleted = 0 AND kind = 'STANDARD' GROUP BY tenant_id`, inPlaceholders(len(wsIDs)))
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return res
	}
	defer rows.Close()
	for rows.Next() {
		var tid, cnt int64
		if err := rows.Scan(&tid, &cnt); err == nil {
			res[tid] = cnt
		}
	}
	return res
}

func (e *Engine) countActiveSquadsByWS(ctx context.Context, wsIDs []int64) map[int64]int64 {
	res := make(map[int64]int64)
	if len(wsIDs) == 0 {
		return res
	}
	args := make([]any, len(wsIDs))
	for i, id := range wsIDs {
		args[i] = id
	}
	q := fmt.Sprintf(`SELECT tenant_id, COUNT(1) FROM squad WHERE tenant_id IN (%s) AND is_deleted = 0 AND status = 0 GROUP BY tenant_id`, inPlaceholders(len(wsIDs)))
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return res
	}
	defer rows.Close()
	for rows.Next() {
		var tid, cnt int64
		if err := rows.Scan(&tid, &cnt); err == nil {
			res[tid] = cnt
		}
	}
	return res
}

func (e *Engine) countDistinctHumansAcrossWS(ctx context.Context, wsIDs []int64) int64 {
	if len(wsIDs) == 0 {
		return 0
	}
	args := make([]any, len(wsIDs))
	for i, id := range wsIDs {
		args[i] = id
	}
	q := fmt.Sprintf(
		`SELECT COUNT(DISTINCT m.user_id)
		 FROM org_member m
		 JOIN user u ON u.id = m.user_id AND u.is_deleted = 0
		 WHERE m.tenant_id IN (%s) AND m.status = 0 AND m.is_deleted = 0`,
		inPlaceholders(len(wsIDs)),
	)
	var cnt int64
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, q, args...).Scan(&cnt)
	return cnt
}

func matchesTypeFilter(workType string, typeFilter []string) bool {
	if len(typeFilter) == 0 {
		return true
	}
	wt := strings.ToUpper(strings.TrimSpace(workType))
	for _, f := range typeFilter {
		if wt == f {
			return true
		}
	}
	return false
}

func (e *Engine) countCreatedAndInProgressByWS(ctx context.Context, wsIDs []int64, from, to time.Time, typeFilter []string) (map[int64]int64, map[int64]int64) {
	created := make(map[int64]int64)
	inProg := make(map[int64]int64)
	if len(wsIDs) == 0 {
		return created, inProg
	}
	args := make([]any, len(wsIDs))
	for i, id := range wsIDs {
		args[i] = id
	}
	q := fmt.Sprintf(
		`SELECT w.tenant_id, w.work_type, w.gmt_create, COALESCE(sn.category, '')
		 FROM workitem w
		 LEFT JOIN status_node sn ON sn.id = w.status_node_id AND sn.tenant_id = w.tenant_id
		 WHERE w.tenant_id IN (%s) AND w.is_deleted = 0`,
		inPlaceholders(len(wsIDs)),
	)
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return created, inProg
	}
	defer rows.Close()
	for rows.Next() {
		var tid int64
		var wtype, gmtCreate, cat string
		if err := rows.Scan(&tid, &wtype, &gmtCreate, &cat); err != nil {
			continue
		}
		if !matchesTypeFilter(wtype, typeFilter) {
			continue
		}
		ct, ok := parseDBTime(gmtCreate)
		if !ok || ct.Before(from) || !ct.Before(to) {
			continue
		}
		created[tid]++
		catUpper := strings.ToUpper(strings.TrimSpace(cat))
		if catUpper == "INIT" || catUpper == "IN_PROGRESS" {
			inProg[tid]++
		}
	}
	return created, inProg
}

func (e *Engine) countCompletedByWS(ctx context.Context, wsIDs []int64, from, to time.Time, typeFilter []string) map[int64]int64 {
	res := make(map[int64]int64)
	if len(wsIDs) == 0 {
		return res
	}
	args := make([]any, len(wsIDs))
	for i, id := range wsIDs {
		args[i] = id
	}
	// Load all DONE workitems across wsIDs along with their STATUS_CHANGE events to DONE nodes of w.template_id
	q := fmt.Sprintf(
		`SELECT w.tenant_id, w.id, w.work_type, e.gmt_create
		 FROM workitem w
		 JOIN status_node sn ON sn.id = w.status_node_id AND sn.tenant_id = w.tenant_id
		 JOIN workitem_event e ON e.tenant_id = w.tenant_id AND e.workitem_id = w.id AND e.event_type = 'STATUS_CHANGE'
		 JOIN status_node dn ON dn.tenant_id = e.tenant_id AND dn.template_id = w.template_id AND dn.code = e.to_val AND dn.category = 'DONE'
		 WHERE w.tenant_id IN (%s) AND w.is_deleted = 0 AND sn.category = 'DONE'`,
		inPlaceholders(len(wsIDs)),
	)
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return res
	}
	defer rows.Close()

	type wiDone struct {
		tenantID int64
		doneAt   time.Time
	}
	latestByWI := make(map[int64]wiDone)
	for rows.Next() {
		var tid, wid int64
		var wtype, evTimeStr string
		if err := rows.Scan(&tid, &wid, &wtype, &evTimeStr); err != nil {
			continue
		}
		if !matchesTypeFilter(wtype, typeFilter) {
			continue
		}
		evT, ok := parseDBTime(evTimeStr)
		if !ok {
			continue
		}
		if cur, exists := latestByWI[wid]; !exists || evT.After(cur.doneAt) {
			latestByWI[wid] = wiDone{tenantID: tid, doneAt: evT}
		}
	}
	for _, info := range latestByWI {
		if !info.doneAt.Before(from) && info.doneAt.Before(to) {
			res[info.tenantID]++
		}
	}
	return res
}

func (e *Engine) sumCreditsByWS(ctx context.Context, wsIDs []int64, from, to time.Time) map[int64]FixedDecimal {
	res := make(map[int64]FixedDecimal)
	if len(wsIDs) == 0 {
		return res
	}
	args := make([]any, len(wsIDs))
	for i, id := range wsIDs {
		args[i] = id
	}
	for _, tableName := range []string{"dispatch_ai_usage", "agent_conversation_usage"} {
		q := fmt.Sprintf(`SELECT tenant_id, credits, usage_at FROM %s WHERE tenant_id IN (%s)`, tableName, inPlaceholders(len(wsIDs)))
		rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var tid int64
			var cred sql.NullString
			var usageAtStr string
			if err := rows.Scan(&tid, &cred, &usageAtStr); err != nil {
				continue
			}
			ut, ok := parseDBTime(usageAtStr)
			if !ok || ut.Before(from) || !ut.Before(to) {
				continue
			}
			val := scanNullDecimal(cred, 4)
			if existing, ok := res[tid]; ok {
				res[tid] = existing.Add(val).Rescale(4)
			} else {
				res[tid] = val.Rescale(4)
			}
		}
		_ = rows.Close()
	}
	return res
}

func sumScopeCounts(scope []SpaceWorkspaceItemVO, values map[int64]int64) int64 {
	var sum int64
	for _, ws := range scope {
		sum += values[ws.ID]
	}
	return sum
}

func sumScopeCredits(scope []SpaceWorkspaceItemVO, credits map[int64]FixedDecimal) FixedDecimal {
	sum := ZeroDecimal(4)
	for _, ws := range scope {
		if v, ok := credits[ws.ID]; ok {
			sum = sum.Add(v).Rescale(4)
		}
	}
	return sum.Rescale(4)
}

func rankCompletedWorkspaces(scope []SpaceWorkspaceItemVO, completed map[int64]int64, pickMax bool) ([]SpaceCompletedRankItemVO, int) {
	if len(scope) == 0 {
		return make([]SpaceCompletedRankItemVO, 0), 0
	}
	target := completed[scope[0].ID]
	for _, ws := range scope[1:] {
		v := completed[ws.ID]
		if pickMax && v > target {
			target = v
		} else if !pickMax && v < target {
			target = v
		}
	}
	items := make([]SpaceCompletedRankItemVO, 0)
	for _, ws := range scope {
		v := completed[ws.ID]
		if v == target {
			items = append(items, SpaceCompletedRankItemVO{
				WorkspaceID:   ws.ID,
				WorkspaceName: ws.Name,
				Value:         v,
			})
		}
	}
	return items, len(items)
}

func rankCreditsWorkspaces(scope []SpaceWorkspaceItemVO, credits map[int64]FixedDecimal, pickMax bool) ([]SpaceCreditsRankItemVO, int) {
	if len(scope) == 0 {
		return make([]SpaceCreditsRankItemVO, 0), 0
	}
	valOf := func(id int64) FixedDecimal {
		if v, ok := credits[id]; ok {
			return v.Rescale(4)
		}
		return ZeroDecimal(4)
	}
	target := valOf(scope[0].ID)
	for _, ws := range scope[1:] {
		v := valOf(ws.ID)
		cmp := v.Cmp(target)
		if pickMax && cmp > 0 {
			target = v
		} else if !pickMax && cmp < 0 {
			target = v
		}
	}
	items := make([]SpaceCreditsRankItemVO, 0)
	for _, ws := range scope {
		v := valOf(ws.ID)
		if v.Cmp(target) == 0 {
			items = append(items, SpaceCreditsRankItemVO{
				WorkspaceID:   ws.ID,
				WorkspaceName: ws.Name,
				Value:         v,
			})
		}
	}
	return items, len(items)
}
