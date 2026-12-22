package vmctl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/server"
)

// Failure list (written before implementation, AGENTS.md Proof rule):
//
// F1. Unrecognized or symlinked filenames in vmDir must never be touched:
//     data.img.superseded-0, data.img.superseded-abc, data.img.superseded-5.bad,
//     data.img.moved-5, data.img.backup, and symlink data.img.superseded-5.
// F2. Age floor < 72h must refuse (71h59m refused; 72h01m eligible), and
//     MinAge < 72h option or env VMCTL_SUPERSEDED_REAP_MIN_AGE < 72h must
//     clamp up to 72h (never < 72h in production).
// F3. Locally active VM must refuse: LiveVMs error/unknown/up, host.GetVM Running,
//     HostController phase "starting"/"running", vmGate held exclusively, or
//     home OwnershipRegistry active/booting/degraded or BootClaim != nil.
// F4. Unsafe live data.img or in-flight artifacts must refuse: regular file
//     data.img, symlink data.img, non-empty dir data.img, data.img.moved-*,
//     data.img.incoming*, data.img.install.json, or data.img.staging*.
// F5. Authoritative placement missing, non-placed state, empty site, same site
//     (placed on THIS host), or placement.Epoch < supersededEpoch must refuse;
//     placement.Epoch == supersededEpoch (and >) must be eligible.
// F6. Unhealthy/unverified target placement must refuse: placement.Stuck != "",
//     placement.TargetSiteID != "", Mover.InFlight, move receipt "stuck" or
//     "in_progress" for the epoch, inactive/missing target site, unreachable
//     target Status(), Unknown target status, !Image.Present, Image.Superseded,
//     Image.Moved != 0, Image.AsideBeside != 0, Image.Epoch > 0 && < supersededEpoch,
//     or target Running && (!Healthy || StartedAtMove < supersededEpoch).
//     Cleanly stopped/hibernated target (!Running, Image.Present, !Unknown) passes.
// F7. Empty 0500 data.img placeholder directory must be preserved with mode 0500
//     across reap; absent data.img stays absent.
// F8. Hardlinked .jail/firecracker/<vm_id>/root/data.img (link count 2) must be
//     reclaimed together with data.img.superseded-<epoch> (and optional .<ns>
//     suffix), reclaiming allocated blocks without double-counting, while active
//     mount under jailDir or any remaining non-reaped superseded file keeps jailDir.
// F9. Dry-run and HTTP GET /internal/vmctl/reap-superseded must mutate nothing and
//     report WouldReap/WouldRemoveJail/Skipped with refusal reasons; active sweep
//     must be idempotent on rerun; internal-only HTTP auth enforced.
// F10. Home <-> Site signed contract (POST /internal/site/reap-superseded) must
//      reap BOTH home (node-b) and site (node-a) cleanly without creating spurious
//      .site-instructions.json Bound entries for absent VMs, while rejecting wrong
//      site, wrong op, computer/VM mismatch, or fenced epoch.
// F11. Concurrent Start + ReapSupersededVM under -race must be race-free and
//      mutually exclusive via vmGate.

type fakeReapPlacementStore struct {
	mu         sync.Mutex
	placements map[string]placement.Placement
	sites      map[string]placement.Site
	listErr    error
	siteErr    error
}

func (s *fakeReapPlacementStore) List(_ context.Context) ([]placement.Placement, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listErr != nil {
		return nil, s.listErr
	}
	out := make([]placement.Placement, 0, len(s.placements))
	for _, p := range s.placements {
		out = append(out, p)
	}
	return out, nil
}

func (s *fakeReapPlacementStore) GetComputer(_ context.Context, computerID string) (placement.Placement, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.placements[computerID]
	if !ok {
		return placement.Placement{}, errors.New("not placed")
	}
	return p, nil
}

func (s *fakeReapPlacementStore) Sites(_ context.Context) ([]placement.Site, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.siteErr != nil {
		return nil, s.siteErr
	}
	out := make([]placement.Site, 0, len(s.sites))
	for _, site := range s.sites {
		out = append(out, site)
	}
	return out, nil
}

func (s *fakeReapPlacementStore) Site(_ context.Context, id string) (placement.Site, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.siteErr != nil {
		return placement.Site{}, s.siteErr
	}
	site, ok := s.sites[id]
	if !ok {
		return placement.Site{}, errors.New("site not found")
	}
	return site, nil
}

type fakeReapEndpoint struct {
	siteID     string
	statusFn   func(c MoveComputer, epoch int64) (EndpointStatus, error)
	reapFn     func(c MoveComputer, req SiteReapSupersededRequest) (SupersededVMReport, error)
	reapCalls  int
}

func (e *fakeReapEndpoint) SiteID() string            { return e.siteID }
func (e *fakeReapEndpoint) MintsOwnCredentials() bool { return false }
func (e *fakeReapEndpoint) Preflight(context.Context, MoveComputer, int64, PreflightNeed) (PreflightResult, error) {
	return PreflightResult{}, nil
}
func (e *fakeReapEndpoint) Status(_ context.Context, c MoveComputer, epoch int64) (EndpointStatus, error) {
	if e.statusFn != nil {
		return e.statusFn(c, epoch)
	}
	return EndpointStatus{Site: e.siteID, Image: ImageInfo{Present: true, Epoch: epoch}}, nil
}
func (e *fakeReapEndpoint) QuiesceAndHold(context.Context, MoveComputer, int64, int64, bool) (ImageInfo, error) {
	return ImageInfo{}, nil
}
func (e *fakeReapEndpoint) Checksum(context.Context, MoveComputer, int64) (string, error) {
	return "", nil
}
func (e *fakeReapEndpoint) ReadChunk(context.Context, MoveComputer, int64, int64, int) ([]byte, bool, int, error) {
	return nil, false, 0, nil
}
func (e *fakeReapEndpoint) ImageReceived(context.Context, MoveComputer, int64, int64) (int64, error) {
	return 0, nil
}
func (e *fakeReapEndpoint) WriteChunk(context.Context, MoveComputer, int64, int64, int64, []byte, bool, int64) error {
	return nil
}
func (e *fakeReapEndpoint) FinishImage(context.Context, MoveComputer, int64, int64, string) error {
	return nil
}
func (e *fakeReapEndpoint) Start(context.Context, StartSpec) error              { return nil }
func (e *fakeReapEndpoint) Stop(context.Context, MoveComputer, int64) error     { return nil }
func (e *fakeReapEndpoint) Supersede(context.Context, MoveComputer, int64) error { return nil }
func (e *fakeReapEndpoint) Restore(context.Context, MoveComputer, int64, int64) error {
	return nil
}
func (e *fakeReapEndpoint) ReapSuperseded(_ context.Context, c MoveComputer, req SiteReapSupersededRequest) (SupersededVMReport, error) {
	e.reapCalls++
	if e.reapFn != nil {
		return e.reapFn(c, req)
	}
	return SupersededVMReport{SiteID: e.siteID, VMID: c.VMID, ComputerID: c.ComputerID}, nil
}

