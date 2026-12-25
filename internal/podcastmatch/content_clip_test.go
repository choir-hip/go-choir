package podcastmatch

// Content-driven clip extraction (2026-12-17). Failure list, written first:
//   CD1. a sustained 90-150 s on-topic discussion (including natural pronoun
//        elaboration and a brief interviewer interjection) is chopped to ~30 s
//        by an aggressive weight trim instead of kept whole;
//   CD2. a genuine topic shift (pivot phrase, long section pause, or unrelated
//        next story) or a mid-episode sponsor/ad break is dragged into the clip
//        instead of cleanly stopping expansion;
//   CD3. a core that opens mid-pronoun / mid-thought drops its lead-in context
//        sentence, or ends mid-sentence before the speaker's conclusion;
//   CD4. a long content-driven clip (120-235 s) fails sentence/speaker boundary
//        invariants or podcastfp.Cut / ClipRecord.Validate;
//   CD5. an existing cramped held clip cannot be upgraded by a materially
//        longer content-driven clip from the same episode without exceeding
//        PerStory, or a clip that is not materially shorter is churned.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/podcastfp"
)

func buildTimedSegs(startSec, segDur, gap float64, lines []string) []Segment {
	segs := make([]Segment, 0, len(lines))
	t := startSec
	for _, l := range lines {
		segs = append(segs, Segment{Start: t, End: t + segDur, Text: l})
		t += segDur + gap
	}
	return segs
}

func TestCD1_SustainedOnTopicDiscussionIsKeptWholeNotChoppedTo30s(t *testing.T) {
	before := buildTimedSegs(0, 7.5, 0.5, []string{
		"Welcome back to the afternoon show, let us check the weather across the northern valley.",
		"Light showers will clear before dusk with mild winds from the coast.",
		"Meanwhile, local school boards are publishing their spring calendar updates today.",
	})
	// 15 segments * 8 s = 120 s sustained discussion on the Hargreaves semiconductor tariff ruling.
	discussion := buildTimedSegs(30, 7.5, 0.5, []string{
		"Turning now to the court ruling on the Hargreaves semiconductor tariff package.",
		"Federal judges in Wilmington struck down the emergency duty on imported wafers this morning.",
		"They ruled that the commerce office bypassed the statutory comment period required for industrial inputs.",
		"Wait, how quickly does that actually change prices for domestic assembly plants?",
		"It changes their invoice schedule almost immediately because customs brokers can pause the surcharge.",
		"Three midsize wafer suppliers in Wilmington told reporters their quarterly margins had dropped sharply under the duty.",
		"Because those suppliers ship directly to automotive assembly lines, the tariff rippled straight into vehicle costs.",
		"The commerce office argued that emergency authority was necessary to shield domestic foundry investment.",
		"Still, the judges wrote that statutory safeguards apply even when trade policy invokes supply chain resilience.",
		"Industry lawyers say an appeal to the circuit panel could take months to resolve.",
		"During that window, wafer importers expect refunds on duties already posted under bond.",
		"Assembly plants in Michigan and Ohio had delayed two expansion shifts waiting on the Wilmington decision.",
		"Those managers say the ruling gives them breathing room through the third quarter.",
		"Trade analysts note that Congress could still draft explicit tariff language if lawmakers want the duty restored.",
		"Until then, the Hargreaves semiconductor tariff remains suspended across every port of entry.",
	})
	// Next topic starts after a clear pivot and has zero topical overlap.
	after := buildTimedSegs(154, 7.5, 0.5, []string{
		"In other news, the botanical garden opened a new conservatory wing for desert orchids.",
		"Curators spent five years collecting rare cactus specimens from arid canyons.",
		"Tickets for weekend tours went on sale online this morning.",
	})

	segs := append(append(before, discussion...), after...)
	story := Story{
		ID:      "tariff-ruling",
		Title:   "Wilmington judges strike down Hargreaves semiconductor tariff on imported wafers",
		Dek:     "Federal court rules commerce office bypassed statutory comment period; domestic assembly plants pause surcharges.",
		Updated: fixNow,
	}
	// Include enough background episodes so corpus DF behaves realistically.
	_, baseEps, _ := fixture()
	eps := append(baseEps, Episode{
		Key:             "deep-dive-1",
		Published:       fixNow.Add(-2 * time.Hour),
		DurationSeconds: 200,
		Segs:            segs,
	})
	res, err := MatchSubjects(context.Background(), []Story{story}, map[string]bool{story.ID: true}, nil, eps, DefaultParams)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Accepted) != 1 {
		t.Fatalf("CD1: accepted %d clips (rejected %v), want 1", len(res.Accepted), res.Rejected)
	}
	got := res.Accepted[0]
	dur := got.End - got.Start
	if dur < 90.0 || dur > 140.0 {
		t.Fatalf("CD1: clip duration %.1f s ([%.1f, %.1f]), want sustained 90-140 s clip (not chopped to ~30 s and not padded into unrelated topics)", dur, got.Start, got.End)
	}
	if strings.Contains(got.Text, "desert orchids") || strings.Contains(got.Text, "weather across the northern valley") {
		t.Fatalf("CD1: clip leaked unrelated surrounding topics: %q", got.Text)
	}
	if !strings.Contains(got.Text, "Hargreaves semiconductor tariff") || !strings.Contains(got.Text, "suspended across every port") {
		t.Fatalf("CD1: clip missed the discussion arc: %q", got.Text)
	}
}

