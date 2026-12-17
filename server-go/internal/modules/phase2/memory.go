package phase2

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/authctx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

var sharedSecretPatternRe = regexp.MustCompile(`(?i)(sk-[A-Za-z0-9]{20,}|ghp_[A-Za-z0-9]{24,}|AKIA[0-9A-Z]{16}|-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----)`)

type MemoryVO struct {
	ID              int64   `json:"id"`
	TenantID        int64   `json:"tenantId"`
	Scope           string  `json:"scope"`
	OwnerRef        string  `json:"ownerRef"`
	Type            string  `json:"type"`
	Title           string  `json:"title"`
	ContentMd       string  `json:"contentMd"`
	Status          string  `json:"status"`
	Source          string  `json:"source"`
	SourceRef       *string `json:"sourceRef"`
	SourceDedupeKey *string `json:"sourceDedupeKey"`
	CreatorID       *int64  `json:"creatorId"`
	ModifierID      *int64  `json:"modifierId"`
	Version         int     `json:"version"`
	GmtCreate       string  `json:"gmtCreate"`
	GmtModified     string  `json:"gmtModified"`
}

type MemoryGroupVO struct {
	Scope     string     `json:"scope"`
	OwnerRef  string     `json:"ownerRef"`
	OwnerName string     `json:"ownerName"`
	Count     int        `json:"count"`
	Memories  []MemoryVO `json:"memories"`
}

type MemoryStoreVO struct {
	ID              int64  `json:"id"`
	TenantID        int64  `json:"tenantId"`
	Scope           string `json:"scope"`
	OwnerRef        int64  `json:"ownerRef"`
	Name            string `json:"name"`
	CurrentRevision int64  `json:"currentRevision"`
	Status          string `json:"status"`
	CreatorID       *int64 `json:"creatorId"`
	ModifierID      *int64 `json:"modifierId"`
	Version         int    `json:"version"`
	Permission      string `json:"permission,omitempty"`
	GmtCreate       string `json:"gmtCreate"`
	GmtModified     string `json:"gmtModified"`
}

type MemoryDocumentVO struct {
	ID               int64   `json:"id"`
	TenantID         int64   `json:"tenantId"`
	StoreID          int64   `json:"storeId"`
	Path             string  `json:"path"`
	ContentMd        string  `json:"contentMd"`
	ContentSha256    string  `json:"contentSha256"`
	ByteSize         int64   `json:"byteSize"`
	ModifiedAt       string  `json:"modifiedAt"`
	DeletedAt        *string `json:"deletedAt"`
	CreatorType      string  `json:"creatorType"`
	CreatorRef       string  `json:"creatorRef"`
	SourceDispatchID *int64  `json:"sourceDispatchId"`
	SourceSessionID  *string `json:"sourceSessionId"`
	CreatorID        *int64  `json:"creatorId"`
	ModifierID       *int64  `json:"modifierId"`
	Version          int     `json:"version"`
	GmtCreate        string  `json:"gmtCreate"`
	GmtModified      string  `json:"gmtModified"`
	Title            string  `json:"title"`
	MemoryType       string  `json:"memoryType,omitempty"`
	Description      string  `json:"description"`
	DescriptionKind  *string `json:"descriptionKind,omitempty"`
	Body             string  `json:"body"`
}

type MemoryChangeVO struct {
	ID                int64   `json:"id"`
	TenantID          int64   `json:"tenantId"`
	StoreID           int64   `json:"storeId"`
	DocumentID        int64   `json:"documentId"`
	StoreRevision     int64   `json:"storeRevision"`
	Operation         string  `json:"operation"`
	Path              string  `json:"path"`
	DocumentVersion   int     `json:"documentVersion"`
	ContentSha256     *string `json:"contentSha256"`
	ActorType         string  `json:"actorType"`
	ActorRef          string  `json:"actorRef"`
	DispatchID        *int64  `json:"dispatchId"`
	ProviderSessionID *string `json:"providerSessionId"`
	IdempotencyKey    string  `json:"idempotencyKey"`
	GmtCreate         string  `json:"gmtCreate"`
}

type MemoryStoreAclVO struct {
	ID          int64  `json:"id"`
	TenantID    int64  `json:"tenantId"`
	StoreID     int64  `json:"storeId"`
	SubjectType string `json:"subjectType"`
	SubjectRef  string `json:"subjectRef"`
	Permission  string `json:"permission"`
	CreatorID   *int64 `json:"creatorId"`
	ModifierID  *int64 `json:"modifierId"`
	GmtCreate   string `json:"gmtCreate"`
	GmtModified string `json:"gmtModified"`
}

type MemoryDirectoryOwnerVO struct {
	Scope           string   `json:"scope"`
	OwnerRef        int64    `json:"ownerRef"`
	Name            string   `json:"name"`
	SquadNames      []string `json:"squadNames"`
	StoreID         *int64   `json:"storeId"`
	Permission      *string  `json:"permission"`
	CurrentRevision *int64   `json:"currentRevision"`
	CanCreate       bool     `json:"canCreate"`
}

type MemoryDirectoryVO struct {
	Owners    []MemoryDirectoryOwnerVO `json:"owners"`
	Migration map[string]any           `json:"migration"`
}

type MemoryImportSourceVO struct {
	ID                          int64   `json:"id"`
	TenantID                    int64   `json:"tenantId"`
	AgentID                     int64   `json:"agentId"`
	TargetStoreID               int64   `json:"targetStoreId"`
	ProviderFamily              string  `json:"providerFamily"`
	LogicalPath                 string  `json:"logicalPath"`
	InstallationFingerprint     string  `json:"installationFingerprint"`
	LastObservedSanitizedSha256 *string `json:"lastObservedSanitizedSha256"`
	LastImportedSanitizedSha256 *string `json:"lastImportedSanitizedSha256"`
	LastObservedExecutorID      *int64  `json:"lastObservedExecutorId"`
	LastSeenAt                  *string `json:"lastSeenAt"`
	Status                      string  `json:"status"`
	Version                     int     `json:"version"`
	GmtCreate                   string  `json:"gmtCreate"`
	GmtModified                 string  `json:"gmtModified"`
}

type MemoryImportReceiptVO struct {
	ID                     int64   `json:"id"`
	TenantID               int64   `json:"tenantId"`
	AgentID                int64   `json:"agentId"`
	SourceID               int64   `json:"sourceId"`
	SnapshotID             int64   `json:"snapshotId"`
	SanitizedContentSha256 string  `json:"sanitizedContentSha256"`
	CurationDispatchID     *int64  `json:"curationDispatchId"`
	Outcome                string  `json:"outcome"`
	TargetVersionsJSON     *string `json:"targetVersionsJson"`
	RedactionCount         int     `json:"redactionCount"`
	GmtCreate              string  `json:"gmtCreate"`
}

func registerMemoryRoutes(reg *registry.Registry, d *app.Deps) {
	// MemoryController (9 legacy routes)
	handleRoute(reg, "memory.MemoryController.create:POST:/api/memories", http.MethodPost, "/api/memories", func(w http.ResponseWriter, r *http.Request) {
		memLegacyCreate(w, r, d)
	})
	handleRoute(reg, "memory.MemoryController.list:GET:/api/memories", http.MethodGet, "/api/memories", func(w http.ResponseWriter, r *http.Request) {
		memLegacyList(w, r, d)
	})
	handleRoute(reg, "memory.MemoryController.count:GET:/api/memories/count", http.MethodGet, "/api/memories/count", func(w http.ResponseWriter, r *http.Request) {
		memLegacyCount(w, r, d)
	})
	handleRoute(reg, "memory.MemoryController.listGrouped:GET:/api/memories/grouped", http.MethodGet, "/api/memories/grouped", func(w http.ResponseWriter, r *http.Request) {
		memLegacyListGrouped(w, r, d)
	})
	handleRoute(reg, "memory.MemoryController.countGrouped:GET:/api/memories/grouped/count", http.MethodGet, "/api/memories/grouped/count", func(w http.ResponseWriter, r *http.Request) {
		memLegacyCountGrouped(w, r, d)
	})
	handleRoute(reg, "memory.MemoryController.get:GET:/api/memories/{id}", http.MethodGet, "/api/memories/{id}", func(w http.ResponseWriter, r *http.Request) {
		memLegacyGet(w, r, d)
	})
	handleRoute(reg, "memory.MemoryController.update:PUT:/api/memories/{id}", http.MethodPut, "/api/memories/{id}", func(w http.ResponseWriter, r *http.Request) {
		memLegacyUpdate(w, r, d)
	})
	handleRoute(reg, "memory.MemoryController.delete:DELETE:/api/memories/{id}", http.MethodDelete, "/api/memories/{id}", func(w http.ResponseWriter, r *http.Request) {
		memLegacyDelete(w, r, d)
	})
	handleRoute(reg, "memory.MemoryController.importFromArtifact:POST:/api/memories/from-artifact", http.MethodPost, "/api/memories/from-artifact", func(w http.ResponseWriter, r *http.Request) {
		memLegacyImportFromArtifact(w, r, d)
	})

	// MemoryStoreController (9 routes)
	handleRoute(reg, "memory.MemoryStoreController.list:GET:/api/memory-stores", http.MethodGet, "/api/memory-stores", func(w http.ResponseWriter, r *http.Request) {
		memStoreList(w, r, d)
	})
	handleRoute(reg, "memory.MemoryStoreController.create:POST:/api/memory-stores", http.MethodPost, "/api/memory-stores", func(w http.ResponseWriter, r *http.Request) {
		memStoreCreate(w, r, d)
	})
	handleRoute(reg, "memory.MemoryStoreController.archive:DELETE:/api/memory-stores/{storeId}", http.MethodDelete, "/api/memory-stores/{storeId}", func(w http.ResponseWriter, r *http.Request) {
		memStoreArchive(w, r, d)
	})
	handleRoute(reg, "memory.MemoryStoreController.documents:GET:/api/memory-stores/{storeId}/documents", http.MethodGet, "/api/memory-stores/{storeId}/documents", func(w http.ResponseWriter, r *http.Request) {
		memStoreDocuments(w, r, d)
	})
	handleRoute(reg, "memory.MemoryStoreController.mutate:POST:/api/memory-stores/{storeId}/mutations", http.MethodPost, "/api/memory-stores/{storeId}/mutations", func(w http.ResponseWriter, r *http.Request) {
		memStoreMutate(w, r, d)
	})
	handleRoute(reg, "memory.MemoryStoreController.history:GET:/api/memory-stores/{storeId}/history", http.MethodGet, "/api/memory-stores/{storeId}/history", func(w http.ResponseWriter, r *http.Request) {
		memStoreHistory(w, r, d)
	})
	handleRoute(reg, "memory.MemoryStoreController.putAcl:PUT:/api/memory-stores/{storeId}/acls", http.MethodPut, "/api/memory-stores/{storeId}/acls", func(w http.ResponseWriter, r *http.Request) {
		memStorePutAcl(w, r, d)
	})
	handleRoute(reg, "memory.MemoryStoreController.acls:GET:/api/memory-stores/{storeId}/acls", http.MethodGet, "/api/memory-stores/{storeId}/acls", func(w http.ResponseWriter, r *http.Request) {
		memStoreAcls(w, r, d)
	})
	handleRoute(reg, "memory.MemoryStoreController.deleteAcl:DELETE:/api/memory-stores/{storeId}/acls/{aclId}", http.MethodDelete, "/api/memory-stores/{storeId}/acls/{aclId}", func(w http.ResponseWriter, r *http.Request) {
		memStoreDeleteAcl(w, r, d)
	})

	// MemoryDirectoryController (1 route)
	handleRoute(reg, "memory.MemoryDirectoryController.list:GET:/api/memory-stores/directory", http.MethodGet, "/api/memory-stores/directory", func(w http.ResponseWriter, r *http.Request) {
		memDirectoryList(w, r, d)
	})

	// MemoryTopicController (3 routes)
	handleRoute(reg, "memory.MemoryTopicController.create:POST:/api/memory-stores/topics", http.MethodPost, "/api/memory-stores/topics", func(w http.ResponseWriter, r *http.Request) {
		memTopicCreate(w, r, d)
	})
	handleRoute(reg, "memory.MemoryTopicController.update:PUT:/api/memory-stores/{storeId}/topics", http.MethodPut, "/api/memory-stores/{storeId}/topics", func(w http.ResponseWriter, r *http.Request) {
		memTopicUpdate(w, r, d)
	})
	handleRoute(reg, "memory.MemoryTopicController.delete:DELETE:/api/memory-stores/{storeId}/topics", http.MethodDelete, "/api/memory-stores/{storeId}/topics", func(w http.ResponseWriter, r *http.Request) {
		memTopicDelete(w, r, d)
	})

	// MemoryImportAdminController (3 routes)
	handleRoute(reg, "memory.MemoryImportAdminController.listSources:GET:/api/memory-imports", http.MethodGet, "/api/memory-imports", func(w http.ResponseWriter, r *http.Request) {
		memImportListSources(w, r, d)
	})
	handleRoute(reg, "memory.MemoryImportAdminController.listReceipts:GET:/api/memory-imports/{sourceId}/receipts", http.MethodGet, "/api/memory-imports/{sourceId}/receipts", func(w http.ResponseWriter, r *http.Request) {
		memImportListReceipts(w, r, d)
	})
	handleRoute(reg, "memory.MemoryImportAdminController.changeStatus:PUT:/api/memory-imports/{sourceId}/status", http.MethodPut, "/api/memory-imports/{sourceId}/status", func(w http.ResponseWriter, r *http.Request) {
		memImportChangeStatus(w, r, d)
	})

	// DaemonMemoryController (13 routes)
	handleRoute(reg, "memory.DaemonMemoryController.importManifest:POST:/api/daemon/dispatches/{dispatchId}/memory/imports/manifest", http.MethodPost, "/api/daemon/dispatches/{dispatchId}/memory/imports/manifest", func(w http.ResponseWriter, r *http.Request) {
		daemonImportManifest(w, r, d)
	})
	handleRoute(reg, "memory.DaemonMemoryController.importSnapshot:POST:/api/daemon/dispatches/{dispatchId}/memory/imports/snapshots", http.MethodPost, "/api/daemon/dispatches/{dispatchId}/memory/imports/snapshots", func(w http.ResponseWriter, r *http.Request) {
		daemonImportSnapshot(w, r, d)
	})
	handleRoute(reg, "memory.DaemonMemoryController.importCompletion:POST:/api/daemon/dispatches/{dispatchId}/memory/imports/completions", http.MethodPost, "/api/daemon/dispatches/{dispatchId}/memory/imports/completions", func(w http.ResponseWriter, r *http.Request) {
		daemonImportCompletion(w, r, d)
	})
	handleRoute(reg, "memory.DaemonMemoryController.importClaim:POST:/api/daemon/dispatches/{dispatchId}/memory/imports/claims", http.MethodPost, "/api/daemon/dispatches/{dispatchId}/memory/imports/claims", func(w http.ResponseWriter, r *http.Request) {
		daemonImportClaim(w, r, d)
	})
	handleRoute(reg, "memory.DaemonMemoryController.importRelease:POST:/api/daemon/dispatches/{dispatchId}/memory/imports/releases", http.MethodPost, "/api/daemon/dispatches/{dispatchId}/memory/imports/releases", func(w http.ResponseWriter, r *http.Request) {
		daemonImportRelease(w, r, d)
	})
	handleRoute(reg, "memory.DaemonMemoryController.importRenewal:POST:/api/daemon/dispatches/{dispatchId}/memory/imports/renewals", http.MethodPost, "/api/daemon/dispatches/{dispatchId}/memory/imports/renewals", func(w http.ResponseWriter, r *http.Request) {
		daemonImportRenewal(w, r, d)
	})
	handleRoute(reg, "memory.DaemonMemoryController.snapshot:GET:/api/daemon/dispatches/{dispatchId}/memory/snapshot", http.MethodGet, "/api/daemon/dispatches/{dispatchId}/memory/snapshot", func(w http.ResponseWriter, r *http.Request) {
		daemonSnapshot(w, r, d)
	})
	handleRoute(reg, "memory.DaemonMemoryController.claimMaintenance:POST:/api/daemon/dispatches/{dispatchId}/memory/maintenance/claims", http.MethodPost, "/api/daemon/dispatches/{dispatchId}/memory/maintenance/claims", func(w http.ResponseWriter, r *http.Request) {
		daemonClaimMaintenance(w, r, d)
	})
	handleRoute(reg, "memory.DaemonMemoryController.renewMaintenance:POST:/api/daemon/dispatches/{dispatchId}/memory/maintenance/renewals", http.MethodPost, "/api/daemon/dispatches/{dispatchId}/memory/maintenance/renewals", func(w http.ResponseWriter, r *http.Request) {
		daemonRenewMaintenance(w, r, d)
	})
	handleRoute(reg, "memory.DaemonMemoryController.releaseMaintenance:POST:/api/daemon/dispatches/{dispatchId}/memory/maintenance/releases", http.MethodPost, "/api/daemon/dispatches/{dispatchId}/memory/maintenance/releases", func(w http.ResponseWriter, r *http.Request) {
		daemonReleaseMaintenance(w, r, d)
	})
	handleRoute(reg, "memory.DaemonMemoryController.changes:GET:/api/daemon/dispatches/{dispatchId}/memory/changes", http.MethodGet, "/api/daemon/dispatches/{dispatchId}/memory/changes", func(w http.ResponseWriter, r *http.Request) {
		daemonChanges(w, r, d)
	})
	handleRoute(reg, "memory.DaemonMemoryController.mutate:POST:/api/daemon/dispatches/{dispatchId}/memory/mutations", http.MethodPost, "/api/daemon/dispatches/{dispatchId}/memory/mutations", func(w http.ResponseWriter, r *http.Request) {
		daemonMutate(w, r, d)
	})
	handleRoute(reg, "memory.DaemonMemoryController.recall:POST:/api/daemon/dispatches/{dispatchId}/memory/recalls", http.MethodPost, "/api/daemon/dispatches/{dispatchId}/memory/recalls", func(w http.ResponseWriter, r *http.Request) {
		daemonRecall(w, r, d)
	})
}

