package phase2

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/clispec"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const (
	maxAgentTags   = 10
	maxAgentTagLen = 32
)

var systemAgentTags = []struct {
	Code string
	Name string
}{
	{Code: "REQ_CLARIFY", Name: "需求澄清"},
	{Code: "PROTOTYPE_DESIGN", Name: "原型设计"},
}

type AgentEnvironmentVariableRefVO struct {
	EnvironmentVariableID int64   `json:"environmentVariableId"`
	Name                  string  `json:"name"`
	Description           *string `json:"description"`
	Missing               bool    `json:"missing"`
}

type AgentVO struct {
	ID                    int64                           `json:"id"`
	Name                  string                          `json:"name"`
	AvatarURL             *string                         `json:"avatarUrl"`
	Status                string                          `json:"status"`
	Kind                  string                          `json:"kind"`
	OfficialConfiguration map[string]any                  `json:"officialConfiguration,omitempty"`
	OnlineVersionID       *int64                          `json:"onlineVersionId"`
	EditingVersionID      *int64                          `json:"editingVersionId"`
	LatestVersionNo       int                             `json:"latestVersionNo"`
	Version               int                             `json:"version"`
	GmtCreate             string                          `json:"gmtCreate"`
	RoleName              *string                         `json:"roleName"`
	RoleCode              *string                         `json:"roleCode"`
	BusinessBackground    *string                         `json:"businessBackground"`
	Responsibilities      *string                         `json:"responsibilities"`
	SdlcID                *int64                          `json:"sdlcId"`
	EvolutionMode         string                          `json:"evolutionMode"`
	HasDraft              bool                            `json:"hasDraft"`
	DraftVersionNo        *int                            `json:"draftVersionNo"`
	ExecutorOnlineCount   int                             `json:"executorOnlineCount"`
	ExecutorTotalCount    int                             `json:"executorTotalCount"`
	SkillCount            int                             `json:"skillCount"`
	MemoryCount           int                             `json:"memoryCount"`
	RepoPermCount         int                             `json:"repoPermCount"`
	EnvironmentVariables  []AgentEnvironmentVariableRefVO `json:"environmentVariables"`
	SquadIDs              []int64                         `json:"squadIds"`
	SquadNames            []string                        `json:"squadNames"`
	SystemTags            []string                        `json:"systemTags"`
	CustomTags            []string                        `json:"customTags"`
}

type AgentVersionSummaryVO struct {
	ID         int64   `json:"id"`
	VersionNo  int     `json:"versionNo"`
	Status     string  `json:"status"`
	RoleName   *string `json:"roleName"`
	RoleCode   *string `json:"roleCode"`
	SubmitNote *string `json:"submitNote"`
	GmtCreate  string  `json:"gmtCreate"`
}

type AgentRepoPermItemVO struct {
	RepoID                int64    `json:"repoId"`
	RepoName              *string  `json:"repoName"`
	PermLevel             string   `json:"permLevel"`
	AllowedBranchPatterns []string `json:"allowedBranchPatterns"`
}

type AgentSkillItemVO struct {
	SkillID   int64   `json:"skillId"`
	SkillName *string `json:"skillName"`
	SkillType *string `json:"skillType"`
}

type AgentMemoryRefItemVO struct {
	MemoryID int64   `json:"memoryId"`
	Source   string  `json:"source"`
	Title    *string `json:"title"`
}

type AgentVersionVO struct {
	ID                   int64                           `json:"id"`
	AgentID              int64                           `json:"agentId"`
	VersionNo            int                             `json:"versionNo"`
	Status               string                          `json:"status"`
	RoleName             *string                         `json:"roleName"`
	RoleCode             *string                         `json:"roleCode"`
	BusinessBackground   *string                         `json:"businessBackground"`
	Responsibilities     *string                         `json:"responsibilities"`
	SdlcID               *int64                          `json:"sdlcId"`
	IdentityJSON         *string                         `json:"identityJson"`
	EvolutionMode        string                          `json:"evolutionMode"`
	SubmitNote           *string                         `json:"submitNote"`
	CreatorID            *int64                          `json:"creatorId"`
	CreatorName          *string                         `json:"creatorName"`
	ReviewerID           *int64                          `json:"reviewerId"`
	ReviewComment        *string                         `json:"reviewComment"`
	ReviewedAt           *string                         `json:"reviewedAt"`
	Version              int                             `json:"version"`
	GmtCreate            string                          `json:"gmtCreate"`
	RepoPerms            []AgentRepoPermItemVO           `json:"repoPerms"`
	Skills               []AgentSkillItemVO              `json:"skills"`
	MemoryRefs           []AgentMemoryRefItemVO          `json:"memoryRefs"`
	EnvironmentVariables []AgentEnvironmentVariableRefVO `json:"environmentVariables"`
}

type PlatformAgentStatusVO struct {
	State               string `json:"state"`
	AgentID             *int64 `json:"agentId"`
	ExecutorCount       int    `json:"executorCount"`
	OnlineExecutorCount int    `json:"onlineExecutorCount"`
}

