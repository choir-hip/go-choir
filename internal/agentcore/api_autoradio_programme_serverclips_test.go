package agentcore

// Podcast clips attached by the computer (owner ruling R43: "The autoradio desk
// on the server side should be able to include podcast clips"). The failure
// list, written before the code. Through the real handler and store; the model
// provider and the host proxy are the only fakes.
//
//   S1. a programme whose candidates carry no clips gets none: the old phone
//       attached them, the Exact phone sends none, so no programme has had a
//       podcast_clip line since;
//   S2. the lookup is more than one call (one per candidate), or leaves the
//       repeated route= and limit=300 form of the public route;
//   S3. a candidate the phone did send clips for is asked about again, its clips
//       are doubled, or a clip id the request already holds is attached twice;
//   S4. more than 6 clips are attached to one candidate, or a clip outside the
//       programme's own 5 to 900 second check or its field bounds is attached;
//   S5. a lookup that fails (500, garbage, a stall past the deadline, no proxy
//       URL) fails the programme, or leaves no log line;
//   S6. a request with nothing to look up (every candidate has clips, or only
//       takes) still calls the proxy;
//   S8. an open request (answered by one opening line, where no clip can be
//       used) looks clips up, waits on the read, or gets the clips prompt;
//   S9. a clip is attached to a candidate that arrived with clips, or to the
//       wrong version when two candidates share a route;
//   S7. more candidate routes than the public route takes could be sent in one
//       call;
//   S10. a server-attached clip's segment event lacks the playback details the
//       phone needs (audio_url, start, end, show, episode_title, story_title,
//       route, version, relocatable), or a replay loses them;
//   S11. a clip without a usable fingerprint or an http(s) audio address is
//       attached (the phone would drop every podcast_clip line naming it);
//   S12. the episode's identity (feed_url, episode_guid) is dropped between the
//       paper's answer, the segment event, the stored record and a replay, so
//       the phone cannot open the episode (owner report 2026-12-26);
//   S13. a feed address that is not a playable http(s) URL is passed on, or
//       costs the listener the clip; a guid is passed on with control
//       characters or past 2048 bytes; a clip with neither sends empty keys;
//   S14. at limit=300 with forty candidates, a clip loses its validated episode
//       identity or an invalid feed costs the clip.
//
// The slice-5 capacity test TestS12_FortyCandidatesAttachOver200ClipsAtLimit300
// keeps its name and covers S2/S7's 40 x 6 = 240 clips at limit=300; the S12
// above is the episode-identity list.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/podcastfp"
)

type clipProxy struct {
	mu    sync.Mutex
	calls []string // method + " " + path + "?" + query
	reply func(w http.ResponseWriter, r *http.Request)
	srv   *httptest.Server
}

func newClipProxy(t *testing.T, reply func(w http.ResponseWriter, r *http.Request)) *clipProxy {
	p := &clipProxy{reply: reply}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.calls = append(p.calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		p.mu.Unlock()
		p.reply(w, r)
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *clipProxy) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.calls)
}

// testClipFingerprint builds a v1 fingerprint packed from empty frame tracks.
func testClipFingerprint(start, end float64) map[string]any {
	track := make([]byte, podcastfp.ClipFrames*podcastfp.Bands)
	head, _ := podcastfp.Pack(track)
	tail, _ := podcastfp.Pack(track)
	return map[string]any{
		"version": 1, "head": head, "tail": tail,
		"head_at": start, "tail_at": end - 12, "start": start, "end": end,
		"file_bytes": 14400000, "file_seconds": 900, "first_frame_offset": 0,
		"bitrate_kbps": 128, "seekable_by_bitrate": true,
	}
}

func platformClip(id, route string, start, end float64) map[string]any {
	return map[string]any{
		"clip_id": id, "story": map[string]any{"route": route, "version": 1, "title": "t"},
		"show": "Test Show", "episode_title": "Episode one", "published": "2026-11-16T09:00:00Z",
		"audio_url": "https://x.example/a.mp3", "start": start, "end": end,
		"quote": "the harbour reopened after repairs", "support": 0.9,
		"fingerprint": testClipFingerprint(start, end),
	}
}

