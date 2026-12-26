package agentcore

// P1 review fixes (docs/problems/autoradio-podcast-segment-cannot-open-episode-
// 2026-12-26.md "Review findings"). The failure list, written before the code:
//
//   P1.1 a desk clip placed on the server run sheet has a skeletal source:
//        bare clip:<id>, no audio URL/start/end, and the segment title where
//        the phone's entry has the clip's show label;
//   P1.2 the ref lacks the episode identity clip:<id>#pod:<feed>/<guid or
//        audio_url>, or its percent-encoding differs from shared Exact
//        (podcast-model.ts segment/episodeKey), including '.'/'..';
//   P1.3 a malformed feed or an identity past the 2048-byte ref bound drops
//        the clip's playback or gets the entry dropped as invalid, and a
//        guid-less clip does not fall back to the audio URL;
//   P1.4 a segment record written before feed_url/episode_guid (old record)
//        loses its stored playback fields on placement or replay, or an old
//        record without a show loses its label;
//   P1.5 a replay of the request reads the identity and playback back from
//        the segment record and leaves the same clip entry on the sheet.
//
// P1 tests through the real handler, store and run sheet; the model provider
// and the public clips route are the only fakes.

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/runsheet"
)

const (
	p1Feed = "https://feeds.example.com/bd.xml?x=1&y=2"
	p1GUID = "tag:bd.example,2026:ep/7 #x"
	p1Ref  = "clip:" + srvClipA + "#pod:https%3A%2F%2Ffeeds.example.com%2Fbd.xml%3Fx%3D1%26y%3D2/tag%3Abd.example%2C2026%3Aep%2F7%20%23x"
)

func p1ClipLine() string {
	return progLine(m2(map[string]any{
		"kind": "podcast_clip", "title": "Test Show on the harbour", "clip": srvClipA,
		"text": "Here is how Test Show put it.", "p_heard": 0.7, "caused_by": "importance",
	}))
}

func p1SheetEntry(t *testing.T, h *APIHandler, id string) runsheet.Entry {
	t.Helper()
	for _, e := range getSheet(t, h).Entries {
		if e.ID == id {
			return e
		}
	}
	t.Fatalf("P1: entry %s is not on the server sheet: %+v", id, getSheet(t, h).Entries)
	return runsheet.Entry{}
}

func p1ClipEntryID(t *testing.T, evs []sseEvent) (entryID, segmentID string) {
	t.Helper()
	for _, s := range segmentEvents(evs) {
		if s["kind"] == "podcast_clip" {
			entryID, _ = s["entry_id"].(string)
			segmentID, _ = s["segment_id"].(string)
		}
	}
	if entryID == "" || segmentID == "" {
		t.Fatalf("P1: no podcast_clip segment with id/entry_id in %+v", segmentEvents(evs))
	}
	return entryID, segmentID
}

func p1CheckPlayback(t *testing.T, label string, src *runsheet.Source, wantRef, wantLabel, wantURL string, wantStart, wantEnd float64) {
	t.Helper()
	if src == nil {
		t.Fatalf("%s: the entry has no source", label)
	}
	if src.Ref != wantRef {
		t.Errorf("%s: source.ref = %q, want %q", label, src.Ref, wantRef)
	}
	if src.Label != wantLabel {
		t.Errorf("%s: source.label = %q, want %q", label, src.Label, wantLabel)
	}
	if src.ClipID != srvClipA {
		t.Errorf("%s: source.clip_id = %q, want %q", label, src.ClipID, srvClipA)
	}
	if src.URL != wantURL {
		t.Errorf("%s: source.url = %q, want %q", label, src.URL, wantURL)
	}
	if src.Start == nil || *src.Start != wantStart || src.End == nil || *src.End != wantEnd {
		t.Errorf("%s: source range = (%v, %v), want (%v, %v)", label, src.Start, src.End, wantStart, wantEnd)
	}
}

