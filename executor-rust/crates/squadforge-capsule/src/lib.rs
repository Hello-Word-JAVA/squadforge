use squadforge_protocol::{
    AgentIdentitySpec, CapsuleManifest, RepoSpec, ReposDocument, RosterSpec, SdlcSpec,
    SdlcStepSpec, WorkitemSpec,
};
use futures_util::StreamExt;
use md5::{Digest as _, Md5};
use sha2::Sha256;
use std::collections::BTreeMap;
use std::fs;
use std::io::{Cursor, Read, Write};
use std::path::{Component, Path, PathBuf};
use thiserror::Error;
use zip::write::SimpleFileOptions;
use zip::{CompressionMethod, ZipArchive, ZipWriter};

/// Hard 100MB limit on uncompressed capsule contents to block zip-bomb attacks.
pub const MAX_CAPSULE_EXPANDED_BYTES: u64 = 100 * 1024 * 1024;
/// Hard 100MB limit on downloaded compressed archive size.
pub const MAX_CAPSULE_ARCHIVE_BYTES: u64 = 100 * 1024 * 1024;

#[derive(Debug, Error, PartialEq, Eq)]
pub enum CapsuleError {
    #[error("unsafe archive entry path rejected: {0}")]
    UnsafeArchivePath(String),
    #[error("archive digest mismatch: expected {expected}, actual {actual}")]
    DigestMismatch { expected: String, actual: String },
    #[error("archive size mismatch: expected {expected} bytes, actual {actual} bytes")]
    SizeMismatch { expected: u64, actual: u64 },
    #[error("archive expanded size {actual} exceeds limit {limit}")]
    ExpandedSizeExceeded { limit: u64, actual: u64 },
    #[error("capsule download failed: {0}")]
    HttpDownload(String),
    #[error("invalid zip archive: {0}")]
    InvalidZip(String),
    #[error("invalid capsule specification in {file}: {reason}")]
    InvalidSpec { file: String, reason: String },
    #[error("capsule filesystem error: {0}")]
    Io(String),
}

#[derive(Debug, Clone)]
pub struct MountedCapsule {
    pub capsule_root: PathBuf,
    pub manifest: Option<CapsuleManifest>,
    pub identity: AgentIdentitySpec,
    pub sdlc: SdlcSpec,
    pub workitem: WorkitemSpec,
    pub repos: Vec<RepoSpec>,
    pub roster: Option<RosterSpec>,
    pub skills_dir: PathBuf,
    pub memories_dir: PathBuf,
    pub workspace_dir: PathBuf,
    pub repos_mount_dir: PathBuf,
    pub deliverables_dir: PathBuf,
}

/// Resolves `<workspace_root>/<tenant>/<workitem>/<dispatch>/<attempt>/`.
pub fn capsule_mount_path(
    workspace_root: &Path,
    tenant_id: i64,
    workitem_id: i64,
    dispatch_id: i64,
    attempt: i32,
) -> PathBuf {
    workspace_root
        .join(tenant_id.to_string())
        .join(workitem_id.to_string())
        .join(dispatch_id.to_string())
        .join(attempt.to_string())
}

/// Validates and normalizes a relative archive entry path, blocking Zip-Slip (`..`, absolute, or prefix paths).
pub fn sanitize_archive_path(entry_name: &str) -> Result<PathBuf, CapsuleError> {
    if entry_name.trim().is_empty() || entry_name.contains('\0') || entry_name.contains('\\') {
        return Err(CapsuleError::UnsafeArchivePath(entry_name.to_string()));
    }
    let path = Path::new(entry_name);
    let mut clean = PathBuf::new();
    for comp in path.components() {
        match comp {
            Component::Normal(part) => clean.push(part),
            Component::CurDir => {}
            Component::ParentDir | Component::RootDir | Component::Prefix(_) => {
                return Err(CapsuleError::UnsafeArchivePath(entry_name.to_string()));
            }
        }
    }
    if clean.as_os_str().is_empty() {
        return Err(CapsuleError::UnsafeArchivePath(entry_name.to_string()));
    }
    Ok(clean)
}

pub fn verify_size(bytes: &[u8], expected_size: u64) -> Result<(), CapsuleError> {
    let actual = bytes.len() as u64;
    if actual != expected_size {
        return Err(CapsuleError::SizeMismatch {
            expected: expected_size,
            actual,
        });
    }
    Ok(())
}

pub fn compute_md5_hex(bytes: &[u8]) -> String {
    let mut hasher = Md5::new();
    hasher.update(bytes);
    hex::encode(hasher.finalize())
}

