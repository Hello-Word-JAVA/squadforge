package phase7

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/crypto"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/i18n"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const (
	ImNotificationStreamKey    = "autowonder:im-notification"
	ImNotificationDLQStreamKey = "autowonder:im-notification:dlq"
	ImNotificationDeliveredPfx = "autowonder:im-notification:delivered:"
	ImStreamMaxLength          = 10000
	ImDefaultMaxAttempts       = 5
)

type NotificationLink struct {
	Label string `json:"label,omitempty"`
	URL   string `json:"url"`
	Kind  string `json:"kind,omitempty"`
}

type NotificationVO struct {
	ID           int64              `json:"id"`
	Type         string             `json:"type"`
	Title        string             `json:"title"`
	Content      *string            `json:"content"`
	Link         *string            `json:"link"`
	RefType      *string            `json:"refType"`
	RefID        *int64             `json:"refId"`
	Status       string             `json:"status"`
	GmtCreate    string             `json:"gmtCreate"`
	RelatedLinks []NotificationLink `json:"relatedLinks,omitempty"`
}

type NotificationPageVO struct {
	Items []NotificationVO `json:"items"`
	Total int64            `json:"total"`
}

type NotifyPrefVO struct {
	Type     string `json:"type"`
	InApp    bool   `json:"inApp"`
	Dingtalk bool   `json:"dingtalk"`
	Feishu   bool   `json:"feishu"`
}

type PlatformImChannelConfigVO struct {
	Provider         string  `json:"provider"`
	Purpose          string  `json:"purpose"`
	RouteVersion     int64   `json:"routeVersion"`
	Version          int     `json:"version"`
	Enabled          bool    `json:"enabled"`
	Selected         bool    `json:"selected"`
	AppKey           *string `json:"appKey"`
	RobotCode        *string `json:"robotCode"`
	BaseURL          *string `json:"baseUrl"`
	SecretConfigured bool    `json:"secretConfigured"`
	Ready            bool    `json:"ready"`
}

type PlatformImSelectionVO struct {
	Provider    string  `json:"provider"`
	Generation  int64   `json:"generation"`
	ActivatedAt *string `json:"activatedAt"`
}

type GroupChatConfigVO struct {
	Provider                    string  `json:"provider"`
	Configured                  bool    `json:"configured"`
	Ready                       bool    `json:"ready"`
	DesiredEnabled              bool    `json:"desiredEnabled"`
	Selected                    bool    `json:"selected"`
	AppKey                      *string `json:"appKey"`
	RobotCode                   *string `json:"robotCode"`
	BaseURL                     *string `json:"baseUrl"`
	SecretConfigured            bool    `json:"secretConfigured"`
	VerificationTokenConfigured bool    `json:"verificationTokenConfigured"`
	EncryptKeyConfigured        bool    `json:"encryptKeyConfigured"`
	Version                     int     `json:"version"`
	RouteVersion                int64   `json:"routeVersion"`
	SelectionGeneration         int64   `json:"selectionGeneration"`
	Status                      string  `json:"status"`
	DrainingCount               int64   `json:"drainingCount"`
	FailedCount                 int64   `json:"failedCount"`
	UnknownCount                int64   `json:"unknownCount"`
}

type GroupChatPublicConfigVO struct {
	Provider            string  `json:"provider"`
	Configured          bool    `json:"configured"`
	Ready               bool    `json:"ready"`
	DesiredEnabled      bool    `json:"desiredEnabled"`
	AppKey              *string `json:"appKey"`
	RobotCode           *string `json:"robotCode"`
	SelectionGeneration int64   `json:"selectionGeneration"`
	Status              string  `json:"status"`
	DrainingCount       int64   `json:"drainingCount"`
	FailedCount         int64   `json:"failedCount"`
	UnknownCount        int64   `json:"unknownCount"`
}

type UserImIdentityVO struct {
	Provider       string  `json:"provider"`
	ExternalUserID *string `json:"externalUserId"`
	Configured     bool    `json:"configured"`
	PlatformReady  bool    `json:"platformReady"`
	TestAvailable  bool    `json:"testAvailable"`
}

// ImNotificationTask matches upstream Java `com.aliyun.autowonder.im.notification.ImNotificationTask` wire JSON.
type ImNotificationTask struct {
	NotificationKey     string             `json:"notificationKey"`
	WorkitemEventID     int64              `json:"workitemEventId"`
	TenantID            int64              `json:"tenantId"`
	WorkitemID          int64              `json:"workitemId"`
	RecipientUserID     int64              `json:"recipientUserId"`
	ActorType           string             `json:"actorType"`
	ActorRef            int64              `json:"actorRef"`
	ActorDisplayName    string             `json:"actorDisplayName,omitempty"`
	RequestID           string             `json:"requestId,omitempty"`
	WorkitemTitle       string             `json:"workitemTitle,omitempty"`
	NotificationType    string             `json:"notificationType"`
	CommentContentMd    string             `json:"commentContentMd,omitempty"`
	SourceType          string             `json:"sourceType,omitempty"`
	RecipientLocale     string             `json:"recipientLocale,omitempty"`
	ActorNameKind       string             `json:"actorNameKind,omitempty"`
	WorkitemTitleKind   string             `json:"workitemTitleKind,omitempty"`
	RelatedLinks        []NotificationLink `json:"relatedLinks,omitempty"`
	NotificationID      *int64             `json:"notificationId,omitempty"`
	NotificationTitle   string             `json:"notificationTitle,omitempty"`
	NotificationContent string             `json:"notificationContent,omitempty"`
	NotificationLinkURL string             `json:"notificationLink,omitempty"`
	SystemNotification  *bool              `json:"systemNotification,omitempty"`
}

func (t ImNotificationTask) Provider() string {
	parts := strings.Split(t.NotificationKey, ":")
	if len(parts) >= 3 && strings.EqualFold(parts[len(parts)-2], "FEISHU") {
		return "FEISHU"
	}
	return "DINGTALK"
}

func (t ImNotificationTask) DeliveryLocale() i18n.Locale {
	return snapshotToLocale(t.RecipientLocale)
}

type groupChatSecretEnvelope struct {
	AppSecret         string `json:"appSecret,omitempty"`
	VerificationToken string `json:"verificationToken,omitempty"`
	EncryptKey        string `json:"encryptKey,omitempty"`
}

// --- Route Registration: Notification (8 routes) & IM (12 routes) ---

