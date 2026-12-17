package phase8

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/storage"
)

const (
	backupFormatVersion = 2
	backupMaxBytes      = int64(64 * 1024 * 1024)
	backupMaxRows       = 100000
)

type backupRule struct {
	Table     string
	Columns   string
	Predicate string
}

func (r backupRule) sql() string {
	return "SELECT " + r.Columns + " FROM `" + r.Table + "` WHERE " + r.Predicate + " ORDER BY id"
}

var projectBackupRules = []backupRule{
	{Table: "org", Columns: "`id`, `name`, `slug`, `description`, `background`, `owner_id`, `status`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`, `version`", Predicate: "`id` = ? AND is_deleted = 0"},
	{Table: "workspace_role", Columns: "`id`, `tenant_id`, `code`, `name`, `access_level`, `read_only_domains`, `version`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`", Predicate: "`tenant_id` = ? AND is_deleted = 0"},
	{Table: "org_member", Columns: "`id`, `tenant_id`, `user_id`, `status`, `access_level`, `role_id`, `identity_tags`, `forbidden_domains`, `joined_at`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`", Predicate: "`tenant_id` = ? AND is_deleted = 0"},
	{Table: "status_template", Columns: "`id`, `tenant_id`, `work_type`, `name`, `is_default`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`, `version`", Predicate: "`tenant_id` = ? AND is_deleted = 0"},
	{Table: "status_node", Columns: "`id`, `tenant_id`, `template_id`, `code`, `name`, `category`, `sort`, `gmt_create`", Predicate: "`tenant_id` = ?"},
	{Table: "status_transition", Columns: "`id`, `tenant_id`, `template_id`, `from_node_id`, `to_node_id`, `name`, `gmt_create`", Predicate: "`tenant_id` = ?"},
	{Table: "sdlc", Columns: "`id`, `tenant_id`, `name`, `description`, `work_type`, `status`, `is_default`, `entry_step_id`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`, `version`", Predicate: "`tenant_id` = ? AND is_deleted = 0"},
	{Table: "sdlc_step", Columns: "`id`, `tenant_id`, `sdlc_id`, `step_order`, `name`, `kind`, `instruction_md`, `checklist_json`, `gate_policy_json`, `required`, `timeout_seconds`, `retry_budget`, `code`, `handler_type`, `handler_role_ref`, `status_on_enter_code`, `on_success`, `on_fail`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`", Predicate: "`tenant_id` = ? AND is_deleted = 0"},
	{Table: "agent", Columns: "`id`, `tenant_id`, `name`, `avatar_url`, `status`, `online_version_id`, `editing_version_id`, `latest_version_no`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`, `version`", Predicate: "`tenant_id` = ? AND is_deleted = 0"},
	{Table: "agent_version", Columns: "`id`, `tenant_id`, `agent_id`, `version_no`, `status`, `role_name`, `role_code`, `business_background`, `responsibilities`, `sdlc_id`, `identity_json`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`, `version`", Predicate: "`tenant_id` = ? AND is_deleted = 0"},
	{Table: "agent_repo_perm", Columns: "`id`, `tenant_id`, `agent_version_id`, `repo_id`, `perm_level`, `allowed_branch_patterns`, `gmt_create`", Predicate: "`tenant_id` = ?"},
	{Table: "agent_skill", Columns: "`id`, `tenant_id`, `agent_version_id`, `skill_id`, `gmt_create`", Predicate: "`tenant_id` = ?"},
	{Table: "agent_memory_ref", Columns: "`id`, `tenant_id`, `agent_version_id`, `memory_id`, `source`, `gmt_create`", Predicate: "`tenant_id` = ?"},
	{Table: "environment_variable", Columns: "`id`, `tenant_id`, `name`, `credential_ref`, `description`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`, `version`", Predicate: "`tenant_id` = ? AND is_deleted = 0"},
	{Table: "agent_environment_variable_ref", Columns: "`id`, `tenant_id`, `agent_version_id`, `environment_variable_id`, `gmt_create`", Predicate: "`tenant_id` = ?"},
	{Table: "squad", Columns: "`id`, `tenant_id`, `name`, `description`, `owner_id`, `status`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`, `version`", Predicate: "`tenant_id` = ? AND is_deleted = 0"},
	{Table: "squad_member", Columns: "`id`, `tenant_id`, `squad_id`, `agent_id`, `gmt_create`", Predicate: "`tenant_id` = ?"},
	{Table: "repo", Columns: "`id`, `tenant_id`, `name`, `url`, `default_branch`, `description`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`, `version`", Predicate: "`tenant_id` = ? AND is_deleted = 0"},
	{Table: "repo_conclusion", Columns: "`id`, `tenant_id`, `repo_id`, `purpose`, `key_business`, `upstreams`, `downstreams`, `summary_md`, `version`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`", Predicate: "`tenant_id` = ? AND is_deleted = 0"},
	{Table: "repo_relation", Columns: "`id`, `tenant_id`, `from_repo_id`, `to_repo_id`, `relation_type`, `description`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`", Predicate: "`tenant_id` = ? AND is_deleted = 0"},
	{Table: "memory", Columns: "`id`, `tenant_id`, `scope`, `owner_ref`, `type`, `title`, `content_md`, `status`, `source`, `source_ref`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`, `version`", Predicate: "`tenant_id` = ? AND is_deleted = 0"},
	{Table: "skill", Columns: "`id`, `tenant_id`, `type`, `name`, `install_spec`, `description`, `source_type`, `package_oss_ref`, `package_file_name`, `package_size`, `package_md5`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`, `version`", Predicate: "`tenant_id` = ? AND is_deleted = 0"},
	{Table: "squad_template", Columns: "`id`, `tenant_id`, `name`, `description`, `squad_size`, `icon`, `tags`, `content_json`, `status`, `gmt_create`, `gmt_modified`, `is_deleted`", Predicate: "(tenant_id = ? OR tenant_id IS NULL) AND is_deleted = 0"},
	{Table: "executor", Columns: "`id`, `tenant_id`, `agent_id`, `name`, `client_kind`, `launch_config`, `config_version`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`", Predicate: "`tenant_id` = ? AND is_deleted = 0"},
	{Table: "ai_quota", Columns: "`id`, `tenant_id`, `period_type`, `max_calls`, `max_tokens`, `concurrency_limit`, `gmt_create`, `gmt_modified`", Predicate: "`tenant_id` = ?"},
	{Table: "notify_pref", Columns: "`id`, `tenant_id`, `user_id`, `type`, `in_app`, `dingtalk`, `gmt_create`, `gmt_modified`", Predicate: "`tenant_id` = ?"},
	{Table: "system_setting", Columns: "`id`, `tenant_id`, `setting_group`, `setting_key`, CASE WHEN is_secret = 1 THEN NULL ELSE value_json END AS value_json, `is_secret`, `credential_ref`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`", Predicate: "`tenant_id` = ? AND is_deleted = 0"},
	{Table: "external_project_binding", Columns: "`id`, `tenant_id`, `provider`, `external_project_id`, `external_project_name`, `base_url`, `client_key`, `credential_ref`, `region_id`, `writeback_staff_id`, `poll_interval_seconds`, `enabled`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`, `version`", Predicate: "`tenant_id` = ? AND is_deleted = 0"},
	{Table: "external_status_mapping", Columns: "`id`, `tenant_id`, `provider`, `binding_id`, `external_issue_type_id`, `external_status_id`, `external_status_name`, `work_type`, `status_node_id`, `enabled`, `gmt_create`, `gmt_modified`", Predicate: "`tenant_id` = ?"},
	{Table: "feishu_robot_binding", Columns: "`id`, `tenant_id`, `binding_mode`, `platform_config_id`, `group_id`, `route_version`, `app_id`, `agent_id`, `status`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `version`", Predicate: "`tenant_id` = ?"},
	{Table: "dingtalk_robot_binding", Columns: "`id`, `tenant_id`, `binding_mode`, `platform_config_id`, `group_id`, `route_version`, `app_key`, `credential_ref`, `robot_code`, `agent_id`, `transport_mode`, `base_url`, `region_id`, `stream_env`, `status`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`, `version`", Predicate: "`tenant_id` = ? AND is_deleted = 0"},
	{Table: "scheduled_task", Columns: "`id`, `workspace_id`, `name`, `instruction_md`, `squad_id`, `initial_agent_id`, `schedule_type`, `run_at`, `cron_expression`, `timezone`, `session_mode`, `overlap_policy`, `misfire_policy`, `start_deadline_seconds`, `affinity_timeout_seconds`, `status`, `gmt_create`, `gmt_modified`, `creator_id`, `modifier_id`, `is_deleted`, `version`", Predicate: "`workspace_id` = ? AND is_deleted = 0"},
}

