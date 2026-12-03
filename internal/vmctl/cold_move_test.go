package vmctl

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/server"
)

// Station M5, the cold move. The failure list, written before the code (the
// tests below are that list; a failing one names what is not true):
//
//  1. each step is idempotent: a finished move is "already placed"; a copy run
//     twice writes nothing the second time; the site's quiesce, supersede,
//     finish and start repeat as no-ops;
//  2. a crash of home's vmctl after every step, then a resume by calling Move
//     again, ends with the computer on exactly one site and the row saying so;
//  3. the same crash points from the move's row (mark_moving on) are resolved
//     at boot by RecoverOnBoot: forward if the target runs it, else rolled back
//     at a higher epoch; one owner;
//  4. a checksum mismatch on the target rolls the move back: the source runs
//     again at a higher epoch, the target holds no live image;
//  5. a target whose start fails rolls back the same way;
//  6. from the instant the row says moving the source is fenced: its epoch is
//     stale, no start there is admitted;
//  7. a second move while one is in flight, from this process or recorded in
//     the row for another target, is refused;
//  8. a site's vmctl refuses an unsigned, mis-signed, wrongly addressed,
//     replayed, expired, stale-epoch or mismatched instruction, and with no
//     instruction it starts nothing;
//  9. a rollback that cannot be written leaves the row moving, the receipt
//     stuck, and says so;
// 10. a preflight refusal or a busy computer changes nothing;
// 11. there and back: both receipts carry their five parts (heads, checksums,
//     epochs, timings, ids) and the image checksums are equal on both sides.

// ---- fakes ------------------------------------------------------------------

// fakeSiteGuestAddress is the address the fake site gives its guest.
const fakeSiteGuestAddress = "10.200.7.2"

type fakeSiteHost struct {
	mu       sync.Mutex
	vms      map[string]*VMInstanceInfo
	orphans  map[string]bool // processes the manager does not track (a restart's survivors)
	epochs   map[string]int64
	boots    []VMManagerConfig
	failBoot error
	liveErr  error
	reapErr  error
	reattach []string
	// reattachErr makes ReattachVM fail; reaped records every ReapVM call;
	// afterReserve runs inside ReserveBootEpoch; afterBoot after a boot.
	reattachErr  error
	reaped       []string
	afterReserve func()
	afterBoot    func()
}

func newFakeSiteHost() *fakeSiteHost {
	return &fakeSiteHost{vms: map[string]*VMInstanceInfo{}, orphans: map[string]bool{}, epochs: map[string]int64{}}
}
func (h *fakeSiteHost) ReserveBootEpoch(vmID string, min int64) (int64, error) {
	if h.afterReserve != nil {
		h.afterReserve()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	next := h.epochs[vmID] + 1
	if next < min {
		next = min
	}
	h.epochs[vmID] = next
	return next, nil
}
func (h *fakeSiteHost) BootVM(cfg VMManagerConfig) (*VMInstanceInfo, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.failBoot != nil {
		return nil, h.failBoot
	}
	h.boots = append(h.boots, cfg)
	h.vms[cfg.VMID] = &VMInstanceInfo{State: "running", Healthy: true, Epoch: cfg.Epoch, HostURL: "http://" + fakeSiteGuestAddress + ":8085"}
	if h.afterBoot != nil {
		h.afterBoot()
	}
	return h.vms[cfg.VMID], nil
}
func (h *fakeSiteHost) StopVM(vmID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.vms, vmID)
	return nil
}
func (h *fakeSiteHost) LiveVMs() (map[string][]int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.liveErr != nil {
		return nil, h.liveErr
	}
	out := map[string][]int{}
	for id := range h.vms {
		out[id] = []int{100}
	}
	for id := range h.orphans {
		out[id] = []int{200}
	}
	return out, nil
}
func (h *fakeSiteHost) ReapVM(vmID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reaped = append(h.reaped, vmID)
	if h.reapErr != nil {
		return h.reapErr
	}
	delete(h.orphans, vmID)
	return nil
}
func (h *fakeSiteHost) ReattachVM(vmID, hostURL string, epoch int64) (*VMInstanceInfo, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.reattachErr != nil {
		return nil, h.reattachErr
	}
	if !h.orphans[vmID] {
		return nil, errors.New("no such process")
	}
	delete(h.orphans, vmID)
	h.vms[vmID] = &VMInstanceInfo{State: "running", Healthy: true, Epoch: epoch, HostURL: hostURL}
	h.reattach = append(h.reattach, vmID)
	return h.vms[vmID], nil
}
func (h *fakeSiteHost) GetVM(vmID string) *VMInstanceInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.vms[vmID]
}
func (h *fakeSiteHost) CheckHealth(vmID string) (bool, error) { return h.GetVM(vmID) != nil, nil }
func (h *fakeSiteHost) bootCount() int                        { h.mu.Lock(); defer h.mu.Unlock(); return len(h.boots) }

