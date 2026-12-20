package agentcore

// K17 S2: the thin-client Autoradio API (docs/reference/autoradio-thin-client.md).
// The failure list, written before the code:
//
//	T1  an unauthenticated call is served; a wrong method is not 405;
//	T2  the thin programme reorders the desk's order (fresh-first is the
//	    desk's), drops an entry's updated_at, drops a clip's clip_id or its
//	    DAI source (url, start, end), or omits speech for an entry with words;
//	T3  a response exceeds the payload cap however many or however large the
//	    entries, or truncation is silent (no truncated flag, no total);
//	T4  a bad limit is accepted, an excess limit is not clamped;
//	T5  an unchanged sheet is re-sent instead of 304, or a changed one is 304;
//	T6  the queue page repeats or skips entries, or an unknown after is not 404;
//	T7  speech lacks Content-Type, ETag, Accept-Ranges or Cache-Control, ignores
//	    If-None-Match or Range, or a bad range is not 416;
//	T8  one owner's line is reachable by another owner or through the public
//	    cache; a private line enters the shared namespace; a public line is not
//	    shared;
//	T9  an unconfigured host fakes audio, writes a cache file, or answers
//	    anything but 503 "speech synthesis unavailable"; the programme still
//	    advertises speech URLs it cannot serve;
//	T10 text over the bound is synthesised (not 413);
//	T11 a failing synthesiser leaves a file or is not an error; concurrent
//	    identical requests synthesise more than once;
//	T12 an unknown entry is not 404, a malformed id is not 400, an entry
//	    without words has audio;
//	T13 the desk's placed entry loses the story's updated_at.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/runsheet"
	"github.com/yusefmosiah/go-choir/internal/speechcache"
)

const thinOtherOwner = "owner-2"

// thinWAV is a minimal RIFF/WAVE the cache accepts as audio.
func thinWAV(tag string, n int) []byte {
	b := []byte("RIFF\x00\x00\x00\x00WAVEfmt " + tag)
	for len(b) < n {
		b = append(b, byte(len(b)))
	}
	return b
}

type thinSynth struct {
	calls atomic.Int64
	delay time.Duration
	err   error
}

func (s *thinSynth) Engine() string             { return "thin-test-v1" }
func (s *thinSynth) DefaultVoice() string       { return "v" }
func (s *thinSynth) Format() speechcache.Format { return speechcache.FormatWAV }
func (s *thinSynth) Synthesize(_ context.Context, r speechcache.Request) ([]byte, error) {
	s.calls.Add(1)
	time.Sleep(s.delay)
	if s.err != nil {
		return nil, s.err
	}
	return thinWAV(r.Text, 4096), nil
}

func thinHandler(t *testing.T, synth speechcache.Synthesizer, mut ...func(*speechcache.Options)) (*Runtime, *APIHandler, *speechcache.Cache) {
	t.Helper()
	rt, h := sheetRT(t)
	o := speechcache.Options{Dir: t.TempDir(), Synth: synth}
	for _, m := range mut {
		m(&o)
	}
	c, err := speechcache.New(o)
	if err != nil {
		t.Fatal(err)
	}
	h.SetSpeechCache(c)
	return rt, h, c
}

// thinPlace puts desk entries ahead (or on air) as the programme route does.
func thinPlace(t *testing.T, h *APIHandler, owner string, entries ...runsheet.Entry) {
	t.Helper()
	for i := range entries {
		e := &entries[i]
		e.PlacedBy, e.State = runsheet.ByDesk, runsheet.StateAhead
		if e.EstSeconds == 0 {
			e.EstSeconds = 30
		}
		res, err := h.applySheetOps(context.Background(), owner, sheetOwnerID, []runsheet.Op{{
			OpID: "o" + e.ID, By: runsheet.ByDesk, Op: runsheet.OpPlace, At: runsheet.AtEnd, Entry: e, Reason: "test",
		}}, true)
		if err != nil || len(res) != 1 || !res[0].Applied {
			t.Fatalf("place %s: %v %+v", e.ID, err, res)
		}
	}
}

