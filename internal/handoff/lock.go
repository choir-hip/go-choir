//go:build unix

package handoff

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
	"time"
)

// DefaultLockPath is the host's change lock: the lock file of the deploy
// wrapper's gate floor (scripts/node-b-ci-gate: floor_file=/var/lib/go-choir/ci-gate-floor,
// lock_gate opens "${floor_file}.lock" for append and takes an exclusive flock
// on it). An operation of this program takes the SAME file the SAME way, so a
// deploy and an operation never overlap and the kernel frees the lock when its
// holder dies (8.2, F94, measurement line 10).
const DefaultLockPath = "/var/lib/go-choir/ci-gate-floor.lock"

// ErrLockBusy is returned when the lock is held and the wait ran out.
// ErrLockUnknown is returned by LockHeld where the holder cannot be seen without touching the lock.
var ErrLockUnknown = errors.New("whether the host lock is held cannot be told here without taking it")

var ErrLockBusy = errors.New("the host's change lock is held")

// Lock is the host's change lock held by this process. The descriptor is
// opened close-on-exec (Go's os.OpenFile always does) so that no child (the
// private PostgreSQL, a private namespace, a shell the operation starts)
// inherits it: a killed operation's children must not keep a deploy waiting.
type Lock struct {
	f    *os.File
	self *Lock // the address this value was made at: a copy of the struct is not the lock
	path string
}

// AcquireLock takes the exclusive lock on path: the file is opened for append
// and created if it is absent, as the wrapper does, and flock'd LOCK_EX. wait
// is the bounded wait: zero tries once and returns ErrLockBusy at once. The
// wait is a poll of the non-blocking call (flock has no timeout), 25 ms apart.
func AcquireLock(path string, wait time.Duration) (*Lock, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the host lock %s: %w", path, err)
	}
	deadline := time.Now().Add(wait)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			lk := &Lock{f: f, path: path}
			lk.self = lk
			return lk, nil
		}
		if err != syscall.EWOULDBLOCK && err != syscall.EINTR {
			f.Close()
			return nil, fmt.Errorf("flock %s: %w", path, err)
		}
		if !time.Now().Before(deadline) {
			f.Close()
			return nil, fmt.Errorf("%w: %s (waited %s)", ErrLockBusy, path, wait)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// Close releases the lock. A process that dies without calling it releases it
// anyway: the kernel does.
func (l *Lock) Close() error {
	if l == nil || l.f == nil {
		return nil
	}
	err := l.f.Close() // closing the only descriptor of the open file description drops the flock
	l.f = nil
	return err
}

// CloseOnExec reports whether the lock's descriptor has FD_CLOEXEC (a test
// asserts it; m0 asserts the lock is held close-on-exec).
func (l *Lock) CloseOnExec() (bool, error) {
	rc, err := l.f.SyscallConn()
	if err != nil {
		return false, err
	}
	var flags uintptr
	var ferr error
	if err := rc.Control(func(fd uintptr) {
		flags, _, ferr = fcntlGetFD(fd)
	}); err != nil {
		return false, err
	}
	if ferr != nil {
		return false, ferr
	}
	return flags&syscall.FD_CLOEXEC != 0, nil
}

// LockHeld reports whether some open file description holds the lock on path, WITHOUT taking it: any probe that
// takes a flock, even a shared one for an instant, can make a concurrent `flock -x -n` (the deploy wrapper, wait
// zero) refuse "gate busy". On Linux it reads /proc/locks (the kernel's table of flocks) for the file's inode. Where
// there is no such table it returns ErrLockUnknown: status prints "unknown" and takes nothing.
func LockHeld(path string) (bool, error) {
	if runtime.GOOS != "linux" {
		return false, ErrLockUnknown
	}
	fi, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return false, ErrLockUnknown
	}
	b, err := os.ReadFile("/proc/locks")
	if err != nil {
		return false, ErrLockUnknown
	}
	return procLocksHolds(string(b), uint64(st.Ino)), nil
}

