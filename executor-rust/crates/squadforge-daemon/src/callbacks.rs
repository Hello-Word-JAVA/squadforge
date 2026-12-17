use squadforge_capsule::{compute_sha256_hex, MountedCapsule};
use squadforge_protocol::{
    ArtifactUploadReceipt, DebugLogReport, DebugLogUploadRequest, DebugLogUploadResponse,
    ExpectedDeliverable, WsFrame,
};
use squadforge_providers::collect_deliverable_files;
use squadforge_sandbox::CapturedDebugLog;
use reqwest::multipart::{Form, Part};
use serde::{Deserialize, Serialize};
use serde_json::json;
use std::collections::HashMap;
use std::fs;
use std::path::PathBuf;
use thiserror::Error;
use url::Url;

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct PendingDeliverableFile {
    pub logical_path: String,
    pub disk_path: PathBuf,
    pub sha256: String,
    pub size_bytes: u64,
}

impl PendingDeliverableFile {
    pub fn to_expected(&self) -> ExpectedDeliverable {
        ExpectedDeliverable {
            path: self.logical_path.clone(),
            sha256: self.sha256.clone(),
            size_bytes: self.size_bytes,
        }
    }
}

#[derive(Debug, Error)]
pub enum DeliverableUploadError {
    #[error("failed reading local deliverable files: {0}")]
    LocalRead(String),
    #[error("invalid daemon upload endpoint: {0}")]
    InvalidEndpoint(String),
    #[error("deliverable upload failed ({reason})")]
    UploadFailed {
        reason: String,
        uploaded_frames: Vec<WsFrame>,
        remaining: Vec<PendingDeliverableFile>,
        retryable: bool,
    },
}

fn build_daemon_endpoint(
    http_base: &str,
    path_suffix: &str,
    token: &str,
) -> Result<String, url::ParseError> {
    let base_trimmed = http_base.trim_end_matches('/');
    let suffix_trimmed = path_suffix.trim_start_matches('/');
    let mut url = Url::parse(&format!("{base_trimmed}/{suffix_trimmed}"))?;
    url.query_pairs_mut().append_pair("token", token);
    Ok(url.to_string())
}

/// Scans `<capsule>/deliverables/*` and strictly distinguishes "no deliverables exist" (`Ok(vec![])`)
/// from local I/O or directory read failures (`Err(...)`).
pub fn scan_deliverables(
    capsule: &MountedCapsule,
) -> Result<Vec<PendingDeliverableFile>, DeliverableUploadError> {
    if !capsule.deliverables_dir.exists() {
        return Ok(Vec::new());
    }
    let files = collect_deliverable_files(&capsule.deliverables_dir)
        .map_err(|e| DeliverableUploadError::LocalRead(e.to_string()))?;
    if files.is_empty() {
        return Ok(Vec::new());
    }

    let mut out = Vec::with_capacity(files.len());
    for file_path in files {
        let bytes = fs::read(&file_path).map_err(|e| {
            DeliverableUploadError::LocalRead(format!("{}: {e}", file_path.display()))
        })?;
        let rel_under_deliverables = file_path
            .strip_prefix(&capsule.deliverables_dir)
            .unwrap_or(file_path.as_path());
        let logical_rel = format!(
            "deliverables/{}",
            rel_under_deliverables
                .to_string_lossy()
                .replace('\\', "/")
                .trim_start_matches('/')
        );
        let sha256 = compute_sha256_hex(&bytes);
        let size_bytes = bytes.len() as u64;
        out.push(PendingDeliverableFile {
            logical_path: logical_rel,
            disk_path: file_path,
            sha256,
            size_bytes,
        });
    }
    out.sort_by(|a, b| a.logical_path.cmp(&b.logical_path));
    Ok(out)
}