func registerAgentRoutes(reg *registry.Registry, d *app.Deps) {
	// AgentController (27 routes)
	handleRoute(reg, "agent.AgentController.create:POST:/api/agents", http.MethodPost, "/api/agents", func(w http.ResponseWriter, r *http.Request) {
		agCreate(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.get:GET:/api/agents/{id}", http.MethodGet, "/api/agents/{id}", func(w http.ResponseWriter, r *http.Request) {
		agGet(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.delete:DELETE:/api/agents/{id}", http.MethodDelete, "/api/agents/{id}", func(w http.ResponseWriter, r *http.Request) {
		agDelete(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.update:PATCH:/api/agents/{id}", http.MethodPatch, "/api/agents/{id}", func(w http.ResponseWriter, r *http.Request) {
		agUpdate(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.list:GET:/api/agents", http.MethodGet, "/api/agents", func(w http.ResponseWriter, r *http.Request) {
		agList(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.countPendingReviews:GET:/api/agents/reviews/count", http.MethodGet, "/api/agents/reviews/count", func(w http.ResponseWriter, r *http.Request) {
		agCountPendingReviews(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.updateTags:PUT:/api/agents/{id}/tags", http.MethodPut, "/api/agents/{id}/tags", func(w http.ResponseWriter, r *http.Request) {
		agUpdateTags(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.tagOptions:GET:/api/agents/tag-options", http.MethodGet, "/api/agents/tag-options", func(w http.ResponseWriter, r *http.Request) {
		agTagOptions(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.editConfig:PUT:/api/agents/{id}/config", http.MethodPut, "/api/agents/{id}/config", func(w http.ResponseWriter, r *http.Request) {
		agEditConfig(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.submit:POST:/api/agents/{id}/submit", http.MethodPost, "/api/agents/{id}/submit", func(w http.ResponseWriter, r *http.Request) {
		agSubmit(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.approve:POST:/api/agents/{id}/approve", http.MethodPost, "/api/agents/{id}/approve", func(w http.ResponseWriter, r *http.Request) {
		agApprove(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.reject:POST:/api/agents/{id}/reject", http.MethodPost, "/api/agents/{id}/reject", func(w http.ResponseWriter, r *http.Request) {
		agReject(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.rollback:POST:/api/agents/{id}/rollback", http.MethodPost, "/api/agents/{id}/rollback", func(w http.ResponseWriter, r *http.Request) {
		agRollback(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.offline:POST:/api/agents/{id}/offline", http.MethodPost, "/api/agents/{id}/offline", func(w http.ResponseWriter, r *http.Request) {
		agOffline(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.online:POST:/api/agents/{id}/online", http.MethodPost, "/api/agents/{id}/online", func(w http.ResponseWriter, r *http.Request) {
		agOnline(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.listVersions:GET:/api/agents/{id}/versions", http.MethodGet, "/api/agents/{id}/versions", func(w http.ResponseWriter, r *http.Request) {
		agListVersions(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.getVersion:GET:/api/agents/{id}/versions/{versionNo}", http.MethodGet, "/api/agents/{id}/versions/{versionNo}", func(w http.ResponseWriter, r *http.Request) {
		agGetVersion(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.addRepoPerm:POST:/api/agents/{id}/repos", http.MethodPost, "/api/agents/{id}/repos", func(w http.ResponseWriter, r *http.Request) {
		agAddRepoPerm(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.removeRepoPerm:DELETE:/api/agents/{id}/repos/{repoId}", http.MethodDelete, "/api/agents/{id}/repos/{repoId}", func(w http.ResponseWriter, r *http.Request) {
		agRemoveRepoPerm(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.addSkill:POST:/api/agents/{id}/skills", http.MethodPost, "/api/agents/{id}/skills", func(w http.ResponseWriter, r *http.Request) {
		agAddSkill(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.removeSkill:DELETE:/api/agents/{id}/skills/{skillId}", http.MethodDelete, "/api/agents/{id}/skills/{skillId}", func(w http.ResponseWriter, r *http.Request) {
		agRemoveSkill(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.addMemoryRef:POST:/api/agents/{id}/memories", http.MethodPost, "/api/agents/{id}/memories", func(w http.ResponseWriter, r *http.Request) {
		agAddMemoryRef(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.removeMemoryRef:DELETE:/api/agents/{id}/memories/{memoryId}", http.MethodDelete, "/api/agents/{id}/memories/{memoryId}", func(w http.ResponseWriter, r *http.Request) {
		agRemoveMemoryRef(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.listMemories:GET:/api/agents/{id}/memories", http.MethodGet, "/api/agents/{id}/memories", func(w http.ResponseWriter, r *http.Request) {
		agListMemories(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.addEnvironmentVariableRef:POST:/api/agents/{id}/environment-variables/{environmentVariableId}", http.MethodPost, "/api/agents/{id}/environment-variables/{environmentVariableId}", func(w http.ResponseWriter, r *http.Request) {
		agAddEnvVarRef(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.removeEnvironmentVariableRef:DELETE:/api/agents/{id}/environment-variables/{environmentVariableId}", http.MethodDelete, "/api/agents/{id}/environment-variables/{environmentVariableId}", func(w http.ResponseWriter, r *http.Request) {
		agRemoveEnvVarRef(w, r, d)
	})
	handleRoute(reg, "agent.AgentController.listSquads:GET:/api/agents/{id}/squads", http.MethodGet, "/api/agents/{id}/squads", func(w http.ResponseWriter, r *http.Request) {
		agListSquads(w, r, d)
	})

	// ChiefOfStaffSetupController (2 routes)
	handleRoute(reg, "agent.ChiefOfStaffSetupController.inspect:GET:/api/platform-agent/setup", http.MethodGet, "/api/platform-agent/setup", func(w http.ResponseWriter, r *http.Request) {
		cosInspect(w, r, d)
	})
	handleRoute(reg, "agent.ChiefOfStaffSetupController.complete:POST:/api/platform-agent/setup", http.MethodPost, "/api/platform-agent/setup", func(w http.ResponseWriter, r *http.Request) {
		cosComplete(w, r, d)
	})

	// PlatformAgentController (1 route)
	handleRoute(reg, "agent.PlatformAgentController.status:GET:/api/platform-agent/status", http.MethodGet, "/api/platform-agent/status", func(w http.ResponseWriter, r *http.Request) {
		platformAgentStatus(w, r, d)
	})

	// PlatformIntelligenceController (1 route)
	handleRoute(reg, "agent.PlatformIntelligenceController.status:GET:/api/platform-intelligence/status", http.MethodGet, "/api/platform-intelligence/status", func(w http.ResponseWriter, r *http.Request) {
		platformIntelligenceStatus(w, r, d)
	})
}

type agentBaseRow struct {
	ID               int64
	TenantID         int64
	Name             string
	AvatarURL        *string
	Status           string
	Kind             string
	OnlineVersionID  *int64
	EditingVersionID *int64
	LatestVersionNo  int
	Version          int
	GmtCreate        string
}

func loadAgentBase(ctx context.Context, d *app.Deps, wsID, agentID int64) (*agentBaseRow, *result.BizError) {
	var row agentBaseRow
	var av sql.NullString
	var onID, edID sql.NullInt64
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, tenant_id, name, avatar_url, status, kind, online_version_id, editing_version_id, latest_version_no, version, gmt_create
		 FROM agent WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		agentID, wsID,
	).Scan(&row.ID, &row.TenantID, &row.Name, &av, &row.Status, &row.Kind, &onID, &edID, &row.LatestVersionNo, &row.Version, &row.GmtCreate)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrAgentNotFound, http.StatusOK)
	}
	row.AvatarURL = nullStrPtr(av)
	row.OnlineVersionID = nullInt64Ptr(onID)
	row.EditingVersionID = nullInt64Ptr(edID)
	return &row, nil
}

func extractEvolutionMode(idJSON sql.NullString) string {
	if !idJSON.Valid || strings.TrimSpace(idJSON.String) == "" {
		return "ASSISTED"
	}
	var m map[string]any
	if json.Unmarshal([]byte(idJSON.String), &m) == nil {
		if em, ok := m["evolutionMode"].(string); ok && strings.TrimSpace(em) != "" {
			return strings.ToUpper(strings.TrimSpace(em))
		}
	}
	return "ASSISTED"
}

func buildIdentityJSON(agentName string, roleName, roleCode, bg, resp *string, sdlcID *int64, evoMode string) string {
	if strings.TrimSpace(evoMode) == "" {
		evoMode = "ASSISTED"
	}
	m := map[string]any{
		"name":               agentName,
		"roleName":           roleName,
		"roleCode":           roleCode,
		"businessBackground": bg,
		"responsibilities":   resp,
		"sdlcId":             sdlcID,
		"evolutionMode":      strings.ToUpper(strings.TrimSpace(evoMode)),
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func loadVersionEnvVars(ctx context.Context, d *app.Deps, wsID, verID int64) []AgentEnvironmentVariableRefVO {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT r.environment_variable_id, ev.name, ev.description, ev.is_deleted
		 FROM agent_environment_variable_ref r
		 LEFT JOIN environment_variable ev ON ev.id = r.environment_variable_id AND ev.tenant_id = r.tenant_id
		 WHERE r.tenant_id = ? AND r.agent_version_id = ?
		 ORDER BY r.id ASC`,
		wsID, verID,
	)
	if err != nil {
		return []AgentEnvironmentVariableRefVO{}
	}
	defer rows.Close()
	out := make([]AgentEnvironmentVariableRefVO, 0)
	for rows.Next() {
		var item AgentEnvironmentVariableRefVO
		var nm, desc sql.NullString
		var isDel sql.NullInt64
		if rows.Scan(&item.EnvironmentVariableID, &nm, &desc, &isDel) == nil {
			item.Name = nm.String
			item.Description = nullStrPtr(desc)
			item.Missing = !nm.Valid || (isDel.Valid && isDel.Int64 != 0)
			out = append(out, item)
		}
	}
	return out
}

func loadAgentTags(ctx context.Context, d *app.Deps, wsID, agentID int64) (sysTags []string, customTags []string) {
	sysTags = []string{}
	customTags = []string{}
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT tag_type, tag_code, tag_name FROM asset_tag
		 WHERE tenant_id = ? AND asset_type = 'AGENT' AND asset_id = ?
		 ORDER BY id ASC`,
		wsID, agentID,
	)
	if err != nil {
		return sysTags, customTags
	}
	defer rows.Close()
	sysSet := make(map[string]bool)
	for rows.Next() {
		var tt string
		var tc, tn sql.NullString
		if rows.Scan(&tt, &tc, &tn) == nil {
			if tt == "SYSTEM" && tc.Valid {
				sysSet[tc.String] = true
			} else if tt == "CUSTOM" && tn.Valid && tn.String != "" {
				customTags = append(customTags, tn.String)
			}
		}
	}
	for _, st := range systemAgentTags {
		if sysSet[st.Code] {
			sysTags = append(sysTags, st.Code)
		}
	}
	return sysTags, customTags
}

func countAgentExecutors(ctx context.Context, d *app.Deps, wsID, agentID int64) (total int, online int) {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, status FROM executor WHERE tenant_id = ? AND agent_id = ? AND is_deleted = 0`,
		wsID, agentID,
	)
	if err != nil {
		return 0, 0
	}
	defer rows.Close()
	for rows.Next() {
		var eid int64
		var st string
		if rows.Scan(&eid, &st) == nil {
			total++
			isOn := strings.EqualFold(st, "ONLINE")
			if !isOn && d.IsExecutorOnline != nil && d.IsExecutorOnline(eid) {
				isOn = true
			}
			if isOn {
				online++
			}
		}
	}
	return total, online
}

func loadAgentVersionVO(ctx context.Context, d *app.Deps, wsID, verID int64) (*AgentVersionVO, *result.BizError) {
	var vo AgentVersionVO
	var rn, rc, bg, resp, idJSON, subNote, revComment, revAt sql.NullString
	var sdlcID, cID, rID sql.NullInt64
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, agent_id, version_no, status, role_name, role_code, business_background, responsibilities,
		        sdlc_id, identity_json, submit_note, creator_id, reviewer_id, review_comment, reviewed_at, version, gmt_create
		 FROM agent_version WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		verID, wsID,
	).Scan(
		&vo.ID, &vo.AgentID, &vo.VersionNo, &vo.Status, &rn, &rc, &bg, &resp,
		&sdlcID, &idJSON, &subNote, &cID, &rID, &revComment, &revAt, &vo.Version, &vo.GmtCreate,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrAgentVersionNotFound, http.StatusOK)
	}
	vo.RoleName = nullStrPtr(rn)
	vo.RoleCode = nullStrPtr(rc)
	vo.BusinessBackground = nullStrPtr(bg)
	vo.Responsibilities = nullStrPtr(resp)
	vo.SdlcID = nullInt64Ptr(sdlcID)
	vo.IdentityJSON = nullStrPtr(idJSON)
	vo.EvolutionMode = extractEvolutionMode(idJSON)
	vo.SubmitNote = nullStrPtr(subNote)
	vo.CreatorID = nullInt64Ptr(cID)
	if cID.Valid {
		nm := userDisplayName(ctx, d, cID.Int64)
		if nm != "" {
			vo.CreatorName = &nm
		}
	}
	vo.ReviewerID = nullInt64Ptr(rID)
	vo.ReviewComment = nullStrPtr(revComment)
	vo.ReviewedAt = nullStrPtr(revAt)

	// Repo perms
	vo.RepoPerms = []AgentRepoPermItemVO{}
	rpRows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT arp.repo_id, r.name, arp.perm_level, arp.allowed_branch_patterns
		 FROM agent_repo_perm arp
		 LEFT JOIN repo r ON r.id = arp.repo_id AND r.tenant_id = arp.tenant_id AND r.is_deleted = 0
		 WHERE arp.tenant_id = ? AND arp.agent_version_id = ?
		 ORDER BY arp.id ASC`,
		wsID, verID,
	)
	if err == nil {
		for rpRows.Next() {
			var it AgentRepoPermItemVO
			var rName, branchPat sql.NullString
			if rpRows.Scan(&it.RepoID, &rName, &it.PermLevel, &branchPat) == nil {
				it.RepoName = nullStrPtr(rName)
				it.AllowedBranchPatterns = parseJSONStrings(branchPat)
				vo.RepoPerms = append(vo.RepoPerms, it)
			}
		}
		rpRows.Close()
	}

	// Skills
	vo.Skills = []AgentSkillItemVO{}
	skRows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT ask.skill_id, s.name, s.type
		 FROM agent_skill ask
		 LEFT JOIN skill s ON s.id = ask.skill_id AND s.tenant_id = ask.tenant_id AND s.is_deleted = 0
		 WHERE ask.tenant_id = ? AND ask.agent_version_id = ?
		 ORDER BY ask.id ASC`,
		wsID, verID,
	)
	if err == nil {
		for skRows.Next() {
			var it AgentSkillItemVO
			var sName, sType sql.NullString
			if skRows.Scan(&it.SkillID, &sName, &sType) == nil {
				it.SkillName = nullStrPtr(sName)
				it.SkillType = nullStrPtr(sType)
				vo.Skills = append(vo.Skills, it)
			}
		}
		skRows.Close()
	}

	// Memory refs
	vo.MemoryRefs = []AgentMemoryRefItemVO{}
	mRows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT amr.memory_id, amr.source, m.title
		 FROM agent_memory_ref amr
		 LEFT JOIN memory m ON m.id = amr.memory_id AND m.tenant_id = amr.tenant_id AND m.is_deleted = 0
		 WHERE amr.tenant_id = ? AND amr.agent_version_id = ?
		 ORDER BY amr.id ASC`,
		wsID, verID,
	)
	if err == nil {
		for mRows.Next() {
			var it AgentMemoryRefItemVO
			var src, title sql.NullString
			if mRows.Scan(&it.MemoryID, &src, &title) == nil {
				if src.Valid && src.String != "" {
					it.Source = src.String
				} else {
					it.Source = "MANUAL"
				}
				it.Title = nullStrPtr(title)
				vo.MemoryRefs = append(vo.MemoryRefs, it)
			}
		}
		mRows.Close()
	}

	vo.EnvironmentVariables = loadVersionEnvVars(ctx, d, wsID, verID)
	return &vo, nil
}

func loadAgentVO(ctx context.Context, d *app.Deps, wsID, agentID int64) (*AgentVO, *result.BizError) {
	base, bErr := loadAgentBase(ctx, d, wsID, agentID)
	if bErr != nil {
		return nil, bErr
	}
	vo := &AgentVO{
		ID:                   base.ID,
		Name:                 base.Name,
		AvatarURL:            base.AvatarURL,
		Status:               base.Status,
		Kind:                 base.Kind,
		OnlineVersionID:      base.OnlineVersionID,
		EditingVersionID:     base.EditingVersionID,
		LatestVersionNo:      base.LatestVersionNo,
		Version:              base.Version,
		GmtCreate:            base.GmtCreate,
		EvolutionMode:        "ASSISTED",
		EnvironmentVariables: []AgentEnvironmentVariableRefVO{},
		SquadIDs:             []int64{},
		SquadNames:           []string{},
	}
	if base.Kind == "PLATFORM" {
		vo.OfficialConfiguration = map[string]any{
			"roleCode": "chief_of_staff",
			"managed":  true,
		}
	}

	// Choose display version: prefer online_version_id when present, otherwise editing_version_id, otherwise latest version.
	var displayVerID int64
	if base.OnlineVersionID != nil {
		displayVerID = *base.OnlineVersionID
	} else if base.EditingVersionID != nil {
		displayVerID = *base.EditingVersionID
	} else {
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id FROM agent_version WHERE tenant_id = ? AND agent_id = ? AND is_deleted = 0 ORDER BY version_no DESC LIMIT 1`,
			wsID, agentID,
		).Scan(&displayVerID)
	}

	if displayVerID > 0 {
		if verVO, vErr := loadAgentVersionVO(ctx, d, wsID, displayVerID); vErr == nil && verVO != nil {
			vo.RoleName = verVO.RoleName
			vo.RoleCode = verVO.RoleCode
			vo.BusinessBackground = verVO.BusinessBackground
			vo.Responsibilities = verVO.Responsibilities
			vo.SdlcID = verVO.SdlcID
			vo.EvolutionMode = verVO.EvolutionMode
			vo.RepoPermCount = len(verVO.RepoPerms)
			vo.SkillCount = len(verVO.Skills)
			vo.MemoryCount = len(verVO.MemoryRefs)
			vo.EnvironmentVariables = verVO.EnvironmentVariables
		}
	}

	if base.EditingVersionID != nil {
		var edNo int
		var edSt string
		if d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT version_no, status FROM agent_version WHERE id = ?`, *base.EditingVersionID).Scan(&edNo, &edSt) == nil {
			vo.HasDraft = edSt == "DRAFT" || edSt == "REJECTED" || edSt == "PENDING"
			vo.DraftVersionNo = &edNo
		}
	}

	vo.ExecutorTotalCount, vo.ExecutorOnlineCount = countAgentExecutors(ctx, d, wsID, agentID)
	vo.SystemTags, vo.CustomTags = loadAgentTags(ctx, d, wsID, agentID)

	sqRows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT sq.id, sq.name
		 FROM squad sq
		 INNER JOIN squad_member sm ON sm.squad_id = sq.id AND sm.tenant_id = sq.tenant_id
		 WHERE sq.tenant_id = ? AND sm.agent_id = ? AND sq.is_deleted = 0
		 ORDER BY sq.id ASC`,
		wsID, agentID,
	)
	if err == nil {
		for sqRows.Next() {
			var sid int64
			var sname string
			if sqRows.Scan(&sid, &sname) == nil {
				vo.SquadIDs = append(vo.SquadIDs, sid)
				vo.SquadNames = append(vo.SquadNames, sname)
			}
		}
		sqRows.Close()
	}

	return vo, nil
}

// ensureDraftVersion returns the editable DRAFT version ID for `agent`, cloning from the online/latest version
// (including all 4 binding subtables) when `editing_version_id` is nil.
func ensureDraftVersion(txCtx context.Context, d *app.Deps, wsID, actorID int64, base *agentBaseRow) (int64, *result.BizError) {
	if base.EditingVersionID != nil && *base.EditingVersionID > 0 {
		var st string
		err := d.Store.Conn(txCtx).QueryRowContext(
			txCtx,
			`SELECT status FROM agent_version WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
			*base.EditingVersionID, wsID,
		).Scan(&st)
		if err == nil {
			if st == "PENDING" {
				return 0, result.FromErrorDef(result.ErrAgentNotDraft, http.StatusOK)
			}
			if st == "REJECTED" {
				_, _ = d.Store.Conn(txCtx).ExecContext(
					txCtx,
					`UPDATE agent_version SET status = 'DRAFT', reviewer_id = NULL, review_comment = NULL, reviewed_at = NULL,
					        modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
					 WHERE id = ?`,
					actorID, *base.EditingVersionID,
				)
			}
			return *base.EditingVersionID, nil
		}
	}

	var srcVerID int64
	if base.OnlineVersionID != nil && *base.OnlineVersionID > 0 {
		srcVerID = *base.OnlineVersionID
	} else {
		_ = d.Store.Conn(txCtx).QueryRowContext(
			txCtx,
			`SELECT id FROM agent_version WHERE tenant_id = ? AND agent_id = ? AND is_deleted = 0 ORDER BY version_no DESC LIMIT 1`,
			wsID, base.ID,
		).Scan(&srcVerID)
	}

	nextNo := base.LatestVersionNo + 1
	var rn, rc, bg, resp, idJSON sql.NullString
	var sdlcID sql.NullInt64
	if srcVerID > 0 {
		_ = d.Store.Conn(txCtx).QueryRowContext(
			txCtx,
			`SELECT role_name, role_code, business_background, responsibilities, sdlc_id, identity_json
			 FROM agent_version WHERE id = ?`,
			srcVerID,
		).Scan(&rn, &rc, &bg, &resp, &sdlcID, &idJSON)
	}

	res, err := d.Store.Conn(txCtx).ExecContext(
		txCtx,
		`INSERT INTO agent_version
		 (tenant_id, agent_id, version_no, status, role_name, role_code, business_background, responsibilities, sdlc_id, identity_json, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, ?, ?, 'DRAFT', ?, ?, ?, ?, ?, ?, ?, ?, 0, 0)`,
		wsID, base.ID, nextNo, nullStrPtr(rn), nullStrPtr(rc), nullStrPtr(bg), nullStrPtr(resp), nullInt64Ptr(sdlcID), nullStrPtr(idJSON), actorID, actorID,
	)
	if err != nil {
		return 0, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	newVerID, _ := res.LastInsertId()

	if srcVerID > 0 {
		// Clone all 4 subtables
		_, _ = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`INSERT INTO agent_repo_perm (tenant_id, agent_version_id, repo_id, perm_level, allowed_branch_patterns)
			 SELECT tenant_id, ?, repo_id, perm_level, allowed_branch_patterns FROM agent_repo_perm WHERE tenant_id = ? AND agent_version_id = ?`,
			newVerID, wsID, srcVerID,
		)
		_, _ = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`INSERT INTO agent_skill (tenant_id, agent_version_id, skill_id)
			 SELECT tenant_id, ?, skill_id FROM agent_skill WHERE tenant_id = ? AND agent_version_id = ?`,
			newVerID, wsID, srcVerID,
		)
		_, _ = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`INSERT INTO agent_memory_ref (tenant_id, agent_version_id, memory_id, source)
			 SELECT tenant_id, ?, memory_id, source FROM agent_memory_ref WHERE tenant_id = ? AND agent_version_id = ?`,
			newVerID, wsID, srcVerID,
		)
		_, _ = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`INSERT INTO agent_environment_variable_ref (tenant_id, agent_version_id, environment_variable_id)
			 SELECT tenant_id, ?, environment_variable_id FROM agent_environment_variable_ref WHERE tenant_id = ? AND agent_version_id = ?`,
			newVerID, wsID, srcVerID,
		)
	}

	_, err = d.Store.Conn(txCtx).ExecContext(
		txCtx,
		`UPDATE agent SET editing_version_id = ?, latest_version_no = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ?`,
		newVerID, nextNo, actorID, base.ID, wsID,
	)
	if err != nil {
		return 0, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	base.EditingVersionID = &newVerID
	base.LatestVersionNo = nextNo
	return newVerID, nil
}

func agCreate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.create", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Name               string  `json:"name"`
		AvatarURL          *string `json:"avatarUrl"`
		RoleName           *string `json:"roleName"`
		RoleCode           *string `json:"roleCode"`
		BusinessBackground *string `json:"businessBackground"`
		Responsibilities   *string `json:"responsibilities"`
		SdlcID             *int64  `json:"sdlcId"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentNameRequired, http.StatusOK))
		return
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	if req.SdlcID != nil && *req.SdlcID > 0 {
		var sdlcOk int
		_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM sdlc WHERE id = ? AND tenant_id = ? AND is_deleted = 0`, *req.SdlcID, wsID).Scan(&sdlcOk)
		if sdlcOk == 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcNotFound, http.StatusOK))
			return
		}
	}

	var agentID int64
	txErr := d.Store.WithTx(ctx, func(txCtx context.Context) error {
		res, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`INSERT INTO agent (tenant_id, name, avatar_url, status, kind, latest_version_no, creator_id, modifier_id, is_deleted, version)
			 VALUES (?, ?, ?, 'DRAFT', 'STANDARD', 1, ?, ?, 0, 0)`,
			wsID, name, trimPtr(req.AvatarURL), p.UserID, p.UserID,
		)
		if err != nil {
			return err
		}
		agentID, err = res.LastInsertId()
		if err != nil {
			return err
		}
		rn := trimPtr(req.RoleName)
		rc := trimPtr(req.RoleCode)
		bg := trimPtr(req.BusinessBackground)
		resp := trimPtr(req.Responsibilities)
		idJSON := buildIdentityJSON(name, rn, rc, bg, resp, req.SdlcID, "ASSISTED")

		vRes, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`INSERT INTO agent_version
			 (tenant_id, agent_id, version_no, status, role_name, role_code, business_background, responsibilities, sdlc_id, identity_json, creator_id, modifier_id, is_deleted, version)
			 VALUES (?, ?, 1, 'DRAFT', ?, ?, ?, ?, ?, ?, ?, ?, 0, 0)`,
			wsID, agentID, rn, rc, bg, resp, req.SdlcID, idJSON, p.UserID, p.UserID,
		)
		if err != nil {
			return err
		}
		verID, _ := vRes.LastInsertId()
		_, err = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE agent SET editing_version_id = ? WHERE id = ?`,
			verID, agentID,
		)
		recordAudit(txCtx, d, wsID, p.UserID, "AGENT", "CREATE", "AGENT", agentID, map[string]any{"name": name})
		return err
	})
	if txErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	vo, _ := loadAgentVO(ctx, d, wsID, agentID)
	result.WriteOK(w, vo)
}

func agGet(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "agent.get", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	vo, loadErr := loadAgentVO(r.Context(), d, p.CurrentWorkspaceID, id)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	result.WriteOK(w, vo)
}

func agDelete(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.delete", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	base, bErr := loadAgentBase(ctx, d, wsID, id)
	if bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}
	if base.Kind == "PLATFORM" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentPlatformNoDelete, http.StatusOK))
		return
	}
	if base.Status == "ONLINE" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentOnlineNoDelete, http.StatusOK))
		return
	}

	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		_, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE agent SET is_deleted = 1, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ? AND tenant_id = ?`,
			p.UserID, id, wsID,
		)
		if err != nil {
			return err
		}
		_, _ = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE agent_version SET is_deleted = 1, modifier_id = ?, gmt_modified = CURRENT_TIMESTAMP
			 WHERE agent_id = ? AND tenant_id = ?`,
			p.UserID, id, wsID,
		)
		_, _ = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`DELETE FROM squad_member WHERE tenant_id = ? AND agent_id = ?`,
			wsID, id,
		)
		recordAudit(txCtx, d, wsID, p.UserID, "AGENT", "DELETE", "AGENT", id, map[string]any{"name": base.Name})
		return nil
	})
	result.WriteOK[any](w, nil)
}

func agUpdate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.update", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if r.Body == nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	defer r.Body.Close()
	rawBytes, err := io.ReadAll(io.LimitReader(r.Body, 4*1024*1024))
	if err != nil || len(strings.TrimSpace(string(rawBytes))) == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(rawBytes, &rawMap); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	var req struct {
		Name               *string `json:"name"`
		AvatarURL          *string `json:"avatarUrl"`
		RoleCode           *string `json:"roleCode"`
		RoleName           *string `json:"roleName"`
		BusinessBackground *string `json:"businessBackground"`
		Responsibilities   *string `json:"responsibilities"`
	}
	_ = json.Unmarshal(rawBytes, &req)

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	base, bErr := loadAgentBase(ctx, d, wsID, id)
	if bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}

	newName := base.Name
	if _, has := rawMap["name"]; has {
		if req.Name == nil || strings.TrimSpace(*req.Name) == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrAgentNameRequired, http.StatusOK))
			return
		}
		trimmed := strings.TrimSpace(*req.Name)
		if base.Kind == "PLATFORM" && trimmed != base.Name {
			result.WriteError(w, r, result.FromErrorDef(result.ErrAgentPlatformLocked, http.StatusOK))
			return
		}
		newName = trimmed
	}
	newAvatar := base.AvatarURL
	if _, has := rawMap["avatarUrl"]; has {
		newAvatar = trimPtr(req.AvatarURL)
	}

	_, hasRN := rawMap["roleName"]
	_, hasRC := rawMap["roleCode"]
	_, hasBG := rawMap["businessBackground"]
	_, hasRP := rawMap["responsibilities"]
	touchesVersion := hasRN || hasRC || hasBG || hasRP

	var opErr *result.BizError
	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		_, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE agent SET name = ?, avatar_url = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ? AND tenant_id = ?`,
			newName, newAvatar, p.UserID, id, wsID,
		)
		if err != nil {
			return err
		}
		if touchesVersion {
			verID, dErr := ensureDraftVersion(txCtx, d, wsID, p.UserID, base)
			if dErr != nil {
				opErr = dErr
				return dErr
			}
			var curRN, curRC, curBG, curRP, curIDJ sql.NullString
			var curSdlc sql.NullInt64
			_ = d.Store.Conn(txCtx).QueryRowContext(
				txCtx,
				`SELECT role_name, role_code, business_background, responsibilities, sdlc_id, identity_json FROM agent_version WHERE id = ?`,
				verID,
			).Scan(&curRN, &curRC, &curBG, &curRP, &curSdlc, &curIDJ)
			rn := nullStrPtr(curRN)
			if hasRN {
				rn = trimPtr(req.RoleName)
			}
			rc := nullStrPtr(curRC)
			if hasRC {
				rc = trimPtr(req.RoleCode)
			}
			bg := nullStrPtr(curBG)
			if hasBG {
				bg = trimPtr(req.BusinessBackground)
			}
			rp := nullStrPtr(curRP)
			if hasRP {
				rp = trimPtr(req.Responsibilities)
			}
			evo := extractEvolutionMode(curIDJ)
			idJSON := buildIdentityJSON(newName, rn, rc, bg, rp, nullInt64Ptr(curSdlc), evo)
			_, err = d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`UPDATE agent_version
				 SET role_name = ?, role_code = ?, business_background = ?, responsibilities = ?, identity_json = ?,
				     modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
				 WHERE id = ?`,
				rn, rc, bg, rp, idJSON, p.UserID, verID,
			)
			return err
		}
		return nil
	})
	if opErr != nil {
		result.WriteError(w, r, opErr)
		return
	}
	vo, _ := loadAgentVO(ctx, d, wsID, id)
	result.WriteOK(w, vo)
}

func agList(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "agent.list", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	pageNum, pageSize, offset := httpx.PageParams(r)

	where := `WHERE a.tenant_id = ? AND a.is_deleted = 0`
	args := []any{wsID}

	if st := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("status"))); st != "" {
		if st == "PENDING" {
			where += ` AND (a.status = 'PENDING' OR EXISTS (SELECT 1 FROM agent_version av WHERE av.id = a.editing_version_id AND av.status = 'PENDING'))`
		} else {
			where += ` AND a.status = ?`
			args = append(args, st)
		}
	}
	if kind := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("kind"))); kind != "" {
		where += ` AND a.kind = ?`
		args = append(args, kind)
	}
	if kw := strings.TrimSpace(r.URL.Query().Get("keyword")); kw != "" {
		like := "%" + kw + "%"
		where += ` AND a.name LIKE ?`
		args = append(args, like)
	}
	if tag := strings.TrimSpace(r.URL.Query().Get("tag")); tag != "" {
		where += ` AND EXISTS (SELECT 1 FROM asset_tag at WHERE at.tenant_id = a.tenant_id AND at.asset_type = 'AGENT' AND at.asset_id = a.id AND (at.tag_code = ? OR at.tag_name = ?))`
		args = append(args, tag, tag)
	}
	if sqIDPtr := httpx.QueryInt64Ptr(r, "squadId"); sqIDPtr != nil && *sqIDPtr > 0 {
		where += ` AND EXISTS (SELECT 1 FROM squad_member sm WHERE sm.tenant_id = a.tenant_id AND sm.agent_id = a.id AND sm.squad_id = ?)`
		args = append(args, *sqIDPtr)
	}

	var total int64
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM agent a `+where, args...).Scan(&total)

	qArgs := append(append([]any{}, args...), pageSize, offset)
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT a.id FROM agent a `+where+` ORDER BY CASE WHEN a.kind = 'PLATFORM' THEN 0 ELSE 1 END, a.id DESC LIMIT ? OFFSET ?`,
		qArgs...,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()

	items := make([]AgentVO, 0, len(ids))
	for _, id := range ids {
		if vo, lErr := loadAgentVO(ctx, d, wsID, id); lErr == nil && vo != nil {
			items = append(items, *vo)
		}
	}
	result.WriteOK(w, result.NewPage(items, total, pageNum, pageSize))
}

func agCountPendingReviews(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.countPendingReviews", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var cnt int64
	_ = d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT COUNT(1)
		 FROM agent a
		 INNER JOIN agent_version av ON av.id = a.editing_version_id AND av.status = 'PENDING' AND av.is_deleted = 0
		 WHERE a.tenant_id = ? AND a.is_deleted = 0`,
		p.CurrentWorkspaceID,
	).Scan(&cnt)
	result.WriteOK(w, cnt)
}

func agTagOptions(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "agent.tagOptions", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	rows, err := d.Store.Conn(r.Context()).QueryContext(
		r.Context(),
		`SELECT DISTINCT tag_name FROM asset_tag
		 WHERE tenant_id = ? AND asset_type = 'AGENT' AND tag_type = 'CUSTOM' AND tag_name IS NOT NULL
		 ORDER BY tag_name ASC`,
		p.CurrentWorkspaceID,
	)
	if err != nil {
		result.WriteOK(w, []string{})
		return
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var tn string
		if rows.Scan(&tn) == nil && tn != "" {
			out = append(out, tn)
		}
	}
	result.WriteOK(w, out)
}

func agUpdateTags(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.updateTags", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		SystemTags []string `json:"systemTags"`
		CustomTags []string `json:"customTags"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	base, bErr := loadAgentBase(ctx, d, wsID, id)
	if bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}
	if base.Kind == "PLATFORM" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentPlatformTagLocked, http.StatusOK))
		return
	}

	validSysCodes := make(map[string]string)
	sysNameSet := make(map[string]bool)
	for _, st := range systemAgentTags {
		validSysCodes[st.Code] = st.Name
		sysNameSet[strings.ToLower(st.Code)] = true
		sysNameSet[strings.ToLower(st.Name)] = true
	}

	seenSys := make(map[string]bool)
	var cleanSys []string
	for _, code := range req.SystemTags {
		c := strings.ToUpper(strings.TrimSpace(code))
		if c == "" {
			continue
		}
		if _, ok := validSysCodes[c]; !ok {
			be := result.FromErrorDef(result.ErrAgentTagInvalidSystemCode, http.StatusOK)
			be.Args = []any{code}
			result.WriteError(w, r, be)
			return
		}
		if !seenSys[c] {
			seenSys[c] = true
			cleanSys = append(cleanSys, c)
		}
	}

	seenCustom := make(map[string]bool)
	var cleanCustom []string
	for _, raw := range req.CustomTags {
		nm := strings.TrimSpace(raw)
		if nm == "" {
			continue
		}
		if len([]rune(nm)) > maxAgentTagLen {
			be := result.FromErrorDef(result.ErrAgentTagTooLong, http.StatusOK)
			be.Args = []any{maxAgentTagLen}
			result.WriteError(w, r, be)
			return
		}
		if sysNameSet[strings.ToLower(nm)] {
			result.WriteError(w, r, result.FromErrorDef(result.ErrAgentTagSystemConflict, http.StatusOK))
			return
		}
		key := strings.ToLower(nm)
		if !seenCustom[key] {
			seenCustom[key] = true
			cleanCustom = append(cleanCustom, nm)
		}
	}

	if len(cleanSys)+len(cleanCustom) > maxAgentTags {
		be := result.FromErrorDef(result.ErrAgentTagTooMany, http.StatusOK)
		be.Args = []any{maxAgentTags}
		result.WriteError(w, r, be)
		return
	}

	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		_, _ = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`DELETE FROM asset_tag WHERE tenant_id = ? AND asset_type = 'AGENT' AND asset_id = ?`,
			wsID, id,
		)
		for _, sc := range cleanSys {
			_, _ = d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`INSERT INTO asset_tag (tenant_id, asset_type, asset_id, tag_type, tag_code, tag_name, creator_id)
				 VALUES (?, 'AGENT', ?, 'SYSTEM', ?, ?, ?)`,
				wsID, id, sc, validSysCodes[sc], p.UserID,
			)
		}
		for _, cn := range cleanCustom {
			_, _ = d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`INSERT INTO asset_tag (tenant_id, asset_type, asset_id, tag_type, tag_code, tag_name, creator_id)
				 VALUES (?, 'AGENT', ?, 'CUSTOM', NULL, ?, ?)`,
				wsID, id, cn, p.UserID,
			)
		}
		return nil
	})
	vo, _ := loadAgentVO(ctx, d, wsID, id)
	result.WriteOK(w, vo)
}

