//go:build unix

package handoff

import "syscall"

func fcntlGetFD(fd uintptr) (uintptr, uintptr, error) {
	r, _, e := syscall.Syscall(syscall.SYS_FCNTL, fd, syscall.F_GETFD, 0)
	if e != 0 {
		return 0, 0, e
	}
	return r, 0, nil
}
