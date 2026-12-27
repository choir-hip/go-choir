package autoputer

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/recoveryplan"
	"github.com/yusefmosiah/go-choir/internal/snapshot"
	choirstore "github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/storeschema"
)

// Failure list, written before the implementation:
//   - boot snapshot restore accepts a snapshot whose state file has an
//     unknown/future schema marker, unknown/empty content-sharing marker or
//     missing schema marker, and replaces the live store before noticing;
//   - boot restore does not refuse before mutation when the live workspace
//     floor is above the reader or a snapshot is captured at a future floor;
//   - a refused snapshot head/identity check does not leave the live store
//     file and sidecar bytes untouched;
//   - current snapshot-plus-tail restore must remain positive.

func snapshotCompatHash(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func snapshotCompatWorkspace(t *testing.T, workspace string) map[string]string {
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
		raw, err := os.ReadFile(filepath.Join(workspace, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		out[e.Name()] = hex.EncodeToString(sum[:])
	}
	return out
}

func snapshotCompatLive(t *testing.T, storePath string) (*choirstore.Store, string, map[string]string) {
	t.Helper()
	live, err := choirstore.Open(storePath)
	if err != nil {
		t.Fatal(err)
	}
	stateBefore := snapshotCompatHash(t, live.StatePath())
	workspaceBefore := snapshotCompatWorkspace(t, live.TexturePath())
	return live, stateBefore, workspaceBefore
}

func TestMaterializeBootRestoreRefusesIncompatibleSnapshotBeforeMutation(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*choirstore.Store) error
		want   string
	}{
		{"future store schema", func(s *choirstore.Store) error {
			_, err := s.DB().Exec(`UPDATE store_meta SET value = '3' WHERE key = 'schema_version'`)
			return err
		}, "schema"},
		{"missing schema marker", func(s *choirstore.Store) error {
			_, err := s.DB().Exec(`DELETE FROM store_meta WHERE key = 'schema_version'`)
			return err
		}, "schema_version"},
		{"unknown content sharing marker", func(s *choirstore.Store) error {
			_, err := s.DB().Exec(`INSERT INTO store_meta (key, value) VALUES ('content_sharing', 'texture_revision_manifests_v2')`)
			return err
		}, "content"},
		{"empty content sharing marker", func(s *choirstore.Store) error {
			_, err := s.DB().Exec(`INSERT INTO store_meta (key, value) VALUES ('content_sharing', '')`)
			return err
		}, "content_sharing"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const computerID = "computer-restore"
			source := snapshotSourceStore(t, `CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT); INSERT INTO notes VALUES (1, 'kept')`)
			platform := newBootServer(&computerevent.Head{ComputerID: computerID, Sequence: 12, CanonicalEventHead: strings.Repeat("c", 64)})
			server := httptest.NewServer(platform)
			defer server.Close()
			keyPath := writePrivacyKey(t, computerID)
			cipher, err := computerevent.LoadGuestPrivateArtifactCipher(keyPath, computerID, false)
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("CHOIR_PRIVACY_KEY_FILE", keyPath)
			if err := tc.mutate(source); err != nil {
				t.Fatal(err)
			}
			if _, err := snapshot.TakeSnapshot(context.Background(), snapshot.Config{
				ComputerID: computerID, DB: source.ReadDB(),
				Head: func(ctx context.Context, tx *sql.Tx) (*computerevent.Head, error) {
					return source.HeadTx(ctx, tx, computerID)
				},
				Cipher:   cipher,
				Chunks:   snapshot.HTTPChunks{BaseURL: server.URL, ComputerID: computerID, Capability: testCapability},
				Appender: &snapshotTape{platform: platform},
			}); err != nil {
				t.Fatal(err)
			}
			storePath := filepath.Join(t.TempDir(), "runtime.db")
			live, stateBefore, workspaceBefore := snapshotCompatLive(t, storePath)
			defer func() { _ = live.Close() }()
			_, materialized, err := materializeProjectionBaseIfNeeded(context.Background(), storePath, computerID, server.URL, testCapability, live)
			if err == nil || materialized {
				t.Fatalf("incompatible snapshot restore materialized=%v err=%v", materialized, err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("refusal %q does not name %q", err, tc.want)
			}
			if got := snapshotCompatHash(t, live.StatePath()); got != stateBefore {
				t.Fatal("refused snapshot restore changed the live state file")
			}
			gotWorkspace := snapshotCompatWorkspace(t, live.TexturePath())
			if len(gotWorkspace) != len(workspaceBefore) {
				t.Fatalf("refused snapshot restore changed workspace files: got %v want %v", gotWorkspace, workspaceBefore)
			}
			for k, v := range workspaceBefore {
				if gotWorkspace[k] != v {
					t.Fatalf("refused snapshot restore changed workspace file %s", k)
				}
			}
		})
	}
}

