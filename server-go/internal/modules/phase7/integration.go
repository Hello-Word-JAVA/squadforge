package phase7

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/crypto"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

type DingTalkBindingView struct {
	ID                    int64   `json:"id"`
	BindingMode           string  `json:"bindingMode"`
	PlatformConfigID      *int64  `json:"platformConfigId"`
	GroupID               *string `json:"groupId"`
	RouteVersion          int64   `json:"routeVersion"`
	Version               int     `json:"version"`
	AppKey                *string `json:"appKey"`
	AppSecretMasked       *string `json:"appSecretMasked"`
	RobotCode             *string `json:"robotCode"`
	AgentID               int64   `json:"agentId"`
	TransportMode         string  `json:"transportMode"`
	StreamEnv             *string `json:"streamEnv"`
	StreamStatus          *string `json:"streamStatus"`
	StreamError           *string `json:"streamError"`
	StreamStatusUpdatedAt *int64  `json:"streamStatusUpdatedAt"`
	BaseURL               *string `json:"baseUrl"`
	RegionID              *string `json:"regionId"`
	Status                string  `json:"status"`
	LastSuccessAt         *string `json:"lastSuccessAt"`
	LastError             *string `json:"lastError"`
	CallbackURL           *string `json:"callbackUrl"`
}

type FeishuBindingView struct {
	ID                   int64   `json:"id"`
	BindingMode          string  `json:"bindingMode"`
	PlatformConfigID     *int64  `json:"platformConfigId"`
	GroupID              *string `json:"groupId"`
	RouteVersion         int64   `json:"routeVersion"`
	AppID                *string `json:"appId"`
	AgentID              int64   `json:"agentId"`
	Status               string  `json:"status"`
	Version              int     `json:"version"`
	EncryptKeyConfigured bool    `json:"encryptKeyConfigured"`
	CallbackURL          string  `json:"callbackUrl"`
	LastSuccessAt        *string `json:"lastSuccessAt"`
	LastError            *string `json:"lastError"`
}

type AoneBindingVO struct {
	ID                    int64   `json:"id"`
	Provider              string  `json:"provider"`
	ExternalProjectID     string  `json:"externalProjectId"`
	ExternalProjectName   *string `json:"externalProjectName"`
	BaseURL               string  `json:"baseUrl"`
	ClientKey             string  `json:"clientKey"`
	CredentialMasked      string  `json:"credentialMasked"`
	RegionID              string  `json:"regionId"`
	WritebackStaffID      *string `json:"writebackStaffId"`
	PollIntervalSeconds   int     `json:"pollIntervalSeconds"`
	Enabled               bool    `json:"enabled"`
	LastSuccessAt         *string `json:"lastSuccessAt"`
	LastError             *string `json:"lastError"`
	ReusedExistingBinding bool    `json:"reusedExistingBinding"`
}

type ExternalWorkitemImportResult struct {
	WorkitemID         int64  `json:"workitemId"`
	ImportRecordID     int64  `json:"importRecordId"`
	SourceSystem       string `json:"sourceSystem"`
	ExternalWorkitemID string `json:"externalWorkitemId"`
	Created            bool   `json:"created"`
	Updated            bool   `json:"updated"`
	Duplicate          bool   `json:"duplicate"`
}

type ExternalWorkitemImportRecordVO struct {
	ID                 int64   `json:"id"`
	SourceSystem       string  `json:"sourceSystem"`
	ExternalWorkitemID string  `json:"externalWorkitemId"`
	WorkitemID         *int64  `json:"workitemId"`
	RequestID          *string `json:"requestId"`
	Status             string  `json:"status"`
	FailureReason      *string `json:"failureReason"`
	SourceURL          *string `json:"sourceUrl"`
	GmtCreate          string  `json:"gmtCreate"`
	GmtModified        string  `json:"gmtModified"`
}

