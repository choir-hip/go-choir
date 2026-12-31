// Command choir-cold-tier tiers aged immutable artifacts (sealed tape-seg
// files, then capture bodies) to S3 after verifying SHA-256 and S3 HEAD
// metadata before evicting the local copy.
//
// It also archives aged projection_batch_recorded append receipts of the
// control database to S3 (receipts) and restores them (rehydrate-receipts).
//
// Usage:
//
//	choir-cold-tier retire-guest-edges --db <reflink> --guest-url <origin> --computer <id> --mode orphan|wm_unused [--dry-run]
//	choir-cold-tier apply-guest-pack-plan [--guest-url http://<guest-ip>:8085] (--plan <file> | --computer <id> --kind <kind> --pack <sha256> [--prefix choir-cold] [--secrets-dir <dir>]) [--max-batches-per-request 16] [--timeout 15m] [--dry-run]
//	choir-cold-tier guest-packs-plan --computer <id> --kind <kind> --pack <sha256> [--prefix choir-cold] [--secrets-dir <dir>] [--out <path>]
//	choir-cold-tier guest-packs --db <sealed-state.db> --computer <id> --kind <kind> [--min-age 720h] [--max-objects-per-pack 5000] [--max-packs N] [--prefix choir-cold] [--dry-run] [--secrets-dir <dir>]
//	choir-cold-tier rehydrate-guest-packs --db <offline-state.db> --computer <id> --kind <kind> [--pack <sha256>] [--prefix choir-cold] [--dry-run] [--secrets-dir <dir>]
//
//	choir-cold-tier tape-seg [--artifacts-root /var/lib/go-choir/platform-artifacts] [--min-age 336h] [--computer <id>[,<id>]] [--max-files N] [--prefix choir-cold] [--dry-run] [--secrets-dir <dir>]
//	choir-cold-tier rehydrate [--artifacts-root ...] [--computer <id>[,<id>]] [--max-files N] [--dry-run] [--secrets-dir <dir>]
//	choir-cold-tier capture-bodies [--artifacts-root ...] [--min-age 720h] [--max-files N] [--time-budget 0] [--workers 16] [--prefix choir-cold] [--dry-run] [--secrets-dir <dir>]
//	choir-cold-tier rehydrate-captures [--artifacts-root ...] [--hash <sha256>[,...]] [--dsn <graph dsn>] [--max-files N] [--prefix choir-cold] [--dry-run] [--secrets-dir <dir>]
//	choir-cold-tier receipts [--dsn <dsn>] [--min-age 336h] [--chunk-rows 50000] [--computer <id>[,<id>]] [--max-chunks N] [--time-budget 15m] [--prefix choir-cold] [--dry-run] [--secrets-dir <dir>]
//	choir-cold-tier rehydrate-receipts [--dsn <dsn>] [--computer <id>[,<id>]] [--max-chunks N] [--dry-run] [--secrets-dir <dir>]
//	choir-cold-tier snapshot-roots [--artifacts-root ...] [--dsn <dsn>] [--min-age 24h] [--computer <id>[,<id>]] [--time-budget 0] [--prefix choir-cold] [--dry-run] [--secrets-dir <dir>]
//
// snapshot-roots copies the restore points older than each computer's newest
// two to S3 and removes the copies whose restore point is gone. It removes no
// local file; corpusd reads the copies back by itself
// (internal/platform/snapshot_root_cold.go).
//
// receipts, rehydrate-receipts and snapshot-roots read the database DSN from --dsn or
// $CHOIR_PG_CONTROL_DSN; the password is never part of it: it comes from the
// credential store (internal/dbcred) and is never printed.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbcred"
	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/s3cold"
	"github.com/yusefmosiah/go-choir/internal/tapestore"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

type listFlag []string

func (l *listFlag) String() string { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		if part = strings.TrimSpace(part); part != "" {
			*l = append(*l, part)
		}
	}
	return nil
}

type s3ColdAdapter struct {
	*s3cold.Client
}

func (a s3ColdAdapter) HeadObject(ctx context.Context, key string) (tapestore.ColdObjectMeta, error) {
	m, err := a.Client.HeadObject(ctx, key)
	if err != nil {
		return tapestore.ColdObjectMeta{}, err
	}
	return tapestore.ColdObjectMeta{
		Exists: m.Exists,
		Size:   m.Size,
		SHA256: m.SHA256,
		ETag:   m.ETag,
	}, nil
}

