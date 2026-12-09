package jobqueue

import (
	"fmt"
	"syscall"
)

// freeBytes is the space an unprivileged writer can still use on the volume
// holding path.
func freeBytes(path string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, fmt.Errorf("jobqueue: statfs %s: %w", path, err)
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}
