package phase6

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/clispec"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

var (
	creatableClientKinds = clispec.AcceptedKindTokens()
	memoryModes          = []string{"platform", "provider-local", "none", "PROJECT", "NONE"}
	reasoningEfforts     = clispec.AllowedReasoningEfforts
	contextWindows       = clispec.AllowedContextWindows
)

// registerOpsAndOnboardingMcpTools registers the remaining 48 MCP tools:
// - 10 Delivery Recovery, Runtime Trace & Diagnostics tools
// -  9 Scheduled Task & Run tools
// - 12 Executor & Launch Configuration tools
// - 17 Workspace Onboarding & Harness Initialization tools
func (e *Engine) registerOpsAndOnboardingMcpTools() {
	// =========================================================================
	// 1. Delivery Recovery, Runtime Trace & Diagnostics (10 tools)
	// =========================================================================

	e.addTool("autowonder.get_delivery_recovery", accessReadOnly, true, "WORKITEM",
		"Inspect delivery recovery status, active dispatch state, and latest recovery checkpoints for a workitem.",
		objSchema([]string{"workitemId"},
			pInt("workitemId", "Required. Target workitem id."),
		),
		e.toolGetDeliveryRecovery)

	e.addTool("autowonder.list_workitem_executions", accessAdmin, true, "WORKITEM",
		"List workitem execution dispatches within a creation time window using cursor pagination. Requires workspace ADMIN.",
		objSchema([]string{"createdFrom", "createdTo"},
			pStr("createdFrom", "Required. ISO-8601 UTC lower bound timestamp."),
			pStr("createdTo", "Required. ISO-8601 UTC upper bound timestamp."),
			pStr("cursor", "Optional. Pagination cursor (last dispatch id)."),
			pInt("size", "Optional. Page size (1..100; default 20)."),
		),
		e.toolListWorkitemExecutions)

	e.addTool("autowonder.control_delivery", accessReadWrite, true, "WORKITEM",
		"Cancel, retry, or resume an active or stalled workitem delivery.",
		objSchema([]string{"workitemId", "action"},
			pInt("workitemId", "Required. Target workitem id."),
			pEnum("action", []string{"cancel", "retry", "resume"}, "Required. Delivery control action."),
			pInt("dispatchId", "Optional. Target dispatch id."),
			pBool("force", "Optional. Force cancellation when executor is unresponsive."),
		),
		e.toolControlDelivery)

	e.addTool("autowonder.pause_dispatch", accessReadWrite, true, "WORKITEM",
		"Pause a running dispatch for a workitem.",
		objSchema([]string{"workitemId", "dispatchId"},
			pInt("workitemId", "Required. Target workitem id."),
			pInt("dispatchId", "Required. Running dispatch id."),
		),
		e.toolPauseDispatch)

	e.addTool("autowonder.get_dispatch_runtime_trace", accessReadOnly, true, "WORKITEM",
		"Read ordered runtime trace events recorded for a dispatch.",
		objSchema([]string{"dispatchId"},
			pInt("dispatchId", "Required. Target dispatch id."),
			pInt("afterSeq", "Optional. Return events with seq > afterSeq."),
		),
		e.toolGetDispatchRuntimeTrace)

	e.addTool("autowonder.get_dispatch_activities", accessReadOnly, true, "WORKITEM",
		"Summarize high-level step and tool activities for a dispatch.",
		objSchema([]string{"dispatchId"},
			pInt("dispatchId", "Required. Target dispatch id."),
		),
		e.toolGetDispatchActivities)

	e.addTool("autowonder.get_dispatch_diagnostics", accessReadOnly, true, "WORKITEM",
		"List diagnostic log artifacts and failure metadata captured for a dispatch.",
		objSchema([]string{"dispatchId"},
			pInt("dispatchId", "Required. Target dispatch id."),
		),
		e.toolGetDispatchDiagnostics)

	e.addTool("autowonder.read_dispatch_diagnostic", accessReadOnly, true, "WORKITEM",
		"Read a bounded byte slice from a diagnostic artifact attached to a dispatch.",
		objSchema([]string{"dispatchId", "artifactId"},
			pInt("dispatchId", "Required. Target dispatch id."),
			pInt("artifactId", "Required. Diagnostic artifact id."),
			pInt("offset", "Optional. Byte offset; defaults to 0."),
			pInt("limit", "Optional. Max bytes to read; defaults to 16384."),
		),
		e.toolReadDispatchDiagnostic)

	e.addTool("autowonder.get_dispatch_turn", accessReadOnly, true, "WORKITEM",
		"Inspect a specific runtime trace turn entry for a dispatch by traceId.",
		objSchema([]string{"dispatchId", "traceId"},
			pInt("dispatchId", "Required. Target dispatch id."),
			pStr("traceId", "Required. Runtime event id or seq."),
		),
		e.toolGetDispatchTurn)

	e.addTool("autowonder.get_dispatch_observation", accessReadOnly, true, "WORKITEM",
		"Inspect a specific runtime observation payload for a dispatch by observationId.",
		objSchema([]string{"dispatchId", "observationId"},
			pInt("dispatchId", "Required. Target dispatch id."),
			pStr("observationId", "Required. Observation event id or seq."),
		),
		e.toolGetDispatchObservation)

	// =========================================================================
	// 2. Scheduled Tasks & Runs (9 tools)
	// =========================================================================

	e.addTool("autowonder.create_scheduled_task", accessReadWrite, true, "SCHEDULED_TASK",
		"Create a 7x24 recurring CRON or one-shot ONCE scheduled task assigned to a squad and initial digital worker.",
		objSchema([]string{"name", "instructionMd", "squadId", "initialAgentId", "scheduleType", "timezone"},
			pStr("name", "Required. Scheduled task name."),
			pStr("instructionMd", "Required. Task instruction in Markdown."),
			pInt("squadId", "Required. Target squad id."),
			pInt("initialAgentId", "Required. Initial digital worker agent id."),
			pEnum("scheduleType", []string{"CRON", "ONCE"}, "Required. Schedule type."),
			pStr("cronExpression", "Optional. 5- or 6-field cron expression when scheduleType=CRON."),
			pStr("runAt", "Optional. ISO-8601 execution timestamp when scheduleType=ONCE."),
			pStr("timezone", "Required. IANA timezone identifier, e.g. Asia/Shanghai or UTC."),
			pEnum("sessionMode", []string{"ISOLATED", "PERSISTENT"}, "Optional. Session mode; defaults to ISOLATED."),
			pEnum("overlapPolicy", []string{"SKIP", "QUEUE"}, "Optional. Overlap policy; defaults to SKIP."),
			pEnum("misfirePolicy", []string{"FIRE_LATEST", "SKIP"}, "Optional. Misfire policy; defaults to FIRE_LATEST."),
			pEnum("initialStatus", []string{"ACTIVE", "PAUSED"}, "Optional. Initial task status; defaults to ACTIVE."),
		),
		e.toolCreateScheduledTask)

	e.addTool("autowonder.list_scheduled_tasks", accessReadOnly, true, "SCHEDULED_TASK",
		"List scheduled tasks in the workspace with optional status, squad, and keyword filters.",
		objSchema(nil,
			pEnum("status", []string{"ACTIVE", "PAUSED", "COMPLETED"}, "Optional. Filter by scheduled task status."),
			pInt("squadId", "Optional. Filter by squad id."),
			pStr("keyword", "Optional. Fuzzy search on scheduled task name."),
			pInt("size", "Optional. Page size; defaults to 20."),
			pInt("offset", "Optional. Offset; defaults to 0."),
		),
		e.toolListScheduledTasks)

	e.addTool("autowonder.get_scheduled_task", accessReadOnly, true, "SCHEDULED_TASK",
		"Read full details of one scheduled task, optionally including recent runs and requirement documents.",
		objSchema([]string{"id"},
			pInt("id", "Required. Scheduled task id."),
			pBool("includeRuns", "Optional. Include recent runs."),
			pBool("includeDocuments", "Optional. Include requirement documents."),
		),
		e.toolGetScheduledTask)

	e.addTool("autowonder.update_scheduled_task", accessReadWrite, true, "SCHEDULED_TASK",
		"Update configuration of an existing scheduled task using optimistic version locking.",
		objSchema([]string{"id", "version"},
			pInt("id", "Required. Scheduled task id."),
			pInt("version", "Required. Current scheduled task version."),
			pStr("name", "Optional. Updated task name."),
			pStr("instructionMd", "Optional. Updated Markdown instructions."),
			pEnum("scheduleType", []string{"CRON", "ONCE"}, "Optional. Updated schedule type."),
			pStr("cronExpression", "Optional. Updated cron expression."),
			pStr("runAt", "Optional. Updated runAt timestamp."),
			pStr("timezone", "Optional. Updated IANA timezone."),
			pEnum("sessionMode", []string{"ISOLATED", "PERSISTENT"}, "Optional. Updated session mode."),
			pEnum("overlapPolicy", []string{"SKIP", "QUEUE"}, "Optional. Updated overlap policy."),
			pEnum("misfirePolicy", []string{"FIRE_LATEST", "SKIP"}, "Optional. Updated misfire policy."),
			pInt("startDeadlineSeconds", "Optional. Start deadline seconds."),
			pInt("affinityTimeoutSeconds", "Optional. Affinity timeout seconds."),
			pInt("squadId", "Optional. Updated squad id."),
			pInt("initialAgentId", "Optional. Updated initial agent id."),
		),
		e.toolUpdateScheduledTask)

	e.addTool("autowonder.transition_scheduled_task", accessReadWrite, true, "SCHEDULED_TASK",
		"Enable, pause, trigger an immediate manual run, or cancel a running execution of a scheduled task.",
		objSchema([]string{"id", "action", "version"},
			pInt("id", "Required. Scheduled task id."),
			pEnum("action", []string{"enable", "pause", "run_now", "cancel_run"}, "Required. Transition action."),
			pInt("version", "Required. Current scheduled task version."),
			pInt("runId", "Optional. Target runId when action=cancel_run."),
			pStr("requestId", "Optional. Idempotency key for run_now."),
		),
		e.toolTransitionScheduledTask)

	e.addTool("autowonder.delete_scheduled_task", accessReadWrite, true, "SCHEDULED_TASK",
		"Soft-delete a scheduled task with optimistic version verification.",
		objSchema([]string{"id", "version"},
			pInt("id", "Required. Scheduled task id."),
			pInt("version", "Required. Current scheduled task version."),
		),
		e.toolDeleteScheduledTask)

	e.addTool("autowonder.get_scheduled_task_run", accessReadOnly, true, "SCHEDULED_TASK",
		"Read details of a single scheduled task run, optionally including runtime events, artifacts, comments, and derived workitems.",
		objSchema([]string{"runId"},
			pInt("runId", "Required. Scheduled task run id."),
			pBool("includeEvents", "Optional. Include runtime events."),
			pBool("includeArtifacts", "Optional. Include run artifacts."),
			pBool("includeComments", "Optional. Include run comments."),
			pBool("includeDerivedWorkitems", "Optional. Include derived workitems."),
		),
		e.toolGetScheduledTaskRun)

	e.addTool("autowonder.list_scheduled_task_runs", accessReadOnly, true, "SCHEDULED_TASK",
		"List execution runs belonging to a scheduled task.",
		objSchema([]string{"id"},
			pInt("id", "Required. Scheduled task id."),
			pInt("size", "Optional. Page size; defaults to 20."),
			pInt("offset", "Optional. Offset; defaults to 0."),
		),
		e.toolListScheduledTaskRuns)

	e.addTool("autowonder.add_scheduled_task_run_comment", accessReadWrite, true, "SCHEDULED_TASK",
		"Append a Markdown comment to a scheduled task run.",
		objSchema([]string{"runId", "contentMd"},
			pInt("runId", "Required. Scheduled task run id."),
			pStr("contentMd", "Required. Comment Markdown content."),
		),
		e.toolAddScheduledTaskRunComment)

	// =========================================================================
	// 3. Executors & Launch Configs (12 tools)
	// =========================================================================

	e.addTool("autowonder.list_executors", accessReadOnly, true, "EXECUTOR",
		"List executor nodes in the workspace with live online presence and optional agent/squad filters.",
		objSchema(nil,
			pInt("agentId", "Optional. Filter by bound digital worker agent id."),
			pInt("squadId", "Optional. Filter by squad id."),
		),
		e.toolListExecutors)

	e.addTool("autowonder.get_executor", accessReadOnly, true, "EXECUTOR",
		"Read details and live online status of one executor node.",
		objSchema([]string{"id"},
			pInt("id", "Required. Executor id."),
		),
		e.toolGetExecutor)

	e.addTool("autowonder.list_executor_client_kinds", accessReadOnly, true, "EXECUTOR",
		"List supported CLI provider client kinds for AutoWonder executors.",
		objSchema(nil),
		e.toolListExecutorClientKinds)

	e.addTool("autowonder.get_executor_launch_options", accessReadOnly, true, "EXECUTOR",
		"Read supported models, memory modes, reasoning efforts, and context windows for an executor clientKind.",
		objSchema([]string{"clientKind"},
			pEnum("clientKind", creatableClientKinds, "Required. Executor client kind."),
		),
		e.toolGetExecutorLaunchOptions)

	e.addTool("autowonder.create_executor", accessReadWrite, true, "EXECUTOR",
		"Register a new executor bound to a digital worker agent and issue its encrypted connection token.",
		objSchema([]string{"agentId", "name", "clientKind"},
			pInt("agentId", "Required. Bound digital worker agent id."),
			pStr("name", "Required. Executor display name."),
			pEnum("clientKind", creatableClientKinds, "Required. CLI provider client kind."),
			pInt("maxConcurrentDispatches", "Optional. Max concurrent dispatches (1..32; default 1)."),
			pEnum("memoryMode", memoryModes, "Optional. Memory mode; defaults to PROJECT."),
			pStr("model", "Optional. Preferred model identifier."),
			pEnum("reasoningEffort", reasoningEfforts, "Optional. Reasoning effort."),
			pEnum("contextWindow", contextWindows, "Optional. Context window mode."),
		),
		e.toolCreateExecutor)

	e.addTool("autowonder.get_executor_token", accessAdmin, true, "EXECUTOR",
		"Retrieve the plain connection token of an executor. Requires workspace ADMIN.",
		objSchema([]string{"id"},
			pInt("id", "Required. Executor id."),
		),
		e.toolGetExecutorToken)

	e.addTool("autowonder.delete_executor", accessReadWrite, true, "EXECUTOR",
		"Delete an executor registration.",
		objSchema([]string{"id"},
			pInt("id", "Required. Executor id."),
		),
		e.toolDeleteExecutor)

	e.addTool("autowonder.build_executor_launch_command", accessAdmin, true, "EXECUTOR",
		"Build the shell launch command for starting an executor daemon. Requires workspace ADMIN.",
		objSchema([]string{"id"},
			pInt("id", "Required. Executor id."),
			pEnum("os", []string{"posix", "windows"}, "Optional. Target OS; defaults to posix."),
			pBool("debug", "Optional. Enable verbose debug flag."),
			pEnum("shell", []string{"bash", "zsh", "powershell", "cmd"}, "Optional. Shell syntax."),
		),
		e.toolBuildExecutorLaunchCommand)

	e.addTool("autowonder.get_executor_launch_config", accessReadOnly, true, "EXECUTOR",
		"Read persisted launch configuration and configVersion of one executor.",
		objSchema([]string{"id"},
			pInt("id", "Required. Executor id."),
		),
		e.toolGetExecutorLaunchConfig)

	e.addTool("autowonder.update_executor_launch_config", accessReadWrite, true, "EXECUTOR",
		"Update persisted launch configuration of an executor with optimistic configVersion check.",
		objSchema([]string{"id", "version"},
			pInt("id", "Required. Executor id."),
			pInt("version", "Required. Current configVersion."),
			pStr("runtimeVersion", "Optional. Target runtime version."),
			pEnum("clientKind", creatableClientKinds, "Optional. Client kind."),
			pInt("maxConcurrentDispatches", "Optional. Max concurrent dispatches."),
			pEnum("memoryMode", memoryModes, "Optional. Memory mode."),
			pStr("model", "Optional. Model identifier."),
			pEnum("reasoningEffort", reasoningEfforts, "Optional. Reasoning effort."),
			pEnum("contextWindow", contextWindows, "Optional. Context window."),
			pObj("modelUpgradePolicy", "Optional. Model upgrade policy object."),
		),
		e.toolUpdateExecutorLaunchConfig)

	e.addTool("autowonder.get_executor_model_upgrade_policy", accessReadOnly, true, "EXECUTOR",
		"Read the persisted model-upgrade policy and configVersion of one executor.",
		objSchema([]string{"id"},
			pInt("id", "Required. Executor id."),
		),
		e.toolGetExecutorModelUpgradePolicy)

	e.addTool("autowonder.preview_executor_launch_command", accessAdmin, true, "EXECUTOR",
		"Preview the launch command for unsaved launch config values using placeholder <executor-token>. Requires workspace ADMIN.",
		objSchema([]string{"id", "config"},
			pInt("id", "Required. Executor id."),
			pObj("config", "Required. Unsaved launch config object including current version."),
			pEnum("os", []string{"posix", "windows"}, "Optional. Shell quoting target; defaults to posix."),
			pBool("debug", "Optional. Enable debug flag."),
			pEnum("shell", []string{"bash", "zsh", "powershell", "cmd"}, "Optional. Shell syntax."),
		),
		e.toolPreviewExecutorLaunchCommand)

	// =========================================================================
	// 4. Workspace Onboarding & Harness Initialization (17 tools)
	// =========================================================================

	e.addTool("autowonder.list_harness_templates", accessReadOnly, true, "WORKSPACE",
		"List available squad and workspace harness templates for initializing an AutoWonder workspace.",
		objSchema(nil),
		e.toolListHarnessTemplates)

	e.addTool("autowonder.get_harness_template", accessReadOnly, true, "WORKSPACE",
		"Read full manifest, digital workers, SDLC flows, required variables, and skills of a harness template.",
		objSchema([]string{"templateId"},
			pStr("templateId", "Required. Harness template key or id."),
			pStr("version", "Optional. Template version."),
			pStr("sha256", "Optional. Expected template content sha256."),
		),
		e.toolGetHarnessTemplate)

	e.addTool("autowonder.prepare_workspace_onboarding", accessReadWrite, true, "WORKSPACE",
		"Create or update a workspace onboarding draft with optimistic concurrency control.",
		objSchema([]string{"draft"},
			pInt("onboardingId", "Optional. Existing onboarding draft id."),
			pInt("expectedVersion", "Optional. Expected onboarding version when updating."),
			pStr("requestKey", "Optional. Idempotency request key."),
			pObj("draft", "Required. Onboarding draft configuration map."),
		),
		e.toolPrepareWorkspaceOnboarding)

	e.addTool("autowonder.get_workspace_onboarding", accessReadOnly, true, "WORKSPACE",
		"Read the current or specified workspace onboarding draft and step checklist.",
		objSchema(nil,
			pInt("onboardingId", "Optional. Onboarding draft id; defaults to latest in workspace."),
		),
		e.toolGetWorkspaceOnboarding)

	e.addTool("autowonder.preview_harness_initialization", accessReadWrite, true, "WORKSPACE",
		"Create a frozen preview snapshot for initializing a harness template on a workspace onboarding draft.",
		objSchema([]string{"onboardingId", "expectedVersion", "clientKind", "variableValues"},
			pInt("onboardingId", "Required. Onboarding draft id."),
			pInt("expectedVersion", "Required. Expected onboarding draft version."),
			pStr("templateId", "Optional. Harness template id."),
			pStr("version", "Optional. Template version."),
			pStr("sha256", "Optional. Template sha256."),
			pEnum("clientKind", creatableClientKinds, "Required. Default executor client kind."),
			pObj("variableValues", "Required. Environment variable key-value map."),
			pObj("modelOverrides", "Optional. Per-role model overrides."),
		),
		e.toolPreviewHarnessInitialization)

	e.addTool("autowonder.initialize_harness", accessReadWrite, true, "WORKSPACE",
		"Execute a frozen harness initialization snapshot, creating agents, executors, SDLC flows, and squad bindings.",
		objSchema([]string{"snapshotId", "snapshotHash"},
			pStr("snapshotId", "Required. Preview snapshot id."),
			pStr("snapshotHash", "Required. Snapshot SHA-256 hash."),
		),
		e.toolInitializeHarness)

	e.addTool("autowonder.get_harness_initialization", accessReadOnly, true, "WORKSPACE",
		"Inspect the execution status and created objects of a harness initialization run.",
		objSchema([]string{"runId"},
			pStr("runId", "Required. Harness run id."),
		),
		e.toolGetHarnessInitialization)

	e.addTool("autowonder.resume_harness_initialization", accessReadWrite, true, "WORKSPACE",
		"Resume a paused or partially failed harness initialization run.",
		objSchema([]string{"runId"},
			pStr("runId", "Required. Harness run id."),
		),
		e.toolResumeHarnessInitialization)

	e.addTool("autowonder.preview_workspace_configuration", accessReadWrite, true, "WORKSPACE",
		"Create a frozen preview snapshot of workspace configuration changes (variables, repos, skills).",
		objSchema([]string{"onboardingId", "expectedVersion", "changes"},
			pInt("onboardingId", "Required. Onboarding draft id."),
			pInt("expectedVersion", "Required. Expected onboarding version."),
			pObj("changes", "Required. Configuration changes map."),
		),
		e.toolPreviewWorkspaceConfiguration)

	e.addTool("autowonder.apply_workspace_configuration", accessReadWrite, true, "WORKSPACE",
		"Apply a frozen workspace configuration snapshot.",
		objSchema([]string{"snapshotId", "snapshotHash"},
			pStr("snapshotId", "Required. Configuration snapshot id."),
			pStr("snapshotHash", "Required. Snapshot SHA-256 hash."),
		),
		e.toolApplyWorkspaceConfiguration)

	e.addTool("autowonder.get_workspace_configuration", accessReadOnly, true, "WORKSPACE",
		"Inspect the status and step results of a workspace configuration run.",
		objSchema([]string{"runId"},
			pStr("runId", "Required. Configuration run id."),
		),
		e.toolGetWorkspaceConfiguration)

	e.addTool("autowonder.resume_workspace_configuration", accessReadWrite, true, "WORKSPACE",
		"Resume an interrupted workspace configuration run.",
		objSchema([]string{"runId"},
			pStr("runId", "Required. Configuration run id."),
		),
		e.toolResumeWorkspaceConfiguration)

	e.addTool("autowonder.preview_workspace_initialization", accessReadWrite, true, "WORKSPACE",
		"Create a combined frozen snapshot for end-to-end workspace initialization (harness template + configuration).",
		objSchema([]string{"onboardingId", "expectedVersion", "clientKind", "variableValues", "configurationChanges"},
			pInt("onboardingId", "Required. Onboarding draft id."),
			pInt("expectedVersion", "Required. Expected onboarding version."),
			pStr("templateId", "Optional. Harness template id."),
			pStr("version", "Optional. Template version."),
			pStr("sha256", "Optional. Template sha256."),
			pEnum("clientKind", creatableClientKinds, "Required. Default executor client kind."),
			pObj("variableValues", "Required. Environment variable values."),
			pObj("modelOverrides", "Optional. Per-role model overrides."),
			pObj("configurationChanges", "Required. Additional workspace configuration changes."),
		),
		e.toolPreviewWorkspaceInitialization)

	e.addTool("autowonder.initialize_workspace", accessReadWrite, true, "WORKSPACE",
		"Execute a combined frozen workspace initialization snapshot.",
		objSchema([]string{"snapshotId", "snapshotHash"},
			pStr("snapshotId", "Required. Workspace initialization snapshot id."),
			pStr("snapshotHash", "Required. Snapshot SHA-256 hash."),
		),
		e.toolInitializeWorkspace)

	e.addTool("autowonder.get_workspace_initialization", accessReadOnly, true, "WORKSPACE",
		"Inspect the execution status and created assets of a combined workspace initialization run.",
		objSchema([]string{"runId"},
			pStr("runId", "Required. Workspace initialization run id."),
		),
		e.toolGetWorkspaceInitialization)

	e.addTool("autowonder.resume_workspace_initialization", accessReadWrite, true, "WORKSPACE",
		"Resume an interrupted workspace initialization run.",
		objSchema([]string{"runId"},
			pStr("runId", "Required. Workspace initialization run id."),
		),
		e.toolResumeWorkspaceInitialization)

	e.addTool("autowonder.check_workspace_readiness", accessReadOnly, true, "WORKSPACE",
		"Perform a read-only readiness audit of an onboarding draft: variables, skills, repositories, and online executors.",
		objSchema([]string{"onboardingId"},
			pInt("onboardingId", "Required. Onboarding draft id."),
		),
		e.toolCheckWorkspaceReadiness)
}

