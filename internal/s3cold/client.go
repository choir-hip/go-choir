package s3cold

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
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

var (
	// ErrNotFound indicates the requested S3 object does not exist (404).
	ErrNotFound = errors.New("s3cold: object not found")
	// ErrDigestMismatch indicates the downloaded object's SHA-256 did not match.
	ErrDigestMismatch = errors.New("s3cold: SHA-256 mismatch")
)

const (
	defaultMaxAttempts = 5
	defaultBaseBackoff = 250 * time.Millisecond
	defaultHTTPTimeout = 5 * time.Minute
	maxErrorBodyBytes  = 4096
)

// ObjectMeta holds metadata returned by HeadObject.
type ObjectMeta struct {
	Exists bool
	Size   int64
	SHA256 string
	ETag   string
}

// Client is a pure-Go stdlib S3 client using AWS SigV4.
type Client struct {
	cfg         *Config
	httpClient  *http.Client
	now         func() time.Time
	maxAttempts int
	baseBackoff time.Duration
}

// Option customizes a Client.
type Option func(*Client)

// WithHTTPClient overrides the HTTP client used for S3 requests.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) {
		if hc != nil {
			c.httpClient = hc
		}
	}
}

// WithColdPrefix overrides the cold object prefix after re-checking disjointness.
func WithColdPrefix(prefix string) Option {
	return func(c *Client) {
		if strings.TrimSpace(prefix) != "" {
			c.cfg.ColdPrefix = strings.Trim(prefix, "/")
		}
	}
}

// WithRetry configures retry count and initial backoff (mostly for tests).
func WithRetry(maxAttempts int, baseBackoff time.Duration) Option {
	return func(c *Client) {
		if maxAttempts > 0 {
			c.maxAttempts = maxAttempts
		}
		if baseBackoff > 0 {
			c.baseBackoff = baseBackoff
		}
	}
}

func withClock(now func() time.Time) Option {
	return func(c *Client) {
		if now != nil {
			c.now = now
		}
	}
}

// NewClient constructs an S3 cold-store client from cfg.
func NewClient(cfg *Config, opts ...Option) (*Client, error) {
	if cfg == nil {
		return nil, errors.New("s3cold: nil config")
	}
	cp := *cfg
	if cp.ColdPrefix == "" {
		cp.ColdPrefix = DefaultColdPrefix
	}
	baseTransport := http.DefaultTransport.(*http.Transport).Clone()
	// Ignore ambient proxy environment variables (matching choir-s3-restic).
	baseTransport.Proxy = nil
	// One Client serves parallel tiering, all against one host: keep every idle
	// connection the pool allows rather than Go's two per host, which would
	// redial and re-handshake on each request past the second.
	baseTransport.MaxIdleConnsPerHost = baseTransport.MaxIdleConns
	c := &Client{
		cfg: &cp,
		httpClient: &http.Client{
			Timeout:   defaultHTTPTimeout,
			Transport: baseTransport,
			// Never auto-follow redirects with signed S3 credentials.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		now:         func() time.Time { return time.Now().UTC() },
		maxAttempts: defaultMaxAttempts,
		baseBackoff: defaultBaseBackoff,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	if err := ValidateDisjointPrefix(c.cfg.ColdPrefix, c.cfg.ResticPrefix); err != nil {
		return nil, c.cfg.redactErr(err)
	}
	if c.cfg.Scheme == "http" && !isLoopbackHost(c.cfg.Endpoint) {
		return nil, c.cfg.redactErr(errors.New("s3cold: plaintext HTTP is allowed only for loopback test servers"))
	}
	return c, nil
}

// OpenFromEnv loads S3 configuration via LoadConfigFromEnv and returns a Client.
func OpenFromEnv(opts ...Option) (*Client, error) {
	cfg, err := LoadConfigFromEnv()
	if err != nil {
		return nil, err
	}
	return NewClient(cfg, opts...)
}

// Prefix returns the validated cold object prefix (default "choir-cold").
func (c *Client) Prefix() string {
	if c == nil || c.cfg == nil {
		return ""
	}
	return c.cfg.ColdPrefix
}

func (c *Client) objectURL(key string) (*url.URL, error) {
	cleanKey, err := validateObjectKey(key)
	if err != nil {
		return nil, c.cfg.redactErr(err)
	}
	var host, rawPath string
	if c.cfg.PathStyle {
		host = c.cfg.Endpoint
		rawPath = "/" + c.cfg.Bucket + "/" + cleanKey
	} else {
		host = c.cfg.Bucket + "." + c.cfg.Endpoint
		rawPath = "/" + cleanKey
	}
	encodedPath := encodeS3Path(rawPath)
	return &url.URL{
		Scheme:  c.cfg.Scheme,
		Host:    host,
		Path:    rawPath,
		RawPath: encodedPath,
	}, nil
}

func validateObjectKey(key string) (string, error) {
	k := strings.TrimPrefix(key, "/")
	if k == "" || strings.HasSuffix(k, "/") {
		return "", fmt.Errorf("s3cold: invalid object key %q", key)
	}
	if strings.ContainsAny(k, "\r\n\x00") {
		return "", fmt.Errorf("s3cold: object key %q contains control characters", key)
	}
	for _, seg := range strings.Split(k, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("s3cold: object key %q has invalid segment", key)
		}
	}
	return k, nil
}

func validHexSHA256(s string) ([]byte, bool) {
	if len(s) != 64 {
		return nil, false
	}
	for i := 0; i < 64; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return nil, false
		}
	}
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != 32 {
		return nil, false
	}
	return raw, true
}

