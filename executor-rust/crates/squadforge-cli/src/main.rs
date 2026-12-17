use squadforge_daemon::{
    query_local_status, run_local_control_server, run_ws_daemon, stop_local_daemon,
    submit_local_dispatch, DaemonConfig, DaemonRuntimeOptions, MemoryMode,
};
use squadforge_protocol::{ArtifactVo, CliApiResult, DispatchAssignment};
use squadforge_providers::{create_provider, ProviderKind};
use clap::{Parser, Subcommand};
use reqwest::multipart::{Form, Part};
use serde::Serialize;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Stdio;
use std::str::FromStr;
use std::time::Duration;
use thiserror::Error;
use tokio::sync::watch;
use url::Url;

/// SquadForge Rust Client Runtime & Sandboxed Multi-CLI Executor.
#[derive(Debug, Parser)]
#[command(name = "squadforge", version, about = "SquadForge Rust Client Runtime & Executor")]
pub struct Cli {
    #[command(subcommand)]
    pub command: Commands,
}

#[derive(Debug, Subcommand)]
pub enum Commands {
    /// Connect executor in foreground to the SquadForge platform WebSocket endpoint
    Connect {
        #[arg(long = "server-ws-url", visible_alias = "ws-url", env = "SQUADFORGE_SERVER_WS_URL")]
        server_ws_url: String,
        #[arg(long, env = "SQUADFORGE_EXECUTOR_ID")]
        executor_id: i64,
        #[arg(long, env = "SQUADFORGE_EXECUTOR_TOKEN")]
        token: String,
        #[arg(long, env = "SQUADFORGE_PROVIDER", default_value = "qoder")]
        provider: ProviderKind,
        #[arg(long, default_value_t = 10)]
        max_tasks: u32,
        #[arg(long)]
        workspace_root: Option<PathBuf>,
        #[arg(long)]
        model: Option<String>,
        #[arg(long)]
        reasoning_effort: Option<String>,
        #[arg(long)]
        context_window: Option<u64>,
        #[arg(long, default_value = "platform")]
        memory_mode: String,
        #[arg(long)]
        name: Option<String>,
        #[arg(long)]
        token_aware_enable: bool,
        #[arg(long)]
        debug: bool,
    },
    /// Start background local runtime daemon
    Start {
        #[arg(long, env = "SQUADFORGE_PROVIDER", default_value = "qoder")]
        provider: ProviderKind,
        #[arg(long, env = "SQUADFORGE_WORKSPACE_ROOT")]
        workspace_root: Option<PathBuf>,
        #[arg(long, hide = true)]
        daemon_worker: bool,
    },
    /// Stop background local runtime daemon
    Stop {
        #[arg(long, env = "SQUADFORGE_WORKSPACE_ROOT")]
        workspace_root: Option<PathBuf>,
    },
    /// Show daemon status and health information
    Status {
        #[arg(long, env = "SQUADFORGE_WORKSPACE_ROOT")]
        workspace_root: Option<PathBuf>,
        #[arg(long)]
        json: bool,
    },
    /// Submit a local assignment JSON file to the daemon
    Dispatch {
        assignment: PathBuf,
        #[arg(long, env = "SQUADFORGE_PROVIDER", default_value = "mock")]
        provider: ProviderKind,
        #[arg(long, env = "SQUADFORGE_WORKSPACE_ROOT")]
        workspace_root: Option<PathBuf>,
        #[arg(long)]
        json: bool,
    },
    /// Install or update daemon binary and start
    Install {
        #[arg(long)]
        force: bool,
        #[arg(long, env = "SQUADFORGE_PROVIDER", default_value = "mock")]
        provider: ProviderKind,
        #[arg(long, env = "SQUADFORGE_WORKSPACE_ROOT")]
        workspace_root: Option<PathBuf>,
    },
    /// Upload or download workitem attachments using MCP-issued temporary tokens
    Workitem {
        #[command(subcommand)]
        action: WorkitemCommands,
    },
}

