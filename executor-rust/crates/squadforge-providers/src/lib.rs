pub mod adapters;

pub use adapters::{
    default_prepare_step_env, register_cli_adapter, resolve_cli_adapter, ClaudeCodeCliAdapter,
    CliAdapter, CodexCliAdapter, CursorCliAdapter, CustomTemplateCliAdapter, GeminiCliAdapter,
    OpenCodeCliAdapter, QoderCliAdapter,
};

use squadforge_capsule::MountedCapsule;
use squadforge_protocol::{HandoffProposal, RuntimeEvent, SdlcStepSpec};
use squadforge_sandbox::{
    run_supervised_process, BoundedLogCapture, CapturedDebugLog, ProcessSpec, SandboxError,
    DEFAULT_MAX_DEBUG_LOG_BYTES,
};
use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;
use std::fmt;
use std::fs;
use std::future::Future;
use std::path::{Path, PathBuf};
use std::pin::Pin;
use std::str::FromStr;
use std::sync::Arc;
use std::time::Duration;
use thiserror::Error;
use tokio::sync::watch;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum ProviderKind {
    Qoder,
    QoderCn,
    Claude,
    Codex,
    Cursor,
    Gemini,
    OpenCode,
    Custom,
    Mock,
}

#[derive(Debug, Error, PartialEq, Eq)]
#[error("unsupported agent CLI provider: {0}")]
pub struct ParseProviderError(pub String);

impl ProviderKind {
    pub const fn as_str(self) -> &'static str {
        match self {
            Self::Qoder => "qoder",
            Self::QoderCn => "qodercn",
            Self::Claude => "claude",
            Self::Codex => "codex",
            Self::Cursor => "cursor",
            Self::Gemini => "gemini",
            Self::OpenCode => "opencode",
            Self::Custom => "custom",
            Self::Mock => "mock",
        }
    }

    pub const fn candidate_binaries(self) -> &'static [&'static str] {
        match self {
            Self::Qoder => &["qoder"],
            Self::QoderCn => &["qodercn", "qoder-cn"],
            Self::Claude => &["claude"],
            Self::Codex => &["codex"],
            Self::Cursor => &["cursor-agent", "agent"],
            Self::Gemini => &["gemini"],
            Self::OpenCode => &["opencode"],
            Self::Custom => &["squadforge-custom-agent"],
            Self::Mock => &[],
        }
    }

    pub const fn binary_env_override_key(self) -> Option<&'static str> {
        match self {
            Self::Qoder => Some("SQUADFORGE_QODER_CLI_BIN"),
            Self::QoderCn => Some("SQUADFORGE_QODERCN_CLI_BIN"),
            Self::Claude => Some("SQUADFORGE_CLAUDE_CLI_BIN"),
            Self::Codex => Some("SQUADFORGE_CODEX_CLI_BIN"),
            Self::Cursor => Some("SQUADFORGE_CURSOR_CLI_BIN"),
            Self::Gemini => Some("SQUADFORGE_GEMINI_CLI_BIN"),
            Self::OpenCode => Some("SQUADFORGE_OPENCODE_CLI_BIN"),
            Self::Custom => Some("SQUADFORGE_CUSTOM_CLI_BIN"),
            Self::Mock => None,
        }
    }
}

impl fmt::Display for ProviderKind {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(self.as_str())
    }
}

impl FromStr for ProviderKind {
    type Err = ParseProviderError;

    fn from_str(s: &str) -> Result<Self, Self::Err> {
        match s.trim().to_ascii_lowercase().as_str() {
            "qoder" | "qoder_cli" | "qoder-cli" => Ok(Self::Qoder),
            "qodercn" | "qoder_cn" | "qoder-cn" | "qoder_cn_cli" => Ok(Self::QoderCn),
            "claude" | "claude_code" | "claude-code" | "claude_cli" | "claude-cli" => {
                Ok(Self::Claude)
            }
            "codex" | "codex_cli" | "codex-cli" => Ok(Self::Codex),
            "cursor" | "cursor_cli" | "cursor-cli" | "cursor-agent" => Ok(Self::Cursor),
            "gemini" | "gemini_cli" | "gemini-cli" => Ok(Self::Gemini),
            "opencode" | "opencode_cli" | "opencode-cli" => Ok(Self::OpenCode),
            "custom" | "custom_cli" | "custom-cli" => Ok(Self::Custom),
            "mock" => Ok(Self::Mock),
            other => Err(ParseProviderError(other.to_string())),
        }
    }
}