// PutFile streams localPath to S3 at key with exact sha256Hex and size, setting
// x-amz-content-sha256, x-amz-checksum-sha256 (base64), and x-amz-meta-sha256
// (hex), retrying on 429 and 5xx responses.
func (c *Client) PutFile(ctx context.Context, key, localPath, sha256Hex string, size int64) error {
	if c == nil || c.cfg == nil {
		return errors.New("s3cold: nil client")
	}
	digestBytes, ok := validHexSHA256(sha256Hex)
	if !ok {
		return c.cfg.redactErr(fmt.Errorf("s3cold: invalid sha256 hex %q", sha256Hex))
	}
	if size < 0 {
		return c.cfg.redactErr(fmt.Errorf("s3cold: negative size %d", size))
	}
	info, err := os.Lstat(localPath)
	if err != nil {
		return c.cfg.redactErr(fmt.Errorf("s3cold: stat local file %s: %w", localPath, err))
	}
	if !info.Mode().IsRegular() {
		return c.cfg.redactErr(fmt.Errorf("s3cold: local path %s is not a regular file", localPath))
	}
	if info.Size() != size {
		return c.cfg.redactErr(fmt.Errorf("s3cold: local file %s size %d differs from expected %d", localPath, info.Size(), size))
	}
	u, err := c.objectURL(key)
	if err != nil {
		return err
	}
	checksumB64 := base64.StdEncoding.EncodeToString(digestBytes)

	var lastErr error
	for attempt := 0; attempt < c.maxAttempts; attempt++ {
		if attempt > 0 {
			if err := sleepBackoff(ctx, c.baseBackoff, attempt-1); err != nil {
				return c.cfg.redactErr(err)
			}
		}
		retryable, err := c.putOnce(ctx, u, localPath, sha256Hex, checksumB64, size)
		if err == nil {
			return nil
		}
		lastErr = err
		if !retryable {
			return c.cfg.redactErr(err)
		}
	}
	return c.cfg.redactErr(lastErr)
}