#[derive(Debug, Subcommand)]
pub enum WorkitemCommands {
    /// Upload local file(s) to a workitem
    Upload {
        #[arg(long = "id", visible_alias = "workitem-id")]
        id: i64,
        #[arg(long = "file", required = true)]
        files: Vec<PathBuf>,
        #[arg(long, env = "SQUADFORGE_SERVER_URL")]
        server_url: Option<String>,
        #[arg(long)]
        json: bool,
    },
    /// Download attachment(s) from a workitem
    Download {
        #[arg(long = "id", visible_alias = "workitem-id")]
        id: i64,
        #[arg(long)]
        output_dir: PathBuf,
        #[arg(long = "file")]
        files: Vec<String>,
        #[arg(long, env = "SQUADFORGE_SERVER_URL")]
        server_url: Option<String>,
        #[arg(long)]
        json: bool,
    },
}

#[derive(Debug, Error)]
pub enum CliError {
    #[error("{0}")]
    Message(String),
    #[error("daemon error: {0}")]
    Daemon(#[from] squadforge_daemon::DaemonError),
    #[error("http error: {0}")]
    Http(#[from] reqwest::Error),
    #[error("io error: {0}")]
    Io(#[from] std::io::Error),
    #[error("json error: {0}")]
    Json(#[from] serde_json::Error),
}

fn user_home_dir() -> PathBuf {
    std::env::var_os("USERPROFILE")
        .or_else(|| std::env::var_os("HOME"))
        .map(PathBuf::from)
        .unwrap_or_else(|| std::env::current_dir().unwrap_or_else(|_| PathBuf::from(".")))
}

fn resolve_connect_workspace_root(
    explicit: Option<PathBuf>,
    provider: ProviderKind,
    executor_id: i64,
) -> PathBuf {
    explicit.unwrap_or_else(|| {
        user_home_dir().join(format!(
            "squadforge_workspaces_{}_{}",
            provider.as_str(),
            executor_id
        ))
    })
}

fn resolve_local_workspace_root(explicit: Option<PathBuf>) -> PathBuf {
    explicit.unwrap_or_else(|| user_home_dir().join("squadforge_local_workspace"))
}

fn resolve_required_env_or_arg(opt: Option<String>, env_name: &str) -> Result<String, CliError> {
    let val = match opt {
        Some(s) if !s.trim().is_empty() => s,
        _ => std::env::var(env_name).unwrap_or_default(),
    };
    let trimmed = val.trim().to_string();
    if trimmed.is_empty() {
        return Err(CliError::Message(format!(
            "missing required configuration {env_name}"
        )));
    }
    Ok(trimmed)
}

fn sanitize_download_filename(raw_name: &str) -> Result<String, CliError> {
    let normalized = raw_name.replace('\\', "/");
    let basename = normalized
        .rsplit('/')
        .next()
        .unwrap_or("")
        .trim();
    if basename.is_empty() || basename == "." || basename == ".." || basename.contains('\0') {
        return Err(CliError::Message(format!(
            "unsafe attachment filename rejected: {raw_name}"
        )));
    }
    Ok(basename.to_string())
}

fn parse_artifact_list_response(body: &str) -> Result<Vec<ArtifactVo>, CliError> {
    if let Ok(envelope) = serde_json::from_str::<CliApiResult<Vec<ArtifactVo>>>(body) {
        if !envelope.is_ok() {
            return Err(CliError::Message(format!(
                "server rejected request (code={}): {}",
                envelope.code.unwrap_or_else(|| "ERROR".to_string()),
                envelope
                    .message
                    .unwrap_or_else(|| "request failed".to_string())
            )));
        }
        return Ok(envelope.data.unwrap_or_default());
    }
    let direct: Vec<ArtifactVo> = serde_json::from_str(body)?;
    Ok(direct)
}

/// Uploads local requirement document(s) via `POST <server>/api/cli/workitems/<id>/requirement-documents`.
pub async fn run_workitem_upload(
    client: &reqwest::Client,
    server_url: &str,
    upload_token: &str,
    workitem_id: i64,
    files: &[PathBuf],
) -> Result<Vec<ArtifactVo>, CliError> {
    if files.is_empty() {
        return Err(CliError::Message(
            "at least one --file must be specified".to_string(),
        ));
    }

    let mut form = Form::new();
    for file_path in files {
        if !file_path.is_file() {
            return Err(CliError::Message(format!(
                "file does not exist: {}",
                file_path.display()
            )));
        }
        let file_name = file_path
            .file_name()
            .ok_or_else(|| CliError::Message(format!("invalid filename: {}", file_path.display())))?
            .to_string_lossy()
            .to_string();
        let bytes = fs::read(file_path)?;
        let part = Part::bytes(bytes).file_name(file_name);
        form = form.part("files", part);
    }

    let endpoint = format!(
        "{}/api/cli/workitems/{workitem_id}/requirement-documents",
        server_url.trim_end_matches('/')
    );
    let resp = client
        .post(&endpoint)
        .bearer_auth(upload_token.trim())
        .multipart(form)
        .send()
        .await?;
    let status = resp.status();
    let body = resp.text().await?;
    if !status.is_success() {
        return Err(CliError::Message(format!(
            "upload failed with HTTP {}: {}",
            status.as_u16(),
            body
        )));
    }
    parse_artifact_list_response(&body)
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct DownloadedDocument {
    pub id: i64,
    pub name: String,
    pub path: PathBuf,
    pub size_bytes: u64,
}

/// Downloads workitem requirement documents from `/api/cli/workitems/<id>/requirement-documents/index` and `/content`.
pub async fn run_workitem_download(
    client: &reqwest::Client,
    server_url: &str,
    download_token: &str,
    workitem_id: i64,
    output_dir: &Path,
    requested_files: &[String],
) -> Result<Vec<DownloadedDocument>, CliError> {
    let base = server_url.trim_end_matches('/');
    let index_url = format!("{base}/api/cli/workitems/{workitem_id}/requirement-documents/index");
    let index_resp = client
        .get(&index_url)
        .bearer_auth(download_token.trim())
        .send()
        .await?;
    let status = index_resp.status();
    let index_body = index_resp.text().await?;
    if !status.is_success() {
        return Err(CliError::Message(format!(
            "download index failed with HTTP {}: {}",
            status.as_u16(),
            index_body
        )));
    }
    let all_docs = parse_artifact_list_response(&index_body)?;

    let selected: Vec<ArtifactVo> = if requested_files.is_empty() {
        all_docs
    } else {
        let mut matched = Vec::new();
        for selector in requested_files {
            let sel = selector.trim();
            let found = all_docs.iter().find(|doc| {
                doc.name == sel
                    || doc.id.to_string() == sel
                    || doc
                        .name
                        .replace('\\', "/")
                        .rsplit('/')
                        .next()
                        .map(|b| b == sel)
                        .unwrap_or(false)
            });
            match found {
                Some(doc) => {
                    if !matched.iter().any(|m: &ArtifactVo| m.id == doc.id && m.name == doc.name) {
                        matched.push(doc.clone());
                    }
                }
                None => {
                    return Err(CliError::Message(format!(
                        "requested attachment '{sel}' not found on workitem {workitem_id}"
                    )));
                }
            }
        }
        matched
    };

    fs::create_dir_all(output_dir)?;
    let mut downloaded = Vec::with_capacity(selected.len());

    for doc in selected {
        let content_url = if doc.id > 0 {
            format!(
                "{base}/api/cli/workitems/{workitem_id}/requirement-documents/{}/content",
                doc.id
            )
        } else {
            let mut fallback = Url::parse(&format!(
                "{base}/api/cli/workitems/{workitem_id}/requirement-documents/content"
            ))
            .map_err(|e| CliError::Message(format!("invalid server URL: {e}")))?;
            fallback.query_pairs_mut().append_pair("name", &doc.name);
            fallback.to_string()
        };

        let content_resp = client
            .get(&content_url)
            .bearer_auth(download_token.trim())
            .send()
            .await?;
        if !content_resp.status().is_success() {
            let code = content_resp.status().as_u16();
            let err_txt = content_resp.text().await.unwrap_or_default();
            return Err(CliError::Message(format!(
                "download content for '{}' failed with HTTP {code}: {err_txt}",
                doc.name
            )));
        }
        let bytes = content_resp.bytes().await?;
        let safe_name = sanitize_download_filename(&doc.name)?;
        let dest = output_dir.join(safe_name);
        fs::write(&dest, &bytes)?;
        downloaded.push(DownloadedDocument {
            id: doc.id,
            name: doc.name,
            path: dest,
            size_bytes: bytes.len() as u64,
        });
    }

    Ok(downloaded)
}

async fn spawn_background_daemon(
    workspace_root: &Path,
    provider: ProviderKind,
) -> Result<(), CliError> {
    create_provider(provider)
        .check_available()
        .map_err(|e| CliError::Message(e.to_string()))?;

    let existing = query_local_status(workspace_root).await;
    if existing.running {
        println!(
            "squadforge daemon already running (pid={}, provider={}, addr={})",
            existing.pid.unwrap_or(0),
            existing.provider.unwrap_or_else(|| provider.to_string()),
            existing.control_addr.unwrap_or_default()
        );
        return Ok(());
    }

    fs::create_dir_all(workspace_root)?;
    let exe = std::env::current_exe()?;
    let mut cmd = std::process::Command::new(exe);
    cmd.args([
        "start",
        "--provider",
        provider.as_str(),
        "--workspace-root",
        &workspace_root.to_string_lossy(),
        "--daemon-worker",
    ])
    .stdin(Stdio::null())
    .stdout(Stdio::null())
    .stderr(Stdio::null());

    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        const CREATE_NO_WINDOW: u32 = 0x0800_0000;
        const DETACHED_PROCESS: u32 = 0x0000_0008;
        cmd.creation_flags(CREATE_NO_WINDOW | DETACHED_PROCESS);
    }

    let _child = cmd.spawn()?;

    for _ in 0..50 {
        tokio::time::sleep(Duration::from_millis(100)).await;
        let status = query_local_status(workspace_root).await;
        if status.running {
            println!(
                "squadforge daemon started (pid={}, provider={}, workspace={})",
                status.pid.unwrap_or(0),
                provider.as_str(),
                workspace_root.display()
            );
            return Ok(());
        }
    }

    Err(CliError::Message(
        "timed out waiting for background daemon to report healthy status".to_string(),
    ))
}

async fn execute_cli(cli: Cli) -> Result<(), CliError> {
    match cli.command {
        Commands::Connect {
            server_ws_url,
            executor_id,
            token,
            provider,
            max_tasks,
            workspace_root,
            model,
            reasoning_effort,
            context_window,
            memory_mode,
            name,
            token_aware_enable: _,
            debug,
        } => {
            create_provider(provider)
                .check_available()
                .map_err(|e| CliError::Message(e.to_string()))?;

            let parsed_memory =
                MemoryMode::from_str(&memory_mode).map_err(CliError::Message)?;
            let ws_root = resolve_connect_workspace_root(workspace_root, provider, executor_id);
            let runtime_name =
                name.unwrap_or_else(|| format!("{}-{executor_id}", provider.as_str()));

            let config = DaemonConfig {
                server_ws_url,
                executor_id,
                executor_token: token,
                provider,
                max_tasks,
                workspace_root: ws_root,
                context_window,
                memory_mode: parsed_memory,
                name: runtime_name,
                debug,
            };
            config
                .validate()
                .map_err(squadforge_daemon::DaemonError::from)?;

            let options = DaemonRuntimeOptions {
                model,
                reasoning_effort,
                enable_process_respawn: true,
                upgrade_bin_dir: std::env::var("SQUADFORGE_UPGRADE_BIN_DIR")
                    .ok()
                    .filter(|s| !s.trim().is_empty())
                    .map(PathBuf::from),
                ..Default::default()
            };

            let (shutdown_tx, shutdown_rx) = watch::channel(false);
            tokio::spawn(async move {
                if tokio::signal::ctrl_c().await.is_ok() {
                    let _ = shutdown_tx.send(true);
                }
            });

            if debug {
                eprintln!(
                    "[squadforge] connecting executor {} ({}) to {}",
                    config.executor_id, config.name, config.server_ws_url
                );
            }
            run_ws_daemon(config, options, shutdown_rx).await?;
            Ok(())
        }
        Commands::Start {
            provider,
            workspace_root,
            daemon_worker,
        } => {
            let ws_root = resolve_local_workspace_root(workspace_root);
            if daemon_worker {
                let (shutdown_tx, shutdown_rx) = watch::channel(false);
                tokio::spawn(async move {
                    if tokio::signal::ctrl_c().await.is_ok() {
                        let _ = shutdown_tx.send(true);
                    }
                });
                run_local_control_server(ws_root, provider, shutdown_rx).await?;
                Ok(())
            } else {
                spawn_background_daemon(&ws_root, provider).await
            }
        }
        Commands::Stop { workspace_root } => {
            let ws_root = resolve_local_workspace_root(workspace_root);
            let stopped = stop_local_daemon(&ws_root).await?;
            if stopped {
                println!("squadforge daemon stopped");
            } else {
                println!("squadforge daemon is not running");
            }
            Ok(())
        }
        Commands::Status {
            workspace_root,
            json,
        } => {
            let ws_root = resolve_local_workspace_root(workspace_root);
            let status = query_local_status(&ws_root).await;
            if json {
                println!("{}", serde_json::to_string_pretty(&status)?);
            } else if status.running {
                println!(
                    "status: running\npid: {}\nprovider: {}\ncontrol: {}\nworkspace: {}\ncompletedDispatches: {}",
                    status.pid.unwrap_or(0),
                    status.provider.unwrap_or_default(),
                    status.control_addr.unwrap_or_default(),
                    status.workspace_root.display(),
                    status.completed_dispatches
                );
            } else {
                println!(
                    "status: stopped\nworkspace: {}\nversion: {}",
                    status.workspace_root.display(),
                    status.version
                );
            }
            Ok(())
        }
        Commands::Dispatch {
            assignment,
            provider,
            workspace_root,
            json,
        } => {
            let ws_root = resolve_local_workspace_root(workspace_root);
            let raw = fs::read_to_string(&assignment)?;
            let parsed: DispatchAssignment = serde_json::from_str(&raw)?;
            let receipt = submit_local_dispatch(&ws_root, provider, &parsed).await?;
            if json {
                println!("{}", serde_json::to_string_pretty(&receipt)?);
            } else {
                println!(
                    "dispatch {}: {} ({})",
                    receipt.dispatch_id,
                    if receipt.success { "SUCCEEDED" } else { "FAILED" },
                    if receipt.success {
                        &receipt.result_summary
                    } else {
                        receipt.error.as_deref().unwrap_or("failed")
                    }
                );
            }
            if !receipt.success {
                return Err(CliError::Message(
                    receipt
                        .error
                        .unwrap_or_else(|| "local dispatch execution failed".to_string()),
                ));
            }
            Ok(())
        }
        Commands::Install {
            force,
            provider,
            workspace_root,
        } => {
            let ws_root = resolve_local_workspace_root(workspace_root);
            let bin_dir = ws_root.join("bin");
            fs::create_dir_all(&bin_dir)?;
            let current = std::env::current_exe()?;
            let bin_name = if cfg!(windows) {
                "squadforge.exe"
            } else {
                "squadforge"
            };
            let dest = bin_dir.join(bin_name);
            if dest != current && (force || !dest.exists()) {
                fs::copy(&current, &dest)?;
            }
            println!("installed squadforge binary at {}", dest.display());
            spawn_background_daemon(&ws_root, provider).await
        }
        Commands::Workitem { action } => {
            let client = reqwest::Client::new();
            match action {
                WorkitemCommands::Upload {
                    id,
                    files,
                    server_url,
                    json,
                } => {
                    let srv = resolve_required_env_or_arg(server_url, "SQUADFORGE_SERVER_URL")?;
                    let tok = resolve_required_env_or_arg(None, "SQUADFORGE_UPLOAD_TOKEN")?;
                    let uploaded = run_workitem_upload(&client, &srv, &tok, id, &files).await?;
                    if json {
                        println!("{}", serde_json::to_string_pretty(&uploaded)?);
                    } else {
                        println!(
                            "uploaded {} document(s) to workitem {}",
                            uploaded.len(),
                            id
                        );
                        for item in &uploaded {
                            println!("  - [{}] {}", item.id, item.name);
                        }
                    }
                    Ok(())
                }
                WorkitemCommands::Download {
                    id,
                    output_dir,
                    files,
                    server_url,
                    json,
                } => {
                    let srv = resolve_required_env_or_arg(server_url, "SQUADFORGE_SERVER_URL")?;
                    let tok = resolve_required_env_or_arg(None, "SQUADFORGE_DOWNLOAD_TOKEN")?;
                    let saved =
                        run_workitem_download(&client, &srv, &tok, id, &output_dir, &files).await?;
                    if json {
                        println!("{}", serde_json::to_string_pretty(&saved)?);
                    } else {
                        println!(
                            "downloaded {} document(s) from workitem {} into {}",
                            saved.len(),
                            id,
                            output_dir.display()
                        );
                        for item in &saved {
                            println!("  - {} ({} bytes)", item.path.display(), item.size_bytes);
                        }
                    }
                    Ok(())
                }
            }
        }
    }
}

#[tokio::main]
async fn main() {
    let cli = Cli::parse();
    if let Err(err) = execute_cli(cli).await {
        eprintln!("Error: {err}");
        std::process::exit(1);
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use tokio::io::{AsyncReadExt, AsyncWriteExt};
    use tokio::net::TcpListener;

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
    fn parses_server_generated_connect_command_with_ws_url_and_token_aware() {
        let cli = Cli::try_parse_from([
            "squadforge",
            "connect",
            "--ws-url",
            "ws://127.0.0.1:7001/ws/executor",
            "--token",
            "exec-tok-123",
            "--executor-id",
            "42",
            "--provider",
            "qoder",
            "--memory-mode",
            "platform",
            "--max-tasks",
            "3",
            "--model",
            "auto",
            "--reasoning-effort",
            "medium",
            "--context-window",
            "260000",
            "--token-aware-enable",
            "--debug",
        ])
        .expect("must parse server-generated connect command");
        match cli.command {
            Commands::Connect {
                server_ws_url,
                executor_id,
                token,
                max_tasks,
                context_window,
                token_aware_enable,
                debug,
                ..
            } => {
                assert_eq!(server_ws_url, "ws://127.0.0.1:7001/ws/executor");
                assert_eq!(executor_id, 42);
                assert_eq!(token, "exec-tok-123");
                assert_eq!(max_tasks, 3);
                assert_eq!(context_window, Some(260000));
                assert!(token_aware_enable);
                assert!(debug);
            }
            _ => panic!("expected Connect subcommand"),
        }

        for (prov_str, expected_kind) in [
            ("claude", ProviderKind::Claude),
            ("codex", ProviderKind::Codex),
            ("cursor", ProviderKind::Cursor),
            ("gemini", ProviderKind::Gemini),
            ("opencode", ProviderKind::OpenCode),
            ("custom", ProviderKind::Custom),
        ] {
            let parsed = Cli::try_parse_from([
                "squadforge",
                "connect",
                "--ws-url",
                "ws://127.0.0.1:7001/ws/executor",
                "--token",
                "exec-tok-multi",
                "--executor-id",
                "99",
                "--provider",
                prov_str,
                "--memory-mode",
                "provider-local",
                "--max-tasks",
                "4",
            ])
            .expect("must parse non-Qoder minimal server-generated connect command");
            match parsed.command {
                Commands::Connect {
                    provider,
                    model,
                    token_aware_enable,
                    max_tasks,
                    ..
                } => {
                    assert_eq!(provider, expected_kind);
                    assert_eq!(model, None);
                    assert!(!token_aware_enable);
                    assert_eq!(max_tasks, 4);
                }
                _ => panic!("expected Connect subcommand"),
            }
        }
    }

    #[test]
    fn parses_workitem_upload_multi_file_and_workitem_id_alias() {
        let cli = Cli::try_parse_from([
            "squadforge",
            "workitem",
            "upload",
            "--id",
            "500001",
            "--file",
            "prd.md",
            "--file",
            "arch.png",
        ])
        .expect("must parse multi-file upload");
        match cli.command {
            Commands::Workitem {
                action: WorkitemCommands::Upload { id, files, .. },
            } => {
                assert_eq!(id, 500001);
                assert_eq!(files.len(), 2);
            }
            _ => panic!("unexpected command variant"),
        }

        let mcp_style = Cli::try_parse_from([
            "squadforge",
            "workitem",
            "download",
            "--server-url",
            "https://aw.example.com",
            "--workitem-id",
            "500002",
            "--output-dir",
            "./docs",
            "--file",
            "spec.md",
            "--json",
        ])
        .expect("must parse MCP-minted download command");
        match mcp_style.command {
            Commands::Workitem {
                action:
                    WorkitemCommands::Download {
                        id,
                        files,
                        server_url,
                        json,
                        ..
                    },
            } => {
                assert_eq!(id, 500002);
                assert_eq!(files, vec!["spec.md".to_string()]);
                assert_eq!(server_url.as_deref(), Some("https://aw.example.com"));
                assert!(json);
            }
            _ => panic!("unexpected command variant"),
        }
    }

    #[tokio::test]
    async fn workitem_upload_and_download_roundtrip_against_local_http_server() {
        let tmp = test_tempdir();
        let src_dir = tmp.path().join("src_docs");
        fs::create_dir_all(&src_dir).unwrap();
        let f1 = src_dir.join("prd.md");
        let f2 = src_dir.join("design.txt");
        fs::write(&f1, "# Requirement Document\nDetails here.").unwrap();
        fs::write(&f2, "System design notes").unwrap();

        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();

        let srv = tokio::spawn(async move {
            loop {
                let Ok((mut sock, _)) = listener.accept().await else {
                    break;
                };
                tokio::spawn(async move {
                    let mut buf = Vec::new();
                    let mut chunk = [0u8; 4096];
                    let header_end;
                    loop {
                        let Ok(n) = sock.read(&mut chunk).await else {
                            return;
                        };
                        if n == 0 {
                            return;
                        }
                        buf.extend_from_slice(&chunk[..n]);
                        if let Some(pos) = buf.windows(4).position(|w| w == b"\r\n\r\n") {
                            header_end = pos + 4;
                            break;
                        }
                    }
                    let hdr = String::from_utf8_lossy(&buf[..header_end]).to_string();
                    let first_line = hdr.lines().next().unwrap_or("");
                    let mut content_len = 0usize;
                    let mut auth_hdr = String::new();
                    for line in hdr.lines() {
                        if let Some((k, v)) = line.split_once(':') {
                            if k.trim().eq_ignore_ascii_case("content-length") {
                                content_len = v.trim().parse().unwrap_or(0);
                            } else if k.trim().eq_ignore_ascii_case("authorization") {
                                auth_hdr = v.trim().to_string();
                            }
                        }
                    }
                    let mut body = buf[header_end..].to_vec();
                    while body.len() < content_len {
                        let Ok(n) = sock.read(&mut chunk).await else {
                            break;
                        };
                        if n == 0 {
                            break;
                        }
                        body.extend_from_slice(&chunk[..n]);
                    }

                    if first_line.starts_with("POST /api/cli/workitems/500001/requirement-documents ") {
                        assert_eq!(auth_hdr, "Bearer awupload_test_tok");
                        let body_text = String::from_utf8_lossy(&body);
                        assert!(body_text.contains("prd.md"));
                        assert!(body_text.contains("design.txt"));
                        let payload = serde_json::json!({
                            "success": true,
                            "code": "0",
                            "data": [
                                {"id": 91, "workitemId": 500001, "name": "prd.md", "size": 36},
                                {"id": 92, "workitemId": 500001, "name": "design.txt", "size": 19}
                            ]
                        })
                        .to_string();
                        let resp = format!(
                            "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                            payload.len(),
                            payload
                        );
                        let _ = sock.write_all(resp.as_bytes()).await;
                    } else if first_line
                        .starts_with("GET /api/cli/workitems/500001/requirement-documents/index ")
                    {
                        assert_eq!(auth_hdr, "Bearer awdownload_test_tok");
                        let payload = serde_json::json!({
                            "success": true,
                            "data": [
                                {"id": 91, "workitemId": 500001, "name": "prd.md", "size": 36},
                                {"id": 92, "workitemId": 500001, "name": "design.txt", "size": 19}
                            ]
                        })
                        .to_string();
                        let resp = format!(
                            "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                            payload.len(),
                            payload
                        );
                        let _ = sock.write_all(resp.as_bytes()).await;
                    } else if first_line.starts_with(
                        "GET /api/cli/workitems/500001/requirement-documents/91/content ",
                    ) {
                        assert_eq!(auth_hdr, "Bearer awdownload_test_tok");
                        let content = b"# Requirement Document\nDetails here.";
                        let resp = format!(
                            "HTTP/1.1 200 OK\r\nContent-Type: text/markdown\r\nContent-Length: {}\r\nConnection: close\r\n\r\n",
                            content.len()
                        );
                        let _ = sock.write_all(resp.as_bytes()).await;
                        let _ = sock.write_all(content).await;
                    }
                });
            }
        });

        let client = reqwest::Client::new();
        let base_url = format!("http://{addr}");

        let uploaded = run_workitem_upload(
            &client,
            &base_url,
            "awupload_test_tok",
            500001,
            &[f1, f2],
        )
        .await
        .unwrap();
        assert_eq!(uploaded.len(), 2);
        assert_eq!(uploaded[0].id, 91);

        let out_dir = tmp.path().join("downloaded_docs");
        let saved = run_workitem_download(
            &client,
            &base_url,
            "awdownload_test_tok",
            500001,
            &out_dir,
            &["prd.md".to_string()],
        )
        .await
        .unwrap();
        assert_eq!(saved.len(), 1);
        assert_eq!(
            fs::read_to_string(out_dir.join("prd.md")).unwrap(),
            "# Requirement Document\nDetails here."
        );

        srv.abort();
    }
}
