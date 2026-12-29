// Package server provides a shared HTTP server for go-choir services.
// It configures a health endpoint, graceful shutdown, and port configuration
// via environment variables.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/yusefmosiah/go-choir/internal/buildinfo"
	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/hostauth"
)

// healthResponse is the JSON structure returned by the /health endpoint.
type healthResponse struct {
	Status  string         `json:"status"`
	Service string         `json:"service"`
	Addr    string         `json:"addr,omitempty"`
	Build   buildinfo.Info `json:"build"`
}

// Server wraps an http.Server with go-choir service configuration.
type Server struct {
	serviceName string
	httpServer  *http.Server
	handler     http.Handler
	mux         *http.ServeMux
	addr        string
	// listener is written by Start (in the Start goroutine) and read by Addr
	// (which may run in any goroutine, e.g. the health handler invoked from a
	// test or an in-process caller). listenerMu guards all access to listener
	// so the read in Addr never races the write in Start. Without this lock the
	// race detector reports a data race on the listener pointer and on the
	// underlying net.TCPListener fields populated during net.Listen.
	listener      net.Listener
	listenerMu    sync.RWMutex
	udsListener   net.Listener
	once          sync.Once
	done          chan struct{}
	healthHandler http.HandlerFunc
	// onListen, when set, runs once after the TCP listener is bound and
	// published (S0a boot observer: marks the exact listen-ready boundary).
	onListen func()
	// listenerSource, when set, supplies the TCP listener Start serves on
	// instead of binding the address itself: a boot step that held the
	// address before Start (the autoputer's early health gate during the
	// store header/body split) hands its socket over with no unbound gap.
	listenerSource  func() (net.Listener, error)
	shutdownTimeout time.Duration
	// shutdownHooks run in order during Shutdown, after the HTTP server has
	// attempted to drain in-flight requests, each bounded by the
	// shutdown timeout.
	hookMu        sync.Mutex
	shutdownHooks []shutdownHook
}

type shutdownHook struct {
	run           func(context.Context)
	requiresDrain bool
}

// AddDrainedShutdownHook runs only after HTTP Shutdown reports success.
// Hooks that must also clean up on timeout use AddShutdownHook.
func (s *Server) AddDrainedShutdownHook(fn func(context.Context)) {
	s.addShutdownHook(shutdownHook{run: fn, requiresDrain: true})
}

// AddShutdownHook registers fn to run during Shutdown (SIGTERM or SIGINT),
// after the HTTP server stops accepting, with a context that expires at the
// shutdown timeout. The autoputer uses it to seal the open run-telemetry
// window. A hook that outlives its context is abandoned, not waited for.
func (s *Server) AddShutdownHook(fn func(ctx context.Context)) {
	s.addShutdownHook(shutdownHook{run: fn})
}

func (s *Server) addShutdownHook(hook shutdownHook) {
	if s == nil || hook.run == nil {
		return
	}
	s.hookMu.Lock()
	s.shutdownHooks = append(s.shutdownHooks, hook)
	s.hookMu.Unlock()
}

func (s *Server) runShutdownHooks(drained bool) {
	s.hookMu.Lock()
	hooks := append([]shutdownHook{}, s.shutdownHooks...)
	s.hookMu.Unlock()
	for _, hook := range hooks {
		if hook.requiresDrain && !drained {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), s.shutdownTimeout)
		done := make(chan struct{})
		go func() {
			defer close(done)
			hook.run(ctx)
		}()
		select {
		case <-done:
		case <-ctx.Done():
			log.Printf("%s: shutdown hook still running at the deadline; abandoned", s.serviceName)
		}
		cancel()
	}
}

// defaultBindHost is the default host address that services bind to.
// Binding to 127.0.0.1 (localhost only) ensures that internal service
// ports are not reachable from external networks, even if the host
// firewall is misconfigured. This is a defense-in-depth measure for
// VAL-DEPLOY-007: only the Caddy edge (ports 80/443) should be
// internet-reachable on Node B.
const defaultBindHost = "127.0.0.1"

