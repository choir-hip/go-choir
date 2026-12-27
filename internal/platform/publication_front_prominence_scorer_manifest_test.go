package platform

// Prominence scorer correction failure list:
//
//	SM1 The scorer's input carries the scores-file overlay's old value instead
//	    of the current version manifest's explicit prominence, so an already
//	    poisoned same-revision cache row is not repaired on a classifier skip.
//	SM2 The repair adds a Jev call although the row's classifier questions are
//	    already answered.
//	SM3 An explicit prominence of 0 is treated as absent through the route,
//	    scores file or overlay.
//	SM4 The public overlay contract changes: before rescoring, the public front
//	    no longer serves the cached row for the renewed revision.
//	SM5 A rescored new revision with no manifest prominence carries an old
//	    overlay value instead of having no score.
//
// Existing absence policy is exercised by
// TestScorerPreservesExistingProminenceWhenManifestAbsent and
// TestApplyStoryProminenceExplicitZeroAndAbsent in internal/frontimportance.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/frontimportance"
)

type prominenceScorerLoop struct {
	t       *testing.T
	svc     *Service
	front   *httptest.Server
	gateway *httptest.Server
	calls   *atomic.Int64
	saw     []FrontStory
	scores  string
}

func countingNoJudge(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req struct {
			Questions map[string]json.RawMessage `json:"questions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		answers := map[string]any{}
		for name := range req.Questions {
			answers[name] = map[string]any{"choice": "no"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": answers})
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func newProminenceScorerLoop(t *testing.T) *prominenceScorerLoop {
	t.Helper()
	store, root := openTestPlatformStore(t)
	svc := NewService(store, filepath.Join(root, "artifacts"), filepath.Join(root, "signing.key"))
	handler := NewHandler(svc)
	loop := &prominenceScorerLoop{
		t:      t,
		svc:    svc,
		scores: filepath.Join(t.TempDir(), "scores.json"),
	}
	loop.front = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		handler.HandleInternalFrontStories(rec, r)
		var page FrontPage
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err == nil {
			loop.saw = page.Stories
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	}))
	t.Cleanup(loop.front.Close)
	loop.gateway, loop.calls = countingNoJudge(t)
	t.Setenv("FRONT_IMPORTANCE_GATEWAY_URL", loop.gateway.URL)
	loop.svc.SetFrontImportancePath(loop.scores)
	return loop
}

func (l *prominenceScorerLoop) publish(n int, prominence *float64) *PublishTextureResponse {
	l.t.Helper()
	res, err := l.svc.PublishTexture(context.Background(), PublishTextureRequest{
		OwnerID:          "paper-owner",
		SourceDocID:      "doc-prom-scorer-manifest",
		SourceRevisionID: fmt.Sprintf("doc-prom-scorer-manifest-rev-%d", n),
		RevisionNumber:   n,
		Title:            "Scorer reads the current manifest",
		Content:          fmt.Sprintf("Body of revision %d.", n),
		RequestedBy:      "paper-owner",
		PublishMode:      PublishModeAuto,
		Prominence:       prominence,
	})
	if err != nil {
		l.t.Fatalf("publish v%d: %v", n, err)
	}
	return res
}

func (l *prominenceScorerLoop) score() {
	l.t.Helper()
	l.saw = nil
	if code := frontimportance.Main([]string{
		"-front-url", l.front.URL + "/internal/platform/publications/front?limit=100",
		"-scores", l.scores, "-pages", "1", "-max-calls", "10",
	}); code != 0 {
		l.t.Fatalf("scorer exit %d", code)
	}
	if len(l.saw) != 1 {
		l.t.Fatalf("scorer was served %d stories, want 1", len(l.saw))
	}
}

func (l *prominenceScorerLoop) served() FrontStory {
	l.t.Helper()
	l.svc.SetFrontImportancePath(l.scores)
	page, err := l.svc.ListFrontStories(context.Background(), 0, "")
	if err != nil || len(page.Stories) != 1 {
		l.t.Fatalf("front = %+v err=%v", page, err)
	}
	return page.Stories[0]
}

// poisonProminence rewrites one scores row to the given revision and
// prominence while keeping its current classifier fields and section answers.
func poisonProminence(t *testing.T, path, publicationID string, revision int, prominence float64) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read scores: %v", err)
	}
	var file map[string]json.RawMessage
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatalf("parse scores file: %v", err)
	}
	var rows map[string]map[string]json.RawMessage
	if err := json.Unmarshal(file["scores"], &rows); err != nil {
		t.Fatalf("parse scores rows: %v", err)
	}
	row := rows[publicationID]
	if row == nil {
		t.Fatalf("scores has no row for %s", publicationID)
	}
	rev, err := json.Marshal(revision)
	if err != nil {
		t.Fatal(err)
	}
	prom, err := json.Marshal(prominence)
	if err != nil {
		t.Fatal(err)
	}
	row["revision"] = rev
	row["prominence"] = prom
	rows[publicationID] = row
	encodedRows, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	file["scores"] = encodedRows
	out, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	writeScores(t, path, string(out))
}

func TestProminenceScorerReadsCurrentManifestIndependentOfOverlay(t *testing.T) { // SM1 SM2 SM4
	loop := newProminenceScorerLoop(t)
	first := loop.publish(1, testFloatPtr(0.8))
	loop.score()
	one := cacheRow(t, loop.scores, first.PublicationID)
	if show(one["prominence"]) != "0.8" || show(one["revision"]) != "1" {
		t.Fatalf("first cache row prominence=%s revision=%s, want 0.8 at 1", show(one["prominence"]), show(one["revision"]))
	}

	next := loop.publish(2, testFloatPtr(0.3))
	if next.PublicationID != first.PublicationID {
		t.Fatalf("publications %s then %s, want one publication", first.PublicationID, next.PublicationID)
	}
	v2 := rawManifest(t, loop.svc, next)
	if show(v2["prominence"]) != "0.3" {
		t.Fatalf("raw manifest v2 prominence=%s, want 0.3", show(v2["prominence"]))
	}
	// Already poisoned at revision 2 with revision 1's value, classifier
	// fields current: the scorer's next pass should ask no questions.
	poisonProminence(t, loop.scores, first.PublicationID, 2, 0.8)

	before := loop.served()
	if before.LatestRevision != 2 || before.Prominence == nil || *before.Prominence != 0.8 {
		t.Fatalf("front before rescore = revision %d prominence %s, want cached 0.8 at revision 2",
			before.LatestRevision, showScore(before.Prominence))
	}
	callsBefore := loop.calls.Load()
	loop.score()
	if got := loop.calls.Load(); got != callsBefore {
		t.Fatalf("same-revision repair asked Jev %d time(s)", got-callsBefore)
	}
	if in := loop.saw[0].Prominence; in == nil || *in != 0.3 {
		t.Fatalf("scorer input prominence = %s, want manifest 0.3, not cached 0.8", showScore(in))
	}
	two := cacheRow(t, loop.scores, first.PublicationID)
	if show(two["prominence"]) != "0.3" || show(two["revision"]) != "2" {
		t.Fatalf("cache row prominence=%s revision=%s, want repaired 0.3 at 2", show(two["prominence"]), show(two["revision"]))
	}
	after := loop.served()
	if after.Prominence == nil || *after.Prominence != 0.3 {
		t.Fatalf("front after rescoring revision 2 = %s, want 0.3", showScore(after.Prominence))
	}
}

func TestProminenceScorerExplicitZeroSurvivesRouteAndCache(t *testing.T) { // SM3 SM4
	loop := newProminenceScorerLoop(t)
	first := loop.publish(1, testFloatPtr(0.8))
	loop.score()
	loop.publish(2, testFloatPtr(0))

	before := loop.served()
	if before.Prominence == nil || *before.Prominence != 0.8 {
		t.Fatalf("front before rescore = %s, want cached 0.8", showScore(before.Prominence))
	}
	loop.score()
	if in := loop.saw[0].Prominence; in == nil || *in != 0 {
		t.Fatalf("scorer input prominence = %s, want explicit 0 present", showScore(in))
	}
	two := cacheRow(t, loop.scores, first.PublicationID)
	if show(two["prominence"]) != "0" {
		t.Fatalf("cache row prominence=%s, want explicit 0 present", show(two["prominence"]))
	}
	after := loop.served()
	if after.Prominence == nil || *after.Prominence != 0 {
		t.Fatalf("front after rescoring explicit 0 = %s, want 0", showScore(after.Prominence))
	}
}

func TestProminenceScorerAbsentManifestDoesNotCarryOldOverlay(t *testing.T) { // SM5 SM4
	loop := newProminenceScorerLoop(t)
	first := loop.publish(1, testFloatPtr(0.8))
	loop.score()
	loop.publish(2, nil)

	before := loop.served()
	if before.Prominence == nil || *before.Prominence != 0.8 {
		t.Fatalf("front before rescore = %s, want cached 0.8", showScore(before.Prominence))
	}
	loop.score()
	if in := loop.saw[0].Prominence; in != nil {
		t.Fatalf("scorer input prominence = %s, want absent", showScore(in))
	}
	two := cacheRow(t, loop.scores, first.PublicationID)
	if show(two["prominence"]) != "absent" {
		t.Fatalf("cache row prominence=%s, want absent for a rescored revision with no manifest value", show(two["prominence"]))
	}
	after := loop.served()
	if after.Prominence != nil {
		t.Fatalf("front after rescoring absent manifest = %s, want absent", showScore(after.Prominence))
	}
}
