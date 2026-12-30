package newsroomfreeze

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func makeValid7DayIntake(t *testing.T) IntakeStream {
	t.Helper()
	start := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	end := start.Add(7 * 24 * time.Hour)
	var arrivals []ArrivalRecord
	var editions []EditionCutoff
	var monitoring []DayMonitoringStatus
	for day := 0; day < 7; day++ {
		dayStart := start.Add(time.Duration(day) * 24 * time.Hour)
		monitoring = append(monitoring, DayMonitoringStatus{
			Day:    dayStart.Format("2006-01-02"),
			Status: MonitoringObserved,
		})
		arrived := dayStart.Add(2 * time.Hour)
		available := arrived.Add(5 * time.Minute)
		arrivals = append(arrivals, ArrivalRecord{
			DeliveryID:            "del-d" + string(rune('1'+day)) + "-a",
			CaptureID:             "cap-d" + string(rune('1'+day)) + "-a",
			SourceID:              "rss:wire-alpha",
			PublisherKey:          "alpha.example",
			URL:                   "https://alpha.example/story-" + string(rune('1'+day)),
			Title:                 "Day " + string(rune('1'+day)) + " development report",
			Body:                  "Verified public wire dispatch for day " + string(rune('1'+day)) + ".",
			Entities:              []string{"entity:city:geneva"},
			Labels:                []string{"world_untrusted"},
			EvidenceVerified:      true,
			AttributionStatus:     "resolved",
			RelayKind:             "original",
			SourceStatus:          "registered",
			SearchProvenanceKnown: true,
			PublishedAt:           arrived.Add(-10 * time.Minute).Format(time.RFC3339),
			ArrivedAt:             arrived.Format(time.RFC3339),
			AvailableAt:           available.Format(time.RFC3339),
		})
		editions = append(editions, EditionCutoff{
			EditionID: "ed-day-" + string(rune('1'+day)),
			Clock:     dayStart.Add(12 * time.Hour).Format(time.RFC3339),
		})
	}
	return IntakeStream{
		Schema: IntakeSchema,
		Scope: FreezeScope{
			Environment: "staging-holdout-fixture",
			ComputerID:  "computer-paper",
			OwnerScope:  "public-autopaper",
		},
		WindowClass:   WindowHoldout7D,
		WindowStart:   start.Format(time.RFC3339),
		WindowEnd:     end.Format(time.RFC3339),
		BaselineSHA:   "7233599a9e3b4d17453fba419cb8b0675db59261",
		PrivacyStatus: PrivacySanitizedPublic,
		JudgeVersions: map[string]string{
			"event_join": "~typesafe/jev-1.14",
		},
		ModelVersions: map[string]string{
			"baseline":  "opencode-go/iceman-contributor-free",
			"candidate": "bedrock/us.anthropic.claude-haiku-5-5",
		},
		Beats: []BeatSpec{
			{Slug: "sports", Label: "Sports"},
			{Slug: "world", Label: "World"},
		},
		CostSchedule: DefaultAuthorizedCostSchedule(),
		Rubric: LabelRubric{
			RubricVersion:        "k27-holdout-rubric-v1",
			MinInformativeSample: 1,
			MinLabelersPerItem:   2,
			AllowedSections:      []string{"world", "sports", "europe"},
			UncertaintyMethod:    "bootstrap-1000-cluster-by-incident",
		},
		DayMonitoring: monitoring,
		Arrivals:      arrivals,
		Editions:      editions,
	}
}

