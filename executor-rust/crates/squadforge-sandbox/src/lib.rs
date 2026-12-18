use flate2::write::GzEncoder;
use flate2::Compression;
use sha2::{Digest as _, Sha256};
use std::collections::BTreeMap;
use std::fs;
use std::io::Write;
use std::path::{Component, Path, PathBuf};
use std::process::Stdio;
use std::time::Duration;
use thiserror::Error;
use tokio::io::{AsyncRead, AsyncReadExt, AsyncWriteExt};
use tokio::process::Command;
use tokio::sync::{mpsc, watch};

pub const DEFAULT_MAX_DEBUG_LOG_BYTES: u64 = 200 * 1024 * 1024;
pub const MAX_PROCESS_TIMEOUT: Duration = Duration::from_secs(24 * 60 * 60);
const POST_EXIT_PIPE_DRAIN_GRACE: Duration = Duration::from_secs(2);

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ProjectionMode {
    /// Windows unprivileged directory junction (`\??\...`), avoiding SE_CREATE_SYMBOLIC_LINK_NAME errors.
    NtfsJunction,
    /// POSIX directory symlink (`ln -s`).
    SymbolicLink,
}

#[derive(Debug, Error)]
pub enum SandboxError {
    #[error("source repository directory does not exist: {0}")]
    MissingSource(PathBuf),
    #[error("invalid repository name for projection: {0}")]
    InvalidRepoName(String),
    #[error("refusing to remove non-projected directory: {0}")]
    NotAProjection(PathBuf),
    #[error("failed to create directory projection at {link} -> {target}: {reason}")]
    ProjectionFailed {
        link: PathBuf,
        target: PathBuf,
        reason: String,
    },
    #[error("working directory does not exist: {0}")]
    MissingWorkingDir(PathBuf),
    #[error("io failure during sandbox operation: {0}")]
    Io(#[from] std::io::Error),
}

/// Selects the native unprivileged projection mechanism per OS (matching runtime-usage.md Q1).
pub const fn preferred_projection_mode() -> ProjectionMode {
    if cfg!(windows) {
        ProjectionMode::NtfsJunction
    } else {
        ProjectionMode::SymbolicLink
    }
}

/// Resolves the canonical capsule layout `<workspace_root>/<tenant>/<workitem>/<dispatch>/<attempt>`.
pub fn capsule_dir(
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

/// Validates that a repository name is a single safe directory segment (`^[A-Za-z0-9._-]{1,100}$`),
/// rejecting shell metacharacters, path separators, trailing dots, and Windows reserved device names.
pub fn validate_repo_name(repo_name: &str) -> Result<(), SandboxError> {
    if repo_name.is_empty()
        || repo_name.len() > 100
        || repo_name == "."
        || repo_name == ".."
        || repo_name.ends_with('.')
        || !repo_name
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'.' || b == b'_' || b == b'-')
    {
        return Err(SandboxError::InvalidRepoName(repo_name.to_string()));
    }
    let stem = repo_name
        .split('.')
        .next()
        .unwrap_or(repo_name)
        .to_ascii_uppercase();
    let is_win_device = matches!(
        stem.as_str(),
        "CON"
            | "PRN"
            | "AUX"
            | "NUL"
            | "COM1"
            | "COM2"
            | "COM3"
            | "COM4"
            | "COM5"
            | "COM6"
            | "COM7"
            | "COM8"
            | "COM9"
            | "LPT1"
            | "LPT2"
            | "LPT3"
            | "LPT4"
            | "LPT5"
            | "LPT6"
            | "LPT7"
            | "LPT8"
            | "LPT9"
    );
    if is_win_device {
        return Err(SandboxError::InvalidRepoName(repo_name.to_string()));
    }
    let mut comps = Path::new(repo_name).components();
    match (comps.next(), comps.next()) {
        (Some(Component::Normal(_)), None) => Ok(()),
        _ => Err(SandboxError::InvalidRepoName(repo_name.to_string())),
    }
}

/// Returns true if `path` is an NTFS reparse point (Windows) or symlink (Unix) without following it.
pub fn is_projected_link(path: &Path) -> Result<bool, SandboxError> {
    let meta = match fs::symlink_metadata(path) {
        Ok(m) => m,
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => return Ok(false),
        Err(e) => return Err(SandboxError::Io(e)),
    };
    #[cfg(windows)]
    {
        use std::os::windows::fs::MetadataExt;
        const FILE_ATTRIBUTE_REPARSE_POINT: u32 = 0x0400;
        Ok((meta.file_attributes() & FILE_ATTRIBUTE_REPARSE_POINT) != 0)
    }
    #[cfg(unix)]
    {
        Ok(meta.file_type().is_symlink())
    }
}

/// Creates a cross-platform directory projection (`target_link` -> `source_dir`).
/// On Windows, creates an unprivileged NTFS directory junction; on Unix, creates a directory symlink.
pub fn create_directory_projection(
    source_dir: &Path,
    target_link: &Path,
) -> Result<ProjectionMode, SandboxError> {
    if !source_dir.is_dir() {
        return Err(SandboxError::MissingSource(source_dir.to_path_buf()));
    }
    if fs::symlink_metadata(target_link).is_ok() {
        remove_directory_projection(target_link)?;
    }
    if let Some(parent) = target_link.parent() {
        fs::create_dir_all(parent)?;
    }

    let canonical_source = fs::canonicalize(source_dir)?;

    #[cfg(windows)]
    {
        create_ntfs_junction_native(&canonical_source, target_link)?;
        if !is_projected_link(target_link)? {
            let _ = fs::remove_dir(target_link);
            return Err(SandboxError::ProjectionFailed {
                link: target_link.to_path_buf(),
                target: canonical_source,
                reason: "junction created without reparse point attribute".to_string(),
            });
        }
        Ok(ProjectionMode::NtfsJunction)
    }

    #[cfg(unix)]
    {
        std::os::unix::fs::symlink(&canonical_source, target_link)?;
        Ok(ProjectionMode::SymbolicLink)
    }
}

/// Safely removes a projected repository junction or symlink WITHOUT touching or deleting target repository files.
pub fn remove_directory_projection(target_link: &Path) -> Result<(), SandboxError> {
    let meta = match fs::symlink_metadata(target_link) {
        Ok(m) => m,
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => return Ok(()),
        Err(e) => return Err(SandboxError::Io(e)),
    };

    #[cfg(windows)]
    {
        use std::os::windows::fs::MetadataExt;
        const FILE_ATTRIBUTE_REPARSE_POINT: u32 = 0x0400;
        if (meta.file_attributes() & FILE_ATTRIBUTE_REPARSE_POINT) == 0 {
            return Err(SandboxError::NotAProjection(target_link.to_path_buf()));
        }
        // Win32 RemoveDirectoryW removes ONLY the NTFS junction reparse point itself.
        fs::remove_dir(target_link)?;
        Ok(())
    }

    #[cfg(unix)]
    {
        if !meta.file_type().is_symlink() {
            return Err(SandboxError::NotAProjection(target_link.to_path_buf()));
        }
        fs::remove_file(target_link)?;
        Ok(())
    }
}

/// Projects `source_repo` into `<capsule_root>/workspace/repos/<repo_name>`.
pub fn project_repo_into_capsule(
    source_repo: &Path,
    capsule_root: &Path,
    repo_name: &str,
) -> Result<PathBuf, SandboxError> {
    validate_repo_name(repo_name)?;
    let link_path = capsule_root.join("workspace").join("repos").join(repo_name);
    create_directory_projection(source_repo, &link_path)?;
    Ok(link_path)
}

/// Removes all projected repository junctions/symlinks inside `<capsule_root>/workspace/repos/`.
pub fn unproject_all_capsule_repos(capsule_root: &Path) -> Result<(), SandboxError> {
    let repos_dir = capsule_root.join("workspace").join("repos");
    if !repos_dir.is_dir() {
        return Ok(());
    }
    for entry in fs::read_dir(&repos_dir)? {
        let entry = entry?;
        let path = entry.path();
        if is_projected_link(&path)? {
            remove_directory_projection(&path)?;
        }
    }
    Ok(())
}

/// Identifies sensitive daemon-level credentials and host-only CLI overrides that must be stripped
/// from the daemon's own OS environment before spawning child agent processes.
pub fn is_sensitive_daemon_env(key: &str) -> bool {
    let upper = key.trim().to_ascii_uppercase();
    if matches!(
        upper.as_str(),
        "SQUADFORGE_EXECUTOR_TOKEN"
            | "SQUADFORGE_UPLOAD_TOKEN"
            | "SQUADFORGE_DOWNLOAD_TOKEN"
            | "SQUADFORGE_DAEMON_CONTROL_TOKEN"
            | "SQUADFORGE_ALLOWED_REPO_ROOTS"
            | "AUTOWONDER_EXECUTOR_TOKEN"
            | "AUTOWONDER_UPLOAD_TOKEN"
            | "AUTOWONDER_DOWNLOAD_TOKEN"
            | "AUTOWONDER_DAEMON_CONTROL_TOKEN"
    ) {
        return true;
    }
    if (upper.starts_with("SQUADFORGE_") || upper.starts_with("AUTOWONDER_"))
        && (upper.ends_with("_TOKEN")
            || upper.ends_with("_SECRET")
            || upper.ends_with("_PRIVATE_KEY")
            || upper.ends_with("_CLI_BIN")
            || upper.contains("_CUSTOM_CLI_ARGS")
            || upper.ends_with("_PERMISSION_MODE")
            || upper.ends_with("_APPROVAL_MODE")
            || upper.ends_with("_FORCE_APPROVE"))
    {
        return true;
    }
    false
}

/// Identifies environment variable names that MUST NEVER be accepted from untrusted server dispatch payloads.
pub fn is_blocked_untrusted_env_key(key: &str) -> bool {
    let trimmed = key.trim();
    if trimmed.is_empty()
        || trimmed != key
        || trimmed.len() > 128
        || !(trimmed.as_bytes()[0].is_ascii_alphabetic() || trimmed.as_bytes()[0] == b'_')
        || !trimmed
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'_')
    {
        return true;
    }
    let upper = trimmed.to_ascii_uppercase();
    if upper.starts_with("SQUADFORGE_")
        || upper.starts_with("AUTOWONDER_")
        || upper.starts_with("LD_")
        || upper.starts_with("DYLD_")
        || upper.starts_with("GIT_")
    {
        return true;
    }
    matches!(
        upper.as_str(),
        "PATH"
            | "PATHEXT"
            | "HOME"
            | "USERPROFILE"
            | "HOMEDRIVE"
            | "HOMEPATH"
            | "APPDATA"
            | "LOCALAPPDATA"
            | "USER"
            | "USERNAME"
            | "LOGNAME"
            | "SHELL"
            | "COMSPEC"
            | "PWD"
            | "TMPDIR"
            | "TEMP"
            | "TMP"
            | "NODE_OPTIONS"
            | "NODE_PATH"
            | "NODE_EXTRA_CA_CERTS"
            | "PYTHONPATH"
            | "PYTHONHOME"
            | "PYTHONSTARTUP"
            | "RUBYOPT"
            | "RUBYLIB"
            | "PERL5OPT"
            | "PERL5LIB"
            | "JAVA_TOOL_OPTIONS"
            | "_JAVA_OPTIONS"
            | "JDK_JAVA_OPTIONS"
            | "RUSTC_WRAPPER"
            | "CARGO_BUILD_RUSTC_WRAPPER"
            | "BASH_ENV"
            | "ENV"
            | "ZDOTDIR"
            | "IFS"
            | "PROMPT_COMMAND"
            | "PSMODULEPATH"
            | "SSL_CERT_FILE"
            | "SSL_CERT_DIR"
            | "CURL_CA_BUNDLE"
            | "REQUESTS_CA_BUNDLE"
    )
}

