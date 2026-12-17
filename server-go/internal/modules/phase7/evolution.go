package phase7

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const (
	bayesianPriorAlpha = 1.0
	bayesianPriorBeta  = 1.0
)

type BayesianEvidenceCommand struct {
	AssetType       string   `json:"assetType"`
	AssetID         *int64   `json:"assetId"`
	PosteriorType   string   `json:"posteriorType"`
	ContextKey      string   `json:"contextKey"`
	SourceType      string   `json:"sourceType"`
	SourceRef       string   `json:"sourceRef"`
	Outcome         string   `json:"outcome"`
	Observation     *float64 `json:"observation"`
	Weight          *float64 `json:"weight"`
	EvidenceJSON    *string  `json:"evidenceJson"`
	DependencyGroup *string  `json:"dependencyGroup"`
	IdempotencyKey  *string  `json:"idempotencyKey"`
}

type BayesianEvidenceVO struct {
	ID                  int64   `json:"id"`
	TenantID            int64   `json:"tenantId"`
	AssetType           string  `json:"assetType"`
	AssetID             int64   `json:"assetId"`
	PosteriorType       string  `json:"posteriorType"`
	ContextKey          string  `json:"contextKey"`
	SourceType          string  `json:"sourceType"`
	SourceRef           string  `json:"sourceRef"`
	Outcome             string  `json:"outcome"`
	Weight              float64 `json:"weight"`
	EvidenceJSON        *string `json:"evidenceJson"`
	DependencyGroup     *string `json:"dependencyGroup"`
	IdempotencyKey      *string `json:"idempotencyKey"`
	Alpha               float64 `json:"alpha"`
	Beta                float64 `json:"beta"`
	PosteriorMean       float64 `json:"posteriorMean"`
	EffectiveSampleSize float64 `json:"effectiveSampleSize"`
	GmtCreate           string  `json:"gmtCreate"`
	CreatorID           *int64  `json:"creatorId"`
}

type BayesianTriggerDecision struct {
	ShouldInvestigate   bool     `json:"shouldInvestigate"`
	PosteriorMean       *float64 `json:"posteriorMean"`
	EffectiveSampleSize *float64 `json:"effectiveSampleSize"`
	CredibleUpperBound  *float64 `json:"credibleUpperBound90"`
}

type EvolutionProposalVO struct {
	ID                 int64   `json:"id"`
	TenantID           int64   `json:"tenantId"`
	AssetType          string  `json:"assetType"`
	AssetID            *int64  `json:"assetId"`
	TriggerType        string  `json:"triggerType"`
	RootEvidenceJSON   string  `json:"rootEvidenceJson"`
	PolicyJSON         *string `json:"policyJson"`
	CandidatePatchJSON string  `json:"candidatePatchJson"`
	Status             string  `json:"status"`
	LifecycleJSON      *string `json:"lifecycleJson"`
	ValidationJSON     *string `json:"validationJson,omitempty"`
	ReplayJSON         *string `json:"replayJson,omitempty"`
	GateJSON           *string `json:"gateJson,omitempty"`
	ReleaseJSON        *string `json:"releaseJson,omitempty"`
	RollbackJSON       *string `json:"rollbackJson,omitempty"`
	TrialJSON          *string `json:"trialJson,omitempty"`
	GmtCreate          string  `json:"gmtCreate"`
	GmtModified        string  `json:"gmtModified"`
	CreatorID          *int64  `json:"creatorId"`
	ModifierID         *int64  `json:"modifierId"`
	IsDeleted          int     `json:"isDeleted"`
	Version            int     `json:"version"`
}

type EvolutionGateRunVO struct {
	ID         *int64 `json:"id"`
	TenantID   int64  `json:"tenantId"`
	ProposalID int64  `json:"proposalId"`
	GateType   string `json:"gateType"`
	Verdict    string `json:"verdict"`
	ResultJSON string `json:"resultJson"`
	GmtCreate  string `json:"gmtCreate"`
	CreatorID  int64  `json:"creatorId"`
}

type EvolutionTrialDecision struct {
	ProposalID                  int64    `json:"proposalId"`
	Decision                    string   `json:"decision"`
	ProposalStatus              string   `json:"proposalStatus"`
	ReasonCode                  string   `json:"reasonCode"`
	TaskPatternKey              *string  `json:"taskPatternKey"`
	BaselinePosteriorMean       *float64 `json:"baselinePosteriorMean"`
	BaselineEffectiveSampleSize *float64 `json:"baselineEffectiveSampleSize"`
	CandidatePosteriorMean      *float64 `json:"candidatePosteriorMean"`
	CandidateEffectiveSampleSz  *float64 `json:"candidateEffectiveSampleSize"`
	PosteriorWinProbability     *float64 `json:"posteriorWinProbability"`
	PosteriorLoseProbability    *float64 `json:"posteriorLoseProbability"`
	ExpectedLift                *float64 `json:"expectedLift"`
	TargetPosteriorType         string   `json:"targetPosteriorType"`
	ReliabilityGuardProbability *float64 `json:"reliabilityGuardProbability"`
}

type EvolutionAssetManifestCardVO struct {
	AssetType           string   `json:"assetType"`
	AssetID             int64    `json:"assetId"`
	Name                string   `json:"name"`
	Category            *string  `json:"category"`
	TriggerHint         *string  `json:"triggerHint"`
	LazyLoadRef         string   `json:"lazyLoadRef"`
	Version             int      `json:"version"`
	PosteriorMean       *float64 `json:"posteriorMean"`
	EffectiveSampleSize *float64 `json:"effectiveSampleSize"`
}

type EvolutionAssetManifestVO struct {
	ContextKey *string                        `json:"contextKey"`
	Limit      int                            `json:"limit"`
	Cards      []EvolutionAssetManifestCardVO `json:"cards"`
}

