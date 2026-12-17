package phase7

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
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

type phase7LedgerSpec struct {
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

func TestPhase7ManifestExactParity(t *testing.T) {
	raw, err := os.ReadFile("../../../../spec/phases/phase_7.json")
	if err != nil {
		t.Fatalf("read phase_7.json: %v", err)
	}
	var spec phase7LedgerSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatalf("unmarshal phase_7.json: %v", err)
	}
	if len(spec.HTTPRoutes) != 106 {
		t.Fatalf("expected 106 routes in phase_7.json, got %d", len(spec.HTTPRoutes))
	}
	if len(spec.ScheduledJobs) != 8 {
		t.Fatalf("expected 8 scheduled_jobs in phase_7.json, got %d", len(spec.ScheduledJobs))
	}

	reg := registry.New()
	Register(reg, &app.Deps{Config: app.DefaultConfig("http://127.0.0.1:7001")})
	manifest := reg.ExportManifest()

	type routeTuple struct {
		Phase  int
		Method string
		Path   string
	}
	expectedRoutes := make(map[string]routeTuple, len(spec.HTTPRoutes))
	for _, r := range spec.HTTPRoutes {
		expectedRoutes[r.ID] = routeTuple{Phase: r.Phase, Method: r.Method, Path: r.Path}
	}
	actualRoutes := make(map[string]routeTuple, len(manifest.Routes))
	for _, r := range manifest.Routes {
		if _, dup := actualRoutes[r.LedgerID]; dup {
			t.Fatalf("duplicate registered route ledgerId: %s", r.LedgerID)
		}
		actualRoutes[r.LedgerID] = routeTuple{Phase: r.Phase, Method: r.Method, Path: r.Path}
	}

	for id, exp := range expectedRoutes {
		act, ok := actualRoutes[id]
		if !ok {
			t.Errorf("MISSING Phase 7 HTTP route: %s (%s %s)", id, exp.Method, exp.Path)
			continue
		}
		if act != exp {
			t.Errorf("route meta mismatch for %s: got %+v, want %+v", id, act, exp)
		}
	}
	for id, act := range actualRoutes {
		if _, ok := expectedRoutes[id]; !ok {
			t.Errorf("EXTRA unregistered-in-spec HTTP route: %s (%+v)", id, act)
		}
	}

	expectedJobs := make(map[string]int, len(spec.ScheduledJobs))
	for _, j := range spec.ScheduledJobs {
		expectedJobs[j.ID] = j.Phase
	}
	actualJobs := make(map[string]int, len(manifest.ScheduledJobs))
	for _, j := range manifest.ScheduledJobs {
		if _, dup := actualJobs[j.LedgerID]; dup {
			t.Fatalf("duplicate registered job ledgerId: %s", j.LedgerID)
		}
		actualJobs[j.LedgerID] = j.Phase
	}
	for id, expPhase := range expectedJobs {
		actPhase, ok := actualJobs[id]
		if !ok {
			t.Errorf("MISSING Phase 7 scheduled job: %s", id)
		} else if actPhase != expPhase {
			t.Errorf("job phase mismatch for %s: got %d, want %d", id, actPhase, expPhase)
		}
	}
	for id := range actualJobs {
		if _, ok := expectedJobs[id]; !ok {
			t.Errorf("EXTRA scheduled job not in phase_7.json: %s", id)
		}
	}
}

type phase7TestEnv struct {
	srv        *httptest.Server
	deps       *app.Deps
	adminID    int64
	adminWSID  int64
	adminToken string
	memberID   int64
	memberTok  string
}

func setupPhase7TestEnv(t *testing.T) *phase7TestEnv {
	t.Helper()
	ctx := context.Background()
	store, err := db.OpenSQLite("file:" + t.TempDir() + "/phase7.db")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.MigrateAndSeed(ctx); err != nil {
		t.Fatalf("migrate sqlite: %v", err)
	}

	mk, err := crypto.GenerateMasterKeyBase64()
	if err != nil {
		t.Fatalf("generate master key: %v", err)
	}
	sc, err := crypto.NewSecretCrypto(mk)
	if err != nil {
		t.Fatalf("secret crypto: %v", err)
	}
	js, err := jwt.NewService("phase7-test-jwt-secret-key-32bytes-minimum!", 7200, 31536000)
	if err != nil {
		t.Fatalf("jwt service: %v", err)
	}
	st, err := storage.NewLocalSigV4Storage(t.TempDir()+"/s3", "http://127.0.0.1:7001", "ak", "sk")
	if err != nil {
		t.Fatalf("storage: %v", err)
	}

	deps := &app.Deps{
		Config:  app.DefaultConfig("http://127.0.0.1:7001"),
		Store:   store,
		KV:      kv.NewMemoryStore(),
		Storage: st,
		Crypto:  sc,
		JWT:     js,
	}

	// Seed admin user, member user, workspace, and org_member rows
	u1Res, err := store.DB.Exec(`INSERT INTO user (username, email, password_hash, nickname, status, is_admin, is_deleted) VALUES ('admin', 'admin@example.com', 'hash', 'Admin', 0, 1, 0)`)
	if err != nil {
		t.Fatalf("seed admin user: %v", err)
	}
	adminID, _ := u1Res.LastInsertId()

	u2Res, err := store.DB.Exec(`INSERT INTO user (username, email, password_hash, nickname, status, is_admin, is_deleted) VALUES ('bob', 'bob@example.com', 'hash', 'Bob', 0, 0, 0)`)
	if err != nil {
		t.Fatalf("seed bob user: %v", err)
	}
	bobID, _ := u2Res.LastInsertId()

	wsRes, err := store.DB.Exec(`INSERT INTO org (name, active_name_key, slug, owner_id, status, is_deleted, version) VALUES ('Phase7WS', 'Phase7WS', 'phase7ws', ?, 0, 0, 0)`, adminID)
	if err != nil {
		t.Fatalf("seed org: %v", err)
	}
	wsID, _ := wsRes.LastInsertId()

	roles, err := phase1.EnsureWorkspaceBuiltinRoles(ctx, deps, wsID, adminID)
	if err != nil {
		t.Fatalf("seed builtin roles: %v", err)
	}
	if _, err := store.DB.Exec(`INSERT INTO org_member (tenant_id, user_id, status, access_level, role_id, joined_at, is_deleted) VALUES (?, ?, 0, 'ADMIN', ?, CURRENT_TIMESTAMP, 0)`, wsID, adminID, roles["ADMIN"]); err != nil {
		t.Fatalf("seed admin org_member: %v", err)
	}
	if _, err := store.DB.Exec(`INSERT INTO org_member (tenant_id, user_id, status, access_level, role_id, joined_at, is_deleted) VALUES (?, ?, 0, 'READ_WRITE', ?, CURRENT_TIMESTAMP, 0)`, wsID, bobID, roles["READ_WRITE"]); err != nil {
		t.Fatalf("seed bob org_member: %v", err)
	}

	adminTok, err := js.SignAccess(jwt.TokenPayload{JTI: "jti-admin", UserID: adminID, CurrentWorkspaceID: &wsID})
	if err != nil {
		t.Fatalf("sign admin token: %v", err)
	}
	bobTok, err := js.SignAccess(jwt.TokenPayload{JTI: "jti-bob", UserID: bobID, CurrentWorkspaceID: &wsID})
	if err != nil {
		t.Fatalf("sign bob token: %v", err)
	}

	reg := registry.New()
	reg.Use(phase1.BuildAuthMiddleware(deps))
	Register(reg, deps)

	srv := httptest.NewServer(reg.Handler())
	t.Cleanup(srv.Close)

	return &phase7TestEnv{
		srv:        srv,
		deps:       deps,
		adminID:    adminID,
		adminWSID:  wsID,
		adminToken: adminTok,
		memberID:   bobID,
		memberTok:  bobTok,
	}
}