type dryRunPrefixStore struct {
	prefix string
}

func (d dryRunPrefixStore) Prefix() string { return d.prefix }
func (dryRunPrefixStore) Fetch(context.Context, string, string, string) (int64, error) {
	return 0, errors.New("dry-run store cannot fetch")
}
func (dryRunPrefixStore) PutFile(context.Context, string, string, string, int64) error {
	return errors.New("dry-run store cannot put")
}
func (dryRunPrefixStore) HeadObject(context.Context, string) (tapestore.ColdObjectMeta, error) {
	return tapestore.ColdObjectMeta{}, errors.New("dry-run store cannot head")
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: choir-cold-tier tape-seg|rehydrate|capture-bodies|rehydrate-captures|receipts|rehydrate-receipts|snapshot-roots|guest-packs|guest-packs-plan|apply-guest-pack-plan|retire-guest-edges|rehydrate-guest-packs [flags]")
		return 2
	}
	sub := args[0]
	switch sub {
	case "retire-guest-edges":
		return runRetireGuestEdges(args[1:], stdout, stderr)
	case "apply-guest-pack-plan":
		return runApplyGuestPackPlan(args[1:], stdout, stderr)
	case "guest-packs-plan":
		return runGuestPacksPlan(args[1:], stdout, stderr)
	case "guest-packs", "rehydrate-guest-packs":
		return runGuest(sub, args[1:], stdout, stderr)
	case "tape-seg":
		return runTapeSeg(args[1:], stdout, stderr)
	case "rehydrate":
		return runRehydrate(args[1:], stdout, stderr)
	case "capture-bodies":
		return runCaptureBodies(args[1:], stdout, stderr)
	case "rehydrate-captures":
		return runRehydrateCaptures(args[1:], stdout, stderr)
	case "receipts":
		return runReceipts(args[1:], stdout, stderr)
	case "rehydrate-receipts":
		return runRehydrateReceipts(args[1:], stdout, stderr)
	case "snapshot-roots":
		return runSnapshotRoots(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "choir-cold-tier: unknown subcommand %q (expected tape-seg, rehydrate, capture-bodies, rehydrate-captures, receipts, rehydrate-receipts, snapshot-roots, guest-packs, guest-packs-plan, apply-guest-pack-plan, retire-guest-edges or rehydrate-guest-packs)\n", sub)
		return 2
	}
}

