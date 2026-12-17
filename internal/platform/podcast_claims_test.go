package platform

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/podcastfp"
)

func makeValidTestFingerprint(t *testing.T, start, end float64) *podcastfp.ClipRecord {
	t.Helper()
	track := podcastfp.Frames(podcastfp.FixturePCM(16000 * 160))
	fp, err := podcastfp.Cut(track, 0, start, end, podcastfp.FileInfo{
		Bytes: 1280000, BitrateKbps: 64, SeekableByBitrate: true,
	})
	if err != nil {
		t.Fatalf("podcastfp.Cut: %v", err)
	}
	return fp
}

// Failure list for multi-worker episode leases (node-a + node-b):
//   MW1. Two concurrent workers calling ListPodcastEpisodesForWorker with claim>0
//        must never receive the same episode.
//   MW2. A worker polling again while episodes are leased skips active leases and
//        receives the next unclaimed episodes.
//   MW3. When a worker dies mid-episode, its lease expires after podcastEpisodeClaimTTL
//        and another worker automatically picks the episode up.
//   MW4. PutPodcastTranscript releases any active lease for that episode.
//   MW5. Malformed worker id, negative claim, claim without worker, or worker
//        without need=transcript are refused with ErrPodcastInvalid / HTTP 400.

func TestMW1_MW2_MW3_MW4_PodcastEpisodeLeases(t *testing.T) {
	ctx := context.Background()
	f := newFrontFixture(t)
	svc := f.svc

	now := time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	cur := now
	svc.podcastClaimClock = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return cur
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		cur = cur.Add(d)
		clockMu.Unlock()
	}

	const feedURL = "https://feeds.example.com/multi-worker.xml"
	if _, err := svc.SetPodcastFeedsListed(ctx, []PodcastFeedListing{{FeedURL: feedURL, Title: "Multi Show"}}, true); err != nil {
		t.Fatal(err)
	}
	var eps []PodcastEpisodeIn
	for i := 0; i < 12; i++ {
		eps = append(eps, PodcastEpisodeIn{
			FeedURL:         feedURL,
			GUID:            fmt.Sprintf("mw-ep-%02d", i),
			Show:            "Multi Show",
			Title:           fmt.Sprintf("Episode %02d", i),
			Published:       time.Now().UTC().Add(-time.Duration(i+1) * time.Minute).Format(time.RFC3339),
			DurationSeconds: 1800,
			EnclosureURL:    fmt.Sprintf("https://cdn.example.com/mw-%02d.mp3", i),
		})
	}
	if rec, _, _, err := svc.RecordPodcastEpisodes(ctx, eps); err != nil || rec != 12 {
		t.Fatalf("RecordPodcastEpisodes: rec=%d err=%v", rec, err)
	}

	// MW1: two workers claim concurrently (6 each); combined set must be 12 unique IDs.
	var (
		wg         sync.WaitGroup
		gotA, gotB []PodcastEpisode
		errA, errB error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		gotA, errA = svc.ListPodcastEpisodesForWorker(ctx, true, time.Time{}, 100, false, "podcast-worker-a-1111", 6)
	}()
	go func() {
		defer wg.Done()
		gotB, errB = svc.ListPodcastEpisodesForWorker(ctx, true, time.Time{}, 100, false, "podcast-worker-b-2222", 6)
	}()
	wg.Wait()
	if errA != nil || errB != nil {
		t.Fatalf("concurrent claims failed: errA=%v errB=%v", errA, errB)
	}
	if len(gotA) != 6 || len(gotB) != 6 {
		t.Fatalf("MW1: gotA=%d gotB=%d, want 6 and 6", len(gotA), len(gotB))
	}
	seen := map[string]string{}
	for _, ep := range gotA {
		seen[ep.EpisodeID] = "a"
	}
	for _, ep := range gotB {
		if prev, dup := seen[ep.EpisodeID]; dup {
			t.Fatalf("MW1: duplicate episode %s handed to both %s and b", ep.EpisodeID, prev)
		}
		seen[ep.EpisodeID] = "b"
	}
	if len(seen) != 12 {
		t.Fatalf("MW1: total unique episodes = %d, want 12", len(seen))
	}

	// MW2: while all 12 are leased, another poll returns empty (no duplicate handout).
	more, err := svc.ListPodcastEpisodesForWorker(ctx, true, time.Time{}, 100, false, "podcast-worker-a-1111", 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(more) != 0 {
		t.Fatalf("MW2: expected 0 unclaimed episodes while all 12 leased, got %d", len(more))
	}

	// MW4: PutPodcastTranscript releases the lease on gotA[0] immediately.
	doneID := gotA[0].EpisodeID
	if _, _, err := svc.PutPodcastTranscript(ctx, PodcastTranscript{
		EpisodeID:    doneID,
		Engine:       "tstt",
		AudioSeconds: 1800,
		FileSeconds:  1800,
		Segments:     []PodcastSegment{{Start: 0, End: 10, Text: "Hello world."}},
	}); err != nil {
		t.Fatalf("PutPodcastTranscript: %v", err)
	}
	svc.podcastClaimMu.Lock()
	_, stillClaimed := svc.podcastClaims[doneID]
	svc.podcastClaimMu.Unlock()
	if stillClaimed {
		t.Fatalf("MW4: lease for %s remained after PutPodcastTranscript", doneID)
	}

	// MW3: advance clock past podcastEpisodeClaimTTL; the 11 unfinished episodes return to the queue.
	advance(podcastEpisodeClaimTTL + time.Second)
	recovered, err := svc.ListPodcastEpisodesForWorker(ctx, true, time.Time{}, 100, false, "podcast-worker-b-3333", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(recovered) != 11 {
		t.Fatalf("MW3: expected 11 recovered episodes after lease expiry, got %d", len(recovered))
	}
	for _, ep := range recovered {
		if ep.EpisodeID == doneID {
			t.Fatalf("MW3: transcribed episode %s reappeared", doneID)
		}
	}
}

func TestMW5_PodcastEpisodeLeaseValidation(t *testing.T) {
	ctx := context.Background()
	f := newFrontFixture(t)
	svc := f.svc
	h := NewHandler(svc)

	badCalls := []struct {
		name   string
		need   bool
		worker string
		claim  int
	}{
		{"invalid worker chars", true, "bad/worker!", 1},
		{"worker too long", true, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", 1},
		{"negative claim", true, "worker-a", -1},
		{"claim without worker", true, "", 3},
		{"worker without need=transcript", false, "worker-a", 1},
	}
	for _, tc := range badCalls {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := svc.ListPodcastEpisodesForWorker(ctx, tc.need, time.Time{}, 10, false, tc.worker, tc.claim); !errors.Is(err, ErrPodcastInvalid) {
				t.Fatalf("got err=%v, want ErrPodcastInvalid", err)
			}
		})
	}

	for _, rawQuery := range []string{
		"need=transcript&worker=bad%20id&claim=1",
		"need=transcript&worker=worker-a&claim=abc",
		"need=transcript&worker=worker-a&claim=-2",
		"need=transcript&claim=2",
		"worker=worker-a&claim=1",
		"need=transcript&renew=ep-1",
		"need=transcript&worker=worker-a&renew=bad/id!",
	} {
		req := httptest.NewRequest(http.MethodGet, PodcastEpisodesPath+"?"+rawQuery, nil)
		req.Header.Set("X-Internal-Caller", "true")
		w := httptest.NewRecorder()
		h.HandlePodcastEpisodes(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("GET %s = %d %s, want 400", rawQuery, w.Code, w.Body.String())
		}
	}
}