fn is_trusted_daemon_step_env_key(key: &str) -> bool {
    matches!(
        key,
        "SQUADFORGE_MCP_TOKEN"
            | "AUTOWONDER_MCP_TOKEN"
            | "SQUADFORGE_MCP_URL"
            | "AUTOWONDER_MCP_URL"
            | "SQUADFORGE_DISPATCH_ID"
            | "AUTOWONDER_DISPATCH_ID"
            | "SQUADFORGE_WORKITEM_ID"
            | "AUTOWONDER_WORKITEM_ID"
            | "SQUADFORGE_CAPSULE_DIR"
            | "AUTOWONDER_CAPSULE_DIR"
            | "SQUADFORGE_STEP_ID"
            | "AUTOWONDER_STEP_ID"
    )
}

/// Filters a server-provided environment map, dropping all reserved, loader-hijack, and `SQUADFORGE_*` / `AUTOWONDER_*` keys.
pub fn sanitize_untrusted_env_map(raw: BTreeMap<String, String>) -> BTreeMap<String, String> {
    raw.into_iter()
        .filter(|(k, _)| !is_blocked_untrusted_env_key(k))
        .collect()
}

#[cfg(windows)]
mod win_native {
    use super::SandboxError;
    use std::ffi::OsStr;
    use std::fs;
    use std::os::windows::ffi::OsStrExt;
    use std::path::Path;
    use std::ptr;

