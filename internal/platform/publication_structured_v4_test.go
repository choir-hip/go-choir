package platform

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

func TestPublishTextureStructuredV4(t *testing.T) {
	store, _ := openTestPlatformStore(t)
	svc := NewService(store, t.TempDir(), "")

	entities := json.RawMessage(`[
		{
			"source_entity_id": "src_a",
			"target": {"kind": "web_url", "uri": "https://example.com/telemetry"},
			"selectors": [{"kind": "whole_resource"}],
			"display": {"mode": "numbered_ref", "title": "Telemetry"},
			"evidence": {"state": "available", "open_surface": "source"},
			"provenance": {"created_by": "test"}
		},
		{
			"source_entity_id": "src_secret",
			"target": {"kind": "web_url", "uri": "https://private.example/secret-source"},
			"selectors": [{"kind": "whole_resource"}],
			"display": {"mode": "numbered_ref", "title": "SECRET OWNER SOURCE"},
			"evidence": {"state": "available", "open_surface": "source"},
			"provenance": {"created_by": "test"}
		}
	]`)

	validV4 := json.RawMessage(`{
		"schema": "choir.texture_doc.v4",
		"doc": {
			"type": "doc",
			"attrs": {"id": "doc-v4-pub"},
			"content": [
				{"type": "claims", "id": "c1", "rows": [
					{"id": "c1r1", "claim": "Paper health stayed green.", "refs": [{"source_entity_id": "src_a"}], "verdict": "supported", "as_of": "2026-12-25"},
					{"id": "c1r2", "claim": "OWNER PRIVATE DIAGNOSTIC", "refs": [{"source_entity_id": "src_secret"}], "verdict": "partial", "as_of": "2026-12-25"}
				], "derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_secret"}]},
				{"type": "chart", "id": "ch1", "kind": "bar", "x_mode": "category", "caption": "Daily throughput",
					"series": [{"id": "s1", "label": "Stories", "tone": "primary", "points": [{"x": "Mon", "y": 12}]}],
					"derived_from": [{"source_entity_id": "src_a"}]},
				{"type": "graph", "id": "g1", "layout": "dag", "caption": "Pipeline",
					"nodes": [
						{"id": "n1", "label": "Ingest", "status": "ok", "target_block_id": "sc1"},
						{"id": "n2", "label": "Dead", "status": "warn", "target_block_id": "sc_hidden"}
					],
					"edges": [],
					"derived_from": [{"source_entity_id": "src_a"}]},
				{"type": "scene", "id": "sc1", "caption": "Briefing", "fps": 10, "duration_frames": 60,
					"cues": [
						{"id": "q1", "start_frame": 0, "end_frame": 30, "target_block_id": "g1", "focus_ids": ["n1"], "spoken_text": "Pipeline is green.", "refs": [{"source_entity_id": "src_a"}]},
						{"id": "q2", "start_frame": 30, "end_frame": 60, "target_block_id": "c1", "focus_ids": ["c1r2"], "spoken_text": "OWNER SECRET CUE", "refs": [{"source_entity_id": "src_secret"}]}
					],
					"derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_secret"}]},
				{"type": "scene", "id": "sc_hidden", "caption": "Hidden Briefing", "fps": 10, "duration_frames": 30,
					"cues": [{"id": "qh", "start_frame": 0, "end_frame": 30, "target_block_id": "c1", "focus_ids": ["c1r2"], "spoken_text": "OWNER HIDDEN SCENE", "refs": [{"source_entity_id": "src_secret"}]}],
					"derived_from": [{"source_entity_id": "src_secret"}]}
			]
		}
	}`)

	resp, err := svc.PublishTexture(context.Background(), PublishTextureRequest{
		OwnerID: "user-1", SourceDocID: "doc-v4-pub", SourceRevisionID: "rev-1", RevisionNumber: 1,
		Title: "Choir V4 Briefing", BodyDoc: validV4, SourceEntities: entities, RequestedBy: "user-1", RevisionHash: "revhash-v4-1",
	})
	if err != nil {
		t.Fatalf("valid v4 PublishTexture refused: %v", err)
	}
	bundle, err := svc.GetPublicationBundleByRoute(context.Background(), resp.RoutePath)
	if err != nil {
		t.Fatalf("GetPublicationBundleByRoute(%q): %v", resp.RoutePath, err)
	}
	if bundle.Artifact.Content == "" || !strings.Contains(bundle.Artifact.Content, "Daily throughput") {
		t.Fatalf("unexpected published v4 content: %s", bundle.Artifact.Content)
	}
	bundleJSON, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("marshal bundle: %v", err)
	}
	bundleText := string(bundleJSON)
	for _, secret := range []string{"OWNER PRIVATE DIAGNOSTIC", "OWNER SECRET CUE", "OWNER HIDDEN SCENE", "SECRET OWNER SOURCE", "src_secret", "sc_hidden"} {
		if strings.Contains(bundleText, secret) {
			t.Fatalf("published bundle leaked %q:\n%s", secret, bundleText)
		}
	}
	if !strings.Contains(string(bundle.Artifact.BodyDoc), `"target_block_id":"sc1"`) {
		t.Fatalf("expected forward visible scene target_block_id=sc1 preserved in published body_doc: %s", bundle.Artifact.BodyDoc)
	}
	pubDoc, err := texturedoc.ParseTyped(bundle.Artifact.BodyDoc)
	if err != nil {
		t.Fatalf("published body_doc ParseTyped failed: %v", err)
	}
	var pubEntities []texturedoc.SourceEntity
	if err := json.Unmarshal(bundle.Artifact.SourceEntities, &pubEntities); err != nil {
		t.Fatalf("published source_entities unmarshal failed: %v", err)
	}
	if err := texturedoc.ValidateTyped(pubDoc, pubEntities); err != nil {
		t.Fatalf("published body_doc failed ValidateTyped: %v", err)
	}

	allHiddenV4 := json.RawMessage(`{
		"schema": "choir.texture_doc.v4",
		"doc": {
			"type": "doc",
			"attrs": {"id": "doc-v4-hidden"},
			"content": [
				{"type": "claims", "id": "c1", "rows": [
					{"id": "c1r1", "claim": "Only hidden claim.", "refs": [{"source_entity_id": "src_a"}], "verdict": "partial", "as_of": "2026-12-25"}
				], "derived_from": [{"source_entity_id": "src_a"}]}
			]
		}
	}`)
	if _, err := svc.PublishTexture(context.Background(), PublishTextureRequest{
		OwnerID: "user-1", SourceDocID: "doc-v4-hidden", SourceRevisionID: "rev-1", RevisionNumber: 1,
		Title: "All Hidden", BodyDoc: allHiddenV4, SourceEntities: json.RawMessage(`[{
			"source_entity_id": "src_a",
			"target": {"kind": "web_url", "uri": "https://example.com/telemetry"},
			"selectors": [{"kind": "whole_resource"}],
			"display": {"mode": "numbered_ref", "title": "Telemetry"},
			"evidence": {"state": "available", "open_surface": "source"},
			"provenance": {"created_by": "test"}
		}]`), RequestedBy: "user-1", RevisionHash: "revhash-v4-hidden",
	}); err == nil || !strings.Contains(err.Error(), "no public content") {
		t.Fatalf("expected no public content refusal, got %v", err)
	}

	malformedV4 := json.RawMessage(`{
		"schema": "choir.texture_doc.v4",
		"doc": {
			"type": "doc",
			"attrs": {"id": "doc-v4-bad"},
			"content": [
				{"type": "chart", "id": "ch1", "kind": "bar", "x_mode": "category", "caption": "Bad", "color": "#ff0000",
					"series": [{"id": "s1", "label": "Stories", "tone": "primary", "points": [{"x": "Mon", "y": 12}]}],
					"derived_from": [{"source_entity_id": "src_a"}]}
			]
		}
	}`)
	if _, err := svc.PublishTexture(context.Background(), PublishTextureRequest{
		OwnerID: "user-1", SourceDocID: "doc-v4-bad", SourceRevisionID: "rev-1", RevisionNumber: 1,
		Title: "Bad V4", BodyDoc: malformedV4, SourceEntities: entities, RequestedBy: "user-1", RevisionHash: "revhash-v4-bad",
	}); err == nil {
		t.Fatal("malformed v4 document with color presentation field was accepted")
	}
}

