package autoputer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/yusefmosiah/go-choir/internal/agentcore"
	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/historyread"
	"github.com/yusefmosiah/go-choir/internal/store"
)

// HistoryCatalogPath is the guest-owned history catalog beside the state
// database. It is a guest file: the host has no path to it and no write
// authority over it.
func HistoryCatalogPath(storePath string) string {
	return store.HistoryCatalogPath(storePath)
}

// openHistoryCatalog is historycatalog.Open, a test seam for verifying
// fail-closed behavior when reopening the catalog after rematerialize fails.
var openHistoryCatalog = historycatalog.Open

// historyArchiveRuntime is the production guest history integration built by
// Run before replay and installed on the store and runtime. Canonical store
// writes only coalesce a wake into the one catch-up worker; the worker owns
// the verified opaque lookups and advances the durable catalog cursor off the
// write and startup paths. The runtime route reads through the real
// RunHistoryReader, whose only host dependency is the authorized opaque HTTP
// lookup.
//
// historyArchiveRuntime also implements agentcore.RunHistoryLifecycle so
// Runtime.RematerializeFromTape quiesces and closes the worker, reader, and
// catalog before quarantining history-catalog.db, and reopens a clean catalog
// (or restores the original on rollback) without renaming under a live handle.
type historyArchiveRuntime struct {
	mu   sync.Mutex
	opMu sync.RWMutex

	Catalog  *historycatalog.Catalog
	Recorder *historyread.ProjectionRecorder
	Reader   *historyread.RunHistoryReader
	Worker   *historyread.CatchUpWorker

	catalogPath string
	client      *computerevent.HTTPClient
	cipher      *computerevent.PrivateArtifactCipher
	keys        computerevent.KeyResolver
	computerID  string
	db          *store.Store

	runCtx      context.Context
	started     bool
	paused      bool
	closed      bool
	closeFailed error
	refusal     *historyread.RefusingHistoryReader
}

func (h *historyArchiveRuntime) failStartLocked(err error) {
	if h.db != nil {
		h.db.SetProjectionHistoryNotifier(nil)
	}
	if h.Worker != nil {
		_ = h.Worker.Close()
	}
	if h.Reader != nil {
		h.Reader.Close(err)
	}
	if h.Catalog != nil {
		_ = h.Catalog.Close()
	}
	h.Catalog, h.Recorder, h.Reader, h.Worker = nil, nil, nil, nil
	h.refusal = historyread.NewRefusingHistoryReader(err)
}

func buildHistoryArchiveComponents(catalogPath, computerID string, db *store.Store, eventClient *computerevent.HTTPClient, cipher *computerevent.PrivateArtifactCipher, keys computerevent.KeyResolver) (*historycatalog.Catalog, *historyread.ProjectionRecorder, *historyread.RunHistoryReader, *historyread.CatchUpWorker, error) {
	catalog, err := openHistoryCatalog(catalogPath)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	lookup, err := historyread.NewHTTPHostLookup(eventClient)
	if err != nil {
		_ = catalog.Close()
		return nil, nil, nil, nil, err
	}
	recorder, err := historyread.NewProjectionRecorder(catalog, lookup, cipher, keys, computerID)
	if err != nil {
		_ = catalog.Close()
		return nil, nil, nil, nil, err
	}
	reader, err := historyread.NewRunHistoryReader(catalog, lookup, cipher, keys)
	if err != nil {
		_ = catalog.Close()
		return nil, nil, nil, nil, err
	}
	worker, err := historyread.NewCatchUpWorker(historyread.CatchUpOptions{
		Catalog: catalog, Recorder: recorder, ComputerID: computerID,
		Source: eventClient,
		Head: func(ctx context.Context) (*computerevent.Head, error) {
			return db.Head(ctx, computerID)
		},
	})
	if err != nil {
		_ = catalog.Close()
		return nil, nil, nil, nil, err
	}
	return catalog, recorder, reader.WithWorker(worker), worker, nil
}

func openHistoryArchive(catalogPath string, computerID string, db *store.Store, eventClient *computerevent.HTTPClient, cipher *computerevent.PrivateArtifactCipher, keys computerevent.KeyResolver) (*historyArchiveRuntime, error) {
	catalogPath = strings.TrimSpace(catalogPath)
	computerID = strings.TrimSpace(computerID)
	if catalogPath == "" || db == nil || eventClient == nil || cipher == nil || keys == nil || computerID == "" {
		return nil, errors.New("autoputer: history archive needs catalog path, computer, store, event client, cipher and keys")
	}
	catalog, recorder, reader, worker, err := buildHistoryArchiveComponents(catalogPath, computerID, db, eventClient, cipher, keys)
	if err != nil {
		return nil, err
	}
	db.SetProjectionHistoryNotifier(worker)
	return &historyArchiveRuntime{
		Catalog: catalog, Recorder: recorder, Reader: reader, Worker: worker,
		catalogPath: catalogPath, client: eventClient, cipher: cipher, keys: keys,
		computerID: computerID, db: db,
	}, nil
}