// fakeHomeHost is home's own host as an endpoint: images in a real imageStore,
// and a start that asks the placement the way the registry's gate does.
type fakeHomeHost struct {
	site   string
	store  *placement.Store
	db     *sql.DB
	images *imageStore
	vmID   string

	mu         sync.Mutex
	running    bool
	boot       int64
	startedAt  int64
	startRows  []placement.Placement
	startErr   error
	busy       bool
	noRoom     bool
	starts     int
	corruptOut bool // flip a byte of what is written to this host
	// startRecordErr: the start happened and then failed to be recorded.
	startRecordErr error
}

func (h *fakeHomeHost) SiteID() string            { return h.site }
func (h *fakeHomeHost) MintsOwnCredentials() bool { return true }
func (h *fakeHomeHost) Preflight(ctx context.Context, c MoveComputer, e int64, need PreflightNeed) (PreflightResult, error) {
	if h.noRoom {
		return PreflightResult{Reasons: []string{"no room"}}, nil
	}
	return PreflightResult{OK: true}, nil
}
func (h *fakeHomeHost) Status(ctx context.Context, c MoveComputer, e int64) (EndpointStatus, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	img, _ := h.images.Info(h.vmID)
	return EndpointStatus{Site: h.site, Running: h.running, Healthy: h.running, BootEpoch: h.boot, StartedAtMove: h.startedAt, Image: img}, nil
}
func (h *fakeHomeHost) Quiesce(ctx context.Context, c MoveComputer, e int64, allowBusy bool) (ImageInfo, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.running && h.busy && !allowBusy {
		return ImageInfo{}, ErrComputerBusy
	}
	h.running = false
	return h.images.Info(h.vmID)
}
func (h *fakeHomeHost) atRest() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.running {
		return ErrImageBusy
	}
	return nil
}
func (h *fakeHomeHost) Checksum(ctx context.Context, c MoveComputer, e int64) (string, error) {
	if err := h.atRest(); err != nil {
		return "", err
	}
	return h.images.Checksum(h.vmID)
}
func (h *fakeHomeHost) ReadChunk(ctx context.Context, c MoveComputer, e, off int64, n int) ([]byte, bool, int, error) {
	if err := h.atRest(); err != nil {
		return nil, false, 0, err
	}
	return h.images.ReadChunk(h.vmID, off, n)
}
func (h *fakeHomeHost) ImageReceived(ctx context.Context, c MoveComputer, e, size int64) (int64, error) {
	return h.images.Received(h.vmID, e, size)
}
func (h *fakeHomeHost) WriteChunk(ctx context.Context, c MoveComputer, e, size, off int64, data []byte, hole bool, n int64) error {
	if h.corruptOut && !hole && len(data) > 0 {
		data = append([]byte(nil), data...)
		data[0] ^= 0xff
	}
	return h.images.WriteChunk(h.vmID, e, size, off, data, hole, n)
}
func (h *fakeHomeHost) FinishImage(ctx context.Context, c MoveComputer, e, size int64, sha string) error {
	return h.images.Finish(h.vmID, e, size, sha)
}
func (h *fakeHomeHost) Start(ctx context.Context, spec StartSpec) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	row, err := h.store.Get(ctx, spec.Computer.ComputerID)
	if err != nil {
		return err
	}
	// The registry's gate, the same predicate.
	if err := placement.CheckStart(row, h.site); err != nil {
		return err
	}
	if h.startErr != nil {
		return h.startErr
	}
	h.running, h.startedAt, h.boot = true, spec.PlacementEpoch, spec.BootEpoch
	h.startRows = append(h.startRows, row)
	h.starts++
	return h.startRecordErr
}
func (h *fakeHomeHost) Stop(ctx context.Context, c MoveComputer, e int64) error {
	h.mu.Lock()
	h.running = false
	h.mu.Unlock()
	return nil
}
func (h *fakeHomeHost) Supersede(ctx context.Context, c MoveComputer, e int64) error {
	return h.images.Supersede(h.vmID, e)
}

