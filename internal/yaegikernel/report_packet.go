package yaegikernel

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"github.com/yusefmosiah/go-choir/internal/coagentpacket"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// reportPacketShape is the minimal well-formed packet, returned with every
// refusal so the desk can correct the packet in its next cell.
const reportPacketShape = `packet shape: {"kind":"evidence_update","summary":"...",` +
	`"claims":[{"text":"...","source_ids":["s1"]}],` +
	`"sources":[{"source_id":"s1","kind":"web_source","target":{"uri":"https://...","title":"..."},` +
	`"selectors":[{"kind":"text_quote","quote":"..."}],"excerpt":"..."}],"questions":["..."]}`

const subbeatRecommendationShape = `subbeat final packet fields: top-level "work_disposition":"completed", ` +
	`"recommendation":{"schema_version":"choir.research_subbeat_recommendation.v1","assignment_id":"...","subbeat":"...",` +
	`"action":"new","title":"...","main_point":"...","summary":"...",` +
	`"three_cast":{"schema_version":"choir.three_cast.v1","pastcast":{"summary":"..."},"nowcast":{"summary":"..."},` +
	`"forecast_summary":"...","forecast":[{"claim_id":"f1","claim":"...","horizon_hours":24,"probability":0.7}]}}`

const (
	packetStart       = `{"kind":"evidence_update","summary":"Port update","work_disposition":"completed",`
	prediction        = `[{"claim":"Port stays open","horizon_hours":24,"probability":0.7,"settlement_rule":"Check port bulletin","falsifier":"Closure notice"}]`
	castFields        = `"pastcast":{"summary":"Closed"},"nowcast":{"summary":"Open"},"forecast":` + prediction
	newsCast          = `"three_cast":{"schema_version":"choir.three_cast.v1",` + castFields + `}`
	pinFields         = `"publication_id":"p1","version_number":1,"revision_id":"r1","rank":1,"prominence":0.8`
	beatDecisionShape = packetStart + `"beat_decision":{"schema_version":"choir.beat_decision.v1","beat_slug":"trade","ordered_entries":[{` + pinFields + `}],` +
		`"nominations":[{"publication_id":"p1","significance":"Trade","uncertainty":"Weather","falsifier":"Storm","predictions":` + prediction + `}],"withdrawals":[],` + newsCast + `}}`
	frontDecisionShape = packetStart + `"front_decision":{"schema_version":"choir.front_decision.v1","edition_id":"edition-1","predecessor_edition_id":"","nomination_refs":["report-1"],` +
		`"entries":[{` + pinFields + `,"beat_slug":"trade","lead":true}],"omissions":[],"forecasts":` + prediction + `,` + newsCast + `}}`
	captureLearningShape = `{"kind":"evidence_update","summary":"Routing update","work_disposition":"completed","capture_learning_update":{"schema_version":"choir.capture_learning_update.v1",` +
		`"metrics":{"samples":10,"false_splits":1,"false_merges":0,"quiet_attach_misses":0,"subbeat_misroutes":0,"jev_brier":0.1},"threshold_deltas":[{"target":"split","threshold":0.6}],` +
		`"three_cast":{"schema_version":"choir.three_cast.v1","desk_id":"capture:capture","scale":"capture","revision_ref":"assignment-1","cutoff_at":"2026-12-30T12:00:00Z",` +
		`"pastcast":{"summary":"Frequent splits"},"nowcast":{"summary":"One split"},"forecast":[{"claim":"Split rate falls","horizon_hours":24,"probability":0.7,"settlement_rule":"Compare next sample","falsifier":"Rate unchanged or higher"}]}}}`
)

// DecisionPacketExample keeps the prompt and the refusal on the same wire contract.
func DecisionPacketExample(key string) string {
	switch key {
	case "working_cast":
		return packetStart + `"working_cast":{"schema_version":"choir.working_cast.v1","prior_belief_ref":"report-1",` + newsCast + `}}`
	case "beat_decision":
		return beatDecisionShape
	case "front_decision":
		return frontDecisionShape
	case "capture_learning_update":
		return captureLearningShape
	}
	return ""
}

func reportPacketHint(packetJSON string) string {
	var fields map[string]json.RawMessage
	err := json.Unmarshal([]byte(packetJSON), &fields)
	for _, key := range []string{"working_cast", "beat_decision", "front_decision", "capture_learning_update", "recommendation"} {
		if fields[key] != nil || err != nil && strings.Contains(packetJSON, `"`+key+`"`) {
			if key == "recommendation" {
				return reportPacketShape + "; " + subbeatRecommendationShape
			}
			return "packet shape: " + DecisionPacketExample(key)
		}
	}
	return reportPacketShape
}

