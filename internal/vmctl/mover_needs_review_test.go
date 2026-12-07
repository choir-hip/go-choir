package vmctl

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computertiers"
	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/siterelay"
)

// Review fixes of G1: a closed class set, a resume of a fenced row, the health of
// placements, the restart's warning. The failure list:
//
//  1. a class the need table does not know, an empty one, and a mover with no
//     class source REFUSE a move to a site; the table covers exactly the classes
//     warmness_policy.go declares (a new class fails until it has a row);
//  2. the class read through the real registry and the real tier file is
//     critical_protected for the platform computer;
//  3. a resume of a moving row toward a site that cannot carry the work: refused
//     "abandon it" while an abandon is possible; goes on with the warning once it
//     is not (the tape moved, or no head was recorded);
//  4. computers placed on an incapable site are counted and named; the same
//     function reads the relay, so they disappear when it relays; a home
//     placement never appears; a restart's answer carries the warning and is
//     not refused;
//  5. the HTTP answer of the refusal is 409 and nothing was saved.

func TestAnUnknownOrEmptyClassOrNoClassSourceRefusesAMoveToASite(t *testing.T) {
	for name, class := range map[string]func(context.Context, string) (string, error){
		"empty":   func(context.Context, string) (string, error) { return "", nil },
		"unknown": func(context.Context, string) (string, error) { return "platinum", nil },
		"nil":     nil,
	} {
		t.Run(name, func(t *testing.T) {
			w := newMoveWorld(t)
			w.mover.Class, w.mover.RelayAllows = class, relayEverything
			before := w.row()
			_, err := w.move()
			if !errors.Is(err, ErrPreflight) {
				t.Fatalf("move = %v, want ErrPreflight", err)
			}
			w.assertUntouched(before)
		})
	}
}

// The table covers exactly the classes the policy file declares.
func TestTheNeedTableCoversExactlyTheDeclaredClasses(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "warmness_policy.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var declared []string
	ast.Inspect(f, func(n ast.Node) bool {
		vs, ok := n.(*ast.ValueSpec)
		if !ok || vs.Type == nil {
			return true
		}
		if id, ok := vs.Type.(*ast.Ident); !ok || id.Name != "WarmnessClass" {
			return true
		}
		for _, v := range vs.Values {
			if lit, ok := v.(*ast.BasicLit); ok {
				s, _ := strconv.Unquote(lit.Value)
				declared = append(declared, s)
			}
		}
		return true
	})
	known := siterelay.KnownClasses()
	sort.Strings(declared)
	sort.Strings(known)
	if len(declared) == 0 || strings.Join(declared, ",") != strings.Join(known, ",") {
		t.Fatalf("warmness_policy.go declares %v, the need table covers %v: give a new class its row (or remove the dead one)", declared, known)
	}
}

// The class is read through the real registry and the real tier file.
func TestTheRealRegistryAndTierFileClassTheLivePlatformComputerAsPlatform(t *testing.T) {
	tiers, err := computertiers.Load()
	if err != nil {
		t.Fatal(err)
	}
	ids := tiers.PlatformComputerIDs()
	if len(ids) == 0 {
		t.Fatal("the tier file names no platform computer")
	}
	cfg := WarmnessPolicyConfig{PlatformComputerIDs: map[string]bool{}}
	for _, id := range ids {
		cfg.PlatformComputerIDs[id] = true
	}
	reg, _ := hostCapacityRegistry(t, newProcessControlVMManager())
	reg.SetWarmnessPolicyConfig(cfg)
	addOwnership(reg, &VMOwnership{VMID: "vm-paper", UserID: "paper-owner", ComputerID: ids[0], DesktopID: PrimaryDesktopID, Kind: VMKindInteractive, State: VMStateActive})
	addOwnership(reg, &VMOwnership{VMID: "vm-free", UserID: "free-user", ComputerID: "computer-free", DesktopID: PrimaryDesktopID, Kind: VMKindInteractive, State: VMStateActive})
	class := RegistryClass(reg)
	got, err := class(context.Background(), ids[0])
	if err != nil || got != "critical_protected" {
		t.Fatalf("the platform computer's class = %q, %v", got, err)
	}
	if needs, known := siterelay.NeedsOf(got); !known || len(needs) == 0 {
		t.Fatalf("the platform computer's class carries no needs: %v %v", needs, known)
	}
	if got, err := class(context.Background(), "computer-free"); err != nil || got != "primary" {
		t.Fatalf("a free computer's class = %q, %v", got, err)
	}
	if _, err := class(context.Background(), "computer-nobody"); err == nil {
		t.Fatal("a computer home holds no ownership of has a class")
	}
}

