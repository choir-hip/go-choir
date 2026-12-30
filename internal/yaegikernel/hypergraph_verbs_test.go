package yaegikernel

// Failure list: a grantless export or direct call, a private selector, wrong
// action or selector, and zero, negative or excessive limits crossing the broker.

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
)

func TestHypergraphVerbs(t *testing.T) {
	for _, role := range deskmanifest.Names() {
		d, _ := deskmanifest.Lookup(role)
		b, issuer := newTestBroker(t)
		s, err := NewChoirScope(b, issuer, "c1", "act1", 1, role, "")
		if err != nil {
			t.Fatal(err)
		}
		for name, call := range map[string]func(string, int) (JSON, error){"ClaimLedger": s.ClaimLedger, "ConceptHistory": s.ConceptHistory} {
			_, exported := s.ChoirExports()["choir/choir"][name]
			if exported != d.HasGrant("desk.cast.read") {
				t.Fatal(role, name, exported)
			}
			calls := 0
			var got ReadDeskCastPayload
			b.SetEgress(func(_ context.Context, a BrokerAction, raw json.RawMessage) (json.RawMessage, error) {
				calls++
				if a != ActionReadDeskCast || json.Unmarshal(raw, &got) != nil {
					t.Fatal(a, string(raw))
				}
				return json.RawMessage(`{"warm":false}`), nil
			})
			if _, err := call("owner_private:mail", 1); err == nil || calls != 0 {
				t.Fatal(role, name, err)
			}
			for n, want := range map[int]int{-1: 10, 0: 10, 4: 4, 26: 25} {
				for _, id := range []string{"", "x"} {
					got = ReadDeskCastPayload{}
					out, err := call(id, n)
					if !exported {
						if err == nil || calls != 0 {
							t.Fatal(role, name)
						}
						continue
					}
					if err != nil || string(out) != `{"warm":false}` || got != (ReadDeskCastPayload{Factor: name, EntityID: id, RevisionRef: strconv.Itoa(want)}) {
						t.Fatal(role, name, got, err)
					}
				}
			}
		}
	}
}
