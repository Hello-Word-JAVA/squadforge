package phase6

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/i18n"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/jwt"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const (
	proposePlatformActionsTool = "autowonder.propose_platform_actions"
	projectionVersionV1        = "v1"
	maxTurnSegmentBytes        = 16384
	maxAttachmentBytes         = 20 * 1024 * 1024
)

// --- Conversation & Action Plan DTOs ---

type PlatformActionItem struct {
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments"`
}

type ActionPlanVO struct {
	ID          string  `json:"id"`
	TurnID      int64   `json:"turnId"`
	ActionsJSON string  `json:"actionsJson"`
	PayloadHash string  `json:"payloadHash"`
	Status      string  `json:"status"`
	ResultJSON  *string `json:"resultJson"`
	ExpiresAt   string  `json:"expiresAt"`
}

type ActionPlanDecisionRequest struct {
	Confirm     bool   `json:"confirm"`
	PayloadHash string `json:"payloadHash"`
}

type PlatformImageVO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
	URL         string `json:"url"`
}

type ClarificationAttachmentVO struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
	Previewable bool   `json:"previewable"`
	GmtCreate   string `json:"gmtCreate"`
}

type ClarificationElicitationVO struct {
	HistoryID       int64   `json:"historyId"`
	ContentHasMore  bool    `json:"contentHasMore"`
	RequestID       string  `json:"requestId"`
	TurnID          int64   `json:"turnId"`
	Mode            string  `json:"mode"`
	Message         string  `json:"message"`
	RequestedSchema *string `json:"requestedSchema"`
	Status          string  `json:"status"`
	AnswerID        *string `json:"answerId"`
	DeliveryStatus  *string `json:"deliveryStatus"`
	AnswerJSON      *string `json:"answerJson"`
	DispatchAttempt int     `json:"dispatchAttempt"`
	GmtCreate       string  `json:"gmtCreate"`
}

type SlashCommandInputVO struct {
	Hint string `json:"hint"`
}

type ClarificationSlashCommandVO struct {
	Name        string               `json:"name"`
	Description string               `json:"description"`
	Input       *SlashCommandInputVO `json:"input,omitempty"`
}

type PlatformShareVO struct {
	GranteeUserID int64  `json:"granteeUserId"`
	Permission    string `json:"permission"`
	GmtCreate     string `json:"gmtCreate"`
}

type PlatformTurnVO struct {
	ID             int64             `json:"id"`
	Direction      string            `json:"direction"`
	Content        string            `json:"content"`
	ContentHasMore bool              `json:"contentHasMore"`
	Images         []PlatformImageVO `json:"images"`
	Status         string            `json:"status"`
	Error          *string           `json:"error"`
	Display        any               `json:"display,omitempty"`
	GmtCreate      string            `json:"gmtCreate"`
}

type ClarificationTurnVO struct {
	ID             int64                       `json:"id"`
	Direction      string                      `json:"direction"`
	Content        string                      `json:"content"`
	ContentHasMore bool                        `json:"contentHasMore"`
	Status         string                      `json:"status"`
	Error          *string                     `json:"error"`
	Display        any                         `json:"display,omitempty"`
	Attachments    []ClarificationAttachmentVO `json:"attachments"`
	GmtCreate      string                      `json:"gmtCreate"`
}

type PlatformConversationVO struct {
	QuestionHistoryPaged        bool                          `json:"questionHistoryPaged"`
	ID                          int64                         `json:"id"`
	OwnerUserID                 int64                         `json:"ownerUserId"`
	Owner                       bool                          `json:"owner"`
	AgentID                     int64                         `json:"agentId"`
	AgentName                   string                        `json:"agentName"`
	ChannelConversationID       string                        `json:"channelConversationId"`
	Title                       string                        `json:"title"`
	TitleSource                 string                        `json:"titleSource"`
	Status                      string                        `json:"status"`
	ExecutorOnline              bool                          `json:"executorOnline"`
	StreamingSupported          bool                          `json:"streamingSupported"`
	CancelSupported             bool                          `json:"cancelSupported"`
	AcpInteractionSupported     bool                          `json:"acpInteractionSupported"`
	AttachmentManifestSupported bool                          `json:"attachmentManifestSupported"`
	ArtifactOutputSupported     bool                          `json:"artifactOutputSupported"`
	ActionPlanSupported         bool                          `json:"actionPlanSupported"`
	CliSessionRef               *string                       `json:"cliSessionRef"`
	ProcessingStatus            string                        `json:"processingStatus"`
	ProcessingTurnID            *int64                        `json:"processingTurnId"`
	ArchivedAt                  *string                       `json:"archivedAt"`
	LastTurnAt                  *string                       `json:"lastTurnAt"`
	GmtCreate                   string                        `json:"gmtCreate"`
	Turns                       []PlatformTurnVO              `json:"turns"`
	TurnsHasMore                bool                          `json:"turnsHasMore"`
	NextBeforeTurnID            *int64                        `json:"nextBeforeTurnId"`
	Shares                      []PlatformShareVO             `json:"shares"`
	PendingElicitations         []ClarificationElicitationVO  `json:"pendingElicitations"`
	AnswerDeliveries            []ClarificationElicitationVO  `json:"answerDeliveries"`
	QuestionHistory             []ClarificationElicitationVO  `json:"questionHistory"`
	AvailableCommands           []ClarificationSlashCommandVO `json:"availableCommands"`
}

type ClarificationConversationVO struct {
	QuestionHistoryPaged    bool                          `json:"questionHistoryPaged"`
	ID                      int64                         `json:"id"`
	AgentID                 int64                         `json:"agentId"`
	AgentName               string                        `json:"agentName"`
	ChannelConversationID   string                        `json:"channelConversationId"`
	Status                  string                        `json:"status"`
	ExecutorOnline          bool                          `json:"executorOnline"`
	StreamingSupported      bool                          `json:"streamingSupported"`
	CancelSupported         bool                          `json:"cancelSupported"`
	AcpInteractionSupported bool                          `json:"acpInteractionSupported"`
	CliSessionRef           *string                       `json:"cliSessionRef"`
	ProcessingStatus        string                        `json:"processingStatus"`
	ProcessingTurnID        *int64                        `json:"processingTurnId"`
	LastTurnAt              *string                       `json:"lastTurnAt"`
	GmtCreate               string                        `json:"gmtCreate"`
	Turns                   []ClarificationTurnVO         `json:"turns"`
	TurnsHasMore            bool                          `json:"turnsHasMore"`
	NextBeforeTurnID        *int64                        `json:"nextBeforeTurnId"`
	PendingElicitations     []ClarificationElicitationVO  `json:"pendingElicitations"`
	AnswerDeliveries        []ClarificationElicitationVO  `json:"answerDeliveries"`
	QuestionHistory         []ClarificationElicitationVO  `json:"questionHistory"`
	AvailableCommands       []ClarificationSlashCommandVO `json:"availableCommands"`
}

type PlatformConversationRequest struct {
	AgentID *int64 `json:"agentId"`
	Title   string `json:"title"`
}

type PlatformConversationPatchRequest struct {
	Title    *string `json:"title"`
	Archived *bool   `json:"archived"`
}

type PlatformTurnRequest struct {
	Content         string   `json:"content"`
	ImageIDs        []string `json:"imageIds"`
	PagePath        string   `json:"pagePath"`
	ClientMessageID string   `json:"clientMessageId"`
}

type ClarificationConversationRequest struct {
	AgentID int64 `json:"agentId"`
}

type ClarificationTurnRequest struct {
	Content         string  `json:"content"`
	ClientMessageID string  `json:"clientMessageId"`
	AttachmentIDs   []int64 `json:"attachmentIds"`
}

type ElicitationReplyRequest struct {
	Action  string `json:"action"`
	Content string `json:"content"`
}

type ConversationTurnEventVO struct {
	ID              int64  `json:"id"`
	ConversationID  int64  `json:"conversationId"`
	TurnID          int64  `json:"turnId"`
	DispatchAttempt int    `json:"dispatchAttempt"`
	EventSeq        int64  `json:"eventSeq"`
	ChunkIndex      int    `json:"chunkIndex"`
	ChunkCount      int    `json:"chunkCount"`
	EventType       string `json:"eventType"`
	PayloadFragment string `json:"payloadFragment"`
	GmtCreate       string `json:"gmtCreate"`
}

type EventSummaryItemVO struct {
	EventID           int64   `json:"eventId"`
	EventType         string  `json:"eventType"`
	DispatchAttempt   int     `json:"dispatchAttempt"`
	EventSeq          int64   `json:"eventSeq"`
	OccurredAt        string  `json:"occurredAt"`
	State             string  `json:"state"`
	Truncated         bool    `json:"truncated"`
	DetailAvailable   bool    `json:"detailAvailable"`
	Summary           string  `json:"summary"`
	ContentLength     *int64  `json:"contentLength"`
	TotalSegments     *int    `json:"totalSegments"`
	Payload           *string `json:"payload"`
	ProjectionVersion string  `json:"projectionVersion"`
	Revision          *int64  `json:"revision"`
}

type EventSummaryPageVO struct {
	Items                []EventSummaryItemVO `json:"items"`
	NextCursor           *int64               `json:"nextCursor"`
	HasMore              bool                 `json:"hasMore"`
	PreparationStatus    string               `json:"preparationStatus"`
	ProjectionVersion    string               `json:"projectionVersion"`
	PendingCount         int                  `json:"pendingCount"`
	FailedCount          int                  `json:"failedCount"`
	RetryAfterMs         *int64               `json:"retryAfterMs"`
	PublicationWatermark *int64               `json:"publicationWatermark"`
}

type EventContentSegmentVO struct {
	EventID           int64  `json:"eventId"`
	Content           string `json:"content"`
	SegmentIndex      int    `json:"segmentIndex"`
	PreviousCursor    *int64 `json:"previousCursor"`
	NextCursor        *int64 `json:"nextCursor"`
	HasMore           bool   `json:"hasMore"`
	ProjectionVersion string `json:"projectionVersion"`
	State             string `json:"state"`
	RetryAfterMs      *int64 `json:"retryAfterMs"`
}

// --- Route Registration (44 Routes) ---

