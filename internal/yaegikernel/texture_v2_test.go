package yaegikernel

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
)

// K19 T5 surface tests (failure list first):
//   - a beat or front lacks BeatSpawn / WriteV2 / CheckWriteV2, or a non-beat
//     desk (management, research, texture) exports the beat-only verbs;
//   - BeatSpawn stages nothing or every desk can call it;
//   - CheckWrite / CheckWriteV2 sends edits instead of the v2 body doc and
//     source entities, or stages a v2 check intent;
//   - WriteV2 stages a v1 edits turn or a second write in the same cell.
func beatV2Fixture(t *testing.T) (*ChoirScope, *[]TextureCheckPayload) {
	t.Helper()
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	issuer, err := NewHandleIssuer(secret)
	if err != nil {
		t.Fatal(err)
	}
	var seen []TextureCheckPayload
	broker, err := NewBroker(BrokerConfig{
		ComputerID: "computer-choir", CurrentEpoch: 1, AllowedRoot: t.TempDir(),
		Egress: func(_ context.Context, action BrokerAction, payload json.RawMessage) (json.RawMessage, error) {
			if action != ActionTextureCheck {
				t.Fatalf("unexpected action %s", action)
			}
			var p TextureCheckPayload
			if err := json.Unmarshal(payload, &p); err != nil {
				t.Fatalf("decode TextureCheckPayload: %v", err)
			}
			seen = append(seen, p)
			return json.Marshal(TextureCheckResult{Content: "projected text", PublicContent: "public text"})
		},
	}, issuer)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := NewChoirScope(broker, issuer, "computer-choir", "activation-beat", 1, deskmanifest.Beat, "")
	if err != nil {
		t.Fatal(err)
	}
	return scope, &seen
}

func TestBeatSpawnAndV2SurfaceIsOnlyFrontAndBeat(t *testing.T) {
	for _, role := range []string{deskmanifest.Front, deskmanifest.Beat} {
		exports := (&ChoirScope{desk: role}).ChoirExports()["choir/choir"]
		for _, name := range []string{"BeatSpawn", "WriteV2", "CheckWriteV2", "CheckWrite", "ReadDoc", "Wait", "Reject"} {
			if _, ok := exports[name]; !ok {
				t.Errorf("%s does not export choir.%s", role, name)
			}
		}
		if !deskmanifest.SpawnsBeats(role) || !deskmanifest.WritesBeatIndex(role) {
			t.Errorf("%s must hold beat.spawn and beat.index", role)
		}
	}
	for _, role := range []string{deskmanifest.Management, deskmanifest.Research, deskmanifest.Texture, SessionRoleResearchWeb, SessionRoleManagementTask} {
		exports := (&ChoirScope{desk: role}).ChoirExports()["choir/choir"]
		for _, denied := range []string{"BeatSpawn", "WriteV2"} {
			if _, ok := exports[denied]; ok {
				t.Errorf("%s exports beat-only choir.%s", role, denied)
			}
		}
	}
	if _, ok := (&ChoirScope{desk: deskmanifest.Texture}).ChoirExports()["choir/choir"]["CheckWriteV2"]; !ok {
		t.Error("texture holds doc.read and should export CheckWriteV2 (read-only check)")
	}
}

func TestBeatSpawnStagesRecursiveSpec(t *testing.T) {
	scope, _ := beatV2Fixture(t)
	hooks := scope.BindCell()
	hooks.Begin(SessionFrame{})
	id, err := scope.BeatSpawn(map[string]any{"slug": "multi-agent-systems/choir", "label": "Choir", "topic_tags": []string{"choir"}})
	if err != nil || id == "" {
		t.Fatalf("BeatSpawn = %q, %v", id, err)
	}
	intents := hooks.End()
	if len(intents) != 1 || intents[0].Kind != IntentBeatSpawn {
		t.Fatalf("intents = %+v, want one beat_spawn", intents)
	}
	var req BeatSpawnRequest
	if err := json.Unmarshal([]byte(intents[0].Body), &req); err != nil {
		t.Fatal(err)
	}
	if req.Slug != "multi-agent-systems/choir" || req.Label != "Choir" || len(req.TopicTags) != 1 || req.TopicTags[0] != "choir" {
		t.Fatalf("beat spawn request = %+v", req)
	}
	// An unknown field is refused and stages nothing.
	scope2, _ := beatV2Fixture(t)
	hooks2 := scope2.BindCell()
	hooks2.Begin(SessionFrame{})
	if _, err := scope2.BeatSpawn(map[string]any{"slug": "x", "bogus": true}); err == nil {
		t.Fatal("BeatSpawn accepted an unknown field")
	}
	if got := hooks2.End(); len(got) != 0 {
		t.Fatalf("refused BeatSpawn staged %+v", got)
	}
	// A non-beat desk has no BeatSpawn at all.
	scopeNo := &ChoirScope{desk: deskmanifest.Management}
	hooksNo := scopeNo.BindCell()
	hooksNo.Begin(SessionFrame{})
	if _, err := scopeNo.BeatSpawn("x"); err == nil {
		t.Fatal("management BeatSpawn succeeded")
	}
	if got := hooksNo.End(); len(got) != 0 {
		t.Fatalf("management BeatSpawn staged %+v", got)
	}
}