func registerEvolutionRoutes(reg *registry.Registry, d *app.Deps) {
	// 1. BayesianEvidenceController (3 routes)
	handleRoute(reg, "evolution.BayesianEvidenceController.record:POST:/api/evolution/evidence", http.MethodPost, "/api/evolution/evidence", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_WRITE", "记录贝叶斯证据")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var cmd BayesianEvidenceCommand
		if be := httpx.ReadJSON(r, &cmd); be != nil {
			result.WriteError(w, r, be)
			return
		}
		vo, be := recordBayesianEvidence(r.Context(), d, wsID, p.UserID, &cmd)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, *vo)
	})

	handleRoute(reg, "evolution.BayesianEvidenceController.recordEvent:POST:/api/evolution/evidence/events", http.MethodPost, "/api/evolution/evidence/events", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_WRITE", "记录演进证据事件")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			AssetType       string   `json:"assetType"`
			AssetID         *int64   `json:"assetId"`
			PosteriorType   string   `json:"posteriorType"`
			ContextKey      string   `json:"contextKey"`
			SourceType      string   `json:"sourceType"`
			SourceRef       string   `json:"sourceRef"`
			RawOutcome      string   `json:"rawOutcome"`
			Observation     *float64 `json:"observation"`
			RawEventJSON    *string  `json:"rawEventJson"`
			Weight          *float64 `json:"weight"`
			DependencyGroup *string  `json:"dependencyGroup"`
			IdempotencyKey  *string  `json:"idempotencyKey"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		vo, be := recordLedgerEvidenceEvent(r.Context(), d, wsID, p.UserID, req.AssetType, req.AssetID, req.PosteriorType, req.ContextKey, req.SourceType, req.SourceRef, req.RawOutcome, req.Observation, req.Weight, req.RawEventJSON, req.DependencyGroup, req.IdempotencyKey)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, *vo)
	})

	handleRoute(reg, "evolution.BayesianEvidenceController.triggerCheck:POST:/api/evolution/evidence/trigger-check", http.MethodPost, "/api/evolution/evidence/trigger-check", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWorkspace(r, d, "READ_WRITE", "检查演进触发条件")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		var req struct {
			AssetType               string   `json:"assetType"`
			AssetID                 *int64   `json:"assetId"`
			PosteriorType           string   `json:"posteriorType"`
			ContextKey              string   `json:"contextKey"`
			MinEffectiveSampleSize  *float64 `json:"minEffectiveSampleSize"`
			CredibleUpperBoundBelow *float64 `json:"credibleUpperBoundBelow"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		if strings.TrimSpace(req.AssetType) == "" || req.AssetID == nil || strings.TrimSpace(req.PosteriorType) == "" || strings.TrimSpace(req.ContextKey) == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
			return
		}
		minSample := 5.0
		if req.MinEffectiveSampleSize != nil {
			minSample = *req.MinEffectiveSampleSize
		}
		threshold := 0.30
		if req.CredibleUpperBoundBelow != nil {
			threshold = *req.CredibleUpperBoundBelow
		}
		result.WriteOK(w, computeBayesianTriggerDecision(r.Context(), d, wsID, req.AssetType, *req.AssetID, req.PosteriorType, req.ContextKey, minSample, threshold))
	})

	// 2. EvolutionAdminController (2 routes)
	handleRoute(reg, "evolution.EvolutionAdminController.overview:GET:/api/evolution/admin/overview", http.MethodGet, "/api/evolution/admin/overview", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWorkspace(r, d, "READ_ONLY", "查看演进管理信息")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		limit := httpx.QueryInt(r, "limit", 20)
		if limit < 1 || limit > 100 {
			limit = 20
		}
		result.WriteOK(w, map[string]any{
			"proposals": listRecentProposals(r.Context(), d, wsID, limit),
			"evidence":  listRecentEvidence(r.Context(), d, wsID, limit),
		})
	})

	handleRoute(reg, "evolution.EvolutionAdminController.assetManifest:GET:/api/evolution/admin/asset-manifest", http.MethodGet, "/api/evolution/admin/asset-manifest", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWorkspace(r, d, "READ_ONLY", "查看演进管理信息")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		assetType := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("assetType")))
		contextKey := strings.TrimSpace(r.URL.Query().Get("contextKey"))
		limit := httpx.QueryInt(r, "limit", 20)
		if limit < 1 || limit > 100 {
			limit = 20
		}
		result.WriteOK(w, buildEvolutionAssetManifest(r.Context(), d, wsID, assetType, contextKey, limit))
	})

	// 3. EvolutionGateRunController (1 route)
	handleRoute(reg, "evolution.EvolutionGateRunController.record:POST:/api/evolution/gates", http.MethodPost, "/api/evolution/gates", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_WRITE", "记录演进门禁运行")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleRecordEvolutionGate(w, r, d, p.UserID, wsID)
	})

	// 4. EvolutionProposalController (7 routes)
	handleRoute(reg, "evolution.EvolutionProposalController.propose:POST:/api/evolution/proposals", http.MethodPost, "/api/evolution/proposals", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_WRITE", "创建演进提案")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleCreateProposal(w, r, d, p.UserID, wsID)
	})

	handleRoute(reg, "evolution.EvolutionProposalController.validate:POST:/api/evolution/proposals/{id}/validate", http.MethodPost, "/api/evolution/proposals/{id}/validate", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_WRITE", "校验演进提案")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if be := validateEvolutionProposal(r.Context(), d, wsID, id, p.UserID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK[any](w, nil)
	})

	handleRoute(reg, "evolution.EvolutionProposalController.recordReplay:POST:/api/evolution/proposals/{id}/replay", http.MethodPost, "/api/evolution/proposals/{id}/replay", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_WRITE", "记录演进回放")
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
			ReplayJSON string `json:"replayJson"`
		}
		if be := httpx.ReadJSON(r, &req); be != nil {
			result.WriteError(w, r, be)
			return
		}
		if be := recordProposalReplay(r.Context(), d, wsID, id, req.ReplayJSON, p.UserID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK[any](w, nil)
	})

	handleRoute(reg, "evolution.EvolutionProposalController.approve:POST:/api/evolution/proposals/{id}/approve", http.MethodPost, "/api/evolution/proposals/{id}/approve", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_WRITE", "通过演进提案")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		if be := approveEvolutionProposal(r.Context(), d, wsID, id, p.UserID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK[any](w, nil)
	})

	handleRoute(reg, "evolution.EvolutionProposalController.release:POST:/api/evolution/proposals/{id}/release", http.MethodPost, "/api/evolution/proposals/{id}/release", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_WRITE", "发布演进提案")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		// Enforce domain write guard before modifying REPO / SKILL
		prop, be := loadEvolutionProposalVO(r.Context(), d, wsID, id)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		dom := "SKILL"
		if prop.AssetType == "REPO_RELATION" {
			dom = "REPO"
		}
		if _, _, dErr := requireWorkspace(r, d, "READ_WRITE", "发布演进提案", dom); dErr != nil {
			result.WriteError(w, r, dErr)
			return
		}
		if be := releaseEvolutionProposal(r.Context(), d, wsID, id, p.UserID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK[any](w, nil)
	})

	handleRoute(reg, "evolution.EvolutionProposalController.agentRelease:POST:/api/evolution/proposals/{id}/agent-release", http.MethodPost, "/api/evolution/proposals/{id}/agent-release", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_WRITE", "发布演进智能体")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleAgentReleaseProposal(w, r, d, p.UserID, wsID)
	})

	handleRoute(reg, "evolution.EvolutionProposalController.reject:POST:/api/evolution/proposals/{id}/reject", http.MethodPost, "/api/evolution/proposals/{id}/reject", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_WRITE", "驳回演进提案")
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
			Reason string `json:"reason"`
		}
		_ = httpx.ReadOptionalJSON(r, &req)
		if be := rejectEvolutionProposal(r.Context(), d, wsID, id, req.Reason, p.UserID); be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK[any](w, nil)
	})

	// 5. EvolutionRollbackController (1 route)
	handleRoute(reg, "evolution.EvolutionRollbackController.rollback:POST:/api/evolution/rollback/{proposalId}", http.MethodPost, "/api/evolution/rollback/{proposalId}", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_WRITE", "回滚演进变更")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		propID, be := httpx.PathInt64(r, "proposalId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		res, be := rollbackEvolutionProposal(r.Context(), d, wsID, propID, p.UserID)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, res)
	})

	// 6. EvolutionRunController (1 route)
	handleRoute(reg, "evolution.EvolutionRunController.run:POST:/api/evolution/run", http.MethodPost, "/api/evolution/run", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_WRITE", "执行演进运行")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleEvolutionRun(w, r, d, p.UserID, wsID)
	})

	// 7. EvolutionTrialController (3 routes)
	handleRoute(reg, "evolution.EvolutionTrialController.start:POST:/api/evolution/proposals/{id}/trial/start", http.MethodPost, "/api/evolution/proposals/{id}/trial/start", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_WRITE", "启动演进试验")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleEvolutionTrialStart(w, r, d, p.UserID, wsID)
	})

	handleRoute(reg, "evolution.EvolutionTrialController.recordOutcome:POST:/api/evolution/proposals/{id}/trial/evidence", http.MethodPost, "/api/evolution/proposals/{id}/trial/evidence", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_WRITE", "记录演进试验结果")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleEvolutionTrialOutcome(w, r, d, p.UserID, wsID)
	})

	handleRoute(reg, "evolution.EvolutionTrialController.decide:POST:/api/evolution/proposals/{id}/trial/decide", http.MethodPost, "/api/evolution/proposals/{id}/trial/decide", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_WRITE", "决策演进试验")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleEvolutionTrialDecide(w, r, d, p.UserID, wsID)
	})

	// 8. EvolutionAutomationController (3 routes)
	handleRoute(reg, "evolution.EvolutionAutomationController.orchestrate:POST:/api/evolution/orchestrate", http.MethodPost, "/api/evolution/orchestrate", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_WRITE", "编排演进自动化")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleEvolutionOrchestrate(w, r, d, p.UserID, wsID)
	})

	handleRoute(reg, "evolution.EvolutionAutomationController.executeReplay:POST:/api/evolution/replay/execute", http.MethodPost, "/api/evolution/replay/execute", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_WRITE", "执行演进回放")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleEvolutionExecuteReplay(w, r, d, p.UserID, wsID)
	})

	handleRoute(reg, "evolution.EvolutionAutomationController.postprocessCanary:POST:/api/evolution/canary/postprocess", http.MethodPost, "/api/evolution/canary/postprocess", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWorkspace(r, d, "READ_WRITE", "处理演进灰度结果")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		handleEvolutionCanaryPostprocess(w, r, d, p.UserID, wsID)
	})
}

// --- Bayesian Evidence Service ---

