use crate::callbacks::{
    scan_deliverables, upload_debug_log, upload_pending_deliverables, DeliverableUploadError,
    PendingDeliverableFile,
};
use crate::local::{
    daemon_meta_dir, project_bound_repositories, RepoProjectionCleanupGuard,
};
use crate::outbox::{AckOutcome, DurableOutbox};
use crate::{DaemonConfig, DaemonError, DaemonRuntimeOptions};
use squadforge_capsule::download_and_mount_capsule;
use squadforge_protocol::{DebugLogDirective, ExpectedDeliverable, WsFrame};
use squadforge_providers::{
    create_provider, run_conversation_turn, ProviderError, ProviderRunContext,
};
use squadforge_sandbox::{BoundedLogCapture, DEFAULT_MAX_DEBUG_LOG_BYTES};
use chrono::Utc;
use futures_util::{SinkExt, StreamExt};
use sha2::{Digest, Sha256};
use std::collections::{BTreeMap, HashMap, HashSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::{Command as StdCommand, Stdio};
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::{Arc, Mutex};
use tokio::sync::{mpsc, watch, Notify, Semaphore};
use tokio_tungstenite::connect_async;
use tokio_tungstenite::tungstenite::protocol::frame::coding::CloseCode;
use tokio_tungstenite::tungstenite::Message;
use url::Url;

static RESULT_SEQ_COUNTER: AtomicU64 = AtomicU64::new(1);

fn generate_result_uuid(executor_id: i64, dispatch_id: i64, started_at: &str) -> String {
    let seq = RESULT_SEQ_COUNTER.fetch_add(1, Ordering::Relaxed);
    let mut hasher = Sha256::new();
    hasher.update(
        format!(
            "squadforge-result-v2:{executor_id}:{dispatch_id}:{started_at}:{seq}:{}",
            Utc::now().timestamp_nanos_opt().unwrap_or(0)
        )
        .as_bytes(),
    );
    let digest = hasher.finalize();
    let mut b = [0u8; 16];
    b.copy_from_slice(&digest[..16]);
    // Set RFC 4122 version 4 and variant bits so length == 36 and format is canonical UUID.
    b[6] = (b[6] & 0x0f) | 0x40;
    b[8] = (b[8] & 0x3f) | 0x80;
    format!(
        "{:02x}{:02x}{:02x}{:02x}-{:02x}{:02x}-{:02x}{:02x}-{:02x}{:02x}-{:02x}{:02x}{:02x}{:02x}{:02x}{:02x}",
        b[0], b[1], b[2], b[3], b[4], b[5], b[6], b[7], b[8], b[9], b[10], b[11], b[12], b[13], b[14], b[15]
    )
}

pub fn resolve_hostname() -> String {
    std::env::var("HOSTNAME")
        .or_else(|_| std::env::var("COMPUTERNAME"))
        .ok()
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty())
        .unwrap_or_else(|| "squadforge-executor".to_string())
}

/// Builds `/ws/executor?executorId=<id>&token=<token>&maxConcurrentDispatches=<max_tasks>&hostname=<host>`.
pub fn build_ws_connect_url(
    raw_url: &str,
    executor_id: i64,
    token: &str,
    max_tasks: u32,
    hostname: &str,
) -> Result<String, DaemonError> {
    let normalized = if let Some(rest) = raw_url.strip_prefix("http://") {
        format!("ws://{rest}")
    } else if let Some(rest) = raw_url.strip_prefix("https://") {
        format!("wss://{rest}")
    } else {
        raw_url.to_string()
    };

    let mut parsed = Url::parse(&normalized)
        .map_err(|e| DaemonError::Protocol(format!("invalid server_ws_url '{raw_url}': {e}")))?;
    if parsed.path().is_empty() || parsed.path() == "/" {
        parsed.set_path("/ws/executor");
    }

    let existing_pairs: Vec<(String, String)> = parsed
        .query_pairs()
        .filter(|(k, _)| {
            !matches!(
                k.as_ref(),
                "executorId" | "token" | "maxConcurrentDispatches" | "hostname"
            )
        })
        .map(|(k, v)| (k.into_owned(), v.into_owned()))
        .collect();

    {
        let mut qp = parsed.query_pairs_mut();
        qp.clear();
        for (k, v) in existing_pairs {
            qp.append_pair(&k, &v);
        }
        qp.append_pair("executorId", &executor_id.to_string());
        qp.append_pair("token", token);
        qp.append_pair("maxConcurrentDispatches", &max_tasks.to_string());
        qp.append_pair("hostname", hostname);
    }

    Ok(parsed.to_string())
}

