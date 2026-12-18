use serde::{de, Deserialize, Deserializer, Serialize};
use std::collections::BTreeMap;

pub const DEFAULT_DEBUG_LOG_MAX_BYTES: u64 = 200 * 1024 * 1024;
pub const FEATURE_DEBUG_LOG_V1: &str = "DEBUG_LOG_V1";
pub const FEATURE_EXECUTOR_RESTART_V1: &str = "EXECUTOR_RESTART_V1";
pub const FEATURE_EXECUTOR_UPDATE_V1: &str = "EXECUTOR_UPDATE_V1";

const fn default_debug_log_max_bytes() -> u64 {
    DEFAULT_DEBUG_LOG_MAX_BYTES
}

const fn default_attempt() -> i32 {
    1
}

const fn default_tenant_id() -> i64 {
    1
}

const fn default_true() -> bool {
    true
}

fn default_schema_version() -> String {
    "squadForge.taskPackage.v1".to_string()
}

fn default_handoff_to_type() -> String {
    "HUMAN".to_string()
}

/// Flexible deserializer accepting JSON strings, integers, or floats as `String`.
fn deserialize_string_or_number<'de, D>(deserializer: D) -> Result<String, D::Error>
where
    D: Deserializer<'de>,
{
    let val = serde_json::Value::deserialize(deserializer)?;
    match val {
        serde_json::Value::String(s) => Ok(s),
        serde_json::Value::Number(n) => Ok(n.to_string()),
        serde_json::Value::Bool(b) => Ok(b.to_string()),
        serde_json::Value::Null => Ok(String::new()),
        other => Err(de::Error::custom(format!(
            "expected string or number, got {other}"
        ))),
    }
}