func runTapeSeg(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("choir-cold-tier tape-seg", flag.ContinueOnError)
	fs.SetOutput(stderr)
	artifactsRoot := fs.String("artifacts-root", "/var/lib/go-choir/platform-artifacts", "artifacts root holding tape-seg/")
	minAge := fs.Duration("min-age", tapestore.DefaultTierMinAge, "minimum age of sealed .seg files before tiering")
	var computers listFlag
	fs.Var(&computers, "computer", "computer id; repeat or comma-separate (empty = all computers)")
	maxFiles := fs.Int("max-files", 0, "maximum number of segments to tier in this run (0 = unlimited)")
	timeBudget := fs.Duration("time-budget", 0, "soft wall-clock budget to stop cleanly with exit 0 before starting another segment (0 = unlimited)")
	prefix := fs.String("prefix", s3cold.DefaultColdPrefix, "disjoint S3 prefix for cold-tiered objects")
	dryRun := fs.Bool("dry-run", false, "validate and report eligible segments without uploading or deleting")
	secretsDir := fs.String("secrets-dir", "", "override S3 secrets directory (defaults to CHOIR_S3_SECRETS_DIR, CREDENTIALS_DIRECTORY, or /var/lib/go-choir/secrets/s3-backup)")
	quiet := fs.Bool("quiet", false, "suppress per-segment progress lines on stderr")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*artifactsRoot) == "" {
		fmt.Fprintln(stderr, "choir-cold-tier tape-seg: --artifacts-root must not be empty")
		return 2
	}
	if *minAge < 0 {
		fmt.Fprintln(stderr, "choir-cold-tier tape-seg: --min-age must not be negative")
		return 2
	}
	if *maxFiles < 0 {
		fmt.Fprintln(stderr, "choir-cold-tier tape-seg: --max-files must not be negative")
		return 2
	}
	if *timeBudget < 0 {
		fmt.Fprintln(stderr, "choir-cold-tier tape-seg: --time-budget must not be negative")
		return 2
	}

	var cfg *s3cold.Config
	var err error
	if strings.TrimSpace(*secretsDir) != "" {
		cfg, err = s3cold.LoadConfig(strings.TrimSpace(*secretsDir))
	} else {
		cfg, err = s3cold.LoadConfigFromEnv()
	}

	var store tapestore.ColdSegmentStore
	if err != nil {
		if *dryRun && errors.Is(err, s3cold.ErrNotConfigured) {
			if verr := s3cold.ValidateDisjointPrefix(*prefix, ""); verr != nil {
				fmt.Fprintf(stderr, "choir-cold-tier tape-seg: %v\n", verr)
				return 1
			}
			store = dryRunPrefixStore{prefix: strings.Trim(*prefix, "/")}
		} else {
			fmt.Fprintf(stderr, "choir-cold-tier tape-seg: load S3 config: %v\n", err)
			return 1
		}
	} else {
		client, cerr := s3cold.NewClient(cfg, s3cold.WithColdPrefix(*prefix))
		if cerr != nil {
			fmt.Fprintf(stderr, "choir-cold-tier tape-seg: init S3 client: %v\n", cerr)
			return 1
		}
		store = s3ColdAdapter{client}
	}

	opts := tapestore.TierOptions{
		Computers:    computers,
		MinAge:       *minAge,
		AllowZeroAge: *minAge == 0,
		MaxFiles:     *maxFiles,
		TimeBudget:   *timeBudget,
		DryRun:       *dryRun,
	}
	if !*quiet {
		opts.Progress = func(msg string) {
			fmt.Fprintf(stderr, "choir-cold-tier: %s\n", msg)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Minute)
	defer cancel()

	rep, err := tapestore.TierSealedSegments(ctx, *artifactsRoot, store, opts)
	repOut := rep
	repOut.Results = nil // per-segment progress is written to stderr
	b, _ := json.Marshal(repOut)
	fmt.Fprintln(stdout, string(b))
	if err != nil {
		fmt.Fprintf(stderr, "choir-cold-tier tape-seg: %v\n", err)
		return 1
	}
	return 0
}

func runRehydrate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("choir-cold-tier rehydrate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	artifactsRoot := fs.String("artifacts-root", "/var/lib/go-choir/platform-artifacts", "artifacts root holding tape-seg/")
	var computers listFlag
	fs.Var(&computers, "computer", "computer id; repeat or comma-separate (empty = all computers)")
	maxFiles := fs.Int("max-files", 0, "maximum number of tiered segments to rehydrate (0 = unlimited)")
	dryRun := fs.Bool("dry-run", false, "report tiered segments that would be rehydrated without downloading or modifying disk")
	secretsDir := fs.String("secrets-dir", "", "override S3 secrets directory (defaults to CHOIR_S3_SECRETS_DIR, CREDENTIALS_DIRECTORY, or /var/lib/go-choir/secrets/s3-backup)")
	quiet := fs.Bool("quiet", false, "suppress per-segment progress lines on stderr")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*artifactsRoot) == "" {
		fmt.Fprintln(stderr, "choir-cold-tier rehydrate: --artifacts-root must not be empty")
		return 2
	}
	if *maxFiles < 0 {
		fmt.Fprintln(stderr, "choir-cold-tier rehydrate: --max-files must not be negative")
		return 2
	}

	var fetcher tapestore.ColdFetcher
	if !*dryRun {
		var cfg *s3cold.Config
		var err error
		if strings.TrimSpace(*secretsDir) != "" {
			cfg, err = s3cold.LoadConfig(strings.TrimSpace(*secretsDir))
		} else {
			cfg, err = s3cold.LoadConfigFromEnv()
		}
		if err != nil {
			fmt.Fprintf(stderr, "choir-cold-tier rehydrate: load S3 config: %v\n", err)
			return 1
		}
		client, cerr := s3cold.NewClient(cfg)
		if cerr != nil {
			fmt.Fprintf(stderr, "choir-cold-tier rehydrate: init S3 client: %v\n", cerr)
			return 1
		}
		fetcher = client
	}

	opts := tapestore.RehydrateOptions{
		Computers: computers,
		MaxFiles:  *maxFiles,
		DryRun:    *dryRun,
	}
	if !*quiet {
		opts.Progress = func(msg string) {
			fmt.Fprintf(stderr, "choir-cold-tier: %s\n", msg)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Minute)
	defer cancel()

	rep, err := tapestore.RehydrateTieredSegments(ctx, *artifactsRoot, fetcher, opts)
	repOut := rep
	repOut.Results = nil
	b, _ := json.Marshal(repOut)
	fmt.Fprintln(stdout, string(b))
	if err != nil {
		fmt.Fprintf(stderr, "choir-cold-tier rehydrate: %v\n", err)
		return 1
	}
	return 0
}