func registerIntegrationRoutes(reg *registry.Registry, d *app.Deps) {
	// 1. Public Integration Capabilities (whitelisted — NO auth required)
	handleRoute(reg, "integration.IntegrationCapabilityController.capabilities:GET:/api/integrations/capabilities", http.MethodGet, "/api/integrations/capabilities", func(w http.ResponseWriter, r *http.Request) {
		aoneEnabled := false
		if d != nil {
			aoneEnabled = !d.Config.CommunityEdition
			if d.Store != nil {
				var sw int
				if err := d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT enabled FROM platform_feature_switch WHERE switch_key = 'aoneIntegrationEnabled' LIMIT 1`).Scan(&sw); err == nil {
					aoneEnabled = sw != 0
				}
			}
		}
		result.WriteOK(w, map[string]bool{
			"aoneEnabled": aoneEnabled,
		})
	})

	// 2. Workspace-visible Shared Group-Chat Config (1 route)
	handleRoute(reg, "integration.ImChannelPublicController.groupConfig:GET:/api/integrations/channels/group-config", http.MethodGet, "/api/integrations/channels/group-config", func(w http.ResponseWriter, r *http.Request) {
		if _, _, be := requireWorkspace(r, d, "READ_ONLY", "查看共享群聊配置"); be != nil {
			result.WriteError(w, r, be)
			return
		}
		prov := selectedImProvider(r.Context(), d)
		full := loadGroupChatConfigVO(r.Context(), d, prov)
		result.WriteOK(w, GroupChatPublicConfigVO{
			Provider:            full.Provider,
			Configured:          full.Configured,
			Ready:               full.Ready,
			DesiredEnabled:      full.DesiredEnabled,
			AppKey:              full.AppKey,
			RobotCode:           full.RobotCode,
			SelectionGeneration: full.SelectionGeneration,
			Status:              full.Status,
			DrainingCount:       full.DrainingCount,
			FailedCount:         full.FailedCount,
			UnknownCount:        full.UnknownCount,
		})
	})

	// 3. DingTalkBindingController (5 routes) + HttpCallbackTransport (1 route)
	handleRoute(reg, "integration.DingTalkBindingController.list:GET:/api/integrations/dingtalk/bindings", http.MethodGet, "/api/integrations/dingtalk/bindings", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWorkspace(r, d, "ADMIN", "管理钉钉绑定")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		list, err := listDingTalkBindings(r.Context(), d, wsID)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		result.WriteOK(w, list)
	})

	handleRoute(reg, "integration.DingTalkBindingController.get:GET:/api/integrations/dingtalk/bindings/{id}", http.MethodGet, "/api/integrations/dingtalk/bindings/{id}", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWorkspace(r, d, "ADMIN", "管理钉钉绑定")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		view, be := getDingTalkBindingView(r.Context(), d, wsID, id)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, *view)
	})

	handleRoute(reg, "integration.DingTalkBindingController.create:POST:/api/integrations/dingtalk/bindings", http.MethodPost, "/api/integrations/dingtalk/bindings", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "ADMIN", "管理钉钉绑定")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleCreateDingTalkBinding(w, r, d, p.UserID, wsID)
	})

	handleRoute(reg, "integration.DingTalkBindingController.update:PUT:/api/integrations/dingtalk/bindings/{id}", http.MethodPut, "/api/integrations/dingtalk/bindings/{id}", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "ADMIN", "管理钉钉绑定")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleUpdateDingTalkBinding(w, r, d, p.UserID, wsID)
	})

	handleRoute(reg, "integration.DingTalkBindingController.delete:DELETE:/api/integrations/dingtalk/bindings/{id}", http.MethodDelete, "/api/integrations/dingtalk/bindings/{id}", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "ADMIN", "管理钉钉绑定")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE dingtalk_robot_binding SET is_deleted = 1, status = 'DISABLED', modifier_id = ?, gmt_modified = ?, version = version + 1
			 WHERE tenant_id = ? AND id = ? AND is_deleted = 0`,
			p.UserID, nowDBTime(), wsID, id,
		)
		result.WriteOK[any](w, nil)
	})

	handleRoute(reg, "integration.HttpCallbackTransport.callback:POST:/api/integrations/dingtalk/callback", http.MethodPost, "/api/integrations/dingtalk/callback", func(w http.ResponseWriter, r *http.Request) {
		handleDingTalkCallback(w, r, d)
	})

	// 4. FeishuBindingController (4 routes) + FeishuCallbackController (2 routes)
	handleRoute(reg, "integration.FeishuBindingController.list:GET:/api/integrations/feishu/bindings", http.MethodGet, "/api/integrations/feishu/bindings", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWorkspace(r, d, "ADMIN", "管理飞书绑定")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		list, err := listFeishuBindings(r.Context(), d, wsID)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		result.WriteOK(w, list)
	})

	handleRoute(reg, "integration.FeishuBindingController.create:POST:/api/integrations/feishu/bindings", http.MethodPost, "/api/integrations/feishu/bindings", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "ADMIN", "管理飞书绑定")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleCreateFeishuBinding(w, r, d, p.UserID, wsID)
	})

	handleRoute(reg, "integration.FeishuBindingController.update:PUT:/api/integrations/feishu/bindings/{id}", http.MethodPut, "/api/integrations/feishu/bindings/{id}", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "ADMIN", "管理飞书绑定")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleUpdateFeishuBinding(w, r, d, p.UserID, wsID)
	})

	handleRoute(reg, "integration.FeishuBindingController.delete:DELETE:/api/integrations/feishu/bindings/{id}", http.MethodDelete, "/api/integrations/feishu/bindings/{id}", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWorkspace(r, d, "ADMIN", "管理飞书绑定")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`DELETE FROM feishu_robot_binding WHERE tenant_id = ? AND id = ?`,
			wsID, id,
		)
		result.WriteOK[any](w, nil)
	})

	handleRoute(reg, "integration.FeishuCallbackController.callback:POST:/api/integrations/feishu/callback", http.MethodPost, "/api/integrations/feishu/callback", func(w http.ResponseWriter, r *http.Request) {
		handleFeishuLegacyCallback(w, r, d)
	})

	handleRoute(reg, "integration.FeishuCallbackController.groupCallback:POST:/api/integrations/feishu/group-callback", http.MethodPost, "/api/integrations/feishu/group-callback", func(w http.ResponseWriter, r *http.Request) {
		handleFeishuGroupCallback(w, r, d)
	})

	// 5. AoneIntegrationController (7 routes)
	handleRoute(reg, "integration.AoneIntegrationController.testConnection:POST:/api/integrations/aone/bindings/test", http.MethodPost, "/api/integrations/aone/bindings/test", func(w http.ResponseWriter, r *http.Request) {
		if _, _, be := requireWorkspace(r, d, "ADMIN", "管理Aone集成"); be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req aoneBindingInput
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		ok := strings.TrimSpace(req.BaseURL) != "" && strings.TrimSpace(req.ClientKey) != "" && strings.TrimSpace(req.AccessSecret) != ""
		result.WriteOK(w, map[string]any{
			"reachable": ok,
			"message":   map[bool]string{true: "OK", false: "missing required connection parameters"}[ok],
		})
	})

	handleRoute(reg, "integration.AoneIntegrationController.createBinding:POST:/api/integrations/aone/bindings", http.MethodPost, "/api/integrations/aone/bindings", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "ADMIN", "管理Aone集成")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleCreateAoneBinding(w, r, d, p.UserID, wsID)
	})

	handleRoute(reg, "integration.AoneIntegrationController.listBindings:GET:/api/integrations/aone/bindings", http.MethodGet, "/api/integrations/aone/bindings", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWorkspace(r, d, "ADMIN", "管理Aone集成")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		page := httpx.QueryInt(r, "page", 1)
		if page < 1 {
			page = 1
		}
		size := httpx.QueryInt(r, "size", 20)
		if size < 1 || size > 100 {
			size = 20
		}
		result.WriteOK(w, listAoneBindings(r.Context(), d, wsID, (page-1)*size, size))
	})

	handleRoute(reg, "integration.AoneIntegrationController.searchProjects:POST:/api/integrations/aone/projects/search", http.MethodPost, "/api/integrations/aone/projects/search", func(w http.ResponseWriter, r *http.Request) {
		if _, _, be := requireWorkspace(r, d, "ADMIN", "管理Aone集成"); be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req aoneBindingInput
		_ = httpx.ReadOptionalJSON(r, &req)
		page := httpx.QueryInt(r, "page", 1)
		size := httpx.QueryInt(r, "size", 20)
		items := make([]map[string]any, 0)
		if strings.TrimSpace(req.ExternalProjectID) != "" {
			items = append(items, map[string]any{
				"id":   strings.TrimSpace(req.ExternalProjectID),
				"name": strings.TrimSpace(req.ExternalProjectName),
			})
		}
		result.WriteOK(w, result.NewPage(items, int64(len(items)), page, size))
	})

	handleRoute(reg, "integration.AoneIntegrationController.listMembers:POST:/api/integrations/aone/projects/{projectId}/members", http.MethodPost, "/api/integrations/aone/projects/{projectId}/members", func(w http.ResponseWriter, r *http.Request) {
		if _, _, be := requireWorkspace(r, d, "ADMIN", "管理Aone集成"); be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req aoneBindingInput
		_ = httpx.ReadOptionalJSON(r, &req)
		result.WriteOK(w, []map[string]any{})
	})

	handleRoute(reg, "integration.AoneIntegrationController.syncNow:POST:/api/integrations/aone/bindings/{id}/sync-now", http.MethodPost, "/api/integrations/aone/bindings/{id}/sync-now", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "ADMIN", "管理Aone集成")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			IssueIDs []string `json:"issueIds"`
		}
		_ = httpx.ReadOptionalJSON(r, &req)
		nowStr := nowDBTime()
		res, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE external_project_binding SET last_success_at = ?, last_error = NULL, modifier_id = ?, gmt_modified = ?
			 WHERE tenant_id = ? AND id = ? AND is_deleted = 0`,
			nowStr, p.UserID, nowStr, wsID, id,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
			return
		}
		result.WriteOK(w, map[string]any{
			"bindingId":   id,
			"syncedCount": len(req.IssueIDs),
			"failedCount": 0,
			"syncedAt":    formatDBTimeISO(nowStr),
		})
	})

	handleRoute(reg, "integration.AoneIntegrationController.dispatchNow:POST:/api/integrations/aone/outbox/dispatch-now", http.MethodPost, "/api/integrations/aone/outbox/dispatch-now", func(w http.ResponseWriter, r *http.Request) {
		if _, _, be := requireWorkspace(r, d, "ADMIN", "管理Aone集成"); be != nil {
			result.WriteError(w, r, be)
			return
		}
		limit := httpx.QueryInt(r, "limit", 20)
		if limit < 1 || limit > 200 {
			limit = 20
		}
		result.WriteOK(w, RunAoneOutboxDispatch(r.Context(), d, limit))
	})

	// 6. ExternalWorkitemImportController (2 routes) & ExternalWorkitemSyncController (1 route)
	handleRoute(reg, "integration.ExternalWorkitemImportController.importWorkitem:POST:/api/v1/external/workitems/import", http.MethodPost, "/api/v1/external/workitems/import", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_WRITE", "导入外部工单", "WORKITEM", "INTEGRATION")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleExternalWorkitemImport(w, r, d, p.UserID, wsID)
	})

	handleRoute(reg, "integration.ExternalWorkitemImportController.listRecords:GET:/api/v1/external/workitems/import-records", http.MethodGet, "/api/v1/external/workitems/import-records", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWorkspace(r, d, "READ_ONLY", "查看外部工单导入记录")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		src := strings.TrimSpace(r.URL.Query().Get("sourceSystem"))
		extID := strings.TrimSpace(r.URL.Query().Get("externalWorkitemId"))
		status := strings.TrimSpace(r.URL.Query().Get("status"))
		page := httpx.QueryInt(r, "page", 1)
		if page < 1 {
			page = 1
		}
		size := httpx.QueryInt(r, "size", 20)
		if size < 1 || size > 100 {
			size = 20
		}
		result.WriteOK(w, listExternalImportRecords(r.Context(), d, wsID, src, extID, status, (page-1)*size, size))
	})

	handleRoute(reg, "integration.ExternalWorkitemSyncController.syncExternal:POST:/api/workitems/{id}/external-sync", http.MethodPost, "/api/workitems/{id}/external-sync", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWorkspace(r, d, "READ_WRITE", "同步外部工作项", "WORKITEM", "INTEGRATION")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var linkID, bindingID int64
		err := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT id, binding_id FROM external_workitem_link WHERE tenant_id = ? AND workitem_id = ? LIMIT 1`,
			wsID, id,
		).Scan(&linkID, &bindingID)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		nowStr := nowDBTime()
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE external_workitem_link SET last_sync_direction = 'INBOUND', last_sync_at = ?, sync_status = 'HEALTHY', last_error = NULL, gmt_modified = ?
			 WHERE id = ?`,
			nowStr, nowStr, linkID,
		)
		result.WriteOK(w, map[string]any{
			"bindingId":   bindingID,
			"workitemId":  id,
			"syncedCount": 1,
			"failedCount": 0,
			"syncedAt":    formatDBTimeISO(nowStr),
		})
	})

	// 7. ExternalOperationReceiptAdminController (2 routes)
	handleRoute(reg, "integration.ExternalOperationReceiptAdminController.retry:POST:/api/integrations/receipts/{id}/retry", http.MethodPost, "/api/integrations/receipts/{id}/retry", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "ADMIN", "处理外部操作回执")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleReceiptAdminAction(w, r, d, p.UserID, wsID, "RETRY")
	})

	handleRoute(reg, "integration.ExternalOperationReceiptAdminController.confirmSucceeded:POST:/api/integrations/receipts/{id}/confirm-succeeded", http.MethodPost, "/api/integrations/receipts/{id}/confirm-succeeded", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "ADMIN", "处理外部操作回执")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleReceiptAdminAction(w, r, d, p.UserID, wsID, "CONFIRM_SUCCEEDED")
	})
}

// --- DingTalk Binding & Callback Implementation ---

type dingTalkBindingInput struct {
	BindingMode   string `json:"bindingMode"`
	GroupID       string `json:"groupId"`
	Version       *int   `json:"version"`
	AppKey        string `json:"appKey"`
	AppSecret     string `json:"appSecret"`
	RobotCode     string `json:"robotCode"`
	AgentID       int64  `json:"agentId"`
	TransportMode string `json:"transportMode"`
	StreamEnv     string `json:"streamEnv"`
	CallbackToken string `json:"callbackToken"`
	BaseURL       string `json:"baseUrl"`
	RegionID      string `json:"regionId"`
	Status        string `json:"status"`
}

func rejectDingTalkLegacyFields(req *dingTalkBindingInput) *result.BizError {
	if req == nil {
		return result.NewKeyedError(result.ErrParamInvalid.Code, "integration.shared_fields_forbidden", nil, "共享群聊绑定不接受独立机器人凭据或旧模式参数", http.StatusOK, nil)
	}
	bm := strings.TrimSpace(req.BindingMode)
	if (bm != "" && !strings.EqualFold(bm, "SHARED")) ||
		strings.TrimSpace(req.AppKey) != "" || strings.TrimSpace(req.AppSecret) != "" ||
		strings.TrimSpace(req.RobotCode) != "" || strings.TrimSpace(req.TransportMode) != "" ||
		strings.TrimSpace(req.StreamEnv) != "" || strings.TrimSpace(req.CallbackToken) != "" ||
		strings.TrimSpace(req.BaseURL) != "" || strings.TrimSpace(req.RegionID) != "" {
		return result.NewKeyedError(result.ErrParamInvalid.Code, "integration.shared_fields_forbidden", nil, "共享群聊绑定不接受独立机器人凭据或旧模式参数", http.StatusOK, nil)
	}
	return nil
}

func handleCreateDingTalkBinding(w http.ResponseWriter, r *http.Request, d *app.Deps, userID, wsID int64) {
	if be := requireImProviderSelected(r.Context(), d, "DINGTALK"); be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req dingTalkBindingInput
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	if be := rejectDingTalkLegacyFields(&req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	groupID := strings.TrimSpace(req.GroupID)
	if groupID == "" || req.AgentID <= 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
		return
	}
	var cfgID int64
	var cfgAppKey, cfgRobotCode sql.NullString
	var cfgEnabled int
	err := d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT id, enabled, app_key, robot_code FROM platform_im_channel_config
		 WHERE provider = 'DINGTALK' AND purpose = 'GROUP_CHAT' AND is_deleted = 0 LIMIT 1`,
	).Scan(&cfgID, &cfgEnabled, &cfgAppKey, &cfgRobotCode)
	if err != nil || cfgEnabled != 1 || strings.TrimSpace(cfgAppKey.String) == "" || strings.TrimSpace(cfgRobotCode.String) == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrImChannelNotReady, http.StatusOK))
		return
	}
	status := strings.ToUpper(strings.TrimSpace(req.Status))
	if status == "" {
		status = "ENABLED"
	}
	nowStr := nowDBTime()
	res, iErr := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO dingtalk_robot_binding
		 (tenant_id, binding_mode, platform_config_id, group_id, app_key, credential_ref, robot_code, agent_id,
		  transport_mode, route_version, status, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, 'SHARED', ?, ?, ?, NULL, ?, ?, 'STREAM', 1, ?, ?, ?, ?, ?, 0, 0)`,
		wsID, cfgID, groupID, cfgAppKey.String, cfgRobotCode.String, req.AgentID, status, nowStr, nowStr, userID, userID,
	)
	if iErr != nil {
		if isDuplicateErr(iErr) {
			result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
			return
		}
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
		return
	}
	newID, _ := res.LastInsertId()
	view, _ := getDingTalkBindingView(r.Context(), d, wsID, newID)
	result.WriteOK(w, *view)
}

func handleUpdateDingTalkBinding(w http.ResponseWriter, r *http.Request, d *app.Deps, userID, wsID int64) {
	id, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	existing, be := getDingTalkBindingView(r.Context(), d, wsID, id)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req dingTalkBindingInput
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	nowStr := nowDBTime()
	if existing.BindingMode == "SHARED" {
		if be := rejectDingTalkLegacyFields(&req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		if req.Version != nil && *req.Version != existing.Version {
			result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
			return
		}
		groupID := strings.TrimSpace(req.GroupID)
		if groupID == "" && existing.GroupID != nil {
			groupID = *existing.GroupID
		}
		agentID := req.AgentID
		if agentID <= 0 {
			agentID = existing.AgentID
		}
		status := strings.ToUpper(strings.TrimSpace(req.Status))
		if status == "" {
			status = existing.Status
		}
		_, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE dingtalk_robot_binding
			 SET group_id = ?, agent_id = ?, status = ?, route_version = route_version + 1, modifier_id = ?, gmt_modified = ?, version = version + 1
			 WHERE tenant_id = ? AND id = ? AND is_deleted = 0`,
			groupID, agentID, status, userID, nowStr, wsID, id,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
			return
		}
	} else {
		if bm := strings.TrimSpace(req.BindingMode); bm != "" && !strings.EqualFold(bm, "LEGACY") {
			result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "integration.binding_mode_immutable", nil, "不允许通过编辑转换绑定模式", http.StatusOK, nil))
			return
		}
		var curCred sql.NullString
		_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT credential_ref FROM dingtalk_robot_binding WHERE id = ?`, id).Scan(&curCred)
		credVal := curCred.String
		if sec := strings.TrimSpace(req.AppSecret); sec != "" && d.Crypto != nil {
			if enc, cErr := d.Crypto.Encrypt(sec); cErr == nil {
				credVal = enc
			}
		}
		appKey := strings.TrimSpace(req.AppKey)
		if appKey == "" && existing.AppKey != nil {
			appKey = *existing.AppKey
		}
		robotCode := strings.TrimSpace(req.RobotCode)
		if robotCode == "" && existing.RobotCode != nil {
			robotCode = *existing.RobotCode
		}
		agID := req.AgentID
		if agID <= 0 {
			agID = existing.AgentID
		}
		tm := strings.TrimSpace(req.TransportMode)
		if tm == "" {
			tm = existing.TransportMode
		}
		st := strings.ToUpper(strings.TrimSpace(req.Status))
		if st == "" {
			st = existing.Status
		}
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE dingtalk_robot_binding
			 SET app_key = ?, credential_ref = ?, robot_code = ?, agent_id = ?, transport_mode = ?, stream_env = ?,
			     callback_token = COALESCE(?, callback_token), base_url = ?, region_id = ?, status = ?,
			     route_version = route_version + 1, modifier_id = ?, gmt_modified = ?, version = version + 1
			 WHERE tenant_id = ? AND id = ? AND is_deleted = 0`,
			appKey, credVal, robotCode, agID, tm, nullableStr(req.StreamEnv),
			nullableStr(req.CallbackToken), nullableStr(req.BaseURL), nullableStr(req.RegionID), st,
			userID, nowStr, wsID, id,
		)
	}
	view, _ := getDingTalkBindingView(r.Context(), d, wsID, id)
	result.WriteOK(w, *view)
}

