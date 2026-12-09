package store

// LowerRunMemoryEventMaxBytesForTest sets the byte budget of one tape event of
// run memory and returns the function that restores it. It exists so a test
// in another package can split a small batch into several events without
// writing 16 MiB; no production code calls it. Tests that call it must not run
// in parallel with another test that writes run memory.
func LowerRunMemoryEventMaxBytesForTest(n int) (restore func()) {
	old := runMemoryEventMaxBytes
	runMemoryEventMaxBytes = n
	return func() { runMemoryEventMaxBytes = old }
}
