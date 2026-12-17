package phase2

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const (
	maxPackageEntries      = 500
	maxPackageInflatedByte = 100 * 1024 * 1024 // 100 MB
	maxPackageUploadByte   = 50 * 1024 * 1024  // 50 MB
	packageFormatZip       = "ZIP"
	packageFormatTarGz     = "TAR_GZ"
)

var hookNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

var allowedHookTriggers = map[string]bool{
	"beforeRepoPrepare": true,
	"afterRepoPrepare":  true,
	"beforeAgentStart":  true,
	"afterAgentExit":    true,
	"beforeStep":        true,
	"afterStep":         true,
	"beforeTool":        true,
	"afterTool":         true,
	"beforeCommit":      true,
	"beforePush":        true,
	"onFailure":         true,
	"cleanup":           true,
}

type SkillVO struct {
	ID               int64   `json:"id"`
	Type             string  `json:"type"`
	Name             string  `json:"name"`
	InstallSpec      *string `json:"installSpec"`
	Description      *string `json:"description"`
	SourceType       string  `json:"sourceType"`
	PackageOssRef    *string `json:"packageOssRef"`
	PackageFileName  *string `json:"packageFileName"`
	PackageSize      *int64  `json:"packageSize"`
	PackageMd5       *string `json:"packageMd5"`
	Version          int     `json:"version"`
	GmtCreate        string  `json:"gmtCreate"`
	GmtModified      string  `json:"gmtModified"`
	ModifierID       *int64  `json:"modifierId"`
	ModifierName     *string `json:"modifierName"`
	ModifierNameKind *string `json:"modifierNameKind,omitempty"`
	CategoryID       *int64  `json:"categoryId"`
	CategoryPath     *string `json:"categoryPath"`
}

type SkillPackageInspectVO struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
	FileName    string  `json:"fileName"`
	PackageSize int64   `json:"packageSize"`
}

type SkillPackageFileVO struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
	Size *int64 `json:"size"`
	Kind string `json:"kind"`
}

type SkillPackageFilesVO struct {
	Files  []SkillPackageFileVO `json:"files"`
	Format string               `json:"format"`
}

type SkillPackageFileContentVO struct {
	Path     string `json:"path"`
	FileName string `json:"fileName"`
	Content  string `json:"content"`
	Binary   bool   `json:"binary"`
}

type SkillConnectionTestVO struct {
	Success          bool             `json:"success"`
	Message          string           `json:"message"`
	OwnedFailureCode *string          `json:"ownedFailureCode,omitempty"`
	OwnedFailureArgs map[string]int64 `json:"ownedFailureArgs,omitempty"`
	DurationMs       int64            `json:"durationMs"`
	Tools            []map[string]any `json:"tools"`
}

type BatchSkillCategoryResultVO struct {
	SkillID    int64  `json:"skillId"`
	CategoryID *int64 `json:"categoryId"`
	Updated    bool   `json:"updated"`
	Success    bool   `json:"success"`
}

func registerSkillRoutes(reg *registry.Registry, d *app.Deps) {
	handleRoute(reg, "skill.SkillController.createBrowser:POST:/api/skills/browser", http.MethodPost, "/api/skills/browser", func(w http.ResponseWriter, r *http.Request) {
		skillCreateBrowser(w, r, d)
	})
	handleRoute(reg, "skill.SkillController.create:POST:/api/skills", http.MethodPost, "/api/skills", func(w http.ResponseWriter, r *http.Request) {
		skillCreate(w, r, d)
	})
	handleRoute(reg, "skill.SkillController.inspectPackage:POST:/api/skills/package/inspect", http.MethodPost, "/api/skills/package/inspect", func(w http.ResponseWriter, r *http.Request) {
		skillInspectPackage(w, r, d)
	})
	handleRoute(reg, "skill.SkillController.createFromPackage:POST:/api/skills/package", http.MethodPost, "/api/skills/package", func(w http.ResponseWriter, r *http.Request) {
		skillCreateFromPackage(w, r, d)
	})
	handleRoute(reg, "skill.SkillController.get:GET:/api/skills/{id}", http.MethodGet, "/api/skills/{id}", func(w http.ResponseWriter, r *http.Request) {
		skillGet(w, r, d)
	})
	handleRoute(reg, "skill.SkillController.packageFiles:GET:/api/skills/{id}/package/files", http.MethodGet, "/api/skills/{id}/package/files", func(w http.ResponseWriter, r *http.Request) {
		skillPackageFiles(w, r, d)
	})
	handleRoute(reg, "skill.SkillController.packageFile:GET:/api/skills/{id}/package/file", http.MethodGet, "/api/skills/{id}/package/file", func(w http.ResponseWriter, r *http.Request) {
		skillPackageFile(w, r, d)
	})
	handleRoute(reg, "skill.SkillController.downloadPackage:GET:/api/skills/{id}/package/download", http.MethodGet, "/api/skills/{id}/package/download", func(w http.ResponseWriter, r *http.Request) {
		skillDownloadPackage(w, r, d)
	})
	handleRoute(reg, "skill.SkillController.testConnection:POST:/api/skills/{id}/connection-test", http.MethodPost, "/api/skills/{id}/connection-test", func(w http.ResponseWriter, r *http.Request) {
		skillTestConnection(w, r, d)
	})
	handleRoute(reg, "skill.SkillController.list:GET:/api/skills", http.MethodGet, "/api/skills", func(w http.ResponseWriter, r *http.Request) {
		skillList(w, r, d)
	})
	handleRoute(reg, "skill.SkillController.setCategory:PUT:/api/skills/{id}/category", http.MethodPut, "/api/skills/{id}/category", func(w http.ResponseWriter, r *http.Request) {
		skillSetCategory(w, r, d)
	})
	handleRoute(reg, "skill.SkillController.batchSetCategory:POST:/api/skills/category/batch", http.MethodPost, "/api/skills/category/batch", func(w http.ResponseWriter, r *http.Request) {
		skillBatchSetCategory(w, r, d)
	})
	handleRoute(reg, "skill.SkillController.update:PUT:/api/skills/{id}", http.MethodPut, "/api/skills/{id}", func(w http.ResponseWriter, r *http.Request) {
		skillUpdate(w, r, d)
	})
	handleRoute(reg, "skill.SkillController.updatePackage:PUT:/api/skills/{id}/package", http.MethodPut, "/api/skills/{id}/package", func(w http.ResponseWriter, r *http.Request) {
		skillUpdatePackage(w, r, d)
	})
	handleRoute(reg, "skill.SkillController.delete:DELETE:/api/skills/{id}", http.MethodDelete, "/api/skills/{id}", func(w http.ResponseWriter, r *http.Request) {
		skillDelete(w, r, d)
	})
}

func normalizeSkillType(raw string) (string, *result.BizError) {
	t := strings.ToUpper(strings.TrimSpace(raw))
	switch t {
	case "SKILL", "SKILLS":
		return "SKILLS", nil
	case "MCP":
		return "MCP", nil
	case "PLUGIN":
		return "PLUGIN", nil
	case "HOOK":
		return "HOOK", nil
	case "":
		return "", result.FromErrorDef(result.ErrSkillTypeRequired, http.StatusOK)
	default:
		return "", result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}
}

