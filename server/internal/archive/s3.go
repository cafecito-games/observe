// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package archive

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/selfmetrics"
)

const (
	emptySHA256          = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	unsignedPayload      = "UNSIGNED-PAYLOAD"
	awsService           = "s3"
	awsAlgo              = "AWS4-HMAC-SHA256"
	DefaultPresignExpiry = 15 * time.Minute
	MaxPresignExpiry     = time.Hour
)

// PresignedURL describes a time-bounded presigned object-storage transfer URL.
type PresignedURL struct {
	URL       string
	Method    string
	ObjectKey string
	ExpiresAt time.Time
}

// Archiver uploads sealed daily partitions, coarse rollup partitions, and attachments
// to cold storage, downloads partitions for offline querying or backfill, and issues
// presigned URLs so clients transfer original debug files directly to and from object storage.
type Archiver interface {
	UploadPartition(ctx context.Context, day, dbPath string) error
	UploadAttachments(ctx context.Context, day, attachDir string) error
	UploadRollup(ctx context.Context, resolutionName, periodKey, dbPath string) error
	DownloadPartition(ctx context.Context, day, dstPath string) error
	PresignPutDebugFile(ctx context.Context, debugID string, expiry time.Duration) (PresignedURL, error)
	PresignGetDebugFile(ctx context.Context, objectKey string, expiry time.Duration) (PresignedURL, error)
}

// S3Option customizes an S3Archiver instance.
type S3Option func(*S3Archiver)

// WithHTTPClient overrides the HTTP client used by S3Archiver.
func WithHTTPClient(client *http.Client) S3Option {
	return func(archiver *S3Archiver) {
		if client != nil {
			archiver.httpClient = client
		}
	}
}

// WithClock overrides the UTC clock used for AWS Signature V4 timestamps.
func WithClock(clock func() time.Time) S3Option {
	return func(archiver *S3Archiver) {
		if clock != nil {
			archiver.now = clock
		}
	}
}

// WithVirtualHostStyle switches between path-style (default) and virtual-hosted-style bucket URLs.
func WithVirtualHostStyle(enabled bool) S3Option {
	return func(archiver *S3Archiver) {
		archiver.virtualHostStyle = enabled
	}
}

// S3Archiver implements Archiver using pure-Go AWS Signature V4 over net/http,
// compatible with Linode Object Storage (Ceph RGW) and AWS S3.
type S3Archiver struct {
	endpoint         *url.URL
	region           string
	bucket           string
	prefix           string
	accessKey        string
	secretKey        string
	virtualHostStyle bool
	httpClient       *http.Client
	now              func() time.Time

	compressDurationMs *selfmetrics.Distribution
	uploadedBytes      atomic.Int64
}

// NewS3Archiver constructs an S3Archiver from ArchiveConfig.
func NewS3Archiver(cfg config.ArchiveConfig, opts ...S3Option) (*S3Archiver, error) {
	if strings.TrimSpace(cfg.Endpoint) == "" {
		return nil, errors.New("archive endpoint is required")
	}
	if strings.TrimSpace(cfg.Bucket) == "" {
		return nil, errors.New("archive bucket is required")
	}
	if strings.TrimSpace(cfg.AccessKey) == "" || strings.TrimSpace(cfg.SecretKey) == "" {
		return nil, errors.New("archive access_key and secret_key are required")
	}

	parsed, err := url.Parse(strings.TrimRight(cfg.Endpoint, "/"))
	if err != nil {
		return nil, fmt.Errorf("parse archive endpoint %q: %w", cfg.Endpoint, err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("unsupported archive endpoint scheme %q", parsed.Scheme)
	}
	if parsed.Host == "" {
		return nil, fmt.Errorf("archive endpoint %q missing host", cfg.Endpoint)
	}

	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = "us-east-1"
	}

	archiver := &S3Archiver{
		endpoint:           parsed,
		region:             region,
		bucket:             strings.Trim(cfg.Bucket, "/"),
		prefix:             strings.Trim(cfg.Prefix, "/"),
		accessKey:          cfg.AccessKey,
		secretKey:          cfg.SecretKey,
		httpClient:         &http.Client{Timeout: 5 * time.Minute},
		now:                func() time.Time { return time.Now().UTC() },
		compressDurationMs: selfmetrics.NewDistribution(nil),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(archiver)
		}
	}
	return archiver, nil
}