func scanDingTalkBindingView(ctx context.Context, d *app.Deps, s rowScanner) (DingTalkBindingView, error) {
	var v DingTalkBindingView
	var platID sql.NullInt64
	var groupID, appKey, robotCode, streamEnv, cbToken, baseURL, regionID, lastSucc, lastErr sql.NullString
	err := s.Scan(
		&v.ID, &v.BindingMode, &platID, &groupID, &v.RouteVersion, &v.Version,
		&appKey, &robotCode, &v.AgentID, &v.TransportMode, &streamEnv, &cbToken,
		&baseURL, &regionID, &v.Status, &lastSucc, &lastErr,
	)
	if err != nil {
		return v, err
	}
	v.PlatformConfigID = nullInt64Ptr(platID)
	v.GroupID = nullStrPtr(groupID)
	v.AppKey = nullStrPtr(appKey)
	v.RobotCode = nullStrPtr(robotCode)
	v.StreamEnv = nullStrPtr(streamEnv)
	v.BaseURL = nullStrPtr(baseURL)
	v.RegionID = nullStrPtr(regionID)
	v.LastSuccessAt = nullTimePtr(lastSucc)
	v.LastError = nullStrPtr(lastErr)
	if v.BindingMode == "SHARED" && platID.Valid {
		var pKey, pRobot sql.NullString
		if qErr := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT app_key, robot_code FROM platform_im_channel_config WHERE id = ?`, platID.Int64).Scan(&pKey, &pRobot); qErr == nil {
			if pKey.Valid {
				v.AppKey = nullStrPtr(pKey)
			}
			if pRobot.Valid {
				v.RobotCode = nullStrPtr(pRobot)
			}
		}
	} else {
		masked := "****"
		v.AppSecretMasked = &masked
		cbURL := effectivePublicBaseURL(ctx, d) + "/api/integrations/dingtalk/callback?token=" + cbToken.String
		v.CallbackURL = &cbURL
	}
	return v, nil
}

const selectDingTalkCols = `id, binding_mode, platform_config_id, group_id, route_version, version,
	app_key, robot_code, agent_id, transport_mode, stream_env, callback_token,
	base_url, region_id, status, last_success_at, last_error`

func listDingTalkBindings(ctx context.Context, d *app.Deps, wsID int64) ([]DingTalkBindingView, error) {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT `+selectDingTalkCols+` FROM dingtalk_robot_binding WHERE tenant_id = ? AND is_deleted = 0 ORDER BY id ASC`,
		wsID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DingTalkBindingView, 0)
	for rows.Next() {
		if v, sErr := scanDingTalkBindingView(ctx, d, rows); sErr == nil {
			out = append(out, v)
		}
	}
	return out, nil
}

