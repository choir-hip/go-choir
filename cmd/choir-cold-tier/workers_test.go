package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/platform"
)

// capture-bodies --workers. Failure list: the default is not 16 (the backlog
// drains serially again); an explicit value is ignored; a value below 1 is
// accepted or touches anything.
func TestChoirColdTierCaptureBodiesWorkersFlag(t *testing.T) {
	const bodies = 24
	for _, tc := range []struct {
		name string
		args []string
		peak int
	}{
		{"default", nil, 16},
		{"explicit", []string{"--workers", "3"}, 3},
		{"serial", []string{"--workers", "1"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			old := time.Now().Add(-31 * 24 * time.Hour)
			for i := 0; i < bodies; i++ {
				content := []byte(fmt.Sprintf("cli body %d", i))
				sum := sha256.Sum256(content)
				hash := hex.EncodeToString(sum[:])
				p := filepath.Join(platform.CaptureBodiesRoot(root), hash[:2], hash)
				if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, content, 0o640); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(p, old, old); err != nil {
					t.Fatal(err)
				}
			}

			const bucket = "workers-bucket"
			s3 := &cliMockS3{bucket: bucket, objects: map[string][]byte{}}
			// Hold each upload until the expected number are in flight.
			var mu sync.Mutex
			inFlight, peak := 0, 0
			full := make(chan struct{})
			var once sync.Once
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPut {
					s3.ServeHTTP(w, r)
					return
				}
				mu.Lock()
				inFlight++
				peak = max(peak, inFlight)
				if inFlight == tc.peak {
					once.Do(func() { close(full) })
				}
				mu.Unlock()
				select {
				case <-full:
				case <-time.After(2 * time.Second):
				}
				// Time for a body past the bound to show itself.
				time.Sleep(20 * time.Millisecond)
				mu.Lock()
				inFlight--
				mu.Unlock()
				s3.ServeHTTP(w, r)
			}))
			defer srv.Close()

			secrets := t.TempDir()
			endpoint := strings.TrimPrefix(srv.URL, "http://")
			if err := os.WriteFile(filepath.Join(secrets, "repository"),
				[]byte("RESTIC_REPOSITORY=s3:http://"+endpoint+"/"+bucket+"/restic\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(secrets, "s3-credentials"),
				[]byte("AWS_ACCESS_KEY_ID=AKIAWORKERS\nAWS_SECRET_ACCESS_KEY=SecretWorkers1\nAWS_REGION=us-east-1\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			var stdout, stderr bytes.Buffer
			args := append([]string{"capture-bodies", "--artifacts-root", root, "--min-age", "168h", "--secrets-dir", secrets, "--quiet"}, tc.args...)
			if rc := run(args, &stdout, &stderr); rc != 0 {
				t.Fatalf("rc=%d stderr=%s", rc, stderr.String())
			}
			var rep platform.CaptureTierReport
			if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
				t.Fatalf("decode: %v (%s)", err, stdout.String())
			}
			mu.Lock()
			defer mu.Unlock()
			if rep.Tiered != bodies || rep.Errors != 0 || peak != tc.peak {
				t.Fatalf("peak %d want %d; report %+v", peak, tc.peak, rep)
			}
		})
	}
	for _, bad := range []string{"0", "-4", "many"} {
		var stdout, stderr bytes.Buffer
		rc := run([]string{"capture-bodies", "--artifacts-root", t.TempDir(), "--workers", bad, "--dry-run"}, &stdout, &stderr)
		if rc != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "workers") {
			t.Fatalf("--workers %s: rc=%d stdout=%q stderr=%q", bad, rc, stdout.String(), stderr.String())
		}
	}
}