/// Derives the HTTP/HTTPS base URL from `server_ws_url` for `/api/daemon/...` callbacks.
pub fn derive_http_base_url(server_ws_url: &str) -> Result<String, DaemonError> {
    let mut parsed = Url::parse(server_ws_url)
        .map_err(|e| DaemonError::Protocol(format!("invalid server_ws_url '{server_ws_url}': {e}")))?;
    match parsed.scheme() {
        "ws" => {
            let _ = parsed.set_scheme("http");
        }
        "wss" => {
            let _ = parsed.set_scheme("https");
        }
        "http" | "https" => {}
        other => {
            return Err(DaemonError::Protocol(format!(
                "unsupported URL scheme: {other}"
            )));
        }
    }
    parsed.set_query(None);
    parsed.set_fragment(None);

    let clean_path = parsed
        .path()
        .trim_end_matches('/')
        .strip_suffix("/ws/executor")
        .unwrap_or_else(|| parsed.path().trim_end_matches('/'))
        .to_string();
    parsed.set_path(&clean_path);

    Ok(parsed.to_string().trim_end_matches('/').to_string())
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum SessionHealth {
    Open,
    ClosedBusy1013,
    ClosedOther,
    SelfRestartExit,
}

enum OutboundCmd {
    Transient(WsFrame),
    FlushOutbox,
    TerminateAfterFrame(WsFrame),
}

struct ActiveDispatchHandle {
    cancel_tx: watch::Sender<bool>,
    capsule_root: Option<PathBuf>,
    guidance: Vec<String>,
}

struct SharedRuntimeState {
    config: DaemonConfig,
    options: DaemonRuntimeOptions,
    http_base: String,
    http_client: reqwest::Client,
    outbox: Arc<DurableOutbox>,
    semaphore: Arc<Semaphore>,
    started_at: String,
    active_dispatches: Mutex<HashMap<i64, ActiveDispatchHandle>>,
    active_conversations: Mutex<HashMap<i64, watch::Sender<bool>>>,
    session_tx: Mutex<Option<mpsc::UnboundedSender<OutboundCmd>>>,
    ack_notify: Arc<Notify>,
    saw_explicit_ack: AtomicBool,
    self_terminating: AtomicBool,
}

impl SharedRuntimeState {
    fn send_transient(&self, frame: WsFrame) {
        if let Some(tx) = self.session_tx.lock().unwrap().as_ref() {
            let _ = tx.send(OutboundCmd::Transient(frame));
        }
    }

    fn send_and_terminate(&self, frame: WsFrame) {
        self.self_terminating.store(true, Ordering::SeqCst);
        if let Some(tx) = self.session_tx.lock().unwrap().as_ref() {
            let _ = tx.send(OutboundCmd::TerminateAfterFrame(frame));
        }
    }

    fn enqueue_terminal(&self, dispatch_id: i64, frame: WsFrame) -> Result<(), DaemonError> {
        self.enqueue_terminal_with_deliverables(dispatch_id, 0, frame, Vec::new())
    }

    fn enqueue_terminal_with_deliverables(
        &self,
        dispatch_id: i64,
        workitem_id: i64,
        frame: WsFrame,
        pending_deliverables: Vec<PendingDeliverableFile>,
    ) -> Result<(), DaemonError> {
        self.outbox
            .enqueue_with_deliverables(dispatch_id, workitem_id, frame, pending_deliverables)?;
        if let Some(tx) = self.session_tx.lock().unwrap().as_ref() {
            let _ = tx.send(OutboundCmd::FlushOutbox);
        }
        Ok(())
    }

    fn running_dispatch_ids(&self) -> Vec<i64> {
        let mut ids: Vec<i64> = self
            .active_dispatches
            .lock()
            .unwrap()
            .keys()
            .copied()
            .collect();
        ids.sort_unstable();
        ids
    }

    fn resolved_upgrade_bin_dir(&self) -> Option<PathBuf> {
        self.options
            .upgrade_bin_dir
            .clone()
            .or_else(|| {
                std::env::var("SQUADFORGE_UPGRADE_BIN_DIR")
                    .ok()
                    .map(|s| s.trim().to_string())
                    .filter(|s| !s.is_empty())
                    .map(PathBuf::from)
            })
            .filter(|p| p.is_dir())
    }

    fn build_heartbeat(&self) -> WsFrame {
        let restart_supported = self.options.enable_process_respawn;
        let upgrade_supported =
            self.options.enable_process_respawn && self.resolved_upgrade_bin_dir().is_some();
        WsFrame::heartbeat_with_capabilities(
            self.config.executor_id,
            Some(self.effective_version()),
            self.options.model.clone(),
            Some(self.started_at.clone()),
            self.running_dispatch_ids(),
            restart_supported,
            upgrade_supported,
        )
    }

    fn effective_version(&self) -> String {
        self.options
            .reported_version_override
            .clone()
            .or_else(|| {
                std::env::var("SQUADFORGE_REPORTED_VERSION")
                    .ok()
                    .filter(|v| !v.trim().is_empty())
            })
            .unwrap_or_else(|| env!("CARGO_PKG_VERSION").to_string())
    }
}

fn locate_staged_upgrade_binary(bin_dir: &Path, target_version: &str) -> Result<PathBuf, String> {
    let clean_ver = target_version.trim();
    if clean_ver.is_empty()
        || clean_ver.contains('/')
        || clean_ver.contains('\\')
        || clean_ver.contains("..")
    {
        return Err(format!("invalid target version '{target_version}'"));
    }
    let candidates = if cfg!(windows) {
        vec![
            bin_dir.join(format!("squadforge-{clean_ver}.exe")),
            bin_dir.join(clean_ver).join("squadforge.exe"),
        ]
    } else {
        vec![
            bin_dir.join(format!("squadforge-{clean_ver}")),
            bin_dir.join(clean_ver).join("squadforge"),
        ]
    };

    for cand in candidates {
        if cand.is_file() {
            let out = StdCommand::new(&cand)
                .arg("--version")
                .stdout(Stdio::piped())
                .stderr(Stdio::piped())
                .output()
                .map_err(|e| format!("failed probing staged binary {}: {e}", cand.display()))?;
            if !out.status.success() {
                return Err(format!(
                    "staged binary {} exited with status {}",
                    cand.display(),
                    out.status
                ));
            }
            let ver_out = String::from_utf8_lossy(&out.stdout);
            if !ver_out.contains(clean_ver) {
                // Allow SQUADFORGE_REPORTED_VERSION propagation for identical compiled binaries in controlled rollouts
                // only when explicitly marked with `.verified` manifest, otherwise require matching `--version` output.
                let marker = cand.with_extension("verified");
                if !marker.is_file() {
                    return Err(format!(
                        "staged binary version mismatch: expected '{clean_ver}', got '{}'",
                        ver_out.trim()
                    ));
                }
            }
            return Ok(cand);
        }
    }

    Err(format!(
        "staged binary for version '{clean_ver}' not found in {}",
        bin_dir.display()
    ))
}

fn record_upgrade_audit_log(
    workspace_root: &Path,
    request_id: &str,
    from_version: &str,
    target_version: &str,
    outcome: &str,
    detail: Option<&str>,
) {
    let dir = workspace_root.join(".squadforge");
    if fs::create_dir_all(&dir).is_err() {
        return;
    }
    let entry = serde_json::json!({
        "timestamp": Utc::now().to_rfc3339(),
        "requestId": request_id,
        "fromVersion": from_version,
        "targetVersion": target_version,
        "outcome": outcome,
        "detail": detail,
    });
    if let Ok(mut f) = fs::OpenOptions::new()
        .create(true)
        .append(true)
        .open(dir.join("upgrade-history.jsonl"))
    {
        use std::io::Write;
        let _ = writeln!(f, "{entry}");
    }
}

fn spawn_replacement_daemon(
    exe_override: Option<&Path>,
    target_version_env: Option<&str>,
) -> Result<u32, String> {
    let exe = match exe_override {
        Some(p) => p.to_path_buf(),
        None => std::env::current_exe().map_err(|e| format!("resolve current_exe failed: {e}"))?,
    };
    let args: Vec<_> = std::env::args_os().skip(1).collect();
    let mut cmd = StdCommand::new(&exe);
    cmd.args(args)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    if let Some(ver) = target_version_env {
        cmd.env("SQUADFORGE_REPORTED_VERSION", ver);
    }
    let child = cmd
        .spawn()
        .map_err(|e| format!("spawn replacement process {} failed: {e}", exe.display()))?;
    Ok(child.id())
}

#[allow(clippy::too_many_arguments)]
async fn execute_ws_dispatch(
    state: Arc<SharedRuntimeState>,
    dispatch_id: i64,
    tenant_id: i64,
    workitem_id: i64,
    attempt: i32,
    download_url: String,
    md5: String,
    size: u64,
    checksum: Option<String>,
    debug_log_directive: Option<DebugLogDirective>,
    env_vars: Option<BTreeMap<String, String>>,
    dispatch_mcp_token: Option<String>,
    cancel_rx: watch::Receiver<bool>,
) {
    let _active_cleanup = ActiveDispatchCleanupGuard {
        state: Arc::clone(&state),
        dispatch_id,
    };

    let _permit = match state.semaphore.clone().acquire_owned().await {
        Ok(p) => p,
        Err(_) => return,
    };

    let debug_enabled = debug_log_directive
        .as_ref()
        .map(|d| d.enabled)
        .unwrap_or(false);
    let max_log_bytes = debug_log_directive
        .as_ref()
        .map(|d| d.max_bytes)
        .filter(|&b| b > 0)
        .unwrap_or(DEFAULT_MAX_DEBUG_LOG_BYTES)
        .min(DEFAULT_MAX_DEBUG_LOG_BYTES);

    let mounted = match download_and_mount_capsule(
        &state.http_client,
        &download_url,
        &state.config.workspace_root,
        tenant_id,
        workitem_id,
        dispatch_id,
        attempt,
        if size > 0 { Some(size) } else { None },
        if md5.is_empty() {
            None
        } else {
            Some(md5.as_str())
        },
        checksum.as_deref(),
    )
    .await
    {
        Ok(c) => c,
        Err(err) => {
            let mut capture = BoundedLogCapture::new(max_log_bytes);
            capture.append_line(&format!("capsule download/mount failed: {err}"));
            let captured = capture.finalize();
            let debug_report = if debug_enabled {
                Some(
                    upload_debug_log(
                        &state.http_client,
                        &state.http_base,
                        dispatch_id,
                        "executor",
                        &state.config.executor_token,
                        false,
                        &captured,
                    )
                    .await,
                )
            } else {
                None
            };
            let _ = state.enqueue_terminal(
                dispatch_id,
                WsFrame::TaskResult {
                    dispatch_id,
                    success: false,
                    result_summary: String::new(),
                    error: format!("capsule failure: {err}"),
                    debug_log: debug_report,
                    result_protocol_version: Some(2),
                    result_id: Some(generate_result_uuid(
                        state.config.executor_id,
                        dispatch_id,
                        &state.started_at,
                    )),
                    expected_deliverables: None,
                },
            );
            return;
        }
    };

    {
        let mut guard = state.active_dispatches.lock().unwrap();
        if let Some(active) = guard.get_mut(&dispatch_id) {
            active.capsule_root = Some(mounted.capsule_root.clone());
            if !active.guidance.is_empty() {
                let guidance_file = mounted.capsule_root.join("interaction-guidance.md");
                let joined = active.guidance.join("\n\n---\n\n");
                let _ = fs::write(guidance_file, joined);
            }
        }
    }

    let _projection_cleanup = RepoProjectionCleanupGuard::new(mounted.capsule_root.clone());
    let projected = match project_bound_repositories(&state.config.workspace_root, &mounted) {
        Ok(p) => p,
        Err(err) => {
            let _ = state.enqueue_terminal(
                dispatch_id,
                WsFrame::TaskResult {
                    dispatch_id,
                    success: false,
                    result_summary: String::new(),
                    error: format!("repository projection failure: {err}"),
                    debug_log: None,
                    result_protocol_version: Some(2),
                    result_id: Some(generate_result_uuid(
                        state.config.executor_id,
                        dispatch_id,
                        &state.started_at,
                    )),
                    expected_deliverables: None,
                },
            );
            return;
        }
    };

    let mut merged_env = squadforge_sandbox::sanitize_untrusted_env_map(env_vars.unwrap_or_default());
    if let Some(tok) = dispatch_mcp_token {
        merged_env.insert("SQUADFORGE_MCP_TOKEN".to_string(), tok.clone());
        merged_env.insert("AUTOWONDER_MCP_TOKEN".to_string(), tok);
    }

    let provider = create_provider(state.config.provider);
    let mut run_ctx = ProviderRunContext::new(dispatch_id, workitem_id, mounted.clone());
    run_ctx.model = state.options.model.clone();
    run_ctx.reasoning_effort = state.options.reasoning_effort.clone();
    run_ctx.context_window = state.config.context_window;
    run_ctx.max_log_bytes = max_log_bytes;
    run_ctx.env = merged_env;

    if let Some(first_link) = projected.first() {
        if first_link.exists() {
            run_ctx.working_dir = first_link.clone();
        }
    }

    let state_for_progress = Arc::clone(&state);
    let exec_result = provider
        .execute(&run_ctx, cancel_rx, &mut |runtime_ev| {
            state_for_progress.send_transient(runtime_ev.to_ws_progress(dispatch_id));
        })
        .await;

    match exec_result {
        Ok(output) => {
            let mut pending_files = match scan_deliverables(&mounted) {
                Ok(files) => files,
                Err(scan_err) => {
                    let _ = state.enqueue_terminal(
                        dispatch_id,
                        WsFrame::TaskResult {
                            dispatch_id,
                            success: false,
                            result_summary: String::new(),
                            error: scan_err.to_string(),
                            debug_log: None,
                            result_protocol_version: Some(2),
                            result_id: Some(generate_result_uuid(
                                state.config.executor_id,
                                dispatch_id,
                                &state.started_at,
                            )),
                            expected_deliverables: None,
                        },
                    );
                    return;
                }
            };

            let expected_deliverables: Vec<ExpectedDeliverable> =
                pending_files.iter().map(|p| p.to_expected()).collect();

            // Upload deliverables right inside the worker task so the main WebSocket select! loop
            // (heartbeats, ACKs, inbound frames) is not stalled by slow HTTP uploads.
            // If a transient network error occurs, retain `remaining` in DurableOutbox for reconnect replay.
            if !pending_files.is_empty() {
                match upload_pending_deliverables(
                    &state.http_client,
                    &state.http_base,
                    dispatch_id,
                    workitem_id,
                    &state.config.executor_token,
                    &pending_files,
                )
                .await
                {
                    Ok(art_frames) => {
                        for af in art_frames {
                            state.send_transient(af);
                        }
                        pending_files.clear();
                    }
                    Err(DeliverableUploadError::UploadFailed {
                        uploaded_frames,
                        remaining,
                        retryable,
                        reason,
                    }) => {
                        for af in uploaded_frames {
                            state.send_transient(af);
                        }
                        if !retryable {
                            let _ = state.enqueue_terminal(
                                dispatch_id,
                                WsFrame::TaskResult {
                                    dispatch_id,
                                    success: false,
                                    result_summary: String::new(),
                                    error: format!("deliverable upload rejected: {reason}"),
                                    debug_log: None,
                                    result_protocol_version: Some(2),
                                    result_id: Some(generate_result_uuid(
                                        state.config.executor_id,
                                        dispatch_id,
                                        &state.started_at,
                                    )),
                                    expected_deliverables: None,
                                },
                            );
                            return;
                        }
                        pending_files = remaining;
                    }
                    Err(_) => {}
                }
            }

            let debug_report = if debug_enabled {
                Some(
                    upload_debug_log(
                        &state.http_client,
                        &state.http_base,
                        dispatch_id,
                        &mounted.identity.role_code,
                        &state.config.executor_token,
                        true,
                        &output.debug_log,
                    )
                    .await,
                )
            } else {
                None
            };

            // Enqueue TASK_RESULT (gated on `pending_files` upload!) + TASK_HANDOFF into DurableOutbox.
            // `FlushOutbox` will NOT send `TASK_RESULT(success=true)` or `TASK_HANDOFF` until all
            // `pending_files` have been uploaded and received per-file `ACCEPTED` server receipts!
            let result_id =
                generate_result_uuid(state.config.executor_id, dispatch_id, &state.started_at);
            let _ = state.enqueue_terminal_with_deliverables(
                dispatch_id,
                workitem_id,
                WsFrame::TaskResult {
                    dispatch_id,
                    success: true,
                    result_summary: output.result_summary,
                    error: String::new(),
                    debug_log: debug_report,
                    result_protocol_version: Some(2),
                    result_id: Some(result_id),
                    expected_deliverables: Some(expected_deliverables),
                },
                pending_files,
            );
            let handoff_frame = output.handoff_proposal.to_ws_frame(dispatch_id, workitem_id);
            let _ = state.enqueue_terminal(dispatch_id, handoff_frame);
        }
        Err(err) => {
            let err_msg = err.to_string();
            let (is_paused, captured_log) = match err {
                ProviderError::Cancelled { debug_log } => (true, debug_log),
                ProviderError::StepFailed { debug_log, .. }
                | ProviderError::StepTimedOut { debug_log, .. } => (false, debug_log),
                other => {
                    let mut c = BoundedLogCapture::new(max_log_bytes);
                    c.append_line(&other.to_string());
                    (false, c.finalize())
                }
            };

            if is_paused {
                state.send_transient(WsFrame::TaskPaused {
                    dispatch_id,
                    checkpoint_seq: 1,
                    checkpoint_sha256: None,
                });
                return;
            }

            let debug_report = if debug_enabled {
                Some(
                    upload_debug_log(
                        &state.http_client,
                        &state.http_base,
                        dispatch_id,
                        &mounted.identity.role_code,
                        &state.config.executor_token,
                        false,
                        &captured_log,
                    )
                    .await,
                )
            } else {
                None
            };

            let _ = state.enqueue_terminal(
                dispatch_id,
                WsFrame::TaskResult {
                    dispatch_id,
                    success: false,
                    result_summary: String::new(),
                    error: err_msg,
                    debug_log: debug_report,
                    result_protocol_version: Some(2),
                    result_id: Some(generate_result_uuid(
                        state.config.executor_id,
                        dispatch_id,
                        &state.started_at,
                    )),
                    expected_deliverables: None,
                },
            );
        }
    }
}

fn handle_inbound_ws_frame(state: &Arc<SharedRuntimeState>, frame: WsFrame) {
    match frame {
        WsFrame::TaskDispatch {
            dispatch_id,
            tenant_id,
            workitem_id,
            attempt,
            download_url,
            md5,
            size,
            checksum,
            debug_log,
            environment_variables,
            dispatch_mcp_token,
            ..
        } => {
            if state.self_terminating.load(Ordering::SeqCst) {
                state.send_transient(WsFrame::TaskBusy {
                    dispatch_id,
                    reason: Some("executor_restarting".to_string()),
                });
                return;
            }

            let cancel_rx = {
                let mut guard = state.active_dispatches.lock().unwrap();
                if guard.contains_key(&dispatch_id) {
                    state.send_transient(WsFrame::TaskAck { dispatch_id });
                    return;
                }
                if guard.len() >= state.config.max_tasks as usize
                    && state.semaphore.available_permits() == 0
                {
                    state.send_transient(WsFrame::TaskBusy {
                        dispatch_id,
                        reason: Some("max_concurrent_dispatches_reached".to_string()),
                    });
                    return;
                }
                let (cancel_tx, cancel_rx) = watch::channel(false);
                guard.insert(
                    dispatch_id,
                    ActiveDispatchHandle {
                        cancel_tx,
                        capsule_root: None,
                        guidance: Vec::new(),
                    },
                );
                state.send_transient(WsFrame::TaskAck { dispatch_id });
                cancel_rx
            };

            let state_clone = Arc::clone(state);
            tokio::spawn(execute_ws_dispatch(
                state_clone,
                dispatch_id,
                tenant_id,
                workitem_id,
                attempt,
                download_url,
                md5,
                size,
                checksum,
                debug_log,
                environment_variables,
                dispatch_mcp_token,
                cancel_rx,
            ));
        }
        WsFrame::TaskResultAck { .. } | WsFrame::TaskHandoffResult { .. } => {
            if let Ok(outcome) = state.outbox.acknowledge_outcome(&frame) {
                if outcome != AckOutcome::Ignored {
                    state.saw_explicit_ack.store(true, Ordering::SeqCst);
                    state.ack_notify.notify_waiters();
                }
            }
        }
        WsFrame::TaskGuidance {
            guidance_id,
            dispatch_id,
            content,
            ..
        } => {
            let mut capsule_dir_opt = None;
            {
                let mut guard = state.active_dispatches.lock().unwrap();
                if let Some(active) = guard.get_mut(&dispatch_id) {
                    active.guidance.push(content.clone());
                    capsule_dir_opt = active.capsule_root.clone();
                }
            }
            if let Some(cdir) = capsule_dir_opt {
                let guidance_file = cdir.join("interaction-guidance.md");
                let existing = fs::read_to_string(&guidance_file).unwrap_or_default();
                let updated = format!("{existing}\n## Guidance #{guidance_id}\n{content}\n");
                let _ = fs::write(guidance_file, updated);
            }
            state.send_transient(WsFrame::TaskGuidanceAck {
                guidance_id,
                dispatch_id,
                status: "APPLIED".to_string(),
                error: None,
                reply_markdown: Some("Guidance recorded by executor".to_string()),
            });
        }
        WsFrame::TaskPause { dispatch_id, .. } => {
            let signalled = {
                let guard = state.active_dispatches.lock().unwrap();
                if let Some(active) = guard.get(&dispatch_id) {
                    let _ = active.cancel_tx.send(true);
                    true
                } else {
                    false
                }
            };
            if !signalled {
                state.send_transient(WsFrame::TaskPauseFailed {
                    dispatch_id,
                    error: "dispatch not active on executor".to_string(),
                });
            }
        }
        WsFrame::ExecutorRestart {
            request_id,
            restart_mode,
            ..
        } => {
            if !state.options.enable_process_respawn {
                state.send_transient(WsFrame::ExecutorRestartResult {
                    request_id,
                    status: "FAILED".to_string(),
                    message: Some(
                        "process respawn is disabled in current embedded runtime".to_string(),
                    ),
                });
                return;
            }
            let busy = !state.running_dispatch_ids().is_empty();
            if busy
                && restart_mode
                    .as_deref()
                    .map(|m| m.eq_ignore_ascii_case("WHEN_IDLE"))
                    .unwrap_or(false)
            {
                state.send_transient(WsFrame::ExecutorRestartResult {
                    request_id,
                    status: "DEFERRED".to_string(),
                    message: Some("executor busy; restart deferred until idle".to_string()),
                });
                return;
            }
            match spawn_replacement_daemon(None, None) {
                Ok(new_pid) => {
                    state.send_and_terminate(WsFrame::ExecutorRestartResult {
                        request_id,
                        status: "RESTARTING".to_string(),
                        message: Some(format!("Spawned replacement daemon pid={new_pid}")),
                    });
                }
                Err(err) => {
                    state.send_transient(WsFrame::ExecutorRestartResult {
                        request_id,
                        status: "FAILED".to_string(),
                        message: Some(err),
                    });
                }
            }
        }
        WsFrame::ExecutorUpgrade {
            request_id,
            target_version,
            ..
        } => {
            let current_ver = state.effective_version();
            if target_version.trim() == current_ver {
                record_upgrade_audit_log(
                    &state.config.workspace_root,
                    &request_id,
                    &current_ver,
                    target_version.trim(),
                    "ALREADY_AT_TARGET",
                    None,
                );
                state.send_transient(WsFrame::ExecutorUpgradeResult {
                    request_id,
                    status: "SUCCESS".to_string(),
                    phase: Some("success".to_string()),
                    version: Some(current_ver.clone()),
                    current_version: Some(current_ver),
                    terminal: Some(true),
                    error: None,
                });
                return;
            }
            if !state.options.enable_process_respawn {
                let reason = "process respawn disabled in current runtime".to_string();
                record_upgrade_audit_log(
                    &state.config.workspace_root,
                    &request_id,
                    &current_ver,
                    target_version.trim(),
                    "ROLLBACK_KEPT_CURRENT",
                    Some(&reason),
                );
                state.send_transient(WsFrame::ExecutorUpgradeResult {
                    request_id,
                    status: "FAILED".to_string(),
                    phase: Some("failed".to_string()),
                    version: Some(current_ver.clone()),
                    current_version: Some(current_ver),
                    terminal: Some(true),
                    error: Some(reason),
                });
                return;
            }
            let Some(bin_dir) = state.resolved_upgrade_bin_dir() else {
                let reason =
                    "native binary online self-upgrade not configured (SQUADFORGE_UPGRADE_BIN_DIR unset)"
                        .to_string();
                record_upgrade_audit_log(
                    &state.config.workspace_root,
                    &request_id,
                    &current_ver,
                    target_version.trim(),
                    "ROLLBACK_KEPT_CURRENT",
                    Some(&reason),
                );
                state.send_transient(WsFrame::ExecutorUpgradeResult {
                    request_id,
                    status: "FAILED".to_string(),
                    phase: Some("failed".to_string()),
                    version: Some(current_ver.clone()),
                    current_version: Some(current_ver),
                    terminal: Some(true),
                    error: Some(reason),
                });
                return;
            };
            match locate_staged_upgrade_binary(&bin_dir, &target_version) {
                Ok(staged_exe) => {
                    match spawn_replacement_daemon(Some(&staged_exe), Some(target_version.trim())) {
                        Ok(new_pid) => {
                            record_upgrade_audit_log(
                                &state.config.workspace_root,
                                &request_id,
                                &current_ver,
                                target_version.trim(),
                                &format!("SPAWNED_TARGET_PID_{new_pid}"),
                                None,
                            );
                            state.send_and_terminate(WsFrame::ExecutorUpgradeResult {
                                request_id,
                                status: "UPGRADING".to_string(),
                                phase: Some("applying".to_string()),
                                version: Some(current_ver.clone()),
                                current_version: Some(current_ver),
                                terminal: Some(false),
                                error: None,
                            });
                        }
                        Err(spawn_err) => {
                            let rollback_msg =
                                format!("rolled back to {current_ver}: {spawn_err}");
                            record_upgrade_audit_log(
                                &state.config.workspace_root,
                                &request_id,
                                &current_ver,
                                target_version.trim(),
                                "ROLLBACK_KEPT_CURRENT",
                                Some(&rollback_msg),
                            );
                            state.send_transient(WsFrame::ExecutorUpgradeResult {
                                request_id,
                                status: "FAILED".to_string(),
                                phase: Some("failed".to_string()),
                                version: Some(current_ver.clone()),
                                current_version: Some(current_ver),
                                terminal: Some(true),
                                error: Some(rollback_msg),
                            });
                        }
                    }
                }
                Err(verify_err) => {
                    let rollback_msg = format!("rolled back to {current_ver}: {verify_err}");
                    record_upgrade_audit_log(
                        &state.config.workspace_root,
                        &request_id,
                        &current_ver,
                        target_version.trim(),
                        "ROLLBACK_KEPT_CURRENT",
                        Some(&rollback_msg),
                    );
                    state.send_transient(WsFrame::ExecutorUpgradeResult {
                        request_id,
                        status: "FAILED".to_string(),
                        phase: Some("failed".to_string()),
                        version: Some(current_ver.clone()),
                        current_version: Some(current_ver),
                        terminal: Some(true),
                        error: Some(rollback_msg),
                    });
                }
            }
        }
        WsFrame::ConversationCommandsProbe {
            conversation_id, ..
        } => {
            state.send_transient(WsFrame::ConversationCommandsResult {
                conversation_id,
                status: "SUCCEEDED".to_string(),
                commands: Some("[]".to_string()),
                error: None,
            });
        }
        WsFrame::ConversationTurnCancel { turn_id, .. } => {
            if let Some(cancel_tx) = state.active_conversations.lock().unwrap().get(&turn_id) {
                let _ = cancel_tx.send(true);
            }
        }
        WsFrame::ConversationTurn {
            conversation_id,
            turn_id,
            dispatch_attempt,
            conversation_delivery_protocol_version,
            content,
            system_prompt,
            mcp_token,
            environment_variables,
            ..
        } => {
            let (cancel_tx, cancel_rx) = watch::channel(false);
            state
                .active_conversations
                .lock()
                .unwrap()
                .insert(turn_id, cancel_tx);

            let state_clone = Arc::clone(state);
            tokio::spawn(async move {
                let conv_dir = state_clone
                    .config
                    .workspace_root
                    .join(".conversations")
                    .join(conversation_id.to_string())
                    .join(turn_id.to_string());
                let repos_dir = state_clone.config.workspace_root.join("repos");
                let mut merged_env = squadforge_sandbox::sanitize_untrusted_env_map(
                    environment_variables.unwrap_or_default(),
                );
                let mcp_url = format!("{}/api/mcp", state_clone.http_base);
                merged_env.insert("SQUADFORGE_MCP_URL".to_string(), mcp_url.clone());
                merged_env.insert("AUTOWONDER_MCP_URL".to_string(), mcp_url);
                if let Some(tok) = mcp_token {
                    merged_env.insert("SQUADFORGE_MCP_TOKEN".to_string(), tok.clone());
                    merged_env.insert("AUTOWONDER_MCP_TOKEN".to_string(), tok);
                }

                let res = run_conversation_turn(
                    state_clone.config.provider,
                    &conv_dir,
                    if repos_dir.is_dir() {
                        Some(repos_dir.as_path())
                    } else {
                        None
                    },
                    &system_prompt,
                    &content,
                    state_clone.options.model.as_deref(),
                    state_clone.options.reasoning_effort.as_deref(),
                    merged_env,
                    cancel_rx,
                )
                .await;

                state_clone
                    .active_conversations
                    .lock()
                    .unwrap()
                    .remove(&turn_id);

                let ack_frame = match res {
                    Ok(out) if out.cancelled => WsFrame::ConversationTurnAck {
                        conversation_id,
                        turn_id,
                        dispatch_attempt,
                        conversation_delivery_protocol_version,
                        status: "CANCELED".to_string(),
                        error: None,
                        reply_markdown: None,
                        session_id: None,
                    },
                    Ok(out) => WsFrame::ConversationTurnAck {
                        conversation_id,
                        turn_id,
                        dispatch_attempt,
                        conversation_delivery_protocol_version,
                        status: "SUCCESS".to_string(),
                        error: None,
                        reply_markdown: Some(out.reply_markdown),
                        session_id: None,
                    },
                    Err(err_msg) => WsFrame::ConversationTurnAck {
                        conversation_id,
                        turn_id,
                        dispatch_attempt,
                        conversation_delivery_protocol_version,
                        status: "FAILED".to_string(),
                        error: Some(err_msg),
                        reply_markdown: None,
                        session_id: None,
                    },
                };
                state_clone.send_transient(ack_frame);
            });
        }
        _ => {}
    }
}

async fn serve_single_session(
    ws_url: &str,
    state: Arc<SharedRuntimeState>,
    mut shutdown_rx: watch::Receiver<bool>,
) -> Result<SessionHealth, DaemonError> {
    let (ws_stream, _) = connect_async(ws_url)
        .await
        .map_err(|e| DaemonError::WebSocket(e.to_string()))?;
    let (mut ws_sink, mut ws_reader) = ws_stream.split();

    let (health_tx, health_rx) = watch::channel(SessionHealth::Open);
    let (out_tx, mut out_rx) = mpsc::unbounded_channel::<OutboundCmd>();
    *state.session_tx.lock().unwrap() = Some(out_tx.clone());

    let _ = out_tx.send(OutboundCmd::Transient(state.build_heartbeat()));
    let _ = out_tx.send(OutboundCmd::FlushOutbox);

    let state_reader = Arc::clone(&state);
    let health_tx_reader = health_tx.clone();
    let reader_handle = tokio::spawn(async move {
        while let Some(msg_res) = ws_reader.next().await {
            match msg_res {
                Ok(Message::Text(text)) => {
                    if let Ok(frame) = serde_json::from_str::<WsFrame>(&text) {
                        handle_inbound_ws_frame(&state_reader, frame);
                    }
                }
                Ok(Message::Binary(bin)) => {
                    if let Ok(frame) = serde_json::from_slice::<WsFrame>(&bin) {
                        handle_inbound_ws_frame(&state_reader, frame);
                    }
                }
                Ok(Message::Close(close_opt)) => {
                    let is_busy_1013 = close_opt
                        .as_ref()
                        .map(|cf| cf.code == CloseCode::Again || u16::from(cf.code) == 1013)
                        .unwrap_or(false);
                    let _ = health_tx_reader.send(if is_busy_1013 {
                        SessionHealth::ClosedBusy1013
                    } else {
                        SessionHealth::ClosedOther
                    });
                    return;
                }
                Ok(Message::Ping(_)) | Ok(Message::Pong(_)) | Ok(Message::Frame(_)) => {}
                Err(_) => {
                    let _ = health_tx_reader.send(SessionHealth::ClosedOther);
                    return;
                }
            }
        }
        let _ = health_tx_reader.send(SessionHealth::ClosedOther);
    });

    let mut heartbeat_ticker = tokio::time::interval(state.options.heartbeat_interval);
    heartbeat_ticker.tick().await;

    let mut outbox_retry_ticker = tokio::time::interval(state.options.outbox_retry_interval);
    outbox_retry_ticker.tick().await;

    let mut health_watch = health_rx.clone();
    let mut final_health = SessionHealth::ClosedOther;

    loop {
        tokio::select! {
            _ = shutdown_rx.changed() => {
                if *shutdown_rx.borrow() {
                    let _ = ws_sink.close().await;
                    final_health = SessionHealth::SelfRestartExit;
                    break;
                }
            }
            _ = health_watch.changed() => {
                let h = *health_watch.borrow();
                if h != SessionHealth::Open {
                    final_health = h;
                    break;
                }
            }
            _ = heartbeat_ticker.tick() => {
                if *health_rx.borrow() != SessionHealth::Open {
                    final_health = *health_rx.borrow();
                    break;
                }
                let hb = state.build_heartbeat();
                if let Ok(json) = serde_json::to_string(&hb) {
                    if ws_sink.send(Message::Text(json)).await.is_err() {
                        break;
                    }
                }
            }
            _ = outbox_retry_ticker.tick() => {
                if !state.outbox.is_empty() {
                    let _ = out_tx.send(OutboundCmd::FlushOutbox);
                }
            }
            maybe_cmd = out_rx.recv() => {
                let Some(cmd) = maybe_cmd else {
                    break;
                };
                if *health_rx.borrow() != SessionHealth::Open {
                    final_health = *health_rx.borrow();
                    break;
                }
                match cmd {
                    OutboundCmd::Transient(frame) => {
                        if let Ok(json) = serde_json::to_string(&frame) {
                            if ws_sink.send(Message::Text(json)).await.is_err() {
                                break;
                            }
                        }
                    }
                    OutboundCmd::TerminateAfterFrame(frame) => {
                        if let Ok(json) = serde_json::to_string(&frame) {
                            let _ = ws_sink.send(Message::Text(json)).await;
                            let _ = ws_sink.flush().await;
                        }
                        let _ = ws_sink.close().await;
                        let _ = health_tx.send(SessionHealth::SelfRestartExit);
                        final_health = SessionHealth::SelfRestartExit;
                        break;
                    }
                    OutboundCmd::FlushOutbox => {
                        let entries = state.outbox.pending();
                        let mut session_broken = false;
                        let mut blocked_dispatches: HashSet<i64> = HashSet::new();

                        for entry in entries {
                            if *health_rx.borrow() != SessionHealth::Open {
                                session_broken = true;
                                break;
                            }
                            if blocked_dispatches.contains(&entry.dispatch_id) {
                                continue;
                            }
                            if !state.outbox.contains_seq(entry.seq) {
                                continue;
                            }

                            // Gate 1: Upload any pending local deliverables and verify server ACCEPTED receipt!
                            if !entry.pending_deliverables.is_empty() {
                                match upload_pending_deliverables(
                                    &state.http_client,
                                    &state.http_base,
                                    entry.dispatch_id,
                                    entry.workitem_id,
                                    &state.config.executor_token,
                                    &entry.pending_deliverables,
                                )
                                .await
                                {
                                    Ok(art_frames) => {
                                        for af in art_frames {
                                            if let Ok(af_json) = serde_json::to_string(&af) {
                                                if ws_sink.send(Message::Text(af_json)).await.is_err() {
                                                    session_broken = true;
                                                    break;
                                                }
                                            }
                                        }
                                        if session_broken || ws_sink.flush().await.is_err() {
                                            session_broken = true;
                                            break;
                                        }
                                        let _ = state.outbox.update_pending_deliverables(entry.seq, Vec::new());
                                    }
                                    Err(DeliverableUploadError::UploadFailed {
                                        uploaded_frames,
                                        remaining,
                                        retryable,
                                        reason,
                                    }) => {
                                        for af in uploaded_frames {
                                            if let Ok(af_json) = serde_json::to_string(&af) {
                                                let _ = ws_sink.send(Message::Text(af_json)).await;
                                            }
                                        }
                                        let _ = ws_sink.flush().await;
                                        let _ = state.outbox.update_pending_deliverables(entry.seq, remaining);
                                        if !retryable {
                                            // Non-retryable 4xx deliverable rejection: fail dispatch instead of claiming SUCCEEDED.
                                            let _ = state.outbox.remove(entry.seq);
                                            for trailing in state.outbox.pending() {
                                                if trailing.dispatch_id == entry.dispatch_id {
                                                    let _ = state.outbox.remove(trailing.seq);
                                                }
                                            }
                                            let _ = state.outbox.enqueue(
                                                entry.dispatch_id,
                                                WsFrame::TaskResult {
                                                    dispatch_id: entry.dispatch_id,
                                                    success: false,
                                                    result_summary: String::new(),
                                                    error: format!("deliverable upload rejected: {reason}"),
                                                    debug_log: None,
                                                    result_protocol_version: Some(2),
                                                    result_id: Some(generate_result_uuid(
                                                        state.config.executor_id,
                                                        entry.dispatch_id,
                                                        &state.started_at,
                                                    )),
                                                    expected_deliverables: None,
                                                },
                                            );
                                        }
                                        blocked_dispatches.insert(entry.dispatch_id);
                                        continue;
                                    }
                                    Err(_) => {
                                        blocked_dispatches.insert(entry.dispatch_id);
                                        continue;
                                    }
                                }
                            }

                            // Gate 2: Transmit terminal frame and wait for explicit matching ACK.
                            let Ok(json) = serde_json::to_string(&entry.frame) else {
                                let _ = state.outbox.remove(entry.seq);
                                continue;
                            };
                            if ws_sink.send(Message::Text(json)).await.is_err()
                                || ws_sink.flush().await.is_err()
                            {
                                session_broken = true;
                                break;
                            }

                            let mut local_health = health_rx.clone();
                            let confirm_window = state.options.outbox_confirm_window;
                            tokio::select! {
                                _ = local_health.changed() => {
                                    if *local_health.borrow() != SessionHealth::Open {
                                        session_broken = true;
                                        break;
                                    }
                                }
                                _ = state.ack_notify.notified() => {
                                    // Reader processed an explicit server ACK or retryable NACK.
                                    if state.outbox.contains_seq(entry.seq) {
                                        // Server responded with retryable=true NACK; block downstream handoff until next retry.
                                        blocked_dispatches.insert(entry.dispatch_id);
                                    }
                                }
                                () = tokio::time::sleep(confirm_window) => {
                                    if *local_health.borrow() != SessionHealth::Open {
                                        session_broken = true;
                                        break;
                                    }
                                    // Only clear unacknowledged entries when legacy v1 no-ack fallback is explicitly enabled
                                    // AND the server has never emitted any explicit v2 ACK/NACK frame.
                                    if state.options.legacy_no_ack_fallback
                                        && !state.saw_explicit_ack.load(Ordering::SeqCst)
                                    {
                                        let _ = state.outbox.remove(entry.seq);
                                    } else if state.outbox.contains_seq(entry.seq) {
                                        blocked_dispatches.insert(entry.dispatch_id);
                                    }
                                }
                            }
                        }
                        if session_broken {
                            final_health = *health_rx.borrow();
                            break;
                        }
                    }
                }
            }
        }
    }

    *state.session_tx.lock().unwrap() = None;
    reader_handle.abort();
    let _ = reader_handle.await;

    Ok(final_health)
}

struct ActiveDispatchCleanupGuard {
    state: Arc<SharedRuntimeState>,
    dispatch_id: i64,
}

impl Drop for ActiveDispatchCleanupGuard {
    fn drop(&mut self) {
        if let Ok(mut guard) = self.state.active_dispatches.lock() {
            guard.remove(&self.dispatch_id);
        }
    }
}

/// Runs the production WebSocket executor daemon with periodic 15s `HEARTBEAT`, concurrency semaphore,
/// durable `outbox.json` persistence/replay, and exponential-backoff reconnection until `shutdown_rx` signals `true`.
pub async fn run_ws_daemon(
    config: DaemonConfig,
    options: DaemonRuntimeOptions,
    mut shutdown_rx: watch::Receiver<bool>,
) -> Result<(), DaemonError> {
    config.validate()?;
    fs::create_dir_all(&config.workspace_root)?;
    let meta_dir = daemon_meta_dir(&config.workspace_root);
    fs::create_dir_all(&meta_dir)?;

    let hostname = resolve_hostname();
    let ws_url = build_ws_connect_url(
        &config.server_ws_url,
        config.executor_id,
        &config.executor_token,
        config.max_tasks,
        &hostname,
    )?;
    let http_base = derive_http_base_url(&config.server_ws_url)?;
    let outbox_path = meta_dir.join("outbox.json");
    let outbox = Arc::new(DurableOutbox::open(outbox_path)?);
    let semaphore = Arc::new(Semaphore::new(config.max_tasks as usize));

    let shared = Arc::new(SharedRuntimeState {
        config,
        options: options.clone(),
        http_base,
        http_client: reqwest::Client::builder()
            .connect_timeout(std::time::Duration::from_secs(15))
            .timeout(std::time::Duration::from_secs(120))
            .build()
            .unwrap_or_default(),
        outbox,
        semaphore,
        started_at: Utc::now().to_rfc3339(),
        active_dispatches: Mutex::new(HashMap::new()),
        active_conversations: Mutex::new(HashMap::new()),
        session_tx: Mutex::new(None),
        ack_notify: Arc::new(Notify::new()),
        saw_explicit_ack: AtomicBool::new(false),
        self_terminating: AtomicBool::new(false),
    });

    let mut backoff = options.initial_backoff;

    loop {
        if *shutdown_rx.borrow() || shared.self_terminating.load(Ordering::SeqCst) {
            break;
        }

        match serve_single_session(&ws_url, Arc::clone(&shared), shutdown_rx.clone()).await {
            Ok(SessionHealth::SelfRestartExit) => {
                break;
            }
            Ok(SessionHealth::ClosedOther | SessionHealth::Open) => {
                backoff = options.initial_backoff;
            }
            Ok(SessionHealth::ClosedBusy1013) | Err(_) => {}
        }

        if *shutdown_rx.borrow() || shared.self_terminating.load(Ordering::SeqCst) {
            break;
        }

        tokio::select! {
            _ = shutdown_rx.changed() => {
                if *shutdown_rx.borrow() {
                    break;
                }
            }
            () = tokio::time::sleep(backoff) => {}
        }
        backoff = (backoff * 2).min(options.max_backoff);
    }

    Ok(())
}