/// Uploads pending deliverable files and strictly validates per-file `ACCEPTED` receipts.
/// Network errors, HTTP 5xx/429, malformed JSON receipts, empty receipts, or partial rejections
/// return `Err(DeliverableUploadError::UploadFailed { remaining, .. })` so pending files are retained and retried.
pub async fn upload_pending_deliverables(
    client: &reqwest::Client,
    http_base: &str,
    dispatch_id: i64,
    workitem_id: i64,
    token: &str,
    pending: &[PendingDeliverableFile],
) -> Result<Vec<WsFrame>, DeliverableUploadError> {
    if pending.is_empty() {
        return Ok(Vec::new());
    }

    let endpoint = build_daemon_endpoint(
        http_base,
        &format!("api/daemon/dispatches/{dispatch_id}/artifacts"),
        token,
    )
    .map_err(|e| DeliverableUploadError::InvalidEndpoint(e.to_string()))?;

    let mut meta_items = Vec::with_capacity(pending.len());
    let mut staged_bytes = Vec::with_capacity(pending.len());
    for item in pending {
        let bytes = fs::read(&item.disk_path).map_err(|e| {
            DeliverableUploadError::LocalRead(format!("{}: {e}", item.disk_path.display()))
        })?;
        meta_items.push(json!({
            "path": item.logical_path,
            "sha256": item.sha256,
            "sizeBytes": item.size_bytes,
        }));
        staged_bytes.push((item, bytes));
    }

    let meta_json =
        serde_json::to_string(&meta_items).map_err(|e| DeliverableUploadError::LocalRead(e.to_string()))?;
    let mut form = Form::new().text("filesMetadata", meta_json);
    for (item, bytes) in &staged_bytes {
        let part = Part::bytes(bytes.clone()).file_name(item.logical_path.clone());
        form = form.part("files", part);
    }

    let resp = match client.post(&endpoint).multipart(form).send().await {
        Ok(r) => r,
        Err(e) => {
            return Err(DeliverableUploadError::UploadFailed {
                reason: format!("network_error: {e}"),
                uploaded_frames: Vec::new(),
                remaining: pending.to_vec(),
                retryable: true,
            });
        }
    };

    let status = resp.status();
    if !status.is_success() {
        let retryable = status.is_server_error()
            || status.as_u16() == 408
            || status.as_u16() == 425
            || status.as_u16() == 429;
        return Err(DeliverableUploadError::UploadFailed {
            reason: format!("http_status_{}", status.as_u16()),
            uploaded_frames: Vec::new(),
            remaining: pending.to_vec(),
            retryable,
        });
    }

    let body_text = match resp.text().await {
        Ok(t) => t,
        Err(e) => {
            return Err(DeliverableUploadError::UploadFailed {
                reason: format!("read_receipt_body_failed: {e}"),
                uploaded_frames: Vec::new(),
                remaining: pending.to_vec(),
                retryable: true,
            });
        }
    };

    let parsed_receipt: ArtifactUploadReceipt = match serde_json::from_str(&body_text) {
        Ok(r) => r,
        Err(e) => {
            return Err(DeliverableUploadError::UploadFailed {
                reason: format!("invalid_receipt_json: {e}"),
                uploaded_frames: Vec::new(),
                remaining: pending.to_vec(),
                retryable: true,
            });
        }
    };

    if parsed_receipt.files.is_empty() {
        return Err(DeliverableUploadError::UploadFailed {
            reason: "empty_receipt_files".to_string(),
            uploaded_frames: Vec::new(),
            remaining: pending.to_vec(),
            retryable: true,
        });
    }

    let remote_prefix = parsed_receipt
        .remote_ref
        .unwrap_or_default()
        .trim_end_matches('/')
        .to_string();

    let mut accepted_by_path: HashMap<String, (String, u64)> = HashMap::new();
    let mut rejected_reasons: Vec<String> = Vec::new();

    for rcpt in parsed_receipt.files {
        let logical = if !rcpt.path.trim().is_empty() {
            rcpt.path.trim().replace('\\', "/")
        } else if let Some(p) = pending.get(rcpt.index) {
            p.logical_path.clone()
        } else {
            continue;
        };

        if rcpt.status.eq_ignore_ascii_case("ACCEPTED") {
            let oss_ref = rcpt
                .oss_ref
                .or(rcpt.remote_ref)
                .filter(|s| !s.trim().is_empty())
                .unwrap_or_else(|| {
                    if remote_prefix.is_empty() {
                        String::new()
                    } else {
                        format!("{remote_prefix}/{}", logical.trim_start_matches('/'))
                    }
                });
            if oss_ref.is_empty() {
                rejected_reasons.push(format!("{logical}:missing_oss_ref"));
                continue;
            }
            let sz = if rcpt.size_bytes > 0 {
                rcpt.size_bytes
            } else {
                pending
                    .iter()
                    .find(|p| p.logical_path == logical)
                    .map(|p| p.size_bytes)
                    .unwrap_or(0)
            };
            accepted_by_path.insert(logical, (oss_ref, sz));
        } else {
            let reason = rcpt.code.unwrap_or_else(|| rcpt.status.clone());
            rejected_reasons.push(format!("{logical}:{reason}"));
        }
    }

    let mut frames = Vec::new();
    let mut remaining = Vec::new();

    for item in pending {
        if let Some((oss_ref, sz)) = accepted_by_path.get(&item.logical_path) {
            let meta = json!({
                "sha256": item.sha256,
                "sizeBytes": item.size_bytes,
            })
            .to_string();
            frames.push(WsFrame::ArtifactUploaded {
                dispatch_id,
                workitem_id,
                name: item.logical_path.clone(),
                artifact_type: "DELIVERABLE".to_string(),
                oss_ref: oss_ref.clone(),
                size: *sz,
                meta_json: Some(meta),
            });
        } else {
            remaining.push(item.clone());
        }
    }

    if !remaining.is_empty() {
        let reason = if rejected_reasons.is_empty() {
            format!("incomplete_receipt: {} of {} missing", remaining.len(), pending.len())
        } else {
            format!("partial_or_rejected: {}", rejected_reasons.join(", "))
        };
        return Err(DeliverableUploadError::UploadFailed {
            reason,
            uploaded_frames: frames,
            remaining,
            retryable: true,
        });
    }

    Ok(frames)
}

