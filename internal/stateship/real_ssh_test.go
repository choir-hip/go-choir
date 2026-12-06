//go:build realtest && linux

package stateship

// THE SSH TIER. The transport here is the production one: sshRemote and sshStream
// (real.go), against a REAL sshd the fixture starts in the scratch directory: its
// own host key, its own sshd_config (a high loopback port, the pid file, the log
// and the authorized_keys under the scratch directory, no password, no PAM), its
// own known_hosts for the client; nothing of the host's sshd, host keys, ~/.ssh or
// agent is read. The authorized_keys use AuthorizedKeyLine, the form the nix module
// writes, with the same restrict,from=,command= options.
//
// What this still leaves unproved: the sudo hop (the module's `sudo -n <program>`
// forced command and its `env_keep` of SSH_ORIGINAL_COMMAND; here sshd runs as root and
// the forced command runs the binary directly), the real unprivileged `stateship`
// account, `from=` with the real tunnel address (here 127.0.0.1), and the host's own
// sshd configuration. Finding A (the trailer discarded by Close after receive stopped
// at END) lives in the gap between a local process and ssh; these cases run in that gap.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type sshdEnv struct {
	logPath, hostKey, authFile, bin string
	usePAM                          bool
	dir                             string
	port                            int
	cfgPath                         string
	pidFile                         string
	keys                            map[string]string // send, confirm, manifest: private key paths
	known                           string
	sshd                            *exec.Cmd
	sshBin                          string
}

func lookOrSkip(t *testing.T, name string) string {
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("no %s on PATH: the ssh tier needs openssh (nix-shell -p openssh)", name)
	}
	return p
}