type fakeReapOwnerships struct {
	mu    sync.Mutex
	byVM  map[string]*VMOwnership
	byCID map[string]*VMOwnership
}

func newFakeReapOwnerships(rows ...*VMOwnership) *fakeReapOwnerships {
	o := &fakeReapOwnerships{
		byVM:  map[string]*VMOwnership{},
		byCID: map[string]*VMOwnership{},
	}
	for _, r := range rows {
		o.byVM[r.VMID] = r
		o.byCID[r.ComputerID] = r
	}
	return o
}

func (o *fakeReapOwnerships) GetOwnershipByVMID(vmID string) *VMOwnership {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.byVM[vmID]
}

func (o *fakeReapOwnerships) GetOwnershipByComputerID(cid string) *VMOwnership {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.byCID[cid]
}

type fakeReapReceipts struct {
	receipts map[string]MoveReceipt
	err      error
}

func (f *fakeReapReceipts) Load(cid string) (MoveReceipt, bool, error) {
	if f.err != nil {
		return MoveReceipt{}, false, f.err
	}
	r, ok := f.receipts[cid]
	return r, ok, nil
}

func createSupersededAndHold(t *testing.T, stateDir, jailBase, vmID string, name string, payloadSize int, age time.Duration, withHold, withJailHardlink bool) (supPath, holdPath, jailDir string) {
	t.Helper()
	vmDir := filepath.Join(stateDir, vmID)
	if err := os.MkdirAll(vmDir, 0o750); err != nil {
		t.Fatal(err)
	}
	supPath = filepath.Join(vmDir, name)
	data := make([]byte, payloadSize)
	for i := range data {
		data[i] = byte('a' + (i % 23))
	}
	if err := os.WriteFile(supPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if withJailHardlink {
		jailDir = filepath.Join(jailBase, "firecracker", vmID)
		jailRoot := filepath.Join(jailDir, "root")
		if err := os.MkdirAll(jailRoot, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(supPath, filepath.Join(jailRoot, imageFile)); err != nil {
			t.Fatal(err)
		}
		ts := time.Now().Add(-age)
		_ = os.Chtimes(filepath.Join(jailRoot, imageFile), ts, ts)
		_ = os.Chtimes(jailDir, ts, ts)
	}
	if err := os.Chmod(supPath, 0o400); err != nil {
		t.Fatal(err)
	}
	ts := time.Now().Add(-age)
	if err := os.Chtimes(supPath, ts, ts); err != nil {
		t.Fatal(err)
	}
	if withHold {
		holdPath = filepath.Join(vmDir, imageFile)
		if err := os.MkdirAll(holdPath, 0o500); err != nil {
			t.Fatal(err)
		}
		_ = os.Chmod(holdPath, 0o500)
	}
	return supPath, holdPath, jailDir
}

func newTestHomeHostController(t *testing.T, label string) (*HostController, *fakeSiteHost, string, string) {
	t.Helper()
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "vm-state")
	jailBase := filepath.Join(stateDir, ".jail")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatal(err)
	}
	host := newFakeSiteHost()
	hc, err := newHostController(HostConfig{
		Label:          label,
		StateDir:       stateDir,
		JailChrootBase: jailBase,
		JailExecName:   "firecracker",
		StateFile:      func() string { return filepath.Join(dir, ".host-ops-state.json") },
		Host:           func() SiteHost { return host },
		FreeDisk:       func(string) (uint64, error) { return 1 << 40, nil },
		FreeMemMiB:     func() (int, error) { return 1 << 20, nil },
		Now:            func() time.Time { return time.Now().Add(73 * time.Hour) },
	})
	if err != nil {
		t.Fatal(err)
	}
	return hc, host, stateDir, jailBase
}

func TestParseSupersededReapMinAgeNeverBelow72h(t *testing.T) {
	for _, raw := range []string{"", "invalid", "0s", "1m", "24h", "71h59m"} {
		if got := ParseSupersededReapMinAge(raw); got != DefaultSupersededReapMinAge {
			t.Errorf("ParseSupersededReapMinAge(%q) = %s, want %s", raw, got, DefaultSupersededReapMinAge)
		}
	}
	if got := ParseSupersededReapMinAge("96h"); got != 96*time.Hour {
		t.Errorf("ParseSupersededReapMinAge(96h) = %s, want 96h", got)
	}
	t.Setenv("VMCTL_SUPERSEDED_REAP_MIN_AGE", "1h")
	if got := SupersededReapMinAgeFromEnv(os.Getenv); got != DefaultSupersededReapMinAge {
		t.Errorf("env clamp failed: got %s, want %s", got, DefaultSupersededReapMinAge)
	}
	t.Setenv("VMCTL_SUPERSEDED_REAP_MIN_AGE", "120h")
	if got := SupersededReapMinAgeFromEnv(os.Getenv); got != 120*time.Hour {
		t.Errorf("env 120h = %s, want 120h", got)
	}
}

