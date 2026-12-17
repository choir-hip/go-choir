// Command choir-fixture is Mission 22's local disposable Choir fixture: a
// real Choir auth.Store, a real computer-bound API key, and the real Choir
// FilesHandler over a temporary files root. It lets Scripta's E1 test run
// without the owner's staging drill account.
//
// It is deliberately not a product server: no VM runtime, corpus, index, or
// publication service is present. A request to anything except /health and
// /api/files gets 404, so a file written through it is never indexed.
//
// Usage:
//
//	go run ./scripts/mission-22/choir-fixture --config-file /private/tmp/.../fixture.json
//
// The config file is written mode 0600 with base_url, computer_id, user_id,
// and the disposable api_key. Kill the process to remove its temp state.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/yusefmosiah/go-choir/internal/auth"
	"github.com/yusefmosiah/go-choir/internal/autoputer"
)

type fixtureConfig struct {
	BaseURL    string `json:"base_url"`
	ComputerID string `json:"computer_id"`
	UserID     string `json:"user_id"`
	APIKey     string `json:"api_key"`
}

type registrar struct{ mux *http.ServeMux }

func (r registrar) HandleFunc(pattern string, h http.HandlerFunc) {
	r.mux.HandleFunc(pattern, h)
}

func main() {
	configFile := flag.String("config-file", "", "write the disposable fixture config here (mode 0600)")
	flag.Parse()
	if strings.TrimSpace(*configFile) == "" {
		fmt.Fprintln(os.Stderr, "choir-fixture: --config-file is required")
		os.Exit(2)
	}

	root, err := os.MkdirTemp("", "choir-mission22-fixture-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "choir-fixture: temp dir:", err)
		os.Exit(1)
	}
	defer os.RemoveAll(root)

	store, err := auth.OpenStore(filepath.Join(root, "auth.db"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "choir-fixture: open auth store:", err)
		os.Exit(1)
	}
	defer store.Close()

	userID := "mission22-fixture-user"
	if _, err := store.CreateUser(userID, "mission22-fixture@example.invalid"); err != nil {
		fmt.Fprintln(os.Stderr, "choir-fixture: create user:", err)
		os.Exit(1)
	}
	computerID := "computer-mission22-fixture"
	_, apiKey, err := store.CreateComputerScopedAPIKey(
		context.Background(),
		userID,
		"mission-22 local fixture files key",
		[]string{"read:runtime", "write:runtime"},
		computerID,
		nil,
	)
	if err != nil {
		fmt.Fprintln(os.Stderr, "choir-fixture: create computer-bound key:", err)
		os.Exit(1)
	}

	filesRoot := filepath.Join(root, "files")
	if err := os.MkdirAll(filesRoot, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "choir-fixture: files root:", err)
		os.Exit(1)
	}
	// The real FilesHandler requires the host-side boundary. A local fixture
	// has no guest/host separation, so it opts loopback into the host side,
	// exactly as go-choir's local development harness does.
	_ = os.Setenv("CHOIR_GUEST_TRUST_LOOPBACK", "1")
	fh := autoputer.NewFilesHandler(filesRoot)

	mux := http.NewServeMux()
	autoputer.RegisterFileRoutes(registrar{mux}, fh)
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ok","service":"choir-fixture"}`+"\n")
	})

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			mux.ServeHTTP(w, r)
			return
		}
		if r.URL.Path != "/api/files" && !strings.HasPrefix(r.URL.Path, "/api/files/") {
			http.NotFound(w, r)
			return
		}
		user, ok := authenticateFixtureRequest(r, store, computerID)
		if !ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"authentication required"}`+"\n")
			return
		}
		// Trusted headers are set by this host-side boundary, never read from
		// the caller: strip then set.
		r.Header.Del("X-Authenticated-User")
		r.Header.Set("X-Authenticated-User", user)
		mux.ServeHTTP(w, r)
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, "choir-fixture: listen:", err)
		os.Exit(1)
	}
	srv := &http.Server{Handler: handler}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			fmt.Fprintln(os.Stderr, "choir-fixture: serve:", err)
		}
	}()

	cfg := fixtureConfig{
		BaseURL:    "http://" + ln.Addr().String(),
		ComputerID: computerID,
		UserID:     userID,
		APIKey:     apiKey,
	}
	raw, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.MkdirAll(filepath.Dir(*configFile), 0o700); err != nil {
		fmt.Fprintln(os.Stderr, "choir-fixture: config dir:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*configFile, append(raw, '\n'), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "choir-fixture: write config:", err)
		os.Exit(1)
	}
	fmt.Printf("choir-fixture ready at %s\n", cfg.BaseURL)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	_ = srv.Shutdown(context.Background())
}

func authenticateFixtureRequest(r *http.Request, store *auth.Store, computerID string) (string, bool) {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(header, "Bearer ") {
		return "", false
	}
	token := strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
	if token == "" {
		return "", false
	}
	sum := sha256.Sum256([]byte(token))
	ak, err := store.GetAPIKeyByHash(r.Context(), hex.EncodeToString(sum[:]))
	if err != nil || ak == nil || ak.RevokedAt != nil {
		return "", false
	}
	if ak.ComputerID != computerID {
		return "", false
	}
	if named := strings.TrimSpace(r.Header.Get("X-Choir-Computer")); named != "" && named != computerID {
		return "", false
	}
	method := r.Method
	if method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions {
		if !hasScope(ak.Scopes, "write:runtime") && !hasScope(ak.Scopes, "admin") {
			return "", false
		}
	} else if !hasScope(ak.Scopes, "read:runtime") && !hasScope(ak.Scopes, "admin") {
		return "", false
	}
	return ak.UserID, true
}

func hasScope(scopes []string, want string) bool {
	for _, scope := range scopes {
		if scope == want {
			return true
		}
	}
	return false
}
