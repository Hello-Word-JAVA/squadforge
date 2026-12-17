package phase8

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/modules/phase1"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/crypto"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/db"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/jwt"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/kv"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/storage"
)

type phase8SpecFile struct {
	Phase      int `json:"phase"`
	HTTPRoutes []struct {
		ID     string `json:"id"`
		Phase  int    `json:"phase"`
		Method string `json:"method"`
		Path   string `json:"path"`
	} `json:"http_routes"`
	ScheduledJobs []struct {
		ID    string `json:"id"`
		Phase int    `json:"phase"`
	} `json:"scheduled_jobs"`
}

func TestPhase8ManifestParityAndNoStubs(t *testing.T) {
	specBytes, err := os.ReadFile(filepath.FromSlash("../../../../spec/phases/phase_8.json"))
	if err != nil {
		t.Fatalf("read phase_8.json: %v", err)
	}
	var spec phase8SpecFile
	if err := json.Unmarshal(specBytes, &spec); err != nil {
		t.Fatalf("parse phase_8.json: %v", err)
	}
	if len(spec.HTTPRoutes) != 31 {
		t.Fatalf("expected 31 routes in phase_8.json, got %d", len(spec.HTTPRoutes))
	}
	if len(spec.ScheduledJobs) != 2 {
		t.Fatalf("expected 2 scheduled jobs in phase_8.json, got %d", len(spec.ScheduledJobs))
	}

	reg := registry.New()
	Register(reg, &app.Deps{})
	manifest := reg.ExportManifest()

	wantRoutes := make(map[string]registry.RouteMeta, len(spec.HTTPRoutes))
	for _, hr := range spec.HTTPRoutes {
		wantRoutes[hr.ID] = registry.RouteMeta{
			LedgerID: hr.ID,
			Phase:    hr.Phase,
			Method:   hr.Method,
			Path:     hr.Path,
		}
	}

	gotRoutes := make(map[string]registry.RouteMeta, len(manifest.Routes))
	for _, gr := range manifest.Routes {
		if _, dup := gotRoutes[gr.LedgerID]; dup {
			t.Fatalf("duplicate route registration for %s", gr.LedgerID)
		}
		gotRoutes[gr.LedgerID] = gr
	}

	for id, want := range wantRoutes {
		got, ok := gotRoutes[id]
		if !ok {
			t.Errorf("MISSING Phase 8 route: %s (%s %s)", id, want.Method, want.Path)
			continue
		}
		if got.Phase != want.Phase || got.Method != want.Method || got.Path != want.Path {
			t.Errorf("MISMATCH Phase 8 route %s: got=%+v want=%+v", id, got, want)
		}
	}
	for id, got := range gotRoutes {
		if _, ok := wantRoutes[id]; !ok {
			t.Errorf("EXTRA unexpected Phase 8 route: %s (%+v)", id, got)
		}
	}

	wantJobs := make(map[string]int, len(spec.ScheduledJobs))
	for _, sj := range spec.ScheduledJobs {
		wantJobs[sj.ID] = sj.Phase
	}
	gotJobs := make(map[string]int, len(manifest.ScheduledJobs))
	for _, gj := range manifest.ScheduledJobs {
		if _, dup := gotJobs[gj.LedgerID]; dup {
			t.Fatalf("duplicate scheduled job registration for %s", gj.LedgerID)
		}
		gotJobs[gj.LedgerID] = gj.Phase
	}
	for id, phase := range wantJobs {
		gotPhase, ok := gotJobs[id]
		if !ok {
			t.Errorf("MISSING Phase 8 scheduled job: %s", id)
			continue
		}
		if gotPhase != phase {
			t.Errorf("MISMATCH Phase 8 scheduled job %s phase: got=%d want=%d", id, gotPhase, phase)
		}
	}
	for id := range gotJobs {
		if _, ok := wantJobs[id]; !ok {
			t.Errorf("EXTRA unexpected Phase 8 scheduled job: %s", id)
		}
	}

	// Verify no forbidden markers exist in any .go file in phase8
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	forbidden := []string{"TO" + "DO", "FIX" + "ME"}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".go") {
			continue
		}
		src, err := os.ReadFile(ent.Name())
		if err != nil {
			t.Fatalf("read %s: %v", ent.Name(), err)
		}
		txt := string(src)
		for _, marker := range forbidden {
			if strings.Contains(txt, marker) {
				t.Errorf("file %s contains forbidden stub marker %q", ent.Name(), marker)
			}
		}
	}
}

type phase8TestEnv struct {
	srv     *httptest.Server
	deps    *app.Deps
	storage *storage.LocalSigV4Storage
	s3Root  string
}

func setupPhase8TestEnv(t *testing.T) *phase8TestEnv {
	t.Helper()
	dbPath := filepath.ToSlash(filepath.Join(t.TempDir(), "phase8.db"))
	store, err := db.OpenSQLite("file:" + dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.MigrateAndSeed(context.Background()); err != nil {
		t.Fatalf("migrate sqlite: %v", err)
	}

	mk, err := crypto.GenerateMasterKeyBase64()
	if err != nil {
		t.Fatalf("master key: %v", err)
	}
	sc, err := crypto.NewSecretCrypto(mk)
	if err != nil {
		t.Fatalf("secret crypto: %v", err)
	}
	js, err := jwt.NewService("phase8-integration-test-jwt-secret-key-32b!!", 7200, 31536000)
	if err != nil {
		t.Fatalf("jwt service: %v", err)
	}

	s3Root := filepath.Join(t.TempDir(), "s3")
	reg := registry.New()

	// Create server first so LocalSigV4Storage uses the live test server URL for presigned S3 downloads
	srv := httptest.NewUnstartedServer(nil)
	srv.Start()
	t.Cleanup(srv.Close)

	st, err := storage.NewLocalSigV4Storage(s3Root, srv.URL, "ak-phase8", "sk-phase8")
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	cfg := app.DefaultConfig(srv.URL)
	deps := &app.Deps{
		Config:  cfg,
		Store:   store,
		KV:      kv.NewMemoryStore(),
		Storage: st,
		Crypto:  sc,
		JWT:     js,
	}

	reg.Use(phase1.BuildAuthMiddleware(deps))
	reg.MountPrefix("/s3/", st)
	Register(reg, deps)
	srv.Config.Handler = reg.Handler()

	return &phase8TestEnv{
		srv:     srv,
		deps:    deps,
		storage: st,
		s3Root:  s3Root,
	}
}

func (env *phase8TestEnv) issueToken(t *testing.T, userID int64, wsID *int64) string {
	t.Helper()
	tok, err := env.deps.JWT.SignAccess(jwt.TokenPayload{
		JTI:                fmt.Sprintf("jti-%d-%d", userID, time.Now().UnixNano()),
		UserID:             userID,
		CurrentWorkspaceID: wsID,
	})
	if err != nil {
		t.Fatalf("sign access token: %v", err)
	}
	return tok
}

func (env *phase8TestEnv) doJSON(t *testing.T, method, pathAndQuery, token string, body any) (int, map[string]any) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, env.srv.URL+pathAndQuery, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("http do %s %s: %v", method, pathAndQuery, err)
	}
	defer resp.Body.Close()
	var parsed map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		t.Fatalf("decode response %s %s: %v", method, pathAndQuery, err)
	}
	return resp.StatusCode, parsed
}