#[derive(Debug, Error)]
pub enum ProviderError {
    #[error("No agent CLI detected for provider '{provider}' (checked: {candidates})")]
    CliNotFound {
        provider: String,
        candidates: String,
    },
    #[error("SDLC step '{step}' failed with exit code {exit_code:?}")]
    StepFailed {
        step: String,
        exit_code: Option<i32>,
        debug_log: CapturedDebugLog,
    },
    #[error("SDLC step '{step}' timed out")]
    StepTimedOut {
        step: String,
        debug_log: CapturedDebugLog,
    },
    #[error("execution cancelled or paused")]
    Cancelled { debug_log: CapturedDebugLog },
    #[error("sandbox failure: {0}")]
    Sandbox(#[from] SandboxError),
    #[error("provider io failure: {0}")]
    Io(#[from] std::io::Error),
}

#[derive(Debug, Clone)]
pub struct ProviderRunContext {
    pub dispatch_id: i64,
    pub workitem_id: i64,
    pub capsule: MountedCapsule,
    pub working_dir: PathBuf,
    pub model: Option<String>,
    pub reasoning_effort: Option<String>,
    pub context_window: Option<u64>,
    pub env: BTreeMap<String, String>,
    pub max_log_bytes: u64,
    pub step_timeout: Duration,
    pub guidance_notes: Vec<String>,
}

impl ProviderRunContext {
    pub fn new(dispatch_id: i64, workitem_id: i64, capsule: MountedCapsule) -> Self {
        let working_dir = capsule.workspace_dir.clone();
        Self {
            dispatch_id,
            workitem_id,
            capsule,
            working_dir,
            model: None,
            reasoning_effort: None,
            context_window: None,
            env: BTreeMap::new(),
            max_log_bytes: DEFAULT_MAX_DEBUG_LOG_BYTES,
            step_timeout: Duration::from_secs(600),
            guidance_notes: Vec::new(),
        }
    }
}

#[derive(Debug, Clone)]
pub struct ProviderRunOutput {
    pub result_summary: String,
    pub deliverables: Vec<PathBuf>,
    pub handoff_proposal_path: PathBuf,
    pub handoff_proposal: HandoffProposal,
    pub debug_log: CapturedDebugLog,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct CliCommandInvocation {
    pub program: PathBuf,
    pub args: Vec<String>,
}

pub type BoxFuture<'a, T> = Pin<Box<dyn Future<Output = T> + Send + 'a>>;

pub trait AgentProvider: Send + Sync {
    fn kind(&self) -> ProviderKind;

    /// Verifies that the required agent CLI executable is discoverable on `PATH`.
    fn check_available(&self) -> Result<PathBuf, ProviderError>;

    /// Builds the concrete CLI command invocation for a single SDLC step.
    fn build_step_invocation(
        &self,
        executable: &Path,
        ctx: &ProviderRunContext,
        step: &SdlcStepSpec,
        prompt: &str,
    ) -> CliCommandInvocation;

    /// Executes the full `sdlc.json` workflow inside the mounted capsule, emitting `RuntimeEvent`s.
    fn execute<'a>(
        &'a self,
        ctx: &'a ProviderRunContext,
        cancel_rx: watch::Receiver<bool>,
        on_event: &'a mut (dyn FnMut(RuntimeEvent) + Send),
    ) -> BoxFuture<'a, Result<ProviderRunOutput, ProviderError>>;
}

/// Locates an executable binary on `PATH` (handling Windows `PATHEXT` shims such as `.exe`, `.cmd`, `.bat`).
pub fn locate_executable_on_path(candidates: &[&str]) -> Option<PathBuf> {
    let path_var = std::env::var_os("PATH")?;
    let dirs: Vec<PathBuf> = std::env::split_paths(&path_var).collect();

    #[cfg(windows)]
    let extensions: Vec<String> = {
        let raw = std::env::var("PATHEXT")
            .unwrap_or_else(|_| ".EXE;.CMD;.BAT;.COM".to_string());
        let mut parsed: Vec<String> = raw
            .split(';')
            .filter(|ext| !ext.trim().is_empty())
            .map(|ext| ext.trim().to_ascii_lowercase())
            .collect();
        // Prioritize native .exe ahead of .cmd/.bat/.com shims
        parsed.sort_by_key(|ext| match ext.as_str() {
            ".exe" => 0,
            ".cmd" => 1,
            ".bat" => 2,
            ".com" => 3,
            _ => 4,
        });
        parsed
    };

    #[cfg(not(windows))]
    let extensions: Vec<String> = Vec::new();

    for &name in candidates {
        let direct = Path::new(name);
        let has_explicit_ext = direct.extension().is_some();
        if direct.components().count() > 1 {
            #[cfg(windows)]
            if !has_explicit_ext {
                for ext in &extensions {
                    let with_ext = PathBuf::from(format!("{name}{ext}"));
                    if with_ext.is_file() {
                        return Some(with_ext);
                    }
                }
            }
            if direct.is_file() {
                return Some(direct.to_path_buf());
            }
        }
        for dir in &dirs {
            #[cfg(windows)]
            {
                // On Windows, npm installs extensionless POSIX `/bin/sh` scripts alongside `.cmd` shims.
                // When `name` has no extension, strictly match `PATHEXT` executables first so CreateProcess
                // never fails with ERROR_BAD_EXE_FORMAT (os error 193).
                if has_explicit_ext {
                    let exact = dir.join(name);
                    if exact.is_file() {
                        return Some(exact);
                    }
                } else {
                    for ext in &extensions {
                        let with_ext = dir.join(format!("{name}{ext}"));
                        if with_ext.is_file() {
                            return Some(with_ext);
                        }
                    }
                }
            }
            #[cfg(not(windows))]
            {
                let _ = (&extensions, has_explicit_ext);
                let exact = dir.join(name);
                if exact.is_file() {
                    return Some(exact);
                }
            }
        }
    }
    None
}

/// Formats the per-step prompt passed to real CLI agents (`qoder`, `qodercn`, `claude`, `codex`).
pub fn render_step_prompt(ctx: &ProviderRunContext, step: &SdlcStepSpec, step_order: i32) -> String {
    let mut out = String::new();
    out.push_str(&format!(
        "You are {} (role: {}).\n",
        if ctx.capsule.identity.name.is_empty() {
            "SquadForge Digital Employee"
        } else {
            &ctx.capsule.identity.name
        },
        if ctx.capsule.identity.role_code.is_empty() {
            "agent"
        } else {
            &ctx.capsule.identity.role_code
        }
    ));
    out.push_str(&format!(
        "Workitem #{}: {}\n{}\n\n",
        ctx.capsule.workitem.id, ctx.capsule.workitem.title, ctx.capsule.workitem.description
    ));
    out.push_str(&format!(
        "Current SDLC Step #{step_order} (id={}, kind={}): {}\n",
        step.id, step.kind, step.name
    ));
    if let Some(instr) = &step.instruction {
        if !instr.trim().is_empty() {
            out.push_str(&format!("Instructions:\n{instr}\n"));
        }
    }
    if !step.checklist.is_empty() {
        out.push_str("Checklist:\n");
        for item in &step.checklist {
            out.push_str(&format!("- [ ] {}\n", item.text));
        }
    }
    if !ctx.guidance_notes.is_empty() {
        out.push_str("Live Guidance:\n");
        for note in &ctx.guidance_notes {
            out.push_str(&format!("- {note}\n"));
        }
    }
    out.push_str(&format!(
        "\nCapsule root: {}\nDeliverables directory: {}\nHandoff proposal path: {}\n",
        ctx.capsule.capsule_root.display(),
        ctx.capsule.deliverables_dir.display(),
        ctx.capsule.capsule_root.join("handoff-proposal.json").display()
    ));
    out
}

/// Resolves the target handoff proposal from `sdlc.json` (`HANDOFF` step target or gatePolicy), defaulting to `HUMAN`.
pub fn resolve_default_handoff(capsule: &MountedCapsule, summary: &str) -> HandoffProposal {
    for step in capsule.sdlc.steps.iter().rev() {
        let is_handoff = step.kind.eq_ignore_ascii_case("HANDOFF") || step.target.is_some();
        if !is_handoff {
            continue;
        }
        let target_opt = step
            .target
            .clone()
            .or_else(|| {
                step.gate_policy
                    .get("target")
                    .or_else(|| step.gate_policy.get("nextOwner"))
                    .or_else(|| step.gate_policy.get("to"))
                    .or_else(|| step.gate_policy.get("nextRole"))
                    .and_then(|v| v.as_str())
                    .map(ToString::to_string)
            })
            .map(|s| s.trim().to_string())
            .filter(|s| !s.is_empty());

        let explicit_type = step
            .target_type
            .clone()
            .or_else(|| {
                step.gate_policy
                    .get("toType")
                    .or_else(|| step.gate_policy.get("targetType"))
                    .and_then(|v| v.as_str())
                    .map(ToString::to_string)
            })
            .map(|s| s.trim().to_ascii_uppercase())
            .filter(|s| !s.is_empty());

        if let Some(target) = target_opt {
            if target.eq_ignore_ascii_case("HUMAN")
                || explicit_type.as_deref() == Some("HUMAN")
            {
                return HandoffProposal {
                    next_owner: target,
                    to_type: "HUMAN".to_string(),
                    next_role: None,
                    summary: Some(summary.to_string()),
                };
            }
            let to_type = explicit_type.unwrap_or_else(|| "AGENT".to_string());
            return HandoffProposal {
                next_owner: target.clone(),
                to_type,
                next_role: Some(target),
                summary: Some(summary.to_string()),
            };
        }
    }

    HandoffProposal::human(summary.to_string())
}

pub fn collect_deliverable_files(deliverables_dir: &Path) -> Result<Vec<PathBuf>, std::io::Error> {
    let mut files = Vec::new();
    if !deliverables_dir.is_dir() {
        return Ok(files);
    }
    let mut stack = vec![deliverables_dir.to_path_buf()];
    while let Some(dir) = stack.pop() {
        for entry in fs::read_dir(dir)? {
            let entry = entry?;
            let p = entry.path();
            let ft = entry.file_type()?;
            if ft.is_dir() {
                stack.push(p);
            } else if ft.is_file() {
                files.push(p);
            }
        }
    }
    files.sort();
    Ok(files)
}

/// Template-method base runner executing any `CliAdapter` inside an isolated capsule & sandbox.
/// Adding or customizing a CLI requires only implementing/overriding `CliAdapter` hooks — zero changes
/// to capsule lifecycle, timeout/cancellation process-tree management, debug-log capture, or handoff logic.
#[derive(Debug, Clone)]
pub struct BaseCliRunner {
    adapter: Arc<dyn CliAdapter>,
    binary_override: Option<PathBuf>,
    extra_fixed_args: Vec<String>,
}

impl BaseCliRunner {
    pub fn new(adapter: Arc<dyn CliAdapter>) -> Self {
        Self {
            adapter,
            binary_override: None,
            extra_fixed_args: Vec::new(),
        }
    }

    pub fn with_binary_override(
        adapter: Arc<dyn CliAdapter>,
        binary: impl Into<PathBuf>,
        extra_fixed_args: Vec<String>,
    ) -> Self {
        Self {
            adapter,
            binary_override: Some(binary.into()),
            extra_fixed_args,
        }
    }

    pub fn adapter(&self) -> &Arc<dyn CliAdapter> {
        &self.adapter
    }

    fn resolve_executable_with_ctx(
        &self,
        ctx_env: Option<&BTreeMap<String, String>>,
    ) -> Result<PathBuf, ProviderError> {
        if let Some(override_bin) = &self.binary_override {
            if override_bin.is_file()
                || locate_executable_on_path(&[&override_bin.to_string_lossy()]).is_some()
            {
                return Ok(override_bin.clone());
            }
        }
        self.adapter.resolve_executable(ctx_env)
    }
}

impl AgentProvider for BaseCliRunner {
    fn kind(&self) -> ProviderKind {
        self.adapter.kind()
    }

    fn check_available(&self) -> Result<PathBuf, ProviderError> {
        self.resolve_executable_with_ctx(None)
    }

    fn build_step_invocation(
        &self,
        executable: &Path,
        ctx: &ProviderRunContext,
        step: &SdlcStepSpec,
        prompt: &str,
    ) -> CliCommandInvocation {
        let args = if !self.extra_fixed_args.is_empty() {
            self.extra_fixed_args.clone()
        } else {
            self.adapter.build_cli_args(ctx, step, prompt)
        };
        CliCommandInvocation {
            program: executable.to_path_buf(),
            args,
        }
    }

    fn execute<'a>(
        &'a self,
        ctx: &'a ProviderRunContext,
        cancel_rx: watch::Receiver<bool>,
        on_event: &'a mut (dyn FnMut(RuntimeEvent) + Send),
    ) -> BoxFuture<'a, Result<ProviderRunOutput, ProviderError>> {
        Box::pin(async move {
            let executable = self.resolve_executable_with_ctx(Some(&ctx.env))?;
            fs::create_dir_all(&ctx.working_dir)?;
            fs::create_dir_all(&ctx.capsule.deliverables_dir)?;

            let capped_max_log = ctx.max_log_bytes.min(DEFAULT_MAX_DEBUG_LOG_BYTES);
            let mut total_log = BoundedLogCapture::new(capped_max_log);
            for (idx, step) in ctx.capsule.sdlc.steps.iter().enumerate() {
                if *cancel_rx.borrow() {
                    return Err(ProviderError::Cancelled {
                        debug_log: total_log.finalize(),
                    });
                }
                let step_order = step.order.unwrap_or((idx + 1) as i32);
                let step_name = if step.name.trim().is_empty() {
                    step.kind.clone()
                } else {
                    step.name.clone()
                };
                on_event(RuntimeEvent::step_started(
                    step_order,
                    step.id.clone(),
                    step_name.clone(),
                ));

                let prompt = self.adapter.format_step_prompt(ctx, step, step_order);
                let invocation = self.build_step_invocation(&executable, ctx, step, &prompt);
                let step_timeout = step
                    .timeout_seconds
                    .map(|secs| Duration::from_secs(secs.min(86_400)))
                    .unwrap_or(ctx.step_timeout)
                    .min(Duration::from_secs(86_400));

                let mut proc_spec =
                    ProcessSpec::new(invocation.program.to_string_lossy(), &ctx.working_dir);
                proc_spec.args = invocation.args;
                proc_spec.stdin_bytes = if self.extra_fixed_args.is_empty() {
                    self.adapter.build_cli_stdin(ctx, step, &prompt)
                } else {
                    None
                };
                proc_spec.env = self.adapter.prepare_step_env(ctx, step);
                proc_spec.timeout = step_timeout;
                proc_spec.max_log_bytes = capped_max_log;

                let step_id_for_cb = step.id.clone();
                let step_name_for_cb = step_name.clone();
                let adapter_for_cb = Arc::clone(&self.adapter);
                let run_res = run_supervised_process(
                    &proc_spec,
                    cancel_rx.clone(),
                    &mut |_stream, line| {
                        if let Some(ev) = adapter_for_cb.parse_output_line(
                            step_order,
                            &step_id_for_cb,
                            &step_name_for_cb,
                            line,
                        ) {
                            on_event(ev);
                        }
                    },
                )
                .await?;

                total_log.append(&run_res.debug_log.bytes);

                if run_res.cancelled {
                    return Err(ProviderError::Cancelled {
                        debug_log: total_log.finalize(),
                    });
                }
                if run_res.timed_out {
                    return Err(ProviderError::StepTimedOut {
                        step: step_name,
                        debug_log: total_log.finalize(),
                    });
                }
                if !self.adapter.interpret_exit_code(run_res.exit_code) {
                    return Err(ProviderError::StepFailed {
                        step: step_name,
                        exit_code: run_res.exit_code,
                        debug_log: total_log.finalize(),
                    });
                }

                on_event(RuntimeEvent::step_completed(
                    step_order,
                    step.id.clone(),
                    step_name,
                ));
            }

            let summary = format!(
                "Completed {} SDLC step(s) via {}",
                ctx.capsule.sdlc.steps.len(),
                self.adapter.kind().as_str()
            );

            let handoff_path = ctx.capsule.capsule_root.join("handoff-proposal.json");
            let handoff_proposal = if handoff_path.is_file() {
                let raw = fs::read_to_string(&handoff_path)?;
                serde_json::from_str::<HandoffProposal>(&raw)
                    .unwrap_or_else(|_| resolve_default_handoff(&ctx.capsule, &summary))
            } else {
                let proposal = resolve_default_handoff(&ctx.capsule, &summary);
                let json = serde_json::to_string_pretty(&proposal)
                    .map_err(|e| std::io::Error::new(std::io::ErrorKind::InvalidData, e))?;
                fs::write(&handoff_path, json)?;
                proposal
            };

            let deliverables = collect_deliverable_files(&ctx.capsule.deliverables_dir)?;

            Ok(ProviderRunOutput {
                result_summary: summary,
                deliverables,
                handoff_proposal_path: handoff_path,
                handoff_proposal,
                debug_log: total_log.finalize(),
            })
        })
    }
}

