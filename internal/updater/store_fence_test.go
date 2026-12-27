package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	choirstore "github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/storeschema"
)

// Failure list, written before the implementation:
//   - Apply accepts a real store carrying an unknown/empty content-sharing
//     marker, future/missing schema marker or future floor and stages the
//     release before any refusal;
//   - restorePrior swaps current back and restarts the guest without checking
//     real store markers/floor;
//   - the positive controls (real current store, real store with an older
//     writer receipt) must still apply.

type updaterFenceProber struct {
	failDigest string
	mutate     func() error
	called     bool
}

func (p *updaterFenceProber) Probe(_ context.Context, digest string, _ ReleaseManifest) ([]string, error) {
	if digest == p.failDigest {
		p.called = true
		if p.mutate != nil {
			if err := p.mutate(); err != nil {
				return nil, err
			}
		}
		return nil, errors.New("probe failed after store mutation")
	}
	return []string{hex.EncodeToString(make([]byte, 32))}, nil
}

type updaterFenceRig struct {
	engine    *Updater
	service   *fakeServiceManager
	prober    *updaterFenceProber
	root      string
	statePath string
	workspace string
	schema    string
}

func newUpdaterFenceRig(t *testing.T) updaterFenceRig {
	t.Helper()
	storeRoot := t.TempDir()
	storePath := filepath.Join(storeRoot, "state")
	s, err := choirstore.OpenFresh(storePath)
	if err != nil {
		t.Fatalf("open real store fixture: %v", err)
	}
	if _, err := s.DB().Exec(`CREATE TABLE fence_sentinel (id INTEGER PRIMARY KEY, note TEXT); INSERT INTO fence_sentinel (id, note) VALUES (1, 'kept')`); err != nil {
		_ = s.Close()
		t.Fatal(err)
	}
	statePath, workspace := s.StatePath(), s.TexturePath()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "updater")
	t.Cleanup(func() { makeTreeWritable(root) })
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	service := &fakeServiceManager{}
	prober := &updaterFenceProber{}
	engine, err := New(root, "computer-test", "realization-test", service, prober, testReceiptSigner{key: computerevent.SigningKey{
		SignerRef: computerevent.SignerRef{SignerDomain: "guest-core", KeyID: "updater-test"}, PrivateKey: privateKey,
	}})
	if err != nil {
		t.Fatal(err)
	}
	schema := filepath.Join(workspace, storeschema.File)
	engine.WithStoreSchemaPath(schema)
	return updaterFenceRig{engine: engine, service: service, prober: prober, root: root, statePath: statePath, workspace: workspace, schema: schema}
}

func (r updaterFenceRig) release(t *testing.T, op string, epoch uint64) ApplyRequest {
	t.Helper()
	request := updaterRequestFixture(t, r.root, "computer-test", "realization-test", op, "idem-"+op, "release "+op)
	if epoch != 0 {
		request.Manifest.StoreSchemaVersion = epoch
		request.Manifest.MinStoreSchemaVersion = 1
		if err := refinalizeRequest(&request); err != nil {
			t.Fatal(err)
		}
	}
	return request
}

func updaterFenceFileHash(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func updaterFenceWorkspaceHashes(t *testing.T, workspace string) map[string]string {
	t.Helper()
	out := map[string]string{}
	entries, err := os.ReadDir(workspace)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		out[e.Name()] = updaterFenceFileHash(t, filepath.Join(workspace, e.Name()))
	}
	return out
}