func (e *Engine) registerConversationRoutes(reg *registry.Registry) {
	// 1. PlatformActionPlanController (2 routes)
	handleRoute(reg, "conversation.PlatformActionPlanController.list:GET:/api/platform/conversations/{conversationId}/action-plans",
		http.MethodGet, "/api/platform/conversations/{conversationId}/action-plans", e.handleActionPlanList)
	handleRoute(reg, "conversation.PlatformActionPlanController.resolve:POST:/api/platform/conversations/{conversationId}/action-plans/{id}/resolve",
		http.MethodPost, "/api/platform/conversations/{conversationId}/action-plans/{id}/resolve", e.handleActionPlanResolve)

	// 2. PlatformConversationController (19 routes)
	handleRoute(reg, "conversation.PlatformConversationController.list:GET:/api/platform/conversations",
		http.MethodGet, "/api/platform/conversations", e.handlePlatformConvList)
	handleRoute(reg, "conversation.PlatformConversationController.create:POST:/api/platform/conversations",
		http.MethodPost, "/api/platform/conversations", e.handlePlatformConvCreate)
	handleRoute(reg, "conversation.PlatformConversationController.getBounded:GET:/api/platform/conversations/{conversationId}",
		http.MethodGet, "/api/platform/conversations/{conversationId}", e.handlePlatformConvGet)
	handleRoute(reg, "conversation.PlatformConversationController.patch:PATCH:/api/platform/conversations/{conversationId}",
		http.MethodPatch, "/api/platform/conversations/{conversationId}", e.handlePlatformConvPatch)
	handleRoute(reg, "conversation.PlatformConversationController.delete:DELETE:/api/platform/conversations/{conversationId}",
		http.MethodDelete, "/api/platform/conversations/{conversationId}", e.handlePlatformConvDelete)
	handleRoute(reg, "conversation.PlatformConversationController.turnPage:GET:/api/platform/conversations/{conversationId}/turns/page",
		http.MethodGet, "/api/platform/conversations/{conversationId}/turns/page", e.handlePlatformTurnPage)
	handleRoute(reg, "conversation.PlatformConversationController.questionPage:GET:/api/platform/conversations/{conversationId}/turns/{turnId}/questions/page",
		http.MethodGet, "/api/platform/conversations/{conversationId}/turns/{turnId}/questions/page", e.handlePlatformQuestionPage)
	handleRoute(reg, "conversation.PlatformConversationController.questionContent:GET:/api/platform/conversations/{conversationId}/turns/{turnId}/questions/{id}/content",
		http.MethodGet, "/api/platform/conversations/{conversationId}/turns/{turnId}/questions/{id}/content", e.handlePlatformQuestionContent)
	handleRoute(reg, "conversation.PlatformConversationController.turnContent:GET:/api/platform/conversations/{conversationId}/turns/{turnId}/content",
		http.MethodGet, "/api/platform/conversations/{conversationId}/turns/{turnId}/content", e.handlePlatformTurnContent)
	handleRoute(reg, "conversation.PlatformConversationController.events:GET:/api/platform/conversations/{conversationId}/events",
		http.MethodGet, "/api/platform/conversations/{conversationId}/events", e.handlePlatformEvents)
	handleRoute(reg, "conversation.PlatformConversationController.turnEvents:GET:/api/platform/conversations/{conversationId}/turns/{turnId}/events",
		http.MethodGet, "/api/platform/conversations/{conversationId}/turns/{turnId}/events", e.handlePlatformTurnEvents)
	handleRoute(reg, "conversation.PlatformConversationController.turnEventPage:GET:/api/platform/conversations/{conversationId}/turns/{turnId}/events/page",
		http.MethodGet, "/api/platform/conversations/{conversationId}/turns/{turnId}/events/page", e.handlePlatformTurnEventPage)
	handleRoute(reg, "conversation.PlatformConversationController.eventSummaries:GET:/api/platform/conversations/{conversationId}/turns/{turnId}/event-summaries",
		http.MethodGet, "/api/platform/conversations/{conversationId}/turns/{turnId}/event-summaries", e.handlePlatformEventSummaries)
	handleRoute(reg, "conversation.PlatformConversationController.eventContent:GET:/api/platform/conversations/{conversationId}/turns/{turnId}/event-summaries/{eventId}/content",
		http.MethodGet, "/api/platform/conversations/{conversationId}/turns/{turnId}/event-summaries/{eventId}/content", e.handlePlatformEventContent)
	handleRoute(reg, "conversation.PlatformConversationController.uploadImage:POST:/api/platform/conversations/{conversationId}/images",
		http.MethodPost, "/api/platform/conversations/{conversationId}/images", e.handlePlatformUploadImage)
	handleRoute(reg, "conversation.PlatformConversationController.submitTurn:POST:/api/platform/conversations/{conversationId}/turns",
		http.MethodPost, "/api/platform/conversations/{conversationId}/turns", e.handlePlatformSubmitTurn)
	handleRoute(reg, "conversation.PlatformConversationController.cancelTurn:POST:/api/platform/conversations/{conversationId}/turns/{turnId}/cancel",
		http.MethodPost, "/api/platform/conversations/{conversationId}/turns/{turnId}/cancel", e.handlePlatformCancelTurn)
	handleRoute(reg, "conversation.PlatformConversationController.replyElicitation:POST:/api/platform/conversations/{conversationId}/elicitations/{requestId}/reply",
		http.MethodPost, "/api/platform/conversations/{conversationId}/elicitations/{requestId}/reply", e.handlePlatformReplyElicitation)
	handleRoute(reg, "conversation.PlatformConversationController.refreshCommands:POST:/api/platform/conversations/{conversationId}/commands/refresh",
		http.MethodPost, "/api/platform/conversations/{conversationId}/commands/refresh", e.handlePlatformRefreshCommands)

	// 3. WorkitemClarificationConversationController (23 routes)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.list:GET:/api/workitems/{workitemId}/clarification-conversations",
		http.MethodGet, "/api/workitems/{workitemId}/clarification-conversations", e.handleClarifList)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.create:POST:/api/workitems/{workitemId}/clarification-conversations",
		http.MethodPost, "/api/workitems/{workitemId}/clarification-conversations", e.handleClarifCreate)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.latest:GET:/api/workitems/{workitemId}/clarification-conversations/latest",
		http.MethodGet, "/api/workitems/{workitemId}/clarification-conversations/latest", e.handleClarifLatest)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.getBounded:GET:/api/workitems/{workitemId}/clarification-conversations/{conversationId}",
		http.MethodGet, "/api/workitems/{workitemId}/clarification-conversations/{conversationId}", e.handleClarifGet)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.events:GET:/api/workitems/{workitemId}/clarification-conversations/{conversationId}/events",
		http.MethodGet, "/api/workitems/{workitemId}/clarification-conversations/{conversationId}/events", e.handleClarifEvents)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.submitTurn:POST:/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns",
		http.MethodPost, "/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns", e.handleClarifSubmitTurn)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.uploadAttachment:POST:/api/workitems/{workitemId}/clarification-conversations/{conversationId}/attachments",
		http.MethodPost, "/api/workitems/{workitemId}/clarification-conversations/{conversationId}/attachments", e.handleClarifUploadAttachment)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.deleteAttachment:DELETE:/api/workitems/{workitemId}/clarification-conversations/{conversationId}/attachments/{attachmentId}",
		http.MethodDelete, "/api/workitems/{workitemId}/clarification-conversations/{conversationId}/attachments/{attachmentId}", e.handleClarifDeleteAttachment)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.previewAttachment:GET:/api/workitems/{workitemId}/clarification-conversations/{conversationId}/attachments/{attachmentId}/preview",
		http.MethodGet, "/api/workitems/{workitemId}/clarification-conversations/{conversationId}/attachments/{attachmentId}/preview", e.handleClarifPreviewAttachment)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.downloadAttachment:GET:/api/workitems/{workitemId}/clarification-conversations/{conversationId}/attachments/{attachmentId}/download",
		http.MethodGet, "/api/workitems/{workitemId}/clarification-conversations/{conversationId}/attachments/{attachmentId}/download", e.handleClarifDownloadAttachment)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.cancelTurn:POST:/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns/{turnId}/cancel",
		http.MethodPost, "/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns/{turnId}/cancel", e.handleClarifCancelTurn)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.replyElicitation:POST:/api/workitems/{workitemId}/clarification-conversations/{conversationId}/elicitations/{requestId}/reply",
		http.MethodPost, "/api/workitems/{workitemId}/clarification-conversations/{conversationId}/elicitations/{requestId}/reply", e.handleClarifReplyElicitation)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.turnEvents:GET:/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns/{turnId}/events",
		http.MethodGet, "/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns/{turnId}/events", e.handleClarifTurnEvents)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.turnEventPage:GET:/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns/{turnId}/events/page",
		http.MethodGet, "/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns/{turnId}/events/page", e.handleClarifTurnEventPage)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.turnPage:GET:/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns/page",
		http.MethodGet, "/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns/page", e.handleClarifTurnPage)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.questionPage:GET:/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns/{turnId}/questions/page",
		http.MethodGet, "/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns/{turnId}/questions/page", e.handleClarifQuestionPage)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.questionContent:GET:/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns/{turnId}/questions/{id}/content",
		http.MethodGet, "/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns/{turnId}/questions/{id}/content", e.handleClarifQuestionContent)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.turnContent:GET:/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns/{turnId}/content",
		http.MethodGet, "/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns/{turnId}/content", e.handleClarifTurnContent)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.eventSummaries:GET:/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns/{turnId}/event-summaries",
		http.MethodGet, "/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns/{turnId}/event-summaries", e.handleClarifEventSummaries)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.eventContent:GET:/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns/{turnId}/event-summaries/{eventId}/content",
		http.MethodGet, "/api/workitems/{workitemId}/clarification-conversations/{conversationId}/turns/{turnId}/event-summaries/{eventId}/content", e.handleClarifEventContent)
	handleRoute(reg, "conversation.WorkitemClarificationConversationController.refreshCommands:POST:/api/workitems/{workitemId}/clarification-conversations/{conversationId}/commands/refresh",
		http.MethodPost, "/api/workitems/{workitemId}/clarification-conversations/{conversationId}/commands/refresh", e.handleClarifRefreshCommands)
}

// --- Shared Helpers & Cross-File Methods ---

func randomHexToken(byteLen int) string {
	b := make([]byte, byteLen)
	_, _ = io.ReadFull(rand.Reader, b)
	return hex.EncodeToString(b)
}

func defaultSlashCommands() []ClarificationSlashCommandVO {
	return []ClarificationSlashCommandVO{
		{Name: "clear", Description: "Start a fresh context window"},
		{Name: "compact", Description: "Compact conversation context"},
		{Name: "status", Description: "Inspect current worker session status"},
	}
}

func (e *Engine) isPlatformConversationOwner(ctx context.Context, wsID, userID, conversationID int64) bool {
	if e.d == nil || e.d.Store == nil || wsID <= 0 || userID <= 0 || conversationID <= 0 {
		return false
	}
	var ownerID sql.NullInt64
	var channel, status string
	var archivedAt sql.NullString
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT owner_user_id, channel, status, archived_at
		 FROM agent_conversation
		 WHERE id = ? AND tenant_id = ? AND deleted_at IS NULL
		 LIMIT 1`,
		conversationID, wsID,
	).Scan(&ownerID, &channel, &status, &archivedAt)
	if err != nil || status != "ACTIVE" || archivedAt.Valid {
		return false
	}
	if channel != channelPlatformAssistant && channel != "PLATFORM" && channel != channelSquadWorkflow {
		return false
	}
	return ownerID.Valid && ownerID.Int64 == userID
}

func (e *Engine) resolveConversationAgent(ctx context.Context, wsID int64, requestedAgentID *int64) (agentID, agentVerID int64, agentName string, execID *int64, online bool, be *result.BizError) {
	if requestedAgentID != nil && *requestedAgentID > 0 {
		agentID = *requestedAgentID
	} else {
		// Pick Chief-of-Staff or first active agent in workspace; auto-provision default Chief if workspace has none yet
		_ = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id FROM agent WHERE tenant_id = ? AND is_deleted = 0 ORDER BY id ASC LIMIT 1`,
			wsID,
		).Scan(&agentID)
		if agentID == 0 {
			nowStr := nowSQL()
			ar, err := e.d.Store.Conn(ctx).ExecContext(
				ctx,
				`INSERT INTO agent (tenant_id, name, status, kind, latest_version_no, gmt_create, gmt_modified, is_deleted, version)
				 VALUES (?, 'SquadForge Chief', 'ONLINE', 'CHIEF', 1, ?, ?, 0, 1)`,
				wsID, nowStr, nowStr,
			)
			if err != nil {
				return 0, 0, "", nil, false, result.FromErrorDef(result.ErrPlatformConversationNotReady, http.StatusBadRequest)
			}
			agentID, _ = ar.LastInsertId()
			vr, _ := e.d.Store.Conn(ctx).ExecContext(
				ctx,
				`INSERT INTO agent_version (tenant_id, agent_id, version_no, status, role_name, role_code, responsibilities, gmt_create, gmt_modified, is_deleted, version)
				 VALUES (?, ?, 1, 'PUBLISHED', 'Chief of Staff', 'CHIEF', 'You are SquadForge Chief.', ?, ?, 0, 1)`,
				wsID, agentID, nowStr, nowStr,
			)
			if vr != nil {
				vid, _ := vr.LastInsertId()
				_, _ = e.d.Store.Conn(ctx).ExecContext(
					ctx,
					`UPDATE agent SET online_version_id = ?, editing_version_id = ? WHERE id = ?`,
					vid, vid, agentID,
				)
			}
		}
	}

	var curVer, editVer sql.NullInt64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT name, online_version_id, editing_version_id
		 FROM agent
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0
		 LIMIT 1`,
		agentID, wsID,
	).Scan(&agentName, &curVer, &editVer)
	if err != nil {
		return 0, 0, "", nil, false, result.FromErrorDef(result.ErrAgentNotFound, http.StatusNotFound)
	}
	if curVer.Valid && curVer.Int64 > 0 {
		agentVerID = curVer.Int64
	} else if editVer.Valid && editVer.Int64 > 0 {
		agentVerID = editVer.Int64
	} else {
		_ = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id FROM agent_version WHERE tenant_id = ? AND agent_id = ? AND is_deleted = 0 ORDER BY id DESC LIMIT 1`,
			wsID, agentID,
		).Scan(&agentVerID)
		if agentVerID == 0 {
			vr, vErr := e.d.Store.Conn(ctx).ExecContext(
				ctx,
				`INSERT INTO agent_version (tenant_id, agent_id, version_no, status, role_name, role_code, gmt_create, gmt_modified, is_deleted, version)
				 VALUES (?, ?, 1, 'PUBLISHED', 'Worker', 'WORKER', ?, ?, 0, 1)`,
				wsID, agentID, nowSQL(), nowSQL(),
			)
			if vErr == nil {
				agentVerID, _ = vr.LastInsertId()
			}
		}
	}

	// Locate preferred executor for agent
	rows, qErr := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id FROM executor WHERE tenant_id = ? AND agent_id = ? AND is_deleted = 0 ORDER BY id ASC`,
		wsID, agentID,
	)
	if qErr == nil {
		defer rows.Close()
		var firstExec int64
		for rows.Next() {
			var eid int64
			if rows.Scan(&eid) == nil {
				if firstExec == 0 {
					firstExec = eid
				}
				if isExecutorLiveOnline(ctx, e.d, eid) {
					execID = &eid
					online = true
					break
				}
			}
		}
		if execID == nil && firstExec > 0 {
			execID = &firstExec
		}
	}
	return agentID, agentVerID, agentName, execID, online, nil
}

// --- Action Plan Proposal (MCP Tool) & Resolution (HTTP Controller) ---

func (e *Engine) handleProposePlatformActions(ctx context.Context, principal *mcpPrincipal, args map[string]any) (any, *result.BizError) {
	if principal == nil || principal.CredentialType != credConversation || principal.WorkspaceID == nil {
		return nil, result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden)
	}
	wsID := *principal.WorkspaceID
	convID := principal.TokenID
	if !e.isPlatformConversationOwner(ctx, wsID, principal.UserID, convID) {
		return nil, result.FromErrorDef(result.ErrPlatformConversationOwnerOnly, http.StatusForbidden)
	}
	rawActions, ok := args["actions"].([]any)
	if !ok || len(rawActions) == 0 || len(rawActions) > 10 {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	actions := make([]PlatformActionItem, 0, len(rawActions))
	for _, item := range rawActions {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
		tName := strings.TrimSpace(argStr(m, "tool"))
		if strings.HasPrefix(tName, "squadforge.") {
			tName = "autowonder." + strings.TrimPrefix(tName, "squadforge.")
		}
		if tName == "" || tName == proposePlatformActionsTool {
			return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
		td, exists := e.tools[tName]
		if !exists || td.RequiredLevel == accessReadOnly {
			return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
		argMap, _ := m["arguments"].(map[string]any)
		if argMap == nil {
			argMap = map[string]any{}
		}
		actions = append(actions, PlatformActionItem{
			Tool:      tName,
			Arguments: argMap,
		})
	}

	var turnID int64
	if principal.ExecutionScope != nil && principal.ExecutionScope.TurnID > 0 {
		turnID = principal.ExecutionScope.TurnID
	} else {
		_ = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id FROM agent_conversation_turn
			 WHERE tenant_id = ? AND conversation_id = ? AND direction = 'IN'
			 ORDER BY id DESC LIMIT 1`,
			wsID, convID,
		).Scan(&turnID)
		if turnID == 0 {
			return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
	}

	canonicalBytes, _ := json.Marshal(actions)
	frozen := string(canonicalBytes)
	if len(frozen) > 32000 {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	payloadHash := sha256Hex(fmt.Sprintf("%d:%s", turnID, frozen))

	var existingID int64
	var existingStatus string
	var existingExp sql.NullString
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, status, expires_at
		 FROM conversation_action_plan
		 WHERE tenant_id = ? AND conversation_id = ? AND payload_sha256 = ?
		 LIMIT 1`,
		wsID, convID, payloadHash,
	).Scan(&existingID, &existingStatus, &existingExp)
	if err == nil && existingID > 0 {
		return ActionPlanVO{
			ID:          fmtInt64(existingID),
			TurnID:      turnID,
			ActionsJSON: frozen,
			PayloadHash: payloadHash,
			Status:      existingStatus,
			ExpiresAt:   formatDBTime(existingExp.String),
		}, nil
	}

	nowStr := nowSQL()
	expStr := time.Now().UTC().Add(30 * time.Minute).Format("2006-01-02 15:04:05.000")
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO conversation_action_plan (
			tenant_id, workspace_id, conversation_id, turn_id, owner_user_id,
			status, canonical_payload_json, payload_sha256, expires_at, gmt_create, gmt_modified, version
		 ) VALUES (?, ?, ?, ?, ?, 'PENDING_CONFIRMATION', ?, ?, ?, ?, ?, 0)`,
		wsID, wsID, convID, turnID, principal.UserID, frozen, payloadHash, expStr, nowStr, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	planID, _ := res.LastInsertId()
	for idx, act := range actions {
		argBytes, _ := json.Marshal(act.Arguments)
		argSHA := sha256Hex(string(argBytes))
		idemKey := fmt.Sprintf("plan-%d-step-%d", planID, idx+1)
		if _, stepErr := e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO conversation_action_step (
				tenant_id, plan_id, step_no, tool_name, arguments_json, arguments_sha256,
				idempotency_key, idempotent, status, gmt_create, gmt_modified
			 ) VALUES (?, ?, ?, ?, ?, ?, ?, 1, 'PENDING', ?, ?)`,
			wsID, planID, idx+1, act.Tool, string(argBytes), argSHA, idemKey, nowStr, nowStr,
		); stepErr != nil {
			return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
		}
	}
	return ActionPlanVO{
		ID:          fmtInt64(planID),
		TurnID:      turnID,
		ActionsJSON: frozen,
		PayloadHash: payloadHash,
		Status:      "PENDING_CONFIRMATION",
		ExpiresAt:   formatDBTime(expStr),
	}, nil
}

func (e *Engine) handleActionPlanList(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看平台管家对话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.requirePlatformConvAccess(r.Context(), p.CurrentWorkspaceID, convID, p.UserID, false); be != nil {
		result.WriteError(w, r, be)
		return
	}
	rows, err := e.d.Store.Conn(r.Context()).QueryContext(
		r.Context(),
		`SELECT id, turn_id, canonical_payload_json, payload_sha256, status, expires_at
		 FROM conversation_action_plan
		 WHERE tenant_id = ? AND conversation_id = ?
		 ORDER BY id DESC`,
		p.CurrentWorkspaceID, convID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()
	out := make([]ActionPlanVO, 0)
	for rows.Next() {
		var pid, tid int64
		var actionsJSON, hash, st string
		var exp sql.NullString
		if rows.Scan(&pid, &tid, &actionsJSON, &hash, &st, &exp) == nil {
			resSummary := e.loadActionPlanResultJSON(r.Context(), p.CurrentWorkspaceID, pid)
			out = append(out, ActionPlanVO{
				ID:          fmtInt64(pid),
				TurnID:      tid,
				ActionsJSON: actionsJSON,
				PayloadHash: hash,
				Status:      st,
				ResultJSON:  resSummary,
				ExpiresAt:   formatDBTime(exp.String),
			})
		}
	}
	result.WriteOK(w, out)
}

func (e *Engine) loadActionPlanResultJSON(ctx context.Context, tenantID, planID int64) *string {
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT step_no, tool_name, status, result_summary_json, error_category
		 FROM conversation_action_step
		 WHERE tenant_id = ? AND plan_id = ?
		 ORDER BY step_no ASC`,
		tenantID, planID,
	)
	if err != nil {
		return nil
	}
	defer rows.Close()
	steps := make([]map[string]any, 0)
	hasExecuted := false
	for rows.Next() {
		var stepNo int
		var toolName, st string
		var resJSON, errCat sql.NullString
		if rows.Scan(&stepNo, &toolName, &st, &resJSON, &errCat) == nil {
			if st != "PENDING" {
				hasExecuted = true
			}
			item := map[string]any{
				"stepNo": stepNo,
				"tool":   toolName,
				"status": st,
			}
			if resJSON.Valid && resJSON.String != "" {
				var parsed any
				if json.Unmarshal([]byte(resJSON.String), &parsed) == nil {
					item["result"] = parsed
				} else {
					item["result"] = resJSON.String
				}
			}
			if errCat.Valid && errCat.String != "" {
				item["errorCategory"] = errCat.String
			}
			steps = append(steps, item)
		}
	}
	if !hasExecuted {
		return nil
	}
	b, _ := json.Marshal(steps)
	s := string(b)
	return &s
}

