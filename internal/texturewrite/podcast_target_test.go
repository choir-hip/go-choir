package texturewrite

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/quotematch"
	"github.com/yusefmosiah/go-choir/internal/sourcecontract"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list (written before code):
//  P1 empty, whitespace, control-char, traversal, or unsafe-ID strings are rejected.
//  P2 bare podcast:ep:<id>, bare podcast:transcript:<id>, and bare obj:choir.podcast_transcript:... are rejected (never unbounded full transcripts).
//  P3 spans shorter than 5s, longer than 900s, reversed, negative, zero-length, NaN, or Inf are rejected.
//  P4 valid podcast:clip:<id>, obj:choir.podcast_clip:<owner>:<id>, podcast:ep:<id>#t=<start_ms>-<end_ms>, and podcast:transcript:<id>@<start_sec>-<end_sec> parse accurately and round-trip via CanonicalURI.
//  P5 Apply with {{cite podcast:clip:... "quote"}} and {{cite podcast:ep:...#t=... "quote"}} builds schema-valid SourceEntity records (audio/transcript, timestamp_range, no web_capture) and pins ref.Doc to canonical ID + cid (clip:0 / seg:N).
//  P6 Apply error on ErrNotCaptured for a podcast handle points to choir.ReadCapture(ref.CanonicalURI(), 0, 0).
//  P7 CitedCaptureRefs returns distinct {Doc, URI} pairs in first-citation order with URI resolved from source entities.

