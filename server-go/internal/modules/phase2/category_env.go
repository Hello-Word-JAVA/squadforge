package phase2

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const maxCategoryDepth = 5

var envVarNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

var reservedEnvVarNames = map[string]bool{
	"CODEX_HOME":              true,
	"CLAUDE_CONFIG_DIR":       true,
	"QODER_CONFIG_DIR":        true,
	"QODERCN_CONFIG_DIR":      true,
	"QODER_INTEGRATION_ID":    true,
	"QODER_HOST_SERVICE_NAME": true,
	"GEMINI_CLI_HOME":         true,
	"CURSOR_CONFIG_DIR":       true,
	"OPENCODE_CONFIG_DIR":     true,
}

var allowedEnvPresetKeys = map[string]string{
	"qoder":   "envPreset.qoder",
	"qodercn": "envPreset.qodercn",
	"codex":   "envPreset.codex",
	"claude":  "envPreset.claude",
	"gemini":  "envPreset.gemini",
	"cursor":  "envPreset.cursor",
}

type CategoryVO struct {
	ID              int64        `json:"id"`
	ParentID        *int64       `json:"parentId"`
	Name            string       `json:"name"`
	Description     *string      `json:"description"`
	Depth           int          `json:"depth"`
	Path            string       `json:"path"`
	SkillCount      int64        `json:"skillCount"`
	TotalSkillCount int64        `json:"totalSkillCount"`
	Children        []CategoryVO `json:"children"`
	Version         int          `json:"version"`
	GmtCreate       string       `json:"gmtCreate"`
	GmtModified     string       `json:"gmtModified"`
}

type EnvironmentVariableVO struct {
	ID                  int64   `json:"id"`
	Name                string  `json:"name"`
	Value               string  `json:"value"`
	Description         *string `json:"description"`
	DescriptionLabelKey *string `json:"descriptionLabelKey"`
	OnlineMountCount    int64   `json:"onlineMountCount"`
	DraftMountCount     int64   `json:"draftMountCount"`
	Version             int     `json:"version"`
	GmtCreate           string  `json:"gmtCreate"`
	GmtModified         string  `json:"gmtModified"`
}

func registerCategoryAndEnvRoutes(reg *registry.Registry, d *app.Deps) {
	// CategoryController (5 routes)
	handleRoute(reg, "category.CategoryController.list:GET:/api/categories", http.MethodGet, "/api/categories", func(w http.ResponseWriter, r *http.Request) {
		catList(w, r, d)
	})
	handleRoute(reg, "category.CategoryController.get:GET:/api/categories/{id}", http.MethodGet, "/api/categories/{id}", func(w http.ResponseWriter, r *http.Request) {
		catGet(w, r, d)
	})
	handleRoute(reg, "category.CategoryController.create:POST:/api/categories", http.MethodPost, "/api/categories", func(w http.ResponseWriter, r *http.Request) {
		catCreate(w, r, d)
	})
	handleRoute(reg, "category.CategoryController.update:PUT:/api/categories/{id}", http.MethodPut, "/api/categories/{id}", func(w http.ResponseWriter, r *http.Request) {
		catUpdate(w, r, d)
	})
	handleRoute(reg, "category.CategoryController.delete:DELETE:/api/categories/{id}", http.MethodDelete, "/api/categories/{id}", func(w http.ResponseWriter, r *http.Request) {
		catDelete(w, r, d)
	})

	// EnvironmentVariableController (4 routes)
	handleRoute(reg, "environment.EnvironmentVariableController.list:GET:/api/environment-variables", http.MethodGet, "/api/environment-variables", func(w http.ResponseWriter, r *http.Request) {
		envList(w, r, d)
	})
	handleRoute(reg, "environment.EnvironmentVariableController.create:POST:/api/environment-variables", http.MethodPost, "/api/environment-variables", func(w http.ResponseWriter, r *http.Request) {
		envCreate(w, r, d)
	})
	handleRoute(reg, "environment.EnvironmentVariableController.update:PUT:/api/environment-variables/{id}", http.MethodPut, "/api/environment-variables/{id}", func(w http.ResponseWriter, r *http.Request) {
		envUpdate(w, r, d)
	})
	handleRoute(reg, "environment.EnvironmentVariableController.delete:DELETE:/api/environment-variables/{id}", http.MethodDelete, "/api/environment-variables/{id}", func(w http.ResponseWriter, r *http.Request) {
		envDelete(w, r, d)
	})
}

