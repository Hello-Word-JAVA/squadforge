package phase4

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/crypto"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/db"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/jwt"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/kv"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/storage"
)

type phase4SpecFile struct {
	Phase      int `json:"phase"`
	HTTPRoutes []struct {
		ID     string `json:"id"`
		Method string `json:"method"`
		Path   string `json:"path"`
	} `json:"http_routes"`
	WsEndpoints []struct {
		Path string `json:"path"`
	} `json:"ws_endpoints"`
	ScheduledJobs []struct {
		ID string `json:"id"`
	} `json:"scheduled_jobs"`
}

func TestPhase4ManifestParity(t *testing.T) {
	rawSpec, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "spec", "phases", "phase_4.json"))
	if err != nil {
		t.Fatalf("read phase_4.json: %v", err)
	}
	var spec phase4SpecFile
	if err := json.Unmarshal(rawSpec, &spec); err != nil {
		t.Fatalf("parse phase_4.json: %v", err)
	}
	if len(spec.HTTPRoutes) != 49 {
		t.Fatalf("expected 49 http_routes in phase_4.json, got %d", len(spec.HTTPRoutes))
	}
	if len(spec.WsEndpoints) != 2 {
		t.Fatalf("expected 2 ws_endpoints in phase_4.json, got %d", len(spec.WsEndpoints))
	}
	if len(spec.ScheduledJobs) != 5 {
		t.Fatalf("expected 5 scheduled_jobs in phase_4.json, got %d", len(spec.ScheduledJobs))
	}

	// Verify Register succeeds cleanly with Store == nil (as used by --export-manifest).
	mk, _ := crypto.GenerateMasterKeyBase64()
	sc, _ := crypto.NewSecretCrypto(mk)
	js, _ := jwt.NewService("phase4-manifest-jwt-secret-key-32bytes!", 7200, 31536000)
	deps := &app.Deps{
		Config: app.DefaultConfig("http://127.0.0.1:7001"),
		KV:     kv.NewMemoryStore(),
		Crypto: sc,
		JWT:    js,
	}
	reg := registry.New()
	Register(reg, deps)

	if deps.OnWorkitemAssigned == nil || deps.SendExecutorFrame == nil || deps.IsExecutorOnline == nil || deps.OnlineExecutorIDs == nil || deps.BroadcastRealtime == nil {
		t.Fatalf("expected all 5 Phase 4 cross-module hooks on app.Deps to be wired")
	}

	manifest := reg.ExportManifest()

	// 1. Verify exact HTTP routes (49 expected, zero missing, zero extras).
	type routeKey struct {
		ID     string
		Method string
		Path   string
	}
	expectedRoutes := make(map[routeKey]bool, len(spec.HTTPRoutes))
	for _, r := range spec.HTTPRoutes {
		expectedRoutes[routeKey{ID: r.ID, Method: r.Method, Path: r.Path}] = true
	}
	gotRoutes := make(map[routeKey]bool, len(manifest.Routes))
	for _, r := range manifest.Routes {
		if r.Phase != 4 {
			t.Errorf("route %s has phase=%d, want 4", r.LedgerID, r.Phase)
		}
		k := routeKey{ID: r.LedgerID, Method: r.Method, Path: r.Path}
		if gotRoutes[k] {
			t.Errorf("duplicate registered route: %+v", k)
		}
		gotRoutes[k] = true
		if !expectedRoutes[k] {
			t.Errorf("extra unregistered-in-spec route found: %+v", k)
		}
	}
	for k := range expectedRoutes {
		if !gotRoutes[k] {
			t.Errorf("missing expected spec route: %+v", k)
		}
	}
	if len(manifest.Routes) != len(spec.HTTPRoutes) {
		t.Fatalf("route count mismatch: got %d, want %d", len(manifest.Routes), len(spec.HTTPRoutes))
	}

	// 2. Verify exact WebSocket endpoints (2 expected: /ws, /ws/executor).
	expectedWS := make(map[string]bool, len(spec.WsEndpoints))
	for _, w := range spec.WsEndpoints {
		expectedWS[w.Path] = true
	}
	gotWS := make(map[string]bool, len(manifest.WsEndpoints))
	for _, w := range manifest.WsEndpoints {
		if w.Phase != 4 {
			t.Errorf("ws endpoint %s has phase=%d, want 4", w.Path, w.Phase)
		}
		gotWS[w.Path] = true
		if !expectedWS[w.Path] {
			t.Errorf("extra ws endpoint: %s", w.Path)
		}
	}
	for p := range expectedWS {
		if !gotWS[p] {
			t.Errorf("missing expected ws endpoint: %s", p)
		}
	}
	if len(manifest.WsEndpoints) != len(spec.WsEndpoints) {
		t.Fatalf("ws endpoint count mismatch: got %d, want %d", len(manifest.WsEndpoints), len(spec.WsEndpoints))
	}

	// 3. Verify exact Scheduled Jobs (5 expected, zero missing, zero extras).
	expectedJobs := make(map[string]bool, len(spec.ScheduledJobs))
	for _, j := range spec.ScheduledJobs {
		expectedJobs[j.ID] = true
	}
	gotJobs := make(map[string]bool, len(manifest.ScheduledJobs))
	for _, j := range manifest.ScheduledJobs {
		if j.Phase != 4 {
			t.Errorf("job %s has phase=%d, want 4", j.LedgerID, j.Phase)
		}
		gotJobs[j.LedgerID] = true
		if !expectedJobs[j.LedgerID] {
			t.Errorf("extra scheduled job: %s", j.LedgerID)
		}
	}
	for id := range expectedJobs {
		if !gotJobs[id] {
			t.Errorf("missing expected scheduled job: %s", id)
		}
	}
	if len(manifest.ScheduledJobs) != len(spec.ScheduledJobs) {
		t.Fatalf("scheduled job count mismatch: got %d, want %d", len(manifest.ScheduledJobs), len(spec.ScheduledJobs))
	}
}

type phase4Fixture struct {
	srv         *httptest.Server
	deps        *app.Deps
	adminToken  string
	workspaceID int64
	userID      int64
	squadID     int64
	coderID     int64
	reviewerID  int64
	sdlcID      int64
	step1ID     int64
	step2ID     int64
	workitemID  int64
}

