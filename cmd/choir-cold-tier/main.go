// Command choir-cold-tier tiers aged immutable artifacts (starting with sealed
// tape-seg files) to S3 after verifying SHA-256 and S3 HEAD metadata before
// evicting the local copy.
//
// Usage:
//
//	choir-cold-tier tape-seg [--artifacts-root /var/lib/go-choir/platform-artifacts] [--min-age 336h] [--computer <id>[,<id>]] [--max-files N] [--prefix choir-cold] [--dry-run] [--secrets-dir <dir>]
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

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
		fmt.Fprintln(stderr, "usage: choir-cold-tier tape-seg|rehydrate [flags]")
		return 2
	}
	sub := args[0]
	switch sub {
	case "tape-seg":
		return runTapeSeg(args[1:], stdout, stderr)
	case "rehydrate":
		return runRehydrate(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "choir-cold-tier: unknown subcommand %q (expected tape-seg or rehydrate)\n", sub)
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
