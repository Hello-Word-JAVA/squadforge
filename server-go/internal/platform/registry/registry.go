package registry

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type RouteMeta struct {
	LedgerID string `json:"ledgerId"`
	Phase    int    `json:"phase"`
	Method   string `json:"method"`
	Path     string `json:"path"`
}

type McpToolMeta struct {
	Name        string         `json:"name"`
	Phase       int            `json:"phase"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"inputSchema,omitempty"`
}

type JobMeta struct {
	LedgerID   string                         `json:"ledgerId"`
	Phase      int                            `json:"phase"`
	IntervalMs int64                          `json:"intervalMs"`
	HasRunner  bool                           `json:"hasRunner"`
	Interval   time.Duration                  `json:"-"`
	Run        func(ctx context.Context) error `json:"-"`
}

type JobRuntimeStat struct {
	LedgerID  string
	Phase     int
	Interval  time.Duration
	HasRunner bool
	RunCount  int64
	LastRunAt time.Time
	LastError string
}

type jobRuntimeEntry struct {
	meta      JobMeta
	running   atomic.Bool
	statMu    sync.Mutex
	runCount  int64
	lastRunAt time.Time
	lastError string
}

type WsMeta struct {
	Path  string `json:"path"`
	Phase int    `json:"phase"`
}

type Manifest struct {
	Routes        []RouteMeta   `json:"routes"`
	McpTools      []McpToolMeta `json:"mcpTools"`
	ScheduledJobs []JobMeta     `json:"scheduledJobs"`
	WsEndpoints   []WsMeta      `json:"wsEndpoints"`
}

type Middleware func(http.Handler) http.Handler

type pathParamsKey struct{}

// PathParam extracts a named `{param}` captured by the Spring-compatible router (or Go 1.22 r.PathValue fallback).
func PathParam(r *http.Request, name string) string {
	if r == nil {
		return ""
	}
	if m, ok := r.Context().Value(pathParamsKey{}).(map[string]string); ok {
		if v, exists := m[name]; exists {
			return v
		}
	}
	return r.PathValue(name)
}

type routeEntry struct {
	meta     RouteMeta
	segments []routeSeg
	handler  http.HandlerFunc
}

type routeSeg struct {
	raw       string
	isParam   bool
	paramName string
}

// Registry provides a Spring-MVC-compatible HTTP router (supporting `{id}` alongside `{workspaceId}/sub`
// without Go ServeMux wildcard-name conflicts, plus `ANY` method bindings) and exports full parity manifests.
type Registry struct {
	mu          sync.RWMutex
	entries     []routeEntry
	routes      []RouteMeta
	mcpTools    []McpToolMeta
	jobs        []JobMeta
	jobEntries  []*jobRuntimeEntry
	wsEndpoints []WsMeta
	prefixes    []prefixMount
	fallback    http.Handler
	middlewares []Middleware
}

type prefixMount struct {
	prefix  string
	handler http.Handler
}

func New() *Registry {
	return &Registry{}
}

func (r *Registry) Use(mw Middleware) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.middlewares = append(r.middlewares, mw)
}

func (r *Registry) MountPrefix(prefix string, h http.Handler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.prefixes = append(r.prefixes, prefixMount{prefix: prefix, handler: h})
}

func (r *Registry) SetFallback(h http.Handler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fallback = h
}

func (r *Registry) Handle(meta RouteMeta, pattern string, handler http.HandlerFunc) {
	if pattern == "" {
		pattern = meta.Path
	}
	segs := parseSegments(pattern)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.routes = append(r.routes, meta)
	r.entries = append(r.entries, routeEntry{
		meta:     meta,
		segments: segs,
		handler:  handler,
	})
}

func (r *Registry) RegisterMcpTool(meta McpToolMeta) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.mcpTools = append(r.mcpTools, meta)
}

