package phase2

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

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/modules/phase1"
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
		Method string `json:"method"`
		Path   string `json:"path"`
	} `json:"http_routes"`
	ScheduledJobs []struct {
		ID string `json:"id"`
	} `json:"scheduled_jobs"`
}

func TestPhase2LedgerManifestParity(t *testing.T) {
	specPath := filepath.Clean("../../../../spec/phases/phase_2.json")
	raw, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatalf("read %s: %v", specPath, err)
	}
	var spec phaseSpecFile
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatalf("parse phase_2.json: %v", err)
	}
	if len(spec.HTTPRoutes) != 185 {
		t.Fatalf("expected 185 routes in phase_2.json, got %d", len(spec.HTTPRoutes))
	}
	if len(spec.ScheduledJobs) != 6 {
		t.Fatalf("expected 6 scheduled jobs in phase_2.json, got %d", len(spec.ScheduledJobs))
	}

	reg := registry.New()
	deps := &app.Deps{Config: app.DefaultConfig("http://127.0.0.1:7001")}
	Register(reg, deps)
	manifest := reg.ExportManifest()

	// Verify HTTP Routes: exact LedgerID, Method, Path, Phase == 2, zero missing, zero extras
	expectedRoutes := make(map[string]string, len(spec.HTTPRoutes))
	for _, r := range spec.HTTPRoutes {
		expectedRoutes[r.ID] = strings.ToUpper(r.Method) + " " + r.Path
	}

	seenRoutes := make(map[string]string, len(manifest.Routes))
	for _, r := range manifest.Routes {
		if r.Phase != 2 {
			t.Errorf("route %s has Phase=%d, want 2", r.LedgerID, r.Phase)
		}
		if _, dup := seenRoutes[r.LedgerID]; dup {
			t.Errorf("duplicate registered route LedgerID: %s", r.LedgerID)
		}
		gotSig := strings.ToUpper(r.Method) + " " + r.Path
		seenRoutes[r.LedgerID] = gotSig

		wantSig, ok := expectedRoutes[r.LedgerID]
		if !ok {
			t.Errorf("extra unregistered-in-spec route found: %s (%s)", r.LedgerID, gotSig)
			continue
		}
		if gotSig != wantSig {
			t.Errorf("route signature mismatch for %s: got %q, want %q", r.LedgerID, gotSig, wantSig)
		}
	}
	for id, wantSig := range expectedRoutes {
		if _, ok := seenRoutes[id]; !ok {
			t.Errorf("missing Phase 2 route: %s (%s)", id, wantSig)
		}
	}
	if len(manifest.Routes) != len(spec.HTTPRoutes) {
		t.Fatalf("route count mismatch: registered %d, spec has %d", len(manifest.Routes), len(spec.HTTPRoutes))
	}

	// Verify Scheduled Jobs: exact LedgerID, Phase == 2, zero missing, zero extras
	expectedJobs := make(map[string]bool, len(spec.ScheduledJobs))
	for _, j := range spec.ScheduledJobs {
		expectedJobs[j.ID] = true
	}
	seenJobs := make(map[string]bool, len(manifest.ScheduledJobs))
	for _, j := range manifest.ScheduledJobs {
		if j.Phase != 2 {
			t.Errorf("job %s has Phase=%d, want 2", j.LedgerID, j.Phase)
		}
		if seenJobs[j.LedgerID] {
			t.Errorf("duplicate registered job LedgerID: %s", j.LedgerID)
		}
		seenJobs[j.LedgerID] = true
		if !expectedJobs[j.LedgerID] {
			t.Errorf("extra job not in phase_2.json: %s", j.LedgerID)
		}
	}
	for id := range expectedJobs {
		if !seenJobs[id] {
			t.Errorf("missing Phase 2 scheduled job: %s", id)
		}
	}
	if len(manifest.ScheduledJobs) != len(spec.ScheduledJobs) {
		t.Fatalf("job count mismatch: registered %d, spec has %d", len(manifest.ScheduledJobs), len(spec.ScheduledJobs))
	}
}

func setupPhase2TestServer(t *testing.T) (*httptest.Server, *app.Deps) {
	t.Helper()
	store, err := db.OpenSQLite("file:" + filepath.ToSlash(t.TempDir()) + "/p2.db")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.MigrateAndSeed(context.Background()); err != nil {
		t.Fatalf("migrate and seed: %v", err)
	}
	mk, err := crypto.GenerateMasterKeyBase64()
	if err != nil {
		t.Fatalf("generate master key: %v", err)
	}
	sc, err := crypto.NewSecretCrypto(mk)
	if err != nil {
		t.Fatalf("new secret crypto: %v", err)
	}
	js, err := jwt.NewService("phase2-test-jwt-secret-key-32bytes-minimum!", 7200, 31536000)
	if err != nil {
		t.Fatalf("new jwt service: %v", err)
	}
	st, err := storage.NewLocalSigV4Storage(t.TempDir()+"/s3", "http://127.0.0.1:7001", "ak", "sk")
	if err != nil {
		t.Fatalf("new storage: %v", err)
	}
	deps := &app.Deps{
		Config:  app.DefaultConfig("http://127.0.0.1:7001"),
		Store:   store,
		KV:      kv.NewMemoryStore(),
		Storage: st,
		Crypto:  sc,
		JWT:     js,
	}
	reg := registry.New()
	phase1.Register(reg, deps)
	Register(reg, deps)
	srv := httptest.NewServer(reg.Handler())
	t.Cleanup(srv.Close)
	return srv, deps
}