func TestCD2_TopicShiftPauseAndSponsorAdBreakCleanlyEndClip(t *testing.T) {
	story := "Wilmington judges strike down Hargreaves semiconductor tariff on imported wafers."

	// Case A: Mid-episode sponsor/ad break immediately follows a 56 s on-topic discussion.
	adLines := []string{
		"Federal judges in Wilmington struck down the Hargreaves semiconductor tariff on imported wafers.",
		"The panel ruled that the commerce office bypassed the required comment period for industrial wafers.",
		"Customs brokers immediately paused the emergency surcharge for domestic assembly plants.",
		"Suppliers in Wilmington said their margins had suffered sharply under the tariff.",
		"Lawyers expect the commerce office to file an appeal next month.",
		"Assembly plants welcomed the pause as a relief for third quarter budgets.",
		"Until the appeal is heard, imported wafers enter without the Hargreaves surcharge.",
		"This episode is brought to you by Meridian Cloud, the fastest way to monitor your fleet.",
		"Use code PODCAST for a free trial today, terms apply.",
		"Meridian Cloud helps teams ship faster with zero hassle.",
		"Visit our website to learn more at meridiancloud dot example.",
	}
	segsAd := buildTimedSegs(0, 7.5, 0.5, adLines)
	winAd := Windows("ad-ep", segsAd)[0]
	clipAd, ok := ChooseSentenceClip(segsAd, winAd, story)
	if !ok {
		t.Fatal("CD2-ad: no clip chosen")
	}
	if strings.Contains(strings.ToLower(clipAd.Text), "brought to you by") || strings.Contains(strings.ToLower(clipAd.Text), "meridian cloud") {
		t.Fatalf("CD2-ad: clip expanded into sponsor/ad break: %q", clipAd.Text)
	}
	if d := clipAd.End - clipAd.Start; d < 45.0 || d > 65.0 {
		t.Fatalf("CD2-ad: duration %.1f s, want ~55 s stopping right before sponsor break", d)
	}

	// Case B: Long section pause (3.5 s) + unrelated topic stops expansion cleanly.
	onTopic := buildTimedSegs(0, 7.5, 0.5, adLines[:7])
	nextTopic := buildTimedSegs(onTopic[len(onTopic)-1].End+3.5, 7.5, 0.5, []string{
		"Switching gears, championship rowing trials wrapped up on the river this afternoon.",
		"Three varsity crews posted record split times despite choppy water.",
		"Coaches will announce the final roster on Friday morning.",
	})
	segsPause := append(onTopic, nextTopic...)
	winPause := Windows("pause-ep", segsPause)[0]
	clipPause, ok := ChooseSentenceClip(segsPause, winPause, story)
	if !ok {
		t.Fatal("CD2-pause: no clip chosen")
	}
	if strings.Contains(clipPause.Text, "rowing") || strings.Contains(clipPause.Text, "varsity") {
		t.Fatalf("CD2-pause: clip crossed 3.5 s section pause / topic shift: %q", clipPause.Text)
	}
	if d := clipPause.End - clipPause.Start; d > 65.0 {
		t.Fatalf("CD2-pause: clip padded past natural ending (%.1f s)", d)
	}
}

