package texturedoc

// Failure list for choir.texture_doc.v4 (Slice V4-1, lock 4.0.0):
//  1. A valid v4 document containing chart, graph, scene, scenario, and claims parses, validates, projects, and round-trips through CheckV4Wire.
//  2. A v2 document refuses chart, graph, and scene blocks.
//  3. Unknown, case-variant, duplicate, and presentation keys are refused inside v4 blocks.
//  4. Non-finite or out-of-range chart/graph/scene numbers (or missing y / override value) are refused.
//  5. Dangling graph edges and directed cycles in dag layout are refused, while cycles in non-dag layouts (e.g., flow) are accepted.
//  6. Scene cues that are out of order, overlapping, out of [0, duration_frames], self-referencing, targeting changed, carrying unknown focus_ids, or applying out-of-range/non-scenario param_overrides are refused.
//  7. Missing derived_from or unused refs inside chart/graph/scene are refused.
//  8. PublicViewV4 hides cues targeting removed claims ledgers or exclusively hidden claim rows, drops empty scenes, and clears graph target_block_id pointers to removed blocks.
//  9. ProjectV4 outputs chart, graph, and scene in deterministic reading order with units, statuses, edges, and spoken_text cues.
// 10. ComputeChanged tracks v4 block and sub-ID additions, rewordings, and retirements; CheckRefsKept refuses dropping derived_from from unchanged v4 blocks.

import (
	"encoding/json"
	"strings"
	"testing"
)

const richV4 = `{
 "schema": "choir.texture_doc.v4",
 "doc": {"type": "doc", "attrs": {"id": "doc-v4"}, "content": [
  {"type": "claims", "id": "c1", "rows": [
    {"id": "c1r1", "claim": "Paper health stayed green.", "refs": [{"source_entity_id": "src_a"}], "verdict": "supported", "as_of": "2026-12-25"},
    {"id": "c1r2", "claim": "Private alert pending review.", "refs": [{"source_entity_id": "src_b"}], "verdict": "partial", "as_of": "2026-12-25"}
   ], "derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b"}]},
  {"type": "scenario", "id": "s1", "caption": "Throughput projection", "as_of": "2026-12-25",
   "params": [
    {"name": "rate", "unit": "rps", "min": 1, "max": 10, "default": 4, "ref": {"source_entity_id": "src_a"}}
   ],
   "outputs": [
    {"name": "daily", "unit": "stories", "expr": {"op": "mul", "args": [{"op": "param", "name": "rate"}, {"op": "num", "value": 24, "assumption": true}]}}
   ], "derived_from": [{"source_entity_id": "src_a"}]},
  {"type": "chart", "id": "ch1", "kind": "line", "x_mode": "date", "caption": "Published stories per day", "x_label": "Date", "y_label": "Stories", "y_unit": "items",
   "series": [
    {"id": "published", "label": "Published", "tone": "primary", "ref": {"source_entity_id": "src_a"}, "points": [
      {"x": "2026-12-23", "y": 12, "label": "Day 1"},
      {"x": "2026-12-24", "y": 18},
      {"x": "2026-12-25", "y": 15, "ref": {"source_entity_id": "src_b"}}
     ]}
   ],
   "annotations": [
    {"id": "ann1", "x": "2026-12-24", "label": "Batch landed", "tone": "ok"}
   ],
   "derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b"}]},
  {"type": "graph", "id": "g1", "layout": "dag", "caption": "Choir pipeline",
   "nodes": [
    {"id": "ingest", "label": "Ingest", "group": "host", "status": "ok", "detail": "Reads sources.", "ref": {"source_entity_id": "src_a"}},
    {"id": "verify", "label": "Verify", "group": "desk", "status": "warn", "target_block_id": "c1"},
    {"id": "publish", "label": "Publish", "group": "host", "status": "ok", "target_block_id": "ch1"}
   ],
   "edges": [
    {"from": "ingest", "to": "verify", "kind": "flows", "label": "captures", "weight": 1.5},
    {"from": "verify", "to": "publish", "kind": "depends"}
   ],
   "derived_from": [{"source_entity_id": "src_a"}]},
  {"type": "scene", "id": "sc1", "caption": "Daily briefing", "fps": 10, "duration_frames": 90,
   "cues": [
    {"id": "cue1", "start_frame": 0, "end_frame": 30, "target_block_id": "g1", "focus_ids": ["ingest", "publish"], "spoken_text": "Ingest feeds publish cleanly.", "refs": [{"source_entity_id": "src_a"}]},
    {"id": "cue2", "start_frame": 30, "end_frame": 60, "target_block_id": "c1", "focus_ids": ["c1r2"], "spoken_text": "Private alert pending review.", "refs": [{"source_entity_id": "src_b"}]},
    {"id": "cue3", "start_frame": 60, "end_frame": 90, "target_block_id": "s1", "focus_ids": ["rate"], "param_overrides": [{"name": "rate", "value": 8}], "spoken_text": "At rate eight throughput doubles."}
   ],
   "derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b"}]},
  {"type": "changed", "id": "chg1", "since": "rev-1", "added": ["ch1", "c1r2", "g1.publish", "sc1.cue2"], "retired": ["old1"], "reworded": ["c1r1"]}
 ]}}`

