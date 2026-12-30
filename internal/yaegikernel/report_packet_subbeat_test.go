package yaegikernel

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/types"
)

func TestCheckReportPacketSubbeatShorthandAndHint(t *testing.T) {
	// String shorthand for pastcast/nowcast + omitted nested schema_versions should normalize cleanly.
	raw := `{
		"kind": "evidence_update",
		"work_disposition": "completed",
		"summary": "Two independent sources confirm the policy shift.",
		"claims": [{"text": "Policy updated today.", "source_ids": ["s1"]}],
		"sources": [{"source_id": "s1", "kind": "web_source", "target": {"uri": "https://example.org/a", "title": "Official release"}, "selectors": [{"kind": "text_quote", "quote": "policy updated"}], "excerpt": "policy updated"}],
		"recommendation": {
			"assignment_id": "asgn-1",
			"subbeat": "news",
			"action": "new",
			"title": "Policy shift confirmed",
			"main_point": "Official release confirms the policy change.",
			"summary": "Ready for Texture.",
			"three_cast": {
				"pastcast": "Initial draft was circulated yesterday.",
				"nowcast": "Two outlets now confirm adoption.",
				"forecast_summary": "Guidance expected within 24h.",
				"forecast": [{"claim_id": "f1", "claim": "Agency posts FAQ within 24h", "horizon_hours": 24, "probability": 0.72}]
			}
		}
	}`
	normalized, err := checkReportPacket(raw)
	if err != nil {
		t.Fatalf("checkReportPacket refused string-shorthand subbeat packet: %v", err)
	}
	var got types.SourcePacket
	if err := json.Unmarshal([]byte(normalized), &got); err != nil {
		t.Fatalf("unmarshal normalized packet: %v", err)
	}
	if got.Recommendation == nil || got.Recommendation.SchemaVersion != types.ResearchSubbeatRecommendationSchemaV1 {
		t.Fatalf("recommendation schema_version = %+v", got.Recommendation)
	}
	if got.Recommendation.ThreeCast == nil || got.Recommendation.ThreeCast.SchemaVersion != types.ThreeCastSchemaV1 {
		t.Fatalf("three_cast schema_version = %+v", got.Recommendation.ThreeCast)
	}
	if got.Recommendation.ThreeCast.Pastcast == nil || got.Recommendation.ThreeCast.Pastcast.Summary != "Initial draft was circulated yesterday." {
		t.Fatalf("pastcast = %+v", got.Recommendation.ThreeCast.Pastcast)
	}

	// Malformed recommendation packet must return the subbeat recommendation shape hint.
	_, err = checkReportPacket(`{"kind":"evidence_update","summary":"x","recommendation":{"action":"bogus"}}`)
	if err == nil {
		t.Fatal("expected refusal on bogus recommendation action")
	}
	if !strings.Contains(err.Error(), "choir.research_subbeat_recommendation.v1") || !strings.Contains(err.Error(), `"work_disposition":"completed"`) {
		t.Fatalf("refusal missing subbeat recommendation hint: %v", err)
	}

	// Explicit wrong non-empty schema_version must still be rejected (not silently overwritten).
	if _, err := checkReportPacket(`{
		"kind":"evidence_update","work_disposition":"completed","summary":"x",
		"claims":[{"text":"c","source_ids":["s1"]}],
		"sources":[{"source_id":"s1","kind":"web_source","target":{"uri":"https://example.org/a","title":"t"},"selectors":[{"kind":"text_quote","quote":"q"}],"excerpt":"q"}],
		"recommendation":{"schema_version":"wrong.v99","assignment_id":"a","subbeat":"news","action":"hold","summary":"hold"}
	}`); err == nil {
		t.Fatal("expected refusal for wrong non-empty recommendation.schema_version")
	}
	if _, err := checkReportPacket(`{
		"kind":"evidence_update","work_disposition":"completed","summary":"x",
		"claims":[{"text":"c","source_ids":["s1"]}],
		"sources":[{"source_id":"s1","kind":"web_source","target":{"uri":"https://example.org/a","title":"t"},"selectors":[{"kind":"text_quote","quote":"q"}],"excerpt":"q"}],
		"recommendation":{"assignment_id":"a","subbeat":"news","action":"hold","summary":"hold","three_cast":{"schema_version":"wrong.v99","nowcast":"x"}}
	}`); err == nil {
		t.Fatal("expected refusal for wrong non-empty three_cast.schema_version")
	}
}

func TestWriteThreeCastDefaultsSchemaAndAcceptsStringFactor(t *testing.T) {
	scope, hooks := textureTurnScope(t)
	if _, err := scope.Write("@insert end\nA claim.", "story", `{"three_cast":{"pastcast":"Earlier state","nowcast":"Current state"}}`); err != nil {
		t.Fatalf("Write refused string-shorthand three_cast: %v", err)
	}
	intents := hooks.End()
	var turn TextureTurn
	if len(intents) != 1 || json.Unmarshal([]byte(intents[0].Body), &turn) != nil || turn.Write == nil || turn.Write.ThreeCast == nil {
		t.Fatalf("unexpected staged intents: %+v", intents)
	}
	if turn.Write.ThreeCast.SchemaVersion != types.ThreeCastSchemaV1 {
		t.Fatalf("schema_version = %q, want %q", turn.Write.ThreeCast.SchemaVersion, types.ThreeCastSchemaV1)
	}
	if turn.Write.ThreeCast.Pastcast == nil || turn.Write.ThreeCast.Pastcast.Summary != "Earlier state" {
		t.Fatalf("pastcast = %+v", turn.Write.ThreeCast.Pastcast)
	}
}