func agEditConfig(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.editConfig", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if r.Body == nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	defer r.Body.Close()
	rawBytes, err := io.ReadAll(io.LimitReader(r.Body, 4*1024*1024))
	if err != nil || len(strings.TrimSpace(string(rawBytes))) == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(rawBytes, &rawMap); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	var req struct {
		RoleName           *string `json:"roleName"`
		RoleCode           *string `json:"roleCode"`
		BusinessBackground *string `json:"businessBackground"`
		Responsibilities   *string `json:"responsibilities"`
		SdlcID             *int64  `json:"sdlcId"`
		EvolutionMode      *string `json:"evolutionMode"`
	}
	_ = json.Unmarshal(rawBytes, &req)

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	base, bErr := loadAgentBase(ctx, d, wsID, id)
	if bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}
	if _, hasSdlc := rawMap["sdlcId"]; hasSdlc && base.Kind == "PLATFORM" && req.SdlcID != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentPlatformLocked, http.StatusOK))
		return
	}
	if req.SdlcID != nil && *req.SdlcID > 0 {
		var sdlcOk int
		_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM sdlc WHERE id = ? AND tenant_id = ? AND is_deleted = 0`, *req.SdlcID, wsID).Scan(&sdlcOk)
		if sdlcOk == 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSdlcNotFound, http.StatusOK))
			return
		}
	}

	var draftVerID int64
	var opErr *result.BizError
	txErr := d.Store.WithTx(ctx, func(txCtx context.Context) error {
		var dErr *result.BizError
		draftVerID, dErr = ensureDraftVersion(txCtx, d, wsID, p.UserID, base)
		if dErr != nil {
			opErr = dErr
			return dErr
		}
		var curRN, curRC, curBG, curRP, curIDJ sql.NullString
		var curSdlc sql.NullInt64
		_ = d.Store.Conn(txCtx).QueryRowContext(
			txCtx,
			`SELECT role_name, role_code, business_background, responsibilities, sdlc_id, identity_json FROM agent_version WHERE id = ?`,
			draftVerID,
		).Scan(&curRN, &curRC, &curBG, &curRP, &curSdlc, &curIDJ)

		rn := nullStrPtr(curRN)
		if _, has := rawMap["roleName"]; has {
			rn = trimPtr(req.RoleName)
		}
		rc := nullStrPtr(curRC)
		if _, has := rawMap["roleCode"]; has {
			rc = trimPtr(req.RoleCode)
		}
		bg := nullStrPtr(curBG)
		if _, has := rawMap["businessBackground"]; has {
			bg = trimPtr(req.BusinessBackground)
		}
		rp := nullStrPtr(curRP)
		if _, has := rawMap["responsibilities"]; has {
			rp = trimPtr(req.Responsibilities)
		}
		sdlcPtr := nullInt64Ptr(curSdlc)
		if _, has := rawMap["sdlcId"]; has {
			if req.SdlcID == nil || *req.SdlcID <= 0 {
				sdlcPtr = nil
			} else {
				sdlcPtr = req.SdlcID
			}
		}
		evo := extractEvolutionMode(curIDJ)
		if req.EvolutionMode != nil && strings.TrimSpace(*req.EvolutionMode) != "" {
			evo = strings.ToUpper(strings.TrimSpace(*req.EvolutionMode))
		}
		idJSON := buildIdentityJSON(base.Name, rn, rc, bg, rp, sdlcPtr, evo)

		_, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE agent_version
			 SET role_name = ?, role_code = ?, business_background = ?, responsibilities = ?, sdlc_id = ?, identity_json = ?,
			     modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ?`,
			rn, rc, bg, rp, sdlcPtr, idJSON, p.UserID, draftVerID,
		)
		return err
	})
	if opErr != nil {
		result.WriteError(w, r, opErr)
		return
	}
	if txErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	verVO, _ := loadAgentVersionVO(ctx, d, wsID, draftVerID)
	result.WriteOK(w, verVO)
}

