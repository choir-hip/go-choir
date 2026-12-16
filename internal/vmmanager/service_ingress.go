package vmmanager

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// Host-side loopback TCP forwarder for service VMs that declare an inbound HTTP
// serving port (S7 serving port).
//
// A service microVM's guest IP is dynamically allocated per launch from the
// per-VM /30 pool (service_launch.go). This forwarder binds a stable loopback
// socket on 127.0.0.1:<hostPort> (never 0.0.0.0) and proxies TCP streams to
// <currentGuestIP>:<guestPort>, updating its target on relaunch/reattach and
// tearing down cleanly (listener + all active connections + goroutines) on stop.

const (
	serviceIngressDefaultMaxConns    = 512
	serviceIngressDefaultDialTimeout = 5 * time.Second
)

type serviceIngressManager struct {
	mu          sync.Mutex
	byVM        map[string]*serviceForwarder
	byPort      map[int]string
	listenFn    func(network, address string) (net.Listener, error)
	dialTimeout time.Duration
	maxConns    int
}

func newServiceIngressManager() *serviceIngressManager {
	return &serviceIngressManager{
		byVM:        make(map[string]*serviceForwarder),
		byPort:      make(map[int]string),
		listenFn:    net.Listen,
		dialTimeout: serviceIngressDefaultDialTimeout,
		maxConns:    serviceIngressDefaultMaxConns,
	}
}

// Ensure starts or retargets the loopback forwarder for vmID on
// 127.0.0.1:<hostPort> -> targetAddr. Refuses non-unprivileged ports, empty
// targets, and hostPort collisions with another service VM.
func (im *serviceIngressManager) Ensure(vmID string, hostPort int, targetAddr string) error {
	if strings.TrimSpace(vmID) == "" {
		return errors.New("service ingress: vm_id is required")
	}
	if hostPort < sc.MinServiceGuestPort || hostPort > sc.MaxServiceGuestPort {
		return sc.Refuse(sc.CodeInvalidLaunch, "service ingress host_port %d is outside %d..%d", hostPort, sc.MinServiceGuestPort, sc.MaxServiceGuestPort)
	}
	if strings.TrimSpace(targetAddr) == "" {
		return errors.New("service ingress: target address is required")
	}

	im.mu.Lock()
	if owner, taken := im.byPort[hostPort]; taken && owner != vmID {
		im.mu.Unlock()
		return fmt.Errorf("service ingress: 127.0.0.1:%d is already bound by %s", hostPort, owner)
	}
	if cur := im.byVM[vmID]; cur != nil {
		if cur.hostPort == hostPort {
			im.mu.Unlock()
			cur.Retarget(targetAddr)
			return nil
		}
		delete(im.byVM, vmID)
		if im.byPort[cur.hostPort] == vmID {
			delete(im.byPort, cur.hostPort)
		}
		im.mu.Unlock()
		cur.Close()
		im.mu.Lock()
		if owner, taken := im.byPort[hostPort]; taken && owner != vmID {
			im.mu.Unlock()
			return fmt.Errorf("service ingress: 127.0.0.1:%d is already bound by %s", hostPort, owner)
		}
		if existing := im.byVM[vmID]; existing != nil {
			im.mu.Unlock()
			if existing.hostPort == hostPort {
				existing.Retarget(targetAddr)
				return nil
			}
			return fmt.Errorf("service ingress: concurrent ingress change for %s", vmID)
		}
	}

	listen := im.listenFn
	if listen == nil {
		listen = net.Listen
	}
	dialTimeout := im.dialTimeout
	if dialTimeout <= 0 {
		dialTimeout = serviceIngressDefaultDialTimeout
	}
	maxConns := im.maxConns
	if maxConns <= 0 {
		maxConns = serviceIngressDefaultMaxConns
	}
	listenAddr := fmt.Sprintf("127.0.0.1:%d", hostPort)
	ln, err := listen("tcp4", listenAddr)
	if err != nil {
		im.mu.Unlock()
		return fmt.Errorf("service ingress bind %s for %s: %w", listenAddr, vmID, err)
	}
	// Verify the listener really bound loopback (defense in depth).
	if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok && !tcpAddr.IP.IsLoopback() {
		_ = ln.Close()
		im.mu.Unlock()
		return fmt.Errorf("service ingress: refused non-loopback listener address %s for %s", ln.Addr(), vmID)
	}

	fwd := newServiceForwarder(vmID, hostPort, ln, targetAddr, dialTimeout, maxConns)
	im.byVM[vmID] = fwd
	im.byPort[hostPort] = vmID
	im.mu.Unlock()
	log.Printf("vmmanager: service ingress listening on %s -> %s (%s)", ln.Addr(), targetAddr, vmID)
	return nil
}