// =============================================================================
// Section 1: Delivery Recovery, Runtime Trace & Diagnostics Handlers
// =============================================================================

func (e *Engine) verifyDispatchInWorkspace(ctx context.Context, wsID, dispatchID int64) (workitemID, agentID int64, status string, be *result.BizError) {
	var wi sql.NullInt64
	var ag sql.NullInt64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT workitem_id, agent_id, status FROM dispatch WHERE id = ? AND tenant_id = ? AND is_deleted = 0 LIMIT 1`,
		dispatchID, wsID,
	).Scan(&wi, &ag, &status)
	if err != nil {
		return 0, 0, "", result.FromErrorDef(result.ErrDispatchNotFound, http.StatusNotFound)
	}
	return wi.Int64, ag.Int64, status, nil
}

func (e *Engine) toolGetDeliveryRecovery(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	wiID, be := reqInt64(args, "workitemId")
	if be != nil {
		return nil, be
	}
	if be := e.verifyWorkitemExists(ctx, ec.WorkspaceID, wiID); be != nil {
		return nil, be
	}
	var dispID, agentID, execID int64
	var status, errMsg, created sql.NullString
	var attempt int
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, COALESCE(agent_id, 0), COALESCE(executor_id, 0), status, COALESCE(attempt, 1), error, gmt_create
		 FROM dispatch
		 WHERE tenant_id = ? AND workitem_id = ? AND is_deleted = 0
		 ORDER BY id DESC LIMIT 1`,
		ec.WorkspaceID, wiID,
	).Scan(&dispID, &agentID, &execID, &status, &attempt, &errMsg, &created)
	if err != nil {
		return map[string]any{
			"workitemId":     wiID,
			"hasDispatch":    false,
			"recoverable":    false,
			"allowedActions": []string{},
		}, nil
	}
	var cpCount int
	var latestSeq int64
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1), COALESCE(MAX(checkpoint_seq), 0)
		 FROM dispatch_recovery_checkpoint
		 WHERE tenant_id = ? AND dispatch_id = ?`,
		ec.WorkspaceID, dispID,
	).Scan(&cpCount, &latestSeq)

	st := status.String
	allowed := make([]string, 0, 3)
	switch st {
	case "PENDING", "PACKAGING", "DISPATCHED", "ACKED", "RUNNING":
		allowed = append(allowed, "cancel", "pause")
	case "PAUSED":
		allowed = append(allowed, "resume", "cancel")
	case "FAILED", "CANCELLED", "TIMEOUT":
		allowed = append(allowed, "retry", "resume")
	}
	return map[string]any{
		"workitemId":          wiID,
		"hasDispatch":         true,
		"dispatchId":          dispID,
		"agentId":             agentID,
		"executorId":          execID,
		"executorOnline":      isExecutorLiveOnline(ctx, e.d, execID),
		"status":              st,
		"attempt":             attempt,
		"error":               nullStrPtr(errMsg),
		"checkpointCount":     cpCount,
		"latestCheckpointSeq": latestSeq,
		"recoverable":         st == "FAILED" || st == "PAUSED" || cpCount > 0,
		"allowedActions":      allowed,
		"gmtCreate":           formatDBTime(created.String),
	}, nil
}

func (e *Engine) toolListWorkitemExecutions(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	fromStr, be := reqStr(args, "createdFrom")
	if be != nil {
		return nil, be
	}
	toStr, be := reqStr(args, "createdTo")
	if be != nil {
		return nil, be
	}
	fromT, ok1 := parseTimeAny(fromStr)
	toT, ok2 := parseTimeAny(toStr)
	if !ok1 || !ok2 || toT.Before(fromT) {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	size := optInt(args, "size", 20)
	if size <= 0 || size > 100 {
		size = 20
	}
	afterID := int64(0)
	if cur := strings.TrimSpace(argStr(args, "cursor")); cur != "" {
		if n, err := strconv.ParseInt(cur, 10, 64); err == nil && n > 0 {
			afterID = n
		}
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		fmt.Sprintf(`SELECT id, COALESCE(workitem_id, 0), COALESCE(agent_id, 0), COALESCE(executor_id, 0),
		                    status, COALESCE(attempt, 1), result_summary, error, gmt_create, gmt_modified
		             FROM dispatch
		             WHERE tenant_id = ? AND is_deleted = 0 AND gmt_create >= ? AND gmt_create <= ? AND id > ?
		             ORDER BY id ASC LIMIT %d`, size+1),
		ec.WorkspaceID,
		fromT.Format("2006-01-02 15:04:05.000"),
		toT.Format("2006-01-02 15:04:05.999"),
		afterID,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	defer rows.Close()
	items := make([]map[string]any, 0)
	var lastID int64
	for rows.Next() {
		var id, wiID, agID, exID int64
		var st string
		var att int
		var resSum, errStr, cr, mod sql.NullString
		if rows.Scan(&id, &wiID, &agID, &exID, &st, &att, &resSum, &errStr, &cr, &mod) == nil {
			items = append(items, map[string]any{
				"dispatchId":    id,
				"workitemId":    wiID,
				"agentId":       agID,
				"executorId":    exID,
				"status":        st,
				"attempt":       att,
				"resultSummary": nullStrPtr(resSum),
				"error":         nullStrPtr(errStr),
				"gmtCreate":     formatDBTime(cr.String),
				"gmtModified":   formatDBTime(mod.String),
			})
			lastID = id
		}
	}
	hasMore := false
	var nextCursor *string
	if len(items) > size {
		hasMore = true
		items = items[:size]
		lastID = items[len(items)-1]["dispatchId"].(int64)
		c := fmtInt64(lastID)
		nextCursor = &c
	}
	return map[string]any{
		"items":      items,
		"hasMore":    hasMore,
		"nextCursor": nextCursor,
	}, nil
}

func (e *Engine) toolControlDelivery(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	wiID, be := reqInt64(args, "workitemId")
	if be != nil {
		return nil, be
	}
	action, be := reqStr(args, "action")
	if be != nil {
		return nil, be
	}
	action = strings.ToLower(action)
	if be := e.verifyWorkitemExists(ctx, ec.WorkspaceID, wiID); be != nil {
		return nil, be
	}
	dispIDPtr, be := optInt64(args, "dispatchId")
	if be != nil {
		return nil, be
	}
	force, be := optBool(args, "force", false)
	if be != nil {
		return nil, be
	}

	var dispID, agentID, execID int64
	var curStatus string
	if dispIDPtr != nil && *dispIDPtr > 0 {
		dispID = *dispIDPtr
		err := e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COALESCE(agent_id, 0), COALESCE(executor_id, 0), status FROM dispatch WHERE id = ? AND tenant_id = ? AND workitem_id = ? AND is_deleted = 0`,
			dispID, ec.WorkspaceID, wiID,
		).Scan(&agentID, &execID, &curStatus)
		if err != nil {
			return nil, result.FromErrorDef(result.ErrDispatchNotFound, http.StatusNotFound)
		}
	} else {
		err := e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id, COALESCE(agent_id, 0), COALESCE(executor_id, 0), status
			 FROM dispatch WHERE tenant_id = ? AND workitem_id = ? AND is_deleted = 0
			 ORDER BY id DESC LIMIT 1`,
			ec.WorkspaceID, wiID,
		).Scan(&dispID, &agentID, &execID, &curStatus)
		if err != nil {
			return nil, result.FromErrorDef(result.ErrDispatchNotFound, http.StatusNotFound)
		}
	}

	nowStr := nowSQL()
	switch action {
	case "cancel":
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE dispatch SET status = 'CANCELLED', gmt_modified = ?, modifier_id = ?, version = version + 1 WHERE id = ?`,
			nowStr, ec.UserID, dispID,
		)
		if e.d.SendExecutorFrame != nil && execID > 0 {
			e.d.SendExecutorFrame(execID, map[string]any{"type": "task.cancel", "dispatchId": dispID, "force": force})
		}
		return map[string]any{"workitemId": wiID, "dispatchId": dispID, "action": "cancel", "status": "CANCELLED", "forced": force}, nil
	case "retry", "resume":
		if e.d.OnWorkitemAssigned != nil && agentID > 0 {
			newDispID, err := e.d.OnWorkitemAssigned(ctx, ec.WorkspaceID, wiID, agentID, nil, "WORKITEM")
			if err == nil && newDispID > 0 {
				return map[string]any{"workitemId": wiID, "dispatchId": newDispID, "previousDispatchId": dispID, "action": action, "status": "DISPATCHED"}, nil
			}
		}
		idemKey := fmt.Sprintf("mcp-%s-%d-%s", action, dispID, randomHexToken(6))
		res, err := e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO dispatch (tenant_id, source_type, workitem_id, agent_id, status, attempt, idempotency_key, resume_from_dispatch_id, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted, version)
			 VALUES (?, 'WORKITEM', ?, ?, 'PENDING', 1, ?, ?, ?, ?, ?, ?, 0, 0)`,
			ec.WorkspaceID, wiID, agentID, idemKey, dispID, nowStr, nowStr, ec.UserID, ec.UserID,
		)
		if err != nil {
			return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
		}
		newID, _ := res.LastInsertId()
		return map[string]any{"workitemId": wiID, "dispatchId": newID, "previousDispatchId": dispID, "action": action, "status": "PENDING"}, nil
	default:
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
}

func (e *Engine) toolPauseDispatch(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	wiID, be := reqInt64(args, "workitemId")
	if be != nil {
		return nil, be
	}
	dispID, be := reqInt64(args, "dispatchId")
	if be != nil {
		return nil, be
	}
	dbWi, _, _, be := e.verifyDispatchInWorkspace(ctx, ec.WorkspaceID, dispID)
	if be != nil || dbWi != wiID {
		return nil, result.FromErrorDef(result.ErrDispatchNotFound, http.StatusNotFound)
	}
	nowStr := nowSQL()
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE dispatch SET status = 'PAUSED', gmt_modified = ?, modifier_id = ?, version = version + 1 WHERE id = ? AND tenant_id = ?`,
		nowStr, ec.UserID, dispID, ec.WorkspaceID,
	)
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workitem SET delivery_paused = 1, gmt_modified = ?, modifier_id = ? WHERE id = ? AND tenant_id = ?`,
		nowStr, ec.UserID, wiID, ec.WorkspaceID,
	)
	return map[string]any{"workitemId": wiID, "dispatchId": dispID, "status": "PAUSED"}, nil
}

func (e *Engine) toolGetDispatchRuntimeTrace(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	dispID, be := reqInt64(args, "dispatchId")
	if be != nil {
		return nil, be
	}
	_, _, status, be := e.verifyDispatchInWorkspace(ctx, ec.WorkspaceID, dispID)
	if be != nil {
		return nil, be
	}
	afterSeq := int64(optInt(args, "afterSeq", 0))
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, COALESCE(event_id, ''), seq, event_type, step_id, step_name, message, error, detail_json, event_time
		 FROM dispatch_runtime_event
		 WHERE tenant_id = ? AND dispatch_id = ? AND seq > ?
		 ORDER BY seq ASC LIMIT 500`,
		ec.WorkspaceID, dispID, afterSeq,
	)
	events := make([]map[string]any, 0)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var id, seq int64
			var evID, evType string
			var stepID, stepName, msg, errStr, det, evTime sql.NullString
			if rows.Scan(&id, &evID, &seq, &evType, &stepID, &stepName, &msg, &errStr, &det, &evTime) == nil {
				events = append(events, map[string]any{
					"id":         id,
					"eventId":    evID,
					"seq":        seq,
					"eventType":  evType,
					"stepId":     nullStrPtr(stepID),
					"stepName":   nullStrPtr(stepName),
					"message":    nullStrPtr(msg),
					"error":      nullStrPtr(errStr),
					"detailJson": nullStrPtr(det),
					"eventTime":  formatDBTime(evTime.String),
				})
			}
		}
	}
	return map[string]any{
		"dispatchId": dispID,
		"status":     status,
		"events":     events,
	}, nil
}

