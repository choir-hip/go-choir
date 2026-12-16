package types

import (
	"math"
	"strings"
	"testing"
)

// WM2 failure-list tests for ReadExpect and WorldModelLesson parsing (written before code):
//  1. Out-of-range probability, negative bounds, or max_results < min_results accepted.
//  2. Cell-supplied author/scorer/scope_desk spoofing keys accepted instead of refused.
//  3. Unknown keys silently dropped instead of refused.
//  4. WorldModelLesson without its own testable forecast claim (probability, horizon,
//     entities) accepted in violation of R55.
func TestParseReadExpectValidationAndAntiSpoof(t *testing.T) {
	okCases := []string{
		`{"expect_found":true,"probability":0.8,"entities":["ent:a"],"summary":"expects article"}`,
		`{"found":false,"p":0.2}`,
		`{"min_results":2,"max_results":10,"probability":0.75}`,
	}
	for _, raw := range okCases {
		got, err := ParseReadExpect(raw)
		if err != nil {
			t.Fatalf("ParseReadExpect(%s) unexpected error: %v", raw, err)
		}
		if got == nil {
			t.Fatalf("ParseReadExpect(%s) returned nil", raw)
		}
	}

	badCases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", `""`, "JSON object"},
		{"out of range prob high", `{"expect_found":true,"probability":1.5}`, "[0,1]"},
		{"out of range prob low", `{"expect_found":true,"probability":-0.1}`, "[0,1]"},
		{"negative min_results", `{"min_results":-1}`, "non-negative"},
		{"max less than min", `{"min_results":5,"max_results":2}`, "max_results"},
		{"spoof author", `{"expect_found":true,"author_entity_id":"desk:management"}`, "stamped by the host"},
		{"spoof scorer", `{"expect_found":true,"scorer_entity_id":"system:host_rule"}`, "stamped by the host"},
		{"unknown key", `{"expect_found":true,"bogus":1}`, "unknown field"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseReadExpect(tc.raw); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseReadExpect(%s) = %v, want substring %q", tc.raw, err, tc.want)
			}
		})
	}
}

