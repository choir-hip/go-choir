package store

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerversion"
	"github.com/yusefmosiah/go-choir/internal/contentmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Failure list, written before the implementation:
//   - the logical state witness hashes the stored reference JSON instead of
//     the canonical revision body, so sharing changes the og_objects digest;
//   - a corrupt shared block is silently hashed as reference bytes by the
//     witness instead of refusing;
//   - vocabulary migration, the vocabulary fence and revert parse the stored
//     reference as canonical body, missing role fields or corrupting bytes;
//   - residue snapshot exports the reference JSON as the canonical revision
//     body instead of the reconstructed bytes;
//   - shared-body readers accept a corrupt block/missing manifest instead of
//     failing closed.

func sharedTestRevision(t *testing.T, s *Store, ownerID, computerID, revID string, body map[string]any, metadata map[string]any) (objectgraph.Object, []byte) {
	t.Helper()
	ctx := context.Background()
	bodyRaw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	metaNorm, err := objectgraph.NormalizeMetadata(metadata)
	if err != nil {
		t.Fatal(err)
	}
	// Key-suffixed identity keeps the canonical id stable across a vocabulary
	// migration that changes a role leaf in the body.
	id, err := objectgraph.BuildCanonicalID(ogKindTexRev, ownerID, objectgraph.StableSuffixFromKey(revID))
	if err != nil {
		t.Fatal(err)
	}
	obj := objectgraph.Object{
		CanonicalID: id,
		ObjectKind:  ogKindTexRev,
		OwnerID:     ownerID,
		ComputerID:  computerID,
		VersionID:   "v1",
		ContentHash: objectgraph.ContentHash(ogKindTexRev, bodyRaw, metaNorm),
		Body:        bodyRaw,
		Metadata:    metaNorm,
		CreatedAt:   time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC),
		UpdatedAt:   time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC),
	}
	if err := s.ogStore.PutObject(ctx, obj); err != nil {
		t.Fatalf("put shared revision: %v", err)
	}
	stored := rawStoredRevisionBody(t, s, id)
	if !contentmanifest.IsReference(stored) {
		t.Fatalf("revision %s was not stored as a shared reference: %s", id, stored)
	}
	return obj, stored
}

func objectDigest(t *testing.T, s *Store, kind string) string {
	t.Helper()
	digests, err := computerversion.SQLiteStateExtractor{
		DB: s.ReadDB(), Database: "texture", LogicalTables: WitnessLogicalTables(),
	}.Digests(context.Background())
	if err != nil {
		t.Fatalf("witness digest: %v", err)
	}
	return digests.Tables[kind]
}

func TestTextureSharedBodiesLogicalWitnessParityAndCorruptionRefusal(t *testing.T) {
	ctx := context.Background()
	s := openFreshSharingStore(t)
	paras := []string{
		strings.Repeat("Witness shared paragraph one. ", 40),
		strings.Repeat("Witness shared paragraph two. ", 40),
	}
	f := setupSharingFixture(t, s, "wit", "owner-wit", "computer-wit", paras)
	rev1 := applySharingTurn(t, s, f, "wit:rev1", append(append([]string{}, paras...), strings.Repeat("Witness extra paragraph. ", 40)))
	_ = rev1

	inlineDigest := objectDigest(t, s, "og_objects")
	if _, err := s.EnableTextureContentSharing(ctx); err != nil {
		t.Fatalf("enable sharing: %v", err)
	}
	sharedDigest := objectDigest(t, s, "og_objects")
	if sharedDigest != inlineDigest {
		t.Fatalf("og_objects logical witness changed after sharing: inline=%s shared=%s", inlineDigest, sharedDigest)
	}
	// Reopen exercises the same witness from a fresh store handle.
	path := s.Path()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen shared store: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if got := objectDigest(t, reopened, "og_objects"); got != inlineDigest {
		t.Fatalf("reopened og_objects logical witness = %s, want %s", got, inlineDigest)
	}
	// A corrupt shared block must fail the witness visibly, never hash the
	// reference JSON as if it were the body.
	if _, err := reopened.db.ExecContext(ctx, `UPDATE content_blocks SET body = zeroblob(length(body)) WHERE owner_id = ? AND length(body) > 0 AND sha256 = (SELECT MIN(sha256) FROM content_blocks WHERE owner_id = ?)`, "owner-wit", "owner-wit"); err != nil {
		t.Fatal(err)
	}
	if _, err := (computerversion.SQLiteStateExtractor{
		DB: reopened.ReadDB(), Database: "texture", LogicalTables: WitnessLogicalTables(),
	}).Digests(ctx); err == nil {
		t.Fatal("logical witness accepted a corrupt shared content block")
	}
}