func registerNotificationRoutes(reg *registry.Registry, d *app.Deps) {
	handleRoute(reg, "notification.NotificationController.list:GET:/api/notifications", http.MethodGet, "/api/notifications", func(w http.ResponseWriter, r *http.Request) {
		p, be := requireSignedIn(r, d)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		status := strings.TrimSpace(r.URL.Query().Get("status"))
		page := httpx.QueryInt(r, "page", 1)
		if page < 1 {
			page = 1
		}
		size := httpx.QueryInt(r, "size", 20)
		if size < 1 {
			size = 1
		}
		if size > 100 {
			size = 100
		}
		offset := (page - 1) * size

		where, args := buildNotificationRecipientWhere(p.CurrentWorkspaceID, p.UserID, status)
		var total int64
		_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT COUNT(1) FROM notification `+where, args...).Scan(&total)

		qArgs := append([]any{}, args...)
		qArgs = append(qArgs, size, offset)
		rows, err := d.Store.Conn(r.Context()).QueryContext(
			r.Context(),
			`SELECT id, type, title, content, link, ref_type, ref_id, status, related_links_json, gmt_create
			 FROM notification `+where+` ORDER BY id DESC LIMIT ? OFFSET ?`,
			qArgs...,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		defer rows.Close()
		items := make([]NotificationVO, 0)
		for rows.Next() {
			if vo, sErr := scanNotificationVO(rows); sErr == nil {
				items = append(items, vo)
			}
		}
		result.WriteOK(w, NotificationPageVO{Items: items, Total: total})
	})

	handleRoute(reg, "notification.NotificationController.detail:GET:/api/notifications/{id}", http.MethodGet, "/api/notifications/{id}", func(w http.ResponseWriter, r *http.Request) {
		p, be := requireSignedIn(r, d)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil || id <= 0 {
			result.WriteError(w, r, result.NewKeyedError(result.ErrNotFound.Code, result.ErrNotificationNotFound.MessageKey, nil, result.ErrNotificationNotFound.DefaultZh, http.StatusOK, nil))
			return
		}
		where, args := buildNotificationRecipientWhere(p.CurrentWorkspaceID, p.UserID, "")
		args = append(args, id)
		row := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT id, type, title, content, link, ref_type, ref_id, status, related_links_json, gmt_create
			 FROM notification `+where+` AND id = ? LIMIT 1`,
			args...,
		)
		vo, err := scanNotificationVO(row)
		if err != nil {
			result.WriteError(w, r, result.NewKeyedError(result.ErrNotFound.Code, result.ErrNotificationNotFound.MessageKey, nil, result.ErrNotificationNotFound.DefaultZh, http.StatusOK, nil))
			return
		}
		result.WriteOK(w, vo)
	})

	handleRoute(reg, "notification.NotificationController.unreadCount:GET:/api/notifications/unread-count", http.MethodGet, "/api/notifications/unread-count", func(w http.ResponseWriter, r *http.Request) {
		p, be := requireSignedIn(r, d)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		where, args := buildNotificationRecipientWhere(p.CurrentWorkspaceID, p.UserID, "UNREAD")
		var count int
		_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT COUNT(1) FROM notification `+where, args...).Scan(&count)
		result.WriteOK(w, count)
	})

	handleRoute(reg, "notification.NotificationController.markRead:POST:/api/notifications/{id}/read", http.MethodPost, "/api/notifications/{id}/read", func(w http.ResponseWriter, r *http.Request) {
		p, be := requireSignedIn(r, d)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		where, args := buildNotificationRecipientWhere(p.CurrentWorkspaceID, p.UserID, "")
		uArgs := []any{nowDBTime()}
		uArgs = append(uArgs, args...)
		uArgs = append(uArgs, id)
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE notification SET status = 'READ', gmt_modified = ? `+where+` AND id = ?`,
			uArgs...,
		)
		result.WriteOK[any](w, nil)
	})

	handleRoute(reg, "notification.NotificationController.markAllRead:POST:/api/notifications/read-all", http.MethodPost, "/api/notifications/read-all", func(w http.ResponseWriter, r *http.Request) {
		p, be := requireSignedIn(r, d)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		where, args := buildNotificationRecipientWhere(p.CurrentWorkspaceID, p.UserID, "UNREAD")
		uArgs := []any{nowDBTime()}
		uArgs = append(uArgs, args...)
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE notification SET status = 'READ', gmt_modified = ? `+where,
			uArgs...,
		)
		result.WriteOK[any](w, nil)
	})

	handleRoute(reg, "notification.NotificationController.delete:DELETE:/api/notifications/{id}", http.MethodDelete, "/api/notifications/{id}", func(w http.ResponseWriter, r *http.Request) {
		p, be := requireSignedIn(r, d)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		where, args := buildNotificationRecipientWhere(p.CurrentWorkspaceID, p.UserID, "")
		args = append(args, id)
		_, _ = d.Store.Conn(r.Context()).ExecContext(r.Context(), `DELETE FROM notification `+where+` AND id = ?`, args...)
		result.WriteOK[any](w, nil)
	})

	handleRoute(reg, "notification.NotificationController.listPrefs:GET:/api/notifications/prefs", http.MethodGet, "/api/notifications/prefs", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_ONLY", "查看通知偏好")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		selected := selectedImProvider(r.Context(), d)
		rows, err := d.Store.Conn(r.Context()).QueryContext(
			r.Context(),
			`SELECT type, in_app, dingtalk, feishu FROM notify_pref WHERE tenant_id = ? AND user_id = ? ORDER BY id ASC`,
			wsID, p.UserID,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		defer rows.Close()
		out := make([]NotifyPrefVO, 0)
		for rows.Next() {
			var tp string
			var inApp, dt, fs int
			if rows.Scan(&tp, &inApp, &dt, &fs) == nil {
				out = append(out, NotifyPrefVO{
					Type:     tp,
					InApp:    inApp == 1,
					Dingtalk: selected == "DINGTALK" && dt == 1,
					Feishu:   selected == "FEISHU" && fs == 1,
				})
			}
		}
		result.WriteOK(w, out)
	})

	handleRoute(reg, "notification.NotificationController.updatePrefs:PUT:/api/notifications/prefs", http.MethodPut, "/api/notifications/prefs", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_ONLY", "更新通知偏好")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			Items []NotifyPrefVO `json:"items"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		if len(req.Items) == 0 {
			result.WriteOK[any](w, nil)
			return
		}
		for _, item := range req.Items {
			if item.Dingtalk {
				if be := requireImProviderSelected(r.Context(), d, "DINGTALK"); be != nil {
					result.WriteError(w, r, be)
					return
				}
			}
			if item.Feishu {
				if be := requireImProviderSelected(r.Context(), d, "FEISHU"); be != nil {
					result.WriteError(w, r, be)
					return
				}
			}
		}
		nowStr := nowDBTime()
		for _, item := range req.Items {
			tp := strings.TrimSpace(item.Type)
			if tp == "" {
				continue
			}
			inApp, dt, fs := boolToInt(item.InApp), boolToInt(item.Dingtalk), boolToInt(item.Feishu)
			var existingID int64
			err := d.Store.Conn(r.Context()).QueryRowContext(
				r.Context(),
				`SELECT id FROM notify_pref WHERE tenant_id = ? AND user_id = ? AND type = ? LIMIT 1`,
				wsID, p.UserID, tp,
			).Scan(&existingID)
			if err == nil && existingID > 0 {
				_, _ = d.Store.Conn(r.Context()).ExecContext(
					r.Context(),
					`UPDATE notify_pref SET in_app = ?, dingtalk = ?, feishu = ?, gmt_modified = ? WHERE id = ?`,
					inApp, dt, fs, nowStr, existingID,
				)
			} else {
				_, _ = d.Store.Conn(r.Context()).ExecContext(
					r.Context(),
					`INSERT INTO notify_pref (tenant_id, user_id, type, in_app, dingtalk, feishu, gmt_create, gmt_modified)
					 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
					wsID, p.UserID, tp, inApp, dt, fs, nowStr, nowStr,
				)
			}
		}
		result.WriteOK[any](w, nil)
	})
}

func registerImRoutes(reg *registry.Registry, d *app.Deps) {
	// PlatformImChannelConfigController (7 routes)
	handleRoute(reg, "im.PlatformImChannelConfigController.list:GET:/api/platform/im-channels", http.MethodGet, "/api/platform/im-channels", func(w http.ResponseWriter, r *http.Request) {
		if _, be := requireSignedIn(r, d); be != nil {
			result.WriteError(w, r, be)
			return
		}
		selected := selectedImProvider(r.Context(), d)
		out := make([]PlatformImChannelConfigVO, 0, 2)
		for _, prov := range []string{"DINGTALK", "FEISHU"} {
			vo := loadPlatformImNotifyConfigVO(r.Context(), d, prov, selected)
			out = append(out, vo)
		}
		result.WriteOK(w, out)
	})

	handleRoute(reg, "im.PlatformImChannelConfigController.updateFeishu:PUT:/api/platform/im-channels/feishu", http.MethodPut, "/api/platform/im-channels/feishu", func(w http.ResponseWriter, r *http.Request) {
		p, be := requireSystemAdmin(r, d)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleUpdateImNotifyChannel(w, r, d, p.UserID, "FEISHU")
	})

	handleRoute(reg, "im.PlatformImChannelConfigController.updateDingTalk:PUT:/api/platform/im-channels/dingtalk", http.MethodPut, "/api/platform/im-channels/dingtalk", func(w http.ResponseWriter, r *http.Request) {
		p, be := requireSystemAdmin(r, d)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleUpdateImNotifyChannel(w, r, d, p.UserID, "DINGTALK")
	})

	handleRoute(reg, "im.PlatformImChannelConfigController.selection:GET:/api/platform/im-channels/selection", http.MethodGet, "/api/platform/im-channels/selection", func(w http.ResponseWriter, r *http.Request) {
		if _, be := requireSignedIn(r, d); be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, loadImSelectionVO(r.Context(), d))
	})

	handleRoute(reg, "im.PlatformImChannelConfigController.selectProvider:PUT:/api/platform/im-channels/selection", http.MethodPut, "/api/platform/im-channels/selection", func(w http.ResponseWriter, r *http.Request) {
		p, be := requireSystemAdmin(r, d)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			Provider           string `json:"provider"`
			ExpectedGeneration *int64 `json:"expectedGeneration"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		prov, be := normalizeImProvider(req.Provider)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		cur := loadImSelectionVO(r.Context(), d)
		if req.ExpectedGeneration != nil && *req.ExpectedGeneration != cur.Generation {
			result.WriteError(w, r, result.NewKeyedError(result.ErrConflict.Code, "im.selection_generation_conflict", nil, "IM 渠道选择已被修改，请刷新后重试", http.StatusConflict, nil))
			return
		}
		upsertImSelection(r.Context(), d, prov, cur.Provider != prov, p.UserID)
		result.WriteOK(w, loadImSelectionVO(r.Context(), d))
	})

	handleRoute(reg, "im.PlatformImChannelConfigController.groupChat:GET:/api/platform/im-channels/{provider}/group-chat", http.MethodGet, "/api/platform/im-channels/{provider}/group-chat", func(w http.ResponseWriter, r *http.Request) {
		if _, be := requireSystemAdmin(r, d); be != nil {
			result.WriteError(w, r, be)
			return
		}
		prov, be := normalizeImProvider(registry.PathParam(r, "provider"))
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, loadGroupChatConfigVO(r.Context(), d, prov))
	})

	handleRoute(reg, "im.PlatformImChannelConfigController.updateGroupChat:PUT:/api/platform/im-channels/{provider}/group-chat", http.MethodPut, "/api/platform/im-channels/{provider}/group-chat", func(w http.ResponseWriter, r *http.Request) {
		p, be := requireSystemAdmin(r, d)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		prov, be := normalizeImProvider(registry.PathParam(r, "provider"))
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleUpdateGroupChatChannel(w, r, d, p.UserID, prov)
	})

	// UserImIdentityController (5 routes)
	handleRoute(reg, "im.UserImIdentityController.list:GET:/api/users/me/im-identities", http.MethodGet, "/api/users/me/im-identities", func(w http.ResponseWriter, r *http.Request) {
		p, be := requireSignedIn(r, d)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		prov := selectedImProvider(r.Context(), d)
		vo := loadUserImIdentityVO(r.Context(), d, p.UserID, prov)
		result.WriteOK(w, []UserImIdentityVO{vo})
	})

	handleRoute(reg, "im.UserImIdentityController.updateFeishu:PUT:/api/users/me/im-identities/feishu", http.MethodPut, "/api/users/me/im-identities/feishu", func(w http.ResponseWriter, r *http.Request) {
		p, be := requireSignedIn(r, d)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleUpdateUserImIdentity(w, r, d, p.UserID, "FEISHU")
	})

	handleRoute(reg, "im.UserImIdentityController.testFeishu:POST:/api/users/me/im-identities/feishu/test", http.MethodPost, "/api/users/me/im-identities/feishu/test", func(w http.ResponseWriter, r *http.Request) {
		p, be := requireSignedIn(r, d)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleTestUserImIdentity(w, r, d, p.UserID, "FEISHU")
	})

	handleRoute(reg, "im.UserImIdentityController.updateDingTalk:PUT:/api/users/me/im-identities/dingtalk", http.MethodPut, "/api/users/me/im-identities/dingtalk", func(w http.ResponseWriter, r *http.Request) {
		p, be := requireSignedIn(r, d)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleUpdateUserImIdentity(w, r, d, p.UserID, "DINGTALK")
	})

	handleRoute(reg, "im.UserImIdentityController.testDingTalk:POST:/api/users/me/im-identities/dingtalk/test", http.MethodPost, "/api/users/me/im-identities/dingtalk/test", func(w http.ResponseWriter, r *http.Request) {
		p, be := requireSignedIn(r, d)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleTestUserImIdentity(w, r, d, p.UserID, "DINGTALK")
	})
}

// --- Bilingual Notification & IM Snapshot / DLQ Engine ---

type CreateNotificationInput struct {
	TenantID     int64
	Scope        string
	RecipientID  int64
	Type         string
	TitleKey     string
	TitleArgs    []any
	TitleRaw     string
	ContentKey   string
	ContentArgs  []any
	ContentRaw   string
	Link         string
	RefType      string
	RefID        *int64
	RelatedLinks []NotificationLink
	EnqueueIM    bool
}

// CreateBilingualNotification resolves the recipient's `ui.locale` ONCE, renders the notification copy
// in that explicit locale before DB persistence, and optionally enqueues an IM task carrying the frozen locale snapshot.
func CreateBilingualNotification(ctx context.Context, d *app.Deps, in CreateNotificationInput) (int64, string, error) {
	snapshot := ResolveRecipientLocaleSnapshot(ctx, d, in.RecipientID)
	loc := snapshotToLocale(snapshot)

	title := in.TitleRaw
	if in.TitleKey != "" {
		title = i18n.Render(in.TitleKey, in.TitleArgs, in.TitleRaw, loc)
	}
	content := in.ContentRaw
	if in.ContentKey != "" {
		content = i18n.Render(in.ContentKey, in.ContentArgs, in.ContentRaw, loc)
	}
	scope := strings.ToUpper(strings.TrimSpace(in.Scope))
	if scope == "" {
		if in.TenantID > 0 {
			scope = "WORKSPACE"
		} else {
			scope = "PLATFORM"
		}
	}
	var contentArg, linkArg, refTypeArg, refIDArg, relLinksArg any
	if strings.TrimSpace(content) != "" {
		contentArg = content
	}
	if strings.TrimSpace(in.Link) != "" {
		linkArg = in.Link
	}
	if strings.TrimSpace(in.RefType) != "" {
		refTypeArg = in.RefType
	}
	if in.RefID != nil {
		refIDArg = *in.RefID
	}
	if len(in.RelatedLinks) > 0 {
		relLinksArg = mustJSONString(in.RelatedLinks)
	}
	nowStr := nowDBTime()
	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO notification (tenant_id, scope, recipient_id, type, title, content, link, ref_type, ref_id, status, related_links_json, gmt_create, gmt_modified)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'UNREAD', ?, ?, ?)`,
		in.TenantID, scope, in.RecipientID, in.Type, title, contentArg, linkArg, refTypeArg, refIDArg, relLinksArg, nowStr, nowStr,
	)
	if err != nil {
		return 0, snapshot, err
	}
	notifID, _ := res.LastInsertId()

	if d.BroadcastRealtime != nil {
		d.BroadcastRealtime(in.TenantID, "notification.created", map[string]any{
			"id":          notifID,
			"recipientId": in.RecipientID,
			"type":        in.Type,
			"title":       title,
		})
	}

	if in.EnqueueIM && d.KV != nil {
		prov := selectedImProvider(ctx, d)
		sysTrue := true
		imKey := fmt.Sprintf("system-notification:%d:%s:%d", notifID, prov, in.RecipientID)
		_, _, _ = EnqueueImNotification(ctx, d, ImNotificationTask{
			NotificationKey:     imKey,
			TenantID:            in.TenantID,
			RecipientUserID:     in.RecipientID,
			ActorType:           "SYSTEM",
			NotificationType:    in.Type,
			RecipientLocale:     snapshot,
			RelatedLinks:        in.RelatedLinks,
			NotificationID:      &notifID,
			NotificationTitle:   title,
			NotificationContent: content,
			NotificationLinkURL: in.Link,
			SystemNotification:  &sysTrue,
		})
	}
	return notifID, snapshot, nil
}

// EnqueueImNotification resolves recipient's `ui.locale` ONCE when `RecipientLocale` is empty,
// normalizes unsupported locale tags to `zh-CN`, and appends the immutable task JSON to `autowonder:im-notification`.
func EnqueueImNotification(ctx context.Context, d *app.Deps, task ImNotificationTask) (string, ImNotificationTask, error) {
	if strings.TrimSpace(task.NotificationType) == "" {
		task.NotificationType = "WORKITEM_ASSIGNED"
	}
	if strings.TrimSpace(task.RecipientLocale) == "" {
		task.RecipientLocale = ResolveRecipientLocaleSnapshot(ctx, d, task.RecipientUserID)
	} else if !i18n.IsSupportedSnapshot(task.RecipientLocale) {
		task.RecipientLocale = string(i18n.LocaleZhCN)
	} else {
		task.RecipientLocale = string(i18n.NormalizeLocale(task.RecipientLocale))
	}
	raw, err := json.Marshal(task)
	if err != nil {
		return "", task, err
	}
	if d == nil || d.KV == nil {
		return "", task, fmt.Errorf("kv store is not initialized")
	}
	msgID := d.KV.XAdd(ImNotificationStreamKey, ImStreamMaxLength, map[string]string{
		"payload": string(raw),
	})
	return msgID, task, nil
}

// RenderImNotificationTask renders title and markdown body strictly using the persisted `task.RecipientLocale` snapshot
// without EVER querying `user_setting` again.
func RenderImNotificationTask(task ImNotificationTask) (title, markdown string) {
	loc := task.DeliveryLocale()
	if task.SystemNotification != nil && *task.SystemNotification && strings.TrimSpace(task.NotificationTitle) != "" {
		title = task.NotificationTitle
		markdown = "## " + title
		if strings.TrimSpace(task.NotificationContent) != "" {
			markdown += "\n\n" + task.NotificationContent
		}
		return title, markdown
	}
	switch task.NotificationType {
	case "WORKITEM_APPROVAL_REQUIRED", "WORKITEM_INPUT_REQUIRED":
		title = task.WorkitemTitle
	case "COMMENT_MENTION":
		title = i18n.Render("im.push.comment", nil, "工单评论提醒", loc)
	case "WORKSPACE_ACCESS_REQUEST":
		title = i18n.Render("im.push.access_request", nil, "权限申请通知", loc)
	case "WORKSPACE_ACCESS_REVIEWED":
		title = i18n.Render("im.push.access_review", nil, "权限申请审批结果", loc)
	default:
		title = i18n.Render("im.push.assigned", nil, "工单指派通知", loc)
	}
	markdown = "## " + title
	if strings.TrimSpace(task.WorkitemTitle) != "" {
		markdown += "\n\n" + task.WorkitemTitle
	}
	if strings.TrimSpace(task.CommentContentMd) != "" {
		markdown += "\n\n" + task.CommentContentMd
	}
	return title, markdown
}

// SendImEnvelopeToDLQ writes a dropped IM notification envelope to `autowonder:im-notification:dlq` (maxLen 10000),
// preserving the original persisted `payload` (and its `recipientLocale` snapshot) untouched.
func SendImEnvelopeToDLQ(d *app.Deps, messageID, rawPayload string, deliveryCount int, reason string) string {
	if d == nil || d.KV == nil {
		return ""
	}
	r := strings.TrimSpace(reason)
	if r == "" {
		r = "unknown"
	}
	return d.KV.XAdd(ImNotificationDLQStreamKey, ImStreamMaxLength, map[string]string{
		"messageId":     messageID,
		"dropReason":    r,
		"deliveryCount": strconv.Itoa(deliveryCount),
		"droppedAt":     strconv.FormatInt(time.Now().UnixMilli(), 10),
		"payload":       rawPayload,
	})
}

// ProcessImNotificationAttempt processes or retries a queued IM notification entry using ONLY its persisted locale snapshot.
// When `deliveryCount > maxAttempts` or the payload is malformed, it records the untouched payload into `autowonder:im-notification:dlq`.
func ProcessImNotificationAttempt(ctx context.Context, d *app.Deps, messageID, rawPayload string, deliveryCount, maxAttempts int) (delivered bool, renderedTitle, renderedMarkdown, dlqEntryID string, err error) {
	if maxAttempts <= 0 {
		maxAttempts = ImDefaultMaxAttempts
	}
	if deliveryCount <= 0 {
		deliveryCount = 1
	}
	if strings.TrimSpace(rawPayload) == "" {
		dlqID := SendImEnvelopeToDLQ(d, messageID, rawPayload, deliveryCount, "malformed payload: missing payload")
		return false, "", "", dlqID, fmt.Errorf("missing payload")
	}
	var task ImNotificationTask
	if uErr := json.Unmarshal([]byte(rawPayload), &task); uErr != nil {
		dlqID := SendImEnvelopeToDLQ(d, messageID, rawPayload, deliveryCount, "malformed payload: invalid json")
		return false, "", "", dlqID, uErr
	}
	if deliveryCount > maxAttempts {
		reason := fmt.Sprintf("exceeded max attempts: deliveryCount=%d maxAttempts=%d", deliveryCount, maxAttempts)
		dlqID := SendImEnvelopeToDLQ(d, messageID, rawPayload, deliveryCount, reason)
		return false, "", "", dlqID, fmt.Errorf("%s", reason)
	}
	if d.KV != nil && task.NotificationKey != "" {
		if _, already := d.KV.Get(ImNotificationDeliveredPfx + task.NotificationKey); already {
			title, md := RenderImNotificationTask(task)
			return true, title, md, "", nil
		}
	}

	renderedTitle, renderedMarkdown = RenderImNotificationTask(task)
	prov := task.Provider()

	extUID := lookupUserImExternalID(ctx, d, task.RecipientUserID, prov)
	if extUID == "" {
		return false, renderedTitle, renderedMarkdown, "", fmt.Errorf("identity-missing")
	}
	if !isImNotifyReady(ctx, d, prov) {
		return false, renderedTitle, renderedMarkdown, "", fmt.Errorf("channel-not-ready")
	}

	if err := deliverImNotificationOutbound(ctx, d, prov, extUID, renderedTitle, renderedMarkdown); err != nil {
		return false, renderedTitle, renderedMarkdown, "", err
	}

	if d.KV != nil && task.NotificationKey != "" {
		d.KV.Set(ImNotificationDeliveredPfx+task.NotificationKey, "1", 24*time.Hour)
	}
	return true, renderedTitle, renderedMarkdown, "", nil
}

type imNotifyChannelCredentials struct {
	Provider  string
	Enabled   bool
	AppKey    string
	AppSecret string
	RobotCode string
	BaseURL   string
}

func loadDecryptedImNotifyCredentials(ctx context.Context, d *app.Deps, provider string) (imNotifyChannelCredentials, error) {
	var out imNotifyChannelCredentials
	out.Provider = strings.ToUpper(strings.TrimSpace(provider))
	if d == nil || d.Store == nil {
		return out, fmt.Errorf("im-sender-unconfigured: database unavailable")
	}
	var enabled int
	var appKey, credRef, robotCode, baseURL sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT enabled, app_key, credential_ref, robot_code, base_url
		 FROM platform_im_channel_config
		 WHERE provider = ? AND purpose = 'NOTIFY' AND is_deleted = 0 LIMIT 1`,
		out.Provider,
	).Scan(&enabled, &appKey, &credRef, &robotCode, &baseURL)
	if err != nil {
		return out, fmt.Errorf("im-sender-unconfigured: channel %s not configured", out.Provider)
	}
	out.Enabled = enabled == 1
	out.AppKey = strings.TrimSpace(appKey.String)
	out.RobotCode = strings.TrimSpace(robotCode.String)
	out.BaseURL = strings.TrimRight(strings.TrimSpace(baseURL.String), "/")

	rawCred := strings.TrimSpace(credRef.String)
	if rawCred == "" {
		return out, fmt.Errorf("im-sender-unconfigured: channel %s appSecret missing", out.Provider)
	}
	if strings.HasPrefix(rawCred, crypto.EnvelopePrefix) {
		if d.Crypto == nil {
			return out, fmt.Errorf("im-sender-unconfigured: secret crypto unavailable")
		}
		dec, dErr := d.Crypto.Decrypt(rawCred)
		if dErr != nil {
			return out, fmt.Errorf("im-sender-unconfigured: decrypt appSecret failed: %w", dErr)
		}
		out.AppSecret = strings.TrimSpace(dec)
	} else {
		out.AppSecret = rawCred
	}
	if !out.Enabled || out.AppKey == "" || out.AppSecret == "" {
		return out, fmt.Errorf("im-sender-unconfigured: channel %s disabled or incomplete", out.Provider)
	}
	if out.Provider == "DINGTALK" && out.RobotCode == "" {
		return out, fmt.Errorf("im-sender-unconfigured: dingtalk robotCode missing")
	}
	return out, nil
}

