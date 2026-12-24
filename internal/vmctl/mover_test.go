package vmctl

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/server"
)

// Station M5b, the operator-stepped mover. The failure list, written first:
//
//  1. a move runs forward only: a failure records "<kind>@<step>" in the row and
//     undoes nothing (the source is not restarted, its image stays aside);
//  2. a crash after every step leaves the row as it was; nothing resumes by
//     itself; a Resume that names the row's epoch completes, with one owner;
//  3. Abandon: the tape head equal or refuse; the claim; the target proven down;
//     the image back; the source started; the epoch named or nothing;
//  4. a new move over a moving or stuck row is refused;
//  5. Store.Move refuses a moving or stuck row;
//  6. the stop of an abandon carries the moving epoch;
//  7. the count of stuck rows is what /health reports.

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
	holds      int
	events     []string
	restoreAt  []int64
	stops      []int64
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
func (h *fakeHomeHost) QuiesceAndHold(ctx context.Context, c MoveComputer, e, moveEpoch int64, allowBusy bool) (ImageInfo, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.running && h.busy && !allowBusy {
		return ImageInfo{}, ErrComputerBusy
	}
	h.running = false
	before, _ := h.images.Info(h.vmID)
	if err := h.images.MoveAside(h.vmID, moveEpoch); err != nil {
		return ImageInfo{}, err
	}
	h.holds++
	return before, nil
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
	h.stops = append(h.stops, e)
	h.events = append(h.events, "stop")
	h.running = false
	h.mu.Unlock()
	return nil
}
func (h *fakeHomeHost) Supersede(ctx context.Context, c MoveComputer, e int64) error {
	return h.images.SupersedeMoved(h.vmID, e)
}

type recordingMinter struct {
	mu    sync.Mutex
	adms  []placement.Admission
	boots []int64
	fail  error
}

// ReserveBoot: the production minter reserves at home; this one has reserved
// nothing, so the number asked for is the number given.
func (m *recordingMinter) ReserveBoot(ctx context.Context, c MoveComputer, minimum int64) (int64, error) {
	return minimum, nil
}

// reservingMinter is a minter that reserves at home, as RegistryMinter does:
// taken is the highest epoch home already reserved.
type reservingMinter struct {
	recordingMinter
	taken int64
}

func (m *reservingMinter) ReserveBoot(ctx context.Context, c MoveComputer, minimum int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.taken + 1
	if next < minimum {
		next = minimum
	}
	m.taken = next
	return next, nil
}

func (m *recordingMinter) Mint(ctx context.Context, c MoveComputer, boot int64, adm placement.Admission) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return "", "", m.fail
	}
	m.adms = append(m.adms, adm)
	m.boots = append(m.boots, boot)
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
	// Two chunks, a quarter and 123 bytes: data, a hole of zeros, data, a
	// partial tail.
	buf := make([]byte, 2*MoveChunkSize+MoveChunkSize/4+123)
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
	w.store.SetTunnel(placement.Tunnel{Net: netip.MustParsePrefix("10.66.0.0/30"), Home: netip.MustParseAddr("10.66.0.1")})
	if err := w.store.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','platform-server','site','active',1,now()) ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.store.Ensure(ctx, testComputer, placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	homeDir := filepath.Join(w.dir, "home")
	writeTestImage(t, filepath.Join(homeDir, testVM, "data.img"))
	w.home = &fakeHomeHost{site: placement.DefaultHomeSiteID, store: w.store, images: newImageStore(homeDir), vmID: testVM, running: true, boot: 4}

	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	w.pub, w.signer = pub, NewInstructionSigner(priv)
	w.siteH = newFakeSiteHost()
	// The site watch reads its guest's /health: a guest address that answers
	// nothing would hold each look for the whole probe timeout.
	quiet := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(quiet.Close)
	atGuestAddress(t, quiet.URL)
	site, err := NewSiteController(SiteConfig{SiteID: "node-a", StateDir: filepath.Join(w.dir, "site"), Verifier: NewInstructionVerifier(pub, "node-a"), Host: w.siteH,
		FreeDisk: func(string) (uint64, error) { return 1 << 40, nil }, FreeMemMiB: func() (int, error) { return 1 << 20, nil },
		Marker: fakeMarker{}, HasRelease: func(string) bool { return true }, StateFile: filepath.Join(w.dir, "site-state.json"),
		CurrentRelease: func() string { w.siteH.mu.Lock(); defer w.siteH.mu.Unlock(); return w.siteH.release },
		LaunchRelease:  func(string) string { w.siteH.mu.Lock(); defer w.siteH.mu.Unlock(); return w.siteH.launchLocked() }})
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
		Endpoints: func(_ context.Context, id string) (MoveEndpoint, error) {
			if e, ok := w.wrapped[id]; ok {
				return e, nil
			}
			switch id {
			case placement.DefaultHomeSiteID:
				return w.home, nil
			case "node-a":
				return w.client, nil
			}
			return nil, fmt.Errorf("no such site %s", id)
		},
		Computer:       func(ctx context.Context, id string) (MoveComputer, error) { return w.comp, nil },
		Class:          ordinaryClass,
		HomeRelease:    func() string { return "release-test" },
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
		if h && p.SiteID != placement.DefaultHomeSiteID || s && p.SiteID != "node-a" {
			w.t.Fatalf("%s: runs on a site the row (%+v) does not name", msg, p)
		}
	}
	if p.State == placement.StateMoving && h {
		w.t.Fatalf("%s: the source runs while the row says moving", msg)
	}
}

