//go:build darwin || freebsd || netbsd || openbsd

package vmctl

import (
	"os"
	"syscall"
	"time"
)

func statCtime(info os.FileInfo) (time.Time, bool) {
	if info == nil {
		return time.Time{}, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return time.Time{}, false
	}
	return time.Unix(int64(st.Ctimespec.Sec), int64(st.Ctimespec.Nsec)), true
}
