package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbcred"
	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/tapestore"
)

func TestMain(m *testing.M) {
	// pgx scans timestamptz as time.Local; hosts run in UTC, so tests do too.
	time.Local = time.UTC
	os.Exit(dbxtest.Main(m))
}

type cliMockS3 struct {
	mu      sync.Mutex
	bucket  string
	objects map[string][]byte
}

func (m *cliMockS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
		http.Error(w, "unauthorized", http.StatusForbidden)
		return
	}
	prefix := "/" + m.bucket + "/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		http.Error(w, "bad path", http.StatusBadRequest)
		return
	}
	key := strings.TrimPrefix(r.URL.Path, prefix)
	switch r.Method {
	case http.MethodPut:
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		sum := sha256.Sum256(raw)
		sumHex := hex.EncodeToString(sum[:])
		if r.Header.Get("X-Amz-Meta-Sha256") != sumHex ||
			r.Header.Get("X-Amz-Checksum-Sha256") != base64.StdEncoding.EncodeToString(sum[:]) {
			http.Error(w, "checksum mismatch", http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		m.objects[key] = raw
		m.mu.Unlock()
		w.Header().Set("ETag", `"`+sumHex[:32]+`"`)
		w.WriteHeader(http.StatusOK)
	case http.MethodHead:
		if r.Header.Get("X-Amz-Checksum-Mode") != "ENABLED" {
			http.Error(w, "missing checksum mode", http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		raw, ok := m.objects[key]
		m.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		sum := sha256.Sum256(raw)
		sumHex := hex.EncodeToString(sum[:])
		w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
		w.Header().Set("X-Amz-Checksum-Sha256", base64.StdEncoding.EncodeToString(sum[:]))
		w.Header().Set("X-Amz-Meta-Sha256", sumHex)
		w.Header().Set("ETag", `"`+sumHex[:32]+`"`)
		w.WriteHeader(http.StatusOK)
	case http.MethodGet:
		m.mu.Lock()
		raw, ok := m.objects[key]
		m.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func TestChoirColdTierCLIDryRunAndApply(t *testing.T) {
	root := t.TempDir()
	cid := "computer-cli-test"
	app := tapestore.NewAppender(root)
	if err := app.Append(cid, tapestore.Item{NS: tapestore.NSEvent, Body: []byte("cli-sealed-event-body")}); err != nil {
		t.Fatal(err)
	}
	if err := app.Seal(cid); err != nil {
		t.Fatal(err)
	}
	segPath := filepath.Join(root, tapestore.SegDirName, cid, tapestore.SegmentFileName(1))
	old := time.Now().Add(-15 * 24 * time.Hour)
	if err := os.Chtimes(segPath, old, old); err != nil {
		t.Fatal(err)
	}

	const bucket = "choir-cli-bucket"
	s3 := &cliMockS3{bucket: bucket, objects: map[string][]byte{}}
	srv := httptest.NewServer(s3)
	defer srv.Close()

	secrets := t.TempDir()
	endpoint := strings.TrimPrefix(srv.URL, "http://")
	if err := os.WriteFile(filepath.Join(secrets, "repository"),
		[]byte("RESTIC_REPOSITORY=s3:http://"+endpoint+"/"+bucket+"/restic\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secrets, "s3-credentials"),
		[]byte("AWS_ACCESS_KEY_ID=AKIACLI123\nAWS_SECRET_ACCESS_KEY=SecretCLI123\nAWS_REGION=us-east-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Dry-run first.
	var stdout, stderr bytes.Buffer
	rc := run([]string{
		"tape-seg",
		"--artifacts-root", root,
		"--min-age", "336h",
		"--computer", cid,
		"--max-files", "1",
		"--secrets-dir", secrets,
		"--dry-run",
	}, &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("dry-run rc=%d stderr=%s", rc, stderr.String())
	}
	var dryRep tapestore.TierReport
	if err := json.Unmarshal(stdout.Bytes(), &dryRep); err != nil {
		t.Fatalf("decode dry-run json: %v (%s)", err, stdout.String())
	}
	if dryRep.WouldTier != 1 || dryRep.Tiered != 0 {
		t.Fatalf("unexpected dry-run report: %+v", dryRep)
	}
	if _, err := os.Stat(segPath); err != nil {
		t.Fatalf("dry-run removed local segment: %v", err)
	}

	// Real tiering run.
	stdout.Reset()
	stderr.Reset()
	rc = run([]string{
		"tape-seg",
		"--artifacts-root", root,
		"--min-age", "336h",
		"--computer", cid,
		"--max-files", "1",
		"--secrets-dir", secrets,
	}, &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("apply rc=%d stderr=%s", rc, stderr.String())
	}
	var rep tapestore.TierReport
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("decode apply json: %v (%s)", err, stdout.String())
	}
	if rep.Tiered != 1 || rep.Errors != 0 {
		t.Fatalf("unexpected apply report: %+v", rep)
	}
	if _, err := os.Stat(segPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected local segment removed, err=%v", err)
	}
	if _, err := os.Stat(tapestore.TieredSidecarPath(segPath)); err != nil {
		t.Fatalf("expected sidecar present: %v", err)
	}
	if len(s3.objects) != 1 {
		t.Fatalf("expected 1 object uploaded to S3, got %d", len(s3.objects))
	}

	// Rehydrate dry-run + active restore brings .seg back locally and removes sidecar.
	stdout.Reset()
	stderr.Reset()
	rc = run([]string{
		"rehydrate",
		"--artifacts-root", root,
		"--computer", cid,
		"--secrets-dir", secrets,
		"--dry-run",
	}, &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("rehydrate dry-run rc=%d stderr=%s", rc, stderr.String())
	}
	var dryReh tapestore.RehydrateReport
	if err := json.Unmarshal(stdout.Bytes(), &dryReh); err != nil || dryReh.WouldRehydrate != 1 {
		t.Fatalf("unexpected rehydrate dry-run report: %+v err=%v", dryReh, err)
	}

	stdout.Reset()
	stderr.Reset()
	rc = run([]string{
		"rehydrate",
		"--artifacts-root", root,
		"--computer", cid,
		"--secrets-dir", secrets,
	}, &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("rehydrate apply rc=%d stderr=%s", rc, stderr.String())
	}
	var reh tapestore.RehydrateReport
	if err := json.Unmarshal(stdout.Bytes(), &reh); err != nil || reh.Rehydrated != 1 || reh.Errors != 0 {
		t.Fatalf("unexpected rehydrate apply report: %+v err=%v", reh, err)
	}
	if _, err := os.Stat(segPath); err != nil {
		t.Fatalf("expected local segment restored: %v", err)
	}
	if _, err := os.Stat(tapestore.TieredSidecarPath(segPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected sidecar removed after rehydrate: err=%v", err)
	}
	plain := tapestore.NewReader(root)
	sum := sha256.Sum256([]byte("cli-sealed-event-body"))
	if got, _, err := plain.Read(cid, tapestore.NSEvent, hex.EncodeToString(sum[:])); err != nil || string(got) != "cli-sealed-event-body" {
		t.Fatalf("plain reader after rehydrate failed: got=%q err=%v", got, err)
	}
}

// K11 D3b: capture-bodies and rehydrate-captures through the CLI. Failure list:
// a dry run uploads or removes; an apply run leaves a tiered body on local disk
// or off S3; rehydrate-captures restores the wrong bytes, drops the S3 object,
// or does not name the dry-run plan; a bad flag does not exit 2.
func TestChoirColdTierCaptureBodiesDryRunApplyAndRehydrate(t *testing.T) {
	root := t.TempDir()
	body := []byte("an aged capture body for the cli")
	sum := sha256.Sum256(body)
	hash := hex.EncodeToString(sum[:])
	bodyPath := filepath.Join(root, "capture-bodies", hash[:2], hash)
	if err := os.MkdirAll(filepath.Dir(bodyPath), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bodyPath, body, 0o640); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-31 * 24 * time.Hour)
	if err := os.Chtimes(bodyPath, old, old); err != nil {
		t.Fatal(err)
	}
	youngBody := []byte("young capture body")
	youngSum := sha256.Sum256(youngBody)
	youngHash := hex.EncodeToString(youngSum[:])
	youngPath := filepath.Join(root, "capture-bodies", youngHash[:2], youngHash)
	if err := os.MkdirAll(filepath.Dir(youngPath), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(youngPath, youngBody, 0o640); err != nil {
		t.Fatal(err)
	}

	const bucket = "choir-cli-captures"
	s3 := &cliMockS3{bucket: bucket, objects: map[string][]byte{}}
	srv := httptest.NewServer(s3)
	defer srv.Close()
	secrets := t.TempDir()
	endpoint := strings.TrimPrefix(srv.URL, "http://")
	if err := os.WriteFile(filepath.Join(secrets, "repository"),
		[]byte("RESTIC_REPOSITORY=s3:http://"+endpoint+"/"+bucket+"/restic\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secrets, "s3-credentials"),
		[]byte("AWS_ACCESS_KEY_ID=AKIACLI456\nAWS_SECRET_ACCESS_KEY=SecretCLI456\nAWS_REGION=us-east-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	objects := func() int {
		s3.mu.Lock()
		defer s3.mu.Unlock()
		return len(s3.objects)
	}

	var stdout, stderr bytes.Buffer
	exec := func(args ...string) int {
		stdout.Reset()
		stderr.Reset()
		return run(args, &stdout, &stderr)
	}

	// Dry run: reports the plan and touches nothing.
	if rc := exec("capture-bodies", "--artifacts-root", root, "--min-age", "720h", "--secrets-dir", secrets, "--dry-run"); rc != 0 {
		t.Fatalf("dry-run rc=%d stderr=%s", rc, stderr.String())
	}
	var dry platform.CaptureTierReport
	if err := json.Unmarshal(stdout.Bytes(), &dry); err != nil || dry.WouldTier != 1 || dry.Tiered != 0 || dry.SkippedYoung != 1 || !dry.DryRun {
		t.Fatalf("dry-run report: %+v err=%v (%s)", dry, err, stdout.String())
	}
	if _, err := os.Stat(bodyPath); err != nil || objects() != 0 {
		t.Fatalf("dry run changed state: stat=%v objects=%d", err, objects())
	}
	// A dry run needs no credentials.
	if rc := exec("capture-bodies", "--artifacts-root", root, "--secrets-dir", t.TempDir(), "--dry-run"); rc != 0 {
		t.Fatalf("dry-run without credentials rc=%d stderr=%s", rc, stderr.String())
	}

	// Apply.
	if rc := exec("capture-bodies", "--artifacts-root", root, "--min-age", "720h", "--secrets-dir", secrets, "--time-budget", "5m"); rc != 0 {
		t.Fatalf("apply rc=%d stderr=%s", rc, stderr.String())
	}
	var rep platform.CaptureTierReport
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil || rep.Tiered != 1 || rep.Errors != 0 || rep.StoppedByBudget {
		t.Fatalf("apply report: %+v err=%v", rep, err)
	}
	if _, err := os.Stat(bodyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("aged body not removed: %v", err)
	}
	if _, err := os.Stat(youngPath); err != nil {
		t.Fatalf("young body removed: %v", err)
	}
	s3.mu.Lock()
	raw, ok := s3.objects["choir-cold/capture-bodies/"+hash[:2]+"/"+hash]
	s3.mu.Unlock()
	if !ok || !bytes.Equal(raw, body) {
		t.Fatalf("object missing or wrong at the deterministic key (objects=%d)", objects())
	}

	// rehydrate-captures: dry run names the plan, apply restores, S3 stays.
	if rc := exec("rehydrate-captures", "--artifacts-root", root, "--hash", hash, "--dry-run"); rc != 0 {
		t.Fatalf("rehydrate dry-run rc=%d stderr=%s", rc, stderr.String())
	}
	var dryRe platform.CaptureRehydrateReport
	if err := json.Unmarshal(stdout.Bytes(), &dryRe); err != nil || dryRe.WouldRehydrate != 1 || dryRe.Rehydrated != 0 {
		t.Fatalf("rehydrate dry-run report: %+v err=%v", dryRe, err)
	}
	if _, err := os.Stat(bodyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("rehydrate dry run restored the body")
	}
	if rc := exec("rehydrate-captures", "--artifacts-root", root, "--hash", hash, "--secrets-dir", secrets); rc != 0 {
		t.Fatalf("rehydrate apply rc=%d stderr=%s", rc, stderr.String())
	}
	var reh platform.CaptureRehydrateReport
	if err := json.Unmarshal(stdout.Bytes(), &reh); err != nil || reh.Rehydrated != 1 || reh.Errors != 0 {
		t.Fatalf("rehydrate report: %+v err=%v", reh, err)
	}
	got, err := os.ReadFile(bodyPath)
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("restored body: %q %v", got, err)
	}
	if info, _ := os.Stat(bodyPath); info.Mode().Perm() != 0o640 {
		t.Fatalf("restored mode %v", info.Mode())
	}
	if objects() != 1 {
		t.Fatalf("rehydration changed S3: %d objects", objects())
	}

	// Flags are validated.
	if rc := exec("capture-bodies", "--artifacts-root", root, "--min-age", "-1h"); rc != 2 {
		t.Fatalf("negative --min-age rc=%d", rc)
	}
	if rc := exec("rehydrate-captures", "--artifacts-root", root, "--max-files", "-1"); rc != 2 {
		t.Fatalf("negative --max-files rc=%d", rc)
	}
	if rc := exec("rehydrate-captures", "--artifacts-root", root, "--hash", "nope", "--dry-run"); rc != 1 {
		t.Fatalf("invalid hash rc=%d", rc)
	}
}

// fakeCleartextPG accepts one connection, answers its startup with a cleartext
// password request, records the password message and refuses the login. It is
// enough to see exactly what password the CLI put on the wire.
func fakeCleartextPG(t *testing.T) (addr string, password <-chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	got := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		readMsg := func(typed bool) []byte {
			hdr := make([]byte, 4)
			if typed {
				hdr = make([]byte, 5)
			}
			if _, err := io.ReadFull(conn, hdr); err != nil {
				return nil
			}
			n := int(hdr[len(hdr)-4])<<24 | int(hdr[len(hdr)-3])<<16 | int(hdr[len(hdr)-2])<<8 | int(hdr[len(hdr)-1])
			body := make([]byte, n-4)
			if _, err := io.ReadFull(conn, body); err != nil {
				return nil
			}
			return body
		}
		first := readMsg(false)
		if len(first) >= 4 && first[0] == 0x04 && first[1] == 0xd2 && first[2] == 0x16 && first[3] == 0x2f {
			// SSLRequest: decline, then the real startup follows.
			_, _ = conn.Write([]byte("N"))
			first = readMsg(false)
		}
		if first == nil {
			return
		}
		_, _ = conn.Write([]byte{'R', 0, 0, 0, 8, 0, 0, 0, 3}) // AuthenticationCleartextPassword
		pw := readMsg(true)
		got <- strings.TrimRight(string(pw), "\x00")
		msg := append([]byte("SFATAL\x00C28P01\x00Mpassword authentication failed\x00"), 0)
		out := []byte{'E', 0, 0, 0, byte(len(msg) + 4)}
		_, _ = conn.Write(append(out, msg...))
	}()
	return ln.Addr().String(), got
}

// B2: rehydrate-captures without --hash reads the capture rows from the graph
// database and must authenticate the way every host service does: the DSN
// carries no password; dbcred.ApplyPGDSN adds it from CHOIR_PG_PASSWORD_FILE or
// $CREDENTIALS_DIRECTORY/choir-pg-password, and it never appears in output.
func TestRehydrateCapturesDatabasePathAppliesThePostgresPassword(t *testing.T) {
	const secret = "sup3rS3cretPgPass"
	clearPG := func(t *testing.T) {
		t.Setenv(dbcred.EnvPGPasswordFile, "")
		t.Setenv("CREDENTIALS_DIRECTORY", "")
		t.Setenv(platform.EnvPGGraphDSN, "")
	}

	t.Run("resolveGraphDSN", func(t *testing.T) {
		clearPG(t)
		dir := t.TempDir()
		pwFile := filepath.Join(dir, "pg-app-password")
		if err := os.WriteFile(pwFile, []byte(secret+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		// No password configured: the peer-auth socket default, unchanged.
		if got, err := resolveGraphDSN(""); err != nil || got != platform.DefaultPGGraphDSN {
			t.Fatalf("no credential: %q, %v", got, err)
		}
		// A password file selects the host's loopback TCP DSN and applies it.
		t.Setenv(dbcred.EnvPGPasswordFile, pwFile)
		got, err := resolveGraphDSN("")
		if err != nil || got != "postgres://choir:"+secret+"@127.0.0.1:5432/graph?sslmode=disable" {
			t.Fatalf("password file: %q, %v", got, err)
		}
		// CHOIR_PG_GRAPH_DSN and --dsn win over the default, and still get the password.
		t.Setenv(platform.EnvPGGraphDSN, "postgres://choir@10.0.0.9:5433/graph?sslmode=disable")
		if got, err := resolveGraphDSN(""); err != nil || !strings.Contains(got, "choir:"+secret+"@10.0.0.9:5433/graph") {
			t.Fatalf("env DSN: %q, %v", got, err)
		}
		if got, err := resolveGraphDSN("postgres://choir@10.0.0.7:5434/other?sslmode=disable"); err != nil || !strings.Contains(got, "choir:"+secret+"@10.0.0.7:5434/other") {
			t.Fatalf("flag DSN: %q, %v", got, err)
		}
		// A configured but missing or empty password file fails closed, without the secret.
		t.Setenv(dbcred.EnvPGPasswordFile, filepath.Join(dir, "absent"))
		if _, err := resolveGraphDSN(""); err == nil || strings.Contains(err.Error(), secret) {
			t.Fatalf("missing password file: %v", err)
		}
		empty := filepath.Join(dir, "empty")
		if err := os.WriteFile(empty, []byte("\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(dbcred.EnvPGPasswordFile, empty)
		if _, err := resolveGraphDSN(""); err == nil {
			t.Fatal("empty password file did not fail")
		}
		// systemd LoadCredential: $CREDENTIALS_DIRECTORY/choir-pg-password.
		t.Setenv(dbcred.EnvPGPasswordFile, "")
		t.Setenv(platform.EnvPGGraphDSN, "")
		credDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(credDir, dbcred.PGCredentialName), []byte(secret), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("CREDENTIALS_DIRECTORY", credDir)
		if got, err := resolveGraphDSN(""); err != nil || !strings.Contains(got, "choir:"+secret+"@127.0.0.1:5432/graph") {
			t.Fatalf("credentials directory: %q, %v", got, err)
		}
	})

	t.Run("password reaches the database and never the output", func(t *testing.T) {
		clearPG(t)
		pwFile := filepath.Join(t.TempDir(), "pg-app-password")
		if err := os.WriteFile(pwFile, []byte(secret+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(dbcred.EnvPGPasswordFile, pwFile)
		addr, password := fakeCleartextPG(t)
		var stdout, stderr bytes.Buffer
		// A dry run needs no S3 credentials; with no --hash it must still open
		// the graph database, and the DSN names no password.
		rc := run([]string{"rehydrate-captures", "--artifacts-root", t.TempDir(), "--dry-run",
			"--dsn", "postgres://choir@" + addr + "/graph?sslmode=disable"}, &stdout, &stderr)
		if rc != 1 {
			t.Fatalf("rc = %d, want 1 (the fake server refuses the login); stderr=%s", rc, stderr.String())
		}
		select {
		case got := <-password:
			if got != secret {
				t.Fatalf("password on the wire = %q, want the password file's content", got)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the CLI never sent a password to the database")
		}
		if !strings.Contains(stderr.String(), "open graph database") {
			t.Fatalf("stderr does not name the database open: %s", stderr.String())
		}
		if strings.Contains(stderr.String(), secret) || strings.Contains(stdout.String(), secret) {
			t.Fatalf("the password leaked:\nstdout=%s\nstderr=%s", stdout.String(), stderr.String())
		}
	})

	t.Run("missing password file fails closed without leaking", func(t *testing.T) {
		clearPG(t)
		t.Setenv(dbcred.EnvPGPasswordFile, filepath.Join(t.TempDir(), "absent"))
		var stdout, stderr bytes.Buffer
		rc := run([]string{"rehydrate-captures", "--artifacts-root", t.TempDir(), "--dry-run"}, &stdout, &stderr)
		if rc != 1 || !strings.Contains(stderr.String(), "postgres credential") {
			t.Fatalf("rc=%d stderr=%s", rc, stderr.String())
		}
	})
}

// receiptCLIFixture is a control database holding one computer of ten
// receipts: genesis, seven aged projection batches (2..8), a message (9) and
// a batch (10), with one snapshot root at sequence 9, beside a mock S3.
type receiptCLIFixture struct {
	dsn     string
	db      *sql.DB
	secrets string
	s3      *cliMockS3
}

func newReceiptCLIFixture(t *testing.T) *receiptCLIFixture {
	t.Helper()
	dsn := dbxtest.PostgresDSN(t)
	db, err := dbx.OpenPostgres(dsn, dbx.PGOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	graph, err := dbx.OpenPostgres(dbxtest.PostgresDSN(t), dbx.PGOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = graph.Close() })
	if err := platform.NewStore(db, graph).Bootstrap(context.Background()); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	const cid = "computer-receipts-cli"
	old := time.Now().Add(-30 * 24 * time.Hour).UTC()
	for seq := 1; seq <= 10; seq++ {
		kind := "projection_batch_recorded"
		switch seq {
		case 1:
			kind = "genesis_imported"
		case 9:
			kind = "message_recorded"
		case 10:
			// The event that names root-1 (key snapshot:<root>, after its
			// head): only a named root sets the archive's cutoff.
			kind = "snapshot_recorded"
		}
		key := fmt.Sprintf("key-%d", seq)
		if seq == 10 {
			key = "snapshot:root-1"
		}
		if _, err := db.Exec(`INSERT INTO computer_event_append_receipts (computer_id, idempotency_key, request_commitment, sequence, event_kind, event_digest, event_pin_receipt_digest, event_head_receipt_id, event_head_receipt_json, created_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
			cid, key, fmt.Sprintf("%064d", 1000+seq), seq, kind, fmt.Sprintf("%064d", seq), fmt.Sprintf("%064d", 2000+seq), fmt.Sprintf("receipt-%d", seq), fmt.Sprintf(`{"sequence":%d,"é":"unicode <&> kept as stored"}`, seq), old); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO computer_event_heads (computer_id, sequence, canonical_event_head, desired_event_head, effective_event_head, desired_state_commitment, effective_state_commitment, pending_transition_ref, reducer_version, credential_revocation_epoch, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		cid, 10, fmt.Sprintf("%064d", 10), fmt.Sprintf("%064d", 10), fmt.Sprintf("%064d", 10), fmt.Sprintf("%064d", 7), fmt.Sprintf("%064d", 7), nil, 1, 0, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO computer_snapshot_roots (computer_id, root, head_sequence, chunks, created_at) VALUES (?,?,?,?,?)`, cid, "root-1", 9, "[]", old); err != nil {
		t.Fatal(err)
	}

	const bucket = "choir-cli-bucket"
	s3 := &cliMockS3{bucket: bucket, objects: map[string][]byte{}}
	srv := httptest.NewServer(s3)
	t.Cleanup(srv.Close)
	secrets := t.TempDir()
	endpoint := strings.TrimPrefix(srv.URL, "http://")
	if err := os.WriteFile(filepath.Join(secrets, "repository"), []byte("RESTIC_REPOSITORY=s3:http://"+endpoint+"/"+bucket+"/restic\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secrets, "s3-credentials"), []byte("AWS_ACCESS_KEY_ID=AKIACLI123\nAWS_SECRET_ACCESS_KEY=SecretCLI123\nAWS_REGION=us-east-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return &receiptCLIFixture{dsn: dsn, db: db, secrets: secrets, s3: s3}
}

func (f *receiptCLIFixture) count(t *testing.T, table string) int64 {
	t.Helper()
	var n int64
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (f *receiptCLIFixture) run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	rc := run(append(args, "--dsn", f.dsn, "--secrets-dir", f.secrets), &stdout, &stderr)
	return rc, stdout.String(), stderr.String()
}

func TestChoirColdTierReceiptsAndRehydrateReceiptsCLI(t *testing.T) {
	f := newReceiptCLIFixture(t)
	before := func() string {
		rows, err := f.db.Query(`SELECT idempotency_key, sequence, event_head_receipt_json, created_at FROM computer_event_append_receipts ORDER BY sequence`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var b strings.Builder
		for rows.Next() {
			var k, body string
			var seq int64
			var at time.Time
			if err := rows.Scan(&k, &seq, &body, &at); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&b, "%s|%d|%s|%s\n", k, seq, body, at.UTC().Format(time.RFC3339Nano))
		}
		return b.String()
	}
	original := before()

	rc, out, errOut := f.run(t, "receipts", "--min-age", "336h", "--chunk-rows", "3", "--dry-run")
	if rc != 0 {
		t.Fatalf("dry run rc=%d stderr=%s", rc, errOut)
	}
	var dry platform.ReceiptArchiveReport
	if err := json.Unmarshal([]byte(out), &dry); err != nil || dry.WouldArchiveRows != 7 || dry.WouldArchiveChunks != 3 || dry.Rows != 0 {
		t.Fatalf("dry run report = %+v (%s) %v", dry, out, err)
	}
	if f.count(t, "computer_event_append_receipts") != 10 || len(f.s3.objects) != 0 {
		t.Fatal("the dry run changed something")
	}

	rc, out, errOut = f.run(t, "receipts", "--min-age", "336h", "--chunk-rows", "3")
	if rc != 0 {
		t.Fatalf("receipts rc=%d stderr=%s", rc, errOut)
	}
	var rep platform.ReceiptArchiveReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil || rep.Rows != 7 || rep.Chunks != 3 {
		t.Fatalf("report = %+v (%s) %v", rep, out, err)
	}
	if n := f.count(t, "computer_event_append_receipts"); n != 3 {
		t.Fatalf("%d receipts left, want genesis, the message and the batch at the root", n)
	}
	if f.count(t, "computer_event_receipt_archives") != 3 || len(f.s3.objects) != 3 {
		t.Fatalf("archive rows %d, objects %d, want 3 and 3", f.count(t, "computer_event_receipt_archives"), len(f.s3.objects))
	}
	for key := range f.s3.objects {
		if !strings.HasPrefix(key, "choir-cold/receipts/computer-receipts-cli/seq-") {
			t.Fatalf("object key %q", key)
		}
	}

	rc, out, errOut = f.run(t, "rehydrate-receipts", "--dry-run")
	var dryReh platform.ReceiptRehydrateReport
	if rc != 0 || json.Unmarshal([]byte(out), &dryReh) != nil || dryReh.WouldRehydrate != 3 || dryReh.WouldRows != 7 {
		t.Fatalf("rehydrate dry run rc=%d report=%s stderr=%s", rc, out, errOut)
	}
	rc, out, errOut = f.run(t, "rehydrate-receipts")
	var reh platform.ReceiptRehydrateReport
	if rc != 0 || json.Unmarshal([]byte(out), &reh) != nil || reh.Chunks != 3 || reh.Rows != 7 {
		t.Fatalf("rehydrate rc=%d report=%s stderr=%s", rc, out, errOut)
	}
	if got := before(); got != original {
		t.Fatalf("the restored table differs:\n got %s\nwant %s", got, original)
	}
	if f.count(t, "computer_event_receipt_archives") != 0 || len(f.s3.objects) != 3 {
		t.Fatal("archive rows left, or the objects were removed")
	}
}

func TestChoirColdTierReceiptsHonorsMaxChunksComputerAndBudget(t *testing.T) {
	f := newReceiptCLIFixture(t)
	rc, out, errOut := f.run(t, "receipts", "--min-age", "336h", "--chunk-rows", "3", "--max-chunks", "1", "--computer", "computer-receipts-cli")
	var rep platform.ReceiptArchiveReport
	if rc != 0 || json.Unmarshal([]byte(out), &rep) != nil || rep.Chunks != 1 || rep.Rows != 3 {
		t.Fatalf("rc=%d report=%s stderr=%s", rc, out, errOut)
	}
	rc, out, errOut = f.run(t, "receipts", "--min-age", "336h", "--computer", "no-such-computer")
	if rc != 0 || json.Unmarshal([]byte(out), &rep) != nil || rep.Rows != 0 || rep.SkippedNoSnapshot != 1 {
		t.Fatalf("rc=%d report=%s stderr=%s", rc, out, errOut)
	}
	// A spent budget stops cleanly with exit 0 before the first object.
	rc, out, errOut = f.run(t, "receipts", "--min-age", "336h", "--time-budget", "1ns")
	if rc != 0 || json.Unmarshal([]byte(out), &rep) != nil || !rep.StoppedByBudget {
		t.Fatalf("rc=%d report=%s stderr=%s", rc, out, errOut)
	}
}

func TestChoirColdTierReceiptsNeverPrintsSecrets(t *testing.T) {
	f := newReceiptCLIFixture(t)
	var stdout, stderr bytes.Buffer
	rc := run([]string{"receipts", "--dsn", "postgres://choir:hunter2secret@127.0.0.1:1/control?sslmode=disable&connect_timeout=1", "--secrets-dir", f.secrets, "--min-age", "336h"}, &stdout, &stderr)
	if rc == 0 {
		t.Fatal("an unreachable database succeeded")
	}
	for _, text := range []string{stdout.String(), stderr.String()} {
		for _, secret := range []string{"hunter2secret", "SecretCLI123"} {
			if strings.Contains(text, secret) {
				t.Fatalf("output leaks %q: %s", secret, text)
			}
		}
	}
}

func TestChoirColdTierReceiptsFlagErrors(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if rc := run([]string{"receipts", "--min-age", "-1h"}, &stdout, &stderr); rc != 2 {
		t.Fatalf("negative min-age rc=%d", rc)
	}
	if rc := run([]string{"rehydrate-receipts", "--max-chunks", "-1"}, &stdout, &stderr); rc != 2 {
		t.Fatalf("negative max-chunks rc=%d", rc)
	}
}
