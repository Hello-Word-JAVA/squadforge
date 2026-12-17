package phase2

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"os/exec"
	"strings"
	"time"
	"unicode"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

type RepoVO struct {
	ID               int64   `json:"id"`
	Name             string  `json:"name"`
	URL              string  `json:"url"`
	DefaultBranch    string  `json:"defaultBranch"`
	DesignBaseBranch *string `json:"designBaseBranch"`
	Description      *string `json:"description"`
	ScanStatus       string  `json:"scanStatus"`
	HasConclusion    bool    `json:"hasConclusion"`
	Version          int     `json:"version"`
	GmtCreate        string  `json:"gmtCreate"`
	GmtModified      string  `json:"gmtModified"`
}

type RepoConclusionVO struct {
	ID          int64   `json:"id"`
	RepoID      int64   `json:"repoId"`
	Purpose     *string `json:"purpose"`
	KeyBusiness *string `json:"keyBusiness"`
	Upstreams   *string `json:"upstreams"`
	Downstreams *string `json:"downstreams"`
	SummaryMd   *string `json:"summaryMd"`
	AiSessionID *int64  `json:"aiSessionId"`
	Version     int     `json:"version"`
	GmtCreate   string  `json:"gmtCreate"`
	GmtModified string  `json:"gmtModified"`
}

type RepoRelationVO struct {
	ID           int64   `json:"id"`
	FromRepoID   int64   `json:"fromRepoId"`
	FromRepoName string  `json:"fromRepoName"`
	ToRepoID     int64   `json:"toRepoId"`
	ToRepoName   string  `json:"toRepoName"`
	RelationType string  `json:"relationType"`
	Description  *string `json:"description"`
	AiSessionID  *int64  `json:"aiSessionId"`
	GmtCreate    string  `json:"gmtCreate"`
}

type FrontendProjectProbeVO struct {
	ID              int64   `json:"id"`
	WorkspaceID     int64   `json:"workspaceId"`
	RepoID          int64   `json:"repoId"`
	Status          string  `json:"status"`
	DetectorVersion string  `json:"detectorVersion"`
	Branch          *string `json:"branch"`
	CommitSha       *string `json:"commitSha"`
	CandidateCount  int     `json:"candidateCount"`
	Error           *string `json:"error"`
	StartedAt       *string `json:"startedAt"`
	FinishedAt      *string `json:"finishedAt"`
	Version         int     `json:"version"`
	GmtCreate       string  `json:"gmtCreate"`
	GmtModified     string  `json:"gmtModified"`
}

type FrontendProjectProfileVO struct {
	ID               int64          `json:"id"`
	WorkspaceID      int64          `json:"workspaceId"`
	RepoID           int64          `json:"repoId"`
	ProbeID          int64          `json:"probeId"`
	Branch           *string        `json:"branch"`
	CommitSha        *string        `json:"commitSha"`
	AppRoot          string         `json:"appRoot"`
	PackageName      *string        `json:"packageName"`
	DetectorVersion  string         `json:"detectorVersion"`
	Profile          map[string]any `json:"profile"`
	Evidence         map[string]any `json:"evidence"`
	LooksLikeLibrary bool           `json:"looksLikeLibrary"`
	Version          int            `json:"version"`
	GmtCreate        string         `json:"gmtCreate"`
	GmtModified      string         `json:"gmtModified"`
}

