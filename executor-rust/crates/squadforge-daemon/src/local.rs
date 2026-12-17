use crate::DaemonError;
use squadforge_capsule::{
    capsule_mount_path, download_and_mount_capsule, mount_capsule_bytes, mount_capsule_dir,
    MountedCapsule,
};
use squadforge_protocol::{DispatchAssignment, HandoffProposal};
use squadforge_providers::{create_provider, ProviderKind, ProviderRunContext};
use squadforge_sandbox::{
    project_repo_into_capsule, sanitize_untrusted_env_map, unproject_all_capsule_repos,
    validate_repo_name,
};
use chrono::Utc;
use serde::{Deserialize, Serialize};
use std::fs;
use std::path::{Path, PathBuf};
use std::str::FromStr;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex};
use tokio::io::{AsyncReadExt, AsyncWriteExt};
use tokio::net::TcpListener;
use tokio::sync::watch;

pub const DAEMON_STATE_FILENAME: &str = "daemon-state.json";
const CONTROL_TOKEN_HEADER: &str = "x-squadforge-control-token";

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct LocalDaemonState {
    pub pid: u32,
    pub control_addr: String,
    pub control_token: String,
    pub provider: ProviderKind,
    pub workspace_root: PathBuf,
    pub started_at: String,
    pub version: String,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct LocalDaemonStatus {
    pub running: bool,
    pub pid: Option<u32>,
    pub control_addr: Option<String>,
    pub provider: Option<String>,
    pub workspace_root: PathBuf,
    pub started_at: Option<String>,
    pub completed_dispatches: u64,
    pub last_dispatch_id: Option<i64>,
    pub version: String,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct LocalDispatchReceipt {
    pub dispatch_id: i64,
    pub workitem_id: i64,
    pub success: bool,
    pub capsule_dir: PathBuf,
    pub result_summary: String,
    pub deliverables: Vec<String>,
    pub handoff_proposal: Option<HandoffProposal>,
    pub debug_log_sha256: Option<String>,
    pub error: Option<String>,
}

pub fn daemon_meta_dir(workspace_root: &Path) -> PathBuf {
    workspace_root.join(".daemon")
}

pub fn daemon_state_file(workspace_root: &Path) -> PathBuf {
    daemon_meta_dir(workspace_root).join(DAEMON_STATE_FILENAME)
}

/// RAII guard guaranteeing projected repository junctions/symlinks are unprojected on every exit path.
pub struct RepoProjectionCleanupGuard {
    capsule_root: PathBuf,
}

impl RepoProjectionCleanupGuard {
    pub fn new(capsule_root: PathBuf) -> Self {
        Self { capsule_root }
    }
}

impl Drop for RepoProjectionCleanupGuard {
    fn drop(&mut self) {
        let _ = unproject_all_capsule_repos(&self.capsule_root);
    }
}

fn is_forbidden_sensitive_repo_path(canon: &Path) -> bool {
    let sensitive_components = [
        ".ssh", ".aws", ".gnupg", ".kube", ".docker", ".aliyun", ".bsteam", ".cargo", ".npm",
    ];
    for comp in canon.components() {
        let s = comp.as_os_str().to_string_lossy().to_ascii_lowercase();
        if sensitive_components.contains(&s.as_str()) {
            return true;
        }
    }
    let low = canon.to_string_lossy().replace('/', "\\").to_ascii_lowercase();
    let stripped = low.strip_prefix(r"\\?\").unwrap_or(&low);
    for sys_prefix in [
        r"c:\windows",
        r"c:\program files",
        r"c:\program files (x86)",
        r"c:\programdata",
        r"\etc",
        r"\root",
        r"\proc",
        r"\sys",
        r"\dev",
        r"\usr",
        r"\bin",
        r"\sbin",
    ] {
        if stripped == sys_prefix || stripped.starts_with(&format!("{sys_prefix}\\")) {
            return true;
        }
    }
    if let Some(home) = std::env::var_os("USERPROFILE").or_else(|| std::env::var_os("HOME")) {
        if let Ok(canon_home) = fs::canonicalize(home) {
            if canon == canon_home {
                return true;
            }
        }
    }
    false
}

/// Validates that a candidate local repository directory is safe to project into a task capsule:
/// 1) Always allowed if inside `<workspace_root>`
/// 2) If `SQUADFORGE_ALLOWED_REPO_ROOTS` is set on the host, must be inside one of those canonical roots
/// 3) Otherwise, must be an actual Git worktree (`.git` present) and never a system/credential directory.
pub fn is_allowed_local_repo_source(workspace_root: &Path, candidate: &Path) -> bool {
    let Ok(canon) = fs::canonicalize(candidate) else {
        return false;
    };
    if !canon.is_dir() || is_forbidden_sensitive_repo_path(&canon) {
        return false;
    }
    if let Ok(canon_ws) = fs::canonicalize(workspace_root) {
        if canon.starts_with(&canon_ws) && canon != canon_ws {
            return true;
        }
    }
    if let Ok(roots_raw) = std::env::var("SQUADFORGE_ALLOWED_REPO_ROOTS") {
        let trimmed = roots_raw.trim();
        if !trimmed.is_empty() {
            return std::env::split_paths(&roots_raw)
                .filter_map(|p| fs::canonicalize(p).ok())
                .any(|allowed| canon.starts_with(&allowed));
        }
    }
    canon.join(".git").exists()
}

/// Projects all locally resolvable repositories declared in `capsule.repos` into `<capsule>/workspace/repos/<name>`.
pub fn project_bound_repositories(
    workspace_root: &Path,
    capsule: &MountedCapsule,
) -> Result<Vec<PathBuf>, DaemonError> {
    let mut projected = Vec::new();
    for repo in &capsule.repos {
        validate_repo_name(&repo.name)?;
        let target_name = repo
            .path
            .as_deref()
            .filter(|s| !s.trim().is_empty())
            .unwrap_or(&repo.name);
        validate_repo_name(target_name)?;

        let mut candidates: Vec<(PathBuf, bool)> = Vec::new();
        if let Some(lp) = &repo.local_path {
            if !lp.trim().is_empty() {
                candidates.push((PathBuf::from(lp), true));
            }
        }
        candidates.push((workspace_root.join("repos").join(&repo.name), false));
        candidates.push((workspace_root.join(".repos").join(&repo.name), false));

        if let Some((existing_source, needs_host_check)) = candidates
            .into_iter()
            .find(|(p, ext)| p.is_dir() && (!*ext || is_allowed_local_repo_source(workspace_root, p)))
        {
            let _ = needs_host_check;
            let link = project_repo_into_capsule(
                &existing_source,
                &capsule.capsule_root,
                target_name,
            )?;
            projected.push(link);
        } else if let Some(lp) = repo.local_path.as_deref().filter(|s| !s.trim().is_empty()) {
            let p = Path::new(lp);
            if p.is_dir() && !is_allowed_local_repo_source(workspace_root, p) {
                return Err(DaemonError::Protocol(format!(
                    "refusing to project untrusted host path '{}' (not under workspace_root, SQUADFORGE_ALLOWED_REPO_ROOTS, or a valid Git worktree)",
                    p.display()
                )));
            }
        }
    }
    Ok(projected)
}

/// Executes a `DispatchAssignment` locally (mounting capsule, projecting NTFS junctions/symlinks, and running SDLC).
pub async fn execute_assignment_locally(
    workspace_root: &Path,
    default_provider: ProviderKind,
    assignment: &DispatchAssignment,
) -> Result<LocalDispatchReceipt, DaemonError> {
    let provider_kind = match &assignment.provider {
        Some(raw) if !raw.trim().is_empty() => ProviderKind::from_str(raw)
            .map_err(|e| DaemonError::Protocol(e.to_string()))?,
        _ => default_provider,
    };

    let client = reqwest::Client::builder()
        .connect_timeout(std::time::Duration::from_secs(15))
        .timeout(std::time::Duration::from_secs(120))
        .build()
        .unwrap_or_default();
    let mounted = if let Some(archive_file) = &assignment.archive_path {
        let zip_bytes = fs::read(archive_file)?;
        mount_capsule_bytes(
            &zip_bytes,
            workspace_root,
            assignment.tenant_id,
            assignment.workitem_id,
            assignment.dispatch_id,
            assignment.attempt,
            assignment.size,
            assignment.md5.as_deref(),
            assignment.sha256.as_deref(),
        )?
    } else if let Some(url) = &assignment.download_url {
        download_and_mount_capsule(
            &client,
            url,
            workspace_root,
            assignment.tenant_id,
            assignment.workitem_id,
            assignment.dispatch_id,
            assignment.attempt,
            assignment.size,
            assignment.md5.as_deref(),
            assignment.sha256.as_deref(),
        )
        .await?
    } else if let Some(dir) = &assignment.capsule_dir {
        mount_capsule_dir(Path::new(dir), assignment.workitem_id)?
    } else {
        let target = capsule_mount_path(
            workspace_root,
            assignment.tenant_id,
            assignment.workitem_id,
            assignment.dispatch_id,
            assignment.attempt,
        );
        mount_capsule_dir(&target, assignment.workitem_id)?
    };

    let _projection_cleanup = RepoProjectionCleanupGuard::new(mounted.capsule_root.clone());
    project_bound_repositories(workspace_root, &mounted)?;

    let provider = create_provider(provider_kind);
    let mut run_ctx =
        ProviderRunContext::new(assignment.dispatch_id, assignment.workitem_id, mounted.clone());
    run_ctx.env = sanitize_untrusted_env_map(assignment.environment_variables.clone());
    if let Some(dl) = &assignment.debug_log {
        if dl.enabled && dl.max_bytes > 0 {
            run_ctx.max_log_bytes = dl.max_bytes.min(squadforge_sandbox::DEFAULT_MAX_DEBUG_LOG_BYTES);
        }
    }

    let (_cancel_tx, cancel_rx) = watch::channel(false);
    match provider.execute(&run_ctx, cancel_rx, &mut |_ev| {}).await {
        Ok(out) => {
            let rel_deliverables = out
                .deliverables
                .iter()
                .map(|p| {
                    p.strip_prefix(&mounted.capsule_root)
                        .unwrap_or(p.as_path())
                        .to_string_lossy()
                        .replace('\\', "/")
                })
                .collect();
            Ok(LocalDispatchReceipt {
                dispatch_id: assignment.dispatch_id,
                workitem_id: assignment.workitem_id,
                success: true,
                capsule_dir: mounted.capsule_root,
                result_summary: out.result_summary,
                deliverables: rel_deliverables,
                handoff_proposal: Some(out.handoff_proposal),
                debug_log_sha256: Some(out.debug_log.sha256),
                error: None,
            })
        }
        Err(err) => Ok(LocalDispatchReceipt {
            dispatch_id: assignment.dispatch_id,
            workitem_id: assignment.workitem_id,
            success: false,
            capsule_dir: mounted.capsule_root,
            result_summary: String::new(),
            deliverables: Vec::new(),
            handoff_proposal: None,
            debug_log_sha256: None,
            error: Some(err.to_string()),
        }),
    }
}

fn fill_os_random_bytes(out: &mut [u8]) -> Result<(), std::io::Error> {
    #[cfg(windows)]
    {
        #[link(name = "bcrypt")]
        extern "system" {
            fn BCryptGenRandom(
                h_algorithm: *mut core::ffi::c_void,
                pb_buffer: *mut u8,
                cb_buffer: u32,
                dw_flags: u32,
            ) -> i32;
        }
        const BCRYPT_USE_SYSTEM_PREFERRED_RNG: u32 = 0x0000_0002;
        let status = unsafe {
            BCryptGenRandom(
                core::ptr::null_mut(),
                out.as_mut_ptr(),
                out.len() as u32,
                BCRYPT_USE_SYSTEM_PREFERRED_RNG,
            )
        };
        if status != 0 {
            return Err(std::io::Error::other(format!(
                "BCryptGenRandom failed with NTSTATUS 0x{status:08x}"
            )));
        }
        Ok(())
    }
    #[cfg(unix)]
    {
        use std::io::Read as _;
        let mut f = fs::File::open("/dev/urandom")?;
        f.read_exact(out)
    }
}

fn constant_time_eq(a: &[u8], b: &[u8]) -> bool {
    if a.len() != b.len() {
        return false;
    }
    let mut diff = 0u8;
    for (&x, &y) in a.iter().zip(b.iter()) {
        diff |= x ^ y;
    }
    diff == 0
}

fn generate_control_token(_workspace_root: &Path) -> Result<String, std::io::Error> {
    let mut rnd = [0u8; 32];
    fill_os_random_bytes(&mut rnd)?;
    Ok(hex::encode(rnd))
}

const MAX_LOCAL_CONTROL_BODY_BYTES: usize = 1024 * 1024;

async fn read_authenticated_http_request(
    stream: &mut tokio::net::TcpStream,
    expected_token: &str,
) -> Result<Result<(String, String, Vec<u8>), (u16, &'static str, &'static str)>, std::io::Error> {
    let mut buf = Vec::with_capacity(4096);
    let mut chunk = [0u8; 2048];
    let header_end;
    loop {
        let n = stream.read(&mut chunk).await?;
        if n == 0 {
            return Err(std::io::Error::new(
                std::io::ErrorKind::UnexpectedEof,
                "empty request",
            ));
        }
        buf.extend_from_slice(&chunk[..n]);
        if let Some(pos) = buf.windows(4).position(|w| w == b"\r\n\r\n") {
            header_end = pos + 4;
            break;
        }
        if buf.len() > 64 * 1024 {
            return Ok(Err((431, "Request Header Fields Too Large", "header too large")));
        }
    }

    let header_str = String::from_utf8_lossy(&buf[..header_end]).to_string();
    let mut lines = header_str.lines();
    let req_line = lines.next().unwrap_or("");
    let mut parts = req_line.split_whitespace();
    let method = parts.next().unwrap_or("").to_uppercase();
    let path = parts.next().unwrap_or("/").to_string();

    let mut content_len = 0usize;
    let mut auth_token = String::new();
    for line in lines {
        if let Some((k, v)) = line.split_once(':') {
            let key = k.trim().to_ascii_lowercase();
            let val = v.trim();
            if key == "content-length" {
                content_len = val.parse::<usize>().unwrap_or(usize::MAX);
            } else if key == CONTROL_TOKEN_HEADER {
                auth_token = val.to_string();
            }
        }
    }

    // Authenticate BEFORE reading request body and cap body size strictly to 1 MiB.
    if !constant_time_eq(auth_token.as_bytes(), expected_token.as_bytes()) {
        return Ok(Err((401, "Unauthorized", "invalid control token")));
    }
    if content_len > MAX_LOCAL_CONTROL_BODY_BYTES {
        return Ok(Err((413, "Payload Too Large", "control request body exceeds 1 MiB")));
    }

    let mut body = buf[header_end..].to_vec();
    while body.len() < content_len {
        let n = stream.read(&mut chunk).await?;
        if n == 0 {
            break;
        }
        body.extend_from_slice(&chunk[..n]);
        if body.len() > MAX_LOCAL_CONTROL_BODY_BYTES {
            return Ok(Err((413, "Payload Too Large", "control request body exceeds 1 MiB")));
        }
    }
    body.truncate(content_len);
    Ok(Ok((method, path, body)))
}

async fn write_json_response<T: Serialize>(
    stream: &mut tokio::net::TcpStream,
    status_code: u16,
    status_text: &str,
    payload: &T,
) {
    let body = serde_json::to_vec(payload).unwrap_or_else(|_| b"{}".to_vec());
    let header = format!(
        "HTTP/1.1 {status_code} {status_text}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n",
        body.len()
    );
    let _ = stream.write_all(header.as_bytes()).await;
    let _ = stream.write_all(&body).await;
    let _ = stream.flush().await;
}

/// Starts the local background control daemon listening on `127.0.0.1:0` and writing `.daemon/daemon-state.json`.
pub async fn run_local_control_server(
    workspace_root: PathBuf,
    provider: ProviderKind,
    mut external_shutdown: watch::Receiver<bool>,
) -> Result<(), DaemonError> {
    let meta_dir = daemon_meta_dir(&workspace_root);
    fs::create_dir_all(&meta_dir)?;

    let listener = TcpListener::bind("127.0.0.1:0").await?;
    let local_addr = listener.local_addr()?.to_string();
    let token = generate_control_token(&workspace_root)?;
    let started_at = Utc::now().to_rfc3339();
    let version = env!("CARGO_PKG_VERSION").to_string();

    let state = LocalDaemonState {
        pid: std::process::id(),
        control_addr: local_addr.clone(),
        control_token: token.clone(),
        provider,
        workspace_root: workspace_root.clone(),
        started_at: started_at.clone(),
        version: version.clone(),
    };

    let state_file = daemon_state_file(&workspace_root);
    let state_bytes = serde_json::to_vec_pretty(&state)?;
    #[cfg(unix)]
    {
        use std::io::Write as _;
        use std::os::unix::fs::OpenOptionsExt;
        let mut f = fs::OpenOptions::new()
            .create(true)
            .write(true)
            .truncate(true)
            .mode(0o600)
            .open(&state_file)?;
        f.write_all(&state_bytes)?;
    }
    #[cfg(not(unix))]
    {
        fs::write(&state_file, state_bytes)?;
    }

    let completed = Arc::new(AtomicU64::new(0));
    let last_dispatch = Arc::new(Mutex::new(None::<i64>));
    let (stop_tx, mut stop_rx) = watch::channel(false);

    loop {
        tokio::select! {
            _ = external_shutdown.changed() => {
                if *external_shutdown.borrow() {
                    break;
                }
            }
            _ = stop_rx.changed() => {
                if *stop_rx.borrow() {
                    break;
                }
            }
            accept_res = listener.accept() => {
                let (mut sock, _) = match accept_res {
                    Ok(pair) => pair,
                    Err(_) => continue,
                };
                let token_expected = token.clone();
                let ws_root = workspace_root.clone();
                let started = started_at.clone();
                let ver = version.clone();
                let addr_copy = local_addr.clone();
                let completed_ref = Arc::clone(&completed);
                let last_ref = Arc::clone(&last_dispatch);
                let stop_sender = stop_tx.clone();

                tokio::spawn(async move {
                    let (method, path, body) = match read_authenticated_http_request(&mut sock, &token_expected).await {
                        Ok(Ok(req)) => req,
                        Ok(Err((code, status_txt, msg))) => {
                            write_json_response(
                                &mut sock,
                                code,
                                status_txt,
                                &serde_json::json!({"error": msg}),
                            )
                            .await;
                            return;
                        }
                        Err(_) => return,
                    };

                    match (method.as_str(), path.as_str()) {
                        ("GET", "/status") => {
                            let status = LocalDaemonStatus {
                                running: true,
                                pid: Some(std::process::id()),
                                control_addr: Some(addr_copy),
                                provider: Some(provider.as_str().to_string()),
                                workspace_root: ws_root,
                                started_at: Some(started),
                                completed_dispatches: completed_ref.load(Ordering::SeqCst),
                                last_dispatch_id: *last_ref.lock().unwrap(),
                                version: ver,
                            };
                            write_json_response(&mut sock, 200, "OK", &status).await;
                        }
                        ("POST", "/dispatch") => {
                            match serde_json::from_slice::<DispatchAssignment>(&body) {
                                Ok(assignment) => {
                                    match execute_assignment_locally(&ws_root, provider, &assignment).await {
                                        Ok(receipt) => {
                                            completed_ref.fetch_add(1, Ordering::SeqCst);
                                            *last_ref.lock().unwrap() = Some(assignment.dispatch_id);
                                            write_json_response(&mut sock, 200, "OK", &receipt).await;
                                        }
                                        Err(e) => {
                                            write_json_response(
                                                &mut sock,
                                                500,
                                                "Internal Server Error",
                                                &serde_json::json!({"error": e.to_string()}),
                                            )
                                            .await;
                                        }
                                    }
                                }
                                Err(e) => {
                                    write_json_response(
                                        &mut sock,
                                        400,
                                        "Bad Request",
                                        &serde_json::json!({"error": format!("invalid assignment JSON: {e}")}),
                                    )
                                    .await;
                                }
                            }
                        }
                        ("POST", "/stop") => {
                            write_json_response(
                                &mut sock,
                                200,
                                "OK",
                                &serde_json::json!({"stopped": true}),
                            )
                            .await;
                            let _ = stop_sender.send(true);
                        }
                        _ => {
                            write_json_response(
                                &mut sock,
                                404,
                                "Not Found",
                                &serde_json::json!({"error": "unknown control endpoint"}),
                            )
                            .await;
                        }
                    }
                });
            }
        }
    }

    let _ = fs::remove_file(&state_file);
    Ok(())
}

pub fn load_local_daemon_state(workspace_root: &Path) -> Option<LocalDaemonState> {
    let path = daemon_state_file(workspace_root);
    let raw = fs::read_to_string(path).ok()?;
    serde_json::from_str(&raw).ok()
}

/// Queries the live status of the local daemon under `workspace_root` over loopback IPC.
pub async fn query_local_status(workspace_root: &Path) -> LocalDaemonStatus {
    let version = env!("CARGO_PKG_VERSION").to_string();
    let Some(state) = load_local_daemon_state(workspace_root) else {
        return LocalDaemonStatus {
            running: false,
            pid: None,
            control_addr: None,
            provider: None,
            workspace_root: workspace_root.to_path_buf(),
            started_at: None,
            completed_dispatches: 0,
            last_dispatch_id: None,
            version,
        };
    };

    let client = reqwest::Client::builder()
        .timeout(std::time::Duration::from_secs(2))
        .build()
        .unwrap_or_default();
    let url = format!("http://{}/status", state.control_addr);
    match client
        .get(&url)
        .header(CONTROL_TOKEN_HEADER, &state.control_token)
        .send()
        .await
    {
        Ok(resp) if resp.status().is_success() => {
            if let Ok(live) = resp.json::<LocalDaemonStatus>().await {
                return live;
            }
        }
        _ => {}
    }

    // Stale state file from exited process: clean up quietly
    let _ = fs::remove_file(daemon_state_file(workspace_root));
    LocalDaemonStatus {
        running: false,
        pid: None,
        control_addr: None,
        provider: None,
        workspace_root: workspace_root.to_path_buf(),
        started_at: None,
        completed_dispatches: 0,
        last_dispatch_id: None,
        version,
    }
}

/// Stops a running local background daemon via its loopback control endpoint.
pub async fn stop_local_daemon(workspace_root: &Path) -> Result<bool, DaemonError> {
    let Some(state) = load_local_daemon_state(workspace_root) else {
        return Ok(false);
    };
    let client = reqwest::Client::builder()
        .timeout(std::time::Duration::from_secs(3))
        .build()
        .unwrap_or_default();
    let url = format!("http://{}/stop", state.control_addr);
    let stopped = match client
        .post(&url)
        .header(CONTROL_TOKEN_HEADER, &state.control_token)
        .send()
        .await
    {
        Ok(resp) => resp.status().is_success(),
        Err(_) => false,
    };
    let _ = fs::remove_file(daemon_state_file(workspace_root));
    Ok(stopped)
}

/// Submits a `DispatchAssignment` to a running local background daemon, or executes directly if no daemon is running.
pub async fn submit_local_dispatch(
    workspace_root: &Path,
    fallback_provider: ProviderKind,
    assignment: &DispatchAssignment,
) -> Result<LocalDispatchReceipt, DaemonError> {
    if let Some(state) = load_local_daemon_state(workspace_root) {
        let client = reqwest::Client::builder()
            .timeout(std::time::Duration::from_secs(600))
            .build()
            .unwrap_or_default();
        let url = format!("http://{}/dispatch", state.control_addr);
        if let Ok(resp) = client
            .post(&url)
            .header(CONTROL_TOKEN_HEADER, &state.control_token)
            .json(assignment)
            .send()
            .await
        {
            if resp.status().is_success() {
                return resp
                    .json::<LocalDispatchReceipt>()
                    .await
                    .map_err(|e| DaemonError::Protocol(e.to_string()));
            }
        }
    }

    execute_assignment_locally(workspace_root, fallback_provider, assignment).await
}
