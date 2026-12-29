package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/contentmanifest"
	"github.com/yusefmosiah/go-choir/internal/isolatedmigration"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list, written before the implementation:
//   - content blocks are a side directory or a new toy store instead of the
//     actual guest state.db derived representation;
//   - a migrated or freshly projected revision loses a byte, a BodyDoc byte or
//     its revision hash, or an inline row is misread;
//   - an owner can reconstruct another owner's manifest/block or a reference
//     can be repointed across objects/owners;
//   - an interrupted write or migration leaves partial blocks/manifests or an
//     advanced head;
//   - a restored/replayed or rolled-back production-schema store diverges from
//     the canonical revision bytes;
//   - physical sharing does not reduce stored bytes for repeated content.

type sharingFixture struct {
	start  types.StartLifecycleRequest
	caller types.RunRecord
}

func sharingDoc(paragraphs []string) texturedoc.StructuredTextureDoc {
	nodes := make([]texturedoc.Node, 0, len(paragraphs))
	for i, para := range paragraphs {
		nodes = append(nodes, texturedoc.Node{
			Type:  "paragraph",
			Attrs: map[string]any{"id": fmt.Sprintf("p-%d", i)},
			Content: []texturedoc.Node{{
				Type: "text",
				Text: para,
			}},
		})
	}
	return texturedoc.StructuredTextureDoc{
		Schema: texturedoc.SchemaV1,
		Doc:    texturedoc.Node{Type: "doc", Attrs: map[string]any{"id": "doc-root"}, Content: nodes},
	}
}