// defaultCaptureTierWorkers is how many capture bodies are tiered at once. One
// at a time, each body waits on two or three S3 round trips, and a 25 minute
// pass on Node B moved about 1.5 GiB (2026-12-23).
const defaultCaptureTierWorkers = 16

// dryRunCaptureStore stands in for S3 on a dry run with no credentials: a dry
// run makes no S3 call, so only the prefix is real.
type dryRunCaptureStore struct {
	prefix string
}

func (d dryRunCaptureStore) Prefix() string { return d.prefix }
func (dryRunCaptureStore) GetToFile(context.Context, string, string, string) (int64, error) {
	return 0, errors.New("dry-run store cannot fetch")
}
func (dryRunCaptureStore) PutFile(context.Context, string, string, string, int64) error {
	return errors.New("dry-run store cannot put")
}
func (dryRunCaptureStore) HeadObject(context.Context, string) (s3cold.ObjectMeta, error) {
	return s3cold.ObjectMeta{}, errors.New("dry-run store cannot head")
}

// openCaptureColdStore loads the S3 configuration for a capture-body command.
// On a dry run with no credentials it returns a store that only names the
// prefix; every other failure is returned.
func openCaptureColdStore(secretsDir, prefix string, dryRun bool) (platform.CaptureColdStore, error) {
	var cfg *s3cold.Config
	var err error
	if strings.TrimSpace(secretsDir) != "" {
		cfg, err = s3cold.LoadConfig(strings.TrimSpace(secretsDir))
	} else {
		cfg, err = s3cold.LoadConfigFromEnv()
	}
	if err != nil {
		if dryRun && errors.Is(err, s3cold.ErrNotConfigured) {
			if verr := s3cold.ValidateDisjointPrefix(prefix, ""); verr != nil {
				return nil, verr
			}
			return dryRunCaptureStore{prefix: strings.Trim(prefix, "/")}, nil
		}
		return nil, fmt.Errorf("load S3 config: %w", err)
	}
	client, err := s3cold.NewClient(cfg, s3cold.WithColdPrefix(prefix))
	if err != nil {
		return nil, fmt.Errorf("init S3 client: %w", err)
	}
	return client, nil
}

func runCaptureBodies(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("choir-cold-tier capture-bodies", flag.ContinueOnError)
	fs.SetOutput(stderr)
	artifactsRoot := fs.String("artifacts-root", "/var/lib/go-choir/platform-artifacts", "artifacts root holding capture-bodies/")
	minAge := fs.Duration("min-age", platform.DefaultCaptureTierMinAge, "minimum age of capture bodies before tiering")
	maxFiles := fs.Int("max-files", 0, "maximum number of bodies to tier in this run (0 = unlimited)")
	timeBudget := fs.Duration("time-budget", 0, "soft wall-clock budget to stop cleanly with exit 0 before starting another body (0 = unlimited)")
	workers := fs.Int("workers", defaultCaptureTierWorkers, "bodies tiered at once (at least 1); each holds memory and one S3 connection, inside the unit's MemoryMax")
	prefix := fs.String("prefix", s3cold.DefaultColdPrefix, "disjoint S3 prefix for cold-tiered objects")
	dryRun := fs.Bool("dry-run", false, "validate and report eligible bodies without uploading or deleting")
	secretsDir := fs.String("secrets-dir", "", "override S3 secrets directory (defaults to CHOIR_S3_SECRETS_DIR, CREDENTIALS_DIRECTORY, or /var/lib/go-choir/secrets/s3-backup)")
	quiet := fs.Bool("quiet", false, "suppress per-body progress lines on stderr")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*artifactsRoot) == "" {
		fmt.Fprintln(stderr, "choir-cold-tier capture-bodies: --artifacts-root must not be empty")
		return 2
	}
	if *minAge < 0 || *maxFiles < 0 || *timeBudget < 0 {
		fmt.Fprintln(stderr, "choir-cold-tier capture-bodies: --min-age, --max-files and --time-budget must not be negative")
		return 2
	}
	if *workers < 1 {
		fmt.Fprintln(stderr, "choir-cold-tier capture-bodies: --workers must be at least 1")
		return 2
	}
	store, err := openCaptureColdStore(*secretsDir, *prefix, *dryRun)
	if err != nil {
		fmt.Fprintf(stderr, "choir-cold-tier capture-bodies: %v\n", err)
		return 1
	}
	opts := platform.CaptureTierOptions{
		MinAge:       *minAge,
		AllowZeroAge: *minAge == 0,
		MaxFiles:     *maxFiles,
		TimeBudget:   *timeBudget,
		Workers:      *workers,
		DryRun:       *dryRun,
	}
	if !*quiet {
		opts.Progress = func(msg string) { fmt.Fprintf(stderr, "choir-cold-tier: %s\n", msg) }
	}
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Minute)
	defer cancel()
	rep, err := platform.TierCaptureBodies(ctx, *artifactsRoot, store, opts)
	b, _ := json.Marshal(rep)
	fmt.Fprintln(stdout, string(b))
	if err != nil {
		fmt.Fprintf(stderr, "choir-cold-tier capture-bodies: %v\n", err)
		return 1
	}
	return 0
}