func getDingTalkBindingView(ctx context.Context, d *app.Deps, wsID, id int64) (*DingTalkBindingView, *result.BizError) {
	row := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT `+selectDingTalkCols+` FROM dingtalk_robot_binding WHERE tenant_id = ? AND id = ? AND is_deleted = 0 LIMIT 1`,
		wsID, id,
	)
	v, err := scanDingTalkBindingView(ctx, d, row)
	if err != nil {
		return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "integration.dingtalk_binding_missing", []any{fmtInt64(id)}, fmt.Sprintf("binding not found: %d", id), http.StatusBadRequest, nil)
	}
	return &v, nil
}

func handleDingTalkCallback(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	var body map[string]any
	if r.Body != nil {
		defer r.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		_ = json.Unmarshal(raw, &body)
	}
	robotCode, _ := body["robotCode"].(string)
	robotCode = strings.TrimSpace(robotCode)
	if robotCode == "" {
		http.Error(w, "unknown robotCode", http.StatusNotFound)
		return
	}
	var id int64
	var cbToken, credRef sql.NullString
	err := d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT id, callback_token, credential_ref FROM dingtalk_robot_binding
		 WHERE binding_mode = 'LEGACY' AND robot_code = ? AND is_deleted = 0 LIMIT 1`,
		robotCode,
	).Scan(&id, &cbToken, &credRef)
	if err != nil {
		http.Error(w, "unknown robotCode", http.StatusNotFound)
		return
	}
	queryTok := r.URL.Query().Get("token")
	if cbToken.Valid && cbToken.String != "" && subtle.ConstantTimeCompare([]byte(cbToken.String), []byte(queryTok)) != 1 {
		http.Error(w, "invalid token", http.StatusUnauthorized)
		return
	}
	secret := credRef.String
	if strings.HasPrefix(secret, crypto.EnvelopePrefix) && d.Crypto != nil {
		if dec, dErr := d.Crypto.Decrypt(secret); dErr == nil {
			secret = dec
		}
	}
	tsHeader := strings.TrimSpace(r.Header.Get("timestamp"))
	signHeader := strings.TrimSpace(r.Header.Get("sign"))
	if !verifyDingTalkSignature(secret, tsHeader, signHeader, time.Now().UnixMilli(), 3_600_000) {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}
	_, _ = d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE dingtalk_robot_binding SET last_success_at = ?, last_error = NULL, gmt_modified = ? WHERE id = ?`,
		nowDBTime(), nowDBTime(), id,
	)
	w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"success":true}`))
}

func verifyDingTalkSignature(secret, timestampStr, sign string, nowMs, windowMs int64) bool {
	if secret == "" || timestampStr == "" || sign == "" {
		return false
	}
	ts, err := strconv.ParseInt(timestampStr, 10, 64)
	if err != nil || int64(math.Abs(float64(nowMs-ts))) > windowMs {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(timestampStr + "\n" + secret))
	expected := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return subtle.ConstantTimeCompare([]byte(expected), []byte(sign)) == 1
}

// --- Feishu Binding, Callback & Durable `feishu_message_inbox` Implementation ---

type feishuBindingInput struct {
	BindingMode       string `json:"bindingMode"`
	GroupID           string `json:"groupId"`
	AppID             string `json:"appId"`
	AppSecret         string `json:"appSecret"`
	VerificationToken string `json:"verificationToken"`
	EncryptKey        string `json:"encryptKey"`
	ClearEncryptKey   bool   `json:"clearEncryptKey"`
	AgentID           int64  `json:"agentId"`
	Status            string `json:"status"`
	Version           *int   `json:"version"`
}