func (r *Registry) RegisterJob(meta JobMeta) {
	if meta.Interval <= 0 && meta.IntervalMs > 0 {
		meta.Interval = time.Duration(meta.IntervalMs) * time.Millisecond
	}
	if meta.Interval <= 0 && meta.Run != nil {
		meta.Interval = 30 * time.Second
	}
	if meta.Interval > 0 {
		meta.IntervalMs = meta.Interval.Milliseconds()
	}
	meta.HasRunner = meta.Run != nil

	r.mu.Lock()
	defer r.mu.Unlock()
	r.jobs = append(r.jobs, meta)
	r.jobEntries = append(r.jobEntries, &jobRuntimeEntry{meta: meta})
}

func (e *jobRuntimeEntry) executeOnce(ctx context.Context) error {
	if e.meta.Run == nil {
		return fmt.Errorf("job %s has no runner attached", e.meta.LedgerID)
	}
	if !e.running.CompareAndSwap(false, true) {
		return nil
	}
	defer e.running.Store(false)

	var runErr error
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				runErr = fmt.Errorf("panic in job %s: %v", e.meta.LedgerID, rec)
			}
		}()
		runErr = e.meta.Run(ctx)
	}()

	now := time.Now().UTC()
	e.statMu.Lock()
	e.runCount++
	e.lastRunAt = now
	if runErr != nil {
		e.lastError = runErr.Error()
	} else {
		e.lastError = ""
	}
	e.statMu.Unlock()
	return runErr
}

// StartJobs starts supervised, non-overlapping background periodic workers for every registered job
// with `Run != nil`, returning an idempotent `stop` function that cancels tickers and waits for in-flight ticks.
func (r *Registry) StartJobs(parentCtx context.Context) func() {
	r.mu.RLock()
	entries := append([]*jobRuntimeEntry(nil), r.jobEntries...)
	r.mu.RUnlock()

	ctx, cancel := context.WithCancel(parentCtx)
	var wg sync.WaitGroup
	for _, ent := range entries {
		if ent.meta.Run == nil || ent.meta.Interval <= 0 {
			continue
		}
		entry := ent
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticker := time.NewTicker(entry.meta.Interval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if ctx.Err() != nil {
						return
					}
					_ = entry.executeOnce(ctx)
				}
			}
		}()
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			wg.Wait()
		})
	}
}

// RunAllJobsOnce executes one synchronous tick of every registered job (used by lifecycle verification tests).
func (r *Registry) RunAllJobsOnce(ctx context.Context) map[string]error {
	r.mu.RLock()
	entries := append([]*jobRuntimeEntry(nil), r.jobEntries...)
	r.mu.RUnlock()

	errs := make(map[string]error, len(entries))
	for _, ent := range entries {
		errs[ent.meta.LedgerID] = ent.executeOnce(ctx)
	}
	return errs
}

// JobStats returns runtime telemetry for all registered scheduled jobs.
func (r *Registry) JobStats() []JobRuntimeStat {
	r.mu.RLock()
	entries := append([]*jobRuntimeEntry(nil), r.jobEntries...)
	r.mu.RUnlock()

	out := make([]JobRuntimeStat, 0, len(entries))
	for _, ent := range entries {
		ent.statMu.Lock()
		out = append(out, JobRuntimeStat{
			LedgerID:  ent.meta.LedgerID,
			Phase:     ent.meta.Phase,
			Interval:  ent.meta.Interval,
			HasRunner: ent.meta.HasRunner,
			RunCount:  ent.runCount,
			LastRunAt: ent.lastRunAt,
			LastError: ent.lastError,
		})
		ent.statMu.Unlock()
	}
	return out
}

func (r *Registry) RegisterWS(meta WsMeta, handler http.HandlerFunc) {
	segs := parseSegments(meta.Path)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.wsEndpoints = append(r.wsEndpoints, meta)
	r.entries = append(r.entries, routeEntry{
		meta: RouteMeta{
			LedgerID: "ws:" + meta.Path,
			Phase:    meta.Phase,
			Method:   http.MethodGet,
			Path:     meta.Path,
		},
		segments: segs,
		handler:  handler,
	})
}

func (r *Registry) Handler() http.Handler {
	var base http.Handler = http.HandlerFunc(r.dispatchHTTP)
	r.mu.RLock()
	mws := append([]Middleware(nil), r.middlewares...)
	r.mu.RUnlock()
	for i := len(mws) - 1; i >= 0; i-- {
		base = mws[i](base)
	}
	return base
}