func TestCD3_LeadInContextAndCleanBoundariesPreserved(t *testing.T) {
	// Core opens with pronoun "It caught..." referencing the preceding lead-in sentence.
	segs := []Segment{
		{Start: 0, End: 7, Text: "Unrelated weather forecast for the mountains."},
		{Start: 10.5, End: 18, Text: "The commerce office announced its emergency duty on imported wafers last autumn."}, // lead-in after 3.5s pause
		{Start: 18.4, End: 26, Text: "It caught Wilmington semiconductor buyers completely off guard when the Hargreaves tariff took effect."},
		{Start: 26.4, End: 34, Text: "This morning federal judges struck down the Hargreaves semiconductor tariff on imported wafers."},
		{Start: 34.4, End: 42, Text: "They ruled the agency skipped the statutory comment period for wafers,"}, // mid-sentence comma!
		{Start: 42.2, End: 50, Text: "and ordered customs brokers to halt collections immediately."},           // sentence conclusion
		{Start: 50.5, End: 58, Text: "That leaves assembly plants with clear pricing through the quarter."},    // conclusion carry-through
		{Start: 62.0, End: 70, Text: "Meanwhile, theater ticket sales rose across downtown venues."},
	}
	win := Windows("lead", segs)[0]
	story := "Wilmington judges strike down Hargreaves semiconductor tariff on imported wafers"
	clip, ok := ChooseSentenceClip(segs, win, story)
	if !ok {
		t.Fatal("CD3: no clip chosen")
	}
	if !startsClean(segs, clip.First) || !endsClean(segs, clip.Last) {
		t.Fatalf("CD3: boundaries not clean: first=%d last=%d", clip.First, clip.Last)
	}
	if clip.First > 1 {
		t.Fatalf("CD3: missed lead-in context sentence (first=%d, text=%q)", clip.First, clip.Text)
	}
	if clip.First == 0 {
		t.Fatalf("CD3: crossed 3.5 s pause into unrelated weather sentence")
	}
	if !strings.Contains(clip.Text, "halt collections immediately.") {
		t.Fatalf("CD3: cut mid-sentence before conclusion: %q", clip.Text)
	}
	if strings.Contains(clip.Text, "theater ticket") {
		t.Fatalf("CD3: leaked next topic after pause: %q", clip.Text)
	}
}

func TestCD4_LongContentDrivenClipFingerprintsCleanly(t *testing.T) {
	// 180 s clip (24 segments * 7.5 s) inside a 260 s track.
	track := make([]byte, 260*podcastfp.FPS*podcastfp.Bands)
	for i := range track {
		track[i] = byte((i*37 + 13) & 0xff)
	}
	file := podcastfp.FileInfo{
		Bytes: 4160000, Seconds: 260, FirstFrameOffset: 0, BitrateKbps: 128, SeekableByBitrate: true,
	}
	for _, tc := range []struct {
		name       string
		start, end float64
	}{
		{"120s", 20.0, 140.0},
		{"180s", 15.0, 195.0},
		{"235s", 10.0, 245.0},
	} {
		rec, err := podcastfp.Cut(track, 0, tc.start, tc.end, file)
		if err != nil {
			t.Fatalf("CD4 %s: Cut failed: %v", tc.name, err)
		}
		if err := rec.Validate(); err != nil {
			t.Fatalf("CD4 %s: Validate failed: %v", tc.name, err)
		}
		if rec.End-rec.Start != tc.end-tc.start {
			t.Fatalf("CD4 %s: length %.1f, want %.1f", tc.name, rec.End-rec.Start, tc.end-tc.start)
		}
	}
}