func mustParseV4(t *testing.T, raw string) DocV4 {
	t.Helper()
	doc, err := ParseV4([]byte(raw))
	if err != nil {
		t.Fatalf("ParseV4: %v", err)
	}
	return doc
}

func v4Refuses(t *testing.T, raw, wantSub string) {
	t.Helper()
	doc, err := ParseV4([]byte(raw))
	if err == nil {
		err = ValidateV4(doc, v2Entities(), "src_a", "src_b", "src_c", "src_d")
	}
	if err == nil {
		t.Fatalf("expected v4 refusal containing %q, got nil", wantSub)
	}
	if wantSub != "" && !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(wantSub)) {
		t.Fatalf("refusal = %v, want substring %q", err, wantSub)
	}
}

func TestV4ValidAndWireRoundTrip(t *testing.T) {
	doc := mustParseV4(t, richV4)
	if err := ValidateV4(doc, v2Entities(), "src_c", "src_d"); err != nil {
		t.Fatalf("ValidateV4: %v", err)
	}
	if err := CheckV4Wire(doc); err != nil {
		t.Fatalf("CheckV4Wire: %v", err)
	}
	if !IsTypedSchema(SchemaV2) || !IsTypedSchema(SchemaV4) || IsTypedSchema(SchemaV1) {
		t.Fatal("IsTypedSchema mismatch")
	}
}

func TestV2RejectsV4Blocks(t *testing.T) {
	for _, kind := range []string{"chart", "graph", "scene"} {
		raw := mutated(t, richV4, func(m map[string]any) {
			m["schema"] = SchemaV2
			kept := []any{}
			for _, b := range content(m) {
				bm := b.(map[string]any)
				if bm["type"] == "claims" || bm["type"] == "scenario" || bm["type"] == kind {
					kept = append(kept, b)
				}
			}
			m["doc"].(map[string]any)["content"] = kept
		})
		doc, err := ParseV2([]byte(raw))
		if err != nil {
			t.Fatalf("%s ParseV2: %v", kind, err)
		}
		err = ValidateV2(doc, v2Entities(), "src_a", "src_b", "src_c", "src_d")
		if err == nil || !strings.Contains(err.Error(), "requires schema") {
			t.Fatalf("%s: expected v2 refusal, got %v", kind, err)
		}
	}
}

func TestV4StrictKeysAndPresentationRefused(t *testing.T) {
	v4Refuses(t, mutated(t, richV4, func(m map[string]any) { block(t, m, "chart")["color"] = "#ff0000" }), "presentation")
	v4Refuses(t, mutated(t, richV4, func(m map[string]any) {
		ch := block(t, m, "chart")
		ch["Caption"] = ch["caption"]
		delete(ch, "caption")
	}), "exact")
	v4Refuses(t, mutated(t, richV4, func(m map[string]any) { block(t, m, "graph")["unknown"] = 1 }), "not part of")
	v4Refuses(t, strings.Replace(richV4, `"caption": "Daily briefing"`, `"caption": "Daily briefing", "caption": "Dup"`, 1), "appears twice")
}

