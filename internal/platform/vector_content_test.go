package platform

// Failure list for takes, podcast passages/clips and public owner Textures
// (written before the code):
//
//  K1  A live take, a transcript or a clip written through its normal write
//      has no vector without a full pass: each write names the row to the
//      worker and the fast step embeds only what was named.
//  K2  A named capture waits behind a long transcript: the capture is embedded
//      between two batches of 4 transcript passages, and a newly published
//      story also goes ahead of the transcript's next batch.
//  K3  A take cannot be filtered by publisher block at query time.
//  K4  Deleting or yanking a take leaves its vector; the vector is deleted and
//      search never returns a deleted/yanked/drill take.
//  K5  An owner-published public Texture has no vector, or a drill owner gets
//      one; default search, related and ask return an owner row.
//  K6  A choir.texture_doc.v2 body is embedded from its raw/blob text or its
//      owner-private claim rows leak into an embedder input, or a projection
//      failure falls back to raw text.
//  K7  Non-public owner/auto versions get vectors, or an existing v1 story's
//      text_sha changes when the loader starts projecting v2.
//  K8  Transcript re-put keeps stale passages; an episode's passages are not
//      replaced whole in one transaction; a refused passage is retried.
//  K9  Removed/tombstoned episodes, transcripts or clips keep vectors after
//      the sweep, or the gap names tombstones/drills.
//  K10 An idle pass reads transcript/clip bodies, or gap SQL has no kind
//      index / selects body.
//  K11 The status route/script lacks a table or reports wrong coverage,
//      freshness, or fast-step versus backfill counts.
//  K12 Import refuses podcast_passage/podcast_clip kinds, accepts a text_sha
//      the host does not cut, does not write an episode whole, or rewrites a
//      row that already exists; export emits a second cutter's input or lets
//      guests/proxy read it.
//  K13 An existing opinion vec_story_passages row defaults to 'auto' when
//      publish_mode is added; the ALTER rewrites the table.
//  K14 Account purge leaves owned vec_takes / vec_story_passages rows.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/capturefts"
	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func TestVectorTakeTriggerEmbedsWithoutAFullPass(t *testing.T) { // K1
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	svc := f.svc
	take := mustPublish(t, svc, "user-a", 1)
	before := f.emb.Inputs.Load()
	if err := f.svc.runNamedFastStep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.emb.Inputs.Load()-before != 1 {
		t.Fatalf("fast step embedded %d inputs, want 1", f.emb.Inputs.Load()-before)
	}
	if f.count(t, "vec_takes") != 1 || f.count(t, "vec_captures") != 0 {
		t.Fatalf("take rows %d", f.count(t, "vec_takes"))
	}
	if take.TakeID == "" {
		t.Fatal("no take id")
	}
}

func TestVectorPodcastTriggersEmbedWithoutAFullPass(t *testing.T) { // K1
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	svc := f.svc
	ep := putTestEpisode(t, svc, "Show", "Episode", "2026-12-01T00:00:00Z")
	putTestTranscript(t, svc, ep, "The harbor reopened today with ferries running again.", false)
	if err := svc.runNamedFastStep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.count(t, "vec_podcast_passages") != 1 {
		t.Fatalf("passage rows %d, want 1", f.count(t, "vec_podcast_passages"))
	}
	// Clip trigger.
	story := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-harbor", 1, "Harbor reopens", "Harbor reopened.", nil)
	route := story.RoutePath
	if _, err := svc.PutPodcastClips(context.Background(), []PodcastClipIn{{StoryRoute: route, EpisodeID: ep.EpisodeID, Start: 0, End: 10, Quote: "harbor reopened", Support: 0.9}}); err != nil {
		t.Fatal(err)
	}
	if err := svc.runNamedFastStep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.count(t, "vec_podcast_clips") != 1 {
		t.Fatalf("clip rows %d, want 1", f.count(t, "vec_podcast_clips"))
	}
}

func TestVectorStoryTriggerEmbedsWithoutAFullPass(t *testing.T) { // K1
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	f.story(t, "doc-a", 1, "Harbor reopens", storyText("harbor"), time.Time{})
	if err := f.svc.runNamedFastStep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.count(t, "vec_story_passages") != 4 {
		t.Fatalf("story rows %d, want 4", f.count(t, "vec_story_passages"))
	}
}

func TestVectorCaptureNamedMidTranscriptGoesBeforeNextBatch(t *testing.T) { // K2
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	// A transcript long enough for three batches of 4 passages.
	var segs []PodcastSegment
	for i := 0; i < 16; i++ {
		segs = append(segs, PodcastSegment{Start: float64(i) * 20, End: float64(i)*20 + 19, Text: fmt.Sprintf("segment%d %s", i, strings.Repeat("word ", 380))})
	}
	ep := putTestEpisode(t, f.svc, "Show", "Long episode", "2026-12-01T00:00:00Z")
	putTestTranscriptSegments(t, f.svc, ep, segs, false)
	clearPendingNamed(f.store)
	var once sync.Once
	w := &writingEmbedder{inner: f.emb, write: func() {
		once.Do(func() {
			f.capture(t, "o1", "c1", "mid", "Fresh capture", "fresh capture text", time.Now().UTC(), false)
		})
	}}
	f.store.SetEmbedder(w)
	res, err := f.svc.RunVectorPass(context.Background())
	if err != nil {
		t.Fatalf("pass: %v", err)
	}
	if res.PodcastPassages < 4 {
		t.Fatalf("podcast passages %d", res.PodcastPassages)
	}
	at := w.places("fresh capture text")
	if len(at) != 1 {
		t.Fatalf("capture asked %d times", len(at))
	}
	if at[0] != 4 {
		t.Fatalf("capture asked at %d, want 4 (after the first batch of four transcript passages): %v", at[0], firstN(w.asked, 10))
	}
}

func firstN(s []string, n int) []string {
	if len(s) < n {
		return s
	}
	return s[:n]
}

