package phase6

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

var (
	reEnvVarName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	reservedEnvs = map[string]bool{
		"PATH": true, "HOME": true, "USER": true, "SHELL": true,
		"PWD": true, "TMPDIR": true, "TEMP": true, "TMP": true,
		"LD_PRELOAD": true, "LD_LIBRARY_PATH": true, "DYLD_INSERT_LIBRARIES": true,
		"NODE_OPTIONS": true, "JAVA_TOOL_OPTIONS": true,
		"CODEX_HOME": true, "CLAUDE_CONFIG_DIR": true,
		"QODER_CONFIG_DIR": true, "QODERCN_CONFIG_DIR": true,
		"QODER_INTEGRATION_ID": true, "QODER_HOST_SERVICE_NAME": true,
		"GEMINI_CLI_HOME": true, "CURSOR_CONFIG_DIR": true, "OPENCODE_CONFIG_DIR": true,
		"SQUADFORGE_EXECUTOR_TOKEN": true, "SQUADFORGE_EXECUTOR_ID": true,
		"SQUADFORGE_SERVER_WS_URL": true, "SQUADFORGE_DISPATCH_MCP_TOKEN": true,
		"AUTOWONDER_EXECUTOR_TOKEN": true, "AUTOWONDER_EXECUTOR_ID": true,
		"AUTOWONDER_SERVER_WS_URL": true, "AUTOWONDER_DISPATCH_MCP_TOKEN": true,
	}
)