func thinStory(id, title, text, updatedAt string) runsheet.Entry {
	return runsheet.Entry{ID: id, Kind: runsheet.KindStory, Title: title, Text: text, UpdatedAt: updatedAt,
		Source: &runsheet.Source{Ref: "pub:/stories/" + id + "@v1", Label: title},
		Cites:  []runsheet.Cite{{Ref: "pub:/stories/" + id + "@v1", Role: runsheet.RoleSubject, Label: title}}}
}

func thinGet(h *APIHandler, owner, path string, hdr ...string) *httptest.ResponseRecorder {
	return thinDo(h, http.MethodGet, owner, path, hdr...)
}

func thinDo(h *APIHandler, method, owner, path string, hdr ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if owner != "" {
		req.Header.Set("X-Authenticated-User", owner)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	switch {
	case strings.HasPrefix(path, "/api/autoradio/thin/speech/"):
		h.HandleAutoradioThinSpeech(rec, req)
	case strings.HasPrefix(path, "/api/autoradio/thin/queue"):
		h.HandleAutoradioThinQueue(rec, req)
	default:
		h.HandleAutoradioThinProgramme(rec, req)
	}
	return rec
}

func thinProgramme(t *testing.T, h *APIHandler, owner, query string) ThinProgramme {
	t.Helper()
	rec := thinGet(h, owner, "/api/autoradio/thin/programme"+query)
	if rec.Code != http.StatusOK {
		t.Fatalf("programme: %d %s", rec.Code, rec.Body.String())
	}
	var p ThinProgramme
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func thinFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// T1
func TestAutoradioThinRequiresAuthAndGet(t *testing.T) {
	_, h, _ := thinHandler(t, &thinSynth{})
	for _, p := range []string{"/api/autoradio/thin/programme", "/api/autoradio/thin/queue", "/api/autoradio/thin/speech/e1"} {
		if rec := thinGet(h, "", p); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s unauthenticated = %d, want 401", p, rec.Code)
		}
		if rec := thinDo(h, http.MethodPost, progOwner, p); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s POST = %d, want 405", p, rec.Code)
		}
	}
	// An unauthenticated speech request reveals nothing about whether an entry exists.
	thinPlace(t, h, progOwner, thinStory("e1", "One", "Words.", ""))
	a := thinGet(h, "", "/api/autoradio/thin/speech/e1")
	b := thinGet(h, "", "/api/autoradio/thin/speech/nope")
	if a.Code != b.Code || a.Body.String() != b.Body.String() {
		t.Fatalf("unauthenticated answers differ: %d %q vs %d %q", a.Code, a.Body, b.Code, b.Body)
	}
}