func (e *Engine) toolGetDispatchActivities(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	traceRes, be := e.toolGetDispatchRuntimeTrace(ctx, ec, args)
	if be != nil {
		return nil, be
	}
	m := traceRes.(map[string]any)
	return map[string]any{
		"dispatchId": m["dispatchId"],
		"status":     m["status"],
		"activities": m["events"],
	}, nil
}

func (e *Engine) toolGetDispatchDiagnostics(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	dispID, be := reqInt64(args, "dispatchId")
	if be != nil {
		return nil, be
	}
	wiID, _, status, be := e.verifyDispatchInWorkspace(ctx, ec.WorkspaceID, dispID)
	if be != nil {
		return nil, be
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, name, type, COALESCE(size, 0), gmt_create
		 FROM artifact
		 WHERE tenant_id = ? AND dispatch_id = ?
		 ORDER BY id ASC`,
		ec.WorkspaceID, dispID,
	)
	artifacts := make([]map[string]any, 0)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var id, sz int64
			var name, typ string
			var cr sql.NullString
			if rows.Scan(&id, &name, &typ, &sz, &cr) == nil {
				artifacts = append(artifacts, map[string]any{
					"artifactId": id,
					"name":       name,
					"type":       typ,
					"size":       sz,
					"gmtCreate":  formatDBTime(cr.String),
				})
			}
		}
	}
	return map[string]any{
		"dispatchId": dispID,
		"workitemId": wiID,
		"status":     status,
		"artifacts":  artifacts,
	}, nil
}

func (e *Engine) toolReadDispatchDiagnostic(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	dispID, be := reqInt64(args, "dispatchId")
	if be != nil {
		return nil, be
	}
	artID, be := reqInt64(args, "artifactId")
	if be != nil {
		return nil, be
	}
	if _, _, _, be := e.verifyDispatchInWorkspace(ctx, ec.WorkspaceID, dispID); be != nil {
		return nil, be
	}
	var name, ossRef string
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT name, oss_ref FROM artifact WHERE id = ? AND tenant_id = ? AND dispatch_id = ? LIMIT 1`,
		artID, ec.WorkspaceID, dispID,
	).Scan(&name, &ossRef)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrArtifactNotFound, http.StatusNotFound)
	}
	var data []byte
	if e.d.Storage != nil && ossRef != "" {
		if b, gErr := e.d.Storage.Get(ossRef); gErr == nil {
			data = b
		}
	}
	offset := optInt(args, "offset", 0)
	if offset < 0 {
		offset = 0
	}
	limit := optInt(args, "limit", 16384)
	if limit <= 0 || limit > 65536 {
		limit = 16384
	}
	if offset > len(data) {
		offset = len(data)
	}
	end := offset + limit
	hasMore := false
	if end < len(data) {
		hasMore = true
	} else {
		end = len(data)
	}
	return map[string]any{
		"dispatchId": dispID,
		"artifactId": artID,
		"name":       name,
		"offset":     offset,
		"nextOffset": end,
		"totalBytes": len(data),
		"hasMore":    hasMore,
		"content":    string(data[offset:end]),
	}, nil
}