type fakeMarker struct{ outcome guestMarkOutcome }

func (m fakeMarker) mark(ctx context.Context, own VMOwnership, target string, allowBusy bool) (guestMarkOutcome, string) {
	if m.outcome != 0 {
		return m.outcome, "refused"
	}
	return guestMarkWritten, ""
}
func (fakeMarker) clear(ctx context.Context, own VMOwnership) {}

type recordingMinter struct {
	mu   sync.Mutex
	adms []placement.Admission
	fail error
}

func (m *recordingMinter) Mint(ctx context.Context, c MoveComputer, boot int64, adm placement.Admission) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return "", "", m.fail
	}
	m.adms = append(m.adms, adm)
	return fmt.Sprintf("gw-%d", adm.Epoch), fmt.Sprintf("env-%d", adm.Epoch), nil
}

type fakeTape struct {
	mu   sync.Mutex
	head string
	// next, when set, answers each read (a head that moves under the settle).
	next func(call int) string
	n    int
}

func (t *fakeTape) Head(ctx context.Context, c MoveComputer) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.n++
	if t.next != nil {
		return t.next(t.n), nil
	}
	return t.head, nil
}

type moveWorld struct {
	db     *sql.DB
	t      *testing.T
	store  *placement.Store
	home   *fakeHomeHost
	siteH  *fakeSiteHost
	site   *SiteController
	srv    *httptest.Server
	client *SiteClient
	signer *InstructionSigner
	pub    ed25519.PublicKey
	fence  *FenceClient
	fh     *fakeHome
	minter *recordingMinter
	tape   *fakeTape
	mover  *Mover
	dir    string
	comp   MoveComputer
	sleeps []time.Duration
	// wrapped overrides the endpoint a site id resolves to (a test's fault).
	wrapped map[string]MoveEndpoint
}

const (
	testComputer = "computer-m5"
	testVM       = "vm-m5"
)

func writeTestImage(t *testing.T, path string) {
	t.Helper()
	// 9 MiB + 123: data, a hole of zeros, data, a partial tail.
	buf := make([]byte, 9<<20+123)
	for i := 0; i < MoveChunkSize; i++ {
		buf[i] = byte(i*7 + 3)
	}
	for i := 2 * MoveChunkSize; i < len(buf); i++ {
		buf[i] = byte(i*13 + 1)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatal(err)
	}
}

func newMoveWorld(t *testing.T) *moveWorld {
	t.Helper()
	ctx := context.Background()
	w := &moveWorld{t: t, dir: t.TempDir(), wrapped: map[string]MoveEndpoint{}}
	db := dbxtest.Postgres(t)
	w.db = db
	w.store = placement.NewStore(db)
	if err := w.store.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','platform-server','site','active',1,now()) ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.store.Ensure(ctx, testComputer, placement.HomeSiteID); err != nil {
		t.Fatal(err)
	}
	homeDir := filepath.Join(w.dir, "home")
	writeTestImage(t, filepath.Join(homeDir, testVM, "data.img"))
	w.home = &fakeHomeHost{site: placement.HomeSiteID, store: w.store, images: newImageStore(homeDir), vmID: testVM, running: true, boot: 4}

	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	w.pub, w.signer = pub, NewInstructionSigner(priv)
	w.siteH = newFakeSiteHost()
	site, err := NewSiteController(SiteConfig{SiteID: "node-a", StateDir: filepath.Join(w.dir, "site"), Verifier: NewInstructionVerifier(pub, "node-a"), Host: w.siteH,
		FreeDisk: func(string) (uint64, error) { return 1 << 40, nil }, FreeMemMiB: func() (int, error) { return 1 << 20, nil },
		Marker: fakeMarker{}, HasRelease: func(string) bool { return true }, StateFile: filepath.Join(w.dir, "site-state.json")})
	if err != nil {
		t.Fatal(err)
	}
	w.site = site
	srv := server.NewServer("site-test", "0")
	site.RegisterSiteRoutes(srv)
	w.srv = httptest.NewServer(srv)
	t.Cleanup(w.srv.Close)
	w.client = &SiteClient{Site: "node-a", BaseURL: w.srv.URL, Signer: w.signer}

	w.fence, w.fh = newFenceClient(t)
	w.minter = &recordingMinter{}
	w.tape = &fakeTape{head: "head-0"}
	w.comp = MoveComputer{ComputerID: testComputer, VMID: testVM, OwnerID: "owner-1", DesktopID: "primary", MachineCPUCount: 1, MachineMemSizeMib: 512}
	w.mover = w.newMover()
	return w
}

