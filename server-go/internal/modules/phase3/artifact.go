package phase3

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/i18n"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

const (
	requirementDocType       = "REQUIREMENT_DOC"
	requirementDocPrefix     = "requirements/"
	maxRequirementDocs       = 10
	maxRequirementDocBytes   = 5 * 1024 * 1024
	maxRequirementTotalBytes = 20 * 1024 * 1024
	maxArtifactPreviewBytes  = 20 * 1024 * 1024
	maxDaemonUploadFiles     = 200
	maxDaemonSingleFileBytes = 50 * 1024 * 1024
	maxZipEntries            = 500
	maxZipPathDepth          = 20
	maxZipInflatedBytes      = 50 * 1024 * 1024
	logArchiveMaxDecoded     = 52428800
)

var reDiagnosticReceiptPath = regexp.MustCompile(`^observability/runtime/hooks/receipts/[a-f0-9]{64}\.json$`)

// ArtifactVO matches upstream ArtifactVO wire JSON.
type ArtifactVO struct {
	ID         int64  `json:"id"`
	WorkitemID int64  `json:"workitemId"`
	DispatchID *int64 `json:"dispatchId"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	Size       int64  `json:"size"`
	GmtCreate  string `json:"gmtCreate"`
}

// SharePreviewMetadata matches ShareController.PreviewMetadata wire JSON.
type SharePreviewMetadata struct {
	Status string `json:"status"`
	Name   string `json:"name"`
	Size   *int64 `json:"size"`
}

type artifactRow struct {
	ID               int64
	TenantID         int64
	SourceType       string
	WorkitemID       int64
	DispatchID       sql.NullInt64
	Name             string
	Type             sql.NullString
	OssRef           sql.NullString
	Size             sql.NullInt64
	MetaJSON         sql.NullString
	ExternalExposed  int
	ExternalShareRef sql.NullString
	GmtCreate        string
}

const artifactSelectCols = `id, tenant_id, source_type, workitem_id, dispatch_id, name, type, oss_ref, size, meta_json, external_exposed, external_share_ref, gmt_create`

func scanArtifactRow(scanner interface{ Scan(dest ...any) error }) (*artifactRow, error) {
	var a artifactRow
	err := scanner.Scan(
		&a.ID, &a.TenantID, &a.SourceType, &a.WorkitemID, &a.DispatchID,
		&a.Name, &a.Type, &a.OssRef, &a.Size, &a.MetaJSON,
		&a.ExternalExposed, &a.ExternalShareRef, &a.GmtCreate,
	)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func classifyArtifact(rawName string) string {
	path := strings.ReplaceAll(rawName, "\\", "/")
	for strings.HasPrefix(path, "./") {
		path = strings.TrimPrefix(path, "./")
	}
	path = strings.TrimPrefix(path, "artifacts/")
	if strings.HasPrefix(path, "attempts/") {
		return "SNAPSHOT"
	}
	path = strings.TrimPrefix(path, "output/")
	switch {
	case strings.HasPrefix(path, "result/"), strings.HasPrefix(path, "logs/"), strings.HasPrefix(path, "traces/"):
		return "RUNTIME"
	case strings.HasPrefix(path, "debug/"):
		return "DEBUG_LOG"
	case strings.HasPrefix(path, "deliverables/"):
		return "DELIVERABLE"
	case strings.HasPrefix(path, "patches/"):
		return "PATCH"
	case strings.HasPrefix(path, "evidence/"):
		return "EVIDENCE"
	case strings.HasPrefix(path, "handoff/"):
		return "HANDOFF"
	case strings.HasPrefix(path, "learning_delta/"):
		return "LEARNING"
	default:
		return "FILE"
	}
}

func resolveArtifactDisplayType(rawType, rawName string) string {
	t := strings.TrimSpace(rawType)
	if t == "" || strings.EqualFold(t, "FILE") {
		return classifyArtifact(rawName)
	}
	return t
}

func artifactLogicalPath(raw string) string {
	p := strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(p, "artifacts/output/") {
		return strings.TrimPrefix(p, "artifacts/output/")
	}
	if strings.HasPrefix(p, "output/") {
		return strings.TrimPrefix(p, "output/")
	}
	return p
}

func isArtifactTelemetry(logical string) bool {
	return strings.HasPrefix(logical, "observability/") || strings.Contains(logical, "/observability/")
}

func sanitizeDaemonPath(raw string) (string, bool) {
	if strings.TrimSpace(raw) == "" || strings.ContainsRune(raw, 0) {
		return "", false
	}
	norm := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if strings.HasPrefix(norm, "/") || strings.HasPrefix(norm, "..") {
		return "", false
	}
	if len(norm) >= 3 && ((norm[0] >= 'A' && norm[0] <= 'Z') || (norm[0] >= 'a' && norm[0] <= 'z')) && norm[1] == ':' && norm[2] == '/' {
		return "", false
	}
	if strings.Contains(norm, "/../") || strings.HasSuffix(norm, "/..") {
		return "", false
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}
	return norm, true
}

func sanitizeSingleFilename(raw string) (string, bool) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" || strings.ContainsRune(cleaned, 0) {
		return "", false
	}
	cleaned = strings.ReplaceAll(cleaned, "\\", "/")
	if idx := strings.LastIndexByte(cleaned, '/'); idx >= 0 {
		cleaned = cleaned[idx+1:]
	}
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" || cleaned == "." || cleaned == ".." || len(cleaned) > 200 {
		return "", false
	}
	if strings.ContainsAny(cleaned, `/\:*?"<>|`) {
		return "", false
	}
	return cleaned, true
}

func artifactExtension(name string) string {
	clean := name
	if q := strings.IndexByte(clean, '?'); q >= 0 {
		clean = clean[:q]
	}
	if h := strings.IndexByte(clean, '#'); h >= 0 {
		clean = clean[:h]
	}
	dot := strings.LastIndexByte(clean, '.')
	if dot < 0 {
		return ""
	}
	return strings.ToLower(clean[dot+1:])
}

func artifactPreviewContentType(name string) (string, bool) {
	switch artifactExtension(name) {
	case "md", "markdown":
		return "text/markdown;charset=UTF-8", true
	case "html", "htm":
		return "text/html;charset=UTF-8", true
	case "json":
		return "application/json", true
	case "jsonl":
		return "application/x-ndjson;charset=UTF-8", true
	case "csv":
		return "text/csv;charset=UTF-8", true
	case "tsv", "yaml", "yml", "xml", "java", "py", "js", "jsx", "ts", "tsx", "css", "sh", "sql", "tf", "toml", "go", "rs", "txt", "log":
		return "text/plain;charset=UTF-8", true
	case "pdf":
		return "application/pdf", true
	case "png":
		return "image/png", true
	case "jpg", "jpeg":
		return "image/jpeg", true
	case "gif":
		return "image/gif", true
	case "webp":
		return "image/webp", true
	case "mp4", "m4v":
		return "video/mp4", true
	case "webm":
		return "video/webm", true
	case "ogg", "ogv":
		return "video/ogg", true
	case "mov":
		return "video/quicktime", true
	default:
		return "application/octet-stream", false
	}
}

func shareContentType(name string) (string, bool) {
	switch artifactExtension(name) {
	case "md", "markdown":
		return "text/markdown;charset=UTF-8", true
	case "txt", "log":
		return "text/plain;charset=UTF-8", true
	case "json":
		return "application/json", true
	case "jsonl":
		return "application/x-ndjson;charset=UTF-8", true
	case "csv":
		return "text/csv;charset=UTF-8", true
	case "png":
		return "image/png", true
	case "jpg", "jpeg":
		return "image/jpeg", true
	case "gif":
		return "image/gif", true
	case "webp":
		return "image/webp", true
	case "mp4", "m4v":
		return "video/mp4", true
	case "webm":
		return "video/webm", true
	case "ogg", "ogv":
		return "video/ogg", true
	case "mov":
		return "video/quicktime", true
	default:
		return "application/octet-stream", false
	}
}