func TestFreeze7DayManifestAndCutIsolation(t *testing.T) {
	stream := makeValid7DayIntake(t)
	delayed := ArrivalRecord{
		DeliveryID:            "del-delayed-1",
		CaptureID:             "cap-delayed-1",
		SourceID:              "rss:wire-beta",
		PublisherKey:          "beta.example",
		URL:                   "https://beta.example/delayed-item",
		Title:                 "Delayed vector readiness report",
		Body:                  "Published at 10:00Z, arrived at 11:55Z, vector ready at 12:05Z.",
		Labels:                []string{"world_untrusted"},
		EvidenceVerified:      true,
		AttributionStatus:     "resolved",
		RelayKind:             "original",
		SourceStatus:          "registered",
		SearchProvenanceKnown: true,
		PublishedAt:           "2026-12-20T10:00:00Z",
		ArrivedAt:             "2026-12-20T11:55:00Z",
		AvailableAt:           "2026-12-20T12:05:00Z",
	}
	redelivery := delayed
	redelivery.DeliveryID = "del-delayed-1-dup"
	redelivery.ArrivedAt = "2026-12-21T03:00:00Z"
	redelivery.AvailableAt = "2026-12-21T03:00:00Z"

	stream.Arrivals = append([]ArrivalRecord{stream.Arrivals[0], delayed, stream.Arrivals[1], redelivery}, stream.Arrivals[2:]...)

	manifest1, canon1, err := FreezeIntake(stream)
	if err != nil {
		t.Fatalf("FreezeIntake failed: %v", err)
	}
	manifest2, canon2, err := FreezeIntake(stream)
	if err != nil {
		t.Fatalf("second FreezeIntake failed: %v", err)
	}
	if manifest1.ManifestSHA256 != manifest2.ManifestSHA256 || string(canon1) != string(canon2) {
		t.Fatalf("freeze not deterministic: %s vs %s", manifest1.ManifestSHA256, manifest2.ManifestSHA256)
	}
	if err := VerifyManifest(manifest1, canon1); err != nil {
		t.Fatalf("VerifyManifest failed: %v", err)
	}
	if err := CertifyHoldoutManifest(manifest1, canon1); err != nil {
		t.Fatalf("CertifyHoldoutManifest failed: %v", err)
	}
	if len(manifest1.DayCoverage) != 7 {
		t.Fatalf("day coverage = %d, want 7", len(manifest1.DayCoverage))
	}

	// Manifest must NEVER expose capture bodies, titles, URLs, or raw capture IDs.
	manifestRaw, _ := json.Marshal(manifest1)
	manifestStr := string(manifestRaw)
	for _, secret := range []string{
		"Verified public wire dispatch",
		"Delayed vector readiness report",
		"https://alpha.example/story-1",
		"cap-d1-a",
		"cap-delayed-1",
	} {
		if strings.Contains(manifestStr, secret) {
			t.Fatalf("manifest exposed raw content or capture id %q", secret)
		}
	}

	cut0, err := ProjectCut(manifest1, canon1, 0)
	if err != nil {
		t.Fatalf("ProjectCut(0) failed: %v", err)
	}
	if len(cut0.Captures) != 1 || cut0.Captures[0].CaptureID != "cap-d1-a" {
		t.Fatalf("cut0 captures = %+v, want only cap-d1-a", cut0.Captures)
	}
	if cut0.Redeliveries != 0 {
		t.Fatalf("cut0 redeliveries = %d, want 0", cut0.Redeliveries)
	}
	rawCut0, _ := json.Marshal(cut0)
	if strings.Contains(string(rawCut0), "cap-delayed-1") || strings.Contains(string(rawCut0), "cap-d2-a") {
		t.Fatalf("cut0 leaked future capture: %s", string(rawCut0))
	}

	cut1, err := ProjectCut(manifest1, canon1, 1)
	if err != nil {
		t.Fatalf("ProjectCut(1) failed: %v", err)
	}
	if len(cut1.Captures) != 3 {
		t.Fatalf("cut1 captures = %d, want 3", len(cut1.Captures))
	}
	if cut1.Redeliveries != 1 {
		t.Fatalf("cut1 redeliveries = %d, want 1", cut1.Redeliveries)
	}

	// Future invariance: mutating arrivals after edition 0 must leave cut0 identical.
	mutated := makeValid7DayIntake(t)
	mutated.Arrivals = append([]ArrivalRecord{mutated.Arrivals[0], delayed, mutated.Arrivals[1], redelivery}, mutated.Arrivals[2:]...)
	mutated.Arrivals[len(mutated.Arrivals)-1].Body = "completely different future body"
	mMut, cMut, err := FreezeIntake(mutated)
	if err != nil {
		t.Fatalf("FreezeIntake(mutated) failed: %v", err)
	}
	cut0Mut, err := ProjectCut(mMut, cMut, 0)
	if err != nil {
		t.Fatalf("ProjectCut(mutated, 0) failed: %v", err)
	}
	b1, _ := json.Marshal(cut0)
	b2, _ := json.Marshal(cut0Mut)
	if string(b1) != string(b2) {
		t.Fatalf("future mutation altered cut0:\nbefore=%s\nafter=%s", b1, b2)
	}
}

