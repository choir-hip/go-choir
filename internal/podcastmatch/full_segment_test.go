package podcastmatch

// Full-segment podcast clip extraction (2026-12-18 owner report: "multiple
// podcast clips end before their segment ends... Full segments"). Failure list,
// written first:
//   FS1. a sustained 6-10 minute single-story segment is chopped at 240 s or
//        loses its middle elaboration/anecdote/bridge segments, and entityGate
//        rejects it because headline names appear mainly in the opening core;
//   FS2. a multi-story roundup is accepted once long clip expansion and the
//        long-clip focus check are relaxed;
//   FS3. long expansion crosses a sponsor/ad break, an explicit spoken topic
//        shift, or a >=2.5 s section pause;
//   FS4. legacy 45-60 s and 235-240 s capped held clips are never upgraded to
//        the full segment, or a near-identical held clip is churned;
//   FS5. topic-shift marker matching false-triggers on ordinary mid-story
//        discourse ("in a moment of...", "coming up with...").

import (
	"context"
	"strings"
	"testing"
	"time"
)

func longSegmentFixture() (Story, []Segment, string) {
	preamble := buildTimedSegs(0, 7.5, 0.5, []string{
		"Good morning and welcome to the programme.",
		"Weather across the valley stays mild with light wind through the evening.",
		"Sports roundup comes later in the hour.",
	})
	opening := []string{
		"The court ruling on the Hargreaves semiconductor tariff package landed this morning.",
		"Federal judges in Wilmington struck down the emergency duty on imported wafers.",
		"They ruled the commerce office bypassed the statutory comment period required for industrial inputs.",
		"Customs brokers immediately paused the surcharge on posted bonds for domestic suppliers.",
		"Three midsize wafer mills in Wilmington said quarterly margins had dropped under the duty.",
		"Those foundry managers expect refunds on invoices already cleared at the port of entry.",
		"Industry lawyers say an appeal to the circuit panel could take months to resolve.",
		"Assembly plants in Ohio delayed expansion shifts waiting on the court ruling.",
	}
	elabLines := []string{
		"The customs broker explained how each bond and refund entry moved through regional ports.",
		"Suppliers kept careful margin records while foundry invoices waited for an appeal panel.",
		"Every circuit lawyer reviewed the duty schedule with the customs broker before dawn.",
		"At the port entry desk a broker matched each bond against pending refund invoices.",
		"The foundry manager tracked supplier margin and duty payments on a paper ledger.",
		"A customs broker told the panel that bond refunds still moved through two regional ports.",
		"Supplier margin stayed thin while foundry invoices piled up beside the circuit lawyer.",
		"The appeal panel asked the customs broker for every bond entry from the port.",
		"Refund invoices for the duty reached the foundry supplier through a local broker.",
		"Circuit lawyers said the customs broker kept each margin review on the bond desk.",
		"At the port a foundry supplier filed an appeal panel brief with the customs broker.",
		"Quarterly invoices from the circuit panel showed refund checks outpacing duty margin.",
		"The broker expected bond refunds to reach the port entry desk before noon.",
		"Foundry supplier margins improved once duty refunds cleared the customs desk.",
		"An appeal panel lawyer questioned the customs broker about invoices and bond entries.",
		"Regional ports kept every broker entry and supplier refund in the duty ledger.",
	}
	anecdote := []string{
		"Snow drifted across the ridge highway for several hours.",
		"Drivers waited beside a stalled truck with thermos flasks.",
		"Cold coffee sat on the dashboard while a local station played old ballads.",
		"By midnight the ploughs opened the outer lanes.",
	}
	closingElab := []string{
		"Suppliers near the port said refund invoices and broker bonds changed weekly.",
		"The customs desk reviewed every entry while foundry duty margin stayed steady.",
		"A circuit lawyer said the appeal panel could weigh supplier invoices soon.",
		"Bond refunds brought relief to customs brokers across three regional ports.",
		"Foundry managers kept duty records beside the supplier margin ledger.",
		"Port entry clerks processed each broker bond and pending refund invoice.",
		"Appeal panel arguments focused on customs brokers and supplier refund claims.",
		"Quarterly duty margin reports went from the foundry to every circuit lawyer.",
		"Customs brokers near the port expected bond refunds for each entry.",
		"Supplier invoices showed the foundry duty and margin lines separately.",
		"The circuit lawyer shared appeal panel notes with the customs broker.",
		"At the port, broker bonds and refund invoices filled the entry file.",
		"Foundry suppliers tracked duty margin while awaiting the appeal panel.",
		"Customs desk clerks flagged every bond that delayed a refund invoice.",
		"Regional ports saw broker entries rise as supplier invoices cleared.",
		"A duty refund reached the foundry after the circuit lawyer filed.",
		"Supplier margin data helped the appeal panel question the broker.",
		"Bond entries at the port kept each customs broker and foundry busy.",
		"The refund invoice the customs broker filed crossed the circuit panel.",
		"Duty margin improved for every supplier once broker bonds cleared.",
		"Foundry invoices and customs records supported the appeal panel brief.",
		"Port entry logs helped the broker trace each supplier refund.",
		"Circuit lawyers expected the appeal panel to review duty margin soon.",
		"Customs brokers kept bond receipts for every port entry invoice.",
		"A supplier near the foundry said duty refunds still lagged invoices.",
		"The appeal panel asked about broker bonds at each regional port.",
		"Foundry margin and customs duty figures filled the circuit lawyer notebook.",
		"Refund invoices cleared the port entry desk before the broker left.",
		"Supplier groups said bond refunds and duty margin remained uncertain.",
		"Customs records showed the broker and foundry invoices aligned.",
	}
	closing := []string{
		"The Hargreaves semiconductor tariff remains suspended while the Wilmington appeal panel reviews the record.",
		"Federal court watchers expect the tariff ruling to shape wafer imports through next spring.",
	}
	lines := append([]string{}, opening...)
	lines = append(lines, elabLines...)
	lines = append(lines, anecdote...)
	lines = append(lines, closingElab...)
	lines = append(lines, closing...)
	start := preamble[len(preamble)-1].End + 0.5
	disc := buildTimedSegs(start, 7.5, 0.5, lines)
	afterStart := disc[len(disc)-1].End + 0.5
	after := buildTimedSegs(afterStart, 7.5, 0.5, []string{
		"In other news, the botanical garden opened a new conservatory wing for desert orchids.",
		"Curators spent five years collecting rare cactus specimens from arid canyons.",
		"Tickets for weekend tours went on sale online this morning.",
	})
	segs := append(append(preamble, disc...), after...)
	story := Story{
		ID:      "tariff-ruling",
		Title:   "Wilmington judges strike down Hargreaves semiconductor tariff on imported wafers",
		Dek:     "Federal court rules commerce office bypassed statutory comment period; domestic assembly plants pause surcharges.",
		Updated: fixNow,
	}
	return story, segs, "In other news"
}