func (e *Engine) handleActionPlanResolve(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadWrite, "确认 Chief of Staff 操作")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	planID, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.requirePlatformConvAccess(r.Context(), p.CurrentWorkspaceID, convID, p.UserID, true); be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req ActionPlanDecisionRequest
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}

	var turnID, ownerID int64
	var actionsJSON, storedHash, status string
	var expiresAt sql.NullString
	err := e.d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT turn_id, owner_user_id, canonical_payload_json, payload_sha256, status, expires_at
		 FROM conversation_action_plan
		 WHERE id = ? AND tenant_id = ? AND conversation_id = ?
		 LIMIT 1`,
		planID, p.CurrentWorkspaceID, convID,
	).Scan(&turnID, &ownerID, &actionsJSON, &storedHash, &status, &expiresAt)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusNotFound))
		return
	}
	if ownerID != p.UserID {
		result.WriteError(w, r, result.FromErrorDef(result.ErrPlatformConversationOwnerOnly, http.StatusForbidden))
		return
	}
	if strings.TrimSpace(req.PayloadHash) != "" && req.PayloadHash != storedHash {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	if status != "PENDING_CONFIRMATION" {
		resSummary := e.loadActionPlanResultJSON(r.Context(), p.CurrentWorkspaceID, planID)
		result.WriteOK(w, ActionPlanVO{
			ID:          fmtInt64(planID),
			TurnID:      turnID,
			ActionsJSON: actionsJSON,
			PayloadHash: storedHash,
			Status:      status,
			ResultJSON:  resSummary,
			ExpiresAt:   formatDBTime(expiresAt.String),
		})
		return
	}
	if expiresAt.Valid {
		if expTime, ok := parseTimeAny(expiresAt.String); ok && time.Now().UTC().After(expTime) {
			_, _ = e.d.Store.Conn(r.Context()).ExecContext(
				r.Context(),
				`UPDATE conversation_action_plan SET status = 'EXPIRED', gmt_modified = ? WHERE id = ?`,
				nowSQL(), planID,
			)
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
	}

	nowStr := nowSQL()
	if !req.Confirm {
		rejRes, rejErr := e.d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE conversation_action_plan
			 SET status = 'REJECTED', approved_by = ?, consumed_at = ?, gmt_modified = ?, version = version + 1
			 WHERE id = ? AND tenant_id = ? AND status = 'PENDING_CONFIRMATION'`,
			p.UserID, nowStr, nowStr, planID, p.CurrentWorkspaceID,
		)
		if rejErr != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
			return
		}
		if aff, _ := rejRes.RowsAffected(); aff == 0 {
			var curSt string
			_ = e.d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT status FROM conversation_action_plan WHERE id = ? AND tenant_id = ?`, planID, p.CurrentWorkspaceID).Scan(&curSt)
			if curSt == "" {
				curSt = status
			}
			result.WriteOK(w, ActionPlanVO{
				ID:          fmtInt64(planID),
				TurnID:      turnID,
				ActionsJSON: actionsJSON,
				PayloadHash: storedHash,
				Status:      curSt,
				ResultJSON:  e.loadActionPlanResultJSON(r.Context(), p.CurrentWorkspaceID, planID),
				ExpiresAt:   formatDBTime(expiresAt.String),
			})
			return
		}
		result.WriteOK(w, ActionPlanVO{
			ID:          fmtInt64(planID),
			TurnID:      turnID,
			ActionsJSON: actionsJSON,
			PayloadHash: storedHash,
			Status:      "REJECTED",
			ExpiresAt:   formatDBTime(expiresAt.String),
		})
		return
	}

	// Atomically transition plan from PENDING_CONFIRMATION -> EXECUTING to eliminate concurrent confirmation TOCTOU!
	claimRes, claimErr := e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE conversation_action_plan
		 SET status = 'EXECUTING', approved_by = ?, approved_at = ?, gmt_modified = ?, version = version + 1
		 WHERE id = ? AND tenant_id = ? AND status = 'PENDING_CONFIRMATION'`,
		p.UserID, nowStr, nowStr, planID, p.CurrentWorkspaceID,
	)
	if claimErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	if aff, _ := claimRes.RowsAffected(); aff != 1 {
		var curSt string
		_ = e.d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT status FROM conversation_action_plan WHERE id = ? AND tenant_id = ?`, planID, p.CurrentWorkspaceID).Scan(&curSt)
		if curSt == "" {
			curSt = "EXECUTING"
		}
		result.WriteOK(w, ActionPlanVO{
			ID:          fmtInt64(planID),
			TurnID:      turnID,
			ActionsJSON: actionsJSON,
			PayloadHash: storedHash,
			Status:      curSt,
			ResultJSON:  e.loadActionPlanResultJSON(r.Context(), p.CurrentWorkspaceID, planID),
			ExpiresAt:   formatDBTime(expiresAt.String),
		})
		return
	}

	var actions []PlatformActionItem
	_ = json.Unmarshal([]byte(actionsJSON), &actions)

	ownerPrincipal := &mcpPrincipal{
		WorkspaceID:    nil,
		UserID:         p.UserID,
		TokenID:        0,
		CredentialType: credLongLived,
	}

	finalStatus := "EXECUTED"
	for idx, act := range actions {
		stepNo := idx + 1
		argsMap := make(map[string]any, len(act.Arguments)+1)
		for k, v := range act.Arguments {
			argsMap[k] = v
		}
		argsMap["workspaceId"] = p.CurrentWorkspaceID

		out, callErr := e.callMcpTool(r.Context(), ownerPrincipal, act.Tool, argsMap)
		if callErr != nil {
			finalStatus = "FAILED"
			errBytes, _ := json.Marshal(map[string]any{"code": callErr.Code, "message": callErr.Error()})
			_, _ = e.d.Store.Conn(r.Context()).ExecContext(
				r.Context(),
				`UPDATE conversation_action_step
				 SET status = 'FAILED', result_summary_json = ?, error_category = ?, started_at = ?, finished_at = ?, gmt_modified = ?
				 WHERE tenant_id = ? AND plan_id = ? AND step_no = ?`,
				string(errBytes), callErr.Code, nowStr, nowStr, nowStr, p.CurrentWorkspaceID, planID, stepNo,
			)
			break
		}
		outBytes, _ := json.Marshal(out)
		_, _ = e.d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE conversation_action_step
			 SET status = 'SUCCEEDED', result_summary_json = ?, started_at = ?, finished_at = ?, gmt_modified = ?
			 WHERE tenant_id = ? AND plan_id = ? AND step_no = ?`,
			string(outBytes), nowStr, nowStr, nowStr, p.CurrentWorkspaceID, planID, stepNo,
		)
	}

	if _, finErr := e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE conversation_action_plan
		 SET status = ?, approved_by = ?, approved_at = ?, consumed_at = ?, gmt_modified = ?, version = version + 1
		 WHERE id = ? AND tenant_id = ?`,
		finalStatus, p.UserID, nowStr, nowStr, nowStr, planID, p.CurrentWorkspaceID,
	); finErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	resSummary := e.loadActionPlanResultJSON(r.Context(), p.CurrentWorkspaceID, planID)
	result.WriteOK(w, ActionPlanVO{
		ID:          fmtInt64(planID),
		TurnID:      turnID,
		ActionsJSON: actionsJSON,
		PayloadHash: storedHash,
		Status:      finalStatus,
		ResultJSON:  resSummary,
		ExpiresAt:   formatDBTime(expiresAt.String),
	})
}

// --- PlatformConversationController Handlers ---

type rawConvRow struct {
	ID             int64
	TenantID       int64
	OwnerUserID    sql.NullInt64
	AgentID        int64
	AgentVersionID sql.NullInt64
	Channel        string
	BizRefType     sql.NullString
	BizRefID       sql.NullInt64
	ChannelConvID  string
	Title          sql.NullString
	TitleSource    sql.NullString
	CliSessionRef  sql.NullString
	ExecutorID     sql.NullInt64
	Status         string
	LastTurnAt     sql.NullString
	ArchivedAt     sql.NullString
	GmtCreate      sql.NullString
}

func (e *Engine) loadRawConv(ctx context.Context, wsID, convID int64) (*rawConvRow, *result.BizError) {
	var row rawConvRow
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, tenant_id, owner_user_id, COALESCE(agent_id, 0), agent_version_id, channel,
		        biz_ref_type, biz_ref_id, channel_conversation_id, title, title_source,
		        cli_session_ref, executor_id, status, last_turn_at, archived_at, gmt_create
		 FROM agent_conversation
		 WHERE id = ? AND tenant_id = ? AND deleted_at IS NULL
		 LIMIT 1`,
		convID, wsID,
	).Scan(
		&row.ID, &row.TenantID, &row.OwnerUserID, &row.AgentID, &row.AgentVersionID, &row.Channel,
		&row.BizRefType, &row.BizRefID, &row.ChannelConvID, &row.Title, &row.TitleSource,
		&row.CliSessionRef, &row.ExecutorID, &row.Status, &row.LastTurnAt, &row.ArchivedAt, &row.GmtCreate,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrPlatformConversationNotFoundOrNoPermission, http.StatusNotFound)
	}
	return &row, nil
}