func TestFreezeQuietDayVsMissingMonitoringAndLateAvailableEvidence(t *testing.T) {
	// 1. Quiet day with explicit monitoring observed (0 arrivals on day 4) is ALLOWED,
	//    while missing monitoring on day 4 is REFUSED.
	quiet := makeValid7DayIntake(t)
	quiet.Arrivals = append(quiet.Arrivals[:3], quiet.Arrivals[4:]...) // day 4 has 0 arrivals, edition still exists, monitoring observed
	mQuiet, canonQuiet, err := FreezeIntake(quiet)
	if err != nil {
		t.Fatalf("expected observed quiet day to succeed, got: %v", err)
	}
	if err := CertifyHoldoutManifest(mQuiet, canonQuiet); err != nil {
		t.Fatalf("expected observed quiet day holdout to certify, got: %v", err)
	}
	if !mQuiet.DayCoverage[3].QuietDay || mQuiet.DayCoverage[3].MonitoringStatus != MonitoringObserved || mQuiet.DayCoverage[3].ArrivalCount != 0 {
		t.Fatalf("unexpected day 4 quiet metadata: %+v", mQuiet.DayCoverage[3])
	}

	// Missing monitoring on day 4 MUST be refused.
	unmonitored := makeValid7DayIntake(t)
	unmonitored.DayMonitoring[3].Status = MonitoringMissing
	if _, _, err := FreezeIntake(unmonitored); err == nil {
		t.Fatal("FreezeIntake accepted day with monitoring status missing")
	}

	// 2. Late-available arrival on day 7 (arrived 23:55Z, available day 8 00:05Z) stays in
	//    arrival log (never excluded!) and is invisible at all day 1-7 cutoffs.
	withLate := makeValid7DayIntake(t)
	lateRec := ArrivalRecord{
		DeliveryID:            "del-d7-late",
		CaptureID:             "cap-d7-late",
		SourceID:              "rss:wire-alpha",
		PublisherKey:          "alpha.example",
		URL:                   "https://alpha.example/late-vector",
		Title:                 "Late day-7 arrival",
		Body:                  "Arrived 23:55Z day 7, vector finished 00:05Z day 8.",
		Labels:                []string{"world_untrusted"},
		EvidenceVerified:      true,
		AttributionStatus:     "resolved",
		RelayKind:             "original",
		SourceStatus:          "registered",
		SearchProvenanceKnown: true,
		ArrivedAt:             "2026-12-26T23:55:00Z",
		AvailableAt:           "2026-12-27T00:05:00Z",
	}
	// 2b. Arrival available in (lastEditionClock, winEnd) is explicitly accounted in
	//     AvailableAfterLastEdition so every delivery partitions exhaustively!
	afterLastEd := ArrivalRecord{
		DeliveryID:            "del-d7-after-last-ed",
		CaptureID:             "cap-d7-after-last-ed",
		SourceID:              "rss:wire-alpha",
		PublisherKey:          "alpha.example",
		URL:                   "https://alpha.example/after-last-edition",
		Title:                 "Afternoon day-7 arrival after last cutoff",
		Body:                  "Arrived 15:00Z day 7, available 15:05Z day 7 (after 12:00Z cutoff, before 24:00Z window_end).",
		Labels:                []string{"world_untrusted"},
		EvidenceVerified:      true,
		AttributionStatus:     "resolved",
		RelayKind:             "original",
		SourceStatus:          "registered",
		SearchProvenanceKnown: true,
		ArrivedAt:             "2026-12-26T15:00:00Z",
		AvailableAt:           "2026-12-26T15:05:00Z",
	}
	withLate.Arrivals = append(withLate.Arrivals[:len(withLate.Arrivals)-1], afterLastEd, lateRec)
	mLate, canonLate, err := FreezeIntake(withLate)
	if err != nil {
		t.Fatalf("expected late-available arrival to stay in arrival log, got: %v", err)
	}
	if mLate.AvailableAfterLastEdition != 1 || mLate.LateAvailableAfterWindowEnd != 1 {
		t.Fatalf("afterLastEd=%d lateAfterEnd=%d, want 1/1", mLate.AvailableAfterLastEdition, mLate.LateAvailableAfterWindowEnd)
	}
	visSum := 0
	for _, dc := range mLate.DayCoverage {
		visSum += dc.VisibleArrivalCount
	}
	if visSum+mLate.AvailableAfterLastEdition+mLate.LateAvailableAfterWindowEnd != mLate.TotalDeliveries {
		t.Fatalf("arrival partition does not conserve deliveries: %d + %d + %d != %d",
			visSum, mLate.AvailableAfterLastEdition, mLate.LateAvailableAfterWindowEnd, mLate.TotalDeliveries)
	}
	if err := CertifyHoldoutManifest(mLate, canonLate); err != nil {
		t.Fatalf("expected holdout with 7 visible captures + 1 late-available to certify, got: %v", err)
	}
	lastCut, err := ProjectCut(mLate, canonLate, len(mLate.Editions)-1)
	if err != nil {
		t.Fatalf("ProjectCut(last) failed: %v", err)
	}
	for _, c := range lastCut.Captures {
		if c.CaptureID == "cap-d7-late" {
			t.Fatal("late-available capture leaked into day-7 cutoff")
		}
	}

	// 3. Blocker #9 regression: if EVERY arrival has available_at > window_end (0 visible captures
	//    across ALL editions), CertifyHoldoutManifest MUST REFUSE!
	allInvisible := makeValid7DayIntake(t)
	for i := range allInvisible.Arrivals {
		allInvisible.Arrivals[i].AvailableAt = "2026-12-29T00:00:00Z"
	}
	mInv, canonInv, err := FreezeIntake(allInvisible)
	if err != nil {
		t.Fatalf("FreezeIntake(allInvisible) failed unexpectedly: %v", err)
	}
	if mInv.TotalVisibleCaptures != 0 {
		t.Fatalf("TotalVisibleCaptures = %d, want 0", mInv.TotalVisibleCaptures)
	}
	if err := CertifyHoldoutManifest(mInv, canonInv); err == nil {
		t.Fatal("CertifyHoldoutManifest accepted 7-day holdout with 0 visible captures across all editions")
	}
}

