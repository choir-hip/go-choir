package vmmanager

// Station W2 of docs/design/service-vm-worker-slice-2026-12-07.md, section 6:
// the secrets disk of a service VM.
//
// The SITE's ceiling names a service's secrets (names only). At every boot,
// before the boot epoch is consumed, the site builds
// <state>/service-<name>/secrets.img from the files it holds under
// <ServiceSecretsDir>/<service>/<name>: an 8 MiB ext4 image labelled
// CHOIR_SVCSEC, each named file root-owned mode 0400 and nothing else. It is
// the third drive, read-only. It is removed when the service stops and when a
// boot fails; a controller restart with the service running leaves it.
//
// Nothing here ever puts a content, a hash of one, or a length in a log line,
// an error or a record: a refusal names the secret (a name is not a secret) and
// the reason in fixed words.

import (
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

const (
	// DefaultServiceSecretsDir is where a site keeps its service secrets.
	DefaultServiceSecretsDir = "/var/lib/go-choir/service-secrets"

	serviceSecretsImageName = "secrets.img"
	serviceSecretsLabel     = "CHOIR_SVCSEC"
	serviceSecretsImageMiB  = 8
	serviceSecretMaxBytes   = 64 << 10
	// serviceSecretsDriveID is the drive's id, and so its jail file's name.
	serviceSecretsDriveID = "secrets"
)

func (m *Manager) serviceSecretsImagePath(vmID string) string {
	return filepath.Join(m.vmStateDir(vmID), serviceSecretsImageName)
}

func (m *Manager) serviceSecretsBase() string {
	if d := strings.TrimSpace(m.cfg.ServiceSecretsDir); d != "" {
		return d
	}
	return DefaultServiceSecretsDir
}

type secretSource struct {
	name string
	f    *os.File
}

func secretMissing(service, name, why string) error {
	return sc.Refuse(sc.CodeSecretMissing, "secret %q of %s: %s", name, service, why)
}

// openServiceSecrets opens every named secret under the service's directory
// and checks it on the open descriptor. The caller closes each file. A
// directory or file that is anything but what the design names is
// secret_missing; the text never carries a content.
func (m *Manager) openServiceSecrets(service string, names []string) (srcs []secretSource, err error) {
	defer func() {
		if err != nil {
			for _, s := range srcs {
				_ = s.f.Close()
			}
			srcs = nil
		}
	}()
	names = uniqueSecretNames(names)
	if len(names) == 0 {
		return nil, secretMissing(service, "-", "no secret is named")
	}
	// every name is checked before any file is touched
	for _, n := range names {
		if !sc.ValidSecretName(n) {
			return nil, secretMissing(service, clipSecretName(n), "is not a valid secret name")
		}
	}
	if !sc.ServiceNameRE.MatchString(service) {
		return nil, secretMissing(service, "-", "service name is not valid")
	}
	base, e := syscall.Open(m.serviceSecretsBase(), syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if e != nil {
		return nil, secretMissing(service, names[0], "the site's secrets directory cannot be opened ("+errnoText(e)+")")
	}
	defer syscall.Close(base)
	var bst syscall.Stat_t
	if e := syscall.Fstat(base, &bst); e != nil {
		return nil, secretMissing(service, names[0], "the site's secrets directory cannot be read ("+errnoText(e)+")")
	}
	if int(bst.Uid) != m.serviceSecretsOwnerUID || uint32(bst.Mode)&0o077 != 0 {
		return nil, secretMissing(service, names[0], "the site's secrets directory is not root's or is accessible to a group or others")
	}
	dfd, e := openatDir(base, service)
	if e != nil {
		return nil, secretMissing(service, names[0], "the service's secrets directory cannot be opened ("+errnoText(e)+")")
	}
	defer syscall.Close(dfd)
	var dst syscall.Stat_t
	if e := syscall.Fstat(dfd, &dst); e != nil {
		return nil, secretMissing(service, names[0], "the service's secrets directory cannot be read ("+errnoText(e)+")")
	}
	if int(dst.Uid) != m.serviceSecretsOwnerUID {
		return nil, secretMissing(service, names[0], "the service's secrets directory is not root's")
	}
	if uint32(dst.Mode)&0o7777 != 0o700 {
		return nil, secretMissing(service, names[0], "the service's secrets directory is not mode 0700")
	}
	for _, n := range names {
		fd, e := unix.Openat(dfd, n, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
		if e != nil {
			why := "cannot be opened (" + errnoText(e) + ")"
			if e == syscall.ENOENT {
				why = "does not exist"
			}
			return nil, secretMissing(service, n, why)
		}
		f := os.NewFile(uintptr(fd), n)
		srcs = append(srcs, secretSource{name: n, f: f})
		var st syscall.Stat_t
		if e := syscall.Fstat(fd, &st); e != nil {
			return nil, secretMissing(service, n, "cannot be read ("+errnoText(e)+")")
		}
		switch {
		case uint32(st.Mode)&syscall.S_IFMT != syscall.S_IFREG:
			return nil, secretMissing(service, n, "is not a regular file")
		case int(st.Uid) != m.serviceSecretsOwnerUID:
			return nil, secretMissing(service, n, "is not owned by root")
		case uint32(st.Mode)&0o7077 != 0:
			return nil, secretMissing(service, n, "is accessible to a group or others, or carries a special bit")
		case st.Size == 0:
			return nil, secretMissing(service, n, "is empty")
		case st.Size > serviceSecretMaxBytes:
			return nil, secretMissing(service, n, "is over 64 KiB")
		}
	}
	return srcs, nil
}

// uniqueSecretNames is the names sorted, each once: a name repeated is one
// file on the disk, never a failed image.
func uniqueSecretNames(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	j := 0
	for i, n := range out {
		if i == 0 || n != out[j-1] {
			out[j] = n
			j++
		}
	}
	return out[:j]
}

func openatDir(dirfd int, name string) (int, error) {
	return unix.Openat(dirfd, name, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
}

func errnoText(e error) string {
	if en, ok := e.(syscall.Errno); ok {
		return en.Error()
	}
	return "error"
}

func clipSecretName(n string) string {
	if len(n) > 40 {
		return n[:40]
	}
	return n
}

// checkServiceSecretSources is the pre-effect check: every named file is
// present and passes. It creates nothing.
func (m *Manager) checkServiceSecretSources(svc ServiceConfig) error {
	if len(svc.Secrets) == 0 {
		return nil
	}
	srcs, err := m.openServiceSecrets(svc.Name, svc.Secrets)
	for _, s := range srcs {
		_ = s.f.Close()
	}
	return err
}

// refreshServiceSecretsDisk makes the secrets disk of THIS boot: a stale one is
// removed first, and a service with no secret gets none.
func (m *Manager) refreshServiceSecretsDisk(svc ServiceConfig) error {
	vmID := vmIDOfService(svc)
	m.removeServiceSecretsDisk(vmID)
	if len(svc.Secrets) == 0 {
		return nil
	}
	if _, err := m.buildServiceSecretsDisk(vmID, svc.Name, uniqueSecretNames(svc.Secrets)); err != nil {
		m.removeServiceSecretsDisk(vmID)
		if sc.CodeOf(err) != "" {
			return err
		}
		return sc.Refuse(sc.CodeImageCreateFailed, "secrets disk for service %s: %v", svc.Name, err)
	}
	// The disk is bound to THIS boot: a sidecar names the boot epoch and the
	// names (never a value), and BootVM refuses a disk built for another.
	if err := writeFileAtomic(m.serviceSecretsStampPath(vmID), []byte(secretsStamp(svc)), 0o600); err != nil {
		m.removeServiceSecretsDisk(vmID)
		return sc.Refuse(sc.CodeImageCreateFailed, "secrets disk stamp for service %s: %v", svc.Name, err)
	}
	return nil
}

func (m *Manager) serviceSecretsStampPath(vmID string) string {
	return filepath.Join(m.vmStateDir(vmID), serviceSecretsImageName+".boot")
}

func secretsStamp(svc ServiceConfig) string {
	return fmt.Sprintf("%d %s\n", svc.BootEpoch, strings.Join(uniqueSecretNames(svc.Secrets), ","))
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := fmt.Sprintf("%s.tmp.%d", path, os.Getpid())
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// buildServiceSecretsDisk makes <state>/service-<name>/secrets.img (0600): an
// 8 MiB ext4 image labelled CHOIR_SVCSEC holding each named file, root-owned
// mode 0400. The sources are opened O_NOFOLLOW|O_NONBLOCK and checked on the
// descriptor (openServiceSecrets). The image is built under a temporary name
// and renamed into place; the staging directory is removed on every path.
func (m *Manager) buildServiceSecretsDisk(vmID, service string, names []string) (path string, err error) {
	srcs, err := m.openServiceSecrets(service, names)
	if err != nil {
		return "", err
	}
	defer func() {
		for _, s := range srcs {
			_ = s.f.Close()
		}
	}()
	dir := m.vmStateDir(vmID)
	path = m.serviceSecretsImagePath(vmID)
	stage := filepath.Join(dir, fmt.Sprintf("secrets.stage.%d.%d", os.Getpid(), time.Now().UnixNano()))
	tmp := fmt.Sprintf("%s.creating.%d.%d", path, os.Getpid(), time.Now().UnixNano())
	defer func() {
		_ = os.RemoveAll(stage)
		_ = os.Remove(tmp)
	}()
	if err := os.Mkdir(stage, 0o700); err != nil {
		return "", fmt.Errorf("staging directory: %w", err)
	}
	if err := m.chownFn(stage, 0, 0); err != nil {
		return "", fmt.Errorf("staging directory owner: %w", err)
	}
	for _, s := range srcs {
		dst := filepath.Join(stage, s.name)
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o400)
		if err != nil {
			return "", fmt.Errorf("stage a secret: %w", err)
		}
		// bounded: the descriptor was checked at most 64 KiB, and the copy is capped
		// at one byte more so a file that grew is refused, not truncated
		n, cerr := io.Copy(out, io.LimitReader(s.f, serviceSecretMaxBytes+1))
		if cerr == nil && n > serviceSecretMaxBytes {
			cerr = secretMissing(service, s.name, "is over 64 KiB")
		}
		if cerr == nil {
			cerr = m.chownFn(dst, 0, 0)
		}
		if cerr == nil {
			cerr = out.Chmod(0o400)
		}
		if closeErr := out.Close(); cerr == nil {
			cerr = closeErr
		}
		if cerr != nil {
			if sc.CodeOf(cerr) != "" {
				return "", cerr
			}
			return "", fmt.Errorf("stage a secret: %v", errnoText(cerr))
		}
	}
	file, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return "", fmt.Errorf("create the image: %w", err)
	}
	terr := file.Truncate(serviceSecretsImageMiB << 20)
	if cerr := file.Close(); terr == nil {
		terr = cerr
	}
	if terr != nil {
		return "", fmt.Errorf("size the image: %w", terr)
	}
	mkfsBin := strings.TrimSpace(m.cfg.MkfsExt4Path)
	if mkfsBin == "" || mkfsBin == "mkfs.ext4" {
		mkfsBin = findBinary("mkfs.ext4", "/run/current-system/sw/bin/mkfs.ext4")
	}
	// -d populates from the staging directory with its owners and modes; no journal
	// (read-only), no reserved blocks.
	if out, cerr := execMkfs(mkfsBin, "-F", "-q", "-L", serviceSecretsLabel, "-m", "0", "-E", "root_owner=0:0", "-O", "^has_journal", "-d", stage, tmp); cerr != nil {
		return "", fmt.Errorf("mkfs.ext4: %v (%s)", cerr, out)
	}
	if err := m.setSecretsRootMode(tmp); err != nil {
		return "", err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return "", fmt.Errorf("mode of the image: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", fmt.Errorf("place the image: %w", err)
	}
	if err := syncRegularFileAndParent(path); err != nil {
		return "", fmt.Errorf("sync the image: %w", err)
	}
	log.Printf("vmmanager: built the secrets disk of service %s (%d secrets)", service, len(names))
	return path, nil
}

var debugfsRootModeRE = regexp.MustCompile(`Mode:\s+0?0700\b`)

// setSecretsRootMode makes the image's root directory 0700 root. mke2fs makes
// the root inode 0755 and -d does not carry the staging directory's mode, so the
// mode is set explicitly with debugfs and read back: anything but 0700 is an error.
func (m *Manager) setSecretsRootMode(img string) error {
	bin := strings.TrimSpace(m.cfg.DebugfsPath)
	if bin == "" || bin == "debugfs" {
		bin = findBinary("debugfs", "/run/current-system/sw/bin/debugfs")
	}
	if out, err := execMkfs(bin, "-w", "-R", "set_inode_field <2> mode 040700", img); err != nil {
		return fmt.Errorf("debugfs set the root mode: %v (%s)", err, out)
	}
	out, err := execMkfs(bin, "-R", "stat <2>", img)
	if err != nil || !debugfsRootModeRE.MatchString(out) {
		return fmt.Errorf("the image's root directory is not mode 0700 after debugfs (%v)", err)
	}
	return nil
}

// requireServiceSecretsDisk: a service that names secrets boots only with its
// disk in place (a regular file of the right size); BootVM never builds it.
func (m *Manager) requireServiceSecretsDisk(svc ServiceConfig) error {
	if len(svc.Secrets) == 0 {
		return nil
	}
	info, err := os.Lstat(m.serviceSecretsImagePath(vmIDOfService(svc)))
	if err != nil || !info.Mode().IsRegular() || info.Size() != serviceSecretsImageMiB<<20 {
		return fmt.Errorf("the secrets disk is missing or not the expected file (the image step comes first)")
	}
	stamp, err := os.ReadFile(m.serviceSecretsStampPath(vmIDOfService(svc)))
	if err != nil || string(stamp) != secretsStamp(svc) {
		return fmt.Errorf("the secrets disk was not built for this boot (boot epoch or names differ)")
	}
	return nil
}

// removeServiceSecretsDisk removes the disk and the jail's copy of it. A
// removal that fails is logged and never read as success of anything.
func (m *Manager) removeServiceSecretsDisk(vmID string) {
	paths := []string{m.serviceSecretsImagePath(vmID), m.serviceSecretsStampPath(vmID)}
	if validJailerID(vmID) {
		paths = append(paths, filepath.Join(m.jailRoot(vmID), serviceSecretsImageName))
	}
	for _, p := range paths {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			log.Printf("vmmanager: remove the secrets disk of %s: %v", vmID, err)
		}
	}
}

// RemoveServiceSecretsDisk is removeServiceSecretsDisk for the site controller:
// a start that built the disk and then failed before BootVM.
func (m *Manager) RemoveServiceSecretsDisk(vmID string) {
	unlock := m.lockVMOperation(vmID)
	defer unlock()
	m.removeServiceSecretsDiskIfService(vmID)
}

// removeServiceSecretsDiskIfDown removes the disk only when no process of the
// service is alive AND that is proven: an error reading the process table, or a
// live process, leaves it (a running service's disk is never taken away).
//
// The caller HOLDS lockVMOperation(vmID) (BootVM, StopVM, ReapUnmanagedVM and
// RemoveServiceSecretsDisk all do), so the check and the unlink are one step
// against a concurrent boot of the same service. A dying process is waited for,
// bounded (secretsDownWait, 3 s), because a stop returns when the kill is sent.
func (m *Manager) removeServiceSecretsDiskIfDown(vmID string) {
	wait := m.secretsDownWait
	if wait == 0 {
		wait = 3 * time.Second
	}
	deadline := time.Now().Add(wait)
	for {
		alive, err := m.serviceAlive(vmID)
		if err != nil {
			log.Printf("vmmanager: the secrets disk of %s is kept: cannot prove it down: %v", vmID, err)
			return
		}
		if !alive {
			m.removeServiceSecretsDisk(vmID)
			return
		}
		if !time.Now().Before(deadline) {
			return // a live process: its disk stays
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// removeServiceSecretsDiskIfService is removeServiceSecretsDiskIfDown for a VM
// id that may be a computer's: only a service has a secrets disk.
func (m *Manager) removeServiceSecretsDiskIfService(vmID string) {
	if m.vmIsService(vmID) {
		m.removeServiceSecretsDiskIfDown(vmID)
	}
}

func execMkfs(bin string, args ...string) (string, error) {
	out, err := exec.Command(bin, args...).CombinedOutput()
	return string(out), err
}

// placePrivateCopy copies src to dst created 0400 and never wider (the secrets
// disk in the jail: no instant at 0444, never the shared copy).
func placePrivateCopy(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", src)
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o400)
	if err != nil {
		return err
	}
	if err := cloneFile(out, in); err != nil {
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
	}
	return out.Close()
}
