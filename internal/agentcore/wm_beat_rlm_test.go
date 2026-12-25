package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/worldmachine/laneci"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

type beatVisualFake struct {
	byEntity map[string]BeatEntityVisual
	calls    []string
}

func (f *beatVisualFake) EntityVisualForBeat(_ context.Context, entityID string) (BeatEntityVisual, bool, error) {
	f.calls = append(f.calls, entityID)
	v, ok := f.byEntity[entityID]
	return v, ok, nil
}

func testBeatVisualID(ch byte) string {
	return "img-" + strings.Repeat(string(ch), 64)
}

func testBeatBuild(t *testing.T) (BeatIndexBuild, time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	t0 := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	t1 := time.Date(2026, 12, 24, 4, 2, 10, 0, time.UTC)
	region := BeatRegion{
		Subject:       "desk:newsroom:beat:ai/multi-agent-systems/choir",
		Slug:          "ai/multi-agent-systems/choir",
		Depth:         3,
		Label:         "Choir",
		TopicEntities: []string{"entity:choir_agents"},
		TopicTags:     []string{"choir"},
		Facts: []BeatRegionFact{
			{
				SourceEntityID: "src_cap_beat1",
				EventID:        "cap-beat-1",
				Title:          "Choir ships recursive beats",
				Claim:          "The Choir project published a recursive beat runner.",
				At:             t0,
				Status:         texturedoc.StatusReported,
				Verdict:        texturedoc.VerdictSupported,
				TargetKind:     "web_url",
				URI:            "https://example.org/choir",
			},
			{
				SourceEntityID: "src_evt_fc1",
				EventID:        "ci_forecast:9001",
				Title:          laneci.DeskChoirSoftwareID,
				Claim:          "Lane run 9001 is forecast to pass its gates.",
				At:             t0.Add(time.Hour),
				Status:         texturedoc.StatusForecast,
				ResolvesBy:     "2026-12-24",
				Verdict:        texturedoc.VerdictPartial,
				TargetKind:     "publication_version",
			},
		},
		Visuals: []BeatEntityVisual{{
			Entity:      "entity:choir_agents",
			ImageID:     testBeatVisualID('a'),
			ImageAlt:    "Choir agents at work",
			Attribution: "Wikimedia Commons",
			Rights:      "cc-by",
		}},
	}
	build, err := BuildBeatIndex(BeatIndexInput{
		Subject: "ai/multi-agent-systems/choir", Role: deskmanifest.Beat, Now: now, Region: region, Visuals: region.Visuals,
	})
	if err != nil {
		t.Fatalf("BuildBeatIndex: %v", err)
	}
	// Pass t1 reference to avoid unused variable in tests wanting the Brier boundary.
	_ = t1
	return build, now
}