var imOutboundHTTPClient = &http.Client{Timeout: 8 * time.Second}

func doImJSONPost(ctx context.Context, endpoint string, headers map[string]string, payload any) (int, map[string]any, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := imOutboundHTTPClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	var parsed map[string]any
	if jErr := json.Unmarshal(rawResp, &parsed); jErr != nil {
		return resp.StatusCode, nil, fmt.Errorf("provider returned invalid JSON receipt (HTTP %d)", resp.StatusCode)
	}
	return resp.StatusCode, parsed, nil
}

// deliverImNotificationOutbound performs real provider delivery (or invokes an installed test hook)
// and verifies the provider's delivery receipt (`processQueryKey` for DingTalk, `data.message_id` for Feishu).
// It NEVER returns nil unless either an explicit test hook succeeded or the real provider endpoint returned a valid receipt.
func deliverImNotificationOutbound(ctx context.Context, d *app.Deps, provider, externalUserID, title, markdown string) error {
	if hook := getImDeliveryHook(); hook != nil {
		return hook(provider, externalUserID, title, markdown)
	}
	creds, err := loadDecryptedImNotifyCredentials(ctx, d, provider)
	if err != nil {
		return err
	}
	switch creds.Provider {
	case "DINGTALK":
		base := creds.BaseURL
		if base == "" {
			base = "https://api.dingtalk.com"
		}
		tokCode, tokResp, tokErr := doImJSONPost(ctx, base+"/v1.0/oauth2/accessToken", nil, map[string]any{
			"appKey":    creds.AppKey,
			"appSecret": creds.AppSecret,
		})
		if tokErr != nil {
			return fmt.Errorf("dingtalk oauth2 token request failed: %w", tokErr)
		}
		accessToken, _ := tokResp["accessToken"].(string)
		if tokCode < 200 || tokCode >= 300 || strings.TrimSpace(accessToken) == "" {
			return fmt.Errorf("dingtalk oauth2 rejected credentials (HTTP %d, code=%v)", tokCode, tokResp["code"])
		}
		msgParamBytes, _ := json.Marshal(map[string]string{
			"title": title,
			"text":  markdown,
		})
		sendCode, sendResp, sendErr := doImJSONPost(
			ctx,
			base+"/v1.0/robot/oToMessages/batchSend",
			map[string]string{"x-acs-dingtalk-access-token": strings.TrimSpace(accessToken)},
			map[string]any{
				"robotCode": creds.RobotCode,
				"userIds":   []string{externalUserID},
				"msgKey":    "sampleMarkdown",
				"msgParam":  string(msgParamBytes),
			},
		)
		if sendErr != nil {
			return fmt.Errorf("dingtalk batchSend failed: %w", sendErr)
		}
		queryKey, _ := sendResp["processQueryKey"].(string)
		if sendCode < 200 || sendCode >= 300 || strings.TrimSpace(queryKey) == "" {
			return fmt.Errorf("dingtalk batchSend missing processQueryKey receipt (HTTP %d, code=%v, message=%v)", sendCode, sendResp["code"], sendResp["message"])
		}
		return nil

	case "FEISHU":
		base := creds.BaseURL
		if base == "" {
			base = "https://open.feishu.cn"
		}
		tokCode, tokResp, tokErr := doImJSONPost(ctx, base+"/open-apis/auth/v3/tenant_access_token/internal", nil, map[string]any{
			"app_id":     creds.AppKey,
			"app_secret": creds.AppSecret,
		})
		if tokErr != nil {
			return fmt.Errorf("feishu tenant_access_token request failed: %w", tokErr)
		}
		tCode, hasTCode := tokResp["code"].(float64)
		tenantTok, _ := tokResp["tenant_access_token"].(string)
		if tokCode < 200 || tokCode >= 300 || (hasTCode && int(tCode) != 0) || strings.TrimSpace(tenantTok) == "" {
			return fmt.Errorf("feishu auth rejected credentials (HTTP %d, code=%v, msg=%v)", tokCode, tokResp["code"], tokResp["msg"])
		}
		receiveIDType := "user_id"
		if strings.HasPrefix(externalUserID, "ou_") {
			receiveIDType = "open_id"
		} else if strings.HasPrefix(externalUserID, "on_") {
			receiveIDType = "union_id"
		}
		cardBytes, _ := json.Marshal(map[string]any{
			"config": map[string]any{"wide_screen_mode": true},
			"header": map[string]any{
				"title": map[string]any{"tag": "plain_text", "content": title},
			},
			"elements": []map[string]any{
				{"tag": "markdown", "content": markdown},
			},
		})
		sendURL := base + "/open-apis/im/v1/messages?receive_id_type=" + url.QueryEscape(receiveIDType)
		sendCode, sendResp, sendErr := doImJSONPost(
			ctx,
			sendURL,
			map[string]string{"Authorization": "Bearer " + strings.TrimSpace(tenantTok)},
			map[string]any{
				"receive_id": externalUserID,
				"msg_type":   "interactive",
				"content":    string(cardBytes),
			},
		)
		if sendErr != nil {
			return fmt.Errorf("feishu im message send failed: %w", sendErr)
		}
		sCode, hasSCode := sendResp["code"].(float64)
		var msgID string
		if dataMap, ok := sendResp["data"].(map[string]any); ok {
			msgID, _ = dataMap["message_id"].(string)
		}
		if sendCode < 200 || sendCode >= 300 || !hasSCode || int(sCode) != 0 || strings.TrimSpace(msgID) == "" {
			return fmt.Errorf("feishu im message missing valid message_id receipt (HTTP %d, code=%v, msg=%v)", sendCode, sendResp["code"], sendResp["msg"])
		}
		return nil

	default:
		return fmt.Errorf("im-sender-unsupported-provider: %s", creds.Provider)
	}
}