type BackupVO struct {
	ID           string  `json:"id"`
	Status       string  `json:"status"`
	OssRef       *string `json:"ossRef"`
	SizeBytes    *int64  `json:"sizeBytes"`
	SHA256       *string `json:"sha256"`
	ErrorMessage *string `json:"errorMessage"`
	CreatedAt    *string `json:"createdAt"`
	FinishedAt   *string `json:"finishedAt"`
}

func (e *Engine) registerBackupRoutes(reg *registry.Registry) {
	handlePhase8(
		reg,
		"backup.ProjectBackupController.create:POST:/api/workspaces/current/backups",
		http.MethodPost,
		"/api/workspaces/current/backups",
		e.handleBackupCreate,
	)
	handlePhase8(
		reg,
		"backup.ProjectBackupController.list:GET:/api/workspaces/current/backups",
		http.MethodGet,
		"/api/workspaces/current/backups",
		e.handleBackupList,
	)
	handlePhase8(
		reg,
		"backup.ProjectBackupController.download:GET:/api/workspaces/current/backups/{id}/download",
		http.MethodGet,
		"/api/workspaces/current/backups/{id}/download",
		e.handleBackupDownload,
	)
}

func (e *Engine) resolveBackupBucket() string {
	if b := strings.TrimSpace(e.d.Config.BackupBucket); b != "" {
		return b
	}
	if b := strings.TrimSpace(e.d.Config.ArtifactBucket); b != "" {
		return b
	}
	return strings.TrimSpace(e.d.Config.DefaultBucket)
}