type categoryNode struct {
	id          int64
	parentID    *int64
	name        string
	description *string
	version     int
	gmtCreate   string
	gmtModified string
}

type categoryIndex struct {
	byID       map[int64]*categoryNode
	childrenOf map[int64][]int64
	roots      []int64
	skillCnt   map[int64]int64
}

func loadCategoryIndex(ctx context.Context, d *app.Deps, wsID int64) (*categoryIndex, error) {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, parent_id, name, description, version, gmt_create, gmt_modified
		 FROM asset_category
		 WHERE tenant_id = ? AND is_deleted = 0
		 ORDER BY id ASC`,
		wsID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	idx := &categoryIndex{
		byID:       make(map[int64]*categoryNode),
		childrenOf: make(map[int64][]int64),
		roots:      make([]int64, 0),
		skillCnt:   make(map[int64]int64),
	}
	var all []*categoryNode
	for rows.Next() {
		var n categoryNode
		var pid sql.NullInt64
		var desc sql.NullString
		if err := rows.Scan(&n.id, &pid, &n.name, &desc, &n.version, &n.gmtCreate, &n.gmtModified); err == nil {
			n.parentID = nullInt64Ptr(pid)
			n.description = nullStrPtr(desc)
			cp := n
			idx.byID[n.id] = &cp
			all = append(all, &cp)
		}
	}
	for _, n := range all {
		if n.parentID == nil || idx.byID[*n.parentID] == nil {
			idx.roots = append(idx.roots, n.id)
		} else {
			idx.childrenOf[*n.parentID] = append(idx.childrenOf[*n.parentID], n.id)
		}
	}

	cntRows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT r.category_id, COUNT(1)
		 FROM asset_category_ref r
		 INNER JOIN skill s ON s.id = r.asset_id AND s.tenant_id = r.tenant_id AND s.is_deleted = 0
		 WHERE r.tenant_id = ? AND r.asset_type = 'SKILL' AND r.is_deleted = 0
		 GROUP BY r.category_id`,
		wsID,
	)
	if err == nil {
		defer cntRows.Close()
		for cntRows.Next() {
			var cid, cnt int64
			if cntRows.Scan(&cid, &cnt) == nil {
				idx.skillCnt[cid] = cnt
			}
		}
	}
	return idx, nil
}

func (idx *categoryIndex) depthAndPath(id int64) (int, string) {
	var names []string
	cur := id
	visited := make(map[int64]bool)
	for cur > 0 && !visited[cur] {
		visited[cur] = true
		n := idx.byID[cur]
		if n == nil {
			break
		}
		names = append(names, n.name)
		if n.parentID == nil {
			break
		}
		cur = *n.parentID
	}
	for i, j := 0, len(names)-1; i < j; i, j = i+1, j-1 {
		names[i], names[j] = names[j], names[i]
	}
	return len(names), strings.Join(names, " → ")
}

func (idx *categoryIndex) subtreeHeight(id int64) int {
	maxChild := 0
	for _, cid := range idx.childrenOf[id] {
		h := idx.subtreeHeight(cid)
		if h > maxChild {
			maxChild = h
		}
	}
	return 1 + maxChild
}

func (idx *categoryIndex) isDescendant(candidateID, ancestorID int64) bool {
	if candidateID == ancestorID {
		return true
	}
	for _, cid := range idx.childrenOf[ancestorID] {
		if cid == candidateID || idx.isDescendant(candidateID, cid) {
			return true
		}
	}
	return false
}

func (idx *categoryIndex) collectSubtreeIDs(id int64, out *[]int64) {
	if idx.byID[id] == nil {
		return
	}
	*out = append(*out, id)
	for _, cid := range idx.childrenOf[id] {
		idx.collectSubtreeIDs(cid, out)
	}
}