func registerRepoRoutes(reg *registry.Registry, d *app.Deps) {
	// RepoController (12 routes)
	handleRoute(reg, "repo.RepoController.create:POST:/api/repos", http.MethodPost, "/api/repos", func(w http.ResponseWriter, r *http.Request) {
		repoCreate(w, r, d)
	})
	handleRoute(reg, "repo.RepoController.testConnection:POST:/api/repos/test-connection", http.MethodPost, "/api/repos/test-connection", func(w http.ResponseWriter, r *http.Request) {
		repoTestConnection(w, r, d)
	})
	handleRoute(reg, "repo.RepoController.list:GET:/api/repos", http.MethodGet, "/api/repos", func(w http.ResponseWriter, r *http.Request) {
		repoList(w, r, d)
	})
	handleRoute(reg, "repo.RepoController.get:GET:/api/repos/{id}", http.MethodGet, "/api/repos/{id}", func(w http.ResponseWriter, r *http.Request) {
		repoGet(w, r, d)
	})
	handleRoute(reg, "repo.RepoController.update:PUT:/api/repos/{id}", http.MethodPut, "/api/repos/{id}", func(w http.ResponseWriter, r *http.Request) {
		repoUpdate(w, r, d)
	})
	handleRoute(reg, "repo.RepoController.delete:DELETE:/api/repos/{id}", http.MethodDelete, "/api/repos/{id}", func(w http.ResponseWriter, r *http.Request) {
		repoDelete(w, r, d)
	})
	handleRoute(reg, "repo.RepoController.startScan:POST:/api/repos/{id}/scan", http.MethodPost, "/api/repos/{id}/scan", func(w http.ResponseWriter, r *http.Request) {
		repoStartScan(w, r, d)
	})
	handleRoute(reg, "repo.RepoController.getConclusion:GET:/api/repos/{id}/conclusion", http.MethodGet, "/api/repos/{id}/conclusion", func(w http.ResponseWriter, r *http.Request) {
		repoGetConclusion(w, r, d)
	})
	handleRoute(reg, "repo.RepoController.updateConclusion:PUT:/api/repos/{id}/conclusion", http.MethodPut, "/api/repos/{id}/conclusion", func(w http.ResponseWriter, r *http.Request) {
		repoUpdateConclusion(w, r, d)
	})
	handleRoute(reg, "repo.RepoController.listRelations:GET:/api/repos/relations", http.MethodGet, "/api/repos/relations", func(w http.ResponseWriter, r *http.Request) {
		repoListRelations(w, r, d)
	})
	handleRoute(reg, "repo.RepoController.createRelation:POST:/api/repos/relations", http.MethodPost, "/api/repos/relations", func(w http.ResponseWriter, r *http.Request) {
		repoCreateRelation(w, r, d)
	})
	handleRoute(reg, "repo.RepoController.deleteRelation:DELETE:/api/repos/relations/{id}", http.MethodDelete, "/api/repos/relations/{id}", func(w http.ResponseWriter, r *http.Request) {
		repoDeleteRelation(w, r, d)
	})

	// FrontendProjectController (7 routes)
	handleRoute(reg, "repo.FrontendProjectController.discover:POST:/api/repos/frontend-projects/discover", http.MethodPost, "/api/repos/frontend-projects/discover", func(w http.ResponseWriter, r *http.Request) {
		fpRetired(w, r, d)
	})
	handleRoute(reg, "repo.FrontendProjectController.probe:POST:/api/repos/{id}/frontend-projects/probe", http.MethodPost, "/api/repos/{id}/frontend-projects/probe", func(w http.ResponseWriter, r *http.Request) {
		fpRetired(w, r, d)
	})
	handleRoute(reg, "repo.FrontendProjectController.latest:GET:/api/repos/{id}/frontend-projects/latest", http.MethodGet, "/api/repos/{id}/frontend-projects/latest", func(w http.ResponseWriter, r *http.Request) {
		fpLatest(w, r, d)
	})
	handleRoute(reg, "repo.FrontendProjectController.listProfiles:GET:/api/repos/{id}/frontend-projects", http.MethodGet, "/api/repos/{id}/frontend-projects", func(w http.ResponseWriter, r *http.Request) {
		fpListProfiles(w, r, d)
	})
	handleRoute(reg, "repo.FrontendProjectController.listProbes:GET:/api/repos/{id}/frontend-projects/probes", http.MethodGet, "/api/repos/{id}/frontend-projects/probes", func(w http.ResponseWriter, r *http.Request) {
		fpListProbes(w, r, d)
	})
	handleRoute(reg, "repo.FrontendProjectController.getProbe:GET:/api/repos/frontend-projects/probes/{probeId}", http.MethodGet, "/api/repos/frontend-projects/probes/{probeId}", func(w http.ResponseWriter, r *http.Request) {
		fpGetProbe(w, r, d)
	})
	handleRoute(reg, "repo.FrontendProjectController.getProfile:GET:/api/repos/frontend-projects/profiles/{profileId}", http.MethodGet, "/api/repos/frontend-projects/profiles/{profileId}", func(w http.ResponseWriter, r *http.Request) {
		fpGetProfile(w, r, d)
	})
}

