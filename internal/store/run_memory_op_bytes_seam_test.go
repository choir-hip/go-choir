package store

import "testing"

// lowerRunMemoryEventBytes sets the byte budget of one tape event of run
// memory for the test, so no test allocates the real 16 MiB.
func lowerRunMemoryEventBytes(t *testing.T, n int) {
	t.Helper()
	old := runMemoryEventMaxBytes
	runMemoryEventMaxBytes = n
	t.Cleanup(func() { runMemoryEventMaxBytes = old })
}