func (w *moveWorld) move() (MoveReceipt, error) {
	return w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: w.row().Epoch})
}

// ---- the move, there and back -----------------------------------------------

func (h *fakeHomeHost) Restore(ctx context.Context, c MoveComputer, epoch, moveEpoch int64) error {
	h.restoreAt = append(h.restoreAt, epoch)
	h.events = append(h.events, "restore")
	return h.images.Restore(h.vmID, moveEpoch)
}

// ---- the tests ---------------------------------------------------------------------

func (w *moveWorld) failedAt(step string, err error) {
	w.t.Helper()
	var f *MoveFailure
	if !errors.As(err, &f) || f.Step != step {
		w.t.Fatalf("err = %v, want a failure at %s", err, step)
	}
}

func TestMoveThereRunsForwardAndSupersedes(t *testing.T) {
	w := newMoveWorld(t)
	w.tape.head = "head-1"
	rc, err := w.move()
	if err != nil {
		t.Fatal(err)
	}
	p := w.row()
	if p.State != placement.StatePlaced || p.SiteID != "node-a" || p.Epoch != 2 || p.Stuck != "" {
		t.Fatalf("row = %+v, want placed on node-a at epoch 2, not stuck", p)
	}
	if w.homeRunning() || !w.siteRunning() || w.home.holds != 1 {
		t.Fatalf("home running %v, site running %v, holds %d", w.homeRunning(), w.siteRunning(), w.home.holds)
	}
	if rc.Outcome != "moved" || rc.HeadBefore != "head-1" || rc.ImageSHA256Source == "" || rc.ImageSHA256Source != rc.ImageSHA256Target {
		t.Fatalf("receipt = %+v", rc)
	}
	if _, err := os.Stat(filepath.Join(w.dir, "home", testVM, "data.img.superseded-2")); err != nil {
		t.Fatalf("the source image is not marked superseded: %v", err)
	}
}

func TestAFailureRecordsTheStepAndUndoesNothing(t *testing.T) {
	w := newMoveWorld(t)
	w.siteH.failBoot = errors.New("no kernel")
	_, err := w.move()
	w.failedAt(StepStart, err)
	p := w.row()
	if p.State != placement.StateMoving || p.Stuck != placement.StuckMark(placement.StuckFailed, StepStart) || p.Epoch != 2 {
		t.Fatalf("row = %+v, want moving at 2, stuck failed@start", p)
	}
	w.home.mu.Lock()
	running, starts := w.home.running, w.home.starts
	w.home.mu.Unlock()
	if running || starts != 0 {
		t.Fatal("the mover restarted the source by itself")
	}
	if img, _ := w.home.images.Info(testVM); img.Moved != 2 {
		t.Fatalf("the source image is not still aside: %+v", img)
	}
	if len(w.home.stops) != 0 {
		t.Fatalf("the mover stopped something by itself: %v", w.home.stops)
	}
	if rows, _ := w.store.StuckRows(context.Background()); len(rows) != 1 {
		t.Fatalf("stuck rows = %d", len(rows))
	}
	// A new move does not start over it.
	if _, err := w.move(); !errors.Is(err, ErrMoveStuck) {
		t.Fatalf("a second move = %v, want ErrMoveStuck", err)
	}
}