func (idx *categoryIndex) buildVO(id int64) CategoryVO {
	n := idx.byID[id]
	depth, pathStr := idx.depthAndPath(id)
	direct := idx.skillCnt[id]
	total := direct
	childIDs := append([]int64(nil), idx.childrenOf[id]...)
	sort.Slice(childIDs, func(i, j int) bool {
		return strings.ToLower(idx.byID[childIDs[i]].name) < strings.ToLower(idx.byID[childIDs[j]].name)
	})
	children := make([]CategoryVO, 0, len(childIDs))
	for _, cid := range childIDs {
		cvo := idx.buildVO(cid)
		total += cvo.TotalSkillCount
		children = append(children, cvo)
	}
	return CategoryVO{
		ID:              n.id,
		ParentID:        n.parentID,
		Name:            n.name,
		Description:     n.description,
		Depth:           depth,
		Path:            pathStr,
		SkillCount:      direct,
		TotalSkillCount: total,
		Children:        children,
		Version:         n.version,
		GmtCreate:       n.gmtCreate,
		GmtModified:     n.gmtModified,
	}
}

func checkSiblingDuplicate(idx *categoryIndex, parentID *int64, name string, excludeID int64) bool {
	lower := strings.ToLower(name)
	for _, n := range idx.byID {
		if n.id == excludeID {
			continue
		}
		sameParent := (parentID == nil && n.parentID == nil) ||
			(parentID != nil && n.parentID != nil && *parentID == *n.parentID)
		if sameParent && strings.ToLower(n.name) == lower {
			return true
		}
	}
	return false
}

func catList(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "category.list", "CATEGORY")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	idx, err := loadCategoryIndex(r.Context(), d, p.CurrentWorkspaceID)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	roots := append([]int64(nil), idx.roots...)
	sort.Slice(roots, func(i, j int) bool {
		return strings.ToLower(idx.byID[roots[i]].name) < strings.ToLower(idx.byID[roots[j]].name)
	})
	tree := make([]CategoryVO, 0, len(roots))
	for _, rid := range roots {
		tree = append(tree, idx.buildVO(rid))
	}
	if strings.EqualFold(r.URL.Query().Get("flat"), "true") {
		flat := make([]CategoryVO, 0, len(idx.byID))
		var flatten func(items []CategoryVO)
		flatten = func(items []CategoryVO) {
			for _, it := range items {
				cp := it
				cp.Children = []CategoryVO{}
				flat = append(flat, cp)
				flatten(it.Children)
			}
		}
		flatten(tree)
		result.WriteOK(w, flat)
		return
	}
	result.WriteOK(w, tree)
}

func catGet(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "category.get", "CATEGORY")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	idx, err := loadCategoryIndex(r.Context(), d, p.CurrentWorkspaceID)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	if idx.byID[id] == nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrCategoryNotFound, http.StatusOK))
		return
	}
	result.WriteOK(w, idx.buildVO(id))
}

func catCreate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "category.create", "CATEGORY")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		ParentID    *int64  `json:"parentId"`
		Name        string  `json:"name"`
		Description *string `json:"description"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrCategoryNameRequired, http.StatusOK))
		return
	}
	if len([]rune(name)) > 128 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	idx, err := loadCategoryIndex(ctx, d, wsID)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}

	var parentPtr *int64
	if req.ParentID != nil && *req.ParentID > 0 {
		pid := *req.ParentID
		if idx.byID[pid] == nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrCategoryNotFound, http.StatusOK))
			return
		}
		pDepth, _ := idx.depthAndPath(pid)
		if pDepth+1 > maxCategoryDepth {
			result.WriteError(w, r, result.FromErrorDef(result.ErrCategoryDepthExceeded, http.StatusOK))
			return
		}
		parentPtr = &pid
	}

	if checkSiblingDuplicate(idx, parentPtr, name, 0) {
		result.WriteError(w, r, result.FromErrorDef(result.ErrCategoryDuplicateName, http.StatusOK))
		return
	}

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO asset_category (tenant_id, parent_id, name, description, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, ?, ?, ?, ?, ?, 0, 0)`,
		wsID, parentPtr, name, trimPtr(req.Description), p.UserID, p.UserID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrCategoryDuplicateName, http.StatusOK))
		return
	}
	newID, _ := res.LastInsertId()
	idx2, _ := loadCategoryIndex(ctx, d, wsID)
	result.WriteOK(w, idx2.buildVO(newID))
}