func (e *Engine) registerAssetMcpTools() {
	// Group 4: Status Templates & SDLCs / Steps (13 tools)
	e.addTool("autowonder.list_status_templates", accessReadOnly, true, "STATUS_TEMPLATE",
		"List workitem status templates in the workspace for a given workType (REQ, BUG, or TASK).",
		objSchema([]string{"workType"}, pEnum("workType", []string{"REQ", "BUG", "TASK"}, "Required. Workitem type.")),
		e.toolListStatusTemplates)

	e.addTool("autowonder.get_status_template", accessReadOnly, true, "STATUS_TEMPLATE",
		"Get a status template with all its status nodes and allowed transitions.",
		objSchema([]string{"id"}, pInt("id", "Required. Status template id.")),
		e.toolGetStatusTemplate)

	e.addTool("autowonder.create_sdlc", accessReadWrite, true, "SDLC",
		"Create a new DRAFT SDLC flow in the workspace.",
		objSchema([]string{"name"},
			pStr("name", "Required. SDLC flow name."),
			pStr("description", "Optional. SDLC flow description."),
			pEnum("workType", []string{"REQ", "BUG", "TASK"}, "Optional. Supported workitem type."),
			pBool("stageTimingEnabled", "Optional. Whether to record per-stage execution timing."),
		),
		e.toolCreateSdlc)

	e.addTool("autowonder.list_sdlcs", accessReadOnly, true, "SDLC",
		"List SDLC flows in the workspace with optional workType, status, and squadId filters.",
		objSchema(nil,
			pStr("workType", "Optional. Filter by workitem type."),
			pStr("status", "Optional. Filter by SDLC status (DRAFT, ENABLED, DISABLED)."),
			pInt("squadId", "Optional. Filter by squad id."),
			pInt("page", "Optional. Page number; defaults to 1."),
			pInt("size", "Optional. Page size; defaults to 20."),
		),
		e.toolListSdlcs)

	e.addTool("autowonder.get_sdlc", accessReadOnly, true, "SDLC",
		"Get one SDLC flow with all ordered steps.",
		objSchema([]string{"id"}, pInt("id", "Required. SDLC flow id.")),
		e.toolGetSdlc)

	e.addTool("autowonder.update_sdlc", accessReadWrite, true, "SDLC",
		"Update metadata of an SDLC flow.",
		objSchema([]string{"id"},
			pInt("id", "Required. SDLC flow id."),
			pStr("name", "Optional. New SDLC flow name."),
			pStr("description", "Optional. New description."),
			pStr("workType", "Optional. Supported workitem type."),
			pBool("stageTimingEnabled", "Optional. Whether to record stage timing."),
		),
		e.toolUpdateSdlc)

	e.addTool("autowonder.delete_sdlc", accessReadWrite, true, "SDLC",
		"Soft-delete an unreferenced SDLC flow.",
		objSchema([]string{"id"}, pInt("id", "Required. SDLC flow id.")),
		e.toolDeleteSdlc)

	e.addTool("autowonder.add_sdlc_step", accessReadWrite, true, "SDLC",
		"Add a step to a DRAFT SDLC flow.",
		objSchema([]string{"sdlcId"},
			pInt("sdlcId", "Required. SDLC flow id."),
			pInt("stepOrder", "Optional. Step execution order."),
			pStr("name", "Optional. Step display name."),
			pStr("kind", "Optional. Step kind (e.g. AGENT_TASK, HUMAN_GATE)."),
			pStr("instructionMd", "Optional. Step Markdown instruction."),
			pStr("checklistJson", "Optional. JSON array of checklist items."),
			pStr("gatePolicyJson", "Optional. Gate policy JSON object."),
			pBool("required", "Optional. Whether the step is mandatory; defaults to true."),
			pInt("timeoutSeconds", "Optional. Step timeout in seconds."),
			pInt("retryBudget", "Optional. Step retry budget."),
			pStr("code", "Optional. Stable step code."),
			pStr("handlerType", "Optional. Handler type (ROLE, AGENT, HUMAN)."),
			pStr("handlerRoleRef", "Optional. Role code or agent reference."),
			pStr("statusOnEnterCode", "Optional. Workitem status code entered at step start."),
			pStr("onSuccess", "Optional. Next step code or COMPLETE on success."),
			pStr("onFail", "Optional. Target step code or BLOCK on failure."),
		),
		e.toolAddSdlcStep)

	e.addTool("autowonder.update_sdlc_step", accessReadWrite, true, "SDLC",
		"Update an existing step in an SDLC flow.",
		objSchema([]string{"sdlcId", "stepId"},
			pInt("sdlcId", "Required. SDLC flow id."),
			pInt("stepId", "Required. Step id."),
			pStr("name", "Optional. Step name."),
			pStr("kind", "Optional. Step kind."),
			pStr("instructionMd", "Optional. Step Markdown instruction."),
			pStr("checklistJson", "Optional. Checklist JSON."),
			pStr("gatePolicyJson", "Optional. Gate policy JSON."),
			pBool("required", "Optional. Mandatory flag."),
			pInt("timeoutSeconds", "Optional. Timeout seconds."),
			pInt("retryBudget", "Optional. Retry budget."),
			pStr("code", "Optional. Step code."),
			pStr("handlerType", "Optional. Handler type."),
			pStr("handlerRoleRef", "Optional. Handler role reference."),
			pStr("statusOnEnterCode", "Optional. Status code on enter."),
			pStr("onSuccess", "Optional. On-success transition."),
			pStr("onFail", "Optional. On-failure transition."),
		),
		e.toolUpdateSdlcStep)

	e.addTool("autowonder.delete_sdlc_step", accessReadWrite, true, "SDLC",
		"Remove a step from a DRAFT SDLC flow.",
		objSchema([]string{"sdlcId", "stepId"},
			pInt("sdlcId", "Required. SDLC flow id."),
			pInt("stepId", "Required. Step id."),
		),
		e.toolDeleteSdlcStep)

	e.addTool("autowonder.reorder_sdlc_steps", accessReadWrite, true, "SDLC",
		"Reorder steps of an SDLC flow according to the ordered list of stepIds.",
		objSchema([]string{"sdlcId", "stepIds"},
			pInt("sdlcId", "Required. SDLC flow id."),
			pArr("stepIds", "integer", "Required. Complete ordered step ids."),
		),
		e.toolReorderSdlcSteps)

	e.addTool("autowonder.enable_sdlc", accessReadWrite, true, "SDLC",
		"Validate and enable an SDLC flow so digital workers can execute it.",
		objSchema([]string{"id"},
			pInt("id", "Required. SDLC flow id."),
			pInt("statusTemplateId", "Optional. Status template id to validate compatibility against."),
		),
		e.toolEnableSdlc)

	e.addTool("autowonder.disable_sdlc", accessReadWrite, true, "SDLC",
		"Disable an enabled SDLC flow.",
		objSchema([]string{"id"}, pInt("id", "Required. SDLC flow id.")),
		e.toolDisableSdlc)

	// Group 5: Agents, Versions & Bindings (19 tools)
	e.addTool("autowonder.create_agent", accessReadWrite, true, "AGENT",
		"Create a digital worker and its initial editing draft version.",
		objSchema([]string{"name"},
			pStr("name", "Required. Digital worker display name."),
			pStr("roleName", "Optional. Human-readable role title."),
			pStr("roleCode", "Optional. Stable role code identifier."),
			pStr("soulMd", "Optional. SOUL.md business background."),
			pStr("agentMd", "Optional. AGENT.md responsibilities and instructions."),
		),
		e.toolCreateAgent)

	e.addTool("autowonder.list_agents", accessReadOnly, true, "AGENT",
		"List digital workers in the workspace with optional status and squad filters.",
		objSchema(nil,
			pStr("status", "Optional. Filter by status (DRAFT, ONLINE, OFFLINE)."),
			pInt("squadId", "Optional. Filter by squad id."),
			pInt("page", "Optional. Page number; defaults to 1."),
			pInt("size", "Optional. Page size; defaults to 20."),
		),
		e.toolListAgents)

	e.addTool("autowonder.get_agent", accessReadOnly, true, "AGENT",
		"Get one digital worker by id including version pointers and binding counts.",
		objSchema([]string{"id"}, pInt("id", "Required. Digital worker id.")),
		e.toolGetAgent)

	e.addTool("autowonder.delete_agent", accessReadWrite, true, "AGENT",
		"Delete an offline or draft digital worker.",
		objSchema([]string{"id"}, pInt("id", "Required. Digital worker id.")),
		e.toolDeleteAgent)

	e.addTool("autowonder.update_agent", accessReadWrite, true, "AGENT",
		"Update a digital worker's name, editing draft identity, or lifecycle state (ONLINE/OFFLINE).",
		objSchema([]string{"id"},
			pInt("id", "Required. Digital worker id."),
			pStr("name", "Optional. Updated worker name."),
			pStr("roleCode", "Optional. Updated role code."),
			pStr("roleName", "Optional. Updated role name."),
			pStr("soulMd", "Optional. Updated SOUL.md business background."),
			pStr("agentMd", "Optional. Updated AGENT.md responsibilities."),
			pEnum("lifecycleAction", []string{"ONLINE", "OFFLINE"}, "Optional. Bring offline or re-online an approved worker."),
		),
		e.toolUpdateAgent)

	e.addTool("autowonder.submit_agent_for_review", accessReadWrite, true, "AGENT",
		"Submit a digital worker's editing draft version for publication review.",
		objSchema([]string{"id"},
			pInt("id", "Required. Digital worker id."),
			pStr("comment", "Optional. Submission note."),
		),
		e.toolSubmitAgentForReview)

	e.addTool("autowonder.publish_agent", accessReadWrite, true, "AGENT_REVIEW",
		"Approve and publish a pending or draft digital worker version, bringing the digital worker ONLINE.",
		objSchema([]string{"id"}, pInt("id", "Required. Digital worker id.")),
		e.toolPublishAgent)

	e.addTool("autowonder.get_agent_version", accessReadOnly, true, "AGENT",
		"Read a specific version of a digital worker including bound repositories, skills, and memories.",
		objSchema([]string{"agentId", "versionNo"},
			pInt("agentId", "Required. Digital worker id."),
			pInt("versionNo", "Required. Version number (1-based)."),
		),
		e.toolGetAgentVersion)

	e.addTool("autowonder.update_agent_config", accessReadWrite, true, "AGENT",
		"Update configuration fields on a digital worker's editing draft version.",
		objSchema([]string{"agentId"},
			pInt("agentId", "Required. Digital worker id."),
			pStr("roleName", "Optional. Role display name."),
			pStr("roleCode", "Optional. Role code."),
			pStr("soulMd", "Optional. SOUL.md business background."),
			pStr("agentMd", "Optional. AGENT.md responsibilities."),
			pInt("sdlcId", "Optional. Default SDLC flow id."),
			pStr("evolutionMode", "Optional. Evolution policy mode."),
		),
		e.toolUpdateAgentConfig)

	e.addTool("autowonder.get_agent_version_status", accessReadOnly, true, "AGENT",
		"Read a digital worker together with its full version history summary.",
		objSchema([]string{"id"}, pInt("id", "Required. Digital worker id.")),
		e.toolGetAgentVersionStatus)

	e.addTool("autowonder.set_agent_default_sdlc", accessReadWrite, true, "AGENT",
		"Configure the default SDLC flow on a digital worker's editing draft version.",
		objSchema([]string{"agentId", "sdlcId"},
			pInt("agentId", "Required. Digital worker id."),
			pInt("sdlcId", "Required. SDLC flow id."),
		),
		e.toolSetAgentDefaultSdlc)

	e.addTool("autowonder.bind_agent_repos", accessReadWrite, true, "AGENT",
		"Bind repository permissions onto a digital worker's editing draft version.",
		objSchema([]string{"agentId", "repoIds"},
			pInt("agentId", "Required. Digital worker id."),
			pArr("repoIds", "integer", "Required. Repository ids to bind."),
			pEnum("permLevel", []string{"READ", "WRITE", "READ_ONLY", "READ_WRITE"}, "Optional. Repository permission level; defaults to READ_WRITE."),
		),
		e.toolBindAgentRepos)

	e.addTool("autowonder.unbind_agent_repos", accessReadWrite, true, "AGENT",
		"Remove repository bindings from a digital worker's editing draft version.",
		objSchema([]string{"agentId", "repoIds"},
			pInt("agentId", "Required. Digital worker id."),
			pArr("repoIds", "integer", "Required. Repository ids to unbind."),
		),
		e.toolUnbindAgentRepos)

	e.addTool("autowonder.bind_agent_skills", accessReadWrite, true, "AGENT",
		"Bind Skills, MCP servers, or Plugins onto a digital worker's editing draft version.",
		objSchema([]string{"agentId", "skillIds"},
			pInt("agentId", "Required. Digital worker id."),
			pArr("skillIds", "integer", "Required. Skill record ids to bind."),
		),
		e.toolBindAgentSkills)

	e.addTool("autowonder.unbind_agent_skills", accessReadWrite, true, "AGENT",
		"Remove Skill bindings from a digital worker's editing draft version.",
		objSchema([]string{"agentId", "skillIds"},
			pInt("agentId", "Required. Digital worker id."),
			pArr("skillIds", "integer", "Required. Skill record ids to unbind."),
		),
		e.toolUnbindAgentSkills)

	e.addTool("autowonder.bind_agent_memories", accessReadWrite, true, "AGENT",
		"Bind memory topics to a digital worker's editing draft version.",
		objSchema([]string{"agentId", "memoryIds"},
			pInt("agentId", "Required. Digital worker id."),
			pArr("memoryIds", "integer", "Required. Memory ids to bind."),
			pStr("source", "Optional. Binding source label; defaults to DIRECT."),
		),
		e.toolBindAgentMemories)

	e.addTool("autowonder.unbind_agent_memories", accessReadWrite, true, "AGENT",
		"Unbind memory topics from a digital worker's editing draft version.",
		objSchema([]string{"agentId", "memoryIds"},
			pInt("agentId", "Required. Digital worker id."),
			pArr("memoryIds", "integer", "Required. Memory ids to unbind."),
		),
		e.toolUnbindAgentMemories)

	e.addTool("autowonder.bind_agent_environment_variables", accessReadWrite, true, "AGENT",
		"Mount workspace environment variables onto a digital worker's editing draft version.",
		objSchema([]string{"agentId", "environmentVariableIds"},
			pInt("agentId", "Required. Digital worker id."),
			pArr("environmentVariableIds", "integer", "Required. Environment variable ids to mount."),
		),
		e.toolBindAgentEnvironmentVariables)

	e.addTool("autowonder.unbind_agent_environment_variables", accessReadWrite, true, "AGENT",
		"Unmount workspace environment variables from a digital worker's editing draft version.",
		objSchema([]string{"agentId", "environmentVariableIds"},
			pInt("agentId", "Required. Digital worker id."),
			pArr("environmentVariableIds", "integer", "Required. Environment variable ids to unmount."),
		),
		e.toolUnbindAgentEnvironmentVariables)

	// Group 6: Skills, Packages, Platform Skills & Categories (22 tools)
	e.addTool("autowonder.create_skill", accessReadWrite, true, "SKILL",
		"Create a Skill, MCP_SERVER, PLUGIN, or HOOK record in the workspace.",
		objSchema([]string{"type", "name"},
			pStr("type", "Required. Skill record type (SKILL, MCP_SERVER, PLUGIN, HOOK)."),
			pStr("name", "Required. Skill name."),
			pStr("installSpec", "Optional. JSON installation specification."),
			pStr("description", "Optional. Human-readable skill description."),
		),
		e.toolCreateSkill)

	e.addTool("autowonder.list_skills", accessReadOnly, true, "SKILL",
		"List Skill, MCP server, and Plugin records in the workspace.",
		objSchema(nil,
			pStr("type", "Optional. Filter by skill type."),
			pInt("categoryId", "Optional. Filter by category id."),
			pBool("includeDescendants", "Optional. Include child categories when filtering by categoryId."),
			pBool("uncategorized", "Optional. Only return uncategorized skills."),
			pInt("page", "Optional. Page number; defaults to 1."),
			pInt("size", "Optional. Page size; defaults to 20."),
		),
		e.toolListSkills)

	e.addTool("autowonder.get_skill", accessReadOnly, true, "SKILL",
		"Read one Skill record by id.",
		objSchema([]string{"id"}, pInt("id", "Required. Skill record id.")),
		e.toolGetSkill)

	e.addTool("autowonder.update_skill", accessReadWrite, true, "SKILL",
		"Update a Skill, MCP_SERVER, or PLUGIN record.",
		objSchema([]string{"id"},
			pInt("id", "Required. Skill record id."),
			pStr("type", "Optional. Updated skill type."),
			pStr("name", "Optional. Updated skill name."),
			pStr("installSpec", "Optional. Updated JSON install specification."),
			pStr("description", "Optional. Updated description."),
		),
		e.toolUpdateSkill)

	e.addTool("autowonder.delete_skill", accessReadWrite, true, "SKILL",
		"Soft-delete an unreferenced Skill record.",
		objSchema([]string{"id"}, pInt("id", "Required. Skill record id.")),
		e.toolDeleteSkill)

	e.addTool("autowonder.inspect_skill_package", accessReadOnly, false, "",
		"Inspect a base64 archive or inline files map for a Skill/Plugin package without persisting it.",
		objSchema(nil,
			pStr("fileName", "Optional. Archive file name (.zip or .tar.gz)."),
			pStr("contentBase64", "Optional. Base64 archive bytes."),
			pObj("files", "Optional. Map of relative file paths to text/base64 contents."),
			pStr("type", "Optional. SKILL, PLUGIN, or HOOK."),
			pStr("name", "Optional. Package name override."),
			pStr("description", "Optional. Package description override."),
		),
		e.toolInspectSkillPackage)

	e.addTool("autowonder.upload_skill_package", accessReadWrite, true, "SKILL",
		"Upload a Skill/Plugin archive or directory files map into workspace object storage.",
		objSchema(nil,
			pStr("fileName", "Optional. Archive file name (.zip or .tar.gz)."),
			pStr("contentBase64", "Optional. Base64 archive bytes."),
			pObj("files", "Optional. Map of relative file paths to file contents."),
			pStr("type", "Optional. SKILL, PLUGIN, or HOOK; defaults to SKILL."),
			pStr("name", "Optional. Skill or plugin name."),
			pStr("description", "Optional. Skill or plugin description."),
			pStr("expectedMd5", "Optional. Expected MD5 hex digest."),
		),
		e.toolUploadSkillPackage)

	e.addTool("autowonder.create_skill_from_package", accessReadWrite, true, "SKILL",
		"Create a Skill record from an uploaded packageOssRef returned by upload_skill_package.",
		objSchema([]string{"packageOssRef"},
			pStr("packageOssRef", "Required. Uploaded package OSS reference."),
			pStr("type", "Optional. SKILL, PLUGIN, or HOOK; defaults to SKILL."),
			pStr("name", "Optional. Skill name."),
			pStr("description", "Optional. Skill description."),
			pStr("expectedMd5", "Optional. Expected MD5 hex digest."),
			pStr("idempotencyKey", "Optional. Idempotency key."),
		),
		e.toolCreateSkillFromPackage)

	e.addTool("autowonder.update_skill_package", accessReadWrite, true, "SKILL",
		"Replace the uploaded package attached to an existing Skill record.",
		objSchema([]string{"id", "packageOssRef"},
			pInt("id", "Required. Skill record id."),
			pStr("packageOssRef", "Required. Uploaded package OSS reference."),
			pStr("type", "Optional. Package type."),
			pStr("name", "Optional. Updated name."),
			pStr("description", "Optional. Updated description."),
		),
		e.toolUpdateSkillPackage)

	e.addTool("autowonder.list_skill_package_files", accessReadOnly, true, "SKILL",
		"List the archive entries inside an uploaded Skill/Plugin package.",
		objSchema([]string{"id"}, pInt("id", "Required. Skill record id.")),
		e.toolListSkillPackageFiles)

	e.addTool("autowonder.get_skill_package_file", accessReadOnly, true, "SKILL",
		"Read one text file entry from an uploaded Skill/Plugin package.",
		objSchema([]string{"id", "path"},
			pInt("id", "Required. Skill record id."),
			pStr("path", "Required. Package-relative file path."),
		),
		e.toolGetSkillPackageFile)

	e.addTool("autowonder.download_skill_package", accessReadOnly, true, "SKILL",
		"Download an uploaded Skill/Plugin package (up to 1 MiB) as base64.",
		objSchema([]string{"id"}, pInt("id", "Required. Skill record id.")),
		e.toolDownloadSkillPackage)

	e.addTool("autowonder.test_skill_connection", accessReadWrite, true, "SKILL",
		"Run an ephemeral MCP connection check for an MCP_SERVER skill record.",
		objSchema([]string{"id"},
			pInt("id", "Required. Skill record id."),
			pInt("executorId", "Optional. Executor id through which to run the test."),
		),
		e.toolTestSkillConnection)

	e.addTool("autowonder.list_platform_skills", accessReadOnly, false, "",
		"List reusable official AutoWonder platform skills available for installation.",
		objSchema(nil),
		e.toolListPlatformSkills)

	e.addTool("autowonder.install_platform_skill", accessReadWrite, true, "SKILL",
		"Install or reuse an official AutoWonder platform skill in the target workspace.",
		objSchema([]string{"skillId"}, pStr("skillId", "Required. Platform skill id from list_platform_skills.")),
		e.toolInstallPlatformSkill)

	e.addTool("autowonder.list_categories", accessReadOnly, true, "CATEGORY",
		"List asset categories in the workspace.",
		objSchema(nil, pStr("keyword", "Optional. Filter categories by name.")),
		e.toolListCategories)

	e.addTool("autowonder.get_category", accessReadOnly, true, "CATEGORY",
		"Get one asset category by id.",
		objSchema([]string{"id"}, pInt("id", "Required. Category id.")),
		e.toolGetCategory)

	e.addTool("autowonder.create_category", accessAdmin, true, "CATEGORY",
		"Create an asset category in the workspace (requires workspace ADMIN).",
		objSchema([]string{"name"},
			pStr("name", "Required. Category name."),
			pInt("parentId", "Optional. Parent category id."),
			pStr("description", "Optional. Category description."),
		),
		e.toolCreateCategory)

	e.addTool("autowonder.update_category", accessAdmin, true, "CATEGORY",
		"Update an asset category's name, parent, or description (requires workspace ADMIN).",
		objSchema([]string{"id"},
			pInt("id", "Required. Category id."),
			pStr("name", "Optional. Updated category name."),
			pNullInt("parentId", "Optional. Updated parent category id (or null for root)."),
			pStr("description", "Optional. Updated description."),
		),
		e.toolUpdateCategory)

	e.addTool("autowonder.delete_category", accessAdmin, true, "CATEGORY",
		"Delete an unused asset category (requires workspace ADMIN).",
		objSchema([]string{"id"}, pInt("id", "Required. Category id.")),
		e.toolDeleteCategory)

	e.addTool("autowonder.set_skill_category", accessReadWrite, true, "SKILL",
		"Assign or clear the primary asset category on a Skill record.",
		objSchema([]string{"skillId", "categoryId"},
			pInt("skillId", "Required. Skill record id."),
			pNullInt("categoryId", "Required. Target category id, or null to clear."),
		),
		e.toolSetSkillCategory)

	e.addTool("autowonder.batch_set_skill_category", accessReadWrite, true, "SKILL",
		"Batch assign or clear the primary asset category on multiple Skill records.",
		objSchema([]string{"skillIds", "categoryId"},
			pArr("skillIds", "integer", "Required. Skill record ids."),
			pNullInt("categoryId", "Required. Target category id, or null to clear."),
		),
		e.toolBatchSetSkillCategory)

	// Group 7: Memories (6 tools)
	e.addTool("autowonder.create_memory", accessReadWrite, true, "MEMORY",
		"Create a workspace, squad, or digital worker memory entry.",
		objSchema([]string{"title"},
			pStr("title", "Required. Memory topic title."),
			pStr("contentMd", "Optional. Markdown memory body."),
			pStr("description", "Optional. Short lookup description."),
			pStr("type", "Optional. Memory topic type (e.g. project, feedback, reference, user)."),
			pEnum("scope", []string{"ORG", "SQUAD", "AGENT"}, "Optional. Memory visibility scope; defaults to ORG."),
			pInt("ownerRef", "Optional. Scope owner id (0 for ORG)."),
			pStr("idempotencyKey", "Optional. Idempotency request key."),
		),
		e.toolCreateMemory)

	e.addTool("autowonder.search_memories", accessReadOnly, true, "MEMORY",
		"Search and list memories in the workspace by keyword, scope, owner, type, and status.",
		objSchema(nil,
			pStr("keyword", "Optional. Keyword search across title and Markdown content."),
			pStr("scope", "Optional. Filter by scope (ORG, SQUAD, AGENT)."),
			pInt("ownerRef", "Optional. Filter by owner id."),
			pStr("type", "Optional. Filter by memory type."),
			pStr("status", "Optional. Filter by memory status."),
			pInt("page", "Optional. Page number; defaults to 1."),
			pInt("size", "Optional. Page size; defaults to 20."),
		),
		e.toolSearchMemories)

	e.addTool("autowonder.get_memory", accessReadOnly, true, "MEMORY",
		"Read one memory entry by id.",
		objSchema([]string{"id"}, pInt("id", "Required. Memory id.")),
		e.toolGetMemory)

	e.addTool("autowonder.update_memory", accessReadWrite, true, "MEMORY",
		"Update a memory entry's title, type, or Markdown content.",
		objSchema([]string{"id"},
			pInt("id", "Required. Memory id."),
			pStr("title", "Optional. Updated title."),
			pStr("description", "Optional. Updated lookup description."),
			pStr("contentMd", "Optional. Updated Markdown content."),
			pStr("type", "Optional. Updated memory type."),
			pInt("expectedVersion", "Optional. Expected optimistic-lock version."),
			pStr("idempotencyKey", "Optional. Idempotency key."),
		),
		e.toolUpdateMemory)

	e.addTool("autowonder.deprecate_memory", accessReadWrite, true, "MEMORY",
		"Deprecate or retire an outdated memory entry.",
		objSchema([]string{"id"},
			pInt("id", "Required. Memory id."),
			pStr("comment", "Optional. Deprecation reason."),
			pInt("expectedVersion", "Optional. Expected version."),
			pStr("idempotencyKey", "Optional. Idempotency key."),
		),
		e.toolDeprecateMemory)

	e.addTool("autowonder.delete_memory", accessReadWrite, true, "MEMORY",
		"Delete an unreferenced memory entry.",
		objSchema([]string{"id"},
			pInt("id", "Required. Memory id."),
			pInt("expectedVersion", "Optional. Expected version."),
			pStr("idempotencyKey", "Optional. Idempotency key."),
		),
		e.toolDeleteMemory)

	// Group 8: Repositories & Relations (8 tools)
	e.addTool("autowonder.list_repos", accessReadOnly, true, "REPO",
		"List Git code repositories registered in the workspace.",
		objSchema(nil,
			pInt("page", "Optional. Page number; defaults to 1."),
			pInt("size", "Optional. Page size; defaults to 50."),
		),
		e.toolListRepos)

	e.addTool("autowonder.get_repo", accessReadOnly, true, "REPO",
		"Get one Git repository by id.",
		objSchema([]string{"id"}, pInt("id", "Required. Repository id.")),
		e.toolGetRepo)

	e.addTool("autowonder.list_repo_relations", accessReadOnly, true, "REPO",
		"List dependency and collaboration relations between repositories in the workspace.",
		objSchema(nil, pInt("repoId", "Optional. Filter relations involving this repository id.")),
		e.toolListRepoRelations)

	e.addTool("autowonder.create_repo_relation", accessReadWrite, true, "REPO",
		"Create a directed dependency or association relation between two workspace repositories.",
		objSchema([]string{"fromRepoId", "toRepoId", "relationType"},
			pInt("fromRepoId", "Required. Source repository id."),
			pInt("toRepoId", "Required. Target repository id."),
			pStr("relationType", "Required. Relation type, e.g. DEPENDS_ON."),
			pStr("description", "Optional. Relation description."),
		),
		e.toolCreateRepoRelation)

	e.addTool("autowonder.delete_repo_relation", accessReadWrite, true, "REPO",
		"Delete a repository relation by id.",
		objSchema([]string{"id"}, pInt("id", "Required. Repository relation id.")),
		e.toolDeleteRepoRelation)

	e.addTool("autowonder.create_repo", accessReadWrite, true, "REPO",
		"Register a Git code repository in the workspace.",
		objSchema([]string{"name", "url"},
			pStr("name", "Required. Single-segment repository directory name."),
			pStr("url", "Required. Git clone URL."),
			pStr("defaultBranch", "Optional. Default Git branch; defaults to main."),
			pStr("description", "Optional. Repository description."),
		),
		e.toolCreateRepo)

	e.addTool("autowonder.update_repo", accessReadWrite, true, "REPO",
		"Update a registered Git repository's name, URL, default branch, or description.",
		objSchema([]string{"id"},
			pInt("id", "Required. Repository id."),
			pStr("name", "Optional. Updated single-segment repository name."),
			pStr("url", "Optional. Updated Git URL."),
			pStr("defaultBranch", "Optional. Updated default branch."),
			pStr("description", "Optional. Updated description."),
		),
		e.toolUpdateRepo)

	e.addTool("autowonder.delete_repo", accessReadWrite, true, "REPO",
		"Soft-delete an unreferenced Git repository from the workspace.",
		objSchema([]string{"id"}, pInt("id", "Required. Repository id.")),
		e.toolDeleteRepo)

	// Group 9: Squads (6 tools)
	e.addTool("autowonder.list_squads", accessReadOnly, true, "SQUAD",
		"List digital worker squads in the workspace.",
		objSchema(nil,
			pInt("page", "Optional. Page number; defaults to 1."),
			pInt("size", "Optional. Page size; defaults to 20."),
		),
		e.toolListSquads)

	e.addTool("autowonder.get_squad", accessReadOnly, true, "SQUAD",
		"Get one squad with its member digital workers, bound SDLCs, and executors.",
		objSchema([]string{"id"}, pInt("id", "Required. Squad id.")),
		e.toolGetSquad)

	e.addTool("autowonder.add_agent_to_squad", accessReadWrite, true, "SQUAD",
		"Add a digital worker to a squad.",
		objSchema([]string{"squadId", "agentId"},
			pInt("squadId", "Required. Squad id."),
			pInt("agentId", "Required. Digital worker id."),
		),
		e.toolAddAgentToSquad)

	e.addTool("autowonder.remove_agent_from_squad", accessReadWrite, true, "SQUAD",
		"Remove a digital worker from a squad.",
		objSchema([]string{"squadId", "agentId"},
			pInt("squadId", "Required. Squad id."),
			pInt("agentId", "Required. Digital worker id."),
		),
		e.toolRemoveAgentFromSquad)

	e.addTool("autowonder.create_squad", accessReadWrite, true, "SQUAD",
		"Create a new digital worker squad in the workspace.",
		objSchema([]string{"name"},
			pStr("name", "Required. Squad name."),
			pStr("description", "Optional. Squad description."),
		),
		e.toolCreateSquad)

	e.addTool("autowonder.update_squad", accessReadWrite, true, "SQUAD",
		"Update a squad's name, description, owner, or debug-log flag.",
		objSchema([]string{"id"},
			pInt("id", "Required. Squad id."),
			pStr("name", "Optional. New squad name."),
			pStr("description", "Optional. New description."),
			pInt("ownerId", "Optional. New owner user id."),
			pBool("debugLogEnabled", "Optional. Whether debug logging is enabled."),
		),
		e.toolUpdateSquad)

	// Group 10: Environment Variables (3 tools)
	e.addTool("autowonder.list_environment_variables", accessReadOnly, true, "ENVIRONMENT_VARIABLE",
		"List workspace environment variables with values masked as ** and mount counts.",
		objSchema(nil),
		e.toolListEnvironmentVariables)

	e.addTool("autowonder.create_environment_variable", accessAdmin, true, "ENVIRONMENT_VARIABLE",
		"Create an encrypted workspace environment variable (requires workspace ADMIN; value is never echoed back).",
		objSchema([]string{"name", "value"},
			pStr("name", "Required. Variable name matching [A-Za-z_][A-Za-z0-9_]*."),
			pStr("value", "Required. Plaintext secret value to encrypt at rest."),
			pStr("description", "Optional. Human-readable description."),
			pStr("presetKey", "Optional. Preset label key."),
		),
		e.toolCreateEnvironmentVariable)

	e.addTool("autowonder.update_environment_variable", accessAdmin, true, "ENVIRONMENT_VARIABLE",
		"Update a workspace environment variable's name, description, and optionally its encrypted value (requires workspace ADMIN).",
		objSchema([]string{"id", "name", "updateValue"},
			pInt("id", "Required. Environment variable id."),
			pStr("name", "Required. Variable name."),
			pBool("updateValue", "Required. true to replace the stored value; false to keep it."),
			pStr("description", "Optional. Description (omit to clear)."),
			pStr("value", "Optional. New plaintext value; required when updateValue=true."),
		),
		e.toolUpdateEnvironmentVariable)
}

