package podcastmatch

// Slice 2a failure list, written before the code:
//
//  1. DefaultParams caps stories at PerStory=3 instead of 6, refusing a valid
//     4th-6th clip from distinct episodes with RuleCap (or accepting a 7th).
//  2. DefaultParams sets After below 168h, rejecting deep-analysis
//     episodes published 24h-167h after a story update with RuleTime (or
//     accepting an episode 169h after update).
//  3. DefaultParams sets TopK=12 instead of 24.
//  4. MatchSubjectsWithHints does not admit a valid hinted passage missed by
//     BM25 TopK, duplicates an already-ranked BM25 window, or bypasses time,
//     ad, entity, margin, or cap gates for hinted passages.
//  5. Out-of-bounds or zero-range PassageHint entries crash or emit invalid
//     clips, and StartSec/EndSec hints without segment indices fail to resolve.

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func distinctFerryEpisode(key, audio string, offset time.Duration, angle string) Episode {
	segs := []Segment{
		{Start: 0, End: 6.5, Text: "Good morning and welcome to the programme."},
		{Start: 7, End: 13.5, Text: fmt.Sprintf("A passenger ferry called the Marlin hit a pier in Tessaly Bay, %s.", angle)},
		{Start: 14, End: 20.5, Text: "Forty people were hurt and Harborview said the vessel lost steering."},
		{Start: 21, End: 27.5, Text: "The coast guard inspected the damaged pier in Tessaly Bay after the Marlin crash."},
		{Start: 28, End: 34.5, Text: "Rescue boats stayed at the pier while Harborview checked the ferry steering gear."},
		{Start: 35, End: 41.5, Text: "More on the weather later this evening."},
	}
	return Episode{Key: key, AudioKey: audio, Published: fixNow.Add(offset), Segs: segs}
}

func distinctFerryEpisodeWords(key, audio string, offset time.Duration, lead, body1, body2, tail string) Episode {
	segs := []Segment{
		{Start: 0, End: 6.5, Text: "Good morning and welcome to the programme."},
		{Start: 7, End: 13.5, Text: lead},
		{Start: 14, End: 20.5, Text: body1},
		{Start: 21, End: 27.5, Text: body2},
		{Start: 28, End: 34.5, Text: tail},
		{Start: 35, End: 41.5, Text: "More on the weather later this evening."},
	}
	return Episode{Key: key, AudioKey: audio, Published: fixNow.Add(offset), Segs: segs}
}

func TestDefaultParamsDensityValues(t *testing.T) {
	if DefaultParams.PerStory != 6 {
		t.Fatalf("DefaultParams.PerStory = %d, want 6", DefaultParams.PerStory)
	}
	if DefaultParams.Before != 48*time.Hour || DefaultParams.After != 168*time.Hour {
		t.Fatalf("DefaultParams.After = %v, want 168h", DefaultParams.After)
	}
	if DefaultParams.TopK != 24 {
		t.Fatalf("DefaultParams.TopK = %d, want 24", DefaultParams.TopK)
	}
}

func TestDensityCapAcceptsSixRefusesSeventh(t *testing.T) {
	stories, eps, _ := fixture()
	var keep []Episode
	for _, e := range eps {
		if !strings.HasPrefix(e.Key, "ferry+") && !strings.HasPrefix(e.Key, "roundup") && !strings.HasSuffix(e.Key, "-old") {
			keep = append(keep, e)
		}
	}
	angles := []string{
		"alpha maritime bulletin focusing on radar logs",
		"beta harbour authority briefing on hull rivets",
		"gamma commuter union interview about dock schedules",
		"delta insurance underwriter review of berth repairs",
		"epsilon towboat captain account of tidal currents",
		"zeta municipal engineering memo on concrete pilings",
		"eta port logistics summary of cargo detours",
	}
	for i, angle := range angles {
		keep = append(keep, distinctFerryEpisode(fmt.Sprintf("ferry-d-%d", i), fmt.Sprintf("audio-d-%d", i), -time.Duration(i+1)*time.Hour, angle))
	}
	res, err := MatchSubjects(context.Background(), stories, map[string]bool{"ferry": true}, nil, keep, DefaultParams)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Accepted) != 6 {
		t.Fatalf("accepted %d clips, want 6 (rejected=%v)", len(res.Accepted), res.Rejected)
	}
	if res.Rejected[RuleCap] != 1 {
		t.Fatalf("RuleCap rejections = %d, want 1 (all=%v)", res.Rejected[RuleCap], res.Rejected)
	}
}