func TestHoldoutAllowsValidSourcegraphEmptyRelayKind(t *testing.T) {
	// Secondary #3: internal/sourcegraph/attribution.go legitimately emits empty
	// relay_kind for owner_claimed, read, and registered rows with unknown attribution.
	s := makeValid7DayIntake(t)
	s.Arrivals[0].SourceStatus = "owner_claimed"
	s.Arrivals[0].RelayKind = ""
	s.Arrivals[1].SourceStatus = "read"
	s.Arrivals[1].RelayKind = ""
	s.Arrivals[2].SourceStatus = "registered"
	s.Arrivals[2].RelayKind = ""
	s.Arrivals[2].AttributionStatus = "unknown"

	m, canon, err := FreezeIntake(s)
	if err != nil {
		t.Fatalf("FreezeIntake refused valid sourcegraph empty relay_kind: %v", err)
	}
	if err := CertifyHoldoutManifest(m, canon); err != nil {
		t.Fatalf("CertifyHoldoutManifest refused valid sourcegraph empty relay_kind: %v", err)
	}

	// Invalid relay_kind value must still fail closed.
	bad := makeValid7DayIntake(t)
	bad.Arrivals[0].RelayKind = "invented_kind"
	if _, _, err := FreezeIntake(bad); err == nil {
		t.Fatal("FreezeIntake accepted invalid relay_kind")
	}
}