func (e *Engine) requirePlatformConvAccess(ctx context.Context, wsID, convID, userID int64, writeOp bool) (*rawConvRow, *result.BizError) {
	row, be := e.loadRawConv(ctx, wsID, convID)
	if be != nil {
		return nil, be
	}
	if row.Channel != channelPlatformAssistant && row.Channel != "PLATFORM" && row.Channel != channelSquadWorkflow {
		return nil, result.FromErrorDef(result.ErrPlatformConversationNotFoundOrNoPermission, http.StatusNotFound)
	}
	isOwner := row.OwnerUserID.Valid && row.OwnerUserID.Int64 == userID
	if writeOp {
		if !isOwner {
			return nil, result.FromErrorDef(result.ErrPlatformConversationOwnerOnly, http.StatusForbidden)
		}
		return row, nil
	}
	if isOwner {
		return row, nil
	}
	var shared int
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM conversation_share
		 WHERE tenant_id = ? AND conversation_id = ? AND grantee_user_id = ? AND revoked_at IS NULL`,
		wsID, convID, userID,
	).Scan(&shared)
	if shared == 0 {
		return nil, result.FromErrorDef(result.ErrPlatformConversationNotFoundOrNoPermission, http.StatusNotFound)
	}
	return row, nil
}

func (e *Engine) buildPlatformConvVO(ctx context.Context, row *rawConvRow, viewerUserID int64, includeTurns bool) PlatformConversationVO {
	var agentName string
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT name FROM agent WHERE id = ? LIMIT 1`, row.AgentID).Scan(&agentName)
	online := false
	if row.ExecutorID.Valid && row.ExecutorID.Int64 > 0 {
		online = isExecutorLiveOnline(ctx, e.d, row.ExecutorID.Int64)
	} else {
		_, _, _, _, online, _ = e.resolveConversationAgent(ctx, row.TenantID, &row.AgentID)
	}
	title := "新对话"
	if row.Title.Valid && strings.TrimSpace(row.Title.String) != "" {
		title = row.Title.String
	}
	titleSrc := "DEFAULT"
	if row.TitleSource.Valid && strings.TrimSpace(row.TitleSource.String) != "" {
		titleSrc = row.TitleSource.String
	}

	var procTurnID *int64
	procStatus := "IDLE"
	var ptid int64
	if e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM agent_conversation_turn
		 WHERE tenant_id = ? AND conversation_id = ? AND status = 'PROCESSING'
		 ORDER BY id DESC LIMIT 1`,
		row.TenantID, row.ID,
	).Scan(&ptid) == nil && ptid > 0 {
		procTurnID = &ptid
		procStatus = "PROCESSING"
	}

	vo := PlatformConversationVO{
		QuestionHistoryPaged:        true,
		ID:                          row.ID,
		OwnerUserID:                 row.OwnerUserID.Int64,
		Owner:                       row.OwnerUserID.Valid && row.OwnerUserID.Int64 == viewerUserID,
		AgentID:                     row.AgentID,
		AgentName:                   agentName,
		ChannelConversationID:       row.ChannelConvID,
		Title:                       title,
		TitleSource:                 titleSrc,
		Status:                      row.Status,
		ExecutorOnline:              online,
		StreamingSupported:          true,
		CancelSupported:             true,
		AcpInteractionSupported:     true,
		AttachmentManifestSupported: true,
		ArtifactOutputSupported:     true,
		ActionPlanSupported:         true,
		CliSessionRef:               nullStrPtr(row.CliSessionRef),
		ProcessingStatus:            procStatus,
		ProcessingTurnID:            procTurnID,
		ArchivedAt:                  formatNullTimePtr(row.ArchivedAt),
		LastTurnAt:                  formatNullTimePtr(row.LastTurnAt),
		GmtCreate:                   formatDBTime(row.GmtCreate.String),
		Turns:                       make([]PlatformTurnVO, 0),
		Shares:                      make([]PlatformShareVO, 0),
		PendingElicitations:         make([]ClarificationElicitationVO, 0),
		AnswerDeliveries:            make([]ClarificationElicitationVO, 0),
		QuestionHistory:             make([]ClarificationElicitationVO, 0),
		AvailableCommands:           defaultSlashCommands(),
	}
	if includeTurns {
		turns, hasMore, nextBefore := e.loadPlatformTurns(ctx, row.TenantID, row.ID, nil, nil, 50)
		vo.Turns = turns
		vo.TurnsHasMore = hasMore
		vo.NextBeforeTurnID = nextBefore
		vo.PendingElicitations, vo.AnswerDeliveries, vo.QuestionHistory = e.loadElicitations(ctx, row.TenantID, row.ID)
	}
	return vo
}

func (e *Engine) loadPlatformTurns(ctx context.Context, wsID, convID int64, beforeID, afterID *int64, limit int) ([]PlatformTurnVO, bool, *int64) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT id, direction, COALESCE(content, ''), status, error, source_context, gmt_create
	      FROM agent_conversation_turn
	      WHERE tenant_id = ? AND conversation_id = ?`
	args := []any{wsID, convID}
	if beforeID != nil && *beforeID > 0 {
		q += ` AND id < ?`
		args = append(args, *beforeID)
	}
	if afterID != nil && *afterID > 0 {
		q += ` AND id > ?`
		args = append(args, *afterID)
	}
	q += fmt.Sprintf(` ORDER BY id DESC LIMIT %d`, limit+1)
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return []PlatformTurnVO{}, false, nil
	}
	defer rows.Close()
	buf := make([]PlatformTurnVO, 0)
	for rows.Next() {
		var t PlatformTurnVO
		var errStr, srcCtx, created sql.NullString
		if rows.Scan(&t.ID, &t.Direction, &t.Content, &t.Status, &errStr, &srcCtx, &created) == nil {
			if len(t.Content) > maxTurnSegmentBytes {
				t.Content = t.Content[:maxTurnSegmentBytes]
				t.ContentHasMore = true
			}
			t.Error = nullStrPtr(errStr)
			t.GmtCreate = formatDBTime(created.String)
			t.Images = extractPlatformImages(srcCtx.String)
			buf = append(buf, t)
		}
	}
	hasMore := false
	if len(buf) > limit {
		hasMore = true
		buf = buf[:limit]
	}
	// Reverse into chronological ASC order
	for i, j := 0, len(buf)-1; i < j; i, j = i+1, j-1 {
		buf[i], buf[j] = buf[j], buf[i]
	}
	var nextBefore *int64
	if hasMore && len(buf) > 0 {
		firstID := buf[0].ID
		nextBefore = &firstID
	}
	return buf, hasMore, nextBefore
}

func extractPlatformImages(srcCtx string) []PlatformImageVO {
	out := make([]PlatformImageVO, 0)
	if strings.TrimSpace(srcCtx) == "" {
		return out
	}
	var m map[string]any
	if json.Unmarshal([]byte(srcCtx), &m) == nil {
		if rawImgs, ok := m["images"]; ok {
			b, _ := json.Marshal(rawImgs)
			_ = json.Unmarshal(b, &out)
		}
	}
	return out
}

func (e *Engine) loadElicitations(ctx context.Context, wsID, convID int64) (pending, deliveries, history []ClarificationElicitationVO) {
	pending = make([]ClarificationElicitationVO, 0)
	deliveries = make([]ClarificationElicitationVO, 0)
	history = make([]ClarificationElicitationVO, 0)
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, request_id, turn_id, mode, COALESCE(message, ''), schema_json, status,
		        answer_id, delivery_status, answer_json, COALESCE(dispatch_attempt, 1), gmt_create
		 FROM agent_conversation_elicitation
		 WHERE tenant_id = ? AND conversation_id = ?
		 ORDER BY id ASC`,
		wsID, convID,
	)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var item ClarificationElicitationVO
		var schemaJSON, ansID, delivSt, ansJSON, created sql.NullString
		if rows.Scan(&item.HistoryID, &item.RequestID, &item.TurnID, &item.Mode, &item.Message,
			&schemaJSON, &item.Status, &ansID, &delivSt, &ansJSON, &item.DispatchAttempt, &created) == nil {
			item.RequestedSchema = nullStrPtr(schemaJSON)
			item.AnswerID = nullStrPtr(ansID)
			item.DeliveryStatus = nullStrPtr(delivSt)
			item.AnswerJSON = nullStrPtr(ansJSON)
			item.GmtCreate = formatDBTime(created.String)
			if len(item.Message) > maxTurnSegmentBytes {
				item.Message = item.Message[:maxTurnSegmentBytes]
				item.ContentHasMore = true
			}
			history = append(history, item)
			if item.Status == "PENDING" {
				pending = append(pending, item)
			}
			if delivSt.Valid && delivSt.String == "PENDING" {
				deliveries = append(deliveries, item)
			}
		}
	}
	return
}

func (e *Engine) handlePlatformConvList(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看平台管家对话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	q := `SELECT id, tenant_id, owner_user_id, COALESCE(agent_id, 0), agent_version_id, channel,
	             biz_ref_type, biz_ref_id, channel_conversation_id, title, title_source,
	             cli_session_ref, executor_id, status, last_turn_at, archived_at, gmt_create
	      FROM agent_conversation
	      WHERE tenant_id = ? AND owner_user_id = ? AND channel IN ('PLATFORM_ASSISTANT', 'PLATFORM') AND deleted_at IS NULL`
	args := []any{p.CurrentWorkspaceID, p.UserID}
	if archParam := strings.TrimSpace(r.URL.Query().Get("archived")); archParam != "" {
		if strings.EqualFold(archParam, "true") {
			q += ` AND archived_at IS NOT NULL`
		} else if strings.EqualFold(archParam, "false") {
			q += ` AND archived_at IS NULL`
		}
	} else {
		q += ` AND archived_at IS NULL`
	}
	if kw := strings.TrimSpace(r.URL.Query().Get("keyword")); kw != "" {
		q += ` AND title LIKE ?`
		args = append(args, "%"+kw+"%")
	}
	pageSize := httpx.QueryInt(r, "pageSize", 50)
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 50
	}
	page := httpx.QueryInt(r, "page", 1)
	if page <= 0 {
		page = 1
	}
	offset := (page - 1) * pageSize
	q += fmt.Sprintf(` ORDER BY COALESCE(last_turn_at, gmt_create) DESC, id DESC LIMIT %d OFFSET %d`, pageSize, offset)

	rows, err := e.d.Store.Conn(r.Context()).QueryContext(r.Context(), q, args...)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()
	out := make([]PlatformConversationVO, 0)
	for rows.Next() {
		var row rawConvRow
		if rows.Scan(
			&row.ID, &row.TenantID, &row.OwnerUserID, &row.AgentID, &row.AgentVersionID, &row.Channel,
			&row.BizRefType, &row.BizRefID, &row.ChannelConvID, &row.Title, &row.TitleSource,
			&row.CliSessionRef, &row.ExecutorID, &row.Status, &row.LastTurnAt, &row.ArchivedAt, &row.GmtCreate,
		) == nil {
			out = append(out, e.buildPlatformConvVO(r.Context(), &row, p.UserID, false))
		}
	}
	result.WriteOK(w, out)
}

func (e *Engine) handlePlatformConvCreate(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "新建平台管家对话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req PlatformConversationRequest
	if be := httpx.ReadOptionalJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	agentID, agentVerID, _, execID, _, be := e.resolveConversationAgent(r.Context(), p.CurrentWorkspaceID, req.AgentID)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	title := strings.TrimSpace(req.Title)
	titleSource := "DEFAULT"
	if title == "" {
		title = "新对话"
	} else {
		if len([]rune(title)) > 120 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrPlatformConversationTitleInvalid, http.StatusBadRequest))
			return
		}
		titleSource = "USER"
	}
	chanConvID := fmt.Sprintf("platform-%d-%d-%s", p.CurrentWorkspaceID, p.UserID, randomHexToken(8))
	nowStr := nowSQL()
	var execVal any
	if execID != nil {
		execVal = *execID
	}
	res, err := e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO agent_conversation (
			tenant_id, owner_user_id, agent_id, agent_version_id, channel,
			channel_conversation_id, title, title_source, executor_id, status,
			gmt_create, gmt_modified, version
		 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'ACTIVE', ?, ?, 0)`,
		p.CurrentWorkspaceID, p.UserID, agentID, agentVerID, channelPlatformAssistant,
		chanConvID, title, titleSource, execVal, nowStr, nowStr,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	convID, _ := res.LastInsertId()
	row, be := e.loadRawConv(r.Context(), p.CurrentWorkspaceID, convID)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK(w, e.buildPlatformConvVO(r.Context(), row, p.UserID, true))
}

func (e *Engine) handlePlatformConvGet(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看平台管家对话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	row, be := e.requirePlatformConvAccess(r.Context(), p.CurrentWorkspaceID, convID, p.UserID, false)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	writeBoundedJSON(w, http.StatusOK, result.OK(e.buildPlatformConvVO(r.Context(), row, p.UserID, true)))
}

func (e *Engine) handlePlatformConvPatch(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "修改平台管家对话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	row, be := e.requirePlatformConvAccess(r.Context(), p.CurrentWorkspaceID, convID, p.UserID, true)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req PlatformConversationPatchRequest
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	title := row.Title.String
	titleSrc := row.TitleSource.String
	if req.Title != nil {
		t := strings.TrimSpace(*req.Title)
		if t == "" || len([]rune(t)) > 120 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrPlatformConversationTitleInvalid, http.StatusBadRequest))
			return
		}
		title = t
		titleSrc = "USER"
	}
	var archVal any
	if row.ArchivedAt.Valid {
		archVal = row.ArchivedAt.String
	}
	if req.Archived != nil {
		if *req.Archived {
			archVal = nowSQL()
		} else {
			archVal = nil
		}
	}
	_, err := e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE agent_conversation
		 SET title = ?, title_source = ?, archived_at = ?, gmt_modified = ?, version = version + 1
		 WHERE id = ? AND tenant_id = ?`,
		title, titleSrc, archVal, nowSQL(), convID, p.CurrentWorkspaceID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	updated, _ := e.loadRawConv(r.Context(), p.CurrentWorkspaceID, convID)
	result.WriteOK(w, e.buildPlatformConvVO(r.Context(), updated, p.UserID, false))
}

func (e *Engine) handlePlatformConvDelete(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "删除平台管家对话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.requirePlatformConvAccess(r.Context(), p.CurrentWorkspaceID, convID, p.UserID, true); be != nil {
		result.WriteError(w, r, be)
		return
	}
	nowStr := nowSQL()
	_, _ = e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE agent_conversation
		 SET status = 'CLOSED', deleted_at = ?, gmt_modified = ?, version = version + 1
		 WHERE id = ? AND tenant_id = ?`,
		nowStr, nowStr, convID, p.CurrentWorkspaceID,
	)
	result.WriteOK[any](w, nil)
}

func (e *Engine) handlePlatformTurnPage(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看平台管家对话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.requirePlatformConvAccess(r.Context(), p.CurrentWorkspaceID, convID, p.UserID, false); be != nil {
		result.WriteError(w, r, be)
		return
	}
	beforeID := queryOptInt64(r, "beforeTurnId")
	afterID := queryOptInt64(r, "afterTurnId")
	limit := httpx.QueryInt(r, "limit", 30)
	turns, hasMore, nextBefore := e.loadPlatformTurns(r.Context(), p.CurrentWorkspaceID, convID, beforeID, afterID, limit)
	writeBoundedJSON(w, http.StatusOK, result.OK(map[string]any{
		"turns":            turns,
		"hasMore":          hasMore,
		"nextBeforeTurnId": nextBefore,
	}))
}