pub fn verify_md5_hex(bytes: &[u8], expected_hex: &str) -> Result<(), CapsuleError> {
    let actual = compute_md5_hex(bytes);
    let expected_trimmed = expected_hex.trim();
    if !actual.eq_ignore_ascii_case(expected_trimmed) {
        return Err(CapsuleError::DigestMismatch {
            expected: expected_trimmed.to_lowercase(),
            actual,
        });
    }
    Ok(())
}

pub fn compute_sha256_hex(bytes: &[u8]) -> String {
    let mut hasher = Sha256::new();
    hasher.update(bytes);
    hex::encode(hasher.finalize())
}

pub fn verify_sha256_hex(bytes: &[u8], expected_hex: &str) -> Result<(), CapsuleError> {
    let normalized_expected = expected_hex
        .trim()
        .strip_prefix("sha256:")
        .unwrap_or_else(|| expected_hex.trim());
    let actual = compute_sha256_hex(bytes);
    if !actual.eq_ignore_ascii_case(normalized_expected) {
        return Err(CapsuleError::DigestMismatch {
            expected: normalized_expected.to_lowercase(),
            actual,
        });
    }
    Ok(())
}

/// Downloads capsule `.zip` bytes from an HTTP/HTTPS URL and verifies size, MD5, and SHA-256.
/// `file://` URLs are explicitly rejected to prevent local filesystem exfiltration by a remote server.
pub async fn download_capsule_archive(
    client: &reqwest::Client,
    download_url: &str,
    expected_size: Option<u64>,
    expected_md5: Option<&str>,
    expected_sha256: Option<&str>,
) -> Result<Vec<u8>, CapsuleError> {
    if let Some(exp) = expected_size {
        if exp > MAX_CAPSULE_ARCHIVE_BYTES {
            return Err(CapsuleError::ExpandedSizeExceeded {
                limit: MAX_CAPSULE_ARCHIVE_BYTES,
                actual: exp,
            });
        }
    }

    let parsed_url = url::Url::parse(download_url)
        .map_err(|e| CapsuleError::HttpDownload(format!("invalid download URL: {e}")))?;
    if !matches!(parsed_url.scheme(), "http" | "https") {
        return Err(CapsuleError::HttpDownload(format!(
            "unsupported capsule URL scheme '{}' (only http/https allowed)",
            parsed_url.scheme()
        )));
    }

    let bytes = {
        let resp = client
            .get(download_url)
            .send()
            .await
            .map_err(|e| CapsuleError::HttpDownload(e.to_string()))?;
        if !resp.status().is_success() {
            return Err(CapsuleError::HttpDownload(format!(
                "HTTP {} from {download_url}",
                resp.status()
            )));
        }
        if let Some(cl) = resp.content_length() {
            if cl > MAX_CAPSULE_ARCHIVE_BYTES {
                return Err(CapsuleError::ExpandedSizeExceeded {
                    limit: MAX_CAPSULE_ARCHIVE_BYTES,
                    actual: cl,
                });
            }
        }
        let mut stream = resp.bytes_stream();
        let mut buf = Vec::with_capacity(expected_size.unwrap_or(64 * 1024) as usize);
        while let Some(chunk_res) = stream.next().await {
            let chunk = chunk_res.map_err(|e| CapsuleError::HttpDownload(e.to_string()))?;
            let next_len = (buf.len() as u64).saturating_add(chunk.len() as u64);
            if next_len > MAX_CAPSULE_ARCHIVE_BYTES {
                return Err(CapsuleError::ExpandedSizeExceeded {
                    limit: MAX_CAPSULE_ARCHIVE_BYTES,
                    actual: next_len,
                });
            }
            buf.extend_from_slice(&chunk);
        }
        buf
    };

    if let Some(exp_size) = expected_size.filter(|&s| s > 0) {
        verify_size(&bytes, exp_size)?;
    }
    if let Some(md5_str) = expected_md5.map(str::trim).filter(|s| !s.is_empty()) {
        verify_md5_hex(&bytes, md5_str)?;
    }
    if let Some(sha_str) = expected_sha256.map(str::trim).filter(|s| !s.is_empty()) {
        verify_sha256_hex(&bytes, sha_str)?;
    }
    Ok(bytes)
}

const MAX_CAPSULE_ARCHIVE_ENTRIES: usize = 10_000;

fn is_symlink_or_reparse(meta: &fs::Metadata) -> bool {
    #[cfg(windows)]
    {
        use std::os::windows::fs::MetadataExt;
        const FILE_ATTRIBUTE_REPARSE_POINT: u32 = 0x0400;
        (meta.file_attributes() & FILE_ATTRIBUTE_REPARSE_POINT) != 0
    }
    #[cfg(not(windows))]
    {
        meta.file_type().is_symlink()
    }
}