/// Outcome of a single interactive `CONVERSATION_TURN` (e.g., Chief of Staff or Requirement Clarifier).
#[derive(Debug, Clone)]
pub struct ConversationTurnResult {
    pub reply_markdown: String,
    pub cancelled: bool,
}

/// Executes an interactive `CONVERSATION_TURN` using the configured CLI provider.
#[allow(clippy::too_many_arguments)]
pub async fn run_conversation_turn(
    provider_kind: ProviderKind,
    working_dir: &Path,
    repos_dir: Option<&Path>,
    system_prompt: &str,
    user_content: &str,
    model: Option<&str>,
    reasoning_effort: Option<&str>,
    env: BTreeMap<String, String>,
    cancel_rx: watch::Receiver<bool>,
) -> Result<ConversationTurnResult, String> {
    if provider_kind == ProviderKind::Mock {
        return Ok(ConversationTurnResult {
            reply_markdown: format!("Processed conversation turn: {}", user_content.trim()),
            cancelled: false,
        });
    }

    fs::create_dir_all(working_dir)
        .map_err(|e| format!("failed creating conversation working dir: {e}"))?;

    let mut combined_prompt = String::new();
    if !system_prompt.trim().is_empty() {
        combined_prompt.push_str("<SYSTEM_INSTRUCTIONS>\n");
        combined_prompt.push_str(system_prompt.trim());
        combined_prompt.push_str("\n</SYSTEM_INSTRUCTIONS>\n\n");
    }
    if let Some(rdir) = repos_dir.filter(|p| p.is_dir()) {
        combined_prompt.push_str(&format!(
            "<WORKSPACE_REPOSITORIES_DIR>{}</WORKSPACE_REPOSITORIES_DIR>\n\n",
            rdir.display()
        ));
    }
    combined_prompt.push_str(user_content);

    let reply_file = working_dir.join("last-reply.md");
    let _ = fs::remove_file(&reply_file);

    let adapter = resolve_cli_adapter(provider_kind)
        .ok_or_else(|| format!("unsupported provider for conversation turn: {}", provider_kind.as_str()))?;
    let executable = adapter
        .resolve_executable(Some(&env))
        .map_err(|e| e.to_string())?;

    let mut proc_spec = ProcessSpec::new(executable.to_string_lossy(), working_dir);
    proc_spec.env = env;
    proc_spec.timeout = Duration::from_secs(600);

    match provider_kind {
        ProviderKind::Codex => {
            let mut args = vec![
                "exec".to_string(),
                "--skip-git-repo-check".to_string(),
                "--approve-for-me".to_string(),
                "-o".to_string(),
                reply_file.to_string_lossy().to_string(),
            ];
            if let Some(rdir) = repos_dir.filter(|p| p.is_dir()) {
                args.push("--add-dir".to_string());
                args.push(rdir.to_string_lossy().to_string());
            }
            if let Some(m) = model.map(str::trim).filter(|s| !s.is_empty()) {
                args.push("--model".to_string());
                args.push(m.to_string());
            }
            if let Some(eff) = reasoning_effort.map(str::trim).filter(|s| !s.is_empty()) {
                args.push("-c".to_string());
                args.push(format!("model_reasoning_effort=\"{eff}\""));
            }
            args.push("-".to_string());
            proc_spec.args = args;
            proc_spec.stdin_bytes = Some(combined_prompt.into_bytes());
        }
        ProviderKind::Claude => {
            let mut args = vec![
                "-p".to_string(),
                combined_prompt,
                "--output-format".to_string(),
                "text".to_string(),
            ];
            if let Some(m) = model.map(str::trim).filter(|s| !s.is_empty()) {
                args.push("--model".to_string());
                args.push(m.to_string());
            }
            proc_spec.args = args;
        }
        _ => {
            let mut args = vec!["-p".to_string()];
            if let Some(m) = model.map(str::trim).filter(|s| !s.is_empty()) {
                args.push("--model".to_string());
                args.push(m.to_string());
            }
            args.push(combined_prompt);
            proc_spec.args = args;
        }
    }

    let mut stdout_lines: Vec<String> = Vec::new();
    let mut stderr_lines: Vec<String> = Vec::new();
    let run_res = run_supervised_process(&proc_spec, cancel_rx, &mut |stream, line| {
        match stream {
            squadforge_sandbox::LogStream::Stdout => stdout_lines.push(line.to_string()),
            squadforge_sandbox::LogStream::Stderr => {
                if stderr_lines.len() < 80 {
                    stderr_lines.push(line.to_string());
                }
            }
        }
    })
    .await
    .map_err(|e| format!("conversation CLI execution error: {e}"))?;

    if run_res.cancelled {
        return Ok(ConversationTurnResult {
            reply_markdown: String::new(),
            cancelled: true,
        });
    }
    if run_res.timed_out {
        return Err("conversation CLI timed out after 600s".to_string());
    }
    if !adapter.interpret_exit_code(run_res.exit_code) {
        let detail = if !stderr_lines.is_empty() {
            stderr_lines.join("\n")
        } else {
            stdout_lines.join("\n")
        };
        return Err(format!(
            "{} exited with {:?}: {}",
            provider_kind.as_str(),
            run_res.exit_code,
            detail.trim()
        ));
    }

    let file_reply = fs::read_to_string(&reply_file).ok().unwrap_or_default();
    let reply_markdown = if !file_reply.trim().is_empty() {
        file_reply.trim().to_string()
    } else {
        stdout_lines.join("\n").trim().to_string()
    };
    Ok(ConversationTurnResult {
        reply_markdown,
        cancelled: false,
    })
}