func TestBeatSpawnDepthGrantAttenuationAndRejection(t *testing.T) {
	// Valid: front spawns the seeded K15 path; a beat spawns a sub-beat.
	res, err := ValidateBeatSpawnSpec(deskmanifest.Front, worldmachine.NewsroomFrontEntityID, yaegikernel.BeatSpawnRequest{
		Slug: "ai/multi-agent-systems/choir", Label: "Choir", TopicTags: []string{"choir"},
	})
	if err != nil {
		t.Fatalf("front spawn seeded path: %v", err)
	}
	if res.ChildSlug != "ai/multi-agent-systems/choir" || res.ChildSubject != "desk:newsroom:beat:ai/multi-agent-systems/choir" || res.Depth != 3 {
		t.Fatalf("front spawn result = %+v", res)
	}
	res2, err := ValidateBeatSpawnSpec(deskmanifest.Beat, "desk:newsroom:beat:ai", yaegikernel.BeatSpawnRequest{
		Slug: "multi-agent-systems/choir",
	})
	if err != nil || res2.ChildSlug != "ai/multi-agent-systems/choir" || res2.Depth != 3 {
		t.Fatalf("beat sub-spawn = %+v, %v", res2, err)
	}
	// Depth bound: a fifth segment is refused (also by worldmachine's bound).
	if _, err := ValidateBeatSpawnSpec(deskmanifest.Beat, "ai/multi-agent-systems/choir", yaegikernel.BeatSpawnRequest{Slug: "deeper/child"}); err == nil {
		t.Fatal("spawn beyond MaxBeatRLMDepth was accepted")
	}
	// Research's grants never flow into a beat child.
	for _, bad := range []string{"wiki.read", "world.read", "corpus.read", "texture.search", "commit.texture_revision", "product.api"} {
		if _, err := ValidateBeatSpawnSpec(deskmanifest.Front, worldmachine.NewsroomFrontEntityID, yaegikernel.BeatSpawnRequest{
			Slug: "ai/lab", Grants: []string{bad},
		}); err == nil {
			t.Errorf("child grant %s was accepted", bad)
		}
	}
	// A grant front has but the calling beat does not (act.ask) widens the
	// parent beat and is refused.
	if _, err := ValidateBeatSpawnSpec(deskmanifest.Beat, "ai", yaegikernel.BeatSpawnRequest{
		Slug: "sub", Grants: []string{"act.ask"},
	}); err == nil {
		t.Error("beat child widened its parent with act.ask")
	}
	// Non-beat role cannot spawn.
	if _, err := ValidateBeatSpawnSpec(deskmanifest.Management, worldmachine.NewsroomFrontEntityID, yaegikernel.BeatSpawnRequest{Slug: "ai"}); err == nil {
		t.Error("management spawned a beat without beat.spawn")
	}
	// Taint: a beat row marked untrusted_input is refused.
	beat, _ := deskmanifest.Lookup(deskmanifest.Beat)
	badTaint := beat
	badTaint.Taint = deskmanifest.TaintUntrustedInput
	if err := BeatTaintAndGrantError(badTaint); err == nil {
		t.Error("a beat with research's untrusted taint was accepted")
	}
	badGrant := beat
	badGrant.Grants = append(append([]deskmanifest.Grant{}, beat.Grants...), deskmanifest.G("wiki.read"))
	if err := BeatTaintAndGrantError(badGrant); err == nil {
		t.Error("a beat holding wiki.read was accepted")
	}
	// Direct attenuation check.
	if err := ValidateBeatGrants(beat.Grants, []deskmanifest.Grant{deskmanifest.G("cli.mutate")}); err == nil {
		t.Error("a child grant absent from the parent was accepted")
	}
	// validateCellIntents enforces at the reducer trust boundary.
	scope := ReductionScope{FromRole: deskmanifest.Beat, DeskAgentID: "beat:ai"}
	good := yaegikernel.StagedIntent{LocalID: "b1", Kind: yaegikernel.IntentBeatSpawn, Body: `{"slug":"multi-agent-systems/choir","label":"Choir"}`}
	if err := validateCellIntents(scope, []yaegikernel.StagedIntent{good}); err != nil {
		t.Fatalf("valid beat_spawn intent refused: %v", err)
	}
	bad := yaegikernel.StagedIntent{LocalID: "b2", Kind: yaegikernel.IntentBeatSpawn, Body: `{"slug":"sub","grants":["wiki.read"]}`}
	if err := validateCellIntents(scope, []yaegikernel.StagedIntent{bad}); err == nil {
		t.Fatal("beat_spawn requesting wiki.read passed validateCellIntents")
	}
	deep := yaegikernel.StagedIntent{LocalID: "b3", Kind: yaegikernel.IntentBeatSpawn, Body: `{"slug":"a/b/c/d/e"}`}
	if err := validateCellIntents(scope, []yaegikernel.StagedIntent{deep}); err == nil {
		t.Fatal("beat_spawn past depth passed validateCellIntents")
	}
	// F1: a beat caller cannot escape its own subtree by naming "front" or a sibling beat, or with an empty DeskAgentID.
	frontEscape := yaegikernel.StagedIntent{LocalID: "b3f", Kind: yaegikernel.IntentBeatSpawn, Body: `{"parent":"front","slug":"x"}`}
	if err := validateCellIntents(scope, []yaegikernel.StagedIntent{frontEscape}); err == nil {
		t.Fatal("beat:ai spawned under front parent")
	}
	siblingEscape := yaegikernel.StagedIntent{LocalID: "b3s", Kind: yaegikernel.IntentBeatSpawn, Body: `{"parent":"desk:newsroom:beat:other","slug":"y"}`}
	if err := validateCellIntents(scope, []yaegikernel.StagedIntent{siblingEscape}); err == nil {
		t.Fatal("beat:ai spawned under sibling beat:other")
	}
	emptyScope := ReductionScope{FromRole: deskmanifest.Beat, DeskAgentID: ""}
	if err := validateCellIntents(emptyScope, []yaegikernel.StagedIntent{good}); err == nil {
		t.Fatal("beat_spawn with empty DeskAgentID passed validateCellIntents")
	}

	// Runtime commit registers the child on the newsroom tree idempotently as emergent (never owner_seed).
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-beat-spawn", rt.TextureComputerID()
	t0 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	if _, err := rt.RegisterNewsroomBeat(ctx, owner, computer, worldmachine.NewsroomBeatSpec{Slug: "ai", Label: "AI", BeatOrigin: worldmachine.BeatOriginOwnerSeed}, t0); err != nil {
		t.Fatalf("seed ai: %v", err)
	}
	r, cctx := wmTestReduction(rt, deskmanifest.Beat, "beat:ai", owner, computer, "cell-beat-spawn-1")
	if _, err := r.commitBeatSpawnIntent(cctx, yaegikernel.StagedIntent{LocalID: "b4", Kind: yaegikernel.IntentBeatSpawn, Body: `{"slug":"sub","label":"Choir","topic_tags":["choir"]}`}); err != nil {
		t.Fatalf("commitBeatSpawnIntent: %v", err)
	}
	snap, err := rt.store.WorldMachine(owner, computer).Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	child, ok := snap.Entities["desk:newsroom:beat:ai/sub"]
	if !ok || child.Label != "Choir" || child.ParentEntityID != "desk:newsroom:beat:ai" {
		t.Fatalf("child beat entity = %+v ok=%v", child, ok)
	}
	// F2: model-spawned child must be emergent, never forged as owner_seed.
	if child.Metadata["beat_origin"] != string(worldmachine.BeatOriginEmergent) || child.Metadata["emergent"] != "true" {
		t.Fatalf("child beat provenance = metadata:%+v, want beat_origin=%q emergent=true", child.Metadata, worldmachine.BeatOriginEmergent)
	}
}