/// Ensures no component from `root` to `root.join(rel)` is an existing symlink or NTFS reparse point,
/// preventing zip extraction from writing through stale junctions onto the host filesystem.
fn ensure_no_link_traversal(root: &Path, rel: &Path) -> Result<(), CapsuleError> {
    if let Ok(root_meta) = fs::symlink_metadata(root) {
        if is_symlink_or_reparse(&root_meta) {
            return Err(CapsuleError::UnsafeArchivePath(root.display().to_string()));
        }
    }
    let mut cur = root.to_path_buf();
    for comp in rel.components() {
        cur.push(comp);
        if let Ok(meta) = fs::symlink_metadata(&cur) {
            if is_symlink_or_reparse(&meta) {
                return Err(CapsuleError::UnsafeArchivePath(rel.display().to_string()));
            }
        }
    }
    Ok(())
}

/// Safely cleans an existing capsule directory before remounting, unlinking any NTFS junctions or symlinks
/// WITHOUT following them into target repositories.
fn clean_capsule_dir_without_following_links(dir: &Path) -> Result<(), CapsuleError> {
    let meta = match fs::symlink_metadata(dir) {
        Ok(m) => m,
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => return Ok(()),
        Err(e) => return Err(CapsuleError::Io(format!("stat {}: {e}", dir.display()))),
    };
    if is_symlink_or_reparse(&meta) {
        #[cfg(windows)]
        let _ = fs::remove_dir(dir);
        #[cfg(not(windows))]
        let _ = fs::remove_file(dir);
        return Ok(());
    }
    if meta.is_dir() {
        for entry_res in fs::read_dir(dir)
            .map_err(|e| CapsuleError::Io(format!("readdir {}: {e}", dir.display())))?
        {
            let entry =
                entry_res.map_err(|e| CapsuleError::Io(format!("dirent {}: {e}", dir.display())))?;
            clean_capsule_dir_without_following_links(&entry.path())?;
        }
        fs::remove_dir(dir)
            .map_err(|e| CapsuleError::Io(format!("rmdir {}: {e}", dir.display())))?;
    } else {
        fs::remove_file(dir)
            .map_err(|e| CapsuleError::Io(format!("rm {}: {e}", dir.display())))?;
    }
    Ok(())
}

/// Safely extracts a `.zip` byte buffer into `target_dir`, blocking Zip-Slip, symlinks, junction write-through,
/// excessive entry counts, and enforcing `max_expanded_bytes`.
pub fn extract_zip_archive(
    zip_bytes: &[u8],
    target_dir: &Path,
    max_expanded_bytes: u64,
) -> Result<Vec<PathBuf>, CapsuleError> {
    fs::create_dir_all(target_dir)
        .map_err(|e| CapsuleError::Io(format!("create {}: {e}", target_dir.display())))?;
    let mut archive = ZipArchive::new(Cursor::new(zip_bytes))
        .map_err(|e| CapsuleError::InvalidZip(e.to_string()))?;
    if archive.len() > MAX_CAPSULE_ARCHIVE_ENTRIES {
        return Err(CapsuleError::InvalidZip(format!(
            "archive entry count {} exceeds limit {}",
            archive.len(),
            MAX_CAPSULE_ARCHIVE_ENTRIES
        )));
    }

    let mut total_expanded: u64 = 0;
    let mut extracted_files = Vec::new();
    let mut read_buf = [0u8; 16 * 1024];

    for idx in 0..archive.len() {
        let mut entry = archive
            .by_index(idx)
            .map_err(|e| CapsuleError::InvalidZip(e.to_string()))?;
        let raw_name = entry.name().to_string();

        if entry.is_symlink() {
            return Err(CapsuleError::UnsafeArchivePath(raw_name));
        }

        if entry.is_dir() {
            let trimmed = raw_name.trim_end_matches('/');
            if trimmed.is_empty() {
                continue;
            }
            let rel_dir = sanitize_archive_path(trimmed)?;
            ensure_no_link_traversal(target_dir, &rel_dir)?;
            let dest_dir = target_dir.join(rel_dir);
            fs::create_dir_all(&dest_dir)
                .map_err(|e| CapsuleError::Io(format!("mkdir {}: {e}", dest_dir.display())))?;
            continue;
        }

        let rel_file = sanitize_archive_path(&raw_name)?;
        ensure_no_link_traversal(target_dir, &rel_file)?;
        let declared_after = total_expanded.saturating_add(entry.size());
        if declared_after > max_expanded_bytes {
            return Err(CapsuleError::ExpandedSizeExceeded {
                limit: max_expanded_bytes,
                actual: declared_after,
            });
        }

        let dest_path = target_dir.join(&rel_file);
        if let Some(parent) = dest_path.parent() {
            fs::create_dir_all(parent)
                .map_err(|e| CapsuleError::Io(format!("mkdir {}: {e}", parent.display())))?;
        }
        let mut out_file = fs::File::create(&dest_path)
            .map_err(|e| CapsuleError::Io(format!("create {}: {e}", dest_path.display())))?;

        loop {
            let n = entry
                .read(&mut read_buf)
                .map_err(|e| CapsuleError::InvalidZip(e.to_string()))?;
            if n == 0 {
                break;
            }
            total_expanded = total_expanded.saturating_add(n as u64);
            if total_expanded > max_expanded_bytes {
                drop(out_file);
                let _ = fs::remove_file(&dest_path);
                return Err(CapsuleError::ExpandedSizeExceeded {
                    limit: max_expanded_bytes,
                    actual: total_expanded,
                });
            }
            out_file
                .write_all(&read_buf[..n])
                .map_err(|e| CapsuleError::Io(format!("write {}: {e}", dest_path.display())))?;
        }
        extracted_files.push(rel_file);
    }

    Ok(extracted_files)
}