// T2
func TestAutoradioThinProgrammePreservesOrderFreshnessClipAndSpeech(t *testing.T) {
	_, h, _ := thinHandler(t, &thinSynth{})
	start, end := 120.5, 188.25
	thinPlace(t, h, progOwner,
		thinStory("e-open", "Today first", "Fresh words.", "2026-12-20T05:00:00Z"),
		thinStory("e-two", "Yesterday second", "Older words.", "2026-12-19T07:00:00Z"),
		runsheet.Entry{ID: "e-clip", Kind: runsheet.KindClip, Title: "Show: Episode", Text: "Here is the clip.",
			Source: &runsheet.Source{Ref: "clip:clip-0123456789ab", Label: "Show: Episode", ClipID: "clip-0123456789ab",
				URL: "https://cdn.example.com/ep.mp3?dai=1", Start: &start, End: &end},
			EstSeconds: 90},
		runsheet.Entry{ID: "e-page", Kind: runsheet.KindPage, Title: "A page", EstSeconds: 10}, // no words
	)
	// Put the first on air.
	if _, err := h.applySheetOps(context.Background(), progOwner, sheetOwnerID, []runsheet.Op{{
		OpID: "air1", By: runsheet.ByPhone, Op: runsheet.OpAired, ID: "e-open", State: runsheet.StateOnAir, BaseVersion: 0,
	}}, true); err != nil {
		t.Fatal(err)
	}
	p := thinProgramme(t, h, progOwner, "")
	if p.OnAir == nil || p.OnAir.ID != "e-open" || p.OnAir.State != "on_air" {
		t.Fatalf("on_air = %+v", p.OnAir)
	}
	var ids []string
	for _, e := range p.Queue {
		ids = append(ids, e.ID)
	}
	if strings.Join(ids, ",") != "e-two,e-clip,e-page" {
		t.Fatalf("queue order = %v: the desk's order is the programme's", ids)
	}
	if p.OnAir.UpdatedAt != "2026-12-20T05:00:00Z" || p.Queue[0].UpdatedAt != "2026-12-19T07:00:00Z" {
		t.Fatalf("updated_at lost: %q %q", p.OnAir.UpdatedAt, p.Queue[0].UpdatedAt)
	}
	clip := p.Queue[1]
	if clip.Clip == nil || clip.Clip.ClipID != "clip-0123456789ab" || clip.Clip.URL != "https://cdn.example.com/ep.mp3?dai=1" ||
		clip.Clip.Start == nil || *clip.Clip.Start != 120.5 || clip.Clip.End == nil || *clip.Clip.End != 188.25 {
		t.Fatalf("clip attribution stripped: %+v", clip.Clip)
	}
	if clip.Clip.Lookup != "/api/platform/podcast-clips" {
		t.Fatalf("clip lookup = %q", clip.Clip.Lookup)
	}
	if p.OnAir.SpeechURL != "/api/autoradio/thin/speech/e-open" || clip.SpeechURL != "/api/autoradio/thin/speech/e-clip" {
		t.Fatalf("speech urls: %q %q", p.OnAir.SpeechURL, clip.SpeechURL)
	}
	if p.Queue[2].SpeechURL != "" {
		t.Fatalf("an entry with no words has a speech url: %q", p.Queue[2].SpeechURL)
	}
	if !p.Speech.Available || p.Speech.ContentType != "audio/wav" || p.Speech.Format != "wav" {
		t.Fatalf("speech = %+v", p.Speech)
	}
	if p.QueueTotal != 3 || p.Truncated {
		t.Fatalf("total %d truncated %v", p.QueueTotal, p.Truncated)
	}
	if p.Limits.MaxBytes != thinMaxBytes || p.Limits.MaxAhead != thinAheadMax {
		t.Fatalf("limits = %+v", p.Limits)
	}
	if p.Version == 0 || p.GeneratedAt == "" {
		t.Fatalf("version/generated_at missing: %+v", p)
	}
}

// T2b: heard entries are the recent tail, most recent last, at most thinRecentMax.
func TestAutoradioThinRecentTail(t *testing.T) {
	_, h, _ := thinHandler(t, &thinSynth{})
	var es []runsheet.Entry
	for i := 0; i < 6; i++ {
		es = append(es, thinStory("r"+string(rune('0'+i)), "T", "w", ""))
	}
	thinPlace(t, h, progOwner, es...)
	for i := 0; i < 5; i++ {
		id := "r" + string(rune('0'+i))
		for j, st := range []runsheet.State{runsheet.StateOnAir, runsheet.StateHeard} {
			op := runsheet.Op{OpID: "a" + id + string(rune('0'+j)), By: runsheet.ByPhone, Op: runsheet.OpAired, ID: id, State: st}
			if st == runsheet.StateHeard {
				op.Ended = &runsheet.Ended{Outcome: runsheet.OutcomeFinished}
			}
			res, err := h.applySheetOps(context.Background(), progOwner, sheetOwnerID, []runsheet.Op{op}, true)
			if err != nil || !res[0].Applied {
				t.Fatalf("aired %s %s: %v %+v", id, st, err, res)
			}
		}
	}
	p := thinProgramme(t, h, progOwner, "")
	var ids []string
	for _, e := range p.Recent {
		ids = append(ids, e.ID)
	}
	if strings.Join(ids, ",") != "r2,r3,r4" {
		t.Fatalf("recent = %v, want the last three heard, most recent last", ids)
	}
	if p.OnAir != nil || len(p.Queue) != 1 || p.Queue[0].ID != "r5" {
		t.Fatalf("on_air %+v queue %+v", p.OnAir, p.Queue)
	}
	if p.Recent[2].Ended != "finished" {
		t.Fatalf("ended = %q", p.Recent[2].Ended)
	}
}

