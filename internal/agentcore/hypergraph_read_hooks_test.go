package agentcore

// Failure list: cache misses loading Store B, ungranted or mixed requests,
// private data or labels, unsettled global entries, lost settlement or lineage,
// stale global concepts, map-order ties and oversized or invalid JSON.

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	wm "github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

func TestHypergraphReadHooks(t *testing.T) {
	rt, o, c := eventRuntime(t, &eventJudge{})
	ctx := wmKernelContext(t.Context())
	s := rt.store.WorldMachine(o, c)
	exec := toolregistry.ExecutionContext{OwnerID: o, ComputerID: c}
	read := func(role, req string) (json.RawMessage, error) {
		return rt.deskEgressRead(ctx, role, exec, yaegikernel.ActionReadDeskCast, json.RawMessage(req))
	}
	get := func(name, id string, n int) string {
		t.Helper()
		req, _ := json.Marshal(yaegikernel.ReadDeskCastPayload{Factor: name, EntityID: id, RevisionRef: fmt.Sprint(n)})
		raw, err := read("research", string(req))
		if err != nil || !json.Valid(raw) || len(raw) > deskCastMaxResponseBytes || strings.Contains(string(raw), "owner_private:") {
			t.Fatal(err, string(raw))
		}
		if labels, ok := egressReadLabels(yaegikernel.ActionReadDeskCast, req, raw); !ok || !labels.Has(types.LabelWorldUntrusted) || len(labels.Strings()) != 1 {
			t.Fatal(labels)
		}
		return string(raw)
	}
	for _, name := range []string{"ClaimLedger", "ConceptHistory"} {
		req := `{"factor":"` + name + `","revision_ref":"5"}`
		for _, role := range []string{"engineering", "capture"} {
			if _, err := read(role, req); err == nil {
				t.Fatal(role)
			}
		}
		for _, bad := range []string{req + req, `{"factor":"` + name + `","entity_id":"owner_private:mail","revision_ref":"1"}`, `{"factor":"` + name + `","desk_id":"x","revision_ref":"1"}`} {
			if _, err := read("management", bad); err == nil {
				t.Fatal(bad)
			}
		}
		if raw := get(name, "", 1); !strings.Contains(raw, `"warm":false`) {
			t.Fatal(raw)
		}
	}
	if _, release, ok := s.TryAcquireSharedSnapshot(); ok {
		release()
		t.Fatal("cold read loaded snapshot")
	}
	at := time.Now().UTC().Add(-time.Hour)
	for _, id := range []string{"speaker", "subject", "other"} {
		if err := s.PutEntity(ctx, wm.Entity{ID: id, Kind: wm.EntityOrg, CreatedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Arrive(ctx, wm.Source{ID: "a", ArrivedAt: at, BodyRef: "ref:a", OriginPublisher: "news.example"}); err != nil {
		t.Fatal(err)
	}
	var concepts []types.OntologyConcept
	for i := range 28 {
		id := fmt.Sprintf("c%02d", i)
		concepts = append(concepts, types.OntologyConcept{ConceptID: id, Slug: id, Label: "Energy", ParentSlug: "markets", SupersedesConceptID: "prior", Kind: "subbeat", State: "candidate", ProposedByDesk: "capture", CreatedAt: at, UpdatedAt: at, EvidenceRefs: []string{"metric:1"}, Definition: types.OntologyDefinition{Description: "Energy markets", Question: "Energy?", Threshold: .8}, ShadowStats: &types.OntologyShadowStats{ShadowSamples: 20, BrierDelta: .2, LastEvaluatedAt: at}})
		speaker := "speaker"
		if i == 27 {
			speaker = "other"
		}
		ev, err := wm.RecordAttributedClaim(ctx, s, wm.AttributedClaimInput{SpeakerEntityID: speaker, SubjectEntityIDs: []string{"subject"}, SourceCaptureIDs: []string{"a"}, Statement: id, DomainTag: "policy", StatedAt: at})
		if err != nil {
			t.Fatal(err)
		}
		if i < 2 {
			if _, err := wm.SettleAttributedClaim(ctx, s, wm.ClaimSettlementInput{ClaimID: ev.Envelope.ID, Outcome: "confirmed", ObservedAt: at.Add(time.Duration(i) * time.Minute), EvidenceCaptureIDs: []string{"a"}, Rationale: "verified"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := wm.RecordOntologyConcepts(ctx, s, concepts); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"active", "retired"} {
		concepts[0].State = state
		if _, err := wm.RecordOntologyConcepts(ctx, s, concepts[:1]); err != nil {
			t.Fatal(err)
		}
	}
	_, release, err := s.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if raw := get("ClaimLedger", "missing", 1); !strings.Contains(raw, `"claims":[]`) {
		t.Fatal(raw)
	}
	if raw := get("ConceptHistory", "missing", 1); !strings.Contains(raw, `"concepts":[]`) {
		t.Fatal(raw)
	}
	private, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"speaker", "capture"} {
		private.Entities[id] = wm.Entity{ID: id, Metadata: map[string]string{"owner_private": "true"}}
	}
	if len(claimLedger(private, "", 25, time.Now())) != 0 || len(conceptHistory(private, "c00", 25)) != 0 || len(conceptHistory(private, "", 25)) != 0 {
		t.Fatal("private speaker or proposer visible")
	}
	for n, want := range map[int]int{-1: 10, 0: 10, 3: 3, 99: 25} {
		claims := get("ClaimLedger", "speaker", n)
		if strings.Count(claims, `"statement"`) != want || strings.Contains(claims, `"statement":"c27"`) || claims != get("ClaimLedger", "speaker", n) || !strings.Contains(claims, `"sample_size":2`) {
			t.Fatal(claims)
		}
		rows := get("ConceptHistory", "", n)
		if strings.Count(rows, `"concept_id"`) != want || strings.Contains(rows, "c00") || !strings.Contains(rows, "c01") || rows != get("ConceptHistory", "", n) {
			t.Fatal(rows)
		}
	}
	if raw := get("ClaimLedger", "", 25); strings.Count(raw, `"statement"`) != 2 || !strings.Contains(raw, `"outcome":"confirmed"`) || strings.Index(raw, `"statement":"c01"`) > strings.Index(raw, `"statement":"c00"`) {
		t.Fatal(raw)
	}
	history := get("ConceptHistory", "c00", 5)
	for _, v := range []string{`"evidence_count":1`, `"brier_delta":0.2`, `"parent_slug":"markets"`, `"supersedes_concept_id":"prior"`, "candidate", "active", "retired"} {
		if !strings.Contains(history, v) {
			t.Fatal(history)
		}
	}
	if raw := get("ConceptHistory", "c00", 1); !strings.Contains(raw, "retired") || strings.Contains(raw, "candidate") {
		t.Fatal(raw)
	}
}

func TestHypergraphByteAndPrivacyBounds(t *testing.T) {
	for _, key := range []string{"claims", "concepts"} {
		values := make([]string, 25)
		for i := range values {
			values[i] = strings.Repeat("<", 1024)
		}
		raw, err := boundedHypergraphJSON(map[string]any{"warm": true}, key, values)
		var out map[string]json.RawMessage
		var rows []string
		if err != nil || len(raw) > deskCastMaxResponseBytes || json.Unmarshal(raw, &out) != nil || json.Unmarshal(out[key], &rows) != nil || len(rows) == 0 || len(rows) >= 25 || rows[len(rows)-1] != values[0] {
			t.Fatal(key, err, len(raw), len(rows))
		}
		if raw, err := boundedHypergraphJSON(map[string]any{}, key, []string{"Owner_Private:mail"}); err == nil || raw != nil {
			t.Fatal(key, "private metadata")
		}
	}
}
