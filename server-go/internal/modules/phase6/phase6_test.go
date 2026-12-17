package phase6

import (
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

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/modules/phase1"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/crypto"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/db"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/jwt"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/kv"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/storage"
)

type phase6SpecFile struct {
	Phase      int `json:"phase"`
	HTTPRoutes []struct {
		ID     string `json:"id"`
		Phase  int    `json:"phase"`
		Method string `json:"method"`
		Path   string `json:"path"`
	} `json:"http_routes"`
	McpTools []struct {
		Name  string `json:"name"`
		Phase int    `json:"phase"`
	} `json:"mcp_tools"`
	ScheduledJobs []struct {
		ID    string `json:"id"`
		Phase int    `json:"phase"`
	} `json:"scheduled_jobs"`
}

func TestPhase6ManifestParityAndNoStubs(t *testing.T) {
	specBytes, err := os.ReadFile(filepath.FromSlash("../../../../spec/phases/phase_6.json"))
	if err != nil {
		t.Fatalf("read phase_6.json: %v", err)
	}
	var spec phase6SpecFile
	if err := json.Unmarshal(specBytes, &spec); err != nil {
		t.Fatalf("parse phase_6.json: %v", err)
	}
	if len(spec.HTTPRoutes) != 63 {
		t.Fatalf("expected 63 routes in phase_6.json, got %d", len(spec.HTTPRoutes))
	}
	if len(spec.McpTools) != 157 {
		t.Fatalf("expected 157 mcp tools in phase_6.json, got %d", len(spec.McpTools))
	}
	if len(spec.ScheduledJobs) != 10 {
		t.Fatalf("expected 10 scheduled jobs in phase_6.json, got %d", len(spec.ScheduledJobs))
	}

	reg := registry.New()
	Register(reg, &app.Deps{})
	manifest := reg.ExportManifest()

	// 1. Verify all 63 HTTP routes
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
			t.Fatalf("duplicate route registration: %s", gr.LedgerID)
		}
		gotRoutes[gr.LedgerID] = gr
	}
	for id, want := range wantRoutes {
		got, ok := gotRoutes[id]
		if !ok {
			t.Errorf("missing route: %s", id)
			continue
		}
		if got.Method != want.Method || got.Path != want.Path || got.Phase != want.Phase {
			t.Errorf("route mismatch for %s: got %+v want %+v", id, got, want)
		}
	}
	for id := range gotRoutes {
		if _, ok := wantRoutes[id]; !ok {
			t.Errorf("unexpected extra route: %s", id)
		}
	}

	// 2. Verify all 157 MCP tools + valid Draft 2020-12 object inputSchema
	wantTools := make(map[string]bool, len(spec.McpTools))
	for _, mt := range spec.McpTools {
		wantTools[mt.Name] = true
	}
	gotTools := make(map[string]registry.McpToolMeta, len(manifest.McpTools))
	for _, gt := range manifest.McpTools {
		if _, dup := gotTools[gt.Name]; dup {
			t.Fatalf("duplicate MCP tool registration: %s", gt.Name)
		}
		gotTools[gt.Name] = gt
		if strings.TrimSpace(gt.Description) == "" {
			t.Errorf("MCP tool %s has empty description", gt.Name)
		}
		if gt.InputSchema == nil || gt.InputSchema["type"] != "object" {
			t.Errorf("MCP tool %s missing object inputSchema: %+v", gt.Name, gt.InputSchema)
		}
	}
	for name := range wantTools {
		if _, ok := gotTools[name]; !ok {
			t.Errorf("missing MCP tool: %s", name)
		}
	}
	for name := range gotTools {
		if !wantTools[name] {
			t.Errorf("unexpected extra MCP tool: %s", name)
		}
	}

	// 3. Verify all 9 scheduled jobs
	wantJobs := make(map[string]bool, len(spec.ScheduledJobs))
	for _, sj := range spec.ScheduledJobs {
		wantJobs[sj.ID] = true
	}
	gotJobs := make(map[string]bool, len(manifest.ScheduledJobs))
	for _, gj := range manifest.ScheduledJobs {
		gotJobs[gj.LedgerID] = true
	}
	for jid := range wantJobs {
		if !gotJobs[jid] {
			t.Errorf("missing scheduled job: %s", jid)
		}
	}
	for jid := range gotJobs {
		if !wantJobs[jid] {
			t.Errorf("unexpected extra scheduled job: %s", jid)
		}
	}

	// 4. Verify zero forbidden stub markers across all Phase 6 Go files
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("readdir: %v", err)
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