func TestTextureSharedBodiesVocabMigrationFenceRevertByteParity(t *testing.T) {
	ctx := context.Background()
	s := openFreshSharingStore(t)
	if _, err := s.EnableTextureContentSharing(ctx); err != nil {
		t.Fatalf("enable sharing: %v", err)
	}
	body := map[string]any{
		"revision_id": "vocab-rev-1",
		"doc_id":      "vocab-doc",
		"role":        "co-super",
		"text":        strings.Repeat("shared body text ", 20),
	}
	metadata := map[string]any{
		"revision_id": "vocab-rev-1",
		"doc_id":      "vocab-doc",
		"role":        "co-super",
	}
	obj, originalStored := sharedTestRevision(t, s, "owner-vocab", "", "vocab-rev-1", body, metadata)

	rep, err := s.MigrateAndFenceServingVocabulary(ctx, true, nil)
	if err != nil {
		t.Fatalf("vocabulary migration over shared body: %v", err)
	}
	got, err := s.ogStore.GetObject(ctx, obj.CanonicalID)
	if err != nil {
		t.Fatalf("read migrated shared revision: %v", err)
	}
	if !strings.Contains(string(got.Body), `"role":"engineering"`) {
		t.Fatalf("migrated shared body was not read through its reference: %s", got.Body)
	}
	if strings.Contains(string(got.Body), `"schema":"`+contentmanifest.ReferenceSchema+`"`) {
		t.Fatalf("GetObject returned the reference JSON as body: %s", got.Body)
	}
	// Sharing stays enabled: the rewritten body remains a shared reference.
	storedAfterMigrate := rawStoredRevisionBody(t, s, obj.CanonicalID)
	if !contentmanifest.IsReference(storedAfterMigrate) {
		t.Fatalf("migrated revision lost shared representation: %s", storedAfterMigrate)
	}
	if err := s.RevertVocabularyToV1(ctx, rep); err != nil {
		t.Fatalf("vocabulary revert over shared body: %v", err)
	}
	reverted, err := s.ogStore.GetObject(ctx, obj.CanonicalID)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(reverted.Body, obj.Body) {
		t.Fatalf("reverted shared body differs:\n got %s\nwant %s", reverted.Body, obj.Body)
	}
	if !bytes.Equal(reverted.Metadata, obj.Metadata) || reverted.ContentHash != obj.ContentHash {
		t.Fatalf("reverted shared metadata/hash differs: %+v vs %+v", reverted, obj)
	}
	if stored := rawStoredRevisionBody(t, s, obj.CanonicalID); !bytes.Equal(stored, originalStored) {
		t.Fatalf("reverted stored reference bytes differ:\n got %s\nwant %s", stored, originalStored)
	}
	// A corrupt block must fail migration visibly instead of reading a
	// reference as canonical body.
	if _, err := s.db.ExecContext(ctx, `UPDATE content_blocks SET body = zeroblob(length(body)) WHERE owner_id = ? AND length(body) > 0`, "owner-vocab"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MigrateAndFenceServingVocabulary(ctx, true, nil); err == nil {
		t.Fatal("vocabulary migration accepted a corrupt shared block")
	}
}

func TestTextureSharedBodiesResidueSnapshotCanonicalParityAndCorruptionRefusal(t *testing.T) {
	ctx := context.Background()
	s := openFreshSharingStore(t)
	if _, err := s.EnableTextureContentSharing(ctx); err != nil {
		t.Fatalf("enable sharing: %v", err)
	}
	body := map[string]any{
		"revision_id": "residue-rev-1",
		"doc_id":      "residue-doc",
		"text":        strings.Repeat("residue body text ", 20),
	}
	metadata := map[string]any{"revision_id": "residue-rev-1", "doc_id": "residue-doc"}
	obj, _ := sharedTestRevision(t, s, "owner-residue", "", "residue-rev-1", body, metadata)
	objs, err := s.snapshotResidueObjects(ctx, "owner-residue", "")
	if err != nil {
		t.Fatalf("residue objects over shared body: %v", err)
	}
	var found *objectgraph.Object
	for i := range objs {
		if objs[i].CanonicalID == obj.CanonicalID {
			found = &objs[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("residue snapshot omitted shared revision %s", obj.CanonicalID)
	}
	if !bytes.Equal(found.Body, obj.Body) {
		t.Fatalf("residue snapshot body = %s, want canonical %s", found.Body, obj.Body)
	}
	if contentmanifest.IsReference(found.Body) {
		t.Fatal("residue snapshot exported a shared reference as canonical body")
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE content_blocks SET body = zeroblob(length(body)) WHERE owner_id = ? AND length(body) > 0`, "owner-residue"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.snapshotResidueObjects(ctx, "owner-residue", ""); err == nil {
		t.Fatal("residue snapshot accepted a corrupt shared block")
	}
}
