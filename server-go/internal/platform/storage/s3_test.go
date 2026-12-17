package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func startMockSigV4S3Server(t *testing.T, region, ak, sk string) *httptest.Server {
	t.Helper()
	var mu sync.RWMutex
	buckets := make(map[string]map[string][]byte)

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := VerifySigV4Request(r, region, ak, sk, time.Now().UTC()); err != nil {
			http.Error(w, "SignatureDoesNotMatch: "+err.Error(), http.StatusForbidden)
			return
		}
		trimmed := strings.TrimPrefix(r.URL.Path, "/")
		if trimmed == "" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("<ListAllMyBucketsResult/>"))
			return
		}
		parts := strings.SplitN(trimmed, "/", 2)
		bucket := parts[0]
		if len(parts) == 1 {
			switch r.Method {
			case http.MethodHead:
				mu.RLock()
				_, exists := buckets[bucket]
				mu.RUnlock()
				if !exists {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				w.WriteHeader(http.StatusOK)
			case http.MethodPut:
				mu.Lock()
				if buckets[bucket] == nil {
					buckets[bucket] = make(map[string][]byte)
				}
				mu.Unlock()
				w.WriteHeader(http.StatusOK)
			default:
				w.WriteHeader(http.StatusMethodNotAllowed)
			}
			return
		}
		key := parts[1]
		switch r.Method {
		case http.MethodPut:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			if buckets[bucket] == nil {
				buckets[bucket] = make(map[string][]byte)
			}
			buckets[bucket][key] = body
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			mu.RLock()
			bMap := buckets[bucket]
			var data []byte
			var ok bool
			if bMap != nil {
				data, ok = bMap[key]
			}
			mu.RUnlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		case http.MethodDelete:
			mu.Lock()
			if buckets[bucket] != nil {
				delete(buckets[bucket], key)
			}
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
}

func TestS3SigV4DualNodeAndContainerReplacementByteParity(t *testing.T) {
	const (
		region = "us-east-1"
		ak     = "rustfs-prod-ak"
		sk     = "rustfs-prod-secret-key-32-bytes!"
	)
	s3Srv := startMockSigV4S3Server(t, region, ak, sk)
	defer s3Srv.Close()

	nodeA, err := NewS3SigV4Storage(S3Config{
		Endpoint:        s3Srv.URL,
		PublicEndpoint:  s3Srv.URL,
		Region:          region,
		AccessKeyID:     ak,
		SecretAccessKey: sk,
	})
	if err != nil {
		t.Fatalf("init nodeA s3: %v", err)
	}
	if err := nodeA.Ping(context.Background()); err != nil {
		t.Fatalf("nodeA ping failed: %v", err)
	}

	payload := []byte("# Deliverable Architecture Report\nVerified across cluster nodes & container replacement.\n")
	wantSum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(wantSum[:])

	stored, err := nodeA.Put("autowonder-artifacts", "tenant-1/dispatch-88/report v1.md", payload)
	if err != nil {
		t.Fatalf("nodeA Put failed: %v", err)
	}
	if stored.SHA256 != wantSHA || stored.Size != int64(len(payload)) {
		t.Fatalf("stored metadata mismatch: %+v", stored)
	}

	// Peer instance nodeB reads directly from shared S3 storage
	nodeB, err := NewS3SigV4Storage(S3Config{
		Endpoint:        s3Srv.URL,
		PublicEndpoint:  s3Srv.URL,
		Region:          region,
		AccessKeyID:     ak,
		SecretAccessKey: sk,
	})
	if err != nil {
		t.Fatalf("init nodeB s3: %v", err)
	}
	readByB, err := nodeB.Get(stored.OssRef)
	if err != nil {
		t.Fatalf("nodeB Get failed: %v", err)
	}
	if !bytes.Equal(readByB, payload) {
		t.Fatalf("nodeB byte mismatch: got %q", string(readByB))
	}

	// Simulate app container replacement: discard nodeA & nodeB, boot brand-new nodeC, download via PresignGet
	nodeA = nil
	nodeB = nil
	nodeC, err := NewS3SigV4Storage(S3Config{
		Endpoint:        s3Srv.URL,
		PublicEndpoint:  s3Srv.URL,
		Region:          region,
		AccessKeyID:     ak,
		SecretAccessKey: sk,
	})
	if err != nil {
		t.Fatalf("init replacement nodeC s3: %v", err)
	}

	presignedGet, err := nodeC.PresignGet(stored.OssRef, 300)
	if err != nil {
		t.Fatalf("PresignGet failed: %v", err)
	}
	dlResp, err := http.Get(presignedGet)
	if err != nil {
		t.Fatalf("HTTP GET presigned URL: %v", err)
	}
	dlBytes, _ := io.ReadAll(dlResp.Body)
	_ = dlResp.Body.Close()
	if dlResp.StatusCode != http.StatusOK || !bytes.Equal(dlBytes, payload) {
		t.Fatalf("presigned download after container replacement failed: status=%d len=%d", dlResp.StatusCode, len(dlBytes))
	}

	// Tampering with signature must return HTTP 403 Forbidden
	tampered := presignedGet[:len(presignedGet)-2] + "ff"
	badResp, err := http.Get(tampered)
	if err != nil {
		t.Fatalf("HTTP GET tampered URL: %v", err)
	}
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected HTTP 403 on tampered presigned URL, got %d", badResp.StatusCode)
	}
}
