package phase1

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/crypto"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/db"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/jwt"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/kv"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/storage"
)

func setupPhase1TestServer(t *testing.T) (*httptest.Server, *app.Deps) {
	t.Helper()
	store, err := db.OpenSQLite("file:" + t.TempDir() + "/p1.db")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.MigrateAndSeed(context.Background()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	mk, _ := crypto.GenerateMasterKeyBase64()
	sc, _ := crypto.NewSecretCrypto(mk)
	js, _ := jwt.NewService("phase1-test-jwt-secret-key-32bytes-minimum!", 7200, 31536000)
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
	reg := registry.New()
	Register(reg, deps)
	srv := httptest.NewServer(reg.Handler())
	t.Cleanup(srv.Close)
	return srv, deps
}

func doJSON(t *testing.T, method, url, token string, body any) (int, map[string]any) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request %s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	var parsed map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&parsed)
	return resp.StatusCode, parsed
}

func TestPhase1FirstUserAdminPromotionRegistrationReviewBrandingAndFederation(t *testing.T) {
	srv, deps := setupPhase1TestServer(t)

	// 1. Public branding works without token and logo returns 404 initially
	code, brandPub := doJSON(t, "GET", srv.URL+"/api/platform/branding/public", "", nil)
	if code != 200 || brandPub["success"] != true {
		t.Fatalf("branding public failed: %d %+v", code, brandPub)
	}
	logoInitResp, _ := http.Get(srv.URL + "/api/platform/branding/logo")
	if logoInitResp.StatusCode != 404 {
		t.Fatalf("expected 404 when no custom logo uploaded, got %d", logoInitResp.StatusCode)
	}
	_ = logoInitResp.Body.Close()

	// 2. First registered user automatically becomes Platform Admin!
	code, reg1 := doJSON(t, "POST", srv.URL+"/api/auth/register", "", map[string]any{
		"username": "alice",
		"password": "password123",
		"email":    "alice@example.com",
		"nickname": "Alice Admin",
	})
	if code != 200 || reg1["success"] != true {
		t.Fatalf("register alice failed: %d %+v", code, reg1)
	}

	code, login1 := doJSON(t, "POST", srv.URL+"/api/auth/login", "", map[string]any{
		"username": "alice",
		"password": "password123",
	})
	if code != 200 || login1["success"] != true {
		t.Fatalf("login alice failed: %d %+v", code, login1)
	}
	lData := login1["data"].(map[string]any)
	adminToken := lData["accessToken"].(string)
	refreshToken := lData["refreshToken"].(string)
	userObj := lData["user"].(map[string]any)
	if userObj["isAdmin"] != true {
		t.Fatalf("expected first user alice to be promoted to platform admin, got %+v", userObj)
	}

	// 3. Turn ON userRegistrationReviewEnabled via optimistic locking feature switch
	code, sw1 := doJSON(t, "PUT", srv.URL+"/api/platform/feature-switches", adminToken, map[string]any{
		"userRegistrationReviewEnabled": true,
		"userRegistrationReviewVersion": 0,
	})
	if code != 200 || sw1["success"] != true {
		t.Fatalf("enable registration review failed: %d %+v", code, sw1)
	}
	// Stale version 0 must return 39001 FEATURE_SWITCH_VERSION_CONFLICT
	_, swConflict := doJSON(t, "PUT", srv.URL+"/api/platform/feature-switches", adminToken, map[string]any{
		"userRegistrationReviewEnabled": false,
		"userRegistrationReviewVersion": 0,
	})
	if swConflict["code"] != "39001" {
		t.Fatalf("expected optimistic lock 39001, got %+v", swConflict)
	}

	// 4. Register second user bob -> enters PENDING_REVIEW (status=2), login returns 37012 with administratorContacts
	_, regBob := doJSON(t, "POST", srv.URL+"/api/auth/register", "", map[string]any{
		"username": "bob",
		"password": "password123",
		"email":    "bob@example.com",
	})
	bobData := regBob["data"].(map[string]any)
	if bobData["reviewRequired"] != true {
		t.Fatalf("expected reviewRequired=true for bob, got %+v", bobData)
	}
	bobID := int64(bobData["id"].(float64))

	code, loginBobPending := doJSON(t, "POST", srv.URL+"/api/auth/login", "", map[string]any{
		"username": "bob",
		"password": "password123",
	})
	if code != 200 || loginBobPending["code"] != "37012" {
		t.Fatalf("expected HTTP 200 code 37012 on pending review login, got %d %+v", code, loginBobPending)
	}

	// Approve bob as platform admin
	_, revResp := doJSON(t, "POST", srv.URL+"/api/platform/users/"+jsonNumber(bobID)+"/registration-review", adminToken, map[string]any{
		"decision": "APPROVE",
	})
	if revResp["success"] != true {
		t.Fatalf("approve bob failed: %+v", revResp)
	}

	// Now bob can log in and is NOT admin; bob calling admin endpoint gets HTTP 403 / 10403
	_, loginBobOK := doJSON(t, "POST", srv.URL+"/api/auth/login", "", map[string]any{
		"username": "bob",
		"password": "password123",
	})
	bobToken := loginBobOK["data"].(map[string]any)["accessToken"].(string)
	code403, _ := doJSON(t, "GET", srv.URL+"/api/platform/users", bobToken, nil)
	if code403 != 403 {
		t.Fatalf("expected HTTP 403 for non-admin bob on /api/platform/users, got %d", code403)
	}

	// 5. User settings `ui.locale` upsert & read
	_, putLocale := doJSON(t, "PUT", srv.URL+"/api/users/me/settings/ui.locale", bobToken, map[string]any{
		"valueJson": `"en-US"`,
	})
	if putLocale["success"] != true {
		t.Fatalf("put ui.locale failed: %+v", putLocale)
	}

	// 6. Upload static SVG logo & verify CSP headers; reject XSS script SVG
	badSVG := `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`
	if status := uploadLogo(t, srv.URL+"/api/platform/branding/logo", adminToken, "bad.svg", "image/svg+xml", badSVG); status != 400 {
		t.Fatalf("expected 400 for script-bearing SVG logo, got %d", status)
	}
	goodSVG := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10" fill="#f97316"/></svg>`
	if status := uploadLogo(t, srv.URL+"/api/platform/branding/logo", adminToken, "good.svg", "image/svg+xml", goodSVG); status != 200 {
		t.Fatalf("expected 200 for clean static SVG logo, got %d", status)
	}
	logoGet, _ := http.Get(srv.URL + "/api/platform/branding/logo")
	if logoGet.StatusCode != 200 || !strings.Contains(logoGet.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("unexpected logo response: status=%d csp=%q", logoGet.StatusCode, logoGet.Header.Get("Content-Security-Policy"))
	}
	_ = logoGet.Body.Close()

	// 7. System Settings AES-GCM encryption + masking & Audit Log riskLevel inside a workspace
	adminUID := int64(lData["userId"].(float64))
	res, err := deps.Store.DB.Exec(`INSERT INTO org (name, active_name_key, slug, owner_id, status, is_deleted, version) VALUES ('CoreWS', 'CoreWS', 'corews', ?, 0, 0, 0)`, adminUID)
	if err != nil {
		t.Fatalf("seed org: %v", err)
	}
	wsID, _ := res.LastInsertId()
	roles, err := EnsureWorkspaceBuiltinRoles(context.Background(), deps, wsID, adminUID)
	if err != nil {
		t.Fatalf("seed builtin roles: %v", err)
	}
	if _, err := deps.Store.DB.Exec(`INSERT INTO org_member (tenant_id, user_id, status, access_level, role_id, joined_at, is_deleted) VALUES (?, ?, 0, 'ADMIN', ?, CURRENT_TIMESTAMP, 0)`, wsID, adminUID, roles["ADMIN"]); err != nil {
		t.Fatalf("seed org_member: %v", err)
	}
	if _, err := deps.Store.DB.Exec(`INSERT INTO audit_log (tenant_id, actor_id, module, action, target_type, target_id, detail_json) VALUES (?, ?, 'AGENT', 'FORCE_PUBLISH', 'agent', 1, '{"actorType":"HUMAN"}')`, wsID, adminUID); err != nil {
		t.Fatalf("seed audit_log: %v", err)
	}

	_, refResp := doJSON(t, "POST", srv.URL+"/api/auth/refresh", "", map[string]any{
		"refreshToken": refreshToken,
		"workspaceId":  wsID,
		"userActivity": true,
	})
	wsToken := refResp["data"].(map[string]any)["accessToken"].(string)

	_, setPut := doJSON(t, "PUT", srv.URL+"/api/settings/AI", wsToken, map[string]any{
		"items": []map[string]any{
			{"key": "openai_api_key", "valueJson": "sk-very-secret-key-9999", "secret": true},
		},
	})
	if setPut["success"] != true {
		t.Fatalf("put secret setting failed: %+v", setPut)
	}
	_, setGet := doJSON(t, "GET", srv.URL+"/api/settings/AI", wsToken, nil)
	items := setGet["data"].([]any)
	maskedVal := items[0].(map[string]any)["valueJson"].(string)
	if strings.Contains(maskedVal, "sk-very-secret") || !strings.Contains(maskedVal, "****") {
		t.Fatalf("expected masked encrypted secret, got %q", maskedVal)
	}

	_, auditsResp := doJSON(t, "GET", srv.URL+"/api/audit-logs?riskLevel=high", wsToken, nil)
	audits := auditsResp["data"].([]any)
	if len(audits) != 1 || audits[0].(map[string]any)["riskLevel"] != "high" {
		t.Fatalf("expected 1 high-risk audit log, got %+v", audits)
	}

	// 8. Enterprise Federation OIDC IdP & Connection CRUD + /start 303 redirect with PKCE S256
	_, idpResp := doJSON(t, "POST", srv.URL+"/api/platform/federation/idps", adminToken, map[string]any{
		"name":        "Corp Okta",
		"description": "Enterprise OIDC",
	})
	idpID := int64(idpResp["data"].(map[string]any)["id"].(float64))

	_, connResp := doJSON(t, "POST", srv.URL+"/api/platform/federation/connections", adminToken, map[string]any{
		"idpId":            idpID,
		"name":             "Okta OIDC",
		"protocol":         "OIDC",
		"issuer":           "https://okta.example.com",
		"oidcAuthorizeUrl": "https://okta.example.com/oauth2/v1/authorize",
		"oidcTokenUrl":     "https://okta.example.com/oauth2/v1/token",
		"oidcJwksUrl":      "https://okta.example.com/oauth2/v1/keys",
		"clientId":         "aw-client",
		"clientSecret":     "super-oidc-secret-1234",
		"autoProvision":    1,
	})
	if connResp["success"] != true {
		t.Fatalf("create OIDC connection failed: %+v", connResp)
	}
	connData := connResp["data"].(map[string]any)
	if connData["autoProvision"] != true || connData["clientSecretConfigured"] != true {
		t.Fatalf("expected boolean autoProvision=true and masked secret in VO, got %+v", connData)
	}
	connID := int64(connData["id"].(float64))

	noRedirectClient := &http.Client{
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}
	startResp, err := noRedirectClient.Get(srv.URL + "/api/auth/sso/" + jsonNumber(connID) + "/start?next=/workbench")
	if err != nil {
		t.Fatalf("sso start failed: %v", err)
	}
	_ = startResp.Body.Close()
	if startResp.StatusCode != http.StatusSeeOther || !strings.Contains(startResp.Header.Get("Location"), "code_challenge_method=S256") {
		t.Fatalf("expected 303 redirect with PKCE S256, got %d loc=%q", startResp.StatusCode, startResp.Header.Get("Location"))
	}
}