func doJSONReq(t *testing.T, method, url, token string, body any) (int, map[string]any) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("new request %s %s: %v", method, url, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request %s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func buildHookZipBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	hookYAML := strings.Join([]string{
		`schemaVersion: "autowonder.hook.v1"`,
		`name: "pre-push-lint"`,
		`version: "1.0.0"`,
		`trigger: "beforePush"`,
		`command: "./run.sh"`,
		`description: "Run lint checks before git push"`,
		"",
	}, "\n")

	f1, err := zw.Create("wrapper-dir/hook.yaml")
	if err != nil {
		t.Fatalf("zip create hook.yaml: %v", err)
	}
	_, _ = f1.Write([]byte(hookYAML))

	f2, err := zw.Create("wrapper-dir/run.sh")
	if err != nil {
		t.Fatalf("zip create run.sh: %v", err)
	}
	_, _ = f2.Write([]byte("#!/bin/sh\necho 'lint ok'\n"))

	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestPhase2FullLifecycleIntegration(t *testing.T) {
	srv, deps := setupPhase2TestServer(t)

	// -------------------------------------------------------------------------
	// 1. Register user, create workspace, switch, soft-delete, recycle-bin, restore
	// -------------------------------------------------------------------------
	code, regResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/auth/register", "", map[string]any{
		"username": "alice",
		"password": "password123",
		"email":    "alice@example.com",
		"nickname": "Alice",
	})
	if code != 200 || regResp["success"] != true {
		t.Fatalf("register alice failed: %d %+v", code, regResp)
	}

	code, loginResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]any{
		"username": "alice",
		"password": "password123",
	})
	if code != 200 || loginResp["success"] != true {
		t.Fatalf("login alice failed: %d %+v", code, loginResp)
	}
	baseToken := loginResp["data"].(map[string]any)["accessToken"].(string)

	code, wsCreateResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/workspaces", baseToken, map[string]any{
		"name":        "Alpha Space",
		"description": "Primary engineering workspace",
	})
	if code != 200 || wsCreateResp["success"] != true {
		t.Fatalf("create workspace failed: %d %+v", code, wsCreateResp)
	}
	wsID := int64(wsCreateResp["data"].(map[string]any)["id"].(float64))

	// Switch into Alpha Space
	code, swResp := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/workspaces/%d/switch", srv.URL, wsID), baseToken, nil)
	if code != 200 || swResp["success"] != true {
		t.Fatalf("switch workspace failed: %d %+v", code, swResp)
	}
	wsToken := swResp["data"].(map[string]any)["accessToken"].(string)

	// Verify workspace guide forward-only progression
	code, guideGet := doJSONReq(t, http.MethodGet, srv.URL+"/api/workspace-guide", wsToken, nil)
	if code != 200 || guideGet["success"] != true || guideGet["data"].(map[string]any)["eligible"] != true {
		t.Fatalf("workspace guide get failed: %d %+v", code, guideGet)
	}
	code, guideAdv := doJSONReq(t, http.MethodPut, srv.URL+"/api/workspace-guide", wsToken, map[string]any{
		"status":  "IN_PROGRESS",
		"stage":   2,
		"substep": 1,
		"version": 0,
	})
	if code != 200 || guideAdv["success"] != true {
		t.Fatalf("workspace guide advance failed: %d %+v", code, guideAdv)
	}

	// Delete Alpha Space -> inspect recycle-bin -> restore -> re-switch
	code, delWsResp := doJSONReq(t, http.MethodDelete, fmt.Sprintf("%s/api/workspaces/%d", srv.URL, wsID), baseToken, nil)
	if code != 200 || delWsResp["success"] != true {
		t.Fatalf("delete workspace failed: %d %+v", code, delWsResp)
	}

	code, rbResp := doJSONReq(t, http.MethodGet, srv.URL+"/api/workspaces/recycle-bin", baseToken, nil)
	if code != 200 || rbResp["success"] != true {
		t.Fatalf("recycle-bin list failed: %d %+v", code, rbResp)
	}
	rbList := rbResp["data"].(map[string]any)["list"].([]any)
	if len(rbList) != 1 || rbList[0].(map[string]any)["restorable"] != true {
		t.Fatalf("expected 1 restorable workspace in recycle-bin, got %+v", rbList)
	}

	code, restoreResp := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/workspaces/%d/restore", srv.URL, wsID), baseToken, map[string]any{})
	if code != 200 || restoreResp["success"] != true {
		t.Fatalf("restore workspace failed: %d %+v", code, restoreResp)
	}

	code, swResp2 := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/workspaces/%d/switch", srv.URL, wsID), baseToken, nil)
	if code != 200 || swResp2["success"] != true {
		t.Fatalf("re-switch after restore failed: %d %+v", code, swResp2)
	}
	wsToken = swResp2["data"].(map[string]any)["accessToken"].(string)

	// Create second workspace Beta Space for cross-workspace squad copy later
	code, wsBetaResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/workspaces", baseToken, map[string]any{
		"name":        "Beta Space",
		"description": "Target workspace for squad copy",
	})
	if code != 200 || wsBetaResp["success"] != true {
		t.Fatalf("create Beta Space failed: %d %+v", code, wsBetaResp)
	}
	betaWSID := int64(wsBetaResp["data"].(map[string]any)["id"].(float64))

	// -------------------------------------------------------------------------
	// 2. Category tree CRUD (path formatting, cycle check 34005, max depth 5 34006)
	// -------------------------------------------------------------------------
	code, catRootResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/categories", wsToken, map[string]any{
		"name":        "Engineering",
		"description": "Engineering capabilities",
	})
	if code != 200 || catRootResp["success"] != true {
		t.Fatalf("create root category failed: %d %+v", code, catRootResp)
	}
	rootCatID := int64(catRootResp["data"].(map[string]any)["id"].(float64))

	code, catChildResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/categories", wsToken, map[string]any{
		"parentId": rootCatID,
		"name":     "Git Hooks",
	})
	if code != 200 || catChildResp["success"] != true {
		t.Fatalf("create child category failed: %d %+v", code, catChildResp)
	}
	childCatData := catChildResp["data"].(map[string]any)
	childCatID := int64(childCatData["id"].(float64))
	if childCatData["path"] != "Engineering → Git Hooks" {
		t.Fatalf("unexpected category path: got %v, want %q", childCatData["path"], "Engineering → Git Hooks")
	}

	// Cycle move check: moving root under child must fail with 34005
	_, cycleResp := doJSONReq(t, http.MethodPut, fmt.Sprintf("%s/api/categories/%d", srv.URL, rootCatID), wsToken, map[string]any{
		"parentId": childCatID,
	})
	if cycleResp["code"] != "34005" {
		t.Fatalf("expected cycle move error 34005, got %+v", cycleResp)
	}

	// Depth check: create depth 3, 4, 5 and assert depth 6 fails with 34006
	curParent := childCatID
	for d := 3; d <= 5; d++ {
		_, dResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/categories", wsToken, map[string]any{
			"parentId": curParent,
			"name":     fmt.Sprintf("Level-%d", d),
		})
		if dResp["success"] != true {
			t.Fatalf("create depth %d failed: %+v", d, dResp)
		}
		curParent = int64(dResp["data"].(map[string]any)["id"].(float64))
	}
	_, depth6Resp := doJSONReq(t, http.MethodPost, srv.URL+"/api/categories", wsToken, map[string]any{
		"parentId": curParent,
		"name":     "Level-6-TooDeep",
	})
	if depth6Resp["code"] != "34006" {
		t.Fatalf("expected depth exceeded 34006, got %+v", depth6Resp)
	}

	// -------------------------------------------------------------------------
	// 3. EnvironmentVariable encryption, masking, and reserved name check (33003)
	// -------------------------------------------------------------------------
	_, reservedEnvResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/environment-variables", wsToken, map[string]any{
		"name":  "AUTOWONDER_INTERNAL_KEY",
		"value": "forbidden",
	})
	if reservedEnvResp["code"] != "33003" {
		t.Fatalf("expected reserved env var 33003, got %+v", reservedEnvResp)
	}

	secretPlain := "ghp_super_secret_token_987654321"
	code, envCreateResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/environment-variables", wsToken, map[string]any{
		"name":        "GITHUB_API_TOKEN",
		"value":       secretPlain,
		"description": "CI GitHub token",
	})
	if code != 200 || envCreateResp["success"] != true {
		t.Fatalf("create env var failed: %d %+v", code, envCreateResp)
	}
	envData := envCreateResp["data"].(map[string]any)
	envID := int64(envData["id"].(float64))
	if envData["value"] != "**" {
		t.Fatalf("expected masked env var value '**', got %v", envData["value"])
	}

	var storedCredRef string
	if err := deps.Store.DB.QueryRow(`SELECT credential_ref FROM environment_variable WHERE id = ?`, envID).Scan(&storedCredRef); err != nil {
		t.Fatalf("query stored credential_ref: %v", err)
	}
	if !strings.HasPrefix(storedCredRef, "enc:v1:") {
		t.Fatalf("expected AES-GCM encrypted credential_ref 'enc:v1:...', got %q", storedCredRef)
	}
	decryptedPlain, err := deps.Crypto.Decrypt(storedCredRef)
	if err != nil || decryptedPlain != secretPlain {
		t.Fatalf("decrypt mismatch: err=%v got=%q want=%q", err, decryptedPlain, secretPlain)
	}

	// -------------------------------------------------------------------------
	// 4. Skill hook.yaml ZIP package upload, file read, category bind, and download
	// -------------------------------------------------------------------------
	zipBytes := buildHookZipBytes(t)
	var mpBuf bytes.Buffer
	mpWriter := multipart.NewWriter(&mpBuf)
	_ = mpWriter.WriteField("type", "HOOK")
	fw, err := mpWriter.CreateFormFile("file", "pre-push-lint.zip")
	if err != nil {
		t.Fatalf("create multipart file: %v", err)
	}
	_, _ = fw.Write(zipBytes)
	_ = mpWriter.Close()

	upReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/skills/package", &mpBuf)
	upReq.Header.Set("Content-Type", mpWriter.FormDataContentType())
	upReq.Header.Set("Authorization", "Bearer "+wsToken)
	upResp, err := http.DefaultClient.Do(upReq)
	if err != nil {
		t.Fatalf("upload hook package: %v", err)
	}
	var upEnv map[string]any
	_ = json.NewDecoder(upResp.Body).Decode(&upEnv)
	_ = upResp.Body.Close()
	if upResp.StatusCode != 200 || upEnv["success"] != true {
		t.Fatalf("upload hook skill failed: %d %+v", upResp.StatusCode, upEnv)
	}
	skillData := upEnv["data"].(map[string]any)
	skillID := int64(skillData["id"].(float64))
	if skillData["name"] != "pre-push-lint" || skillData["type"] != "HOOK" {
		t.Fatalf("unexpected uploaded hook skill metadata: %+v", skillData)
	}

	// Bind hook skill to childCatID and verify deleting childCatID is blocked with 34004
	code, setCatResp := doJSONReq(t, http.MethodPut, fmt.Sprintf("%s/api/skills/%d/category", srv.URL, skillID), wsToken, map[string]any{
		"categoryId": childCatID,
	})
	if code != 200 || setCatResp["success"] != true {
		t.Fatalf("set skill category failed: %d %+v", code, setCatResp)
	}

	// Read hook.yaml from uploaded package (verifying wrapper directory was stripped)
	code, pkgFileResp := doJSONReq(t, http.MethodGet, fmt.Sprintf("%s/api/skills/%d/package/file?path=hook.yaml", srv.URL, skillID), wsToken, nil)
	if code != 200 || pkgFileResp["success"] != true {
		t.Fatalf("read package hook.yaml failed: %d %+v", code, pkgFileResp)
	}
	fileContent := pkgFileResp["data"].(map[string]any)["content"].(string)
	if !strings.Contains(fileContent, "autowonder.hook.v1") {
		t.Fatalf("unexpected hook.yaml content: %q", fileContent)
	}

	// Download binary ZIP package
	dlReq, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/api/skills/%d/package/download", srv.URL, skillID), nil)
	dlReq.Header.Set("Authorization", "Bearer "+wsToken)
	dlResp, err := http.DefaultClient.Do(dlReq)
	if err != nil {
		t.Fatalf("download skill package: %v", err)
	}
	dlBytes, _ := io.ReadAll(dlResp.Body)
	_ = dlResp.Body.Close()
	if dlResp.StatusCode != 200 || dlResp.Header.Get("Content-Type") != "application/zip" || !bytes.Equal(dlBytes, zipBytes) {
		t.Fatalf("download mismatch: status=%d ct=%q len=%d wantLen=%d", dlResp.StatusCode, dlResp.Header.Get("Content-Type"), len(dlBytes), len(zipBytes))
	}

	// -------------------------------------------------------------------------
	// 5. Memory Store & Topic atomic creation (`manual_*.md` + `MEMORY.md` index)
	// -------------------------------------------------------------------------
	code, topicCreateResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/memory-stores/topics", wsToken, map[string]any{
		"scope":    "ORG",
		"ownerRef": 0,
		"topic": map[string]any{
			"title":       "Go API Conventions",
			"type":        "reference",
			"description": "Use camelCase fields across all JSON payloads",
			"contentMd":   "All external request/response JSON fields must be camelCase.",
		},
	})
	if code != 200 || topicCreateResp["success"] != true {
		t.Fatalf("create memory topic failed: %d %+v", code, topicCreateResp)
	}
	topicDoc := topicCreateResp["data"].(map[string]any)
	storeID := int64(topicDoc["storeId"].(float64))
	topicPath := topicDoc["path"].(string)

	code, docsResp := doJSONReq(t, http.MethodGet, fmt.Sprintf("%s/api/memory-stores/%d/documents", srv.URL, storeID), wsToken, nil)
	if code != 200 || docsResp["success"] != true {
		t.Fatalf("list memory store documents failed: %d %+v", code, docsResp)
	}
	docsList := docsResp["data"].([]any)
	if len(docsList) != 2 {
		t.Fatalf("expected 2 documents (MEMORY.md + topic), got %d: %+v", len(docsList), docsList)
	}
	indexDoc := docsList[0].(map[string]any)
	if indexDoc["path"] != "MEMORY.md" || !strings.Contains(indexDoc["contentMd"].(string), topicPath) {
		t.Fatalf("expected MEMORY.md index to reference %s, got %+v", topicPath, indexDoc)
	}

	// -------------------------------------------------------------------------
	// 6. StatusTemplate + SDLC create -> add steps -> reorder -> enable
	// -------------------------------------------------------------------------
	code, stListResp := doJSONReq(t, http.MethodGet, srv.URL+"/api/status-templates", wsToken, nil)
	if code != 200 || stListResp["success"] != true || len(stListResp["data"].([]any)) < 3 {
		t.Fatalf("expected >=3 seeded status templates, got %d %+v", code, stListResp)
	}

	code, sdlcCreateResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/sdlcs", wsToken, map[string]any{
		"name":        "Standard Go Feature Flow",
		"description": "Plan, implement, and test",
		"workType":    "REQ",
	})
	if code != 200 || sdlcCreateResp["success"] != true {
		t.Fatalf("create sdlc failed: %d %+v", code, sdlcCreateResp)
	}
	sdlcID := int64(sdlcCreateResp["data"].(map[string]any)["id"].(float64))

	// Enabling with zero steps must fail with 16004
	_, emptyEnableResp := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/sdlcs/%d/enable", srv.URL, sdlcID), wsToken, nil)
	if emptyEnableResp["code"] != "16004" {
		t.Fatalf("expected 16004 when enabling SDLC with 0 steps, got %+v", emptyEnableResp)
	}

	_, step1Resp := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/sdlcs/%d/steps", srv.URL, sdlcID), wsToken, map[string]any{
		"name":          "Write Tests",
		"kind":          "AGENT_EXEC",
		"instructionMd": "Run go test",
	})
	step1ID := int64(step1Resp["data"].(map[string]any)["id"].(float64))

	_, step2Resp := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/sdlcs/%d/steps", srv.URL, sdlcID), wsToken, map[string]any{
		"name":          "Design & Implement",
		"kind":          "AGENT_EXEC",
		"instructionMd": "Write implementation first",
	})
	step2ID := int64(step2Resp["data"].(map[string]any)["id"].(float64))

	// Reorder so step2 comes before step1
	code, reorderResp := doJSONReq(t, http.MethodPut, fmt.Sprintf("%s/api/sdlcs/%d/steps/reorder", srv.URL, sdlcID), wsToken, map[string]any{
		"stepIds": []int64{step2ID, step1ID},
	})
	if code != 200 || reorderResp["success"] != true {
		t.Fatalf("reorder sdlc steps failed: %d %+v", code, reorderResp)
	}

	code, enableResp := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/sdlcs/%d/enable", srv.URL, sdlcID), wsToken, nil)
	if code != 200 || enableResp["success"] != true {
		t.Fatalf("enable sdlc failed: %d %+v", code, enableResp)
	}
	enabledSdlc := enableResp["data"].(map[string]any)
	if enabledSdlc["status"] != "ENABLED" || int64(enabledSdlc["entryStepId"].(float64)) != step2ID {
		t.Fatalf("expected ENABLED sdlc with entryStepId=%d, got %+v", step2ID, enabledSdlc)
	}

	// -------------------------------------------------------------------------
	// 7. SquadTemplate list -> detail -> apply -> workflow generation
	// -------------------------------------------------------------------------
	code, tplListResp := doJSONReq(t, http.MethodGet, srv.URL+"/api/squad-templates", wsToken, nil)
	if code != 200 || tplListResp["success"] != true {
		t.Fatalf("list squad templates failed: %d %+v", code, tplListResp)
	}
	tpls := tplListResp["data"].([]any)
	if len(tpls) == 0 {
		t.Fatalf("expected seeded community squad templates, got 0")
	}
	firstTplID := int64(tpls[0].(map[string]any)["id"].(float64))

	code, tplDetailResp := doJSONReq(t, http.MethodGet, fmt.Sprintf("%s/api/squad-templates/%d", srv.URL, firstTplID), wsToken, nil)
	if code != 200 || tplDetailResp["success"] != true {
		t.Fatalf("squad template detail failed: %d %+v", code, tplDetailResp)
	}

	code, applyResp := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/squad-templates/%d/apply", srv.URL, firstTplID), wsToken, nil)
	if code != 200 || applyResp["success"] != true {
		t.Fatalf("apply squad template failed: %d %+v", code, applyResp)
	}
	appliedData := applyResp["data"].(map[string]any)
	appliedSquadID := int64(appliedData["squadId"].(float64))
	appliedAgents := appliedData["agents"].([]any)
	if appliedSquadID <= 0 || len(appliedAgents) == 0 {
		t.Fatalf("expected non-empty squad and agents from template apply, got %+v", appliedData)
	}

	code, wfGenResp := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/squads/%d/workflow/generations", srv.URL, appliedSquadID), wsToken, map[string]any{})
	if code != 200 || wfGenResp["success"] != true || wfGenResp["data"].(map[string]any)["status"] != "READY" {
		t.Fatalf("squad workflow generation failed: %d %+v", code, wfGenResp)
	}

	// -------------------------------------------------------------------------
	// 8. Agent lifecycle: create (DRAFT v1) -> bindings & tags -> submit -> approve (ONLINE)
	//    -> editConfig (clones v2 DRAFT via ensureDraft) -> offline -> online -> squad copy
	// -------------------------------------------------------------------------
	code, repoResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/repos", wsToken, map[string]any{
		"name":          "autowonder-go",
		"url":           "https://example.com/org/autowonder-go.git",
		"defaultBranch": "main",
	})
	if code != 200 || repoResp["success"] != true {
		t.Fatalf("create repo failed: %d %+v", code, repoResp)
	}
	repoID := int64(repoResp["data"].(map[string]any)["id"].(float64))

	code, memResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/memories", wsToken, map[string]any{
		"scope":     "ORG",
		"type":      "KNOWLEDGE",
		"title":     "Architecture Overview",
		"contentMd": "Modular monolith in Go.",
	})
	if code != 200 || memResp["success"] != true {
		t.Fatalf("create legacy memory failed: %d %+v", code, memResp)
	}
	memID := int64(memResp["data"].(map[string]any)["id"].(float64))

	code, agCreateResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/agents", wsToken, map[string]any{
		"name":               "Go Backend Engineer",
		"roleName":           "Backend Engineer",
		"roleCode":           "go_backend_dev",
		"businessBackground": "Core Go service development",
		"responsibilities":   "Implement endpoints and unit tests",
		"sdlcId":             sdlcID,
	})
	if code != 200 || agCreateResp["success"] != true {
		t.Fatalf("create agent failed: %d %+v", code, agCreateResp)
	}
	agentData := agCreateResp["data"].(map[string]any)
	agentID := int64(agentData["id"].(float64))
	if agentData["status"] != "DRAFT" {
		t.Fatalf("expected initial agent status DRAFT, got %v", agentData["status"])
	}

	// Update tags (REQ_CLARIFY + custom tag)
	code, tagResp := doJSONReq(t, http.MethodPut, fmt.Sprintf("%s/api/agents/%d/tags", srv.URL, agentID), wsToken, map[string]any{
		"systemTags": []string{"REQ_CLARIFY"},
		"customTags": []string{"golang"},
	})
	if code != 200 || tagResp["success"] != true {
		t.Fatalf("update agent tags failed: %d %+v", code, tagResp)
	}

	// Bind repo, skill, memory, and environment variable to v1 draft
	if c, r := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/agents/%d/repos", srv.URL, agentID), wsToken, map[string]any{"repoId": repoID, "permLevel": "WRITE"}); c != 200 || r["success"] != true {
		t.Fatalf("bind repo failed: %d %+v", c, r)
	}
	if c, r := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/agents/%d/skills", srv.URL, agentID), wsToken, map[string]any{"skillId": skillID}); c != 200 || r["success"] != true {
		t.Fatalf("bind skill failed: %d %+v", c, r)
	}
	if c, r := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/agents/%d/memories", srv.URL, agentID), wsToken, map[string]any{"memoryId": memID, "source": "MANUAL"}); c != 200 || r["success"] != true {
		t.Fatalf("bind memory failed: %d %+v", c, r)
	}
	if c, r := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/agents/%d/environment-variables/%d", srv.URL, agentID, envID), wsToken, nil); c != 200 || r["success"] != true {
		t.Fatalf("bind env var failed: %d %+v", c, r)
	}

	// Submit v1 -> PENDING
	code, subResp := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/agents/%d/submit", srv.URL, agentID), wsToken, map[string]any{
		"note": "Initial v1 release",
	})
	if code != 200 || subResp["success"] != true || subResp["data"].(map[string]any)["status"] != "PENDING" {
		t.Fatalf("submit agent failed: %d %+v", code, subResp)
	}

	// Approve v1 -> ONLINE
	code, appResp := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/agents/%d/approve", srv.URL, agentID), wsToken, map[string]any{
		"comment": "LGTM",
	})
	if code != 200 || appResp["success"] != true {
		t.Fatalf("approve agent failed: %d %+v", code, appResp)
	}
	approvedAgent := appResp["data"].(map[string]any)
	if approvedAgent["status"] != "ONLINE" || approvedAgent["onlineVersionId"] == nil || approvedAgent["editingVersionId"] != nil {
		t.Fatalf("expected ONLINE agent with onlineVersionId set and editingVersionId nil, got %+v", approvedAgent)
	}

	// Edit config while ONLINE -> ensureDraft must clone v2 DRAFT with all 4 bindings preserved
	code, editCfgResp := doJSONReq(t, http.MethodPut, fmt.Sprintf("%s/api/agents/%d/config", srv.URL, agentID), wsToken, map[string]any{
		"responsibilities": "Implement endpoints, unit tests, and benchmarks",
	})
	if code != 200 || editCfgResp["success"] != true {
		t.Fatalf("editConfig failed: %d %+v", code, editCfgResp)
	}
	v2Data := editCfgResp["data"].(map[string]any)
	if int(v2Data["versionNo"].(float64)) != 2 || v2Data["status"] != "DRAFT" {
		t.Fatalf("expected cloned v2 DRAFT, got %+v", v2Data)
	}
	if len(v2Data["repoPerms"].([]any)) != 1 || len(v2Data["skills"].([]any)) != 1 ||
		len(v2Data["memoryRefs"].([]any)) != 1 || len(v2Data["environmentVariables"].([]any)) != 1 {
		t.Fatalf("expected v2 clone to preserve all 4 subtable bindings, got %+v", v2Data)
	}

	// Offline -> Online lifecycle
	code, offResp := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/agents/%d/offline", srv.URL, agentID), wsToken, nil)
	if code != 200 || offResp["success"] != true || offResp["data"].(map[string]any)["status"] != "OFFLINE" {
		t.Fatalf("offline agent failed: %d %+v", code, offResp)
	}
	code, onResp := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/agents/%d/online", srv.URL, agentID), wsToken, nil)
	if code != 200 || onResp["success"] != true || onResp["data"].(map[string]any)["status"] != "ONLINE" {
		t.Fatalf("online agent failed: %d %+v", code, onResp)
	}

	// Create custom squad, add agent, copy-check, and copy to Beta Space
	code, sqCreateResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/squads", wsToken, map[string]any{
		"name":        "Core Go Squad",
		"description": "Backend delivery squad",
	})
	if code != 200 || sqCreateResp["success"] != true {
		t.Fatalf("create squad failed: %d %+v", code, sqCreateResp)
	}
	customSquadID := int64(sqCreateResp["data"].(map[string]any)["id"].(float64))

	code, addMemResp := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/squads/%d/members", srv.URL, customSquadID), wsToken, map[string]any{
		"agentIds": []int64{agentID},
	})
	if code != 200 || addMemResp["success"] != true {
		t.Fatalf("add squad member failed: %d %+v", code, addMemResp)
	}

	code, copyChkResp := doJSONReq(t, http.MethodGet, fmt.Sprintf("%s/api/squads/%d/copy-check", srv.URL, customSquadID), wsToken, nil)
	if code != 200 || copyChkResp["success"] != true || copyChkResp["data"].(map[string]any)["eligible"] != true {
		t.Fatalf("squad copy-check failed: %d %+v", code, copyChkResp)
	}

	code, copyResp := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/squads/%d/copy", srv.URL, customSquadID), wsToken, map[string]any{
		"requestId":          "copy-req-alpha-to-beta-001",
		"targetWorkspaceIds": []int64{betaWSID},
	})
	if code != 200 || copyResp["success"] != true {
		t.Fatalf("squad copy failed: %d %+v", code, copyResp)
	}
	copyResults := copyResp["data"].(map[string]any)["results"].([]any)
	if len(copyResults) != 1 || copyResults[0].(map[string]any)["success"] != true {
		t.Fatalf("expected squad copy into Beta Space to succeed, got %+v", copyResults)
	}

	// Execute all 6 scheduled job sweeps against live SQLite DB
	ctx := context.Background()
	for name, fn := range map[string]func(context.Context, *app.Deps) error{
		JobFrontendProjectProbeScheduler:     RunFrontendProjectProbeSweep,
		JobLegacyMemoryMigrationTask:         RunLegacyMemoryMigrationSweep,
		JobMemoryImportLifecycleTask:         RunMemoryImportLifecycleSweep,
		JobSquadWorkflowRecoveryTask:         RunSquadWorkflowRecoverySweep,
		JobWorkspaceBackgroundGovernanceTask: RunWorkspaceBackgroundGovernanceSweep,
		JobWorkspaceCleanupTask:              RunWorkspaceCleanupSweep,
	} {
		if err := fn(ctx, deps); err != nil {
			t.Fatalf("scheduled job sweep %s failed: %v", name, err)
		}
	}
}