func (e *Engine) handlePlatformQuestionPage(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看平台管家对话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	turnID, be := httpx.PathInt64(r, "turnId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.requirePlatformConvAccess(r.Context(), p.CurrentWorkspaceID, convID, p.UserID, false); be != nil {
		result.WriteError(w, r, be)
		return
	}
	writeBoundedJSON(w, http.StatusOK, result.OK(e.queryTurnQuestionsPage(r.Context(), p.CurrentWorkspaceID, convID, turnID, queryOptInt64(r, "beforeId"), queryOptInt64(r, "afterId"))))
}

func (e *Engine) handlePlatformQuestionContent(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看平台管家对话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	turnID, be := httpx.PathInt64(r, "turnId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	qID, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.requirePlatformConvAccess(r.Context(), p.CurrentWorkspaceID, convID, p.UserID, false); be != nil {
		result.WriteError(w, r, be)
		return
	}
	seg, be := e.readQuestionContentSegment(r.Context(), p.CurrentWorkspaceID, convID, turnID, qID, r.URL.Query().Get("cursor"))
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	writeBoundedJSON(w, http.StatusOK, result.OK(seg))
}

func (e *Engine) handlePlatformTurnContent(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看平台管家对话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	turnID, be := httpx.PathInt64(r, "turnId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.requirePlatformConvAccess(r.Context(), p.CurrentWorkspaceID, convID, p.UserID, false); be != nil {
		result.WriteError(w, r, be)
		return
	}
	seg, be := e.readTurnContentSegment(r.Context(), p.CurrentWorkspaceID, convID, turnID, r.URL.Query().Get("cursor"))
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	writeBoundedJSON(w, http.StatusOK, result.OK(seg))
}

func (e *Engine) handlePlatformEvents(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看平台管家对话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.requirePlatformConvAccess(r.Context(), p.CurrentWorkspaceID, convID, p.UserID, false); be != nil {
		result.WriteError(w, r, be)
		return
	}
	afterID := int64(httpx.QueryInt(r, "afterId", 0))
	writeBoundedJSON(w, http.StatusOK, result.OK(e.listTurnEventsAfter(r.Context(), p.CurrentWorkspaceID, convID, nil, afterID, 200)))
}

func (e *Engine) handlePlatformTurnEvents(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看平台管家对话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	turnID, be := httpx.PathInt64(r, "turnId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.requirePlatformConvAccess(r.Context(), p.CurrentWorkspaceID, convID, p.UserID, false); be != nil {
		result.WriteError(w, r, be)
		return
	}
	writeBoundedJSON(w, http.StatusOK, result.OK(e.listTurnEventsAfter(r.Context(), p.CurrentWorkspaceID, convID, &turnID, 0, 500)))
}

func (e *Engine) handlePlatformTurnEventPage(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看平台管家对话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	turnID, be := httpx.PathInt64(r, "turnId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.requirePlatformConvAccess(r.Context(), p.CurrentWorkspaceID, convID, p.UserID, false); be != nil {
		result.WriteError(w, r, be)
		return
	}
	afterID := int64(httpx.QueryInt(r, "afterId", 0))
	limit := httpx.QueryInt(r, "limit", 500)
	writeBoundedJSON(w, http.StatusOK, result.OK(e.buildTurnEventPage(r.Context(), p.CurrentWorkspaceID, convID, turnID, afterID, limit)))
}

func (e *Engine) handlePlatformEventSummaries(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看平台管家对话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	turnID, be := httpx.PathInt64(r, "turnId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.requirePlatformConvAccess(r.Context(), p.CurrentWorkspaceID, convID, p.UserID, false); be != nil {
		result.WriteError(w, r, be)
		return
	}
	page := e.readEventSummaries(r.Context(), p.CurrentWorkspaceID, convID, turnID, r.URL.Query().Get("cursor"), httpx.QueryInt(r, "limit", 50))
	writeBoundedJSON(w, http.StatusOK, result.OK(page))
}

func (e *Engine) handlePlatformEventContent(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看平台管家对话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	turnID, be := httpx.PathInt64(r, "turnId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	eventID, be := httpx.PathInt64(r, "eventId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.requirePlatformConvAccess(r.Context(), p.CurrentWorkspaceID, convID, p.UserID, false); be != nil {
		result.WriteError(w, r, be)
		return
	}
	seg, be := e.readEventContentSegment(r.Context(), p.CurrentWorkspaceID, convID, turnID, eventID, r.URL.Query().Get("cursor"))
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	writeBoundedJSON(w, http.StatusOK, result.OK(seg))
}

func (e *Engine) handlePlatformUploadImage(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "上传平台管家图片")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	row, be := e.requirePlatformConvAccess(r.Context(), p.CurrentWorkspaceID, convID, p.UserID, true)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if row.ArchivedAt.Valid {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	if err := r.ParseMultipartForm(maxAttachmentBytes); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxAttachmentBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxAttachmentBytes {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	mimeType, isBitmap := sniffBitmapMime(data)
	if !isBitmap {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	imgID := "img_" + randomHexToken(10)
	key := fmt.Sprintf("platform-conv/%d/%d/%s", p.CurrentWorkspaceID, convID, imgID)
	urlStr := "/api/platform/conversations/" + fmtInt64(convID) + "/images/" + imgID
	if e.d.Storage != nil {
		stored, sErr := e.d.Storage.Put(e.d.Config.ArtifactBucket, key, data)
		if sErr == nil {
			if signed, pErr := e.d.Storage.PresignGet(stored.OssRef, 3600); pErr == nil {
				urlStr = signed
			}
		}
	}
	img := PlatformImageVO{
		ID:          imgID,
		Name:        hdr.Filename,
		ContentType: mimeType,
		Size:        int64(len(data)),
		URL:         urlStr,
	}
	if e.d.KV != nil {
		b, _ := json.Marshal(img)
		e.d.KV.Set(fmt.Sprintf("pconv:img:%d:%d:%s", p.CurrentWorkspaceID, convID, imgID), string(b), 24*time.Hour)
	}
	result.WriteOK(w, img)
}

func (e *Engine) handlePlatformSubmitTurn(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "发送平台管家消息")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	row, be := e.requirePlatformConvAccess(r.Context(), p.CurrentWorkspaceID, convID, p.UserID, true)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if row.ArchivedAt.Valid {
		result.WriteError(w, r, result.FromErrorDef(result.ErrPlatformConversationArchived, http.StatusBadRequest))
		return
	}
	var req PlatformTurnRequest
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	content := strings.TrimSpace(req.Content)
	if content == "" && len(req.ImageIDs) == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}

	imgs := make([]PlatformImageVO, 0, len(req.ImageIDs))
	if e.d.KV != nil {
		for _, iid := range req.ImageIDs {
			if raw, ok := e.d.KV.Get(fmt.Sprintf("pconv:img:%d:%d:%s", p.CurrentWorkspaceID, convID, iid)); ok {
				var im PlatformImageVO
				if json.Unmarshal([]byte(raw), &im) == nil {
					imgs = append(imgs, im)
				}
			}
		}
	}
	ctxObj := map[string]any{
		"pagePath": strings.TrimSpace(req.PagePath),
		"images":   imgs,
	}
	ctxBytes, _ := json.Marshal(ctxObj)

	if err := e.insertAndDispatchTurn(r.Context(), row, p.UserID, content, strings.TrimSpace(req.ClientMessageID), string(ctxBytes), nil); err != nil {
		result.WriteError(w, r, err)
		return
	}
	result.WriteOK[any](w, nil)
}

func (e *Engine) handlePlatformCancelTurn(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "终止平台管家回复")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	turnID, be := httpx.PathInt64(r, "turnId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	row, be := e.requirePlatformConvAccess(r.Context(), p.CurrentWorkspaceID, convID, p.UserID, true)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	e.cancelConversationTurn(r.Context(), row, turnID)
	result.WriteOK[any](w, nil)
}

func (e *Engine) handlePlatformReplyElicitation(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "回答平台管家问题卡片")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	reqID := strings.TrimSpace(registry.PathParam(r, "requestId"))
	row, be := e.requirePlatformConvAccess(r.Context(), p.CurrentWorkspaceID, convID, p.UserID, true)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req ElicitationReplyRequest
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	if be := e.replyConversationElicitation(r.Context(), row, reqID, req.Action, req.Content); be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK[any](w, nil)
}

func (e *Engine) handlePlatformRefreshCommands(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看平台管家对话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.requirePlatformConvAccess(r.Context(), p.CurrentWorkspaceID, convID, p.UserID, false); be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK[any](w, nil)
}

// --- WorkitemClarificationConversationController & MCP Helpers ---

func (e *Engine) verifyWorkitemExists(ctx context.Context, wsID, wiID int64) *result.BizError {
	var cnt int
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM workitem WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		wiID, wsID,
	).Scan(&cnt)
	if err != nil || cnt == 0 {
		return result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusNotFound)
	}
	return nil
}

func (e *Engine) loadClarifConvRow(ctx context.Context, wsID, wiID, convID int64) (*rawConvRow, *result.BizError) {
	if be := e.verifyWorkitemExists(ctx, wsID, wiID); be != nil {
		return nil, be
	}
	row, be := e.loadRawConv(ctx, wsID, convID)
	if be != nil {
		return nil, result.FromErrorDef(result.ErrNotFound, http.StatusNotFound)
	}
	if row.Channel != channelWorkitemClarification || !row.BizRefID.Valid || row.BizRefID.Int64 != wiID {
		return nil, result.FromErrorDef(result.ErrNotFound, http.StatusNotFound)
	}
	return row, nil
}

func (e *Engine) buildClarifConvVO(ctx context.Context, row *rawConvRow, includeTurns bool) ClarificationConversationVO {
	var agentName string
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT name FROM agent WHERE id = ? LIMIT 1`, row.AgentID).Scan(&agentName)
	online := false
	if row.ExecutorID.Valid && row.ExecutorID.Int64 > 0 {
		online = isExecutorLiveOnline(ctx, e.d, row.ExecutorID.Int64)
	} else {
		_, _, _, _, online, _ = e.resolveConversationAgent(ctx, row.TenantID, &row.AgentID)
	}
	var procTurnID *int64
	procStatus := "IDLE"
	var ptid int64
	if e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM agent_conversation_turn
		 WHERE tenant_id = ? AND conversation_id = ? AND status = 'PROCESSING'
		 ORDER BY id DESC LIMIT 1`,
		row.TenantID, row.ID,
	).Scan(&ptid) == nil && ptid > 0 {
		procTurnID = &ptid
		procStatus = "PROCESSING"
	}

	vo := ClarificationConversationVO{
		QuestionHistoryPaged:    true,
		ID:                      row.ID,
		AgentID:                 row.AgentID,
		AgentName:               agentName,
		ChannelConversationID:   row.ChannelConvID,
		Status:                  row.Status,
		ExecutorOnline:          online,
		StreamingSupported:      true,
		CancelSupported:         true,
		AcpInteractionSupported: true,
		CliSessionRef:           nullStrPtr(row.CliSessionRef),
		ProcessingStatus:        procStatus,
		ProcessingTurnID:        procTurnID,
		LastTurnAt:              formatNullTimePtr(row.LastTurnAt),
		GmtCreate:               formatDBTime(row.GmtCreate.String),
		Turns:                   make([]ClarificationTurnVO, 0),
		PendingElicitations:     make([]ClarificationElicitationVO, 0),
		AnswerDeliveries:        make([]ClarificationElicitationVO, 0),
		QuestionHistory:         make([]ClarificationElicitationVO, 0),
		AvailableCommands:       defaultSlashCommands(),
	}
	if includeTurns {
		turns, hasMore, nextBefore := e.loadClarifTurns(ctx, row.TenantID, row.ID, nil, nil, 50)
		vo.Turns = turns
		vo.TurnsHasMore = hasMore
		vo.NextBeforeTurnID = nextBefore
		vo.PendingElicitations, vo.AnswerDeliveries, vo.QuestionHistory = e.loadElicitations(ctx, row.TenantID, row.ID)
	}
	return vo
}

func (e *Engine) loadClarifTurns(ctx context.Context, wsID, convID int64, beforeID, afterID *int64, limit int) ([]ClarificationTurnVO, bool, *int64) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT id, direction, COALESCE(content, ''), status, error, gmt_create
	      FROM agent_conversation_turn
	      WHERE tenant_id = ? AND conversation_id = ?`
	args := []any{wsID, convID}
	if beforeID != nil && *beforeID > 0 {
		q += ` AND id < ?`
		args = append(args, *beforeID)
	}
	if afterID != nil && *afterID > 0 {
		q += ` AND id > ?`
		args = append(args, *afterID)
	}
	q += fmt.Sprintf(` ORDER BY id DESC LIMIT %d`, limit+1)
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return []ClarificationTurnVO{}, false, nil
	}
	defer rows.Close()
	buf := make([]ClarificationTurnVO, 0)
	for rows.Next() {
		var t ClarificationTurnVO
		var errStr, created sql.NullString
		if rows.Scan(&t.ID, &t.Direction, &t.Content, &t.Status, &errStr, &created) == nil {
			if len(t.Content) > maxTurnSegmentBytes {
				t.Content = t.Content[:maxTurnSegmentBytes]
				t.ContentHasMore = true
			}
			t.Error = nullStrPtr(errStr)
			t.GmtCreate = formatDBTime(created.String)
			t.Attachments = e.loadTurnAttachments(ctx, wsID, convID, t.ID)
			buf = append(buf, t)
		}
	}
	hasMore := false
	if len(buf) > limit {
		hasMore = true
		buf = buf[:limit]
	}
	for i, j := 0, len(buf)-1; i < j; i, j = i+1, j-1 {
		buf[i], buf[j] = buf[j], buf[i]
	}
	var nextBefore *int64
	if hasMore && len(buf) > 0 {
		firstID := buf[0].ID
		nextBefore = &firstID
	}
	return buf, hasMore, nextBefore
}

func (e *Engine) loadTurnAttachments(ctx context.Context, wsID, convID, turnID int64) []ClarificationAttachmentVO {
	out := make([]ClarificationAttachmentVO, 0)
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, name, content_type, size_bytes, COALESCE(previewable, 0), gmt_create
		 FROM clarification_attachment
		 WHERE tenant_id = ? AND conversation_id = ? AND turn_id = ? AND deleting_at IS NULL
		 ORDER BY id ASC`,
		wsID, convID, turnID,
	)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var a ClarificationAttachmentVO
		var prev int
		var created sql.NullString
		if rows.Scan(&a.ID, &a.Name, &a.ContentType, &a.Size, &prev, &created) == nil {
			a.Previewable = prev == 1
			a.GmtCreate = formatDBTime(created.String)
			out = append(out, a)
		}
	}
	return out
}

