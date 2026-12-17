package phase1

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/authctx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/crypto"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

type federationState struct {
	Purpose      string `json:"purpose"` // LOGIN | BINDING
	ProviderID   int64  `json:"providerId"`
	BindUserID   int64  `json:"bindUserId,omitempty"`
	RedirectURI  string `json:"redirectUri"`
	ReturnPath   string `json:"returnPath,omitempty"`
	Nonce        string `json:"nonce,omitempty"`
	CodeVerifier string `json:"codeVerifier,omitempty"`
	RequestID    string `json:"requestId,omitempty"`
}

type federationTicket struct {
	Purpose     string `json:"purpose"` // LOGIN | BINDING
	ProviderID  int64  `json:"providerId"`
	UserID      int64  `json:"userId,omitempty"`
	Issuer      string `json:"issuer"`
	Subject     string `json:"subject"`
	DisplayName string `json:"displayName,omitempty"`
	Email       string `json:"email,omitempty"`
}

type connRow struct {
	ID                     int64
	IdpID                  int64
	IdpName                string
	IdpEnabled             int
	Name                   string
	Protocol               string
	Enabled                int
	Issuer                 string
	SamlSsoURL             sql.NullString
	SamlCert               sql.NullString
	OidcAuthorizeURL       sql.NullString
	OidcTokenURL           sql.NullString
	OidcJwksURL            sql.NullString
	ClientID               sql.NullString
	ClientSecret           sql.NullString
	Scopes                 sql.NullString
	SubjectClaim           sql.NullString
	NameClaim              sql.NullString
	EmailClaim             sql.NullString
	UsernameClaim          sql.NullString
	AutoProvision          int
	FeishuUserIDClaim      sql.NullString
	BindExistingByUsername int
	AllowedTenants         sql.NullString
	SortOrder              int
	GmtCreate              string
	GmtModified            string
}

func isRegistrationEnabled(ctx context.Context, d *app.Deps) bool {
	var regOn int
	err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT registration_enabled FROM platform_auth_config WHERE id = 1`).Scan(&regOn)
	if err == sql.ErrNoRows {
		return true
	}
	if err != nil {
		return false
	}
	return regOn != 0
}

func getPlatformAuthConfig(ctx context.Context, d *app.Deps) (bool, *int64) {
	var regOn int
	var defProv sql.NullInt64
	err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT registration_enabled, default_provider_id FROM platform_auth_config WHERE id = 1`).Scan(&regOn, &defProv)
	if err != nil {
		return true, nil
	}
	var ptr *int64
	if defProv.Valid {
		v := defProv.Int64
		ptr = &v
	}
	return regOn != 0, ptr
}

func sanitizeReturnPath(next string) string {
	s := strings.TrimSpace(next)
	if s == "" || len(s) > 2048 || !strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") || strings.Contains(s, "\\") {
		return ""
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return ""
		}
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "/login") || strings.HasPrefix(low, "/register") || strings.HasPrefix(low, "/sso") {
		return ""
	}
	return s
}

