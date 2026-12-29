package contentmanifest

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// Failure list, written before implementation:
//   - split content blocks do not concatenate to the exact original bytes;
//   - the SQL block/manifest store shares bytes across owners instead of
//     keeping owner/computer scopes isolated;
//   - a missing/corrupt block or tampered manifest reconstructs anyway;
//   - rewriting a shared block reads or scans blocks outside the manifest.

func TestSplitRevisionBodyPreservesExactBytesAndSharesArrayElements(t *testing.T) {
	raw := []byte(`{"revision_id":"r1","content":"text","body_doc":{"schema":"choir.texture_doc.v1","doc":{"type":"doc","attrs":{"id":"d"},"content":[{"type":"paragraph","attrs":{"id":"p-1"},"content":[{"type":"text","text":"shared one"}]},{"type":"paragraph","attrs":{"id":"p-2"},"content":[{"type":"text","text":"changed"}]}]}},"source_entities":[{"source_entity_id":"s-1"},{"source_entity_id":"s-2"}],"created_at":"2026-12-27T00:00:00Z"}`)
	parts := SplitRevisionBody(raw)
	if len(parts) < 5 {
		t.Fatalf("parts = %d, want content/entity boundaries", len(parts))
	}
	if got := bytes.Join(parts, nil); !bytes.Equal(got, raw) {
		t.Fatalf("split does not reconstruct exact bytes:\n got %s\nwant %s", got, raw)
	}
	foundShared := false
	for _, p := range parts {
		if strings.Contains(string(p), `"shared one"`) {
			foundShared = true
		}
	}
	if !foundShared {
		t.Fatal("content paragraph was not an isolated split block")
	}
	// A second revision sharing the first paragraph and changing the second
	// has the exact same block for the shared paragraph.
	raw2 := bytes.Replace(raw, []byte("r1"), []byte("r2"), 1)
	raw2 = bytes.Replace(raw2, []byte("changed"), []byte("changed again"), 1)
	parts2 := SplitRevisionBody(raw2)
	shared := map[string]int{}
	for _, p := range parts {
		shared[string(p)]++
	}
	sharedHits := 0
	for _, p := range parts2 {
		if shared[string(p)] > 0 {
			sharedHits++
		}
	}
	if sharedHits < 4 {
		t.Fatalf("shared split blocks = %d, want prefix/separators and shared paragraph", sharedHits)
	}
	if bytes.Join(parts2, nil) == nil || !bytes.Equal(bytes.Join(parts2, nil), raw2) {
		t.Fatal("second split does not reconstruct exact bytes")
	}
}

func TestSQLContentStoreIsOwnerScopedVerifiesEveryReadAndWritesOnce(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := EnsureSQLSchema(ctx, db); err != nil {
		t.Fatal(err)
	}
	blockA := []byte("paragraph shared by two revisions and two manifests")
	blockB := []byte("second paragraph")
	body1 := append(append([]byte{}, blockA...), blockB...)
	m1, stats1, err := SQLPutManifestStats(ctx, db, "owner-a", "computer-a", "rev1", shaHex(body1), [][]byte{blockA, blockB})
	if err != nil {
		t.Fatal(err)
	}
	if stats1.BlocksWritten != 2 || stats1.BlocksShared != 0 || !stats1.ManifestWritten {
		t.Fatalf("first stats = %+v", stats1)
	}
	body2 := append(append([]byte{}, blockA...), []byte("third paragraph")...)
	m2, stats2, err := SQLPutManifestStats(ctx, db, "owner-a", "computer-a", "rev2", shaHex(body2), [][]byte{blockA, []byte("third paragraph")})
	if err != nil {
		t.Fatal(err)
	}
	if stats2.BlocksWritten != 1 || stats2.BlocksShared != 1 {
		t.Fatalf("second stats = %+v (want one written, one shared)", stats2)
	}
	_, got1, err := SQLReconstruct(ctx, db, "owner-a", "computer-a", "rev1", m1.Digest, shaHex(body1))
	if err != nil || !bytes.Equal(got1, body1) {
		t.Fatalf("reconstruct rev1 = %q err=%v", got1, err)
	}
	_, got2, err := SQLReconstruct(ctx, db, "owner-a", "computer-a", "rev2", m2.Digest, shaHex(body2))
	if err != nil || !bytes.Equal(got2, body2) {
		t.Fatalf("reconstruct rev2 = %q err=%v", got2, err)
	}
	// Another owner cannot read owner A's manifest or its blocks even knowing
	// the exact key/digest.
	if _, _, err := SQLReconstruct(ctx, db, "owner-b", "computer-a", "rev1", m1.Digest, shaHex(body1)); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("cross-owner reconstruct = %v, want unavailable", err)
	}
	if _, _, err := SQLReconstruct(ctx, db, "owner-a", "computer-b", "rev1", m1.Digest, shaHex(body1)); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("cross-computer reconstruct = %v, want unavailable", err)
	}
	// Same digest under another owner is its own complete row set.
	if _, statsB, err := SQLPutManifestStats(ctx, db, "owner-b", "computer-a", "rev1", shaHex(body1), [][]byte{blockA, blockB}); err != nil {
		t.Fatal(err)
	} else if statsB.BlocksWritten != 2 || statsB.BlocksShared != 0 {
		t.Fatalf("owner-b stats = %+v, want its own two blocks", statsB)
	}
	// Missing block is unavailable; tampered block is corrupt.
	if _, err := db.ExecContext(ctx, `DELETE FROM content_blocks WHERE owner_id='owner-a' AND computer_id='computer-a' AND sha256=?`, shaHex(blockB)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := SQLReconstruct(ctx, db, "owner-a", "computer-a", "rev1", m1.Digest, shaHex(body1)); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing block = %v, want unavailable", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE content_blocks SET body=? WHERE owner_id='owner-a' AND computer_id='computer-a' AND sha256=?`, []byte("tampered"), shaHex(blockA)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := SQLReconstruct(ctx, db, "owner-a", "computer-a", "rev2", m2.Digest, shaHex(body2)); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("tampered block = %v, want corrupt", err)
	}
	// Tampered manifest JSON is corrupt before reading blocks.
	if _, err := db.ExecContext(ctx, `UPDATE content_manifests SET manifest_json=? WHERE owner_id='owner-a' AND computer_id='computer-a' AND manifest_key='rev1' AND digest=?`, `{"schema":"choir.content-manifest.v1","blocks":[],"total_bytes":0,"digest":"bad"}`, m1.Digest); err != nil {
		t.Fatal(err)
	}
	if _, err := SQLReadManifest(ctx, db, "owner-a", "computer-a", "rev1", m1.Digest); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("tampered manifest = %v, want corrupt", err)
	}
}