func validateRepoName(raw string) (string, *result.BizError) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", result.FromErrorDef(result.ErrRepoNameRequired, http.StatusOK)
	}
	if len([]rune(name)) > 128 || name == "." || name == ".." ||
		strings.ContainsAny(name, `/\:`) || strings.Contains(name, "..") {
		return "", result.FromErrorDef(result.ErrRepoNameInvalid, http.StatusOK)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", result.FromErrorDef(result.ErrRepoNameInvalid, http.StatusOK)
		}
	}
	return name, nil
}

func loadRepoVO(ctx context.Context, d *app.Deps, wsID, id int64) (*RepoVO, *result.BizError) {
	var vo RepoVO
	var designBranch, desc, scanSt sql.NullString
	var hasConc int
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT r.id, r.name, r.url, r.default_branch, r.design_base_branch, r.description, r.scan_status, r.version, r.gmt_create, r.gmt_modified,
		        EXISTS(SELECT 1 FROM repo_conclusion rc WHERE rc.tenant_id = r.tenant_id AND rc.repo_id = r.id AND rc.is_deleted = 0) AS has_conc
		 FROM repo r
		 WHERE r.id = ? AND r.tenant_id = ? AND r.is_deleted = 0`,
		id, wsID,
	).Scan(&vo.ID, &vo.Name, &vo.URL, &vo.DefaultBranch, &designBranch, &desc, &scanSt, &vo.Version, &vo.GmtCreate, &vo.GmtModified, &hasConc)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrRepoNotFound, http.StatusOK)
	}
	vo.DesignBaseBranch = nullStrPtr(designBranch)
	vo.Description = nullStrPtr(desc)
	if scanSt.Valid && scanSt.String != "" {
		vo.ScanStatus = scanSt.String
	} else {
		vo.ScanStatus = "IDLE"
	}
	vo.HasConclusion = hasConc != 0
	return &vo, nil
}

func repoCreate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "repo.create", "REPO")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Name             string  `json:"name"`
		URL              string  `json:"url"`
		DefaultBranch    string  `json:"defaultBranch"`
		DesignBaseBranch *string `json:"designBaseBranch"`
		Description      *string `json:"description"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	name, nErr := validateRepoName(req.Name)
	if nErr != nil {
		result.WriteError(w, r, nErr)
		return
	}
	repoURL := strings.TrimSpace(req.URL)
	if repoURL == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrRepoUrlRequired, http.StatusOK))
		return
	}
	defBranch := strings.TrimSpace(req.DefaultBranch)
	if defBranch == "" {
		defBranch = "main"
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO repo (tenant_id, name, url, default_branch, design_base_branch, description, scan_status, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, ?, ?, ?, ?, ?, 'IDLE', ?, ?, 0, 0)`,
		wsID, name, repoURL, defBranch, trimPtr(req.DesignBaseBranch), trimPtr(req.Description), p.UserID, p.UserID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}
	newID, _ := res.LastInsertId()
	recordAudit(ctx, d, wsID, p.UserID, "REPO", "CREATE", "REPO", newID, map[string]any{"name": name, "url": repoURL})
	vo, loadErr := loadRepoVO(ctx, d, wsID, newID)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	result.WriteOK(w, vo)
}

func repoTestConnection(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	_, bizErr := requireWS(r, d, "READ_WRITE", "repo.testConnection", "REPO")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		URL           string `json:"url"`
		DefaultBranch string `json:"defaultBranch"`
		Branch        string `json:"branch"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	repoURL := strings.TrimSpace(req.URL)
	if repoURL == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrRepoUrlRequired, http.StatusOK))
		return
	}
	branch := strings.TrimSpace(req.DefaultBranch)
	if branch == "" {
		branch = strings.TrimSpace(req.Branch)
	}

	cmdCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	args := []string{"ls-remote", "--heads", repoURL}
	if branch != "" {
		args = append(args, branch)
	}
	cmd := exec.CommandContext(cmdCtx, "git", args...)
	cmd.Env = append(cmd.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=echo")
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		if len(msg) > 512 {
			msg = msg[:512]
		}
		result.WriteOK(w, map[string]any{
			"success": false,
			"message": msg,
		})
		return
	}
	result.WriteOK(w, map[string]any{
		"success": true,
		"message": "ok",
	})
}

