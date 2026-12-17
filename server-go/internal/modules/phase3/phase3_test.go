package phase3_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/modules/phase1"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/modules/phase3"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/crypto"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/db"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/jwt"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/kv"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/storage"
)

type phaseSpecFile struct {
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

func TestPhase3ManifestParity(t *testing.T) {
	specPath := filepath.Join("..", "..", "..", "..", "spec", "phases", "phase_3.json")
	raw, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatalf("read phase_3.json: %v", err)
	}
	var spec phaseSpecFile
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatalf("unmarshal phase_3.json: %v", err)
	}
	if len(spec.HTTPRoutes) != 78 {
		t.Fatalf("expected 78 routes in phase_3.json, got %d", len(spec.HTTPRoutes))
	}
	if len(spec.ScheduledJobs) != 3 {
		t.Fatalf("expected 3 scheduled jobs in phase_3.json, got %d", len(spec.ScheduledJobs))
	}

	// Register with nil Store/Storage to also guarantee `--export-manifest` safety.
	reg := registry.New()
	deps := &app.Deps{Config: app.DefaultConfig("http://127.0.0.1:7001")}
	phase3.Register(reg, deps)
	if deps.BuildTaskPackage == nil {
		t.Fatalf("expected Register to wire deps.BuildTaskPackage")
	}

	manifest := reg.ExportManifest()

	wantRoutes := make(map[string]string, len(spec.HTTPRoutes))
	for _, hr := range spec.HTTPRoutes {
		wantRoutes[hr.ID] = fmt.Sprintf("%d|%s|%s", hr.Phase, hr.Method, hr.Path)
	}
	gotRoutes := make(map[string]string, len(manifest.Routes))
	for _, mr := range manifest.Routes {
		if _, dup := gotRoutes[mr.LedgerID]; dup {
			t.Fatalf("duplicate registered route LedgerID: %s", mr.LedgerID)
		}
		gotRoutes[mr.LedgerID] = fmt.Sprintf("%d|%s|%s", mr.Phase, mr.Method, mr.Path)
	}

	var missingRoutes, extraRoutes, mismatchedRoutes []string
	for id, want := range wantRoutes {
		got, ok := gotRoutes[id]
		if !ok {
			missingRoutes = append(missingRoutes, id)
		} else if got != want {
			mismatchedRoutes = append(mismatchedRoutes, fmt.Sprintf("%s: got %s, want %s", id, got, want))
		}
	}
	for id := range gotRoutes {
		if _, ok := wantRoutes[id]; !ok {
			extraRoutes = append(extraRoutes, id)
		}
	}
	sort.Strings(missingRoutes)
	sort.Strings(extraRoutes)
	sort.Strings(mismatchedRoutes)
	if len(missingRoutes) > 0 || len(extraRoutes) > 0 || len(mismatchedRoutes) > 0 {
		t.Fatalf("route parity mismatch:\nmissing (%d): %v\nextra (%d): %v\nmismatched (%d): %v",
			len(missingRoutes), missingRoutes, len(extraRoutes), extraRoutes, len(mismatchedRoutes), mismatchedRoutes)
	}

	wantJobs := make(map[string]int, len(spec.ScheduledJobs))
	for _, j := range spec.ScheduledJobs {
		wantJobs[j.ID] = j.Phase
	}
	gotJobs := make(map[string]int, len(manifest.ScheduledJobs))
	for _, j := range manifest.ScheduledJobs {
		gotJobs[j.LedgerID] = j.Phase
	}
	if len(gotJobs) != len(wantJobs) {
		t.Fatalf("job count mismatch: got %v, want %v", gotJobs, wantJobs)
	}
	for id, ph := range wantJobs {
		if gotPh, ok := gotJobs[id]; !ok || gotPh != ph {
			t.Fatalf("job parity mismatch for %s: got (%d, %v), want %d", id, gotPh, ok, ph)
		}
	}
}

type dynamicS3Delegator struct {
	inner atomic.Value // *storage.LocalSigV4Storage
}

func (d *dynamicS3Delegator) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	st, _ := d.inner.Load().(*storage.LocalSigV4Storage)
	if st == nil {
		http.Error(w, "storage not ready", http.StatusServiceUnavailable)
		return
	}
	st.ServeHTTP(w, r)
}

func setupPhase3IntegrationServer(t *testing.T) (*httptest.Server, *app.Deps) {
	t.Helper()
	tmpDir := t.TempDir()
	store, err := db.OpenSQLite("file:" + filepath.ToSlash(filepath.Join(tmpDir, "phase3.db")))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.MigrateAndSeed(context.Background()); err != nil {
		t.Fatalf("migrate sqlite: %v", err)
	}

	mk, _ := crypto.GenerateMasterKeyBase64()
	sc, _ := crypto.NewSecretCrypto(mk)
	js, _ := jwt.NewService("phase3-integration-jwt-secret-32bytes-min!", 7200, 31536000)

	s3Del := &dynamicS3Delegator{}
	reg := registry.New()
	reg.MountPrefix("/s3/", s3Del)

	deps := &app.Deps{
		Config: app.DefaultConfig("http://127.0.0.1:7001"),
		Store:  store,
		KV:     kv.NewMemoryStore(),
		Crypto: sc,
		JWT:    js,
	}
	phase1.Register(reg, deps)
	phase3.Register(reg, deps)

	srv := httptest.NewServer(reg.Handler())
	t.Cleanup(srv.Close)

	st, err := storage.NewLocalSigV4Storage(filepath.Join(tmpDir, "s3"), srv.URL, "aw-local-ak", "aw-local-sk")
	if err != nil {
		t.Fatalf("init local sigv4 storage: %v", err)
	}
	s3Del.inner.Store(st)
	deps.Storage = st
	deps.Config.PublicBaseURL = srv.URL

	return srv, deps
}

func doJSONReq(t *testing.T, method, url, token string, body any) (int, map[string]any, http.Header) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		if strings.HasPrefix(token, "Bearer ") {
			req.Header.Set("Authorization", token)
		} else {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, url, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var parsed map[string]any
	_ = json.Unmarshal(raw, &parsed)
	return resp.StatusCode, parsed, resp.Header
}