fn copy_dir_recursive_if_needed(src: &Path, dst: &Path) -> Result<(), CapsuleError> {
    if !src.is_dir() {
        return Ok(());
    }
    fs::create_dir_all(dst)
        .map_err(|e| CapsuleError::Io(format!("mkdir {}: {e}", dst.display())))?;
    let entries =
        fs::read_dir(src).map_err(|e| CapsuleError::Io(format!("readdir {}: {e}", src.display())))?;
    for entry_res in entries {
        let entry = entry_res.map_err(|e| CapsuleError::Io(e.to_string()))?;
        let src_path = entry.path();
        let dst_path = dst.join(entry.file_name());
        let file_type = entry
            .file_type()
            .map_err(|e| CapsuleError::Io(e.to_string()))?;
        if file_type.is_dir() {
            copy_dir_recursive_if_needed(&src_path, &dst_path)?;
        } else if file_type.is_file() && !dst_path.exists() {
            fs::copy(&src_path, &dst_path).map_err(|e| {
                CapsuleError::Io(format!(
                    "copy {} -> {}: {e}",
                    src_path.display(),
                    dst_path.display()
                ))
            })?;
        }
    }
    Ok(())
}

/// Validates and mounts an extracted capsule directory, normalizing `identity.json`, `sdlc.json`,
/// `workitem.json`, `repos.json`, `skills/`, `memories/`, `workspace/repos/`, and `deliverables/`.
pub fn mount_capsule_dir(
    capsule_root: &Path,
    fallback_workitem_id: i64,
) -> Result<MountedCapsule, CapsuleError> {
    fs::create_dir_all(capsule_root)
        .map_err(|e| CapsuleError::Io(format!("mkdir {}: {e}", capsule_root.display())))?;

    let manifest_path = capsule_root.join("manifest.json");
    let manifest: Option<CapsuleManifest> = if manifest_path.is_file() {
        let raw = fs::read_to_string(&manifest_path)
            .map_err(|e| CapsuleError::Io(format!("read manifest.json: {e}")))?;
        let parsed: CapsuleManifest =
            serde_json::from_str(&raw).map_err(|e| CapsuleError::InvalidSpec {
                file: "manifest.json".to_string(),
                reason: e.to_string(),
            })?;
        for (rel_entry, expected_digest) in &parsed.file_digests {
            if rel_entry == "manifest.json" {
                continue;
            }
            let safe_rel = sanitize_archive_path(rel_entry)?;
            let target_file = capsule_root.join(&safe_rel);
            let content = fs::read(&target_file).map_err(|e| {
                CapsuleError::Io(format!(
                    "missing or unreadable manifest file {}: {e}",
                    safe_rel.display()
                ))
            })?;
            verify_sha256_hex(&content, expected_digest)?;
        }
        Some(parsed)
    } else {
        None
    };

    // Mount & normalize `identity.json`
    let identity_path = capsule_root.join("identity.json");
    let identity: AgentIdentitySpec = if identity_path.is_file() {
        let raw = fs::read_to_string(&identity_path)
            .map_err(|e| CapsuleError::Io(format!("read identity.json: {e}")))?;
        serde_json::from_str(&raw).map_err(|e| CapsuleError::InvalidSpec {
            file: "identity.json".to_string(),
            reason: e.to_string(),
        })?
    } else {
        let default_id = AgentIdentitySpec {
            name: manifest
                .as_ref()
                .and_then(|m| m.role_name.clone())
                .unwrap_or_else(|| "SquadForge Agent".to_string()),
            role_code: manifest
                .as_ref()
                .and_then(|m| m.role_code.clone())
                .unwrap_or_else(|| "developer".to_string()),
            ..Default::default()
        };
        let encoded = serde_json::to_string_pretty(&default_id)
            .map_err(|e| CapsuleError::Io(e.to_string()))?;
        fs::write(&identity_path, encoded)
            .map_err(|e| CapsuleError::Io(format!("write identity.json: {e}")))?;
        default_id
    };

    // Mount & normalize `sdlc.json`
    let sdlc_path = capsule_root.join("sdlc.json");
    let mut sdlc: SdlcSpec = if sdlc_path.is_file() {
        let raw = fs::read_to_string(&sdlc_path)
            .map_err(|e| CapsuleError::Io(format!("read sdlc.json: {e}")))?;
        serde_json::from_str(&raw).map_err(|e| CapsuleError::InvalidSpec {
            file: "sdlc.json".to_string(),
            reason: e.to_string(),
        })?
    } else {
        SdlcSpec::default()
    };
    if sdlc.steps.is_empty() {
        sdlc.steps.push(SdlcStepSpec {
            id: "1".to_string(),
            name: "Execute Workitem".to_string(),
            kind: "IMPLEMENT".to_string(),
            order: Some(1),
            required: true,
            instruction: Some("Analyze workitem requirements and produce deliverables.".to_string()),
            target: None,
            target_type: None,
            checklist: Vec::new(),
            gate_policy: BTreeMap::new(),
            timeout_seconds: None,
            retry_budget: None,
        });
    }
    if !sdlc_path.is_file() {
        let encoded =
            serde_json::to_string_pretty(&sdlc).map_err(|e| CapsuleError::Io(e.to_string()))?;
        fs::write(&sdlc_path, encoded)
            .map_err(|e| CapsuleError::Io(format!("write sdlc.json: {e}")))?;
    }

    // Mount & normalize `workitem.json` (synthesizing from `workitem.md` when needed)
    let workitem_json_path = capsule_root.join("workitem.json");
    let workitem_md_path = capsule_root.join("workitem.md");
    let resolved_wid = manifest
        .as_ref()
        .map(|m| m.workitem_id.clone())
        .filter(|s| !s.is_empty())
        .unwrap_or_else(|| fallback_workitem_id.to_string());
    let workitem: WorkitemSpec = if workitem_json_path.is_file() {
        let raw = fs::read_to_string(&workitem_json_path)
            .map_err(|e| CapsuleError::Io(format!("read workitem.json: {e}")))?;
        let mut parsed: WorkitemSpec =
            serde_json::from_str(&raw).map_err(|e| CapsuleError::InvalidSpec {
                file: "workitem.json".to_string(),
                reason: e.to_string(),
            })?;
        if parsed.id.is_empty() {
            parsed.id = resolved_wid;
        }
        parsed
    } else if workitem_md_path.is_file() {
        let md = fs::read_to_string(&workitem_md_path)
            .map_err(|e| CapsuleError::Io(format!("read workitem.md: {e}")))?;
        let spec = WorkitemSpec::from_markdown(
            resolved_wid,
            &md,
            manifest.as_ref().and_then(|m| m.work_type.clone()),
        );
        let encoded =
            serde_json::to_string_pretty(&spec).map_err(|e| CapsuleError::Io(e.to_string()))?;
        fs::write(&workitem_json_path, encoded)
            .map_err(|e| CapsuleError::Io(format!("write workitem.json: {e}")))?;
        spec
    } else {
        let spec = WorkitemSpec {
            id: resolved_wid,
            title: format!("Workitem {fallback_workitem_id}"),
            description: String::new(),
            work_type: manifest.as_ref().and_then(|m| m.work_type.clone()),
            status: None,
        };
        let encoded =
            serde_json::to_string_pretty(&spec).map_err(|e| CapsuleError::Io(e.to_string()))?;
        fs::write(&workitem_json_path, encoded)
            .map_err(|e| CapsuleError::Io(format!("write workitem.json: {e}")))?;
        spec
    };

    // Mount & normalize `repos.json`
    let repos_path = capsule_root.join("repos.json");
    let repos: Vec<RepoSpec> = if repos_path.is_file() {
        let raw = fs::read_to_string(&repos_path)
            .map_err(|e| CapsuleError::Io(format!("read repos.json: {e}")))?;
        let doc: ReposDocument =
            serde_json::from_str(&raw).map_err(|e| CapsuleError::InvalidSpec {
                file: "repos.json".to_string(),
                reason: e.to_string(),
            })?;
        doc.into_repos()
    } else {
        let empty_doc = ReposDocument::Wrapped { repos: Vec::new() };
        let encoded = serde_json::to_string_pretty(&empty_doc)
            .map_err(|e| CapsuleError::Io(e.to_string()))?;
        fs::write(&repos_path, encoded)
            .map_err(|e| CapsuleError::Io(format!("write repos.json: {e}")))?;
        Vec::new()
    };

    // Optional `roster.json`
    let roster_path = capsule_root.join("roster.json");
    let roster: Option<RosterSpec> = if roster_path.is_file() {
        let raw = fs::read_to_string(&roster_path)
            .map_err(|e| CapsuleError::Io(format!("read roster.json: {e}")))?;
        Some(
            serde_json::from_str(&raw).map_err(|e| CapsuleError::InvalidSpec {
                file: "roster.json".to_string(),
                reason: e.to_string(),
            })?,
        )
    } else {
        None
    };

    // Mount `skills/` and `memories/` (bridging `capabilities/skills` and `memory/` from server packages)
    let skills_dir = capsule_root.join("skills");
    fs::create_dir_all(&skills_dir)
        .map_err(|e| CapsuleError::Io(format!("mkdir skills: {e}")))?;
    copy_dir_recursive_if_needed(&capsule_root.join("capabilities").join("skills"), &skills_dir)?;

    let memories_dir = capsule_root.join("memories");
    fs::create_dir_all(&memories_dir)
        .map_err(|e| CapsuleError::Io(format!("mkdir memories: {e}")))?;
    copy_dir_recursive_if_needed(&capsule_root.join("memory"), &memories_dir)?;

    let workspace_dir = capsule_root.join("workspace");
    let repos_mount_dir = workspace_dir.join("repos");
    fs::create_dir_all(&repos_mount_dir)
        .map_err(|e| CapsuleError::Io(format!("mkdir workspace/repos: {e}")))?;

    let deliverables_dir = capsule_root.join("deliverables");
    fs::create_dir_all(&deliverables_dir)
        .map_err(|e| CapsuleError::Io(format!("mkdir deliverables: {e}")))?;

    Ok(MountedCapsule {
        capsule_root: capsule_root.to_path_buf(),
        manifest,
        identity,
        sdlc,
        workitem,
        repos,
        roster,
        skills_dir,
        memories_dir,
        workspace_dir,
        repos_mount_dir,
        deliverables_dir,
    })
}