// RunImNotificationQueueSweep drains queued IM notifications from `ImNotificationStreamKey`,
// tracking per-entry retry counts in KV and moving entries exceeding `ImDefaultMaxAttempts` to DLQ.
func RunImNotificationQueueSweep(ctx context.Context, d *app.Deps) int {
	if d == nil || d.KV == nil {
		return 0
	}
	entries := d.KV.XRange(ImNotificationStreamKey)
	processed := 0
	for _, ent := range entries {
		doneKey := "autowonder:im:stream-done:" + ent.ID
		if _, done := d.KV.Get(doneKey); done {
			continue
		}
		attemptKey := "autowonder:im:stream-attempt:" + ent.ID
		attempt := 1
		if rawAtt, ok := d.KV.Get(attemptKey); ok {
			if n, err := strconv.Atoi(rawAtt); err == nil && n >= 1 {
				attempt = n + 1
			}
		}
		d.KV.Set(attemptKey, strconv.Itoa(attempt), 24*time.Hour)

		payload := ent.Fields["payload"]
		delivered, _, _, dlqID, _ := ProcessImNotificationAttempt(ctx, d, ent.ID, payload, attempt, ImDefaultMaxAttempts)
		if delivered || dlqID != "" {
			d.KV.Set(doneKey, "1", 24*time.Hour)
			processed++
		}
	}
	return processed
}