func clipReply(clips ...map[string]any) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"generated_at": "2026-12-09T00:00:00Z", "clips": clips})
	}
}

func clipRuntime(t *testing.T, p *clipProxy) (*Runtime, *fakeRadio) {
	rt, fake := radioRuntime(t, twoStoryScript())
	if p != nil {
		rt.cfg.CorpusdURL = p.srv.URL
	}
	return rt, fake
}

func clipCaptureLog(t *testing.T) *bytes.Buffer {
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev) })
	return &buf
}

const (
	srvClipA = "clip-0123456789abcdef01234567"
	srvClipB = "clip-fedcba9876543210fedcba98"
	srvClipC = "clip-1111111111111111aaaaaaaa"
	srvClipD = "clip-2222222222222222bbbbbbbb"
	srvClipE = "clip-3333333333333333cccccccc"
)

func TestS1_S2_TheServerAttachesClipsInOneCall(t *testing.T) {
	p := newClipProxy(t, clipReply(
		platformClip(srvClipA, "/harbour-1", 10, 66.5),
		platformClip(srvClipB, "/budget-3", 100, 140),
	))
	rt, fake := clipRuntime(t, p)
	progRun(t, rt, progBody())
	if p.count() != 1 {
		t.Fatalf("S2: %d lookups for three candidates, want 1: %v", p.count(), p.calls)
	}
	call := p.calls[0]
	for _, want := range []string{"GET /internal/platform/published/podcast-clips?", "route=harbour-1", "route=harbour-2", "route=budget-3", "limit=300"} {
		if !strings.Contains(call, want) {
			t.Errorf("S2: the call %q lacks %q", call, want)
		}
	}
	input := fake.calls[0].req.StableUser
	for _, id := range []string{srvClipA, srvClipB} {
		if !strings.Contains(input, "clip: "+id) {
			t.Errorf("S1: the model's input lacks the attached clip %s:\n%s", id, input)
		}
	}
	if !strings.Contains(fake.calls[0].req.System, "podcast_clip") {
		t.Errorf("S1: the clips prompt was not added")
	}
}

func TestS1_AClipLineIsStreamedForAServerAttachedClip(t *testing.T) {
	p := newClipProxy(t, clipReply(platformClip(srvClipA, "/harbour-1", 10, 66.5)))
	rt, _ := radioRuntime(t, linesScript(
		titled("First", nil),
		progLine(m2(map[string]any{"kind": "podcast_clip", "title": "Test Show on the harbour", "clip": srvClipA, "text": "Here is how Test Show put it.", "p_heard": 0.7, "caused_by": "importance"})),
	))
	rt.cfg.CorpusdURL = p.srv.URL
	_, evs := progRun(t, rt, progBody())
	n := 0
	for _, s := range segmentEvents(evs) {
		if s["kind"] == "podcast_clip" {
			n++
			if c, _ := s["clip"].(map[string]any); c["clip_id"] != srvClipA || c["seconds"] != 56.5 {
				t.Errorf("S1: clip object = %v", s["clip"])
			}
		}
	}
	if n != 1 {
		t.Fatalf("S1: %d podcast_clip segments, want 1", n)
	}
}

func TestS3_PhoneClipsAreKeptAndNotDoubled(t *testing.T) {
	p := newClipProxy(t, clipReply(
		platformClip(srvClipA, "/harbour-1", 10, 66), // the phone sent this one already
		platformClip(srvClipB, "/harbour-2", 10, 66),
		platformClip(srvClipA, "/harbour-2", 10, 66), // a clip id the request already holds
	))
	rt, fake := clipRuntime(t, p)
	phone := clipFixture(srvClipA)
	progRun(t, rt, progBody(withClips(phone)))
	if p.count() != 1 {
		t.Fatalf("S3: %d lookups", p.count())
	}
	if strings.Contains(p.calls[0], "route=harbour-1") {
		t.Errorf("S3: asked again for a candidate the phone sent clips for: %s", p.calls[0])
	}
	input := fake.calls[0].req.StableUser
	if n := strings.Count(input, "clip: "+srvClipA); n != 1 {
		t.Errorf("S3: clip A appears %d times in the input, want 1", n)
	}
	if !strings.Contains(input, "clip: "+srvClipB) {
		t.Errorf("S3: the server's clip for the clipless candidate is missing")
	}
}