func TestV4ChartValidation(t *testing.T) {
	v4Refuses(t, mutated(t, richV4, func(m map[string]any) { block(t, m, "chart")["kind"] = "pie" }), "kind")
	v4Refuses(t, mutated(t, richV4, func(m map[string]any) { block(t, m, "chart")["derived_from"] = []any{} }), "derived_from")
	v4Refuses(t, mutated(t, richV4, func(m map[string]any) {
		pts := block(t, m, "chart")["series"].([]any)[0].(map[string]any)["points"].([]any)
		delete(pts[0].(map[string]any), "y")
	}), ".y must be a finite number")
	v4Refuses(t, mutated(t, richV4, func(m map[string]any) {
		pts := block(t, m, "chart")["series"].([]any)[0].(map[string]any)["points"].([]any)
		pts[0].(map[string]any)["y"] = 1e15
	}), "finite number")
	v4Refuses(t, mutated(t, richV4, func(m map[string]any) {
		pts := block(t, m, "chart")["series"].([]any)[0].(map[string]any)["points"].([]any)
		pts[0].(map[string]any)["x"] = "not-a-date"
	}), "date")
	v4Refuses(t, mutated(t, richV4, func(m map[string]any) {
		ch := block(t, m, "chart")
		ch["annotations"] = append(ch["annotations"].([]any), map[string]any{"id": "published", "x": "2026-12-24", "label": "Dup", "tone": "ok"})
	}), "already used")
}

func TestV4GraphValidationAndCycles(t *testing.T) {
	v4Refuses(t, mutated(t, richV4, func(m map[string]any) {
		edges := block(t, m, "graph")["edges"].([]any)
		edges[0].(map[string]any)["to"] = "missing"
	}), "does not match any node")
	v4Refuses(t, mutated(t, richV4, func(m map[string]any) {
		g := block(t, m, "graph")
		g["edges"] = append(g["edges"].([]any), map[string]any{"from": "publish", "to": "ingest", "kind": "flows"})
	}), "cycle")
	// Cycle is allowed on flow layout.
	flowCycle := mutated(t, richV4, func(m map[string]any) {
		g := block(t, m, "graph")
		g["layout"] = "flow"
		g["edges"] = append(g["edges"].([]any), map[string]any{"from": "publish", "to": "ingest", "kind": "flows"})
	})
	if err := ValidateV4(mustParseV4(t, flowCycle), v2Entities(), "src_c", "src_d"); err != nil {
		t.Fatalf("flow cycle should be accepted, got %v", err)
	}
	v4Refuses(t, mutated(t, richV4, func(m map[string]any) {
		block(t, m, "graph")["nodes"].([]any)[0].(map[string]any)["target_block_id"] = "g1"
	}), "own graph")
	v4Refuses(t, mutated(t, richV4, func(m map[string]any) {
		block(t, m, "graph")["nodes"].([]any)[0].(map[string]any)["target_block_id"] = "nope"
	}), "does not match any block")
}

func TestV4SceneValidation(t *testing.T) {
	v4Refuses(t, mutated(t, richV4, func(m map[string]any) {
		block(t, m, "scene")["cues"].([]any)[1].(map[string]any)["start_frame"] = 20
	}), "overlaps")
	v4Refuses(t, mutated(t, richV4, func(m map[string]any) {
		block(t, m, "scene")["cues"].([]any)[0].(map[string]any)["target_block_id"] = "sc1"
	}), "own scene")
	v4Refuses(t, mutated(t, richV4, func(m map[string]any) {
		block(t, m, "scene")["cues"].([]any)[0].(map[string]any)["target_block_id"] = "chg1"
	}), "changed block")
	v4Refuses(t, mutated(t, richV4, func(m map[string]any) {
		block(t, m, "scene")["cues"].([]any)[0].(map[string]any)["focus_ids"] = []any{"ghost"}
	}), "does not exist in target block")
	v4Refuses(t, mutated(t, richV4, func(m map[string]any) {
		block(t, m, "scene")["cues"].([]any)[2].(map[string]any)["param_overrides"] = []any{map[string]any{"name": "rate", "value": 99}}
	}), "outside")
	v4Refuses(t, mutated(t, richV4, func(m map[string]any) {
		block(t, m, "scene")["cues"].([]any)[0].(map[string]any)["param_overrides"] = []any{map[string]any{"name": "rate", "value": 5}}
	}), "to be a scenario")
}