func TestTextureCheckWriteV2SendsBodyDocAndStagesNothing(t *testing.T) {
	scope, seen := beatV2Fixture(t)
	hooks := scope.BindCell()
	hooks.Begin(SessionFrame{})
	doc := `{"schema":"choir.texture_doc.v2"}`
	ents := `[{"source_entity_id":"src_a"}]`
	res, err := scope.CheckWriteV2(doc, ents)
	if err != nil {
		t.Fatalf("CheckWriteV2: %v", err)
	}
	if res.Content != "projected text" || res.PublicContent != "public text" || res.Refused {
		t.Fatalf("CheckWriteV2 result = %+v", res)
	}
	// CheckWrite with the v2 envelope routes to the same v2 host payload.
	envelope := `{"body_doc":` + doc + `,"source_entities":` + ents + `}`
	res2, err := scope.CheckWrite(envelope)
	if err != nil {
		t.Fatalf("CheckWrite(v2 envelope): %v", err)
	}
	if res2.Content != "projected text" {
		t.Fatalf("CheckWrite(v2 envelope) result = %+v", res2)
	}
	if got := hooks.End(); len(got) != 0 {
		t.Fatalf("v2 CheckWrite staged intents: %+v", got)
	}
	if len(*seen) != 2 || (*seen)[0].BodyDoc != doc || (*seen)[0].SourceEntities != ents || (*seen)[0].Edits != "" ||
		(*seen)[1].BodyDoc != doc || (*seen)[1].SourceEntities != ents {
		t.Fatalf("host payloads = %+v", *seen)
	}
	// Envelope with an unknown key is refused, not treated as v1.
	if _, err := scope.CheckWrite(`{"body_doc":` + doc + `,"bogus":1}`); err == nil {
		t.Fatal("CheckWrite accepted a v2 envelope with an unknown field")
	}
	// Bare v4 document routes to ActionTextureCheck like v2.
	docV4 := `{"schema":"choir.texture_doc.v4"}`
	if res4, err := scope.CheckWrite(docV4); err != nil || res4.Content != "projected text" {
		t.Fatalf("CheckWrite(v4) = %+v, %v", res4, err)
	}
	if len(*seen) != 3 || (*seen)[2].BodyDoc != docV4 || (*seen)[2].SourceEntities != "[]" {
		t.Fatalf("v4 host payload = %+v", *seen)
	}
}

func TestTextureWriteV2StagesOneV2Turn(t *testing.T) {
	scope, _ := beatV2Fixture(t)
	hooks := scope.BindCell()
	hooks.Begin(SessionFrame{})
	doc := `{"schema":"choir.texture_doc.v2"}`
	ents := `[{"source_entity_id":"src_a"}]`
	if _, err := scope.WriteV2(doc, "author the beat index", ents); err != nil {
		t.Fatalf("WriteV2: %v", err)
	}
	if _, err := scope.WriteV2(doc, "again"); err == nil {
		t.Fatal("a second WriteV2 staged")
	}
	intents := hooks.End()
	if len(intents) != 1 || intents[0].Kind != IntentTextureTurn {
		t.Fatalf("intents = %+v, want one texture_turn", intents)
	}
	var turn TextureTurn
	if err := json.Unmarshal([]byte(intents[0].Body), &turn); err != nil {
		t.Fatal(err)
	}
	if turn.Write == nil || turn.Write.BodyDoc != doc || turn.Write.SourceEntities != ents || turn.Write.Why != "author the beat index" || turn.Write.Edits != "" {
		t.Fatalf("turn = %+v write=%+v", turn, turn.Write)
	}
	// Texture (no beat.index) cannot WriteV2.
	texture := &ChoirScope{desk: deskmanifest.Texture}
	hooksT := texture.BindCell()
	hooksT.Begin(SessionFrame{})
	if _, err := texture.WriteV2(doc, "x"); err == nil || !strings.Contains(err.Error(), "WriteV2") {
		t.Fatalf("texture WriteV2 error = %v", err)
	}
	if got := hooksT.End(); len(got) != 0 {
		t.Fatalf("refused texture WriteV2 staged %+v", got)
	}
}
