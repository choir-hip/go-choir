// Package s3cold provides a pure-Go standard-library AWS SigV4 S3 client and
// station-B1 credential loader for cold-tier object storage.
package s3cold

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	// DefaultSecretsDir is the host secrets directory shared with station B1
	// (scripts/choir-pgbackrest-conf, scripts/choir-s3-restic).
	DefaultSecretsDir = "/var/lib/go-choir/secrets/s3-backup"
	// DefaultColdPrefix is the S3 object prefix reserved for cold-tiered objects.
	DefaultColdPrefix = "choir-cold"
	// EnvSecretsDir overrides the secrets directory lookup.
	EnvSecretsDir = "CHOIR_S3_SECRETS_DIR"
)

// ErrNotConfigured indicates that S3 cold-store credential files are absent.
var ErrNotConfigured = errors.New("s3cold: S3 credentials not configured")

var (
	credLineRE      = regexp.MustCompile(`^([A-Z][A-Z0-9_]*)=(.*)$`)
	awsRegionHostRE = regexp.MustCompile(`^s3[.-]([a-z0-9-]+)\.amazonaws\.com(\.cn)?(:[0-9]+)?$`)
)

// Config holds the parsed S3 cold-store configuration and credentials.
type Config struct {
	Scheme          string
	Endpoint        string
	Bucket          string
	ResticPrefix    string
	ColdPrefix      string
	Region          string
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
	PathStyle       bool
	RepoRaw         string
}

// LoadConfigFromEnv resolves the S3 credentials directory from
// $CHOIR_S3_SECRETS_DIR, $CREDENTIALS_DIRECTORY (systemd LoadCredential), or
// DefaultSecretsDir, and parses repository + s3-credentials.
func LoadConfigFromEnv() (*Config, error) {
	if dir := strings.TrimSpace(os.Getenv(EnvSecretsDir)); dir != "" {
		return LoadConfig(dir)
	}
	if credDir := strings.TrimSpace(os.Getenv("CREDENTIALS_DIRECTORY")); credDir != "" {
		repoPresent := fileExists(filepath.Join(credDir, "s3-repository")) || fileExists(filepath.Join(credDir, "repository"))
		credsPresent := fileExists(filepath.Join(credDir, "s3-credentials"))
		if repoPresent || credsPresent {
			return LoadConfig(credDir)
		}
	}
	return LoadConfig(DefaultSecretsDir)
}

func fileExists(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && !info.IsDir()
}

// LoadConfig loads and validates S3 configuration from dir.
// It checks s3-repository (preferred in shared systemd credential dirs like
// corpusd) or repository, and s3-credentials, matching the exact file formats
// of scripts/choir-pgbackrest-conf and scripts/choir-s3-restic.
func LoadConfig(dir string) (*Config, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, fmt.Errorf("%w: empty secrets directory", ErrNotConfigured)
	}
	repoFile := "repository"
	if fileExists(filepath.Join(dir, "s3-repository")) {
		repoFile = "s3-repository"
	}
	repoPath := filepath.Join(dir, repoFile)
	credPath := filepath.Join(dir, "s3-credentials")

	repoExists := fileExists(repoPath)
	credExists := fileExists(credPath)
	if !repoExists && !credExists {
		return nil, fmt.Errorf("%w: missing %s and s3-credentials in secrets directory", ErrNotConfigured, repoFile)
	}
	if !repoExists {
		return nil, fmt.Errorf("s3cold: %s is missing in secrets directory", repoFile)
	}
	if !credExists {
		return nil, fmt.Errorf("s3cold: s3-credentials is missing in secrets directory")
	}

	repoRawBytes, err := os.ReadFile(repoPath)
	if err != nil {
		return nil, fmt.Errorf("s3cold: read %s: %w", repoFile, err)
	}
	credRawBytes, err := os.ReadFile(credPath)
	if err != nil {
		return nil, fmt.Errorf("s3cold: read s3-credentials: %w", err)
	}

	cfg := &Config{
		ColdPrefix: DefaultColdPrefix,
	}
	// Parse credentials first so any error from repository parsing can redact
	// credential values as well.
	if err := parseS3Credentials(string(credRawBytes), cfg); err != nil {
		return nil, cfg.redactErr(err)
	}
	if err := parseRepository(string(repoRawBytes), repoFile, cfg); err != nil {
		return nil, cfg.redactErr(err)
	}
	if cfg.Region == "" {
		if m := awsRegionHostRE.FindStringSubmatch(strings.ToLower(cfg.Endpoint)); len(m) >= 2 {
			cfg.Region = m[1]
		}
	}
	if cfg.Region == "" {
		return nil, cfg.redactErr(errors.New("s3cold: s3-credentials: no region (add AWS_REGION; repository host does not name one)"))
	}
	cfg.PathStyle = shouldUsePathStyle(cfg.Scheme, cfg.Endpoint, cfg.Bucket)
	if err := ValidateDisjointPrefix(cfg.ColdPrefix, cfg.ResticPrefix); err != nil {
		return nil, cfg.redactErr(err)
	}
	return cfg, nil
}