/// Verifies archive integrity, extracts safely with a 100MB expansion cap, and mounts the capsule into `<workspace_root>/<tenant>/<workitem>/<dispatch>/<attempt>/`.
pub fn mount_capsule_bytes(
    zip_bytes: &[u8],
    workspace_root: &Path,
    tenant_id: i64,
    workitem_id: i64,
    dispatch_id: i64,
    attempt: i32,
    expected_size: Option<u64>,
    expected_md5: Option<&str>,
    expected_sha256: Option<&str>,
) -> Result<MountedCapsule, CapsuleError> {
    if let Some(exp_size) = expected_size.filter(|&s| s > 0) {
        verify_size(zip_bytes, exp_size)?;
    }
    if let Some(md5_str) = expected_md5.map(str::trim).filter(|s| !s.is_empty()) {
        verify_md5_hex(zip_bytes, md5_str)?;
    }
    if let Some(sha_str) = expected_sha256.map(str::trim).filter(|s| !s.is_empty()) {
        verify_sha256_hex(zip_bytes, sha_str)?;
    }

    let mount_dir = capsule_mount_path(workspace_root, tenant_id, workitem_id, dispatch_id, attempt);
    if fs::symlink_metadata(&mount_dir).is_ok() {
        clean_capsule_dir_without_following_links(&mount_dir)?;
    }
    extract_zip_archive(zip_bytes, &mount_dir, MAX_CAPSULE_EXPANDED_BYTES)?;
    mount_capsule_dir(&mount_dir, workitem_id)
}