// ============================================================================
// Legacy MemoryController (9 routes on `memory` table)
// ============================================================================

func scanLegacyMemoryRow(scanner interface{ Scan(dest ...any) error }) (*MemoryVO, error) {
	var vo MemoryVO
	var ownerRef, srcRef, dedupe sql.NullString
	var cID, mID sql.NullInt64
	err := scanner.Scan(
		&vo.ID, &vo.TenantID, &vo.Scope, &ownerRef, &vo.Type, &vo.Title, &vo.ContentMd,
		&vo.Status, &vo.Source, &srcRef, &dedupe, &cID, &mID, &vo.Version, &vo.GmtCreate, &vo.GmtModified,
	)
	if err != nil {
		return nil, err
	}
	vo.OwnerRef = ownerRef.String
	vo.SourceRef = nullStrPtr(srcRef)
	vo.SourceDedupeKey = nullStrPtr(dedupe)
	vo.CreatorID = nullInt64Ptr(cID)
	vo.ModifierID = nullInt64Ptr(mID)
	return &vo, nil
}

func loadLegacyMemoryVO(ctx context.Context, d *app.Deps, wsID, id int64) (*MemoryVO, *result.BizError) {
	row := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, tenant_id, scope, owner_ref, type, title, content_md, status, source, source_ref, source_dedupe_key,
		        creator_id, modifier_id, version, gmt_create, gmt_modified
		 FROM memory WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		id, wsID,
	)
	vo, err := scanLegacyMemoryRow(row)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrMemoryNotFound, http.StatusOK)
	}
	return vo, nil
}

func memLegacyCreate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "memory.create", "MEMORY")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Scope     string `json:"scope"`
		OwnerRef  string `json:"ownerRef"`
		Type      string `json:"type"`
		Title     string `json:"title"`
		ContentMd string `json:"contentMd"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrMemoryTitleRequired, http.StatusOK))
		return
	}
	scope := strings.ToUpper(strings.TrimSpace(req.Scope))
	if scope == "" {
		scope = "ORG"
	}
	ownerRef := strings.TrimSpace(req.OwnerRef)
	if scope == "ORG" || ownerRef == "" {
		ownerRef = "0"
	}
	mType := strings.ToUpper(strings.TrimSpace(req.Type))
	if mType == "" {
		mType = "KNOWLEDGE"
	}

	res, err := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO memory (tenant_id, scope, owner_ref, type, title, content_md, status, source, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, ?, ?, ?, ?, ?, 'ADOPTED', 'MANUAL', ?, ?, 0, 0)`,
		p.CurrentWorkspaceID, scope, ownerRef, mType, title, req.ContentMd, p.UserID, p.UserID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	id, _ := res.LastInsertId()
	vo, _ := loadLegacyMemoryVO(r.Context(), d, p.CurrentWorkspaceID, id)
	result.WriteOK(w, vo)
}

func buildLegacyMemoryFilter(r *http.Request, wsID int64) (string, []any) {
	where := `WHERE tenant_id = ? AND is_deleted = 0`
	args := []any{wsID}
	if sc := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("scope"))); sc != "" {
		where += ` AND scope = ?`
		args = append(args, sc)
	}
	if or := strings.TrimSpace(r.URL.Query().Get("ownerRef")); or != "" {
		where += ` AND owner_ref = ?`
		args = append(args, or)
	}
	if st := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("status"))); st != "" {
		where += ` AND status = ?`
		args = append(args, st)
	}
	if tp := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("type"))); tp != "" {
		where += ` AND type = ?`
		args = append(args, tp)
	}
	if kw := strings.TrimSpace(r.URL.Query().Get("keyword")); kw != "" {
		like := "%" + kw + "%"
		where += ` AND (title LIKE ? OR content_md LIKE ?)`
		args = append(args, like, like)
	}
	return where, args
}

func memLegacyList(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "memory.list", "MEMORY")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	where, args := buildLegacyMemoryFilter(r, p.CurrentWorkspaceID)
	rows, err := d.Store.Conn(r.Context()).QueryContext(
		r.Context(),
		`SELECT id, tenant_id, scope, owner_ref, type, title, content_md, status, source, source_ref, source_dedupe_key,
		        creator_id, modifier_id, version, gmt_create, gmt_modified
		 FROM memory `+where+` ORDER BY id DESC LIMIT 200`,
		args...,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()
	out := make([]MemoryVO, 0)
	for rows.Next() {
		if vo, sErr := scanLegacyMemoryRow(rows); sErr == nil {
			out = append(out, *vo)
		}
	}
	result.WriteOK(w, out)
}

func memLegacyCount(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "memory.count", "MEMORY")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	where, args := buildLegacyMemoryFilter(r, p.CurrentWorkspaceID)
	var cnt int64
	_ = d.Store.Conn(r.Context()).QueryRowContext(r.Context(), `SELECT COUNT(1) FROM memory `+where, args...).Scan(&cnt)
	result.WriteOK(w, cnt)
}