func releaseSoftDeletedSkillName(ctx context.Context, d *app.Deps, wsID int64, skillType, name string) {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id FROM skill WHERE tenant_id = ? AND type = ? AND name = ? AND is_deleted = 1`,
		wsID, skillType, name,
	)
	if err != nil {
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		renamed := fmt.Sprintf("%s__deleted__%d", name, id)
		if len(renamed) > 128 {
			suffix := fmt.Sprintf("__del_%d", id)
			renamed = name[:128-len(suffix)] + suffix
		}
		_, _ = d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE skill SET name = ? WHERE id = ? AND tenant_id = ? AND is_deleted = 1`,
			renamed, id, wsID,
		)
	}
}

// encryptInstallSpecSecrets encrypts MCP secret entries in `headers` or `env` into `{"kind":"secretRef","ref":"enc:v1:..."}`.
func encryptInstallSpecSecrets(d *app.Deps, rawSpec string, prevStoredSpec string) (string, *result.BizError) {
	trimmed := strings.TrimSpace(rawSpec)
	if trimmed == "" {
		return "", nil
	}
	var spec map[string]any
	if err := json.Unmarshal([]byte(trimmed), &spec); err != nil {
		return "", result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}
	var prevMap map[string]any
	if strings.TrimSpace(prevStoredSpec) != "" {
		_ = json.Unmarshal([]byte(prevStoredSpec), &prevMap)
	}
	sameEndpointHost := false
	if prevMap != nil {
		curURLStr, _ := spec["url"].(string)
		prevURLStr, _ := prevMap["url"].(string)
		if strings.TrimSpace(curURLStr) == "" && strings.TrimSpace(prevURLStr) == "" {
			sameEndpointHost = true
		} else if cu, err1 := url.Parse(strings.TrimSpace(curURLStr)); err1 == nil {
			if pu, err2 := url.Parse(strings.TrimSpace(prevURLStr)); err2 == nil {
				sameEndpointHost = strings.EqualFold(cu.Scheme, pu.Scheme) && strings.EqualFold(cu.Host, pu.Host)
			}
		}
	}

	for _, field := range []string{"headers", "env"} {
		sub, ok := spec[field].(map[string]any)
		if !ok {
			continue
		}
		var prevSub map[string]any
		if prevMap != nil {
			prevSub, _ = prevMap[field].(map[string]any)
		}
		for k, v := range sub {
			m, isObj := v.(map[string]any)
			if !isObj {
				continue
			}
			kind, _ := m["kind"].(string)
			if kind != "secret" && kind != "secretRef" {
				continue
			}
			if valStr, hasVal := m["value"].(string); hasVal && valStr != "" {
				enc, err := d.Crypto.Encrypt(valStr)
				if err != nil {
					return "", result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
				}
				sub[k] = map[string]any{
					"kind": "secretRef",
					"ref":  enc,
				}
			} else if refStr, hasRef := m["ref"].(string); hasRef && strings.HasPrefix(refStr, "enc:v1:") {
				// Only permit keeping a ciphertext ref that already belonged to this exact skill key on the same host,
				// preventing cross-tenant decryption oracle attacks and URL-swap secret exfiltration.
				allowedExisting := false
				if sameEndpointHost && prevSub != nil {
					if prevEntry, ok := prevSub[k].(map[string]any); ok {
						if prevRef, ok := prevEntry["ref"].(string); ok && prevRef == refStr {
							allowedExisting = true
						}
					}
				}
				if !allowedExisting {
					return "", result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
				}
				sub[k] = map[string]any{
					"kind": "secretRef",
					"ref":  refStr,
				}
			} else if prevSub != nil && sameEndpointHost {
				if prevEntry, ok := prevSub[k].(map[string]any); ok {
					if prevRef, ok := prevEntry["ref"].(string); ok && prevRef != "" {
						sub[k] = map[string]any{
							"kind": "secretRef",
							"ref":  prevRef,
						}
						continue
					}
				}
				return "", result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
			} else {
				return "", result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
			}
		}
	}
	b, err := json.Marshal(spec)
	if err != nil {
		return "", result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}
	return string(b), nil
}

// maskInstallSpecSecrets replaces `{"kind":"secretRef","ref":"..."}` with `{"kind":"secretRef","secret":true}` before returning to clients.
func maskInstallSpecSecrets(raw sql.NullString) *string {
	if !raw.Valid || strings.TrimSpace(raw.String) == "" {
		return nil
	}
	var spec map[string]any
	if err := json.Unmarshal([]byte(raw.String), &spec); err != nil {
		v := raw.String
		return &v
	}
	changed := false
	for _, field := range []string{"headers", "env"} {
		sub, ok := spec[field].(map[string]any)
		if !ok {
			continue
		}
		for k, v := range sub {
			if m, isObj := v.(map[string]any); isObj {
				if kind, _ := m["kind"].(string); kind == "secretRef" {
					sub[k] = map[string]any{
						"kind":   "secretRef",
						"secret": true,
					}
					changed = true
				}
			}
		}
	}
	if !changed {
		v := raw.String
		return &v
	}
	b, err := json.Marshal(spec)
	if err != nil {
		v := raw.String
		return &v
	}
	s := string(b)
	return &s
}

func loadSkillVO(ctx context.Context, d *app.Deps, wsID, id int64, catMap map[int64]skillCatInfo) (*SkillVO, *result.BizError) {
	var vo SkillVO
	var spec, desc, ossRef, pkgName, pkgMd5 sql.NullString
	var pkgSize, modID sql.NullInt64
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, type, name, install_spec, description, source_type, package_oss_ref, package_file_name,
		        package_size, package_md5, version, gmt_create, gmt_modified, modifier_id
		 FROM skill
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		id, wsID,
	).Scan(
		&vo.ID, &vo.Type, &vo.Name, &spec, &desc, &vo.SourceType, &ossRef, &pkgName,
		&pkgSize, &pkgMd5, &vo.Version, &vo.GmtCreate, &vo.GmtModified, &modID,
	)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSkillNotFound, http.StatusOK)
	}
	vo.InstallSpec = maskInstallSpecSecrets(spec)
	vo.Description = nullStrPtr(desc)
	vo.PackageOssRef = nullStrPtr(ossRef)
	vo.PackageFileName = nullStrPtr(pkgName)
	vo.PackageSize = nullInt64Ptr(pkgSize)
	vo.PackageMd5 = nullStrPtr(pkgMd5)
	vo.ModifierID = nullInt64Ptr(modID)
	if modID.Valid {
		nm := userDisplayName(ctx, d, modID.Int64)
		if nm != "" {
			vo.ModifierName = &nm
		}
	}
	if catMap == nil {
		catMap = loadSkillCategoryMap(ctx, d, wsID)
	}
	if ci, ok := catMap[vo.ID]; ok {
		cid := ci.CategoryID
		cp := ci.CategoryPath
		vo.CategoryID = &cid
		vo.CategoryPath = &cp
	}
	return &vo, nil
}

