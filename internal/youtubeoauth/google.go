package youtubeoauth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Upstream failure classes. Every error from this package is one of these,
// carrying a status and a short reason code and never a URL, token or body.
var (
	ErrInvalidGrant = errors.New("youtube: grant revoked or expired") // token endpoint invalid_grant
	ErrUnauthorized = errors.New("youtube: access token rejected")    // API 401
	ErrQuota        = errors.New("youtube: quota exceeded")
	ErrForbidden    = errors.New("youtube: forbidden")
	ErrNotFound     = errors.New("youtube: not found")
	ErrTransient    = errors.New("youtube: upstream unavailable")
	ErrBadRequest   = errors.New("youtube: request refused")
)

// UpstreamError is a sanitised upstream failure.
type UpstreamError struct {
	Kind   error
	Status int
	Reason string // [A-Za-z0-9_] only, at most 64 bytes
}

func (e *UpstreamError) Error() string {
	if e.Reason != "" {
		return e.Kind.Error() + " (" + e.Reason + ")"
	}
	return e.Kind.Error()
}
func (e *UpstreamError) Unwrap() error { return e.Kind }

func safeReason(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		}
		if b.Len() >= 64 {
			break
		}
	}
	return b.String()
}

func transient() error { return &UpstreamError{Kind: ErrTransient} }

const maxUpstreamBody = 4 << 20

// Token is the part of a token response the server keeps in memory.
type Token struct {
	AccessToken  string
	RefreshToken string
	Scope        string
	ExpiresIn    time.Duration
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
	TokenType    string `json:"token_type"`
	Error        string `json:"error"`
}

// do sends a request and returns status and bounded body. A transport error is
// reduced to ErrTransient: net/http's own errors carry the request URL.
func (c *Config) do(req *http.Request) (int, []byte, error) {
	resp, err := c.client().Do(req)
	if err != nil {
		return 0, nil, transient()
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxUpstreamBody+1))
	if err != nil || len(raw) > maxUpstreamBody {
		return 0, nil, transient()
	}
	return resp.StatusCode, raw, nil
}

func (c *Config) postForm(ctx context.Context, endpoint string, form url.Values) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, transient()
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	return c.do(req)
}

func (c *Config) tokenCall(ctx context.Context, form url.Values) (*Token, error) {
	form.Set("client_id", c.ClientID)
	form.Set("client_secret", c.ClientSecret)
	status, raw, err := c.postForm(ctx, c.TokenURL, form)
	if err != nil {
		return nil, err
	}
	var tr tokenResponse
	_ = json.Unmarshal(raw, &tr)
	switch {
	case status == http.StatusOK && tr.AccessToken != "":
		return &Token{AccessToken: tr.AccessToken, RefreshToken: tr.RefreshToken, Scope: tr.Scope, ExpiresIn: time.Duration(tr.ExpiresIn) * time.Second}, nil
	case status >= 500:
		return nil, transient()
	case tr.Error == "invalid_grant":
		return nil, &UpstreamError{Kind: ErrInvalidGrant, Status: status, Reason: "invalid_grant"}
	default:
		return nil, &UpstreamError{Kind: ErrBadRequest, Status: status, Reason: safeReason(tr.Error)}
	}
}

// Exchange trades an authorization code, with the original PKCE verifier and
// the exact redirect URI, for tokens.
func (c *Config) Exchange(ctx context.Context, code, verifier string) (*Token, error) {
	return c.tokenCall(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"code_verifier": {verifier},
		"redirect_uri":  {c.RedirectURI},
	})
}

// Refresh mints a new access token from a refresh token.
func (c *Config) Refresh(ctx context.Context, refreshToken string) (*Token, error) {
	return c.tokenCall(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}})
}

// Revoke asks Google to revoke a token. An already invalid token counts as
// revoked.
func (c *Config) Revoke(ctx context.Context, token string) error {
	status, raw, err := c.postForm(ctx, c.RevokeURL, url.Values{"token": {token}})
	if err != nil {
		return err
	}
	if status == http.StatusOK {
		return nil
	}
	var tr tokenResponse
	_ = json.Unmarshal(raw, &tr)
	if status == http.StatusBadRequest && tr.Error == "invalid_token" {
		return nil
	}
	if status >= 500 {
		return transient()
	}
	return &UpstreamError{Kind: ErrBadRequest, Status: status, Reason: safeReason(tr.Error)}
}

// ScopeOK reports whether the granted scope string is exactly the read-only
// scope: it must contain youtube.readonly and carry nothing else, so a write
// scope (or any scope we never asked for) refuses the grant.
func ScopeOK(granted string) bool {
	fields := strings.Fields(granted)
	if len(fields) == 0 {
		return false
	}
	seen := false
	for _, f := range fields {
		if f != ScopeReadonly {
			return false
		}
		seen = true
	}
	return seen
}

type apiErrorBody struct {
	Error struct {
		Code   int    `json:"code"`
		Status string `json:"status"`
		Errors []struct {
			Reason string `json:"reason"`
		} `json:"errors"`
	} `json:"error"`
}

// get calls one Data API resource with the bearer token (never a key in the
// query) and decodes the JSON answer.
func (c *Config) get(ctx context.Context, accessToken, resource string, q url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.APIBase, "/")+"/"+resource+"?"+q.Encode(), nil)
	if err != nil {
		return transient()
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	status, raw, err := c.do(req)
	if err != nil {
		return err
	}
	if status == http.StatusOK {
		if json.Unmarshal(raw, out) != nil {
			return transient()
		}
		return nil
	}
	var eb apiErrorBody
	_ = json.Unmarshal(raw, &eb)
	reason := ""
	if len(eb.Error.Errors) > 0 {
		reason = safeReason(eb.Error.Errors[0].Reason)
	}
	switch {
	case status == http.StatusUnauthorized:
		return &UpstreamError{Kind: ErrUnauthorized, Status: status, Reason: reason}
	case status == http.StatusTooManyRequests:
		return &UpstreamError{Kind: ErrQuota, Status: status, Reason: reason}
	case status == http.StatusForbidden:
		switch reason {
		case "quotaExceeded", "rateLimitExceeded", "dailyLimitExceeded", "userRateLimitExceeded":
			return &UpstreamError{Kind: ErrQuota, Status: status, Reason: reason}
		}
		return &UpstreamError{Kind: ErrForbidden, Status: status, Reason: reason}
	case status == http.StatusNotFound:
		return &UpstreamError{Kind: ErrNotFound, Status: status, Reason: reason}
	case status >= 500:
		return &UpstreamError{Kind: ErrTransient, Status: status, Reason: reason}
	default:
		return &UpstreamError{Kind: ErrBadRequest, Status: status, Reason: reason}
	}
}