// ValidateDisjointPrefix ensures coldPrefix is valid and does not overlap or
// lie inside resticPrefix or choir-pgbackrest.
func ValidateDisjointPrefix(coldPrefix, resticPrefix string) error {
	cp := strings.Trim(coldPrefix, "/")
	if cp == "" {
		return errors.New("s3cold: cold prefix must not be empty")
	}
	for _, seg := range strings.Split(cp, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("s3cold: invalid cold prefix %q", coldPrefix)
		}
		for i := 0; i < len(seg); i++ {
			c := seg[i]
			if c <= ' ' || c == 0x7f {
				return fmt.Errorf("s3cold: cold prefix %q contains whitespace or control characters", coldPrefix)
			}
		}
	}
	rp := strings.Trim(resticPrefix, "/")
	if rp != "" {
		if prefixesOverlap(cp, rp) {
			return fmt.Errorf("s3cold: cold prefix %q overlaps restic prefix", cp)
		}
	} else {
		// When restic sits at the bucket root, refuse restic's own top-level dirs
		// (and any nested paths beneath them).
		for _, rootDir := range []string{"data", "index", "keys", "locks", "snapshots", "config"} {
			if prefixesOverlap(cp, rootDir) {
				return fmt.Errorf("s3cold: cold prefix %q collides with restic root layout", cp)
			}
		}
	}
	if prefixesOverlap(cp, "choir-pgbackrest") {
		return fmt.Errorf("s3cold: cold prefix %q overlaps choir-pgbackrest", cp)
	}
	return nil
}

func prefixesOverlap(a, b string) bool {
	if a == b {
		return true
	}
	return strings.HasPrefix(a+"/", b+"/") || strings.HasPrefix(b+"/", a+"/")
}

func parseRepository(raw, fileLabel string, cfg *Config) error {
	if strings.ContainsRune(raw, '\r') {
		return fmt.Errorf("s3cold: %s: carriage return is not allowed", fileLabel)
	}
	trimmed := strings.TrimSuffix(raw, "\n")
	if strings.ContainsRune(trimmed, '\n') {
		return fmt.Errorf("s3cold: %s: more than one line", fileLabel)
	}
	if strings.TrimSpace(trimmed) == "" {
		return fmt.Errorf("s3cold: %s: file is empty", fileLabel)
	}
	if !strings.HasPrefix(trimmed, "RESTIC_REPOSITORY=s3:") {
		return fmt.Errorf("s3cold: %s: expected single line RESTIC_REPOSITORY=s3:<...>", fileLabel)
	}
	repoVal := strings.TrimPrefix(trimmed, "RESTIC_REPOSITORY=")
	cfg.RepoRaw = repoVal
	rest := strings.TrimPrefix(repoVal, "s3:")
	if rest == "" || strings.ContainsAny(rest, " \t\"'") {
		return fmt.Errorf("s3cold: %s: repository value is empty or contains spaces/quotes", fileLabel)
	}

	scheme := "https"
	if idx := strings.Index(rest, "://"); idx >= 0 {
		scheme = strings.ToLower(rest[:idx])
		rest = rest[idx+3:]
		if scheme != "https" && scheme != "http" {
			return fmt.Errorf("s3cold: %s: unsupported URL scheme %q", fileLabel, scheme)
		}
	}
	slash := strings.IndexByte(rest, '/')
	if slash <= 0 {
		return fmt.Errorf("s3cold: %s: no host/bucket in repository string", fileLabel)
	}
	host := rest[:slash]
	after := rest[slash+1:]
	if after == "" {
		return fmt.Errorf("s3cold: %s: no bucket in repository string", fileLabel)
	}
	bucket := after
	resticPrefix := ""
	if bSlash := strings.IndexByte(after, '/'); bSlash >= 0 {
		bucket = after[:bSlash]
		resticPrefix = strings.Trim(after[bSlash+1:], "/")
	}
	if bucket == "" {
		return fmt.Errorf("s3cold: %s: no bucket in repository string", fileLabel)
	}
	if !validHostOrBucket(host, true) || !validHostOrBucket(bucket, false) {
		return fmt.Errorf("s3cold: %s: host or bucket has disallowed characters", fileLabel)
	}
	if scheme == "http" && !isLoopbackHost(host) {
		return fmt.Errorf("s3cold: %s: plaintext HTTP is allowed only for loopback test servers", fileLabel)
	}
	cfg.Scheme = scheme
	cfg.Endpoint = host
	cfg.Bucket = bucket
	cfg.ResticPrefix = resticPrefix
	return nil
}