func (e *Engine) lookupDispatchEvent(ctx context.Context, wsID, dispID int64, ref string) (map[string]any, *result.BizError) {
	if _, _, _, be := e.verifyDispatchInWorkspace(ctx, wsID, dispID); be != nil {
		return nil, be
	}
	var id, seq int64
	var evID, evType string
	var stepID, stepName, msg, errStr, det, evTime sql.NullString
	var err error
	if n, pErr := strconv.ParseInt(ref, 10, 64); pErr == nil {
		err = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id, COALESCE(event_id, ''), seq, event_type, step_id, step_name, message, error, detail_json, event_time
			 FROM dispatch_runtime_event
			 WHERE tenant_id = ? AND dispatch_id = ? AND (seq = ? OR id = ?)
			 LIMIT 1`,
			wsID, dispID, n, n,
		).Scan(&id, &evID, &seq, &evType, &stepID, &stepName, &msg, &errStr, &det, &evTime)
	} else {
		err = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id, COALESCE(event_id, ''), seq, event_type, step_id, step_name, message, error, detail_json, event_time
			 FROM dispatch_runtime_event
			 WHERE tenant_id = ? AND dispatch_id = ? AND event_id = ?
			 LIMIT 1`,
			wsID, dispID, ref,
		).Scan(&id, &evID, &seq, &evType, &stepID, &stepName, &msg, &errStr, &det, &evTime)
	}
	if err != nil {
		return nil, result.FromErrorDef(result.ErrNotFound, http.StatusNotFound)
	}
	return map[string]any{
		"dispatchId": dispID,
		"id":         id,
		"eventId":    evID,
		"seq":        seq,
		"eventType":  evType,
		"stepId":     nullStrPtr(stepID),
		"stepName":   nullStrPtr(stepName),
		"message":    nullStrPtr(msg),
		"error":      nullStrPtr(errStr),
		"detailJson": nullStrPtr(det),
		"eventTime":  formatDBTime(evTime.String),
	}, nil
}

func (e *Engine) toolGetDispatchTurn(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	dispID, be := reqInt64(args, "dispatchId")
	if be != nil {
		return nil, be
	}
	traceID, be := reqStr(args, "traceId")
	if be != nil {
		return nil, be
	}
	return e.lookupDispatchEvent(ctx, ec.WorkspaceID, dispID, traceID)
}

func (e *Engine) toolGetDispatchObservation(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	dispID, be := reqInt64(args, "dispatchId")
	if be != nil {
		return nil, be
	}
	obsID, be := reqStr(args, "observationId")
	if be != nil {
		return nil, be
	}
	return e.lookupDispatchEvent(ctx, ec.WorkspaceID, dispID, obsID)
}

// =============================================================================
// Section 2: Scheduled Tasks & Runs Handlers
// =============================================================================

func (e *Engine) loadScheduledTaskMap(ctx context.Context, wsID, id int64) (map[string]any, *result.BizError) {
	var name, instr, schedType, tz, sessMode, overlap, misfire, status string
	var squadID, initAgentID, creatorID int64
	var startDl, affTimeout, ver int
	var runAt, cronExpr, nextFire, lastFire, cr, mod sql.NullString
	var modID sql.NullInt64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT name, COALESCE(instruction_md, ''), squad_id, initial_agent_id, schedule_type,
		        run_at, cron_expression, timezone, session_mode, overlap_policy, misfire_policy,
		        COALESCE(start_deadline_seconds, 300), COALESCE(affinity_timeout_seconds, 60),
		        status, next_fire_at, last_fire_at, gmt_create, gmt_modified, COALESCE(creator_id, 0), modifier_id, COALESCE(version, 0)
		 FROM scheduled_task
		 WHERE id = ? AND workspace_id = ? AND is_deleted = 0
		 LIMIT 1`,
		id, wsID,
	).Scan(
		&name, &instr, &squadID, &initAgentID, &schedType,
		&runAt, &cronExpr, &tz, &sessMode, &overlap, &misfire,
		&startDl, &affTimeout, &status, &nextFire, &lastFire, &cr, &mod, &creatorID, &modID, &ver,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrScheduledTaskNotFound, http.StatusNotFound)
	}
	return map[string]any{
		"id":                     id,
		"workspaceId":            wsID,
		"name":                   name,
		"instructionMd":          instr,
		"squadId":                squadID,
		"initialAgentId":         initAgentID,
		"scheduleType":           schedType,
		"runAt":                  formatNullTimePtr(runAt),
		"cronExpression":         nullStrPtr(cronExpr),
		"timezone":               tz,
		"sessionMode":            sessMode,
		"overlapPolicy":          overlap,
		"misfirePolicy":          misfire,
		"startDeadlineSeconds":   startDl,
		"affinityTimeoutSeconds": affTimeout,
		"status":                 status,
		"nextFireAt":             formatNullTimePtr(nextFire),
		"lastFireAt":             formatNullTimePtr(lastFire),
		"gmtCreate":              formatDBTime(cr.String),
		"gmtModified":            formatDBTime(mod.String),
		"creatorId":              creatorID,
		"modifierId":             nullInt64Ptr(modID),
		"version":                ver,
	}, nil
}

func (e *Engine) toolCreateScheduledTask(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	name, be := reqStr(args, "name")
	if be != nil {
		return nil, be
	}
	instr, be := reqStr(args, "instructionMd")
	if be != nil {
		return nil, be
	}
	squadID, be := reqInt64(args, "squadId")
	if be != nil {
		return nil, be
	}
	agentID, be := reqInt64(args, "initialAgentId")
	if be != nil {
		return nil, be
	}
	schedType, be := reqStr(args, "scheduleType")
	if be != nil {
		return nil, be
	}
	schedType = strings.ToUpper(schedType)
	tz, be := reqStr(args, "timezone")
	if be != nil {
		return nil, be
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return nil, result.FromErrorDef(result.ErrScheduledTaskValidationFailed, http.StatusBadRequest)
	}
	cronExpr := strings.TrimSpace(argStr(args, "cronExpression"))
	runAtRaw := strings.TrimSpace(argStr(args, "runAt"))
	var cronVal, runAtVal, nextFireVal any
	if schedType == "CRON" {
		if len(strings.Fields(cronExpr)) < 5 {
			return nil, result.FromErrorDef(result.ErrScheduledTaskCronInvalid, http.StatusBadRequest)
		}
		cronVal = cronExpr
		nextFireVal = time.Now().UTC().Add(1 * time.Hour).Format("2006-01-02 15:04:05.000")
	} else if schedType == "ONCE" {
		t, ok := parseTimeAny(runAtRaw)
		if !ok {
			return nil, result.FromErrorDef(result.ErrScheduledTaskValidationFailed, http.StatusBadRequest)
		}
		s := t.Format("2006-01-02 15:04:05.000")
		runAtVal = s
		nextFireVal = s
	} else {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}

	sessMode := strings.ToUpper(strings.TrimSpace(argStr(args, "sessionMode")))
	if sessMode == "" {
		sessMode = "ISOLATED"
	}
	overlap := strings.ToUpper(strings.TrimSpace(argStr(args, "overlapPolicy")))
	if overlap == "" {
		overlap = "SKIP"
	}
	misfire := strings.ToUpper(strings.TrimSpace(argStr(args, "misfirePolicy")))
	if misfire == "" {
		misfire = "FIRE_LATEST"
	}
	initStatus := strings.ToUpper(strings.TrimSpace(argStr(args, "initialStatus")))
	if initStatus == "" {
		initStatus = "ACTIVE"
	}
	if initStatus == "PAUSED" {
		nextFireVal = nil
	}

	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO scheduled_task (
			workspace_id, name, instruction_md, squad_id, initial_agent_id,
			schedule_type, run_at, cron_expression, timezone, session_mode,
			overlap_policy, misfire_policy, start_deadline_seconds, affinity_timeout_seconds,
			status, next_fire_at, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted, version
		 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 300, 60, ?, ?, ?, ?, ?, ?, 0, 0)`,
		ec.WorkspaceID, name, instr, squadID, agentID,
		schedType, runAtVal, cronVal, tz, sessMode,
		overlap, misfire, initStatus, nextFireVal, nowStr, nowStr, ec.UserID, ec.UserID,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	id, _ := res.LastInsertId()
	return e.loadScheduledTaskMap(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolListScheduledTasks(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	q := `SELECT id FROM scheduled_task WHERE workspace_id = ? AND is_deleted = 0`
	qArgs := []any{ec.WorkspaceID}
	if st := strings.TrimSpace(argStr(args, "status")); st != "" {
		q += ` AND status = ?`
		qArgs = append(qArgs, strings.ToUpper(st))
	}
	if sqPtr, _ := optInt64(args, "squadId"); sqPtr != nil && *sqPtr > 0 {
		q += ` AND squad_id = ?`
		qArgs = append(qArgs, *sqPtr)
	}
	if kw := strings.TrimSpace(argStr(args, "keyword")); kw != "" {
		q += ` AND name LIKE ?`
		qArgs = append(qArgs, "%"+kw+"%")
	}
	size := optInt(args, "size", 20)
	if size <= 0 || size > 100 {
		size = 20
	}
	offset := optInt(args, "offset", 0)
	if offset < 0 {
		offset = 0
	}
	q += fmt.Sprintf(` ORDER BY id DESC LIMIT %d OFFSET %d`, size, offset)
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, qArgs...)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	list := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		if m, be := e.loadScheduledTaskMap(ctx, ec.WorkspaceID, id); be == nil {
			list = append(list, m)
		}
	}
	return map[string]any{
		"list":   list,
		"size":   size,
		"offset": offset,
	}, nil
}

