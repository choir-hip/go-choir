package autoputer

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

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
	return filepath.Join(filepath.Dir(store.StateDBPath(storePath)), "history-catalog.db")
}

// historyArchiveRuntime is the production guest history integration built by
// Run before replay and installed on the store and runtime. Canonical store
// writes only coalesce a wake into the one catch-up worker; the worker owns
// the verified opaque lookups and advances the durable catalog cursor off the
// write and startup paths. The runtime route reads through the real
// RunHistoryReader, whose only host dependency is the authorized opaque HTTP
// lookup.
type historyArchiveRuntime struct {
	Catalog    *historycatalog.Catalog
	Recorder   *historyread.ProjectionRecorder
	Reader     *historyread.RunHistoryReader
	Worker     *historyread.CatchUpWorker
	client     *computerevent.HTTPClient
	computerID string
	db         *store.Store
}

func openHistoryArchive(catalogPath string, computerID string, db *store.Store, eventClient *computerevent.HTTPClient, cipher *computerevent.PrivateArtifactCipher, keys computerevent.KeyResolver) (*historyArchiveRuntime, error) {
	catalogPath = strings.TrimSpace(catalogPath)
	computerID = strings.TrimSpace(computerID)
	if catalogPath == "" || db == nil || eventClient == nil || cipher == nil || keys == nil || computerID == "" {
		return nil, errors.New("autoputer: history archive needs catalog path, computer, store, event client, cipher and keys")
	}
	catalog, err := historycatalog.Open(catalogPath)
	if err != nil {
		return nil, err
	}
	lookup, err := historyread.NewHTTPHostLookup(eventClient)
	if err != nil {
		_ = catalog.Close()
		return nil, err
	}
	recorder, err := historyread.NewProjectionRecorder(catalog, lookup, cipher, keys, computerID)
	if err != nil {
		_ = catalog.Close()
		return nil, err
	}
	reader, err := historyread.NewRunHistoryReader(catalog, lookup, cipher, keys)
	if err != nil {
		_ = catalog.Close()
		return nil, err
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
		return nil, err
	}
	db.SetProjectionHistoryNotifier(worker)
	return &historyArchiveRuntime{
		Catalog: catalog, Recorder: recorder, Reader: reader.WithWorker(worker), Worker: worker,
		client: eventClient, computerID: computerID, db: db,
	}, nil
}

// historyArchiveStartupOption opens the guest history catalog and returns the
// runtime option that installs it. If the catalog cannot be opened safely
// (damage, mutation, unsupported state), it returns a refusing reader instead
// of nil: only incomplete coverage may fall back to the hot store, so a
// damaged catalog must make archive-backed historical reads visibly refuse
// while canonical guest writes and boot remain available.
func historyArchiveStartupOption(catalogPath, computerID string, db *store.Store, eventClient *computerevent.HTTPClient, cipher *computerevent.PrivateArtifactCipher, keys computerevent.KeyResolver) (*historyArchiveRuntime, agentcore.RuntimeOption, error) {
	archive, err := openHistoryArchive(catalogPath, computerID, db, eventClient, cipher, keys)
	if err != nil {
		return nil, agentcore.WithRunHistoryReader(historyread.NewRefusingHistoryReader(err)), err
	}
	return archive, archive.RuntimeOption(), nil
}

// RuntimeOption installs the real archive-backed reader in runtime
// construction.
func (h *historyArchiveRuntime) RuntimeOption() agentcore.RuntimeOption {
	return agentcore.WithRunHistoryReader(h.Reader)
}

// Start launches the one catch-up worker asynchronously. It performs no
// network I/O and returns without waiting for any backlog to be consumed.
func (h *historyArchiveRuntime) Start(ctx context.Context, computerID string) error {
	if h == nil || h.Worker == nil {
		return errors.New("autoputer: history archive is not configured")
	}
	computerID = strings.TrimSpace(computerID)
	if computerID != "" && computerID != h.computerID {
		return errors.New("autoputer: history archive computer mismatch")
	}
	return h.Worker.Start(ctx)
}

// Backfill brings the catalog from its last contiguous verified tape step to
// targetSequence/targetHead using the host canonical replay page and the
// verified opaque lookup. Explicit diagnostic and test calls use this path;
// the production runtime uses the catch-up worker.
func (h *historyArchiveRuntime) Backfill(ctx context.Context, computerID string, targetSequence uint64, targetHead string) error {
	if h == nil || h.Catalog == nil || h.Recorder == nil || h.client == nil {
		return errors.New("autoputer: history archive is not configured")
	}
	return historyread.BackfillProjectionHistory(ctx, h.Catalog, h.Recorder, computerID, h.client, targetSequence, targetHead)
}

// Close cancels and joins the catch-up worker before closing the guest
// catalog it writes.
func (h *historyArchiveRuntime) Close() error {
	if h == nil {
		return nil
	}
	var workerErr error
	if h.Worker != nil {
		workerErr = h.Worker.Close()
	}
	if h.db != nil {
		h.db.SetProjectionHistoryNotifier(nil)
	}
	var closeErr error
	if h.Catalog != nil {
		closeErr = h.Catalog.Close()
	}
	if workerErr != nil {
		return workerErr
	}
	return closeErr
}
