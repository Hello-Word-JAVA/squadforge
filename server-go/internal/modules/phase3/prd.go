package phase3

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
	"github.com/google/uuid"
)

const (
	PrdSchemaVersion    = "autoWonder.prdDesign.v1"
	PrdRendererVersion  = "prd-html-renderer-v1"
	prdConversationChan = "WORKITEM_PRD"
	maxPrdAttachmentMB  = 10
)

var rePrdKeySafe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// PrdProjectSnapshot captures the bound target frontend application context inside PrdDesignData.
type PrdProjectSnapshot struct {
	RepoID       *int64  `json:"repoId,omitempty"`
	ProfileID    *int64  `json:"profileId,omitempty"`
	AppRoot      string  `json:"appRoot,omitempty"`
	CommitSha    *string `json:"commitSha,omitempty"`
	ProjectNotes *string `json:"projectNotes,omitempty"`
	PackageName  *string `json:"packageName,omitempty"`
}

type PrdFeatureEntry struct {
	Location   string `json:"location"`
	Capability string `json:"capability"`
}

type PrdFlowStep struct {
	Order  int    `json:"order"`
	Actor  string `json:"actor"`
	Action string `json:"action"`
}

type PrdPageDesign struct {
	PageKey        string   `json:"pageKey"`
	Name           string   `json:"name"`
	Route          string   `json:"route"`
	Layout         string   `json:"layout"`
	Interactions   []string `json:"interactions"`
	NormalState    string   `json:"normalState,omitempty"`
	LoadingState   string   `json:"loadingState,omitempty"`
	EmptyState     string   `json:"emptyState,omitempty"`
	ErrorState     string   `json:"errorState,omitempty"`
	ForbiddenState string   `json:"forbiddenState,omitempty"`
	MockHTML       string   `json:"mockHtml,omitempty"`
}

type PrdDataField struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Required    bool   `json:"required"`
	Validation  string `json:"validation,omitempty"`
	Description string `json:"description,omitempty"`
}

type PrdInterfaceDep struct {
	Name        string `json:"name"`
	Method      string `json:"method"`
	Path        string `json:"path"`
	Status      string `json:"status"`
	Description string `json:"description,omitempty"`
}

type PrdRequirement struct {
	Key                string   `json:"key"`
	Title              string   `json:"title"`
	Description        string   `json:"description,omitempty"`
	Priority           string   `json:"priority,omitempty"`
	AcceptanceCriteria []string `json:"acceptanceCriteria"`
	Excluded           bool     `json:"excluded"`
}

type PrdOpenQuestion struct {
	Key        string `json:"key"`
	Question   string `json:"question"`
	Blocking   bool   `json:"blocking"`
	Resolved   bool   `json:"resolved"`
	Resolution string `json:"resolution,omitempty"`
}

// PrdDesignData matches upstream PrdDesignData JSON schema.
type PrdDesignData struct {
	SchemaVersion           string              `json:"schemaVersion"`
	Title                   string              `json:"title"`
	Language                string              `json:"language"`
	ProjectSnapshot         *PrdProjectSnapshot `json:"projectSnapshot,omitempty"`
	Background              string              `json:"background,omitempty"`
	Goals                   string              `json:"goals,omitempty"`
	UserRoles               []string            `json:"userRoles"`
	InScope                 []string            `json:"inScope"`
	NonGoals                []string            `json:"nonGoals"`
	FeatureEntries          []PrdFeatureEntry   `json:"featureEntries"`
	UserFlows               []PrdFlowStep       `json:"userFlows"`
	Pages                   []PrdPageDesign     `json:"pages"`
	DataFields              []PrdDataField      `json:"dataFields"`
	Interfaces              []PrdInterfaceDep   `json:"interfaces"`
	TargetProjectAdaptation string              `json:"targetProjectAdaptation,omitempty"`
	Requirements            []PrdRequirement    `json:"requirements"`
	OpenQuestions           []PrdOpenQuestion   `json:"openQuestions"`
	Risks                   []string            `json:"risks"`
	ChangeLog               string              `json:"changeLog,omitempty"`
}

// PrdDesignVersionVO matches upstream PrdDesignVersionVO wire JSON.
type PrdDesignVersionVO struct {
	ID                    int64   `json:"id"`
	Version               int     `json:"version"`
	DesignID              int64   `json:"designId"`
	VersionNo             int     `json:"versionNo"`
	Status                string  `json:"status"`
	SourceVersionID       *int64  `json:"sourceVersionId"`
	DesignSha256          string  `json:"designSha256"`
	HTMLOssRef            *string `json:"htmlOssRef"`
	HTMLSha256            *string `json:"htmlSha256"`
	HTMLSize              *int64  `json:"htmlSize"`
	RendererVersion       *string `json:"rendererVersion"`
	Summary               *string `json:"summary"`
	ChangeSummary         *string `json:"changeSummary"`
	RequirementCount      int     `json:"requirementCount"`
	OpenQuestionCount     int     `json:"openQuestionCount"`
	BlockingQuestionCount int     `json:"blockingQuestionCount"`
	AiSessionID           *int64  `json:"aiSessionId"`
	ConfirmedBy           *int64  `json:"confirmedBy"`
	ConfirmedAt           *string `json:"confirmedAt"`
	ConfirmedSha256       *string `json:"confirmedSha256"`
	GmtCreate             string  `json:"gmtCreate"`
	DesignJSON            *string `json:"designJson,omitempty"`
}

// PrdDesignVO matches upstream PrdDesignVO wire JSON.
type PrdDesignVO struct {
	ID                 int64                `json:"id"`
	WorkitemID         int64                `json:"workitemId"`
	TargetRepoID       *int64               `json:"targetRepoId"`
	TargetProfileID    *int64               `json:"targetProfileId"`
	TargetAppRoot      *string              `json:"targetAppRoot"`
	TargetCommitSha    *string              `json:"targetCommitSha"`
	TargetProjectNotes *string              `json:"targetProjectNotes"`
	ConfirmedVersionID *int64               `json:"confirmedVersionId"`
	ConfirmedVersionNo *int                 `json:"confirmedVersionNo"`
	ConfirmedSha256    *string              `json:"confirmedSha256"`
	DeliveryMode       string               `json:"deliveryMode"`
	LatestVersionNo    int                  `json:"latestVersionNo"`
	ContentLanguage    *string              `json:"contentLanguage"`
	Version            int                  `json:"version"`
	GmtModified        string               `json:"gmtModified"`
	Versions           []PrdDesignVersionVO `json:"versions"`
}

// PrdDeliveryBindingVO matches upstream PrdDeliveryBindingVO wire JSON.
type PrdDeliveryBindingVO struct {
	DispatchID      int64   `json:"dispatchId"`
	WorkitemID      int64   `json:"workitemId"`
	DesignID        int64   `json:"designId"`
	DesignVersionID int64   `json:"designVersionId"`
	VersionNo       int     `json:"versionNo"`
	DesignSha256    string  `json:"designSha256"`
	TargetRepoID    *int64  `json:"targetRepoId"`
	TargetAppRoot   *string `json:"targetAppRoot"`
	TargetCommitSha *string `json:"targetCommitSha"`
	GmtCreate       string  `json:"gmtCreate"`
}

type RequirementAcceptanceEvidenceVO struct {
	Kind  string  `json:"kind"`
	Ref   string  `json:"ref"`
	Title *string `json:"title"`
	URL   *string `json:"url"`
}

type RequirementAcceptanceVO struct {
	ID                  int64                             `json:"id"`
	DispatchID          int64                             `json:"dispatchId"`
	DesignVersionID     int64                             `json:"designVersionId"`
	RequirementKey      string                            `json:"requirementKey"`
	RequirementTitle    string                            `json:"requirementTitle"`
	Priority            *string                           `json:"priority"`
	Excluded            bool                              `json:"excluded"`
	Implementation      string                            `json:"implementation"`
	Verdict             string                            `json:"verdict"`
	Note                *string                           `json:"note"`
	NotApplicableReason *string                           `json:"notApplicableReason"`
	Evidence            []RequirementAcceptanceEvidenceVO `json:"evidence"`
	Verified            bool                              `json:"verified"`
	ReportedAt          *int64                            `json:"reportedAt"`
}

type PrdDeliveryAcceptanceVO struct {
	DispatchID      int64                     `json:"dispatchId"`
	DesignVersionID int64                     `json:"designVersionId"`
	VersionNo       int                       `json:"versionNo"`
	DesignSha256    string                    `json:"designSha256"`
	TargetRepoID    *int64                    `json:"targetRepoId"`
	TargetAppRoot   *string                   `json:"targetAppRoot"`
	TargetCommitSha *string                   `json:"targetCommitSha"`
	Requirements    []RequirementAcceptanceVO `json:"requirements"`
	Total           int                       `json:"total"`
	Passed          int                       `json:"passed"`
	Failed          int                       `json:"failed"`
	NotVerified     int                       `json:"notVerified"`
	NotApplicable   int                       `json:"notApplicable"`
	Complete        bool                      `json:"complete"`
}

// FrozenPrdPackage carries frozen PRD design files to embed inside TaskPackager `.zip` bundles.
type FrozenPrdPackage struct {
	DesignID            int64
	DesignVersionID     int64
	VersionNo           int
	DesignSha256        string
	HTMLSha256          string
	DesignJSON          []byte
	RequirementsJSON    []byte
	TargetProjectJSON   []byte
	RenderedHTML        []byte
	AcceptanceContract  []byte
}

type prdDesignRow struct {
	ID                 int64
	WorkspaceID        int64
	WorkitemID         int64
	TargetRepoID       sql.NullInt64
	TargetProfileID    sql.NullInt64
	TargetAppRoot      sql.NullString
	TargetCommitSha    sql.NullString
	TargetConfigJSON   sql.NullString
	ConfirmedVersionID sql.NullInt64
	DeliveryMode       string
	LatestVersionNo    int
	ContentLanguage    sql.NullString
	Version            int
	GmtModified        string
}

type prdVersionRow struct {
	ID                    int64
	WorkspaceID           int64
	DesignID              int64
	VersionNo             int
	Status                string
	SourceVersionID       sql.NullInt64
	DesignJSON            string
	DesignSha256          string
	HTMLOssRef            sql.NullString
	HTMLSha256            sql.NullString
	HTMLSize              sql.NullInt64
	RendererVersion       sql.NullString
	Summary               sql.NullString
	ChangeSummary         sql.NullString
	RequirementCount      sql.NullInt64
	OpenQuestionCount     sql.NullInt64
	BlockingQuestionCount sql.NullInt64
	AiSessionID           sql.NullInt64
	ConfirmedBy           sql.NullInt64
	ConfirmedAt           sql.NullString
	ConfirmedSha256       sql.NullString
	Version               int
	GmtCreate             string
}

const prdDesignSelectCols = `id, workspace_id, workitem_id, target_repo_id, target_profile_id, target_app_root, target_commit_sha, target_config_json, confirmed_version_id, delivery_mode, latest_version_no, content_language, version, gmt_modified`
const prdVersionSelectCols = `id, workspace_id, design_id, version_no, status, source_version_id, design_json, design_sha256, html_oss_ref, html_sha256, html_size, renderer_version, summary, change_summary, requirement_count, open_question_count, blocking_question_count, ai_session_id, confirmed_by, confirmed_at, confirmed_sha256, version, gmt_create`