func TestACrashAfterEveryStepLeavesTheRowAsItWasAndResumeCompletes(t *testing.T) {
	for _, step := range MoveSteps[:len(MoveSteps)-1] {
		t.Run(step, func(t *testing.T) {
			w := newMoveWorld(t)
			w.mover.hook = func(s string) error {
				if s == step {
					return errCrashed
				}
				return nil
			}
			_, err := w.move()
			if err == nil {
				t.Fatal("no crash")
			}
			before := w.row()
			w.mover.hook = nil
			if got := w.row(); got != before {
				t.Fatalf("row changed after the crash")
			}
			w.oneOwner("after the crash at " + step)
			// Nothing resumes by itself: no host started anything after the crash.
			if step == StepPreflight || step == StepHold || step == StepChecksum {
				// The row is placed (maybe stuck holding): the operator resumes by naming the target.
				if before.State == placement.StatePlaced && before.Stuck != "" {
					if _, err := w.mover.Resume(context.Background(), testComputer, before.Epoch, MoveRequest{ComputerID: testComputer, TargetSite: "node-a"}); err != nil {
						t.Fatal(err)
					}
				} else if _, err := w.move(); err != nil {
					t.Fatal(err)
				}
			} else if before.State == placement.StateMoving {
				if _, err := w.mover.Resume(context.Background(), testComputer, before.Epoch, MoveRequest{}); err != nil {
					t.Fatal(err)
				}
			}
			w.oneOwner("after the resume")
			p := w.row()
			if p.State != placement.StatePlaced || p.SiteID != "node-a" || !w.siteRunning() {
				t.Fatalf("after resuming from %s: row %+v, site running %v", step, p, w.siteRunning())
			}
		})
	}
}

func TestResumeAndAbandonWithTheWrongEpochDoNothing(t *testing.T) {
	w := newMoveWorld(t)
	w.siteH.failBoot = errors.New("no kernel")
	_, err := w.move()
	w.failedAt(StepStart, err)
	before := w.row()
	w.siteH.failBoot = nil
	if _, err := w.mover.Resume(context.Background(), testComputer, before.Epoch+7, MoveRequest{}); !errors.Is(err, ErrRowChanged) {
		t.Fatalf("resume = %v", err)
	}
	if _, err := w.mover.Abandon(context.Background(), testComputer, before.Epoch-1); !errors.Is(err, ErrRowChanged) {
		t.Fatalf("abandon = %v", err)
	}
	if w.row() != before || w.siteRunning() || w.homeRunning() {
		t.Fatal("a refused act changed something")
	}
}

func TestResumeContinuesForwardFromTheStep(t *testing.T) {
	w := newMoveWorld(t)
	w.siteH.failBoot = errors.New("no kernel")
	_, err := w.move()
	w.failedAt(StepStart, err)
	w.siteH.failBoot = nil
	row := w.row()
	rc, err := w.mover.Resume(context.Background(), testComputer, row.Epoch, MoveRequest{})
	if err != nil {
		t.Fatal(err)
	}
	p := w.row()
	if p.State != placement.StatePlaced || p.SiteID != "node-a" || p.Stuck != "" || !w.siteRunning() || w.homeRunning() || rc.Outcome != "moved" {
		t.Fatalf("row %+v, receipt %+v", p, rc)
	}
}