func catUpdate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "category.update", "CATEGORY")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	if r.Body == nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	defer r.Body.Close()
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 2*1024*1024))
	if err != nil || len(strings.TrimSpace(string(rawBody))) == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(rawBody, &rawMap); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	idx, err := loadCategoryIndex(ctx, d, wsID)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	cur := idx.byID[id]
	if cur == nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrCategoryNotFound, http.StatusOK))
		return
	}

	newName := cur.name
	if rawName, hasName := rawMap["name"]; hasName {
		var nm string
		if err := json.Unmarshal(rawName, &nm); err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		newName = strings.TrimSpace(nm)
		if newName == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrCategoryNameRequired, http.StatusOK))
			return
		}
	}

	newDesc := cur.description
	if rawDesc, hasDesc := rawMap["description"]; hasDesc {
		var ds *string
		if err := json.Unmarshal(rawDesc, &ds); err == nil {
			newDesc = trimPtr(ds)
		}
	}

	newParent := cur.parentID
	if rawParent, hasParent := rawMap["parentId"]; hasParent {
		if string(rawParent) == "null" {
			newParent = nil
		} else {
			var pid int64
			if err := json.Unmarshal(rawParent, &pid); err != nil {
				result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
				return
			}
			if pid <= 0 {
				newParent = nil
			} else {
				if idx.byID[pid] == nil {
					result.WriteError(w, r, result.FromErrorDef(result.ErrCategoryNotFound, http.StatusOK))
					return
				}
				if idx.isDescendant(pid, id) {
					result.WriteError(w, r, result.FromErrorDef(result.ErrCategoryCycleMove, http.StatusOK))
					return
				}
				pDepth, _ := idx.depthAndPath(pid)
				subH := idx.subtreeHeight(id)
				if pDepth+subH > maxCategoryDepth {
					result.WriteError(w, r, result.FromErrorDef(result.ErrCategoryDepthExceeded, http.StatusOK))
					return
				}
				newParent = &pid
			}
		}
	}

	if checkSiblingDuplicate(idx, newParent, newName, id) {
		result.WriteError(w, r, result.FromErrorDef(result.ErrCategoryDuplicateName, http.StatusOK))
		return
	}

	_, err = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE asset_category
		 SET parent_id = ?, name = ?, description = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		newParent, newName, newDesc, p.UserID, id, wsID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	idx2, _ := loadCategoryIndex(ctx, d, wsID)
	result.WriteOK(w, idx2.buildVO(id))
}

func catDelete(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "category.delete", "CATEGORY")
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
	idx, err := loadCategoryIndex(ctx, d, wsID)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	if idx.byID[id] == nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrCategoryNotFound, http.StatusOK))
		return
	}
	if len(idx.childrenOf[id]) > 0 || idx.skillCnt[id] > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrCategoryDeleteInUse, http.StatusOK))
		return
	}
	_, err = d.Store.Conn(ctx).ExecContext(
		ctx,
		`DELETE FROM asset_category WHERE id = ? AND tenant_id = ?`,
		id, wsID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	result.WriteOK[any](w, nil)
}

// Shared helpers for SkillController category integration:

func ensureRootCategoryByName(ctx context.Context, d *app.Deps, wsID, actorID int64, name string) (int64, error) {
	var id int64
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM asset_category WHERE tenant_id = ? AND parent_id IS NULL AND LOWER(name) = LOWER(?) AND is_deleted = 0 LIMIT 1`,
		wsID, name,
	).Scan(&id)
	if err == nil && id > 0 {
		return id, nil
	}
	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO asset_category (tenant_id, parent_id, name, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, NULL, ?, ?, ?, 0, 0)`,
		wsID, name, actorID, actorID,
	)
	if err != nil {
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id FROM asset_category WHERE tenant_id = ? AND parent_id IS NULL AND LOWER(name) = LOWER(?) AND is_deleted = 0 LIMIT 1`,
			wsID, name,
		).Scan(&id)
		return id, nil
	}
	return res.LastInsertId()
}

func assignSkillToCategory(ctx context.Context, d *app.Deps, wsID, actorID, skillID int64, categoryID *int64) *result.BizError {
	if categoryID != nil && *categoryID > 0 {
		var exists int
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM asset_category WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
			*categoryID, wsID,
		).Scan(&exists)
		if exists == 0 {
			return result.FromErrorDef(result.ErrCategoryNotFound, http.StatusOK)
		}
	}
	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`DELETE FROM asset_category_ref WHERE tenant_id = ? AND asset_type = 'SKILL' AND asset_id = ?`,
		wsID, skillID,
	)
	if categoryID != nil && *categoryID > 0 {
		_, err := d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO asset_category_ref (tenant_id, asset_type, asset_id, category_id, creator_id, modifier_id, is_deleted)
			 VALUES (?, 'SKILL', ?, ?, ?, ?, 0)`,
			wsID, skillID, *categoryID, actorID, actorID,
		)
		if err != nil {
			return result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
		}
	}
	return nil
}