// --- Internal Notification & IM SQL Helpers ---

func buildNotificationRecipientWhere(wsID, userID int64, status string) (string, []any) {
	var where string
	var args []any
	if wsID > 0 {
		where = `WHERE recipient_id = ? AND ((scope = 'WORKSPACE' AND tenant_id = ?) OR scope = 'PLATFORM')`
		args = []any{userID, wsID}
	} else {
		where = `WHERE recipient_id = ? AND (scope = 'PLATFORM' OR tenant_id = 0)`
		args = []any{userID}
	}
	if status != "" {
		where += ` AND status = ?`
		args = append(args, status)
	}
	return where, args
}

func scanNotificationVO(s rowScanner) (NotificationVO, error) {
	var vo NotificationVO
	var content, link, refType, relJSON sql.NullString
	var refID sql.NullInt64
	var gmtCreate string
	err := s.Scan(&vo.ID, &vo.Type, &vo.Title, &content, &link, &refType, &refID, &vo.Status, &relJSON, &gmtCreate)
	if err != nil {
		return vo, err
	}
	vo.Content = nullStrPtr(content)
	vo.Link = nullStrPtr(link)
	vo.RefType = nullStrPtr(refType)
	vo.RefID = nullInt64Ptr(refID)
	vo.GmtCreate = formatDBTimeISO(gmtCreate)
	if relJSON.Valid && strings.TrimSpace(relJSON.String) != "" {
		var links []NotificationLink
		if json.Unmarshal([]byte(relJSON.String), &links) == nil {
			vo.RelatedLinks = links
		}
	}
	return vo, nil
}