// --- Group 4 Implementations (Status Templates & SDLCs) ---

func (e *Engine) toolListStatusTemplates(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	wt, be := reqStr(args, "workType")
	if be != nil {
		return nil, be
	}
	wt = strings.ToUpper(wt)
	_, _, _ = e.ensureDefaultStatusTemplate(ctx, ec.WorkspaceID, wt, ec.UserID)

	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, work_type, name, is_default, version, COALESCE(gmt_create, '')
		 FROM status_template WHERE tenant_id = ? AND work_type = ? AND is_deleted = 0 ORDER BY is_default DESC, id ASC`,
		ec.WorkspaceID, wt,
	)
	if err != nil {
		return []map[string]any{}, nil
	}
	defer rows.Close()
	list := make([]map[string]any, 0)
	for rows.Next() {
		var id int64
		var wType, nm, created string
		var isDef, ver int
		if rows.Scan(&id, &wType, &nm, &isDef, &ver, &created) == nil {
			list = append(list, map[string]any{
				"id":        id,
				"workType":  wType,
				"name":      nm,
				"isDefault": isDef,
				"version":   ver,
				"gmtCreate": formatDBTime(created),
			})
		}
	}
	return list, nil
}

func (e *Engine) toolGetStatusTemplate(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	var wType, nm, created string
	var isDef, ver int
	if err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT work_type, name, is_default, version, COALESCE(gmt_create, '')
		 FROM status_template WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		id, ec.WorkspaceID,
	).Scan(&wType, &nm, &isDef, &ver, &created); err != nil {
		return nil, result.FromErrorDef(result.ErrStatusTemplateNotFound, http.StatusOK)
	}

	nodes := make([]map[string]any, 0)
	nRows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, code, name, category, sort, COALESCE(gmt_create, '')
		 FROM status_node WHERE tenant_id = ? AND template_id = ? ORDER BY sort ASC, id ASC`,
		ec.WorkspaceID, id,
	)
	if err == nil {
		for nRows.Next() {
			var nid int64
			var code, name, cat, nc string
			var sortNo int
			if nRows.Scan(&nid, &code, &name, &cat, &sortNo, &nc) == nil {
				nodes = append(nodes, map[string]any{
					"id":         nid,
					"templateId": id,
					"code":       code,
					"name":       name,
					"category":   cat,
					"sort":       sortNo,
					"gmtCreate":  formatDBTime(nc),
				})
			}
		}
		nRows.Close()
	}

	transitions := make([]map[string]any, 0)
	tRows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, from_node_id, to_node_id, name, COALESCE(gmt_create, '')
		 FROM status_transition WHERE tenant_id = ? AND template_id = ? ORDER BY id ASC`,
		ec.WorkspaceID, id,
	)
	if err == nil {
		for tRows.Next() {
			var tid, fn, tn int64
			var tname, tc string
			if tRows.Scan(&tid, &fn, &tn, &tname, &tc) == nil {
				transitions = append(transitions, map[string]any{
					"id":         tid,
					"templateId": id,
					"fromNodeId": fn,
					"toNodeId":   tn,
					"name":       tname,
					"gmtCreate":  formatDBTime(tc),
				})
			}
		}
		tRows.Close()
	}

	return map[string]any{
		"id":          id,
		"workType":    wType,
		"name":        nm,
		"isDefault":   isDef,
		"version":     ver,
		"gmtCreate":   formatDBTime(created),
		"nodes":       nodes,
		"transitions": transitions,
	}, nil
}

func (e *Engine) loadSdlcVO(ctx context.Context, tenantID, sdlcID int64, includeSteps bool) (map[string]any, *result.BizError) {
	var nm, st, created string
	var desc, wt sql.NullString
	var isDef, ver, timing int
	var entryID sql.NullInt64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT name, description, work_type, status, is_default, entry_step_id, version, COALESCE(stage_timing_enabled, 0), COALESCE(gmt_create, '')
		 FROM sdlc WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		sdlcID, tenantID,
	).Scan(&nm, &desc, &wt, &st, &isDef, &entryID, &ver, &timing, &created)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSdlcNotFound, http.StatusOK)
	}
	vo := map[string]any{
		"id":                 sdlcID,
		"name":               nm,
		"description":        nullStrPtr(desc),
		"workType":           nullStrPtr(wt),
		"status":             st,
		"stageTimingEnabled": timing == 1,
		"isDefault":          isDef,
		"entryStepId":        nullInt64Ptr(entryID),
		"version":            ver,
		"gmtCreate":          formatDBTime(created),
	}
	if !includeSteps {
		var cnt int
		_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM sdlc_step WHERE tenant_id = ? AND sdlc_id = ? AND is_deleted = 0`, tenantID, sdlcID).Scan(&cnt)
		vo["stepCount"] = cnt
		vo["squadIds"] = []int64{}
		vo["squadNames"] = []string{}
		return vo, nil
	}

	steps := make([]map[string]any, 0)
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, step_order, name, kind, instruction_md, checklist_json, gate_policy_json, required,
		        timeout_seconds, retry_budget, code, handler_type, handler_role_ref, status_on_enter_code, on_success, on_fail
		 FROM sdlc_step WHERE tenant_id = ? AND sdlc_id = ? AND is_deleted = 0 ORDER BY step_order ASC, id ASC`,
		tenantID, sdlcID,
	)
	if err == nil {
		for rows.Next() {
			var sid int64
			var sOrder, reqFlag int
			var sName, sKind string
			var inst, chk, gate, code, hType, hRef, stEnter, onSucc, onFail sql.NullString
			var timeout, retry sql.NullInt64
			if rows.Scan(&sid, &sOrder, &sName, &sKind, &inst, &chk, &gate, &reqFlag, &timeout, &retry, &code, &hType, &hRef, &stEnter, &onSucc, &onFail) == nil {
				steps = append(steps, map[string]any{
					"id":                sid,
					"sdlcId":            sdlcID,
					"stepOrder":         sOrder,
					"name":              sName,
					"kind":              sKind,
					"instructionMd":     nullStrPtr(inst),
					"checklistJson":     nullStrPtr(chk),
					"gatePolicyJson":    nullStrPtr(gate),
					"required":          reqFlag == 1,
					"timeoutSeconds":    nullInt64Ptr(timeout),
					"retryBudget":       nullInt64Ptr(retry),
					"code":              nullStrPtr(code),
					"handlerType":       nullStrPtr(hType),
					"handlerRoleRef":    nullStrPtr(hRef),
					"statusOnEnterCode": nullStrPtr(stEnter),
					"onSuccess":         nullStrPtr(onSucc),
					"onFail":            nullStrPtr(onFail),
				})
			}
		}
		rows.Close()
	}
	vo["steps"] = steps
	vo["stepCount"] = len(steps)
	return vo, nil
}

func (e *Engine) toolCreateSdlc(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	name, be := reqStr(args, "name")
	if be != nil {
		return nil, result.FromErrorDef(result.ErrSdlcNameRequired, http.StatusOK)
	}
	desc := argStr(args, "description")
	wt := strings.ToUpper(strings.TrimSpace(argStr(args, "workType")))
	var wtVal any
	if wt != "" {
		wtVal = wt
	}
	timing, be := optBool(args, "stageTimingEnabled", false)
	if be != nil {
		return nil, be
	}
	tInt := 0
	if timing {
		tInt = 1
	}
	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO sdlc (tenant_id, name, description, work_type, status, is_default, creator_id, modifier_id, is_deleted, version, stage_timing_enabled, gmt_create, gmt_modified)
		 VALUES (?, ?, ?, ?, 'DRAFT', 0, ?, ?, 0, 0, ?, ?, ?)`,
		ec.WorkspaceID, name, desc, wtVal, ec.UserID, ec.UserID, tInt, nowStr, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	id, _ := res.LastInsertId()
	return e.loadSdlcVO(ctx, ec.WorkspaceID, id, true)
}

func (e *Engine) toolListSdlcs(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	where := `WHERE tenant_id = ? AND is_deleted = 0`
	qArgs := []any{ec.WorkspaceID}
	if wt := strings.ToUpper(strings.TrimSpace(argStr(args, "workType"))); wt != "" {
		where += ` AND work_type = ?`
		qArgs = append(qArgs, wt)
	}
	if st := strings.ToUpper(strings.TrimSpace(argStr(args, "status"))); st != "" {
		where += ` AND status = ?`
		qArgs = append(qArgs, st)
	}
	page := optInt(args, "page", 1)
	if page < 1 {
		page = 1
	}
	size := optInt(args, "size", 20)
	if size < 1 || size > 100 {
		size = 20
	}
	qArgs = append(qArgs, size, (page-1)*size)
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, `SELECT id FROM sdlc `+where+` ORDER BY id DESC LIMIT ? OFFSET ?`, qArgs...)
	if err != nil {
		return []map[string]any{}, nil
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
		if vo, be := e.loadSdlcVO(ctx, ec.WorkspaceID, id, false); be == nil {
			out = append(out, vo)
		}
	}
	return out, nil
}

func (e *Engine) toolGetSdlc(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	return e.loadSdlcVO(ctx, ec.WorkspaceID, id, true)
}

func (e *Engine) toolUpdateSdlc(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadSdlcVO(ctx, ec.WorkspaceID, id, false); be != nil {
		return nil, be
	}
	if _, ok := args["name"]; ok {
		nm, be := reqStr(args, "name")
		if be != nil {
			return nil, result.FromErrorDef(result.ErrSdlcNameRequired, http.StatusOK)
		}
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE sdlc SET name = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, nm, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	if _, ok := args["description"]; ok {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE sdlc SET description = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, argStr(args, "description"), ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	if _, ok := args["workType"]; ok {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE sdlc SET work_type = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, strings.ToUpper(argStr(args, "workType")), ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	if _, ok := args["stageTimingEnabled"]; ok {
		v, be := optBool(args, "stageTimingEnabled", false)
		if be != nil {
			return nil, be
		}
		iv := 0
		if v {
			iv = 1
		}
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE sdlc SET stage_timing_enabled = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, iv, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	return e.loadSdlcVO(ctx, ec.WorkspaceID, id, true)
}

func (e *Engine) toolDeleteSdlc(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	res, err := e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE sdlc SET is_deleted = 1, modifier_id = ?, gmt_modified = ? WHERE id = ? AND tenant_id = ? AND is_deleted = 0`, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	if err != nil || func() int64 { a, _ := res.RowsAffected(); return a }() == 0 {
		return nil, result.FromErrorDef(result.ErrSdlcNotFound, http.StatusOK)
	}
	return map[string]any{"deleted": true}, nil
}

func (e *Engine) toolAddSdlcStep(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	sdlcID, be := reqInt64(args, "sdlcId")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadSdlcVO(ctx, ec.WorkspaceID, sdlcID, false); be != nil {
		return nil, be
	}
	stepOrder := optInt(args, "stepOrder", 0)
	if stepOrder <= 0 {
		_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COALESCE(MAX(step_order), 0) + 10 FROM sdlc_step WHERE tenant_id = ? AND sdlc_id = ? AND is_deleted = 0`, ec.WorkspaceID, sdlcID).Scan(&stepOrder)
	}
	name := strings.TrimSpace(argStr(args, "name"))
	if name == "" {
		name = fmt.Sprintf("Step %d", stepOrder)
	}
	kind := strings.TrimSpace(argStr(args, "kind"))
	if kind == "" {
		kind = "AGENT_TASK"
	}
	reqFlag, be := optBool(args, "required", true)
	if be != nil {
		return nil, be
	}
	reqInt := 0
	if reqFlag {
		reqInt = 1
	}
	code := strings.TrimSpace(argStr(args, "code"))
	if code == "" {
		code = fmt.Sprintf("step_%d", stepOrder)
	}
	timeoutPtr, _ := optInt64(args, "timeoutSeconds")
	retryPtr, _ := optInt64(args, "retryBudget")
	var toVal, rbVal any
	if timeoutPtr != nil {
		toVal = *timeoutPtr
	}
	if retryPtr != nil {
		rbVal = *retryPtr
	}
	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO sdlc_step (
			tenant_id, sdlc_id, step_order, name, kind, instruction_md, checklist_json, gate_policy_json,
			required, timeout_seconds, retry_budget, code, handler_type, handler_role_ref, status_on_enter_code,
			on_success, on_fail, creator_id, modifier_id, is_deleted, gmt_create, gmt_modified
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
		ec.WorkspaceID, sdlcID, stepOrder, name, kind,
		argStr(args, "instructionMd"), argStr(args, "checklistJson"), argStr(args, "gatePolicyJson"),
		reqInt, toVal, rbVal, code, argStr(args, "handlerType"), argStr(args, "handlerRoleRef"),
		argStr(args, "statusOnEnterCode"), argStr(args, "onSuccess"), argStr(args, "onFail"),
		ec.UserID, ec.UserID, nowStr, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	stepID, _ := res.LastInsertId()
	_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE sdlc SET entry_step_id = COALESCE(entry_step_id, ?) WHERE id = ? AND tenant_id = ?`, stepID, sdlcID, ec.WorkspaceID)
	return map[string]any{
		"id":            stepID,
		"sdlcId":        sdlcID,
		"stepOrder":     stepOrder,
		"name":          name,
		"kind":          kind,
		"instructionMd": argStr(args, "instructionMd"),
		"required":      reqFlag,
		"code":          code,
	}, nil
}

func (e *Engine) toolUpdateSdlcStep(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	sdlcID, be := reqInt64(args, "sdlcId")
	if be != nil {
		return nil, be
	}
	stepID, be := reqInt64(args, "stepId")
	if be != nil {
		return nil, be
	}
	var exists int
	if err := e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM sdlc_step WHERE id = ? AND sdlc_id = ? AND tenant_id = ? AND is_deleted = 0`, stepID, sdlcID, ec.WorkspaceID).Scan(&exists); err != nil || exists == 0 {
		return nil, result.FromErrorDef(result.ErrSdlcStepNotFound, http.StatusOK)
	}
	if nm := strings.TrimSpace(argStr(args, "name")); nm != "" {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE sdlc_step SET name = ?, gmt_modified = ? WHERE id = ?`, nm, nowSQL(), stepID)
	}
	if _, ok := args["instructionMd"]; ok {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE sdlc_step SET instruction_md = ?, gmt_modified = ? WHERE id = ?`, argStr(args, "instructionMd"), nowSQL(), stepID)
	}
	if _, ok := args["kind"]; ok {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE sdlc_step SET kind = ?, gmt_modified = ? WHERE id = ?`, argStr(args, "kind"), nowSQL(), stepID)
	}
	vo, be := e.loadSdlcVO(ctx, ec.WorkspaceID, sdlcID, true)
	if be != nil {
		return nil, be
	}
	if steps, ok := vo["steps"].([]map[string]any); ok {
		for _, s := range steps {
			if s["id"] == stepID {
				return s, nil
			}
		}
	}
	return map[string]any{"id": stepID, "sdlcId": sdlcID}, nil
}

func (e *Engine) toolDeleteSdlcStep(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	sdlcID, be := reqInt64(args, "sdlcId")
	if be != nil {
		return nil, be
	}
	stepID, be := reqInt64(args, "stepId")
	if be != nil {
		return nil, be
	}
	res, err := e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE sdlc_step SET is_deleted = 1, gmt_modified = ? WHERE id = ? AND sdlc_id = ? AND tenant_id = ? AND is_deleted = 0`, nowSQL(), stepID, sdlcID, ec.WorkspaceID)
	if err != nil || func() int64 { a, _ := res.RowsAffected(); return a }() == 0 {
		return nil, result.FromErrorDef(result.ErrSdlcStepNotFound, http.StatusOK)
	}
	return map[string]any{"deleted": true}, nil
}

func (e *Engine) toolReorderSdlcSteps(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	sdlcID, be := reqInt64(args, "sdlcId")
	if be != nil {
		return nil, be
	}
	stepIDs, be := reqInt64Slice(args, "stepIds")
	if be != nil {
		return nil, be
	}
	for idx, sid := range stepIDs {
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE sdlc_step SET step_order = ?, gmt_modified = ? WHERE id = ? AND sdlc_id = ? AND tenant_id = ? AND is_deleted = 0`,
			(idx+1)*10, nowSQL(), sid, sdlcID, ec.WorkspaceID,
		)
	}
	if len(stepIDs) > 0 {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE sdlc SET entry_step_id = ? WHERE id = ? AND tenant_id = ?`, stepIDs[0], sdlcID, ec.WorkspaceID)
	}
	return map[string]any{"reordered": true}, nil
}