func TestPublishTextureStructuredV4HiddenClaimAnnotationAndCueLeak(t *testing.T) {
	store, _ := openTestPlatformStore(t)
	svc := NewService(store, t.TempDir(), "")

	entities := json.RawMessage(`[
		{
			"source_entity_id": "src_a",
			"target": {"kind": "web_url", "uri": "https://example.com/public"},
			"selectors": [{"kind": "whole_resource"}],
			"display": {"mode": "numbered_ref", "title": "Public Source"},
			"evidence": {"state": "available", "open_surface": "source"},
			"provenance": {"created_by": "test"}
		},
		{
			"source_entity_id": "src_secret",
			"target": {"kind": "web_url", "uri": "https://private.example/secret-source"},
			"selectors": [{"kind": "whole_resource"}],
			"display": {"mode": "numbered_ref", "title": "SECRET OWNER SOURCE"},
			"evidence": {"state": "available", "open_surface": "source"},
			"provenance": {"created_by": "test"}
		}
	]`)

	doc := json.RawMessage(`{
		"schema": "choir.texture_doc.v4",
		"doc": {
			"type": "doc",
			"attrs": {"id": "doc-v4-ann-leak"},
			"content": [
				{"type": "claims", "id": "c1", "rows": [
					{"id": "c1r1", "claim": "Public claim.", "refs": [{"source_entity_id": "src_a"}], "verdict": "supported", "as_of": "2026-12-25"},
					{"id": "c1r2", "claim": "PRIVATE CLAIM", "refs": [{"source_entity_id": "src_secret"}], "verdict": "partial", "as_of": "2026-12-25"}
				], "derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_secret"}]},
				{"type": "chart", "id": "ch1", "kind": "bar", "x_mode": "category", "caption": "Throughput",
					"series": [{"id": "s1", "label": "Stories", "tone": "primary", "points": [{"x": "Mon", "y": 12}], "ref": {"source_entity_id": "src_a"}}],
					"annotations": [
						{"id": "ann_secret", "x": "Mon", "label": "SECRET ANNOTATION TEXT", "tone": "warn", "ref": {"source_entity_id": "src_secret"}}
					],
					"derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_secret"}]},
				{"type": "scene", "id": "sc1", "caption": "Briefing", "fps": 10, "duration_frames": 80,
					"cues": [
						{"id": "q_ledger_norefs", "start_frame": 0, "end_frame": 20, "target_block_id": "c1", "spoken_text": "SECRET LEDGER NARRATION", "refs": [{"source_entity_id": "src_secret"}]},
						{"id": "q_chart_secret", "start_frame": 20, "end_frame": 40, "target_block_id": "ch1", "spoken_text": "SECRET CHART NARRATION", "refs": [{"source_entity_id": "src_secret"}]},
						{"id": "q_chart_ann_focus", "start_frame": 40, "end_frame": 60, "target_block_id": "ch1", "focus_ids": ["ann_secret"], "spoken_text": "SECRET ANN FOCUS NARRATION"},
						{"id": "q_mixed", "start_frame": 60, "end_frame": 80, "target_block_id": "ch1", "spoken_text": "Public narration.", "refs": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_secret"}]}
					],
					"derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_secret"}]}
			]
		}
	}`)

	resp, err := svc.PublishTexture(context.Background(), PublishTextureRequest{
		OwnerID: "user-1", SourceDocID: "doc-v4-ann-leak", SourceRevisionID: "rev-1", RevisionNumber: 1,
		Title: "Ann Leak Check", BodyDoc: doc, SourceEntities: entities, RequestedBy: "user-1", RevisionHash: "revhash-v4-ann",
	})
	if err != nil {
		t.Fatalf("PublishTexture refused: %v", err)
	}
	bundle, err := svc.GetPublicationBundleByRoute(context.Background(), resp.RoutePath)
	if err != nil {
		t.Fatalf("GetPublicationBundleByRoute: %v", err)
	}
	rawBundle, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	text := string(rawBundle)
	for _, secret := range []string{
		"PRIVATE CLAIM", "SECRET ANNOTATION TEXT", "ann_secret",
		"SECRET LEDGER NARRATION", "SECRET CHART NARRATION", "SECRET ANN FOCUS NARRATION",
		"SECRET OWNER SOURCE", "src_secret",
	} {
		if strings.Contains(text, secret) {
			t.Fatalf("published bundle leaked %q:\n%s", secret, text)
		}
	}
	if !strings.Contains(text, "Public narration.") || !strings.Contains(text, "Throughput") {
		t.Fatalf("expected public chart and mixed cue retained: %s", text)
	}
	pubDoc, err := texturedoc.ParseTyped(bundle.Artifact.BodyDoc)
	if err != nil {
		t.Fatalf("ParseTyped failed: %v", err)
	}
	var pubEntities []texturedoc.SourceEntity
	if err := json.Unmarshal(bundle.Artifact.SourceEntities, &pubEntities); err != nil {
		t.Fatalf("unmarshal source_entities: %v", err)
	}
	if err := texturedoc.ValidateTyped(pubDoc, pubEntities); err != nil {
		t.Fatalf("published doc failed ValidateTyped: %v", err)
	}
}