func TestReapSupersededVMSucceedsAndFreesJailHardlinkPreservingHold(t *testing.T) {
	hc, _, stateDir, jailBase := newTestHomeHostController(t, "node-b")

	// F8 + F7: BOTH epoch-only and timestamp-suffixed superseded names work,
	// hardlinked .jail/firecracker/<vm_id>/root/data.img is freed, and 0500
	// data.img placeholder directory stays intact with mode 0500.
	sup1, hold1, jail1 := createSupersededAndHold(t, stateDir, jailBase, "vm1", "data.img.superseded-15", 64*1024, 73*time.Hour, true, true)
	sup2, hold2, jail2 := createSupersededAndHold(t, stateDir, jailBase, "vm2", "data.img.superseded-22.1700000001", 64*1024, 73*time.Hour, true, true)

	// Verify link count is 2 before reap.
	n1, err := statLinkCount(sup1)
	if err != nil || n1 != 2 {
		t.Fatalf("expected hardlink count 2 before reap on %s, got %d (err=%v)", sup1, n1, err)
	}

	// Dry-run first (F9): nothing removed.
	dry := hc.ReapSupersededVM(SupersededReapVMInput{
		VMID:           "vm1",
		ComputerID:     "c1",
		PlacementSite:  "node-a",
		PlacementEpoch: 15, // F5: placement.Epoch == supersededEpoch IS eligible
		PlacementState: placement.StatePlaced,
		TargetVerified: true,
		MinAge:         time.Second, // F2: must clamp to 72h!
		DryRun:         true,
	})
	if dry.WouldReapCount != 1 || dry.ReapedCount != 0 || dry.JailAction != "would_remove" {
		t.Fatalf("unexpected dry-run report: %+v", dry)
	}
	if _, err := os.Stat(sup1); err != nil {
		t.Fatalf("dry-run deleted %s: %v", sup1, err)
	}
	if _, err := os.Stat(jail1); err != nil {
		t.Fatalf("dry-run deleted %s: %v", jail1, err)
	}

	// Active reap on vm1 (exact epoch match 15 == 15) and vm2 (epoch 25 >= 22, ns suffix).
	res1 := hc.ReapSupersededVM(SupersededReapVMInput{
		VMID:           "vm1",
		ComputerID:     "c1",
		PlacementSite:  "node-a",
		PlacementEpoch: 15,
		PlacementState: placement.StatePlaced,
		TargetVerified: true,
	})
	if res1.ReapedCount != 1 || res1.JailAction != "removed" || !res1.PlaceholderKept || res1.BytesReclaimed == 0 {
		t.Fatalf("unexpected res1: %+v", res1)
	}
	if _, err := os.Lstat(sup1); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s still exists after reap: %v", sup1, err)
	}
	if _, err := os.Lstat(jail1); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s still exists after reap: %v", jail1, err)
	}
	hi1, err := os.Lstat(hold1)
	if err != nil || !hi1.IsDir() || hi1.Mode().Perm() != 0o500 {
		t.Fatalf("0500 hold placeholder broken: info=%v err=%v", hi1, err)
	}

	res2 := hc.ReapSupersededVM(SupersededReapVMInput{
		VMID:           "vm2",
		ComputerID:     "c2",
		PlacementSite:  "node-a",
		PlacementEpoch: 25,
		PlacementState: placement.StatePlaced,
		TargetVerified: true,
	})
	if res2.ReapedCount != 1 || res2.JailAction != "removed" || !res2.PlaceholderKept {
		t.Fatalf("unexpected res2: %+v", res2)
	}
	if _, err := os.Lstat(sup2); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s still exists: %v", sup2, err)
	}
	if _, err := os.Lstat(jail2); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s still exists: %v", jail2, err)
	}
	if hi2, err := os.Lstat(hold2); err != nil || !hi2.IsDir() {
		t.Fatalf("vm2 hold dir missing: %v", err)
	}

	// Idempotent rerun (F9): 0 reaped, placeholder untouched.
	again := hc.ReapSupersededVM(SupersededReapVMInput{
		VMID:           "vm1",
		ComputerID:     "c1",
		PlacementSite:  "node-a",
		PlacementEpoch: 15,
		PlacementState: placement.StatePlaced,
		TargetVerified: true,
	})
	if again.ReapedCount != 0 || len(again.Files) != 0 {
		t.Fatalf("expected idempotent noop on rerun, got %+v", again)
	}
	if _, err := os.Lstat(hold1); err != nil {
		t.Fatalf("idempotent rerun removed hold placeholder: %v", err)
	}
}