func repoList(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "repo.list", "REPO")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	kw := strings.TrimSpace(r.URL.Query().Get("keyword"))

	q := `SELECT r.id, r.name, r.url, r.default_branch, r.design_base_branch, r.description, r.scan_status, r.version, r.gmt_create, r.gmt_modified,
	             EXISTS(SELECT 1 FROM repo_conclusion rc WHERE rc.tenant_id = r.tenant_id AND rc.repo_id = r.id AND rc.is_deleted = 0) AS has_conc
	      FROM repo r WHERE r.tenant_id = ? AND r.is_deleted = 0`
	args := []any{wsID}
	if kw != "" {
		like := "%" + kw + "%"
		q += ` AND (r.name LIKE ? OR r.url LIKE ? OR r.description LIKE ?)`
		args = append(args, like, like, like)
	}
	q += ` ORDER BY r.id DESC`

	rows, err := d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()

	out := make([]RepoVO, 0)
	for rows.Next() {
		var vo RepoVO
		var designBranch, desc, scanSt sql.NullString
		var hasConc int
		if err := rows.Scan(&vo.ID, &vo.Name, &vo.URL, &vo.DefaultBranch, &designBranch, &desc, &scanSt, &vo.Version, &vo.GmtCreate, &vo.GmtModified, &hasConc); err == nil {
			vo.DesignBaseBranch = nullStrPtr(designBranch)
			vo.Description = nullStrPtr(desc)
			if scanSt.Valid && scanSt.String != "" {
				vo.ScanStatus = scanSt.String
			} else {
				vo.ScanStatus = "IDLE"
			}
			vo.HasConclusion = hasConc != 0
			out = append(out, vo)
		}
	}
	result.WriteOK(w, out)
}

func repoGet(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "repo.get", "REPO")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	vo, loadErr := loadRepoVO(r.Context(), d, p.CurrentWorkspaceID, id)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	result.WriteOK(w, vo)
}

func repoUpdate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "repo.update", "REPO")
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
	cur, loadErr := loadRepoVO(ctx, d, wsID, id)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}

	var req struct {
		Name             *string `json:"name"`
		URL              *string `json:"url"`
		DefaultBranch    *string `json:"defaultBranch"`
		DesignBaseBranch *string `json:"designBaseBranch"`
		Description      *string `json:"description"`
		Version          *int    `json:"version"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	if req.Version != nil && *req.Version != cur.Version {
		result.WriteError(w, r, result.FromErrorDef(result.ErrRepoVersionConflict, http.StatusOK))
		return
	}

	newName := cur.Name
	if req.Name != nil {
		validated, nErr := validateRepoName(*req.Name)
		if nErr != nil {
			result.WriteError(w, r, nErr)
			return
		}
		newName = validated
	}
	newURL := cur.URL
	if req.URL != nil {
		newURL = strings.TrimSpace(*req.URL)
		if newURL == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrRepoUrlRequired, http.StatusOK))
			return
		}
	}
	newBranch := cur.DefaultBranch
	if req.DefaultBranch != nil && strings.TrimSpace(*req.DefaultBranch) != "" {
		newBranch = strings.TrimSpace(*req.DefaultBranch)
	}
	newDesignBranch := cur.DesignBaseBranch
	if req.DesignBaseBranch != nil {
		newDesignBranch = trimPtr(req.DesignBaseBranch)
	}
	newDesc := cur.Description
	if req.Description != nil {
		newDesc = trimPtr(req.Description)
	}

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE repo
		 SET name = ?, url = ?, default_branch = ?, design_base_branch = ?, description = ?,
		     modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND version = ? AND is_deleted = 0`,
		newName, newURL, newBranch, newDesignBranch, newDesc, p.UserID, id, wsID, cur.Version,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrConflict, http.StatusConflict))
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrRepoVersionConflict, http.StatusOK))
		return
	}
	vo, _ := loadRepoVO(ctx, d, wsID, id)
	result.WriteOK(w, vo)
}