func (e *Engine) handleBackupCreate(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "ADMIN", "管理项目配置备份")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	bucket := e.resolveBackupBucket()
	if e.d.Storage == nil || bucket == "" {
		result.WriteError(w, r, result.NewKeyedError(
			result.ErrParamInvalid.Code,
			"backup.storage_required",
			nil,
			"请先配置持久化对象存储和 oss.backup-bucket（可回退至 oss.artifact-bucket / oss.bucket）",
			http.StatusBadRequest,
			nil,
		))
		return
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	userID := p.UserID
	backupID := uuid.NewString()
	key := fmt.Sprintf("project-backups/%d/%s.zip", wsID, backupID)
	ref := storage.FormatOssRef(bucket, key)
	createdAt := nowMillisStr()

	_, err := e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO project_backup (id, tenant_id, creator_id, format_version, status, gmt_create)
		 VALUES (?, ?, ?, ?, 'RUNNING', ?)`,
		backupID, wsID, userID, backupFormatVersion, createdAt,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
		return
	}

	archiveBytes, buildErr := e.buildProjectBackupArchive(ctx, wsID, userID, backupID)
	if buildErr != nil {
		_ = e.d.Storage.Delete(ref)
		errMsg := buildErr.Diagnostic
		if errMsg == "" {
			errMsg = "备份失败，请检查数据库、对象存储配置及技能包文件后重试"
		}
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE project_backup SET status = 'FAILED', error_message = ?, gmt_finished = ? WHERE id = ? AND tenant_id = ?`,
			errMsg, nowMillisStr(), backupID, wsID,
		)
		msgKey := buildErr.MessageKey
		if msgKey == "" {
			msgKey = "backup.failed"
		}
		result.WriteError(w, r, result.NewKeyedError(
			result.ErrSystemError.Code,
			msgKey,
			buildErr.Args,
			errMsg,
			http.StatusOK,
			buildErr,
		))
		return
	}

	sum := sha256.Sum256(archiveBytes)
	shaHex := hex.EncodeToString(sum[:])
	if _, putErr := e.d.Storage.Put(bucket, key, archiveBytes); putErr != nil {
		_ = e.d.Storage.Delete(ref)
		errMsg := "备份失败，请检查数据库、对象存储配置及技能包文件后重试"
		_, _ = e.d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE project_backup SET status = 'FAILED', error_message = ?, gmt_finished = ? WHERE id = ? AND tenant_id = ?`,
			errMsg, nowMillisStr(), backupID, wsID,
		)
		result.WriteError(w, r, result.NewKeyedError(
			result.ErrSystemError.Code,
			"backup.failed",
			nil,
			errMsg,
			http.StatusOK,
			putErr,
		))
		return
	}

	_, err = e.d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE project_backup SET status = 'SUCCEEDED', oss_ref = ?, size_bytes = ?, sha256 = ?, gmt_finished = ? WHERE id = ? AND tenant_id = ?`,
		ref, int64(len(archiveBytes)), shaHex, nowMillisStr(), backupID, wsID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
		return
	}

	item, findErr := e.findBackup(ctx, wsID, backupID)
	if findErr != nil {
		result.WriteError(w, r, findErr)
		return
	}
	result.WriteOK(w, item)
}