// Stop closes the loopback forwarder for vmID, if any, and waits for all of its
// sockets and goroutines to finish.
func (im *serviceIngressManager) Stop(vmID string) {
	if im == nil {
		return
	}
	im.mu.Lock()
	fwd := im.byVM[vmID]
	if fwd != nil {
		delete(im.byVM, vmID)
		if im.byPort[fwd.hostPort] == vmID {
			delete(im.byPort, fwd.hostPort)
		}
	}
	im.mu.Unlock()
	if fwd != nil {
		fwd.Close()
		log.Printf("vmmanager: service ingress stopped on 127.0.0.1:%d (%s)", fwd.hostPort, vmID)
	}
}

// StopAll closes every active service ingress forwarder.
func (im *serviceIngressManager) StopAll() {
	if im == nil {
		return
	}
	im.mu.Lock()
	all := make([]*serviceForwarder, 0, len(im.byVM))
	for _, fwd := range im.byVM {
		all = append(all, fwd)
	}
	im.byVM = make(map[string]*serviceForwarder)
	im.byPort = make(map[int]string)
	im.mu.Unlock()
	for _, fwd := range all {
		fwd.Close()
	}
}

// TargetOf returns the current listen address, hostPort and guest target for vmID.
func (im *serviceIngressManager) TargetOf(vmID string) (listenAddr string, hostPort int, target string, ok bool) {
	if im == nil {
		return "", 0, "", false
	}
	im.mu.Lock()
	fwd := im.byVM[vmID]
	im.mu.Unlock()
	if fwd == nil {
		return "", 0, "", false
	}
	t := ""
	if p := fwd.target.Load(); p != nil {
		t = *p
	}
	return fwd.ln.Addr().String(), fwd.hostPort, t, true
}

type serviceForwarder struct {
	vmID        string
	hostPort    int
	ln          net.Listener
	target      atomic.Pointer[string]
	dialTimeout time.Duration
	sem         chan struct{}

	connsMu sync.Mutex
	closed  bool
	conns   map[net.Conn]struct{}

	wg sync.WaitGroup
}

func newServiceForwarder(vmID string, hostPort int, ln net.Listener, targetAddr string, dialTimeout time.Duration, maxConns int) *serviceForwarder {
	f := &serviceForwarder{
		vmID:        vmID,
		hostPort:    hostPort,
		ln:          ln,
		dialTimeout: dialTimeout,
		sem:         make(chan struct{}, maxConns),
		conns:       make(map[net.Conn]struct{}),
	}
	t := targetAddr
	f.target.Store(&t)
	f.wg.Add(1)
	go f.acceptLoop()
	return f
}

// Retarget atomically swaps the backend target address and closes active
// connections pointed at the old guest so callers immediately reconnect to the
// new guest IP without releasing the host loopback listener.
func (f *serviceForwarder) Retarget(targetAddr string) {
	t := targetAddr
	prev := f.target.Swap(&t)
	if prev != nil && *prev == targetAddr {
		return
	}
	f.closeActiveConns()
	log.Printf("vmmanager: service ingress retargeted 127.0.0.1:%d -> %s (%s)", f.hostPort, targetAddr, f.vmID)
}

func (f *serviceForwarder) Close() {
	f.connsMu.Lock()
	already := f.closed
	f.closed = true
	active := make([]net.Conn, 0, len(f.conns))
	for c := range f.conns {
		active = append(active, c)
	}
	f.conns = make(map[net.Conn]struct{})
	f.connsMu.Unlock()
	if !already {
		_ = f.ln.Close()
	}
	for _, c := range active {
		_ = c.Close()
	}
	f.wg.Wait()
}