func agSubmit(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.submit", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Note *string `json:"note"`
	}
	_ = httpx.ReadOptionalJSON(r, &req)
	note := trimPtr(req.Note)
	if note != nil && len([]rune(*note)) > 500 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	base, bErr := loadAgentBase(ctx, d, wsID, id)
	if bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}
	if base.EditingVersionID == nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentNotDraft, http.StatusOK))
		return
	}
	var verSt string
	if err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT status FROM agent_version WHERE id = ? AND tenant_id = ?`, *base.EditingVersionID, wsID).Scan(&verSt); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentVersionNotFound, http.StatusOK))
		return
	}
	if verSt != "DRAFT" && verSt != "REJECTED" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentNotDraft, http.StatusOK))
		return
	}

	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		_, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE agent_version SET status = 'PENDING', submit_note = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ?`,
			note, p.UserID, *base.EditingVersionID,
		)
		if err != nil {
			return err
		}
		if base.OnlineVersionID == nil {
			_, _ = d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`UPDATE agent SET status = 'PENDING', modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
				 WHERE id = ?`,
				p.UserID, id,
			)
		}
		recordAudit(txCtx, d, wsID, p.UserID, "AGENT", "SUBMIT", "AGENT", id, map[string]any{"editingVersionId": *base.EditingVersionID})
		return nil
	})
	vo, _ := loadAgentVO(ctx, d, wsID, id)
	result.WriteOK(w, vo)
}