func doPhase7JSON(t *testing.T, method, url, token string, body any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("marshal body: %v", err)
		}
	}
	req, err := http.NewRequest(method, url, &buf)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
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

func TestPhase7PublicIntegrationCapabilitiesAndFeishuInbox(t *testing.T) {
	env := setupPhase7TestEnv(t)

	// 1. GET /api/integrations/capabilities MUST return 200 without Authorization header
	status, capResp := doPhase7JSON(t, http.MethodGet, env.srv.URL+"/api/integrations/capabilities", "", nil)
	if status != http.StatusOK || capResp["success"] != true {
		t.Fatalf("expected 200 success on unauthenticated /api/integrations/capabilities, got %d %+v", status, capResp)
	}
	data, _ := capResp["data"].(map[string]any)
	if _, hasAone := data["aoneEnabled"]; !hasAone {
		t.Fatalf("expected aoneEnabled boolean in capabilities payload, got %+v", data)
	}

	// 2. Configure Feishu shared group-chat channel + binding + callback -> durable feishu_message_inbox
	_, selResp := doPhase7JSON(t, http.MethodPut, env.srv.URL+"/api/platform/im-channels/selection", env.adminToken, map[string]any{
		"provider": "FEISHU",
	})
	if selResp["success"] != true {
		t.Fatalf("select FEISHU failed: %+v", selResp)
	}
	_, gcResp := doPhase7JSON(t, http.MethodPut, env.srv.URL+"/api/platform/im-channels/FEISHU/group-chat", env.adminToken, map[string]any{
		"appKey":            "cli_feishu123",
		"appSecret":         "feishu-secret-xyz",
		"verificationToken": "verify-tok-123",
		"enabled":           true,
	})
	if gcResp["success"] != true {
		t.Fatalf("update FEISHU group-chat failed: %+v", gcResp)
	}

	agRes, err := env.deps.Store.DB.Exec(`INSERT INTO agent (tenant_id, name, status, is_deleted) VALUES (?, 'FeishuBot', 'ONLINE', 0)`, env.adminWSID)
	if err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	agentID, _ := agRes.LastInsertId()

	_, bindResp := doPhase7JSON(t, http.MethodPost, env.srv.URL+"/api/integrations/feishu/bindings", env.adminToken, map[string]any{
		"groupId": "oc_group_001",
		"agentId": agentID,
		"status":  "ENABLED",
	})
	if bindResp["success"] != true {
		t.Fatalf("create feishu shared binding failed: %+v", bindResp)
	}
	bData := bindResp["data"].(map[string]any)
	cfgID := int64(bData["platformConfigId"].(float64))

	// Public group callback without JWT writes durable inbox row
	cbCode, cbBody := doPhase7JSON(t, http.MethodPost, fmt.Sprintf("%s/api/integrations/feishu/group-callback?configId=%d", env.srv.URL, cfgID), "", map[string]any{
		"header": map[string]any{
			"app_id":     "cli_feishu123",
			"event_type": "im.message.receive_v1",
			"token":      "verify-tok-123",
		},
		"event": map[string]any{
			"message": map[string]any{
				"message_id":   "om_msg_999",
				"chat_type":    "group",
				"chat_id":      "oc_group_001",
				"message_type": "text",
				"content":      `{"text":"hello agent"}`,
			},
		},
	})
	if cbCode != http.StatusOK {
		t.Fatalf("feishu group callback failed: %d %+v", cbCode, cbBody)
	}
	drained := RunFeishuInboxDrain(context.Background(), env.deps, 10)
	if drained != 1 {
		t.Fatalf("expected 1 message in feishu_message_inbox drained, got %d", drained)
	}
}