func TestMaterializeBootRestoreRefusesFutureWorkspaceFloorBeforeMutation(t *testing.T) {
	const computerID = "computer-restore"
	ctx := context.Background()
	source := snapshotSourceStore(t, `CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT); INSERT INTO notes VALUES (1, 'kept')`)
	platform := newBootServer(&computerevent.Head{ComputerID: computerID, Sequence: 12, CanonicalEventHead: strings.Repeat("c", 64)})
	server := httptest.NewServer(platform)
	defer server.Close()
	keyPath := writePrivacyKey(t, computerID)
	cipher, err := computerevent.LoadGuestPrivateArtifactCipher(keyPath, computerID, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHOIR_PRIVACY_KEY_FILE", keyPath)
	if _, err := snapshot.TakeSnapshot(ctx, snapshot.Config{
		ComputerID: computerID, DB: source.ReadDB(),
		Head: func(ctx context.Context, tx *sql.Tx) (*computerevent.Head, error) {
			return source.HeadTx(ctx, tx, computerID)
		},
		Cipher:   cipher,
		Chunks:   snapshot.HTTPChunks{BaseURL: server.URL, ComputerID: computerID, Capability: testCapability},
		Appender: &snapshotTape{platform: platform},
	}); err != nil {
		t.Fatal(err)
	}
	storePath := filepath.Join(t.TempDir(), "runtime.db")
	live, _, _ := snapshotCompatLive(t, storePath)
	defer func() { _ = live.Close() }()
	if err := storeschema.WriteFloor(live.TexturePath(), storeschema.Version+1, "a later binary"); err != nil {
		t.Fatal(err)
	}
	stateBefore := snapshotCompatHash(t, live.StatePath())
	workspaceBefore := snapshotCompatWorkspace(t, live.TexturePath())
	_, materialized, err := materializeProjectionBaseIfNeeded(ctx, storePath, computerID, server.URL, testCapability, live)
	if err == nil || materialized {
		t.Fatalf("future-floor snapshot restore materialized=%v err=%v", materialized, err)
	}
	if !strings.Contains(err.Error(), "floor") {
		t.Fatalf("future-floor refusal %q does not name the floor", err)
	}
	if got := snapshotCompatHash(t, live.StatePath()); got != stateBefore {
		t.Fatal("refused future-floor restore changed the live state file")
	}
	gotWorkspace := snapshotCompatWorkspace(t, live.TexturePath())
	if len(gotWorkspace) != len(workspaceBefore) {
		t.Fatalf("refused future-floor restore changed workspace files: got %v want %v", gotWorkspace, workspaceBefore)
	}
	for k, v := range workspaceBefore {
		if gotWorkspace[k] != v {
			t.Fatalf("refused future-floor restore changed workspace file %s", k)
		}
	}
}

func TestMaterializeBootRestoreRefusesIdentityMismatchLeavingLiveUntouched(t *testing.T) {
	const computerID = "computer-restore"
	ctx := context.Background()
	source := snapshotSourceStore(t, `CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT); INSERT INTO notes VALUES (1, 'kept')`)
	platform := newBootServer(&computerevent.Head{ComputerID: computerID, Sequence: 12, CanonicalEventHead: strings.Repeat("c", 64)})
	server := httptest.NewServer(platform)
	defer server.Close()
	keyPath := writePrivacyKey(t, computerID)
	cipher, err := computerevent.LoadGuestPrivateArtifactCipher(keyPath, computerID, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHOIR_PRIVACY_KEY_FILE", keyPath)
	if _, err := snapshot.TakeSnapshot(ctx, snapshot.Config{
		ComputerID: computerID, DB: source.ReadDB(),
		Head: func(context.Context, *sql.Tx) (*computerevent.Head, error) {
			return &computerevent.Head{ComputerID: computerID, Sequence: 7, CanonicalEventHead: strings.Repeat("d", 64)}, nil
		},
		Cipher:   cipher,
		Chunks:   snapshot.HTTPChunks{BaseURL: server.URL, ComputerID: computerID, Capability: testCapability},
		Appender: &snapshotTape{platform: platform},
	}); err != nil {
		t.Fatal(err)
	}
	storePath := filepath.Join(t.TempDir(), "runtime.db")
	live, stateBefore, workspaceBefore := snapshotCompatLive(t, storePath)
	defer func() { _ = live.Close() }()
	_, materialized, err := materializeProjectionBaseIfNeeded(ctx, storePath, computerID, server.URL, testCapability, live)
	if err == nil || materialized {
		t.Fatalf("identity-mismatched snapshot materialized=%v err=%v", materialized, err)
	}
	if got := snapshotCompatHash(t, live.StatePath()); got != stateBefore {
		t.Fatal("refused identity restore changed the live state file")
	}
	gotWorkspace := snapshotCompatWorkspace(t, live.TexturePath())
	if len(gotWorkspace) != len(workspaceBefore) {
		t.Fatalf("refused identity restore changed workspace files: got %v want %v", gotWorkspace, workspaceBefore)
	}
	for k, v := range workspaceBefore {
		if gotWorkspace[k] != v {
			t.Fatalf("refused identity restore changed workspace file %s", k)
		}
	}
}

func TestMaterializeBootRestoreCurrentSnapshotPlusTailStillPasses(t *testing.T) {
	const computerID = "computer-restore"
	ctx := context.Background()
	source := snapshotSourceStore(t, `CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT); INSERT INTO notes VALUES (1, 'kept')`)
	platform := newBootServer(&computerevent.Head{ComputerID: computerID, Sequence: 12, CanonicalEventHead: strings.Repeat("c", 64)})
	server := httptest.NewServer(platform)
	defer server.Close()
	keyPath := writePrivacyKey(t, computerID)
	cipher, err := computerevent.LoadGuestPrivateArtifactCipher(keyPath, computerID, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHOIR_PRIVACY_KEY_FILE", keyPath)
	if _, err := snapshot.TakeSnapshot(ctx, snapshot.Config{
		ComputerID: computerID, DB: source.ReadDB(),
		Head: func(ctx context.Context, tx *sql.Tx) (*computerevent.Head, error) {
			return source.HeadTx(ctx, tx, computerID)
		},
		Cipher:     cipher,
		Chunks:     snapshot.HTTPChunks{BaseURL: server.URL, ComputerID: computerID, Capability: testCapability},
		Appender:   &snapshotTape{platform: platform},
		StoreFloor: storeschema.Version - 1,
	}); err != nil {
		t.Fatal(err)
	}
	storePath := filepath.Join(t.TempDir(), "runtime.db")
	live, _, _ := snapshotCompatLive(t, storePath)
	plan, materialized, err := materializeProjectionBaseIfNeeded(ctx, storePath, computerID, server.URL, testCapability, live)
	if err != nil || !materialized || plan.Action != recoveryplan.RecoveryInstall || plan.WatermarkSequence != 7 || plan.TailEvents != 5 {
		t.Fatalf("current snapshot+tail restore = %+v materialized=%v err=%v", plan, materialized, err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestMaterializeBootRestoreRefusesFutureCapturedFloorBeforeMutation(t *testing.T) {
	const computerID = "computer-restore"
	ctx := context.Background()
	source := snapshotSourceStore(t, `CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT); INSERT INTO notes VALUES (1, 'kept')`)
	platform := newBootServer(&computerevent.Head{ComputerID: computerID, Sequence: 12, CanonicalEventHead: strings.Repeat("c", 64)})
	server := httptest.NewServer(platform)
	defer server.Close()
	keyPath := writePrivacyKey(t, computerID)
	cipher, err := computerevent.LoadGuestPrivateArtifactCipher(keyPath, computerID, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHOIR_PRIVACY_KEY_FILE", keyPath)
	if _, err := snapshot.TakeSnapshot(ctx, snapshot.Config{
		ComputerID: computerID, DB: source.ReadDB(),
		Head: func(ctx context.Context, tx *sql.Tx) (*computerevent.Head, error) {
			return source.HeadTx(ctx, tx, computerID)
		},
		Cipher:     cipher,
		Chunks:     snapshot.HTTPChunks{BaseURL: server.URL, ComputerID: computerID, Capability: testCapability},
		Appender:   &snapshotTape{platform: platform},
		StoreFloor: storeschema.Version + 1,
	}); err != nil {
		t.Fatal(err)
	}
	storePath := filepath.Join(t.TempDir(), "runtime.db")
	live, stateBefore, workspaceBefore := snapshotCompatLive(t, storePath)
	defer func() { _ = live.Close() }()
	_, materialized, err := materializeProjectionBaseIfNeeded(ctx, storePath, computerID, server.URL, testCapability, live)
	if err == nil || materialized {
		t.Fatalf("future captured floor restored: materialized=%v err=%v", materialized, err)
	}
	if !strings.Contains(err.Error(), "floor") {
		t.Fatalf("future captured floor refusal %q does not name the floor", err)
	}
	if got := snapshotCompatHash(t, live.StatePath()); got != stateBefore {
		t.Fatal("refused future captured floor restore changed the live state file")
	}
	gotWorkspace := snapshotCompatWorkspace(t, live.TexturePath())
	if len(gotWorkspace) != len(workspaceBefore) {
		t.Fatalf("refused future captured floor restore changed workspace files: got %v want %v", gotWorkspace, workspaceBefore)
	}
	for k, v := range workspaceBefore {
		if gotWorkspace[k] != v {
			t.Fatalf("refused future captured floor restore changed workspace file %s", k)
		}
	}
}