func validateRequirementDocBytes(filename string, data []byte) *result.BizError {
	if len(data) == 0 || len(data) > maxRequirementDocBytes {
		return result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}
	ext := artifactExtension(filename)
	switch ext {
	case "md", "markdown", "txt", "html", "htm", "json", "yaml", "yml", "xml", "csv", "tsv", "java", "py", "go", "rs", "js", "ts", "tsx", "jsx", "sql", "sh":
		if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
	case "pdf":
		if !bytes.HasPrefix(data, []byte("%PDF-")) {
			return result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
	case "png":
		if !bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
			return result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
	case "jpg", "jpeg":
		if len(data) < 3 || data[0] != 0xFF || data[1] != 0xD8 || data[2] != 0xFF {
			return result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
	case "gif":
		if !bytes.HasPrefix(data, []byte("GIF87a")) && !bytes.HasPrefix(data, []byte("GIF89a")) {
			return result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
	case "webp":
		if len(data) < 12 || !bytes.Equal(data[:4], []byte("RIFF")) || !bytes.Equal(data[8:12], []byte("WEBP")) {
			return result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
	case "doc":
		if !bytes.HasPrefix(data, []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}) {
			return result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
	case "zip", "docx":
		if err := inspectSafeZipArchive(data, ext == "docx"); err != nil {
			return result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
	}
	return nil
}

func inspectSafeZipArchive(data []byte, requireWordDocXML bool) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	if len(zr.File) > maxZipEntries {
		return fmt.Errorf("zip entry count %d exceeds %d", len(zr.File), maxZipEntries)
	}
	var totalInflated int64
	foundWordXML := false
	for _, f := range zr.File {
		norm := strings.ReplaceAll(f.Name, "\\", "/")
		if strings.HasPrefix(norm, "/") || strings.Contains(norm, "..") {
			return fmt.Errorf("unsafe zip entry %q", f.Name)
		}
		trimmed := strings.TrimSuffix(norm, "/")
		if trimmed != "" && len(strings.Split(trimmed, "/")) > maxZipPathDepth {
			return fmt.Errorf("zip path depth exceeded: %q", f.Name)
		}
		if norm == "word/document.xml" {
			foundWordXML = true
		}
		if f.FileInfo().IsDir() {
			continue
		}
		rc, oErr := f.Open()
		if oErr != nil {
			return oErr
		}
		n, cErr := io.Copy(io.Discard, io.LimitReader(rc, maxZipInflatedBytes-totalInflated+1))
		_ = rc.Close()
		if cErr != nil {
			return cErr
		}
		totalInflated += n
		if totalInflated > maxZipInflatedBytes {
			return fmt.Errorf("zip inflated size exceeds %d bytes", maxZipInflatedBytes)
		}
	}
	if requireWordDocXML && !foundWordXML {
		return fmt.Errorf("docx missing word/document.xml")
	}
	return nil
}

func toArtifactVO(a *artifactRow, trimReqPrefix bool) ArtifactVO {
	name := a.Name
	if trimReqPrefix {
		name = strings.TrimPrefix(name, requirementDocPrefix)
	} else {
		name = artifactLogicalPath(name)
	}
	return ArtifactVO{
		ID:         a.ID,
		WorkitemID: a.WorkitemID,
		DispatchID: nullInt64Ptr(a.DispatchID),
		Name:       name,
		Type:       resolveArtifactDisplayType(a.Type.String, a.Name),
		Size:       a.Size.Int64,
		GmtCreate:  formatDBTime(a.GmtCreate),
	}
}

func extractMultipartFiles(r *http.Request, fieldName string, maxMem int64) ([]*multipart.FileHeader, *result.BizError) {
	if err := r.ParseMultipartForm(maxMem); err != nil {
		return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}
	if r.MultipartForm == nil {
		return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}
	fhs := r.MultipartForm.File[fieldName]
	if len(fhs) == 0 && fieldName == "files" {
		fhs = r.MultipartForm.File["file"]
	}
	if len(fhs) == 0 {
		return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}
	return fhs, nil
}

func listRequirementDocsByOwner(ctx context.Context, d *app.Deps, tenantID int64, sourceType string, ownerID int64) ([]*artifactRow, error) {
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT `+artifactSelectCols+` FROM artifact
		 WHERE tenant_id = ? AND source_type = ? AND workitem_id = ? AND type = ?
		 ORDER BY id ASC`,
		tenantID, sourceType, ownerID, requirementDocType,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*artifactRow, 0)
	for rows.Next() {
		if ar, sErr := scanArtifactRow(rows); sErr == nil {
			out = append(out, ar)
		}
	}
	return out, nil
}

func uploadRequirementDocumentsForOwner(
	ctx context.Context,
	d *app.Deps,
	tenantID int64,
	sourceType string,
	ownerID int64,
	actorID int64,
	fhs []*multipart.FileHeader,
	conflictHTTPStatus int,
) ([]ArtifactVO, *result.BizError) {
	if len(fhs) == 0 || len(fhs) > maxRequirementDocs {
		return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}
	existing, err := listRequirementDocsByOwner(ctx, d, tenantID, sourceType, ownerID)
	if err != nil {
		return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
	}
	if len(existing)+len(fhs) > maxRequirementDocs {
		return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
	}
	existingNames := make(map[string]bool, len(existing))
	var currentBytes int64
	for _, ex := range existing {
		existingNames[strings.ToLower(ex.Name)] = true
		currentBytes += ex.Size.Int64
	}

	type preparedDoc struct {
		filename string
		dbName   string
		data     []byte
	}
	prepared := make([]preparedDoc, 0, len(fhs))
	batchNames := make(map[string]bool, len(fhs))
	for _, fh := range fhs {
		fname, ok := sanitizeSingleFilename(fh.Filename)
		if !ok {
			return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
		dbName := requirementDocPrefix + fname
		lowerName := strings.ToLower(dbName)
		if existingNames[lowerName] || batchNames[lowerName] {
			return nil, result.FromErrorDef(result.ErrConflict, conflictHTTPStatus)
		}
		batchNames[lowerName] = true

		f, oErr := fh.Open()
		if oErr != nil {
			return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
		data, rErr := io.ReadAll(io.LimitReader(f, maxRequirementDocBytes+1))
		_ = f.Close()
		if rErr != nil {
			return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
		if be := validateRequirementDocBytes(fname, data); be != nil {
			return nil, be
		}
		currentBytes += int64(len(data))
		if currentBytes > maxRequirementTotalBytes {
			return nil, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest)
		}
		prepared = append(prepared, preparedDoc{filename: fname, dbName: dbName, data: data})
	}

	ownerSeg := "workitem"
	if sourceType == "SCHEDULED_TASK" {
		ownerSeg = "scheduled-task"
	}
	bucket := artifactBucketOf(d)
	createdVOs := make([]ArtifactVO, 0, len(prepared))
	for _, doc := range prepared {
		key := fmt.Sprintf("t/%d/%s/%d/requirements/%s", tenantID, ownerSeg, ownerID, doc.filename)
		so, putErr := d.Storage.Put(bucket, key, doc.data)
		if putErr != nil {
			return nil, result.FromErrorDef(result.ErrStorageError, http.StatusInternalServerError)
		}
		res, insErr := d.Store.Conn(ctx).ExecContext(
			ctx,
			`INSERT INTO artifact (tenant_id, source_type, workitem_id, dispatch_id, name, type, oss_ref, size, external_exposed)
			 VALUES (?, ?, ?, NULL, ?, ?, ?, ?, 0)`,
			tenantID, sourceType, ownerID, doc.dbName, requirementDocType, so.OssRef, so.Size,
		)
		if insErr != nil {
			_ = d.Storage.Delete(so.OssRef)
			return nil, result.FromErrorDef(result.ErrSystemError, http.StatusInternalServerError)
		}
		newID, _ := res.LastInsertId()
		row := d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT `+artifactSelectCols+` FROM artifact WHERE id = ?`, newID)
		if ar, sErr := scanArtifactRow(row); sErr == nil {
			createdVOs = append(createdVOs, toArtifactVO(ar, true))
		}
		recordAuditLog(ctx, d, tenantID, actorID, "ARTIFACT", "UPLOAD_REQUIREMENT_DOC", ownerSeg, ownerID, map[string]any{
			"artifactId": newID,
			"name":       doc.filename,
			"size":       so.Size,
		})
	}
	return createdVOs, nil
}

func upsertRecordedArtifact(
	ctx context.Context,
	d *app.Deps,
	tenantID int64,
	sourceType string,
	ownerID int64,
	dispatchID int64,
	name string,
	artType string,
	ossRef string,
	size int64,
	metaJSON *string,
) (int64, error) {
	var existingID int64
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id FROM artifact WHERE tenant_id = ? AND source_type = ? AND workitem_id = ? AND dispatch_id = ? AND name = ? ORDER BY id DESC LIMIT 1`,
		tenantID, sourceType, ownerID, dispatchID, name,
	).Scan(&existingID)
	var metaArg any
	if metaJSON != nil {
		metaArg = *metaJSON
	}
	if err == nil && existingID > 0 {
		_, updErr := d.Store.Conn(ctx).ExecContext(
			ctx,
			`UPDATE artifact SET type = ?, oss_ref = ?, size = ?, meta_json = COALESCE(?, meta_json) WHERE id = ?`,
			artType, ossRef, size, metaArg, existingID,
		)
		return existingID, updErr
	}
	res, insErr := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO artifact (tenant_id, source_type, workitem_id, dispatch_id, name, type, oss_ref, size, meta_json, external_exposed)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
		tenantID, sourceType, ownerID, dispatchID, name, artType, ossRef, size, metaArg,
	)
	if insErr != nil {
		return 0, insErr
	}
	return res.LastInsertId()
}

// EnsureWorkitemShareToken guarantees a 256-bit `awshare_<43-char-base64url>` capability token on the workitem.
func EnsureWorkitemShareToken(ctx context.Context, d *app.Deps, tenantID, workitemID int64) (string, error) {
	var existing sql.NullString
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT external_share_token FROM workitem WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		workitemID, tenantID,
	).Scan(&existing)
	if err != nil {
		return "", err
	}
	if existing.Valid && strings.HasPrefix(existing.String, ShareTokenPrefix) && len(existing.String) == len(ShareTokenPrefix)+43 {
		return existing.String, nil
	}
	buf := make([]byte, 32)
	if _, rErr := rand.Read(buf); rErr != nil {
		return "", rErr
	}
	tok := ShareTokenPrefix + base64.RawURLEncoding.EncodeToString(buf)
	_, err = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE workitem SET external_share_token = ? WHERE id = ? AND tenant_id = ?`,
		tok, workitemID, tenantID,
	)
	return tok, err
}

// ExposeWorkitemArtifact marks a workitem artifact as externally exposed and returns its share capability URL.
func ExposeWorkitemArtifact(ctx context.Context, d *app.Deps, tenantID, workitemID, artifactID int64) (string, error) {
	tok, err := EnsureWorkitemShareToken(ctx, d, tenantID, workitemID)
	if err != nil {
		return "", err
	}
	sharePath := fmt.Sprintf("/api/share/workitems/%s/artifacts/%d", tok, artifactID)
	fullURL := strings.TrimRight(effectivePublicBaseURL(ctx, d), "/") + sharePath
	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE artifact SET external_exposed = 1, external_share_ref = ?
		 WHERE id = ? AND tenant_id = ? AND source_type = 'WORKITEM' AND workitem_id = ?`,
		fullURL, artifactID, tenantID, workitemID,
	)
	if err != nil {
		return "", err
	}
	aff, _ := res.RowsAffected()
	if aff == 0 {
		return "", sql.ErrNoRows
	}
	return fullURL, nil
}

// RequestArtifactShare records a pending share request for `job:artifact.DispatchShareListener` to resolve once uploaded.
func RequestArtifactShare(ctx context.Context, d *app.Deps, tenantID, workitemID, dispatchID int64, name, sha256Hex string) (int64, string, error) {
	tok, err := EnsureWorkitemShareToken(ctx, d, tenantID, workitemID)
	if err != nil {
		return 0, "", err
	}
	res, err := d.Store.Conn(ctx).ExecContext(
		ctx,
		`INSERT INTO artifact_share_request (tenant_id, workitem_id, dispatch_id, name, sha256, status)
		 VALUES (?, ?, ?, ?, ?, 'PENDING')`,
		tenantID, workitemID, dispatchID, strings.TrimSpace(name), strings.ToLower(strings.TrimSpace(sha256Hex)),
	)
	if err != nil {
		return 0, "", err
	}
	reqID, _ := res.LastInsertId()
	shareURL := fmt.Sprintf("%s/api/share/workitems/%s/requests/%d", strings.TrimRight(effectivePublicBaseURL(ctx, d), "/"), tok, reqID)
	return reqID, shareURL, nil
}

// ProcessPendingShareRequests executes the `job:artifact.DispatchShareListener` reconciliation pass.
func ProcessPendingShareRequests(ctx context.Context, d *app.Deps) int {
	if d == nil || d.Store == nil {
		return 0
	}
	rows, err := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT id, tenant_id, workitem_id, dispatch_id, name, sha256
		 FROM artifact_share_request WHERE status = 'PENDING' ORDER BY id ASC LIMIT 50`,
	)
	if err != nil {
		return 0
	}
	type shareReq struct {
		id         int64
		tenantID   int64
		workitemID int64
		dispatchID int64
		name       string
		sha        string
	}
	var pending []shareReq
	for rows.Next() {
		var sr shareReq
		if rows.Scan(&sr.id, &sr.tenantID, &sr.workitemID, &sr.dispatchID, &sr.name, &sr.sha) == nil {
			pending = append(pending, sr)
		}
	}
	rows.Close()

	resolved := 0
	for _, sr := range pending {
		var artID int64
		var ossRef sql.NullString
		err := d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT id, oss_ref FROM artifact
			 WHERE tenant_id = ? AND source_type = 'WORKITEM' AND workitem_id = ? AND dispatch_id = ?
			   AND (name = ? OR name = ? OR name = ?) ORDER BY id DESC LIMIT 1`,
			sr.tenantID, sr.workitemID, sr.dispatchID,
			sr.name, "output/"+sr.name, "artifacts/output/"+sr.name,
		).Scan(&artID, &ossRef)
		if err != nil || artID <= 0 || !ossRef.Valid {
			continue
		}
		if sr.sha != "" && d.Storage != nil {
			data, gErr := d.Storage.Get(ossRef.String)
			if gErr != nil || sha256HexBytes(data) != strings.ToLower(sr.sha) {
				_, _ = d.Store.Conn(ctx).ExecContext(
					ctx,
					`UPDATE artifact_share_request SET status = 'FAILED', error = 'sha256_mismatch' WHERE id = ?`,
					sr.id,
				)
				continue
			}
		}
		if _, exErr := ExposeWorkitemArtifact(ctx, d, sr.tenantID, sr.workitemID, artID); exErr == nil {
			_, _ = d.Store.Conn(ctx).ExecContext(
				ctx,
				`UPDATE artifact_share_request SET status = 'SHARED', artifact_id = ? WHERE id = ?`,
				artID, sr.id,
			)
			resolved++
		}
	}
	return resolved
}

func cliHTTPStatus(code string) int {
	switch code {
	case result.ErrUnauthorized.Code:
		return http.StatusUnauthorized
	case result.ErrNoPermission.Code, result.ErrWorkspaceNotMember.Code:
		return http.StatusForbidden
	case result.ErrWorkitemNotFound.Code, result.ErrArtifactNotFound.Code, result.ErrScheduledTaskNotFound.Code:
		return http.StatusNotFound
	case result.ErrConflict.Code, result.ErrScheduledTaskInvalidState.Code:
		return http.StatusConflict
	case result.ErrParamInvalid.Code:
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}

func formatAttachmentDisposition(filename string) string {
	clean := strings.ReplaceAll(strings.ReplaceAll(filename, "\"", ""), "/", "_")
	escaped := url.PathEscape(clean)
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, clean, escaped)
}

func registerArtifactRoutes(reg *registry.Registry, d *app.Deps) {
	// =========================================================================
	// ArtifactController (6 routes)
	// =========================================================================

	// 1. GET /api/workitems/{id}/artifacts
	reg.Handle(registry.RouteMeta{
		LedgerID: "artifact.ArtifactController.listByWorkitem:GET:/api/workitems/{id}/artifacts",
		Phase:    3, Method: "GET", Path: "/api/workitems/{id}/artifacts",
	}, "/api/workitems/{id}/artifacts", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSRead(r, "查看工作项文档")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		wi, err := loadActiveWorkitem(r.Context(), d, id)
		if err != nil || wi == nil || wi.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		rows, err := d.Store.Conn(r.Context()).QueryContext(
			r.Context(),
			`SELECT `+artifactSelectCols+` FROM artifact
			 WHERE tenant_id = ? AND source_type = 'WORKITEM' AND workitem_id = ? AND (type IS NULL OR type <> ?)
			 ORDER BY id DESC`,
			wsID, id, requirementDocType,
		)
		out := make([]ArtifactVO, 0)
		seen := make(map[string]bool)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				ar, sErr := scanArtifactRow(rows)
				if sErr != nil {
					continue
				}
				logical := artifactLogicalPath(ar.Name)
				if isArtifactTelemetry(logical) || strings.EqualFold(ar.Type.String, "TELEMETRY") {
					continue
				}
				dedupKey := fmt.Sprintf("%d:%s", ar.DispatchID.Int64, logical)
				if seen[dedupKey] {
					continue
				}
				seen[dedupKey] = true
				out = append(out, toArtifactVO(ar, false))
			}
		}
		result.WriteOK(w, out)
	})

	// 2. GET /api/workitems/{id}/requirement-documents
	reg.Handle(registry.RouteMeta{
		LedgerID: "artifact.ArtifactController.listRequirementDocuments:GET:/api/workitems/{id}/requirement-documents",
		Phase:    3, Method: "GET", Path: "/api/workitems/{id}/requirement-documents",
	}, "/api/workitems/{id}/requirement-documents", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSRead(r, "查看工作项文档")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		wi, err := loadActiveWorkitem(r.Context(), d, id)
		if err != nil || wi == nil || wi.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		docs, _ := listRequirementDocsByOwner(r.Context(), d, wsID, "WORKITEM", id)
		vos := make([]ArtifactVO, 0, len(docs))
		for _, doc := range docs {
			vos = append(vos, toArtifactVO(doc, true))
		}
		result.WriteOK(w, vos)
	})

	// 3. POST /api/workitems/{id}/requirement-documents
	reg.Handle(registry.RouteMeta{
		LedgerID: "artifact.ArtifactController.uploadRequirementDocuments:POST:/api/workitems/{id}/requirement-documents",
		Phase:    3, Method: "POST", Path: "/api/workitems/{id}/requirement-documents",
	}, "/api/workitems/{id}/requirement-documents", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "上传需求文档")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		wi, err := loadActiveWorkitem(r.Context(), d, id)
		if err != nil || wi == nil || wi.TenantID != wsID {
			result.WriteError(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusOK))
			return
		}
		fhs, be := extractMultipartFiles(r, "files", maxRequirementTotalBytes+2*1024*1024)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		vos, be := uploadRequirementDocumentsForOwner(r.Context(), d, wsID, "WORKITEM", id, p.UserID, fhs, http.StatusConflict)
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		result.WriteOK(w, vos)
	})

	// 4. DELETE /api/workitems/{id}/requirement-documents/{artifactId}
	reg.Handle(registry.RouteMeta{
		LedgerID: "artifact.ArtifactController.deleteRequirementDocument:DELETE:/api/workitems/{id}/requirement-documents/{artifactId}",
		Phase:    3, Method: "DELETE", Path: "/api/workitems/{id}/requirement-documents/{artifactId}",
	}, "/api/workitems/{id}/requirement-documents/{artifactId}", func(w http.ResponseWriter, r *http.Request) {
		p, wsID, be := requireWSWrite(r, "删除需求文档")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		artifactID, be := httpx.PathInt64(r, "artifactId")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		row := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT `+artifactSelectCols+` FROM artifact WHERE id = ? AND tenant_id = ? AND source_type = 'WORKITEM' AND workitem_id = ? AND type = ?`,
			artifactID, wsID, id, requirementDocType,
		)
		ar, err := scanArtifactRow(row)
		if err != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrArtifactNotFound, http.StatusOK))
			return
		}
		if ar.OssRef.Valid && d.Storage != nil {
			_ = d.Storage.Delete(ar.OssRef.String)
		}
		_, _ = d.Store.Conn(r.Context()).ExecContext(r.Context(), `DELETE FROM artifact WHERE id = ? AND tenant_id = ?`, artifactID, wsID)
		recordAuditLog(r.Context(), d, wsID, p.UserID, "ARTIFACT", "DELETE_REQUIREMENT_DOC", "workitem", id, map[string]any{
			"artifactId": artifactID,
			"name":       ar.Name,
		})
		result.WriteOK(w, true)
	})

	// 5. GET /api/artifacts/{id}/download
	reg.Handle(registry.RouteMeta{
		LedgerID: "artifact.ArtifactController.download:GET:/api/artifacts/{id}/download",
		Phase:    3, Method: "GET", Path: "/api/artifacts/{id}/download",
	}, "/api/artifacts/{id}/download", func(w http.ResponseWriter, r *http.Request) {
		_, wsID, be := requireWSRead(r, "查看工作项文档")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			result.WriteError(w, r, be)
			return
		}
		row := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT `+artifactSelectCols+` FROM artifact WHERE id = ? AND tenant_id = ?`,
			id, wsID,
		)
		ar, err := scanArtifactRow(row)
		if err != nil || !ar.OssRef.Valid || strings.TrimSpace(ar.OssRef.String) == "" {
			result.WriteError(w, r, result.FromErrorDef(result.ErrArtifactNotFound, http.StatusOK))
			return
		}
		signedURL, sErr := d.Storage.PresignGet(ar.OssRef.String, 600)
		if sErr != nil {
			result.WriteError(w, r, result.FromErrorDef(result.ErrStorageError, http.StatusOK))
			return
		}
		result.WriteOK(w, signedURL)
	})

	// 6. GET /api/artifacts/{id}/preview
	reg.Handle(registry.RouteMeta{
		LedgerID: "artifact.ArtifactController.preview:GET:/api/artifacts/{id}/preview",
		Phase:    3, Method: "GET", Path: "/api/artifacts/{id}/preview",
	}, "/api/artifacts/{id}/preview", func(w http.ResponseWriter, r *http.Request) {
		loc := i18n.ParseAcceptLanguage(r.Header.Get("Accept-Language"))
		writePreviewErr := func(be *result.BizError) {
			status := http.StatusBadRequest
			if be.Code == result.ErrUnauthorized.Code {
				status = http.StatusUnauthorized
			} else if be.Code == result.ErrArtifactNotFound.Code {
				status = http.StatusNotFound
			} else if be.Code == result.ErrNoPermission.Code || be.Code == result.ErrWorkspaceNotMember.Code {
				status = http.StatusForbidden
			}
			w.Header().Set("Content-Type", "text/plain;charset=UTF-8")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(status)
			msg := i18n.Render(be.MessageKey, be.Args, be.Diagnostic, loc)
			_, _ = w.Write([]byte(msg))
		}

		_, wsID, be := requireWSRead(r, "查看工作项文档")
		if be != nil {
			writePreviewErr(be)
			return
		}
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			writePreviewErr(be)
			return
		}
		row := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT `+artifactSelectCols+` FROM artifact WHERE id = ? AND tenant_id = ?`,
			id, wsID,
		)
		ar, err := scanArtifactRow(row)
		if err != nil || !ar.OssRef.Valid || strings.TrimSpace(ar.OssRef.String) == "" {
			writePreviewErr(result.FromErrorDef(result.ErrArtifactNotFound, http.StatusNotFound))
			return
		}
		ct, previewable := artifactPreviewContentType(ar.Name)
		if !previewable || ar.Size.Int64 > maxArtifactPreviewBytes {
			writePreviewErr(result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		data, gErr := d.Storage.Get(ar.OssRef.String)
		if gErr != nil {
			writePreviewErr(result.FromErrorDef(result.ErrArtifactNotFound, http.StatusNotFound))
			return
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		ext := artifactExtension(ar.Name)
		if ext == "html" || ext == "htm" {
			w.Header().Set("Content-Security-Policy", "sandbox")
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	})

	// =========================================================================
	// DaemonArtifactController (3 routes)
	// =========================================================================

	// 7. OPTIONS /api/daemon/dispatches/{dispatchId}/artifacts
	reg.Handle(registry.RouteMeta{
		LedgerID: "artifact.DaemonArtifactController.logArchiveCapability:OPTIONS:/api/daemon/dispatches/{dispatchId}/artifacts",
		Phase:    3, Method: "OPTIONS", Path: "/api/daemon/dispatches/{dispatchId}/artifacts",
	}, "/api/daemon/dispatches/{dispatchId}/artifacts", func(w http.ResponseWriter, r *http.Request) {
		dispatchID, be := httpx.PathInt64(r, "dispatchId")
		if be != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		auth := AuthenticateDaemon(r.Context(), d, dispatchID, r.URL.Query().Get("token"))
		if !auth.Success || isDaemonMutationFenced(r.Context(), d, dispatchID) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("X-SquadForge-Log-Archive", "1")
		w.Header().Set("X-SquadForge-Log-Archive-Max-Decoded-Bytes", strconv.FormatInt(logArchiveMaxDecoded, 10))
		w.Header().Set("X-AutoWonder-Log-Archive", "1")
		w.Header().Set("X-AutoWonder-Log-Archive-Max-Decoded-Bytes", strconv.FormatInt(logArchiveMaxDecoded, 10))
		w.WriteHeader(http.StatusOK)
	})

	handleDaemonUpload := func(w http.ResponseWriter, r *http.Request, diagnosticsOnly bool) {
		dispatchID, be := httpx.PathInt64(r, "dispatchId")
		if be != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		token := strings.TrimSpace(r.URL.Query().Get("token"))
		if token == "" {
			if authHdr := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(authHdr, "Bearer ") {
				token = strings.TrimSpace(strings.TrimPrefix(authHdr, "Bearer "))
			}
		}
		auth := AuthenticateDaemon(r.Context(), d, dispatchID, token)
		if !auth.Success || (!diagnosticsOnly && isDaemonMutationFenced(r.Context(), d, dispatchID)) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 260*1024*1024)
		if parseErr := r.ParseMultipartForm(32 * 1024 * 1024); parseErr != nil {
			result.WriteJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "invalid or oversized multipart upload"})
			return
		}
		var fhs []*multipart.FileHeader
		if r.MultipartForm != nil {
			fhs = r.MultipartForm.File["files"]
		}
		if len(fhs) > maxDaemonUploadFiles {
			result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "too many files"})
			return
		}

		type fileMetaEntry struct {
			Path       string `json:"path"`
			LogArchive bool   `json:"logArchive"`
		}
		var metaList []fileMetaEntry
		if rawMeta := strings.TrimSpace(r.FormValue("filesMetadata")); rawMeta != "" {
			_ = json.Unmarshal([]byte(rawMeta), &metaList)
		}

		ownerSeg := "workitem"
		if auth.SourceType == "SCHEDULED_TASK_RUN" {
			ownerSeg = "scheduled-task-run"
		}
		prefix := fmt.Sprintf("t/%d/%s/%d/dispatch/%d/", auth.TenantID, ownerSeg, auth.WorkitemID, dispatchID)
		bucket := artifactBucketOf(d)
		receipts := make([]map[string]any, 0, len(fhs))

		makeRejected := func(idx int, p string, sz int64, code string, maxB *int64) map[string]any {
			m := map[string]any{
				"index":     idx,
				"path":      p,
				"status":    "REJECTED",
				"code":      code,
				"sizeBytes": sz,
			}
			if maxB != nil {
				m["maxBytes"] = *maxB
			}
			return m
		}

		for i, fh := range fhs {
			reqPath := fh.Filename
			var isLogArchive bool
			if i < len(metaList) {
				if strings.TrimSpace(metaList[i].Path) != "" {
					reqPath = strings.TrimSpace(metaList[i].Path)
				}
				isLogArchive = metaList[i].LogArchive
			}
			if reqPath == "" {
				reqPath = fmt.Sprintf("file_%d", i)
			}
			cleanPath, ok := sanitizeDaemonPath(reqPath)
			if !ok {
				receipts = append(receipts, makeRejected(i, reqPath, fh.Size, "INVALID_PATH", nil))
				continue
			}
			if fh.Size > maxDaemonSingleFileBytes {
				lim := int64(maxDaemonSingleFileBytes)
				receipts = append(receipts, makeRejected(i, cleanPath, fh.Size, "FILE_TOO_LARGE", &lim))
				continue
			}
			logical := artifactLogicalPath(cleanPath)
			if diagnosticsOnly {
				if !reDiagnosticReceiptPath.MatchString(logical) || fh.Size > 32*1024*1024 {
					receipts = append(receipts, makeRejected(i, cleanPath, fh.Size, "INVALID_DIAGNOSTIC", nil))
					continue
				}
			}
			f, oErr := fh.Open()
			if oErr != nil {
				receipts = append(receipts, makeRejected(i, cleanPath, fh.Size, "READ_FAILED", nil))
				continue
			}
			data, rErr := io.ReadAll(io.LimitReader(f, maxDaemonSingleFileBytes+1))
			_ = f.Close()
			if rErr != nil || int64(len(data)) > maxDaemonSingleFileBytes {
				lim := int64(maxDaemonSingleFileBytes)
				receipts = append(receipts, makeRejected(i, cleanPath, fh.Size, "FILE_TOO_LARGE", &lim))
				continue
			}
			digest := sha256HexBytes(data)
			if diagnosticsOnly && !strings.HasSuffix(logical, "/"+digest+".json") {
				receipts = append(receipts, makeRejected(i, cleanPath, int64(len(data)), "DIAGNOSTIC_DIGEST_MISMATCH", nil))
				continue
			}
			if isLogArchive && (diagnosticsOnly || cleanPath != logical || !strings.HasPrefix(cleanPath, "observability/")) {
				receipts = append(receipts, makeRejected(i, cleanPath, int64(len(data)), "LOG_ARCHIVE_INVALID", nil))
				continue
			}
			if strings.HasPrefix(logical, "debug/") {
				receipts = append(receipts, makeRejected(i, cleanPath, int64(len(data)), "DEBUG_LOG_DISABLED", nil))
				continue
			}

			storageKey := prefix + "objects/sha256/" + digest + "/" + cleanPath
			so, putErr := d.Storage.Put(bucket, storageKey, data)
			if putErr != nil {
				result.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "artifact upload temporarily unavailable"})
				return
			}
			artType := classifyArtifact(logical)
			if isArtifactTelemetry(logical) {
				artType = "TELEMETRY"
			}
			metaMap := map[string]any{
				"sha256":    digest,
				"sizeBytes": so.Size,
			}
			if logical == "observability/trace.json" || strings.HasSuffix(logical, "/observability/trace.json") {
				metaMap["runtimeArchiveIdentity"] = auth.RuntimeArchiveIdentity
			}
			mjBytes, _ := json.Marshal(metaMap)
			mj := string(mjBytes)
			metaPtr := &mj
			_, _ = upsertRecordedArtifact(
				r.Context(), d, auth.TenantID, auth.SourceType, auth.WorkitemID, dispatchID,
				cleanPath, artType, so.OssRef, so.Size, metaPtr,
			)
			if !isArtifactTelemetry(logical) {
				recordAuditLog(r.Context(), d, auth.TenantID, auth.AgentID, "ARTIFACT", "UPLOAD_ARTIFACT", "dispatch", dispatchID, map[string]any{
					"workitemId": auth.WorkitemID,
					"sourceType": auth.SourceType,
					"path":       cleanPath,
					"type":       artType,
					"size":       so.Size,
				})
			}
			receipts = append(receipts, map[string]any{
				"index":     i,
				"path":      cleanPath,
				"status":    "ACCEPTED",
				"sha256":    digest,
				"sizeBytes": int64(len(data)),
				"ossRef":    so.OssRef,
				"remoteRef": so.OssRef,
			})
		}

		ProcessPendingShareRequests(r.Context(), d)
		result.WriteJSON(w, http.StatusOK, map[string]any{
			"remoteRef": prefix,
			"files":     receipts,
		})
	}

	// 8. POST /api/daemon/dispatches/{dispatchId}/artifacts
	reg.Handle(registry.RouteMeta{
		LedgerID: "artifact.DaemonArtifactController.upload:POST:/api/daemon/dispatches/{dispatchId}/artifacts",
		Phase:    3, Method: "POST", Path: "/api/daemon/dispatches/{dispatchId}/artifacts",
	}, "/api/daemon/dispatches/{dispatchId}/artifacts", func(w http.ResponseWriter, r *http.Request) {
		handleDaemonUpload(w, r, false)
	})

	// 9. POST /api/daemon/dispatches/{dispatchId}/diagnostics
	reg.Handle(registry.RouteMeta{
		LedgerID: "artifact.DaemonArtifactController.uploadDiagnostics:POST:/api/daemon/dispatches/{dispatchId}/diagnostics",
		Phase:    3, Method: "POST", Path: "/api/daemon/dispatches/{dispatchId}/diagnostics",
	}, "/api/daemon/dispatches/{dispatchId}/diagnostics", func(w http.ResponseWriter, r *http.Request) {
		handleDaemonUpload(w, r, true)
	})

	// =========================================================================
	// ShareController (5 routes)
	// =========================================================================

	writeShareNotFound := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/plain;charset=UTF-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("链接无效或产物已下线"))
	}

	findWorkitemByShareToken := func(ctx context.Context, tok string) *workitemRow {
		if !strings.HasPrefix(tok, ShareTokenPrefix) {
			return nil
		}
		row := d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT `+workitemSelectCols+` FROM workitem WHERE external_share_token = ? AND is_deleted = 0`,
			tok,
		)
		wi, err := scanWorkitemRow(row)
		if err != nil {
			return nil
		}
		return wi
	}

	findExposedArtifact := func(ctx context.Context, tenantID, workitemID, artifactID int64) *artifactRow {
		row := d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT `+artifactSelectCols+` FROM artifact
			 WHERE id = ? AND tenant_id = ? AND source_type = 'WORKITEM' AND workitem_id = ? AND external_exposed = 1`,
			artifactID, tenantID, workitemID,
		)
		ar, err := scanArtifactRow(row)
		if err != nil {
			return nil
		}
		return ar
	}

	serveShareMetadata := func(w http.ResponseWriter, r *http.Request, token, kind string, targetID int64) (int, bool) {
		wi := findWorkitemByShareToken(r.Context(), token)
		if wi == nil {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNotFound)
			return http.StatusNotFound, false
		}
		artID := targetID
		if kind == "requests" {
			var reqName, reqStatus string
			var linkedArtID sql.NullInt64
			err := d.Store.Conn(r.Context()).QueryRowContext(
				r.Context(),
				`SELECT name, status, artifact_id FROM artifact_share_request WHERE id = ? AND tenant_id = ? AND workitem_id = ?`,
				targetID, wi.TenantID, wi.ID,
			).Scan(&reqName, &reqStatus, &linkedArtID)
			if err != nil {
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusNotFound)
				return http.StatusNotFound, false
			}
			if reqStatus == "PENDING" {
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("Retry-After", "5")
				result.WriteJSON(w, http.StatusAccepted, SharePreviewMetadata{Status: "PENDING", Name: reqName, Size: nil})
				return http.StatusAccepted, true
			}
			if reqStatus != "SHARED" || !linkedArtID.Valid {
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusNotFound)
				return http.StatusNotFound, false
			}
			artID = linkedArtID.Int64
		} else if kind != "artifacts" {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNotFound)
			return http.StatusNotFound, false
		}
		ar := findExposedArtifact(r.Context(), wi.TenantID, wi.ID, artID)
		if ar == nil {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNotFound)
			return http.StatusNotFound, false
		}
		sz := ar.Size.Int64
		w.Header().Set("Cache-Control", "no-store")
		result.WriteJSON(w, http.StatusOK, SharePreviewMetadata{
			Status: "SHARED",
			Name:   artifactLogicalPath(ar.Name),
			Size:   &sz,
		})
		return http.StatusOK, true
	}

	serveSharePreviewShell := func(w http.ResponseWriter, r *http.Request, token, kind string, targetID int64) {
		wi := findWorkitemByShareToken(r.Context(), token)
		if wi == nil {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNotFound)
			return
		}
		ok := false
		if kind == "requests" {
			var st string
			var linkedArt sql.NullInt64
			if d.Store.Conn(r.Context()).QueryRowContext(
				r.Context(),
				`SELECT status, artifact_id FROM artifact_share_request WHERE id = ? AND tenant_id = ? AND workitem_id = ?`,
				targetID, wi.TenantID, wi.ID,
			).Scan(&st, &linkedArt) == nil {
				if st == "PENDING" {
					ok = true
				} else if st == "SHARED" && linkedArt.Valid && findExposedArtifact(r.Context(), wi.TenantID, wi.ID, linkedArt.Int64) != nil {
					ok = true
				}
			}
		} else if kind == "artifacts" {
			ok = findExposedArtifact(r.Context(), wi.TenantID, wi.ID, targetID) != nil
		}
		if !ok {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html;charset=UTF-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<!doctype html><html><head><meta charset=\"utf-8\"><title>SquadForge Share Preview</title></head><body><div id=\"root\"></div></body></html>"))
	}

	serveShareArtifactBytes := func(w http.ResponseWriter, r *http.Request, token string, artifactID int64) {
		wi := findWorkitemByShareToken(r.Context(), token)
		if wi == nil {
			writeShareNotFound(w)
			return
		}
		ar := findExposedArtifact(r.Context(), wi.TenantID, wi.ID, artifactID)
		if ar == nil || !ar.OssRef.Valid {
			writeShareNotFound(w)
			return
		}
		q := r.URL.Query()
		download := q.Get("download") == "true" || q.Get("download") == "1"
		accept := r.Header.Get("Accept")
		if !download && strings.Contains(accept, "text/html") {
			w.Header().Set("Location", fmt.Sprintf("/api/share/workitems/%s/artifacts/%d?preview", token, artifactID))
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Vary", "Accept")
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.WriteHeader(http.StatusFound)
			return
		}
		data, gErr := d.Storage.Get(ar.OssRef.String)
		if gErr != nil {
			writeShareNotFound(w)
			return
		}
		fileName := artifactLogicalPath(ar.Name)
		ct, inlineOK := shareContentType(fileName)
		disp := "inline"
		if download || !inlineOK {
			disp = formatAttachmentDisposition(strings.ReplaceAll(fileName, "/", "_"))
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Content-Disposition", disp)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Vary", "Accept")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}

	serveShareRequest := func(w http.ResponseWriter, r *http.Request, token string, requestID int64) {
		wi := findWorkitemByShareToken(r.Context(), token)
		if wi == nil {
			writeShareNotFound(w)
			return
		}
		var reqStatus string
		var linkedArt sql.NullInt64
		err := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT status, artifact_id FROM artifact_share_request WHERE id = ? AND tenant_id = ? AND workitem_id = ?`,
			requestID, wi.TenantID, wi.ID,
		).Scan(&reqStatus, &linkedArt)
		if err != nil {
			writeShareNotFound(w)
			return
		}
		q := r.URL.Query()
		download := q.Get("download") == "true" || q.Get("download") == "1"
		accept := r.Header.Get("Accept")
		if (reqStatus == "PENDING" || reqStatus == "SHARED") && !download && strings.Contains(accept, "text/html") {
			w.Header().Set("Location", fmt.Sprintf("/api/share/workitems/%s/requests/%d?preview", token, requestID))
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Vary", "Accept")
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.WriteHeader(http.StatusFound)
			return
		}
		if reqStatus == "PENDING" {
			w.Header().Set("Content-Type", "text/html;charset=UTF-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`<!doctype html><html lang="zh"><meta charset="utf-8"><meta http-equiv="refresh" content="5"><title>产物生成中</title><p>产物正在生成，执行成功并校验通过后可读取。此页面会自动刷新。</p></html>`))
			return
		}
		if reqStatus != "SHARED" || !linkedArt.Valid {
			writeShareNotFound(w)
			return
		}
		serveShareArtifactBytes(w, r, token, linkedArt.Int64)
	}

	// 10. GET /api/share/workitems/{token}/requests/{requestId}
	reg.Handle(registry.RouteMeta{
		LedgerID: "artifact.ShareController.request:GET:/api/share/workitems/{token}/requests/{requestId}",
		Phase:    3, Method: "GET", Path: "/api/share/workitems/{token}/requests/{requestId}",
	}, "/api/share/workitems/{token}/requests/{requestId}", func(w http.ResponseWriter, r *http.Request) {
		token := registry.PathParam(r, "token")
		reqID, be := httpx.PathInt64(r, "requestId")
		if be != nil {
			writeShareNotFound(w)
			return
		}
		q := r.URL.Query()
		if _, hasMeta := q["metadata"]; hasMeta {
			serveShareMetadata(w, r, token, "requests", reqID)
			return
		}
		if _, hasPrev := q["preview"]; hasPrev {
			serveSharePreviewShell(w, r, token, "requests", reqID)
			return
		}
		serveShareRequest(w, r, token, reqID)
	})

	// 11. GET /api/share/workitems/{token}/{kind:requests|artifacts}/{id} (metadata)
	handleShareKind := func(w http.ResponseWriter, r *http.Request) {
		token := registry.PathParam(r, "token")
		kind := registry.PathParam(r, "kind")
		id, be := httpx.PathInt64(r, "id")
		if be != nil {
			writeShareNotFound(w)
			return
		}
		q := r.URL.Query()
		if _, hasMeta := q["metadata"]; hasMeta {
			serveShareMetadata(w, r, token, kind, id)
			return
		}
		if _, hasPrev := q["preview"]; hasPrev {
			serveSharePreviewShell(w, r, token, kind, id)
			return
		}
		if kind == "requests" {
			serveShareRequest(w, r, token, id)
			return
		}
		if kind == "artifacts" {
			serveShareArtifactBytes(w, r, token, id)
			return
		}
		writeShareNotFound(w)
	}

	reg.Handle(registry.RouteMeta{
		LedgerID: "artifact.ShareController.metadata:GET:/api/share/workitems/{token}/{kind:requests|artifacts}/{id}",
		Phase:    3, Method: "GET", Path: "/api/share/workitems/{token}/{kind:requests|artifacts}/{id}",
	}, "/api/share/workitems/{token}/{kind:requests|artifacts}/{id}", handleShareKind)

	// 12. GET /api/share/workitems/{token}/{kind:requests|artifacts}/{id} (preview)
	reg.Handle(registry.RouteMeta{
		LedgerID: "artifact.ShareController.preview:GET:/api/share/workitems/{token}/{kind:requests|artifacts}/{id}",
		Phase:    3, Method: "GET", Path: "/api/share/workitems/{token}/{kind:requests|artifacts}/{id}",
	}, "/api/share/workitems/{token}/{kind:requests|artifacts}/{id}", handleShareKind)

	// 13. GET /api/share/workitems/{token}
	reg.Handle(registry.RouteMeta{
		LedgerID: "artifact.ShareController.directory:GET:/api/share/workitems/{token}",
		Phase:    3, Method: "GET", Path: "/api/share/workitems/{token}",
	}, "/api/share/workitems/{token}", func(w http.ResponseWriter, r *http.Request) {
		token := registry.PathParam(r, "token")
		wi := findWorkitemByShareToken(r.Context(), token)
		if wi == nil {
			writeShareNotFound(w)
			return
		}
		rows, err := d.Store.Conn(r.Context()).QueryContext(
			r.Context(),
			`SELECT `+artifactSelectCols+` FROM artifact
			 WHERE tenant_id = ? AND source_type = 'WORKITEM' AND workitem_id = ? AND external_exposed = 1
			 ORDER BY id DESC`,
			wi.TenantID, wi.ID,
		)
		exposed := make([]*artifactRow, 0)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				if ar, sErr := scanArtifactRow(rows); sErr == nil {
					exposed = append(exposed, ar)
				}
			}
		}
		var sb strings.Builder
		sb.WriteString(`<!DOCTYPE html><html lang="zh"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>`)
		sb.WriteString(html.EscapeString(wi.Title))
		sb.WriteString(` · SquadForge</title></head><body style="font-family:-apple-system,'PingFang SC','Microsoft YaHei',sans-serif;max-width:860px;margin:32px auto;padding:0 16px;color:#24292f">`)
		sb.WriteString(`<h2 style="margin-bottom:4px">`)
		sb.WriteString(html.EscapeString(wi.Title))
		sb.WriteString(`</h2><p style="color:#57606a;font-size:13px">`)
		sb.WriteString(fmt.Sprintf("SquadForge 对外只读产物（%d）· 仅含已授权公开的结论文件", len(exposed)))
		sb.WriteString(`</p>`)
		if len(exposed) == 0 {
			sb.WriteString(`<p>暂无对外公开的产物。</p></body></html>`)
		} else {
			sb.WriteString(`<table style="border-collapse:collapse;width:100%;font-size:14px"><tr style="text-align:left;color:#57606a"><th style="padding:8px;border-bottom:1px solid #d0d7de">文件</th><th style="padding:8px;border-bottom:1px solid #d0d7de">类型</th><th style="padding:8px;border-bottom:1px solid #d0d7de">大小</th><th style="padding:8px;border-bottom:1px solid #d0d7de">发布时间</th></tr>`)
			for _, ar := range exposed {
				name := artifactLogicalPath(ar.Name)
				u := fmt.Sprintf("/api/share/workitems/%s/artifacts/%d", html.EscapeString(token), ar.ID)
				sb.WriteString(`<tr><td style="padding:8px;border-bottom:1px solid #d8dee4"><a href="`)
				sb.WriteString(u)
				sb.WriteString(`">`)
				sb.WriteString(html.EscapeString(name))
				sb.WriteString(`</a> <a style="font-size:12px;color:#57606a" href="`)
				sb.WriteString(u)
				sb.WriteString(`?download=1">下载</a></td><td style="padding:8px;border-bottom:1px solid #d8dee4">`)
				sb.WriteString(html.EscapeString(resolveArtifactDisplayType(ar.Type.String, ar.Name)))
				sb.WriteString(`</td><td style="padding:8px;border-bottom:1px solid #d8dee4">`)
				sb.WriteString(fmt.Sprintf("%d B", ar.Size.Int64))
				sb.WriteString(`</td><td style="padding:8px;border-bottom:1px solid #d8dee4">`)
				sb.WriteString(html.EscapeString(formatDBTime(ar.GmtCreate)))
				sb.WriteString(`</td></tr>`)
			}
			sb.WriteString(`</table></body></html>`)
		}
		w.Header().Set("Content-Type", "text/html;charset=UTF-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(sb.String()))
	})

	// 14. GET /api/share/workitems/{token}/artifacts/{artifactId}
	reg.Handle(registry.RouteMeta{
		LedgerID: "artifact.ShareController.artifact:GET:/api/share/workitems/{token}/artifacts/{artifactId}",
		Phase:    3, Method: "GET", Path: "/api/share/workitems/{token}/artifacts/{artifactId}",
	}, "/api/share/workitems/{token}/artifacts/{artifactId}", func(w http.ResponseWriter, r *http.Request) {
		token := registry.PathParam(r, "token")
		artID, be := httpx.PathInt64(r, "artifactId")
		if be != nil {
			writeShareNotFound(w)
			return
		}
		q := r.URL.Query()
		if _, hasMeta := q["metadata"]; hasMeta {
			serveShareMetadata(w, r, token, "artifacts", artID)
			return
		}
		if _, hasPrev := q["preview"]; hasPrev {
			serveSharePreviewShell(w, r, token, "artifacts", artID)
			return
		}
		serveShareArtifactBytes(w, r, token, artID)
	})

	// =========================================================================
	// CLI Upload / Download Controllers (4 routes)
	// =========================================================================

	writeCliErr := func(w http.ResponseWriter, r *http.Request, be *result.BizError) {
		be.HTTPStatus = cliHTTPStatus(be.Code)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		result.WriteError(w, r, be)
	}

	// 15. POST /api/cli/workitems/{workitemId}/requirement-documents
	reg.Handle(registry.RouteMeta{
		LedgerID: "artifact.WorkitemCliUploadController.upload:POST:/api/cli/workitems/{workitemId}/requirement-documents",
		Phase:    3, Method: "POST", Path: "/api/cli/workitems/{workitemId}/requirement-documents",
	}, "/api/cli/workitems/{workitemId}/requirement-documents", func(w http.ResponseWriter, r *http.Request) {
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			writeCliErr(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		userID, be := authenticateCliToken(d, r.Header.Get("Authorization"), CliUploadTokenPrefix, cliUploadPurpose, cliUploadTurnPurpose, "aw:cli:upload:", &workitemID)
		if be != nil {
			writeCliErr(w, r, be)
			return
		}
		wi, err := loadActiveWorkitem(r.Context(), d, workitemID)
		if err != nil || wi == nil {
			writeCliErr(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusNotFound))
			return
		}
		if be := requireLiveCliMembership(r.Context(), d, wi.TenantID, userID, true, "ARTIFACT"); be != nil {
			writeCliErr(w, r, be)
			return
		}
		fhs, be := extractMultipartFiles(r, "files", maxRequirementTotalBytes+2*1024*1024)
		if be != nil {
			writeCliErr(w, r, be)
			return
		}
		vos, be := uploadRequirementDocumentsForOwner(r.Context(), d, wi.TenantID, "WORKITEM", workitemID, userID, fhs, http.StatusConflict)
		if be != nil {
			writeCliErr(w, r, be)
			return
		}
		result.WriteOK(w, vos)
	})

	// 16. GET /api/cli/workitems/{workitemId}/requirement-documents/index
	reg.Handle(registry.RouteMeta{
		LedgerID: "artifact.WorkitemCliDownloadController.index:GET:/api/cli/workitems/{workitemId}/requirement-documents/index",
		Phase:    3, Method: "GET", Path: "/api/cli/workitems/{workitemId}/requirement-documents/index",
	}, "/api/cli/workitems/{workitemId}/requirement-documents/index", func(w http.ResponseWriter, r *http.Request) {
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			writeCliErr(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		userID, be := authenticateCliToken(d, r.Header.Get("Authorization"), CliDownloadTokenPrefix, cliDownloadPurpose, cliDownloadTurnPurpose, "aw:cli:download:", &workitemID)
		if be != nil {
			writeCliErr(w, r, be)
			return
		}
		wi, err := loadActiveWorkitem(r.Context(), d, workitemID)
		if err != nil || wi == nil {
			writeCliErr(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusNotFound))
			return
		}
		if be := requireLiveCliMembership(r.Context(), d, wi.TenantID, userID, false, "ARTIFACT"); be != nil {
			writeCliErr(w, r, be)
			return
		}
		docs, _ := listRequirementDocsByOwner(r.Context(), d, wi.TenantID, "WORKITEM", workitemID)
		vos := make([]ArtifactVO, 0, len(docs))
		for _, doc := range docs {
			vos = append(vos, toArtifactVO(doc, true))
		}
		result.WriteOK(w, vos)
	})

	// 17. GET /api/cli/workitems/{workitemId}/requirement-documents/{artifactId}/content
	reg.Handle(registry.RouteMeta{
		LedgerID: "artifact.WorkitemCliDownloadController.content:GET:/api/cli/workitems/{workitemId}/requirement-documents/{artifactId}/content",
		Phase:    3, Method: "GET", Path: "/api/cli/workitems/{workitemId}/requirement-documents/{artifactId}/content",
	}, "/api/cli/workitems/{workitemId}/requirement-documents/{artifactId}/content", func(w http.ResponseWriter, r *http.Request) {
		workitemID, be := httpx.PathInt64(r, "workitemId")
		if be != nil {
			writeCliErr(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		artifactID, be := httpx.PathInt64(r, "artifactId")
		if be != nil {
			writeCliErr(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		userID, be := authenticateCliToken(d, r.Header.Get("Authorization"), CliDownloadTokenPrefix, cliDownloadPurpose, cliDownloadTurnPurpose, "aw:cli:download:", &workitemID)
		if be != nil {
			writeCliErr(w, r, be)
			return
		}
		wi, err := loadActiveWorkitem(r.Context(), d, workitemID)
		if err != nil || wi == nil {
			writeCliErr(w, r, result.FromErrorDef(result.ErrWorkitemNotFound, http.StatusNotFound))
			return
		}
		if be := requireLiveCliMembership(r.Context(), d, wi.TenantID, userID, false, "ARTIFACT"); be != nil {
			writeCliErr(w, r, be)
			return
		}
		row := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT `+artifactSelectCols+` FROM artifact WHERE id = ? AND tenant_id = ? AND source_type = 'WORKITEM' AND workitem_id = ? AND type = ?`,
			artifactID, wi.TenantID, workitemID, requirementDocType,
		)
		ar, err := scanArtifactRow(row)
		if err != nil || !ar.OssRef.Valid {
			writeCliErr(w, r, result.FromErrorDef(result.ErrArtifactNotFound, http.StatusNotFound))
			return
		}
		data, gErr := d.Storage.Get(ar.OssRef.String)
		if gErr != nil {
			writeCliErr(w, r, result.FromErrorDef(result.ErrArtifactNotFound, http.StatusNotFound))
			return
		}
		filename := strings.TrimPrefix(ar.Name, requirementDocPrefix)
		ct := mime.TypeByExtension(filepath.Ext(filename))
		if ct == "" {
			ct, _ = artifactPreviewContentType(filename)
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Content-Disposition", formatAttachmentDisposition(filename))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	})

	// 18. POST /api/cli/scheduled-tasks/{taskId}/documents
	reg.Handle(registry.RouteMeta{
		LedgerID: "artifact.ScheduledTaskCliUploadController.upload:POST:/api/cli/scheduled-tasks/{taskId}/documents",
		Phase:    3, Method: "POST", Path: "/api/cli/scheduled-tasks/{taskId}/documents",
	}, "/api/cli/scheduled-tasks/{taskId}/documents", func(w http.ResponseWriter, r *http.Request) {
		taskID, be := httpx.PathInt64(r, "taskId")
		if be != nil {
			writeCliErr(w, r, result.FromErrorDef(result.ErrParamInvalid, http.StatusBadRequest))
			return
		}
		userID, be := authenticateCliToken(d, r.Header.Get("Authorization"), CliUploadTokenPrefix, cliUploadPurpose, cliUploadTurnPurpose, "aw:cli:upload:", nil)
		if be != nil {
			writeCliErr(w, r, be)
			return
		}
		var wsID int64
		err := d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT workspace_id FROM scheduled_task WHERE id = ? AND is_deleted = 0`,
			taskID,
		).Scan(&wsID)
		if err != nil || wsID <= 0 {
			writeCliErr(w, r, result.FromErrorDef(result.ErrScheduledTaskNotFound, http.StatusNotFound))
			return
		}
		if be := requireLiveCliMembership(r.Context(), d, wsID, userID, true, "SCHEDULEDTASK"); be != nil {
			writeCliErr(w, r, be)
			return
		}
		fhs, be := extractMultipartFiles(r, "files", maxRequirementTotalBytes+2*1024*1024)
		if be != nil {
			writeCliErr(w, r, be)
			return
		}
		vos, be := uploadRequirementDocumentsForOwner(r.Context(), d, wsID, "SCHEDULED_TASK", taskID, userID, fhs, http.StatusConflict)
		if be != nil {
			writeCliErr(w, r, be)
			return
		}
		result.WriteOK(w, vos)
	})
}
