package yaegikernel

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
)

func TestSpeakerDependabilityUsesOnlyCastRead(t *testing.T) {
	for _, role := range deskmanifest.Names() {
		d, _ := deskmanifest.Lookup(role)
		broker, issuer := newTestBroker(t)
		scope, err := NewChoirScope(broker, issuer, "c1", "act1", 1, role, "")
		if err != nil {
			t.Fatal(err)
		}
		_, exported := scope.ChoirExports()["choir/choir"]["SpeakerDependability"]
		if exported != d.HasGrant("desk.cast.read") {
			t.Fatalf("%s export=%t", role, exported)
		}
		calls := 0
		broker.SetEgress(func(_ context.Context, a BrokerAction, raw json.RawMessage) (json.RawMessage, error) {
			calls++
			if a != ActionReadDeskCast || string(raw) != `{"entity_id":"speaker"}` {
				t.Fatal(a, string(raw))
			}
			return json.RawMessage(`{"entity_id":"speaker"}`), nil
		})
		if _, err := scope.SpeakerDependability("owner_private:mail"); err == nil {
			t.Fatal(role)
		}
		out, err := scope.SpeakerDependability("speaker")
		if exported && (err != nil || calls != 1 || string(out) != `{"entity_id":"speaker"}`) || !exported && (err == nil || calls != 0) {
			t.Fatal(role, out, err, calls)
		}
	}
}
