package agentcore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/historyread"
	"github.com/yusefmosiah/go-choir/internal/selfdevprotocol"
	choirstore "github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

type fakeRunHistoryLifecycle struct {
	mu          sync.Mutex
	catalogPath string
	computerID  string

	pauseErr  error
	resumeErr error
	reopenErr error

	onPause func()

	pauseCalls  int
	resumeCalls int
	reopenCalls int
	failCalls   int
	closeCalls  int
	bindCalls   int

	bindErr    error
	bindReader RunHistoryReader

	resumeReader RunHistoryReader
	reopenReader RunHistoryReader
}

func (f *fakeRunHistoryLifecycle) CatalogPath() string { return f.catalogPath }
func (f *fakeRunHistoryLifecycle) ComputerID() string  { return f.computerID }
func (f *fakeRunHistoryLifecycle) BindStartContext(context.Context, string) (RunHistoryReader, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bindCalls++
	return f.bindReader, f.bindErr
}
func (f *fakeRunHistoryLifecycle) FailRematerialize(_ string, cause error) RunHistoryReader {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failCalls++
	return historyread.NewRefusingHistoryReader(cause)
}

func (f *fakeRunHistoryLifecycle) PauseForRematerialize(computerID string) error {
	f.mu.Lock()
	f.pauseCalls++
	onPause := f.onPause
	err := f.pauseErr
	f.mu.Unlock()
	if onPause != nil {
		onPause()
	}
	return err
}

func (f *fakeRunHistoryLifecycle) ResumeAfterRollback(computerID string) (RunHistoryReader, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resumeCalls++
	if f.resumeErr != nil {
		return historyread.NewRefusingHistoryReader(f.resumeErr), f.resumeErr
	}
	return f.resumeReader, nil
}

func (f *fakeRunHistoryLifecycle) ReopenAfterRematerialize(computerID string) (RunHistoryReader, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reopenCalls++
	if f.reopenErr != nil {
		return historyread.NewRefusingHistoryReader(f.reopenErr), f.reopenErr
	}
	return f.reopenReader, nil
}

func (f *fakeRunHistoryLifecycle) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closeCalls++
	return nil
}

func setupRematerializeLifecycleFixture(t *testing.T, computerID string) (*Runtime, string, string, selfdevprotocol.Checkpoint) {
	t.Helper()
	storePath := filepath.Join(t.TempDir(), "runtime.db")
	live, err := choirstore.Open(storePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = live.Close() })

	rt, cas, acceptedHead := rematerializeTapeRuntime(t, computerID, storePath, live)
	updaterRoot := filepath.Join(t.TempDir(), "updater")
	priorDigest, _ := pinFrontendRelease(t, updaterRoot, computerID, "<html>live</html>")
	targetDigest, targetIdentity := pinFrontendRelease(t, updaterRoot, computerID, "<html>checkpoint</html>")
	pointCurrent(t, updaterRoot, priorDigest)
	rt.selfdevUpdaterRoot = updaterRoot

	ctx := context.Background()
	seedRestoreBase(t, ctx, rt, cas, computerID, 1)
	witness := boundWitness(t, rt, computerID)
	checkpoint := rematerializeTestCheckpoint(t, computerID, witness, targetDigest, targetIdentity, acceptedHead)
	return rt, storePath, updaterRoot, checkpoint
}