func TestReapSupersededVMRefusesAllUnsafeConditions(t *testing.T) {
	baseInput := SupersededReapVMInput{
		VMID:           "vm1",
		ComputerID:     "c1",
		PlacementSite:  "node-a",
		PlacementEpoch: 20,
		PlacementState: placement.StatePlaced,
		TargetVerified: true,
	}

	t.Run("age_below_72h_including_clamped_option", func(t *testing.T) {
		hc, _, stateDir, jailBase := newTestHomeHostController(t, "node-b")
		hc.SetNow(time.Now)
		sup, _, jail := createSupersededAndHold(t, stateDir, jailBase, "vm1", "data.img.superseded-15", 8192, 71*time.Hour+59*time.Minute, true, true)
		in := baseInput
		in.MinAge = 10 * time.Minute // must clamp to 72h
		rep := hc.ReapSupersededVM(in)
		if rep.ReapedCount != 0 || rep.SkippedCount != 1 || rep.Files[0].Reason != "too_young" {
			t.Fatalf("expected too_young skip, got %+v", rep)
		}
		if _, err := os.Stat(sup); err != nil {
			t.Fatalf("file deleted despite <72h: %v", err)
		}
		if _, err := os.Stat(jail); err != nil {
			t.Fatalf("jail deleted despite skipped superseded file: %v", err)
		}
	})

	t.Run("mixed_old_and_young_superseded_keeps_jail", func(t *testing.T) {
		hc, _, stateDir, jailBase := newTestHomeHostController(t, "node-b")
		oldSup, _, jail := createSupersededAndHold(t, stateDir, jailBase, "vm1", "data.img.superseded-10", 8192, 80*time.Hour, true, true)
		// youngSup has ModTime 24h in the future relative to real time so under Now=+73h it is only 49h old (<72h).
		youngSup, _, _ := createSupersededAndHold(t, stateDir, jailBase, "vm1", "data.img.superseded-15", 8192, -24*time.Hour, false, false)
		rep := hc.ReapSupersededVM(baseInput)
		if rep.ReapedCount != 1 || rep.SkippedCount != 1 || rep.JailAction != "skipped" {
			t.Fatalf("expected old reaped, young skipped, jail skipped: %+v", rep)
		}
		if _, err := os.Lstat(oldSup); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("old superseded should be gone: %v", err)
		}
		if _, err := os.Stat(youngSup); err != nil {
			t.Fatalf("young superseded deleted: %v", err)
		}
		if _, err := os.Stat(jail); err != nil {
			t.Fatalf("jail deleted while another superseded file remained: %v", err)
		}
	})

	t.Run("locally_running_live_process_or_unknown", func(t *testing.T) {
		hc, host, stateDir, jailBase := newTestHomeHostController(t, "node-b")
		sup, _, _ := createSupersededAndHold(t, stateDir, jailBase, "vm1", "data.img.superseded-15", 8192, 75*time.Hour, true, true)

		host.orphans["vm1"] = true
		rep := hc.ReapSupersededVM(baseInput)
		if rep.ReapedCount != 0 || rep.SkipReason == "" {
			t.Fatalf("expected skip when live running, got %+v", rep)
		}
		delete(host.orphans, "vm1")

		host.liveErr = errors.New("proc unreadable")
		rep = hc.ReapSupersededVM(baseInput)
		if rep.ReapedCount != 0 || rep.SkipReason == "" {
			t.Fatalf("expected fail-closed skip on LiveVMs err, got %+v", rep)
		}
		host.liveErr = nil

		host.vms["vm1"] = &VMInstanceInfo{State: "running", Healthy: true}
		rep = hc.ReapSupersededVM(baseInput)
		if rep.ReapedCount != 0 || rep.SkipReason == "" {
			t.Fatalf("expected skip when manager GetVM running, got %+v", rep)
		}
		delete(host.vms, "vm1")

		if _, err := os.Stat(sup); err != nil {
			t.Fatalf("file deleted when VM active: %v", err)
		}
	})

	t.Run("vm_gate_busy_refuses", func(t *testing.T) {
		hc, _, stateDir, jailBase := newTestHomeHostController(t, "node-b")
		sup, _, _ := createSupersededAndHold(t, stateDir, jailBase, "vm1", "data.img.superseded-15", 8192, 75*time.Hour, true, false)
		g := hc.gate("vm1")
		if err := g.beginStart(); err != nil {
			t.Fatalf("beginStart: %v", err)
		}
		defer g.endStart()

		rep := hc.ReapSupersededVM(baseInput)
		if rep.ReapedCount != 0 || rep.SkipReason != "vm_gate_busy" {
			t.Fatalf("expected vm_gate_busy, got %+v", rep)
		}
		if _, err := os.Stat(sup); err != nil {
			t.Fatalf("sup deleted during start gate: %v", err)
		}
	})

	t.Run("regular_live_data_img_or_in_flight_move_files_refuse", func(t *testing.T) {
		hc, _, stateDir, jailBase := newTestHomeHostController(t, "node-b")
		sup, _, _ := createSupersededAndHold(t, stateDir, jailBase, "vm1", "data.img.superseded-15", 8192, 75*time.Hour, false, true)
		livePath := filepath.Join(stateDir, "vm1", imageFile)

		// Regular live data.img
		if err := os.WriteFile(livePath, []byte("live"), 0o600); err != nil {
			t.Fatal(err)
		}
		rep := hc.ReapSupersededVM(baseInput)
		if rep.ReapedCount != 0 || rep.SkipReason != "data_img_is_regular_file" {
			t.Fatalf("expected data_img_is_regular_file, got %+v", rep)
		}
		_ = os.Remove(livePath)

		// Non-empty data.img dir
		if err := os.MkdirAll(filepath.Join(livePath, "stray"), 0o700); err != nil {
			t.Fatal(err)
		}
		rep = hc.ReapSupersededVM(baseInput)
		if rep.ReapedCount != 0 || rep.SkipReason != "data_img_dir_nonempty" {
			t.Fatalf("expected data_img_dir_nonempty, got %+v", rep)
		}
		_ = os.RemoveAll(livePath)

		// Symlink data.img
		if err := os.Symlink(sup, livePath); err != nil {
			t.Fatal(err)
		}
		rep = hc.ReapSupersededVM(baseInput)
		if rep.ReapedCount != 0 || rep.SkipReason != "data_img_symlink" {
			t.Fatalf("expected data_img_symlink, got %+v", rep)
		}
		_ = os.Remove(livePath)

		// In-flight cold-move artifacts: data.img.moved-*, data.img.incoming, data.img.install.json, data.img.staging
		for _, artifact := range []string{"data.img.moved-16", "data.img.incoming", "data.img.install.json", "data.img.staging-1"} {
			p := filepath.Join(stateDir, "vm1", artifact)
			if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			rep = hc.ReapSupersededVM(baseInput)
			if rep.ReapedCount != 0 || rep.SkipReason == "" {
				t.Fatalf("artifact %s was not refused: %+v", artifact, rep)
			}
			_ = os.Remove(p)
		}
		if _, err := os.Stat(sup); err != nil {
			t.Fatalf("sup deleted during unsafe file conditions: %v", err)
		}
	})

	t.Run("non_matching_or_symlinked_superseded_and_mount_in_jail_refuse", func(t *testing.T) {
		hc, _, stateDir, jailBase := newTestHomeHostController(t, "node-b")
		vmDir := filepath.Join(stateDir, "vm1")
		if err := os.MkdirAll(vmDir, 0o750); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-80 * time.Hour)
		for _, name := range []string{"data.img.superseded-0", "data.img.superseded-abc", "data.img.superseded-5.bad", "data.img.stray-15", "data.img.backup"} {
			p := filepath.Join(vmDir, name)
			if err := os.WriteFile(p, []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			_ = os.Chtimes(p, old, old)
		}
		// Add a symlink named data.img.superseded-15
		target := filepath.Join(vmDir, "data.img.backup")
		sym := filepath.Join(vmDir, "data.img.superseded-15")
		if err := os.Symlink(target, sym); err != nil {
			t.Fatal(err)
		}
		// Add a real eligible file + hardlinked jail, with active mount hook
		supOK, _, jail := createSupersededAndHold(t, stateDir, jailBase, "vm1", "data.img.superseded-16", 8192, 80*time.Hour, true, true)
		hc.SetHasMountUnder(func(dir string) (bool, error) {
			return dir == jail, nil
		})

		rep := hc.ReapSupersededVM(baseInput)
		if rep.ReapedCount != 1 || rep.SkippedCount != 1 {
			t.Fatalf("expected supOK reaped and symlink skipped, got %+v", rep)
		}
		if rep.JailAction != "skipped" {
			t.Fatalf("expected jail skipped, got %+v", rep)
		}
		if _, err := os.Lstat(supOK); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("supOK not reaped: %v", err)
		}
		for _, keep := range []string{"data.img.superseded-0", "data.img.superseded-abc", "data.img.superseded-5.bad", "data.img.stray-15", "data.img.backup", "data.img.superseded-15"} {
			if _, err := os.Lstat(filepath.Join(vmDir, keep)); err != nil {
				t.Fatalf("ignored/symlinked file %s was deleted: %v", keep, err)
			}
		}
		if _, err := os.Stat(jail); err != nil {
			t.Fatalf("jail deleted while symlink superseded remained: %v", err)
		}

		// Now remove the symlink so ONLY jail_has_active_mount remains as guard.
		if err := os.Remove(sym); err != nil {
			t.Fatal(err)
		}
		repMount := hc.ReapSupersededVM(baseInput)
		if repMount.JailAction != "skipped" || repMount.JailSkipReason != "jail_has_active_mount" {
			t.Fatalf("expected jail skipped due to mount, got %+v", repMount)
		}
		if _, err := os.Stat(jail); err != nil {
			t.Fatalf("mounted jail deleted: %v", err)
		}
	})

	t.Run("same_host_epoch_behind_or_unverified_placement_refuse", func(t *testing.T) {
		hc, _, stateDir, jailBase := newTestHomeHostController(t, "node-b")
		sup, _, _ := createSupersededAndHold(t, stateDir, jailBase, "vm1", "data.img.superseded-20", 8192, 80*time.Hour, true, false)

		badCases := []struct {
			name string
			mod  func(*SupersededReapVMInput)
		}{
			{"empty_site", func(i *SupersededReapVMInput) { i.PlacementSite = "" }},
			{"same_site_home", func(i *SupersededReapVMInput) { i.PlacementSite = "node-b" }},
			{"non_placed_state", func(i *SupersededReapVMInput) { i.PlacementState = placement.StateMoving }},
			{"stuck_placement", func(i *SupersededReapVMInput) { i.PlacementStuck = "failed@verify" }},
			{"target_not_verified", func(i *SupersededReapVMInput) { i.TargetVerified = false }},
		}
		for _, tc := range badCases {
			in := baseInput
			tc.mod(&in)
			rep := hc.ReapSupersededVM(in)
			if rep.ReapedCount != 0 || rep.SkipReason == "" {
				t.Fatalf("%s did not fail closed: %+v", tc.name, rep)
			}
		}

		// File-level epoch check: placement.Epoch < supersededEpoch
		in := baseInput
		in.PlacementEpoch = 19
		rep := hc.ReapSupersededVM(in)
		if rep.ReapedCount != 0 || rep.SkippedCount != 1 || rep.Files[0].Reason != "placement_epoch_behind" {
			t.Fatalf("expected placement_epoch_behind, got %+v", rep)
		}
		if _, err := os.Stat(sup); err != nil {
			t.Fatalf("file deleted despite placement failures: %v", err)
		}
	})
}