func TestAResumeOfAMovingRowTowardAnIncapableSiteIsRefusedWhileAbandonIsPossible(t *testing.T) {
	w := newMoveWorld(t)
	row := stuckAtStart(t, w) // moving, head recorded, tape unchanged
	w.mover.Class, w.mover.RelayAllows = platformClass, relayNothing
	_, err := w.mover.PrepareResume(context.Background(), testComputer, row.Epoch, MoveRequest{})
	if !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "abandon it") || !strings.Contains(err.Error(), "publications") {
		t.Fatalf("resume = %v", err)
	}
	if got := w.row(); got != row || w.mover.InFlight(testComputer) {
		t.Fatalf("the refusal changed the row or kept the lock: %+v", got)
	}
	// With the routes relayed the same resume is admitted.
	w.mover.RelayAllows = relayEverything
	if _, err := w.mover.Resume(context.Background(), testComputer, row.Epoch, MoveRequest{}); err != nil {
		t.Fatalf("resume of a capable target = %v", err)
	}
}

func TestAResumeGoesForwardWithTheWarningOnceAbandonIsImpossible(t *testing.T) {
	for name, undo := range map[string]func(w *moveWorld){
		"the tape moved": func(w *moveWorld) { w.tape.head = "head-after-the-target-appended" },
		"no head":        func(w *moveWorld) {},
	} {
		t.Run(name, func(t *testing.T) {
			w := newMoveWorld(t)
			row := stuckAtStart(t, w)
			if name == "no head" {
				if _, err := w.db.Exec(`UPDATE placements SET reason = regexp_replace(reason, ' head:[^ ]*', '') WHERE computer_id = $1`, testComputer); err != nil {
					t.Fatal(err)
				}
				row = w.row()
				if _, ok := reasonHead(row.Reason); ok {
					t.Fatalf("the head is still recorded: %q", row.Reason)
				}
			}
			undo(w)
			w.mover.Class, w.mover.RelayAllows = platformClass, relayNothing
			pa, err := w.mover.PrepareResume(context.Background(), testComputer, row.Epoch, MoveRequest{})
			if err != nil {
				t.Fatalf("resume = %v", err)
			}
			if !strings.Contains(strings.Join(pa.Seen().Warnings, "\n"), "only forward remains") {
				t.Fatalf("the answer carries no warning: %v", pa.Seen().Warnings)
			}
			rc, err := pa.Run(context.Background())
			if err != nil || !strings.Contains(strings.Join(rc.Warnings, "\n"), "WARNING") {
				t.Fatalf("receipt = %+v, %v", rc, err)
			}
			if p := w.row(); p.SiteID != "node-a" || p.State != placement.StatePlaced {
				t.Fatalf("row %+v", p)
			}
		})
	}
}

func TestPlacementsOnIncapableSitesAreCountedNamedAndGoWhenTheRelayCarries(t *testing.T) {
	ctx := context.Background()
	w := newMoveWorld(t)
	w.mover.Class, w.mover.RelayAllows = platformClass, relayEverything
	// A home-placed computer never appears, however closed the relay.
	w.mover.RelayAllows = relayNothing
	if rows, err := w.mover.IncapablePlacements(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("a home placement appears: %v %v", rows, err)
	}
	w.mover.RelayAllows = relayEverything
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	if rows, _ := w.mover.IncapablePlacements(ctx); len(rows) != 0 {
		t.Fatalf("a capable placement appears: %v", rows)
	}
	w.mover.RelayAllows = relayNothing
	rows, err := w.mover.IncapablePlacements(ctx)
	if err != nil || len(rows) != 1 || rows[0].ComputerID != testComputer || rows[0].SiteID != "node-a" || !strings.Contains(rows[0].Why, "publications") {
		t.Fatalf("rows = %+v, %v", rows, err)
	}
	// The health route counts it (fresh handler: no cache).
	h := moveHandler(t, w)
	if n := h.coldMoveIncapable(ctx); n != 1 {
		t.Fatalf("health count = %d, want 1", n)
	}
	// An unknown class is listed, not skipped.
	w.mover.Class = func(context.Context, string) (string, error) { return "platinum", nil }
	if rows, _ := w.mover.IncapablePlacements(ctx); len(rows) != 1 || !strings.Contains(rows[0].Why, "platinum") {
		t.Fatalf("an unknown class is hidden: %+v", rows)
	}
	// The relay now carries the routes: it disappears.
	w.mover.Class, w.mover.RelayAllows = platformClass, relayEverything
	if rows, _ := w.mover.IncapablePlacements(ctx); len(rows) != 0 {
		t.Fatalf("still listed after the relay carries the routes: %+v", rows)
	}
	if n := moveHandler(t, w).coldMoveIncapable(ctx); n != 0 {
		t.Fatalf("health count = %d, want 0", n)
	}
}