func TestS4_AtMostSixPerCandidateAndOnlyClipsTheProgrammeAccepts(t *testing.T) {
	long := platformClip(srvClipD, "/harbour-1", 0, 901)
	short := platformClip(srvClipE, "/harbour-1", 0, 4)
	noQuote := platformClip("clip-4444444444444444dddddddd", "/harbour-1", 0, 30)
	noQuote["quote"] = ""
	badID := platformClip("not-a-clip", "/harbour-1", 0, 30)
	other := platformClip("clip-5555555555555555eeeeeeee", "/elsewhere", 0, 30) // a story the request did not ask for
	good := []map[string]any{
		platformClip(srvClipA, "/harbour-1", 0, 30),
		platformClip(srvClipB, "/harbour-1", 0, 30),
		platformClip(srvClipC, "/harbour-1", 0, 30),
		platformClip("clip-6666666666666666ffffffff", "/harbour-1", 0, 30),
		platformClip("clip-7777777777777777aaaaaaaa", "/harbour-1", 0, 30),
		platformClip("clip-8888888888888888bbbbbbbb", "/harbour-1", 0, 30),
		platformClip("clip-9999999999999999cccccccc", "/harbour-1", 0, 30),
		platformClip("clip-aaaaaaaaaaaaaaaa11111111", "/harbour-1", 0, 30),
	}
	reply := append([]map[string]any{long, short, noQuote, badID, other}, good...)
	p := newClipProxy(t, clipReply(reply...))
	rt, fake := clipRuntime(t, p)
	progRun(t, rt, progBody())
	input := fake.calls[0].req.StableUser
	if n := strings.Count(input, "clip: clip-"); n != programmeMaxClipsPerCand {
		t.Errorf("S4: %d clips reached the model, want %d", n, programmeMaxClipsPerCand)
	}
	for _, bad := range []string{srvClipD, srvClipE, "clip-4444444444444444dddddddd", "not-a-clip", "clip-5555555555555555eeeeeeee", "clip-9999999999999999cccccccc", "clip-aaaaaaaaaaaaaaaa11111111"} {
		if strings.Contains(input, bad) {
			t.Errorf("S4: %s reached the model", bad)
		}
	}
}

func TestS4_FullSegmentClipIsAttached(t *testing.T) {
	full := platformClip("clip-7777777777777777aaaaaaaa", "/harbour-1", 0, 600)
	p := newClipProxy(t, clipReply(full))
	rt, fake := clipRuntime(t, p)
	progRun(t, rt, progBody())
	input := fake.calls[0].req.StableUser
	if !strings.Contains(input, "clip: clip-7777777777777777aaaaaaaa") {
		t.Fatalf("S4: a 600 s full-segment clip was not attached:\n%s", input)
	}
}