func TestPhase7ScheduledTaskLifecycleSourceTypeIsolationAndFailClosed30006(t *testing.T) {
	env := setupPhase7TestEnv(t)

	// Seed online agent + version + squad + squad_member
	agRes, err := env.deps.Store.DB.Exec(`INSERT INTO agent (tenant_id, name, status, is_deleted) VALUES (?, 'NightlyAgent', 'ONLINE', 0)`, env.adminWSID)
	if err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	agentID, _ := agRes.LastInsertId()

	avRes, err := env.deps.Store.DB.Exec(`INSERT INTO agent_version (tenant_id, agent_id, version_no, role_code, role_name, status) VALUES (?, ?, 1, 'DEV', 'Developer', 'APPROVED')`, env.adminWSID, agentID)
	if err != nil {
		t.Fatalf("seed agent_version: %v", err)
	}
	verID, _ := avRes.LastInsertId()
	_, _ = env.deps.Store.DB.Exec(`UPDATE agent SET online_version_id = ? WHERE id = ?`, verID, agentID)

	sqRes, err := env.deps.Store.DB.Exec(`INSERT INTO squad (tenant_id, name, status, is_deleted) VALUES (?, 'OpsSquad', 0, 0)`, env.adminWSID)
	if err != nil {
		t.Fatalf("seed squad: %v", err)
	}
	squadID, _ := sqRes.LastInsertId()
	if _, err := env.deps.Store.DB.Exec(`INSERT INTO squad_member (tenant_id, squad_id, agent_id) VALUES (?, ?, ?)`, env.adminWSID, squadID, agentID); err != nil {
		t.Fatalf("seed squad_member: %v", err)
	}

	// 1. Check capability when enabled
	_, capOK := doPhase7JSON(t, http.MethodGet, env.srv.URL+"/api/capabilities/scheduled-task", env.adminToken, nil)
	capData := capOK["data"].(map[string]any)
	if capData["available"] != true || capData["mode"] != "V037_READY" {
		t.Fatalf("expected scheduled-task capability available=true V037_READY, got %+v", capData)
	}

	// 2. Preview 6-field Spring cron
	_, prevResp := doPhase7JSON(t, http.MethodGet, env.srv.URL+"/api/scheduled-tasks/preview?cronExpression=0+0+9+*+*+*&timezone=Asia/Shanghai&count=3", env.adminToken, nil)
	if prevResp["success"] != true || len(prevResp["data"].([]any)) != 3 {
		t.Fatalf("cron preview failed: %+v", prevResp)
	}

	// 3. Create ScheduledTask
	_, createResp := doPhase7JSON(t, http.MethodPost, env.srv.URL+"/api/scheduled-tasks", env.adminToken, map[string]any{
		"name":                   "Daily Inspection",
		"instructionMd":          "Check system health metrics and summarize.",
		"squadId":                squadID,
		"initialAgentId":         agentID,
		"scheduleType":           "CRON",
		"cronExpression":         "0 0 9 * * *",
		"timezone":               "Asia/Shanghai",
		"sessionMode":            "ISOLATED",
		"overlapPolicy":          "ALLOW",
		"misfirePolicy":          "FIRE_LATEST",
		"startDeadlineSeconds":   3600,
		"affinityTimeoutSeconds": 600,
	})
	if createResp["success"] != true {
		t.Fatalf("create scheduled task failed: %+v", createResp)
	}
	tData := createResp["data"].(map[string]any)
	taskID := int64(tData["id"].(float64))
	taskVer := int(tData["version"].(float64))

	// 4. Trigger run-now
	_, runNowResp := doPhase7JSON(t, http.MethodPost, fmt.Sprintf("%s/api/scheduled-tasks/%d/run-now", env.srv.URL, taskID), env.adminToken, map[string]any{
		"version":   taskVer,
		"requestId": "manual-req-001",
	})
	if runNowResp["success"] != true {
		t.Fatalf("run-now failed: %+v", runNowResp)
	}
	runData := runNowResp["data"].(map[string]any)
	runID := int64(runData["id"].(float64))

	// Verify dispatch row was created with source_type = 'SCHEDULED_TASK_RUN'
	var dispSourceType string
	if err := env.deps.Store.DB.QueryRow(`SELECT source_type FROM dispatch WHERE tenant_id = ? AND workitem_id = ?`, env.adminWSID, runID).Scan(&dispSourceType); err != nil {
		t.Fatalf("expected dispatch row for run %d: %v", runID, err)
	}
	if dispSourceType != "SCHEDULED_TASK_RUN" {
		t.Fatalf("expected dispatch source_type=SCHEDULED_TASK_RUN, got %q", dispSourceType)
	}

	// 5. Verify source_type = SCHEDULED_TASK_RUN isolation against WORKITEM with the exact same numeric ID!
	_, err = env.deps.Store.DB.Exec(
		`INSERT INTO workitem (id, tenant_id, work_type, title, content_md, priority, is_deleted, version) VALUES (?, ?, 'TASK', 'Colliding Workitem', 'Body', 0, 0, 0)`,
		runID, env.adminWSID,
	)
	if err != nil {
		t.Fatalf("insert colliding workitem id=%d: %v", runID, err)
	}
	_, err = env.deps.Store.DB.Exec(
		`INSERT INTO workitem_comment (tenant_id, source_type, workitem_id, author_type, author_ref, content_md) VALUES (?, 'WORKITEM', ?, 'HUMAN', ?, 'Workitem-only comment')`,
		env.adminWSID, runID, env.adminID,
	)
	if err != nil {
		t.Fatalf("insert workitem comment: %v", err)
	}
	_, err = env.deps.Store.DB.Exec(
		`INSERT INTO artifact (tenant_id, source_type, workitem_id, name, type, oss_ref) VALUES (?, 'WORKITEM', ?, 'workitem-only.txt', 'FILE', 'autowonder-local/wi.txt')`,
		env.adminWSID, runID,
	)
	if err != nil {
		t.Fatalf("insert workitem artifact: %v", err)
	}

	// Add comment to ScheduledTaskRun via HTTP
	_, addCmt := doPhase7JSON(t, http.MethodPost, fmt.Sprintf("%s/api/scheduled-task-runs/%d/comments", env.srv.URL, runID), env.adminToken, map[string]any{
		"contentMd": "Run-only comment",
	})
	if addCmt["success"] != true {
		t.Fatalf("add run comment failed: %+v", addCmt)
	}

	_, listCmtResp := doPhase7JSON(t, http.MethodGet, fmt.Sprintf("%s/api/scheduled-task-runs/%d/comments", env.srv.URL, runID), env.adminToken, nil)
	cmts := listCmtResp["data"].([]any)
	if len(cmts) != 1 || cmts[0].(map[string]any)["contentMd"] != "Run-only comment" {
		t.Fatalf("source_type comment isolation violated! expected only run comment, got %+v", cmts)
	}

	_, listArtResp := doPhase7JSON(t, http.MethodGet, fmt.Sprintf("%s/api/scheduled-task-runs/%d/artifacts", env.srv.URL, runID), env.adminToken, nil)
	arts := listArtResp["data"].([]any)
	if len(arts) != 0 {
		t.Fatalf("source_type artifact isolation violated! expected 0 run artifacts, got %+v", arts)
	}

	// 6. Fail-closed 30006 when ScheduledTaskEnabled = false
	env.deps.Config.ScheduledTaskEnabled = false
	t.Cleanup(func() { env.deps.Config.ScheduledTaskEnabled = true })

	_, capDisabled := doPhase7JSON(t, http.MethodGet, env.srv.URL+"/api/capabilities/scheduled-task", env.adminToken, nil)
	capDisData := capDisabled["data"].(map[string]any)
	if capDisData["available"] != false || capDisData["reason"] != "FEATURE_DISABLED" {
		t.Fatalf("expected capability available=false reason=FEATURE_DISABLED, got %+v", capDisData)
	}

	_, listBlocked := doPhase7JSON(t, http.MethodGet, env.srv.URL+"/api/scheduled-tasks", env.adminToken, nil)
	if listBlocked["code"] != "30006" {
		t.Fatalf("expected fail-closed 30006 on GET /api/scheduled-tasks when disabled, got %+v", listBlocked)
	}
	_, runBlocked := doPhase7JSON(t, http.MethodGet, fmt.Sprintf("%s/api/scheduled-task-runs/%d", env.srv.URL, runID), env.adminToken, nil)
	if runBlocked["code"] != "30006" {
		t.Fatalf("expected fail-closed 30006 on GET /api/scheduled-task-runs/{id} when disabled, got %+v", runBlocked)
	}
}