func TestPhase2AccessControlDaemonMemoryMcpSecretsAndRetiredProbes(t *testing.T) {
	srv, deps := setupPhase2TestServer(t)

	// Register admin alice and second user bob
	_, _ = doJSONReq(t, http.MethodPost, srv.URL+"/api/auth/register", "", map[string]any{
		"username": "alice", "password": "password123", "email": "alice@example.com",
	})
	_, aliceLogin := doJSONReq(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]any{
		"username": "alice", "password": "password123",
	})
	aliceBase := aliceLogin["data"].(map[string]any)["accessToken"].(string)

	_, _ = doJSONReq(t, http.MethodPost, srv.URL+"/api/auth/register", "", map[string]any{
		"username": "bob", "password": "password123", "email": "bob@example.com",
	})
	_, bobLogin := doJSONReq(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]any{
		"username": "bob", "password": "password123",
	})
	bobBase := bobLogin["data"].(map[string]any)["accessToken"].(string)

	// Alice creates workspace and switches
	_, wsResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/workspaces", aliceBase, map[string]any{
		"name": "Security Space",
	})
	wsID := int64(wsResp["data"].(map[string]any)["id"].(float64))
	_, swAlice := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/workspaces/%d/switch", srv.URL, wsID), aliceBase, nil)
	aliceWS := swAlice["data"].(map[string]any)["accessToken"].(string)

	// Bob submits access request -> Alice creates custom role with readOnlyDomains=["CATEGORY"] -> approves Bob with custom role
	code, accReq := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/workspaces/%d/access-requests", srv.URL, wsID), bobBase, map[string]any{
		"requestedLevel": "READ_WRITE",
	})
	if code != 200 || accReq["success"] != true {
		t.Fatalf("bob submit access request failed: %d %+v", code, accReq)
	}
	accReqID := int64(accReq["data"].(map[string]any)["id"].(float64))

	code, roleCreate := doJSONReq(t, http.MethodPost, srv.URL+"/api/workspaces/current/roles", aliceWS, map[string]any{
		"name":            "Restricted Dev",
		"readOnlyDomains": []string{"CATEGORY"},
	})
	if code != 200 || roleCreate["success"] != true {
		t.Fatalf("create custom role failed: %d %+v", code, roleCreate)
	}
	customRoleID := int64(roleCreate["data"].(map[string]any)["id"].(float64))

	code, appAcc := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/workspaces/current/access-requests/%d/approve", srv.URL, accReqID), aliceWS, map[string]any{
		"roleId": customRoleID,
	})
	if code != 200 || appAcc["success"] != true {
		t.Fatalf("approve bob access request failed: %d %+v", code, appAcc)
	}

	_, swBob := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/workspaces/%d/switch", srv.URL, wsID), bobBase, nil)
	bobWS := swBob["data"].(map[string]any)["accessToken"].(string)

	// Bob can read categories, but creating a category is blocked by readOnlyDomains (403 / 12008)
	code, bobCatRead := doJSONReq(t, http.MethodGet, srv.URL+"/api/categories", bobWS, nil)
	if code != 200 || bobCatRead["success"] != true {
		t.Fatalf("bob category read failed: %d %+v", code, bobCatRead)
	}
	code, bobCatWrite := doJSONReq(t, http.MethodPost, srv.URL+"/api/categories", bobWS, map[string]any{"name": "Blocked"})
	if code != 403 || bobCatWrite["code"] != "12008" {
		t.Fatalf("expected 403 / 12008 on restricted domain write, got %d %+v", code, bobCatWrite)
	}

	// Browser MCP skill creation & category delete-in-use (34004)
	code, brSkillResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/skills/browser", aliceWS, map[string]any{
		"name":  "playwright-mcp",
		"url":   "http://127.0.0.1:8931/mcp",
		"token": "secret-browser-token",
	})
	if code != 200 || brSkillResp["success"] != true {
		t.Fatalf("create browser skill failed: %d %+v", code, brSkillResp)
	}
	brData := brSkillResp["data"].(map[string]any)
	brCatID := int64(brData["categoryId"].(float64))
	maskedSpec := brData["installSpec"].(string)
	if strings.Contains(maskedSpec, "secret-browser-token") || strings.Contains(maskedSpec, "enc:v1:") || !strings.Contains(maskedSpec, `"secret":true`) {
		t.Fatalf("expected MCP installSpec secretRef to be masked on read, got %s", maskedSpec)
	}

	// Deleting browser-use category while playwright-mcp is bound must return 34004
	_, delInUseCat := doJSONReq(t, http.MethodDelete, fmt.Sprintf("%s/api/categories/%d", srv.URL, brCatID), aliceWS, nil)
	if delInUseCat["code"] != "34004" {
		t.Fatalf("expected category delete-in-use 34004, got %+v", delInUseCat)
	}

	// Frontend project retired discover endpoint must return 400 / 10001
	code, fpDisc := doJSONReq(t, http.MethodPost, srv.URL+"/api/repos/frontend-projects/discover", aliceWS, map[string]any{})
	if code != 400 || fpDisc["code"] != "10001" {
		t.Fatalf("expected retired frontend discover 400 / 10001, got %d %+v", code, fpDisc)
	}

	// Daemon memory runtime snapshot & mutate with awdispatch_ scoped JWT
	var chiefAgentID int64
	_ = deps.Store.DB.QueryRow(`SELECT id FROM agent WHERE tenant_id = ? AND kind = 'PLATFORM' LIMIT 1`, wsID).Scan(&chiefAgentID)
	dRes, err := deps.Store.DB.Exec(
		`INSERT INTO dispatch (tenant_id, source_type, workitem_id, agent_id, status, attempt, idempotency_key, is_deleted, version) VALUES (?, 'PLATFORM', 0, ?, 'RUNNING', 1, 'PLATFORM:0:1', 0, 0)`,
		wsID, chiefAgentID,
	)
	if err != nil {
		t.Fatalf("insert test dispatch: %v", err)
	}
	dispatchID, _ := dRes.LastInsertId()
	scopedJWT, err := deps.JWT.SignScoped(1, wsID, "dispatch-mcp", dispatchID, 3600)
	if err != nil {
		t.Fatalf("sign dispatch token: %v", err)
	}
	daemonToken := "awdispatch_" + scopedJWT

	// Create agent memory store and mutate via daemon endpoint
	_, agStoreResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/memory-stores", aliceWS, map[string]any{
		"scope":    "AGENT",
		"ownerRef": chiefAgentID,
	})
	agStoreID := int64(agStoreResp["data"].(map[string]any)["id"].(float64))

	code, dmMut := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/daemon/dispatches/%d/memory/mutations", srv.URL, dispatchID), daemonToken, map[string]any{
		"storeId":        agStoreID,
		"operation":      "CREATE",
		"path":           "MEMORY.md",
		"contentMd":      "# Chief Memory\n\n- Always verify tests\n",
		"idempotencyKey": "daemon-mut-1",
	})
	if code != 200 || int64(dmMut["storeRevision"].(float64)) < 1 {
		t.Fatalf("daemon memory mutate failed: %d %+v", code, dmMut)
	}

	code, dmSnap := doJSONReq(t, http.MethodGet, fmt.Sprintf("%s/api/daemon/dispatches/%d/memory/snapshot", srv.URL, dispatchID), daemonToken, nil)
	if code != 200 || len(dmSnap["stores"].([]any)) == 0 {
		t.Fatalf("daemon memory snapshot failed: %d %+v", code, dmSnap)
	}
}