func repoDelete(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "repo.delete", "REPO")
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
	cur, loadErr := loadRepoVO(ctx, d, wsID, id)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}

	var inUse int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1)
		 FROM agent_repo_perm rp
		 INNER JOIN agent_version av ON av.id = rp.agent_version_id AND av.is_deleted = 0
		 INNER JOIN agent a ON a.id = av.agent_id AND a.is_deleted = 0
		 WHERE rp.tenant_id = ? AND rp.repo_id = ?`,
		wsID, id,
	).Scan(&inUse)
	if inUse > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrRepoDeleteInUse, http.StatusOK))
		return
	}

	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		_, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE repo SET is_deleted = 1, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
			p.UserID, id, wsID,
		)
		if err != nil {
			return err
		}
		_, _ = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE repo_relation SET is_deleted = 1, modifier_id = ?, gmt_modified = CURRENT_TIMESTAMP
			 WHERE tenant_id = ? AND (from_repo_id = ? OR to_repo_id = ?) AND is_deleted = 0`,
			p.UserID, wsID, id, id,
		)
		_, _ = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE repo_conclusion SET is_deleted = 1, modifier_id = ?, gmt_modified = CURRENT_TIMESTAMP
			 WHERE tenant_id = ? AND repo_id = ? AND is_deleted = 0`,
			p.UserID, wsID, id,
		)
		recordAudit(txCtx, d, wsID, p.UserID, "REPO", "DELETE", "REPO", id, map[string]any{"name": cur.Name})
		return nil
	})
	result.WriteOK[any](w, nil)
}

func repoStartScan(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "repo.startScan", "REPO")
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
	cur, loadErr := loadRepoVO(ctx, d, wsID, id)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	if cur.ScanStatus == "SCANNING" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrRepoAlreadyScanning, http.StatusOK))
		return
	}
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE repo SET scan_status = 'COMPLETED', modifier_id = ?, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		p.UserID, id, wsID,
	)
	var concExists int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM repo_conclusion WHERE tenant_id = ? AND repo_id = ? AND is_deleted = 0`,
		wsID, id,
	).Scan(&concExists)
	if concExists == 0 {
		summary := "# " + cur.Name + "\n\nRepository registered at `" + cur.URL + "` (default branch `" + cur.DefaultBranch + "`)."
		_, _ = d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO repo_conclusion (tenant_id, repo_id, purpose, summary_md, version, creator_id, modifier_id, is_deleted)
			 VALUES (?, ?, ?, ?, 0, ?, ?, 0)`,
			wsID, id, cur.Description, summary, p.UserID, p.UserID,
		)
	}
	vo, _ := loadRepoVO(ctx, d, wsID, id)
	result.WriteOK(w, vo)
}

func loadRepoConclusionVO(ctx context.Context, d *app.Deps, wsID, repoID int64) (*RepoConclusionVO, *result.BizError) {
	var vo RepoConclusionVO
	var purpose, keyBiz, up, down, summary sql.NullString
	var aiSid sql.NullInt64
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, repo_id, purpose, key_business, upstreams, downstreams, summary_md, ai_session_id, version, gmt_create, gmt_modified
		 FROM repo_conclusion
		 WHERE tenant_id = ? AND repo_id = ? AND is_deleted = 0
		 ORDER BY id DESC LIMIT 1`,
		wsID, repoID,
	).Scan(&vo.ID, &vo.RepoID, &purpose, &keyBiz, &up, &down, &summary, &aiSid, &vo.Version, &vo.GmtCreate, &vo.GmtModified)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrRepoConclusionNotFound, http.StatusOK)
	}
	vo.Purpose = nullStrPtr(purpose)
	vo.KeyBusiness = nullStrPtr(keyBiz)
	vo.Upstreams = nullStrPtr(up)
	vo.Downstreams = nullStrPtr(down)
	vo.SummaryMd = nullStrPtr(summary)
	vo.AiSessionID = nullInt64Ptr(aiSid)
	return &vo, nil
}

func repoGetConclusion(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "repo.getConclusion", "REPO")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	repoID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if _, rErr := loadRepoVO(r.Context(), d, p.CurrentWorkspaceID, repoID); rErr != nil {
		result.WriteError(w, r, rErr)
		return
	}
	vo, loadErr := loadRepoConclusionVO(r.Context(), d, p.CurrentWorkspaceID, repoID)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	result.WriteOK(w, vo)
}