func TestP1_1_2_5_TheServerSheetClipKeepsPlaybackEpisodeAndReplay(t *testing.T) {
	clip := platformClip(srvClipA, "/harbour-1", 10, 66.5)
	clip["feed_url"], clip["episode_guid"] = p1Feed, p1GUID
	p := newClipProxy(t, clipReply(clip))
	rt, _ := radioRuntime(t, linesScript(titled("First", nil), p1ClipLine()))
	rt.cfg.CorpusdURL = p.srv.URL
	h := NewAPIHandler(rt)
	w := httptest.NewRecorder()
	progServe(h, w, progBody())
	evs := parseSSE(t, w.Body.String())
	entryID, segmentID := p1ClipEntryID(t, evs)

	placed := p1SheetEntry(t, h, entryID)
	if placed.Kind != runsheet.KindClip || placed.Source == nil {
		t.Fatalf("P1.1: the sheet entry is %+v", placed)
	}
	p1CheckPlayback(t, "P1.1 live", placed.Source, p1Ref, "Test Show", "https://x.example/a.mp3", 10, 66.5)
	if placed.Source.End == nil {
		t.Errorf("P1.1: the entry has no end, so the phone's audioSpec would not mark it a clip")
	}

	// The segment event still carries the episode identity, and the record
	// stores the fields a replay (and an old-record read) needs.
	var clipEvent map[string]any
	for _, s := range segmentEvents(evs) {
		if s["kind"] == "podcast_clip" {
			clipEvent, _ = s["clip"].(map[string]any)
		}
	}
	if clipEvent["feed_url"] != p1Feed || clipEvent["episode_guid"] != p1GUID {
		t.Errorf("P1.5: the live clip event lost the identity: %v", clipEvent)
	}
	rec := getRecord(t, rt, segmentRecordID(stretchIDOf(t, evs), segmentID))
	if rec == nil || rec.SubjectRefs["clip_feed_url"] != p1Feed || rec.SubjectRefs["clip_episode_guid"] != p1GUID || rec.SubjectRefs["clip_audio_url"] != "https://x.example/a.mp3" {
		t.Fatalf("P1.5: the segment record lost the clip fields: %+v", rec)
	}

	// Replay: no second lookup; the record rebuilds the same segment and the
	// same clip source is on the sheet.
	w2 := httptest.NewRecorder()
	progServe(h, w2, progBody())
	evs2 := parseSSE(t, w2.Body.String())
	if p.count() != 1 {
		t.Fatalf("P1.5: %d clip lookups after the replay, want 1", p.count())
	}
	for _, s := range segmentEvents(evs2) {
		if s["kind"] == "podcast_clip" {
			c, _ := s["clip"].(map[string]any)
			if c["feed_url"] != p1Feed || c["episode_guid"] != p1GUID || c["audio_url"] != "https://x.example/a.mp3" {
				t.Errorf("P1.5: the replayed clip event lost fields: %v", c)
			}
		}
	}
	replayed := p1SheetEntry(t, h, entryID)
	p1CheckPlayback(t, "P1.5 replay", replayed.Source, p1Ref, "Test Show", "https://x.example/a.mp3", 10, 66.5)

	// The sheet GET is JSON: the pointers and omitempty fields survive the wire.
	wire, err := json.Marshal(placed)
	if err != nil {
		t.Fatal(err)
	}
	var back runsheet.Entry
	if err := json.Unmarshal(wire, &back); err != nil {
		t.Fatal(err)
	}
	p1CheckPlayback(t, "P1.5 json", back.Source, p1Ref, "Test Show", "https://x.example/a.mp3", 10, 66.5)
	if !strings.Contains(string(wire), `"clip_id":"`+srvClipA+`"`) {
		t.Errorf("P1.5: the wire entry lacks clip_id: %s", wire)
	}
}