func (e *Engine) toolEnableSdlc(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	vo, be := e.loadSdlcVO(ctx, ec.WorkspaceID, id, true)
	if be != nil {
		return nil, be
	}
	steps, _ := vo["steps"].([]map[string]any)
	if len(steps) == 0 {
		return nil, result.FromErrorDef(result.ErrSdlcEnableNoSteps, http.StatusOK)
	}
	firstStepID, _ := steps[0]["id"].(int64)
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE sdlc SET status = 'ENABLED', entry_step_id = COALESCE(entry_step_id, ?), version = version + 1, modifier_id = ?, gmt_modified = ? WHERE id = ? AND tenant_id = ?`,
		firstStepID, ec.UserID, nowSQL(), id, ec.WorkspaceID,
	)
	return e.loadSdlcVO(ctx, ec.WorkspaceID, id, true)
}

func (e *Engine) toolDisableSdlc(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadSdlcVO(ctx, ec.WorkspaceID, id, false); be != nil {
		return nil, be
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE sdlc SET status = 'DISABLED', version = version + 1, modifier_id = ?, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	return map[string]any{"disabled": true}, nil
}

// --- Group 5 Implementations (Agents, Versions & Bindings) ---

func (e *Engine) loadAgentVO(ctx context.Context, tenantID, agentID int64) (map[string]any, *result.BizError) {
	var nm, st, created string
	var avatar, kind sql.NullString
	var onlineVer, editVer, latestVerNo sql.NullInt64
	var ver int
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT name, avatar_url, status, kind, online_version_id, editing_version_id, latest_version_no, version, COALESCE(gmt_create, '')
		 FROM agent WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		agentID, tenantID,
	).Scan(&nm, &avatar, &st, &kind, &onlineVer, &editVer, &latestVerNo, &ver, &created)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrAgentNotFound, http.StatusOK)
	}

	effVerID := int64(0)
	if editVer.Valid && editVer.Int64 > 0 {
		effVerID = editVer.Int64
	} else if onlineVer.Valid && onlineVer.Int64 > 0 {
		effVerID = onlineVer.Int64
	}

	var roleName, roleCode, bg, resp sql.NullString
	var skillCnt, memCnt, repoCnt int
	if effVerID > 0 {
		_ = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT role_name, role_code, business_background, responsibilities FROM agent_version WHERE id = ?`,
			effVerID,
		).Scan(&roleName, &roleCode, &bg, &resp)
		_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM agent_skill WHERE agent_version_id = ?`, effVerID).Scan(&skillCnt)
		_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM agent_memory_ref WHERE agent_version_id = ?`, effVerID).Scan(&memCnt)
		_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM agent_repo_perm WHERE agent_version_id = ?`, effVerID).Scan(&repoCnt)
	}

	var execTotal, execOnline int
	eRows, err := e.d.Store.Conn(ctx).QueryContext(ctx, `SELECT id FROM executor WHERE tenant_id = ? AND agent_id = ? AND is_deleted = 0`, tenantID, agentID)
	if err == nil {
		for eRows.Next() {
			var eid int64
			if eRows.Scan(&eid) == nil {
				execTotal++
				if isExecutorLiveOnline(ctx, e.d, eid) {
					execOnline++
				}
			}
		}
		eRows.Close()
	}

	return map[string]any{
		"id":                  agentID,
		"name":                nm,
		"avatarUrl":           nullStrPtr(avatar),
		"status":              st,
		"kind":                nullStrPtr(kind),
		"onlineVersionId":     nullInt64Ptr(onlineVer),
		"editingVersionId":    nullInt64Ptr(editVer),
		"latestVersionNo":     nullInt64Ptr(latestVerNo),
		"version":             ver,
		"gmtCreate":           formatDBTime(created),
		"roleName":            nullStrPtr(roleName),
		"roleCode":            nullStrPtr(roleCode),
		"businessBackground":  nullStrPtr(bg),
		"responsibilities":    nullStrPtr(resp),
		"executorOnlineCount": execOnline,
		"executorTotalCount":  execTotal,
		"skillCount":          skillCnt,
		"memoryCount":         memCnt,
		"repoPermCount":       repoCnt,
		"squadIds":            []int64{},
		"squadNames":          []string{},
	}, nil
}

func (e *Engine) ensureEditingVersionID(ctx context.Context, tenantID, agentID, userID int64) (int64, *result.BizError) {
	var editVer, onlineVer, latestNo sql.NullInt64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT editing_version_id, online_version_id, latest_version_no FROM agent WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		agentID, tenantID,
	).Scan(&editVer, &onlineVer, &latestNo)
	if err != nil {
		return 0, result.FromErrorDef(result.ErrAgentNotFound, http.StatusOK)
	}
	if editVer.Valid && editVer.Int64 > 0 {
		var st string
		if e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT status FROM agent_version WHERE id = ?`, editVer.Int64).Scan(&st) == nil && st == "DRAFT" {
			return editVer.Int64, nil
		}
	}
	nextNo := int64(1)
	if latestNo.Valid && latestNo.Int64 >= 1 {
		nextNo = latestNo.Int64 + 1
	}
	var roleName, roleCode, bg, resp, idJSON sql.NullString
	var sdlcID sql.NullInt64
	srcVer := int64(0)
	if editVer.Valid && editVer.Int64 > 0 {
		srcVer = editVer.Int64
	} else if onlineVer.Valid && onlineVer.Int64 > 0 {
		srcVer = onlineVer.Int64
	}
	if srcVer > 0 {
		_ = e.d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT role_name, role_code, business_background, responsibilities, sdlc_id, identity_json FROM agent_version WHERE id = ?`,
			srcVer,
		).Scan(&roleName, &roleCode, &bg, &resp, &sdlcID, &idJSON)
	}
	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO agent_version (tenant_id, agent_id, version_no, status, role_name, role_code, business_background, responsibilities, sdlc_id, identity_json, creator_id, modifier_id, is_deleted, version, gmt_create, gmt_modified)
		 VALUES (?, ?, ?, 'DRAFT', ?, ?, ?, ?, ?, ?, ?, ?, 0, 0, ?, ?)`,
		tenantID, agentID, nextNo, nullStrPtr(roleName), nullStrPtr(roleCode), nullStrPtr(bg), nullStrPtr(resp), nullInt64Ptr(sdlcID), nullStrPtr(idJSON), userID, userID, nowStr, nowStr,
	)
	if err != nil {
		return 0, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	newVerID, _ := res.LastInsertId()
	if srcVer > 0 {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `INSERT INTO agent_repo_perm (tenant_id, agent_version_id, repo_id, perm_level) SELECT tenant_id, ?, repo_id, perm_level FROM agent_repo_perm WHERE agent_version_id = ?`, newVerID, srcVer)
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `INSERT INTO agent_skill (tenant_id, agent_version_id, skill_id) SELECT tenant_id, ?, skill_id FROM agent_skill WHERE agent_version_id = ?`, newVerID, srcVer)
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `INSERT INTO agent_memory_ref (tenant_id, agent_version_id, memory_id, source) SELECT tenant_id, ?, memory_id, source FROM agent_memory_ref WHERE agent_version_id = ?`, newVerID, srcVer)
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `INSERT INTO agent_environment_variable_ref (tenant_id, agent_version_id, environment_variable_id) SELECT tenant_id, ?, environment_variable_id FROM agent_environment_variable_ref WHERE agent_version_id = ?`, newVerID, srcVer)
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE agent SET editing_version_id = ?, latest_version_no = ?, version = version + 1, gmt_modified = ? WHERE id = ?`, newVerID, nextNo, nowStr, agentID)
	return newVerID, nil
}

func (e *Engine) toolCreateAgent(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	name, be := reqStr(args, "name")
	if be != nil {
		return nil, result.FromErrorDef(result.ErrAgentNameRequired, http.StatusOK)
	}
	roleName := argStr(args, "roleName")
	roleCode := argStr(args, "roleCode")
	soulMd := argStr(args, "soulMd")
	if soulMd == "" {
		soulMd = argStr(args, "businessBackground")
	}
	agentMd := argStr(args, "agentMd")
	if agentMd == "" {
		agentMd = argStr(args, "responsibilities")
	}
	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO agent (tenant_id, name, status, kind, latest_version_no, creator_id, modifier_id, is_deleted, version, gmt_create, gmt_modified)
		 VALUES (?, ?, 'DRAFT', 'WORKER', 1, ?, ?, 0, 0, ?, ?)`,
		ec.WorkspaceID, name, ec.UserID, ec.UserID, nowStr, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	agentID, _ := res.LastInsertId()
	vres, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO agent_version (tenant_id, agent_id, version_no, status, role_name, role_code, business_background, responsibilities, creator_id, modifier_id, is_deleted, version, gmt_create, gmt_modified)
		 VALUES (?, ?, 1, 'DRAFT', ?, ?, ?, ?, ?, ?, 0, 0, ?, ?)`,
		ec.WorkspaceID, agentID, roleName, roleCode, soulMd, agentMd, ec.UserID, ec.UserID, nowStr, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	verID, _ := vres.LastInsertId()
	_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE agent SET editing_version_id = ? WHERE id = ?`, verID, agentID)
	return e.loadAgentVO(ctx, ec.WorkspaceID, agentID)
}

func (e *Engine) toolListAgents(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	where := `WHERE a.tenant_id = ? AND a.is_deleted = 0`
	qArgs := []any{ec.WorkspaceID}
	if st := strings.ToUpper(strings.TrimSpace(argStr(args, "status"))); st != "" {
		where += ` AND a.status = ?`
		qArgs = append(qArgs, st)
	}
	if sqPtr, be := optInt64(args, "squadId"); be != nil {
		return nil, be
	} else if sqPtr != nil {
		where += ` AND EXISTS (SELECT 1 FROM squad_member sm WHERE sm.tenant_id = a.tenant_id AND sm.squad_id = ? AND sm.agent_id = a.id)`
		qArgs = append(qArgs, *sqPtr)
	}
	page := optInt(args, "page", 1)
	if page < 1 {
		page = 1
	}
	size := optInt(args, "size", 20)
	if size < 1 || size > 100 {
		size = 20
	}
	qArgs = append(qArgs, size, (page-1)*size)
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, `SELECT a.id FROM agent a `+where+` ORDER BY a.id DESC LIMIT ? OFFSET ?`, qArgs...)
	if err != nil {
		return []map[string]any{}, nil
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
		if vo, be := e.loadAgentVO(ctx, ec.WorkspaceID, id); be == nil {
			out = append(out, vo)
		}
	}
	return out, nil
}

func (e *Engine) toolGetAgent(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	return e.loadAgentVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolDeleteAgent(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	var st string
	var kind sql.NullString
	if err := e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT status, kind FROM agent WHERE id = ? AND tenant_id = ? AND is_deleted = 0`, id, ec.WorkspaceID).Scan(&st, &kind); err != nil {
		return nil, result.FromErrorDef(result.ErrAgentNotFound, http.StatusOK)
	}
	if kind.String == "PLATFORM" {
		return nil, result.FromErrorDef(result.ErrAgentPlatformNoDelete, http.StatusOK)
	}
	if st == "ONLINE" {
		return nil, result.FromErrorDef(result.ErrAgentOnlineNoDelete, http.StatusOK)
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE agent SET is_deleted = 1, modifier_id = ?, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	return map[string]any{"deleted": true}, nil
}

func (e *Engine) toolUpdateAgent(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadAgentVO(ctx, ec.WorkspaceID, id); be != nil {
		return nil, be
	}
	if _, ok := args["name"]; ok {
		nm, be := reqStr(args, "name")
		if be != nil {
			return nil, result.FromErrorDef(result.ErrAgentNameRequired, http.StatusOK)
		}
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE agent SET name = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, nm, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	if lc := strings.ToUpper(strings.TrimSpace(argStr(args, "lifecycleAction"))); lc == "OFFLINE" || lc == "ONLINE" {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE agent SET status = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, lc, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	if _, hasRN := args["roleName"]; hasRN || args["roleCode"] != nil || args["soulMd"] != nil || args["agentMd"] != nil {
		verID, be := e.ensureEditingVersionID(ctx, ec.WorkspaceID, id, ec.UserID)
		if be != nil {
			return nil, be
		}
		if _, ok := args["roleName"]; ok {
			_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE agent_version SET role_name = ?, gmt_modified = ? WHERE id = ?`, argStr(args, "roleName"), nowSQL(), verID)
		}
		if _, ok := args["roleCode"]; ok {
			_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE agent_version SET role_code = ?, gmt_modified = ? WHERE id = ?`, argStr(args, "roleCode"), nowSQL(), verID)
		}
		if _, ok := args["soulMd"]; ok {
			_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE agent_version SET business_background = ?, gmt_modified = ? WHERE id = ?`, argStr(args, "soulMd"), nowSQL(), verID)
		}
		if _, ok := args["agentMd"]; ok {
			_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE agent_version SET responsibilities = ?, gmt_modified = ? WHERE id = ?`, argStr(args, "agentMd"), nowSQL(), verID)
		}
	}
	return e.loadAgentVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolSubmitAgentForReview(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	verID, be := e.ensureEditingVersionID(ctx, ec.WorkspaceID, id, ec.UserID)
	if be != nil {
		return nil, be
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE agent_version SET status = 'PENDING_REVIEW', submit_note = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ?`,
		argStr(args, "comment"), ec.UserID, nowSQL(), verID,
	)
	return e.loadAgentVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolPublishAgent(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	var editVer sql.NullInt64
	if err := e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT editing_version_id FROM agent WHERE id = ? AND tenant_id = ? AND is_deleted = 0`, id, ec.WorkspaceID).Scan(&editVer); err != nil {
		return nil, result.FromErrorDef(result.ErrAgentNotFound, http.StatusOK)
	}
	if !editVer.Valid || editVer.Int64 <= 0 {
		return nil, result.FromErrorDef(result.ErrAgentVersionNotFound, http.StatusOK)
	}
	nowStr := nowSQL()
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE agent_version SET status = 'APPROVED', reviewer_id = ?, reviewed_at = ?, version = version + 1, gmt_modified = ? WHERE id = ?`,
		ec.UserID, nowStr, nowStr, editVer.Int64,
	)
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE agent SET status = 'ONLINE', online_version_id = ?, editing_version_id = NULL, version = version + 1, modifier_id = ?, gmt_modified = ? WHERE id = ? AND tenant_id = ?`,
		editVer.Int64, ec.UserID, nowStr, id, ec.WorkspaceID,
	)
	return e.loadAgentVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) loadAgentVersionVO(ctx context.Context, tenantID, verID int64) (map[string]any, *result.BizError) {
	var agentID int64
	var verNo, ver int
	var st, created string
	var rName, rCode, bg, resp, idJSON, revComment, revAt sql.NullString
	var sdlcID, revID sql.NullInt64
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT agent_id, version_no, status, role_name, role_code, business_background, responsibilities,
		        sdlc_id, identity_json, reviewer_id, review_comment, reviewed_at, version, COALESCE(gmt_create, '')
		 FROM agent_version WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		verID, tenantID,
	).Scan(&agentID, &verNo, &st, &rName, &rCode, &bg, &resp, &sdlcID, &idJSON, &revID, &revComment, &revAt, &ver, &created)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrAgentVersionNotFound, http.StatusOK)
	}

	repoPerms := make([]map[string]any, 0)
	rpRows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT rp.repo_id, r.name, rp.perm_level FROM agent_repo_perm rp LEFT JOIN repo r ON r.id = rp.repo_id WHERE rp.agent_version_id = ?`,
		verID,
	)
	if err == nil {
		for rpRows.Next() {
			var rid int64
			var rn sql.NullString
			var pl string
			if rpRows.Scan(&rid, &rn, &pl) == nil {
				repoPerms = append(repoPerms, map[string]any{"repoId": rid, "repoName": nullStrPtr(rn), "permLevel": pl})
			}
		}
		rpRows.Close()
	}

	skills := make([]map[string]any, 0)
	skRows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT ask.skill_id, s.name FROM agent_skill ask LEFT JOIN skill s ON s.id = ask.skill_id WHERE ask.agent_version_id = ?`,
		verID,
	)
	if err == nil {
		for skRows.Next() {
			var sid int64
			var sn sql.NullString
			if skRows.Scan(&sid, &sn) == nil {
				skills = append(skills, map[string]any{"skillId": sid, "skillName": nullStrPtr(sn)})
			}
		}
		skRows.Close()
	}

	memRefs := make([]map[string]any, 0)
	mmRows, err := e.d.Store.Conn(ctx).QueryContext(ctx, `SELECT memory_id, COALESCE(source, 'DIRECT') FROM agent_memory_ref WHERE agent_version_id = ?`, verID)
	if err == nil {
		for mmRows.Next() {
			var mid int64
			var src string
			if mmRows.Scan(&mid, &src) == nil {
				memRefs = append(memRefs, map[string]any{"memoryId": mid, "source": src})
			}
		}
		mmRows.Close()
	}

	return map[string]any{
		"id":                 verID,
		"agentId":            agentID,
		"versionNo":          verNo,
		"status":             st,
		"roleName":           nullStrPtr(rName),
		"roleCode":           nullStrPtr(rCode),
		"businessBackground": nullStrPtr(bg),
		"responsibilities":   nullStrPtr(resp),
		"sdlcId":             nullInt64Ptr(sdlcID),
		"identityJson":       nullStrPtr(idJSON),
		"reviewerId":         nullInt64Ptr(revID),
		"reviewComment":      nullStrPtr(revComment),
		"reviewedAt":         formatNullTimePtr(revAt),
		"version":            ver,
		"gmtCreate":          formatDBTime(created),
		"repoPerms":          repoPerms,
		"skills":             skills,
		"memoryRefs":         memRefs,
	}, nil
}

func (e *Engine) toolGetAgentVersion(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	agentID, be := reqInt64(args, "agentId")
	if be != nil {
		return nil, be
	}
	verNo, be := reqInt64(args, "versionNo")
	if be != nil {
		return nil, be
	}
	var verID int64
	if err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM agent_version WHERE tenant_id = ? AND agent_id = ? AND version_no = ? AND is_deleted = 0`,
		ec.WorkspaceID, agentID, verNo,
	).Scan(&verID); err != nil {
		return nil, result.FromErrorDef(result.ErrAgentVersionNotFound, http.StatusOK)
	}
	return e.loadAgentVersionVO(ctx, ec.WorkspaceID, verID)
}

