package yaegikernel

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/texturewrite"
)

// In-cell CheckWrite (K19 T2, design slice 1b). Ways it can fail, written
// before the code:
//   - CheckWrite is not on Texture's module surface or its Help doc is
//     missing/does not match the Go signature;
//   - CheckWrite stages an intent or mutates the tray (it must be read-only);
//   - the payload it sends to the host is not the script the model passed,
//     or the structured result does not reach the cell intact.
func TestTextureCheckWriteCallsHostReadOnlyAndReturnsStructuredRefusals(t *testing.T) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	issuer, err := NewHandleIssuer(secret)
	if err != nil {
		t.Fatal(err)
	}
	var askedAction BrokerAction
	var asked TextureCheckPayload
	broker, err := NewBroker(BrokerConfig{
		ComputerID: "computer-choir", CurrentEpoch: 1, AllowedRoot: t.TempDir(),
		Egress: func(_ context.Context, action BrokerAction, payload json.RawMessage) (json.RawMessage, error) {
			askedAction = action
			if err := json.Unmarshal(payload, &asked); err != nil {
				t.Fatalf("decode TextureCheckPayload: %v", err)
			}
			return json.Marshal(TextureCheckResult{
				BaseRevisionID: "rev-1",
				Refused:        true,
				Refusals:       []string{"the Write changes nothing"},
				Dropped:        []texturewrite.DroppedCitation{{BlockID: "p1", Token: `{{cite r1.c1 "q"}}`, Quote: "q"}},
				Outlets:        []string{"example.org"},
				PublishHold:    "it cites 1 outlet (example.org)",
				WordDelta:      -3,
			})
		},
	}, issuer)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := NewChoirScope(broker, issuer, "computer-choir", "activation-texture-check", 1, "texture", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := scope.ChoirExports()["choir/choir"]["CheckWrite"]; !ok {
		t.Fatal("Texture surface does not export CheckWrite")
	}
	hooks := scope.BindCell()
	hooks.Begin(SessionFrame{Doc: &DocSnapshot{DocID: "doc-1", RevisionID: "rev-1"}})
	const edits = "@replace b2\nThe court ruled on the merger."
	res, err := scope.CheckWrite(edits)
	if err != nil {
		t.Fatalf("CheckWrite: %v", err)
	}
	if askedAction != ActionTextureCheck || asked.Edits != edits {
		t.Fatalf("host call action=%s payload=%+v, want %s with the script", askedAction, asked, ActionTextureCheck)
	}
	if !res.Refused || len(res.Refusals) != 1 || res.Refusals[0] != "the Write changes nothing" {
		t.Fatalf("result refusal = %+v", res)
	}
	if len(res.Dropped) != 1 || res.Dropped[0].BlockID != "p1" || res.Outlets[0] != "example.org" || res.WordDelta != -3 ||
		!strings.Contains(res.PublishHold, "1 outlet") || res.BaseRevisionID != "rev-1" {
		t.Fatalf("result = %+v", res)
	}
	if got := hooks.End(); len(got) != 0 {
		t.Fatalf("CheckWrite staged %d intents: %+v", len(got), got)
	}
}

func TestTextureCheckWriteIsNotOnOtherDesks(t *testing.T) {
	for _, role := range []string{"management", "research", "engineering", SessionRoleResearchWeb, SessionRoleManagementTask} {
		scope := &ChoirScope{desk: role}
		if _, ok := scope.ChoirExports()["choir/choir"]["CheckWrite"]; ok {
			t.Errorf("desk %q exports CheckWrite; only Texture holds doc.read", role)
		}
	}
}
