package clispec

import (
	"encoding/json"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const (
	KindQoderCLI    = "QODER_CLI"
	KindQoderCNCLI  = "QODER_CN_CLI"
	KindClaudeCode  = "CLAUDE_CODE"
	KindCodexCLI    = "CODEX_CLI"
	KindCursorCLI   = "CURSOR_CLI"
	KindGeminiCLI   = "GEMINI_CLI"
	KindOpenCodeCLI = "OPENCODE_CLI"
	KindCustomCLI   = "CUSTOM_CLI"

	ProviderQoder    = "qoder"
	ProviderQoderCN  = "qodercn"
	ProviderClaude   = "claude"
	ProviderCodex    = "codex"
	ProviderCursor   = "cursor"
	ProviderGemini   = "gemini"
	ProviderOpenCode = "opencode"
	ProviderCustom   = "custom"

	MemoryModePlatform      = "platform"
	MemoryModeProviderLocal = "provider-local"
	MemoryModeNone          = "none"

	DefaultContextWindow   = "260000"
	DefaultReasoningEffort = "medium"
)

var (
	AllowedMemoryModes      = []string{MemoryModePlatform, MemoryModeProviderLocal, MemoryModeNone}
	AllowedContextWindows   = []string{"1000000", "400000", "260000"}
	AllowedReasoningEfforts = []string{"max", "xhigh", "high", "medium", "low", "none"}
	customModelIDRe         = regexp.MustCompile(`^[A-Za-z0-9_.:/+-]{1,200}$`)
)

type ModelOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ResolvedLaunchFields struct {
	MemoryMode      *string
	Model           *string
	ReasoningEffort *string
	ContextWindow   *string
}

// CliSpec defines the contract for an agent CLI runtime integrated with AutoWonder.
// Concrete CLI adapters embed BaseCliSpec and override only the hooks where their CLI differs
// (Template Method / Go struct-embedding inheritance pattern), preventing invasive edits to existing CLIs.
type CliSpec interface {
	ClientKind() string
	Aliases() []string
	Provider() string
	DisplayName() string
	Description() string
	Creatable() bool

	SupportsLiveModelCatalog() bool
	RequiresModelConfig() bool
	StrictCatalogValidation() bool
	SupportsModelFlag() bool
	SupportsReasoningEffort() bool
	SupportsContextWindow() bool
	SupportsTokenAwareFlag() bool

	DefaultModel() string
	FallbackModels() []ModelOption

	// Lifecycle hooks (defaulted on BaseCliSpec, overridable by concrete specs):
	ResolveLaunchFields(self CliSpec, availableModels []ModelOption, memReq, modelReq, reasonReq, ctxWinReq *string, requireKnownModel bool) (ResolvedLaunchFields, *result.BizError)
	ValidateCompleteFields(self CliSpec, fields ResolvedLaunchFields, availableModels []ModelOption) (ResolvedLaunchFields, *result.BizError)
	BuildExtraConnectFlags(self CliSpec, fields ResolvedLaunchFields) []string
	RequiredEditableConnectFlags(self CliSpec) []string
	ExposeConfigFieldsInVO(self CliSpec, fields ResolvedLaunchFields) ResolvedLaunchFields
}

// BaseCliSpec provides the non-invasive base implementation shared by standard CLI agents
// (such as Claude Code, Codex CLI, Cursor CLI, Gemini CLI, OpenCode CLI, and Custom CLIs).
// By default:
//   - `memoryMode` is required and validated against `AllowedMemoryModes`.
//   - `model`, `reasoningEffort`, and `contextWindow` are optional (unless a subclass overrides `RequiresModelConfig() = true`).
//   - `--token-aware-enable` is NOT appended (unless a subclass overrides `SupportsTokenAwareFlag() = true`).
type BaseCliSpec struct {
	KindVal                 string
	AliasList               []string
	ProviderVal             string
	DisplayNameVal          string
	DescriptionVal          string
	CreatableVal            bool
	LiveCatalogVal          bool
	RequiresModelVal        bool
	StrictCatalogVal        bool
	SupportsModelVal        bool
	SupportsReasoningVal    bool
	SupportsContextWinVal   bool
	SupportsTokenAwareVal   bool
	DefaultModelVal         string
	FallbackModelList       []ModelOption
}

func (b BaseCliSpec) ClientKind() string             { return b.KindVal }
func (b BaseCliSpec) Aliases() []string              { return b.AliasList }
func (b BaseCliSpec) Provider() string               { return b.ProviderVal }
func (b BaseCliSpec) DisplayName() string            { return b.DisplayNameVal }
func (b BaseCliSpec) Description() string            { return b.DescriptionVal }
func (b BaseCliSpec) Creatable() bool                { return b.CreatableVal }
func (b BaseCliSpec) SupportsLiveModelCatalog() bool { return b.LiveCatalogVal }
func (b BaseCliSpec) RequiresModelConfig() bool      { return b.RequiresModelVal }
func (b BaseCliSpec) StrictCatalogValidation() bool  { return b.StrictCatalogVal }
func (b BaseCliSpec) SupportsModelFlag() bool        { return b.SupportsModelVal }
func (b BaseCliSpec) SupportsReasoningEffort() bool  { return b.SupportsReasoningVal }
func (b BaseCliSpec) SupportsContextWindow() bool    { return b.SupportsContextWinVal }
func (b BaseCliSpec) SupportsTokenAwareFlag() bool   { return b.SupportsTokenAwareVal }
func (b BaseCliSpec) DefaultModel() string           { return b.DefaultModelVal }

func (b BaseCliSpec) FallbackModels() []ModelOption {
	out := make([]ModelOption, len(b.FallbackModelList))
	copy(out, b.FallbackModelList)
	return out
}

func (b BaseCliSpec) ResolveLaunchFields(self CliSpec, availableModels []ModelOption, memReq, modelReq, reasonReq, ctxWinReq *string, _ bool) (ResolvedLaunchFields, *result.BizError) {
	var out ResolvedLaunchFields
	mem := MemoryModePlatform
	if memReq != nil && strings.TrimSpace(*memReq) != "" {
		mem = strings.TrimSpace(*memReq)
		if !containsStr(AllowedMemoryModes, mem) {
			return out, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
	}
	out.MemoryMode = &mem

	if self.SupportsModelFlag() && modelReq != nil && strings.TrimSpace(*modelReq) != "" {
		m := strings.TrimSpace(*modelReq)
		if !customModelIDRe.MatchString(m) {
			return out, result.FromErrorDef(result.ErrExecutorLaunchConfigModelInvalid, http.StatusOK)
		}
		if self.StrictCatalogValidation() && len(availableModels) > 0 && !containsModelID(availableModels, m) {
			return out, result.FromErrorDef(result.ErrExecutorLaunchConfigModelInvalid, http.StatusOK)
		}
		out.Model = &m
	}

	if self.SupportsReasoningEffort() && reasonReq != nil && strings.TrimSpace(*reasonReq) != "" {
		eff := strings.TrimSpace(*reasonReq)
		if !containsStr(AllowedReasoningEfforts, eff) {
			return out, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
		out.ReasoningEffort = &eff
	}

	if self.SupportsContextWindow() && ctxWinReq != nil && strings.TrimSpace(*ctxWinReq) != "" {
		cw := strings.TrimSpace(*ctxWinReq)
		if !containsStr(AllowedContextWindows, cw) {
			return out, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
		out.ContextWindow = &cw
	}
	return out, nil
}

func (b BaseCliSpec) ValidateCompleteFields(self CliSpec, fields ResolvedLaunchFields, availableModels []ModelOption) (ResolvedLaunchFields, *result.BizError) {
	if fields.MemoryMode == nil || strings.TrimSpace(*fields.MemoryMode) == "" {
		return ResolvedLaunchFields{}, result.FromErrorDef(result.ErrExecutorLaunchConfigIncomplete, http.StatusOK)
	}
	if !self.SupportsModelFlag() {
		fields.Model = nil
	} else if fields.Model != nil && strings.TrimSpace(*fields.Model) != "" {
		m := strings.TrimSpace(*fields.Model)
		if !customModelIDRe.MatchString(m) {
			return ResolvedLaunchFields{}, result.FromErrorDef(result.ErrExecutorLaunchConfigModelInvalid, http.StatusOK)
		}
		if self.StrictCatalogValidation() && len(availableModels) > 0 && !containsModelID(availableModels, m) {
			return ResolvedLaunchFields{}, result.FromErrorDef(result.ErrExecutorLaunchConfigModelInvalid, http.StatusOK)
		}
	}
	if !self.SupportsReasoningEffort() {
		fields.ReasoningEffort = nil
	}
	if !self.SupportsContextWindow() {
		fields.ContextWindow = nil
	}
	return fields, nil
}

func (b BaseCliSpec) BuildExtraConnectFlags(self CliSpec, fields ResolvedLaunchFields) []string {
	var flags []string
	if self.SupportsModelFlag() && fields.Model != nil && strings.TrimSpace(*fields.Model) != "" {
		flags = append(flags, "--model", strings.TrimSpace(*fields.Model))
	}
	if self.SupportsReasoningEffort() && fields.ReasoningEffort != nil && strings.TrimSpace(*fields.ReasoningEffort) != "" {
		flags = append(flags, "--reasoning-effort", strings.TrimSpace(*fields.ReasoningEffort))
	}
	if self.SupportsContextWindow() && fields.ContextWindow != nil && strings.TrimSpace(*fields.ContextWindow) != "" {
		flags = append(flags, "--context-window", strings.TrimSpace(*fields.ContextWindow))
	}
	if self.SupportsTokenAwareFlag() {
		flags = append(flags, "--token-aware-enable")
	}
	return flags
}

func (b BaseCliSpec) RequiredEditableConnectFlags(_ CliSpec) []string {
	return []string{"memory-mode", "max-tasks"}
}

func (b BaseCliSpec) ExposeConfigFieldsInVO(self CliSpec, fields ResolvedLaunchFields) ResolvedLaunchFields {
	out := ResolvedLaunchFields{MemoryMode: fields.MemoryMode}
	if self.SupportsModelFlag() {
		out.Model = fields.Model
	}
	if self.SupportsReasoningEffort() {
		out.ReasoningEffort = fields.ReasoningEffort
	}
	if self.SupportsContextWindow() {
		out.ContextWindow = fields.ContextWindow
	}
	return out
}

// ============================================================================
// Concrete Subclasses via Struct Embedding & Selective Method Overriding
// ============================================================================

var qoderFallbackModels = []ModelOption{
	{ID: "auto", Name: "Auto (default)"},
	{ID: "ultimate", Name: "Ultimate"},
	{ID: "performance", Name: "Performance"},
	{ID: "efficient", Name: "Efficient"},
	{ID: "lite", Name: "Lite"},
	{ID: "qmodel_38max", Name: "Qwen3.8-Max"},
	{ID: "qfmodel", Name: "Qwen3.8-Flash"},
	{ID: "qmodel_latest", Name: "Qwen3.7-Max"},
	{ID: "qmodel", Name: "Qwen3.7-Plus"},
	{ID: "kmodel_latest", Name: "Kimi-K3"},
	{ID: "kmodel", Name: "Kimi-K2.7-Code"},
	{ID: "gmodel", Name: "GLM-5.3"},
	{ID: "gfmodel", Name: "GLM-5.3-Flash"},
	{ID: "dmodel", Name: "DeepSeek-V4-Pro"},
	{ID: "dfmodel", Name: "DeepSeek-V4-Flash"},
	{ID: "mmodel", Name: "MiniMax-M3"},
}

// QoderFamilyCliSpec embeds BaseCliSpec and overrides launch validation & flag generation
// to preserve 100% of upstream Qoder CLI's mandatory catalog model, reasoningEffort, contextWindow,
// and `--token-aware-enable` contract without polluting non-Qoder CLIs.
type QoderFamilyCliSpec struct {
	BaseCliSpec
}

func NewQoderCliSpec() QoderFamilyCliSpec {
	return QoderFamilyCliSpec{
		BaseCliSpec: BaseCliSpec{
			KindVal:               KindQoderCLI,
			AliasList:             []string{"QODER"},
			ProviderVal:           ProviderQoder,
			DisplayNameVal:        "Qoder CLI",
			DescriptionVal:        "国际版 Qoder CLI 执行器",
			CreatableVal:          true,
			LiveCatalogVal:        true,
			RequiresModelVal:      true,
			StrictCatalogVal:      true,
			SupportsModelVal:      true,
			SupportsReasoningVal:  true,
			SupportsContextWinVal: true,
			SupportsTokenAwareVal: true,
			DefaultModelVal:       "qmodel_latest",
			FallbackModelList:     qoderFallbackModels,
		},
	}
}

func NewQoderCNCliSpec() QoderFamilyCliSpec {
	return QoderFamilyCliSpec{
		BaseCliSpec: BaseCliSpec{
			KindVal:               KindQoderCNCLI,
			AliasList:             []string{"QODER_CN"},
			ProviderVal:           ProviderQoderCN,
			DisplayNameVal:        "Qoder CLI CN",
			DescriptionVal:        "国内版 Qoder CLI 执行器",
			CreatableVal:          true,
			LiveCatalogVal:        true,
			RequiresModelVal:      true,
			StrictCatalogVal:      true,
			SupportsModelVal:      true,
			SupportsReasoningVal:  true,
			SupportsContextWinVal: true,
			SupportsTokenAwareVal: true,
			DefaultModelVal:       "qmodel_latest",
			FallbackModelList:     qoderFallbackModels,
		},
	}
}

// Override: Qoder requires choosing a catalog-backed model, default reasoningEffort (`high` for `ultimate`, else `medium`), and contextWindow (`260000`).
func (q QoderFamilyCliSpec) ResolveLaunchFields(_ CliSpec, availableModels []ModelOption, memReq, modelReq, reasonReq, ctxWinReq *string, requireKnownModel bool) (ResolvedLaunchFields, *result.BizError) {
	var out ResolvedLaunchFields
	mem := MemoryModePlatform
	if memReq != nil && strings.TrimSpace(*memReq) != "" {
		mem = strings.TrimSpace(*memReq)
		if !containsStr(AllowedMemoryModes, mem) {
			return out, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
	}
	out.MemoryMode = &mem

	if len(availableModels) == 0 {
		availableModels = q.FallbackModels()
	}
	reqModel := ""
	if modelReq != nil {
		reqModel = strings.TrimSpace(*modelReq)
	}
	var chosenModel string
	if reqModel != "" && containsModelID(availableModels, reqModel) {
		chosenModel = reqModel
	} else if requireKnownModel || reqModel != "" {
		return out, result.FromErrorDef(result.ErrExecutorLaunchConfigModelInvalid, http.StatusOK)
	} else if containsModelID(availableModels, q.DefaultModelVal) {
		chosenModel = q.DefaultModelVal
	} else if containsModelID(availableModels, "auto") {
		chosenModel = "auto"
	} else if len(availableModels) > 0 {
		chosenModel = availableModels[0].ID
	} else {
		chosenModel = q.DefaultModelVal
	}
	out.Model = &chosenModel

	effort := DefaultReasoningEffort
	if chosenModel == "ultimate" {
		effort = "high"
	}
	if reasonReq != nil && strings.TrimSpace(*reasonReq) != "" {
		effort = strings.TrimSpace(*reasonReq)
		if !containsStr(AllowedReasoningEfforts, effort) {
			return out, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
	}
	out.ReasoningEffort = &effort

	cw := DefaultContextWindow
	if ctxWinReq != nil && strings.TrimSpace(*ctxWinReq) != "" {
		cw = strings.TrimSpace(*ctxWinReq)
		if !containsStr(AllowedContextWindows, cw) {
			return out, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
	}
	out.ContextWindow = &cw
	return out, nil
}

// Override: Qoder requires model, reasoningEffort, and contextWindow all non-empty and catalog-valid before generating a launch command.
func (q QoderFamilyCliSpec) ValidateCompleteFields(_ CliSpec, fields ResolvedLaunchFields, availableModels []ModelOption) (ResolvedLaunchFields, *result.BizError) {
	if fields.MemoryMode == nil || strings.TrimSpace(*fields.MemoryMode) == "" ||
		fields.Model == nil || strings.TrimSpace(*fields.Model) == "" ||
		fields.ReasoningEffort == nil || strings.TrimSpace(*fields.ReasoningEffort) == "" ||
		fields.ContextWindow == nil || strings.TrimSpace(*fields.ContextWindow) == "" {
		return ResolvedLaunchFields{}, result.FromErrorDef(result.ErrExecutorLaunchConfigIncomplete, http.StatusOK)
	}
	if len(availableModels) == 0 {
		availableModels = q.FallbackModels()
	}
	if !containsModelID(availableModels, strings.TrimSpace(*fields.Model)) {
		return ResolvedLaunchFields{}, result.FromErrorDef(result.ErrExecutorLaunchConfigModelInvalid, http.StatusOK)
	}
	return fields, nil
}

// Override: Qoder editable connect commands must retain model, reasoning-effort, and context-window flags.
func (q QoderFamilyCliSpec) RequiredEditableConnectFlags(_ CliSpec) []string {
	return []string{"memory-mode", "max-tasks", "model", "reasoning-effort", "context-window"}
}

// ClaudeCodeCliSpec embeds BaseCliSpec for Anthropic Claude Code CLI (`claude`).
type ClaudeCodeCliSpec struct {
	BaseCliSpec
}

func NewClaudeCodeCliSpec() ClaudeCodeCliSpec {
	return ClaudeCodeCliSpec{
		BaseCliSpec: BaseCliSpec{
			KindVal:          KindClaudeCode,
			AliasList:        []string{"CLAUDE_CLI", "CLAUDE"},
			ProviderVal:      ProviderClaude,
			DisplayNameVal:   "Claude Code",
			DescriptionVal:   "Anthropic Claude Code CLI 执行器",
			CreatableVal:     true,
			SupportsModelVal: true,
			DefaultModelVal:  "claude-sonnet-4-5",
			FallbackModelList: []ModelOption{
				{ID: "claude-sonnet-4-5", Name: "Claude Sonnet 4.5"},
				{ID: "claude-opus-4-5", Name: "Claude Opus 4.5"},
				{ID: "claude-haiku-4-5", Name: "Claude Haiku 4.5"},
			},
		},
	}
}

// CodexCliSpec embeds BaseCliSpec for OpenAI Codex CLI (`codex`) and enables optional `--model` & `--reasoning-effort`.
type CodexCliSpec struct {
	BaseCliSpec
}

func NewCodexCliSpec() CodexCliSpec {
	return CodexCliSpec{
		BaseCliSpec: BaseCliSpec{
			KindVal:              KindCodexCLI,
			AliasList:            []string{"CODEX"},
			ProviderVal:          ProviderCodex,
			DisplayNameVal:       "Codex CLI",
			DescriptionVal:       "OpenAI Codex CLI 执行器",
			CreatableVal:         true,
			SupportsModelVal:     true,
			SupportsReasoningVal: true,
			DefaultModelVal:      "gpt-5-codex",
			FallbackModelList: []ModelOption{
				{ID: "gpt-5-codex", Name: "GPT-5 Codex"},
				{ID: "gpt-5", Name: "GPT-5"},
				{ID: "o3", Name: "OpenAI o3"},
				{ID: "o4-mini", Name: "OpenAI o4-mini"},
			},
		},
	}
}

// CursorCliSpec embeds BaseCliSpec for Cursor Agent CLI (`cursor-agent` / `agent`).
type CursorCliSpec struct {
	BaseCliSpec
}

func NewCursorCliSpec() CursorCliSpec {
	return CursorCliSpec{
		BaseCliSpec: BaseCliSpec{
			KindVal:          KindCursorCLI,
			AliasList:        []string{"CURSOR"},
			ProviderVal:      ProviderCursor,
			DisplayNameVal:   "Cursor CLI",
			DescriptionVal:   "Cursor Agent CLI 执行器",
			CreatableVal:     true,
			SupportsModelVal: true,
			DefaultModelVal:  "auto",
			FallbackModelList: []ModelOption{
				{ID: "auto", Name: "Cursor Auto"},
				{ID: "claude-4.5-sonnet", Name: "Claude 4.5 Sonnet (Cursor)"},
				{ID: "gpt-5", Name: "GPT-5 (Cursor)"},
			},
		},
	}
}

// GeminiCliSpec embeds BaseCliSpec for Google Gemini CLI (`gemini`).
type GeminiCliSpec struct {
	BaseCliSpec
}

func NewGeminiCliSpec() GeminiCliSpec {
	return GeminiCliSpec{
		BaseCliSpec: BaseCliSpec{
			KindVal:          KindGeminiCLI,
			AliasList:        []string{"GEMINI"},
			ProviderVal:      ProviderGemini,
			DisplayNameVal:   "Gemini CLI",
			DescriptionVal:   "Google Gemini CLI 执行器",
			CreatableVal:     true,
			SupportsModelVal: true,
			DefaultModelVal:  "gemini-2.5-pro",
			FallbackModelList: []ModelOption{
				{ID: "gemini-2.5-pro", Name: "Gemini 2.5 Pro"},
				{ID: "gemini-2.5-flash", Name: "Gemini 2.5 Flash"},
			},
		},
	}
}

// OpenCodeCliSpec embeds BaseCliSpec for OpenCode CLI (`opencode`).
type OpenCodeCliSpec struct {
	BaseCliSpec
}

func NewOpenCodeCliSpec() OpenCodeCliSpec {
	return OpenCodeCliSpec{
		BaseCliSpec: BaseCliSpec{
			KindVal:          KindOpenCodeCLI,
			AliasList:        []string{"OPENCODE"},
			ProviderVal:      ProviderOpenCode,
			DisplayNameVal:   "OpenCode CLI",
			DescriptionVal:   "OpenCode 开源多模型 CLI 执行器",
			CreatableVal:     true,
			SupportsModelVal: true,
			DefaultModelVal:  "anthropic/claude-sonnet-4-5",
			FallbackModelList: []ModelOption{
				{ID: "anthropic/claude-sonnet-4-5", Name: "Claude Sonnet 4.5 (OpenCode)"},
				{ID: "openai/gpt-5", Name: "GPT-5 (OpenCode)"},
			},
		},
	}
}

// CustomCliSpec embeds BaseCliSpec for arbitrary user-defined CLI tools driven via environment templates.
type CustomCliSpec struct {
	BaseCliSpec
}

func NewCustomCliSpec() CustomCliSpec {
	return CustomCliSpec{
		BaseCliSpec: BaseCliSpec{
			KindVal:               KindCustomCLI,
			AliasList:             []string{"CUSTOM"},
			ProviderVal:           ProviderCustom,
			DisplayNameVal:        "Custom CLI",
			DescriptionVal:        "基于环境变量模板接入的自定义 Agent CLI 执行器",
			CreatableVal:          true,
			SupportsModelVal:      true,
			SupportsReasoningVal:  true,
			SupportsContextWinVal: true,
			DefaultModelVal:       "default",
			FallbackModelList: []ModelOption{
				{ID: "default", Name: "Custom CLI Default"},
			},
		},
	}
}

// ============================================================================
// Thread-Safe Extensible CLI Registry
// ============================================================================

type ExternalCliSpecConfig struct {
	ClientKind            string        `json:"clientKind"`
	Aliases               []string      `json:"aliases,omitempty"`
	Provider              string        `json:"provider"`
	DisplayName           string        `json:"displayName"`
	Description           string        `json:"description,omitempty"`
	Creatable             *bool         `json:"creatable,omitempty"`
	SupportsModel         *bool         `json:"supportsModel,omitempty"`
	SupportsReasoning     *bool         `json:"supportsReasoningEffort,omitempty"`
	SupportsContextWindow *bool         `json:"supportsContextWindow,omitempty"`
	DefaultModel          string        `json:"defaultModel,omitempty"`
	Models                []ModelOption `json:"models,omitempty"`
}

type Registry struct {
	mu         sync.RWMutex
	orderedIDs []string
	byKind     map[string]CliSpec
	byAlias    map[string]CliSpec
	byProvider map[string]CliSpec
}

func NewRegistry() *Registry {
	r := &Registry{
		byKind:     make(map[string]CliSpec),
		byAlias:    make(map[string]CliSpec),
		byProvider: make(map[string]CliSpec),
	}
	for _, builtin := range []CliSpec{
		NewQoderCliSpec(),
		NewQoderCNCliSpec(),
		NewClaudeCodeCliSpec(),
		NewCodexCliSpec(),
		NewCursorCliSpec(),
		NewGeminiCliSpec(),
		NewOpenCodeCliSpec(),
		NewCustomCliSpec(),
	} {
		r.Register(builtin)
	}
	return r
}

var defaultRegistry = NewRegistry()

func DefaultRegistry() *Registry { return defaultRegistry }

func Register(spec CliSpec) { defaultRegistry.Register(spec) }

// Register adds or overrides a CliSpec in the registry without modifying any existing adapter code.
func (r *Registry) Register(spec CliSpec) {
	if spec == nil {
		return
	}
	kind := strings.ToUpper(strings.TrimSpace(spec.ClientKind()))
	prov := strings.ToLower(strings.TrimSpace(spec.Provider()))
	if kind == "" || prov == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.byKind[kind]; !exists {
		r.orderedIDs = append(r.orderedIDs, kind)
	}
	r.byKind[kind] = spec
	r.byAlias[kind] = spec
	for _, al := range spec.Aliases() {
		alKey := strings.ToUpper(strings.TrimSpace(al))
		if alKey != "" {
			r.byAlias[alKey] = spec
		}
	}
	// First canonical spec for a provider wins unless overridden by matching canonical kind
	if existing, ok := r.byProvider[prov]; !ok || existing.ClientKind() == kind {
		r.byProvider[prov] = spec
	}
}

// RegisterFromJSON allows operators to declare additional CLI specs via JSON (`AUTOWONDER_EXTRA_CLI_SPECS_JSON`).
func (r *Registry) RegisterFromJSON(rawJSON string) error {
	trimmed := strings.TrimSpace(rawJSON)
	if trimmed == "" {
		return nil
	}
	var items []ExternalCliSpecConfig
	if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
		return err
	}
	for _, it := range items {
		creatable := true
		if it.Creatable != nil {
			creatable = *it.Creatable
		}
		supModel := true
		if it.SupportsModel != nil {
			supModel = *it.SupportsModel
		}
		supReason := it.SupportsReasoning != nil && *it.SupportsReasoning
		supCW := it.SupportsContextWindow != nil && *it.SupportsContextWindow
		r.Register(BaseCliSpec{
			KindVal:               strings.ToUpper(strings.TrimSpace(it.ClientKind)),
			AliasList:             it.Aliases,
			ProviderVal:           strings.ToLower(strings.TrimSpace(it.Provider)),
			DisplayNameVal:        strings.TrimSpace(it.DisplayName),
			DescriptionVal:        strings.TrimSpace(it.Description),
			CreatableVal:          creatable,
			SupportsModelVal:      supModel,
			SupportsReasoningVal:  supReason,
			SupportsContextWinVal: supCW,
			DefaultModelVal:       strings.TrimSpace(it.DefaultModel),
			FallbackModelList:     it.Models,
		})
	}
	return nil
}

func (r *Registry) LookupByKind(rawKind string) (CliSpec, bool) {
	key := strings.ToUpper(strings.TrimSpace(rawKind))
	if key == "" {
		return nil, false
	}
	r.mu.RLock()
	spec, ok := r.byAlias[key]
	r.mu.RUnlock()
	return spec, ok
}

func (r *Registry) LookupByProvider(rawProvider string) (CliSpec, bool) {
	key := strings.ToLower(strings.TrimSpace(rawProvider))
	if key == "" {
		return nil, false
	}
	r.mu.RLock()
	spec, ok := r.byProvider[key]
	r.mu.RUnlock()
	return spec, ok
}

func (r *Registry) AllSpecs() []CliSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]CliSpec, 0, len(r.orderedIDs))
	for _, k := range r.orderedIDs {
		if sp, ok := r.byKind[k]; ok {
			out = append(out, sp)
		}
	}
	return out
}

func (r *Registry) CreatableSpecs() []CliSpec {
	all := r.AllSpecs()
	out := make([]CliSpec, 0, len(all))
	for _, sp := range all {
		if sp.Creatable() {
			out = append(out, sp)
		}
	}
	return out
}

func (r *Registry) AcceptedKindTokens() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.byAlias))
	for k, sp := range r.byAlias {
		if sp.Creatable() {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func LookupByKind(rawKind string) (CliSpec, bool)         { return defaultRegistry.LookupByKind(rawKind) }
func LookupByProvider(rawProvider string) (CliSpec, bool) { return defaultRegistry.LookupByProvider(rawProvider) }
func AllSpecs() []CliSpec                                 { return defaultRegistry.AllSpecs() }
func CreatableSpecs() []CliSpec                           { return defaultRegistry.CreatableSpecs() }
func AcceptedKindTokens() []string                        { return defaultRegistry.AcceptedKindTokens() }

func IsQoderKind(rawKind string) bool {
	sp, ok := LookupByKind(rawKind)
	return ok && (sp.Provider() == ProviderQoder || sp.Provider() == ProviderQoderCN)
}

func ResolveProvider(rawKind string) string {
	if sp, ok := LookupByKind(rawKind); ok {
		return sp.Provider()
	}
	return ProviderClaude
}

func RequireCreatableKind(rawKind string, errDef result.ErrorDef) (string, CliSpec, *result.BizError) {
	sp, ok := LookupByKind(rawKind)
	if !ok || !sp.Creatable() {
		return "", nil, result.FromErrorDef(errDef, http.StatusOK)
	}
	return sp.ClientKind(), sp, nil
}

func containsStr(slice []string, target string) bool {
	for _, s := range slice {
		if s == target {
			return true
		}
	}
	return false
}

func containsModelID(models []ModelOption, target string) bool {
	for _, m := range models {
		if m.ID == target {
			return true
		}
	}
	return false
}
