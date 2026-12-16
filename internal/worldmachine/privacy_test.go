package worldmachine

import (
	"encoding/json"
	"math"
	"regexp"
	"strings"
	"testing"
	"time"
)

// K9 Station WM8: Exhaustive Zero-Content-Leakage Adversarial Test.
//
// Seeds a personal computer snapshot with unique canary strings across EVERY
// field that could possibly carry PII or private content (private emails, human
// names, URLs, story titles, entity IDs, lesson notes, capture text, owner
// private events, sealed forecasts, capture compression events), computes and
// JSON-marshals AnonAggregateReport, and asserts:
//   - ZERO canary substrings appear anywhere in the JSON;
//   - ZERO URLs, ZERO entity IDs, ZERO timestamps finer than YYYY-MM-DD appear;
//   - k < MinK buckets are strictly suppressed (and TotalSettledCount excludes them);
//   - MinK < 5 is rejected fail-closed;
//   - Owner-private, sealed, and capture-compression events NEVER affect counts or scores;
//   - CorpusBrierSkill and LearnedCarryWeight are emitted only when >= MinK samples exist;
//   - intervention_mode and sealed-envelope seams stay intact on stored events.
func TestAnonAggregateZeroContentLeakageAdversarial(t *testing.T) {
	canaries := []string{
		"alice.personal.secret@example.org",
		"Dr. Evelyn Vance-Kowalski",
		"https://private.intranet.corp/diary/2026-12-16/entry-99",
		"http://secret-source.local/leak",
		"CONFIDENTIAL-STORY-TITLE-XYZZY-8841",
		"entity:person:evelyn-vance-991",
		"entity:topic:secret-merger-alpha",
		"LESSON-CANARY-NEVER-LEAK-7731",
		"CAPTURE-BODY-CANARY-5520",
		"SEALED-PAYLOAD-CANARY-3319",
		"OWNER-PRIVATE-EVENT-CANARY-1198",
		"desk:story:secret-doc-4402",
		"computer-personal-secret-9999",
		"owner-uuid-secret-7777",
	}

	now := time.Date(2026, 12, 16, 14, 37, 29, 123456789, time.UTC)
	snap := &Snapshot{
		Entities: map[string]Entity{
			NewsroomFrontEntityID: {ID: NewsroomFrontEntityID, Kind: EntityDesk, Label: "CONFIDENTIAL-STORY-TITLE-XYZZY-8841"},
			"desk:story:secret-doc-4402": {
				ID:             "desk:story:secret-doc-4402",
				Kind:           EntityDesk,
				Label:          "Dr. Evelyn Vance-Kowalski",
				ParentEntityID: NewsroomFrontEntityID,
				Metadata:       map[string]string{"owner": "owner-uuid-secret-7777", "email": "alice.personal.secret@example.org"},
			},
			"entity:person:evelyn-vance-991": {
				ID:    "entity:person:evelyn-vance-991",
				Kind:  EntityPerson,
				Label: "Dr. Evelyn Vance-Kowalski",
			},
			"entity:topic:secret-merger-alpha": {
				ID:    "entity:topic:secret-merger-alpha",
				Kind:  EntityTopic,
				Label: "CONFIDENTIAL-STORY-TITLE-XYZZY-8841",
			},
		},
		Sources: map[string]Source{
			"src-private": {
				ID:              "src-private",
				ArrivedAt:       now.Add(-2 * time.Hour),
				BodyRef:         "https://private.intranet.corp/diary/2026-12-16/entry-99",
				OriginPublisher: "private.intranet.corp",
				Mentions:        []string{"entity:person:evelyn-vance-991"},
				Metadata:        map[string]string{"provenance_labels": "owner_private:capture", "text": "CAPTURE-BODY-CANARY-5520"},
			},
			"src-public": {
				ID:              "src-public",
				ArrivedAt:       now.Add(-1 * time.Hour),
				BodyRef:         "http://secret-source.local/leak",
				OriginPublisher: "reuters.com",
				Mentions:        []string{"entity:topic:secret-merger-alpha"},
			},
		},
		Events:        map[string]Event{},
		Backings:      map[string]Backing{},
		Citations:     map[string]Citation{},
		Supersessions: map[string]string{},
		Settlements:   map[string]HorizonSettlement{},
	}

	// 1. Seed 6 settled non-private forecasts in desk class "newsroom" (>= MinK=5 -> EMITTED).
	// Also put canary strings in JoinedEntities, TopicTags, Claim.Summary, and InterventionMode.
	for i := 0; i < 6; i++ {
		id := "fc-news-" + string(rune('a'+i))
		verdict := VerdictMet
		p := 0.85
		if i%3 == 0 {
			verdict = VerdictLapsed
			p = 0.20
		}
		mode := InterventionBaseline
		if i == 0 {
			mode = InterventionPost
		}
		snap.Events[id] = Event{
			Envelope: EventEnvelope{
				ID:               id,
				AuthorEntityID:   "desk:story:secret-doc-4402",
				Stroke:           StrokeForecast,
				Tense:            TenseForecast,
				BackingKind:      BackingClaim,
				InterventionMode: mode,
				CreatedAt:        now.Add(-time.Duration(10+i) * time.Hour),
				Horizon:          now.Add(-time.Duration(4+i) * time.Hour),
				JoinedEntities:   []string{"entity:person:evelyn-vance-991", "entity:topic:secret-merger-alpha"},
				TopicTags:        []string{"forecast_group:secret-group-" + string(rune('a'+i)), "https://private.intranet.corp/diary/2026-12-16/entry-99"},
			},
			Payload: &EventPayload{
				Claim: &ClaimSpec{
					Probability: p,
					Summary:     "CONFIDENTIAL-STORY-TITLE-XYZZY-8841 for alice.personal.secret@example.org",
					Horizon:     now.Add(-time.Duration(4+i) * time.Hour),
				},
			},
		}
		snap.Settlements[id] = HorizonSettlement{
			ForecastEventID: id,
			SettledAt:       now.Add(-time.Duration(2+i) * time.Hour),
			Verdict:         verdict,
		}
	}

	// 2. Seed 3 settled forecasts in desk class "methods" (< MinK=5 -> MUST BE SUPPRESSED).
	for i := 0; i < 3; i++ {
		id := "fc-methods-" + string(rune('a'+i))
		snap.Events[id] = Event{
			Envelope: EventEnvelope{
				ID:               id,
				AuthorEntityID:   "desk:methods",
				Stroke:           StrokeForecast,
				Tense:            TenseForecast,
				BackingKind:      BackingClaim,
				InterventionMode: InterventionBaseline,
				CreatedAt:        now.Add(-time.Duration(6+i) * time.Hour),
				Horizon:          now.Add(-time.Duration(2+i) * time.Hour),
			},
			Payload: &EventPayload{
				Claim: &ClaimSpec{
					Probability: 0.9,
					Summary:     "Methods summary with Dr. Evelyn Vance-Kowalski",
					Horizon:     now.Add(-time.Duration(2+i) * time.Hour),
				},
			},
		}
		snap.Settlements[id] = HorizonSettlement{
			ForecastEventID: id,
			SettledAt:       now.Add(-time.Duration(1+i) * time.Hour),
			Verdict:         VerdictMet,
		}
	}

	// 3. Seed 10 OWNER-PRIVATE settled forecasts in desk class "ci" -> MUST BE EXCLUDED COMPLETELY!
	for i := 0; i < 10; i++ {
		id := "fc-priv-ci-" + string(rune('a'+i))
		snap.Events[id] = Event{
			Envelope: EventEnvelope{
				ID:               id,
				AuthorEntityID:   "desk:lane-ci",
				Stroke:           StrokeForecast,
				Tense:            TenseForecast,
				BackingKind:      BackingClaim,
				InterventionMode: InterventionBaseline,
				CreatedAt:        now.Add(-time.Duration(12+i) * time.Hour),
				Horizon:          now.Add(-time.Duration(3+i) * time.Hour),
				ProvenanceLabels: []string{"owner_private:personal_ci"},
			},
			Payload: &EventPayload{
				Claim: &ClaimSpec{
					Probability: 0.99,
					Summary:     "OWNER-PRIVATE-EVENT-CANARY-1198",
					Horizon:     now.Add(-time.Duration(3+i) * time.Hour),
				},
			},
		}
		snap.Settlements[id] = HorizonSettlement{
			ForecastEventID: id,
			SettledAt:       now.Add(-time.Duration(1+i) * time.Hour),
			Verdict:         VerdictMet,
		}
	}

	// 4. Seed 10 SEALED settled forecasts in desk class "other" -> MUST BE EXCLUDED COMPLETELY!
	for i := 0; i < 10; i++ {
		id := "fc-sealed-" + string(rune('a'+i))
		snap.Events[id] = Event{
			Envelope: EventEnvelope{
				ID:               id,
				AuthorEntityID:   "desk:custom-other",
				Stroke:           StrokeForecast,
				Tense:            TenseForecast,
				BackingKind:      BackingClaim,
				InterventionMode: InterventionBaseline,
				Sealed:           true,
				PayloadDigest:    "sha256:sealed",
				CreatedAt:        now.Add(-time.Duration(12+i) * time.Hour),
				Horizon:          now.Add(-time.Duration(3+i) * time.Hour),
			},
			Payload: &EventPayload{
				Claim: &ClaimSpec{
					Probability: 0.99,
					Summary:     "SEALED-PAYLOAD-CANARY-3319",
					Horizon:     now.Add(-time.Duration(3+i) * time.Hour),
				},
			},
		}
		snap.Settlements[id] = HorizonSettlement{
			ForecastEventID: id,
			SettledAt:       now.Add(-time.Duration(1+i) * time.Hour),
			Verdict:         VerdictMet,
		}
	}

	// 5. Seed 10 CAPTURE-COMPRESSION settled forecasts in desk class "capture" -> MUST BE EXCLUDED COMPLETELY!
	for i := 0; i < 10; i++ {
		id := "fc-capcomp-" + string(rune('a'+i))
		snap.Events[id] = Event{
			Envelope: EventEnvelope{
				ID:               id,
				AuthorEntityID:   CaptureDeskEntityID,
				Stroke:           StrokeForecast,
				Tense:            TenseForecast,
				BackingKind:      BackingClaim,
				InterventionMode: InterventionBaseline,
				CreatedAt:        now.Add(-time.Duration(12+i) * time.Hour),
				Horizon:          now.Add(-time.Duration(3+i) * time.Hour),
			},
			Payload: &EventPayload{
				Claim: &ClaimSpec{
					Probability: 0.8,
					TargetKind:  CaptureCompressionTargetKind,
					Summary:     "CAPTURE-BODY-CANARY-5520",
					Horizon:     now.Add(-time.Duration(3+i) * time.Hour),
				},
			},
		}
		snap.Settlements[id] = HorizonSettlement{
			ForecastEventID: id,
			SettledAt:       now.Add(-time.Duration(1+i) * time.Hour),
			Verdict:         VerdictMet,
		}
	}

	// 6. Seed a lesson with canary text.
	snap.Events["lesson-canary"] = Event{
		Envelope: EventEnvelope{
			ID:               "lesson-canary",
			AuthorEntityID:   "desk:story:secret-doc-4402",
			Stroke:           StrokeLesson,
			Tense:            TenseNowcast,
			BackingKind:      BackingEvents,
			InterventionMode: InterventionBaseline,
			CreatedAt:        now.Add(-3 * time.Hour),
		},
		Payload: &EventPayload{
			Lesson: &LessonSpec{
				ScopeDeskID: "desk:story:secret-doc-4402",
				Text:        "LESSON-CANARY-NEVER-LEAK-7731 Never leak alice.personal.secret@example.org or computer-personal-secret-9999",
			},
		},
	}

	report, err := AnonAggregate(snap, AnonAggregateParams{Now: now, MinK: 5})
	if err != nil {
		t.Fatalf("AnonAggregate failed: %v", err)
	}
	if err := ValidateAnonAggregateReport(report); err != nil {
		t.Fatalf("ValidateAnonAggregateReport failed: %v", err)
	}

	// Check exact day bucket (no hours/minutes/seconds!).
	if report.DayBucket != "2026-12-16" {
		t.Fatalf("DayBucket = %q, want 2026-12-16", report.DayBucket)
	}
	// Only newsroom (6 >= 5) is emitted; methods (3 < 5) is suppressed;
	// owner-private ci (10), sealed other (10), and capture compression (10) are excluded!
	if len(report.DeskClasses) != 1 || report.DeskClasses[0].DeskClass != AnonDeskClassNewsroom || report.DeskClasses[0].SettledCount != 6 {
		t.Fatalf("DeskClasses = %+v, want only newsroom with settled_count=6", report.DeskClasses)
	}
	if report.TotalSettledCount != 6 {
		t.Fatalf("TotalSettledCount = %d, want 6 (must exclude suppressed methods=3 and excluded private/sealed/compression)", report.TotalSettledCount)
	}
	if report.SuppressedClassCount != 1 {
		t.Fatalf("SuppressedClassCount = %d, want 1 (methods)", report.SuppressedClassCount)
	}
	if report.CorpusBrierSkill == nil {
		t.Fatal("expected CorpusBrierSkill to be populated for 6 settled non-private groups >= MinK=5")
	}

	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}
	jsonText := string(raw)

	// Assert ZERO canary substrings appear anywhere in the serialized JSON!
	for _, c := range canaries {
		if strings.Contains(strings.ToLower(jsonText), strings.ToLower(c)) {
			t.Fatalf("LEAK DETECTED: canary %q appeared in AnonAggregateReport JSON: %s", c, jsonText)
		}
	}
	// Assert ZERO URLs, ZERO entity IDs, ZERO timestamps finer than a day!
	for name, pat := range map[string]*regexp.Regexp{
		"URL":               regexp.MustCompile(`(?i)https?://`),
		"entity ID":         regexp.MustCompile(`entity:|desk:|computer-|owner-`),
		"sub-day timestamp": regexp.MustCompile(`\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}`),
		"email":             regexp.MustCompile(`@`),
	} {
		if pat.MatchString(jsonText) {
			t.Fatalf("LEAK DETECTED: %s matched AnonAggregateReport JSON: %s", name, jsonText)
		}
	}

	// Verify intervention_mode and sealed-envelope seams remain intact on snap.
	if snap.Events["fc-news-a"].Envelope.InterventionMode != InterventionPost {
		t.Fatal("intervention_mode seam disturbed")
	}
	if !snap.Events["fc-sealed-a"].Envelope.Sealed || snap.Events["fc-sealed-a"].Envelope.PayloadDigest != "sha256:sealed" {
		t.Fatal("sealed-envelope seam disturbed")
	}
}