func TestDensityAfterWindowAccepts167hRefuses169h(t *testing.T) {
	stories, eps, _ := fixture()
	var keep []Episode
	for _, e := range eps {
		if !strings.HasPrefix(e.Key, "ferry+") && !strings.HasPrefix(e.Key, "roundup") && !strings.HasSuffix(e.Key, "-old") {
			keep = append(keep, e)
		}
	}
	keep = append(keep,
		distinctFerryEpisodeWords("ferry-24h", "audio-24h", 24*time.Hour,
			"Naval engineers reviewing the Marlin ferry collision in Tessaly Bay say steering valves jammed.",
			"Harborview operators told investigators forty passengers sustained injuries near the damaged pier.",
			"Coast guard inspectors documented hydraulic leaks across the vessel rudder assembly.",
			"Commuter boats redirected around Tessaly Bay while divers filmed underwater fractures."),
		distinctFerryEpisodeWords("ferry-167h", "audio-167h", 167*time.Hour,
			"Two days after the Marlin struck the pier in Tessaly Bay, unions demanded new checks.",
			"Forty injured travellers were released from clinics while Harborview suspended evening routes.",
			"Dockside mechanics examined steering cables aboard the vessel under coast guard oversight.",
			"Local mayors urged federal regulators to overhaul harbor safety inspections nationwide."),
		distinctFerryEpisodeWords("ferry-169h", "audio-169h", 169*time.Hour,
			"A weekend wrap noted the Marlin ferry crash against the pier in Tessaly Bay.",
			"Forty people had been hurt during the Harborview crossing after steering failed.",
			"Coast guard analysts planned hearings on ferry maintenance logs next Tuesday.",
			"City transit officials added extra buses along the shoreline corridor."),
	)
	res, err := MatchSubjects(context.Background(), stories, map[string]bool{"ferry": true}, nil, keep, DefaultParams)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, a := range res.Accepted {
		got[a.EpisodeKey] = true
	}
	if !got["ferry-24h"] || !got["ferry-167h"] {
		t.Fatalf("expected 24h and 167h post-update episodes accepted, got %v (rejected=%v)", got, res.Rejected)
	}
	if got["ferry-169h"] {
		t.Fatalf("expected 169h post-update episode rejected by RuleTime, got %v", got)
	}
	if res.Rejected[RuleTime] == 0 {
		t.Fatalf("expected RuleTime rejection for 169h episode, rejected=%v", res.Rejected)
	}
}