func TestPhase7ImNotificationLocaleSnapshotImmutabilityAndDLQ(t *testing.T) {
	env := setupPhase7TestEnv(t)
	ctx := context.Background()

	// Configure DingTalk NOTIFY channel & Bob's IM identity
	_, chResp := doPhase7JSON(t, http.MethodPut, env.srv.URL+"/api/platform/im-channels/dingtalk", env.adminToken, map[string]any{
		"enabled":   true,
		"appKey":    "dt_app_key",
		"appSecret": "dt_super_secret_999",
		"robotCode": "dt_robot_01",
	})
	if chResp["success"] != true {
		t.Fatalf("configure dingtalk notify channel failed: %+v", chResp)
	}
	_, idResp := doPhase7JSON(t, http.MethodPut, env.srv.URL+"/api/users/me/im-identities/dingtalk", env.memberTok, map[string]any{
		"externalUserId": "staff_bob_001",
	})
	if idResp["success"] != true {
		t.Fatalf("configure bob dingtalk identity failed: %+v", idResp)
	}

	// 1. Set Bob's `user_setting` (`ui.locale`) to `"en-US"` BEFORE enqueueing
	_, err := env.deps.Store.DB.Exec(
		`INSERT INTO user_setting (user_id, setting_key, value_json, is_deleted) VALUES (?, 'ui.locale', '"en-US"', 0)`,
		env.memberID,
	)
	if err != nil {
		t.Fatalf("seed bob ui.locale=en-US: %v", err)
	}

	msgID, enqueuedTask, err := EnqueueImNotification(ctx, env.deps, ImNotificationTask{
		NotificationKey:  fmt.Sprintf("workitem:42:DINGTALK:%d", env.memberID),
		TenantID:         env.adminWSID,
		WorkitemID:       42,
		RecipientUserID:  env.memberID,
		ActorType:        "HUMAN",
		ActorRef:         env.adminID,
		WorkitemTitle:    "Fix Checkout Latency",
		NotificationType: "WORKITEM_ASSIGNED",
	})
	if err != nil {
		t.Fatalf("enqueue im notification: %v", err)
	}
	if enqueuedTask.RecipientLocale != "en-US" {
		t.Fatalf("expected snapshot recipientLocale=en-US at enqueue time, got %q", enqueuedTask.RecipientLocale)
	}

	// 2. Immediately mutate Bob's `user_setting` (`ui.locale`) to `"zh-CN"` AFTER enqueue!
	_, err = env.deps.Store.DB.Exec(
		`UPDATE user_setting SET value_json = '"zh-CN"' WHERE user_id = ? AND setting_key = 'ui.locale'`,
		env.memberID,
	)
	if err != nil {
		t.Fatalf("update bob ui.locale=zh-CN: %v", err)
	}

	entries := env.deps.KV.XRange(ImNotificationStreamKey)
	if len(entries) != 1 || entries[0].ID != msgID {
		t.Fatalf("expected 1 stream entry in %s, got %+v", ImNotificationStreamKey, entries)
	}
	rawPayload := entries[0].Fields["payload"]

	// Simulate transient delivery failure on retry attempt 2 while capturing the rendered title
	var capturedTitles []string
	SetImDeliveryHook(func(provider, externalUserID, title, markdown string) error {
		capturedTitles = append(capturedTitles, title)
		return fmt.Errorf("simulated transient provider timeout")
	})
	t.Cleanup(func() { SetImDeliveryHook(nil) })

	delivered, retryTitle, _, dlqID, _ := ProcessImNotificationAttempt(ctx, env.deps, msgID, rawPayload, 2, 3)
	if delivered || dlqID != "" {
		t.Fatalf("expected retryable failure without DLQ on attempt 2/3, got delivered=%v dlqID=%q", delivered, dlqID)
	}
	// Retry title MUST still be English (using frozen `en-US` snapshot), NOT Chinese (`工单指派通知`)!
	if retryTitle == "工单指派通知" || len(capturedTitles) != 1 || capturedTitles[0] == "工单指派通知" {
		t.Fatalf("locale snapshot immutability violated on retry! got Chinese title %q after ui.locale changed to zh-CN", retryTitle)
	}

	// 3. Exceed maxAttempts (attempt 4 > maxAttempts 3) -> MUST record to `autowonder:im-notification:dlq` preserving `en-US` snapshot!
	delivered, _, _, dlqID, _ = ProcessImNotificationAttempt(ctx, env.deps, msgID, rawPayload, 4, 3)
	if delivered || dlqID == "" {
		t.Fatalf("expected drop to DLQ on attempt 4 > maxAttempts 3, got delivered=%v dlqID=%q", delivered, dlqID)
	}

	dlqEntries := env.deps.KV.XRange(ImNotificationDLQStreamKey)
	if len(dlqEntries) != 1 {
		t.Fatalf("expected 1 DLQ entry in %s, got %d", ImNotificationDLQStreamKey, len(dlqEntries))
	}
	dlqFields := dlqEntries[0].Fields
	if dlqFields["messageId"] != msgID || dlqFields["deliveryCount"] != "4" || !strings.Contains(dlqFields["dropReason"], "exceeded max attempts") {
		t.Fatalf("unexpected DLQ metadata fields: %+v", dlqFields)
	}
	var dlqTask ImNotificationTask
	if err := json.Unmarshal([]byte(dlqFields["payload"]), &dlqTask); err != nil {
		t.Fatalf("unmarshal DLQ payload: %v", err)
	}
	if dlqTask.RecipientLocale != "en-US" {
		t.Fatalf("expected DLQ payload to preserve immutable recipientLocale=en-US, got %q", dlqTask.RecipientLocale)
	}
}

