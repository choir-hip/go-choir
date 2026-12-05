package vmmanager

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// StoredBootEpoch is the number ReserveBootEpoch last wrote, zero before any,
// read without the VM's operation lock (a boot holds that lock while it runs)
// and never a half-written file.
func TestStoredBootEpochIsTheLastReservedAndNeedsNoOperationLock(t *testing.T) {
	m := &Manager{cfg: ManagerConfig{StateDir: t.TempDir()}, vmOps: make(map[string]*sync.Mutex)}
	if _, err := m.StoredBootEpoch(" "); err == nil {
		t.Fatal("an empty VM id was accepted")
	}
	if got, err := m.StoredBootEpoch("vm-a"); err != nil || got != 0 {
		t.Fatalf("before any reservation: %d, %v; want 0, nil", got, err)
	}
	for _, min := range []int64{0, 0, 40} {
		if _, err := m.ReserveBootEpoch("vm-a", min); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := m.StoredBootEpoch("vm-a"); err != nil || got != 40 {
		t.Fatalf("after reserving 1, 2, 40: %d, %v", got, err)
	}
	// With the operation lock held, as during a boot, the read still answers.
	unlock := m.lockVMOperation("vm-a")
	done := make(chan int64, 1)
	go func() { got, _ := m.StoredBootEpoch("vm-a"); done <- got }()
	if got := <-done; got != 40 {
		t.Fatalf("read under a held operation lock = %d", got)
	}
	unlock()
	// A file that is not a number is an error, not zero.
	if err := os.WriteFile(filepath.Join(m.cfg.StateDir, "vm-a", "epoch"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := m.StoredBootEpoch("vm-a"); err == nil {
		t.Fatalf("an unreadable epoch file read as %d", got)
	}
}

// Readers racing a writer see only whole numbers that were written.
func TestStoredBootEpochNeverReadsAHalfWrittenNumber(t *testing.T) {
	m := &Manager{cfg: ManagerConfig{StateDir: t.TempDir()}, vmOps: make(map[string]*sync.Mutex)}
	if _, err := m.ReserveBootEpoch("vm-b", 1000000); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	stop := make(chan struct{})
	bad := make(chan int64, 1)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				got, err := m.StoredBootEpoch("vm-b")
				if err != nil || got < 1000000 {
					select {
					case bad <- got:
					default:
					}
					return
				}
			}
		}()
	}
	for i := 0; i < 400; i++ {
		if _, err := m.ReserveBootEpoch("vm-b", 0); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	wg.Wait()
	select {
	case got := <-bad:
		t.Fatalf("a reader saw %d (or an error) while the writer wrote numbers from 1000000 up", got)
	default:
	}
}