func updaterFenceMutateState(t *testing.T, statePath string, queries ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+statePath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode=DELETE`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			_ = db.Close()
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		_ = os.Remove(statePath + suffix)
	}
}

func updaterFenceWriteReceipt(t *testing.T, workspace string, version uint64) {
	t.Helper()
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(storeschema.Receipt{Schema: storeschema.Name, Version: version})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, storeschema.File), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUpdaterApplyRefusesIncompatibleRealStoreBeforeMutation(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, statePath, workspace string)
	}{
		{"future store schema", func(t *testing.T, statePath, _ string) {
			updaterFenceMutateState(t, statePath, `UPDATE store_meta SET value = '3' WHERE key = 'schema_version'`)
		}},
		{"missing schema marker", func(t *testing.T, statePath, _ string) {
			updaterFenceMutateState(t, statePath, `DELETE FROM store_meta WHERE key = 'schema_version'`)
		}},
		{"unknown content marker", func(t *testing.T, statePath, _ string) {
			updaterFenceMutateState(t, statePath, `INSERT INTO store_meta (key, value) VALUES ('content_sharing', 'texture_revision_manifests_v2')`)
		}},
		{"empty content marker", func(t *testing.T, statePath, _ string) {
			updaterFenceMutateState(t, statePath, `INSERT INTO store_meta (key, value) VALUES ('content_sharing', '')`)
		}},
		{"future writer receipt", func(t *testing.T, _, workspace string) {
			updaterFenceWriteReceipt(t, workspace, storeschema.ReaderEpoch()+1)
		}},
		{"malformed writer receipt", func(t *testing.T, _, workspace string) {
			if err := os.WriteFile(filepath.Join(workspace, storeschema.File), []byte("{not json"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"future floor", func(t *testing.T, _, workspace string) {
			if err := storeschema.WriteFloor(workspace, storeschema.ReaderEpoch()+1, "a later binary"); err != nil {
				t.Fatal(err)
			}
		}},
		{"malformed floor", func(t *testing.T, _, workspace string) {
			if err := os.WriteFile(filepath.Join(workspace, storeschema.FloorFile), []byte("{not json"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newUpdaterFenceRig(t)
			initial := rig.release(t, "initial", storeschema.Version)
			result, err := rig.engine.Apply(context.Background(), initial)
			if err != nil || result.Outcome != "applied" {
				t.Fatalf("initial real-store apply = %+v err=%v", result, err)
			}
			restarts := rig.service.restarts
			tc.mutate(t, rig.statePath, rig.workspace)
			stateBefore := updaterFenceFileHash(t, rig.statePath)
			workspaceBefore := updaterFenceWorkspaceHashes(t, rig.workspace)
			next := rig.release(t, "next-"+t.Name(), storeschema.Version)
			result, err = rig.engine.Apply(context.Background(), next)
			if err == nil || result.Outcome != "refused" {
				t.Fatalf("incompatible apply = %+v err=%v, want pre-mutation refusal", result, err)
			}
			if got, _, currentErr := rig.engine.currentRelease(); currentErr != nil || got != initial.Manifest.ContentDigest {
				t.Fatalf("current after refused apply = %q err=%v, want %q", got, currentErr, initial.Manifest.ContentDigest)
			}
			if _, statErr := os.Lstat(filepath.Join(rig.root, "releases", next.Manifest.ContentDigest)); !os.IsNotExist(statErr) {
				t.Fatal("refused apply staged the incompatible release")
			}
			if rig.service.restarts != restarts {
				t.Fatalf("refused apply restarted the guest: %d -> %d", restarts, rig.service.restarts)
			}
			if got := updaterFenceFileHash(t, rig.statePath); got != stateBefore {
				t.Fatal("refused apply changed the real store state file")
			}
			gotWorkspace := updaterFenceWorkspaceHashes(t, rig.workspace)
			if len(gotWorkspace) != len(workspaceBefore) {
				t.Fatalf("refused apply changed workspace files: got %v want %v", gotWorkspace, workspaceBefore)
			}
			for k, v := range workspaceBefore {
				if gotWorkspace[k] != v {
					t.Fatalf("refused apply changed workspace file %s", k)
				}
			}
		})
	}
}

func TestUpdaterRestorePriorRefusesIncompatibleStoreBeforeSwapOrRestart(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(t *testing.T, statePath, workspace string) error
		want   string
	}{
		{"unknown content marker", func(t *testing.T, statePath, _ string) error {
			updaterFenceMutateState(t, statePath, `INSERT INTO store_meta (key, value) VALUES ('content_sharing', 'texture_revision_manifests_v2')`)
			return nil
		}, "content"},
		{"future store schema", func(t *testing.T, statePath, _ string) error {
			updaterFenceMutateState(t, statePath, `UPDATE store_meta SET value = '3' WHERE key = 'schema_version'`)
			return nil
		}, "schema"},
		{"future floor", func(t *testing.T, _, workspace string) error {
			return storeschema.WriteFloor(workspace, storeschema.ReaderEpoch()+1, "a later binary")
		}, "floor"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newUpdaterFenceRig(t)
			prior := rig.release(t, "prior", storeschema.Version)
			if result, err := rig.engine.Apply(context.Background(), prior); err != nil || result.Outcome != "applied" {
				t.Fatalf("apply prior = %+v err=%v", result, err)
			}
			next := rig.release(t, "broken-"+t.Name(), storeschema.Version)
			rig.prober.failDigest = next.Manifest.ContentDigest
			rig.prober.mutate = func() error { return tc.mutate(t, rig.statePath, rig.workspace) }
			result, err := rig.engine.Apply(context.Background(), next)
			if !rig.prober.called {
				t.Fatal("probe did not run to inject the incompatible store")
			}
			if err == nil || result.Outcome != "failed" || result.RecoveryReceipt != nil {
				t.Fatalf("incompatible recovery = %+v err=%v, want failed without recovery receipt", result, err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("recovery refusal %q does not name %q", err, tc.want)
			}
			if got, _, currentErr := rig.engine.currentRelease(); currentErr != nil || got != next.Manifest.ContentDigest {
				t.Fatalf("current after refused recovery = %q err=%v; want failed release kept %q", got, currentErr, next.Manifest.ContentDigest)
			}
			if rig.service.recoveries != 0 {
				t.Fatalf("refused recovery restarted the guest %d times", rig.service.recoveries)
			}
		})
	}
}

func TestUpdaterAcceptsRealStoreWithOlderWriterReceiptAndCurrentStore(t *testing.T) {
	rig := newUpdaterFenceRig(t)
	updaterFenceWriteReceipt(t, rig.workspace, storeschema.Version-1)
	request := rig.release(t, "legacy-receipt", storeschema.Version)
	result, err := rig.engine.Apply(context.Background(), request)
	if err != nil || result.Outcome != "applied" {
		t.Fatalf("apply on real store with safe older receipt = %+v err=%v", result, err)
	}
	if receipt, found, rerr := storeschema.Read(rig.schema); rerr != nil || !found || receipt.Version != storeschema.Version-1 {
		t.Fatalf("updater unexpectedly rewrote receipt: %+v found=%v err=%v", receipt, found, rerr)
	}
	current := rig.release(t, "current-receipt", storeschema.Version)
	result, err = rig.engine.Apply(context.Background(), current)
	if err != nil || result.Outcome != "applied" {
		t.Fatalf("apply on real current store = %+v err=%v", result, err)
	}
}

func TestUpdaterGuardsPermanentSharedReaderFloorAndPreservesInlineDowngrade(t *testing.T) {
	ctx := context.Background()
	rig := newUpdaterFenceRig(t)
	initial := rig.release(t, "shared-reader", storeschema.ReaderEpoch())
	if result, err := rig.engine.Apply(ctx, initial); err != nil || result.Outcome != "applied" {
		t.Fatalf("initial shared-reader release apply = %+v err=%v", result, err)
	}
	// A shared store raises its floor to the permanent shared-reader epoch.
	if err := storeschema.WriteFloor(rig.workspace, storeschema.SharedReaderEpoch, "shared Texture content manifests"); err != nil {
		t.Fatal(err)
	}
	stateBefore := updaterFenceFileHash(t, rig.statePath)
	workspaceBefore := updaterFenceWorkspaceHashes(t, rig.workspace)
	old := rig.release(t, "old-epoch-release", storeschema.Version)
	result, err := rig.engine.Apply(ctx, old)
	if err == nil || result.Outcome != "refused" || !strings.Contains(err.Error(), "below the guest store floor") {
		t.Fatalf("old release on shared floor = %+v err=%v, want store floor refusal", result, err)
	}
	if _, statErr := os.Lstat(filepath.Join(rig.root, "releases", old.Manifest.ContentDigest)); !os.IsNotExist(statErr) {
		t.Fatal("old release was staged on a shared floor")
	}
	if got := updaterFenceFileHash(t, rig.statePath); got != stateBefore {
		t.Fatal("old release refusal changed the shared state file")
	}
	if got := updaterFenceWorkspaceHashes(t, rig.workspace); len(got) != len(workspaceBefore) {
		t.Fatalf("old release refusal changed workspace files: %v want %v", got, workspaceBefore)
	}
	if _, err := os.Stat(filepath.Join(rig.root, "releases", initial.Manifest.ContentDigest)); err != nil {
		t.Fatalf("initial release missing after refusal: %v", err)
	}
	newRelease := rig.release(t, "current-shared-reader", storeschema.ReaderEpoch())
	if result, err := rig.engine.Apply(ctx, newRelease); err != nil || result.Outcome != "applied" {
		t.Fatalf("shared-reader release on shared floor = %+v err=%v", result, err)
	}

	// restorePrior refuses an old prior release on the shared floor before swap or restart.
	priorRig := newUpdaterFenceRig(t)
	priorOld := priorRig.release(t, "old-prior", storeschema.Version)
	if result, err := priorRig.engine.Apply(ctx, priorOld); err != nil || result.Outcome != "applied" {
		t.Fatalf("old prior inline apply = %+v err=%v", result, err)
	}
	broken := priorRig.release(t, "new-failing", storeschema.ReaderEpoch())
	priorRig.prober.failDigest = broken.Manifest.ContentDigest
	priorRig.prober.mutate = func() error {
		return storeschema.WriteFloor(priorRig.workspace, storeschema.SharedReaderEpoch, "shared Texture content manifests")
	}
	result, err = priorRig.engine.Apply(ctx, broken)
	if !priorRig.prober.called || err == nil || result.Outcome != "failed" || result.RecoveryReceipt != nil {
		t.Fatalf("old-prior recovery on shared floor = %+v err=%v", result, err)
	}
	if !strings.Contains(err.Error(), "below the guest store floor") {
		t.Fatalf("restorePrior refusal = %v, want store floor refusal", err)
	}
	if got, _, curErr := priorRig.engine.currentRelease(); curErr != nil || got != broken.Manifest.ContentDigest {
		t.Fatalf("current after refused recovery = %q err=%v, want failed release kept %q", got, curErr, broken.Manifest.ContentDigest)
	}
	if priorRig.service.recoveries != 0 {
		t.Fatalf("refused recovery restarted guest %d times", priorRig.service.recoveries)
	}

	// Normal inline downgrade: receipt stays epoch 7, old release still applies.
	inline := newUpdaterFenceRig(t)
	inlineOld := inline.release(t, "inline-old", storeschema.Version)
	if result, err := inline.engine.Apply(ctx, inlineOld); err != nil || result.Outcome != "applied" {
		t.Fatalf("inline old release apply = %+v err=%v", result, err)
	}
	inlineNew := inline.release(t, "inline-new", storeschema.ReaderEpoch())
	if result, err := inline.engine.Apply(ctx, inlineNew); err != nil || result.Outcome != "applied" {
		t.Fatalf("inline new release apply = %+v err=%v", result, err)
	}
	if receipt, found, rerr := storeschema.Read(inline.schema); rerr != nil || !found || receipt.Version != storeschema.Version {
		t.Fatalf("inline receipt = %+v found=%v err=%v, want %d", receipt, found, rerr, storeschema.Version)
	}
	inlineRollback := inline.release(t, "inline-rollback-old", storeschema.Version)
	if result, err := inline.engine.Apply(ctx, inlineRollback); err != nil || result.Outcome != "applied" {
		t.Fatalf("inline downgrade to epoch-%d release = %+v err=%v", storeschema.Version, result, err)
	}
}