/// Scans and uploads all deliverables under `<capsule>/deliverables/*`, returning an explicit `Result`
/// so callers never mistake an upload failure for "no deliverables".
pub async fn upload_deliverables(
    client: &reqwest::Client,
    http_base: &str,
    dispatch_id: i64,
    workitem_id: i64,
    token: &str,
    capsule: &MountedCapsule,
) -> Result<Vec<WsFrame>, DeliverableUploadError> {
    let pending = scan_deliverables(capsule)?;
    upload_pending_deliverables(client, http_base, dispatch_id, workitem_id, token, &pending).await
}

async fn relay_debug_log_via_artifacts(
    client: &reqwest::Client,
    http_base: &str,
    dispatch_id: i64,
    role_code: &str,
    token: &str,
    gzip_bytes: Vec<u8>,
    size_bytes: u64,
    sha256: &str,
    truncated: bool,
) -> Result<DebugLogReport, String> {
    let endpoint = build_daemon_endpoint(
        http_base,
        &format!("api/daemon/dispatches/{dispatch_id}/artifacts"),
        token,
    )
    .map_err(|e| e.to_string())?;

    let clean_role = if role_code.trim().is_empty() {
        "agent"
    } else {
        role_code.trim()
    };
    let rel_name = format!("debug/{clean_role}-{dispatch_id}.log.gz");
    let metadata = serde_json::to_string(&json!([{
        "path": rel_name,
        "sha256": sha256,
        "sizeBytes": size_bytes,
        "truncated": truncated,
    }]))
    .unwrap_or_else(|_| "[]".to_string());

    let part = Part::bytes(gzip_bytes)
        .file_name(rel_name)
        .mime_str("application/gzip")
        .map_err(|e| e.to_string())?;
    let form = Form::new().text("filesMetadata", metadata).part("files", part);

    let resp = client
        .post(&endpoint)
        .multipart(form)
        .send()
        .await
        .map_err(|e| e.to_string())?;
    if !resp.status().is_success() {
        return Err(format!("relay_http_{}", resp.status().as_u16()));
    }
    Ok(DebugLogReport {
        status: "UPLOADED".to_string(),
        channel: "RELAY".to_string(),
        size_bytes,
        sha256: sha256.to_string(),
        truncated,
        error: None,
    })
}