func TestSupersededReaperCoordinatorChecksAndRefuses(t *testing.T) {
	newSetup := func(t *testing.T) (*SupersededReaper, *HostController, *fakeReapPlacementStore, *fakeReapEndpoint, *fakeReapReceipts, *fakeReapOwnerships, string, string) {
		t.Helper()
		hc, _, stateDir, jailBase := newTestHomeHostController(t, "node-b")
		store := &fakeReapPlacementStore{
			placements: map[string]placement.Placement{
				"c1": {ComputerID: "c1", SiteID: "node-a", State: placement.StatePlaced, Epoch: 15},
			},
			sites: map[string]placement.Site{
				"node-b": {ID: "node-b", State: placement.SiteActive},
				"node-a": {ID: "node-a", State: placement.SiteActive, Endpoint: "http://10.66.0.2:8093"},
			},
		}
		epA := &fakeReapEndpoint{
			siteID: "node-a",
			statusFn: func(c MoveComputer, epoch int64) (EndpointStatus, error) {
				return EndpointStatus{
					Site:          "node-a",
					Running:       true,
					Healthy:       true,
					StartedAtMove: epoch,
					Image:         ImageInfo{Present: true, Epoch: epoch},
				}, nil
			},
		}
		receipts := &fakeReapReceipts{receipts: map[string]MoveReceipt{}}
		owns := newFakeReapOwnerships(&VMOwnership{
			ComputerID: "c1",
			VMID:       "vm1",
			UserID:     "u1",
			State:      VMStateStopped,
		})
		hc.SetOwnershipInactiveChecker(func(vmID string) string {
			own := owns.GetOwnershipByVMID(vmID)
			if own == nil {
				return "ownership_missing"
			}
			if own.BootClaim != nil {
				return "ownership_boot_claim"
			}
			if own.State == VMStateActive || own.State == VMStateBooting || own.State == VMStateDegraded {
				return "ownership_active"
			}
			return ""
		})
		reaper := &SupersededReaper{
			HostController: hc,
			HomeID:         "node-b",
			Placements:     store,
			Receipts:       receipts,
			Ownerships:     owns,
			Endpoints: func(_ context.Context, siteID string) (MoveEndpoint, error) {
				if siteID == "node-a" {
					return epA, nil
				}
				return nil, fmt.Errorf("unknown endpoint %s", siteID)
			},
		}
		return reaper, hc, store, epA, receipts, owns, stateDir, jailBase
	}

	t.Run("ownership_active_or_boot_claim_on_home_refuses", func(t *testing.T) {
		reaper, _, _, _, _, owns, stateDir, jailBase := newSetup(t)
		sup, _, _ := createSupersededAndHold(t, stateDir, jailBase, "vm1", "data.img.superseded-15", 8192, 80*time.Hour, true, true)
		owns.byVM["vm1"].State = VMStateActive
		rep := reaper.ReapAll(context.Background(), false)
		if rep.ReapedFiles != 0 {
			t.Fatalf("reaped while home ownership active: %+v", rep)
		}
		owns.byVM["vm1"].State = VMStateStopped
		owns.byVM["vm1"].BootClaim = &BootClaim{}
		rep = reaper.ReapAll(context.Background(), false)
		if rep.ReapedFiles != 0 {
			t.Fatalf("reaped while BootClaim non-nil: %+v", rep)
		}
		if _, err := os.Stat(sup); err != nil {
			t.Fatalf("file deleted: %v", err)
		}
	})

	t.Run("placement_list_or_target_site_errors_fail_closed", func(t *testing.T) {
		reaper, _, store, epA, receipts, _, stateDir, jailBase := newSetup(t)
		sup, _, _ := createSupersededAndHold(t, stateDir, jailBase, "vm1", "data.img.superseded-15", 8192, 80*time.Hour, true, true)

		// Target status unreachable
		epA.statusFn = func(MoveComputer, int64) (EndpointStatus, error) {
			return EndpointStatus{}, errors.New("dial timeout")
		}
		rep := reaper.ReapAll(context.Background(), false)
		if rep.ReapedFiles != 0 {
			t.Fatalf("reaped when target status unreachable: %+v", rep)
		}

		// Target status Unknown
		epA.statusFn = func(_ MoveComputer, epoch int64) (EndpointStatus, error) {
			return EndpointStatus{Site: "node-a", Unknown: true, Image: ImageInfo{Present: true, Epoch: epoch}}, nil
		}
		if rep := reaper.ReapAll(context.Background(), false); rep.ReapedFiles != 0 {
			t.Fatalf("reaped when target Unknown=true: %+v", rep)
		}

		// Target image superseded / missing / moved
		epA.statusFn = func(_ MoveComputer, epoch int64) (EndpointStatus, error) {
			return EndpointStatus{Site: "node-a", Image: ImageInfo{Present: true, Superseded: true, Epoch: epoch}}, nil
		}
		if rep := reaper.ReapAll(context.Background(), false); rep.ReapedFiles != 0 {
			t.Fatalf("reaped when target image Superseded=true: %+v", rep)
		}

		// Target running & unhealthy
		epA.statusFn = func(_ MoveComputer, epoch int64) (EndpointStatus, error) {
			return EndpointStatus{Site: "node-a", Running: true, Healthy: false, StartedAtMove: epoch, Image: ImageInfo{Present: true, Epoch: epoch}}, nil
		}
		if rep := reaper.ReapAll(context.Background(), false); rep.ReapedFiles != 0 {
			t.Fatalf("reaped when target Running && !Healthy: %+v", rep)
		}

		// Receipt stuck for epoch 15
		epA.statusFn = func(_ MoveComputer, epoch int64) (EndpointStatus, error) {
			return EndpointStatus{Site: "node-a", Running: false, Image: ImageInfo{Present: true, Epoch: epoch}}, nil
		}
		receipts.receipts["c1"] = MoveReceipt{ComputerID: "c1", Outcome: "stuck", EpochMoving: 15}
		if rep := reaper.ReapAll(context.Background(), false); rep.ReapedFiles != 0 {
			t.Fatalf("reaped when move receipt stuck: %+v", rep)
		}
		delete(receipts.receipts, "c1")

		// Placement TargetSiteID set
		p := store.placements["c1"]
		p.TargetSiteID = "node-c"
		store.placements["c1"] = p
		if rep := reaper.ReapAll(context.Background(), false); rep.ReapedFiles != 0 {
			t.Fatalf("reaped when TargetSiteID non-empty: %+v", rep)
		}
		p.TargetSiteID = ""
		store.placements["c1"] = p

		// Cleanly stopped/hibernated target (!Running, Image.Present, !Unknown) MUST pass!
		if _, err := os.Stat(sup); err != nil {
			t.Fatalf("file deleted prematurely: %v", err)
		}
		rep = reaper.ReapAll(context.Background(), false)
		if rep.ReapedFiles != 1 || rep.JailsRemoved != 1 {
			t.Fatalf("expected stopped verified target to allow reap, got %+v", rep)
		}
	})
}

