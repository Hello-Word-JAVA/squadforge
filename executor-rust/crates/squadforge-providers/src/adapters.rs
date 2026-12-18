use crate::{
    locate_executable_on_path, render_step_prompt, ProviderError, ProviderKind, ProviderRunContext,
};
use squadforge_protocol::{RuntimeEvent, SdlcStepSpec};
use std::collections::{BTreeMap, HashMap};
use std::fmt;
use std::path::PathBuf;
use std::sync::{Arc, OnceLock, RwLock};

fn lookup_host_only_env(primary: &str, legacy: Option<&str>) -> Option<String> {
    std::env::var(primary)
        .ok()
        .or_else(|| legacy.and_then(|leg| std::env::var(leg).ok()))
        .map(|v| v.trim().to_string())
        .filter(|v| !v.is_empty())
}
/// Concrete adapters overriding `CliAdapter::prepare_step_env` can call `default_prepare_step_env` first
/// (`super.prepare_step_env(...)`) and layer CLI-specific variables on top without duplicating base logic.
/// Standard per-step environment variables injected by the base template runner before spawning any CLI.
pub fn default_prepare_step_env(
    ctx: &ProviderRunContext,
    step: &SdlcStepSpec,
) -> BTreeMap<String, String> {
    let mut env = ctx.env.clone();
    let capsule_dir = ctx.capsule.capsule_root.to_string_lossy().to_string();
    env.insert("SQUADFORGE_DISPATCH_ID".into(), ctx.dispatch_id.to_string());
    env.insert("SQUADFORGE_WORKITEM_ID".into(), ctx.workitem_id.to_string());
    env.insert("SQUADFORGE_CAPSULE_DIR".into(), capsule_dir.clone());
    env.insert("SQUADFORGE_STEP_ID".into(), step.id.clone());
    // Export legacy compatibility aliases so existing capsule Skills/Hooks keep working seamlessly
    env.insert("AUTOWONDER_DISPATCH_ID".into(), ctx.dispatch_id.to_string());
    env.insert("AUTOWONDER_WORKITEM_ID".into(), ctx.workitem_id.to_string());
    env.insert("AUTOWONDER_CAPSULE_DIR".into(), capsule_dir);
    env.insert("AUTOWONDER_STEP_ID".into(), step.id.clone());
    env
}

/// Base adapter trait (Template Method / Default-Method Inheritance pattern) for agent CLI integrations.
///
/// To add a new CLI without invasively touching existing providers or capsule/sandbox orchestration:
/// 1. Implement a dedicated struct for the new CLI.
/// 2. Implement `kind()` and `build_cli_args(...)`.
/// 3. Optionally override `candidate_binaries`, `binary_env_override_key`, `resolve_executable`,
///    `format_step_prompt`, `prepare_step_env`, `parse_output_line`, or `interpret_exit_code`.
pub trait CliAdapter: Send + Sync + fmt::Debug {
    fn kind(&self) -> ProviderKind;

    fn candidate_binaries(&self) -> &[&str] {
        self.kind().candidate_binaries()
    }