func scanPrdDesignRow(s interface{ Scan(dest ...any) error }) (*prdDesignRow, error) {
	var r prdDesignRow
	err := s.Scan(
		&r.ID, &r.WorkspaceID, &r.WorkitemID, &r.TargetRepoID, &r.TargetProfileID,
		&r.TargetAppRoot, &r.TargetCommitSha, &r.TargetConfigJSON, &r.ConfirmedVersionID,
		&r.DeliveryMode, &r.LatestVersionNo, &r.ContentLanguage, &r.Version, &r.GmtModified,
	)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func scanPrdVersionRow(s interface{ Scan(dest ...any) error }) (*prdVersionRow, error) {
	var r prdVersionRow
	err := s.Scan(
		&r.ID, &r.WorkspaceID, &r.DesignID, &r.VersionNo, &r.Status, &r.SourceVersionID,
		&r.DesignJSON, &r.DesignSha256, &r.HTMLOssRef, &r.HTMLSha256, &r.HTMLSize,
		&r.RendererVersion, &r.Summary, &r.ChangeSummary, &r.RequirementCount,
		&r.OpenQuestionCount, &r.BlockingQuestionCount, &r.AiSessionID, &r.ConfirmedBy,
		&r.ConfirmedAt, &r.ConfirmedSha256, &r.Version, &r.GmtCreate,
	)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func parseAndNormalizePrdDesign(raw string) (*PrdDesignData, string, string, *result.BizError) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, "", "", result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}
	var data PrdDesignData
	if err := json.Unmarshal([]byte(trimmed), &data); err != nil {
		return nil, "", "", result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}
	if strings.TrimSpace(data.SchemaVersion) == "" {
		data.SchemaVersion = PrdSchemaVersion
	}
	if strings.TrimSpace(data.Language) == "" {
		data.Language = "zh-CN"
	}
	if data.UserRoles == nil {
		data.UserRoles = []string{}
	}
	if data.InScope == nil {
		data.InScope = []string{}
	}
	if data.NonGoals == nil {
		data.NonGoals = []string{}
	}
	if data.FeatureEntries == nil {
		data.FeatureEntries = []PrdFeatureEntry{}
	}
	if data.UserFlows == nil {
		data.UserFlows = []PrdFlowStep{}
	}
	if data.Pages == nil {
		data.Pages = []PrdPageDesign{}
	}
	if data.DataFields == nil {
		data.DataFields = []PrdDataField{}
	}
	if data.Interfaces == nil {
		data.Interfaces = []PrdInterfaceDep{}
	}
	if data.Requirements == nil {
		data.Requirements = []PrdRequirement{}
	}
	if data.OpenQuestions == nil {
		data.OpenQuestions = []PrdOpenQuestion{}
	}
	if data.Risks == nil {
		data.Risks = []string{}
	}

	reqKeys := make(map[string]bool)
	for i := range data.Requirements {
		k := strings.TrimSpace(data.Requirements[i].Key)
		if k == "" {
			k = fmt.Sprintf("REQ-%03d", i+1)
		}
		if !rePrdKeySafe.MatchString(k) || reqKeys[k] {
			return nil, "", "", result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
		}
		reqKeys[k] = true
		data.Requirements[i].Key = k
		if data.Requirements[i].AcceptanceCriteria == nil {
			data.Requirements[i].AcceptanceCriteria = []string{}
		}
	}

	qKeys := make(map[string]bool)
	for i := range data.OpenQuestions {
		k := strings.TrimSpace(data.OpenQuestions[i].Key)
		if k == "" {
			k = fmt.Sprintf("Q-%03d", i+1)
		}
		if !rePrdKeySafe.MatchString(k) || qKeys[k] {
			return nil, "", "", result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
		}
		qKeys[k] = true
		data.OpenQuestions[i].Key = k
	}

	canonicalBytes, err := json.Marshal(data)
	if err != nil {
		return nil, "", "", result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}
	canonicalStr := string(canonicalBytes)
	return &data, canonicalStr, sha256HexBytes(canonicalBytes), nil
}

func countPrdMetrics(data *PrdDesignData) (reqCount, openCount, blockingCount int) {
	for _, r := range data.Requirements {
		if !r.Excluded {
			reqCount++
		}
	}
	for _, q := range data.OpenQuestions {
		if !q.Resolved {
			openCount++
			if q.Blocking {
				blockingCount++
			}
		}
	}
	return reqCount, openCount, blockingCount
}

func validatePrdForConfirmation(data *PrdDesignData, ignoreOpenQuestions bool) *result.BizError {
	if strings.TrimSpace(data.Title) == "" {
		return result.FromErrorDef(result.ErrPrdConfirmationBlocked, http.StatusOK)
	}
	activeReqs := 0
	for _, r := range data.Requirements {
		if r.Excluded {
			continue
		}
		activeReqs++
		if strings.TrimSpace(r.Title) == "" || len(r.AcceptanceCriteria) == 0 {
			return result.FromErrorDef(result.ErrPrdConfirmationBlocked, http.StatusOK)
		}
		hasNonBlankCrit := false
		for _, c := range r.AcceptanceCriteria {
			if strings.TrimSpace(c) != "" {
				hasNonBlankCrit = true
				break
			}
		}
		if !hasNonBlankCrit {
			return result.FromErrorDef(result.ErrPrdConfirmationBlocked, http.StatusOK)
		}
	}
	if activeReqs == 0 {
		return result.FromErrorDef(result.ErrPrdConfirmationBlocked, http.StatusOK)
	}
	for _, q := range data.OpenQuestions {
		if !q.Resolved {
			if q.Blocking || !ignoreOpenQuestions {
				return result.FromErrorDef(result.ErrPrdConfirmationBlocked, http.StatusOK)
			}
		}
	}
	return nil
}

func renderPrdHTML(data *PrdDesignData) string {
	var sb strings.Builder
	lang := data.Language
	if strings.TrimSpace(lang) == "" {
		lang = "zh-CN"
	}
	sb.WriteString(`<!DOCTYPE html><html lang="`)
	sb.WriteString(html.EscapeString(lang))
	sb.WriteString(`"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>`)
	sb.WriteString(html.EscapeString(data.Title))
	sb.WriteString(`</title><style>body{font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;max-width:960px;margin:24px auto;padding:0 20px;color:#1f2328;line-height:1.6}h1,h2,h3{color:#0f172a}section{margin:24px 0;padding:16px;border:1px solid #e2e8f0;border-radius:8px}.req{margin:12px 0;padding:12px;background:#f8fafc;border-radius:6px}.badge{display:inline-block;padding:2px 8px;border-radius:4px;font-size:12px;background:#e0f2fe;color:#0369a1}iframe.proto{width:100%;min-height:280px;border:1px solid #cbd5e1;border-radius:6px}</style></head><body>`)
	sb.WriteString(`<h1>`)
	sb.WriteString(html.EscapeString(data.Title))
	sb.WriteString(`</h1>`)
	if strings.TrimSpace(data.Background) != "" {
		sb.WriteString(`<section><h2>Background</h2><p>`)
		sb.WriteString(html.EscapeString(data.Background))
		sb.WriteString(`</p></section>`)
	}
	if strings.TrimSpace(data.Goals) != "" {
		sb.WriteString(`<section><h2>Goals</h2><p>`)
		sb.WriteString(html.EscapeString(data.Goals))
		sb.WriteString(`</p></section>`)
	}
	if len(data.Requirements) > 0 {
		sb.WriteString(`<section><h2>Requirements</h2>`)
		for _, r := range data.Requirements {
			sb.WriteString(`<div class="req"><h3><span class="badge">`)
			sb.WriteString(html.EscapeString(r.Key))
			sb.WriteString(`</span> `)
			sb.WriteString(html.EscapeString(r.Title))
			sb.WriteString(`</h3>`)
			if strings.TrimSpace(r.Description) != "" {
				sb.WriteString(`<p>`)
				sb.WriteString(html.EscapeString(r.Description))
				sb.WriteString(`</p>`)
			}
			if len(r.AcceptanceCriteria) > 0 {
				sb.WriteString(`<ul>`)
				for _, ac := range r.AcceptanceCriteria {
					sb.WriteString(`<li>`)
					sb.WriteString(html.EscapeString(ac))
					sb.WriteString(`</li>`)
				}
				sb.WriteString(`</ul>`)
			}
			sb.WriteString(`</div>`)
		}
		sb.WriteString(`</section>`)
	}
	if len(data.Pages) > 0 {
		sb.WriteString(`<section><h2>Pages &amp; Prototypes</h2>`)
		for _, pg := range data.Pages {
			sb.WriteString(`<div class="req"><h3>`)
			sb.WriteString(html.EscapeString(pg.Name))
			if strings.TrimSpace(pg.Route) != "" {
				sb.WriteString(` (<code>`)
				sb.WriteString(html.EscapeString(pg.Route))
				sb.WriteString(`</code>)`)
			}
			sb.WriteString(`</h3>`)
			if strings.TrimSpace(pg.MockHTML) != "" {
				sb.WriteString(`<iframe class="proto" sandbox="allow-scripts" srcdoc="`)
				sb.WriteString(html.EscapeString(pg.MockHTML))
				sb.WriteString(`"></iframe>`)
			}
			sb.WriteString(`</div>`)
		}
		sb.WriteString(`</section>`)
	}
	if len(data.OpenQuestions) > 0 {
		sb.WriteString(`<section><h2>Open Questions</h2><ul>`)
		for _, q := range data.OpenQuestions {
			sb.WriteString(`<li><strong>`)
			sb.WriteString(html.EscapeString(q.Key))
			sb.WriteString(`</strong>: `)
			sb.WriteString(html.EscapeString(q.Question))
			sb.WriteString(`</li>`)
		}
		sb.WriteString(`</ul></section>`)
	}
	sb.WriteString(`</body></html>`)
	return sb.String()
}

func toPrdVersionVO(v *prdVersionRow, includeDesignJSON bool) PrdDesignVersionVO {
	vo := PrdDesignVersionVO{
		ID:                    v.ID,
		Version:               v.Version,
		DesignID:              v.DesignID,
		VersionNo:             v.VersionNo,
		Status:                v.Status,
		SourceVersionID:       nullInt64Ptr(v.SourceVersionID),
		DesignSha256:          v.DesignSha256,
		HTMLOssRef:            nullStrPtr(v.HTMLOssRef),
		HTMLSha256:            nullStrPtr(v.HTMLSha256),
		HTMLSize:              nullInt64Ptr(v.HTMLSize),
		RendererVersion:       nullStrPtr(v.RendererVersion),
		Summary:               nullStrPtr(v.Summary),
		ChangeSummary:         nullStrPtr(v.ChangeSummary),
		RequirementCount:      int(v.RequirementCount.Int64),
		OpenQuestionCount:     int(v.OpenQuestionCount.Int64),
		BlockingQuestionCount: int(v.BlockingQuestionCount.Int64),
		AiSessionID:           nullInt64Ptr(v.AiSessionID),
		ConfirmedBy:           nullInt64Ptr(v.ConfirmedBy),
		ConfirmedAt:           formatNullTimePtr(v.ConfirmedAt),
		ConfirmedSha256:       nullStrPtr(v.ConfirmedSha256),
		GmtCreate:             formatDBTime(v.GmtCreate),
	}
	if includeDesignJSON {
		dj := v.DesignJSON
		vo.DesignJSON = &dj
	}
	return vo
}

func extractTargetProjectNotes(rawConfig sql.NullString) *string {
	if !rawConfig.Valid || strings.TrimSpace(rawConfig.String) == "" {
		return nil
	}
	var m map[string]any
	if json.Unmarshal([]byte(rawConfig.String), &m) == nil {
		if notes, ok := m["projectNotes"].(string); ok && strings.TrimSpace(notes) != "" {
			return &notes
		}
	}
	return nil
}