func TestHomeToSiteSignedReapSupersededEndToEnd(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer := NewInstructionSigner(priv)

	// Site A (node-a) setup
	dirA := t.TempDir()
	stateA := filepath.Join(dirA, "vm-state")
	jailA := filepath.Join(stateA, ".jail")
	hostA := newFakeSiteHost()
	ctlA, err := NewSiteController(SiteConfig{
		SiteID:         "node-a",
		StateDir:       stateA,
		JailChrootBase: jailA,
		JailExecName:   "firecracker",
		StateFile:      filepath.Join(dirA, ".site-instructions.json"),
		Verifier:       NewInstructionVerifier(pub, "node-a"),
		Host:           hostA,
		FreeDisk:       func(string) (uint64, error) { return 1 << 40, nil },
		FreeMemMiB:     func() (int, error) { return 1 << 20, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctlA.hc.SetNow(func() time.Time { return time.Now().Add(73 * time.Hour) })
	srvMux := server.NewServer("node-a-test", "0")
	ctlA.RegisterSiteRoutes(srvMux)
	srvA := httptest.NewServer(srvMux)
	t.Cleanup(srvA.Close)

	// Home (node-b) setup
	hcB, _, stateB, jailB := newTestHomeHostController(t, "node-b")
	// Scenario:
	// - c1 (vm1): currently placed on node-b (epoch 18); leftover on node-a (data.img.superseded-18 + jail)
	// - c2 (vm2): currently placed on node-a (epoch 12); leftover on node-b (data.img.superseded-12 + jail)
	// - c3 (vm3): currently placed on node-b (epoch 9), NEVER existed on node-a
	supA, holdA, jailDirA := createSupersededAndHold(t, stateA, jailA, "vm1", "data.img.superseded-18", 32*1024, 80*time.Hour, true, true)
	supB, holdB, jailDirB := createSupersededAndHold(t, stateB, jailB, "vm2", "data.img.superseded-12", 32*1024, 80*time.Hour, true, true)

	store := &fakeReapPlacementStore{
		placements: map[string]placement.Placement{
			"c1": {ComputerID: "c1", SiteID: "node-b", State: placement.StatePlaced, Epoch: 18},
			"c2": {ComputerID: "c2", SiteID: "node-a", State: placement.StatePlaced, Epoch: 12},
			"c3": {ComputerID: "c3", SiteID: "node-b", State: placement.StatePlaced, Epoch: 9},
		},
		sites: map[string]placement.Site{
			"node-b": {ID: "node-b", State: placement.SiteActive},
			"node-a": {ID: "node-a", State: placement.SiteActive, Endpoint: srvA.URL},
		},
	}
	owns := newFakeReapOwnerships(
		&VMOwnership{ComputerID: "c1", VMID: "vm1", UserID: "u1", State: VMStateActive},
		&VMOwnership{ComputerID: "c2", VMID: "vm2", UserID: "u2", State: VMStateStopped},
		&VMOwnership{ComputerID: "c3", VMID: "vm3", UserID: "u3", State: VMStateActive},
	)
	hcB.SetOwnershipInactiveChecker(func(vmID string) string {
		if own := owns.GetOwnershipByVMID(vmID); own != nil && own.State == VMStateStopped && own.BootClaim == nil {
			return ""
		}
		return "ownership_active"
	})

	// Put live verified image for c2 on node-a (target for c2)
	vm2DirA := filepath.Join(stateA, "vm2")
	if err := os.MkdirAll(vm2DirA, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vm2DirA, imageFile), []byte("live-c2-on-node-a"), 0o600); err != nil {
		t.Fatal(err)
	}

	clientA := &SiteClient{Site: "node-a", BaseURL: srvA.URL, Signer: signer}
	epB := &fakeReapEndpoint{
		siteID: "node-b",
		statusFn: func(c MoveComputer, epoch int64) (EndpointStatus, error) {
			return EndpointStatus{
				Site:          "node-b",
				Running:       true,
				Healthy:       true,
				StartedAtMove: epoch,
				Image:         ImageInfo{Present: true, Epoch: epoch},
			}, nil
		},
	}
	reaper := &SupersededReaper{
		HostController: hcB,
		HomeID:         "node-b",
		Placements:     store,
		Ownerships:     owns,
		Endpoints: func(_ context.Context, siteID string) (MoveEndpoint, error) {
			switch siteID {
			case "node-a":
				return clientA, nil
			case "node-b":
				return epB, nil
			default:
				return nil, fmt.Errorf("unknown site %s", siteID)
			}
		},
	}

	// Execute full multi-site sweep
	rep := reaper.ReapAll(context.Background(), false)
	if len(rep.Errors) != 0 || rep.ReapedFiles != 2 || rep.JailsRemoved != 2 {
		t.Fatalf("unexpected e2e report: %+v", rep)
	}
	// Verify BOTH node-a (supA, jailDirA) and node-b (supB, jailDirB) cleaned while holds stay intact!
	for _, p := range []string{supA, jailDirA, supB, jailDirB} {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s still exists after e2e reap: %v", p, err)
		}
	}
	for _, h := range []string{holdA, holdB} {
		if fi, err := os.Lstat(h); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o500 {
			t.Fatalf("hold dir %s broken: fi=%v err=%v", h, fi, err)
		}
	}
	// Verify c3 (which never ran on node-a) did NOT pollute .site-instructions.json Bound map!
	ctlA.hc.mu.Lock()
	_, boundC3 := ctlA.hc.st.Bound["vm3"]
	ctlA.hc.mu.Unlock()
	if boundC3 {
		t.Fatal("reap created spurious Bound entry for vm3 which never ran on node-a")
	}

	// Security fences on POST /internal/site/reap-superseded (F10):
	rawBody, _ := json.Marshal(SiteReapSupersededRequest{
		VMID:           "vm1",
		PlacementSite:  "node-a", // WRONG: says placed on THIS site!
		PlacementEpoch: 18,
		TargetVerified: true,
	})
	req, _ := http.NewRequest(http.MethodPost, srvA.URL+"/internal/site/reap-superseded", bytes.NewReader(rawBody))
	if err := signer.Sign(req, "reap_superseded", "c1", 18, "node-a", rawBody); err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 403/409 when PlacementSite == this site, got %d", resp.StatusCode)
	}

	// Wrong op signature on /internal/site/reap-superseded must 403
	req2, _ := http.NewRequest(http.MethodPost, srvA.URL+"/internal/site/reap-superseded", bytes.NewReader(rawBody))
	if err := signer.Sign(req2, "status", "c1", 18, "node-a", rawBody); err != nil {
		t.Fatal(err)
	}
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on wrong op signature, got %d", resp2.StatusCode)
	}

	// Wrong computer_id for bound vm2 on node-a must 409 (principal/computer mismatch)
	if err := ctlA.hc.Touch("vm2", "c2"); err != nil {
		t.Fatal(err)
	}
	badCIDBody, _ := json.Marshal(SiteReapSupersededRequest{
		VMID:           "vm2",
		PlacementSite:  "node-b",
		PlacementEpoch: 20,
		TargetVerified: true,
	})
	req3, _ := http.NewRequest(http.MethodPost, srvA.URL+"/internal/site/reap-superseded", bytes.NewReader(badCIDBody))
	if err := signer.Sign(req3, "reap_superseded", "c999", 20, "node-a", badCIDBody); err != nil {
		t.Fatal(err)
	}
	resp3, err := http.DefaultClient.Do(req3)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp3.Body.Close()
	if resp3.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on wrong computer_id for bound vm2, got %d", resp3.StatusCode)
	}

	// HTTP Handler inspection & auth test (F9):
	h := NewHandler(NewOwnershipRegistry(""))
	h.SetSupersededReaper(reaper)
	recUnauth := httptest.NewRecorder()
	h.HandleReapSuperseded(recUnauth, &http.Request{
		Method:     http.MethodGet,
		RemoteAddr: "203.0.113.10:1234",
		Header:     http.Header{"X-Forwarded-For": {"203.0.113.10"}},
	})
	if recUnauth.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-internal caller, got %d", recUnauth.Code)
	}
	recDry := httptest.NewRecorder()
	reqDry := httptest.NewRequest(http.MethodGet, "/internal/vmctl/reap-superseded", nil)
	reqDry.RemoteAddr = "127.0.0.1:1234"
	h.HandleReapSuperseded(recDry, reqDry)
	if recDry.Code != http.StatusOK {
		t.Fatalf("expected 200 on dry-run GET, got %d (%s)", recDry.Code, recDry.Body.String())
	}
	var gotRep SupersededReapReport
	if err := json.Unmarshal(recDry.Body.Bytes(), &gotRep); err != nil {
		t.Fatalf("decode dry-run JSON: %v", err)
	}
	if !gotRep.DryRun || gotRep.MinAgeSeconds != int64(DefaultSupersededReapMinAge.Seconds()) {
		t.Fatalf("unexpected handler report: %+v", gotRep)
	}
}