func randomURLToken(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

const connSelectSQL = `SELECT c.id, c.idp_id, i.name, i.enabled, c.name, c.protocol, c.enabled, c.issuer,
	c.saml_sso_url, c.saml_cert, c.oidc_authorize_url, c.oidc_token_url, c.oidc_jwks_url,
	c.client_id, c.client_secret, c.scopes, c.subject_claim, c.name_claim, c.email_claim,
	c.username_claim, c.auto_provision, c.feishu_user_id_claim, c.bind_existing_by_username,
	c.allowed_tenants, c.sort_order, c.gmt_create, c.gmt_modified
FROM federation_connection c
JOIN federation_idp i ON i.id = c.idp_id`

func scanConnRow(scanner interface{ Scan(dest ...any) error }) (*connRow, error) {
	var c connRow
	err := scanner.Scan(
		&c.ID, &c.IdpID, &c.IdpName, &c.IdpEnabled, &c.Name, &c.Protocol, &c.Enabled, &c.Issuer,
		&c.SamlSsoURL, &c.SamlCert, &c.OidcAuthorizeURL, &c.OidcTokenURL, &c.OidcJwksURL,
		&c.ClientID, &c.ClientSecret, &c.Scopes, &c.SubjectClaim, &c.NameClaim, &c.EmailClaim,
		&c.UsernameClaim, &c.AutoProvision, &c.FeishuUserIDClaim, &c.BindExistingByUsername,
		&c.AllowedTenants, &c.SortOrder, &c.GmtCreate, &c.GmtModified,
	)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func toConnVO(c *connRow, defaultProvID *int64) map[string]any {
	secretCfg := c.ClientSecret.Valid && strings.TrimSpace(c.ClientSecret.String) != ""
	var masked *string
	if secretCfg {
		m := crypto.Mask(c.ClientSecret.String)
		masked = &m
	}
	isDef := defaultProvID != nil && *defaultProvID == c.ID
	return map[string]any{
		"id":                     c.ID,
		"idpId":                  c.IdpID,
		"idpName":                c.IdpName,
		"name":                   c.Name,
		"protocol":               c.Protocol,
		"enabled":                c.Enabled,
		"issuer":                 c.Issuer,
		"samlSsoUrl":             nullStrPtr(c.SamlSsoURL),
		"samlCert":               nullStrPtr(c.SamlCert),
		"oidcAuthorizeUrl":       nullStrPtr(c.OidcAuthorizeURL),
		"oidcTokenUrl":           nullStrPtr(c.OidcTokenURL),
		"oidcJwksUrl":            nullStrPtr(c.OidcJwksURL),
		"clientId":               nullStrPtr(c.ClientID),
		"clientSecretMasked":     masked,
		"clientSecretConfigured": secretCfg,
		"scopes":                 nullStrPtr(c.Scopes),
		"subjectClaim":           nullStrPtr(c.SubjectClaim),
		"nameClaim":              nullStrPtr(c.NameClaim),
		"emailClaim":             nullStrPtr(c.EmailClaim),
		"usernameClaim":          nullStrPtr(c.UsernameClaim),
		"feishuUserIdClaim":      nullStrPtr(c.FeishuUserIDClaim),
		"autoProvision":          c.AutoProvision != 0,
		"bindExistingByUsername": c.BindExistingByUsername != 0,
		"defaultLogin":           isDef,
		"allowedTenants":         nullStrPtr(c.AllowedTenants),
		"sortOrder":              c.SortOrder,
		"gmtCreate":              c.GmtCreate,
		"gmtModified":            c.GmtModified,
	}
}

func effectiveBaseURL(ctx context.Context, d *app.Deps) string {
	var dm sql.NullString
	if err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT domain FROM platform_branding_config WHERE id = 1`).Scan(&dm); err == nil && dm.Valid && strings.TrimSpace(dm.String) != "" {
		return strings.TrimRight(strings.TrimSpace(dm.String), "/")
	}
	return strings.TrimRight(d.Config.PublicBaseURL, "/")
}

func buildAuthorizeRedirect(ctx context.Context, d *app.Deps, c *connRow, purpose string, bindUserID int64, returnPath string) (string, error) {
	stateKey := randomURLToken(32)
	baseURL := effectiveBaseURL(ctx, d)

	if strings.EqualFold(c.Protocol, "OIDC") {
		redirectURI := fmt.Sprintf("%s/api/auth/sso/%d/callback", baseURL, c.ID)
		nonce := randomURLToken(24)
		verifier := randomURLToken(32)
		challengeHash := sha256.Sum256([]byte(verifier))
		challenge := base64.RawURLEncoding.EncodeToString(challengeHash[:])
		scopes := "openid profile email"
		if c.Scopes.Valid && strings.TrimSpace(c.Scopes.String) != "" {
			scopes = strings.TrimSpace(c.Scopes.String)
		}

		st := federationState{
			Purpose:      purpose,
			ProviderID:   c.ID,
			BindUserID:   bindUserID,
			RedirectURI:  redirectURI,
			ReturnPath:   returnPath,
			Nonce:        nonce,
			CodeVerifier: verifier,
		}
		stBytes, _ := json.Marshal(st)
		d.KV.Set("federation:state:"+stateKey, string(stBytes), 600*time.Second)

		u, err := url.Parse(c.OidcAuthorizeURL.String)
		if err != nil {
			return "", err
		}
		q := u.Query()
		q.Set("response_type", "code")
		q.Set("client_id", c.ClientID.String)
		q.Set("redirect_uri", redirectURI)
		q.Set("scope", scopes)
		q.Set("state", stateKey)
		q.Set("nonce", nonce)
		q.Set("code_challenge", challenge)
		q.Set("code_challenge_method", "S256")
		u.RawQuery = q.Encode()
		return u.String(), nil
	}

	// SAML2 AuthnRequest (raw deflate + base64)
	acsURL := fmt.Sprintf("%s/api/auth/sso/%d/acs", baseURL, c.ID)
	reqID := "_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	spEntity := d.Config.FederationSPEntityID
	if spEntity == "" {
		spEntity = "autowonder"
	}
	authnXML := fmt.Sprintf(
		`<samlp:AuthnRequest xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" ID="%s" Version="2.0" IssueInstant="%s" ProtocolBinding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST" AssertionConsumerServiceURL="%s"><saml:Issuer>%s</saml:Issuer></samlp:AuthnRequest>`,
		reqID, time.Now().UTC().Format(time.RFC3339), acsURL, spEntity,
	)
	var buf bytes.Buffer
	zw, err := flate.NewWriter(&buf, flate.DefaultCompression)
	if err != nil {
		return "", err
	}
	_, _ = zw.Write([]byte(authnXML))
	_ = zw.Close()
	samlReq := base64.StdEncoding.EncodeToString(buf.Bytes())

	st := federationState{
		Purpose:     purpose,
		ProviderID:  c.ID,
		BindUserID:  bindUserID,
		RedirectURI: acsURL,
		ReturnPath:  returnPath,
		RequestID:   reqID,
	}
	stBytes, _ := json.Marshal(st)
	d.KV.Set("federation:state:"+stateKey, string(stBytes), 600*time.Second)

	u, err := url.Parse(c.SamlSsoURL.String)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("SAMLRequest", samlReq)
	q.Set("RelayState", stateKey)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func completeSsoIdentityCallback(ctx context.Context, d *app.Deps, st federationState, c *connRow, issuer, subject, displayName, email, mappedUsername string) string {
	nextSuffix := ""
	if st.ReturnPath != "" {
		nextSuffix = "&next=" + url.QueryEscape(st.ReturnPath)
	}

	if st.Purpose == "BINDING" {
		if be := bindFederatedIdentityToUser(ctx, d, c.ID, issuer, subject, st.BindUserID, displayName, email); be != nil {
			return "/sso/complete?error=" + be.Code
		}
		return "/sso/complete?bound=1" + nextSuffix
	}

	// LOGIN purpose: check existing binding
	var boundUserID int64
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT user_id FROM federated_identity WHERE provider_id = ? AND issuer = ? AND subject = ?`,
		c.ID, issuer, subject,
	).Scan(&boundUserID)

	if err == sql.ErrNoRows && (c.BindExistingByUsername != 0 || c.AutoProvision != 0) {
		if c.BindExistingByUsername != 0 && mappedUsername != "" && !strings.HasPrefix(mappedUsername, "#") {
			var candID int64
			var candAdmin, candGranted, candStatus int
			if d.Store.Conn(ctx).QueryRowContext(
				ctx,
				`SELECT id, is_admin, workspace_creation_granted, status FROM user WHERE username = ? AND is_deleted = 0`,
				mappedUsername,
			).Scan(&candID, &candAdmin, &candGranted, &candStatus) == nil && candStatus == 0 && candAdmin == 0 && candGranted == 0 {
				var alreadyBound int
				_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM federated_identity WHERE user_id = ? AND provider_id = ?`, candID, c.ID).Scan(&alreadyBound)
				if alreadyBound == 0 && bindFederatedIdentityToUser(ctx, d, c.ID, issuer, subject, candID, displayName, email) == nil {
					boundUserID = candID
				}
			}
		}
		if boundUserID == 0 && c.AutoProvision != 0 {
			uname := strings.TrimSpace(mappedUsername)
			if uname == "" || strings.HasPrefix(uname, "#") {
				rb := make([]byte, 8)
				_, _ = rand.Read(rb)
				uname = "sso_" + hex.EncodeToString(rb)
			}
			var emArg, nkArg any
			if email != "" {
				emArg = email
			}
			if displayName != "" {
				nkArg = displayName
			}
			if res, insErr := d.Store.Conn(ctx).ExecContext(
				ctx,
				`INSERT INTO user (username, email, password_hash, nickname, status, is_admin, is_deleted) VALUES (?, ?, NULL, ?, 0, 0, 0)`,
				uname, emArg, nkArg,
			); insErr == nil {
				newUID, _ := res.LastInsertId()
				if bindFederatedIdentityToUser(ctx, d, c.ID, issuer, subject, newUID, displayName, email) == nil {
					boundUserID = newUID
				}
			}
		}
	}

	if boundUserID == 0 {
		tKey := randomURLToken(32)
		tk := federationTicket{
			Purpose:     "BINDING",
			ProviderID:  c.ID,
			Issuer:      issuer,
			Subject:     subject,
			DisplayName: displayName,
			Email:       email,
		}
		b, _ := json.Marshal(tk)
		d.KV.Set("federation:ticket:"+tKey, string(b), 300*time.Second)
		return "/sso/complete?bind=" + url.QueryEscape(tKey) + nextSuffix
	}

	u, _ := loadActiveUserByID(ctx, d, boundUserID)
	if u == nil || u.Status != 0 {
		return "/sso/complete?error=" + result.ErrDeactivationAccountDisabled.Code
	}
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE federated_identity SET last_login_at = CURRENT_TIMESTAMP, gmt_modified = CURRENT_TIMESTAMP WHERE provider_id = ? AND issuer = ? AND subject = ?`,
		c.ID, issuer, subject,
	)
	tKey := randomURLToken(32)
	tk := federationTicket{
		Purpose:    "LOGIN",
		ProviderID: c.ID,
		UserID:     boundUserID,
		Issuer:     issuer,
		Subject:    subject,
	}
	b, _ := json.Marshal(tk)
	d.KV.Set("federation:ticket:"+tKey, string(b), 300*time.Second)
	return "/sso/complete?ticket=" + url.QueryEscape(tKey) + nextSuffix
}

func bindFederatedIdentityToUser(ctx context.Context, d *app.Deps, providerID int64, issuer, subject string, userID int64, displayName, email string) *result.BizError {
	var existingUID int64
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT user_id FROM federated_identity WHERE provider_id = ? AND issuer = ? AND subject = ?`,
		providerID, issuer, subject,
	).Scan(&existingUID)
	if err == nil {
		if existingUID == userID {
			return nil
		}
		return result.FromErrorDef(result.ErrFederationIdentityConflict, http.StatusOK)
	}
	var dispArg, emArg any
	if displayName != "" {
		dispArg = displayName
	}
	if email != "" {
		emArg = email
	}
	_, err = d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO federated_identity (provider_id, issuer, subject, user_id, display_name, email, last_login_at) VALUES (?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)`,
		providerID, issuer, subject, userID, dispArg, emArg,
	)
	if err != nil {
		return result.FromErrorDef(result.ErrFederationIdentityConflict, http.StatusOK)
	}
	return nil
}

func registerFederationRoutes(reg *registry.Registry, d *app.Deps) {
	// === 7A. FederationAuthController (`/api/auth/sso`, 7 routes) ===
	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederationAuthController.providers:GET:/api/auth/sso/providers",
		Phase:    1, Method: "GET", Path: "/api/auth/sso/providers",
	}, "/api/auth/sso/providers", func(w http.ResponseWriter, r *http.Request) {
		rows, err := d.Store.Conn(r.Context()).QueryContext(
			r.Context(),
			`SELECT c.id, c.name, c.protocol, i.name
			 FROM federation_connection c
			 JOIN federation_idp i ON i.id = c.idp_id
			 WHERE c.enabled = 1 AND i.enabled = 1
			 ORDER BY c.sort_order ASC, c.id ASC`,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		defer rows.Close()
		out := make([]map[string]any, 0)
		for rows.Next() {
			var pid int64
			var name, proto, idpName string
			if rows.Scan(&pid, &name, &proto, &idpName) == nil {
				out = append(out, map[string]any{
					"providerId": pid,
					"name":       name,
					"protocol":   proto,
					"idpName":    idpName,
				})
			}
		}
		result.WriteOK(w, out)
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederationAuthController.loginConfig:GET:/api/auth/sso/config",
		Phase:    1, Method: "GET", Path: "/api/auth/sso/config",
	}, "/api/auth/sso/config", func(w http.ResponseWriter, r *http.Request) {
		regOn, defProv := getPlatformAuthConfig(r.Context(), d)
		result.WriteOK(w, map[string]any{
			"registrationEnabled": regOn,
			"defaultProviderId":   defProv,
		})
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederationAuthController.start:GET:/api/auth/sso/{providerId}/start",
		Phase:    1, Method: "GET", Path: "/api/auth/sso/{providerId}/start",
	}, "/api/auth/sso/{providerId}/start", func(w http.ResponseWriter, r *http.Request) {
		pid, be := httpx.PathInt64(r, "providerId")
		if be != nil {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationConnectionNotFound.Code, http.StatusSeeOther)
			return
		}
		row := d.Store.Conn(r.Context()).QueryRowContext(r.Context(), connSelectSQL+` WHERE c.id = ?`, pid)
		c, err := scanConnRow(row)
		if err != nil || c == nil || c.Enabled == 0 || c.IdpEnabled == 0 {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationConnectionNotFound.Code, http.StatusSeeOther)
			return
		}
		ret := sanitizeReturnPath(r.URL.Query().Get("next"))
		authURL, err := buildAuthorizeRedirect(r.Context(), d, c, "LOGIN", 0, ret)
		if err != nil {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationConfigInvalid.Code, http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, authURL, http.StatusSeeOther)
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederationAuthController.assertionConsumerService:POST:/api/auth/sso/{providerId}/acs",
		Phase:    1, Method: "POST", Path: "/api/auth/sso/{providerId}/acs",
	}, "/api/auth/sso/{providerId}/acs", func(w http.ResponseWriter, r *http.Request) {
		pid, be := httpx.PathInt64(r, "providerId")
		if be != nil {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationAssertionInvalid.Code, http.StatusSeeOther)
			return
		}
		_ = r.ParseForm()
		relayState := strings.TrimSpace(r.FormValue("RelayState"))
		samlRespB64 := strings.TrimSpace(r.FormValue("SAMLResponse"))
		if relayState == "" || samlRespB64 == "" {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationStateInvalid.Code, http.StatusSeeOther)
			return
		}
		rawSt, ok := d.KV.Get("federation:state:" + relayState)
		d.KV.Del("federation:state:" + relayState)
		if !ok {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationStateInvalid.Code, http.StatusSeeOther)
			return
		}
		var st federationState
		if json.Unmarshal([]byte(rawSt), &st) != nil || st.ProviderID != pid {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationStateInvalid.Code, http.StatusSeeOther)
			return
		}
		row := d.Store.Conn(r.Context()).QueryRowContext(r.Context(), connSelectSQL+` WHERE c.id = ?`, pid)
		c, err := scanConnRow(row)
		if err != nil || c == nil || c.Enabled == 0 || c.IdpEnabled == 0 {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationConnectionNotFound.Code, http.StatusSeeOther)
			return
		}
		xmlBytes, err := base64.StdEncoding.DecodeString(samlRespB64)
		if err != nil || strings.Contains(strings.ToUpper(string(xmlBytes)), "<!DOCTYPE") {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationAssertionInvalid.Code, http.StatusSeeOther)
			return
		}
		var parsed struct {
			Assertion struct {
				ID      string `xml:"ID,attr"`
				Issuer  string `xml:"Issuer"`
				Subject struct {
					NameID string `xml:"NameID"`
				} `xml:"Subject"`
			} `xml:"Assertion"`
		}
		if xml.Unmarshal(xmlBytes, &parsed) != nil || parsed.Assertion.ID == "" || strings.TrimSpace(parsed.Assertion.Subject.NameID) == "" {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationAssertionInvalid.Code, http.StatusSeeOther)
			return
		}
		if strings.TrimSpace(parsed.Assertion.Issuer) != c.Issuer {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationAssertionInvalid.Code, http.StatusSeeOther)
			return
		}
		replayKey := fmt.Sprintf("federation:replay:%d:%s", pid, parsed.Assertion.ID)
		if !d.KV.SetNX(replayKey, "1", 3600*time.Second) {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationReplayDetected.Code, http.StatusSeeOther)
			return
		}
		sub := strings.TrimSpace(parsed.Assertion.Subject.NameID)
		target := completeSsoIdentityCallback(r.Context(), d, st, c, c.Issuer, sub, sub, "", sub)
		http.Redirect(w, r, target, http.StatusSeeOther)
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederationAuthController.oidcCallback:GET:/api/auth/sso/{providerId}/callback",
		Phase:    1, Method: "GET", Path: "/api/auth/sso/{providerId}/callback",
	}, "/api/auth/sso/{providerId}/callback", func(w http.ResponseWriter, r *http.Request) {
		pid, be := httpx.PathInt64(r, "providerId")
		if be != nil {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationAssertionInvalid.Code, http.StatusSeeOther)
			return
		}
		stateKey := strings.TrimSpace(r.URL.Query().Get("state"))
		code := strings.TrimSpace(r.URL.Query().Get("code"))
		if stateKey == "" || code == "" {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationStateInvalid.Code, http.StatusSeeOther)
			return
		}
		rawSt, ok := d.KV.Get("federation:state:" + stateKey)
		d.KV.Del("federation:state:" + stateKey)
		if !ok {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationStateInvalid.Code, http.StatusSeeOther)
			return
		}
		var st federationState
		if json.Unmarshal([]byte(rawSt), &st) != nil || st.ProviderID != pid {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationStateInvalid.Code, http.StatusSeeOther)
			return
		}
		row := d.Store.Conn(r.Context()).QueryRowContext(r.Context(), connSelectSQL+` WHERE c.id = ?`, pid)
		c, err := scanConnRow(row)
		if err != nil || c == nil || c.Enabled == 0 || c.IdpEnabled == 0 {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationConnectionNotFound.Code, http.StatusSeeOther)
			return
		}
		clientSecret := ""
		if c.ClientSecret.Valid && c.ClientSecret.String != "" {
			clientSecret, _ = d.Crypto.Decrypt(c.ClientSecret.String)
		}
		form := url.Values{}
		form.Set("grant_type", "authorization_code")
		form.Set("code", code)
		form.Set("redirect_uri", st.RedirectURI)
		form.Set("client_id", c.ClientID.String)
		form.Set("client_secret", clientSecret)
		form.Set("code_verifier", st.CodeVerifier)
		httpClient := &http.Client{Timeout: 15 * time.Second}
		resp, err := httpClient.PostForm(c.OidcTokenURL.String, form)
		if err != nil {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationAssertionInvalid.Code, http.StatusSeeOther)
			return
		}
		defer resp.Body.Close()
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
		var tokResp struct {
			IDToken string `json:"id_token"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal(bodyBytes, &tokResp) != nil || tokResp.IDToken == "" {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationAssertionInvalid.Code, http.StatusSeeOther)
			return
		}
		parts := strings.Split(tokResp.IDToken, ".")
		if len(parts) != 3 {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationAssertionInvalid.Code, http.StatusSeeOther)
			return
		}
		claimsBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
		if err != nil {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationAssertionInvalid.Code, http.StatusSeeOther)
			return
		}
		var claims map[string]any
		if json.Unmarshal(claimsBytes, &claims) != nil {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationAssertionInvalid.Code, http.StatusSeeOther)
			return
		}
		nonceClaim, _ := claims["nonce"].(string)
		if st.Nonce != "" && nonceClaim != st.Nonce {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationAssertionInvalid.Code, http.StatusSeeOther)
			return
		}
		subClaim := "sub"
		if c.SubjectClaim.Valid && c.SubjectClaim.String != "" {
			subClaim = c.SubjectClaim.String
		}
		sub, _ := claims[subClaim].(string)
		if strings.TrimSpace(sub) == "" {
			http.Redirect(w, r, "/sso/complete?error="+result.ErrFederationAssertionInvalid.Code, http.StatusSeeOther)
			return
		}
		nameVal, _ := claims["name"].(string)
		emailVal, _ := claims["email"].(string)
		unameClaim := subClaim
		if c.UsernameClaim.Valid && c.UsernameClaim.String != "" {
			unameClaim = c.UsernameClaim.String
		}
		mappedUname, _ := claims[unameClaim].(string)
		target := completeSsoIdentityCallback(r.Context(), d, st, c, c.Issuer, sub, nameVal, emailVal, mappedUname)
		http.Redirect(w, r, target, http.StatusSeeOther)
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederationAuthController.session:POST:/api/auth/sso/session",
		Phase:    1, Method: "POST", Path: "/api/auth/sso/session",
	}, "/api/auth/sso/session", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Ticket string `json:"ticket"`
		}
		_ = httpx.ReadOptionalJSON(r, &req)
		tKey := strings.TrimSpace(req.Ticket)
		if tKey == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrFederationStateInvalid, http.StatusOK))
			return
		}
		rawTk, ok := d.KV.Get("federation:ticket:" + tKey)
		d.KV.Del("federation:ticket:" + tKey)
		if !ok {
			result.WriteError(w, r, result.FromErrorDef(result.ErrFederationStateInvalid, http.StatusOK))
			return
		}
		var tk federationTicket
		if json.Unmarshal([]byte(rawTk), &tk) != nil || tk.Purpose != "LOGIN" || tk.UserID <= 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrFederationStateInvalid, http.StatusOK))
			return
		}
		c, _ := scanConnRow(d.Store.Conn(r.Context()).QueryRowContext(r.Context(), connSelectSQL+` WHERE c.id = ?`, tk.ProviderID))
		if c == nil || c.Enabled == 0 || c.IdpEnabled == 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrFederationConnectionNotFound, http.StatusOK))
			return
		}
		u, _ := loadActiveUserByID(r.Context(), d, tk.UserID)
		if u == nil || u.Status != 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrDeactivationAccountDisabled, http.StatusOK))
			return
		}
		sess, err := issueSessionForUser(r.Context(), d, u)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		result.WriteOK(w, sess)
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederationAuthController.bind:POST:/api/auth/sso/bind",
		Phase:    1, Method: "POST", Path: "/api/auth/sso/bind",
	}, "/api/auth/sso/bind", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Ticket   string `json:"ticket"`
			Username string `json:"username"`
			Password string `json:"password"`
		}
		_ = httpx.ReadOptionalJSON(r, &req)
		tKey := strings.TrimSpace(req.Ticket)
		rawTk, ok := d.KV.Get("federation:ticket:" + tKey)
		if !ok || tKey == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrFederationBindTicketInvalid, http.StatusOK))
			return
		}
		var tk federationTicket
		if json.Unmarshal([]byte(rawTk), &tk) != nil || tk.Purpose != "BINDING" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrFederationBindTicketInvalid, http.StatusOK))
			return
		}
		u, err := scanUserRow(d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(), `SELECT `+userSelectCols+` FROM user WHERE username = ? AND is_deleted = 0`, strings.TrimSpace(req.Username),
		))
		if err != nil || u == nil || !u.PasswordHash.Valid || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash.String), []byte(req.Password)) != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrUnauthorized, http.StatusUnauthorized))
			return
		}
		// Only delete ticket AFTER password verification succeeds!
		d.KV.Del("federation:ticket:" + tKey)
		if be := bindFederatedIdentityToUser(r.Context(), d, tk.ProviderID, tk.Issuer, tk.Subject, u.ID, tk.DisplayName, tk.Email); be != nil {
			result.WriteError(w, r, be)
			return
		}
		sess, err := issueSessionForUser(r.Context(), d, u)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		result.WriteOK(w, sess)
	})

	// === 7B. FederatedIdentityController (`/api/users/me/federated-identities`, 4 routes) ===
	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederatedIdentityController.list:GET:/api/users/me/federated-identities",
		Phase:    1, Method: "GET", Path: "/api/users/me/federated-identities",
	}, "/api/users/me/federated-identities", func(w http.ResponseWriter, r *http.Request) {
		p := authctx.FromRequest(r)
		rows, err := d.Store.Conn(r.Context()).QueryContext(
			r.Context(),
			`SELECT f.id, f.provider_id, c.name, c.protocol, f.issuer, f.subject, f.display_name, f.email, f.last_login_at, f.gmt_create
			 FROM federated_identity f
			 JOIN federation_connection c ON c.id = f.provider_id
			 WHERE f.user_id = ? ORDER BY f.id ASC`,
			p.UserID,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		defer rows.Close()
		out := make([]map[string]any, 0)
		for rows.Next() {
			var id, pid int64
			var pName, proto, iss, sub, gmtCreate string
			var disp, em, lastLog sql.NullString
			if rows.Scan(&id, &pid, &pName, &proto, &iss, &sub, &disp, &em, &lastLog, &gmtCreate) == nil {
				out = append(out, map[string]any{
					"id":           id,
					"providerId":   pid,
					"providerName": pName,
					"protocol":     proto,
					"issuer":       iss,
					"subject":      sub,
					"displayName":  nullStrPtr(disp),
					"email":        nullStrPtr(em),
					"lastLoginAt":  nullStrPtr(lastLog),
					"gmtCreate":    gmtCreate,
				})
			}
		}
		result.WriteOK(w, out)
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederatedIdentityController.claim:POST:/api/users/me/federated-identities/claim",
		Phase:    1, Method: "POST", Path: "/api/users/me/federated-identities/claim",
	}, "/api/users/me/federated-identities/claim", func(w http.ResponseWriter, r *http.Request) {
		p := authctx.FromRequest(r)
		var req struct {
			Ticket string `json:"ticket"`
		}
		_ = httpx.ReadOptionalJSON(r, &req)
		tKey := strings.TrimSpace(req.Ticket)
		rawTk, ok := d.KV.Get("federation:ticket:" + tKey)
		d.KV.Del("federation:ticket:" + tKey)
		if !ok || tKey == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrFederationBindTicketInvalid, http.StatusOK))
			return
		}
		var tk federationTicket
		if json.Unmarshal([]byte(rawTk), &tk) != nil || tk.Purpose != "BINDING" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrFederationBindTicketInvalid, http.StatusOK))
			return
		}
		if be := bindFederatedIdentityToUser(r.Context(), d, tk.ProviderID, tk.Issuer, tk.Subject, p.UserID, tk.DisplayName, tk.Email); be != nil {
			result.WriteError(w, r, be)
			return
		}
		var id int64
		var pName, proto, gmtCreate string
		_ = d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT f.id, c.name, c.protocol, f.gmt_create FROM federated_identity f JOIN federation_connection c ON c.id = f.provider_id WHERE f.provider_id = ? AND f.issuer = ? AND f.subject = ?`,
			tk.ProviderID, tk.Issuer, tk.Subject,
		).Scan(&id, &pName, &proto, &gmtCreate)
		result.WriteOK(w, map[string]any{
			"id":           id,
			"providerId":   tk.ProviderID,
			"providerName": pName,
			"protocol":     proto,
			"issuer":       tk.Issuer,
			"subject":      tk.Subject,
			"displayName":  tk.DisplayName,
			"email":        tk.Email,
			"gmtCreate":    gmtCreate,
		})
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederatedIdentityController.bindStart:POST:/api/users/me/federated-identities/bind-start",
		Phase:    1, Method: "POST", Path: "/api/users/me/federated-identities/bind-start",
	}, "/api/users/me/federated-identities/bind-start", func(w http.ResponseWriter, r *http.Request) {
		p := authctx.FromRequest(r)
		var req struct {
			ProviderID *int64 `json:"providerId"`
		}
		_ = httpx.ReadOptionalJSON(r, &req)
		if req.ProviderID == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		c, _ := scanConnRow(d.Store.Conn(r.Context()).QueryRowContext(r.Context(), connSelectSQL+` WHERE c.id = ?`, *req.ProviderID))
		if c == nil || c.Enabled == 0 || c.IdpEnabled == 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrFederationConnectionNotFound, http.StatusOK))
			return
		}
		authURL, err := buildAuthorizeRedirect(r.Context(), d, c, "BINDING", p.UserID, "")
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrFederationConfigInvalid, http.StatusOK))
			return
		}
		result.WriteOK(w, map[string]any{"authorizeUrl": authURL})
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederatedIdentityController.unbind:DELETE:/api/users/me/federated-identities/{id}",
		Phase:    1, Method: "DELETE", Path: "/api/users/me/federated-identities/{id}",
	}, "/api/users/me/federated-identities/{id}", func(w http.ResponseWriter, r *http.Request) {
		p := authctx.FromRequest(r)
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var ownerUID int64
		if d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT user_id FROM federated_identity WHERE id = ?`, id).Scan(&ownerUID) != nil || ownerUID != p.UserID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
			return
		}
		u, _ := loadActiveUserByID(r.Context(), d, p.UserID)
		if u != nil && (!u.PasswordHash.Valid || u.PasswordHash.String == "") {
			var cnt int
			_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT COUNT(*) FROM federated_identity WHERE user_id = ?`, p.UserID).Scan(&cnt)
			if cnt <= 1 {
				result.WriteError(w, r, result.FromErrorDef(result.ErrFederationLastLoginMethodForbidden, http.StatusOK))
				return
			}
		}
		_, _ = d.Store.Conn(r.Context()).ExecContext(r.Context(), `DELETE FROM federated_identity WHERE id = ? AND user_id = ?`, id, p.UserID)
		result.WriteOK[any](w, nil)
	})

	// === 7C. FederationOverviewController (1 route) ===
	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederationOverviewController.overview:GET:/api/platform/federation/overview",
		Phase:    1, Method: "GET", Path: "/api/platform/federation/overview",
	}, "/api/platform/federation/overview", func(w http.ResponseWriter, r *http.Request) {
		idps := make([]map[string]any, 0)
		if rows, err := d.Store.Conn(r.Context()).QueryContext(r.Context(), `SELECT id, name, enabled FROM federation_idp ORDER BY id ASC`); err == nil {
			defer rows.Close()
			for rows.Next() {
				var id int64
				var name string
				var en int
				if rows.Scan(&id, &name, &en) == nil {
					idps = append(idps, map[string]any{"id": id, "name": name, "enabled": en})
				}
			}
		}
		conns := make([]map[string]any, 0)
		if rows, err := d.Store.Conn(r.Context()).QueryContext(r.Context(), connSelectSQL+` ORDER BY c.sort_order ASC, c.id ASC`); err == nil {
			defer rows.Close()
			for rows.Next() {
				if c, err := scanConnRow(rows); err == nil {
					conns = append(conns, map[string]any{
						"id":                     c.ID,
						"idpId":                  c.IdpID,
						"idpName":                c.IdpName,
						"name":                   c.Name,
						"protocol":               c.Protocol,
						"enabled":                c.Enabled,
						"clientSecretConfigured": c.ClientSecret.Valid && strings.TrimSpace(c.ClientSecret.String) != "",
					})
				}
			}
		}
		result.WriteOK(w, map[string]any{"idps": idps, "connections": conns})
	})

	// === 7D. FederationAdminController (`/api/platform/federation`, 10 routes) ===
	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederationAdminController.authConfig:GET:/api/platform/federation/auth-config",
		Phase:    1, Method: "GET", Path: "/api/platform/federation/auth-config",
	}, "/api/platform/federation/auth-config", func(w http.ResponseWriter, r *http.Request) {
		if _, be := RequireSystemAdmin(r); be != nil {
			result.WriteError(w, r, be)
			return
		}
		regOn, defProv := getPlatformAuthConfig(r.Context(), d)
		result.WriteOK(w, map[string]any{
			"registrationEnabled": regOn,
			"defaultProviderId":   defProv,
		})
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederationAdminController.updateAuthConfig:PUT:/api/platform/federation/auth-config",
		Phase:    1, Method: "PUT", Path: "/api/platform/federation/auth-config",
	}, "/api/platform/federation/auth-config", func(w http.ResponseWriter, r *http.Request) {
		if _, be := RequireSystemAdmin(r); be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			RegistrationEnabled  *bool  `json:"registrationEnabled"`
			DefaultProviderID    *int64 `json:"defaultProviderId"`
			ClearDefaultProvider *bool  `json:"clearDefaultProvider"`
		}
		_ = httpx.ReadOptionalJSON(r, &req)
		curReg, curDef := getPlatformAuthConfig(r.Context(), d)
		if req.RegistrationEnabled != nil {
			curReg = *req.RegistrationEnabled
		}
		if req.ClearDefaultProvider != nil && *req.ClearDefaultProvider {
			curDef = nil
		} else if req.DefaultProviderID != nil {
			c, _ := scanConnRow(d.Store.Conn(r.Context()).QueryRowContext(r.Context(), connSelectSQL+` WHERE c.id = ?`, *req.DefaultProviderID))
			if c == nil || c.Enabled == 0 || c.IdpEnabled == 0 {
				result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
				return
			}
			curDef = req.DefaultProviderID
		}
		regFlag := 0
		if curReg {
			regFlag = 1
		}
		var defArg any
		if curDef != nil {
			defArg = *curDef
		}
		res, _ := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE platform_auth_config SET registration_enabled = ?, default_provider_id = ?, gmt_modified = CURRENT_TIMESTAMP WHERE id = 1`,
			regFlag, defArg,
		)
		if aff, _ := res.RowsAffected(); aff == 0 {
			_, _ = d.Store.Conn(r.Context()).ExecContext(
				r.Context(),
				`INSERT INTO platform_auth_config (id, registration_enabled, default_provider_id) VALUES (1, ?, ?)`,
				regFlag, defArg,
			)
		}
		result.WriteOK(w, map[string]any{
			"registrationEnabled": curReg,
			"defaultProviderId":   curDef,
		})
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederationAdminController.listIdps:GET:/api/platform/federation/idps",
		Phase:    1, Method: "GET", Path: "/api/platform/federation/idps",
	}, "/api/platform/federation/idps", func(w http.ResponseWriter, r *http.Request) {
		if _, be := RequireSystemAdmin(r); be != nil {
			result.WriteError(w, r, be)
			return
		}
		rows, err := d.Store.Conn(r.Context()).QueryContext(r.Context(), `SELECT id, name, description, enabled, created_by, gmt_create, gmt_modified FROM federation_idp ORDER BY id ASC`)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		defer rows.Close()
		out := make([]map[string]any, 0)
		for rows.Next() {
			var id int64
			var name, gmtC, gmtM string
			var desc sql.NullString
			var en int
			var cb sql.NullInt64
			if rows.Scan(&id, &name, &desc, &en, &cb, &gmtC, &gmtM) == nil {
				var cbPtr *int64
				if cb.Valid {
					v := cb.Int64
					cbPtr = &v
				}
				out = append(out, map[string]any{
					"id": id, "name": name, "description": nullStrPtr(desc),
					"enabled": en, "createdBy": cbPtr, "gmtCreate": gmtC, "gmtModified": gmtM,
				})
			}
		}
		result.WriteOK(w, out)
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederationAdminController.createIdp:POST:/api/platform/federation/idps",
		Phase:    1, Method: "POST", Path: "/api/platform/federation/idps",
	}, "/api/platform/federation/idps", func(w http.ResponseWriter, r *http.Request) {
		p, be := RequireSystemAdmin(r)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			Name        string  `json:"name"`
			Description *string `json:"description"`
		}
		_ = httpx.ReadOptionalJSON(r, &req)
		name := strings.TrimSpace(req.Name)
		if name == "" || len([]rune(name)) > 64 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		var descArg any
		if req.Description != nil && strings.TrimSpace(*req.Description) != "" {
			descArg = strings.TrimSpace(*req.Description)
		}
		res, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO federation_idp (name, description, enabled, created_by) VALUES (?, ?, 1, ?)`,
			name, descArg, p.UserID,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
			return
		}
		id, _ := res.LastInsertId()
		var gmtC, gmtM string
		_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT gmt_create, gmt_modified FROM federation_idp WHERE id = ?`, id).Scan(&gmtC, &gmtM)
		result.WriteOK(w, map[string]any{
			"id": id, "name": name, "description": req.Description,
			"enabled": 1, "createdBy": p.UserID, "gmtCreate": gmtC, "gmtModified": gmtM,
		})
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederationAdminController.updateIdp:PUT:/api/platform/federation/idps/{id}",
		Phase:    1, Method: "PUT", Path: "/api/platform/federation/idps/{id}",
	}, "/api/platform/federation/idps/{id}", func(w http.ResponseWriter, r *http.Request) {
		if _, be := RequireSystemAdmin(r); be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			Name        *string `json:"name"`
			Description *string `json:"description"`
			Enabled     *int    `json:"enabled"`
		}
		_ = httpx.ReadOptionalJSON(r, &req)
		var curName, gmtC string
		var curDesc sql.NullString
		var curEn int
		var curCB sql.NullInt64
		if d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT name, description, enabled, created_by, gmt_create FROM federation_idp WHERE id = ?`, id).
			Scan(&curName, &curDesc, &curEn, &curCB, &gmtC) != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
			return
		}
		var descArg any = nullStrPtr(curDesc)
		if req.Name != nil {
			nm := strings.TrimSpace(*req.Name)
			if nm == "" || len([]rune(nm)) > 64 {
				result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
				return
			}
			curName = nm
			if req.Description != nil && strings.TrimSpace(*req.Description) != "" {
				s := strings.TrimSpace(*req.Description)
				descArg = s
			} else {
				descArg = nil
			}
		}
		if req.Enabled != nil {
			if *req.Enabled == 0 {
				curEn = 0
			} else {
				curEn = 1
			}
		}
		_, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE federation_idp SET name = ?, description = ?, enabled = ?, gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`,
			curName, descArg, curEn, id,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
			return
		}
		var gmtM string
		var newDesc sql.NullString
		_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT description, gmt_modified FROM federation_idp WHERE id = ?`, id).Scan(&newDesc, &gmtM)
		var cbPtr *int64
		if curCB.Valid {
			v := curCB.Int64
			cbPtr = &v
		}
		result.WriteOK(w, map[string]any{
			"id": id, "name": curName, "description": nullStrPtr(newDesc),
			"enabled": curEn, "createdBy": cbPtr, "gmtCreate": gmtC, "gmtModified": gmtM,
		})
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederationAdminController.deleteIdp:DELETE:/api/platform/federation/idps/{id}",
		Phase:    1, Method: "DELETE", Path: "/api/platform/federation/idps/{id}",
	}, "/api/platform/federation/idps/{id}", func(w http.ResponseWriter, r *http.Request) {
		if _, be := RequireSystemAdmin(r); be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var cnt int
		_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT COUNT(*) FROM federation_connection WHERE idp_id = ?`, id).Scan(&cnt)
		if cnt > 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrFederationIdpInUse, http.StatusOK))
			return
		}
		_, _ = d.Store.Conn(r.Context()).ExecContext(r.Context(), `DELETE FROM federation_idp WHERE id = ?`, id)
		result.WriteOK[any](w, nil)
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederationAdminController.listConnections:GET:/api/platform/federation/connections",
		Phase:    1, Method: "GET", Path: "/api/platform/federation/connections",
	}, "/api/platform/federation/connections", func(w http.ResponseWriter, r *http.Request) {
		if _, be := RequireSystemAdmin(r); be != nil {
			result.WriteError(w, r, be)
			return
		}
		_, defProv := getPlatformAuthConfig(r.Context(), d)
		rows, err := d.Store.Conn(r.Context()).QueryContext(r.Context(), connSelectSQL+` ORDER BY c.sort_order ASC, c.id ASC`)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		defer rows.Close()
		out := make([]map[string]any, 0)
		for rows.Next() {
			if c, err := scanConnRow(rows); err == nil {
				out = append(out, toConnVO(c, defProv))
			}
		}
		result.WriteOK(w, out)
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederationAdminController.createConnection:POST:/api/platform/federation/connections",
		Phase:    1, Method: "POST", Path: "/api/platform/federation/connections",
	}, "/api/platform/federation/connections", func(w http.ResponseWriter, r *http.Request) {
		if _, be := RequireSystemAdmin(r); be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			IdpID                  *int64  `json:"idpId"`
			Name                   string  `json:"name"`
			Protocol               string  `json:"protocol"`
			Enabled                *int    `json:"enabled"`
			Issuer                 string  `json:"issuer"`
			SamlSsoURL             *string `json:"samlSsoUrl"`
			SamlCert               *string `json:"samlCert"`
			OidcAuthorizeURL       *string `json:"oidcAuthorizeUrl"`
			OidcTokenURL           *string `json:"oidcTokenUrl"`
			OidcJwksURL            *string `json:"oidcJwksUrl"`
			ClientID               *string `json:"clientId"`
			ClientSecret           *string `json:"clientSecret"`
			Scopes                 *string `json:"scopes"`
			SubjectClaim           *string `json:"subjectClaim"`
			NameClaim              *string `json:"nameClaim"`
			EmailClaim             *string `json:"emailClaim"`
			UsernameClaim          *string `json:"usernameClaim"`
			FeishuUserIDClaim      *string `json:"feishuUserIdClaim"`
			AutoProvision          *int    `json:"autoProvision"`
			BindExistingByUsername *int    `json:"bindExistingByUsername"`
			DefaultLogin           *bool   `json:"defaultLogin"`
			AllowedTenants         *string `json:"allowedTenants"`
			SortOrder              *int    `json:"sortOrder"`
		}
		_ = httpx.ReadOptionalJSON(r, &req)
		name := strings.TrimSpace(req.Name)
		proto := strings.ToUpper(strings.TrimSpace(req.Protocol))
		iss := strings.TrimSpace(req.Issuer)
		if req.IdpID == nil || name == "" || len([]rune(name)) > 64 || iss == "" || (proto != "OIDC" && proto != "SAML2") {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		var idpEn int
		if d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT enabled FROM federation_idp WHERE id = ?`, *req.IdpID).Scan(&idpEn) != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
			return
		}
		en := 1
		if req.Enabled != nil && *req.Enabled == 0 {
			en = 0
		}
		if proto == "SAML2" && (req.SamlSsoURL == nil || strings.TrimSpace(*req.SamlSsoURL) == "" || req.SamlCert == nil || strings.TrimSpace(*req.SamlCert) == "") {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		var encSecret any
		if proto == "OIDC" {
			if req.OidcAuthorizeURL == nil || strings.TrimSpace(*req.OidcAuthorizeURL) == "" ||
				req.OidcTokenURL == nil || strings.TrimSpace(*req.OidcTokenURL) == "" ||
				req.OidcJwksURL == nil || strings.TrimSpace(*req.OidcJwksURL) == "" ||
				req.ClientID == nil || strings.TrimSpace(*req.ClientID) == "" ||
				req.ClientSecret == nil || strings.TrimSpace(*req.ClientSecret) == "" {
				result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
				return
			}
			enc, err := d.Crypto.Encrypt(strings.TrimSpace(*req.ClientSecret))
			if err != nil {
				result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
				return
			}
			encSecret = enc
		}
		var dup int
		_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT COUNT(1) FROM federation_connection WHERE name = ?`, name).Scan(&dup)
		if dup > 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrFederationConnectionNameConflict, http.StatusOK))
			return
		}

		subCl := ""
		if req.SubjectClaim != nil {
			subCl = strings.TrimSpace(*req.SubjectClaim)
		}
		unameCl := ""
		if req.UsernameClaim != nil {
			unameCl = strings.TrimSpace(*req.UsernameClaim)
		}
		if unameCl == "" {
			if subCl != "" {
				unameCl = subCl
			} else if proto == "OIDC" {
				unameCl = "sub"
			} else {
				unameCl = "nameid"
			}
		}
		autoProv := 0
		if req.AutoProvision != nil && *req.AutoProvision != 0 {
			autoProv = 1
		}
		bindExist := 0
		if req.BindExistingByUsername != nil && *req.BindExistingByUsername != 0 {
			bindExist = 1
		}
		sortOrd := 0
		if req.SortOrder != nil {
			sortOrd = *req.SortOrder
		}
		if req.DefaultLogin != nil && *req.DefaultLogin && (en == 0 || idpEn == 0) {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}

		optStr := func(p *string) any {
			if p == nil || strings.TrimSpace(*p) == "" {
				return nil
			}
			return strings.TrimSpace(*p)
		}
		res, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO federation_connection
			 (idp_id, name, protocol, enabled, issuer, saml_sso_url, saml_cert, oidc_authorize_url, oidc_token_url, oidc_jwks_url,
			  client_id, client_secret, scopes, subject_claim, name_claim, email_claim, username_claim, auto_provision,
			  feishu_user_id_claim, bind_existing_by_username, allowed_tenants, sort_order)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			*req.IdpID, name, proto, en, iss, optStr(req.SamlSsoURL), optStr(req.SamlCert),
			optStr(req.OidcAuthorizeURL), optStr(req.OidcTokenURL), optStr(req.OidcJwksURL),
			optStr(req.ClientID), encSecret, optStr(req.Scopes), optStr(req.SubjectClaim),
			optStr(req.NameClaim), optStr(req.EmailClaim), unameCl, autoProv,
			optStr(req.FeishuUserIDClaim), bindExist, optStr(req.AllowedTenants), sortOrd,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrFederationConnectionNameConflict, http.StatusOK))
			return
		}
		newID, _ := res.LastInsertId()
		if req.DefaultLogin != nil && *req.DefaultLogin {
			regOn, _ := getPlatformAuthConfig(r.Context(), d)
			rf := 0
			if regOn {
				rf = 1
			}
			r2, _ := d.Store.Conn(r.Context()).ExecContext(r.Context(), `UPDATE platform_auth_config SET default_provider_id = ? WHERE id = 1`, newID)
			if aff, _ := r2.RowsAffected(); aff == 0 {
				_, _ = d.Store.Conn(r.Context()).ExecContext(r.Context(), `INSERT INTO platform_auth_config (id, registration_enabled, default_provider_id) VALUES (1, ?, ?)`, rf, newID)
			}
		}
		_, defProv := getPlatformAuthConfig(r.Context(), d)
		c, _ := scanConnRow(d.Store.Conn(r.Context()).QueryRowContext(r.Context(), connSelectSQL+` WHERE c.id = ?`, newID))
		result.WriteOK(w, toConnVO(c, defProv))
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederationAdminController.updateConnection:PUT:/api/platform/federation/connections/{id}",
		Phase:    1, Method: "PUT", Path: "/api/platform/federation/connections/{id}",
	}, "/api/platform/federation/connections/{id}", func(w http.ResponseWriter, r *http.Request) {
		if _, be := RequireSystemAdmin(r); be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		c, _ := scanConnRow(d.Store.Conn(r.Context()).QueryRowContext(r.Context(), connSelectSQL+` WHERE c.id = ?`, id))
		if c == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
			return
		}
		var req struct {
			Name                   *string `json:"name"`
			Enabled                *int    `json:"enabled"`
			Issuer                 *string `json:"issuer"`
			SamlSsoURL             *string `json:"samlSsoUrl"`
			SamlCert               *string `json:"samlCert"`
			OidcAuthorizeURL       *string `json:"oidcAuthorizeUrl"`
			OidcTokenURL           *string `json:"oidcTokenUrl"`
			OidcJwksURL            *string `json:"oidcJwksUrl"`
			ClientID               *string `json:"clientId"`
			ClientSecret           *string `json:"clientSecret"`
			Scopes                 *string `json:"scopes"`
			SubjectClaim           *string `json:"subjectClaim"`
			NameClaim              *string `json:"nameClaim"`
			EmailClaim             *string `json:"emailClaim"`
			UsernameClaim          *string `json:"usernameClaim"`
			FeishuUserIDClaim      *string `json:"feishuUserIdClaim"`
			AutoProvision          *int    `json:"autoProvision"`
			BindExistingByUsername *int    `json:"bindExistingByUsername"`
			DefaultLogin           *bool   `json:"defaultLogin"`
			AllowedTenants         *string `json:"allowedTenants"`
			SortOrder              *int    `json:"sortOrder"`
		}
		_ = httpx.ReadOptionalJSON(r, &req)
		mergeStr := func(cur sql.NullString, upd *string) any {
			if upd == nil {
				if cur.Valid {
					return cur.String
				}
				return nil
			}
			t := strings.TrimSpace(*upd)
			if t == "" {
				return nil
			}
			return t
		}
		name := c.Name
		if req.Name != nil {
			name = strings.TrimSpace(*req.Name)
		}
		iss := c.Issuer
		if req.Issuer != nil {
			iss = strings.TrimSpace(*req.Issuer)
		}
		en := c.Enabled
		if req.Enabled != nil {
			if *req.Enabled == 0 {
				en = 0
			} else {
				en = 1
			}
		}
		var secArg any
		if c.ClientSecret.Valid {
			secArg = c.ClientSecret.String
		}
		if req.ClientSecret != nil && strings.TrimSpace(*req.ClientSecret) != "" {
			enc, err := d.Crypto.Encrypt(strings.TrimSpace(*req.ClientSecret))
			if err == nil {
				secArg = enc
			}
		}
		autoProv := c.AutoProvision
		if req.AutoProvision != nil {
			if *req.AutoProvision == 0 {
				autoProv = 0
			} else {
				autoProv = 1
			}
		}
		bindEx := c.BindExistingByUsername
		if req.BindExistingByUsername != nil {
			if *req.BindExistingByUsername == 0 {
				bindEx = 0
			} else {
				bindEx = 1
			}
		}
		sortOrd := c.SortOrder
		if req.SortOrder != nil {
			sortOrd = *req.SortOrder
		}
		_, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE federation_connection
			 SET name = ?, enabled = ?, issuer = ?, saml_sso_url = ?, saml_cert = ?,
			     oidc_authorize_url = ?, oidc_token_url = ?, oidc_jwks_url = ?, client_id = ?, client_secret = ?,
			     scopes = ?, subject_claim = ?, name_claim = ?, email_claim = ?, username_claim = ?,
			     auto_provision = ?, feishu_user_id_claim = ?, bind_existing_by_username = ?, allowed_tenants = ?,
			     sort_order = ?, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ?`,
			name, en, iss, mergeStr(c.SamlSsoURL, req.SamlSsoURL), mergeStr(c.SamlCert, req.SamlCert),
			mergeStr(c.OidcAuthorizeURL, req.OidcAuthorizeURL), mergeStr(c.OidcTokenURL, req.OidcTokenURL),
			mergeStr(c.OidcJwksURL, req.OidcJwksURL), mergeStr(c.ClientID, req.ClientID), secArg,
			mergeStr(c.Scopes, req.Scopes), mergeStr(c.SubjectClaim, req.SubjectClaim),
			mergeStr(c.NameClaim, req.NameClaim), mergeStr(c.EmailClaim, req.EmailClaim),
			mergeStr(c.UsernameClaim, req.UsernameClaim), autoProv,
			mergeStr(c.FeishuUserIDClaim, req.FeishuUserIDClaim), bindEx,
			mergeStr(c.AllowedTenants, req.AllowedTenants), sortOrd, id,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrFederationConnectionNameConflict, http.StatusOK))
			return
		}
		if req.DefaultLogin != nil {
			_, curDef := getPlatformAuthConfig(r.Context(), d)
			if *req.DefaultLogin {
				_, _ = d.Store.Conn(r.Context()).ExecContext(r.Context(), `UPDATE platform_auth_config SET default_provider_id = ? WHERE id = 1`, id)
			} else if curDef != nil && *curDef == id {
				_, _ = d.Store.Conn(r.Context()).ExecContext(r.Context(), `UPDATE platform_auth_config SET default_provider_id = NULL WHERE id = 1`)
			}
		}
		_, defProv := getPlatformAuthConfig(r.Context(), d)
		c2, _ := scanConnRow(d.Store.Conn(r.Context()).QueryRowContext(r.Context(), connSelectSQL+` WHERE c.id = ?`, id))
		result.WriteOK(w, toConnVO(c2, defProv))
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "auth.FederationAdminController.deleteConnection:DELETE:/api/platform/federation/connections/{id}",
		Phase:    1, Method: "DELETE", Path: "/api/platform/federation/connections/{id}",
	}, "/api/platform/federation/connections/{id}", func(w http.ResponseWriter, r *http.Request) {
		if _, be := RequireSystemAdmin(r); be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var cnt int
		_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT COUNT(*) FROM federated_identity WHERE provider_id = ?`, id).Scan(&cnt)
		if cnt > 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrFederationConnectionInUse, http.StatusOK))
			return
		}
		_, _ = d.Store.Conn(r.Context()).ExecContext(r.Context(), `UPDATE platform_auth_config SET default_provider_id = NULL WHERE id = 1 AND default_provider_id = ?`, id)
		_, _ = d.Store.Conn(r.Context()).ExecContext(r.Context(), `DELETE FROM federation_connection WHERE id = ?`, id)
		result.WriteOK[any](w, nil)
	})
}