func TestFS1_LongSingleStorySegmentIsKeptWholeAndAccepted(t *testing.T) {
	story, segs, _ := longSegmentFixture()
	_, baseEps, _ := fixture()
	ep := Episode{
		Key:             "deep-dive-full",
		AudioKey:        "https://cdn.example.test/full-segment.mp3",
		Published:       fixNow.Add(-2 * time.Hour),
		DurationSeconds: 620,
		Segs:            segs,
	}
	res, err := MatchSubjects(context.Background(), []Story{story}, map[string]bool{story.ID: true}, nil, append(baseEps, ep), DefaultParams)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Accepted) != 1 {
		t.Fatalf("FS1: accepted %d clips (rejected %v), want 1 full 6-10 minute segment", len(res.Accepted), res.Rejected)
	}
	got := res.Accepted[0]
	dur := got.End - got.Start
	if dur < 360.0 || dur > ClipMaxSeconds {
		t.Fatalf("FS1: clip duration %.1f s ([%.1f, %.1f]), want the full >360 s segment within %0.f s", dur, got.Start, got.End, ClipMaxSeconds)
	}
	if !strings.Contains(got.Text, "court ruling on the Hargreaves") || !strings.Contains(got.Text, "through next spring") {
		t.Fatalf("FS1: clip missed the opening or closing of the segment: %q", got.Text)
	}
	if !strings.Contains(got.Text, "Snow drifted across the ridge highway") || !strings.Contains(got.Text, "ploughs opened the outer lanes") {
		t.Fatalf("FS1: clip dropped the in-segment anecdote bridge: %q", got.Text)
	}
	if strings.Contains(got.Text, "Good morning and welcome") {
		t.Fatalf("FS1: clip leaked the preamble: %q", got.Text)
	}
	if strings.Contains(got.Text, "desert orchids") {
		t.Fatalf("FS1: clip crossed the explicit topic shift into the next story: %q", got.Text)
	}
	// Quote and text are on clean sentence/turn edges.
	first, last := -1, -1
	for i, sg := range segs {
		if sg.Start == got.Start {
			first = i
		}
		if sg.End == got.End {
			last = i
		}
	}
	if first < 0 || last < 0 || !startsClean(segs, first) || !endsClean(segs, last) {
		t.Fatalf("FS1: clip [%d,%d] is not on clean sentence bounds", first, last)
	}
}