func (e *Engine) toolGetScheduledTask(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	m, be := e.loadScheduledTaskMap(ctx, ec.WorkspaceID, id)
	if be != nil {
		return nil, be
	}
	incRuns, _ := optBool(args, "includeRuns", false)
	if incRuns {
		runsRes, rErr := e.toolListScheduledTaskRuns(ctx, ec, map[string]any{"id": id, "size": 10})
		if rErr == nil {
			m["runs"] = runsRes.(map[string]any)["list"]
		}
	}
	incDocs, _ := optBool(args, "includeDocuments", false)
	if incDocs {
		rows, err := e.d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT id, name, COALESCE(size, 0), gmt_create
			 FROM artifact
			 WHERE tenant_id = ? AND source_type = 'SCHEDULED_TASK' AND workitem_id = ?
			 ORDER BY id ASC`,
			ec.WorkspaceID, id,
		)
		docs := make([]map[string]any, 0)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var did, sz int64
				var dname string
				var cr sql.NullString
				if rows.Scan(&did, &dname, &sz, &cr) == nil {
					docs = append(docs, map[string]any{"id": did, "name": dname, "size": sz, "gmtCreate": formatDBTime(cr.String)})
				}
			}
		}
		m["documents"] = docs
	}
	return m, nil
}

func (e *Engine) toolUpdateScheduledTask(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	ver, be := reqInt64(args, "version")
	if be != nil {
		return nil, be
	}
	cur, be := e.loadScheduledTaskMap(ctx, ec.WorkspaceID, id)
	if be != nil {
		return nil, be
	}
	if int64(cur["version"].(int)) != ver {
		return nil, result.FromErrorDef(result.ErrScheduledTaskVersionConflict, http.StatusConflict)
	}
	name := cur["name"].(string)
	if v := strings.TrimSpace(argStr(args, "name")); v != "" {
		name = v
	}
	instr := cur["instructionMd"].(string)
	if v := strings.TrimSpace(argStr(args, "instructionMd")); v != "" {
		instr = v
	}
	tz := cur["timezone"].(string)
	if v := strings.TrimSpace(argStr(args, "timezone")); v != "" {
		if _, err := time.LoadLocation(v); err != nil {
			return nil, result.FromErrorDef(result.ErrScheduledTaskValidationFailed, http.StatusBadRequest)
		}
		tz = v
	}
	squadID := cur["squadId"].(int64)
	if ptr, _ := optInt64(args, "squadId"); ptr != nil && *ptr > 0 {
		squadID = *ptr
	}
	agentID := cur["initialAgentId"].(int64)
	if ptr, _ := optInt64(args, "initialAgentId"); ptr != nil && *ptr > 0 {
		agentID = *ptr
	}
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE scheduled_task
		 SET name = ?, instruction_md = ?, timezone = ?, squad_id = ?, initial_agent_id = ?,
		     gmt_modified = ?, modifier_id = ?, version = version + 1
		 WHERE id = ? AND workspace_id = ? AND version = ? AND is_deleted = 0`,
		name, instr, tz, squadID, agentID, nowSQL(), ec.UserID, id, ec.WorkspaceID, ver,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		return nil, result.FromErrorDef(result.ErrScheduledTaskVersionConflict, http.StatusConflict)
	}
	return e.loadScheduledTaskMap(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolTransitionScheduledTask(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	action, be := reqStr(args, "action")
	if be != nil {
		return nil, be
	}
	ver, be := reqInt64(args, "version")
	if be != nil {
		return nil, be
	}
	cur, be := e.loadScheduledTaskMap(ctx, ec.WorkspaceID, id)
	if be != nil {
		return nil, be
	}
	if int64(cur["version"].(int)) != ver {
		return nil, result.FromErrorDef(result.ErrScheduledTaskVersionConflict, http.StatusConflict)
	}
	nowStr := nowSQL()
	switch strings.ToLower(action) {
	case "enable":
		nextFire := time.Now().UTC().Add(1 * time.Hour).Format("2006-01-02 15:04:05.000")
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE scheduled_task SET status = 'ACTIVE', next_fire_at = ?, gmt_modified = ?, modifier_id = ?, version = version + 1
			 WHERE id = ? AND workspace_id = ?`,
			nextFire, nowStr, ec.UserID, id, ec.WorkspaceID,
		)
		return e.loadScheduledTaskMap(ctx, ec.WorkspaceID, id)
	case "pause":
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE scheduled_task SET status = 'PAUSED', next_fire_at = NULL, gmt_modified = ?, modifier_id = ?, version = version + 1
			 WHERE id = ? AND workspace_id = ?`,
			nowStr, ec.UserID, id, ec.WorkspaceID,
		)
		return e.loadScheduledTaskMap(ctx, ec.WorkspaceID, id)
	case "run_now":
		trigKey := strings.TrimSpace(argStr(args, "requestId"))
		if trigKey == "" {
			trigKey = "manual-" + randomHexToken(8)
		}
		squadID := cur["squadId"].(int64)
		agentID := cur["initialAgentId"].(int64)
		sessMode := cur["sessionMode"].(string)
		res, err := e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO scheduled_task_run (
				workspace_id, scheduled_task_id, trigger_key, trigger_type, scheduled_at, started_at,
				status, squad_id, initial_agent_id, current_agent_id, session_mode, owner_id,
				gmt_create, gmt_modified, creator_id, modifier_id, version
			 ) VALUES (?, ?, ?, 'MANUAL', ?, ?, 'RUNNING', ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
			ec.WorkspaceID, id, trigKey, nowStr, nowStr, squadID, agentID, agentID, sessMode, ec.UserID, nowStr, nowStr, ec.UserID, ec.UserID,
		)
		if err != nil {
			return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
		}
		runID, _ := res.LastInsertId()
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE scheduled_task SET last_fire_at = ?, gmt_modified = ?, version = version + 1 WHERE id = ?`,
			nowStr, nowStr, id,
		)
		return e.toolGetScheduledTaskRun(ctx, ec, map[string]any{"runId": runID})
	case "cancel_run":
		runID, be := reqInt64(args, "runId")
		if be != nil {
			return nil, be
		}
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE scheduled_task_run SET status = 'CANCELLED', finished_at = ?, gmt_modified = ?, version = version + 1
			 WHERE id = ? AND workspace_id = ? AND scheduled_task_id = ?`,
			nowStr, nowStr, runID, ec.WorkspaceID, id,
		)
		return e.toolGetScheduledTaskRun(ctx, ec, map[string]any{"runId": runID})
	default:
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
}

func (e *Engine) toolDeleteScheduledTask(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	ver, be := reqInt64(args, "version")
	if be != nil {
		return nil, be
	}
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE scheduled_task SET is_deleted = 1, gmt_modified = ?, modifier_id = ?, version = version + 1
		 WHERE id = ? AND workspace_id = ? AND version = ? AND is_deleted = 0`,
		nowSQL(), ec.UserID, id, ec.WorkspaceID, ver,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		return nil, result.FromErrorDef(result.ErrScheduledTaskVersionConflict, http.StatusConflict)
	}
	return map[string]any{"id": id, "deleted": true}, nil
}

func (e *Engine) toolGetScheduledTaskRun(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	runID, be := reqInt64(args, "runId")
	if be != nil {
		return nil, be
	}
	var taskID, squadID, initAgentID int64
	var trigType, status, sessMode string
	var schedAt, startAt, finAt, resSum, errStr, cr, mod sql.NullString
	var curAgentID sql.NullInt64
	var ver int
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT scheduled_task_id, trigger_type, scheduled_at, started_at, finished_at,
		        status, squad_id, initial_agent_id, current_agent_id, session_mode,
		        result_summary, error, COALESCE(version, 0), gmt_create, gmt_modified
		 FROM scheduled_task_run
		 WHERE id = ? AND workspace_id = ?
		 LIMIT 1`,
		runID, ec.WorkspaceID,
	).Scan(
		&taskID, &trigType, &schedAt, &startAt, &finAt,
		&status, &squadID, &initAgentID, &curAgentID, &sessMode,
		&resSum, &errStr, &ver, &cr, &mod,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrNotFound, http.StatusNotFound)
	}
	out := map[string]any{
		"id":              runID,
		"scheduledTaskId": taskID,
		"triggerType":     trigType,
		"scheduledAt":     formatDBTime(schedAt.String),
		"startedAt":       formatNullTimePtr(startAt),
		"finishedAt":      formatNullTimePtr(finAt),
		"status":          status,
		"squadId":         squadID,
		"initialAgentId":  initAgentID,
		"currentAgentId":  nullInt64Ptr(curAgentID),
		"sessionMode":     sessMode,
		"resultSummary":   nullStrPtr(resSum),
		"error":           nullStrPtr(errStr),
		"version":         ver,
		"gmtCreate":       formatDBTime(cr.String),
		"gmtModified":     formatDBTime(mod.String),
	}
	if incComments, _ := optBool(args, "includeComments", false); incComments {
		rows, qErr := e.d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT id, author_type, author_ref, COALESCE(content_md, ''), gmt_create
			 FROM workitem_comment
			 WHERE tenant_id = ? AND source_type = 'SCHEDULED_TASK_RUN' AND workitem_id = ?
			 ORDER BY id ASC`,
			ec.WorkspaceID, runID,
		)
		comments := make([]map[string]any, 0)
		if qErr == nil {
			defer rows.Close()
			for rows.Next() {
				var cid, aref int64
				var atyp, cmd string
				var ccr sql.NullString
				if rows.Scan(&cid, &atyp, &aref, &cmd, &ccr) == nil {
					comments = append(comments, map[string]any{
						"id":         cid,
						"authorType": atyp,
						"authorRef":  aref,
						"contentMd":  cmd,
						"gmtCreate":  formatDBTime(ccr.String),
					})
				}
			}
		}
		out["comments"] = comments
	}
	return out, nil
}

func (e *Engine) toolListScheduledTaskRuns(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	taskID, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	size := optInt(args, "size", 20)
	if size <= 0 || size > 100 {
		size = 20
	}
	offset := optInt(args, "offset", 0)
	if offset < 0 {
		offset = 0
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		fmt.Sprintf(`SELECT id FROM scheduled_task_run
		             WHERE workspace_id = ? AND scheduled_task_id = ?
		             ORDER BY id DESC LIMIT %d OFFSET %d`, size, offset),
		ec.WorkspaceID, taskID,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	var runIDs []int64
	for rows.Next() {
		var rid int64
		if rows.Scan(&rid) == nil {
			runIDs = append(runIDs, rid)
		}
	}
	rows.Close()
	list := make([]any, 0, len(runIDs))
	for _, rid := range runIDs {
		if rMap, rErr := e.toolGetScheduledTaskRun(ctx, ec, map[string]any{"runId": rid}); rErr == nil {
			list = append(list, rMap)
		}
	}
	return map[string]any{
		"list":   list,
		"size":   size,
		"offset": offset,
	}, nil
}

func (e *Engine) toolAddScheduledTaskRunComment(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	runID, be := reqInt64(args, "runId")
	if be != nil {
		return nil, be
	}
	contentMd, be := reqStr(args, "contentMd")
	if be != nil {
		return nil, be
	}
	if _, be := e.toolGetScheduledTaskRun(ctx, ec, map[string]any{"runId": runID}); be != nil {
		return nil, be
	}
	authorType := "HUMAN"
	authorRef := ec.UserID
	if ec.CredentialType == credDispatch && ec.DispatchAgent > 0 {
		authorType = "AGENT"
		authorRef = ec.DispatchAgent
	}
	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO workitem_comment (tenant_id, source_type, workitem_id, author_type, author_ref, content_md, gmt_create)
		 VALUES (?, 'SCHEDULED_TASK_RUN', ?, ?, ?, ?, ?)`,
		ec.WorkspaceID, runID, authorType, authorRef, contentMd, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	cid, _ := res.LastInsertId()
	return map[string]any{
		"id":         cid,
		"runId":      runID,
		"authorType": authorType,
		"authorRef":  authorRef,
		"contentMd":  contentMd,
		"gmtCreate":  formatDBTime(nowStr),
	}, nil
}

// =============================================================================
// Section 3: Executors & Launch Configuration Handlers
// =============================================================================

func defaultModelForClientKind(kind string) string {
	if sp, ok := clispec.LookupByKind(kind); ok && sp.DefaultModel() != "" {
		return sp.DefaultModel()
	}
	return "default"
}

func normalizeMcpMemoryMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "project", "platform":
		return clispec.MemoryModePlatform
	case "provider-local", "local":
		return clispec.MemoryModeProviderLocal
	case "none":
		return clispec.MemoryModeNone
	default:
		return clispec.MemoryModePlatform
	}
}

