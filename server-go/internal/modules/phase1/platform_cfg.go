package phase1

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/authctx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/crypto"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/i18n"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

var (
	reHexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	allowedThemes = map[string]bool{
		"alicloud-blue": true, "aliyun-orange": true, "ocean-blue": true,
		"jade-green": true, "indigo": true, "rose": true, "cyan": true,
		"amber": true, "violet": true, "graphite": true, "teal": true,
	}
	allowedLogoMime = map[string]string{
		"image/png":                ".png",
		"image/jpeg":               ".jpg",
		"image/webp":               ".webp",
		"image/svg+xml":            ".svg",
		"image/gif":                ".gif",
		"image/x-icon":             ".ico",
		"image/vnd.microsoft.icon": ".ico",
		"image/avif":               ".avif",
	}
	validSettingGroups = map[string]bool{
		"AI": true, "STORAGE": true, "NOTIFY": true, "DEFAULTS": true, "SYSTEM": true,
	}
)

type PlatformBrandingVO struct {
	PlatformName              string  `json:"platformName"`
	LogoURL                   string  `json:"logoUrl"`
	ThemeKey                  string  `json:"themeKey"`
	PrimaryColor              string  `json:"primaryColor"`
	Domain                    *string `json:"domain"`
	McpBaseURL                string  `json:"mcpBaseUrl"`
	RecommendedRuntimeVersion string  `json:"recommendedRuntimeVersion"`
	DeploymentVersion         string  `json:"deploymentVersion"`
	CommunityEdition          bool    `json:"communityEdition"`
	CanManage                 bool    `json:"canManage"`
}

type FeatureSwitchVO struct {
	DuplicateWorkitemIntentEnabled        bool `json:"duplicateWorkitemIntentEnabled"`
	Version                               int  `json:"version"`
	UserRegistrationReviewEnabled         bool `json:"userRegistrationReviewEnabled"`
	UserRegistrationReviewVersion         int  `json:"userRegistrationReviewVersion"`
	WorkspaceCreationDefaultAllowed       bool `json:"workspaceCreationDefaultAllowed"`
	WorkspaceCreationDefaultAllowedVersion int `json:"workspaceCreationDefaultAllowedVersion"`
}

func getFeatureSwitch(ctx context.Context, d *app.Deps, key string, def bool) (bool, int) {
	var enabled, ver int
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT enabled, version FROM platform_feature_switch WHERE switch_key = ?`,
		key,
	).Scan(&enabled, &ver)
	if err != nil {
		return def, 0
	}
	return enabled != 0, ver
}

func getFeatureSwitchBool(ctx context.Context, d *app.Deps, key string, def bool) bool {
	val, _ := getFeatureSwitch(ctx, d, key, def)
	return val
}

func upsertFeatureSwitchOptimistic(ctx context.Context, d *app.Deps, actorID int64, key string, enabled bool, expectedVer int, defVal bool) *result.BizError {
	flag := 0
	if enabled {
		flag = 1
	}
	_, curVer := getFeatureSwitch(ctx, d, key, defVal)
	var rowExists int
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM platform_feature_switch WHERE switch_key = ?`, key).Scan(&rowExists)
	if rowExists == 0 {
		if expectedVer != 0 {
			return result.FromErrorDef(result.ErrFeatureSwitchVersionConflict, http.StatusOK)
		}
		_, err := d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO platform_feature_switch (switch_key, enabled, modifier_id, version) VALUES (?, ?, ?, 1)`,
			key, flag, actorID,
		)
		if err != nil {
			return result.FromErrorDef(result.ErrFeatureSwitchVersionConflict, http.StatusOK)
		}
		return nil
	}
	if curVer != expectedVer {
		return result.FromErrorDef(result.ErrFeatureSwitchVersionConflict, http.StatusOK)
	}
	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE platform_feature_switch SET enabled = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP WHERE switch_key = ? AND version = ?`,
		flag, actorID, key, expectedVer,
	)
	if err != nil {
		return result.FromErrorDef(result.ErrSystemError, http.StatusOK)
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		return result.FromErrorDef(result.ErrFeatureSwitchVersionConflict, http.StatusOK)
	}
	return nil
}