// historyArchiveStartupOption opens the guest history catalog and returns the
// runtime option that installs it. If the catalog cannot be opened safely
// (damage, mutation, unsupported state), it returns a refusing reader instead
// of nil: only incomplete coverage may fall back to the hot store, so a
// damaged catalog must make archive-backed historical reads visibly refuse
// while canonical guest writes and boot remain available. When the guest
// bindings are present, the option also wires a refused lifecycle handle so a
// verified tape rematerialize can quarantine the damaged catalog and open a
// fresh one while rollback preserves the startup refusal.
func historyArchiveStartupOption(catalogPath, computerID string, db *store.Store, eventClient *computerevent.HTTPClient, cipher *computerevent.PrivateArtifactCipher, keys computerevent.KeyResolver) (*historyArchiveRuntime, agentcore.RuntimeOption, error) {
	archive, err := openHistoryArchive(catalogPath, computerID, db, eventClient, cipher, keys)
	if err != nil {
		refusal := historyread.NewRefusingHistoryReader(err)
		trimmedPath := strings.TrimSpace(catalogPath)
		trimmedComputer := strings.TrimSpace(computerID)
		if trimmedPath != "" && trimmedComputer != "" && db != nil && eventClient != nil && cipher != nil && keys != nil {
			refusedArchive := &historyArchiveRuntime{
				catalogPath: trimmedPath,
				computerID:  trimmedComputer,
				db:          db,
				client:      eventClient,
				cipher:      cipher,
				keys:        keys,
				refusal:     refusal,
			}
			return nil, agentcore.WithRunHistoryArchive(refusal, refusedArchive), err
		}
		return nil, agentcore.WithRunHistoryReader(refusal), err
	}
	return archive, archive.RuntimeOption(), nil
}

// RuntimeOption installs the real archive-backed reader and lifecycle
// controller in runtime construction.
func (h *historyArchiveRuntime) RuntimeOption() agentcore.RuntimeOption {
	if h == nil {
		return func(*agentcore.Runtime) {}
	}
	h.mu.Lock()
	var reader agentcore.RunHistoryReader
	if h.refusal != nil {
		reader = h.refusal
	} else if h.Reader != nil {
		reader = h.Reader
	}
	h.mu.Unlock()
	return agentcore.WithRunHistoryArchive(reader, h)
}

func (h *historyArchiveRuntime) CatalogPath() string {
	if h == nil {
		return ""
	}
	return h.catalogPath
}

func (h *historyArchiveRuntime) ComputerID() string {
	if h == nil {
		return ""
	}
	return h.computerID
}

// BindStartContext records the process lifetime context so a startup-refused
// archive that is later cleanly reopened by RematerializeFromTape launches its
// fresh catch-up worker on the long-lived service context. If a fresh archive
// is already open (for example when RematerializeFromTape completed before
// afterReplay), BindStartContext starts the worker immediately (idempotently,
// never double-starting) and fails closed if Worker.Start returns an error.
func (h *historyArchiveRuntime) BindStartContext(ctx context.Context, computerID string) (agentcore.RunHistoryReader, error) {
	if h == nil {
		return nil, nil
	}
	computerID = strings.TrimSpace(computerID)
	if computerID != "" && computerID != h.computerID {
		return nil, errors.New("autoputer: history archive computer mismatch")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, errors.New("autoputer: history archive is closed")
	}
	if h.closeFailed != nil {
		return h.refusal, h.closeFailed
	}
	if !h.started || h.runCtx == nil {
		h.runCtx = ctx
		h.started = true
	}
	if h.paused || h.Worker == nil {
		return nil, nil
	}
	if err := h.Worker.Start(h.runCtx); err != nil {
		h.failStartLocked(err)
		return h.refusal, err
	}
	return nil, nil
}