func TestCD5_ShortHeldClipUpgradesWithoutExceedingCap(t *testing.T) {
	// Episode has a 104 s sustained discussion; server currently holds a cramped 28.5 s clip
	// plus 5 other clips (total 6 == PerStory). Upgrading the cramped clip replaces it in place.
	discussion := buildTimedSegs(20, 7.5, 0.5, []string{
		"Federal judges in Wilmington struck down the Hargreaves semiconductor tariff on imported wafers.",
		"They ruled the commerce office bypassed the statutory comment period for industrial wafers.",
		"Customs brokers immediately paused the emergency surcharge across ports.",
		"Three wafer suppliers in Wilmington said margins dropped sharply under the tariff.",
		"Because those suppliers feed automotive assembly lines, costs hit domestic plants quickly.",
		"The commerce office argued emergency authority shielded foundry investment.",
		"Judges wrote statutory safeguards still govern trade policy decisions.",
		"Industry lawyers expect an appeal on the Wilmington wafer ruling next month.",
		"During that window wafer importers anticipate refunds on bonded duties.",
		"Assembly plants in Ohio delayed expansion shifts waiting on the Hargreaves tariff ruling.",
		"Managers said the court decision gives plants clear pricing through the quarter.",
		"Congress could still draft explicit tariff language if lawmakers choose.",
		"Until then the Hargreaves semiconductor tariff remains suspended.",
	})
	story := Story{
		ID:      "tariff-ruling",
		Title:   "Wilmington judges strike down Hargreaves semiconductor tariff on imported wafers",
		Dek:     "Federal court rules commerce office bypassed statutory comment period; assembly plants pause surcharges.",
		Updated: fixNow,
	}
	_, baseEps, _ := fixture()
	ep := Episode{
		Key: "ep-long", AudioKey: "https://cdn.example/long.mp3",
		Published: fixNow.Add(-2 * time.Hour), DurationSeconds: 180, Segs: discussion,
	}
	held := map[string][]Held{
		story.ID: {
			{AudioKey: "https://cdn.example/long.mp3", Text: "Federal judges in Wilmington struck down the Hargreaves tariff.", Duration: 28.5},
			{AudioKey: "https://cdn.example/other1.mp3", Text: "Other show one.", Duration: 95.0},
			{AudioKey: "https://cdn.example/other2.mp3", Text: "Other show two.", Duration: 110.0},
			{AudioKey: "https://cdn.example/other3.mp3", Text: "Other show three.", Duration: 95.0},
			{AudioKey: "https://cdn.example/other4.mp3", Text: "Other show four.", Duration: 100.0},
			{AudioKey: "https://cdn.example/other5.mp3", Text: "Other show five.", Duration: 105.0},
		},
	}
	res, err := MatchSubjects(context.Background(), []Story{story}, map[string]bool{story.ID: true}, held, append(baseEps, ep), DefaultParams)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Accepted) != 1 {
		t.Fatalf("CD5: accepted %d, want 1 upgrade of the cramped 28.5 s clip (rejected %v)", len(res.Accepted), res.Rejected)
	}
	if dur := res.Accepted[0].End - res.Accepted[0].Start; dur < 80.0 {
		t.Fatalf("CD5: upgraded clip duration %.1f s, want >= 80 s", dur)
	}

	// A held clip that is not materially shorter (95 s vs ~104 s) is NOT re-accepted.
	heldSubstantive := map[string][]Held{
		story.ID: {
			{AudioKey: "https://cdn.example/long.mp3", Text: "Federal judges in Wilmington struck down the Hargreaves tariff.", Duration: 95.0},
		},
	}
	res2, err := MatchSubjects(context.Background(), []Story{story}, map[string]bool{story.ID: true}, heldSubstantive, append(baseEps, ep), DefaultParams)
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Accepted) != 0 {
		t.Fatalf("CD5: substantive held clip was churned: %+v", res2.Accepted)
	}
}