func TestParsePublishedPodcastRef(t *testing.T) {
	accepted := []struct {
		raw      string
		isClip   bool
		clipID   string
		epID     string
		canonID  string
		startSec float64
		endSec   float64
		wantURI  string
	}{
		{
			raw:     "podcast:clip:clip-24f5743bf4a96016ecc1c0eb",
			isClip:  true,
			clipID:  "clip-24f5743bf4a96016ecc1c0eb",
			wantURI: "podcast:clip:clip-24f5743bf4a96016ecc1c0eb",
		},
		{
			raw:     "obj:choir.podcast_clip:cGxhdGZvcm0:abc123",
			isClip:  true,
			clipID:  "",
			canonID: "obj:choir.podcast_clip:cGxhdGZvcm0:abc123",
			wantURI: "obj:choir.podcast_clip:cGxhdGZvcm0:abc123",
		},
		{
			raw:      "podcast:ep:ep-8d9ea9f9b46750ee91d7aad2#t=10000-40000",
			isClip:   false,
			epID:     "ep-8d9ea9f9b46750ee91d7aad2",
			startSec: 10,
			endSec:   40,
			wantURI:  "podcast:ep:ep-8d9ea9f9b46750ee91d7aad2#t=10000-40000",
		},
		{
			raw:      "podcast:transcript:ep-8d9ea9f9b46750ee91d7aad2@12.5-42.5",
			isClip:   false,
			epID:     "ep-8d9ea9f9b46750ee91d7aad2",
			startSec: 12.5,
			endSec:   42.5,
			wantURI:  "podcast:ep:ep-8d9ea9f9b46750ee91d7aad2#t=12500-42500",
		},
		{
			raw:      "podcast:ep:ep-min#t=0-5000",
			isClip:   false,
			epID:     "ep-min",
			startSec: 0,
			endSec:   5,
			wantURI:  "podcast:ep:ep-min#t=0-5000",
		},
		{
			raw:      "podcast:ep:ep-max#t=0-900000",
			isClip:   false,
			epID:     "ep-max",
			startSec: 0,
			endSec:   900,
			wantURI:  "podcast:ep:ep-max#t=0-900000",
		},
		{
			raw:      "podcast:transcript:ep-exact5@100.1-105.1",
			isClip:   false,
			epID:     "ep-exact5",
			startSec: 100.1,
			endSec:   105.1,
			wantURI:  "podcast:ep:ep-exact5#t=100100-105100",
		},
		{
			raw:      "podcast:transcript:ep-exact900@123.456-1023.456",
			isClip:   false,
			epID:     "ep-exact900",
			startSec: 123.456,
			endSec:   1023.456,
			wantURI:  "podcast:ep:ep-exact900#t=123456-1023456",
		},
		{
			raw:      "podcast:transcript:ep-bmin@0-5",
			isClip:   false,
			epID:     "ep-bmin",
			startSec: 0,
			endSec:   5,
			wantURI:  "podcast:ep:ep-bmin#t=0-5000",
		},
		{
			raw:      "podcast:transcript:ep-bmax@0-900",
			isClip:   false,
			epID:     "ep-bmax",
			startSec: 0,
			endSec:   900,
			wantURI:  "podcast:ep:ep-bmax#t=0-900000",
		},
		{
			raw:      "podcast:transcript:ep-bend@86395-86400",
			isClip:   false,
			epID:     "ep-bend",
			startSec: 86395,
			endSec:   86400,
			wantURI:  "podcast:ep:ep-bend#t=86395000-86400000",
		},
	}
	for _, tc := range accepted {
		got, ok := ParsePublishedPodcastRef(tc.raw)
		if !ok {
			t.Fatalf("ParsePublishedPodcastRef(%q) rejected, want accepted", tc.raw)
		}
		if got.IsClip() != tc.isClip || got.IsTranscriptSpan() == tc.isClip {
			t.Fatalf("%q kind mismatch: %+v", tc.raw, got)
		}
		if got.ClipID != tc.clipID || got.EpisodeID != tc.epID || got.CanonicalID != tc.canonID {
			t.Fatalf("%q ids = %+v", tc.raw, got)
		}
		if math.Abs(got.StartSec-tc.startSec) > 1e-9 || math.Abs(got.EndSec-tc.endSec) > 1e-9 {
			t.Fatalf("%q range = [%v, %v], want [%v, %v]", tc.raw, got.StartSec, got.EndSec, tc.startSec, tc.endSec)
		}
		if got.CanonicalURI() != tc.wantURI {
			t.Fatalf("%q CanonicalURI() = %q, want %q", tc.raw, got.CanonicalURI(), tc.wantURI)
		}
	}

	rejected := []string{
		"",
		"   ",
		"podcast:clip:",
		"podcast:clip:bad/id",
		"podcast:clip:bad..id",
		"podcast:clip:bad\nid",
		"podcast:clip:bad id",
		"obj:choir.podcast_clip:onlyone",
		"obj:choir.podcast_clip:owner:",
		"obj:choir.podcast_clip:owner:bad/id",
		// Bare episode/transcript handles must be refused (never unbounded transcripts).
		"podcast:ep:ep-1",
		"podcast:transcript:ep-1",
		"obj:choir.podcast_transcript:podcast:ep-1",
		// Bad ranges (<5s, >900s, reversed, negative, zero, NaN, Inf, malformed).
		"podcast:ep:ep-1#t=10000-14999",
		"podcast:ep:ep-1#t=0-900001",
		"podcast:ep:ep-1#t=40000-10000",
		"podcast:ep:ep-1#t=-1000-10000",
		"podcast:ep:ep-1#t=10000-10000",
		"podcast:ep:ep-1#t=abc-def",
		"podcast:ep:ep-1#t=10000",
		"podcast:transcript:ep-1@10-14.9",
		"podcast:transcript:ep-1@0-4.9996",
		"podcast:transcript:ep-1@0-900.1",
		"podcast:transcript:ep-1@0-900.0004",
		"podcast:transcript:ep-1@86390-86400.0001",
		"podcast:transcript:ep-1@50-10",
		"podcast:transcript:ep-1@-5-10",
		"podcast:transcript:ep-1@NaN-20",
		"podcast:transcript:ep-1@0-Inf",
		"podcast:transcript:ep-1@10-20/extra",
		"podcast:ep:ep-1#t=10000-40000?foo=bar",
		"podcast:ep:ep-1#t=86400000-86405000",
		"podcast:transcript:ep-1@90000-90010",
		"podcast:ep:ep-1#t=+0-10000",
		"podcast:transcript:ep-1@+0-10",
		"podcast:transcript:ep-1@0x0p0-0x1.4p2",
		"podcast:transcript:ep-1@1_0-2_0",
		" podcast:clip:clip-1",
		"podcast:clip:clip-1 ",
		"https://example.com/podcast:clip:clip-1",
		"/pub/texture/story",
	}
	for _, raw := range rejected {
		if got, ok := ParsePublishedPodcastRef(raw); ok {
			t.Fatalf("ParsePublishedPodcastRef(%q) accepted as %+v, want rejected", raw, got)
		}
	}
}

type fakePodcastCaptureSource struct {
	byKey map[string]Capture
}

func (f fakePodcastCaptureSource) CaptureBlocks(_ context.Context, _, handle string) (Capture, error) {
	if c, ok := f.byKey[handle]; ok {
		return c, nil
	}
	return Capture{}, ErrNotCaptured
}

