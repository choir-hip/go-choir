//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd

package vmctl

import (
	"os"
	"time"
)

func statCtime(info os.FileInfo) (time.Time, bool) {
	return time.Time{}, false
}
