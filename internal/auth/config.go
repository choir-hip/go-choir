// Package auth provides the Mission 2 auth foundation: configuration loading,
// SQLite-backed persistence for users/credentials/challenge-state/refresh-session
// records, and test helpers used by later auth features.
//
// No local auth bypass is provided. All config is loaded from AUTH_* environment
// variables at runtime; secrets are never hardcoded.
package auth

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostroom"
)

// Config holds all runtime configuration for the auth service, resolved from
// AUTH_* environment variables. It does not contain any secrets—only paths
// and flags that point to where secrets live at runtime.
type Config struct {
	// Port is the TCP port the auth service listens on.
	Port string

	// DBPath is the filesystem path to the SQLite database file.
	DBPath string

	// RPID is the WebAuthn relying-party ID (e.g. "choir.news").
	RPID string

	// RPOrigins is the list of allowed WebAuthn origins
	// (e.g. ["https://choir.news"]).
	RPOrigins []string

	// JWTPrivateKeyPath is the path to the Ed25519 private key used to sign
	// access JWTs.
	JWTPrivateKeyPath string

	// AccessTokenTTL is the lifetime of short-lived access JWTs.
	AccessTokenTTL time.Duration

	// RefreshTokenTTL is the lifetime of refresh tokens / session records.
	RefreshTokenTTL time.Duration

	// CookieSecure controls whether auth cookies set the Secure flag.
	// Should be true on deployed HTTPS origins, false only for localhost.
	CookieSecure bool

	// RotationGraceTTL is the grace window during which a recently rotated refresh
	// token can still be used to return the rotated session, preventing concurrent
	// requests (e.g. multi-tab) from being signed out.
	RotationGraceTTL time.Duration

	// MaildURL is the host-local maild base URL used to deliver account
	// recovery links (AUTH_MAILD_URL). Empty disables recovery mail: the
	// request endpoint still answers identically and logs that no mailer is
	// configured.
	MaildURL string

	// VMCTLURL, CorpusdURL and GatewayURL are the host-local services the
	// account-deletion runner calls (internal/accountpurge): AUTH_VMCTL_URL,
	// AUTH_CORPUSD_URL and AUTH_GATEWAY_URL, loopback defaults.
	VMCTLURL   string
	CorpusdURL string
	GatewayURL string

	// Room bounds sign-ups by what the host can hold (AUTH_ROOM_RESERVE_GIB,
	// AUTH_ROOM_FOOTPRINT_GIB, AUTH_ROOM_OWNERS_PATH; host_room.go). Nil, or a
	// plan that did not load whole (Err), closes sign-up: there is no
	// unbounded mode, development servers and tests give a plan.
	Room *RoomConfig

	// DemoAccountID names the one account the reviewer sign-in may open
	// (AUTH_DEMO_ACCOUNT_ID_FILE: a host file holding the id), and DemoCredentialFile the host file that holds
	// its user name and password hash (AUTH_DEMO_CREDENTIAL_FILE). Either
	// absent, the route answers "not available" (demo_account.go).
	DemoAccountID      string // tests; the host sets DemoAccountIDFile so no id is in the repo
	DemoAccountIDFile  string
	DemoCredentialFile string

	// EmailSignIn is the auth.email_sign_in switch (AUTH_EMAIL_SIGN_IN: on,
	// true, 1 or yes). Off, begin answers as if every address were unknown,
	// verify refuses, and unconsumed attempts are deleted at startup.
	EmailSignIn bool

	// EmailCodeKey keys the HMAC of codes and of the stored email hash
	// (AUTH_EMAIL_CODE_KEY, or the contents of AUTH_EMAIL_CODE_KEY_FILE). The
	// service refuses to start with the switch on and no usable key.
	EmailCodeKey []byte

	// EmailSessionTTL is the absolute life of a session made by email
	// (AUTH_EMAIL_SESSION_TTL, default 7 days). Rotation never extends it.
	EmailSessionTTL time.Duration

	// ClientRedirects is the registered-client allowlist for the Scripta
	// sign-in handoff (AUTH_CLIENT_REDIRECTS JSON array of {client_id,
	// redirect_uri}). Only an exact registered pair may authorize.
	ClientRedirects map[string]string
}

// DefaultEmailSessionTTL is the absolute life of an email session.
const DefaultEmailSessionTTL = 7 * 24 * time.Hour

// minEmailCodeKeyLen is the shortest accepted AUTH_EMAIL_CODE_KEY.
const minEmailCodeKeyLen = 32

