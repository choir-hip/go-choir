package vmmanager

// Station W2 of docs/design/service-vm-worker-slice-2026-12-07.md (section 6):
// the secrets disk. The failure list, written before the code. Each test names
// its clause and the change that makes it fail.
//
//	W2-1 A service with no secret in the ceiling: no disk, two drives, the launch
//	     record has no `secrets`, mkfs ran once (the data image).
//	     Fails if the third drive is added unconditionally.
//	W2-2 Each bad source is secret_missing and boots nothing, and leaves nothing
//	     (no state directory, no image, no staging): absent, a symlink, a FIFO, a
//	     directory, group- or other-readable, setuid, not root's, over 64 KiB, a
//	     name with a separator or "..", a directory that is not root's 0700 or is a
//	     symlink, a missing secrets directory.
//	     Fails if any of the checks is dropped or made after the image is made.
//	W2-3 The disk holds exactly the named files, root-owned 0400, nothing else
//	     from the directory; secrets.img is 0600 and exactly 8 MiB, built at every
//	     boot from the files as they are then (rotation), third and read-only; the
//	     jail holds a private 0400 copy owned by the VMM, never the shared copy.
//	     Fails if a file beyond the names is staged, or the jail shares the inode.
//	W2-4 Stop, a failed boot and a boot that fails after the disk is built each
//	     remove secrets.img (state and jail); a controller restart with a running
//	     service leaves it; a ceiling that dropped its secrets leaves no stale disk.
//	     Fails if any removal is missing.
//	W2-4b Review round 1: the disk is also removed by a refusal before the running-
//	     service check (release missing, jailer required), by a stop of a service the
//	     manager no longer tracks or that is already stopped, by a reap, and a disk
//	     built for another boot epoch is refused; none of them takes a RUNNING
//	     service's disk. Fails if any removal or the epoch binding is missing.
//	W2-9 Duplicate names are one file; a secrets directory that is a symlink or
//	     accessible to others is secret_missing.
//	W2-5 No log line, error text, launch record, jail file, launch argument or
//	     refusal detail contains a byte of a secret (a canary).
//	     Fails if any message interpolates a content or a hash of one.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

const w2Canary = "CANARY-w2-5b1f0c7e-must-never-appear-anywhere"

type secFix struct {
	*svcFixture
	dir     string // the site's service-secrets directory
	stage   string // what the fake mkfs saw staged: "<mode> <name>" per entry
	content string // the staged contents (a test file; excluded from every grep)
}

func newSecFix(t *testing.T) *secFix {
	t.Helper()
	f := newSvcFixture(t)
	s := &secFix{svcFixture: f, dir: filepath.Join(t.TempDir(), "service-secrets"),
		stage: filepath.Join(t.TempDir(), "stage.log"), content: filepath.Join(t.TempDir(), "content.log")}
	if err := os.Mkdir(s.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f.mgr.cfg.ServiceSecretsDir = s.dir
	f.mgr.serviceSecretsOwnerUID = os.Getuid() // the test is not root: "root" is the user running it
	script := filepath.Join(f.state, "capture-mkfs")
	body := "#!/bin/sh\necho \"$@\" >> " + f.mkfsLog + "\nd=\"\"; p=\"\"\nfor a in \"$@\"; do [ \"$p\" = \"-d\" ] && d=\"$a\"; p=\"$a\"; done\n" +
		"if [ -n \"$d\" ]; then ls -ln \"$d\" | tail -n +2 | awk '{print $1, $NF}' >> " + s.stage + "\nfor f in \"$d\"/*; do cat \"$f\" >> " + s.content + "; done; fi\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	f.mgr.cfg.MkfsExt4Path = script
	// a stand-in debugfs: it logs its arguments and, asked to stat the root, says 0700
	dbg := filepath.Join(f.state, "fake-debugfs")
	dbgLog := filepath.Join(f.state, "debugfs.log")
	if err := os.WriteFile(dbg, []byte("#!/bin/sh\necho \"$@\" >> "+dbgLog+"\ncase \"$*\" in *stat*) echo 'Inode: 2   Type: directory    Mode:  0700   Flags: 0x0';; esac\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.mgr.cfg.DebugfsPath = dbg
	f.mgr.secretsDownWait = 300 * time.Millisecond
	return s
}

// put writes one secret file of the service "probe" under the site's directory.
func (s *secFix) put(name, content string, mode os.FileMode) string {
	s.t.Helper()
	d := filepath.Join(s.dir, "probe")
	if err := os.MkdirAll(d, 0o700); err != nil {
		s.t.Fatal(err)
	}
	if err := os.Chmod(d, 0o700); err != nil {
		s.t.Fatal(err)
	}
	p := filepath.Join(d, name)
	_ = os.Remove(p)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		s.t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		s.t.Fatal(err)
	}
	return p
}

func (s *secFix) cfgWith(names ...string) VMConfig {
	cfg := svcConfig("probe", relR1, 1)
	cfg.Service.Secrets = names
	return cfg
}

func (s *secFix) imgPath() string {
	return filepath.Join(s.mgr.vmStateDir("service-probe"), "secrets.img")
}
func (s *secFix) jailImg() string {
	return filepath.Join(s.mgr.jailRoot("service-probe"), "secrets.img")
}

func (s *secFix) staged() []string {
	raw, _ := os.ReadFile(s.stage)
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if l == "" {
			continue
		}
		f := strings.Fields(l)
		out = append(out, strings.TrimRight(f[0], "@+")+" "+f[1])
	}
	return out
}

func driveList(t *testing.T, f *svcFixture) []map[string]interface{} {
	t.Helper()
	fc := readJailConfig(t, f)
	var out []map[string]interface{}
	for _, d := range fc["drives"].([]interface{}) {
		out = append(out, d.(map[string]interface{}))
	}
	return out
}

func readJailConfig(t *testing.T, f *svcFixture) map[string]interface{} {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.mgr.jailRoot("service-probe"), jailConfigName))
	if err != nil {
		t.Fatal(err)
	}
	var fc map[string]interface{}
	if err := json.Unmarshal(raw, &fc); err != nil {
		t.Fatal(err)
	}
	return fc
}