func memLegacyListGrouped(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "memory.listGrouped", "MEMORY")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	where, args := buildLegacyMemoryFilter(r, p.CurrentWorkspaceID)
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, tenant_id, scope, owner_ref, type, title, content_md, status, source, source_ref, source_dedupe_key,
		        creator_id, modifier_id, version, gmt_create, gmt_modified
		 FROM memory `+where+` ORDER BY id DESC`,
		args...,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()

	grouped := make(map[string]*MemoryGroupVO)
	var order []string
	for rows.Next() {
		vo, sErr := scanLegacyMemoryRow(rows)
		if sErr != nil {
			continue
		}
		key := vo.Scope + ":" + vo.OwnerRef
		g, ok := grouped[key]
		if !ok {
			g = &MemoryGroupVO{
				Scope:     vo.Scope,
				OwnerRef:  vo.OwnerRef,
				OwnerName: resolveOwnerDisplayName(ctx, d, p.CurrentWorkspaceID, vo.Scope, vo.OwnerRef),
				Memories:  []MemoryVO{},
			}
			grouped[key] = g
			order = append(order, key)
		}
		g.Memories = append(g.Memories, *vo)
		g.Count = len(g.Memories)
	}
	out := make([]MemoryGroupVO, 0, len(order))
	for _, k := range order {
		out = append(out, *grouped[k])
	}
	result.WriteOK(w, out)
}

func memLegacyCountGrouped(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "memory.countGrouped", "MEMORY")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	where, args := buildLegacyMemoryFilter(r, p.CurrentWorkspaceID)
	rows, err := d.Store.Conn(r.Context()).QueryContext(
		r.Context(),
		`SELECT scope, COUNT(1) FROM memory `+where+` GROUP BY scope`,
		args...,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()
	counts := map[string]int64{"ORG": 0, "SQUAD": 0, "AGENT": 0, "TOTAL": 0}
	for rows.Next() {
		var sc string
		var cnt int64
		if rows.Scan(&sc, &cnt) == nil {
			counts[sc] = cnt
			counts["TOTAL"] += cnt
		}
	}
	result.WriteOK(w, counts)
}

func resolveOwnerDisplayName(ctx context.Context, d *app.Deps, wsID int64, scope, ownerRef string) string {
	switch scope {
	case "ORG":
		return "组织共享记忆"
	case "SQUAD":
		var nm string
		id, _ := strconv.ParseInt(ownerRef, 10, 64)
		_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT name FROM squad WHERE id = ? AND tenant_id = ?`, id, wsID).Scan(&nm)
		if nm != "" {
			return nm
		}
		return "Squad #" + ownerRef
	case "AGENT":
		var nm string
		id, _ := strconv.ParseInt(ownerRef, 10, 64)
		_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT name FROM agent WHERE id = ? AND tenant_id = ?`, id, wsID).Scan(&nm)
		if nm != "" {
			return nm
		}
		return "Agent #" + ownerRef
	default:
		return ownerRef
	}
}

func memLegacyGet(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "memory.get", "MEMORY")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	vo, loadErr := loadLegacyMemoryVO(r.Context(), d, p.CurrentWorkspaceID, id)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	result.WriteOK(w, vo)
}

func memLegacyUpdate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "memory.update", "MEMORY")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	cur, loadErr := loadLegacyMemoryVO(ctx, d, wsID, id)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}

	var req struct {
		Scope     *string `json:"scope"`
		OwnerRef  *string `json:"ownerRef"`
		Type      *string `json:"type"`
		Title     *string `json:"title"`
		ContentMd *string `json:"contentMd"`
		Version   *int    `json:"version"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	if req.Version != nil && *req.Version != cur.Version {
		result.WriteError(w, r, result.FromErrorDef(result.ErrMemoryVersionConflict, http.StatusOK))
		return
	}
	newTitle := cur.Title
	if req.Title != nil {
		newTitle = strings.TrimSpace(*req.Title)
		if newTitle == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrMemoryTitleRequired, http.StatusOK))
			return
		}
	}
	newContent := cur.ContentMd
	if req.ContentMd != nil {
		newContent = *req.ContentMd
	}
	newType := cur.Type
	if req.Type != nil && strings.TrimSpace(*req.Type) != "" {
		newType = strings.ToUpper(strings.TrimSpace(*req.Type))
	}
	newScope := cur.Scope
	newOwner := cur.OwnerRef
	if req.Scope != nil && strings.ToUpper(strings.TrimSpace(*req.Scope)) != cur.Scope {
		if cur.Status != "ADOPTED" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrMemoryScopeChangeNotAdopted, http.StatusOK))
			return
		}
		newScope = strings.ToUpper(strings.TrimSpace(*req.Scope))
	}
	if req.OwnerRef != nil {
		newOwner = strings.TrimSpace(*req.OwnerRef)
	}
	if newScope == "ORG" {
		newOwner = "0"
	}

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE memory
		 SET scope = ?, owner_ref = ?, type = ?, title = ?, content_md = ?,
		     modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND version = ? AND is_deleted = 0`,
		newScope, newOwner, newType, newTitle, newContent, p.UserID, id, wsID, cur.Version,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrMemoryVersionConflict, http.StatusOK))
		return
	}
	vo, _ := loadLegacyMemoryVO(ctx, d, wsID, id)
	result.WriteOK(w, vo)
}

func memLegacyDelete(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "memory.delete", "MEMORY")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	if _, loadErr := loadLegacyMemoryVO(ctx, d, wsID, id); loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	var inUse int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1)
		 FROM agent_memory_ref mr
		 INNER JOIN agent_version av ON av.id = mr.agent_version_id AND av.is_deleted = 0
		 INNER JOIN agent a ON a.id = av.agent_id AND a.is_deleted = 0
		 WHERE mr.tenant_id = ? AND mr.memory_id = ?`,
		wsID, id,
	).Scan(&inUse)
	if inUse > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrMemoryDeleteInUse, http.StatusOK))
		return
	}
	_, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE memory SET is_deleted = 1, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		p.UserID, id, wsID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	result.WriteOK[any](w, nil)
}

func memLegacyImportFromArtifact(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "memory.importFromArtifact", "MEMORY")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		ArtifactID int64   `json:"artifactId"`
		Title      *string `json:"title"`
		Scope      string  `json:"scope"`
		OwnerRef   string  `json:"ownerRef"`
		Type       string  `json:"type"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	var artName, ossRef string
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT name, oss_ref FROM artifact WHERE id = ? AND tenant_id = ?`,
		req.ArtifactID, wsID,
	).Scan(&artName, &ossRef)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrArtifactNotFound, http.StatusOK))
		return
	}
	content := ""
	if raw, gErr := d.Storage.Get(ossRef); gErr == nil {
		content = string(raw)
	}
	title := artName
	if req.Title != nil && strings.TrimSpace(*req.Title) != "" {
		title = strings.TrimSpace(*req.Title)
	}
	scope := strings.ToUpper(strings.TrimSpace(req.Scope))
	if scope == "" {
		scope = "ORG"
	}
	ownerRef := strings.TrimSpace(req.OwnerRef)
	if scope == "ORG" || ownerRef == "" {
		ownerRef = "0"
	}
	mType := strings.ToUpper(strings.TrimSpace(req.Type))
	if mType == "" {
		mType = "KNOWLEDGE"
	}
	srcRef := strconv.FormatInt(req.ArtifactID, 10)
	res, insErr := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO memory (tenant_id, scope, owner_ref, type, title, content_md, status, source, source_ref, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, ?, ?, ?, ?, ?, 'ADOPTED', 'ARTIFACT', ?, ?, ?, 0, 0)`,
		wsID, scope, ownerRef, mType, title, content, srcRef, p.UserID, p.UserID,
	)
	if insErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	id, _ := res.LastInsertId()
	vo, _ := loadLegacyMemoryVO(ctx, d, wsID, id)
	result.WriteOK(w, vo)
}

// ============================================================================
// Document Memory Store, Topic, Directory, Import Admin & Daemon Memory APIs
// ============================================================================

func permRank(perm string) int {
	switch strings.ToUpper(strings.TrimSpace(perm)) {
	case "ADMIN":
		return 3
	case "WRITE":
		return 2
	case "READ":
		return 1
	default:
		return 0
	}
}

func resolveUserStorePermission(ctx context.Context, d *app.Deps, p *authctx.Principal, store *MemoryStoreVO) string {
	if p.IsAdmin || strings.EqualFold(p.WorkspaceRole, "ADMIN") {
		return "ADMIN"
	}
	best := "READ"
	if strings.EqualFold(p.WorkspaceRole, "READ_WRITE") {
		roMap := loadMemberReadOnlyDomains(ctx, d, p.CurrentWorkspaceID, p.UserID)
		if !roMap["MEMORY_STORE"] && !roMap["MEMORY"] {
			best = "WRITE"
		}
	}
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT subject_type, subject_ref, permission FROM memory_store_acl WHERE tenant_id = ? AND store_id = ?`,
		store.TenantID, store.ID,
	)
	if err == nil {
		defer rows.Close()
		uidStr := strconv.FormatInt(p.UserID, 10)
		for rows.Next() {
			var sType, sRef, perm string
			if rows.Scan(&sType, &sRef, &perm) == nil {
				if (sType == "USER" && sRef == uidStr) || (sType == "ROLE" && strings.EqualFold(sRef, p.WorkspaceRole)) {
					if permRank(perm) > permRank(best) {
						best = strings.ToUpper(perm)
					}
				}
			}
		}
	}
	return best
}

func loadMemoryStoreByID(ctx context.Context, d *app.Deps, wsID, storeID int64) (*MemoryStoreVO, *result.BizError) {
	var vo MemoryStoreVO
	var cID, mID sql.NullInt64
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, tenant_id, scope, owner_ref, name, current_revision, status, creator_id, modifier_id, version, gmt_create, gmt_modified
		 FROM memory_store
		 WHERE id = ? AND tenant_id = ? AND status = 'ACTIVE'`,
		storeID, wsID,
	).Scan(
		&vo.ID, &vo.TenantID, &vo.Scope, &vo.OwnerRef, &vo.Name, &vo.CurrentRevision,
		&vo.Status, &cID, &mID, &vo.Version, &vo.GmtCreate, &vo.GmtModified,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrNotFound, http.StatusNotFound)
	}
	vo.CreatorID = nullInt64Ptr(cID)
	vo.ModifierID = nullInt64Ptr(mID)
	return &vo, nil
}

func ensureMemoryStoreForOwner(ctx context.Context, d *app.Deps, wsID, actorID int64, scope string, ownerRef int64, customName string) (*MemoryStoreVO, *result.BizError) {
	sc := strings.ToUpper(strings.TrimSpace(scope))
	switch sc {
	case "ORG":
		ownerRef = 0
		if customName == "" {
			customName = "组织共享记忆"
		}
	case "SQUAD":
		if ownerRef <= 0 {
			return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
		var sqName string
		if err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT name FROM squad WHERE id = ? AND tenant_id = ? AND is_deleted = 0`, ownerRef, wsID).Scan(&sqName); err != nil {
			return nil, result.FromErrorDef(result.ErrSquadNotFound, http.StatusBadRequest)
		}
		if customName == "" {
			customName = sqName
		}
	case "AGENT":
		if ownerRef <= 0 {
			return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
		var agName string
		if err := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT name FROM agent WHERE id = ? AND tenant_id = ? AND is_deleted = 0`, ownerRef, wsID).Scan(&agName); err != nil {
			return nil, result.FromErrorDef(result.ErrAgentNotFound, http.StatusBadRequest)
		}
		if customName == "" {
			customName = agName
		}
	default:
		return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}

	var existingID int64
	var existingStatus string
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, status FROM memory_store WHERE tenant_id = ? AND scope = ? AND owner_ref = ? LIMIT 1`,
		wsID, sc, ownerRef,
	).Scan(&existingID, &existingStatus)
	if err == nil && existingID > 0 {
		if existingStatus != "ACTIVE" {
			_, _ = d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE memory_store SET status = 'ACTIVE', name = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`,
				customName, actorID, existingID,
			)
		}
		return loadMemoryStoreByID(ctx, d, wsID, existingID)
	}

	res, insErr := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO memory_store (tenant_id, scope, owner_ref, name, current_revision, status, creator_id, modifier_id, version)
		 VALUES (?, ?, ?, ?, 0, 'ACTIVE', ?, ?, 0)`,
		wsID, sc, ownerRef, customName, actorID, actorID,
	)
	if insErr != nil {
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id FROM memory_store WHERE tenant_id = ? AND scope = ? AND owner_ref = ? LIMIT 1`,
			wsID, sc, ownerRef,
		).Scan(&existingID)
		return loadMemoryStoreByID(ctx, d, wsID, existingID)
	}
	newID, _ := res.LastInsertId()
	return loadMemoryStoreByID(ctx, d, wsID, newID)
}

func validateMemoryDocPath(raw string) (string, *result.BizError) {
	p := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	p = strings.TrimPrefix(p, "./")
	if p == "" || len(p) > 255 || strings.HasPrefix(p, "/") || strings.Contains(p, "..") || !strings.HasSuffix(p, ".md") {
		return "", result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}
	parts := strings.Split(p, "/")
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return "", result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
	}
	return p, nil
}

func describeMemoryDocument(vo *MemoryDocumentVO) {
	vo.DescriptionKind = nil
	vo.Title = vo.Path
	vo.Body = vo.ContentMd
	if vo.Path == "MEMORY.md" {
		return
	}
	norm := strings.ReplaceAll(vo.ContentMd, "\r\n", "\n")
	trimmed := strings.TrimLeft(norm, "\ufeff \t\n")
	if !strings.HasPrefix(trimmed, "---\n") {
		warn := "METADATA_PARSE_WARNING"
		vo.Description = "元信息无法解析，可在文件详情中查看原文"
		vo.DescriptionKind = &warn
		return
	}
	rest := trimmed[4:]
	endIdx := strings.Index(rest, "\n---")
	if endIdx < 0 {
		warn := "METADATA_PARSE_WARNING"
		vo.Description = "元信息无法解析，可在文件详情中查看原文"
		vo.DescriptionKind = &warn
		return
	}
	fmStr := rest[:endIdx]
	bodyStr := strings.TrimPrefix(rest[endIdx+4:], "\n")
	var meta map[string]any
	if err := yaml.Unmarshal([]byte(fmStr), &meta); err != nil || meta == nil {
		warn := "METADATA_PARSE_WARNING"
		vo.Description = "元信息无法解析，可在文件详情中查看原文"
		vo.DescriptionKind = &warn
		return
	}
	if t, ok := meta["title"].(string); ok && strings.TrimSpace(t) != "" {
		vo.Title = strings.TrimSpace(t)
	} else if n, ok := meta["name"].(string); ok && strings.TrimSpace(n) != "" {
		vo.Title = strings.TrimSpace(n)
	}
	if tp, ok := meta["type"].(string); ok && strings.TrimSpace(tp) != "" {
		vo.MemoryType = strings.TrimSpace(tp)
	} else if nested, ok := meta["metadata"].(map[string]any); ok {
		if ntp, ok := nested["type"].(string); ok && strings.TrimSpace(ntp) != "" {
			vo.MemoryType = strings.TrimSpace(ntp)
		}
	}
	if vo.MemoryType == "" {
		vo.MemoryType = "reference"
	}
	if ds, ok := meta["description"].(string); ok {
		vo.Description = strings.TrimSpace(ds)
	}
	vo.Body = strings.TrimLeft(bodyStr, "\n")
}

func scanMemoryDocumentRow(scanner interface{ Scan(dest ...any) error }) (*MemoryDocumentVO, error) {
	var vo MemoryDocumentVO
	var delAt, srcSid sql.NullString
	var srcDid, cID, mID sql.NullInt64
	err := scanner.Scan(
		&vo.ID, &vo.TenantID, &vo.StoreID, &vo.Path, &vo.ContentMd, &vo.ContentSha256,
		&vo.ByteSize, &vo.ModifiedAt, &delAt, &vo.CreatorType, &vo.CreatorRef,
		&srcDid, &srcSid, &cID, &mID, &vo.Version, &vo.GmtCreate, &vo.GmtModified,
	)
	if err != nil {
		return nil, err
	}
	vo.DeletedAt = nullStrPtr(delAt)
	vo.SourceDispatchID = nullInt64Ptr(srcDid)
	vo.SourceSessionID = nullStrPtr(srcSid)
	vo.CreatorID = nullInt64Ptr(cID)
	vo.ModifierID = nullInt64Ptr(mID)
	describeMemoryDocument(&vo)
	return &vo, nil
}

func loadActiveMemoryDocument(ctx context.Context, d *app.Deps, wsID, storeID int64, docPath string) (*MemoryDocumentVO, error) {
	row := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, tenant_id, store_id, path, content_md, content_sha256, byte_size, modified_at, deleted_at,
		        creator_type, creator_ref, source_dispatch_id, source_session_id, creator_id, modifier_id, version, gmt_create, gmt_modified
		 FROM memory_document
		 WHERE tenant_id = ? AND store_id = ? AND path = ? AND deleted_at IS NULL`,
		wsID, storeID, docPath,
	)
	return scanMemoryDocumentRow(row)
}