fn deserialize_opt_string_or_number<'de, D>(deserializer: D) -> Result<Option<String>, D::Error>
where
    D: Deserializer<'de>,
{
    let val = Option::<serde_json::Value>::deserialize(deserializer)?;
    match val {
        None | Some(serde_json::Value::Null) => Ok(None),
        Some(serde_json::Value::String(s)) => Ok(Some(s)),
        Some(serde_json::Value::Number(n)) => Ok(Some(n.to_string())),
        Some(serde_json::Value::Bool(b)) => Ok(Some(b.to_string())),
        Some(other) => Err(de::Error::custom(format!(
            "expected optional string or number, got {other}"
        ))),
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DebugLogDirective {
    pub enabled: bool,
    #[serde(default = "default_debug_log_max_bytes")]
    pub max_bytes: u64,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DebugLogReport {
    pub status: String,
    pub channel: String,
    pub size_bytes: u64,
    pub sha256: String,
    pub truncated: bool,
    pub error: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct ExecutorLaunchSpec {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub runtime_version: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub workspace_root: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub daemon_name: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub debug: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub memory_mode: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub max_concurrent_dispatches: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub model: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub reasoning_effort: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub context_window: Option<u64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub restart_mode: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ExpectedDeliverable {
    pub path: String,
    pub sha256: String,
    pub size_bytes: u64,
}

/// Wire protocol frames exchanged over `/ws/executor` matching SquadForge's scheduler-executor-protocol.md §5.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "type")]
pub enum WsFrame {
    #[serde(rename = "TASK_DISPATCH", rename_all = "camelCase")]
    TaskDispatch {
        dispatch_id: i64,
        #[serde(default)]
        executor_id: i64,
        tenant_id: i64,
        workitem_id: i64,
        #[serde(default = "default_attempt")]
        attempt: i32,
        download_url: String,
        #[serde(default)]
        md5: String,
        #[serde(default)]
        size: u64,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        checksum: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        debug_log: Option<DebugLogDirective>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        environment_variables: Option<BTreeMap<String, String>>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        dispatch_mcp_token: Option<String>,
    },
    #[serde(rename = "TASK_ACK", rename_all = "camelCase")]
    TaskAck { dispatch_id: i64 },
    #[serde(rename = "TASK_PROGRESS", rename_all = "camelCase")]
    TaskProgress {
        dispatch_id: i64,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        event_type: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        result_summary: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        step_id: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        step_name: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        step_order: Option<i32>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        message: Option<String>,
    },
    #[serde(rename = "TASK_RESULT", rename_all = "camelCase")]
    TaskResult {
        dispatch_id: i64,
        success: bool,
        #[serde(default)]
        result_summary: String,
        #[serde(default)]
        error: String,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        debug_log: Option<DebugLogReport>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        result_protocol_version: Option<i32>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        result_id: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        expected_deliverables: Option<Vec<ExpectedDeliverable>>,
    },
    #[serde(rename = "TASK_RESULT_ACK", rename_all = "camelCase")]
    TaskResultAck {
        dispatch_id: i64,
        #[serde(default)]
        accepted: bool,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        result_protocol_version: Option<i32>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        result_id: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        disposition: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        retryable: Option<bool>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        reason_code: Option<String>,
    },
    #[serde(rename = "TASK_HANDOFF", rename_all = "camelCase")]
    TaskHandoff {
        dispatch_id: i64,
        workitem_id: i64,
        to: String,
        to_type: String,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        next_role: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        reason: Option<String>,
    },
    #[serde(rename = "TASK_HANDOFF_RESULT", rename_all = "camelCase")]
    TaskHandoffResult {
        dispatch_id: i64,
        #[serde(default)]
        workitem_id: i64,
        #[serde(default)]
        status: String,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        downstream_dispatch_id: Option<i64>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        target_type: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        target_ref: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        reason_code: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        message: Option<String>,
    },
    #[serde(rename = "HEARTBEAT", rename_all = "camelCase")]
    Heartbeat {
        #[serde(default)]
        executor_id: i64,
        #[serde(default, skip_serializing_if = "Vec::is_empty")]
        protocol_features: Vec<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        version: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        model: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        started_at: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        running_dispatch_ids: Option<Vec<i64>>,
    },
    #[serde(rename = "ARTIFACT_UPLOADED", rename_all = "camelCase")]
    ArtifactUploaded {
        dispatch_id: i64,
        workitem_id: i64,
        name: String,
        artifact_type: String,
        oss_ref: String,
        size: u64,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        meta_json: Option<String>,
    },
    #[serde(rename = "TASK_GUIDANCE", rename_all = "camelCase")]
    TaskGuidance {
        #[serde(default)]
        executor_id: i64,
        guidance_id: i64,
        dispatch_id: i64,
        #[serde(default)]
        workitem_id: i64,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        target_agent_id: Option<i64>,
        content: String,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        mode: Option<String>,
    },
    #[serde(rename = "TASK_GUIDANCE_ACK", rename_all = "camelCase")]
    TaskGuidanceAck {
        guidance_id: i64,
        dispatch_id: i64,
        status: String,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        error: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        reply_markdown: Option<String>,
    },
    #[serde(rename = "TASK_PAUSE", rename_all = "camelCase")]
    TaskPause {
        dispatch_id: i64,
        #[serde(default)]
        executor_id: i64,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        cancel: Option<bool>,
    },
    #[serde(rename = "TASK_PAUSED", rename_all = "camelCase")]
    TaskPaused {
        dispatch_id: i64,
        #[serde(default)]
        checkpoint_seq: i64,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        checkpoint_sha256: Option<String>,
    },
    #[serde(rename = "TASK_PAUSE_FAILED", rename_all = "camelCase")]
    TaskPauseFailed {
        dispatch_id: i64,
        error: String,
    },
    #[serde(rename = "TASK_BUSY", rename_all = "camelCase")]
    TaskBusy {
        dispatch_id: i64,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        reason: Option<String>,
    },
    #[serde(rename = "EXECUTOR_RESTART", rename_all = "camelCase")]
    ExecutorRestart {
        #[serde(default)]
        executor_id: i64,
        request_id: String,
        #[serde(default)]
        update: bool,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        restart_mode: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        target_runtime_version: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        issued_at: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        launch: Option<ExecutorLaunchSpec>,
    },
    #[serde(rename = "EXECUTOR_RESTART_RESULT", rename_all = "camelCase")]
    ExecutorRestartResult {
        request_id: String,
        status: String,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        message: Option<String>,
    },
    #[serde(rename = "EXECUTOR_UPGRADE", rename_all = "camelCase")]
    ExecutorUpgrade {
        #[serde(default)]
        executor_id: i64,
        request_id: String,
        target_version: String,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        result_receipt_ack: Option<bool>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        issued_at: Option<String>,
    },
    #[serde(rename = "EXECUTOR_UPGRADE_RESULT", rename_all = "camelCase")]
    ExecutorUpgradeResult {
        request_id: String,
        status: String,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        phase: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        version: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        current_version: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        terminal: Option<bool>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        error: Option<String>,
    },
    #[serde(rename = "CONVERSATION_TURN", rename_all = "camelCase")]
    ConversationTurn {
        #[serde(default)]
        executor_id: i64,
        conversation_id: i64,
        turn_id: i64,
        #[serde(default)]
        agent_id: i64,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        dispatch_attempt: Option<i32>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        conversation_delivery_protocol_version: Option<i32>,
        #[serde(default)]
        content: String,
        #[serde(default)]
        system_prompt: String,
        #[serde(default)]
        cli_session_ref: String,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        mcp_token: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        environment_variables: Option<BTreeMap<String, String>>,
    },
    #[serde(rename = "CONVERSATION_TURN_CANCEL", rename_all = "camelCase")]
    ConversationTurnCancel {
        #[serde(default)]
        executor_id: i64,
        conversation_id: i64,
        turn_id: i64,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        dispatch_attempt: Option<i32>,
    },
    #[serde(rename = "CONVERSATION_TURN_ACK", rename_all = "camelCase")]
    ConversationTurnAck {
        conversation_id: i64,
        turn_id: i64,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        dispatch_attempt: Option<i32>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        conversation_delivery_protocol_version: Option<i32>,
        status: String,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        error: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        reply_markdown: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        session_id: Option<String>,
    },
    #[serde(rename = "CONVERSATION_COMMANDS_PROBE", rename_all = "camelCase")]
    ConversationCommandsProbe {
        #[serde(default)]
        executor_id: i64,
        conversation_id: i64,
    },
    #[serde(rename = "CONVERSATION_COMMANDS_RESULT", rename_all = "camelCase")]
    ConversationCommandsResult {
        conversation_id: i64,
        status: String,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        commands: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        error: Option<String>,
    },
    #[serde(rename = "CONVERSATION_DELIVERY_ACK", rename_all = "camelCase")]
    ConversationDeliveryAck {
        #[serde(default)]
        conversation_id: i64,
        #[serde(default)]
        turn_id: i64,
    },
}

impl WsFrame {
    /// Builds a standard executor `HEARTBEAT` advertising `DEBUG_LOG_V1` and `EXECUTOR_RESTART_V1`.
    pub fn heartbeat(
        executor_id: i64,
        version: Option<String>,
        model: Option<String>,
        started_at: Option<String>,
        running_dispatch_ids: Vec<i64>,
    ) -> Self {
        Self::heartbeat_with_capabilities(
            executor_id,
            version,
            model,
            started_at,
            running_dispatch_ids,
            true,
            false,
        )
    }

    /// Builds an executor `HEARTBEAT` declaring only capabilities genuinely backed by the active runtime.
    pub fn heartbeat_with_capabilities(
        executor_id: i64,
        version: Option<String>,
        model: Option<String>,
        started_at: Option<String>,
        running_dispatch_ids: Vec<i64>,
        restart_supported: bool,
        upgrade_supported: bool,
    ) -> Self {
        let mut features = vec![FEATURE_DEBUG_LOG_V1.to_string()];
        if restart_supported {
            features.push(FEATURE_EXECUTOR_RESTART_V1.to_string());
        }
        if upgrade_supported {
            features.push(FEATURE_EXECUTOR_UPDATE_V1.to_string());
        }
        Self::Heartbeat {
            executor_id,
            protocol_features: features,
            version,
            model,
            started_at,
            running_dispatch_ids: Some(running_dispatch_ids),
        }
    }

    pub const fn is_terminal_outbound(&self) -> bool {
        matches!(self, Self::TaskResult { .. } | Self::TaskHandoff { .. })
    }
}

/// Structured progress event emitted by an `AgentProvider` during SDLC execution.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct RuntimeEvent {
    pub event_type: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub step_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub step_name: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub step_order: Option<i32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub message: Option<String>,
}

impl RuntimeEvent {
    pub fn step_started(step_order: i32, step_id: impl Into<String>, step_name: impl Into<String>) -> Self {
        let sid = step_id.into();
        let sname = step_name.into();
        Self {
            event_type: "step.started".to_string(),
            step_id: Some(sid),
            step_name: Some(sname.clone()),
            step_order: Some(step_order),
            message: Some(format!("Started step {step_order}: {sname}")),
        }
    }

    pub fn agent_progress(
        step_order: i32,
        step_id: impl Into<String>,
        step_name: impl Into<String>,
        message: impl Into<String>,
    ) -> Self {
        Self {
            event_type: "agent.progress".to_string(),
            step_id: Some(step_id.into()),
            step_name: Some(step_name.into()),
            step_order: Some(step_order),
            message: Some(message.into()),
        }
    }

    pub fn step_completed(step_order: i32, step_id: impl Into<String>, step_name: impl Into<String>) -> Self {
        let sid = step_id.into();
        let sname = step_name.into();
        Self {
            event_type: "step.completed".to_string(),
            step_id: Some(sid),
            step_name: Some(sname.clone()),
            step_order: Some(step_order),
            message: Some(format!("Completed step {step_order}: {sname}")),
        }
    }

    pub fn to_ws_progress(&self, dispatch_id: i64) -> WsFrame {
        let summary = match (&self.message, &self.step_name) {
            (Some(msg), _) if !msg.is_empty() => format!("{}: {}", self.event_type, msg),
            (_, Some(name)) if !name.is_empty() => format!("{}: {}", self.event_type, name),
            _ => self.event_type.clone(),
        };
        WsFrame::TaskProgress {
            dispatch_id,
            event_type: Some(self.event_type.clone()),
            result_summary: Some(summary),
            step_id: self.step_id.clone(),
            step_name: self.step_name.clone(),
            step_order: self.step_order,
            message: self.message.clone(),
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct TeammateManifestEntry {
    #[serde(default)]
    pub role_name: String,
    #[serde(default, deserialize_with = "deserialize_opt_string_or_number")]
    pub agent_id: Option<String>,
    #[serde(default, deserialize_with = "deserialize_opt_string_or_number")]
    pub dispatch_id: Option<String>,
    #[serde(default)]
    pub dir: Option<String>,
}

/// Capsule root `manifest.json` (`squadForge.taskPackage.v1`).
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct CapsuleManifest {
    #[serde(default = "default_schema_version")]
    pub schema_version: String,
    #[serde(default)]
    pub package_id: String,
    #[serde(default, deserialize_with = "deserialize_string_or_number")]
    pub tenant_id: String,
    #[serde(default, deserialize_with = "deserialize_string_or_number")]
    pub workitem_id: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub work_type: Option<String>,
    #[serde(default, deserialize_with = "deserialize_string_or_number")]
    pub dispatch_id: String,
    #[serde(default = "default_attempt")]
    pub attempt: i32,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub idempotency_key: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none", deserialize_with = "deserialize_opt_string_or_number")]
    pub sdlc_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none", deserialize_with = "deserialize_opt_string_or_number")]
    pub sdlc_step_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none", deserialize_with = "deserialize_opt_string_or_number")]
    pub agent_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none", deserialize_with = "deserialize_opt_string_or_number")]
    pub agent_version_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none", deserialize_with = "deserialize_opt_string_or_number")]
    pub executor_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub role_code: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub role_name: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none", deserialize_with = "deserialize_opt_string_or_number")]
    pub created_at: Option<String>,
    #[serde(default)]
    pub file_digests: BTreeMap<String, String>,
    #[serde(default)]
    pub teammates: Vec<TeammateManifestEntry>,
}

/// Capsule `identity.json` describing the acting digital employee.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct AgentIdentitySpec {
    #[serde(default)]
    pub name: String,
    #[serde(default)]
    pub role_code: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub role_name: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub business_background: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub responsibilities: Option<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub operating_rules: Vec<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub system_prompt: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct SdlcChecklistItem {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub text: String,
    #[serde(default)]
    pub checked: bool,
}

/// Single step in `sdlc.json`.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct SdlcStepSpec {
    #[serde(default, deserialize_with = "deserialize_string_or_number")]
    pub id: String,
    #[serde(default)]
    pub name: String,
    #[serde(default)]
    pub kind: String,
    #[serde(default, alias = "stepOrder", skip_serializing_if = "Option::is_none")]
    pub order: Option<i32>,
    #[serde(default = "default_true")]
    pub required: bool,
    #[serde(default, alias = "instructionMd", skip_serializing_if = "Option::is_none")]
    pub instruction: Option<String>,
    #[serde(
        default,
        alias = "handoffTarget",
        alias = "nextOwner",
        alias = "to",
        skip_serializing_if = "Option::is_none"
    )]
    pub target: Option<String>,
    #[serde(default, alias = "toType", skip_serializing_if = "Option::is_none")]
    pub target_type: Option<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub checklist: Vec<SdlcChecklistItem>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub gate_policy: BTreeMap<String, serde_json::Value>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub timeout_seconds: Option<u64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub retry_budget: Option<u32>,
}

/// Capsule `sdlc.json` workflow specification.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct SdlcSpec {
    #[serde(default, skip_serializing_if = "Option::is_none", deserialize_with = "deserialize_opt_string_or_number")]
    pub sdlc_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub workflow: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none", deserialize_with = "deserialize_opt_string_or_number")]
    pub current_step_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub stage_timing_enabled: Option<bool>,
    #[serde(default)]
    pub steps: Vec<SdlcStepSpec>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub output_contract: BTreeMap<String, serde_json::Value>,
}

/// Capsule `workitem.json` (also synthesized from `workitem.md` if absent).
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct WorkitemSpec {
    #[serde(default, alias = "workitemId", deserialize_with = "deserialize_string_or_number")]
    pub id: String,
    #[serde(default)]
    pub title: String,
    #[serde(default, alias = "contentMd", alias = "body")]
    pub description: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub work_type: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub status: Option<String>,
}

impl WorkitemSpec {
    /// Parses a markdown document (`workitem.md`) into a structured `WorkitemSpec`.
    pub fn from_markdown(id: impl Into<String>, markdown: &str, work_type: Option<String>) -> Self {
        let trimmed = markdown.trim();
        let mut lines = trimmed.lines();
        let raw_first = lines.next().unwrap_or("").trim();
        let title = raw_first.trim_start_matches('#').trim().to_string();
        let rest: String = lines.collect::<Vec<_>>().join("\n").trim().to_string();
        Self {
            id: id.into(),
            title: if title.is_empty() {
                "Untitled Workitem".to_string()
            } else {
                title
            },
            description: if rest.is_empty() {
                trimmed.to_string()
            } else {
                rest
            },
            work_type,
            status: None,
        }
    }
}

/// Repository binding entry in `repos.json`.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct RepoSpec {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub repo_id: Option<i64>,
    pub name: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub url: Option<String>,
    #[serde(default, alias = "sourcePath", skip_serializing_if = "Option::is_none")]
    pub local_path: Option<String>,
    #[serde(default, rename = "ref", alias = "branch", alias = "defaultBranch", skip_serializing_if = "Option::is_none")]
    pub git_ref: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub path: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub mode: Option<String>,
    #[serde(default)]
    pub allow_commit: bool,
    #[serde(default)]
    pub allow_push: bool,
    #[serde(default = "default_true")]
    pub allow_network: bool,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub allowed_branch_patterns: Vec<String>,
}

/// Accepts either `{"repos": [...]}` (standard `TaskPackager` format) or a bare `[...]` JSON array.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(untagged)]
pub enum ReposDocument {
    Wrapped {
        #[serde(default)]
        repos: Vec<RepoSpec>,
    },
    List(Vec<RepoSpec>),
}

impl ReposDocument {
    pub fn into_repos(self) -> Vec<RepoSpec> {
        match self {
            Self::Wrapped { repos } => repos,
            Self::List(repos) => repos,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct DigitalTeammateSpec {
    #[serde(default)]
    pub agent_id: Option<i64>,
    #[serde(default)]
    pub role_code: Option<String>,
    #[serde(default)]
    pub role_name: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct HumanTeammateSpec {
    #[serde(default)]
    pub user_id: Option<i64>,
    #[serde(default)]
    pub name: Option<String>,
    #[serde(default)]
    pub relation: Option<String>,
    #[serde(default)]
    pub role: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct RosterSpec {
    #[serde(default)]
    pub digital_teammates: Vec<DigitalTeammateSpec>,
    #[serde(default)]
    pub human_teammates: Vec<HumanTeammateSpec>,
}

/// Output `handoff-proposal.json` produced at the end of SDLC execution.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct HandoffProposal {
    #[serde(alias = "to")]
    pub next_owner: String,
    #[serde(default = "default_handoff_to_type", alias = "targetType")]
    pub to_type: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub next_role: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none", alias = "reason")]
    pub summary: Option<String>,
}

impl HandoffProposal {
    pub fn human(summary: impl Into<String>) -> Self {
        Self {
            next_owner: "HUMAN".to_string(),
            to_type: "HUMAN".to_string(),
            next_role: None,
            summary: Some(summary.into()),
        }
    }

    pub fn agent(role_or_owner: impl Into<String>, summary: impl Into<String>) -> Self {
        let target = role_or_owner.into();
        Self {
            next_owner: target.clone(),
            to_type: "AGENT".to_string(),
            next_role: Some(target),
            summary: Some(summary.into()),
        }
    }

    pub fn to_ws_frame(&self, dispatch_id: i64, workitem_id: i64) -> WsFrame {
        WsFrame::TaskHandoff {
            dispatch_id,
            workitem_id,
            to: self.next_owner.clone(),
            to_type: self.to_type.clone(),
            next_role: self.next_role.clone(),
            reason: self.summary.clone(),
        }
    }
}

/// Local or remote dispatch specification (`assignment.json`).
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DispatchAssignment {
    pub dispatch_id: i64,
    #[serde(default)]
    pub executor_id: i64,
    #[serde(default = "default_tenant_id")]
    pub tenant_id: i64,
    pub workitem_id: i64,
    #[serde(default = "default_attempt")]
    pub attempt: i32,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub download_url: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub archive_path: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub capsule_dir: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub md5: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub sha256: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub size: Option<u64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub provider: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub debug_log: Option<DebugLogDirective>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub environment_variables: BTreeMap<String, String>,
}

/// Request body for `POST /api/daemon/dispatches/{dispatchId}/debug-log-upload`.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DebugLogUploadRequest {
    pub size_bytes: u64,
    pub sha256: String,
    pub truncated: bool,
    pub dispatch_status: String,
}

/// Response body from `POST /api/daemon/dispatches/{dispatchId}/debug-log-upload`.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DebugLogUploadResponse {
    #[serde(default)]
    pub object_key: Option<String>,
    #[serde(default)]
    pub upload_url: Option<String>,
    #[serde(default)]
    pub expires_at: Option<String>,
    #[serde(default)]
    pub already_uploaded: bool,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ArtifactFileReceipt {
    #[serde(default)]
    pub index: usize,
    #[serde(default)]
    pub path: String,
    #[serde(default)]
    pub status: String,
    #[serde(default)]
    pub size_bytes: u64,
    #[serde(default)]
    pub oss_ref: Option<String>,
    #[serde(default)]
    pub remote_ref: Option<String>,
    #[serde(default)]
    pub code: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct ArtifactUploadReceipt {
    #[serde(default)]
    pub remote_ref: Option<String>,
    #[serde(default)]
    pub files: Vec<ArtifactFileReceipt>,
}

/// Standard platform `Result<T>` envelope returned by `/api/cli/workitems/...` endpoints.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct CliApiResult<T> {
    #[serde(default)]
    pub success: Option<bool>,
    #[serde(default, deserialize_with = "deserialize_opt_string_or_number")]
    pub code: Option<String>,
    #[serde(default)]
    pub message: Option<String>,
    #[serde(default)]
    pub data: Option<T>,
}

impl<T> CliApiResult<T> {
    pub fn is_ok(&self) -> bool {
        if let Some(ok) = self.success {
            return ok;
        }
        matches!(self.code.as_deref(), None | Some("0") | Some("200") | Some("OK"))
    }
}

/// `ArtifactVO` item returned by CLI workitem requirement-documents upload and download index endpoints.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ArtifactVo {
    #[serde(default)]
    pub id: i64,
    #[serde(default)]
    pub workitem_id: Option<i64>,
    #[serde(default)]
    pub dispatch_id: Option<i64>,
    pub name: String,
    #[serde(default, rename = "type")]
    pub artifact_type: Option<String>,
    #[serde(default)]
    pub size: Option<u64>,
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn roundtrip_task_dispatch_matches_upstream_wire_json() {
        let raw = r#"{
            "type": "TASK_DISPATCH",
            "dispatchId": 300001,
            "executorId": 900001,
            "tenantId": 100001,
            "workitemId": 500001,
            "attempt": 1,
            "downloadUrl": "https://oss.example/presigned/pkg.zip",
            "md5": "3bb338675acb7bd6fb050e6415a3d3a6",
            "size": 20481,
            "debugLog": { "enabled": true, "maxBytes": 209715200 }
        }"#;
        let decoded: WsFrame = serde_json::from_str(raw).expect("valid TASK_DISPATCH json");
        let reencoded = serde_json::to_string(&decoded).expect("serialize");
        let reparsed: WsFrame = serde_json::from_str(&reencoded).expect("reparse");
        assert_eq!(decoded, reparsed);
    }

    #[test]
    fn roundtrips_all_executor_ws_control_frames() {
        let frames = vec![
            WsFrame::TaskAck { dispatch_id: 300001 },
            RuntimeEvent::step_started(1, "s1", "Scope").to_ws_progress(300001),
            WsFrame::TaskResult {
                dispatch_id: 300001,
                success: true,
                result_summary: "Completed".into(),
                error: String::new(),
                debug_log: Some(DebugLogReport {
                    status: "UPLOADED".into(),
                    channel: "DIRECT".into(),
                    size_bytes: 512,
                    sha256: "a".repeat(64),
                    truncated: false,
                    error: None,
                }),
                result_protocol_version: Some(2),
                result_id: Some("11111111-2222-4333-8444-555555555555".into()),
                expected_deliverables: Some(vec![ExpectedDeliverable {
                    path: "deliverables/summary.md".into(),
                    sha256: "b".repeat(64),
                    size_bytes: 128,
                }]),
            },
            WsFrame::TaskHandoff {
                dispatch_id: 300001,
                workitem_id: 500001,
                to: "reviewer".into(),
                to_type: "AGENT".into(),
                next_role: Some("reviewer".into()),
                reason: Some("Ready for review".into()),
            },
            WsFrame::heartbeat(900001, Some("0.1.0".into()), None, Some("2026-12-15T00:00:00Z".into()), vec![300001]),
            WsFrame::ArtifactUploaded {
                dispatch_id: 300001,
                workitem_id: 500001,
                name: "deliverables/summary.md".into(),
                artifact_type: "DELIVERABLE".into(),
                oss_ref: "oss://bucket/deliverables/summary.md".into(),
                size: 128,
                meta_json: Some("{}".into()),
            },
            WsFrame::TaskGuidance {
                executor_id: 900001,
                guidance_id: 77,
                dispatch_id: 300001,
                workitem_id: 500001,
                target_agent_id: Some(200001),
                content: "Please check edge cases".into(),
                mode: Some("SAFE_STEER".into()),
            },
            WsFrame::TaskGuidanceAck {
                guidance_id: 77,
                dispatch_id: 300001,
                status: "APPLIED".into(),
                error: None,
                reply_markdown: Some("Applied".into()),
            },
            WsFrame::TaskPause {
                dispatch_id: 300001,
                executor_id: 900001,
                cancel: Some(true),
            },
            WsFrame::TaskPaused {
                dispatch_id: 300001,
                checkpoint_seq: 1,
                checkpoint_sha256: None,
            },
            WsFrame::ExecutorRestart {
                executor_id: 900001,
                request_id: "req-restart-1".into(),
                update: false,
                restart_mode: Some("WHEN_IDLE".into()),
                target_runtime_version: None,
                issued_at: Some("2026-12-15T00:00:00Z".into()),
                launch: None,
            },
            WsFrame::ExecutorRestartResult {
                request_id: "req-restart-1".into(),
                status: "RESTARTING".into(),
                message: Some("restarting".into()),
            },
            WsFrame::ExecutorUpgrade {
                executor_id: 900001,
                request_id: "req-upg-1".into(),
                target_version: "0.2.0".into(),
                result_receipt_ack: Some(true),
                issued_at: Some("2026-12-15T00:00:00Z".into()),
            },
            WsFrame::ExecutorUpgradeResult {
                request_id: "req-upg-1".into(),
                status: "SUCCESS".into(),
                phase: Some("success".into()),
                version: Some("0.2.0".into()),
                current_version: Some("0.2.0".into()),
                terminal: Some(true),
                error: None,
            },
        ];

        for frame in frames {
            let text = serde_json::to_string(&frame).expect("serialize frame");
            let parsed: WsFrame = serde_json::from_str(&text).expect("deserialize frame");
            assert_eq!(frame, parsed);
        }

        let hb = WsFrame::heartbeat(900001, None, None, None, vec![]);
        let hb_json = serde_json::to_value(&hb).unwrap();
        let features = hb_json["protocolFeatures"].as_array().unwrap();
        assert!(features.iter().any(|v| v.as_str() == Some("DEBUG_LOG_V1")));
    }

    #[test]
    fn parses_capsule_models_and_repos_variants() {
        let manifest_json = r#"{
            "schemaVersion": "squadForge.taskPackage.v1",
            "packageId": "pkg_300001",
            "tenantId": "100001",
            "workitemId": 500001,
            "dispatchId": 300001,
            "attempt": 1,
            "createdAt": 1752131275121,
            "fileDigests": { "identity.json": "sha256:abcd" },
            "teammates": [{ "roleName": "Reviewer", "agentId": 200002, "dispatchId": 300000, "dir": "Reviewer" }]
        }"#;
        let manifest: CapsuleManifest = serde_json::from_str(manifest_json).unwrap();
        assert_eq!(manifest.tenant_id, "100001");
        assert_eq!(manifest.workitem_id, "500001");
        assert_eq!(manifest.teammates.len(), 1);

        let wrapped_repos: ReposDocument = serde_json::from_str(
            r#"{"repos":[{"repoId":1,"name":"core-service","url":"https://git.example/core.git","allowCommit":true}]}"#,
        )
        .unwrap();
        assert_eq!(wrapped_repos.into_repos().len(), 1);

        let array_repos: ReposDocument = serde_json::from_str(
            r#"[{"name":"core-service","localPath":"/repos/core-service"}]"#,
        )
        .unwrap();
        assert_eq!(array_repos.into_repos()[0].local_path.as_deref(), Some("/repos/core-service"));

        let proposal = HandoffProposal::agent("reviewer", "Done coding");
        let frame = proposal.to_ws_frame(300001, 500001);
        match frame {
            WsFrame::TaskHandoff { to, to_type, .. } => {
                assert_eq!(to, "reviewer");
                assert_eq!(to_type, "AGENT");
            }
            other => panic!("unexpected frame: {other:?}"),
        }
    }
}