func TestPhase2SquadWorkflowMultiRoleBranchesReworkRepairAndFailureRecovery(t *testing.T) {
	srv, deps := setupPhase2TestServer(t)
	t.Cleanup(func() { SetSquadWorkflowCandidateHook(nil) })

	_, _ = doJSONReq(t, http.MethodPost, srv.URL+"/api/auth/register", "", map[string]any{
		"username": "wfadmin",
		"password": "password123",
		"email":    "wfadmin@example.com",
		"nickname": "Workflow Admin",
	})
	_, loginResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]any{
		"username": "wfadmin",
		"password": "password123",
	})
	baseTok := loginResp["data"].(map[string]any)["accessToken"].(string)
	_, wsResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/workspaces", baseTok, map[string]any{
		"name":        "Workflow Lab",
		"description": "Multi-role workflow test",
	})
	wsID := int64(wsResp["data"].(map[string]any)["id"].(float64))
	_, swResp := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/workspaces/%d/switch", srv.URL, wsID), baseTok, nil)
	wsTok := swResp["data"].(map[string]any)["accessToken"].(string)

	// 1. Empty squad returns status=EMPTY
	_, sqCreate := doJSONReq(t, http.MethodPost, srv.URL+"/api/squads", wsTok, map[string]any{
		"name":        "Fullstack Squad",
		"description": "PM + Dev + Reviewer + QA",
	})
	squadID := int64(sqCreate["data"].(map[string]any)["id"].(float64))

	code, curEmpty := doJSONReq(t, http.MethodGet, fmt.Sprintf("%s/api/squads/%d/workflow", srv.URL, squadID), wsTok, nil)
	if code != 200 || curEmpty["data"].(map[string]any)["status"] != "EMPTY" {
		t.Fatalf("expected status=EMPTY on empty squad, got: %d %+v", code, curEmpty)
	}

	// 2. Seed multi-role SDLC & 4 online squad members (Architect, Developer, Code Reviewer, QA Engineer with human gate & unresolved external role ref)
	ctx := context.Background()
	resSdlc, err := deps.Store.Conn(ctx).ExecContext(ctx,
		`INSERT INTO sdlc (tenant_id, name, status, is_deleted) VALUES (?, 'Enterprise SDLC', 'ENABLED', 0)`, wsID)
	if err != nil {
		t.Fatalf("seed sdlc: %v", err)
	}
	sdlcID, _ := resSdlc.LastInsertId()
	_, err = deps.Store.Conn(ctx).ExecContext(ctx,
		`INSERT INTO sdlc_step (tenant_id, sdlc_id, step_order, name, kind, code, handler_type, handler_role_ref, gate_policy_json, on_fail, is_deleted)
		 VALUES (?, ?, 1, 'Implement & Escalate', 'EXECUTION', 'impl', 'AGENT', 'developer', '{"askWhenUnclear":true}', NULL, 0),
		        (?, ?, 2, 'Peer Review & Security Check', 'REVIEW', 'review', 'AGENT', 'security_scanner', '{"humanApprovalRequired":true}', 'developer', 0)`,
		wsID, sdlcID, wsID, sdlcID,
	)
	if err != nil {
		t.Fatalf("seed sdlc_step: %v", err)
	}

	seedMember := func(name, roleCode, roleName string, withSdlc bool) int64 {
		resA, aErr := deps.Store.Conn(ctx).ExecContext(ctx,
			`INSERT INTO agent (tenant_id, name, status, kind, latest_version_no, is_deleted) VALUES (?, ?, 'ONLINE', 'CUSTOM', 1, 0)`,
			wsID, name)
		if aErr != nil {
			t.Fatalf("seed agent %s: %v", name, aErr)
		}
		aid, _ := resA.LastInsertId()
		var sdlcArg any
		if withSdlc {
			sdlcArg = sdlcID
		}
		resV, vErr := deps.Store.Conn(ctx).ExecContext(ctx,
			`INSERT INTO agent_version (tenant_id, agent_id, version_no, status, role_code, role_name, responsibilities, sdlc_id, is_deleted)
			 VALUES (?, ?, 1, 'APPROVED', ?, ?, ?, ?, 0)`,
			wsID, aid, roleCode, roleName, "Responsible for "+roleName, sdlcArg)
		if vErr != nil {
			t.Fatalf("seed agent_version %s: %v", name, vErr)
		}
		vid, _ := resV.LastInsertId()
		_, _ = deps.Store.Conn(ctx).ExecContext(ctx, `UPDATE agent SET online_version_id = ? WHERE id = ?`, vid, aid)
		_, _ = deps.Store.Conn(ctx).ExecContext(ctx, `INSERT INTO squad_member (tenant_id, squad_id, agent_id) VALUES (?, ?, ?)`, wsID, squadID, aid)
		return aid
	}
	seedMember("ProductArchitect", "architect", "Product Architect", false)
	seedMember("CoreDeveloper", "developer", "Backend Developer", true)
	seedMember("CodeReviewer", "reviewer", "Code Reviewer", true)
	seedMember("QaVerifier", "qa_tester", "QA Engineer", true)

	_, curMissing := doJSONReq(t, http.MethodGet, fmt.Sprintf("%s/api/squads/%d/workflow", srv.URL, squadID), wsTok, nil)
	if curMissing["data"].(map[string]any)["status"] != "MISSING" {
		t.Fatalf("expected status=MISSING before generation, got %+v", curMissing)
	}

	// 3. Generate multi-role workflow graph & verify conditional branches, REWORK loops, ESCALATION, HUMAN gate, UNRESOLVED node, and findings
	code, genReady := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/squads/%d/workflow/generations", srv.URL, squadID), wsTok, map[string]any{})
	if code != 200 || genReady["success"] != true {
		t.Fatalf("generate workflow failed: %d %+v", code, genReady)
	}
	view := genReady["data"].(map[string]any)
	if view["status"] != "READY" {
		t.Fatalf("expected status=READY, got %+v", view)
	}
	graph := view["graph"].(map[string]any)
	wf := graph["workflow"].(map[string]any)
	nodes := wf["nodes"].([]any)
	edges := wf["edges"].([]any)
	findings := wf["findings"].([]any)

	var hasHuman, hasUnresolved, hasRework, hasEscalation, hasMainHandoff, hasMissingCfg, hasAmbiguous bool
	for _, rawN := range nodes {
		n := rawN.(map[string]any)
		switch n["kind"] {
		case "HUMAN":
			hasHuman = true
		case "UNRESOLVED":
			hasUnresolved = true
		}
	}
	for _, rawE := range edges {
		e := rawE.(map[string]any)
		switch e["kind"] {
		case "HANDOFF":
			if e["isMainPath"] == true {
				hasMainHandoff = true
			}
		case "REWORK":
			if e["isMainPath"] == true {
				t.Fatalf("REWORK edge must NEVER be main path: %+v", e)
			}
			hasRework = true
		case "ESCALATION":
			hasEscalation = true
		}
	}
	for _, rawF := range findings {
		f := rawF.(map[string]any)
		if f["kind"] == "MISSING_CONFIGURATION" {
			hasMissingCfg = true
		}
		if f["kind"] == "AMBIGUOUS_TARGET" {
			hasAmbiguous = true
		}
	}
	if !hasHuman || !hasUnresolved || !hasMainHandoff || !hasRework || !hasEscalation || !hasMissingCfg || !hasAmbiguous {
		t.Fatalf("missing multi-role topology features: human=%v unresolved=%v mainHandoff=%v rework=%v escalation=%v missingCfg=%v ambiguous=%v",
			hasHuman, hasUnresolved, hasMainHandoff, hasRework, hasEscalation, hasMissingCfg, hasAmbiguous)
	}

	// 4. Test Auto-Repair (`GENERATING -> REPAIRING -> READY`) when candidate submission illegally marks REWORK as `isMainPath: true`
	_, _ = deps.Store.Conn(ctx).ExecContext(ctx, `DELETE FROM squad_workflow_snapshot WHERE squad_id = ?`, squadID)
	SetSquadWorkflowCandidateHook(func(sub int, sqID int64, hash string, mems []workflowMemberDigest, _ []string) (map[string]any, bool) {
		g := buildMultiRoleWorkflowGraph(sqID, hash, mems)
		if sub == 1 {
			wfMap := g["workflow"].(map[string]any)
			edgeList := wfMap["edges"].([]map[string]any)
			for _, ed := range edgeList {
				if ed["kind"] == "REWORK" {
					ed["isMainPath"] = true // Trigger MAIN_PATH_REWORK_FORBIDDEN on submission 1!
				}
			}
		}
		return g, false
	})
	_, repairedResp := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/squads/%d/workflow/generations", srv.URL, squadID), wsTok, map[string]any{})
	repData := repairedResp["data"].(map[string]any)
	if repData["status"] != "READY" || int(repData["repairCount"].(float64)) < 1 {
		t.Fatalf("expected auto-repair to converge to READY with repairCount >= 1, got %+v", repData)
	}

	// 5. Test Unrepairable Failure (`FAILED`) and Recovery via `retry: true`
	_, _ = deps.Store.Conn(ctx).ExecContext(ctx, `DELETE FROM squad_workflow_snapshot WHERE squad_id = ?`, squadID)
	SetSquadWorkflowCandidateHook(func(_ int, _ int64, hash string, _ []workflowMemberDigest, _ []string) (map[string]any, bool) {
		return map[string]any{
			"schemaVersion": "1.0",
			"inputHash":     hash,
			"workflow": map[string]any{
				"nodes":    []map[string]any{},
				"edges":    []map[string]any{},
				"findings": []map[string]any{},
			},
		}, true // skipAutoRepair=true -> exhausts 3 submissions -> FAILED
	})
	_, failedResp := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/squads/%d/workflow/generations", srv.URL, squadID), wsTok, map[string]any{})
	failData := failedResp["data"].(map[string]any)
	if failData["status"] != "FAILED" || failData["error"] == nil {
		t.Fatalf("expected FAILED status with structured error info, got %+v", failData)
	}

	// Restore default analyzer and recover with `retry: true`
	SetSquadWorkflowCandidateHook(nil)
	_, recoveredResp := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/squads/%d/workflow/generations", srv.URL, squadID), wsTok, map[string]any{
		"retry": true,
	})
	if recoveredResp["data"].(map[string]any)["status"] != "READY" {
		t.Fatalf("expected retry=true to recover FAILED snapshot to READY, got %+v", recoveredResp)
	}
}