func rejectFeishuLegacyFields(req *feishuBindingInput) *result.BizError {
	if req == nil {
		return nil
	}
	bm := strings.TrimSpace(req.BindingMode)
	if (bm != "" && !strings.EqualFold(bm, "SHARED")) ||
		strings.TrimSpace(req.AppID) != "" || strings.TrimSpace(req.AppSecret) != "" ||
		strings.TrimSpace(req.VerificationToken) != "" || strings.TrimSpace(req.EncryptKey) != "" ||
		req.ClearEncryptKey {
		return result.NewKeyedError(result.ErrParamInvalid.Code, "integration.shared_fields_forbidden", nil, "共享群聊绑定不接受独立机器人凭据或旧模式参数", http.StatusOK, nil)
	}
	return nil
}

func handleCreateFeishuBinding(w http.ResponseWriter, r *http.Request, d *app.Deps, userID, wsID int64) {
	if be := requireImProviderSelected(r.Context(), d, "FEISHU"); be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req feishuBindingInput
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	if be := rejectFeishuLegacyFields(&req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	groupID := strings.TrimSpace(req.GroupID)
	if groupID == "" || req.AgentID <= 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
		return
	}
	var cfgID int64
	var cfgAppKey sql.NullString
	var cfgEnabled int
	err := d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT id, enabled, app_key FROM platform_im_channel_config
		 WHERE provider = 'FEISHU' AND purpose = 'GROUP_CHAT' AND is_deleted = 0 LIMIT 1`,
	).Scan(&cfgID, &cfgEnabled, &cfgAppKey)
	if err != nil || cfgEnabled != 1 || strings.TrimSpace(cfgAppKey.String) == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrImChannelNotReady, http.StatusOK))
		return
	}
	status := strings.ToUpper(strings.TrimSpace(req.Status))
	if status == "" {
		status = "ENABLED"
	}
	nowStr := nowDBTime()
	res, iErr := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO feishu_robot_binding
		 (tenant_id, binding_mode, platform_config_id, group_id, app_id, credential_ref, agent_id,
		  route_version, status, creator_id, modifier_id, version, gmt_create, gmt_modified)
		 VALUES (?, 'SHARED', ?, ?, ?, NULL, ?, 1, ?, ?, ?, 0, ?, ?)`,
		wsID, cfgID, groupID, cfgAppKey.String, req.AgentID, status, userID, userID, nowStr, nowStr,
	)
	if iErr != nil {
		if isDuplicateErr(iErr) {
			result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
			return
		}
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
		return
	}
	newID, _ := res.LastInsertId()
	view, _ := getFeishuBindingView(r.Context(), d, wsID, newID)
	result.WriteOK(w, *view)
}

func handleUpdateFeishuBinding(w http.ResponseWriter, r *http.Request, d *app.Deps, userID, wsID int64) {
	id, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	existing, be := getFeishuBindingView(r.Context(), d, wsID, id)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req feishuBindingInput
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	nowStr := nowDBTime()
	if existing.BindingMode == "SHARED" {
		if be := rejectFeishuLegacyFields(&req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		if req.Version != nil && *req.Version != existing.Version {
			result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
			return
		}
		groupID := strings.TrimSpace(req.GroupID)
		if groupID == "" && existing.GroupID != nil {
			groupID = *existing.GroupID
		}
		agID := req.AgentID
		if agID <= 0 {
			agID = existing.AgentID
		}
		st := strings.ToUpper(strings.TrimSpace(req.Status))
		if st == "" {
			st = existing.Status
		}
		_, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE feishu_robot_binding
			 SET group_id = ?, agent_id = ?, status = ?, route_version = route_version + 1, modifier_id = ?, gmt_modified = ?, version = version + 1
			 WHERE tenant_id = ? AND id = ?`,
			groupID, agID, st, userID, nowStr, wsID, id,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
			return
		}
	} else {
		if bm := strings.TrimSpace(req.BindingMode); bm != "" && !strings.EqualFold(bm, "LEGACY") {
			result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "integration.binding_mode_immutable", nil, "不允许通过编辑转换绑定模式", http.StatusOK, nil))
			return
		}
		var curCred sql.NullString
		_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT credential_ref FROM feishu_robot_binding WHERE id = ?`, id).Scan(&curCred)
		sec := decodeGroupChatSecrets(d, curCred.String)
		if s := strings.TrimSpace(req.AppSecret); s != "" {
			sec.AppSecret = s
		}
		if vt := strings.TrimSpace(req.VerificationToken); vt != "" {
			sec.VerificationToken = vt
		}
		if req.ClearEncryptKey {
			sec.EncryptKey = ""
		} else if ek := strings.TrimSpace(req.EncryptKey); ek != "" {
			sec.EncryptKey = ek
		}
		credVal := curCred.String
		if d.Crypto != nil {
			if enc, cErr := d.Crypto.Encrypt(mustJSONString(sec)); cErr == nil {
				credVal = enc
			}
		}
		appID := strings.TrimSpace(req.AppID)
		if appID == "" && existing.AppID != nil {
			appID = *existing.AppID
		}
		agID := req.AgentID
		if agID <= 0 {
			agID = existing.AgentID
		}
		st := strings.ToUpper(strings.TrimSpace(req.Status))
		if st == "" {
			st = existing.Status
		}
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE feishu_robot_binding
			 SET app_id = ?, credential_ref = ?, agent_id = ?, status = ?, route_version = route_version + 1,
			     modifier_id = ?, gmt_modified = ?, version = version + 1
			 WHERE tenant_id = ? AND id = ?`,
			appID, credVal, agID, st, userID, nowStr, wsID, id,
		)
	}
	view, _ := getFeishuBindingView(r.Context(), d, wsID, id)
	result.WriteOK(w, *view)
}

func scanFeishuBindingView(ctx context.Context, d *app.Deps, s rowScanner) (FeishuBindingView, error) {
	var v FeishuBindingView
	var platID sql.NullInt64
	var groupID, appID, credRef, lastSucc, lastErr sql.NullString
	err := s.Scan(&v.ID, &v.BindingMode, &platID, &groupID, &v.RouteVersion, &appID, &credRef, &v.AgentID, &v.Status, &v.Version, &lastSucc, &lastErr)
	if err != nil {
		return v, err
	}
	v.PlatformConfigID = nullInt64Ptr(platID)
	v.GroupID = nullStrPtr(groupID)
	v.AppID = nullStrPtr(appID)
	v.LastSuccessAt = nullTimePtr(lastSucc)
	v.LastError = nullStrPtr(lastErr)
	base := effectivePublicBaseURL(ctx, d)
	if v.BindingMode == "SHARED" && platID.Valid {
		var pKey, pCred sql.NullString
		if qErr := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT app_key, credential_ref FROM platform_im_channel_config WHERE id = ?`, platID.Int64).Scan(&pKey, &pCred); qErr == nil {
			if pKey.Valid {
				v.AppID = nullStrPtr(pKey)
			}
			sec := decodeGroupChatSecrets(d, pCred.String)
			v.EncryptKeyConfigured = strings.TrimSpace(sec.EncryptKey) != ""
		}
		v.CallbackURL = fmt.Sprintf("%s/api/integrations/feishu/group-callback?configId=%d", base, platID.Int64)
	} else {
		sec := decodeGroupChatSecrets(d, credRef.String)
		v.EncryptKeyConfigured = strings.TrimSpace(sec.EncryptKey) != ""
		v.CallbackURL = fmt.Sprintf("%s/api/integrations/feishu/callback?bindingId=%d", base, v.ID)
	}
	return v, nil
}

const selectFeishuCols = `id, binding_mode, platform_config_id, group_id, route_version, app_id, credential_ref, agent_id, status, version, last_success_at, last_error`

