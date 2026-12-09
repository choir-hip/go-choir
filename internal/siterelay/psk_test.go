package siterelay

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Station Q1: a WireGuard preshared key on the seam, the interim
// post-quantum measure. The failure list, written before the code:
//
//  F1 peer-up with a valid psk file passes "preshared-key <file>" to wg set.
//  F2 peer-up with no psk file is unchanged: no preshared-key argument.
//  F3 a psk file that is empty, not base64, the wrong length, not mode 0600,
//     or not owned by the caller is a hard refusal: non-zero exit, a clear
//     line, no peer, the UDP admission closed. Never a silent skip.
//  F4 no output ever carries the key.
//  F5 the handshake check passes on a fresh handshake, fails on an old one and
//     on none (a PSK mismatch gives none), and reports, without failing, when
//     no peer is configured.
//  F6 the nix module carries the psk path in the path unit, and a timer and
//     a check unit on both hosts.
//  F7 the operator script generates (never overwrites, never prints), reports
//     status, and removes then reloads the peer.

const validPSK = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="

func (r *rig2) psk(content string, mode os.FileMode) string {
	p := filepath.Join(r.dir, "psk")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		r.t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		r.t.Fatal(err)
	}
	r.env = append(r.env, "SEAM_PSK_FILE="+p)
	return p
}

func pskRig(t *testing.T) *rig2 {
	r := newRulesRig(t, "", "iptables")
	r.must("fence-up")
	r.peerFiles("PEERKEY=", "192.0.2.1:51871")
	return r
}

func (r *rig2) calls() string {
	b, _ := os.ReadFile(filepath.Join(r.dir, "calls"))
	return string(b)
}

func TestPeerUpPassesAValidPresharedKey(t *testing.T) {
	r := pskRig(t)
	p := r.psk(validPSK+"\n", 0o600)
	out := r.must("peer-up")
	if !strings.Contains(r.calls(), "persistent-keepalive 25 preshared-key "+p) {
		t.Errorf("wg set lacks the preshared-key flag:\n%s", r.calls())
	}
	if strings.Contains(out, validPSK) || strings.Contains(r.calls(), validPSK) {
		t.Error("the key itself was printed or passed on a command line")
	}
	checkAll(t, r, 0, "")
}

func TestPeerUpWithNoPresharedKeyFileIsUnchanged(t *testing.T) {
	r := pskRig(t)
	r.env = append(r.env, "SEAM_PSK_FILE="+filepath.Join(r.dir, "absent"))
	r.must("peer-up")
	if strings.Contains(r.calls(), "preshared-key") {
		t.Errorf("a preshared-key flag with no file:\n%s", r.calls())
	}
	r2 := pskRig(t) // and with the variable unset altogether
	r2.must("peer-up")
	if strings.Contains(r2.calls(), "preshared-key") {
		t.Error("a preshared-key flag with no variable")
	}
}

func TestPeerUpRefusesAMalformedPresharedKey(t *testing.T) {
	for name, c := range map[string]struct {
		body string
		mode os.FileMode
	}{
		"empty":          {"", 0o600},
		"not base64":     {"this is not a key at all, it is long enough though!!\n", 0o600},
		"too short":      {"MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZQ==\n", 0o600},
		"too long":       {validPSK + "AAAA\n", 0o600},
		"two lines":      {validPSK + "\n" + validPSK + "\n", 0o600},
		"mode 0644":      {validPSK + "\n", 0o644},
		"mode 0640":      {validPSK + "\n", 0o640},
		"embedded space": {validPSK[:20] + " " + validPSK[21:] + "\n", 0o600},
		"embedded tab":   {validPSK[:20] + "\t" + validPSK[21:] + "\n", 0o600},
		"leading space":  {" " + validPSK + "\n", 0o600},
	} {
		t.Run(name, func(t *testing.T) {
			r := pskRig(t)
			r.psk(c.body, c.mode)
			out, err := r.run("peer-up")
			if err == nil {
				t.Fatalf("accepted:\n%s", out)
			}
			if !strings.Contains(out, "preshared key") || !strings.Contains(out, "the tunnel stays closed") {
				t.Errorf("no clear refusal:\n%s", out)
			}
			if strings.Contains(r.calls(), "wg set wg-test peer PEERKEY=") {
				t.Errorf("a peer was configured:\n%s", r.calls())
			}
			if strings.Contains(out, validPSK) {
				t.Error("the key was printed")
			}
			for i, s := range checkAll(t, r, 0, "") {
				if len(s.peers) != 0 || has(s.rules["INPUT"], "CHOIR-TUNNEL-UDP") {
					t.Errorf("instant %d: open after a refused key", i)
				}
			}
		})
	}
}