func TestV4PublicViewAndProjection(t *testing.T) {
	doc := mustParseV4(t, richV4)
	owner, err := ProjectV4(doc, v2Entities(), ProjectOptions{}, "src_c", "src_d")
	if err != nil {
		t.Fatalf("owner ProjectV4: %v", err)
	}
	pub, err := ProjectV4(doc, v2Entities(), ProjectOptions{Audience: AudiencePublic}, "src_c", "src_d")
	if err != nil {
		t.Fatalf("public ProjectV4: %v", err)
	}
	for _, want := range []string{"Chart (line): Published stories per day", "first=2026-12-23:12 items", "min=12 items", "max=18 items", "last=2026-12-25:15 items", "Note at 2026-12-24: Batch landed", "Graph (dag): Choir pipeline", "Ingest (ok): Reads sources.", "Ingest flows Verify (captures)", "Scene: Daily briefing (9s at 10 fps)", "Ingest feeds publish cleanly.", "At rate eight throughput doubles."} {
		if !strings.Contains(owner.Text, want) || !strings.Contains(pub.Text, want) {
			t.Errorf("missing %q in projection:\nowner=%s\npub=%s", want, owner.Text, pub.Text)
		}
	}
	if !strings.Contains(owner.Text, "Private alert pending review.") {
		t.Errorf("owner projection lost partial cue: %s", owner.Text)
	}
	if strings.Contains(pub.Text, "Private alert pending review.") || strings.Contains(pub.Text, "c1r2") || strings.Contains(pub.Text, "sc1.cue2") || strings.Contains(pub.Text, "old1") {
		t.Errorf("public projection leaked hidden claim or cue:\n%s", pub.Text)
	}
	if !strings.Contains(pub.Text, "g1.publish") {
		t.Errorf("public changed block dropped visible sub-ID g1.publish:\n%s", pub.Text)
	}

	// Dropping the sole non-supported claims ledger drops cues targeting it, drops the now-empty scene, and clears graph target_block_id.
	allPrivate := mustParseV4(t, mutated(t, richV4, func(m map[string]any) {
		c := block(t, m, "claims")
		c["rows"] = []any{c["rows"].([]any)[1]}
		sc := block(t, m, "scene")
		sc["cues"] = []any{sc["cues"].([]any)[1]}
	}))
	pv := PublicViewV4(allPrivate)
	for _, b := range pv.Doc.Content {
		if b.Claims != nil || b.Scene != nil {
			t.Fatalf("expected hidden claims and empty scene removed, got %s", b.Kind())
		}
		if b.Graph != nil && b.Graph.Nodes[1].TargetBlockID != "" {
			t.Fatalf("expected graph node target_block_id cleared, got %q", b.Graph.Nodes[1].TargetBlockID)
		}
	}
}

