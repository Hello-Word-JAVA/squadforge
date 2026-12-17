package phase2

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"strconv"
	"time"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
)

const (
	JobFrontendProjectProbeScheduler     = "job:frontendproject.FrontendProjectProbeScheduler"
	JobLegacyMemoryMigrationTask         = "job:memory.LegacyMemoryMigrationTask"
	JobMemoryImportLifecycleTask         = "job:memory.MemoryImportLifecycleTask"
	JobSquadWorkflowRecoveryTask         = "job:squad.SquadWorkflowRecoveryTask"
	JobWorkspaceBackgroundGovernanceTask = "job:workspace.WorkspaceBackgroundGovernanceTask"
	JobWorkspaceCleanupTask              = "job:workspace.WorkspaceCleanupTask"
)

func registerPhase2Jobs(reg *registry.Registry, d *app.Deps) {
	specs := []struct {
		id       string
		interval time.Duration
		run      func(context.Context, *app.Deps) error
	}{
		{JobFrontendProjectProbeScheduler, 30 * time.Second, RunFrontendProjectProbeSweep},
		{JobLegacyMemoryMigrationTask, 60 * time.Second, RunLegacyMemoryMigrationSweep},
		{JobMemoryImportLifecycleTask, 30 * time.Second, RunMemoryImportLifecycleSweep},
		{JobSquadWorkflowRecoveryTask, 15 * time.Second, RunSquadWorkflowRecoverySweep},
		{JobWorkspaceBackgroundGovernanceTask, 60 * time.Second, RunWorkspaceBackgroundGovernanceSweep},
		{JobWorkspaceCleanupTask, 5 * time.Minute, RunWorkspaceCleanupSweep},
	}
	for _, sp := range specs {
		fn := sp.run
		reg.RegisterJob(registry.JobMeta{
			LedgerID: sp.id,
			Phase:    2,
			Interval: sp.interval,
			Run: func(ctx context.Context) error {
				if d == nil || d.Store == nil {
					return nil
				}
				return fn(ctx, d)
			},
		})
	}
}

// RunFrontendProjectProbeSweep marks stale RUNNING frontend project probes whose lease window expired as FAILED.
func RunFrontendProjectProbeSweep(ctx context.Context, d *app.Deps) error {
	cutoff := time.Now().UTC().Add(-15 * time.Minute).Format("2006-01-02 15:04:05")
	_, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE frontend_project_probe
		 SET status = 'FAILED', error = 'probe timed out', finished_at = CURRENT_TIMESTAMP, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE status IN ('PENDING', 'RUNNING') AND gmt_modified < ?`,
		cutoff,
	)
	return err
}

// RunLegacyMemoryMigrationSweep backfills adopted legacy `memory` rows into `memory_store` / `memory_document` idempotently.
func RunLegacyMemoryMigrationSweep(ctx context.Context, d *app.Deps) error {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, tenant_id, scope, owner_ref, type, title, content_md
		 FROM memory WHERE is_deleted = 0 AND status = 'ADOPTED' ORDER BY id ASC LIMIT 100`,
	)
	if err != nil {
		return err
	}
	type legItem struct {
		id       int64
		tenantID int64
		scope    string
		ownerRef string
		mType    string
		title    string
		content  string
	}
	var list []legItem
	for rows.Next() {
		var it legItem
		var or sql.NullString
		if rows.Scan(&it.id, &it.tenantID, &it.scope, &or, &it.mType, &it.title, &it.content) == nil {
			it.ownerRef = or.String
			list = append(list, it)
		}
	}
	rows.Close()

	for _, it := range list {
		ownerID, _ := strconv.ParseInt(it.ownerRef, 10, 64)
		store, sErr := ensureMemoryStoreForOwner(ctx, d, it.tenantID, 0, it.scope, ownerID, "")
		if sErr != nil || store == nil {
			continue
		}
		docPath := "legacy_" + strconv.FormatInt(it.id, 10) + ".md"
		var exists int
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM memory_document WHERE tenant_id = ? AND store_id = ? AND path = ?`,
			it.tenantID, store.ID, docPath,
		).Scan(&exists)
		if exists > 0 {
			continue
		}
		fullMd := formatTopicMarkdown(it.title, it.mType, "Migrated legacy memory", it.content)
		sum := sha256.Sum256([]byte(fullMd))
		shaHex := hex.EncodeToString(sum[:])
		_, _ = d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO memory_document
			 (tenant_id, store_id, path, content_md, content_sha256, byte_size, modified_at, creator_type, creator_ref, version)
			 VALUES (?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, 'SYSTEM', 'legacy-migration', 1)`,
			it.tenantID, store.ID, docPath, fullMd, shaHex, len(fullMd),
		)
	}
	return nil
}

// RunMemoryImportLifecycleSweep releases expired curation & store maintenance leases.
func RunMemoryImportLifecycleSweep(ctx context.Context, d *app.Deps) error {
	nowStr := time.Now().UTC().Format("2006-01-02 15:04:05")
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE memory_import_snapshot
		 SET status = 'PENDING', curation_lease_id = NULL, curation_lease_until = NULL, gmt_modified = CURRENT_TIMESTAMP
		 WHERE status = 'CURATING' AND curation_lease_until IS NOT NULL AND curation_lease_until < ?`,
		nowStr,
	)
	_, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE memory_store
		 SET maintenance_lease_owner = NULL, maintenance_lease_until = NULL, maintenance_lease_dispatch_id = NULL, gmt_modified = CURRENT_TIMESTAMP
		 WHERE maintenance_lease_until IS NOT NULL AND maintenance_lease_until < ?`,
		nowStr,
	)
	return err
}

// RunSquadWorkflowRecoverySweep fails in-progress squad workflow generations that passed their deadline.
func RunSquadWorkflowRecoverySweep(ctx context.Context, d *app.Deps) error {
	nowStr := time.Now().UTC().Format("2006-01-02 15:04:05")
	_, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE squad_workflow_snapshot
		 SET status = 'FAILED', error_code = 'DEADLINE_EXCEEDED', error_detail = 'generation deadline exceeded',
		     completed_at = CURRENT_TIMESTAMP, row_version = row_version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE status IN ('PENDING', 'RUNNING', 'GENERATING', 'REPAIRING') AND deadline_at IS NOT NULL AND deadline_at < ?`,
		nowStr,
	)
	return err
}

// RunWorkspaceBackgroundGovernanceSweep ensures active workspaces have builtin roles and Chief of Staff seeded.
func RunWorkspaceBackgroundGovernanceSweep(ctx context.Context, d *app.Deps) error {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, owner_id FROM org WHERE is_deleted = 0 AND status = 0 ORDER BY id ASC LIMIT 200`,
	)
	if err != nil {
		return err
	}
	type orgPair struct {
		id      int64
		ownerID int64
	}
	var pairs []orgPair
	for rows.Next() {
		var op orgPair
		if rows.Scan(&op.id, &op.ownerID) == nil {
			pairs = append(pairs, op)
		}
	}
	rows.Close()
	for _, op := range pairs {
		_, _ = seedPlatformAgent(ctx, d, op.id, op.ownerID)
	}
	return nil
}

// RunWorkspaceCleanupSweep purges soft-deleted workspaces past the 30-day recycle-bin retention window.
func RunWorkspaceCleanupSweep(ctx context.Context, d *app.Deps) error {
	cutoff := time.Now().UTC().Add(-30 * 24 * time.Hour).Format("2006-01-02 15:04:05")
	_, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`DELETE FROM org WHERE is_deleted = 1 AND deleted_at IS NOT NULL AND deleted_at < ?`,
		cutoff,
	)
	return err
}
