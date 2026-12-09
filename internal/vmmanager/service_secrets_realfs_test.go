package vmmanager

// The real-filesystem proof of the secrets disk (W2), for a Linux box as root:
//
//	CHOIR_W2_REAL_MKFS=1 go test ./internal/vmmanager -run TestW2RealMkfsDisk -count=1 -v
//
// It builds the disk with the real mkfs.ext4 -d (e2fsprogs on PATH, or
// VM_MKFS_EXT4_BIN), loop-mounts it read-only and checks the label, that exactly
// the named files are there, owner root, mode 0400, the root directory's mode,
// and that the mount refuses a write. Without the variable it does nothing: it
// needs root, a loop device, mkfs.ext4, blkid and setpriv, which the Mac lacks.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestW2RealMkfsDisk(t *testing.T) {
	if os.Getenv("CHOIR_W2_REAL_MKFS") != "1" {
		t.Skip("set CHOIR_W2_REAL_MKFS=1 on a Linux box as root")
	}
	if os.Geteuid() != 0 {
		t.Fatal("CHOIR_W2_REAL_MKFS needs root")
	}
	s := newSecFix(t)
	s.mgr.cfg.MkfsExt4Path = "mkfs.ext4"
	if v := os.Getenv("VM_MKFS_EXT4_BIN"); v != "" {
		s.mgr.cfg.MkfsExt4Path = v
	}
	// the real debugfs, not newSecFix's stand-in (which prints a canned 0700 and changes nothing): the
	// image root stays at mke2fs's 0755 unless the code under test really sets and reads back 0700
	s.mgr.cfg.DebugfsPath = "debugfs"
	if v := os.Getenv("VM_DEBUGFS_BIN"); v != "" {
		s.mgr.cfg.DebugfsPath = v
	}
	s.mgr.serviceSecretsOwnerUID = 0
	s.mgr.chownFn = func(p string, u, g int) error { return os.Chown(p, u, g) }
	// The sources are 0600 (W2 admits a root file with no group or other bit), so the
	// 0400 read back below is the code's own mode on the copy, not the fixture's.
	s.put("alpha-key", "alpha-"+w2Canary, 0o600)
	s.put("beta-key", "beta-"+w2Canary, 0o600)
	s.put("not-named", "x", 0o400)
	cfg := s.cfgWith("alpha-key", "beta-key")
	if err := s.mgr.CreateServiceDataImage(cfg); err != nil {
		t.Fatal(err)
	}
	img := s.imgPath()
	if out, err := exec.Command("blkid", "-o", "value", "-s", "LABEL", img).CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "CHOIR_SVCSEC" {
		t.Fatalf("label = %q, %v", out, err)
	}
	mnt := t.TempDir()
	if out, err := exec.Command("mount", "-o", "loop,ro,nodev,nosuid,noexec", img, mnt).CombinedOutput(); err != nil {
		t.Fatalf("mount: %v %s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("umount", mnt).Run() })
	entries, err := os.ReadDir(mnt)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if e.Name() != "lost+found" {
			names = append(names, e.Name())
		}
	}
	if strings.Join(names, ",") != "alpha-key,beta-key" {
		t.Fatalf("files on the disk: %v", names)
	}
	for _, n := range names {
		info, _ := os.Stat(filepath.Join(mnt, n))
		st := info.Sys().(*syscall.Stat_t)
		if st.Uid != 0 || st.Gid != 0 || info.Mode().Perm() != 0o400 {
			t.Errorf("%s: uid %d gid %d mode %v, want root 0400", n, st.Uid, st.Gid, info.Mode())
		}
	}
	rootInfo, _ := os.Stat(mnt)
	rst := rootInfo.Sys().(*syscall.Stat_t)
	// The decision: the image's root is 0700 root (what the staging directory is),
	// and the guest's health responder runs as root (nix/service-guest.nix, E12), so
	// the two agree; a non-root user can read nothing.
	if rootInfo.Mode().Perm() != 0o700 || rst.Uid != 0 || rst.Gid != 0 {
		t.Errorf("root directory of the image: mode %v uid %d gid %d, want 0700 root", rootInfo.Mode().Perm(), rst.Uid, rst.Gid)
	}
	for _, n := range names {
		p := filepath.Join(mnt, n)
		if out, err := exec.Command("cat", p).CombinedOutput(); err != nil || !strings.Contains(string(out), w2Canary) {
			t.Errorf("root cannot read %s: %v", n, err)
		}
		for _, who := range [][]string{{"--reuid=65534", "--regid=65534", "--clear-groups"}} {
			args := append(append([]string{}, who...), "cat", p)
			if out, err := exec.Command("setpriv", args...).CombinedOutput(); err == nil || strings.Contains(string(out), w2Canary) {
				t.Errorf("a non-root user read %s (err %v)", n, err)
			}
		}
	}
	if out, err := exec.Command("setpriv", "--reuid=65534", "--regid=65534", "--clear-groups", "ls", mnt).CombinedOutput(); err == nil {
		t.Errorf("a non-root user listed the secrets root: %s", out)
	}
	if err := os.WriteFile(filepath.Join(mnt, "new"), []byte("x"), 0o600); err == nil {
		t.Fatal("the read-only mount accepted a write")
	}
}