func TestReapSupersededVMConcurrentStartRaceFree(t *testing.T) {
	hc, _, stateDir, jailBase := newTestHomeHostController(t, "node-b")
	_, _, _ = createSupersededAndHold(t, stateDir, jailBase, "vm1", "data.img.superseded-10", 16*1024, 80*time.Hour, true, true)
	_, _, _ = createSupersededAndHold(t, stateDir, jailBase, "vm2", "data.img.superseded-10", 16*1024, 80*time.Hour, true, true)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if end, err := hc.BeginOrdinaryStart("vm2", func() (string, int64, error) { return "c2", 1, nil }); err == nil {
				end()
			}
		}()
		go func() {
			defer wg.Done()
			_ = hc.ReapSupersededVM(SupersededReapVMInput{
				VMID:           "vm1",
				ComputerID:     "c1",
				PlacementSite:  "node-a",
				PlacementEpoch: 12,
				PlacementState: placement.StatePlaced,
				TargetVerified: true,
			})
			_ = hc.ReapSupersededVM(SupersededReapVMInput{
				VMID:           "vm2",
				ComputerID:     "c2",
				PlacementSite:  "node-a",
				PlacementEpoch: 12,
				PlacementState: placement.StatePlaced,
				TargetVerified: true,
			})
		}()
	}
	wg.Wait()
}