func toPrdDesignVO(ctx context.Context, d *app.Deps, row *prdDesignRow, versions []PrdDesignVersionVO) PrdDesignVO {
	if versions == nil {
		versions = []PrdDesignVersionVO{}
	}
	vo := PrdDesignVO{
		ID:                 row.ID,
		WorkitemID:         row.WorkitemID,
		TargetRepoID:       nullInt64Ptr(row.TargetRepoID),
		TargetProfileID:    nullInt64Ptr(row.TargetProfileID),
		TargetAppRoot:      nullStrPtr(row.TargetAppRoot),
		TargetCommitSha:    nullStrPtr(row.TargetCommitSha),
		TargetProjectNotes: extractTargetProjectNotes(row.TargetConfigJSON),
		ConfirmedVersionID: nullInt64Ptr(row.ConfirmedVersionID),
		DeliveryMode:       row.DeliveryMode,
		LatestVersionNo:    row.LatestVersionNo,
		ContentLanguage:    nullStrPtr(row.ContentLanguage),
		Version:            row.Version,
		GmtModified:        formatDBTime(row.GmtModified),
		Versions:           versions,
	}
	if row.ConfirmedVersionID.Valid {
		var vNo int
		var cSha sql.NullString
		if d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT version_no, COALESCE(confirmed_sha256, design_sha256) FROM prd_design_version WHERE id = ? AND workspace_id = ?`,
			row.ConfirmedVersionID.Int64, row.WorkspaceID,
		).Scan(&vNo, &cSha) == nil {
			vo.ConfirmedVersionNo = &vNo
			vo.ConfirmedSha256 = nullStrPtr(cSha)
		}
	}
	return vo
}

func loadPrdDesign(ctx context.Context, d *app.Deps, workspaceID, workitemID int64) (*prdDesignRow, error) {
	row := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT `+prdDesignSelectCols+` FROM prd_design WHERE workspace_id = ? AND workitem_id = ?`,
		workspaceID, workitemID,
	)
	res, err := scanPrdDesignRow(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return res, err
}

func getOrCreatePrdDesign(ctx context.Context, d *app.Deps, workspaceID, workitemID, actorID int64) (*prdDesignRow, *result.BizError) {
	wi, err := loadActiveWorkitem(ctx, d, workitemID)
	if err != nil || wi == nil || wi.TenantID != workspaceID {
		return nil, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK)
	}
	existing, err := loadPrdDesign(ctx, d, workspaceID, workitemID)
	if err == nil && existing != nil {
		return existing, nil
	}
	// Keep review_slug NULL so uk_prd_design_review_slug never collides across multiple rows in SQLite/MySQL.
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO prd_design (workspace_id, workitem_id, delivery_mode, latest_version_no, review_slug, version, creator_id, modifier_id)
		 VALUES (?, ?, 'LEGACY', 0, NULL, 0, ?, ?)`,
		workspaceID, workitemID, actorID, actorID,
	)
	created, err := loadPrdDesign(ctx, d, workspaceID, workitemID)
	if err != nil || created == nil {
		return nil, result.FromErrorDef(result.ErrPrdDesignNotFound, http.StatusOK)
	}
	return created, nil
}

func listPrdVersions(ctx context.Context, d *app.Deps, workspaceID, designID int64) []PrdDesignVersionVO {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT `+prdVersionSelectCols+` FROM prd_design_version
		 WHERE workspace_id = ? AND design_id = ? AND is_deleted = 0
		 ORDER BY version_no DESC, id DESC`,
		workspaceID, designID,
	)
	out := make([]PrdDesignVersionVO, 0)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		if vr, sErr := scanPrdVersionRow(rows); sErr == nil {
			out = append(out, toPrdVersionVO(vr, false))
		}
	}
	return out
}