// Start launches the one catch-up worker asynchronously. It performs no
// network I/O and returns without waiting for any backlog to be consumed.
func (h *historyArchiveRuntime) Start(ctx context.Context, computerID string) error {
	if h == nil {
		return errors.New("autoputer: history archive is not configured")
	}
	computerID = strings.TrimSpace(computerID)
	if computerID != "" && computerID != h.computerID {
		return errors.New("autoputer: history archive computer mismatch")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return errors.New("autoputer: history archive is closed")
	}
	if h.closeFailed != nil {
		if h.refusal != nil {
			return h.refusal.Error()
		}
		return h.closeFailed
	}
	if !h.paused && h.Worker == nil && h.refusal == nil {
		return errors.New("autoputer: history archive is not configured")
	}
	if !h.started || h.runCtx == nil {
		h.runCtx = ctx
		h.started = true
	}
	if h.paused {
		return nil
	}
	if h.Worker == nil {
		return h.refusal.Error()
	}
	if err := h.Worker.Start(h.runCtx); err != nil {
		h.failStartLocked(err)
		return err
	}
	return nil
}

// Backfill brings the catalog from its last contiguous verified tape step to
// targetSequence/targetHead using the host canonical replay page and the
// verified opaque lookup. Explicit diagnostic and test calls use this path;
// the production runtime uses the catch-up worker.
func (h *historyArchiveRuntime) Backfill(ctx context.Context, computerID string, targetSequence uint64, targetHead string) error {
	if h == nil {
		return errors.New("autoputer: history archive is not configured")
	}
	h.opMu.RLock()
	defer h.opMu.RUnlock()
	h.mu.Lock()
	catalog, recorder, client, paused, closed := h.Catalog, h.Recorder, h.client, h.paused, h.closed
	h.mu.Unlock()
	if closed || paused || catalog == nil || recorder == nil || client == nil {
		return errors.New("autoputer: history archive is not configured")
	}
	return historyread.BackfillProjectionHistory(ctx, catalog, recorder, computerID, client, targetSequence, targetHead)
}

// PauseForRematerialize unbinds the store notifier, quiesces any in-flight
// backfill, stops and joins the catch-up worker, closes the active reader, and
// closes the guest catalog handle so RematerializeFromTape never renames
// history-catalog.db under a live handle.
func (h *historyArchiveRuntime) PauseForRematerialize(computerID string) error {
	if h == nil {
		return errors.New("autoputer: history archive is not configured")
	}
	computerID = strings.TrimSpace(computerID)
	if computerID == "" || computerID != h.computerID {
		return errors.New("autoputer: history archive computer mismatch")
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return errors.New("autoputer: history archive is closed")
	}
	if h.closeFailed != nil {
		err := h.closeFailed
		h.mu.Unlock()
		return fmt.Errorf("autoputer: prior history archive close failed; refusing live-handle rename: %w", err)
	}
	if h.paused {
		h.mu.Unlock()
		return errors.New("autoputer: history archive is already paused")
	}
	h.paused = true
	h.mu.Unlock()

	// Wait for any in-flight explicit Backfill to finish before closing handles.
	h.opMu.Lock()
	h.opMu.Unlock()

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return errors.New("autoputer: history archive is closed")
	}
	worker, reader, catalog, db := h.Worker, h.Reader, h.Catalog, h.db
	h.Worker, h.Reader, h.Catalog, h.Recorder = nil, nil, nil, nil
	if db != nil {
		db.SetProjectionHistoryNotifier(nil)
	}
	var errs []error
	if worker != nil {
		if err := worker.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if reader != nil {
		reader.Close(fmt.Errorf("%w: history archive paused for rematerialize", historycatalog.ErrUnavailable))
	}
	if catalog != nil {
		if err := catalog.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		h.paused = false
		h.closeFailed = err
		h.refusal = historyread.NewRefusingHistoryReader(err)
		return err
	}
	return nil
}

