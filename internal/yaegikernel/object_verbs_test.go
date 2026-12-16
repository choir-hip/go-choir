package yaegikernel

import (
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
)

// WM2 (R30): generic direct object writes (Put, Retract, SaveEvidence) are
// retired from the REPL; read-only object verbs (Get, List) stay available to
// app desks only and remain bounded at the frame layer.
func TestDirectObjectWriteVerbsAreRetired(t *testing.T) {
	scope := &ChoirScope{desk: deskmanifest.Research}
	exports := scope.ChoirExports()["choir/choir"]
	for _, retired := range []string{"Put", "Retract", "SaveEvidence"} {
		if _, ok := exports[retired]; ok {
			t.Errorf("retired verb choir.%s is still exported", retired)
		}
		if _, ok := choirFunctionDocs[retired]; ok {
			t.Errorf("retired verb choir.%s still has a surface doc", retired)
		}
	}
	if _, err := deskmanifest.NewAppDesk(deskmanifest.AppDeskSpec{
		Name: "app:retired-probe", Verbs: []string{"Put"}, Taint: deskmanifest.TaintUntrustedInput, UID: 62965, WorkerMaxBytes: 64 << 20,
	}); err == nil {
		t.Fatal("NewAppDesk accepted retired Put verb")
	}
	if _, err := deskmanifest.NewAppDesk(deskmanifest.AppDeskSpec{
		Name: "app:retired-probe", Verbs: []string{"Retract"}, Taint: deskmanifest.TaintUntrustedInput, UID: 62966, WorkerMaxBytes: 64 << 20,
	}); err == nil {
		t.Fatal("NewAppDesk accepted retired Retract verb")
	}
}

// Only an app desk holds the read-only object verbs; a built-in desk's module
// set has none of them.
func TestOnlyAppDesksHoldTheObjectVerbs(t *testing.T) {
	for _, name := range deskmanifest.Names() {
		d, _ := deskmanifest.Lookup(name)
		if d.Kind == deskmanifest.KindApp {
			continue
		}
		for _, v := range []string{"Put", "Get", "List", "Retract"} {
			if d.HasVerb(v) {
				t.Errorf("built-in desk %s holds %s", name, v)
			}
		}
	}
	if _, _, ok := deskmanifest.VerbAction("Get"); !ok {
		t.Fatal("Get dispatches no action")
	}
}

// MA6.3: the object verbs' payload fields are bounded.
func TestObjectVerbPayloadsAreBounded(t *testing.T) {
	long := strings.Repeat("a", 129)
	for name, c := range map[string]struct {
		action  BrokerAction
		payload string
	}{
		"get kind":   {ActionObjectGet, `{"kind":"` + long + `","id":"x"}`},
		"get id":     {ActionObjectGet, `{"kind":"k","id":"` + long + `"}`},
		"list kind":  {ActionObjectList, `{"kind":"` + long + `"}`},
		"list limit": {ActionObjectList, `{"kind":"k","limit":201}`},
	} {
		if err := ValidatePayload(c.action, []byte(c.payload)); err == nil {
			t.Errorf("%s past its bound was accepted", name)
		}
	}
	if err := ValidatePayload(ActionObjectList, []byte(`{"kind":"k","limit":200}`)); err != nil {
		t.Errorf("a list at the bound: %v", err)
	}
}