func TestCertifyHoldoutRefusesForgedSelfHashedManifest(t *testing.T) {
	// Blocker #1: forged self-hashed manifest with development_fixture markers, empty editions,
	// or mismatched canonicalIntake MUST be refused.
	stream := makeValid7DayIntake(t)
	m, canon, err := FreezeIntake(stream)
	if err != nil {
		t.Fatalf("FreezeIntake failed: %v", err)
	}

	// 1a. Refuses tampered canonical intake even if manifest self-hash is valid.
	if err := CertifyHoldoutManifest(m, append(append([]byte(nil), canon...), ' ')); err == nil {
		t.Fatal("CertifyHoldoutManifest accepted mismatched canonicalIntake")
	}

	// 1b. Refuses development_fixture scope or version markers at freeze time for holdout_7d.
	devEnv := makeValid7DayIntake(t)
	devEnv.Scope.Environment = "development_fixture"
	if _, _, err := FreezeIntake(devEnv); err == nil {
		t.Fatal("FreezeIntake(devEnv) accepted development_fixture scope environment in holdout_7d")
	}

	devJudge := makeValid7DayIntake(t)
	devJudge.JudgeVersions["development_fixture"] = "none"
	if _, _, err := FreezeIntake(devJudge); err == nil {
		t.Fatal("FreezeIntake(devJudge) accepted development_fixture judge version in holdout_7d")
	}

	// Version VALUES (not just keys) must refuse development_fixture/none/unknown/tbd in holdout_7d!
	for _, tc := range []struct {
		name   string
		mutate func(*IntakeStream)
	}{
		{"judge_value_development_fixture", func(s *IntakeStream) { s.JudgeVersions["event_join"] = "development_fixture" }},
		{"judge_value_none", func(s *IntakeStream) { s.JudgeVersions["event_join"] = "none" }},
		{"model_value_unknown", func(s *IntakeStream) { s.ModelVersions["baseline"] = "unknown" }},
		{"model_value_tbd", func(s *IntakeStream) { s.ModelVersions["candidate"] = "TBD" }},
		{"scope_computer_development_fixture", func(s *IntakeStream) { s.Scope.ComputerID = "development_fixture" }},
		{"rubric_uncertainty_dev_wiring_only", func(s *IntakeStream) { s.Rubric.UncertaintyMethod = "development-wiring-only" }},
		{"unpriced_catalog_model_in_holdout_model_versions", func(s *IntakeStream) { s.ModelVersions["baseline"] = "opencode-go/step-5-preview-free" }},
		{"cross_provider_fallback_model_in_holdout_model_versions", func(s *IntakeStream) { s.ModelVersions["baseline"] = "opencode-go/deepseek-v4.1-flash" }},
		{"cross_provider_chatgpt_in_holdout_model_versions", func(s *IntakeStream) { s.ModelVersions["baseline"] = "chatgpt/gpt-6-luna" }},
		{"unpriced_judge_in_holdout_judge_versions", func(s *IntakeStream) { s.JudgeVersions["event_join"] = "openrouter/jev-1.14" }},
		{"non_provider_judge_in_holdout_judge_versions", func(s *IntakeStream) { s.JudgeVersions["event_join"] = "jev-1.14" }},
		{"custom_invented_rate_schedule_in_holdout", func(s *IntakeStream) {
			s.CostSchedule.Entries = append(s.CostSchedule.Entries, PriceEntry{
				Provider: "opencode-go", Model: "step-5-preview-free",
				InputPerMillion: 0, OutputPerMillion: 0, BillingBasis: "invented",
			})
			s.ModelVersions["baseline"] = "opencode-go/step-5-preview-free"
		}},
		{"omitted_unresolved_inventory_in_holdout", func(s *IntakeStream) {
			s.CostSchedule.UnresolvedActiveModels = nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sBad := makeValid7DayIntake(t)
			tc.mutate(&sBad)
			mBad, canonBad, err := FreezeIntake(sBad)
			if err == nil {
				if certErr := CertifyHoldoutManifest(mBad, canonBad); certErr == nil {
					t.Fatalf("expected FreezeIntake or CertifyHoldoutManifest to refuse %s", tc.name)
				}
			}
		})
	}

	// 1c. Refuses forged manifest with empty editions even if self-hashed.
	forged := m
	forged.Editions = nil
	forged.TotalDeliveries = 0
	forged.ManifestSHA256 = ""
	rawForged, _ := json.Marshal(forged)
	forged.ManifestSHA256 = sha256Hex(rawForged)
	if err := CertifyHoldoutManifest(forged, canon); err == nil {
		t.Fatal("CertifyHoldoutManifest accepted forged self-hashed manifest with empty editions")
	}
}