func skillCreateBrowser(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "skill.createBrowser", "SKILL")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Name        string  `json:"name"`
		URL         string  `json:"url"`
		Token       string  `json:"token"`
		Description *string `json:"description"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "browser-use"
	}
	endpoint := strings.TrimSpace(req.URL)
	if endpoint == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}

	headers := map[string]any{}
	if tok := strings.TrimSpace(req.Token); tok != "" {
		enc, err := d.Crypto.Encrypt("Bearer " + tok)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
			return
		}
		headers["Authorization"] = map[string]any{
			"kind": "secretRef",
			"ref":  enc,
		}
	}
	specObj := map[string]any{
		"transport": "http",
		"url":       endpoint,
		"headers":   headers,
	}
	specBytes, _ := json.Marshal(specObj)

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	var dup int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM skill WHERE tenant_id = ? AND type = 'MCP' AND name = ? AND is_deleted = 0`,
		wsID, name,
	).Scan(&dup)
	if dup > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSkillDuplicateName, http.StatusOK))
		return
	}
	releaseSoftDeletedSkillName(ctx, d, wsID, "MCP", name)

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO skill (tenant_id, type, name, install_spec, description, source_type, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, 'MCP', ?, ?, ?, 'INSTALL_SPEC', ?, ?, 0, 0)`,
		wsID, name, string(specBytes), trimPtr(req.Description), p.UserID, p.UserID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSkillDuplicateName, http.StatusOK))
		return
	}
	skillID, _ := res.LastInsertId()
	if catID, cErr := ensureRootCategoryByName(ctx, d, wsID, p.UserID, "browser-use"); cErr == nil && catID > 0 {
		_ = assignSkillToCategory(ctx, d, wsID, p.UserID, skillID, &catID)
	}
	vo, _ := loadSkillVO(ctx, d, wsID, skillID, nil)
	result.WriteOK(w, vo)
}

func skillCreate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "skill.create", "SKILL")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var req struct {
		Type        string  `json:"type"`
		Name        string  `json:"name"`
		InstallSpec string  `json:"installSpec"`
		Description *string `json:"description"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}
	sType, tErr := normalizeSkillType(req.Type)
	if tErr != nil {
		result.WriteError(w, r, tErr)
		return
	}
	if sType == "PLUGIN" || sType == "HOOK" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSkillNameRequired, http.StatusOK))
		return
	}

	var specPtr *string
	if strings.TrimSpace(req.InstallSpec) != "" {
		encSpec, sErr := encryptInstallSpecSecrets(d, req.InstallSpec, "")
		if sErr != nil {
			result.WriteError(w, r, sErr)
			return
		}
		specPtr = &encSpec
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	var dup int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM skill WHERE tenant_id = ? AND type = ? AND name = ? AND is_deleted = 0`,
		wsID, sType, name,
	).Scan(&dup)
	if dup > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSkillDuplicateName, http.StatusOK))
		return
	}
	releaseSoftDeletedSkillName(ctx, d, wsID, sType, name)

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO skill (tenant_id, type, name, install_spec, description, source_type, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, ?, ?, ?, ?, 'INSTALL_SPEC', ?, ?, 0, 0)`,
		wsID, sType, name, specPtr, trimPtr(req.Description), p.UserID, p.UserID,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSkillDuplicateName, http.StatusOK))
		return
	}
	newID, _ := res.LastInsertId()
	recordAudit(ctx, d, wsID, p.UserID, "SKILL", "CREATE", "SKILL", newID, map[string]any{"name": name, "type": sType})
	vo, _ := loadSkillVO(ctx, d, wsID, newID, nil)
	result.WriteOK(w, vo)
}

// --- Archive inspection & extraction ---

type archiveEntry struct {
	Path string
	Dir  bool
	Data []byte
}

type parsedArchive struct {
	Format          string
	Entries         []archiveEntry
	InferredName    string
	InferredDesc    *string
	HookManifestMap map[string]any
}

func detectPackageFormat(fileName string, raw []byte) (string, *result.BizError) {
	lower := strings.ToLower(strings.TrimSpace(fileName))
	if strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") {
		return packageFormatTarGz, nil
	}
	if strings.HasSuffix(lower, ".zip") {
		return packageFormatZip, nil
	}
	if len(raw) >= 4 && raw[0] == 'P' && raw[1] == 'K' {
		return packageFormatZip, nil
	}
	if len(raw) >= 2 && raw[0] == 0x1f && raw[1] == 0x8b {
		return packageFormatTarGz, nil
	}
	return "", result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
}

func sanitizeArchiveRelPath(p string) (string, bool) {
	norm := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	norm = strings.TrimPrefix(norm, "./")
	if norm == "" || strings.HasPrefix(norm, "/") || strings.Contains(norm, "\x00") {
		return "", false
	}
	parts := strings.Split(norm, "/")
	cleanParts := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			return "", false
		}
		cleanParts = append(cleanParts, seg)
	}
	if len(cleanParts) == 0 {
		return "", false
	}
	return strings.Join(cleanParts, "/"), true
}

func extractRawArchiveEntries(format string, raw []byte) ([]archiveEntry, *result.BizError) {
	if len(raw) == 0 {
		return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}
	var entries []archiveEntry
	var totalBytes int64

	if format == packageFormatZip {
		zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
		if len(zr.File) > maxPackageEntries {
			return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
		for _, f := range zr.File {
			if f.Mode()&0o120000 == 0o120000 { // reject symlinks
				return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
			}
			isDir := f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/")
			cleanPath, ok := sanitizeArchiveRelPath(f.Name)
			if !ok {
				if isDir && (f.Name == "./" || f.Name == "/") {
					continue
				}
				return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
			}
			if strings.HasPrefix(cleanPath, "__MACOSX/") || cleanPath == "__MACOSX" || path.Base(cleanPath) == ".DS_Store" {
				continue
			}
			if isDir {
				entries = append(entries, archiveEntry{Path: cleanPath, Dir: true})
				continue
			}
			rc, err := f.Open()
			if err != nil {
				return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
			}
			rem := maxPackageInflatedByte - totalBytes + 1
			data, rErr := io.ReadAll(io.LimitReader(rc, rem))
			_ = rc.Close()
			if rErr != nil {
				return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
			}
			totalBytes += int64(len(data))
			if totalBytes > maxPackageInflatedByte {
				return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
			}
			entries = append(entries, archiveEntry{Path: cleanPath, Dir: false, Data: data})
		}
	} else {
		gz, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
		defer gz.Close()
		tr := tar.NewReader(gz)
		count := 0
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
			}
			count++
			if count > maxPackageEntries {
				return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
			}
			if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink {
				return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
			}
			isDir := hdr.Typeflag == tar.TypeDir || strings.HasSuffix(hdr.Name, "/")
			cleanPath, ok := sanitizeArchiveRelPath(hdr.Name)
			if !ok {
				if isDir && (hdr.Name == "./" || hdr.Name == "/") {
					continue
				}
				return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
			}
			if strings.HasPrefix(cleanPath, "__MACOSX/") || cleanPath == "__MACOSX" || path.Base(cleanPath) == ".DS_Store" {
				continue
			}
			if isDir {
				entries = append(entries, archiveEntry{Path: cleanPath, Dir: true})
				continue
			}
			rem := maxPackageInflatedByte - totalBytes + 1
			data, rErr := io.ReadAll(io.LimitReader(tr, rem))
			if rErr != nil {
				return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
			}
			totalBytes += int64(len(data))
			if totalBytes > maxPackageInflatedByte {
				return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
			}
			entries = append(entries, archiveEntry{Path: cleanPath, Dir: false, Data: data})
		}
	}

	if len(entries) == 0 {
		return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}
	return entries, nil
}