func repoUpdateConclusion(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "repo.updateConclusion", "REPO")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	repoID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	if _, rErr := loadRepoVO(ctx, d, wsID, repoID); rErr != nil {
		result.WriteError(w, r, rErr)
		return
	}

	var req struct {
		Purpose     *string `json:"purpose"`
		KeyBusiness *string `json:"keyBusiness"`
		Upstreams   *string `json:"upstreams"`
		Downstreams *string `json:"downstreams"`
		SummaryMd   *string `json:"summaryMd"`
		Version     *int    `json:"version"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}

	existing, _ := loadRepoConclusionVO(ctx, d, wsID, repoID)
	if existing == nil {
		_, err := d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO repo_conclusion (tenant_id, repo_id, purpose, key_business, upstreams, downstreams, summary_md, version, creator_id, modifier_id, is_deleted)
			 VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?, ?, 0)`,
			wsID, repoID, trimPtr(req.Purpose), trimPtr(req.KeyBusiness), trimPtr(req.Upstreams), trimPtr(req.Downstreams), trimPtr(req.SummaryMd), p.UserID, p.UserID,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
			return
		}
	} else {
		if req.Version != nil && *req.Version != existing.Version {
			result.WriteError(w, r, result.FromErrorDef(result.ErrRepoVersionConflict, http.StatusOK))
			return
		}
		_, err := d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE repo_conclusion
			 SET purpose = ?, key_business = ?, upstreams = ?, downstreams = ?, summary_md = ?,
			     modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ? AND tenant_id = ?`,
			trimPtr(req.Purpose), trimPtr(req.KeyBusiness), trimPtr(req.Upstreams), trimPtr(req.Downstreams), trimPtr(req.SummaryMd),
			p.UserID, existing.ID, wsID,
		)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
			return
		}
	}
	vo, _ := loadRepoConclusionVO(ctx, d, wsID, repoID)
	result.WriteOK(w, vo)
}

func repoListRelations(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "repo.listRelations", "REPO")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	repoIDPtr := httpx.QueryInt64Ptr(r, "repoId")

	q := `SELECT rr.id, rr.from_repo_id, COALESCE(rf.name, ''), rr.to_repo_id, COALESCE(rt.name, ''),
	             rr.relation_type, rr.description, rr.ai_session_id, rr.gmt_create
	      FROM repo_relation rr
	      INNER JOIN repo rf ON rf.id = rr.from_repo_id AND rf.is_deleted = 0
	      INNER JOIN repo rt ON rt.id = rr.to_repo_id AND rt.is_deleted = 0
	      WHERE rr.tenant_id = ? AND rr.is_deleted = 0`
	args := []any{wsID}
	if repoIDPtr != nil && *repoIDPtr > 0 {
		q += ` AND (rr.from_repo_id = ? OR rr.to_repo_id = ?)`
		args = append(args, *repoIDPtr, *repoIDPtr)
	}
	q += ` ORDER BY rr.id ASC`

	rows, err := d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()

	out := make([]RepoRelationVO, 0)
	for rows.Next() {
		var vo RepoRelationVO
		var desc sql.NullString
		var aiSid sql.NullInt64
		if err := rows.Scan(&vo.ID, &vo.FromRepoID, &vo.FromRepoName, &vo.ToRepoID, &vo.ToRepoName, &vo.RelationType, &desc, &aiSid, &vo.GmtCreate); err == nil {
			vo.Description = nullStrPtr(desc)
			vo.AiSessionID = nullInt64Ptr(aiSid)
			out = append(out, vo)
		}
	}
	result.WriteOK(w, out)
}

func repoCreateRelation(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "repo.createRelation", "REPO")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		FromRepoID   int64   `json:"fromRepoId"`
		ToRepoID     int64   `json:"toRepoId"`
		RelationType string  `json:"relationType"`
		Description  *string `json:"description"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	if req.FromRepoID <= 0 || req.ToRepoID <= 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	if req.FromRepoID == req.ToRepoID {
		result.WriteError(w, r, result.FromErrorDef(result.ErrRepoRelationSelfRef, http.StatusOK))
		return
	}
	relType := strings.ToUpper(strings.TrimSpace(req.RelationType))
	if relType == "" {
		relType = "DEPENDS_ON"
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	fromRepo, fErr := loadRepoVO(ctx, d, wsID, req.FromRepoID)
	if fErr != nil {
		result.WriteError(w, r, fErr)
		return
	}
	toRepo, tErr := loadRepoVO(ctx, d, wsID, req.ToRepoID)
	if tErr != nil {
		result.WriteError(w, r, tErr)
		return
	}

	var dup int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM repo_relation
		 WHERE tenant_id = ? AND from_repo_id = ? AND to_repo_id = ? AND relation_type = ? AND is_deleted = 0`,
		wsID, req.FromRepoID, req.ToRepoID, relType,
	).Scan(&dup)
	if dup > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrRepoRelationDuplicate, http.StatusOK))
		return
	}

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO repo_relation (tenant_id, from_repo_id, to_repo_id, relation_type, description, creator_id, modifier_id, is_deleted)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 0)`,
		wsID, req.FromRepoID, req.ToRepoID, relType, trimPtr(req.Description), p.UserID, p.UserID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrRepoRelationDuplicate, http.StatusOK))
		return
	}
	relID, _ := res.LastInsertId()
	result.WriteOK(w, RepoRelationVO{
		ID:           relID,
		FromRepoID:   req.FromRepoID,
		FromRepoName: fromRepo.Name,
		ToRepoID:     req.ToRepoID,
		ToRepoName:   toRepo.Name,
		RelationType: relType,
		Description:  trimPtr(req.Description),
		GmtCreate:    nowISO(),
	})
}