func (r *Registry) dispatchHTTP(w http.ResponseWriter, req *http.Request) {
	reqPath := req.URL.Path
	if reqPath == "" {
		reqPath = "/"
	}

	r.mu.RLock()
	prefixes := r.prefixes
	entries := r.entries
	fb := r.fallback
	r.mu.RUnlock()

	for _, pm := range prefixes {
		if strings.HasPrefix(reqPath, pm.prefix) {
			pm.handler.ServeHTTP(w, req)
			return
		}
	}

	reqSegs := splitCleanPath(reqPath)
	preserveTrailingSlash := len(reqPath) > 1 && strings.HasSuffix(reqPath, "/")

	var best *routeEntry
	var bestParams map[string]string
	bestScore := -1
	methodMatchedForPath := false

	for i := range entries {
		e := &entries[i]
		eTrailing := len(e.meta.Path) > 1 && strings.HasSuffix(e.meta.Path, "/")
		params, score, ok := matchSegments(e.segments, reqSegs)
		if !ok {
			continue
		}
		methodOK := e.meta.Method == "ANY" || strings.EqualFold(e.meta.Method, req.Method) ||
			(req.Method == http.MethodHead && strings.EqualFold(e.meta.Method, http.MethodGet))
		if !methodOK {
			methodMatchedForPath = true
			continue
		}
		// Prefer exact method over ANY, and exact trailing-slash match when both `/rpc` and `/rpc/` exist
		if e.meta.Method != "ANY" {
			score += 10
		}
		if eTrailing == preserveTrailingSlash {
			score += 5
		}
		if score > bestScore {
			bestScore = score
			best = e
			bestParams = params
		}
	}

	if best != nil {
		if len(bestParams) > 0 {
			ctx := context.WithValue(req.Context(), pathParamsKey{}, bestParams)
			req = req.WithContext(ctx)
		}
		best.handler(w, req)
		return
	}

	if methodMatchedForPath {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	if fb != nil {
		fb.ServeHTTP(w, req)
		return
	}
	http.NotFound(w, req)
}

func parseSegments(pattern string) []routeSeg {
	parts := splitCleanPath(pattern)
	segs := make([]routeSeg, 0, len(parts))
	for _, p := range parts {
		if strings.HasPrefix(p, "{") && strings.HasSuffix(p, "}") {
			inner := p[1 : len(p)-1]
			if colon := strings.IndexByte(inner, ':'); colon != -1 {
				inner = inner[:colon]
			}
			segs = append(segs, routeSeg{raw: p, isParam: true, paramName: strings.TrimSpace(inner)})
		} else {
			segs = append(segs, routeSeg{raw: p})
		}
	}
	return segs
}

func splitCleanPath(p string) []string {
	trimmed := strings.Trim(p, "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}

func matchSegments(pattern []routeSeg, actual []string) (map[string]string, int, bool) {
	if len(pattern) != len(actual) {
		return nil, 0, false
	}
	score := 0
	var params map[string]string
	for i, seg := range pattern {
		if seg.isParam {
			if params == nil {
				params = make(map[string]string, 2)
			}
			params[seg.paramName] = actual[i]
			score += 1
		} else {
			if seg.raw != actual[i] {
				return nil, 0, false
			}
			score += 100
		}
	}
	return params, score, true
}

func (r *Registry) ExportManifest() Manifest {
	r.mu.RLock()
	defer r.mu.RUnlock()
	routesCopy := make([]RouteMeta, len(r.routes))
	copy(routesCopy, r.routes)
	mcpCopy := make([]McpToolMeta, len(r.mcpTools))
	copy(mcpCopy, r.mcpTools)
	jobsCopy := make([]JobMeta, len(r.jobs))
	copy(jobsCopy, r.jobs)
	wsCopy := make([]WsMeta, len(r.wsEndpoints))
	copy(wsCopy, r.wsEndpoints)
	return Manifest{
		Routes:        routesCopy,
		McpTools:      mcpCopy,
		ScheduledJobs: jobsCopy,
		WsEndpoints:   wsCopy,
	}
}