// stripSingleTopWrapper strips a common single top-level wrapper directory when root manifest (`SKILL.md` or `hook.yaml`) is inside that folder.
func stripSingleTopWrapper(entries []archiveEntry, manifestFile string) []archiveEntry {
	for _, e := range entries {
		if !e.Dir && e.Path == manifestFile {
			return entries
		}
	}
	topSeg := ""
	for _, e := range entries {
		parts := strings.Split(e.Path, "/")
		if len(parts) == 1 && !e.Dir {
			return entries
		}
		if topSeg == "" {
			topSeg = parts[0]
		} else if parts[0] != topSeg {
			return entries
		}
	}
	if topSeg == "" {
		return entries
	}
	prefix := topSeg + "/"
	var stripped []archiveEntry
	hasManifest := false
	for _, e := range entries {
		if e.Path == topSeg && e.Dir {
			continue
		}
		if strings.HasPrefix(e.Path, prefix) {
			np := strings.TrimPrefix(e.Path, prefix)
			if np != "" {
				if !e.Dir && np == manifestFile {
					hasManifest = true
				}
				stripped = append(stripped, archiveEntry{Path: np, Dir: e.Dir, Data: e.Data})
			}
		}
	}
	if hasManifest && len(stripped) > 0 {
		return stripped
	}
	return entries
}

func parseSkillFrontmatter(md string) (string, *string) {
	trimmed := strings.TrimLeft(strings.ReplaceAll(md, "\r\n", "\n"), "\ufeff \t\n")
	if !strings.HasPrefix(trimmed, "---\n") {
		return "", nil
	}
	rest := trimmed[4:]
	endIdx := strings.Index(rest, "\n---")
	if endIdx < 0 {
		return "", nil
	}
	fmBlock := rest[:endIdx]
	var fm map[string]any
	if err := yaml.Unmarshal([]byte(fmBlock), &fm); err != nil {
		return "", nil
	}
	name, _ := fm["name"].(string)
	descStr, _ := fm["description"].(string)
	return strings.TrimSpace(name), strPtrOrNil(descStr)
}

func validateAndParseArchive(fileName string, raw []byte, skillType string) (*parsedArchive, *result.BizError) {
	format, fErr := detectPackageFormat(fileName, raw)
	if fErr != nil {
		return nil, fErr
	}
	entries, eErr := extractRawArchiveEntries(format, raw)
	if eErr != nil {
		return nil, eErr
	}

	out := &parsedArchive{
		Format:  format,
		Entries: entries,
	}

	switch skillType {
	case "HOOK":
		entries = stripSingleTopWrapper(entries, "hook.yaml")
		out.Entries = entries
		var hookBytes []byte
		for _, e := range entries {
			if !e.Dir && e.Path == "hook.yaml" {
				hookBytes = e.Data
				break
			}
		}
		if len(hookBytes) == 0 {
			return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "skill.hook_manifest_missing", nil, "Hook 包缺少根目录 hook.yaml", http.StatusBadRequest, nil)
		}
		var hm map[string]any
		if err := yaml.Unmarshal(hookBytes, &hm); err != nil || hm == nil {
			return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "skill.hook_manifest_invalid", nil, "hook.yaml 格式不合法", http.StatusBadRequest, nil)
		}
		schemaVer, _ := hm["schemaVersion"].(string)
		trimmedSchema := strings.TrimSpace(schemaVer)
		if trimmedSchema != "squadforge.hook.v1" && trimmedSchema != "autowonder.hook.v1" {
			return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "skill.hook_schema_invalid", nil, "hook.yaml schemaVersion 必须为 squadforge.hook.v1（兼容 autowonder.hook.v1）", http.StatusBadRequest, nil)
		}
		hName, _ := hm["name"].(string)
		hName = strings.TrimSpace(hName)
		if hName == "" || len(hName) > 128 || !hookNameRe.MatchString(hName) {
			return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "skill.hook_name_invalid", nil, "hook.yaml name 不合法", http.StatusBadRequest, nil)
		}
		hVer := strings.TrimSpace(fmt.Sprint(hm["version"]))
		if hm["version"] == nil || hVer == "" {
			return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "skill.hook_version_required", nil, "hook.yaml version 不能为空", http.StatusBadRequest, nil)
		}
		hTrigger, _ := hm["trigger"].(string)
		hTrigger = strings.TrimSpace(hTrigger)
		if !allowedHookTriggers[hTrigger] {
			return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "skill.hook_trigger_invalid", nil, "hook.yaml trigger 不合法", http.StatusBadRequest, nil)
		}
		cmdVal := hm["command"]
		cmdOk := false
		switch cv := cmdVal.(type) {
		case string:
			cmdOk = strings.TrimSpace(cv) != ""
		case []any:
			cmdOk = len(cv) > 0 && strings.TrimSpace(fmt.Sprint(cv[0])) != ""
		}
		if !cmdOk {
			return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "skill.hook_command_required", nil, "hook.yaml command 不能为空", http.StatusBadRequest, nil)
		}
		descStr, _ := hm["description"].(string)
		out.InferredName = hName
		out.InferredDesc = strPtrOrNil(descStr)
		out.HookManifestMap = hm

	case "PLUGIN":
		base := path.Base(fileName)
		base = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(base, ".tar.gz"), ".tgz"), ".zip")
		out.InferredName = strings.TrimSpace(base)

	default: // SKILLS
		entries = stripSingleTopWrapper(entries, "SKILL.md")
		out.Entries = entries
		var skillMd []byte
		for _, e := range entries {
			if !e.Dir && e.Path == "SKILL.md" {
				skillMd = e.Data
				break
			}
		}
		if len(skillMd) > 0 {
			nm, ds := parseSkillFrontmatter(string(skillMd))
			out.InferredName = nm
			out.InferredDesc = ds
		}
		if out.InferredName == "" {
			base := path.Base(fileName)
			base = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(base, ".tar.gz"), ".tgz"), ".zip")
			out.InferredName = strings.TrimSpace(base)
		}
	}
	return out, nil
}

func readUploadedPackage(r *http.Request) (fileName string, raw []byte, bizErr *result.BizError) {
	if err := r.ParseMultipartForm(maxPackageUploadByte); err != nil {
		return "", nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		return "", nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxPackageUploadByte+1))
	if err != nil || len(data) == 0 || len(data) > maxPackageUploadByte {
		return "", nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}
	return hdr.Filename, data, nil
}