func validateVersionEnvRefsExist(ctx context.Context, d *app.Deps, wsID, verID int64) *result.BizError {
	refs := loadVersionEnvVars(ctx, d, wsID, verID)
	for _, rf := range refs {
		if rf.Missing {
			return result.FromErrorDef(result.ErrEnvironmentVariableReferenceInvalid, http.StatusOK)
		}
	}
	return nil
}

func agApprove(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.approve", "AGENT_REVIEW", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Comment *string `json:"comment"`
	}
	_ = httpx.ReadOptionalJSON(r, &req)
	comment := trimPtr(req.Comment)

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	base, bErr := loadAgentBase(ctx, d, wsID, id)
	if bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}
	if base.EditingVersionID == nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentNotPending, http.StatusOK))
		return
	}
	verID := *base.EditingVersionID
	var verSt string
	var rn, rc, bg, rp, idJ sql.NullString
	var sdlcID sql.NullInt64
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT status, role_name, role_code, business_background, responsibilities, sdlc_id, identity_json
		 FROM agent_version WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		verID, wsID,
	).Scan(&verSt, &rn, &rc, &bg, &rp, &sdlcID, &idJ)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentVersionNotFound, http.StatusOK))
		return
	}
	if verSt != "PENDING" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentNotPending, http.StatusOK))
		return
	}
	if envErr := validateVersionEnvRefsExist(ctx, d, wsID, verID); envErr != nil {
		result.WriteError(w, r, envErr)
		return
	}

	frozenIdentity := buildIdentityJSON(base.Name, nullStrPtr(rn), nullStrPtr(rc), nullStrPtr(bg), nullStrPtr(rp), nullInt64Ptr(sdlcID), extractEvolutionMode(idJ))

	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		_, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE agent_version
			 SET status = 'APPROVED', identity_json = ?, reviewer_id = ?, review_comment = ?, reviewed_at = CURRENT_TIMESTAMP,
			     modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ?`,
			frozenIdentity, p.UserID, comment, p.UserID, verID,
		)
		if err != nil {
			return err
		}
		_, err = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE agent
			 SET status = 'ONLINE', online_version_id = ?, editing_version_id = NULL,
			     modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ? AND tenant_id = ?`,
			verID, p.UserID, id, wsID,
		)
		recordAudit(txCtx, d, wsID, p.UserID, "AGENT", "APPROVE", "AGENT", id, map[string]any{"approvedVersionId": verID})
		return err
	})
	vo, _ := loadAgentVO(ctx, d, wsID, id)
	result.WriteOK(w, vo)
}