/// Backward-compatible CLI `AgentProvider` facade delegating to `BaseCliRunner` + `CliAdapter` registry.
#[derive(Debug, Clone)]
pub struct CliAgentProvider {
    runner: BaseCliRunner,
}

impl CliAgentProvider {
    pub fn new(kind: ProviderKind) -> Self {
        let adapter = resolve_cli_adapter(kind)
            .unwrap_or_else(|| Arc::new(QoderCliAdapter::new_global()));
        Self {
            runner: BaseCliRunner::new(adapter),
        }
    }

    pub fn from_adapter(adapter: Arc<dyn CliAdapter>) -> Self {
        Self {
            runner: BaseCliRunner::new(adapter),
        }
    }

    pub fn with_binary_override(
        kind: ProviderKind,
        binary: impl Into<PathBuf>,
        extra_fixed_args: Vec<String>,
    ) -> Self {
        let adapter = resolve_cli_adapter(kind)
            .unwrap_or_else(|| Arc::new(QoderCliAdapter::new_global()));
        Self {
            runner: BaseCliRunner::with_binary_override(adapter, binary, extra_fixed_args),
        }
    }
}

impl AgentProvider for CliAgentProvider {
    fn kind(&self) -> ProviderKind {
        self.runner.kind()
    }

    fn check_available(&self) -> Result<PathBuf, ProviderError> {
        self.runner.check_available()
    }