type phase6TestEnv struct {
	srv      *httptest.Server
	deps     *app.Deps
	engine   *Engine
	userID   int64
	wsID     int64
	adminJWT string
}

func setupPhase6TestEnv(t *testing.T) *phase6TestEnv {
	t.Helper()
	tmpDir := t.TempDir()
	dbPath := filepath.ToSlash(filepath.Join(tmpDir, "phase6.db"))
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
	js, err := jwt.NewService("phase6-integration-test-jwt-secret-key-32b!!", 7200, 31536000)
	if err != nil {
		t.Fatalf("jwt service: %v", err)
	}

	srv := httptest.NewUnstartedServer(nil)
	srv.Start()
	t.Cleanup(srv.Close)

	s3Root := filepath.Join(tmpDir, "s3")
	st, err := storage.NewLocalSigV4Storage(s3Root, srv.URL, "ak-phase6", "sk-phase6")
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	deps := &app.Deps{
		Config:  app.DefaultConfig(srv.URL),
		Store:   store,
		KV:      kv.NewMemoryStore(),
		Storage: st,
		Crypto:  sc,
		JWT:     js,
	}

	reg := registry.New()
	reg.Use(phase1.BuildAuthMiddleware(deps))
	reg.MountPrefix("/s3/", st)
	Register(reg, deps)
	srv.Config.Handler = reg.Handler()

	// Seed admin user + workspace + ADMIN role membership
	ctx := context.Background()
	uRes, err := store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO user (username, email, nickname, password_hash, status, is_admin, gmt_create, gmt_modified, is_deleted)
		 VALUES ('chief', 'chief@autowonder.dev', 'Chief Operator', 'hash', 0, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, 0)`,
	)
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}
	userID, _ := uRes.LastInsertId()

	oRes, err := store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO org (name, active_name_key, slug, owner_id, status, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted, version)
		 VALUES ('Phase6 R&D Space', 'phase6-rd-space', 'phase6-rd', ?, 0, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, ?, ?, 0, 0)`,
		userID, userID, userID,
	)
	if err != nil {
		t.Fatalf("seed org: %v", err)
	}
	wsID, _ := oRes.LastInsertId()

	roleMap, err := phase1.EnsureWorkspaceBuiltinRoles(ctx, deps, wsID, userID)
	if err != nil {
		t.Fatalf("ensure builtin roles: %v", err)
	}
	_, err = store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO org_member (tenant_id, user_id, status, access_level, role_id, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted)
		 VALUES (?, ?, 0, 'ADMIN', ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, ?, ?, 0)`,
		wsID, userID, roleMap["ADMIN"], userID, userID,
	)
	if err != nil {
		t.Fatalf("seed org_member: %v", err)
	}

	tok, err := js.SignAccess(jwt.TokenPayload{
		JTI:                fmt.Sprintf("jti-%d", time.Now().UnixNano()),
		UserID:             userID,
		CurrentWorkspaceID: &wsID,
	})
	if err != nil {
		t.Fatalf("sign access jwt: %v", err)
	}

	return &phase6TestEnv{
		srv:      srv,
		deps:     deps,
		engine:   newEngine(deps),
		userID:   userID,
		wsID:     wsID,
		adminJWT: tok,
	}
}

func (env *phase6TestEnv) doJSON(t *testing.T, method, path, bearer string, body any) (int, map[string]any) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, env.srv.URL+path, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := env.srv.Client().Do(req)
	if err != nil {
		t.Fatalf("http do %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return resp.StatusCode, out
}

func TestPhase6McpJsonRpcAndOnboardingE2E(t *testing.T) {
	env := setupPhase6TestEnv(t)

	// 1. Issue personal MCP token (`awmcp_...`)
	code, issueEnv := env.doJSON(t, http.MethodPost, "/api/mcp/tokens", env.adminJWT, map[string]any{"name": "CI Test Token"})
	if code != http.StatusOK || issueEnv["success"] != true {
		t.Fatalf("issue mcp token failed (%d): %+v", code, issueEnv)
	}
	dataMap := issueEnv["data"].(map[string]any)
	mcpToken := dataMap["token"].(string)
	tokenID := int64(dataMap["id"].(float64))
	if !strings.HasPrefix(mcpToken, "awmcp_") {
		t.Fatalf("unexpected token format: %s", mcpToken)
	}

	// 2. SSE stream probe
	sseReq, _ := http.NewRequest(http.MethodGet, env.srv.URL+"/api/mcp", nil)
	sseReq.Header.Set("Authorization", "Bearer "+mcpToken)
	sseReq.Header.Set("X-Mcp-Stream-Probe", "1")
	sseResp, err := env.srv.Client().Do(sseReq)
	if err != nil {
		t.Fatalf("sse probe: %v", err)
	}
	sseBody, _ := io.ReadAll(sseResp.Body)
	sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK || !strings.Contains(string(sseBody), ":connected") {
		t.Fatalf("unexpected sse probe response (%d): %s", sseResp.StatusCode, string(sseBody))
	}

	// 3. JSON-RPC `initialize`
	code, initResp := env.doJSON(t, http.MethodPost, "/api/mcp", mcpToken, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": "2024-11-05"},
	})
	if code != http.StatusOK || initResp["error"] != nil {
		t.Fatalf("mcp initialize failed (%d): %+v", code, initResp)
	}

	// 4. JSON-RPC `tools/list` -> 157 tools
	code, listResp := env.doJSON(t, http.MethodPost, "/api/mcp/rpc", mcpToken, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/list",
	})
	if code != http.StatusOK || listResp["error"] != nil {
		t.Fatalf("mcp tools/list failed (%d): %+v", code, listResp)
	}
	toolsArr := listResp["result"].(map[string]any)["tools"].([]any)
	if len(toolsArr) != 157 {
		t.Fatalf("expected 157 tools from tools/list, got %d", len(toolsArr))
	}

	// 5. Path-token JSON-RPC `tools/call` -> `autowonder.list_projects` & `autowonder.create_workitem`
	code, callProj := env.doJSON(t, http.MethodPost, "/api/mcp/"+mcpToken+"/rpc", "", map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "autowonder.list_projects",
			"arguments": map[string]any{},
		},
	})
	if code != http.StatusOK || callProj["error"] != nil {
		t.Fatalf("path-token list_projects failed (%d): %+v", code, callProj)
	}

	code, createWi := env.doJSON(t, http.MethodPost, "/api/mcp/tools/call", mcpToken, map[string]any{
		"name": "autowonder.create_workitem",
		"arguments": map[string]any{
			"workspaceId": env.wsID,
			"title":       "Implement Phase 6 MCP",
			"workType":    "REQ",
			"contentMd":   "Full parity test workitem",
		},
	})
	if code != http.StatusOK || createWi["success"] != true {
		t.Fatalf("create_workitem failed (%d): %+v", code, createWi)
	}

	// 6. Workspace Onboarding -> Preview Harness -> Initialize Harness -> Readiness Check
	code, prepOnb := env.doJSON(t, http.MethodPost, "/api/mcp/tools/call", mcpToken, map[string]any{
		"name": "autowonder.prepare_workspace_onboarding",
		"arguments": map[string]any{
			"workspaceId": env.wsID,
			"draft":       map[string]any{"templateId": "standard-delivery-squad"},
		},
	})
	if code != http.StatusOK || prepOnb["success"] != true {
		t.Fatalf("prepare_workspace_onboarding failed (%d): %+v", code, prepOnb)
	}
	onbData := prepOnb["data"].(map[string]any)
	onbID := int64(onbData["onboardingId"].(float64))
	onbVer := int64(onbData["version"].(float64))

	code, prevH := env.doJSON(t, http.MethodPost, "/api/mcp/tools/call", mcpToken, map[string]any{
		"name": "autowonder.preview_harness_initialization",
		"arguments": map[string]any{
			"workspaceId":     env.wsID,
			"onboardingId":    onbID,
			"expectedVersion": onbVer,
			"clientKind":      "CLAUDE_CODE",
			"variableValues":  map[string]any{"ANTHROPIC_BASE_URL": "https://api.example.com"},
		},
	})
	if code != http.StatusOK || prevH["success"] != true {
		t.Fatalf("preview_harness_initialization failed (%d): %+v", code, prevH)
	}
	snapData := prevH["data"].(map[string]any)

	code, initH := env.doJSON(t, http.MethodPost, "/api/mcp/tools/call", mcpToken, map[string]any{
		"name": "autowonder.initialize_harness",
		"arguments": map[string]any{
			"workspaceId":  env.wsID,
			"snapshotId":   snapData["snapshotId"],
			"snapshotHash": snapData["snapshotHash"],
		},
	})
	if code != http.StatusOK || initH["success"] != true {
		t.Fatalf("initialize_harness failed (%d): %+v", code, initH)
	}

	// 7. Revoke token and confirm HTTP 401 afterwards
	code, revEnv := env.doJSON(t, http.MethodDelete, fmt.Sprintf("/api/mcp/tokens/%d", tokenID), env.adminJWT, nil)
	if code != http.StatusOK || revEnv["success"] != true {
		t.Fatalf("revoke mcp token failed (%d): %+v", code, revEnv)
	}
	code, _ = env.doJSON(t, http.MethodGet, "/api/mcp/tools", mcpToken, nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after revocation, got %d", code)
	}
}

func TestPhase6AiSessionsUsageAndConversationsE2E(t *testing.T) {
	env := setupPhase6TestEnv(t)

	// 1. AI Session flow: create -> append -> confirm -> list usage & quota
	code, sessEnv := env.doJSON(t, http.MethodPost, "/api/ai/sessions", env.adminJWT, map[string]any{
		"scene": "PRD_ASSIST",
		"input": "Design Go + Rust hybrid architecture",
	})
	if code != http.StatusOK || sessEnv["success"] != true {
		t.Fatalf("create ai session failed (%d): %+v", code, sessEnv)
	}
	sessID := int64(sessEnv["data"].(float64))

	code, _ = env.doJSON(t, http.MethodPost, fmt.Sprintf("/api/ai/sessions/%d/messages", sessID), env.adminJWT, map[string]any{
		"content": "Add SQLite embedded zero-Docker mode",
	})
	if code != http.StatusOK {
		t.Fatalf("append ai session message failed: %d", code)
	}
	code, _ = env.doJSON(t, http.MethodPost, fmt.Sprintf("/api/ai/sessions/%d/confirm", sessID), env.adminJWT, map[string]any{
		"resultJson": `{"approved":true}`,
	})
	if code != http.StatusOK {
		t.Fatalf("confirm ai session failed: %d", code)
	}

	code, getSess := env.doJSON(t, http.MethodGet, fmt.Sprintf("/api/ai/sessions/%d", sessID), env.adminJWT, nil)
	if code != http.StatusOK || getSess["data"].(map[string]any)["status"] != "CONFIRMED" {
		t.Fatalf("unexpected ai session state: %+v", getSess)
	}

	code, usageEnv := env.doJSON(t, http.MethodGet, "/api/ai-usage", env.adminJWT, nil)
	if code != http.StatusOK || len(usageEnv["data"].([]any)) == 0 {
		t.Fatalf("expected non-empty ai usage rows: %+v", usageEnv)
	}

	code, _ = env.doJSON(t, http.MethodPut, "/api/ai-usage/quota", env.adminJWT, map[string]any{
		"maxCalls":         50000,
		"maxTokens":        90000000,
		"concurrencyLimit": 20,
	})
	if code != http.StatusOK {
		t.Fatalf("update quota failed: %d", code)
	}
	code, quotaEnv := env.doJSON(t, http.MethodGet, "/api/ai-usage/quota", env.adminJWT, nil)
	if code != http.StatusOK || int64(quotaEnv["data"].(map[string]any)["maxCalls"].(float64)) != 50000 {
		t.Fatalf("unexpected quota: %+v", quotaEnv)
	}

	// 2. Platform Conversation + Action Plan Proposal & Owner Confirm
	code, convEnv := env.doJSON(t, http.MethodPost, "/api/platform/conversations", env.adminJWT, map[string]any{
		"title": "Chief Architecture Chat",
	})
	if code != http.StatusOK || convEnv["success"] != true {
		t.Fatalf("create platform conv failed (%d): %+v", code, convEnv)
	}
	convData := convEnv["data"].(map[string]any)
	convID := int64(convData["id"].(float64))
	agentID := int64(convData["agentId"].(float64))

	code, turnEnv := env.doJSON(t, http.MethodPost, fmt.Sprintf("/api/platform/conversations/%d/turns", convID), env.adminJWT, map[string]any{
		"content":         "Please create a category for Rust skills",
		"pagePath":        "/skills",
		"clientMessageId": "msg-001",
	})
	if code != http.StatusOK || turnEnv["success"] != true {
		t.Fatalf("submit platform turn failed (%d): %+v", code, turnEnv)
	}

	code, summariesEnv := env.doJSON(t, http.MethodGet, fmt.Sprintf("/api/platform/conversations/%d", convID), env.adminJWT, nil)
	if code != http.StatusOK {
		t.Fatalf("get bounded platform conv failed: %d", code)
	}
	turnsList := summariesEnv["data"].(map[string]any)["turns"].([]any)
	if len(turnsList) != 1 {
		t.Fatalf("expected 1 turn, got %d", len(turnsList))
	}
	turnID := int64(turnsList[0].(map[string]any)["id"].(float64))

	code, evSum := env.doJSON(t, http.MethodGet, fmt.Sprintf("/api/platform/conversations/%d/turns/%d/event-summaries", convID, turnID), env.adminJWT, nil)
	if code != http.StatusOK || len(evSum["data"].(map[string]any)["items"].([]any)) == 0 {
		t.Fatalf("expected projected event summaries, got %+v", evSum)
	}

	// Issue conversation-scoped token and call `autowonder.propose_platform_actions`
	var agentVerID int64
	_ = env.deps.Store.Conn(context.Background()).QueryRowContext(context.Background(), `SELECT agent_version_id FROM agent_conversation WHERE id = ?`, convID).Scan(&agentVerID)
	convJWT, err := env.deps.JWT.SignConversation(env.userID, env.wsID, conversationMcpPurpose, convID, agentID, agentVerID, 3600)
	if err != nil {
		t.Fatalf("sign conversation jwt: %v", err)
	}
	convMcpToken := conversationMcpPrefix + convJWT

	code, propEnv := env.doJSON(t, http.MethodPost, "/api/mcp/tools/call", convMcpToken, map[string]any{
		"name": proposePlatformActionsTool,
		"arguments": map[string]any{
			"actions": []map[string]any{
				{
					"tool": "autowonder.create_category",
					"arguments": map[string]any{
						"domain": "SKILL",
						"name":   "Rust Runtime Skills",
					},
				},
			},
		},
	})
	if code != http.StatusOK || propEnv["success"] != true {
		t.Fatalf("propose_platform_actions failed (%d): %+v", code, propEnv)
	}
	planData := propEnv["data"].(map[string]any)
	planID := planData["id"].(string)
	payloadHash := planData["payloadHash"].(string)

	code, resPlan := env.doJSON(t, http.MethodPost, fmt.Sprintf("/api/platform/conversations/%d/action-plans/%s/resolve", convID, planID), env.adminJWT, map[string]any{
		"confirm":     true,
		"payloadHash": payloadHash,
	})
	if code != http.StatusOK || resPlan["data"].(map[string]any)["status"] != "EXECUTED" {
		t.Fatalf("resolve action plan failed (%d): %+v", code, resPlan)
	}

	// 3. Clarification Conversation + Bitmap Attachment Security + Daemon Usage
	ctx := context.Background()
	wiRes, err := env.deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO workitem (tenant_id, title, work_type, priority, creator_id, modifier_id, gmt_create, gmt_modified, is_deleted, version)
		 VALUES (?, 'Clarif Security Test', 'TASK', 2, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, 0, 0)`,
		env.wsID, env.userID, env.userID,
	)
	if err != nil {
		t.Fatalf("seed workitem: %v", err)
	}
	wiID, _ := wiRes.LastInsertId()

	code, clarifCreate := env.doJSON(t, http.MethodPost, fmt.Sprintf("/api/workitems/%d/clarification-conversations", wiID), env.adminJWT, map[string]any{
		"agentId": agentID,
	})
	if code != http.StatusOK || clarifCreate["success"] != true {
		t.Fatalf("create clarif conv failed (%d): %+v", code, clarifCreate)
	}
	clarifID := int64(clarifCreate["data"].(map[string]any)["id"].(float64))

	// Upload a valid 1x1 PNG bitmap attachment
	pngBytes := []byte{
		0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n',
		0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R',
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53, 0xde,
	}
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, _ := mw.CreateFormFile("file", "diagram.png")
	_, _ = fw.Write(pngBytes)
	_ = mw.Close()

	upReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/workitems/%d/clarification-conversations/%d/attachments", env.srv.URL, wiID, clarifID), &mpBuf)
	upReq.Header.Set("Authorization", "Bearer "+env.adminJWT)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upResp, err := env.srv.Client().Do(upReq)
	if err != nil {
		t.Fatalf("upload attachment: %v", err)
	}
	var upEnv map[string]any
	_ = json.NewDecoder(upResp.Body).Decode(&upEnv)
	upResp.Body.Close()
	if upResp.StatusCode != http.StatusOK || upEnv["data"].(map[string]any)["previewable"] != true {
		t.Fatalf("expected previewable PNG attachment, got %+v", upEnv)
	}
	attID := int64(upEnv["data"].(map[string]any)["id"].(float64))

	// Preview bitmap attachment -> verify Content-Security-Policy: sandbox
	prevReq, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/api/workitems/%d/clarification-conversations/%d/attachments/%d/preview", env.srv.URL, wiID, clarifID, attID), nil)
	prevReq.Header.Set("Authorization", "Bearer "+env.adminJWT)
	prevResp, err := env.srv.Client().Do(prevReq)
	if err != nil {
		t.Fatalf("preview attachment: %v", err)
	}
	prevResp.Body.Close()
	if prevResp.StatusCode != http.StatusOK || prevResp.Header.Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("expected 200 with sandbox CSP, got %d (%v)", prevResp.StatusCode, prevResp.Header)
	}

	// Daemon task usage reporting
	plainExecTok := "awexec_test_daemon_token_12345"
	encExecTok, _ := env.deps.Crypto.Encrypt(plainExecTok)
	exRes, err := env.deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO executor (tenant_id, agent_id, name, token_ref, status, client_kind, config_version, gmt_create, gmt_modified, is_deleted)
		 VALUES (?, ?, 'Usage Exec', ?, 'ONLINE', 'CLAUDE_CODE', 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, 0)`,
		env.wsID, agentID, encExecTok,
	)
	if err != nil {
		t.Fatalf("seed executor: %v", err)
	}
	execID, _ := exRes.LastInsertId()

	dRes, err := env.deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO dispatch (tenant_id, source_type, workitem_id, agent_id, executor_id, status, attempt, idempotency_key, gmt_create, gmt_modified, is_deleted, version)
		 VALUES (?, 'WORKITEM', ?, ?, ?, 'RUNNING', 1, 'idem-phase6-usage-1', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, 0, 0)`,
		env.wsID, wiID, agentID, execID,
	)
	if err != nil {
		t.Fatalf("seed dispatch: %v", err)
	}
	dispID, _ := dRes.LastInsertId()

	code, daemonUsage := env.doJSON(t, http.MethodPost, fmt.Sprintf("/api/daemon/dispatches/%d/usage", dispID), plainExecTok, map[string]any{
		"usage": []map[string]any{
			{
				"provider":      "anthropic",
				"model":         "claude-sonnet-4-5",
				"step_id":       "implement",
				"input_tokens":  1200,
				"output_tokens": 450,
				"credits":       0.08,
			},
		},
	})
	if code != http.StatusOK || int(daemonUsage["entries"].(float64)) != 1 {
		t.Fatalf("daemon usage report failed (%d): %+v", code, daemonUsage)
	}

	// Run maintenance tick across all 9 scheduled jobs
	env.engine.RunMaintenanceTick(ctx)
}