func mustExec(t *testing.T, store *db.Store, query string, args ...any) int64 {
	t.Helper()
	res, err := store.DB.Exec(query, args...)
	if err != nil {
		t.Fatalf("exec failed: %v\nSQL: %s", err, query)
	}
	id, _ := res.LastInsertId()
	return id
}

func TestPhase8DashboardSpaceDashboardInsightsAndBackupIntegration(t *testing.T) {
	env := setupPhase8TestEnv(t)
	store := env.deps.Store

	now := time.Now().UTC()
	todayStr := todayShanghai().String()
	yesterdayStr := todayShanghai().AddDate(0, 0, -1).String()

	tCreate := now.Add(-40 * time.Minute).Format("2006-01-02T15:04:05.000Z")
	tAssignAgent := now.Add(-30 * time.Minute).Format("2006-01-02T15:04:05.000Z")
	tStepStart := now.Add(-28 * time.Minute).Format("2006-01-02T15:04:05.000Z")
	tStepDone := now.Add(-18 * time.Minute).Format("2006-01-02T15:04:05.000Z")
	tAssignHuman := now.Add(-15 * time.Minute).Format("2006-01-02T15:04:05.000Z")
	tDone := now.Add(-10 * time.Minute).Format("2006-01-02T15:04:05.000Z")

	// 1. Seed Users: manager (non-platform-admin owner/admin), developer (READ_WRITE), viewer (READ_ONLY)
	managerID := mustExec(t, store,
		`INSERT INTO user (username, email, password_hash, nickname, status, is_admin, is_deleted, gmt_create, gmt_modified)
		 VALUES ('manager', 'manager@example.com', 'hash', 'Manager Lin', 0, 0, 0, ?, ?)`, tCreate, tCreate)
	devID := mustExec(t, store,
		`INSERT INTO user (username, email, password_hash, nickname, status, is_admin, is_deleted, gmt_create, gmt_modified)
		 VALUES ('devuser', 'dev@example.com', 'hash', 'Dev Chen', 0, 0, 0, ?, ?)`, tCreate, tCreate)
	viewerID := mustExec(t, store,
		`INSERT INTO user (username, email, password_hash, nickname, status, is_admin, is_deleted, gmt_create, gmt_modified)
		 VALUES ('viewer', 'viewer@example.com', 'hash', 'Viewer Wu', 0, 0, 0, ?, ?)`, tCreate, tCreate)

	// 2. Seed Workspaces: ws1 (owned by manager), ws2 (manager holds ADMIN role), ws3 (disabled)
	ws1ID := mustExec(t, store,
		`INSERT INTO org (name, slug, description, owner_id, status, is_deleted, version, gmt_create, gmt_modified)
		 VALUES ('Alpha Workspace', 'alpha-ws', 'Primary workspace', ?, 0, 0, 0, ?, ?)`, managerID, tCreate, tCreate)
	ws2ID := mustExec(t, store,
		`INSERT INTO org (name, slug, description, owner_id, status, is_deleted, version, gmt_create, gmt_modified)
		 VALUES ('Beta Workspace', 'beta-ws', 'Secondary workspace', ?, 0, 0, 0, ?, ?)`, devID, tCreate, tCreate)
	ws3DisabledID := mustExec(t, store,
		`INSERT INTO org (name, slug, description, owner_id, status, is_deleted, version, gmt_create, gmt_modified)
		 VALUES ('Disabled Workspace', 'disabled-ws', 'Disabled workspace', ?, 1, 0, 0, ?, ?)`, managerID, tCreate, tCreate)

	// Roles & Memberships
	ws1AdminRole := mustExec(t, store,
		`INSERT INTO workspace_role (tenant_id, code, name, access_level, is_deleted, gmt_create, gmt_modified)
		 VALUES (?, 'ADMIN', 'Admin', 'ADMIN', 0, ?, ?)`, ws1ID, tCreate, tCreate)
	ws1DevRole := mustExec(t, store,
		`INSERT INTO workspace_role (tenant_id, code, name, access_level, is_deleted, gmt_create, gmt_modified)
		 VALUES (?, 'DEVELOPER', 'Developer', 'READ_WRITE', 0, ?, ?)`, ws1ID, tCreate, tCreate)
	ws1ViewerRole := mustExec(t, store,
		`INSERT INTO workspace_role (tenant_id, code, name, access_level, is_deleted, gmt_create, gmt_modified)
		 VALUES (?, 'VIEWER', 'Viewer', 'READ_ONLY', 0, ?, ?)`, ws1ID, tCreate, tCreate)
	ws2AdminRole := mustExec(t, store,
		`INSERT INTO workspace_role (tenant_id, code, name, access_level, is_deleted, gmt_create, gmt_modified)
		 VALUES (?, 'ADMIN', 'Admin', 'ADMIN', 0, ?, ?)`, ws2ID, tCreate, tCreate)

	mustExec(t, store, `INSERT INTO org_member (tenant_id, user_id, status, access_level, role_id, is_deleted, gmt_create, gmt_modified) VALUES (?, ?, 0, 'ADMIN', ?, 0, ?, ?)`, ws1ID, managerID, ws1AdminRole, tCreate, tCreate)
	mustExec(t, store, `INSERT INTO org_member (tenant_id, user_id, status, access_level, role_id, is_deleted, gmt_create, gmt_modified) VALUES (?, ?, 0, 'READ_WRITE', ?, 0, ?, ?)`, ws1ID, devID, ws1DevRole, tCreate, tCreate)
	mustExec(t, store, `INSERT INTO org_member (tenant_id, user_id, status, access_level, role_id, is_deleted, gmt_create, gmt_modified) VALUES (?, ?, 0, 'READ_ONLY', ?, 0, ?, ?)`, ws1ID, viewerID, ws1ViewerRole, tCreate, tCreate)
	mustExec(t, store, `INSERT INTO org_member (tenant_id, user_id, status, access_level, role_id, is_deleted, gmt_create, gmt_modified) VALUES (?, ?, 0, 'ADMIN', ?, 0, ?, ?)`, ws2ID, managerID, ws2AdminRole, tCreate, tCreate)

	// 3. Seed Status Template, Nodes, SDLC, Agent, Squad in ws1
	tplID := mustExec(t, store, `INSERT INTO status_template (tenant_id, work_type, name, is_default, is_deleted, gmt_create, gmt_modified) VALUES (?, 'REQ', 'Default REQ', 1, 0, ?, ?)`, ws1ID, tCreate, tCreate)
	nodeInit := mustExec(t, store, `INSERT INTO status_node (tenant_id, template_id, code, name, category, sort, gmt_create) VALUES (?, ?, 'new', 'New', 'INIT', 1, ?)`, ws1ID, tplID, tCreate)
	nodeInProg := mustExec(t, store, `INSERT INTO status_node (tenant_id, template_id, code, name, category, sort, gmt_create) VALUES (?, ?, 'developing', 'Developing', 'IN_PROGRESS', 2, ?)`, ws1ID, tplID, tCreate)
	nodeDone := mustExec(t, store, `INSERT INTO status_node (tenant_id, template_id, code, name, category, sort, gmt_create) VALUES (?, ?, 'released', 'Released', 'DONE', 3, ?)`, ws1ID, tplID, tCreate)
	_ = mustExec(t, store, `INSERT INTO status_node (tenant_id, template_id, code, name, category, sort, gmt_create) VALUES (?, ?, 'canceled', 'Canceled', 'CANCELED', 4, ?)`, ws1ID, tplID, tCreate)

	sdlcID := mustExec(t, store, `INSERT INTO sdlc (tenant_id, name, work_type, status, is_default, is_deleted, gmt_create, gmt_modified) VALUES (?, 'Standard Delivery', 'REQ', 'ENABLED', 1, 0, ?, ?)`, ws1ID, tCreate, tCreate)
	step1ID := mustExec(t, store, `INSERT INTO sdlc_step (tenant_id, sdlc_id, step_order, name, kind, code, required, is_deleted, gmt_create, gmt_modified) VALUES (?, ?, 1, 'Implement Feature', 'EXECUTION', 'impl', 1, 0, ?, ?)`, ws1ID, sdlcID, tCreate, tCreate)

	agent1ID := mustExec(t, store, `INSERT INTO agent (tenant_id, name, status, kind, latest_version_no, is_deleted, gmt_create, gmt_modified) VALUES (?, 'Coder Bot', 'ONLINE', 'STANDARD', 1, 0, ?, ?)`, ws1ID, tCreate, tCreate)
	agent1VerID := mustExec(t, store, `INSERT INTO agent_version (tenant_id, agent_id, version_no, status, role_name, role_code, sdlc_id, is_deleted, gmt_create, gmt_modified) VALUES (?, ?, 1, 'APPROVED', 'Engineer', 'engineer', ?, 0, ?, ?)`, ws1ID, agent1ID, sdlcID, tCreate, tCreate)
	mustExec(t, store, `UPDATE agent SET online_version_id = ? WHERE id = ?`, agent1VerID, agent1ID)
	_ = mustExec(t, store, `INSERT INTO agent (tenant_id, name, status, kind, latest_version_no, is_deleted, gmt_create, gmt_modified) VALUES (?, 'Chief of Staff', 'ONLINE', 'PLATFORM', 1, 0, ?, ?)`, ws1ID, tCreate, tCreate)

	squad1ID := mustExec(t, store, `INSERT INTO squad (tenant_id, name, owner_id, status, is_deleted, gmt_create, gmt_modified) VALUES (?, 'Core Squad', ?, 0, 0, ?, ?)`, ws1ID, managerID, tCreate, tCreate)
	mustExec(t, store, `INSERT INTO squad_member (tenant_id, squad_id, agent_id, gmt_create) VALUES (?, ?, ?, ?)`, ws1ID, squad1ID, agent1ID, tCreate)

	// Also seed 1 standard agent in ws2
	_ = mustExec(t, store, `INSERT INTO agent (tenant_id, name, status, kind, latest_version_no, is_deleted, gmt_create, gmt_modified) VALUES (?, 'Beta Bot', 'ONLINE', 'STANDARD', 1, 0, ?, ?)`, ws2ID, tCreate, tCreate)

	// 4. Seed Workitems, Events, Dispatches, Runtime Events, Usage, Audit Logs, User Setting
	// wiDone: REQ completed today (40m -> 30m human, 30m -> 15m agent, 15m -> 10m human => total 1800s, human 900s, agent 900s => 30 mins!)
	wiDoneID := mustExec(t, store,
		`INSERT INTO workitem (tenant_id, work_type, title, template_id, status_node_id, sdlc_id, assignee_type, assignee_ref, priority, creator_id, is_deleted, gmt_create, gmt_modified)
		 VALUES (?, 'REQ', 'Ship Phase 8 Analytics', ?, ?, ?, 'HUMAN', ?, 1, ?, 0, ?, ?)`,
		ws1ID, tplID, nodeDone, sdlcID, managerID, managerID, tCreate, tDone)

	mustExec(t, store, `INSERT INTO workitem_event (tenant_id, workitem_id, event_type, actor_type, actor_ref, gmt_create) VALUES (?, ?, 'CREATE', 'HUMAN', ?, ?)`, ws1ID, wiDoneID, managerID, tCreate)
	mustExec(t, store, `INSERT INTO workitem_event (tenant_id, workitem_id, event_type, from_val, to_val, actor_type, detail_json, gmt_create) VALUES (?, ?, 'ASSIGN', ?, ?, 'HUMAN', '{"fromType":"HUMAN","toType":"AGENT"}', ?)`, ws1ID, wiDoneID, fmt.Sprint(managerID), fmt.Sprint(agent1ID), tAssignAgent)
	mustExec(t, store, `INSERT INTO workitem_event (tenant_id, workitem_id, event_type, from_val, to_val, actor_type, gmt_create) VALUES (?, ?, 'STATUS_CHANGE', 'new', 'developing', 'AGENT', ?)`, ws1ID, wiDoneID, tAssignAgent)
	mustExec(t, store, `INSERT INTO workitem_event (tenant_id, workitem_id, event_type, from_val, to_val, actor_type, detail_json, gmt_create) VALUES (?, ?, 'ASSIGN', ?, ?, 'AGENT', '{"fromType":"AGENT","toType":"HUMAN"}', ?)`, ws1ID, wiDoneID, fmt.Sprint(agent1ID), fmt.Sprint(managerID), tAssignHuman)
	mustExec(t, store, `INSERT INTO workitem_event (tenant_id, workitem_id, event_type, from_val, to_val, actor_type, gmt_create) VALUES (?, ?, 'STATUS_CHANGE', 'developing', 'released', 'HUMAN', ?)`, ws1ID, wiDoneID, tDone)

	// wiRunning: TASK currently RUNNING on agent1
	wiRunningID := mustExec(t, store,
		`INSERT INTO workitem (tenant_id, work_type, title, template_id, status_node_id, sdlc_id, current_step_id, assignee_type, assignee_ref, assign_operator_id, priority, creator_id, is_deleted, gmt_create, gmt_modified)
		 VALUES (?, 'TASK', 'Live Running Task', ?, ?, ?, ?, 'AGENT', ?, ?, 0, ?, 0, ?, ?)`,
		ws1ID, tplID, nodeInProg, sdlcID, step1ID, agent1ID, managerID, managerID, tAssignAgent, tStepStart)

	// wiPendingDecision: BUG assigned back to manager after agent dispatch succeeded (kanban PENDING_DECISION)
	wiPendingID := mustExec(t, store,
		`INSERT INTO workitem (tenant_id, work_type, title, template_id, status_node_id, sdlc_id, assignee_type, assignee_ref, priority, creator_id, is_deleted, gmt_create, gmt_modified)
		 VALUES (?, 'BUG', 'Decision Needed Bug', ?, ?, ?, 'HUMAN', ?, 0, ?, 0, ?, ?)`,
		ws1ID, tplID, nodeInit, sdlcID, managerID, managerID, tCreate, tAssignHuman)

	// Dispatches:
	// dispDone (SUCCEEDED on wiDone, with task package ZIP for snapshot recovery test!)
	dispDoneID := mustExec(t, store,
		`INSERT INTO dispatch (tenant_id, source_type, workitem_id, sdlc_step_id, agent_id, agent_version_id, status, attempt, idempotency_key, is_deleted, version, gmt_create, gmt_modified)
		 VALUES (?, 'WORKITEM', ?, ?, ?, ?, 'SUCCEEDED', 0, ?, 0, 1, ?, ?)`,
		ws1ID, wiDoneID, step1ID, agent1ID, agent1VerID, fmt.Sprintf("%d:%d:0", wiDoneID, step1ID), tAssignAgent, tStepDone)

	pkgKey := fmt.Sprintf("task-packages/%d/%d/%d.zip", ws1ID, wiDoneID, dispDoneID)
	pkgRef := storage.FormatOssRef(env.deps.Config.TaskPkgBucket, pkgKey)
	sdlcPkgJSON := fmt.Sprintf(`{"sdlcId":%d,"currentStepId":"%d","steps":[{"id":"%d","name":"Implement Feature","kind":"EXECUTION","required":true}]}`, sdlcID, step1ID, step1ID)
	sdlcHashBytes := sha256.Sum256([]byte(sdlcPkgJSON))
	sdlcHashHex := hex.EncodeToString(sdlcHashBytes[:])
	manifestPkgJSON := fmt.Sprintf(`{"tenantId":%d,"dispatchId":%d,"workitemId":%d,"sdlcStepId":%d,"agentId":%d,"agentVersionId":%d,"createdAt":%q,"workflowSnapshotSha256":%q,"fileDigests":{"sdlc.json":"sha256:%s"}}`,
		ws1ID, dispDoneID, wiDoneID, step1ID, agent1ID, agent1VerID, tAssignAgent, sdlcHashHex, sdlcHashHex)
	var pkgZipBuf bytes.Buffer
	pzw := zip.NewWriter(&pkgZipBuf)
	w1, _ := pzw.Create("manifest.json")
	_, _ = w1.Write([]byte(manifestPkgJSON))
	w2, _ := pzw.Create("sdlc.json")
	_, _ = w2.Write([]byte(sdlcPkgJSON))
	_ = pzw.Close()
	if _, err := env.storage.Put(env.deps.Config.TaskPkgBucket, pkgKey, pkgZipBuf.Bytes()); err != nil {
		t.Fatalf("put task package zip: %v", err)
	}
	mustExec(t, store, `UPDATE dispatch SET package_oss_ref = ? WHERE id = ?`, pkgRef, dispDoneID)
	mustExec(t, store,
		`INSERT INTO dispatch_workflow_snapshot (dispatch_id, tenant_id, workitem_id, delivery_round_id, sdlc_id, sdlc_step_id, agent_version_id, snapshot_json, snapshot_sha256, gmt_create)
		 VALUES (?, ?, ?, 1, ?, ?, ?, ?, ?, ?)`,
		dispDoneID, ws1ID, wiDoneID, sdlcID, step1ID, agent1VerID, sdlcPkgJSON, sdlcHashHex, tAssignAgent)

	// Runtime events on dispDone (10 minutes = 600,000 ms step duration + instrumented step.timing + session edges)
	timingDetail := `{"timing":{"version":1,"segmentId":"seg-1","complete":true,"elapsedMs":600000,"externalWaitMs":100000,"otherWaitMs":0,"unknownMs":50000,"processingMs":450000,"observationDelayMs":100,"operations":[{"target":"git","operation":"status","kind":"cli","count":2,"durationMs":350}]}}`
	mustExec(t, store, `INSERT INTO dispatch_runtime_event (tenant_id, workitem_id, dispatch_id, agent_id, event_id, event_type, detail_json, event_time, gmt_create) VALUES (?, ?, ?, ?, 'ev-s0', 'session.started', '{"sessionId":"s1"}', ?, ?)`, ws1ID, wiDoneID, dispDoneID, agent1ID, tStepStart, tStepStart)
	mustExec(t, store, `INSERT INTO dispatch_runtime_event (tenant_id, workitem_id, dispatch_id, agent_id, event_id, event_type, step_id, step_order, step_name, event_time, gmt_create) VALUES (?, ?, ?, ?, 'ev-1', 'step.started', ?, 1, 'Implement Feature', ?, ?)`, ws1ID, wiDoneID, dispDoneID, agent1ID, step1ID, tStepStart, tStepStart)
	mustExec(t, store, `INSERT INTO dispatch_runtime_event (tenant_id, workitem_id, dispatch_id, agent_id, event_id, event_type, step_id, step_order, detail_json, event_time, gmt_create) VALUES (?, ?, ?, ?, 'ev-2', 'step.timing', ?, 1, ?, ?, ?)`, ws1ID, wiDoneID, dispDoneID, agent1ID, step1ID, timingDetail, tStepDone, tStepDone)
	mustExec(t, store, `INSERT INTO dispatch_runtime_event (tenant_id, workitem_id, dispatch_id, agent_id, event_id, event_type, step_id, step_order, step_name, event_time, gmt_create) VALUES (?, ?, ?, ?, 'ev-3', 'step.completed', ?, 1, 'Implement Feature', ?, ?)`, ws1ID, wiDoneID, dispDoneID, agent1ID, step1ID, tStepDone, tStepDone)
	mustExec(t, store, `INSERT INTO dispatch_runtime_event (tenant_id, workitem_id, dispatch_id, agent_id, event_id, event_type, detail_json, event_time, gmt_create) VALUES (?, ?, ?, ?, 'ev-s1', 'session.completed', '{"sessionId":"s1"}', ?, ?)`, ws1ID, wiDoneID, dispDoneID, agent1ID, tStepDone, tStepDone)

	// dispRunning (RUNNING on wiRunning)
	_ = mustExec(t, store,
		`INSERT INTO dispatch (tenant_id, source_type, workitem_id, sdlc_step_id, agent_id, agent_version_id, status, attempt, idempotency_key, is_deleted, version, gmt_create, gmt_modified)
		 VALUES (?, 'WORKITEM', ?, ?, ?, ?, 'RUNNING', 0, ?, 0, 0, ?, ?)`,
		ws1ID, wiRunningID, step1ID, agent1ID, agent1VerID, fmt.Sprintf("%d:%d:0", wiRunningID, step1ID), tStepStart, tStepStart)

	// dispPendingSucc + rework retry dispatch on wiPending
	dispPendingID := mustExec(t, store,
		`INSERT INTO dispatch (tenant_id, source_type, workitem_id, sdlc_step_id, agent_id, agent_version_id, status, attempt, idempotency_key, is_deleted, version, gmt_create, gmt_modified)
		 VALUES (?, 'WORKITEM', ?, ?, ?, ?, 'FAILED', 1, ?, 0, 0, ?, ?)`,
		ws1ID, wiPendingID, step1ID, agent1ID, agent1VerID, fmt.Sprintf("%d:%d:1", wiPendingID, step1ID), tAssignAgent, tStepStart)
	_ = dispPendingID
	_ = mustExec(t, store,
		`INSERT INTO dispatch (tenant_id, source_type, workitem_id, sdlc_step_id, agent_id, agent_version_id, status, attempt, idempotency_key, is_deleted, version, gmt_create, gmt_modified)
		 VALUES (?, 'WORKITEM', ?, ?, ?, ?, 'SUCCEEDED', 2, ?, 0, 0, ?, ?)`,
		ws1ID, wiPendingID, step1ID, agent1ID, agent1VerID, fmt.Sprintf("%d:%d:2", wiPendingID, step1ID), tStepStart, tAssignHuman)

	// Seed Credits & Usage + Usage Artifact for Backfill
	mustExec(t, store,
		`INSERT INTO agent_conversation_usage (tenant_id, workitem_id, conversation_id, turn_id, agent_id, channel, provider, model, input_tokens, output_tokens, credits, usage_at, gmt_create, gmt_modified)
		 VALUES (?, ?, 101, 1, ?, 'WORKITEM_CLARIFICATION', 'qwen', 'qwen-max', 500, 300, 2.5000, ?, ?, ?)`,
		ws1ID, wiDoneID, agent1ID, tStepStart, tStepStart, tStepStart)
	mustExec(t, store,
		`INSERT INTO agent_conversation_usage (tenant_id, conversation_id, turn_id, agent_id, channel, provider, model, input_tokens, output_tokens, credits, usage_at, gmt_create, gmt_modified)
		 VALUES (?, 202, 1, ?, 'PLATFORM_ASSISTANT', 'qwen', 'qwen-plus', 200, 100, 1.2500, ?, ?, ?)`,
		ws2ID, agent1ID, tStepStart, tStepStart, tStepStart)

	usageArtifactBytes := []byte(`{"usage":[{"provider":"anthropic","model":"claude-sonnet","stepId":"step-1","inputTokens":1200,"outputTokens":800,"credits":7.5}]}`)
	usageObj, err := env.storage.Put(env.deps.Config.ArtifactBucket, "artifacts/usage-1.json", usageArtifactBytes)
	if err != nil {
		t.Fatalf("put usage artifact: %v", err)
	}
	mustExec(t, store,
		`INSERT INTO artifact (tenant_id, source_type, workitem_id, dispatch_id, name, type, oss_ref, size, gmt_create)
		 VALUES (?, 'WORKITEM', ?, ?, 'observability/usage.json', 'FILE', ?, ?, ?)`,
		ws1ID, wiDoneID, dispDoneID, usageObj.OssRef, usageObj.Size, tStepDone)

	// Seed Audit Logs & User Setting
	mustExec(t, store,
		`INSERT INTO audit_log (tenant_id, actor_id, module, action, target_type, target_id, detail_json, gmt_create)
		 VALUES (?, ?, 'WORKITEM', 'DELETE', 'workitem', 999, '{"actorType":"HUMAN","summary":"Deleted obsolete item"}', ?)`,
		ws1ID, managerID, tDone)
	mustExec(t, store,
		`INSERT INTO user_setting (user_id, setting_key, value_json, is_deleted, gmt_create, gmt_modified)
		 VALUES (?, 'insights.requirementDelivery.targetHours', '24', 0, ?, ?)`,
		managerID, tCreate, tCreate)

	// Seed Skill (with package in LocalSigV4Storage) & System Settings (public + secret) for Project Backup
	skillZipPayload := []byte("PK-mock-skill-bundle-content-v1")
	skillMD5 := md5.Sum(skillZipPayload)
	skillMD5Hex := hex.EncodeToString(skillMD5[:])
	skillObj, err := env.storage.Put(env.deps.Config.SkillBucket, "skills/custom-linter.zip", skillZipPayload)
	if err != nil {
		t.Fatalf("put skill package: %v", err)
	}
	skillID := mustExec(t, store,
		`INSERT INTO skill (tenant_id, type, name, install_spec, description, source_type, package_oss_ref, package_file_name, package_size, package_md5, is_deleted, version, gmt_create, gmt_modified)
		 VALUES (?, 'MCP', 'custom-linter', 'npx custom-linter', 'Workspace linter', 'UPLOAD', ?, 'custom-linter.zip', ?, ?, 0, 2, ?, ?)`,
		ws1ID, skillObj.OssRef, skillObj.Size, skillMD5Hex, tCreate, tDone)

	mustExec(t, store,
		`INSERT INTO system_setting (tenant_id, setting_group, setting_key, value_json, is_secret, is_deleted, gmt_create, gmt_modified)
		 VALUES (?, 'general', 'theme', '"dark"', 0, 0, ?, ?)`,
		ws1ID, tCreate, tCreate)
	mustExec(t, store,
		`INSERT INTO system_setting (tenant_id, setting_group, setting_key, value_json, is_secret, credential_ref, is_deleted, gmt_create, gmt_modified)
		 VALUES (?, 'integration', 'webhook_secret', '"super-secret-plaintext"', 1, 'cred:1', 0, ?, ?)`,
		ws1ID, tCreate, tCreate)

	managerTokenWS1 := env.issueToken(t, managerID, &ws1ID)
	devTokenWS1 := env.issueToken(t, devID, &ws1ID)
	viewerTokenWS1 := env.issueToken(t, viewerID, &ws1ID)
	managerTokenDisabledWS3 := env.issueToken(t, managerID, &ws3DisabledID)

	// =========================================================================
	// A. Insights Usage Backfill + Metrics + Audit + Workers
	// =========================================================================
	code, bfResp := env.doJSON(t, http.MethodPost, "/api/insights/usage/backfill", devTokenWS1, nil)
	if code != 200 || bfResp["success"] != true {
		t.Fatalf("backfill failed: %d %+v", code, bfResp)
	}
	bfData := bfResp["data"].(map[string]any)
	if int(bfData["scanned"].(float64)) != 1 || int(bfData["succeeded"].(float64)) != 1 {
		t.Fatalf("unexpected backfill counts: %+v", bfData)
	}

	code, metricsResp := env.doJSON(t, http.MethodGet, "/api/insights/metrics?time_range=30d", viewerTokenWS1, nil)
	if code != 200 || metricsResp["success"] != true {
		t.Fatalf("insights metrics failed: %d %+v", code, metricsResp)
	}
	mCost := metricsResp["data"].(map[string]any)["cost"].(map[string]any)
	if int(mCost["totalTokens"].(float64)) != 2000 {
		t.Fatalf("expected 2000 backfilled dispatch tokens, got %+v", mCost)
	}
	if mCost["totalCredits"].(float64) != 10.0 {
		t.Fatalf("expected 10.0 totalCredits (7.5 dispatch + 2.5 clarify), got %+v", mCost)
	}

	code, auditResp := env.doJSON(t, http.MethodGet, "/api/insights/audit?risk_level=high", viewerTokenWS1, nil)
	if code != 200 || auditResp["success"] != true {
		t.Fatalf("insights audit failed: %d %+v", code, auditResp)
	}
	auditData := auditResp["data"].(map[string]any)
	if int(auditData["total"].(float64)) != 1 {
		t.Fatalf("expected 1 high-risk audit item, got %+v", auditData)
	}

	code, workersResp := env.doJSON(t, http.MethodGet, "/api/insights/workers", viewerTokenWS1, nil)
	if code != 200 || len(workersResp["data"].([]any)) != 1 {
		t.Fatalf("expected 1 active worker, got %d %+v", code, workersResp)
	}

	// =========================================================================
	// B. Human-Agent Participation + Dashboard (Realtime, Overview, PipelineHealth, Lists)
	// =========================================================================
	code, refResp := env.doJSON(t, http.MethodPost, "/api/insights/human-agent-participation/refresh", devTokenWS1, nil)
	if code != 200 || refResp["success"] != true {
		t.Fatalf("participation refresh failed: %d %+v", code, refResp)
	}

	partQuery := fmt.Sprintf("/api/insights/human-agent-participation?start_date=%s&end_date=%s", yesterdayStr, todayStr)
	code, partResp := env.doJSON(t, http.MethodGet, partQuery, viewerTokenWS1, nil)
	if code != 200 || partResp["success"] != true {
		t.Fatalf("participation get failed: %d %+v", code, partResp)
	}
	partData := partResp["data"].(map[string]any)
	if int(partData["sampleSize"].(float64)) != 1 || int(partData["averageTotalMinutes"].(float64)) != 30 {
		t.Fatalf("expected sampleSize=1 and averageTotalMinutes=30, got %+v", partData)
	}
	avgObj := partData["average"].(map[string]any)
	if int(avgObj["humanDurationSeconds"].(float64)) != 900 || int(avgObj["agentDurationSeconds"].(float64)) != 900 {
		t.Fatalf("expected 900s human / 900s agent split, got %+v", avgObj)
	}

	slowQuery := fmt.Sprintf("/api/insights/human-agent-participation/slowest?start_date=%s&end_date=%s", yesterdayStr, todayStr)
	code, slowResp := env.doJSON(t, http.MethodGet, slowQuery, viewerTokenWS1, nil)
	if code != 200 || len(slowResp["data"].(map[string]any)["items"].([]any)) != 1 {
		t.Fatalf("slowest participation failed: %d %+v", code, slowResp)
	}

	// Dashboard Realtime, Overview, PipelineHealth (verifying FACT average matches Participation 30 mins!)
	code, rtResp := env.doJSON(t, http.MethodGet, "/api/dashboard/realtime?range=7&agentId=all", viewerTokenWS1, nil)
	if code != 200 || rtResp["success"] != true {
		t.Fatalf("dashboard realtime failed: %d %+v", code, rtResp)
	}
	rtData := rtResp["data"].(map[string]any)
	rtKpi := rtData["kpi"].(map[string]any)
	if int(rtKpi["runningDispatches"].(float64)) != 1 || int(rtKpi["onlineAgents"].(float64)) != 2 {
		t.Fatalf("unexpected realtime kpi: %+v", rtKpi)
	}
	rtComp := rtData["costComposition"].(map[string]any)
	if rtComp["total"].(float64) != 10.0 || len(rtComp["sources"].([]any)) != 2 {
		t.Fatalf("unexpected realtime costComposition: %+v", rtComp)
	}

	badCode, badRT := env.doJSON(t, http.MethodGet, "/api/dashboard/realtime?range=15", viewerTokenWS1, nil)
	if badCode != 400 || badRT["code"] != "10001" {
		t.Fatalf("expected 400/10001 for invalid realtime range, got %d %+v", badCode, badRT)
	}

	code, ovResp := env.doJSON(t, http.MethodGet, "/api/dashboard/overview", viewerTokenWS1, nil)
	if code != 200 || ovResp["success"] != true {
		t.Fatalf("dashboard overview failed: %d %+v", code, ovResp)
	}
	ovKpi := ovResp["data"].(map[string]any)["kpi"].(map[string]any)
	if int(ovKpi["todayCreatedWorkitems"].(float64)) != 3 || int(ovKpi["runningWorkitems"].(float64)) != 1 {
		t.Fatalf("unexpected overview kpi: %+v", ovKpi)
	}

	code, phResp := env.doJSON(t, http.MethodGet, "/api/dashboard/pipeline-health?range=today", viewerTokenWS1, nil)
	if code != 200 || phResp["success"] != true {
		t.Fatalf("pipeline-health failed: %d %+v", code, phResp)
	}
	phData := phResp["data"].(map[string]any)
	if int(phData["avgWorkitemDurationMinutes"].(float64)) != 30 {
		t.Fatalf("expected pipeline-health FACT avgWorkitemDurationMinutes=30, got %+v", phData)
	}
	phRework := phData["rework"].(map[string]any)
	if int(phRework["reworkedWorkitems"].(float64)) != 1 {
		t.Fatalf("expected 1 reworked workitem, got %+v", phRework)
	}

	for _, ep := range []string{
		fmt.Sprintf("/api/dashboard/agents/%d/running", agent1ID),
		"/api/dashboard/completed/today",
		"/api/dashboard/created/today",
		"/api/dashboard/completed/week",
		"/api/dashboard/running",
	} {
		c, resp := env.doJSON(t, http.MethodGet, ep, viewerTokenWS1, nil)
		if c != 200 || resp["success"] != true || len(resp["data"].([]any)) == 0 {
			t.Fatalf("dashboard drilldown %s failed: %d %+v", ep, c, resp)
		}
	}

	// =========================================================================
	// C. Delivery Overview, Member Delivery, Requirement Delivery, Stage Duration & Delivery Analytics
	// =========================================================================
	doURL := fmt.Sprintf("/api/insights/delivery-overview?start_date=%s&end_date=%s", yesterdayStr, todayStr)
	code, doResp := env.doJSON(t, http.MethodGet, doURL, viewerTokenWS1, nil)
	if code != 200 || int(doResp["data"].(map[string]any)["delivered"].(map[string]any)["count"].(float64)) != 1 {
		t.Fatalf("delivery-overview failed: %d %+v", code, doResp)
	}

	docURL := fmt.Sprintf("/api/insights/delivery-overview/created?start_date=%s&end_date=%s", yesterdayStr, todayStr)
	code, docResp := env.doJSON(t, http.MethodGet, docURL, viewerTokenWS1, nil)
	if code != 200 || int(docResp["data"].(map[string]any)["total"].(float64)) != 3 {
		t.Fatalf("delivery-overview/created failed: %d %+v", code, docResp)
	}

	code, dopResp := env.doJSON(t, http.MethodGet, "/api/insights/delivery-overview/pending", managerTokenWS1, nil)
	if code != 200 || int(dopResp["data"].(map[string]any)["total"].(float64)) != 1 {
		t.Fatalf("delivery-overview/pending failed: %d %+v", code, dopResp)
	}
	pendFirst := dopResp["data"].(map[string]any)["list"].([]any)[0].(map[string]any)
	if pendFirst["reason"] != "AWAITING_DECISION" {
		t.Fatalf("expected pending workitem reason AWAITING_DECISION, got %+v", pendFirst)
	}

	mdURL := fmt.Sprintf("/api/insights/member-delivery?start_date=%s&end_date=%s&work_type=REQ", yesterdayStr, todayStr)
	code, mdResp := env.doJSON(t, http.MethodGet, mdURL, viewerTokenWS1, nil)
	if code != 200 || int(mdResp["data"].(map[string]any)["summary"].(map[string]any)["completed"].(float64)) != 1 {
		t.Fatalf("member-delivery failed: %d %+v", code, mdResp)
	}

	rdURL := fmt.Sprintf("/api/insights/requirement-delivery?start_date=%s&end_date=%s", yesterdayStr, todayStr)
	code, rdResp := env.doJSON(t, http.MethodGet, rdURL, managerTokenWS1, nil)
	if code != 200 || rdResp["success"] != true {
		t.Fatalf("requirement-delivery failed: %d %+v", code, rdResp)
	}
	rdData := rdResp["data"].(map[string]any)
	if int(rdData["targetHours"].(float64)) != 24 || rdData["summary"].(map[string]any)["goalRatio"].(float64) != 100.0 {
		t.Fatalf("expected targetHours=24 and goalRatio=100.0, got %+v", rdData)
	}

	// Stage Duration + Snapshot Recovery
	code, sdwResp := env.doJSON(t, http.MethodGet, "/api/insights/stage-duration/workers", viewerTokenWS1, nil)
	if code != 200 || len(sdwResp["data"].([]any)) != 1 {
		t.Fatalf("stage-duration/workers failed: %d %+v", code, sdwResp)
	}

	sdpURL := fmt.Sprintf("/api/insights/stage-duration/plan?start_date=%s&end_date=%s", yesterdayStr, todayStr)
	code, sdpResp := env.doJSON(t, http.MethodGet, sdpURL, viewerTokenWS1, nil)
	if code != 200 || int(sdpResp["data"].(map[string]any)["recoverableSnapshotCount"].(float64)) != 1 {
		t.Fatalf("expected 1 recoverable snapshot in plan, got %d %+v", code, sdpResp)
	}

	recURL := fmt.Sprintf("/api/insights/stage-duration/recover-snapshots?start_date=%s&end_date=%s", yesterdayStr, todayStr)
	code, recResp := env.doJSON(t, http.MethodPost, recURL, devTokenWS1, nil)
	if code != 200 || int(recResp["data"].(map[string]any)["recovered"].(float64)) != 1 {
		t.Fatalf("recover-snapshots failed: %d %+v", code, recResp)
	}

	sdURL := fmt.Sprintf("/api/insights/stage-duration?start_date=%s&end_date=%s&group_by=sdlc_snapshot", yesterdayStr, todayStr)
	code, sdResp := env.doJSON(t, http.MethodGet, sdURL, viewerTokenWS1, nil)
	if code != 200 || len(sdResp["data"].(map[string]any)["flowSnapshots"].([]any)) != 1 {
		t.Fatalf("stage-duration sdlc_snapshot failed: %d %+v", code, sdResp)
	}

	sdvURL := fmt.Sprintf("/api/insights/stage-duration/versions?agent_id=%d", agent1ID)
	code, sdvResp := env.doJSON(t, http.MethodGet, sdvURL, viewerTokenWS1, nil)
	if code != 200 || len(sdvResp["data"].([]any)) != 1 {
		t.Fatalf("stage-duration/versions failed: %d %+v", code, sdvResp)
	}

	sdvsURL := fmt.Sprintf("/api/insights/stage-duration/version-samples?agent_id=%d&version_ids=%d", agent1ID, agent1VerID)
	code, sdvsResp := env.doJSON(t, http.MethodGet, sdvsURL, viewerTokenWS1, nil)
	if code != 200 || int(sdvsResp["data"].(map[string]any)["sampleLimit"].(float64)) != 30 {
		t.Fatalf("stage-duration/version-samples failed: %d %+v", code, sdvsResp)
	}

	// Delivery Analysis
	code, daResp := env.doJSON(t, http.MethodGet, "/api/insights/delivery-analysis?days=30", viewerTokenWS1, nil)
	if code != 200 || daResp["data"].(map[string]any)["status"] != "READY" {
		t.Fatalf("delivery-analysis failed: %d %+v", code, daResp)
	}
	daSummary := daResp["data"].(map[string]any)["report"].(map[string]any)["summary"].(map[string]any)
	if int(daSummary["delivered"].(float64)) != 1 || int(daSummary["autonomous"].(float64)) != 1 || int(daSummary["skill"].(float64)) != 1 {
		t.Fatalf("unexpected delivery-analysis summary: %+v", daSummary)
	}

	// =========================================================================
	// D. Cross-Workspace SpaceDashboard (ignoring disabled current workspace in JWT!)
	// =========================================================================
	spaceURL := fmt.Sprintf("/api/space-dashboard/overview?deliveryStart=%s&deliveryEnd=%s&costStart=%s&costEnd=%s",
		yesterdayStr, todayStr, yesterdayStr, todayStr)
	code, spResp := env.doJSON(t, http.MethodGet, spaceURL, managerTokenDisabledWS3, nil)
	if code != 200 || spResp["success"] != true {
		t.Fatalf("space-dashboard overview failed with disabled current workspace token: %d %+v", code, spResp)
	}
	spData := spResp["data"].(map[string]any)
	if int(spData["workspaceCount"].(float64)) != 2 {
		t.Fatalf("expected 2 manageable active workspaces (ws1 & ws2), got %+v", spData)
	}
	spAgents := spData["agents"].(map[string]any)
	if int(spAgents["agentCount"].(float64)) != 2 || int(spAgents["humanCount"].(float64)) != 3 {
		t.Fatalf("expected 2 standard agents (PLATFORM excluded) and 3 distinct humans, got %+v", spAgents)
	}
	spCost := spData["cost"].(map[string]any)
	if spCost["totalCredits"].(float64) != 11.25 {
		t.Fatalf("expected 11.25 cross-workspace credits (10.0 in ws1 + 1.25 in ws2), got %+v", spCost)
	}

	// Viewer with no owned/ADMIN workspaces must receive HTTP 403 10403
	vCode, vResp := env.doJSON(t, http.MethodGet, spaceURL, viewerTokenWS1, nil)
	if vCode != 403 || vResp["code"] != "10403" {
		t.Fatalf("expected 403/10403 for non-admin viewer on space-dashboard, got %d %+v", vCode, vResp)
	}

	// =========================================================================
	// E. Project Backup Create (Bucket Fallback) + List + Presigned Download Verification
	// =========================================================================
	env.deps.Config.BackupBucket = ""
	env.deps.Config.ArtifactBucket = "artifact-fallback-bkt"

	// Non-admin developer must be denied with 403 12008
	denyCode, denyResp := env.doJSON(t, http.MethodPost, "/api/workspaces/current/backups", devTokenWS1, nil)
	if denyCode != 403 || denyResp["code"] != "12008" {
		t.Fatalf("expected 403/12008 for non-admin backup create, got %d %+v", denyCode, denyResp)
	}

	code, createBk := env.doJSON(t, http.MethodPost, "/api/workspaces/current/backups", managerTokenWS1, nil)
	if code != 200 || createBk["success"] != true {
		t.Fatalf("project backup create failed: %d %+v", code, createBk)
	}
	bkObj := createBk["data"].(map[string]any)
	backupID := bkObj["id"].(string)
	backupSha := bkObj["sha256"].(string)
	backupOssRef := bkObj["ossRef"].(string)
	if bkObj["status"] != "SUCCEEDED" || !strings.HasPrefix(backupOssRef, "artifact-fallback-bkt/project-backups/") {
		t.Fatalf("expected SUCCEEDED backup stored in fallback ArtifactBucket, got %+v", bkObj)
	}

	code, listBk := env.doJSON(t, http.MethodGet, "/api/workspaces/current/backups?page=1&size=10", managerTokenWS1, nil)
	if code != 200 || len(listBk["data"].([]any)) != 1 {
		t.Fatalf("project backup list failed: %d %+v", code, listBk)
	}

	code, dlBk := env.doJSON(t, http.MethodGet, "/api/workspaces/current/backups/"+backupID+"/download", managerTokenWS1, nil)
	if code != 200 || dlBk["success"] != true {
		t.Fatalf("project backup download presign failed: %d %+v", code, dlBk)
	}
	presignedURL := dlBk["data"].(map[string]any)["url"].(string)

	// Fetch the actual ZIP archive through LocalSigV4Storage HTTP endpoint!
	rawZipResp, err := http.Get(presignedURL)
	if err != nil {
		t.Fatalf("fetch presigned backup URL: %v", err)
	}
	defer rawZipResp.Body.Close()
	if rawZipResp.StatusCode != 200 {
		t.Fatalf("expected HTTP 200 from presigned S3 URL, got %d", rawZipResp.StatusCode)
	}
	zipData, err := io.ReadAll(rawZipResp.Body)
	if err != nil {
		t.Fatalf("read backup zip body: %v", err)
	}
	actualSha := sha256.Sum256(zipData)
	if hex.EncodeToString(actualSha[:]) != backupSha {
		t.Fatalf("downloaded backup SHA256 mismatch: got=%s want=%s", hex.EncodeToString(actualSha[:]), backupSha)
	}

	zr, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		t.Fatalf("open backup zip: %v", err)
	}
	zipEntries := make(map[string][]byte)
	for _, zf := range zr.File {
		rc, err := zf.Open()
		if err != nil {
			t.Fatalf("open zip entry %s: %v", zf.Name, err)
		}
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		zipEntries[zf.Name] = b
	}
	if _, ok := zipEntries["manifest.json"]; !ok {
		t.Fatalf("backup archive missing manifest.json")
	}
	skillEntryName := fmt.Sprintf("packages/skill-%d.zip", skillID)
	if !bytes.Equal(zipEntries[skillEntryName], skillZipPayload) {
		t.Fatalf("expected bundled skill package %s to match uploaded bytes", skillEntryName)
	}

	var exportedSettings []map[string]any
	if err := json.Unmarshal(zipEntries["config/system_setting.json"], &exportedSettings); err != nil {
		t.Fatalf("unmarshal config/system_setting.json: %v", err)
	}
	if len(exportedSettings) != 2 {
		t.Fatalf("expected 2 system_setting rows in backup, got %d", len(exportedSettings))
	}
	for _, sRow := range exportedSettings {
		if sRow["setting_key"] == "webhook_secret" && sRow["value_json"] != nil {
			t.Fatalf("secret system_setting value_json MUST be redacted to null, got %+v", sRow)
		}
		if sRow["setting_key"] == "theme" && sRow["value_json"] != `"dark"` {
			t.Fatalf("non-secret system_setting value_json should be preserved, got %+v", sRow)
		}
	}

	// =========================================================================
	// F. Scheduled Jobs Execution Check
	// =========================================================================
	eng := NewEngine(env.deps)
	if err := eng.RunNightlyParticipationRebuild(context.Background()); err != nil {
		t.Fatalf("RunNightlyParticipationRebuild failed: %v", err)
	}
	metricSnap := eng.RunMetricReport(context.Background())
	if metricSnap["namespace"] != "autowonder" {
		t.Fatalf("unexpected metric report snapshot: %+v", metricSnap)
	}
}