func TestPhase7EmailSmtpSettingsOptimisticLockAndVerificationProofFlow(t *testing.T) {
	env := setupPhase7TestEnv(t)

	var mailMu sync.Mutex
	var lastSentBody string
	SetMailSenderHook(func(cfg MailConfig, password, recipient, subject, body string) error {
		if password != "smtp-super-secret-pw" {
			return fmt.Errorf("unexpected decrypted password: %q", password)
		}
		mailMu.Lock()
		lastSentBody = body
		mailMu.Unlock()
		return nil
	})
	t.Cleanup(func() { SetMailSenderHook(nil) })

	// 1. Save draft SMTP settings (`PUT /api/platform/mail-settings`)
	smtpReq := map[string]any{
		"host":            "smtp.example.com",
		"port":            587,
		"security":        "STARTTLS",
		"fromAddress":     "noreply@example.com",
		"fromName":        "AutoWonder Mailer",
		"authMode":        "PASSWORD",
		"username":        "mailer@example.com",
		"password":        "smtp-super-secret-pw",
		"expectedVersion": 0,
	}
	_, save1 := doPhase7JSON(t, http.MethodPut, env.srv.URL+"/api/platform/mail-settings", env.adminToken, smtpReq)
	if save1["success"] != true {
		t.Fatalf("save mail settings failed: %+v", save1)
	}
	s1Data := save1["data"].(map[string]any)
	if s1Data["secretConfigured"] != true || int64(s1Data["draftVersion"].(float64)) != 1 {
		t.Fatalf("expected secretConfigured=true and draftVersion=1, got %+v", s1Data)
	}
	// Verify DB encrypted password with enc:v1:
	var rawSecretRef string
	if err := env.deps.Store.DB.QueryRow(`SELECT draft_secret_ref FROM platform_mail_settings WHERE id = 1`).Scan(&rawSecretRef); err != nil {
		t.Fatalf("query draft_secret_ref: %v", err)
	}
	if !strings.HasPrefix(rawSecretRef, crypto.EnvelopePrefix) || strings.Contains(rawSecretRef, "smtp-super-secret-pw") {
		t.Fatalf("expected AES-GCM encrypted secret ref, got %q", rawSecretRef)
	}

	// Stale expectedVersion=0 MUST return 51011
	_, conflictResp := doPhase7JSON(t, http.MethodPut, env.srv.URL+"/api/platform/mail-settings", env.adminToken, smtpReq)
	if conflictResp["code"] != "51011" {
		t.Fatalf("expected 51011 MAIL_SETTINGS_VERSION_CONFLICT, got %+v", conflictResp)
	}

	// Enabling verification BEFORE testing mail settings MUST return 51010
	_, polUntested := doPhase7JSON(t, http.MethodPut, env.srv.URL+"/api/platform/email-verification/policy", env.adminToken, map[string]any{
		"verificationEnabled": true,
		"expectedVersion":     0,
	})
	if polUntested["code"] != "51010" {
		t.Fatalf("expected 51010 MAIL_SETTINGS_TEST_REQUIRED before SMTP test, got %+v", polUntested)
	}

	// 2. Test SMTP settings (`POST /api/platform/mail-settings/test`) and save again to promote draft -> active
	testReq := map[string]any{
		"host":        "smtp.example.com",
		"port":        587,
		"security":    "STARTTLS",
		"fromAddress": "noreply@example.com",
		"fromName":    "AutoWonder Mailer",
		"authMode":    "PASSWORD",
		"username":    "mailer@example.com",
		"recipient":   "admin@example.com",
	}
	_, testResp := doPhase7JSON(t, http.MethodPost, env.srv.URL+"/api/platform/mail-settings/test", env.adminToken, testReq)
	if testResp["success"] != true || testResp["data"].(map[string]any)["success"] != true {
		t.Fatalf("test mail settings failed: %+v", testResp)
	}

	smtpPromoteReq := map[string]any{
		"host":            "smtp.example.com",
		"port":            587,
		"security":        "STARTTLS",
		"fromAddress":     "noreply@example.com",
		"fromName":        "AutoWonder Mailer",
		"authMode":        "PASSWORD",
		"username":        "mailer@example.com",
		"expectedVersion": 1,
	}
	_, save2 := doPhase7JSON(t, http.MethodPut, env.srv.URL+"/api/platform/mail-settings", env.adminToken, smtpPromoteReq)
	if save2["success"] != true || save2["data"].(map[string]any)["activeTested"] != true {
		t.Fatalf("expected activeTested=true after promoting tested mail settings, got %+v", save2)
	}

	// 3. Enable email verification policy with suffix restriction `example.com`
	_, polOK := doPhase7JSON(t, http.MethodPut, env.srv.URL+"/api/platform/email-verification/policy", env.adminToken, map[string]any{
		"verificationEnabled":      true,
		"suffixRestrictionEnabled": true,
		"allowedSuffixes":          []string{"@Example.com"},
		"expectedVersion":          0,
	})
	if polOK["success"] != true {
		t.Fatalf("enable email verification policy failed: %+v", polOK)
	}

	// Disabling without confirmDisableVerification=true MUST return 51013
	_, polNoConfirm := doPhase7JSON(t, http.MethodPut, env.srv.URL+"/api/platform/email-verification/policy", env.adminToken, map[string]any{
		"verificationEnabled": false,
		"expectedVersion":     1,
	})
	if polNoConfirm["code"] != "51013" {
		t.Fatalf("expected 51013 EMAIL_POLICY_DISABLE_CONFIRM_REQUIRED, got %+v", polNoConfirm)
	}

	// Disallowed suffix MUST return 51006
	_, badSuffix := doPhase7JSON(t, http.MethodPost, env.srv.URL+"/api/auth/email-verification/codes", "", map[string]any{
		"purpose": "REGISTER",
		"email":   "intruder@otherdomain.org",
	})
	if badSuffix["code"] != "51006" {
		t.Fatalf("expected 51006 EMAIL_SUFFIX_NOT_ALLOWED, got %+v", badSuffix)
	}

	// 4. Send verification code & verify -> issues `awevp_*` proof in KV
	_, sendResp := doPhase7JSON(t, http.MethodPost, env.srv.URL+"/api/auth/email-verification/codes", "", map[string]any{
		"purpose": "REGISTER",
		"email":   "newuser@example.com",
	})
	if sendResp["success"] != true {
		t.Fatalf("send verification code failed: %+v", sendResp)
	}
	challengeID := sendResp["data"].(map[string]any)["challengeId"].(string)

	mailMu.Lock()
	bodyCopy := lastSentBody
	mailMu.Unlock()
	codeMatch := regexp.MustCompile(`\b([0-9]{6})\b`).FindStringSubmatch(bodyCopy)
	if len(codeMatch) < 2 {
		t.Fatalf("failed to extract 6-digit verification code from email body %q", bodyCopy)
	}
	sixDigitCode := codeMatch[1]

	_, verResp := doPhase7JSON(t, http.MethodPost, env.srv.URL+"/api/auth/email-verification/verify", "", map[string]any{
		"purpose":     "REGISTER",
		"email":       "newuser@example.com",
		"challengeId": challengeID,
		"code":        sixDigitCode,
	})
	if verResp["success"] != true {
		t.Fatalf("verify email code failed: %+v", verResp)
	}
	proof, _ := verResp["data"].(map[string]any)["proof"].(string)
	if !strings.HasPrefix(proof, "awevp_") {
		t.Fatalf("expected awevp_* proof token, got %q", proof)
	}
	if _, existsInKV := env.deps.KV.Get("aw:email:proof:" + proof); !existsInKV {
		t.Fatalf("expected awevp_* proof to be stored in d.KV under aw:email:proof:<proof>")
	}

	// Consuming proof once succeeds; re-consuming fails with 51008
	if be := ConsumeEmailVerificationProof(env.deps, proof, "REGISTER", nil, "newuser@example.com"); be != nil {
		t.Fatalf("expected first ConsumeEmailVerificationProof to succeed, got %+v", be)
	}
	if be := ConsumeEmailVerificationProof(env.deps, proof, "REGISTER", nil, "newuser@example.com"); be == nil || be.Code != "51008" {
		t.Fatalf("expected second ConsumeEmailVerificationProof to fail with 51008, got %+v", be)
	}
}

