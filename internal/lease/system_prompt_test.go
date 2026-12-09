package lease_test

import (
	"testing"

	"github.com/yusefmosiah/go-choir/internal/lease"
)

// The owner's prompt text is in no capsule's store copy and no lease opens it.
func TestSystemPromptsAreInNoCapsuleCopyAndNoLease(t *testing.T) {
	for _, k := range lease.CapsuleStoreKinds() {
		if k == "choir.system_prompt" {
			t.Fatal("the capsule store copy names choir.system_prompt")
		}
	}
	f := newFixture(t)
	if _, err := f.request("run-sp", []string{"choir.system_prompt"}, fields(0.8, 0.3)); err == nil {
		t.Fatal("a lease opened choir.system_prompt")
	}
}
