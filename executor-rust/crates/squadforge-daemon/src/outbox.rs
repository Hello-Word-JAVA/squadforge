use crate::callbacks::PendingDeliverableFile;
use crate::{DaemonError, DurableOutboxEntry};
use squadforge_protocol::WsFrame;
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::Mutex;

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum AckOutcome {
    /// Frame was accepted or terminally rejected (`retryable == false`); removed from outbox.
    RemovedTerminal,
    /// Server explicitly requested retry (`accepted == false, retryable == true`); retained in outbox.
    RetainedRetryable,
    /// Frame was not an outbox acknowledgement or did not match any pending entry.
    Ignored,
}

/// Disk-persisted durable outbox (`outbox.json`) guaranteeing at-least-once delivery of deliverables
/// and terminal frames (`TASK_RESULT` and `TASK_HANDOFF`) across HTTP 5xx, WS NACKs, disconnects, or restarts.
pub struct DurableOutbox {
    path: PathBuf,
    inner: Mutex<OutboxState>,
}

struct OutboxState {
    next_seq: u64,
    entries: Vec<DurableOutboxEntry>,
}

impl DurableOutbox {
    /// Opens or creates `outbox.json` at `path`, restoring any pending terminal frames from disk.
    pub fn open(path: impl Into<PathBuf>) -> Result<Self, DaemonError> {
        let path = path.into();
        if let Some(parent) = path.parent() {
            fs::create_dir_all(parent)?;
        }
        let entries: Vec<DurableOutboxEntry> = if path.is_file() {
            let raw = fs::read_to_string(&path)?;
            if raw.trim().is_empty() {
                Vec::new()
            } else {
                match serde_json::from_str(&raw) {
                    Ok(parsed) => parsed,
                    Err(_) => {
                        // Corrupted outbox.json must not brick daemon startup: quarantine backup and start fresh.
                        let corrupt_bak = path.with_extension("json.corrupt");
                        let _ = fs::rename(&path, &corrupt_bak);
                        Vec::new()
                    }
                }
            }
        } else {
            Vec::new()
        };
        let next_seq = entries
            .iter()
            .map(|e| e.seq)
            .max()
            .unwrap_or(0)
            .saturating_add(1);

        let outbox = Self {
            path,
            inner: Mutex::new(OutboxState { next_seq, entries }),
        };
        if !outbox.path.is_file() {
            outbox.persist_locked(&outbox.inner.lock().unwrap().entries)?;
        }
        Ok(outbox)
    }

    pub fn path(&self) -> &Path {
        &self.path
    }

    /// Persists a terminal outbound frame (`TASK_RESULT` or `TASK_HANDOFF`) to `outbox.json` BEFORE WS transmission.
    pub fn enqueue(
        &self,
        dispatch_id: i64,
        frame: WsFrame,
    ) -> Result<DurableOutboxEntry, DaemonError> {
        self.enqueue_with_deliverables(dispatch_id, 0, frame, Vec::new())
    }

    /// Persists a terminal frame together with any pending local deliverables that MUST be uploaded
    /// and accepted by the server before the frame may be transmitted.
    pub fn enqueue_with_deliverables(
        &self,
        dispatch_id: i64,
        workitem_id: i64,
        frame: WsFrame,
        pending_deliverables: Vec<PendingDeliverableFile>,
    ) -> Result<DurableOutboxEntry, DaemonError> {
        let mut guard = self.inner.lock().unwrap();
        let entry = DurableOutboxEntry {
            seq: guard.next_seq,
            dispatch_id,
            workitem_id,
            frame,
            pending_deliverables,
        };
        guard.next_seq = guard.next_seq.saturating_add(1);
        guard.entries.push(entry.clone());
        self.persist_locked(&guard.entries)?;
        Ok(entry)
    }

    /// Updates the remaining pending deliverables list for `seq` after full or partial upload progress.
    pub fn update_pending_deliverables(
        &self,
        seq: u64,
        remaining: Vec<PendingDeliverableFile>,
    ) -> Result<(), DaemonError> {
        let mut guard = self.inner.lock().unwrap();
        if let Some(entry) = guard.entries.iter_mut().find(|e| e.seq == seq) {
            if entry.pending_deliverables != remaining {
                entry.pending_deliverables = remaining;
                self.persist_locked(&guard.entries)?;
            }
        }
        Ok(())
    }

    /// Returns a snapshot of all pending entries ordered by `seq`.
    pub fn pending(&self) -> Vec<DurableOutboxEntry> {
        let guard = self.inner.lock().unwrap();
        let mut list = guard.entries.clone();
        list.sort_by_key(|e| e.seq);
        list
    }