func TestPhase7EvolutionEvidenceProposalReleaseAndRollback(t *testing.T) {
	env := setupPhase7TestEnv(t)

	// 1. Record Bayesian evidence
	_, evResp := doPhase7JSON(t, http.MethodPost, env.srv.URL+"/api/evolution/evidence", env.adminToken, map[string]any{
		"assetType":      "SKILL",
		"assetId":        101,
		"posteriorType":  "UTILITY",
		"contextKey":     "SKILL:101",
		"sourceType":     "HUMAN_REVIEW",
		"sourceRef":      "comment:1",
		"outcome":        "POSITIVE",
		"idempotencyKey": "ev-idem-1",
	})
	if evResp["success"] != true {
		t.Fatalf("record bayesian evidence failed: %+v", evResp)
	}

	// 2. Propose -> Validate -> Execute Replay -> Approve -> Gate -> Release -> Rollback a new SKILL
	_, propResp := doPhase7JSON(t, http.MethodPost, env.srv.URL+"/api/evolution/proposals", env.adminToken, map[string]any{
		"assetType":          "SKILL",
		"triggerType":        "USER_CORRECTION",
		"rootEvidenceJson":   `[{"sourceType":"HUMAN_REVIEW","sourceRef":"comment:1"}]`,
		"candidatePatchJson": `{"mode":"CREATE","name":"evolved-linter","type":"SKILLS","description":"Auto-evolved lint skill"}`,
	})
	if propResp["success"] != true {
		t.Fatalf("create evolution proposal failed: %+v", propResp)
	}
	propID := int64(propResp["data"].(map[string]any)["id"].(float64))

	_, repExec := doPhase7JSON(t, http.MethodPost, env.srv.URL+"/api/evolution/replay/execute", env.adminToken, map[string]any{
		"proposalId":      propID,
		"autoValidate":    true,
		"replaySuiteJson": `{"verdict":"PASS","cases":5}`,
	})
	if repExec["success"] != true {
		t.Fatalf("execute replay failed: %+v", repExec)
	}

	_, gateResp := doPhase7JSON(t, http.MethodPost, env.srv.URL+"/api/evolution/gates", env.adminToken, map[string]any{
		"proposalId": propID,
		"gateType":   "BENCHMARK",
		"verdict":    "PASS",
		"resultJson": `{"score":0.98}`,
	})
	if gateResp["success"] != true {
		t.Fatalf("record gate failed: %+v", gateResp)
	}

	_, relResp := doPhase7JSON(t, http.MethodPost, fmt.Sprintf("%s/api/evolution/proposals/%d/agent-release", env.srv.URL, propID), env.adminToken, map[string]any{
		"allowRelease":      true,
		"requiredGateTypes": []string{"BENCHMARK"},
	})
	if relResp["success"] != true || relResp["data"].(map[string]any)["status"] != "RELEASED" {
		t.Fatalf("agent-release failed: %+v", relResp)
	}

	_, rbResp := doPhase7JSON(t, http.MethodPost, fmt.Sprintf("%s/api/evolution/rollback/%d", env.srv.URL, propID), env.adminToken, nil)
	if rbResp["success"] != true || rbResp["data"].(map[string]any)["status"] != "ROLLED_BACK" {
		t.Fatalf("rollback failed: %+v", rbResp)
	}
}