func TestFreezePreservesOriginalClockAndScopeInOfflineHashes(t *testing.T) {
	base := makeValid7DayIntake(t)
	mBase, _, err := FreezeIntake(base)
	if err != nil {
		t.Fatalf("FreezeIntake(base) failed: %v", err)
	}

	withOffset := makeValid7DayIntake(t)
	withOffset.Editions[0].Clock = "2026-12-20T07:00:00-05:00"
	mOffset, canonOffset, err := FreezeIntake(withOffset)
	if err != nil {
		t.Fatalf("FreezeIntake(offset clock) failed: %v", err)
	}
	if mOffset.Editions[0].Clock != "2026-12-20T07:00:00-05:00" {
		t.Fatalf("original edition clock lost: got %q", mOffset.Editions[0].Clock)
	}
	cutOffset, err := ProjectCut(mOffset, canonOffset, 0)
	if err != nil {
		t.Fatalf("ProjectCut(offset) failed: %v", err)
	}
	if cutOffset.Clock != "2026-12-20T07:00:00-05:00" {
		t.Fatalf("cut original clock lost: got %q", cutOffset.Clock)
	}
	if mOffset.ManifestSHA256 == mBase.ManifestSHA256 || mOffset.Editions[0].CutSHA256 == mBase.Editions[0].CutSHA256 {
		t.Fatal("changing original clock representation must change offline hashes")
	}

	otherScope := makeValid7DayIntake(t)
	otherScope.Scope.ComputerID = "computer-other"
	mScope, _, err := FreezeIntake(otherScope)
	if err != nil {
		t.Fatalf("FreezeIntake(otherScope) failed: %v", err)
	}
	if mScope.InputSHA256 == mBase.InputSHA256 ||
		mScope.ManifestSHA256 == mBase.ManifestSHA256 ||
		mScope.Editions[0].CutSHA256 == mBase.Editions[0].CutSHA256 ||
		mScope.Editions[0].NewVisibleCaptureDigests[0] == mBase.Editions[0].NewVisibleCaptureDigests[0] {
		t.Fatal("changing scope must change every offline hash")
	}
}