func (e *Engine) loadExecutorMap(ctx context.Context, wsID, id int64) (map[string]any, string, *result.BizError) {
	var agentID int64
	var name, tokenRef, status string
	var clientKind, launchCfg, hb, cr, mod sql.NullString
	var cfgVer int
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COALESCE(agent_id, 0), name, token_ref, status, last_heartbeat,
		        client_kind, launch_config, COALESCE(config_version, 1), gmt_create, gmt_modified
		 FROM executor
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0
		 LIMIT 1`,
		id, wsID,
	).Scan(&agentID, &name, &tokenRef, &status, &hb, &clientKind, &launchCfg, &cfgVer, &cr, &mod)
	if err != nil {
		return nil, "", result.FromErrorDef(result.ErrExecutorNotFound, http.StatusNotFound)
	}
	online := isExecutorLiveOnline(ctx, e.d, id)
	effectiveStatus := status
	if online && effectiveStatus == "OFFLINE" {
		effectiveStatus = "ONLINE"
	}
	ck := "CLAUDE_CODE"
	if clientKind.Valid && strings.TrimSpace(clientKind.String) != "" {
		ck = clientKind.String
	}
	cfgMap := map[string]any{
		"clientKind":              ck,
		"memoryMode":              "PROJECT",
		"maxConcurrentDispatches": 1,
		"model":                   defaultModelForClientKind(ck),
		"runtimeVersion":          effectiveRuntimeVersion(e.d),
	}
	if launchCfg.Valid && strings.TrimSpace(launchCfg.String) != "" {
		_ = json.Unmarshal([]byte(launchCfg.String), &cfgMap)
	}
	cfgMap["version"] = cfgVer

	return map[string]any{
		"id":             id,
		"workspaceId":    wsID,
		"agentId":        agentID,
		"name":           name,
		"status":         effectiveStatus,
		"online":         online,
		"clientKind":     ck,
		"configVersion":  cfgVer,
		"launchConfig":   cfgMap,
		"lastHeartbeat":  formatNullTimePtr(hb),
		"gmtCreate":      formatDBTime(cr.String),
		"gmtModified":    formatDBTime(mod.String),
	}, tokenRef, nil
}

func (e *Engine) toolListExecutors(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	q := `SELECT e.id FROM executor e`
	qArgs := []any{}
	if sqPtr, _ := optInt64(args, "squadId"); sqPtr != nil && *sqPtr > 0 {
		q += ` JOIN squad_member sm ON sm.agent_id = e.agent_id AND sm.tenant_id = e.tenant_id AND sm.squad_id = ? AND sm.is_deleted = 0`
		qArgs = append(qArgs, *sqPtr)
	}
	q += ` WHERE e.tenant_id = ? AND e.is_deleted = 0`
	qArgs = append(qArgs, ec.WorkspaceID)
	if agPtr, _ := optInt64(args, "agentId"); agPtr != nil && *agPtr > 0 {
		q += ` AND e.agent_id = ?`
		qArgs = append(qArgs, *agPtr)
	}
	q += ` ORDER BY e.id ASC`
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, q, qArgs...)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	out := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		if m, _, be := e.loadExecutorMap(ctx, ec.WorkspaceID, id); be == nil {
			out = append(out, m)
		}
	}
	return out, nil
}

func (e *Engine) toolGetExecutor(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	m, _, be := e.loadExecutorMap(ctx, ec.WorkspaceID, id)
	return m, be
}

func (e *Engine) toolListExecutorClientKinds(_ context.Context, _ *mcpExecCtx, _ map[string]any) (any, *result.BizError) {
	specs := clispec.AllSpecs()
	out := make([]map[string]any, 0, len(specs))
	for _, sp := range specs {
		out = append(out, map[string]any{
			"clientKind":  sp.ClientKind(),
			"aliases":     sp.Aliases(),
			"provider":    sp.Provider(),
			"displayName": sp.DisplayName(),
			"description": sp.Description(),
			"creatable":   sp.Creatable(),
		})
	}
	return out, nil
}

func (e *Engine) toolGetExecutorLaunchOptions(_ context.Context, _ *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	ckRaw, be := reqStr(args, "clientKind")
	if be != nil {
		return nil, be
	}
	sp, ok := clispec.LookupByKind(ckRaw)
	if !ok {
		return nil, result.FromErrorDef(result.ErrExecutorClientKindInvalid, http.StatusBadRequest)
	}
	fb := sp.FallbackModels()
	models := make([]string, 0, len(fb))
	for _, m := range fb {
		models = append(models, m.ID)
	}
	if len(models) == 0 && sp.DefaultModel() != "" {
		models = []string{sp.DefaultModel()}
	}
	defModel := sp.DefaultModel()
	if defModel == "" && len(models) > 0 {
		defModel = models[0]
	}
	return map[string]any{
		"clientKind":                sp.ClientKind(),
		"provider":                  sp.Provider(),
		"models":                    models,
		"defaultModel":              defModel,
		"requiresModelConfig":       sp.RequiresModelConfig(),
		"supportsReasoningEffort":   sp.SupportsReasoningEffort(),
		"supportsContextWindow":     sp.SupportsContextWindow(),
		"memoryModes":               clispec.AllowedMemoryModes,
		"reasoningEfforts":          clispec.AllowedReasoningEfforts,
		"contextWindows":            clispec.AllowedContextWindows,
		"recommendedRuntimeVersion": effectiveRuntimeVersion(e.d),
	}, nil
}

func (e *Engine) toolCreateExecutor(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	agentID, be := reqInt64(args, "agentId")
	if be != nil {
		return nil, be
	}
	name, be := reqStr(args, "name")
	if be != nil {
		return nil, be
	}
	ckRaw, be := reqStr(args, "clientKind")
	if be != nil {
		return nil, be
	}
	ck, sp, be := clispec.RequireCreatableKind(ckRaw, result.ErrExecutorClientKindInvalid)
	if be != nil {
		return nil, be
	}
	var agentCnt int
	if err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM agent WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		agentID, ec.WorkspaceID,
	).Scan(&agentCnt); err != nil || agentCnt == 0 {
		return nil, result.FromErrorDef(result.ErrAgentNotFound, http.StatusNotFound)
	}

	plainToken := "awexec_" + randomHexToken(24)
	tokenRef := executorTokenPrefixB64 + base64.StdEncoding.EncodeToString([]byte(plainToken))
	if e.d.Crypto != nil {
		if enc, err := e.d.Crypto.Encrypt(plainToken); err == nil {
			tokenRef = enc
		}
	}

	maxConc := optInt(args, "maxConcurrentDispatches", 5)
	if maxConc <= 0 || maxConc > 10 {
		maxConc = 5
	}
	memMode := normalizeMcpMemoryMode(argStr(args, "memoryMode"))
	model := strings.TrimSpace(argStr(args, "model"))
	if model == "" && sp.RequiresModelConfig() {
		model = sp.DefaultModel()
	}
	cfg := map[string]any{
		"clientKind":              ck,
		"maxConcurrentDispatches": maxConc,
		"memoryMode":              memMode,
		"runtimeVersion":          effectiveRuntimeVersion(e.d),
	}
	if model != "" {
		cfg["model"] = model
	}
	if re := strings.TrimSpace(argStr(args, "reasoningEffort")); re != "" {
		cfg["reasoningEffort"] = re
	} else if sp.RequiresModelConfig() {
		cfg["reasoningEffort"] = clispec.DefaultReasoningEffort
	}
	if cw := strings.TrimSpace(argStr(args, "contextWindow")); cw != "" {
		cfg["contextWindow"] = cw
	} else if sp.RequiresModelConfig() {
		cfg["contextWindow"] = clispec.DefaultContextWindow
	}
	cfgBytes, _ := json.Marshal(cfg)
	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO executor (
			tenant_id, agent_id, name, token_ref, status, client_kind,
			launch_config, config_version, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted
		 ) VALUES (?, ?, ?, ?, 'OFFLINE', ?, ?, 1, ?, ?, ?, ?, 0)`,
		ec.WorkspaceID, agentID, name, tokenRef, ck, string(cfgBytes), nowStr, nowStr, ec.UserID, ec.UserID,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	execID, _ := res.LastInsertId()
	m, _, be := e.loadExecutorMap(ctx, ec.WorkspaceID, execID)
	if be != nil {
		return nil, be
	}
	m["token"] = plainToken
	return m, nil
}

func (e *Engine) toolGetExecutorToken(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	_, tokenRef, be := e.loadExecutorMap(ctx, ec.WorkspaceID, id)
	if be != nil {
		return nil, be
	}
	plain := resolvePlainExecutorToken(e.d, tokenRef)
	if plain == "" {
		return nil, result.FromErrorDef(result.ErrExecutorTokenNotRetrievable, http.StatusBadRequest)
	}
	return map[string]any{
		"id":    id,
		"token": plain,
	}, nil
}

func (e *Engine) toolDeleteExecutor(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	if _, _, be := e.loadExecutorMap(ctx, ec.WorkspaceID, id); be != nil {
		return nil, be
	}
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE executor SET is_deleted = 1, gmt_modified = ?, modifier_id = ? WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		nowSQL(), ec.UserID, id, ec.WorkspaceID,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		return nil, result.FromErrorDef(result.ErrExecutorNotFound, http.StatusNotFound)
	}
	return map[string]any{"id": id, "deleted": true}, nil
}

var (
	mcpSafePosixArgRe = regexp.MustCompile(`^[A-Za-z0-9_./:@=-]+$`)
	mcpStableSemverRe = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
)

func quoteMcpPosixArg(s string) string {
	if s != "" && mcpSafePosixArgRe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func quoteMcpPowerShellArg(s string) string {
	if s != "" && mcpSafePosixArgRe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func encodeMcpPowerShellUTF16LE(script string) string {
	u16 := utf16.Encode([]rune(script))
	raw := make([]byte, len(u16)*2)
	for i, v := range u16 {
		raw[i*2] = byte(v)
		raw[i*2+1] = byte(v >> 8)
	}
	return "powershell -NoProfile -EncodedCommand " + base64.StdEncoding.EncodeToString(raw)
}

func hasControlOrNewline(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func renderExecutorCommand(serverURL string, executorID int64, tokenVal string, cfg map[string]any, osTarget, launcher string, debug bool) string {
	wsURL := strings.Replace(strings.Replace(serverURL, "https://", "wss://", 1), "http://", "ws://", 1) + "/ws/executor"
	ck := strings.ToUpper(strings.TrimSpace(fmt.Sprint(cfg["clientKind"])))
	sp, hasSpec := clispec.LookupByKind(ck)
	provider := clispec.ResolveProvider(ck)
	if hasSpec {
		provider = sp.Provider()
	}
	memMode := normalizeMcpMemoryMode(fmt.Sprint(cfg["memoryMode"]))
	maxConc := 5
	if v, ok := parseInt64Val(cfg["maxConcurrentDispatches"]); ok && v > 0 && v <= 10 {
		maxConc = int(v)
	}
	rtVer := strings.TrimSpace(fmt.Sprint(cfg["runtimeVersion"]))
	if !mcpStableSemverRe.MatchString(rtVer) {
		rtVer = "0.3.48"
	}

	var argv []string
	if strings.EqualFold(launcher, "npm") {
		argv = []string{"npx", "-y", "@alicloud/autowonder@" + rtVer, "connect"}
	} else {
		bin := "squadforge"
		if strings.EqualFold(osTarget, "windows") {
			bin = "squadforge.exe"
		}
		argv = []string{bin, "connect"}
	}
	argv = append(argv,
		"--ws-url", wsURL,
		"--token", tokenVal,
		"--executor-id", strconv.FormatInt(executorID, 10),
		"--provider", provider,
		"--memory-mode", memMode,
		"--max-tasks", strconv.Itoa(maxConc),
	)
	if hasSpec {
		optPtr := func(k string) *string {
			v := strings.TrimSpace(fmt.Sprint(cfg[k]))
			if v == "" || v == "<nil>" || hasControlOrNewline(v) {
				return nil
			}
			return &v
		}
		extra := sp.BuildExtraConnectFlags(sp, clispec.ResolvedLaunchFields{
			MemoryMode:      &memMode,
			Model:           optPtr("model"),
			ReasoningEffort: optPtr("reasoningEffort"),
			ContextWindow:   optPtr("contextWindow"),
		})
		argv = append(argv, extra...)
	}
	if debug {
		argv = append(argv, "--debug")
	}

	if strings.EqualFold(osTarget, "windows") && !debug {
		psQuoted := make([]string, len(argv))
		for i, a := range argv {
			psQuoted[i] = quoteMcpPowerShellArg(a)
		}
		return encodeMcpPowerShellUTF16LE(strings.Join(psQuoted, " "))
	}
	posixQuoted := make([]string, len(argv))
	for i, a := range argv {
		posixQuoted[i] = quoteMcpPosixArg(a)
	}
	return strings.Join(posixQuoted, " ")
}

func (e *Engine) toolBuildExecutorLaunchCommand(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	m, tokenRef, be := e.loadExecutorMap(ctx, ec.WorkspaceID, id)
	if be != nil {
		return nil, be
	}
	plain := resolvePlainExecutorToken(e.d, tokenRef)
	if plain == "" {
		plain = "<executor-token>"
	}
	osTarget := strings.TrimSpace(argStr(args, "os"))
	if osTarget == "" {
		osTarget = "posix"
	}
	debug, _ := optBool(args, "debug", false)
	cfg := m["launchConfig"].(map[string]any)
	launcher := "rust"
	if e.d != nil && strings.EqualFold(e.d.Config.ExecutorLauncher, "npm") {
		launcher = "npm"
	}
	if v := strings.ToLower(strings.TrimSpace(fmt.Sprint(cfg["runtimeLauncher"]))); v == "npm" || v == "rust" {
		launcher = v
	}
	baseURL := effectivePublicBaseURL(ctx, e.d)
	rustCmd := renderExecutorCommand(baseURL, id, plain, cfg, osTarget, "rust", debug)
	npmCmd := renderExecutorCommand(baseURL, id, plain, cfg, osTarget, "npm", debug)
	activeCmd := rustCmd
	if launcher == "npm" {
		activeCmd = npmCmd
	}
	return map[string]any{
		"executorId":      id,
		"os":              osTarget,
		"runtimeLauncher": launcher,
		"configVersion":   m["configVersion"],
		"command":         activeCmd,
		"rustCommand":     rustCmd,
		"npmCommand":      npmCmd,
	}, nil
}

func (e *Engine) toolGetExecutorLaunchConfig(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	m, _, be := e.loadExecutorMap(ctx, ec.WorkspaceID, id)
	if be != nil {
		return nil, be
	}
	return m["launchConfig"], nil
}

func (e *Engine) toolUpdateExecutorLaunchConfig(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	ver, be := reqInt64(args, "version")
	if be != nil {
		return nil, be
	}
	m, _, be := e.loadExecutorMap(ctx, ec.WorkspaceID, id)
	if be != nil {
		return nil, be
	}
	curVer := int64(m["configVersion"].(int))
	if curVer != ver {
		return nil, result.FromErrorDef(result.ErrExecutorLaunchConfigVersionConflict, http.StatusConflict)
	}
	cfg := m["launchConfig"].(map[string]any)
	ck := strings.ToUpper(strings.TrimSpace(fmt.Sprint(cfg["clientKind"])))
	if v := strings.TrimSpace(argStr(args, "clientKind")); v != "" {
		ck = strings.ToUpper(v)
		if _, ok := clispec.LookupByKind(ck); !ok {
			return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusBadRequest)
		}
		cfg["clientKind"] = ck
	}
	if rtVer := strings.TrimSpace(argStr(args, "runtimeVersion")); rtVer != "" {
		if !mcpStableSemverRe.MatchString(rtVer) {
			return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusBadRequest)
		}
		cfg["runtimeVersion"] = rtVer
	}
	if mm := strings.TrimSpace(argStr(args, "memoryMode")); mm != "" {
		cfg["memoryMode"] = normalizeMcpMemoryMode(mm)
	}
	for _, key := range []string{"model", "reasoningEffort", "contextWindow"} {
		if v := strings.TrimSpace(argStr(args, key)); v != "" {
			if len(v) > 128 || hasControlOrNewline(v) {
				return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusBadRequest)
			}
			cfg[key] = v
		}
	}
	if sp, hasSpec := clispec.LookupByKind(ck); hasSpec {
		optCfgPtr := func(k string) *string {
			v := strings.TrimSpace(fmt.Sprint(cfg[k]))
			if v == "" || v == "<nil>" {
				return nil
			}
			return &v
		}
		if _, vErr := sp.ResolveLaunchFields(
			sp,
			nil,
			optCfgPtr("memoryMode"),
			optCfgPtr("model"),
			optCfgPtr("reasoningEffort"),
			optCfgPtr("contextWindow"),
			false,
		); vErr != nil {
			return nil, vErr
		}
	}
	if mc, be := optInt64(args, "maxConcurrentDispatches"); be != nil {
		return nil, be
	} else if mc != nil {
		if *mc < 1 || *mc > 10 {
			return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusBadRequest)
		}
		cfg["maxConcurrentDispatches"] = int(*mc)
	}
	if pol, ok := args["modelUpgradePolicy"].(map[string]any); ok {
		cfg["modelUpgradePolicy"] = pol
	}
	delete(cfg, "version")
	cfgBytes, _ := json.Marshal(cfg)
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE executor
		 SET client_kind = ?, launch_config = ?, config_version = config_version + 1, gmt_modified = ?, modifier_id = ?
		 WHERE id = ? AND tenant_id = ? AND COALESCE(config_version, 1) = ? AND is_deleted = 0`,
		ck, string(cfgBytes), nowSQL(), ec.UserID, id, ec.WorkspaceID, ver,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		return nil, result.FromErrorDef(result.ErrExecutorLaunchConfigVersionConflict, http.StatusConflict)
	}
	updated, _, be := e.loadExecutorMap(ctx, ec.WorkspaceID, id)
	if be != nil {
		return nil, be
	}
	return updated["launchConfig"], nil
}

func (e *Engine) toolGetExecutorModelUpgradePolicy(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	m, _, be := e.loadExecutorMap(ctx, ec.WorkspaceID, id)
	if be != nil {
		return nil, be
	}
	cfg := m["launchConfig"].(map[string]any)
	pol, ok := cfg["modelUpgradePolicy"].(map[string]any)
	if !ok || pol == nil {
		pol = map[string]any{"enabled": false, "entries": []any{}}
	}
	return map[string]any{
		"executorId":         id,
		"version":            m["configVersion"],
		"modelUpgradePolicy": pol,
	}, nil
}

func (e *Engine) toolPreviewExecutorLaunchCommand(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	m, _, be := e.loadExecutorMap(ctx, ec.WorkspaceID, id)
	if be != nil {
		return nil, be
	}
	cfgArg, ok := args["config"].(map[string]any)
	if !ok {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	ver, ok := parseInt64Val(cfgArg["version"])
	if !ok {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	if ver != int64(m["configVersion"].(int)) {
		return nil, result.FromErrorDef(result.ErrExecutorLaunchConfigVersionConflict, http.StatusConflict)
	}
	merged := cloneSchemaMap(m["launchConfig"].(map[string]any))
	for k, v := range cfgArg {
		merged[k] = v
	}
	osTarget := strings.TrimSpace(argStr(args, "os"))
	if osTarget == "" {
		osTarget = "posix"
	}
	debug, _ := optBool(args, "debug", false)
	baseURL := effectivePublicBaseURL(ctx, e.d)
	launcher := "rust"
	if e.d != nil && strings.EqualFold(e.d.Config.ExecutorLauncher, "npm") {
		launcher = "npm"
	}
	if v := strings.ToLower(strings.TrimSpace(fmt.Sprint(merged["runtimeLauncher"]))); v == "npm" || v == "rust" {
		launcher = v
	}
	rustCmd := renderExecutorCommand(baseURL, id, "<executor-token>", merged, osTarget, "rust", debug)
	npmCmd := renderExecutorCommand(baseURL, id, "<executor-token>", merged, osTarget, "npm", debug)
	activeCmd := rustCmd
	if launcher == "npm" {
		activeCmd = npmCmd
	}
	return map[string]any{
		"executorId":      id,
		"os":              osTarget,
		"runtimeLauncher": launcher,
		"version":         ver,
		"command":         activeCmd,
		"rustCommand":     rustCmd,
		"npmCommand":      npmCmd,
	}, nil
}

// =============================================================================
// Section 4: Workspace Onboarding & Harness Initialization Handlers
// =============================================================================

func parsePrefixedID(raw string) (int64, bool) {
	s := strings.TrimSpace(raw)
	for _, pfx := range []string{"snap_", "run_", "onb_"} {
		s = strings.TrimPrefix(s, pfx)
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n > 0
}

func (e *Engine) toolListHarnessTemplates(ctx context.Context, _ *mcpExecCtx, _ map[string]any) (any, *result.BizError) {
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, name, COALESCE(description, ''), COALESCE(squad_size, 1), COALESCE(tags, '[]'), COALESCE(content_json, '{}')
		 FROM squad_template
		 WHERE is_deleted = 0
		 ORDER BY id ASC`,
	)
	out := make([]map[string]any, 0)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var id int64
			var name, desc, tags, content string
			var sz int
			if rows.Scan(&id, &name, &desc, &sz, &tags, &content) == nil {
				tKey := fmt.Sprintf("squad-template-%d", id)
				out = append(out, map[string]any{
					"templateId":  tKey,
					"numericId":   id,
					"name":        name,
					"description": desc,
					"squadSize":   sz,
					"version":     "1.0.0",
					"sha256":      sha256Hex(content),
				})
			}
		}
	}
	if len(out) == 0 {
		defaultManifest := `{"roles":["PM","ARCH","DEV","QA"],"sdlc":"standard-4-step"}`
		out = append(out, map[string]any{
			"templateId":  "standard-delivery-squad",
			"name":        "Standard R&D Delivery Squad",
			"description": "4-role autonomous R&D delivery harness with requirement, design, implementation, and QA stages.",
			"squadSize":   4,
			"version":     "1.0.0",
			"sha256":      sha256Hex(defaultManifest),
		})
	}
	return out, nil
}