const (
	defaultShutdownTimeout   = 10 * time.Second
	defaultReadHeaderTimeout = 30 * time.Second
	defaultReadTimeout       = 120 * time.Second
	defaultWriteTimeout      = 120 * time.Second
	defaultIdleTimeout       = 120 * time.Second
)

const (
	// BuildCommitHeader exposes the immutable commit compiled into the process.
	// Deployment acceptance uses this header because service-specific health
	// bodies are intentionally free to report different operational details.
	BuildCommitHeader  = "X-Choir-Build-Commit"
	BuildServiceHeader = "X-Choir-Build-Service"
)

// WithBuildIdentity adds immutable process identity to every response from a
// service. This keeps identity independent of custom health response schemas
// and of mutable deployment metadata.
func WithBuildIdentity(serviceName string, next http.Handler) http.Handler {
	if next == nil {
		next = http.NotFoundHandler()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(BuildCommitHeader, buildinfo.Commit)
		w.Header().Set(BuildServiceHeader, serviceName)
		next.ServeHTTP(w, r)
	})
}

// NewServer creates a new Server for the given service name and port.
// The port should be a string like "8081". Use PortFromEnv to resolve
// the port from an environment variable with a default.
//
// By default, the server binds to 127.0.0.1 (localhost only) so that
// internal service ports are not externally reachable. Set the
// SERVER_HOST environment variable to override the bind host (e.g.
// SERVER_HOST=0.0.0.0 to listen on all interfaces).
//
// A default /health endpoint is registered automatically. Services that
// need a custom health handler (e.g., to report upstream reachability)
// should call SetHealthHandler before Start.
func NewServer(serviceName, port string) *Server {
	mux := http.NewServeMux()
	bindHost := BindHostFromEnv()
	addr := fmt.Sprintf("%s:%s", bindHost, port)
	s := &Server{
		serviceName: serviceName,
		mux:         mux,
		addr:        addr,
		// Capacity one: Shutdown's non-blocking send must land even when
		// Start has not reached <-s.done yet, or the signal is lost and
		// Start blocks forever (docs/problems/server-shutdown-lost-wakeup-
		// 2026-10-23.md).
		done:            make(chan struct{}, 1),
		healthHandler:   nil, // set below after method receiver is available
		shutdownTimeout: ShutdownTimeoutFromEnv(),
	}
	// Set the default health handler and register the /health route.
	s.healthHandler = s.defaultHealthHandler
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		s.healthHandler(w, r)
	})
	// Every service serves runtime profiles to host-sourced callers.
	EnableContentionProfiles()
	mux.Handle(DebugPprofPrefix, http.HandlerFunc(serveDebugPprof))
	// Host-internal credential: checked once per request, stripped before
	// any handler (and so any reverse proxy to a guest) sees it
	// (docs/problems/loopback-is-a-credential-2026-10-14.md).
	hostauth.LogStartup(serviceName)
	// A relayed guest's identity (station R1): resolved once per request, a
	// forged or malformed pair refused before any route runs, the identity
	// stored for the checks that have only a context. One rule for every
	// service built here (internal/guestident).
	// The ingress's address must not be one a guest can hold: refuse to start
	// (the module also fails its evaluation for such an address).
	if err := guestident.ValidateConfigured(guestident.GuestPools...); err != nil {
		log.Fatalf("%s: %v", serviceName, err)
	}
	s.handler = WithBuildIdentity(serviceName, guestident.Middleware(hostauth.Middleware(mux)))
	s.httpServer = &http.Server{
		Addr:              addr,
		Handler:           s.handler,
		ReadHeaderTimeout: ReadHeaderTimeoutFromEnv(),
		ReadTimeout:       ReadTimeoutFromEnv(),
		WriteTimeout:      WriteTimeoutFromEnv(),
		IdleTimeout:       IdleTimeoutFromEnv(),
	}
	return s
}