func setupPhase4TestServer(t *testing.T) *phase4Fixture {
	t.Helper()
	ctx := context.Background()
	dbPath := filepath.ToSlash(filepath.Join(t.TempDir(), "p4.db"))
	store, err := db.OpenSQLite("file:" + dbPath + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.MigrateAndSeed(ctx); err != nil {
		t.Fatalf("migrate sqlite: %v", err)
	}

	reg := registry.New()
	srv := httptest.NewServer(reg.Handler())
	t.Cleanup(srv.Close)

	mk, _ := crypto.GenerateMasterKeyBase64()
	sc, _ := crypto.NewSecretCrypto(mk)
	js, _ := jwt.NewService("phase4-test-jwt-secret-key-32bytes-minimum!", 7200, 31536000)
	st, err := storage.NewLocalSigV4Storage(filepath.Join(t.TempDir(), "s3"), srv.URL, "ak", "sk")
	if err != nil {
		t.Fatalf("storage init: %v", err)
	}
	reg.MountPrefix("/s3/", st)

	deps := &app.Deps{
		Config:  app.DefaultConfig(srv.URL),
		Store:   store,
		KV:      kv.NewMemoryStore(),
		Storage: st,
		Crypto:  sc,
		JWT:     js,
	}
	Register(reg, deps)

	conn := store.Conn(ctx)
	now := time.Now().UTC().Format("2006-01-02 15:04:05.000")

	resUser, err := conn.ExecContext(ctx,
		`INSERT INTO user (username, email, nickname, status, is_admin, gmt_create, gmt_modified, is_deleted)
		 VALUES ('admin', 'admin@autowonder.test', 'Admin User', 0, 1, ?, ?, 0)`,
		now, now,
	)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	userID, _ := resUser.LastInsertId()

	resOrg, err := conn.ExecContext(ctx,
		`INSERT INTO org (name, active_name_key, slug, owner_id, status, gmt_create, gmt_modified, is_deleted, version)
		 VALUES ('Phase4 Workspace', 'phase4-workspace', 'phase4-ws', ?, 0, ?, ?, 0, 0)`,
		userID, now, now,
	)
	if err != nil {
		t.Fatalf("insert org: %v", err)
	}
	wsID, _ := resOrg.LastInsertId()

	resRole, err := conn.ExecContext(ctx,
		`INSERT INTO workspace_role (tenant_id, code, name, active_name_key, access_level, version, gmt_create, gmt_modified, is_deleted)
		 VALUES (?, 'ADMIN', 'Admin', 'admin', 'ADMIN', 0, ?, ?, 0)`,
		wsID, now, now,
	)
	if err != nil {
		t.Fatalf("insert workspace_role: %v", err)
	}
	roleID, _ := resRole.LastInsertId()

	if _, err := conn.ExecContext(ctx,
		`INSERT INTO org_member (tenant_id, user_id, status, access_level, role_id, gmt_create, gmt_modified, is_deleted)
		 VALUES (?, ?, 0, 'ADMIN', ?, ?, ?, 0)`,
		wsID, userID, roleID, now, now,
	); err != nil {
		t.Fatalf("insert org_member: %v", err)
	}

	resSquad, err := conn.ExecContext(ctx,
		`INSERT INTO squad (tenant_id, name, description, status, debug_log_enabled, gmt_create, gmt_modified, is_deleted)
		 VALUES (?, 'Core Squad', 'Phase 4 test squad', 0, 1, ?, ?, 0)`,
		wsID, now, now,
	)
	if err != nil {
		t.Fatalf("insert squad: %v", err)
	}
	squadID, _ := resSquad.LastInsertId()

	resSdlc, err := conn.ExecContext(ctx,
		`INSERT INTO sdlc (tenant_id, name, description, status, gmt_create, gmt_modified, is_deleted)
		 VALUES (?, 'Standard SDLC', 'Two-step SDLC', 'ONLINE', ?, ?, 0)`,
		wsID, now, now,
	)
	if err != nil {
		t.Fatalf("insert sdlc: %v", err)
	}
	sdlcID, _ := resSdlc.LastInsertId()

	insertAgent := func(name, roleCode, roleName string) (int64, int64) {
		resA, err := conn.ExecContext(ctx,
			`INSERT INTO agent (tenant_id, name, status, kind, latest_version_no, gmt_create, gmt_modified, is_deleted)
			 VALUES (?, ?, 'ONLINE', 'STANDARD', 1, ?, ?, 0)`,
			wsID, name, now, now,
		)
		if err != nil {
			t.Fatalf("insert agent %s: %v", name, err)
		}
		aid, _ := resA.LastInsertId()
		resV, err := conn.ExecContext(ctx,
			`INSERT INTO agent_version (tenant_id, agent_id, version_no, status, role_name, role_code, responsibilities, sdlc_id, gmt_create, gmt_modified, is_deleted)
			 VALUES (?, ?, 1, 'ONLINE', ?, ?, 'You are an expert software engineer.', ?, ?, ?, 0)`,
			wsID, aid, roleName, roleCode, sdlcID, now, now,
		)
		if err != nil {
			t.Fatalf("insert agent_version %s: %v", name, err)
		}
		vid, _ := resV.LastInsertId()
		if _, err := conn.ExecContext(ctx, `UPDATE agent SET online_version_id = ?, editing_version_id = ? WHERE id = ?`, vid, vid, aid); err != nil {
			t.Fatalf("update agent online_version_id: %v", err)
		}
		if _, err := conn.ExecContext(ctx,
			`INSERT INTO squad_member (tenant_id, squad_id, agent_id, gmt_create)
			 VALUES (?, ?, ?, ?)`,
			wsID, squadID, aid, now,
		); err != nil {
			t.Fatalf("insert squad_member: %v", err)
		}
		return aid, vid
	}

	coderID, coderVerID := insertAgent("coder", "coder", "Coder")
	reviewerID, _ := insertAgent("reviewer", "reviewer", "Reviewer")

	encEnv, err := sc.Encrypt("super-secret-api-key")
	if err != nil {
		t.Fatalf("encrypt env var: %v", err)
	}
	resEnv, err := conn.ExecContext(ctx,
		`INSERT INTO environment_variable (tenant_id, name, credential_ref, description, gmt_create, gmt_modified, is_deleted)
		 VALUES (?, 'OPENAI_API_KEY', ?, 'Test env secret', ?, ?, 0)`,
		wsID, encEnv, now, now,
	)
	if err != nil {
		t.Fatalf("insert environment_variable: %v", err)
	}
	envID, _ := resEnv.LastInsertId()
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO agent_environment_variable_ref (tenant_id, agent_version_id, environment_variable_id, gmt_create)
		 VALUES (?, ?, ?, ?)`,
		wsID, coderVerID, envID, now,
	); err != nil {
		t.Fatalf("insert agent_environment_variable_ref: %v", err)
	}

	gateJSON := `{"askWhenUnclear":true,"humanApprovalRequired":true}`
	resStep1, err := conn.ExecContext(ctx,
		`INSERT INTO sdlc_step (tenant_id, sdlc_id, step_order, name, code, handler_type, handler_role_ref, gate_policy_json, gmt_create, gmt_modified, is_deleted)
		 VALUES (?, ?, 1, 'Implement', 'implement', 'AGENT', 'coder', ?, ?, ?, 0)`,
		wsID, sdlcID, gateJSON, now, now,
	)
	if err != nil {
		t.Fatalf("insert sdlc_step 1: %v", err)
	}
	step1ID, _ := resStep1.LastInsertId()

	resStep2, err := conn.ExecContext(ctx,
		`INSERT INTO sdlc_step (tenant_id, sdlc_id, step_order, name, code, handler_type, handler_role_ref, gate_policy_json, gmt_create, gmt_modified, is_deleted)
		 VALUES (?, ?, 2, 'Review', 'review', 'AGENT', 'reviewer', ?, ?, ?, 0)`,
		wsID, sdlcID, gateJSON, now, now,
	)
	if err != nil {
		t.Fatalf("insert sdlc_step 2: %v", err)
	}
	step2ID, _ := resStep2.LastInsertId()

	_, _ = conn.ExecContext(ctx, `UPDATE sdlc SET entry_step_id = ? WHERE id = ?`, step1ID, sdlcID)

	resWi, err := conn.ExecContext(ctx,
		`INSERT INTO workitem (tenant_id, work_type, title, content_md, sdlc_id, current_step_id, assignee_type, assignee_ref, assign_operator_id, creator_id, gmt_create, gmt_modified, is_deleted)
		 VALUES (?, 'TASK', 'Implement Phase 4 WebSocket & Dispatch', 'Build full dispatch engine', ?, ?, 'AGENT', ?, ?, ?, ?, ?, 0)`,
		wsID, sdlcID, step1ID, coderID, userID, userID, now, now,
	)
	if err != nil {
		t.Fatalf("insert workitem: %v", err)
	}
	workitemID, _ := resWi.LastInsertId()

	token, err := js.SignAccess(jwt.TokenPayload{
		JTI:                "phase4-admin-jti",
		UserID:             userID,
		CurrentWorkspaceID: &wsID,
	})
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}

	return &phase4Fixture{
		srv:         srv,
		deps:        deps,
		adminToken:  token,
		workspaceID: wsID,
		userID:      userID,
		squadID:     squadID,
		coderID:     coderID,
		reviewerID:  reviewerID,
		sdlcID:      sdlcID,
		step1ID:     step1ID,
		step2ID:     step2ID,
		workitemID:  workitemID,
	}
}

func doPhase4JSON(t *testing.T, method, url, bearer string, body any) (int, map[string]any) {
	t.Helper()
	return doPhase4JSONHeaders(t, method, url, bearer, nil, body)
}

func doPhase4JSONHeaders(t *testing.T, method, url, bearer string, headers map[string]string, body any) (int, map[string]any) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("http %s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	var parsed map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&parsed)
	return resp.StatusCode, parsed
}

func readWSFrameMatching(t *testing.T, conn *websocket.Conn, timeout time.Duration, matchType string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(deadline)
		_, raw, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read ws frame (waiting for %s): %v", matchType, err)
		}
		var frame map[string]any
		if err := json.Unmarshal(raw, &frame); err != nil {
			t.Fatalf("unmarshal ws frame %s: %v", string(raw), err)
		}
		if matchType == "" || fmt.Sprint(frame["type"]) == matchType {
			return frame
		}
	}
	t.Fatalf("timed out waiting for ws frame type %q", matchType)
	return nil
}

func TestPhase4EndToEndWebSocketDispatchHandoffAndRealtime(t *testing.T) {
	fx := setupPhase4TestServer(t)
	wsBase := "ws" + strings.TrimPrefix(fx.srv.URL, "http")

	// 1. Create executors for coder and reviewer via HTTP API & verify token retrieval, launch-config, model catalog, and launch-command.
	code, createExec1 := doPhase4JSON(t, "POST", fmt.Sprintf("%s/api/agents/%d/executors", fx.srv.URL, fx.coderID), fx.adminToken, map[string]any{
		"name":       "coder-exec-1",
		"clientKind": "QODER_CLI",
	})
	if code != 200 || createExec1["success"] != true {
		t.Fatalf("create coder executor failed: %d %+v", code, createExec1)
	}
	exec1Data := createExec1["data"].(map[string]any)
	exec1ID := int64(exec1Data["id"].(float64))
	exec1Token := exec1Data["token"].(string)
	if exec1Token == "" {
		t.Fatalf("expected issued plaintext token on create executor")
	}

	code, getTok := doPhase4JSON(t, "GET", fmt.Sprintf("%s/api/executors/%d/token", fx.srv.URL, exec1ID), fx.adminToken, nil)
	if code != 200 || getTok["success"] != true {
		t.Fatalf("get executor token failed: %d %+v", code, getTok)
	}
	if fmt.Sprint(getTok["data"]) != exec1Token {
		t.Fatalf("GET /api/executors/{id}/token mismatch: got %v, want %s", getTok["data"], exec1Token)
	}

	code, createExec2 := doPhase4JSON(t, "POST", fmt.Sprintf("%s/api/agents/%d/executors", fx.srv.URL, fx.reviewerID), fx.adminToken, map[string]any{
		"name":       "reviewer-exec-1",
		"clientKind": "QODER_CN_CLI",
	})
	if code != 200 || createExec2["success"] != true {
		t.Fatalf("create reviewer executor failed: %d %+v", code, createExec2)
	}
	exec2Data := createExec2["data"].(map[string]any)
	exec2ID := int64(exec2Data["id"].(float64))
	exec2Token := exec2Data["token"].(string)

	// Check model catalog, runtime-auto-update, launch-config, model-upgrade-policy, launch-command, and daemon env vars.
	code, catResp := doPhase4JSON(t, "GET", fx.srv.URL+"/api/executor-model-catalogs/qoder", fx.adminToken, nil)
	if code != 200 || catResp["success"] != true {
		t.Fatalf("get model catalog failed: %d %+v", code, catResp)
	}
	code, autoUpdResp := doPhase4JSON(t, "GET", fx.srv.URL+"/api/platform/runtime-auto-update", fx.adminToken, nil)
	if code != 200 || autoUpdResp["success"] != true {
		t.Fatalf("get runtime-auto-update failed: %d %+v", code, autoUpdResp)
	}
	code, lcUpd := doPhase4JSON(t, "PUT", fmt.Sprintf("%s/api/executors/%d/launch-config", fx.srv.URL, exec1ID), fx.adminToken, map[string]any{
		"version":         1,
		"memoryMode":      "platform",
		"model":           "auto",
		"reasoningEffort": "medium",
		"contextWindow":   "260000",
	})
	if code != 200 || lcUpd["success"] != true {
		t.Fatalf("update launch-config failed: %d %+v", code, lcUpd)
	}
	code, mupResp := doPhase4JSON(t, "PUT", fmt.Sprintf("%s/api/executors/%d/model-upgrade-policy", fx.srv.URL, exec1ID), fx.adminToken, map[string]any{
		"version": 2,
		"modelUpgradePolicy": map[string]any{
			"enabled": false,
			"levels":  []any{},
		},
	})
	if code != 200 || mupResp["success"] != true {
		t.Fatalf("update model-upgrade-policy failed: %d %+v", code, mupResp)
	}
	code, cmdPosix := doPhase4JSON(t, "POST", fmt.Sprintf("%s/api/executors/%d/launch-command", fx.srv.URL, exec1ID), fx.adminToken, map[string]any{
		"os": "posix",
	})
	if code != 200 || cmdPosix["success"] != true || !strings.Contains(fmt.Sprint(cmdPosix["data"].(map[string]any)["command"]), "connect") {
		t.Fatalf("build posix launch-command failed: %d %+v", code, cmdPosix)
	}
	code, cmdWin := doPhase4JSON(t, "POST", fmt.Sprintf("%s/api/executors/%d/launch-command", fx.srv.URL, exec1ID), fx.adminToken, map[string]any{
		"os": "windows",
	})
	if code != 200 || cmdWin["success"] != true || !strings.Contains(fmt.Sprint(cmdWin["data"].(map[string]any)["command"]), "-EncodedCommand") {
		t.Fatalf("build windows launch-command failed: %d %+v", code, cmdWin)
	}
	code, daemonEnv := doPhase4JSON(t, "GET", fmt.Sprintf("%s/api/daemon/executors/%d/environment-variables", fx.srv.URL, exec1ID), exec1Token, nil)
	if code != 200 {
		t.Fatalf("daemon get environment-variables failed: %d %+v", code, daemonEnv)
	}
	envMap, _ := daemonEnv["environmentVariables"].(map[string]any)
	if envMap == nil || envMap["OPENAI_API_KEY"] != "super-secret-api-key" {
		t.Fatalf("expected decrypted OPENAI_API_KEY, got %+v", daemonEnv)
	}

	// 2. Connect Browser Realtime WebSocket subscriber at /ws, authenticate & subscribe to workspace + workitem channels.
	browserWS, _, err := websocket.DefaultDialer.Dial(wsBase+"/ws", nil)
	if err != nil {
		t.Fatalf("dial /ws failed: %v", err)
	}
	defer browserWS.Close()

	if err := browserWS.WriteJSON(map[string]any{
		"type":  "auth",
		"token": fx.adminToken,
	}); err != nil {
		t.Fatalf("browser ws auth write: %v", err)
	}
	_ = readWSFrameMatching(t, browserWS, 3*time.Second, "auth_ok")

	if err := browserWS.WriteJSON(map[string]any{
		"type": "subscribe",
		"channels": []string{
			fmt.Sprintf("workspace:%d", fx.workspaceID),
			fmt.Sprintf("workitem:%d", fx.workitemID),
		},
	}); err != nil {
		t.Fatalf("browser ws subscribe write: %v", err)
	}
	_ = readWSFrameMatching(t, browserWS, 3*time.Second, "subscribed")

	browserEventsCh := make(chan map[string]any, 64)
	go func() {
		for {
			_, raw, err := browserWS.ReadMessage()
			if err != nil {
				return
			}
			var msg map[string]any
			if json.Unmarshal(raw, &msg) == nil {
				select {
				case browserEventsCh <- msg:
				default:
				}
			}
		}
	}()

	// 3. Connect real gorilla/websocket clients to /ws/executor for Executor 1 (coder) and Executor 2 (reviewer).
	exec1URL := fmt.Sprintf("%s/ws/executor?executorId=%d&token=%s&maxConcurrentDispatches=4&hostname=coder-box-1", wsBase, exec1ID, exec1Token)
	exec1WS, _, err := websocket.DefaultDialer.Dial(exec1URL, nil)
	if err != nil {
		t.Fatalf("dial /ws/executor (exec1) failed: %v", err)
	}
	defer exec1WS.Close()

	exec2URL := fmt.Sprintf("%s/ws/executor?executorId=%d&token=%s&maxConcurrentDispatches=4&hostname=reviewer-box-1", wsBase, exec2ID, exec2Token)
	exec2WS, _, err := websocket.DefaultDialer.Dial(exec2URL, nil)
	if err != nil {
		t.Fatalf("dial /ws/executor (exec2) failed: %v", err)
	}
	defer exec2WS.Close()

	// Verify online presence via Deps hooks (waiting briefly for post-101 @OnOpen registration) and HTTP GET /api/executors.
	waitExecOnline := func(id int64) {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if fx.deps.IsExecutorOnline(id) {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("expected executor %d to become online after /ws/executor connect", id)
	}
	waitExecOnline(exec1ID)
	waitExecOnline(exec2ID)
	onlineCoderExecs := fx.deps.OnlineExecutorIDs(fx.coderID)
	if len(onlineCoderExecs) != 1 || onlineCoderExecs[0] != exec1ID {
		t.Fatalf("expected OnlineExecutorIDs(coder)=[%d], got %+v", exec1ID, onlineCoderExecs)
	}

	// Send HEARTBEAT with protocol features so debugLog, steering, and env vars are negotiated.
	hbFrame := map[string]any{
		"type":                    "HEARTBEAT",
		"executorId":              exec1ID,
		"version":                 "0.3.12",
		"hostname":                "coder-box-1",
		"maxConcurrentDispatches": 4,
		"protocolFeatures": []string{
			"DEBUG_LOG_V1",
			"terminal_steer_v1",
			"AGENT_ENVIRONMENT_VARIABLES_V1",
			"EXECUTOR_RESTART_V1",
			"EXECUTOR_UPDATE_V1",
		},
	}
	if err := exec1WS.WriteJSON(hbFrame); err != nil {
		t.Fatalf("write exec1 heartbeat: %v", err)
	}
	time.Sleep(40 * time.Millisecond)

	code, listExecs := doPhase4JSON(t, "GET", fx.srv.URL+"/api/executors", fx.adminToken, nil)
	if code != 200 || listExecs["success"] != true {
		t.Fatalf("GET /api/executors failed: %d %+v", code, listExecs)
	}
	execItems := listExecs["data"].([]any)
	if len(execItems) < 2 {
		t.Fatalf("expected at least 2 executors in workspace list, got %d", len(execItems))
	}

	// 4. Trigger d.OnWorkitemAssigned -> verify TASK_DISPATCH arrives over /ws/executor and capsule ZIP is downloadable.
	sdlcIDCopy := fx.sdlcID
	dispatchID, err := fx.deps.OnWorkitemAssigned(context.Background(), fx.workspaceID, fx.workitemID, fx.coderID, &sdlcIDCopy, "WORKITEM")
	if err != nil {
		t.Fatalf("OnWorkitemAssigned failed: %v", err)
	}
	if dispatchID <= 0 {
		t.Fatalf("expected positive dispatchID, got %d", dispatchID)
	}

	tdFrame := readWSFrameMatching(t, exec1WS, 5*time.Second, "TASK_DISPATCH")
	if int64(tdFrame["dispatchId"].(float64)) != dispatchID {
		t.Fatalf("TASK_DISPATCH dispatchId mismatch: got %v, want %d", tdFrame["dispatchId"], dispatchID)
	}
	// H4 Regression: verify TASK_DISPATCH issues a valid `awdispatch_` token with purpose="dispatch-mcp" and uid>0
	mcpTok := fmt.Sprint(tdFrame["dispatchMcpToken"])
	if !strings.HasPrefix(mcpTok, "awdispatch_") {
		t.Fatalf("expected TASK_DISPATCH dispatchMcpToken to start with awdispatch_, got %q", mcpTok)
	}
	rawDispatchJWT := strings.TrimPrefix(mcpTok, "awdispatch_")
	dUID, dWS, dPurpose, dSubID, dErr := fx.deps.JWT.ParseScoped(rawDispatchJWT)
	if dErr != nil || dUID <= 0 || dWS != fx.workspaceID || dPurpose != "dispatch-mcp" || dSubID != dispatchID {
		t.Fatalf("invalid TASK_DISPATCH mcpToken claims: uid=%d ws=%d purpose=%q sub=%d err=%v", dUID, dWS, dPurpose, dSubID, dErr)
	}
	if _, escErr := fx.deps.JWT.Parse(rawDispatchJWT); escErr == nil {
		t.Fatalf("expected jwt.Parse to reject dispatch-scoped token as user login session")
	}
	dlURL := fmt.Sprint(tdFrame["downloadUrl"])
	if dlURL == "" {
		t.Fatalf("expected non-empty downloadUrl in TASK_DISPATCH: %+v", tdFrame)
	}
	zipResp, err := http.Get(dlURL)
	if err != nil {
		t.Fatalf("download task package zip: %v", err)
	}
	zipBytes, _ := io.ReadAll(zipResp.Body)
	_ = zipResp.Body.Close()
	if zipResp.StatusCode != 200 || len(zipBytes) == 0 {
		t.Fatalf("expected HTTP 200 capsule zip from %s, got %d (%d bytes)", dlURL, zipResp.StatusCode, len(zipBytes))
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("invalid capsule zip archive: %v", err)
	}
	foundManifest := false
	for _, f := range zr.File {
		if f.Name == "manifest.json" {
			foundManifest = true
		}
	}
	if !foundManifest {
		t.Fatalf("expected manifest.json inside capsule zip")
	}

	// Subscribe browser WS directly to dispatch:{dispatchID} as well.
	_ = browserWS.WriteJSON(map[string]any{
		"type":    "subscribe",
		"channel": fmt.Sprintf("dispatch:%d", dispatchID),
	})

	// 5. Reply TASK_ACK -> verify dispatch status is ACKED.
	if err := exec1WS.WriteJSON(map[string]any{
		"type":       "TASK_ACK",
		"dispatchId": dispatchID,
	}); err != nil {
		t.Fatalf("write TASK_ACK: %v", err)
	}

	waitForDispatchStatus := func(targetID int64, want string) map[string]any {
		deadline := time.Now().Add(4 * time.Second)
		var last map[string]any
		for time.Now().Before(deadline) {
			c, body := doPhase4JSON(t, "GET", fmt.Sprintf("%s/api/dispatches/%d", fx.srv.URL, targetID), fx.adminToken, nil)
			if c == 200 && body["success"] == true {
				d := body["data"].(map[string]any)
				last = d
				if fmt.Sprint(d["status"]) == want {
					return d
				}
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("dispatch %d did not reach status %s (last=%+v)", targetID, want, last)
		return nil
	}
	waitForDispatchStatus(dispatchID, "ACKED")

	// 6. Send TASK_PROGRESS frames -> verify RUNNING status, runtime-trace endpoints, and live-activity!
	if err := exec1WS.WriteJSON(map[string]any{
		"type":       "TASK_PROGRESS",
		"dispatchId": dispatchID,
		"runtimeEvent": map[string]any{
			"eventId":   "evt-1",
			"seq":       1,
			"eventType": "bash.command_started",
			"stepId":    fx.step1ID,
			"stepName":  "Implement",
			"command":   "go test ./...",
			"message":   "Running Go test suite",
		},
	}); err != nil {
		t.Fatalf("write TASK_PROGRESS 1: %v", err)
	}
	if err := exec1WS.WriteJSON(map[string]any{
		"type":       "TASK_PROGRESS",
		"dispatchId": dispatchID,
		"runtimeEvent": map[string]any{
			"eventId":   "evt-2",
			"seq":       2,
			"eventType": "agent.message",
			"stepId":    fx.step1ID,
			"stepName":  "Implement",
			"message":   "Implementing Phase 4 handlers",
		},
	}); err != nil {
		t.Fatalf("write TASK_PROGRESS 2: %v", err)
	}

	waitForDispatchStatus(dispatchID, "RUNNING")

	code, rtSummary := doPhase4JSON(t, "GET", fmt.Sprintf("%s/api/dispatches/%d/runtime-trace", fx.srv.URL, dispatchID), fx.adminToken, nil)
	if code != 200 || rtSummary["success"] != true {
		t.Fatalf("GET runtime-trace failed: %d %+v", code, rtSummary)
	}
	code, rtEvents := doPhase4JSON(t, "GET", fmt.Sprintf("%s/api/dispatches/%d/runtime-trace/events", fx.srv.URL, dispatchID), fx.adminToken, nil)
	if code != 200 || rtEvents["success"] != true {
		t.Fatalf("GET runtime-trace/events failed: %d %+v", code, rtEvents)
	}
	if evList, ok := rtEvents["data"].(map[string]any)["events"].([]any); !ok || len(evList) < 2 {
		t.Fatalf("expected >= 2 runtime events, got %+v", rtEvents["data"])
	}
	code, rtWindow := doPhase4JSON(t, "GET", fmt.Sprintf("%s/api/dispatches/%d/runtime-trace/events/window", fx.srv.URL, dispatchID), fx.adminToken, nil)
	if code != 200 || rtWindow["success"] != true {
		t.Fatalf("GET runtime-trace/events/window failed: %d %+v", code, rtWindow)
	}
	code, rtActs := doPhase4JSON(t, "GET", fmt.Sprintf("%s/api/dispatches/%d/runtime-trace/activities", fx.srv.URL, dispatchID), fx.adminToken, nil)
	if code != 200 || rtActs["success"] != true {
		t.Fatalf("GET runtime-trace/activities failed: %d %+v", code, rtActs)
	}
	code, liveAct := doPhase4JSON(t, "GET", fmt.Sprintf("%s/api/dispatches/%d/live-activity", fx.srv.URL, dispatchID), fx.adminToken, nil)
	if code != 200 || liveAct["success"] != true {
		t.Fatalf("GET live-activity failed: %d %+v", code, liveAct)
	}

	// 7. Test Guidance (TASK_STEER -> TASK_STEER_ACK), Dispatch Requests (INPUT + user reply), Checkpoint Upload, and DebugLog Presigned Upload!
	code, createGuid := doPhase4JSON(t, "POST", fmt.Sprintf("%s/api/dispatches/%d/guidance", fx.srv.URL, dispatchID), fx.adminToken, map[string]any{
		"content": "Ensure strict SQLite compatibility for timestamps.",
	})
	if code != 200 || createGuid["success"] != true {
		t.Fatalf("POST guidance failed: %d %+v", code, createGuid)
	}
	steerFrame := readWSFrameMatching(t, exec1WS, 4*time.Second, "TASK_STEER")
	guidanceID := int64(steerFrame["guidanceId"].(float64))
	if err := exec1WS.WriteJSON(map[string]any{
		"type":       "TASK_STEER_ACK",
		"dispatchId": dispatchID,
		"guidanceId": guidanceID,
		"applied":    true,
	}); err != nil {
		t.Fatalf("write TASK_STEER_ACK: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	code, listGuid := doPhase4JSON(t, "GET", fmt.Sprintf("%s/api/dispatches/%d/guidance", fx.srv.URL, dispatchID), fx.adminToken, nil)
	if code != 200 || listGuid["success"] != true {
		t.Fatalf("GET guidance failed: %d %+v", code, listGuid)
	}

	// Daemon INPUT request + user reply
	code, daemonReq := doPhase4JSON(t, "POST", fmt.Sprintf("%s/api/daemon/dispatches/%d/requests", fx.srv.URL, dispatchID), exec1Token, map[string]any{
		"kind":        "INPUT",
		"key":         "confirm_timeout",
		"stepId":      fmt.Sprintf("%d", fx.step1ID),
		"stepAttempt": 1,
		"message":     "Should ACK timeout remain 30s?",
		"schema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"confirm": map[string]any{"type": "boolean"},
			},
		},
	})
	if code != 200 {
		t.Fatalf("daemon create dispatch request failed: %d %+v", code, daemonReq)
	}
	reqID := int64(daemonReq["id"].(float64))

	code, replyReq := doPhase4JSON(t, "POST", fmt.Sprintf("%s/api/workitems/%d/dispatch-requests/%d/reply", fx.srv.URL, fx.workitemID, reqID), fx.adminToken, map[string]any{
		"action":  "accept",
		"content": map[string]any{"confirm": true},
	})
	if code != 200 || replyReq["success"] != true {
		t.Fatalf("reply dispatch request failed: %d %+v", code, replyReq)
	}

	// Daemon multipart checkpoint upload
	var cpBuf bytes.Buffer
	cpWriter := multipart.NewWriter(&cpBuf)
	_ = cpWriter.WriteField("checkpointSeq", "1")
	_ = cpWriter.WriteField("provider", "QODER_CLI")
	_ = cpWriter.WriteField("providerSessionId", "qoder-sess-001")
	part, _ := cpWriter.CreateFormFile("checkpoint", "checkpoint-1.tar.gz")
	_, _ = part.Write([]byte("checkpoint-binary-payload"))
	_ = cpWriter.Close()

	cpHTTPReq, _ := http.NewRequest("POST", fmt.Sprintf("%s/api/daemon/dispatches/%d/checkpoint?token=%s", fx.srv.URL, dispatchID, exec1Token), &cpBuf)
	cpHTTPReq.Header.Set("Content-Type", cpWriter.FormDataContentType())
	cpResp, err := http.DefaultClient.Do(cpHTTPReq)
	if err != nil {
		t.Fatalf("upload checkpoint: %v", err)
	}
	_ = cpResp.Body.Close()
	if cpResp.StatusCode != 200 {
		t.Fatalf("expected 200 on checkpoint upload, got %d", cpResp.StatusCode)
	}

	// Daemon debug-log presigned upload + PUT to local SigV4 S3
	code, dbgPresign := doPhase4JSON(t, "POST", fmt.Sprintf("%s/api/daemon/dispatches/%d/debug-log-upload?token=%s", fx.srv.URL, dispatchID, exec1Token), "", map[string]any{
		"dispatchStatus": "SUCCEEDED",
		"sizeBytes":      28,
		"sha256":         "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
	})
	if code != 200 {
		t.Fatalf("debug-log-upload presign failed: %d %+v", code, dbgPresign)
	}
	putReq, _ := http.NewRequest("PUT", fmt.Sprint(dbgPresign["uploadUrl"]), bytes.NewReader([]byte("fake-gzip-debug-log-contents")))
	putReq.Header.Set("Content-Type", "application/gzip")
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil {
		t.Fatalf("PUT debug log to presigned url: %v", err)
	}
	_ = putResp.Body.Close()
	if putResp.StatusCode != 200 {
		t.Fatalf("expected 200 on presigned S3 PUT, got %d", putResp.StatusCode)
	}

	// 8. Send TASK_RESULT -> receive TASK_RESULT_ACK, verify dispatch is SUCCEEDED and debug log is queryable!
	if err := exec1WS.WriteJSON(map[string]any{
		"type":                  "TASK_RESULT",
		"dispatchId":            dispatchID,
		"resultProtocolVersion": 2,
		"resultId":              "11111111-2222-3333-4444-555555555555",
		"success":               true,
		"exitCode":              0,
		"durationMs":            1420,
		"resultSummary":         "Completed implementation and unit tests.",
		"debugLog": map[string]any{
			"status":    "UPLOADED",
			"channel":   "DIRECT",
			"objectKey": dbgPresign["objectKey"],
			"sizeBytes": 28,
			"sha256":    "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		},
	}); err != nil {
		t.Fatalf("write TASK_RESULT: %v", err)
	}

	resAck := readWSFrameMatching(t, exec1WS, 4*time.Second, "TASK_RESULT_ACK")
	if resAck["accepted"] != true && fmt.Sprint(resAck["disposition"]) != "ACCEPTED" {
		t.Fatalf("expected TASK_RESULT_ACK accepted, got %+v", resAck)
	}
	waitForDispatchStatus(dispatchID, "SUCCEEDED")

	code, dbgList := doPhase4JSON(t, "GET", fmt.Sprintf("%s/api/debug-logs?sourceType=WORKITEM&sourceId=%d", fx.srv.URL, fx.workitemID), fx.adminToken, nil)
	if code != 200 || dbgList["success"] != true {
		t.Fatalf("GET /api/debug-logs failed: %d %+v", code, dbgList)
	}
	if items, ok := dbgList["data"].([]any); !ok || len(items) == 0 {
		t.Fatalf("expected at least 1 uploaded debug log item, got %+v", dbgList["data"])
	}

	// 9. Send TASK_HANDOFF to online "reviewer" agent -> verify TASK_HANDOFF_RESULT (AGENT_DISPATCHED) & Executor 2 receives TASK_DISPATCH!
	if err := exec1WS.WriteJSON(map[string]any{
		"type":       "TASK_HANDOFF",
		"dispatchId": dispatchID,
		"handoffId":  "handoff-to-reviewer-1",
		"to":         "reviewer",
		"toType":     "AGENT",
		"summary":    "Ready for code review",
	}); err != nil {
		t.Fatalf("write TASK_HANDOFF: %v", err)
	}

	hoRes := readWSFrameMatching(t, exec1WS, 4*time.Second, "TASK_HANDOFF_RESULT")
	if fmt.Sprint(hoRes["status"]) != "AGENT_DISPATCHED" {
		t.Fatalf("expected TASK_HANDOFF_RESULT status=AGENT_DISPATCHED, got %+v", hoRes)
	}

	td2Frame := readWSFrameMatching(t, exec2WS, 5*time.Second, "TASK_DISPATCH")
	dispatch2ID := int64(td2Frame["dispatchId"].(float64))
	if dispatch2ID <= 0 || dispatch2ID == dispatchID {
		t.Fatalf("expected distinct downstream dispatchId on reviewer executor, got %d", dispatch2ID)
	}

	// ACK downstream dispatch on reviewer, complete it, and hand off to HUMAN!
	_ = exec2WS.WriteJSON(map[string]any{"type": "TASK_ACK", "dispatchId": dispatch2ID})
	waitForDispatchStatus(dispatch2ID, "ACKED")

	_ = exec2WS.WriteJSON(map[string]any{
		"type":                  "TASK_RESULT",
		"dispatchId":            dispatch2ID,
		"resultProtocolVersion": 2,
		"resultId":              "22222222-3333-4444-5555-666666666666",
		"success":               true,
		"exitCode":              0,
		"resultSummary":         "Code review approved.",
	})
	_ = readWSFrameMatching(t, exec2WS, 4*time.Second, "TASK_RESULT_ACK")
	waitForDispatchStatus(dispatch2ID, "SUCCEEDED")

	_ = exec2WS.WriteJSON(map[string]any{
		"type":       "TASK_HANDOFF",
		"dispatchId": dispatch2ID,
		"handoffId":  "handoff-to-human-1",
		"toType":     "HUMAN",
		"summary":    "All checks green, ready for human acceptance.",
	})
	hoHuman := readWSFrameMatching(t, exec2WS, 4*time.Second, "TASK_HANDOFF_RESULT")
	if fmt.Sprint(hoHuman["status"]) != "HUMAN_ASSIGNED" {
		t.Fatalf("expected TASK_HANDOFF_RESULT status=HUMAN_ASSIGNED, got %+v", hoHuman)
	}

	// Verify GET /api/dispatches?workitem_id=... lists both dispatches!
	code, listDisp := doPhase4JSON(t, "GET", fmt.Sprintf("%s/api/dispatches?workitem_id=%d", fx.srv.URL, fx.workitemID), fx.adminToken, nil)
	if code != 200 || listDisp["success"] != true {
		t.Fatalf("GET /api/dispatches failed: %d %+v", code, listDisp)
	}
	switch dVal := listDisp["data"].(type) {
	case map[string]any:
		if items, ok := dVal["list"].([]any); !ok || len(items) < 2 {
			t.Fatalf("expected >= 2 dispatches for workitem, got %+v", dVal)
		}
	case []any:
		if len(dVal) < 2 {
			t.Fatalf("expected >= 2 dispatches for workitem, got %+v", dVal)
		}
	default:
		t.Fatalf("unexpected GET /api/dispatches data type: %T %+v", listDisp["data"], listDisp["data"])
	}

	// 10. Verify /ws Browser Realtime subscriber received live broadcast updates!
	receivedBrowserEvents := 0
	collectDeadline := time.After(2 * time.Second)
collectLoop:
	for {
		select {
		case <-browserEventsCh:
			receivedBrowserEvents++
			if receivedBrowserEvents >= 3 {
				break collectLoop
			}
		case <-collectDeadline:
			break collectLoop
		}
	}
	if receivedBrowserEvents == 0 {
		t.Fatalf("expected /ws browser realtime subscriber to receive live dispatch/activity broadcasts, got 0")
	}
}

func TestPhase4PauseContinueRecoveryDiagnosticsAndSweepers(t *testing.T) {
	fx := setupPhase4TestServer(t)
	wsBase := "ws" + strings.TrimPrefix(fx.srv.URL, "http")

	code, createExec := doPhase4JSON(t, "POST", fmt.Sprintf("%s/api/agents/%d/executors", fx.srv.URL, fx.coderID), fx.adminToken, map[string]any{
		"name":       "coder-exec-pause",
		"clientKind": "QODER_CLI",
	})
	if code != 200 || createExec["success"] != true {
		t.Fatalf("create executor failed: %d %+v", code, createExec)
	}
	execData := createExec["data"].(map[string]any)
	execID := int64(execData["id"].(float64))
	execToken := execData["token"].(string)

	execURL := fmt.Sprintf("%s/ws/executor?executorId=%d&token=%s&maxConcurrentDispatches=3&hostname=pause-host", wsBase, execID, execToken)
	execWS, _, err := websocket.DefaultDialer.Dial(execURL, nil)
	if err != nil {
		t.Fatalf("dial /ws/executor: %v", err)
	}
	defer execWS.Close()

	deadline := time.Now().Add(2 * time.Second)
	for !fx.deps.IsExecutorOnline(execID) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !fx.deps.IsExecutorOnline(execID) {
		t.Fatalf("expected executor %d online", execID)
	}
	if err := execWS.WriteJSON(map[string]any{
		"type":                    "HEARTBEAT",
		"executorId":              execID,
		"version":                 "0.3.12",
		"maxConcurrentDispatches": 3,
		"protocolFeatures":        []string{"AGENT_ENVIRONMENT_VARIABLES_V1", "DEBUG_LOG_V1", "terminal_steer_v1"},
	}); err != nil {
		t.Fatalf("write heartbeat: %v", err)
	}
	time.Sleep(30 * time.Millisecond)

	sdlcCopy := fx.sdlcID
	dispatchID, err := fx.deps.OnWorkitemAssigned(context.Background(), fx.workspaceID, fx.workitemID, fx.coderID, &sdlcCopy, "WORKITEM")
	if err != nil {
		t.Fatalf("OnWorkitemAssigned: %v", err)
	}
	_ = readWSFrameMatching(t, execWS, 4*time.Second, "TASK_DISPATCH")
	_ = execWS.WriteJSON(map[string]any{"type": "TASK_ACK", "dispatchId": dispatchID})
	time.Sleep(40 * time.Millisecond)

	// Upload a checkpoint before pausing
	var cpBuf bytes.Buffer
	cpW := multipart.NewWriter(&cpBuf)
	_ = cpW.WriteField("checkpointSeq", "1")
	_ = cpW.WriteField("provider", "QODER_CLI")
	_ = cpW.WriteField("providerSessionId", "pause-sess-1")
	pFile, _ := cpW.CreateFormFile("checkpoint", "cp1.tar.gz")
	_, _ = pFile.Write([]byte("pause-checkpoint-archive"))
	_ = cpW.Close()
	cpReq, _ := http.NewRequest("POST", fmt.Sprintf("%s/api/daemon/dispatches/%d/checkpoint?token=%s", fx.srv.URL, dispatchID, execToken), &cpBuf)
	cpReq.Header.Set("Content-Type", cpW.FormDataContentType())
	cpResp, err := http.DefaultClient.Do(cpReq)
	if err != nil || cpResp.StatusCode != 200 {
		t.Fatalf("checkpoint upload failed: err=%v resp=%v", err, cpResp)
	}
	var cpBody map[string]any
	_ = json.NewDecoder(cpResp.Body).Decode(&cpBody)
	_ = cpResp.Body.Close()
	cpSha := fmt.Sprint(cpBody["sha256"])

	// Pause dispatch -> executor receives TASK_PAUSE -> replies TASK_PAUSED -> receives TASK_RESULT_ACK
	code, pauseResp := doPhase4JSON(t, "POST", fmt.Sprintf("%s/api/workitems/%d/dispatches/%d/pause", fx.srv.URL, fx.workitemID, dispatchID), fx.adminToken, nil)
	if code != 200 || pauseResp["success"] != true {
		t.Fatalf("pause dispatch failed: %d %+v", code, pauseResp)
	}
	_ = readWSFrameMatching(t, execWS, 4*time.Second, "TASK_PAUSE")
	_ = execWS.WriteJSON(map[string]any{
		"type":             "TASK_PAUSED",
		"dispatchId":       dispatchID,
		"checkpointSeq":    1,
		"checkpointSha256": cpSha,
	})
	pauseAck := readWSFrameMatching(t, execWS, 4*time.Second, "TASK_RESULT_ACK")
	if pauseAck["accepted"] != true {
		t.Fatalf("expected TASK_PAUSED ack accepted=true, got %+v", pauseAck)
	}

	// Verify GET /api/workitems/{workitemId}/recovery and GET /api/dispatches/{dispatchId}/diagnostics
	code, recState := doPhase4JSON(t, "GET", fmt.Sprintf("%s/api/workitems/%d/recovery", fx.srv.URL, fx.workitemID), fx.adminToken, nil)
	if code != 200 || recState["success"] != true {
		t.Fatalf("GET recovery state failed: %d %+v", code, recState)
	}
	code, diagList := doPhase4JSON(t, "GET", fmt.Sprintf("%s/api/dispatches/%d/diagnostics", fx.srv.URL, dispatchID), fx.adminToken, nil)
	if code != 200 || diagList["success"] != true {
		t.Fatalf("GET diagnostics list failed: %d %+v", code, diagList)
	}

	// Continue paused dispatch -> creates resumed dispatch and sends TASK_DISPATCH
	code, contResp := doPhase4JSON(t, "POST", fmt.Sprintf("%s/api/workitems/%d/dispatches/%d/continue", fx.srv.URL, fx.workitemID, dispatchID), fx.adminToken, nil)
	if code != 200 || contResp["success"] != true {
		t.Fatalf("continue dispatch failed: %d %+v", code, contResp)
	}
	resumedTD := readWSFrameMatching(t, execWS, 4*time.Second, "TASK_DISPATCH")
	resumedID := int64(resumedTD["dispatchId"].(float64))
	if resumedID <= dispatchID {
		t.Fatalf("expected resumed dispatchId > %d, got %d", dispatchID, resumedID)
	}

	// Exercise all 5 scheduled job sweepers directly against SQLite to ensure zero SQL errors
	eng := newEngine(fx.deps)
	ctx := context.Background()
	eng.SweepGuidanceDelivery(ctx)
	eng.SweepDebugLogReconciliation(ctx)
	eng.SweepDispatchCompensation(ctx)
	eng.SweepExecutorUpdates(ctx)
	eng.SweepModelCatalogs(ctx)

	// Delete executor and verify soft-deletion
	code, delResp := doPhase4JSON(t, "DELETE", fmt.Sprintf("%s/api/executors/%d", fx.srv.URL, execID), fx.adminToken, nil)
	if code != 200 || delResp["success"] != true {
		t.Fatalf("DELETE executor failed: %d %+v", code, delResp)
	}
}

func TestExecutorDualLauncherCommandsAndUpgradeHandshakeRollback(t *testing.T) {
	fx := setupPhase4TestServer(t)
	wsBase := "ws" + strings.TrimPrefix(fx.srv.URL, "http")

	code, created := doPhase4JSON(t, "POST", fmt.Sprintf("%s/api/agents/%d/executors", fx.srv.URL, fx.coderID), fx.adminToken, map[string]any{
		"name":       "rust-vs-npm-exec",
		"clientKind": "QODER_CLI",
	})
	if code != 200 || created["success"] != true {
		t.Fatalf("create executor failed: %d %+v", code, created)
	}
	ed := created["data"].(map[string]any)
	execID := int64(ed["id"].(float64))
	execToken := ed["token"].(string)

	// 1. Default SquadForge launch command renders native Rust `squadforge connect ...` while exposing both `rustCommand` and `npmCommand`
	code, lcRust := doPhase4JSON(t, "POST", fmt.Sprintf("%s/api/executors/%d/launch-command", fx.srv.URL, execID), fx.adminToken, map[string]any{
		"os": "posix",
	})
	if code != 200 || lcRust["success"] != true {
		t.Fatalf("build default rust launch-command failed: %d %+v", code, lcRust)
	}
	rustData := lcRust["data"].(map[string]any)
	if rustData["runtimeLauncher"] != "rust" {
		t.Fatalf("expected runtimeLauncher=rust, got %v", rustData["runtimeLauncher"])
	}
	rustCmdStr := fmt.Sprint(rustData["command"])
	npmCmdStr := fmt.Sprint(rustData["npmCommand"])
	if !strings.HasPrefix(rustCmdStr, "squadforge connect ") || !strings.HasPrefix(npmCmdStr, "npx -y @alicloud/autowonder@") {
		t.Fatalf("unexpected rust/npm commands: rust=%q npm=%q", rustCmdStr, npmCmdStr)
	}

	// 2. Explicit `runtimeLauncher: "npm"` returns the upstream npm package command
	code, lcNpm := doPhase4JSON(t, "POST", fmt.Sprintf("%s/api/executors/%d/launch-command", fx.srv.URL, execID), fx.adminToken, map[string]any{
		"os":              "posix",
		"runtimeLauncher": "npm",
	})
	if code != 200 || lcNpm["success"] != true || lcNpm["data"].(map[string]any)["runtimeLauncher"] != "npm" {
		t.Fatalf("build npm launch-command failed: %d %+v", code, lcNpm)
	}

	// 3. Save edited native Rust command (`--max-tasks 4 --debug`), then save edited npm command (`@0.3.49 --max-tasks 5`), and reject identity tampering
	editedRust := strings.Replace(rustCmdStr, "--max-tasks 10", "--max-tasks 4", 1)
	if editedRust == rustCmdStr {
		editedRust = strings.Replace(rustCmdStr, "--max-tasks 3", "--max-tasks 4", 1)
	}
	editedRust += " --debug"
	code, savedRust := doPhase4JSON(t, "PUT", fmt.Sprintf("%s/api/executors/%d/launch-command", fx.srv.URL, execID), fx.adminToken, map[string]any{
		"version": 1,
		"command": editedRust,
	})
	if code != 200 || savedRust["success"] != true {
		t.Fatalf("save edited rust command failed: %d %+v (cmd=%s)", code, savedRust, editedRust)
	}

	editedNpm := strings.Replace(npmCmdStr, "@0.3.48", "@0.3.49", 1)
	editedNpm = strings.Replace(editedNpm, "--max-tasks 10", "--max-tasks 5", 1)
	editedNpm = strings.Replace(editedNpm, "--max-tasks 3", "--max-tasks 5", 1)
	code, savedNpm := doPhase4JSON(t, "PUT", fmt.Sprintf("%s/api/executors/%d/launch-command", fx.srv.URL, execID), fx.adminToken, map[string]any{
		"version": 2,
		"command": editedNpm,
	})
	if code != 200 || savedNpm["success"] != true {
		t.Fatalf("save edited npm command failed: %d %+v (cmd=%s)", code, savedNpm, editedNpm)
	}

	tampered := strings.Replace(editedNpm, execToken, "tampered-token", 1)
	_, rejected := doPhase4JSON(t, "PUT", fmt.Sprintf("%s/api/executors/%d/launch-command", fx.srv.URL, execID), fx.adminToken, map[string]any{
		"version": 3,
		"command": tampered,
	})
	if rejected["success"] == true {
		t.Fatalf("expected tampered token command to be rejected: %+v", rejected)
	}

	// 4. Executor upgrade rollback & replacement-process target-version handshake verification
	oldWS, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("%s/ws/executor?executorId=%d&token=%s", wsBase, execID, execToken), nil)
	if err != nil {
		t.Fatalf("dial old executor ws: %v", err)
	}
	defer oldWS.Close()

	// Disable auto-update momentarily so we control manual update tasks deterministically
	fx.deps.Config.ExecutorAutoUpdateEnabled = false
	_ = oldWS.WriteJSON(map[string]any{
		"type":             "HEARTBEAT",
		"executorId":       execID,
		"version":          "0.3.40",
		"protocolFeatures": []string{"DEBUG_LOG_V1", "EXECUTOR_RESTART_V1", "EXECUTOR_UPDATE_V1"},
	})
	time.Sleep(120 * time.Millisecond)

	// 4a. Trigger manual upgrade #1 -> simulate staged binary verification failure & rollback
	code, upg1 := doPhase4JSON(t, "POST", fmt.Sprintf("%s/api/executors/%d/update", fx.srv.URL, execID), fx.adminToken, nil)
	if code != 200 || upg1["success"] != true {
		t.Fatalf("trigger upgrade #1 failed: %d %+v", code, upg1)
	}
	upgFrame1 := readWSFrameMatching(t, oldWS, 3*time.Second, "EXECUTOR_UPGRADE")
	reqID1 := fmt.Sprint(upgFrame1["requestId"])
	_ = oldWS.WriteJSON(map[string]any{
		"type":           "EXECUTOR_UPGRADE_RESULT",
		"requestId":      reqID1,
		"status":         "FAILED",
		"phase":          "failed",
		"terminal":       true,
		"version":        "0.3.40",
		"currentVersion": "0.3.40",
		"error":          "rolled back to 0.3.40: staged binary version mismatch",
	})
	time.Sleep(120 * time.Millisecond)

	var st1, err1 string
	_ = fx.deps.Store.DB.QueryRow(`SELECT status, COALESCE(last_error, '') FROM executor_update_task WHERE request_id = ?`, reqID1).Scan(&st1, &err1)
	if st1 != "FAILED" || !strings.Contains(err1, "rolled back to 0.3.40") {
		t.Fatalf("expected rollback failure recorded on executor_update_task, got status=%q err=%q", st1, err1)
	}

	// 4b. Trigger manual upgrade #2 -> old process reports `applying` and disconnects; replacement process connects and reports target version `0.3.48`
	code, upg2 := doPhase4JSON(t, "POST", fmt.Sprintf("%s/api/executors/%d/update", fx.srv.URL, execID), fx.adminToken, nil)
	if code != 200 || upg2["success"] != true {
		t.Fatalf("trigger upgrade #2 failed: %d %+v", code, upg2)
	}
	upgFrame2 := readWSFrameMatching(t, oldWS, 3*time.Second, "EXECUTOR_UPGRADE")
	reqID2 := fmt.Sprint(upgFrame2["requestId"])
	_ = oldWS.WriteJSON(map[string]any{
		"type":           "EXECUTOR_UPGRADE_RESULT",
		"requestId":      reqID2,
		"status":         "UPGRADING",
		"phase":          "applying",
		"version":        "0.3.40",
		"currentVersion": "0.3.40",
	})
	time.Sleep(100 * time.Millisecond)
	_ = oldWS.Close()

	newWS, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("%s/ws/executor?executorId=%d&token=%s", wsBase, execID, execToken), nil)
	if err != nil {
		t.Fatalf("dial replacement executor ws: %v", err)
	}
	defer newWS.Close()
	_ = newWS.WriteJSON(map[string]any{
		"type":             "HEARTBEAT",
		"executorId":       execID,
		"version":          "0.3.48",
		"protocolFeatures": []string{"DEBUG_LOG_V1", "EXECUTOR_RESTART_V1", "EXECUTOR_UPDATE_V1"},
	})
	time.Sleep(150 * time.Millisecond)

	var st2 string
	_ = fx.deps.Store.DB.QueryRow(`SELECT status FROM executor_update_task WHERE request_id = ?`, reqID2).Scan(&st2)
	if st2 != "SUCCESS" {
		t.Fatalf("expected replacement process target-version heartbeat to complete upgrade as SUCCESS, got %q", st2)
	}
}

func TestMultiCliExecutorCreationLaunchCommandsAndModelCatalogs(t *testing.T) {
	fx := setupPhase4TestServer(t)

	cliCases := []struct {
		inputKind    string
		wantKind     string
		wantProvider string
		model        string
		reasoning    string
		wantNoTokAw  bool
	}{
		{"CLAUDE_CODE", "CLAUDE_CODE", "claude", "", "", true},
		{"CLAUDE_CLI", "CLAUDE_CODE", "claude", "claude-sonnet-4-5", "", true},
		{"CODEX_CLI", "CODEX_CLI", "codex", "gpt-5-codex", "high", true},
		{"CURSOR_CLI", "CURSOR_CLI", "cursor", "auto", "", true},
		{"GEMINI_CLI", "GEMINI_CLI", "gemini", "gemini-2.5-pro", "", true},
		{"OPENCODE_CLI", "OPENCODE_CLI", "opencode", "", "", true},
		{"CUSTOM_CLI", "CUSTOM_CLI", "custom", "my-org-agent-v1", "", true},
		{"QODER_CLI", "QODER_CLI", "qoder", "auto", "medium", false},
	}

	for i, tc := range cliCases {
		payload := map[string]any{
			"name":       fmt.Sprintf("multi-cli-%d", i+1),
			"clientKind": tc.inputKind,
			"memoryMode": "platform",
		}
		if tc.model != "" {
			payload["model"] = tc.model
		}
		if tc.reasoning != "" {
			payload["reasoningEffort"] = tc.reasoning
		}
		code, created := doPhase4JSON(t, "POST", fmt.Sprintf("%s/api/agents/%d/executors", fx.srv.URL, fx.coderID), fx.adminToken, payload)
		if code != 200 || created["success"] != true {
			t.Fatalf("create executor for %s failed: %d %+v", tc.inputKind, code, created)
		}
		ed := created["data"].(map[string]any)
		if ed["clientKind"] != tc.wantKind {
			t.Fatalf("expected canonical clientKind=%s for %s, got %v", tc.wantKind, tc.inputKind, ed["clientKind"])
		}
		execID := int64(ed["id"].(float64))

		// Build launch command & verify provider flag and Qoder-only --token-aware-enable isolation
		code, lc := doPhase4JSON(t, "POST", fmt.Sprintf("%s/api/executors/%d/launch-command", fx.srv.URL, execID), fx.adminToken, map[string]any{
			"os": "posix",
		})
		if code != 200 || lc["success"] != true {
			t.Fatalf("build launch command for %s failed: %d %+v", tc.inputKind, code, lc)
		}
		lcData := lc["data"].(map[string]any)
		if lcData["provider"] != tc.wantProvider {
			t.Fatalf("expected provider=%s for %s, got %v", tc.wantProvider, tc.inputKind, lcData["provider"])
		}
		cmd := fmt.Sprint(lcData["command"])
		if !strings.Contains(cmd, "--provider "+tc.wantProvider) {
			t.Fatalf("expected --provider %s in launch command %q", tc.wantProvider, cmd)
		}
		if tc.wantNoTokAw && strings.Contains(cmd, "--token-aware-enable") {
			t.Fatalf("non-Qoder CLI %s must NOT include --token-aware-enable: %q", tc.inputKind, cmd)
		}
		if !tc.wantNoTokAw && !strings.Contains(cmd, "--token-aware-enable") {
			t.Fatalf("Qoder CLI must preserve --token-aware-enable: %q", cmd)
		}
		if tc.model != "" && !strings.Contains(cmd, "--model "+tc.model) {
			t.Fatalf("expected --model %s in launch command %q", tc.model, cmd)
		}

		// Verify editable command save round-trip for non-Qoder CLIs (e.g. adding --debug or updating --max-tasks)
		edited := cmd + " --debug"
		code, saved := doPhase4JSON(t, "PUT", fmt.Sprintf("%s/api/executors/%d/launch-command", fx.srv.URL, execID), fx.adminToken, map[string]any{
			"version": 1,
			"command": edited,
		})
		if code != 200 || saved["success"] != true {
			t.Fatalf("save edited command for %s failed: %d %+v", tc.inputKind, code, saved)
		}

		// Verify model catalog endpoint supports this provider without invading Qoder live-catalog behavior
		code, cat := doPhase4JSON(t, "GET", fmt.Sprintf("%s/api/executor-model-catalogs/%s", fx.srv.URL, tc.wantProvider), fx.adminToken, nil)
		if code != 200 || cat["success"] != true {
			t.Fatalf("GET model catalog for provider %s failed: %d %+v", tc.wantProvider, code, cat)
		}
	}
}