func (w *moveWorld) newMover() *Mover {
	return &Mover{
		Store: w.store, Fence: w.fence, Tape: w.tape, Minter: w.minter,
		Receipts: FileReceipts{Dir: filepath.Join(w.dir, "receipts")},
		Endpoints: func(id string) (MoveEndpoint, error) {
			if e, ok := w.wrapped[id]; ok {
				return e, nil
			}
			switch id {
			case placement.HomeSiteID:
				return w.home, nil
			case "node-a":
				return w.client, nil
			}
			return nil, fmt.Errorf("no such site %s", id)
		},
		Computer:       func(ctx context.Context, id string) (MoveComputer, error) { return w.comp, nil },
		RouteLag:       time.Second,
		SettleInterval: time.Millisecond,
		HealthDeadline: 5 * time.Second,
		Sleep:          func(ctx context.Context, d time.Duration) error { w.sleeps = append(w.sleeps, d); return nil },
		Logf:           func(string, ...any) {},
	}
}

func (w *moveWorld) row() placement.Placement {
	p, err := w.store.Get(context.Background(), testComputer)
	if err != nil {
		w.t.Fatal(err)
	}
	return p
}

func (w *moveWorld) siteRunning() bool { return w.siteH.GetVM(testVM) != nil }
func (w *moveWorld) homeRunning() bool {
	w.home.mu.Lock()
	defer w.home.mu.Unlock()
	return w.home.running
}

// oneOwner is the invariant: the computer runs on at most one site, and a
// site that runs it is the one the row names (placed).
func (w *moveWorld) oneOwner(msg string) {
	w.t.Helper()
	h, s := w.homeRunning(), w.siteRunning()
	if h && s {
		w.t.Fatalf("%s: the computer runs on BOTH sites", msg)
	}
	p := w.row()
	if p.State == placement.StatePlaced {
		if h && p.SiteID != placement.HomeSiteID || s && p.SiteID != "node-a" {
			w.t.Fatalf("%s: runs on a site the row (%+v) does not name", msg, p)
		}
	}
	if p.State == placement.StateMoving && h {
		w.t.Fatalf("%s: the source runs while the row says moving", msg)
	}
}

func (w *moveWorld) move() (MoveReceipt, error) {
	return w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-a"})
}

// ---- the move, there and back -----------------------------------------------

