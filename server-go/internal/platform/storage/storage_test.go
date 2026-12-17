package storage

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLocalSigV4PresignAndUnsigned403(t *testing.T) {
	dir := t.TempDir()
	var srv *httptest.Server
	st, err := NewLocalSigV4Storage(dir, "http://placeholder", "ak-test", "sk-test")
	if err != nil {
		t.Fatalf("new storage: %v", err)
	}
	srv = httptest.NewServer(st)
	defer srv.Close()
	st.publicBaseURL = srv.URL

	payload := []byte("# AutoWonder Markdown Attachment\nHello Rust & Go!")
	obj, err := st.Put("autowonder-local", "1001/5001/readme.md", payload)
	if err != nil {
		t.Fatalf("put: %v", err)
	}

	signedURL, err := st.PresignGet(obj.OssRef, 600)
	if err != nil {
		t.Fatalf("presign: %v", err)
	}
	if !strings.Contains(signedURL, "X-Amz-Signature=") {
		t.Fatalf("expected X-Amz-Signature in URL: %s", signedURL)
	}

	resp, err := http.Get(signedURL)
	if err != nil {
		t.Fatalf("GET signed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on signed URL, got %d", resp.StatusCode)
	}
	got, _ := io.ReadAll(resp.Body)
	if !bytes.Equal(got, payload) {
		t.Fatalf("downloaded payload mismatch")
	}

	// Accessing the exact same object without signature MUST return HTTP 403 (local-deploy-quickstart.md §3)
	unsignedURL := strings.Split(signedURL, "?")[0]
	resp403, err := http.Get(unsignedURL)
	if err != nil {
		t.Fatalf("GET unsigned: %v", err)
	}
	defer resp403.Body.Close()
	if resp403.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on unsigned object access, got %d", resp403.StatusCode)
	}

	// Security regression (C2): empty-credential LocalSigV4Storage generates random keys per instance
	// and rejects forged presigned URLs computed with legacy hardcoded `autowonder-local-secret` or mismatched AK!
	autoSt, err := NewLocalSigV4Storage(t.TempDir(), srv.URL, "", "")
	if err != nil {
		t.Fatalf("new random storage: %v", err)
	}
	autoSrv := httptest.NewServer(autoSt)
	defer autoSrv.Close()
	autoSt.publicBaseURL = autoSrv.URL
	if autoSt.accessKeyID == "autowonder-local" || autoSt.secretAccessKey == "autowonder-local-secret" {
		t.Fatalf("expected non-predictable random local storage keys")
	}
	_, _ = autoSt.Put("squadforge-local", "secret/capsule.zip", []byte("secret-capsule"))
	forgedSt := &LocalSigV4Storage{
		rootDir:         autoSt.rootDir,
		publicBaseURL:   autoSrv.URL,
		accessKeyID:     "autowonder-local",
		secretAccessKey: "autowonder-local-secret",
		nowFn:           autoSt.nowFn,
	}
	forgedURL, _ := forgedSt.PresignGet("squadforge-local/secret/capsule.zip", 600)
	forgedResp, err := http.Get(forgedURL)
	if err != nil {
		t.Fatalf("GET forged: %v", err)
	}
	defer forgedResp.Body.Close()
	if forgedResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected HTTP 403 on forged legacy-secret presigned URL, got %d", forgedResp.StatusCode)
	}
}
