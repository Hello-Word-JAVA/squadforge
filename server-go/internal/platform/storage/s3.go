package storage

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const emptyBodySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

type S3Config struct {
	Endpoint        string
	PublicEndpoint  string
	Region          string
	AccessKeyID     string
	SecretAccessKey string
	HTTPClient      *http.Client
	NowFn           func() time.Time
}

// S3SigV4Storage implements ObjectStorage against any S3-compatible service (RustFS, MinIO, AWS S3, Aliyun OSS)
// using standard RFC AWS4-HMAC-SHA256 path-style requests and presigned URLs.
type S3SigV4Storage struct {
	endpoint        *url.URL
	publicEndpoint  *url.URL
	region          string
	accessKeyID     string
	secretAccessKey string
	client          *http.Client
	nowFn           func() time.Time

	bucketMu       sync.Mutex
	ensuredBuckets map[string]bool
}

func NewS3SigV4Storage(cfg S3Config) (*S3SigV4Storage, error) {
	epRaw := strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	if epRaw == "" {
		return nil, errors.New("s3 endpoint is required")
	}
	epURL, err := url.Parse(epRaw)
	if err != nil || epURL.Scheme == "" || epURL.Host == "" {
		return nil, fmt.Errorf("invalid s3 endpoint %q", cfg.Endpoint)
	}
	pubRaw := strings.TrimRight(strings.TrimSpace(cfg.PublicEndpoint), "/")
	if pubRaw == "" {
		pubRaw = epRaw
	}
	pubURL, err := url.Parse(pubRaw)
	if err != nil || pubURL.Scheme == "" || pubURL.Host == "" {
		return nil, fmt.Errorf("invalid s3 public endpoint %q", cfg.PublicEndpoint)
	}
	ak := strings.TrimSpace(cfg.AccessKeyID)
	sk := strings.TrimSpace(cfg.SecretAccessKey)
	if ak == "" || sk == "" {
		return nil, errors.New("s3 accessKeyId and secretAccessKey are required")
	}
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = "us-east-1"
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 60 * time.Second}
	}
	nowFn := cfg.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	return &S3SigV4Storage{
		endpoint:        epURL,
		publicEndpoint:  pubURL,
		region:          region,
		accessKeyID:     ak,
		secretAccessKey: sk,
		client:          hc,
		nowFn:           nowFn,
		ensuredBuckets:  make(map[string]bool),
	}, nil
}

// Ping verifies network reachability and SigV4 credential acceptance against the S3 endpoint.
func (s *S3SigV4Storage) Ping(ctx context.Context) error {
	req, err := s.newSignedRequest(ctx, http.MethodGet, "/", nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return fmt.Errorf("s3 ping returned HTTP %d", resp.StatusCode)
}

func (s *S3SigV4Storage) ensureBucket(ctx context.Context, bucket string) error {
	s.bucketMu.Lock()
	if s.ensuredBuckets[bucket] {
		s.bucketMu.Unlock()
		return nil
	}
	s.bucketMu.Unlock()

	escapedPath := "/" + s3EscapeSegment(bucket)
	headReq, err := s.newSignedRequest(ctx, http.MethodHead, escapedPath, nil)
	if err != nil {
		return err
	}
	headResp, err := s.client.Do(headReq)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, headResp.Body)
	_ = headResp.Body.Close()

	if headResp.StatusCode == http.StatusNotFound {
		putReq, err := s.newSignedRequest(ctx, http.MethodPut, escapedPath, nil)
		if err != nil {
			return err
		}
		putResp, err := s.client.Do(putReq)
		if err != nil {
			return err
		}
		bodyBytes, _ := io.ReadAll(io.LimitReader(putResp.Body, 4096))
		_ = putResp.Body.Close()
		// 200 OK / 201 Created / 409 BucketAlreadyOwnedByYou are all success states
		if putResp.StatusCode != http.StatusOK && putResp.StatusCode != http.StatusCreated && putResp.StatusCode != http.StatusConflict {
			return fmt.Errorf("s3 create bucket %q failed (HTTP %d): %s", bucket, putResp.StatusCode, strings.TrimSpace(string(bodyBytes)))
		}
	} else if headResp.StatusCode >= 400 {
		return fmt.Errorf("s3 head bucket %q failed (HTTP %d)", bucket, headResp.StatusCode)
	}

	s.bucketMu.Lock()
	s.ensuredBuckets[bucket] = true
	s.bucketMu.Unlock()
	return nil
}