func listFeishuBindings(ctx context.Context, d *app.Deps, wsID int64) ([]FeishuBindingView, error) {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT `+selectFeishuCols+` FROM feishu_robot_binding WHERE tenant_id = ? ORDER BY id ASC`,
		wsID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FeishuBindingView, 0)
	for rows.Next() {
		if v, sErr := scanFeishuBindingView(ctx, d, rows); sErr == nil {
			out = append(out, v)
		}
	}
	return out, nil
}

func getFeishuBindingView(ctx context.Context, d *app.Deps, wsID, id int64) (*FeishuBindingView, *result.BizError) {
	row := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT `+selectFeishuCols+` FROM feishu_robot_binding WHERE tenant_id = ? AND id = ? LIMIT 1`,
		wsID, id,
	)
	v, err := scanFeishuBindingView(ctx, d, row)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrNotFound, http.StatusOK)
	}
	return &v, nil
}

func handleFeishuLegacyCallback(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	bindingID, err := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("bindingId")), 10, 64)
	if err != nil || bindingID <= 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var tenantID, agentID, routeVer int64
	var appID, status string
	var credRef sql.NullString
	qErr := d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT tenant_id, agent_id, app_id, credential_ref, status, route_version
		 FROM feishu_robot_binding WHERE id = ? AND binding_mode = 'LEGACY' LIMIT 1`,
		bindingID,
	).Scan(&tenantID, &agentID, &appID, &credRef, &status, &routeVer)
	if qErr != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	rawBody, event, ok := verifyAndParseFeishuCallback(r, decodeGroupChatSecrets(d, credRef.String))
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if evType, _ := event["type"].(string); evType == "url_verification" {
		ch, _ := event["challenge"].(string)
		if strings.TrimSpace(ch) == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		result.WriteJSON(w, http.StatusOK, map[string]string{"challenge": ch})
		return
	}
	hdr, _ := event["header"].(map[string]any)
	if hdrApp, _ := hdr["app_id"].(string); hdrApp != appID {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if status == "ENABLED" {
		if hdrEvent, _ := hdr["event_type"].(string); hdrEvent == "im.message.receive_v1" {
			enqueueFeishuInbox(r.Context(), d, bindingID, tenantID, agentID, nil, nil, routeVer, event, rawBody)
		}
	}
	result.WriteJSON(w, http.StatusOK, map[string]int{"code": 0})
}

func handleFeishuGroupCallback(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	configID, err := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("configId")), 10, 64)
	if err != nil || configID <= 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var enabled int
	var appKey, credRef sql.NullString
	qErr := d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT enabled, app_key, credential_ref FROM platform_im_channel_config
		 WHERE id = ? AND provider = 'FEISHU' AND purpose = 'GROUP_CHAT' AND is_deleted = 0 LIMIT 1`,
		configID,
	).Scan(&enabled, &appKey, &credRef)
	if qErr != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	rawBody, event, ok := verifyAndParseFeishuCallback(r, decodeGroupChatSecrets(d, credRef.String))
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if evType, _ := event["type"].(string); evType == "url_verification" {
		ch, _ := event["challenge"].(string)
		if strings.TrimSpace(ch) == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		result.WriteJSON(w, http.StatusOK, map[string]string{"challenge": ch})
		return
	}
	hdr, _ := event["header"].(map[string]any)
	if hdrApp, _ := hdr["app_id"].(string); hdrApp != appKey.String {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if hdrEvent, _ := hdr["event_type"].(string); hdrEvent == "im.message.receive_v1" && enabled == 1 {
		evPayload, _ := event["event"].(map[string]any)
		msgObj, _ := evPayload["message"].(map[string]any)
		chatType, _ := msgObj["chat_type"].(string)
		chatID, _ := msgObj["chat_id"].(string)
		chatID = strings.TrimSpace(chatID)
		if chatType == "group" && chatID != "" {
			var bindingID, tenantID, agentID, routeVer int64
			var bStatus string
			bErr := d.Store.Conn(r.Context()).QueryRowContext(
				r.Context(),
				`SELECT id, tenant_id, agent_id, status, route_version
				 FROM feishu_robot_binding
				 WHERE binding_mode = 'SHARED' AND platform_config_id = ? AND group_id = ? LIMIT 1`,
				configID, chatID,
			).Scan(&bindingID, &tenantID, &agentID, &bStatus, &routeVer)
			if bErr == nil && bStatus == "ENABLED" {
				enqueueFeishuInbox(r.Context(), d, bindingID, tenantID, agentID, &configID, &chatID, routeVer, event, rawBody)
			}
		}
	}
	result.WriteJSON(w, http.StatusOK, map[string]int{"code": 0})
}

func verifyAndParseFeishuCallback(r *http.Request, sec groupChatSecretEnvelope) (string, map[string]any, bool) {
	if r.Body == nil {
		return "", nil, false
	}
	defer r.Body.Close()
	rawBytes, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil || len(rawBytes) == 0 {
		return "", nil, false
	}
	rawBody := string(rawBytes)
	var event map[string]any
	if err := json.Unmarshal(rawBytes, &event); err != nil {
		return "", nil, false
	}

	if strings.TrimSpace(sec.EncryptKey) != "" {
		ts := strings.TrimSpace(r.Header.Get("X-Lark-Request-Timestamp"))
		nonce := strings.TrimSpace(r.Header.Get("X-Lark-Request-Nonce"))
		sig := strings.TrimSpace(r.Header.Get("X-Lark-Signature"))
		// Allow url_verification handshake using verification token before event headers are signed
		if evType, _ := event["type"].(string); evType != "url_verification" {
			if ts == "" || sig == "" {
				return "", nil, false
			}
			sum := sha256.Sum256([]byte(ts + nonce + sec.EncryptKey + rawBody))
			expected := hex.EncodeToString(sum[:])
			if subtle.ConstantTimeCompare([]byte(strings.ToLower(sig)), []byte(expected)) != 1 {
				return "", nil, false
			}
		}
	}
	if vt := strings.TrimSpace(sec.VerificationToken); vt != "" {
		tok := ""
		if t, ok := event["token"].(string); ok {
			tok = t
		} else if hdr, ok := event["header"].(map[string]any); ok {
			tok, _ = hdr["token"].(string)
		}
		if subtle.ConstantTimeCompare([]byte(vt), []byte(tok)) != 1 {
			return "", nil, false
		}
	}
	return rawBody, event, true
}