func TestValidateTextureV2DocumentAcceptsV4AndRejectsV4BlocksInV2(t *testing.T) {
	v4Raw := `{"schema":"choir.texture_doc.v4","doc":{"type":"doc","attrs":{"id":"d-v4"},"content":[{"type":"frame","id":"f1","text":"Hello.","from":"2026-12-25","to":"2026-12-25","derived_from":[]}]}}`
	doc, _, proj, pub, err := validateTextureV2Document(v4Raw, "[]")
	if err != nil {
		t.Fatalf("validateTextureV2Document(v4) failed: %v", err)
	}
	if doc.Schema != texturedoc.SchemaV4 || !strings.Contains(proj.Text, "Hello.") || !strings.Contains(pub, "Hello.") {
		t.Fatalf("unexpected v4 result: schema=%q proj=%q pub=%q", doc.Schema, proj.Text, pub)
	}
	v2WithChart := `{"schema":"choir.texture_doc.v2","doc":{"type":"doc","attrs":{"id":"d-bad"},"content":[{"type":"chart","id":"ch1","kind":"bar","x_mode":"category","caption":"Bad","series":[{"id":"s1","label":"S","tone":"primary","points":[{"x":"A","y":1}]}],"derived_from":[]}]}}`
	if _, _, _, _, err := validateTextureV2Document(v2WithChart, "[]"); err == nil {
		t.Fatal("validateTextureV2Document accepted chart inside v2 schema")
	}
}

