package autoputer

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/snapshot"
	choirstore "github.com/yusefmosiah/go-choir/internal/store"
)

// Ways the boot restore's time could fail, written before the code:
//
//  B1. the install of a large snapshot runs under the bootstrap's 30 minutes
//      (or kills the steps after it by spending them): it has its own deadline
//      from the snapshot's size, and the later steps get their own budget;
//  B2. the host sees nothing while the disk is rebuilt (the server is not
//      listening during bootstrap): a restore of an 82 GiB store is killed by
//      the host's boot window; the gate answers 503 replaying with a progress
//      that advances, naming the phase;
//  B3. a restore past its deadline leaves a half-installed state file.

func TestRearmBootstrapGivesTheLaterStepsAFreshBudgetOnlyAfterALongStep(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute) // what was left
	defer cancel()
	same, _ := rearmBootstrap(ctx, cancel, time.Minute)
	if same != ctx {
		t.Fatal("a short step replaced the bootstrap's context")
	}
	fresh, freshCancel := rearmBootstrap(ctx, cancel, 80*time.Minute)
	defer freshCancel()
	if fresh == ctx {
		t.Fatal("a long step left the later steps the bootstrap's spent budget")
	}
	if ctx.Err() == nil {
		t.Fatal("the spent context was not cancelled")
	}
	deadline, ok := fresh.Deadline()
	if !ok || time.Until(deadline) < bootstrapBudget-time.Minute {
		t.Fatalf("the fresh context has %s left, want about %s", time.Until(deadline), bootstrapBudget)
	}
}

func TestTheRestoreGateNamesItsPhaseAndAdvances(t *testing.T) {
	prev := splitGateTickEvery
	splitGateTickEvery = 20 * time.Millisecond
	t.Cleanup(func() { splitGateTickEvery = prev })
	g, err := startGate("127.0.0.1:0", restoreGatePhase)
	if err != nil {
		t.Fatal(err)
	}
	defer g.close()
	resp, err := http.Get("http://" + g.tcp.Addr().String() + "/health")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("the gate answered %d", resp.StatusCode)
	}
	_, p1 := probeSplitGate(t, g.tcp.Addr().String())
	time.Sleep(100 * time.Millisecond)
	_, p2 := probeSplitGate(t, g.tcp.Addr().String())
	if p1.Status != "replaying" || p2.Progress <= p1.Progress {
		t.Fatalf("the gate did not advance: %+v then %+v", p1, p2)
	}
}

func restoreFixture(t *testing.T) (storePath, url string, finish func()) {
	t.Helper()
	ctx := context.Background()
	const computerID = "computer-restore"
	keyPath := writePrivacyKey(t, computerID)
	t.Setenv("CHOIR_PRIVACY_KEY_FILE", keyPath)
	cipher, err := computerevent.LoadGuestPrivateArtifactCipher(keyPath, computerID, false)
	if err != nil {
		t.Fatal(err)
	}
	source := snapshotSourceStore(t, `CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT); INSERT INTO notes VALUES (1, 'kept')`)
	platform := newBootServer(&computerevent.Head{ComputerID: computerID, Sequence: 12, CanonicalEventHead: strings.Repeat("c", 64)})
	server := httptest.NewServer(platform)
	if _, err := snapshot.TakeSnapshot(ctx, snapshot.Config{
		ComputerID: computerID, DB: source.ReadDB(),
		Head: func(ctx context.Context, tx *sql.Tx) (*computerevent.Head, error) {
			return source.HeadTx(ctx, tx, computerID)
		},
		Cipher:   cipher,
		Chunks:   snapshot.HTTPChunks{BaseURL: server.URL, ComputerID: computerID, Capability: testCapability},
		Appender: &snapshotTape{platform: platform},
	}); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(t.TempDir(), "runtime.db"), server.URL, server.Close
}

func TestTheBootRestoreStartsTheGateBeforeTheScanAndReportsProgress(t *testing.T) {
	storePath, url, finish := restoreFixture(t)
	defer finish()
	var began, ended, reports int
	begin := func() (func(snapshot.RestoreProgress), func()) {
		began++
		return func(snapshot.RestoreProgress) { reports++ }, func() { ended++ }
	}
	_, materialized, err := materializeProjectionBaseIfNeeded(context.Background(), storePath, "computer-restore", url, testCapability, nil, withRestoreGate(begin))
	if err != nil || !materialized {
		t.Fatalf("restore: materialized=%t err=%v", materialized, err)
	}
	if began != 1 || ended != 1 || reports < 2 {
		t.Fatalf("gate began %d, ended %d times, %d progress reports", began, ended, reports)
	}
	// No disk to rebuild: the gate is not started.
	began = 0
	if _, _, err := materializeProjectionBaseIfNeeded(context.Background(), filepath.Join(t.TempDir(), "runtime.db"), "computer-new", url, testCapability, nil, withRestoreGate(begin)); err != nil {
		t.Logf("(no-chain boot: %v)", err)
	}
	if began != 0 {
		t.Fatalf("the gate started on a boot that rebuilds nothing")
	}
}

func TestABootRestorePastItsDeadlineLeavesNoStateFile(t *testing.T) {
	storePath, url, finish := restoreFixture(t)
	defer finish()
	_, materialized, err := materializeProjectionBaseIfNeeded(context.Background(), storePath, "computer-restore", url, testCapability, nil,
		withRestoreConfig(func(c *snapshot.RestoreConfig) {
			c.Budget = func(int64) (time.Duration, error) { return time.Nanosecond, nil }
		}))
	if err == nil || materialized {
		t.Fatalf("a restore with no time installed: materialized=%t err=%v", materialized, err)
	}
	if !strings.Contains(err.Error(), "deadline") {
		t.Fatalf("the refusal does not say it ran past its deadline: %v", err)
	}
	if _, statErr := os.Stat(choirstore.StateDBPath(storePath)); statErr == nil {
		t.Fatal("a restore past its deadline left a state file")
	}
}