func defaultDecisionSchemas(version *string, schema string, cast *types.ThreeCast) {
	if strings.TrimSpace(*version) == "" {
		*version = schema
	}
	if cast != nil && strings.TrimSpace(cast.SchemaVersion) == "" {
		cast.SchemaVersion = types.ThreeCastSchemaV1
	}
}

// checkReportPacket validates a ReportPacket body at the call with the same
// contract the reducer applies at commit (coagentpacket), and defaults
// schema_version. A malformed packet fails in the cell that wrote it instead
// of after it (docs/archive/problems/research-report-packets-rejected-by-schema-2026-10-09.md).
func checkReportPacket(packetJSON string) (string, error) {
	// CaptureLearningUpdate.UnmarshalJSON validates immediately. Decode its
	// fields strictly here so absent schemas can be supplied before Validate.
	type captureWire types.CaptureLearningUpdate
	var wire struct {
		types.SourcePacket
		Capture *captureWire `json:"capture_learning_update"`
	}
	decoder := json.NewDecoder(strings.NewReader(packetJSON))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return "", fmt.Errorf("choir: ReportPacket: %v; %s", err, reportPacketHint(packetJSON))
	}
	if decoder.More() {
		return "", fmt.Errorf("choir: ReportPacket: trailing data after the packet; %s", reportPacketHint(packetJSON))
	}
	packet := wire.SourcePacket
	packet.CaptureLearningUpdate = (*types.CaptureLearningUpdate)(wire.Capture)
	if strings.TrimSpace(packet.SchemaVersion) == "" {
		packet.SchemaVersion = types.CoagentSourcePacketSchemaV1
	}
	if d := packet.Recommendation; d != nil {
		defaultDecisionSchemas(&d.SchemaVersion, types.ResearchSubbeatRecommendationSchemaV1, d.ThreeCast)
	}
	if d := packet.BeatDecision; d != nil {
		defaultDecisionSchemas(&d.SchemaVersion, types.BeatDecisionSchemaV1, &d.ThreeCast)
	}
	if d := packet.FrontDecision; d != nil {
		defaultDecisionSchemas(&d.SchemaVersion, types.FrontDecisionSchemaV1, &d.ThreeCast)
	}
	if d := packet.CaptureLearningUpdate; d != nil {
		defaultDecisionSchemas(&d.SchemaVersion, types.CaptureLearningUpdateSchemaV1, &d.ThreeCast)
	}
	if err := coagentpacket.ValidateReportPacket(coagentpacket.Normalize(packet)); err != nil {
		return "", fmt.Errorf("choir: ReportPacket: %v; %s", err, reportPacketHint(packetJSON))
	}
	raw, err := json.Marshal(packet)
	if err != nil {
		return "", fmt.Errorf("choir: ReportPacket: encode packet: %w", err)
	}
	return string(raw), nil
}

// liftPacketAliases reads two claim fields a desk keeps sending as what they
// mean, so the packet is not refused whole for them (docs/problems/texture-
// story-ask-path-writes-no-fast-v1-and-research-delivers-once-2026-11-16.md:
// two refusals, "source_refs" then "status", cost a minute before the first
// packet):
//
//   - claims[].source_refs is claims[].source_ids, when the claim names no
//     source_ids;
//   - claims[].status ("Give each claim one status", the research prompt says)
//     is kept in the claim's text as a leading "(status) ", where Texture
//     reads it, since a claim has no field for it.
//
// Nothing else is accepted: every other unknown field is still refused by the
// strict decode, so a typo (claim for text) never drops data silently and a
// field a stranger invents never reaches the reducer. A source_refs that names
// no source of the packet is still refused by the contract's source check.
func liftPacketAliases(packetJSON string) string {
	dec := json.NewDecoder(strings.NewReader(packetJSON))
	dec.UseNumber()
	var packet map[string]any
	if err := dec.Decode(&packet); err != nil || dec.More() {
		return packetJSON // the strict decode names the problem
	}
	claims, _ := packet["claims"].([]any)
	changed := false
	for _, c := range claims {
		claim, ok := c.(map[string]any)
		if !ok {
			continue
		}
		if refs, has := claim["source_refs"]; has {
			if _, own := claim["source_ids"]; !own {
				claim["source_ids"] = refs
				delete(claim, "source_refs")
				changed = true
			}
		}
		if status, has := claim["status"]; has {
			label, _ := status.(string)
			label = strings.TrimSpace(label)
			text, _ := claim["text"].(string)
			if label != "" && text != "" && len([]rune(label)) <= 40 && !strings.ContainsFunc(label, unicode.IsControl) {
				claim["text"] = "(" + label + ") " + text
				delete(claim, "status")
				changed = true
			}
		}
	}
	if !changed {
		return packetJSON
	}
	raw, err := json.Marshal(packet)
	if err != nil {
		return packetJSON
	}
	return string(raw)
}