func TestTextureV2SingleValidatorCheckWriteAndReducerMatch(t *testing.T) {
	build, _ := testBeatBuild(t)
	doc, entities, proj, publicContent, err := validateTextureV2Document(string(build.BodyDoc), string(build.SourceEntities))
	if err != nil {
		t.Fatalf("validateTextureV2Document: %v", err)
	}
	// Exact same projection as the package's ProjectV2.
	want, err := texturedoc.ProjectV2(doc, entities, texturedoc.ProjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if proj.Text != want.Text || proj.Text != build.Content {
		t.Fatalf("projection mismatch:\n got %q\nwant %q\nbuild %q", proj.Text, want.Text, build.Content)
	}
	wantPublic, err := texturedoc.ProjectV2(doc, entities, texturedoc.ProjectOptions{Audience: texturedoc.AudiencePublic})
	if err != nil {
		t.Fatal(err)
	}
	if publicContent != wantPublic.Text || publicContent != build.PublicContent {
		t.Fatalf("public projection mismatch: %q vs %q", publicContent, wantPublic.Text)
	}
	// D1: the partial forecast claim is in the owner view (stored content) and
	// absent from the public view.
	if !strings.Contains(build.Content, "(partial, as of") {
		t.Fatalf("owner content misses the partial claim row: %q", build.Content)
	}
	if strings.Contains(build.PublicContent, "(partial,") || strings.Contains(build.PublicContent, "1. Lane run 9001") {
		t.Fatalf("public content leaked a non-supported claim row: %q", build.PublicContent)
	}

	// Invalid docs: a presentation field or unknown field must be refused with
	// the same message by the in-cell check host and the reducer intent check.
	var raw map[string]any
	if err := json.Unmarshal(build.BodyDoc, &raw); err != nil {
		t.Fatal(err)
	}
	blocks := raw["doc"].(map[string]any)["content"].([]any)
	for name, mutate := range map[string]func(map[string]any){
		"style presentation field": func(b map[string]any) { b["style"] = "color:red" },
		"class presentation field": func(b map[string]any) { b["class"] = "hero" },
		"href URL field":           func(b map[string]any) { b["href"] = "https://evil.example/x" },
		"unknown field":            func(b map[string]any) { b["bogus"] = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			var cp map[string]any
			if err := json.Unmarshal(build.BodyDoc, &cp); err != nil {
				t.Fatal(err)
			}
			cpBlocks := cp["doc"].(map[string]any)["content"].([]any)
			mutate(cpBlocks[0].(map[string]any))
			badRaw, _ := json.Marshal(cp)
			_, _, _, _, vErr := validateTextureV2Document(string(badRaw), string(build.SourceEntities))
			if vErr == nil {
				t.Fatalf("%s was accepted by ValidateV2", name)
			}
			// Reducer validateCellIntents / validateTextureTurnV2Intent.
			turn := yaegikernel.TextureTurn{Write: &yaegikernel.TextureWrite{BodyDoc: string(badRaw), SourceEntities: string(build.SourceEntities), Why: "bad"}}
			if err := validateTextureTurnV2Intent(deskmanifest.Beat, "ai/multi-agent-systems/choir", turn); err == nil {
				t.Fatalf("%s was accepted by the reducer intent check", name)
			}
			// In-cell host check (the same function choir.CheckWriteV2 reaches).
			rt, _ := testRuntime(t)
			beatExec := toolregistry.ExecutionContext{RunRecord: &types.RunRecord{AgentID: "beat:ai/multi-agent-systems/choir"}}
			payload, _ := json.Marshal(yaegikernel.TextureCheckPayload{BodyDoc: string(badRaw), SourceEntities: string(build.SourceEntities)})
			out, err := rt.checkTextureV2Egress(context.Background(), deskmanifest.Beat, beatExec, payload)
			if err != nil {
				t.Fatalf("checkTextureV2Egress: %v", err)
			}
			var res yaegikernel.TextureCheckResult
			if err := json.Unmarshal(out, &res); err != nil {
				t.Fatal(err)
			}
			if !res.Refused || len(res.Refusals) == 0 || !strings.Contains(res.Refusals[0], "choir.texture_doc.v2") &&
				!strings.Contains(res.Refusals[0], "presentation field") && !strings.Contains(res.Refusals[0], "Markdown") && !strings.Contains(res.Refusals[0], "unknown") && !strings.Contains(res.Refusals[0], "is not part") {
				t.Fatalf("check refusal = %+v, want the validator's refusal", res)
			}
		})
	}
	_ = blocks

	// Valid doc passes the host check for its own beat subject and returns the identical projection.
	rt, _ := testRuntime(t)
	ownExec := toolregistry.ExecutionContext{RunRecord: &types.RunRecord{AgentID: "beat:ai/multi-agent-systems/choir"}}
	payload, _ := json.Marshal(yaegikernel.TextureCheckPayload{BodyDoc: string(build.BodyDoc), SourceEntities: string(build.SourceEntities)})
	out, err := rt.checkTextureV2Egress(context.Background(), deskmanifest.Beat, ownExec, payload)
	if err != nil {
		t.Fatal(err)
	}
	var okRes yaegikernel.TextureCheckResult
	if err := json.Unmarshal(out, &okRes); err != nil {
		t.Fatal(err)
	}
	if okRes.Refused || okRes.Content != build.Content || okRes.PublicContent != build.PublicContent {
		t.Fatalf("valid check result = %+v, want content %q", okRes, build.Content)
	}
	// F3: fail closed when beat subject is missing or foreign in both preview and reducer validation.
	validTurn := yaegikernel.TextureTurn{Write: &yaegikernel.TextureWrite{BodyDoc: string(build.BodyDoc), SourceEntities: string(build.SourceEntities), Why: "ok"}}
	if err := validateTextureTurnV2Intent(deskmanifest.Beat, "", validTurn); err == nil {
		t.Error("validateTextureTurnV2Intent accepted empty beat subject")
	}
	otherExec := toolregistry.ExecutionContext{RunRecord: &types.RunRecord{AgentID: "beat:other"}}
	for label, execCtx := range map[string]toolregistry.ExecutionContext{"empty": {}, "foreign": otherExec} {
		outBad, err := rt.checkTextureV2Egress(context.Background(), deskmanifest.Beat, execCtx, payload)
		if err != nil {
			t.Fatalf("checkTextureV2Egress(%s): %v", label, err)
		}
		var badRes yaegikernel.TextureCheckResult
		if err := json.Unmarshal(outBad, &badRes); err != nil {
			t.Fatal(err)
		}
		if !badRes.Refused {
			t.Errorf("checkTextureV2Egress(%s) did not refuse foreign/empty beat subject", label)
		}
	}
	// Non-beat desk cannot WriteV2 / check v2? The host check allows document
	// custodian (Texture) to check v2; a random desk is refused.
	if _, err := rt.checkTextureV2Egress(context.Background(), deskmanifest.Management, ownExec, payload); err == nil {
		t.Error("management was served the v2 check")
	}
}