const (
	// defaultLocalDir is the base directory for local worker defaults when
	// explicit path env vars are omitted.
	defaultLocalDir = "/tmp/go-choir-m2"

	// DefaultDBPath is the default SQLite database path.
	DefaultDBPath = defaultLocalDir + "/auth/auth.db"

	// DefaultJWTPrivateKeyPath is the default Ed25519 private key path.
	DefaultJWTPrivateKeyPath = defaultLocalDir + "/auth-signing-key"

	// DefaultRPID is the default WebAuthn relying-party ID.
	DefaultRPID = "localhost"

	// DefaultRPOrigins is the default comma-separated WebAuthn origins.
	DefaultRPOrigins = "http://localhost:4173"

	// DefaultAccessTokenTTL is the default short-lived access token TTL.
	DefaultAccessTokenTTL = 5 * time.Minute

	// DefaultRefreshTokenTTL is the default refresh-state TTL.
	DefaultRefreshTokenTTL = 720 * time.Hour

	// DefaultCookieSecure is the default Secure cookie flag.
	DefaultCookieSecure = false

	// DefaultAuthPort is the default auth service port.
	DefaultAuthPort = "8081"

	// DefaultMaildURL is the loopback maild endpoint on the host.
	DefaultMaildURL = "http://127.0.0.1:8087"
	// Loopback endpoints of the services an account deletion calls.
	DefaultVMCTLURL   = "http://127.0.0.1:8083"
	DefaultCorpusdURL = "http://127.0.0.1:8086"
	DefaultGatewayURL = "http://127.0.0.1:8084"
)

// LoadConfig resolves a Config from AUTH_* environment variables.
// When explicit path env vars are omitted, local worker defaults resolve
// under /tmp/go-choir-m2.
//
// No secrets are hardcoded; signing keys and the database path are read from
// the environment or defaulted to writable local paths.
func LoadConfig() (*Config, error) {
	cfg := &Config{
		Port:              envOr("AUTH_PORT", DefaultAuthPort),
		DBPath:            envOr("AUTH_DB_PATH", DefaultDBPath),
		RPID:              envOr("AUTH_RP_ID", DefaultRPID),
		JWTPrivateKeyPath: envOr("AUTH_JWT_PRIVATE_KEY_PATH", DefaultJWTPrivateKeyPath),
		AccessTokenTTL:    envDuration("AUTH_ACCESS_TOKEN_TTL", DefaultAccessTokenTTL),
		RefreshTokenTTL:   envDuration("AUTH_REFRESH_TOKEN_TTL", DefaultRefreshTokenTTL),
		RotationGraceTTL:  envDuration("AUTH_ROTATION_GRACE_TTL", 15*time.Second),
		CookieSecure:      envBool("AUTH_COOKIE_SECURE", false),
		MaildURL:          envOr("AUTH_MAILD_URL", DefaultMaildURL),
		VMCTLURL:          envOr("AUTH_VMCTL_URL", DefaultVMCTLURL),
		CorpusdURL:        envOr("AUTH_CORPUSD_URL", DefaultCorpusdURL),
		GatewayURL:        envOr("AUTH_GATEWAY_URL", DefaultGatewayURL),
	}

	cfg.Room = roomConfigFromEnv()

	cfg.DemoAccountIDFile = strings.TrimSpace(os.Getenv("AUTH_DEMO_ACCOUNT_ID_FILE"))
	cfg.DemoCredentialFile = strings.TrimSpace(os.Getenv("AUTH_DEMO_CREDENTIAL_FILE"))
	cfg.EmailSignIn = envOn("AUTH_EMAIL_SIGN_IN")
	cfg.EmailSessionTTL = envDuration("AUTH_EMAIL_SESSION_TTL", DefaultEmailSessionTTL)
	key := strings.TrimSpace(os.Getenv("AUTH_EMAIL_CODE_KEY"))
	if key == "" {
		if path := strings.TrimSpace(os.Getenv("AUTH_EMAIL_CODE_KEY_FILE")); path != "" {
			raw, err := os.ReadFile(path)
			if err != nil {
				if cfg.EmailSignIn {
					return nil, fmt.Errorf("auth config: AUTH_EMAIL_CODE_KEY_FILE unreadable: %w", err)
				}
			} else {
				key = strings.TrimSpace(string(raw))
			}
		}
	}
	cfg.EmailCodeKey = []byte(key)

	if raw := strings.TrimSpace(os.Getenv("AUTH_CLIENT_REDIRECTS")); raw != "" {
		clients, err := parseClientRedirects(raw)
		if err != nil {
			return nil, fmt.Errorf("auth config: AUTH_CLIENT_REDIRECTS: %w", err)
		}
		cfg.ClientRedirects = clients
	}

	originsStr := envOr("AUTH_RP_ORIGINS", DefaultRPOrigins)
	cfg.RPOrigins = splitComma(originsStr)

	if err := cfg.validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

// validate checks that the config is consistent and usable.
func (c *Config) validate() error {
	if c.Port == "" {
		return fmt.Errorf("auth config: AUTH_PORT must not be empty")
	}
	if c.DBPath == "" {
		return fmt.Errorf("auth config: AUTH_DB_PATH must not be empty")
	}
	if c.RPID == "" {
		return fmt.Errorf("auth config: AUTH_RP_ID must not be empty")
	}
	if len(c.RPOrigins) == 0 {
		return fmt.Errorf("auth config: AUTH_RP_ORIGINS must not be empty")
	}
	if c.JWTPrivateKeyPath == "" {
		return fmt.Errorf("auth config: AUTH_JWT_PRIVATE_KEY_PATH must not be empty")
	}
	if c.AccessTokenTTL <= 0 {
		return fmt.Errorf("auth config: AUTH_ACCESS_TOKEN_TTL must be positive")
	}
	if c.RefreshTokenTTL <= 0 {
		return fmt.Errorf("auth config: AUTH_REFRESH_TOKEN_TTL must be positive")
	}
	if c.EmailSessionTTL < 0 {
		return fmt.Errorf("auth config: AUTH_EMAIL_SESSION_TTL must not be negative")
	}
	// Fail closed: an email sign-in service with no key would hash codes
	// under nothing. Better the service does not start.
	if c.EmailSignIn && len(c.EmailCodeKey) < minEmailCodeKeyLen {
		return fmt.Errorf("auth config: AUTH_EMAIL_SIGN_IN is on but AUTH_EMAIL_CODE_KEY (or AUTH_EMAIL_CODE_KEY_FILE) is missing or shorter than %d bytes", minEmailCodeKeyLen)
	}
	return nil
}

// EnsureDirs creates the parent directories for the DB and JWT key paths
// so that SQLite and key loading can succeed.
func (c *Config) EnsureDirs() error {
	if err := os.MkdirAll(filepath.Dir(c.DBPath), 0o755); err != nil {
		return fmt.Errorf("auth config: cannot create DB directory %s: %w", filepath.Dir(c.DBPath), err)
	}
	if err := os.MkdirAll(filepath.Dir(c.JWTPrivateKeyPath), 0o755); err != nil {
		return fmt.Errorf("auth config: cannot create JWT key directory %s: %w", filepath.Dir(c.JWTPrivateKeyPath), err)
	}
	return nil
}

// envOr returns the value of the environment variable named key, or fallback
// if the variable is unset or empty.
func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// envBool returns the boolean value of the environment variable named key,
// or fallback if the variable is unset or empty.
func envBool(key string, fallback bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

// envOn reports whether the variable is set to on, true, 1 or yes.
func envOn(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "on", "true", "1", "yes":
		return true
	}
	return false
}

// envDuration returns the duration value of the environment variable named key,
// or fallback if the variable is unset, empty, or cannot be parsed.
func envDuration(key string, fallback time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback
	}
	return d
}