type memoryMutateParams struct {
	Operation         string
	Path              string
	NewPath           string
	ContentMd         string
	ExpectedVersion   *int
	IdempotencyKey    string
	ActorType         string
	ActorRef          string
	ActorUserID       *int64
	DispatchID        *int64
	ProviderSessionID *string
}

func applyStoreDocumentMutation(txCtx context.Context, d *app.Deps, store *MemoryStoreVO, mp memoryMutateParams) (*MemoryDocumentVO, *result.BizError) {
	op := strings.ToUpper(strings.TrimSpace(mp.Operation))
	if op != "CREATE" && op != "UPDATE" && op != "DELETE" {
		return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}
	docPath, pErr := validateMemoryDocPath(mp.Path)
	if pErr != nil {
		return nil, pErr
	}
	targetPath := docPath
	if strings.TrimSpace(mp.NewPath) != "" {
		var npErr *result.BizError
		targetPath, npErr = validateMemoryDocPath(mp.NewPath)
		if npErr != nil {
			return nil, npErr
		}
	}

	if op != "DELETE" && (store.Scope == "ORG" || store.Scope == "SQUAD") {
		if sharedSecretPatternRe.MatchString(mp.ContentMd) {
			return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "memory.secret_detected", nil, "共享记忆中检测到疑似密钥或令牌，禁止写入", http.StatusBadRequest, nil)
		}
	}
	if op == "DELETE" && docPath == "MEMORY.md" {
		return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}

	idemKey := strings.TrimSpace(mp.IdempotencyKey)
	if idemKey == "" {
		idemKey = uuid.NewString()
	}
	fpSum := sha256.Sum256([]byte(op + "|" + docPath + "|" + targetPath + "|" + mp.ContentMd))
	reqFP := hex.EncodeToString(fpSum[:])

	// Idempotency check
	var prevDocID int64
	var prevFP string
	err := d.Store.Conn(txCtx).QueryRowContext(
		txCtx,
		`SELECT document_id, request_fingerprint FROM memory_change
		 WHERE tenant_id = ? AND store_id = ? AND actor_type = ? AND actor_ref = ? AND idempotency_key = ? LIMIT 1`,
		store.TenantID, store.ID, mp.ActorType, mp.ActorRef, idemKey,
	).Scan(&prevDocID, &prevFP)
	if err == nil && prevDocID > 0 {
		if prevFP != reqFP {
			return nil, result.FromErrorDef(result.ErrConflict, http.StatusConflict)
		}
		row := d.Store.Conn(txCtx).QueryRowContext(
			txCtx,
			`SELECT id, tenant_id, store_id, path, content_md, content_sha256, byte_size, modified_at, deleted_at,
			        creator_type, creator_ref, source_dispatch_id, source_session_id, creator_id, modifier_id, version, gmt_create, gmt_modified
			 FROM memory_document WHERE id = ?`,
			prevDocID,
		)
		doc, _ := scanMemoryDocumentRow(row)
		return doc, nil
	}

	// Check existing row at docPath (including soft-deleted row because `uk_memory_document_path` is on `(tenant_id, store_id, path)`)
	var existingID int64
	var existingVer int
	var existingDel sql.NullString
	rowErr := d.Store.Conn(txCtx).QueryRowContext(
		txCtx,
		`SELECT id, version, deleted_at FROM memory_document WHERE tenant_id = ? AND store_id = ? AND path = ?`,
		store.TenantID, store.ID, docPath,
	).Scan(&existingID, &existingVer, &existingDel)

	sum := sha256.Sum256([]byte(mp.ContentMd))
	shaHex := hex.EncodeToString(sum[:])
	byteSize := int64(len(mp.ContentMd))

	var finalDocID int64
	var finalDocVer int
	var shaPtr *string

	switch op {
	case "CREATE":
		if rowErr == nil && !existingDel.Valid {
			return nil, result.NewKeyedError(result.ErrConflict.Code, "memory.topic.conflict_refresh", nil, "记忆已存在或已被修改，请刷新后重试", http.StatusConflict, nil)
		}
		if rowErr == nil && existingDel.Valid {
			finalDocID = existingID
			finalDocVer = existingVer + 1
			_, uErr := d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`UPDATE memory_document
				 SET content_md = ?, content_sha256 = ?, byte_size = ?, modified_at = CURRENT_TIMESTAMP, deleted_at = NULL,
				     creator_type = ?, creator_ref = ?, source_dispatch_id = ?, source_session_id = ?,
				     modifier_id = ?, version = ?, gmt_modified = CURRENT_TIMESTAMP
				 WHERE id = ?`,
				mp.ContentMd, shaHex, byteSize, mp.ActorType, mp.ActorRef, mp.DispatchID, mp.ProviderSessionID,
				mp.ActorUserID, finalDocVer, existingID,
			)
			if uErr != nil {
				return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
			}
		} else {
			res, insErr := d.Store.Conn(txCtx).ExecContext(
				txCtx,
				`INSERT INTO memory_document
				 (tenant_id, store_id, path, content_md, content_sha256, byte_size, modified_at, deleted_at,
				  creator_type, creator_ref, source_dispatch_id, source_session_id, creator_id, modifier_id, version)
				 VALUES (?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, NULL, ?, ?, ?, ?, ?, ?, 1)`,
				store.TenantID, store.ID, targetPath, mp.ContentMd, shaHex, byteSize,
				mp.ActorType, mp.ActorRef, mp.DispatchID, mp.ProviderSessionID, mp.ActorUserID, mp.ActorUserID,
			)
			if insErr != nil {
				return nil, result.NewKeyedError(result.ErrConflict.Code, "memory.topic.conflict_refresh", nil, "记忆已存在或已被修改，请刷新后重试", http.StatusConflict, insErr)
			}
			finalDocID, _ = res.LastInsertId()
			finalDocVer = 1
		}
		shaPtr = &shaHex

	case "UPDATE":
		if rowErr != nil || existingDel.Valid {
			return nil, result.NewKeyedError(result.ErrConflict.Code, "memory.topic.conflict_refresh", nil, "记忆不存在或已被删除，请刷新后重试", http.StatusConflict, nil)
		}
		if mp.ExpectedVersion != nil && *mp.ExpectedVersion != existingVer {
			return nil, result.NewKeyedError(result.ErrConflict.Code, "memory.topic.conflict_refresh", nil, "记忆已被修改，请刷新后重试", http.StatusConflict, nil)
		}
		if targetPath != docPath {
			var collision int
			_ = d.Store.Conn(txCtx).QueryRowContext(
				txCtx,
				`SELECT COUNT(1) FROM memory_document WHERE tenant_id = ? AND store_id = ? AND path = ? AND id <> ?`,
				store.TenantID, store.ID, targetPath, existingID,
			).Scan(&collision)
			if collision > 0 {
				return nil, result.NewKeyedError(result.ErrConflict.Code, "memory.topic.conflict_refresh", nil, "目标路径已存在", http.StatusConflict, nil)
			}
		}
		finalDocID = existingID
		finalDocVer = existingVer + 1
		res, uErr := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE memory_document
			 SET path = ?, content_md = ?, content_sha256 = ?, byte_size = ?, modified_at = CURRENT_TIMESTAMP,
			     source_dispatch_id = COALESCE(?, source_dispatch_id),
			     source_session_id = COALESCE(?, source_session_id),
			     modifier_id = COALESCE(?, modifier_id),
			     version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ? AND version = ? AND deleted_at IS NULL`,
			targetPath, mp.ContentMd, shaHex, byteSize, mp.DispatchID, mp.ProviderSessionID, mp.ActorUserID, existingID, existingVer,
		)
		if uErr != nil {
			return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			return nil, result.NewKeyedError(result.ErrConflict.Code, "memory.topic.conflict_refresh", nil, "记忆已被修改，请刷新后重试", http.StatusConflict, nil)
		}
		shaPtr = &shaHex

	case "DELETE":
		if rowErr != nil || existingDel.Valid {
			return nil, result.NewKeyedError(result.ErrConflict.Code, "memory.topic.conflict_refresh", nil, "记忆不存在或已被删除", http.StatusConflict, nil)
		}
		if mp.ExpectedVersion != nil && *mp.ExpectedVersion != existingVer {
			return nil, result.NewKeyedError(result.ErrConflict.Code, "memory.topic.conflict_refresh", nil, "记忆已被修改，请刷新后重试", http.StatusConflict, nil)
		}
		finalDocID = existingID
		finalDocVer = existingVer + 1
		res, dErr := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE memory_document
			 SET deleted_at = CURRENT_TIMESTAMP, modified_at = CURRENT_TIMESTAMP,
			     modifier_id = COALESCE(?, modifier_id),
			     version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ? AND version = ? AND deleted_at IS NULL`,
			mp.ActorUserID, existingID, existingVer,
		)
		if dErr != nil {
			return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			return nil, result.NewKeyedError(result.ErrConflict.Code, "memory.topic.conflict_refresh", nil, "记忆已被修改，请刷新后重试", http.StatusConflict, nil)
		}
	}

	// Bump store revision and record memory_change
	_, _ = d.Store.Conn(txCtx).ExecContext(
		txCtx,
		`UPDATE memory_store SET current_revision = current_revision + 1, version = version + 1, gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`,
		store.ID,
	)
	var newRev int64
	_ = d.Store.Conn(txCtx).QueryRowContext(txCtx, `SELECT current_revision FROM memory_store WHERE id = ?`, store.ID).Scan(&newRev)
	store.CurrentRevision = newRev

	_, _ = d.Store.Conn(txCtx).ExecContext(
		txCtx,
		`INSERT INTO memory_change
		 (tenant_id, store_id, document_id, store_revision, operation, path, document_version, content_sha256,
		  actor_type, actor_ref, dispatch_id, provider_session_id, idempotency_key, request_fingerprint)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		store.TenantID, store.ID, finalDocID, newRev, op, targetPath, finalDocVer, shaPtr,
		mp.ActorType, mp.ActorRef, mp.DispatchID, mp.ProviderSessionID, idemKey, reqFP,
	)

	if op == "DELETE" {
		return nil, nil
	}
	row := d.Store.Conn(txCtx).QueryRowContext(
		txCtx,
		`SELECT id, tenant_id, store_id, path, content_md, content_sha256, byte_size, modified_at, deleted_at,
		        creator_type, creator_ref, source_dispatch_id, source_session_id, creator_id, modifier_id, version, gmt_create, gmt_modified
		 FROM memory_document WHERE id = ?`,
		finalDocID,
	)
	doc, err := scanMemoryDocumentRow(row)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	return doc, nil
}

func memStoreList(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "memoryStore.list", "MEMORY_STORE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, tenant_id, scope, owner_ref, name, current_revision, status, creator_id, modifier_id, version, gmt_create, gmt_modified
		 FROM memory_store
		 WHERE tenant_id = ? AND status = 'ACTIVE'
		 ORDER BY CASE scope WHEN 'ORG' THEN 0 WHEN 'SQUAD' THEN 1 ELSE 2 END, id ASC`,
		p.CurrentWorkspaceID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()

	out := make([]MemoryStoreVO, 0)
	for rows.Next() {
		var vo MemoryStoreVO
		var cID, mID sql.NullInt64
		if err := rows.Scan(&vo.ID, &vo.TenantID, &vo.Scope, &vo.OwnerRef, &vo.Name, &vo.CurrentRevision, &vo.Status, &cID, &mID, &vo.Version, &vo.GmtCreate, &vo.GmtModified); err == nil {
			vo.CreatorID = nullInt64Ptr(cID)
			vo.ModifierID = nullInt64Ptr(mID)
			vo.Permission = resolveUserStorePermission(ctx, d, p, &vo)
			out = append(out, vo)
		}
	}
	result.WriteOK(w, out)
}

