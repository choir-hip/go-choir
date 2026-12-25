package platform

// Permanent dead podcast clip pruning and the raised per-story clip cap.
// Failure list, written before the code:
//   P1. a 404 or 410 prune leaves the clip live, or does not remove its id from
//       the story's clips:<route> index, or leaves the public read cache stale;
//   P2. a status other than 404/410 (transient 403/429/5xx, a timeout, or a
//       malformed clip id) is accepted and can tombstone a live clip;
//   P3. a bad item in a batch lets the good items before it be pruned, or an
//       empty/oversized batch is accepted;
//   P4. repeating a prune for a clip already tombstoned or absent is an error;
//   P5. the HTTP route accepts a method or caller it should refuse, or writes
//       a clip on a refused body;
//   P6. the public read shows more than six clips for one story, or fewer than
//       six when six exist.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func pruneFixture(t *testing.T, starts ...float64) (frontFixture, context.Context, string, string, string, []string) {
	t.Helper()
	f := newFrontFixture(t)
	ctx := context.Background()
	ep := podcastFixtureEpisode("g1", 900)
	listFeeds(t, f, ep.FeedURL)
	if _, _, _, err := recordFeatured(f, ctx, []PodcastEpisodeIn{ep}); err != nil {
		t.Fatal(err)
	}
	id := PodcastEpisodeID(ep.FeedURL, "g1")
	seedTranscript(t, f, id, 900, "the harbor reopened after repairs", nil)
	harbor := f.routes["doc-harbor"]
	clips := make([]PodcastClipIn, 0, len(starts))
	ids := make([]string, 0, len(starts))
	for _, start := range starts {
		clips = append(clips, PodcastClipIn{StoryRoute: harbor, EpisodeID: id, Start: start, End: start + 30, Quote: "the harbor reopened", Support: 0.9})
		ids = append(ids, podcastClipID(harbor, id, start))
	}
	if n, err := f.svc.PutPodcastClips(ctx, clips); err != nil || n != len(clips) {
		t.Fatalf("seed clips: %d of %d, err %v", n, len(clips), err)
	}
	return f, ctx, harbor, id, ep.EnclosureURL, ids
}