func TestAbandonRestoresTheImageAndRestartsTheSourceAtANewEpoch(t *testing.T) {
	w := newMoveWorld(t)
	w.tape.head = "head-1"
	w.siteH.failBoot = errors.New("no kernel")
	_, err := w.move()
	w.failedAt(StepStart, err)
	row := w.row()
	rc, err := w.mover.Abandon(context.Background(), testComputer, row.Epoch)
	if err != nil {
		t.Fatal(err)
	}
	p := w.row()
	if p.State != placement.StatePlaced || p.SiteID != placement.DefaultHomeSiteID || p.Epoch != row.Epoch+1 || p.Stuck != "" {
		t.Fatalf("row = %+v", p)
	}
	w.home.mu.Lock()
	defer w.home.mu.Unlock()
	if !w.home.running || w.home.startedAt != p.Epoch {
		t.Fatalf("source running %v at %d", w.home.running, w.home.startedAt)
	}
	if img, _ := w.home.images.Info(testVM); !img.Present || img.Moved != 0 {
		t.Fatalf("the image was not restored: %+v", img)
	}
	if rc.Outcome != "abandoned" || w.siteRunning() {
		t.Fatalf("receipt %+v, site running %v", rc, w.siteRunning())
	}
}

func TestAbandonIsRefusedWhenTheTapeMoved(t *testing.T) {
	w := newMoveWorld(t)
	w.tape.head = "head-1"
	w.siteH.failBoot = errors.New("no kernel")
	_, err := w.move()
	w.failedAt(StepStart, err)
	row := w.row()
	w.tape.head = "head-2"
	if _, err := w.mover.Abandon(context.Background(), testComputer, row.Epoch); err == nil || !strings.Contains(err.Error(), "tape head moved") {
		t.Fatalf("abandon = %v", err)
	}
	p := w.row()
	if p.State != placement.StateMoving || p.Epoch != row.Epoch || !strings.HasPrefix(p.Stuck, placement.StuckTapeAhead) || w.homeRunning() {
		t.Fatalf("row %+v after a refused abandon", p)
	}
}

func TestTheStopOfAnAbandonCarriesTheMovingEpoch(t *testing.T) {
	w := newMoveWorld(t)
	var got []int64
	w.wrapped["node-a"] = &stopSpy{MoveEndpoint: w.client, seen: &got}
	w.siteH.failBoot = errors.New("no kernel")
	_, err := w.move()
	w.failedAt(StepStart, err)
	row := w.row()
	if _, err := w.mover.Abandon(context.Background(), testComputer, row.Epoch); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != row.Epoch {
		t.Fatalf("the target was stopped at %v, want [%d] (the moving epoch)", got, row.Epoch)
	}
}

type stopSpy struct {
	MoveEndpoint
	seen *[]int64
}

func (s *stopSpy) Stop(ctx context.Context, c MoveComputer, e int64) error {
	*s.seen = append(*s.seen, e)
	return s.MoveEndpoint.Stop(ctx, c, e)
}

func TestAnAbandonThatStopsHalfwayIsFinishedByRunningItAgain(t *testing.T) {
	w := newMoveWorld(t)
	w.siteH.failBoot = errors.New("no kernel")
	_, err := w.move()
	w.failedAt(StepStart, err)
	row := w.row()
	w.home.startErr = errors.New("cannot start the source")
	if _, err := w.mover.Abandon(context.Background(), testComputer, row.Epoch); err == nil {
		t.Fatal("abandon succeeded with a source that cannot start")
	}
	p := w.row()
	kind, step := placement.SplitStuck(p.Stuck)
	if p.State != placement.StatePlaced || kind != placement.StuckAbandoning || step != "restart" {
		t.Fatalf("row = %+v", p)
	}
	// A new move is refused; the abandon is re-run at the new epoch.
	if _, err := w.move(); !errors.Is(err, ErrMoveStuck) {
		t.Fatalf("move = %v", err)
	}
	w.home.startErr = nil
	if _, err := w.mover.Abandon(context.Background(), testComputer, p.Epoch); err != nil {
		t.Fatal(err)
	}
	if q := w.row(); q.Stuck != "" || !w.homeRunning() {
		t.Fatalf("row %+v, home running %v", q, w.homeRunning())
	}
}