/// Best-effort debug-log compression, presigned URL negotiation (`POST .../debug-log-upload`),
/// direct `PUT` upload (`application/gzip`), and artifacts relay fallback per `scheduler-executor-protocol.md` §5.8.
pub async fn upload_debug_log(
    client: &reqwest::Client,
    http_base: &str,
    dispatch_id: i64,
    role_code: &str,
    token: &str,
    dispatch_succeeded: bool,
    captured: &CapturedDebugLog,
) -> DebugLogReport {
    let gz = match captured.to_gzip() {
        Ok(g) => g,
        Err(e) => {
            return DebugLogReport {
                status: "FAILED".to_string(),
                channel: "DIRECT".to_string(),
                size_bytes: captured.size_bytes,
                sha256: captured.sha256.clone(),
                truncated: captured.truncated,
                error: Some(format!("gzip_failed: {e}")),
            };
        }
    };

    let endpoint = match build_daemon_endpoint(
        http_base,
        &format!("api/daemon/dispatches/{dispatch_id}/debug-log-upload"),
        token,
    ) {
        Ok(u) => u,
        Err(e) => {
            return DebugLogReport {
                status: "FAILED".to_string(),
                channel: "DIRECT".to_string(),
                size_bytes: gz.size_bytes,
                sha256: gz.sha256,
                truncated: gz.truncated,
                error: Some(format!("invalid_endpoint: {e}")),
            };
        }
    };

    let req_body = DebugLogUploadRequest {
        size_bytes: gz.size_bytes,
        sha256: gz.sha256.clone(),
        truncated: gz.truncated,
        dispatch_status: if dispatch_succeeded {
            "SUCCEEDED".to_string()
        } else {
            "FAILED".to_string()
        },
    };

    let mut last_err = String::new();
    for attempt in 0..2 {
        match client.post(&endpoint).json(&req_body).send().await {
            Ok(resp) => {
                let status = resp.status();
                if status.is_success() {
                    match resp.json::<DebugLogUploadResponse>().await {
                        Ok(issued) => {
                            if issued.already_uploaded {
                                return DebugLogReport {
                                    status: "UPLOADED".to_string(),
                                    channel: "DIRECT".to_string(),
                                    size_bytes: gz.size_bytes,
                                    sha256: gz.sha256,
                                    truncated: gz.truncated,
                                    error: None,
                                };
                            }
                            if let Some(put_url) = issued.upload_url.filter(|u| !u.is_empty()) {
                                match client
                                    .put(&put_url)
                                    .header(reqwest::header::CONTENT_TYPE, "application/gzip")
                                    .body(gz.gzip_bytes.clone())
                                    .send()
                                    .await
                                {
                                    Ok(put_resp) if put_resp.status().is_success() => {
                                        return DebugLogReport {
                                            status: "UPLOADED".to_string(),
                                            channel: "DIRECT".to_string(),
                                            size_bytes: gz.size_bytes,
                                            sha256: gz.sha256,
                                            truncated: gz.truncated,
                                            error: None,
                                        };
                                    }
                                    Ok(put_resp) => {
                                        last_err = format!("put_http_{}", put_resp.status().as_u16());
                                    }
                                    Err(e) => {
                                        last_err = format!("put_network_error: {e}");
                                    }
                                }
                            } else {
                                last_err = "missing_upload_url".to_string();
                            }
                        }
                        Err(e) => {
                            last_err = format!("decode_issue_response: {e}");
                        }
                    }
                } else if status.is_client_error() {
                    return DebugLogReport {
                        status: "FAILED".to_string(),
                        channel: "DIRECT".to_string(),
                        size_bytes: gz.size_bytes,
                        sha256: gz.sha256,
                        truncated: gz.truncated,
                        error: Some(format!("issue_http_{}", status.as_u16())),
                    };
                } else {
                    last_err = format!("issue_http_{}", status.as_u16());
                }
            }
            Err(e) => {
                last_err = format!("issue_network_error: {e}");
            }
        }
        if attempt == 0 {
            tokio::time::sleep(std::time::Duration::from_millis(50)).await;
        }
    }

    match relay_debug_log_via_artifacts(
        client,
        http_base,
        dispatch_id,
        role_code,
        token,
        gz.gzip_bytes,
        gz.size_bytes,
        &gz.sha256,
        gz.truncated,
    )
    .await
    {
        Ok(report) => report,
        Err(relay_err) => DebugLogReport {
            status: "FAILED".to_string(),
            channel: "DIRECT".to_string(),
            size_bytes: gz.size_bytes,
            sha256: gz.sha256,
            truncated: gz.truncated,
            error: Some(format!("{last_err}; relay_failed: {relay_err}")),
        },
    }
}