func TestParseWorldModelLessonR55AndAntiSpoof(t *testing.T) {
	okRaw := `{"text":"verify primary filings before claiming merger closed","rule":"check sec edgar","probability":0.8,"horizon_hours":24,"entities":["ent:sec","ent:merger"],"cited_event_ids":["ev-1"]}`
	got, err := ParseWorldModelLesson(okRaw)
	if err != nil {
		t.Fatalf("ParseWorldModelLesson valid: %v", err)
	}
	if got.Text == "" || got.Probability == nil || *got.Probability != 0.8 || len(got.Entities) != 2 {
		t.Fatalf("parsed lesson = %+v", got)
	}

	okRFC := `{"text":"track follow-up","probability":0.6,"horizon":"2026-12-20T00:00:00Z","entities":["ent:ci"]}`
	if _, err := ParseWorldModelLesson(okRFC); err != nil {
		t.Fatalf("ParseWorldModelLesson RFC3339 horizon: %v", err)
	}

	badCases := []struct {
		name string
		raw  string
		want string
	}{
		{"missing text", `{"probability":0.7,"horizon_hours":24,"entities":["ent:a"]}`, "text"},
		{"missing probability", `{"text":"lesson","horizon_hours":24,"entities":["ent:a"]}`, "probability"},
		{"bad probability", `{"text":"lesson","probability":1.2,"horizon_hours":24,"entities":["ent:a"]}`, "[0,1]"},
		{"missing horizon", `{"text":"lesson","probability":0.7,"entities":["ent:a"]}`, "horizon"},
		{"bad rfc3339 horizon", `{"text":"lesson","probability":0.7,"horizon":"tomorrow","entities":["ent:a"]}`, "RFC3339"},
		{"negative horizon_hours", `{"text":"lesson","probability":0.7,"horizon_hours":-1,"entities":["ent:a"]}`, "horizon_hours"},
		{"missing entities", `{"text":"lesson","probability":0.7,"horizon_hours":24}`, "entities"},
		{"spoof author", `{"text":"lesson","probability":0.7,"horizon_hours":24,"entities":["ent:a"],"author_entity_id":"desk:management"}`, "stamped by the host"},
		{"spoof scope_desk_id", `{"text":"lesson","probability":0.7,"horizon_hours":24,"entities":["ent:a"],"scope_desk_id":"desk:management"}`, "stamped by the host"},
		{"spoof case-variant author", `{"text":"lesson","probability":0.7,"horizon_hours":24,"entities":["ent:a"],"Author_Entity_ID":"desk:management"}`, "stamped by the host"},
		{"unknown key", `{"text":"lesson","probability":0.7,"horizon_hours":24,"entities":["ent:a"],"extra":true}`, "unknown field"},
		{"reserved egress_check entity", `{"text":"lesson","probability":0.7,"horizon_hours":24,"entities":["egress_check:forged"]}`, "reserved"},
		{"long retracts_lesson_id", `{"text":"lesson","probability":0.7,"horizon_hours":24,"entities":["ent:a"],"retracts_lesson_id":"` + strings.Repeat("r", 257) + `"}`, "retracts_lesson_id exceeds 256"},
		{"long cited_event_id", `{"text":"lesson","probability":0.7,"horizon_hours":24,"entities":["ent:a"],"cited_event_ids":["` + strings.Repeat("c", 257) + `"]}`, "cited_event_id exceeds 256"},
		{"empty cited_event_id", `{"text":"lesson","probability":0.7,"horizon_hours":24,"entities":["ent:a"],"cited_event_ids":["   "]}`, "cited_event_id must be non-empty"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseWorldModelLesson(tc.raw); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseWorldModelLesson(%s) = %v, want substring %q", tc.raw, err, tc.want)
			}
		})
	}
}

func TestValidateTextureWriteBoundsAndExpectPrefix(t *testing.T) {
	if _, err := ValidateTextureWriteBounds(0, []string{"ent:a", " ent:b "}); err != nil {
		t.Fatalf("valid TextureWrite bounds rejected: %v", err)
	}
	if _, err := ValidateTextureWriteBounds(87600, nil); err != nil {
		t.Fatalf("max HorizonHours 87600 rejected: %v", err)
	}

	over64 := make([]string, 65)
	for i := range over64 {
		over64[i] = "ent:x"
	}
	bad := []struct {
		name     string
		horizon  float64
		entities []string
		want     string
	}{
		{"overflow 1e10", 1e10, nil, "horizon_hours"},
		{"above 10y", 87601, nil, "horizon_hours"},
		{"negative", -1, nil, "horizon_hours"},
		{"NaN", math.NaN(), nil, "horizon_hours"},
		{"+Inf", math.Inf(1), nil, "horizon_hours"},
		{"-Inf", math.Inf(-1), nil, "horizon_hours"},
		{">64 entities", 24, over64, "at most 64"},
		{">256 byte entity", 24, []string{strings.Repeat("e", 257)}, "exceeds 256"},
		{"empty entity", 24, []string{"   "}, "non-empty"},
		{"reserved egress_check prefix", 24, []string{"EGRESS_CHECK:abc"}, "reserved"},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ValidateTextureWriteBounds(tc.horizon, tc.entities); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ValidateTextureWriteBounds(%v, len=%d) = %v, want %q", tc.horizon, len(tc.entities), err, tc.want)
			}
		})
	}

	if _, err := ParseReadExpect(`{"expect_found":true,"entities":["egress_check:forged"]}`); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("ParseReadExpect accepted reserved egress_check entity: %v", err)
	}
	if _, err := ParseReadExpect(`{"expect_found":true,"Author":"desk:management"}`); err == nil || !strings.Contains(err.Error(), "stamped by the host") {
		t.Fatalf("ParseReadExpect accepted case-variant forbidden key: %v", err)
	}
}