func agReject(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.reject", "AGENT_REVIEW", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Comment *string `json:"comment"`
	}
	_ = httpx.ReadOptionalJSON(r, &req)
	comment := trimPtr(req.Comment)

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	base, bErr := loadAgentBase(ctx, d, wsID, id)
	if bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}
	if base.EditingVersionID == nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentNotPending, http.StatusOK))
		return
	}
	var verSt string
	if err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT status FROM agent_version WHERE id = ? AND tenant_id = ?`, *base.EditingVersionID, wsID).Scan(&verSt); err != nil || verSt != "PENDING" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentNotPending, http.StatusOK))
		return
	}

	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		_, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE agent_version
			 SET status = 'REJECTED', reviewer_id = ?, review_comment = ?, reviewed_at = CURRENT_TIMESTAMP,
			     modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ?`,
			p.UserID, comment, p.UserID, *base.EditingVersionID,
		)
		if err != nil {
			return err
		}
		if base.OnlineVersionID == nil {
			_, _ = d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`UPDATE agent SET status = 'DRAFT', modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
				 WHERE id = ?`,
				p.UserID, id,
			)
		}
		recordAudit(txCtx, d, wsID, p.UserID, "AGENT", "REJECT", "AGENT", id, map[string]any{"rejectedVersionId": *base.EditingVersionID})
		return nil
	})
	vo, _ := loadAgentVO(ctx, d, wsID, id)
	result.WriteOK(w, vo)
}

func agRollback(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.rollback", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		VersionNo int `json:"versionNo"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	if _, bErr := loadAgentBase(ctx, d, wsID, id); bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}

	var targetVerID int64
	var targetStatus string
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, status FROM agent_version WHERE tenant_id = ? AND agent_id = ? AND version_no = ? AND is_deleted = 0`,
		wsID, id, req.VersionNo,
	).Scan(&targetVerID, &targetStatus)
	if err != nil || targetStatus != "APPROVED" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentRollbackTargetInvalid, http.StatusOK))
		return
	}
	if envErr := validateVersionEnvRefsExist(ctx, d, wsID, targetVerID); envErr != nil {
		result.WriteError(w, r, envErr)
		return
	}

	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE agent SET status = 'ONLINE', online_version_id = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ?`,
		targetVerID, p.UserID, id, wsID,
	)
	recordAudit(ctx, d, wsID, p.UserID, "AGENT", "ROLLBACK", "AGENT", id, map[string]any{"versionNo": req.VersionNo})
	vo, _ := loadAgentVO(ctx, d, wsID, id)
	result.WriteOK(w, vo)
}

func agOffline(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.offline", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	base, bErr := loadAgentBase(ctx, d, wsID, id)
	if bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}
	if base.Kind == "PLATFORM" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentPlatformNoOffline, http.StatusOK))
		return
	}
	if base.Status != "ONLINE" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentNotOnline, http.StatusOK))
		return
	}
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE agent SET status = 'OFFLINE', modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ?`,
		p.UserID, id, wsID,
	)
	recordAudit(ctx, d, wsID, p.UserID, "AGENT", "OFFLINE", "AGENT", id, nil)
	vo, _ := loadAgentVO(ctx, d, wsID, id)
	result.WriteOK(w, vo)
}

func agOnline(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.online", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	base, bErr := loadAgentBase(ctx, d, wsID, id)
	if bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}
	if base.Status != "OFFLINE" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentNotOffline, http.StatusOK))
		return
	}

	var approvedVerID int64
	if base.OnlineVersionID != nil && *base.OnlineVersionID > 0 {
		approvedVerID = *base.OnlineVersionID
	} else {
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id FROM agent_version WHERE tenant_id = ? AND agent_id = ? AND status = 'APPROVED' AND is_deleted = 0 ORDER BY version_no DESC LIMIT 1`,
			wsID, id,
		).Scan(&approvedVerID)
	}
	if approvedVerID <= 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentOnlineNoApprovedVersion, http.StatusOK))
		return
	}
	if envErr := validateVersionEnvRefsExist(ctx, d, wsID, approvedVerID); envErr != nil {
		result.WriteError(w, r, envErr)
		return
	}

	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE agent SET status = 'ONLINE', online_version_id = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ?`,
		approvedVerID, p.UserID, id, wsID,
	)
	recordAudit(ctx, d, wsID, p.UserID, "AGENT", "ONLINE", "AGENT", id, nil)
	vo, _ := loadAgentVO(ctx, d, wsID, id)
	result.WriteOK(w, vo)
}

func agListVersions(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "agent.listVersions", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	if _, bErr := loadAgentBase(ctx, d, wsID, id); bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}

	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, version_no, status, role_name, role_code, submit_note, gmt_create
		 FROM agent_version WHERE tenant_id = ? AND agent_id = ? AND is_deleted = 0
		 ORDER BY version_no DESC`,
		wsID, id,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()
	out := make([]AgentVersionSummaryVO, 0)
	for rows.Next() {
		var s AgentVersionSummaryVO
		var rn, rc, sn sql.NullString
		if rows.Scan(&s.ID, &s.VersionNo, &s.Status, &rn, &rc, &sn, &s.GmtCreate) == nil {
			s.RoleName = nullStrPtr(rn)
			s.RoleCode = nullStrPtr(rc)
			s.SubmitNote = nullStrPtr(sn)
			out = append(out, s)
		}
	}
	result.WriteOK(w, out)
}