func writeFakeCatalogSidecars(t *testing.T, statePath string) map[string]string {
	t.Helper()
	base := choirstore.HistoryCatalogPath(statePath)
	files := map[string]string{
		base:              "catalog-main-bytes",
		base + "-wal":     "catalog-wal-bytes",
		base + "-shm":     "catalog-shm-bytes",
		base + "-journal": "catalog-journal-bytes",
	}
	for path, body := range files {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return files
}

func TestRematerializeFromTapeRefusesUnmanagedLiveHistoryReaderBeforeTouchingStore(t *testing.T) {
	const computerID = "computer-remat-unmanaged"
	rt, _, updaterRoot, checkpoint := setupRematerializeLifecycleFixture(t, computerID)
	sidecars := writeFakeCatalogSidecars(t, rt.store.StatePath())

	// Install an active reader without a lifecycle controller.
	rt.SetRunHistoryReader(&allShapeFakeHistory{err: historycatalog.ErrIncomplete})

	_, err := rt.RematerializeFromTape(context.Background(), computerID, checkpoint)
	if !errors.Is(err, ErrRematerializeUnavailable) {
		t.Fatalf("RematerializeFromTape err=%v, want ErrRematerializeUnavailable", err)
	}
	// Original store, catalog files, and served SPA must remain untouched.
	if head, herr := rt.store.Head(context.Background(), computerID); herr != nil || head == nil {
		t.Fatalf("original store was closed or damaged: head=%+v err=%v", head, herr)
	}
	for path, want := range sidecars {
		got, rerr := os.ReadFile(path)
		if rerr != nil || string(got) != want {
			t.Fatalf("catalog file %s changed: %q err=%v", path, got, rerr)
		}
	}
	served, err := os.ReadFile(filepath.Join(updaterRoot, "current", "frontend", "index.html"))
	if err != nil || string(served) != "<html>live</html>" {
		t.Fatalf("SPA changed on refusal: %q err=%v", served, err)
	}
}

func TestRematerializeFromTapeRefusesMismatchedHistoryLifecycleAuthority(t *testing.T) {
	t.Run("computer-mismatch", func(t *testing.T) {
		const computerID = "computer-remat-auth-comp"
		rt, _, updaterRoot, checkpoint := setupRematerializeLifecycleFixture(t, computerID)
		sidecars := writeFakeCatalogSidecars(t, rt.store.StatePath())
		lc := &fakeRunHistoryLifecycle{
			computerID:  "computer-other",
			catalogPath: choirstore.HistoryCatalogPath(rt.store.StatePath()),
		}
		rt.SetRunHistoryArchive(&allShapeFakeHistory{err: historycatalog.ErrIncomplete}, lc)

		_, err := rt.RematerializeFromTape(context.Background(), computerID, checkpoint)
		if !errors.Is(err, ErrRematerializeUnavailable) {
			t.Fatalf("mismatched computer err=%v, want ErrRematerializeUnavailable", err)
		}
		if lc.pauseCalls != 0 {
			t.Fatalf("PauseForRematerialize called %d times on authority mismatch", lc.pauseCalls)
		}
		for path := range sidecars {
			if _, statErr := os.Stat(path); statErr != nil {
				t.Fatalf("catalog file %s moved: %v", path, statErr)
			}
		}
		served, _ := os.ReadFile(filepath.Join(updaterRoot, "current", "frontend", "index.html"))
		if string(served) != "<html>live</html>" {
			t.Fatalf("SPA changed: %q", served)
		}
	})

	t.Run("catalog-path-mismatch", func(t *testing.T) {
		const computerID = "computer-remat-auth-path"
		rt, _, updaterRoot, checkpoint := setupRematerializeLifecycleFixture(t, computerID)
		sidecars := writeFakeCatalogSidecars(t, rt.store.StatePath())
		lc := &fakeRunHistoryLifecycle{
			computerID:  computerID,
			catalogPath: filepath.Join(t.TempDir(), "other-catalog.db"),
		}
		rt.SetRunHistoryArchive(&allShapeFakeHistory{err: historycatalog.ErrIncomplete}, lc)

		_, err := rt.RematerializeFromTape(context.Background(), computerID, checkpoint)
		if !errors.Is(err, ErrRematerializeUnavailable) {
			t.Fatalf("mismatched catalog path err=%v, want ErrRematerializeUnavailable", err)
		}
		if lc.pauseCalls != 0 {
			t.Fatalf("PauseForRematerialize called %d times on path mismatch", lc.pauseCalls)
		}
		for path := range sidecars {
			if _, statErr := os.Stat(path); statErr != nil {
				t.Fatalf("catalog file %s moved: %v", path, statErr)
			}
		}
		served, _ := os.ReadFile(filepath.Join(updaterRoot, "current", "frontend", "index.html"))
		if string(served) != "<html>live</html>" {
			t.Fatalf("SPA changed: %q", served)
		}
	})
}

func TestRematerializeFromTapeQuarantinesStaleCatalogWhenNoReaderInstalled(t *testing.T) {
	const computerID = "computer-remat-stale-disk"
	rt, _, _, checkpoint := setupRematerializeLifecycleFixture(t, computerID)
	sidecars := writeFakeCatalogSidecars(t, rt.store.StatePath())

	report, err := rt.RematerializeFromTape(context.Background(), computerID, checkpoint)
	if err != nil {
		t.Fatalf("RematerializeFromTape: %v", err)
	}
	if report.QuarantinedCatalog == "" {
		t.Fatal("expected QuarantinedCatalog to be recorded")
	}
	for src, want := range sidecars {
		if _, err := os.Stat(src); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("stale catalog file %s survived flip: %v", src, err)
		}
		dst := filepath.Join(report.QuarantineDir, filepath.Base(src))
		got, err := os.ReadFile(dst)
		if err != nil || string(got) != want {
			t.Fatalf("quarantined %s = %q err=%v, want %q", dst, got, err, want)
		}
	}
}