func memStoreCreate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "memoryStore.create", "MEMORY_STORE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Scope    string `json:"scope"`
		OwnerRef int64  `json:"ownerRef"`
		Name     string `json:"name"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	store, sErr := ensureMemoryStoreForOwner(r.Context(), d, p.CurrentWorkspaceID, p.UserID, req.Scope, req.OwnerRef, strings.TrimSpace(req.Name))
	if sErr != nil {
		result.WriteError(w, r, sErr)
		return
	}
	store.Permission = resolveUserStorePermission(r.Context(), d, p, store)
	result.WriteOK(w, store)
}

func memStoreArchive(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "memoryStore.archive", "MEMORY_STORE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	storeID, bizErr := httpx.PathInt64(r, "storeId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	store, sErr := loadMemoryStoreByID(r.Context(), d, p.CurrentWorkspaceID, storeID)
	if sErr != nil {
		result.WriteError(w, r, sErr)
		return
	}
	if vStr := strings.TrimSpace(r.URL.Query().Get("version")); vStr != "" {
		if qVer := httpx.QueryInt(r, "version", -1); qVer >= 0 && qVer != store.Version {
			result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
			return
		}
	}
	_, err := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE memory_store SET status = 'ARCHIVED', modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ?`,
		p.UserID, storeID, p.CurrentWorkspaceID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	result.WriteOK[any](w, nil)
}

func memStoreDocuments(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "memoryStore.documents", "MEMORY_STORE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	storeID, bizErr := httpx.PathInt64(r, "storeId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	store, sErr := loadMemoryStoreByID(ctx, d, p.CurrentWorkspaceID, storeID)
	if sErr != nil {
		result.WriteError(w, r, sErr)
		return
	}
	if permRank(resolveUserStorePermission(ctx, d, p, store)) < 1 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden))
		return
	}

	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, tenant_id, store_id, path, content_md, content_sha256, byte_size, modified_at, deleted_at,
		        creator_type, creator_ref, source_dispatch_id, source_session_id, creator_id, modifier_id, version, gmt_create, gmt_modified
		 FROM memory_document
		 WHERE tenant_id = ? AND store_id = ? AND deleted_at IS NULL
		 ORDER BY CASE WHEN path = 'MEMORY.md' THEN 0 ELSE 1 END, path ASC`,
		p.CurrentWorkspaceID, storeID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()

	out := make([]MemoryDocumentVO, 0)
	for rows.Next() {
		if doc, dErr := scanMemoryDocumentRow(rows); dErr == nil {
			out = append(out, *doc)
		}
	}
	result.WriteOK(w, out)
}

func memStoreMutate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "memoryStore.mutate", "MEMORY_STORE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	storeID, bizErr := httpx.PathInt64(r, "storeId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Operation       string `json:"operation"`
		Path            string `json:"path"`
		NewPath         string `json:"newPath"`
		ContentMd       string `json:"contentMd"`
		ExpectedVersion *int   `json:"expectedVersion"`
		IdempotencyKey  string `json:"idempotencyKey"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	store, sErr := loadMemoryStoreByID(ctx, d, p.CurrentWorkspaceID, storeID)
	if sErr != nil {
		result.WriteError(w, r, sErr)
		return
	}
	if permRank(resolveUserStorePermission(ctx, d, p, store)) < 2 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden))
		return
	}

	var docOut *MemoryDocumentVO
	var mutErr *result.BizError
	txErr := d.Store.WithTx(ctx, func(txCtx context.Context) error {
		uid := p.UserID
		docOut, mutErr = applyStoreDocumentMutation(txCtx, d, store, memoryMutateParams{
			Operation:       req.Operation,
			Path:            req.Path,
			NewPath:         req.NewPath,
			ContentMd:       req.ContentMd,
			ExpectedVersion: req.ExpectedVersion,
			IdempotencyKey:  req.IdempotencyKey,
			ActorType:       "USER",
			ActorRef:        strconv.FormatInt(p.UserID, 10),
			ActorUserID:     &uid,
		})
		if mutErr != nil {
			return mutErr
		}
		return nil
	})
	if mutErr != nil {
		result.WriteError(w, r, mutErr)
		return
	}
	if txErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	result.WriteOK(w, docOut)
}

func memStoreHistory(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "memoryStore.history", "MEMORY_STORE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	storeID, bizErr := httpx.PathInt64(r, "storeId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	if _, sErr := loadMemoryStoreByID(ctx, d, p.CurrentWorkspaceID, storeID); sErr != nil {
		result.WriteError(w, r, sErr)
		return
	}
	limit := httpx.QueryInt(r, "limit", 50)
	if limit < 1 || limit > 200 {
		limit = 50
	}
	docPath := strings.TrimSpace(r.URL.Query().Get("path"))

	q := `SELECT id, tenant_id, store_id, document_id, store_revision, operation, path, document_version,
	             content_sha256, actor_type, actor_ref, dispatch_id, provider_session_id, idempotency_key, gmt_create
	      FROM memory_change WHERE tenant_id = ? AND store_id = ?`
	args := []any{p.CurrentWorkspaceID, storeID}
	if docPath != "" {
		q += ` AND path = ?`
		args = append(args, docPath)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()

	out := make([]MemoryChangeVO, 0)
	for rows.Next() {
		var c MemoryChangeVO
		var sha, pSid sql.NullString
		var did sql.NullInt64
		if err := rows.Scan(&c.ID, &c.TenantID, &c.StoreID, &c.DocumentID, &c.StoreRevision, &c.Operation, &c.Path, &c.DocumentVersion, &sha, &c.ActorType, &c.ActorRef, &did, &pSid, &c.IdempotencyKey, &c.GmtCreate); err == nil {
			c.ContentSha256 = nullStrPtr(sha)
			c.DispatchID = nullInt64Ptr(did)
			c.ProviderSessionID = nullStrPtr(pSid)
			out = append(out, c)
		}
	}
	result.WriteOK(w, out)
}

func memStorePutAcl(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "memoryStore.putAcl", "MEMORY_STORE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	storeID, bizErr := httpx.PathInt64(r, "storeId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		SubjectType string `json:"subjectType"`
		SubjectRef  string `json:"subjectRef"`
		Permission  string `json:"permission"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	sType := strings.ToUpper(strings.TrimSpace(req.SubjectType))
	sRef := strings.TrimSpace(req.SubjectRef)
	perm := strings.ToUpper(strings.TrimSpace(req.Permission))
	if (sType != "USER" && sType != "AGENT" && sType != "SQUAD" && sType != "ROLE") || sRef == "" ||
		(perm != "READ" && perm != "WRITE" && perm != "ADMIN") {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	if _, sErr := loadMemoryStoreByID(ctx, d, wsID, storeID); sErr != nil {
		result.WriteError(w, r, sErr)
		return
	}

	var existingID int64
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM memory_store_acl WHERE tenant_id = ? AND store_id = ? AND subject_type = ? AND subject_ref = ?`,
		wsID, storeID, sType, sRef,
	).Scan(&existingID)
	if err == nil && existingID > 0 {
		_, _ = d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE memory_store_acl SET permission = ?, modifier_id = ?, gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`,
			perm, p.UserID, existingID,
		)
	} else {
		res, insErr := d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO memory_store_acl (tenant_id, store_id, subject_type, subject_ref, permission, creator_id, modifier_id)
			 VALUES (?, ?, ?, ?, ?, ?, ?)`,
			wsID, storeID, sType, sRef, perm, p.UserID, p.UserID,
		)
		if insErr != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
			return
		}
		existingID, _ = res.LastInsertId()
	}
	uid := p.UserID
	result.WriteOK(w, MemoryStoreAclVO{
		ID:          existingID,
		TenantID:    wsID,
		StoreID:     storeID,
		SubjectType: sType,
		SubjectRef:  sRef,
		Permission:  perm,
		CreatorID:   &uid,
		ModifierID:  &uid,
		GmtCreate:   nowISO(),
		GmtModified: nowISO(),
	})
}