func normalizeImProvider(raw string) (string, *result.BizError) {
	up := strings.ToUpper(strings.TrimSpace(raw))
	if up == "DINGTALK" || up == "FEISHU" {
		return up, nil
	}
	return "", result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
}

func selectedImProvider(ctx context.Context, d *app.Deps) string {
	if d == nil || d.Store == nil {
		return "DINGTALK"
	}
	var prov sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT provider FROM platform_im_selection WHERE id = 1 LIMIT 1`).Scan(&prov)
	if err != nil || !prov.Valid || strings.TrimSpace(prov.String) == "" {
		return "DINGTALK"
	}
	up := strings.ToUpper(strings.TrimSpace(prov.String))
	if up == "FEISHU" {
		return "FEISHU"
	}
	return "DINGTALK"
}

func loadImSelectionVO(ctx context.Context, d *app.Deps) PlatformImSelectionVO {
	var prov sql.NullString
	var gen sql.NullInt64
	var act sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT provider, generation, activated_at FROM platform_im_selection WHERE id = 1 LIMIT 1`,
	).Scan(&prov, &gen, &act)
	if err != nil || !prov.Valid || strings.TrimSpace(prov.String) == "" {
		return PlatformImSelectionVO{Provider: "DINGTALK", Generation: 0}
	}
	return PlatformImSelectionVO{
		Provider:    strings.ToUpper(strings.TrimSpace(prov.String)),
		Generation:  gen.Int64,
		ActivatedAt: nullTimePtr(act),
	}
}

func upsertImSelection(ctx context.Context, d *app.Deps, provider string, switched bool, operatorID int64) {
	nowStr := nowDBTime()
	if switched {
		_, _ = d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE platform_im_channel_config
			 SET enabled = 0, route_version = route_version + 1, modifier_id = ?, gmt_modified = ?, version = version + 1
			 WHERE purpose = 'NOTIFY' AND provider <> ? AND enabled = 1`,
			operatorID, nowStr, provider,
		)
	}
	var count int
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM platform_im_selection WHERE id = 1`).Scan(&count)
	if count == 0 {
		gen := int64(0)
		if switched {
			gen = 1
		}
		_, _ = d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO platform_im_selection (id, provider, generation, activated_at) VALUES (1, ?, ?, ?)`,
			provider, gen, nowStr,
		)
		return
	}
	if switched {
		_, _ = d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE platform_im_selection SET provider = ?, generation = generation + 1, activated_at = ? WHERE id = 1`,
			provider, nowStr,
		)
	} else {
		_, _ = d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE platform_im_selection SET provider = ? WHERE id = 1`,
			provider,
		)
	}
}

func requireImProviderSelected(ctx context.Context, d *app.Deps, provider string) *result.BizError {
	if selectedImProvider(ctx, d) != provider {
		return result.NewKeyedError(result.ErrParamInvalid.Code, "im.channel_selected_required", nil, "请使用平台当前选择的 IM 渠道", http.StatusOK, nil)
	}
	return nil
}

func loadPlatformImNotifyConfigVO(ctx context.Context, d *app.Deps, provider, selected string) PlatformImChannelConfigVO {
	vo := PlatformImChannelConfigVO{
		Provider: provider,
		Purpose:  "NOTIFY",
		Selected: provider == selected,
	}
	var enabled, ver int
	var routeVer int64
	var appKey, credRef, robotCode, baseURL sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT enabled, app_key, credential_ref, robot_code, base_url, route_version, version
		 FROM platform_im_channel_config
		 WHERE provider = ? AND purpose = 'NOTIFY' AND is_deleted = 0 LIMIT 1`,
		provider,
	).Scan(&enabled, &appKey, &credRef, &robotCode, &baseURL, &routeVer, &ver)
	if err != nil {
		return vo
	}
	vo.Enabled = enabled == 1
	vo.RouteVersion = routeVer
	vo.Version = ver
	vo.AppKey = nullStrPtr(appKey)
	vo.RobotCode = nullStrPtr(robotCode)
	vo.BaseURL = nullStrPtr(baseURL)
	vo.SecretConfigured = credRef.Valid && strings.TrimSpace(credRef.String) != ""
	vo.Ready = computeImNotifyReady(provider, vo.Enabled, appKey.String, vo.SecretConfigured, robotCode.String)
	return vo
}