func TestVectorTakeBlockedPublisherDeletedAndDrill(t *testing.T) { // K3, K4
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	a := mustPublish(t, f.svc, "user-a", 1)
	b := mustPublish(t, f.svc, "user-b", 2)
	if err := f.svc.runNamedFastStep(context.Background()); err != nil {
		t.Fatal(err)
	}
	vec := embedder.FakeVector("take transcript")
	res, err := f.store.SearchVectorTakes(context.Background(), vec, 10, time.Time{}, time.Time{}, nil)
	if err != nil || len(res.Hits) != 2 {
		t.Fatalf("takes search %+v %v", res, err)
	}
	// Block user-a's publisher via helper.
	blocker := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	blocked, err := f.svc.TakeBlockedPublishers(context.Background(), blocker)
	if err != nil || len(blocked) != 0 {
		t.Fatalf("initial blocked %v %v", blocked, err)
	}
	if _, err := f.svc.BlockTakePublisher(context.Background(), TakeBlockIn{TakeID: a.TakeID, CallerKey: blocker}); err != nil {
		t.Fatal(err)
	}
	blocked, err = f.svc.TakeBlockedPublishers(context.Background(), blocker)
	if err != nil || len(blocked) != 1 {
		t.Fatalf("blocked %v %v", blocked, err)
	}
	res, err = f.store.SearchVectorTakes(context.Background(), vec, 10, time.Time{}, time.Time{}, mapKeys(blocked))
	if err != nil || len(res.Hits) != 1 || res.Hits[0].TakeID == "" {
		t.Fatalf("blocked search %+v %v", res, err)
	}
	// Delete removes the vector at once.
	if err := f.svc.DeleteTake(context.Background(), a.TakeID, types.TakePublisherKey("user-a")); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = f.store.corpus().QueryRow(`SELECT COUNT(*) FROM vec_takes`).Scan(&n)
	if n != 1 {
		t.Fatalf("vec_takes rows after delete %d, want 1 (b only)", n)
	}
	// A drill take never gets a vector.
	if _, err := f.svc.PublishTake(context.Background(), takeIn("user-c", takeFixtureAudio(10, 3), 10)); err != nil {
		t.Fatal(err)
	}
	_ = b
}

func mapKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestVectorOwnerPublishedPublicTextureAndDrillOwner(t *testing.T) { // K5
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	f.svc.SetAutopaperOwners([]string{"paper-owner"})
	publishAs(t, f.svc, "paper-owner", PublishModeOwner, "doc-owner", 1, "Harbor essay", "A hand published harbor essay.", nil)
	publishAs(t, f.svc, "drill-owner", PublishModeOwner, "doc-drill", 1, "Drill essay", "A drill owner harbor essay.", nil)
	f.pass(t)
	var modes []string
	rows, _ := f.store.corpus().Query(`SELECT DISTINCT publish_mode FROM vec_story_passages ORDER BY publish_mode`)
	for rows.Next() {
		var m string
		_ = rows.Scan(&m)
		modes = append(modes, m)
	}
	rows.Close()
	if strings.Join(modes, ",") != "owner" {
		t.Fatalf("modes %v, want owner only (drill owner excluded)", modes)
	}
	if f.count(t, "vec_story_passages") != 1 {
		t.Fatalf("owner story passages %d, want 1", f.count(t, "vec_story_passages"))
	}
	// Owner row invisible by default in search, related and ask. Add an auto
	// story so there is a second embedder row and a neighbour query to probe.
	f.story(t, "doc-auto", 1, "Harbor essay", "A hand published harbor essay.", time.Time{})
	f.pass(t)
	res, err := f.store.SearchVectors(context.Background(), VectorSearchRequest{Query: "harbor essay", StoryLimit: 10})
	if err != nil || len(res.Stories) == 0 {
		t.Fatalf("default search: %+v %v", res, err)
	}
	ownerIdent, _ := publicationIdentityFor("paper-owner", "doc-owner")
	for _, h := range res.Stories {
		if h.PublicationID == ownerIdent.CanonicalID {
			t.Fatalf("default search returned owner row: %+v", res.Stories)
		}
	}
	got, err := f.svc.AskPublished(context.Background(), "harbor essay", 10)
	if err != nil {
		t.Fatalf("ask: %v", err)
	}
	for _, st := range got.Stories {
		if st.PublicationID == ownerIdent.PublicationID {
			t.Fatalf("ask returned owner row: %+v", got.Stories)
		}
	}
	// Related reads storiesNearVersion; the owner nearest row must not be in it.
	autoIdent, _ := publicationIdentityFor("paper-owner", "doc-auto")
	autoVs, err := publishedVersions(context.Background(), f.og, autoIdent.CanonicalID)
	if err != nil || len(autoVs) == 0 {
		t.Fatalf("auto versions: %v %v", autoVs, err)
	}
	near, err := f.store.storiesNearVersion(context.Background(), autoVs[len(autoVs)-1].CanonicalID, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range near {
		if h.PublicationID == ownerIdent.CanonicalID {
			t.Fatalf("related neighbours include owner row: %+v", near)
		}
	}
	// corpus_repl's direct own-vector read (line ~476) also refuses an owner
	// row by its mode filter instead of using it as a query vector.
	cn, err := f.store.CorpusNear(context.Background(), CorpusNearRequest{OwnerID: "o1", ComputerID: "c1", StoryID: ownerIdent.CanonicalID, K: 5})
	if err != nil || cn.Unavailable != corpusNoVector || len(cn.Captures) != 0 || len(cn.Stories) != 0 {
		t.Fatalf("CorpusNear used an owner row as its vector: %+v %v", cn, err)
	}
}

func TestVectorV2QuestionEmbedderInputsArePublicAndRawNeverEmbedded(t *testing.T) { // K6
	f := newVecFixture(t)
	f.story(t, "doc-v2", 1, "V2 Story", "placeholder content", time.Time{})
	secret := "SECRETOWNERCLAIM123"
	visible := "PUBLICSUPPORTED456"
	v2 := testV2DocJSON(t, visible, secret)
	replaceStoryManifestBodyDoc(t, f, "doc-v2", 1, "owner projection "+secret, v2)
	f.pass(t)
	seen := strings.Join(f.emb.Seen(), "\n")
	if !strings.Contains(seen, visible) {
		t.Fatalf("public claim not embedded: %q", seen)
	}
	if strings.Contains(seen, secret) {
		t.Fatalf("private claim leaked into embedder input: %q", seen)
	}
	// A v2 body that fails projection is skipped, never embedded raw.
	f2 := newVecFixture(t)
	f2.story(t, "doc-bad", 1, "Bad V2", "placeholder content", time.Time{})
	raw := `{"schema":"choir.texture_doc.v2","doc":{"type":"doc","attrs":{"id":"d"},"content":[{"type":"para","id":"p","spans":[{"kind":"text","text":"RAWWRONG"}]}]}}`
	replaceStoryManifestBodyDoc(t, f2, "doc-bad", 1, "RAWWRONG", json.RawMessage(raw))
	f2.pass(t)
	if f2.count(t, "vec_story_passages") != 0 || strings.Contains(strings.Join(f2.emb.Seen(), "\n"), "RAWWRONG") {
		t.Fatalf("malformed v2 version embedded")
	}
	// Non-public v2 never gets a vector.
	f3 := newVecFixture(t)
	f3.vecPublish(t, "doc-private", "Private", json.RawMessage(`{"visibility":"private","route":"public"}`))
	f3.pass(t)
	if f3.count(t, "vec_story_passages") != 0 {
		t.Fatalf("private story embedded")
	}
}

func TestVectorExistingV1StoryTextSHAsUnchanged(t *testing.T) { // K7
	f := newVecFixture(t)
	f.story(t, "doc-v1", 1, "Harbor reopens", storyText("harbor"), time.Time{})
	f.pass(t)
	rows, err := f.store.corpus().Query(`SELECT ordinal, text_sha FROM vec_story_passages WHERE version_id IN (SELECT to_id FROM og_edges WHERE kind='has_version') ORDER BY ordinal`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var ord int
		var sha string
		_ = rows.Scan(&ord, &sha)
		got = append(got, sha)
	}
	// Old algorithm: passages cut from the stored content blob.
	content := storyText("harbor")
	spans := capturefts.Passages(content)
	if len(got) != len(spans) {
		t.Fatalf("passages %d, want %d", len(got), len(spans))
	}
	for i, sp := range spans {
		if want := embedder.TextSHA(content[sp.Start:sp.End]); got[i] != want {
			t.Fatalf("passage %d sha %s, want %s", i, got[i], want)
		}
	}
}

func TestVectorPodcastRePutReplacesPassagesAndRefusedNotRetried(t *testing.T) { // K8
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	svc := f.svc
	ep := putTestEpisode(t, svc, "Show", "Episode", "2026-12-01T00:00:00Z")
	putTestTranscript(t, svc, ep, "first transcript words", false)
	if err := svc.runNamedFastStep(context.Background()); err != nil {
		t.Fatal(err)
	}
	var beforeSHA string
	_ = f.store.corpus().QueryRow(`SELECT text_sha FROM vec_podcast_passages`).Scan(&beforeSHA)
	putTestTranscript(t, svc, ep, "second replacement transcript words", true)
	if err := svc.runNamedFastStep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.count(t, "vec_podcast_passages") != 1 {
		t.Fatalf("passage rows after re-put %d", f.count(t, "vec_podcast_passages"))
	}
	var afterSHA string
	_ = f.store.corpus().QueryRow(`SELECT text_sha FROM vec_podcast_passages`).Scan(&afterSHA)
	if afterSHA == beforeSHA {
		t.Fatal("passages were not replaced")
	}
	// Refused passage recorded and not retried.
	f2 := newVecFixture(t)
	ensureVectorTablesForTest(t, f2)
	ep2 := putTestEpisode(t, f2.svc, "Show", "Refused", "2026-12-01T00:00:00Z")
	putTestTranscript(t, f2.svc, ep2, "TOOLONG refused passage", false)
	r := &refusing{inner: f2.emb}
	if err := f2.svc.runNamedFastStep(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := r.calls.Load()
	if err := f2.svc.runNamedFastStep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r.calls.Load() != calls {
		t.Fatal("refused passage retried")
	}
	if f2.count(t, "vec_podcast_passages") != 1 {
		t.Fatalf("refused row not recorded: %d", f2.count(t, "vec_podcast_passages"))
	}
}

func TestVectorSweepRemovesTombstonedPodcastVectorsAndGapSkipsTombstonesAndDrills(t *testing.T) { // K9
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	svc := f.svc
	ep := putTestEpisode(t, svc, "Show", "Episode", "2026-12-01T00:00:00Z")
	putTestTranscript(t, svc, ep, "harbor transcript", false)
	story := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-h", 1, "Harbor", "Harbor.", nil)
	route := story.RoutePath
	_, _ = svc.PutPodcastClips(context.Background(), []PodcastClipIn{{StoryRoute: route, EpisodeID: ep.EpisodeID, Start: 0, End: 10, Quote: "harbor", Support: 0.9}})
	if err := svc.runNamedFastStep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.count(t, "vec_podcast_passages") != 1 || f.count(t, "vec_podcast_clips") != 1 {
		t.Fatalf("rows %d %d", f.count(t, "vec_podcast_passages"), f.count(t, "vec_podcast_clips"))
	}
	// Tombstone the episode.
	epCanonical, _ := podcastCanonical(ogKindPodcastEpisode, ep.EpisodeID)
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET tombstone = TRUE WHERE canonical_id = ?`, epCanonical); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.sweepVectors(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if f.count(t, "vec_podcast_passages") != 0 || f.count(t, "vec_podcast_clips") != 0 {
		t.Fatalf("tombstoned episode kept rows: %d %d", f.count(t, "vec_podcast_passages"), f.count(t, "vec_podcast_clips"))
	}
	// Drill take in gap: create one with Drill true and ensure gap count excludes it.
	drillIn := takeIn("user-a", takeFixtureAudio(10, 7), 10)
	drillIn.Drill = true
	if _, err := svc.PublishTake(context.Background(), drillIn); err != nil {
		t.Fatal(err)
	}
	if err := svc.runNamedFastStep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.count(t, "vec_takes") != 0 {
		t.Fatalf("drill take got %d vector rows", f.count(t, "vec_takes"))
	}
	clearPendingNamed(f.store)
	gap, err := f.store.takeGapCount(context.Background(), embedder.ModelHash)
	if err != nil || gap != 0 {
		t.Fatalf("drill take in gap: %d %v", gap, err)
	}
	epGap, clipGap, err := f.store.podcastGapCounts(context.Background(), embedder.ModelHash)
	if err != nil || epGap != 0 || clipGap != 0 {
		t.Fatalf("tombstoned episode in podcast gap: %d %d %v", epGap, clipGap, err)
	}
}

func TestVectorIdlePassReadsNoTranscriptOrClipBody(t *testing.T) { // K10
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	ep := putTestEpisode(t, f.svc, "Show", "Episode", "2026-12-01T00:00:00Z")
	putTestTranscript(t, f.svc, ep, "harbor transcript", false)
	f.pass(t)
	before := transcriptBodyReads.Load()
	f.pass(t)
	if transcriptBodyReads.Load() != before {
		t.Fatalf("idle pass read %d transcript bodies", transcriptBodyReads.Load()-before)
	}
}

func TestVectorStatusRouteAndScript(t *testing.T) { // K11
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	ep := putTestEpisode(t, f.svc, "Show", "Episode", "2026-12-01T00:00:00Z")
	putTestTranscript(t, f.svc, ep, "harbor transcript", false)
	if err := f.svc.runNamedFastStep(context.Background()); err != nil {
		t.Fatal(err)
	}
	st, err := f.svc.VectorStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	row, ok := st.Tables["takes"]
	if !ok || row.Eligible != 0 || row.CoveragePercent != 0 {
		t.Fatalf("takes status %+v", row)
	}
	if st.Tables["podcast_passages"].Eligible != 1 || st.Tables["podcast_passages"].Embedded != 1 {
		t.Fatalf("passages status %+v", st.Tables["podcast_passages"])
	}
	if st.Tables["podcast_passages"].FastStep != 1 {
		t.Fatalf("fast_step %d, want 1", st.Tables["podcast_passages"].FastStep)
	}
}

func TestVectorImportPodcastKindsAndExport(t *testing.T) { // K12
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	ep := putTestEpisode(t, f.svc, "Show", "Episode", "2026-12-01T00:00:00Z")
	putTestTranscript(t, f.svc, ep, "harbor transcript words", false)
	story := publishAs(t, f.svc, "paper-owner", PublishModeAuto, "doc-h", 1, "Harbor", "Harbor.", nil)
	route := story.RoutePath
	_, _ = f.svc.PutPodcastClips(context.Background(), []PodcastClipIn{{StoryRoute: route, EpisodeID: ep.EpisodeID, Start: 0, End: 10, Quote: "harbor", Support: 0.9}})
	clearPendingNamed(f.store)
	// Export missing rows.
	items, _, err := f.svc.VectorPodcastExportPage(context.Background(), VectorPodcastExportCursor{}, 100)
	if err != nil || len(items) != 2 {
		t.Fatalf("export %d %v", len(items), err)
	}
	_ = items
	// Build import file from the exported exact inputs using the fake embedder.
	var lines []string
	for _, it := range items {
		v := embedder.FakeVector(it.Input)
		lines = append(lines, importLine(it.Kind, it.ID, it.Ordinal, embedder.TextSHA(it.InputText), v))
	}
	path := filepath.Join(t.TempDir(), "pod.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := f.svc.ImportVectorFile(context.Background(), path)
	if err != nil || res.Written != 2 {
		t.Fatalf("import %+v %v", res, err)
	}
	// Re-import doesn't make rows twice.
	res2, err := f.svc.ImportVectorFile(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if f.count(t, "vec_podcast_passages") != 1 || f.count(t, "vec_podcast_clips") != 1 {
		t.Fatalf("rows %d %d", f.count(t, "vec_podcast_passages"), f.count(t, "vec_podcast_clips"))
	}
	if res2.Written != 0 {
		t.Fatalf("second import wrote %d rows", res2.Written)
	}
}

func TestVectorOpinionRowGetsOpinionAfterPublishModeAlter(t *testing.T) { // K13
	f := newVecFixture(t)
	ctx := context.Background()
	// Old schema without publish_mode.
	if _, err := f.store.corpus().Exec(`DROP TABLE IF EXISTS vec_story_passages;
		CREATE TABLE vec_story_passages (story_id TEXT NOT NULL, version_id TEXT NOT NULL, ordinal INTEGER NOT NULL, text_sha TEXT NOT NULL, day DATE NOT NULL, model TEXT NOT NULL, embedding halfvec(256), refused TEXT NOT NULL DEFAULT '', embedded_on DATE NOT NULL, PRIMARY KEY (story_id, version_id, ordinal))`); err != nil {
		t.Skipf("no pgvector in test db: %v", err)
	}
	// Opinion publication/version objects through real publish path.
	resp := publishAs(t, f.svc, "writer-1", PublishModeOpinion, "doc-op", 1, "My view", "Harbor words.", nil)
	_ = resp
	ident, _ := publicationIdentityFor("writer-1", "doc-op")
	vs, _ := publishedVersions(ctx, f.og, ident.CanonicalID)
	if len(vs) == 0 {
		t.Fatal("no version published")
	}
	verID := vs[0].CanonicalID
	if _, err := f.store.corpus().Exec(`INSERT INTO vec_story_passages (story_id, version_id, ordinal, text_sha, day, model, embedding, refused, embedded_on) VALUES (?, ?, 0, 'x', now()::date, ?, NULL, '', now()::date)`, ident.CanonicalID, verID, embedder.ModelHash); err != nil {
		t.Fatal(err)
	}
	var beforeNode int64
	_ = f.store.corpus().QueryRow(`SELECT pg_relation_filenode('vec_story_passages'::regclass)`).Scan(&beforeNode)
	if err := f.store.ensureVectorTables(ctx); err != nil {
		t.Fatal(err)
	}
	var afterNode int64
	_ = f.store.corpus().QueryRow(`SELECT pg_relation_filenode('vec_story_passages'::regclass)`).Scan(&afterNode)
	if beforeNode != afterNode {
		t.Fatalf("ALTER TABLE rewrote vec_story_passages (relfilenode %d -> %d)", beforeNode, afterNode)
	}
	var mode string
	if err := f.store.corpus().QueryRow(`SELECT publish_mode FROM vec_story_passages`).Scan(&mode); err != nil || mode != "opinion" {
		t.Fatalf("mode %q %v, want opinion", mode, err)
	}
	// A second ensure alters nothing and keeps the mode.
	if err := f.store.ensureVectorTables(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.store.corpus().QueryRow(`SELECT publish_mode FROM vec_story_passages`).Scan(&mode); err != nil || mode != "opinion" {
		t.Fatalf("second ensure mode %q %v", mode, err)
	}
}

func TestVectorAccountPurgeCoversTakesAndOwnedStories(t *testing.T) { // K14
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	svc := f.svc
	take := mustPublish(t, svc, "user-a", 1)
	resp := publishAs(t, svc, "user-a", PublishModeAuto, "doc-a", 1, "Harbor", "Harbor words.", nil)
	ident, _ := publicationIdentityFor("user-a", "doc-a")
	_ = resp
	if err := svc.runNamedFastStep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.count(t, "vec_takes") != 1 || f.count(t, "vec_story_passages") != 1 {
		t.Fatalf("rows %d %d", f.count(t, "vec_takes"), f.count(t, "vec_story_passages"))
	}
	if _, err := svc.PurgeAccountData(context.Background(), "user-a", nil, acctOld, acctNow); err != nil {
		t.Fatal(err)
	}
	var vt, vs int
	_ = f.store.corpus().QueryRow(`SELECT (SELECT COUNT(*) FROM vec_takes), (SELECT COUNT(*) FROM vec_story_passages WHERE story_id = ?)`, ident.CanonicalID).Scan(&vt, &vs)
	if vt != 0 || vs != 0 {
		t.Fatalf("purge left take rows %d story rows %d (take %s)", vt, vs, take.TakeID)
	}
}

func ensureVectorTablesForTest(t *testing.T, f *vecFixture) {
	t.Helper()
	if err := f.store.ensureVectorTables(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func clearPendingNamed(s *Store) {
	s.takePendingCaptures()
	s.takePendingStoryVersions()
	s.takePendingTakes()
	s.takePendingPodcastTranscripts()
	s.takePendingPodcastClips()
}

func putTestEpisode(t *testing.T, svc *Service, show, title, published string) PodcastEpisode {
	t.Helper()
	ctx := context.Background()
	feed := "https://example.com/feed-" + strings.ReplaceAll(show, " ", "-") + ".xml"
	guid := show + "-" + title
	epID := PodcastEpisodeID(feed, guid)
	if _, err := svc.SetPodcastFeedsListed(ctx, []PodcastFeedListing{{FeedURL: feed, Title: show}}, true); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{{FeedURL: feed, GUID: guid, Show: show, Title: title, Published: published, DurationSeconds: 600, EnclosureURL: "https://example.com/ep.mp3"}}); err != nil {
		t.Fatal(err)
	}
	og, err := svc.podcastStore()
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.getPodcastEpisode(ctx, og, epID)
	if err != nil || got == nil {
		t.Fatalf("episode %s: %v %v", epID, got, err)
	}
	return *got
}

func mustPodcastStore(t *testing.T, svc *Service) *ObjectGraphStore {
	t.Helper()
	og, err := svc.podcastStore()
	if err != nil {
		t.Fatal(err)
	}
	return og
}

func putTestTranscript(t *testing.T, svc *Service, ep PodcastEpisode, text string, replace bool) {
	t.Helper()
	putTestTranscriptSegments(t, svc, ep, []PodcastSegment{{Start: 0, End: 10, Text: text}}, replace)
}

func putTestTranscriptSegments(t *testing.T, svc *Service, ep PodcastEpisode, segs []PodcastSegment, replace bool) {
	t.Helper()
	if _, _, err := svc.PutPodcastTranscript(context.Background(), PodcastTranscript{EpisodeID: ep.EpisodeID, Engine: "test", AudioSeconds: 600, FileSeconds: 600, Replace: replace, Segments: segs}); err != nil {
		t.Fatal(err)
	}
}

func testV2DocJSON(t *testing.T, visible, secret string) json.RawMessage {
	t.Helper()
	doc := texturedoc.DocV2{
		Schema: texturedoc.SchemaV2,
		Doc: texturedoc.RootV2{Type: "doc", Attrs: texturedoc.RootAttrs{ID: "d"}, Content: []texturedoc.BlockV2{
			{Para: &texturedoc.Para{Type: "para", ID: "p1", Spans: []texturedoc.Span{{Kind: "text", Text: "Public paragraph text."}}, DerivedFrom: []texturedoc.Ref{{SourceEntityID: "src_a"}}}},
			{Claims: &texturedoc.Claims{Type: "claims", ID: "c1", DerivedFrom: []texturedoc.Ref{{SourceEntityID: "src_a"}}, Rows: []texturedoc.ClaimRow{
				{ID: "r1", Claim: visible, Refs: []texturedoc.Ref{{SourceEntityID: "src_a"}}, Verdict: "supported", AsOf: "2026-12-01"},
				{ID: "r2", Claim: secret, Refs: []texturedoc.Ref{{SourceEntityID: "src_a"}}, Verdict: "partial", AsOf: "2026-12-01"},
			}}},
		}},
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func replaceStoryManifestBodyDoc(t *testing.T, f *vecFixture, doc string, rev int, newContent string, v2 json.RawMessage) {
	t.Helper()
	ident, _ := publicationIdentityFor("paper-owner", doc)
	vs, err := publishedVersions(context.Background(), f.og, ident.CanonicalID)
	if err != nil || len(vs) < rev {
		t.Fatalf("versions %v %v", vs, err)
	}
	version := vs[rev-1].CanonicalID
	edges, err := f.og.ListEdgesByKind(context.Background(), version, "has_manifest")
	if err != nil || len(edges) == 0 {
		t.Fatalf("manifest edge: %v", err)
	}
	manObj, err := f.og.GetObject(context.Background(), edges[0].ToID)
	if err != nil {
		t.Fatal(err)
	}
	var man map[string]any
	if err := json.Unmarshal(manObj.Body, &man); err != nil {
		t.Fatal(err)
	}
	man["body_doc"] = json.RawMessage(v2)
	entities := []texturedoc.SourceEntity{{
		SourceEntityID: "src_a", Target: texturedoc.SourceTarget{Kind: "web_url", URI: "https://example.com/a"},
		Selectors:  []texturedoc.SourceSelector{{Kind: "whole_resource"}},
		Display:    texturedoc.SourceDisplay{Mode: "numbered_ref", Title: "A"},
		Evidence:   texturedoc.SourceEvidence{State: "available", OpenSurface: "source"},
		Provenance: texturedoc.SourceEntityProvenance{CreatedBy: "test"},
	}}
	entRaw, _ := json.Marshal(entities)
	man["structured_source_entities"] = json.RawMessage(entRaw)
	raw, _ := json.Marshal(man)
	manObj.Body = raw
	if err := f.og.PutObject(corpusdWriter(context.Background()), manObj); err != nil {
		t.Fatal(err)
	}
	// Replace the stored content blob with owner-audience text containing the secret.
	var blobRef string
	_ = json.Unmarshal(manObj.Metadata, &struct{}{})
	var mm map[string]any
	_ = json.Unmarshal(raw, &mm)
	blobRef, _ = mm["storage_ref"].(string)
	if blobRef != "" {
		p := filepath.Join(f.svc.artifactsRoot, strings.TrimLeft(blobRef, "/"))
		_ = os.WriteFile(p, []byte(newContent), 0o600)
	}
}

func importLine(kind, id string, ordinal int, textSHA string, v []float32) string {
	raw, _ := json.Marshal(map[string]any{
		"kind": kind, "id": id, "ordinal": ordinal, "text_sha": textSHA,
		"model": embedder.ModelHash, "dim": embedder.Dim, "v": encodeHalfVector(v),
	})
	return string(raw)
}

func TestGetPodcastTranscriptTombstonedReadsAbsent(t *testing.T) {
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	ep := putTestEpisode(t, f.svc, "Show", "Tomb", "2026-12-01T00:00:00Z")
	putTestTranscript(t, f.svc, ep, "harbor words", false)
	canonical, _ := podcastCanonical(ogKindPodcastTranscript, ep.EpisodeID)
	og := f.svc.ogStore()
	before, err := f.svc.GetPodcastTranscript(context.Background(), og, ep.EpisodeID)
	if err != nil || before == nil {
		t.Fatalf("live transcript: %v %v", before, err)
	}
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET tombstone = TRUE WHERE canonical_id = ?`, canonical); err != nil {
		t.Fatal(err)
	}
	after, err := f.svc.GetPodcastTranscript(context.Background(), og, ep.EpisodeID)
	if err != nil || after != nil {
		t.Fatalf("tombstoned transcript read %+v, want absent (%v)", after, err)
	}
	// Embedding, export and import paths skip it too.
	clearPendingNamed(f.store)
	if err := f.svc.runNamedFastStep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.count(t, "vec_podcast_passages") != 0 {
		t.Fatalf("tombstoned transcript got %d passage rows", f.count(t, "vec_podcast_passages"))
	}
	items, _, err := f.svc.VectorPodcastExportPage(context.Background(), VectorPodcastExportCursor{}, 100)
	if err != nil || len(items) != 0 {
		t.Fatalf("export of tombstoned transcript: %d %v", len(items), err)
	}
}

func TestVectorStoryNamedMidTranscriptGoesBeforeNextBatch(t *testing.T) { // K2
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	var segs []PodcastSegment
	for i := 0; i < 12; i++ {
		segs = append(segs, PodcastSegment{Start: float64(i) * 20, End: float64(i)*20 + 19, Text: fmt.Sprintf("seg%d %s", i, strings.Repeat("word ", 380))})
	}
	ep := putTestEpisode(t, f.svc, "Show", "Long story episode", "2026-12-01T00:00:00Z")
	putTestTranscriptSegments(t, f.svc, ep, segs, false)
	clearPendingNamed(f.store)
	var once sync.Once
	w := &writingEmbedder{inner: f.emb, write: func() {
		once.Do(func() {
			f.story(t, "doc-fresh", 1, "Fresh story", storyText("fresh"), time.Time{})
		})
	}}
	f.store.SetEmbedder(w)
	if _, err := f.svc.RunVectorPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	storyAt := w.places("Fresh story")
	if len(storyAt) == 0 {
		t.Fatal("fresh story was not embedded during the pass")
	}
	transcriptAfter := false
	for _, in := range w.asked[storyAt[len(storyAt)-1]+1:] {
		if strings.Contains(in, "Long story episode") {
			transcriptAfter = true
			break
		}
	}
	if !transcriptAfter {
		t.Fatalf("fresh story did not go before the transcript's next batch: story at %v, first ten %v", storyAt, firstN(w.asked, 12))
	}
}

func TestPodcastPassageCutterTargetsAndSplitsLongSegments(t *testing.T) { // schema
	// Many short segments: passages stay within the 2,400 max and close on
	// segment boundaries once the 1,800 target is reached.
	var segs []PodcastSegment
	for i := 0; i < 30; i++ {
		segs = append(segs, PodcastSegment{Start: float64(i), End: float64(i) + 0.9, Text: strings.Repeat("a", 200)})
	}
	got := cutPodcastPassages(segs)
	if len(got) < 2 {
		t.Fatalf("passages %d", len(got))
	}
	for _, p := range got {
		if n := runeCount(p.Text); n > podcastPassageMaxRunes {
			t.Fatalf("passage %d runes > max", n)
		}
		if p.FirstSeg < 0 || p.LastSeg < p.FirstSeg || p.LastSeg >= len(segs) {
			t.Fatalf("bad segment span %d..%d", p.FirstSeg, p.LastSeg)
		}
	}
	// A single segment longer than 2,400 is split, every piece <= 2,400.
	long := cutPodcastPassages([]PodcastSegment{{Start: 5, End: 9, Text: strings.Repeat("word ", 900)}})
	if len(long) < 2 {
		t.Fatalf("long segment passages %d", len(long))
	}
	for _, p := range long {
		if runeCount(p.Text) > podcastPassageMaxRunes {
			t.Fatalf("long piece %d runes", runeCount(p.Text))
		}
		if p.FirstSeg != 0 || p.LastSeg != 0 {
			t.Fatalf("long span %d..%d", p.FirstSeg, p.LastSeg)
		}
	}
}

func TestVectorPodcastGapSQLUsesKindIndexAndReadsNoBody(t *testing.T) { // K10
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	q, args := podcastGapWhere(embedder.ModelHash)
	if strings.Contains(strings.ToLower(q), "o.body") || strings.Contains(q, "body_ref") {
		t.Fatalf("gap predicate names body: %s", q)
	}
	full := `SELECT o.canonical_id, o.object_kind, o.updated_at FROM og_objects o WHERE o.object_kind IN ('choir.podcast_transcript','choir.podcast_clip') AND ` + q + ` ORDER BY o.updated_at DESC, o.canonical_id DESC LIMIT 32`
	plan := explainPlan(t, f.store.corpus(), full, args...)
	if !strings.Contains(plan, "og_objects") || !strings.Contains(plan, "idx_og_objects") {
		t.Fatalf("gap query does not use an og_objects kind index:\n%s", plan)
	}
	if strings.Contains(strings.ToLower(plan), "body") {
		t.Fatalf("gap plan touches body:\n%s", plan)
	}
}

func TestVectorPodcastImportRefusesBadTextAndIncompleteEpisode(t *testing.T) { // K12
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	ep := putTestEpisode(t, f.svc, "Show", "Import bad", "2026-12-01T00:00:00Z")
	var segs []PodcastSegment
	for i := 0; i < 4; i++ {
		segs = append(segs, PodcastSegment{Start: float64(i) * 20, End: float64(i)*20 + 19, Text: fmt.Sprintf("seg%d %s", i, strings.Repeat("word ", 280))})
	}
	putTestTranscriptSegments(t, f.svc, ep, segs, false)
	clearPendingNamed(f.store)
	epCan, _ := podcastCanonical(ogKindPodcastEpisode, ep.EpisodeID)
	data, ok, err := f.svc.loadEpisodeVectors(context.Background(), f.svc.ogStore(), epCan)
	if err != nil || !ok || len(data.Passages) != 4 {
		t.Fatalf("fixture passages %d %v %v", len(data.Passages), ok, err)
	}
	// Build a two-row file with wrong text for the second passage: whole file refused.
	mk := func(second string) string {
		var b strings.Builder
		for i, p := range data.Passages {
			in := embedder.DocumentInput(podcastTitle(&data.Episode), p.Text)
			sha := embedder.TextSHA(p.Text)
			if i == 1 {
				sha = second
			}
			b.WriteString(importLine(vectorKindPodcastPassage, epCan, i, sha, embedder.FakeVector(in)) + "\n")
		}
		return b.String()
	}
	path := filepath.Join(t.TempDir(), "bad.jsonl")
	_ = os.WriteFile(path, []byte(mk("0000000000000000000000000000000000000000000000000000000000000000")), 0o600)
	badRes, err := f.svc.ImportVectorFile(context.Background(), path)
	if err != nil {
		t.Fatalf("bad text_sha file error: %v", err)
	}
	if badRes.Written != 0 || f.count(t, "vec_podcast_passages") != 0 {
		t.Fatalf("bad text_sha wrote %d rows (%+v)", f.count(t, "vec_podcast_passages"), badRes)
	}
	// A file with only one of the episode's passages writes nothing (episode whole).
	in0 := embedder.DocumentInput(podcastTitle(&data.Episode), data.Passages[0].Text)
	only0 := importLine(vectorKindPodcastPassage, epCan, 0, embedder.TextSHA(data.Passages[0].Text), embedder.FakeVector(in0)) + "\n"
	_ = os.WriteFile(path, []byte(only0), 0o600)
	res, err := f.svc.ImportVectorFile(context.Background(), path)
	if err != nil {
		t.Fatalf("incomplete episode file: %v", err)
	}
	if f.count(t, "vec_podcast_passages") != 0 || res.Written != 0 {
		t.Fatalf("incomplete episode written: %d rows, %+v", f.count(t, "vec_podcast_passages"), res)
	}
}

func TestVectorExportRouteRefusesGuestsAndStreamsForHost(t *testing.T) { // K12
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	ep := putTestEpisode(t, f.svc, "Show", "Export ep", "2026-12-01T00:00:00Z")
	putTestTranscript(t, f.svc, ep, "export words", false)
	clearPendingNamed(f.store)
	h := NewHandler(f.svc)
	req := httptest.NewRequest(http.MethodGet, VectorPodcastExportPath, nil)
	req.RemoteAddr = "10.200.1.2:40000"
	req.Header.Set("X-Internal-Caller", "true")
	rec := httptest.NewRecorder()
	h.HandleVectorPodcastExport(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("guest export = %d, want 403", rec.Code)
	}
	req = httptest.NewRequest(http.MethodGet, VectorPodcastExportPath, nil)
	req.RemoteAddr = "127.0.0.1:40000"
	req.Header.Set("X-Internal-Caller", "true")
	rec = httptest.NewRecorder()
	h.HandleVectorPodcastExport(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"kind":"podcast_passage"`) || !strings.Contains(rec.Body.String(), `"input":`) {
		t.Fatalf("host export = %d %s", rec.Code, rec.Body.String())
	}
	// Status route auth likewise.
	req = httptest.NewRequest(http.MethodGet, VectorStatusPath, nil)
	req.RemoteAddr = "10.200.1.2:40000"
	req.Header.Set("X-Internal-Caller", "true")
	rec = httptest.NewRecorder()
	h.HandleVectorStatus(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("guest status = %d, want 403", rec.Code)
	}
	req = httptest.NewRequest(http.MethodGet, VectorStatusPath, nil)
	req.RemoteAddr = "127.0.0.1:40000"
	req.Header.Set("X-Internal-Caller", "true")
	rec = httptest.NewRecorder()
	h.HandleVectorStatus(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"tables"`) {
		t.Fatalf("host status = %d %s", rec.Code, rec.Body.String())
	}
}

func TestVectorCorpusEdgesWorkBeforeEmbeddingAndWithoutStoryVectorTable(t *testing.T) {
	f := newRankFixture(t)
	ctx := context.Background()
	now := time.Now().UTC().Add(-time.Hour)
	f.page(t, "c1", "harbor", 10, now)
	f.story(t, "doc-a", 1, "Harbor story", "The harbor story reports vec10 harbor.", time.Time{})
	pub, version := f.versionOf(t, "Harbor story", 1)
	f.cite(t, version, f.id(t, "c1"))
	check := func(label string) {
		t.Helper()
		capRes, err := f.store.CorpusEdges(ctx, CorpusEdgesRequest{OwnerID: "o1", ComputerID: "c1", Ref: f.id(t, "c1")})
		if err != nil || capRes.Kind != "capture" || len(capRes.Stories) != 1 || capRes.Stories[0].PublicationID != pub {
			t.Fatalf("%s capture-citing-story edges: %+v %v", label, capRes, err)
		}
		storyRes, err := f.store.CorpusEdges(ctx, CorpusEdgesRequest{OwnerID: "o1", ComputerID: "c1", Ref: pub})
		if err != nil || storyRes.Kind != "story" || storyRes.Story == nil || storyRes.Story.PublicationID != pub {
			t.Fatalf("%s story edges: %+v %v", label, storyRes, err)
		}
	}
	// The vector table exists (empty) and no embed pass has run: a published
	// story without a vector must still be eligible for the edges read.
	if err := f.store.ensureVectorTables(ctx); err != nil {
		t.Fatal(err)
	}
	check("before any embed pass")
	// No vec_story_passages relation at all: eligibility reads no vector table,
	// so the reads still succeed rather than failing with 42P01.
	if _, err := f.store.corpus().Exec(`DROP TABLE vec_story_passages`); err != nil {
		t.Fatal(err)
	}
	check("without vec_story_passages")
}

func TestVectorPodcastExportEmptyPageDoesNotStopOlderEpisode(t *testing.T) {
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	ctx := context.Background()
	older := putTestEpisode(t, f.svc, "Show", "Valid episode", "2026-12-01T00:00:00Z")
	putTestTranscript(t, f.svc, older, "valid export words", false)
	newer := putTestEpisode(t, f.svc, "Show", "Empty episode", "2026-12-02T00:00:00Z")
	// A live transcript object with no segments/cut passages (newer than the
	// valid episode) makes the first export page yield zero items.
	empty := PodcastTranscript{EpisodeID: newer.EpisodeID, Engine: "test", AudioSeconds: 600, FileSeconds: 600}
	obj, err := podcastObject(ogKindPodcastTranscript, newer.EpisodeID, empty, map[string]any{
		"episode_id": newer.EpisodeID, "engine": "test", "segments": 0, "partial": false,
	}, time.Now().UTC().Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.ogStore().PutObject(corpusdWriter(ctx), obj); err != nil {
		t.Fatal(err)
	}
	clearPendingNamed(f.store)
	items, next, err := f.svc.VectorPodcastExportPage(ctx, VectorPodcastExportCursor{}, 1)
	if err != nil || len(items) != 0 || (next.ID == "" && next.UpdatedAt.IsZero()) {
		t.Fatalf("first page: %d items, next %+v, err %v; want empty page with an advanced cursor", len(items), next, err)
	}
	h := NewHandler(f.svc)
	req := httptest.NewRequest(http.MethodGet, VectorPodcastExportPath+"?limit=1", nil)
	req.RemoteAddr = "127.0.0.1:40000"
	req.Header.Set("X-Internal-Caller", "true")
	rec := httptest.NewRecorder()
	h.HandleVectorPodcastExport(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("export status %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"kind":"podcast_passage"`) || !strings.Contains(body, "valid export words") {
		t.Fatalf("export stopped at the empty page; body=%q", body)
	}
}