func memStoreAcls(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "memoryStore.acls", "MEMORY_STORE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	storeID, bizErr := httpx.PathInt64(r, "storeId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	if _, sErr := loadMemoryStoreByID(ctx, d, p.CurrentWorkspaceID, storeID); sErr != nil {
		result.WriteError(w, r, sErr)
		return
	}
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, tenant_id, store_id, subject_type, subject_ref, permission, creator_id, modifier_id, gmt_create, gmt_modified
		 FROM memory_store_acl WHERE tenant_id = ? AND store_id = ? ORDER BY id ASC`,
		p.CurrentWorkspaceID, storeID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()
	out := make([]MemoryStoreAclVO, 0)
	for rows.Next() {
		var vo MemoryStoreAclVO
		var cID, mID sql.NullInt64
		if err := rows.Scan(&vo.ID, &vo.TenantID, &vo.StoreID, &vo.SubjectType, &vo.SubjectRef, &vo.Permission, &cID, &mID, &vo.GmtCreate, &vo.GmtModified); err == nil {
			vo.CreatorID = nullInt64Ptr(cID)
			vo.ModifierID = nullInt64Ptr(mID)
			out = append(out, vo)
		}
	}
	result.WriteOK(w, out)
}

func memStoreDeleteAcl(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "memoryStore.deleteAcl", "MEMORY_STORE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	storeID, bizErr := httpx.PathInt64(r, "storeId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	aclID, bizErr := httpx.PathInt64(r, "aclId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	_, err := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`DELETE FROM memory_store_acl WHERE id = ? AND store_id = ? AND tenant_id = ?`,
		aclID, storeID, p.CurrentWorkspaceID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	result.WriteOK[any](w, nil)
}

// --- MemoryDirectoryController ---

func memDirectoryList(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "memoryDirectory.list", "MEMORY_STORE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	isAdmin := p.IsAdmin || strings.EqualFold(p.WorkspaceRole, "ADMIN")

	storesByKey := make(map[string]*MemoryStoreVO)
	sRows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, tenant_id, scope, owner_ref, name, current_revision, status, creator_id, modifier_id, version, gmt_create, gmt_modified
		 FROM memory_store WHERE tenant_id = ? AND status = 'ACTIVE'`,
		wsID,
	)
	if err == nil {
		for sRows.Next() {
			var vo MemoryStoreVO
			var cID, mID sql.NullInt64
			if sRows.Scan(&vo.ID, &vo.TenantID, &vo.Scope, &vo.OwnerRef, &vo.Name, &vo.CurrentRevision, &vo.Status, &cID, &mID, &vo.Version, &vo.GmtCreate, &vo.GmtModified) == nil {
				vo.Permission = resolveUserStorePermission(ctx, d, p, &vo)
				cp := vo
				storesByKey[fmt.Sprintf("%s:%d", vo.Scope, vo.OwnerRef)] = &cp
			}
		}
		sRows.Close()
	}

	buildOwner := func(scope string, ownerRef int64, name string, squadNames []string) MemoryDirectoryOwnerVO {
		if squadNames == nil {
			squadNames = []string{}
		}
		st := storesByKey[fmt.Sprintf("%s:%d", scope, ownerRef)]
		if st == nil {
			return MemoryDirectoryOwnerVO{
				Scope:      scope,
				OwnerRef:   ownerRef,
				Name:       name,
				SquadNames: squadNames,
				CanCreate:  isAdmin || strings.EqualFold(p.WorkspaceRole, "READ_WRITE"),
			}
		}
		sid := st.ID
		perm := st.Permission
		rev := st.CurrentRevision
		return MemoryDirectoryOwnerVO{
			Scope:           scope,
			OwnerRef:        ownerRef,
			Name:            name,
			SquadNames:      squadNames,
			StoreID:         &sid,
			Permission:      &perm,
			CurrentRevision: &rev,
			CanCreate:       perm == "ADMIN" || perm == "WRITE",
		}
	}

	owners := []MemoryDirectoryOwnerVO{
		buildOwner("ORG", 0, "组织共享记忆", []string{}),
	}

	squadNamesByID := make(map[int64]string)
	sqRows, err := d.Store.Conn(ctx).QueryContext(ctx, `SELECT id, name FROM squad WHERE tenant_id = ? AND is_deleted = 0 ORDER BY id ASC`, wsID)
	if err == nil {
		for sqRows.Next() {
			var sid int64
			var sname string
			if sqRows.Scan(&sid, &sname) == nil {
				squadNamesByID[sid] = sname
				owners = append(owners, buildOwner("SQUAD", sid, sname, []string{}))
			}
		}
		sqRows.Close()
	}

	agentSquads := make(map[int64][]string)
	mRows, err := d.Store.Conn(ctx).QueryContext(ctx, `SELECT squad_id, agent_id FROM squad_member WHERE tenant_id = ?`, wsID)
	if err == nil {
		for mRows.Next() {
			var sid, aid int64
			if mRows.Scan(&sid, &aid) == nil {
				if sname, ok := squadNamesByID[sid]; ok {
					agentSquads[aid] = append(agentSquads[aid], sname)
				}
			}
		}
		mRows.Close()
	}

	agRows, err := d.Store.Conn(ctx).QueryContext(ctx, `SELECT id, name FROM agent WHERE tenant_id = ? AND is_deleted = 0 ORDER BY id ASC`, wsID)
	if err == nil {
		for agRows.Next() {
			var aid int64
			var aname string
			if agRows.Scan(&aid, &aname) == nil {
				owners = append(owners, buildOwner("AGENT", aid, aname, agentSquads[aid]))
			}
		}
		agRows.Close()
	}

	var mig map[string]any
	if isAdmin {
		var legacyCount int64
		_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM memory WHERE tenant_id = ? AND is_deleted = 0`, wsID).Scan(&legacyCount)
		mig = map[string]any{
			"totalLegacy": legacyCount,
			"completed":   true,
		}
	}
	result.WriteOK(w, MemoryDirectoryVO{
		Owners:    owners,
		Migration: mig,
	})
}

// --- MemoryTopicController (atomic topic document + MEMORY.md index management) ---

type topicPayload struct {
	Path            string `json:"path"`
	Type            string `json:"type"`
	Title           string `json:"title"`
	Description     string `json:"description"`
	Hook            string `json:"hook"`
	ContentMd       string `json:"contentMd"`
	ExpectedVersion *int   `json:"expectedVersion"`
	IdempotencyKey  string `json:"idempotencyKey"`
}

func formatTopicMarkdown(title, memType, description, body string) string {
	fm := map[string]any{
		"title":       title,
		"type":        memType,
		"description": description,
	}
	fmBytes, _ := yaml.Marshal(fm)
	cleanBody := strings.TrimSpace(body)
	if cleanBody == "" {
		return "---\n" + string(fmBytes) + "---\n"
	}
	return "---\n" + string(fmBytes) + "---\n\n" + cleanBody + "\n"
}

func generateManualTopicPath(title, seed string) string {
	sum := sha256.Sum256([]byte(title + "|" + seed))
	return "manual_" + hex.EncodeToString(sum[:])[:20] + ".md"
}

func upsertMemoryIndexEntry(existingIndex, docPath, title, description string) string {
	entryLine := fmt.Sprintf("- [%s](%s)", title, docPath)
	if strings.TrimSpace(description) != "" {
		entryLine += " — " + strings.ReplaceAll(strings.TrimSpace(description), "\n", " ")
	}
	targetLink := "(" + docPath + ")"
	norm := strings.ReplaceAll(existingIndex, "\r\n", "\n")
	if strings.TrimSpace(norm) == "" {
		return "# Memory Index\n\n" + entryLine + "\n"
	}
	lines := strings.Split(norm, "\n")
	replaced := false
	for i, ln := range lines {
		if strings.Contains(ln, targetLink) {
			lines[i] = entryLine
			replaced = true
		}
	}
	if !replaced {
		for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
			lines = lines[:len(lines)-1]
		}
		lines = append(lines, entryLine)
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
}

func removeMemoryIndexEntry(existingIndex, docPath string) string {
	targetLink := "(" + docPath + ")"
	norm := strings.ReplaceAll(existingIndex, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	kept := make([]string, 0, len(lines))
	for _, ln := range lines {
		if strings.Contains(ln, targetLink) {
			continue
		}
		kept = append(kept, ln)
	}
	out := strings.TrimRight(strings.Join(kept, "\n"), "\n")
	if strings.TrimSpace(out) == "" {
		return "# Memory Index\n"
	}
	return out + "\n"
}

func syncStoreMemoryIndex(txCtx context.Context, d *app.Deps, store *MemoryStoreVO, actorUserID int64, idemBase string, transform func(cur string) string) *result.BizError {
	curDoc, err := loadActiveMemoryDocument(txCtx, d, store.TenantID, store.ID, "MEMORY.md")
	uid := actorUserID
	actorRef := strconv.FormatInt(actorUserID, 10)
	if err != nil || curDoc == nil {
		nextContent := transform("")
		_, mErr := applyStoreDocumentMutation(txCtx, d, store, memoryMutateParams{
			Operation:      "CREATE",
			Path:           "MEMORY.md",
			ContentMd:      nextContent,
			IdempotencyKey: idemBase + ":index",
			ActorType:      "USER",
			ActorRef:       actorRef,
			ActorUserID:    &uid,
		})
		return mErr
	}
	nextContent := transform(curDoc.ContentMd)
	if nextContent == curDoc.ContentMd {
		return nil
	}
	expVer := curDoc.Version
	_, mErr := applyStoreDocumentMutation(txCtx, d, store, memoryMutateParams{
		Operation:       "UPDATE",
		Path:            "MEMORY.md",
		ContentMd:       nextContent,
		ExpectedVersion: &expVer,
		IdempotencyKey:  idemBase + ":index",
		ActorType:       "USER",
		ActorRef:        actorRef,
		ActorUserID:     &uid,
	})
	return mErr
}

func memTopicCreate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "memoryTopic.create", "MEMORY_STORE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Scope    string        `json:"scope"`
		OwnerRef int64         `json:"ownerRef"`
		Topic    *topicPayload `json:"topic"`
		// Also accept flat fields for ergonomics:
		Path           string `json:"path"`
		Type           string `json:"type"`
		Title          string `json:"title"`
		Description    string `json:"description"`
		Hook           string `json:"hook"`
		ContentMd      string `json:"contentMd"`
		IdempotencyKey string `json:"idempotencyKey"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	tp := req.Topic
	if tp == nil {
		tp = &topicPayload{
			Path:           req.Path,
			Type:           req.Type,
			Title:          req.Title,
			Description:    req.Description,
			Hook:           req.Hook,
			ContentMd:      req.ContentMd,
			IdempotencyKey: req.IdempotencyKey,
		}
	}
	title := strings.TrimSpace(tp.Title)
	if title == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	desc := strings.TrimSpace(tp.Description)
	if desc == "" {
		desc = strings.TrimSpace(tp.Hook)
	}
	mType := strings.TrimSpace(tp.Type)
	if mType == "" {
		mType = "reference"
	}
	idem := strings.TrimSpace(tp.IdempotencyKey)
	if idem == "" {
		idem = uuid.NewString()
	}
	docPath := strings.TrimSpace(tp.Path)
	if docPath == "" {
		docPath = generateManualTopicPath(title, idem)
	} else {
		var pErr *result.BizError
		docPath, pErr = validateMemoryDocPath(docPath)
		if pErr != nil || docPath == "MEMORY.md" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
	}
	fullMd := formatTopicMarkdown(title, mType, desc, tp.ContentMd)

	ctx := r.Context()
	var createdDoc *MemoryDocumentVO
	var opErr *result.BizError
	txErr := d.Store.WithTx(ctx, func(txCtx context.Context) error {
		store, sErr := ensureMemoryStoreForOwner(txCtx, d, p.CurrentWorkspaceID, p.UserID, req.Scope, req.OwnerRef, "")
		if sErr != nil {
			opErr = sErr
			return sErr
		}
		if permRank(resolveUserStorePermission(txCtx, d, p, store)) < 2 {
			opErr = result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden)
			return opErr
		}
		uid := p.UserID
		createdDoc, opErr = applyStoreDocumentMutation(txCtx, d, store, memoryMutateParams{
			Operation:      "CREATE",
			Path:           docPath,
			ContentMd:      fullMd,
			IdempotencyKey: idem,
			ActorType:      "USER",
			ActorRef:       strconv.FormatInt(p.UserID, 10),
			ActorUserID:    &uid,
		})
		if opErr != nil {
			return opErr
		}
		opErr = syncStoreMemoryIndex(txCtx, d, store, p.UserID, idem, func(cur string) string {
			return upsertMemoryIndexEntry(cur, docPath, title, desc)
		})
		if opErr != nil {
			return opErr
		}
		return nil
	})
	if opErr != nil {
		result.WriteError(w, r, opErr)
		return
	}
	if txErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	result.WriteOK(w, createdDoc)
}

func memTopicUpdate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "memoryTopic.update", "MEMORY_STORE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	storeID, bizErr := httpx.PathInt64(r, "storeId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var tp topicPayload
	if err := httpx.ReadJSON(r, &tp); err != nil {
		result.WriteError(w, r, err)
		return
	}
	docPath, pErr := validateMemoryDocPath(tp.Path)
	if pErr != nil || docPath == "MEMORY.md" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	title := strings.TrimSpace(tp.Title)
	if title == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	desc := strings.TrimSpace(tp.Description)
	if desc == "" {
		desc = strings.TrimSpace(tp.Hook)
	}
	mType := strings.TrimSpace(tp.Type)
	if mType == "" {
		mType = "reference"
	}
	idem := strings.TrimSpace(tp.IdempotencyKey)
	if idem == "" {
		idem = uuid.NewString()
	}
	fullMd := formatTopicMarkdown(title, mType, desc, tp.ContentMd)

	ctx := r.Context()
	var updatedDoc *MemoryDocumentVO
	var opErr *result.BizError
	txErr := d.Store.WithTx(ctx, func(txCtx context.Context) error {
		store, sErr := loadMemoryStoreByID(txCtx, d, p.CurrentWorkspaceID, storeID)
		if sErr != nil {
			opErr = sErr
			return sErr
		}
		if permRank(resolveUserStorePermission(txCtx, d, p, store)) < 2 {
			opErr = result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden)
			return opErr
		}
		uid := p.UserID
		updatedDoc, opErr = applyStoreDocumentMutation(txCtx, d, store, memoryMutateParams{
			Operation:       "UPDATE",
			Path:            docPath,
			ContentMd:       fullMd,
			ExpectedVersion: tp.ExpectedVersion,
			IdempotencyKey:  idem,
			ActorType:       "USER",
			ActorRef:        strconv.FormatInt(p.UserID, 10),
			ActorUserID:     &uid,
		})
		if opErr != nil {
			return opErr
		}
		opErr = syncStoreMemoryIndex(txCtx, d, store, p.UserID, idem, func(cur string) string {
			return upsertMemoryIndexEntry(cur, docPath, title, desc)
		})
		return opErr
	})
	if opErr != nil {
		result.WriteError(w, r, opErr)
		return
	}
	if txErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	result.WriteOK(w, updatedDoc)
}

func memTopicDelete(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "memoryTopic.delete", "MEMORY_STORE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	storeID, bizErr := httpx.PathInt64(r, "storeId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Path            string `json:"path"`
		ExpectedVersion *int   `json:"expectedVersion"`
		IdempotencyKey  string `json:"idempotencyKey"`
	}
	if err := httpx.ReadOptionalJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	rawPath := req.Path
	if strings.TrimSpace(rawPath) == "" {
		rawPath = r.URL.Query().Get("path")
	}
	docPath, pErr := validateMemoryDocPath(rawPath)
	if pErr != nil || docPath == "MEMORY.md" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	idem := strings.TrimSpace(req.IdempotencyKey)
	if idem == "" {
		idem = uuid.NewString()
	}

	ctx := r.Context()
	var opErr *result.BizError
	txErr := d.Store.WithTx(ctx, func(txCtx context.Context) error {
		store, sErr := loadMemoryStoreByID(txCtx, d, p.CurrentWorkspaceID, storeID)
		if sErr != nil {
			opErr = sErr
			return sErr
		}
		if permRank(resolveUserStorePermission(txCtx, d, p, store)) < 2 {
			opErr = result.FromErrorDef(result.ErrNoPermission, http.StatusForbidden)
			return opErr
		}
		uid := p.UserID
		_, opErr = applyStoreDocumentMutation(txCtx, d, store, memoryMutateParams{
			Operation:       "DELETE",
			Path:            docPath,
			ExpectedVersion: req.ExpectedVersion,
			IdempotencyKey:  idem,
			ActorType:       "USER",
			ActorRef:        strconv.FormatInt(p.UserID, 10),
			ActorUserID:     &uid,
		})
		if opErr != nil {
			return opErr
		}
		opErr = syncStoreMemoryIndex(txCtx, d, store, p.UserID, idem, func(cur string) string {
			return removeMemoryIndexEntry(cur, docPath)
		})
		return opErr
	})
	if opErr != nil {
		result.WriteError(w, r, opErr)
		return
	}
	if txErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	result.WriteOK[any](w, nil)
}