type skillCatInfo struct {
	CategoryID   int64
	CategoryName string
	CategoryPath string
}

func loadSkillCategoryMap(ctx context.Context, d *app.Deps, wsID int64) map[int64]skillCatInfo {
	out := make(map[int64]skillCatInfo)
	idx, err := loadCategoryIndex(ctx, d, wsID)
	if err != nil {
		return out
	}
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT asset_id, category_id FROM asset_category_ref WHERE tenant_id = ? AND asset_type = 'SKILL' AND is_deleted = 0`,
		wsID,
	)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var sid, cid int64
		if rows.Scan(&sid, &cid) == nil {
			if n := idx.byID[cid]; n != nil {
				_, pth := idx.depthAndPath(cid)
				out[sid] = skillCatInfo{
					CategoryID:   cid,
					CategoryName: n.name,
					CategoryPath: pth,
				}
			}
		}
	}
	return out
}

func resolveCategoryFilterIDs(ctx context.Context, d *app.Deps, wsID, categoryID int64, includeDescendants bool) ([]int64, *result.BizError) {
	idx, err := loadCategoryIndex(ctx, d, wsID)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	if idx.byID[categoryID] == nil {
		return nil, result.FromErrorDef(result.ErrCategoryNotFound, http.StatusOK)
	}
	if !includeDescendants {
		return []int64{categoryID}, nil
	}
	var ids []int64
	idx.collectSubtreeIDs(categoryID, &ids)
	return ids, nil
}

// --- EnvironmentVariableController ---

func validateEnvVarName(raw string) (string, *result.BizError) {
	name := strings.TrimSpace(raw)
	if name == "" || len(name) > 128 || !envVarNameRe.MatchString(name) {
		return "", result.FromErrorDef(result.ErrEnvironmentVariableNameInvalid, http.StatusOK)
	}
	upper := strings.ToUpper(name)
	if strings.HasPrefix(upper, "SQUADFORGE_") || strings.HasPrefix(upper, "AUTOWONDER_") || reservedEnvVarNames[upper] {
		return "", result.FromErrorDef(result.ErrEnvironmentVariableNameReserved, http.StatusOK)
	}
	return name, nil
}

func loadEnvMountCounts(ctx context.Context, d *app.Deps, wsID int64) (onlineMap, draftMap map[int64]int64) {
	onlineMap = make(map[int64]int64)
	draftMap = make(map[int64]int64)
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT r.environment_variable_id,
		        SUM(CASE WHEN a.online_version_id = av.id THEN 1 ELSE 0 END) AS online_cnt,
		        SUM(CASE WHEN a.editing_version_id = av.id THEN 1 ELSE 0 END) AS draft_cnt
		 FROM agent_environment_variable_ref r
		 INNER JOIN agent_version av ON av.id = r.agent_version_id AND av.is_deleted = 0
		 INNER JOIN agent a ON a.id = av.agent_id AND a.is_deleted = 0
		 WHERE r.tenant_id = ?
		 GROUP BY r.environment_variable_id`,
		wsID,
	)
	if err != nil {
		return onlineMap, draftMap
	}
	defer rows.Close()
	for rows.Next() {
		var envID, onCnt, drCnt int64
		if rows.Scan(&envID, &onCnt, &drCnt) == nil {
			onlineMap[envID] = onCnt
			draftMap[envID] = drCnt
		}
	}
	return onlineMap, draftMap
}