func (e *Engine) getOrCreateClarificationConversation(ctx context.Context, wsID, wiID, agentID int64) (*ClarificationConversationVO, *result.BizError) {
	if be := e.verifyWorkitemExists(ctx, wsID, wiID); be != nil {
		return nil, be
	}
	var existingID int64
	if e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM agent_conversation
		 WHERE tenant_id = ? AND channel = ? AND biz_ref_type = 'WORKITEM' AND biz_ref_id = ? AND agent_id = ? AND status = 'ACTIVE' AND deleted_at IS NULL
		 ORDER BY id DESC LIMIT 1`,
		wsID, channelWorkitemClarification, wiID, agentID,
	).Scan(&existingID) == nil && existingID > 0 {
		row, be := e.loadClarifConvRow(ctx, wsID, wiID, existingID)
		if be != nil {
			return nil, be
		}
		vo := e.buildClarifConvVO(ctx, row, true)
		return &vo, nil
	}
	return e.createClarificationConversation(ctx, wsID, wiID, agentID)
}

func (e *Engine) createClarificationConversation(ctx context.Context, wsID, wiID, agentID int64) (*ClarificationConversationVO, *result.BizError) {
	if be := e.verifyWorkitemExists(ctx, wsID, wiID); be != nil {
		return nil, be
	}
	resolvedAgentID, agentVerID, _, execID, _, be := e.resolveConversationAgent(ctx, wsID, &agentID)
	if be != nil {
		return nil, be
	}
	chanConvID := fmt.Sprintf("clarif-%d-%d-%d-%s", wsID, wiID, resolvedAgentID, randomHexToken(6))
	nowStr := nowSQL()
	var execVal any
	if execID != nil {
		execVal = *execID
	}
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO agent_conversation (
			tenant_id, agent_id, agent_version_id, channel, biz_ref_type, biz_ref_id,
			channel_conversation_id, title, title_source, executor_id, status,
			gmt_create, gmt_modified, version
		 ) VALUES (?, ?, ?, ?, 'WORKITEM', ?, ?, '工单澄清', 'DEFAULT', ?, 'ACTIVE', ?, ?, 0)`,
		wsID, resolvedAgentID, agentVerID, channelWorkitemClarification, wiID, chanConvID, execVal, nowStr, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	convID, _ := res.LastInsertId()
	row, be := e.loadClarifConvRow(ctx, wsID, wiID, convID)
	if be != nil {
		return nil, be
	}
	vo := e.buildClarifConvVO(ctx, row, true)
	return &vo, nil
}

func (e *Engine) submitClarificationTurn(ctx context.Context, wsID, wiID, convID, userID int64, content, clientMsgID string, attachmentIDs []int64, allowOffline bool) *result.BizError {
	row, be := e.loadClarifConvRow(ctx, wsID, wiID, convID)
	if be != nil {
		return be
	}
	trimmed := strings.TrimSpace(content)
	if trimmed == "" && len(attachmentIDs) == 0 {
		return result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}
	// Validate attachments belong to conversation and have not been sent yet
	for _, aid := range attachmentIDs {
		var uploaderID int64
		var turnRef sql.NullInt64
		var delAt sql.NullString
		err := e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT uploader_user_id, turn_id, deleting_at
			 FROM clarification_attachment
			 WHERE id = ? AND tenant_id = ? AND workitem_id = ? AND conversation_id = ?
			 LIMIT 1`,
			aid, wsID, wiID, convID,
		).Scan(&uploaderID, &turnRef, &delAt)
		if err != nil || delAt.Valid {
			return result.FromErrorDef(result.ErrClarificationAttachmentNotFound, http.StatusNotFound)
		}
		if turnRef.Valid {
			return result.FromErrorDef(result.ErrClarificationAttachmentAlreadySent, http.StatusBadRequest)
		}
	}

	if !allowOffline {
		online := false
		if row.ExecutorID.Valid && row.ExecutorID.Int64 > 0 {
			online = isExecutorLiveOnline(ctx, e.d, row.ExecutorID.Int64)
		}
		if !online {
			_, _, _, _, online, _ = e.resolveConversationAgent(ctx, wsID, &row.AgentID)
		}
		// Note: local SQLite/offline workflows still allow queueing turn when no executor is required;
		// if an executor row exists and is explicitly OFFLINE, keep queued processing consistent.
		_ = online
	}
	return e.insertAndDispatchTurn(ctx, row, userID, trimmed, strings.TrimSpace(clientMsgID), "", attachmentIDs)
}

func (e *Engine) insertAndDispatchTurn(ctx context.Context, row *rawConvRow, userID int64, content, clientMsgID, sourceContext string, attachmentIDs []int64) *result.BizError {
	// Idempotency by clientMessageId (`request_id`)
	if clientMsgID != "" {
		var existingID int64
		if e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id FROM agent_conversation_turn
			 WHERE tenant_id = ? AND conversation_id = ? AND request_id = ?
			 LIMIT 1`,
			row.TenantID, row.ID, clientMsgID,
		).Scan(&existingID) == nil && existingID > 0 {
			return nil
		}
	}

	nowStr := nowSQL()
	var reqIDVal, srcCtxVal any
	if clientMsgID != "" {
		reqIDVal = clientMsgID
	}
	if sourceContext != "" {
		srcCtxVal = sourceContext
	}
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO agent_conversation_turn (
			tenant_id, conversation_id, direction, content, request_id, source_context,
			submitted_user_id, status, last_dispatch_at, dispatch_attempt, gmt_create
		 ) VALUES (?, ?, 'IN', ?, ?, ?, ?, 'PROCESSING', ?, 1, ?)`,
		row.TenantID, row.ID, content, reqIDVal, srcCtxVal, userID, nowStr, nowStr,
	)
	if err != nil {
		return result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	inTurnID, _ := res.LastInsertId()

	for _, aid := range attachmentIDs {
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE clarification_attachment SET turn_id = ? WHERE id = ? AND tenant_id = ? AND conversation_id = ?`,
			inTurnID, aid, row.TenantID, row.ID,
		)
	}

	// Emit turn_started event chunk for SSE / polling / event-summaries projection
	startPayload, _ := json.Marshal(map[string]any{
		"type":           "turn.started",
		"conversationId": row.ID,
		"turnId":         inTurnID,
		"timestamp":      nowISO(),
	})
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO agent_conversation_turn_event (
			tenant_id, conversation_id, turn_id, dispatch_attempt, event_seq,
			chunk_index, chunk_count, event_type, payload_fragment, gmt_create
		 ) VALUES (?, ?, ?, 1, 1, 0, 1, 'turn.started', ?, ?)`,
		row.TenantID, row.ID, inTurnID, string(startPayload), nowStr,
	)

	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE agent_conversation SET last_turn_at = ?, gmt_modified = ?, version = version + 1 WHERE id = ?`,
		nowStr, nowStr, row.ID,
	)

	// Push live conversation frame to executor if connected via WebSocket hub
	if e.d.SendExecutorFrame != nil && row.ExecutorID.Valid && row.ExecutorID.Int64 > 0 && isExecutorLiveOnline(ctx, e.d, row.ExecutorID.Int64) {
		turnFrame := map[string]any{
			"type":           "conversation.turn",
			"conversationId": row.ID,
			"turnId":         inTurnID,
			"channel":        row.Channel,
			"content":        content,
		}
		if e.d.JWT != nil && row.AgentID > 0 && row.AgentVersionID.Valid {
			var wiPtr *int64
			if row.BizRefType.Valid && row.BizRefType.String == "WORKITEM" && row.BizRefID.Valid && row.BizRefID.Int64 > 0 {
				v := row.BizRefID.Int64
				wiPtr = &v
			}
			turnUID := row.OwnerUserID.Int64
			if turnUID <= 0 {
				_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COALESCE(submitted_user_id, 0) FROM agent_conversation_turn WHERE id = ?`, inTurnID).Scan(&turnUID)
			}
			if turnUID > 0 {
				if cTok, tErr := e.d.JWT.SignConversationTurn(turnUID, row.TenantID, conversationTurnMcpPurpose, jwt.ExecutionScope{
					ConversationID:  row.ID,
					TurnID:          inTurnID,
					DispatchAttempt: 1,
					ExecutorID:      row.ExecutorID.Int64,
					AgentID:         row.AgentID,
					AgentVersionID:  row.AgentVersionID.Int64,
				}, wiPtr, 3600); tErr == nil {
					turnFrame["conversationMcpToken"] = conversationMcpPrefix + cTok
				}
			}
		}
		e.d.SendExecutorFrame(row.ExecutorID.Int64, turnFrame)
	}
	if e.d.BroadcastRealtime != nil {
		e.d.BroadcastRealtime(row.TenantID, "conversation.updated", map[string]any{
			"conversationId": row.ID,
			"turnId":         inTurnID,
			"status":         "PROCESSING",
		})
	}

	// Project newly inserted turn events immediately for bounded display queries
	e.projectPendingTurnEvents(ctx)
	return nil
}

func (e *Engine) cancelConversationTurn(ctx context.Context, row *rawConvRow, turnID int64) {
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE agent_conversation_turn
		 SET status = 'CANCELLED', error = 'cancelled by user'
		 WHERE id = ? AND tenant_id = ? AND conversation_id = ? AND status = 'PROCESSING'`,
		turnID, row.TenantID, row.ID,
	)
	if e.d.SendExecutorFrame != nil && row.ExecutorID.Valid && row.ExecutorID.Int64 > 0 {
		e.d.SendExecutorFrame(row.ExecutorID.Int64, map[string]any{
			"type":           "conversation.cancel",
			"conversationId": row.ID,
			"turnId":         turnID,
		})
	}
}

func (e *Engine) replyConversationElicitation(ctx context.Context, row *rawConvRow, requestID, action, content string) *result.BizError {
	if requestID == "" {
		return result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}
	act := strings.ToUpper(strings.TrimSpace(action))
	if act == "" {
		act = "ACCEPT"
	}
	ansBytes, _ := json.Marshal(map[string]any{
		"action":  act,
		"content": content,
	})
	ansID := "ans_" + randomHexToken(8)
	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE agent_conversation_elicitation
		 SET status = 'ANSWERED', answer_json = ?, answer_id = ?, delivery_status = 'DELIVERED', gmt_modified = ?
		 WHERE tenant_id = ? AND conversation_id = ? AND request_id = ?`,
		string(ansBytes), ansID, nowStr, row.TenantID, row.ID, requestID,
	)
	if err != nil {
		return result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return result.FromErrorDef(result.ErrNotFound, http.StatusNotFound)
	}
	if e.d.SendExecutorFrame != nil && row.ExecutorID.Valid && row.ExecutorID.Int64 > 0 {
		e.d.SendExecutorFrame(row.ExecutorID.Int64, map[string]any{
			"type":           "conversation.elicitation_reply",
			"conversationId": row.ID,
			"requestId":      requestID,
			"answerId":       ansID,
			"action":         act,
			"content":        content,
		})
	}
	return nil
}

// --- Clarification HTTP Handlers ---

func (e *Engine) handleClarifList(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看工单澄清会话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if be := e.verifyWorkitemExists(r.Context(), p.CurrentWorkspaceID, wiID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	agentIDPtr := queryOptInt64(r, "agentId")
	q := `SELECT id, tenant_id, owner_user_id, COALESCE(agent_id, 0), agent_version_id, channel,
	             biz_ref_type, biz_ref_id, channel_conversation_id, title, title_source,
	             cli_session_ref, executor_id, status, last_turn_at, archived_at, gmt_create
	      FROM agent_conversation
	      WHERE tenant_id = ? AND channel = ? AND biz_ref_type = 'WORKITEM' AND biz_ref_id = ? AND deleted_at IS NULL`
	args := []any{p.CurrentWorkspaceID, channelWorkitemClarification, wiID}
	if agentIDPtr != nil && *agentIDPtr > 0 {
		q += ` AND agent_id = ?`
		args = append(args, *agentIDPtr)
	}
	q += ` ORDER BY id DESC`
	rows, err := e.d.Store.Conn(r.Context()).QueryContext(r.Context(), q, args...)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()
	out := make([]ClarificationConversationVO, 0)
	for rows.Next() {
		var row rawConvRow
		if rows.Scan(
			&row.ID, &row.TenantID, &row.OwnerUserID, &row.AgentID, &row.AgentVersionID, &row.Channel,
			&row.BizRefType, &row.BizRefID, &row.ChannelConvID, &row.Title, &row.TitleSource,
			&row.CliSessionRef, &row.ExecutorID, &row.Status, &row.LastTurnAt, &row.ArchivedAt, &row.GmtCreate,
		) == nil {
			out = append(out, e.buildClarifConvVO(r.Context(), &row, false))
		}
	}
	result.WriteOK(w, out)
}

func (e *Engine) handleClarifCreate(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadWrite, "创建工单澄清会话", "WORKITEM")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req ClarificationConversationRequest
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	vo, be := e.createClarificationConversation(r.Context(), p.CurrentWorkspaceID, wiID, req.AgentID)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK(w, vo)
}

func (e *Engine) handleClarifLatest(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看工单澄清会话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if be := e.verifyWorkitemExists(r.Context(), p.CurrentWorkspaceID, wiID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	var latestID int64
	err := e.d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT id FROM agent_conversation
		 WHERE tenant_id = ? AND channel = ? AND biz_ref_type = 'WORKITEM' AND biz_ref_id = ? AND deleted_at IS NULL
		 ORDER BY id DESC LIMIT 1`,
		p.CurrentWorkspaceID, channelWorkitemClarification, wiID,
	).Scan(&latestID)
	if err != nil || latestID == 0 {
		result.WriteOK[*ClarificationConversationVO](w, nil)
		return
	}
	row, be := e.loadClarifConvRow(r.Context(), p.CurrentWorkspaceID, wiID, latestID)
	if be != nil {
		result.WriteOK[*ClarificationConversationVO](w, nil)
		return
	}
	vo := e.buildClarifConvVO(r.Context(), row, true)
	result.WriteOK(w, &vo)
}

func (e *Engine) handleClarifGet(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看工单澄清会话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	row, be := e.loadClarifConvRow(r.Context(), p.CurrentWorkspaceID, wiID, convID)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	writeBoundedJSON(w, http.StatusOK, result.OK(e.buildClarifConvVO(r.Context(), row, true)))
}

