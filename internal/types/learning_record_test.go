package types

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLearningRecordTelemetryJSONRoundTripAndLegacyCompat(t *testing.T) {
	rec := LearningRecord{
		Version:      LearningVersion,
		DecisionID:   "route:abc",
		Stroke:       LearningStrokeForecast,
		Desk:         "capture_desk",
		SubjectRef:   "event:e1",
		Action:       "open",
		SourceID:     "src-wire",
		LeadSeconds:  42.5,
		OriginRank:   2,
		Provider:     "opencode-go",
		Model:        "deepseek-v4.1-flash",
		InputTokens:  1200,
		CachedTokens: 600,
		CallMs:       321,
		Forecast:     &LearningForecast{Action: "open", Probability: 0.7},
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		`"source_id":"src-wire"`, `"lead_seconds":42.5`, `"origin_rank":2`,
		`"provider":"opencode-go"`, `"model":"deepseek-v4.1-flash"`,
		`"input_tokens":1200`, `"cached_tokens":600`, `"call_ms":321`,
	} {
		if !strings.Contains(string(raw), key) {
			t.Fatalf("marshaled telemetry lacks %s: %s", key, raw)
		}
	}
	var got LearningRecord
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.SourceID != rec.SourceID || got.LeadSeconds != rec.LeadSeconds || got.OriginRank != rec.OriginRank ||
		got.Provider != rec.Provider || got.Model != rec.Model || got.InputTokens != rec.InputTokens ||
		got.CachedTokens != rec.CachedTokens || got.CallMs != rec.CallMs {
		t.Fatalf("telemetry round trip = %+v, want %+v", got, rec)
	}
	if got.Forecast == nil || got.Forecast.Probability != 0.7 || got.DecisionID != rec.DecisionID {
		t.Fatalf("core record round trip = %+v", got)
	}

	// Legacy-only JSON has no telemetry keys and still decodes cleanly.
	legacy := `{"version":1,"decision_id":"route:old","stroke":"forecast","desk":"capture_desk","action":"park","forecast":{"action":"park","probability":0.4}}`
	var old LearningRecord
	if err := json.Unmarshal([]byte(legacy), &old); err != nil {
		t.Fatal(err)
	}
	if old.DecisionID != "route:old" || old.Forecast == nil || old.Forecast.Probability != 0.4 {
		t.Fatalf("legacy decode = %+v", old)
	}
	if old.SourceID != "" || old.LeadSeconds != 0 || old.OriginRank != 0 || old.Provider != "" ||
		old.Model != "" || old.InputTokens != 0 || old.CachedTokens != 0 || old.CallMs != 0 {
		t.Fatalf("legacy record picked up telemetry: %+v", old)
	}
	legacyRaw, err := json.Marshal(LearningRecord{Version: LearningVersion, DecisionID: "route:plain", Stroke: LearningStrokeOutcome})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"source_id", "lead_seconds", "origin_rank", "provider", "model", "input_tokens", "cached_tokens", "call_ms"} {
		if strings.Contains(string(legacyRaw), `"`+key+`"`) {
			t.Fatalf("empty telemetry field %s was not omitted: %s", key, legacyRaw)
		}
	}
}