func skillInspectPackage(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	_, bizErr := requireWS(r, d, "READ_ONLY", "skill.inspectPackage", "SKILL")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	fileName, raw, fErr := readUploadedPackage(r)
	if fErr != nil {
		result.WriteError(w, r, fErr)
		return
	}
	rawType := strings.TrimSpace(r.FormValue("type"))
	sType := "SKILLS"
	if rawType != "" {
		var tErr *result.BizError
		sType, tErr = normalizeSkillType(rawType)
		if tErr != nil {
			result.WriteError(w, r, tErr)
			return
		}
	}
	// Auto-detect HOOK package if root hook.yaml exists and type wasn't explicitly set.
	if rawType == "" {
		if hookParsed, hErr := validateAndParseArchive(fileName, raw, "HOOK"); hErr == nil {
			result.WriteOK(w, SkillPackageInspectVO{
				Name:        hookParsed.InferredName,
				Description: hookParsed.InferredDesc,
				FileName:    fileName,
				PackageSize: int64(len(raw)),
			})
			return
		}
	}
	parsed, pErr := validateAndParseArchive(fileName, raw, sType)
	if pErr != nil {
		result.WriteError(w, r, pErr)
		return
	}
	result.WriteOK(w, SkillPackageInspectVO{
		Name:        parsed.InferredName,
		Description: parsed.InferredDesc,
		FileName:    fileName,
		PackageSize: int64(len(raw)),
	})
}

func buildPackageInstallSpec(sType string, parsed *parsedArchive, providers []string) *string {
	spec := map[string]any{
		"format": parsed.Format,
	}
	if len(providers) > 0 {
		spec["providers"] = providers
	}
	if sType == "HOOK" && parsed.HookManifestMap != nil {
		spec["hook"] = parsed.HookManifestMap
	}
	b, err := json.Marshal(spec)
	if err != nil {
		return nil
	}
	s := string(b)
	return &s
}

func parseFormProviders(r *http.Request) []string {
	if r.MultipartForm == nil {
		return nil
	}
	rawVals := r.MultipartForm.Value["providers"]
	var out []string
	for _, rv := range rawVals {
		for _, part := range strings.Split(rv, ",") {
			t := strings.TrimSpace(part)
			if t != "" {
				out = append(out, t)
			}
		}
	}
	return out
}

func skillCreateFromPackage(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "skill.createFromPackage", "SKILL")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	fileName, raw, fErr := readUploadedPackage(r)
	if fErr != nil {
		result.WriteError(w, r, fErr)
		return
	}
	rawType := strings.TrimSpace(r.FormValue("type"))
	sType := "SKILLS"
	if rawType != "" {
		var tErr *result.BizError
		sType, tErr = normalizeSkillType(rawType)
		if tErr != nil {
			result.WriteError(w, r, tErr)
			return
		}
		if sType == "MCP" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
	}

	parsed, pErr := validateAndParseArchive(fileName, raw, sType)
	if pErr != nil {
		result.WriteError(w, r, pErr)
		return
	}

	name := strings.TrimSpace(r.FormValue("name"))
	if sType == "HOOK" {
		if name != "" && name != parsed.InferredName {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		name = parsed.InferredName
	} else if name == "" {
		name = parsed.InferredName
	}
	if name == "" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSkillNameRequired, http.StatusOK))
		return
	}

	desc := strPtrOrNil(r.FormValue("description"))
	if desc == nil {
		desc = parsed.InferredDesc
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	var dup int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM skill WHERE tenant_id = ? AND type = ? AND name = ? AND is_deleted = 0`,
		wsID, sType, name,
	).Scan(&dup)
	if dup > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSkillDuplicateName, http.StatusOK))
		return
	}
	releaseSoftDeletedSkillName(ctx, d, wsID, sType, name)

	ext := ".zip"
	if parsed.Format == packageFormatTarGz {
		ext = ".tar.gz"
	}
	md5Sum := md5.Sum(raw)
	md5Hex := hex.EncodeToString(md5Sum[:])
	objKey := fmt.Sprintf("skills/%d/%s/%d_%s%s", wsID, strings.ToLower(sType), time.Now().UnixNano(), md5Hex[:12], ext)
	stored, stErr := d.Storage.Put(d.Config.SkillBucket, objKey, raw)
	if stErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStorageError, http.StatusInternalServerError))
		return
	}

	specPtr := buildPackageInstallSpec(sType, parsed, parseFormProviders(r))
	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO skill (tenant_id, type, name, install_spec, description, source_type, package_oss_ref, package_file_name, package_size, package_md5, creator_id, modifier_id, is_deleted, version)
		 VALUES (?, ?, ?, ?, ?, 'OSS_ZIP', ?, ?, ?, ?, ?, ?, 0, 0)`,
		wsID, sType, name, specPtr, desc, stored.OssRef, fileName, stored.Size, stored.MD5, p.UserID, p.UserID,
	)
	if err != nil {
		_ = d.Storage.Delete(stored.OssRef)
		result.WriteError(w, r, result.FromErrorDef(result.ErrSkillDuplicateName, http.StatusOK))
		return
	}
	newID, _ := res.LastInsertId()
	recordAudit(ctx, d, wsID, p.UserID, "SKILL", "CREATE_PACKAGE", "SKILL", newID, map[string]any{"name": name, "type": sType, "fileName": fileName})
	vo, _ := loadSkillVO(ctx, d, wsID, newID, nil)
	result.WriteOK(w, vo)
}

func skillGet(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "skill.get", "SKILL")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	vo, loadErr := loadSkillVO(r.Context(), d, p.CurrentWorkspaceID, id, nil)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	result.WriteOK(w, vo)
}

func loadSkillPackageParsed(ctx context.Context, d *app.Deps, wsID, id int64) (*SkillVO, []byte, *parsedArchive, *result.BizError) {
	vo, loadErr := loadSkillVO(ctx, d, wsID, id, nil)
	if loadErr != nil {
		return nil, nil, nil, loadErr
	}
	if vo.PackageOssRef == nil || strings.TrimSpace(*vo.PackageOssRef) == "" {
		return nil, nil, nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}
	raw, err := d.Storage.Get(*vo.PackageOssRef)
	if err != nil {
		return nil, nil, nil, result.FromErrorDef(result.ErrStorageError, http.StatusBadRequest)
	}
	fname := "package.zip"
	if vo.PackageFileName != nil && *vo.PackageFileName != "" {
		fname = *vo.PackageFileName
	}
	parsed, pErr := validateAndParseArchive(fname, raw, vo.Type)
	if pErr != nil {
		return nil, nil, nil, pErr
	}
	return vo, raw, parsed, nil
}

func skillPackageFiles(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "skill.packageFiles", "SKILL")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	_, _, parsed, pErr := loadSkillPackageParsed(r.Context(), d, p.CurrentWorkspaceID, id)
	if pErr != nil {
		result.WriteError(w, r, pErr)
		return
	}

	seenDirs := make(map[string]bool)
	files := make([]SkillPackageFileVO, 0, len(parsed.Entries))
	for _, e := range parsed.Entries {
		parts := strings.Split(e.Path, "/")
		for i := 1; i < len(parts); i++ {
			dirPath := strings.Join(parts[:i], "/")
			if !seenDirs[dirPath] {
				seenDirs[dirPath] = true
				files = append(files, SkillPackageFileVO{
					Path: dirPath,
					Name: parts[i-1],
					Dir:  true,
					Kind: "directory",
				})
			}
		}
		if e.Dir {
			if !seenDirs[e.Path] {
				seenDirs[e.Path] = true
				files = append(files, SkillPackageFileVO{
					Path: e.Path,
					Name: path.Base(e.Path),
					Dir:  true,
					Kind: "directory",
				})
			}
			continue
		}
		sz := int64(len(e.Data))
		kind := "text"
		if bytes.IndexByte(e.Data, 0) >= 0 || !utf8.Valid(e.Data) {
			kind = "binary"
		}
		files = append(files, SkillPackageFileVO{
			Path: e.Path,
			Name: path.Base(e.Path),
			Dir:  false,
			Size: &sz,
			Kind: kind,
		})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	result.WriteOK(w, SkillPackageFilesVO{
		Files:  files,
		Format: parsed.Format,
	})
}