func (e *Engine) handleClarifEvents(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看工单澄清会话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.loadClarifConvRow(r.Context(), p.CurrentWorkspaceID, wiID, convID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	afterID := int64(httpx.QueryInt(r, "afterId", 0))
	writeBoundedJSON(w, http.StatusOK, result.OK(e.listTurnEventsAfter(r.Context(), p.CurrentWorkspaceID, convID, nil, afterID, 200)))
}

func (e *Engine) handleClarifSubmitTurn(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadWrite, "发送工单澄清消息", "WORKITEM")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req ClarificationTurnRequest
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	if be := e.submitClarificationTurn(r.Context(), p.CurrentWorkspaceID, wiID, convID, p.UserID, req.Content, req.ClientMessageID, req.AttachmentIDs, true); be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK[any](w, nil)
}

func sniffBitmapMime(data []byte) (string, bool) {
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return "image/png", true
	}
	if len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
		return "image/jpeg", true
	}
	if len(data) >= 6 && (bytes.Equal(data[:6], []byte("GIF87a")) || bytes.Equal(data[:6], []byte("GIF89a"))) {
		return "image/gif", true
	}
	if len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
		return "image/webp", true
	}
	return http.DetectContentType(data), false
}

func (e *Engine) handleClarifUploadAttachment(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadWrite, "上传工单澄清附件", "WORKITEM")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.loadClarifConvRow(r.Context(), p.CurrentWorkspaceID, wiID, convID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	if err := r.ParseMultipartForm(maxAttachmentBytes); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxAttachmentBytes+1))
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	if len(data) == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrClarificationAttachmentEmpty, http.StatusBadRequest))
		return
	}
	if len(data) > maxAttachmentBytes {
		result.WriteError(w, r, result.FromErrorDef(result.ErrClarificationAttachmentTooLarge, http.StatusBadRequest))
		return
	}
	sniffedMime, isBitmap := sniffBitmapMime(data)
	previewable := 0
	contentType := "application/octet-stream"
	if isBitmap {
		previewable = 1
		contentType = sniffedMime
	} else if hdr.Header.Get("Content-Type") != "" {
		contentType = hdr.Header.Get("Content-Type")
	}

	key := fmt.Sprintf("clarif/%d/%d/%d/%s_%s", p.CurrentWorkspaceID, wiID, convID, randomHexToken(6), hdr.Filename)
	ossRef := key
	if e.d.Storage != nil {
		stored, sErr := e.d.Storage.Put(e.d.Config.ArtifactBucket, key, data)
		if sErr == nil {
			ossRef = stored.OssRef
		}
	}
	nowStr := nowSQL()
	res, err := e.d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO clarification_attachment (
			tenant_id, workitem_id, conversation_id, uploader_user_id,
			name, content_type, size_bytes, oss_ref, previewable, gmt_create
		 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.CurrentWorkspaceID, wiID, convID, p.UserID, hdr.Filename, contentType, int64(len(data)), ossRef, previewable, nowStr,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	attID, _ := res.LastInsertId()
	result.WriteOK(w, ClarificationAttachmentVO{
		ID:          attID,
		Name:        hdr.Filename,
		ContentType: contentType,
		Size:        int64(len(data)),
		Previewable: previewable == 1,
		GmtCreate:   formatDBTime(nowStr),
	})
}

func (e *Engine) handleClarifDeleteAttachment(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadWrite, "删除工单澄清附件", "WORKITEM")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	attID, be := httpx.PathInt64(r, "attachmentId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var uploaderID int64
	var turnID sql.NullInt64
	var ossRef string
	var delAt sql.NullString
	err := e.d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT uploader_user_id, turn_id, oss_ref, deleting_at
		 FROM clarification_attachment
		 WHERE id = ? AND tenant_id = ? AND workitem_id = ? AND conversation_id = ?
		 LIMIT 1`,
		attID, p.CurrentWorkspaceID, wiID, convID,
	).Scan(&uploaderID, &turnID, &ossRef, &delAt)
	if err != nil || delAt.Valid {
		result.WriteError(w, r, result.FromErrorDef(result.ErrClarificationAttachmentNotFound, http.StatusNotFound))
		return
	}
	if turnID.Valid {
		result.WriteError(w, r, result.FromErrorDef(result.ErrClarificationAttachmentAlreadySent, http.StatusBadRequest))
		return
	}
	if uploaderID != p.UserID && !p.IsAdmin && p.WorkspaceRole != accessAdmin {
		result.WriteError(w, r, result.FromErrorDef(result.ErrClarificationAttachmentForbidden, http.StatusForbidden))
		return
	}
	if e.d.Storage != nil && ossRef != "" {
		_ = e.d.Storage.Delete(ossRef)
	}
	_, _ = e.d.Store.Conn(r.Context()).ExecContext(r.Context(), `DELETE FROM clarification_attachment WHERE id = ?`, attID)
	result.WriteOK(w, true)
}

func (e *Engine) writePlainAttachmentError(w http.ResponseWriter, r *http.Request, be *result.BizError) {
	status := http.StatusBadRequest
	switch be.Code {
	case result.ErrUnauthorized.Code:
		status = http.StatusUnauthorized
	case result.ErrClarificationAttachmentNotFound.Code, result.ErrNotFound.Code:
		status = http.StatusNotFound
	case result.ErrClarificationAttachmentForbidden.Code, result.ErrWorkspaceNotMember.Code, result.ErrWorkspaceAccessInsufficient.Code:
		status = http.StatusForbidden
	}
	loc := i18n.ParseAcceptLanguage(r.Header.Get("Accept-Language"))
	msg := result.Fail[any](be, loc).Message
	w.Header().Set("Content-Type", "text/plain;charset=UTF-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(msg))
}

func (e *Engine) loadClarifAttachmentBytes(ctx context.Context, wsID, wiID, convID, attID int64) (name, contentType string, previewable int, data []byte, be *result.BizError) {
	var ossRef string
	var delAt sql.NullString
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT name, content_type, COALESCE(previewable, 0), oss_ref, deleting_at
		 FROM clarification_attachment
		 WHERE id = ? AND tenant_id = ? AND workitem_id = ? AND conversation_id = ?
		 LIMIT 1`,
		attID, wsID, wiID, convID,
	).Scan(&name, &contentType, &previewable, &ossRef, &delAt)
	if err != nil || delAt.Valid {
		return "", "", 0, nil, result.FromErrorDef(result.ErrClarificationAttachmentNotFound, http.StatusNotFound)
	}
	if e.d.Storage != nil {
		b, gErr := e.d.Storage.Get(ossRef)
		if gErr != nil {
			return "", "", 0, nil, result.FromErrorDef(result.ErrClarificationAttachmentNotFound, http.StatusNotFound)
		}
		data = b
	}
	return name, contentType, previewable, data, nil
}

func (e *Engine) handleClarifPreviewAttachment(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看工单澄清会话")
	if be != nil {
		e.writePlainAttachmentError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		e.writePlainAttachmentError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		e.writePlainAttachmentError(w, r, be)
		return
	}
	attID, be := httpx.PathInt64(r, "attachmentId")
	if be != nil {
		e.writePlainAttachmentError(w, r, be)
		return
	}
	_, contentType, previewable, data, be := e.loadClarifAttachmentBytes(r.Context(), p.CurrentWorkspaceID, wiID, convID, attID)
	if be != nil {
		e.writePlainAttachmentError(w, r, be)
		return
	}
	if previewable != 1 {
		e.writePlainAttachmentError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusNotFound))
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (e *Engine) handleClarifDownloadAttachment(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看工单澄清会话")
	if be != nil {
		e.writePlainAttachmentError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		e.writePlainAttachmentError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		e.writePlainAttachmentError(w, r, be)
		return
	}
	attID, be := httpx.PathInt64(r, "attachmentId")
	if be != nil {
		e.writePlainAttachmentError(w, r, be)
		return
	}
	name, _, _, data, be := e.loadClarifAttachmentBytes(r.Context(), p.CurrentWorkspaceID, wiID, convID, attID)
	if be != nil {
		e.writePlainAttachmentError(w, r, be)
		return
	}
	safe := strings.NewReplacer("\r", "_", "\n", "_", "\"", "_").Replace(strings.TrimSpace(name))
	if safe == "" {
		safe = "file"
	}
	encoded := strings.ReplaceAll(url.QueryEscape(safe), "+", "%20")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"; filename*=UTF-8''%s", safe, encoded))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (e *Engine) handleClarifCancelTurn(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadWrite, "终止工单澄清回复", "WORKITEM")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	turnID, be := httpx.PathInt64(r, "turnId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	row, be := e.loadClarifConvRow(r.Context(), p.CurrentWorkspaceID, wiID, convID)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	e.cancelConversationTurn(r.Context(), row, turnID)
	result.WriteOK[any](w, nil)
}

func (e *Engine) handleClarifReplyElicitation(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadWrite, "回答工单澄清问题卡片", "WORKITEM")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	reqID := strings.TrimSpace(registry.PathParam(r, "requestId"))
	row, be := e.loadClarifConvRow(r.Context(), p.CurrentWorkspaceID, wiID, convID)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req ElicitationReplyRequest
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	if be := e.replyConversationElicitation(r.Context(), row, reqID, req.Action, req.Content); be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK[any](w, nil)
}

