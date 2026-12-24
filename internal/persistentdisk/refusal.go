package persistentdisk

import (
	"errors"
	"os"
	"syscall"
)

// A computer whose persistent disk refuses every write cannot be asked to
// prepare its own restart: the marker is a file on that disk (2026-12-23: a
// full host disk left three guests with read-only file systems for 12 hours).
// The guest says so with these, and the host reads them.

// RefusalReason is the guest's typed reason, in its planned-restart answer,
// that its persistent disk is read-only.
const RefusalReason = "persistent_disk_unwritable"

// HealthRefusalField is the /health field that carries "EROFS" in the same
// state, absent while the disk takes writes or the answer is unknown.
const HealthRefusalField = "persistent_disk_refuses_writes"

// WriteRefusal is "EROFS" when err says the file system is read-only, which a
// restart can clear, and "" otherwise. ENOSPC is not one: a restart does not
// free a full disk. EIO is not one: it can be a single failed operation on a
// disk that still takes writes.
func WriteRefusal(err error) string {
	if errors.Is(err, syscall.EROFS) {
		return "EROFS"
	}
	return ""
}

// ProbeWrite creates an empty file under a new name in dir and removes it. A
// read-only file system refuses the create, so the create is the whole test;
// nothing already in dir is opened, followed or truncated.
func ProbeWrite(dir string) error {
	f, err := os.CreateTemp(dir, ".write-probe-*")
	if err != nil {
		return err
	}
	return errors.Join(f.Close(), os.Remove(f.Name()))
}