// hostGraphTCPDSN is the graph DSN the host services use (nix/choir-home.nix
// pgGraphDsn): loopback TCP, where nix/postgresql.nix admits the choir role by
// password. The unix socket admits only the OS user of the same name (peer), so
// root cannot use platform.DefaultPGGraphDSN there.
const hostGraphTCPDSN = "postgres://choir@127.0.0.1:5432/graph?sslmode=disable"

// pgPasswordConfigured reports whether dbcred.ApplyPGDSN will find a password:
// CHOIR_PG_PASSWORD_FILE, else $CREDENTIALS_DIRECTORY/choir-pg-password.
func pgPasswordConfigured() bool {
	if strings.TrimSpace(os.Getenv(dbcred.EnvPGPasswordFile)) != "" {
		return true
	}
	if dir := strings.TrimSpace(os.Getenv("CREDENTIALS_DIRECTORY")); dir != "" {
		if _, err := os.Stat(filepath.Join(dir, dbcred.PGCredentialName)); err == nil {
			return true
		}
	}
	return false
}

// resolveGraphDSN is the graph database DSN with its password applied the way
// every host service applies it (dbcred.ApplyPGDSN). The DSN is --dsn, else
// CHOIR_PG_GRAPH_DSN, else, when a PostgreSQL password is configured, the host's
// loopback TCP DSN (a password is meaningless on the peer-authenticated socket),
// else platform.DefaultPGGraphDSN (peer auth as the running OS user). The
// password never appears in an error.
func resolveGraphDSN(flagDSN string) (string, error) {
	d := strings.TrimSpace(flagDSN)
	if d == "" {
		d = strings.TrimSpace(os.Getenv(platform.EnvPGGraphDSN))
	}
	if d == "" {
		if pgPasswordConfigured() {
			d = hostGraphTCPDSN
		} else {
			d = platform.DefaultPGGraphDSN
		}
	}
	full, err := dbcred.ApplyPGDSN(d)
	if err != nil {
		return "", fmt.Errorf("postgres credential: %w", err)
	}
	return full, nil
}

