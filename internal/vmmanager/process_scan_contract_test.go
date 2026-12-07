package vmmanager

import "testing"

// The contract the first start of a home reads (cmd/vmctl/former_site_start.go): a
// scan that found no Firecracker process is a non-nil empty map, and nil is what
// LiveFirecrackerVMs returns when /proc could not be read ("not scanned").
func TestAScanThatFindsNothingIsAnEmptyMapNotNil(t *testing.T) {
	if got := firecrackerVMIDsFromEntries(nil); got == nil || len(got) != 0 {
		t.Fatalf("firecrackerVMIDsFromEntries(nil) = %#v, want an empty non-nil map", got)
	}
}
