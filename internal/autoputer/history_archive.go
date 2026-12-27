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
// Run before replay and installed on the store and runtime. The store's
// projection apply calls the recorder for every finalized event (live and
// replay); the runtime route reads through the real RunHistoryReader, whose
// only host dependency is the authorized opaque HTTP lookup.
type historyArchiveRuntime struct {
	Catalog  *historycatalog.Catalog
	Recorder *historyread.ProjectionRecorder
	Reader   *historyread.RunHistoryReader
	client   *computerevent.HTTPClient
}

func openHistoryArchive(catalogPath string, computerID string, db *store.Store, eventClient *computerevent.HTTPClient, cipher *computerevent.PrivateArtifactCipher, keys computerevent.KeyResolver) (*historyArchiveRuntime, error) {
	catalogPath = strings.TrimSpace(catalogPath)
	if catalogPath == "" || db == nil || eventClient == nil || cipher == nil || keys == nil || strings.TrimSpace(computerID) == "" {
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
	db.SetProjectionHistoryRecorder(recorder)
	return &historyArchiveRuntime{
		Catalog: catalog, Recorder: recorder, Reader: reader, client: eventClient,
	}, nil
}

// RuntimeOption installs the real archive-backed reader in runtime
// construction.
func (h *historyArchiveRuntime) RuntimeOption() agentcore.RuntimeOption {
	return agentcore.WithRunHistoryReader(h.Reader)
}

// Backfill brings the catalog from its last contiguous verified tape step to
// targetSequence/targetHead using the host canonical replay page and the
// verified opaque lookup.
func (h *historyArchiveRuntime) Backfill(ctx context.Context, computerID string, targetSequence uint64, targetHead string) error {
	if h == nil || h.Catalog == nil || h.Recorder == nil || h.client == nil {
		return errors.New("autoputer: history archive is not configured")
	}
	return historyread.BackfillProjectionHistory(ctx, h.Catalog, h.Recorder, computerID, h.client, targetSequence, targetHead)
}

func (h *historyArchiveRuntime) Close() error {
	if h == nil || h.Catalog == nil {
		return nil
	}
	return h.Catalog.Close()
}