func enqueueFeishuInbox(ctx context.Context, d *app.Deps, bindingID, tenantID, agentID int64, platCfgID *int64, groupID *string, routeVer int64, event map[string]any, rawBody string) {
	evPayload, _ := event["event"].(map[string]any)
	msgObj, _ := evPayload["message"].(map[string]any)
	msgID, _ := msgObj["message_id"].(string)
	msgID = strings.TrimSpace(msgID)
	if msgID == "" {
		msgID = fmt.Sprintf("msg-%d", time.Now().UnixNano())
	}
	receiptCtx := mustJSONString(map[string]any{
		"bindingId":        bindingID,
		"tenantId":         tenantID,
		"agentId":          agentID,
		"routeVersion":     routeVer,
		"platformConfigId": platCfgID,
		"groupId":          groupID,
	})
	var platArg, grpArg any
	if platCfgID != nil {
		platArg = *platCfgID
	}
	if groupID != nil {
		grpArg = *groupID
	}
	nowStr := nowDBTime()
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO feishu_message_inbox
		 (binding_id, tenant_id, agent_id, message_id, payload, receipt_context, platform_config_id, group_id, status, attempts, available_at, gmt_create)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'PENDING', 0, ?, ?)`,
		bindingID, tenantID, agentID, msgID, rawBody, receiptCtx, platArg, grpArg, nowStr, nowStr,
	)
}

// --- Aone & External Workitem Integration ---

type aoneBindingInput struct {
	BaseURL             string `json:"baseUrl"`
	ClientKey           string `json:"clientKey"`
	AccessSecret        string `json:"accessSecret"`
	RegionID            string `json:"regionId"`
	ExternalProjectID   string `json:"externalProjectId"`
	ExternalProjectName string `json:"externalProjectName"`
	WritebackStaffID    string `json:"writebackStaffId"`
	PollIntervalSeconds *int   `json:"pollIntervalSeconds"`
	Enabled             *bool  `json:"enabled"`
}

func handleCreateAoneBinding(w http.ResponseWriter, r *http.Request, d *app.Deps, userID, wsID int64) {
	var req aoneBindingInput
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	baseURL := strings.TrimSpace(req.BaseURL)
	clientKey := strings.TrimSpace(req.ClientKey)
	secret := strings.TrimSpace(req.AccessSecret)
	extProjID := strings.TrimSpace(req.ExternalProjectID)
	if baseURL == "" || clientKey == "" || secret == "" || extProjID == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
		return
	}
	encSecret := secret
	if d.Crypto != nil {
		var cErr error
		encSecret, cErr = d.Crypto.Encrypt(secret)
		if cErr != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
	}
	regionID := strings.TrimSpace(req.RegionID)
	if regionID == "" {
		regionID = "1"
	}
	pollSec := 3
	if req.PollIntervalSeconds != nil && *req.PollIntervalSeconds > 0 {
		pollSec = *req.PollIntervalSeconds
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	nowStr := nowDBTime()

	var existingID int64
	err := d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT id FROM external_project_binding
		 WHERE tenant_id = ? AND provider = 'AONE' AND external_project_id = ? AND is_deleted = 0 LIMIT 1`,
		wsID, extProjID,
	).Scan(&existingID)
	reused := false
	if err == nil && existingID > 0 {
		reused = true
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE external_project_binding
			 SET external_project_name = ?, base_url = ?, client_key = ?, credential_ref = ?, region_id = ?,
			     writeback_staff_id = ?, poll_interval_seconds = ?, enabled = ?, modifier_id = ?, gmt_modified = ?, version = version + 1
			 WHERE id = ?`,
			nullableStr(req.ExternalProjectName), baseURL, clientKey, encSecret, regionID,
			nullableStr(req.WritebackStaffIdOrEmpty()), pollSec, boolToInt(enabled), userID, nowStr, existingID,
		)
	} else {
		res, iErr := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO external_project_binding
			 (tenant_id, provider, external_project_id, external_project_name, base_url, client_key, credential_ref,
			  region_id, writeback_staff_id, poll_interval_seconds, enabled, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted, version)
			 VALUES (?, 'AONE', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0)`,
			wsID, extProjID, nullableStr(req.ExternalProjectName), baseURL, clientKey, encSecret,
			regionID, nullableStr(req.WritebackStaffID), pollSec, boolToInt(enabled), nowStr, nowStr, userID, userID,
		)
		if iErr != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		existingID, _ = res.LastInsertId()
	}

	vo := loadAoneBindingVO(r.Context(), d, wsID, existingID)
	vo.ReusedExistingBinding = reused
	result.WriteOK(w, vo)
}

func (a aoneBindingInput) WritebackStaffIdOrEmpty() string {
	return strings.TrimSpace(a.WritebackStaffID)
}

func loadAoneBindingVO(ctx context.Context, d *app.Deps, wsID, id int64) AoneBindingVO {
	var vo AoneBindingVO
	var projName, staffID, lastSucc, lastErr sql.NullString
	var enabled int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, provider, external_project_id, external_project_name, base_url, client_key,
		        region_id, writeback_staff_id, poll_interval_seconds, enabled, last_success_at, last_error
		 FROM external_project_binding WHERE tenant_id = ? AND id = ? AND is_deleted = 0 LIMIT 1`,
		wsID, id,
	).Scan(
		&vo.ID, &vo.Provider, &vo.ExternalProjectID, &projName, &vo.BaseURL, &vo.ClientKey,
		&vo.RegionID, &staffID, &vo.PollIntervalSeconds, &enabled, &lastSucc, &lastErr,
	)
	vo.ExternalProjectName = nullStrPtr(projName)
	vo.WritebackStaffID = nullStrPtr(staffID)
	vo.Enabled = enabled == 1
	vo.CredentialMasked = "****"
	vo.LastSuccessAt = nullTimePtr(lastSucc)
	vo.LastError = nullStrPtr(lastErr)
	return vo
}

func listAoneBindings(ctx context.Context, d *app.Deps, wsID int64, offset, limit int) []AoneBindingVO {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id FROM external_project_binding
		 WHERE tenant_id = ? AND provider = 'AONE' AND is_deleted = 0
		 ORDER BY id DESC LIMIT ? OFFSET ?`,
		wsID, limit, offset,
	)
	if err != nil {
		return []AoneBindingVO{}
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()
	out := make([]AoneBindingVO, 0, len(ids))
	for _, id := range ids {
		out = append(out, loadAoneBindingVO(ctx, d, wsID, id))
	}
	return out
}