func TestSecurityDispatchMcpAuthCommandQuotingAndActionPlanToctou(t *testing.T) {
	env := setupPhase6TestEnv(t)
	ctx := context.Background()

	// Seed agent + version + online executor + running dispatch
	agRes, err := env.deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO agent (tenant_id, name, status, kind, latest_version_no, gmt_create, gmt_modified, is_deleted, version)
		 VALUES (?, 'SecWorker', 'ONLINE', 'CUSTOM', 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, 0, 1)`,
		env.wsID,
	)
	if err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	agentID, _ := agRes.LastInsertId()

	avRes, err := env.deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO agent_version (tenant_id, agent_id, version_no, status, role_name, role_code, gmt_create, gmt_modified, is_deleted, version)
		 VALUES (?, ?, 1, 'PUBLISHED', 'Worker', 'WORKER', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, 0, 1)`,
		env.wsID, agentID,
	)
	if err != nil {
		t.Fatalf("seed agent_version: %v", err)
	}
	agentVerID, _ := avRes.LastInsertId()
	_, _ = env.deps.Store.Conn(ctx).ExecContext(ctx, `UPDATE agent SET online_version_id = ? WHERE id = ?`, agentVerID, agentID)

	encTok, _ := env.deps.Crypto.Encrypt("awexec_sec_token_001")
	exRes, err := env.deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO executor (tenant_id, agent_id, name, token_ref, status, client_kind, config_version, gmt_create, gmt_modified, is_deleted)
		 VALUES (?, ?, 'SecExec', ?, 'ONLINE', 'CLAUDE_CODE', 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, 0)`,
		env.wsID, agentID, encTok,
	)
	if err != nil {
		t.Fatalf("seed executor: %v", err)
	}
	execID, _ := exRes.LastInsertId()
	env.deps.IsExecutorOnline = func(id int64) bool { return id == execID }

	var capturedConvMcpToken string
	env.deps.SendExecutorFrame = func(_ int64, frame any) bool {
		if m, ok := frame.(map[string]any); ok && m["type"] == "conversation.turn" {
			if tok, ok := m["conversationMcpToken"].(string); ok {
				capturedConvMcpToken = tok
			}
		}
		return true
	}

	wiRes, err := env.deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO workitem (tenant_id, title, work_type, template_id, status_node_id, priority, creator_id, modifier_id, gmt_create, gmt_modified, is_deleted, version)
		 VALUES (?, 'Dispatch MCP Test', 'TASK', 1, 1, 2, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, 0, 1)`,
		env.wsID, env.userID, env.userID,
	)
	if err != nil {
		t.Fatalf("seed workitem: %v", err)
	}
	wiID, _ := wiRes.LastInsertId()

	dRes, err := env.deps.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO dispatch (tenant_id, source_type, workitem_id, agent_id, agent_version_id, executor_id, status, attempt, idempotency_key, gmt_create, gmt_modified, is_deleted, version)
		 VALUES (?, 'WORKITEM', ?, ?, ?, ?, 'RUNNING', 1, 'idem-sec-disp-1', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, 0, 0)`,
		env.wsID, wiID, agentID, agentVerID, execID,
	)
	if err != nil {
		t.Fatalf("seed dispatch: %v", err)
	}
	dispID, _ := dRes.LastInsertId()

	// 1. H4 Regression: `awdispatch_` token minted with purpose="dispatch-mcp" authenticates /api/mcp (HTTP 200, non-empty tool list & tool call)
	rawDispJWT, err := env.deps.JWT.SignScoped(env.userID, env.wsID, "dispatch-mcp", dispID, 3600)
	if err != nil {
		t.Fatalf("SignScoped dispatch-mcp: %v", err)
	}
	dispMcpToken := "awdispatch_" + rawDispJWT

	code, listResp := env.doJSON(t, http.MethodPost, "/api/mcp", dispMcpToken, map[string]any{
		"jsonrpc": "2.0",
		"id":      101,
		"method":  "tools/list",
	})
	if code != http.StatusOK || listResp["error"] != nil {
		t.Fatalf("expected HTTP 200 for awdispatch_ tools/list, got %d %+v", code, listResp)
	}
	toolsArr := listResp["result"].(map[string]any)["tools"].([]any)
	if len(toolsArr) == 0 {
		t.Fatalf("expected non-empty tools list for awdispatch_ credential")
	}

	code, callResp := env.doJSON(t, http.MethodPost, "/api/mcp", dispMcpToken, map[string]any{
		"jsonrpc": "2.0",
		"id":      102,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "autowonder.get_workitem",
			"arguments": map[string]any{"workspaceId": env.wsID, "id": wiID},
		},
	})
	if code != http.StatusOK || callResp["error"] != nil {
		t.Fatalf("expected HTTP 200 for awdispatch_ tools/call get_workitem, got %d %+v", code, callResp)
	}

	// 2. H2 Regression: `autowonder.update_executor_launch_config` blocks shell injection in runtimeVersion & safely quotes command output
	_, issueEnv := env.doJSON(t, http.MethodPost, "/api/mcp/tokens", env.adminJWT, map[string]any{"name": "Sec Admin Token"})
	personalMcp := issueEnv["data"].(map[string]any)["token"].(string)

	_, injResp := env.doJSON(t, http.MethodPost, "/api/mcp", personalMcp, map[string]any{
		"jsonrpc": "2.0",
		"id":      201,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "autowonder.update_executor_launch_config",
			"arguments": map[string]any{
				"id":             execID,
				"version":        1,
				"clientKind":     "CLAUDE_CODE",
				"runtimeVersion": "0.3.48; calc.exe #",
			},
		},
	})
	injResMap, _ := injResp["result"].(map[string]any)
	if injResp["error"] == nil && (injResMap == nil || injResMap["isError"] != true) {
		t.Fatalf("expected shell-injection runtimeVersion to be rejected, got %+v", injResp)
	}

	posixCmd := renderExecutorCommand("http://127.0.0.1:7001", execID, "tok'$(id)", map[string]any{
		"clientKind":     "CLAUDE_CODE",
		"runtimeVersion": "0.3.48",
		"model":          "claude-sonnet-4-5",
	}, "posix", "binary", false)
	if strings.Contains(posixCmd, "'tok'$(id)'") || !strings.Contains(posixCmd, "'\\''") {
		t.Fatalf("expected POSIX single-quote escaping in renderExecutorCommand, got: %s", posixCmd)
	}
	winCmd := renderExecutorCommand("http://127.0.0.1:7001", execID, "tok$(calc)", map[string]any{
		"clientKind": "CLAUDE_CODE",
	}, "windows", "binary", false)
	if !strings.Contains(winCmd, "-EncodedCommand ") || strings.Contains(winCmd, "tok$(calc)") {
		t.Fatalf("expected PowerShell -EncodedCommand encoding in renderExecutorCommand, got: %s", winCmd)
	}

	// 3. H4 (conversation) + M2 (action plan TOCTOU) Regression:
	// Create platform conversation -> submit turn -> capture `awconversation_` token -> call `propose_platform_actions` -> fire 2 concurrent confirms!
	code, createConv := env.doJSON(t, http.MethodPost, "/api/platform/conversations", env.adminJWT, map[string]any{
		"agentId": agentID,
		"title":   "TOCTOU Test Conversation",
	})
	if code != http.StatusOK {
		t.Fatalf("create platform conversation failed (%d): %+v", code, createConv)
	}
	convID := int64(createConv["data"].(map[string]any)["id"].(float64))

	code, subTurn := env.doJSON(t, http.MethodPost, fmt.Sprintf("/api/platform/conversations/%d/turns", convID), env.adminJWT, map[string]any{
		"content": "Create a squad via action plan",
	})
	if code != http.StatusOK || !strings.HasPrefix(capturedConvMcpToken, "awconversation_") {
		t.Fatalf("expected submitTurn to emit awconversation_ token, code=%d resp=%+v tok=%q", code, subTurn, capturedConvMcpToken)
	}

	code, propResp := env.doJSON(t, http.MethodPost, "/api/mcp", capturedConvMcpToken, map[string]any{
		"jsonrpc": "2.0",
		"id":      301,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "autowonder.propose_platform_actions",
			"arguments": map[string]any{
				"actions": []map[string]any{
					{
						"tool":      "autowonder.create_squad",
						"arguments": map[string]any{"name": "AtomicSquadOnce"},
					},
				},
			},
		},
	})
	if code != http.StatusOK || propResp["error"] != nil {
		t.Fatalf("propose_platform_actions failed (%d): %+v", code, propResp)
	}
	contentArr := propResp["result"].(map[string]any)["content"].([]any)
	planText := contentArr[0].(map[string]any)["text"].(string)
	var planVO ActionPlanVO
	if err := json.Unmarshal([]byte(planText), &planVO); err != nil || planVO.ID == "" {
		t.Fatalf("unmarshal ActionPlanVO from %q: %v", planText, err)
	}

	// Fire 2 concurrent confirmations -> only 1 may execute `create_squad`!
	type resolveOutcome struct {
		code int
		body map[string]any
	}
	outCh := make(chan resolveOutcome, 2)
	for i := 0; i < 2; i++ {
		go func() {
			c, b := env.doJSON(t, http.MethodPost, fmt.Sprintf("/api/platform/conversations/%d/action-plans/%s/resolve", convID, planVO.ID), env.adminJWT, map[string]any{
				"confirm":     true,
				"payloadHash": planVO.PayloadHash,
			})
			outCh <- resolveOutcome{code: c, body: b}
		}()
	}
	r1 := <-outCh
	r2 := <-outCh
	for _, r := range []resolveOutcome{r1, r2} {
		if r.code != http.StatusOK && r.code != http.StatusConflict {
			t.Fatalf("unexpected status on concurrent action plan resolve: %d %+v", r.code, r.body)
		}
	}

	var squadCount int
	_ = env.deps.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM squad WHERE tenant_id = ? AND name = 'AtomicSquadOnce' AND is_deleted = 0`, env.wsID).Scan(&squadCount)
	if squadCount != 1 {
		t.Fatalf("expected AtomicSquadOnce to be created at most once, got count=%d", squadCount)
	}
	var stepCount int
	_ = env.deps.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM conversation_action_step WHERE plan_id = ? AND status = 'SUCCEEDED'`, planVO.ID).Scan(&stepCount)
	if stepCount != 1 {
		t.Fatalf("expected conversation_action_step to record SUCCEEDED execution once, got count=%d", stepCount)
	}
}
