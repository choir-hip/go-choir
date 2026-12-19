// Package youtubeoauth is the server side of the Shows "Connect YouTube"
// grant: a confidential Google web-application OAuth client that asks for
// youtube.readonly and nothing else, PKCE S256, sealed refresh credentials, and
// a typed read-only YouTube Data API v3 client.
//
// The grant is separate from Choir sign-in. Access tokens never leave this
// package's callers' process; every error returned here is sanitised so that a
// URL, a token, a code or a response body can never reach a log or a client.
// Design: shows-youtube-universal-pip-design "Connect and refresh".
package youtubeoauth

import (
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// ScopeReadonly is the only scope the grant may carry.
	ScopeReadonly = "https://www.googleapis.com/auth/youtube.readonly"

	// AuthorizeEndpoint is fixed: it is never configurable.
	AuthorizeEndpoint = "https://accounts.google.com/o/oauth2/v2/auth"
	DefaultTokenURL   = "https://oauth2.googleapis.com/token"
	DefaultRevokeURL  = "https://oauth2.googleapis.com/revoke"
	DefaultAPIBase    = "https://www.googleapis.com/youtube/v3"

	EnvClientID     = "CHOIR_GOOGLE_YOUTUBE_CLIENT_ID"
	EnvClientSecret = "CHOIR_GOOGLE_YOUTUBE_CLIENT_SECRET"
	EnvRedirectURI  = "CHOIR_GOOGLE_YOUTUBE_REDIRECT_URI"
	// EnvTokenKey is the base64 of the 32-byte master key from which each
	// owner's credential-sealing key is derived.
	EnvTokenKey = "CHOIR_YOUTUBE_TOKEN_KEY"
	// EnvAppReturnURL is the verified HTTPS app link the phone app returns to.
	EnvAppReturnURL = "CHOIR_YOUTUBE_APP_RETURN_URL"

	// StateTTL bounds a connect transaction; HandleTTL bounds the staged
	// completion handle.
	StateTTL  = 10 * time.Minute
	HandleTTL = 5 * time.Minute
	// DataTTL is the hard day-30 life of a grant's last provider read and of
	// every cached provider row.
	DataTTL = 30 * 24 * time.Hour

	requestTimeout = 20 * time.Second
)

// ErrNotConfigured is returned where the server holds no client credentials.
var ErrNotConfigured = errors.New("youtube oauth is not configured")

// Config is the confidential client's configuration. The three client values
// and the sealing key come from the environment only.
type Config struct {
	ClientID     string
	ClientSecret string
	RedirectURI  string
	TokenKey     []byte
	AppReturnURL string

	// The endpoints default to Google's. Each must be HTTPS: there is no
	// plain-HTTP switch. A test points them at an httptest TLS server and
	// supplies that server's client.
	TokenURL  string
	RevokeURL string
	APIBase   string
	// HTTPClient carries the outbound calls; its redirect policy is always
	// replaced so a redirect is never followed.
	HTTPClient *http.Client
}