// T3
func TestAutoradioThinPayloadIsBoundedHoweverBigTheSheet(t *testing.T) {
	_, h, _ := thinHandler(t, &thinSynth{})
	long := strings.Repeat("é", 4000) // 8000 bytes of text
	var es []runsheet.Entry
	for i := 0; i < 60; i++ {
		e := thinStory("e"+string(rune('a'+i/26))+string(rune('a'+i%26)), strings.Repeat("T", 280), long, "2026-12-20T05:00:00Z")
		e.Cites = nil
		for j := 0; j < runsheet.MaxCites; j++ {
			e.Cites = append(e.Cites, runsheet.Cite{Ref: "pub:/s/" + strings.Repeat("x", 1000) + string(rune('a'+j)), Role: runsheet.RoleMentioned, Label: strings.Repeat("L", 400)})
		}
		e.Source = &runsheet.Source{Ref: "pub:/s/" + strings.Repeat("r", 2000), Label: strings.Repeat("S", 400), URL: "https://example.com/" + strings.Repeat("u", 2000)}
		es = append(es, e)
	}
	thinPlace(t, h, progOwner, es...)
	rec := thinGet(h, progOwner, "/api/autoradio/thin/programme?ahead=30")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() > thinMaxBytes {
		t.Fatalf("response is %d bytes, cap %d", rec.Body.Len(), thinMaxBytes)
	}
	var p ThinProgramme
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if !p.Truncated || p.QueueTotal != 60 || len(p.Queue) == 0 || len(p.Queue) >= 30 {
		t.Fatalf("truncated=%v total=%d queue=%d: truncation must be stated and keep a prefix", p.Truncated, p.QueueTotal, len(p.Queue))
	}
	// The kept entries are the desk's first, in order.
	for i, e := range p.Queue {
		if e.ID != es[i].ID {
			t.Fatalf("queue[%d] = %s, want %s", i, e.ID, es[i].ID)
		}
	}
	if len(p.Queue[0].Caption) > thinCaptionBytes+4 || strings.Contains(p.Queue[0].Caption, "�") {
		t.Fatalf("caption is %d bytes or cut mid-rune: %q", len(p.Queue[0].Caption), p.Queue[0].Caption)
	}
	if len(p.Queue[0].Cites) > thinCitesMax {
		t.Fatalf("cites = %d", len(p.Queue[0].Cites))
	}
	// The same bound holds for the queue route.
	q := thinGet(h, progOwner, "/api/autoradio/thin/queue?limit=30")
	if q.Code != http.StatusOK || q.Body.Len() > thinMaxBytes {
		t.Fatalf("queue: %d, %d bytes", q.Code, q.Body.Len())
	}
}

// T4
func TestAutoradioThinLimitParameters(t *testing.T) {
	_, h, _ := thinHandler(t, &thinSynth{})
	for _, q := range []string{"?ahead=abc", "?ahead=-1", "?ahead=0", "?recent=-2", "?recent=99999999999999999999"} {
		if rec := thinGet(h, progOwner, "/api/autoradio/thin/programme"+q); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", q, rec.Code)
		}
	}
	for _, q := range []string{"?limit=x", "?limit=0"} {
		if rec := thinGet(h, progOwner, "/api/autoradio/thin/queue"+q); rec.Code != http.StatusBadRequest {
			t.Errorf("queue %s = %d, want 400", q, rec.Code)
		}
	}
	var es []runsheet.Entry
	for i := 0; i < 40; i++ {
		es = append(es, thinStory("s"+string(rune('a'+i/26))+string(rune('a'+i%26)), "T", "w", ""))
	}
	thinPlace(t, h, progOwner, es...)
	if p := thinProgramme(t, h, progOwner, "?ahead=1000"); len(p.Queue) != thinAheadMax {
		t.Fatalf("excess ahead was not clamped: %d", len(p.Queue))
	}
	if p := thinProgramme(t, h, progOwner, "?ahead=2"); len(p.Queue) != 2 || p.QueueTotal != 40 || !p.Truncated {
		t.Fatalf("ahead=2: %d total %d truncated %v", len(p.Queue), p.QueueTotal, p.Truncated)
	}
	if p := thinProgramme(t, h, progOwner, ""); len(p.Queue) != thinAheadDefault {
		t.Fatalf("default ahead = %d, want %d", len(p.Queue), thinAheadDefault)
	}
}