func openFreshSharingStore(t *testing.T) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.db")
	s, err := OpenFresh(path)
	if err != nil {
		t.Fatalf("open fresh production-schema store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func setupSharingFixture(t *testing.T, s *Store, prefix, ownerID, computerID string, paragraphs []string) sharingFixture {
	t.Helper()
	ctx := context.Background()
	start := lifecycleStartFixture()
	start.OwnerID, start.ComputerID = ownerID, computerID
	start.CommandID = prefix + ":start"
	start.TrajectoryID = prefix + ":traj"
	start.InitialWork.WorkItemID = prefix + ":work"
	start.InitialDocument.DocID = prefix + ":doc"
	start.InitialDocument.Title = "Sharing fixture " + prefix
	start.InitialRevision.RevisionID = prefix + ":rev0"
	start.InitialRevision.Content = ""
	start.InitialRevision.BodyDoc = mustMarshalJSON(t, sharingDoc(paragraphs))
	start.Agent.AgentID = "texture:" + start.InitialDocument.DocID
	start.Agent.ChannelID = start.InitialDocument.DocID
	start.SubjectRefs = map[string]string{
		"artifact": "texture://" + start.InitialDocument.DocID,
		"doc_id":   start.InitialDocument.DocID,
	}
	start.StartRequestDigest, _ = ComputeStartLifecycleRequestDigest(start)
	if _, err := s.StartLifecycle(ctx, start); err != nil {
		t.Fatalf("start sharing fixture: %v", err)
	}
	caller := lifecycleRunFixture(start, prefix+":run", types.RunRunning)
	caller.ChannelID = start.InitialDocument.DocID
	project := types.ReplaceLifecycleActivationRequest{
		OwnerID: start.OwnerID, ComputerID: start.ComputerID,
		CommandID: prefix + ":project-caller", TrajectoryID: start.TrajectoryID,
		AgentID: start.Agent.AgentID, Run: caller,
	}
	project.CommandDigest, _ = ComputeReplaceLifecycleActivationDigest(project)
	if _, err := s.ReplaceLifecycleActivation(ctx, project); err != nil {
		t.Fatalf("project sharing caller: %v", err)
	}
	return sharingFixture{start: start, caller: caller}
}

func applySharingTurn(t *testing.T, s *Store, f sharingFixture, revID string, paragraphs []string) types.Revision {
	t.Helper()
	req := textureTurnBaseRequest(t, s, f.start, f.caller, types.TextureTurnRevision)
	req.CommandID = "turn-" + revID
	req.Reason = "share unchanged blocks"
	req.Revision = types.Revision{
		RevisionID: revID, ParentRevisionID: req.ExpectedHeadRevisionID,
		AuthorKind: types.AuthorAppAgent, AuthorLabel: "appagent",
		BodyDoc: mustMarshalJSON(t, sharingDoc(paragraphs)),
	}
	setTextureTurnDigest(t, &req, TextureSourceGraphWriteSet{})
	result, err := s.ApplyTextureTurnWithSourceGraph(context.Background(), req, TextureSourceGraphWriteSet{})
	if err != nil {
		t.Fatalf("apply sharing turn %s: %v", revID, err)
	}
	return *result.Revision
}

func mustMarshalJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func revisionCanonicalID(t *testing.T, ownerID, computerID, revisionID string) string {
	t.Helper()
	id, err := lifecycleCanonicalID(ogKindTexRev, ownerID, computerID, revisionID)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func rawStoredRevisionBody(t *testing.T, s *Store, canonicalID string) []byte {
	t.Helper()
	var body []byte
	if err := s.reader().QueryRow(`SELECT b.body FROM og_objects h JOIN og_bodies b ON b.obj_id=h.obj_id WHERE h.canonical_id=?`, canonicalID).Scan(&body); err != nil {
		t.Fatalf("raw revision body %s: %v", canonicalID, err)
	}
	return body
}

func countContentRows(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.reader().QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func assertRevisionParity(t *testing.T, s *Store, ownerID, computerID, revisionID string, want types.Revision, wantBody []byte) {
	t.Helper()
	got, err := s.GetLifecycleRevision(context.Background(), ownerID, computerID, revisionID)
	if err != nil {
		t.Fatalf("read revision %s: %v", revisionID, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("revision %s differs after sharing:\n got %#v\nwant %#v", revisionID, got, want)
	}
	if !bytes.Equal(got.BodyDoc, want.BodyDoc) || got.RevisionHash != want.RevisionHash || got.Content != want.Content {
		t.Fatalf("revision %s bytes/hash parity lost", revisionID)
	}
	body, err := s.ReconstructTextureRevisionBody(context.Background(), ownerID, computerID, revisionID)
	if err != nil {
		t.Fatalf("reconstruct revision %s: %v", revisionID, err)
	}
	if !bytes.Equal(body, wantBody) {
		t.Fatalf("reconstructed revision %s body is not exact canonical bytes", revisionID)
	}
}

func TestTextureContentSharingProductionSchemaParitySharingAndCost(t *testing.T) {
	ctx := context.Background()
	s := openFreshSharingStore(t)
	prefix := "share"
	paras := []string{
		strings.Repeat("First paragraph shared across revisions. ", 40),
		strings.Repeat("Second paragraph also unchanged. ", 40),
		strings.Repeat("Third paragraph also unchanged. ", 40),
	}
	owner, computer := "owner-sharing", "computer-sharing"
	f := setupSharingFixture(t, s, prefix, owner, computer, paras)
	rev0 := f.start.InitialRevision
	turn1 := applySharingTurn(t, s, f, prefix+":rev1", append(append([]string{}, paras...), strings.Repeat("Fourth paragraph added. ", 40)))
	turn2 := applySharingTurn(t, s, f, prefix+":rev2", append(append([]string{}, paras...), strings.Repeat("Fifth paragraph added instead. ", 40)))

	revisions := []types.Revision{rev0, turn1, turn2}
	revIDs := []string{rev0.RevisionID, turn1.RevisionID, turn2.RevisionID}
	originalBodies := make([][]byte, len(revisions))
	var originalStoredBytes int64
	for i := range revisions {
		revID := revIDs[i]
		got, err := s.GetLifecycleRevision(ctx, owner, computer, revID)
		if err != nil {
			t.Fatal(err)
		}
		revisions[i] = got
		cid := revisionCanonicalID(t, owner, computer, revID)
		originalBodies[i] = rawStoredRevisionBody(t, s, cid)
		if contentmanifest.IsReference(originalBodies[i]) {
			t.Fatalf("fresh store unexpectedly already shared before activation")
		}
		originalStoredBytes += int64(len(originalBodies[i]))
	}

	report, err := s.EnableTextureContentSharing(ctx)
	if err != nil {
		t.Fatalf("enable sharing: %v", err)
	}
	if report.RevisionsMigrated != 3 || report.BlocksShared == 0 || report.BlocksWritten == 0 {
		t.Fatalf("migration report = %+v", report)
	}
	if !s.TextureContentSharingEnabled() {
		t.Fatal("marker not enabled after activation")
	}
	if countContentRows(t, s, "content_manifests") != 3 {
		t.Fatalf("manifests = %d, want 3", countContentRows(t, s, "content_manifests"))
	}
	var uniqueBlocks int
	if err := s.reader().QueryRow(`SELECT COUNT(*) FROM content_blocks`).Scan(&uniqueBlocks); err != nil {
		t.Fatal(err)
	}
	totalSegments := 0
	for i := range revisions {
		rev := revisions[i]
		revID := revIDs[i]
		portions := contentmanifest.SplitRevisionBody(originalBodies[i])
		totalSegments += len(portions)
		assertRevisionParity(t, s, owner, computer, revID, rev, originalBodies[i])
		cid := revisionCanonicalID(t, owner, computer, revID)
		stored := rawStoredRevisionBody(t, s, cid)
		if !contentmanifest.IsReference(stored) {
			t.Fatalf("revision %s was not rewritten as a reference", revID)
		}
		if len(stored) >= len(originalBodies[i]) {
			t.Fatalf("reference for %s is not smaller (%d >= %d)", revID, len(stored), len(originalBodies[i]))
		}
		manifest, found, err := s.TextureRevisionContentManifest(ctx, owner, computer, revID)
		if err != nil || !found || len(manifest.Blocks) == 0 {
			t.Fatalf("manifest for %s: found=%v blocks=%d err=%v", revID, found, len(manifest.Blocks), err)
		}
	}
	if uniqueBlocks >= totalSegments {
		t.Fatalf("blocks were not shared: %d unique blocks for %d segments", uniqueBlocks, totalSegments)
	}

	// Logical payload cost in the derived store (not tape, not page count):
	// reference bodies + unique blocks + manifest JSON must be smaller than the
	// full inline revision bodies they replace.
	var blockBytes, manifestBytes, referenceBytes int64
	if err := s.reader().QueryRow(`SELECT COALESCE(SUM(length),0) FROM content_blocks`).Scan(&blockBytes); err != nil {
		t.Fatal(err)
	}
	if err := s.reader().QueryRow(`SELECT COALESCE(SUM(LENGTH(manifest_json)),0) FROM content_manifests`).Scan(&manifestBytes); err != nil {
		t.Fatal(err)
	}
	for _, revID := range revIDs {
		cid := revisionCanonicalID(t, owner, computer, revID)
		referenceBytes += int64(len(rawStoredRevisionBody(t, s, cid)))
	}
	sharedLogical := referenceBytes + blockBytes + manifestBytes
	if sharedLogical >= originalStoredBytes {
		t.Fatalf("logical derived bytes did not shrink: inline=%d shared=%d (refs=%d blocks=%d manifests=%d)",
			originalStoredBytes, sharedLogical, referenceBytes, blockBytes, manifestBytes)
	}
	t.Logf("content sharing logical bytes: inline=%d shared=%d (refs=%d blocks=%d manifests=%d unique_blocks=%d total_segments=%d)",
		originalStoredBytes, sharedLogical, referenceBytes, blockBytes, manifestBytes, uniqueBlocks, totalSegments)

	// New writes after activation share blocks too and still read exactly.
	beforeBlocks := uniqueBlocks
	turn3 := applySharingTurn(t, s, f, prefix+":rev3", append(append([]string{}, paras...), strings.Repeat("Sixth paragraph new. ", 40)))
	afterBlocks := countContentRows(t, s, "content_blocks")
	got3, err := s.GetLifecycleRevision(ctx, owner, computer, turn3.RevisionID)
	if err != nil || got3.RevisionHash != turn3.RevisionHash {
		t.Fatalf("new shared revision read: %+v err=%v", got3, err)
	}
	body3, err := s.ReconstructTextureRevisionBody(ctx, owner, computer, turn3.RevisionID)
	if err != nil {
		t.Fatal(err)
	}
	parsed3, err := json.Marshal(got3)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(body3, parsed3) {
		t.Fatal("new shared revision body is not exact canonical bytes")
	}
	if afterBlocks-beforeBlocks >= len(contentmanifest.SplitRevisionBody(body3)) {
		t.Fatalf("new revision wrote %d new blocks; shared content was rewritten", afterBlocks-beforeBlocks)
	}
}

func TestTextureContentSharingReplayRestartAndCrossOwnerProtection(t *testing.T) {
	ctx := context.Background()
	computerID := "computer-lifecycle"
	h := newWebCaptureReplayHarness(t, computerID)
	s := h.live
	if _, err := s.EnableTextureContentSharing(ctx); err != nil {
		t.Fatalf("enable sharing on live: %v", err)
	}
	prefix := "replayshare"
	paras := []string{
		strings.Repeat("Replayed shared paragraph one. ", 30),
		strings.Repeat("Replayed shared paragraph two. ", 30),
	}
	f := setupSharingFixture(t, s, prefix, "owner-lifecycle", computerID, paras)
	rev0 := f.start.InitialRevision
	rev1 := applySharingTurn(t, s, f, prefix+":rev1", append(append([]string{}, paras...), strings.Repeat("Replayed added paragraph. ", 30)))
	revIDs := []string{rev0.RevisionID, rev1.RevisionID}
	liveBodies := map[string][]byte{}
	liveRevs := map[string]types.Revision{}
	for _, id := range revIDs {
		got, err := s.GetLifecycleRevision(ctx, "owner-lifecycle", computerID, id)
		if err != nil {
			t.Fatalf("live revision %s: %v", id, err)
		}
		liveRevs[id] = got
		body, err := s.ReconstructTextureRevisionBody(ctx, "owner-lifecycle", computerID, id)
		if err != nil {
			t.Fatalf("live reconstruct %s: %v", id, err)
		}
		liveBodies[id] = body
		cid := revisionCanonicalID(t, "owner-lifecycle", computerID, id)
		if !contentmanifest.IsReference(rawStoredRevisionBody(t, s, cid)) {
			t.Fatalf("live revision %s was not stored as a reference", id)
		}
	}

	// Replay the committed tape into a fresh production-schema store with the
	// same explicit activation. The projector must reconstruct the same derived
	// shared-block rows without touching canonical bytes.
	replay := openFreshSharingStore(t)
	if _, err := replay.EnableTextureContentSharing(ctx); err != nil {
		t.Fatalf("enable sharing on replay: %v", err)
	}
	if err := h.appender.ReconstructInto(ctx, replay); err != nil {
		t.Fatalf("replay into sharing store: %v", err)
	}
	for _, id := range revIDs {
		got, err := replay.GetLifecycleRevision(ctx, "owner-lifecycle", computerID, id)
		if err != nil {
			t.Fatalf("replay revision %s: %v", id, err)
		}
		if !reflect.DeepEqual(got, liveRevs[id]) {
			t.Fatalf("replay revision %s differs from live", id)
		}
		body, err := replay.ReconstructTextureRevisionBody(ctx, "owner-lifecycle", computerID, id)
		if err != nil || !bytes.Equal(body, liveBodies[id]) {
			t.Fatalf("replay reconstruct %s err=%v equal=%v", id, err, bytes.Equal(body, liveBodies[id]))
		}
	}
	var liveBlocks, replayBlocks, liveManifests, replayManifests int
	_ = s.reader().QueryRow(`SELECT COUNT(*) FROM content_blocks`).Scan(&liveBlocks)
	_ = replay.reader().QueryRow(`SELECT COUNT(*) FROM content_blocks`).Scan(&replayBlocks)
	_ = s.reader().QueryRow(`SELECT COUNT(*) FROM content_manifests`).Scan(&liveManifests)
	_ = replay.reader().QueryRow(`SELECT COUNT(*) FROM content_manifests`).Scan(&replayManifests)
	if liveBlocks != replayBlocks || liveManifests != replayManifests {
		t.Fatalf("live/replay sharing rows differ: blocks %d/%d manifests %d/%d", liveBlocks, replayBlocks, liveManifests, replayManifests)
	}

	// Restart: reopen the same shared store and read through the installed codec.
	path := s.Path()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen shared store: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if !reopened.TextureContentSharingEnabled() {
		t.Fatal("reopened store lost sharing marker")
	}
	for _, id := range revIDs {
		got, err := reopened.GetLifecycleRevision(ctx, "owner-lifecycle", computerID, id)
		if err != nil || !reflect.DeepEqual(got, liveRevs[id]) {
			t.Fatalf("reopened revision %s err=%v", id, err)
		}
	}

	// Cross-owner protection: same paragraph content under owner B writes its
	// own owner-scoped block/manifest rows; owner A's manifest key/digest under
	// owner B returns unavailable, and a repointed reference fails closed.
	ownerB, computerB := "owner-other", "computer-other"
	fb := setupSharingFixture(t, reopened, "other", ownerB, computerB, paras)
	revB := applySharingTurn(t, reopened, fb, "other:rev1", append(append([]string{}, paras...), strings.Repeat("Other owner text. ", 20)))
	cidA := revisionCanonicalID(t, "owner-lifecycle", computerID, rev0.RevisionID)
	cidB := revisionCanonicalID(t, ownerB, computerB, revB.RevisionID)
	refA, found, err := contentmanifest.DecodeReference(rawStoredRevisionBody(t, reopened, cidA))
	if err != nil || !found {
		t.Fatalf("decode owner A ref: found=%v err=%v", found, err)
	}
	refB, found, err := contentmanifest.DecodeReference(rawStoredRevisionBody(t, reopened, cidB))
	if err != nil || !found {
		t.Fatalf("decode owner B ref: found=%v err=%v", found, err)
	}
	if refA.OwnerID == refB.OwnerID || refA.ManifestKey == refB.ManifestKey {
		t.Fatal("owner B reference reused owner A scope")
	}
	if _, _, err := contentmanifest.SQLReconstruct(ctx, reopened.reader(), ownerB, computerB, refA.ManifestKey, refA.ManifestDigest, refA.BodySHA256); !errors.Is(err, contentmanifest.ErrUnavailable) {
		t.Fatalf("cross-owner manifest reconstruct = %v, want unavailable", err)
	}
	var sharedDigest string
	if err := reopened.reader().QueryRow(`
		SELECT b1.sha256 FROM content_blocks b1
		JOIN content_blocks b2 ON b2.sha256 = b1.sha256 AND b2.owner_id <> b1.owner_id
		GROUP BY b1.sha256 ORDER BY b1.length DESC LIMIT 1`).Scan(&sharedDigest); err != nil {
		var blocksA, blocksB int
		_ = reopened.reader().QueryRow(`SELECT COUNT(*) FROM content_blocks WHERE owner_id=?`, "owner-lifecycle").Scan(&blocksA)
		_ = reopened.reader().QueryRow(`SELECT COUNT(*) FROM content_blocks WHERE owner_id=?`, ownerB).Scan(&blocksB)
		t.Fatalf("same paragraph digest was not stored for both owners (owners %d/%d blocks): %v", blocksA, blocksB, err)
	}
	var ownerRows int
	if err := reopened.reader().QueryRow(`SELECT COUNT(DISTINCT owner_id) FROM content_blocks WHERE sha256=?`, sharedDigest).Scan(&ownerRows); err != nil {
		t.Fatal(err)
	}
	if ownerRows < 2 {
		t.Fatalf("same block digest was shared across owners (%d owner rows)", ownerRows)
	}
	// Repoint owner A's stored reference to owner B's manifest: the object
	// header owner still disagrees with the reference, so reading refuses.
	tampered := refB
	tampered.OwnerID = "owner-lifecycle"
	tampered.ComputerID = computerID
	tamperedBody, err := tampered.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.db.Exec(`UPDATE og_bodies SET body=? WHERE obj_id=(SELECT obj_id FROM og_objects WHERE canonical_id=?)`, tamperedBody, cidA); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.GetLifecycleRevision(ctx, "owner-lifecycle", computerID, rev0.RevisionID); !errors.Is(err, contentmanifest.ErrCorrupt) && !errors.Is(err, contentmanifest.ErrUnavailable) {
		t.Fatalf("tampered cross-owner reference read = %v, want corrupt/unavailable", err)
	}
}

func TestTextureContentSharingInterruptedWriteAndMigrationRollback(t *testing.T) {
	ctx := context.Background()
	s := openFreshSharingStore(t)
	prefix := "interrupt"
	paras := []string{
		strings.Repeat("Interrupted shared paragraph one. ", 30),
		strings.Repeat("Interrupted shared paragraph two. ", 30),
	}
	f := setupSharingFixture(t, s, prefix, "owner-interrupt", "computer-interrupt", paras)
	beforeHead, err := s.GetLifecycleDocument(ctx, f.start.OwnerID, f.start.ComputerID, f.start.InitialDocument.DocID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnableTextureContentSharing(ctx); err != nil {
		t.Fatal(err)
	}
	blocksBefore := countContentRows(t, s, "content_blocks")
	manifestsBefore := countContentRows(t, s, "content_manifests")

	// Inject a failure after the manifest/blocks were inserted inside the write
	// transaction; the whole transaction must roll back, leaving no partial
	// derived rows and no head advance.
	oldHook := textureContentSharingTestHook
	textureContentSharingTestHook = func(stage, canonicalID string) error {
		if stage == "after_manifest" {
			return errors.New("injected interrupted texture write")
		}
		return nil
	}
	t.Cleanup(func() { textureContentSharingTestHook = oldHook })
	req := textureTurnBaseRequest(t, s, f.start, f.caller, types.TextureTurnRevision)
	req.CommandID = "turn-interrupted"
	req.Reason = "interrupted"
	req.Revision = types.Revision{
		RevisionID: "interrupt:rev1", ParentRevisionID: req.ExpectedHeadRevisionID,
		AuthorKind: types.AuthorAppAgent, AuthorLabel: "appagent",
		BodyDoc: mustMarshalJSON(t, sharingDoc(append(append([]string{}, paras...), strings.Repeat("New interrupted paragraph. ", 20)))),
	}
	setTextureTurnDigest(t, &req, TextureSourceGraphWriteSet{})
	if _, err := s.ApplyTextureTurnWithSourceGraph(ctx, req, TextureSourceGraphWriteSet{}); err == nil {
		t.Fatal("interrupted revision write succeeded")
	}
	textureContentSharingTestHook = oldHook
	afterHead, err := s.GetLifecycleDocument(ctx, f.start.OwnerID, f.start.ComputerID, f.start.InitialDocument.DocID)
	if err != nil {
		t.Fatal(err)
	}
	if afterHead.CurrentRevisionID != beforeHead.CurrentRevisionID {
		t.Fatalf("interrupted write advanced head %s -> %s", beforeHead.CurrentRevisionID, afterHead.CurrentRevisionID)
	}
	if countContentRows(t, s, "content_blocks") != blocksBefore || countContentRows(t, s, "content_manifests") != manifestsBefore {
		t.Fatal("interrupted write left partial blocks or manifests")
	}
	if _, err := s.GetLifecycleRevision(ctx, f.start.OwnerID, f.start.ComputerID, "interrupt:rev1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("interrupted revision exists: %v", err)
	}
	// Retry succeeds cleanly.
	if _, err := s.ApplyTextureTurnWithSourceGraph(ctx, req, TextureSourceGraphWriteSet{}); err != nil {
		t.Fatalf("retry interrupted revision: %v", err)
	}

	// Interrupted migration: first row commits, second fails; mixed inline and
	// shared rows remain exact and readable, and a retry completes.
	inline := openFreshSharingStore(t)
	f2 := setupSharingFixture(t, inline, "mig", "owner-mig", "computer-mig", paras)
	revA := f2.start.InitialRevision
	revB := applySharingTurn(t, inline, f2, "mig:rev1", append(append([]string{}, paras...), strings.Repeat("Migration second revision. ", 30)))
	bodies := map[string][]byte{}
	revs := map[string]types.Revision{}
	for _, r := range []types.Revision{revA, revB} {
		got, err := inline.GetLifecycleRevision(ctx, "owner-mig", "computer-mig", r.RevisionID)
		if err != nil {
			t.Fatal(err)
		}
		revs[r.RevisionID] = got
		cid := revisionCanonicalID(t, "owner-mig", "computer-mig", r.RevisionID)
		bodies[r.RevisionID] = rawStoredRevisionBody(t, inline, cid)
	}
	calls := 0
	textureContentSharingTestHook = func(stage, canonicalID string) error {
		if stage == "after_manifest" {
			calls++
			if calls == 2 {
				return errors.New("injected interrupted migration")
			}
		}
		return nil
	}
	if _, err := inline.EnableTextureContentSharing(ctx); err == nil {
		t.Fatal("interrupted migration returned nil")
	}
	textureContentSharingTestHook = oldHook
	// Mixed state still reads exactly through the installed codec.
	for _, id := range []string{revA.RevisionID, revB.RevisionID} {
		assertRevisionParity(t, inline, "owner-mig", "computer-mig", id, revs[id], bodies[id])
	}
	report, err := inline.EnableTextureContentSharing(ctx)
	if err != nil {
		t.Fatalf("retry migration: %v", err)
	}
	if report.RevisionsAlreadyShared == 0 || report.RevisionsMigrated == 0 {
		t.Fatalf("retry migration report = %+v", report)
	}
	for _, id := range []string{revA.RevisionID, revB.RevisionID} {
		assertRevisionParity(t, inline, "owner-mig", "computer-mig", id, revs[id], bodies[id])
	}
}

func TestTextureContentSharingIsolatedMigrationRestoreAndRollback(t *testing.T) {
	ctx := context.Background()
	// Build a production-schema sealed store with inline revisions.
	dir := t.TempDir()
	path := filepath.Join(dir, "state.db")
	s, err := OpenFresh(path)
	if err != nil {
		t.Fatal(err)
	}
	paras := []string{
		strings.Repeat("Restore shared paragraph one. ", 35),
		strings.Repeat("Restore shared paragraph two. ", 35),
	}
	f := setupSharingFixture(t, s, "restore", "owner-restore", "computer-restore", paras)
	rev0 := f.start.InitialRevision
	rev1 := applySharingTurn(t, s, f, "restore:rev1", append(append([]string{}, paras...), strings.Repeat("Restore added paragraph. ", 35)))
	revIDs := []string{rev0.RevisionID, rev1.RevisionID}
	revs := map[string]types.Revision{}
	origBodies := map[string][]byte{}
	for _, id := range revIDs {
		got, err := s.GetLifecycleRevision(ctx, "owner-restore", "computer-restore", id)
		if err != nil {
			t.Fatal(err)
		}
		revs[id] = got
		origBodies[id] = rawStoredRevisionBody(t, s, revisionCanonicalID(t, "owner-restore", "computer-restore", id))
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Seal: no sidecars, DELETE journal.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA journal_mode=DELETE`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		_ = os.Remove(path + suffix)
	}
	// Also seal the sidecar directory? Prepare only hashes the SQLite file.
	ws, err := isolatedmigration.Prepare(path, filepath.Join(dir, "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	origFP, err := isolatedmigration.Fingerprint(ctx, ws.OriginalPath)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := isolatedmigration.Apply(ctx, ws, "texture-content-sharing", func(ctx context.Context, workingPath string) error {
		work, err := Open(workingPath)
		if err != nil {
			return err
		}
		if _, err := work.EnableTextureContentSharing(ctx); err != nil {
			_ = work.Close()
			return err
		}
		for _, id := range revIDs {
			assertRevisionParity(t, work, "owner-restore", "computer-restore", id, revs[id], origBodies[id])
			cid := revisionCanonicalID(t, "owner-restore", "computer-restore", id)
			if !contentmanifest.IsReference(rawStoredRevisionBody(t, work, cid)) {
				_ = work.Close()
				return errors.New("migrated revision is not a shared reference")
			}
		}
		if err := work.Close(); err != nil {
			return err
		}
		clean, err := sql.Open("sqlite", workingPath)
		if err != nil {
			return err
		}
		if _, err := clean.Exec(`PRAGMA journal_mode=DELETE`); err != nil {
			clean.Close()
			return err
		}
		return clean.Close()
	})
	if err != nil {
		t.Fatalf("isolated migration apply: %v", err)
	}
	if receipt.Status != "applied" || receipt.AfterFingerprint == receipt.BeforeFingerprint {
		t.Fatalf("migration receipt = %+v", receipt)
	}
	// The shared working copy reads exactly from a fresh process/store.
	workOpen, err := Open(ws.WorkingPath)
	if err != nil {
		t.Fatalf("open migrated working copy: %v", err)
	}
	if !workOpen.TextureContentSharingEnabled() {
		t.Fatal("migrated working copy marker missing")
	}
	for _, id := range revIDs {
		assertRevisionParity(t, workOpen, "owner-restore", "computer-restore", id, revs[id], origBodies[id])
	}
	if err := workOpen.Close(); err != nil {
		t.Fatal(err)
	}
	// Rollback restores exact original bytes and logical fingerprint.
	rb, err := isolatedmigration.Rollback(ctx, ws)
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if rb.Status != "rolled_back" || rb.RolledBackFingerprint != origFP.SHA256 {
		t.Fatalf("rollback receipt = %+v", rb)
	}
	// The rolled-back copy is inline again and readable without content tables.
	rolled, err := Open(ws.WorkingPath)
	if err != nil {
		t.Fatalf("open rolled-back working copy: %v", err)
	}
	if rolled.TextureContentSharingEnabled() {
		t.Fatal("rolled-back copy still has sharing marker")
	}
	for _, id := range revIDs {
		got, err := rolled.GetLifecycleRevision(ctx, "owner-restore", "computer-restore", id)
		if err != nil || !reflect.DeepEqual(got, revs[id]) {
			t.Fatalf("rolled-back revision %s err=%v", id, err)
		}
		cid := revisionCanonicalID(t, "owner-restore", "computer-restore", id)
		if !bytes.Equal(rawStoredRevisionBody(t, rolled, cid), origBodies[id]) {
			t.Fatalf("rolled-back revision %s body differs", id)
		}
	}
	rolled.Close()
}

func copySealedFile(t *testing.T, src, dst string) {
	t.Helper()
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, raw, 0o640); err != nil {
		t.Fatal(err)
	}
}

func vacuumPackedSize(t *testing.T, path string) (fileBytes int64, contentBytes int64) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA journal_mode=DELETE`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`VACUUM`); err != nil {
		t.Fatal(err)
	}
	var pageCount, pageSize int64
	if err := db.QueryRow(`PRAGMA page_count`).Scan(&pageCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`PRAGMA page_size`).Scan(&pageSize); err != nil {
		t.Fatal(err)
	}
	fileBytes = pageCount * pageSize
	// dbstat names the table b-trees and their autoindexes; attribute the
	// og_bodies and content tables (including content autoindexes) exactly.
	rows, err := db.Query(`SELECT name, SUM(pgsize) FROM dbstat GROUP BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var bytes int64
		if err := rows.Scan(&name, &bytes); err != nil {
			t.Fatal(err)
		}
		switch {
		case name == "og_bodies",
			strings.HasPrefix(name, "content_blocks"),
			strings.HasPrefix(name, "content_manifests"),
			strings.HasPrefix(name, "sqlite_autoindex_content_"):
			contentBytes += bytes
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return fileBytes, contentBytes
}

func TestTextureContentSharingPhysicalCostMeasurement(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	inlinePath := filepath.Join(dir, "inline", "state.db")
	s, err := OpenFresh(inlinePath)
	if err != nil {
		t.Fatal(err)
	}
	owner, docID := "owner-cost", "cost-doc"
	if err := s.CreateDocument(ctx, types.Document{DocID: docID, OwnerID: owner, Title: "Cost fixture"}); err != nil {
		t.Fatal(err)
	}
	sharedParas := make([]string, 8)
	for i := range sharedParas {
		sharedParas[i] = fmt.Sprintf("Shared paragraph %d: %s", i, strings.Repeat("unchanged content ", 180))
	}
	prev := ""
	var logicalInline int64
	for i := 0; i < 20; i++ {
		paras := append(append([]string{}, sharedParas...), fmt.Sprintf("Unique tail %d: %s", i, strings.Repeat(fmt.Sprintf("tail-%02d ", i), 120)))
		rev := types.Revision{
			RevisionID: fmt.Sprintf("cost-rev-%02d", i), DocID: docID, OwnerID: owner,
			AuthorKind: types.AuthorAppAgent, AuthorLabel: "appagent",
			BodyDoc: mustMarshalJSON(t, sharingDoc(paras)), ParentRevisionID: prev,
		}
		if err := s.CreateRevision(ctx, rev); err != nil {
			t.Fatalf("create cost revision %d: %v", i, err)
		}
		prev = rev.RevisionID
	}
	var revisionCount int
	if err := s.reader().QueryRow(`SELECT COUNT(*) FROM og_objects WHERE object_kind='choir.texture_revision'`).Scan(&revisionCount); err != nil {
		t.Fatal(err)
	}
	if revisionCount != 20 {
		t.Fatalf("revision count = %d", revisionCount)
	}
	if err := s.reader().QueryRow(`
		SELECT COALESCE(SUM(LENGTH(b.body)),0) FROM og_objects h JOIN og_bodies b ON b.obj_id=h.obj_id
		WHERE h.object_kind='choir.texture_revision'`).Scan(&logicalInline); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	inlineDBPath := s.StatePath()
	sharedPath := filepath.Join(dir, "shared", "state.db")
	if err := os.MkdirAll(filepath.Dir(sharedPath), 0o755); err != nil {
		t.Fatal(err)
	}
	copySealedFile(t, inlineDBPath, sharedPath)
	shared, err := Open(sharedPath)
	if err != nil {
		t.Fatal(err)
	}
	report, err := shared.EnableTextureContentSharing(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if report.RevisionsMigrated != 20 {
		t.Fatalf("migration report = %+v", report)
	}
	// Read every revision through the real revision path before packing.
	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("cost-rev-%02d", i)
		if _, err := shared.GetRevision(ctx, id, owner); err != nil {
			t.Fatalf("read shared revision %s: %v", id, err)
		}
	}
	var blocks, manifests int
	_ = shared.reader().QueryRow(`SELECT COUNT(*) FROM content_blocks`).Scan(&blocks)
	_ = shared.reader().QueryRow(`SELECT COUNT(*) FROM content_manifests`).Scan(&manifests)
	var sharedLogical int64
	if err := shared.reader().QueryRow(`
		SELECT
			(SELECT COALESCE(SUM(LENGTH(b.body)),0) FROM og_objects h JOIN og_bodies b ON b.obj_id=h.obj_id WHERE h.object_kind='choir.texture_revision') +
			(SELECT COALESCE(SUM(length),0) FROM content_blocks) +
			(SELECT COALESCE(SUM(LENGTH(manifest_json)),0) FROM content_manifests)`).Scan(&sharedLogical); err != nil {
		t.Fatal(err)
	}
	if err := shared.Close(); err != nil {
		t.Fatal(err)
	}
	inlineBytes, inlineContentBytes := vacuumPackedSize(t, inlineDBPath)
	sharedBytes, sharedContentBytes := vacuumPackedSize(t, sharedPath)
	if sharedLogical >= logicalInline {
		t.Fatalf("logical bytes did not shrink: inline=%d shared=%d", logicalInline, sharedLogical)
	}
	if sharedContentBytes >= inlineContentBytes {
		t.Fatalf("physical content pages did not shrink: inline=%d shared=%d", inlineContentBytes, sharedContentBytes)
	}
	if sharedBytes >= inlineBytes {
		t.Fatalf("packed state.db did not shrink: inline=%d shared=%d", inlineBytes, sharedBytes)
	}
	t.Logf("content sharing cost: revisions=%d logical_inline=%d logical_shared=%d bytes_saved=%d file_inline=%d file_shared=%d content_pages_inline=%d content_pages_shared=%d blocks=%d manifests=%d",
		revisionCount, logicalInline, sharedLogical, logicalInline-sharedLogical,
		inlineBytes, sharedBytes, inlineContentBytes, sharedContentBytes, blocks, manifests)
}