func TestScheduledTaskScannerCronOnceMisfireAndDualNodeDedup(t *testing.T) {
	env := setupPhase7TestEnv(t)

	agRes, err := env.deps.Store.DB.Exec(`INSERT INTO agent (tenant_id, name, status, is_deleted) VALUES (?, 'CronScannerAgent', 'ONLINE', 0)`, env.adminWSID)
	if err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	agentID, _ := agRes.LastInsertId()
	avRes, err := env.deps.Store.DB.Exec(`INSERT INTO agent_version (tenant_id, agent_id, version_no, role_code, role_name, status) VALUES (?, ?, 1, 'OPS', 'Operator', 'APPROVED')`, env.adminWSID, agentID)
	if err != nil {
		t.Fatalf("seed agent_version: %v", err)
	}
	verID, _ := avRes.LastInsertId()
	_, _ = env.deps.Store.DB.Exec(`UPDATE agent SET online_version_id = ? WHERE id = ?`, verID, agentID)

	sqRes, err := env.deps.Store.DB.Exec(`INSERT INTO squad (tenant_id, name, status, is_deleted) VALUES (?, 'ScannerSquad', 0, 0)`, env.adminWSID)
	if err != nil {
		t.Fatalf("seed squad: %v", err)
	}
	squadID, _ := sqRes.LastInsertId()
	_, _ = env.deps.Store.DB.Exec(`INSERT INTO squad_member (tenant_id, squad_id, agent_id) VALUES (?, ?, ?)`, env.adminWSID, squadID, agentID)

	// 1. Live background StartJobs test: create ACTIVE CRON (`*/1 * * * * *`) + ONCE (now + 500ms) and verify automatic execution!
	reg := registry.New()
	Register(reg, env.deps)
	jobsCtx, cancelJobs := context.WithCancel(context.Background())
	stopJobs := reg.StartJobs(jobsCtx)
	defer func() {
		cancelJobs()
		stopJobs()
	}()

	_, cronCreate := doPhase7JSON(t, http.MethodPost, env.srv.URL+"/api/scheduled-tasks", env.adminToken, map[string]any{
		"name":           "Auto 1s Heartbeat Cron",
		"instructionMd":  "Run periodic patrol.",
		"squadId":        squadID,
		"initialAgentId": agentID,
		"scheduleType":   "CRON",
		"cronExpression": "*/1 * * * * *",
		"timezone":       "UTC",
		"sessionMode":    "ISOLATED",
		"overlapPolicy":  "ALLOW",
		"misfirePolicy":  "FIRE_LATEST",
	})
	if cronCreate["success"] != true {
		t.Fatalf("create cron task failed: %+v", cronCreate)
	}
	cronTaskID := int64(cronCreate["data"].(map[string]any)["id"].(float64))

	runAtISO := time.Now().UTC().Add(300 * time.Millisecond).Format("2006-01-02T15:04:05.000Z")
	_, onceCreate := doPhase7JSON(t, http.MethodPost, env.srv.URL+"/api/scheduled-tasks", env.adminToken, map[string]any{
		"name":           "Auto One-Shot Task",
		"instructionMd":  "Execute once at due time.",
		"squadId":        squadID,
		"initialAgentId": agentID,
		"scheduleType":   "ONCE",
		"runAt":          runAtISO,
		"timezone":       "UTC",
		"sessionMode":    "ISOLATED",
		"overlapPolicy":  "SKIP",
		"misfirePolicy":  "FIRE_LATEST",
	})
	if onceCreate["success"] != true {
		t.Fatalf("create once task failed: %+v", onceCreate)
	}
	onceTaskID := int64(onceCreate["data"].(map[string]any)["id"].(float64))

	// Wait up to 4.5s for background `ScheduledTaskScannerLifecycle` ticker (1s interval) to fire both automatically
	deadline := time.Now().Add(4500 * time.Millisecond)
	var cronRuns, onceRuns int
	var onceStatus string
	var cronLastFire sql.NullString
	for time.Now().Before(deadline) {
		_ = env.deps.Store.DB.QueryRow(`SELECT COUNT(1) FROM scheduled_task_run WHERE scheduled_task_id = ?`, cronTaskID).Scan(&cronRuns)
		_ = env.deps.Store.DB.QueryRow(`SELECT COUNT(1) FROM scheduled_task_run WHERE scheduled_task_id = ?`, onceTaskID).Scan(&onceRuns)
		_ = env.deps.Store.DB.QueryRow(`SELECT status FROM scheduled_task WHERE id = ?`, onceTaskID).Scan(&onceStatus)
		_ = env.deps.Store.DB.QueryRow(`SELECT last_fire_at FROM scheduled_task WHERE id = ?`, cronTaskID).Scan(&cronLastFire)
		if cronRuns >= 1 && onceRuns == 1 && onceStatus == "EXHAUSTED" && cronLastFire.Valid {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if cronRuns < 1 || !cronLastFire.Valid {
		t.Fatalf("expected background scanner to fire CRON task automatically (runs=%d, lastFire=%+v)", cronRuns, cronLastFire)
	}
	if onceRuns != 1 || onceStatus != "EXHAUSTED" {
		t.Fatalf("expected ONCE task to fire once and transition to EXHAUSTED (runs=%d, status=%s)", onceRuns, onceStatus)
	}

	// Stop background scheduler cleanly before deterministic dual-node CAS race test
	cancelJobs()
	stopJobs()

	// 2. Dual-node concurrent scanner deduplication + misfire recovery test:
	// Seed a CRON task overdue by 20s (`*/5 * * * * *`, FIRE_LATEST) and race 12 concurrent scanner workers!
	pastFire := toDBTime(time.Now().UTC().Add(-20 * time.Second).Truncate(time.Second))
	resDedup, err := env.deps.Store.DB.Exec(
		`INSERT INTO scheduled_task
		 (workspace_id, name, instruction_md, squad_id, initial_agent_id, schedule_type, cron_expression,
		  timezone, session_mode, overlap_policy, misfire_policy, start_deadline_seconds, affinity_timeout_seconds,
		  status, next_fire_at, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, 'DualNodeCAS', 'Deduplicate me', ?, ?, 'CRON', '*/5 * * * * *', 'UTC', 'ISOLATED', 'ALLOW', 'FIRE_LATEST',
		         300, 60, 'ACTIVE', ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, ?, ?, 0, 0)`,
		env.adminWSID, squadID, agentID, pastFire, env.adminID, env.adminID,
	)
	if err != nil {
		t.Fatalf("insert dedup task: %v", err)
	}
	dedupTaskID, _ := resDedup.LastInsertId()

	refNow := time.Now().UTC()
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = RunScheduledTaskScannerAt(context.Background(), env.deps, refNow)
		}()
	}
	wg.Wait()

	var dedupRuns int
	var newNextStr string
	_ = env.deps.Store.DB.QueryRow(`SELECT COUNT(1) FROM scheduled_task_run WHERE scheduled_task_id = ?`, dedupTaskID).Scan(&dedupRuns)
	_ = env.deps.Store.DB.QueryRow(`SELECT next_fire_at FROM scheduled_task WHERE id = ?`, dedupTaskID).Scan(&newNextStr)
	if dedupRuns != 1 {
		t.Fatalf("expected dual-node CAS + FIRE_LATEST to produce strictly 1 run, got %d", dedupRuns)
	}
	parsedNext, ok := parseTimeAny(newNextStr)
	if !ok || !parsedNext.After(refNow) {
		t.Fatalf("expected next_fire_at (%s) to advance strictly past refNow (%s)", newNextStr, refNow.Format(time.RFC3339))
	}
}

