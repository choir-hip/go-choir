// Command podcast-feeds is the half of the podcast worker that holds the
// operator API key: it polls the operator's feeds, downloads enclosures
// through the guarded client, hands them to cmd/podcast-decode through the
// spool directory, takes the answers as untrusted input, and posts the
// transcripts and clips to the platform. It starts no decoder: its import
// graph has no os/exec (internal/podcastworker TestFeedsBinaryCannotStartADecoder),
// so an exploited ffmpeg cannot reach the key by this process, and this process
// cannot be made to run one.
//
//	podcast-feeds --server https://choir.news --api-key-file KEYFILE \
//	    --spool-dir /var/lib/go-choir-podcast-spool --state-dir /var/lib/go-choir-podcast-worker
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/yusefmosiah/go-choir/internal/podcastmatch"
	"github.com/yusefmosiah/go-choir/internal/podcastworker"
)

func main() {
	fs := flag.NewFlagSet("podcast-feeds", flag.ExitOnError)
	server := fs.String("server", "https://choir.news", "the platform's site")
	keyFile := fs.String("api-key-file", "", "file holding an operator API key (never printed)")
	feeds := fs.String("feeds", "config/podcast-feeds.json", "the feed list")
	spool := fs.String("spool-dir", "", "the shared spool directory (a fixed-size filesystem)")
	stateDir := fs.String("state-dir", "", "where the match state, the in-flight marker and the fingerprint tracks are kept")
	perFeed := fs.Int("per-feed", 3, "newest items of each feed to record")
	sinceHours := fs.Int("since-hours", 72, "transcribe episodes published within this many hours")
	maxEpisodes := fs.Int("max-episodes", 100, "episodes asked for at each poll")
	maxMinutes := fs.Int("max-minutes", 180, "transcribe at most this many minutes from the start of an episode (the spool bounds it, not tstt)")
	jobs := fs.Int("jobs", 1, "episodes in flight at once (the decode side runs as many)")
	intakeEvery := fs.Duration("intake-every", 30*time.Minute, "how often the feeds are polled")
	label := fs.String("engine-label", podcastworker.DefaultEngineLabel, "the engine's name for the record")
	jobTimeout := fs.Duration("job-timeout", 3*time.Hour, "how long to wait for the decoder's answer to one job")
	if err := fs.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	if *keyFile == "" || *spool == "" || *stateDir == "" {
		log.Fatal("podcast-feeds needs --api-key-file, --spool-dir and --state-dir")
	}
	raw, err := os.ReadFile(*keyFile)
	if err != nil {
		log.Fatalf("read the API key file: %v", err)
	}
	client, err := podcastworker.NewClient(*server, string(raw))
	if err != nil {
		log.Fatal(err)
	}
	for _, problem := range podcastworker.BeAPoliteNeighbour() {
		log.Printf("politeness: %v", problem)
	}
	dirs := podcastworker.SpoolDirs{Root: *spool}
	if err := dirs.Ensure(); err != nil {
		log.Fatalf("the spool %s is not usable: %v", *spool, err)
	}
	dirs.SweepIn() // a crash can leave a download in in/ (the feeds side owns it); it counts against the spool's free space
	if err := os.MkdirAll(*stateDir, 0o700); err != nil {
		log.Fatal(err)
	}
	matchState := filepath.Join(*stateDir, "match-state.json")
	tracks := &podcastworker.TrackStore{Dir: filepath.Join(*stateDir, "fp-tracks")}
	engine := &podcastworker.SpoolEngine{Dir: dirs, Label: *label, MaxMinutes: *maxMinutes, JobTimeout: *jobTimeout, Logf: log.Printf}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	matcher := &podcastworker.Matcher{B: client, Params: podcastmatch.DefaultParams, StatePath: matchState, Logf: log.Printf, Tracks: tracks}
	repairer := &podcastworker.Repairer{B: client, Eng: engine, Logf: log.Printf, MaxSeconds: float64(*maxMinutes * 60)}
	cfg := podcastworker.ServeConfig{
		Match:  func(ctx context.Context) error { _, err := matcher.Run(ctx); return err },
		Repair: func(ctx context.Context) error { _, err := repairer.Run(ctx); return err },
		Stored: func(ep podcastworker.PendingEpisode, res podcastworker.Result) {
			podcastworker.KeepTrack(tracks, ep.EpisodeID, res)
		},
		Concurrency: *jobs,
		Since:       time.Duration(*sinceHours) * time.Hour, ListLimit: *maxEpisodes, IntakeEvery: *intakeEvery,
		KillMarkerPath: filepath.Join(*stateDir, "in-flight.json"),
		Intake: func(ctx context.Context) error {
			log.Print(podcastworker.DescribeFreeSpace(*spool))
			return podcastworker.RunIntake(ctx, client, *feeds, *perFeed)
		},
	}
	log.Printf("podcast-feeds serving: spool %s, %d episodes at a time, no decoder in this process", *spool, *jobs)
	if err := podcastworker.Serve(ctx, client, engine, cfg); err != nil && ctx.Err() == nil {
		log.Fatalf("serve: %v", err)
	}
	log.Printf("podcast-feeds stopped")
}
