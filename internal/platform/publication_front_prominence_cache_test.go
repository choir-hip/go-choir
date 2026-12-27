package platform

// Prominence across two revisions of one publication, through the production
// loop: corpusd's internal front route (manifest, then the scores file
// overlay) -> the front-importance scorer -> scores.json -> the same route.
// Record: docs/problems/front-prominence-is-the-default-probability-2026-12-26.md.
//
// Failure list:
//
//	PC1 After the scorer rescores revision 2, the cache row or the front still
//	    shows revision 1's value although revision 2's manifest declares
//	    another one.
//	PC2 The fixture proves nothing: the raw manifests do not hold the declared
//	    values, or the two revisions are not one publication.
//	PC3 The failure is not the overlay's: it also happens when corpusd does not
//	    read the scores file, or when there is no earlier cache at all.
//
// What a revision with NO declared value should show is not decided. Those
// cases report what the loop does (absent, or revision 1's value carried
// under revision 2's label) and assert nothing about it, except that with no
// earlier cache nothing of revision 1 can appear.
//
// Loopback only: a stand-in gateway answers "no" to every question. No model
// call, no sleep, no outside network.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/frontimportance"
)

// noJudge stands in for the gateway's host judgment route.
func noJudge(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	return srv
}

// cacheRow is one scores.json row as written, key by key.
func cacheRow(t *testing.T, path, publicationID string) map[string]json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read scores: %v", err)
	}
	var file struct {
		Scores map[string]map[string]json.RawMessage `json:"scores"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatalf("parse scores: %v", err)
	}
	row, ok := file.Scores[publicationID]
	if !ok {
		t.Fatalf("scores has no row for %s: %s", publicationID, raw)
	}
	return row
}

// rawManifest is the stored manifest of one published version.
func rawManifest(t *testing.T, svc *Service, res *PublishTextureResponse) map[string]json.RawMessage {
	t.Helper()
	ctx := context.Background()
	versionID, err := publicationVersionCanonicalID("paper-owner", res.PublicationVersionID)
	if err != nil {
		t.Fatalf("version id: %v", err)
	}
	og := NewObjectGraphStore(svc.store)
	edges, err := og.ListEdgesByKind(ctx, versionID, "has_manifest")
	if err != nil || len(edges) != 1 {
		t.Fatalf("manifest edges of %s = %d, err=%v", versionID, len(edges), err)
	}
	obj, err := og.GetObject(ctx, edges[0].ToID)
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(obj.Body, &out); err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	return out
}

func show(raw json.RawMessage) string {
	if raw == nil {
		return "absent"
	}
	return string(raw)
}

func showScore(p *float64) string {
	if p == nil {
		return "absent"
	}
	return fmt.Sprintf("%g", *p)
}

func TestProminenceCacheAcrossRevisions(t *testing.T) {
	const (
		// cached: production. corpusd overlays the file the scorer writes.
		cached = "cached"
		// noOverlay: corpusd reads no scores file; the scorer keeps its own.
		noOverlay = "no-overlay"
		// noCache: revision 2 is scored with no earlier score anywhere.
		noCache = "no-cache"
	)
	var observed []string
	t.Cleanup(func() {
		if len(observed) > 0 {
			t.Logf("observed:\n%s", strings.Join(observed, "\n"))
		}
	})
	gateway := noJudge(t)
	t.Setenv("FRONT_IMPORTANCE_GATEWAY_URL", gateway.URL)

	for _, mode := range []string{cached, noOverlay, noCache} {
		for _, second := range []*float64{testFloatPtr(0.3), nil} {
			arm := "distinct"
			if second == nil {
				arm = "absent"
			}
			t.Run(mode+"/"+arm, func(t *testing.T) {
				store, root := openTestPlatformStore(t)
				svc := NewService(store, filepath.Join(root, "artifacts"), filepath.Join(root, "signing.key"))
				handler := NewHandler(svc)
				var scorerSaw []FrontStory
				front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					rec := httptest.NewRecorder()
					handler.HandleInternalFrontStories(rec, r)
					var page FrontPage
					if err := json.Unmarshal(rec.Body.Bytes(), &page); err == nil {
						scorerSaw = page.Stories
					}
					w.WriteHeader(rec.Code)
					_, _ = w.Write(rec.Body.Bytes())
				}))
				t.Cleanup(front.Close)

				publish := func(n int, prominence *float64) *PublishTextureResponse {
					res, err := svc.PublishTexture(context.Background(), PublishTextureRequest{
						OwnerID:          "paper-owner",
						SourceDocID:      "doc-prom-cache",
						SourceRevisionID: fmt.Sprintf("doc-prom-cache-rev-%d", n),
						RevisionNumber:   n,
						Title:            "Prominence across revisions",
						Content:          fmt.Sprintf("Body of revision %d.", n),
						RequestedBy:      "paper-owner",
						PublishMode:      PublishModeAuto,
						Prominence:       prominence,
					})
					if err != nil {
						t.Fatalf("publish v%d: %v", n, err)
					}
					return res
				}
				score := func(scores string) {
					scorerSaw = nil
					if code := frontimportance.Main([]string{
						"-front-url", front.URL + "/internal/platform/publications/front?limit=100",
						"-scores", scores, "-pages", "1", "-max-calls", "10",
					}); code != 0 {
						t.Fatalf("scorer exit %d", code)
					}
					if len(scorerSaw) != 1 {
						t.Fatalf("scorer was served %d stories, want 1", len(scorerSaw))
					}
				}
				// served is the front read with a fresh load of the file, so
				// no result depends on file modification times.
				served := func(scores string) FrontStory {
					svc.SetFrontImportancePath(scores)
					page, err := svc.ListFrontStories(context.Background(), 0, "")
					if err != nil || len(page.Stories) != 1 {
						t.Fatalf("front = %+v err=%v", page, err)
					}
					return page.Stories[0]
				}

				scores := filepath.Join(t.TempDir(), "scores.json")
				overlay := ""
				if mode == cached {
					overlay = scores
				}

				first := publish(1, testFloatPtr(0.8))
				svc.SetFrontImportancePath(overlay)
				score(scores)
				one := cacheRow(t, scores, first.PublicationID)
				if show(one["prominence"]) != "0.8" || show(one["revision"]) != "1" {
					t.Fatalf("first cache row prominence=%s revision=%s, want 0.8 at 1", show(one["prominence"]), show(one["revision"]))
				}

				next := publish(2, second)
				// PC2: one publication, two stored manifests as declared.
				if next.PublicationID != first.PublicationID || next.PublicationVersionID == first.PublicationVersionID {
					t.Fatalf("publications %s/%s then %s/%s, want one publication and two versions",
						first.PublicationID, first.PublicationVersionID, next.PublicationID, next.PublicationVersionID)
				}
				v1, v2 := rawManifest(t, svc, first), rawManifest(t, svc, next)
				want := "absent"
				if second != nil {
					want = "0.3"
				}
				if show(v1["prominence"]) != "0.8" || show(v2["prominence"]) != want {
					t.Fatalf("raw manifest prominence v1=%s v2=%s, want 0.8 and %s", show(v1["prominence"]), show(v2["prominence"]), want)
				}

				if mode == noCache {
					scores = filepath.Join(t.TempDir(), "scores.json")
					overlay = scores // not written yet
				}
				before := served(overlay)
				if before.LatestRevision != 2 || before.PublicationID != first.PublicationID {
					t.Fatalf("front row = %s revision %d, want %s revision 2", before.PublicationID, before.LatestRevision, first.PublicationID)
				}
				score(scores)
				input := scorerSaw[0]
				two := cacheRow(t, scores, first.PublicationID)
				after := served(overlay)

				keys := make([]string, 0, len(two))
				for k := range two {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				observed = append(observed, fmt.Sprintf(
					"%s/%s: manifest=%s front_before_rescore=%s scorer_input=%s cache=%s (revision %s) front_after=%s cache_keys=%v",
					mode, arm, show(v2["prominence"]), showScore(before.Prominence), showScore(input.Prominence),
					show(two["prominence"]), show(two["revision"]), showScore(after.Prominence), keys))

				if show(two["revision"]) != "2" {
					t.Fatalf("cache revision = %s, want 2 (rescored)", show(two["revision"]))
				}
				if second != nil { // PC1, PC3
					if got := show(two["prominence"]); got != "0.3" {
						t.Errorf("cache row for revision 2 = %s, its manifest declares 0.3", got)
					}
					if got := showScore(after.Prominence); got != "0.3" {
						t.Errorf("front after rescoring revision 2 = %s, its manifest declares 0.3", got)
					}
					return
				}
				if mode == noCache && (show(two["prominence"]) == "0.8" || showScore(after.Prominence) == "0.8") {
					t.Errorf("revision 1's value appeared with no earlier cache: cache=%s front=%s", show(two["prominence"]), showScore(after.Prominence))
				}
			})
		}
	}
}
