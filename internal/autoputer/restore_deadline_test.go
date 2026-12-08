package autoputer

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/server"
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
	same, _ := rearmBootstrap(context.Background(), ctx, cancel, time.Minute)
	if same != ctx {
		t.Fatal("a short step replaced the bootstrap's context")
	}
	fresh, freshCancel := rearmBootstrap(context.Background(), ctx, cancel, 80*time.Minute)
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

func TestTheRestoreGateNamesItsPhase(t *testing.T) {
	g, err := startGate("127.0.0.1:0", restoreGatePhase, false)
	if err != nil {
		t.Fatal(err)
	}
	defer g.close()
	resp, err := http.Get("http://" + g.tcp.Addr().String() + "/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		Status, Phase string
		Sequence      int
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusServiceUnavailable || body.Status != "replaying" || body.Phase != "snapshot_restore" || body.Sequence != 0 {
		t.Fatalf("the gate answered %d %+v", resp.StatusCode, body)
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

// The gate's progress is real: it does not advance on its own, only when the
// restore reports a step, so a stuck restore stops advancing for the host.
func TestTheRestoreGateAdvancesOnlyWhenTheRestoreDoes(t *testing.T) {
	prev := splitGateTickEvery
	splitGateTickEvery = 10 * time.Millisecond
	t.Cleanup(func() { splitGateTickEvery = prev })
	g, err := startGate("127.0.0.1:0", restoreGatePhase, false)
	if err != nil {
		t.Fatal(err)
	}
	defer g.close()
	addr := g.tcp.Addr().String()
	_, p1 := probeSplitGate(t, addr)
	time.Sleep(150 * time.Millisecond)
	_, p2 := probeSplitGate(t, addr)
	if p2.Progress != p1.Progress {
		t.Fatalf("the gate advanced by itself: %d then %d", p1.Progress, p2.Progress)
	}
	g.bump()
	_, p3 := probeSplitGate(t, addr)
	if p3.Progress != p1.Progress+1 {
		t.Fatalf("a reported step moved progress from %d to %d", p1.Progress, p3.Progress)
	}
}

// The gate's socket is the server's: Start takes it by SetListenerSource, with
// no unbound moment, whether the boot goes on or serves a refusal.
func TestTheServerStartAdoptsTheRestoreGateSocket(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := fmt.Sprint(ln.Addr().(*net.TCPAddr).Port)
	_ = ln.Close()
	t.Setenv("SERVER_HOST", "127.0.0.1")
	s := server.NewServer("autoputer-test", port)
	sink, _ := beginRestoreGate(s)()
	if sink == nil {
		t.Fatal("the gate could not bind a free port")
	}
	addr := s.ListenAddress()
	if status, p := probeSplitGate(t, addr); status != http.StatusServiceUnavailable || p.Status != "replaying" {
		t.Fatalf("the gate answered %d %+v", status, p)
	}
	// A refusal server (the failure path) and a normal start both call Start.
	s.SetHealthHandler(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	go s.Start()
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get("http://" + addr + "/health")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the server never answered on the gate's address: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.Shutdown()
}

func TestTheBootRestoreReportsDownloadAndVerify(t *testing.T) {
	storePath, url, finish := restoreFixture(t)
	defer finish()
	phases := map[string]int{}
	begin := func() (func(snapshot.RestoreProgress), func()) {
		return func(p snapshot.RestoreProgress) { phases[p.Phase]++ }, nil
	}
	if _, _, err := materializeProjectionBaseIfNeeded(context.Background(), storePath, "computer-restore", url, testCapability, nil, withRestoreGate(begin)); err != nil {
		t.Fatal(err)
	}
	if phases["download"] == 0 || phases["verify"] == 0 {
		t.Fatalf("phases reported: %v", phases)
	}
}

// After the restore returns, the steps up to the server's start do no countable
// work: the gate ticks, for a bounded time, and not longer.
func TestTheRestoreGateTicksForABoundedTimeAfterTheRestoreEnds(t *testing.T) {
	prev := splitGateTickEvery
	splitGateTickEvery = 10 * time.Millisecond
	t.Cleanup(func() { splitGateTickEvery = prev })
	g, err := startGate("127.0.0.1:0", restoreGatePhase, false)
	if err != nil {
		t.Fatal(err)
	}
	defer g.close()
	g.tickFor(200 * time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	during := g.progress()
	if during == 0 {
		t.Fatal("the gate did not tick after the restore")
	}
	time.Sleep(300 * time.Millisecond)
	after := g.progress()
	time.Sleep(100 * time.Millisecond)
	if g.progress() != after {
		t.Fatal("the gate is still ticking past its budget")
	}
}