    fn binary_env_override_key(&self) -> Option<&'static str> {
        self.kind().binary_env_override_key()
    }

    /// Default executable discovery (STRICTLY from host OS environment / `PATH` — never from server-sent `ctx_env`):
    /// 1) Per-CLI host environment variable (e.g. `SQUADFORGE_CLAUDE_CLI_BIN`, `SQUADFORGE_CUSTOM_CLI_BIN`)
    /// 2) Global host `SQUADFORGE_AGENT_CLI_BIN`
    /// 3) `PATH` lookup across `self.candidate_binaries()`
    fn resolve_executable(
        &self,
        _ctx_env: Option<&BTreeMap<String, String>>,
    ) -> Result<PathBuf, ProviderError> {
        if let Some(env_key) = self.binary_env_override_key() {
            let legacy_key = env_key
                .strip_prefix("SQUADFORGE_")
                .map(|rest| format!("AUTOWONDER_{rest}"));
            if let Some(bin) = lookup_host_only_env(env_key, legacy_key.as_deref()) {
                if let Some(found) = locate_executable_on_path(&[&bin]) {
                    return Ok(found);
                }
                let direct = PathBuf::from(&bin);
                if direct.is_file() {
                    return Ok(direct);
                }
            }
        }

        if let Some(global_bin) =
            lookup_host_only_env("SQUADFORGE_AGENT_CLI_BIN", Some("AUTOWONDER_AGENT_CLI_BIN"))
        {
            if let Some(found) = locate_executable_on_path(&[&global_bin]) {
                return Ok(found);
            }
            let direct = PathBuf::from(&global_bin);
            if direct.is_file() {
                return Ok(direct);
            }
        }

        let candidates = self.candidate_binaries();
        locate_executable_on_path(candidates).ok_or_else(|| ProviderError::CliNotFound {
            provider: self.kind().as_str().to_string(),
            candidates: candidates.join(", "),
        })
    }

    fn format_step_prompt(
        &self,
        ctx: &ProviderRunContext,
        step: &SdlcStepSpec,
        step_order: i32,
    ) -> String {
        render_step_prompt(ctx, step, step_order)
    }

    fn build_cli_args(
        &self,
        ctx: &ProviderRunContext,
        step: &SdlcStepSpec,
        prompt: &str,
    ) -> Vec<String>;

    /// Optional stdin payload when an adapter feeds prompts over stdin (e.g. `codex exec -`)
    /// instead of command-line positional arguments (avoiding Windows 8,191-char `.cmd` argv limits).
    fn build_cli_stdin(
        &self,
        _ctx: &ProviderRunContext,
        _step: &SdlcStepSpec,
        _prompt: &str,
    ) -> Option<Vec<u8>> {
        None
    }

    fn prepare_step_env(
        &self,
        ctx: &ProviderRunContext,
        step: &SdlcStepSpec,
    ) -> BTreeMap<String, String> {
        default_prepare_step_env(ctx, step)
    }

    fn parse_output_line(
        &self,
        step_order: i32,
        step_id: &str,
        step_name: &str,
        line: &str,
    ) -> Option<RuntimeEvent> {
        let trimmed = line.trim();
        if trimmed.is_empty() {
            return None;
        }
        Some(RuntimeEvent::agent_progress(
            step_order,
            step_id.to_string(),
            step_name.to_string(),
            trimmed.to_string(),
        ))
    }

    fn interpret_exit_code(&self, exit_code: Option<i32>) -> bool {
        exit_code == Some(0)
    }
}

// ============================================================================
// Concrete Subclass Adapters (Inheriting CliAdapter defaults + overriding hooks)
// ============================================================================

/// Qoder / QoderCN CLI adapter (`qoder` / `qodercn`) — 100% preserves existing Qoder flags & behavior.
#[derive(Debug, Clone)]
pub struct QoderCliAdapter {
    kind: ProviderKind,
}

impl QoderCliAdapter {
    pub const fn new_global() -> Self {
        Self {
            kind: ProviderKind::Qoder,
        }
    }

    pub const fn new_cn() -> Self {
        Self {
            kind: ProviderKind::QoderCn,
        }
    }
}

impl CliAdapter for QoderCliAdapter {
    fn kind(&self) -> ProviderKind {
        self.kind
    }

    fn build_cli_args(
        &self,
        ctx: &ProviderRunContext,
        _step: &SdlcStepSpec,
        prompt: &str,
    ) -> Vec<String> {
        let mut args = vec!["--print".to_string()];
        if let Some(model) = ctx.model.as_deref().map(str::trim).filter(|s| !s.is_empty()) {
            args.push("--model".to_string());
            args.push(model.to_string());
        }
        if let Some(effort) = ctx
            .reasoning_effort
            .as_deref()
            .map(str::trim)
            .filter(|s| !s.is_empty())
        {
            args.push("--reasoning-effort".to_string());
            args.push(effort.to_string());
        }
        args.push(prompt.to_string());
        args
    }
}