func (f *serviceForwarder) closeActiveConns() {
	f.connsMu.Lock()
	active := make([]net.Conn, 0, len(f.conns))
	for c := range f.conns {
		active = append(active, c)
	}
	f.connsMu.Unlock()
	for _, c := range active {
		_ = c.Close()
	}
}

func (f *serviceForwarder) trackConn(c net.Conn) bool {
	f.connsMu.Lock()
	defer f.connsMu.Unlock()
	if f.closed {
		return false
	}
	f.conns[c] = struct{}{}
	return true
}

func (f *serviceForwarder) untrackConn(c net.Conn) {
	f.connsMu.Lock()
	delete(f.conns, c)
	f.connsMu.Unlock()
	_ = c.Close()
}

func (f *serviceForwarder) isClosed() bool {
	f.connsMu.Lock()
	closed := f.closed
	f.connsMu.Unlock()
	return closed
}

func (f *serviceForwarder) acceptLoop() {
	defer f.wg.Done()
	for {
		conn, err := f.ln.Accept()
		if err != nil {
			if f.isClosed() || errors.Is(err, net.ErrClosed) {
				return
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				time.Sleep(10 * time.Millisecond)
				continue
			}
			return
		}
		select {
		case f.sem <- struct{}{}:
			f.wg.Add(1)
			go f.handleConn(conn)
		default:
			_ = conn.Close()
		}
	}
}

func (f *serviceForwarder) handleConn(client net.Conn) {
	defer func() {
		<-f.sem
		f.wg.Done()
	}()
	if !f.trackConn(client) {
		_ = client.Close()
		return
	}
	defer f.untrackConn(client)

	tp := f.target.Load()
	if tp == nil || *tp == "" {
		return
	}
	dialer := net.Dialer{Timeout: f.dialTimeout, KeepAlive: 30 * time.Second}
	backend, err := dialer.Dial("tcp4", *tp)
	if err != nil {
		return
	}
	if !f.trackConn(backend) {
		_ = backend.Close()
		return
	}
	defer f.untrackConn(backend)

	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := io.Copy(backend, client); err != nil {
			_ = backend.Close()
			_ = client.Close()
			return
		}
		closeWrite(backend)
	}()
	if _, err := io.Copy(client, backend); err != nil {
		_ = client.Close()
		_ = backend.Close()
	} else {
		closeWrite(client)
	}
	<-done
}

func closeWrite(c net.Conn) {
	type halfCloser interface{ CloseWrite() error }
	if hc, ok := c.(halfCloser); ok {
		_ = hc.CloseWrite()
	}
}

// --- Manager integration -----------------------------------------------------

func (m *Manager) ingress() *serviceIngressManager {
	m.ingressOnce.Do(func() {
		m.svcIngress = newServiceIngressManager()
	})
	return m.svcIngress
}

// ensureServiceIngress binds or retargets the host loopback forwarder for a
// service VM with a non-nil HTTPIngress. No-op when ingress is nil.
func (m *Manager) ensureServiceIngress(vmID, guestIP string, ingress *sc.ServiceHTTPIngress) error {
	if ingress == nil {
		return nil
	}
	target := net.JoinHostPort(guestIP, fmt.Sprintf("%d", ingress.GuestPort))
	return m.ingress().Ensure(vmID, ingress.HostPort, target)
}

func (m *Manager) stopServiceIngress(vmID string) {
	if m == nil || m.svcIngress == nil {
		return
	}
	m.svcIngress.Stop(vmID)
}

func (m *Manager) stopAllServiceIngress() {
	if m == nil || m.svcIngress == nil {
		return
	}
	m.svcIngress.StopAll()
}

// ServiceIngressTarget returns the live loopback listener address, host port
// and guest target for vmID, if any.
func (m *Manager) ServiceIngressTarget(vmID string) (listenAddr string, hostPort int, target string, ok bool) {
	if m == nil || m.svcIngress == nil {
		return "", 0, "", false
	}
	return m.svcIngress.TargetOf(vmID)
}
