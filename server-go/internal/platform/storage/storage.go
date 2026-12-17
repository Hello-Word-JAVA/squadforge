package storage

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type StoredObject struct {
	Bucket string `json:"bucket"`
	Key    string `json:"key"`
	OssRef string `json:"ossRef"`
	MD5    string `json:"md5"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type ObjectStorage interface {
	Put(bucket, key string, data []byte) (StoredObject, error)
	Get(ossRef string) ([]byte, error)
	Delete(ossRef string) error
	PresignGet(ossRef string, ttlSeconds int) (string, error)
	PresignPut(bucket, key string, ttlSeconds int) (string, error)
}

// LocalSigV4Storage provides a self-contained S3 SigV4-style presigned object storage engine
// backed by a local filesystem directory, allowing zero-Docker local execution and strict 403 verification.
type LocalSigV4Storage struct {
	rootDir        string
	publicBaseURL  string
	accessKeyID    string
	secretAccessKey string
	nowFn          func() time.Time
}

func randomStorageHex(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func NewLocalSigV4Storage(rootDir, publicBaseURL, accessKeyID, secretKey string) (*LocalSigV4Storage, error) {
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		return nil, err
	}
	accessKeyID = strings.TrimSpace(accessKeyID)
	if accessKeyID == "" {
		ak, err := randomStorageHex(16)
		if err != nil {
			return nil, fmt.Errorf("generate local s3 access key: %w", err)
		}
		accessKeyID = "sflocal_" + ak
	}
	secretKey = strings.TrimSpace(secretKey)
	if secretKey == "" {
		sk, err := randomStorageHex(32)
		if err != nil {
			return nil, fmt.Errorf("generate local s3 secret key: %w", err)
		}
		secretKey = sk
	}
	return &LocalSigV4Storage{
		rootDir:         rootDir,
		publicBaseURL:   strings.TrimRight(publicBaseURL, "/"),
		accessKeyID:     accessKeyID,
		secretAccessKey: secretKey,
		nowFn:           time.Now,
	}, nil
}

func FormatOssRef(bucket, key string) string {
	return strings.Trim(bucket, "/") + "/" + strings.TrimLeft(key, "/")
}

func SplitOssRef(ossRef string) (string, string, error) {
	cleaned := strings.TrimPrefix(strings.TrimSpace(ossRef), "oss://")
	cleaned = strings.TrimPrefix(cleaned, "s3://")
	cleaned = strings.TrimLeft(cleaned, "/")
	idx := strings.IndexByte(cleaned, '/')
	if idx <= 0 || idx >= len(cleaned)-1 {
		return "", "", fmt.Errorf("invalid ossRef: %q", ossRef)
	}
	bucket := cleaned[:idx]
	key := cleaned[idx+1:]
	if strings.Contains(bucket, "..") || strings.Contains(key, "..") {
		return "", "", errors.New("path traversal rejected in ossRef")
	}
	return bucket, key, nil
}

func (s *LocalSigV4Storage) diskPath(bucket, key string) (string, error) {
	rel := filepath.FromSlash(bucket + "/" + key)
	full := filepath.Clean(filepath.Join(s.rootDir, rel))
	rootClean := filepath.Clean(s.rootDir)
	if !strings.HasPrefix(strings.ToLower(full), strings.ToLower(rootClean)+string(os.PathSeparator)) {
		return "", errors.New("storage path escapes root directory")
	}
	return full, nil
}

func (s *LocalSigV4Storage) Put(bucket, key string, data []byte) (StoredObject, error) {
	ref := FormatOssRef(bucket, key)
	b, k, err := SplitOssRef(ref)
	if err != nil {
		return StoredObject{}, err
	}
	full, err := s.diskPath(b, k)
	if err != nil {
		return StoredObject{}, err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return StoredObject{}, err
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		return StoredObject{}, err
	}
	md5Sum := md5.Sum(data)
	shaSum := sha256.Sum256(data)
	return StoredObject{
		Bucket: b,
		Key:    k,
		OssRef: ref,
		MD5:    hex.EncodeToString(md5Sum[:]),
		SHA256: hex.EncodeToString(shaSum[:]),
		Size:   int64(len(data)),
	}, nil
}

func (s *LocalSigV4Storage) Get(ossRef string) ([]byte, error) {
	b, k, err := SplitOssRef(ossRef)
	if err != nil {
		return nil, err
	}
	full, err := s.diskPath(b, k)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(full)
}

func (s *LocalSigV4Storage) Delete(ossRef string) error {
	b, k, err := SplitOssRef(ossRef)
	if err != nil {
		return err
	}
	full, err := s.diskPath(b, k)
	if err != nil {
		return err
	}
	if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (s *LocalSigV4Storage) PresignGet(ossRef string, ttlSeconds int) (string, error) {
	b, k, err := SplitOssRef(ossRef)
	if err != nil {
		return "", err
	}
	return s.presign("GET", b, k, ttlSeconds), nil
}

func (s *LocalSigV4Storage) PresignPut(bucket, key string, ttlSeconds int) (string, error) {
	ref := FormatOssRef(bucket, key)
	b, k, err := SplitOssRef(ref)
	if err != nil {
		return "", err
	}
	return s.presign("PUT", b, k, ttlSeconds), nil
}

func (s *LocalSigV4Storage) presign(method, bucket, key string, ttlSeconds int) string {
	if ttlSeconds <= 0 {
		ttlSeconds = 600
	}
	now := s.nowFn().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateScope := now.Format("20060102")
	cred := fmt.Sprintf("%s/%s/us-east-1/s3/aws4_request", s.accessKeyID, dateScope)
	expStr := strconv.Itoa(ttlSeconds)
	objPath := "/s3/" + bucket + "/" + key

	sig := s.computeSig(method, objPath, amzDate, expStr, cred)
	q := url.Values{}
	q.Set("X-Amz-Algorithm", "AWS4-HMAC-SHA256")
	q.Set("X-Amz-Credential", cred)
	q.Set("X-Amz-Date", amzDate)
	q.Set("X-Amz-Expires", expStr)
	q.Set("X-Amz-SignedHeaders", "host")
	q.Set("X-Amz-Signature", sig)
	return s.publicBaseURL + objPath + "?" + q.Encode()
}

func (s *LocalSigV4Storage) computeSig(method, objPath, amzDate, expires, cred string) string {
	mac := hmac.New(sha256.New, []byte(s.secretAccessKey))
	_, _ = fmt.Fprintf(mac, "%s\n%s\n%s\n%s\n%s", method, objPath, amzDate, expires, cred)
	return hex.EncodeToString(mac.Sum(nil))
}

// ServeHTTP handles `/s3/{bucket}/{key...}`, enforcing `X-Amz-Signature` and expiry (returning HTTP 403 on missing/invalid/expired signatures).
func (s *LocalSigV4Storage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sig := q.Get("X-Amz-Signature")
	amzDate := q.Get("X-Amz-Date")
	expiresStr := q.Get("X-Amz-Expires")
	cred := q.Get("X-Amz-Credential")
	if sig == "" || amzDate == "" || expiresStr == "" || cred == "" {
		http.Error(w, "AccessDenied: missing presigned signature", http.StatusForbidden)
		return
	}
	credParts := strings.SplitN(cred, "/", 2)
	if len(credParts) < 2 || subtle.ConstantTimeCompare([]byte(credParts[0]), []byte(s.accessKeyID)) != 1 {
		http.Error(w, "AccessDenied: invalid credential access key", http.StatusForbidden)
		return
	}
	expected := s.computeSig(r.Method, r.URL.Path, amzDate, expiresStr, cred)
	if !hmac.Equal([]byte(strings.ToLower(sig)), []byte(expected)) {
		http.Error(w, "AccessDenied: signature mismatch", http.StatusForbidden)
		return
	}
	issuedAt, err := time.Parse("20060102T150405Z", amzDate)
	if err != nil {
		http.Error(w, "AccessDenied: malformed date", http.StatusForbidden)
		return
	}
	ttl, err := strconv.Atoi(expiresStr)
	if err != nil || ttl <= 0 || s.nowFn().UTC().After(issuedAt.Add(time.Duration(ttl)*time.Second)) {
		http.Error(w, "AccessDenied: URL expired", http.StatusForbidden)
		return
	}

	trimmed := strings.TrimPrefix(r.URL.Path, "/s3/")
	bucket, key, err := SplitOssRef(trimmed)
	if err != nil {
		http.Error(w, "InvalidObjectPath", http.StatusBadRequest)
		return
	}

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		data, err := s.Get(FormatOssRef(bucket, key))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				http.NotFound(w, r)
				return
			}
			http.Error(w, "InternalError", http.StatusInternalServerError)
			return
		}
		md5Sum := md5.Sum(data)
		w.Header().Set("ETag", `"`+hex.EncodeToString(md5Sum[:])+`"`)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(data)
		}
	case http.MethodPut:
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 250*1024*1024))
		if err != nil {
			http.Error(w, "PayloadTooLarge", http.StatusRequestEntityTooLarge)
			return
		}
		stored, err := s.Put(bucket, key, body)
		if err != nil {
			http.Error(w, "WriteFailed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("ETag", `"`+stored.MD5+`"`)
		w.WriteHeader(http.StatusOK)
	default:
		http.Error(w, "MethodNotAllowed", http.StatusMethodNotAllowed)
	}
}