// WrapHandler wraps the server's whole handler, in front of the build identity
// and the host credential check. It must be called before Start. A service
// uses it to put request-wide context on every route (the autoputer declares
// the owner as the reader of its owner routes).
func (s *Server) WrapHandler(wrap func(http.Handler) http.Handler) {
	s.handler = wrap(s.handler)
	s.httpServer.Handler = s.handler
}

// SetHealthHandler replaces the default /health handler with a custom
// one. This must be called before Start. It allows services like the
// proxy to report upstream reachability or other custom health state
// instead of the generic "ok" response.
func (s *Server) SetHealthHandler(handler http.HandlerFunc) {
	s.healthHandler = handler
}

// HealthHandler returns the currently installed /health handler so a caller can
// wrap it (e.g. gate readiness behind replay progress) without replacing the
// service-specific health body. May return nil before SetHealthHandler.
func (s *Server) HealthHandler() http.HandlerFunc {
	if s == nil {
		return nil
	}
	return s.healthHandler
}

// SetOnListen registers a one-shot callback that fires immediately after the
// TCP listener is bound inside Start. Must be called before Start.
func (s *Server) SetOnListen(fn func()) {
	s.onListen = fn
}

// SetListenerSource makes Start take its TCP listener from fn instead of
// binding ListenAddress itself. Must be called before Start.
func (s *Server) SetListenerSource(fn func() (net.Listener, error)) {
	s.listenerSource = fn
}

// ListenAddress is the "host:port" Start binds (configured, not bound).
func (s *Server) ListenAddress() string {
	return s.addr
}

// HandleFunc registers a handler for the given pattern on the server's mux.
// This must be called before Start.
func (s *Server) HandleFunc(pattern string, handler http.HandlerFunc) {
	s.mux.HandleFunc(pattern, handler)
}

// Handle registers an HTTP handler for the given pattern on the server's mux.
// This must be called before Start.
func (s *Server) Handle(pattern string, handler http.Handler) {
	s.mux.Handle(pattern, handler)
}

// ServeHTTP exposes the server mux for package tests and in-process callers
// that need to exercise the registered route table without binding a port.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

// SetUnixSocket configures an additional Unix domain socket listener.
// The socket file is created with 0600 permissions inside a 0700 directory.
// This must be called before Start.
func (s *Server) SetUnixSocket(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create unix socket directory: %w", err)
	}
	// Remove stale socket file if present.
	os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return fmt.Errorf("listen on unix socket %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return fmt.Errorf("chmod unix socket %s: %w", path, err)
	}
	s.udsListener = ln
	return nil
}

// defaultHealthHandler is the default HTTP handler for the /health endpoint.
// It returns a simple "ok" status with the service name and listening address.
func (s *Server) defaultHealthHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(healthResponse{
		Status:  "ok",
		Service: s.serviceName,
		Addr:    s.Addr(),
		Build:   buildinfo.Snapshot(s.serviceName),
	})
}

// Addr returns the address the server is listening on, in the form "host:port".
// Returns an empty string if the server hasn't started yet.
func (s *Server) Addr() string {
	s.listenerMu.RLock()
	defer s.listenerMu.RUnlock()
	if s.listener != nil {
		return s.listener.Addr().String()
	}
	return ""
}