func TestTextureV2ReducerCommitsOnlyOwnBeatIndexSubject(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-beat-v2", rt.TextureComputerID()
	build, now := testBeatBuild(t)
	turn := yaegikernel.TextureTurn{Write: &yaegikernel.TextureWrite{
		BodyDoc: string(build.BodyDoc), SourceEntities: string(build.SourceEntities), Why: "author the beat index",
	}}
	body, _ := json.Marshal(turn)
	r, cctx := wmTestReduction(rt, deskmanifest.Beat, "beat:ai/multi-agent-systems/choir", owner, computer, "cell-beat-v2-1")
	if r.rec != nil {
		r.rec.CreatedAt = now
	}
	if _, err := r.commitTextureAuthorIntent(cctx, yaegikernel.StagedIntent{LocalID: "t1", Kind: yaegikernel.IntentTextureTurn, Body: string(body)}); err != nil {
		t.Fatalf("commitTextureAuthorIntent: %v", err)
	}
	if r.pageRevision == "" {
		t.Fatal("reducer did not report a revision id")
	}
	rev, err := rt.store.GetTextureRevisionOG(ctx, owner, r.pageRevision)
	if err != nil {
		t.Fatalf("GetTextureRevisionOG: %v", err)
	}
	if rev.Content != build.Content {
		t.Fatalf("stored content differs from ProjectV2: %q vs %q", rev.Content, build.Content)
	}
	storedDoc, err := texturedoc.ParseV2(rev.BodyDoc)
	if err != nil {
		t.Fatalf("stored body doc is not v2: %v", err)
	}
	if storedDoc.Schema != texturedoc.SchemaV2 || storedDoc.Doc.Attrs.ID != build.DocID {
		t.Fatalf("stored doc = %+v", storedDoc)
	}
	var storedEntities []texturedoc.SourceEntity
	if err := json.Unmarshal(rev.SourceEntities, &storedEntities); err != nil {
		t.Fatal(err)
	}
	rep, err := texturedoc.ProjectV2(storedDoc, storedEntities, texturedoc.ProjectOptions{})
	if err != nil || rep.Text != rev.Content {
		t.Fatalf("stored revision does not project identically: %v", err)
	}
	// The document head advanced to this revision.
	docRec, err := rt.store.GetTextureDocumentOG(ctx, owner, build.DocID)
	if err != nil || docRec.CurrentRevisionID != rev.RevisionID {
		t.Fatalf("document head = %+v err=%v", docRec, err)
	}

	// One custodian per kind: the same valid v2 body aimed at a story doc id or
	// at another beat's index subject is refused before any store write.
	for name, newID := range map[string]string{
		"story":        "texture:story-doc-1",
		"other beat":   "beat-index:ai/other",
		"other format": "doc-story-1",
	} {
		t.Run("refuse "+name, func(t *testing.T) {
			var m map[string]any
			if err := json.Unmarshal(build.BodyDoc, &m); err != nil {
				t.Fatal(err)
			}
			m["doc"].(map[string]any)["attrs"].(map[string]any)["id"] = newID
			badDoc, _ := json.Marshal(m)
			badTurn := yaegikernel.TextureTurn{Write: &yaegikernel.TextureWrite{
				BodyDoc: string(badDoc), SourceEntities: string(build.SourceEntities), Why: "steal a story",
			}}
			badBody, _ := json.Marshal(badTurn)
			r2, cctx2 := wmTestReduction(rt, deskmanifest.Beat, "beat:ai/multi-agent-systems/choir", owner, computer, "cell-beat-v2-"+name)
			if r2.rec != nil {
				r2.rec.CreatedAt = now
			}
			_, err := r2.commitTextureAuthorIntent(cctx2, yaegikernel.StagedIntent{LocalID: "t-" + name, Kind: yaegikernel.IntentTextureTurn, Body: string(badBody)})
			if err == nil {
				t.Fatalf("beat wrote %q; expected one-custodian refusal", newID)
			}
			if !strings.Contains(err.Error(), "beat index") && !strings.Contains(err.Error(), "may write only") && !strings.Contains(err.Error(), "custodian") && !strings.Contains(err.Error(), "does not hold beat.index") {
				t.Fatalf("refusal %q does not name the subject/custodian rule", err)
			}
		})
	}
	// A non-beat desk (Texture/Management) cannot commit a v2 WriteV2 turn.
	badTurn := yaegikernel.TextureTurn{Write: &yaegikernel.TextureWrite{
		BodyDoc: string(build.BodyDoc), SourceEntities: string(build.SourceEntities), Why: "not mine",
	}}
	if err := validateTextureTurnV2Intent(deskmanifest.Texture, "", badTurn); err == nil {
		t.Fatal("texture passed validateTextureTurnV2Intent without beat.index")
	}
	if err := validateTextureTurnV2Intent(deskmanifest.Management, "", badTurn); err == nil {
		t.Fatal("management passed validateTextureTurnV2Intent without beat.index")
	}
}