func repoDeleteRelation(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "repo.deleteRelation", "REPO")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	res, err := d.Store.Conn(r.Context()).ExecContext(
		r.Context(),
		`UPDATE repo_relation SET is_deleted = 1, modifier_id = ?, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		p.UserID, id, p.CurrentWorkspaceID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrRepoRelationNotFound, http.StatusOK))
		return
	}
	result.WriteOK[any](w, nil)
}

// --- FrontendProjectController ---

func fpRetired(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	if _, bizErr := requireWS(r, d, "READ_WRITE", "frontendProject.probe", "FRONTEND_PROJECT"); bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	result.WriteError(w, r, result.NewKeyedError(
		result.ErrParamInvalid.Code,
		"frontend.probe.retired",
		nil,
		"前端项目服务端探测已下线，请由执行器在交付阶段自动识别",
		http.StatusBadRequest,
		nil,
	))
}

func scanProbeRow(scanner interface{ Scan(dest ...any) error }) (*FrontendProjectProbeVO, error) {
	var vo FrontendProjectProbeVO
	var branch, sha, errMsg, started, finished sql.NullString
	err := scanner.Scan(
		&vo.ID, &vo.WorkspaceID, &vo.RepoID, &vo.Status, &vo.DetectorVersion,
		&branch, &sha, &vo.CandidateCount, &errMsg, &started, &finished,
		&vo.Version, &vo.GmtCreate, &vo.GmtModified,
	)
	if err != nil {
		return nil, err
	}
	vo.Branch = nullStrPtr(branch)
	vo.CommitSha = nullStrPtr(sha)
	vo.Error = nullStrPtr(errMsg)
	vo.StartedAt = nullStrPtr(started)
	vo.FinishedAt = nullStrPtr(finished)
	return &vo, nil
}

func scanProfileRow(scanner interface{ Scan(dest ...any) error }) (*FrontendProjectProfileVO, error) {
	var vo FrontendProjectProfileVO
	var branch, sha, pkgName, profJSON, evJSON sql.NullString
	var looksLib int
	err := scanner.Scan(
		&vo.ID, &vo.WorkspaceID, &vo.RepoID, &vo.ProbeID,
		&branch, &sha, &vo.AppRoot, &pkgName, &vo.DetectorVersion,
		&profJSON, &evJSON, &looksLib, &vo.Version, &vo.GmtCreate, &vo.GmtModified,
	)
	if err != nil {
		return nil, err
	}
	vo.Branch = nullStrPtr(branch)
	vo.CommitSha = nullStrPtr(sha)
	vo.PackageName = nullStrPtr(pkgName)
	vo.LooksLikeLibrary = looksLib != 0
	vo.Profile = map[string]any{}
	vo.Evidence = map[string]any{}
	if profJSON.Valid && profJSON.String != "" {
		_ = json.Unmarshal([]byte(profJSON.String), &vo.Profile)
	}
	if evJSON.Valid && evJSON.String != "" {
		_ = json.Unmarshal([]byte(evJSON.String), &vo.Evidence)
	}
	return &vo, nil
}

func fpLatest(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "frontendProject.latest", "FRONTEND_PROJECT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	repoID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	if _, rErr := loadRepoVO(ctx, d, wsID, repoID); rErr != nil {
		result.WriteError(w, r, rErr)
		return
	}

	row := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, workspace_id, repo_id, status, detector_version, branch, commit_sha, candidate_count, error, started_at, finished_at, version, gmt_create, gmt_modified
		 FROM frontend_project_probe
		 WHERE workspace_id = ? AND repo_id = ?
		 ORDER BY id DESC LIMIT 1`,
		wsID, repoID,
	)
	latestProbe, _ := scanProbeRow(row)

	profiles := make([]FrontendProjectProfileVO, 0)
	if latestProbe != nil {
		pRows, err := d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT id, workspace_id, repo_id, probe_id, branch, commit_sha, app_root, package_name, detector_version, profile_json, evidence_json, looks_like_library, version, gmt_create, gmt_modified
			 FROM frontend_project_profile
			 WHERE workspace_id = ? AND repo_id = ? AND probe_id = ?
			 ORDER BY id ASC`,
			wsID, repoID, latestProbe.ID,
		)
		if err == nil {
			for pRows.Next() {
				if prof, sErr := scanProfileRow(pRows); sErr == nil {
					profiles = append(profiles, *prof)
				}
			}
			pRows.Close()
		}
	}
	result.WriteOK(w, map[string]any{
		"probe":    latestProbe,
		"profiles": profiles,
	})
}

func fpListProfiles(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "frontendProject.listProfiles", "FRONTEND_PROJECT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	repoID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	if _, rErr := loadRepoVO(ctx, d, wsID, repoID); rErr != nil {
		result.WriteError(w, r, rErr)
		return
	}
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, workspace_id, repo_id, probe_id, branch, commit_sha, app_root, package_name, detector_version, profile_json, evidence_json, looks_like_library, version, gmt_create, gmt_modified
		 FROM frontend_project_profile
		 WHERE workspace_id = ? AND repo_id = ?
		 ORDER BY id DESC`,
		wsID, repoID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()
	out := make([]FrontendProjectProfileVO, 0)
	for rows.Next() {
		if prof, sErr := scanProfileRow(rows); sErr == nil {
			out = append(out, *prof)
		}
	}
	result.WriteOK(w, out)
}