func (e *Engine) toolGetHarnessTemplate(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	tplID, be := reqStr(args, "templateId")
	if be != nil {
		return nil, be
	}
	all, _ := e.toolListHarnessTemplates(ctx, ec, nil)
	list := all.([]map[string]any)
	for _, item := range list {
		if item["templateId"] == tplID || fmt.Sprint(item["numericId"]) == tplID {
			itemCopy := cloneSchemaMap(item)
			itemCopy["requiredVariables"] = []string{}
			itemCopy["agents"] = []map[string]any{
				{"key": "chief", "name": "SquadForge Chief", "role": "CHIEF"},
				{"key": "engineer", "name": "Software Engineer", "role": "DEV"},
			}
			return itemCopy, nil
		}
	}
	return nil, result.FromErrorDef(result.ErrHarnessTemplateUnavailable, http.StatusNotFound)
}

func (e *Engine) loadOnboardingVO(ctx context.Context, wsID, onboardingID int64) (map[string]any, *result.BizError) {
	var id, ownerID int64
	var tplKey, tplVer, tplSha, reqKey, draftJSON, cr, mod sql.NullString
	var stage string
	var paused, cfgVer, stepsTotal, ver int
	var err error
	if onboardingID > 0 {
		err = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id, owner_user_id, template_key, template_version, template_sha256, stage,
			        COALESCE(paused, 0), COALESCE(config_version, 1), COALESCE(steps_total, 4),
			        request_key, COALESCE(draft_json, '{}'), COALESCE(version, 1), gmt_create, gmt_modified
			 FROM workspace_onboarding
			 WHERE id = ? AND workspace_id = ? LIMIT 1`,
			onboardingID, wsID,
		).Scan(&id, &ownerID, &tplKey, &tplVer, &tplSha, &stage, &paused, &cfgVer, &stepsTotal, &reqKey, &draftJSON, &ver, &cr, &mod)
	} else {
		err = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id, owner_user_id, template_key, template_version, template_sha256, stage,
			        COALESCE(paused, 0), COALESCE(config_version, 1), COALESCE(steps_total, 4),
			        request_key, COALESCE(draft_json, '{}'), COALESCE(version, 1), gmt_create, gmt_modified
			 FROM workspace_onboarding
			 WHERE workspace_id = ? ORDER BY id DESC LIMIT 1`,
			wsID,
		).Scan(&id, &ownerID, &tplKey, &tplVer, &tplSha, &stage, &paused, &cfgVer, &stepsTotal, &reqKey, &draftJSON, &ver, &cr, &mod)
	}
	if err != nil {
		return nil, result.FromErrorDef(result.ErrHarnessOnboardingNotFound, http.StatusNotFound)
	}
	var draft map[string]any
	_ = json.Unmarshal([]byte(draftJSON.String), &draft)
	if draft == nil {
		draft = map[string]any{}
	}
	return map[string]any{
		"onboardingId":    id,
		"workspaceId":     wsID,
		"ownerUserId":     ownerID,
		"templateId":      nullStrPtr(tplKey),
		"templateVersion": nullStrPtr(tplVer),
		"templateSha256":  nullStrPtr(tplSha),
		"stage":           stage,
		"paused":          paused == 1,
		"configVersion":   cfgVer,
		"stepsTotal":      stepsTotal,
		"version":         ver,
		"draft":           draft,
		"gmtCreate":       formatDBTime(cr.String),
		"gmtModified":     formatDBTime(mod.String),
	}, nil
}

func (e *Engine) toolPrepareWorkspaceOnboarding(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	draftMap, ok := args["draft"].(map[string]any)
	if !ok {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	draftBytes, _ := json.Marshal(draftMap)
	tplKey := strings.TrimSpace(argStr(draftMap, "templateId"))
	if tplKey == "" {
		tplKey = "standard-delivery-squad"
	}
	reqKey := strings.TrimSpace(argStr(args, "requestKey"))
	onbPtr, _ := optInt64(args, "onboardingId")
	expVerPtr, _ := optInt64(args, "expectedVersion")
	nowStr := nowSQL()

	if onbPtr != nil && *onbPtr > 0 {
		cur, be := e.loadOnboardingVO(ctx, ec.WorkspaceID, *onbPtr)
		if be != nil {
			return nil, be
		}
		if expVerPtr != nil && int64(cur["version"].(int)) != *expVerPtr {
			return nil, result.FromErrorDef(result.ErrHarnessOnboardingVersionConflict, http.StatusConflict)
		}
		stage := cur["stage"].(string)
		if st := strings.TrimSpace(argStr(draftMap, "stage")); st != "" {
			stage = strings.ToUpper(st)
		}
		_, err := e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE workspace_onboarding
			 SET template_key = ?, stage = ?, draft_json = ?, config_version = config_version + 1,
			     version = version + 1, modifier_id = ?, gmt_modified = ?
			 WHERE id = ? AND workspace_id = ?`,
			tplKey, stage, string(draftBytes), ec.UserID, nowStr, *onbPtr, ec.WorkspaceID,
		)
		if err != nil {
			return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
		}
		return e.loadOnboardingVO(ctx, ec.WorkspaceID, *onbPtr)
	}

	if reqKey != "" {
		var existingID int64
		if e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id FROM workspace_onboarding WHERE workspace_id = ? AND request_key = ? LIMIT 1`,
			ec.WorkspaceID, reqKey,
		).Scan(&existingID) == nil && existingID > 0 {
			return e.loadOnboardingVO(ctx, ec.WorkspaceID, existingID)
		}
	}

	var reqKeyVal any
	if reqKey != "" {
		reqKeyVal = reqKey
	}
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO workspace_onboarding (
			tenant_id, workspace_id, owner_user_id, template_key, template_version,
			stage, paused, config_version, steps_total, steps_estimated, current_step_index,
			request_key, draft_json, version, creator_id, modifier_id, gmt_create, gmt_modified
		 ) VALUES (?, ?, ?, ?, '1.0.0', 'DRAFT', 0, 1, 4, 4, 0, ?, ?, 1, ?, ?, ?, ?)`,
		ec.WorkspaceID, ec.WorkspaceID, ec.UserID, tplKey, reqKeyVal, string(draftBytes), ec.UserID, ec.UserID, nowStr, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	id, _ := res.LastInsertId()
	return e.loadOnboardingVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolGetWorkspaceOnboarding(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	var id int64
	if ptr, _ := optInt64(args, "onboardingId"); ptr != nil {
		id = *ptr
	}
	return e.loadOnboardingVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) createHarnessSnapshot(ctx context.Context, ec *mcpExecCtx, snapType string, onboardingID, expectedVersion int64, payload map[string]any) (any, *result.BizError) {
	cur, be := e.loadOnboardingVO(ctx, ec.WorkspaceID, onboardingID)
	if be != nil {
		return nil, be
	}
	if int64(cur["version"].(int)) != expectedVersion {
		return nil, result.FromErrorDef(result.ErrHarnessOnboardingVersionConflict, http.StatusConflict)
	}
	contentBytes, _ := json.Marshal(payload)
	contentHash := sha256Hex(string(contentBytes))
	nowStr := nowSQL()
	expStr := time.Now().UTC().Add(30 * time.Minute).Format("2006-01-02 15:04:05.000")
	tplKey := argStr(payload, "templateId")
	if tplKey == "" && cur["templateId"] != nil {
		if s, ok := cur["templateId"].(*string); ok && s != nil {
			tplKey = *s
		}
	}
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO harness_snapshot (
			tenant_id, workspace_id, onboarding_id, snapshot_type, onboarding_version,
			template_key, template_version, content_json, content_sha256, expires_at, creator_id, gmt_create
		 ) VALUES (?, ?, ?, ?, ?, ?, '1.0.0', ?, ?, ?, ?, ?)`,
		ec.WorkspaceID, ec.WorkspaceID, onboardingID, snapType, expectedVersion,
		tplKey, string(contentBytes), contentHash, expStr, ec.UserID, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	snapID, _ := res.LastInsertId()
	return map[string]any{
		"snapshotId":   fmt.Sprintf("snap_%d", snapID),
		"snapshotHash": contentHash,
		"snapshotType": snapType,
		"onboardingId": onboardingID,
		"expiresAt":    formatDBTime(expStr),
		"preview":      payload,
	}, nil
}