// --- the handshake check -------------------------------------------------

type chk struct {
	peers, hs, held string // wg output: peers, latest-handshakes, preshared-keys
	enrolled        bool   // the peer-key file exists
	psk             string // the psk file's content ("" = no file)
	stamp           int    // epoch of the peer-up stamp (0 = none)
}

func checkRun(t *testing.T, c chk, now int) (string, error) {
	dir := t.TempDir()
	wg := filepath.Join(dir, "wg")
	stub := "#!/usr/bin/env bash\nshift\ncase \"$1 $2\" in\n  'wg-test peers') printf '%s' \"$STUB_PEERS\" ;;\n  'wg-test latest-handshakes') printf '%s' \"$STUB_HS\" ;;\n  'wg-test preshared-keys') printf '%s' \"$STUB_HELD\" ;;\nesac\n"
	os.WriteFile(wg, []byte(stub), 0o755)
	env := append(os.Environ(), "SEAM_WG="+wg, "SEAM_IF=wg-test", "SEAM_HANDSHAKE_MAX=300",
		"SEAM_NOW="+itoa(now), "STUB_PEERS="+c.peers, "STUB_HS="+c.hs, "STUB_HELD="+c.held,
		"SEAM_PEER_KEY_FILE="+filepath.Join(dir, "peer-public-key"), "SEAM_PEER_ENDPOINT_FILE="+filepath.Join(dir, "peer-endpoint"),
		"SEAM_PSK_FILE="+filepath.Join(dir, "psk"), "SEAM_STAMP_FILE="+filepath.Join(dir, "stamp"))
	if c.enrolled {
		os.WriteFile(filepath.Join(dir, "peer-public-key"), []byte("K=\n"), 0o600)
	}
	if c.psk != "" {
		os.WriteFile(filepath.Join(dir, "psk"), []byte(c.psk+"\n"), 0o600)
	}
	if c.stamp != 0 {
		os.WriteFile(filepath.Join(dir, "stamp"), []byte(itoa(c.stamp)+"\n"), 0o600)
	}
	cmd := exec.Command("bash", filepath.Join("..", "..", "nix", "tunnel-handshake-check.sh"))
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestHandshakeCheckAge(t *testing.T) {
	const now = 1800000000
	hs := func(age int) string { return "K=\t" + itoa(now-age) + "\n" }
	for _, ok := range []int{60, 300} {
		if out, err := checkRun(t, chk{peers: "K=\n", hs: hs(ok), enrolled: true}, now); err != nil {
			t.Errorf("a %d s handshake failed: %v\n%s", ok, err, out)
		}
	}
	out, err := checkRun(t, chk{peers: "K=\n", hs: hs(301), enrolled: true}, now)
	if err == nil || !strings.Contains(out, "preshared") {
		t.Errorf("a stale handshake passed, or does not name the preshared key: %v\n%s", err, out)
	}
	if out, err := checkRun(t, chk{peers: "K=\n", hs: "K=\t0\n", enrolled: true}, now); err == nil {
		t.Errorf("no handshake ever (the PSK mismatch case) passed:\n%s", out)
	}
	if out, err := checkRun(t, chk{peers: "K=\n", hs: hs(-50), enrolled: true}, now); err == nil {
		t.Errorf("a handshake in the future passed:\n%s", out)
	}
	// Nothing enrolled: closed on purpose, passes.
	out, err = checkRun(t, chk{}, now)
	if err != nil || !strings.Contains(out, "closed") {
		t.Errorf("nothing enrolled must report closed and pass: %v\n%s", err, out)
	}
	// Enrolled but no peer (peer-up refused, e.g. a malformed key): FAILS.
	if out, err := checkRun(t, chk{enrolled: true}, now); err == nil || !strings.Contains(out, "refused") {
		t.Errorf("an enrolled peer that is not configured passed: %v\n%s", err, out)
	}
	// Just after a reload: NEVER is a grace, for 30 s only.
	if out, err := checkRun(t, chk{peers: "K=\n", hs: "K=\t0\n", enrolled: true, stamp: now - 10}, now); err != nil {
		t.Errorf("no grace after a reload: %v\n%s", err, out)
	}
	if _, err := checkRun(t, chk{peers: "K=\n", hs: "K=\t0\n", enrolled: true, stamp: now - 31}, now); err == nil {
		t.Error("the grace outlasted 30 s")
	}
}

func TestHandshakeCheckShowsTheKeyIsInUseAndNeverPrintsIt(t *testing.T) {
	const now = 1800000000
	fresh := "K=\t" + itoa(now-5) + "\n"
	out, err := checkRun(t, chk{peers: "K=\n", hs: fresh, enrolled: true, psk: validPSK, held: "K=\t" + validPSK + "\n"}, now)
	if err != nil || !strings.Contains(out, "matches") || strings.Contains(out, validPSK) {
		t.Errorf("a held key: %v\n%s", err, out)
	}
	// A file is there but the live peer has none (set before the file, or never reloaded).
	out, err = checkRun(t, chk{peers: "K=\n", hs: fresh, enrolled: true, psk: validPSK, held: "K=\t(none)\n"}, now)
	if err == nil || !strings.Contains(out, "MISSING") || strings.Contains(out, validPSK) {
		t.Errorf("a classical peer under a key file passed: %v\n%s", err, out)
	}
	other := "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=" // same shape, a different key below
	other = strings.Replace(other, "MDEy", "MDEz", 1)
	if _, err = checkRun(t, chk{peers: "K=\n", hs: fresh, enrolled: true, psk: validPSK, held: "K=\t" + other + "\n"}, now); err == nil {
		t.Error("a different live key passed")
	}
}

// --- the nix module ------------------------------------------------------

func TestSeamModuleCarriesThePresharedKeyAndTheCheck(t *testing.T) {
	code := stripNixComments(read(t, "nix/choir-site-seam.nix"))
	for _, want := range []string{
		`pskFile = "${keyDir}/psk";`,
		`export SEAM_PSK_FILE=${pskFile}`,
		`PathChanged = [ peerKeyFile peerEndpointFile pskFile ];`,
		`export SEAM_HANDSHAKE_MAX=300`,
		`export SEAM_STAMP_FILE=${stampFile}`,
		`systemd.services.go-choir-tunnel-handshake-check`,
		`systemd.timers.go-choir-tunnel-handshake-check`,
		`builtins.readFile ./tunnel-handshake-check.sh`,
	} {
		if !strings.Contains(code, want) {
			t.Errorf("choir-site-seam.nix lacks %q", want)
		}
	}
	// The check is on both hosts: not inside a home-only or db-only block.
	i := strings.Index(code, "systemd.timers.go-choir-tunnel-handshake-check")
	j := strings.Index(code, "systemd.timers.go-choir-tunnel-db-listen-check")
	if i < 0 || j < 0 || i > j {
		t.Error("the handshake check must be in the common block, ahead of the database blocks")
	}
}

// --- the operator script -------------------------------------------------

func opRun(t *testing.T, dir string, now int, args ...string) (string, error) {
	t.Helper()
	wg := "#!/usr/bin/env bash\ncase \"$1\" in\n  genpsk) echo " + validPSK + " ;;\n  show) case \"$3\" in peers) echo K= ;; latest-handshakes) printf 'K=\\t%s\\n' \"$STUB_TS\" ;; esac ;;\nesac\n"
	sc := "#!/usr/bin/env bash\necho \"systemctl $*\" >> \"$STUB_DIR/sc\"\n"
	os.WriteFile(filepath.Join(dir, "wg"), []byte(wg), 0o755)
	os.WriteFile(filepath.Join(dir, "systemctl"), []byte(sc), 0o755)
	cmd := exec.Command("bash", filepath.Join("..", "..", "scripts", "choir-seam-psk"))
	cmd.Args = append(cmd.Args, args...)
	cmd.Env = append(os.Environ(), "SEAM_KEY_DIR="+dir, "SEAM_WG="+filepath.Join(dir, "wg"),
		"SEAM_SYSTEMCTL="+filepath.Join(dir, "systemctl"), "SEAM_IF=wg-test", "STUB_DIR="+dir,
		"SEAM_NOW="+itoa(now), "STUB_TS="+itoa(now-42))
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestOperatorScript(t *testing.T) {
	dir := t.TempDir()
	out, err := opRun(t, dir, 1800000000, "generate")
	if err != nil {
		t.Fatalf("generate: %v\n%s", err, out)
	}
	if strings.Contains(out, validPSK) {
		t.Error("generate printed the key")
	}
	st, e := os.Stat(filepath.Join(dir, "psk"))
	if e != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("psk file missing or wrong mode: %v %v", e, st)
	}
	if out, err = opRun(t, dir, 1800000000, "generate"); err == nil {
		t.Errorf("generate overwrote:\n%s", out)
	}
	out, err = opRun(t, dir, 1800000000, "status")
	if err != nil || !strings.Contains(out, "0600") || !strings.Contains(out, "42") || strings.Contains(out, validPSK) {
		t.Errorf("status: %v\n%s", err, out)
	}
	if out, err = opRun(t, dir, 1800000000, "remove"); err != nil {
		t.Fatalf("remove: %v\n%s", err, out)
	}
	if _, e := os.Stat(filepath.Join(dir, "psk")); e == nil {
		t.Error("remove left the file")
	}
	sc, _ := os.ReadFile(filepath.Join(dir, "sc"))
	if !strings.Contains(string(sc), "reload go-choir-tunnel-peer.service") {
		t.Errorf("remove did not reload the peer: %q", sc)
	}
}

func TestPeerUpRefusesADanglingSymlinkAtTheKeyPath(t *testing.T) {
	r := pskRig(t)
	p := filepath.Join(r.dir, "psk")
	if err := os.Symlink(filepath.Join(r.dir, "nowhere"), p); err != nil {
		t.Fatal(err)
	}
	r.env = append(r.env, "SEAM_PSK_FILE="+p)
	out, err := r.run("peer-up")
	if err == nil || !strings.Contains(out, "preshared key") {
		t.Errorf("a dangling symlink was read as no key: %v\n%s", err, out)
	}
}

func TestAMalformedKeyOnReloadRemovesTheRunningPeer(t *testing.T) {
	r := pskRig(t)
	p := r.psk(validPSK+"\n", 0o600)
	r.must("peer-up")
	os.WriteFile(p, []byte("garbage\n"), 0o600)
	if _, err := r.run("peer-up"); err == nil {
		t.Fatal("a reload with a malformed key succeeded")
	}
	snaps := checkAll(t, r, 0, "")
	last := snaps[len(snaps)-1]
	if len(last.peers) != 0 || has(last.rules["INPUT"], "CHOIR-TUNNEL-UDP") && len(last.rules["CHOIR-TUNNEL-UDP"]) != 0 {
		t.Errorf("after the refused reload: peers %v udp %v", last.peers, last.rules["CHOIR-TUNNEL-UDP"])
	}
}