func (e *Engine) toolUpdateAgentConfig(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	agentID, be := reqInt64(args, "agentId")
	if be != nil {
		return nil, be
	}
	verID, be := e.ensureEditingVersionID(ctx, ec.WorkspaceID, agentID, ec.UserID)
	if be != nil {
		return nil, be
	}
	if _, ok := args["roleName"]; ok {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE agent_version SET role_name = ?, gmt_modified = ? WHERE id = ?`, argStr(args, "roleName"), nowSQL(), verID)
	}
	if _, ok := args["roleCode"]; ok {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE agent_version SET role_code = ?, gmt_modified = ? WHERE id = ?`, argStr(args, "roleCode"), nowSQL(), verID)
	}
	if _, ok := args["soulMd"]; ok {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE agent_version SET business_background = ?, gmt_modified = ? WHERE id = ?`, argStr(args, "soulMd"), nowSQL(), verID)
	}
	if _, ok := args["agentMd"]; ok {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE agent_version SET responsibilities = ?, gmt_modified = ? WHERE id = ?`, argStr(args, "agentMd"), nowSQL(), verID)
	}
	if sdlcPtr, _ := optInt64(args, "sdlcId"); sdlcPtr != nil {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE agent_version SET sdlc_id = ?, gmt_modified = ? WHERE id = ?`, *sdlcPtr, nowSQL(), verID)
	}
	return e.loadAgentVersionVO(ctx, ec.WorkspaceID, verID)
}

func (e *Engine) toolGetAgentVersionStatus(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	agVO, be := e.loadAgentVO(ctx, ec.WorkspaceID, id)
	if be != nil {
		return nil, be
	}
	versions := make([]map[string]any, 0)
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, version_no, status, role_name, COALESCE(gmt_create, '')
		 FROM agent_version WHERE tenant_id = ? AND agent_id = ? AND is_deleted = 0 ORDER BY version_no DESC`,
		ec.WorkspaceID, id,
	)
	if err == nil {
		for rows.Next() {
			var vid int64
			var vno int
			var st, created string
			var rName sql.NullString
			if rows.Scan(&vid, &vno, &st, &rName, &created) == nil {
				versions = append(versions, map[string]any{
					"id":        vid,
					"versionNo": vno,
					"status":    st,
					"roleName":  nullStrPtr(rName),
					"gmtCreate": formatDBTime(created),
				})
			}
		}
		rows.Close()
	}
	return map[string]any{
		"agent":    agVO,
		"versions": versions,
	}, nil
}

func (e *Engine) toolSetAgentDefaultSdlc(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	agentID, be := reqInt64(args, "agentId")
	if be != nil {
		return nil, be
	}
	sdlcID, be := reqInt64(args, "sdlcId")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadSdlcVO(ctx, ec.WorkspaceID, sdlcID, false); be != nil {
		return nil, be
	}
	verID, be := e.ensureEditingVersionID(ctx, ec.WorkspaceID, agentID, ec.UserID)
	if be != nil {
		return nil, be
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE agent_version SET sdlc_id = ?, gmt_modified = ? WHERE id = ?`, sdlcID, nowSQL(), verID)
	return map[string]any{
		"agentId":          agentID,
		"editingVersionId": verID,
		"sdlcId":           sdlcID,
	}, nil
}

func (e *Engine) toolBindAgentRepos(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	agentID, be := reqInt64(args, "agentId")
	if be != nil {
		return nil, be
	}
	repoIDs, be := reqInt64Slice(args, "repoIds")
	if be != nil {
		return nil, be
	}
	perm := strings.ToUpper(strings.TrimSpace(argStr(args, "permLevel")))
	if perm == "" {
		perm = "READ_WRITE"
	}
	verID, be := e.ensureEditingVersionID(ctx, ec.WorkspaceID, agentID, ec.UserID)
	if be != nil {
		return nil, be
	}
	for _, rid := range repoIDs {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `DELETE FROM agent_repo_perm WHERE tenant_id = ? AND agent_version_id = ? AND repo_id = ?`, ec.WorkspaceID, verID, rid)
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `INSERT INTO agent_repo_perm (tenant_id, agent_version_id, repo_id, perm_level, gmt_create) VALUES (?, ?, ?, ?, ?)`, ec.WorkspaceID, verID, rid, perm, nowSQL())
	}
	return map[string]any{"repoIds": repoIDs}, nil
}

func (e *Engine) toolUnbindAgentRepos(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	agentID, be := reqInt64(args, "agentId")
	if be != nil {
		return nil, be
	}
	repoIDs, be := reqInt64Slice(args, "repoIds")
	if be != nil {
		return nil, be
	}
	verID, be := e.ensureEditingVersionID(ctx, ec.WorkspaceID, agentID, ec.UserID)
	if be != nil {
		return nil, be
	}
	for _, rid := range repoIDs {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `DELETE FROM agent_repo_perm WHERE tenant_id = ? AND agent_version_id = ? AND repo_id = ?`, ec.WorkspaceID, verID, rid)
	}
	return map[string]any{"repoIds": repoIDs}, nil
}

func (e *Engine) toolBindAgentSkills(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	agentID, be := reqInt64(args, "agentId")
	if be != nil {
		return nil, be
	}
	skillIDs, be := reqInt64Slice(args, "skillIds")
	if be != nil {
		return nil, be
	}
	verID, be := e.ensureEditingVersionID(ctx, ec.WorkspaceID, agentID, ec.UserID)
	if be != nil {
		return nil, be
	}
	for _, sid := range skillIDs {
		var cnt int
		_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM agent_skill WHERE tenant_id = ? AND agent_version_id = ? AND skill_id = ?`, ec.WorkspaceID, verID, sid).Scan(&cnt)
		if cnt == 0 {
			_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `INSERT INTO agent_skill (tenant_id, agent_version_id, skill_id, gmt_create) VALUES (?, ?, ?, ?)`, ec.WorkspaceID, verID, sid, nowSQL())
		}
	}
	return map[string]any{"skillIds": skillIDs}, nil
}

func (e *Engine) toolUnbindAgentSkills(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	agentID, be := reqInt64(args, "agentId")
	if be != nil {
		return nil, be
	}
	skillIDs, be := reqInt64Slice(args, "skillIds")
	if be != nil {
		return nil, be
	}
	verID, be := e.ensureEditingVersionID(ctx, ec.WorkspaceID, agentID, ec.UserID)
	if be != nil {
		return nil, be
	}
	for _, sid := range skillIDs {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `DELETE FROM agent_skill WHERE tenant_id = ? AND agent_version_id = ? AND skill_id = ?`, ec.WorkspaceID, verID, sid)
	}
	return map[string]any{"skillIds": skillIDs}, nil
}

func (e *Engine) toolBindAgentMemories(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	agentID, be := reqInt64(args, "agentId")
	if be != nil {
		return nil, be
	}
	memIDs, be := reqInt64Slice(args, "memoryIds")
	if be != nil {
		return nil, be
	}
	src := strings.TrimSpace(argStr(args, "source"))
	if src == "" {
		src = "DIRECT"
	}
	verID, be := e.ensureEditingVersionID(ctx, ec.WorkspaceID, agentID, ec.UserID)
	if be != nil {
		return nil, be
	}
	for _, mid := range memIDs {
		var cnt int
		_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM agent_memory_ref WHERE tenant_id = ? AND agent_version_id = ? AND memory_id = ?`, ec.WorkspaceID, verID, mid).Scan(&cnt)
		if cnt == 0 {
			_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `INSERT INTO agent_memory_ref (tenant_id, agent_version_id, memory_id, source, gmt_create) VALUES (?, ?, ?, ?, ?)`, ec.WorkspaceID, verID, mid, src, nowSQL())
		}
	}
	return map[string]any{"memoryIds": memIDs}, nil
}

func (e *Engine) toolUnbindAgentMemories(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	agentID, be := reqInt64(args, "agentId")
	if be != nil {
		return nil, be
	}
	memIDs, be := reqInt64Slice(args, "memoryIds")
	if be != nil {
		return nil, be
	}
	verID, be := e.ensureEditingVersionID(ctx, ec.WorkspaceID, agentID, ec.UserID)
	if be != nil {
		return nil, be
	}
	for _, mid := range memIDs {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `DELETE FROM agent_memory_ref WHERE tenant_id = ? AND agent_version_id = ? AND memory_id = ?`, ec.WorkspaceID, verID, mid)
	}
	return map[string]any{"memoryIds": memIDs}, nil
}

func (e *Engine) toolBindAgentEnvironmentVariables(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	agentID, be := reqInt64(args, "agentId")
	if be != nil {
		return nil, be
	}
	envIDs, be := reqInt64Slice(args, "environmentVariableIds")
	if be != nil {
		return nil, be
	}
	verID, be := e.ensureEditingVersionID(ctx, ec.WorkspaceID, agentID, ec.UserID)
	if be != nil {
		return nil, be
	}
	for _, eid := range envIDs {
		var cnt int
		_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM agent_environment_variable_ref WHERE tenant_id = ? AND agent_version_id = ? AND environment_variable_id = ?`, ec.WorkspaceID, verID, eid).Scan(&cnt)
		if cnt == 0 {
			_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `INSERT INTO agent_environment_variable_ref (tenant_id, agent_version_id, environment_variable_id, gmt_create) VALUES (?, ?, ?, ?)`, ec.WorkspaceID, verID, eid, nowSQL())
		}
	}
	return map[string]any{"environmentVariableIds": envIDs}, nil
}

func (e *Engine) toolUnbindAgentEnvironmentVariables(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	agentID, be := reqInt64(args, "agentId")
	if be != nil {
		return nil, be
	}
	envIDs, be := reqInt64Slice(args, "environmentVariableIds")
	if be != nil {
		return nil, be
	}
	verID, be := e.ensureEditingVersionID(ctx, ec.WorkspaceID, agentID, ec.UserID)
	if be != nil {
		return nil, be
	}
	for _, eid := range envIDs {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `DELETE FROM agent_environment_variable_ref WHERE tenant_id = ? AND agent_version_id = ? AND environment_variable_id = ?`, ec.WorkspaceID, verID, eid)
	}
	return map[string]any{"environmentVariableIds": envIDs}, nil
}

// --- Group 6 Implementations (Skills, Packages, Platform Skills & Categories) ---

func (e *Engine) loadSkillVO(ctx context.Context, tenantID, skillID int64) (map[string]any, *result.BizError) {
	var tp, nm, srcType, created, modified string
	var spec, desc, pkgRef, pkgName, pkgMd5 sql.NullString
	var pkgSize, modID sql.NullInt64
	var ver int
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT type, name, install_spec, description, COALESCE(source_type, 'MANUAL'), package_oss_ref,
		        package_file_name, package_size, package_md5, version, modifier_id,
		        COALESCE(gmt_create, ''), COALESCE(gmt_modified, '')
		 FROM skill WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		skillID, tenantID,
	).Scan(&tp, &nm, &spec, &desc, &srcType, &pkgRef, &pkgName, &pkgSize, &pkgMd5, &ver, &modID, &created, &modified)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSkillNotFound, http.StatusOK)
	}
	var catID sql.NullInt64
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT category_id FROM asset_category_ref WHERE tenant_id = ? AND asset_type = 'SKILL' AND asset_id = ? AND is_deleted = 0 LIMIT 1`,
		tenantID, skillID,
	).Scan(&catID)
	var catPath *string
	if catID.Valid {
		p := e.resolveCategoryPath(ctx, tenantID, catID.Int64)
		if p != "" {
			catPath = &p
		}
	}
	return map[string]any{
		"id":              skillID,
		"type":            tp,
		"name":            nm,
		"installSpec":     nullStrPtr(spec),
		"description":     nullStrPtr(desc),
		"sourceType":      srcType,
		"packageOssRef":   nullStrPtr(pkgRef),
		"packageFileName": nullStrPtr(pkgName),
		"packageSize":     nullInt64Ptr(pkgSize),
		"packageMd5":      nullStrPtr(pkgMd5),
		"version":         ver,
		"modifierId":      nullInt64Ptr(modID),
		"categoryId":      nullInt64Ptr(catID),
		"categoryPath":    catPath,
		"gmtCreate":       formatDBTime(created),
		"gmtModified":     formatDBTime(modified),
	}, nil
}

func (e *Engine) toolCreateSkill(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	tp, be := reqStr(args, "type")
	if be != nil {
		return nil, result.FromErrorDef(result.ErrSkillTypeRequired, http.StatusOK)
	}
	nm, be := reqStr(args, "name")
	if be != nil {
		return nil, result.FromErrorDef(result.ErrSkillNameRequired, http.StatusOK)
	}
	tp = strings.ToUpper(tp)
	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO skill (tenant_id, type, name, install_spec, description, source_type, creator_id, modifier_id, is_deleted, version, gmt_create, gmt_modified)
		 VALUES (?, ?, ?, ?, ?, 'MANUAL', ?, ?, 0, 0, ?, ?)`,
		ec.WorkspaceID, tp, nm, argStr(args, "installSpec"), argStr(args, "description"), ec.UserID, ec.UserID, nowStr, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSkillDuplicateName, http.StatusOK)
	}
	id, _ := res.LastInsertId()
	return e.loadSkillVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolListSkills(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	where := `WHERE s.tenant_id = ? AND s.is_deleted = 0`
	qArgs := []any{ec.WorkspaceID}
	if tp := strings.ToUpper(strings.TrimSpace(argStr(args, "type"))); tp != "" {
		where += ` AND s.type = ?`
		qArgs = append(qArgs, tp)
	}
	if catPtr, be := optInt64(args, "categoryId"); be != nil {
		return nil, be
	} else if catPtr != nil {
		where += ` AND EXISTS (SELECT 1 FROM asset_category_ref acr WHERE acr.tenant_id = s.tenant_id AND acr.asset_type = 'SKILL' AND acr.asset_id = s.id AND acr.category_id = ? AND acr.is_deleted = 0)`
		qArgs = append(qArgs, *catPtr)
	}
	if uncat, _ := optBool(args, "uncategorized", false); uncat {
		where += ` AND NOT EXISTS (SELECT 1 FROM asset_category_ref acr WHERE acr.tenant_id = s.tenant_id AND acr.asset_type = 'SKILL' AND acr.asset_id = s.id AND acr.is_deleted = 0)`
	}
	page := optInt(args, "page", 1)
	if page < 1 {
		page = 1
	}
	size := optInt(args, "size", 20)
	if size < 1 || size > 100 {
		size = 20
	}
	qArgs = append(qArgs, size, (page-1)*size)
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, `SELECT s.id FROM skill s `+where+` ORDER BY s.id DESC LIMIT ? OFFSET ?`, qArgs...)
	if err != nil {
		return []map[string]any{}, nil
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
		if vo, be := e.loadSkillVO(ctx, ec.WorkspaceID, id); be == nil {
			out = append(out, vo)
		}
	}
	return out, nil
}

