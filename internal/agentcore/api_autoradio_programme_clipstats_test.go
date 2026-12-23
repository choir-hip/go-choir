package agentcore

// Podcast clip delivery diagnostics and the server's clip strings. On
// 2026-12-23 a phone played 12 stories and no clip, and nothing said where the
// clips were lost. Failure list, written first:
//   D1. the completion line of a non-open stretch has no clip counts, or an
//       open one has them;
//   D2. a refused clip (no usable fingerprint, no playable address, the
//       programme's own check) is not counted;
//   D3. a long episode title or a multi-byte quote makes the whole clip vanish
//       (the phone cuts these; the server refused them);
//   D4. clips offered and none placed gives no reason: the model wrote none, its
//       line was dropped, or the lookup failed;
//   D5. a placed clip is not counted as placed;
//   D6. a request with clips does not name the clip-bearing candidates to the
//       model after the candidate list, or one without clips does.

import (
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"
)

func clipDoneLine(t *testing.T, logged string) string {
	t.Helper()
	for _, l := range strings.Split(logged, "\n") {
		if strings.Contains(l, "autoradio programme: stretch=") {
			return l
		}
	}
	t.Fatalf("no completion line:\n%s", logged)
	return ""
}

func wantIn(t *testing.T, name, line string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(line, w) {
			t.Errorf("%s: %q lacks %q", name, line, w)
		}
	}
}

func clipLineOf(id string) string {
	return progLine(m2(map[string]any{"kind": "podcast_clip", "title": "Test Show on the harbour", "clip": id, "text": "Listen to the harbour master.", "p_heard": 0.7, "caused_by": "importance"}))
}

func TestD1_D2_D5_TheCompletionLineCountsTheClips(t *testing.T) {
	unplayable := platformClip(srvClipB, "/harbour-2", 10, 66)
	unplayable["audio_url"] = "ftp://x.example/a.mp3"
	unseekable := platformClip(srvClipC, "/harbour-2", 10, 66)
	delete(unseekable, "fingerprint")
	noQuote := platformClip(srvClipD, "/harbour-2", 10, 66)
	noQuote["quote"] = ""
	p := newClipProxy(t, clipReply(platformClip(srvClipA, "/harbour-1", 10, 66), unplayable, unseekable, noQuote))
	rt, _ := radioRuntime(t, linesScript(titled("First", nil), clipLineOf(srvClipA)))
	rt.cfg.CorpusdURL = p.srv.URL
	buf := clipCaptureLog(t)
	progRun(t, rt, progBody())
	line := clipDoneLine(t, buf.String())
	wantIn(t, "D2", line, "clips{phone=0 server=1 offered=1 filtered_unrelocatable=1 filtered_url=1 filtered_check=1 emitted=1 placed=1 dropped=0}")
	if strings.Contains(line, "clips_reason") {
		t.Errorf("D5: a placed clip still gives a reason: %q", line)
	}

	rt2, _ := clipRuntime(t, p)
	buf.Reset()
	progRun(t, rt2, progBody(func(m map[string]any) { m["cause"] = "open" }))
	if open := clipDoneLine(t, buf.String()); strings.Contains(open, "clips{") {
		t.Errorf("D1: an open stretch logs clip counts: %q", open)
	}
}

func TestD3_LongTitlesAndMultiByteQuotesAreCutNotRefused(t *testing.T) {
	k := platformClip(srvClipA, "/harbour-1", 10, 66)
	k["episode_title"] = strings.Repeat("a very long title ", 20)
	k["quote"] = strings.Repeat("é", 280) // 560 bytes
	p := newClipProxy(t, clipReply(k))
	rt, fake := clipRuntime(t, p)
	progRun(t, rt, progBody())
	input := fake.calls[0].req.StableUser
	if !strings.Contains(input, "clip: "+srvClipA) {
		t.Fatalf("D3: the clip vanished:\n%s", input)
	}
	if !utf8.ValidString(input) {
		t.Fatal("D3: a quote was cut inside a rune")
	}
}

func TestD4_NothingPlacedSaysWhy(t *testing.T) {
	good := newClipProxy(t, clipReply(platformClip(srvClipA, "/harbour-1", 10, 66)))
	run := func(name, base string, lines ...string) string {
		rt, _ := radioRuntime(t, linesScript(lines...))
		rt.cfg.CorpusdURL = base
		buf := clipCaptureLog(t)
		progRun(t, rt, progBody())
		return clipDoneLine(t, buf.String())
	}
	wantIn(t, "D4 none written", run("none", good.srv.URL, titled("First", nil)),
		"offered=1", "emitted=0 placed=0 dropped=0", "clips_reason=", "the model wrote no podcast_clip line")
	wantIn(t, "D4 dropped", run("dropped", good.srv.URL, titled("First", nil), clipLineOf(srvClipB)),
		"offered=1", "emitted=1 placed=0 dropped=1", "clips_reason=", "is not one of this request's clips")
	bad := newClipProxy(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	wantIn(t, "D4 lookup", run("lookup", bad.srv.URL, titled("First", nil)), "offered=0", "lookup failed")
}

func TestD6_TheClipBearingCandidatesAreNamedAfterTheList(t *testing.T) {
	p := newClipProxy(t, clipReply(platformClip(srvClipA, "/harbour-2", 10, 66)))
	rt, fake := clipRuntime(t, p)
	progRun(t, rt, progBody())
	user := fake.calls[0].req.User
	wantIn(t, "D6", user, "Podcast clips are listed for these candidates: pub:harbour-2@v", "tell at least one of them")

	rt2, fake2 := radioRuntime(t, twoStoryScript())
	progRun(t, rt2, progBody())
	if strings.Contains(fake2.calls[0].req.User, "Podcast clips are listed") {
		t.Errorf("D6: a request with no clips is told of clips")
	}
}