func TestFS2_MultiStoryRoundupStillRefused(t *testing.T) {
	stories, eps, _ := fixture()
	for _, tc := range []struct {
		name string
		p    Params
	}{{"default", DefaultParams}, {"loose", LooseParams}} {
		res, err := Match(context.Background(), stories, eps, tc.p)
		if err != nil {
			t.Fatal(err)
		}
		marginReject := res.Rejected[RuleMargin]
		for _, a := range res.Accepted {
			if strings.HasPrefix(a.EpisodeKey, "roundup") {
				t.Fatalf("FS2 (%s): roundup %s accepted for %s [%.1f, %.1f]", tc.name, a.EpisodeKey, a.StoryID, a.Start, a.End)
			}
		}
		if tc.name == "loose" && marginReject == 0 {
			t.Fatalf("FS2: loose gate had no RuleMargin rejections; roundup guard may have weakened: %v", res.Rejected)
		}
	}
}

func TestFS3_LongExpansionStopsAtGenuineSegmentBoundaries(t *testing.T) {
	query := "Wilmington judges strike down Hargreaves semiconductor tariff on imported wafers"
	discussionLines := []string{
		"Federal judges in Wilmington considered the Hargreaves semiconductor tariff on imported wafers.",
		"The court ruling on the Hargreaves semiconductor tariff reached Wilmington this morning.",
		"Commerce office lawyers debated the Hargreaves semiconductor tariff and imported wafers.",
		"Federal judges in Wilmington questioned how the tariff affected imported wafers.",
	}
	lines := make([]string, 40)
	for i := range lines {
		lines[i] = discussionLines[i%len(discussionLines)]
	}
	disc := buildTimedSegs(0, 7.5, 0.5, lines)

	boundaries := []string{
		"Coming up next, the governor's budget address.",
		"When we come back, we turn to the harbour strike.",
		"We'll be right back with more on the coast guard report.",
		"We will be right back after this.",
		"After a quick break, we examine the housing market.",
		"Stick around for our interview with the port director.",
		"Up next, a conversation about school funding.",
		"For our next story, the mayor's office released a statement.",
		"In a moment, we will hear from the union leader.",
		"That's our first story for this hour.",
		"That wraps up the council meeting coverage.",
		"That's all for today's programme.",
		"After the break, we return to the storm damage.",
	}
	for _, marker := range boundaries {
		if !isTopicShift(marker) {
			t.Errorf("FS3: boundary marker %q not recognised as a topic shift", marker)
		}
		next := buildTimedSegs(disc[len(disc)-1].End+0.5, 7.5, 0.5, []string{
			marker,
			"Auditors reviewed the municipal parking budget line by line.",
			"Council members asked for a revised estimate next month.",
		})
		segs := append(append([]Segment{}, disc...), next...)
		win := Windows("boundary", segs)[0]
		clip, ok := ChooseSentenceClip(segs, win, query)
		if !ok {
			t.Fatalf("FS3 %q: no clip chosen", marker)
		}
		if clip.End > next[0].Start+0.01 || strings.Contains(clip.Text, marker) {
			t.Fatalf("FS3 %q: clip crossed explicit topic shift at %.1f s: [%.1f, %.1f] %q", marker, next[0].Start, clip.Start, clip.End, clip.Text)
		}
		if dur := clip.End - clip.Start; dur < 200.0 {
			t.Fatalf("FS3 %q: long discussion chopped to %.1f s", marker, dur)
		}
	}

	// Sponsor/ad break after a full segment is never crossed.
	ad := buildTimedSegs(disc[len(disc)-1].End+0.5, 7.5, 0.5, []string{
		"This episode is brought to you by Meridian Cloud, the fastest way to monitor your fleet.",
		"Use code PODCAST for a free trial today, terms apply.",
	})
	segsAd := append(append([]Segment{}, disc...), ad...)
	clipAd, ok := ChooseSentenceClip(segsAd, Windows("ad", segsAd)[0], query)
	if !ok {
		t.Fatal("FS3 ad: no clip chosen")
	}
	if clipAd.End > ad[0].Start+0.01 || strings.Contains(strings.ToLower(clipAd.Text), "meridian cloud") {
		t.Fatalf("FS3 ad: clip crossed sponsor break: [%.1f, %.1f] %q", clipAd.Start, clipAd.End, clipAd.Text)
	}

	// >=2.5 s section pause before another topical story is never crossed.
	paused := buildTimedSegs(disc[len(disc)-1].End+3.0, 7.5, 0.5, []string{
		"Switching gears, the wilmington judges hosted a rowing regatta on the river.",
		"Three varsity crews posted record split times despite choppy water.",
	})
	segsPause := append(append([]Segment{}, disc...), paused...)
	clipPause, ok := ChooseSentenceClip(segsPause, Windows("pause", segsPause)[0], query)
	if !ok {
		t.Fatal("FS3 pause: no clip chosen")
	}
	if clipPause.End > paused[0].Start+0.01 || strings.Contains(clipPause.Text, "regatta") {
		t.Fatalf("FS3 pause: clip crossed >=2.5 s pause: [%.1f, %.1f] %q", clipPause.Start, clipPause.End, clipPause.Text)
	}
}