func loadPrdVersionByID(ctx context.Context, d *app.Deps, workspaceID, versionID int64) (*prdVersionRow, error) {
	row := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT `+prdVersionSelectCols+` FROM prd_design_version WHERE id = ? AND workspace_id = ? AND is_deleted = 0`,
		versionID, workspaceID,
	)
	vr, err := scanPrdVersionRow(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return vr, err
}

func savePrdDraftInternal(
	ctx context.Context,
	d *app.Deps,
	workspaceID int64,
	workitemID int64,
	actorID int64,
	versionID *int64,
	expectedVersion *int,
	rawDesignJSON string,
	changeSummary *string,
	aiSessionID *int64,
	sourceVersionID *int64,
) (*PrdDesignVersionVO, *result.BizError) {
	design, be := getOrCreatePrdDesign(ctx, d, workspaceID, workitemID, actorID)
	if be != nil {
		return nil, be
	}
	parsed, canonicalStr, designSha, be := parseAndNormalizePrdDesign(rawDesignJSON)
	if be != nil {
		return nil, be
	}
	if parsed.ProjectSnapshot == nil && (design.TargetRepoID.Valid || design.TargetProfileID.Valid) {
		parsed.ProjectSnapshot = &PrdProjectSnapshot{
			RepoID:       nullInt64Ptr(design.TargetRepoID),
			ProfileID:    nullInt64Ptr(design.TargetProfileID),
			AppRoot:      design.TargetAppRoot.String,
			CommitSha:    nullStrPtr(design.TargetCommitSha),
			ProjectNotes: extractTargetProjectNotes(design.TargetConfigJSON),
		}
		if b, mErr := json.Marshal(parsed); mErr == nil {
			canonicalStr = string(b)
			designSha = sha256HexBytes(b)
		}
	}
	reqCnt, openCnt, blockCnt := countPrdMetrics(parsed)
	htmlStr := renderPrdHTML(parsed)
	htmlBytes := []byte(htmlStr)
	htmlSha := sha256HexBytes(htmlBytes)

	htmlKey := fmt.Sprintf("t/%d/workitem/prd/%d/html/%s.html", workspaceID, design.ID, htmlSha)
	so, putErr := d.Storage.Put(artifactBucketOf(d), htmlKey, htmlBytes)
	if putErr != nil {
		return nil, result.FromErrorDef(result.ErrStorageError, http.StatusOK)
	}
	summaryStr := strings.TrimSpace(parsed.Title)
	if len(summaryStr) > 1000 {
		summaryStr = summaryStr[:1000]
	}

	var savedID int64
	var txErr *result.BizError
	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		if versionID != nil && *versionID > 0 {
			vr, err := loadPrdVersionByID(txCtx, d, workspaceID, *versionID)
			if err != nil || vr == nil || vr.DesignID != design.ID {
				txErr = result.FromErrorDef(result.ErrPrdVersionNotFound, http.StatusOK)
				return txErr
			}
			if vr.Status == "CONFIRMED" {
				txErr = result.FromErrorDef(result.ErrPrdVersionImmutable, http.StatusOK)
				return txErr
			}
			if expectedVersion != nil && vr.Version != *expectedVersion {
				txErr = result.FromErrorDef(result.ErrPrdVersionConflict, http.StatusOK)
				return txErr
			}
			var csArg, aiArg any
			if changeSummary != nil {
				csArg = *changeSummary
			} else if vr.ChangeSummary.Valid {
				csArg = vr.ChangeSummary.String
			}
			if aiSessionID != nil {
				aiArg = *aiSessionID
			} else if vr.AiSessionID.Valid {
				aiArg = vr.AiSessionID.Int64
			}
			res, uErr := d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`UPDATE prd_design_version
				 SET status = 'DRAFT', design_json = ?, design_sha256 = ?, html_oss_ref = ?, html_sha256 = ?, html_size = ?,
				     renderer_version = ?, summary = ?, change_summary = ?, requirement_count = ?, open_question_count = ?,
				     blocking_question_count = ?, ai_session_id = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
				 WHERE id = ? AND workspace_id = ? AND version = ?`,
				canonicalStr, designSha, so.OssRef, htmlSha, so.Size,
				PrdRendererVersion, summaryStr, csArg, reqCnt, openCnt, blockCnt, aiArg, actorID,
				vr.ID, workspaceID, vr.Version,
			)
			if uErr != nil {
				txErr = result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
				return uErr
			}
			if aff, _ := res.RowsAffected(); aff == 0 {
				txErr = result.FromErrorDef(result.ErrPrdVersionConflict, http.StatusOK)
				return txErr
			}
			savedID = vr.ID
		} else {
			var curLatest, curVer int
			if err := d.Store.Conn(txCtx).QueryRowContext(
				txCtx,
				`SELECT latest_version_no, version FROM prd_design WHERE id = ? AND workspace_id = ?`,
				design.ID, workspaceID,
			).Scan(&curLatest, &curVer); err != nil {
				txErr = result.FromErrorDef(result.ErrPrdDesignNotFound, http.StatusOK)
				return err
			}
			nextNo := curLatest + 1
			uRes, uErr := d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`UPDATE prd_design SET latest_version_no = ?, content_language = COALESCE(content_language, ?), modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
				 WHERE id = ? AND workspace_id = ? AND version = ?`,
				nextNo, parsed.Language, actorID, design.ID, workspaceID, curVer,
			)
			if uErr != nil {
				txErr = result.FromErrorDef(result.ErrPrdVersionConflict, http.StatusOK)
				return uErr
			}
			if aff, _ := uRes.RowsAffected(); aff == 0 {
				txErr = result.FromErrorDef(result.ErrPrdVersionConflict, http.StatusOK)
				return txErr
			}
			var srcArg, csArg, aiArg any
			if sourceVersionID != nil {
				srcArg = *sourceVersionID
			}
			if changeSummary != nil {
				csArg = *changeSummary
			}
			if aiSessionID != nil {
				aiArg = *aiSessionID
			}
			insRes, insErr := d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`INSERT INTO prd_design_version
				 (workspace_id, design_id, version_no, status, source_version_id, design_json, design_sha256,
				  html_oss_ref, html_sha256, html_size, renderer_version, summary, change_summary,
				  requirement_count, open_question_count, blocking_question_count, ai_session_id,
				  is_deleted, version, creator_id, modifier_id)
				 VALUES (?, ?, ?, 'DRAFT', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0, ?, ?)`,
				workspaceID, design.ID, nextNo, srcArg, canonicalStr, designSha,
				so.OssRef, htmlSha, so.Size, PrdRendererVersion, summaryStr, csArg,
				reqCnt, openCnt, blockCnt, aiArg, actorID, actorID,
			)
			if insErr != nil {
				txErr = result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
				return insErr
			}
			savedID, _ = insRes.LastInsertId()
		}
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}
	vr, err := loadPrdVersionByID(ctx, d, workspaceID, savedID)
	if err != nil || vr == nil {
		return nil, result.FromErrorDef(result.ErrPrdVersionNotFound, http.StatusOK)
	}
	vo := toPrdVersionVO(vr, true)
	return &vo, nil
}

// FreezePrdDeliveryForDispatch pins the confirmed PRD version to `prd_delivery_binding`, seeds `prd_requirement_acceptance` rows, and returns the frozen package files.
func FreezePrdDeliveryForDispatch(ctx context.Context, d *app.Deps, workspaceID, workitemID, dispatchID int64) (*FrozenPrdPackage, error) {
	design, err := loadPrdDesign(ctx, d, workspaceID, workitemID)
	if err != nil || design == nil || design.DeliveryMode != "PRD_DRIVEN" {
		return nil, nil
	}
	if !design.ConfirmedVersionID.Valid {
		return nil, fmt.Errorf("PRD delivery mode enabled without confirmed version")
	}
	vr, err := loadPrdVersionByID(ctx, d, workspaceID, design.ConfirmedVersionID.Int64)
	if err != nil || vr == nil || vr.Status != "CONFIRMED" {
		return nil, fmt.Errorf("confirmed PRD version %d unavailable", design.ConfirmedVersionID.Int64)
	}
	parsed, _, _, be := parseAndNormalizePrdDesign(vr.DesignJSON)
	if be != nil {
		return nil, fmt.Errorf("invalid confirmed PRD JSON: %s", be.Error())
	}

	var htmlBytes []byte
	if vr.HTMLOssRef.Valid && d.Storage != nil {
		htmlBytes, _ = d.Storage.Get(vr.HTMLOssRef.String)
	}
	if len(htmlBytes) == 0 {
		htmlBytes = []byte(renderPrdHTML(parsed))
	}
	htmlSha := sha256HexBytes(htmlBytes)

	if dispatchID > 0 {
		var existingBindingID int64
		bErr := d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id FROM prd_delivery_binding WHERE workspace_id = ? AND dispatch_id = ?`,
			workspaceID, dispatchID,
		).Scan(&existingBindingID)
		if bErr == sql.ErrNoRows {
			var repoArg, profArg, rootArg, shaArg any
			if design.TargetRepoID.Valid {
				repoArg = design.TargetRepoID.Int64
			}
			if design.TargetProfileID.Valid {
				profArg = design.TargetProfileID.Int64
			}
			if design.TargetAppRoot.Valid {
				rootArg = design.TargetAppRoot.String
			}
			if design.TargetCommitSha.Valid {
				shaArg = design.TargetCommitSha.String
			}
			_, _ = d.Store.Conn(ctx).ExecContext(
				ctx,
				`INSERT INTO prd_delivery_binding
				 (workspace_id, workitem_id, dispatch_id, design_id, design_version_id, version_no,
				  design_sha256, html_sha256, target_repo_id, target_profile_id, target_app_root, target_commit_sha, version)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
				workspaceID, workitemID, dispatchID, design.ID, vr.ID, vr.VersionNo,
				vr.DesignSha256, htmlSha, repoArg, profArg, rootArg, shaArg,
			)
		}
		for _, reqItem := range parsed.Requirements {
			var accID int64
			aErr := d.Store.Conn(ctx).QueryRowContext(
				ctx,
				`SELECT id FROM prd_requirement_acceptance WHERE workspace_id = ? AND dispatch_id = ? AND requirement_key = ?`,
				workspaceID, dispatchID, reqItem.Key,
			).Scan(&accID)
			if aErr == sql.ErrNoRows {
				verdict := "NOT_VERIFIED"
				var naReason any
				if reqItem.Excluded {
					verdict = "NOT_APPLICABLE"
					naReason = "excluded in confirmed PRD design"
				}
				_, _ = d.Store.Conn(ctx).ExecContext(
					ctx,
					`INSERT INTO prd_requirement_acceptance
					 (workspace_id, workitem_id, dispatch_id, design_version_id, requirement_key, implementation, verdict, not_applicable_reason, version)
					 VALUES (?, ?, ?, ?, ?, 'NOT_IMPLEMENTED', ?, ?, 0)`,
					workspaceID, workitemID, dispatchID, vr.ID, reqItem.Key, verdict, naReason,
				)
			}
		}
	}

	reqsExport, _ := json.MarshalIndent(map[string]any{
		"designId":        design.ID,
		"designVersionId": vr.ID,
		"versionNo":       vr.VersionNo,
		"designSha256":    vr.DesignSha256,
		"requirements":    parsed.Requirements,
	}, "", "  ")
	targetExport, _ := json.MarshalIndent(map[string]any{
		"targetRepoId":       nullInt64Ptr(design.TargetRepoID),
		"targetProfileId":    nullInt64Ptr(design.TargetProfileID),
		"targetAppRoot":      nullStrPtr(design.TargetAppRoot),
		"targetCommitSha":    nullStrPtr(design.TargetCommitSha),
		"targetProjectNotes": extractTargetProjectNotes(design.TargetConfigJSON),
	}, "", "  ")
	contractMD := fmt.Sprintf("# PRD Acceptance Contract\n\n- Design Version: v%d (sha256: `%s`)\n- Report acceptance results via `POST /api/daemon/dispatches/%d/acceptance?token=<TOKEN>`.\n- Every `PASSED` verdict MUST include non-empty `evidence`.\n", vr.VersionNo, vr.DesignSha256, dispatchID)

	return &FrozenPrdPackage{
		DesignID:           design.ID,
		DesignVersionID:    vr.ID,
		VersionNo:          vr.VersionNo,
		DesignSha256:       vr.DesignSha256,
		HTMLSha256:         htmlSha,
		DesignJSON:         []byte(vr.DesignJSON),
		RequirementsJSON:   reqsExport,
		TargetProjectJSON:  targetExport,
		RenderedHTML:       htmlBytes,
		AcceptanceContract: []byte(contractMD),
	}, nil
}

func registerPrdRoutes(reg *registry.Registry, d *app.Deps) {
	// =========================================================================
	// PrdDesignController (12 routes)
	// =========================================================================

	requireVersionForWorkitem := func(ctx context.Context, wsID, workitemID, versionID int64) (*prdDesignRow, *prdVersionRow, *result.BizError) {
		wi, err := loadActiveWorkitem(ctx, d, workitemID)
		if err != nil || wi == nil || wi.TenantID != wsID {
			return nil, nil, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK)
		}
		design, err := loadPrdDesign(ctx, d, wsID, workitemID)
		if err != nil || design == nil {
			return nil, nil, result.FromErrorDef(result.ErrPrdDesignNotFound, http.StatusOK)
		}
		vr, err := loadPrdVersionByID(ctx, d, wsID, versionID)
		if err != nil || vr == nil || vr.DesignID != design.ID {
			return nil, nil, result.FromErrorDef(result.ErrPrdVersionNotFound, http.StatusOK)
		}
		return design, vr, nil
	}

	// 1. GET /api/workitems/{workitemId}/prd
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdDesignController.getDesign:GET:/api/workitems/{workitemId}/prd",
		Phase:    3, Method: "GET", Path: "/api/workitems/{workitemId}/prd",
	}, "/api/workitems/{workitemId}/prd", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSRead(r, "查看 PRD 设计")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		design, be := getOrCreatePrdDesign(r.Context(), d, wsID, workitemID, p.UserID)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		includeVersions := r.URL.Query().Get("versions") != "false"
		var vers []PrdDesignVersionVO
		if includeVersions {
			vers = listPrdVersions(r.Context(), d, wsID, design.ID)
		}
		result.WriteOK(w, toPrdDesignVO(r.Context(), d, design, vers))
	})

	// 2. GET /api/workitems/{workitemId}/prd/summary
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdDesignController.summary:GET:/api/workitems/{workitemId}/prd/summary",
		Phase:    3, Method: "GET", Path: "/api/workitems/{workitemId}/prd/summary",
	}, "/api/workitems/{workitemId}/prd/summary", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSRead(r, "查看 PRD 设计")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		wi, err := loadActiveWorkitem(r.Context(), d, workitemID)
		if err != nil || wi == nil || wi.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		design, err := loadPrdDesign(r.Context(), d, wsID, workitemID)
		if err != nil || design == nil {
			result.WriteOK[*PrdDesignVO](w, nil)
			return
		}
		vo := toPrdDesignVO(r.Context(), d, design, nil)
		result.WriteOK(w, &vo)
	})

	// 3. PUT /api/workitems/{workitemId}/prd/target
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdDesignController.selectTarget:PUT:/api/workitems/{workitemId}/prd/target",
		Phase:    3, Method: "PUT", Path: "/api/workitems/{workitemId}/prd/target",
	}, "/api/workitems/{workitemId}/prd/target", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "设计 PRD")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			ProfileID    *int64  `json:"profileId"`
			RepoID       *int64  `json:"repoId"`
			AppRoot      *string `json:"appRoot"`
			ProjectNotes *string `json:"projectNotes"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		if req.ProfileID == nil && req.RepoID == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
			return
		}
		design, be := getOrCreatePrdDesign(r.Context(), d, wsID, workitemID, p.UserID)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}

		var repoArg, profArg, rootArg, shaArg, cfgArg any
		if req.ProfileID != nil && *req.ProfileID > 0 {
			var repoID int64
			var appRoot, commitSha string
			err := d.Store.Conn(r.Context()).QueryRowContext(
				r.Context(),
				`SELECT repo_id, app_root, commit_sha FROM frontend_project_profile WHERE id = ? AND workspace_id = ?`,
				*req.ProfileID, wsID,
			).Scan(&repoID, &appRoot, &commitSha)
			if err != nil {
				result.WriteError(w, r, result.FromErrorDef(result.ErrFrontendProjectProfileNotFound, http.StatusOK))
				return
			}
			repoArg = repoID
			profArg = *req.ProfileID
			rootArg = appRoot
			shaArg = commitSha
		} else if req.RepoID != nil && *req.RepoID > 0 {
			var repoExists int
			_ = d.Store.Conn(r.Context()).QueryRowContext(
				r.Context(),
				`SELECT COUNT(1) FROM repo WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
				*req.RepoID, wsID,
			).Scan(&repoExists)
			if repoExists == 0 {
				result.WriteError(w, r, result.FromErrorDef(result.ErrRepoNotFound, http.StatusOK))
				return
			}
			repoArg = *req.RepoID
			appRoot := "."
			if req.AppRoot != nil && strings.TrimSpace(*req.AppRoot) != "" {
				appRoot = strings.TrimSpace(*req.AppRoot)
			}
			rootArg = appRoot
		}
		if req.ProjectNotes != nil {
			b, _ := json.Marshal(map[string]string{"projectNotes": *req.ProjectNotes})
			cfgArg = string(b)
		}

		_, err := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE prd_design
			 SET target_repo_id = ?, target_profile_id = ?, target_app_root = ?, target_commit_sha = ?, target_config_json = ?,
			     modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ? AND workspace_id = ?`,
			repoArg, profArg, rootArg, shaArg, cfgArg, p.UserID, design.ID, wsID,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
			return
		}
		updated, _ := loadPrdDesign(r.Context(), d, wsID, workitemID)
		result.WriteOK(w, toPrdDesignVO(r.Context(), d, updated, listPrdVersions(r.Context(), d, wsID, design.ID)))
	})

	// 4. POST /api/workitems/{workitemId}/prd/versions
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdDesignController.saveDraft:POST:/api/workitems/{workitemId}/prd/versions",
		Phase:    3, Method: "POST", Path: "/api/workitems/{workitemId}/prd/versions",
	}, "/api/workitems/{workitemId}/prd/versions", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "设计 PRD")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			VersionID       *int64  `json:"versionId"`
			ExpectedVersion *int    `json:"expectedVersion"`
			DesignJSON      string  `json:"designJson"`
			ChangeSummary   *string `json:"changeSummary"`
			AiSessionID     *int64  `json:"aiSessionId"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		if strings.TrimSpace(req.DesignJSON) == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
			return
		}
		vo, be := savePrdDraftInternal(r.Context(), d, wsID, workitemID, p.UserID, req.VersionID, req.ExpectedVersion, req.DesignJSON, req.ChangeSummary, req.AiSessionID, nil)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, vo)
	})

	// 5. POST /api/workitems/{workitemId}/prd/versions/{versionId}/draft
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdDesignController.createDraft:POST:/api/workitems/{workitemId}/prd/versions/{versionId}/draft",
		Phase:    3, Method: "POST", Path: "/api/workitems/{workitemId}/prd/versions/{versionId}/draft",
	}, "/api/workitems/{workitemId}/prd/versions/{versionId}/draft", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "设计 PRD")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		versionID, be := httpx.PathInt64(r, "versionId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		_, srcVer, be := requireVersionForWorkitem(r.Context(), wsID, workitemID, versionID)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var csPtr *string
		if cs := strings.TrimSpace(r.URL.Query().Get("changeSummary")); cs != "" {
			csPtr = &cs
		}
		vo, be := savePrdDraftInternal(r.Context(), d, wsID, workitemID, p.UserID, nil, nil, srcVer.DesignJSON, csPtr, nil, &srcVer.ID)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, vo)
	})

	// 6. GET /api/workitems/{workitemId}/prd/versions
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdDesignController.listVersions:GET:/api/workitems/{workitemId}/prd/versions",
		Phase:    3, Method: "GET", Path: "/api/workitems/{workitemId}/prd/versions",
	}, "/api/workitems/{workitemId}/prd/versions", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSRead(r, "查看 PRD 设计")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		wi, err := loadActiveWorkitem(r.Context(), d, workitemID)
		if err != nil || wi == nil || wi.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		design, _ := loadPrdDesign(r.Context(), d, wsID, workitemID)
		if design == nil {
			result.WriteOK(w, []PrdDesignVersionVO{})
			return
		}
		result.WriteOK(w, listPrdVersions(r.Context(), d, wsID, design.ID))
	})

	// 7. GET /api/workitems/{workitemId}/prd/versions/{versionId}
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdDesignController.getVersion:GET:/api/workitems/{workitemId}/prd/versions/{versionId}",
		Phase:    3, Method: "GET", Path: "/api/workitems/{workitemId}/prd/versions/{versionId}",
	}, "/api/workitems/{workitemId}/prd/versions/{versionId}", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSRead(r, "查看 PRD 设计")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		versionID, be := httpx.PathInt64(r, "versionId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		_, vr, be := requireVersionForWorkitem(r.Context(), wsID, workitemID, versionID)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, toPrdVersionVO(vr, true))
	})

	// 8. POST /api/workitems/{workitemId}/prd/versions/{versionId}/review
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdDesignController.submitForReview:POST:/api/workitems/{workitemId}/prd/versions/{versionId}/review",
		Phase:    3, Method: "POST", Path: "/api/workitems/{workitemId}/prd/versions/{versionId}/review",
	}, "/api/workitems/{workitemId}/prd/versions/{versionId}/review", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "设计 PRD")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		versionID, be := httpx.PathInt64(r, "versionId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		_, vr, be := requireVersionForWorkitem(r.Context(), wsID, workitemID, versionID)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if vr.Status == "CONFIRMED" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrPrdVersionImmutable, http.StatusOK))
			return
		}
		if vr.Status == "DRAFT" {
			_, _ = d.Store.Conn(r.Context()).ExecContext(
				r.Context(),
				`UPDATE prd_design_version SET status = 'PENDING_REVIEW', modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP WHERE id = ? AND workspace_id = ?`,
				p.UserID, vr.ID, wsID,
			)
			vr, _ = loadPrdVersionByID(r.Context(), d, wsID, vr.ID)
		}
		result.WriteOK(w, toPrdVersionVO(vr, true))
	})

	// 9. POST /api/workitems/{workitemId}/prd/confirm
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdDesignController.confirm:POST:/api/workitems/{workitemId}/prd/confirm",
		Phase:    3, Method: "POST", Path: "/api/workitems/{workitemId}/prd/confirm",
	}, "/api/workitems/{workitemId}/prd/confirm", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "设计 PRD")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			VersionID           *int64 `json:"versionId"`
			ExpectedDigest      string `json:"expectedDigest"`
			DeliveryMode        string `json:"deliveryMode"`
			IgnoreOpenQuestions bool   `json:"ignoreOpenQuestions"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil || req.VersionID == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
			return
		}
		design, vr, be := requireVersionForWorkitem(r.Context(), wsID, workitemID, *req.VersionID)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if exp := strings.TrimSpace(req.ExpectedDigest); exp != "" && !strings.EqualFold(exp, vr.DesignSha256) {
			result.WriteError(w, r, result.FromErrorDef(result.ErrPrdDigestMismatch, http.StatusOK))
			return
		}
		mode := strings.ToUpper(strings.TrimSpace(req.DeliveryMode))
		if mode == "" {
			mode = "PRD_DRIVEN"
		}
		if mode != "LEGACY" && mode != "PRD_DRIVEN" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
			return
		}
		if mode == "PRD_DRIVEN" && !design.TargetRepoID.Valid && !design.TargetProfileID.Valid {
			result.WriteError(w, r, result.FromErrorDef(result.ErrPrdTargetProjectRequired, http.StatusOK))
			return
		}
		parsed, _, _, be := parseAndNormalizePrdDesign(vr.DesignJSON)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if be := validatePrdForConfirmation(parsed, req.IgnoreOpenQuestions); be != nil {
			result.WriteError(w, r, be)
			return
		}

		nowStr := nowMillisStr()
		_ = d.Store.WithTx(r.Context(), func(txCtx context.Context) error {
			if vr.Status != "CONFIRMED" {
				_, _ = d.Store.Conn(txCtx).ExecContext(
					txCtx,
					`UPDATE prd_design_version
					 SET status = 'CONFIRMED', confirmed_by = ?, confirmed_at = ?, confirmed_sha256 = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
					 WHERE id = ? AND workspace_id = ?`,
					p.UserID, nowStr, vr.DesignSha256, p.UserID, vr.ID, wsID,
				)
			}
			_, _ = d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`UPDATE prd_design
				 SET confirmed_version_id = ?, delivery_mode = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
				 WHERE id = ? AND workspace_id = ?`,
				vr.ID, mode, p.UserID, design.ID, wsID,
			)
			return nil
		})
		recordAuditLog(r.Context(), d, wsID, p.UserID, "PRD", "CONFIRM_VERSION", "workitem", workitemID, map[string]any{
			"versionId":    vr.ID,
			"versionNo":    vr.VersionNo,
			"designSha256": vr.DesignSha256,
			"deliveryMode": mode,
		})
		updatedVer, _ := loadPrdVersionByID(r.Context(), d, wsID, vr.ID)
		result.WriteOK(w, toPrdVersionVO(updatedVer, true))
	})

	// 10. GET /api/workitems/{workitemId}/prd/versions/{versionId}/html
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdDesignController.html:GET:/api/workitems/{workitemId}/prd/versions/{versionId}/html",
		Phase:    3, Method: "GET", Path: "/api/workitems/{workitemId}/prd/versions/{versionId}/html",
	}, "/api/workitems/{workitemId}/prd/versions/{versionId}/html", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSRead(r, "查看 PRD 设计")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		versionID, be := httpx.PathInt64(r, "versionId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		_, vr, be := requireVersionForWorkitem(r.Context(), wsID, workitemID, versionID)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var htmlBytes []byte
		if vr.HTMLOssRef.Valid && d.Storage != nil {
			if data, gErr := d.Storage.Get(vr.HTMLOssRef.String); gErr == nil {
				if !vr.HTMLSha256.Valid || sha256HexBytes(data) == vr.HTMLSha256.String {
					htmlBytes = data
				}
			}
		}
		if len(htmlBytes) == 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrPrdHtmlUnreadable, http.StatusOK))
			return
		}
		w.Header().Set("Content-Type", "text/html;charset=UTF-8")
		w.Header().Set("Content-Security-Policy", "sandbox allow-scripts; default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src data: blob:; frame-src about:; connect-src 'none'; base-uri 'none'; form-action 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Cache-Control", "private, max-age=60")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(htmlBytes)
	})

	// 11. GET /api/workitems/{workitemId}/prd/deliveries
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdDesignController.deliveries:GET:/api/workitems/{workitemId}/prd/deliveries",
		Phase:    3, Method: "GET", Path: "/api/workitems/{workitemId}/prd/deliveries",
	}, "/api/workitems/{workitemId}/prd/deliveries", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSRead(r, "查看 PRD 设计")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		limit := httpx.QueryInt(r, "limit", 20)
		if limit < 1 {
			limit = 20
		}
		if limit > 100 {
			limit = 100
		}
		rows, err := d.Store.Conn(r.Context()).QueryContext(
			r.Context(),
			`SELECT dispatch_id, workitem_id, design_id, design_version_id, version_no, design_sha256, target_repo_id, target_app_root, target_commit_sha, gmt_create
			 FROM prd_delivery_binding WHERE workspace_id = ? AND workitem_id = ? ORDER BY id DESC LIMIT ?`,
			wsID, workitemID, limit,
		)
		out := make([]PrdDeliveryBindingVO, 0)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var b PrdDeliveryBindingVO
				var repoID sql.NullInt64
				var appRoot, commitSha sql.NullString
				var gmt string
				if rows.Scan(&b.DispatchID, &b.WorkitemID, &b.DesignID, &b.DesignVersionID, &b.VersionNo, &b.DesignSha256, &repoID, &appRoot, &commitSha, &gmt) == nil {
					b.TargetRepoID = nullInt64Ptr(repoID)
					b.TargetAppRoot = nullStrPtr(appRoot)
					b.TargetCommitSha = nullStrPtr(commitSha)
					b.GmtCreate = formatDBTime(gmt)
					out = append(out, b)
				}
			}
		}
		result.WriteOK(w, out)
	})

	// 12. GET /api/workitems/{workitemId}/prd/deliveries/{dispatchId}/acceptance
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdDesignController.acceptance:GET:/api/workitems/{workitemId}/prd/deliveries/{dispatchId}/acceptance",
		Phase:    3, Method: "GET", Path: "/api/workitems/{workitemId}/prd/deliveries/{dispatchId}/acceptance",
	}, "/api/workitems/{workitemId}/prd/deliveries/{dispatchId}/acceptance", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSRead(r, "查看 PRD 设计")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		dispatchID, be := httpx.PathInt64(r, "dispatchId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}

		var (
			designVersionID int64
			versionNo       int
			designSha       string
			repoID          sql.NullInt64
			appRoot         sql.NullString
			commitSha       sql.NullString
		)
		err := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT design_version_id, version_no, design_sha256, target_repo_id, target_app_root, target_commit_sha
			 FROM prd_delivery_binding WHERE workspace_id = ? AND workitem_id = ? AND dispatch_id = ?`,
			wsID, workitemID, dispatchID,
		).Scan(&designVersionID, &versionNo, &designSha, &repoID, &appRoot, &commitSha)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrPrdAcceptanceNotFound, http.StatusOK))
			return
		}
		vr, _ := loadPrdVersionByID(r.Context(), d, wsID, designVersionID)
		reqMeta := make(map[string]PrdRequirement)
		if vr != nil {
			if parsed, _, _, pBe := parseAndNormalizePrdDesign(vr.DesignJSON); pBe == nil {
				for _, rq := range parsed.Requirements {
					reqMeta[rq.Key] = rq
				}
			}
		}

		rows, err := d.Store.Conn(r.Context()).QueryContext(
			r.Context(),
			`SELECT id, requirement_key, implementation, verdict, note, not_applicable_reason, evidence_json, reported_at
			 FROM prd_requirement_acceptance WHERE workspace_id = ? AND dispatch_id = ? ORDER BY id ASC`,
			wsID, dispatchID,
		)
		reqVOs := make([]RequirementAcceptanceVO, 0)
		var passed, failed, notVer, notApp int
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var id int64
				var key, impl, verd string
				var note, naReason, evJSON, repAt sql.NullString
				if rows.Scan(&id, &key, &impl, &verd, &note, &naReason, &evJSON, &repAt) != nil {
					continue
				}
				meta := reqMeta[key]
				var prioPtr *string
				if strings.TrimSpace(meta.Priority) != "" {
					pr := meta.Priority
					prioPtr = &pr
				}
				evs := make([]RequirementAcceptanceEvidenceVO, 0)
				if evJSON.Valid && strings.TrimSpace(evJSON.String) != "" {
					var rawEvs []struct {
						Kind  string  `json:"kind"`
						Ref   string  `json:"ref"`
						Title *string `json:"title"`
					}
					if json.Unmarshal([]byte(evJSON.String), &rawEvs) == nil {
						for _, rev := range rawEvs {
							evVO := RequirementAcceptanceEvidenceVO{Kind: rev.Kind, Ref: rev.Ref, Title: rev.Title}
							if rev.Kind == "ARTIFACT" && d.Storage != nil {
								if artID, pErr := strconv.ParseInt(rev.Ref, 10, 64); pErr == nil {
									var ossRef sql.NullString
									if d.Store.Conn(r.Context()).QueryRowContext(
										r.Context(),
										`SELECT oss_ref FROM artifact WHERE id = ? AND tenant_id = ?`,
										artID, wsID,
									).Scan(&ossRef) == nil && ossRef.Valid {
										if u, uErr := d.Storage.PresignGet(ossRef.String, 600); uErr == nil {
											evVO.URL = &u
										}
									}
								}
							}
							evs = append(evs, evVO)
						}
					}
				}
				var repMillis *int64
				if repAt.Valid {
					if t, ok := parseTimeAny(repAt.String); ok {
						ms := t.UnixMilli()
						repMillis = &ms
					}
				}
				switch verd {
				case "PASSED":
					passed++
				case "FAILED":
					failed++
				case "NOT_APPLICABLE":
					notApp++
				default:
					notVer++
				}
				reqVOs = append(reqVOs, RequirementAcceptanceVO{
					ID:                  id,
					DispatchID:          dispatchID,
					DesignVersionID:     designVersionID,
					RequirementKey:      key,
					RequirementTitle:    meta.Title,
					Priority:            prioPtr,
					Excluded:            meta.Excluded,
					Implementation:      impl,
					Verdict:             verd,
					Note:                nullStrPtr(note),
					NotApplicableReason: nullStrPtr(naReason),
					Evidence:            evs,
					Verified:            verd != "NOT_VERIFIED",
					ReportedAt:          repMillis,
				})
			}
		}

		total := len(reqVOs)
		result.WriteOK(w, PrdDeliveryAcceptanceVO{
			DispatchID:      dispatchID,
			DesignVersionID: designVersionID,
			VersionNo:       versionNo,
			DesignSha256:    designSha,
			TargetRepoID:    nullInt64Ptr(repoID),
			TargetAppRoot:   nullStrPtr(appRoot),
			TargetCommitSha: nullStrPtr(commitSha),
			Requirements:    reqVOs,
			Total:           total,
			Passed:          passed,
			Failed:          failed,
			NotVerified:     notVer,
			NotApplicable:   notApp,
			Complete:        total > 0 && notVer == 0,
		})
	})

	// =========================================================================
	// DaemonPrdAcceptanceController (1 route)
	// =========================================================================

	// 13. POST /api/daemon/dispatches/{dispatchId}/acceptance
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.DaemonPrdAcceptanceController.report:POST:/api/daemon/dispatches/{dispatchId}/acceptance",
		Phase:    3, Method: "POST", Path: "/api/daemon/dispatches/{dispatchId}/acceptance",
	}, "/api/daemon/dispatches/{dispatchId}/acceptance", func(w http.ResponseWriter, r *http.Request) {
		dispatchID, be := httpx.PathInt64(r, "dispatchId")
		if be != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		auth := AuthenticateDaemon(r.Context(), d, dispatchID, r.URL.Query().Get("token"))
		if !auth.Success {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if auth.SourceType != "WORKITEM" || isDaemonMutationFenced(r.Context(), d, dispatchID) {
			result.WriteJSON(w, http.StatusForbidden, map[string]any{"error": "acceptance is writable only by an active workitem dispatch"})
			return
		}
		type evInput struct {
			Kind  string  `json:"kind"`
			Ref   string  `json:"ref"`
			Title *string `json:"title,omitempty"`
		}
		type reportInput struct {
			RequirementKey      string    `json:"requirementKey"`
			Implementation      string    `json:"implementation"`
			Verdict             string    `json:"verdict"`
			Note                *string   `json:"note"`
			NotApplicableReason *string   `json:"notApplicableReason"`
			Evidence            []evInput `json:"evidence"`
		}
		var reports []reportInput
		if rBe := httpx.ReadJSON(r, &reports); rBe != nil {
			result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
			return
		}
		writeDaemonBiz := func(def result.ErrorDef) {
			result.WriteJSON(w, http.StatusBadRequest, map[string]any{
				"error":      def.DefaultZh,
				"code":       def.Code,
				"messageKey": def.MessageKey,
			})
		}

		validImpl := map[string]bool{"IMPLEMENTED": true, "PARTIAL": true, "NOT_IMPLEMENTED": true}
		validVerdict := map[string]bool{"PASSED": true, "FAILED": true, "NOT_VERIFIED": true, "NOT_APPLICABLE": true}
		validEvKind := map[string]bool{"ARTIFACT": true, "CODE": true, "COMMIT": true, "MR": true, "TEST": true, "URL": true}

		for _, rep := range reports {
			impl := strings.ToUpper(strings.TrimSpace(rep.Implementation))
			verd := strings.ToUpper(strings.TrimSpace(rep.Verdict))
			if !validImpl[impl] {
				writeDaemonBiz(result.ErrPrdAcceptanceInvalidImplementation)
				return
			}
			if !validVerdict[verd] {
				writeDaemonBiz(result.ErrPrdAcceptanceInvalidVerdict)
				return
			}
			if verd == "PASSED" && len(rep.Evidence) == 0 {
				writeDaemonBiz(result.ErrPrdAcceptanceEvidenceRequired)
				return
			}
			if verd == "NOT_APPLICABLE" && (rep.NotApplicableReason == nil || strings.TrimSpace(*rep.NotApplicableReason) == "") {
				writeDaemonBiz(result.ErrPrdAcceptanceReasonRequired)
				return
			}
			for _, ev := range rep.Evidence {
				if !validEvKind[strings.ToUpper(strings.TrimSpace(ev.Kind))] || strings.TrimSpace(ev.Ref) == "" {
					writeDaemonBiz(result.ErrPrdAcceptanceInvalidEvidence)
					return
				}
			}
			var rowID int64
			err := d.Store.Conn(r.Context()).QueryRowContext(
				r.Context(),
				`SELECT id FROM prd_requirement_acceptance WHERE workspace_id = ? AND dispatch_id = ? AND requirement_key = ?`,
				auth.TenantID, dispatchID, strings.TrimSpace(rep.RequirementKey),
			).Scan(&rowID)
			if err != nil {
				writeDaemonBiz(result.ErrPrdAcceptanceUnknownRequirement)
				return
			}
		}

		nowStr := nowMillisStr()
		for _, rep := range reports {
			var noteArg, naArg, evArg any
			if rep.Note != nil {
				noteArg = *rep.Note
			}
			if rep.NotApplicableReason != nil {
				naArg = *rep.NotApplicableReason
			}
			if len(rep.Evidence) > 0 {
				if b, err := json.Marshal(rep.Evidence); err == nil {
					evArg = string(b)
				}
			}
			_, _ = d.Store.Conn(r.Context()).ExecContext(
				r.Context(),
				`UPDATE prd_requirement_acceptance
				 SET implementation = ?, verdict = ?, note = ?, not_applicable_reason = ?, evidence_json = ?,
				     reported_at = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
				 WHERE workspace_id = ? AND dispatch_id = ? AND requirement_key = ?`,
				strings.ToUpper(strings.TrimSpace(rep.Implementation)),
				strings.ToUpper(strings.TrimSpace(rep.Verdict)),
				noteArg, naArg, evArg, nowStr, auth.AgentID,
				auth.TenantID, dispatchID, strings.TrimSpace(rep.RequirementKey),
			)
		}
		result.WriteJSON(w, http.StatusOK, map[string]any{
			"dispatchId": dispatchID,
			"reported":   len(reports),
		})
	})

	// =========================================================================
	// PrdConversationController (14 routes)
	// =========================================================================

	registerPrdConversationRoutes(reg, d)
}

type prdConvTurnVO struct {
	ID              int64   `json:"id"`
	ConversationID  int64   `json:"conversationId"`
	Direction       string  `json:"direction"`
	Content         *string `json:"content"`
	ExternalMsgID   *string `json:"externalMsgId"`
	SubmittedUserID *int64  `json:"submittedUserId"`
	Status          string  `json:"status"`
	Error           *string `json:"error"`
	GmtCreate       string  `json:"gmtCreate"`
}

type prdAttachmentVO struct {
	ID             int64  `json:"id"`
	ConversationID int64  `json:"conversationId"`
	TurnID         *int64 `json:"turnId"`
	UploaderUserID int64  `json:"uploaderUserId"`
	Name           string `json:"name"`
	ContentType    string `json:"contentType"`
	SizeBytes      int64  `json:"sizeBytes"`
	Previewable    bool   `json:"previewable"`
	GmtCreate      string `json:"gmtCreate"`
}

func selectOnlineExecutorForAgent(ctx context.Context, d *app.Deps, tenantID, agentID int64, stickyExecID *int64) *int64 {
	isOnline := func(eid int64) bool {
		if eid <= 0 {
			return false
		}
		if d.IsExecutorOnline != nil && d.IsExecutorOnline(eid) {
			return true
		}
		var st string
		err := d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT status FROM executor WHERE id = ? AND tenant_id = ? AND agent_id = ? AND is_deleted = 0`,
			eid, tenantID, agentID,
		).Scan(&st)
		return err == nil && (st == "ONLINE" || st == "BUSY")
	}
	if stickyExecID != nil && isOnline(*stickyExecID) {
		return stickyExecID
	}
	if d.OnlineExecutorIDs != nil {
		if ids := d.OnlineExecutorIDs(agentID); len(ids) > 0 {
			chosen := ids[0]
			return &chosen
		}
	}
	var eid int64
	if d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM executor WHERE tenant_id = ? AND agent_id = ? AND is_deleted = 0 AND status IN ('ONLINE', 'BUSY') ORDER BY id ASC LIMIT 1`,
		tenantID, agentID,
	).Scan(&eid) == nil && eid > 0 {
		return &eid
	}
	return nil
}

func registerPrdConversationRoutes(reg *registry.Registry, d *app.Deps) {
	requireDesignForConv := func(ctx context.Context, wsID, workitemID int64) (*prdDesignRow, *result.BizError) {
		wi, err := loadActiveWorkitem(ctx, d, workitemID)
		if err != nil || wi == nil || wi.TenantID != wsID {
			return nil, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK)
		}
		design, err := loadPrdDesign(ctx, d, wsID, workitemID)
		if err != nil || design == nil {
			return nil, result.FromErrorDef(result.ErrPrdDesignNotFound, http.StatusOK)
		}
		return design, nil
	}

	requirePrdConversation := func(ctx context.Context, wsID, workitemID, convID int64) (int64, *result.BizError) {
		if _, be := requireDesignForConv(ctx, wsID, workitemID); be != nil {
			return 0, be
		}
		var agentID int64
		err := d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT agent_id FROM agent_conversation WHERE id = ? AND tenant_id = ? AND channel = ? AND biz_ref_type = 'WORKITEM' AND biz_ref_id = ? AND deleted_at IS NULL`,
			convID, wsID, prdConversationChan, workitemID,
		).Scan(&agentID)
		if err != nil {
			return 0, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
		}
		return agentID, nil
	}

	ensurePrdConversation := func(ctx context.Context, wsID, workitemID, agentID int64) (int64, string, *result.BizError) {
		if _, be := requireDesignForConv(ctx, wsID, workitemID); be != nil {
			return 0, "", be
		}
		var onlineVerID sql.NullInt64
		if err := d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT online_version_id FROM agent WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
			agentID, wsID,
		).Scan(&onlineVerID); err != nil || !onlineVerID.Valid {
			return 0, "", result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
		}

		var convID int64
		var chanConvID string
		var stickyExec sql.NullInt64
		err := d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id, channel_conversation_id, executor_id FROM agent_conversation
			 WHERE tenant_id = ? AND channel = ? AND biz_ref_type = 'WORKITEM' AND biz_ref_id = ? AND agent_id = ? AND deleted_at IS NULL
			 ORDER BY id DESC LIMIT 1`,
			wsID, prdConversationChan, workitemID, agentID,
		).Scan(&convID, &chanConvID, &stickyExec)
		var stickyPtr *int64
		if stickyExec.Valid {
			v := stickyExec.Int64
			stickyPtr = &v
		}
		chosenExec := selectOnlineExecutorForAgent(ctx, d, wsID, agentID, stickyPtr)
		if chosenExec == nil {
			return 0, "", result.FromErrorDef(result.ErrClarificationExecutorOffline, http.StatusOK)
		}
		if err == nil && convID > 0 {
			return convID, chanConvID, nil
		}
		chanConvID = uuid.NewString()
		res, insErr := d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO agent_conversation
			 (tenant_id, agent_id, agent_version_id, channel, biz_ref_type, biz_ref_id, channel_conversation_id, executor_id, status, last_turn_at, version)
			 VALUES (?, ?, ?, ?, 'WORKITEM', ?, ?, ?, 'ACTIVE', CURRENT_TIMESTAMP, 0)`,
			wsID, agentID, onlineVerID.Int64, prdConversationChan, workitemID, chanConvID, *chosenExec,
		)
		if insErr != nil {
			return 0, "", result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
		}
		newID, _ := res.LastInsertId()
		return newID, chanConvID, nil
	}

	loadTurnPage := func(ctx context.Context, wsID, convID int64, beforeTurnID *int64, limit int) ([]prdConvTurnVO, bool, *int64, map[string]string, map[string][]prdAttachmentVO) {
		if limit <= 0 || limit > 100 {
			limit = 50
		}
		q := `SELECT id, conversation_id, direction, content, external_msg_id, submitted_user_id, status, error, gmt_create
		      FROM agent_conversation_turn WHERE tenant_id = ? AND conversation_id = ?`
		args := []any{wsID, convID}
		if beforeTurnID != nil && *beforeTurnID > 0 {
			q += ` AND id < ?`
			args = append(args, *beforeTurnID)
		}
		q += ` ORDER BY id DESC LIMIT ?`
		args = append(args, limit+1)

		rows, err := d.Store.Conn(ctx).QueryContext(ctx, q, args...)
		turns := make([]prdConvTurnVO, 0)
		hasMore := false
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var t prdConvTurnVO
				var content, extID, errStr sql.NullString
				var subUID sql.NullInt64
				var gmt string
				if rows.Scan(&t.ID, &t.ConversationID, &t.Direction, &content, &extID, &subUID, &t.Status, &errStr, &gmt) == nil {
					t.Content = nullStrPtr(content)
					t.ExternalMsgID = nullStrPtr(extID)
					t.SubmittedUserID = nullInt64Ptr(subUID)
					t.Error = nullStrPtr(errStr)
					t.GmtCreate = formatDBTime(gmt)
					turns = append(turns, t)
				}
			}
		}
		if len(turns) > limit {
			hasMore = true
			turns = turns[:limit]
		}
		// Reverse to chronological ascending order
		for i, j := 0, len(turns)-1; i < j; i, j = i+1, j-1 {
			turns[i], turns[j] = turns[j], turns[i]
		}
		var nextBefore *int64
		if hasMore && len(turns) > 0 {
			nb := turns[0].ID
			nextBefore = &nb
		}

		participants := make(map[string]string)
		attachments := make(map[string][]prdAttachmentVO)
		for _, t := range turns {
			if t.SubmittedUserID != nil {
				uidKey := strconv.FormatInt(*t.SubmittedUserID, 10)
				if _, ok := participants[uidKey]; !ok {
					if nm := resolveActorName(ctx, d, "HUMAN", *t.SubmittedUserID); nm != "" {
						participants[uidKey] = nm
					}
				}
			}
			aRows, aErr := d.Store.Conn(ctx).QueryContext(
				ctx,
				`SELECT id, conversation_id, turn_id, uploader_user_id, name, content_type, size_bytes, previewable, gmt_create
				 FROM clarification_attachment WHERE tenant_id = ? AND conversation_id = ? AND turn_id = ? AND deleting_at IS NULL ORDER BY id ASC`,
				wsID, convID, t.ID,
			)
			if aErr == nil {
				list := make([]prdAttachmentVO, 0)
				for aRows.Next() {
					var av prdAttachmentVO
					var tid sql.NullInt64
					var prev int
					var gmt string
					if aRows.Scan(&av.ID, &av.ConversationID, &tid, &av.UploaderUserID, &av.Name, &av.ContentType, &av.SizeBytes, &prev, &gmt) == nil {
						av.TurnID = nullInt64Ptr(tid)
						av.Previewable = prev == 1
						av.GmtCreate = formatDBTime(gmt)
						list = append(list, av)
					}
				}
				aRows.Close()
				if len(list) > 0 {
					attachments[strconv.FormatInt(t.ID, 10)] = list
				}
			}
		}
		return turns, hasMore, nextBefore, participants, attachments
	}

	// 14. POST /api/workitems/{workitemId}/prd/conversation/browser-check
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdConversationController.checkBrowser:POST:/api/workitems/{workitemId}/prd/conversation/browser-check",
		Phase:    3, Method: "POST", Path: "/api/workitems/{workitemId}/prd/conversation/browser-check",
	}, "/api/workitems/{workitemId}/prd/conversation/browser-check", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSWrite(r, "设计 PRD")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if _, be := requireDesignForConv(r.Context(), wsID, workitemID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			AgentID *int64 `json:"agentId"`
			Browser *struct {
				Mode    string `json:"mode"`
				SkillID *int64 `json:"skillId"`
			} `json:"browser"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil || req.AgentID == nil || req.Browser == nil || strings.EqualFold(req.Browser.Mode, "CODE_ONLY") {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
			return
		}
		var onlineVer sql.NullInt64
		if err := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT online_version_id FROM agent WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
			*req.AgentID, wsID,
		).Scan(&onlineVer); err != nil || !onlineVer.Valid {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
			return
		}
		execID := selectOnlineExecutorForAgent(r.Context(), d, wsID, *req.AgentID, nil)
		if execID == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrClarificationExecutorOffline, http.StatusOK))
			return
		}
		result.WriteOK(w, map[string]any{
			"executorId": *execID,
			"result": map[string]any{
				"success": true,
				"message": "ok",
			},
		})
	})

	// 15. GET /api/workitems/{workitemId}/prd/conversation/selection
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdConversationController.selection:GET:/api/workitems/{workitemId}/prd/conversation/selection",
		Phase:    3, Method: "GET", Path: "/api/workitems/{workitemId}/prd/conversation/selection",
	}, "/api/workitems/{workitemId}/prd/conversation/selection", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSWrite(r, "设计 PRD")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if _, be := requireDesignForConv(r.Context(), wsID, workitemID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		var agentID int64
		err := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT agent_id FROM agent_conversation
			 WHERE tenant_id = ? AND channel = ? AND biz_ref_type = 'WORKITEM' AND biz_ref_id = ? AND deleted_at IS NULL
			 ORDER BY id DESC LIMIT 1`,
			wsID, prdConversationChan, workitemID,
		).Scan(&agentID)
		if err != nil {
			result.WriteOK[any](w, nil)
			return
		}
		var squadID int64
		if d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT squad_id FROM squad_member WHERE tenant_id = ? AND agent_id = ? ORDER BY id ASC LIMIT 1`,
			wsID, agentID,
		).Scan(&squadID) != nil {
			result.WriteOK[any](w, nil)
			return
		}
		result.WriteOK(w, map[string]any{"agentId": agentID, "squadId": squadID})
	})

	// 16. GET /api/workitems/{workitemId}/prd/conversation
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdConversationController.historyBounded:GET:/api/workitems/{workitemId}/prd/conversation",
		Phase:    3, Method: "GET", Path: "/api/workitems/{workitemId}/prd/conversation",
	}, "/api/workitems/{workitemId}/prd/conversation", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSWrite(r, "设计 PRD")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if _, be := requireDesignForConv(r.Context(), wsID, workitemID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		agentIDPtr := httpx.QueryInt64Ptr(r, "agentId")
		if agentIDPtr == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
			return
		}
		var convID int64
		err := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT id FROM agent_conversation
			 WHERE tenant_id = ? AND channel = ? AND biz_ref_type = 'WORKITEM' AND biz_ref_id = ? AND agent_id = ? AND deleted_at IS NULL
			 ORDER BY id DESC LIMIT 1`,
			wsID, prdConversationChan, workitemID, *agentIDPtr,
		).Scan(&convID)
		if err != nil || convID <= 0 {
			result.WriteOK(w, map[string]any{
				"id":               nil,
				"turns":            []prdConvTurnVO{},
				"participants":     map[string]string{},
				"attachments":      map[string][]prdAttachmentVO{},
				"turnsHasMore":     false,
				"nextBeforeTurnId": nil,
				"processingTurnId": nil,
				"processingStatus": nil,
			})
			return
		}
		turns, hasMore, nextBefore, parts, atts := loadTurnPage(r.Context(), wsID, convID, nil, 50)
		var procID sql.NullInt64
		var procSt sql.NullString
		_ = d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT id, status FROM agent_conversation_turn
			 WHERE tenant_id = ? AND conversation_id = ? AND status IN ('PENDING', 'RUNNING')
			 ORDER BY id DESC LIMIT 1`,
			wsID, convID,
		).Scan(&procID, &procSt)
		result.WriteOK(w, map[string]any{
			"id":               convID,
			"turns":            turns,
			"participants":     parts,
			"attachments":      atts,
			"turnsHasMore":     hasMore,
			"nextBeforeTurnId": nextBefore,
			"processingTurnId": nullInt64Ptr(procID),
			"processingStatus": nullStrPtr(procSt),
		})
	})

	// 17. POST /api/workitems/{workitemId}/prd/conversation
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdConversationController.send:POST:/api/workitems/{workitemId}/prd/conversation",
		Phase:    3, Method: "POST", Path: "/api/workitems/{workitemId}/prd/conversation",
	}, "/api/workitems/{workitemId}/prd/conversation", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "设计 PRD")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			AgentID         *int64  `json:"agentId"`
			Content         string  `json:"content"`
			ClientMessageID string  `json:"clientMessageId"`
			AttachmentIDs   []int64 `json:"attachmentIds"`
			Browser         any     `json:"browser"`
			Element         any     `json:"element"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		if req.AgentID == nil || strings.TrimSpace(req.ClientMessageID) == "" ||
			(strings.TrimSpace(req.Content) == "" && len(req.AttachmentIDs) == 0) {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
			return
		}
		convID, _, be := ensurePrdConversation(r.Context(), wsID, workitemID, *req.AgentID)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		extID := fmt.Sprintf("web-prd:%d:%d:%s", convID, p.UserID, strings.TrimSpace(req.ClientMessageID))

		var existingTurnID, existingConvID int64
		var existingSubUID sql.NullInt64
		var existingDir string
		err := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT id, conversation_id, submitted_user_id, direction FROM agent_conversation_turn WHERE tenant_id = ? AND external_msg_id = ?`,
			wsID, extID,
		).Scan(&existingTurnID, &existingConvID, &existingSubUID, &existingDir)
		if err == nil {
			if existingConvID != convID || !existingSubUID.Valid || existingSubUID.Int64 != p.UserID || existingDir != "IN" {
				result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
				return
			}
			result.WriteOK[any](w, nil)
			return
		}

		ctxJSON, _ := json.Marshal(map[string]any{
			"userMessage": req.Content,
			"browser":     req.Browser,
			"element":     req.Element,
		})
		res, insErr := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO agent_conversation_turn
			 (tenant_id, conversation_id, direction, content, external_msg_id, source_context, submitted_user_id, status)
			 VALUES (?, ?, 'IN', ?, ?, ?, ?, 'PENDING')`,
			wsID, convID, req.Content, extID, string(ctxJSON), p.UserID,
		)
		if insErr != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
			return
		}
		turnID, _ := res.LastInsertId()
		for _, aid := range req.AttachmentIDs {
			_, _ = d.Store.Conn(r.Context()).ExecContext(
				r.Context(),
				`UPDATE clarification_attachment SET turn_id = ?
				 WHERE id = ? AND tenant_id = ? AND conversation_id = ? AND uploader_user_id = ? AND turn_id IS NULL AND deleting_at IS NULL`,
				turnID, aid, wsID, convID, p.UserID,
			)
		}
		result.WriteOK[any](w, nil)
	})

	// 18. POST /api/workitems/{workitemId}/prd/conversation/prepare
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdConversationController.prepare:POST:/api/workitems/{workitemId}/prd/conversation/prepare",
		Phase:    3, Method: "POST", Path: "/api/workitems/{workitemId}/prd/conversation/prepare",
	}, "/api/workitems/{workitemId}/prd/conversation/prepare", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSWrite(r, "设计 PRD")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			AgentID *int64 `json:"agentId"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil || req.AgentID == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
			return
		}
		convID, _, be := ensurePrdConversation(r.Context(), wsID, workitemID, *req.AgentID)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, map[string]any{
			"id":               convID,
			"turns":            []prdConvTurnVO{},
			"participants":     map[string]string{},
			"attachments":      map[string][]prdAttachmentVO{},
			"turnsHasMore":     false,
			"nextBeforeTurnId": nil,
			"processingTurnId": nil,
			"processingStatus": nil,
		})
	})

	// 19. GET /api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/page
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdConversationController.turnPage:GET:/api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/page",
		Phase:    3, Method: "GET", Path: "/api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/page",
	}, "/api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/page", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSWrite(r, "设计 PRD")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		convID, be := httpx.PathInt64(r, "conversationId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if _, be := requirePrdConversation(r.Context(), wsID, workitemID, convID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		before := httpx.QueryInt64Ptr(r, "beforeTurnId")
		limit := httpx.QueryInt(r, "limit", 50)
		items, hasMore, nextBefore, parts, atts := loadTurnPage(r.Context(), wsID, convID, before, limit)
		result.WriteOK(w, map[string]any{
			"items":            items,
			"hasMore":          hasMore,
			"nextBeforeTurnId": nextBefore,
			"participants":     parts,
			"attachments":      atts,
		})
	})

	// 20. GET /api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/{turnId}/content
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdConversationController.turnContent:GET:/api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/{turnId}/content",
		Phase:    3, Method: "GET", Path: "/api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/{turnId}/content",
	}, "/api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/{turnId}/content", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSWrite(r, "设计 PRD")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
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
		if _, be := requirePrdConversation(r.Context(), wsID, workitemID, convID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		var content sql.NullString
		err := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT content FROM agent_conversation_turn WHERE id = ? AND tenant_id = ? AND conversation_id = ?`,
			turnID, wsID, convID,
		).Scan(&content)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
			return
		}
		offset := 0
		if cur := strings.TrimSpace(r.URL.Query().Get("cursor")); cur != "" {
			if n, pErr := strconv.Atoi(cur); pErr == nil && n >= 0 {
				offset = n
			}
		}
		raw := content.String
		const segSize = 65536
		if offset > len(raw) {
			offset = len(raw)
		}
		end := offset + segSize
		var nextCur *string
		if end < len(raw) {
			nc := strconv.Itoa(end)
			nextCur = &nc
		} else {
			end = len(raw)
		}
		result.WriteOK(w, map[string]any{
			"turnId":      turnID,
			"content":     raw[offset:end],
			"nextCursor":  nextCur,
			"hasMore":     nextCur != nil,
			"totalLength": len(raw),
		})
	})

	// 21. GET /api/workitems/{workitemId}/prd/conversation/{conversationId}/events
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdConversationController.events:GET:/api/workitems/{workitemId}/prd/conversation/{conversationId}/events",
		Phase:    3, Method: "GET", Path: "/api/workitems/{workitemId}/prd/conversation/{conversationId}/events",
	}, "/api/workitems/{workitemId}/prd/conversation/{conversationId}/events", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSWrite(r, "设计 PRD")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		convID, be := httpx.PathInt64(r, "conversationId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if _, be := requirePrdConversation(r.Context(), wsID, workitemID, convID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		afterID := int64(0)
		if ptr := httpx.QueryInt64Ptr(r, "afterId"); ptr != nil && *ptr >= 0 {
			afterID = *ptr
		}
		rows, err := d.Store.Conn(r.Context()).QueryContext(
			r.Context(),
			`SELECT id, turn_id, dispatch_attempt, event_seq, chunk_index, chunk_count, event_type, payload_fragment, gmt_create
			 FROM agent_conversation_turn_event
			 WHERE tenant_id = ? AND conversation_id = ? AND id > ?
			 ORDER BY id ASC LIMIT 200`,
			wsID, convID, afterID,
		)
		events := make([]map[string]any, 0)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var id, tid, seq int64
				var att, cIdx, cCnt int
				var evType, frag, gmt string
				if rows.Scan(&id, &tid, &att, &seq, &cIdx, &cCnt, &evType, &frag, &gmt) == nil {
					events = append(events, map[string]any{
						"id":              id,
						"turnId":          tid,
						"dispatchAttempt": att,
						"eventSeq":        seq,
						"chunkIndex":      cIdx,
						"chunkCount":      cCnt,
						"eventType":       evType,
						"payloadFragment": frag,
						"gmtCreate":       formatDBTime(gmt),
					})
				}
			}
		}
		result.WriteOK(w, events)
	})

	// 22. GET /api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/{turnId}/event-summaries
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdConversationController.eventSummaries:GET:/api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/{turnId}/event-summaries",
		Phase:    3, Method: "GET", Path: "/api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/{turnId}/event-summaries",
	}, "/api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/{turnId}/event-summaries", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSWrite(r, "设计 PRD")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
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
		if _, be := requirePrdConversation(r.Context(), wsID, workitemID, convID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		limit := httpx.QueryInt(r, "limit", 50)
		if limit < 1 || limit > 200 {
			limit = 50
		}
		afterID := int64(0)
		if cur := strings.TrimSpace(r.URL.Query().Get("cursor")); cur != "" {
			if n, pErr := strconv.ParseInt(cur, 10, 64); pErr == nil && n >= 0 {
				afterID = n
			}
		}
		rows, err := d.Store.Conn(r.Context()).QueryContext(
			r.Context(),
			`SELECT id, event_seq, event_type, status, projection_version, summary, content_length, total_segments, truncated, detail_available
			 FROM conversation_event_display
			 WHERE tenant_id = ? AND conversation_id = ? AND turn_id = ? AND id > ?
			 ORDER BY id ASC LIMIT ?`,
			wsID, convID, turnID, afterID, limit+1,
		)
		items := make([]map[string]any, 0)
		hasMore := false
		var nextCursor *string
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var id, seq int64
				var evType, st, projVer string
				var summary sql.NullString
				var cLen, totSeg sql.NullInt64
				var trunc, detAvail int
				if rows.Scan(&id, &seq, &evType, &st, &projVer, &summary, &cLen, &totSeg, &trunc, &detAvail) == nil {
					items = append(items, map[string]any{
						"eventId":           id,
						"eventSeq":          seq,
						"eventType":         evType,
						"status":            st,
						"projectionVersion": projVer,
						"summary":           nullStrPtr(summary),
						"contentLength":     nullInt64Ptr(cLen),
						"totalSegments":     nullIntPtr(totSeg),
						"truncated":         trunc == 1,
						"detailAvailable":   detAvail == 1,
					})
				}
			}
		}
		if len(items) > limit {
			hasMore = true
			items = items[:limit]
			lastID := items[len(items)-1]["eventId"].(int64)
			nc := strconv.FormatInt(lastID, 10)
			nextCursor = &nc
		}
		result.WriteOK(w, map[string]any{
			"items":      items,
			"hasMore":    hasMore,
			"nextCursor": nextCursor,
		})
	})

	// 23. GET /api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/{turnId}/event-summaries/{eventId}/content
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdConversationController.eventContent:GET:/api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/{turnId}/event-summaries/{eventId}/content",
		Phase:    3, Method: "GET", Path: "/api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/{turnId}/event-summaries/{eventId}/content",
	}, "/api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/{turnId}/event-summaries/{eventId}/content", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSWrite(r, "设计 PRD")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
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
		if _, be := requirePrdConversation(r.Context(), wsID, workitemID, convID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		var projVer string
		var totSeg sql.NullInt64
		if err := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT projection_version, total_segments FROM conversation_event_display
			 WHERE id = ? AND tenant_id = ? AND conversation_id = ? AND turn_id = ?`,
			eventID, wsID, convID, turnID,
		).Scan(&projVer, &totSeg); err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
			return
		}
		if qpv := strings.TrimSpace(r.URL.Query().Get("projectionVersion")); qpv != "" {
			projVer = qpv
		}
		segIdx := 0
		if cur := strings.TrimSpace(r.URL.Query().Get("cursor")); cur != "" {
			if n, pErr := strconv.Atoi(cur); pErr == nil && n >= 0 {
				segIdx = n
			}
		}
		var segContent string
		_ = d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT content FROM conversation_event_content_segment
			 WHERE display_id = ? AND projection_version = ? AND segment_index = ?`,
			eventID, projVer, segIdx,
		).Scan(&segContent)
		var nextCur *string
		hasMore := totSeg.Valid && int64(segIdx+1) < totSeg.Int64
		if hasMore {
			nc := strconv.Itoa(segIdx + 1)
			nextCur = &nc
		}
		result.WriteOK(w, map[string]any{
			"eventId":           eventID,
			"projectionVersion": projVer,
			"segmentIndex":      segIdx,
			"content":           segContent,
			"hasMore":           hasMore,
			"nextCursor":        nextCur,
		})
	})

	// 24. POST /api/workitems/{workitemId}/prd/conversation/{conversationId}/attachments
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdConversationController.upload:POST:/api/workitems/{workitemId}/prd/conversation/{conversationId}/attachments",
		Phase:    3, Method: "POST", Path: "/api/workitems/{workitemId}/prd/conversation/{conversationId}/attachments",
	}, "/api/workitems/{workitemId}/prd/conversation/{conversationId}/attachments", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "设计 PRD")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		convID, be := httpx.PathInt64(r, "conversationId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if _, be := requirePrdConversation(r.Context(), wsID, workitemID, convID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		fhs, be := extractMultipartFiles(r, "file", (maxPrdAttachmentMB+2)*1024*1024)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		fh := fhs[0]
		fname, ok := sanitizeSingleFilename(fh.Filename)
		if !ok {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
			return
		}
		f, oErr := fh.Open()
		if oErr != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
			return
		}
		data, rErr := io.ReadAll(io.LimitReader(f, maxPrdAttachmentMB*1024*1024+1))
		_ = f.Close()
		if rErr != nil || len(data) == 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrClarificationAttachmentEmpty, http.StatusOK))
			return
		}
		if len(data) > maxPrdAttachmentMB*1024*1024 {
			result.WriteError(w, r, result.NewKeyedError(
				result.ErrClarificationAttachmentTooLarge.Code,
				result.ErrClarificationAttachmentTooLarge.MessageKey,
				[]any{maxPrdAttachmentMB},
				result.ErrClarificationAttachmentTooLarge.DefaultZh,
				http.StatusOK, nil,
			))
			return
		}
		ct := "application/octet-stream"
		previewable := 0
		if bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
			ct = "image/png"
			previewable = 1
		} else if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
			ct = "image/jpeg"
			previewable = 1
		} else if bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a")) {
			ct = "image/gif"
			previewable = 1
		} else if len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
			ct = "image/webp"
			previewable = 1
		}
		key := fmt.Sprintf("t/%d/workitem/%d/conversation/%d/attachments/%s_%s", wsID, workitemID, convID, uuid.NewString(), fname)
		so, putErr := d.Storage.Put(artifactBucketOf(d), key, data)
		if putErr != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrStorageError, http.StatusOK))
			return
		}
		res, insErr := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`INSERT INTO clarification_attachment
			 (tenant_id, workitem_id, conversation_id, turn_id, uploader_user_id, name, content_type, size_bytes, oss_ref, previewable)
			 VALUES (?, ?, ?, NULL, ?, ?, ?, ?, ?, ?)`,
			wsID, workitemID, convID, p.UserID, fname, ct, so.Size, so.OssRef, previewable,
		)
		if insErr != nil {
			_ = d.Storage.Delete(so.OssRef)
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
			return
		}
		attID, _ := res.LastInsertId()
		result.WriteOK(w, prdAttachmentVO{
			ID:             attID,
			ConversationID: convID,
			TurnID:         nil,
			UploaderUserID: p.UserID,
			Name:           fname,
			ContentType:    ct,
			SizeBytes:      so.Size,
			Previewable:    previewable == 1,
			GmtCreate:      time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		})
	})

	// 25. POST /api/workitems/{workitemId}/prd/conversation/preview
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdConversationController.preview:POST:/api/workitems/{workitemId}/prd/conversation/preview",
		Phase:    3, Method: "POST", Path: "/api/workitems/{workitemId}/prd/conversation/preview",
	}, "/api/workitems/{workitemId}/prd/conversation/preview", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSWrite(r, "设计 PRD")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if _, be := requireDesignForConv(r.Context(), wsID, workitemID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			DesignJSON string `json:"designJson"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		parsed, _, _, be := parseAndNormalizePrdDesign(req.DesignJSON)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, renderPrdHTML(parsed))
	})

	// 26. GET /api/workitems/{workitemId}/prd/conversation/{conversationId}/attachments/{attachmentId}/preview
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdConversationController.previewAttachment:GET:/api/workitems/{workitemId}/prd/conversation/{conversationId}/attachments/{attachmentId}/preview",
		Phase:    3, Method: "GET", Path: "/api/workitems/{workitemId}/prd/conversation/{conversationId}/attachments/{attachmentId}/preview",
	}, "/api/workitems/{workitemId}/prd/conversation/{conversationId}/attachments/{attachmentId}/preview", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSWrite(r, "设计 PRD")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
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
		if _, be := requirePrdConversation(r.Context(), wsID, workitemID, convID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		var ct, ossRef string
		var prev int
		err := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT content_type, oss_ref, previewable FROM clarification_attachment
			 WHERE id = ? AND tenant_id = ? AND workitem_id = ? AND conversation_id = ? AND deleting_at IS NULL`,
			attID, wsID, workitemID, convID,
		).Scan(&ct, &ossRef, &prev)
		if err != nil || prev != 1 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusNotFound))
			return
		}
		data, gErr := d.Storage.Get(ossRef)
		if gErr != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusNotFound))
			return
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "sandbox")
		w.Header().Set("Cache-Control", "private, max-age=300")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	})

	// 27. POST /api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/{turnId}/save
	reg.Handle(registry.RouteMeta{
		LedgerID: "prd.PrdConversationController.save:POST:/api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/{turnId}/save",
		Phase:    3, Method: "POST", Path: "/api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/{turnId}/save",
	}, "/api/workitems/{workitemId}/prd/conversation/{conversationId}/turns/{turnId}/save", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "设计 PRD")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		workitemID, be := httpx.PathInt64(r, "workitemId")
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
		if _, be := requirePrdConversation(r.Context(), wsID, workitemID, convID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		var dir string
		var rawContent sql.NullString
		err := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT direction, content FROM agent_conversation_turn WHERE id = ? AND tenant_id = ? AND conversation_id = ?`,
			turnID, wsID, convID,
		).Scan(&dir, &rawContent)
		if err != nil || dir != "OUT" || !rawContent.Valid {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
			return
		}
		trimmed := strings.TrimSpace(rawContent.String)
		if strings.HasPrefix(trimmed, "```") {
			if nl := strings.IndexByte(trimmed, '\n'); nl >= 0 {
				trimmed = trimmed[nl+1:]
			}
			trimmed = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(trimmed), "```"))
		}
		vo, be := savePrdDraftInternal(r.Context(), d, wsID, workitemID, p.UserID, nil, nil, trimmed, nil, nil, nil)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, vo)
	})
}