/// Anthropic Claude Code CLI adapter (`claude`) — least-privilege default, explicit opt-in permission mode.
#[derive(Debug, Clone, Default)]
pub struct ClaudeCodeCliAdapter;

impl CliAdapter for ClaudeCodeCliAdapter {
    fn kind(&self) -> ProviderKind {
        ProviderKind::Claude
    }

    fn build_cli_args(
        &self,
        ctx: &ProviderRunContext,
        _step: &SdlcStepSpec,
        prompt: &str,
    ) -> Vec<String> {
        let mut args = vec![
            "-p".to_string(),
            prompt.to_string(),
            "--output-format".to_string(),
            "text".to_string(),
        ];
        if let Some(perm_mode) = lookup_host_only_env(
            "SQUADFORGE_CLAUDE_PERMISSION_MODE",
            Some("AUTOWONDER_CLAUDE_PERMISSION_MODE"),
        ) {
            args.push("--permission-mode".to_string());
            args.push(perm_mode);
        }
        if let Some(model) = ctx.model.as_deref().map(str::trim).filter(|s| !s.is_empty()) {
            args.push("--model".to_string());
            args.push(model.to_string());
        }
        args
    }
}

/// OpenAI Codex CLI adapter (`codex`).
#[derive(Debug, Clone, Default)]
pub struct CodexCliAdapter;

impl CliAdapter for CodexCliAdapter {
    fn kind(&self) -> ProviderKind {
        ProviderKind::Codex
    }

    fn build_cli_args(
        &self,
        ctx: &ProviderRunContext,
        _step: &SdlcStepSpec,
        _prompt: &str,
    ) -> Vec<String> {
        let approval_flag = lookup_host_only_env(
            "SQUADFORGE_CODEX_APPROVAL_FLAG",
            Some("AUTOWONDER_CODEX_APPROVAL_FLAG"),
        )
        .unwrap_or_else(|| "--approve-for-me".to_string());
        let mut args = vec!["exec".to_string(), "--skip-git-repo-check".to_string()];
        if !approval_flag.is_empty() {
            args.push(approval_flag);
        }
        if let Some(model) = ctx.model.as_deref().map(str::trim).filter(|s| !s.is_empty()) {
            args.push("--model".to_string());
            args.push(model.to_string());
        }
        if let Some(effort) = ctx
            .reasoning_effort
            .as_deref()
            .map(str::trim)
            .filter(|s| !s.is_empty())
        {
            args.push("-c".to_string());
            args.push(format!("model_reasoning_effort=\"{effort}\""));
        }
        // Read prompt from stdin (`-`) so large SDLC instructions never hit Windows cmd.exe 8191-char limits.
        args.push("-".to_string());
        args
    }

    fn build_cli_stdin(
        &self,
        _ctx: &ProviderRunContext,
        _step: &SdlcStepSpec,
        prompt: &str,
    ) -> Option<Vec<u8>> {
        Some(prompt.as_bytes().to_vec())
    }
}

/// Cursor Agent CLI adapter (`cursor-agent` / `agent`) — least-privilege default, opt-in `SQUADFORGE_CURSOR_FORCE_APPROVE=true`.
#[derive(Debug, Clone, Default)]
pub struct CursorCliAdapter;

impl CliAdapter for CursorCliAdapter {
    fn kind(&self) -> ProviderKind {
        ProviderKind::Cursor
    }

    fn build_cli_args(
        &self,
        ctx: &ProviderRunContext,
        _step: &SdlcStepSpec,
        prompt: &str,
    ) -> Vec<String> {
        let mut args = vec![
            "-p".to_string(),
            "--output-format".to_string(),
            "text".to_string(),
        ];
        if lookup_host_only_env(
            "SQUADFORGE_CURSOR_FORCE_APPROVE",
            Some("AUTOWONDER_CURSOR_FORCE_APPROVE"),
        )
        .map(|v| v.eq_ignore_ascii_case("true") || v == "1")
        .unwrap_or(false)
        {
            args.push("--force".to_string());
        }
        if let Some(model) = ctx.model.as_deref().map(str::trim).filter(|s| !s.is_empty()) {
            args.push("--model".to_string());
            args.push(model.to_string());
        }
        args.push(prompt.to_string());
        args
    }
}