// A restart is not refused: it carries the warning.
func TestARestartOnAnIncapableSiteIsNotRefusedAndCarriesTheWarning(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.Class, w.mover.RelayAllows = platformClass, relayEverything
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	w.mover.RelayAllows = relayNothing
	rc, err := w.mover.RestartInPlace(context.Background(), testComputer, w.row().Epoch)
	if err != nil {
		t.Fatalf("restart = %v", err)
	}
	if !strings.Contains(strings.Join(rc.Warnings, "\n"), "move it home") {
		t.Fatalf("warnings = %v", rc.Warnings)
	}
	if !w.siteRunning() {
		t.Fatal("the restart did not leave the computer running")
	}
}

// The refusal over HTTP: 409, and nothing was written or saved.
func TestTheRefusalIsA409OverTheRouteAndNothingIsSaved(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w := newMoveWorld(t)
	w.mover.Class, w.mover.RelayAllows = platformClass, relayNothing
	h := moveHandler(t, w)
	before := w.row()
	rec := serve(h, "POST", "/internal/vmctl/computers/"+testComputer+"/move", `{"target_site":"node-a","expected_epoch":1}`, "127.0.0.1:5000",
		func(r *http.Request) { r.Header.Set(hostauth.Header, opToken) })
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "publications") {
		t.Fatalf("answer = %d %s", rec.Code, rec.Body)
	}
	w.assertUntouched(before)
}

// ---- review: the lock outlives the request; a wait is not stuck; a stale abandon ----

func TestAfterTheRequestIsCancelledASecondActIsStillRefused(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w := newMoveWorld(t)
	h := moveHandler(t, w)
	row := stuckAtStart(t, w)
	pause := w.pauseAfter(StepRouteLag)
	ctx, hangUp := context.WithCancel(context.Background())
	body := `{"expected_epoch":` + itoa(row.Epoch) + `}`
	if rec := actPost(h, testComputer, "resume", body, "", ctx); rec.Code != http.StatusAccepted {
		t.Fatalf("resume = %d", rec.Code)
	}
	pause.waitReached(t)
	hangUp()
	for _, act := range []string{"resume", "abandon"} {
		if rec := actPost(h, testComputer, act, body, "", context.Background()); rec.Code != http.StatusConflict {
			t.Errorf("a second %s after the request was cancelled = %d, want 409 (the lock must outlive the request)", act, rec.Code)
		}
	}
	close(pause.release)
	waitIdle(t, w)
}

func TestAHealthyWaitIsNotStuckAndAStaleAbandonCancelsNothing(t *testing.T) {
	w, _ := busyWorld(t, -1, BusyReading{Busy: true}, nil)
	release := make(chan struct{})
	waiting := make(chan struct{}, 1)
	w.mover.Sleep = func(ctx context.Context, d time.Duration) error {
		select {
		case waiting <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(30 * time.Second):
			return errors.New("test timeout")
		}
	}
	out := make(chan error, 1)
	go func() { _, err := w.move(); out <- err }()
	select {
	case <-waiting:
	case <-time.After(30 * time.Second):
		t.Fatal("the move never waited")
	}
	// The row says holding@hold, and the store's reading includes it ...
	if rows, _ := w.store.StuckRowsNeedingOperator(context.Background()); len(rows) != 1 {
		t.Fatalf("the store does not count the waiting row (%d): the filter below tests nothing", len(rows))
	}
	// ... but the mover's does not: its act is in flight.
	if rows := w.mover.StuckMoves(context.Background()); len(rows) != 0 {
		t.Fatalf("a healthy wait is counted stuck: %v", rows)
	}
	// An abandon that names another epoch cancels nothing.
	if _, err := w.mover.PrepareAbandon(context.Background(), testComputer, 99); !errors.Is(err, ErrRowChanged) || errors.Is(err, ErrWaitCancelled) {
		t.Fatalf("a stale abandon = %v, want ErrRowChanged", err)
	}
	select {
	case err := <-out:
		t.Fatalf("the stale abandon ended the move: %v", err)
	default:
	}
	// The row's own epoch cancels it.
	if _, err := w.mover.PrepareAbandon(context.Background(), testComputer, 1); !errors.Is(err, ErrWaitCancelled) {
		t.Fatalf("abandon = %v", err)
	}
	select {
	case <-out:
	case <-time.After(30 * time.Second):
		t.Fatal("the move did not end")
	}
	close(release)
}