func TestP1_3_4_SheetClipSourceCases(t *testing.T) {
	entryFor := func(s *programmeSegment) (runsheet.Entry, bool) {
		c := &programmeCall{stretchID: "s1"}
		e, ok := c.programmeEntry(s)
		if !ok {
			return e, false
		}
		// Every clip entry must be placeable by the one reducer.
		_, res, err := runsheet.Apply(runsheet.RunSheet{}, runsheet.Op{OpID: "o" + e.ID, By: runsheet.ByDesk, Op: runsheet.OpPlace, At: runsheet.AtEnd, Entry: &e, Reason: "test"})
		if err != nil || !res.Applied {
			t.Errorf("P1.3: the reducer refused the clip entry (%v, %+v): %+v", err, res, e)
		}
		return e, ok
	}
	base := func() *programmeSegment {
		return &programmeSegment{
			ID: "s1.s1", Kind: "podcast_clip", Content: true, Title: "Clip title", Text: "Lead in.",
			ClipID: srvClipA, ClipShow: "Test Show", ClipSeconds: 56.5,
			ClipAudioURL: "https://x.example/a.mp3", ClipStart: 10, ClipEnd: 66.5,
		}
	}

	t.Run("guid fallback to the audio url", func(t *testing.T) {
		s := base()
		s.ClipFeedURL = p1Feed
		want := "clip:" + srvClipA + "#pod:https%3A%2F%2Ffeeds.example.com%2Fbd.xml%3Fx%3D1%26y%3D2/https%3A%2F%2Fx.example%2Fa.mp3"
		e, ok := entryFor(s)
		if !ok {
			t.Fatal("no entry")
		}
		p1CheckPlayback(t, "fallback", e.Source, want, "Test Show", "https://x.example/a.mp3", 10, 66.5)
	})

	t.Run("dot segments use the shared Exact path segment encoding", func(t *testing.T) {
		for name, c := range map[string]struct{ feed, guid, wantKey string }{
			".":  {"https://x.example/feed.xml", ".", "pod:https%3A%2F%2Fx.example%2Ffeed.xml/%2E"},
			"..": {"https://x.example/feed.xml", "..", "pod:https%3A%2F%2Fx.example%2Ffeed.xml/%2E%2E"},
		} {
			s := base()
			s.ClipFeedURL, s.ClipEpisodeGUID = c.feed, c.guid
			e, ok := entryFor(s)
			if !ok {
				t.Fatalf("%s: no entry", name)
			}
			p1CheckPlayback(t, name, e.Source, "clip:"+srvClipA+"#"+c.wantKey, "Test Show", "https://x.example/a.mp3", 10, 66.5)
		}
	})

	t.Run("malformed feed keeps playback and drops the identity", func(t *testing.T) {
		for _, bad := range []string{"https://?x", "https://#x", "https://:80/x", "file:///tmp/f.xml", "https:///f.xml"} {
			s := base()
			s.ClipFeedURL, s.ClipEpisodeGUID = bad, p1GUID
			e, ok := entryFor(s)
			if !ok {
				t.Fatalf("%q: no entry", bad)
			}
			p1CheckPlayback(t, bad, e.Source, "clip:"+srvClipA, "Test Show", "https://x.example/a.mp3", 10, 66.5)
		}
	})

	t.Run("padded feed is trimmed like shared webURL", func(t *testing.T) {
		s := base()
		s.ClipFeedURL, s.ClipEpisodeGUID = "  "+p1Feed+"\n", p1GUID
		e, ok := entryFor(s)
		if !ok {
			t.Fatal("no entry")
		}
		p1CheckPlayback(t, "padded", e.Source, p1Ref, "Test Show", "https://x.example/a.mp3", 10, 66.5)
	})

	t.Run("an old record without feed or guid keeps playback on the bare ref", func(t *testing.T) {
		s := base()
		e, ok := entryFor(s)
		if !ok {
			t.Fatal("no entry")
		}
		p1CheckPlayback(t, "old record", e.Source, "clip:"+srvClipA, "Test Show", "https://x.example/a.mp3", 10, 66.5)
	})

	t.Run("an old record without clip_show labels with the segment title", func(t *testing.T) {
		s := base()
		s.ClipShow = ""
		e, ok := entryFor(s)
		if !ok {
			t.Fatal("no entry")
		}
		p1CheckPlayback(t, "old label", e.Source, "clip:"+srvClipA, "Clip title", "https://x.example/a.mp3", 10, 66.5)
	})

	t.Run("an old record without playback keeps the bare source valid", func(t *testing.T) {
		s := base()
		s.ClipAudioURL, s.ClipStart, s.ClipEnd = "", 0, 0
		e, ok := entryFor(s)
		if !ok {
			t.Fatal("no entry")
		}
		src := e.Source
		if src == nil || src.Ref != "clip:"+srvClipA || src.URL != "" || src.Start != nil || src.End != nil || src.Label != "Test Show" || src.ClipID != srvClipA {
			t.Fatalf("old no-playback source = %+v", src)
		}
	})

	t.Run("the ref is kept up to the bound exactly and past it playback stays", func(t *testing.T) {
		const feed = "https://f.example.com/"
		prefix := "clip:" + srvClipA + "#pod:https%3A%2F%2Ff.example.com%2F/"
		fill := strings.Repeat("g", runsheet.MaxURLBytes-len(prefix))
		at := base()
		at.ClipFeedURL, at.ClipEpisodeGUID = feed, fill
		e, ok := entryFor(at)
		if !ok {
			t.Fatal("no exact-bound entry")
		}
		if e.Source == nil || e.Source.Ref != prefix+fill || len(e.Source.Ref) != runsheet.MaxURLBytes {
			t.Fatalf("exact-bound ref length %d, want %d: %.70q", len(e.Source.Ref), runsheet.MaxURLBytes, e.Source.Ref)
		}
		p1CheckPlayback(t, "exact bound", e.Source, prefix+fill, "Test Show", "https://x.example/a.mp3", 10, 66.5)

		over := base()
		over.ClipFeedURL, over.ClipEpisodeGUID = feed, fill+"g"
		e, ok = entryFor(over)
		if !ok {
			t.Fatal("no over-bound entry")
		}
		p1CheckPlayback(t, "over bound", e.Source, "clip:"+srvClipA, "Test Show", "https://x.example/a.mp3", 10, 66.5)

		// Over-bound by a long feed rather than a long guid.
		overFeed := base()
		overFeed.ClipFeedURL = feed + strings.Repeat("/", 1500)
		overFeed.ClipEpisodeGUID = "g"
		e, ok = entryFor(overFeed)
		if !ok {
			t.Fatal("no long-feed entry")
		}
		p1CheckPlayback(t, "long feed", e.Source, "clip:"+srvClipA, "Test Show", "https://x.example/a.mp3", 10, 66.5)
	})
}