func TestS5_ALookupThatFailsNeverFailsTheProgramme(t *testing.T) {
	cases := map[string]func(t *testing.T) *Runtime{
		"500": func(t *testing.T) *Runtime {
			rt, _ := clipRuntime(t, newClipProxy(t, func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", 500) }))
			return rt
		},
		"garbage": func(t *testing.T) *Runtime {
			rt, _ := clipRuntime(t, newClipProxy(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<html>")) }))
			return rt
		},
		"stall": func(t *testing.T) *Runtime {
			old := autoradioPaperDeadline
			autoradioPaperDeadline = 50 * time.Millisecond
			t.Cleanup(func() { autoradioPaperDeadline = old })
			done := make(chan struct{})
			p := newClipProxy(t, func(w http.ResponseWriter, r *http.Request) {
				select {
				case <-done:
				case <-time.After(5 * time.Second):
				}
			})
			t.Cleanup(func() { close(done) }) // runs before the server's Close
			rt, _ := clipRuntime(t, p)
			return rt
		},
		"no corpusd url": func(t *testing.T) *Runtime {
			rt, _ := clipRuntime(t, nil)
			return rt
		},
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			buf := clipCaptureLog(t)
			rt := mk(t)
			rec, evs := progRun(t, rt, progBody(withRequestID("s5-"+strings.ReplaceAll(name, " ", "-"))))
			if rec.Code != http.StatusOK || len(segmentEvents(evs)) == 0 {
				t.Fatalf("S5 %s: the programme failed: %d %s", name, rec.Code, rec.Body.String())
			}
			if n := strings.Count(buf.String(), "podcast clips"); n != 1 {
				t.Errorf("S5 %s: %d log lines about podcast clips, want 1:\n%s", name, n, buf.String())
			}
		})
	}
}

func TestS6_NothingToLookUpMeansNoCall(t *testing.T) {
	p := newClipProxy(t, clipReply())
	rt, _ := clipRuntime(t, p)
	all := func(m map[string]any) {
		c := progCandidates()
		for i, k := range []string{srvClipA, srvClipB, srvClipC} {
			c[i]["clips"] = []any{clipFixture(k)}
		}
		m["candidates"] = c
	}
	progRun(t, rt, progBody(all, withRequestID("s6-a")))
	progRun(t, rt, progBody(func(m map[string]any) { delete(m, "candidates") }, withRequestID("s6-b")))
	if p.count() != 0 {
		t.Errorf("S6: %d lookups with nothing to look up", p.count())
	}
	// A replay answers from the record and looks nothing up.
	progRun(t, rt, progBody(withRequestID("s6-a")))
	if p.count() != 0 {
		t.Errorf("S6: a replay looked up clips")
	}
}

func TestS7_TheRoutesOfACallFitThePublicRoute(t *testing.T) {
	if programmeMaxCands > programmeClipRoutesMax {
		t.Fatalf("S7: a request may hold %d candidates but the public route takes %d routes", programmeMaxCands, programmeClipRoutesMax)
	}
	routes := make([]string, programmeClipRoutesMax+5)
	for i := range routes {
		routes[i] = "r" + strings.Repeat("x", i%3) + string(rune('a'+i%26)) + string(rune('a'+i/26))
	}
	if got := capClipRoutes(routes); len(got) != programmeClipRoutesMax {
		t.Errorf("S7: %d routes kept, want %d", len(got), programmeClipRoutesMax)
	}
}

func TestS8_AnOpenRequestLooksUpNothingAndGetsNoClipsPrompt(t *testing.T) {
	p := newClipProxy(t, clipReply(platformClip(srvClipA, "/harbour-1", 10, 66.5)))
	rt, fake := clipRuntime(t, p)
	open := func(m map[string]any) { m["cause"] = "open" }
	progRun(t, rt, progBody(open, withRequestID("s8-open")))
	if p.count() != 0 {
		t.Errorf("S8: an open request made %d lookups: %v", p.count(), p.calls)
	}
	clips, ok := programmeClipsPrompt()
	if !ok {
		t.Fatal("no clips prompt shipped")
	}
	if strings.Contains(fake.calls[0].req.System, strings.TrimSpace(clips)) {
		t.Errorf("S8: the opening's prompt carries the clips section")
	}
	// Even clips the phone sent do not add the section to an opening.
	progRun(t, rt, progBody(open, withClips(clipFixture(srvClipB)), withRequestID("s8-open-phone")))
	if strings.Contains(fake.calls[1].req.System, strings.TrimSpace(clips)) {
		t.Errorf("S8: an opening with phone clips carries the clips section")
	}
	// The same request on another cause does both.
	progRun(t, rt, progBody(withRequestID("s8-extend")))
	if p.count() != 1 || !strings.Contains(fake.calls[2].req.System, strings.TrimSpace(clips)) {
		t.Errorf("S8: an extend request: %d lookups, clips section %v", p.count(), strings.Contains(fake.calls[2].req.System, strings.TrimSpace(clips)))
	}
}

func TestS9_ClipsGoToClipLessCandidatesOfTheirOwnVersion(t *testing.T) {
	v2 := platformClip(srvClipB, "/harbour-1", 10, 66)
	v2["story"] = map[string]any{"route": "/harbour-1", "version": 2, "title": "t"}
	p := newClipProxy(t, clipReply(v2))
	rt, fake := clipRuntime(t, p)
	progRun(t, rt, progBody(func(m map[string]any) {
		c := progCandidates()
		c[1] = map[string]any{"route": "harbour-1", "version": 2, "title": "Harbour, later", "dek": "More.", "text": "The harbour reopened.", "clips": nil}
		delete(c[1], "clips")
		c[0]["clips"] = []any{clipFixture(srvClipA)} // v1 arrived with a clip
		m["candidates"] = c
	}))
	input := fake.calls[0].req.StableUser
	if strings.Count(input, "clip: clip-") != 2 {
		t.Fatalf("S9: want the phone's clip and one attached:\n%s", input)
	}
	// The attached clip is listed under the v2 candidate, after its title.
	i2, iB, iA := strings.Index(input, "pub:harbour-1@v2"), strings.Index(input, "clip: "+srvClipB), strings.Index(input, "clip: "+srvClipA)
	if i2 < 0 || iB < i2 || iA > i2 {
		t.Errorf("S9: clip B is not under the v2 candidate (v2 at %d, B at %d, A at %d)", i2, iB, iA)
	}
}

func TestS10_TheSegmentCarriesPlaybackDetailsAndReplayKeepsThem(t *testing.T) {
	withEpisode := platformClip(srvClipA, "/harbour-1", 10, 66.5)
	withEpisode["feed_url"], withEpisode["episode_guid"] = "https://x.example/feed.xml", "tag:x.example,2026:ep/1"
	p := newClipProxy(t, clipReply(withEpisode))
	rt, _ := radioRuntime(t, linesScript(
		titled("First", nil),
		progLine(m2(map[string]any{"kind": "podcast_clip", "title": "Test Show on the harbour", "clip": srvClipA, "text": "Here is how Test Show put it.", "p_heard": 0.7, "caused_by": "importance"})),
	))
	rt.cfg.CorpusdURL = p.srv.URL
	_, evs := progRun(t, rt, progBody())
	var got map[string]any
	for _, s := range segmentEvents(evs) {
		if s["kind"] == "podcast_clip" {
			got = s
		}
	}
	if got == nil {
		t.Fatal("S10: no podcast_clip segment")
	}
	clip, _ := got["clip"].(map[string]any)
	want := map[string]any{
		"clip_id": srvClipA, "story_ref": "pub:harbour-1@v1", "seconds": 56.5,
		"audio_url": "https://x.example/a.mp3", "start": 10.0, "end": 66.5,
		"show": "Test Show", "episode_title": "Episode one", "story_title": "t",
		"route": "harbour-1", "version": 1.0, "relocatable": true,
		"feed_url": "https://x.example/feed.xml", "episode_guid": "tag:x.example,2026:ep/1",
	}
	for k, v := range want {
		if clip[k] != v {
			t.Errorf("S10: clip[%q] = %v (%T), want %v (%T)", k, clip[k], clip[k], v, v)
		}
	}
	// A replay reads the details back from the segment record too.
	_, again := progRun(t, rt, progBody())
	if p.count() != 1 {
		t.Fatalf("S10: %d lookups after the replay, want 1 (the replay must answer from the records)", p.count())
	}
	var replayed map[string]any
	for _, s := range segmentEvents(again) {
		if s["kind"] == "podcast_clip" {
			replayed, _ = s["clip"].(map[string]any)
		}
	}
	if replayed == nil {
		t.Fatal("S10: the replay lost the clip segment")
	}
	for k, v := range want {
		if replayed[k] != v {
			t.Errorf("S10: replayed clip[%q] = %v (%T), want %v (%T)", k, replayed[k], replayed[k], v, v)
		}
	}
}

func TestS11_NoClipWithoutAUsableFingerprintOrAudioIsAttached(t *testing.T) {
	noFP := platformClip(srvClipA, "/harbour-1", 10, 66)
	delete(noFP, "fingerprint")
	notSeekable := platformClip(srvClipC, "/harbour-1", 10, 66)
	notSeekable["fingerprint"].(map[string]any)["seekable_by_bitrate"] = false
	badAudio := platformClip(srvClipD, "/harbour-1", 10, 66)
	badAudio["audio_url"] = "file:///tmp/a.mp3"
	longAudio := platformClip("clip-4444444444444444", "/harbour-1", 10, 66)
	longAudio["audio_url"] = "https://x.example/" + strings.Repeat("a", 2040) + ".mp3"
	spaceAudio := platformClip("clip-5555555555555555", "/harbour-1", 10, 66)
	spaceAudio["audio_url"] = "https://x.example/a\u00a0b.mp3"
	p := newClipProxy(t, clipReply(noFP, notSeekable, badAudio, longAudio, spaceAudio, platformClip(srvClipB, "/budget-3", 10, 60)))
	rt, fake := clipRuntime(t, p)
	progRun(t, rt, progBody())
	input := fake.calls[0].req.StableUser
	for _, bad := range []string{srvClipA, srvClipC, srvClipD, "clip-4444444444444444", "clip-5555555555555555"} {
		if strings.Contains(input, bad) {
			t.Errorf("S11: unplayable clip %s reached the model", bad)
		}
	}
	if !strings.Contains(input, "clip: "+srvClipB) {
		t.Errorf("S11: the playable clip %s is missing from the model input", srvClipB)
	}
}

func TestS12_FortyCandidatesAttachOver200ClipsAtLimit300(t *testing.T) {
	const numCands = programmeMaxCands
	const clipsPerCand = programmeMaxClipsPerCand
	const totalClips = numCands * clipsPerCand // 40 * 6 = 240 (> 200)

	allClips := make([]map[string]any, 0, totalClips)
	cands := make([]programmeCandidate, 0, numCands)
	for i := 0; i < numCands; i++ {
		route := fmt.Sprintf("story-%02d", i)
		cands = append(cands, programmeCandidate{
			Route:   route,
			Version: json.RawMessage("1"),
			Title:   fmt.Sprintf("Story %02d", i),
		})
		for j := 0; j < clipsPerCand; j++ {
			id := fmt.Sprintf("clip-%02x%02x00000000000000000000", i, j)
			allClips = append(allClips, platformClip(id, "/"+route, float64(10+j*40), float64(40+j*40)))
		}
	}

	var gotLimit int
	p := newClipProxy(t, func(w http.ResponseWriter, r *http.Request) {
		gotLimit, _ = strconv.Atoi(r.URL.Query().Get("limit"))
		// Mirror platform's limit enforcement (podcast_read.go).
		respClips := allClips
		if gotLimit > 0 && len(respClips) > gotLimit {
			respClips = respClips[:gotLimit]
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"generated_at": "2026-12-26T00:00:00Z", "clips": respClips})
	})

	// Direct askPodcastClips check: sends limit=300 and receives all 240 clips.
	routes := make([]string, numCands)
	for i, c := range cands {
		routes[i] = c.Route
	}
	ans, err := askPodcastClips(context.Background(), p.srv.URL, routes)
	if err != nil {
		t.Fatalf("askPodcastClips: %v", err)
	}
	if gotLimit != 300 {
		t.Fatalf("askPodcastClips sent limit=%d, want 300", gotLimit)
	}
	if len(ans.Clips) != totalClips {
		t.Fatalf("askPodcastClips returned %d clips, want %d", len(ans.Clips), totalClips)
	}

	// End-to-end withServerClips check: attaches all 240 clips across 40 candidates (> 200).
	rt, _ := clipRuntime(t, p)
	req := programmeRequest{RequestID: "s12-240-clips", Candidates: cands}
	enriched, stats := rt.withServerClips(context.Background(), req)
	if stats.server != totalClips {
		t.Fatalf("withServerClips attached %d clips, want %d (stats=%+v)", stats.server, totalClips, stats)
	}
	if stats.server <= 200 {
		t.Fatalf("withServerClips attached %d clips, must exceed old 200 cap", stats.server)
	}
	for i, c := range enriched.Candidates {
		if len(c.Clips) != clipsPerCand {
			t.Fatalf("candidate %d (%s) has %d clips, want %d", i, c.Route, len(c.Clips), clipsPerCand)
		}
	}
}

func TestS13_AnUnusableEpisodeIdentityNeverCostsTheClip(t *testing.T) {
	longGUID := strings.Repeat("g", 3000)
	cases := map[string]struct {
		feed, guid         any
		wantFeed, wantGUID any // nil: the key is absent
	}{
		"neither":         {nil, nil, nil, nil},
		"file feed":       {"file:///tmp/feed.xml", "g-1", nil, "g-1"},
		"no host":         {"https:///feed.xml", "g-1", nil, "g-1"},
		"spaced feed":     {"https://x.example/a b.xml", "g-1", nil, "g-1"},
		"long feed":       {"https://x.example/" + strings.Repeat("a", 2040), "g-1", nil, "g-1"},
		"padded":          {"  https://x.example/feed.xml \n", "  g-1 \n", "https://x.example/feed.xml", "g-1"},
		"control in guid": {"https://x.example/feed.xml", "g\x00-\n1", "https://x.example/feed.xml", "g- 1"},
		"long guid":       {"https://x.example/feed.xml", longGUID, "https://x.example/feed.xml", longGUID[:2048]},
		"longest both":    {"https://x.example/" + strings.Repeat("a", 2030), longGUID, "https://x.example/" + strings.Repeat("a", 2030), longGUID[:2048]},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			clip := platformClip(srvClipA, "/harbour-1", 10, 66.5)
			if c.feed != nil {
				clip["feed_url"] = c.feed
			}
			if c.guid != nil {
				clip["episode_guid"] = c.guid
			}
			p := newClipProxy(t, clipReply(clip))
			rt, _ := radioRuntime(t, linesScript(
				titled("First", nil),
				progLine(m2(map[string]any{"kind": "podcast_clip", "title": "Test Show on the harbour", "clip": srvClipA, "text": "Here is how Test Show put it.", "p_heard": 0.7, "caused_by": "importance"})),
			))
			rt.cfg.CorpusdURL = p.srv.URL
			for _, pass := range []string{"live", "replay"} {
				_, evs := progRun(t, rt, progBody())
				var got map[string]any
				for _, s := range segmentEvents(evs) {
					if s["kind"] == "podcast_clip" {
						got, _ = s["clip"].(map[string]any)
					}
				}
				if got == nil || got["audio_url"] != "https://x.example/a.mp3" {
					t.Fatalf("S13 %s %s: the clip was lost: %v", name, pass, got)
				}
				for key, want := range map[string]any{"feed_url": c.wantFeed, "episode_guid": c.wantGUID} {
					v, has := got[key]
					if has != (want != nil) || v != want {
						t.Errorf("S13 %s %s: clip[%q] = %.80q (present %v), want %.80q", name, pass, key, v, has, want)
					}
				}
			}
			if p.count() != 1 {
				t.Errorf("S13 %s: %d lookups, want 1", name, p.count())
			}
		})
	}
}

