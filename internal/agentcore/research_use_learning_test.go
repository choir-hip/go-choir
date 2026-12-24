package agentcore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// What Texture's Writes did with Research's Reports. Failure list, written
// before the code:
//   - R1 Research's own packet alone still decides the posterior;
//   - R2 a Cast is unused because an interim Report was unused;
//   - R3 the order Reports arrive in changes the totals;
//   - R4 two Casts of one round share one outcome;
//   - R5 an empty or malformed final Report counts as self-supported;
//   - R6 a retried commit counts twice;
//   - R7 a failed append breaks the turn, or blocks a later retry;
//   - R8 old self-only records count as external outcomes;
//   - R9 the fold forgets a Cast after 256 others and counts it twice;
//   - R10 a record with no Research self-score (not a Research Report) counts;
//   - R11 a Report consumed before Research's self-score is written is lost;
//   - R12 Reports no Cast was matched to count as Casts of their own.

const useDoc = "doc-use"

func useReport(t *testing.T, rt *Runtime, castID, recordID, packet string, final bool) {
	t.Helper()
	rt.recordResearchOutcome(context.Background(), gapOwner, rt.cfg.ComputerID, useDoc, "run-res", castID, packet, final, recordID)
}

func consume(rt *Runtime, reports ...types.ConsumedReport) {
	rt.RecordResearchUse(context.Background(), gapOwner, rt.cfg.ComputerID, useDoc, reports)
}