func (c *Client) putOnce(ctx context.Context, u *url.URL, localPath, sha256Hex, checksumB64 string, size int64) (bool, error) {
	var body io.ReadCloser
	if size == 0 {
		body = http.NoBody
	} else {
		f, err := os.Open(localPath)
		if err != nil {
			return false, fmt.Errorf("s3cold: open local file %s: %w", localPath, err)
		}
		defer f.Close()
		body = io.NopCloser(io.LimitReader(f, size))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u.String(), body)
	if err != nil {
		return false, fmt.Errorf("s3cold: build put request: %w", err)
	}
	req.URL = u
	req.Host = u.Host
	req.ContentLength = size
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Amz-Checksum-Sha256", checksumB64)
	req.Header.Set("X-Amz-Meta-Sha256", sha256Hex)
	if err := SignRequest(req, c.cfg, sha256Hex, c.now()); err != nil {
		return false, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return ctx.Err() == nil, fmt.Errorf("s3cold: put object: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBodyBytes))
		return false, nil
	}
	retryable := isRetryableStatus(resp.StatusCode)
	return retryable, httpStatusError("put object", resp)
}

// HeadObject queries object metadata at key. If the object does not exist (404),
// it returns ObjectMeta{Exists: false}, nil.
func (c *Client) HeadObject(ctx context.Context, key string) (ObjectMeta, error) {
	if c == nil || c.cfg == nil {
		return ObjectMeta{}, errors.New("s3cold: nil client")
	}
	u, err := c.objectURL(key)
	if err != nil {
		return ObjectMeta{}, err
	}
	var lastErr error
	for attempt := 0; attempt < c.maxAttempts; attempt++ {
		if attempt > 0 {
			if err := sleepBackoff(ctx, c.baseBackoff, attempt-1); err != nil {
				return ObjectMeta{}, c.cfg.redactErr(err)
			}
		}
		meta, retryable, err := c.headOnce(ctx, u)
		if err == nil {
			return meta, nil
		}
		lastErr = err
		if !retryable {
			return ObjectMeta{}, c.cfg.redactErr(err)
		}
	}
	return ObjectMeta{}, c.cfg.redactErr(lastErr)
}

func (c *Client) headOnce(ctx context.Context, u *url.URL) (ObjectMeta, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, u.String(), nil)
	if err != nil {
		return ObjectMeta{}, false, fmt.Errorf("s3cold: build head request: %w", err)
	}
	req.URL = u
	req.Host = u.Host
	// Ask S3 to return its own verified SHA-256 object checksum in addition to
	// user metadata.
	req.Header.Set("x-amz-checksum-mode", "ENABLED")
	if err := SignRequest(req, c.cfg, EmptyPayloadSHA256, c.now()); err != nil {
		return ObjectMeta{}, false, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return ObjectMeta{}, ctx.Err() == nil, fmt.Errorf("s3cold: head object: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBodyBytes))
	if resp.StatusCode == http.StatusNotFound {
		return ObjectMeta{Exists: false}, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return ObjectMeta{}, isRetryableStatus(resp.StatusCode), httpStatusError("head object", resp)
	}
	var size int64 = -1
	if cl := strings.TrimSpace(resp.Header.Get("Content-Length")); cl != "" {
		parsed, perr := strconv.ParseInt(cl, 10, 64)
		if perr != nil || parsed < 0 {
			return ObjectMeta{}, false, fmt.Errorf("s3cold: head object: invalid Content-Length %q", cl)
		}
		size = parsed
	}
	var shaHex string
	if b64 := strings.TrimSpace(resp.Header.Get("X-Amz-Checksum-Sha256")); b64 != "" {
		if raw, derr := base64.StdEncoding.DecodeString(b64); derr == nil && len(raw) == 32 {
			shaHex = hex.EncodeToString(raw)
		}
	}
	if shaHex == "" {
		metaHex := strings.ToLower(strings.TrimSpace(resp.Header.Get("X-Amz-Meta-Sha256")))
		if _, ok := validHexSHA256(metaHex); ok {
			shaHex = metaHex
		}
	}
	etag := strings.Trim(strings.TrimSpace(resp.Header.Get("ETag")), "\"")
	return ObjectMeta{
		Exists: true,
		Size:   size,
		SHA256: shaHex,
		ETag:   etag,
	}, false, nil
}

// DeleteObject removes key; an absent object is not an error. The bucket is
// versioned and the host's key may not erase a version, so this only hides the
// object; erasing it needs a lifecycle rule on the bucket.
func (c *Client) DeleteObject(ctx context.Context, key string) error {
	if c == nil || c.cfg == nil {
		return errors.New("s3cold: nil client")
	}
	u, err := c.objectURL(key)
	if err != nil {
		return err
	}
	var lastErr error
	for attempt := 0; attempt < c.maxAttempts; attempt++ {
		if attempt > 0 {
			if err := sleepBackoff(ctx, c.baseBackoff, attempt-1); err != nil {
				return c.cfg.redactErr(err)
			}
		}
		retryable, err := c.deleteOnce(ctx, u)
		if err == nil {
			return nil
		}
		lastErr = err
		if !retryable {
			break
		}
	}
	return c.cfg.redactErr(lastErr)
}

func (c *Client) deleteOnce(ctx context.Context, u *url.URL) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u.String(), nil)
	if err != nil {
		return false, fmt.Errorf("s3cold: build delete request: %w", err)
	}
	req.URL = u
	req.Host = u.Host
	if err := SignRequest(req, c.cfg, EmptyPayloadSHA256, c.now()); err != nil {
		return false, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return ctx.Err() == nil, fmt.Errorf("s3cold: delete object: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent, http.StatusNotFound:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBodyBytes))
		return false, nil
	}
	return isRetryableStatus(resp.StatusCode), httpStatusError("delete object", resp)
}

// GetToFile downloads key to a temporary file beside dstPath, hashes the stream
// with SHA-256, removes the temp file on any error or mismatch against
// expectedSHA256, and atomically renames into dstPath on exact match.
func (c *Client) GetToFile(ctx context.Context, key, dstPath, expectedSHA256 string) (int64, error) {
	if c == nil || c.cfg == nil {
		return 0, errors.New("s3cold: nil client")
	}
	if expectedSHA256 != "" {
		if _, ok := validHexSHA256(expectedSHA256); !ok {
			return 0, c.cfg.redactErr(fmt.Errorf("s3cold: invalid expected sha256 %q", expectedSHA256))
		}
	}
	u, err := c.objectURL(key)
	if err != nil {
		return 0, err
	}
	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return 0, c.cfg.redactErr(fmt.Errorf("s3cold: create destination dir: %w", err))
	}

	var lastErr error
	for attempt := 0; attempt < c.maxAttempts; attempt++ {
		if attempt > 0 {
			if err := sleepBackoff(ctx, c.baseBackoff, attempt-1); err != nil {
				return 0, c.cfg.redactErr(err)
			}
		}
		n, retryable, err := c.getOnce(ctx, u, dir, dstPath, expectedSHA256)
		if err == nil {
			return n, nil
		}
		lastErr = err
		if !retryable {
			return 0, c.cfg.redactErr(err)
		}
	}
	return 0, c.cfg.redactErr(lastErr)
}

