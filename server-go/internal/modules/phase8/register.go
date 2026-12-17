package phase8

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/modules/phase1"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/authctx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const phaseNumber = 8

var shanghaiLoc = loadShanghaiLocation()

func loadShanghaiLocation() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("Asia/Shanghai", 8*3600)
	}
	return loc
}

// Engine coordinates all Phase 8 services, caches, and scheduled jobs.
type Engine struct {
	d         *app.Deps
	avgSource string

	partMu          sync.Mutex
	partRebuildTime map[int64]time.Time

	analyticsMu    sync.Mutex
	analyticsCache map[int64]*deliveryAnalyticsState

	metricsMu   sync.Mutex
	lastMetrics map[string]any
}

func NewEngine(d *app.Deps) *Engine {
	return &Engine{
		d:               d,
		avgSource:       "FACT",
		partRebuildTime: make(map[int64]time.Time),
		analyticsCache:  make(map[int64]*deliveryAnalyticsState),
		lastMetrics:     make(map[string]any),
	}
}

// Register wires all 31 Phase 8 HTTP routes and 2 Phase 8 scheduled jobs into reg.
func Register(reg *registry.Registry, d *app.Deps) {
	e := NewEngine(d)

	e.registerBackupRoutes(reg)
	e.registerDashboardRoutes(reg)
	e.registerInsightsRoutes(reg)
	e.registerStageAndAnalyticsRoutes(reg)
	e.registerSpaceDashboardRoutes(reg)

	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:insights.HumanAgentParticipationSnapshotScheduler",
		Phase:    phaseNumber,
		Interval: 10 * time.Minute,
		Run: func(ctx context.Context) error {
			return e.RunNightlyParticipationRebuild(ctx)
		},
	})
	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:log.MetricReporter",
		Phase:    phaseNumber,
		Interval: 30 * time.Second,
		Run: func(ctx context.Context) error {
			_ = e.RunMetricReport(ctx)
			return nil
		},
	})
}

func handlePhase8(reg *registry.Registry, ledgerID, method, path string, fn http.HandlerFunc) {
	reg.Handle(registry.RouteMeta{
		LedgerID: ledgerID,
		Phase:    phaseNumber,
		Method:   method,
		Path:     path,
	}, path, fn)
}