func (s *S3SigV4Storage) Put(bucket, key string, data []byte) (StoredObject, error) {
	ref := FormatOssRef(bucket, key)
	b, k, err := SplitOssRef(ref)
	if err != nil {
		return StoredObject{}, err
	}
	ctx := context.Background()
	if err := s.ensureBucket(ctx, b); err != nil {
		return StoredObject{}, err
	}
	objPath := s3ObjectCanonicalPath(b, k)
	req, err := s.newSignedRequest(ctx, http.MethodPut, objPath, data)
	if err != nil {
		return StoredObject{}, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return StoredObject{}, err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return StoredObject{}, fmt.Errorf("s3 put %s failed (HTTP %d): %s", ref, resp.StatusCode, strings.TrimSpace(string(respBody)))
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

func (s *S3SigV4Storage) Get(ossRef string) ([]byte, error) {
	b, k, err := SplitOssRef(ossRef)
	if err != nil {
		return nil, err
	}
	req, err := s.newSignedRequest(context.Background(), http.MethodGet, s3ObjectCanonicalPath(b, k), nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, os.ErrNotExist
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("s3 get %s failed (HTTP %d): %s", ossRef, resp.StatusCode, strings.TrimSpace(string(errBody)))
	}
	return io.ReadAll(resp.Body)
}

func (s *S3SigV4Storage) Delete(ossRef string) error {
	b, k, err := SplitOssRef(ossRef)
	if err != nil {
		return err
	}
	req, err := s.newSignedRequest(context.Background(), http.MethodDelete, s3ObjectCanonicalPath(b, k), nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode == http.StatusNotFound || (resp.StatusCode >= 200 && resp.StatusCode < 300) {
		return nil
	}
	return fmt.Errorf("s3 delete %s failed (HTTP %d)", ossRef, resp.StatusCode)
}

func (s *S3SigV4Storage) PresignGet(ossRef string, ttlSeconds int) (string, error) {
	b, k, err := SplitOssRef(ossRef)
	if err != nil {
		return "", err
	}
	return s.presignQuery(http.MethodGet, b, k, ttlSeconds), nil
}

func (s *S3SigV4Storage) PresignPut(bucket, key string, ttlSeconds int) (string, error) {
	ref := FormatOssRef(bucket, key)
	b, k, err := SplitOssRef(ref)
	if err != nil {
		return "", err
	}
	_ = s.ensureBucket(context.Background(), b)
	return s.presignQuery(http.MethodPut, b, k, ttlSeconds), nil
}

func (s *S3SigV4Storage) newSignedRequest(ctx context.Context, method, canonicalEscapedPath string, body []byte) (*http.Request, error) {
	now := s.nowFn().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	payloadHash := emptyBodySHA256
	if len(body) > 0 {
		sum := sha256.Sum256(body)
		payloadHash = hex.EncodeToString(sum[:])
	}

	basePath := strings.TrimRight(s.endpoint.EscapedPath(), "/")
	fullEscapedPath := basePath + canonicalEscapedPath
	targetURL := s.endpoint.Scheme + "://" + s.endpoint.Host + fullEscapedPath

	var bodyReader io.Reader
	if len(body) > 0 {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return nil, err
	}
	if len(body) > 0 {
		req.ContentLength = int64(len(body))
	}
	req.Host = s.endpoint.Host
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	canonicalHeaders := fmt.Sprintf("host:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\n", strings.ToLower(s.endpoint.Host), payloadHash, amzDate)
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"
	canonicalReq := strings.Join([]string{
		method,
		fullEscapedPath,
		"",
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")

	scope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, s.region)
	sig := computeAWSV4Signature(s.secretAccessKey, dateStamp, s.region, "s3", amzDate, scope, canonicalReq)
	authHeader := fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		s.accessKeyID, scope, signedHeaders, sig,
	)
	req.Header.Set("Authorization", authHeader)
	return req, nil
}

func (s *S3SigV4Storage) presignQuery(method, bucket, key string, ttlSeconds int) string {
	if ttlSeconds <= 0 {
		ttlSeconds = 600
	}
	if ttlSeconds > 604800 {
		ttlSeconds = 604800
	}
	now := s.nowFn().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	scope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, s.region)
	cred := s.accessKeyID + "/" + scope
	expStr := strconv.Itoa(ttlSeconds)

	basePath := strings.TrimRight(s.publicEndpoint.EscapedPath(), "/")
	fullEscapedPath := basePath + s3ObjectCanonicalPath(bucket, key)

	params := map[string]string{
		"X-Amz-Algorithm":     "AWS4-HMAC-SHA256",
		"X-Amz-Credential":    cred,
		"X-Amz-Date":          amzDate,
		"X-Amz-Expires":       expStr,
		"X-Amz-SignedHeaders": "host",
	}
	canonicalQS := canonicalQueryString(params)
	canonicalHeaders := fmt.Sprintf("host:%s\n", strings.ToLower(s.publicEndpoint.Host))
	canonicalReq := strings.Join([]string{
		method,
		fullEscapedPath,
		canonicalQS,
		canonicalHeaders,
		"host",
		"UNSIGNED-PAYLOAD",
	}, "\n")

	sig := computeAWSV4Signature(s.secretAccessKey, dateStamp, s.region, "s3", amzDate, scope, canonicalReq)
	return s.publicEndpoint.Scheme + "://" + s.publicEndpoint.Host + fullEscapedPath + "?" + canonicalQS + "&X-Amz-Signature=" + sig
}

// VerifySigV4Request validates either header-based or query-string presigned AWS4-HMAC-SHA256 S3 requests.
func VerifySigV4Request(r *http.Request, region, accessKeyID, secretAccessKey string, now time.Time) error {
	escapedPath := r.URL.EscapedPath()
	if escapedPath == "" {
		escapedPath = "/"
	}
	host := strings.ToLower(r.Host)
	q := r.URL.Query()
	if q.Get("X-Amz-Signature") != "" {
		gotSig := strings.ToLower(q.Get("X-Amz-Signature"))
		amzDate := q.Get("X-Amz-Date")
		expStr := q.Get("X-Amz-Expires")
		cred := q.Get("X-Amz-Credential")
		if amzDate == "" || expStr == "" || cred == "" || q.Get("X-Amz-Algorithm") != "AWS4-HMAC-SHA256" {
			return errors.New("missing presigned query parameters")
		}
		issuedAt, err := time.Parse("20060102T150405Z", amzDate)
		if err != nil {
			return errors.New("invalid X-Amz-Date")
		}
		ttl, err := strconv.Atoi(expStr)
		if err != nil || ttl <= 0 || now.UTC().After(issuedAt.Add(time.Duration(ttl)*time.Second)) {
			return errors.New("presigned URL expired")
		}
		dateStamp := amzDate[:8]
		scope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, region)
		if cred != accessKeyID+"/"+scope {
			return errors.New("credential scope mismatch")
		}
		params := make(map[string]string, len(q))
		for k, vals := range q {
			if k == "X-Amz-Signature" || len(vals) == 0 {
				continue
			}
			params[k] = vals[0]
		}
		canonicalReq := strings.Join([]string{
			r.Method,
			escapedPath,
			canonicalQueryString(params),
			"host:" + host + "\n",
			"host",
			"UNSIGNED-PAYLOAD",
		}, "\n")
		wantSig := computeAWSV4Signature(secretAccessKey, dateStamp, region, "s3", amzDate, scope, canonicalReq)
		if !hmac.Equal([]byte(gotSig), []byte(wantSig)) {
			return errors.New("presigned signature mismatch")
		}
		return nil
	}

	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 ") {
		return errors.New("missing AWS4-HMAC-SHA256 Authorization header")
	}
	amzDate := r.Header.Get("X-Amz-Date")
	payloadHash := r.Header.Get("X-Amz-Content-Sha256")
	if len(amzDate) < 8 || payloadHash == "" {
		return errors.New("missing X-Amz-Date or X-Amz-Content-Sha256")
	}
	dateStamp := amzDate[:8]
	scope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, region)
	wantPrefix := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature=", accessKeyID, scope)
	if !strings.HasPrefix(auth, wantPrefix) {
		return errors.New("authorization credential/header scope mismatch")
	}
	gotSig := strings.ToLower(strings.TrimPrefix(auth, wantPrefix))
	canonicalHeaders := fmt.Sprintf("host:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\n", host, payloadHash, amzDate)
	canonicalReq := strings.Join([]string{
		r.Method,
		escapedPath,
		"",
		canonicalHeaders,
		"host;x-amz-content-sha256;x-amz-date",
		payloadHash,
	}, "\n")
	wantSig := computeAWSV4Signature(secretAccessKey, dateStamp, region, "s3", amzDate, scope, canonicalReq)
	if !hmac.Equal([]byte(gotSig), []byte(wantSig)) {
		return errors.New("authorization signature mismatch")
	}
	return nil
}

func computeAWSV4Signature(secretKey, dateStamp, region, service, amzDate, scope, canonicalRequest string) string {
	crSum := sha256.Sum256([]byte(canonicalRequest))
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		hex.EncodeToString(crSum[:]),
	}, "\n")
	kDate := hmacSHA256([]byte("AWS4"+secretKey), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, service)
	kSigning := hmacSHA256(kService, "aws4_request")
	sig := hmacSHA256(kSigning, stringToSign)
	return hex.EncodeToString(sig)
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(data))
	return mac.Sum(nil)
}

func s3ObjectCanonicalPath(bucket, key string) string {
	parts := strings.Split(key, "/")
	escaped := make([]string, 0, len(parts)+1)
	escaped = append(escaped, s3EscapeSegment(bucket))
	for _, p := range parts {
		escaped = append(escaped, s3EscapeSegment(p))
	}
	return "/" + strings.Join(escaped, "/")
}

func canonicalQueryString(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, s3EscapeSegment(k)+"="+s3EscapeSegment(params[k]))
	}
	return strings.Join(pairs, "&")
}

// s3EscapeSegment applies strict RFC 3986 percent-encoding required by AWS Signature Version 4.
func s3EscapeSegment(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