// T5
func TestAutoradioThinConditionalGet(t *testing.T) {
	_, h, _ := thinHandler(t, &thinSynth{})
	thinPlace(t, h, progOwner, thinStory("c1", "One", "w", ""))
	for _, path := range []string{"/api/autoradio/thin/programme", "/api/autoradio/thin/queue"} {
		first := thinGet(h, progOwner, path)
		etag := first.Header().Get("ETag")
		if first.Code != 200 || etag == "" || first.Header().Get("Cache-Control") == "" {
			t.Fatalf("%s first: %d etag %q cc %q", path, first.Code, etag, first.Header().Get("Cache-Control"))
		}
		again := thinGet(h, progOwner, path, "If-None-Match", etag)
		if again.Code != http.StatusNotModified || again.Body.Len() != 0 {
			t.Fatalf("%s unchanged: %d with %d bytes", path, again.Code, again.Body.Len())
		}
	}
	etag := thinGet(h, progOwner, "/api/autoradio/thin/programme").Header().Get("ETag")
	thinPlace(t, h, progOwner, thinStory("c2", "Two", "w", ""))
	moved := thinGet(h, progOwner, "/api/autoradio/thin/programme", "If-None-Match", etag)
	if moved.Code != http.StatusOK || moved.Header().Get("ETag") == etag {
		t.Fatalf("a changed sheet: %d etag %q (was %q)", moved.Code, moved.Header().Get("ETag"), etag)
	}
	// Another owner's identical sheet version is not this owner's etag.
	if other := thinGet(h, thinOtherOwner, "/api/autoradio/thin/programme", "If-None-Match", etag); other.Code == http.StatusNotModified {
		// versions differ here (the other owner's sheet is empty), but the etag must never
		// carry across owners in general: see the owner binding in the tag.
		t.Fatalf("another owner got a 304 on this owner's etag")
	}
}

// T6
func TestAutoradioThinQueuePagination(t *testing.T) {
	_, h, _ := thinHandler(t, &thinSynth{})
	var es []runsheet.Entry
	for i := 0; i < 7; i++ {
		es = append(es, thinStory("q"+string(rune('0'+i)), "T", "w", ""))
	}
	thinPlace(t, h, progOwner, es...)
	type page struct {
		Version   int64       `json:"version"`
		Queue     []ThinEntry `json:"queue"`
		Total     int         `json:"queue_total"`
		NextAfter string      `json:"next_after"`
	}
	var seen []string
	after := ""
	for i := 0; i < 10; i++ {
		rec := thinGet(h, progOwner, "/api/autoradio/thin/queue?limit=3&after="+after)
		if rec.Code != 200 {
			t.Fatalf("page %d: %d %s", i, rec.Code, rec.Body)
		}
		var pg page
		_ = json.Unmarshal(rec.Body.Bytes(), &pg)
		for _, e := range pg.Queue {
			seen = append(seen, e.ID)
		}
		if pg.Total != 7 {
			t.Fatalf("total = %d", pg.Total)
		}
		if pg.NextAfter == "" {
			break
		}
		after = pg.NextAfter
	}
	if strings.Join(seen, ",") != "q0,q1,q2,q3,q4,q5,q6" {
		t.Fatalf("pages = %v: repeated or skipped", seen)
	}
	if rec := thinGet(h, progOwner, "/api/autoradio/thin/queue?after=gone"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown after = %d, want 404", rec.Code)
	}
	if rec := thinGet(h, progOwner, "/api/autoradio/thin/queue?after=bad%20id"); rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed after = %d, want 400", rec.Code)
	}
}