func TestReapSupersededReviewRegressions(t *testing.T) {
	t.Run("home_controller_set_label_blocks_same_host_reap", func(t *testing.T) {
		dir := t.TempDir()
		stateDir := filepath.Join(dir, "vm-state")
		jailBase := filepath.Join(stateDir, ".jail")
		if err := os.MkdirAll(stateDir, 0o750); err != nil {
			t.Fatal(err)
		}
		hc, err := NewHomeHostController(NewOwnershipRegistry(stateDir), filepath.Join(stateDir, "host-ops-state.json"), nil)
		if err != nil {
			t.Fatal(err)
		}
		hc.SetJailConfig(jailBase, "firecracker")
		hc.SetNow(func() time.Time { return time.Now().Add(73 * time.Hour) })
		hc.SetLabel("node-b")
		sup, _, _ := createSupersededAndHold(t, stateDir, jailBase, "vm1", "data.img.superseded-15", 8192, 80*time.Hour, true, true)
		rep := hc.ReapSupersededVM(SupersededReapVMInput{
			VMID:           "vm1",
			ComputerID:     "c1",
			PlacementSite:  "node-b",
			PlacementEpoch: 15,
			PlacementState: placement.StatePlaced,
			TargetVerified: true,
		})
		if rep.SiteID != "node-b" || rep.SkipReason != "placed_on_this_host" || rep.ReapedCount != 0 {
			t.Fatalf("expected SiteID=node-b placed_on_this_host skip, got %+v", rep)
		}
		if _, err := os.Stat(sup); err != nil {
			t.Fatalf("superseded file deleted on same host: %v", err)
		}
	})

	t.Run("old_mtime_with_fresh_ctime_is_too_young", func(t *testing.T) {
		hc, _, stateDir, jailBase := newTestHomeHostController(t, "node-b")
		hc.SetNow(time.Now) // real wall clock: ctime is NOW even though mtime is 10 days old
		sup, _, jail := createSupersededAndHold(t, stateDir, jailBase, "vm1", "data.img.superseded-15", 8192, 10*24*time.Hour, true, true)
		rep := hc.ReapSupersededVM(SupersededReapVMInput{
			VMID:           "vm1",
			ComputerID:     "c1",
			PlacementSite:  "node-a",
			PlacementEpoch: 15,
			PlacementState: placement.StatePlaced,
			TargetVerified: true,
		})
		if rep.ReapedCount != 0 || rep.SkippedCount != 1 || rep.Files[0].Reason != "too_young" {
			t.Fatalf("expected too_young due to fresh ctime, got %+v", rep)
		}
		if _, err := os.Stat(sup); err != nil {
			t.Fatalf("superseded file deleted despite fresh ctime: %v", err)
		}
		if _, err := os.Stat(jail); err != nil {
			t.Fatalf("jail deleted despite fresh ctime: %v", err)
		}
	})

	t.Run("target_image_epoch_behind_placement_after_abandoned_move_still_reaps_older_superseded", func(t *testing.T) {
		hc, _, stateDir, jailBase := newTestHomeHostController(t, "node-b")
		supOld, _, _ := createSupersededAndHold(t, stateDir, jailBase, "vm1", "data.img.superseded-10", 8192, 80*time.Hour, true, true)
		store := &fakeReapPlacementStore{
			placements: map[string]placement.Placement{
				// Abandoned move bumped placement epoch to 15, while target's live image was installed at epoch 12 (>= 10).
				"c1": {ComputerID: "c1", SiteID: "node-a", State: placement.StatePlaced, Epoch: 15},
			},
			sites: map[string]placement.Site{
				"node-b": {ID: "node-b", State: placement.SiteActive},
				"node-a": {ID: "node-a", State: placement.SiteActive},
			},
		}
		owns := newFakeReapOwnerships(&VMOwnership{ComputerID: "c1", VMID: "vm1", UserID: "u1", State: VMStateStopped})
		epA := &fakeReapEndpoint{
			statusFn: func(MoveComputer, int64) (EndpointStatus, error) {
				return EndpointStatus{Site: "node-a", Running: false, Image: ImageInfo{Present: true, Epoch: 12}}, nil
			},
		}
		reaper := &SupersededReaper{
			HostController: hc,
			HomeID:         "node-b",
			Placements:     store,
			Ownerships:     owns,
			Endpoints:      func(context.Context, string) (MoveEndpoint, error) { return epA, nil },
		}
		rep := reaper.ReapAll(context.Background(), false)
		if rep.ReapedFiles != 1 || rep.JailsRemoved != 1 {
			t.Fatalf("expected reap to succeed when target image epoch 12 >= superseded 10 (placement 15): %+v", rep)
		}
		if _, err := os.Lstat(supOld); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected supOld removed, err=%v", err)
		}

		// Now verify a superseded file with epoch 14 > target image epoch 12 is refused!
		supNewer, _, _ := createSupersededAndHold(t, stateDir, jailBase, "vm1", "data.img.superseded-14", 8192, 80*time.Hour, true, false)
		rep2 := reaper.ReapAll(context.Background(), false)
		if rep2.ReapedFiles != 0 || rep2.SkippedFiles != 1 || rep2.VMs[0].Files[0].Reason != "target_image_epoch_behind" {
			t.Fatalf("expected target_image_epoch_behind for superseded-14 vs target image 12, got %+v", rep2)
		}
		if _, err := os.Stat(supNewer); err != nil {
			t.Fatalf("supNewer deleted despite target image behind: %v", err)
		}
	})

	t.Run("hardlinked_jail_bytes_counted_once", func(t *testing.T) {
		hc, _, stateDir, jailBase := newTestHomeHostController(t, "node-b")
		sup, _, _ := createSupersededAndHold(t, stateDir, jailBase, "vm1", "data.img.superseded-15", 64*1024, 80*time.Hour, true, true)
		fi, err := os.Lstat(sup)
		if err != nil {
			t.Fatal(err)
		}
		wantAlloc := uint64(allocatedBytes(fi))
		rep := hc.ReapSupersededVM(SupersededReapVMInput{
			VMID:           "vm1",
			ComputerID:     "c1",
			PlacementSite:  "node-a",
			PlacementEpoch: 15,
			PlacementState: placement.StatePlaced,
			TargetVerified: true,
		})
		if rep.ReapedCount != 1 || rep.JailAction != "removed" {
			t.Fatalf("unexpected reap result: %+v", rep)
		}
		if rep.BytesReclaimed != wantAlloc {
			t.Fatalf("hardlinked inode bytes double-counted or wrong: got %d, want %d", rep.BytesReclaimed, wantAlloc)
		}
	})

	t.Run("post_reap_rejects_unknown_json_fields", func(t *testing.T) {
		hc, _, _, _ := newTestHomeHostController(t, "node-b")
		h := NewHandler(NewOwnershipRegistry(""))
		h.SetSupersededReaper(&SupersededReaper{HostController: hc, HomeID: "node-b", Placements: &fakeReapPlacementStore{}})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/internal/vmctl/reap-superseded", strings.NewReader(`{"dryrun":true}`))
		req.RemoteAddr = "127.0.0.1:1234"
		h.HandleReapSuperseded(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 on unknown JSON field, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("missing_placeholder_with_superseded_file_fails_closed", func(t *testing.T) {
		hc, _, stateDir, jailBase := newTestHomeHostController(t, "node-b")
		sup, _, _ := createSupersededAndHold(t, stateDir, jailBase, "vm1", "data.img.superseded-15", 8192, 80*time.Hour, false, false)
		rep := hc.ReapSupersededVM(SupersededReapVMInput{
			VMID:           "vm1",
			ComputerID:     "c1",
			PlacementSite:  "node-a",
			PlacementEpoch: 15,
			PlacementState: placement.StatePlaced,
			TargetVerified: true,
		})
		if rep.ReapedCount != 0 || rep.SkipReason != "data_img_placeholder_missing" {
			t.Fatalf("expected data_img_placeholder_missing skip, got %+v", rep)
		}
		if _, err := os.Stat(sup); err != nil {
			t.Fatalf("superseded file deleted despite missing placeholder: %v", err)
		}
	})
}