func recordBayesianEvidence(ctx context.Context, d *app.Deps, wsID, userID int64, cmd *BayesianEvidenceCommand) (*BayesianEvidenceVO, *result.BizError) {
	if cmd == nil || strings.TrimSpace(cmd.AssetType) == "" || cmd.AssetID == nil || *cmd.AssetID <= 0 ||
		strings.TrimSpace(cmd.PosteriorType) == "" || strings.TrimSpace(cmd.ContextKey) == "" ||
		strings.TrimSpace(cmd.SourceType) == "" || strings.TrimSpace(cmd.SourceRef) == "" ||
		strings.TrimSpace(cmd.Outcome) == "" {
		return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}
	outcome := strings.ToUpper(strings.TrimSpace(cmd.Outcome))
	if outcome != "POSITIVE" && outcome != "NEGATIVE" {
		return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}
	if cmd.Observation != nil && (*cmd.Observation < 0.0 || *cmd.Observation > 1.0 || math.IsNaN(*cmd.Observation)) {
		return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}
	evMap := make(map[string]any)
	if cmd.EvidenceJSON != nil && strings.TrimSpace(*cmd.EvidenceJSON) != "" {
		var rawAny any
		if err := json.Unmarshal([]byte(*cmd.EvidenceJSON), &rawAny); err != nil {
			return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
		}
		if obj, ok := rawAny.(map[string]any); ok {
			for k, v := range obj {
				evMap[k] = v
			}
		} else {
			evMap["raw"] = rawAny
		}
	}

	assetType := strings.ToUpper(strings.TrimSpace(cmd.AssetType))
	postType := strings.ToUpper(strings.TrimSpace(cmd.PosteriorType))
	ctxKey := strings.TrimSpace(cmd.ContextKey)
	srcType := strings.ToUpper(strings.TrimSpace(cmd.SourceType))
	srcRef := strings.TrimSpace(cmd.SourceRef)

	// Idempotency lookup if idempotencyKey provided
	if cmd.IdempotencyKey != nil && strings.TrimSpace(*cmd.IdempotencyKey) != "" {
		if existing := findEvidenceByIdempotency(ctx, d, wsID, strings.TrimSpace(*cmd.IdempotencyKey)); existing != nil {
			return existing, nil
		}
	}

	alpha, beta := bayesianPriorAlpha, bayesianPriorBeta
	if latest := findLatestEvidence(ctx, d, wsID, assetType, *cmd.AssetID, postType, ctxKey); latest != nil {
		alpha = latest.Alpha
		beta = latest.Beta
	}

	weight := 1.0
	if cmd.Weight != nil && *cmd.Weight > 0 {
		weight = *cmd.Weight
	}
	// Discount repeated dependency group evidence by 0.5
	if cmd.DependencyGroup != nil && strings.TrimSpace(*cmd.DependencyGroup) != "" {
		var depCount int
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM evolution_evidence WHERE tenant_id = ? AND asset_type = ? AND asset_id = ? AND dependency_group = ?`,
			wsID, assetType, *cmd.AssetID, strings.TrimSpace(*cmd.DependencyGroup),
		).Scan(&depCount)
		if depCount > 0 {
			weight = weight / float64(depCount+1)
		}
	}

	obs := 0.0
	if cmd.Observation != nil {
		obs = *cmd.Observation
	} else if outcome == "POSITIVE" {
		obs = 1.0
	}
	evMap["observation"] = obs
	evJSONStr := mustJSONString(evMap)

	alpha += weight * obs
	beta += weight * (1.0 - obs)
	postMean := alpha / (alpha + beta)
	effSample := alpha + beta - bayesianPriorAlpha - bayesianPriorBeta

	var depArg, idempArg any
	if cmd.DependencyGroup != nil && strings.TrimSpace(*cmd.DependencyGroup) != "" {
		depArg = strings.TrimSpace(*cmd.DependencyGroup)
	}
	if cmd.IdempotencyKey != nil && strings.TrimSpace(*cmd.IdempotencyKey) != "" {
		idempArg = strings.TrimSpace(*cmd.IdempotencyKey)
	}
	nowStr := nowDBTime()
	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO evolution_evidence
		 (tenant_id, asset_type, asset_id, posterior_type, context_key, source_type, source_ref, outcome,
		  weight, evidence_json, dependency_group, idempotency_key, alpha, beta, posterior_mean, effective_sample_size, gmt_create, creator_id)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		wsID, assetType, *cmd.AssetID, postType, ctxKey, srcType, srcRef, outcome,
		weight, evJSONStr, depArg, idempArg, alpha, beta, postMean, effSample, nowStr, userID,
	)
	if err != nil {
		if isDuplicateErr(err) && idempArg != nil {
			if existing := findEvidenceByIdempotency(ctx, d, wsID, idempArg.(string)); existing != nil {
				return existing, nil
			}
		}
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusOK)
	}
	newID, _ := res.LastInsertId()
	return loadBayesianEvidenceByID(ctx, d, wsID, newID), nil
}

func recordLedgerEvidenceEvent(ctx context.Context, d *app.Deps, wsID, userID int64, assetType string, assetID *int64, posteriorType, contextKey, sourceType, sourceRef, rawOutcome string, observation, weight *float64, rawEventJSON, depGroup, idempKey *string) (*BayesianEvidenceVO, *result.BizError) {
	ro := strings.ToUpper(strings.TrimSpace(rawOutcome))
	outcome := "NEGATIVE"
	switch ro {
	case "POSITIVE", "PASS", "PASSED", "SUCCESS", "SUCCEEDED", "ADOPTED", "APPROVED":
		outcome = "POSITIVE"
	case "NEGATIVE", "FAIL", "FAILED", "REJECTED", "ERROR", "ROLLBACK":
		outcome = "NEGATIVE"
	default:
		if observation != nil && *observation >= 0.5 {
			outcome = "POSITIVE"
		} else if ro == "" && observation == nil {
			return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
		}
	}
	post := strings.TrimSpace(posteriorType)
	if post == "" {
		post = "UTILITY"
	}
	return recordBayesianEvidence(ctx, d, wsID, userID, &BayesianEvidenceCommand{
		AssetType:       assetType,
		AssetID:         assetID,
		PosteriorType:   post,
		ContextKey:      contextKey,
		SourceType:      sourceType,
		SourceRef:       sourceRef,
		Outcome:         outcome,
		Observation:     observation,
		Weight:          weight,
		EvidenceJSON:    rawEventJSON,
		DependencyGroup: depGroup,
		IdempotencyKey:  idempKey,
	})
}

func computeBayesianTriggerDecision(ctx context.Context, d *app.Deps, wsID int64, assetType string, assetID int64, posteriorType, contextKey string, minSample, threshold float64) BayesianTriggerDecision {
	latest := findLatestEvidence(ctx, d, wsID, strings.ToUpper(strings.TrimSpace(assetType)), assetID, strings.ToUpper(strings.TrimSpace(posteriorType)), strings.TrimSpace(contextKey))
	if latest == nil {
		return BayesianTriggerDecision{ShouldInvestigate: false}
	}
	mean := latest.PosteriorMean
	ess := latest.EffectiveSampleSize
	// Normal approximation to 90% Beta upper credible bound (z_0.90 = 1.28155)
	denom := (latest.Alpha + latest.Beta) * (latest.Alpha + latest.Beta) * (latest.Alpha + latest.Beta + 1.0)
	stdDev := 0.0
	if denom > 0 {
		stdDev = math.Sqrt((latest.Alpha * latest.Beta) / denom)
	}
	ub90 := math.Min(1.0, mean+1.28155*stdDev)
	should := ess >= minSample && ub90 < threshold
	return BayesianTriggerDecision{
		ShouldInvestigate:   should,
		PosteriorMean:       &mean,
		EffectiveSampleSize: &ess,
		CredibleUpperBound:  &ub90,
	}
}

const selectEvidenceCols = `id, tenant_id, asset_type, asset_id, posterior_type, context_key, source_type, source_ref,
	outcome, weight, evidence_json, dependency_group, idempotency_key, alpha, beta, posterior_mean, effective_sample_size, gmt_create, creator_id`

func scanBayesianEvidenceVO(s rowScanner) (BayesianEvidenceVO, error) {
	var vo BayesianEvidenceVO
	var evJSON, dep, idemp sql.NullString
	var creator sql.NullInt64
	var gCreate string
	err := s.Scan(
		&vo.ID, &vo.TenantID, &vo.AssetType, &vo.AssetID, &vo.PosteriorType, &vo.ContextKey,
		&vo.SourceType, &vo.SourceRef, &vo.Outcome, &vo.Weight, &evJSON, &dep, &idemp,
		&vo.Alpha, &vo.Beta, &vo.PosteriorMean, &vo.EffectiveSampleSize, &gCreate, &creator,
	)
	if err != nil {
		return vo, err
	}
	vo.EvidenceJSON = nullStrPtr(evJSON)
	vo.DependencyGroup = nullStrPtr(dep)
	vo.IdempotencyKey = nullStrPtr(idemp)
	vo.GmtCreate = formatDBTimeISO(gCreate)
	vo.CreatorID = nullInt64Ptr(creator)
	return vo, nil
}

func loadBayesianEvidenceByID(ctx context.Context, d *app.Deps, wsID, id int64) *BayesianEvidenceVO {
	row := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT `+selectEvidenceCols+` FROM evolution_evidence WHERE tenant_id = ? AND id = ? LIMIT 1`, wsID, id)
	vo, err := scanBayesianEvidenceVO(row)
	if err != nil {
		return nil
	}
	return &vo
}

func findEvidenceByIdempotency(ctx context.Context, d *app.Deps, wsID int64, key string) *BayesianEvidenceVO {
	row := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT `+selectEvidenceCols+` FROM evolution_evidence WHERE tenant_id = ? AND idempotency_key = ? LIMIT 1`, wsID, key)
	vo, err := scanBayesianEvidenceVO(row)
	if err != nil {
		return nil
	}
	return &vo
}

func findLatestEvidence(ctx context.Context, d *app.Deps, wsID int64, assetType string, assetID int64, posteriorType, contextKey string) *BayesianEvidenceVO {
	row := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT `+selectEvidenceCols+` FROM evolution_evidence
		 WHERE tenant_id = ? AND asset_type = ? AND asset_id = ? AND posterior_type = ? AND context_key = ?
		 ORDER BY id DESC LIMIT 1`,
		wsID, assetType, assetID, posteriorType, contextKey,
	)
	vo, err := scanBayesianEvidenceVO(row)
	if err != nil {
		return nil
	}
	return &vo
}

