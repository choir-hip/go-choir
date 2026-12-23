package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/siteforward"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
	"github.com/yusefmosiah/go-choir/internal/vmmanager"
	"github.com/yusefmosiah/go-choir/internal/vmrecords"
)

// siteHost is what the site's controller sees of the VM manager: the adapter,
// plus the process table and the reaper. A process table that cannot be read
// (the manager returns nil, never an empty map, for that) is an error, so a
// site never takes "I could not look" for "nothing is running".
type siteHost struct{ *vmManagerAdapter }

func (h siteHost) LiveVMs() (map[string][]int, error) {
	live := h.mgr.LiveFirecrackerVMs()
	if live == nil {
		return nil, errors.New("the host's process table cannot be read")
	}
	return live, nil
}

func (h siteHost) ReapVM(vmID string) error { return h.mgr.ReapUnmanagedVM(vmID) }

// GetVM is the manager's entry, except that a running entry the manager
// itself finds stale (vmmanager.RunningEntryIsStale: its PID is gone and the
// process table shows no Firecracker for it) is reported failed, so the
// site's status proves it down from the process table and a restart in place
// can start it; the manager's boot replaces the entry by the same rule. This
// is the site's view only. Home's GetVM also says "running" for a computer
// the registry is still booting, which has no process yet.
func (h siteHost) GetVM(vmID string) *vmctl.VMInstanceInfo {
	vm := h.vmManagerAdapter.GetVM(vmID)
	if vm == nil || vm.State != "running" || !h.mgr.RunningEntryIsStale(vmID) {
		return vm
	}
	failed := *vm
	failed.State, failed.Healthy = "failed", false
	return &failed
}