// RunNightlyParticipationRebuild executes HumanAgentParticipationSnapshotScheduler logic across active workspaces.
func (e *Engine) RunNightlyParticipationRebuild(ctx context.Context) error {
	if e.d == nil || e.d.Store == nil {
		return nil
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id FROM org WHERE is_deleted = 0 AND status = 0 ORDER BY id ASC`,
	)
	if err != nil {
		return err
	}
	var tenantIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err == nil {
			tenantIDs = append(tenantIDs, id)
		}
	}
	_ = rows.Close()

	dataThrough := todayShanghai().AddDate(0, 0, -1)
	for _, tid := range tenantIDs {
		e.refreshParticipationSnapshot(ctx, tid, dataThrough)
	}
	return nil
}

// RunMetricReport executes MetricReporter periodic gauge/counter snapshot collection.
func (e *Engine) RunMetricReport(ctx context.Context) map[string]any {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	report := map[string]any{
		"namespace":      "autowonder",
		"timestampEpoch": time.Now().Unix(),
		"goroutines":     runtime.NumGoroutine(),
		"heapAllocBytes": mem.HeapAlloc,
		"heapSysBytes":   mem.HeapSys,
	}

	if e.d != nil && e.d.Store != nil {
		var runningDispatches, activeWorkspaces int64
		_ = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM org WHERE is_deleted = 0 AND status = 0`,
		).Scan(&activeWorkspaces)
		_ = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM dispatch WHERE is_deleted = 0 AND status = 'RUNNING'`,
		).Scan(&runningDispatches)
		report["activeWorkspaces"] = activeWorkspaces
		report["runningDispatches"] = runningDispatches
	}

	e.metricsMu.Lock()
	e.lastMetrics = report
	e.metricsMu.Unlock()

	if e.d != nil && e.d.KV != nil {
		if raw, err := json.Marshal(report); err == nil {
			e.d.KV.Set("autowonder:metrics:latest", string(raw), 10*time.Minute)
		}
	}
	return report
}

func requireAuth(r *http.Request) (*authctx.Principal, *result.BizError) {
	p := authctx.FromRequest(r)
	if p == nil || p.UserID <= 0 {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	return p, nil
}

func requireWorkspace(r *http.Request, requiredLevel, action string) (*authctx.Principal, *result.BizError) {
	p := authctx.FromRequest(r)
	if p == nil || p.UserID <= 0 {
		return nil, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized)
	}
	if p.CurrentWorkspaceID <= 0 {
		return nil, result.FromErrorDef(result.ErrWorkspaceNotMember, http.StatusForbidden)
	}
	return phase1.RequireWorkspaceAccess(r, requiredLevel, action)
}

func nowMillisStr() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
}

func nowISOInstant() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
}

func formatISOInstant(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05Z")
}

func formatShanghaiDateTime(t time.Time) string {
	return t.In(shanghaiLoc).Format("2006-01-02 15:04:05")
}

// LocalDate represents a calendar date YYYY-MM-DD in Asia/Shanghai.
type LocalDate struct {
	Year  int
	Month time.Month
	Day   int
}

func parseLocalDate(raw string) (LocalDate, bool) {
	s := strings.TrimSpace(raw)
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return LocalDate{}, false
	}
	t, err := time.ParseInLocation("2006-01-02", s, shanghaiLoc)
	if err != nil {
		return LocalDate{}, false
	}
	if t.Format("2006-01-02") != s {
		return LocalDate{}, false
	}
	return LocalDate{Year: t.Year(), Month: t.Month(), Day: t.Day()}, true
}

func todayShanghai() LocalDate {
	now := time.Now().In(shanghaiLoc)
	return LocalDate{Year: now.Year(), Month: now.Month(), Day: now.Day()}
}

func localDateOfTime(t time.Time) LocalDate {
	inZone := t.In(shanghaiLoc)
	return LocalDate{Year: inZone.Year(), Month: inZone.Month(), Day: inZone.Day()}
}

func (d LocalDate) StartOfDay() time.Time {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, shanghaiLoc)
}

func (d LocalDate) String() string {
	return fmt.Sprintf("%04d-%02d-%02d", d.Year, int(d.Month), d.Day)
}

func (d LocalDate) AddDate(years, months, days int) LocalDate {
	t := d.StartOfDay().AddDate(years, months, days)
	return LocalDate{Year: t.Year(), Month: t.Month(), Day: t.Day()}
}

func (d LocalDate) After(other LocalDate) bool {
	if d.Year != other.Year {
		return d.Year > other.Year
	}
	if d.Month != other.Month {
		return d.Month > other.Month
	}
	return d.Day > other.Day
}

func (d LocalDate) Before(other LocalDate) bool {
	return other.After(d)
}

func (d LocalDate) Equal(other LocalDate) bool {
	return d.Year == other.Year && d.Month == other.Month && d.Day == other.Day
}

func daysBetween(start, end LocalDate) int {
	a := time.Date(start.Year, start.Month, start.Day, 0, 0, 0, 0, time.UTC)
	b := time.Date(end.Year, end.Month, end.Day, 0, 0, 0, 0, time.UTC)
	return int(b.Sub(a) / (24 * time.Hour))
}

func (d LocalDate) Weekday() time.Weekday {
	return d.StartOfDay().Weekday()
}

func (d LocalDate) PreviousOrSameMonday() LocalDate {
	wd := d.Weekday()
	offset := 0
	if wd == time.Sunday {
		offset = -6
	} else {
		offset = -int(wd - time.Monday)
	}
	return d.AddDate(0, 0, offset)
}

func parseDBTime(raw any) (time.Time, bool) {
	switch v := raw.(type) {
	case nil:
		return time.Time{}, false
	case time.Time:
		if v.IsZero() {
			return time.Time{}, false
		}
		return v.UTC(), true
	case sql.NullString:
		if !v.Valid {
			return time.Time{}, false
		}
		return parseDBTimeString(v.String)
	case sql.NullTime:
		if !v.Valid {
			return time.Time{}, false
		}
		return v.Time.UTC(), true
	case []byte:
		return parseDBTimeString(string(v))
	case string:
		return parseDBTimeString(v)
	default:
		return parseDBTimeString(fmt.Sprint(v))
	}
}

func parseDBTimeString(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	tzLayouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999 -0700 MST",
		"2006-01-02 15:04:05 -0700 MST",
	}
	for _, layout := range tzLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	utcLayouts := []string{
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
		"2006-01-02",
	}
	for _, layout := range utcLayouts {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10.0
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100.0
}

// FixedDecimal represents an exact base-10 scaled decimal matching Java BigDecimal (HALF_UP) and marshals as an unquoted JSON number.
type FixedDecimal struct {
	unscaled *big.Int
	scale    int
}

func ZeroDecimal(scale int) FixedDecimal {
	return FixedDecimal{unscaled: big.NewInt(0), scale: scale}
}

func DecimalFromInt64(v int64, scale int) FixedDecimal {
	mul := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(scale)), nil)
	u := new(big.Int).Mul(big.NewInt(v), mul)
	return FixedDecimal{unscaled: u, scale: scale}
}

func ParseDecimal(raw string, targetScale int) FixedDecimal {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ZeroDecimal(targetScale)
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return ZeroDecimal(targetScale)
		}
		r = new(big.Rat).SetFloat64(f)
	}
	return ratToFixedHalfUp(r, targetScale)
}

func ratToFixedHalfUp(r *big.Rat, scale int) FixedDecimal {
	if r == nil || r.Sign() == 0 {
		return ZeroDecimal(scale)
	}
	sign := r.Sign()
	absR := new(big.Rat).Abs(r)
	pow := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(scale)), nil)
	scaledNum := new(big.Int).Mul(absR.Num(), pow)
	den := absR.Denom()

	quo, rem := new(big.Int).QuoRem(scaledNum, den, new(big.Int))
	twiceRem := new(big.Int).Mul(rem, big.NewInt(2))
	if twiceRem.Cmp(den) >= 0 {
		quo.Add(quo, big.NewInt(1))
	}
	if sign < 0 {
		quo.Neg(quo)
	}
	return FixedDecimal{unscaled: quo, scale: scale}
}

func (d FixedDecimal) ensureInit() *big.Int {
	if d.unscaled == nil {
		return big.NewInt(0)
	}
	return d.unscaled
}

func (d FixedDecimal) Scale() int {
	return d.scale
}

func (d FixedDecimal) Rescale(newScale int) FixedDecimal {
	if newScale == d.scale {
		return FixedDecimal{unscaled: new(big.Int).Set(d.ensureInit()), scale: d.scale}
	}
	den := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(d.scale)), nil)
	r := new(big.Rat).SetFrac(d.ensureInit(), den)
	return ratToFixedHalfUp(r, newScale)
}

func (d FixedDecimal) Add(other FixedDecimal) FixedDecimal {
	targetScale := d.scale
	if other.scale > targetScale {
		targetScale = other.scale
	}
	a := d.Rescale(targetScale)
	b := other.Rescale(targetScale)
	return FixedDecimal{
		unscaled: new(big.Int).Add(a.ensureInit(), b.ensureInit()),
		scale:    targetScale,
	}
}

func (d FixedDecimal) Sub(other FixedDecimal) FixedDecimal {
	targetScale := d.scale
	if other.scale > targetScale {
		targetScale = other.scale
	}
	a := d.Rescale(targetScale)
	b := other.Rescale(targetScale)
	return FixedDecimal{
		unscaled: new(big.Int).Sub(a.ensureInit(), b.ensureInit()),
		scale:    targetScale,
	}
}

func (d FixedDecimal) DivInt64(divisor int64, outScale int) FixedDecimal {
	if divisor == 0 {
		return ZeroDecimal(outScale)
	}
	den := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(d.scale)), nil)
	den.Mul(den, big.NewInt(divisor))
	r := new(big.Rat).SetFrac(d.ensureInit(), den)
	return ratToFixedHalfUp(r, outScale)
}

func (d FixedDecimal) DivDecimal(divisor FixedDecimal, outScale int) FixedDecimal {
	if divisor.Sign() == 0 {
		return ZeroDecimal(outScale)
	}
	numPow := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(divisor.scale)), nil)
	denPow := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(d.scale)), nil)
	num := new(big.Int).Mul(d.ensureInit(), numPow)
	den := new(big.Int).Mul(divisor.ensureInit(), denPow)
	r := new(big.Rat).SetFrac(num, den)
	return ratToFixedHalfUp(r, outScale)
}

func (d FixedDecimal) Sign() int {
	return d.ensureInit().Sign()
}

func (d FixedDecimal) Cmp(other FixedDecimal) int {
	targetScale := d.scale
	if other.scale > targetScale {
		targetScale = other.scale
	}
	a := d.Rescale(targetScale)
	b := other.Rescale(targetScale)
	return a.ensureInit().Cmp(b.ensureInit())
}

func (d FixedDecimal) String() string {
	u := new(big.Int).Set(d.ensureInit())
	neg := u.Sign() < 0
	if neg {
		u.Neg(u)
	}
	digits := u.String()
	if d.scale <= 0 {
		if neg {
			return "-" + digits
		}
		return digits
	}
	if len(digits) <= d.scale {
		digits = strings.Repeat("0", d.scale-len(digits)+1) + digits
	}
	split := len(digits) - d.scale
	out := digits[:split] + "." + digits[split:]
	if neg {
		return "-" + out
	}
	return out
}

func (d FixedDecimal) MarshalJSON() ([]byte, error) {
	return []byte(d.String()), nil
}

func scanNullDecimal(ns sql.NullString, scale int) FixedDecimal {
	if !ns.Valid || strings.TrimSpace(ns.String) == "" {
		return ZeroDecimal(scale)
	}
	return ParseDecimal(ns.String, scale)
}

func nullStrPtr(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	v := ns.String
	return &v
}

func nullInt64Ptr(ni sql.NullInt64) *int64 {
	if !ni.Valid {
		return nil
	}
	v := ni.Int64
	return &v
}

func inPlaceholders(n int) string {
	if n <= 0 {
		return "NULL"
	}
	return strings.TrimRight(strings.Repeat("?,", n), ",")
}

// classifyKanbanCategory implements WorkitemDao.kanbanCategoryExpr in Go so SQLite and MySQL share 100% identical semantics.
func classifyKanbanCategory(statusCategory, assigneeType string, hasAssigneeRef, dispatchStarted, dispatchActive, pendingHumanReq bool) string {
	cat := strings.ToUpper(strings.TrimSpace(statusCategory))
	if cat == "CANCELED" {
		return "CANCELED"
	}
	if cat == "DONE" {
		return "DONE"
	}
	if (cat == "INIT" || cat == "IN_PROGRESS") &&
		((assigneeType == "HUMAN" && hasAssigneeRef) ||
			(assigneeType == "EXTERNAL" && !dispatchActive) ||
			pendingHumanReq) &&
		dispatchStarted {
		return "PENDING_DECISION"
	}
	if dispatchActive {
		return "IN_PROGRESS"
	}
	if cat == "IN_PROGRESS" {
		return "IN_PROGRESS"
	}
	return "NEW"
}

type workitemDispatchFacts struct {
	started         map[int64]bool
	active          map[int64]bool
	pendingHumanReq map[int64]bool
}

func loadWorkitemDispatchFacts(ctx context.Context, d *app.Deps, tenantID int64) workitemDispatchFacts {
	facts := workitemDispatchFacts{
		started:         make(map[int64]bool),
		active:          make(map[int64]bool),
		pendingHumanReq: make(map[int64]bool),
	}
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT workitem_id, status FROM dispatch
		 WHERE tenant_id = ? AND is_deleted = 0 AND source_type = 'WORKITEM'`,
		tenantID,
	)
	if err == nil {
		for rows.Next() {
			var wid int64
			var st string
			if err := rows.Scan(&wid, &st); err == nil {
				switch st {
				case "DISPATCHED", "ACKED", "RUNNING", "PAUSING", "PAUSED", "PAUSE_FAILED", "WAITING_FOR_PAUSE":
					facts.started[wid] = true
					facts.active[wid] = true
				case "SUCCEEDED", "FAILED", "TIMEOUT", "CANCELED":
					facts.started[wid] = true
				}
			}
		}
		_ = rows.Close()
	}

	now := time.Now().UTC()
	rRows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT dp.workitem_id, r.expires_at
		 FROM dispatch_request r
		 JOIN dispatch dp ON dp.id = r.dispatch_id AND dp.tenant_id = r.tenant_id
		 WHERE dp.tenant_id = ? AND dp.is_deleted = 0 AND dp.source_type = 'WORKITEM'
		   AND dp.status IN ('ACKED', 'RUNNING')
		   AND r.kind IN ('INPUT', 'APPROVAL') AND r.status = 'PENDING'`,
		tenantID,
	)
	if err == nil {
		for rRows.Next() {
			var wid int64
			var exp sql.NullString
			if err := rRows.Scan(&wid, &exp); err == nil {
				if !exp.Valid || strings.TrimSpace(exp.String) == "" {
					facts.pendingHumanReq[wid] = true
				} else if expTime, ok := parseDBTime(exp); ok && expTime.After(now) {
					facts.pendingHumanReq[wid] = true
				}
			}
		}
		_ = rRows.Close()
	}
	return facts
}