    fn build_step_invocation(
        &self,
        executable: &Path,
        ctx: &ProviderRunContext,
        step: &SdlcStepSpec,
        prompt: &str,
    ) -> CliCommandInvocation {
        self.runner
            .build_step_invocation(executable, ctx, step, prompt)
    }

    fn execute<'a>(
        &'a self,
        ctx: &'a ProviderRunContext,
        cancel_rx: watch::Receiver<bool>,
        on_event: &'a mut (dyn FnMut(RuntimeEvent) + Send),
    ) -> BoxFuture<'a, Result<ProviderRunOutput, ProviderError>> {
        self.runner.execute(ctx, cancel_rx, on_event)
    }
}

/// Deterministic built-in `mock` provider (`--provider mock`) requiring zero external LLM credentials.
#[derive(Debug, Clone, Default)]
pub struct MockProvider;

impl MockProvider {
    pub const fn new() -> Self {
        Self
    }
}

impl AgentProvider for MockProvider {
    fn kind(&self) -> ProviderKind {
        ProviderKind::Mock
    }

    fn check_available(&self) -> Result<PathBuf, ProviderError> {
        Ok(PathBuf::from("squadforge-mock-provider"))
    }

    fn build_step_invocation(
        &self,
        executable: &Path,
        _ctx: &ProviderRunContext,
        step: &SdlcStepSpec,
        _prompt: &str,
    ) -> CliCommandInvocation {
        CliCommandInvocation {
            program: executable.to_path_buf(),
            args: vec!["--step".to_string(), step.id.clone()],
        }
    }

    fn execute<'a>(
        &'a self,
        ctx: &'a ProviderRunContext,
        cancel_rx: watch::Receiver<bool>,
        on_event: &'a mut (dyn FnMut(RuntimeEvent) + Send),
    ) -> BoxFuture<'a, Result<ProviderRunOutput, ProviderError>> {
        Box::pin(async move {
            fs::create_dir_all(&ctx.working_dir)?;
            fs::create_dir_all(&ctx.capsule.deliverables_dir)?;

            let mut log_capture = BoundedLogCapture::new(ctx.max_log_bytes);
            log_capture.append_line(&format!(
                "[mock-provider] start dispatch={} workitem={} role={}",
                ctx.dispatch_id, ctx.workitem_id, ctx.capsule.identity.role_code
            ));

            let mut executed_steps = Vec::new();
            for (idx, step) in ctx.capsule.sdlc.steps.iter().enumerate() {
                if *cancel_rx.borrow() {
                    return Err(ProviderError::Cancelled {
                        debug_log: log_capture.finalize(),
                    });
                }
                let step_order = step.order.unwrap_or((idx + 1) as i32);
                let step_name = if step.name.trim().is_empty() {
                    if step.kind.trim().is_empty() {
                        format!("step-{step_order}")
                    } else {
                        step.kind.clone()
                    }
                } else {
                    step.name.clone()
                };

                on_event(RuntimeEvent::step_started(
                    step_order,
                    step.id.clone(),
                    step_name.clone(),
                ));
                log_capture.append_line(&format!(
                    "[mock-provider] step.started order={step_order} id={} name={step_name} kind={}",
                    step.id, step.kind
                ));

                let progress_msg = format!(
                    "Executed step {} ({}) for workitem {}",
                    step_name, step.kind, ctx.capsule.workitem.id
                );
                on_event(RuntimeEvent::agent_progress(
                    step_order,
                    step.id.clone(),
                    step_name.clone(),
                    progress_msg.clone(),
                ));
                log_capture.append_line(&format!("[mock-provider] agent.progress {progress_msg}"));

                on_event(RuntimeEvent::step_completed(
                    step_order,
                    step.id.clone(),
                    step_name.clone(),
                ));
                log_capture.append_line(&format!(
                    "[mock-provider] step.completed order={step_order} id={}",
                    step.id
                ));

                executed_steps.push((step_order, step.id.clone(), step_name, step.kind.clone()));
            }

            let mut projected_repos = Vec::new();
            if ctx.capsule.repos_mount_dir.is_dir() {
                for entry in fs::read_dir(&ctx.capsule.repos_mount_dir)? {
                    let entry = entry?;
                    projected_repos.push(entry.file_name().to_string_lossy().to_string());
                }
                projected_repos.sort();
            }

            let mut md = String::new();
            md.push_str("# SquadForge Deliverable Summary\n\n");
            md.push_str(&format!("- **Dispatch ID**: `{}`\n", ctx.dispatch_id));
            md.push_str(&format!("- **Workitem ID**: `{}`\n", ctx.workitem_id));
            md.push_str(&format!("- **Workitem Title**: {}\n", ctx.capsule.workitem.title));
            md.push_str(&format!(
                "- **Agent**: {} (`{}`)\n",
                ctx.capsule.identity.name, ctx.capsule.identity.role_code
            ));
            md.push_str("- **Provider**: `mock`\n\n");
            md.push_str("## Executed SDLC Steps\n\n");
            for (ord, sid, sname, skind) in &executed_steps {
                md.push_str(&format!("{ord}. **{sname}** (`id={sid}`, `kind={skind}`) — completed\n"));
            }
            md.push_str("\n## Projected Repositories\n\n");
            if projected_repos.is_empty() {
                md.push_str("- _(none)_\n");
            } else {
                for r in &projected_repos {
                    md.push_str(&format!("- `{r}`\n"));
                }
            }
            if !ctx.guidance_notes.is_empty() {
                md.push_str("\n## Applied Guidance\n\n");
                for g in &ctx.guidance_notes {
                    md.push_str(&format!("- {g}\n"));
                }
            }

            let summary_md_path = ctx.capsule.deliverables_dir.join("summary.md");
            fs::write(&summary_md_path, &md)?;
            log_capture.append_line(&format!(
                "[mock-provider] wrote deliverable {}",
                summary_md_path.display()
            ));

            let result_summary = format!(
                "Mock provider completed {} step(s) for workitem {}",
                executed_steps.len(),
                ctx.workitem_id
            );
            let handoff_proposal = resolve_default_handoff(&ctx.capsule, &result_summary);
            let handoff_path = ctx.capsule.capsule_root.join("handoff-proposal.json");
            let handoff_json = serde_json::to_string_pretty(&handoff_proposal)
                .map_err(|e| std::io::Error::new(std::io::ErrorKind::InvalidData, e))?;
            fs::write(&handoff_path, handoff_json)?;
            log_capture.append_line(&format!(
                "[mock-provider] wrote handoff-proposal.json to={} toType={}",
                handoff_proposal.next_owner, handoff_proposal.to_type
            ));

            let deliverables = collect_deliverable_files(&ctx.capsule.deliverables_dir)?;

            Ok(ProviderRunOutput {
                result_summary,
                deliverables,
                handoff_proposal_path: handoff_path,
                handoff_proposal,
                debug_log: log_capture.finalize(),
            })
        })
    }
}