func skillPackageFile(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "skill.packageFile", "SKILL")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	reqPath, ok := sanitizeArchiveRelPath(r.URL.Query().Get("path"))
	if !ok {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}
	_, _, parsed, pErr := loadSkillPackageParsed(r.Context(), d, p.CurrentWorkspaceID, id)
	if pErr != nil {
		result.WriteError(w, r, pErr)
		return
	}
	for _, e := range parsed.Entries {
		if !e.Dir && e.Path == reqPath {
			isBin := bytes.IndexByte(e.Data, 0) >= 0 || !utf8.Valid(e.Data)
			content := ""
			if !isBin {
				content = string(e.Data)
			}
			result.WriteOK(w, SkillPackageFileContentVO{
				Path:     e.Path,
				FileName: path.Base(e.Path),
				Content:  content,
				Binary:   isBin,
			})
			return
		}
	}
	result.WriteError(w, r, result.FromErrorDef(result.ErrNotFound, http.StatusOK))
}

func skillDownloadPackage(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "skill.downloadPackage", "SKILL")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		bizErr.HTTPStatus = http.StatusBadRequest
		result.WriteError(w, r, bizErr)
		return
	}
	vo, raw, parsed, pErr := loadSkillPackageParsed(r.Context(), d, p.CurrentWorkspaceID, id)
	if pErr != nil {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if pErr.Code == result.ErrSkillNotFound.Code {
			pErr.HTTPStatus = http.StatusNotFound
		} else {
			pErr.HTTPStatus = http.StatusBadRequest
		}
		result.WriteError(w, r, pErr)
		return
	}

	dlName := vo.Name + ".zip"
	if vo.PackageFileName != nil && strings.TrimSpace(*vo.PackageFileName) != "" {
		dlName = strings.TrimSpace(*vo.PackageFileName)
	} else if parsed.Format == packageFormatTarGz {
		dlName = vo.Name + ".tar.gz"
	}
	contentType := "application/zip"
	if parsed.Format == packageFormatTarGz {
		contentType = "application/gzip"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, strings.ReplaceAll(dlName, `"`, "")))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func skillTestConnection(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "skill.testConnection", "SKILL")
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
	var sType string
	var rawSpec sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT type, install_spec FROM skill WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		id, wsID,
	).Scan(&sType, &rawSpec)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSkillNotFound, http.StatusOK))
		return
	}

	start := time.Now()
	if sType != "MCP" || !rawSpec.Valid || strings.TrimSpace(rawSpec.String) == "" {
		result.WriteOK(w, SkillConnectionTestVO{
			Success:    true,
			Message:    "package ready",
			DurationMs: time.Since(start).Milliseconds(),
			Tools:      []map[string]any{},
		})
		return
	}

	var spec map[string]any
	if json.Unmarshal([]byte(rawSpec.String), &spec) != nil {
		result.WriteOK(w, SkillConnectionTestVO{
			Success:    false,
			Message:    "invalid installSpec JSON",
			DurationMs: time.Since(start).Milliseconds(),
			Tools:      []map[string]any{},
		})
		return
	}
	mcpURL, _ := spec["url"].(string)
	if strings.TrimSpace(mcpURL) == "" {
		result.WriteOK(w, SkillConnectionTestVO{
			Success:    true,
			Message:    "stdio installSpec validated",
			DurationMs: time.Since(start).Milliseconds(),
			Tools:      []map[string]any{},
		})
		return
	}

	parsedMcpURL, parseURLErr := url.Parse(strings.TrimSpace(mcpURL))
	if parseURLErr != nil || (parsedMcpURL.Scheme != "http" && parsedMcpURL.Scheme != "https") || parsedMcpURL.Host == "" {
		result.WriteOK(w, SkillConnectionTestVO{
			Success:    false,
			Message:    "invalid MCP URL: only http/https endpoints are permitted",
			DurationMs: time.Since(start).Milliseconds(),
			Tools:      []map[string]any{},
		})
		return
	}

	allowLocalMcp := strings.EqualFold(strings.TrimSpace(os.Getenv("SQUADFORGE_ALLOW_LOCAL_MCP_TEST")), "true")
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	safeTransport := &http.Transport{
		DialContext: func(dCtx context.Context, network, addr string) (net.Conn, error) {
			host, port, sErr := net.SplitHostPort(addr)
			if sErr != nil {
				return nil, sErr
			}
			ips, lErr := net.DefaultResolver.LookupIPAddr(dCtx, host)
			if lErr != nil || len(ips) == 0 {
				return nil, fmt.Errorf("resolve host failed: %v", lErr)
			}
			for _, ipAddr := range ips {
				ip := ipAddr.IP
				if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
					return nil, fmt.Errorf("outbound connection to link-local/metadata address %s is blocked", ip.String())
				}
				if !allowLocalMcp && (ip.IsLoopback() || ip.IsPrivate()) {
					return nil, fmt.Errorf("outbound connection to internal/private address %s is blocked", ip.String())
				}
			}
			return dialer.DialContext(dCtx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}
	client := &http.Client{
		Timeout:   4 * time.Second,
		Transport: safeTransport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	rpcBody := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, mcpURL, strings.NewReader(rpcBody))
	if reqErr != nil {
		result.WriteOK(w, SkillConnectionTestVO{
			Success:    false,
			Message:    reqErr.Error(),
			DurationMs: time.Since(start).Milliseconds(),
			Tools:      []map[string]any{},
		})
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if hdrs, ok := spec["headers"].(map[string]any); ok {
		for k, v := range hdrs {
			switch tv := v.(type) {
			case string:
				req.Header.Set(k, tv)
			case map[string]any:
				if ref, _ := tv["ref"].(string); ref != "" {
					if plain, decErr := d.Crypto.Decrypt(ref); decErr == nil {
						req.Header.Set(k, plain)
					}
				}
			}
		}
	}
	resp, doErr := client.Do(req)
	dur := time.Since(start).Milliseconds()
	if doErr != nil {
		result.WriteOK(w, SkillConnectionTestVO{
			Success:    false,
			Message:    doErr.Error(),
			DurationMs: dur,
			Tools:      []map[string]any{},
		})
		return
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	tools := []map[string]any{}
	var rpcResp struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	if json.Unmarshal(respBytes, &rpcResp) == nil && rpcResp.Result.Tools != nil {
		tools = rpcResp.Result.Tools
	}
	result.WriteOK(w, SkillConnectionTestVO{
		Success:    resp.StatusCode >= 200 && resp.StatusCode < 400,
		Message:    fmt.Sprintf("HTTP %d", resp.StatusCode),
		DurationMs: dur,
		Tools:      tools,
	})
}

func skillList(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_ONLY", "skill.list", "SKILL")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	pageNum, pageSize, offset := httpx.PageParams(r)

	where := `WHERE s.tenant_id = ? AND s.is_deleted = 0`
	args := []any{wsID}

	if rawType := strings.TrimSpace(r.URL.Query().Get("type")); rawType != "" {
		normType, tErr := normalizeSkillType(rawType)
		if tErr != nil {
			result.WriteError(w, r, tErr)
			return
		}
		if normType == "SKILLS" {
			where += ` AND s.type IN ('SKILLS', 'SKILL')`
		} else {
			where += ` AND s.type = ?`
			args = append(args, normType)
		}
	}
	if kw := strings.TrimSpace(r.URL.Query().Get("keyword")); kw != "" {
		like := "%" + kw + "%"
		where += ` AND (s.name LIKE ? OR s.description LIKE ?)`
		args = append(args, like, like)
	}

	uncategorized := strings.EqualFold(r.URL.Query().Get("uncategorized"), "true")
	catIDPtr := httpx.QueryInt64Ptr(r, "categoryId")
	if uncategorized {
		where += ` AND NOT EXISTS (SELECT 1 FROM asset_category_ref acr WHERE acr.tenant_id = s.tenant_id AND acr.asset_type = 'SKILL' AND acr.asset_id = s.id AND acr.is_deleted = 0)`
	} else if catIDPtr != nil && *catIDPtr > 0 {
		incDesc := !strings.EqualFold(r.URL.Query().Get("includeDescendants"), "false")
		catIDs, cErr := resolveCategoryFilterIDs(ctx, d, wsID, *catIDPtr, incDesc)
		if cErr != nil {
			result.WriteError(w, r, cErr)
			return
		}
		placeholders := make([]string, len(catIDs))
		for i, cid := range catIDs {
			placeholders[i] = "?"
			args = append(args, cid)
		}
		where += ` AND EXISTS (SELECT 1 FROM asset_category_ref acr WHERE acr.tenant_id = s.tenant_id AND acr.asset_type = 'SKILL' AND acr.asset_id = s.id AND acr.is_deleted = 0 AND acr.category_id IN (` + strings.Join(placeholders, ",") + `))`
	}

	var total int64
	_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT COUNT(1) FROM skill s `+where, args...).Scan(&total)

	qArgs := append(append([]any{}, args...), pageSize, offset)
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT s.id FROM skill s `+where+` ORDER BY s.id DESC LIMIT ? OFFSET ?`,
		qArgs...,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError))
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()

	catMap := loadSkillCategoryMap(ctx, d, wsID)
	items := make([]SkillVO, 0, len(ids))
	for _, id := range ids {
		if vo, lErr := loadSkillVO(ctx, d, wsID, id, catMap); lErr == nil && vo != nil {
			items = append(items, *vo)
		}
	}
	result.WriteOK(w, result.NewPage(items, total, pageNum, pageSize))
}

