// Command builder-runner is the builder service VM's job runner (station BV3
// of docs/design/builder-service-vm-2026-12-08.md). Two modes, one binary:
//
//	builder-runner run   the long-running poller: claims one job at a time through
//	                     the platform's public name over 443 with the service:builder
//	                     key (a systemd credential), starts builder-job@<id>.service
//	                     for it, heartbeats, and posts the result with the log once.
//	                     Not root; the key never leaves this process.
//	builder-runner job   the command of that transient unit, under a fresh user
//	                     with a private /tmp: fetches the pushed commit from the
//	                     public repository and runs the requested command. It reads
//	                     its spec from its own credentials directory and holds no key.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/yusefmosiah/go-choir/internal/builderrunner"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: builder-runner run|job")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "run":
		runMode(os.Args[2:])
	case "job":
		jobMode()
	default:
		fmt.Fprintf(os.Stderr, "builder-runner: unknown mode %q\n", os.Args[1])
		os.Exit(2)
	}
}

func runMode(args []string) {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	server := fs.String("server", "", "the platform's public site, https")
	keyFile := fs.String("api-key-file", "", "file holding the service:builder key (a systemd credential; never printed)")
	repo := fs.String("repo", "", "the public https URL jobs fetch commits from")
	jobsDir := fs.String("jobs-dir", "/var/lib/builder-runner/jobs", "per-job directories (spec and log)")
	systemctl := fs.String("systemctl", "/run/current-system/sw/bin/systemctl", "systemctl")
	gc := fs.String("nix-collect-garbage", "", "nix-collect-garbage, run after a job when the data disk is under -min-free-gib")
	gcDir := fs.String("free-space-dir", "/mnt/persistent", "the filesystem whose free space is read")
	minFreeGiB := fs.Uint64("min-free-gib", 20, "free space under which garbage is collected after a job")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	if *server == "" || *keyFile == "" || *repo == "" {
		log.Fatal("builder-runner run needs --server, --api-key-file and --repo")
	}
	raw, err := os.ReadFile(*keyFile)
	if err != nil {
		log.Fatalf("read the key file: %v", err)
	}
	client, err := builderrunner.NewClient(*server, string(raw))
	if err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(*jobsDir, 0o755); err != nil {
		log.Fatal(err)
	}
	r := &builderrunner.Runner{
		API: client, Units: builderrunner.SystemdUnits{Systemctl: *systemctl}, JobsDir: *jobsDir, Repo: *repo,
		HeartbeatEvery: 15 * time.Second, PollEvery: 2 * time.Second, EmptyPause: 5 * time.Second, ErrorPause: 15 * time.Second,
		LeaseGrace: 300 * time.Second, DeadlineSlack: 30 * time.Second, MaxLog: 64<<20 - 4096, JobImageBytes: 40 << 30, ReserveBytes: 20 << 30,
		StateFailures: 15, ResultTries: 5, ResultPause: 10 * time.Second,
		Logf: log.Printf,
	}
	r.FreeBytes = func() (uint64, error) { return builderrunner.FreeBytes(*gcDir) }
	if *gc != "" {
		r.MinFree = *minFreeGiB << 30
		r.GC = func(ctx context.Context) error {
			ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, *gc)
			cmd.Env = []string{"PATH=" + filepath.Dir(*gc)}
			cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
			return cmd.Run()
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := r.Startup(ctx); err != nil {
		log.Fatalf("startup: %v", err)
	}
	log.Printf("builder-runner: serving, one job at a time")
	if err := r.Run(ctx); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
	log.Printf("builder-runner: stopped")
}

func jobMode() {
	credDir := os.Getenv("CREDENTIALS_DIRECTORY")
	ws := os.Getenv("BUILDER_WORKSPACE")
	if credDir == "" || ws == "" {
		fmt.Fprintln(os.Stdout, "builder-runner job: CREDENTIALS_DIRECTORY (systemd's) and BUILDER_WORKSPACE (the unit's) are required")
		os.Exit(builderrunner.ExitSetupFailed)
	}
	spec, err := builderrunner.ReadSpec(credDir)
	if err != nil {
		fmt.Fprintf(os.Stdout, "builder-runner job: %v\n", err)
		os.Exit(builderrunner.ExitSetupFailed)
	}
	out := &builderrunner.BoundedLog{W: os.Stdout, Head: builderrunner.LogHeadBytes, Tail: builderrunner.LogTailBytes}
	code, err := builderrunner.RunJob(context.Background(), spec, filepath.Join(ws, "ws"), out, builderrunner.RunOptions{})
	if err != nil {
		// into the log the runner posts, not the journal
		fmt.Fprintf(out, "builder-runner job: %v\n", err)
	}
	out.Close()
	os.Exit(code)
}