func TestMW6_LeaseRenewalKeepsLongJobAndProtectsOwner(t *testing.T) {
	ctx := context.Background()
	f := newFrontFixture(t)
	svc := f.svc

	var clockMu sync.Mutex
	cur := time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)
	svc.podcastClaimClock = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return cur
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		cur = cur.Add(d)
		clockMu.Unlock()
	}

	const feedURL = "https://feeds.example.com/long-job.xml"
	if _, err := svc.SetPodcastFeedsListed(ctx, []PodcastFeedListing{{FeedURL: feedURL, Title: "Long Show"}}, true); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{{
		FeedURL: feedURL, GUID: "long-1", Show: "Long Show", Title: "Three Hour Episode",
		Published: time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), DurationSeconds: 10800,
		EnclosureURL: "https://cdn.example.com/long-1.mp3",
	}}); err != nil {
		t.Fatal(err)
	}

	gotA, err := svc.ListPodcastEpisodesForWorker(ctx, true, time.Time{}, 10, false, "worker-a", 1)
	if err != nil || len(gotA) != 1 {
		t.Fatalf("initial claim: got=%d err=%v", len(gotA), err)
	}
	epID := gotA[0].EpisodeID

	// Renew at +15m and +30m (past the initial 20m TTL): worker-b must NOT steal it.
	advance(15 * time.Minute)
	if _, err := svc.ListPodcastEpisodesForWorker(ctx, true, time.Time{}, 0, false, "worker-a", 0, epID); err != nil {
		t.Fatalf("renew 1: %v", err)
	}
	advance(15 * time.Minute)
	gotB, err := svc.ListPodcastEpisodesForWorker(ctx, true, time.Time{}, 10, false, "worker-b", 1)
	if err != nil || len(gotB) != 0 {
		t.Fatalf("worker-b stole renewed lease at +30m: got=%d err=%v", len(gotB), err)
	}

	// Worker-b attempting to renew worker-a's active lease must NOT steal ownership.
	if _, err := svc.ListPodcastEpisodesForWorker(ctx, true, time.Time{}, 0, false, "worker-b", 0, epID); err != nil {
		t.Fatalf("peer renew: %v", err)
	}
	svc.podcastClaimMu.Lock()
	owner := svc.podcastClaims[epID].WorkerID
	svc.podcastClaimMu.Unlock()
	if owner != "worker-a" {
		t.Fatalf("peer renew stole ownership: owner=%q, want worker-a", owner)
	}

	// Simulate corpusd restart (in-memory claims cleared): worker-a's renew re-establishes the lease.
	svc.podcastClaimMu.Lock()
	svc.podcastClaims = nil
	svc.podcastClaimMu.Unlock()
	if _, err := svc.ListPodcastEpisodesForWorker(ctx, true, time.Time{}, 0, false, "worker-a", 0, epID); err != nil {
		t.Fatalf("post-restart renew: %v", err)
	}
	gotB, err = svc.ListPodcastEpisodesForWorker(ctx, true, time.Time{}, 10, false, "worker-b", 1)
	if err != nil || len(gotB) != 0 {
		t.Fatalf("post-restart renew did not protect lease: got=%d err=%v", len(gotB), err)
	}

	// Stop renewing for > TTL: worker-b picks it up.
	advance(podcastEpisodeClaimTTL + time.Second)
	gotB, err = svc.ListPodcastEpisodesForWorker(ctx, true, time.Time{}, 10, false, "worker-b", 1)
	if err != nil || len(gotB) != 1 || gotB[0].EpisodeID != epID {
		t.Fatalf("after TTL expiry: got=%+v err=%v", gotB, err)
	}
}