func (e *Engine) handleBackupList(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "ADMIN", "管理项目配置备份")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	page := httpx.QueryInt(r, "page", 1)
	if page < 1 {
		page = 1
	}
	size := httpx.QueryInt(r, "size", 20)
	if size < 1 {
		size = 1
	}
	if size > 100 {
		size = 100
	}
	offset := int64(page-1) * int64(size)

	rows, err := e.d.Store.Conn(r.Context()).QueryContext(
		r.Context(),
		`SELECT id, status, oss_ref, size_bytes, sha256, error_message, gmt_create, gmt_finished
		 FROM project_backup
		 WHERE tenant_id = ?
		 ORDER BY gmt_create DESC, id DESC
		 LIMIT ? OFFSET ?`,
		p.CurrentWorkspaceID, size, offset,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusOK))
		return
	}
	defer rows.Close()

	list := make([]BackupVO, 0)
	for rows.Next() {
		vo, scanErr := scanBackupRow(rows)
		if scanErr == nil {
			list = append(list, vo)
		}
	}
	result.WriteOK(w, list)
}

func (e *Engine) handleBackupDownload(w http.ResponseWriter, r *http.Request) {
	p, bizErr := requireWorkspace(r, "ADMIN", "管理项目配置备份")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	backupID := strings.TrimSpace(registry.PathParam(r, "id"))
	if backupID == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
		return
	}
	item, findErr := e.findBackup(r.Context(), p.CurrentWorkspaceID, backupID)
	if findErr != nil {
		result.WriteError(w, r, findErr)
		return
	}
	if item.Status != "SUCCEEDED" {
		result.WriteError(w, r, result.NewKeyedError(
			result.ErrConflict.Code,
			"backup.not_succeeded",
			nil,
			"备份尚未成功，无法下载",
			http.StatusConflict,
			nil,
		))
		return
	}
	if item.OssRef == nil || strings.TrimSpace(*item.OssRef) == "" {
		result.WriteError(w, r, result.NewKeyedError(
			result.ErrNotFound.Code,
			"backup.file_missing",
			nil,
			"备份文件已不存在",
			http.StatusOK,
			nil,
		))
		return
	}
	if e.d.Storage == nil {
		result.WriteError(w, r, result.NewKeyedError(
			result.ErrNotFound.Code,
			"backup.file_missing",
			nil,
			"备份文件已不存在",
			http.StatusOK,
			nil,
		))
		return
	}
	if _, err := e.d.Storage.Get(*item.OssRef); err != nil {
		result.WriteError(w, r, result.NewKeyedError(
			result.ErrNotFound.Code,
			"backup.file_missing",
			nil,
			"备份文件已不存在",
			http.StatusOK,
			nil,
		))
		return
	}
	url, err := e.d.Storage.PresignGet(*item.OssRef, 300)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStorageError, http.StatusOK))
		return
	}
	result.WriteOK(w, map[string]string{"url": url})
}