func TestSecuritySkillTestConnectionBlocksPrivateLoopbackSsrf(t *testing.T) {
	srv, _ := setupPhase2TestServer(t)

	// Start a local target server that MUST NEVER be hit by test-connection when SQUADFORGE_ALLOW_LOCAL_MCP_TEST is unset
	var hitLocal bool
	localProbe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hitLocal = true
		w.WriteHeader(http.StatusOK)
	}))
	defer localProbe.Close()

	_, _ = doJSONReq(t, http.MethodPost, srv.URL+"/api/auth/register", "", map[string]any{
		"username": "ssrfadmin", "password": "password123", "email": "ssrfadmin@example.com",
	})
	_, login := doJSONReq(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]any{
		"username": "ssrfadmin", "password": "password123",
	})
	baseTok := login["data"].(map[string]any)["accessToken"].(string)
	_, wsResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/workspaces", baseTok, map[string]any{"name": "SSRF Guard Space"})
	wsID := int64(wsResp["data"].(map[string]any)["id"].(float64))
	_, sw := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/workspaces/%d/switch", srv.URL, wsID), baseTok, nil)
	wsTok := sw["data"].(map[string]any)["accessToken"].(string)

	_, skResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/skills/browser", wsTok, map[string]any{
		"name":  "local-ssrf-target",
		"url":   localProbe.URL + "/mcp",
		"token": "top-secret-header-token",
	})
	skillID := int64(skResp["data"].(map[string]any)["id"].(float64))

	code, testResp := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/skills/%d/connection-test", srv.URL, skillID), wsTok, nil)
	if code != 200 || testResp["success"] != true {
		t.Fatalf("expected 200 wrapper on connection-test, got %d %+v", code, testResp)
	}
	resData := testResp["data"].(map[string]any)
	if resData["success"] != false {
		t.Fatalf("expected loopback/private MCP connection-test to be blocked (data.success=false), got %+v", resData)
	}
	if hitLocal {
		t.Fatalf("SSRF defense failed: loopback test server received an HTTP request with decrypted headers!")
	}
}