func computeImNotifyReady(provider string, enabled bool, appKey string, secretConfigured bool, robotCode string) bool {
	if !enabled || strings.TrimSpace(appKey) == "" || !secretConfigured {
		return false
	}
	if provider == "DINGTALK" && strings.TrimSpace(robotCode) == "" {
		return false
	}
	return true
}

func isImNotifyReady(ctx context.Context, d *app.Deps, provider string) bool {
	vo := loadPlatformImNotifyConfigVO(ctx, d, provider, selectedImProvider(ctx, d))
	return vo.Ready
}

func handleUpdateImNotifyChannel(w http.ResponseWriter, r *http.Request, d *app.Deps, operatorID int64, provider string) {
	var req struct {
		Enabled   bool   `json:"enabled"`
		AppKey    string `json:"appKey"`
		AppSecret string `json:"appSecret"`
		RobotCode string `json:"robotCode"`
		BaseURL   string `json:"baseUrl"`
	}
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	appKey := strings.TrimSpace(req.AppKey)
	appSecret := strings.TrimSpace(req.AppSecret)
	robotCode := strings.TrimSpace(req.RobotCode)
	baseURL := strings.TrimSpace(req.BaseURL)
	if len(appKey) > 128 || len(appSecret) > 1024 || len(robotCode) > 128 || len(baseURL) > 512 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
		return
	}
	if baseURL != "" && !strings.HasPrefix(strings.ToLower(baseURL), "https://") && !strings.HasPrefix(strings.ToLower(baseURL), "http://127.0.0.1") && !strings.HasPrefix(strings.ToLower(baseURL), "http://localhost") {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
		return
	}

	var existingID int64
	var existingCred sql.NullString
	var existingEnabled int
	var existingRouteVer int64
	err := d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT id, enabled, credential_ref, route_version FROM platform_im_channel_config
		 WHERE provider = ? AND purpose = 'NOTIFY' AND is_deleted = 0 LIMIT 1`,
		provider,
	).Scan(&existingID, &existingEnabled, &existingCred, &existingRouteVer)

	credVal := ""
	if existingCred.Valid {
		credVal = existingCred.String
	}
	if appSecret != "" {
		if d.Crypto == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		enc, cErr := d.Crypto.Encrypt(appSecret)
		if cErr != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		credVal = enc
	}

	secretConfigured := strings.TrimSpace(credVal) != ""
	if req.Enabled && !computeImNotifyReady(provider, true, appKey, secretConfigured, robotCode) {
		result.WriteError(w, r, result.FromErrorDef(result.ErrImChannelNotReady, http.StatusOK))
		return
	}

	nextRouteVer := existingRouteVer
	if err == nil && (boolToInt(req.Enabled) != existingEnabled || appSecret != "") {
		nextRouteVer++
	}
	nowStr := nowDBTime()
	if err == nil && existingID > 0 {
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE platform_im_channel_config
			 SET enabled = ?, app_key = ?, credential_ref = ?, robot_code = ?, base_url = ?,
			     route_version = ?, modifier_id = ?, gmt_modified = ?, version = version + 1
			 WHERE id = ?`,
			boolToInt(req.Enabled), nullableStr(appKey), nullableStr(credVal), nullableStr(robotCode), nullableStr(baseURL),
			nextRouteVer, operatorID, nowStr, existingID,
		)
	} else {
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO platform_im_channel_config
			 (provider, purpose, enabled, app_key, credential_ref, robot_code, base_url, route_version, creator_id, modifier_id, gmt_create, gmt_modified, is_deleted, version)
			 VALUES (?, 'NOTIFY', ?, ?, ?, ?, ?, 1, ?, ?, ?, ?, 0, 0)`,
			provider, boolToInt(req.Enabled), nullableStr(appKey), nullableStr(credVal), nullableStr(robotCode), nullableStr(baseURL),
			operatorID, operatorID, nowStr, nowStr,
		)
	}

	curSel := selectedImProvider(r.Context(), d)
	upsertImSelection(r.Context(), d, provider, curSel != provider, operatorID)

	vo := loadPlatformImNotifyConfigVO(r.Context(), d, provider, provider)
	vo.Selected = true
	result.WriteOK(w, vo)
}

func decodeGroupChatSecrets(d *app.Deps, credRef string) groupChatSecretEnvelope {
	var env groupChatSecretEnvelope
	raw := strings.TrimSpace(credRef)
	if raw == "" {
		return env
	}
	decrypted := raw
	if strings.HasPrefix(raw, crypto.EnvelopePrefix) && d != nil && d.Crypto != nil {
		if dec, err := d.Crypto.Decrypt(raw); err == nil {
			decrypted = dec
		} else {
			return env
		}
	}
	if strings.HasPrefix(strings.TrimSpace(decrypted), "{") {
		_ = json.Unmarshal([]byte(decrypted), &env)
	} else {
		env.AppSecret = decrypted
	}
	return env
}

func loadGroupChatConfigVO(ctx context.Context, d *app.Deps, provider string) GroupChatConfigVO {
	sel := loadImSelectionVO(ctx, d)
	vo := GroupChatConfigVO{
		Provider:            provider,
		Selected:            sel.Provider == provider,
		SelectionGeneration: sel.Generation,
		Status:              "DISABLED",
	}
	var id, routeVer int64
	var enabled, ver int
	var appKey, credRef, robotCode, baseURL sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, enabled, app_key, credential_ref, robot_code, base_url, route_version, version
		 FROM platform_im_channel_config
		 WHERE provider = ? AND purpose = 'GROUP_CHAT' AND is_deleted = 0 LIMIT 1`,
		provider,
	).Scan(&id, &enabled, &appKey, &credRef, &robotCode, &baseURL, &routeVer, &ver)
	if err != nil {
		return vo
	}
	vo.Configured = true
	vo.DesiredEnabled = enabled == 1
	vo.AppKey = nullStrPtr(appKey)
	vo.RobotCode = nullStrPtr(robotCode)
	vo.BaseURL = nullStrPtr(baseURL)
	vo.Version = ver
	vo.RouteVersion = routeVer
	sec := decodeGroupChatSecrets(d, credRef.String)
	vo.SecretConfigured = strings.TrimSpace(sec.AppSecret) != ""
	vo.VerificationTokenConfigured = strings.TrimSpace(sec.VerificationToken) != ""
	vo.EncryptKeyConfigured = strings.TrimSpace(sec.EncryptKey) != ""
	if provider == "DINGTALK" {
		vo.Ready = vo.DesiredEnabled && strings.TrimSpace(appKey.String) != "" && vo.SecretConfigured && strings.TrimSpace(robotCode.String) != ""
	} else {
		vo.Ready = vo.DesiredEnabled && strings.TrimSpace(appKey.String) != "" && vo.SecretConfigured && vo.VerificationTokenConfigured
	}
	if vo.Ready {
		vo.Status = "READY"
	} else if vo.DesiredEnabled {
		vo.Status = "NOT_READY"
	}
	return vo
}

