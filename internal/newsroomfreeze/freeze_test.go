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
	for day := 0; day < 7; day++ {
		dayStart := start.Add(time.Duration(day) * 24 * time.Hour)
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
		Arrivals:     arrivals,
		Editions:     editions,
	}
}

func TestFreeze7DayManifestAndCutIsolation(t *testing.T) {
	stream := makeValid7DayIntake(t)
	// Add a delayed capture whose published_at and arrived_at are before edition 0 (12:00Z),
	// but available_at is AFTER edition 0 (12:05Z), plus a redelivery on day 2.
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

	// Insert in monotonic arrived_at order.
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
	if err := CertifyHoldoutManifest(manifest1); err != nil {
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

	// Edition 0 (2026-12-20T12:00:00Z) must NOT see cap-delayed-1 even though published_at is 10:00Z.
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

	// Edition 1 (2026-12-21T12:00:00Z) sees cap-d1-a, cap-delayed-1 (once!), cap-d2-a, and counts 1 redelivery.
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

func TestFreezePreservesOriginalClockAndScopeInOfflineHashes(t *testing.T) {
	base := makeValid7DayIntake(t)
	mBase, canonBase, err := FreezeIntake(base)
	if err != nil {
		t.Fatalf("FreezeIntake(base) failed: %v", err)
	}

	// Preserve original RFC3339 offset clock string (same UTC instant 12:00Z, written as 07:00-05:00).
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
	_ = canonBase

	// Changing Scope must change InputSHA256, CutSHA256, NewVisibleCaptureDigests, and ManifestSHA256.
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
		{
			name: "missing_scope",
			mutate: func(s *IntakeStream) {
				s.Scope.ComputerID = ""
			},
		},
		{
			name: "published_at_never_replaces_missing_available_at",
			mutate: func(s *IntakeStream) {
				s.Arrivals[0].PublishedAt = "2026-12-20T01:00:00Z"
				s.Arrivals[0].AvailableAt = ""
			},
		},
		{
			name: "published_at_never_replaces_missing_arrived_at",
			mutate: func(s *IntakeStream) {
				s.Arrivals[0].PublishedAt = "2026-12-20T01:00:00Z"
				s.Arrivals[0].ArrivedAt = ""
			},
		},
		{
			name: "malformed_published_at_fails_closed",
			mutate: func(s *IntakeStream) {
				s.Arrivals[0].PublishedAt = "2026-12-20 01:00:00"
			},
		},
		{
			name: "unverified_evidence_flag_refused",
			mutate: func(s *IntakeStream) {
				s.Arrivals[0].EvidenceVerified = false
			},
		},
		{
			name: "unverified_label_refused",
			mutate: func(s *IntakeStream) {
				s.Arrivals[0].Labels = []string{"unverified"}
			},
		},
		{
			name: "not_attributed_refused_in_holdout",
			mutate: func(s *IntakeStream) {
				s.Arrivals[0].AttributionStatus = "not_attributed"
			},
		},
		{
			name: "malformed_source_status_refused_in_holdout",
			mutate: func(s *IntakeStream) {
				s.Arrivals[0].SourceStatus = "malformed"
			},
		},
		{
			name: "file_url_refused",
			mutate: func(s *IntakeStream) {
				s.Arrivals[0].URL = "file:///var/lib/private/doc.txt"
			},
		},
		{
			name: "credentialed_url_refused",
			mutate: func(s *IntakeStream) {
				s.Arrivals[0].URL = "https://user:secret@alpha.example/story-1"
			},
		},
		{
			name: "short_6_day_window_for_holdout",
			mutate: func(s *IntakeStream) {
				s.WindowEnd = "2026-12-26T00:00:00Z"
				s.Arrivals = s.Arrivals[:6]
				s.Editions = s.Editions[:6]
			},
		},
		{
			name: "missing_day_gap_in_7d_holdout",
			mutate: func(s *IntakeStream) {
				// Remove day 4 arrival and edition so day 4 has zero coverage.
				s.Arrivals = append(s.Arrivals[:3], s.Arrivals[4:]...)
				s.Editions = append(s.Editions[:3], s.Editions[4:]...)
			},
		},
		{
			name: "out_of_order_arrivals",
			mutate: func(s *IntakeStream) {
				s.Arrivals[1], s.Arrivals[2] = s.Arrivals[2], s.Arrivals[1]
			},
		},
		{
			name: "naive_timestamp_without_timezone",
			mutate: func(s *IntakeStream) {
				s.Arrivals[0].ArrivedAt = "2026-12-20T02:00:00"
			},
		},
		{
			name: "duplicate_delivery_id",
			mutate: func(s *IntakeStream) {
				dup := s.Arrivals[0]
				dup.ArrivedAt = s.Arrivals[0].ArrivedAt
				s.Arrivals = append([]ArrivalRecord{s.Arrivals[0], dup}, s.Arrivals[1:]...)
			},
		},
		{
			name: "conflicting_redelivery_content",
			mutate: func(s *IntakeStream) {
				bad := s.Arrivals[0]
				bad.DeliveryID = "del-conflict"
				bad.Title = "Altered headline"
				s.Arrivals = append([]ArrivalRecord{s.Arrivals[0], bad}, s.Arrivals[1:]...)
			},
		},
		{
			name: "missing_provenance_publisher",
			mutate: func(s *IntakeStream) {
				s.Arrivals[0].PublisherKey = ""
			},
		},
		{
			name: "nil_labels_fail_closed",
			mutate: func(s *IntakeStream) {
				s.Arrivals[0].Labels = nil
			},
		},
		{
			name: "owner_private_label_refused",
			mutate: func(s *IntakeStream) {
				s.Arrivals[0].Labels = []string{"owner_private"}
			},
		},
		{
			name: "unknown_search_provenance_refused",
			mutate: func(s *IntakeStream) {
				s.Arrivals[0].SearchProvenanceKnown = false
			},
		},
		{
			name: "missing_baseline_sha_in_holdout",
			mutate: func(s *IntakeStream) {
				s.BaselineSHA = ""
			},
		},
		{
			name: "missing_judge_versions_in_holdout",
			mutate: func(s *IntakeStream) {
				s.JudgeVersions = nil
			},
		},
		{
			name: "missing_model_versions_in_holdout",
			mutate: func(s *IntakeStream) {
				s.ModelVersions = map[string]string{}
			},
		},
		{
			name: "missing_cost_schedule_in_holdout",
			mutate: func(s *IntakeStream) {
				s.CostSchedule.Entries = nil
			},
		},
		{
			name: "non_increasing_edition_clocks",
			mutate: func(s *IntakeStream) {
				s.Editions[2].Clock = s.Editions[1].Clock
			},
		},
		{
			name: "edition_outside_window",
			mutate: func(s *IntakeStream) {
				s.Editions[6].Clock = "2026-12-27T00:00:01Z"
			},
		},
		{
			name: "arrival_before_window_start",
			mutate: func(s *IntakeStream) {
				s.Arrivals[0].ArrivedAt = "2026-12-19T23:59:59Z"
			},
		},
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

	// Tampered intake bytes or manifest hash must be refused.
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
	if err := CertifyHoldoutManifest(badM); err == nil {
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
	// Must NEVER certify a development fixture as a 7-day holdout!
	if err := CertifyHoldoutManifest(manifest); err == nil {
		t.Fatal("CertifyHoldoutManifest accepted development fixture")
	}

	// Verify exact capture counts matching bbdb07118 reference: 5, 8, 10, 11.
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
