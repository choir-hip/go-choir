package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Registered-client sign-in handoff (Mission 22):
//
//	GET  /auth/client/authorize?client_id=&redirect_uri=&state=&code_challenge=&code_challenge_method=S256
//	POST /auth/client/redeem {client_id, redirect_uri, code, code_verifier}
//
// The browser first has a normal Choir session (passkey/email). authorize
// validates the exact registered client/redirect pair, binds a one-time code
// to the authenticated user + PKCE challenge, and redirects back to the client
// with code + state. redeem consumes the code and returns a minimal verified
// identity assertion; it never sets cookies or returns Choir session tokens.

// ClientExchangeTTL is how long a registered-client handoff code is valid.
const ClientExchangeTTL = 60 * time.Second

type clientRedeemResponse struct {
	Authenticated bool   `json:"authenticated"`
	ChoirUserID   string `json:"choir_user_id"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	AuthMethod    string `json:"auth_method"`
}

func validPKCEValue(s string) bool {
	if len(s) < 43 || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func newClientExchangeCode() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func validClientRedirect(config *Config, clientID, redirectURI string) bool {
	if config == nil || len(config.ClientRedirects) == 0 {
		return false
	}
	registered, ok := config.ClientRedirects[strings.TrimSpace(clientID)]
	return ok && registered == strings.TrimSpace(redirectURI)
}

// browserSessionForHandoff validates the access cookie and refresh cookie as
// one session (same authority as the desktop handoff). It returns the user id,
// normalized auth method, and the absolute expiry when the session is an email
// session.
func (h *Handler) browserSessionForHandoff(r *http.Request) (string, string, *time.Time, error) {
	accessCookie, err := r.Cookie(AccessTokenCookieName)
	if err != nil || accessCookie.Value == "" {
		return "", "", nil, errors.New("no access token cookie")
	}
	userID, _, err := h.validateAccessTokenMethod(accessCookie.Value)
	if err != nil {
		return "", "", nil, errors.New("invalid access token")
	}
	refreshSession, refreshUser, err := h.validateRefreshCookie(r)
	if err != nil || refreshSession == nil || refreshUser == nil || refreshSession.UserID != userID || refreshUser.ID != userID {
		return "", "", nil, errors.New("invalid refresh session")
	}
	method := normalizeAuthMethod(refreshSession.AuthMethod)
	var notAfter *time.Time
	if isEmailMethod(method) {
		exp := refreshSession.ExpiresAt
		notAfter = &exp
	}
	return userID, method, notAfter, nil
}

// HandleClientAuthorize handles GET /auth/client/authorize.
func (h *Handler) HandleClientAuthorize(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	q := r.URL.Query()
	clientID := strings.TrimSpace(q.Get("client_id"))
	redirectURI := strings.TrimSpace(q.Get("redirect_uri"))
	state := strings.TrimSpace(q.Get("state"))
	challenge := strings.TrimSpace(q.Get("code_challenge"))
	method := strings.TrimSpace(q.Get("code_challenge_method"))
	if !validClientRedirect(h.config, clientID, redirectURI) {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid client"})
		return
	}
	if state == "" || len(state) > 512 {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "state is required"})
		return
	}
	if method == "" {
		method = "S256"
	}
	if method != "S256" || !validPKCEValue(challenge) {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "PKCE S256 code_challenge is required"})
		return
	}
	userID, authMethod, notAfter, err := h.browserSessionForHandoff(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
		return
	}
	code, err := newClientExchangeCode()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to create handoff code"})
		return
	}
	now := time.Now().UTC()
	exchange := &ClientExchangeCode{
		Code:          code,
		UserID:        userID,
		ClientID:      clientID,
		RedirectURI:   redirectURI,
		CodeChallenge: challenge,
		CreatedAt:     now,
		ExpiresAt:     now.Add(ClientExchangeTTL),
		AuthMethod:    authMethod,
		NotAfter:      notAfter,
	}
	if err := h.store.CreateClientExchangeCode(exchange); err != nil {
		log.Printf("[auth] operation=client_authorize user_id=%s result=error step=create_code error=%q", userID, err)
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "client handoff unavailable"})
		return
	}
	target, err := url.Parse(redirectURI)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid client"})
		return
	}
	values := target.Query()
	values.Set("code", code)
	values.Set("state", state)
	target.RawQuery = values.Encode()
	log.Printf("[auth] operation=client_authorize user_id=%s client=%s result=success", userID, clientID)
	http.Redirect(w, r, target.String(), http.StatusFound)
}

// HandleClientRedeem handles POST /auth/client/redeem.
func (h *Handler) HandleClientRedeem(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	var req struct {
		ClientID     string `json:"client_id"`
		RedirectURI  string `json:"redirect_uri"`
		Code         string `json:"code"`
		CodeVerifier string `json:"code_verifier"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	req.ClientID = strings.TrimSpace(req.ClientID)
	req.RedirectURI = strings.TrimSpace(req.RedirectURI)
	req.Code = strings.TrimSpace(req.Code)
	if !validClientRedirect(h.config, req.ClientID, req.RedirectURI) {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid client"})
		return
	}
	if req.Code == "" || !validPKCEValue(req.CodeVerifier) {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid or expired exchange code"})
		return
	}
	exchange, err := h.store.ConsumeClientExchangeCode(req.Code)
	if err != nil {
		log.Printf("[auth] operation=client_redeem result=error step=consume_code error=%q", err)
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid or expired exchange code"})
		return
	}
	if exchange.ClientID != req.ClientID || exchange.RedirectURI != req.RedirectURI || pkceChallenge(req.CodeVerifier) != exchange.CodeChallenge {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid or expired exchange code"})
		return
	}
	user, err := h.store.GetUserByID(exchange.UserID)
	if err != nil || user.EmailVerifiedAt == nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid or expired exchange code"})
		return
	}
	log.Printf("[auth] operation=client_redeem user_id=%s client=%s result=success", user.ID, exchange.ClientID)
	writeJSON(w, http.StatusOK, clientRedeemResponse{
		Authenticated: true,
		ChoirUserID:   user.ID,
		Email:         user.Email,
		EmailVerified: true,
		AuthMethod:    normalizeAuthMethod(exchange.AuthMethod),
	})
}