func handleUpdateGroupChatChannel(w http.ResponseWriter, r *http.Request, d *app.Deps, operatorID int64, provider string) {
	var req struct {
		AppKey            string `json:"appKey"`
		AppID             string `json:"appId"`
		AppSecret         string `json:"appSecret"`
		RobotCode         string `json:"robotCode"`
		VerificationToken string `json:"verificationToken"`
		EncryptKey        string `json:"encryptKey"`
		BaseURL           string `json:"baseUrl"`
		ClearEncryptKey   bool   `json:"clearEncryptKey"`
		Enabled           bool   `json:"enabled"`
		Version           *int   `json:"version"`
	}
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	appKey := strings.TrimSpace(req.AppKey)
	if appKey == "" {
		appKey = strings.TrimSpace(req.AppID)
	}
	robotCode := strings.TrimSpace(req.RobotCode)
	baseURL := strings.TrimSpace(req.BaseURL)

	var existingID int64
	var existingCred sql.NullString
	var existingVer int
	var existingRouteVer int64
	err := d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT id, credential_ref, route_version, version FROM platform_im_channel_config
		 WHERE provider = ? AND purpose = 'GROUP_CHAT' AND is_deleted = 0 LIMIT 1`,
		provider,
	).Scan(&existingID, &existingCred, &existingRouteVer, &existingVer)

	if err == nil && req.Version != nil && *req.Version != existingVer {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}

	sec := decodeGroupChatSecrets(d, existingCred.String)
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

	var credRef string
	if sec.AppSecret != "" || sec.VerificationToken != "" || sec.EncryptKey != "" {
		if d.Crypto == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		enc, cErr := d.Crypto.Encrypt(mustJSONString(sec))
		if cErr != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
			return
		}
		credRef = enc
	}

	if req.Enabled {
		if provider == "DINGTALK" && (appKey == "" || sec.AppSecret == "" || robotCode == "") {
			result.WriteError(w, r, result.FromErrorDef(result.ErrImChannelNotReady, http.StatusOK))
			return
		}
		if provider == "FEISHU" && (appKey == "" || sec.AppSecret == "" || sec.VerificationToken == "") {
			result.WriteError(w, r, result.FromErrorDef(result.ErrImChannelNotReady, http.StatusOK))
			return
		}
	}

	nowStr := nowDBTime()
	if err == nil && existingID > 0 {
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE platform_im_channel_config
			 SET enabled = ?, app_key = ?, credential_ref = ?, robot_code = ?, base_url = ?,
			     route_version = ?, modifier_id = ?, gmt_modified = ?, version = version + 1
			 WHERE id = ?`,
			boolToInt(req.Enabled), nullableStr(appKey), nullableStr(credRef), nullableStr(robotCode), nullableStr(baseURL),
			existingRouteVer+1, operatorID, nowStr, existingID,
		)
	} else {
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO platform_im_channel_config
			 (provider, purpose, enabled, app_key, credential_ref, robot_code, base_url, route_version, creator_id, modifier_id, gmt_create, gmt_modified, is_deleted, version)
			 VALUES (?, 'GROUP_CHAT', ?, ?, ?, ?, ?, 1, ?, ?, ?, ?, 0, 0)`,
			provider, boolToInt(req.Enabled), nullableStr(appKey), nullableStr(credRef), nullableStr(robotCode), nullableStr(baseURL),
			operatorID, operatorID, nowStr, nowStr,
		)
	}
	result.WriteOK(w, loadGroupChatConfigVO(r.Context(), d, provider))
}

func lookupUserImExternalID(ctx context.Context, d *app.Deps, userID int64, provider string) string {
	var ext sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT external_user_id FROM user_im_identity WHERE user_id = ? AND provider = ? AND is_deleted = 0 LIMIT 1`,
		userID, provider,
	).Scan(&ext)
	if err != nil || !ext.Valid {
		return ""
	}
	return strings.TrimSpace(ext.String)
}

func loadUserImIdentityVO(ctx context.Context, d *app.Deps, userID int64, provider string) UserImIdentityVO {
	ready := isImNotifyReady(ctx, d, provider)
	ext := lookupUserImExternalID(ctx, d, userID, provider)
	if ext == "" {
		return UserImIdentityVO{
			Provider:      provider,
			Configured:    false,
			PlatformReady: ready,
			TestAvailable: false,
		}
	}
	return UserImIdentityVO{
		Provider:       provider,
		ExternalUserID: &ext,
		Configured:     true,
		PlatformReady:  ready,
		TestAvailable:  ready,
	}
}

func handleUpdateUserImIdentity(w http.ResponseWriter, r *http.Request, d *app.Deps, userID int64, provider string) {
	if be := requireImProviderSelected(r.Context(), d, provider); be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req struct {
		ExternalUserID string `json:"externalUserId"`
	}
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	ext := strings.TrimSpace(req.ExternalUserID)
	if len(ext) > 256 {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "im.external_user_id_too_long", nil, "externalUserId 长度不能超过 256", http.StatusOK, nil))
		return
	}
	nowStr := nowDBTime()
	if ext == "" {
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE user_im_identity SET is_deleted = 1, modifier_id = ?, gmt_modified = ?, version = version + 1
			 WHERE user_id = ? AND provider = ? AND is_deleted = 0`,
			userID, nowStr, userID, provider,
		)
		result.WriteOK(w, loadUserImIdentityVO(r.Context(), d, userID, provider))
		return
	}

	var existingID int64
	err := d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT id FROM user_im_identity WHERE user_id = ? AND provider = ? LIMIT 1`,
		userID, provider,
	).Scan(&existingID)
	if err == nil && existingID > 0 {
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE user_im_identity
			 SET external_user_id = ?, is_deleted = 0, modifier_id = ?, gmt_modified = ?, version = version + 1
			 WHERE id = ?`,
			ext, userID, nowStr, existingID,
		)
	} else {
		_, _ = d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO user_im_identity (user_id, provider, external_user_id, creator_id, modifier_id, gmt_create, gmt_modified, is_deleted, version)
			 VALUES (?, ?, ?, ?, ?, ?, ?, 0, 0)`,
			userID, provider, ext, userID, userID, nowStr, nowStr,
		)
	}
	result.WriteOK(w, loadUserImIdentityVO(r.Context(), d, userID, provider))
}

func handleTestUserImIdentity(w http.ResponseWriter, r *http.Request, d *app.Deps, userID int64, provider string) {
	if be := requireImProviderSelected(r.Context(), d, provider); be != nil {
		result.WriteError(w, r, be)
		return
	}
	ext := lookupUserImExternalID(r.Context(), d, userID, provider)
	if ext == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrImIdentityNotConfigured, http.StatusOK))
		return
	}
	if !isImNotifyReady(r.Context(), d, provider) {
		result.WriteError(w, r, result.FromErrorDef(result.ErrImChannelNotReady, http.StatusOK))
		return
	}
	locSnap := ResolveRecipientLocaleSnapshot(r.Context(), d, userID)
	loc := snapshotToLocale(locSnap)
	brand := "SquadForge"
	var customBrand sql.NullString
	_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT platform_name FROM platform_branding_config WHERE id = 1`).Scan(&customBrand)
	if customBrand.Valid && strings.TrimSpace(customBrand.String) != "" {
		brand = strings.TrimSpace(customBrand.String)
	}
	title := i18n.Render("im.test.success_title", []any{brand}, brand+" 协作通知测试成功", loc)
	body := i18n.Render("im.test.success_body", []any{title}, "## "+title+"\n\n你的 IM 协作通知配置可正常使用。", loc)
	if err := deliverImNotificationOutbound(r.Context(), d, provider, ext, title, body); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrImTestSendFailed, http.StatusOK))
		return
	}
	result.WriteOK[any](w, nil)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nullableStr(s string) any {
	t := strings.TrimSpace(s)
	if t == "" {
		return nil
	}
	return t
}