// Start starts the HTTP server on TCP and optionally on a Unix domain socket.
// It blocks until the server is shut down via SIGTERM or SIGINT.
func (s *Server) Start() {
	// Set up signal channel for graceful shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(quit)

	go func() {
		sig := <-quit
		log.Printf("%s: received %s, shutting down gracefully", s.serviceName, sig)
		s.Shutdown()
	}()

	if s.udsListener != nil {
		go func() {
			log.Printf("%s: starting unix socket listener on %s", s.serviceName, s.udsListener.Addr())
			if err := s.httpServer.Serve(s.udsListener); err != http.ErrServerClosed {
				log.Printf("%s: unix socket server error: %v", s.serviceName, err)
			}
		}()
	}

	log.Printf("%s: starting server on %s", s.serviceName, s.addr)

	var ln net.Listener
	var err error
	if s.listenerSource != nil {
		ln, err = s.listenerSource()
	} else {
		ln, err = net.Listen("tcp", s.addr)
	}
	if err != nil {
		log.Fatalf("%s: failed to listen on %s: %v", s.serviceName, s.addr, err)
	}
	// Publish the listener under the lock so concurrent Addr callers never
	// observe a half-published pointer or race the net.Listen write.
	s.listenerMu.Lock()
	s.listener = ln
	s.listenerMu.Unlock()
	if s.onListen != nil {
		s.onListen()
	}

	if err := s.httpServer.Serve(ln); err != http.ErrServerClosed {
		log.Fatalf("%s: server error: %v", s.serviceName, err)
	}

	<-s.done
}

// Shutdown gracefully shuts down the server with the configured timeout.
func (s *Server) Shutdown() {
	ctx, cancel := context.WithTimeout(context.Background(), s.shutdownTimeout)
	defer cancel()
	err := s.httpServer.Shutdown(ctx)
	if err != nil {
		log.Printf("%s: shutdown error: %v", s.serviceName, err)
	}
	s.runShutdownHooks(err == nil)
	select {
	case s.done <- struct{}{}:
	default:
	}
	log.Printf("%s: server stopped", s.serviceName)
}

// PortFromEnv reads a port from the given environment variable, returning
// the defaultPort if the variable is unset or empty.
func PortFromEnv(envVar, defaultPort string) string {
	if v := os.Getenv(envVar); v != "" {
		return v
	}
	return defaultPort
}

// BindHostFromEnv reads the bind host from the SERVER_HOST environment
// variable, returning "127.0.0.1" if the variable is unset or empty.
// This controls which network interface the server listens on.
func BindHostFromEnv() string {
	if v := os.Getenv("SERVER_HOST"); v != "" {
		return v
	}
	return defaultBindHost
}

// ShutdownTimeoutFromEnv reads SERVER_SHUTDOWN_TIMEOUT as a Go duration.
func ShutdownTimeoutFromEnv() time.Duration {
	raw := os.Getenv("SERVER_SHUTDOWN_TIMEOUT")
	if raw == "" {
		return defaultShutdownTimeout
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return defaultShutdownTimeout
	}
	return d
}

// ReadHeaderTimeoutFromEnv reads SERVER_READ_HEADER_TIMEOUT as a Go duration.
func ReadHeaderTimeoutFromEnv() time.Duration {
	raw := os.Getenv("SERVER_READ_HEADER_TIMEOUT")
	if raw == "" {
		return defaultReadHeaderTimeout
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return defaultReadHeaderTimeout
	}
	return d
}

// ReadTimeoutFromEnv reads SERVER_READ_TIMEOUT as a Go duration.
func ReadTimeoutFromEnv() time.Duration {
	raw := os.Getenv("SERVER_READ_TIMEOUT")
	if raw == "" {
		return defaultReadTimeout
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return defaultReadTimeout
	}
	return d
}

// WriteTimeoutFromEnv reads SERVER_WRITE_TIMEOUT as a Go duration.
func WriteTimeoutFromEnv() time.Duration {
	raw := os.Getenv("SERVER_WRITE_TIMEOUT")
	if raw == "" {
		return defaultWriteTimeout
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return defaultWriteTimeout
	}
	return d
}

// IdleTimeoutFromEnv reads SERVER_IDLE_TIMEOUT as a Go duration.
func IdleTimeoutFromEnv() time.Duration {
	raw := os.Getenv("SERVER_IDLE_TIMEOUT")
	if raw == "" {
		return defaultIdleTimeout
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return defaultIdleTimeout
	}
	return d
}