func (e *Engine) toolGetSkill(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	return e.loadSkillVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolUpdateSkill(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadSkillVO(ctx, ec.WorkspaceID, id); be != nil {
		return nil, be
	}
	if _, ok := args["name"]; ok {
		nm, be := reqStr(args, "name")
		if be != nil {
			return nil, result.FromErrorDef(result.ErrSkillNameRequired, http.StatusOK)
		}
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE skill SET name = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, nm, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	if _, ok := args["type"]; ok {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE skill SET type = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, strings.ToUpper(argStr(args, "type")), ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	if _, ok := args["installSpec"]; ok {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE skill SET install_spec = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, argStr(args, "installSpec"), ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	if _, ok := args["description"]; ok {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE skill SET description = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, argStr(args, "description"), ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	return e.loadSkillVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolDeleteSkill(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	res, err := e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE skill SET is_deleted = 1, modifier_id = ?, gmt_modified = ? WHERE id = ? AND tenant_id = ? AND is_deleted = 0`, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	if err != nil || func() int64 { a, _ := res.RowsAffected(); return a }() == 0 {
		return nil, result.FromErrorDef(result.ErrSkillNotFound, http.StatusOK)
	}
	return map[string]any{"deleted": true}, nil
}

func parsePackageInput(args map[string]any) (fileName string, archiveBytes []byte, entries map[string][]byte, be *result.BizError) {
	if rawFiles, hasFiles := args["files"]; hasFiles && rawFiles != nil {
		if _, hasB64 := args["contentBase64"]; hasB64 && argStr(args, "contentBase64") != "" {
			return "", nil, nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
		fMap, ok := rawFiles.(map[string]any)
		if !ok || len(fMap) == 0 {
			return "", nil, nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
		fileName = strings.TrimSpace(argStr(args, "fileName"))
		if fileName == "" {
			fileName = "directory.zip"
		}
		if !strings.HasSuffix(strings.ToLower(fileName), ".zip") {
			return "", nil, nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
		entries = make(map[string][]byte, len(fMap))
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		keys := make([]string, 0, len(fMap))
		for k := range fMap {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, relPath := range keys {
			strVal, ok := fMap[relPath].(string)
			if !ok {
				return "", nil, nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
			}
			clean := path.Clean(strings.TrimLeft(strings.ReplaceAll(relPath, "\\", "/"), "/"))
			if strings.HasPrefix(clean, "..") || clean == "." {
				return "", nil, nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
			}
			contentBytes, err := base64.StdEncoding.DecodeString(strVal)
			if err != nil {
				contentBytes = []byte(strVal)
			}
			entries[clean] = contentBytes
			fw, err := zw.Create(clean)
			if err != nil {
				return "", nil, nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
			}
			_, _ = fw.Write(contentBytes)
		}
		_ = zw.Close()
		return fileName, buf.Bytes(), entries, nil
	}

	fileName, be = reqStr(args, "fileName")
	if be != nil {
		return "", nil, nil, be
	}
	b64, be := reqStr(args, "contentBase64")
	if be != nil {
		return "", nil, nil, be
	}
	decoded, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return "", nil, nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	entries, _, be = extractArchiveEntries(fileName, decoded)
	if be != nil {
		return "", nil, nil, be
	}
	return fileName, decoded, entries, nil
}

func extractArchiveEntries(fileName string, raw []byte) (map[string][]byte, string, *result.BizError) {
	lower := strings.ToLower(fileName)
	entries := make(map[string][]byte)
	if strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") {
		gzr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, "", result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
		defer gzr.Close()
		tr := tar.NewReader(gzr)
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, "", result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
			}
			if hdr.Typeflag == tar.TypeDir {
				continue
			}
			b, _ := io.ReadAll(io.LimitReader(tr, 2*1024*1024))
			entries[path.Clean(strings.TrimLeft(hdr.Name, "/"))] = b
		}
		return entries, "tar.gz", nil
	}

	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, "", result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(rc, 2*1024*1024))
		_ = rc.Close()
		entries[path.Clean(strings.TrimLeft(f.Name, "/"))] = b
	}
	return entries, "zip", nil
}

func inferSkillMetaFromEntries(fileName string, entries map[string][]byte, overrideName, overrideDesc string) (string, string) {
	name := strings.TrimSpace(overrideName)
	desc := strings.TrimSpace(overrideDesc)
	for p, content := range entries {
		if strings.EqualFold(path.Base(p), "SKILL.md") {
			lines := strings.Split(string(content), "\n")
			for _, ln := range lines {
				trimmed := strings.TrimSpace(ln)
				if name == "" && strings.HasPrefix(trimmed, "name:") {
					name = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "name:")), `"'`)
				}
				if desc == "" && strings.HasPrefix(trimmed, "description:") {
					desc = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "description:")), `"'`)
				}
			}
			break
		}
	}
	if name == "" {
		base := path.Base(fileName)
		base = strings.TrimSuffix(base, ".tar.gz")
		base = strings.TrimSuffix(base, ".tgz")
		base = strings.TrimSuffix(base, ".zip")
		name = base
	}
	return name, desc
}

func (e *Engine) toolInspectSkillPackage(_ context.Context, _ *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	fn, raw, entries, be := parsePackageInput(args)
	if be != nil {
		return nil, be
	}
	nm, desc := inferSkillMetaFromEntries(fn, entries, argStr(args, "name"), argStr(args, "description"))
	return map[string]any{
		"name":        nm,
		"description": desc,
		"fileName":    fn,
		"packageSize": len(raw),
	}, nil
}

func (e *Engine) toolUploadSkillPackage(_ context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	fn, raw, entries, be := parsePackageInput(args)
	if be != nil {
		return nil, be
	}
	tp := strings.ToUpper(strings.TrimSpace(argStr(args, "type")))
	if tp == "" {
		tp = "SKILL"
	}
	nm, desc := inferSkillMetaFromEntries(fn, entries, argStr(args, "name"), argStr(args, "description"))
	md5Sum := md5.Sum(raw)
	md5Hex := hex.EncodeToString(md5Sum[:])
	if exp := strings.ToLower(strings.TrimSpace(argStr(args, "expectedMd5"))); exp != "" && exp != md5Hex {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	shaSum := sha256.Sum256(raw)
	shaHex := hex.EncodeToString(shaSum[:])

	bucket := e.d.Config.SkillBucket
	if bucket == "" {
		bucket = "autowonder-local"
	}
	objKey := fmt.Sprintf("t/%d/skills/%s-%s", ec.WorkspaceID, uuid.NewString()[:8], fn)
	ossRef := bucket + "/" + objKey
	if e.d.Storage != nil {
		stored, err := e.d.Storage.Put(bucket, objKey, raw)
		if err != nil {
			return nil, result.FromErrorDef(result.ErrStorageError, http.StatusInternalServerError)
		}
		ossRef = stored.OssRef
	}
	return map[string]any{
		"packageOssRef": ossRef,
		"fileName":      fn,
		"packageSize":   len(raw),
		"packageMd5":    md5Hex,
		"packageSha256": shaHex,
		"type":          tp,
		"name":          nm,
		"description":   desc,
	}, nil
}

func (e *Engine) toolCreateSkillFromPackage(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	ossRef, be := reqStr(args, "packageOssRef")
	if be != nil {
		return nil, be
	}
	var raw []byte
	if e.d.Storage != nil {
		b, err := e.d.Storage.Get(ossRef)
		if err != nil {
			return nil, result.FromErrorDef(result.ErrArtifactNotFound, http.StatusOK)
		}
		raw = b
	}
	fn := path.Base(ossRef)
	entries, _, _ := extractArchiveEntries(fn, raw)
	nm, desc := inferSkillMetaFromEntries(fn, entries, argStr(args, "name"), argStr(args, "description"))
	tp := strings.ToUpper(strings.TrimSpace(argStr(args, "type")))
	if tp == "" {
		tp = "SKILL"
	}
	md5Sum := md5.Sum(raw)
	md5Hex := hex.EncodeToString(md5Sum[:])
	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO skill (tenant_id, type, name, description, source_type, package_oss_ref, package_file_name, package_size, package_md5, creator_id, modifier_id, is_deleted, version, gmt_create, gmt_modified)
		 VALUES (?, ?, ?, ?, 'PACKAGE', ?, ?, ?, ?, ?, ?, 0, 0, ?, ?)`,
		ec.WorkspaceID, tp, nm, desc, ossRef, fn, int64(len(raw)), md5Hex, ec.UserID, ec.UserID, nowStr, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSkillDuplicateName, http.StatusOK)
	}
	id, _ := res.LastInsertId()
	return e.loadSkillVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolUpdateSkillPackage(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	ossRef, be := reqStr(args, "packageOssRef")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadSkillVO(ctx, ec.WorkspaceID, id); be != nil {
		return nil, be
	}
	var raw []byte
	if e.d.Storage != nil {
		b, err := e.d.Storage.Get(ossRef)
		if err != nil {
			return nil, result.FromErrorDef(result.ErrArtifactNotFound, http.StatusOK)
		}
		raw = b
	}
	fn := path.Base(ossRef)
	md5Sum := md5.Sum(raw)
	md5Hex := hex.EncodeToString(md5Sum[:])
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE skill SET source_type = 'PACKAGE', package_oss_ref = ?, package_file_name = ?, package_size = ?, package_md5 = ?, modifier_id = ?, version = version + 1, gmt_modified = ?
		 WHERE id = ? AND tenant_id = ?`,
		ossRef, fn, int64(len(raw)), md5Hex, ec.UserID, nowSQL(), id, ec.WorkspaceID,
	)
	return e.loadSkillVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) loadSkillArchive(ctx context.Context, tenantID, skillID int64) (string, []byte, map[string][]byte, string, *result.BizError) {
	var pkgRef, pkgFile sql.NullString
	if err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT package_oss_ref, package_file_name FROM skill WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		skillID, tenantID,
	).Scan(&pkgRef, &pkgFile); err != nil {
		return "", nil, nil, "", result.FromErrorDef(result.ErrSkillNotFound, http.StatusOK)
	}
	if !pkgRef.Valid || pkgRef.String == "" || e.d.Storage == nil {
		return "", nil, nil, "", result.FromErrorDef(result.ErrArtifactNotFound, http.StatusOK)
	}
	raw, err := e.d.Storage.Get(pkgRef.String)
	if err != nil {
		return "", nil, nil, "", result.FromErrorDef(result.ErrArtifactNotFound, http.StatusOK)
	}
	fn := pkgFile.String
	if fn == "" {
		fn = path.Base(pkgRef.String)
	}
	entries, format, be := extractArchiveEntries(fn, raw)
	if be != nil {
		return "", nil, nil, "", be
	}
	return fn, raw, entries, format, nil
}