func listRecentEvidence(ctx context.Context, d *app.Deps, wsID int64, limit int) []BayesianEvidenceVO {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT `+selectEvidenceCols+` FROM evolution_evidence WHERE tenant_id = ? ORDER BY id DESC LIMIT ?`,
		wsID, limit,
	)
	if err != nil {
		return []BayesianEvidenceVO{}
	}
	defer rows.Close()
	out := make([]BayesianEvidenceVO, 0)
	for rows.Next() {
		if vo, sErr := scanBayesianEvidenceVO(rows); sErr == nil {
			out = append(out, vo)
		}
	}
	return out
}

// --- Proposal Lifecycle, Gates, Release & Rollback ---

func handleCreateProposal(w http.ResponseWriter, r *http.Request, d *app.Deps, userID, wsID int64) {
	var req struct {
		AssetType          string  `json:"assetType"`
		AssetID            *int64  `json:"assetId"`
		TriggerType        string  `json:"triggerType"`
		RootEvidenceJSON   string  `json:"rootEvidenceJson"`
		PolicyJSON         *string `json:"policyJson"`
		CandidatePatchJSON string  `json:"candidatePatchJson"`
	}
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	prop, be := createEvolutionProposal(r.Context(), d, wsID, userID, req.AssetType, req.AssetID, req.TriggerType, req.RootEvidenceJSON, req.PolicyJSON, req.CandidatePatchJSON)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK(w, *prop)
}

func createEvolutionProposal(ctx context.Context, d *app.Deps, wsID, userID int64, assetType string, assetID *int64, triggerType, rootEvidenceJSON string, policyJSON *string, candidatePatchJSON string) (*EvolutionProposalVO, *result.BizError) {
	at := strings.ToUpper(strings.TrimSpace(assetType))
	tt := strings.ToUpper(strings.TrimSpace(triggerType))
	if at == "" || tt == "" {
		return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}
	if at == "MEMORY" {
		return nil, result.NewKeyedError(result.ErrConflict.Code, "evolution.memory_retired", nil, "Memory proposals are retired; use the canonical memory store", http.StatusConflict, nil)
	}
	if at != "SKILL" && at != "REPO_RELATION" {
		return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}
	if be := validateRootEvidenceJSON(rootEvidenceJSON); be != nil {
		return nil, be
	}
	if _, be := parseNonEmptyJSONObject(candidatePatchJSON); be != nil {
		return nil, be
	}

	var assetArg, policyArg any
	if assetID != nil && *assetID > 0 {
		assetArg = *assetID
	}
	if policyJSON != nil && strings.TrimSpace(*policyJSON) != "" {
		policyArg = strings.TrimSpace(*policyJSON)
	}
	nowStr := nowDBTime()
	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO evolution_proposal
		 (tenant_id, asset_type, asset_id, trigger_type, root_evidence_json, policy_json, candidate_patch_json,
		  status, lifecycle_json, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 'PROPOSED', NULL, ?, ?, ?, ?, 0, 0)`,
		wsID, at, assetArg, tt, rootEvidenceJSON, policyArg, candidatePatchJSON, nowStr, nowStr, userID, userID,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusOK)
	}
	newID, _ := res.LastInsertId()
	return loadEvolutionProposalVO(ctx, d, wsID, newID)
}

func validateRootEvidenceJSON(raw string) *result.BizError {
	var arr []map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &arr); err != nil || len(arr) == 0 {
		return result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}
	for _, item := range arr {
		st, _ := item["sourceType"].(string)
		sr, _ := item["sourceRef"].(string)
		if strings.TrimSpace(st) == "" || strings.TrimSpace(sr) == "" {
			return result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
		}
	}
	return nil
}

func parseNonEmptyJSONObject(raw string) (map[string]any, *result.BizError) {
	var m map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &m); err != nil || len(m) == 0 {
		return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}
	return m, nil
}

func parseProposalLifecycle(prop *EvolutionProposalVO) map[string]any {
	out := make(map[string]any)
	if prop != nil && prop.LifecycleJSON != nil && strings.TrimSpace(*prop.LifecycleJSON) != "" {
		_ = json.Unmarshal([]byte(*prop.LifecycleJSON), &out)
	}
	return out
}

func validateEvolutionProposal(ctx context.Context, d *app.Deps, wsID, proposalID, userID int64) *result.BizError {
	prop, be := loadEvolutionProposalVO(ctx, d, wsID, proposalID)
	if be != nil {
		return be
	}
	if prop.Status != "PROPOSED" {
		return result.FromErrorDef(result.ErrConflict, http.StatusConflict)
	}
	if be := validateRootEvidenceJSON(prop.RootEvidenceJSON); be != nil {
		return be
	}
	if _, be := parseNonEmptyJSONObject(prop.CandidatePatchJSON); be != nil {
		return be
	}
	lc := parseProposalLifecycle(prop)
	lc["validation"] = map[string]any{
		"verdict": "PASS",
		"checks":  []string{"schema", "traceableEvidence", "candidatePatch"},
	}
	return updateProposalStatusAndLifecycle(ctx, d, wsID, proposalID, "VALIDATED", mustJSONString(lc), prop.Version, userID)
}

func recordProposalReplay(ctx context.Context, d *app.Deps, wsID, proposalID int64, replayJSON string, userID int64) *result.BizError {
	prop, be := loadEvolutionProposalVO(ctx, d, wsID, proposalID)
	if be != nil {
		return be
	}
	if prop.Status != "VALIDATED" {
		return result.FromErrorDef(result.ErrConflict, http.StatusConflict)
	}
	repObj, be := parseNonEmptyJSONObject(replayJSON)
	if be != nil {
		return be
	}
	verdict, _ := repObj["verdict"].(string)
	verdict = strings.ToUpper(strings.TrimSpace(verdict))
	if verdict != "PASS" && verdict != "FAIL" && verdict != "INCONCLUSIVE" {
		return result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}
	nextStatus := "REPLAY_" + verdict
	if verdict == "PASS" {
		nextStatus = "REPLAY_PASSED"
	}
	lc := parseProposalLifecycle(prop)
	lc["replay"] = repObj
	if be := updateProposalStatusAndLifecycle(ctx, d, wsID, proposalID, nextStatus, mustJSONString(lc), prop.Version, userID); be != nil {
		return be
	}
	if prop.AssetID != nil && *prop.AssetID > 0 && verdict != "INCONCLUSIVE" {
		patch, _ := parseNonEmptyJSONObject(prop.CandidatePatchJSON)
		ctxKey, _ := patch["contextKey"].(string)
		if strings.TrimSpace(ctxKey) == "" {
			ctxKey = fmt.Sprintf("%s:%d", prop.AssetType, *prop.AssetID)
		}
		outc := "NEGATIVE"
		if verdict == "PASS" {
			outc = "POSITIVE"
		}
		_, _ = recordBayesianEvidence(ctx, d, wsID, userID, &BayesianEvidenceCommand{
			AssetType:     prop.AssetType,
			AssetID:       prop.AssetID,
			PosteriorType: "UPLIFT",
			ContextKey:    ctxKey,
			SourceType:    "REPLAY_RESULT",
			SourceRef:     fmt.Sprintf("proposal:%d:replay", proposalID),
			Outcome:       outc,
			EvidenceJSON:  &replayJSON,
		})
	}
	return nil
}

func approveEvolutionProposal(ctx context.Context, d *app.Deps, wsID, proposalID, userID int64) *result.BizError {
	prop, be := loadEvolutionProposalVO(ctx, d, wsID, proposalID)
	if be != nil {
		return be
	}
	if prop.Status != "REPLAY_PASSED" && prop.Status != "TRIAL_ADOPTED" {
		return result.FromErrorDef(result.ErrConflict, http.StatusConflict)
	}
	lcStr := ""
	if prop.LifecycleJSON != nil {
		lcStr = *prop.LifecycleJSON
	}
	return updateProposalStatusAndLifecycle(ctx, d, wsID, proposalID, "APPROVED", lcStr, prop.Version, userID)
}

