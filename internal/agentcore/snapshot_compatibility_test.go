package agentcore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/snapshot"
	"github.com/yusefmosiah/go-choir/internal/storeschema"
	"github.com/yusefmosiah/go-choir/internal/versionfence"
)

// Failure list, written before the implementation:
//   - staged restore (RematerializeFromTape) accepts a snapshot captured at a
//     future source floor or with incompatible store markers and flips the
//     live store before refusing;
//   - the live open store must stay open and byte-unchanged after a refused
//     staged restore.

func agentcoreCompatHash(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func agentcoreCompatWorkspace(t *testing.T, workspace string) map[string]string {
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
		out[e.Name()] = agentcoreCompatHash(t, filepath.Join(workspace, e.Name()))
	}
	return out
}

func TestRematerializeRefusesFutureFloorSnapshotLeavingLiveStoreUntouched(t *testing.T) {
	ctx := context.Background()
	const computerID = "computer-staged-floor"
	rt, fake, checkpoint, _ := rematerializeSeededWithFrontend(t, computerID)
	rec := fake.record
	rec.StoreFloor = storeschema.ReaderEpoch() + 1
	plaintext, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	envelope, _, err := rt.privateArtifactCipher.Encrypt(ctx, computerID, fake.snapshotEventID, snapshot.RecordMediaType, "private", plaintext)
	if err != nil {
		t.Fatal(err)
	}
	digest := computerevent.DigestBytes(envelope)
	fake.mu.Lock()
	fake.record = rec
	fake.snapshotDigest = digest
	fake.payloads = map[string][]byte{digest: envelope}
	fake.mu.Unlock()

	if rt.store == nil {
		t.Fatal("test premise: live store is closed")
	}
	stateBefore := agentcoreCompatHash(t, rt.store.StatePath())
	workspaceBefore := agentcoreCompatWorkspace(t, rt.store.TexturePath())

	_, err = rt.RematerializeFromTape(ctx, computerID, checkpoint)
	if err == nil || !errors.Is(err, versionfence.ErrStoreEpoch) {
		t.Fatalf("future-floor staged restore = %v, want ErrStoreEpoch refusal", err)
	}
	if rt.store == nil {
		t.Fatal("refused staged restore closed the original realization")
	}
	if got := agentcoreCompatHash(t, rt.store.StatePath()); got != stateBefore {
		t.Fatal("refused staged restore changed the live state file")
	}
	gotWorkspace := agentcoreCompatWorkspace(t, rt.store.TexturePath())
	if len(gotWorkspace) != len(workspaceBefore) {
		t.Fatalf("refused staged restore changed workspace files: got %v want %v", gotWorkspace, workspaceBefore)
	}
	for k, v := range workspaceBefore {
		if gotWorkspace[k] != v {
			t.Fatalf("refused staged restore changed workspace file %s", k)
		}
	}
	if _, err := rt.store.Head(ctx, computerID); err != nil {
		t.Fatalf("live store unusable after refused staged restore: %v", err)
	}
}

func TestRematerializeCarriesCapturedMinimumIntoRestoredWorkspace(t *testing.T) {
	ctx := context.Background()
	const computerID = "computer-staged-shared-floor"
	rt, fake, checkpoint, _ := rematerializeSeededWithFrontend(t, computerID)
	rec := fake.record
	rec.StoreFloor = storeschema.SharedReaderEpoch
	plaintext, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	envelope, _, err := rt.privateArtifactCipher.Encrypt(ctx, computerID, fake.snapshotEventID, snapshot.RecordMediaType, "private", plaintext)
	if err != nil {
		t.Fatal(err)
	}
	digest := computerevent.DigestBytes(envelope)
	fake.mu.Lock()
	fake.record = rec
	fake.snapshotDigest = digest
	fake.payloads = map[string][]byte{digest: envelope}
	fake.mu.Unlock()

	if _, err := rt.RematerializeFromTape(ctx, computerID, checkpoint); err != nil {
		t.Fatalf("staged restore carrying shared-reader capture refused: %v", err)
	}
	floor, found, err := storeschema.ReadFloor(filepath.Join(rt.store.TexturePath(), storeschema.FloorFile))
	if err != nil || !found || floor.Version != storeschema.SharedReaderEpoch {
		t.Fatalf("restored workspace floor = %+v found=%v err=%v, want %d", floor, found, err, storeschema.SharedReaderEpoch)
	}
	if err := storeschema.CheckFloorForEpoch(rt.store.TexturePath(), storeschema.Version); err == nil {
		t.Fatal("old epoch-7 reader would open the restored workspace")
	}
}