func TestPrunePodcastClipsTombstonesRemovesIndexAndClearsCache(t *testing.T) {
	f, ctx, harbor, _, _, ids := pruneFixture(t, 100, 200)
	// Prime the public read cache so a missing reset is visible below.
	if got, err := f.svc.ListPodcastClips(ctx, []string{harbor}, nil, 0); err != nil || len(got.Clips) != 2 {
		t.Fatalf("before prune: %v %+v", err, got)
	}
	n, err := f.svc.PrunePodcastClips(ctx, []PodcastClipPruneIn{{ClipID: ids[0], StatusCode: 404}})
	if err != nil || n != 1 {
		t.Fatalf("prune 404: n=%d err=%v, want 1, nil", n, err)
	}
	canonical, err := podcastCanonical(ogKindPodcastClip, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	obj, err := f.svc.ogStore().GetObject(ctx, canonical)
	if err != nil {
		t.Fatal(err)
	}
	if !obj.Tombstone {
		t.Fatalf("clip %s is not tombstoned after prune", ids[0])
	}
	idx, err := f.svc.getPodcastIndex(ctx, f.svc.ogStore(), "clips:"+harbor)
	if err != nil {
		t.Fatal(err)
	}
	if podcastContains(idx.Clips, ids[0]) || !podcastContains(idx.Clips, ids[1]) {
		t.Fatalf("index after prune = %v, want %s gone and %s kept", idx.Clips, ids[0], ids[1])
	}
	// No manual cache reset: the public read must already see one clip.
	got, err := f.svc.ListPodcastClips(ctx, []string{harbor}, nil, 0)
	if err != nil || len(got.Clips) != 1 || got.Clips[0].ClipID != ids[1] {
		t.Fatalf("public read after prune = %+v (err %v), want only %s", got, err, ids[1])
	}
	// Repeating the prune is idempotent, and an absent valid id is a no-op.
	before, _ := f.svc.getPodcastIndex(ctx, f.svc.ogStore(), "clips:"+harbor)
	if n, err := f.svc.PrunePodcastClips(ctx, []PodcastClipPruneIn{{ClipID: ids[0], StatusCode: 404}}); err != nil || n != 0 {
		t.Fatalf("repeat prune: n=%d err=%v, want 0, nil", n, err)
	}
	after, _ := f.svc.getPodcastIndex(ctx, f.svc.ogStore(), "clips:"+harbor)
	if strings.Join(before.Clips, ",") != strings.Join(after.Clips, ",") {
		t.Fatalf("repeat prune changed index: %v -> %v", before.Clips, after.Clips)
	}
	absent := "clip-000000000000000000000000"
	if n, err := f.svc.PrunePodcastClips(ctx, []PodcastClipPruneIn{{ClipID: absent, StatusCode: 410}}); err != nil || n != 0 {
		t.Fatalf("absent prune: n=%d err=%v, want 0, nil", n, err)
	}
	// 410 is also permanent and removes the other clip.
	if n, err := f.svc.PrunePodcastClips(ctx, []PodcastClipPruneIn{{ClipID: ids[1], StatusCode: 410}}); err != nil || n != 1 {
		t.Fatalf("prune 410: n=%d err=%v, want 1, nil", n, err)
	}
	if got, err := f.svc.ListPodcastClips(ctx, []string{harbor}, nil, 0); err != nil || len(got.Clips) != 0 {
		t.Fatalf("public read after second prune = %+v (err %v), want empty", got, err)
	}
	idx, _ = f.svc.getPodcastIndex(ctx, f.svc.ogStore(), "clips:"+harbor)
	if podcastContains(idx.Clips, ids[1]) {
		t.Fatalf("index still names pruned clip %s: %v", ids[1], idx.Clips)
	}
}

func TestPrunePodcastClipsRefusesUnsafeStatusAndInvalidInput(t *testing.T) {
	f, ctx, harbor, _, _, ids := pruneFixture(t, 100, 200)
	live := map[string]bool{ids[0]: true, ids[1]: true}
	checkLive := func(what string) {
		t.Helper()
		got, err := f.svc.ListPodcastClips(ctx, []string{harbor}, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Clips) != 2 || !live[got.Clips[0].ClipID] || !live[got.Clips[1].ClipID] {
			t.Fatalf("%s: live clips changed: %+v", what, got.Clips)
		}
		idx, _ := f.svc.getPodcastIndex(ctx, f.svc.ogStore(), "clips:"+harbor)
		if len(idx.Clips) != 2 {
			t.Fatalf("%s: index changed: %v", what, idx.Clips)
		}
	}
	for _, status := range []int{0, 200, 206, 302, 400, 401, 403, 429, 500, 502, 503} {
		n, err := f.svc.PrunePodcastClips(ctx, []PodcastClipPruneIn{{ClipID: ids[0], StatusCode: status}})
		if !errors.Is(err, ErrPodcastInvalid) || n != 0 {
			t.Fatalf("status %d: n=%d err=%v, want ErrPodcastInvalid and 0", status, n, err)
		}
		checkLive("status " + strings.TrimSpace(time.Duration(status).String()))
	}
	for _, badID := range []string{"", " ", "clip-xyz", "ep-0123456789abcdef01234567", "clip-ABCDEF0123456789abcdef01", "clip-0123456789a", "clip-" + strings.Repeat("a", 65)} {
		if n, err := f.svc.PrunePodcastClips(ctx, []PodcastClipPruneIn{{ClipID: badID, StatusCode: 404}}); !errors.Is(err, ErrPodcastInvalid) || n != 0 {
			t.Fatalf("clip_id %q: n=%d err=%v, want ErrPodcastInvalid and 0", badID, n, err)
		}
		checkLive("bad clip id")
	}
	if _, err := f.svc.PrunePodcastClips(ctx, nil); !errors.Is(err, ErrPodcastInvalid) {
		t.Fatalf("empty batch: err=%v, want ErrPodcastInvalid", err)
	}
	oversize := make([]PodcastClipPruneIn, podcastMaxClipPrunesPerRequest+1)
	for i := range oversize {
		oversize[i] = PodcastClipPruneIn{ClipID: ids[0], StatusCode: 404}
	}
	if _, err := f.svc.PrunePodcastClips(ctx, oversize); !errors.Is(err, ErrPodcastInvalid) {
		t.Fatalf("oversized batch: err=%v, want ErrPodcastInvalid", err)
	}
	// A bad item later in the batch must stop the whole batch before writing.
	n, err := f.svc.PrunePodcastClips(ctx, []PodcastClipPruneIn{{ClipID: ids[0], StatusCode: 404}, {ClipID: ids[1], StatusCode: 500}})
	if !errors.Is(err, ErrPodcastInvalid) || n != 0 {
		t.Fatalf("mixed valid and bad batch: n=%d err=%v, want ErrPodcastInvalid and 0", n, err)
	}
	checkLive("mixed batch")
}

func TestPodcastClipPruneHandlerRefusesBadCallersMethodsAndStatus(t *testing.T) {
	f, ctx, harbor, _, _, ids := pruneFixture(t, 100)
	h := NewHandler(f.svc)
	do := func(method, body string, internal bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, PodcastClipsPrunePath, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:40000"
		if internal {
			req.Header.Set("X-Internal-Caller", "true")
		}
		rec := httptest.NewRecorder()
		h.HandlePodcastClipsPrune(rec, req)
		return rec
	}
	good := `{"clips":[{"clip_id":"` + ids[0] + `","status_code":404}]}`
	if rec := do(http.MethodGet, good, true); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET prune = %d, want 405", rec.Code)
	}
	if rec := do(http.MethodPost, good, false); rec.Code != http.StatusForbidden {
		t.Fatalf("guest POST prune = %d, want 403", rec.Code)
	}
	for _, body := range []string{
		`{}`,
		`{"clips":[]}`,
		`{"clips":[{"clip_id":"` + ids[0] + `","status_code":500}]}`,
		`{"clips":[{"clip_id":"` + ids[0] + `","status_code":429}]}`,
		`{"clips":[{"clip_id":"bad","status_code":404}]}`,
		`{"clips":[{"clip_id":"` + ids[0] + `","status_code":404,"extra":1}]}`,
	} {
		if rec := do(http.MethodPost, body, true); rec.Code != http.StatusBadRequest {
			t.Fatalf("POST prune %s = %d %s, want 400", body, rec.Code, rec.Body)
		}
	}
	if got, err := f.svc.ListPodcastClips(ctx, []string{harbor}, nil, 0); err != nil || len(got.Clips) != 1 {
		t.Fatalf("refused handler calls pruned a clip: %v %+v", err, got)
	}
	rec := do(http.MethodPost, good, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST prune = %d %s, want 200", rec.Code, rec.Body)
	}
	var ans struct {
		Pruned int `json:"pruned"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ans); err != nil || ans.Pruned != 1 {
		t.Fatalf("POST prune answer = %s (%v), want pruned 1", rec.Body, err)
	}
	if got, err := f.svc.ListPodcastClips(ctx, []string{harbor}, nil, 0); err != nil || len(got.Clips) != 0 {
		t.Fatalf("clip still public after handler prune: %v %+v", err, got)
	}
}

func TestPodcastClipsPerStoryIsSix(t *testing.T) {
	starts := []float64{100, 150, 200, 250, 300, 350, 400}
	f, ctx, harbor, _, _, _ := pruneFixture(t, starts...)
	if podcastClipsPerStory != 6 {
		t.Fatalf("podcastClipsPerStory = %d, want 6", podcastClipsPerStory)
	}
	got, err := f.svc.ListPodcastClips(ctx, []string{harbor}, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Clips) != 6 {
		t.Fatalf("story shows %d clips, want 6", len(got.Clips))
	}
	seen := map[string]bool{}
	for _, c := range got.Clips {
		if seen[c.ClipID] {
			t.Fatalf("clip %s listed twice", c.ClipID)
		}
		seen[c.ClipID] = true
	}
}

func TestPodcastRoutesRefuseAnyoneButTheHostIncludesPrune(t *testing.T) {
	f := newFrontFixture(t)
	h := NewHandler(f.svc)
	req := httptest.NewRequest(http.MethodPost, PodcastClipsPrunePath, bytes.NewBufferString(`{}`))
	req.RemoteAddr = "10.200.0.9:4444"
	rec := httptest.NewRecorder()
	h.HandlePodcastClipsPrune(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("prune from a guest address = %d, want 403", rec.Code)
	}
}

func TestPrunePodcastClipsResetsCacheOnMidBatchFailure(t *testing.T) {
	f, ctx, harbor, _, _, ids := pruneFixture(t, 100, 200)
	// Prime the public read cache before the batch mutates clip 0 and fails on clip 1.
	if got, err := f.svc.ListPodcastClips(ctx, []string{harbor}, nil, 0); err != nil || len(got.Clips) != 2 {
		t.Fatalf("before prune: %v %+v", err, got)
	}
	og, err := f.svc.podcastStore()
	if err != nil {
		t.Fatal(err)
	}
	canon1, err := podcastCanonical(ogKindPodcastClip, ids[1])
	if err != nil {
		t.Fatal(err)
	}
	obj1, err := og.GetObject(ctx, canon1)
	if err != nil {
		t.Fatal(err)
	}
	obj1.Body = []byte(`{corrupt`)
	if err := og.PutObject(corpusdWriter(ctx), obj1); err != nil {
		t.Fatal(err)
	}
	n, err := f.svc.PrunePodcastClips(ctx, []PodcastClipPruneIn{
		{ClipID: ids[0], StatusCode: 404},
		{ClipID: ids[1], StatusCode: 404},
	})
	if err == nil || n != 1 {
		t.Fatalf("mid-batch failure: n=%d err=%v, want 1 and decode error", n, err)
	}
	// Without any manual cache reset, the public read must omit the pruned first clip.
	got, err := f.svc.ListPodcastClips(ctx, []string{harbor}, nil, 0)
	if err != nil {
		t.Fatalf("public read after mid-batch prune error: %v", err)
	}
	for _, c := range got.Clips {
		if c.ClipID == ids[0] {
			t.Fatalf("stale cache still returned pruned clip %s after mid-batch failure", ids[0])
		}
	}
}