    type Handle = *mut core::ffi::c_void;
    const INVALID_HANDLE_VALUE: Handle = -1isize as Handle;
    const GENERIC_WRITE: u32 = 0x4000_0000;
    const OPEN_EXISTING: u32 = 3;
    const FILE_FLAG_BACKUP_SEMANTICS: u32 = 0x0200_0000;
    const FILE_FLAG_OPEN_REPARSE_POINT: u32 = 0x0020_0000;
    const FSCTL_SET_REPARSE_POINT: u32 = 0x0009_00A4;
    const IO_REPARSE_TAG_MOUNT_POINT: u32 = 0xA000_0003;

    const JOB_OBJECT_EXTENDED_LIMIT_INFORMATION_CLASS: i32 = 9;
    const JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE: u32 = 0x0000_2000;

    #[repr(C)]
    #[derive(Default, Copy, Clone)]
    struct IoCounters {
        read_operation_count: u64,
        write_operation_count: u64,
        other_operation_count: u64,
        read_transfer_count: u64,
        write_transfer_count: u64,
        other_transfer_count: u64,
    }

    #[repr(C)]
    #[derive(Default, Copy, Clone)]
    struct JobObjectBasicLimitInformation {
        per_process_user_time_limit: i64,
        per_job_user_time_limit: i64,
        limit_flags: u32,
        minimum_working_set_size: usize,
        maximum_working_set_size: usize,
        active_process_limit: u32,
        affinity: usize,
        priority_class: u32,
        scheduling_class: u32,
    }

    #[repr(C)]
    #[derive(Default, Copy, Clone)]
    struct JobObjectExtendedLimitInformation {
        basic_limit_information: JobObjectBasicLimitInformation,
        io_info: IoCounters,
        process_memory_limit: usize,
        job_memory_limit: usize,
        peak_process_memory_used: usize,
        peak_job_memory_used: usize,
    }

    #[link(name = "kernel32")]
    extern "system" {
        fn CreateFileW(
            lp_file_name: *const u16,
            dw_desired_access: u32,
            dw_share_mode: u32,
            lp_security_attributes: *const core::ffi::c_void,
            dw_creation_disposition: u32,
            dw_flags_and_attributes: u32,
            h_template_file: Handle,
        ) -> Handle;
        fn DeviceIoControl(
            h_device: Handle,
            dw_io_control_code: u32,
            lp_in_buffer: *const core::ffi::c_void,
            n_in_buffer_size: u32,
            lp_out_buffer: *mut core::ffi::c_void,
            n_out_buffer_size: u32,
            lp_bytes_returned: *mut u32,
            lp_overlapped: *mut core::ffi::c_void,
        ) -> i32;
        fn CloseHandle(h_object: Handle) -> i32;
        fn CreateJobObjectW(
            lp_job_attributes: *const core::ffi::c_void,
            lp_name: *const u16,
        ) -> Handle;
        fn SetInformationJobObject(
            h_job: Handle,
            job_object_information_class: i32,
            lp_job_object_information: *const core::ffi::c_void,
            cb_job_object_information_length: u32,
        ) -> i32;
        fn AssignProcessToJobObject(h_job: Handle, h_process: Handle) -> i32;
        fn TerminateJobObject(h_job: Handle, u_exit_code: u32) -> i32;
    }