func useSummary(t *testing.T, rt *Runtime) ResearchGapPosteriorSummary {
	t.Helper()
	s, err := rt.researchGapPosteriors(context.Background(), gapOwner, rt.cfg.ComputerID)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func wantUse(t *testing.T, rt *Runtime, label string, used, unused, supportedUnused, unsupportedUsed int) {
	t.Helper()
	for _, cold := range []bool{false, true} {
		if cold {
			rt.resetRouterLearningCacheForTest()
		}
		s := useSummary(t, rt)
		if s.Used != used || s.Unused != unused || s.SupportedUnused != supportedUnused || s.UnsupportedUsed != unsupportedUsed {
			t.Fatalf("%s (cold=%v): used=%d unused=%d supported-unused=%d unsupported-used=%d, want %d %d %d %d",
				label, cold, s.Used, s.Unused, s.SupportedUnused, s.UnsupportedUsed, used, unused, supportedUnused, unsupportedUsed)
		}
		if want := float64(2+used) / float64(4+used+unused); s.Probability != want {
			t.Fatalf("%s: probability = %v, want %v", label, s.Probability, want)
		}
	}
}

func TestResearchUseDecidesACastByTextureNotByResearch(t *testing.T) {
	rt, _ := testRuntime(t)
	gapCast(t, rt, useDoc, "cast-a")
	useReport(t, rt, "cast-a", "rep-a1", gapSupportedPacket, false)
	consume(rt, types.ConsumedReport{RecordID: "rep-a1"})
	// An unused interim leaves the Cast open and in no rate (R2).
	wantUse(t, rt, "interim unused", 0, 0, 0, 0)
	useReport(t, rt, "cast-a", "rep-a2", gapSupportedPacket, true)
	consume(rt, types.ConsumedReport{RecordID: "rep-a2", Final: true})
	wantUse(t, rt, "final unused", 0, 1, 1, 0)
	s := useSummary(t, rt)
	if s.Supported != 1 || s.Total != 1 {
		t.Fatalf("Research's own score must stay beside it: %+v", s)
	}
	if s.BrierScore != 0.25 {
		t.Fatalf("brier = %v, want (0.5-0)^2", s.BrierScore)
	}
}

func TestResearchUseIsTheSameInAnyOrder(t *testing.T) {
	for name, order := range map[string][]types.ConsumedReport{
		"interim used then final unused": {{RecordID: "rep-1", Used: true}, {RecordID: "rep-2", Final: true}},
		"interim unused then final used": {{RecordID: "rep-1"}, {RecordID: "rep-2", Final: true, Used: true}},
		"final used before interim":      {{RecordID: "rep-2", Final: true, Used: true}, {RecordID: "rep-1"}},
		"final unused before interim":    {{RecordID: "rep-2", Final: true}, {RecordID: "rep-1", Used: true}},
		"both at once":                   {{RecordID: "rep-1", Used: true}, {RecordID: "rep-2", Final: true}},
	} {
		t.Run(name, func(t *testing.T) {
			rt, _ := testRuntime(t)
			gapCast(t, rt, useDoc, "cast-o")
			useReport(t, rt, "cast-o", "rep-1", gapSupportedPacket, false)
			useReport(t, rt, "cast-o", "rep-2", gapSupportedPacket, true)
			if name == "both at once" {
				consume(rt, order...)
			} else {
				for _, r := range order {
					consume(rt, r)
				}
			}
			wantUse(t, rt, name, 1, 0, 0, 0)
		})
	}
}

func TestResearchUseKeepsCastsOfOneRoundApartAndCountsDisagreements(t *testing.T) {
	rt, _ := testRuntime(t)
	for i, packet := range []string{gapSupportedPacket, gapWastedPacket, `not json`} {
		cast, rep := fmt.Sprintf("cast-%d", i), fmt.Sprintf("rep-%d", i)
		gapCast(t, rt, useDoc, cast)
		useReport(t, rt, cast, rep, packet, true)
		consume(rt, types.ConsumedReport{RecordID: rep, Final: true, Used: i == 1})
	}
	// Cast 0: supported, unused. Cast 1: empty packet, used. Cast 2:
	// malformed packet, unused and not supported.
	wantUse(t, rt, "three casts", 1, 2, 1, 1)
}

func TestResearchUseIgnoresOldHistoryAndOtherRecords(t *testing.T) {
	rt, _ := testRuntime(t)
	for i := 0; i < 3; i++ {
		castID := fmt.Sprintf("cast-old%d", i)
		gapCast(t, rt, useDoc, castID)
		useReport(t, rt, castID, fmt.Sprintf("rep-old%d", i), gapSupportedPacket, true)
	}
	wantUse(t, rt, "self-only history", 0, 0, 0, 0)
	s := useSummary(t, rt)
	if s.Total != 3 || s.BrierScore != -1 || researchTrackRecordText(deskmanifest.DocumentCustodianName(), s) != "" {
		t.Fatalf("self-only history read as external outcomes: %+v", s)
	}
	consume(rt, types.ConsumedReport{RecordID: "closure-with-no-self-score", Final: true, Used: true})
	wantUse(t, rt, "not a Research Report", 0, 0, 0, 0)
}

// The Report is committed, and so readable, before Research's score of it is
// written: Texture may consume it in between.
func TestResearchUseCountsWhenTextureIsFasterThanTheSelfScore(t *testing.T) {
	rt, _ := testRuntime(t)
	gapCast(t, rt, useDoc, "cast-e")
	consume(rt, types.ConsumedReport{RecordID: "rep-e", Final: true, Used: true})
	wantUse(t, rt, "before the self-score", 0, 0, 0, 0)
	useReport(t, rt, "cast-e", "rep-e", gapWastedPacket, true)
	wantUse(t, rt, "after the self-score", 1, 0, 0, 1)
	if s := useSummary(t, rt); s.BrierScore != 0.25 {
		t.Fatalf("brier = %v, want (0.5-1)^2", s.BrierScore)
	}
}

func TestResearchUseOfAnUnmatchedReportIsNoCastsOutcome(t *testing.T) {
	rt, _ := testRuntime(t)
	useReport(t, rt, "", "rep-u1", gapSupportedPacket, false)
	useReport(t, rt, "", "rep-u2", gapSupportedPacket, true)
	consume(rt, types.ConsumedReport{RecordID: "rep-u1", Used: true}, types.ConsumedReport{RecordID: "rep-u2", Final: true})
	wantUse(t, rt, "unmatched", 0, 0, 0, 0)
}

func TestResearchUseIsWrittenOnceAndSurvivesAFailedAppend(t *testing.T) {
	rt, _ := testRuntime(t)
	gapCast(t, rt, useDoc, "cast-r")
	useReport(t, rt, "cast-r", "rep-r", gapSupportedPacket, true)
	rt.routerLearningWriteFail = func(string) error { return errors.New("disk full") }
	consume(rt, types.ConsumedReport{RecordID: "rep-r", Final: true, Used: true})
	rt.routerLearningWriteFail = nil
	wantUse(t, rt, "append failed", 0, 0, 0, 0)
	consume(rt, types.ConsumedReport{RecordID: "rep-r", Final: true, Used: true})
	consume(rt, types.ConsumedReport{RecordID: "rep-r", Final: true, Used: true})
	wantUse(t, rt, "retried", 1, 0, 0, 0)
	// Once written it never changes.
	consume(rt, types.ConsumedReport{RecordID: "rep-r", Final: true})
	wantUse(t, rt, "rewrite refused", 1, 0, 0, 0)
}

func TestResearchUseTotalsSurviveManyCasts(t *testing.T) {
	rt, _ := testRuntime(t)
	gapCast(t, rt, useDoc, "cast-first")
	useReport(t, rt, "cast-first", "rep-first-1", gapSupportedPacket, false)
	consume(rt, types.ConsumedReport{RecordID: "rep-first-1", Used: true})
	for i := 0; i < routerLearningRecentLimit+2; i++ {
		gapCast(t, rt, useDoc, fmt.Sprintf("cast-n%d", i))
	}
	useReport(t, rt, "cast-first", "rep-first-2", gapSupportedPacket, true)
	consume(rt, types.ConsumedReport{RecordID: "rep-first-2", Final: true})
	wantUse(t, rt, "first cast after many", 1, 0, 0, 0)
	if s := useSummary(t, rt); s.Total != 1 || s.Supported != 1 || s.BrierScore != 0.25 {
		t.Fatalf("self totals went wrong past the window: %+v", s)
	}
}

func TestResearchTrackRecordSpeaksOfUse(t *testing.T) {
	rt, _ := testRuntime(t)
	gapCast(t, rt, useDoc, "cast-t")
	useReport(t, rt, "cast-t", "rep-t", gapSupportedPacket, true)
	consume(rt, types.ConsumedReport{RecordID: "rep-t", Final: true})
	s := useSummary(t, rt)
	for _, desk := range []string{deskmanifest.DocumentCustodianName(), deskmanifest.ResearcherName()} {
		text := researchTrackRecordText(desk, s)
		if !strings.Contains(text, "0/1") || !strings.Contains(text, "1 it called supported went unused") || strings.Contains(text, gapSecret) {
			t.Fatalf("%s track record = %q", desk, text)
		}
	}
}