// T7
func TestAutoradioThinSpeechHeadersConditionalAndRange(t *testing.T) {
	syn := &thinSynth{}
	_, h, _ := thinHandler(t, syn)
	thinPlace(t, h, progOwner, thinStory("sp1", "One", "Good morning, Choir.", ""))
	rec := thinGet(h, progOwner, "/api/autoradio/thin/speech/sp1")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	body := append([]byte(nil), rec.Body.Bytes()...)
	if len(body) != 4096 || string(body[:4]) != "RIFF" {
		t.Fatalf("body is %d bytes, begins %q", len(body), body[:4])
	}
	hd := rec.Header()
	etag := hd.Get("ETag")
	if hd.Get("Content-Type") != "audio/wav" || etag == "" || !strings.HasPrefix(etag, `"`) || hd.Get("Accept-Ranges") != "bytes" ||
		!strings.Contains(hd.Get("Cache-Control"), "private") || hd.Get("X-Content-Type-Options") != "nosniff" || hd.Get("X-Speech-Cache") != "miss" {
		t.Fatalf("headers: %v", hd)
	}
	hit := thinGet(h, progOwner, "/api/autoradio/thin/speech/sp1")
	if hit.Code != 200 || hit.Header().Get("X-Speech-Cache") != "hit" || hit.Header().Get("ETag") != etag || syn.calls.Load() != 1 {
		t.Fatalf("second request: %d cache=%q etag %q calls %d", hit.Code, hit.Header().Get("X-Speech-Cache"), hit.Header().Get("ETag"), syn.calls.Load())
	}
	if nm := thinGet(h, progOwner, "/api/autoradio/thin/speech/sp1", "If-None-Match", etag); nm.Code != http.StatusNotModified || nm.Body.Len() != 0 {
		t.Fatalf("If-None-Match: %d with %d bytes", nm.Code, nm.Body.Len())
	}
	r := thinGet(h, progOwner, "/api/autoradio/thin/speech/sp1", "Range", "bytes=100-199")
	if r.Code != http.StatusPartialContent || r.Body.Len() != 100 || r.Header().Get("Content-Range") != "bytes 100-199/4096" ||
		string(r.Body.Bytes()) != string(body[100:200]) {
		t.Fatalf("Range: %d len %d cr %q", r.Code, r.Body.Len(), r.Header().Get("Content-Range"))
	}
	if r := thinGet(h, progOwner, "/api/autoradio/thin/speech/sp1", "Range", "bytes=-50"); r.Code != http.StatusPartialContent || r.Body.Len() != 50 {
		t.Fatalf("suffix range: %d len %d", r.Code, r.Body.Len())
	}
	if r := thinGet(h, progOwner, "/api/autoradio/thin/speech/sp1", "Range", "bytes=9999-"); r.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("bad range = %d, want 416", r.Code)
	}
	if hd := thinDo(h, http.MethodHead, progOwner, "/api/autoradio/thin/speech/sp1"); hd.Code != 200 || hd.Body.Len() != 0 || hd.Header().Get("Content-Length") != "4096" {
		t.Fatalf("HEAD: %d len %d cl %q", hd.Code, hd.Body.Len(), hd.Header().Get("Content-Length"))
	}
	if syn.calls.Load() != 1 {
		t.Fatalf("synth calls = %d", syn.calls.Load())
	}
}

// T8: the privacy wall, at the wire.
func TestAutoradioThinPrivateLinesNeverShared(t *testing.T) {
	syn := &thinSynth{}
	_, h, c := thinHandler(t, syn)
	const line = "You liked the chip story yesterday, so here is a follow-up."
	thinPlace(t, h, progOwner, thinStory("p1", "Personal", line, ""))
	thinPlace(t, h, thinOtherOwner, thinStory("p1", "Personal", line, "")) // same id, same words, another owner

	a := thinGet(h, progOwner, "/api/autoradio/thin/speech/p1")
	b := thinGet(h, thinOtherOwner, "/api/autoradio/thin/speech/p1")
	if a.Code != 200 || b.Code != 200 {
		t.Fatalf("%d %d", a.Code, b.Code)
	}
	if syn.calls.Load() != 2 {
		t.Fatalf("synth calls = %d: owner 2 was answered from owner 1's private audio", syn.calls.Load())
	}
	if a.Header().Get("X-Speech-Cache") != "miss" || b.Header().Get("X-Speech-Cache") != "miss" {
		t.Fatalf("both owners must miss: %q %q", a.Header().Get("X-Speech-Cache"), b.Header().Get("X-Speech-Cache"))
	}
	// Nothing entered the shared namespace; each owner's file is private.
	if fs := thinFiles(t, filepath.Join(c.Dir(), "public")); len(fs) != 0 {
		t.Fatalf("private lines entered the public namespace: %v", fs)
	}
	if fs := thinFiles(t, filepath.Join(c.Dir(), "private")); len(fs) != 2 {
		t.Fatalf("private files = %v", fs)
	}
	// An owner with no such entry cannot reach anyone's line by id.
	if rec := thinGet(h, "owner-3", "/api/autoradio/thin/speech/p1"); rec.Code != http.StatusNotFound {
		t.Fatalf("a stranger's request for p1 = %d, want 404", rec.Code)
	}
	// The public cache has no entry for the words.
	if got, ok := c.Lookup(c.PublicKey(line)); ok {
		got.Close()
		t.Fatal("the private line is in the public namespace")
	}
}

