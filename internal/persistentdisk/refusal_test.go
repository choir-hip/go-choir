package persistentdisk

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Ways this could fail, written first: an error other than a read-only file
// system counts as a refusal (one EIO, a full disk); the probe truncates or
// follows what is already in the directory, or leaves a file behind.
func TestOnlyAReadOnlyFileSystemIsARefusal(t *testing.T) {
	if got := WriteRefusal(&os.PathError{Op: "open", Path: "p", Err: syscall.EROFS}); got != "EROFS" {
		t.Fatalf("EROFS = %q", got)
	}
	for _, errno := range []error{syscall.EIO, syscall.ENOSPC, syscall.EDQUOT, syscall.EACCES, nil} {
		if got := WriteRefusal(errno); got != "" {
			t.Errorf("%v = %q, want no refusal", errno, got)
		}
	}
}

func TestProbeWriteTouchesNothingThatIsThere(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "target")
	for _, f := range []string{target, filepath.Join(dir, ".write-probe.keep")} {
		if err := os.WriteFile(f, []byte("kept"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(target, filepath.Join(dir, ".write-probe")); err != nil {
		t.Fatal(err)
	}
	if err := ProbeWrite(dir); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{target, filepath.Join(dir, ".write-probe.keep")} {
		if raw, err := os.ReadFile(f); err != nil || string(raw) != "kept" {
			t.Fatalf("%s = %q, %v: the probe wrote to it", f, raw, err)
		}
	}
	if left, _ := os.ReadDir(dir); len(left) != 2 {
		t.Fatalf("after the probe: %v", left)
	}
}