func TestFS6_SustainedOffTopicDriftStopsAfterLastOnTopicSentence(t *testing.T) {
	query := "Wilmington judges strike down Hargreaves semiconductor tariff on imported wafers"
	topical := make([]string, 20)
	for i := range topical {
		topical[i] = "Federal judges in Wilmington weighed the Hargreaves semiconductor tariff on imported wafers today."
	}
	topical = append(topical, "It keeps the customs desk reviewing each bond today.")
	disc := buildTimedSegs(0, 7.5, 0.5, topical)
	// Ten unrelated segments with no boundary phrase, no >=2.5 s pause, and no
	// topical vocabulary: the 6-segment lookahead must stop cleanly at the last
	// on-topic / conclusion-carry-through sentence instead of drifting on.
	drift := buildTimedSegs(disc[len(disc)-1].End+0.5, 7.5, 0.5, []string{
		"Orchestras tuned cellos and violins behind a heavy velvet curtain.",
		"Painters mixed ochre pigment and linseed oil on wooden palettes.",
		"Gardeners pruned lavender hedges beside a weathered stone wall.",
		"Sailors folded canvas sails after a long regatta in calm water.",
		"Bakers scored sourdough loaves before sliding trays into the oven.",
		"Cyclists oiled chains and adjusted brakes beneath a rush of rain.",
		"Potters shaped clay bowls on a wheel beside the kiln door.",
		"Choir singers rehearsed a winter hymn in the old chapel.",
		"Photographers packed tripods and lens cloths after the sunset.",
		"Carpenters sanded oak boards beside a bench of hand planes.",
	})
	segs := append(append([]Segment{}, disc...), drift...)
	win := Windows("drift", segs)[0]
	clip, ok := ChooseSentenceClip(segs, win, query)
	if !ok {
		t.Fatal("FS6: no clip chosen")
	}
	if clip.Last != len(disc)-1 {
		t.Fatalf("FS6: clip Last=%d, want last on-topic conclusion %d (clip [%.1f,%.1f])", clip.Last, len(disc)-1, clip.Start, clip.End)
	}
	for _, word := range []string{"Orchestras", "sourdough", "kiln"} {
		if strings.Contains(clip.Text, word) {
			t.Fatalf("FS6: clip drifted into off-topic content (%s): %q", word, clip.Text)
		}
	}
}

