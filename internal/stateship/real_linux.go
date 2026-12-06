//go:build linux

package stateship

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const fsNoCOWFlag = 0x00800000 // FS_NOCOW_FL

type realSys struct{ cfg *Config }

func newRealSys(cfg *Config) System { return &realSys{cfg} }

func (s *realSys) FreeBytes(path string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}

type mountEntry struct {
	point string
	opts  []string
}

func readMounts() ([]mountEntry, error) {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []mountEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		// id parent maj:min root mountpoint opts [optional...] - fstype source superopts
		dash := -1
		for i, x := range fields {
			if x == "-" {
				dash = i
				break
			}
		}
		if dash < 6 || len(fields) < dash+4 {
			continue
		}
		opts := append(strings.Split(fields[5], ","), strings.Split(fields[dash+3], ",")...)
		out = append(out, mountEntry{unescapeMount(fields[4]), opts})
	}
	return out, sc.Err()
}

func unescapeMount(s string) string {
	r := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	return r.Replace(s)
}

func (s *realSys) EscapingSymlinks(root string) ([]string, error) { return escapingSymlinks(root) }

func canon(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	return path
}

func (s *realSys) MountOptions(path string) ([]string, error) {
	path = canon(path)
	ms, err := readMounts()
	if err != nil {
		return nil, err
	}
	best := -1
	var opts []string
	for _, m := range ms {
		if (path == m.point || strings.HasPrefix(path, strings.TrimSuffix(m.point, "/")+"/")) && len(m.point) > best {
			best, opts = len(m.point), m.opts
		}
	}
	if best < 0 {
		return nil, fmt.Errorf("no mount holds %s", path)
	}
	return opts, nil
}

func (s *realSys) MountsUnder(path string) ([]string, error) {
	path = canon(path)
	ms, err := readMounts()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range ms {
		if strings.HasPrefix(m.point, strings.TrimSuffix(path, "/")+"/") {
			out = append(out, m.point)
		}
	}
	return out, nil
}

// NoCOW walks root and reads each file's and directory's attributes with the
// FS_IOC_GETFLAGS ioctl. A file that cannot be opened is an error: the
// assertion must not pass on what it could not read.
func (s *realSys) NoCOW(root string) ([]string, error) {
	root = canon(root)
	var out []string
	err := filepath.WalkDir(root, func(p string, de os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !de.IsDir() && !de.Type().IsRegular() {
			return nil // symlinks, sockets and devices carry no data extents
		}
		fd, err := unix.Open(p, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return fmt.Errorf("open %s: %w", p, err)
		}
		defer unix.Close(fd)
		flags, err := unix.IoctlGetInt(fd, unix.FS_IOC_GETFLAGS)
		if err != nil {
			return fmt.Errorf("attributes of %s: %w", p, err)
		}
		if flags&fsNoCOWFlag != 0 {
			out = append(out, p)
		}
		return nil
	})
	return out, err
}

func (s *realSys) MaintenanceJobs() ([]string, error) {
	cmd := exec.Command(bin(s.cfg.SystemctlBin, "systemctl"), "list-timers", "--all", "--no-legend", "--plain", "--no-pager")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("systemctl list-timers: %w", err)
	}
	var jobs []string
	for _, line := range strings.Split(string(out), "\n") {
		l := strings.ToLower(line)
		if strings.Contains(l, "defrag") || strings.Contains(l, "balance") {
			f := strings.Fields(line)
			if len(f) > 1 {
				jobs = append(jobs, f[len(f)-2])
			} else if len(f) == 1 {
				jobs = append(jobs, f[0])
			}
		}
	}
	return jobs, nil
}

var _ = context.Background