func runRehydrateCaptures(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("choir-cold-tier rehydrate-captures", flag.ContinueOnError)
	fs.SetOutput(stderr)
	artifactsRoot := fs.String("artifacts-root", "/var/lib/go-choir/platform-artifacts", "artifacts root holding capture-bodies/")
	var hashes listFlag
	fs.Var(&hashes, "hash", "capture body sha256; repeat or comma-separate (empty = every body a capture row names that is absent locally, read from --dsn)")
	dsn := fs.String("dsn", "", "graph database DSN for the capture rows, without a password (defaults to CHOIR_PG_GRAPH_DSN, then, with CHOIR_PG_PASSWORD_FILE set, "+hostGraphTCPDSN+", else the peer-auth socket default); the password comes from CHOIR_PG_PASSWORD_FILE or $CREDENTIALS_DIRECTORY/choir-pg-password; not used with --hash")
	maxFiles := fs.Int("max-files", 0, "maximum number of bodies to rehydrate (0 = unlimited)")
	prefix := fs.String("prefix", s3cold.DefaultColdPrefix, "S3 prefix the bodies were tiered under")
	dryRun := fs.Bool("dry-run", false, "report bodies that would be rehydrated without downloading or modifying disk")
	secretsDir := fs.String("secrets-dir", "", "override S3 secrets directory (defaults to CHOIR_S3_SECRETS_DIR, CREDENTIALS_DIRECTORY, or /var/lib/go-choir/secrets/s3-backup)")
	quiet := fs.Bool("quiet", false, "suppress per-body progress lines on stderr")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*artifactsRoot) == "" {
		fmt.Fprintln(stderr, "choir-cold-tier rehydrate-captures: --artifacts-root must not be empty")
		return 2
	}
	if *maxFiles < 0 {
		fmt.Fprintln(stderr, "choir-cold-tier rehydrate-captures: --max-files must not be negative")
		return 2
	}
	var client platform.CaptureColdClient
	if !*dryRun {
		store, err := openCaptureColdStore(*secretsDir, *prefix, false)
		if err != nil {
			fmt.Fprintf(stderr, "choir-cold-tier rehydrate-captures: %v\n", err)
			return 1
		}
		client = store
	} else if verr := s3cold.ValidateDisjointPrefix(*prefix, ""); verr != nil {
		fmt.Fprintf(stderr, "choir-cold-tier rehydrate-captures: %v\n", verr)
		return 1
	} else {
		client = dryRunCaptureStore{prefix: strings.Trim(*prefix, "/")}
	}

	var db *sql.DB
	if len(hashes) == 0 {
		d, err := resolveGraphDSN(*dsn)
		if err != nil {
			fmt.Fprintf(stderr, "choir-cold-tier rehydrate-captures: %v\n", err)
			return 1
		}
		db, err = dbx.OpenPostgres(d, dbx.PGOptions{MaxOpenConns: 2, MaxIdleConns: 1})
		if err != nil {
			fmt.Fprintf(stderr, "choir-cold-tier rehydrate-captures: open graph database: %v\n", err)
			return 1
		}
		defer db.Close()
	}
	opts := platform.CaptureRehydrateOptions{Hashes: hashes, MaxFiles: *maxFiles, DryRun: *dryRun}
	if !*quiet {
		opts.Progress = func(msg string) { fmt.Fprintf(stderr, "choir-cold-tier: %s\n", msg) }
	}
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Minute)
	defer cancel()
	rep, err := platform.RehydrateCaptureBodies(ctx, *artifactsRoot, db, client, opts)
	b, _ := json.Marshal(rep)
	fmt.Fprintln(stdout, string(b))
	if err != nil {
		fmt.Fprintf(stderr, "choir-cold-tier rehydrate-captures: %v\n", err)
		return 1
	}
	return 0
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// openControlDB opens the control database. The DSN carries no password: it
// is applied from the credential store, and an error never repeats the DSN.
func openControlDB(dsn string) (*sql.DB, error) {
	applied, err := dbcred.ApplyPGDSN(dsn)
	if err != nil {
		return nil, err
	}
	db, err := dbx.OpenPostgres(applied, dbx.PGOptions{MaxOpenConns: 4, MaxIdleConns: 2})
	if err != nil {
		return nil, errors.New("open control database: connection refused or invalid DSN")
	}
	return db, nil
}

func loadS3Config(secretsDir string) (*s3cold.Config, error) {
	if strings.TrimSpace(secretsDir) != "" {
		return s3cold.LoadConfig(strings.TrimSpace(secretsDir))
	}
	return s3cold.LoadConfigFromEnv()
}