func TestFreezeRefusesIncompleteAndTamperedEvidence(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*IntakeStream)
	}{
		{name: "missing_scope", mutate: func(s *IntakeStream) { s.Scope.ComputerID = "" }},
		{name: "published_at_never_replaces_missing_available_at", mutate: func(s *IntakeStream) {
			s.Arrivals[0].PublishedAt = "2026-12-20T01:00:00Z"
			s.Arrivals[0].AvailableAt = ""
		}},
		{name: "published_at_never_replaces_missing_arrived_at", mutate: func(s *IntakeStream) {
			s.Arrivals[0].PublishedAt = "2026-12-20T01:00:00Z"
			s.Arrivals[0].ArrivedAt = ""
		}},
		{name: "malformed_published_at_fails_closed", mutate: func(s *IntakeStream) {
			s.Arrivals[0].PublishedAt = "2026-12-20 01:00:00"
		}},
		{name: "unverified_evidence_flag_refused", mutate: func(s *IntakeStream) { s.Arrivals[0].EvidenceVerified = false }},
		{name: "unverified_label_refused", mutate: func(s *IntakeStream) { s.Arrivals[0].Labels = []string{"unverified"} }},
		{name: "not_attributed_refused_in_holdout", mutate: func(s *IntakeStream) { s.Arrivals[0].AttributionStatus = "not_attributed" }},
		{name: "malformed_source_status_refused_in_holdout", mutate: func(s *IntakeStream) { s.Arrivals[0].SourceStatus = "malformed" }},
		{name: "file_url_refused", mutate: func(s *IntakeStream) { s.Arrivals[0].URL = "file:///var/lib/private/doc.txt" }},
		{name: "credentialed_url_refused", mutate: func(s *IntakeStream) { s.Arrivals[0].URL = "https://user:secret@alpha.example/story-1" }},
		{name: "short_6_day_window_for_holdout", mutate: func(s *IntakeStream) {
			s.WindowEnd = "2026-12-26T00:00:00Z"
			s.Arrivals = s.Arrivals[:6]
			s.Editions = s.Editions[:6]
			s.DayMonitoring = s.DayMonitoring[:6]
		}},
		{name: "missing_day_edition_in_7d_holdout", mutate: func(s *IntakeStream) {
			s.Editions = append(s.Editions[:3], s.Editions[4:]...)
		}},
		{name: "missing_day_monitoring_entry", mutate: func(s *IntakeStream) {
			s.DayMonitoring = s.DayMonitoring[:6]
		}},
		{name: "out_of_order_arrivals", mutate: func(s *IntakeStream) { s.Arrivals[1], s.Arrivals[2] = s.Arrivals[2], s.Arrivals[1] }},
		{name: "naive_timestamp_without_timezone", mutate: func(s *IntakeStream) { s.Arrivals[0].ArrivedAt = "2026-12-20T02:00:00" }},
		{name: "duplicate_delivery_id", mutate: func(s *IntakeStream) {
			dup := s.Arrivals[0]
			s.Arrivals = append([]ArrivalRecord{s.Arrivals[0], dup}, s.Arrivals[1:]...)
		}},
		{name: "conflicting_redelivery_content", mutate: func(s *IntakeStream) {
			bad := s.Arrivals[0]
			bad.DeliveryID = "del-conflict"
			bad.Title = "Altered headline"
			s.Arrivals = append([]ArrivalRecord{s.Arrivals[0], bad}, s.Arrivals[1:]...)
		}},
		{name: "missing_provenance_publisher", mutate: func(s *IntakeStream) { s.Arrivals[0].PublisherKey = "" }},
		{name: "nil_labels_fail_closed", mutate: func(s *IntakeStream) { s.Arrivals[0].Labels = nil }},
		{name: "owner_private_label_refused", mutate: func(s *IntakeStream) { s.Arrivals[0].Labels = []string{"owner_private"} }},
		{name: "unknown_search_provenance_refused", mutate: func(s *IntakeStream) { s.Arrivals[0].SearchProvenanceKnown = false }},
		{name: "missing_baseline_sha_in_holdout", mutate: func(s *IntakeStream) { s.BaselineSHA = "" }},
		{name: "missing_judge_versions_in_holdout", mutate: func(s *IntakeStream) { s.JudgeVersions = nil }},
		{name: "missing_model_versions_in_holdout", mutate: func(s *IntakeStream) { s.ModelVersions = map[string]string{} }},
		{name: "missing_cost_schedule_in_holdout", mutate: func(s *IntakeStream) { s.CostSchedule.Entries = nil }},
		{name: "missing_frozen_rubric_in_holdout", mutate: func(s *IntakeStream) { s.Rubric.RubricVersion = "" }},
		{name: "holdout_rubric_min_labelers_under_2_refused", mutate: func(s *IntakeStream) { s.Rubric.MinLabelersPerItem = 1 }},
		{name: "holdout_rubric_missing_uncertainty_method_refused", mutate: func(s *IntakeStream) { s.Rubric.UncertaintyMethod = "" }},
		{name: "non_increasing_edition_clocks", mutate: func(s *IntakeStream) { s.Editions[2].Clock = s.Editions[1].Clock }},
		{name: "edition_outside_window", mutate: func(s *IntakeStream) { s.Editions[6].Clock = "2026-12-27T00:00:01Z" }},
		{name: "arrival_before_window_start", mutate: func(s *IntakeStream) { s.Arrivals[0].ArrivedAt = "2026-12-19T23:59:59Z" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := makeValid7DayIntake(t)
			tc.mutate(&s)
			if _, _, err := FreezeIntake(s); err == nil {
				t.Fatalf("expected FreezeIntake to refuse %s, got nil", tc.name)
			}
		})
	}

	s := makeValid7DayIntake(t)
	m, canon, err := FreezeIntake(s)
	if err != nil {
		t.Fatalf("FreezeIntake failed: %v", err)
	}
	if err := VerifyManifest(m, append(append([]byte(nil), canon...), ' ')); err == nil {
		t.Fatal("VerifyManifest accepted tampered intake bytes")
	}
	badM := m
	badM.BaselineSHA = "0000000000000000000000000000000000000000"
	if err := VerifyManifest(badM, canon); err == nil {
		t.Fatal("VerifyManifest accepted tampered manifest")
	}
	if err := CertifyHoldoutManifest(badM, canon); err == nil {
		t.Fatal("CertifyHoldoutManifest accepted tampered manifest digest")
	}
	if _, err := ProjectCut(m, canon, -1); err == nil {
		t.Fatal("ProjectCut accepted negative index")
	}
	if _, err := ProjectCut(m, canon, 99); err == nil {
		t.Fatal("ProjectCut accepted out-of-range index")
	}
}