// FailRematerialize ends a paused rematerialize window in a fail-closed state
// when store rollback or projection rebind failed and ResumeAfterRollback /
// ReopenAfterRematerialize cannot safely run.
func (h *historyArchiveRuntime) FailRematerialize(computerID string, cause error) agentcore.RunHistoryReader {
	if h == nil {
		return historyread.NewRefusingHistoryReader(cause)
	}
	computerID = strings.TrimSpace(computerID)
	if computerID == "" || computerID != h.computerID {
		return historyread.NewRefusingHistoryReader(cause)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.paused = false
	h.refusal = historyread.NewRefusingHistoryReader(cause)
	return h.refusal
}

// ResumeAfterRollback restores the original guest catalog and catch-up worker
// after a failed RematerializeFromTape rolled back before committing the flip.
// If the archive was already in a startup-refused state, the refusal is
// preserved intact without opening the damaged catalog.
func (h *historyArchiveRuntime) ResumeAfterRollback(computerID string) (agentcore.RunHistoryReader, error) {
	if h == nil {
		return nil, errors.New("autoputer: history archive is not configured")
	}
	computerID = strings.TrimSpace(computerID)
	if computerID == "" || computerID != h.computerID {
		return nil, errors.New("autoputer: history archive computer mismatch")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		h.paused = false
		err := errors.New("autoputer: history archive is closed")
		return historyread.NewRefusingHistoryReader(err), err
	}
	if h.closeFailed != nil {
		h.paused = false
		return h.refusal, h.closeFailed
	}
	if !h.paused {
		return nil, errors.New("autoputer: history archive is not paused")
	}
	if h.refusal != nil {
		h.paused = false
		return h.refusal, nil
	}
	catalog, recorder, reader, worker, err := buildHistoryArchiveComponents(h.catalogPath, h.computerID, h.db, h.client, h.cipher, h.keys)
	if err != nil {
		h.refusal = historyread.NewRefusingHistoryReader(err)
		h.paused = false
		return h.refusal, err
	}
	h.Catalog, h.Recorder, h.Reader, h.Worker = catalog, recorder, reader, worker
	if h.db != nil {
		h.db.SetProjectionHistoryNotifier(worker)
	}
	h.paused = false
	if h.started {
		runCtx := h.runCtx
		if runCtx == nil {
			runCtx = context.Background()
		}
		if err := worker.Start(runCtx); err != nil {
			h.failStartLocked(err)
			return h.refusal, err
		}
	}
	return reader, nil
}

// ReopenAfterRematerialize opens a brand-new guest catalog for the newly
// rematerialized store after the prior history-catalog.db (+ WAL/SHM/journal)
// has been quarantined, rebinds the store notifier, and restarts the catch-up
// worker on the long-lived process context if previously started.
func (h *historyArchiveRuntime) ReopenAfterRematerialize(computerID string) (agentcore.RunHistoryReader, error) {
	if h == nil {
		return nil, errors.New("autoputer: history archive is not configured")
	}
	computerID = strings.TrimSpace(computerID)
	if computerID == "" || computerID != h.computerID {
		return nil, errors.New("autoputer: history archive computer mismatch")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		h.paused = false
		err := errors.New("autoputer: history archive is closed")
		return historyread.NewRefusingHistoryReader(err), err
	}
	if h.closeFailed != nil {
		h.paused = false
		return h.refusal, h.closeFailed
	}
	if !h.paused {
		return nil, errors.New("autoputer: history archive is not paused")
	}
	// Never open a leftover or stale/divergent catalog after a committed flip.
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		path := h.catalogPath + suffix
		if _, err := os.Lstat(path); err == nil {
			conflictErr := fmt.Errorf("%w: prior history catalog file %s survived quarantine", historycatalog.ErrConflict, path)
			h.refusal = historyread.NewRefusingHistoryReader(conflictErr)
			h.paused = false
			return h.refusal, conflictErr
		} else if !errors.Is(err, os.ErrNotExist) {
			h.refusal = historyread.NewRefusingHistoryReader(err)
			h.paused = false
			return h.refusal, err
		}
	}
	catalog, recorder, reader, worker, err := buildHistoryArchiveComponents(h.catalogPath, h.computerID, h.db, h.client, h.cipher, h.keys)
	if err != nil {
		h.refusal = historyread.NewRefusingHistoryReader(err)
		h.paused = false
		return h.refusal, err
	}
	h.refusal = nil
	h.Catalog, h.Recorder, h.Reader, h.Worker = catalog, recorder, reader, worker
	if h.db != nil {
		h.db.SetProjectionHistoryNotifier(worker)
	}
	h.paused = false
	if h.started {
		runCtx := h.runCtx
		if runCtx == nil {
			runCtx = context.Background()
		}
		if err := worker.Start(runCtx); err != nil {
			h.failStartLocked(err)
			return h.refusal, err
		}
	}
	return reader, nil
}

// Close cancels and joins the catch-up worker, closes the active reader, and
// closes the guest catalog it writes. Safe to call multiple times or after
// RematerializeFromTape replaced the underlying worker and catalog.
func (h *historyArchiveRuntime) Close() error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	h.closed = true
	h.started = false
	h.paused = false
	h.runCtx = nil
	h.mu.Unlock()

	h.opMu.Lock()
	h.opMu.Unlock()

	h.mu.Lock()
	defer h.mu.Unlock()
	worker, reader, catalog, db := h.Worker, h.Reader, h.Catalog, h.db
	h.Worker, h.Reader, h.Catalog, h.Recorder = nil, nil, nil, nil
	if db != nil {
		db.SetProjectionHistoryNotifier(nil)
	}
	var errs []error
	if worker != nil {
		if err := worker.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if reader != nil {
		reader.Close(fmt.Errorf("%w: history archive closed", historycatalog.ErrUnavailable))
	}
	if catalog != nil {
		if err := catalog.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