func TestColdMoveThereAndBackWithReceipts(t *testing.T) {
	w := newMoveWorld(t)
	w.tape.head = "head-1"
	rc, err := w.move()
	if err != nil {
		t.Fatal(err)
	}
	p := w.row()
	if p.State != placement.StatePlaced || p.SiteID != "node-a" || p.Epoch != 2 || p.TargetSiteID != "" {
		t.Fatalf("row after the move = %+v, want placed on node-a at epoch 2 (the moving epoch, not bumped again)", p)
	}
	if w.homeRunning() || !w.siteRunning() {
		t.Fatal("after the move the computer is not on the target alone")
	}
	// One cold boot on the site, under the moving epoch's admission and the
	// credentials home minted for exactly it.
	if w.siteH.bootCount() != 1 {
		t.Fatalf("boots = %d", w.siteH.bootCount())
	}
	boot := w.siteH.boots[0]
	if boot.GatewayToken != "gw-2" || boot.ComputerCredentialEnvelope != "env-2" || boot.BootKind != "cold" || boot.Epoch != 5 {
		t.Fatalf("site boot config = %+v", boot)
	}
	if len(w.minter.adms) != 1 || w.minter.adms[0] != (placement.Admission{Present: true, Epoch: 2, Site: "node-a"}) {
		t.Fatalf("admissions = %+v", w.minter.adms)
	}
	// The source's image is kept, read-only, marked.
	img, _ := w.home.images.Info(testVM)
	st, _ := os.Stat(filepath.Join(w.dir, "home", testVM, "data.img"))
	if !img.Present || !img.Superseded || img.SupersededAtEpoch != 2 || st.Mode().Perm()&0o222 != 0 {
		t.Fatalf("source image after the move = %+v mode %v", img, st.Mode())
	}
	// The receipt's parts.
	if rc.Outcome != "moved" || rc.Source != "node-b" || rc.Target != "node-a" || rc.MoveID == "" ||
		rc.EpochBefore != 1 || rc.EpochMoving != 2 || rc.EpochFinal != 2 ||
		rc.HeadBefore != "head-1" || rc.HeadAfter != "head-1" ||
		rc.ImageSHA256Source == "" || rc.ImageSHA256Source != rc.ImageSHA256Target || rc.ImageBytes != 9<<20+123 ||
		rc.TargetBootEpoch != 5 || rc.StartedAt.IsZero() || rc.FinishedAt.IsZero() {
		t.Fatalf("receipt = %+v", rc)
	}
	names := map[string]bool{}
	for _, s := range rc.Steps {
		names[s.Step] = true
	}
	for _, s := range MoveSteps {
		if !names[s] {
			t.Fatalf("receipt has no timing for step %s: %+v", s, rc.Steps)
		}
	}
	// The route lag was waited, from the write of the row.
	if len(w.sleeps) == 0 || w.sleeps[0] > time.Second {
		t.Fatalf("route lag sleeps = %v", w.sleeps)
	}
	// The gateway was told the epoch (moving) and the completion.
	if len(w.fh.pushes) < 1 || w.fh.pushes[0]["epoch"] != float64(2) {
		t.Fatalf("gateway pushes = %v", w.fh.pushes)
	}

	// A finished move is nothing to do.
	if _, err := w.move(); !errors.Is(err, ErrAlreadyPlaced) {
		t.Fatalf("a second move to the same site = %v, want ErrAlreadyPlaced", err)
	}

	// And back: the target is home's own host, which the gate admits as the
	// target of a move.
	w.tape.head = "head-2"
	back, err := w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: placement.HomeSiteID})
	if err != nil {
		t.Fatal(err)
	}
	p = w.row()
	if p.SiteID != placement.HomeSiteID || p.State != placement.StatePlaced || p.Epoch != 3 {
		t.Fatalf("row after the move back = %+v", p)
	}
	if !w.homeRunning() || w.siteRunning() {
		t.Fatal("after the move back the computer is not on home alone")
	}
	w.home.mu.Lock()
	if w.home.starts != 1 || w.home.startRows[0].State != placement.StateMoving || w.home.startRows[0].TargetSiteID != placement.HomeSiteID || w.home.startRows[0].Epoch != 3 {
		t.Fatalf("home started under %+v", w.home.startRows)
	}
	w.home.mu.Unlock()
	if back.EpochBefore != 2 || back.EpochMoving != 3 || back.EpochFinal != 3 || back.ImageSHA256Source != back.ImageSHA256Target || back.HeadBefore != "head-2" {
		t.Fatalf("receipt back = %+v", back)
	}
	// The image on home is the one that came back; the site's is superseded,
	// and home's first copy is kept beside it.
	if got, _ := w.home.images.Checksum(testVM); got != rc.ImageSHA256Source {
		t.Fatalf("the image that came back (%s) is not the one that left (%s)", got, rc.ImageSHA256Source)
	}
	if _, err := os.Stat(filepath.Join(w.dir, "home", testVM, "data.img.superseded-2")); err != nil {
		t.Fatalf("home's superseded copy was not kept: %v", err)
	}
	// Both receipts are on disk, each under its own id.
	for _, id := range []string{rc.MoveID, back.MoveID} {
		if _, err := os.Stat(filepath.Join(w.dir, "receipts", testComputer+"."+id+".json")); err != nil {
			t.Fatalf("receipt %s not kept: %v", id, err)
		}
	}
	w.oneOwner("after there and back")
}

// ---- crash between every pair of steps, then resume -------------------------