/// End-to-end HTTP download, integrity check, safe zip extraction, and capsule mounting.
#[allow(clippy::too_many_arguments)]
pub async fn download_and_mount_capsule(
    client: &reqwest::Client,
    download_url: &str,
    workspace_root: &Path,
    tenant_id: i64,
    workitem_id: i64,
    dispatch_id: i64,
    attempt: i32,
    expected_size: Option<u64>,
    expected_md5: Option<&str>,
    expected_sha256: Option<&str>,
) -> Result<MountedCapsule, CapsuleError> {
    let zip_bytes = download_capsule_archive(
        client,
        download_url,
        expected_size,
        expected_md5,
        expected_sha256,
    )
    .await?;
    mount_capsule_bytes(
        &zip_bytes,
        workspace_root,
        tenant_id,
        workitem_id,
        dispatch_id,
        attempt,
        expected_size,
        expected_md5,
        expected_sha256,
    )
}

/// Utility for assembling a valid in-memory `.zip` capsule archive with computed `manifest.json` `fileDigests`.
pub fn build_capsule_zip_bytes(
    tenant_id: i64,
    workitem_id: i64,
    dispatch_id: i64,
    attempt: i32,
    identity: &AgentIdentitySpec,
    sdlc: &SdlcSpec,
    workitem: &WorkitemSpec,
    repos: &[RepoSpec],
    extra_files: &[(&str, &[u8])],
) -> Result<Vec<u8>, CapsuleError> {
    let mut cursor = Cursor::new(Vec::new());
    let mut writer = ZipWriter::new(&mut cursor);
    let opts = SimpleFileOptions::default().compression_method(CompressionMethod::Deflated);
    let mut digests = BTreeMap::new();

    let mut add_entry = |name: &str, data: &[u8]| -> Result<(), CapsuleError> {
        sanitize_archive_path(name)?;
        writer
            .start_file(name, opts)
            .map_err(|e| CapsuleError::InvalidZip(e.to_string()))?;
        writer
            .write_all(data)
            .map_err(|e| CapsuleError::Io(e.to_string()))?;
        digests.insert(name.to_string(), format!("sha256:{}", compute_sha256_hex(data)));
        Ok(())
    };

    let identity_bytes =
        serde_json::to_vec_pretty(identity).map_err(|e| CapsuleError::Io(e.to_string()))?;
    add_entry("identity.json", &identity_bytes)?;

    let sdlc_bytes =
        serde_json::to_vec_pretty(sdlc).map_err(|e| CapsuleError::Io(e.to_string()))?;
    add_entry("sdlc.json", &sdlc_bytes)?;

    let workitem_bytes =
        serde_json::to_vec_pretty(workitem).map_err(|e| CapsuleError::Io(e.to_string()))?;
    add_entry("workitem.json", &workitem_bytes)?;

    let repos_doc = ReposDocument::Wrapped {
        repos: repos.to_vec(),
    };
    let repos_bytes =
        serde_json::to_vec_pretty(&repos_doc).map_err(|e| CapsuleError::Io(e.to_string()))?;
    add_entry("repos.json", &repos_bytes)?;

    for (path, content) in extra_files {
        add_entry(path, content)?;
    }

    let manifest = CapsuleManifest {
        schema_version: "squadForge.taskPackage.v1".to_string(),
        package_id: format!("pkg_{dispatch_id}"),
        tenant_id: tenant_id.to_string(),
        workitem_id: workitem_id.to_string(),
        work_type: workitem.work_type.clone(),
        dispatch_id: dispatch_id.to_string(),
        attempt,
        idempotency_key: Some(format!("{workitem_id}:1:{attempt}")),
        sdlc_id: sdlc.sdlc_id.clone(),
        sdlc_step_id: sdlc.current_step_id.clone(),
        agent_id: Some("200001".to_string()),
        agent_version_id: Some("200101".to_string()),
        executor_id: Some("900001".to_string()),
        role_code: Some(identity.role_code.clone()),
        role_name: Some(identity.name.clone()),
        created_at: Some("2026-12-15T00:00:00Z".to_string()),
        file_digests: digests,
        teammates: Vec::new(),
    };
    let manifest_bytes =
        serde_json::to_vec_pretty(&manifest).map_err(|e| CapsuleError::Io(e.to_string()))?;
    writer
        .start_file("manifest.json", opts)
        .map_err(|e| CapsuleError::InvalidZip(e.to_string()))?;
    writer
        .write_all(&manifest_bytes)
        .map_err(|e| CapsuleError::Io(e.to_string()))?;
    writer
        .finish()
        .map_err(|e| CapsuleError::InvalidZip(e.to_string()))?;

    Ok(cursor.into_inner())
}