func (e *Engine) findBackup(ctx context.Context, wsID int64, backupID string) (BackupVO, *result.BizError) {
	row := e.d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, status, oss_ref, size_bytes, sha256, error_message, gmt_create, gmt_finished
		 FROM project_backup
		 WHERE tenant_id = ? AND id = ?`,
		wsID, backupID,
	)
	var vo BackupVO
	var ossRef, sha, errMsg, created, finished sql.NullString
	var sizeBytes sql.NullInt64
	if err := row.Scan(&vo.ID, &vo.Status, &ossRef, &sizeBytes, &sha, &errMsg, &created, &finished); err != nil {
		return BackupVO{}, result.FromErrorDef(result.ErrNotFound, http.StatusOK)
	}
	vo.OssRef = nullStrPtr(ossRef)
	vo.SizeBytes = nullInt64Ptr(sizeBytes)
	vo.SHA256 = nullStrPtr(sha)
	vo.ErrorMessage = nullStrPtr(errMsg)
	vo.CreatedAt = nullStrPtr(created)
	vo.FinishedAt = nullStrPtr(finished)
	return vo, nil
}

func scanBackupRow(rows *sql.Rows) (BackupVO, error) {
	var vo BackupVO
	var ossRef, sha, errMsg, created, finished sql.NullString
	var sizeBytes sql.NullInt64
	if err := rows.Scan(&vo.ID, &vo.Status, &ossRef, &sizeBytes, &sha, &errMsg, &created, &finished); err != nil {
		return BackupVO{}, err
	}
	vo.OssRef = nullStrPtr(ossRef)
	vo.SizeBytes = nullInt64Ptr(sizeBytes)
	vo.SHA256 = nullStrPtr(sha)
	vo.ErrorMessage = nullStrPtr(errMsg)
	vo.CreatedAt = nullStrPtr(created)
	vo.FinishedAt = nullStrPtr(finished)
	return vo, nil
}

type orderedFile struct {
	name string
	data []byte
}

func (e *Engine) buildProjectBackupArchive(ctx context.Context, wsID, userID int64, backupID string) ([]byte, *result.BizError) {
	var files []orderedFile
	counts := make(map[string]int, len(projectBackupRules))
	var skills []map[string]any
	var totalBytes int64
	capturedAt := nowISOInstant()

	for _, rule := range projectBackupRules {
		query := fmt.Sprintf("%s LIMIT %d", rule.sql(), backupMaxRows+1)
		rows, err := e.queryTableMapList(ctx, query, wsID)
		if err != nil {
			return nil, result.NewKeyedError(result.ErrSystemError.Code, "backup.failed", nil, err.Error(), http.StatusOK, err)
		}
		if len(rows) > backupMaxRows {
			return nil, result.NewKeyedError(
				result.ErrParamInvalid.Code,
				"backup.rows_limit",
				nil,
				"配置数据过多，超过单表 100000 条备份上限",
				http.StatusBadRequest,
				nil,
			)
		}
		encoded, err := json.MarshalIndent(rows, "", "  ")
		if err != nil {
			return nil, result.NewKeyedError(result.ErrSystemError.Code, "backup.failed", nil, err.Error(), http.StatusOK, err)
		}
		totalBytes += int64(len(encoded))
		if totalBytes > backupMaxBytes {
			return nil, backupSizeLimitError()
		}
		files = append(files, orderedFile{
			name: "config/" + rule.Table + ".json",
			data: encoded,
		})
		counts[rule.Table] = len(rows)
		if rule.Table == "skill" {
			skills = rows
		}
	}

	packages := make([]map[string]string, 0)
	for _, sk := range skills {
		refRaw, _ := sk["package_oss_ref"]
		ref := strings.TrimSpace(anyToString(refRaw))
		if ref == "" {
			continue
		}
		skillIDStr := anyToString(sk["id"])
		if declSize, ok := anyToInt64(sk["package_size"]); ok && totalBytes+declSize > backupMaxBytes {
			return nil, backupSizeLimitError()
		}
		pkgBytes, err := e.d.Storage.Get(ref)
		if err != nil || pkgBytes == nil {
			return nil, result.NewKeyedError(
				result.ErrNotFound.Code,
				"backup.skill_missing",
				[]any{skillIDStr},
				"技能包文件缺失，备份未完成（技能 ID："+skillIDStr+"）",
				http.StatusOK,
				err,
			)
		}
		totalBytes += int64(len(pkgBytes))
		if totalBytes > backupMaxBytes {
			return nil, backupSizeLimitError()
		}
		expMD5 := strings.TrimSpace(anyToString(sk["package_md5"]))
		if expMD5 != "" {
			sumMD5 := md5.Sum(pkgBytes)
			actualMD5 := hex.EncodeToString(sumMD5[:])
			if !strings.EqualFold(expMD5, actualMD5) {
				return nil, result.NewKeyedError(
					result.ErrConflict.Code,
					"backup.skill_corrupt",
					[]any{skillIDStr},
					"技能包校验失败，备份未完成（技能 ID："+skillIDStr+"）",
					http.StatusConflict,
					nil,
				)
			}
		}
		pkgPath := "packages/skill-" + skillIDStr + ".zip"
		files = append(files, orderedFile{name: pkgPath, data: pkgBytes})
		packages = append(packages, map[string]string{
			"skillId":        skillIDStr,
			"originalOssRef": ref,
			"path":           pkgPath,
		})
	}

	checksums := make(map[string]string, len(files))
	for _, f := range files {
		sum := sha256.Sum256(f.data)
		checksums[f.name] = hex.EncodeToString(sum[:])
	}

	manifest := map[string]any{
		"format":        "autowonder-project-config",
		"formatVersion": backupFormatVersion,
		"backupId":      backupID,
		"workspaceId":   strconv.FormatInt(wsID, 10),
		"createdBy":     strconv.FormatInt(userID, 10),
		"capturedAt":    capturedAt,
		"rowCounts":     counts,
		"skillPackages": packages,
		"excluded": []string{
			"workitems", "execution records", "conversations", "reviews",
			"audit and usage records", "access tokens", "plaintext secrets",
		},
		"credentials":  "Secret setting values and callback tokens are omitted; credential_ref values require the original credential store or manual rebinding. Shared group-chat bindings export only non-secret association columns: platform GROUP_CHAT credentials are never included. Free-text configuration is preserved as authored.",
		"restoreNotes": "Configuration export only. IDs and references are preserved. User IDs refer to existing accounts. Shared squad templates are included. Repository source code and external URL resources are not copied. Scheduled tasks must be restored disabled. Shared group-chat bindings are not portable across environments: platform_config_id is environment-local and must be re-selected for the target environment's platform group-chat configuration after restore. LEGACY bot bindings keep their standalone exports unchanged.",
		"sha256":       checksums,
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, result.NewKeyedError(result.ErrSystemError.Code, "backup.failed", nil, err.Error(), http.StatusOK, err)
	}
	files = append(files, orderedFile{name: "manifest.json", data: manifestBytes})

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	fixedEpoch := time.Unix(0, 0).UTC()
	for _, f := range files {
		hdr := &zip.FileHeader{
			Name:     f.name,
			Method:   zip.Deflate,
			Modified: fixedEpoch,
		}
		entryW, err := zw.CreateHeader(hdr)
		if err != nil {
			_ = zw.Close()
			return nil, result.NewKeyedError(result.ErrSystemError.Code, "backup.failed", nil, err.Error(), http.StatusOK, err)
		}
		if _, err := entryW.Write(f.data); err != nil {
			_ = zw.Close()
			return nil, result.NewKeyedError(result.ErrSystemError.Code, "backup.failed", nil, err.Error(), http.StatusOK, err)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, result.NewKeyedError(result.ErrSystemError.Code, "backup.failed", nil, err.Error(), http.StatusOK, err)
	}
	return buf.Bytes(), nil
}

func (e *Engine) queryTableMapList(ctx context.Context, query string, wsID int64) ([]map[string]any, error) {
	rows, err := e.d.Store.Conn(ctx).QueryContext(ctx, query, wsID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0)
	for rows.Next() {
		rawVals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range rawVals {
			ptrs[i] = &rawVals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		rowMap := make(map[string]any, len(cols))
		for i, col := range cols {
			switch v := rawVals[i].(type) {
			case []byte:
				rowMap[col] = string(v)
			default:
				rowMap[col] = v
			}
		}
		out = append(out, rowMap)
	}
	return out, rows.Err()
}

func backupSizeLimitError() *result.BizError {
	return result.NewKeyedError(
		result.ErrParamInvalid.Code,
		"backup.size_limit",
		nil,
		"备份原始数据超过 64 MiB 上限",
		http.StatusBadRequest,
		nil,
	)
}

func anyToString(v any) string {
	if v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case []byte:
		return string(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case int:
		return strconv.Itoa(t)
	case float64:
		return strconv.FormatInt(int64(t), 10)
	default:
		return fmt.Sprint(t)
	}
}

func anyToInt64(v any) (int64, bool) {
	switch t := v.(type) {
	case int64:
		return t, true
	case int:
		return int64(t), true
	case float64:
		return int64(t), true
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}