/// Factory creating a boxed `AgentProvider` for the requested `ProviderKind`.
pub fn create_provider(kind: ProviderKind) -> Box<dyn AgentProvider> {
    match kind {
        ProviderKind::Mock => Box::new(MockProvider::new()),
        other => Box::new(CliAgentProvider::new(other)),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use squadforge_capsule::{build_capsule_zip_bytes, mount_capsule_bytes};
    use squadforge_protocol::{AgentIdentitySpec, SdlcSpec, WorkitemSpec};

    #[test]
    fn parses_supported_providers_and_builds_cli_args() {
        assert_eq!(ProviderKind::from_str("qoder").unwrap(), ProviderKind::Qoder);
        assert_eq!(ProviderKind::from_str("qoder_cli").unwrap(), ProviderKind::Qoder);
        assert_eq!(ProviderKind::from_str("QoderCN").unwrap(), ProviderKind::QoderCn);
        assert_eq!(ProviderKind::from_str("qoder_cn_cli").unwrap(), ProviderKind::QoderCn);
        assert_eq!(ProviderKind::from_str("claude").unwrap(), ProviderKind::Claude);
        assert_eq!(ProviderKind::from_str("claude_code").unwrap(), ProviderKind::Claude);
        assert_eq!(ProviderKind::from_str("codex").unwrap(), ProviderKind::Codex);
        assert_eq!(ProviderKind::from_str("codex_cli").unwrap(), ProviderKind::Codex);
        assert_eq!(ProviderKind::from_str("cursor").unwrap(), ProviderKind::Cursor);
        assert_eq!(ProviderKind::from_str("cursor_cli").unwrap(), ProviderKind::Cursor);
        assert_eq!(ProviderKind::from_str("gemini").unwrap(), ProviderKind::Gemini);
        assert_eq!(ProviderKind::from_str("gemini_cli").unwrap(), ProviderKind::Gemini);
        assert_eq!(ProviderKind::from_str("opencode").unwrap(), ProviderKind::OpenCode);
        assert_eq!(ProviderKind::from_str("opencode_cli").unwrap(), ProviderKind::OpenCode);
        assert_eq!(ProviderKind::from_str("custom").unwrap(), ProviderKind::Custom);
        assert_eq!(ProviderKind::from_str("custom_cli").unwrap(), ProviderKind::Custom);
        assert_eq!(ProviderKind::from_str("mock").unwrap(), ProviderKind::Mock);
        assert!(ProviderKind::from_str("unknown").is_err());

        let tmp = test_tempdir();
        let zip = build_capsule_zip_bytes(
            1,
            1,
            1,
            1,
            &AgentIdentitySpec::default(),
            &SdlcSpec::default(),
            &WorkitemSpec::default(),
            &[],
            &[],
        )
        .unwrap();
        let capsule = mount_capsule_bytes(&zip, tmp.path(), 1, 1, 1, 1, None, None, None).unwrap();
        let step = SdlcStepSpec {
            id: "1".into(),
            name: "Implement".into(),
            kind: "CODE".into(),
            order: Some(1),
            required: true,
            instruction: None,
            target: None,
            target_type: None,
            checklist: Vec::new(),
            gate_policy: BTreeMap::new(),
            timeout_seconds: None,
            retry_budget: None,
        };

        // 1. Qoder preserves exact `--print --model ... --reasoning-effort ... <prompt>`
        let qoder = CliAgentProvider::new(ProviderKind::Qoder);
        let mut qctx = ProviderRunContext::new(1, 1, capsule.clone());
        qctx.model = Some("auto".into());
        qctx.reasoning_effort = Some("medium".into());
        let qinv = qoder.build_step_invocation(Path::new("qoder"), &qctx, &step, "ship feature");
        assert_eq!(
            qinv.args,
            vec!["--print", "--model", "auto", "--reasoning-effort", "medium", "ship feature"]
        );

        // 2. Claude Code preserves least-privilege default + opt-in permission mode
        let claude = CliAgentProvider::new(ProviderKind::Claude);
        let mut ctx = ProviderRunContext::new(1, 1, capsule.clone());
        let default_inv =
            claude.build_step_invocation(Path::new("claude"), &ctx, &step, "write tests");
        assert!(
            !default_inv.args.iter().any(|a| a == "--permission-mode" || a == "bypassPermissions"),
            "Claude default invocation must preserve least-privilege without bypassPermissions: {:?}",
            default_inv.args
        );

        // Server-sent `ctx.env` MUST NOT escalate Claude permission mode!
        ctx.env.insert(
            "SQUADFORGE_CLAUDE_PERMISSION_MODE".into(),
            "bypassPermissions".into(),
        );
        let untrusted_inv =
            claude.build_step_invocation(Path::new("claude"), &ctx, &step, "write tests");
        assert!(
            !untrusted_inv.args.iter().any(|a| a == "--permission-mode" || a == "bypassPermissions"),
            "Server-sent ctx.env must never escalate Claude permission mode: {:?}",
            untrusted_inv.args
        );

        // Host-only OS environment opt-in works as expected
        std::env::set_var("SQUADFORGE_CLAUDE_PERMISSION_MODE", "acceptEdits");
        ctx.model = Some("claude-sonnet-4-6".into());
        let opt_in_inv =
            claude.build_step_invocation(Path::new("claude"), &ctx, &step, "write tests");
        std::env::remove_var("SQUADFORGE_CLAUDE_PERMISSION_MODE");
        assert!(opt_in_inv
            .args
            .windows(2)
            .any(|w| w[0] == "--permission-mode" && w[1] == "acceptEdits"));
        assert!(opt_in_inv
            .args
            .windows(2)
            .any(|w| w[0] == "--model" && w[1] == "claude-sonnet-4-6"));

        // 3. Codex CLI (codex 0.172+ --approve-for-me + stdin `-` delivery)
        let codex = CliAgentProvider::new(ProviderKind::Codex);
        let mut codex_ctx = ProviderRunContext::new(1, 1, capsule.clone());
        codex_ctx.model = Some("gpt-5.3-codex".into());
        codex_ctx.reasoning_effort = Some("high".into());
        let codex_inv =
            codex.build_step_invocation(Path::new("codex"), &codex_ctx, &step, "fix bug");
        assert_eq!(
            codex_inv.args,
            vec![
                "exec",
                "--skip-git-repo-check",
                "--approve-for-me",
                "--model",
                "gpt-5.3-codex",
                "-c",
                "model_reasoning_effort=\"high\"",
                "-"
            ]
        );
        assert_eq!(
            codex.runner.adapter().build_cli_stdin(&codex_ctx, &step, "fix bug"),
            Some(b"fix bug".to_vec())
        );

        // 4. Cursor CLI (least-privilege default + opt-in --force)
        let cursor = CliAgentProvider::new(ProviderKind::Cursor);
        let mut cursor_ctx = ProviderRunContext::new(1, 1, capsule.clone());
        let cursor_default =
            cursor.build_step_invocation(Path::new("cursor-agent"), &cursor_ctx, &step, "audit");
        assert!(!cursor_default.args.iter().any(|a| a == "--force"));
        // Server-sent ctx.env cannot force-approve Cursor; only host OS env can
        cursor_ctx
            .env
            .insert("SQUADFORGE_CURSOR_FORCE_APPROVE".into(), "true".into());
        let cursor_untrusted =
            cursor.build_step_invocation(Path::new("cursor-agent"), &cursor_ctx, &step, "audit");
        assert!(!cursor_untrusted.args.iter().any(|a| a == "--force"));

        std::env::set_var("SQUADFORGE_CURSOR_FORCE_APPROVE", "true");
        cursor_ctx.model = Some("claude-4.5-sonnet".into());
        let cursor_opt =
            cursor.build_step_invocation(Path::new("cursor-agent"), &cursor_ctx, &step, "audit");
        std::env::remove_var("SQUADFORGE_CURSOR_FORCE_APPROVE");
        assert!(cursor_opt.args.iter().any(|a| a == "--force"));
        assert!(cursor_opt
            .args
            .windows(2)
            .any(|w| w[0] == "--model" && w[1] == "claude-4.5-sonnet"));

        // 5. Gemini CLI & OpenCode CLI (host-only approval mode)
        let gemini = CliAgentProvider::new(ProviderKind::Gemini);
        let mut gemini_ctx = ProviderRunContext::new(1, 1, capsule.clone());
        gemini_ctx.model = Some("gemini-2.5-pro".into());
        gemini_ctx
            .env
            .insert("SQUADFORGE_GEMINI_APPROVAL_MODE".into(), "yolo".into());
        assert!(!gemini
            .build_step_invocation(Path::new("gemini"), &gemini_ctx, &step, "refactor")
            .args
            .iter()
            .any(|a| a == "yolo"));
        std::env::set_var("SQUADFORGE_GEMINI_APPROVAL_MODE", "auto_edit");
        let gemini_inv =
            gemini.build_step_invocation(Path::new("gemini"), &gemini_ctx, &step, "refactor");
        std::env::remove_var("SQUADFORGE_GEMINI_APPROVAL_MODE");
        assert_eq!(
            gemini_inv.args,
            vec![
                "-p",
                "refactor",
                "--approval-mode",
                "auto_edit",
                "--model",
                "gemini-2.5-pro"
            ]
        );

        let opencode = CliAgentProvider::new(ProviderKind::OpenCode);
        let mut opencode_ctx = ProviderRunContext::new(1, 1, capsule.clone());
        opencode_ctx.model = Some("anthropic/claude-sonnet-4-5".into());
        let opencode_inv =
            opencode.build_step_invocation(Path::new("opencode"), &opencode_ctx, &step, "review");
        assert_eq!(
            opencode_inv.args,
            vec!["run", "--model", "anthropic/claude-sonnet-4-5", "review"]
        );

        // 6. Custom Template CLI: ignores server ctx.env override, reads host OS env, expands all placeholders & elides empty optional flag pairs
        let custom = CliAgentProvider::new(ProviderKind::Custom);
        let mut custom_ctx = ProviderRunContext::new(77, 88, capsule);
        custom_ctx.env.insert(
            "SQUADFORGE_CUSTOM_CLI_ARGS_JSON".into(),
            r#"["--injected-from-server","{{prompt}}"]"#.into(),
        );
        assert_eq!(
            custom
                .build_step_invocation(Path::new("my-agent"), &custom_ctx, &step, "do task")
                .args,
            vec!["do task"],
            "server ctx.env must not control SQUADFORGE_CUSTOM_CLI_ARGS_JSON"
        );

        std::env::set_var(
            "SQUADFORGE_CUSTOM_CLI_ARGS_JSON",
            r#"["run","--model","{{model}}","--step","{{step_id}}","--code","{{step_code}}","--dispatch","{{dispatch_id}}","--prompt","{{prompt}}"]"#,
        );
        let custom_no_model =
            custom.build_step_invocation(Path::new("my-agent"), &custom_ctx, &step, "do task");
        assert_eq!(
            custom_no_model.args,
            vec![
                "run",
                "--step",
                "1",
                "--code",
                "CODE",
                "--dispatch",
                "77",
                "--prompt",
                "do task"
            ],
            "empty optional --model {{model}} pair must be omitted cleanly"
        );
        custom_ctx.model = Some("deepseek-coder-v3".into());
        let custom_with_model =
            custom.build_step_invocation(Path::new("my-agent"), &custom_ctx, &step, "do task");
        std::env::remove_var("SQUADFORGE_CUSTOM_CLI_ARGS_JSON");
        assert_eq!(
            custom_with_model.args,
            vec![
                "run",
                "--model",
                "deepseek-coder-v3",
                "--step",
                "1",
                "--code",
                "CODE",
                "--dispatch",
                "77",
                "--prompt",
                "do task"
            ]
        );
    }

    #[tokio::test]
    async fn custom_subclass_adapter_inherits_base_runner_and_overrides_hooks() {
        #[derive(Debug)]
        struct SubclassOverrideAdapter;

        impl CliAdapter for SubclassOverrideAdapter {
            fn kind(&self) -> ProviderKind {
                ProviderKind::Custom
            }

            fn candidate_binaries(&self) -> &[&str] {
                if cfg!(windows) {
                    &["cmd.exe"]
                } else {
                    &["sh"]
                }
            }

            fn format_step_prompt(
                &self,
                _ctx: &ProviderRunContext,
                step: &SdlcStepSpec,
                step_order: i32,
            ) -> String {
                format!("SUBCLASS_PROMPT_STEP_{step_order}_{}", step.id)
            }

            fn prepare_step_env(
                &self,
                ctx: &ProviderRunContext,
                step: &SdlcStepSpec,
            ) -> BTreeMap<String, String> {
                // Call base hook first (`super.prepare_step_env`), then layer subclass variable
                let mut env = default_prepare_step_env(ctx, step);
                env.insert("SUBCLASS_HOOK_MARKER".into(), "inherited_and_overridden".into());
                env
            }

            fn build_cli_args(
                &self,
                _ctx: &ProviderRunContext,
                _step: &SdlcStepSpec,
                prompt: &str,
            ) -> Vec<String> {
                if cfg!(windows) {
                    vec![
                        "/C".into(),
                        format!(
                            "echo [noise] skip & echo {prompt} %SUBCLASS_HOOK_MARKER% %SQUADFORGE_DISPATCH_ID%"
                        ),
                    ]
                } else {
                    vec![
                        "-c".into(),
                        format!(
                            "echo '[noise] skip'; echo \"{prompt} $SUBCLASS_HOOK_MARKER $SQUADFORGE_DISPATCH_ID\""
                        ),
                    ]
                }
            }

            fn parse_output_line(
                &self,
                step_order: i32,
                step_id: &str,
                step_name: &str,
                line: &str,
            ) -> Option<RuntimeEvent> {
                if line.contains("[noise]") {
                    return None;
                }
                Some(RuntimeEvent::agent_progress(
                    step_order,
                    step_id.to_string(),
                    step_name.to_string(),
                    format!("[subclass-parsed] {}", line.trim()),
                ))
            }
        }

        let tmp = test_tempdir();
        let zip = build_capsule_zip_bytes(
            1,
            101,
            202,
            1,
            &AgentIdentitySpec::default(),
            &SdlcSpec::default(),
            &WorkitemSpec::default(),
            &[],
            &[],
        )
        .unwrap();
        let capsule =
            mount_capsule_bytes(&zip, tmp.path(), 1, 101, 202, 1, None, None, None).unwrap();

        let provider = CliAgentProvider::from_adapter(std::sync::Arc::new(SubclassOverrideAdapter));
        assert!(provider.check_available().is_ok());

        let ctx = ProviderRunContext::new(202, 101, capsule);
        let (_tx, rx) = watch::channel(false);
        let mut events = Vec::new();
        let out = provider
            .execute(&ctx, rx, &mut |ev| events.push(ev))
            .await
            .unwrap();

        assert!(
            !events
                .iter()
                .any(|e| e.message.as_deref().unwrap_or("").contains("[noise]")),
            "overridden parse_output_line must filter [noise] lines"
        );
        assert!(
            events.iter().any(|e| {
                let msg = e.message.as_deref().unwrap_or("");
                msg.contains("[subclass-parsed]")
                    && msg.contains("SUBCLASS_PROMPT_STEP_1_1")
                    && msg.contains("inherited_and_overridden")
                    && msg.contains("202")
            }),
            "overridden format_step_prompt, prepare_step_env (with base dispatch_id), and parse_output_line must compose cleanly: {:?}",
            events
        );
        assert_eq!(out.handoff_proposal.next_owner, "HUMAN");
    }

    fn test_tempdir() -> tempfile::TempDir {
        let base = Path::new(env!("CARGO_MANIFEST_DIR"))
            .join("..")
            .join("..")
            .join("target")
            .join("test-tmp");
        fs::create_dir_all(&base).unwrap();
        tempfile::tempdir_in(base).unwrap()
    }

    #[tokio::test]
    async fn mock_provider_runs_sdlc_writes_summary_and_handoff_proposal() {
        let tmp = test_tempdir();
        let identity = AgentIdentitySpec {
            name: "Dev Agent".into(),
            role_code: "dev_agent".into(),
            ..Default::default()
        };
        let sdlc = SdlcSpec {
            sdlc_id: Some("600001".into()),
            workflow: Some("agent-internal-workflow".into()),
            current_step_id: Some("1".into()),
            stage_timing_enabled: None,
            steps: vec![
                SdlcStepSpec {
                    id: "1".into(),
                    name: "Scope".into(),
                    kind: "SCOPE".into(),
                    order: Some(1),
                    required: true,
                    instruction: Some("Check requirements".into()),
                    target: None,
                    target_type: None,
                    checklist: Vec::new(),
                    gate_policy: BTreeMap::new(),
                    timeout_seconds: None,
                    retry_budget: None,
                },
                SdlcStepSpec {
                    id: "2".into(),
                    name: "Handoff to Reviewer".into(),
                    kind: "HANDOFF".into(),
                    order: Some(2),
                    required: true,
                    instruction: None,
                    target: Some("reviewer".into()),
                    target_type: Some("AGENT".into()),
                    checklist: Vec::new(),
                    gate_policy: BTreeMap::new(),
                    timeout_seconds: None,
                    retry_budget: None,
                },
            ],
            output_contract: BTreeMap::new(),
        };
        let workitem = WorkitemSpec {
            id: "500001".into(),
            title: "Deterministic Mock SDLC".into(),
            description: "Run all steps".into(),
            work_type: Some("FEATURE".into()),
            status: None,
        };
        let zip = build_capsule_zip_bytes(
            100001,
            500001,
            300001,
            1,
            &identity,
            &sdlc,
            &workitem,
            &[],
            &[],
        )
        .unwrap();
        let capsule =
            mount_capsule_bytes(&zip, tmp.path(), 100001, 500001, 300001, 1, None, None, None)
                .unwrap();

        let provider = create_provider(ProviderKind::Mock);
        assert!(provider.check_available().is_ok());

        let ctx = ProviderRunContext::new(300001, 500001, capsule.clone());
        let (_tx, rx) = watch::channel(false);
        let mut events = Vec::new();
        let out = provider
            .execute(&ctx, rx, &mut |ev| events.push(ev))
            .await
            .unwrap();

        // 2 steps * 3 events (step.started, agent.progress, step.completed) = 6 events
        assert_eq!(events.len(), 6);
        assert_eq!(events[0].event_type, "step.started");
        assert_eq!(events[1].event_type, "agent.progress");
        assert_eq!(events[2].event_type, "step.completed");

        let summary_md = fs::read_to_string(capsule.deliverables_dir.join("summary.md")).unwrap();
        assert!(summary_md.contains("Deterministic Mock SDLC"));
        assert!(summary_md.contains("Handoff to Reviewer"));

        assert_eq!(out.handoff_proposal.next_owner, "reviewer");
        assert_eq!(out.handoff_proposal.to_type, "AGENT");
        assert!(out.handoff_proposal_path.is_file());
    }

    #[tokio::test]
    async fn cli_provider_streams_stdout_lines_into_runtime_events() {
        let tmp = test_tempdir();
        let zip = build_capsule_zip_bytes(
            1,
            10,
            20,
            1,
            &AgentIdentitySpec::default(),
            &SdlcSpec::default(),
            &WorkitemSpec::default(),
            &[],
            &[],
        )
        .unwrap();
        let capsule = mount_capsule_bytes(&zip, tmp.path(), 1, 10, 20, 1, None, None, None).unwrap();

        let cli = if cfg!(windows) {
            CliAgentProvider::with_binary_override(
                ProviderKind::Claude,
                "cmd.exe",
                vec!["/C".into(), "echo analyzing codebase & echo writing patch".into()],
            )
        } else {
            CliAgentProvider::with_binary_override(
                ProviderKind::Claude,
                "sh",
                vec!["-c".into(), "echo analyzing codebase; echo writing patch".into()],
            )
        };

        let ctx = ProviderRunContext::new(20, 10, capsule);
        let (_tx, rx) = watch::channel(false);
        let mut events = Vec::new();
        let out = cli.execute(&ctx, rx, &mut |ev| events.push(ev)).await.unwrap();

        assert!(events.iter().any(|e| e.event_type == "agent.progress"
            && e.message.as_deref().unwrap_or("").contains("analyzing codebase")));
        assert_eq!(out.handoff_proposal.next_owner, "HUMAN");
        assert_eq!(out.handoff_proposal.to_type, "HUMAN");
    }
}