// T8b: the one text that carries no listener data is shared.
func TestAutoradioThinFallbackLineIsSharedPublicSpeech(t *testing.T) {
	syn := &thinSynth{}
	_, h, c := thinHandler(t, syn)
	e := runsheet.Entry{ID: "fb", Kind: runsheet.KindTransition, Text: programmeFallbackLine}
	thinPlace(t, h, progOwner, e)
	thinPlace(t, h, thinOtherOwner, e)
	a := thinGet(h, progOwner, "/api/autoradio/thin/speech/fb")
	b := thinGet(h, thinOtherOwner, "/api/autoradio/thin/speech/fb")
	if a.Code != 200 || b.Code != 200 || syn.calls.Load() != 1 || b.Header().Get("X-Speech-Cache") != "hit" {
		t.Fatalf("%d %d calls %d b-cache %q", a.Code, b.Code, syn.calls.Load(), b.Header().Get("X-Speech-Cache"))
	}
	if !strings.Contains(a.Header().Get("Cache-Control"), "public") {
		t.Fatalf("public speech Cache-Control = %q", a.Header().Get("Cache-Control"))
	}
	if fs := thinFiles(t, filepath.Join(c.Dir(), "public")); len(fs) != 1 {
		t.Fatalf("public files = %v", fs)
	}
	if fs := thinFiles(t, filepath.Join(c.Dir(), "private")); len(fs) != 0 {
		t.Fatalf("private files = %v", fs)
	}
}

// T9
func TestAutoradioThinUnconfiguredSynthesizerIs503AndWritesNothing(t *testing.T) {
	_, h, c := thinHandler(t, speechcache.Unavailable{})
	thinPlace(t, h, progOwner, thinStory("u1", "One", "Words.", ""))
	rec := thinGet(h, progOwner, "/api/autoradio/thin/speech/u1")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	if e.Error != "speech synthesis unavailable" {
		t.Fatalf("error = %q", e.Error)
	}
	if strings.HasPrefix(rec.Header().Get("Content-Type"), "audio/") {
		t.Fatal("the 503 claims to be audio")
	}
	if fs := thinFiles(t, c.Dir()); len(fs) != 0 {
		t.Fatalf("files written while unavailable: %v", fs)
	}
	p := thinProgramme(t, h, progOwner, "")
	if p.Speech.Available || (len(p.Queue) > 0 && p.Queue[0].SpeechURL != "") {
		t.Fatalf("the programme advertises speech the host cannot make: %+v / %+v", p.Speech, p.Queue)
	}
}

// T10
func TestAutoradioThinOversizedTextIs413(t *testing.T) {
	syn := &thinSynth{}
	_, h, _ := thinHandler(t, syn, func(o *speechcache.Options) { o.MaxTextBytes = 40 })
	thinPlace(t, h, progOwner, thinStory("big", "Big", strings.Repeat("w", 41), ""))
	rec := thinGet(h, progOwner, "/api/autoradio/thin/speech/big")
	if rec.Code != http.StatusRequestEntityTooLarge || syn.calls.Load() != 0 {
		t.Fatalf("oversized: %d calls %d body %s", rec.Code, syn.calls.Load(), rec.Body)
	}
	thinPlace(t, h, progOwner, thinStory("ok", "Ok", strings.Repeat("w", 40), ""))
	if rec := thinGet(h, progOwner, "/api/autoradio/thin/speech/ok"); rec.Code != 200 {
		t.Fatalf("text at the bound: %d", rec.Code)
	}
}