func TestApplyPodcastCitationsAndCitedCaptureRefs(t *testing.T) {
	clipCanon := "obj:choir.podcast_clip:podcast:clip-abc"
	trCanon := "obj:choir.podcast_transcript:podcast:ep-123"
	spanURI := "podcast:ep:ep-123#t=10000-40000"
	resolver := fakePodcastCaptureSource{
		byKey: map[string]Capture{
			"podcast:clip:clip-abc": {
				Doc:                 clipCanon,
				Version:             "sha256:clipver",
				URL:                 "podcast:clip:clip-abc",
				Title:               "NPR News — Morning Brief",
				PodcastSourceKind:   "podcast_clip",
				PodcastClipID:       "clip-abc",
				PodcastEpisodeID:    "ep-123",
				PodcastShow:         "NPR News",
				PodcastEpisodeTitle: "Morning Brief",
				PodcastFeedURL:      "https://feeds.npr.org/500005/podcast.xml",
				PodcastAudioURL:     "https://audio.npr.org/ep-123.mp3",
				PodcastStartSec:     120.5,
				PodcastEndSec:       180.5,
				Blocks: []quotematch.Block{
					{ID: "clip:0", Kind: "podcast_clip", Text: "Harbor traffic reopened at dawn."},
				},
			},
			spanURI: {
				Doc:                 trCanon,
				Version:             "sha256:trver",
				URL:                 spanURI,
				Title:               "NPR News — Morning Brief",
				PodcastSourceKind:   "podcast_transcript",
				PodcastEpisodeID:    "ep-123",
				PodcastShow:         "NPR News",
				PodcastEpisodeTitle: "Morning Brief",
				PodcastFeedURL:      "https://feeds.npr.org/500005/podcast.xml",
				PodcastAudioURL:     "https://audio.npr.org/ep-123.mp3",
				PodcastStartSec:     10,
				PodcastEndSec:       40,
				Blocks: []quotematch.Block{
					{ID: "seg:3", Kind: "transcript_segment", Text: "Dockworkers cleared the east channel before sunrise."},
				},
			},
		},
	}

	res, err := Apply(context.Background(), Input{
		DocID:    "doc-pod-1",
		OwnerID:  "owner-1",
		Resolver: resolver,
		Script: "@all\n# Harbor reopening\n\n" +
			"The harbor reopened at dawn {{cite podcast:clip:clip-abc \"Harbor traffic reopened at dawn.\"}} " +
			"after crews cleared the east channel {{cite " + spanURI + " \"Dockworkers cleared the east channel before sunrise.\"}}.",
	})
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if len(res.Entities) != 2 {
		t.Fatalf("len(Entities) = %d, want 2: %+v", len(res.Entities), res.Entities)
	}
	if err := texturedoc.Validate(res.Doc, res.Entities); err != nil {
		t.Fatalf("texturedoc.Validate failed: %v", err)
	}

	var sawAudio, sawTranscript bool
	for _, e := range res.Entities {
		switch e.Target.Kind {
		case sourcecontract.SourceKindAudio:
			sawAudio = true
			if e.Target.ID != clipCanon || e.Evidence.OpenSurface != sourcecontract.OpenSurfaceAudio {
				t.Fatalf("audio entity mismatch: %+v", e)
			}
			if len(e.Selectors) != 1 || e.Selectors[0].Kind != sourcecontract.SelectorKindTimestampRange {
				t.Fatalf("audio selector mismatch: %+v", e.Selectors)
			}
		case sourcecontract.SourceKindTranscript:
			sawTranscript = true
			if e.Target.ID != trCanon || e.Target.URI != spanURI || e.Evidence.OpenSurface != sourcecontract.OpenSurfaceTranscript {
				t.Fatalf("transcript entity mismatch: %+v", e)
			}
			if len(e.Selectors) != 1 || e.Selectors[0].Kind != sourcecontract.SelectorKindTimestampRange {
				t.Fatalf("transcript selector mismatch: %+v", e.Selectors)
			}
		default:
			t.Fatalf("unexpected source target kind: %+v", e)
		}
	}
	if !sawAudio || !sawTranscript {
		t.Fatalf("sawAudio=%v sawTranscript=%v", sawAudio, sawTranscript)
	}

	// Verify pinned ref.Doc and cid in source_ref nodes.
	var sawClipCID, sawSegCID bool
	for _, node := range sourceRefs(res.Doc.Doc) {
		r, ok := RefOf(node)
		if !ok {
			t.Fatalf("source_ref missing Ref: %+v", node)
		}
		if r.Doc == clipCanon && r.CID == "clip:0" {
			sawClipCID = true
		}
		if r.Doc == trCanon && r.CID == "seg:3" {
			sawSegCID = true
		}
	}
	if !sawClipCID || !sawSegCID {
		t.Fatalf("pinned refs missing: sawClipCID=%v sawSegCID=%v", sawClipCID, sawSegCID)
	}

	// P7: CitedCaptureRefs returns distinct {Doc, URI} in first-citation order.
	bodyJSON, err := json.Marshal(res.Doc)
	if err != nil {
		t.Fatalf("marshal doc: %v", err)
	}
	entJSON, err := json.Marshal(res.Entities)
	if err != nil {
		t.Fatalf("marshal entities: %v", err)
	}
	rev := types.Revision{
		DocID:          "doc-pod-1",
		BodyDoc:        bodyJSON,
		SourceEntities: entJSON,
	}
	gotRefs, err := CitedCaptureRefs(rev)
	if err != nil {
		t.Fatalf("CitedCaptureRefs failed: %v", err)
	}
	if len(gotRefs) != 2 ||
		gotRefs[0].Doc != clipCanon || gotRefs[0].URI != "podcast:clip:clip-abc" ||
		gotRefs[1].Doc != trCanon || gotRefs[1].URI != spanURI {
		t.Fatalf("CitedCaptureRefs = %+v", gotRefs)
	}

	// P6: ErrNotCaptured for a podcast handle gives a corpus-native ReadCapture hint.
	_, missErr := Apply(context.Background(), Input{
		DocID:    "doc-pod-miss",
		OwnerID:  "owner-1",
		Resolver: resolver,
		Script:   "@all\n# Miss\n\nQuote {{cite podcast:clip:clip-missing \"hello\"}}.",
	})
	if missErr == nil || !strings.Contains(missErr.Error(), `choir.ReadCapture("podcast:clip:clip-missing", 0, 0)`) {
		t.Fatalf("missing podcast error = %v, want ReadCapture hint", missErr)
	}
}