// runSiteMode is vmctl on a host that is not the home (station M5; the role is
// vmctl.ResolveRole). It builds the VM manager and the site's
// controller and nothing else: no ownership registry, no control database, no
// placement table or gate, no credential issuer, no route authority, no idle
// sweeper, no deploy refresh, no reattach loop, no start at boot. Its only
// routes are /health and the instructed operations of internal/vmctl/site_mode.go,
// each of which needs a signed instruction from home's vmctl.
//
// What the manager does at Start (internal/vmmanager/manager.go, Start): it
// reconciles firewall rules of vanished taps, loads snapshot reservations,
// prepares the jailer host and starts its health and snapshot-sweep loops. It
// adopts no VM and boots none; adoption is the separate ReattachVM call, which
// only the registry (not built here) and SiteController.Reconcile make, the
// latter only for a VM this site recorded as started under an instruction.
// A VM that survived a restart is re-adopted or killed and confirmed by
// Reconcile before the site serves; one the site has no record of is left alone
// and every operation on it answers that it cannot be proven down. Nothing on a
// site wakes a computer on a request: a stopped computer on a site is started
// only by home.
func runSiteMode(siteID string) {
	port := server.PortFromEnv("VMCTL_PORT", "8083")
	if !vmmanager.IsFirecrackerAvailable() {
		log.Fatal("vmctl (site): Firecracker is mandatory")
	}
	mgrCfg := vmmanager.LoadConfigFromEnv()
	if err := mgrCfg.Validate(); err != nil {
		log.Fatalf("vmctl (site): Firecracker config validation failed: %v", err)
	}
	mgr := vmmanager.NewManager(mgrCfg)
	if err := mgr.Start(); err != nil {
		log.Fatalf("vmctl (site): the VM manager cannot start (the error says whether a rule was read or changed): %v", err)
	}
	defer mgr.StopHealthChecks() // guests outlive vmctl, as on the home

	keyPath := strings.TrimSpace(os.Getenv("VMCTL_HOME_INSTRUCTION_PUBKEY_FILE"))
	if keyPath == "" {
		keyPath = "/etc/choir/home-instruction.pub"
	}
	verifier, err := vmctl.SiteVerifierFromFile(keyPath, siteID)
	if verifier != nil {
		// Nonces are remembered in memory only: an instruction issued before this
		// start is refused, so a restart opens no replay window.
		verifier.NotBefore = time.Now()
	}
	if err != nil {
		// Not fatal: a site with no key refuses every instruction, so it starts
		// nothing, and its health says what is missing.
		log.Printf("vmctl (site %s): WARNING: no home instruction key (%v): this site starts nothing until one is installed", siteID, err)
		verifier = nil
	}
	// The key the home's proxy signs the forwards of a browser's requests with
	// (internal/siteforward). It is a different key from the instruction key, and
	// its public half is a different file. A site without it still starts and
	// stops what home instructs; it refuses every forward.
	forward, err := siteForwardVerifier(os.Getenv, siteID, time.Now())
	if err != nil {
		log.Printf("vmctl (site %s): WARNING: no home forwarding key (%v): this site refuses every request forwarded for a computer on it until one is installed", siteID, err)
	}
	ctl, err := vmctl.NewSiteController(vmctl.SiteConfig{
		SiteID:   siteID,
		StateDir: mgrCfg.StateDir,
		Verifier: verifier,
		Forward:  forward,
		Host:     siteHost{&vmManagerAdapter{mgr: mgr}},
		HasRelease: func(id string) bool {
			cur, _ := mgr.CurrentGuestReleaseInfo()
			return cur != "" && cur == id
		},
		CurrentRelease: func() string { cur, _ := mgr.CurrentGuestReleaseInfo(); return cur },
		LaunchRelease:  mgr.LaunchReleaseID,
		ReleaseContent: mgr.ReleaseContentKey,
		ManagerUsage: func() vmctl.SiteManagerReleaseUsage {
			u := mgr.GuestReleaseUsage()
			out := vmctl.SiteManagerReleaseUsage{
				Retain:   u.Retain,
				Current:  u.Current,
				Complete: u.Complete,
				InUse:    make([]vmctl.GuestReleaseEntry, 0, len(u.InUse)),
			}
			for _, e := range u.InUse {
				out.InUse = append(out.InUse, vmctl.GuestReleaseEntry{
					ID:        e.ID,
					BaseID:    e.BaseID,
					ToolIDs:   append([]string(nil), e.ToolIDs...),
					Running:   append([]string(nil), e.Running...),
					Snapshots: append([]string(nil), e.Snapshots...),
					PinnedBy:  e.PinnedBy,
				})
			}
			return out
		},
		StateFile:      vmrecords.SiteInstructions(mgrCfg.StateDir),
		ServiceCeiling: serviceCeilingLoader(os.Getenv),
		JailChrootBase: mgrCfg.Jailer.ChrootBase,
		JailExecName: func() string {
			fcBin := mgrCfg.FirecrackerBinPath
			if resolved, err := filepath.EvalSymlinks(fcBin); err == nil {
				fcBin = resolved
			}
			return filepath.Base(fcBin)
		}(),
	})
	if err != nil {
		log.Fatalf("vmctl (site): %v", err)
	}
	for _, line := range ctl.Reconcile() {
		log.Printf("<3>vmctl (site %s): ERROR reconcile: %s", siteID, line)
	}
	s := server.NewServer("vmctl", port)
	ctl.RegisterSiteRoutes(s)
	// Bound to the tunnel address (or anywhere but loopback), /health is a bare
	// liveness answer: no build, no address, no state.
	if h := siteHealthHandler(server.BindHostFromEnv()); h != nil {
		s.SetHealthHandler(h)
	}
	// The site's own retention unit (go-choir-guest-release-retention) reads
	// the one release-usage route on a host-local root-only unix socket. It is
	// deliberately NOT on the tunnel mux above: the tunnel advertises only
	// /health and signed home instructions, and internal callers cannot come
	// from the tunnel's address. Without VMCTL_LOCAL_SOCKET the route is not
	// served (retention fails closed and deletes nothing).
	if localSocket := strings.TrimSpace(os.Getenv("VMCTL_LOCAL_SOCKET")); localSocket != "" {
		closeLocal, lerr := startSiteLocalSocket(localSocket, ctl)
		if lerr != nil {
			log.Fatalf("vmctl (site %s): host-local socket %s: %v", siteID, localSocket, lerr)
		}
		log.Printf("vmctl (site %s): host-local read-only guest-releases socket on %s", siteID, localSocket)
		s.AddShutdownHook(func(ctx context.Context) { closeLocal(ctx) })
		defer func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			closeLocal(ctx)
		}()
	}
	log.Printf("vmctl: SITE MODE for %s: no placements, no credentials, no registry; starts a VM only on home's signed instruction", siteID)
	s.Start()
}