func TestDevelopmentFixtureWiringOnlyRefusedAsHoldout(t *testing.T) {
	fixturePath := filepath.Join("..", "newsroom", "testdata", "sports_geography.json")
	raw, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read development fixture: %v", err)
	}
	stream, err := LoadIntakeFromNewsroomScenario(raw)
	if err != nil {
		t.Fatalf("LoadIntakeFromNewsroomScenario failed: %v", err)
	}
	if stream.WindowClass != WindowDevelopment {
		t.Fatalf("window class = %q, want %q", stream.WindowClass, WindowDevelopment)
	}
	manifest, canon, err := FreezeIntake(stream)
	if err != nil {
		t.Fatalf("FreezeIntake(dev fixture) failed: %v", err)
	}
	if err := CertifyHoldoutManifest(manifest, canon); err == nil {
		t.Fatal("CertifyHoldoutManifest accepted development fixture")
	}

	wantCounts := []int{5, 8, 10, 11}
	if len(manifest.Editions) != len(wantCounts) {
		t.Fatalf("editions = %d, want %d", len(manifest.Editions), len(wantCounts))
	}
	for i, want := range wantCounts {
		cut, err := ProjectCut(manifest, canon, i)
		if err != nil {
			t.Fatalf("ProjectCut(%d) failed: %v", i, err)
		}
		if len(cut.Captures) != want {
			t.Fatalf("edition %d captures = %d, want %d", i, len(cut.Captures), want)
		}
		cutJSON, _ := json.Marshal(cut)
		for _, forbidden := range []string{"closure-extension", "arena-closure-cause", "corroboration_minutes"} {
			if strings.Contains(string(cutJSON), forbidden) {
				t.Fatalf("edition %d leaked fixture metadata %q", i, forbidden)
			}
		}
	}
	cut2, err := ProjectCut(manifest, canon, 2)
	if err != nil {
		t.Fatalf("ProjectCut(2) failed: %v", err)
	}
	rawCut2, _ := json.Marshal(cut2)
	if strings.Contains(string(rawCut2), "cap-geo-3") {
		t.Fatal("edition 2 leaked delayed capture cap-geo-3")
	}
	cut3, err := ProjectCut(manifest, canon, 3)
	if err != nil {
		t.Fatalf("ProjectCut(3) failed: %v", err)
	}
	if cut3.Redeliveries != 2 {
		t.Fatalf("edition 3 redeliveries = %d, want 2", cut3.Redeliveries)
	}
}

func TestReadinessScopeFreeze(t *testing.T) {
	in := makeValid7DayIntake(t)
	for _, scope := range []string{"choir.readiness.owner.v1:sha256:bad", "choir.readiness.owner.v2:unknown"} {
		in.Scope.OwnerScope = scope
		if _, _, err := FreezeIntake(in); err == nil {
			t.Fatal("invalid readiness scope accepted")
		}
	}
}