func runReceipts(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("choir-cold-tier receipts", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dsn := fs.String("dsn", envOr(platform.EnvPGControlDSN, platform.DefaultPGControlDSN), "platform control database DSN (the password comes from the credential store)")
	minAge := fs.Duration("min-age", platform.DefaultReceiptArchiveMinAge, "hot window: receipts younger than this are never archived")
	chunkRows := fs.Int("chunk-rows", platform.DefaultReceiptArchiveChunkRows, "rows per S3 object and per delete transaction")
	var computers listFlag
	fs.Var(&computers, "computer", "computer id; repeat or comma-separate (empty = all computers)")
	maxChunks := fs.Int("max-chunks", 0, "maximum number of objects to archive in this run (0 = unlimited)")
	timeBudget := fs.Duration("time-budget", 0, "soft wall-clock budget to stop cleanly with exit 0 before starting another object (0 = unlimited)")
	prefix := fs.String("prefix", s3cold.DefaultColdPrefix, "disjoint S3 prefix for cold-tiered objects")
	dryRun := fs.Bool("dry-run", false, "count eligible receipts without uploading or deleting")
	secretsDir := fs.String("secrets-dir", "", "override S3 secrets directory (defaults to CHOIR_S3_SECRETS_DIR, CREDENTIALS_DIRECTORY, or /var/lib/go-choir/secrets/s3-backup)")
	quiet := fs.Bool("quiet", false, "suppress per-object progress lines on stderr")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *minAge < 0 || *chunkRows < 0 || *maxChunks < 0 || *timeBudget < 0 {
		fmt.Fprintln(stderr, "choir-cold-tier receipts: --min-age, --chunk-rows, --max-chunks and --time-budget must not be negative")
		return 2
	}

	var store tapestore.ColdSegmentStore
	cfg, err := loadS3Config(*secretsDir)
	switch {
	case err == nil:
		client, cerr := s3cold.NewClient(cfg, s3cold.WithColdPrefix(*prefix))
		if cerr != nil {
			fmt.Fprintf(stderr, "choir-cold-tier receipts: init S3 client: %v\n", cerr)
			return 1
		}
		store = s3ColdAdapter{client}
	case *dryRun && errors.Is(err, s3cold.ErrNotConfigured):
		if verr := s3cold.ValidateDisjointPrefix(*prefix, ""); verr != nil {
			fmt.Fprintf(stderr, "choir-cold-tier receipts: %v\n", verr)
			return 1
		}
		store = dryRunPrefixStore{prefix: strings.Trim(*prefix, "/")}
	default:
		fmt.Fprintf(stderr, "choir-cold-tier receipts: load S3 config: %v\n", err)
		return 1
	}

	db, err := openControlDB(*dsn)
	if err != nil {
		fmt.Fprintf(stderr, "choir-cold-tier receipts: %v\n", err)
		return 1
	}
	defer db.Close()

	opts := platform.ReceiptArchiveOptions{
		Computers:    computers,
		MinAge:       *minAge,
		AllowZeroAge: *minAge == 0,
		ChunkRows:    *chunkRows,
		MaxChunks:    *maxChunks,
		TimeBudget:   *timeBudget,
		DryRun:       *dryRun,
	}
	if !*quiet {
		opts.Progress = func(msg string) { fmt.Fprintf(stderr, "choir-cold-tier: %s\n", msg) }
	}
	// The budget is soft (it stops before the next object); the context is the
	// hard bound beyond it.
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Minute)
	defer cancel()
	rep, err := platform.ArchiveAppendReceipts(ctx, db, store, opts)
	b, _ := json.Marshal(rep)
	fmt.Fprintln(stdout, string(b))
	if err != nil {
		fmt.Fprintf(stderr, "choir-cold-tier receipts: %v\n", err)
		return 1
	}
	return 0
}