// Fetch satisfies tapestore.ColdFetcher by downloading key to dstPath and
// verifying expectedSHA256.
func (c *Client) Fetch(ctx context.Context, key, dstPath, expectedSHA256 string) (int64, error) {
	return c.GetToFile(ctx, key, dstPath, expectedSHA256)
}

func (c *Client) getOnce(ctx context.Context, u *url.URL, dir, dstPath, expectedSHA256 string) (int64, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, false, fmt.Errorf("s3cold: build get request: %w", err)
	}
	req.URL = u
	req.Host = u.Host
	if err := SignRequest(req, c.cfg, EmptyPayloadSHA256, c.now()); err != nil {
		return 0, false, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, ctx.Err() == nil, fmt.Errorf("s3cold: get object: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBodyBytes))
		return 0, false, fmt.Errorf("%w: HTTP 404", ErrNotFound)
	}
	if resp.StatusCode != http.StatusOK {
		return 0, isRetryableStatus(resp.StatusCode), httpStatusError("get object", resp)
	}

	tmp, err := os.CreateTemp(dir, ".s3cold-get-*")
	if err != nil {
		return 0, false, fmt.Errorf("s3cold: create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	installed := false
	defer func() {
		_ = tmp.Close()
		if !installed {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(tmp, hasher), resp.Body)
	if copyErr != nil {
		return 0, ctx.Err() == nil, fmt.Errorf("s3cold: download stream: %w", copyErr)
	}
	if resp.ContentLength >= 0 && n != resp.ContentLength {
		return 0, true, fmt.Errorf("s3cold: truncated download (%d of %d bytes)", n, resp.ContentLength)
	}
	gotSHA := hex.EncodeToString(hasher.Sum(nil))
	if expectedSHA256 != "" && gotSHA != expectedSHA256 {
		return 0, false, fmt.Errorf("%w: got %s, expected %s", ErrDigestMismatch, gotSHA, expectedSHA256)
	}
	if err := tmp.Chmod(0o640); err != nil {
		return 0, false, fmt.Errorf("s3cold: chmod downloaded file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return 0, false, fmt.Errorf("s3cold: sync downloaded file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return 0, false, fmt.Errorf("s3cold: close downloaded file: %w", err)
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return 0, false, fmt.Errorf("s3cold: rename downloaded file: %w", err)
	}
	installed = true
	if err := syncDirPath(dir); err != nil {
		return n, false, fmt.Errorf("s3cold: sync destination dir: %w", err)
	}
	return n, false, nil
}

func syncDirPath(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func isRetryableStatus(code int) bool {
	return code == http.StatusTooManyRequests || (code >= 500 && code <= 599)
}

func httpStatusError(op string, resp *http.Response) error {
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	msg := strings.TrimSpace(string(snippet))
	if msg == "" {
		return fmt.Errorf("s3cold: %s: HTTP %d", op, resp.StatusCode)
	}
	return fmt.Errorf("s3cold: %s: HTTP %d: %s", op, resp.StatusCode, msg)
}

func sleepBackoff(ctx context.Context, base time.Duration, retryIndex int) error {
	shift := retryIndex
	if shift > 6 {
		shift = 6
	}
	delay := base << shift
	// Deterministic small jitter up to 25% using monotonic clock nanos.
	jitter := time.Duration(time.Now().UnixNano() % int64(delay/4+1))
	t := time.NewTimer(delay + jitter)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