// T11
func TestAutoradioThinSynthFailureAndSingleflight(t *testing.T) {
	syn := &thinSynth{err: context.DeadlineExceeded}
	_, h, c := thinHandler(t, syn)
	thinPlace(t, h, progOwner, thinStory("f1", "One", "Words.", ""))
	rec := thinGet(h, progOwner, "/api/autoradio/thin/speech/f1")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("failing synth: %d, want 502", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "deadline") {
		t.Fatalf("the engine's error reached the wire: %s", rec.Body)
	}
	if fs := thinFiles(t, c.Dir()); len(fs) != 0 {
		t.Fatalf("files after a failed synthesis: %v", fs)
	}

	slow := &thinSynth{delay: 100 * time.Millisecond}
	_, h2, _ := thinHandler(t, slow)
	thinPlace(t, h2, progOwner, thinStory("g1", "One", "Words.", ""))
	var wg sync.WaitGroup
	codes := make([]int, 6)
	for i := range codes {
		wg.Add(1)
		go func() { defer wg.Done(); codes[i] = thinGet(h2, progOwner, "/api/autoradio/thin/speech/g1").Code }()
	}
	wg.Wait()
	for _, c := range codes {
		if c != 200 {
			t.Fatalf("codes = %v", codes)
		}
	}
	if n := slow.calls.Load(); n != 1 {
		t.Fatalf("6 concurrent identical requests ran %d syntheses, want 1", n)
	}
}

// T12
func TestAutoradioThinSpeechEntryLookup(t *testing.T) {
	_, h, _ := thinHandler(t, &thinSynth{})
	thinPlace(t, h, progOwner, runsheet.Entry{ID: "pg", Kind: runsheet.KindPage, Title: "A page", EstSeconds: 5})
	if rec := thinGet(h, progOwner, "/api/autoradio/thin/speech/nope"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown entry = %d", rec.Code)
	}
	if rec := thinGet(h, progOwner, "/api/autoradio/thin/speech/pg"); rec.Code != http.StatusNotFound {
		t.Fatalf("entry without words = %d, want 404", rec.Code)
	}
	for _, bad := range []string{"/api/autoradio/thin/speech/", "/api/autoradio/thin/speech/a%2Fb", "/api/autoradio/thin/speech/a%20b", "/api/autoradio/thin/speech/" + strings.Repeat("x", 65), "/api/autoradio/thin/speech/a/b"} {
		if rec := thinGet(h, progOwner, bad); rec.Code != http.StatusBadRequest && rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 400", bad, rec.Code)
		}
	}
}

// T13: the desk's placement carries the story's age onto the sheet entry.
func TestAutoradioThinProgrammeEntryCarriesUpdatedAt(t *testing.T) {
	c := &programmeCall{stretchID: "st1", req: programmeRequest{Candidates: []programmeCandidate{
		{Route: "/stories/a", Title: "A", ref: "pub:/stories/a@v2", UpdatedAt: "2026-12-20T04:00:00Z"},
		{Route: "/stories/b", Title: "B", ref: "pub:/stories/b@v1"},
	}}}
	seg := &programmeSegment{ID: "s1", Kind: "story", Title: "A", Text: "Words about A.",
		Cites: []programmeCite{{Ref: "pub:/stories/a@v2", Role: "subject", Label: "A"}}}
	e, ok := c.programmeEntry(seg)
	if !ok || e.UpdatedAt != "2026-12-20T04:00:00Z" {
		t.Fatalf("entry = %+v ok=%v", e, ok)
	}
	seg2 := &programmeSegment{ID: "s2", Kind: "story", Title: "B", Text: "Words about B.",
		Cites: []programmeCite{{Ref: "pub:/stories/b@v1", Role: "subject", Label: "B"}}}
	if e2, _ := c.programmeEntry(seg2); e2.UpdatedAt != "" {
		t.Fatalf("a candidate without updated_at got %q", e2.UpdatedAt)
	}
}