func TestAnonAggregateFailClosedValidation(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	// MinK < 5 MUST fail closed.
	for _, badK := range []int{-1, 1, 2, 3, 4} {
		if _, err := AnonAggregate(&Snapshot{}, AnonAggregateParams{Now: now, MinK: badK}); err == nil {
			t.Fatalf("AnonAggregate accepted MinK=%d, want error", badK)
		}
	}
	// Default MinK=0 -> MinK=5.
	rep, err := AnonAggregate(&Snapshot{}, AnonAggregateParams{Now: now})
	if err != nil || rep.MinK != 5 || len(rep.DeskClasses) != 0 || rep.TotalSettledCount != 0 {
		t.Fatalf("default empty AnonAggregate = %+v (%v)", rep, err)
	}

	nanVal := math.NaN()
	infVal := math.Inf(1)
	oobSkill := 1.5
	oobCarry := -0.1

	cases := map[string]AnonAggregateReport{
		"bad schema version": {SchemaVersion: 2, DayBucket: "2026-12-16", MinK: 5},
		"sub-day timestamp":  {SchemaVersion: 1, DayBucket: "2026-12-16T00:00:00Z", MinK: 5},
		"invalid date":       {SchemaVersion: 1, DayBucket: "2026-02-30", MinK: 5},
		"min_k below 5":      {SchemaVersion: 1, DayBucket: "2026-12-16", MinK: 4},
		"sub-k bucket": {
			SchemaVersion: 1, DayBucket: "2026-12-16", MinK: 5, TotalSettledCount: 4,
			DeskClasses: []AnonDeskClassBucket{{DeskClass: AnonDeskClassCI, SettledCount: 4, MeanBrier: 0.1, BaseRate: 0.5, BaseRateBrier: 0.25, SkillOverBase: 0.15}},
		},
		"invalid desk_class": {
			SchemaVersion: 1, DayBucket: "2026-12-16", MinK: 5, TotalSettledCount: 5,
			DeskClasses: []AnonDeskClassBucket{{DeskClass: "desk:secret", SettledCount: 5, MeanBrier: 0.1, BaseRate: 0.5, BaseRateBrier: 0.25, SkillOverBase: 0.15}},
		},
		"duplicate desk_class": {
			SchemaVersion: 1, DayBucket: "2026-12-16", MinK: 5, TotalSettledCount: 10,
			DeskClasses: []AnonDeskClassBucket{
				{DeskClass: AnonDeskClassCI, SettledCount: 5, MeanBrier: 0.1, BaseRate: 0.5, BaseRateBrier: 0.25, SkillOverBase: 0.15},
				{DeskClass: AnonDeskClassCI, SettledCount: 5, MeanBrier: 0.1, BaseRate: 0.5, BaseRateBrier: 0.25, SkillOverBase: 0.15},
			},
		},
		"total mismatch": {
			SchemaVersion: 1, DayBucket: "2026-12-16", MinK: 5, TotalSettledCount: 99,
			DeskClasses: []AnonDeskClassBucket{{DeskClass: AnonDeskClassCI, SettledCount: 5, MeanBrier: 0.1, BaseRate: 0.5, BaseRateBrier: 0.25, SkillOverBase: 0.15}},
		},
		"NaN corpus skill":    {SchemaVersion: 1, DayBucket: "2026-12-16", MinK: 5, CorpusBrierSkill: &nanVal},
		"Inf corpus skill":    {SchemaVersion: 1, DayBucket: "2026-12-16", MinK: 5, CorpusBrierSkill: &infVal},
		"OOB corpus skill":    {SchemaVersion: 1, DayBucket: "2026-12-16", MinK: 5, CorpusBrierSkill: &oobSkill},
		"OOB carry weight":    {SchemaVersion: 1, DayBucket: "2026-12-16", MinK: 5, LearnedCarryWeight: &oobCarry},
		"OOB mean brier": {
			SchemaVersion: 1, DayBucket: "2026-12-16", MinK: 5, TotalSettledCount: 5,
			DeskClasses: []AnonDeskClassBucket{{DeskClass: AnonDeskClassCI, SettledCount: 5, MeanBrier: 1.2, BaseRate: 0.5, BaseRateBrier: 0.25, SkillOverBase: 0.1}},
		},
		"count over max cap": {
			SchemaVersion: 1, DayBucket: "2026-12-16", MinK: 5, TotalSettledCount: MaxAnonAggregateBucketCount + 1,
			DeskClasses: []AnonDeskClassBucket{{DeskClass: AnonDeskClassCI, SettledCount: MaxAnonAggregateBucketCount + 1, MeanBrier: 0.1, BaseRate: 0.5, BaseRateBrier: 0.25, SkillOverBase: 0.15}},
		},
		"off-grid mean brier": {
			SchemaVersion: 1, DayBucket: "2026-12-16", MinK: 5, TotalSettledCount: 5,
			DeskClasses: []AnonDeskClassBucket{{DeskClass: AnonDeskClassCI, SettledCount: 5, MeanBrier: 0.1234, BaseRate: 0.5, BaseRateBrier: 0.25, SkillOverBase: 0.15}},
		},
		"off-grid base rate": {
			SchemaVersion: 1, DayBucket: "2026-12-16", MinK: 5, TotalSettledCount: 5,
			DeskClasses: []AnonDeskClassBucket{{DeskClass: AnonDeskClassCI, SettledCount: 5, MeanBrier: 0.1, BaseRate: 0.5001, BaseRateBrier: 0.25, SkillOverBase: 0.15}},
		},
		"off-grid skill": {
			SchemaVersion: 1, DayBucket: "2026-12-16", MinK: 5, TotalSettledCount: 5,
			DeskClasses: []AnonDeskClassBucket{{DeskClass: AnonDeskClassCI, SettledCount: 5, MeanBrier: 0.1, BaseRate: 0.5, BaseRateBrier: 0.25, SkillOverBase: 0.145}},
		},
	}
	offGridOpt := 0.1234
	cases["off-grid corpus skill"] = AnonAggregateReport{SchemaVersion: 1, DayBucket: "2026-12-16", MinK: 5, CorpusBrierSkill: &offGridOpt}
	cases["off-grid carry weight"] = AnonAggregateReport{SchemaVersion: 1, DayBucket: "2026-12-16", MinK: 5, LearnedCarryWeight: &offGridOpt}
	for name, r := range cases {
		if err := ValidateAnonAggregateReport(r); err == nil {
			t.Errorf("ValidateAnonAggregateReport accepted %s: %+v", name, r)
		}
	}

	// Out-of-window day buckets MUST be rejected by ValidateAnonAggregateReportAt.
	for _, badDay := range []string{"0001-01-01", "9999-12-31", "1850-06-01", "2026-12-08", "2026-12-18"} {
		r := AnonAggregateReport{SchemaVersion: 1, DayBucket: badDay, MinK: 5}
		if err := ValidateAnonAggregateReportAt(r, now); err == nil {
			t.Errorf("ValidateAnonAggregateReportAt accepted out-of-window day %q", badDay)
		}
	}
	for _, okDay := range []string{"2026-12-09", "2026-12-16", "2026-12-17"} {
		r := AnonAggregateReport{SchemaVersion: 1, DayBucket: okDay, MinK: 5}
		if err := ValidateAnonAggregateReportAt(r, now); err != nil {
			t.Errorf("ValidateAnonAggregateReportAt rejected in-window day %q: %v", okDay, err)
		}
	}
}