func TestV4DiffAndRefsKept(t *testing.T) {
	base := mustParseV4(t, richV4)
	next := mustParseV4(t, mutated(t, richV4, func(m map[string]any) {
		g := block(t, m, "graph")
		g["nodes"].([]any)[0].(map[string]any)["detail"] = "Reads sources fast."
		g["nodes"] = append(g["nodes"].([]any), map[string]any{"id": "audit", "label": "Audit", "status": "ok"})
	}))
	ch := ComputeChanged(base, next, "rev-1")
	raw, _ := json.Marshal(ch)
	if !strings.Contains(string(raw), `"g1.audit"`) || !strings.Contains(string(raw), `"g1.ingest"`) || !strings.Contains(string(raw), `"g1"`) {
		t.Fatalf("ComputeChanged missing v4 IDs: %s", raw)
	}

	droppedRef := mustParseV4(t, mutated(t, richV4, func(m map[string]any) {
		block(t, m, "chart")["derived_from"] = []any{map[string]any{"source_entity_id": "src_a"}}
	}))
	if err := CheckRefsKept(base, droppedRef); err == nil {
		t.Fatal("CheckRefsKept allowed dropping derived_from from unchanged chart")
	}
	// CheckNetAdd supports v4 documents via ProjectTyped (refusing growth without a new verified claim, allowing it with one).
	ents := FilterSourceEntities(base, v2Entities())
	if err := CheckNetAdd(base, next, ents); err == nil || !strings.Contains(err.Error(), "no distinct verified claim") {
		t.Fatalf("CheckNetAdd on v4 without new claim = %v, want no distinct verified claim", err)
	}
	nextWithClaim := mustParseV4(t, mutated(t, richV4, func(m map[string]any) {
		g := block(t, m, "graph")
		g["nodes"] = append(g["nodes"].([]any), map[string]any{"id": "audit", "label": "Audit", "status": "ok"})
		c := block(t, m, "claims")
		c["rows"] = append(c["rows"].([]any), map[string]any{"id": "c1r3", "claim": "Audit stage runs clean.", "refs": []any{map[string]any{"source_entity_id": "src_a"}}, "verdict": "supported", "as_of": "2026-12-25"})
	}))
	if err := CheckNetAdd(base, nextWithClaim, ents); err != nil {
		t.Fatalf("CheckNetAdd on v4 with new supported claim failed: %v", err)
	}
}

func TestV4PublicViewOrderIndependentSceneAndFilterEntities(t *testing.T) {
	raw := `{
		"schema": "choir.texture_doc.v4",
		"doc": {"type": "doc", "attrs": {"id": "doc-order"}, "content": [
			{"type": "claims", "id": "c1", "rows": [
				{"id": "r_pub", "claim": "Public claim holds.", "refs": [{"source_entity_id": "src_a"}], "verdict": "supported", "as_of": "2026-12-25"},
				{"id": "r_priv", "claim": "Hidden claim stays private.", "refs": [{"source_entity_id": "src_b"}], "verdict": "partial", "as_of": "2026-12-25"}
			], "derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b"}]},
			{"type": "graph", "id": "g1", "layout": "dag", "caption": "Forward links",
				"nodes": [
					{"id": "n1", "label": "Scene Link", "status": "ok", "target_block_id": "sc_early"},
					{"id": "n2", "label": "Dead Link", "status": "warn", "target_block_id": "sc_dead"}
				],
				"edges": [],
				"derived_from": [{"source_entity_id": "src_a"}]},
			{"type": "scene", "id": "sc_early", "caption": "Early scene", "fps": 10, "duration_frames": 60,
				"cues": [
					{"id": "q_graph", "start_frame": 0, "end_frame": 20, "target_block_id": "g1", "focus_ids": ["n1"], "spoken_text": "Graph cue.", "refs": [{"source_entity_id": "src_a"}]},
					{"id": "q_fwd", "start_frame": 20, "end_frame": 40, "target_block_id": "sc_late", "spoken_text": "Forward scene cue."},
					{"id": "q_hidden", "start_frame": 40, "end_frame": 60, "target_block_id": "c1", "focus_ids": ["r_priv"], "spoken_text": "Hidden cue.", "refs": [{"source_entity_id": "src_b"}]}
				],
				"derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b"}]},
			{"type": "scene", "id": "sc_late", "caption": "Late scene", "fps": 10, "duration_frames": 20,
				"cues": [
					{"id": "ql1", "start_frame": 0, "end_frame": 20, "target_block_id": "c1", "focus_ids": ["r_pub"], "spoken_text": "Public late cue."}
				],
				"derived_from": [{"source_entity_id": "src_a"}]},
			{"type": "scene", "id": "sc_dead", "caption": "Dead scene", "fps": 10, "duration_frames": 20,
				"cues": [
					{"id": "qd1", "start_frame": 0, "end_frame": 20, "target_block_id": "c1", "focus_ids": ["r_priv"], "spoken_text": "Hidden only.", "refs": [{"source_entity_id": "src_b"}]}
				],
				"derived_from": [{"source_entity_id": "src_b"}]}
		]}
	}`
	doc := mustParseV4(t, raw)
	pv := PublicViewV4(doc)
	var gotGraph *Graph
	var gotEarly *Scene
	hasLate, hasDead := false, false
	for i := range pv.Doc.Content {
		b := &pv.Doc.Content[i]
		if b.Graph != nil {
			gotGraph = b.Graph
		}
		if b.Scene != nil {
			switch b.Scene.ID {
			case "sc_early":
				gotEarly = b.Scene
			case "sc_late":
				hasLate = true
			case "sc_dead":
				hasDead = true
			}
		}
	}
	if !hasLate || hasDead || gotGraph == nil || gotEarly == nil {
		t.Fatalf("unexpected public scenes/graph: hasLate=%v hasDead=%v graph=%v early=%v", hasLate, hasDead, gotGraph != nil, gotEarly != nil)
	}
	if gotGraph.Nodes[0].TargetBlockID != "sc_early" || gotGraph.Nodes[1].TargetBlockID != "" {
		t.Fatalf("graph targets = %q, %q; want sc_early, empty", gotGraph.Nodes[0].TargetBlockID, gotGraph.Nodes[1].TargetBlockID)
	}
	if len(gotEarly.Cues) != 2 || gotEarly.Cues[0].ID != "q_graph" || gotEarly.Cues[1].ID != "q_fwd" {
		t.Fatalf("sc_early cues = %+v, want q_graph and q_fwd", gotEarly.Cues)
	}
	if len(gotEarly.DerivedFrom) != 1 || gotEarly.DerivedFrom[0].SourceEntityID != "src_a" {
		t.Fatalf("sc_early derived_from = %+v, want only src_a", gotEarly.DerivedFrom)
	}
	filtered := FilterSourceEntities(pv, v2Entities())
	if len(filtered) != 1 || filtered[0].SourceEntityID != "src_a" {
		t.Fatalf("FilterSourceEntities = %+v, want only src_a", filtered)
	}
	if err := ValidateV4(pv, filtered); err != nil {
		t.Fatalf("public doc failed ValidateV4 with filtered entities: %v", err)
	}
}