func fpListProbes(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "frontendProject.listProbes", "FRONTEND_PROJECT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	repoID, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	if _, rErr := loadRepoVO(ctx, d, wsID, repoID); rErr != nil {
		result.WriteError(w, r, rErr)
		return
	}
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, workspace_id, repo_id, status, detector_version, branch, commit_sha, candidate_count, error, started_at, finished_at, version, gmt_create, gmt_modified
		 FROM frontend_project_probe
		 WHERE workspace_id = ? AND repo_id = ?
		 ORDER BY id DESC LIMIT 100`,
		wsID, repoID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()
	out := make([]FrontendProjectProbeVO, 0)
	for rows.Next() {
		if pr, sErr := scanProbeRow(rows); sErr == nil {
			out = append(out, *pr)
		}
	}
	result.WriteOK(w, out)
}

func fpGetProbe(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "frontendProject.getProbe", "FRONTEND_PROJECT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	probeID, bizErr := httpx.PathInt64(r, "probeId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	row := d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT id, workspace_id, repo_id, status, detector_version, branch, commit_sha, candidate_count, error, started_at, finished_at, version, gmt_create, gmt_modified
		 FROM frontend_project_probe
		 WHERE id = ? AND workspace_id = ?`,
		probeID, p.CurrentWorkspaceID,
	)
	pr, err := scanProbeRow(row)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrFrontendProjectProbeNotFound, http.StatusOK))
		return
	}
	result.WriteOK(w, pr)
}

func fpGetProfile(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "frontendProject.getProfile", "FRONTEND_PROJECT")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	profileID, bizErr := httpx.PathInt64(r, "profileId")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	row := d.Store.Conn(r.Context()).QueryRowContext(
		r.Context(),
		`SELECT id, workspace_id, repo_id, probe_id, branch, commit_sha, app_root, package_name, detector_version, profile_json, evidence_json, looks_like_library, version, gmt_create, gmt_modified
		 FROM frontend_project_profile
		 WHERE id = ? AND workspace_id = ?`,
		profileID, p.CurrentWorkspaceID,
	)
	prof, err := scanProfileRow(row)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrFrontendProjectProfileNotFound, http.StatusOK))
		return
	}
	result.WriteOK(w, prof)
}