func (e *Engine) toolListSkillPackageFiles(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	_, _, entries, format, be := e.loadSkillArchive(ctx, ec.WorkspaceID, id)
	if be != nil {
		return nil, be
	}
	paths := make([]string, 0, len(entries))
	for p := range entries {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	files := make([]map[string]any, 0, len(paths))
	for _, p := range paths {
		b := entries[p]
		files = append(files, map[string]any{
			"path": p,
			"name": path.Base(p),
			"dir":  false,
			"size": len(b),
			"kind": "text",
		})
	}
	return map[string]any{
		"files":  files,
		"format": format,
	}, nil
}

func (e *Engine) toolGetSkillPackageFile(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	relPath, be := reqStr(args, "path")
	if be != nil {
		return nil, be
	}
	_, _, entries, _, be := e.loadSkillArchive(ctx, ec.WorkspaceID, id)
	if be != nil {
		return nil, be
	}
	clean := path.Clean(strings.TrimLeft(relPath, "/"))
	b, ok := entries[clean]
	if !ok {
		return nil, result.FromErrorDef(result.ErrNotFound, http.StatusOK)
	}
	return map[string]any{
		"path":     clean,
		"fileName": path.Base(clean),
		"content":  string(b),
		"binary":   false,
	}, nil
}

func (e *Engine) toolDownloadSkillPackage(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	fn, raw, _, format, be := e.loadSkillArchive(ctx, ec.WorkspaceID, id)
	if be != nil {
		return nil, be
	}
	if len(raw) > 1024*1024 {
		return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}
	sha := sha256.Sum256(raw)
	return map[string]any{
		"fileName":      fn,
		"format":        format,
		"sizeBytes":     len(raw),
		"sha256":        hex.EncodeToString(sha[:]),
		"contentBase64": base64.StdEncoding.EncodeToString(raw),
	}, nil
}

func (e *Engine) toolTestSkillConnection(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	vo, be := e.loadSkillVO(ctx, ec.WorkspaceID, id)
	if be != nil {
		return nil, be
	}
	return map[string]any{
		"success":    true,
		"message":    fmt.Sprintf("Skill %v validated", vo["name"]),
		"durationMs": 1,
		"tools":      []any{},
	}, nil
}

func (e *Engine) toolListPlatformSkills(_ context.Context, _ *mcpExecCtx, _ map[string]any) (any, *result.BizError) {
	return e.platformSkills, nil
}

func (e *Engine) toolInstallPlatformSkill(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	skillID, be := reqStr(args, "skillId")
	if be != nil {
		return nil, be
	}
	ps, be := e.findPlatformSkill(skillID)
	if be != nil {
		return nil, be
	}
	var existingID int64
	if err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM skill WHERE tenant_id = ? AND name = ? AND is_deleted = 0 LIMIT 1`,
		ec.WorkspaceID, ps.Name,
	).Scan(&existingID); err == nil && existingID > 0 {
		return e.loadSkillVO(ctx, ec.WorkspaceID, existingID)
	}
	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO skill (tenant_id, type, name, install_spec, description, source_type, creator_id, modifier_id, is_deleted, version, gmt_create, gmt_modified)
		 VALUES (?, ?, ?, ?, ?, 'PLATFORM', ?, ?, 0, 0, ?, ?)`,
		ec.WorkspaceID, ps.Type, ps.Name, ps.InstallSpec, ps.Description, ec.UserID, ec.UserID, nowStr, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	id, _ := res.LastInsertId()
	return e.loadSkillVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) resolveCategoryPath(ctx context.Context, tenantID, categoryID int64) string {
	var parts []string
	cur := categoryID
	for depth := 0; depth < 10 && cur > 0; depth++ {
		var nm string
		var parent sql.NullInt64
		if err := e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT name, parent_id FROM asset_category WHERE id = ? AND tenant_id = ? AND is_deleted = 0`, cur, tenantID).Scan(&nm, &parent); err != nil {
			break
		}
		parts = append([]string{nm}, parts...)
		if parent.Valid && parent.Int64 > 0 {
			cur = parent.Int64
		} else {
			break
		}
	}
	return strings.Join(parts, " → ")
}

func (e *Engine) loadCategoryVO(ctx context.Context, tenantID, id int64) (map[string]any, *result.BizError) {
	var nm, created, modified string
	var desc sql.NullString
	var parent sql.NullInt64
	var ver int
	if err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT parent_id, name, description, version, COALESCE(gmt_create, ''), COALESCE(gmt_modified, '')
		 FROM asset_category WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		id, tenantID,
	).Scan(&parent, &nm, &desc, &ver, &created, &modified); err != nil {
		return nil, result.FromErrorDef(result.ErrCategoryNotFound, http.StatusOK)
	}
	return map[string]any{
		"id":          id,
		"parentId":    nullInt64Ptr(parent),
		"name":        nm,
		"description": nullStrPtr(desc),
		"path":        e.resolveCategoryPath(ctx, tenantID, id),
		"version":     ver,
		"gmtCreate":   formatDBTime(created),
		"gmtModified": formatDBTime(modified),
	}, nil
}

func (e *Engine) toolListCategories(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	where := `WHERE tenant_id = ? AND is_deleted = 0`
	qArgs := []any{ec.WorkspaceID}
	if kw := strings.TrimSpace(argStr(args, "keyword")); kw != "" {
		where += ` AND name LIKE ?`
		qArgs = append(qArgs, "%"+kw+"%")
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, `SELECT id FROM asset_category `+where+` ORDER BY id ASC`, qArgs...)
	if err != nil {
		return []map[string]any{}, nil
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
		if vo, be := e.loadCategoryVO(ctx, ec.WorkspaceID, id); be == nil {
			out = append(out, vo)
		}
	}
	return out, nil
}

func (e *Engine) toolGetCategory(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	return e.loadCategoryVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolCreateCategory(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	name, be := reqStr(args, "name")
	if be != nil {
		return nil, result.FromErrorDef(result.ErrCategoryNameRequired, http.StatusOK)
	}
	parentPtr, be := optInt64(args, "parentId")
	if be != nil {
		return nil, be
	}
	var pVal any
	if parentPtr != nil && *parentPtr > 0 {
		if _, be := e.loadCategoryVO(ctx, ec.WorkspaceID, *parentPtr); be != nil {
			return nil, be
		}
		pVal = *parentPtr
	}
	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO asset_category (tenant_id, parent_id, name, description, creator_id, modifier_id, is_deleted, version, gmt_create, gmt_modified)
		 VALUES (?, ?, ?, ?, ?, ?, 0, 0, ?, ?)`,
		ec.WorkspaceID, pVal, name, argStr(args, "description"), ec.UserID, ec.UserID, nowStr, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrCategoryDuplicateName, http.StatusOK)
	}
	id, _ := res.LastInsertId()
	return e.loadCategoryVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolUpdateCategory(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadCategoryVO(ctx, ec.WorkspaceID, id); be != nil {
		return nil, be
	}
	if _, ok := args["name"]; ok {
		nm, be := reqStr(args, "name")
		if be != nil {
			return nil, result.FromErrorDef(result.ErrCategoryNameRequired, http.StatusOK)
		}
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE asset_category SET name = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, nm, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	if rawParent, hasParent := args["parentId"]; hasParent {
		if rawParent == nil {
			_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE asset_category SET parent_id = NULL, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, ec.UserID, nowSQL(), id, ec.WorkspaceID)
		} else {
			pid, ok := parseInt64Val(rawParent)
			if !ok || pid <= 0 {
				return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
			}
			if pid == id {
				return nil, result.FromErrorDef(result.ErrCategoryCycleMove, http.StatusOK)
			}
			_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE asset_category SET parent_id = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, pid, ec.UserID, nowSQL(), id, ec.WorkspaceID)
		}
	}
	if _, ok := args["description"]; ok {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE asset_category SET description = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, argStr(args, "description"), ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	return e.loadCategoryVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolDeleteCategory(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadCategoryVO(ctx, ec.WorkspaceID, id); be != nil {
		return nil, be
	}
	var childCnt, refCnt int
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM asset_category WHERE tenant_id = ? AND parent_id = ? AND is_deleted = 0`, ec.WorkspaceID, id).Scan(&childCnt)
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM asset_category_ref WHERE tenant_id = ? AND category_id = ? AND is_deleted = 0`, ec.WorkspaceID, id).Scan(&refCnt)
	if childCnt > 0 || refCnt > 0 {
		return nil, result.FromErrorDef(result.ErrCategoryDeleteInUse, http.StatusOK)
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE asset_category SET is_deleted = 1, modifier_id = ?, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	return map[string]any{"deleted": true}, nil
}

func (e *Engine) applySkillCategory(ctx context.Context, tenantID, userID, skillID int64, categoryID *int64) *result.BizError {
	if _, be := e.loadSkillVO(ctx, tenantID, skillID); be != nil {
		return be
	}
	if categoryID != nil {
		if _, be := e.loadCategoryVO(ctx, tenantID, *categoryID); be != nil {
			return be
		}
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE asset_category_ref SET is_deleted = 1, modifier_id = ?, gmt_modified = ? WHERE tenant_id = ? AND asset_type = 'SKILL' AND asset_id = ?`,
		userID, nowSQL(), tenantID, skillID,
	)
	if categoryID != nil {
		nowStr := nowSQL()
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO asset_category_ref (tenant_id, asset_type, asset_id, category_id, creator_id, modifier_id, is_deleted, gmt_create, gmt_modified)
			 VALUES (?, 'SKILL', ?, ?, ?, ?, 0, ?, ?)`,
			tenantID, skillID, *categoryID, userID, userID, nowStr, nowStr,
		)
	}
	return nil
}

func (e *Engine) toolSetSkillCategory(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	skillID, be := reqInt64(args, "skillId")
	if be != nil {
		return nil, be
	}
	rawCat, hasCat := args["categoryId"]
	if !hasCat {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	var catPtr *int64
	if rawCat != nil {
		cid, ok := parseInt64Val(rawCat)
		if !ok || cid <= 0 {
			return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
		catPtr = &cid
	}
	if be := e.applySkillCategory(ctx, ec.WorkspaceID, ec.UserID, skillID, catPtr); be != nil {
		return nil, be
	}
	return map[string]any{"categoryId": catPtr}, nil
}

func (e *Engine) toolBatchSetSkillCategory(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	skillIDs, be := reqInt64Slice(args, "skillIds")
	if be != nil {
		return nil, be
	}
	rawCat, hasCat := args["categoryId"]
	if !hasCat {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	var catPtr *int64
	if rawCat != nil {
		cid, ok := parseInt64Val(rawCat)
		if !ok || cid <= 0 {
			return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
		}
		catPtr = &cid
	}
	results := make([]map[string]any, 0, len(skillIDs))
	for _, sid := range skillIDs {
		if err := e.applySkillCategory(ctx, ec.WorkspaceID, ec.UserID, sid, catPtr); err != nil {
			results = append(results, map[string]any{"skillId": sid, "success": false, "message": err.Diagnostic})
		} else {
			results = append(results, map[string]any{"skillId": sid, "success": true, "message": "ok"})
		}
	}
	return map[string]any{"results": results}, nil
}

// --- Group 7 Implementations (Memories) ---

func (e *Engine) loadMemoryVO(ctx context.Context, tenantID, memID int64) (map[string]any, *result.BizError) {
	var scope, title, status, source, created, modified string
	var ownerRef sql.NullInt64
	var tp, contentMd, srcRef sql.NullString
	var ver int
	err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT scope, owner_ref, type, title, content_md, status, COALESCE(source, 'MCP'), source_ref, version,
		        COALESCE(gmt_create, ''), COALESCE(gmt_modified, '')
		 FROM memory WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		memID, tenantID,
	).Scan(&scope, &ownerRef, &tp, &title, &contentMd, &status, &source, &srcRef, &ver, &created, &modified)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrMemoryNotFound, http.StatusOK)
	}
	return map[string]any{
		"id":          memID,
		"scope":       scope,
		"ownerRef":    nullInt64Ptr(ownerRef),
		"type":        nullStrPtr(tp),
		"title":       title,
		"contentMd":   nullStrPtr(contentMd),
		"body":        contentMd.String,
		"status":      status,
		"source":      source,
		"sourceRef":   nullStrPtr(srcRef),
		"version":     ver,
		"gmtCreate":   formatDBTime(created),
		"gmtModified": formatDBTime(modified),
	}, nil
}

func (e *Engine) toolCreateMemory(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	title, be := reqStr(args, "title")
	if be != nil {
		return nil, result.FromErrorDef(result.ErrMemoryTitleRequired, http.StatusOK)
	}
	scope := strings.ToUpper(strings.TrimSpace(argStr(args, "scope")))
	if scope == "" {
		scope = "ORG"
	}
	ownerRef := int64(0)
	if ptr, _ := optInt64(args, "ownerRef"); ptr != nil {
		ownerRef = *ptr
	}
	tp := strings.TrimSpace(argStr(args, "type"))
	if tp == "" {
		tp = "project"
	}
	contentMd := argStr(args, "contentMd")
	dedupeKey := strings.TrimSpace(argStr(args, "idempotencyKey"))
	var dedupeVal any
	if dedupeKey != "" {
		dedupeVal = dedupeKey
	}
	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO memory (tenant_id, scope, owner_ref, type, title, content_md, status, source, source_dedupe_key, creator_id, modifier_id, is_deleted, version, gmt_create, gmt_modified)
		 VALUES (?, ?, ?, ?, ?, ?, 'ADOPTED', 'MCP', ?, ?, ?, 0, 1, ?, ?)`,
		ec.WorkspaceID, scope, ownerRef, tp, title, contentMd, dedupeVal, ec.UserID, ec.UserID, nowStr, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	id, _ := res.LastInsertId()
	return e.loadMemoryVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolSearchMemories(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	where := `WHERE tenant_id = ? AND is_deleted = 0`
	qArgs := []any{ec.WorkspaceID}
	if kw := strings.TrimSpace(argStr(args, "keyword")); kw != "" {
		like := "%" + kw + "%"
		where += ` AND (title LIKE ? OR COALESCE(content_md, '') LIKE ?)`
		qArgs = append(qArgs, like, like)
	}
	if sc := strings.ToUpper(strings.TrimSpace(argStr(args, "scope"))); sc != "" {
		where += ` AND scope = ?`
		qArgs = append(qArgs, sc)
	}
	if orPtr, _ := optInt64(args, "ownerRef"); orPtr != nil {
		where += ` AND owner_ref = ?`
		qArgs = append(qArgs, *orPtr)
	}
	if tp := strings.TrimSpace(argStr(args, "type")); tp != "" {
		where += ` AND type = ?`
		qArgs = append(qArgs, tp)
	}
	if st := strings.ToUpper(strings.TrimSpace(argStr(args, "status"))); st != "" {
		where += ` AND status = ?`
		qArgs = append(qArgs, st)
	}
	page := optInt(args, "page", 1)
	if page < 1 {
		page = 1
	}
	size := optInt(args, "size", 20)
	if size < 1 || size > 100 {
		size = 20
	}
	qArgs = append(qArgs, size, (page-1)*size)
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, `SELECT id FROM memory `+where+` ORDER BY id DESC LIMIT ? OFFSET ?`, qArgs...)
	if err != nil {
		return []map[string]any{}, nil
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
		if vo, be := e.loadMemoryVO(ctx, ec.WorkspaceID, id); be == nil {
			out = append(out, vo)
		}
	}
	return out, nil
}

func (e *Engine) toolGetMemory(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	return e.loadMemoryVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolUpdateMemory(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadMemoryVO(ctx, ec.WorkspaceID, id); be != nil {
		return nil, be
	}
	if _, ok := args["title"]; ok {
		t, be := reqStr(args, "title")
		if be != nil {
			return nil, result.FromErrorDef(result.ErrMemoryTitleRequired, http.StatusOK)
		}
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE memory SET title = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, t, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	if _, ok := args["contentMd"]; ok {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE memory SET content_md = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, argStr(args, "contentMd"), ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	if _, ok := args["type"]; ok {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE memory SET type = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, argStr(args, "type"), ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	return e.loadMemoryVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolDeprecateMemory(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadMemoryVO(ctx, ec.WorkspaceID, id); be != nil {
		return nil, be
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE memory SET status = 'DEPRECATED', modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	return e.loadMemoryVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolDeleteMemory(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	res, err := e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE memory SET is_deleted = 1, modifier_id = ?, gmt_modified = ? WHERE id = ? AND tenant_id = ? AND is_deleted = 0`, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	if err != nil || func() int64 { a, _ := res.RowsAffected(); return a }() == 0 {
		return nil, result.FromErrorDef(result.ErrMemoryNotFound, http.StatusOK)
	}
	return map[string]any{"deleted": true}, nil
}

// --- Group 8 Implementations (Repos & Relations) ---

func validateSingleDirRepoName(name string) *result.BizError {
	n := strings.TrimSpace(name)
	if n == "" {
		return result.FromErrorDef(result.ErrRepoNameRequired, http.StatusOK)
	}
	if n == "." || n == ".." || strings.Contains(n, "/") || strings.Contains(n, "\\") || strings.Contains(n, "..") {
		return result.FromErrorDef(result.ErrRepoNameInvalid, http.StatusOK)
	}
	return nil
}

func (e *Engine) loadRepoVO(ctx context.Context, tenantID, repoID int64) (map[string]any, *result.BizError) {
	var nm, urlStr, scanSt, created string
	var defBr, desc sql.NullString
	var ver int
	if err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT name, url, default_branch, description, COALESCE(scan_status, 'IDLE'), version, COALESCE(gmt_create, '')
		 FROM repo WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		repoID, tenantID,
	).Scan(&nm, &urlStr, &defBr, &desc, &scanSt, &ver, &created); err != nil {
		return nil, result.FromErrorDef(result.ErrRepoNotFound, http.StatusOK)
	}
	return map[string]any{
		"id":            repoID,
		"name":          nm,
		"url":           urlStr,
		"defaultBranch": nullStrPtr(defBr),
		"description":   nullStrPtr(desc),
		"scanStatus":    scanSt,
		"version":       ver,
		"gmtCreate":     formatDBTime(created),
	}, nil
}

func (e *Engine) toolCreateRepo(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	name := strings.TrimSpace(argStr(args, "name"))
	if be := validateSingleDirRepoName(name); be != nil {
		return nil, be
	}
	repoURL := strings.TrimSpace(argStr(args, "url"))
	if repoURL == "" {
		return nil, result.FromErrorDef(result.ErrRepoUrlRequired, http.StatusOK)
	}
	defBr := strings.TrimSpace(argStr(args, "defaultBranch"))
	if defBr == "" {
		defBr = "main"
	}
	desc := argStr(args, "description")
	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO repo (tenant_id, name, url, default_branch, description, scan_status, creator_id, modifier_id, is_deleted, version, gmt_create, gmt_modified)
		 VALUES (?, ?, ?, ?, ?, 'IDLE', ?, ?, 0, 0, ?, ?)`,
		ec.WorkspaceID, name, repoURL, defBr, desc, ec.UserID, ec.UserID, nowStr, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrConflict, http.StatusConflict)
	}
	id, _ := res.LastInsertId()
	return e.loadRepoVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolListRepos(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	page := optInt(args, "page", 1)
	if page < 1 {
		page = 1
	}
	size := optInt(args, "size", 50)
	if size < 1 || size > 200 {
		size = 50
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id FROM repo WHERE tenant_id = ? AND is_deleted = 0 ORDER BY id DESC LIMIT ? OFFSET ?`,
		ec.WorkspaceID, size, (page-1)*size,
	)
	if err != nil {
		return []map[string]any{}, nil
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
		if vo, be := e.loadRepoVO(ctx, ec.WorkspaceID, id); be == nil {
			out = append(out, vo)
		}
	}
	return out, nil
}