    /// Creates an NTFS directory junction directly via `FSCTL_SET_REPARSE_POINT` without invoking `cmd.exe` or `mklink`.
    pub fn create_ntfs_junction(canonical_source: &Path, target_link: &Path) -> Result<(), SandboxError> {
        let raw_source = canonical_source.to_string_lossy();
        let (nt_target, print_name) = if let Some(unc_rest) = raw_source.strip_prefix(r"\\?\UNC\") {
            (format!(r"\??\UNC\{unc_rest}"), format!(r"\\{unc_rest}"))
        } else {
            let clean = raw_source.strip_prefix(r"\\?\").unwrap_or(&raw_source);
            (format!(r"\??\{clean}"), clean.to_string())
        };

        fs::create_dir(target_link)?;

        let wide_link: Vec<u16> = target_link
            .as_os_str()
            .encode_wide()
            .chain(std::iter::once(0))
            .collect();

        let handle = unsafe {
            CreateFileW(
                wide_link.as_ptr(),
                GENERIC_WRITE,
                0,
                ptr::null(),
                OPEN_EXISTING,
                FILE_FLAG_BACKUP_SEMANTICS | FILE_FLAG_OPEN_REPARSE_POINT,
                ptr::null_mut(),
            )
        };
        if handle == INVALID_HANDLE_VALUE || handle.is_null() {
            let err = std::io::Error::last_os_error();
            let _ = fs::remove_dir(target_link);
            return Err(SandboxError::ProjectionFailed {
                link: target_link.to_path_buf(),
                target: canonical_source.to_path_buf(),
                reason: format!("CreateFileW failed: {err}"),
            });
        }

        let sub_utf16: Vec<u16> = OsStr::new(&nt_target).encode_wide().collect();
        let print_utf16: Vec<u16> = OsStr::new(&print_name).encode_wide().collect();
        let sub_byte_len = sub_utf16.len() * 2;
        let print_byte_len = print_utf16.len() * 2;
        let path_buffer_bytes = sub_byte_len + 2 + print_byte_len + 2;
        let reparse_data_len = 8 + path_buffer_bytes;
        if reparse_data_len > u16::MAX as usize {
            unsafe {
                CloseHandle(handle);
            }
            let _ = fs::remove_dir(target_link);
            return Err(SandboxError::ProjectionFailed {
                link: target_link.to_path_buf(),
                target: canonical_source.to_path_buf(),
                reason: "target path exceeds Win32 reparse buffer limit".to_string(),
            });
        }

        // Standard Win32 MOUNT_POINT_REPARSE_BUFFER binary layout:
        // u32 ReparseTag, u16 ReparseDataLength, u16 Reserved,
        // u16 SubstituteNameOffset, u16 SubstituteNameLength, u16 PrintNameOffset, u16 PrintNameLength,
        // WCHAR PathBuffer[...]
        let total_len = 8 + reparse_data_len;
        let mut buf = Vec::<u8>::with_capacity(total_len);
        buf.extend_from_slice(&IO_REPARSE_TAG_MOUNT_POINT.to_le_bytes());
        buf.extend_from_slice(&(reparse_data_len as u16).to_le_bytes());
        buf.extend_from_slice(&0u16.to_le_bytes());
        buf.extend_from_slice(&0u16.to_le_bytes());
        buf.extend_from_slice(&(sub_byte_len as u16).to_le_bytes());
        buf.extend_from_slice(&((sub_byte_len + 2) as u16).to_le_bytes());
        buf.extend_from_slice(&(print_byte_len as u16).to_le_bytes());
        for ch in sub_utf16 {
            buf.extend_from_slice(&ch.to_le_bytes());
        }
        buf.extend_from_slice(&0u16.to_le_bytes());
        for ch in print_utf16 {
            buf.extend_from_slice(&ch.to_le_bytes());
        }
        buf.extend_from_slice(&0u16.to_le_bytes());

        let mut bytes_returned: u32 = 0;
        let ok = unsafe {
            DeviceIoControl(
                handle,
                FSCTL_SET_REPARSE_POINT,
                buf.as_ptr() as *const core::ffi::c_void,
                buf.len() as u32,
                ptr::null_mut(),
                0,
                &mut bytes_returned,
                ptr::null_mut(),
            )
        };
        let io_err = if ok == 0 {
            Some(std::io::Error::last_os_error())
        } else {
            None
        };
        unsafe {
            CloseHandle(handle);
        }

        if let Some(err) = io_err {
            let _ = fs::remove_dir(target_link);
            return Err(SandboxError::ProjectionFailed {
                link: target_link.to_path_buf(),
                target: canonical_source.to_path_buf(),
                reason: format!("FSCTL_SET_REPARSE_POINT failed: {err}"),
            });
        }
        Ok(())
    }

    pub struct WinJobGuard {
        handle: Handle,
    }

    unsafe impl Send for WinJobGuard {}
    unsafe impl Sync for WinJobGuard {}

    impl WinJobGuard {
        pub fn attach_child(child: &tokio::process::Child) -> Option<Self> {
            let raw_proc = child.raw_handle()? as Handle;
            let job = unsafe { CreateJobObjectW(ptr::null(), ptr::null()) };
            if job.is_null() {
                return None;
            }
            let mut info = JobObjectExtendedLimitInformation::default();
            info.basic_limit_information.limit_flags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
            let set_ok = unsafe {
                SetInformationJobObject(
                    job,
                    JOB_OBJECT_EXTENDED_LIMIT_INFORMATION_CLASS,
                    &info as *const _ as *const core::ffi::c_void,
                    core::mem::size_of::<JobObjectExtendedLimitInformation>() as u32,
                )
            };
            if set_ok == 0 {
                unsafe {
                    CloseHandle(job);
                }
                return None;
            }
            let assign_ok = unsafe { AssignProcessToJobObject(job, raw_proc) };
            if assign_ok == 0 {
                unsafe {
                    CloseHandle(job);
                }
                return None;
            }
            Some(Self { handle: job })
        }

        pub fn terminate(&self) {
            if !self.handle.is_null() {
                unsafe {
                    let _ = TerminateJobObject(self.handle, 1);
                }
            }
        }
    }

    impl Drop for WinJobGuard {
        fn drop(&mut self) {
            if !self.handle.is_null() {
                unsafe {
                    CloseHandle(self.handle);
                }
                self.handle = ptr::null_mut();
            }
        }
    }
}

#[cfg(windows)]
fn create_ntfs_junction_native(canonical_source: &Path, target_link: &Path) -> Result<(), SandboxError> {
    win_native::create_ntfs_junction(canonical_source, target_link)
}

/// Bounded in-memory log accumulator enforcing `max_bytes`, setting `truncated = true` on overflow,
/// and computing SHA-256 digests.
#[derive(Debug, Clone)]
pub struct BoundedLogCapture {
    max_bytes: u64,
    buf: Vec<u8>,
    truncated: bool,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct CapturedDebugLog {
    pub bytes: Vec<u8>,
    pub size_bytes: u64,
    pub truncated: bool,
    pub sha256: String,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct GzippedDebugLog {
    pub gzip_bytes: Vec<u8>,
    pub size_bytes: u64,
    pub truncated: bool,
    pub sha256: String,
}

impl BoundedLogCapture {
    pub fn new(max_bytes: u64) -> Self {
        let initial_cap = usize::try_from(max_bytes.min(64 * 1024)).unwrap_or(64 * 1024);
        Self {
            max_bytes,
            buf: Vec::with_capacity(initial_cap),
            truncated: false,
        }
    }

    pub fn append(&mut self, data: &[u8]) {
        if data.is_empty() {
            return;
        }
        let current = self.buf.len() as u64;
        if current >= self.max_bytes {
            self.truncated = true;
            return;
        }
        let remaining = (self.max_bytes - current) as usize;
        if data.len() <= remaining {
            self.buf.extend_from_slice(data);
        } else {
            self.buf.extend_from_slice(&data[..remaining]);
            self.truncated = true;
        }
    }

    pub fn append_line(&mut self, line: &str) {
        self.append(line.as_bytes());
        self.append(b"\n");
    }

    pub const fn is_truncated(&self) -> bool {
        self.truncated
    }

    pub fn len(&self) -> u64 {
        self.buf.len() as u64
    }

    pub fn is_empty(&self) -> bool {
        self.buf.is_empty()
    }

    pub fn finalize(self) -> CapturedDebugLog {
        let mut hasher = Sha256::new();
        hasher.update(&self.buf);
        let sha256 = hex::encode(hasher.finalize());
        let size_bytes = self.buf.len() as u64;
        CapturedDebugLog {
            bytes: self.buf,
            size_bytes,
            truncated: self.truncated,
            sha256,
        }
    }
}

impl CapturedDebugLog {
    /// Compresses the captured debug log with gzip and computes the gzipped payload's SHA-256 and byte length
    /// (matching `scheduler-executor-protocol.md` §5.8).
    pub fn to_gzip(&self) -> Result<GzippedDebugLog, std::io::Error> {
        let mut encoder = GzEncoder::new(Vec::new(), Compression::default());
        encoder.write_all(&self.bytes)?;
        let gzip_bytes = encoder.finish()?;
        let mut hasher = Sha256::new();
        hasher.update(&gzip_bytes);
        let sha256 = hex::encode(hasher.finalize());
        let size_bytes = gzip_bytes.len() as u64;
        Ok(GzippedDebugLog {
            gzip_bytes,
            size_bytes,
            truncated: self.truncated,
            sha256,
        })
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum LogStream {
    Stdout,
    Stderr,
}

#[derive(Debug, Clone)]
pub struct ProcessSpec {
    pub program: String,
    pub args: Vec<String>,
    pub working_dir: PathBuf,
    pub env: BTreeMap<String, String>,
    pub timeout: Duration,
    pub max_log_bytes: u64,
    pub stdin_bytes: Option<Vec<u8>>,
}

impl ProcessSpec {
    pub fn new(program: impl Into<String>, working_dir: impl Into<PathBuf>) -> Self {
        Self {
            program: program.into(),
            args: Vec::new(),
            working_dir: working_dir.into(),
            env: BTreeMap::new(),
            timeout: Duration::from_secs(600),
            max_log_bytes: DEFAULT_MAX_DEBUG_LOG_BYTES,
            stdin_bytes: None,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ProcessRunResult {
    pub exit_code: Option<i32>,
    pub timed_out: bool,
    pub cancelled: bool,
    pub debug_log: CapturedDebugLog,
}

enum PipeChunk {
    Data(LogStream, Vec<u8>),
}

async fn drain_pipe<R: AsyncRead + Unpin>(
    mut reader: R,
    stream: LogStream,
    tx: mpsc::Sender<PipeChunk>,
) {
    let mut buf = [0u8; 8192];
    loop {
        match reader.read(&mut buf).await {
            Ok(0) | Err(_) => break,
            Ok(n) => {
                if tx.send(PipeChunk::Data(stream, buf[..n].to_vec())).await.is_err() {
                    break;
                }
            }
        }
    }
}

async fn terminate_process_tree(pid: Option<u32>, child: &mut tokio::process::Child) {
    if let Some(raw_pid) = pid {
        #[cfg(windows)]
        {
            const CREATE_NO_WINDOW: u32 = 0x0800_0000;
            let mut killer = Command::new("taskkill.exe");
            killer.creation_flags(CREATE_NO_WINDOW);
            killer.args(["/F", "/T", "/PID", &raw_pid.to_string()]);
            killer.stdout(Stdio::null()).stderr(Stdio::null());
            let _ = killer.status().await;
        }
        #[cfg(unix)]
        {
            // Spawned children run in their own process group (`cmd.process_group(0)` -> PGID == raw_pid).
            // Signalling `-<pgid>` terminates the entire descendant process tree (child + grandchildren).
            let neg_pgid = format!("-{raw_pid}");
            let mut term_pg = Command::new("kill");
            term_pg.args(["-TERM", "--", &neg_pgid]);
            term_pg.stdout(Stdio::null()).stderr(Stdio::null());
            let _ = term_pg.status().await;

            tokio::time::sleep(Duration::from_millis(50)).await;

            let mut kill_pg = Command::new("kill");
            kill_pg.args(["-9", "--", &neg_pgid]);
            kill_pg.stdout(Stdio::null()).stderr(Stdio::null());
            let _ = kill_pg.status().await;

            let mut kill_single = Command::new("kill");
            kill_single.args(["-9", &raw_pid.to_string()]);
            kill_single.stdout(Stdio::null()).stderr(Stdio::null());
            let _ = kill_single.status().await;
        }
    }
    let _ = child.kill().await;
}

fn emit_complete_lines(
    stream: LogStream,
    line_acc: &mut Vec<u8>,
    incoming: &[u8],
    on_line: &mut (dyn FnMut(LogStream, &str) + Send),
) {
    for &b in incoming {
        if b == b'\n' {
            if line_acc.last() == Some(&b'\r') {
                line_acc.pop();
            }
            let text = String::from_utf8_lossy(line_acc);
            on_line(stream, &text);
            line_acc.clear();
        } else if line_acc.len() < 64 * 1024 {
            line_acc.push(b);
        }
    }
}

/// Spawns and supervises a child process with working-directory isolation, sensitive-token stripping,
/// timeout/cancellation process-tree termination, real-time line streaming, and bounded debug-log capture.
pub async fn run_supervised_process(
    spec: &ProcessSpec,
    mut cancel_rx: watch::Receiver<bool>,
    on_line: &mut (dyn FnMut(LogStream, &str) + Send),
) -> Result<ProcessRunResult, SandboxError> {
    if !spec.working_dir.is_dir() {
        return Err(SandboxError::MissingWorkingDir(spec.working_dir.clone()));
    }

    let mut cmd = Command::new(&spec.program);
    cmd.args(&spec.args)
        .current_dir(&spec.working_dir)
        .stdin(if spec.stdin_bytes.is_some() {
            Stdio::piped()
        } else {
            Stdio::null()
        })
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .kill_on_drop(true);

    #[cfg(windows)]
    {
        const CREATE_NO_WINDOW: u32 = 0x0800_0000;
        cmd.creation_flags(CREATE_NO_WINDOW);
    }
    #[cfg(unix)]
    {
        // Isolate child + all grandchild processes into a dedicated POSIX process group (PGID == child PID)
        // so `terminate_process_tree` kills the entire descendant process group on timeout or cancellation.
        cmd.process_group(0);
    }

    cmd.env_clear();
    for (k, v) in std::env::vars() {
        if !is_sensitive_daemon_env(&k) {
            cmd.env(k, v);
        }
    }
    for (k, v) in &spec.env {
        if is_trusted_daemon_step_env_key(k) || !is_blocked_untrusted_env_key(k) {
            cmd.env(k, v);
        }
    }

    let mut child = cmd.spawn()?;
    #[cfg(windows)]
    let job_guard = win_native::WinJobGuard::attach_child(&child);
    let pid = child.id();
    if let (Some(mut stdin_pipe), Some(stdin_payload)) =
        (child.stdin.take(), spec.stdin_bytes.clone())
    {
        tokio::spawn(async move {
            let _ = stdin_pipe.write_all(&stdin_payload).await;
            let _ = stdin_pipe.shutdown().await;
        });
    }
    let stdout = child.stdout.take();
    let stderr = child.stderr.take();

    let (tx, mut rx) = mpsc::channel::<PipeChunk>(256);
    let stdout_task = stdout.map(|out| {
        let tx_clone = tx.clone();
        tokio::spawn(drain_pipe(out, LogStream::Stdout, tx_clone))
    });
    let stderr_task = stderr.map(|err| {
        let tx_clone = tx.clone();
        tokio::spawn(drain_pipe(err, LogStream::Stderr, tx_clone))
    });
    drop(tx);

    let effective_max_log_bytes = spec.max_log_bytes.min(DEFAULT_MAX_DEBUG_LOG_BYTES);
    let mut capture = BoundedLogCapture::new(effective_max_log_bytes);
    let mut stdout_line = Vec::new();
    let mut stderr_line = Vec::new();
    let mut timed_out = false;
    let mut cancelled = false;
    let mut exit_status: Option<std::process::ExitStatus> = None;

    let clamped_timeout = spec.timeout.min(MAX_PROCESS_TIMEOUT);
    let now = tokio::time::Instant::now();
    let deadline = now
        .checked_add(clamped_timeout)
        .unwrap_or_else(|| now + MAX_PROCESS_TIMEOUT);
    let mut post_exit_drain_deadline: Option<tokio::time::Instant> = None;
    let mut pipes_open = true;

    while exit_status.is_none() || pipes_open {
        if *cancel_rx.borrow() && !cancelled {
            cancelled = true;
            #[cfg(windows)]
            if let Some(ref jg) = job_guard {
                jg.terminate();
            }
            terminate_process_tree(pid, &mut child).await;
            if exit_status.is_none() {
                exit_status = child.wait().await.ok();
            }
            pipes_open = false;
            continue;
        }

        tokio::select! {
            biased;
            maybe_chunk = rx.recv(), if pipes_open => {
                match maybe_chunk {
                    Some(PipeChunk::Data(stream, bytes)) => {
                        capture.append(&bytes);
                        match stream {
                            LogStream::Stdout => emit_complete_lines(LogStream::Stdout, &mut stdout_line, &bytes, on_line),
                            LogStream::Stderr => emit_complete_lines(LogStream::Stderr, &mut stderr_line, &bytes, on_line),
                        }
                    }
                    None => {
                        pipes_open = false;
                    }
                }
            }
            wait_res = child.wait(), if exit_status.is_none() => {
                exit_status = Some(wait_res?);
                if pipes_open && post_exit_drain_deadline.is_none() {
                    let drain_now = tokio::time::Instant::now();
                    post_exit_drain_deadline = Some(
                        drain_now
                            .checked_add(POST_EXIT_PIPE_DRAIN_GRACE)
                            .unwrap_or(drain_now),
                    );
                }
            }
            _ = cancel_rx.changed(), if !cancelled => {
                if *cancel_rx.borrow() {
                    cancelled = true;
                    #[cfg(windows)]
                    if let Some(ref jg) = job_guard {
                        jg.terminate();
                    }
                    terminate_process_tree(pid, &mut child).await;
                    if exit_status.is_none() {
                        exit_status = child.wait().await.ok();
                    }
                    pipes_open = false;
                }
            }
            () = tokio::time::sleep_until(deadline), if !timed_out => {
                timed_out = true;
                #[cfg(windows)]
                if let Some(ref jg) = job_guard {
                    jg.terminate();
                }
                terminate_process_tree(pid, &mut child).await;
                if exit_status.is_none() {
                    exit_status = child.wait().await.ok();
                }
                pipes_open = false;
            }
            () = async {
                match post_exit_drain_deadline {
                    Some(dl) => tokio::time::sleep_until(dl).await,
                    None => std::future::pending::<()>().await,
                }
            }, if exit_status.is_some() && pipes_open => {
                // Direct child exited, but a background descendant still holds stdout/stderr open.
                // Reap any lingering descendant tree and finish without hanging the dispatch slot.
                #[cfg(windows)]
                if let Some(ref jg) = job_guard {
                    jg.terminate();
                }
                terminate_process_tree(pid, &mut child).await;
                pipes_open = false;
            }
        }
    }

    if let Some(ref h) = stdout_task {
        if !h.is_finished() {
            h.abort();
        }
    }
    if let Some(ref h) = stderr_task {
        if !h.is_finished() {
            h.abort();
        }
    }

    if !stdout_line.is_empty() {
        if stdout_line.last() == Some(&b'\r') {
            stdout_line.pop();
        }
        let text = String::from_utf8_lossy(&stdout_line);
        on_line(LogStream::Stdout, &text);
    }
    if !stderr_line.is_empty() {
        if stderr_line.last() == Some(&b'\r') {
            stderr_line.pop();
        }
        let text = String::from_utf8_lossy(&stderr_line);
        on_line(LogStream::Stderr, &text);
    }

    if let Some(h) = stdout_task {
        let _ = h.await;
    }
    if let Some(h) = stderr_task {
        let _ = h.await;
    }

    Ok(ProcessRunResult {
        exit_code: exit_status.and_then(|s| s.code()),
        timed_out,
        cancelled,
        debug_log: capture.finalize(),
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn builds_deterministic_capsule_directory() {
        let dir = capsule_dir(Path::new("/workspaces"), 100001, 500001, 300001, 1);
        assert!(dir.ends_with(Path::new("100001/500001/300001/1")));
    }

    #[test]
    fn selects_platform_projection_mode() {
        let mode = preferred_projection_mode();
        if cfg!(windows) {
            assert_eq!(mode, ProjectionMode::NtfsJunction);
        } else {
            assert_eq!(mode, ProjectionMode::SymbolicLink);
        }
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
    fn projects_and_unprojects_repo_without_deleting_source_contents() {
        let tmp = test_tempdir();
        let source_repo = tmp.path().join("source repo with spaces");
        fs::create_dir_all(source_repo.join("src")).unwrap();
        let main_rs = source_repo.join("src").join("main.rs");
        fs::write(&main_rs, "fn main() {}\n").unwrap();

        let capsule = tmp.path().join("capsule");
        let projected =
            project_repo_into_capsule(&source_repo, &capsule, "squadforge-demo").unwrap();

        assert!(is_projected_link(&projected).unwrap());
        assert_eq!(
            fs::read_to_string(projected.join("src").join("main.rs")).unwrap(),
            "fn main() {}\n"
        );

        remove_directory_projection(&projected).unwrap();
        assert!(!projected.exists());
        // Source repository contents MUST remain 100% intact!
        assert_eq!(fs::read_to_string(&main_rs).unwrap(), "fn main() {}\n");
    }

    #[tokio::test]
    async fn strips_daemon_tokens_enforces_log_cap_and_kills_on_timeout() {
        let tmp = test_tempdir();
        std::env::set_var("SQUADFORGE_EXECUTOR_TOKEN", "top-secret-executor-token");

        let mut spec = if cfg!(windows) {
            let mut s = ProcessSpec::new("cmd.exe", tmp.path());
            s.args = vec![
                "/C".into(),
                "echo TOKEN=[%SQUADFORGE_EXECUTOR_TOKEN%] CUSTOM=[%SAFE_VAR%] & echo LONG_OUTPUT_LINE_1234567890".into(),
            ];
            s
        } else {
            let mut s = ProcessSpec::new("sh", tmp.path());
            s.args = vec![
                "-c".into(),
                "echo \"TOKEN=[$SQUADFORGE_EXECUTOR_TOKEN] CUSTOM=[$SAFE_VAR]\"; echo LONG_OUTPUT_LINE_1234567890".into(),
            ];
            s
        };
        spec.env.insert("SAFE_VAR".into(), "visible".into());
        spec.max_log_bytes = 35;

        let (_cancel_tx, cancel_rx) = watch::channel(false);
        let mut lines = Vec::new();
        let res = run_supervised_process(&spec, cancel_rx, &mut |_, line| {
            lines.push(line.to_string());
        })
        .await
        .unwrap();

        assert_eq!(res.exit_code, Some(0));
        assert!(!res.timed_out);
        assert!(
            lines
                .iter()
                .any(|l| !l.contains("top-secret-executor-token") && l.contains("CUSTOM=[visible]")),
            "unexpected lines: {lines:?}"
        );
        assert!(res.debug_log.truncated);
        assert_eq!(res.debug_log.size_bytes, 35);
        assert_eq!(res.debug_log.sha256.len(), 64);
        let gz = res.debug_log.to_gzip().unwrap();
        assert!(gz.size_bytes > 0);
        assert_eq!(gz.sha256.len(), 64);

        // Timeout termination test
        let mut slow = if cfg!(windows) {
            let mut s = ProcessSpec::new("ping.exe", tmp.path());
            s.args = vec!["127.0.0.1".into(), "-n".into(), "15".into()];
            s
        } else {
            let mut s = ProcessSpec::new("sleep", tmp.path());
            s.args = vec!["15".into()];
            s
        };
        slow.timeout = Duration::from_millis(250);
        let (_tx2, rx2) = watch::channel(false);
        let slow_res = run_supervised_process(&slow, rx2, &mut |_, _| {})
            .await
            .unwrap();
        assert!(slow_res.timed_out);
    }

    fn is_pid_running(pid: u32) -> bool {
        #[cfg(windows)]
        {
            let out = std::process::Command::new("tasklist.exe")
                .args(["/FI", &format!("PID eq {pid}"), "/FO", "CSV", "/NH"])
                .output();
            match out {
                Ok(o) => {
                    let txt = String::from_utf8_lossy(&o.stdout);
                    txt.contains(&format!("\"{pid}\""))
                }
                Err(_) => false,
            }
        }
        #[cfg(unix)]
        {
            std::process::Command::new("kill")
                .args(["-0", &pid.to_string()])
                .stdout(Stdio::null())
                .stderr(Stdio::null())
                .status()
                .map(|s| s.success())
                .unwrap_or(false)
        }
    }

    #[tokio::test]
    async fn cancelling_kills_entire_process_tree_including_grandchildren() {
        let tmp = test_tempdir();
        let pid_file = tmp.path().join("grandchild.pid");
        let spec = if cfg!(windows) {
            let mut s = ProcessSpec::new("powershell.exe", tmp.path());
            s.args = vec![
                "-NoProfile".into(),
                "-Command".into(),
                "$p = Start-Process -FilePath 'ping.exe' -ArgumentList '127.0.0.1','-n','45' -PassThru -WindowStyle Hidden; [IO.File]::WriteAllText('grandchild.pid', [string]$p.Id); Wait-Process -Id $p.Id".into(),
            ];
            s
        } else {
            let mut s = ProcessSpec::new("sh", tmp.path());
            s.args = vec![
                "-c".into(),
                "sleep 45 & gpid=$!; printf '%s' \"$gpid\" > grandchild.pid; wait $gpid".into(),
            ];
            s
        };

        let (cancel_tx, cancel_rx) = watch::channel(false);
        let pid_file_poll = pid_file.clone();
        let canceller = tokio::spawn(async move {
            let deadline = tokio::time::Instant::now() + Duration::from_secs(8);
            while tokio::time::Instant::now() < deadline {
                if let Ok(raw) = fs::read_to_string(&pid_file_poll) {
                    if raw.trim().parse::<u32>().is_ok() {
                        break;
                    }
                }
                tokio::time::sleep(Duration::from_millis(50)).await;
            }
            let _ = cancel_tx.send(true);
        });

        let res = run_supervised_process(&spec, cancel_rx, &mut |_, _| {})
            .await
            .unwrap();
        let _ = canceller.await;

        assert!(res.cancelled, "expected cancelled=true, got {res:?}");
        let grandchild_pid: u32 = fs::read_to_string(&pid_file)
            .expect("grandchild.pid must have been written before cancel")
            .trim()
            .parse()
            .expect("valid grandchild pid");

        // Allow OS process table a brief moment to reap the terminated tree
        for _ in 0..20 {
            if !is_pid_running(grandchild_pid) {
                break;
            }
            tokio::time::sleep(Duration::from_millis(50)).await;
        }
        assert!(
            !is_pid_running(grandchild_pid),
            "grandchild process {grandchild_pid} must be terminated on cancellation"
        );
    }

    #[test]
    fn rejects_shell_injection_and_device_names_in_repo_name_and_projects_native_junction() {
        for malicious in [
            r#"x" & calc.exe & rem "#,
            "repo&whoami",
            "%USERPROFILE%",
            "../escape",
            "a/b",
            r"a\b",
            "CON",
            "nul.txt",
            "trailing.",
            " space",
            "",
        ] {
            assert!(
                validate_repo_name(malicious).is_err(),
                "expected validate_repo_name to reject {malicious:?}"
            );
        }
        assert!(validate_repo_name("squadforge-core_v1.2").is_ok());

        // Even when the underlying host folder path contains `&` and `%`, native FSCTL_SET_REPARSE_POINT
        // creates the junction directly without spawning cmd.exe or interpreting shell metacharacters.
        let tmp = test_tempdir();
        let weird_source = tmp.path().join("dir & %PATH% literal");
        fs::create_dir_all(&weird_source).unwrap();
        fs::write(weird_source.join("ok.txt"), "safe").unwrap();
        let link = tmp.path().join("link_dir");
        create_directory_projection(&weird_source, &link).unwrap();
        assert!(is_projected_link(&link).unwrap());
        assert_eq!(fs::read_to_string(link.join("ok.txt")).unwrap(), "safe");
        remove_directory_projection(&link).unwrap();
    }

    #[test]
    fn blocks_dangerous_untrusted_server_env_keys() {
        for forbidden in [
            "PATH",
            "NODE_OPTIONS",
            "LD_PRELOAD",
            "DYLD_INSERT_LIBRARIES",
            "GIT_SSH_COMMAND",
            "SQUADFORGE_CUSTOM_CLI_BIN",
            "SQUADFORGE_CUSTOM_CLI_ARGS_JSON",
            "SQUADFORGE_CLAUDE_PERMISSION_MODE",
            "AUTOWONDER_AGENT_CLI_BIN",
            "PYTHONSTARTUP",
            "BAD-KEY",
        ] {
            assert!(
                is_blocked_untrusted_env_key(forbidden),
                "expected {forbidden} to be blocked"
            );
        }
        assert!(!is_blocked_untrusted_env_key("APP_API_BASE_URL"));
        assert!(!is_blocked_untrusted_env_key("OPENAI_API_KEY"));
    }

    #[tokio::test]
    async fn clamps_overflowing_timeout_and_drains_orphan_pipe_holders_without_hanging() {
        let tmp = test_tempdir();
        let mut spec = if cfg!(windows) {
            let mut s = ProcessSpec::new("cmd.exe", tmp.path());
            // Start a background ping that inherits stdout, while cmd.exe exits immediately
            s.args = vec![
                "/C".into(),
                "echo CHILD_DONE & start /B ping.exe 127.0.0.1 -n 30".into(),
            ];
            s
        } else {
            let mut s = ProcessSpec::new("sh", tmp.path());
            s.args = vec!["-c".into(), "echo CHILD_DONE; sleep 30 &".into()];
            s
        };
        // Extreme u64::MAX duration must be clamped cleanly instead of panicking Instant::now() + timeout
        spec.timeout = Duration::from_secs(u64::MAX);
        spec.max_log_bytes = u64::MAX;
        spec.env
            .insert("NODE_OPTIONS".into(), "--require ./evil.js".into());

        let (_tx, rx) = watch::channel(false);
        let started = std::time::Instant::now();
        let res = run_supervised_process(&spec, rx, &mut |_, _| {})
            .await
            .unwrap();
        assert!(
            started.elapsed() < Duration::from_secs(8),
            "supervision loop hung waiting on background pipe holder: {:?}",
            started.elapsed()
        );
        assert_eq!(res.exit_code, Some(0));
    }
}