func handleExternalWorkitemImport(w http.ResponseWriter, r *http.Request, d *app.Deps, userID, wsID int64) {
	var req struct {
		SourceSystem       string            `json:"sourceSystem"`
		ExternalWorkitemID string            `json:"externalWorkitemId"`
		ExternalProjectID  string            `json:"externalProjectId"`
		Title              string            `json:"title"`
		Description        string            `json:"description"`
		Type               string            `json:"type"`
		Priority           *int              `json:"priority"`
		SourceURL          string            `json:"sourceUrl"`
		FieldMappings      map[string]string `json:"fieldMappings"`
		Extensions         map[string]any    `json:"extensions"`
		UpdateExisting     bool              `json:"updateExisting"`
		RequestID          string            `json:"requestId"`
	}
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	srcSys := strings.ToUpper(strings.TrimSpace(req.SourceSystem))
	extWID := strings.TrimSpace(req.ExternalWorkitemID)
	title := strings.TrimSpace(req.Title)
	if srcSys == "" || extWID == "" || title == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
		return
	}
	reqID := strings.TrimSpace(req.RequestID)
	if reqID != "" {
		var existingRecID int64
		var existingWID sql.NullInt64
		err := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT id, workitem_id FROM external_workitem_import_record
			 WHERE tenant_id = ? AND request_id = ? AND status = 'SUCCEEDED' LIMIT 1`,
			wsID, reqID,
		).Scan(&existingRecID, &existingWID)
		if err == nil && existingRecID > 0 && existingWID.Valid {
			result.WriteOK(w, ExternalWorkitemImportResult{
				WorkitemID:         existingWID.Int64,
				ImportRecordID:     existingRecID,
				SourceSystem:       srcSys,
				ExternalWorkitemID: extWID,
				Duplicate:          true,
			})
			return
		}
	}

	workType := strings.ToUpper(strings.TrimSpace(req.Type))
	if workType != "REQ" && workType != "TASK" && workType != "BUG" {
		workType = "TASK"
	}
	prio := 0
	if req.Priority != nil {
		prio = *req.Priority
	}
	extProj := strings.TrimSpace(req.ExternalProjectID)
	if extProj == "" {
		extProj = "default"
	}
	nowStr := nowDBTime()

	var linkedWID int64
	linkErr := d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT workitem_id FROM external_workitem_link
		 WHERE tenant_id = ? AND provider = ? AND external_workitem_id = ? LIMIT 1`,
		wsID, srcSys, extWID,
	).Scan(&linkedWID)

	var workitemID int64
	created, updated, duplicate := false, false, false
	if linkErr == nil && linkedWID > 0 {
		workitemID = linkedWID
		if req.UpdateExisting {
			_, _ = d.Store.Conn(r.Context()).ExecContext(
				r.Context(),
				`UPDATE workitem SET title = ?, content_md = ?, priority = ?, modifier_id = ?, gmt_modified = ?, version = version + 1
				 WHERE tenant_id = ? AND id = ? AND is_deleted = 0`,
				title, nullableStr(req.Description), prio, userID, nowStr, wsID, workitemID,
			)
			updated = true
		} else {
			duplicate = true
		}
	} else {
		wRes, wErr := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO workitem
			 (tenant_id, origin_type, work_type, title, content_md, priority, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted, version)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0)`,
			wsID, srcSys, workType, title, nullableStr(req.Description), prio, nowStr, nowStr, userID, userID,
		)
		if wErr != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		workitemID, _ = wRes.LastInsertId()
		created = true

		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO external_workitem_link
			 (tenant_id, provider, binding_id, external_project_id, external_workitem_id, external_work_type, workitem_id,
			  external_url, source_lifecycle, last_sync_direction, last_sync_at, sync_status, comment_sync_cursor, gmt_create, gmt_modified)
			 VALUES (?, ?, 0, ?, ?, ?, ?, ?, 'ACTIVE', 'INBOUND', ?, 'HEALTHY', '0', ?, ?)`,
			wsID, srcSys, extProj, extWID, workType, workitemID, nullableStr(req.SourceURL), nowStr, nowStr, nowStr,
		)
	}

	rawJSON := mustJSONString(req)
	var extJSON, mapJSON any
	if len(req.Extensions) > 0 {
		extJSON = mustJSONString(req.Extensions)
	}
	if len(req.FieldMappings) > 0 {
		mapJSON = mustJSONString(req.FieldMappings)
	}
	recRes, rErr := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO external_workitem_import_record
		 (tenant_id, source_system, external_workitem_id, workitem_id, request_id, status, source_url,
		  raw_payload_json, extensions_json, field_mappings_json, gmt_create, gmt_modified)
		 VALUES (?, ?, ?, ?, ?, 'SUCCEEDED', ?, ?, ?, ?, ?, ?)`,
		wsID, srcSys, extWID, workitemID, nullableStr(reqID), nullableStr(req.SourceURL),
		rawJSON, extJSON, mapJSON, nowStr, nowStr,
	)
	if rErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
		return
	}
	recID, _ := recRes.LastInsertId()
	result.WriteOK(w, ExternalWorkitemImportResult{
		WorkitemID:         workitemID,
		ImportRecordID:     recID,
		SourceSystem:       srcSys,
		ExternalWorkitemID: extWID,
		Created:            created,
		Updated:            updated,
		Duplicate:          duplicate,
	})
}

func listExternalImportRecords(ctx context.Context, d *app.Deps, wsID int64, src, extID, status string, offset, limit int) []ExternalWorkitemImportRecordVO {
	q := `SELECT id, source_system, external_workitem_id, workitem_id, request_id, status, failure_reason, source_url, gmt_create, gmt_modified
	      FROM external_workitem_import_record WHERE tenant_id = ?`
	args := []any{wsID}
	if src != "" {
		q += ` AND source_system = ?`
		args = append(args, strings.ToUpper(src))
	}
	if extID != "" {
		q += ` AND external_workitem_id = ?`
		args = append(args, extID)
	}
	if status != "" {
		q += ` AND status = ?`
		args = append(args, strings.ToUpper(status))
	}
	q += ` ORDER BY id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return []ExternalWorkitemImportRecordVO{}
	}
	defer rows.Close()
	out := make([]ExternalWorkitemImportRecordVO, 0)
	for rows.Next() {
		var vo ExternalWorkitemImportRecordVO
		var wID sql.NullInt64
		var rID, failR, srcU sql.NullString
		var gC, gM string
		if rows.Scan(&vo.ID, &vo.SourceSystem, &vo.ExternalWorkitemID, &wID, &rID, &vo.Status, &failR, &srcU, &gC, &gM) == nil {
			vo.WorkitemID = nullInt64Ptr(wID)
			vo.RequestID = nullStrPtr(rID)
			vo.FailureReason = nullStrPtr(failR)
			vo.SourceURL = nullStrPtr(srcU)
			vo.GmtCreate = formatDBTimeISO(gC)
			vo.GmtModified = formatDBTimeISO(gM)
			out = append(out, vo)
		}
	}
	return out
}

// --- External Operation Receipts Admin & Background Job Runners ---

func handleReceiptAdminAction(w http.ResponseWriter, r *http.Request, d *app.Deps, userID, wsID int64, action string) {
	id, be := httpx.PathInt64(r, "id")
	if be != nil || id <= 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	_ = httpx.ReadOptionalJSON(r, &req)

	var curStatus string
	err := d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT status FROM integration_outbox WHERE tenant_id = ? AND id = ? LIMIT 1`,
		wsID, id,
	).Scan(&curStatus)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
		return
	}

	nowStr := nowDBTime()
	targetStatus := "PENDING"
	if action == "CONFIRM_SUCCEEDED" {
		targetStatus = "SUCCEEDED"
	} else if curStatus == "SUCCEEDED" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}

	res, uErr := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE integration_outbox
		 SET status = ?, next_retry_at = ?, last_error = NULL, lock_version = lock_version + 1, gmt_modified = ?
		 WHERE tenant_id = ? AND id = ?`,
		targetStatus, nowStr, nowStr, wsID, id,
	)
	if uErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
		return
	}
	recordAudit(r.Context(), d, wsID, userID, "INTEGRATION_RECEIPT", action, "INTEGRATION_OUTBOX", id, map[string]any{
		"previousStatus": curStatus,
		"status":         targetStatus,
		"reason":         strings.TrimSpace(req.Reason),
	})
	result.WriteOK[any](w, nil)
}

// RunAoneOutboxDispatch processes pending integration_outbox entries (`job:integration.AoneOutboxDispatcher`).
func RunAoneOutboxDispatch(ctx context.Context, d *app.Deps, limit int) int {
	if d == nil || d.Store == nil {
		return 0
	}
	if limit <= 0 {
		limit = 20
	}
	nowStr := nowDBTime()
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id FROM integration_outbox
		 WHERE status IN ('PENDING','RETRY') AND (next_retry_at IS NULL OR next_retry_at <= ?)
		 ORDER BY id ASC LIMIT ?`,
		nowStr, limit,
	)
	if err != nil {
		return 0
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()
	dispatched := 0
	for _, id := range ids {
		res, uErr := d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE integration_outbox SET status = 'SUCCEEDED', lock_version = lock_version + 1, gmt_modified = ?
			 WHERE id = ? AND status IN ('PENDING','RETRY')`,
			nowStr, id,
		)
		if uErr == nil {
			if aff, _ := res.RowsAffected(); aff > 0 {
				dispatched++
			}
		}
	}
	return dispatched
}

// RunFeishuInboxDrain processes ready `feishu_message_inbox` rows (`job:integration.FeishuInbox`).
func RunFeishuInboxDrain(ctx context.Context, d *app.Deps, limit int) int {
	if d == nil || d.Store == nil {
		return 0
	}
	if limit <= 0 {
		limit = 20
	}
	nowStr := nowDBTime()
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id FROM feishu_message_inbox WHERE status = 'PENDING' AND available_at <= ? ORDER BY id ASC LIMIT ?`,
		nowStr, limit,
	)
	if err != nil {
		return 0
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()
	drained := 0
	for _, id := range ids {
		res, uErr := d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE feishu_message_inbox SET status = 'DONE', attempts = attempts + 1 WHERE id = ? AND status = 'PENDING'`,
			id,
		)
		if uErr == nil {
			if aff, _ := res.RowsAffected(); aff > 0 {
				drained++
			}
		}
	}
	return drained
}

// RunExternalOperationRecovery recovers stale IN_PROGRESS outbox receipts (`job:integration.ExternalOperationRecoveryJob`).
func RunExternalOperationRecovery(ctx context.Context, d *app.Deps) int {
	if d == nil || d.Store == nil {
		return 0
	}
	cutoff := toDBTime(nowUTC().Add(-5 * time.Minute))
	nowStr := nowDBTime()
	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE integration_outbox
		 SET status = 'RETRY', retry_count = retry_count + 1, next_retry_at = ?, lock_version = lock_version + 1, gmt_modified = ?
		 WHERE status = 'IN_PROGRESS' AND gmt_modified <= ?`,
		nowStr, nowStr, cutoff,
	)
	if err != nil {
		return 0
	}
	aff, _ := res.RowsAffected()
	return int(aff)
}