func TestPhase7ImRealProviderHttpReceiptRetryDlqAndUnconfiguredError(t *testing.T) {
	env := setupPhase7TestEnv(t)
	SetImDeliveryHook(nil)
	ctx := context.Background()

	// 1. Configure DingTalk pointing to an unreachable local port (no test hook installed!)
	_, chUnreach := doPhase7JSON(t, http.MethodPut, env.srv.URL+"/api/platform/im-channels/dingtalk", env.adminToken, map[string]any{
		"enabled":   true,
		"appKey":    "dt_real_ak",
		"appSecret": "dt_real_sk",
		"robotCode": "dt_robot_real",
		"baseUrl":   "http://127.0.0.1:1",
	})
	if chUnreach["success"] != true {
		t.Fatalf("configure dingtalk channel failed: %+v", chUnreach)
	}
	_, _ = doPhase7JSON(t, http.MethodPut, env.srv.URL+"/api/users/me/im-identities/dingtalk", env.memberTok, map[string]any{
		"externalUserId": "staff_bob_real",
	})

	// Test-send MUST fail explicitly (never fake success when provider unreachable/unconfigured)
	_, testFail := doPhase7JSON(t, http.MethodPost, env.srv.URL+"/api/users/me/im-identities/dingtalk/test", env.memberTok, nil)
	if testFail["success"] == true {
		t.Fatalf("expected IM test-send to fail without real provider receipt, got: %+v", testFail)
	}

	// Enqueue notification and exhaust retries -> must land in DLQ without ever setting delivered flag
	unreachKey := "workitem:701:DINGTALK:unreach"
	_, _, err := EnqueueImNotification(ctx, env.deps, ImNotificationTask{
		NotificationKey:  unreachKey,
		TenantID:         env.adminWSID,
		WorkitemID:       701,
		RecipientUserID:  env.memberID,
		ActorType:        "HUMAN",
		ActorRef:         env.adminID,
		WorkitemTitle:    "Unreachable Provider Check",
		NotificationType: "WORKITEM_ASSIGNED",
	})
	if err != nil {
		t.Fatalf("enqueue unreachable task: %v", err)
	}
	for attempt := 1; attempt <= ImDefaultMaxAttempts+1; attempt++ {
		RunImNotificationQueueSweep(ctx, env.deps)
	}
	if _, delivered := env.deps.KV.Get(ImNotificationDeliveredPfx + unreachKey); delivered {
		t.Fatalf("expected unreachable IM notification NEVER to be marked delivered")
	}
	if len(env.deps.KV.XRange(ImNotificationDLQStreamKey)) != 1 {
		t.Fatalf("expected exhausted unreachable IM notification to enter DLQ")
	}

	// 2. Spin up real HTTP DingTalk OpenAPI mock server testing 503 -> missing receipt -> valid receipt
	var dtBatchCalls int
	dtSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0/oauth2/accessToken":
			_ = json.NewEncoder(w).Encode(map[string]any{"accessToken": "dt-live-token", "expireIn": 7200})
		case "/v1.0/robot/oToMessages/batchSend":
			dtBatchCalls++
			if r.Header.Get("x-acs-dingtalk-access-token") != "dt-live-token" {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]any{"code": "InvalidAuthentication"})
				return
			}
			if dtBatchCalls == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]any{"code": "ServiceUnavailable"})
				return
			}
			if dtBatchCalls == 2 {
				w.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(w).Encode(map[string]any{"code": "InvalidParam", "message": "missing receipt"})
				return
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"processQueryKey": "pqk_verified_12345"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer dtSrv.Close()

	_, _ = doPhase7JSON(t, http.MethodPut, env.srv.URL+"/api/platform/im-channels/dingtalk", env.adminToken, map[string]any{
		"enabled":   true,
		"appKey":    "dt_real_ak",
		"appSecret": "dt_real_sk",
		"robotCode": "dt_robot_real",
		"baseUrl":   dtSrv.URL,
	})

	liveKey := "workitem:702:DINGTALK:live"
	_, _, err = EnqueueImNotification(ctx, env.deps, ImNotificationTask{
		NotificationKey:  liveKey,
		TenantID:         env.adminWSID,
		WorkitemID:       702,
		RecipientUserID:  env.memberID,
		ActorType:        "HUMAN",
		ActorRef:         env.adminID,
		WorkitemTitle:    "Receipt Verified Delivery",
		NotificationType: "WORKITEM_ASSIGNED",
	})
	if err != nil {
		t.Fatalf("enqueue live task: %v", err)
	}

	// Sweep 1 (503) & Sweep 2 (missing processQueryKey) MUST NOT mark delivered
	RunImNotificationQueueSweep(ctx, env.deps)
	if _, delivered := env.deps.KV.Get(ImNotificationDeliveredPfx + liveKey); delivered {
		t.Fatalf("must not mark delivered on HTTP 503")
	}
	RunImNotificationQueueSweep(ctx, env.deps)
	if _, delivered := env.deps.KV.Get(ImNotificationDeliveredPfx + liveKey); delivered {
		t.Fatalf("must not mark delivered when processQueryKey receipt is missing")
	}
	// Sweep 3 receives valid processQueryKey -> MUST mark delivered!
	RunImNotificationQueueSweep(ctx, env.deps)
	if _, delivered := env.deps.KV.Get(ImNotificationDeliveredPfx + liveKey); !delivered {
		t.Fatalf("expected valid DingTalk processQueryKey receipt to mark delivered")
	}

	_, testOK := doPhase7JSON(t, http.MethodPost, env.srv.URL+"/api/users/me/im-identities/dingtalk/test", env.memberTok, nil)
	if testOK["success"] != true {
		t.Fatalf("expected DingTalk test-send to succeed with valid provider receipt: %+v", testOK)
	}

	// 3. Real HTTP Feishu OpenAPI receipt verification
	fsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "tenant_access_token": "t-feishu-ok"})
		case "/open-apis/im/v1/messages":
			if r.Header.Get("Authorization") != "Bearer t-feishu-ok" || r.URL.Query().Get("receive_id_type") != "open_id" {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 99991663, "msg": "unauthorized"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{"message_id": "om_feishu_receipt_01"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer fsSrv.Close()

	_, _ = doPhase7JSON(t, http.MethodPut, env.srv.URL+"/api/platform/im-channels/feishu", env.adminToken, map[string]any{
		"enabled":   true,
		"appKey":    "cli_fs_real",
		"appSecret": "fs_secret_real",
		"baseUrl":   fsSrv.URL,
	})
	_, _ = doPhase7JSON(t, http.MethodPut, env.srv.URL+"/api/users/me/im-identities/feishu", env.memberTok, map[string]any{
		"externalUserId": "ou_bob_open_id",
	})
	_, fsTestOK := doPhase7JSON(t, http.MethodPost, env.srv.URL+"/api/users/me/im-identities/feishu/test", env.memberTok, nil)
	if fsTestOK["success"] != true {
		t.Fatalf("expected Feishu test-send to succeed with valid message_id receipt: %+v", fsTestOK)
	}
}