func TestRematerializeFromTapeRollbackOnRenameFailureRestoresCatalogAndArchive(t *testing.T) {
	const computerID = "computer-remat-rb-rename"
	rt, _, updaterRoot, checkpoint := setupRematerializeLifecycleFixture(t, computerID)
	sidecars := writeFakeCatalogSidecars(t, rt.store.StatePath())

	resumedReader := &allShapeFakeHistory{err: historycatalog.ErrIncomplete}
	lc := &fakeRunHistoryLifecycle{
		computerID:   computerID,
		catalogPath:  choirstore.HistoryCatalogPath(rt.store.StatePath()),
		resumeReader: resumedReader,
		reopenReader: &allShapeFakeHistory{err: historycatalog.ErrIncomplete},
	}
	rt.SetRunHistoryArchive(&allShapeFakeHistory{err: historycatalog.ErrIncomplete}, lc)

	origRename := rematerializeRename
	t.Cleanup(func() { rematerializeRename = origRename })
	targetState := rt.store.StatePath()
	rematerializeRename = func(oldpath, newpath string) error {
		// Fail AFTER originalCatalog (+ sidecars) have been moved into quarantine,
		// when attempting to install staged state.db.
		if newpath == targetState && strings.Contains(oldpath, "rematerialize-staging-") {
			return errors.New("injected rename failure")
		}
		return origRename(oldpath, newpath)
	}

	_, err := rt.RematerializeFromTape(context.Background(), computerID, checkpoint)
	if err == nil || !strings.Contains(err.Error(), "injected rename failure") {
		t.Fatalf("expected injected rename failure, got %v", err)
	}
	if lc.pauseCalls != 1 || lc.resumeCalls != 1 || lc.reopenCalls != 0 {
		t.Fatalf("lifecycle calls pause=%d resume=%d reopen=%d, want 1/1/0", lc.pauseCalls, lc.resumeCalls, lc.reopenCalls)
	}
	// All four catalog files and the original store must be restored intact.
	for path, want := range sidecars {
		got, rerr := os.ReadFile(path)
		if rerr != nil || string(got) != want {
			t.Fatalf("catalog file %s not restored on rollback: %q err=%v", path, got, rerr)
		}
	}
	if head, herr := rt.store.Head(context.Background(), computerID); herr != nil || head == nil {
		t.Fatalf("original store did not reopen on rollback: head=%+v err=%v", head, herr)
	}
	if rt.runHistoryReader() != resumedReader {
		t.Fatalf("runtime did not restore resumed history reader on rollback")
	}
	served, err := os.ReadFile(filepath.Join(updaterRoot, "current", "frontend", "index.html"))
	if err != nil || string(served) != "<html>live</html>" {
		t.Fatalf("SPA not rolled back: %q err=%v", served, err)
	}
}