/// Google Gemini CLI adapter (`gemini`) — least-privilege default, opt-in `SQUADFORGE_GEMINI_APPROVAL_MODE`.
#[derive(Debug, Clone, Default)]
pub struct GeminiCliAdapter;

impl CliAdapter for GeminiCliAdapter {
    fn kind(&self) -> ProviderKind {
        ProviderKind::Gemini
    }

    fn build_cli_args(
        &self,
        ctx: &ProviderRunContext,
        _step: &SdlcStepSpec,
        prompt: &str,
    ) -> Vec<String> {
        let mut args = vec!["-p".to_string(), prompt.to_string()];
        if let Some(approval_mode) = lookup_host_only_env(
            "SQUADFORGE_GEMINI_APPROVAL_MODE",
            Some("AUTOWONDER_GEMINI_APPROVAL_MODE"),
        ) {
            args.push("--approval-mode".to_string());
            args.push(approval_mode);
        }
        if let Some(model) = ctx.model.as_deref().map(str::trim).filter(|s| !s.is_empty()) {
            args.push("--model".to_string());
            args.push(model.to_string());
        }
        args
    }
}

/// OpenCode CLI adapter (`opencode`).
#[derive(Debug, Clone, Default)]
pub struct OpenCodeCliAdapter;

impl CliAdapter for OpenCodeCliAdapter {
    fn kind(&self) -> ProviderKind {
        ProviderKind::OpenCode
    }

    fn build_cli_args(
        &self,
        ctx: &ProviderRunContext,
        _step: &SdlcStepSpec,
        prompt: &str,
    ) -> Vec<String> {
        let mut args = vec!["run".to_string()];
        if let Some(model) = ctx.model.as_deref().map(str::trim).filter(|s| !s.is_empty()) {
            args.push("--model".to_string());
            args.push(model.to_string());
        }
        args.push(prompt.to_string());
        args
    }
}

/// Zero-code template-driven custom CLI adapter (`custom`), configurable via:
/// - `SQUADFORGE_CUSTOM_CLI_BIN` (executable name or absolute path)
/// - `SQUADFORGE_CUSTOM_CLI_ARGS_JSON` (JSON string array, e.g. `["exec","--model","{{model}}","{{prompt}}"]`)
///   or `SQUADFORGE_CUSTOM_CLI_ARGS_TEMPLATE` (whitespace-delimited tokens; defaults to `["{{prompt}}"]`).
#[derive(Debug, Clone, Default)]
pub struct CustomTemplateCliAdapter;

impl CliAdapter for CustomTemplateCliAdapter {
    fn kind(&self) -> ProviderKind {
        ProviderKind::Custom
    }

