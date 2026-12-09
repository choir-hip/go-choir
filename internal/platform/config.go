package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	DefaultPort = "8086"
	// DefaultPGControlDSN and DefaultPGGraphDSN are the host PostgreSQL
	// databases (build sheet decision 11): control is Store A (events,
	// checkpoints, routes), graph is Store B (object graph, publication).
	// The password comes from dbcred.ApplyPGDSN, never from the DSN.
	DefaultPGControlDSN = "host=/run/postgresql dbname=control user=choir sslmode=disable"
	DefaultPGGraphDSN   = "host=/run/postgresql dbname=graph user=choir sslmode=disable"
	// EnvPGControlDSN and EnvPGGraphDSN name the DSN variables.
	EnvPGControlDSN = "CHOIR_PG_CONTROL_DSN"
	EnvPGGraphDSN   = "CHOIR_PG_GRAPH_DSN"
	// EnvPGJobsDSN names the builder job queue's database (internal/jobqueue);
	// corpusd is its only client.
	EnvPGJobsDSN         = "CHOIR_PG_JOBS_DSN"
	DefaultPGJobsDSN     = "host=/run/postgresql dbname=jobs user=choir sslmode=disable"
	DefaultArtifactsRoot = "/var/lib/go-choir/platform-artifacts"
	// DefaultFrontImportancePath is where the host front-importance timer
	// writes its scores (cmd/front-importance).
	DefaultFrontImportancePath = "/var/lib/go-choir/front-importance/scores.json"
)

type Config struct {
	Port                  string
	ControlDSN            string
	GraphDSN              string
	JobsDSN               string
	ArtifactsRoot         string
	SigningKeyPath        string
	KeyEscrowKeyPath      string
	KeyEscrowOperatorsRaw string
	// PlatformOperatorsRaw names the platform operators of the break-glass
	// package yank and forced update (F1): name:token,...
	PlatformOperatorsRaw string
	// PlatformOperatorUsersRaw is CHOIR_PLATFORM_OPERATOR_USERS: the account
	// ids (comma-separated) that hold the platform operator role and act
	// from their own signed-in session. Supplied at deploy, never in the
	// repo (docs/design/platform-operator-account-2026-11-06.md).
	PlatformOperatorUsersRaw string
	VmctlURL                 string
	ArtifactGCMode           string
	ArtifactGCGrace          string
	ArtifactGCInterval       string
	ArtifactGCMaxDeletes     string
	ArtifactGCMaxBytes       string
	// ArtifactGCNamespaces is PLATFORM_ARTIFACT_GC_ACTIVE_NAMESPACES: the
	// comma list an active run may delete from (ParseArtifactGCNamespaces).
	ArtifactGCNamespaces string
	// TapeSweepMode is PLATFORM_TAPE_SWEEP_MODE: dry-run (default), active
	// (apply admitted) or off. TapeSweepArchiveDir is
	// PLATFORM_TAPE_SWEEP_ARCHIVE_DIR (default <artifacts>/tape-sweep-archive).
	TapeSweepMode       string
	TapeSweepArchiveDir string
	// TapeSegments is PLATFORM_TAPE_SEGMENTS: off (default) or write. Write
	// puts projection batch events, payloads and their pin receipts in the
	// computer's tape segment instead of one file each (tape_segments_write.go).
	TapeSegments string
	// AutopaperOwnersRaw is CORPUSD_AUTOPAPER_OWNERS: comma-separated owner
	// ids whose auto stories the front list shows; unset shows every
	// owner's (ParseAutopaperOwners).
	AutopaperOwnersRaw string
	// PublicBaseURL is CORPUSD_PUBLIC_BASE_URL: the host a published
	// piece's read_url names (default https://choir.news).
	PublicBaseURL string
	// FrontImportancePath is CORPUSD_FRONT_IMPORTANCE_PATH: the scores file
	// the host front-importance timer writes (cmd/front-importance). The
	// front list attaches its scores read-only; a missing or bad file
	// leaves the list unchanged.
	FrontImportancePath string
}

// The key files the file store holds: the platform signing key and the key
// escrow's private key (its sealed copy is "<key>.sealed", beside it:
// keyescrow.SealedPathFor), three files in all. They are in the artifacts
// root unless CORPUSD_KEY_DIR names another directory; the files' own settings
// (PLATFORM_SIGNING_KEY_PATH, CHOIR_KEY_ESCROW_KEY_PATH) win over it.
const (
	EnvKeyDir      = "CORPUSD_KEY_DIR"
	SigningKeyName = "signing-key"
	EscrowKeyName  = "key-escrow-key"
)