func TestTwoPodcastSpansSameEpisodeAndTruncatedHint(t *testing.T) {
	trCanon := "obj:choir.podcast_transcript:cGxhdGZvcm0:epkey123"
	spanA := "podcast:ep:ep-123#t=10000-40000"
	spanB := "podcast:ep:ep-123#t=600000-640000"
	resolver := fakePodcastCaptureSource{
		byKey: map[string]Capture{
			spanA: {
				Doc: trCanon, Version: "sha256:trver", URL: spanA, Title: "NPR News — Morning Brief",
				PodcastSourceKind: "podcast_transcript", PodcastEpisodeID: "ep-123",
				PodcastStartSec: 10, PodcastEndSec: 40,
				Blocks: []quotematch.Block{{ID: "seg:1", Kind: "transcript_segment", Text: "First window quote from the morning brief."}},
			},
			spanB: {
				Doc: trCanon, Version: "sha256:trver", URL: spanB, Title: "NPR News — Morning Brief",
				PodcastSourceKind: "podcast_transcript", PodcastEpisodeID: "ep-123",
				PodcastStartSec: 600, PodcastEndSec: 640, Truncated: true,
				Blocks: []quotematch.Block{{ID: "seg:90", Kind: "transcript_segment", Text: "Second window quote ten minutes later."}},
			},
		},
	}

	// B1: distinct spans of the same episode get distinct SourceEntities, distinct ref.URI values,
	// and CitedCaptureRefs keeps both while CitedCaptures keeps 1 distinct Doc.
	res, err := Apply(context.Background(), Input{
		DocID: "doc-pod-two", OwnerID: "owner-1", Resolver: resolver,
		Script: "@all\n# Two spans\n\n" +
			"Early {{cite " + spanA + " \"First window quote from the morning brief.\"}} and " +
			"late {{cite " + spanB + " \"Second window quote ten minutes later.\"}}.",
	})
	if err != nil {
		t.Fatalf("Apply two spans: %v", err)
	}
	if len(res.Entities) != 2 {
		t.Fatalf("len(Entities) = %d, want 2: %+v", len(res.Entities), res.Entities)
	}
	if res.Entities[0].SourceEntityID == res.Entities[1].SourceEntityID {
		t.Fatalf("two spans collided on SourceEntityID %q", res.Entities[0].SourceEntityID)
	}
	if res.Entities[0].Target.URI == res.Entities[1].Target.URI {
		t.Fatalf("two spans collided on URI %q", res.Entities[0].Target.URI)
	}
	if err := texturedoc.Validate(res.Doc, res.Entities); err != nil {
		t.Fatalf("Validate two spans: %v", err)
	}
	gotURIs := map[string]string{}
	for _, n := range sourceRefs(res.Doc.Doc) {
		r, ok := RefOf(n)
		if !ok {
			t.Fatalf("missing Ref on %+v", n)
		}
		gotURIs[r.CID] = r.URI
	}
	if gotURIs["seg:1"] != spanA || gotURIs["seg:90"] != spanB {
		t.Fatalf("source_ref URIs = %+v, want seg:1->%s seg:90->%s", gotURIs, spanA, spanB)
	}
	bodyJSON, err := json.Marshal(res.Doc)
	if err != nil {
		t.Fatal(err)
	}
	entJSON, err := json.Marshal(res.Entities)
	if err != nil {
		t.Fatal(err)
	}
	rev := types.Revision{DocID: "doc-pod-two", BodyDoc: bodyJSON, SourceEntities: entJSON}
	refs, err := CitedCaptureRefs(rev)
	if err != nil {
		t.Fatalf("CitedCaptureRefs: %v", err)
	}
	if len(refs) != 2 || refs[0].URI != spanA || refs[1].URI != spanB {
		t.Fatalf("CitedCaptureRefs = %+v, want both spans", refs)
	}
	docs, err := CitedCaptures(rev)
	if err != nil {
		t.Fatalf("CitedCaptures: %v", err)
	}
	if len(docs) != 1 || docs[0] != trCanon {
		t.Fatalf("CitedCaptures = %+v, want 1 distinct Doc %q", docs, trCanon)
	}

	// B2: Source.Key prefers bounded span URL over unreadable transcript canonical ID.
	if got := (Source{CaptureID: trCanon, URL: spanA}).Key(); got != spanA {
		t.Fatalf("Source.Key() = %q, want %q", got, spanA)
	}
	if got := PodcastLookupKey(trCanon, spanB); got != spanB {
		t.Fatalf("PodcastLookupKey = %q, want %q", got, spanB)
	}

	// B3: missing quote on a truncated podcast span explains the 16,384-character cap.
	_, truncErr := Apply(context.Background(), Input{
		DocID: "doc-pod-trunc", OwnerID: "owner-1", Resolver: resolver,
		Script: "@all\n# Trunc\n\nLate {{cite " + spanB + " \"quote beyond cap\"}}.",
	})
	if truncErr == nil || !strings.Contains(truncErr.Error(), "16,384-character cap") {
		t.Fatalf("truncated quote error = %v, want 16,384-character cap hint", truncErr)
	}
}