    pub fn contains_seq(&self, seq: u64) -> bool {
        self.inner
            .lock()
            .unwrap()
            .entries
            .iter()
            .any(|e| e.seq == seq)
    }

    pub fn is_empty(&self) -> bool {
        self.inner.lock().unwrap().entries.is_empty()
    }

    pub fn len(&self) -> usize {
        self.inner.lock().unwrap().entries.len()
    }

    /// Removes a confirmed entry by `seq` and persists the updated `outbox.json` atomically.
    pub fn remove(&self, seq: u64) -> Result<bool, DaemonError> {
        let mut guard = self.inner.lock().unwrap();
        let before = guard.entries.len();
        guard.entries.retain(|e| e.seq != seq);
        let removed = guard.entries.len() != before;
        if removed {
            self.persist_locked(&guard.entries)?;
        }
        Ok(removed)
    }

    /// Processes explicit server acknowledgement frames (`TASK_RESULT_ACK` / `TASK_HANDOFF_RESULT`).
    /// Only removes entries on matching `accepted == true` or non-retryable terminal rejection.
    pub fn acknowledge_outcome(&self, frame: &WsFrame) -> Result<AckOutcome, DaemonError> {
        let mut guard = self.inner.lock().unwrap();
        let before = guard.entries.len();
        match frame {
            WsFrame::TaskResultAck {
                dispatch_id,
                accepted,
                result_id: ack_result_id,
                disposition,
                retryable,
                ..
            } => {
                let is_retryable = !*accepted
                    && (*retryable == Some(true)
                        || disposition
                            .as_deref()
                            .map(|d| d.eq_ignore_ascii_case("RETRYABLE"))
                            .unwrap_or(false));
                let is_terminal = *accepted
                    || *retryable == Some(false)
                    || disposition
                        .as_deref()
                        .map(|d| {
                            d.eq_ignore_ascii_case("ACCEPTED") || d.eq_ignore_ascii_case("REJECTED")
                        })
                        .unwrap_or(false);

                let matches_entry = |e: &DurableOutboxEntry| -> bool {
                    if e.dispatch_id != *dispatch_id {
                        return false;
                    }
                    match &e.frame {
                        WsFrame::TaskResult {
                            result_id: entry_result_id,
                            ..
                        } => match (entry_result_id.as_deref(), ack_result_id.as_deref()) {
                            (Some(er), Some(ar)) if !er.is_empty() && !ar.is_empty() => er == ar,
                            _ => true,
                        },
                        _ => false,
                    }
                };

                if !guard.entries.iter().any(matches_entry) {
                    return Ok(AckOutcome::Ignored);
                }

                if is_retryable {
                    return Ok(AckOutcome::RetainedRetryable);
                }
                if is_terminal {
                    guard.entries.retain(|e| !matches_entry(e));
                    if guard.entries.len() != before {
                        self.persist_locked(&guard.entries)?;
                        return Ok(AckOutcome::RemovedTerminal);
                    }
                }
                Ok(AckOutcome::RetainedRetryable)
            }
            WsFrame::TaskHandoffResult {
                dispatch_id,
                status,
                ..
            } => {
                let matches_handoff = |e: &DurableOutboxEntry| {
                    e.dispatch_id == *dispatch_id && matches!(e.frame, WsFrame::TaskHandoff { .. })
                };
                if !guard.entries.iter().any(matches_handoff) {
                    return Ok(AckOutcome::Ignored);
                }
                if status.eq_ignore_ascii_case("RETRYABLE") {
                    return Ok(AckOutcome::RetainedRetryable);
                }
                guard.entries.retain(|e| !matches_handoff(e));
                if guard.entries.len() != before {
                    self.persist_locked(&guard.entries)?;
                    return Ok(AckOutcome::RemovedTerminal);
                }
                Ok(AckOutcome::Ignored)
            }
            _ => Ok(AckOutcome::Ignored),
        }
    }

    pub fn acknowledge_by_server_frame(&self, frame: &WsFrame) -> Result<bool, DaemonError> {
        Ok(self.acknowledge_outcome(frame)? == AckOutcome::RemovedTerminal)
    }

    fn persist_locked(&self, entries: &[DurableOutboxEntry]) -> Result<(), DaemonError> {
        let payload = serde_json::to_vec_pretty(entries)?;
        let tmp_path = self.path.with_extension("json.tmp");
        fs::write(&tmp_path, &payload)?;
        if let Err(_rename_err) = fs::rename(&tmp_path, &self.path) {
            fs::write(&self.path, &payload)?;
            let _ = fs::remove_file(&tmp_path);
        }
        Ok(())
    }
}