// UploadPartition compresses a sealed daily SQLite database with zstd and uploads it to S3.
func (a *S3Archiver) UploadPartition(ctx context.Context, day, dbPath string) error {
	if strings.TrimSpace(day) == "" {
		return errors.New("partition day is required")
	}
	tmpFile, err := os.CreateTemp("", "observe-part-*.db.zst")
	if err != nil {
		return fmt.Errorf("create temp compressed partition: %w", err)
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer func() { _ = os.Remove(tmpPath) }()

	compressStart := time.Now()
	if err := CompressFile(dbPath, tmpPath); err != nil {
		return err
	}
	if a.compressDurationMs != nil {
		a.compressDurationMs.Observe(float64(time.Since(compressStart)) / float64(time.Millisecond))
	}

	key := a.objectKey("partitions", day+".db.zst")
	return a.putFile(ctx, key, tmpPath, "application/zstd")
}

// UploadAttachments archives a daily attachments directory as tar.zst and uploads it to S3.
// If attachDir does not exist or contains no regular files, UploadAttachments returns nil.
func (a *S3Archiver) UploadAttachments(ctx context.Context, day, attachDir string) error {
	if strings.TrimSpace(day) == "" {
		return errors.New("attachments day is required")
	}
	hasFiles, err := dirHasRegularFiles(attachDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !hasFiles {
		return nil
	}

	tmpFile, err := os.CreateTemp("", "observe-attach-*.tar.zst")
	if err != nil {
		return fmt.Errorf("create temp attachments archive: %w", err)
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer func() { _ = os.Remove(tmpPath) }()

	compressStart := time.Now()
	if err := CompressDirTarZstd(attachDir, tmpPath); err != nil {
		return err
	}
	if a.compressDurationMs != nil {
		a.compressDurationMs.Observe(float64(time.Since(compressStart)) / float64(time.Millisecond))
	}

	key := a.objectKey("attachments", day+".tar.zst")
	return a.putFile(ctx, key, tmpPath, "application/zstd")
}

// UploadRollup compresses a sealed coarse rollup SQLite database with zstd and
// uploads it to S3 under the rollups/<resolutionName>/<periodKey>.db.zst prefix.
func (a *S3Archiver) UploadRollup(ctx context.Context, resolutionName, periodKey, dbPath string) error {
	if err := validateRollupKeySegment("resolution", resolutionName); err != nil {
		return err
	}
	if err := validateRollupKeySegment("period", periodKey); err != nil {
		return err
	}

	tmpFile, err := os.CreateTemp("", "observe-rollup-*.db.zst")
	if err != nil {
		return fmt.Errorf("create temp compressed rollup: %w", err)
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer func() { _ = os.Remove(tmpPath) }()

	compressStart := time.Now()
	if err := CompressFile(dbPath, tmpPath); err != nil {
		return err
	}
	if a.compressDurationMs != nil {
		a.compressDurationMs.Observe(float64(time.Since(compressStart)) / float64(time.Millisecond))
	}

	key := a.objectKey("rollups", resolutionName, periodKey+".db.zst")
	return a.putFile(ctx, key, tmpPath, "application/zstd")
}

// DownloadPartition downloads a daily archived partition from S3 to dstPath.
// If dstPath ends with ".zst", the compressed file is written directly; otherwise it is decompressed.
func (a *S3Archiver) DownloadPartition(ctx context.Context, day, dstPath string) error {
	if strings.TrimSpace(day) == "" {
		return errors.New("partition day is required")
	}
	key := a.objectKey("partitions", day+".db.zst")
	return a.downloadObject(ctx, key, fmt.Sprintf("partition %q", day), dstPath)
}

// DownloadRollup downloads an archived coarse rollup partition from S3 to dstPath.
// If dstPath ends with ".zst", the compressed file is written directly; otherwise it is decompressed.
func (a *S3Archiver) DownloadRollup(ctx context.Context, resolutionName, periodKey, dstPath string) error {
	if err := validateRollupKeySegment("resolution", resolutionName); err != nil {
		return err
	}
	if err := validateRollupKeySegment("period", periodKey); err != nil {
		return err
	}
	key := a.objectKey("rollups", resolutionName, periodKey+".db.zst")
	return a.downloadObject(ctx, key, fmt.Sprintf("rollup %q/%q", resolutionName, periodKey), dstPath)
}

func validateRollupKeySegment(label, value string) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || trimmed != value {
		return fmt.Errorf("rollup %s is required and must not contain surrounding whitespace", label)
	}
	if strings.ContainsAny(trimmed, "/\\") || strings.Contains(trimmed, "..") {
		return fmt.Errorf("invalid rollup %s %q", label, value)
	}
	return nil
}

func (a *S3Archiver) downloadObject(ctx context.Context, key, label, dstPath string) error {
	targetURL := a.objectURL(key)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return fmt.Errorf("create download request: %w", err)
	}
	a.signRequest(req, emptySHA256)

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("download %s: %w", label, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("download %s: unexpected status %d: %s", label, resp.StatusCode, strings.TrimSpace(string(body)))
	}

	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return fmt.Errorf("create destination directory for %q: %w", dstPath, err)
	}

	tmpFile, err := os.CreateTemp(filepath.Dir(dstPath), ".observe-dl-*.db.zst")
	if err != nil {
		return fmt.Errorf("create temp download file: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
	}()

	if _, err := io.Copy(tmpFile, resp.Body); err != nil {
		return fmt.Errorf("write downloaded %s: %w", label, err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close downloaded temp file: %w", err)
	}

	if strings.HasSuffix(strings.ToLower(dstPath), ".zst") {
		if err := os.Rename(tmpPath, dstPath); err != nil {
			return fmt.Errorf("move downloaded %s to %q: %w", label, dstPath, err)
		}
		return nil
	}

	if err := DecompressFile(tmpPath, dstPath); err != nil {
		return err
	}
	return nil
}

// DebugFileObjectKey returns the canonical object-storage key for an original debug file.
func (a *S3Archiver) DebugFileObjectKey(debugID string) (string, error) {
	trimmed := strings.TrimSpace(debugID)
	if trimmed == "" || trimmed != debugID {
		return "", errors.New("debug_id is required and must not contain surrounding whitespace")
	}
	if strings.ContainsAny(trimmed, "/\\") || strings.Contains(trimmed, "..") {
		return "", fmt.Errorf("invalid debug_id %q", debugID)
	}
	return a.objectKey("debug-files", trimmed), nil
}

// PresignPutDebugFile issues a time-bounded SigV4 presigned PUT URL so a client
// can upload an original debug file directly to object storage.
func (a *S3Archiver) PresignPutDebugFile(ctx context.Context, debugID string, expiry time.Duration) (PresignedURL, error) {
	if err := ctx.Err(); err != nil {
		return PresignedURL{}, err
	}
	objectKey, err := a.DebugFileObjectKey(debugID)
	if err != nil {
		return PresignedURL{}, err
	}
	return a.presignURL(http.MethodPut, objectKey, expiry)
}

// PresignGetDebugFile issues a time-bounded SigV4 presigned GET URL so a client
// can download an archived original debug file directly from object storage.
func (a *S3Archiver) PresignGetDebugFile(ctx context.Context, objectKey string, expiry time.Duration) (PresignedURL, error) {
	if err := ctx.Err(); err != nil {
		return PresignedURL{}, err
	}
	trimmed := strings.TrimSpace(objectKey)
	if trimmed == "" || trimmed != objectKey || strings.HasPrefix(trimmed, "/") || strings.Contains(trimmed, "\\") || strings.Contains(trimmed, "..") {
		return PresignedURL{}, fmt.Errorf("invalid archive object key %q", objectKey)
	}
	return a.presignURL(http.MethodGet, trimmed, expiry)
}

func (a *S3Archiver) presignURL(method, objectKey string, expiry time.Duration) (PresignedURL, error) {
	if expiry == 0 {
		expiry = DefaultPresignExpiry
	}
	if expiry < time.Second || expiry > MaxPresignExpiry {
		return PresignedURL{}, fmt.Errorf("presign expiry %s must be between 1s and %s", expiry, MaxPresignExpiry)
	}

	expiresSeconds := int64(expiry / time.Second)
	now := a.now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")

	parsedURL, err := url.Parse(a.objectURL(objectKey))
	if err != nil {
		return PresignedURL{}, fmt.Errorf("build presign target url: %w", err)
	}
	host := parsedURL.Host
	if host == "" {
		return PresignedURL{}, errors.New("archive endpoint host is empty")
	}

	credentialScope := fmt.Sprintf("%s/%s/%s/aws4_request", dateStamp, a.region, awsService)
	query := url.Values{
		"X-Amz-Algorithm":     {awsAlgo},
		"X-Amz-Credential":    {a.accessKey + "/" + credentialScope},
		"X-Amz-Date":          {amzDate},
		"X-Amz-Expires":       {strconv.FormatInt(expiresSeconds, 10)},
		"X-Amz-SignedHeaders": {"host"},
	}

	canonicalURI := canonicalEncodePath(parsedURL.Path)
	canonicalQuery := canonicalEncodeQuery(query)
	canonicalHeaders := fmt.Sprintf("host:%s\n", host)
	signedHeaders := "host"

	canonicalRequest := strings.Join([]string{
		method,
		canonicalURI,
		canonicalQuery,
		canonicalHeaders,
		signedHeaders,
		unsignedPayload,
	}, "\n")

	stringToSign := strings.Join([]string{
		awsAlgo,
		amzDate,
		credentialScope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	signingKey := deriveSigningKey(a.secretKey, dateStamp, a.region, awsService)
	signature := hex.EncodeToString(hmacSHA256(signingKey, stringToSign))

	parsedURL.RawQuery = canonicalQuery + "&X-Amz-Signature=" + signature
	return PresignedURL{
		URL:       parsedURL.String(),
		Method:    method,
		ObjectKey: objectKey,
		ExpiresAt: now.Add(time.Duration(expiresSeconds) * time.Second),
	}, nil
}

func (a *S3Archiver) putFile(ctx context.Context, key, filePath, contentType string) error {
	payloadHash, size, err := hashFileSHA256(filePath)
	if err != nil {
		return err
	}

	file, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("open upload file %q: %w", filePath, err)
	}
	defer func() { _ = file.Close() }()

	targetURL := a.objectURL(key)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, targetURL, file)
	if err != nil {
		return fmt.Errorf("create upload request: %w", err)
	}
	req.ContentLength = size
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	a.signRequest(req, payloadHash)

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("upload %q: %w", key, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("upload %q: unexpected status %d: %s", key, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	a.uploadedBytes.Add(size)
	return nil
}

// CompressDurationSnapshot returns a cumulative histogram snapshot of archive
// zstd compression durations in milliseconds.
func (a *S3Archiver) CompressDurationSnapshot() *selfmetrics.Histogram {
	if a == nil || a.compressDurationMs == nil {
		return nil
	}
	return a.compressDurationMs.Snapshot()
}

// UploadedBytes returns the cumulative number of compressed bytes successfully
// uploaded to object storage by this archiver.
func (a *S3Archiver) UploadedBytes() int64 {
	if a == nil {
		return 0
	}
	return a.uploadedBytes.Load()
}

func (a *S3Archiver) objectKey(parts ...string) string {
	elements := make([]string, 0, len(parts)+1)
	if a.prefix != "" {
		elements = append(elements, a.prefix)
	}
	for _, part := range parts {
		trimmed := strings.Trim(part, "/")
		if trimmed != "" {
			elements = append(elements, trimmed)
		}
	}
	return path.Join(elements...)
}

func (a *S3Archiver) objectURL(key string) string {
	cloned := *a.endpoint
	basePath := strings.TrimRight(cloned.Path, "/")
	if a.virtualHostStyle {
		if !strings.HasPrefix(cloned.Host, a.bucket+".") {
			cloned.Host = a.bucket + "." + cloned.Host
		}
		cloned.Path = basePath + "/" + strings.TrimLeft(key, "/")
	} else {
		cloned.Path = basePath + "/" + a.bucket + "/" + strings.TrimLeft(key, "/")
	}
	return cloned.String()
}

func (a *S3Archiver) signRequest(req *http.Request, payloadHash string) {
	now := a.now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")

	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	req.Header.Set("Host", host)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	canonicalURI := canonicalEncodePath(req.URL.Path)
	canonicalQuery := canonicalEncodeQuery(req.URL.Query())
	canonicalHeaders := fmt.Sprintf("host:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\n", host, payloadHash, amzDate)
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"

	canonicalRequest := strings.Join([]string{
		req.Method,
		canonicalURI,
		canonicalQuery,
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")

	credentialScope := fmt.Sprintf("%s/%s/%s/aws4_request", dateStamp, a.region, awsService)
	stringToSign := strings.Join([]string{
		awsAlgo,
		amzDate,
		credentialScope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	signingKey := deriveSigningKey(a.secretKey, dateStamp, a.region, awsService)
	signature := hex.EncodeToString(hmacSHA256(signingKey, stringToSign))

	authHeader := fmt.Sprintf("%s Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		awsAlgo, a.accessKey, credentialScope, signedHeaders, signature)
	req.Header.Set("Authorization", authHeader)
}

func deriveSigningKey(secretKey, dateStamp, region, service string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+secretKey), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, service)
	return hmacSHA256(kService, "aws4_request")
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(data))
	return mac.Sum(nil)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func hashFileSHA256(filePath string) (string, int64, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", 0, fmt.Errorf("open %q for hashing: %w", filePath, err)
	}
	defer func() { _ = file.Close() }()

	hasher := sha256.New()
	size, err := io.Copy(hasher, file)
	if err != nil {
		return "", 0, fmt.Errorf("hash %q: %w", filePath, err)
	}
	return hex.EncodeToString(hasher.Sum(nil)), size, nil
}

func canonicalEncodePath(rawPath string) string {
	if rawPath == "" {
		return "/"
	}
	segments := strings.Split(rawPath, "/")
	for index, segment := range segments {
		segments[index] = awsURIEncode(segment)
	}
	encoded := strings.Join(segments, "/")
	if !strings.HasPrefix(encoded, "/") {
		encoded = "/" + encoded
	}
	return encoded
}

func canonicalEncodeQuery(values url.Values) string {
	if len(values) == 0 {
		return ""
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	var pairs []string
	for _, key := range keys {
		vals := append([]string(nil), values[key]...)
		sort.Strings(vals)
		encodedKey := awsURIEncode(key)
		for _, val := range vals {
			pairs = append(pairs, encodedKey+"="+awsURIEncode(val))
		}
	}
	return strings.Join(pairs, "&")
}

func awsURIEncode(input string) string {
	var builder strings.Builder
	builder.Grow(len(input))
	for index := range len(input) {
		ch := input[index]
		if (ch >= 'A' && ch <= 'Z') ||
			(ch >= 'a' && ch <= 'z') ||
			(ch >= '0' && ch <= '9') ||
			ch == '-' || ch == '_' || ch == '.' || ch == '~' {
			builder.WriteByte(ch)
		} else {
			fmt.Fprintf(&builder, "%%%02X", ch)
		}
	}
	return builder.String()
}

func dirHasRegularFiles(dirPath string) (bool, error) {
	info, err := os.Stat(dirPath)
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, fmt.Errorf("%q is not a directory", dirPath)
	}
	found := false
	err = filepath.WalkDir(dirPath, func(_ string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() && entry.Type().IsRegular() {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found, err
}