func TestFS7_ChainedUnmarkedSecondStoryNotSwallowed(t *testing.T) {
	query := "Wilmington judges strike down Hargreaves semiconductor tariff on imported wafers"
	storyA := buildTimedSegs(0, 7.5, 0.5, []string{
		"Federal judges in Wilmington struck down the Hargreaves semiconductor tariff on imported wafers today.",
		"The panel ruled the Hargreaves tariff exceeded statutory trade authority.",
		"Silicon wafer importers welcomed the Wilmington ruling before customs deadlines.",
		"Semiconductor buyers had posted millions in Hargreaves tariff bonds since spring.",
		"Trade counsel argued the tariff disrupted domestic wafer supply chains.",
		"The judges ordered customs officials to stop collecting the Hargreaves wafer duty.",
	})
	// Unmarked, mutually coherent second story with heavy sentence-to-sentence
	// stem overlap and zero topic-shift marker or >=2.5 s pause.
	storyB := buildTimedSegs(storyA[len(storyA)-1].End+0.5, 7.5, 0.5, []string{
		"Botanists in Brazil catalogued forty rare orchids inside a cloud forest reserve.",
		"Those Brazil orchids thrive on mossy cedar branches inside the humid cloud forest.",
		"Cloud forest conservationists mapped the rare orchids across remote Brazil valleys.",
		"Botanists collected orchid pollen samples throughout the misty forest reserve.",
		"So the Brazil botanical conservatory built climate greenhouses for the rare orchids.",
		"And conservatory botanists monitored humidity levels for those Brazil cloud orchids.",
		"Orchid researchers published field guides documenting the forest conservatory collection.",
		"Visitors to the Brazil conservatory can view the cloud forest orchids this summer.",
	})
	segs := append(append([]Segment{}, storyA...), storyB...)
	clip, ok := ChooseSentenceClip(segs, Windows("chained", segs)[0], query)
	if !ok {
		t.Fatal("FS7 ChooseSentenceClip: no clip chosen")
	}
	if clip.Last >= len(storyA) {
		t.Fatalf("FS7 ChooseSentenceClip: swallowed unmarked chained story B (Last=%d, want <%d; [%.1f,%.1f])", clip.Last, len(storyA), clip.Start, clip.End)
	}
	for _, word := range []string{"Botanists", "orchids", "Brazil", "conservatory"} {
		if strings.Contains(clip.Text, word) {
			t.Fatalf("FS7 ChooseSentenceClip: clip contains story B word %q: %q", word, clip.Text)
		}
	}

	// Probe 1 (Seat 2 rev2): a single sentence deep in story B shares two
	// one-off/generic stems ("collect" + "today") from story A's core. It must
	// NOT bridge the gap and swallow B0..B3.
	storyBIncidental := buildTimedSegs(storyA[len(storyA)-1].End+0.5, 7.5, 0.5, []string{
		"Botanists in Brazil catalogued forty rare orchids inside a cloud forest reserve.",
		"Those Brazil orchids thrive on mossy cedar branches inside the humid cloud forest.",
		"Cloud forest conservationists mapped the rare orchids across remote Brazil valleys.",
		"Botanists collected orchid pollen samples throughout the misty forest reserve today.",
		"Orchid researchers published field guides documenting the forest conservatory collection.",
		"Visitors to the Brazil conservatory can view the cloud forest orchids this summer.",
		"Conservatory directors credited Brazil botanists for preserving the cloud forest orchids.",
	})
	segsInc := append(append([]Segment{}, storyA...), storyBIncidental...)
	clipInc, ok := ChooseSentenceClip(segsInc, Windows("incidental", segsInc)[0], query)
	if !ok {
		t.Fatal("FS7 incidental-bridge: no clip chosen")
	}
	if clipInc.Last >= len(storyA) {
		t.Fatalf("FS7 incidental-bridge: swallowed story B via incidental stems (Last=%d, want <%d)", clipInc.Last, len(storyA))
	}

	// Probe 2 (Seat 2 rev2): every sentence in unrelated story B shares generic
	// stems ("today", "since spring", "for millions") plus continuation openers
	// ("So...", "And..."). It must still stop strictly at story A.
	storyBGenericChain := buildTimedSegs(storyA[len(storyA)-1].End+0.5, 7.5, 0.5, []string{
		"Botanists in Brazil catalogued forty rare orchids inside a cloud forest reserve today.",
		"So those Brazil orchids have thrived on mossy cedar branches since spring today.",
		"And cloud forest conservationists mapped rare orchids for millions of visitors today.",
		"Botanists photographed orchid blooms across remote Brazil valleys since spring today.",
		"So the Brazil botanical conservatory built climate greenhouses for millions today.",
		"And conservatory botanists monitored humidity levels for those orchids today.",
	})
	segsGen := append(append([]Segment{}, storyA...), storyBGenericChain...)
	clipGen, ok := ChooseSentenceClip(segsGen, Windows("generic-chain", segsGen)[0], query)
	if !ok {
		t.Fatal("FS7 generic-chain: no clip chosen")
	}
	if clipGen.Last >= len(storyA) {
		t.Fatalf("FS7 generic-chain: swallowed story B via generic stem chain (Last=%d, want <%d)", clipGen.Last, len(storyA))
	}

	// End-to-end MatchSubjects: replace the explicit boundary in longSegmentFixture
	// with the unmarked chained botanical-garden story and confirm the accepted
	// full-segment clip still stops before story B.
	story, longSegs, _ := longSegmentFixture()
	// Strip the explicit marker tail (last 4 segments) and append unmarked chained story B.
	baseLen := len(longSegs) - 4
	baseSegs := append([]Segment{}, longSegs[:baseLen]...)
	chainedTail := buildTimedSegs(baseSegs[len(baseSegs)-1].End+0.5, 7.5, 0.5, []string{
		"Botanists in Brazil catalogued forty rare orchids inside a cloud forest reserve.",
		"Those Brazil orchids thrive on mossy cedar branches inside the humid cloud forest.",
		"Cloud forest conservationists mapped the rare orchids across remote Brazil valleys.",
		"Botanists collected orchid pollen samples throughout the misty forest reserve.",
		"So the Brazil botanical conservatory built climate greenhouses for the rare orchids.",
		"And conservatory botanists monitored humidity levels for those Brazil cloud orchids.",
		"Orchid researchers published field guides documenting the forest conservatory collection.",
		"Visitors to the Brazil conservatory can view the cloud forest orchids this summer.",
		"Conservatory directors credited Brazil botanists for preserving the cloud forest orchids.",
	})
	combined := append(baseSegs, chainedTail...)
	_, baseEps, _ := fixture()
	ep := Episode{
		Key:             "deep-dive-unmarked-b",
		AudioKey:        "https://cdn.example.test/unmarked-b.mp3",
		Published:       fixNow.Add(-2 * time.Hour),
		DurationSeconds: combined[len(combined)-1].End + 10,
		Segs:            combined,
	}
	res, err := MatchSubjects(context.Background(), []Story{story}, map[string]bool{story.ID: true}, nil, append(baseEps, ep), DefaultParams)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Accepted) != 1 {
		t.Fatalf("FS7 MatchSubjects: accepted %d (rejected %v), want 1", len(res.Accepted), res.Rejected)
	}
	got := res.Accepted[0]
	if got.End > chainedTail[0].Start+0.01 {
		t.Fatalf("FS7 MatchSubjects: accepted clip [%.1f,%.1f] swallowed unmarked story B starting at %.1f", got.Start, got.End, chainedTail[0].Start)
	}
	for _, word := range []string{"Botanists", "orchids", "Brazil", "conservatory"} {
		if strings.Contains(got.Text, word) {
			t.Fatalf("FS7 MatchSubjects: accepted clip contains story B word %q", word)
		}
	}
}

