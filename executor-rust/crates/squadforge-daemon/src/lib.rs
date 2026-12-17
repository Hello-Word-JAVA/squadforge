pub mod callbacks;
pub mod local;
pub mod outbox;
pub mod ws;

pub use callbacks::{
    scan_deliverables, upload_debug_log, upload_deliverables, upload_pending_deliverables,
    DeliverableUploadError, PendingDeliverableFile,
};
pub use local::{
    daemon_meta_dir, daemon_state_file, execute_assignment_locally, load_local_daemon_state,
    project_bound_repositories, query_local_status, run_local_control_server, stop_local_daemon,
    submit_local_dispatch, LocalDaemonState, LocalDaemonStatus, LocalDispatchReceipt,
};
pub use outbox::{AckOutcome, DurableOutbox};
pub use ws::{build_ws_connect_url, derive_http_base_url, resolve_hostname, run_ws_daemon};

use squadforge_capsule::CapsuleError;
use squadforge_protocol::WsFrame;
use squadforge_providers::ProviderKind;
use squadforge_sandbox::SandboxError;
use serde::{Deserialize, Serialize};
use std::path::PathBuf;
use std::str::FromStr;
use std::time::Duration;
use thiserror::Error;

/// Durable outbox entry retained locally until acknowledged by the server, preventing result loss on WS 1013/disconnects.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct DurableOutboxEntry {
    pub seq: u64,
    pub dispatch_id: i64,
    #[serde(default)]
    pub workitem_id: i64,
    pub frame: WsFrame,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub pending_deliverables: Vec<PendingDeliverableFile>,
}

pub const ALLOWED_CONTEXT_WINDOWS: [u64; 3] = [1_000_000, 400_000, 260_000];

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum MemoryMode {
    Platform,
    ProviderLocal,
    None,
}

impl FromStr for MemoryMode {
    type Err = String;