func extractExplicitCategoryID(rawMap map[string]json.RawMessage) (*int64, *result.BizError) {
	rawCat, hasCat := rawMap["categoryId"]
	if !hasCat {
		return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "skill.category_id_required", nil, "缺少 categoryId 参数", http.StatusBadRequest, nil)
	}
	if string(rawCat) == "null" {
		return nil, nil
	}
	var cid int64
	if err := json.Unmarshal(rawCat, &cid); err != nil || cid <= 0 {
		return nil, result.NewKeyedError(result.ErrParamInvalid.Code, "skill.category_id_type_invalid", nil, "categoryId 必须是正整数或 null", http.StatusBadRequest, nil)
	}
	return &cid, nil
}

func skillSetCategory(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "skill.setCategory", "SKILL", "CATEGORY")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	id, bizErr := httpx.PathInt64(r, "id")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var rawMap map[string]json.RawMessage
	if err := httpx.ReadJSON(r, &rawMap); err != nil {
		result.WriteError(w, r, err)
		return
	}
	catIDPtr, cErr := extractExplicitCategoryID(rawMap)
	if cErr != nil {
		result.WriteError(w, r, cErr)
		return
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	if _, lErr := loadSkillVO(ctx, d, wsID, id, nil); lErr != nil {
		result.WriteError(w, r, lErr)
		return
	}
	if aErr := assignSkillToCategory(ctx, d, wsID, p.UserID, id, catIDPtr); aErr != nil {
		result.WriteError(w, r, aErr)
		return
	}
	result.WriteOK(w, catIDPtr)
}

func skillBatchSetCategory(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "skill.batchSetCategory", "SKILL", "CATEGORY")
	if bizErr != nil {
		result.WriteError(w, r, bizErr)
		return
	}
	var rawMap map[string]json.RawMessage
	if err := httpx.ReadJSON(r, &rawMap); err != nil {
		result.WriteError(w, r, err)
		return
	}
	rawSkillIDs, hasIDs := rawMap["skillIds"]
	if !hasIDs {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "skill.skill_ids_required", nil, "缺少 skillIds 参数", http.StatusBadRequest, nil))
		return
	}
	var skillIDs []int64
	if err := json.Unmarshal(rawSkillIDs, &skillIDs); err != nil {
		result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "skill.skill_ids_invalid", nil, "skillIds 必须是数字数组", http.StatusBadRequest, nil))
		return
	}
	for _, sid := range skillIDs {
		if sid <= 0 {
			result.WriteError(w, r, result.NewKeyedError(result.ErrParamInvalid.Code, "skill.skill_ids_invalid", nil, "skillIds 必须是正整数数组", http.StatusBadRequest, nil))
			return
		}
	}
	catIDPtr, cErr := extractExplicitCategoryID(rawMap)
	if cErr != nil {
		result.WriteError(w, r, cErr)
		return
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	if catIDPtr != nil {
		var exists int
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM asset_category WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
			*catIDPtr, wsID,
		).Scan(&exists)
		if exists == 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrCategoryNotFound, http.StatusOK))
			return
		}
	}

	results := make([]BatchSkillCategoryResultVO, 0, len(skillIDs))
	for _, sid := range skillIDs {
		var exists int
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM skill WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
			sid, wsID,
		).Scan(&exists)
		if exists == 0 {
			results = append(results, BatchSkillCategoryResultVO{
				SkillID:    sid,
				CategoryID: catIDPtr,
				Updated:    false,
				Success:    false,
			})
			continue
		}
		err := assignSkillToCategory(ctx, d, wsID, p.UserID, sid, catIDPtr)
		results = append(results, BatchSkillCategoryResultVO{
			SkillID:    sid,
			CategoryID: catIDPtr,
			Updated:    err == nil,
			Success:    err == nil,
		})
	}
	result.WriteOK(w, results)
}