func loadEnvVarVO(ctx context.Context, d *app.Deps, wsID, id int64) (*EnvironmentVariableVO, *result.BizError) {
	var vo EnvironmentVariableVO
	var desc, labelKey sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, name, description, description_label_key, version, gmt_create, gmt_modified
		 FROM environment_variable
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		id, wsID,
	).Scan(&vo.ID, &vo.Name, &desc, &labelKey, &vo.Version, &vo.GmtCreate, &vo.GmtModified)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrEnvironmentVariableNotFound, http.StatusOK)
	}
	vo.Value = "**"
	vo.Description = nullStrPtr(desc)
	vo.DescriptionLabelKey = nullStrPtr(labelKey)
	onMap, drMap := loadEnvMountCounts(ctx, d, wsID)
	vo.OnlineMountCount = onMap[vo.ID]
	vo.DraftMountCount = drMap[vo.ID]
	return &vo, nil
}

func envList(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "envVar.list", "ENVIRONMENT_VARIABLE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	kw := strings.TrimSpace(r.URL.Query().Get("keyword"))

	q := `SELECT id, name, description, description_label_key, version, gmt_create, gmt_modified
	      FROM environment_variable WHERE tenant_id = ? AND is_deleted = 0`
	args := []any{wsID}
	if kw != "" {
		like := "%" + kw + "%"
		q += ` AND (name LIKE ? OR description LIKE ?)`
		args = append(args, like, like)
	}
	q += ` ORDER BY name ASC, id ASC`

	rows, err := d.Store.Conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	defer rows.Close()

	onMap, drMap := loadEnvMountCounts(ctx, d, wsID)
	out := make([]EnvironmentVariableVO, 0)
	for rows.Next() {
		var vo EnvironmentVariableVO
		var desc, labelKey sql.NullString
		if err := rows.Scan(&vo.ID, &vo.Name, &desc, &labelKey, &vo.Version, &vo.GmtCreate, &vo.GmtModified); err == nil {
			vo.Value = "**"
			vo.Description = nullStrPtr(desc)
			vo.DescriptionLabelKey = nullStrPtr(labelKey)
			vo.OnlineMountCount = onMap[vo.ID]
			vo.DraftMountCount = drMap[vo.ID]
			out = append(out, vo)
		}
	}
	result.WriteOK(w, out)
}