func validHostOrBucket(s string, allowBrackets bool) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == ':', c == '_', c == '-':
		case allowBrackets && (c == '[' || c == ']'):
		default:
			return false
		}
	}
	return true
}

func isLoopbackHost(hostPort string) bool {
	host := hostPort
	if h, _, err := net.SplitHostPort(hostPort); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func shouldUsePathStyle(scheme, endpoint, bucket string) bool {
	if strings.Contains(bucket, ".") || scheme == "http" {
		return true
	}
	if _, _, err := net.SplitHostPort(endpoint); err == nil {
		return true
	}
	host := strings.Trim(endpoint, "[]")
	if strings.EqualFold(host, "localhost") || net.ParseIP(host) != nil {
		return true
	}
	lower := strings.ToLower(host)
	if !strings.HasSuffix(lower, ".amazonaws.com") && !strings.HasSuffix(lower, ".amazonaws.com.cn") {
		return true
	}
	return false
}

func parseS3Credentials(raw string, cfg *Config) error {
	if strings.ContainsRune(raw, '\r') {
		return errors.New("s3cold: s3-credentials: carriage return is not allowed")
	}
	if strings.TrimSpace(raw) == "" {
		return errors.New("s3cold: s3-credentials: file is empty")
	}
	seen := map[string]bool{}
	var defaultRegion string
	lines := strings.Split(raw, "\n")
	for i, line := range lines {
		ln := i + 1
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		m := credLineRE.FindStringSubmatch(line)
		if m == nil {
			return fmt.Errorf("s3cold: s3-credentials: line %d is not NAME=value", ln)
		}
		name, val := m[1], m[2]
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		if val == "" {
			return fmt.Errorf("s3cold: s3-credentials: line %d has an empty value", ln)
		}
		if strings.ContainsAny(val, " \t\n\r\"'") {
			return fmt.Errorf("s3cold: s3-credentials: line %d has whitespace or quote in value", ln)
		}
		if seen[name] {
			return fmt.Errorf("s3cold: s3-credentials: line %d repeats %s", ln, name)
		}
		seen[name] = true
		switch name {
		case "AWS_ACCESS_KEY_ID":
			cfg.AccessKeyID = val
		case "AWS_SECRET_ACCESS_KEY":
			cfg.SecretAccessKey = val
		case "AWS_SESSION_TOKEN":
			cfg.SessionToken = val
		case "AWS_REGION":
			cfg.Region = val
		case "AWS_DEFAULT_REGION":
			defaultRegion = val
		default:
			return fmt.Errorf("s3cold: s3-credentials: line %d names disallowed variable %s", ln, name)
		}
	}
	if cfg.Region == "" {
		cfg.Region = defaultRegion
	}
	if cfg.AccessKeyID == "" {
		return errors.New("s3cold: s3-credentials: AWS_ACCESS_KEY_ID is missing")
	}
	if cfg.SecretAccessKey == "" {
		return errors.New("s3cold: s3-credentials: AWS_SECRET_ACCESS_KEY is missing")
	}
	return nil
}

// redact replaces every sensitive credential and bucket/repository identifier in
// s with "<redacted>".
func (c *Config) redact(s string) string {
	if c == nil || s == "" {
		return s
	}
	// Replace longer strings first so a composite repo string is redacted whole
	// before its bucket/endpoint components.
	secrets := []string{
		c.SecretAccessKey,
		c.SessionToken,
		c.RepoRaw,
		c.AccessKeyID,
		c.Bucket,
	}
	for _, v := range secrets {
		if v != "" {
			s = strings.ReplaceAll(s, v, "<redacted>")
		}
	}
	return s
}

type redactedError struct {
	msg      string
	sentinel error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.sentinel }

func (c *Config) redactErr(err error) error {
	if err == nil || c == nil {
		return err
	}
	msg := c.redact(err.Error())
	var sentinel error
	for _, s := range []error{ErrNotConfigured, ErrNotFound, ErrDigestMismatch} {
		if errors.Is(err, s) {
			sentinel = s
			break
		}
	}
	if msg == err.Error() {
		return err
	}
	return &redactedError{msg: msg, sentinel: sentinel}
}
