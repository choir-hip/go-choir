//go:build unix

package handoff

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func umaskSet(m int) int { return syscall.Umask(m) }

func TestFileMode(t *testing.T) {
	dir := t.TempDir()
	old := umaskSet(0o077)
	defer umaskSet(old)
	s := &Store{FS: OSFS{}, P: RolePaths(dir), Me: me, LockFile: tlPath}
	if _, err := s.writeNow(tl, homeFile(1), WriteOpts{}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{Copy1Name, Copy2Name} {
		fi, err := os.Stat(filepath.Join(dir, n))
		if err != nil || fi.Mode().Perm() != 0o644 {
			t.Fatalf("%s: %v %v", n, fi, err)
		}
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.Contains(e.Name(), ".tmp") {
			t.Fatalf("a temporary file is left: %s", e.Name())
		}
	}
	if r := s.Read(); !r.Healthy() {
		t.Fatalf("real files: %+v", r)
	}
}
