package clispec

import (
	"reflect"
	"testing"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

// AiderTestCliSpec demonstrates zero-intrusion extension by embedding BaseCliSpec and overriding BuildExtraConnectFlags.
type AiderTestCliSpec struct {
	BaseCliSpec
}

func (a AiderTestCliSpec) BuildExtraConnectFlags(self CliSpec, fields ResolvedLaunchFields) []string {
	base := a.BaseCliSpec.BuildExtraConnectFlags(self, fields)
	return append(base, "--name", "aider-overridden-worker")
}

func TestBaseCliSpecEmbeddingAndMethodOverride(t *testing.T) {
	reg := NewRegistry()

	// 1. Verify all 8 built-in CLI specs resolve by canonical kind, legacy alias, and provider
	cases := []struct {
		inputKind    string
		wantKind     string
		wantProvider string
		wantReqModel bool
	}{
		{"QODER_CLI", KindQoderCLI, ProviderQoder, true},
		{"qoder", KindQoderCLI, ProviderQoder, true},
		{"QODER_CN", KindQoderCNCLI, ProviderQoderCN, true},
		{"CLAUDE_CODE", KindClaudeCode, ProviderClaude, false},
		{"CLAUDE_CLI", KindClaudeCode, ProviderClaude, false},
		{"CODEX_CLI", KindCodexCLI, ProviderCodex, false},
		{"CODEX", KindCodexCLI, ProviderCodex, false},
		{"CURSOR_CLI", KindCursorCLI, ProviderCursor, false},
		{"GEMINI_CLI", KindGeminiCLI, ProviderGemini, false},
		{"OPENCODE_CLI", KindOpenCodeCLI, ProviderOpenCode, false},
		{"CUSTOM_CLI", KindCustomCLI, ProviderCustom, false},
	}

	for _, tc := range cases {
		sp, ok := reg.LookupByKind(tc.inputKind)
		if !ok {
			t.Fatalf("expected LookupByKind(%q) to succeed", tc.inputKind)
		}
		if sp.ClientKind() != tc.wantKind || sp.Provider() != tc.wantProvider || sp.RequiresModelConfig() != tc.wantReqModel {
			t.Fatalf("spec mismatch for %q: got kind=%s provider=%s reqModel=%v", tc.inputKind, sp.ClientKind(), sp.Provider(), sp.RequiresModelConfig())
		}
	}

	// 2. Qoder override requires model/reasoningEffort/contextWindow + emits --token-aware-enable
	qoder, _ := reg.LookupByKind(KindQoderCLI)
	qFields, bizErr := qoder.ResolveLaunchFields(qoder, qoder.FallbackModels(), nil, nil, nil, nil, false)
	if bizErr != nil {
		t.Fatalf("Qoder ResolveLaunchFields failed: %v", bizErr)
	}
	if qFields.Model == nil || *qFields.Model != "qmodel_latest" || qFields.ReasoningEffort == nil || qFields.ContextWindow == nil {
		t.Fatalf("expected Qoder defaults to populate model/reasoning/context, got %+v", qFields)
	}
	qFlags := qoder.BuildExtraConnectFlags(qoder, qFields)
	wantQFlags := []string{"--model", "qmodel_latest", "--reasoning-effort", "medium", "--context-window", "260000", "--token-aware-enable"}
	if !reflect.DeepEqual(qFlags, wantQFlags) {
		t.Fatalf("Qoder extra flags mismatch: got %v, want %v", qFlags, wantQFlags)
	}

	// 3. Non-Qoder inherited BaseCliSpec allows minimal config (no model required) AND optional model override without --token-aware-enable
	claude, _ := reg.LookupByKind(KindClaudeCode)
	cMinimal, bizErr := claude.ResolveLaunchFields(claude, claude.FallbackModels(), nil, nil, nil, nil, false)
	if bizErr != nil {
		t.Fatalf("Claude minimal ResolveLaunchFields failed: %v", bizErr)
	}
	if _, vErr := claude.ValidateCompleteFields(claude, cMinimal, claude.FallbackModels()); vErr != nil {
		t.Fatalf("Claude minimal config must pass ValidateCompleteFields: %v", vErr)
	}
	if flags := claude.BuildExtraConnectFlags(claude, cMinimal); len(flags) != 0 {
		t.Fatalf("Claude minimal config should emit 0 extra flags, got %v", flags)
	}

	customModel := "claude-opus-4-5"
	cWithModel, bizErr := claude.ResolveLaunchFields(claude, claude.FallbackModels(), nil, &customModel, nil, nil, true)
	if bizErr != nil {
		t.Fatalf("Claude explicit model ResolveLaunchFields failed: %v", bizErr)
	}
	if flags := claude.BuildExtraConnectFlags(claude, cWithModel); !reflect.DeepEqual(flags, []string{"--model", "claude-opus-4-5"}) {
		t.Fatalf("Claude explicit model flags mismatch: got %v", flags)
	}

	// 4. Custom subclass embedding BaseCliSpec + method override + JSON external registration without touching existing adapters
	reg.Register(AiderTestCliSpec{
		BaseCliSpec: BaseCliSpec{
			KindVal:          "AIDER_CLI",
			ProviderVal:      "aider",
			DisplayNameVal:   "Aider CLI",
			CreatableVal:     true,
			SupportsModelVal: true,
		},
	})
	aider, ok := reg.LookupByKind("AIDER_CLI")
	if !ok {
		t.Fatalf("expected AIDER_CLI registered")
	}
	aFlags := aider.BuildExtraConnectFlags(aider, cMinimal)
	if !reflect.DeepEqual(aFlags, []string{"--name", "aider-overridden-worker"}) {
		t.Fatalf("expected overridden BuildExtraConnectFlags on AiderTestCliSpec, got %v", aFlags)
	}

	if err := reg.RegisterFromJSON(`[{"clientKind":"GOOSE_CLI","aliases":["GOOSE"],"provider":"goose","displayName":"Block Goose CLI","defaultModel":"gpt-5"}]`); err != nil {
		t.Fatalf("RegisterFromJSON failed: %v", err)
	}
	if _, _, bErr := RequireCreatableKind("UNKNOWN_CLI", result.ErrExecutorClientKindInvalid); bErr == nil {
		t.Fatalf("expected unknown CLI kind to be rejected")
	}
	if goose, ok := reg.LookupByKind("GOOSE"); !ok || goose.ClientKind() != "GOOSE_CLI" {
		t.Fatalf("expected JSON-registered GOOSE_CLI via alias GOOSE")
	}
}