func TestChiefSetupCompleteSupportsAllMultiCliKinds(t *testing.T) {
	srv, _ := setupPhase2TestServer(t)

	_, _ = doJSONReq(t, http.MethodPost, srv.URL+"/api/auth/register", "", map[string]any{
		"username": "chiefmulticli", "password": "password123", "email": "chiefmulticli@example.com",
	})
	_, login := doJSONReq(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]any{
		"username": "chiefmulticli", "password": "password123",
	})
	baseTok := login["data"].(map[string]any)["accessToken"].(string)

	allKinds := []struct {
		input     string
		canonical string
	}{
		{"QODER_CLI", "QODER_CLI"},
		{"QODER_CN_CLI", "QODER_CN_CLI"},
		{"CLAUDE_CODE", "CLAUDE_CODE"},
		{"CODEX_CLI", "CODEX_CLI"},
		{"CURSOR_CLI", "CURSOR_CLI"},
		{"GEMINI_CLI", "GEMINI_CLI"},
		{"OPENCODE_CLI", "OPENCODE_CLI"},
		{"CUSTOM_CLI", "CUSTOM_CLI"},
		{"codex", "CODEX_CLI"},
	}

	for i, tc := range allKinds {
		_, wsResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/workspaces", baseTok, map[string]any{
			"name": fmt.Sprintf("ChiefCLI-%d-%s", i, tc.input),
		})
		wsID := int64(wsResp["data"].(map[string]any)["id"].(float64))
		_, sw := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/workspaces/%d/switch", srv.URL, wsID), baseTok, nil)
		wsTok := sw["data"].(map[string]any)["accessToken"].(string)

		code, compResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/platform-agent/setup", wsTok, map[string]any{
			"clientKind": tc.input,
		})
		if code != 200 || compResp["success"] != true {
			t.Fatalf("clientKind=%s expected success=true, got code=%d resp=%+v", tc.input, code, compResp)
		}
		data := compResp["data"].(map[string]any)
		if data["clientKind"] != tc.canonical {
			t.Fatalf("clientKind=%s expected canonical %s, got %v", tc.input, tc.canonical, data["clientKind"])
		}
		if data["executorConfigured"] != true || data["launchConfigured"] != true {
			t.Fatalf("clientKind=%s expected executorConfigured=true & launchConfigured=true, got %+v", tc.input, data)
		}
	}

	// Invalid clientKind must still be rejected cleanly
	_, wsResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/workspaces", baseTok, map[string]any{"name": "ChiefCLI-Invalid"})
	wsID := int64(wsResp["data"].(map[string]any)["id"].(float64))
	_, sw := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/workspaces/%d/switch", srv.URL, wsID), baseTok, nil)
	wsTok := sw["data"].(map[string]any)["accessToken"].(string)
	_, badResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/platform-agent/setup", wsTok, map[string]any{
		"clientKind": "NON_EXISTENT_CLI",
	})
	if badResp["success"] != false {
		t.Fatalf("expected invalid clientKind to fail, got %+v", badResp)
	}
}