// startSiteLocalSocket serves the site's host-local read-only routes on a
// unix socket in a root-only directory, created 0600 and removed on close. It
// has its own mux (separate from the tunnel server) carrying only what
// RegisterLocalRoutes adds, and is wrapped with the same build identity and
// host credential middleware a service gets so a wrong or missing token is
// refused before the handler.
func startSiteLocalSocket(path string, ctl *vmctl.SiteController) (func(context.Context), error) {
	dir := filepath.Dir(path)
	// The socket's directory is the root-only fence around the credential-
	// authenticating route: reject a symlinked parent outright and make the
	// real directory 0700 before anything is bound inside it.
	if fi, err := os.Lstat(dir); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("local socket directory %s is a symlink", dir)
		}
		if !fi.IsDir() {
			return nil, fmt.Errorf("local socket directory %s is not a directory", dir)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("stat local socket directory: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create local socket directory: %w", err)
	}
	if fi, err := os.Lstat(dir); err != nil {
		return nil, fmt.Errorf("stat local socket directory: %w", err)
	} else if fi.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("local socket directory %s is a symlink", dir)
	} else if !fi.IsDir() {
		return nil, fmt.Errorf("local socket directory %s is not a directory", dir)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, fmt.Errorf("chmod local socket directory: %w", err)
	}
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("path exists and is not a socket")
		}
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("remove stale socket: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("stat socket: %w", err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("listen: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("chmod socket: %w", err)
	}
	mux := http.NewServeMux()
	ctl.RegisterLocalRoutes(mux)
	handler := server.WithBuildIdentity("vmctl-site-local", guestident.Middleware(hostauth.Middleware(mux)))
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("vmctl (site): host-local socket %s: %v", path, err)
		}
	}()
	var once sync.Once
	return func(ctx context.Context) {
		once.Do(func() {
			_ = srv.Shutdown(ctx)
			_ = ln.Close()
			_ = os.Remove(path)
		})
	}, nil
}

// siteForwardVerifier reads the public half of home's forwarding key from
// VMCTL_HOME_FORWARD_PUBKEY_FILE (default /etc/choir/home-forward.pub). Its nonces
// are in memory only, so a forward signed before start is refused (NotBefore).
func siteForwardVerifier(getenv func(string) string, siteID string, started time.Time) (*siteforward.Verifier, error) {
	path := strings.TrimSpace(getenv("VMCTL_HOME_FORWARD_PUBKEY_FILE"))
	if path == "" {
		path = "/etc/choir/home-forward.pub"
	}
	pub, err := vmctl.LoadInstructionPublicKey(path)
	if err != nil {
		return nil, err
	}
	v := siteforward.NewVerifier(pub, siteID)
	v.NotBefore = started
	return v, nil
}

// siteHealthHandler is the /health a site serves when its listener is not
// loopback (the tunnel address): {"status":"ok"} and nothing else. On loopback it
// is nil and the server's own answer stands.
func siteHealthHandler(bindHost string) http.HandlerFunc {
	if ip, err := netip.ParseAddr(strings.TrimSpace(bindHost)); err == nil && ip.IsLoopback() || strings.TrimSpace(bindHost) == "" {
		return nil
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}` + "\n"))
	}
}