func TestFP1_PutPodcastClipsNeverDowngradesFingerprintedClips(t *testing.T) {
	ctx := context.Background()
	f := newFrontFixture(t)
	ep := podcastFixtureEpisode("fp-guard", 600)
	if _, _, _, err := recordFeatured(f, ctx, []PodcastEpisodeIn{ep}); err != nil {
		t.Fatal(err)
	}
	epID := PodcastEpisodeID(ep.FeedURL, ep.GUID)
	seedTranscript(t, f, epID, 600, "Harbor ferries resumed operations across Tessaly Bay after steering repairs.", nil)
	route := f.routes["doc-harbor"]
	fpA := makeValidTestFingerprint(t, 40, 70)
	fpLong := makeValidTestFingerprint(t, 35, 130)

	// 1. Write initial fingerprinted clip [40, 70].
	n, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{{
		StoryRoute: route, EpisodeID: epID, Start: 40, End: 70,
		Quote: "Harbor ferries resumed operations", Support: 0.9, Fingerprint: fpA,
	}})
	if err != nil || n != 1 {
		t.Fatalf("initial fingerprinted put: n=%d err=%v", n, err)
	}

	// 2. Unfingerprinted same-ID longer clip [40, 120] must NOT overwrite/blank the fingerprint.
	if _, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{{
		StoryRoute: route, EpisodeID: epID, Start: 40, End: 120,
		Quote: "Harbor ferries resumed operations", Support: 0.95, Fingerprint: nil,
	}}); err != nil {
		t.Fatalf("same-id unfingerprinted put: %v", err)
	}
	resp, err := f.svc.ListPodcastClips(ctx, []string{route}, nil, 10)
	if err != nil || len(resp.Clips) != 1 || resp.Clips[0].Fingerprint == nil || resp.Clips[0].End != 70 {
		t.Fatalf("same-id unfingerprinted clip downgraded/altered fingerprinted row: %+v err=%v", resp.Clips, err)
	}

	// 3. Unfingerprinted overlapping different-ID clip [35, 130] must NOT delete the fingerprinted clip.
	if _, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{{
		StoryRoute: route, EpisodeID: epID, Start: 35, End: 130,
		Quote: "Harbor ferries resumed operations", Support: 0.95, Fingerprint: nil,
	}}); err != nil {
		t.Fatalf("overlap unfingerprinted put: %v", err)
	}
	resp, err = f.svc.ListPodcastClips(ctx, []string{route}, nil, 10)
	if err != nil || len(resp.Clips) != 1 || resp.Clips[0].Fingerprint == nil || resp.Clips[0].Start != 40 || resp.Clips[0].End != 70 {
		t.Fatalf("overlap unfingerprinted clip deleted fingerprinted row: %+v err=%v", resp.Clips, err)
	}

	// 4. Fingerprinted longer overlapping clip [35, 130] cleanly supersedes [40, 70].
	if _, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{{
		StoryRoute: route, EpisodeID: epID, Start: 35, End: 130,
		Quote: "Harbor ferries resumed operations", Support: 0.95, Fingerprint: fpLong,
	}}); err != nil {
		t.Fatalf("fingerprinted upgrade put: %v", err)
	}
	resp, err = f.svc.ListPodcastClips(ctx, []string{route}, nil, 10)
	if err != nil || len(resp.Clips) != 1 || resp.Clips[0].Fingerprint == nil || resp.Clips[0].Start != 35 || resp.Clips[0].End != 130 {
		t.Fatalf("fingerprinted upgrade did not supersede cleanly: %+v err=%v", resp.Clips, err)
	}
}
