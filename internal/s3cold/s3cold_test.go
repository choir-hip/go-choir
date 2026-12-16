package s3cold

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Failure list for internal/s3cold:
//   F1: Station B1 secrets parsing (repository/s3-repository, s3-credentials, AWS region derivation, env precedence).
//   F2: Plaintext HTTP rejected for non-loopback endpoints, allowed for loopback test servers.
//   F3: Disjoint cold-prefix enforcement against restic prefix, restic root dirs, and choir-pgbackrest.
//   F4: AWS SigV4 canonical request & HMAC-SHA256 signature verification (including colons in key & session token).
//   F5: Path-style vs virtual-hosted-style URL selection.
//   F6: PutFile checksum/meta headers, streaming, and retry on 503/429 (no retry on 403).
//   F7: HeadObject 404 handling and 200 metadata parsing (x-amz-meta-sha256 and x-amz-checksum-sha256 fallback).
//   F8: GetToFile atomic install on match, fail-closed + temp cleanup on SHA-256 mismatch, and 404 handling.
//   F9: Secret redaction of access key ID, secret access key, session token, bucket, and repo in all errors.

func writeSecretsDir(t *testing.T, dir, repoFile, repoLine, credsBody string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if repoLine != "" {
		if err := os.WriteFile(filepath.Join(dir, repoFile), []byte(repoLine), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if credsBody != "" {
		if err := os.WriteFile(filepath.Join(dir, "s3-credentials"), []byte(credsBody), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestConfigLoadingAndRegionDerivation(t *testing.T) {
	dir := t.TempDir()
	writeSecretsDir(t, dir, "repository",
		"RESTIC_REPOSITORY=s3:s3.us-west-2.amazonaws.com/choir-archive-bucket/restic-backups\n",
		"# B1 credentials\nAWS_ACCESS_KEY_ID=\"AKIAEXAMPLE123456\"\nAWS_SECRET_ACCESS_KEY='SecretValue987654'\nAWS_SESSION_TOKEN=SessionTokenXYZ\n",
	)
	cfg, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Scheme != "https" || cfg.Endpoint != "s3.us-west-2.amazonaws.com" {
		t.Fatalf("unexpected scheme/endpoint: %+v", cfg)
	}
	if cfg.Bucket != "choir-archive-bucket" || cfg.ResticPrefix != "restic-backups" || cfg.ColdPrefix != "choir-cold" {
		t.Fatalf("unexpected bucket/prefixes: %+v", cfg)
	}
	if cfg.Region != "us-west-2" {
		t.Fatalf("expected derived region us-west-2, got %q", cfg.Region)
	}
	if cfg.PathStyle {
		t.Fatalf("expected virtual-hosted style for clean AWS bucket, got path-style")
	}
	if cfg.SessionToken != "SessionTokenXYZ" {
		t.Fatalf("expected session token, got %q", cfg.SessionToken)
	}

	// Dotted bucket forces path style, s3-region.amazonaws.com.cn derives region.
	dirDot := t.TempDir()
	writeSecretsDir(t, dirDot, "s3-repository",
		"RESTIC_REPOSITORY=s3:https://s3-cn-north-1.amazonaws.com.cn/my.dotted.bucket/restic\n",
		"AWS_ACCESS_KEY_ID=AKIA111\nAWS_SECRET_ACCESS_KEY=SECRET111\n",
	)
	cfgDot, err := LoadConfig(dirDot)
	if err != nil {
		t.Fatalf("LoadConfig dotted: %v", err)
	}
	if !cfgDot.PathStyle || cfgDot.Region != "cn-north-1" {
		t.Fatalf("expected path-style and cn-north-1, got %+v", cfgDot)
	}

	// Env precedence: CREDENTIALS_DIRECTORY with s3-repository, and CHOIR_S3_SECRETS_DIR override.
	t.Setenv("CREDENTIALS_DIRECTORY", dirDot)
	t.Setenv(EnvSecretsDir, "")
	envCfg, err := LoadConfigFromEnv()
	if err != nil || envCfg.Bucket != "my.dotted.bucket" {
		t.Fatalf("LoadConfigFromEnv CREDENTIALS_DIRECTORY failed: %+v err=%v", envCfg, err)
	}
	t.Setenv(EnvSecretsDir, dir)
	envCfg2, err := LoadConfigFromEnv()
	if err != nil || envCfg2.Bucket != "choir-archive-bucket" {
		t.Fatalf("LoadConfigFromEnv CHOIR_S3_SECRETS_DIR failed: %+v err=%v", envCfg2, err)
	}

	// Missing both files returns ErrNotConfigured.
	emptyDir := t.TempDir()
	if _, err := LoadConfig(emptyDir); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("expected ErrNotConfigured for empty dir, got %v", err)
	}
}

func TestConfigRejectsPlaintextNonLoopbackAndBadCreds(t *testing.T) {
	dir := t.TempDir()
	writeSecretsDir(t, dir, "repository",
		"RESTIC_REPOSITORY=s3:http://s3.us-east-1.amazonaws.com/my-bucket/restic\n",
		"AWS_ACCESS_KEY_ID=AKIA123456\nAWS_SECRET_ACCESS_KEY=SECRET123456\nAWS_REGION=us-east-1\n",
	)
	if _, err := LoadConfig(dir); err == nil {
		t.Fatal("expected error for non-loopback http endpoint")
	}

	// Missing region when host doesn't name one.
	dir2 := t.TempDir()
	writeSecretsDir(t, dir2, "repository",
		"RESTIC_REPOSITORY=s3:https://minio.internal:9000/my-bucket/restic\n",
		"AWS_ACCESS_KEY_ID=AKIA123456\nAWS_SECRET_ACCESS_KEY=SECRET123456\n",
	)
	if _, err := LoadConfig(dir2); err == nil {
		t.Fatal("expected error when region is missing and host does not name one")
	}

	// Disallowed env name or duplicate key.
	dir3 := t.TempDir()
	writeSecretsDir(t, dir3, "repository",
		"RESTIC_REPOSITORY=s3:s3.us-east-1.amazonaws.com/my-bucket\n",
		"AWS_ACCESS_KEY_ID=AKIA123\nAWS_SECRET_ACCESS_KEY=SEC123\nFOO=bar\n",
	)
	if _, err := LoadConfig(dir3); err == nil {
		t.Fatal("expected error for disallowed credential variable")
	}
}

func TestDisjointPrefixRefusal(t *testing.T) {
	cases := []struct {
		cold   string
		restic string
		wantOK bool
	}{
		{"choir-cold", "restic", true},
		{"choir-cold", "", true},
		{"choir-cold", "choir-cold", false},
		{"choir-cold", "choir-cold/sub", false},
		{"choir-cold/sub", "choir-cold", false},
		{"choir-pgbackrest", "restic", false},
		{"choir-pgbackrest/cold", "restic", false},
		{"choir", "restic", true},
		{"data", "", false},
		{"data/choir-cold", "", false},
		{"snapshots/nested", "", false},
		{"../escape", "restic", false},
		{"", "restic", false},
	}
	for _, tc := range cases {
		err := ValidateDisjointPrefix(tc.cold, tc.restic)
		if (err == nil) != tc.wantOK {
			t.Errorf("ValidateDisjointPrefix(%q, %q) err=%v, wantOK=%v", tc.cold, tc.restic, err, tc.wantOK)
		}
	}

	// Verify LoadConfig fails closed when restic prefix overlaps choir-cold.
	dir := t.TempDir()
	writeSecretsDir(t, dir, "repository",
		"RESTIC_REPOSITORY=s3:s3.us-east-1.amazonaws.com/my-bucket/choir-cold/restic\n",
		"AWS_ACCESS_KEY_ID=AKIA123456\nAWS_SECRET_ACCESS_KEY=SECRET123456\n",
	)
	if _, err := LoadConfig(dir); err == nil {
		t.Fatal("expected LoadConfig to refuse overlapping restic prefix")
	}
}

func TestSigV4SigningAndHeaders(t *testing.T) {
	fixedTime := time.Date(2026, 12, 16, 12, 34, 56, 0, time.UTC)
	cfg := &Config{
		Scheme:          "https",
		Endpoint:        "s3.us-east-1.amazonaws.com",
		Bucket:          "example-bucket",
		ColdPrefix:      "choir-cold",
		Region:          "us-east-1",
		AccessKeyID:     "AKIAIOSFODNN7EXAMPLE",
		SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		SessionToken:    "AQoDYXdzEJr",
		PathStyle:       false,
	}
	c, err := NewClient(cfg, withClock(func() time.Time { return fixedTime }))
	if err != nil {
		t.Fatal(err)
	}
	// Key includes ':' to verify RFC3986 path encoding matches canonical URI.
	u, err := c.objectURL("choir-cold/tape-seg/service:probe/seg-00000001.seg")
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "example-bucket.s3.us-east-1.amazonaws.com" {
		t.Fatalf("unexpected virtual host: %s", u.Host)
	}
	if u.EscapedPath() != "/choir-cold/tape-seg/service%3Aprobe/seg-00000001.seg" {
		t.Fatalf("unexpected escaped path: %s", u.EscapedPath())
	}

	req, err := http.NewRequest(http.MethodHead, u.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.URL = u
	req.Host = u.Host
	if err := SignRequest(req, cfg, EmptyPayloadSHA256, fixedTime); err != nil {
		t.Fatal(err)
	}
	if got := req.Header.Get("X-Amz-Date"); got != "20261216T123456Z" {
		t.Fatalf("X-Amz-Date=%q", got)
	}
	if got := req.Header.Get("X-Amz-Content-Sha256"); got != EmptyPayloadSHA256 {
		t.Fatalf("X-Amz-Content-Sha256=%q", got)
	}
	if got := req.Header.Get("X-Amz-Security-Token"); got != "AQoDYXdzEJr" {
		t.Fatalf("X-Amz-Security-Token=%q", got)
	}
	auth := req.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20261216/us-east-1/s3/aws4_request, SignedHeaders=host;x-amz-content-sha256;x-amz-date;x-amz-security-token, Signature=") {
		t.Fatalf("unexpected Authorization header: %s", auth)
	}
	// Independently verify signature against our canonical string formula.
	canon := "HEAD\n/choir-cold/tape-seg/service%3Aprobe/seg-00000001.seg\n\n" +
		"host:example-bucket.s3.us-east-1.amazonaws.com\n" +
		"x-amz-content-sha256:" + EmptyPayloadSHA256 + "\n" +
		"x-amz-date:20261216T123456Z\n" +
		"x-amz-security-token:AQoDYXdzEJr\n\n" +
		"host;x-amz-content-sha256;x-amz-date;x-amz-security-token\n" +
		EmptyPayloadSHA256
	crSum := sha256.Sum256([]byte(canon))
	sts := "AWS4-HMAC-SHA256\n20261216T123456Z\n20261216/us-east-1/s3/aws4_request\n" + hex.EncodeToString(crSum[:])
	wantSig := hex.EncodeToString(hmacSHA256(deriveSigningKey(cfg.SecretAccessKey, "20261216", "us-east-1", "s3"), sts))
	if !strings.HasSuffix(auth, "Signature="+wantSig) {
		t.Fatalf("signature mismatch: auth=%s wantSig=%s", auth, wantSig)
	}
}

type mockS3Object struct {
	data       []byte
	sha256Hex  string
	checksum64 string
	etag       string
}

type mockS3Server struct {
	mu          sync.Mutex
	bucket      string
	objects     map[string]mockS3Object
	putCalls    atomic.Int32
	headCalls   atomic.Int32
	getCalls    atomic.Int32
	failPut503s atomic.Int32
	corruptGet  atomic.Bool
	force403    atomic.Bool
	secretEcho  string
}

func (m *mockS3Server) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") || r.Header.Get("X-Amz-Date") == "" {
			http.Error(w, "missing sigv4 "+m.secretEcho, http.StatusForbidden)
			return
		}
		if m.force403.Load() {
			http.Error(w, "access denied "+m.secretEcho, http.StatusForbidden)
			return
		}
		prefix := "/" + m.bucket + "/"
		if !strings.HasPrefix(r.URL.Path, prefix) {
			http.Error(w, "bad bucket path "+r.URL.Path, http.StatusBadRequest)
			return
		}
		key := strings.TrimPrefix(r.URL.Path, prefix)

		switch r.Method {
		case http.MethodPut:
			n := m.putCalls.Add(1)
			if n <= m.failPut503s.Load() {
				http.Error(w, "slow down "+m.secretEcho, http.StatusServiceUnavailable)
				return
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			sum := sha256.Sum256(body)
			sumHex := hex.EncodeToString(sum[:])
			sumB64 := base64.StdEncoding.EncodeToString(sum[:])
			if r.Header.Get("X-Amz-Content-Sha256") != sumHex ||
				r.Header.Get("X-Amz-Checksum-Sha256") != sumB64 ||
				r.Header.Get("X-Amz-Meta-Sha256") != sumHex {
				http.Error(w, "checksum header mismatch", http.StatusBadRequest)
				return
			}
			m.mu.Lock()
			m.objects[key] = mockS3Object{
				data:       body,
				sha256Hex:  sumHex,
				checksum64: sumB64,
				etag:       sumHex[:32],
			}
			m.mu.Unlock()
			w.Header().Set("ETag", `"`+sumHex[:32]+`"`)
			w.WriteHeader(http.StatusOK)

		case http.MethodHead:
			m.headCalls.Add(1)
			if r.Header.Get("X-Amz-Checksum-Mode") != "ENABLED" {
				http.Error(w, "missing x-amz-checksum-mode", http.StatusBadRequest)
				return
			}
			m.mu.Lock()
			obj, ok := m.objects[key]
			m.mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Length", strconvFormatInt(len(obj.data)))
			w.Header().Set("ETag", `"`+obj.etag+`"`)
			w.Header().Set("X-Amz-Meta-Sha256", obj.sha256Hex)
			w.Header().Set("X-Amz-Checksum-Sha256", obj.checksum64)
			w.WriteHeader(http.StatusOK)

		case http.MethodGet:
			m.getCalls.Add(1)
			m.mu.Lock()
			obj, ok := m.objects[key]
			m.mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			out := append([]byte(nil), obj.data...)
			if m.corruptGet.Load() && len(out) > 0 {
				out[0] ^= 0xff
			}
			w.Header().Set("Content-Length", strconvFormatInt(len(out)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(out)

		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}

func strconvFormatInt(n int) string {
	return string(func() []byte {
		if n == 0 {
			return []byte{'0'}
		}
		var buf [20]byte
		i := len(buf)
		for n > 0 {
			i--
			buf[i] = byte('0' + n%10)
			n /= 10
		}
		return buf[i:]
	}())
}

func newTestS3Client(t *testing.T, srv *httptest.Server, bucket, keyID, secret, token string) *Client {
	t.Helper()
	endpoint := strings.TrimPrefix(srv.URL, "http://")
	dir := t.TempDir()
	repoLine := "RESTIC_REPOSITORY=s3:http://" + endpoint + "/" + bucket + "/restic-prefix\n"
	creds := "AWS_ACCESS_KEY_ID=" + keyID + "\nAWS_SECRET_ACCESS_KEY=" + secret + "\nAWS_REGION=us-east-1\n"
	if token != "" {
		creds += "AWS_SESSION_TOKEN=" + token + "\n"
	}
	writeSecretsDir(t, dir, "repository", repoLine, creds)
	cfg, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	client, err := NewClient(cfg, WithRetry(4, time.Millisecond))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return client
}

func TestPutHeadGetRetryMismatchAndRedaction(t *testing.T) {
	const (
		bucket = "choir-test-secret-bucket"
		keyID  = "AKIATESTKEYID999"
		secret = "SuperSecretAccessKey999"
		token  = "TempSessionToken999"
	)
	mock := &mockS3Server{
		bucket:     bucket,
		objects:    map[string]mockS3Object{},
		secretEcho: "echo=" + keyID + " " + secret + " " + token + " " + bucket,
	}
	mock.failPut503s.Store(2)
	srv := httptest.NewServer(mock.handler())
	defer srv.Close()

	client := newTestS3Client(t, srv, bucket, keyID, secret, token)
	ctx := context.Background()

	payload := bytes.Repeat([]byte("sealed-tape-segment-ciphertext-"), 2048)
	sum := sha256.Sum256(payload)
	sumHex := hex.EncodeToString(sum[:])

	localPath := filepath.Join(t.TempDir(), "seg-00000001.seg")
	if err := os.WriteFile(localPath, payload, 0o640); err != nil {
		t.Fatal(err)
	}
	s3Key := "choir-cold/tape-seg/computer-abc/seg-00000001.seg"

	// PutFile retries past two 503s and succeeds on attempt 3.
	if err := client.PutFile(ctx, s3Key, localPath, sumHex, int64(len(payload))); err != nil {
		t.Fatalf("PutFile: %v", err)
	}
	if got := mock.putCalls.Load(); got != 3 {
		t.Fatalf("expected 3 PUT attempts, got %d", got)
	}

	// HeadObject returns metadata on existing object, and Exists=false on 404.
	meta, err := client.HeadObject(ctx, s3Key)
	if err != nil {
		t.Fatalf("HeadObject: %v", err)
	}
	if !meta.Exists || meta.Size != int64(len(payload)) || meta.SHA256 != sumHex || meta.ETag != sumHex[:32] {
		t.Fatalf("unexpected HeadObject meta: %+v", meta)
	}
	missing, err := client.HeadObject(ctx, "choir-cold/tape-seg/computer-abc/missing.seg")
	if err != nil || missing.Exists {
		t.Fatalf("expected Exists=false, nil on 404, got %+v err=%v", missing, err)
	}

	// GetToFile downloads and atomically installs on SHA-256 match.
	dstDir := t.TempDir()
	dstPath := filepath.Join(dstDir, "downloaded.seg")
	n, err := client.GetToFile(ctx, s3Key, dstPath, sumHex)
	if err != nil {
		t.Fatalf("GetToFile: %v", err)
	}
	if n != int64(len(payload)) {
		t.Fatalf("downloaded %d bytes, want %d", n, len(payload))
	}
	gotBytes, err := os.ReadFile(dstPath)
	if err != nil || !bytes.Equal(gotBytes, payload) {
		t.Fatalf("downloaded file mismatch: err=%v len=%d", err, len(gotBytes))
	}

	// GetToFile fails closed on SHA-256 mismatch and removes temp file without creating dstPath.
	mock.corruptGet.Store(true)
	badDstDir := t.TempDir()
	badDst := filepath.Join(badDstDir, "corrupt.seg")
	if _, err := client.GetToFile(ctx, s3Key, badDst, sumHex); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("expected ErrDigestMismatch, got %v", err)
	}
	if _, err := os.Stat(badDst); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no dst file after mismatch, got err=%v", err)
	}
	entries, _ := os.ReadDir(badDstDir)
	if len(entries) != 0 {
		t.Fatalf("expected temp files cleaned up, found %v", entries)
	}
	mock.corruptGet.Store(false)

	// GetToFile returns ErrNotFound on 404.
	if _, err := client.GetToFile(ctx, "choir-cold/missing", filepath.Join(t.TempDir(), "x"), sumHex); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	// Error redaction: 403 error body (and transport URL errors) containing secrets & bucket must be redacted.
	mock.force403.Store(true)
	for name, opErr := range map[string]error{
		"PutFile":    client.PutFile(ctx, s3Key, localPath, sumHex, int64(len(payload))),
		"HeadObject": func() error { _, e := client.HeadObject(ctx, s3Key); return e }(),
		"GetToFile":  func() error { _, e := client.GetToFile(ctx, s3Key, filepath.Join(t.TempDir(), "y"), sumHex); return e }(),
	} {
		if opErr == nil {
			t.Fatalf("%s: expected 403 error", name)
		}
		msg := opErr.Error()
		for _, secretStr := range []string{keyID, secret, token, bucket} {
			if strings.Contains(msg, secretStr) {
				t.Fatalf("%s error leaked %q: %s", name, secretStr, msg)
			}
		}
		if name != "HeadObject" && !strings.Contains(msg, "<redacted>") {
			t.Fatalf("%s error expected <redacted> marker: %s", name, msg)
		}
	}
	// Close server so HeadObject also hits a *url.Error containing the bucket path.
	srv.Close()
	if _, err := client.HeadObject(ctx, s3Key); err == nil {
		t.Fatal("expected error after server closed")
	} else {
		for _, secretStr := range []string{keyID, secret, token, bucket} {
			if strings.Contains(err.Error(), secretStr) {
				t.Fatalf("HeadObject transport error leaked %q: %s", secretStr, err.Error())
			}
		}
		if !strings.Contains(err.Error(), "<redacted>") {
			t.Fatalf("HeadObject transport error expected <redacted>: %s", err.Error())
		}
	}
}