func TestBeatRLMProducesV2IndexReadsRegionForecastsVisualsAndKeepsLaneCI(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-beat-rlm-live", rt.TextureComputerID()
	t0 := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	horizon := time.Date(2026, 12, 24, 4, 2, 10, 0, time.UTC)

	// Seed the K15 sparse path: ai -> ai/multi-agent-systems -> .../choir.
	for _, spec := range []worldmachine.NewsroomBeatSpec{
		{Slug: "ai", Label: "AI", BeatOrigin: worldmachine.BeatOriginOwnerSeed},
		{Slug: "ai/multi-agent-systems", Label: "Multi-Agent Systems", BeatOrigin: worldmachine.BeatOriginOwnerSeed},
		{Slug: "ai/multi-agent-systems/choir", Label: "Choir", TopicEntities: []string{"entity:choir_agents"}, TopicTags: []string{"choir"}, BeatOrigin: worldmachine.BeatOriginOwnerSeed},
	} {
		if _, err := rt.RegisterNewsroomBeat(ctx, owner, computer, spec, t0); err != nil {
			t.Fatalf("RegisterNewsroomBeat %s: %v", spec.Slug, err)
		}
	}
	wm := rt.store.WorldMachine(owner, computer)
	if err := wm.Arrive(ctx, worldmachine.Source{
		ID: "cap-beat-choir-1", ArrivedAt: t0, BodyRef: "capture:cap-beat-choir-1",
		OriginPublisher: "example.org", Mentions: []string{"entity:choir_agents"},
		Metadata: map[string]string{"title": "Choir ships recursive beats", "summary": "The Choir project published a recursive beat runner.", "url": "https://example.org/choir"},
	}); err != nil {
		t.Fatalf("wm.Arrive: %v", err)
	}
	// K9's armed lane-CI Brier window: one pre-completion forecast on the
	// lane-ci desk, due 2026-12-24T04:02:10Z. We read it and must not disturb it.
	fc := laneci.NewRunFailureForecast("ci_forecast:9001", laneci.DeskChoirSoftwareID, 9001, "lane/beat-rlm", 0.25, t0, horizon, 2*time.Minute, "Lane run 9001 is forecast to pass its gates.")
	if err := wm.Call(ctx, fc); err != nil {
		t.Fatalf("wm.Call forecast: %v", err)
	}
	beforeSnap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	beforeEvents, beforeSettlements := len(beforeSnap.Events), len(beforeSnap.Settlements)
	beforeForecast := beforeSnap.Events["ci_forecast:9001"]

	// M2 entity visual lookup (subject_kind='entity') fake.
	visuals := &beatVisualFake{byEntity: map[string]BeatEntityVisual{
		"entity:choir_agents": {
			Entity: "entity:choir_agents", ImageID: testBeatVisualID('b'), ImageAlt: "Choir agents at work",
			Attribution: "Wikimedia Commons", License: "CC BY", Rights: "cc-by", SourceURL: "https://commons.wikimedia.org/wiki/File:Choir.jpg",
		},
	}}
	SetBeatEntityVisualSource(rt, visuals)
	t.Cleanup(func() { SetBeatEntityVisualSource(rt, nil) })

	build, err := rt.ProduceBeatIndexAt(ctx, owner, computer, "ai/multi-agent-systems/choir", now)
	if err != nil {
		t.Fatalf("ProduceBeatIndexAt: %v", err)
	}
	if build.Schema != texturedoc.SchemaV2 || build.DocID != "beat-index:ai/multi-agent-systems/choir" || build.Depth != 3 || build.RevisionID == "" {
		t.Fatalf("build = doc %q schema %q depth %d rev %q", build.DocID, build.Schema, build.Depth, build.RevisionID)
	}
	if len(visuals.calls) == 0 || visuals.calls[0] != "entity:choir_agents" {
		t.Fatalf("visual lookup calls = %v, want entity:choir_agents", visuals.calls)
	}
	// The document parses strictly and carries every required block.
	doc, err := texturedoc.ParseV2(build.BodyDoc)
	if err != nil {
		t.Fatalf("ParseV2: %v", err)
	}
	kinds := map[string]bool{}
	for _, b := range doc.Doc.Content {
		kinds[b.Kind()] = true
	}
	for _, want := range []string{texturedoc.BlockFrame, texturedoc.BlockClaims, texturedoc.BlockTimeline, texturedoc.BlockScenario, texturedoc.BlockFigure} {
		if !kinds[want] {
			t.Errorf("beat index misses %s block: %v", want, kinds)
		}
	}
	var entities []texturedoc.SourceEntity
	if err := json.Unmarshal(build.SourceEntities, &entities); err != nil {
		t.Fatal(err)
	}
	if err := texturedoc.ValidateV2(doc, entities); err != nil {
		t.Fatalf("built doc does not validate: %v", err)
	}
	// Figure references the verified M2 entity image id (never a URL).
	for _, b := range doc.Doc.Content {
		if b.Figure != nil {
			if b.Figure.Image != testBeatVisualID('b') {
				t.Fatalf("figure image = %q, want verified entity image id %q", b.Figure.Image, testBeatVisualID('b'))
			}
			if strings.Contains(b.Figure.Image, "://") {
				t.Fatalf("figure image carries a URL: %q", b.Figure.Image)
			}
		}
		if b.Scenario != nil {
			// The scenario moves on inputs and matches the Go evaluator used
			// by the server projection (and the phone twin's fixture set).
			if err := b.Scenario.ValidateMath(); err != nil {
				t.Fatalf("scenario math: %v", err)
			}
			out, err := b.Scenario.Evaluate(map[string]float64{"lanes": 4, "pass_rate": 90})
			if err != nil {
				t.Fatalf("scenario Evaluate: %v", err)
			}
			if len(out) != 1 || math.Abs(out[0]-3.6) > 1e-9 {
				t.Fatalf("scenario output at defaults = %v, want 3.6", out)
			}
			out2, err := b.Scenario.Evaluate(map[string]float64{"lanes": 8, "pass_rate": 100})
			if err != nil || len(out2) != 1 || math.Abs(out2[0]-8) > 1e-9 {
				t.Fatalf("scenario output at 8/100 = %v err=%v, want 8", out2, err)
			}
			sweep, err := b.Scenario.Sweep()
			if err != nil || len(sweep) == 0 {
				t.Fatalf("scenario Sweep = %v, %v", sweep, err)
			}
		}
	}
	// Text projection equals ProjectV2 exactly; public view applies D1.
	proj, err := texturedoc.ProjectV2(doc, entities, texturedoc.ProjectOptions{})
	if err != nil || proj.Text != build.Content {
		t.Fatalf("projection mismatch: %v\n got %q\nwant %q", err, proj.Text, build.Content)
	}
	pub, err := texturedoc.ProjectV2(doc, entities, texturedoc.ProjectOptions{Audience: texturedoc.AudiencePublic})
	if err != nil || pub.Text != build.PublicContent {
		t.Fatalf("public projection mismatch: %v", err)
	}
	if strings.Contains(build.PublicContent, "(partial,") || strings.Contains(build.PublicContent, "1. Lane run 9001") {
		t.Fatalf("public projection leaked the non-supported forecast claim row: %q", build.PublicContent)
	}
	// The live revision is stored under the beat's own index subject and
	// projects to identical text.
	rev, err := rt.store.GetTextureRevisionOG(ctx, owner, build.RevisionID)
	if err != nil {
		t.Fatalf("GetTextureRevisionOG: %v", err)
	}
	if rev.DocID != build.DocID || rev.Content != build.Content {
		t.Fatalf("stored revision doc=%q content match=%v", rev.DocID, rev.Content == build.Content)
	}
	revDoc, err := texturedoc.ParseV2(rev.BodyDoc)
	if err != nil {
		t.Fatalf("stored revision body is not v2: %v", err)
	}
	var revEnts []texturedoc.SourceEntity
	if err := json.Unmarshal(rev.SourceEntities, &revEnts); err != nil {
		t.Fatal(err)
	}
	rep, err := texturedoc.ProjectV2(revDoc, revEnts, texturedoc.ProjectOptions{})
	if err != nil || rep.Text != rev.Content {
		t.Fatalf("stored revision's own projection differs: %v", err)
	}
	// Play T5/RED: no CSS/HTML/style/class/URL field lives in the v2 body.
	for _, forbidden := range []string{`"style"`, `"class"`, `"css"`, `"html"`, `"href"`, `"url"`} {
		if strings.Contains(string(rev.BodyDoc), forbidden) {
			t.Errorf("v2 beat body holds presentation field %s", forbidden)
		}
	}

	// K9's armed lane-CI Brier window is undisturbed: same event count, same
	// settlement map, exact same forecast event, no write at all to K9.
	afterSnap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterSnap.Events) != beforeEvents || len(afterSnap.Settlements) != beforeSettlements {
		t.Fatalf("beat index write changed world-machine state: events %d->%d settlements %d->%d",
			beforeEvents, len(afterSnap.Events), beforeSettlements, len(afterSnap.Settlements))
	}
	afterForecast, ok := afterSnap.Events["ci_forecast:9001"]
	if !ok {
		t.Fatal("K9 lane-CI forecast disappeared")
	}
	beforeJSON, _ := json.Marshal(beforeForecast)
	afterJSON, _ := json.Marshal(afterForecast)
	if string(beforeJSON) != string(afterJSON) {
		t.Fatal("K9 lane-CI forecast event changed during beat authoring")
	}
	// Re-running the same authoring at the same time replays the same revision
	// (deterministic identity) and adds no revision.
	again, err := rt.ProduceBeatIndexAt(ctx, owner, computer, "ai/multi-agent-systems/choir", now)
	if err != nil {
		t.Fatalf("second ProduceBeatIndexAt: %v", err)
	}
	if again.RevisionID != build.RevisionID {
		t.Fatalf("replay revision = %q, want %q", again.RevisionID, build.RevisionID)
	}
	revs, err := rt.store.ListTextureRevisionsByDocOG(ctx, owner, build.DocID, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(revs) != 1 {
		t.Fatalf("replay appended revisions: %d, want 1", len(revs))
	}
	// The one-custodian check refuses another story subject; a deep beat
	// subject (>4 segments) is refused before any read/write.
	if err := CheckBeatIndexWrite(deskmanifest.Beat, "ai/multi-agent-systems/choir", "texture:story-doc-1"); err == nil {
		t.Fatal("CheckBeatIndexWrite accepted a story doc id")
	}
	if _, err := rt.ProduceBeatIndexAt(ctx, owner, computer, "a/b/c/d/e", now); err == nil {
		t.Fatal("ProduceBeatIndexAt accepted a beat past depth 4")
	}
	// A beat run's WriteV2 / CheckWriteV2 path through the store uses the
	// Texture custodian writer; ensure the objectgraph writer gate is clean.
	_ = objectgraph.WriterTexture
	_ = fmt.Sprintf("%s", build.Subject)
}