func releaseEvolutionProposal(ctx context.Context, d *app.Deps, wsID, proposalID, userID int64) *result.BizError {
	prop, be := loadEvolutionProposalVO(ctx, d, wsID, proposalID)
	if be != nil {
		return be
	}
	if prop.Status != "APPROVED" {
		return result.FromErrorDef(result.ErrConflict, http.StatusConflict)
	}
	patch, be := parseNonEmptyJSONObject(prop.CandidatePatchJSON)
	if be != nil {
		return be
	}
	lc := parseProposalLifecycle(prop)
	if !proposalHasReleaseEvidence(lc) {
		return result.FromErrorDef(result.ErrConflict, http.StatusConflict)
	}

	nowStr := nowDBTime()
	releaseMeta := map[string]any{
		"proposalId": proposalID,
		"assetType":  prop.AssetType,
	}

	switch prop.AssetType {
	case "REPO_RELATION":
		fromRepo := anyToInt64(patch["fromRepoId"])
		toRepo := anyToInt64(patch["toRepoId"])
		relType, _ := patch["relationType"].(string)
		desc, _ := patch["description"].(string)
		if fromRepo <= 0 || toRepo <= 0 || strings.TrimSpace(relType) == "" {
			return result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
		}
		if fromRepo == toRepo {
			return result.FromErrorDef(result.ErrRepoRelationSelfRef, http.StatusOK)
		}
		res, err := d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO repo_relation (tenant_id, from_repo_id, to_repo_id, relation_type, description, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
			wsID, fromRepo, toRepo, strings.TrimSpace(relType), nullableStr(desc), nowStr, nowStr, userID, userID,
		)
		if err != nil {
			if isDuplicateErr(err) {
				return result.FromErrorDef(result.ErrRepoRelationDuplicate, http.StatusOK)
			}
			return result.FromErrorDef(result.ErrSystemError, http.StatusOK)
		}
		relID, _ := res.LastInsertId()
		releaseMeta["assetId"] = relID
		releaseMeta["beforeJson"] = nil
		releaseMeta["afterJson"] = mustJSONString(map[string]any{"id": relID, "fromRepoId": fromRepo, "toRepoId": toRepo, "relationType": relType})

	case "SKILL":
		if pa, _ := patch["policyAction"].(string); strings.EqualFold(pa, "RETIRE") {
			return result.NewKeyedError(result.ErrConflict.Code, "evolution.retire_decision", nil, "RETIRE requires an explicit agent-version unbind/release decision", http.StatusConflict, nil)
		}
		mode, _ := patch["mode"].(string)
		mode = strings.ToUpper(strings.TrimSpace(mode))
		if mode == "" {
			mode = "UPDATE"
		}
		name, _ := patch["name"].(string)
		skType, _ := patch["type"].(string)
		installSpec, _ := patch["installSpec"].(string)
		desc, _ := patch["description"].(string)
		name = strings.TrimSpace(name)
		skType = strings.ToUpper(strings.TrimSpace(skType))
		if skType == "" {
			skType = "SKILLS"
		}
		releaseMeta["mode"] = mode
		if mode == "CREATE" {
			if name == "" {
				return result.FromErrorDef(result.ErrSkillNameRequired, http.StatusOK)
			}
			res, err := d.Store.Conn(ctx).ExecContext(
				ctx,
				`INSERT INTO skill (tenant_id, type, name, install_spec, description, source_type, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted, version)
				 VALUES (?, ?, ?, ?, ?, 'INSTALL_SPEC', ?, ?, ?, ?, 0, 0)`,
				wsID, skType, name, nullableStr(installSpec), nullableStr(desc), nowStr, nowStr, userID, userID,
			)
			if err != nil {
				if isDuplicateErr(err) {
					return result.FromErrorDef(result.ErrSkillDuplicateName, http.StatusOK)
				}
				return result.FromErrorDef(result.ErrSystemError, http.StatusOK)
			}
			skID, _ := res.LastInsertId()
			releaseMeta["assetId"] = skID
			releaseMeta["assetVersion"] = 0
			releaseMeta["beforeJson"] = nil
			releaseMeta["afterJson"] = mustJSONString(map[string]any{"id": skID, "name": name, "type": skType})
		} else {
			if prop.AssetID == nil || *prop.AssetID <= 0 {
				return result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
			}
			var oldName, oldType string
			var oldSpec, oldDesc sql.NullString
			var oldVer int
			qErr := d.Store.Conn(ctx).QueryRowContext(
				ctx,
				`SELECT name, type, install_spec, description, version FROM skill WHERE tenant_id = ? AND id = ? AND is_deleted = 0 LIMIT 1`,
				wsID, *prop.AssetID,
			).Scan(&oldName, &oldType, &oldSpec, &oldDesc, &oldVer)
			if qErr != nil {
				return result.FromErrorDef(result.ErrSkillNotFound, http.StatusOK)
			}
			beforeSnap := mustJSONString(map[string]any{
				"id":          *prop.AssetID,
				"name":        oldName,
				"type":        oldType,
				"installSpec": nullStrPtr(oldSpec),
				"description": nullStrPtr(oldDesc),
				"version":     oldVer,
			})
			newName := oldName
			if name != "" {
				newName = name
			}
			newSpec := nullStrPtr(oldSpec)
			if strings.TrimSpace(installSpec) != "" {
				s := strings.TrimSpace(installSpec)
				newSpec = &s
			}
			newDesc := nullStrPtr(oldDesc)
			if strings.TrimSpace(desc) != "" {
				s := strings.TrimSpace(desc)
				newDesc = &s
			}
			_, uErr := d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE skill SET name = ?, install_spec = ?, description = ?, modifier_id = ?, gmt_modified = ?, version = version + 1
				 WHERE tenant_id = ? AND id = ? AND is_deleted = 0`,
				newName, newSpec, newDesc, userID, nowStr, wsID, *prop.AssetID,
			)
			if uErr != nil {
				return result.FromErrorDef(result.ErrSystemError, http.StatusOK)
			}
			releaseMeta["assetId"] = *prop.AssetID
			releaseMeta["assetVersion"] = oldVer + 1
			releaseMeta["beforeJson"] = beforeSnap
			releaseMeta["afterJson"] = mustJSONString(map[string]any{"id": *prop.AssetID, "name": newName, "version": oldVer + 1})
		}
	default:
		return result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}

	lc["release"] = releaseMeta
	return updateProposalStatusAndLifecycle(ctx, d, wsID, proposalID, "RELEASED", mustJSONString(lc), prop.Version, userID)
}

func proposalHasReleaseEvidence(lc map[string]any) bool {
	if rep, ok := lc["replay"].(map[string]any); ok {
		if v, _ := rep["verdict"].(string); strings.EqualFold(v, "PASS") {
			return true
		}
	}
	if tr, ok := lc["trial"].(map[string]any); ok {
		if dec, _ := tr["decision"].(string); strings.EqualFold(dec, "ADOPT") {
			return true
		}
	}
	return false
}

func handleRecordEvolutionGate(w http.ResponseWriter, r *http.Request, d *app.Deps, userID, wsID int64) {
	var cmd struct {
		ProposalID *int64 `json:"proposalId"`
		GateType   string `json:"gateType"`
		Verdict    string `json:"verdict"`
		ResultJSON string `json:"resultJson"`
	}
	if be := httpx.ReadJSON(r, &cmd); be != nil {
		result.WriteError(w, r, be)
		return
	}
	gt := strings.ToUpper(strings.TrimSpace(cmd.GateType))
	vd := strings.ToUpper(strings.TrimSpace(cmd.Verdict))
	if cmd.ProposalID == nil || (gt != "BENCHMARK" && gt != "SHADOW" && gt != "CANARY") ||
		(vd != "PASS" && vd != "FAIL" && vd != "INCONCLUSIVE") || strings.TrimSpace(cmd.ResultJSON) == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
		return
	}
	var parsedResult any
	if err := json.Unmarshal([]byte(cmd.ResultJSON), &parsedResult); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
		return
	}
	prop, be := loadEvolutionProposalVO(r.Context(), d, wsID, *cmd.ProposalID)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	lc := parseProposalLifecycle(prop)
	gates, _ := lc["gates"].(map[string]any)
	if gates == nil {
		gates = make(map[string]any)
	}
	gates[gt] = map[string]any{
		"proposalId": *cmd.ProposalID,
		"gateType":   gt,
		"verdict":    vd,
		"result":     parsedResult,
		"creatorId":  userID,
	}
	lc["gates"] = gates
	if be := updateProposalStatusAndLifecycle(r.Context(), d, wsID, prop.ID, prop.Status, mustJSONString(lc), prop.Version, userID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK(w, EvolutionGateRunVO{
		TenantID:   wsID,
		ProposalID: *cmd.ProposalID,
		GateType:   gt,
		Verdict:    vd,
		ResultJSON: cmd.ResultJSON,
		GmtCreate:  formatDBTimeISO(nowDBTime()),
		CreatorID:  userID,
	})
}

func handleAgentReleaseProposal(w http.ResponseWriter, r *http.Request, d *app.Deps, userID, wsID int64) {
	id, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var cmd struct {
		AllowRelease            *bool    `json:"allowRelease"`
		RequiredGateTypes       []string `json:"requiredGateTypes"`
		AllowCanaryInconclusive bool     `json:"allowCanaryInconclusive"`
	}
	_ = httpx.ReadOptionalJSON(r, &cmd)
	prop, be := loadEvolutionProposalVO(r.Context(), d, wsID, id)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if cmd.AllowRelease != nil && !*cmd.AllowRelease {
		result.WriteOK(w, map[string]any{
			"proposalId": id,
			"action":     "HOLD",
			"status":     prop.Status,
		})
		return
	}
	lc := parseProposalLifecycle(prop)
	gates, _ := lc["gates"].(map[string]any)
	for _, reqGate := range cmd.RequiredGateTypes {
		gt := strings.ToUpper(strings.TrimSpace(reqGate))
		gObj, _ := gates[gt].(map[string]any)
		if gObj == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
			return
		}
		vd, _ := gObj["verdict"].(string)
		if vd != "PASS" && !(gt == "CANARY" && vd == "INCONCLUSIVE" && cmd.AllowCanaryInconclusive) {
			result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
			return
		}
	}
	if prop.Status == "REPLAY_PASSED" || prop.Status == "TRIAL_ADOPTED" {
		if be := approveEvolutionProposal(r.Context(), d, wsID, id, userID); be != nil {
			result.WriteError(w, r, be)
			return
		}
	}
	if be := releaseEvolutionProposal(r.Context(), d, wsID, id, userID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK(w, map[string]any{
		"proposalId": id,
		"action":     "RELEASED",
		"status":     "RELEASED",
	})
}

func rejectEvolutionProposal(ctx context.Context, d *app.Deps, wsID, proposalID int64, reason string, userID int64) *result.BizError {
	prop, be := loadEvolutionProposalVO(ctx, d, wsID, proposalID)
	if be != nil {
		return be
	}
	lc := parseProposalLifecycle(prop)
	lc["release"] = map[string]any{
		"verdict": "REJECT",
		"reason":  strings.TrimSpace(reason),
	}
	return updateProposalStatusAndLifecycle(ctx, d, wsID, proposalID, "REJECTED", mustJSONString(lc), prop.Version, userID)
}

func rollbackEvolutionProposal(ctx context.Context, d *app.Deps, wsID, proposalID, userID int64) (map[string]any, *result.BizError) {
	prop, be := loadEvolutionProposalVO(ctx, d, wsID, proposalID)
	if be != nil {
		return nil, be
	}
	if prop.Status != "RELEASED" {
		return nil, result.FromErrorDef(result.ErrConflict, http.StatusConflict)
	}
	lc := parseProposalLifecycle(prop)
	relMeta, _ := lc["release"].(map[string]any)
	assetID := anyToInt64(relMeta["assetId"])
	if assetID == 0 && prop.AssetID != nil {
		assetID = *prop.AssetID
	}
	nowStr := nowDBTime()
	action := "REVERTED"

	switch prop.AssetType {
	case "REPO_RELATION":
		if assetID > 0 {
			_, _ = d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE repo_relation SET is_deleted = 1, modifier_id = ?, gmt_modified = ? WHERE tenant_id = ? AND id = ?`,
				userID, nowStr, wsID, assetID,
			)
		}
		action = "DELETED_RELATION"
	case "SKILL":
		mode, _ := relMeta["mode"].(string)
		if mode == "CREATE" && assetID > 0 {
			_, _ = d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE skill SET is_deleted = 1, modifier_id = ?, gmt_modified = ?, version = version + 1 WHERE tenant_id = ? AND id = ?`,
				userID, nowStr, wsID, assetID,
			)
			action = "DELETED_SKILL"
		} else if beforeStr, ok := relMeta["beforeJson"].(string); ok && strings.TrimSpace(beforeStr) != "" && assetID > 0 {
			var before map[string]any
			if json.Unmarshal([]byte(beforeStr), &before) == nil {
				bName, _ := before["name"].(string)
				bSpec, _ := before["installSpec"].(string)
				bDesc, _ := before["description"].(string)
				_, _ = d.Store.Conn(ctx).ExecContext(
					ctx,
					`UPDATE skill SET name = ?, install_spec = ?, description = ?, modifier_id = ?, gmt_modified = ?, version = version + 1
					 WHERE tenant_id = ? AND id = ?`,
					bName, nullableStr(bSpec), nullableStr(bDesc), userID, nowStr, wsID, assetID,
				)
			}
			action = "RESTORED_SKILL"
		}
	}

	lc["rollback"] = map[string]any{
		"proposalId": proposalID,
		"assetId":    assetID,
		"action":     action,
		"operatorId": userID,
	}
	if be := updateProposalStatusAndLifecycle(ctx, d, wsID, proposalID, "ROLLED_BACK", mustJSONString(lc), prop.Version, userID); be != nil {
		return nil, be
	}
	return map[string]any{
		"proposalId": proposalID,
		"assetId":    assetID,
		"assetType":  prop.AssetType,
		"status":     "ROLLED_BACK",
		"action":     action,
	}, nil
}

// --- Trial, Run, Orchestrate & Asset Manifest ---

func handleEvolutionTrialStart(w http.ResponseWriter, r *http.Request, d *app.Deps, userID, wsID int64) {
	id, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req struct {
		TaskPatternKey string `json:"taskPatternKey"`
	}
	_ = httpx.ReadOptionalJSON(r, &req)
	prop, be := loadEvolutionProposalVO(r.Context(), d, wsID, id)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if prop.Status != "PROPOSED" && prop.Status != "VALIDATED" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}
	tpk := strings.TrimSpace(req.TaskPatternKey)
	if tpk == "" {
		tpk = "default"
	}
	lc := parseProposalLifecycle(prop)
	lc["trial"] = map[string]any{
		"taskPatternKey": tpk,
		"baselineAlpha":  1.0,
		"baselineBeta":   1.0,
		"candidateAlpha": 1.0,
		"candidateBeta":  1.0,
		"decision":       "CONTINUE",
	}
	if be := updateProposalStatusAndLifecycle(r.Context(), d, wsID, id, "TRIAL", mustJSONString(lc), prop.Version, userID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	baseMean, candMean := 0.5, 0.5
	zeroESS := 0.0
	result.WriteOK(w, EvolutionTrialDecision{
		ProposalID:                  id,
		Decision:                    "CONTINUE",
		ProposalStatus:              "TRIAL",
		ReasonCode:                  "TRIAL_STARTED",
		TaskPatternKey:              &tpk,
		BaselinePosteriorMean:       &baseMean,
		BaselineEffectiveSampleSize: &zeroESS,
		CandidatePosteriorMean:      &candMean,
		CandidateEffectiveSampleSz:  &zeroESS,
		TargetPosteriorType:         "UPLIFT",
	})
}

func handleEvolutionTrialOutcome(w http.ResponseWriter, r *http.Request, d *app.Deps, userID, wsID int64) {
	id, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	var req struct {
		Arm            string   `json:"arm"`
		Outcome        string   `json:"outcome"`
		Observation    *float64 `json:"observation"`
		SourceRef      string   `json:"sourceRef"`
		EvidenceJSON   *string  `json:"evidenceJson"`
		IdempotencyKey *string  `json:"idempotencyKey"`
		Weight         *float64 `json:"weight"`
	}
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	prop, be := loadEvolutionProposalVO(r.Context(), d, wsID, id)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if prop.Status != "TRIAL" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}
	arm := strings.ToUpper(strings.TrimSpace(req.Arm))
	if arm == "" {
		arm = "CANDIDATE"
	}
	outc := strings.ToUpper(strings.TrimSpace(req.Outcome))
	obs := 0.0
	if req.Observation != nil {
		obs = *req.Observation
	} else if outc == "POSITIVE" || outc == "PASS" {
		obs = 1.0
	}
	wt := 1.0
	if req.Weight != nil && *req.Weight > 0 {
		wt = *req.Weight
	}

	lc := parseProposalLifecycle(prop)
	tr, _ := lc["trial"].(map[string]any)
	if tr == nil {
		tr = map[string]any{"taskPatternKey": "default"}
	}
	bA := anyToFloat(tr["baselineAlpha"], 1.0)
	bB := anyToFloat(tr["baselineBeta"], 1.0)
	cA := anyToFloat(tr["candidateAlpha"], 1.0)
	cB := anyToFloat(tr["candidateBeta"], 1.0)
	if arm == "BASELINE" {
		bA += wt * obs
		bB += wt * (1.0 - obs)
	} else {
		cA += wt * obs
		cB += wt * (1.0 - obs)
	}
	tr["baselineAlpha"] = bA
	tr["baselineBeta"] = bB
	tr["candidateAlpha"] = cA
	tr["candidateBeta"] = cB
	lc["trial"] = tr
	if be := updateProposalStatusAndLifecycle(r.Context(), d, wsID, id, "TRIAL", mustJSONString(lc), prop.Version, userID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK(w, evaluateTrialStats(id, "TRIAL", tr, false))
}

func handleEvolutionTrialDecide(w http.ResponseWriter, r *http.Request, d *app.Deps, userID, wsID int64) {
	id, be := httpx.PathInt64(r, "id")
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	prop, be := loadEvolutionProposalVO(r.Context(), d, wsID, id)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if prop.Status != "TRIAL" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}
	lc := parseProposalLifecycle(prop)
	tr, _ := lc["trial"].(map[string]any)
	if tr == nil {
		tr = map[string]any{"taskPatternKey": "default"}
	}
	dec := evaluateTrialStats(id, "TRIAL", tr, true)
	nextStatus := prop.Status
	switch dec.Decision {
	case "ADOPT":
		nextStatus = "TRIAL_ADOPTED"
	case "REJECT":
		nextStatus = "REJECTED"
	}
	tr["decision"] = dec.Decision
	lc["trial"] = tr
	dec.ProposalStatus = nextStatus
	if be := updateProposalStatusAndLifecycle(r.Context(), d, wsID, id, nextStatus, mustJSONString(lc), prop.Version, userID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK(w, dec)
}

func evaluateTrialStats(proposalID int64, curStatus string, tr map[string]any, finalize bool) EvolutionTrialDecision {
	bA := anyToFloat(tr["baselineAlpha"], 1.0)
	bB := anyToFloat(tr["baselineBeta"], 1.0)
	cA := anyToFloat(tr["candidateAlpha"], 1.0)
	cB := anyToFloat(tr["candidateBeta"], 1.0)
	tpk, _ := tr["taskPatternKey"].(string)

	bMean := bA / (bA + bB)
	cMean := cA / (cA + cB)
	bESS := bA + bB - 2.0
	cESS := cA + cB - 2.0
	lift := cMean - bMean

	bVar := (bA * bB) / ((bA + bB) * (bA + bB) * (bA + bB + 1.0))
	cVar := (cA * cB) / ((cA + cB) * (cA + cB) * (cA + cB + 1.0))
	diffSD := math.Sqrt(bVar + cVar)
	winProb := 0.5
	if diffSD > 0 {
		winProb = 0.5 * (1.0 + math.Erf(lift/(diffSD*math.Sqrt2)))
	}
	loseProb := 1.0 - winProb

	decision := "CONTINUE"
	reasonCode := "COLLECTING_EVIDENCE"
	if finalize {
		if cESS >= 2.0 && winProb >= 0.70 {
			decision = "ADOPT"
			reasonCode = "CANDIDATE_SUPERIOR"
		} else if cESS >= 2.0 && loseProb >= 0.70 {
			decision = "REJECT"
			reasonCode = "CANDIDATE_INFERIOR"
		} else {
			reasonCode = "INSUFFICIENT_SEPARATION"
		}
	}
	return EvolutionTrialDecision{
		ProposalID:                  proposalID,
		Decision:                    decision,
		ProposalStatus:              curStatus,
		ReasonCode:                  reasonCode,
		TaskPatternKey:              &tpk,
		BaselinePosteriorMean:       &bMean,
		BaselineEffectiveSampleSize: &bESS,
		CandidatePosteriorMean:      &cMean,
		CandidateEffectiveSampleSz:  &cESS,
		PosteriorWinProbability:     &winProb,
		PosteriorLoseProbability:    &loseProb,
		ExpectedLift:                &lift,
		TargetPosteriorType:         "UPLIFT",
		ReliabilityGuardProbability: &winProb,
	}
}

func handleEvolutionRun(w http.ResponseWriter, r *http.Request, d *app.Deps, userID, wsID int64) {
	var req struct {
		AssetType          string  `json:"assetType"`
		AssetID            *int64  `json:"assetId"`
		RootEvidenceJSON   string  `json:"rootEvidenceJson"`
		PolicyJSON         *string `json:"policyJson"`
		FailureSummary     string  `json:"failureSummary"`
		SuggestedPatchJSON string  `json:"suggestedPatchJson"`
		ContextKey         string  `json:"contextKey"`
	}
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	patchStr := strings.TrimSpace(req.SuggestedPatchJSON)
	if patchStr == "" {
		patchStr = mustJSONString(map[string]any{
			"mode":        "UPDATE",
			"description": strings.TrimSpace(req.FailureSummary),
			"contextKey":  strings.TrimSpace(req.ContextKey),
		})
	}
	rootEv := strings.TrimSpace(req.RootEvidenceJSON)
	if rootEv == "" {
		rootEv = mustJSONString([]map[string]any{
			{"sourceType": "EVOLUTION_RUN", "sourceRef": "manual:run"},
		})
	}
	prop, be := createEvolutionProposal(r.Context(), d, wsID, userID, req.AssetType, req.AssetID, "MANUAL", rootEv, req.PolicyJSON, patchStr)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK(w, map[string]any{
		"proposalId": prop.ID,
		"status":     prop.Status,
		"assetType":  prop.AssetType,
		"assetId":    prop.AssetID,
	})
}

func handleEvolutionOrchestrate(w http.ResponseWriter, r *http.Request, d *app.Deps, userID, wsID int64) {
	var req struct {
		EvidenceEvent            *BayesianEvidenceCommand `json:"evidenceEvent"`
		CandidateAssetType       string                   `json:"candidateAssetType"`
		CandidateAssetID         *int64                   `json:"candidateAssetId"`
		RootEvidenceJSON         string                   `json:"rootEvidenceJson"`
		FailureSummary           string                   `json:"failureSummary"`
		SuggestedPatchJSON       string                   `json:"suggestedPatchJson"`
		ContextKey               string                   `json:"contextKey"`
		AutoValidateBeforeReplay bool                     `json:"autoValidateBeforeReplay"`
		ReplaySuiteJSON          string                   `json:"replaySuiteJson"`
	}
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}

	var evidenceID *int64
	var postMean, effSample *float64
	if req.EvidenceEvent != nil && strings.TrimSpace(req.EvidenceEvent.AssetType) != "" && req.EvidenceEvent.AssetID != nil {
		if req.EvidenceEvent.Outcome == "" {
			req.EvidenceEvent.Outcome = "NEGATIVE"
		}
		if req.EvidenceEvent.PosteriorType == "" {
			req.EvidenceEvent.PosteriorType = "UTILITY"
		}
		if evVO, eErr := recordBayesianEvidence(r.Context(), d, wsID, userID, req.EvidenceEvent); eErr == nil && evVO != nil {
			evidenceID = &evVO.ID
			pm := evVO.PosteriorMean
			es := evVO.EffectiveSampleSize
			postMean = &pm
			effSample = &es
		}
	}

	assetType := strings.ToUpper(strings.TrimSpace(req.CandidateAssetType))
	if assetType == "" && req.EvidenceEvent != nil {
		assetType = strings.ToUpper(strings.TrimSpace(req.EvidenceEvent.AssetType))
	}
	if assetType == "" {
		assetType = "SKILL"
	}
	assetID := req.CandidateAssetID
	if assetID == nil && req.EvidenceEvent != nil {
		assetID = req.EvidenceEvent.AssetID
	}

	rootEv := strings.TrimSpace(req.RootEvidenceJSON)
	if rootEv == "" {
		ref := "orchestrate:auto"
		if evidenceID != nil {
			ref = fmt.Sprintf("evidence:%d", *evidenceID)
		}
		rootEv = mustJSONString([]map[string]any{
			{"sourceType": "ORCHESTRATE", "sourceRef": ref},
		})
	}
	patchStr := strings.TrimSpace(req.SuggestedPatchJSON)
	if patchStr == "" {
		patchStr = mustJSONString(map[string]any{
			"mode":        "UPDATE",
			"description": strings.TrimSpace(req.FailureSummary),
			"contextKey":  strings.TrimSpace(req.ContextKey),
		})
	}

	prop, be := createEvolutionProposal(r.Context(), d, wsID, userID, assetType, assetID, "MOTIF_FAILURE", rootEv, nil, patchStr)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}

	curStatus := prop.Status
	var replayVerdict *string
	if req.AutoValidateBeforeReplay {
		if validateEvolutionProposal(r.Context(), d, wsID, prop.ID, userID) == nil {
			curStatus = "VALIDATED"
			if strings.TrimSpace(req.ReplaySuiteJSON) != "" {
				if recordProposalReplay(r.Context(), d, wsID, prop.ID, req.ReplaySuiteJSON, userID) == nil {
					reloaded, _ := loadEvolutionProposalVO(r.Context(), d, wsID, prop.ID)
					if reloaded != nil {
						curStatus = reloaded.Status
					}
					v := "PASS"
					replayVerdict = &v
				}
			}
		}
	}

	result.WriteOK(w, map[string]any{
		"evidenceId": evidenceID,
		"policyDecision": map[string]any{
			"action":              "PROPOSE_PATCH",
			"shouldEvolve":        true,
			"reasonCode":          "ORCHESTRATED",
			"targetContextKey":    req.ContextKey,
			"posteriorMean":       postMean,
			"effectiveSampleSize": effSample,
		},
		"proposalId":     prop.ID,
		"proposalStatus": curStatus,
		"replayVerdict":  replayVerdict,
		"action":         "PROPOSED",
	})
}

func handleEvolutionExecuteReplay(w http.ResponseWriter, r *http.Request, d *app.Deps, userID, wsID int64) {
	var req struct {
		ProposalID      *int64 `json:"proposalId"`
		AutoValidate    bool   `json:"autoValidate"`
		ReplaySuiteJSON string `json:"replaySuiteJson"`
	}
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	if req.ProposalID == nil || *req.ProposalID <= 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
		return
	}
	prop, be := loadEvolutionProposalVO(r.Context(), d, wsID, *req.ProposalID)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	if prop.Status == "PROPOSED" && req.AutoValidate {
		if be := validateEvolutionProposal(r.Context(), d, wsID, prop.ID, userID); be != nil {
			result.WriteError(w, r, be)
			return
		}
	}
	repJSON := strings.TrimSpace(req.ReplaySuiteJSON)
	verdict := "PASS"
	if repJSON == "" {
		repJSON = mustJSONString(map[string]any{"verdict": "PASS", "executedBy": userID})
	} else if obj, oErr := parseNonEmptyJSONObject(repJSON); oErr == nil {
		if v, ok := obj["verdict"].(string); ok && strings.TrimSpace(v) != "" {
			verdict = strings.ToUpper(strings.TrimSpace(v))
		} else {
			obj["verdict"] = "PASS"
			repJSON = mustJSONString(obj)
		}
	}
	if be := recordProposalReplay(r.Context(), d, wsID, prop.ID, repJSON, userID); be != nil {
		result.WriteError(w, r, be)
		return
	}
	result.WriteOK(w, map[string]any{
		"proposalId": prop.ID,
		"verdict":    verdict,
		"replayJson": repJSON,
	})
}

func handleEvolutionCanaryPostprocess(w http.ResponseWriter, r *http.Request, d *app.Deps, userID, wsID int64) {
	var req struct {
		ProposalID           *int64  `json:"proposalId"`
		AssetType            string  `json:"assetType"`
		AssetID              *int64  `json:"assetId"`
		ContextKey           string  `json:"contextKey"`
		Verdict              string  `json:"verdict"`
		ResultJSON           *string `json:"resultJson"`
		RejectProposalOnFail bool    `json:"rejectProposalOnFail"`
	}
	if be := httpx.ReadJSON(r, &req); be != nil {
		result.WriteError(w, r, be)
		return
	}
	vd := strings.ToUpper(strings.TrimSpace(req.Verdict))
	if req.ProposalID == nil || (vd != "PASS" && vd != "FAIL" && vd != "INCONCLUSIVE") {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK))
		return
	}
	prop, be := loadEvolutionProposalVO(r.Context(), d, wsID, *req.ProposalID)
	if be != nil {
		result.WriteError(w, r, be)
		return
	}
	action := "RECORDED"
	if req.AssetID != nil && *req.AssetID > 0 && vd != "INCONCLUSIVE" {
		at := strings.TrimSpace(req.AssetType)
		if at == "" {
			at = prop.AssetType
		}
		ck := strings.TrimSpace(req.ContextKey)
		if ck == "" {
			ck = fmt.Sprintf("%s:%d", at, *req.AssetID)
		}
		outc := "NEGATIVE"
		if vd == "PASS" {
			outc = "POSITIVE"
		}
		_, _ = recordBayesianEvidence(r.Context(), d, wsID, userID, &BayesianEvidenceCommand{
			AssetType:     at,
			AssetID:       req.AssetID,
			PosteriorType: "UTILITY",
			ContextKey:    ck,
			SourceType:    "CANARY_GATE",
			SourceRef:     fmt.Sprintf("proposal:%d:canary", prop.ID),
			Outcome:       outc,
			EvidenceJSON:  req.ResultJSON,
		})
	}
	if vd == "FAIL" && req.RejectProposalOnFail {
		if prop.Status == "RELEASED" {
			_, _ = rollbackEvolutionProposal(r.Context(), d, wsID, prop.ID, userID)
			action = "ROLLED_BACK"
		} else {
			_ = rejectEvolutionProposal(r.Context(), d, wsID, prop.ID, "canary failed", userID)
			action = "REJECTED"
		}
	}
	result.WriteOK(w, map[string]any{
		"proposalId": prop.ID,
		"verdict":    vd,
		"action":     action,
	})
}

func buildEvolutionAssetManifest(ctx context.Context, d *app.Deps, wsID int64, assetType, contextKey string, limit int) EvolutionAssetManifestVO {
	cards := make([]EvolutionAssetManifestCardVO, 0)
	if assetType == "" || assetType == "SKILL" {
		rows, err := d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT id, name, type, description, version FROM skill WHERE tenant_id = ? AND is_deleted = 0 ORDER BY id DESC LIMIT ?`,
			wsID, limit,
		)
		if err == nil {
			for rows.Next() && len(cards) < limit {
				var id int64
				var name, skType string
				var desc sql.NullString
				var ver int
				if rows.Scan(&id, &name, &skType, &desc, &ver) == nil {
					ck := contextKey
					if ck == "" {
						ck = fmt.Sprintf("SKILL:%d", id)
					}
					var pm, es *float64
					if ev := findLatestEvidence(ctx, d, wsID, "SKILL", id, "UTILITY", ck); ev != nil {
						m, s := ev.PosteriorMean, ev.EffectiveSampleSize
						pm, es = &m, &s
					}
					cat := skType
					cards = append(cards, EvolutionAssetManifestCardVO{
						AssetType:           "SKILL",
						AssetID:             id,
						Name:                name,
						Category:            &cat,
						TriggerHint:         nullStrPtr(desc),
						LazyLoadRef:         fmt.Sprintf("skill://%d", id),
						Version:             ver,
						PosteriorMean:       pm,
						EffectiveSampleSize: es,
					})
				}
			}
			_ = rows.Close()
		}
	}
	if (assetType == "" || assetType == "REPO_RELATION") && len(cards) < limit {
		rows, err := d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT id, from_repo_id, to_repo_id, relation_type, description FROM repo_relation
			 WHERE tenant_id = ? AND is_deleted = 0 ORDER BY id DESC LIMIT ?`,
			wsID, limit-len(cards),
		)
		if err == nil {
			for rows.Next() && len(cards) < limit {
				var id, fromID, toID int64
				var relType string
				var desc sql.NullString
				if rows.Scan(&id, &fromID, &toID, &relType, &desc) == nil {
					cat := relType
					cards = append(cards, EvolutionAssetManifestCardVO{
						AssetType:   "REPO_RELATION",
						AssetID:     id,
						Name:        fmt.Sprintf("%d-%s-%d", fromID, relType, toID),
						Category:    &cat,
						TriggerHint: nullStrPtr(desc),
						LazyLoadRef: fmt.Sprintf("repo-relation://%d", id),
						Version:     0,
					})
				}
			}
			_ = rows.Close()
		}
	}
	var ckPtr *string
	if contextKey != "" {
		ckPtr = &contextKey
	}
	return EvolutionAssetManifestVO{
		ContextKey: ckPtr,
		Limit:      limit,
		Cards:      cards,
	}
}

// --- Proposal SQL Helpers ---

const selectProposalCols = `id, tenant_id, asset_type, asset_id, trigger_type, root_evidence_json, policy_json,
	candidate_patch_json, status, lifecycle_json, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted, version`

func scanEvolutionProposalVO(s rowScanner) (EvolutionProposalVO, error) {
	var vo EvolutionProposalVO
	var assetID, creator, mod sql.NullInt64
	var policy, lifecycle sql.NullString
	var gC, gM string
	err := s.Scan(
		&vo.ID, &vo.TenantID, &vo.AssetType, &assetID, &vo.TriggerType, &vo.RootEvidenceJSON, &policy,
		&vo.CandidatePatchJSON, &vo.Status, &lifecycle, &gC, &gM, &creator, &mod, &vo.IsDeleted, &vo.Version,
	)
	if err != nil {
		return vo, err
	}
	vo.AssetID = nullInt64Ptr(assetID)
	vo.PolicyJSON = nullStrPtr(policy)
	vo.LifecycleJSON = nullStrPtr(lifecycle)
	vo.GmtCreate = formatDBTimeISO(gC)
	vo.GmtModified = formatDBTimeISO(gM)
	vo.CreatorID = nullInt64Ptr(creator)
	vo.ModifierID = nullInt64Ptr(mod)
	if lifecycle.Valid && strings.TrimSpace(lifecycle.String) != "" {
		var lc map[string]any
		if json.Unmarshal([]byte(lifecycle.String), &lc) == nil {
			vo.ValidationJSON = extractStageJSON(lc, "validation")
			vo.ReplayJSON = extractStageJSON(lc, "replay")
			vo.GateJSON = extractStageJSON(lc, "gates")
			vo.ReleaseJSON = extractStageJSON(lc, "release")
			vo.RollbackJSON = extractStageJSON(lc, "rollback")
			vo.TrialJSON = extractStageJSON(lc, "trial")
		}
	}
	return vo, nil
}

func extractStageJSON(lc map[string]any, key string) *string {
	v, ok := lc[key]
	if !ok || v == nil {
		return nil
	}
	if s, ok := v.(string); ok {
		return &s
	}
	s := mustJSONString(v)
	return &s
}

func loadEvolutionProposalVO(ctx context.Context, d *app.Deps, wsID, id int64) (*EvolutionProposalVO, *result.BizError) {
	row := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT `+selectProposalCols+` FROM evolution_proposal WHERE tenant_id = ? AND id = ? AND is_deleted = 0 LIMIT 1`,
		wsID, id,
	)
	vo, err := scanEvolutionProposalVO(row)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrNotFound, http.StatusOK)
	}
	return &vo, nil
}