func TestMatchSubjectsWithHintsAdmitsMissedPassageAndKeepsGates(t *testing.T) {
	stories, eps, _ := fixture()
	var keep []Episode
	for _, e := range eps {
		if !strings.HasPrefix(e.Key, "ferry+") && !strings.HasPrefix(e.Key, "roundup") && !strings.HasSuffix(e.Key, "-old") {
			keep = append(keep, e)
		}
	}
	// Make BM25 TopK=1 pick ep-bm25 first; hinted episodes use distinct wording so sameWords does not dedupe them.
	bm25Ep := distinctFerryEpisodeWords("ep-bm25", "audio-bm25", -2*time.Hour,
		"Harborview ferry Marlin strikes pier in Tessaly Bay, forty hurt as coast guard probes steering.",
		"The Harborview vessel Marlin lost steering near the Tessaly Bay pier during the morning crossing.",
		"Coast guard crews aided forty injured passengers on the ferry Marlin at Tessaly Bay.",
		"Harborview confirmed the Marlin pier collision and coast guard steering review.")
	hintedEp := distinctFerryEpisodeWords("ep-hinted", "audio-hinted", 144*time.Hour,
		"Yesterday's maritime panel examined why the Marlin struck a pier in Tessaly Bay.",
		"Forty travellers suffered bruises when steering failed aboard the Harborview vessel.",
		"Coast guard inspectors focused on pump maintenance schedules and crew logs.",
		"Regulators warned that commuter operators must certify backup rudder controls promptly.")
	hintedSecEp := distinctFerryEpisodeWords("ep-hinted-sec", "audio-hinted-sec", 32*time.Hour,
		"Evening radio guests debated dockside liability following the Marlin crash in Tessaly Bay.",
		"Harborview promised compensation for forty commuters injured along the battered pier.",
		"Insurance underwriters priced higher premiums after coast guard examiners flagged steering wear.",
		"Port managers rescheduled freight deliveries until divers clear concrete debris.")
	oldEp := distinctFerryEpisodeWords("ep-hinted-old", "audio-hinted-old", 180*time.Hour,
		"A late recap revisited the Marlin collision against the pier in Tessaly Bay.",
		"Forty people were treated when Harborview lost steering on that morning route.",
		"Coast guard investigators scheduled follow-up interviews with dock pilots.",
		"Transit planners kept temporary shuttle buses running along the bayfront.")
	adEp := Episode{
		Key: "ep-hinted-ad", AudioKey: "audio-hinted-ad", Published: fixNow.Add(-1 * time.Hour),
		Segs: []Segment{
			{Start: 0, End: 6.5, Text: "This episode is supported by Harborview ferry Marlin."},
			{Start: 7, End: 13.5, Text: "Brought to you by Tessaly Bay pier cruises for forty guests."},
			{Start: 14, End: 20.5, Text: "Use code MARLIN for a free trial and visit our website."},
			{Start: 21, End: 27.5, Text: "Terms apply on every Harborview crossing."},
		},
	}
	keep = append(keep, bm25Ep, hintedEp, hintedSecEp, oldEp, adEp)

	p := DefaultParams
	p.TopK = 1
	// Baseline without hints accepts only the single BM25 TopK hit.
	baseRes, err := MatchSubjects(context.Background(), stories, map[string]bool{"ferry": true}, nil, keep, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(baseRes.Accepted) != 1 {
		t.Fatalf("baseline TopK=1 accepted %d, want 1 (%+v)", len(baseRes.Accepted), baseRes.Accepted)
	}

	hints := map[string][]PassageHint{
		"ferry": {
			// Exact duplicate of the BM25 window ({0,5}) must be deduped (not judged twice).
			{EpisodeKey: baseRes.Accepted[0].EpisodeKey, FirstSeg: 0, LastSeg: 5, Score: 0.99},
			// Valid hinted passage outside BM25 TopK=1 via segment indices.
			{EpisodeKey: "ep-hinted", FirstSeg: 1, LastSeg: 4, Score: 0.95},
			// Valid hinted passage resolved by StartSec/EndSec only.
			{EpisodeKey: "ep-hinted-sec", FirstSeg: -1, LastSeg: -1, StartSec: 8, EndSec: 32, Score: 0.92},
			// Invalid hints that must still be refused by gates.
			{EpisodeKey: "ep-hinted-old", FirstSeg: 1, LastSeg: 4, Score: 0.90},
			{EpisodeKey: "ep-hinted-ad", FirstSeg: 0, LastSeg: 3, Score: 0.89},
			// Out-of-bounds / missing hints safely ignored.
			{EpisodeKey: "ep-hinted", FirstSeg: 99, LastSeg: 105, Score: 0.88},
			{EpisodeKey: "ep-missing", FirstSeg: 0, LastSeg: 2, Score: 0.87},
			{EpisodeKey: "ep-hinted", FirstSeg: -1, LastSeg: -1, StartSec: 0, EndSec: 0, Score: 0.86},
		},
	}
	res, err := MatchSubjectsWithHints(context.Background(), stories, map[string]bool{"ferry": true}, nil, keep, hints, p)
	if err != nil {
		t.Fatal(err)
	}
	if wantCands := baseRes.Candidates + 4; res.Candidates != wantCands {
		t.Fatalf("expected duplicate {0,5} BM25 hint deduped (candidates=%d, want %d; base=%d)", res.Candidates, wantCands, baseRes.Candidates)
	}
	got := map[string]bool{}
	for _, a := range res.Accepted {
		got[a.EpisodeKey] = true
	}
	if !got[baseRes.Accepted[0].EpisodeKey] || !got["ep-hinted"] || !got["ep-hinted-sec"] {
		t.Fatalf("expected bm25 + both valid hints accepted, got %v (rejected=%v)", got, res.Rejected)
	}
	if got["ep-hinted-old"] || got["ep-hinted-ad"] {
		t.Fatalf("invalid hinted passages bypassed gates: %v", got)
	}
	if res.Rejected[RuleTime] == 0 || res.Rejected[RuleAd] == 0 {
		t.Fatalf("expected RuleTime and RuleAd rejections on bad hints, got %v", res.Rejected)
	}
	rej := 0
	for _, n := range res.Rejected {
		rej += n
	}
	if res.Passages != len(res.Accepted)+rej {
		t.Fatalf("counts mismatch: passages=%d accepted=%d rejected=%d", res.Passages, len(res.Accepted), rej)
	}
}