func TestPodcastTranscriptSpanRenderedHandleReapplies(t *testing.T) {
	trCanon := "obj:choir.podcast_transcript:cGxhdGZvcm0:eproundtrip"
	spanURI := "podcast:ep:ep-roundtrip#t=10000-40000"
	resolver := fakePodcastCaptureSource{
		byKey: map[string]Capture{
			spanURI: {
				Doc: trCanon, Version: "sha256:trver", URL: spanURI, Title: "NPR News — Harbor Update",
				PodcastSourceKind: "podcast_transcript", PodcastEpisodeID: "ep-roundtrip",
				PodcastStartSec: 10, PodcastEndSec: 40,
				Blocks: []quotematch.Block{
					{ID: "seg:2", Kind: "transcript_segment", Text: "Crews cleared the south berth before sunrise."},
					{ID: "seg:3", Kind: "transcript_segment", Text: "Ferry traffic resumed on schedule at noon."},
				},
			},
		},
	}

	first, err := Apply(context.Background(), Input{
		DocID: "doc-pod-rt", OwnerID: "owner-1", Resolver: resolver,
		Script: "@all\n# Harbor\n\n" +
			"Crews worked early {{cite " + spanURI + " \"Crews cleared the south berth before sunrise.\"}}.",
	})
	if err != nil {
		t.Fatalf("first Apply failed: %v", err)
	}
	blocks := DocBlocks(first.Doc)
	if len(blocks) < 2 {
		t.Fatalf("expected at least 2 blocks, got %+v", blocks)
	}
	rendered := blocks[1].Text
	wantToken := `{{cite ` + spanURI + ` "Crews cleared the south berth before sunrise."}}`
	if !strings.Contains(rendered, wantToken) {
		t.Fatalf("rendered block = %q, want %q", rendered, wantToken)
	}
	if strings.Contains(rendered, "obj:choir.podcast_transcript:") {
		t.Fatalf("rendered block leaked unreadable canonical transcript ID: %q", rendered)
	}

	// Re-applying the exact rendered block unchanged reuses the citation cleanly.
	unchanged, err := Apply(context.Background(), Input{
		DocID: "doc-pod-rt", OwnerID: "owner-1", Base: first.Doc, Entities: first.Entities, Resolver: resolver,
		Script: "@all\n# Harbor\n\n" + rendered,
	})
	if err != nil {
		t.Fatalf("unchanged Apply with rendered handle failed: %v", err)
	}
	if len(unchanged.Dropped) != 0 {
		t.Fatalf("unchanged Apply dropped citations: %+v", unchanged.Dropped)
	}

	// Rewriting the quote under the rendered handle to another phrase in the same span succeeds.
	reworded := strings.Replace(rendered, "Crews cleared the south berth before sunrise.", "Ferry traffic resumed on schedule at noon.", 1)
	if reworded == rendered {
		t.Fatalf("failed to rewrite quote in %q", rendered)
	}
	second, err := Apply(context.Background(), Input{
		DocID: "doc-pod-rt", OwnerID: "owner-1", Base: first.Doc, Entities: first.Entities, Resolver: resolver,
		Script: "@all\n# Harbor\n\n" + reworded,
	})
	if err != nil {
		t.Fatalf("reworded Apply with rendered handle failed: %v", err)
	}
	refs := sourceRefs(second.Doc.Doc)
	if len(refs) != 1 {
		t.Fatalf("len(refs) = %d, want 1", len(refs))
	}
	gotRef, ok := RefOf(refs[0])
	if !ok || gotRef.Doc != trCanon || gotRef.URI != spanURI || gotRef.CID != "seg:3" {
		t.Fatalf("reworded ref = %+v, want doc=%s uri=%s cid=seg:3", gotRef, trCanon, spanURI)
	}
}