// --- MemoryImportAdminController ---

func memImportListSources(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "memoryImport.listSources", "MEMORY_IMPORT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	q := `SELECT id, tenant_id, agent_id, target_store_id, provider_family, logical_path, installation_fingerprint,
	             last_observed_sanitized_sha256, last_imported_sanitized_sha256, last_observed_executor_id,
	             last_seen_at, status, version, gmt_create, gmt_modified
	      FROM memory_import_source WHERE tenant_id = ?`
	args := []any{p.CurrentWorkspaceID}
	if aid := httpx.QueryInt64Ptr(r, "agentId"); aid != nil && *aid > 0 {
		q += ` AND agent_id = ?`
		args = append(args, *aid)
	}
	q += ` ORDER BY id DESC`

	rows, err := d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()
	out := make([]MemoryImportSourceVO, 0)
	for rows.Next() {
		var vo MemoryImportSourceVO
		var obsSha, impSha, seenAt sql.NullString
		var obsExec sql.NullInt64
		if err := rows.Scan(&vo.ID, &vo.TenantID, &vo.AgentID, &vo.TargetStoreID, &vo.ProviderFamily, &vo.LogicalPath,
			&vo.InstallationFingerprint, &obsSha, &impSha, &obsExec, &seenAt, &vo.Status, &vo.Version, &vo.GmtCreate, &vo.GmtModified); err == nil {
			vo.LastObservedSanitizedSha256 = nullStrPtr(obsSha)
			vo.LastImportedSanitizedSha256 = nullStrPtr(impSha)
			vo.LastObservedExecutorID = nullInt64Ptr(obsExec)
			vo.LastSeenAt = nullStrPtr(seenAt)
			out = append(out, vo)
		}
	}
	result.WriteOK(w, out)
}

func memImportListReceipts(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "memoryImport.listReceipts", "MEMORY_IMPORT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	sourceID, bizErr := httpx.PathInt64(r, "sourceId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	rows, err := d.Store.Conn(r.Context()).QueryContext(
		r.Context(),
		`SELECT id, tenant_id, agent_id, source_id, snapshot_id, sanitized_content_sha256,
		        curation_dispatch_id, outcome, target_versions_json, redaction_count, gmt_create
		 FROM memory_import_receipt WHERE tenant_id = ? AND source_id = ? ORDER BY id DESC LIMIT 100`,
		p.CurrentWorkspaceID, sourceID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()
	out := make([]MemoryImportReceiptVO, 0)
	for rows.Next() {
		var vo MemoryImportReceiptVO
		var cDid sql.NullInt64
		var tvJSON sql.NullString
		if err := rows.Scan(&vo.ID, &vo.TenantID, &vo.AgentID, &vo.SourceID, &vo.SnapshotID, &vo.SanitizedContentSha256,
			&cDid, &vo.Outcome, &tvJSON, &vo.RedactionCount, &vo.GmtCreate); err == nil {
			vo.CurationDispatchID = nullInt64Ptr(cDid)
			vo.TargetVersionsJSON = nullStrPtr(tvJSON)
			out = append(out, vo)
		}
	}
	result.WriteOK(w, out)
}

func memImportChangeStatus(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "memoryImport.changeStatus", "MEMORY_IMPORT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	sourceID, bizErr := httpx.PathInt64(r, "sourceId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Status  string `json:"status"`
		Version *int   `json:"version"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	st := strings.ToUpper(strings.TrimSpace(req.Status))
	if st != "ACTIVE" && st != "PAUSED" && st != "DISABLED" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	res, err := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE memory_import_source SET status = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ?`,
		st, sourceID, p.CurrentWorkspaceID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
		return
	}
	result.WriteOK(w, map[string]any{"id": sourceID, "status": st})
}

// ============================================================================
// DaemonMemoryController (13 raw JSON routes for executor runtime)
// ============================================================================

type daemonDispatchCtx struct {
	DispatchID int64
	TenantID   int64
	AgentID    int64
	ExecutorID int64
	Status     string
}

func authenticateDaemonDispatch(w http.ResponseWriter, r *http.Request, d *app.Deps) (*daemonDispatchCtx, bool) {
	dispatchID, bizErr := httpx.PathInt64(r, "dispatchId")
	if bizErr != nil {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid dispatchId"})
		return nil, false
	}
	authHdr := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(authHdr, "Bearer ") {
		result.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "missing bearer token"})
		return nil, false
	}
	rawTok := strings.TrimSpace(strings.TrimPrefix(authHdr, "Bearer "))
	rawTok = strings.TrimPrefix(rawTok, "awdispatch_")
	_, wsID, purpose, subjectID, err := d.JWT.ParseScoped(rawTok)
	if err != nil || purpose != "dispatch-mcp" || subjectID != dispatchID {
		result.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid dispatch token"})
		return nil, false
	}

	var dc daemonDispatchCtx
	var execID sql.NullInt64
	qErr := d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT id, tenant_id, agent_id, executor_id, status FROM dispatch WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		dispatchID, wsID,
	).Scan(&dc.DispatchID, &dc.TenantID, &dc.AgentID, &execID, &dc.Status)
	if qErr != nil {
		result.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "dispatch not found"})
		return nil, false
	}
	switch dc.Status {
	case "PACKAGING", "PENDING", "DISPATCHED", "ACKED", "RUNNING", "PAUSING":
	default:
		result.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "dispatch no longer active"})
		return nil, false
	}
	if execID.Valid {
		dc.ExecutorID = execID.Int64
	}
	return &dc, true
}

func daemonImportManifest(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	dc, ok := authenticateDaemonDispatch(w, r, d)
	if !ok {
		return
	}
	var req struct {
		ProviderFamily          string `json:"providerFamily"`
		InstallationFingerprint string `json:"installationFingerprint"`
		Files                   []struct {
			LogicalPath     string `json:"logicalPath"`
			SanitizedSha256 string `json:"sanitizedSha256"`
		} `json:"files"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}
	ctx := r.Context()
	store, sErr := ensureMemoryStoreForOwner(ctx, d, dc.TenantID, 0, "AGENT", dc.AgentID, "")
	if sErr != nil {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": sErr.Error()})
		return
	}
	pf := strings.TrimSpace(req.ProviderFamily)
	if pf == "" {
		pf = "CODEX"
	}
	fp := strings.TrimSpace(req.InstallationFingerprint)
	if fp == "" {
		fp = "default"
	}

	uploadRequired := make([]map[string]any, 0)
	for _, f := range req.Files {
		lp := strings.TrimSpace(f.LogicalPath)
		if lp == "" {
			continue
		}
		var srcID int64
		var lastImp sql.NullString
		var status string
		err := d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id, last_imported_sanitized_sha256, status FROM memory_import_source
			 WHERE tenant_id = ? AND agent_id = ? AND provider_family = ? AND logical_path = ? AND installation_fingerprint = ?`,
			dc.TenantID, dc.AgentID, pf, lp, fp,
		).Scan(&srcID, &lastImp, &status)
		if err != nil {
			res, insErr := d.Store.Conn(ctx).ExecContext(
				ctx,
				`INSERT INTO memory_import_source
				 (tenant_id, agent_id, target_store_id, provider_family, logical_path, installation_fingerprint,
				  last_observed_sanitized_sha256, last_observed_executor_id, last_seen_at, status, version)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, 'ACTIVE', 0)`,
				dc.TenantID, dc.AgentID, store.ID, pf, lp, fp, f.SanitizedSha256, dc.ExecutorID,
			)
			if insErr == nil {
				srcID, _ = res.LastInsertId()
			}
			status = "ACTIVE"
		} else {
			_, _ = d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE memory_import_source
				 SET last_observed_sanitized_sha256 = ?, last_observed_executor_id = ?, last_seen_at = CURRENT_TIMESTAMP, gmt_modified = CURRENT_TIMESTAMP
				 WHERE id = ?`,
				f.SanitizedSha256, dc.ExecutorID, srcID,
			)
		}
		if status == "ACTIVE" && (!lastImp.Valid || lastImp.String != f.SanitizedSha256) {
			uploadRequired = append(uploadRequired, map[string]any{
				"sourceId":    srcID,
				"logicalPath": lp,
			})
		}
	}
	result.WriteJSON(w, http.StatusOK, map[string]any{"uploadRequired": uploadRequired})
}

func daemonImportSnapshot(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	dc, ok := authenticateDaemonDispatch(w, r, d)
	if !ok {
		return
	}
	var req struct {
		SourceID               int64          `json:"sourceId"`
		SanitizedContent       string         `json:"sanitizedContent"`
		SanitizedContentSha256 string         `json:"sanitizedContentSha256"`
		ScanSummary            map[string]any `json:"scanSummary"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil || req.SourceID <= 0 {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid snapshot payload"})
		return
	}
	sum := sha256.Sum256([]byte(req.SanitizedContent))
	shaHex := hex.EncodeToString(sum[:])
	if req.SanitizedContentSha256 != "" && !strings.EqualFold(req.SanitizedContentSha256, shaHex) {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "sha256 mismatch"})
		return
	}
	scanBytes, _ := json.Marshal(req.ScanSummary)
	res, err := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`INSERT INTO memory_import_snapshot
		 (tenant_id, source_id, sanitized_content_sha256, sanitized_content, byte_size, scan_summary_json, status)
		 VALUES (?, ?, ?, ?, ?, ?, 'PENDING')`,
		dc.TenantID, req.SourceID, shaHex, req.SanitizedContent, len(req.SanitizedContent), string(scanBytes),
	)
	var snapID int64
	if err == nil {
		snapID, _ = res.LastInsertId()
	} else {
		_ = d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT id FROM memory_import_snapshot WHERE tenant_id = ? AND source_id = ? AND sanitized_content_sha256 = ?`,
			dc.TenantID, req.SourceID, shaHex,
		).Scan(&snapID)
	}
	result.WriteJSON(w, http.StatusAccepted, map[string]any{"snapshotId": snapID, "status": "PENDING"})
}

func daemonImportCompletion(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	dc, ok := authenticateDaemonDispatch(w, r, d)
	if !ok {
		return
	}
	var req struct {
		SourceID       int64  `json:"sourceId"`
		SnapshotID     int64  `json:"snapshotId"`
		LeaseID        string `json:"leaseId"`
		Outcome        string `json:"outcome"`
		RedactionCount int    `json:"redactionCount"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil || req.SnapshotID <= 0 {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid completion payload"})
		return
	}
	ctx := r.Context()
	var shaHex string
	var srcID int64
	if err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT source_id, sanitized_content_sha256 FROM memory_import_snapshot WHERE id = ? AND tenant_id = ?`,
		req.SnapshotID, dc.TenantID,
	).Scan(&srcID, &shaHex); err != nil {
		result.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "snapshot not found"})
		return
	}
	outcome := strings.ToUpper(strings.TrimSpace(req.Outcome))
	if outcome == "" {
		outcome = "IMPORTED"
	}
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE memory_import_snapshot SET status = 'COMPLETED', curation_lease_id = NULL, curation_lease_until = NULL, gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`,
		req.SnapshotID,
	)
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE memory_import_source SET last_imported_sanitized_sha256 = ?, gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`,
		shaHex, srcID,
	)
	res, _ := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO memory_import_receipt (tenant_id, agent_id, source_id, snapshot_id, sanitized_content_sha256, curation_dispatch_id, outcome, redaction_count)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		dc.TenantID, dc.AgentID, srcID, req.SnapshotID, shaHex, dc.DispatchID, outcome, req.RedactionCount,
	)
	recID, _ := res.LastInsertId()
	result.WriteJSON(w, http.StatusOK, map[string]any{"receiptId": recID, "outcome": outcome})
}

func daemonImportClaim(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	dc, ok := authenticateDaemonDispatch(w, r, d)
	if !ok {
		return
	}
	ctx := r.Context()
	var snapID, srcID int64
	var content, shaHex string
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT sn.id, sn.source_id, sn.sanitized_content, sn.sanitized_content_sha256
		 FROM memory_import_snapshot sn
		 INNER JOIN memory_import_source sr ON sr.id = sn.source_id AND sr.agent_id = ?
		 WHERE sn.tenant_id = ? AND sn.status = 'PENDING'
		 ORDER BY sn.id ASC LIMIT 1`,
		dc.AgentID, dc.TenantID,
	).Scan(&snapID, &srcID, &content, &shaHex)
	if err != nil {
		result.WriteJSON(w, http.StatusOK, map[string]any{"claimed": false})
		return
	}
	leaseID := uuid.NewString()
	until := time.Now().UTC().Add(5 * time.Minute).Format("2006-01-02 15:04:05")
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE memory_import_snapshot SET status = 'CURATING', curation_lease_id = ?, curation_lease_until = ?, gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`,
		leaseID, until, snapID,
	)
	result.WriteJSON(w, http.StatusOK, map[string]any{
		"claimed":                true,
		"snapshotId":             snapID,
		"sourceId":               srcID,
		"leaseId":                leaseID,
		"leaseUntil":             until,
		"sanitizedContent":       content,
		"sanitizedContentSha256": shaHex,
	})
}