// splitComma splits a comma-separated string into trimmed, non-empty parts.
func splitComma(s string) []string {
	var result []string
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			result = append(result, part)
		}
	}
	return result
}

// roomConfigFromEnv reads the room bound. All three values or none. None, or a
// part missing or malformed, never admits anyone: the plan is nil, or carries
// Err, and sign-up is closed (503) while the rest of the service runs.
func roomConfigFromEnv() *RoomConfig {
	reserve := strings.TrimSpace(os.Getenv("AUTH_ROOM_RESERVE_GIB"))
	footprint := strings.TrimSpace(os.Getenv("AUTH_ROOM_FOOTPRINT_GIB"))
	owners := strings.TrimSpace(os.Getenv("AUTH_ROOM_OWNERS_PATH"))
	if reserve == "" && footprint == "" && owners == "" {
		return nil
	}
	if reserve == "" || footprint == "" || owners == "" {
		return &RoomConfig{Err: "AUTH_ROOM_RESERVE_GIB, AUTH_ROOM_FOOTPRINT_GIB and AUTH_ROOM_OWNERS_PATH are set together or not at all"}
	}
	r, err := strconv.ParseUint(reserve, 10, 32)
	if err != nil || r < hostroom.MinReserveGiB {
		return &RoomConfig{Err: fmt.Sprintf("AUTH_ROOM_RESERVE_GIB must be a whole number of GiB, at least %d (the deploy floor), got %q", hostroom.MinReserveGiB, reserve)}
	}
	f, err := strconv.ParseUint(footprint, 10, 32)
	if err != nil || f < hostroom.MinFootprintGiB {
		return &RoomConfig{Err: fmt.Sprintf("AUTH_ROOM_FOOTPRINT_GIB must be a whole number of GiB, at least %d (what a real user's computer takes), got %q", hostroom.MinFootprintGiB, footprint)}
	}
	return &RoomConfig{ReserveGiB: r, FootprintGiB: f, OwnersPath: owners}
}


func parseClientRedirects(raw string) (map[string]string, error) {
	var entries []struct {
		ClientID    string `json:"client_id"`
		RedirectURI string `json:"redirect_uri"`
	}
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, e := range entries {
		clientID, redirect := strings.TrimSpace(e.ClientID), strings.TrimSpace(e.RedirectURI)
		if clientID == "" || redirect == "" || !strings.HasPrefix(redirect, "https://") && !strings.HasPrefix(redirect, "http://localhost") && !strings.HasPrefix(redirect, "http://127.0.0.1") {
			return nil, fmt.Errorf("invalid client redirect entry")
		}
		if _, exists := out[clientID]; exists {
			return nil, fmt.Errorf("duplicate client_id %q", clientID)
		}
		out[clientID] = redirect
	}
	return out, nil
}
