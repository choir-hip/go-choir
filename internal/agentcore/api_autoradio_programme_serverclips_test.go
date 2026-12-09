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
//       repeated route= and limit=200 form of the public route;
//   S3. a candidate the phone did send clips for is asked about again, its clips
//       are doubled, or a clip id the request already holds is attached twice;
//   S4. more than 3 clips are attached to one candidate, or a clip outside the
//       programme's own 5 to 300 second check or its field bounds is attached;
//   S5. a lookup that fails (500, garbage, a stall past the deadline, no proxy
//       URL) fails the programme, or leaves no log line;
//   S6. a request with nothing to look up (every candidate has clips, or only
//       takes) still calls the proxy;
//   S7. more candidate routes than the public route takes could be sent in one
//       call.

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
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

func platformClip(id, route string, start, end float64) map[string]any {
	return map[string]any{
		"clip_id": id, "story": map[string]any{"route": route, "version": 1, "title": "t"},
		"show": "Test Show", "episode_title": "Episode one", "published": "2026-11-16T09:00:00Z",
		"audio_url": "https://x.example/a.mp3", "start": start, "end": end,
		"quote": "the harbour reopened after repairs", "support": 0.9,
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
		rt.cfg.ProxyURL = p.srv.URL
	}
	return rt, fake
}

func clipCaptureLog(t *testing.T) *bytes.Buffer {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(log.Writer()) })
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
	for _, want := range []string{"GET /api/platform/podcast-clips?", "route=harbour-1", "route=harbour-2", "route=budget-3", "limit=200"} {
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
		progLine(m2(map[string]any{"kind": "podcast_clip", "title": "Test Show on the harbour", "clip": srvClipA, "text": "Here is how Test Show put it."})),
	))
	rt.cfg.ProxyURL = p.srv.URL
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

func TestS4_AtMostThreePerCandidateAndOnlyClipsTheProgrammeAccepts(t *testing.T) {
	long := platformClip(srvClipD, "/harbour-1", 0, 301)
	short := platformClip(srvClipE, "/harbour-1", 0, 4)
	noQuote := platformClip("clip-4444444444444444dddddddd", "/harbour-1", 0, 30)
	noQuote["quote"] = ""
	badID := platformClip("not-a-clip", "/harbour-1", 0, 30)
	other := platformClip("clip-5555555555555555eeeeeeee", "/elsewhere", 0, 30) // a story the request did not ask for
	p := newClipProxy(t, clipReply(long, short, noQuote, badID, other,
		platformClip(srvClipA, "/harbour-1", 0, 30),
		platformClip(srvClipB, "/harbour-1", 0, 30),
		platformClip(srvClipC, "/harbour-1", 0, 30),
		platformClip("clip-6666666666666666ffffffff", "/harbour-1", 0, 30),
	))
	rt, fake := clipRuntime(t, p)
	progRun(t, rt, progBody())
	input := fake.calls[0].req.StableUser
	if n := strings.Count(input, "clip: clip-"); n != programmeMaxClipsPerCand {
		t.Errorf("S4: %d clips reached the model, want %d", n, programmeMaxClipsPerCand)
	}
	for _, bad := range []string{srvClipD, srvClipE, "clip-4444444444444444dddddddd", "not-a-clip", "clip-5555555555555555eeeeeeee", "clip-6666666666666666ffffffff"} {
		if strings.Contains(input, bad) {
			t.Errorf("S4: %s reached the model", bad)
		}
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
		"no proxy url": func(t *testing.T) *Runtime {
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