func agGetVersion(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "agent.getVersion", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	verNo, bizErr := httpx.PathInt64(r, "versionNo")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	if _, bErr := loadAgentBase(ctx, d, wsID, id); bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}
	var verID int64
	if err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM agent_version WHERE tenant_id = ? AND agent_id = ? AND version_no = ? AND is_deleted = 0`,
		wsID, id, verNo,
	).Scan(&verID); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentVersionNotFound, http.StatusOK))
		return
	}
	vo, loadErr := loadAgentVersionVO(ctx, d, wsID, verID)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	result.WriteOK(w, vo)
}

// --- Agent Version Subtable Bindings ---

func agAddRepoPerm(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.addRepoPerm", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		RepoID                int64    `json:"repoId"`
		PermLevel             string   `json:"permLevel"`
		AllowedBranchPatterns []string `json:"allowedBranchPatterns"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil || req.RepoID <= 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	base, bErr := loadAgentBase(ctx, d, wsID, id)
	if bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}
	if base.Kind == "PLATFORM" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentPlatformRepoLocked, http.StatusOK))
		return
	}
	if _, rErr := loadRepoVO(ctx, d, wsID, req.RepoID); rErr != nil {
		result.WriteError(w, r, rErr)
		return
	}
	lvl := strings.ToUpper(strings.TrimSpace(req.PermLevel))
	if lvl == "" {
		lvl = "WRITE"
	}
	if lvl != "READ" && lvl != "WRITE" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	var patPtr *string
	if len(req.AllowedBranchPatterns) > 0 {
		b, _ := json.Marshal(req.AllowedBranchPatterns)
		s := string(b)
		patPtr = &s
	}

	var opErr *result.BizError
	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		verID, dErr := ensureDraftVersion(txCtx, d, wsID, p.UserID, base)
		if dErr != nil {
			opErr = dErr
			return dErr
		}
		_, _ = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`DELETE FROM agent_repo_perm WHERE tenant_id = ? AND agent_version_id = ? AND repo_id = ?`,
			wsID, verID, req.RepoID,
		)
		_, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`INSERT INTO agent_repo_perm (tenant_id, agent_version_id, repo_id, perm_level, allowed_branch_patterns)
			 VALUES (?, ?, ?, ?, ?)`,
			wsID, verID, req.RepoID, lvl, patPtr,
		)
		return err
	})
	if opErr != nil {
		result.WriteError(w, r, opErr)
		return
	}
	result.WriteOK[any](w, nil)
}

func agRemoveRepoPerm(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.removeRepoPerm", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	repoID, bizErr := httpx.PathInt64(r, "repoId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	base, bErr := loadAgentBase(ctx, d, wsID, id)
	if bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}
	if base.Kind == "PLATFORM" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrAgentPlatformRepoLocked, http.StatusOK))
		return
	}
	var opErr *result.BizError
	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		verID, dErr := ensureDraftVersion(txCtx, d, wsID, p.UserID, base)
		if dErr != nil {
			opErr = dErr
			return dErr
		}
		_, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`DELETE FROM agent_repo_perm WHERE tenant_id = ? AND agent_version_id = ? AND repo_id = ?`,
			wsID, verID, repoID,
		)
		return err
	})
	if opErr != nil {
		result.WriteError(w, r, opErr)
		return
	}
	result.WriteOK[any](w, nil)
}

func agAddSkill(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.addSkill", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		SkillID int64 `json:"skillId"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil || req.SkillID <= 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	base, bErr := loadAgentBase(ctx, d, wsID, id)
	if bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}
	if _, sErr := loadSkillVO(ctx, d, wsID, req.SkillID, nil); sErr != nil {
		result.WriteError(w, r, sErr)
		return
	}

	var opErr *result.BizError
	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		verID, dErr := ensureDraftVersion(txCtx, d, wsID, p.UserID, base)
		if dErr != nil {
			opErr = dErr
			return dErr
		}
		var exists int
		_ = d.Store.Conn(txCtx).QueryRowContext(
			txCtx,
			`SELECT COUNT(1) FROM agent_skill WHERE tenant_id = ? AND agent_version_id = ? AND skill_id = ?`,
			wsID, verID, req.SkillID,
		).Scan(&exists)
		if exists == 0 {
			_, err := d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`INSERT INTO agent_skill (tenant_id, agent_version_id, skill_id) VALUES (?, ?, ?)`,
				wsID, verID, req.SkillID,
			)
			return err
		}
		return nil
	})
	if opErr != nil {
		result.WriteError(w, r, opErr)
		return
	}
	result.WriteOK[any](w, nil)
}

func agRemoveSkill(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.removeSkill", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	skillID, bizErr := httpx.PathInt64(r, "skillId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	base, bErr := loadAgentBase(ctx, d, wsID, id)
	if bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}
	var opErr *result.BizError
	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		verID, dErr := ensureDraftVersion(txCtx, d, wsID, p.UserID, base)
		if dErr != nil {
			opErr = dErr
			return dErr
		}
		_, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`DELETE FROM agent_skill WHERE tenant_id = ? AND agent_version_id = ? AND skill_id = ?`,
			wsID, verID, skillID,
		)
		return err
	})
	if opErr != nil {
		result.WriteError(w, r, opErr)
		return
	}
	result.WriteOK[any](w, nil)
}

func agAddMemoryRef(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.addMemoryRef", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		MemoryID int64  `json:"memoryId"`
		Source   string `json:"source"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil || req.MemoryID <= 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	base, bErr := loadAgentBase(ctx, d, wsID, id)
	if bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}
	if _, mErr := loadLegacyMemoryVO(ctx, d, wsID, req.MemoryID); mErr != nil {
		result.WriteError(w, r, mErr)
		return
	}
	src := strings.ToUpper(strings.TrimSpace(req.Source))
	if src == "" {
		src = "MANUAL"
	}

	var opErr *result.BizError
	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		verID, dErr := ensureDraftVersion(txCtx, d, wsID, p.UserID, base)
		if dErr != nil {
			opErr = dErr
			return dErr
		}
		_, _ = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`DELETE FROM agent_memory_ref WHERE tenant_id = ? AND agent_version_id = ? AND memory_id = ?`,
			wsID, verID, req.MemoryID,
		)
		_, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`INSERT INTO agent_memory_ref (tenant_id, agent_version_id, memory_id, source) VALUES (?, ?, ?, ?)`,
			wsID, verID, req.MemoryID, src,
		)
		return err
	})
	if opErr != nil {
		result.WriteError(w, r, opErr)
		return
	}
	result.WriteOK[any](w, nil)
}

func agRemoveMemoryRef(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.removeMemoryRef", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	memoryID, bizErr := httpx.PathInt64(r, "memoryId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	base, bErr := loadAgentBase(ctx, d, wsID, id)
	if bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}
	var opErr *result.BizError
	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		verID, dErr := ensureDraftVersion(txCtx, d, wsID, p.UserID, base)
		if dErr != nil {
			opErr = dErr
			return dErr
		}
		_, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`DELETE FROM agent_memory_ref WHERE tenant_id = ? AND agent_version_id = ? AND memory_id = ?`,
			wsID, verID, memoryID,
		)
		return err
	})
	if opErr != nil {
		result.WriteError(w, r, opErr)
		return
	}
	result.WriteOK[any](w, nil)
}

func agListMemories(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "agent.listMemories", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	base, bErr := loadAgentBase(ctx, d, wsID, id)
	if bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}
	var verID int64
	if base.EditingVersionID != nil {
		verID = *base.EditingVersionID
	} else if base.OnlineVersionID != nil {
		verID = *base.OnlineVersionID
	}
	if verID <= 0 {
		result.WriteOK(w, []AgentMemoryRefItemVO{})
		return
	}
	verVO, vErr := loadAgentVersionVO(ctx, d, wsID, verID)
	if vErr != nil {
		result.WriteOK(w, []AgentMemoryRefItemVO{})
		return
	}
	result.WriteOK(w, verVO.MemoryRefs)
}

func agAddEnvVarRef(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.addEnvVarRef", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	envID, bizErr := httpx.PathInt64(r, "environmentVariableId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	base, bErr := loadAgentBase(ctx, d, wsID, id)
	if bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}
	if _, eErr := loadEnvVarVO(ctx, d, wsID, envID); eErr != nil {
		result.WriteError(w, r, eErr)
		return
	}

	var opErr *result.BizError
	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		verID, dErr := ensureDraftVersion(txCtx, d, wsID, p.UserID, base)
		if dErr != nil {
			opErr = dErr
			return dErr
		}
		var exists int
		_ = d.Store.Conn(txCtx).QueryRowContext(
			txCtx,
			`SELECT COUNT(1) FROM agent_environment_variable_ref WHERE tenant_id = ? AND agent_version_id = ? AND environment_variable_id = ?`,
			wsID, verID, envID,
		).Scan(&exists)
		if exists == 0 {
			_, err := d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`INSERT INTO agent_environment_variable_ref (tenant_id, agent_version_id, environment_variable_id) VALUES (?, ?, ?)`,
				wsID, verID, envID,
			)
			return err
		}
		return nil
	})
	if opErr != nil {
		result.WriteError(w, r, opErr)
		return
	}
	result.WriteOK[any](w, nil)
}

func agRemoveEnvVarRef(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "agent.removeEnvVarRef", "AGENT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	envID, bizErr := httpx.PathInt64(r, "environmentVariableId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	base, bErr := loadAgentBase(ctx, d, wsID, id)
	if bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}
	var opErr *result.BizError
	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		verID, dErr := ensureDraftVersion(txCtx, d, wsID, p.UserID, base)
		if dErr != nil {
			opErr = dErr
			return dErr
		}
		_, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`DELETE FROM agent_environment_variable_ref WHERE tenant_id = ? AND agent_version_id = ? AND environment_variable_id = ?`,
			wsID, verID, envID,
		)
		return err
	})
	if opErr != nil {
		result.WriteError(w, r, opErr)
		return
	}
	result.WriteOK[any](w, nil)
}

func agListSquads(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "agent.listSquads", "AGENT", "SQUAD")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	if _, bErr := loadAgentBase(ctx, d, wsID, id); bErr != nil {
		result.WriteError(w, r, bErr)
		return
	}

	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT sq.id FROM squad sq
		 INNER JOIN squad_member sm ON sm.squad_id = sq.id AND sm.tenant_id = sq.tenant_id
		 WHERE sq.tenant_id = ? AND sm.agent_id = ? AND sq.is_deleted = 0
		 ORDER BY sq.id ASC`,
		wsID, id,
	)
	if err != nil {
		result.WriteOK(w, []SquadVO{})
		return
	}
	var ids []int64
	for rows.Next() {
		var sid int64
		if rows.Scan(&sid) == nil {
			ids = append(ids, sid)
		}
	}
	rows.Close()

	out := make([]SquadVO, 0, len(ids))
	for _, sid := range ids {
		if sqVO, sErr := loadSquadVO(ctx, d, wsID, sid, false); sErr == nil && sqVO != nil {
			out = append(out, *sqVO)
		}
	}
	result.WriteOK(w, out)
}