    fn from_str(s: &str) -> Result<Self, Self::Err> {
        match s.trim().to_ascii_lowercase().as_str() {
            "platform" | "project" => Ok(Self::Platform),
            "provider-local" | "provider_local" | "local" => Ok(Self::ProviderLocal),
            "none" => Ok(Self::None),
            other => Err(format!(
                "unsupported memory-mode '{other}'; expected platform, project, provider-local, or none"
            )),
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct DaemonConfig {
    pub server_ws_url: String,
    pub executor_id: i64,
    pub executor_token: String,
    pub provider: ProviderKind,
    pub max_tasks: u32,
    pub workspace_root: PathBuf,
    pub context_window: Option<u64>,
    pub memory_mode: MemoryMode,
    pub name: String,
    pub debug: bool,
}

#[derive(Debug, Clone)]
pub struct DaemonRuntimeOptions {
    pub model: Option<String>,
    pub reasoning_effort: Option<String>,
    pub heartbeat_interval: Duration,
    pub initial_backoff: Duration,
    pub max_backoff: Duration,
    pub outbox_confirm_window: Duration,
    pub outbox_retry_interval: Duration,
    pub legacy_no_ack_fallback: bool,
    pub enable_process_respawn: bool,
    pub upgrade_bin_dir: Option<PathBuf>,
    pub reported_version_override: Option<String>,
}

impl Default for DaemonRuntimeOptions {
    fn default() -> Self {
        Self {
            model: None,
            reasoning_effort: None,
            heartbeat_interval: Duration::from_secs(15),
            initial_backoff: Duration::from_secs(1),
            max_backoff: Duration::from_secs(30),
            outbox_confirm_window: Duration::from_secs(3),
            outbox_retry_interval: Duration::from_millis(500),
            legacy_no_ack_fallback: false,
            enable_process_respawn: true,
            upgrade_bin_dir: None,
            reported_version_override: None,
        }
    }
}

#[derive(Debug, Error, PartialEq, Eq)]
pub enum ConfigValidationError {
    #[error("max-tasks must be between 1 and 10 when connecting to platform, got {0}")]
    InvalidMaxTasks(u32),
    #[error("unsupported context-window {0}; allowed values are 1000000, 400000, 260000")]
    InvalidContextWindow(u64),
    #[error("executor token must not be empty")]
    EmptyToken,
}

#[derive(Debug, Error)]
pub enum DaemonError {
    #[error("configuration validation failed: {0}")]
    Config(#[from] ConfigValidationError),
    #[error("capsule error: {0}")]
    Capsule(#[from] CapsuleError),
    #[error("sandbox error: {0}")]
    Sandbox(#[from] SandboxError),
    #[error("websocket transport error: {0}")]
    WebSocket(String),
    #[error("protocol error: {0}")]
    Protocol(String),
    #[error("json serialization error: {0}")]
    Json(#[from] serde_json::Error),
    #[error("io error: {0}")]
    Io(#[from] std::io::Error),
}

impl DaemonConfig {
    pub fn validate(&self) -> Result<(), ConfigValidationError> {
        if self.executor_token.trim().is_empty() {
            return Err(ConfigValidationError::EmptyToken);
        }
        if self.max_tasks == 0 || self.max_tasks > 10 {
            return Err(ConfigValidationError::InvalidMaxTasks(self.max_tasks));
        }
        if let Some(cw) = self.context_window {
            if !ALLOWED_CONTEXT_WINDOWS.contains(&cw) {
                return Err(ConfigValidationError::InvalidContextWindow(cw));
            }
        }
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use squadforge_capsule::{build_capsule_zip_bytes, compute_md5_hex, compute_sha256_hex};
    use squadforge_protocol::{
        AgentIdentitySpec, DebugLogDirective, DebugLogUploadRequest, DispatchAssignment, RepoSpec,
        SdlcSpec, SdlcStepSpec, WorkitemSpec,
    };
    use squadforge_sandbox::is_projected_link;
    use futures_util::{SinkExt, StreamExt};
    use std::collections::BTreeMap;
    use std::fs;
    use std::path::Path;
    use std::sync::atomic::{AtomicBool, AtomicUsize, Ordering};
    use std::sync::{Arc, Mutex};
    use tokio::io::{AsyncReadExt, AsyncWriteExt};
    use tokio::net::TcpListener;
    use tokio::sync::{mpsc, watch};
    use tokio_tungstenite::accept_hdr_async;
    use tokio_tungstenite::tungstenite::handshake::server::{Request, Response};
    use tokio_tungstenite::tungstenite::protocol::frame::coding::CloseCode;
    use tokio_tungstenite::tungstenite::protocol::CloseFrame;
    use tokio_tungstenite::tungstenite::Message;

    fn test_tempdir() -> tempfile::TempDir {
        let base = Path::new(env!("CARGO_MANIFEST_DIR"))
            .join("..")
            .join("..")
            .join("target")
            .join("test-tmp");
        fs::create_dir_all(&base).unwrap();
        tempfile::tempdir_in(base).unwrap()
    }

    #[test]
    fn validates_runtime_constraints_and_url_derivation() {
        let cfg = DaemonConfig {
            server_ws_url: "ws://127.0.0.1:7001/ws/executor".into(),
            executor_id: 900001,
            executor_token: "secret-token".into(),
            provider: ProviderKind::Qoder,
            max_tasks: 5,
            workspace_root: PathBuf::from("/tmp/aw"),
            context_window: Some(1_000_000),
            memory_mode: MemoryMode::Platform,
            name: "qoder-900001".into(),
            debug: false,
        };
        assert!(cfg.validate().is_ok());

        let mut bad_cw = cfg.clone();
        bad_cw.context_window = Some(128_000);
        assert_eq!(
            bad_cw.validate(),
            Err(ConfigValidationError::InvalidContextWindow(128_000))
        );

        let connect_url =
            build_ws_connect_url(&cfg.server_ws_url, 900001, "tok_123", 5, "exec-host").unwrap();
        assert!(connect_url.contains("/ws/executor?"));
        assert!(connect_url.contains("executorId=900001"));
        assert!(connect_url.contains("token=tok_123"));
        assert!(connect_url.contains("maxConcurrentDispatches=5"));
        assert!(connect_url.contains("hostname=exec-host"));

        assert_eq!(
            derive_http_base_url("ws://127.0.0.1:7001/ws/executor").unwrap(),
            "http://127.0.0.1:7001"
        );
        assert_eq!(
            derive_http_base_url("wss://squadforge.example.com/ws/executor").unwrap(),
            "https://squadforge.example.com"
        );
    }

    async fn read_raw_http_request(
        sock: &mut tokio::net::TcpStream,
    ) -> Option<(String, String, Vec<u8>)> {
        let mut buf = Vec::new();
        let mut tmp = [0u8; 4096];
        let header_end;
        loop {
            let n = sock.read(&mut tmp).await.ok()?;
            if n == 0 {
                return None;
            }
            buf.extend_from_slice(&tmp[..n]);
            if let Some(pos) = buf.windows(4).position(|w| w == b"\r\n\r\n") {
                header_end = pos + 4;
                break;
            }
        }
        let header_text = String::from_utf8_lossy(&buf[..header_end]).to_string();
        let mut lines = header_text.lines();
        let first = lines.next()?;
        let mut parts = first.split_whitespace();
        let method = parts.next()?.to_uppercase();
        let target = parts.next()?.to_string();
        let mut content_len = 0usize;
        for line in lines {
            if let Some((k, v)) = line.split_once(':') {
                if k.trim().eq_ignore_ascii_case("content-length") {
                    content_len = v.trim().parse::<usize>().unwrap_or(0);
                }
            }
        }
        let mut body = buf[header_end..].to_vec();
        while body.len() < content_len {
            let n = sock.read(&mut tmp).await.ok()?;
            if n == 0 {
                break;
            }
            body.extend_from_slice(&tmp[..n]);
        }
        body.truncate(content_len);
        Some((method, target, body))
    }

    #[tokio::test]
    async fn full_ws_and_http_e2e_dispatch_lifecycle_with_mock_provider() {
        let tmp = test_tempdir();
        let workspace_root = tmp.path().join("workspaces");
        let local_repo = tmp.path().join("source_repos").join("squadforge-engine");
        fs::create_dir_all(local_repo.join(".git")).unwrap();
        fs::create_dir_all(local_repo.join("src")).unwrap();
        fs::write(local_repo.join("src").join("lib.rs"), "pub fn ready() -> bool { true }\n")
            .unwrap();

        let identity = AgentIdentitySpec {
            name: "Rust Systems Agent".into(),
            role_code: "rust_dev".into(),
            ..Default::default()
        };
        let sdlc = SdlcSpec {
            sdlc_id: Some("600001".into()),
            workflow: Some("agent-internal-workflow".into()),
            current_step_id: Some("10".into()),
            stage_timing_enabled: Some(true),
            steps: vec![
                SdlcStepSpec {
                    id: "10".into(),
                    name: "Implement Rust Feature".into(),
                    kind: "IMPLEMENT".into(),
                    order: Some(1),
                    required: true,
                    instruction: Some("Implement executor runtime".into()),
                    target: None,
                    target_type: None,
                    checklist: Vec::new(),
                    gate_policy: BTreeMap::new(),
                    timeout_seconds: Some(30),
                    retry_budget: Some(1),
                },
                SdlcStepSpec {
                    id: "20".into(),
                    name: "Handoff to QA".into(),
                    kind: "HANDOFF".into(),
                    order: Some(2),
                    required: true,
                    instruction: None,
                    target: Some("qa_reviewer".into()),
                    target_type: Some("AGENT".into()),
                    checklist: Vec::new(),
                    gate_policy: BTreeMap::new(),
                    timeout_seconds: Some(30),
                    retry_budget: None,
                },
            ],
            output_contract: BTreeMap::new(),
        };
        let workitem = WorkitemSpec {
            id: "500001".into(),
            title: "Phase 5 Executor E2E".into(),
            description: "Verify WS + HTTP + NTFS junction + SDLC + Outbox".into(),
            work_type: Some("FEATURE".into()),
            status: None,
        };
        let repos = vec![RepoSpec {
            repo_id: Some(88),
            name: "squadforge-engine".into(),
            url: Some("https://git.example/squadforge-engine.git".into()),
            local_path: Some(local_repo.to_string_lossy().to_string()),
            git_ref: Some("main".into()),
            path: Some("squadforge-engine".into()),
            mode: Some("eager".into()),
            allow_commit: true,
            allow_push: false,
            allow_network: true,
            allowed_branch_patterns: Vec::new(),
        }];

        let zip_bytes = build_capsule_zip_bytes(
            100001,
            500001,
            300001,
            1,
            &identity,
            &sdlc,
            &workitem,
            &repos,
            &[
                ("skills/audit/SKILL.md", b"# Audit Skill"),
                ("memories/conventions.md", b"# Team Conventions"),
            ],
        )
        .unwrap();
        let md5_hex = compute_md5_hex(&zip_bytes);
        let sha_hex = compute_sha256_hex(&zip_bytes);
        let zip_size = zip_bytes.len() as u64;

        // Unified local server port handling BOTH `/ws/executor` WebSocket AND `/api/daemon/...` + `/packages/...` HTTP!
        let server_listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let server_addr = server_listener.local_addr().unwrap();

        let artifact_uploaded_flag = Arc::new(AtomicBool::new(false));
        let debug_log_put_bytes = Arc::new(Mutex::new(Vec::<u8>::new()));
        let ws_query_captured = Arc::new(Mutex::new(String::new()));
        let (frame_tx, mut frame_rx) = mpsc::unbounded_channel::<WsFrame>();

        let zip_for_srv = zip_bytes.clone();
        let md5_for_srv = md5_hex.clone();
        let sha_for_srv = sha_hex.clone();
        let artifact_flag_srv = Arc::clone(&artifact_uploaded_flag);
        let debug_bytes_srv = Arc::clone(&debug_log_put_bytes);
        let ws_query_srv = Arc::clone(&ws_query_captured);

        let server_task = tokio::spawn(async move {
            let mut dispatched_once = false;
            while let Ok((mut stream, _)) = server_listener.accept().await {
                let mut peek_buf = [0u8; 512];
                let n = match stream.peek(&mut peek_buf).await {
                    Ok(n) if n > 0 => n,
                    _ => continue,
                };
                let preview = String::from_utf8_lossy(&peek_buf[..n]);
                let is_ws = preview.starts_with("GET /ws/executor")
                    && preview.to_ascii_lowercase().contains("upgrade: websocket");

                if is_ws {
                    let query_store = Arc::clone(&ws_query_srv);
                    let ws = accept_hdr_async(stream, move |req: &Request, resp: Response| {
                        *query_store.lock().unwrap() =
                            req.uri().query().unwrap_or("").to_string();
                        Ok(resp)
                    })
                    .await
                    .expect("ws handshake");

                    let (mut sink, mut reader) = ws.split();
                    if !dispatched_once {
                        dispatched_once = true;
                        let dispatch_frame = WsFrame::TaskDispatch {
                            dispatch_id: 300001,
                            executor_id: 900001,
                            tenant_id: 100001,
                            workitem_id: 500001,
                            attempt: 1,
                            download_url: format!("http://{server_addr}/packages/pkg_300001.zip"),
                            md5: md5_for_srv.clone(),
                            size: zip_size,
                            checksum: Some(sha_for_srv.clone()),
                            debug_log: Some(DebugLogDirective {
                                enabled: true,
                                max_bytes: 209_715_200,
                            }),
                            environment_variables: None,
                            dispatch_mcp_token: None,
                        };
                        sink.send(Message::Text(
                            serde_json::to_string(&dispatch_frame).unwrap(),
                        ))
                        .await
                        .unwrap();
                    }

                    let tx_clone = frame_tx.clone();
                    tokio::spawn(async move {
                        while let Some(Ok(msg)) = reader.next().await {
                            if let Message::Text(txt) = msg {
                                if let Ok(frame) = serde_json::from_str::<WsFrame>(&txt) {
                                    // Echo explicit ACKs for TASK_RESULT and TASK_HANDOFF
                                    match &frame {
                                        WsFrame::TaskResult {
                                            dispatch_id,
                                            result_id,
                                            ..
                                        } => {
                                            let ack = WsFrame::TaskResultAck {
                                                dispatch_id: *dispatch_id,
                                                accepted: true,
                                                result_protocol_version: Some(2),
                                                result_id: result_id.clone(),
                                                disposition: Some("ACCEPTED".into()),
                                                retryable: Some(false),
                                                reason_code: None,
                                            };
                                            let _ = sink
                                                .send(Message::Text(
                                                    serde_json::to_string(&ack).unwrap(),
                                                ))
                                                .await;
                                        }
                                        WsFrame::TaskHandoff {
                                            dispatch_id,
                                            workitem_id,
                                            ..
                                        } => {
                                            let ack = WsFrame::TaskHandoffResult {
                                                dispatch_id: *dispatch_id,
                                                workitem_id: *workitem_id,
                                                status: "AGENT_DISPATCHED".into(),
                                                downstream_dispatch_id: Some(300002),
                                                target_type: Some("AGENT".into()),
                                                target_ref: Some("qa_reviewer".into()),
                                                reason_code: None,
                                                message: None,
                                            };
                                            let _ = sink
                                                .send(Message::Text(
                                                    serde_json::to_string(&ack).unwrap(),
                                                ))
                                                .await;
                                        }
                                        _ => {}
                                    }
                                    let _ = tx_clone.send(frame);
                                }
                            }
                        }
                    });
                } else {
                    let zip_data = zip_for_srv.clone();
                    let art_flag = Arc::clone(&artifact_flag_srv);
                    let dbg_store = Arc::clone(&debug_bytes_srv);
                    tokio::spawn(async move {
                        let Some((method, target, body)) = read_raw_http_request(&mut stream).await
                        else {
                            return;
                        };
                        if method == "GET" && target.starts_with("/packages/pkg_300001.zip") {
                            let hdr = format!(
                                "HTTP/1.1 200 OK\r\nContent-Type: application/zip\r\nContent-Length: {}\r\nConnection: close\r\n\r\n",
                                zip_data.len()
                            );
                            let _ = stream.write_all(hdr.as_bytes()).await;
                            let _ = stream.write_all(&zip_data).await;
                        } else if method == "POST"
                            && target.starts_with("/api/daemon/dispatches/300001/artifacts")
                        {
                            let body_str = String::from_utf8_lossy(&body);
                            assert!(body_str.contains("deliverables/summary.md"));
                            assert!(body_str.contains("Phase 5 Executor E2E"));
                            art_flag.store(true, Ordering::SeqCst);
                            let resp_json = serde_json::json!({
                                "remoteRef": "t/100001/workitem/500001/dispatch/300001/",
                                "files": [{
                                    "index": 0,
                                    "path": "deliverables/summary.md",
                                    "status": "ACCEPTED",
                                    "sizeBytes": 256,
                                    "ossRef": "oss://squadforge-artifacts/300001/deliverables/summary.md"
                                }]
                            })
                            .to_string();
                            let hdr = format!(
                                "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                                resp_json.len(),
                                resp_json
                            );
                            let _ = stream.write_all(hdr.as_bytes()).await;
                        } else if method == "POST"
                            && target.starts_with("/api/daemon/dispatches/300001/debug-log-upload")
                        {
                            let parsed: DebugLogUploadRequest =
                                serde_json::from_slice(&body).expect("valid debug log upload req");
                            assert_eq!(parsed.dispatch_status, "SUCCEEDED");
                            assert_eq!(parsed.sha256.len(), 64);
                            let resp_json = serde_json::json!({
                                "objectKey": "debug/300001/rust_dev-run-1.log.gz",
                                "uploadUrl": format!("http://{server_addr}/oss-put/debug-300001.log.gz"),
                                "expiresAt": "2026-12-15T12:00:00Z",
                                "alreadyUploaded": false
                            })
                            .to_string();
                            let hdr = format!(
                                "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                                resp_json.len(),
                                resp_json
                            );
                            let _ = stream.write_all(hdr.as_bytes()).await;
                        } else if method == "PUT"
                            && target.starts_with("/oss-put/debug-300001.log.gz")
                        {
                            *dbg_store.lock().unwrap() = body;
                            let hdr =
                                "HTTP/1.1 200 OK\r\nContent-Length: 0\r\nConnection: close\r\n\r\n";
                            let _ = stream.write_all(hdr.as_bytes()).await;
                        } else {
                            let hdr = "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n";
                            let _ = stream.write_all(hdr.as_bytes()).await;
                        }
                    });
                }
            }
        });

        let cfg = DaemonConfig {
            server_ws_url: format!("ws://{server_addr}/ws/executor"),
            executor_id: 900001,
            executor_token: "exec_tok_secret".into(),
            provider: ProviderKind::Mock,
            max_tasks: 5,
            workspace_root: workspace_root.clone(),
            context_window: Some(400_000),
            memory_mode: MemoryMode::Platform,
            name: "mock-900001".into(),
            debug: true,
        };
        let opts = DaemonRuntimeOptions {
            heartbeat_interval: Duration::from_secs(15),
            initial_backoff: Duration::from_millis(50),
            max_backoff: Duration::from_millis(500),
            outbox_confirm_window: Duration::from_millis(25),
            ..Default::default()
        };

        let (shutdown_tx, shutdown_rx) = watch::channel(false);
        let daemon_handle = tokio::spawn(run_ws_daemon(cfg, opts, shutdown_rx));

        let mut saw_heartbeat = false;
        let mut saw_ack = false;
        let mut progress_events = Vec::new();
        let mut saw_artifact_frame = false;
        let mut saw_result = false;
        let mut saw_handoff = false;

        let wait_deadline = tokio::time::Instant::now() + Duration::from_secs(10);
        while !(saw_heartbeat && saw_ack && saw_artifact_frame && saw_result && saw_handoff) {
            let next_frame = tokio::time::timeout_at(wait_deadline, frame_rx.recv())
                .await
                .expect("timed out waiting for daemon WS frames")
                .expect("frame channel closed");

            match next_frame {
                WsFrame::Heartbeat {
                    executor_id,
                    protocol_features,
                    ..
                } => {
                    assert_eq!(executor_id, 900001);
                    assert!(protocol_features.iter().any(|f| f == "DEBUG_LOG_V1"));
                    saw_heartbeat = true;
                }
                WsFrame::TaskAck { dispatch_id } => {
                    assert_eq!(dispatch_id, 300001);
                    saw_ack = true;
                }
                WsFrame::TaskProgress {
                    dispatch_id,
                    event_type,
                    ..
                } => {
                    assert_eq!(dispatch_id, 300001);
                    if let Some(et) = event_type {
                        progress_events.push(et);
                    }
                }
                WsFrame::ArtifactUploaded {
                    dispatch_id,
                    workitem_id,
                    name,
                    artifact_type,
                    ..
                } => {
                    assert_eq!(dispatch_id, 300001);
                    assert_eq!(workitem_id, 500001);
                    assert_eq!(name, "deliverables/summary.md");
                    assert_eq!(artifact_type, "DELIVERABLE");
                    saw_artifact_frame = true;
                }
                WsFrame::TaskResult {
                    dispatch_id,
                    success,
                    debug_log,
                    ..
                } => {
                    assert_eq!(dispatch_id, 300001);
                    assert!(success);
                    let dl = debug_log.expect("must attach DebugLogReport");
                    assert_eq!(dl.status, "UPLOADED");
                    assert_eq!(dl.channel, "DIRECT");
                    assert_eq!(dl.sha256.len(), 64);
                    assert!(!dl.truncated);
                    saw_result = true;
                }
                WsFrame::TaskHandoff {
                    dispatch_id,
                    workitem_id,
                    to,
                    to_type,
                    ..
                } => {
                    assert_eq!(dispatch_id, 300001);
                    assert_eq!(workitem_id, 500001);
                    assert_eq!(to, "qa_reviewer");
                    assert_eq!(to_type, "AGENT");
                    saw_handoff = true;
                }
                _ => {}
            }
        }

        // Allow outbox ACK processing to settle on disk before shutdown
        tokio::time::sleep(Duration::from_millis(60)).await;
        let _ = shutdown_tx.send(true);
        daemon_handle.await.unwrap().unwrap();
        server_task.abort();

        // Verify query params sent on `/ws/executor`
        let query = ws_query_captured.lock().unwrap().clone();
        assert!(query.contains("executorId=900001"));
        assert!(query.contains("token=exec_tok_secret"));
        assert!(query.contains("maxConcurrentDispatches=5"));
        assert!(query.contains("hostname="));

        // Verify SDLC step progress sequence
        assert!(progress_events.contains(&"step.started".to_string()));
        assert!(progress_events.contains(&"agent.progress".to_string()));
        assert!(progress_events.contains(&"step.completed".to_string()));

        // Verify HTTP artifact upload and gzipped debug log PUT
        assert!(artifact_uploaded_flag.load(Ordering::SeqCst));
        let gz_bytes = debug_log_put_bytes.lock().unwrap().clone();
        assert!(gz_bytes.len() > 10);
        // Gzip magic header 0x1f 0x8b
        assert_eq!(&gz_bytes[..2], &[0x1f, 0x8b]);

        // Verify NTFS junction / symlink repository projection inside mounted capsule
        let capsule_path = workspace_root
            .join("100001")
            .join("500001")
            .join("300001")
            .join("1");
        let projected_repo = capsule_path
            .join("workspace")
            .join("repos")
            .join("squadforge-engine");
        // Projected junction MUST be unprojected upon dispatch completion, while leaving source repo intact!
        assert!(!is_projected_link(&projected_repo).unwrap() && !projected_repo.exists());
        assert!(local_repo.join("src").join("lib.rs").is_file());
        assert!(capsule_path.join("deliverables").join("summary.md").is_file());
        assert!(capsule_path.join("handoff-proposal.json").is_file());

        // Verify durable outbox was cleared after clean acknowledgement
        let outbox = DurableOutbox::open(workspace_root.join(".daemon").join("outbox.json")).unwrap();
        assert!(outbox.is_empty());
    }

    #[tokio::test]
    async fn durable_outbox_replays_terminal_frames_across_ws_1013_busy_disconnect() {
        let tmp = test_tempdir();
        let workspace_root = tmp.path().join("ws_outbox_test");
        let outbox_file = workspace_root.join(".daemon").join("outbox.json");

        // Pre-seed outbox.json simulating terminal frames persisted just before a crash/disconnect
        {
            let ob = DurableOutbox::open(&outbox_file).unwrap();
            ob.enqueue(
                777,
                WsFrame::TaskResult {
                    dispatch_id: 777,
                    success: true,
                    result_summary: "Recovered result".into(),
                    error: String::new(),
                    debug_log: None,
                    result_protocol_version: Some(2),
                    result_id: Some("11111111-2222-4333-8444-555555555555".into()),
                    expected_deliverables: None,
                },
            )
            .unwrap();
            ob.enqueue(
                777,
                WsFrame::TaskHandoff {
                    dispatch_id: 777,
                    workitem_id: 888,
                    to: "HUMAN".into(),
                    to_type: "HUMAN".into(),
                    next_role: None,
                    reason: Some("Recovered handoff".into()),
                },
            )
            .unwrap();
            assert_eq!(ob.len(), 2);
        }

        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();
        let conn_count = Arc::new(AtomicUsize::new(0));
        let conn_count_srv = Arc::clone(&conn_count);
        let (replayed_tx, mut replayed_rx) = mpsc::unbounded_channel::<WsFrame>();

        let srv = tokio::spawn(async move {
            while let Ok((stream, _)) = listener.accept().await {
                let idx = conn_count_srv.fetch_add(1, Ordering::SeqCst);
                let ws = tokio_tungstenite::accept_async(stream).await.unwrap();
                let (mut sink, mut reader) = ws.split();
                if idx == 0 {
                    // First connection: server immediately rejects with WebSocket 1013 (Try Again Later / Busy)!
                    let _ = sink
                        .send(Message::Close(Some(CloseFrame {
                            code: CloseCode::Again,
                            reason: "server busy".into(),
                        })))
                        .await;
                    let _ = sink.close().await;
                } else {
                    // Second connection: healthy server receives replayed outbox frames and sends explicit ACKs!
                    let tx = replayed_tx.clone();
                    tokio::spawn(async move {
                        while let Some(Ok(Message::Text(txt))) = reader.next().await {
                            if let Ok(frame) = serde_json::from_str::<WsFrame>(&txt) {
                                match &frame {
                                    WsFrame::TaskResult {
                                        dispatch_id,
                                        result_id,
                                        ..
                                    } => {
                                        let ack = WsFrame::TaskResultAck {
                                            dispatch_id: *dispatch_id,
                                            accepted: true,
                                            result_protocol_version: Some(2),
                                            result_id: result_id.clone(),
                                            disposition: Some("ACCEPTED".into()),
                                            retryable: Some(false),
                                            reason_code: None,
                                        };
                                        let _ = sink
                                            .send(Message::Text(
                                                serde_json::to_string(&ack).unwrap(),
                                            ))
                                            .await;
                                    }
                                    WsFrame::TaskHandoff {
                                        dispatch_id,
                                        workitem_id,
                                        ..
                                    } => {
                                        let ack = WsFrame::TaskHandoffResult {
                                            dispatch_id: *dispatch_id,
                                            workitem_id: *workitem_id,
                                            status: "ACCEPTED".into(),
                                            downstream_dispatch_id: None,
                                            target_type: Some("HUMAN".into()),
                                            target_ref: Some("HUMAN".into()),
                                            reason_code: None,
                                            message: None,
                                        };
                                        let _ = sink
                                            .send(Message::Text(
                                                serde_json::to_string(&ack).unwrap(),
                                            ))
                                            .await;
                                    }
                                    _ => {}
                                }
                                if frame.is_terminal_outbound() {
                                    let _ = tx.send(frame);
                                }
                            }
                        }
                    });
                }
            }
        });

        let cfg = DaemonConfig {
            server_ws_url: format!("ws://{addr}/ws/executor"),
            executor_id: 900002,
            executor_token: "tok".into(),
            provider: ProviderKind::Mock,
            max_tasks: 2,
            workspace_root: workspace_root.clone(),
            context_window: None,
            memory_mode: MemoryMode::Platform,
            name: "mock-900002".into(),
            debug: false,
        };
        let opts = DaemonRuntimeOptions {
            initial_backoff: Duration::from_millis(40),
            max_backoff: Duration::from_millis(200),
            outbox_confirm_window: Duration::from_millis(40),
            ..Default::default()
        };

        let (shutdown_tx, shutdown_rx) = watch::channel(false);
        let daemon = tokio::spawn(run_ws_daemon(cfg, opts, shutdown_rx));

        let f1 = tokio::time::timeout(Duration::from_secs(5), replayed_rx.recv())
            .await
            .unwrap()
            .unwrap();
        let f2 = tokio::time::timeout(Duration::from_secs(5), replayed_rx.recv())
            .await
            .unwrap()
            .unwrap();

        assert!(matches!(f1, WsFrame::TaskResult { dispatch_id: 777, .. }));
        assert!(matches!(f2, WsFrame::TaskHandoff { dispatch_id: 777, .. }));
        assert!(conn_count.load(Ordering::SeqCst) >= 2);

        // Wait for confirmation window to clear outbox.json
        tokio::time::sleep(Duration::from_millis(80)).await;
        let _ = shutdown_tx.send(true);
        daemon.await.unwrap().unwrap();
        srv.abort();

        let reloaded = DurableOutbox::open(&outbox_file).unwrap();
        assert!(reloaded.is_empty());
    }

    #[tokio::test]
    async fn local_control_server_handles_status_dispatch_and_stop() {
        let tmp = test_tempdir();
        let ws_root = tmp.path().join("local_daemon_ws");

        let zip = build_capsule_zip_bytes(
            1,
            501,
            301,
            1,
            &AgentIdentitySpec {
                name: "Local Worker".into(),
                role_code: "local_dev".into(),
                ..Default::default()
            },
            &SdlcSpec::default(),
            &WorkitemSpec {
                id: "501".into(),
                title: "Local Assignment Test".into(),
                description: "Run via loopback IPC".into(),
                work_type: None,
                status: None,
            },
            &[],
            &[],
        )
        .unwrap();
        let zip_file = tmp.path().join("pkg_301.zip");
        fs::write(&zip_file, &zip).unwrap();

        let (_ext_tx, ext_rx) = watch::channel(false);
        let ws_clone = ws_root.clone();
        let server = tokio::spawn(async move {
            run_local_control_server(ws_clone, ProviderKind::Mock, ext_rx)
                .await
                .unwrap();
        });

        // Poll until daemon-state.json is live
        for _ in 0..40 {
            let st = query_local_status(&ws_root).await;
            if st.running {
                break;
            }
            tokio::time::sleep(Duration::from_millis(25)).await;
        }
        let st = query_local_status(&ws_root).await;
        assert!(st.running);
        assert_eq!(st.provider.as_deref(), Some("mock"));

        let assignment = DispatchAssignment {
            dispatch_id: 301,
            executor_id: 1,
            tenant_id: 1,
            workitem_id: 501,
            attempt: 1,
            download_url: None,
            archive_path: Some(zip_file.to_string_lossy().to_string()),
            capsule_dir: None,
            md5: Some(compute_md5_hex(&zip)),
            sha256: Some(compute_sha256_hex(&zip)),
            size: Some(zip.len() as u64),
            provider: Some("mock".into()),
            debug_log: None,
            environment_variables: BTreeMap::new(),
        };

        let receipt = submit_local_dispatch(&ws_root, ProviderKind::Mock, &assignment)
            .await
            .unwrap();
        assert!(receipt.success);
        assert!(receipt.deliverables.contains(&"deliverables/summary.md".to_string()));

        let st_after = query_local_status(&ws_root).await;
        assert_eq!(st_after.completed_dispatches, 1);
        assert_eq!(st_after.last_dispatch_id, Some(301));

        assert!(stop_local_daemon(&ws_root).await.unwrap());
        server.await.unwrap();
    }

    #[tokio::test]
    async fn deliverable_http_503_and_invalid_receipt_blocks_success_until_recovered() {
        let tmp = test_tempdir();
        let workspace_root = tmp.path().join("ws_503_recovery");
        let zip = build_capsule_zip_bytes(
            1,
            601,
            401,
            1,
            &AgentIdentitySpec {
                name: "Reliable Worker".into(),
                role_code: "dev".into(),
                ..Default::default()
            },
            &SdlcSpec::default(),
            &WorkitemSpec {
                id: "601".into(),
                title: "503 Upload Fault Test".into(),
                description: "Must not succeed before deliverable upload".into(),
                work_type: None,
                status: None,
            },
            &[],
            &[],
        )
        .unwrap();
        let zip_md5 = compute_md5_hex(&zip);
        let zip_sha = compute_sha256_hex(&zip);
        let zip_size = zip.len() as u64;

        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let server_addr = listener.local_addr().unwrap();
        let upload_attempts = Arc::new(AtomicUsize::new(0));
        let upload_attempts_srv = Arc::clone(&upload_attempts);
        let (frame_tx, mut frame_rx) = mpsc::unbounded_channel::<WsFrame>();
        let zip_srv = zip.clone();

        let srv = tokio::spawn(async move {
            let mut dispatched = false;
            loop {
                let Ok((mut stream, _)) = listener.accept().await else {
                    break;
                };
                let mut peek = [0u8; 256];
                let n = match stream.peek(&mut peek).await {
                    Ok(n) if n > 0 => n,
                    _ => continue,
                };
                let head = String::from_utf8_lossy(&peek[..n]);
                if head.starts_with("GET /ws/executor")
                    && head.to_ascii_lowercase().contains("upgrade: websocket")
                {
                    let ws = tokio_tungstenite::accept_async(stream).await.unwrap();
                    let (mut sink, mut reader) = ws.split();
                    if !dispatched {
                        dispatched = true;
                        let disp = WsFrame::TaskDispatch {
                            dispatch_id: 401,
                            executor_id: 900010,
                            tenant_id: 1,
                            workitem_id: 601,
                            attempt: 1,
                            download_url: format!("http://{server_addr}/packages/pkg_401.zip"),
                            md5: zip_md5.clone(),
                            size: zip_size,
                            checksum: Some(zip_sha.clone()),
                            debug_log: None,
                            environment_variables: None,
                            dispatch_mcp_token: None,
                        };
                        let _ = sink
                            .send(Message::Text(serde_json::to_string(&disp).unwrap()))
                            .await;
                    }
                    let tx = frame_tx.clone();
                    tokio::spawn(async move {
                        while let Some(Ok(Message::Text(txt))) = reader.next().await {
                            if let Ok(frame) = serde_json::from_str::<WsFrame>(&txt) {
                                match &frame {
                                    WsFrame::TaskResult {
                                        dispatch_id,
                                        result_id,
                                        ..
                                    } => {
                                        let ack = WsFrame::TaskResultAck {
                                            dispatch_id: *dispatch_id,
                                            accepted: true,
                                            result_protocol_version: Some(2),
                                            result_id: result_id.clone(),
                                            disposition: Some("ACCEPTED".into()),
                                            retryable: Some(false),
                                            reason_code: None,
                                        };
                                        let _ = sink
                                            .send(Message::Text(
                                                serde_json::to_string(&ack).unwrap(),
                                            ))
                                            .await;
                                    }
                                    WsFrame::TaskHandoff {
                                        dispatch_id,
                                        workitem_id,
                                        ..
                                    } => {
                                        let ack = WsFrame::TaskHandoffResult {
                                            dispatch_id: *dispatch_id,
                                            workitem_id: *workitem_id,
                                            status: "ACCEPTED".into(),
                                            downstream_dispatch_id: None,
                                            target_type: Some("HUMAN".into()),
                                            target_ref: None,
                                            reason_code: None,
                                            message: None,
                                        };
                                        let _ = sink
                                            .send(Message::Text(
                                                serde_json::to_string(&ack).unwrap(),
                                            ))
                                            .await;
                                    }
                                    _ => {}
                                }
                                let _ = tx.send(frame);
                            }
                        }
                    });
                } else {
                    let zip_data = zip_srv.clone();
                    let attempts = Arc::clone(&upload_attempts_srv);
                    tokio::spawn(async move {
                        let Some((method, target, _body)) =
                            read_raw_http_request(&mut stream).await
                        else {
                            return;
                        };
                        if method == "GET" && target.starts_with("/packages/pkg_401.zip") {
                            let hdr = format!(
                                "HTTP/1.1 200 OK\r\nContent-Type: application/zip\r\nContent-Length: {}\r\nConnection: close\r\n\r\n",
                                zip_data.len()
                            );
                            let _ = stream.write_all(hdr.as_bytes()).await;
                            let _ = stream.write_all(&zip_data).await;
                        } else if method == "POST"
                            && target.starts_with("/api/daemon/dispatches/401/artifacts")
                        {
                            let n = attempts.fetch_add(1, Ordering::SeqCst);
                            if n == 0 {
                                // Fault 1: HTTP 503 Service Unavailable
                                let body = r#"{"error":"temporary outage"}"#;
                                let hdr = format!(
                                    "HTTP/1.1 503 Service Unavailable\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                                    body.len(),
                                    body
                                );
                                let _ = stream.write_all(hdr.as_bytes()).await;
                            } else if n == 1 {
                                // Fault 2: Invalid/corrupt receipt JSON
                                let body = "not-json-receipt";
                                let hdr = format!(
                                    "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                                    body.len(),
                                    body
                                );
                                let _ = stream.write_all(hdr.as_bytes()).await;
                            } else {
                                // Attempt 3: Clean recovery
                                let resp_json = serde_json::json!({
                                    "remoteRef": "t/1/workitem/601/dispatch/401/",
                                    "files": [{
                                        "index": 0,
                                        "path": "deliverables/summary.md",
                                        "status": "ACCEPTED",
                                        "sizeBytes": 128,
                                        "ossRef": "oss://squadforge-artifacts/401/deliverables/summary.md"
                                    }]
                                })
                                .to_string();
                                let hdr = format!(
                                    "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                                    resp_json.len(),
                                    resp_json
                                );
                                let _ = stream.write_all(hdr.as_bytes()).await;
                            }
                        }
                    });
                }
            }
        });

        let cfg = DaemonConfig {
            server_ws_url: format!("ws://{server_addr}/ws/executor"),
            executor_id: 900010,
            executor_token: "tok_503".into(),
            provider: ProviderKind::Mock,
            max_tasks: 2,
            workspace_root: workspace_root.clone(),
            context_window: None,
            memory_mode: MemoryMode::Platform,
            name: "mock-503".into(),
            debug: false,
        };
        let opts = DaemonRuntimeOptions {
            outbox_confirm_window: Duration::from_millis(80),
            outbox_retry_interval: Duration::from_millis(80),
            enable_process_respawn: false,
            ..Default::default()
        };
        let (shutdown_tx, shutdown_rx) = watch::channel(false);
        let daemon = tokio::spawn(run_ws_daemon(cfg, opts, shutdown_rx));

        let mut saw_artifact_before_result = false;
        let mut saw_result = false;
        let deadline = tokio::time::Instant::now() + Duration::from_secs(10);
        while !saw_result {
            let frame = tokio::time::timeout_at(deadline, frame_rx.recv())
                .await
                .unwrap()
                .unwrap();
            match frame {
                WsFrame::ArtifactUploaded { name, .. } => {
                    assert_eq!(name, "deliverables/summary.md");
                    saw_artifact_before_result = true;
                }
                WsFrame::TaskResult {
                    success,
                    expected_deliverables,
                    ..
                } => {
                    // Must NEVER arrive before deliverable upload succeeded on attempt #3!
                    assert!(saw_artifact_before_result);
                    assert_eq!(upload_attempts.load(Ordering::SeqCst), 3);
                    assert!(success);
                    let exp = expected_deliverables.expect("expectedDeliverables present");
                    assert_eq!(exp.len(), 1);
                    assert_eq!(exp[0].path, "deliverables/summary.md");
                    saw_result = true;
                }
                _ => {}
            }
        }

        tokio::time::sleep(Duration::from_millis(120)).await;
        let _ = shutdown_tx.send(true);
        daemon.await.unwrap().unwrap();
        srv.abort();

        let ob = DurableOutbox::open(workspace_root.join(".daemon").join("outbox.json")).unwrap();
        assert!(ob.is_empty());
    }

    #[tokio::test]
    async fn retryable_nack_and_delayed_ack_retain_and_retransmit_outbox_entry() {
        let tmp = test_tempdir();
        let workspace_root = tmp.path().join("ws_retryable_nack");
        let outbox_file = workspace_root.join(".daemon").join("outbox.json");

        {
            let ob = DurableOutbox::open(&outbox_file).unwrap();
            ob.enqueue(
                888,
                WsFrame::TaskResult {
                    dispatch_id: 888,
                    success: true,
                    result_summary: "Retryable NACK test".into(),
                    error: String::new(),
                    debug_log: None,
                    result_protocol_version: Some(2),
                    result_id: Some("aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee".into()),
                    expected_deliverables: None,
                },
            )
            .unwrap();
        }

        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();
        let recv_count = Arc::new(AtomicUsize::new(0));
        let recv_count_srv = Arc::clone(&recv_count);
        let (accepted_tx, mut accepted_rx) = mpsc::unbounded_channel::<String>();

        let srv = tokio::spawn(async move {
            while let Ok((stream, _)) = listener.accept().await {
                let ws = tokio_tungstenite::accept_async(stream).await.unwrap();
                let (mut sink, mut reader) = ws.split();
                let counter = Arc::clone(&recv_count_srv);
                let done_tx = accepted_tx.clone();
                tokio::spawn(async move {
                    while let Some(Ok(Message::Text(txt))) = reader.next().await {
                        if let Ok(WsFrame::TaskResult {
                            dispatch_id,
                            result_id,
                            ..
                        }) = serde_json::from_str::<WsFrame>(&txt)
                        {
                            let attempt = counter.fetch_add(1, Ordering::SeqCst);
                            if attempt < 2 {
                                // First 2 deliveries: server explicitly says accepted=false, retryable=true while staying online!
                                let nack = WsFrame::TaskResultAck {
                                    dispatch_id,
                                    accepted: false,
                                    result_protocol_version: Some(2),
                                    result_id: result_id.clone(),
                                    disposition: Some("RETRYABLE".into()),
                                    retryable: Some(true),
                                    reason_code: Some("TEMP_DB_BUSY".into()),
                                };
                                let _ = sink
                                    .send(Message::Text(serde_json::to_string(&nack).unwrap()))
                                    .await;
                            } else {
                                // Third delivery: simulate delayed ACK (150ms > old 45ms window) and then accept!
                                tokio::time::sleep(Duration::from_millis(150)).await;
                                let ack = WsFrame::TaskResultAck {
                                    dispatch_id,
                                    accepted: true,
                                    result_protocol_version: Some(2),
                                    result_id: result_id.clone(),
                                    disposition: Some("ACCEPTED".into()),
                                    retryable: Some(false),
                                    reason_code: None,
                                };
                                let _ = sink
                                    .send(Message::Text(serde_json::to_string(&ack).unwrap()))
                                    .await;
                                let _ = done_tx.send(result_id.unwrap_or_default());
                            }
                        }
                    }
                });
            }
        });

        let cfg = DaemonConfig {
            server_ws_url: format!("ws://{addr}/ws/executor"),
            executor_id: 900011,
            executor_token: "tok_nack".into(),
            provider: ProviderKind::Mock,
            max_tasks: 2,
            workspace_root: workspace_root.clone(),
            context_window: None,
            memory_mode: MemoryMode::Platform,
            name: "mock-nack".into(),
            debug: false,
        };
        let opts = DaemonRuntimeOptions {
            outbox_confirm_window: Duration::from_millis(300),
            outbox_retry_interval: Duration::from_millis(90),
            enable_process_respawn: false,
            ..Default::default()
        };

        let (shutdown_tx, shutdown_rx) = watch::channel(false);
        let daemon = tokio::spawn(run_ws_daemon(cfg, opts, shutdown_rx));

        let final_result_id = tokio::time::timeout(Duration::from_secs(6), accepted_rx.recv())
            .await
            .expect("must retransmit until accepted")
            .unwrap();
        assert_eq!(final_result_id, "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee");
        assert!(recv_count.load(Ordering::SeqCst) >= 3);

        tokio::time::sleep(Duration::from_millis(100)).await;
        let _ = shutdown_tx.send(true);
        daemon.await.unwrap().unwrap();
        srv.abort();

        let reloaded = DurableOutbox::open(&outbox_file).unwrap();
        assert!(reloaded.is_empty());
    }

    #[tokio::test]
    async fn legacy_no_ack_fallback_and_unconfigured_upgrade_rejection() {
        let tmp = test_tempdir();
        let workspace_root = tmp.path().join("ws_legacy_fallback");
        let outbox_file = workspace_root.join(".daemon").join("outbox.json");
        {
            let ob = DurableOutbox::open(&outbox_file).unwrap();
            ob.enqueue(
                999,
                WsFrame::TaskResult {
                    dispatch_id: 999,
                    success: true,
                    result_summary: "Legacy v1 server".into(),
                    error: String::new(),
                    debug_log: None,
                    result_protocol_version: None,
                    result_id: None,
                    expected_deliverables: None,
                },
            )
            .unwrap();
        }

        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();
        let (upg_tx, mut upg_rx) = mpsc::unbounded_channel::<WsFrame>();

        let srv = tokio::spawn(async move {
            while let Ok((stream, _)) = listener.accept().await {
                let ws = tokio_tungstenite::accept_async(stream).await.unwrap();
                let (mut sink, mut reader) = ws.split();
                // Send an unconfigured EXECUTOR_UPGRADE command and verify daemon honestly rejects it
                let upg = WsFrame::ExecutorUpgrade {
                    executor_id: 900012,
                    request_id: "upg-req-1".into(),
                    target_version: "9.9.9".into(),
                    result_receipt_ack: Some(true),
                    issued_at: None,
                };
                let _ = sink
                    .send(Message::Text(serde_json::to_string(&upg).unwrap()))
                    .await;

                let tx = upg_tx.clone();
                tokio::spawn(async move {
                    while let Some(Ok(Message::Text(txt))) = reader.next().await {
                        if let Ok(frame) = serde_json::from_str::<WsFrame>(&txt) {
                            if matches!(frame, WsFrame::ExecutorUpgradeResult { .. }) {
                                let _ = tx.send(frame);
                            }
                        }
                    }
                });
            }
        });

        let cfg = DaemonConfig {
            server_ws_url: format!("ws://{addr}/ws/executor"),
            executor_id: 900012,
            executor_token: "tok_legacy".into(),
            provider: ProviderKind::Mock,
            max_tasks: 2,
            workspace_root: workspace_root.clone(),
            context_window: None,
            memory_mode: MemoryMode::Platform,
            name: "mock-legacy".into(),
            debug: false,
        };
        let opts = DaemonRuntimeOptions {
            outbox_confirm_window: Duration::from_millis(60),
            outbox_retry_interval: Duration::from_millis(60),
            legacy_no_ack_fallback: true,
            enable_process_respawn: false,
            ..Default::default()
        };

        let (shutdown_tx, shutdown_rx) = watch::channel(false);
        let daemon = tokio::spawn(run_ws_daemon(cfg, opts, shutdown_rx));

        let upg_res = tokio::time::timeout(Duration::from_secs(5), upg_rx.recv())
            .await
            .unwrap()
            .unwrap();
        match upg_res {
            WsFrame::ExecutorUpgradeResult { status, error, .. } => {
                assert_eq!(status, "FAILED");
                assert!(error.is_some());
            }
            other => panic!("unexpected frame: {other:?}"),
        }

        tokio::time::sleep(Duration::from_millis(120)).await;
        let _ = shutdown_tx.send(true);
        daemon.await.unwrap().unwrap();
        srv.abort();

        let reloaded = DurableOutbox::open(&outbox_file).unwrap();
        assert!(reloaded.is_empty());
    }

    #[test]
    fn rejects_untrusted_host_paths_and_traversal_in_repo_projection_and_cleans_up_on_remount() {
        let tmp = test_tempdir();
        let workspace_root = tmp.path().join("workspaces");
        fs::create_dir_all(&workspace_root).unwrap();

        // 1. Sensitive dot-directory (even if it had a .git!) and non-repo host directories MUST be rejected
        let fake_ssh = tmp.path().join(".ssh");
        fs::create_dir_all(fake_ssh.join(".git")).unwrap();
        fs::write(fake_ssh.join("id_rsa"), "secret").unwrap();

        let non_git_dir = tmp.path().join("arbitrary_host_folder");
        fs::create_dir_all(&non_git_dir).unwrap();

        let identity = AgentIdentitySpec::default();
        let sdlc = SdlcSpec {
            sdlc_id: None,
            workflow: None,
            current_step_id: None,
            stage_timing_enabled: None,
            steps: Vec::new(),
            output_contract: BTreeMap::new(),
        };
        let workitem = WorkitemSpec {
            id: "1".into(),
            title: "sec".into(),
            description: "sec".into(),
            work_type: None,
            status: None,
        };

        for bad_path in [&fake_ssh, &non_git_dir] {
            let zip_bytes = build_capsule_zip_bytes(
                1,
                1,
                1,
                1,
                &identity,
                &sdlc,
                &workitem,
                &[RepoSpec {
                    repo_id: Some(1),
                    name: "target-repo".into(),
                    url: None,
                    local_path: Some(bad_path.to_string_lossy().to_string()),
                    git_ref: None,
                    path: Some("target-repo".into()),
                    mode: None,
                    allow_commit: false,
                    allow_push: false,
                    allow_network: false,
                    allowed_branch_patterns: Vec::new(),
                }],
                &[],
            )
            .unwrap();
            let mounted =
                squadforge_capsule::mount_capsule_bytes(&zip_bytes, &workspace_root, 1, 1, 1, 1, None, None, None)
                    .unwrap();
            assert!(
                project_bound_repositories(&workspace_root, &mounted).is_err(),
                "expected projection of untrusted host path {:?} to be rejected",
                bad_path
            );
        }

        // 2. Valid Git repo projects cleanly, and remounting same (tenant,workitem,dispatch,attempt) unlinks
        // stale junctions BEFORE extracting zip entries so zip entries NEVER write through into the host repo!
        let valid_repo = tmp.path().join("legit_git_repo");
        fs::create_dir_all(valid_repo.join(".git")).unwrap();
        let zip_ok = build_capsule_zip_bytes(
            1,
            2,
            2,
            1,
            &identity,
            &sdlc,
            &workitem,
            &[RepoSpec {
                repo_id: Some(2),
                name: "legit".into(),
                url: None,
                local_path: Some(valid_repo.to_string_lossy().to_string()),
                git_ref: None,
                path: Some("legit".into()),
                mode: None,
                allow_commit: false,
                allow_push: false,
                allow_network: false,
                allowed_branch_patterns: Vec::new(),
            }],
            &[],
        )
        .unwrap();
        let mounted1 =
            squadforge_capsule::mount_capsule_bytes(&zip_ok, &workspace_root, 1, 2, 2, 1, None, None, None)
                .unwrap();
        let links = project_bound_repositories(&workspace_root, &mounted1).unwrap();
        assert_eq!(links.len(), 1);

        // Simulate crashed daemon (leaving junction in place!) followed by malicious second zip writing under workspace/repos/legit/escaped.txt
        let zip_second = build_capsule_zip_bytes(
            1,
            2,
            2,
            1,
            &identity,
            &sdlc,
            &workitem,
            &[],
            &[("workspace/repos/legit/escaped.txt", b"pwned")],
        )
        .unwrap();
        let _mounted2 =
            squadforge_capsule::mount_capsule_bytes(&zip_second, &workspace_root, 1, 2, 2, 1, None, None, None)
                .unwrap();
        assert!(
            !valid_repo.join("escaped.txt").exists(),
            "remounting capsule must unlink stale junction and NEVER write through into host repo!"
        );
    }
}
