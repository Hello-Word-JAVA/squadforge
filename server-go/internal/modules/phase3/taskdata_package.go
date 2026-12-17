package phase3

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/httpx"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
	"gopkg.in/yaml.v3"
)

const (
	TaskPackageIssuer      = "autowonder-server"
	TaskPackageAlgorithm   = "ed25519"
	taskPkgDownloadTTLSecs = 600
	maxTaskDataValueBytes  = 64 * 1024
	maxCapabilityEntries   = 500
	maxCapabilityExpanded  = int64(50 * 1024 * 1024)
)

var (
	reTaskDataNamespace = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	reTaskDataKey       = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,256}$`)
	reSafeCapName       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

// TaskDataRecordVO matches upstream TaskDataRecordVO wire JSON.
type TaskDataRecordVO struct {
	ID              int64  `json:"id"`
	Namespace       string `json:"namespace"`
	RecordKey       string `json:"recordKey"`
	OwnerWorkitemID int64  `json:"ownerWorkitemId"`
	Value           any    `json:"value"`
	Version         int    `json:"version"`
	GmtCreate       string `json:"gmtCreate"`
	GmtModified     string `json:"gmtModified"`
}

// TaskDataPageVO matches upstream TaskDataPageVO wire JSON.
type TaskDataPageVO struct {
	Items       []TaskDataRecordVO `json:"items"`
	NextAfterID *int64             `json:"nextAfterId"`
}

// TaskPackageEnvelope matches upstream TaskPackageSigner.Envelope.
type TaskPackageEnvelope struct {
	Issuer       string `json:"issuer"`
	SignatureRef string `json:"signatureRef"`
	ExpiresAt    string `json:"expiresAt"`
}

// TaskPackageSignatureRecord captures the complete Ed25519 signature metadata for a built task package.
type TaskPackageSignatureRecord struct {
	PackageID          string `json:"packageId"`
	OssRef             string `json:"ossRef"`
	MD5                string `json:"md5"`
	ArchiveSha256      string `json:"archiveSha256"`
	SizeBytes          int64  `json:"sizeBytes"`
	Issuer             string `json:"issuer"`
	SignatureRef       string `json:"signatureRef"`
	ExpiresAt          string `json:"expiresAt"`
	Signature          string `json:"signature"`
	SignatureAlgorithm string `json:"signatureAlgorithm"`
	PublicKeyBase64    string `json:"publicKeyBase64"`
}

// TaskPackageSigner signs task package digests using an Ed25519 keypair with X.509 SPKI DER public key encoding.
type TaskPackageSigner struct {
	privateKey   ed25519.PrivateKey
	publicKey    ed25519.PublicKey
	pkixDER      []byte
	signatureRef string
}

// NewTaskPackageSigner generates a process-scoped Ed25519 signer compatible with Java `KeyPairGenerator.getInstance("Ed25519")`.
func NewTaskPackageSigner() (*TaskPackageSigner, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(der)
	return &TaskPackageSigner{
		privateKey:   priv,
		publicKey:    pub,
		pkixDER:      der,
		signatureRef: "sha256:" + hex.EncodeToString(sum[:]),
	}, nil
}

func (s *TaskPackageSigner) Envelope(expiresAt time.Time) TaskPackageEnvelope {
	return TaskPackageEnvelope{
		Issuer:       TaskPackageIssuer,
		SignatureRef: s.signatureRef,
		ExpiresAt:    expiresAt.UTC().Format(time.RFC3339),
	}
}

func (s *TaskPackageSigner) PublicKeyBase64() string {
	return base64.StdEncoding.EncodeToString(s.pkixDER)
}

func taskPackageSigningPayload(env TaskPackageEnvelope, packageID, archiveSha256 string) []byte {
	norm := strings.ToLower(strings.TrimSpace(archiveSha256))
	if !strings.HasPrefix(norm, "sha256:") {
		norm = "sha256:" + norm
	}
	payload := fmt.Sprintf(
		"autowonder.taskPackage.signature.v1\n%s\n%s\n%s\n%s\n%s\n",
		env.Issuer, env.SignatureRef, env.ExpiresAt, packageID, norm,
	)
	return []byte(payload)
}

func (s *TaskPackageSigner) Sign(env TaskPackageEnvelope, packageID, archiveSha256 string) string {
	sig := ed25519.Sign(s.privateKey, taskPackageSigningPayload(env, packageID, archiveSha256))
	return base64.StdEncoding.EncodeToString(sig)
}

// VerifyTaskPackageSignature verifies an Ed25519 task package signature produced by TaskPackageSigner.
func VerifyTaskPackageSignature(publicKeyBase64 string, env TaskPackageEnvelope, packageID, archiveSha256, signatureBase64 string) (bool, error) {
	der, err := base64.StdEncoding.DecodeString(publicKeyBase64)
	if err != nil {
		return false, err
	}
	parsedPub, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return false, err
	}
	edPub, ok := parsedPub.(ed25519.PublicKey)
	if !ok {
		return false, fmt.Errorf("public key is not Ed25519")
	}
	sig, err := base64.StdEncoding.DecodeString(signatureBase64)
	if err != nil {
		return false, err
	}
	return ed25519.Verify(edPub, taskPackageSigningPayload(env, packageID, archiveSha256), sig), nil
}

// LookupTaskPackageSignature retrieves the cached signature record for a built dispatch package from `d.KV`.
func LookupTaskPackageSignature(d *app.Deps, dispatchID int64) (*TaskPackageSignatureRecord, bool) {
	if d == nil || d.KV == nil {
		return nil, false
	}
	raw, ok := d.KV.Get("aw:taskpkg:sig:" + strconv.FormatInt(dispatchID, 10))
	if !ok || strings.TrimSpace(raw) == "" {
		return nil, false
	}
	var rec TaskPackageSignatureRecord
	if json.Unmarshal([]byte(raw), &rec) != nil {
		return nil, false
	}
	return &rec, true
}

// TaskPackager assembles, signs, uploads, and presigns `.zip` execution capsules for `d.BuildTaskPackage`.
type TaskPackager struct {
	deps   *app.Deps
	signer *TaskPackageSigner
}

func NewTaskPackager(d *app.Deps, signer *TaskPackageSigner) *TaskPackager {
	return &TaskPackager{deps: d, signer: signer}
}

type pkgSkillRow struct {
	ID            int64
	Type          string
	Name          string
	InstallSpec   sql.NullString
	Description   sql.NullString
	SourceType    string
	PackageOssRef sql.NullString
}

type pkgCommentRow struct {
	ID         int64
	AuthorType string
	AuthorRef  int64
	ContentMd  string
	GmtCreate  string
}

func safeCapabilityArchivePath(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" || strings.ContainsRune(raw, 0) {
		return "", fmt.Errorf("unsafe capability archive path")
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "\\") || strings.Contains(raw, "\\") {
		return "", fmt.Errorf("unsafe capability archive path: %q", raw)
	}
	if len(raw) >= 2 && ((raw[0] >= 'A' && raw[0] <= 'Z') || (raw[0] >= 'a' && raw[0] <= 'z')) && raw[1] == ':' {
		return "", fmt.Errorf("unsafe capability archive path: %q", raw)
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("unsafe capability archive path: %q", raw)
		}
	}
	return raw, nil
}

func safeCapabilityDirName(name string, id int64) string {
	trimmed := strings.TrimSpace(name)
	if reSafeCapName.MatchString(trimmed) {
		return trimmed
	}
	return fmt.Sprintf("capability-%d", id)
}

func extractAndValidateHookArchive(
	zw *zip.Writer,
	archive []byte,
	baseDir string,
	fileDigests map[string]string,
	capName string,
) (string, map[string]any, error) {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return "", nil, fmt.Errorf("hook package is invalid: %w", err)
	}
	if len(zr.File) > maxCapabilityEntries {
		return "", nil, fmt.Errorf("hook package has too many entries")
	}
	var expanded int64
	files := 0
	var hookYAMLBytes []byte
	hasDescriptor := false
	hookDigests := make(map[string]string)

	for _, f := range zr.File {
		rawName := f.Name
		if f.FileInfo().IsDir() {
			rawName = strings.TrimSuffix(rawName, "/")
			if rawName == "" {
				continue
			}
			if _, pErr := safeCapabilityArchivePath(rawName); pErr != nil {
				return "", nil, pErr
			}
			continue
		}
		cleanName, pErr := safeCapabilityArchivePath(rawName)
		if pErr != nil {
			return "", nil, pErr
		}
		files++
		rc, oErr := f.Open()
		if oErr != nil {
			return "", nil, oErr
		}
		data, rErr := io.ReadAll(io.LimitReader(rc, maxCapabilityExpanded-expanded+1))
		_ = rc.Close()
		if rErr != nil {
			return "", nil, rErr
		}
		expanded += int64(len(data))
		if expanded > maxCapabilityExpanded {
			return "", nil, fmt.Errorf("hook package is too large (exceeds 50MB limit)")
		}
		if cleanName == "hook.yaml" {
			hasDescriptor = true
			hookYAMLBytes = data
		}
		digest := sha256HexBytes(data)
		hookDigests[cleanName] = digest
		if wErr := writeZipEntryBytes(zw, baseDir+"/"+cleanName, data, fileDigests); wErr != nil {
			return "", nil, wErr
		}
	}
	if files == 0 || !hasDescriptor {
		return "", nil, fmt.Errorf("hook package must contain root hook.yaml: %s", capName)
	}
	var parsedDesc map[string]any
	if err := yaml.Unmarshal(hookYAMLBytes, &parsedDesc); err != nil || len(parsedDesc) == 0 {
		return "", nil, fmt.Errorf("hook descriptor hook.yaml is invalid YAML: %s", capName)
	}

	keys := make([]string, 0, len(hookDigests))
	for k := range hookDigests {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write([]byte{0})
		h.Write([]byte(hookDigests[k]))
		h.Write([]byte{'\n'})
	}
	treeDigest := "sha256:" + hex.EncodeToString(h.Sum(nil))
	return treeDigest, parsedDesc, nil
}

func extractCapabilityZip(
	zw *zip.Writer,
	archive []byte,
	baseDir string,
	mirrorSkillsDir string,
	fileDigests map[string]string,
	requireSkillMD bool,
	capName string,
) error {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return fmt.Errorf("capability package is invalid: %w", err)
	}
	if len(zr.File) > maxCapabilityEntries {
		return fmt.Errorf("capability package has too many entries")
	}
	var expanded int64
	files := 0
	hasSkillMD := false
	for _, f := range zr.File {
		rawName := f.Name
		if f.FileInfo().IsDir() {
			rawName = strings.TrimSuffix(rawName, "/")
			if rawName == "" {
				continue
			}
			if _, pErr := safeCapabilityArchivePath(rawName); pErr != nil {
				return pErr
			}
			continue
		}
		cleanName, pErr := safeCapabilityArchivePath(rawName)
		if pErr != nil {
			return pErr
		}
		files++
		rc, oErr := f.Open()
		if oErr != nil {
			return oErr
		}
		data, rErr := io.ReadAll(io.LimitReader(rc, maxCapabilityExpanded-expanded+1))
		_ = rc.Close()
		if rErr != nil {
			return rErr
		}
		expanded += int64(len(data))
		if expanded > maxCapabilityExpanded {
			return fmt.Errorf("capability package is too large (exceeds 50MB limit)")
		}
		if cleanName == "SKILL.md" {
			hasSkillMD = true
		}
		if wErr := writeZipEntryBytes(zw, baseDir+"/"+cleanName, data, fileDigests); wErr != nil {
			return wErr
		}
		if mirrorSkillsDir != "" {
			if wErr := writeZipEntryBytes(zw, mirrorSkillsDir+"/"+cleanName, data, fileDigests); wErr != nil {
				return wErr
			}
		}
	}
	if files == 0 || (requireSkillMD && !hasSkillMD) {
		if requireSkillMD {
			return fmt.Errorf("skill package must contain root SKILL.md: %s", capName)
		}
		return fmt.Errorf("plugin package is empty: %s", capName)
	}
	return nil
}

func computeCapabilityTreeDigest(fileDigests map[string]string) string {
	keys := make([]string, 0)
	for k := range fileDigests {
		if k == "skills.json" || k == "hooks.json" || strings.HasPrefix(k, "capabilities/") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write([]byte{0})
		h.Write([]byte(fileDigests[k]))
		h.Write([]byte{'\n'})
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func writeZipEntryBytes(zw *zip.Writer, path string, data []byte, digests map[string]string) error {
	hdr := &zip.FileHeader{
		Name:   path,
		Method: zip.Deflate,
	}
	hdr.Modified = time.Now().UTC()
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	if _, err := w.Write(data); err != nil {
		return err
	}
	if digests != nil {
		digests[path] = sha256HexBytes(data)
	}
	return nil
}

func writeZipEntryJSON(zw *zip.Writer, path string, payload any, digests map[string]string) error {
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	return writeZipEntryBytes(zw, path, b, digests)
}

// BuildTaskPackage implements `app.Deps.BuildTaskPackage`, assembling an Ed25519-signed `.zip` capsule in `d.Storage`.
func (tp *TaskPackager) BuildTaskPackage(
	ctx context.Context,
	tenantID, workitemID, dispatchID, agentID int64,
	attempt int,
	sourceType string,
) (ossRef, downloadURL, md5Hex, sha256Hex string, sizeBytes int64, err error) {
	d := tp.deps
	if d == nil || d.Store == nil || d.Storage == nil {
		return "", "", "", "", 0, fmt.Errorf("task packager dependencies uninitialized")
	}
	if attempt <= 0 {
		attempt = 1
	}
	srcType := strings.ToUpper(strings.TrimSpace(sourceType))
	if srcType == "" {
		srcType = "WORKITEM"
	}

	// 1. Resolve dispatch context if row exists
	var (
		dispSdlcStepID sql.NullInt64
		dispExecutorID sql.NullInt64
		dispIdempKey   sql.NullString
		dispSourceDisp sql.NullInt64
	)
	_ = d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT sdlc_step_id, executor_id, idempotency_key, delivery_source_dispatch_id
		 FROM dispatch WHERE id = ? AND tenant_id = ?`,
		dispatchID, tenantID,
	).Scan(&dispSdlcStepID, &dispExecutorID, &dispIdempKey, &dispSourceDisp)

	// 2. Resolve subject (WORKITEM or SCHEDULED_TASK_RUN)
	var (
		workType       = "TASK"
		workTitle      string
		workContentMd  string
		templateID     sql.NullInt64
		statusNodeID   sql.NullInt64
		sdlcID         sql.NullInt64
		currentStepID  sql.NullInt64
		priority       int
		tagsJSON       sql.NullString
		schedTaskID    int64
	)
	if srcType == "SCHEDULED_TASK_RUN" {
		workType = "SCHEDULED_TASK_RUN"
		var taskName, instrMD string
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT r.scheduled_task_id, r.sdlc_id, r.current_step_id, t.name, t.instruction_md
			 FROM scheduled_task_run r JOIN scheduled_task t ON t.id = r.scheduled_task_id
			 WHERE r.workspace_id = ? AND r.id = ?`,
			tenantID, workitemID,
		).Scan(&schedTaskID, &sdlcID, &currentStepID, &taskName, &instrMD)
		workTitle = taskName
		workContentMd = instrMD
	} else {
		wi, lErr := loadActiveWorkitem(ctx, d, workitemID)
		if lErr != nil || wi == nil || wi.TenantID != tenantID {
			return "", "", "", "", 0, fmt.Errorf("workitem %d not found in workspace %d", workitemID, tenantID)
		}
		workType = wi.WorkType
		workTitle = wi.Title
		workContentMd = wi.ContentMd.String
		templateID = wi.TemplateID
		statusNodeID = wi.StatusNodeID
		sdlcID = wi.SdlcID
		currentStepID = wi.CurrentStepID
		priority = wi.Priority
		tagsJSON = wi.Tags
	}
	if dispSdlcStepID.Valid {
		currentStepID = dispSdlcStepID
	}

	// 3. Resolve Agent & online/editing AgentVersion
	var (
		agentName       string
		onlineVerID     sql.NullInt64
		editingVerID    sql.NullInt64
		agentVerID      int64
		roleName        sql.NullString
		roleCode        sql.NullString
		bizBackground   sql.NullString
		responsibilities sql.NullString
		verSdlcID       sql.NullInt64
		rawIdentityJSON sql.NullString
	)
	if err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT name, online_version_id, editing_version_id FROM agent WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
		agentID, tenantID,
	).Scan(&agentName, &onlineVerID, &editingVerID); err != nil {
		return "", "", "", "", 0, fmt.Errorf("agent %d not found: %w", agentID, err)
	}
	if onlineVerID.Valid {
		agentVerID = onlineVerID.Int64
	} else if editingVerID.Valid {
		agentVerID = editingVerID.Int64
	}
	if agentVerID > 0 {
		_ = d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT role_name, role_code, business_background, responsibilities, sdlc_id, identity_json
			 FROM agent_version WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
			agentVerID, tenantID,
		).Scan(&roleName, &roleCode, &bizBackground, &responsibilities, &verSdlcID, &rawIdentityJSON)
	}
	if !sdlcID.Valid && verSdlcID.Valid {
		sdlcID = verSdlcID
	}

	identityObj := map[string]any{
		"agentId":            agentID,
		"agentVersionId":     agentVerID,
		"name":               agentName,
		"roleCode":           roleCode.String,
		"roleName":           roleName.String,
		"businessBackground": bizBackground.String,
		"responsibilities":   responsibilities.String,
	}
	if rawIdentityJSON.Valid && strings.TrimSpace(rawIdentityJSON.String) != "" {
		var parsedID map[string]any
		if json.Unmarshal([]byte(rawIdentityJSON.String), &parsedID) == nil && len(parsedID) > 0 {
			for k, v := range parsedID {
				identityObj[k] = v
			}
		}
	}

	// 4. Resolve Repos & Policy
	reposList := make([]map[string]any, 0)
	repoIDSet := make(map[int64]bool)
	allowCommit := false
	allowPush := false
	allowNetwork := true
	if agentVerID > 0 {
		rRows, rErr := d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT r.id, r.name, r.url, r.default_branch, r.description, p.perm_level, p.allowed_branch_patterns
			 FROM agent_repo_perm p
			 JOIN repo r ON r.id = p.repo_id AND r.is_deleted = 0
			 WHERE p.tenant_id = ? AND p.agent_version_id = ?
			 ORDER BY r.id ASC`,
			tenantID, agentVerID,
		)
		if rErr == nil {
			for rRows.Next() {
				var rid int64
				var rName, rURL, perm string
				var defBranch, desc, patterns sql.NullString
				if rRows.Scan(&rid, &rName, &rURL, &defBranch, &desc, &perm, &patterns) == nil {
					repoIDSet[rid] = true
					isWrite := strings.EqualFold(perm, "WRITE")
					if isWrite {
						allowCommit = true
						allowPush = true
					}
					branch := "main"
					if defBranch.Valid && strings.TrimSpace(defBranch.String) != "" {
						branch = strings.TrimSpace(defBranch.String)
					}
					var branchAllowlist any
					if patterns.Valid && strings.TrimSpace(patterns.String) != "" {
						_ = json.Unmarshal([]byte(patterns.String), &branchAllowlist)
					}
					reposList = append(reposList, map[string]any{
						"id":                    rid,
						"name":                  rName,
						"url":                   rURL,
						"defaultBranch":         branch,
						"description":           desc.String,
						"permLevel":             strings.ToUpper(perm),
						"allowCommit":           isWrite,
						"allowPush":             isWrite,
						"allowNetwork":          true,
						"allowedBranchPatterns": branchAllowlist,
					})
				}
			}
			rRows.Close()
		}
	}

	var repoRelations []map[string]any
	if len(repoIDSet) > 0 {
		relRows, relErr := d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT from_repo_id, to_repo_id, relation_type, description FROM repo_relation WHERE tenant_id = ? AND is_deleted = 0 ORDER BY id ASC`,
			tenantID,
		)
		if relErr == nil {
			for relRows.Next() {
				var fromID, toID int64
				var relType string
				var desc sql.NullString
				if relRows.Scan(&fromID, &toID, &relType, &desc) == nil {
					if repoIDSet[fromID] || repoIDSet[toID] {
						repoRelations = append(repoRelations, map[string]any{
							"fromRepoId":   fromID,
							"toRepoId":     toID,
							"relationType": relType,
							"description":  desc.String,
						})
					}
				}
			}
			relRows.Close()
		}
	}

	// 5. Resolve SDLC & steps
	sdlcObj := map[string]any{}
	stageTimingEnabled := false
	if sdlcID.Valid && sdlcID.Int64 > 0 {
		var sName string
		var sDesc, sWorkType sql.NullString
		var entryStep sql.NullInt64
		var stageTiming int
		if d.Store.Conn(ctx).QueryRowContext(
			ctx,
			`SELECT name, description, work_type, entry_step_id, stage_timing_enabled FROM sdlc WHERE id = ? AND tenant_id = ? AND is_deleted = 0`,
			sdlcID.Int64, tenantID,
		).Scan(&sName, &sDesc, &sWorkType, &entryStep, &stageTiming) == nil {
			stageTimingEnabled = stageTiming == 1
			steps := make([]map[string]any, 0)
			stRows, stErr := d.Store.Conn(ctx).QueryContext(
				ctx,
				`SELECT id, step_order, name, kind, instruction_md, checklist_json, gate_policy_json, required, timeout_seconds, retry_budget
				 FROM sdlc_step WHERE tenant_id = ? AND sdlc_id = ? AND is_deleted = 0 AND step_order >= 0
				 ORDER BY step_order ASC, id ASC`,
				tenantID, sdlcID.Int64,
			)
			if stErr == nil {
				for stRows.Next() {
					var stID int64
					var stOrder, reqFlag int
					var stName string
					var kind, instr, checklist, gate sql.NullString
					var timeoutS, retryB sql.NullInt64
					if stRows.Scan(&stID, &stOrder, &stName, &kind, &instr, &checklist, &gate, &reqFlag, &timeoutS, &retryB) == nil {
						steps = append(steps, map[string]any{
							"id":             stID,
							"stepOrder":      stOrder,
							"name":           stName,
							"kind":           kind.String,
							"instructionMd":  instr.String,
							"required":       reqFlag == 1,
							"timeoutSeconds": nullIntPtr(timeoutS),
							"retryBudget":    nullIntPtr(retryB),
						})
					}
				}
				stRows.Close()
			}
			sdlcObj = map[string]any{
				"id":                 sdlcID.Int64,
				"name":               sName,
				"description":        sDesc.String,
				"workType":           sWorkType.String,
				"entryStepId":        nullInt64Ptr(entryStep),
				"currentStepId":      nullInt64Ptr(currentStepID),
				"stageTimingEnabled": stageTimingEnabled,
				"steps":              steps,
			}
		}
	}

	// 6. Resolve Roster (teammates in same squad + human workspace members)
	teammateAgents := make([]map[string]any, 0)
	seenRosterAgents := make(map[int64]bool)
	sqRows, sqErr := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT DISTINCT sm2.agent_id
		 FROM squad_member sm1
		 JOIN squad_member sm2 ON sm2.tenant_id = sm1.tenant_id AND sm2.squad_id = sm1.squad_id
		 JOIN squad s ON s.id = sm1.squad_id AND s.is_deleted = 0 AND s.status = 0
		 WHERE sm1.tenant_id = ? AND sm1.agent_id = ? ORDER BY sm2.agent_id ASC`,
		tenantID, agentID,
	)
	if sqErr == nil {
		for sqRows.Next() {
			var mateID int64
			if sqRows.Scan(&mateID) == nil && !seenRosterAgents[mateID] {
				seenRosterAgents[mateID] = true
				var mName string
				var mOnlineVer sql.NullInt64
				if d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT name, online_version_id FROM agent WHERE id = ? AND is_deleted = 0`, mateID).Scan(&mName, &mOnlineVer) == nil {
					var mRoleCode, mRoleName, mResp sql.NullString
					if mOnlineVer.Valid {
						_ = d.Store.Conn(ctx).QueryRowContext(ctx, `SELECT role_code, role_name, responsibilities FROM agent_version WHERE id = ?`, mOnlineVer.Int64).Scan(&mRoleCode, &mRoleName, &mResp)
					}
					teammateAgents = append(teammateAgents, map[string]any{
						"agentId":          mateID,
						"name":             mName,
						"roleCode":         mRoleCode.String,
						"roleName":         mRoleName.String,
						"responsibilities": mResp.String,
						"isSelf":           mateID == agentID,
					})
				}
			}
		}
		sqRows.Close()
	}
	rosterHumans := make([]map[string]any, 0)
	hRows, hErr := d.Store.Conn(ctx).QueryContext(
		ctx,
		`SELECT u.id, u.username, u.nickname FROM org_member m JOIN user u ON u.id = m.user_id AND u.is_deleted = 0
		 WHERE m.tenant_id = ? AND m.status = 0 AND m.is_deleted = 0 ORDER BY m.id ASC LIMIT 100`,
		tenantID,
	)
	if hErr == nil {
		for hRows.Next() {
			var uid int64
			var uname string
			var unick sql.NullString
			if hRows.Scan(&uid, &uname, &unick) == nil {
				disp := uname
				if unick.Valid && strings.TrimSpace(unick.String) != "" {
					disp = strings.TrimSpace(unick.String)
				}
				rosterHumans = append(rosterHumans, map[string]any{
					"userId":      uid,
					"username":    uname,
					"displayName": disp,
				})
			}
		}
		hRows.Close()
	}
	rosterObj := map[string]any{
		"agents": teammateAgents,
		"humans": rosterHumans,
	}

	// 7. Resolve Skills / Capabilities / MCP / Hooks
	var skillRows []pkgSkillRow
	if agentVerID > 0 {
		skRows, skErr := d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT s.id, s.type, s.name, s.install_spec, s.description, s.source_type, s.package_oss_ref
			 FROM agent_skill ask
			 JOIN skill s ON s.id = ask.skill_id AND s.is_deleted = 0
			 WHERE ask.tenant_id = ? AND ask.agent_version_id = ?
			 ORDER BY s.id ASC`,
			tenantID, agentVerID,
		)
		if skErr == nil {
			for skRows.Next() {
				var sr pkgSkillRow
				if skRows.Scan(&sr.ID, &sr.Type, &sr.Name, &sr.InstallSpec, &sr.Description, &sr.SourceType, &sr.PackageOssRef) == nil {
					skillRows = append(skillRows, sr)
				}
			}
			skRows.Close()
		}
	}

	// 8. Resolve Memories
	memories := make(map[string]string)
	if agentVerID > 0 {
		memRows, memErr := d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT m.id, m.title, m.content_md
			 FROM agent_memory_ref amr
			 JOIN memory m ON m.id = amr.memory_id AND m.is_deleted = 0
			 WHERE amr.tenant_id = ? AND amr.agent_version_id = ?
			 ORDER BY m.id ASC`,
			tenantID, agentVerID,
		)
		if memErr == nil {
			for memRows.Next() {
				var mid int64
				var mTitle string
				var mContent sql.NullString
				if memRows.Scan(&mid, &mTitle, &mContent) == nil {
					memories[strconv.FormatInt(mid, 10)] = "# " + mTitle + "\n\n" + mContent.String
				}
			}
			memRows.Close()
		}
	}

	// 9. Resolve Clarification, Comments, Workitem Status, Requirement Documents, and Frozen PRD
	var clarificationMD string
	var comments []pkgCommentRow
	workitemStatusObj := map[string]any{}
	var reqDocs []*artifactRow
	var frozenPrd *FrozenPrdPackage

	if srcType == "WORKITEM" {
		cVO := loadClarificationVO(ctx, d, tenantID, workitemID)
		if cVO.ContentMd != nil {
			clarificationMD = *cVO.ContentMd
		}
		cRows, cErr := d.Store.Conn(ctx).QueryContext(
			ctx,
			`SELECT id, author_type, author_ref, content_md, gmt_create
			 FROM workitem_comment WHERE tenant_id = ? AND source_type = 'WORKITEM' AND workitem_id = ?
			 ORDER BY id ASC`,
			tenantID, workitemID,
		)
		if cErr == nil {
			for cRows.Next() {
				var cr pkgCommentRow
				var cmd sql.NullString
				if cRows.Scan(&cr.ID, &cr.AuthorType, &cr.AuthorRef, &cmd, &cr.GmtCreate) == nil {
					cr.ContentMd = cmd.String
					comments = append(comments, cr)
				}
			}
			cRows.Close()
		}
		if templateID.Valid {
			nodes := make([]map[string]any, 0)
			nRows, nErr := d.Store.Conn(ctx).QueryContext(
				ctx,
				`SELECT id, code, name, category FROM status_node WHERE tenant_id = ? AND template_id = ? ORDER BY sort ASC, id ASC`,
				tenantID, templateID.Int64,
			)
			if nErr == nil {
				for nRows.Next() {
					var nid int64
					var nCode, nName, nCat string
					if nRows.Scan(&nid, &nCode, &nName, &nCat) == nil {
						nodes = append(nodes, map[string]any{
							"id":       nid,
							"code":     nCode,
							"name":     nName,
							"category": nCat,
							"current":  statusNodeID.Valid && statusNodeID.Int64 == nid,
						})
					}
				}
				nRows.Close()
			}
			workitemStatusObj = map[string]any{
				"templateId":        templateID.Int64,
				"currentStatusId":   nullInt64Ptr(statusNodeID),
				"availableStatuses": nodes,
			}
		}
		reqDocs, _ = listRequirementDocsByOwner(ctx, d, tenantID, "WORKITEM", workitemID)
		var prdErr error
		frozenPrd, prdErr = FreezePrdDeliveryForDispatch(ctx, d, tenantID, workitemID, dispatchID)
		if prdErr != nil {
			return "", "", "", "", 0, prdErr
		}
	} else if srcType == "SCHEDULED_TASK_RUN" && schedTaskID > 0 {
		reqDocs, _ = listRequirementDocsByOwner(ctx, d, tenantID, "SCHEDULED_TASK", schedTaskID)
	}

	// 10. Assemble ZIP archive in memory
	packageID := fmt.Sprintf("pkg_%d", dispatchID)
	var env *TaskPackageEnvelope
	if tp.signer != nil {
		e := tp.signer.Envelope(time.Now().UTC().Add(24 * time.Hour))
		env = &e
	}

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	fileDigests := make(map[string]string)

	// 10a. Teammates files
	teammatesManifest := make([]map[string]any, 0, len(teammateAgents))
	for _, tm := range teammateAgents {
		aid := tm["agentId"].(int64)
		if aid == agentID {
			continue
		}
		tmPath := fmt.Sprintf("teammates/agent-%d.md", aid)
		tmMD := fmt.Sprintf("# %s (%s)\n\n%s\n", tm["name"], tm["roleCode"], tm["responsibilities"])
		if err := writeZipEntryBytes(zw, tmPath, []byte(tmMD), fileDigests); err != nil {
			return "", "", "", "", 0, err
		}
		teammatesManifest = append(teammatesManifest, map[string]any{
			"agentId":  aid,
			"name":     tm["name"],
			"roleCode": tm["roleCode"],
			"roleName": tm["roleName"],
			"path":     tmPath,
		})
	}

	// 10b. Requirement documents (`requirements/<filename>`)
	reqDocManifest := make([]map[string]any, 0, len(reqDocs))
	for _, doc := range reqDocs {
		if !doc.OssRef.Valid {
			continue
		}
		docBytes, gErr := d.Storage.Get(doc.OssRef.String)
		if gErr != nil {
			return "", "", "", "", 0, fmt.Errorf("requirement document %d missing from storage: %w", doc.ID, gErr)
		}
		fname := strings.TrimPrefix(doc.Name, requirementDocPrefix)
		zPath := "requirements/" + fname
		if err := writeZipEntryBytes(zw, zPath, docBytes, fileDigests); err != nil {
			return "", "", "", "", 0, err
		}
		reqDocManifest = append(reqDocManifest, map[string]any{
			"artifactId": doc.ID,
			"name":       fname,
			"path":       zPath,
			"size":       len(docBytes),
			"sha256":     fileDigests[zPath],
		})
	}

	// 10c. Frozen PRD design (`design/...`)
	var prdDesignFilesManifest []map[string]any
	if frozenPrd != nil {
		designEntries := []struct {
			path string
			data []byte
		}{
			{"design/prd.html", frozenPrd.RenderedHTML},
			{"design/prd.json", frozenPrd.DesignJSON},
			{"design/requirements.json", frozenPrd.RequirementsJSON},
			{"design/target-project.json", frozenPrd.TargetProjectJSON},
			{"design/acceptance-contract.md", frozenPrd.AcceptanceContract},
		}
		for _, de := range designEntries {
			if err := writeZipEntryBytes(zw, de.path, de.data, fileDigests); err != nil {
				return "", "", "", "", 0, err
			}
			prdDesignFilesManifest = append(prdDesignFilesManifest, map[string]any{
				"path":   de.path,
				"size":   len(de.data),
				"sha256": fileDigests[de.path],
			})
		}
	}

	// 10d. Workitem JSON + Markdown + Status
	workitemJSONObj := map[string]any{
		"id":         workitemID,
		"tenantId":   tenantID,
		"sourceType": srcType,
		"workType":   workType,
		"title":      workTitle,
		"contentMd":  workContentMd,
		"priority":   priority,
		"tags":       parseTagsSlice(tagsJSON),
	}
	if err := writeZipEntryJSON(zw, "workitem.json", workitemJSONObj, fileDigests); err != nil {
		return "", "", "", "", 0, err
	}
	if err := writeZipEntryBytes(zw, "workitem.md", []byte(workTitle+"\n\n"+workContentMd), fileDigests); err != nil {
		return "", "", "", "", 0, err
	}
	if len(workitemStatusObj) > 0 {
		if err := writeZipEntryJSON(zw, "workitem-status.json", workitemStatusObj, fileDigests); err != nil {
			return "", "", "", "", 0, err
		}
	}
	if strings.TrimSpace(clarificationMD) != "" {
		if err := writeZipEntryBytes(zw, "clarification.md", []byte(clarificationMD), fileDigests); err != nil {
			return "", "", "", "", 0, err
		}
	}

	// 10e. Comments (`comments.json`, `comments.md`, `context/comments-index.json`, `context/comments/<id>.md`)
	commentsJSONList := make([]map[string]any, 0, len(comments))
	var commentsMDSB strings.Builder
	var commentIndexPath string
	indexEntries := make([]map[string]any, 0, len(comments))
	for _, c := range comments {
		cFmtTime := formatDBTime(c.GmtCreate)
		commentsJSONList = append(commentsJSONList, map[string]any{
			"id":         c.ID,
			"authorType": c.AuthorType,
			"authorRef":  c.AuthorRef,
			"contentMd":  c.ContentMd,
			"gmtCreate":  cFmtTime,
		})
		commentsMDSB.WriteString(fmt.Sprintf("### [%s:%d] (%s)\n%s\n\n", c.AuthorType, c.AuthorRef, cFmtTime, c.ContentMd))
		cPath := fmt.Sprintf("context/comments/%d.md", c.ID)
		cBytes := []byte(c.ContentMd)
		if err := writeZipEntryBytes(zw, cPath, cBytes, fileDigests); err != nil {
			return "", "", "", "", 0, err
		}
		indexEntries = append(indexEntries, map[string]any{
			"id":         strconv.FormatInt(c.ID, 10),
			"authorType": c.AuthorType,
			"authorRef":  strconv.FormatInt(c.AuthorRef, 10),
			"path":       cPath,
			"sha256":     fileDigests[cPath],
			"sizeBytes":  len(cBytes),
			"createdAt":  cFmtTime,
		})
	}
	if err := writeZipEntryJSON(zw, "comments.json", map[string]any{"comments": commentsJSONList}, fileDigests); err != nil {
		return "", "", "", "", 0, err
	}
	if len(comments) > 0 {
		if err := writeZipEntryBytes(zw, "comments.md", []byte(commentsMDSB.String()), fileDigests); err != nil {
			return "", "", "", "", 0, err
		}
		commentIndexPath = "context/comments-index.json"
		if err := writeZipEntryJSON(zw, commentIndexPath, map[string]any{
			"schemaVersion": "autowonder.commentIndex.v1",
			"comments":      indexEntries,
		}, fileDigests); err != nil {
			return "", "", "", "", 0, err
		}
	}

	// 10f. Identity, Repos, Policy, SDLC, Roster
	if err := writeZipEntryJSON(zw, "identity.json", identityObj, fileDigests); err != nil {
		return "", "", "", "", 0, err
	}
	if err := writeZipEntryJSON(zw, "repos.json", map[string]any{"repos": reposList}, fileDigests); err != nil {
		return "", "", "", "", 0, err
	}
	if len(repoRelations) > 0 {
		if err := writeZipEntryJSON(zw, "repo-map.json", map[string]any{"relations": repoRelations}, fileDigests); err != nil {
			return "", "", "", "", 0, err
		}
	}
	policyObj := map[string]any{
		"allowCommit":  allowCommit,
		"allowPush":    allowPush,
		"allowNetwork": allowNetwork,
	}
	if stageTimingEnabled {
		policyObj["stageTimingEnabled"] = true
	}
	if err := writeZipEntryJSON(zw, "policy.json", policyObj, fileDigests); err != nil {
		return "", "", "", "", 0, err
	}
	if err := writeZipEntryJSON(zw, "sdlc.json", sdlcObj, fileDigests); err != nil {
		return "", "", "", "", 0, err
	}
	if err := writeZipEntryJSON(zw, "roster.json", rosterObj, fileDigests); err != nil {
		return "", "", "", "", 0, err
	}

	// 10g. Capabilities (`skills.json`, `mcp.json`, `hooks.json`, `skills/<name>/...`, `capabilities/...`)
	mcpURL := strings.TrimRight(effectivePublicBaseURL(ctx, d), "/") + "/api/mcp"
	mcpServers := map[string]any{
		"autowonder": map[string]any{
			"type": "http",
			"url":  mcpURL,
		},
	}
	skillsManifestList := make([]map[string]any, 0, len(skillRows))
	hooksManifestList := make([]map[string]any, 0)

	for _, sr := range skillRows {
		capType := strings.ToUpper(strings.TrimSpace(sr.Type))
		capName := safeCapabilityDirName(sr.Name, sr.ID)
		var specMap map[string]any
		if sr.InstallSpec.Valid && strings.TrimSpace(sr.InstallSpec.String) != "" {
			_ = json.Unmarshal([]byte(sr.InstallSpec.String), &specMap)
		}

		switch capType {
		case "MCP":
			cfg := map[string]any{}
			if specMap != nil {
				for k, v := range specMap {
					cfg[k] = v
				}
			}
			mcpServers[capName] = cfg
			skillsManifestList = append(skillsManifestList, map[string]any{
				"id":          sr.ID,
				"name":        capName,
				"type":        "MCP",
				"description": sr.Description.String,
				"config":      cfg,
			})

		case "HOOK":
			if !sr.PackageOssRef.Valid || strings.TrimSpace(sr.PackageOssRef.String) == "" {
				return "", "", "", "", 0, fmt.Errorf("hook package is unavailable: %s", capName)
			}
			archive, gErr := d.Storage.Get(sr.PackageOssRef.String)
			if gErr != nil {
				return "", "", "", "", 0, fmt.Errorf("hook package is unavailable: %s: %w", capName, gErr)
			}
			baseDir := "capabilities/hooks/" + capName
			hookDigest, hookDesc, hErr := extractAndValidateHookArchive(zw, archive, baseDir, fileDigests, capName)
			if hErr != nil {
				return "", "", "", "", 0, hErr
			}
			hookItem := map[string]any{
				"id":          sr.ID,
				"name":        capName,
				"path":        baseDir,
				"digest":      hookDigest,
				"trigger":     hookDesc["trigger"],
				"description": sr.Description.String,
			}
			hooksManifestList = append(hooksManifestList, hookItem)
			skillsManifestList = append(skillsManifestList, map[string]any{
				"id":          sr.ID,
				"name":        capName,
				"type":        "HOOK",
				"path":        baseDir,
				"digest":      hookDigest,
				"description": sr.Description.String,
			})

		case "PLUGIN":
			baseDir := "capabilities/plugins/" + capName
			if sr.PackageOssRef.Valid && strings.TrimSpace(sr.PackageOssRef.String) != "" {
				archive, gErr := d.Storage.Get(sr.PackageOssRef.String)
				if gErr != nil {
					return "", "", "", "", 0, fmt.Errorf("plugin package unavailable: %s: %w", capName, gErr)
				}
				if exErr := extractCapabilityZip(zw, archive, baseDir, "", fileDigests, false, capName); exErr != nil {
					return "", "", "", "", 0, exErr
				}
			}
			skillsManifestList = append(skillsManifestList, map[string]any{
				"id":          sr.ID,
				"name":        capName,
				"type":        "PLUGIN",
				"path":        baseDir,
				"description": sr.Description.String,
				"config":      specMap,
			})

		default: // SKILLS
			baseDir := "capabilities/skills/" + capName
			mirrorDir := "skills/" + capName
			if sr.PackageOssRef.Valid && strings.TrimSpace(sr.PackageOssRef.String) != "" {
				archive, gErr := d.Storage.Get(sr.PackageOssRef.String)
				if gErr != nil {
					return "", "", "", "", 0, fmt.Errorf("skill package unavailable: %s: %w", capName, gErr)
				}
				if exErr := extractCapabilityZip(zw, archive, baseDir, mirrorDir, fileDigests, true, capName); exErr != nil {
					return "", "", "", "", 0, exErr
				}
			} else {
				instr := sr.Description.String
				if specMap != nil {
					if ins, ok := specMap["instructions"].(string); ok && strings.TrimSpace(ins) != "" {
						instr = ins
					}
				}
				md := fmt.Sprintf("---\nname: %q\ndescription: %q\n---\n\n# %s\n\n%s\n", capName, sr.Description.String, capName, instr)
				mdBytes := []byte(md)
				if err := writeZipEntryBytes(zw, baseDir+"/SKILL.md", mdBytes, fileDigests); err != nil {
					return "", "", "", "", 0, err
				}
				if err := writeZipEntryBytes(zw, mirrorDir+"/SKILL.md", mdBytes, fileDigests); err != nil {
					return "", "", "", "", 0, err
				}
			}
			skillsManifestList = append(skillsManifestList, map[string]any{
				"id":          sr.ID,
				"name":        capName,
				"type":        "SKILLS",
				"path":        baseDir,
				"skillPath":   mirrorDir + "/SKILL.md",
				"description": sr.Description.String,
			})
		}
	}

	if err := writeZipEntryJSON(zw, "mcp.json", map[string]any{"mcpServers": mcpServers}, fileDigests); err != nil {
		return "", "", "", "", 0, err
	}
	if err := writeZipEntryJSON(zw, "skills.json", map[string]any{
		"skills":     skillsManifestList,
		"mcpServers": mcpServers,
	}, fileDigests); err != nil {
		return "", "", "", "", 0, err
	}
	if len(hooksManifestList) > 0 {
		if err := writeZipEntryJSON(zw, "hooks.json", map[string]any{
			"schemaVersion": "autowonder.hooks.v1",
			"hooks":         hooksManifestList,
		}, fileDigests); err != nil {
			return "", "", "", "", 0, err
		}
	}

	// 10h. Memories (`memory/<id>.md`)
	if len(memories) > 0 {
		memKeys := make([]string, 0, len(memories))
		for k := range memories {
			memKeys = append(memKeys, k)
		}
		sort.Strings(memKeys)
		for _, mk := range memKeys {
			if err := writeZipEntryBytes(zw, "memory/"+mk+".md", []byte(memories[mk]), fileDigests); err != nil {
				return "", "", "", "", 0, err
			}
		}
	}

	// 10i. Manifest (`manifest.json`)
	capTreeDigest := computeCapabilityTreeDigest(fileDigests)
	manifestDigestsCopy := make(map[string]string, len(fileDigests))
	for k, v := range fileDigests {
		manifestDigestsCopy[k] = v
	}
	manifestObj := map[string]any{
		"schemaVersion":        "autoWonder.taskPackage.v1",
		"packageId":            packageID,
		"capabilityTreeDigest": capTreeDigest,
		"tenantId":             strconv.FormatInt(tenantID, 10),
		"workitemId":           strconv.FormatInt(workitemID, 10),
		"sourceType":           srcType,
		"workType":             workType,
		"dispatchId":           strconv.FormatInt(dispatchID, 10),
		"attempt":              attempt,
		"idempotencyKey":       dispIdempKey.String,
		"agentId":              strconv.FormatInt(agentID, 10),
		"agentVersionId":       strconv.FormatInt(agentVerID, 10),
		"roleCode":             roleCode.String,
		"roleName":             roleName.String,
		"createdAt":            time.Now().UTC().Format(time.RFC3339),
		"fileDigests":          manifestDigestsCopy,
		"teammates":            teammatesManifest,
		"requirementDocuments": reqDocManifest,
	}
	if sdlcID.Valid {
		manifestObj["sdlcId"] = strconv.FormatInt(sdlcID.Int64, 10)
	}
	if currentStepID.Valid {
		manifestObj["sdlcStepId"] = strconv.FormatInt(currentStepID.Int64, 10)
	}
	if dispExecutorID.Valid {
		manifestObj["executorId"] = strconv.FormatInt(dispExecutorID.Int64, 10)
	}
	if dispSourceDisp.Valid {
		manifestObj["sourceDispatchId"] = strconv.FormatInt(dispSourceDisp.Int64, 10)
	}
	if commentIndexPath != "" {
		manifestObj["commentIndex"] = commentIndexPath
	}
	if frozenPrd != nil {
		manifestObj["design"] = map[string]any{
			"designId":        frozenPrd.DesignID,
			"designVersionId": frozenPrd.DesignVersionID,
			"versionNo":       frozenPrd.VersionNo,
			"designSha256":    frozenPrd.DesignSha256,
			"htmlSha256":      frozenPrd.HTMLSha256,
		}
		manifestObj["designFiles"] = prdDesignFilesManifest
	}
	if env != nil && tp.signer != nil {
		manifestObj["issuer"] = env.Issuer
		manifestObj["signatureRef"] = env.SignatureRef
		manifestObj["expiresAt"] = env.ExpiresAt
		manifestObj["signatureAlgorithm"] = TaskPackageAlgorithm
		manifestObj["publicKeyBase64"] = tp.signer.PublicKeyBase64()
	}

	if err := writeZipEntryJSON(zw, "manifest.json", manifestObj, fileDigests); err != nil {
		return "", "", "", "", 0, err
	}
	if err := zw.Close(); err != nil {
		return "", "", "", "", 0, err
	}

	// 11. Upload ZIP to storage, sign archive SHA-256, update dispatch row, cache signature, presign GET URL
	zipBytes := zipBuf.Bytes()
	storageKey := fmt.Sprintf("%d/%d/%d.zip", tenantID, workitemID, dispatchID)
	stored, err := d.Storage.Put(taskPkgBucketOf(d), storageKey, zipBytes)
	if err != nil {
		return "", "", "", "", 0, err
	}
	presignedURL, err := d.Storage.PresignGet(stored.OssRef, taskPkgDownloadTTLSecs)
	if err != nil {
		return "", "", "", "", 0, err
	}

	_, _ = d.Store.Conn(ctx).ExecContext(
		ctx,
		`UPDATE dispatch SET package_oss_ref = ?, gmt_modified = CURRENT_TIMESTAMP WHERE id = ? AND tenant_id = ?`,
		stored.OssRef, dispatchID, tenantID,
	)

	if env != nil && tp.signer != nil && d.KV != nil {
		sig := tp.signer.Sign(*env, packageID, stored.SHA256)
		rec := TaskPackageSignatureRecord{
			PackageID:          packageID,
			OssRef:             stored.OssRef,
			MD5:                stored.MD5,
			ArchiveSha256:      stored.SHA256,
			SizeBytes:          stored.Size,
			Issuer:             env.Issuer,
			SignatureRef:       env.SignatureRef,
			ExpiresAt:          env.ExpiresAt,
			Signature:          sig,
			SignatureAlgorithm: TaskPackageAlgorithm,
			PublicKeyBase64:    tp.signer.PublicKeyBase64(),
		}
		if b, mErr := json.Marshal(rec); mErr == nil {
			d.KV.Set("aw:taskpkg:sig:"+strconv.FormatInt(dispatchID, 10), string(b), 24*time.Hour)
		}
	}

	return stored.OssRef, presignedURL, stored.MD5, stored.SHA256, stored.Size, nil
}

func parseJSONValueAny(raw string) any {
	var v any
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return raw
	}
	return v
}

func jsonValuesEqual(rawA, rawB string) bool {
	va := parseJSONValueAny(rawA)
	vb := parseJSONValueAny(rawB)
	return reflect.DeepEqual(va, vb)
}

func loadTaskDataRecordVO(ctx context.Context, d *app.Deps, workspaceID int64, namespace, key string) (*TaskDataRecordVO, error) {
	var (
		id      int64
		ns, rk  string
		ownerID int64
		valJSON string
		ver     int
		gmtC    string
		gmtM    string
	)
	err := d.Store.Conn(ctx).QueryRowContext(
		ctx,
		`SELECT id, namespace, record_key, owner_workitem_id, value_json, version, gmt_create, gmt_modified
		 FROM task_data_record WHERE workspace_id = ? AND namespace = ? AND record_key = ?`,
		workspaceID, namespace, key,
	).Scan(&id, &ns, &rk, &ownerID, &valJSON, &ver, &gmtC, &gmtM)
	if err != nil {
		return nil, err
	}
	return &TaskDataRecordVO{
		ID:              id,
		Namespace:       ns,
		RecordKey:       rk,
		OwnerWorkitemID: ownerID,
		Value:           parseJSONValueAny(valJSON),
		Version:         ver,
		GmtCreate:       formatDBTime(gmtC),
		GmtModified:     formatDBTime(gmtM),
	}, nil
}

func registerTaskDataAndPackageRoutes(reg *registry.Registry, d *app.Deps, _ *TaskPackageSigner) {
	// 1. GET /api/daemon/dispatches/{dispatchId}/task-data
	reg.Handle(registry.RouteMeta{
		LedgerID: "taskdata.DaemonTaskDataController.get:GET:/api/daemon/dispatches/{dispatchId}/task-data",
		Phase:    3, Method: "GET", Path: "/api/daemon/dispatches/{dispatchId}/task-data",
	}, "/api/daemon/dispatches/{dispatchId}/task-data", func(w http.ResponseWriter, r *http.Request) {
		dispatchID, be := httpx.PathInt64(r, "dispatchId")
		if be != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		q := r.URL.Query()
		auth := AuthenticateDaemon(r.Context(), d, dispatchID, q.Get("token"))
		if !auth.Success {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		namespace := strings.TrimSpace(q.Get("namespace"))
		if !reTaskDataNamespace.MatchString(namespace) {
			result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "namespace is invalid"})
			return
		}
		key := strings.TrimSpace(q.Get("key"))
		if key != "" {
			if !reTaskDataKey.MatchString(key) {
				result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "recordKey is invalid"})
				return
			}
			vo, err := loadTaskDataRecordVO(r.Context(), d, auth.TenantID, namespace, key)
			if err == sql.ErrNoRows || vo == nil {
				result.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "record not found"})
				return
			}
			if err != nil {
				result.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal error"})
				return
			}
			result.WriteJSON(w, http.StatusOK, vo)
			return
		}

		afterID := httpx.QueryInt64Ptr(r, "afterId")
		if afterID != nil && *afterID < 0 {
			result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "afterId must not be negative"})
			return
		}
		limit := httpx.QueryInt(r, "limit", 50)
		if limit < 1 {
			limit = 1
		}
		if limit > 100 {
			limit = 100
		}
		sqlStr := `SELECT id, namespace, record_key, owner_workitem_id, value_json, version, gmt_create, gmt_modified
		           FROM task_data_record WHERE workspace_id = ? AND namespace = ?`
		args := []any{auth.TenantID, namespace}
		if afterID != nil {
			sqlStr += ` AND id > ?`
			args = append(args, *afterID)
		}
		sqlStr += ` ORDER BY id ASC LIMIT ?`
		args = append(args, limit+1)

		rows, err := d.Store.Conn(r.Context()).QueryContext(r.Context(), sqlStr, args...)
		items := make([]TaskDataRecordVO, 0)
		var nextAfter *int64
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var it TaskDataRecordVO
				var valJSON, gmtC, gmtM string
				if rows.Scan(&it.ID, &it.Namespace, &it.RecordKey, &it.OwnerWorkitemID, &valJSON, &it.Version, &gmtC, &gmtM) == nil {
					it.Value = parseJSONValueAny(valJSON)
					it.GmtCreate = formatDBTime(gmtC)
					it.GmtModified = formatDBTime(gmtM)
					items = append(items, it)
				}
			}
		}
		if len(items) > limit {
			items = items[:limit]
			na := items[len(items)-1].ID
			nextAfter = &na
		}
		result.WriteJSON(w, http.StatusOK, TaskDataPageVO{
			Items:       items,
			NextAfterID: nextAfter,
		})
	})

	// 2. PUT /api/daemon/dispatches/{dispatchId}/task-data
	reg.Handle(registry.RouteMeta{
		LedgerID: "taskdata.DaemonTaskDataController.put:PUT:/api/daemon/dispatches/{dispatchId}/task-data",
		Phase:    3, Method: "PUT", Path: "/api/daemon/dispatches/{dispatchId}/task-data",
	}, "/api/daemon/dispatches/{dispatchId}/task-data", func(w http.ResponseWriter, r *http.Request) {
		dispatchID, be := httpx.PathInt64(r, "dispatchId")
		if be != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		auth := AuthenticateDaemon(r.Context(), d, dispatchID, r.URL.Query().Get("token"))
		if !auth.Success {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if auth.SourceType != "WORKITEM" || isDaemonMutationFenced(r.Context(), d, dispatchID) {
			result.WriteJSON(w, http.StatusForbidden, map[string]any{"error": "task data is writable only by a workitem dispatch"})
			return
		}

		var body struct {
			Namespace       string          `json:"namespace"`
			Key             string          `json:"key"`
			Value           json.RawMessage `json:"value"`
			ExpectedVersion *int            `json:"expectedVersion"`
			OwnerWorkitemID *int64          `json:"ownerWorkitemId"`
		}
		if rBe := httpx.ReadJSON(r, &body); rBe != nil {
			result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
			return
		}
		if body.OwnerWorkitemID != nil && *body.OwnerWorkitemID != auth.WorkitemID {
			result.WriteJSON(w, http.StatusForbidden, map[string]any{"error": "ownerWorkitemId does not match dispatch workitem"})
			return
		}
		ns := strings.TrimSpace(body.Namespace)
		key := strings.TrimSpace(body.Key)
		if !reTaskDataNamespace.MatchString(ns) {
			result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "namespace is invalid"})
			return
		}
		if !reTaskDataKey.MatchString(key) {
			result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "recordKey is invalid"})
			return
		}
		if body.ExpectedVersion != nil && *body.ExpectedVersion < 0 {
			result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "expectedVersion must not be negative"})
			return
		}
		trimmedVal := bytes.TrimSpace(body.Value)
		if len(trimmedVal) == 0 || bytes.Equal(trimmedVal, []byte("null")) {
			result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "value is required"})
			return
		}
		if len(trimmedVal) > maxTaskDataValueBytes || !json.Valid(trimmedVal) {
			result.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "value must be valid JSON no larger than 64KB"})
			return
		}
		valStr := string(trimmedVal)

		writeConflict := func(msg string, cur *TaskDataRecordVO) {
			resp := map[string]any{"error": msg}
			if cur != nil {
				resp["currentVersion"] = cur.Version
				resp["currentOwnerWorkitemId"] = cur.OwnerWorkitemID
			}
			result.WriteJSON(w, http.StatusConflict, resp)
		}

		existing, err := loadTaskDataRecordVO(r.Context(), d, auth.TenantID, ns, key)
		if err == sql.ErrNoRows || existing == nil {
			if body.ExpectedVersion != nil && *body.ExpectedVersion != 0 {
				writeConflict("record does not exist", nil)
				return
			}
			_, insErr := d.Store.Conn(r.Context()).ExecContext(
				r.Context(),
				`INSERT INTO task_data_record (workspace_id, namespace, record_key, owner_workitem_id, value_json, version, creator_id, modifier_id)
				 VALUES (?, ?, ?, ?, ?, 1, ?, ?)`,
				auth.TenantID, ns, key, auth.WorkitemID, valStr, auth.AgentID, auth.AgentID,
			)
			if insErr != nil {
				cur, _ := loadTaskDataRecordVO(r.Context(), d, auth.TenantID, ns, key)
				writeConflict("record was created concurrently", cur)
				return
			}
			created, _ := loadTaskDataRecordVO(r.Context(), d, auth.TenantID, ns, key)
			result.WriteJSON(w, http.StatusOK, created)
			return
		}

		if existing.OwnerWorkitemID != auth.WorkitemID {
			result.WriteJSON(w, http.StatusForbidden, map[string]any{"error": "record belongs to another workitem"})
			return
		}

		var existingValRaw string
		_ = d.Store.Conn(r.Context()).QueryRowContext(
			r.Context(),
			`SELECT value_json FROM task_data_record WHERE id = ?`,
			existing.ID,
		).Scan(&existingValRaw)
		if jsonValuesEqual(existingValRaw, valStr) {
			result.WriteJSON(w, http.StatusOK, existing)
			return
		}

		if body.ExpectedVersion == nil {
			writeConflict("expectedVersion is required for an existing record", existing)
			return
		}
		if *body.ExpectedVersion != existing.Version {
			writeConflict("record version changed", existing)
			return
		}

		res, updErr := d.Store.Conn(r.Context()).ExecContext(
			r.Context(),
			`UPDATE task_data_record
			 SET value_json = ?, version = version + 1, modifier_id = ?, gmt_modified = CURRENT_TIMESTAMP
			 WHERE workspace_id = ? AND namespace = ? AND record_key = ? AND owner_workitem_id = ? AND version = ?`,
			valStr, auth.AgentID, auth.TenantID, ns, key, auth.WorkitemID, *body.ExpectedVersion,
		)
		if updErr != nil {
			cur, _ := loadTaskDataRecordVO(r.Context(), d, auth.TenantID, ns, key)
			writeConflict("record update failed", cur)
			return
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			cur, _ := loadTaskDataRecordVO(r.Context(), d, auth.TenantID, ns, key)
			writeConflict("record was updated concurrently", cur)
			return
		}
		updated, _ := loadTaskDataRecordVO(r.Context(), d, auth.TenantID, ns, key)
		result.WriteJSON(w, http.StatusOK, updated)
	})

	// 3. GET /api/daemon/dispatches/{dispatchId}/workitem-identity
	reg.Handle(registry.RouteMeta{
		LedgerID: "taskdata.DaemonWorkitemIdentityController.get:GET:/api/daemon/dispatches/{dispatchId}/workitem-identity",
		Phase:    3, Method: "GET", Path: "/api/daemon/dispatches/{dispatchId}/workitem-identity",
	}, "/api/daemon/dispatches/{dispatchId}/workitem-identity", func(w http.ResponseWriter, r *http.Request) {
		dispatchID, be := httpx.PathInt64(r, "dispatchId")
		if be != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		auth := AuthenticateDaemon(r.Context(), d, dispatchID, r.URL.Query().Get("token"))
		if !auth.Success {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if auth.SourceType != "WORKITEM" {
			result.WriteJSON(w, http.StatusConflict, map[string]any{"error": "workitem identity is unavailable for this dispatch"})
			return
		}
		rows, err := d.Store.Conn(r.Context()).QueryContext(
			r.Context(),
			`SELECT provider, external_project_id, external_workitem_id, external_url
			 FROM external_workitem_link WHERE tenant_id = ? AND workitem_id = ? ORDER BY id ASC`,
			auth.TenantID, auth.WorkitemID,
		)
		links := make([]map[string]any, 0)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var prov, projID, extWID string
				var extURL sql.NullString
				if rows.Scan(&prov, &projID, &extWID, &extURL) == nil {
					links = append(links, map[string]any{
						"provider":           prov,
						"externalProjectId":  projID,
						"externalWorkitemId": extWID,
						"externalUrl":        nullStrPtr(extURL),
					})
				}
			}
		}
		result.WriteJSON(w, http.StatusOK, map[string]any{
			"workitemId":    auth.WorkitemID,
			"externalLinks": links,
		})
	})

	// 4. POST /api/daemon/dispatches/{dispatchId}/package-url
	reg.Handle(registry.RouteMeta{
		LedgerID: "taskpackage.DaemonTaskPackageController.refresh:POST:/api/daemon/dispatches/{dispatchId}/package-url",
		Phase:    3, Method: "POST", Path: "/api/daemon/dispatches/{dispatchId}/package-url",
	}, "/api/daemon/dispatches/{dispatchId}/package-url", func(w http.ResponseWriter, r *http.Request) {
		dispatchID, be := httpx.PathInt64(r, "dispatchId")
		if be != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		auth := AuthenticateDaemon(r.Context(), d, dispatchID, r.URL.Query().Get("token"))
		if !auth.Success {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		st := strings.ToUpper(strings.TrimSpace(auth.Status))
		refreshable := st == "DISPATCHED" || st == "ACKED" || st == "RUNNING"
		if !refreshable || strings.TrimSpace(auth.PackageOssRef) == "" {
			result.WriteJSON(w, http.StatusConflict, map[string]any{"error": "package URL is not refreshable"})
			return
		}
		downloadURL, err := d.Storage.PresignGet(auth.PackageOssRef, taskPkgDownloadTTLSecs)
		if err != nil {
			result.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to presign package URL"})
			return
		}
		result.WriteJSON(w, http.StatusOK, map[string]any{
			"downloadUrl":      downloadURL,
			"expiresInSeconds": taskPkgDownloadTTLSecs,
		})
	})
}