func listRecentProposals(ctx context.Context, d *app.Deps, wsID int64, limit int) []EvolutionProposalVO {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT `+selectProposalCols+` FROM evolution_proposal WHERE tenant_id = ? AND is_deleted = 0 ORDER BY id DESC LIMIT ?`,
		wsID, limit,
	)
	if err != nil {
		return []EvolutionProposalVO{}
	}
	defer rows.Close()
	out := make([]EvolutionProposalVO, 0)
	for rows.Next() {
		if vo, sErr := scanEvolutionProposalVO(rows); sErr == nil {
			out = append(out, vo)
		}
	}
	return out
}

func updateProposalStatusAndLifecycle(ctx context.Context, d *app.Deps, wsID, id int64, status, lifecycleJSON string, expectedVersion int, userID int64) *result.BizError {
	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE evolution_proposal
		 SET status = ?, lifecycle_json = ?, modifier_id = ?, gmt_modified = ?, version = version + 1
		 WHERE tenant_id = ? AND id = ? AND is_deleted = 0 AND version = ?`,
		status, nullableStr(lifecycleJSON), userID, nowDBTime(), wsID, id, expectedVersion,
	)
	if err != nil {
		return result.FromErrorDef(result.ErrSystemError, http.StatusOK)
	}
	if aff, _ := res.RowsAffected(); aff != 1 {
		return result.FromErrorDef(result.ErrConflict, http.StatusConflict)
	}
	return nil
}

func anyToFloat(v any, def float64) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	default:
		return def
	}
}