func TestCrashAfterEveryStepThenResumeLeavesOneOwner(t *testing.T) {
	for _, crashAt := range MoveSteps {
		for _, how := range []string{"move again", "boot recovery"} {
			t.Run(crashAt+"/"+how, func(t *testing.T) {
				w := newMoveWorld(t)
				w.mover.hook = func(step string) error {
					if step == crashAt {
						return errCrashed
					}
					return nil
				}
				if _, err := w.move(); !errors.Is(err, errCrashed) {
					t.Fatalf("crash at %s: %v", crashAt, err)
				}
				// home's vmctl restarts: a new mover, no memory of the old one.
				w.mover = w.newMover()
				before := w.row()
				switch how {
				case "move again":
					if before.State == placement.StatePlaced && before.SiteID == "node-a" {
						if _, err := w.move(); !errors.Is(err, ErrAlreadyPlaced) {
							t.Fatalf("resume of a move that completed: %v", err)
						}
					} else if _, err := w.move(); err != nil {
						t.Fatalf("resume after a crash at %s: %v", crashAt, err)
					}
					if p := w.row(); p.State != placement.StatePlaced || p.SiteID != "node-a" {
						t.Fatalf("resumed move ended at %+v", p)
					}
					if !w.siteRunning() || w.homeRunning() {
						t.Fatal("resumed move did not leave the computer on the target alone")
					}
				case "boot recovery":
					if err := w.mover.RecoverOnBoot(context.Background()); err != nil {
						t.Fatal(err)
					}
					p := w.row()
					if p.State == placement.StateMoving {
						t.Fatalf("boot recovery left the row moving: %+v", p)
					}
					if before.State == placement.StateMoving {
						// Decided from the row and the world: forward if the
						// target runs it, else back at a higher epoch.
						if w.siteRunning() {
							if p.SiteID != "node-a" || p.Epoch != before.Epoch {
								t.Fatalf("forward ended at %+v", p)
							}
						} else if p.SiteID != placement.HomeSiteID || p.Epoch <= before.Epoch || !w.homeRunning() {
							t.Fatalf("rollback ended at %+v (home running %v)", p, w.homeRunning())
						}
					}
				}
				w.oneOwner("after resume")
			})
		}
	}
}

// ---- failures roll back -----------------------------------------------------

func TestChecksumMismatchOnTheTargetRollsBackToTheSourceAtAHigherEpoch(t *testing.T) {
	w := newMoveWorld(t)
	// Home is the target of a move back here, so the corrupting write is home's;
	// move there first, then back with corruption.
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	w.home.corruptOut = true
	_, err := w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: placement.HomeSiteID})
	var f *MoveFailure
	if !errors.As(err, &f) || !f.RolledBack || f.Step != StepCopy || !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("err = %v, want a rolled-back copy failure with a checksum mismatch", err)
	}
	p := w.row()
	if p.SiteID != "node-a" || p.State != placement.StatePlaced || p.Epoch != 4 {
		t.Fatalf("row = %+v, want placed back on node-a at epoch 4 (moving was 3)", p)
	}
	if !w.siteRunning() || w.homeRunning() {
		t.Fatal("after the rollback the computer is not running on its source alone")
	}
	if img, _ := w.home.images.Info(testVM); img.Epoch == 3 {
		t.Fatalf("a mismatched image became live on the target: %+v", img)
	}
	if w.siteH.bootCount() != 2 {
		t.Fatalf("site boots = %d, want the first and the restart", w.siteH.bootCount())
	}
	last := w.siteH.boots[1]
	if last.GatewayToken != "gw-4" || last.ComputerCredentialEnvelope != "env-4" {
		t.Fatalf("the source restart carries %+v, want credentials of epoch 4", last)
	}
	rc, ok, _ := w.mover.Receipts.Load(testComputer)
	if !ok || rc.Outcome != "rolled_back" || rc.EpochMoving != 3 || rc.EpochFinal != 4 || rc.Error == "" {
		t.Fatalf("receipt = %+v", rc)
	}
}

func TestTargetStartFailureRollsBackAndRestartsTheSource(t *testing.T) {
	w := newMoveWorld(t)
	w.siteH.failBoot = errors.New("no kernel")
	_, err := w.move()
	var f *MoveFailure
	if !errors.As(err, &f) || !f.RolledBack || f.Step != StepStart {
		t.Fatalf("err = %v", err)
	}
	p := w.row()
	if p.SiteID != placement.HomeSiteID || p.State != placement.StatePlaced || p.Epoch != 3 {
		t.Fatalf("row = %+v, want placed on node-b at epoch 3", p)
	}
	w.home.mu.Lock()
	defer w.home.mu.Unlock()
	if !w.home.running || w.home.startedAt != 3 || w.home.boot != 5 {
		t.Fatalf("source restart: running %v at %d boot %d", w.home.running, w.home.startedAt, w.home.boot)
	}
	if w.siteRunning() {
		t.Fatal("the target runs after a failed start")
	}
}

