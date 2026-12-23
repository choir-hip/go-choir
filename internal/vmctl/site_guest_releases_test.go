package vmctl

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/server"
)

// B1/B2/B3 regression: a site serves GET /internal/vmctl/guest-releases only
// on its host-local root-only unix socket, never on the tunnel mux, and the
// answer carries the releases its live/persisted VMs use plus known_vms so the
// retention script prunes only truly orphaned jails.

const (
	siteTestReleaseRunning = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	siteTestReleaseStopped = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	siteTestReleaseDisk    = "cccccccccccccccccccccccccccccccc"
)

func writeSiteTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func siteTestShortSocketPath(t *testing.T) string {
	t.Helper()
	// Unix socket paths have a short limit on some systems; keep it short even
	// when the test temp directory is deep.
	dir, err := os.MkdirTemp("", "vs-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.RemoveAll(dir)
	})
	return filepath.Join(dir, "local.sock")
}

type siteTestServer struct {
	ctl     *SiteController
	host    *fakeSiteHost
	state   string
	tunnel  *server.Server
	sock    string
	client  *http.Client
	cleanup func()
}

func newSiteTestServer(t *testing.T, token string) *siteTestServer {
	t.Helper()
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	host := newFakeSiteHost()
	ctl, err := NewSiteController(SiteConfig{
		SiteID:         "node-a",
		StateDir:       stateDir,
		StateFile:      filepath.Join(stateDir, ".site-instructions.json"),
		Host:           host,
		CurrentRelease: func() string { return siteTestReleaseRunning },
		FreeDisk:       func(string) (uint64, error) { return 1 << 40, nil },
		FreeMemMiB:     func() (int, error) { return 1 << 20, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	sock := siteTestShortSocketPath(t)
	restore := hostauth.SetForTesting(hostauth.ModeEnforce, token)
	tunnel := server.NewServer("site-test", "0")
	ctl.RegisterSiteRoutes(tunnel)
	mux := http.NewServeMux()
	ctl.RegisterLocalRoutes(mux)
	handler := server.WithBuildIdentity("vmctl-site-local", guestident.Middleware(hostauth.Middleware(mux)))
	ln, err := net.Listen("unix", sock)
	if err != nil {
		restore()
		t.Fatal(err)
	}
	srv := &http.Server{Handler: handler}
	done := make(chan struct{})
	go func() {
		_ = srv.Serve(ln)
		close(done)
	}()
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		},
	}}
	t.Cleanup(func() {
		_ = srv.Shutdown(context.Background())
		_ = ln.Close()
		_ = os.Remove(sock)
		<-done
		restore()
	})
	return &siteTestServer{ctl: ctl, host: host, state: stateDir, tunnel: tunnel, sock: sock, client: client}
}