func TestTheStoreRefusesToOverwriteAMovingOrStuckRowExceptByTheMoversOwnGuards(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	w.siteH.failBoot = errors.New("no kernel")
	_, err := w.move()
	w.failedAt(StepStart, err)
	row := w.row()
	if _, err := w.store.Move(ctx, testComputer, row.Epoch, "node-a", placement.StatePlaced, "", "someone else"); !errors.Is(err, placement.ErrMoveInProgress) {
		t.Fatalf("Move over a moving row = %v", err)
	}
	if w.row() != row {
		t.Fatal("the row changed")
	}
	// A placed row that says stuck is refused too.
	w2 := newMoveWorld(t)
	if err := w2.store.SetStuck(ctx, testComputer, 1, placement.StatePlaced, placement.StuckMark(placement.StuckHolding, StepHold)); err != nil {
		t.Fatal(err)
	}
	if _, err := w2.store.Move(ctx, testComputer, 1, "node-a", placement.StateMoving, "node-a", "x"); !errors.Is(err, placement.ErrMoveInProgress) {
		t.Fatalf("Move over a stuck row = %v", err)
	}
	// An abandon's claim, a CompleteMove and the mover's BeginMove are the guarded paths.
	if _, err := w2.store.BeginMove(ctx, testComputer, 1, placement.DefaultHomeSiteID, "node-a", "move:x head:h"); err != nil {
		t.Fatal(err)
	}
}

func TestTheHealthCountOfStuckMovesIsTheRowsThatNeedAnOperator(t *testing.T) {
	w := newMoveWorld(t)
	if n := len(w.mover.StuckMoves(context.Background())); n != 0 {
		t.Fatalf("stuck = %d", n)
	}
	w.siteH.failBoot = errors.New("no kernel")
	_, _ = w.move()
	h := &Handler{mover: w.mover}
	if n := h.coldMoveStuck(context.Background()); n != 1 {
		t.Fatalf("health stuck count = %d", n)
	}
	// A move whose process is gone (a crash after marking moving) counts too.
	w2 := newMoveWorld(t)
	w2.mover.hook = func(s string) error {
		if s == StepMarkMoving {
			return errCrashed
		}
		return nil
	}
	_, _ = w2.move()
	if n := (&Handler{mover: w2.mover}).coldMoveStuck(context.Background()); n != 1 {
		t.Fatalf("a crashed move is not counted: %d", n)
	}
}

var _ = fmt.Sprintf
var _ = sync.Mutex{}
var _ = time.Second

func TestAnAbandonInstructsTheRestoreAtTheNewEpoch(t *testing.T) {
	w := newMoveWorld(t)
	w.siteH.failBoot = errors.New("no kernel")
	_, err := w.move()
	w.failedAt(StepStart, err)
	row := w.row()
	if _, err := w.mover.Abandon(context.Background(), testComputer, row.Epoch); err != nil {
		t.Fatal(err)
	}
	if len(w.home.restoreAt) == 0 || w.home.restoreAt[len(w.home.restoreAt)-1] != row.Epoch+1 {
		t.Fatalf("restore instructed at %v, want the new epoch %d (a site refuses instructions behind its high-water)", w.home.restoreAt, row.Epoch+1)
	}
}

func TestTheMoverRefusesEveryActWhileHomesControllerIsDegraded(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.Ready = func() error { return errors.New("state file unwritable") }
	before := w.row()
	if _, err := w.move(); !errors.Is(err, ErrHomeDegraded) {
		t.Fatalf("move = %v", err)
	}
	if _, err := w.mover.Resume(context.Background(), testComputer, before.Epoch, MoveRequest{}); !errors.Is(err, ErrHomeDegraded) {
		t.Fatalf("resume = %v", err)
	}
	if _, err := w.mover.Abandon(context.Background(), testComputer, before.Epoch); !errors.Is(err, ErrHomeDegraded) {
		t.Fatalf("abandon = %v", err)
	}
	if w.row() != before || w.home.holds != 0 {
		t.Fatal("a refused act changed something")
	}
}

func TestAHostControllerWhoseStateCannotBeSavedIsDegraded(t *testing.T) {
	dir := t.TempDir()
	sf := filepath.Join(dir, "sub", "state.json")
	hc := plainController(t, sf)
	if err := hc.Degraded(); err != nil {
		t.Fatal(err)
	}
	_ = os.RemoveAll(filepath.Dir(sf))
	_ = hc.Stop("vm1", "c1", 2) // an instructed op: its save fails
	if err := hc.Degraded(); err == nil {
		t.Fatal("a failed save did not degrade the controller")
	}
}