    fn build_cli_args(
        &self,
        ctx: &ProviderRunContext,
        step: &SdlcStepSpec,
        prompt: &str,
    ) -> Vec<String> {
        let raw_templates: Vec<String> = if let Some(raw_json) = lookup_host_only_env(
            "SQUADFORGE_CUSTOM_CLI_ARGS_JSON",
            Some("AUTOWONDER_CUSTOM_CLI_ARGS_JSON"),
        ) {
            serde_json::from_str::<Vec<String>>(&raw_json)
                .unwrap_or_else(|_| vec!["{{prompt}}".to_string()])
        } else if let Some(raw_tpl) = lookup_host_only_env(
            "SQUADFORGE_CUSTOM_CLI_ARGS_TEMPLATE",
            Some("AUTOWONDER_CUSTOM_CLI_ARGS_TEMPLATE"),
        ) {
            raw_tpl.split_whitespace().map(ToString::to_string).collect()
        } else {
            vec!["{{prompt}}".to_string()]
        };

        let model_val = ctx.model.as_deref().unwrap_or("").trim();
        let effort_val = ctx.reasoning_effort.as_deref().unwrap_or("").trim();
        let cw_val = ctx
            .context_window
            .map(|v| v.to_string())
            .unwrap_or_default();
        let work_dir = ctx.working_dir.to_string_lossy().to_string();
        let capsule_dir = ctx.capsule.capsule_root.to_string_lossy().to_string();
        let dispatch_id_str = ctx.dispatch_id.to_string();

        let render_tok = |tpl: &str| -> (String, bool) {
            let had_optional_placeholder = (tpl.contains("{{model}}") && model_val.is_empty())
                || (tpl.contains("{{reasoning_effort}}") && effort_val.is_empty())
                || (tpl.contains("{{context_window}}") && cw_val.is_empty());
            let out = tpl
                .replace("{{prompt}}", prompt)
                .replace("{{model}}", model_val)
                .replace("{{reasoning_effort}}", effort_val)
                .replace("{{context_window}}", &cw_val)
                .replace("{{step_id}}", &step.id)
                .replace("{{step_code}}", &step.kind)
                .replace("{{dispatch_id}}", &dispatch_id_str)
                .replace("{{capsule_dir}}", &capsule_dir)
                .replace("{{working_dir}}", &work_dir);
            (out, had_optional_placeholder)
        };

        // Render tokens and omit flag pairs like `["--model", "{{model}}"]` when the optional placeholder is empty.
        let mut args = Vec::with_capacity(raw_templates.len());
        let mut idx = 0;
        while idx < raw_templates.len() {
            let cur = &raw_templates[idx];
            if cur.starts_with('-') && idx + 1 < raw_templates.len() {
                let (next_val, next_empty_opt) = render_tok(&raw_templates[idx + 1]);
                if next_empty_opt && next_val.trim().is_empty() {
                    idx += 2;
                    continue;
                }
            }
            let (rendered, empty_opt) = render_tok(cur);
            if !(empty_opt && rendered.trim().is_empty()) {
                args.push(rendered);
            }
            idx += 1;
        }
        if args.is_empty() {
            args.push(prompt.to_string());
        }
        args
    }
}

// ============================================================================
// Extensible Global Adapter Registry
// ============================================================================

fn adapter_registry() -> &'static RwLock<HashMap<ProviderKind, Arc<dyn CliAdapter>>> {
    static REGISTRY: OnceLock<RwLock<HashMap<ProviderKind, Arc<dyn CliAdapter>>>> = OnceLock::new();
    REGISTRY.get_or_init(|| {
        let mut m: HashMap<ProviderKind, Arc<dyn CliAdapter>> = HashMap::new();
        let builtins: Vec<Arc<dyn CliAdapter>> = vec![
            Arc::new(QoderCliAdapter::new_global()),
            Arc::new(QoderCliAdapter::new_cn()),
            Arc::new(ClaudeCodeCliAdapter),
            Arc::new(CodexCliAdapter),
            Arc::new(CursorCliAdapter),
            Arc::new(GeminiCliAdapter),
            Arc::new(OpenCodeCliAdapter),
            Arc::new(CustomTemplateCliAdapter),
        ];
        for adapter in builtins {
            m.insert(adapter.kind(), adapter);
        }
        RwLock::new(m)
    })
}

/// Registers or overrides the `CliAdapter` for `adapter.kind()` at runtime without modifying built-in providers.
pub fn register_cli_adapter(adapter: Arc<dyn CliAdapter>) {
    if let Ok(mut guard) = adapter_registry().write() {
        guard.insert(adapter.kind(), adapter);
    }
}

/// Resolves the registered `CliAdapter` for a given `ProviderKind` (`None` only for `ProviderKind::Mock`).
pub fn resolve_cli_adapter(kind: ProviderKind) -> Option<Arc<dyn CliAdapter>> {
    adapter_registry()
        .read()
        .ok()
        .and_then(|guard| guard.get(&kind).cloned())
}