// KeyDir is where the key files are.
func KeyDir() string {
	if v := strings.TrimSpace(os.Getenv(EnvKeyDir)); v != "" {
		return v
	}
	return envOr("CORPUSD_ARTIFACTS_ROOT", DefaultArtifactsRoot)
}

func signingKeyFromEnv() string {
	return envOr("PLATFORM_SIGNING_KEY_PATH", filepath.Join(KeyDir(), SigningKeyName))
}
func escrowKeyFromEnv() string {
	return envOr("CHOIR_KEY_ESCROW_KEY_PATH", filepath.Join(KeyDir(), EscrowKeyName))
}

// DefaultSigningKeyPath and DefaultEscrowKeyPath are what the settings default to
// (the operator commands use them).
func DefaultSigningKeyPath() string { return signingKeyFromEnv() }
func DefaultEscrowKeyPath() string  { return escrowKeyFromEnv() }

func LoadConfig() (*Config, error) {
	cfg := &Config{
		Port:                     envOr("CORPUSD_PORT", DefaultPort),
		ControlDSN:               envOr(EnvPGControlDSN, DefaultPGControlDSN),
		GraphDSN:                 envOr(EnvPGGraphDSN, DefaultPGGraphDSN),
		JobsDSN:                  envOr(EnvPGJobsDSN, DefaultPGJobsDSN),
		ArtifactsRoot:            envOr("CORPUSD_ARTIFACTS_ROOT", DefaultArtifactsRoot),
		SigningKeyPath:           signingKeyFromEnv(),
		KeyEscrowKeyPath:         escrowKeyFromEnv(),
		KeyEscrowOperatorsRaw:    os.Getenv("CHOIR_KEY_ESCROW_OPERATORS"),
		PlatformOperatorsRaw:     os.Getenv("CHOIR_PLATFORM_OPERATORS"),
		PlatformOperatorUsersRaw: os.Getenv("CHOIR_PLATFORM_OPERATOR_USERS"),
		VmctlURL:                 os.Getenv("CORPUSD_VMCTL_URL"),
		ArtifactGCMode:           os.Getenv("PLATFORM_ARTIFACT_GC_MODE"),
		ArtifactGCGrace:          os.Getenv("PLATFORM_ARTIFACT_GC_GRACE"),
		ArtifactGCInterval:       os.Getenv("PLATFORM_ARTIFACT_GC_INTERVAL"),
		ArtifactGCMaxDeletes:     os.Getenv("PLATFORM_ARTIFACT_GC_MAX_DELETES"),
		ArtifactGCMaxBytes:       os.Getenv("PLATFORM_ARTIFACT_GC_MAX_BYTES"),
		ArtifactGCNamespaces:     os.Getenv("PLATFORM_ARTIFACT_GC_ACTIVE_NAMESPACES"),
		TapeSweepMode:            os.Getenv("PLATFORM_TAPE_SWEEP_MODE"),
		TapeSweepArchiveDir:      os.Getenv("PLATFORM_TAPE_SWEEP_ARCHIVE_DIR"),
		TapeSegments:             os.Getenv("PLATFORM_TAPE_SEGMENTS"),
		AutopaperOwnersRaw:       os.Getenv("CORPUSD_AUTOPAPER_OWNERS"),
		PublicBaseURL:            os.Getenv("CORPUSD_PUBLIC_BASE_URL"),
		FrontImportancePath:      envOr("CORPUSD_FRONT_IMPORTANCE_PATH", DefaultFrontImportancePath),
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) validate() error {
	if c.Port == "" {
		return fmt.Errorf("platform config: CORPUSD_PORT must not be empty")
	}
	if c.ControlDSN == "" || c.GraphDSN == "" {
		return fmt.Errorf("platform config: %s and %s must not be empty", EnvPGControlDSN, EnvPGGraphDSN)
	}
	if c.ArtifactsRoot == "" {
		return fmt.Errorf("platform config: CORPUSD_ARTIFACTS_ROOT must not be empty")
	}
	return nil
}

func (c *Config) EnsureDirs() error {
	// Platform artifacts are content-addressed below this root.
	if err := os.MkdirAll(filepath.Join(c.ArtifactsRoot, "sha256"), 0o750); err != nil {
		return fmt.Errorf("platform config: create artifacts root: %w", err)
	}
	return nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
