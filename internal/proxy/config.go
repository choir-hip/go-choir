// Package proxy validates auth-issued access JWTs, resolves immutable
// ComputerVersion routes through vmctl, and forwards authenticated traffic to
// the current disposable realization without rewriting the public request.
package proxy

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// Config holds all runtime configuration for the proxy service, resolved from
// PROXY_* environment variables.
type Config struct {
	// Port is the TCP port the proxy service listens on.
	Port string

	// ObjectGraphInternalAuth caps hostauth for loopback callers of the
	// object-graph route (PROXY_OBJECT_GRAPH_INTERNAL_AUTH: observe or
	// enforce; anything else, and unset, is enforce). SEC-11 ships observe.
	ObjectGraphInternalAuth hostauth.Mode

	// ComputerURL initializes the reverse-proxy transport and supports explicit
	// package tests. Production served routes must override it with a vmctl
	// realization reached through an immutable D-ROUTE slot.
	ComputerURL string

	// AuthPublicKeyPath is the path to the Ed25519 public key used to verify
	// auth-issued access JWTs.
	AuthPublicKeyPath string

	// VmctlURL is the base URL of the vmctl service. Production routing fails
	// closed when it is absent; there is no static autoputer fallback.
	VmctlURL string

	// VmctlTimeout is the proxy -> vmctl request timeout. It is bounded to
	// fail fast when vmctl is hung or unreachable; cold computer boot waits are
	// a separate lifecycle reliability concern (Phase D). The default keeps
	// the request path below the server WriteTimeout.
	VmctlTimeout time.Duration

	// ReplayCompletenessTimeout is the dedicated proxy -> autoputer budget for
	// the owner-only replay completeness probe. Replay reconstructs a disposable
	// projection and may legitimately outlive ordinary interactive routes.
	ReplayCompletenessTimeout time.Duration

	// ResidueImportTimeout is the dedicated proxy -> autoputer budget for the
	// owner-only residue snapshot import. The import may serialize a large
	// reducer batch and legitimately outlive ordinary workspace routes.
	ResidueImportTimeout time.Duration

	// CorpusdURL is the internal platform service URL. The proxy uses it
	// for controlled private-computer to platform-publication transitions.
	CorpusdURL string

	// MaildURL is the internal mail service URL. The proxy uses it for
	// authenticated mailbox APIs and proxy-owned mail source handoff.
	MaildURL string

	// AuthDBPath is the filesystem path to the auth SQLite database. When
	// set, the proxy opens the auth store and can validate API keys (Bearer
	// tokens) as a fallback to cookie-based JWT auth. When empty, API key
	// auth is disabled and only cookie auth is used.
	AuthDBPath string

	// PlatformShellRoot is the host control-plane SPA (auth/picker chrome).
	// It is OUT of restore and is served only to unauthenticated surface
	// requests. Authenticated computer surface comes from the guest.
	PlatformShellRoot string

	// ExactWebRoot is the installed Exact Web build served under /exact/
	// (scripts/build-exact-web). With no build there, /exact/ is 404 and the
	// rest of the site is unaffected.
	ExactWebRoot string

	// Exact3WebRoot is the installed Exact 3 Web build served under /exact3/
	// (scripts/build-exact3-web), independent of ExactWebRoot.
	Exact3WebRoot string

	// MesmTTSRoot is the installed Apache-2.0 mesm-tts voice asset tree served
	// read-only under /mesm-tts/ (installed by the mesm-tts deploy helper). With no tree
	// there, /mesm-tts/ is 404 and the rest of the site is unaffected.
	MesmTTSRoot string

	// AllowDirectAutoputerForTests permits package tests to exercise proxying
	// without constructing a vmctl service. Production configuration never sets
	// this field; served routes otherwise fail closed without D-ROUTE authority.
	AllowDirectAutoputerForTests bool

	// SiteID is the site this proxy runs on (PROXY_SITE_ID; default node-b,
	// the home). A computer placed on this site is served as it always was.
	SiteID string

	// Tunnel is home's private network to its sites (VMCTL_TUNNEL_NET and
	// CHOIR_RELAY_INGRESS_IP, set by the seam module for this unit as for vmctl).
	// A site's endpoint is read from its `sites` row at the time of a request and
	// used only if it is inside this network (placement.Tunnel.CheckEndpoint);
	// with none configured no site is reachable. No environment variable names a
	// site.
	Tunnel placement.Tunnel

	// SiteSigningKeyPath is a PKCS#8 PEM Ed25519 key the proxy signs forwarded
	// requests with: PROXY_SITE_SIGNING_KEY_FILE, else the systemd credential
	// choir-site-forward-key. It is not the key home's vmctl signs instructions
	// with, which the proxy never holds. SiteSigningKeyID names it
	// (PROXY_SITE_KEY_ID), optionally.
	SiteSigningKeyPath string
	SiteSigningKeyID   string

	// SiteDial, when set, opens the connection to a site's tunnel address (a
	// test hands it a dial to a listener it controls; production leaves it nil).
	SiteDial func(ctx context.Context, network, addr string) (net.Conn, error)

	// PlacementSource is where the placement view reads the home's placements.
	// Nil means vmctl's `GET /internal/vmctl/placements`; a test hands it a
	// fake. It is a source, not a switch: there is always one.
	PlacementSource func(context.Context) (*vmctl.PlacementSnapshot, error)

	// ExpandPublic opens the door to readers with no owner session
	// (PROXY_EXPAND_PUBLIC=on; default off). See platform_expand.go.
	ExpandPublic bool
}