func TestEnvironmentVariableMultiCliPresetsAndReservedNames(t *testing.T) {
	srv, _ := setupPhase2TestServer(t)

	_, _ = doJSONReq(t, http.MethodPost, srv.URL+"/api/auth/register", "", map[string]any{
		"username": "envpresetuser", "password": "password123", "email": "envpresetuser@example.com",
	})
	_, login := doJSONReq(t, http.MethodPost, srv.URL+"/api/auth/login", "", map[string]any{
		"username": "envpresetuser", "password": "password123",
	})
	baseTok := login["data"].(map[string]any)["accessToken"].(string)
	_, wsResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/workspaces", baseTok, map[string]any{"name": "EnvPresetWS"})
	wsID := int64(wsResp["data"].(map[string]any)["id"].(float64))
	_, sw := doJSONReq(t, http.MethodPost, fmt.Sprintf("%s/api/workspaces/%d/switch", srv.URL, wsID), baseTok, nil)
	wsTok := sw["data"].(map[string]any)["accessToken"].(string)

	presets := []struct {
		key       string
		name      string
		labelKey  string
	}{
		{"qoder", "QODER_PERSONAL_ACCESS_TOKEN", "envPreset.qoder"},
		{"qodercn", "QODERCN_PERSONAL_ACCESS_TOKEN", "envPreset.qodercn"},
		{"codex", "OPENAI_API_KEY", "envPreset.codex"},
		{"claude", "ANTHROPIC_API_KEY", "envPreset.claude"},
		{"gemini", "GEMINI_API_KEY", "envPreset.gemini"},
		{"cursor", "CURSOR_API_KEY", "envPreset.cursor"},
	}

	for _, tc := range presets {
		code, createResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/environment-variables", wsTok, map[string]any{
			"name":        tc.name,
			"value":       "secret-token-" + tc.key,
			"description": "preset " + tc.key,
			"presetKey":   tc.key,
		})
		if code != 200 || createResp["success"] != true {
			t.Fatalf("preset=%s expected success=true, got code=%d resp=%+v", tc.key, code, createResp)
		}
		data := createResp["data"].(map[string]any)
		if data["descriptionLabelKey"] != tc.labelKey {
			t.Fatalf("preset=%s expected descriptionLabelKey=%s, got %v", tc.key, tc.labelKey, data["descriptionLabelKey"])
		}
	}

	for _, reserved := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "GEMINI_CLI_HOME", "CURSOR_CONFIG_DIR", "OPENCODE_CONFIG_DIR"} {
		_, resResp := doJSONReq(t, http.MethodPost, srv.URL+"/api/environment-variables", wsTok, map[string]any{
			"name":  reserved,
			"value": "/tmp/override",
		})
		if resResp["success"] != false || resResp["code"] != "33003" {
			t.Fatalf("reserved=%s expected failure code 33003, got %+v", reserved, resResp)
		}
	}
}