func TestPodcastTranscriptSpanFrameFailureShowsSpanURI(t *testing.T) {
	trCanon := "obj:choir.podcast_transcript:cGxhdGZvcm0:epfail"
	spanURI := "podcast:ep:ep-fail#t=10000-40000"
	refA := types.Ref{Doc: trCanon, URI: spanURI, CID: "seg:1", Quote: "First transcript excerpt."}
	refB := types.Ref{Doc: trCanon, URI: spanURI, CID: "seg:2", Quote: "Second transcript excerpt."}
	records := RecordsFrom([]RecordInput{
		{
			RecordID: "rec-support-1",
			Kind:     "report",
			From:     "support",
			Support: &types.CommitmentSupport{
				Failures: []types.SupportVerdict{
					{
						Why: "not supported by single quote",
						Pair: &types.CitationPair{
							BlockID: "p-1",
							Cited:   refA,
						},
					},
					{
						Why: "not supported by combined quotes",
						Pair: &types.CitationPair{
							BlockID: "p-2",
							Text:    "Combined claim sentence.",
							Cited:   refA,
							Group:   []types.Ref{refA, refB},
						},
					},
				},
			},
		},
	})
	frame := Frame{
		DocID: "doc-pod-fail",
		Blocks: []Block{
			{Alias: "b1", ID: "p-1", Kind: "paragraph", Text: "Single claim."},
			{Alias: "b2", ID: "p-2", Kind: "paragraph", Text: "Combined claim sentence."},
		},
		Records: records,
	}
	rendered := frame.Render()
	if strings.Contains(rendered, "obj:choir.podcast_transcript:") {
		t.Fatalf("Frame.Render leaked canonical transcript ID:\n%s", rendered)
	}
	wantSingle := "b1 cites " + spanURI + ` "First transcript excerpt."`
	if !strings.Contains(rendered, wantSingle) {
		t.Fatalf("Frame.Render missing single span URI %q:\n%s", wantSingle, rendered)
	}
	wantGroup := "cites together " + spanURI + ` "First transcript excerpt."; ` + spanURI + ` "Second transcript excerpt."`
	if !strings.Contains(rendered, wantGroup) {
		t.Fatalf("Frame.Render missing grouped span URIs %q:\n%s", wantGroup, rendered)
	}
}