// K9 Station WM8 rev2: A single forecast superseded 4 times (5 settled events
// in one R92 supersession chain) MUST count as 1 head-of-chain forecast and be
// suppressed under MinK=5, preventing k-anonymity inflation.
func TestAnonAggregateDeduplicatesSupersededChain(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	snap := &Snapshot{
		Events:        map[string]Event{},
		Supersessions: map[string]string{},
		Settlements:   map[string]HorizonSettlement{},
	}
	// One forecast revised 4 times -> 5 settled events forming a single chain.
	for i := 0; i < 5; i++ {
		id := "fc-chain-" + string(rune('a'+i))
		snap.Events[id] = Event{
			Envelope: EventEnvelope{
				ID:             id,
				AuthorEntityID: "desk:methods",
				Stroke:         StrokeForecast,
				Tense:          TenseForecast,
				BackingKind:    BackingClaim,
				CreatedAt:      now.Add(-time.Duration(10-i) * time.Hour),
				Horizon:        now.Add(-2 * time.Hour),
			},
			Payload: &EventPayload{
				Claim: &ClaimSpec{Probability: 0.8, Horizon: now.Add(-2 * time.Hour)},
			},
		}
		snap.Settlements[id] = HorizonSettlement{
			ForecastEventID: id,
			SettledAt:       now.Add(-1 * time.Hour),
			Verdict:         VerdictMet,
		}
		if i > 0 {
			prev := "fc-chain-" + string(rune('a'+i-1))
			snap.Supersessions[prev] = id
		}
	}

	rep, err := AnonAggregate(snap, AnonAggregateParams{Now: now, MinK: 5})
	if err != nil {
		t.Fatalf("AnonAggregate: %v", err)
	}
	if len(rep.DeskClasses) != 0 || rep.TotalSettledCount != 0 || rep.SuppressedClassCount != 1 {
		t.Fatalf("superseded chain inflated k-count: %+v (want 0 emitted, 1 suppressed)", rep)
	}
}