func TestSecurityPurposeTokensEmailPolicyAndSessionRevocation(t *testing.T) {
	srv, deps := setupPhase1TestServer(t)

	// Register initial admin user
	code, regAdmin := doJSON(t, "POST", srv.URL+"/api/auth/register", "", map[string]any{
		"username": "secadmin",
		"password": "password123",
		"email":    "secadmin@corp.example.com",
		"nickname": "Sec Admin",
	})
	if code != 200 || regAdmin["success"] != true {
		t.Fatalf("register secadmin failed: %d %+v", code, regAdmin)
	}
	adminUID := int64(regAdmin["data"].(map[string]any)["id"].(float64))

	// 1. C1 Regression: Purpose-scoped and subject-scoped JWTs stripped of prefix MUST return 401 on session endpoints
	purposeJWT, err := deps.JWT.SignUserPurpose(adminUID, "cli_doc_download", 1800)
	if err != nil {
		t.Fatalf("SignUserPurpose: %v", err)
	}
	if code, _ := doJSON(t, "GET", srv.URL+"/api/users/me/profile", purposeJWT, nil); code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for purpose-scoped JWT on /api/users/me/profile, got %d", code)
	}
	scopedJWT, err := deps.JWT.SignScoped(adminUID, 1, "dispatch-mcp", 42, 1800)
	if err != nil {
		t.Fatalf("SignScoped: %v", err)
	}
	if code, _ := doJSON(t, "GET", srv.URL+"/api/workspaces", scopedJWT, nil); code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for dispatch-scoped JWT on /api/workspaces, got %d", code)
	}

	// 2. H1 Regression: Platform email suffix whitelist & single-use verification proof enforcement on registration
	_, err = deps.Store.Conn(context.Background()).ExecContext(
		context.Background(),
		`INSERT OR REPLACE INTO platform_email_policy (id, verification_enabled, suffix_restriction_enabled, allowed_suffixes)
		 VALUES (1, 1, 1, 'corp.example.com')`,
	)
	if err != nil {
		t.Fatalf("enable platform_email_policy: %v", err)
	}

	// Empty email rejected when suffix restriction enabled (51006)
	_, emptyEmail := doJSON(t, "POST", srv.URL+"/api/auth/register", "", map[string]any{
		"username": "noemail",
		"password": "password123",
	})
	if emptyEmail["code"] != "51006" {
		t.Fatalf("expected 51006 for missing email when suffix restriction is enabled, got %+v", emptyEmail)
	}

	// Disallowed suffix rejected (51006)
	_, badSuffix := doJSON(t, "POST", srv.URL+"/api/auth/register", "", map[string]any{
		"username": "intruder",
		"password": "password123",
		"email":    "intruder@gmail.com",
	})
	if badSuffix["code"] != "51006" {
		t.Fatalf("expected 51006 for disallowed email domain, got %+v", badSuffix)
	}

	// Allowed suffix without proof rejected (51008)
	_, noProof := doJSON(t, "POST", srv.URL+"/api/auth/register", "", map[string]any{
		"username": "bobcorp",
		"password": "password123",
		"email":    "bob@corp.example.com",
	})
	if noProof["code"] != "51008" {
		t.Fatalf("expected 51008 for missing emailVerificationProof, got %+v", noProof)
	}

	// Valid single-use proof succeeds once, then replay fails
	proofToken := "awevp_test_register_proof_001"
	deps.KV.Set("aw:email:proof:"+proofToken, `{"purpose":"REGISTER","userId":null,"email":"bob@corp.example.com"}`, 600_000_000_000)
	code, okReg := doJSON(t, "POST", srv.URL+"/api/auth/register", "", map[string]any{
		"username":               "bobcorp",
		"password":               "password123",
		"email":                  "bob@corp.example.com",
		"emailVerificationProof": proofToken,
	})
	if code != 200 || okReg["success"] != true {
		t.Fatalf("expected registration with valid proof to succeed, got %d %+v", code, okReg)
	}
	_, replayReg := doJSON(t, "POST", srv.URL+"/api/auth/register", "", map[string]any{
		"username":               "bobcorp2",
		"password":               "password123",
		"email":                  "bob@corp.example.com",
		"emailVerificationProof": proofToken,
	})
	if replayReg["code"] != "51008" {
		t.Fatalf("expected replayed proof to be rejected with 51008, got %+v", replayReg)
	}

	// 3. M3 Regression: Logout blacklists current JTI; password change revokes older sessions while allowing immediate re-login
	_, loginA := doJSON(t, "POST", srv.URL+"/api/auth/login", "", map[string]any{
		"username": "secadmin",
		"password": "password123",
	})
	tokA := loginA["data"].(map[string]any)["accessToken"].(string)
	_, loginB := doJSON(t, "POST", srv.URL+"/api/auth/login", "", map[string]any{
		"username": "secadmin",
		"password": "password123",
	})
	tokB := loginB["data"].(map[string]any)["accessToken"].(string)

	// Logout tokA -> tokA immediately 401, tokB still valid until password change
	_, _ = doJSON(t, "POST", srv.URL+"/api/auth/logout", tokA, map[string]any{})
	if c, _ := doJSON(t, "GET", srv.URL+"/api/users/me/profile", tokA, nil); c != http.StatusUnauthorized {
		t.Fatalf("expected 401 on logged-out token tokA, got %d", c)
	}
	if c, _ := doJSON(t, "GET", srv.URL+"/api/users/me/profile", tokB, nil); c != http.StatusOK {
		t.Fatalf("expected 200 on sibling session tokB before password change, got %d", c)
	}

	// Change password using tokB -> tokB revoked AND another older session tokOld also revoked, while immediate re-login tokC works!
	_, loginOld := doJSON(t, "POST", srv.URL+"/api/auth/login", "", map[string]any{
		"username": "secadmin",
		"password": "password123",
	})
	tokOld := loginOld["data"].(map[string]any)["accessToken"].(string)

	cPwd, pwdResp := doJSON(t, "PUT", srv.URL+"/api/users/me/password", tokB, map[string]any{
		"oldPassword": "password123",
		"newPassword": "newpassword456",
	})
	if cPwd != 200 || pwdResp["success"] != true {
		t.Fatalf("change password failed: %d %+v", cPwd, pwdResp)
	}
	if c, _ := doJSON(t, "GET", srv.URL+"/api/users/me/profile", tokOld, nil); c != http.StatusUnauthorized {
		t.Fatalf("expected 401 on pre-password-change token tokOld, got %d", c)
	}

	cLoginNew, loginNew := doJSON(t, "POST", srv.URL+"/api/auth/login", "", map[string]any{
		"username": "secadmin",
		"password": "newpassword456",
	})
	if cLoginNew != 200 || loginNew["success"] != true {
		t.Fatalf("re-login with new password failed: %d %+v", cLoginNew, loginNew)
	}
	tokC := loginNew["data"].(map[string]any)["accessToken"].(string)
	if c, _ := doJSON(t, "GET", srv.URL+"/api/users/me/profile", tokC, nil); c != http.StatusOK {
		t.Fatalf("expected 200 on immediate post-password-change login token tokC, got %d", c)
	}
}

func jsonNumber(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func uploadLogo(t *testing.T, url, token, filename, contentType, content string) int {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", `form-data; name="file"; filename="`+filename+`"`)
	h.Set("Content-Type", contentType)
	part, err := mw.CreatePart(h)
	if err != nil {
		t.Fatalf("create part: %v", err)
	}
	_, _ = part.Write([]byte(content))
	_ = mw.Close()

	req, _ := http.NewRequest("POST", url, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("upload logo req: %v", err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}