func runRehydrateReceipts(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("choir-cold-tier rehydrate-receipts", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dsn := fs.String("dsn", envOr(platform.EnvPGControlDSN, platform.DefaultPGControlDSN), "platform control database DSN (the password comes from the credential store)")
	var computers listFlag
	fs.Var(&computers, "computer", "computer id; repeat or comma-separate (empty = all computers)")
	maxChunks := fs.Int("max-chunks", 0, "maximum number of objects to restore in this run (0 = unlimited)")
	dryRun := fs.Bool("dry-run", false, "report archived objects that would be restored without downloading or writing")
	secretsDir := fs.String("secrets-dir", "", "override S3 secrets directory (defaults to CHOIR_S3_SECRETS_DIR, CREDENTIALS_DIRECTORY, or /var/lib/go-choir/secrets/s3-backup)")
	quiet := fs.Bool("quiet", false, "suppress per-object progress lines on stderr")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *maxChunks < 0 {
		fmt.Fprintln(stderr, "choir-cold-tier rehydrate-receipts: --max-chunks must not be negative")
		return 2
	}
	var fetcher tapestore.ColdFetcher
	if !*dryRun {
		cfg, err := loadS3Config(*secretsDir)
		if err != nil {
			fmt.Fprintf(stderr, "choir-cold-tier rehydrate-receipts: load S3 config: %v\n", err)
			return 1
		}
		client, cerr := s3cold.NewClient(cfg)
		if cerr != nil {
			fmt.Fprintf(stderr, "choir-cold-tier rehydrate-receipts: init S3 client: %v\n", cerr)
			return 1
		}
		fetcher = client
	}
	db, err := openControlDB(*dsn)
	if err != nil {
		fmt.Fprintf(stderr, "choir-cold-tier rehydrate-receipts: %v\n", err)
		return 1
	}
	defer db.Close()
	opts := platform.ReceiptRehydrateOptions{Computers: computers, MaxChunks: *maxChunks, DryRun: *dryRun}
	if !*quiet {
		opts.Progress = func(msg string) { fmt.Fprintf(stderr, "choir-cold-tier: %s\n", msg) }
	}
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Minute)
	defer cancel()
	rep, err := platform.RehydrateAppendReceipts(ctx, db, fetcher, opts)
	b, _ := json.Marshal(rep)
	fmt.Fprintln(stdout, string(b))
	if err != nil {
		fmt.Fprintf(stderr, "choir-cold-tier rehydrate-receipts: %v\n", err)
		return 1
	}
	return 0
}

func runSnapshotRoots(args []string, stdout, stderr io.Writer) int {
	const name = "choir-cold-tier snapshot-roots"
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	artifactsRoot := fs.String("artifacts-root", "/var/lib/go-choir/platform-artifacts", "artifacts root holding sha256/file-cas-chunks/")
	dsn := fs.String("dsn", envOr(platform.EnvPGControlDSN, platform.DefaultPGControlDSN), "platform control database DSN (the password comes from the credential store)")
	minAge := fs.Duration("min-age", platform.DefaultSnapshotRootArchiveMinAge, "least age of a restore point to archive")
	var computers listFlag
	fs.Var(&computers, "computer", "computer id; repeat or comma-separate (empty = all computers)")
	timeBudget := fs.Duration("time-budget", 0, "soft wall-clock budget to stop cleanly with exit 0 before starting another object (0 = unlimited)")
	prefix := fs.String("prefix", s3cold.DefaultColdPrefix, "disjoint S3 prefix for cold-tiered objects")
	dryRun := fs.Bool("dry-run", false, "list what would be archived or expired without any S3 call")
	secretsDir := fs.String("secrets-dir", "", "override S3 secrets directory (defaults to CHOIR_S3_SECRETS_DIR, CREDENTIALS_DIRECTORY, or /var/lib/go-choir/secrets/s3-backup)")
	quiet := fs.Bool("quiet", false, "suppress progress lines on stderr")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*artifactsRoot) == "" || *minAge < 0 || *timeBudget < 0 {
		fmt.Fprintf(stderr, "%s: --artifacts-root must be set, and --min-age and --time-budget must not be negative\n", name)
		return 2
	}
	var store platform.SnapshotRootColdStore
	if !*dryRun {
		cfg, err := loadS3Config(*secretsDir)
		if err != nil {
			fmt.Fprintf(stderr, "%s: load S3 config: %v\n", name, err)
			return 1
		}
		client, err := s3cold.NewClient(cfg, s3cold.WithColdPrefix(*prefix))
		if err != nil {
			fmt.Fprintf(stderr, "%s: init S3 client: %v\n", name, err)
			return 1
		}
		store = client
	}
	db, err := openControlDB(*dsn)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", name, err)
		return 1
	}
	defer db.Close()
	opts := platform.SnapshotRootArchiveOptions{Computers: computers, MinAge: *minAge, AllowZeroAge: *minAge == 0, TimeBudget: *timeBudget, DryRun: *dryRun}
	if !*quiet {
		opts.Progress = func(msg string) { fmt.Fprintf(stderr, "choir-cold-tier: %s\n", msg) }
	}
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Minute)
	defer cancel()
	rep, err := platform.ArchiveSnapshotRoots(ctx, db, *artifactsRoot, store, opts)
	b, _ := json.Marshal(rep)
	fmt.Fprintln(stdout, string(b))
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", name, err)
		return 1
	}
	return 0
}
