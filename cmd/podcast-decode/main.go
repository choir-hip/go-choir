// Command podcast-decode is the half of the podcast worker that runs the
// native decoders (ffmpeg, tstt) over untrusted audio. It holds no
// operator key and, in its unit, has no network at all: it takes jobs as files
// from the spool directory and writes transcripts back as files
// (internal/podcastworker/spool.go). What it writes is read by
// cmd/podcast-feeds as untrusted input.
//
//	podcast-decode --spool-dir DIR --ffmpeg F --tstt T --model M --jobs N
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/yusefmosiah/go-choir/internal/podcastexec"
	"github.com/yusefmosiah/go-choir/internal/podcastworker"
)

func main() {
	fs := flag.NewFlagSet("podcast-decode", flag.ExitOnError)
	spool := fs.String("spool-dir", "", "the shared spool directory")
	ffmpeg := fs.String("ffmpeg", "ffmpeg", "ffmpeg binary")
	tstt := fs.String("tstt", "tstt", "tstt CLI binary")
	model := fs.String("model", "", "tstt model (accurate.q8.tstt)")
	jobs := fs.Int("jobs", 1, "episodes decoded at once, each on one thread (docs/reference/tstt.md)")
	maxMinutes := fs.Int("max-minutes", 180, "transcribe at most this many minutes from the start of an episode (0: all); the spool, not tstt, is the bound")
	poll := fs.Duration("poll", 5*time.Second, "how often the spool is looked at when idle")
	jobTimeout := fs.Duration("job-timeout", 2*time.Hour, "the longest one job may take")
	if err := fs.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	if *spool == "" || *model == "" {
		log.Fatal("podcast-decode needs --spool-dir and --model")
	}
	if *jobs < 1 {
		log.Fatal("--jobs must be at least 1")
	}
	podcastexec.Install()
	for _, problem := range podcastworker.BeAPoliteNeighbour() {
		log.Printf("politeness: %v", problem)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	dec := &podcastworker.SpoolDecoder{
		Dir:        podcastworker.SpoolDirs{Root: *spool},
		T:          &podcastworker.Transcriber{FFmpeg: *ffmpeg, TSTT: *tstt, Model: *model, MaxMinutes: *maxMinutes},
		Workers:    *jobs,
		Poll:       *poll,
		JobTimeout: *jobTimeout,
		Logf:       log.Printf,
		// the reserve a full spool gives up so that the result can always be written
		ReserveBytes: 4 << 20,
	}
	log.Printf("podcast-decode serving: spool %s, %d jobs at once on one thread each, no key and no network", *spool, *jobs)
	if err := dec.Serve(ctx); err != nil && ctx.Err() == nil {
		log.Fatalf("serve: %v", err)
	}
	log.Printf("podcast-decode stopped")
}