func daemonImportRelease(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	dc, ok := authenticateDaemonDispatch(w, r, d)
	if !ok {
		return
	}
	var req struct {
		SnapshotID int64  `json:"snapshotId"`
		LeaseID    string `json:"leaseId"`
	}
	_ = httpx.ReadOptionalJSON(r, &req)
	_, _ = d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE memory_import_snapshot SET status = 'PENDING', curation_lease_id = NULL, curation_lease_until = NULL, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ?`,
		req.SnapshotID, dc.TenantID,
	)
	result.WriteJSON(w, http.StatusOK, map[string]any{"released": true})
}

func daemonImportRenewal(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	dc, ok := authenticateDaemonDispatch(w, r, d)
	if !ok {
		return
	}
	var req struct {
		SnapshotID int64  `json:"snapshotId"`
		LeaseID    string `json:"leaseId"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid body"})
		return
	}
	until := time.Now().UTC().Add(5 * time.Minute).Format("2006-01-02 15:04:05")
	res, _ := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE memory_import_snapshot SET curation_lease_until = ?, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND curation_lease_id = ?`,
		until, req.SnapshotID, dc.TenantID, req.LeaseID,
	)
	aff, _ := res.RowsAffected()
	result.WriteJSON(w, http.StatusOK, map[string]any{"renewed": aff > 0, "leaseUntil": until})
}

func loadAccessibleDaemonStores(ctx context.Context, d *app.Deps, dc *daemonDispatchCtx) []MemoryStoreVO {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, tenant_id, scope, owner_ref, name, current_revision, status, version, gmt_create, gmt_modified
		 FROM memory_store
		 WHERE tenant_id = ? AND status = 'ACTIVE'
		   AND (scope = 'ORG'
		        OR (scope = 'AGENT' AND owner_ref = ?)
		        OR (scope = 'SQUAD' AND owner_ref IN (SELECT squad_id FROM squad_member WHERE tenant_id = ? AND agent_id = ?)))
		 ORDER BY id ASC`,
		dc.TenantID, dc.AgentID, dc.TenantID, dc.AgentID,
	)
	if err != nil {
		return []MemoryStoreVO{}
	}
	defer rows.Close()
	out := make([]MemoryStoreVO, 0)
	for rows.Next() {
		var st MemoryStoreVO
		if rows.Scan(&st.ID, &st.TenantID, &st.Scope, &st.OwnerRef, &st.Name, &st.CurrentRevision, &st.Status, &st.Version, &st.GmtCreate, &st.GmtModified) == nil {
			if st.Scope == "AGENT" && st.OwnerRef == dc.AgentID {
				st.Permission = "WRITE"
			} else {
				st.Permission = "READ"
			}
			out = append(out, st)
		}
	}
	return out
}

func daemonSnapshot(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	dc, ok := authenticateDaemonDispatch(w, r, d)
	if !ok {
		return
	}
	ctx := r.Context()
	stores := loadAccessibleDaemonStores(ctx, d, dc)
	storeSnapshots := make([]map[string]any, 0, len(stores))
	for _, st := range stores {
		dRows, err := d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT id, path, content_md, content_sha256, byte_size, version, modified_at
			 FROM memory_document WHERE tenant_id = ? AND store_id = ? AND deleted_at IS NULL ORDER BY path ASC`,
			dc.TenantID, st.ID,
		)
		docs := make([]map[string]any, 0)
		if err == nil {
			for dRows.Next() {
				var id, bsz int64
				var pth, cmd, sha, modAt string
				var ver int
				if dRows.Scan(&id, &pth, &cmd, &sha, &bsz, &ver, &modAt) == nil {
					docs = append(docs, map[string]any{
						"id":            id,
						"path":          pth,
						"contentMd":     cmd,
						"contentSha256": sha,
						"byteSize":      bsz,
						"version":       ver,
						"modifiedAt":    modAt,
					})
				}
			}
			dRows.Close()
		}
		storeSnapshots = append(storeSnapshots, map[string]any{
			"storeId":         st.ID,
			"scope":           st.Scope,
			"ownerRef":        st.OwnerRef,
			"name":            st.Name,
			"permission":      st.Permission,
			"currentRevision": st.CurrentRevision,
			"documents":       docs,
		})
	}
	result.WriteJSON(w, http.StatusOK, map[string]any{"stores": storeSnapshots})
}

func daemonClaimMaintenance(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	dc, ok := authenticateDaemonDispatch(w, r, d)
	if !ok {
		return
	}
	var req struct {
		StoreID int64 `json:"storeId"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil || req.StoreID <= 0 {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "storeId required"})
		return
	}
	ctx := r.Context()
	var curOwner, curUntil sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT maintenance_lease_owner, maintenance_lease_until FROM memory_store WHERE id = ? AND tenant_id = ? AND status = 'ACTIVE'`,
		req.StoreID, dc.TenantID,
	).Scan(&curOwner, &curUntil)
	if err != nil {
		result.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "store not found"})
		return
	}
	nowStr := time.Now().UTC().Format("2006-01-02 15:04:05")
	if curOwner.Valid && curOwner.String != "" && curUntil.Valid && curUntil.String > nowStr {
		result.WriteJSON(w, http.StatusLocked, map[string]any{"error": "maintenance lease held", "leaseUntil": curUntil.String})
		return
	}
	leaseID := uuid.NewString()
	until := time.Now().UTC().Add(5 * time.Minute).Format("2006-01-02 15:04:05")
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE memory_store SET maintenance_lease_owner = ?, maintenance_lease_until = ?, maintenance_lease_dispatch_id = ?, gmt_modified = CURRENT_TIMESTAMP WHERE id = ?`,
		leaseID, until, dc.DispatchID, req.StoreID,
	)
	result.WriteJSON(w, http.StatusOK, map[string]any{"leaseId": leaseID, "leaseUntil": until, "storeId": req.StoreID})
}

func daemonRenewMaintenance(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	dc, ok := authenticateDaemonDispatch(w, r, d)
	if !ok {
		return
	}
	var req struct {
		StoreID int64  `json:"storeId"`
		LeaseID string `json:"leaseId"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid body"})
		return
	}
	until := time.Now().UTC().Add(5 * time.Minute).Format("2006-01-02 15:04:05")
	res, _ := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE memory_store SET maintenance_lease_until = ?, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND maintenance_lease_owner = ?`,
		until, req.StoreID, dc.TenantID, req.LeaseID,
	)
	aff, _ := res.RowsAffected()
	if aff == 0 {
		result.WriteJSON(w, http.StatusConflict, map[string]any{"error": "lease not held"})
		return
	}
	result.WriteJSON(w, http.StatusOK, map[string]any{"leaseId": req.LeaseID, "leaseUntil": until})
}

func daemonReleaseMaintenance(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	dc, ok := authenticateDaemonDispatch(w, r, d)
	if !ok {
		return
	}
	var req struct {
		StoreID int64  `json:"storeId"`
		LeaseID string `json:"leaseId"`
	}
	_ = httpx.ReadOptionalJSON(r, &req)
	_, _ = d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE memory_store SET maintenance_lease_owner = NULL, maintenance_lease_until = NULL, maintenance_lease_dispatch_id = NULL, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND maintenance_lease_owner = ?`,
		req.StoreID, dc.TenantID, req.LeaseID,
	)
	result.WriteJSON(w, http.StatusOK, map[string]any{"released": true})
}

func daemonChanges(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	dc, ok := authenticateDaemonDispatch(w, r, d)
	if !ok {
		return
	}
	storeIDPtr := httpx.QueryInt64Ptr(r, "storeId")
	sinceRev := int64(httpx.QueryInt(r, "sinceRevision", 0))
	if storeIDPtr == nil || *storeIDPtr <= 0 {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "storeId required"})
		return
	}
	rows, err := d.Store.Conn(r.Context()).QueryContext(
		r.Context(),
		`SELECT id, store_revision, operation, path, document_version, content_sha256, gmt_create
		 FROM memory_change
		 WHERE tenant_id = ? AND store_id = ? AND store_revision > ?
		 ORDER BY store_revision ASC LIMIT 200`,
		dc.TenantID, *storeIDPtr, sinceRev,
	)
	if err != nil {
		result.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": "query failed"})
		return
	}
	defer rows.Close()
	changes := make([]map[string]any, 0)
	for rows.Next() {
		var id, rev int64
		var op, pth, created string
		var dver int
		var sha sql.NullString
		if rows.Scan(&id, &rev, &op, &pth, &dver, &sha, &created) == nil {
			changes = append(changes, map[string]any{
				"id":              id,
				"storeRevision":   rev,
				"operation":       op,
				"path":            pth,
				"documentVersion": dver,
				"contentSha256":   nullStrPtr(sha),
				"gmtCreate":       created,
			})
		}
	}
	result.WriteJSON(w, http.StatusOK, map[string]any{"changes": changes})
}

func daemonMutate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	dc, ok := authenticateDaemonDispatch(w, r, d)
	if !ok {
		return
	}
	var req struct {
		StoreID           int64   `json:"storeId"`
		Operation         string  `json:"operation"`
		Path              string  `json:"path"`
		NewPath           string  `json:"newPath"`
		ContentMd         string  `json:"contentMd"`
		ExpectedVersion   *int    `json:"expectedVersion"`
		IdempotencyKey    string  `json:"idempotencyKey"`
		ProviderSessionID *string `json:"providerSessionId"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil || req.StoreID <= 0 {
		result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid mutation request"})
		return
	}
	ctx := r.Context()
	store, sErr := loadMemoryStoreByID(ctx, d, dc.TenantID, req.StoreID)
	if sErr != nil {
		result.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "store not found"})
		return
	}

	var docOut *MemoryDocumentVO
	var mutErr *result.BizError
	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		did := dc.DispatchID
		docOut, mutErr = applyStoreDocumentMutation(txCtx, d, store, memoryMutateParams{
			Operation:         req.Operation,
			Path:              req.Path,
			NewPath:           req.NewPath,
			ContentMd:         req.ContentMd,
			ExpectedVersion:   req.ExpectedVersion,
			IdempotencyKey:    req.IdempotencyKey,
			ActorType:         "AGENT",
			ActorRef:          strconv.FormatInt(dc.AgentID, 10),
			DispatchID:        &did,
			ProviderSessionID: trimPtr(req.ProviderSessionID),
		})
		if mutErr != nil {
			return mutErr
		}
		return nil
	})
	if mutErr != nil {
		st := mutErr.HTTPStatus
		if st <= 0 || st == http.StatusOK {
			st = http.StatusBadRequest
		}
		result.WriteJSON(w, st, map[string]any{"code": mutErr.Code, "error": mutErr.Error()})
		return
	}
	result.WriteJSON(w, http.StatusOK, map[string]any{
		"storeRevision": store.CurrentRevision,
		"document":      docOut,
	})
}

func daemonRecall(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	dc, ok := authenticateDaemonDispatch(w, r, d)
	if !ok {
		return
	}
	var req struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	_ = httpx.ReadOptionalJSON(r, &req)
	if req.Limit <= 0 || req.Limit > 50 {
		req.Limit = 10
	}
	ctx := r.Context()
	stores := loadAccessibleDaemonStores(ctx, d, dc)
	kw := strings.ToLower(strings.TrimSpace(req.Query))

	type scoredHit struct {
		score int
		item  map[string]any
	}
	var hits []scoredHit
	for _, st := range stores {
		rows, err := d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT path, content_md, version FROM memory_document WHERE tenant_id = ? AND store_id = ? AND deleted_at IS NULL`,
			dc.TenantID, st.ID,
		)
		if err != nil {
			continue
		}
		for rows.Next() {
			var pth, cmd string
			var ver int
			if rows.Scan(&pth, &cmd, &ver) == nil {
				score := 1
				if kw != "" {
					cnt := strings.Count(strings.ToLower(pth+"\n"+cmd), kw)
					if cnt == 0 {
						continue
					}
					score = cnt
				}
				snippet := cmd
				if len(snippet) > 400 {
					snippet = snippet[:400]
				}
				hits = append(hits, scoredHit{
					score: score,
					item: map[string]any{
						"storeId": st.ID,
						"scope":   st.Scope,
						"path":    pth,
						"version": ver,
						"snippet": snippet,
						"score":   score,
					},
				})
			}
		}
		rows.Close()
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	if len(hits) > req.Limit {
		hits = hits[:req.Limit]
	}
	items := make([]map[string]any, 0, len(hits))
	for _, h := range hits {
		items = append(items, h.item)
	}
	result.WriteJSON(w, http.StatusOK, map[string]any{"results": items})
}