func TestPublicViewV4StripsHiddenClaimAnnotationsAndCues(t *testing.T) {
	raw := `{
		"schema": "choir.texture_doc.v4",
		"doc": {"type": "doc", "attrs": {"id": "d_hide_ann"}, "content": [
			{"type": "claims", "id": "c1", "rows": [
				{"id": "r_pub", "claim": "Public claim.", "refs": [{"source_entity_id": "src_a"}], "verdict": "supported", "as_of": "2026-12-25"},
				{"id": "r_priv", "claim": "Hidden claim.", "refs": [{"source_entity_id": "src_b"}], "verdict": "partial", "as_of": "2026-12-25"}
			], "derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b"}]},
			{"type": "chart", "id": "ch1", "kind": "bar", "x_mode": "category", "caption": "Kept chart",
				"series": [{"id": "s1", "label": "Pub", "tone": "primary", "points": [{"x": "Mon", "y": 5, "ref": {"source_entity_id": "src_a"}}], "ref": {"source_entity_id": "src_a"}}],
				"annotations": [
					{"id": "ann_pub", "x": "Mon", "label": "Public ann", "tone": "ok", "ref": {"source_entity_id": "src_a"}},
					{"id": "ann_priv", "x": "Mon", "label": "SECRET ANN", "tone": "warn", "ref": {"source_entity_id": "src_b"}}
				],
				"derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b"}]},
			{"type": "chart", "id": "ch_dead", "kind": "bar", "x_mode": "category", "caption": "Dead chart",
				"series": [{"id": "sd", "label": "Unref", "tone": "neutral", "points": [{"x": "Mon", "y": 1}]}],
				"annotations": [
					{"id": "ann_only", "x": "Mon", "label": "SECRET DEAD ANN", "tone": "bad", "ref": {"source_entity_id": "src_b"}}
				],
				"derived_from": [{"source_entity_id": "src_b"}]},
			{"type": "graph", "id": "g1", "layout": "dag", "caption": "Links",
				"nodes": [{"id": "n_dead", "label": "Dead chart link", "status": "warn", "target_block_id": "ch_dead"}],
				"edges": [],
				"derived_from": [{"source_entity_id": "src_a"}]},
			{"type": "scene", "id": "sc1", "caption": "Narration", "fps": 10, "duration_frames": 100,
				"cues": [
					{"id": "q_ledger_norefs_hidden", "start_frame": 0, "end_frame": 20, "target_block_id": "c1", "spoken_text": "HIDDEN LEDGER CUE", "refs": [{"source_entity_id": "src_b"}]},
					{"id": "q_chart_hidden_ref", "start_frame": 20, "end_frame": 40, "target_block_id": "ch1", "spoken_text": "HIDDEN CHART CUE", "refs": [{"source_entity_id": "src_b"}]},
					{"id": "q_chart_dropped_ann", "start_frame": 40, "end_frame": 60, "target_block_id": "ch1", "focus_ids": ["ann_priv"], "spoken_text": "HIDDEN ANN FOCUS"},
					{"id": "q_dead_chart", "start_frame": 60, "end_frame": 80, "target_block_id": "ch_dead", "spoken_text": "HIDDEN DEAD CHART CUE"},
					{"id": "q_mixed_refs", "start_frame": 80, "end_frame": 100, "target_block_id": "ch1", "spoken_text": "Public mixed cue.", "refs": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b"}]}
				],
				"derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b"}]}
		]}
	}`
	doc := mustParseV4(t, raw)
	pv := PublicViewV4(doc)
	var gotChart *Chart
	var gotGraph *Graph
	var gotScene *Scene
	hasDeadChart := false
	for i := range pv.Doc.Content {
		b := &pv.Doc.Content[i]
		if b.Chart != nil {
			if b.Chart.ID == "ch_dead" {
				hasDeadChart = true
			} else if b.Chart.ID == "ch1" {
				gotChart = b.Chart
			}
		}
		if b.Graph != nil {
			gotGraph = b.Graph
		}
		if b.Scene != nil {
			gotScene = b.Scene
		}
	}
	if hasDeadChart || gotChart == nil || gotGraph == nil || gotScene == nil {
		t.Fatalf("unexpected public blocks: hasDeadChart=%v ch1=%v g1=%v sc1=%v", hasDeadChart, gotChart != nil, gotGraph != nil, gotScene != nil)
	}
	if len(gotChart.Annotations) != 1 || gotChart.Annotations[0].ID != "ann_pub" {
		t.Fatalf("ch1 annotations = %+v, want only ann_pub", gotChart.Annotations)
	}
	if len(gotChart.DerivedFrom) != 1 || gotChart.DerivedFrom[0].SourceEntityID != "src_a" {
		t.Fatalf("ch1 derived_from = %+v, want only src_a", gotChart.DerivedFrom)
	}
	if gotGraph.Nodes[0].TargetBlockID != "" {
		t.Fatalf("n_dead target_block_id = %q, want empty", gotGraph.Nodes[0].TargetBlockID)
	}
	if len(gotScene.Cues) != 1 || gotScene.Cues[0].ID != "q_mixed_refs" {
		t.Fatalf("sc1 cues = %+v, want only q_mixed_refs", gotScene.Cues)
	}
	if len(gotScene.Cues[0].Refs) != 1 || gotScene.Cues[0].Refs[0].SourceEntityID != "src_a" {
		t.Fatalf("q_mixed_refs refs = %+v, want only src_a", gotScene.Cues[0].Refs)
	}
	if len(gotScene.DerivedFrom) != 1 || gotScene.DerivedFrom[0].SourceEntityID != "src_a" {
		t.Fatalf("sc1 derived_from = %+v, want only src_a", gotScene.DerivedFrom)
	}
	filtered := FilterSourceEntities(pv, v2Entities())
	if len(filtered) != 1 || filtered[0].SourceEntityID != "src_a" {
		t.Fatalf("FilterSourceEntities = %+v, want only src_a", filtered)
	}
	if err := ValidateV4(pv, filtered); err != nil {
		t.Fatalf("public doc failed ValidateV4: %v", err)
	}
}