#[cfg(test)]
mod tests {
    use super::*;
    use tokio::io::{AsyncReadExt, AsyncWriteExt};
    use tokio::net::TcpListener;

    #[test]
    fn rejects_zip_slip_paths() {
        assert!(sanitize_archive_path("../secret.txt").is_err());
        assert!(sanitize_archive_path("skills/../../etc/passwd").is_err());
        assert!(sanitize_archive_path("/abs/path").is_err());
        assert!(sanitize_archive_path("win\\backslash.txt").is_err());
        assert_eq!(
            sanitize_archive_path("skills/deploy/SKILL.md").unwrap(),
            PathBuf::from("skills").join("deploy").join("SKILL.md")
        );
    }

    #[test]
    fn verifies_md5_sha256_and_size() {
        let payload = b"squadforge-capsule";
        let expected_md5 = compute_md5_hex(payload);
        let expected_sha = compute_sha256_hex(payload);
        assert!(verify_md5_hex(payload, &expected_md5).is_ok());
        assert!(verify_md5_hex(payload, "00000000000000000000000000000000").is_err());
        assert!(verify_sha256_hex(payload, &format!("sha256:{expected_sha}")).is_ok());
        assert!(verify_size(payload, payload.len() as u64).is_ok());
        assert!(verify_size(payload, 999).is_err());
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

    #[test]
    fn blocks_zip_slip_archive_entries_and_expansion_cap() {
        // Craft a raw zip with `../evil.txt`
        let mut cur = Cursor::new(Vec::new());
        {
            let mut zw = ZipWriter::new(&mut cur);
            zw.start_file("../evil.txt", SimpleFileOptions::default())
                .unwrap();
            zw.write_all(b"pwn").unwrap();
            zw.finish().unwrap();
        }
        let tmp = test_tempdir();
        let err = extract_zip_archive(&cur.into_inner(), tmp.path(), 1024).unwrap_err();
        assert!(matches!(err, CapsuleError::UnsafeArchivePath(_)));

        // Craft a zip exceeding a 50-byte expansion limit
        let mut cur2 = Cursor::new(Vec::new());
        {
            let mut zw = ZipWriter::new(&mut cur2);
            zw.start_file("big.txt", SimpleFileOptions::default())
                .unwrap();
            zw.write_all(&[b'x'; 128]).unwrap();
            zw.finish().unwrap();
        }
        let err2 = extract_zip_archive(&cur2.into_inner(), tmp.path(), 50).unwrap_err();
        assert!(matches!(err2, CapsuleError::ExpandedSizeExceeded { limit: 50, .. }));
    }

    #[tokio::test]
    async fn downloads_verifies_and_mounts_full_capsule_over_http() {
        let identity = AgentIdentitySpec {
            name: "Backend Engineer".into(),
            role_code: "backend_dev".into(),
            ..Default::default()
        };
        let sdlc = SdlcSpec {
            sdlc_id: Some("600001".into()),
            workflow: Some("agent-internal-workflow".into()),
            current_step_id: Some("1".into()),
            stage_timing_enabled: None,
            steps: vec![SdlcStepSpec {
                id: "1".into(),
                name: "Implement".into(),
                kind: "IMPLEMENT".into(),
                order: Some(1),
                required: true,
                instruction: Some("Write feature".into()),
                target: None,
                target_type: None,
                checklist: Vec::new(),
                gate_policy: BTreeMap::new(),
                timeout_seconds: Some(60),
                retry_budget: Some(1),
            }],
            output_contract: BTreeMap::new(),
        };
        let workitem = WorkitemSpec {
            id: "500001".into(),
            title: "Build Capsule Loader".into(),
            description: "Ensure strict verification".into(),
            work_type: Some("FEATURE".into()),
            status: None,
        };
        let repos = vec![RepoSpec {
            repo_id: Some(10),
            name: "squadforge-core".into(),
            url: Some("https://git.example/squadforge-core.git".into()),
            local_path: None,
            git_ref: Some("main".into()),
            path: Some("squadforge-core".into()),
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
                ("capabilities/skills/rust-dev/SKILL.md", b"# Rust Skill"),
                ("memory/architecture.md", b"# Memory Notes"),
            ],
        )
        .unwrap();
        let md5_hex = compute_md5_hex(&zip_bytes);
        let sha_hex = compute_sha256_hex(&zip_bytes);
        let size = zip_bytes.len() as u64;

        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();
        let payload = zip_bytes.clone();
        tokio::spawn(async move {
            let (mut sock, _) = listener.accept().await.unwrap();
            let mut req_buf = [0u8; 1024];
            let _ = sock.read(&mut req_buf).await;
            let header = format!(
                "HTTP/1.1 200 OK\r\nContent-Type: application/zip\r\nContent-Length: {}\r\nConnection: close\r\n\r\n",
                payload.len()
            );
            sock.write_all(header.as_bytes()).await.unwrap();
            sock.write_all(&payload).await.unwrap();
        });

        let ws_root = test_tempdir();
        let client = reqwest::Client::new();
        let url = format!("http://{addr}/pkg_300001.zip");
        let mounted = download_and_mount_capsule(
            &client,
            &url,
            ws_root.path(),
            100001,
            500001,
            300001,
            1,
            Some(size),
            Some(&md5_hex),
            Some(&sha_hex),
        )
        .await
        .expect("must download and mount capsule");

        assert!(mounted
            .capsule_root
            .ends_with(Path::new("100001").join("500001").join("300001").join("1")));
        assert_eq!(mounted.identity.role_code, "backend_dev");
        assert_eq!(mounted.workitem.title, "Build Capsule Loader");
        assert_eq!(mounted.repos.len(), 1);
        assert!(mounted.skills_dir.join("rust-dev").join("SKILL.md").is_file());
        assert!(mounted.memories_dir.join("architecture.md").is_file());
    }
}