const (
	// DefaultProxyPort is the default proxy service port.
	DefaultProxyPort = "8082"

	// DefaultComputerURL is the default placeholder autoputer URL.
	DefaultComputerURL = "http://127.0.0.1:8085"

	// defaultLocalDir is the base directory for local worker defaults when
	// explicit path env vars are omitted.
	defaultLocalDir = "/tmp/go-choir-m2"

	// DefaultAuthPublicKeyPath is the default path to the auth public key.
	DefaultAuthPublicKeyPath = defaultLocalDir + "/auth-signing-key.pub"

	// DefaultVmctlTimeout bounds proxy -> vmctl resolve calls so a hung or
	// unreachable vmctl does not keep a public request open for three minutes.
	// It must stay below DefaultWriteTimeout so the proxy handler can return a
	// legible 504 instead of the server cutting the connection.
	DefaultVmctlTimeout = 60 * time.Second

	// DefaultReplayCompletenessTimeout bounds the owner-only replay probe for
	// local and fallback deployments. The handler extends the response deadline
	// for this route only; ordinary proxy routes retain the server write budget.
	DefaultReplayCompletenessTimeout = 110 * time.Second

	// DefaultResidueImportTimeout leaves the owner-only residue import enough
	// time to serialize a bounded projection batch while remaining below the
	// proxy server write deadline.
	DefaultResidueImportTimeout = 110 * time.Second

	// DefaultCorpusdURL is the localhost-only platform service endpoint.
	DefaultCorpusdURL = "http://127.0.0.1:8086"

	// DefaultMaildURL is the localhost-only mail service endpoint.
	DefaultMaildURL = "http://127.0.0.1:8087"
)

// LoadConfig resolves a Config from PROXY_* environment variables.
// When explicit path env vars are omitted, local worker defaults resolve
// under /tmp/go-choir-m2.
func LoadConfig() (*Config, error) {
	cfg := &Config{
		Port:                      envOr("PROXY_PORT", DefaultProxyPort),
		ComputerURL:               envOr("PROXY_AUTOPUTER_URL", DefaultComputerURL),
		AuthPublicKeyPath:         defaultAuthPublicKeyPath(),
		VmctlURL:                  os.Getenv("PROXY_VMCTL_URL"),
		VmctlTimeout:              durationEnvOr("PROXY_VMCTL_TIMEOUT", DefaultVmctlTimeout),
		ReplayCompletenessTimeout: durationEnvOr("PROXY_REPLAY_COMPLETENESS_TIMEOUT", DefaultReplayCompletenessTimeout),
		ResidueImportTimeout:      durationEnvOr("PROXY_RESIDUE_IMPORT_TIMEOUT", DefaultResidueImportTimeout),
		CorpusdURL:                envOr("PROXY_CORPUSD_URL", DefaultCorpusdURL),
		MaildURL:                  envOr("PROXY_MAILD_URL", DefaultMaildURL),
		AuthDBPath:                os.Getenv("PROXY_AUTH_DB_PATH"),
		PlatformShellRoot:         envOr("PROXY_PLATFORM_SHELL_ROOT", "/var/www/go-choir/frontend-current"),
		ExactWebRoot:              envOr("PROXY_EXACT_WEB_ROOT", "/var/www/go-choir/exact-current"),
		Exact3WebRoot:             envOr("PROXY_EXACT3_WEB_ROOT", "/var/www/go-choir/exact3-current"),
		MesmTTSRoot:               envOr("PROXY_MESM_TTS_ROOT", "/var/www/go-choir/mesm-tts-current"),
		ExpandPublic:              strings.EqualFold(strings.TrimSpace(os.Getenv("PROXY_EXPAND_PUBLIC")), "on"),
		ObjectGraphInternalAuth:   objectGraphInternalAuthFromEnv(),
	}

	if os.Getenv("PROXY_SITE_ENDPOINTS") != "" {
		log.Printf("proxy: PROXY_SITE_ENDPOINTS is ignored: a site's endpoint is read from its row in the sites table")
	}
	cfg.Tunnel = placement.TunnelFromEnv(os.Getenv)
	cfg.SiteID = strings.TrimSpace(os.Getenv("PROXY_SITE_ID"))
	cfg.SiteSigningKeyPath = siteSigningKeyPath(os.Getenv)
	cfg.SiteSigningKeyID = strings.TrimSpace(os.Getenv("PROXY_SITE_KEY_ID"))

	if err := cfg.validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

func objectGraphInternalAuthFromEnv() hostauth.Mode {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv("PROXY_OBJECT_GRAPH_INTERNAL_AUTH")))
	switch raw {
	case "observe":
		return hostauth.ModeObserve
	case "", "enforce":
		return hostauth.ModeEnforce
	}
	log.Printf("proxy config: PROXY_OBJECT_GRAPH_INTERNAL_AUTH=%q is not observe or enforce; enforcing", raw)
	return hostauth.ModeEnforce
}