func TestARollbackThatCannotBeWrittenLeavesAVisibleStuckState(t *testing.T) {
	w := newMoveWorld(t)
	w.siteH.failBoot = errors.New("no kernel")
	// The gateway stops reporting its fence after the move began: the rollback's
	// bump refuses, and the move says so.
	w.mover.hook = func(step string) error {
		if step == StepRouteLag {
			w.fh.gatewayFlag = false
		}
		return nil
	}
	_, err := w.move()
	var f *MoveFailure
	if !errors.As(err, &f) || !f.Stuck || f.RolledBack {
		t.Fatalf("err = %v, want stuck", err)
	}
	if p := w.row(); p.State != placement.StateMoving || p.Epoch != 2 {
		t.Fatalf("row = %+v, want still moving at epoch 2", p)
	}
	rc, _, _ := w.mover.Receipts.Load(testComputer)
	if rc.Outcome != "stuck" {
		t.Fatalf("receipt outcome = %q", rc.Outcome)
	}
	// The computer is not running anywhere; nothing is claimed that is not so.
	if w.homeRunning() || w.siteRunning() {
		t.Fatal("a stuck move leaves a running copy")
	}
	// The fence returns; boot recovery finishes the rollback.
	w.fh.gatewayFlag = true
	if err := w.newMover().RecoverOnBoot(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p := w.row(); p.State != placement.StatePlaced || p.SiteID != placement.HomeSiteID || p.Epoch != 3 {
		t.Fatalf("after recovery row = %+v", p)
	}
}

func TestPreflightRefusalAndABusyComputerChangeNothing(t *testing.T) {
	for name, set := range map[string]func(w *moveWorld){
		"busy":            func(w *moveWorld) { w.home.busy = true },
		"fence not ready": func(w *moveWorld) { w.fh.gatewayFlag = false },
		"target full": func(w *moveWorld) {
			w.site.cfg.FreeDisk = func(string) (uint64, error) { return 1 << 10, nil }
		},
		"site not active": func(w *moveWorld) {
			if _, err := w.store.SetSiteState(context.Background(), "node-a", 1, placement.SiteDraining); err != nil {
				w.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newMoveWorld(t)
			set(w)
			_, err := w.move()
			if err == nil {
				t.Fatal("the move went ahead")
			}
			if p := w.row(); p.Epoch != 1 || p.State != placement.StatePlaced || p.SiteID != placement.HomeSiteID {
				t.Fatalf("a refused move changed the row: %+v", p)
			}
			if !w.homeRunning() {
				t.Fatalf("a refused move (%v) stopped the source", err)
			}
		})
	}
}

// ---- fencing, in-flight, idempotence -----------------------------------------

func TestTheSourceIsFencedFromTheMomentTheRowSaysMoving(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.hook = func(step string) error {
		if step != StepMarkMoving {
			return nil
		}
		p := w.row()
		if p.State != placement.StateMoving || p.Epoch != 2 || p.TargetSiteID != "node-a" {
			t.Errorf("row at mark_moving = %+v", p)
		}
		// The old copy's credentials (epoch 1) are behind: tape head, key
		// release and model calls refuse them.
		if err := placement.CheckEpoch(p, 1); !errors.Is(err, placement.ErrStalePlacementEpoch) {
			t.Errorf("the source's epoch-1 writer is not refused: %v", err)
		}
		// And no new start is admitted on the source, at any epoch.
		var notAllowed *placement.StartNotAllowedError
		if err := placement.CheckStart(p, placement.HomeSiteID); !errors.As(err, &notAllowed) {
			t.Errorf("a start on the source is admitted while moving: %v", err)
		}
		if err := placement.CheckAdmission(p, true, placement.Admission{Present: true, Epoch: 2, Site: placement.HomeSiteID}); err == nil {
			t.Error("home would mint for the source while moving")
		}
		if err := placement.CheckAdmission(p, true, placement.Admission{Present: true, Epoch: 2, Site: "node-a"}); err != nil {
			t.Errorf("home would not mint for the target: %v", err)
		}
		if err := w.home.Start(context.Background(), StartSpec{Computer: w.comp, PlacementEpoch: 2, Site: placement.HomeSiteID}); err == nil {
			t.Error("the source's registry gate admitted a start while the row says moving")
		}
		// The gateway was pushed the new epoch before the move went on.
		if len(w.fh.pushes) == 0 || w.fh.pushes[0]["epoch"] != float64(2) || w.fh.pushes[0]["state"] != "moving" {
			t.Errorf("pushes = %v", w.fh.pushes)
		}
		return nil
	}
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
}

func TestASecondMoveWhileOneIsInFlightIsRefused(t *testing.T) {
	w := newMoveWorld(t)
	entered, release := make(chan struct{}), make(chan struct{})
	w.mover.hook = func(step string) error {
		if step == StepMarkMoving { // the row says moving; hold the move here
			close(entered)
			<-release
		}
		return nil
	}
	done := make(chan error, 1)
	go func() { _, err := w.move(); done <- err }()
	<-entered
	if _, err := w.move(); !errors.Is(err, ErrMoveInFlight) {
		t.Fatalf("a second move in this process = %v, want ErrMoveInFlight", err)
	}
	// Another vmctl process reading the row: moving to another target.
	other := w.newMover()
	if _, err := other.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-c"}); !errors.Is(err, ErrMoveInFlight) {
		t.Fatalf("a move to another site while the row says moving = %v, want ErrMoveInFlight", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	w.oneOwner("after the first move")
}

func TestCopyRunTwiceWritesNothingTheSecondTime(t *testing.T) {
	w := newMoveWorld(t)
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	// The site's own repeats are no-ops: quiesce, supersede, finish.
	ctx := context.Background()
	if err := w.client.Supersede(ctx, w.comp, 2); err == nil {
		t.Fatal("superseding the image of a running computer was accepted")
	}
	// A busy guest is not stopped; a quiesce repeated is a no-op.
	w.site.cfg.Marker = fakeMarker{outcome: guestMarkBusy}
	if _, err := w.client.Quiesce(ctx, w.comp, 2, false); !errors.Is(err, ErrComputerBusy) || !w.siteRunning() {
		t.Fatalf("quiesce of a busy computer = %v (running %v)", err, w.siteRunning())
	}
	w.site.cfg.Marker = fakeMarker{}
	for i := 0; i < 2; i++ {
		if _, err := w.client.Quiesce(ctx, w.comp, 2, false); err != nil {
			t.Fatal(err)
		}
	}
	if w.siteRunning() {
		t.Fatal("quiesce left the computer running")
	}
	for i := 0; i < 2; i++ {
		if err := w.client.Supersede(ctx, w.comp, 2); err != nil {
			t.Fatal(err)
		}
	}
	// The image was verified at epoch 2: finishing again is a success.
	info, _ := w.site.images.Info(testVM)
	if err := w.client.FinishImage(ctx, w.comp, 2, info.Size, info.SHA256); err != nil {
		t.Fatalf("a repeated finish: %v", err)
	}
	// Start twice boots once.
	if err := w.client.Start(ctx, StartSpec{Computer: w.comp, PlacementEpoch: 2, Site: "node-a", BootEpoch: 9, GatewayToken: "g", ComputerCredentialEnvelope: "e"}); err == nil {
		t.Fatal("a start of a superseded image was accepted")
	}
}

func TestStartRepeatedForTheSameAdmissionBootsOnce(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	spec := StartSpec{Computer: w.comp, PlacementEpoch: 2, Site: "node-a", BootEpoch: 5, RealizationID: "r", GatewayToken: "g", ComputerCredentialEnvelope: "e"}
	if err := w.client.Start(ctx, spec); err != nil {
		t.Fatalf("a repeated start: %v", err)
	}
	if w.siteH.bootCount() != 1 {
		t.Fatalf("boots = %d, want 1", w.siteH.bootCount())
	}
}

// Station R1: the site reports the guest's address and home binds
// (site, address) to the computer at the epoch it was started under, so the
// relayed guest's address-only routes resolve; moving away unbinds it.
func TestTheMoveBindsTheGuestAddressOnTheTargetAndAMoveAwayUnbindsIt(t *testing.T) {
	ctx := context.Background()
	w := newMoveWorld(t)
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	g, err := w.store.ResolveRelayed(ctx, "node-a", fakeSiteGuestAddress)
	if err != nil || g.ComputerID != testComputer || g.UserID != "owner-1" || g.DesktopID != "primary" || g.VMID != testVM || g.Epoch != 2 {
		t.Fatalf("relayed guest after the move = %+v, %v", g, err)
	}
	// The same address on home's own side is not this guest: a relayed
	// lookup is by site, so another site's key never matches it.
	if _, err := w.store.ResolveRelayed(ctx, placement.HomeSiteID, fakeSiteGuestAddress); !errors.Is(err, placement.ErrNotFound) {
		t.Fatalf("the same address under home's site id: %v", err)
	}
	// Back to home: the computer is placed on home at a higher epoch; the
	// site's binding binds nothing.
	if _, err := w.mover.Move(ctx, MoveRequest{ComputerID: testComputer, TargetSite: placement.HomeSiteID}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.store.ResolveRelayed(ctx, "node-a", fakeSiteGuestAddress); !errors.Is(err, placement.ErrNotFound) {
		t.Fatalf("a binding after the computer moved away from the site: %v", err)
	}
}
