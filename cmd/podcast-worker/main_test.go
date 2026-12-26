package main

// The --since-hours flag overrides ServeConfig's default, so the flag's own
// default is what the deployed worker looks back. Failure list, written first:
//   CL1. the flag's default is shorter than 336h;
//   CL2. an explicit --since-hours is not what the queue is asked for.

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestCLIQueueLookback(t *testing.T) { // CL1, CL2
	for _, command := range []string{"transcribe", "serve"} {
		t.Run(command, func(t *testing.T) {
			dir := t.TempDir()
			// No feed list exists, so serve's intake reaches no feed.
			base := []string{command, "--model", "none", "--work-dir", filepath.Join(dir, "work"),
				"--match-state", filepath.Join(dir, "match.json"), "--feeds", filepath.Join(dir, "no-feeds.json")}
			wantSince(t, cliSinceCmd(t, base), 336*time.Hour)
			wantSince(t, cliSinceCmd(t, append(base, "--since-hours", "5")), 5*time.Hour)
		})
	}
}

// cliSince runs this binary's real main with args against a stand-in platform
// and answers how far back its first transcription-queue request looks.
func cliSinceCmd(t *testing.T, args []string) time.Duration {
	t.Helper()
	seen := make(chan time.Duration, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("need") == "transcript" {
			since, err := time.Parse(time.RFC3339, r.URL.Query().Get("since"))
			if err == nil {
				select {
				case seen <- time.Since(since):
				default:
				}
			}
		}
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	dir := t.TempDir()
	key := filepath.Join(dir, "key")
	if err := os.WriteFile(key, []byte("test-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	run := append(append([]string{}, args...), "--server", srv.URL, "--api-key-file", key)
	cmd := exec.CommandContext(ctx, os.Args[0], run...)
	cmd.Env = append(os.Environ(), "CHOIR_RUN_MAIN=1")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// A loop command never exits by itself: it is killed once it has asked.
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	select {
	case d := <-seen:
		return d
	case <-ctx.Done():
		t.Fatalf("no transcription queue request: %s", out.String())
		return 0
	}
}

func wantSince(t *testing.T, got, want time.Duration) {
	t.Helper()
	if got < want-time.Minute || got > want+time.Minute {
		t.Fatalf("the queue lookback is %s, want %s", got, want)
	}
}

func TestMain(m *testing.M) {
	if os.Getenv("CHOIR_RUN_MAIN") == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}