// startSSHD starts a throwaway sshd for the scenario's source and configures the
// replica to reach it through the production sshRemote.
func startSSHD(t *testing.T, e *realEnv) *sshdEnv {
	t.Helper()
	sshdBin := lookOrSkip(t, "sshd")
	keygen := lookOrSkip(t, "ssh-keygen")
	sshBin := lookOrSkip(t, "ssh")
	scratch := envOr(t, "STATESHIP_REAL_SCRATCH")
	sd := &sshdEnv{dir: filepath.Join(scratch, "sshd", fmt.Sprintf("s%d", scenarioN)), keys: map[string]string{}, sshBin: sshBin}
	if err := os.MkdirAll(sd.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sd.port = ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	gen := func(name string) string {
		p := filepath.Join(sd.dir, name)
		sh(t, keygen, "-q", "-t", "ed25519", "-N", "", "-C", "stateship-real-tier", "-f", p)
		return p
	}
	hostKey := gen("hostkey")
	pubOf := func(path string) string {
		b, err := os.ReadFile(path + ".pub")
		if err != nil {
			t.Fatal(err)
		}
		f := strings.Fields(string(b))
		return f[0] + " " + f[1]
	}
	// the source's configuration must name absolute programs: the forced command's
	// environment is sshd's, not the test's
	e.srcCfg.BtrfsBin = lookOrSkip(t, "btrfs")
	if p, err := exec.LookPath("systemctl"); err == nil {
		e.srcCfg.SystemctlBin = p
	}
	if err := SaveConfigForTest(e.srcPath, e.srcCfg); err != nil {
		t.Fatal(err)
	}
	var authorized strings.Builder
	for _, sub := range []string{"send", "confirm", "manifest"} {
		sd.keys[sub] = gen("client-" + sub)
		authorized.WriteString(AuthorizedKeyLine("127.0.0.1", fmt.Sprintf("%s -config %s %s", e.bin, e.srcPath, sub), pubOf(sd.keys[sub])) + "\n")
	}
	authFile := filepath.Join(sd.dir, "authorized_keys")
	if err := os.WriteFile(authFile, []byte(authorized.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	sd.known = filepath.Join(sd.dir, "known_hosts")
	if err := os.WriteFile(sd.known, []byte(fmt.Sprintf("[127.0.0.1]:%d %s\n", sd.port, pubOf(hostKey))), 0o600); err != nil {
		t.Fatal(err)
	}
	sd.pidFile = filepath.Join(sd.dir, "sshd.pid")
	sd.cfgPath = filepath.Join(sd.dir, "sshd_config")
	sd.logPath = filepath.Join(sd.dir, "sshd.log")
	sd.hostKey, sd.authFile, sd.bin = hostKey, authFile, sshdBin
	t.Cleanup(func() {
		sd.stop(t)
		if t.Failed() { // the sshd's own log is gone with the scratch directory: print it
			sd.dump(t, "the test failed")
		}
	})
	// Preflight: the config parses, and a probe with the send key authenticates. An account
	// that is locked (a root with no password, as on NixOS) is refused by sshd when UsePAM is
	// no ("User root not allowed because account is locked", seen on Node B), so UsePAM yes is
	// tried first and no is the fallback for a host without PAM; both outcomes are printed.
	var outcomes []string
	for _, pam := range []bool{true, false} {
		sd.usePAM = pam
		sd.writeConfig(t)
		if out, err := exec.Command(sshdBin, "-t", "-f", sd.cfgPath).CombinedOutput(); err != nil {
			t.Fatalf("sshd -t -f %s failed: %v\n%s", sd.cfgPath, err, out)
		} else {
			logf(t, "sshd -t: config ok (UsePAM %v) %s", yn(pam), strings.TrimSpace(string(out)))
		}
		sd.start(t)
		out, perr := sd.probe()
		if perr == nil {
			logf(t, "preflight probe with the send key: authenticated (UsePAM %s); the forced command answered", yn(pam))
			outcomes = nil
			break
		}
		outcomes = append(outcomes, fmt.Sprintf("UsePAM %s: %v", yn(pam), perr))
		logf(t, "CLIENT ssh -v OUTPUT of the failed probe (UsePAM %s):\n%s", yn(pam), lastLines(out, 80))
		sd.dump(t, fmt.Sprintf("the probe failed with UsePAM %s", yn(pam)))
		sd.stop(t)
	}
	if outcomes != nil {
		t.Fatalf("no sshd configuration let the send key authenticate:\n%s", strings.Join(outcomes, "\n"))
	}
	logf(t, "throwaway sshd on 127.0.0.1:%d, config %s, log %s", sd.port, sd.cfgPath, sd.logPath)
	// the replica reaches it through the production code path
	e.repCfg.Peer, e.repCfg.SSHUser, e.repCfg.SSHPort = "127.0.0.1", "root", sd.port
	e.repCfg.SendKey, e.repCfg.ConfirmKey, e.repCfg.ManifestKey = sd.keys["send"], sd.keys["confirm"], sd.keys["manifest"]
	e.repCfg.KnownHosts, e.repCfg.SSHBin = sd.known, sshBin
	return sd
}

func yn(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func (sd *sshdEnv) writeConfig(t *testing.T) {
	conf := fmt.Sprintf(`Port %d
ListenAddress 127.0.0.1
HostKey %s
PidFile %s
AuthorizedKeysFile %s
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
UsePAM %s
StrictModes no
PermitRootLogin forced-commands-only
AllowUsers root
UseDNS no
LogLevel DEBUG2
`, sd.port, sd.hostKey, sd.pidFile, sd.authFile, yn(sd.usePAM))
	if err := os.WriteFile(sd.cfgPath, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
}

// start runs sshd by absolute path (OpenSSH 10 re-executes its own split binaries) with its
// log in the scratch directory (-E), and waits for the port.
func (sd *sshdEnv) start(t *testing.T) {
	_ = os.Remove(sd.logPath)
	sd.sshd = exec.Command(sd.bin, "-D", "-E", sd.logPath, "-f", sd.cfgPath)
	sd.sshd.WaitDelay = 5 * time.Second
	if err := sd.sshd.Start(); err != nil {
		t.Fatalf("starting %s: %v", sd.bin, err)
	}
	for i := 0; ; i++ {
		if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", sd.port), 200*time.Millisecond); err == nil {
			c.Close()
			return
		}
		if i >= 100 {
			sd.dump(t, "sshd did not listen")
			t.Fatalf("the throwaway sshd did not listen on 127.0.0.1:%d", sd.port)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// probe: one ssh with the send key and a command the forced command refuses. Authentication
// succeeded when ssh did not exit 255 (255 is ssh's own failure, Permission denied among them).
// The client's -v output is returned (key material is never printed by ssh -v: paths and
// fingerprints only).
func (sd *sshdEnv) probe() (string, error) {
	args := []string{"-v", "-F", "/dev/null", "-p", strconv.Itoa(sd.port), "-i", sd.keys["send"], "-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none", "-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile=" + sd.known, "-o", "GlobalKnownHostsFile=/dev/null", "-T", "-l", "root", "127.0.0.1", "probe-not-a-stateship-command"}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, sd.sshBin, args...)
	c.WaitDelay = 5 * time.Second
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	err := c.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 255 {
		return out.String(), fmt.Errorf("ssh exit 255 (authentication or connection failed)")
	}
	return out.String(), nil // authenticated: the forced command ran and refused the word, exit 1
}

// dump prints the sshd's own log (the scratch directory is deleted at the end of the run).
func (sd *sshdEnv) dump(t *testing.T, why string) {
	b, _ := os.ReadFile(sd.logPath)
	lines := strings.Split(string(b), "\n")
	if len(lines) > 150 {
		lines = lines[len(lines)-150:]
	}
	logf(t, "SSHD LOG (%s), last %d lines of %s:\n%s", why, len(lines), sd.logPath, strings.Join(lines, "\n"))
}

func logf2(t *testing.T, format string, a ...any) { logf(t, format, a...) }

// stop kills only the sshd whose pid file is in the scratch directory and whose command
// line names the scratch config.
func (sd *sshdEnv) stop(t *testing.T) {
	if sd.sshd == nil || sd.sshd.Process == nil {
		return
	}
	pid := sd.sshd.Process.Pid
	cl, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if pid > 1 && strings.Contains(string(cl), sd.cfgPath) {
		_ = sd.sshd.Process.Kill()
		_, _ = sd.sshd.Process.Wait()
	}
	_ = os.Remove(sd.pidFile)
	sd.sshd = nil
}

// raw runs `ssh` with one of the fixture's keys and an arbitrary remote command string,
// as an attacker holding the key would.
func (sd *sshdEnv) raw(key, remote string) (string, string, error) {
	args := []string{"-v", "-F", "/dev/null", "-p", strconv.Itoa(sd.port), "-i", sd.keys[key], "-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none", "-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile=" + sd.known, "-o", "GlobalKnownHostsFile=/dev/null", "-T", "-l", "root", "127.0.0.1"}
	if remote != "" {
		args = append(args, remote)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, sd.sshBin, args...)
	c.WaitDelay = 5 * time.Second
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	err := c.Run()
	return out.String(), errb.String(), err
}

// tapRemote wraps the production remote: it records the header of each stream and can
// kill the ssh client process after N bytes (the connection dying mid-stream).
type tapRemote struct {
	inner  Remote
	header sendHeader
	killAt int
	fired  bool
}

func (r *tapRemote) Send(ctx context.Context, parent string) (io.ReadCloser, error) {
	rc, err := r.inner.Send(ctx, parent)
	if err != nil {
		return nil, err
	}
	ss, ok := rc.(*sshStream)
	if !ok {
		return nil, fmt.Errorf("the production remote did not return an sshStream: %T", rc)
	}
	r.header = sendHeader{}
	return &tapStream{inner: ss, r: r}, nil
}
func (r *tapRemote) Confirm(ctx context.Context, id string) error { return r.inner.Confirm(ctx, id) }
func (r *tapRemote) Manifest(ctx context.Context) ([]byte, error) { return r.inner.Manifest(ctx) }

type tapStream struct {
	inner *sshStream
	r     *tapRemote
	n     int
	line  []byte
	seen  bool
}

func (s *tapStream) Read(b []byte) (int, error) {
	n, err := s.inner.Read(b)
	s.n += n
	if !s.seen {
		s.line = append(s.line, b[:n]...)
		if i := bytes.IndexByte(s.line, '\n'); i >= 0 {
			s.seen = true
			if h, _, herr := splitHeader(string(s.line[:i+1])); herr == nil {
				s.r.header = h
			}
		}
	}
	if s.r.killAt > 0 && s.n >= s.r.killAt && err == nil {
		_ = s.inner.cmd.Process.Kill() // the ssh client dies: the connection is cut
		s.r.killAt = 0
		s.r.fired = true
	}
	return n, err
}
func (s *tapStream) Close() error { return s.inner.Close() }
func (s *tapStream) Abort()       { s.inner.Abort() }

func sshScenario(t *testing.T) (*realEnv, *sshdEnv, *tapRemote) {
	e := newReal(t)
	sd := startSSHD(t, e)
	tap := &tapRemote{inner: NewSSHRemote(e.repCfg, false, true)}
	e.repD.Remote = tap
	return e, sd, tap
}

// A full pass and an incremental pass are accepted through the real ssh: receive returns
// at END, the trailer arrives afterwards, and close must not discard it or hang.
func TestRealSSHFullAndIncrementalPass(t *testing.T) {
	e, _, tap := sshScenario(t)
	start := time.Now()
	e.mustPass("full over ssh")
	took := time.Since(start)
	if tap.header.Parent != "none" {
		t.Fatalf("first send is not full: %+v", tap.header)
	}
	if took > drainGrace-2*time.Second {
		t.Fatalf("the full pass took %s: the stream's end waited for the drain grace (%s)", took, drainGrace)
	}
	e.mutate()
	e.clk.Advance(5 * time.Hour)
	start = time.Now()
	e.mustPass("incremental over ssh")
	if tap.header.Parent == "none" {
		t.Fatalf("second send was full: %+v", tap.header)
	}
	if took := time.Since(start); took > drainGrace-2*time.Second {
		t.Fatalf("the incremental pass took %s", took)
	}
	// confirm and manifest ran through their own keys on every pass
	if st := loadStatus(t, e); st.Manifest.Result != "ok" {
		t.Fatalf("%+v", st.Manifest)
	}
	if got := e.sourceIDs(); len(got) != 1 {
		t.Fatalf("the source holds %v after a confirmed pass", got)
	}
	// confirm of an identifier the source never issued: a typed refusal over ssh
	err := tap.Confirm(context.Background(), "ss-20200101T000000Z-00000000")
	mustRefuse(t, err, CodeUnknownID)
	// manifest returns the listing
	b, err := tap.Manifest(context.Background())
	if err != nil || !bytes.Contains(b, []byte("keys/k\t")) {
		t.Fatalf("%q %v", b, err)
	}
}

// a refusal arrives typed through the forced command and the real stdout
func TestRealSSHFrozenRefusalIsTyped(t *testing.T) {
	e, _, _ := sshScenario(t)
	freeze := filepath.Join(filepath.Dir(e.srcCfg.StatePath), "freeze")
	e.srcCfg.FreezeFile = freeze
	if err := SaveConfigForTest(e.srcPath, e.srcCfg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(freeze, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	mustRefuse(t, e.mustFail("a frozen source over ssh"), CodeFrozen)
	_ = os.Remove(freeze)
	e.mustPass("after the freeze is lifted")
}

// the forced command refuses what is not its grammar, and runs nothing else
func TestRealSSHForcedCommandRefusesWhatIsNotItsGrammar(t *testing.T) {
	e, sd, _ := sshScenario(t)
	scratch := os.Getenv("STATESHIP_REAL_SCRATCH")
	inject := filepath.Join(scratch, "INJECTED")
	_ = os.Remove(inject)
	cases := []struct{ key, remote string }{
		{"send", "none extra"},
		{"send", "none; touch " + inject},
		{"send", "$(touch " + inject + ")"},
		{"send", "`touch " + inject + "`"},
		{"send", "../../etc/passwd"},
		{"send", "reap"},
		{"send", "pull"},
		{"send", "sh -c id"},
		{"confirm", "none"},
		{"confirm", "ss-20200101T000000Z-00000000; touch " + inject},
		{"manifest", "anything"},
		{"manifest", "touch " + inject},
	}
	for _, c := range cases {
		out, cerr, err := sd.raw(c.key, c.remote)
		if err == nil {
			t.Errorf("%s key, %q: accepted (stdout %q)", c.key, c.remote, out)
			continue
		}
		var ref *Refusal
		first, _, _ := strings.Cut(out, "\n")
		if r, ok := parseRefusal(first); ok {
			ref = r
		}
		if ref == nil || (ref.Code != CodeGrammar && ref.Code != CodeUnknownID) {
			t.Errorf("%s key, %q: not refused in-band by the grammar: stdout %q err %v\nclient -v:\n%s", c.key, c.remote, out, err, lastLines(cerr, 40))
		}
	}
	if _, err := os.Stat(inject); err == nil {
		t.Fatal("a command injected through the remote command string ran")
	}
	if len(e.sourceIDs()) != 0 {
		t.Fatalf("a refused command made a snapshot: %v", e.sourceIDs())
	}
	// a key is bound to its command: the send key cannot make the sshd run confirm or anything else,
	// and a plain login with no command still gets the forced command, not a shell
	out, cerr, err := sd.raw("manifest", "")
	if err != nil || !strings.Contains(out, "keys/k\t") {
		t.Fatalf("the manifest key with no command: %v %q\nclient -v:\n%s", err, out, lastLines(cerr, 40))
	}
}

// the connection is cut mid-stream by killing the ssh client: refused, then recovered
func TestRealSSHClientKilledMidStreamIsRefusedAndRecovered(t *testing.T) {
	e, _, tap := sshScenario(t)
	e.mustPass("first over ssh")
	e.mutate()
	e.clk.Advance(5 * time.Hour)
	tap.killAt = 2 << 20
	e.mustFail("the ssh client killed mid-stream")
	if !tap.fired {
		t.Fatal("the ssh client was never killed: this case proved nothing")
	}
	if tap.header.Parent == "none" {
		t.Fatalf("the cut pass was a full send: %+v", tap.header)
	}
	e.clk.Advance(15 * time.Minute)
	tap.killAt = 0
	e.mustPass("recovery over ssh")
	if tap.header.Parent == "none" {
		t.Fatalf("the recovery was a full resend where the parent existed: %+v", tap.header)
	}
	if got := e.sourceIDs(); len(got) > 2 {
		t.Fatalf("source %v", got)
	}
}

func lastLines(s string, n int) string {
	l := strings.Split(s, "\n")
	if len(l) > n {
		l = l[len(l)-n:]
	}
	return strings.Join(l, "\n")
}