func TestRematerializeFromTapeRollbackOnReopenFailureRestoresCatalogAndArchive(t *testing.T) {
	const computerID = "computer-remat-rb-reopen"
	rt, _, updaterRoot, checkpoint := setupRematerializeLifecycleFixture(t, computerID)
	sidecars := writeFakeCatalogSidecars(t, rt.store.StatePath())

	// Add a live-only table to verify the original store (not staged) came back.
	ctx := context.Background()
	if _, err := rt.store.DB().ExecContext(ctx, `CREATE TABLE live_rollback_marker (id TEXT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}

	resumedReader := &allShapeFakeHistory{err: historycatalog.ErrIncomplete}
	lc := &fakeRunHistoryLifecycle{
		computerID:   computerID,
		catalogPath:  choirstore.HistoryCatalogPath(rt.store.StatePath()),
		resumeReader: resumedReader,
		reopenReader: &allShapeFakeHistory{err: historycatalog.ErrIncomplete},
	}
	rt.SetRunHistoryArchive(&allShapeFakeHistory{err: historycatalog.ErrIncomplete}, lc)
	rt.rematerializeBeforeReopenHook = func() error {
		return errors.New("injected reopen failure")
	}

	_, err := rt.RematerializeFromTape(ctx, computerID, checkpoint)
	if err == nil || !strings.Contains(err.Error(), "injected reopen failure") {
		t.Fatalf("expected injected reopen failure, got %v", err)
	}
	if lc.pauseCalls != 1 || lc.resumeCalls != 1 || lc.reopenCalls != 0 {
		t.Fatalf("lifecycle calls pause=%d resume=%d reopen=%d, want 1/1/0", lc.pauseCalls, lc.resumeCalls, lc.reopenCalls)
	}
	for path, want := range sidecars {
		got, rerr := os.ReadFile(path)
		if rerr != nil || string(got) != want {
			t.Fatalf("catalog file %s not restored on reopen rollback: %q err=%v", path, got, rerr)
		}
	}
	var markerCount int
	if err := rt.store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='live_rollback_marker'`).Scan(&markerCount); err != nil || markerCount != 1 {
		t.Fatalf("original store table missing after reopen rollback: count=%d err=%v", markerCount, err)
	}
	if rt.runHistoryReader() != resumedReader {
		t.Fatalf("runtime did not restore resumed reader on reopen rollback")
	}
	served, err := os.ReadFile(filepath.Join(updaterRoot, "current", "frontend", "index.html"))
	if err != nil || string(served) != "<html>live</html>" {
		t.Fatalf("SPA not rolled back on reopen failure: %q err=%v", served, err)
	}
}

func TestRematerializeFromTapeFailsClosedOnPauseAndReopenArchiveFailure(t *testing.T) {
	t.Run("pause-failure", func(t *testing.T) {
		const computerID = "computer-remat-pause-fail"
		rt, _, updaterRoot, checkpoint := setupRematerializeLifecycleFixture(t, computerID)
		sidecars := writeFakeCatalogSidecars(t, rt.store.StatePath())
		lc := &fakeRunHistoryLifecycle{
			computerID:  computerID,
			catalogPath: choirstore.HistoryCatalogPath(rt.store.StatePath()),
			pauseErr:    errors.New("catalog close busy"),
		}
		rt.SetRunHistoryArchive(&allShapeFakeHistory{err: historycatalog.ErrIncomplete}, lc)

		_, err := rt.RematerializeFromTape(context.Background(), computerID, checkpoint)
		if err == nil || !strings.Contains(err.Error(), "catalog close busy") {
			t.Fatalf("expected pause failure, got %v", err)
		}
		// Original store and catalog files must NOT have been closed or renamed.
		for path, want := range sidecars {
			got, rerr := os.ReadFile(path)
			if rerr != nil || string(got) != want {
				t.Fatalf("catalog file %s mutated on pause failure: %q err=%v", path, got, rerr)
			}
		}
		if head, herr := rt.store.Head(context.Background(), computerID); herr != nil || head == nil {
			t.Fatalf("original store damaged on pause failure: head=%+v err=%v", head, herr)
		}
		// Archive reads must now fail closed visibly.
		if _, rerr := rt.ListRunEvents(context.Background(), "owner-1", "run-1", 0, 10); !errors.Is(rerr, historycatalog.ErrCorrupt) {
			t.Fatalf("ListRunEvents after pause failure = %v, want ErrCorrupt refusal", rerr)
		}
		served, _ := os.ReadFile(filepath.Join(updaterRoot, "current", "frontend", "index.html"))
		if string(served) != "<html>live</html>" {
			t.Fatalf("SPA changed on pause failure: %q", served)
		}
	})

	t.Run("reopen-archive-failure", func(t *testing.T) {
		const computerID = "computer-remat-reopen-archive-fail"
		rt, _, updaterRoot, checkpoint := setupRematerializeLifecycleFixture(t, computerID)
		sidecars := writeFakeCatalogSidecars(t, rt.store.StatePath())
		lc := &fakeRunHistoryLifecycle{
			computerID:  computerID,
			catalogPath: choirstore.HistoryCatalogPath(rt.store.StatePath()),
			reopenErr:   errors.New("disk full reopening catalog"),
		}
		rt.SetRunHistoryArchive(&allShapeFakeHistory{err: historycatalog.ErrIncomplete}, lc)

		_, err := rt.RematerializeFromTape(context.Background(), computerID, checkpoint)
		if err == nil || !strings.Contains(err.Error(), "disk full reopening catalog") {
			t.Fatalf("expected archive reopen failure, got %v", err)
		}
		// Old catalog was quarantined and the flipped store is open; archive
		// reads must fail closed rather than silently falling back to hot store.
		for path := range sidecars {
			if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("old catalog file %s still present after committed flip: %v", path, statErr)
			}
		}
		if _, rerr := rt.ListRunEvents(context.Background(), "owner-1", "run-1", 0, 10); !errors.Is(rerr, historycatalog.ErrCorrupt) {
			t.Fatalf("ListRunEvents after archive reopen failure = %v, want ErrCorrupt refusal", rerr)
		}
		served, _ := os.ReadFile(filepath.Join(updaterRoot, "current", "frontend", "index.html"))
		if string(served) != "<html>checkpoint</html>" {
			t.Fatalf("SPA should stay aligned with committed flipped store, got %q", served)
		}
	})
}