func envCreate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "envVar.create", "ENVIRONMENT_VARIABLE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Name        string  `json:"name"`
		Value       *string `json:"value"`
		Description *string `json:"description"`
		PresetKey   *string `json:"presetKey"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	name, nErr := validateEnvVarName(req.Name)
	if nErr != nil {
		result.WriteError(w, r, nErr)
		return
	}
	if req.Value == nil || *req.Value == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrEnvironmentVariableValueRequired, http.StatusOK))
		return
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	var dup int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM environment_variable WHERE tenant_id = ? AND is_deleted = 0 AND LOWER(name) = LOWER(?)`,
		wsID, name,
	).Scan(&dup)
	if dup > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrEnvironmentVariableNameConflict, http.StatusOK))
		return
	}

	encRef, err := d.Crypto.Encrypt(*req.Value)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}

	var labelKeyPtr *string
	if req.PresetKey != nil {
		if lk, ok := allowedEnvPresetKeys[strings.ToLower(strings.TrimSpace(*req.PresetKey))]; ok {
			labelKeyPtr = &lk
		}
	}

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO environment_variable (tenant_id, name, credential_ref, description, description_label_key, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 0, 0)`,
		wsID, name, encRef, trimPtr(req.Description), labelKeyPtr, p.UserID, p.UserID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrEnvironmentVariableNameConflict, http.StatusOK))
		return
	}
	newID, _ := res.LastInsertId()
	recordAudit(ctx, d, wsID, p.UserID, "ENVIRONMENT_VARIABLE", "CREATE", "ENVIRONMENT_VARIABLE", newID, map[string]any{"name": name})
	vo, loadErr := loadEnvVarVO(ctx, d, wsID, newID)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	result.WriteOK(w, vo)
}

func envUpdate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "envVar.update", "ENVIRONMENT_VARIABLE")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Name        *string `json:"name"`
		Value       *string `json:"value"`
		Description *string `json:"description"`
		Version     *int    `json:"version"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	var curName, curCred string
	var curDesc, curLabelKey sql.NullString
	var curVer int
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT name, credential_ref, description, description_label_key, version
		 FROM environment_variable
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		id, wsID,
	).Scan(&curName, &curCred, &curDesc, &curLabelKey, &curVer)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrEnvironmentVariableNotFound, http.StatusOK))
		return
	}
	if req.Version != nil && *req.Version != curVer {
		result.WriteError(w, r, result.FromErrorDef(result.ErrEnvironmentVariableVersionConflict, http.StatusOK))
		return
	}

	newName := curName
	clearLabel := false
	if req.Name != nil {
		validated, nErr := validateEnvVarName(*req.Name)
		if nErr != nil {
			result.WriteError(w, r, nErr)
			return
		}
		if !strings.EqualFold(validated, curName) {
			var dup int
			_ = d.Store.Conn(ctx).QueryRowContext(
				ctx,
				`SELECT COUNT(1) FROM environment_variable WHERE tenant_id = ? AND is_deleted = 0 AND id <> ? AND LOWER(name) = LOWER(?)`,
				wsID, id, validated,
			).Scan(&dup)
			if dup > 0 {
				result.WriteError(w, r, result.FromErrorDef(result.ErrEnvironmentVariableNameConflict, http.StatusOK))
				return
			}
		}
		if validated != curName {
			clearLabel = true
		}
		newName = validated
	}

	newCred := curCred
	if req.Value != nil {
		if *req.Value == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrEnvironmentVariableValueRequired, http.StatusOK))
			return
		}
		enc, encErr := d.Crypto.Encrypt(*req.Value)
		if encErr != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
			return
		}
		newCred = enc
	}

	newDesc := nullStrPtr(curDesc)
	if req.Description != nil {
		newDesc = trimPtr(req.Description)
		clearLabel = true
	}
	newLabelKey := nullStrPtr(curLabelKey)
	if clearLabel {
		newLabelKey = nil
	}

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE environment_variable
		 SET name = ?, credential_ref = ?, description = ?, description_label_key = ?,
		     modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND version = ? AND is_deleted = 0`,
		newName, newCred, newDesc, newLabelKey, p.UserID, id, wsID, curVer,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrEnvironmentVariableNameConflict, http.StatusOK))
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrEnvironmentVariableVersionConflict, http.StatusOK))
		return
	}
	recordAudit(ctx, d, wsID, p.UserID, "ENVIRONMENT_VARIABLE", "UPDATE", "ENVIRONMENT_VARIABLE", id, map[string]any{"name": newName})
	vo, loadErr := loadEnvVarVO(ctx, d, wsID, id)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	result.WriteOK(w, vo)
}

func envDelete(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "ADMIN", "envVar.delete", "ENVIRONMENT_VARIABLE")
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

	var name string
	var curVer int
	if err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT name, version FROM environment_variable WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		id, wsID,
	).Scan(&name, &curVer); err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrEnvironmentVariableNotFound, http.StatusOK))
		return
	}
	if vStr := strings.TrimSpace(r.URL.Query().Get("version")); vStr != "" {
		if qVer := httpx.QueryInt(r, "version", -1); qVer >= 0 && qVer != curVer {
			result.WriteError(w, r, result.FromErrorDef(result.ErrEnvironmentVariableVersionConflict, http.StatusOK))
			return
		}
	}

	var inUse int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1)
		 FROM agent_environment_variable_ref r
		 INNER JOIN agent_version av ON av.id = r.agent_version_id AND av.is_deleted = 0
		 INNER JOIN agent a ON a.id = av.agent_id AND a.is_deleted = 0
		 WHERE r.tenant_id = ? AND r.environment_variable_id = ?`,
		wsID, id,
	).Scan(&inUse)
	if inUse > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrEnvironmentVariableDeleteInUse, http.StatusOK))
		return
	}

	_, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE environment_variable
		 SET is_deleted = id, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		p.UserID, id, wsID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	recordAudit(ctx, d, wsID, p.UserID, "ENVIRONMENT_VARIABLE", "DELETE", "ENVIRONMENT_VARIABLE", id, map[string]any{"name": name})
	result.WriteOK[any](w, nil)
}