func TestFS5_TopicShiftPrefixesDoNotFalseTriggerMidStory(t *testing.T) {
	for _, text := range []string{
		"In a moment of panic, workers evacuated the foundry.",
		"Coming up with a better design took several weeks.",
	} {
		if isTopicShift(text) {
			t.Errorf("FS5: mid-story sentence %q misread as a topic shift", text)
		}
	}
}

func TestFS4_CappedAndLegacyHeldClipsUpgradeOnlyWhenMateriallyLonger(t *testing.T) {
	story, segs, _ := longSegmentFixture()
	_, baseEps, _ := fixture()
	audio := "https://cdn.example.test/full-segment.mp3"
	ep := Episode{
		Key:             "deep-dive-full",
		AudioKey:        audio,
		Published:       fixNow.Add(-2 * time.Hour),
		DurationSeconds: 620,
		Segs:            segs,
	}
	eps := append(baseEps, ep)
	for _, tc := range []struct {
		name      string
		heldDur   float64
		wantFound bool
	}{
		{"legacy 60 s clip", 60.0, true},
		{"capped 235 s clip", 235.0, true},
		{"already full-length 460 s clip", 460.0, false},
	} {
		held := map[string][]Held{
			story.ID: {
				{AudioKey: audio, Text: "The court ruling on the Hargreaves semiconductor tariff package landed this morning.", Duration: tc.heldDur},
				{AudioKey: "https://cdn.example.test/other1.mp3", Text: "Other show one.", Duration: 95.0},
				{AudioKey: "https://cdn.example.test/other2.mp3", Text: "Other show two.", Duration: 110.0},
			},
		}
		res, err := MatchSubjects(context.Background(), []Story{story}, map[string]bool{story.ID: true}, held, eps, DefaultParams)
		if err != nil {
			t.Fatal(err)
		}
		if tc.wantFound {
			if len(res.Accepted) != 1 {
				t.Fatalf("FS4 %s: accepted %d (rejected %v), want in-place upgrade", tc.name, len(res.Accepted), res.Rejected)
			}
			if dur := res.Accepted[0].End - res.Accepted[0].Start; dur < 360.0 {
				t.Fatalf("FS4 %s: upgraded duration %.1f s, want full segment", tc.name, dur)
			}
		} else if len(res.Accepted) != 0 {
			t.Fatalf("FS4 %s: near-identical held clip was churned: %+v", tc.name, res.Accepted)
		}
	}
}