type blockingFakeHistoryReader struct {
	entered chan struct{}
	release chan struct{}
	label   string
	calls   int
	mu      sync.Mutex
}

func (b *blockingFakeHistoryReader) ReadRunEvents(ctx context.Context, _ historycatalog.Authz, _ string, _ int64, _ int, _ uint64, _ string) (historyread.RunHistoryPage, error) {
	b.mu.Lock()
	b.calls++
	first := b.calls == 1
	b.mu.Unlock()
	if first && b.entered != nil {
		close(b.entered)
		select {
		case <-b.release:
		case <-ctx.Done():
			return historyread.RunHistoryPage{}, ctx.Err()
		case <-time.After(10 * time.Second):
			return historyread.RunHistoryPage{}, errors.New("timed out waiting for release")
		}
	}
	return historyread.RunHistoryPage{
		Events: []types.EventRecord{{EventID: b.label, RunID: "run-q"}},
	}, nil
}

func TestRematerializeFromTapeQuiescesInFlightRuntimeArchiveReads(t *testing.T) {
	const computerID = "computer-remat-quiesce"
	rt, _, _, checkpoint := setupRematerializeLifecycleFixture(t, computerID)
	writeFakeCatalogSidecars(t, rt.store.StatePath())

	oldReader := &blockingFakeHistoryReader{
		entered: make(chan struct{}),
		release: make(chan struct{}),
		label:   "old-lineage",
	}
	newReader := &blockingFakeHistoryReader{label: "new-lineage"}
	pauseEntered := make(chan struct{})
	lc := &fakeRunHistoryLifecycle{
		computerID:   computerID,
		catalogPath:  choirstore.HistoryCatalogPath(rt.store.StatePath()),
		reopenReader: newReader,
		onPause:      func() { close(pauseEntered) },
	}
	rt.SetRunHistoryArchive(oldReader, lc)

	ctx := context.Background()
	firstResult := make(chan []types.EventRecord, 1)
	firstErr := make(chan error, 1)
	go func() {
		evs, err := rt.ListRunEvents(ctx, "owner-q", "run-q", 0, 10)
		firstResult <- evs
		firstErr <- err
	}()

	select {
	case <-oldReader.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first archive read never entered reader")
	}

	rematDone := make(chan error, 1)
	go func() {
		_, err := rt.RematerializeFromTape(ctx, computerID, checkpoint)
		rematDone <- err
	}()

	// PauseForRematerialize MUST wait until the in-flight read exits.
	select {
	case <-pauseEntered:
		close(oldReader.release)
		t.Fatal("PauseForRematerialize ran while an archive read was still in flight")
	case <-time.After(150 * time.Millisecond):
	}

	// Release the in-flight read and verify RematerializeFromTape proceeds,
	// pauses, flips, and installs newReader.
	close(oldReader.release)

	select {
	case err := <-firstErr:
		if err != nil {
			t.Fatalf("first read err: %v", err)
		}
		evs := <-firstResult
		if len(evs) != 1 || evs[0].EventID != "old-lineage" {
			t.Fatalf("first read events=%+v, want old-lineage", evs)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first read did not finish")
	}

	select {
	case err := <-rematDone:
		if err != nil {
			t.Fatalf("RematerializeFromTape err: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("RematerializeFromTape did not finish")
	}

	// Post-flip read must observe newReader, never oldReader.
	evs, err := rt.ListRunEvents(ctx, "owner-q", "run-q", 0, 10)
	if err != nil {
		t.Fatalf("post-flip ListRunEvents: %v", err)
	}
	if len(evs) != 1 || evs[0].EventID != "new-lineage" {
		t.Fatalf("post-flip read events=%+v, want new-lineage", evs)
	}
	oldReader.mu.Lock()
	oldCalls := oldReader.calls
	oldReader.mu.Unlock()
	if oldCalls != 1 {
		t.Fatalf("old reader called %d times, want 1", oldCalls)
	}
}

func TestBindHistoryArchiveStartContextInstallsRefusalOnStartFailure(t *testing.T) {
	const computerID = "computer-remat-bind-fail"
	rt, _, _, _ := setupRematerializeLifecycleFixture(t, computerID)
	startErr := errors.New("worker start refused")
	lc := &fakeRunHistoryLifecycle{
		computerID:  computerID,
		catalogPath: choirstore.HistoryCatalogPath(rt.store.StatePath()),
		bindErr:     startErr,
		bindReader:  historyread.NewRefusingHistoryReader(startErr),
	}
	rt.SetRunHistoryArchive(&allShapeFakeHistory{err: historycatalog.ErrIncomplete}, lc)

	if err := rt.BindHistoryArchiveStartContext(context.Background(), computerID); !errors.Is(err, startErr) {
		t.Fatalf("BindHistoryArchiveStartContext = %v, want %v", err, startErr)
	}
	if _, err := rt.ListRunEvents(context.Background(), "owner-1", "run-1", 0, 10); !errors.Is(err, historycatalog.ErrCorrupt) {
		t.Fatalf("ListRunEvents after BindStartContext start failure = %v, want ErrCorrupt refusal", err)
	}
}

func TestRematerializeFromTapeCallsFailRematerializeWhenUndoFails(t *testing.T) {
	const computerID = "computer-remat-undo-fail"
	rt, _, _, checkpoint := setupRematerializeLifecycleFixture(t, computerID)
	writeFakeCatalogSidecars(t, rt.store.StatePath())

	lc := &fakeRunHistoryLifecycle{
		computerID:  computerID,
		catalogPath: choirstore.HistoryCatalogPath(rt.store.StatePath()),
	}
	rt.SetRunHistoryArchive(&allShapeFakeHistory{err: historycatalog.ErrIncomplete}, lc)

	origRename := rematerializeRename
	t.Cleanup(func() { rematerializeRename = origRename })
	targetState := rt.store.StatePath()
	rematerializeRename = func(oldpath, newpath string) error {
		// Fail installing staged state, AND fail undoing the quarantined state rename.
		if newpath == targetState && strings.Contains(oldpath, "rematerialize-staging-") {
			return errors.New("injected flip failure")
		}
		if newpath == targetState && strings.Contains(oldpath, "rematerialize-quarantine-") {
			return errors.New("injected undo failure")
		}
		return origRename(oldpath, newpath)
	}

	_, err := rt.RematerializeFromTape(context.Background(), computerID, checkpoint)
	if err == nil || !strings.Contains(err.Error(), "injected undo failure") {
		t.Fatalf("expected undo failure, got %v", err)
	}
	if lc.failCalls != 1 {
		t.Fatalf("FailRematerialize called %d times, want 1", lc.failCalls)
	}
	if _, rerr := rt.ListRunEvents(context.Background(), "owner-1", "run-1", 0, 10); !errors.Is(rerr, historycatalog.ErrCorrupt) {
		t.Fatalf("ListRunEvents after undo failure = %v, want ErrCorrupt refusal", rerr)
	}
}