// ConfigFromEnv reads the configuration. It returns (nil, nil) when none of the
// client values is set (the feature answers not_configured), and an error naming
// only the missing variables when the set is partial.
func ConfigFromEnv(getenv func(string) string) (*Config, error) {
	id := strings.TrimSpace(getenv(EnvClientID))
	secret := strings.TrimSpace(getenv(EnvClientSecret))
	redirect := strings.TrimSpace(getenv(EnvRedirectURI))
	keyRaw := strings.TrimSpace(getenv(EnvTokenKey))
	if id == "" && secret == "" && redirect == "" && keyRaw == "" {
		return nil, nil
	}
	var missing []string
	for _, m := range []struct{ name, val string }{{EnvClientID, id}, {EnvClientSecret, secret}, {EnvRedirectURI, redirect}, {EnvTokenKey, keyRaw}} {
		if m.val == "" {
			missing = append(missing, m.name)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("youtube oauth: partly configured, missing %s", strings.Join(missing, ", "))
	}
	key, err := decodeKey(keyRaw)
	if err != nil {
		return nil, fmt.Errorf("youtube oauth: %s: %w", EnvTokenKey, err)
	}
	cfg := &Config{ClientID: id, ClientSecret: secret, RedirectURI: redirect, TokenKey: key, AppReturnURL: strings.TrimSpace(getenv(EnvAppReturnURL))}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func decodeKey(raw string) ([]byte, error) {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(raw); err == nil {
			if len(b) != 32 {
				return nil, errors.New("must decode to 32 bytes")
			}
			return b, nil
		}
	}
	return nil, errors.New("must be base64")
}

func (c *Config) withDefaults() {
	if c.TokenURL == "" {
		c.TokenURL = DefaultTokenURL
	}
	if c.RevokeURL == "" {
		c.RevokeURL = DefaultRevokeURL
	}
	if c.APIBase == "" {
		c.APIBase = DefaultAPIBase
	}
}

func httpsURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
		return nil, errors.New("must be an absolute https URL without credentials or fragment")
	}
	return u, nil
}

// Validate refuses a configuration that could leak a credential: every
// endpoint, the redirect and the app return link must be HTTPS.
func (c *Config) Validate() error {
	if c == nil {
		return ErrNotConfigured
	}
	c.withDefaults()
	if c.ClientID == "" || c.ClientSecret == "" || len(c.TokenKey) != 32 {
		return errors.New("youtube oauth: client id, secret and a 32-byte key are required")
	}
	for _, e := range []struct{ name, val string }{{"redirect uri", c.RedirectURI}, {"token url", c.TokenURL}, {"revoke url", c.RevokeURL}, {"api base", c.APIBase}} {
		if _, err := httpsURL(e.val); err != nil {
			return fmt.Errorf("youtube oauth: %s %w", e.name, err)
		}
	}
	if c.AppReturnURL != "" {
		if _, err := httpsURL(c.AppReturnURL); err != nil {
			return fmt.Errorf("youtube oauth: app return url %w", err)
		}
	}
	return nil
}

// client returns the outbound client with redirects disabled and a deadline.
func (c *Config) client() *http.Client {
	var cl http.Client
	if c.HTTPClient != nil {
		cl = *c.HTTPClient
	}
	if cl.Timeout == 0 {
		cl.Timeout = requestTimeout
	}
	cl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &cl
}

// ReturnURL maps a client return target to the one URL the callback may send
// the browser to. "web" is the Shows page on the callback's own origin; "app"
// defaults to /app/shows on that origin unless configured explicitly. Nothing else is accepted.
func (c *Config) ReturnURL(target string) (string, bool) {
	path := "/shows"
	switch target {
	case "app":
		if c.AppReturnURL != "" {
			return c.AppReturnURL, true
		}
		path = "/app/shows"
	case "web":
	default:
		return "", false
	}
	u, err := httpsURL(c.RedirectURI)
	if err != nil {
		return "", false
	}
	return (&url.URL{Scheme: "https", Host: u.Host, Path: path}).String(), true
}

// AppendQuery adds one parameter to a return URL (never a fragment).
func AppendQuery(base, key, value string) string {
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	q := u.Query()
	q.Set(key, value)
	u.RawQuery = q.Encode()
	return u.String()
}

// AuthorizeURL builds the one-use consent URL.
func (c *Config) AuthorizeURL(state, challenge string) string {
	q := url.Values{
		"client_id":              {c.ClientID},
		"redirect_uri":           {c.RedirectURI},
		"response_type":          {"code"},
		"scope":                  {ScopeReadonly},
		"state":                  {state},
		"code_challenge":         {challenge},
		"code_challenge_method":  {"S256"},
		"access_type":            {"offline"},
		"prompt":                 {"consent"},
		"include_granted_scopes": {"false"},
	}
	return AuthorizeEndpoint + "?" + q.Encode()
}

// ConstantTimeEqual compares two secrets' digests or strings without a timing
// difference.
func ConstantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