// W2-1
func TestW2NoSecretsNoDisk(t *testing.T) {
	s := newSecFix(t)
	s.put("unused-key", "x", 0o400) // a file in the directory a service that names none never reads
	s.mustBoot(s.cfg)
	if exists(s.imgPath()) || exists(s.jailImg()) {
		t.Fatal("a service with no secret has a secrets disk")
	}
	ds := driveList(t, s.svcFixture)
	if len(ds) != 2 || ds[0]["drive_id"] != "store" || ds[1]["drive_id"] != "data" {
		t.Fatalf("drives = %v, want store then data", ds)
	}
	rec, err := os.ReadFile(filepath.Join(s.mgr.vmStateDir("service-probe"), launchRecordName))
	if err != nil || bytes.Contains(rec, []byte("secrets")) {
		t.Fatalf("the launch record of a service with no secret: %s %v", rec, err)
	}
	if log, _ := os.ReadFile(s.mkfsLog); strings.Count(string(log), "\n") != 1 {
		t.Fatalf("mkfs ran %d times, want 1 (the data image)", strings.Count(string(log), "\n"))
	}
}

// W2-2
func TestW2BadSourcesAreSecretMissingAndLeaveNothing(t *testing.T) {
	big := strings.Repeat("A", 64<<10+1)
	cases := []struct {
		name  string
		names []string
		setup func(s *secFix)
	}{
		{"absent file", []string{"api-key"}, func(s *secFix) { s.put("other", "x", 0o400) }},
		{"absent service directory", []string{"api-key"}, func(s *secFix) {}},
		{"absent secrets directory", []string{"api-key"}, func(s *secFix) { _ = os.RemoveAll(s.dir) }},
		{"symlink", []string{"api-key"}, func(s *secFix) {
			real := s.put("real-one", w2Canary, 0o400)
			if err := os.Symlink(real, filepath.Join(s.dir, "probe", "api-key")); err != nil {
				t.Fatal(err)
			}
		}},
		{"fifo", []string{"api-key"}, func(s *secFix) {
			s.put("other", "x", 0o400)
			if err := syscall.Mkfifo(filepath.Join(s.dir, "probe", "api-key"), 0o400); err != nil {
				t.Fatal(err)
			}
		}},
		{"directory", []string{"api-key"}, func(s *secFix) {
			s.put("other", "x", 0o400)
			if err := os.Mkdir(filepath.Join(s.dir, "probe", "api-key"), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{"group readable", []string{"api-key"}, func(s *secFix) { s.put("api-key", w2Canary, 0o440) }},
		{"other readable", []string{"api-key"}, func(s *secFix) { s.put("api-key", w2Canary, 0o404) }},
		{"group writable", []string{"api-key"}, func(s *secFix) { s.put("api-key", w2Canary, 0o620) }},
		{"setuid", []string{"api-key"}, func(s *secFix) { s.put("api-key", w2Canary, 0o400|os.ModeSetuid) }},
		{"not root's", []string{"api-key"}, func(s *secFix) {
			s.put("api-key", w2Canary, 0o400)
			s.mgr.serviceSecretsOwnerUID = os.Getuid() + 1
		}},
		{"empty", []string{"api-key"}, func(s *secFix) { s.put("api-key", "", 0o400) }},
		{"over 64 KiB", []string{"api-key"}, func(s *secFix) { s.put("api-key", big, 0o400) }},
		{"a name with a separator", []string{"a/b"}, func(s *secFix) { s.put("b", w2Canary, 0o400) }},
		{"a name that is ..", []string{".."}, func(s *secFix) { s.put("api-key", w2Canary, 0o400) }},
		{"an empty name", []string{""}, func(s *secFix) { s.put("api-key", w2Canary, 0o400) }},
		{"an upper case name", []string{"Api-Key"}, func(s *secFix) { s.put("Api-Key", w2Canary, 0o400) }},
		{"the service directory is 0750", []string{"api-key"}, func(s *secFix) {
			s.put("api-key", w2Canary, 0o400)
			if err := os.Chmod(filepath.Join(s.dir, "probe"), 0o750); err != nil {
				t.Fatal(err)
			}
		}},
		{"the service directory is a symlink", []string{"api-key"}, func(s *secFix) {
			s.put("api-key", w2Canary, 0o400)
			if err := os.Rename(filepath.Join(s.dir, "probe"), filepath.Join(s.dir, "real-dir")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(s.dir, "real-dir"), filepath.Join(s.dir, "probe")); err != nil {
				t.Fatal(err)
			}
		}},
		{"one good name and one bad", []string{"api-key", "zz-missing"}, func(s *secFix) { s.put("api-key", w2Canary, 0o400) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newSecFix(t)
			c.setup(s)
			cfg := s.cfgWith(c.names...)
			err := s.mgr.CreateServiceDataImage(cfg)
			if refusalCode(err) != sc.CodeSecretMissing {
				t.Fatalf("CreateServiceDataImage: %v, want secret_missing", err)
			}
			if strings.Contains(err.Error(), w2Canary) {
				t.Fatalf("the refusal carries a content: %v", err)
			}
			s.nothingWritten("service-probe")
			if exists(s.mgr.vmStateDir("service-probe")) {
				t.Fatalf("a secret_missing refusal left the state directory: %v", dirNames(t, s.mgr.vmStateDir("service-probe")))
			}
			// and BootVM on its own never invents the disk
			if _, err := s.mgr.BootVM(cfg); err == nil || exists(s.imgPath()) {
				t.Fatalf("BootVM without the disk: %v", err)
			}
		})
	}
}

func TestW2SixtyFourKiBExactlyIsAccepted(t *testing.T) {
	s := newSecFix(t)
	s.put("api-key", strings.Repeat("B", 64<<10), 0o400)
	if err := s.mgr.CreateServiceDataImage(s.cfgWith("api-key")); err != nil {
		t.Fatalf("a 64 KiB secret: %v", err)
	}
}

// W2-3
func TestW2DiskHoldsExactlyTheNamedFilesAndIsThirdAndReadOnly(t *testing.T) {
	s := newSecFix(t)
	s.put("alpha-key", "alpha-"+w2Canary, 0o400)
	s.put("beta-key", "beta-"+w2Canary, 0o600)
	s.put("not-named", "unnamed-"+w2Canary, 0o400)
	s.mustBoot(s.cfgWith("alpha-key", "beta-key"))

	if got, want := s.staged(), []string{"-r-------- alpha-key", "-r-------- beta-key"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("staged = %v, want exactly %v", got, want)
	}
	if c, _ := os.ReadFile(s.content); !bytes.Contains(c, []byte("alpha-"+w2Canary)) || !bytes.Contains(c, []byte("beta-"+w2Canary)) || bytes.Contains(c, []byte("unnamed-")) {
		t.Fatalf("staged contents are not exactly the named files: %q", c)
	}
	mk, _ := os.ReadFile(s.mkfsLog)
	if !strings.Contains(string(mk), "-L CHOIR_SVCSEC") {
		t.Fatalf("the filesystem is not labelled CHOIR_SVCSEC: %s", mk)
	}
	if entries, _ := filepath.Glob(filepath.Join(s.mgr.vmStateDir("service-probe"), "secrets.*")); len(entries) != 2 || filepath.Base(entries[0]) != "secrets.img" || filepath.Base(entries[1]) != "secrets.img.boot" {
		t.Fatalf("a staging file or directory was left: %v", entries)
	}
	info, err := os.Stat(s.imgPath())
	if err != nil || info.Mode().Perm() != 0o600 || info.Size() != 8<<20 {
		t.Fatalf("secrets.img = %v, %v: want 0600 and 8 MiB", info, err)
	}
	ds := driveList(t, s.svcFixture)
	if len(ds) != 3 || ds[0]["drive_id"] != "store" || ds[1]["drive_id"] != "data" || ds[2]["drive_id"] != "secrets" || ds[2]["is_read_only"] != true {
		t.Fatalf("drives = %v, want store, data, secrets (read-only)", ds)
	}
	if ds[2]["path_on_host"] != "/secrets.img" {
		t.Fatalf("the secrets drive is %v in the jail", ds[2]["path_on_host"])
	}
	// the jail holds its own 0400 copy, owned by the VMM, never the shared copy
	ji, err := os.Stat(s.jailImg())
	if err != nil || ji.Mode().Perm() != 0o400 {
		t.Fatalf("jail secrets.img = %v, %v: want 0400", ji, err)
	}
	if si, _ := os.Stat(s.imgPath()); os.SameFile(si, ji) {
		t.Fatal("the jail's secrets.img is the state directory's inode")
	}
	if uid, ok := s.chown.ownerOf(s.jailImg()); !ok || uid < DefaultJailerUIDBase {
		t.Fatalf("the jail's secrets.img owner = %d, %v: want the VMM uid", uid, ok)
	}
	if exists(filepath.Join(s.mgr.jailSharedDir())) {
		if got, _ := filepath.Glob(filepath.Join(s.mgr.jailSharedDir(), "*secrets*")); len(got) != 0 {
			t.Fatalf("a shared copy of the secrets disk exists: %v", got)
		}
	}
	// the record names the secrets, never a value
	rec, _ := os.ReadFile(filepath.Join(s.mgr.vmStateDir("service-probe"), launchRecordName))
	if !strings.Contains(string(rec), `"secrets":["alpha-key","beta-key"]`) {
		t.Fatalf("the launch record lacks the names: %s", rec)
	}
}

// Rotation: the disk is rebuilt from the files as they are at each boot.
func TestW2TheDiskIsRebuiltFromTheFilesAtEveryBoot(t *testing.T) {
	s := newSecFix(t)
	s.put("api-key", "first-value", 0o400)
	cfg := s.cfgWith("api-key")
	s.mustBoot(cfg)
	if err := s.mgr.StopVM("service-probe"); err != nil {
		t.Fatal(err)
	}
	s.put("api-key", "second-value", 0o400)
	again := s.cfgWith("api-key")
	again.Service.BootEpoch = 2
	s.mustBoot(again)
	c, _ := os.ReadFile(s.content)
	if !strings.Contains(string(c), "first-value") || !strings.Contains(string(c), "second-value") {
		t.Fatalf("the second boot did not rebuild from the new file: %q", c)
	}
	if n := strings.Count(string(mustRead(t, s.mkfsLog)), "-L CHOIR_SVCSEC"); n != 2 {
		t.Fatalf("the secrets disk was made %d times for two boots", n)
	}
}

// W2-4
func TestW2StopRemovesTheDisk(t *testing.T) {
	s := newSecFix(t)
	s.put("api-key", "v", 0o400)
	s.mustBoot(s.cfgWith("api-key"))
	if !exists(s.imgPath()) || !exists(s.jailImg()) {
		t.Fatal("no disk while running")
	}
	if err := s.mgr.StopVM("service-probe"); err != nil {
		t.Fatal(err)
	}
	if exists(s.imgPath()) || exists(s.jailImg()) {
		t.Fatal("stop left the secrets disk (state or jail)")
	}
}

func TestW2AFailedLaunchRemovesTheDisk(t *testing.T) {
	s := newSecFix(t)
	s.put("api-key", "v", 0o400)
	s.mgr.firecrackerStarter = func(string, []string) error { return errors.New("no launcher") }
	cfg := s.cfgWith("api-key")
	_, err := bootService(s.mgr, cfg)
	if refusalCode(err) != sc.CodeBootFailed {
		t.Fatalf("boot: %v, want boot_failed", err)
	}
	if exists(s.imgPath()) || exists(s.jailImg()) {
		t.Fatal("a failed launch left the secrets disk")
	}
}

func TestW2ABootThatFailsAfterTheDiskIsBuiltRemovesIt(t *testing.T) {
	s := newSecFix(t)
	s.put("api-key", "v", 0o400)
	cfg := s.cfgWith("api-key")
	if err := s.mgr.CreateServiceDataImage(cfg); err != nil {
		t.Fatal(err)
	}
	if !exists(s.imgPath()) {
		t.Fatal("the disk is built before the boot")
	}
	// a stale boot epoch is refused inside BootVM, after the disk exists
	if err := os.WriteFile(filepath.Join(s.mgr.vmStateDir("service-probe"), "epoch"), []byte("9\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.mgr.BootVM(cfg); err == nil {
		t.Fatal("a stale epoch booted")
	}
	if exists(s.imgPath()) {
		t.Fatal("a refused boot left the secrets disk")
	}
	// not-ready after launch
	s2 := newSecFix(t)
	s2.put("api-key", "v", 0o400)
	s2.mgr.cfg.BootReadyTimeout = 300 * time.Millisecond
	s2.mgr.guestProbeFn = func(string) guestHealthProbeResult { return guestHealthProbeResult{} }
	if _, err := bootService(s2.mgr, s2.cfgWith("api-key")); refusalCode(err) != sc.CodeBootFailed {
		t.Fatalf("unready boot: %v", err)
	}
	if exists(s2.imgPath()) || exists(s2.jailImg()) {
		t.Fatal("an unready boot left the secrets disk")
	}
}

func TestW2AControllerRestartWithARunningServiceLeavesTheDisk(t *testing.T) {
	s := newSecFix(t)
	s.put("api-key", "v", 0o400)
	s.mustBoot(s.cfgWith("api-key"))
	m2 := s.restart()
	if down, err := m2.ServiceProvenDown("probe"); err != nil || down {
		t.Fatalf("down=%v err=%v", down, err)
	}
	// a second boot over the live service is refused and does not take the disk away
	again := s.cfgWith("api-key")
	again.Service.BootEpoch = 2
	if _, err := m2.BootVM(again); refusalCode(err) != sc.CodeNotProvenDown {
		t.Fatalf("boot over a live service: %v", err)
	}
	if !exists(s.imgPath()) || !exists(s.jailImg()) {
		t.Fatal("a controller restart or a refused boot over a live service removed the disk")
	}
}

func TestW2ACeilingThatDroppedItsSecretsLeavesNoStaleDisk(t *testing.T) {
	s := newSecFix(t)
	s.put("api-key", "v", 0o400)
	s.mustBoot(s.cfgWith("api-key"))
	if err := s.mgr.StopVM("service-probe"); err != nil {
		t.Fatal(err)
	}
	// a crash left the file behind
	if err := os.WriteFile(s.imgPath(), []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	next := svcConfig("probe", relR1, 1)
	next.Service.BootEpoch = 2
	s.mustBoot(next)
	if exists(s.imgPath()) || exists(s.jailImg()) {
		t.Fatal("a boot with no secrets kept a stale disk")
	}
	if ds := driveList(t, s.svcFixture); len(ds) != 2 {
		t.Fatalf("drives = %v", ds)
	}
}

// W2-5
func TestW2NoByteOfASecretInAnyOutput(t *testing.T) {
	var logs bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(prev) })

	s := newSecFix(t)
	var outputs []string
	note := func(label string, v interface{}) { outputs = append(outputs, fmt.Sprintf("%s: %v", label, v)) }

	// refusals with the canary in the file that is refused
	s.put("api-key", w2Canary, 0o440)
	err := s.mgr.CreateServiceDataImage(s.cfgWith("api-key"))
	note("group readable", err)
	if err != nil {
		note("detail", err.Error())
		var r *sc.Refusal
		if errors.As(err, &r) {
			note("refusal", fmt.Sprintf("%#v", *r))
		}
	}
	s.put("api-key", strings.Repeat(w2Canary, 4000), 0o400)
	note("oversize", s.mgr.CreateServiceDataImage(s.cfgWith("api-key")))
	real := s.put("real-one", w2Canary, 0o400)
	_ = os.Remove(filepath.Join(s.dir, "probe", "api-key"))
	_ = os.Symlink(real, filepath.Join(s.dir, "probe", "api-key"))
	note("symlink", s.mgr.CreateServiceDataImage(s.cfgWith("api-key")))
	note("two names", s.mgr.CreateServiceDataImage(s.cfgWith("api-key", "real-one", "zz-gone")))

	// a mkfs that fails, and one that is noisy
	s.put("api-key", w2Canary, 0o400)
	s.failingMkfs()
	note("mkfs fails", s.mgr.CreateServiceDataImage(s.cfgWith("api-key")))

	// a good boot, a stop, a launch that fails
	s2 := newSecFix(t)
	s2.put("api-key", w2Canary, 0o400)
	s2.put("second-key", "2-"+w2Canary, 0o400)
	cfg := s2.cfgWith("api-key", "second-key")
	inst, err := bootService(s2.mgr, cfg)
	note("boot", err)
	if inst == nil {
		t.Fatalf("the good boot failed: %v", err)
	}
	f := s2
	f.mu.Lock()
	for _, a := range f.started {
		note("launcher argv", a)
	}
	f.mu.Unlock()
	note("instance", fmt.Sprintf("%+v", *inst))
	// every file of the service's state and jail, but the disk itself
	for _, root := range []string{s2.mgr.vmStateDir("service-probe"), s2.mgr.jailDir("service-probe")} {
		_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || filepath.Base(p) == "secrets.img" || filepath.Base(p) == "data.img" || filepath.Base(p) == "store.img" {
				return nil
			}
			note(p, string(mustRead(t, p)))
			return nil
		})
	}
	note("stop", s2.mgr.StopVM("service-probe"))
	s2.mgr.firecrackerStarter = func(string, []string) error { return errors.New("no launcher") }
	again := s2.cfgWith("api-key", "second-key")
	again.Service.BootEpoch = 2
	_, err = bootService(s2.mgr, again)
	note("failed launch", err)
	for _, c := range s2.chown.calls {
		note("chown", c)
	}
	note("log", logs.String())

	if len(outputs) < 10 {
		t.Fatalf("the test collected only %d outputs", len(outputs))
	}
	for _, o := range outputs {
		if strings.Contains(o, "CANARY") || strings.Contains(o, w2Canary) {
			t.Errorf("a byte of a secret in an output: %.200s", o)
		}
	}
	if !strings.Contains(logs.String(), "service-probe") && !strings.Contains(logs.String(), "probe") {
		t.Errorf("the log of the path is empty: the grep above proved nothing")
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// W2-4b
func TestW2RefusalsBeforeTheRunningCheckRemoveTheDisk(t *testing.T) {
	s := newSecFix(t)
	s.put("api-key", "v", 0o400)
	cfg := s.cfgWith("api-key")
	if err := s.mgr.CreateServiceDataImage(cfg); err != nil {
		t.Fatal(err)
	}
	// the release the config names is not held
	gone := s.cfgWith("api-key")
	gone.Service.ImageID = "cccccccccccccccccccccccccccccccc"
	gone.Service.LaunchDigest = gone.Service.launch().Digest()
	if _, err := s.mgr.BootVM(gone); err == nil {
		t.Fatal("an unheld release booted")
	}
	if exists(s.imgPath()) {
		t.Fatal("a release_missing refusal left the disk")
	}
	// the jailer is not available
	if err := s.mgr.CreateServiceDataImage(cfg); err != nil {
		t.Fatal(err)
	}
	s.mgr.cfg.Jailer.Enabled = false
	if _, err := s.mgr.BootVM(cfg); refusalCode(err) != sc.CodeJailerRequired {
		t.Fatalf("no jailer: %v", err)
	}
	if exists(s.imgPath()) {
		t.Fatal("a jailer_required refusal left the disk")
	}
}

func TestW2StopOfAStoppedOrUntrackedServiceAndAReapRemoveTheDisk(t *testing.T) {
	s := newSecFix(t)
	s.put("api-key", "v", 0o400)
	plant := func() {
		if err := s.mgr.CreateServiceDataImage(s.cfgWith("api-key")); err != nil {
			t.Fatal(err)
		}
	}
	s.mustBoot(s.cfgWith("api-key"))
	// while it RUNS, an untracked manager's stop and reap take nothing
	m2 := s.restart()
	if err := m2.StopVM("service-probe"); err == nil {
		t.Fatal("stop of an untracked VM said nothing")
	}
	if !exists(s.imgPath()) || !exists(s.jailImg()) {
		t.Fatal("a stop by a manager that does not track a RUNNING service removed its disk")
	}
	s.kill()
	// down now: the untracked stop removes it
	if err := m2.StopVM("service-probe"); err == nil {
		t.Fatal("untracked stop")
	}
	if exists(s.imgPath()) {
		t.Fatal("a stop of an untracked, dead service left the disk")
	}
	// already stopped (tracked)
	if err := s.mgr.StopVM("service-probe"); err != nil {
		t.Fatal(err)
	}
	plant()
	if err := s.mgr.StopVM("service-probe"); err != nil {
		t.Fatal(err)
	}
	if exists(s.imgPath()) {
		t.Fatal("a stop of an already stopped service left the disk")
	}
	// a reap
	plant()
	if err := s.mgr.ReapUnmanagedVM("service-probe"); err != nil {
		t.Fatal(err)
	}
	if exists(s.imgPath()) {
		t.Fatal("a reap left the disk")
	}
}

func TestW2ADiskBuiltForAnotherBootEpochIsRefused(t *testing.T) {
	s := newSecFix(t)
	s.put("api-key", "v", 0o400)
	if err := s.mgr.CreateServiceDataImage(s.cfgWith("api-key")); err != nil {
		t.Fatal(err)
	}
	next := s.cfgWith("api-key")
	next.Service.BootEpoch = 2
	if _, err := s.mgr.BootVM(next); refusalCode(err) != sc.CodeBootFailed {
		t.Fatalf("a disk of boot 1 booted boot 2: %v", err)
	}
	if exists(s.imgPath()) || s.launches() != 0 {
		t.Fatal("the stale disk stayed or a process started")
	}
}

// W2-9
func TestW2DuplicateNamesAndUnsafeSecretsDirectory(t *testing.T) {
	s := newSecFix(t)
	s.put("api-key", "v", 0o400)
	if err := s.mgr.CreateServiceDataImage(s.cfgWith("api-key", "api-key")); err != nil {
		t.Fatalf("a repeated name: %v", err)
	}
	if got := s.staged(); len(got) != 1 {
		t.Fatalf("staged %v", got)
	}
	if err := os.Chmod(s.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.mgr.CreateServiceDataImage(s.cfgWith("api-key")); refusalCode(err) != sc.CodeSecretMissing {
		t.Fatalf("a world-readable secrets directory: %v", err)
	}
	if err := os.Chmod(s.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	link := s.dir + "-link"
	if err := os.Symlink(s.dir, link); err != nil {
		t.Fatal(err)
	}
	s.mgr.cfg.ServiceSecretsDir = link
	if err := s.mgr.CreateServiceDataImage(s.cfgWith("api-key")); refusalCode(err) != sc.CodeSecretMissing {
		t.Fatalf("a symlinked secrets directory: %v", err)
	}
}

// G1: the image's root mode is set and read back, and a stat that says otherwise fails the build.
func TestW2TheRootModeIsSetWithDebugfsAndReadBack(t *testing.T) {
	s := newSecFix(t)
	s.put("api-key", "v", 0o400)
	if err := s.mgr.CreateServiceDataImage(s.cfgWith("api-key")); err != nil {
		t.Fatal(err)
	}
	log := string(mustRead(t, filepath.Join(s.state, "debugfs.log")))
	if !strings.Contains(log, "set_inode_field <2> mode 040700") || !strings.Contains(log, "stat <2>") {
		t.Fatalf("debugfs was not asked to set and read the root mode: %q", log)
	}
	if mk := string(mustRead(t, s.mkfsLog)); !strings.Contains(mk, "root_owner=0:0") {
		t.Fatalf("mkfs did not set the root owner: %s", mk)
	}
	// a debugfs that reports 0755 fails the build and leaves nothing
	bad := filepath.Join(s.state, "bad-debugfs")
	if err := os.WriteFile(bad, []byte("#!/bin/sh\ncase \"$*\" in *stat*) echo 'Inode: 2   Type: directory    Mode:  0755';; esac\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s.mgr.cfg.DebugfsPath = bad
	if err := s.mgr.CreateServiceDataImage(s.cfgWith("api-key")); refusalCode(err) != sc.CodeImageCreateFailed {
		t.Fatalf("a root mode of 0755: %v", err)
	}
	if exists(s.imgPath()) {
		t.Fatal("a disk with the wrong root mode was kept")
	}
}

// G4: the alive check and the unlink are one step under the VM operation lock.
func TestW2RemovalWaitsForTheVMOperationLockAndAliveBlocksIt(t *testing.T) {
	s := newSecFix(t)
	s.put("api-key", "v", 0o400)
	s.mustBoot(s.cfgWith("api-key"))
	// a live process blocks removal (the exported entry, which takes the lock)
	s.mgr.RemoveServiceSecretsDisk("service-probe")
	if !exists(s.imgPath()) || !exists(s.jailImg()) {
		t.Fatal("a live service lost its disk")
	}
	s.kill()
	unlock := s.mgr.lockVMOperation("service-probe")
	done := make(chan struct{})
	go func() { s.mgr.RemoveServiceSecretsDisk("service-probe"); close(done) }()
	select {
	case <-done:
		t.Fatal("the removal ran while the VM operation lock was held")
	case <-time.After(200 * time.Millisecond):
	}
	unlock()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the removal never ran after the lock was released")
	}
	if exists(s.imgPath()) || exists(s.jailImg()) {
		t.Fatal("a dead service kept its disk")
	}
}

// a stale jail copy (a crashed earlier boot) does not fail the next boot
func TestW2AStaleJailCopyDoesNotFailTheNextBoot(t *testing.T) {
	s := newSecFix(t)
	s.put("api-key", "v", 0o400)
	s.mustBoot(s.cfgWith("api-key"))
	s.kill() // crashed: nothing stopped, the jail copy stays
	if !exists(s.jailImg()) {
		t.Fatal("no jail copy to be stale")
	}
	next := s.cfgWith("api-key")
	next.Service.BootEpoch = 2
	m2 := s.restart() // the controller restarted over the crashed service
	m2.cfg.ServiceSecretsDir, m2.serviceSecretsOwnerUID = s.mgr.cfg.ServiceSecretsDir, s.mgr.serviceSecretsOwnerUID
	m2.cfg.MkfsExt4Path, m2.cfg.DebugfsPath, m2.secretsDownWait = s.mgr.cfg.MkfsExt4Path, s.mgr.cfg.DebugfsPath, s.mgr.secretsDownWait
	if _, err := bootService(m2, next); err != nil {
		t.Fatalf("a stale jail copy failed the boot: %v", err)
	}
	if !exists(s.jailImg()) {
		t.Fatal("the second boot has no jail copy")
	}
}

// G4 on the real stop and reap paths: both hold the VM operation lock through the removal.
func TestW2StopAndReapHoldTheVMOperationLockThroughTheRemoval(t *testing.T) {
	s := newSecFix(t)
	s.put("api-key", "v", 0o400)
	s.mustBoot(s.cfgWith("api-key"))
	if err := s.mgr.StopVM("service-probe"); err != nil { // stopped, tracked
		t.Fatal(err)
	}
	for name, call := range map[string]func(){
		"StopVM":          func() { _ = s.mgr.StopVM("service-probe") },
		"ReapUnmanagedVM": func() { _ = s.mgr.ReapUnmanagedVM("service-probe") },
	} {
		if err := s.mgr.CreateServiceDataImage(s.cfgWith("api-key")); err != nil {
			t.Fatal(err)
		}
		unlock := s.mgr.lockVMOperation("service-probe")
		done := make(chan struct{})
		go func() { call(); close(done) }()
		select {
		case <-done:
			t.Fatalf("%s ran while the VM operation lock was held", name)
		case <-time.After(200 * time.Millisecond):
		}
		if !exists(s.imgPath()) {
			t.Fatalf("%s removed the disk without the lock", name)
		}
		unlock()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatalf("%s never finished", name)
		}
		if exists(s.imgPath()) {
			t.Fatalf("%s left the disk", name)
		}
	}
}