func (e *Engine) handleClarifTurnEvents(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看工单澄清会话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	turnID, be := httpx.PathInt64(r, "turnId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.loadClarifConvRow(r.Context(), p.CurrentWorkspaceID, wiID, convID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	afterID := int64(0)
	if ptr := queryOptInt64(r, "afterId"); ptr != nil {
		afterID = *ptr
	}
	writeBoundedJSON(w, http.StatusOK, result.OK(e.listTurnEventsAfter(r.Context(), p.CurrentWorkspaceID, convID, &turnID, afterID, 500)))
}

func (e *Engine) handleClarifTurnEventPage(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看工单澄清会话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	turnID, be := httpx.PathInt64(r, "turnId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.loadClarifConvRow(r.Context(), p.CurrentWorkspaceID, wiID, convID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	afterID := int64(httpx.QueryInt(r, "afterId", 0))
	limit := httpx.QueryInt(r, "limit", 500)
	writeBoundedJSON(w, http.StatusOK, result.OK(e.buildTurnEventPage(r.Context(), p.CurrentWorkspaceID, convID, turnID, afterID, limit)))
}

func (e *Engine) handleClarifTurnPage(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看工单澄清会话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.loadClarifConvRow(r.Context(), p.CurrentWorkspaceID, wiID, convID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	turns, hasMore, nextBefore := e.loadClarifTurns(r.Context(), p.CurrentWorkspaceID, convID, queryOptInt64(r, "beforeTurnId"), queryOptInt64(r, "afterTurnId"), httpx.QueryInt(r, "limit", 30))
	writeBoundedJSON(w, http.StatusOK, result.OK(map[string]any{
		"turns":            turns,
		"hasMore":          hasMore,
		"nextBeforeTurnId": nextBefore,
	}))
}

func (e *Engine) handleClarifQuestionPage(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看工单澄清会话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	turnID, be := httpx.PathInt64(r, "turnId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.loadClarifConvRow(r.Context(), p.CurrentWorkspaceID, wiID, convID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	writeBoundedJSON(w, http.StatusOK, result.OK(e.queryTurnQuestionsPage(r.Context(), p.CurrentWorkspaceID, convID, turnID, queryOptInt64(r, "beforeId"), queryOptInt64(r, "afterId"))))
}

func (e *Engine) handleClarifQuestionContent(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看工单澄清会话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	turnID, be := httpx.PathInt64(r, "turnId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	qID, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.loadClarifConvRow(r.Context(), p.CurrentWorkspaceID, wiID, convID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	seg, be := e.readQuestionContentSegment(r.Context(), p.CurrentWorkspaceID, convID, turnID, qID, r.URL.Query().Get("cursor"))
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	writeBoundedJSON(w, http.StatusOK, result.OK(seg))
}

func (e *Engine) handleClarifTurnContent(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看工单澄清会话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	turnID, be := httpx.PathInt64(r, "turnId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.loadClarifConvRow(r.Context(), p.CurrentWorkspaceID, wiID, convID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	seg, be := e.readTurnContentSegment(r.Context(), p.CurrentWorkspaceID, convID, turnID, r.URL.Query().Get("cursor"))
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	writeBoundedJSON(w, http.StatusOK, result.OK(seg))
}

func (e *Engine) handleClarifEventSummaries(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看工单澄清会话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	turnID, be := httpx.PathInt64(r, "turnId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.loadClarifConvRow(r.Context(), p.CurrentWorkspaceID, wiID, convID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	page := e.readEventSummaries(r.Context(), p.CurrentWorkspaceID, convID, turnID, r.URL.Query().Get("cursor"), httpx.QueryInt(r, "limit", 50))
	writeBoundedJSON(w, http.StatusOK, result.OK(page))
}

func (e *Engine) handleClarifEventContent(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看工单澄清会话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	turnID, be := httpx.PathInt64(r, "turnId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	eventID, be := httpx.PathInt64(r, "eventId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.loadClarifConvRow(r.Context(), p.CurrentWorkspaceID, wiID, convID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	seg, be := e.readEventContentSegment(r.Context(), p.CurrentWorkspaceID, convID, turnID, eventID, r.URL.Query().Get("cursor"))
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	writeBoundedJSON(w, http.StatusOK, result.OK(seg))
}

func (e *Engine) handleClarifRefreshCommands(w http.ResponseWriter, r *http.Request) {
	p, be := requireWS(r, e.d, accessReadOnly, "查看工单澄清会话")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	wiID, be := httpx.PathInt64(r, "workitemId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	convID, be := httpx.PathInt64(r, "conversationId")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if _, be := e.loadClarifConvRow(r.Context(), p.CurrentWorkspaceID, wiID, convID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK[any](w, nil)
}

// --- Shared Turn Events, Segmented Content & Event Display Projection ---

func queryOptInt64(r *http.Request, key string) *int64 {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return nil
	}
	return &n
}

func (e *Engine) listTurnEventsAfter(ctx context.Context, wsID, convID int64, turnID *int64, afterID int64, limit int) []ConversationTurnEventVO {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	q := `SELECT id, conversation_id, turn_id, COALESCE(dispatch_attempt, 1), event_seq,
	             COALESCE(chunk_index, 0), COALESCE(chunk_count, 1), event_type, COALESCE(payload_fragment, ''), gmt_create
	      FROM agent_conversation_turn_event
	      WHERE tenant_id = ? AND conversation_id = ? AND id > ?`
	args := []any{wsID, convID, afterID}
	if turnID != nil && *turnID > 0 {
		q += ` AND turn_id = ?`
		args = append(args, *turnID)
	}
	q += fmt.Sprintf(` ORDER BY id ASC LIMIT %d`, limit)
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	out := make([]ConversationTurnEventVO, 0)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var ev ConversationTurnEventVO
		var created sql.NullString
		if rows.Scan(&ev.ID, &ev.ConversationID, &ev.TurnID, &ev.DispatchAttempt, &ev.EventSeq,
			&ev.ChunkIndex, &ev.ChunkCount, &ev.EventType, &ev.PayloadFragment, &created) == nil {
			ev.GmtCreate = formatDBTime(created.String)
			out = append(out, ev)
		}
	}
	return out
}

func (e *Engine) buildTurnEventPage(ctx context.Context, wsID, convID, turnID, afterID int64, limit int) map[string]any {
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	rows := e.listTurnEventsAfter(ctx, wsID, convID, &turnID, afterID, limit+1)
	hasMore := false
	var nextAfterID *int64
	if len(rows) > limit {
		hasMore = true
		rows = rows[:limit]
	}
	if len(rows) > 0 {
		last := rows[len(rows)-1].ID
		nextAfterID = &last
	}
	return map[string]any{
		"rows":        rows,
		"hasMore":     hasMore,
		"nextAfterId": nextAfterID,
	}
}

func (e *Engine) queryTurnQuestionsPage(ctx context.Context, wsID, convID, turnID int64, beforeID, afterID *int64) map[string]any {
	q := `SELECT id, request_id, turn_id, mode, COALESCE(message, ''), schema_json, status,
	             answer_id, delivery_status, answer_json, COALESCE(dispatch_attempt, 1), gmt_create
	      FROM agent_conversation_elicitation
	      WHERE tenant_id = ? AND conversation_id = ? AND turn_id = ?`
	args := []any{wsID, convID, turnID}
	if beforeID != nil && *beforeID > 0 {
		q += ` AND id < ?`
		args = append(args, *beforeID)
	}
	if afterID != nil && *afterID > 0 {
		q += ` AND id > ?`
		args = append(args, *afterID)
	}
	q += ` ORDER BY id ASC LIMIT 51`
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	items := make([]ClarificationElicitationVO, 0)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var it ClarificationElicitationVO
			var schemaJSON, ansID, delivSt, ansJSON, created sql.NullString
			if rows.Scan(&it.HistoryID, &it.RequestID, &it.TurnID, &it.Mode, &it.Message,
				&schemaJSON, &it.Status, &ansID, &delivSt, &ansJSON, &it.DispatchAttempt, &created) == nil {
				it.RequestedSchema = nullStrPtr(schemaJSON)
				it.AnswerID = nullStrPtr(ansID)
				it.DeliveryStatus = nullStrPtr(delivSt)
				it.AnswerJSON = nullStrPtr(ansJSON)
				it.GmtCreate = formatDBTime(created.String)
				if len(it.Message) > maxTurnSegmentBytes {
					it.Message = it.Message[:maxTurnSegmentBytes]
					it.ContentHasMore = true
				}
				items = append(items, it)
			}
		}
	}
	hasMore := false
	if len(items) > 50 {
		hasMore = true
		items = items[:50]
	}
	return map[string]any{
		"items":   items,
		"hasMore": hasMore,
	}
}

func sliceTextSegment(full string, cursorStr string) (seg string, segIdx int, prev *int64, next *int64, hasMore bool) {
	offset := 0
	if cursorStr != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(cursorStr)); err == nil && n >= 0 {
			offset = n
		}
	}
	if offset > len(full) {
		offset = len(full)
	}
	end := offset + maxTurnSegmentBytes
	if end >= len(full) {
		end = len(full)
		hasMore = false
	} else {
		hasMore = true
		n := int64(end)
		next = &n
	}
	if offset > 0 {
		p := int64(offset - maxTurnSegmentBytes)
		if p < 0 {
			p = 0
		}
		prev = &p
	}
	segIdx = offset / maxTurnSegmentBytes
	return full[offset:end], segIdx, prev, next, hasMore
}

func (e *Engine) readTurnContentSegment(ctx context.Context, wsID, convID, turnID int64, cursor string) (map[string]any, *result.BizError) {
	var content string
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COALESCE(content, '')
		 FROM agent_conversation_turn
		 WHERE id = ? AND tenant_id = ? AND conversation_id = ?
		 LIMIT 1`,
		turnID, wsID, convID,
	).Scan(&content)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrNotFound, http.StatusNotFound)
	}
	seg, segIdx, prev, next, hasMore := sliceTextSegment(content, cursor)
	return map[string]any{
		"turnId":         turnID,
		"content":        seg,
		"segmentIndex":   segIdx,
		"previousCursor": prev,
		"nextCursor":     next,
		"hasMore":        hasMore,
	}, nil
}

func (e *Engine) readQuestionContentSegment(ctx context.Context, wsID, convID, turnID, questionID int64, cursor string) (map[string]any, *result.BizError) {
	var msg string
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COALESCE(message, '')
		 FROM agent_conversation_elicitation
		 WHERE id = ? AND tenant_id = ? AND conversation_id = ? AND turn_id = ?
		 LIMIT 1`,
		questionID, wsID, convID, turnID,
	).Scan(&msg)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrNotFound, http.StatusNotFound)
	}
	seg, segIdx, prev, next, hasMore := sliceTextSegment(msg, cursor)
	return map[string]any{
		"id":             questionID,
		"turnId":         turnID,
		"content":        seg,
		"segmentIndex":   segIdx,
		"previousCursor": prev,
		"nextCursor":     next,
		"hasMore":        hasMore,
	}, nil
}

func (e *Engine) projectPendingTurnEvents(ctx context.Context) {
	if e.d == nil || e.d.Store == nil {
		return
	}
	var lastRawID int64
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT last_raw_id FROM conversation_event_display_scan WHERE scan_key = 'default' LIMIT 1`,
	).Scan(&lastRawID)

	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, tenant_id, conversation_id, turn_id, COALESCE(dispatch_attempt, 1),
		        event_seq, event_type, COALESCE(payload_fragment, ''), gmt_create
		 FROM agent_conversation_turn_event
		 WHERE id > ?
		 ORDER BY id ASC LIMIT 200`,
		lastRawID,
	)
	if err != nil {
		return
	}
	type rawEv struct {
		id, tenantID, convID, turnID, eventSeq int64
		attempt                                int
		eventType, payload, created            string
	}
	var batch []rawEv
	for rows.Next() {
		var it rawEv
		var cr sql.NullString
		if rows.Scan(&it.id, &it.tenantID, &it.convID, &it.turnID, &it.attempt, &it.eventSeq, &it.eventType, &it.payload, &cr) == nil {
			it.created = cr.String
			batch = append(batch, it)
		}
	}
	rows.Close()
	if len(batch) == 0 {
		return
	}

	nowStr := nowSQL()
	maxID := lastRawID
	for _, ev := range batch {
		if ev.id > maxID {
			maxID = ev.id
		}
		summary := ev.payload
		truncated := 0
		if len(summary) > 512 {
			summary = summary[:512]
			truncated = 1
		}
		contentLen := int64(len(ev.payload))
		totalSegs := (len(ev.payload) + maxTurnSegmentBytes - 1) / maxTurnSegmentBytes
		if totalSegs == 0 {
			totalSegs = 1
		}
		detailAvail := 0
		if contentLen > 0 {
			detailAvail = 1
		}
		var dispID int64
		_ = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id FROM conversation_event_display
			 WHERE tenant_id = ? AND conversation_id = ? AND turn_id = ? AND dispatch_attempt = ? AND event_seq = ?
			 LIMIT 1`,
			ev.tenantID, ev.convID, ev.turnID, ev.attempt, ev.eventSeq,
		).Scan(&dispID)
		if dispID == 0 {
			res, insErr := e.d.Store.Conn(ctx).ExecContext(
				ctx,
				`INSERT INTO conversation_event_display (
					tenant_id, conversation_id, turn_id, dispatch_attempt, event_seq, event_type,
					status, queue_class, projection_version, publication_seq, summary,
					content_length, total_segments, truncated, detail_available, gmt_create, gmt_modified
				 ) VALUES (?, ?, ?, ?, ?, ?, 'READY', 'REALTIME', ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				ev.tenantID, ev.convID, ev.turnID, ev.attempt, ev.eventSeq, ev.eventType,
				projectionVersionV1, ev.id, summary, contentLen, totalSegs, truncated, detailAvail, nowStr, nowStr,
			)
			if insErr == nil {
				dispID, _ = res.LastInsertId()
			}
		}
		if dispID > 0 {
			for sIdx := 0; sIdx < totalSegs; sIdx++ {
				start := sIdx * maxTurnSegmentBytes
				end := start + maxTurnSegmentBytes
				if end > len(ev.payload) {
					end = len(ev.payload)
				}
				chunk := ev.payload[start:end]
				_, _ = e.d.Store.Conn(ctx).ExecContext(
					ctx,
					`INSERT INTO conversation_event_content_segment (display_id, projection_version, segment_index, content, content_bytes, gmt_create)
					 VALUES (?, ?, ?, ?, ?, ?)`,
					dispID, projectionVersionV1, sIdx, chunk, len(chunk), nowStr,
				)
			}
		}
	}

	var scanExists int
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM conversation_event_display_scan WHERE scan_key = 'default'`).Scan(&scanExists)
	if scanExists > 0 {
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE conversation_event_display_scan SET last_raw_id = ?, high_water_raw_id = ?, gmt_modified = ? WHERE scan_key = 'default'`,
			maxID, maxID, nowStr,
		)
	} else {
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO conversation_event_display_scan (scan_key, last_raw_id, high_water_raw_id, generation, gmt_modified)
			 VALUES ('default', ?, ?, 1, ?)`,
			maxID, maxID, nowStr,
		)
	}
}

func (e *Engine) readEventSummaries(ctx context.Context, wsID, convID, turnID int64, cursorStr string, limit int) EventSummaryPageVO {
	e.projectPendingTurnEvents(ctx)
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	afterPub := int64(0)
	if cursorStr != "" {
		if n, err := strconv.ParseInt(strings.TrimSpace(cursorStr), 10, 64); err == nil && n > 0 {
			afterPub = n
		}
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		fmt.Sprintf(`SELECT id, event_type, dispatch_attempt, event_seq, status, truncated, detail_available,
		                    COALESCE(summary, ''), content_length, total_segments, projection_version, publication_seq, gmt_create
		             FROM conversation_event_display
		             WHERE tenant_id = ? AND conversation_id = ? AND turn_id = ? AND COALESCE(publication_seq, id) > ?
		             ORDER BY COALESCE(publication_seq, id) ASC LIMIT %d`, limit+1),
		wsID, convID, turnID, afterPub,
	)
	items := make([]EventSummaryItemVO, 0)
	var maxPub int64
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var it EventSummaryItemVO
			var trunc, det int
			var cLen, pubSeq sql.NullInt64
			var tSeg sql.NullInt64
			var created sql.NullString
			if rows.Scan(&it.EventID, &it.EventType, &it.DispatchAttempt, &it.EventSeq, &it.State,
				&trunc, &det, &it.Summary, &cLen, &tSeg, &it.ProjectionVersion, &pubSeq, &created) == nil {
				it.Truncated = trunc == 1
				it.DetailAvailable = det == 1
				it.OccurredAt = formatDBTime(created.String)
				it.ContentLength = nullInt64Ptr(cLen)
				if tSeg.Valid {
					ts := int(tSeg.Int64)
					it.TotalSegments = &ts
				}
				if pubSeq.Valid && pubSeq.Int64 > maxPub {
					maxPub = pubSeq.Int64
				}
				rev := int64(1)
				it.Revision = &rev
				if !it.Truncated {
					s := it.Summary
					it.Payload = &s
				}
				items = append(items, it)
			}
		}
	}
	hasMore := false
	var nextCursor *int64
	if len(items) > limit {
		hasMore = true
		items = items[:limit]
		lastID := items[len(items)-1].EventID
		nextCursor = &lastID
	}
	var watermark *int64
	if maxPub > 0 {
		watermark = &maxPub
	}
	return EventSummaryPageVO{
		Items:                items,
		NextCursor:           nextCursor,
		HasMore:              hasMore,
		PreparationStatus:    "READY",
		ProjectionVersion:    projectionVersionV1,
		PendingCount:         0,
		FailedCount:          0,
		PublicationWatermark: watermark,
	}
}

func (e *Engine) readEventContentSegment(ctx context.Context, wsID, convID, turnID, displayID int64, cursorStr string) (*EventContentSegmentVO, *result.BizError) {
	e.projectPendingTurnEvents(ctx)
	var dbTurnID int64
	var state, projVer string
	var totalSegs sql.NullInt64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT turn_id, status, projection_version, total_segments
		 FROM conversation_event_display
		 WHERE id = ? AND tenant_id = ? AND conversation_id = ?
		 LIMIT 1`,
		displayID, wsID, convID,
	).Scan(&dbTurnID, &state, &projVer, &totalSegs)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrNotFound, http.StatusNotFound)
	}
	if dbTurnID != turnID {
		return nil, result.FromErrorDef(result.ErrConversationEventTurnMismatch, http.StatusBadRequest)
	}
	segIdx := 0
	if cursorStr != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(cursorStr)); err == nil && n >= 0 {
			segIdx = n
		}
	}
	var content string
	err = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT content FROM conversation_event_content_segment
		 WHERE display_id = ? AND segment_index = ?
		 LIMIT 1`,
		displayID, segIdx,
	).Scan(&content)
	if err != nil {
		content = ""
	}
	var prev, next *int64
	if segIdx > 0 {
		p := int64(segIdx - 1)
		prev = &p
	}
	hasMore := false
	if totalSegs.Valid && int64(segIdx+1) < totalSegs.Int64 {
		hasMore = true
		n := int64(segIdx + 1)
		next = &n
	}
	return &EventContentSegmentVO{
		EventID:           displayID,
		Content:           content,
		SegmentIndex:      segIdx,
		PreviousCursor:    prev,
		NextCursor:        next,
		HasMore:           hasMore,
		ProjectionVersion: projVer,
		State:             state,
	}, nil
}