func loadBrandingVO(ctx context.Context, d *app.Deps, canManage bool) PlatformBrandingVO {
	var name, theme, color string
	var logoRef, domain sql.NullString
	var ver int
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT platform_name, logo_oss_ref, theme_key, primary_color, domain, version FROM platform_branding_config WHERE id = 1`,
	).Scan(&name, &logoRef, &theme, &color, &domain, &ver)
	if err != nil {
		name = "SquadForge"
		theme = "aliyun-orange"
		color = "#f97316"
		ver = 0
	}
	logoURL := "/logo.svg"
	if logoRef.Valid && strings.TrimSpace(logoRef.String) != "" {
		logoURL = fmt.Sprintf("/api/platform/branding/logo?v=%d", ver)
	}
	baseURL := strings.TrimRight(d.Config.PublicBaseURL, "/")
	var domainPtr *string
	if domain.Valid && strings.TrimSpace(domain.String) != "" {
		dm := strings.TrimRight(strings.TrimSpace(domain.String), "/")
		domainPtr = &dm
		baseURL = dm
	}
	depVer := strings.TrimSpace(d.Config.Version)
	if depVer == "" || depVer == "x.x.x" {
		depVer = "1.4.1"
	}
	recVer := strings.TrimSpace(d.Config.RecommendedRuntimeVersion)
	if recVer == "" {
		recVer = "0.3.48"
	}
	return PlatformBrandingVO{
		PlatformName:              name,
		LogoURL:                   logoURL,
		ThemeKey:                  theme,
		PrimaryColor:              color,
		Domain:                    domainPtr,
		McpBaseURL:                baseURL + "/api/mcp",
		RecommendedRuntimeVersion: recVer,
		DeploymentVersion:         depVer,
		CommunityEdition:          d.Config.CommunityEdition,
		CanManage:                 canManage,
	}
}

func validateSafeStaticSVG(data []byte) bool {
	s := strings.ToLower(string(data))
	if !strings.Contains(s, "<svg") {
		return false
	}
	for _, banned := range []string{"<!doctype", "<!entity", "<script", "<style", "<foreignobject", "<iframe", "<animate", "javascript:", "onload=", "onerror=", "onclick=", "http://", "https://"} {
		// Note: allow standard xmlns="http://www.w3.org/2000/svg" before rejecting external http(s)
		cleaned := strings.ReplaceAll(s, "http://www.w3.org/2000/svg", "")
		cleaned = strings.ReplaceAll(cleaned, "http://www.w3.org/1999/xlink", "")
		if strings.Contains(cleaned, banned) {
			return false
		}
	}
	return true
}

func computeAuditRiskLevel(action string) string {
	switch strings.ToUpper(strings.TrimSpace(action)) {
	case "DELETE", "FORCE_PUBLISH", "ROLE_CHANGE":
		return "high"
	case "UPDATE", "REJECT", "RETRY":
		return "medium"
	default:
		return "low"
	}
}

func registerPlatformConfigRoutes(reg *registry.Registry, d *app.Deps) {
	// Register Phase 1 background/admission jobs with live periodic runners
	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:common.ConversationEventBoundedResponse",
		Phase:    1,
		Interval: 30 * time.Second,
		Run: func(_ context.Context) error {
			if d != nil && d.KV != nil {
				d.KV.Set("metrics:bounded_response:heartbeat", fmt.Sprintf("%d", time.Now().UTC().Unix()), 2*time.Minute)
			}
			return nil
		},
	})
	reg.RegisterJob(registry.JobMeta{
		LedgerID: "job:filter.ConversationEventReadAdmissionFilter",
		Phase:    1,
		Interval: 30 * time.Second,
		Run: func(_ context.Context) error {
			if d != nil && d.KV != nil {
				d.KV.Set("metrics:read_admission:heartbeat", fmt.Sprintf("%d", time.Now().UTC().Unix()), 2*time.Minute)
			}
			return nil
		},
	})

	// === HelloWorldController ===
	reg.Handle(registry.RouteMeta{
		LedgerID: "controller.HelloWorldController.hello:GET:/api/hello",
		Phase:    1, Method: "GET", Path: "/api/hello",
	}, "/api/hello", func(w http.ResponseWriter, r *http.Request) {
		loc := authctx.LocaleFromRequest(r)
		msg := i18n.Render("hello.greeting", nil, "Hello from SquadForge!", loc)
		result.WriteOK(w, msg)
	})

	// === PlatformBrandingController (5 routes) ===
	reg.Handle(registry.RouteMeta{
		LedgerID: "branding.PlatformBrandingController.publicConfig:GET:/api/platform/branding/public",
		Phase:    1, Method: "GET", Path: "/api/platform/branding/public",
	}, "/api/platform/branding/public", func(w http.ResponseWriter, r *http.Request) {
		result.WriteOK(w, loadBrandingVO(r.Context(), d, false))
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "branding.PlatformBrandingController.adminConfig:GET:/api/platform/branding",
		Phase:    1, Method: "GET", Path: "/api/platform/branding",
	}, "/api/platform/branding", func(w http.ResponseWriter, r *http.Request) {
		p := authctx.FromRequest(r)
		result.WriteOK(w, loadBrandingVO(r.Context(), d, p != nil && p.IsAdmin))
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "branding.PlatformBrandingController.update:PUT:/api/platform/branding",
		Phase:    1, Method: "PUT", Path: "/api/platform/branding",
	}, "/api/platform/branding", func(w http.ResponseWriter, r *http.Request) {
		p, be := RequireSystemAdmin(r)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			PlatformName string  `json:"platformName"`
			ThemeKey     string  `json:"themeKey"`
			PrimaryColor string  `json:"primaryColor"`
			Domain       *string `json:"domain"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		name := strings.TrimSpace(req.PlatformName)
		theme := strings.TrimSpace(req.ThemeKey)
		color := strings.ToLower(strings.TrimSpace(req.PrimaryColor))
		if name == "" || len([]rune(name)) > 128 || !allowedThemes[theme] || !reHexColor.MatchString(color) {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		var domainArg any
		if req.Domain != nil && strings.TrimSpace(*req.Domain) != "" {
			dm := strings.TrimRight(strings.TrimSpace(*req.Domain), "/")
			parsed, err := url.Parse(dm)
			if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.Host == "" {
				result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
				return
			}
			domainArg = dm
		}
		_, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE platform_branding_config
			 SET platform_name = ?, theme_key = ?, primary_color = ?, domain = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = 1`,
			name, theme, color, domainArg, p.UserID,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		result.WriteOK(w, loadBrandingVO(r.Context(), d, true))
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "branding.PlatformBrandingController.uploadLogo:POST:/api/platform/branding/logo",
		Phase:    1, Method: "POST", Path: "/api/platform/branding/logo",
	}, "/api/platform/branding/logo", func(w http.ResponseWriter, r *http.Request) {
		p, be := RequireSystemAdmin(r)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if err := r.ParseMultipartForm(1024 * 1024); err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		file, hdr, err := r.FormFile("file")
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, 512*1024+1))
		if err != nil || len(data) == 0 || len(data) > 512*1024 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		mimeType := strings.ToLower(strings.TrimSpace(hdr.Header.Get("Content-Type")))
		if semi := strings.IndexByte(mimeType, ';'); semi != -1 {
			mimeType = strings.TrimSpace(mimeType[:semi])
		}
		if mimeType == "" || mimeType == "application/octet-stream" {
			switch strings.ToLower(filepath.Ext(hdr.Filename)) {
			case ".png":
				mimeType = "image/png"
			case ".jpg", ".jpeg":
				mimeType = "image/jpeg"
			case ".svg":
				mimeType = "image/svg+xml"
			case ".webp":
				mimeType = "image/webp"
			case ".gif":
				mimeType = "image/gif"
			case ".ico":
				mimeType = "image/x-icon"
			}
		}
		ext, ok := allowedLogoMime[mimeType]
		if !ok {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		if mimeType == "image/svg+xml" && !validateSafeStaticSVG(data) {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		key := fmt.Sprintf("platform/branding/logo-%d%s", time.Now().UnixMilli(), ext)
		stored, err := d.Storage.Put(d.Config.ArtifactBucket, key, data)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrStorageError, http.StatusOK))
			return
		}
		_, err = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE platform_branding_config SET logo_oss_ref = ?, logo_content_type = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP WHERE id = 1`,
			stored.OssRef, mimeType, p.UserID,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		var newVer int
		_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT version FROM platform_branding_config WHERE id = 1`).Scan(&newVer)
		result.WriteOK(w, map[string]any{"logoUrl": fmt.Sprintf("/api/platform/branding/logo?v=%d", newVer)})
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "branding.PlatformBrandingController.logo:GET:/api/platform/branding/logo",
		Phase:    1, Method: "GET", Path: "/api/platform/branding/logo",
	}, "/api/platform/branding/logo", func(w http.ResponseWriter, r *http.Request) {
		var logoRef, contentType sql.NullString
		err := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT logo_oss_ref, logo_content_type FROM platform_branding_config WHERE id = 1`,
		).Scan(&logoRef, &contentType)
		if err != nil || !logoRef.Valid || strings.TrimSpace(logoRef.String) == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		raw, err := d.Storage.Get(logoRef.String)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		ct := "application/octet-stream"
		if contentType.Valid && strings.TrimSpace(contentType.String) != "" {
			ct = contentType.String
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'")
		w.Header().Set("Cache-Control", "max-age=300, public")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	})

	// === PlatformFeatureSwitchController (2 routes) ===
	loadAllSwitches := func(ctx context.Context) FeatureSwitchVO {
		dupOn, dupVer := getFeatureSwitch(ctx, d, "duplicateWorkitemIntentEnabled", false)
		revOn, revVer := getFeatureSwitch(ctx, d, "userRegistrationReviewEnabled", false)
		wsOn, wsVer := getFeatureSwitch(ctx, d, "workspaceCreationDefaultAllowed", true)
		return FeatureSwitchVO{
			DuplicateWorkitemIntentEnabled:         dupOn,
			Version:                                dupVer,
			UserRegistrationReviewEnabled:          revOn,
			UserRegistrationReviewVersion:          revVer,
			WorkspaceCreationDefaultAllowed:        wsOn,
			WorkspaceCreationDefaultAllowedVersion: wsVer,
		}
	}

	reg.Handle(registry.RouteMeta{
		LedgerID: "feature.PlatformFeatureSwitchController.get:GET:/api/platform/feature-switches",
		Phase:    1, Method: "GET", Path: "/api/platform/feature-switches",
	}, "/api/platform/feature-switches", func(w http.ResponseWriter, r *http.Request) {
		result.WriteOK(w, loadAllSwitches(r.Context()))
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "feature.PlatformFeatureSwitchController.update:PUT:/api/platform/feature-switches",
		Phase:    1, Method: "PUT", Path: "/api/platform/feature-switches",
	}, "/api/platform/feature-switches", func(w http.ResponseWriter, r *http.Request) {
		p, be := RequireSystemAdmin(r)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			DuplicateWorkitemIntentEnabled         *bool `json:"duplicateWorkitemIntentEnabled"`
			ExpectedVersion                        *int  `json:"expectedVersion"`
			UserRegistrationReviewEnabled          *bool `json:"userRegistrationReviewEnabled"`
			UserRegistrationReviewVersion          *int  `json:"userRegistrationReviewVersion"`
			WorkspaceCreationDefaultAllowed        *bool `json:"workspaceCreationDefaultAllowed"`
			WorkspaceCreationDefaultAllowedVersion *int  `json:"workspaceCreationDefaultAllowedVersion"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		err := d.Store.WithTx(r.Context(), func(txCtx context.Context) error {
			if req.DuplicateWorkitemIntentEnabled != nil {
				ev := 0
				if req.ExpectedVersion != nil {
					ev = *req.ExpectedVersion
				}
				if be := upsertFeatureSwitchOptimistic(txCtx, d, p.UserID, "duplicateWorkitemIntentEnabled", *req.DuplicateWorkitemIntentEnabled, ev, false); be != nil {
					return be
				}
			}
			if req.UserRegistrationReviewEnabled != nil {
				ev := 0
				if req.UserRegistrationReviewVersion != nil {
					ev = *req.UserRegistrationReviewVersion
				}
				if be := upsertFeatureSwitchOptimistic(txCtx, d, p.UserID, "userRegistrationReviewEnabled", *req.UserRegistrationReviewEnabled, ev, false); be != nil {
					return be
				}
			}
			if req.WorkspaceCreationDefaultAllowed != nil {
				ev := 0
				if req.WorkspaceCreationDefaultAllowedVersion != nil {
					ev = *req.WorkspaceCreationDefaultAllowedVersion
				}
				if be := upsertFeatureSwitchOptimistic(txCtx, d, p.UserID, "workspaceCreationDefaultAllowed", *req.WorkspaceCreationDefaultAllowed, ev, true); be != nil {
					return be
				}
			}
			return nil
		})
		if err != nil {
			if biz, ok := err.(*result.BizError); ok {
				result.WriteError(w, r, biz)
				return
			}
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		result.WriteOK(w, loadAllSwitches(r.Context()))
	})

	// === SystemSettingController (2 routes) ===
	selectedIMPrefix := func(ctx context.Context) string {
		var prov string
		if err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT provider FROM platform_im_selection WHERE id = 1`).Scan(&prov); err == nil && prov != "" {
			return strings.ToLower(prov) + "_"
		}
		return "dingtalk_"
	}

	reg.Handle(registry.RouteMeta{
		LedgerID: "setting.SystemSettingController.listByGroup:GET:/api/settings/{group}",
		Phase:    1, Method: "GET", Path: "/api/settings/{group}",
	}, "/api/settings/{group}", func(w http.ResponseWriter, r *http.Request) {
		p, be := RequireWorkspaceAccess(r, "ADMIN", "管理系统设置")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		grp := strings.ToUpper(strings.TrimSpace(registry.PathParam(r, "group")))
		if !validSettingGroups[grp] {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSettingGroupInvalid, http.StatusOK))
			return
		}
		imPref := selectedIMPrefix(r.Context())
		rows, err := d.Store.Conn(r.Context()).QueryContext(
			r.Context(),
			`SELECT id, setting_group, setting_key, value_json, is_secret, credential_ref FROM system_setting WHERE tenant_id = ? AND setting_group = ? AND is_deleted = 0 ORDER BY id ASC`,
			p.CurrentWorkspaceID, grp,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		defer rows.Close()
		out := make([]map[string]any, 0)
		for rows.Next() {
			var id int64
			var g, k string
			var val, cred sql.NullString
			var isSec int
			if rows.Scan(&id, &g, &k, &val, &isSec, &cred) != nil {
				continue
			}
			if grp == "NOTIFY" && (strings.HasPrefix(k, "dingtalk_") || strings.HasPrefix(k, "feishu_")) && !strings.HasPrefix(k, imPref) {
				continue
			}
			var valOut any
			if isSec != 0 {
				masked := crypto.Mask(cred.String)
				valOut = masked
			} else if val.Valid {
				valOut = val.String
			}
			out = append(out, map[string]any{
				"id":        id,
				"group":     g,
				"key":       k,
				"valueJson": valOut,
				"secret":    isSec != 0,
			})
		}
		result.WriteOK(w, out)
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "setting.SystemSettingController.updateGroup:PUT:/api/settings/{group}",
		Phase:    1, Method: "PUT", Path: "/api/settings/{group}",
	}, "/api/settings/{group}", func(w http.ResponseWriter, r *http.Request) {
		p, be := RequireWorkspaceAccess(r, "ADMIN", "管理系统设置")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		grp := strings.ToUpper(strings.TrimSpace(registry.PathParam(r, "group")))
		if !validSettingGroups[grp] {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSettingGroupInvalid, http.StatusOK))
			return
		}
		var req struct {
			Items []struct {
				Key       string `json:"key"`
				ValueJSON string `json:"valueJson"`
				Secret    bool   `json:"secret"`
			} `json:"items"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		imPref := selectedIMPrefix(r.Context())
		for _, it := range req.Items {
			k := strings.TrimSpace(it.Key)
			if k == "" {
				result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
				return
			}
			if grp == "NOTIFY" && (strings.HasPrefix(k, "dingtalk_") || strings.HasPrefix(k, "feishu_")) && !strings.HasPrefix(k, imPref) {
				result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
				return
			}
		}
		for _, it := range req.Items {
			k := strings.TrimSpace(it.Key)
			var valArg, credArg any
			secFlag := 0
			if it.Secret {
				secFlag = 1
				enc, err := d.Crypto.Encrypt(it.ValueJSON)
				if err != nil {
					result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
					return
				}
				credArg = enc
			} else {
				valArg = it.ValueJSON
			}
			res, _ := d.Store.Conn(r.Context()).ExecContext(
				r.Context(),
				`UPDATE system_setting SET value_json = ?, is_secret = ?, credential_ref = ?, modifier_id = ?, is_deleted = 0, gmt_modified = CURRENT_TIMESTAMP WHERE tenant_id = ? AND setting_group = ? AND setting_key = ?`,
				valArg, secFlag, credArg, p.UserID, p.CurrentWorkspaceID, grp, k,
			)
			if aff, _ := res.RowsAffected(); aff == 0 {
				_, _ = d.Store.Conn(r.Context()).ExecContext(
					r.Context(),
					`INSERT INTO system_setting (tenant_id, setting_group, setting_key, value_json, is_secret, credential_ref, creator_id, modifier_id, is_deleted) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0)`,
					p.CurrentWorkspaceID, grp, k, valArg, secFlag, credArg, p.UserID, p.UserID,
				)
			}
		}
		result.WriteOK[any](w, nil)
	})

	// === AuditLogController (2 routes) ===
	queryAuditLogs := func(r *http.Request, p *authctx.Principal) ([]map[string]any, error) {
		q := r.URL.Query()
		modFilter := strings.TrimSpace(q.Get("module"))
		actFilter := strings.TrimSpace(q.Get("action"))
		riskFilter := strings.ToLower(strings.TrimSpace(q.Get("riskLevel")))
		actorTypeFilter := strings.ToUpper(strings.TrimSpace(q.Get("actorType")))
		actorIDFilter := httpx.QueryInt64Ptr(r, "actorId")
		targetTypeFilter := strings.TrimSpace(q.Get("targetType"))
		targetIDFilter := httpx.QueryInt64Ptr(r, "targetId")
		kwFilter := strings.TrimSpace(q.Get("keyword"))

		sqlStr := `SELECT id, actor_id, module, action, target_type, target_id, detail_json, gmt_create FROM audit_log WHERE tenant_id = ?`
		args := []any{p.CurrentWorkspaceID}
		if modFilter != "" {
			sqlStr += ` AND module = ?`
			args = append(args, modFilter)
		}
		if actFilter != "" {
			sqlStr += ` AND action = ?`
			args = append(args, actFilter)
		}
		if actorIDFilter != nil {
			sqlStr += ` AND actor_id = ?`
			args = append(args, *actorIDFilter)
		}
		if targetTypeFilter != "" {
			sqlStr += ` AND target_type = ?`
			args = append(args, targetTypeFilter)
		}
		if targetIDFilter != nil {
			sqlStr += ` AND target_id = ?`
			args = append(args, *targetIDFilter)
		}
		if kwFilter != "" {
			sqlStr += ` AND COALESCE(detail_json, '') LIKE ?`
			args = append(args, "%"+kwFilter+"%")
		}
		sqlStr += ` ORDER BY id DESC`

		rows, err := d.Store.Conn(r.Context()).QueryContext(r.Context(), sqlStr, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		var matched []map[string]any
		for rows.Next() {
			var id int64
			var actorID, targetID sql.NullInt64
			var module, action, gmtCreate string
			var targetType, detail sql.NullString
			if rows.Scan(&id, &actorID, &module, &action, &targetType, &targetID, &detail, &gmtCreate) != nil {
				continue
			}
			risk := computeAuditRiskLevel(action)
			if riskFilter != "" && risk != riskFilter {
				continue
			}
			actorType := "HUMAN"
			if detail.Valid && detail.String != "" {
				var parsed map[string]any
				if json.Unmarshal([]byte(detail.String), &parsed) == nil {
					if at, ok := parsed["actorType"].(string); ok && at != "" {
						actorType = strings.ToUpper(at)
					}
				}
			}
			if actorTypeFilter != "" && actorType != actorTypeFilter {
				continue
			}
			var actorIDPtr, targetIDPtr *int64
			var actorName *string
			if actorID.Valid {
				aid := actorID.Int64
				actorIDPtr = &aid
				if actorType == "AGENT" {
					var agName string
					if d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT name FROM agent WHERE id = ?`, aid).Scan(&agName) == nil {
						actorName = &agName
					}
				} else if u, _ := loadAnyUserByID(r.Context(), d, aid); u != nil {
					nm := u.Username
					if u.IsDeleted == 1 && u.DeletedUsername.Valid {
						nm = u.DeletedUsername.String
					}
					actorName = &nm
				}
			}
			if targetID.Valid {
				tid := targetID.Int64
				targetIDPtr = &tid
			}
			matched = append(matched, map[string]any{
				"id":         id,
				"actorId":    actorIDPtr,
				"actorType":  actorType,
				"actorName":  actorName,
				"module":     module,
				"action":     action,
				"riskLevel":  risk,
				"targetType": nullStrPtr(targetType),
				"targetId":   targetIDPtr,
				"detailJson": nullStrPtr(detail),
				"gmtCreate":  gmtCreate,
			})
		}
		return matched, nil
	}

	reg.Handle(registry.RouteMeta{
		LedgerID: "audit.AuditLogController.search:GET:/api/audit-logs",
		Phase:    1, Method: "GET", Path: "/api/audit-logs",
	}, "/api/audit-logs", func(w http.ResponseWriter, r *http.Request) {
		p, be := RequireWorkspaceAccess(r, "READ_ONLY", "查看审计日志")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		all, err := queryAuditLogs(r, p)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		page := httpx.QueryInt(r, "page", 1)
		if page < 1 {
			page = 1
		}
		size := httpx.QueryInt(r, "size", 20)
		if size < 1 {
			size = 20
		}
		if size > 100 {
			size = 100
		}
		start := (page - 1) * size
		out := make([]map[string]any, 0)
		if start < len(all) {
			end := start + size
			if end > len(all) {
				end = len(all)
			}
			out = all[start:end]
		}
		result.WriteOK(w, out)
	})

	reg.Handle(registry.RouteMeta{
		LedgerID: "audit.AuditLogController.count:GET:/api/audit-logs/count",
		Phase:    1, Method: "GET", Path: "/api/audit-logs/count",
	}, "/api/audit-logs/count", func(w http.ResponseWriter, r *http.Request) {
		p, be := RequireWorkspaceAccess(r, "READ_ONLY", "查看审计日志")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		all, err := queryAuditLogs(r, p)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		result.WriteOK(w, len(all))
	})
}

// Register wires all Phase 1 middlewares, background jobs, and 65 HTTP routes (alongside HealthCheckController's 2 routes = 67 total Phase 1 routes).
func Register(reg *registry.Registry, d *app.Deps) {
	reg.Use(BuildAuthMiddleware(d))
	reg.Use(BuildConversationAdmissionMiddleware())
	registerAuthAndUserRoutes(reg, d)
	registerAdminAndAccessRoutes(reg, d)
	registerPlatformConfigRoutes(reg, d)
	registerFederationRoutes(reg, d)
}