func skillUpdate(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "skill.update", "SKILL")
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
		Type        *string `json:"type"`
		InstallSpec *string `json:"installSpec"`
		Description *string `json:"description"`
		Version     *int    `json:"version"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		result.WriteError(w, r, err)
		return
	}

	ctx := r.Context()
	wsID := p.CurrentWorkspaceID
	var curType, curName, curSource string
	var curSpec, curDesc sql.NullString
	var curVer int
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT type, name, install_spec, description, source_type, version
		 FROM skill WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		id, wsID,
	).Scan(&curType, &curName, &curSpec, &curDesc, &curSource, &curVer)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSkillNotFound, http.StatusOK))
		return
	}
	if req.Version != nil && *req.Version != curVer {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSkillVersionConflict, http.StatusOK))
		return
	}

	newName := curName
	if req.Name != nil {
		nm := strings.TrimSpace(*req.Name)
		if nm == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSkillNameRequired, http.StatusOK))
			return
		}
		if curType == "HOOK" && nm != curName {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		newName = nm
	}
	if newName != curName {
		var dup int
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM skill WHERE tenant_id = ? AND type = ? AND name = ? AND id <> ? AND is_deleted = 0`,
			wsID, curType, newName, id,
		).Scan(&dup)
		if dup > 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSkillDuplicateName, http.StatusOK))
			return
		}
		releaseSoftDeletedSkillName(ctx, d, wsID, curType, newName)
	}

	newSpec := nullStrPtr(curSpec)
	if req.InstallSpec != nil && curSource != "OSS_ZIP" {
		if strings.TrimSpace(*req.InstallSpec) == "" {
			newSpec = nil
		} else {
			enc, sErr := encryptInstallSpecSecrets(d, *req.InstallSpec, curSpec.String)
			if sErr != nil {
				result.WriteError(w, r, sErr)
				return
			}
			newSpec = &enc
		}
	}
	newDesc := nullStrPtr(curDesc)
	if req.Description != nil {
		newDesc = trimPtr(req.Description)
	}

	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE skill
		 SET name = ?, install_spec = ?, description = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND version = ? AND is_deleted = 0`,
		newName, newSpec, newDesc, p.UserID, id, wsID, curVer,
	)
	if err != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSkillDuplicateName, http.StatusOK))
		return
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSkillVersionConflict, http.StatusOK))
		return
	}
	vo, _ := loadSkillVO(ctx, d, wsID, id, nil)
	result.WriteOK(w, vo)
}

func skillUpdatePackage(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "skill.updatePackage", "SKILL")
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
	cur, loadErr := loadSkillVO(ctx, d, wsID, id, nil)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}
	if cur.Type == "MCP" {
		result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
		return
	}

	fileName, raw, fErr := readUploadedPackage(r)
	if fErr != nil {
		result.WriteError(w, r, fErr)
		return
	}
	parsed, pErr := validateAndParseArchive(fileName, raw, cur.Type)
	if pErr != nil {
		result.WriteError(w, r, pErr)
		return
	}

	newName := cur.Name
	if cur.Type == "HOOK" {
		if parsed.InferredName != cur.Name {
			result.WriteError(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
	} else if formName := strings.TrimSpace(r.FormValue("name")); formName != "" {
		newName = formName
	}
	if newName != cur.Name {
		var dup int
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM skill WHERE tenant_id = ? AND type = ? AND name = ? AND id <> ? AND is_deleted = 0`,
			wsID, cur.Type, newName, id,
		).Scan(&dup)
		if dup > 0 {
			result.WriteError(w, r, result.FromErrorDef(result.ErrSkillDuplicateName, http.StatusOK))
			return
		}
		releaseSoftDeletedSkillName(ctx, d, wsID, cur.Type, newName)
	}

	newDesc := cur.Description
	if formDesc := strings.TrimSpace(r.FormValue("description")); formDesc != "" {
		newDesc = &formDesc
	} else if parsed.InferredDesc != nil {
		newDesc = parsed.InferredDesc
	}

	ext := ".zip"
	if parsed.Format == packageFormatTarGz {
		ext = ".tar.gz"
	}
	md5Sum := md5.Sum(raw)
	md5Hex := hex.EncodeToString(md5Sum[:])
	objKey := fmt.Sprintf("skills/%d/%s/%d_%s%s", wsID, strings.ToLower(cur.Type), time.Now().UnixNano(), md5Hex[:12], ext)
	stored, stErr := d.Storage.Put(d.Config.SkillBucket, objKey, raw)
	if stErr != nil {
		result.WriteError(w, r, result.FromErrorDef(result.ErrStorageError, http.StatusInternalServerError))
		return
	}

	specPtr := buildPackageInstallSpec(cur.Type, parsed, parseFormProviders(r))
	_, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE skill
		 SET name = ?, install_spec = ?, description = ?, source_type = 'OSS_ZIP',
		     package_oss_ref = ?, package_file_name = ?, package_size = ?, package_md5 = ?,
		     modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
		 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		newName, specPtr, newDesc, stored.OssRef, fileName, stored.Size, stored.MD5, p.UserID, id, wsID,
	)
	if err != nil {
		_ = d.Storage.Delete(stored.OssRef)
		result.WriteError(w, r, result.FromErrorDef(result.ErrSkillDuplicateName, http.StatusOK))
		return
	}
	vo, _ := loadSkillVO(ctx, d, wsID, id, nil)
	result.WriteOK(w, vo)
}

func skillDelete(w http.ResponseWriter, r *http.Request, d *app.Deps) {
	p, bizErr := requireWS(r, d, "READ_WRITE", "skill.delete", "SKILL")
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
	cur, loadErr := loadSkillVO(ctx, d, wsID, id, nil)
	if loadErr != nil {
		result.WriteError(w, r, loadErr)
		return
	}

	var inUse int
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT COUNT(1)
		 FROM agent_skill sk
		 INNER JOIN agent_version av ON av.id = sk.agent_version_id AND av.is_deleted = 0
		 INNER JOIN agent a ON a.id = av.agent_id AND a.is_deleted = 0
		 WHERE sk.tenant_id = ? AND sk.skill_id = ?`,
		wsID, id,
	).Scan(&inUse)
	if inUse > 0 {
		result.WriteError(w, r, result.FromErrorDef(result.ErrSkillDeleteInUse, http.StatusOK))
		return
	}

	renamed := fmt.Sprintf("%s__deleted__%d", cur.Name, id)
	if len(renamed) > 128 {
		suffix := fmt.Sprintf("__del_%d", id)
		renamed = cur.Name[:128-len(suffix)] + suffix
	}
	_ = d.Store.WithTx(ctx, func(txCtx context.Context) error {
		_, err := d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`UPDATE skill SET is_deleted = 1, name = ?, modifier_id = ?, version = version + 1, gmt_modified = CURRENT_TIMESTAMP
			 WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
			renamed, p.UserID, id, wsID,
		)
		if err != nil {
			return err
		}
		_, _ = d.Store.Conn(txCtx).ExecContext(
			txCtx,
			`DELETE FROM asset_category_ref WHERE tenant_id = ? AND asset_type = 'SKILL' AND asset_id = ?`,
			wsID, id,
		)
		recordAudit(txCtx, d, wsID, p.UserID, "SKILL", "DELETE", "SKILL", id, map[string]any{"name": cur.Name})
		return nil
	})
	result.WriteOK[any](w, nil)
}