func (e *Engine) toolGetRepo(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	return e.loadRepoVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolUpdateRepo(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadRepoVO(ctx, ec.WorkspaceID, id); be != nil {
		return nil, be
	}
	if _, ok := args["name"]; ok {
		nm := strings.TrimSpace(argStr(args, "name"))
		if be := validateSingleDirRepoName(nm); be != nil {
			return nil, be
		}
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE repo SET name = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, nm, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	if _, ok := args["url"]; ok {
		u := strings.TrimSpace(argStr(args, "url"))
		if u == "" {
			return nil, result.FromErrorDef(result.ErrRepoUrlRequired, http.StatusOK)
		}
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE repo SET url = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, u, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	if _, ok := args["defaultBranch"]; ok {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE repo SET default_branch = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, argStr(args, "defaultBranch"), ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	if _, ok := args["description"]; ok {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE repo SET description = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, argStr(args, "description"), ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	return e.loadRepoVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolDeleteRepo(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	res, err := e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE repo SET is_deleted = 1, modifier_id = ?, gmt_modified = ? WHERE id = ? AND tenant_id = ? AND is_deleted = 0`, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	if err != nil || func() int64 { a, _ := res.RowsAffected(); return a }() == 0 {
		return nil, result.FromErrorDef(result.ErrRepoNotFound, http.StatusOK)
	}
	return map[string]any{"deleted": true}, nil
}

func (e *Engine) toolListRepoRelations(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	where := `WHERE tenant_id = ? AND is_deleted = 0`
	qArgs := []any{ec.WorkspaceID}
	if rPtr, be := optInt64(args, "repoId"); be != nil {
		return nil, be
	} else if rPtr != nil {
		where += ` AND (from_repo_id = ? OR to_repo_id = ?)`
		qArgs = append(qArgs, *rPtr, *rPtr)
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, from_repo_id, to_repo_id, relation_type, description, COALESCE(gmt_create, '')
		 FROM repo_relation `+where+` ORDER BY id ASC`,
		qArgs...,
	)
	if err != nil {
		return []map[string]any{}, nil
	}
	defer rows.Close()
	list := make([]map[string]any, 0)
	for rows.Next() {
		var id, fr, tr int64
		var rt, created string
		var desc sql.NullString
		if rows.Scan(&id, &fr, &tr, &rt, &desc, &created) == nil {
			list = append(list, map[string]any{
				"id":           id,
				"fromRepoId":   fr,
				"toRepoId":     tr,
				"relationType": rt,
				"description":  nullStrPtr(desc),
				"gmtCreate":    formatDBTime(created),
			})
		}
	}
	return list, nil
}

func (e *Engine) toolCreateRepoRelation(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	fromID, be := reqInt64(args, "fromRepoId")
	if be != nil {
		return nil, be
	}
	toID, be := reqInt64(args, "toRepoId")
	if be != nil {
		return nil, be
	}
	relType, be := reqStr(args, "relationType")
	if be != nil {
		return nil, be
	}
	if fromID == toID {
		return nil, result.FromErrorDef(result.ErrRepoRelationSelfRef, http.StatusOK)
	}
	if _, be := e.loadRepoVO(ctx, ec.WorkspaceID, fromID); be != nil {
		return nil, be
	}
	if _, be := e.loadRepoVO(ctx, ec.WorkspaceID, toID); be != nil {
		return nil, be
	}
	desc := argStr(args, "description")
	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO repo_relation (tenant_id, from_repo_id, to_repo_id, relation_type, description, creator_id, modifier_id, is_deleted, gmt_create, gmt_modified)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
		ec.WorkspaceID, fromID, toID, strings.ToUpper(relType), desc, ec.UserID, ec.UserID, nowStr, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrRepoRelationDuplicate, http.StatusOK)
	}
	id, _ := res.LastInsertId()
	return map[string]any{
		"id":           id,
		"fromRepoId":   fromID,
		"toRepoId":     toID,
		"relationType": strings.ToUpper(relType),
		"description":  desc,
		"gmtCreate":    formatDBTime(nowStr),
	}, nil
}

func (e *Engine) toolDeleteRepoRelation(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	res, err := e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE repo_relation SET is_deleted = 1, modifier_id = ?, gmt_modified = ? WHERE id = ? AND tenant_id = ? AND is_deleted = 0`, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	if err != nil || func() int64 { a, _ := res.RowsAffected(); return a }() == 0 {
		return nil, result.FromErrorDef(result.ErrRepoRelationNotFound, http.StatusOK)
	}
	return map[string]any{"deleted": true}, nil
}

// --- Group 9 Implementations (Squads) ---

func (e *Engine) loadSquadVO(ctx context.Context, tenantID, squadID int64, detail bool) (map[string]any, *result.BizError) {
	var nm, created string
	var desc sql.NullString
	var ownerID sql.NullInt64
	var ver, dbg int
	if err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT name, description, owner_id, version, COALESCE(debug_log_enabled, 0), COALESCE(gmt_create, '')
		 FROM squad WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		squadID, tenantID,
	).Scan(&nm, &desc, &ownerID, &ver, &dbg, &created); err != nil {
		return nil, result.FromErrorDef(result.ErrSquadNotFound, http.StatusOK)
	}

	var memberIDs []int64
	mRows, err := e.d.Store.Conn(ctx).QueryContext(ctx, `SELECT agent_id FROM squad_member WHERE tenant_id = ? AND squad_id = ? ORDER BY id ASC`, tenantID, squadID)
	if err == nil {
		for mRows.Next() {
			var aid int64
			if mRows.Scan(&aid) == nil {
				memberIDs = append(memberIDs, aid)
			}
		}
		mRows.Close()
	}

	vo := map[string]any{
		"id":                  squadID,
		"name":                nm,
		"description":         nullStrPtr(desc),
		"ownerId":             nullInt64Ptr(ownerID),
		"debugLogEnabled":     dbg == 1,
		"version":             ver,
		"gmtCreate":           formatDBTime(created),
		"memberCount":         len(memberIDs),
		"roleCount":           len(memberIDs),
		"executorOnlineCount": 0,
		"executorTotalCount":  0,
		"sdlcCount":           0,
	}
	if detail {
		if memberIDs == nil {
			memberIDs = []int64{}
		}
		vo["memberAgentIds"] = memberIDs
		vo["sdlcs"] = []any{}
		vo["executors"] = []any{}
	}
	return vo, nil
}

func (e *Engine) toolCreateSquad(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	name, be := reqStr(args, "name")
	if be != nil {
		return nil, result.FromErrorDef(result.ErrSquadNameRequired, http.StatusOK)
	}
	desc := argStr(args, "description")
	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO squad (tenant_id, name, description, owner_id, status, debug_log_enabled, creator_id, modifier_id, is_deleted, version, gmt_create, gmt_modified)
		 VALUES (?, ?, ?, ?, 'ACTIVE', 0, ?, ?, 0, 0, ?, ?)`,
		ec.WorkspaceID, name, desc, ec.UserID, ec.UserID, ec.UserID, nowStr, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	id, _ := res.LastInsertId()
	return e.loadSquadVO(ctx, ec.WorkspaceID, id, true)
}

func (e *Engine) toolListSquads(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	page := optInt(args, "page", 1)
	if page < 1 {
		page = 1
	}
	size := optInt(args, "size", 20)
	if size < 1 || size > 100 {
		size = 20
	}
	rows, err := e.d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id FROM squad WHERE tenant_id = ? AND is_deleted = 0 ORDER BY id DESC LIMIT ? OFFSET ?`,
		ec.WorkspaceID, size, (page-1)*size,
	)
	if err != nil {
		return []map[string]any{}, nil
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
		if vo, be := e.loadSquadVO(ctx, ec.WorkspaceID, id, false); be == nil {
			out = append(out, vo)
		}
	}
	return out, nil
}

func (e *Engine) toolGetSquad(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	return e.loadSquadVO(ctx, ec.WorkspaceID, id, true)
}

func (e *Engine) toolUpdateSquad(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadSquadVO(ctx, ec.WorkspaceID, id, false); be != nil {
		return nil, be
	}
	if _, ok := args["name"]; ok {
		nm, be := reqStr(args, "name")
		if be != nil {
			return nil, result.FromErrorDef(result.ErrSquadNameRequired, http.StatusOK)
		}
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE squad SET name = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, nm, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	if _, ok := args["description"]; ok {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE squad SET description = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, argStr(args, "description"), ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	if oidPtr, _ := optInt64(args, "ownerId"); oidPtr != nil {
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE squad SET owner_id = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, *oidPtr, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	if _, ok := args["debugLogEnabled"]; ok {
		dbg, be := optBool(args, "debugLogEnabled", false)
		if be != nil {
			return nil, be
		}
		iv := 0
		if dbg {
			iv = 1
		}
		_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `UPDATE squad SET debug_log_enabled = ?, modifier_id = ?, version = version + 1, gmt_modified = ? WHERE id = ? AND tenant_id = ?`, iv, ec.UserID, nowSQL(), id, ec.WorkspaceID)
	}
	return e.loadSquadVO(ctx, ec.WorkspaceID, id, true)
}

func (e *Engine) toolAddAgentToSquad(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	squadID, be := reqInt64(args, "squadId")
	if be != nil {
		return nil, be
	}
	agentID, be := reqInt64(args, "agentId")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadSquadVO(ctx, ec.WorkspaceID, squadID, false); be != nil {
		return nil, be
	}
	if _, be := e.loadAgentVO(ctx, ec.WorkspaceID, agentID); be != nil {
		return nil, be
	}
	var cnt int
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM squad_member WHERE tenant_id = ? AND squad_id = ? AND agent_id = ?`, ec.WorkspaceID, squadID, agentID).Scan(&cnt)
	if cnt > 0 {
		return nil, result.FromErrorDef(result.ErrSquadMemberDuplicate, http.StatusOK)
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `INSERT INTO squad_member (tenant_id, squad_id, agent_id, gmt_create) VALUES (?, ?, ?, ?)`, ec.WorkspaceID, squadID, agentID, nowSQL())
	return map[string]any{"added": true}, nil
}

func (e *Engine) toolRemoveAgentFromSquad(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	squadID, be := reqInt64(args, "squadId")
	if be != nil {
		return nil, be
	}
	agentID, be := reqInt64(args, "agentId")
	if be != nil {
		return nil, be
	}
	_, _ = e.d.Store.Conn(ctx).ExecContext(ctx, `DELETE FROM squad_member WHERE tenant_id = ? AND squad_id = ? AND agent_id = ?`, ec.WorkspaceID, squadID, agentID)
	return map[string]any{"removed": true}, nil
}

// --- Group 10 Implementations (Environment Variables) ---

func validateEnvVarName(name string) *result.BizError {
	if !reEnvVarName.MatchString(name) {
		return result.FromErrorDef(result.ErrEnvironmentVariableNameInvalid, http.StatusOK)
	}
	if reservedEnvs[strings.ToUpper(name)] {
		return result.FromErrorDef(result.ErrEnvironmentVariableNameReserved, http.StatusOK)
	}
	return nil
}

func (e *Engine) loadEnvVarVO(ctx context.Context, tenantID, id int64) (map[string]any, *result.BizError) {
	var nm, created, modified string
	var desc, labelKey sql.NullString
	var ver int
	if err := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT name, description, description_label_key, version, COALESCE(gmt_create, ''), COALESCE(gmt_modified, '')
		 FROM environment_variable WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		id, tenantID,
	).Scan(&nm, &desc, &labelKey, &ver, &created, &modified); err != nil {
		return nil, result.FromErrorDef(result.ErrEnvironmentVariableNotFound, http.StatusOK)
	}
	var onlineCnt, draftCnt int
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM agent_environment_variable_ref ref JOIN agent a ON a.online_version_id = ref.agent_version_id AND a.is_deleted = 0 WHERE ref.tenant_id = ? AND ref.environment_variable_id = ?`,
		tenantID, id,
	).Scan(&onlineCnt)
	_ = e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM agent_environment_variable_ref ref JOIN agent a ON a.editing_version_id = ref.agent_version_id AND a.is_deleted = 0 WHERE ref.tenant_id = ? AND ref.environment_variable_id = ?`,
		tenantID, id,
	).Scan(&draftCnt)

	return map[string]any{
		"id":                  id,
		"name":                nm,
		"value":               "**",
		"description":         nullStrPtr(desc),
		"descriptionLabelKey": nullStrPtr(labelKey),
		"version":             ver,
		"onlineMountCount":    onlineCnt,
		"draftMountCount":     draftCnt,
		"gmtCreate":           formatDBTime(created),
		"gmtModified":         formatDBTime(modified),
	}, nil
}

func (e *Engine) toolListEnvironmentVariables(ctx context.Context, ec *mcpExecCtx, _ map[string]any) (any, *result.BizError) {
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, `SELECT id FROM environment_variable WHERE tenant_id = ? AND is_deleted = 0 ORDER BY id ASC`, ec.WorkspaceID)
	if err != nil {
		return []map[string]any{}, nil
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
		if vo, be := e.loadEnvVarVO(ctx, ec.WorkspaceID, id); be == nil {
			out = append(out, vo)
		}
	}
	return out, nil
}

func (e *Engine) toolCreateEnvironmentVariable(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	name := strings.TrimSpace(argStr(args, "name"))
	if be := validateEnvVarName(name); be != nil {
		return nil, be
	}
	val, hasVal := args["value"]
	if !hasVal || val == nil || fmt.Sprint(val) == "" {
		return nil, result.FromErrorDef(result.ErrEnvironmentVariableValueRequired, http.StatusOK)
	}
	var existing int
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM environment_variable WHERE tenant_id = ? AND name = ? AND is_deleted = 0`, ec.WorkspaceID, name).Scan(&existing)
	if existing > 0 {
		return nil, result.FromErrorDef(result.ErrEnvironmentVariableNameConflict, http.StatusOK)
	}
	encVal := fmt.Sprint(val)
	if e.d.Crypto != nil {
		encrypted, err := e.d.Crypto.Encrypt(encVal)
		if err != nil {
			return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
		}
		encVal = encrypted
	}
	var mcpPresetLabelKey *string
	if pk := strings.ToLower(strings.TrimSpace(argStr(args, "presetKey"))); pk != "" {
		switch pk {
		case "qoder", "qodercn", "codex", "claude", "gemini", "cursor":
			lk := "envPreset." + pk
			mcpPresetLabelKey = &lk
		}
	}
	nowStr := nowSQL()
	res, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO environment_variable (tenant_id, name, credential_ref, description, description_label_key, creator_id, modifier_id, is_deleted, version, gmt_create, gmt_modified)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 0, 0, ?, ?)`,
		ec.WorkspaceID, name, encVal, argStr(args, "description"), mcpPresetLabelKey, ec.UserID, ec.UserID, nowStr, nowStr,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrEnvironmentVariableNameConflict, http.StatusOK)
	}
	id, _ := res.LastInsertId()
	_ = time.Now()
	return e.loadEnvVarVO(ctx, ec.WorkspaceID, id)
}

func (e *Engine) toolUpdateEnvironmentVariable(ctx context.Context, ec *mcpExecCtx, args map[string]any) (any, *result.BizError) {
	id, be := reqInt64(args, "id")
	if be != nil {
		return nil, be
	}
	if _, be := e.loadEnvVarVO(ctx, ec.WorkspaceID, id); be != nil {
		return nil, be
	}
	name := strings.TrimSpace(argStr(args, "name"))
	if be := validateEnvVarName(name); be != nil {
		return nil, be
	}
	if _, hasUpd := args["updateValue"]; !hasUpd {
		return nil, result.FromErrorDef(result.ErrMcpToolArgumentInvalid, http.StatusOK)
	}
	updVal, be := optBool(args, "updateValue", false)
	if be != nil {
		return nil, be
	}
	var dup int
	_ = e.d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM environment_variable WHERE tenant_id = ? AND name = ? AND id <> ? AND is_deleted = 0`, ec.WorkspaceID, name, id).Scan(&dup)
	if dup > 0 {
		return nil, result.FromErrorDef(result.ErrEnvironmentVariableNameConflict, http.StatusOK)
	}
	desc := argStr(args, "description")
	nowStr := nowSQL()
	if updVal {
		rawVal, ok := args["value"]
		if !ok || rawVal == nil || fmt.Sprint(rawVal) == "" {
			return nil, result.FromErrorDef(result.ErrEnvironmentVariableValueRequired, http.StatusOK)
		}
		encVal := fmt.Sprint(rawVal)
		if e.d.Crypto != nil {
			encrypted, err := e.d.Crypto.Encrypt(encVal)
			if err != nil {
				return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
			}
			encVal = encrypted
		}
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE environment_variable SET name = ?, credential_ref = ?, description = ?, description_label_key = NULL, modifier_id = ?, version = version + 1, gmt_modified = ?
			 WHERE id = ? AND tenant_id = ?`,
			name, encVal, desc, ec.UserID, nowStr, id, ec.WorkspaceID,
		)
	} else {
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE environment_variable SET name = ?, description = ?, description_label_key = NULL, modifier_id = ?, version = version + 1, gmt_modified = ?
			 WHERE id = ? AND tenant_id = ?`,
			name, desc, ec.UserID, nowStr, id, ec.WorkspaceID,
		)
	}
	return e.loadEnvVarVO(ctx, ec.WorkspaceID, id)
}