func TestS14_Limit300CarriesValidatedEpisodeIdentityForFortyCandidates(t *testing.T) {
	const numCands = programmeMaxCands
	const clipsPerCand = programmeMaxClipsPerCand
	const totalClips = numCands * clipsPerCand

	allClips := make([]map[string]any, 0, totalClips)
	cands := make([]programmeCandidate, 0, numCands)
	for i := 0; i < numCands; i++ {
		route := fmt.Sprintf("story-%02d", i)
		cands = append(cands, programmeCandidate{
			Route:   route,
			Version: json.RawMessage("1"),
			Title:   fmt.Sprintf("Story %02d", i),
		})
		for j := 0; j < clipsPerCand; j++ {
			id := fmt.Sprintf("clip-%02x%02x00000000000000000000", i, j)
			clip := platformClip(id, "/"+route, float64(10+j*40), float64(40+j*40))
			feed := fmt.Sprintf("https://feeds.example.com/%02d.xml", i)
			switch {
			case i == 0 && j == 1:
				clip["feed_url"] = "https://?x"
			case i == 1 && j == 0:
				clip["feed_url"] = "  " + feed + " \n"
			default:
				clip["feed_url"] = feed
			}
			clip["episode_guid"] = fmt.Sprintf("guid-%02d-%02d", i, j)
			allClips = append(allClips, clip)
		}
	}

	var gotLimit int
	p := newClipProxy(t, func(w http.ResponseWriter, r *http.Request) {
		gotLimit, _ = strconv.Atoi(r.URL.Query().Get("limit"))
		respClips := allClips
		if gotLimit > 0 && len(respClips) > gotLimit {
			respClips = respClips[:gotLimit]
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"generated_at": "2026-12-26T00:00:00Z", "clips": respClips})
	})

	routes := make([]string, numCands)
	for i, c := range cands {
		routes[i] = c.Route
	}
	ans, err := askPodcastClips(context.Background(), p.srv.URL, routes)
	if err != nil {
		t.Fatalf("askPodcastClips: %v", err)
	}
	if gotLimit != 300 || len(ans.Clips) != totalClips {
		t.Fatalf("askPodcastClips sent limit=%d with %d clips, want 300 and %d", gotLimit, len(ans.Clips), totalClips)
	}
	if ans.Clips[0].FeedURL != "https://feeds.example.com/00.xml" || ans.Clips[0].EpisodeGUID != "guid-00-00" {
		t.Errorf("S14 first parsed clip = feed %q guid %q", ans.Clips[0].FeedURL, ans.Clips[0].EpisodeGUID)
	}

	rt, _ := clipRuntime(t, p)
	req := programmeRequest{RequestID: "s14-240-identities", Candidates: cands}
	enriched, stats := rt.withServerClips(context.Background(), req)
	if stats.server != totalClips {
		t.Fatalf("withServerClips attached %d clips, want %d (stats=%+v)", stats.server, totalClips, stats)
	}
	for i, c := range enriched.Candidates {
		if len(c.Clips) != clipsPerCand {
			t.Fatalf("candidate %d (%s) has %d clips, want %d", i, c.Route, len(c.Clips), clipsPerCand)
		}
		wantFeed := fmt.Sprintf("https://feeds.example.com/%02d.xml", i)
		for j, cl := range c.Clips {
			wantID := fmt.Sprintf("clip-%02x%02x00000000000000000000", i, j)
			if cl.ClipID != wantID {
				t.Fatalf("candidate %d clip %d = %q, want %q", i, j, cl.ClipID, wantID)
			}
			if i == 0 && j == 1 {
				if cl.FeedURL != "" {
					t.Errorf("S14 invalid feed clip carries feed %q", cl.FeedURL)
				}
			} else if cl.FeedURL != wantFeed {
				t.Errorf("S14 candidate %d clip %d feed = %q, want %q", i, j, cl.FeedURL, wantFeed)
			}
			if wantGUID := fmt.Sprintf("guid-%02d-%02d", i, j); cl.EpisodeGUID != wantGUID {
				t.Errorf("S14 candidate %d clip %d guid = %q, want %q", i, j, cl.EpisodeGUID, wantGUID)
			}
		}
	}
}