func (f *siteTestServer) local(method, marker, token string, body io.Reader) (int, []byte) {
	req, err := http.NewRequest(method, "http://localhost"+SiteLocalGuestReleasesPath, body)
	if err != nil {
		panic(err)
	}
	if marker != "" {
		req.Header.Set(hostauth.MarkerHeader, marker)
	}
	if token != "" {
		req.Header.Set(hostauth.Header, token)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return 0, []byte(err.Error())
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func TestSiteLocalGuestReleasesEndpointAuthAndState(t *testing.T) {
	const token = "site-local-guest-releases-test-token-0123456789"
	f := newSiteTestServer(t, token)

	// State: one running VM, one stopped VM, one VM only on disk, a service VM,
	// plus a stale jail for an unknown VM.
	writeSiteTestFile(t, filepath.Join(f.state, "vm-run", "guest-release.json"), []byte(`{"release":"`+siteTestReleaseRunning+`"}`))
	writeSiteTestFile(t, filepath.Join(f.state, "vm-stopped", "guest-release.json"), []byte(`{"release":"`+siteTestReleaseStopped+`"}`))
	writeSiteTestFile(t, filepath.Join(f.state, "vm-disk", "guest-release.json"), []byte(`{"release":"`+siteTestReleaseDisk+`"}`))
	writeSiteTestFile(t, filepath.Join(f.state, "service-probe", "guest-release.json"), []byte(`{"release":"","kind":"service","service":{"name":"probe"}}`))
	if err := os.MkdirAll(filepath.Join(f.state, "receipts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(f.state, ".jail", "firecracker", "vm-stale", "root"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.host.vms["vm-run"] = &VMInstanceInfo{State: "running", Healthy: true, Epoch: 1}
	f.ctl.hc.mu.Lock()
	f.ctl.hc.st.VMs["vm-run"] = &siteVMRecord{ComputerID: "computer-test-run", VMID: "vm-run", Kind: "computer", PlacementEpoch: 1, BootEpoch: 1, Phase: "running", GuestRelease: siteTestReleaseRunning}
	f.ctl.hc.st.VMs["vm-stopped"] = &siteVMRecord{ComputerID: "computer-test-stopped", VMID: "vm-stopped", Kind: "computer", PlacementEpoch: 1, BootEpoch: 1, Phase: "stopped", GuestRelease: siteTestReleaseStopped}
	f.ctl.hc.mu.Unlock()

	// B1: the tunnel mux must not serve the release route at all (404), even
	// with an internal-caller marker and a valid host token.
	tunReq := httptest.NewRequest(http.MethodGet, SiteLocalGuestReleasesPath, nil)
	tunReq.Header.Set(hostauth.MarkerHeader, "true")
	tunReq.Header.Set(hostauth.Header, token)
	tunRec := httptest.NewRecorder()
	f.tunnel.ServeHTTP(tunRec, tunReq)
	if tunRec.Code != http.StatusNotFound {
		t.Fatalf("tunnel %s = %d, want 404", SiteLocalGuestReleasesPath, tunRec.Code)
	}

	// B2: the host-local socket enforces marker, transport and host token.
	for _, c := range []struct {
		name, method, marker, tok string
		want                      int
	}{
		{"missing marker", http.MethodGet, "", token, http.StatusForbidden},
		{"wrong marker", http.MethodGet, "yes", token, http.StatusForbidden},
		{"missing token", http.MethodGet, "true", "", http.StatusForbidden},
		{"wrong token", http.MethodGet, "true", "not-the-token", http.StatusForbidden},
		{"wrong method", http.MethodPost, "true", token, http.StatusMethodNotAllowed},
	} {
		if code, body := f.local(c.method, c.marker, c.tok, nil); code != c.want {
			t.Errorf("%s: status = %d %s, want %d", c.name, code, body, c.want)
		}
	}

	code, body := f.local(http.MethodGet, "true", token, nil)
	if code != http.StatusOK {
		t.Fatalf("local guest-releases = %d %s", code, body)
	}
	var got SiteGuestReleases
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("answer %s: %v", body, err)
	}
	if !got.Complete {
		t.Fatalf("complete = false for a fully readable site: %+v", got)
	}
	if got.Current != siteTestReleaseRunning {
		t.Fatalf("current = %q", got.Current)
	}
	byID := map[string]GuestReleaseEntry{}
	for _, e := range got.InUse {
		byID[e.ID] = e
	}
	run, ok := byID[siteTestReleaseRunning]
	if !ok || !reflect.DeepEqual(run.Running, []string{"vm-run"}) {
		t.Fatalf("running release entry = %+v (present %v), want running [vm-run]", run, ok)
	}
	if stop, ok := byID[siteTestReleaseStopped]; !ok || len(stop.Running) != 0 || stop.PinnedBy != "site-persisted" {
		t.Fatalf("stopped VM release entry = %+v (present %v), want pinned_by=site-persisted and not running", stop, ok)
	}
	if disk, ok := byID[siteTestReleaseDisk]; !ok || disk.PinnedBy != "site-persisted" {
		t.Fatalf("disk-only VM release %s entry = %+v (present %v), want pinned_by=site-persisted", siteTestReleaseDisk, disk, ok)
	}
	wantKnown := []string{"service-probe", "vm-disk", "vm-run", "vm-stopped"}
	if !reflect.DeepEqual(got.KnownVMs, wantKnown) {
		t.Fatalf("known_vms = %v, want %v", got.KnownVMs, wantKnown)
	}

	// An unreadable VM release (a known VM directory with no record or
	// fc-config release) must make complete=false and omit known_vms (fail closed).
	if err := os.MkdirAll(filepath.Join(f.state, "vm-unknown"), 0o755); err != nil {
		t.Fatal(err)
	}
	code, body = f.local(http.MethodGet, "true", token, nil)
	if code != http.StatusOK {
		t.Fatalf("local guest-releases with unknown VM = %d %s", code, body)
	}
	var unknown SiteGuestReleases
	if err := json.Unmarshal(body, &unknown); err != nil {
		t.Fatal(err)
	}
	if unknown.Complete {
		t.Fatalf("complete = true while vm-unknown has no determinable release: %+v", unknown)
	}
	if len(unknown.KnownVMs) != 0 {
		t.Fatalf("known_vms = %v, want omitted/nil when complete=false", unknown.KnownVMs)
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(body, &rawMap); err != nil {
		t.Fatal(err)
	}
	if _, present := rawMap["known_vms"]; present {
		t.Fatalf("known_vms key present in JSON when complete=false (%s); want omitted", string(body))
	}
}

func TestSiteLocalGuestReleasesRefusesWhenAuthNotEnforced(t *testing.T) {
	const token = "site-local-auth-off-test-token-0123456789abc"
	f := newSiteTestServer(t, token)
	restoreOff := hostauth.SetForTesting(hostauth.ModeOff, "")
	defer restoreOff()
	code, body := f.local(http.MethodGet, "true", "", nil)
	if code != http.StatusForbidden {
		t.Fatalf("auth off with marker: status = %d %s, want 403", code, body)
	}
	code, body = f.local(http.MethodGet, "true", token, nil)
	if code != http.StatusForbidden {
		t.Fatalf("auth off with marker+token: status = %d %s, want 403", code, body)
	}
}

func containsSiteTestString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func writeSiteTestRelease(t *testing.T, dir, id string, at time.Time) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	installed := map[string]string{
		"store_path":       "/nix/store/" + id + "-go-choir-guest-image",
		"first_current_at": at.UTC().Format(time.RFC3339),
	}
	raw, _ := json.Marshal(installed)
	writeSiteTestFile(t, filepath.Join(dir, "installed.json"), raw)
	for _, name := range []string{"vmlinux", "initrd", "rootfs.ext4", "storedisk.erofs", "release.json", "kernel-params", "build.json", "guest-image-manifest"} {
		writeSiteTestFile(t, filepath.Join(dir, name), []byte(name+"\n"))
	}
}

func TestSiteGuestReleaseRetentionScriptEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	for _, tool := range []string{"curl", "jq", "grep", "find", "awk", "sed", "du", "stat"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available", tool)
		}
	}
	const token = "site-retention-e2e-internal-token-0123456789ab"
	f := newSiteTestServer(t, token)
	const now = int64(1800000000)
	const curRel = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const auxRel = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const runRel = "cccccccccccccccccccccccccccccccc"
	const stopRel = "dddddddddddddddddddddddddddddddd"
	const oldRel = "ffffffffffffffffffffffffffffffff"
	const svcRelease = ""

	root := t.TempDir()
	relDir := filepath.Join(root, "rel")
	if err := os.MkdirAll(relDir, 0o755); err != nil {
		t.Fatal(err)
	}
	at := func(hoursAgo int) time.Time { return time.Unix(now-int64(hoursAgo)*3600, 0).UTC() }
	writeSiteTestRelease(t, filepath.Join(relDir, curRel), curRel, at(10))
	writeSiteTestRelease(t, filepath.Join(relDir, auxRel), auxRel, at(15))
	writeSiteTestRelease(t, filepath.Join(relDir, runRel), runRel, at(300))
	// Past the 168h support window: stopped VM's release must STILL be kept via pinned_by.
	writeSiteTestRelease(t, filepath.Join(relDir, stopRel), stopRel, at(300))
	writeSiteTestRelease(t, filepath.Join(relDir, oldRel), oldRel, at(310))
	link := filepath.Join(root, "guest")
	if err := os.Symlink("/nix/store/"+curRel+"-go-choir-guest-image", link); err != nil {
		t.Fatal(err)
	}

	// VM state: a running VM, a stopped VM, a service VM, and a record-only
	// VM (whose jail must still be kept because known_vms names it).
	writeSiteTestFile(t, filepath.Join(f.state, "vm-run", "guest-release.json"), []byte(`{"release":"`+runRel+`"}`))
	writeSiteTestFile(t, filepath.Join(f.state, "vm-stopped", "guest-release.json"), []byte(`{"release":"`+stopRel+`"}`))
	writeSiteTestFile(t, filepath.Join(f.state, "service-probe", "guest-release.json"), []byte(`{"release":"`+svcRelease+`","kind":"service","service":{"name":"probe"}}`))
	f.host.vms["vm-run"] = &VMInstanceInfo{State: "running", Healthy: true, Epoch: 1}
	f.ctl.hc.mu.Lock()
	f.ctl.hc.st.VMs["vm-run"] = &siteVMRecord{ComputerID: "computer-test-run", VMID: "vm-run", Kind: "computer", PlacementEpoch: 1, BootEpoch: 1, Phase: "running", GuestRelease: runRel}
	f.ctl.hc.st.VMs["vm-stopped"] = &siteVMRecord{ComputerID: "computer-test-stopped", VMID: "vm-stopped", Kind: "computer", PlacementEpoch: 1, BootEpoch: 1, Phase: "stopped", GuestRelease: stopRel}
	f.ctl.hc.st.VMs["vm-rec"] = &siteVMRecord{ComputerID: "computer-test-rec", VMID: "vm-rec", Kind: "computer", PlacementEpoch: 1, BootEpoch: 1, Phase: "stopped", GuestRelease: stopRel}
	f.ctl.hc.mu.Unlock()

	jailRoot := filepath.Join(f.state, ".jail", "firecracker")
	for _, vm := range []string{"vm-run", "vm-stopped", "service-probe", "vm-rec", "vm-orphan"} {
		writeSiteTestFile(t, filepath.Join(jailRoot, vm, "root", "store.img"), []byte("x"))
	}
	if err := os.MkdirAll(filepath.Join(f.state, ".jail", ".shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeSiteTestFile(t, filepath.Join(f.state, ".jail", ".shared", "keep.img"), []byte("x"))

	// Credential header file as systemd's LoadCredential would present it.
	credDir := filepath.Join(root, "creds")
	writeSiteTestFile(t, filepath.Join(credDir, "choir-internal-token.header"), []byte("X-Choir-Internal-Token: "+token+"\n"))
	// Stub pgrep: no Firecracker on this test machine names these VMs.
	stubBin := filepath.Join(root, "bin")
	if err := os.MkdirAll(stubBin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stubBin, "pgrep"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	_, file, _, _ := runtime.Caller(0)
	script := filepath.Join(filepath.Dir(file), "..", "..", "scripts", "node-b-guest-release-retention")
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("retention script %s: %v", script, err)
	}

	env := make([]string, 0, len(os.Environ())+12)
	for _, kv := range os.Environ() {
		name := kv
		for i := 0; i < len(kv); i++ {
			if kv[i] == '=' {
				name = kv[:i]
				break
			}
		}
		switch {
		case len(name) >= 8 && name[:8] == "GO_CHOIR":
			continue
		case len(name) >= 6 && name[:6] == "VMCTL_":
			continue
		case name == "CREDENTIALS_DIRECTORY" || name == "NO_PROXY" || name == "no_proxy":
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"GO_CHOIR_GUEST_RELEASES_DIR="+relDir,
		"GO_CHOIR_GUEST_LINK="+link,
		"GO_CHOIR_VMCTL_UNIX_SOCKET="+f.sock,
		"GO_CHOIR_VM_STATE_DIR="+f.state,
		"GO_CHOIR_PRUNE_JAILS=1",
		"GO_CHOIR_NOW_EPOCH=1800000000",
		"CREDENTIALS_DIRECTORY="+credDir,
		"NO_PROXY=*",
		"no_proxy=*",
		"PATH="+stubBin+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", script)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("retention script failed: %v\n%s", err, out)
	}
	t.Logf("retention output:\n%s", out)

	exists := func(path string) bool {
		_, err := os.Stat(path)
		return err == nil
	}
	// Releases: current, previous/aux, running, and the stopped VM's release
	// stay; the old unreferenced release goes.
	for _, id := range []string{curRel, auxRel, runRel, stopRel} {
		if !exists(filepath.Join(relDir, id)) {
			t.Errorf("release %s was deleted; want kept\n%s", id, out)
		}
	}
	if exists(filepath.Join(relDir, oldRel)) {
		t.Errorf("unreferenced old release %s was kept; want deleted\n%s", oldRel, out)
	}
	// Jails: every known VM keeps its jail; only the orphan goes.
	for _, vm := range []string{"vm-run", "vm-stopped", "service-probe", "vm-rec"} {
		if !exists(filepath.Join(jailRoot, vm)) {
			t.Errorf("known VM %s jail was deleted; want kept\n%s", vm, out)
		}
	}
	if exists(filepath.Join(jailRoot, "vm-orphan")) {
		t.Errorf("orphan jail vm-orphan was kept; want deleted\n%s", out)
	}
	if !exists(filepath.Join(f.state, ".jail", ".shared", "keep.img")) {
		t.Errorf(".jail/.shared was touched")
	}
}

func TestSiteGuestReleaseRetentionScriptFailClosedOnIncompleteInventory(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	for _, tool := range []string{"curl", "jq", "grep", "find", "awk", "sed", "du", "stat"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available", tool)
		}
	}
	const token = "site-retention-failclosed-token-0123456789abcd"
	f := newSiteTestServer(t, token)
	const now = int64(1800000000)
	const curRel = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const oldRel = "ffffffffffffffffffffffffffffffff"

	root := t.TempDir()
	relDir := filepath.Join(root, "rel")
	at := func(hoursAgo int) time.Time { return time.Unix(now-int64(hoursAgo)*3600, 0).UTC() }
	writeSiteTestRelease(t, filepath.Join(relDir, curRel), curRel, at(10))
	writeSiteTestRelease(t, filepath.Join(relDir, oldRel), oldRel, at(310))
	link := filepath.Join(root, "guest")
	if err := os.Symlink("/nix/store/"+curRel+"-go-choir-guest-image", link); err != nil {
		t.Fatal(err)
	}

	// Corrupt fc-config.json on disk for a VM that ALSO has a valid controller
	// record and valid guest-release.json: malformed Firecracker JSON must keep
	// complete=false and omit known_vms (never overridden by the record).
	writeSiteTestFile(t, filepath.Join(f.state, "vm-corrupt", "guest-release.json"), []byte(`{"release":"`+curRel+`"}`))
	writeSiteTestFile(t, filepath.Join(f.state, "vm-corrupt", "fc-config.json"), []byte(`{"broken":`))
	f.ctl.hc.mu.Lock()
	f.ctl.hc.st.VMs["vm-corrupt"] = &siteVMRecord{ComputerID: "computer-corrupt", VMID: "vm-corrupt", Kind: "computer", PlacementEpoch: 1, BootEpoch: 1, Phase: "stopped", GuestRelease: curRel}
	f.ctl.hc.mu.Unlock()

	// Base and tool layers past young age that would otherwise be swept must
	// also survive when complete=false on a site.
	const oldBase = "11111111111111111111111111111111"
	const oldTool = "22222222222222222222222222222222"
	basesDir := filepath.Join(root, "guest-bases")
	toolsDir := filepath.Join(root, "guest-tools")
	writeSiteTestFile(t, filepath.Join(basesDir, oldBase, "base.erofs"), []byte("base"))
	writeSiteTestFile(t, filepath.Join(toolsDir, oldTool, "tool.erofs"), []byte("tool"))
	oldMod := at(310)
	_ = os.Chtimes(filepath.Join(basesDir, oldBase), oldMod, oldMod)
	_ = os.Chtimes(filepath.Join(toolsDir, oldTool), oldMod, oldMod)

	// Even if a stale ownerships.json exists on disk, site mode must NEVER read it
	// or prune jails when complete=false.
	writeSiteTestFile(t, filepath.Join(f.state, "ownerships.json"), []byte(`{"ownerships":[]}`))
	jailRoot := filepath.Join(f.state, ".jail", "firecracker")
	writeSiteTestFile(t, filepath.Join(jailRoot, "vm-orphan", "root", "store.img"), []byte("x"))

	// Confirm vmctl reports complete=false and omits the known_vms key.
	code, body := f.local(http.MethodGet, "true", token, nil)
	if code != http.StatusOK {
		t.Fatalf("local guest-releases = %d %s", code, body)
	}
	var ans SiteGuestReleases
	if err := json.Unmarshal(body, &ans); err != nil {
		t.Fatal(err)
	}
	if ans.Complete || len(ans.KnownVMs) != 0 {
		t.Fatalf("expected complete=false and empty known_vms on corrupt fc-config.json, got %+v", ans)
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(body, &rawMap); err != nil {
		t.Fatal(err)
	}
	if _, present := rawMap["known_vms"]; present {
		t.Fatalf("known_vms key present when complete=false (%s); want omitted", string(body))
	}

	credDir := filepath.Join(root, "creds")
	writeSiteTestFile(t, filepath.Join(credDir, "choir-internal-token.header"), []byte("X-Choir-Internal-Token: "+token+"\n"))
	stubBin := filepath.Join(root, "bin")
	if err := os.MkdirAll(stubBin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stubBin, "pgrep"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	_, file, _, _ := runtime.Caller(0)
	script := filepath.Join(filepath.Dir(file), "..", "..", "scripts", "node-b-guest-release-retention")
	env := make([]string, 0, len(os.Environ())+12)
	for _, kv := range os.Environ() {
		name := kv
		for i := 0; i < len(kv); i++ {
			if kv[i] == '=' {
				name = kv[:i]
				break
			}
		}
		if (len(name) >= 8 && name[:8] == "GO_CHOIR") || (len(name) >= 6 && name[:6] == "VMCTL_") || name == "CREDENTIALS_DIRECTORY" || name == "NO_PROXY" || name == "no_proxy" {
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"GO_CHOIR_GUEST_RELEASES_DIR="+relDir,
		"GO_CHOIR_GUEST_BASES_DIR="+basesDir,
		"GO_CHOIR_GUEST_TOOLS_DIR="+toolsDir,
		"GO_CHOIR_GUEST_LINK="+link,
		"GO_CHOIR_VMCTL_UNIX_SOCKET="+f.sock,
		"GO_CHOIR_VM_STATE_DIR="+f.state,
		"GO_CHOIR_PRUNE_JAILS=1",
		"GO_CHOIR_NOW_EPOCH=1800000000",
		"CREDENTIALS_DIRECTORY="+credDir,
		"NO_PROXY=*",
		"no_proxy=*",
		"PATH="+stubBin+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", script)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("retention script failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(relDir, oldRel)); err != nil {
		t.Errorf("past-window release %s was deleted despite complete=false\n%s", oldRel, out)
	}
	if _, err := os.Stat(filepath.Join(basesDir, oldBase)); err != nil {
		t.Errorf("guest base %s was deleted despite complete=false\n%s", oldBase, out)
	}
	if _, err := os.Stat(filepath.Join(toolsDir, oldTool)); err != nil {
		t.Errorf("guest tool %s was deleted despite complete=false\n%s", oldTool, out)
	}
	if _, err := os.Stat(filepath.Join(jailRoot, "vm-orphan")); err != nil {
		t.Errorf("jail vm-orphan was deleted despite complete=false\n%s", out)
	}
}