func TestP1_4_AnOldClipRecordReplaysWithPlaybackAndNoEpisode(t *testing.T) {
	// A record written before the feed/guid fields existed: the public clips
	// answer carries no feed_url/episode_guid, so the stored record has the
	// playback fields only.
	p := newClipProxy(t, clipReply(platformClip(srvClipA, "/harbour-1", 10, 66.5)))
	rt, _ := radioRuntime(t, linesScript(titled("First", nil), p1ClipLine()))
	rt.cfg.CorpusdURL = p.srv.URL
	h := NewAPIHandler(rt)
	w := httptest.NewRecorder()
	progServe(h, w, progBody())
	evs := parseSSE(t, w.Body.String())
	entryID, segmentID := p1ClipEntryID(t, evs)

	rec := getRecord(t, rt, segmentRecordID(stretchIDOf(t, evs), segmentID))
	if rec == nil {
		t.Fatal("P1.4: no segment record")
	}
	if rec.SubjectRefs["clip_feed_url"] != "" || rec.SubjectRefs["clip_episode_guid"] != "" {
		t.Fatalf("P1.4: the test's public answer unexpectedly stored an identity: %+v", rec.SubjectRefs)
	}
	if rec.SubjectRefs["clip_audio_url"] != "https://x.example/a.mp3" || rec.SubjectRefs["clip_show"] != "Test Show" {
		t.Fatalf("P1.4: the old-style record lost playback fields: %+v", rec.SubjectRefs)
	}
	placed := p1SheetEntry(t, h, entryID)
	p1CheckPlayback(t, "P1.4 live", placed.Source, "clip:"+srvClipA, "Test Show", "https://x.example/a.mp3", 10, 66.5)

	w2 := httptest.NewRecorder()
	progServe(h, w2, progBody())
	parseSSE(t, w2.Body.String())
	if p.count() != 1 {
		t.Fatalf("P1.4: %d lookups after the replay, want 1", p.count())
	}
	replayed := p1SheetEntry(t, h, entryID)
	p1CheckPlayback(t, "P1.4 replay", replayed.Source, "clip:"+srvClipA, "Test Show", "https://x.example/a.mp3", 10, 66.5)
}