// validate checks that the config is consistent and usable.
func (c *Config) validate() error {
	if c.Port == "" {
		return fmt.Errorf("proxy config: PROXY_PORT must not be empty")
	}
	if c.ComputerURL == "" {
		return fmt.Errorf("proxy config: PROXY_AUTOPUTER_URL must not be empty")
	}
	if c.AuthPublicKeyPath == "" {
		return fmt.Errorf("proxy config: PROXY_AUTH_PUBLIC_KEY_PATH must not be empty")
	}
	if c.VmctlTimeout <= 0 {
		return fmt.Errorf("proxy config: PROXY_VMCTL_TIMEOUT must be positive")
	}
	if c.ReplayCompletenessTimeout <= 0 {
		return fmt.Errorf("proxy config: PROXY_REPLAY_COMPLETENESS_TIMEOUT must be positive")
	}
	if c.ResidueImportTimeout <= 0 {
		return fmt.Errorf("proxy config: PROXY_RESIDUE_IMPORT_TIMEOUT must be positive")
	}
	if c.CorpusdURL == "" {
		return fmt.Errorf("proxy config: PROXY_CORPUSD_URL must not be empty")
	}
	if c.MaildURL == "" {
		return fmt.Errorf("proxy config: PROXY_MAILD_URL must not be empty")
	}
	return nil
}

// defaultAuthPublicKeyPath resolves the proxy verifier key path. Explicit
// PROXY_AUTH_PUBLIC_KEY_PATH wins. When only AUTH_JWT_PRIVATE_KEY_PATH is set,
// derive the sibling public key path so local auth/proxy restarts stay aligned.
func defaultAuthPublicKeyPath() string {
	if v := os.Getenv("PROXY_AUTH_PUBLIC_KEY_PATH"); v != "" {
		return v
	}
	if authKeyPath := os.Getenv("AUTH_JWT_PRIVATE_KEY_PATH"); authKeyPath != "" {
		return authKeyPath + ".pub"
	}
	return DefaultAuthPublicKeyPath
}

// EnsureDirs creates the parent directories for file paths in the config.
func (c *Config) EnsureDirs() error {
	if c.AuthPublicKeyPath != "" {
		if err := os.MkdirAll(filepath.Dir(c.AuthPublicKeyPath), 0o755); err != nil {
			return fmt.Errorf("proxy config: cannot create public key directory %s: %w", filepath.Dir(c.AuthPublicKeyPath), err)
		}
	}
	return nil
}

// VmctlRoutingEnabled returns true when vmctl-backed routing is configured.
// When true, protected routes resolve through vmctl ownership rather than
// falling back to the static host autoputer URL (VAL-VM-002).
func (c *Config) VmctlRoutingEnabled() bool {
	return c.VmctlURL != ""
}

// LoadAuthPublicKey loads the Ed25519 public key from the configured path.
// The public key file is expected to be in OpenSSH format (as written by
// ssh-keygen).
func (c *Config) LoadAuthPublicKey() (ed25519.PublicKey, error) {
	return LoadPublicKey(c.AuthPublicKeyPath)
}

// LoadPublicKey loads an Ed25519 public key from an OpenSSH public key file.
// The file should contain a single public key line in the format written by
// ssh-keygen (e.g. "ssh-ed25519 AAAA... user@host").
func LoadPublicKey(path string) (ed25519.PublicKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read public key %s: %w", path, err)
	}

	// Parse the OpenSSH public key line.
	pub, _, _, _, err := ssh.ParseAuthorizedKey(data)
	if err != nil {
		return nil, fmt.Errorf("parse authorized key %s: %w", path, err)
	}

	// Extract the Ed25519 public key from the SSH CryptoPublicKey interface.
	cryptoPub, ok := pub.(ssh.CryptoPublicKey)
	if !ok {
		return nil, fmt.Errorf("public key is not a CryptoPublicKey, got %T", pub)
	}

	rawPub := cryptoPub.CryptoPublicKey()
	edKey, ok := rawPub.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("public key is not Ed25519, got %T", rawPub)
	}

	return edKey, nil
}

// envOr returns the value of the environment variable named key, or fallback
// if the variable is unset or empty.
func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func durationEnvOr(key string, fallback time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return fallback
}

// siteSigningKeyPath is where the forwarding key is: PROXY_SITE_SIGNING_KEY_FILE,
// else the systemd credential choir-site-forward-key when the unit has one; "" is
// no key (every remote placement is then refused, site_not_configured).
func siteSigningKeyPath(getenv func(string) string) string {
	if p := strings.TrimSpace(getenv("PROXY_SITE_SIGNING_KEY_FILE")); p != "" {
		return p
	}
	if dir := strings.TrimSpace(getenv("CREDENTIALS_DIRECTORY")); dir != "" {
		p := filepath.Join(dir, "choir-site-forward-key")
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	return ""
}