// TestCD6_ShortTopicBeforeShiftOrPauseDoesNotCrossBoundary proves that a short
// (<24 s) on-topic mention bounded by a >=2.5 s pause on the left and an
// explicit topic shift on the right is NEVER padded across either boundary.
func TestCD6_ShortTopicBeforeShiftOrPauseDoesNotCrossBoundary(t *testing.T) {
	story := Story{
		ID:    "story/cd6",
		Title: "Aurelia Lunar Rover Loses Solar Array Contact",
		Dek:   "Mission controllers in Darmstadt confirmed the Aurelia rover stopped transmitting telemetry.",
	}
	segs := []Segment{
		{Start: 0, End: 10, Text: "First up, local transit unions ratified their contract overnight."},
		{Start: 10.5, End: 20, Text: "Commuter rail service returns to normal schedules tomorrow."},
		// 3.5 s pause before a short 16 s on-topic mention
		{Start: 23.5, End: 31.5, Text: "In space news, the Aurelia lunar rover lost solar array contact overnight."},
		{Start: 32.0, End: 39.5, Text: "Darmstadt mission controllers confirmed the Aurelia rover stopped transmitting telemetry."},
		// Explicit topic shift right after the 16 s mention
		{Start: 40.0, End: 50.0, Text: "In other news, European wheat harvests beat expectations this autumn."},
		{Start: 50.5, End: 60.5, Text: "Farmers across northern France credited mild September rain."},
	}
	query := story.Title + " " + story.Dek
	win := Window{First: 0, Last: len(segs) - 1, Start: 0, End: 60.5}
	if clip, ok := chooseClip(segs, win, query, true); ok {
		t.Fatalf("CD6 (edges): short 16s mention crossed pause/topic-shift boundary to produce clip [%.1f, %.1f]: %q",
			clip.Start, clip.End, clip.Quote)
	}
	if clip, ok := ChooseClip(segs, win, query); ok {
		t.Fatalf("CD6 (ChooseClip): short 16s mention crossed pause/topic-shift boundary to produce clip [%.1f, %.1f]: %q",
			clip.Start, clip.End, clip.Quote)
	}
}

// TestCD6b_BackwardExpansionNeverCrossesExplicitTopicShift proves that even when
// an immediately preceding segment shares query terms, ChooseClip never expands
// backward into or across an explicit topic-shift marker ("In other news, ...").
func TestCD6b_BackwardExpansionNeverCrossesExplicitTopicShift(t *testing.T) {
	query := "Hargreaves semiconductor tariff foundry pricing export rules"
	segs := []Segment{
		{Start: 0.0, End: 10.0, Text: "Earlier today municipal bond yields ticked slightly higher across Europe."},
		{Start: 10.5, End: 21.0, Text: "In other news, Hargreaves semiconductor tariff chatter rattled morning markets."},
		{Start: 21.5, End: 34.0, Text: "The Hargreaves semiconductor tariff proposal targets advanced foundry pricing directly."},
		{Start: 34.5, End: 47.0, Text: "Analysts expect foundry pricing and export rules to tighten before winter."},
		{Start: 47.5, End: 60.0, Text: "Suppliers under the Hargreaves export rules are already revising quarterly quotes."},
	}
	win := Window{First: 0, Last: len(segs) - 1, Start: 0, End: 60.0}
	for _, tc := range []struct {
		name  string
		edges bool
	}{{"edges=true", true}, {"ChooseClip", false}} {
		clip, ok := chooseClip(segs, win, query, tc.edges)
		if !ok {
			t.Fatalf("CD6b (%s): expected clip from seg[2..4]", tc.name)
		}
		if clip.First < 2 || clip.Start < 21.5 {
			t.Fatalf("CD6b (%s): backward expansion crossed explicit topic-shift segment seg[1]: got First=%d [%.1f, %.1f] %q",
				tc.name, clip.First, clip.Start, clip.End, clip.Quote)
		}
	}
}