// ============================================================================
// ChiefOfStaffSetupController, PlatformAgentController, PlatformIntelligenceController
// ============================================================================

func computePlatformAgentStatus(ctx context.Context, d *app.Deps, wsID int64) PlatformAgentStatusVO {
	var agentID int64
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM agent WHERE tenant_id = ? AND kind = 'PLATFORM' AND is_deleted = 0 ORDER BY id ASC LIMIT 1`,
		wsID,
	).Scan(&agentID)
	if err != nil || agentID <= 0 {
		return PlatformAgentStatusVO{
			State:               "NOT_CONFIGURED",
			ExecutorCount:       0,
			OnlineExecutorCount: 0,
		}
	}
	total, online := countAgentExecutors(ctx, d, wsID, agentID)
	state := "NOT_CONFIGURED"
	if total > 0 {
		if online > 0 {
			state = "OK"
		} else {
			state = "OFFLINE"
		}
	}
	return PlatformAgentStatusVO{
		State:               state,
		AgentID:             &agentID,
		ExecutorCount:       total,
		OnlineExecutorCount: online,
	}
}

func platformAgentStatus(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "platformAgent.status")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	result.WriteOK(w, computePlatformAgentStatus(r.Context(), d, p.CurrentWorkspaceID))
}

func platformIntelligenceStatus(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "platformIntelligence.status")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	st := computePlatformAgentStatus(r.Context(), d, p.CurrentWorkspaceID)
	ready := st.State == "OK"
	result.WriteOK(w, map[string]any{
		"ready":               ready,
		"available":           ready,
		"state":               st.State,
		"agentId":             st.AgentID,
		"executorCount":       st.ExecutorCount,
		"onlineExecutorCount": st.OnlineExecutorCount,
	})
}

func buildDefaultChiefLaunchConfigJSON(spec clispec.CliSpec) (string, *result.BizError) {
	fields, bizErr := spec.ResolveLaunchFields(spec, spec.FallbackModels(), nil, nil, nil, nil, false)
	if bizErr != nil {
		return "", bizErr
	}
	payload := map[string]any{
		"maxConcurrentDispatches": 10,
	}
	if fields.MemoryMode != nil {
		payload["memoryMode"] = *fields.MemoryMode
	}
	if fields.Model != nil {
		payload["model"] = *fields.Model
	}
	if fields.ReasoningEffort != nil {
		payload["reasoningEffort"] = *fields.ReasoningEffort
	}
	if fields.ContextWindow != nil {
		payload["contextWindow"] = *fields.ContextWindow
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	return string(raw), nil
}

func isChiefLaunchConfigComplete(clientKind, rawCfg string) bool {
	if strings.TrimSpace(clientKind) == "" || strings.TrimSpace(rawCfg) == "" {
		return false
	}
	spec, ok := clispec.LookupByKind(clientKind)
	if !ok {
		return false
	}
	var parsed struct {
		MemoryMode      *string `json:"memoryMode"`
		Model           *string `json:"model"`
		ReasoningEffort *string `json:"reasoningEffort"`
		ContextWindow   *string `json:"contextWindow"`
	}
	if err := json.Unmarshal([]byte(rawCfg), &parsed); err != nil {
		return false
	}
	_, bizErr := spec.ValidateCompleteFields(spec, clispec.ResolvedLaunchFields{
		MemoryMode:      parsed.MemoryMode,
		Model:           parsed.Model,
		ReasoningEffort: parsed.ReasoningEffort,
		ContextWindow:   parsed.ContextWindow,
	}, spec.FallbackModels())
	return bizErr == nil
}

func inspectChiefExecutorSnapshot(ctx context.Context, d *app.Deps, wsID int64) map[string]any {
	st := computePlatformAgentStatus(ctx, d, wsID)
	var execID *int64
	var execName *string
	var execKind *string
	launchConfigured := false
	if st.AgentID != nil {
		var eid int64
		var ename string
		var ckind, lcfg sql.NullString
		if d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id, name, client_kind, launch_config FROM executor WHERE tenant_id = ? AND agent_id = ? AND is_deleted = 0 ORDER BY id DESC LIMIT 1`,
			wsID, *st.AgentID,
		).Scan(&eid, &ename, &ckind, &lcfg) == nil {
			execID = &eid
			execName = &ename
			if strings.TrimSpace(ckind.String) != "" {
				k := strings.TrimSpace(ckind.String)
				execKind = &k
			}
			launchConfigured = isChiefLaunchConfigComplete(ckind.String, lcfg.String)
		}
	}
	agentConfigured := st.AgentID != nil
	executorConfigured := st.ExecutorCount > 0
	ready := st.State == "OK" && launchConfigured
	return map[string]any{
		"state":               st.State,
		"configured":          executorConfigured,
		"online":              st.OnlineExecutorCount > 0,
		"ready":               ready,
		"agentId":             st.AgentID,
		"executorId":          execID,
		"executorName":        execName,
		"clientKind":          execKind,
		"agentConfigured":     agentConfigured,
		"skillsConfigured":    agentConfigured,
		"executorConfigured":  executorConfigured,
		"launchConfigured":    launchConfigured,
		"missingSkills":       []string{},
		"executorCount":       st.ExecutorCount,
		"onlineExecutorCount": st.OnlineExecutorCount,
	}
}

func cosInspect(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "chiefOfStaff.inspect")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	result.WriteOK(w, inspectChiefExecutorSnapshot(r.Context(), d, p.CurrentWorkspaceID))
}

func cosComplete(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "chiefOfStaff.complete")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Name       string  `json:"name"`
		ClientKind *string `json:"clientKind"`
	}
	_ = httpx.ReadOptionalJSON(r, &req)
	execName := strings.TrimSpace(req.Name)
	if execName == "" {
		execName = "chief-of-staff-executor"
	}
	rawKind := clispec.KindQoderCLI
	if req.ClientKind != nil && strings.TrimSpace(*req.ClientKind) != "" {
		rawKind = strings.TrimSpace(*req.ClientKind)
	}
	clientKind, spec, kindErr := clispec.RequireCreatableKind(rawKind, result.ErrExecutorClientKindInvalid)
	if kindErr != nil {
		result.WriteError(w, r, kindErr)
		return
	}
	launchCfgJSON, cfgErr := buildDefaultChiefLaunchConfigJSON(spec)
	if cfgErr != nil {
		result.WriteError(w, r, cfgErr)
		return
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	agentID, err := seedPlatformAgent(ctx, d, wsID, p.UserID)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}

	nowStr := time.Now().UTC().Format("2006-01-02 15:04:05.000")

	// If an executor already exists for Chief (e.g. repairing missing launch_config), backfill it idempotently.
	var existingID int64
	var existingKind, existingCfg sql.NullString
	if d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, client_kind, launch_config FROM executor WHERE tenant_id = ? AND agent_id = ? AND is_deleted = 0 ORDER BY id DESC LIMIT 1`,
		wsID, agentID,
	).Scan(&existingID, &existingKind, &existingCfg) == nil && existingID > 0 {
		effKind := strings.TrimSpace(existingKind.String)
		if effKind == "" {
			effKind = clientKind
		}
		if !isChiefLaunchConfigComplete(effKind, existingCfg.String) {
			repairSpec, ok := clispec.LookupByKind(effKind)
			if !ok {
				repairSpec = spec
				effKind = clientKind
			}
			if repairedJSON, rErr := buildDefaultChiefLaunchConfigJSON(repairSpec); rErr == nil {
				_, _ = d.Store.Conn(ctx).ExecContext(
					ctx,
					`UPDATE executor SET client_kind = ?, launch_config = ?, config_version = CASE WHEN config_version <= 0 THEN 1 ELSE config_version + 1 END, modifier_id = ?, gmt_modified = ? WHERE id = ? AND tenant_id = ?`,
					effKind, repairedJSON, p.UserID, nowStr, existingID, wsID,
				)
			}
		}
		resp := inspectChiefExecutorSnapshot(ctx, d, wsID)
		result.WriteOK(w, resp)
		return
	}

	plainToken := "awexec_" + strings.ReplaceAll(uuid.NewString(), "-", "") + strings.ReplaceAll(uuid.NewString(), "-", "")[:11]
	var encToken string
	if d.Crypto != nil {
		var encErr error
		encToken, encErr = d.Crypto.Encrypt(plainToken)
		if encErr != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
			return
		}
	} else {
		encToken = "b64:" + base64.StdEncoding.EncodeToString([]byte(plainToken))
	}
	res, insErr := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO executor (tenant_id, agent_id, name, token_ref, status, client_kind, launch_config, config_version, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted)
		 VALUES (?, ?, ?, ?, 'OFFLINE', ?, ?, 1, ?, ?, ?, ?, 0)`,
		wsID, agentID, execName, encToken, clientKind, launchCfgJSON, nowStr, nowStr, p.UserID, p.UserID,
	)
	if insErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	execID, _ := res.LastInsertId()
	resp := inspectChiefExecutorSnapshot(ctx, d, wsID)
	resp["executorId"] = execID
	resp["executorName"] = execName
	resp["clientKind"] = clientKind
	resp["token"] = plainToken
	result.WriteOK(w, resp)
}