func doMultipartUpload(t *testing.T, url, bearerToken, fieldName string, files map[string][]byte, extraFields map[string]string) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range extraFields {
		_ = mw.WriteField(k, v)
	}
	for fname, data := range files {
		fw, err := mw.CreateFormFile(fieldName, fname)
		if err != nil {
			t.Fatalf("create form file: %v", err)
		}
		_, _ = fw.Write(data)
	}
	_ = mw.Close()

	req, err := http.NewRequest("POST", url, &buf)
	if err != nil {
		t.Fatalf("new multipart request: %v", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if bearerToken != "" {
		if strings.HasPrefix(bearerToken, "Bearer ") {
			req.Header.Set("Authorization", bearerToken)
		} else {
			req.Header.Set("Authorization", "Bearer "+bearerToken)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do multipart %s: %v", url, err)
	}
	defer resp.Body.Close()
	var parsed map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&parsed)
	return resp.StatusCode, parsed
}

func makeInMemoryZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestPhase3EndToEndIntegration(t *testing.T) {
	srv, deps := setupPhase3IntegrationServer(t)
	ctx := context.Background()

	// 1. Register & login user alice (first user becomes platform admin)
	code, regResp, _ := doJSONReq(t, "POST", srv.URL+"/api/auth/register", "", map[string]any{
		"username": "alice",
		"password": "password123",
		"email":    "alice@example.com",
		"nickname": "Alice",
	})
	if code != 200 || regResp["success"] != true {
		t.Fatalf("register alice failed: %d %+v", code, regResp)
	}
	code, loginResp, _ := doJSONReq(t, "POST", srv.URL+"/api/auth/login", "", map[string]any{
		"username": "alice",
		"password": "password123",
	})
	if code != 200 || loginResp["success"] != true {
		t.Fatalf("login alice failed: %d %+v", code, loginResp)
	}
	loginData := loginResp["data"].(map[string]any)
	token := loginData["accessToken"].(string)
	aliceID := int64(loginData["user"].(map[string]any)["id"].(float64))

	// 2. Seed Workspace (`org`, `workspace_role`, `org_member`) and bind `user.current_workspace_id`
	orgRes, err := deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO org (name, description, owner_id, status, creator_id, modifier_id, is_deleted, version)
		 VALUES ('Phase3 Workspace', 'Integration workspace', ?, 0, ?, ?, 0, 0)`,
		aliceID, aliceID, aliceID,
	)
	if err != nil {
		t.Fatalf("insert org: %v", err)
	}
	wsID, _ := orgRes.LastInsertId()

	roleRes, err := deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO workspace_role (tenant_id, code, name, active_name_key, access_level, version, is_deleted)
		 VALUES (?, 'ADMIN', '管理员', 'admin', 'ADMIN', 0, 0)`,
		wsID,
	)
	if err != nil {
		t.Fatalf("insert workspace_role: %v", err)
	}
	roleID, _ := roleRes.LastInsertId()

	if _, err := deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO org_member (tenant_id, user_id, status, access_level, role_id, is_deleted)
		 VALUES (?, ?, 0, 'ADMIN', ?, 0)`,
		wsID, aliceID, roleID,
	); err != nil {
		t.Fatalf("insert org_member: %v", err)
	}
	token, err = deps.JWT.SignAccess(jwt.TokenPayload{
		UserID:             aliceID,
		CurrentWorkspaceID: &wsID,
	})
	if err != nil {
		t.Fatalf("sign workspace access token: %v", err)
	}

	// 3. Seed Repo, SDLC + Step, Skills (MCP + SKILLS + HOOK), Memory, Online Agent + AgentVersion, Squad, Executor
	repoRes, err := deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO repo (tenant_id, name, url, default_branch, description, scan_status, is_deleted, version)
		 VALUES (?, 'autowonder-web', 'https://example.com/autowonder-web.git', 'main', 'Frontend app', 'CONCLUDED', 0, 0)`,
		wsID,
	)
	if err != nil {
		t.Fatalf("insert repo: %v", err)
	}
	repoID, _ := repoRes.LastInsertId()

	sdlcRes, err := deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO sdlc (tenant_id, name, description, work_type, status, is_default, stage_timing_enabled, is_deleted, version)
		 VALUES (?, 'Standard Delivery', 'Default SDLC', 'REQ', 'ENABLED', 1, 1, 0, 0)`,
		wsID,
	)
	if err != nil {
		t.Fatalf("insert sdlc: %v", err)
	}
	sdlcID, _ := sdlcRes.LastInsertId()

	stepRes, err := deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO sdlc_step (tenant_id, sdlc_id, step_order, name, kind, instruction_md, required, is_deleted)
		 VALUES (?, ?, 10, 'Implementation', 'implementation', 'Implement and verify tests', 1, 0)`,
		wsID, sdlcID,
	)
	if err != nil {
		t.Fatalf("insert sdlc_step: %v", err)
	}
	stepID, _ := stepRes.LastInsertId()
	_, _ = deps.Store.Conn(ctx).ExecContext(ctx, `UPDATE sdlc SET entry_step_id = ? WHERE id = ?`, stepID, sdlcID)

	agentRes, err := deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO agent (tenant_id, name, status, kind, latest_version_no, is_deleted, version)
		 VALUES (?, 'DevBot', 'ONLINE', 'STANDARD', 1, 0, 0)`,
		wsID,
	)
	if err != nil {
		t.Fatalf("insert agent: %v", err)
	}
	agentID, _ := agentRes.LastInsertId()

	verRes, err := deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO agent_version (tenant_id, agent_id, version_no, status, role_name, role_code, business_background, responsibilities, sdlc_id, is_deleted, version)
		 VALUES (?, ?, 1, 'APPROVED', 'Senior Engineer', 'DEV_ENGINEER', 'Core platform engineer', 'Deliver clean Go services', ?, 0, 0)`,
		wsID, agentID, sdlcID,
	)
	if err != nil {
		t.Fatalf("insert agent_version: %v", err)
	}
	agentVerID, _ := verRes.LastInsertId()
	_, _ = deps.Store.Conn(ctx).ExecContext(ctx, `UPDATE agent SET online_version_id = ?, editing_version_id = ? WHERE id = ?`, agentVerID, agentVerID, agentID)

	_, _ = deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO agent_repo_perm (tenant_id, agent_version_id, repo_id, perm_level) VALUES (?, ?, ?, 'WRITE')`,
		wsID, agentVerID, repoID,
	)

	// Upload a valid hook zip to storage and register SKILLS, MCP, and HOOK skills
	hookZip := makeInMemoryZip(t, map[string][]byte{
		"hook.yaml": []byte("name: audit-hook\ntrigger: beforeTool\ncommand: ./run.sh\n"),
		"run.sh":    []byte("#!/bin/sh\nexit 0\n"),
	})
	hookStored, err := deps.Storage.Put(deps.Config.SkillBucket, fmt.Sprintf("t/%d/hooks/audit-hook.zip", wsID), hookZip)
	if err != nil {
		t.Fatalf("store hook zip: %v", err)
	}
	sk1Res, _ := deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO skill (tenant_id, type, name, description, source_type, is_deleted, version)
		 VALUES (?, 'SKILLS', 'code-review', 'Review Go code carefully', 'INSTALL_SPEC', 0, 0)`,
		wsID,
	)
	sk1ID, _ := sk1Res.LastInsertId()
	sk2Res, _ := deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO skill (tenant_id, type, name, install_spec, description, source_type, is_deleted, version)
		 VALUES (?, 'MCP', 'docs-search', '{"type":"http","url":"https://mcp.example.com"}', 'Docs MCP', 'INSTALL_SPEC', 0, 0)`,
		wsID,
	)
	sk2ID, _ := sk2Res.LastInsertId()
	sk3Res, _ := deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO skill (tenant_id, type, name, description, source_type, package_oss_ref, is_deleted, version)
		 VALUES (?, 'HOOK', 'audit-hook', 'Audit tool invocations', 'OSS_ZIP', ?, 0, 0)`,
		wsID, hookStored.OssRef,
	)
	sk3ID, _ := sk3Res.LastInsertId()
	for _, sid := range []int64{sk1ID, sk2ID, sk3ID} {
		_, _ = deps.Store.Conn(ctx).ExecContext(ctx, `INSERT INTO agent_skill (tenant_id, agent_version_id, skill_id) VALUES (?, ?, ?)`, wsID, agentVerID, sid)
	}

	memRes, _ := deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO memory (tenant_id, scope, owner_ref, type, title, content_md, status, source, is_deleted, version)
		 VALUES (?, 'AGENT', ?, '工程规则', 'Go Error Handling', 'Always wrap and check errors.', 'ADOPTED', 'MANUAL', 0, 0)`,
		wsID, agentID,
	)
	memID, _ := memRes.LastInsertId()
	_, _ = deps.Store.Conn(ctx).ExecContext(ctx, `INSERT INTO agent_memory_ref (tenant_id, agent_version_id, memory_id, source) VALUES (?, ?, ?, 'DIRECT')`, wsID, agentVerID, memID)

	sqRes, _ := deps.Store.Conn(ctx).ExecContext(ctx, `INSERT INTO squad (tenant_id, name, owner_id, status, is_deleted, version) VALUES (?, 'Core Squad', ?, 0, 0, 0)`, wsID, aliceID)
	squadID, _ := sqRes.LastInsertId()
	_, _ = deps.Store.Conn(ctx).ExecContext(ctx, `INSERT INTO squad_member (tenant_id, squad_id, agent_id) VALUES (?, ?, ?)`, wsID, squadID, agentID)

	execToken := "exec_secret_token_phase3"
	execTokenRef := "b64:" + base64.StdEncoding.EncodeToString([]byte(execToken))
	execRes, err := deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO executor (tenant_id, name, agent_id, token_ref, status, is_deleted)
		 VALUES (?, 'local-exec-1', ?, ?, 'ONLINE', 0)`,
		wsID, agentID, execTokenRef,
	)
	if err != nil {
		t.Fatalf("insert executor: %v", err)
	}
	executorID, _ := execRes.LastInsertId()

	// =========================================================================
	// A. WORKITEM LIFECYCLE + DUPLICATE CHECK + ON_WORKITEM_ASSIGNED HOOK
	// =========================================================================

	var assignedHookCalled atomic.Int32
	var assignedWorkitemID, assignedAgentID atomic.Int64
	deps.OnWorkitemAssigned = func(ctx context.Context, tID, wID, aID int64, sID *int64, srcType string) (int64, error) {
		assignedHookCalled.Add(1)
		assignedWorkitemID.Store(wID)
		assignedAgentID.Store(aID)
		return 0, nil
	}

	// Create Workitem 1 (auto-seeds default status_template & INIT status_node)
	code, createResp, _ := doJSONReq(t, "POST", srv.URL+"/api/workitems", token, map[string]any{
		"workType":  "REQ",
		"title":     "Build Phase 3 Workitem Engine",
		"contentMd": "Implement full Phase 3 workitems, PRD, artifacts, and task packaging.",
		"priority":  1,
	})
	if code != 200 || createResp["success"] != true {
		t.Fatalf("create workitem failed: %d %+v", code, createResp)
	}
	wiData := createResp["data"].(map[string]any)
	wiID := int64(wiData["id"].(float64))
	tplID := int64(wiData["templateId"].(float64))
	if wiID <= 0 || tplID <= 0 || wiData["statusCategory"] != "NEW" {
		t.Fatalf("unexpected created workitem VO: %+v", wiData)
	}

	// Duplicate precheck finds exact title match
	code, dupResp, _ := doJSONReq(t, "POST", srv.URL+"/api/workitems/duplicate-checks", token, map[string]any{
		"title": "  build   phase 3 workitem engine ",
	})
	if code != 200 || dupResp["success"] != true {
		t.Fatalf("duplicate precheck failed: %d %+v", code, dupResp)
	}
	dupData := dupResp["data"].(map[string]any)
	if int64(dupData["exactTotal"].(float64)) != 1 {
		t.Fatalf("expected 1 exact duplicate match, got %+v", dupData)
	}

	// Update tags & list tag-options
	code, tagResp, _ := doJSONReq(t, "PUT", fmt.Sprintf("%s/api/workitems/%d/tags", srv.URL, wiID), token, map[string]any{
		"tags": []string{"phase3", "go-backend"},
	})
	if code != 200 || tagResp["success"] != true {
		t.Fatalf("update tags failed: %d %+v", code, tagResp)
	}
	code, tagOptsResp, _ := doJSONReq(t, "GET", srv.URL+"/api/workitems/tag-options", token, nil)
	if code != 200 || len(tagOptsResp["data"].([]any)) != 2 {
		t.Fatalf("list tag options failed: %d %+v", code, tagOptsResp)
	}

	// Watch -> Watchers -> Unwatch
	code, watchResp, _ := doJSONReq(t, "POST", fmt.Sprintf("%s/api/workitems/%d/watch", srv.URL, wiID), token, nil)
	if code != 200 || watchResp["data"].(map[string]any)["watched"] != true {
		t.Fatalf("watch failed: %d %+v", code, watchResp)
	}
	code, watchersResp, _ := doJSONReq(t, "GET", fmt.Sprintf("%s/api/workitems/%d/watchers", srv.URL, wiID), token, nil)
	if code != 200 || len(watchersResp["data"].([]any)) != 1 {
		t.Fatalf("watchers failed: %d %+v", code, watchersResp)
	}
	code, unwatchResp, _ := doJSONReq(t, "DELETE", fmt.Sprintf("%s/api/workitems/%d/watch", srv.URL, wiID), token, nil)
	if code != 200 || unwatchResp["data"].(map[string]any)["watched"] != false {
		t.Fatalf("unwatch failed: %d %+v", code, unwatchResp)
	}

	// Add comment & list comments
	code, cmtResp, _ := doJSONReq(t, "POST", fmt.Sprintf("%s/api/workitems/%d/comments", srv.URL, wiID), token, map[string]any{
		"contentMd": "Initial review comment from @Alice",
	})
	if code != 200 || cmtResp["success"] != true {
		t.Fatalf("add comment failed: %d %+v", code, cmtResp)
	}
	code, listCmtResp, _ := doJSONReq(t, "GET", fmt.Sprintf("%s/api/workitems/%d/comments", srv.URL, wiID), token, nil)
	if code != 200 || len(listCmtResp["data"].([]any)) != 1 {
		t.Fatalf("list comments failed: %d %+v", code, listCmtResp)
	}

	// Status transition to IN_PROGRESS node
	var inProgNodeID int64
	if err := deps.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM status_node WHERE template_id = ? AND category = 'IN_PROGRESS' LIMIT 1`,
		tplID,
	).Scan(&inProgNodeID); err != nil {
		t.Fatalf("find IN_PROGRESS status_node: %v", err)
	}
	code, transResp, _ := doJSONReq(t, "POST", fmt.Sprintf("%s/api/workitems/%d/transition", srv.URL, wiID), token, map[string]any{
		"toNodeId": inProgNodeID,
		"reason":   "Starting implementation",
	})
	if code != 200 || transResp["success"] != true {
		t.Fatalf("transition failed: %d %+v", code, transResp)
	}
	if transResp["data"].(map[string]any)["statusCategory"] != "IN_PROGRESS" {
		t.Fatalf("expected statusCategory=IN_PROGRESS after transition, got %+v", transResp["data"])
	}

	// Assign to AGENT -> verifies db.AfterCommit triggers d.OnWorkitemAssigned
	code, assignResp, _ := doJSONReq(t, "PUT", fmt.Sprintf("%s/api/workitems/%d/assignee", srv.URL, wiID), token, map[string]any{
		"assigneeType": "AGENT",
		"assigneeRef":  agentID,
		"sdlcId":       sdlcID,
	})
	if code != 200 || assignResp["success"] != true {
		t.Fatalf("assign to agent failed: %d %+v", code, assignResp)
	}
	if assignedHookCalled.Load() != 1 || assignedWorkitemID.Load() != wiID || assignedAgentID.Load() != agentID {
		t.Fatalf("expected OnWorkitemAssigned hook to fire once for (%d, %d), got count=%d wid=%d aid=%d",
			wiID, agentID, assignedHookCalled.Load(), assignedWorkitemID.Load(), assignedAgentID.Load())
	}

	// Timeline, Unified Timeline, and Timeline Window with X-Timeline-Has-More header
	code, tlResp, _ := doJSONReq(t, "GET", fmt.Sprintf("%s/api/workitems/%d/timeline", srv.URL, wiID), token, nil)
	if code != 200 || len(tlResp["data"].([]any)) < 3 {
		t.Fatalf("timeline failed: %d %+v", code, tlResp)
	}
	code, winResp, winHdr := doJSONReq(t, "GET", fmt.Sprintf("%s/api/workitems/%d/unified-timeline/window?limit=1", srv.URL, wiID), token, nil)
	if code != 200 || len(winResp["data"].([]any)) != 1 || winHdr.Get("X-Timeline-Has-More") != "true" {
		t.Fatalf("timeline window failed: code=%d hasMore=%q data=%+v", code, winHdr.Get("X-Timeline-Has-More"), winResp)
	}

	// Paginated list
	code, listResp, _ := doJSONReq(t, "GET", srv.URL+"/api/workitems?pageNum=1&pageSize=10", token, nil)
	if code != 200 || int64(listResp["data"].(map[string]any)["total"].(float64)) != 1 {
		t.Fatalf("paginated workitem list failed: %d %+v", code, listResp)
	}

	// Recycle & Restore lifecycle on a second workitem
	_, create2Resp, _ := doJSONReq(t, "POST", srv.URL+"/api/workitems", token, map[string]any{
		"workType": "TASK",
		"title":    "Temporary Task To Recycle",
	})
	wi2ID := int64(create2Resp["data"].(map[string]any)["id"].(float64))
	code, delResp, _ := doJSONReq(t, "DELETE", fmt.Sprintf("%s/api/workitems/%d", srv.URL, wi2ID), token, nil)
	if code != 200 || delResp["success"] != true {
		t.Fatalf("soft delete failed: %d %+v", code, delResp)
	}
	code, recListResp, _ := doJSONReq(t, "GET", srv.URL+"/api/workitems/recycled", token, nil)
	if code != 200 || int64(recListResp["data"].(map[string]any)["total"].(float64)) != 1 {
		t.Fatalf("list recycled failed: %d %+v", code, recListResp)
	}
	code, restResp, _ := doJSONReq(t, "POST", fmt.Sprintf("%s/api/workitems/%d/restore", srv.URL, wi2ID), token, nil)
	if code != 200 || restResp["success"] != true {
		t.Fatalf("restore workitem failed: %d %+v", code, restResp)
	}

	// =========================================================================
	// B. CLARIFICATION PUT / GET
	// =========================================================================

	code, clarGet0, _ := doJSONReq(t, "GET", fmt.Sprintf("%s/api/workitems/%d/clarification", srv.URL, wiID), token, nil)
	if code != 200 || int(clarGet0["data"].(map[string]any)["version"].(float64)) != 0 || clarGet0["data"].(map[string]any)["contentMd"] != nil {
		t.Fatalf("initial clarification GET unexpected: %d %+v", code, clarGet0)
	}
	code, clarPut1, _ := doJSONReq(t, "PUT", fmt.Sprintf("%s/api/workitems/%d/clarification", srv.URL, wiID), token, map[string]any{
		"contentMd": "## Clarified Scope\n- Must verify SigV4 presigned URLs.",
	})
	if code != 200 || clarPut1["success"] != true {
		t.Fatalf("clarification first PUT failed: %d %+v", code, clarPut1)
	}
	code, clarPut2, _ := doJSONReq(t, "PUT", fmt.Sprintf("%s/api/workitems/%d/clarification", srv.URL, wiID), token, map[string]any{
		"contentMd": "## Clarified Scope v2\n- Must verify SigV4 presigned URLs and Ed25519 signatures.",
	})
	if code != 200 || int(clarPut2["data"].(map[string]any)["version"].(float64)) != 1 {
		t.Fatalf("clarification second PUT expected version=1: %d %+v", code, clarPut2)
	}

	// =========================================================================
	// C. PRD DESIGN TARGET, DRAFT SAVE, HTML RENDER, REVIEW & CONFIRM
	// =========================================================================

	code, prdSum0, _ := doJSONReq(t, "GET", fmt.Sprintf("%s/api/workitems/%d/prd/summary", srv.URL, wiID), token, nil)
	if code != 200 || prdSum0["data"] != nil {
		t.Fatalf("expected null PRD summary before opening workbench, got %d %+v", code, prdSum0)
	}
	code, prdTargetResp, _ := doJSONReq(t, "PUT", fmt.Sprintf("%s/api/workitems/%d/prd/target", srv.URL, wiID), token, map[string]any{
		"repoId":       repoID,
		"appRoot":      "apps/console",
		"projectNotes": "React + TypeScript console",
	})
	if code != 200 || prdTargetResp["success"] != true {
		t.Fatalf("PRD selectTarget failed: %d %+v", code, prdTargetResp)
	}

	prdPayload, _ := json.Marshal(map[string]any{
		"title":      "Phase 3 Console PRD",
		"language":   "zh-CN",
		"background": "Unified delivery pipeline",
		"goals":      "Zero-regression parity",
		"pages": []map[string]any{
			{
				"pageKey":  "workitem-detail",
				"name":     "Workitem Detail",
				"route":    "/workitems/:id",
				"mockHtml": "<div>Prototype View</div>",
			},
		},
		"requirements": []map[string]any{
			{
				"key":                "REQ-001",
				"title":              "Signed Task Package",
				"priority":           "P0",
				"acceptanceCriteria": []string{"Ed25519 signature verifies against archive SHA-256"},
			},
		},
	})
	code, prdVerResp, _ := doJSONReq(t, "POST", fmt.Sprintf("%s/api/workitems/%d/prd/versions", srv.URL, wiID), token, map[string]any{
		"designJson":    string(prdPayload),
		"changeSummary": "Initial PRD draft",
	})
	if code != 200 || prdVerResp["success"] != true {
		t.Fatalf("PRD saveDraft failed: %d %+v", code, prdVerResp)
	}
	prdVerData := prdVerResp["data"].(map[string]any)
	prdVerID := int64(prdVerData["id"].(float64))
	prdDigest := prdVerData["designSha256"].(string)

	// Fetch rendered PRD HTML with sandbox CSP
	htmlResp, err := func() (*http.Response, error) {
		req, _ := http.NewRequest("GET", fmt.Sprintf("%s/api/workitems/%d/prd/versions/%d/html", srv.URL, wiID, prdVerID), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		return http.DefaultClient.Do(req)
	}()
	if err != nil {
		t.Fatalf("GET PRD html failed: %v", err)
	}
	htmlBody, _ := io.ReadAll(htmlResp.Body)
	_ = htmlResp.Body.Close()
	if htmlResp.StatusCode != 200 || !strings.Contains(htmlResp.Header.Get("Content-Security-Policy"), "sandbox") || !strings.Contains(string(htmlBody), "REQ-001") {
		t.Fatalf("unexpected PRD HTML response: status=%d csp=%q body=%s", htmlResp.StatusCode, htmlResp.Header.Get("Content-Security-Policy"), string(htmlBody))
	}

	// Submit for review & Confirm with PRD_DRIVEN delivery mode
	code, revPrdResp, _ := doJSONReq(t, "POST", fmt.Sprintf("%s/api/workitems/%d/prd/versions/%d/review", srv.URL, wiID, prdVerID), token, nil)
	if code != 200 || revPrdResp["data"].(map[string]any)["status"] != "PENDING_REVIEW" {
		t.Fatalf("PRD submitForReview failed: %d %+v", code, revPrdResp)
	}
	code, confPrdResp, _ := doJSONReq(t, "POST", fmt.Sprintf("%s/api/workitems/%d/prd/confirm", srv.URL, wiID), token, map[string]any{
		"versionId":      prdVerID,
		"expectedDigest": prdDigest,
		"deliveryMode":   "PRD_DRIVEN",
	})
	if code != 200 || confPrdResp["data"].(map[string]any)["status"] != "CONFIRMED" {
		t.Fatalf("PRD confirm failed: %d %+v", code, confPrdResp)
	}

	// =========================================================================
	// D. REQUIREMENT DOC UPLOAD -> PRESIGNED DOWNLOAD (403 UNSIGNED) -> PREVIEW -> CLI
	// =========================================================================

	reqDocBytes := []byte("# Architecture Requirement\n\nAll object downloads use presigned SigV4 URLs.\n")
	code, upResp := doMultipartUpload(
		t,
		fmt.Sprintf("%s/api/workitems/%d/requirement-documents", srv.URL, wiID),
		token,
		"files",
		map[string][]byte{"spec.md": reqDocBytes},
		nil,
	)
	if code != 200 || upResp["success"] != true {
		t.Fatalf("upload requirement document failed: %d %+v", code, upResp)
	}
	uploadedDocs := upResp["data"].([]any)
	if len(uploadedDocs) != 1 {
		t.Fatalf("expected 1 uploaded doc, got %+v", uploadedDocs)
	}
	reqArtID := int64(uploadedDocs[0].(map[string]any)["id"].(float64))

	// Duplicate filename must return 409 Conflict
	dupCode, dupUpResp := doMultipartUpload(
		t,
		fmt.Sprintf("%s/api/workitems/%d/requirement-documents", srv.URL, wiID),
		token,
		"files",
		map[string][]byte{"spec.md": reqDocBytes},
		nil,
	)
	if dupCode != 409 || dupUpResp["code"] != "10409" {
		t.Fatalf("expected 409/10409 on duplicate requirement doc, got %d %+v", dupCode, dupUpResp)
	}

	// Presigned download URL works; unsigned S3 URL returns 403!
	code, dlResp, _ := doJSONReq(t, "GET", fmt.Sprintf("%s/api/artifacts/%d/download", srv.URL, reqArtID), token, nil)
	if code != 200 || dlResp["success"] != true {
		t.Fatalf("get presigned download URL failed: %d %+v", code, dlResp)
	}
	presignedURL := dlResp["data"].(string)
	s3GetResp, err := http.Get(presignedURL)
	if err != nil {
		t.Fatalf("GET presigned URL failed: %v", err)
	}
	s3Downloaded, _ := io.ReadAll(s3GetResp.Body)
	_ = s3GetResp.Body.Close()
	if s3GetResp.StatusCode != 200 || !bytes.Equal(s3Downloaded, reqDocBytes) {
		t.Fatalf("presigned download content mismatch: status=%d got=%q", s3GetResp.StatusCode, string(s3Downloaded))
	}

	unsignedURL := strings.Split(presignedURL, "?")[0]
	unsignedResp, err := http.Get(unsignedURL)
	if err != nil {
		t.Fatalf("GET unsigned URL failed: %v", err)
	}
	_ = unsignedResp.Body.Close()
	if unsignedResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected HTTP 403 on unsigned S3 URL %s, got %d", unsignedURL, unsignedResp.StatusCode)
	}

	// Preview endpoint returns raw bytes with X-Content-Type-Options: nosniff
	prevReq, _ := http.NewRequest("GET", fmt.Sprintf("%s/api/artifacts/%d/preview", srv.URL, reqArtID), nil)
	prevReq.Header.Set("Authorization", "Bearer "+token)
	prevResp, err := http.DefaultClient.Do(prevReq)
	if err != nil {
		t.Fatalf("preview request failed: %v", err)
	}
	prevBytes, _ := io.ReadAll(prevResp.Body)
	_ = prevResp.Body.Close()
	if prevResp.StatusCode != 200 || prevResp.Header.Get("X-Content-Type-Options") != "nosniff" || !bytes.Equal(prevBytes, reqDocBytes) {
		t.Fatalf("preview response mismatch: status=%d bytes=%q", prevResp.StatusCode, string(prevBytes))
	}

	// CLI Upload & Download Tokens (`awupload_*` & `awdownload_*`)
	cliUpTok, be := phase3.MintWorkitemCliUploadToken(ctx, deps, aliceID, wiID)
	if be != nil || !strings.HasPrefix(cliUpTok.Token, phase3.CliUploadTokenPrefix) {
		t.Fatalf("mint CLI upload token failed: %v %+v", be, cliUpTok)
	}
	cliNotesBytes := []byte("CLI uploaded note content\n")
	cliUpCode, cliUpResp := doMultipartUpload(
		t,
		fmt.Sprintf("%s/api/cli/workitems/%d/requirement-documents", srv.URL, wiID),
		cliUpTok.Token,
		"files",
		map[string][]byte{"cli-notes.txt": cliNotesBytes},
		nil,
	)
	if cliUpCode != 200 || cliUpResp["success"] != true {
		t.Fatalf("CLI upload failed: %d %+v", cliUpCode, cliUpResp)
	}
	cliNotesID := int64(cliUpResp["data"].([]any)[0].(map[string]any)["id"].(float64))

	cliDlTok, be := phase3.MintWorkitemCliDownloadToken(ctx, deps, aliceID, wiID)
	if be != nil || !strings.HasPrefix(cliDlTok.Token, phase3.CliDownloadTokenPrefix) {
		t.Fatalf("mint CLI download token failed: %v %+v", be, cliDlTok)
	}
	cliIdxCode, cliIdxResp, _ := doJSONReq(t, "GET", fmt.Sprintf("%s/api/cli/workitems/%d/requirement-documents/index", srv.URL, wiID), cliDlTok.Token, nil)
	if cliIdxCode != 200 || len(cliIdxResp["data"].([]any)) != 2 {
		t.Fatalf("CLI download index failed: %d %+v", cliIdxCode, cliIdxResp)
	}
	cliContentReq, _ := http.NewRequest("GET", fmt.Sprintf("%s/api/cli/workitems/%d/requirement-documents/%d/content", srv.URL, wiID, cliNotesID), nil)
	cliContentReq.Header.Set("Authorization", "Bearer "+cliDlTok.Token)
	cliContentResp, err := http.DefaultClient.Do(cliContentReq)
	if err != nil {
		t.Fatalf("CLI download content failed: %v", err)
	}
	cliDownloaded, _ := io.ReadAll(cliContentResp.Body)
	_ = cliContentResp.Body.Close()
	if cliContentResp.StatusCode != 200 || !bytes.Equal(cliDownloaded, cliNotesBytes) {
		t.Fatalf("CLI downloaded bytes mismatch: status=%d got=%q", cliContentResp.StatusCode, string(cliDownloaded))
	}

	// =========================================================================
	// E. DISPATCH + TASKDATA OPTIMISTIC LOCK 409 + DAEMON UPLOAD + SHARE
	// =========================================================================

	dispRes, err := deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO dispatch (tenant_id, source_type, workitem_id, sdlc_step_id, agent_id, agent_version_id, executor_id, attempt, status, idempotency_key, is_deleted, version)
		 VALUES (?, 'WORKITEM', ?, ?, ?, ?, ?, 1, 'RUNNING', 'disp-p3-key-1', 0, 0)`,
		wsID, wiID, stepID, agentID, agentVerID, executorID,
	)
	if err != nil {
		t.Fatalf("insert dispatch: %v", err)
	}
	dispatchID, _ := dispRes.LastInsertId()

	// TaskData PUT v0 -> version 1
	tdURL := fmt.Sprintf("%s/api/daemon/dispatches/%d/task-data?token=%s", srv.URL, dispatchID, execToken)
	code, tdPut1, _ := doJSONReq(t, "PUT", tdURL, "", map[string]any{
		"namespace":       "ci.pipeline",
		"key":             "build/state",
		"expectedVersion": 0,
		"value":           map[string]any{"stage": "compile", "green": true},
	})
	if code != 200 || int(tdPut1["version"].(float64)) != 1 {
		t.Fatalf("TaskData initial PUT failed: %d %+v", code, tdPut1)
	}

	// TaskData GET single key
	code, tdGet, _ := doJSONReq(t, "GET", tdURL+"&namespace=ci.pipeline&key=build/state", "", nil)
	if code != 200 || int(tdGet["version"].(float64)) != 1 {
		t.Fatalf("TaskData GET failed: %d %+v", code, tdGet)
	}

	// TaskData PUT with stale expectedVersion=0 and different payload -> MUST return HTTP 409!
	code, tdConflict, _ := doJSONReq(t, "PUT", tdURL, "", map[string]any{
		"namespace":       "ci.pipeline",
		"key":             "build/state",
		"expectedVersion": 0,
		"value":           map[string]any{"stage": "deploy", "green": false},
	})
	if code != http.StatusConflict || int(tdConflict["currentVersion"].(float64)) != 1 {
		t.Fatalf("expected HTTP 409 conflict with currentVersion=1, got %d %+v", code, tdConflict)
	}

	// TaskData PUT with expectedVersion=1 -> version 2
	code, tdPut2, _ := doJSONReq(t, "PUT", tdURL, "", map[string]any{
		"namespace":       "ci.pipeline",
		"key":             "build/state",
		"expectedVersion": 1,
		"value":           map[string]any{"stage": "deploy", "green": true},
	})
	if code != 200 || int(tdPut2["version"].(float64)) != 2 {
		t.Fatalf("TaskData second PUT failed: %d %+v", code, tdPut2)
	}

	// Daemon artifact upload + External Share verification (bypassing session auth via awshare_ token)
	daemonArtBytes := []byte("# Delivery Report\nAll checks passed.\n")
	dArtCode, dArtResp := doMultipartUpload(
		t,
		fmt.Sprintf("%s/api/daemon/dispatches/%d/artifacts?token=%s", srv.URL, dispatchID, execToken),
		"",
		"files",
		map[string][]byte{"report.md": daemonArtBytes},
		map[string]string{"filesMetadata": `[{"path":"deliverables/report.md"}]`},
	)
	if dArtCode != 200 {
		t.Fatalf("daemon artifact upload failed: %d %+v", dArtCode, dArtResp)
	}
	code, listArtResp, _ := doJSONReq(t, "GET", fmt.Sprintf("%s/api/workitems/%d/artifacts", srv.URL, wiID), token, nil)
	if code != 200 || len(listArtResp["data"].([]any)) != 1 {
		t.Fatalf("list workitem artifacts failed: %d %+v", code, listArtResp)
	}
	daemonArtID := int64(listArtResp["data"].([]any)[0].(map[string]any)["id"].(float64))
	shareURL, err := phase3.ExposeWorkitemArtifact(ctx, deps, wsID, wiID, daemonArtID)
	if err != nil {
		t.Fatalf("ExposeWorkitemArtifact failed: %v", err)
	}
	shareResp, err := http.Get(shareURL + "?download=1")
	if err != nil {
		t.Fatalf("GET public share artifact failed: %v", err)
	}
	sharedBytes, _ := io.ReadAll(shareResp.Body)
	_ = shareResp.Body.Close()
	if shareResp.StatusCode != 200 || !bytes.Equal(sharedBytes, daemonArtBytes) {
		t.Fatalf("public share artifact mismatch: status=%d got=%q", shareResp.StatusCode, string(sharedBytes))
	}

	// =========================================================================
	// F. d.BuildTaskPackage SIGNED ZIP CAPSULE + PACKAGE URL REFRESH + BOMB CHECK
	// =========================================================================

	ossRef, pkgDownloadURL, pkgMD5, pkgSHA256, pkgSize, err := deps.BuildTaskPackage(ctx, wsID, wiID, dispatchID, agentID, 1, "WORKITEM")
	if err != nil {
		t.Fatalf("BuildTaskPackage failed: %v", err)
	}
	if ossRef == "" || pkgDownloadURL == "" || pkgSize <= 0 {
		t.Fatalf("invalid BuildTaskPackage output: ossRef=%q url=%q size=%d", ossRef, pkgDownloadURL, pkgSize)
	}

	// Download via presigned URL & verify MD5 + SHA-256 + Ed25519 signature + unsigned 403
	pkgResp, err := http.Get(pkgDownloadURL)
	if err != nil {
		t.Fatalf("download presigned task package: %v", err)
	}
	zipBytes, _ := io.ReadAll(pkgResp.Body)
	_ = pkgResp.Body.Close()
	if pkgResp.StatusCode != 200 || int64(len(zipBytes)) != pkgSize {
		t.Fatalf("downloaded zip size mismatch: status=%d got=%d want=%d", pkgResp.StatusCode, len(zipBytes), pkgSize)
	}
	gotMD5 := md5.Sum(zipBytes)
	gotSHA := sha256.Sum256(zipBytes)
	if hex.EncodeToString(gotMD5[:]) != pkgMD5 || hex.EncodeToString(gotSHA[:]) != pkgSHA256 {
		t.Fatalf("task package digest mismatch: md5=%s/%s sha256=%s/%s", hex.EncodeToString(gotMD5[:]), pkgMD5, hex.EncodeToString(gotSHA[:]), pkgSHA256)
	}
	unsignedPkgResp, err := http.Get(strings.Split(pkgDownloadURL, "?")[0])
	if err != nil {
		t.Fatalf("unsigned pkg GET: %v", err)
	}
	_ = unsignedPkgResp.Body.Close()
	if unsignedPkgResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on unsigned task package URL, got %d", unsignedPkgResp.StatusCode)
	}

	sigRec, ok := phase3.LookupTaskPackageSignature(deps, dispatchID)
	if !ok {
		t.Fatalf("expected signature record in deps.KV for dispatch %d", dispatchID)
	}
	verified, err := phase3.VerifyTaskPackageSignature(
		sigRec.PublicKeyBase64,
		phase3.TaskPackageEnvelope{Issuer: sigRec.Issuer, SignatureRef: sigRec.SignatureRef, ExpiresAt: sigRec.ExpiresAt},
		sigRec.PackageID,
		pkgSHA256,
		sigRec.Signature,
	)
	if err != nil || !verified {
		t.Fatalf("Ed25519 task package signature verification failed: verified=%v err=%v", verified, err)
	}

	// Inspect ZIP contents for all required files
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("open task package zip: %v", err)
	}
	zipEntries := make(map[string][]byte, len(zr.File))
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		zipEntries[f.Name] = b
	}
	requiredZipFiles := []string{
		"manifest.json",
		"identity.json",
		"sdlc.json",
		"workitem.json",
		"workitem.md",
		"workitem-status.json",
		"clarification.md",
		"roster.json",
		"repos.json",
		"policy.json",
		"mcp.json",
		"skills.json",
		"hooks.json",
		"comments.json",
		"comments.md",
		"context/comments-index.json",
		"skills/code-review/SKILL.md",
		"capabilities/skills/code-review/SKILL.md",
		"capabilities/hooks/audit-hook/hook.yaml",
		"requirements/spec.md",
		"requirements/cli-notes.txt",
		"design/prd.html",
		"design/prd.json",
		"design/requirements.json",
		"design/target-project.json",
		"design/acceptance-contract.md",
		"memory/" + strconv.FormatInt(memID, 10) + ".md",
	}
	for _, reqFile := range requiredZipFiles {
		if _, exists := zipEntries[reqFile]; !exists {
			t.Fatalf("missing required entry %q in built task package zip; entries=%d", reqFile, len(zipEntries))
		}
	}

	// Refresh 600s presigned package URL via DaemonTaskPackageController
	code, refreshResp, _ := doJSONReq(t, "POST", fmt.Sprintf("%s/api/daemon/dispatches/%d/package-url?token=%s", srv.URL, dispatchID, execToken), "", nil)
	if code != 200 || int(refreshResp["expiresInSeconds"].(float64)) != 600 || !strings.Contains(refreshResp["downloadUrl"].(string), "X-Amz-Signature=") {
		t.Fatalf("package-url refresh failed: %d %+v", code, refreshResp)
	}

	// Report PRD requirement acceptance via DaemonPrdAcceptanceController & verify GET /acceptance
	code, accRepResp, _ := doJSONReq(
		t,
		"POST",
		fmt.Sprintf("%s/api/daemon/dispatches/%d/acceptance?token=%s", srv.URL, dispatchID, execToken),
		"",
		[]map[string]any{
			{
				"requirementKey": "REQ-001",
				"implementation": "IMPLEMENTED",
				"verdict":        "PASSED",
				"note":           "Verified Ed25519 signature in integration test",
				"evidence": []map[string]any{
					{"kind": "ARTIFACT", "ref": strconv.FormatInt(daemonArtID, 10), "title": "Delivery Report"},
				},
			},
		},
	)
	if code != 200 || int(accRepResp["reported"].(float64)) != 1 {
		t.Fatalf("daemon PRD acceptance report failed: %d %+v", code, accRepResp)
	}
	code, accViewResp, _ := doJSONReq(t, "GET", fmt.Sprintf("%s/api/workitems/%d/prd/deliveries/%d/acceptance", srv.URL, wiID, dispatchID), token, nil)
	if code != 200 || accViewResp["data"].(map[string]any)["complete"] != true || int(accViewResp["data"].(map[string]any)["passed"].(float64)) != 1 {
		t.Fatalf("PRD delivery acceptance view failed: %d %+v", code, accViewResp)
	}

	// Verify 50MB hook.yaml zip bomb is rejected by TaskPackager!
	var bombBuf bytes.Buffer
	bombZW := zip.NewWriter(&bombBuf)
	hw, _ := bombZW.Create("hook.yaml")
	_, _ = hw.Write([]byte("name: bomb-hook\ntrigger: beforeTool\n"))
	bw, _ := bombZW.Create("payload.bin")
	zeroChunk := make([]byte, 1024*1024) // 1 MB of zeros compresses to ~1 KB
	for i := 0; i < 52; i++ {
		_, _ = bw.Write(zeroChunk)
	}
	_ = bombZW.Close()
	bombStored, err := deps.Storage.Put(deps.Config.SkillBucket, fmt.Sprintf("t/%d/hooks/bomb-hook.zip", wsID), bombBuf.Bytes())
	if err != nil {
		t.Fatalf("store bomb hook: %v", err)
	}
	bombSkillRes, _ := deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO skill (tenant_id, type, name, description, source_type, package_oss_ref, is_deleted, version)
		 VALUES (?, 'HOOK', 'bomb-hook', 'Oversized zip bomb', 'OSS_ZIP', ?, 0, 0)`,
		wsID, bombStored.OssRef,
	)
	bombSkillID, _ := bombSkillRes.LastInsertId()
	_, _ = deps.Store.Conn(ctx).ExecContext(ctx, `INSERT INTO agent_skill (tenant_id, agent_version_id, skill_id) VALUES (?, ?, ?)`, wsID, agentVerID, bombSkillID)

	if _, _, _, _, _, bombErr := deps.BuildTaskPackage(ctx, wsID, wiID, dispatchID+999, agentID, 1, "WORKITEM"); bombErr == nil {
		t.Fatalf("expected BuildTaskPackage to reject >50MB inflated hook zip bomb, but it succeeded")
	}

	// =========================================================================
	// G. EXTENDED PHASE 3 CONTROLLERS: PRD CONVERSATION, SHARE REQUESTS,
	//    DAEMON COMMENTS/STATUS/IDENTITY/DIAGNOSTICS, WORKITEM PROGRESS
	// =========================================================================

	// 1. Workitem content, scheduled-start, participants, mention-candidates, delivery-progress
	code, updContentResp, _ := doJSONReq(t, "PUT", fmt.Sprintf("%s/api/workitems/%d/content", srv.URL, wiID), token, map[string]any{
		"title":     "Build Phase 3 Workitem Engine (Updated)",
		"contentMd": "Updated markdown description.",
	})
	if code != 200 || updContentResp["success"] != true {
		t.Fatalf("update content failed: %d %+v", code, updContentResp)
	}
	code, partResp, _ := doJSONReq(t, "GET", fmt.Sprintf("%s/api/workitems/%d/participants", srv.URL, wiID), token, nil)
	if code != 200 || len(partResp["data"].([]any)) < 2 {
		t.Fatalf("participants failed: %d %+v", code, partResp)
	}
	code, candResp, _ := doJSONReq(t, "GET", fmt.Sprintf("%s/api/workitems/%d/mention-candidates?q=DevBot", srv.URL, wiID), token, nil)
	if code != 200 || len(candResp["data"].([]any)) < 1 {
		t.Fatalf("mention-candidates failed: %d %+v", code, candResp)
	}
	code, progResp, _ := doJSONReq(t, "GET", fmt.Sprintf("%s/api/workitems/%d/delivery-progress", srv.URL, wiID), token, nil)
	if code != 200 || progResp["success"] != true {
		t.Fatalf("delivery-progress failed: %d %+v", code, progResp)
	}

	// 2. Daemon comment, workitem-status, workitem-identity, OPTIONS capability, diagnostics
	code, dCommentResp, _ := doJSONReq(
		t,
		"POST",
		fmt.Sprintf("%s/api/daemon/dispatches/%d/comments?token=%s", srv.URL, dispatchID, execToken),
		"",
		map[string]any{"contentMd": "Automated status update from DevBot"},
	)
	if code != 200 || dCommentResp["id"] == nil {
		t.Fatalf("daemon comment failed: %d %+v", code, dCommentResp)
	}
	code, dIdentityResp, _ := doJSONReq(
		t,
		"GET",
		fmt.Sprintf("%s/api/daemon/dispatches/%d/workitem-identity?token=%s", srv.URL, dispatchID, execToken),
		"",
		nil,
	)
	if code != 200 || int64(dIdentityResp["workitemId"].(float64)) != wiID {
		t.Fatalf("daemon workitem-identity failed: %d %+v", code, dIdentityResp)
	}
	optReq, _ := http.NewRequest("OPTIONS", fmt.Sprintf("%s/api/daemon/dispatches/%d/artifacts?token=%s", srv.URL, dispatchID, execToken), nil)
	optResp, err := http.DefaultClient.Do(optReq)
	if err != nil {
		t.Fatalf("OPTIONS daemon artifacts failed: %v", err)
	}
	_ = optResp.Body.Close()
	if optResp.StatusCode != 200 || optResp.Header.Get("X-AutoWonder-Log-Archive") != "1" {
		t.Fatalf("OPTIONS daemon log archive capability mismatch: status=%d hdr=%q", optResp.StatusCode, optResp.Header.Get("X-AutoWonder-Log-Archive"))
	}

	diagPayload := []byte(`{"hook":"audit-hook","ok":true}`)
	diagSha := sha256.Sum256(diagPayload)
	diagPath := "observability/runtime/hooks/receipts/" + hex.EncodeToString(diagSha[:]) + ".json"
	diagCode, diagResp := doMultipartUpload(
		t,
		fmt.Sprintf("%s/api/daemon/dispatches/%d/diagnostics?token=%s", srv.URL, dispatchID, execToken),
		"",
		"files",
		map[string][]byte{"receipt.json": diagPayload},
		map[string]string{"filesMetadata": fmt.Sprintf(`[{"path":%q}]`, diagPath)},
	)
	if diagCode != 200 || diagResp["files"].([]any)[0].(map[string]any)["status"] != "ACCEPTED" {
		t.Fatalf("daemon diagnostics upload failed: %d %+v", diagCode, diagResp)
	}

	// 3. ShareController directory, metadata, preview, and deferred share request resolution
	shareParts := strings.Split(shareURL, "/artifacts/")
	shareDirURL := shareParts[0]
	dirResp, err := http.Get(shareDirURL)
	if err != nil {
		t.Fatalf("GET share directory failed: %v", err)
	}
	dirHTML, _ := io.ReadAll(dirResp.Body)
	_ = dirResp.Body.Close()
	if dirResp.StatusCode != 200 || !strings.Contains(string(dirHTML), "report.md") {
		t.Fatalf("share directory HTML mismatch: status=%d body=%s", dirResp.StatusCode, string(dirHTML))
	}

	code, shareMeta, _ := doJSONReq(t, "GET", shareURL+"?metadata", "", nil)
	if code != 200 || shareMeta["status"] != "SHARED" {
		t.Fatalf("share metadata failed: %d %+v", code, shareMeta)
	}

	pendingBytes := []byte("Deferred deliverable content\n")
	pendingSha := sha256.Sum256(pendingBytes)
	_, reqShareURL, err := phase3.RequestArtifactShare(ctx, deps, wsID, wiID, dispatchID, "deliverables/deferred.txt", hex.EncodeToString(pendingSha[:]))
	if err != nil {
		t.Fatalf("RequestArtifactShare failed: %v", err)
	}
	pendResp, err := http.Get(reqShareURL)
	if err != nil {
		t.Fatalf("GET pending share request failed: %v", err)
	}
	_ = pendResp.Body.Close()
	if pendResp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted on pending share request, got %d", pendResp.StatusCode)
	}
	// Upload matching artifact -> ProcessPendingShareRequests resolves it automatically!
	_, _ = doMultipartUpload(
		t,
		fmt.Sprintf("%s/api/daemon/dispatches/%d/artifacts?token=%s", srv.URL, dispatchID, execToken),
		"",
		"files",
		map[string][]byte{"deferred.txt": pendingBytes},
		map[string]string{"filesMetadata": `[{"path":"deliverables/deferred.txt"}]`},
	)
	resolvedResp, err := http.Get(reqShareURL + "?download=1")
	if err != nil {
		t.Fatalf("GET resolved share request failed: %v", err)
	}
	resolvedBody, _ := io.ReadAll(resolvedResp.Body)
	_ = resolvedResp.Body.Close()
	if resolvedResp.StatusCode != 200 || !bytes.Equal(resolvedBody, pendingBytes) {
		t.Fatalf("resolved share request mismatch: status=%d body=%q", resolvedResp.StatusCode, string(resolvedBody))
	}

	// 4. PrdConversationController prepare -> upload PNG attachment -> send -> history -> selection -> preview
	code, prepResp, _ := doJSONReq(t, "POST", fmt.Sprintf("%s/api/workitems/%d/prd/conversation/prepare", srv.URL, wiID), token, map[string]any{
		"agentId": agentID,
	})
	if code != 200 || prepResp["success"] != true {
		t.Fatalf("PRD conversation prepare failed: %d %+v", code, prepResp)
	}
	convID := int64(prepResp["data"].(map[string]any)["id"].(float64))

	// Valid 1x1 PNG header bytes for attachment upload & preview
	tinyPNG := []byte{
		0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n',
		0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R',
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53, 0xde,
	}
	attCode, attResp := doMultipartUpload(
		t,
		fmt.Sprintf("%s/api/workitems/%d/prd/conversation/%d/attachments", srv.URL, wiID, convID),
		token,
		"file",
		map[string][]byte{"mockup.png": tinyPNG},
		nil,
	)
	if attCode != 200 || attResp["success"] != true {
		t.Fatalf("PRD conversation attachment upload failed: %d %+v", attCode, attResp)
	}
	attID := int64(attResp["data"].(map[string]any)["id"].(float64))

	code, sendResp, _ := doJSONReq(t, "POST", fmt.Sprintf("%s/api/workitems/%d/prd/conversation", srv.URL, wiID), token, map[string]any{
		"agentId":         agentID,
		"content":         "Refine the workitem console layout",
		"clientMessageId": "msg-001",
		"attachmentIds":   []int64{attID},
	})
	if code != 200 || sendResp["success"] != true {
		t.Fatalf("PRD conversation send failed: %d %+v", code, sendResp)
	}
	code, histResp, _ := doJSONReq(t, "GET", fmt.Sprintf("%s/api/workitems/%d/prd/conversation?agentId=%d", srv.URL, wiID, agentID), token, nil)
	if code != 200 || len(histResp["data"].(map[string]any)["turns"].([]any)) != 1 {
		t.Fatalf("PRD conversation history failed: %d %+v", code, histResp)
	}
	code, selResp, _ := doJSONReq(t, "GET", fmt.Sprintf("%s/api/workitems/%d/prd/conversation/selection", srv.URL, wiID), token, nil)
	if code != 200 || int64(selResp["data"].(map[string]any)["squadId"].(float64)) != squadID {
		t.Fatalf("PRD conversation selection failed: %d %+v", code, selResp)
	}
	code, prevPrdResp, _ := doJSONReq(t, "POST", fmt.Sprintf("%s/api/workitems/%d/prd/conversation/preview", srv.URL, wiID), token, map[string]any{
		"designJson": string(prdPayload),
	})
	if code != 200 || !strings.Contains(prevPrdResp["data"].(string), "Phase 3 Console PRD") {
		t.Fatalf("PRD conversation preview failed: %d %+v", code, prevPrdResp)
	}

	// H3 Regression: Unauthenticated daemon artifact upload returns 401 before parsing body
	unauthReq, _ := http.NewRequest("POST", fmt.Sprintf("%s/api/daemon/dispatches/1/artifacts", srv.URL), strings.NewReader("not-even-valid-multipart"))
	unauthReq.Header.Set("Content-Type", "multipart/form-data; boundary=bogus")
	unauthResp, err := http.DefaultClient.Do(unauthReq)
	if err != nil {
		t.Fatalf("unauthenticated daemon artifact request failed: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 before multipart parse on unauthenticated daemon artifact upload, got %d", unauthResp.StatusCode)
	}
}