// procLocksHolds reads the text of /proc/locks: a FLOCK entry on the inode (any mode: a shared holder keeps an
// exclusive taker out too). The fifth field is major:minor:inode.
func procLocksHolds(text string, inode uint64) bool {
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || f[1] != "FLOCK" {
			continue
		}
		parts := strings.Split(f[5], ":")
		if len(parts) != 3 {
			continue
		}
		if n, err := strconv.ParseUint(parts[2], 10, 64); err == nil && n == inode {
			return true
		}
	}
	return false
}

// Held reports whether l is a lock this process holds: made by AcquireLock (not a copy of the value), not closed.
func (l *Lock) Held() bool {
	if l == nil || l.f == nil || l.self != l {
		return false
	}
	_, err := l.f.Stat()
	return err == nil
}

// holds is the proof a write needs: l is held and is THE lock file (by device and inode) of this host.
func (l *Lock) holds(lockFile string) error {
	if !l.Held() {
		return refuse(ReasonNoLock, "the handoff file is written only with the host's change lock held by this process")
	}
	if lockFile == "" {
		return refuse(ReasonNoLock, "the store names no lock file: the lock cannot be told from another")
	}
	a, err1 := l.f.Stat()
	b, err2 := os.Stat(lockFile)
	if err1 != nil || err2 != nil || !os.SameFile(a, b) {
		return refuse(ReasonNoLock, "the lock held is not the host's lock file %s", lockFile)
	}
	return nil
}

// LockFromDescriptor proves that descriptor fd, inherited from the caller, is the host's lock held by the caller:
// it is the lock file (by device and inode), someone holds that lock (a fresh open of the file cannot take it) and
// the holder is THIS open file description (taking it again on fd succeeds only where fd already holds it). A bare
// claim that "the lock is held" is not accepted. The returned Lock holds a duplicate of fd, which it closes when closed (fd itself stays the caller's). The Lock holds its own reference to the open file description: the host lock is released when the caller's descriptor is closed too (at process exit).
func LockFromDescriptor(fd int, lockFile string) (*Lock, error) {
	if fd < 3 {
		return nil, refuse(ReasonLockFD, "descriptor %d is not a lock descriptor", fd)
	}
	// no os.File is made for fd until the proof has succeeded: a File that is dropped on a refusal would close the
	// descriptor number when it is garbage collected, and the number may by then be another file's
	var a syscall.Stat_t
	if err := syscall.Fstat(fd, &a); err != nil {
		return nil, refuse(ReasonLockFD, "descriptor %d is not open: %v", fd, err)
	}
	// open the path once and compare the descriptor with what was opened (fstat of both), not with a stat made
	// before: the same open file is then the one probed
	p, err := os.OpenFile(lockFile, os.O_RDONLY, 0)
	if err != nil {
		return nil, refuse(ReasonLockFD, "cannot open %s: %v", lockFile, err)
	}
	var pi syscall.Stat_t
	if err := syscall.Fstat(int(p.Fd()), &pi); err != nil || a.Dev != pi.Dev || a.Ino != pi.Ino {
		p.Close()
		return nil, refuse(ReasonLockFD, "descriptor %d is not the host's lock file %s", fd, lockFile)
	}
	perr := syscall.Flock(int(p.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if perr == nil {
		syscall.Flock(int(p.Fd()), syscall.LOCK_UN)
		p.Close()
		return nil, refuse(ReasonLockFD, "nobody holds %s: descriptor %d is not a held lock", lockFile, fd)
	}
	p.Close()
	if perr != syscall.EWOULDBLOCK {
		return nil, refuse(ReasonLockFD, "probing %s: %v", lockFile, perr)
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil, refuse(ReasonLockFD, "the lock on %s is held by another open file description, not descriptor %d", lockFile, fd)
	}
	// the Lock owns a duplicate of fd (the same open file description, so the same lock): closing or collecting it
	// never closes the caller's descriptor number
	nfd, err := unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 3) // close-on-exec from the start, no window
	if err != nil {
		return nil, refuse(ReasonLockFD, "descriptor %d cannot be duplicated: %v", fd, err)
	}
	f := os.NewFile(uintptr(nfd), "lock-descriptor")
	l := &Lock{f: f, path: lockFile}
	l.self = l
	return l, nil
}