func (e *Engine) executeHarnessSnapshot(ctx context.Context, ec *mcpExecCtx, expectedRunType string, args map[string]any) (any, *result.BizError) {
	snapRaw, be := reqStr(args, "snapshotId")
	if be != nil {
		return nil, be
	}
	hashReq, be := reqStr(args, "snapshotHash")
	if be != nil {
		return nil, be
	}
	snapID, ok := parsePrefixedID(snapRaw)
	if !ok {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}

	var onboardingID int64
	var snapType, contentJSON, storedHash string
	var expiresAt, consumedAt sql.NullString
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT onboarding_id, snapshot_type, content_json, content_sha256, expires_at, consumed_at
		 FROM harness_snapshot
		 WHERE id = ? AND workspace_id = ? LIMIT 1`,
		snapID, ec.WorkspaceID,
	).Scan(&onboardingID, &snapType, &contentJSON, &storedHash, &expiresAt, &consumedAt)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrHarnessSnapshotExpired, http.StatusBadRequest)
	}
	if storedHash != hashReq {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	if expiresAt.Valid {
		if expT, ok := parseTimeAny(expiresAt.String); ok && time.Now().UTC().After(expT) {
			return nil, result.FromErrorDef(result.ErrHarnessSnapshotExpired, http.StatusBadRequest)
		}
	}

	// Idempotent if snapshot already produced a run
	var existingRunID int64
	if e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM harness_run WHERE workspace_id = ? AND snapshot_id = ? LIMIT 1`,
		ec.WorkspaceID, snapID,
	).Scan(&existingRunID) == nil && existingRunID > 0 {
		return e.loadHarnessRunVO(ctx, ec.WorkspaceID, existingRunID)
	}

	var payload map[string]any
	_ = json.Unmarshal([]byte(contentJSON), &payload)
	nowStr := nowSQL()

	createdAssets := map[string]any{}
	// Apply environment variables if provided
	if varsMap, ok := payload["variableValues"].(map[string]any); ok {
		appliedVars := 0
		for k, v := range varsMap {
			key := strings.TrimSpace(k)
			if key == "" {
				continue
			}
			val := fmt.Sprint(v)
			if e.d.Crypto != nil {
				if enc, cErr := e.d.Crypto.Encrypt(val); cErr == nil {
					val = enc
				}
			}
			_, _ = e.d.Store.Conn(ctx).ExecContext(
				ctx,
				`INSERT INTO environment_variable (tenant_id, name, credential_ref, gmt_create, gmt_modified, creator_id, modifier_id, is_deleted, version)
				 VALUES (?, ?, ?, ?, ?, ?, ?, 0, 1)`,
				ec.WorkspaceID, key, val, nowStr, nowStr, ec.UserID, ec.UserID,
			)
			appliedVars++
		}
		createdAssets["variablesApplied"] = appliedVars
	}

	// Provision default harness agent + executor if HARNESS or WORKSPACE initialization
	if expectedRunType == "HARNESS" || expectedRunType == "WORKSPACE" {
		ck := strings.ToUpper(strings.TrimSpace(argStr(payload, "clientKind")))
		if ck == "" {
			ck = "CLAUDE_CODE"
		}
		agID, _, _, exID, _, _ := e.resolveConversationAgent(ctx, ec.WorkspaceID, nil)
		createdAssets["chiefAgentId"] = agID
		if exID == nil && agID > 0 {
			exRes, exErr := e.toolCreateExecutor(ctx, ec, map[string]any{
				"agentId":    agID,
				"name":       "Default Harness Executor",
				"clientKind": ck,
			})
			if exErr == nil {
				createdAssets["executorId"] = exRes.(map[string]any)["id"]
			}
		} else if exID != nil {
			createdAssets["executorId"] = *exID
		}
	}

	resBytes, _ := json.Marshal(createdAssets)
	runRes, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO harness_run (
			tenant_id, workspace_id, onboarding_id, snapshot_id, run_type, status,
			result_json, version, creator_id, gmt_create, gmt_modified
		 ) VALUES (?, ?, ?, ?, ?, 'SUCCEEDED', ?, 1, ?, ?, ?)`,
		ec.WorkspaceID, ec.WorkspaceID, onboardingID, snapID, expectedRunType, string(resBytes), ec.UserID, nowStr, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	runID, _ := runRes.LastInsertId()
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO harness_run_step (tenant_id, run_id, step_no, object_key, object_type, status, gmt_create, gmt_modified)
		 VALUES (?, ?, 1, 'workspace-bootstrap', ?, 'SUCCEEDED', ?, ?)`,
		ec.WorkspaceID, runID, expectedRunType, nowStr, nowStr,
	)
	_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE harness_snapshot SET consumed_at = ? WHERE id = ?`, nowStr, snapID)
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workspace_onboarding SET stage = 'INITIALIZED', gmt_modified = ?, version = version + 1 WHERE id = ?`,
		nowStr, onboardingID,
	)
	return e.loadHarnessRunVO(ctx, ec.WorkspaceID, runID)
}

func (e *Engine) loadHarnessRunVO(ctx context.Context, wsID, runID int64) (map[string]any, *result.BizError) {
	var onbID, snapID int64
	var runType, status string
	var resJSON, failJSON, cr, mod sql.NullString
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT onboarding_id, snapshot_id, run_type, status, result_json, failure_json, gmt_create, gmt_modified
		 FROM harness_run
		 WHERE id = ? AND workspace_id = ? LIMIT 1`,
		runID, wsID,
	).Scan(&onbID, &snapID, &runType, &status, &resJSON, &failJSON, &cr, &mod)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrNotFound, http.StatusNotFound)
	}
	var parsedRes map[string]any
	if resJSON.Valid && resJSON.String != "" {
		_ = json.Unmarshal([]byte(resJSON.String), &parsedRes)
	}
	rows, qErr := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT step_no, object_key, object_type, status, object_id, error_message
		 FROM harness_run_step WHERE tenant_id = ? AND run_id = ? ORDER BY step_no ASC`,
		wsID, runID,
	)
	steps := make([]map[string]any, 0)
	if qErr == nil {
		defer rows.Close()
		for rows.Next() {
			var sno int
			var okey, otype, st string
			var oid sql.NullInt64
			var em sql.NullString
			if rows.Scan(&sno, &okey, &otype, &st, &oid, &em) == nil {
				steps = append(steps, map[string]any{
					"stepNo":       sno,
					"objectKey":    okey,
					"objectType":   otype,
					"status":       st,
					"objectId":     nullInt64Ptr(oid),
					"errorMessage": nullStrPtr(em),
				})
			}
		}
	}
	return map[string]any{
		"runId":        fmt.Sprintf("run_%d", runID),
		"onboardingId": onbID,
		"snapshotId":   fmt.Sprintf("snap_%d", snapID),
		"runType":      runType,
		"status":       status,
		"result":       parsedRes,
		"steps":        steps,
		"gmtCreate":    formatDBTime(cr.String),
		"gmtModified":  formatDBTime(mod.String),
	}, nil
}

func (e *Engine) getOrResumeHarnessRun(ctx context.Context, ec *mcpExecCtx, args map[string]any, resume bool) (any, *result.BizError) {
	raw, be := reqStr(args, "runId")
	if be != nil {
		return nil, be
	}
	runID, ok := parsePrefixedID(raw)
	if !ok {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	if resume {
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE harness_run SET status = 'SUCCEEDED', failure_json = NULL, gmt_modified = ?, version = version + 1
			 WHERE id = ? AND workspace_id = ? AND status IN ('FAILED', 'PAUSED')`,
			nowSQL(), runID, ec.WorkspaceID,
		)
	}
	return e.loadHarnessRunVO(ctx, ec.WorkspaceID, runID)
}

func (e *Engine) toolPreviewHarnessInitialization(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	onbID, be := reqInt64(args, "onboardingId")
	if be != nil {
		return nil, be
	}
	expVer, be := reqInt64(args, "expectedVersion")
	if be != nil {
		return nil, be
	}
	ck, be := reqStr(args, "clientKind")
	if be != nil {
		return nil, be
	}
	vars, ok := args["variableValues"].(map[string]any)
	if !ok {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	return e.createHarnessSnapshot(ctx, ec, "HARNESS", onbID, expVer, map[string]any{
		"templateId":     argStr(args, "templateId"),
		"clientKind":     ck,
		"variableValues": vars,
		"modelOverrides": args["modelOverrides"],
	})
}

func (e *Engine) toolInitializeHarness(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	return e.executeHarnessSnapshot(ctx, ec, "HARNESS", args)
}

func (e *Engine) toolGetHarnessInitialization(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	return e.getOrResumeHarnessRun(ctx, ec, args, false)
}

func (e *Engine) toolResumeHarnessInitialization(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	return e.getOrResumeHarnessRun(ctx, ec, args, true)
}

func (e *Engine) toolPreviewWorkspaceConfiguration(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	onbID, be := reqInt64(args, "onboardingId")
	if be != nil {
		return nil, be
	}
	expVer, be := reqInt64(args, "expectedVersion")
	if be != nil {
		return nil, be
	}
	changes, ok := args["changes"].(map[string]any)
	if !ok {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	return e.createHarnessSnapshot(ctx, ec, "CONFIGURATION", onbID, expVer, map[string]any{
		"changes": changes,
	})
}

func (e *Engine) toolApplyWorkspaceConfiguration(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	return e.executeHarnessSnapshot(ctx, ec, "CONFIGURATION", args)
}

func (e *Engine) toolGetWorkspaceConfiguration(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	return e.getOrResumeHarnessRun(ctx, ec, args, false)
}

func (e *Engine) toolResumeWorkspaceConfiguration(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	return e.getOrResumeHarnessRun(ctx, ec, args, true)
}

func (e *Engine) toolPreviewWorkspaceInitialization(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	onbID, be := reqInt64(args, "onboardingId")
	if be != nil {
		return nil, be
	}
	expVer, be := reqInt64(args, "expectedVersion")
	if be != nil {
		return nil, be
	}
	ck, be := reqStr(args, "clientKind")
	if be != nil {
		return nil, be
	}
	vars, ok1 := args["variableValues"].(map[string]any)
	cfgChanges, ok2 := args["configurationChanges"].(map[string]any)
	if !ok1 || !ok2 {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	return e.createHarnessSnapshot(ctx, ec, "WORKSPACE", onbID, expVer, map[string]any{
		"templateId":           argStr(args, "templateId"),
		"clientKind":           ck,
		"variableValues":       vars,
		"modelOverrides":       args["modelOverrides"],
		"configurationChanges": cfgChanges,
	})
}

func (e *Engine) toolInitializeWorkspace(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	return e.executeHarnessSnapshot(ctx, ec, "WORKSPACE", args)
}

func (e *Engine) toolGetWorkspaceInitialization(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	return e.getOrResumeHarnessRun(ctx, ec, args, false)
}

func (e *Engine) toolResumeWorkspaceInitialization(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	return e.getOrResumeHarnessRun(ctx, ec, args, true)
}

func (e *Engine) toolCheckWorkspaceReadiness(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	onbID, be := reqInt64(args, "onboardingId")
	if be != nil {
		return nil, be
	}
	onb, be := e.loadOnboardingVO(ctx, ec.WorkspaceID, onbID)
	if be != nil {
		return nil, be
	}
	var agentCnt, execCnt, onlineCnt int
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM agent WHERE tenant_id = ? AND is_deleted = 0`, ec.WorkspaceID).Scan(&agentCnt)
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, `SELECT id FROM executor WHERE tenant_id = ? AND is_deleted = 0`, ec.WorkspaceID)
	if err == nil {
		for rows.Next() {
			var eid int64
			if rows.Scan(&eid) == nil {
				execCnt++
				if isExecutorLiveOnline(ctx, e.d, eid) {
					onlineCnt++
				}
			}
		}
		rows.Close()
	}
	status := "BLOCKED"
	if agentCnt > 0 && onlineCnt > 0 {
		status = "PASS"
	}
	return map[string]any{
		"checkId":         "chk_" + randomHexToken(8),
		"onboardingId":    onbID,
		"configVersion":   onb["configVersion"],
		"status":          status,
		"agentsCount":     agentCnt,
		"executorsCount":  execCnt,
		"onlineExecutors": onlineCnt,
		"checks": []map[string]any{
			{"key": "agents", "passed": agentCnt > 0},
			{"key": "executorsRegistered", "passed": execCnt > 0},
			{"key": "executorsOnline", "passed": onlineCnt > 0},
		},
	}, nil
}
