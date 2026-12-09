package auth

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/yusefmosiah/go-choir/internal/keyescrow"
	"io"
	"log"
	"net/http"
	"net/mail"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// AccessTokenCookieName is the cookie name for the short-lived access JWT.
const AccessTokenCookieName = "choir_access"

// RefreshTokenCookieName is the cookie name for the refresh token.
const RefreshTokenCookieName = "choir_refresh"

// SessionChallengeTTL is how long a WebAuthn challenge remains valid.
const SessionChallengeTTL = 5 * time.Minute

type rotatedGraceEntry struct {
	user       *User
	accessJWT  string
	newRefresh string
	expiresAt  time.Time
}

const rotationGraceDuration = 30 * time.Second

// Handler provides HTTP handlers for the /auth/* routes.
type Handler struct {
	store *Store
	// room bounds sign-ups by what the host can hold (host_room.go); nil,
	// like an unset plan, closes sign-up.
	room            *hostRoom
	webauthn        *webauthn.WebAuthn
	config          *Config
	signer          ed25519.PrivateKey // loaded at startup for JWT signing
	recentRotations map[string]rotatedGraceEntry
	rotationsMu     sync.Mutex
	// rotateMu serializes refresh rotations so a racing rotator finds the
	// winner's grace entry instead of minting a second session.
	rotateMu sync.Mutex

	// recoveryMailer delivers recovery links (nil: not configured).
	recoveryMailer RecoveryMailer
	// recoveryMailDispatch runs a delivery off the request path. nil means
	// a goroutine; tests substitute a synchronous runner.
	recoveryMailDispatch func(func())

	// Email sign-in (email_signin.go).
	emailSignIn        emailSignInState
	signInMailer       SignInMailer
	signInMailDispatch func(func())

	// Numbered-address reconcile (number_reconcile.go).
	numberAssigner NumberAssigner
	numberNudge    chan struct{}
	numbersMu      sync.Mutex
	numbersDone    map[string]struct{}

	// Device login (device_login.go): unknown-code misses per user.
	device deviceState

	// The phone app's sign-in challenges (app_ceremony.go), held in memory.
	appChallenges     appChallenges
	demoGate          *demoGate // the reviewer sign-in's bounds (demo_account.go)
	demoIdentityMu    sync.Mutex
	lastDemoAccountID string
	// demoMintHook runs between the off check and the key insert; tests only (nil in service).
	demoMintHook func()

	// Account deletion (deletion_handlers.go): the host side of a request
	// (stop the computer, suspend takes, refuse a protected account). nil in
	// tests that do not exercise it.
	deletionHost DeletionHost
}

// NewHandler creates a Handler with the given store, WebAuthn instance, and config.
// The signer is the Ed25519 private key used for JWT signing.
func NewHandler(store *Store, wa *webauthn.WebAuthn, cfg *Config, signer ed25519.PrivateKey) *Handler {
	h := &Handler{
		store:           store,
		webauthn:        wa,
		config:          cfg,
		signer:          signer,
		recentRotations: make(map[string]rotatedGraceEntry),
	}
	if cfg != nil && strings.TrimSpace(cfg.MaildURL) != "" {
		h.recoveryMailer = NewMaildRecoveryMailer(cfg.MaildURL, nil)
		h.signInMailer = NewMaildSignInMailer(cfg.MaildURL, nil)
		h.numberAssigner = NewMaildNumberAssigner(cfg.MaildURL, nil)
	}
	if cfg != nil {
		h.room = newHostRoom(cfg.Room, cfg.DBPath)
	}
	h.numberNudge = make(chan struct{}, 1)
	h.demoGate = newDemoGate(time.Now)
	h.initEmailSignIn()
	return h
}
func (h *Handler) rotationGraceTTL() time.Duration {
	if h.config != nil && h.config.RotationGraceTTL > 0 {
		return h.config.RotationGraceTTL
	}
	return 0
}

func (h *Handler) recordRotatedGrace(oldHash string, user *User, accessJWT, newRefresh string) {
	ttl := h.rotationGraceTTL()
	if ttl <= 0 {
		return
	}
	h.rotationsMu.Lock()
	defer h.rotationsMu.Unlock()
	now := time.Now().UTC()
	for k, v := range h.recentRotations {
		if now.After(v.expiresAt) {
			delete(h.recentRotations, k)
		}
	}
	h.recentRotations[oldHash] = rotatedGraceEntry{
		user:       user,
		accessJWT:  accessJWT,
		newRefresh: newRefresh,
		expiresAt:  now.Add(ttl),
	}
}

func (h *Handler) getRotatedGrace(oldHash string) (rotatedGraceEntry, bool) {
	h.rotationsMu.Lock()
	defer h.rotationsMu.Unlock()
	entry, ok := h.recentRotations[oldHash]
	if !ok {
		return rotatedGraceEntry{}, false
	}
	if time.Now().UTC().After(entry.expiresAt) {
		delete(h.recentRotations, oldHash)
		return rotatedGraceEntry{}, false
	}
	return entry, true
}

func (h *Handler) deleteRotatedGraceByTokenHash(tokenHash string) {
	h.rotationsMu.Lock()
	defer h.rotationsMu.Unlock()
	delete(h.recentRotations, tokenHash)
}

func (h *Handler) revokeRotatedGraceForUser(userID string) {
	h.rotationsMu.Lock()
	defer h.rotationsMu.Unlock()
	for k, v := range h.recentRotations {
		if v.user != nil && v.user.ID == userID {
			delete(h.recentRotations, k)
		}
	}
}

// --- JSON request/response types ---

// beginRequest is the expected JSON body for register/login begin endpoints.
type beginRequest struct {
	Email string `json:"email"`
}

// sessionResponse is the JSON response for GET /auth/session.
type sessionResponse struct {
	Authenticated bool      `json:"authenticated"`
	User          *userInfo `json:"user,omitempty"`
	Error         string    `json:"error,omitempty"`
	// Reason names a refusal a client can act on ("account_switched").
	Reason string `json:"reason,omitempty"`
	// ActiveUserID is the set's active account on an account_switched
	// refusal, or the account a switch made active.
	ActiveUserID string `json:"active_user_id,omitempty"`
	// NextUserID names the account to switch to after a logout removed the
	// active member of this browser's set.
	NextUserID string `json:"next_user_id,omitempty"`
}

// userInfo contains non-secret user fields returned in session responses.
type userInfo struct {
	ID        string `json:"id"`
	Email     string `json:"email"`
	CreatedAt string `json:"created_at"`
	Reviewer  bool   `json:"reviewer"`
}

func (h *Handler) browserUserInfo(user *User) *userInfo {
	return &userInfo{
		ID: user.ID, Email: user.Email, CreatedAt: user.CreatedAt.Format(time.RFC3339),
		Reviewer: h.IsDemoAccount(user.ID),
	}
}

// errorResponse is a generic JSON error envelope.
type errorResponse struct {
	Error string `json:"error"`
}

// finishResponse is the JSON response for successful register/login finish.
type finishResponse struct {
	OK        bool      `json:"ok"`
	User      *userInfo `json:"user"`
	RootKey   *string   `json:"root_key,omitempty"`
	Protector string    `json:"protector,omitempty"`
}

// --- Helper functions ---

// hashEmail returns a short, non-reversible hash of the email for logging.
// This avoids storing raw email addresses in log files while still allowing
// correlation across log lines. The hash is the first 8 hex chars of SHA-256.
func hashEmail(email string) string {
	h := sha256.Sum256([]byte(strings.TrimSpace(strings.ToLower(email))))
	return fmt.Sprintf("%x", h)[:8]
}

// writeJSON writes a JSON response with the given status code.
func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("auth handler: json encode error: %v", err)
	}
}

// readJSON reads and validates a JSON body from the request.
func readJSON(r *http.Request, dst interface{}) error {
	if r.Body == nil {
		return errors.New("request body is required")
	}
	defer func() { _ = r.Body.Close() }()

	// Limit read to 1KB to prevent abuse.
	body, err := io.ReadAll(io.LimitReader(r.Body, 1024))
	if err != nil {
		return fmt.Errorf("read body: %w", err)
	}

	if len(body) == 0 {
		return errors.New("request body is required")
	}

	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("invalid json: %w", err)
	}

	return nil
}

// readBody reads the request body and returns it as bytes. It also replaces
// r.Body with a new reader containing the same bytes so that downstream
// handlers (like the WebAuthn library) can re-read it.
func readBody(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, errors.New("request body is required")
	}
	defer func() { _ = r.Body.Close() }()

	// Limit to 64KB for WebAuthn responses (which can be larger than 1KB).
	body, err := io.ReadAll(io.LimitReader(r.Body, 64*1024))
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}

	if len(body) == 0 {
		return nil, errors.New("request body is required")
	}

	// Replace the body so the WebAuthn library can read it.
	r.Body = io.NopCloser(bytes.NewReader(body))

	return body, nil
}

// extractChallengeFromBody extracts the WebAuthn challenge from a raw JSON
// response body. It parses just enough of the body to find the challenge
// without fully parsing the entire WebAuthn response.
func extractChallengeFromBody(body []byte) (string, error) {
	// WebAuthn responses have the challenge in response.clientDataJSON,
	// which is base64url-encoded. The raw body has it at
	// $.response.clientDataJSON which is also base64url-encoded.
	// We need to decode the clientDataJSON to get the challenge.
	//
	// The simplest approach: parse the outer JSON to get
	// response.clientDataJSON, then decode that to get the challenge field.
	var raw struct {
		Response struct {
			ClientDataJSON string `json:"clientDataJSON"`
		} `json:"response"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return "", fmt.Errorf("parse webauthn response: %w", err)
	}
	if raw.Response.ClientDataJSON == "" {
		return "", errors.New("response.clientDataJSON is empty")
	}

	// The clientDataJSON is base64url-encoded.
	decoded, err := base64.RawURLEncoding.DecodeString(raw.Response.ClientDataJSON)
	if err != nil {
		// Try standard base64 encoding as fallback.
		decoded, err = base64.StdEncoding.DecodeString(raw.Response.ClientDataJSON)
		if err != nil {
			return "", fmt.Errorf("decode clientDataJSON: %w", err)
		}
	}

	var clientData struct {
		Challenge string `json:"challenge"`
		Type      string `json:"type"`
		Origin    string `json:"origin"`
	}
	if err := json.Unmarshal(decoded, &clientData); err != nil {
		return "", fmt.Errorf("parse client data: %w", err)
	}
	if clientData.Challenge == "" {
		return "", errors.New("client data challenge is empty")
	}

	return clientData.Challenge, nil
}

// hashAPIKeySecret returns the SHA-256 hex hash of an API key secret. This
// matches the hash stored in the api_keys.key_hash column.
func hashAPIKeySecret(secret string) string {
	h := sha256.Sum256([]byte(secret))
	return fmt.Sprintf("%x", h)
}

// --- Session issuance helpers ---

// issueAccessJWT creates a signed Ed25519 JWT for the given user with the
// configured access token TTL.
//
// The method the session was made with rides the token as the "am" claim, at
// issue and at every rotation, so a gate can read it on any route (the
// Path=/auth refresh cookie is not sent to /api/*). A token without "am",
// issued before email sign-in, reads as passkey and lives at most one TTL.
func (h *Handler) issueAccessJWT(user *User, method string) (string, error) {
	// No token is made for an account whose address is not proved, and every token
	// made carries the proof's time ("ev"): the validators here and in the proxy
	// refuse a token without it, so a token made before this rule never works.
	if !mayMint(user) {
		return "", ErrAddressUnproved
	}
	if h.demoOff(user.ID) {
		return "", ErrAccountOff
	}
	ev := int64(1)
	if user.EmailVerifiedAt != nil {
		ev = user.EmailVerifiedAt.Unix()
	}
	now := time.Now().UTC()
	claims := jwt.MapClaims{
		"ev":    ev,
		"sub":   user.ID,
		"email": user.Email,
		"iat":   now.Unix(),
		"exp":   now.Add(h.config.AccessTokenTTL).Unix(),
		"scope": "access",
		"am":    normalizeAuthMethod(method),
	}
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
	return token.SignedString(h.signer)
}

// generateRefreshToken creates a new opaque refresh token, stores its SHA-256
// hash in the database, and returns the raw token string. The raw token is
// only ever returned once (to be set as a cookie) and never stored directly.
// The deviceInfo (e.g. User-Agent) is stored for session management display.
// An email session expires at a fixed 7 days (never beyond the configured
// refresh TTL); expiresAt, when set, carries an existing session's absolute
// expiry across a rotation or a desktop handoff so neither extends it.
func (h *Handler) generateRefreshToken(user *User, deviceInfo, method string) (string, error) {
	return h.createRefreshSession(user, deviceInfo, method, nil)
}

func (h *Handler) createRefreshSession(user *User, deviceInfo, method string, expiresAt *time.Time) (string, error) {
	raw, _, err := h.createRefreshSessionRow(user, deviceInfo, method, expiresAt)
	return raw, err
}

// buildRefreshSession makes a refresh session row and its raw token without
// storing it.
func (h *Handler) buildRefreshSession(user *User, deviceInfo, method string, expiresAt *time.Time) (string, *RefreshSession) {
	raw := uuid.NewString()
	hash := sha256.Sum256([]byte(raw))
	hashHex := fmt.Sprintf("%x", hash)

	now := time.Now().UTC()
	method = normalizeAuthMethod(method)
	expires := now.Add(h.config.RefreshTokenTTL)
	if isEmailMethod(method) {
		if limit := now.Add(h.emailSessionTTL()); limit.Before(expires) {
			expires = limit
		}
		if expiresAt != nil && expiresAt.Before(expires) {
			expires = *expiresAt
		}
	}
	rs := &RefreshSession{
		ID:         uuid.NewString(),
		UserID:     user.ID,
		TokenHash:  hashHex,
		CreatedAt:  now,
		ExpiresAt:  expires,
		DeviceInfo: deviceInfo,
		AuthMethod: method,
	}
	return raw, rs
}

func (h *Handler) createRefreshSessionRow(user *User, deviceInfo, method string, expiresAt *time.Time) (string, *RefreshSession, error) {
	// No session is ever made for an account that asked to be deleted: the
	// one place every sign-in path (passkey, email, desktop handoff,
	// registration of a recovery passkey) passes through.
	if h.store.AccountAccessRevoked(user.ID) {
		return "", nil, ErrDeletionPending
	}
	raw, rs := h.buildRefreshSession(user, deviceInfo, method, expiresAt)
	if err := h.store.CreateRefreshSession(rs); err != nil {
		return "", nil, fmt.Errorf("create refresh session: %w", err)
	}
	return raw, rs, nil
}

// setAuthCookies sets the access JWT and refresh token cookies on the response.
// Both cookies are HttpOnly, SameSite=Lax, and use the configured Secure flag.
func (h *Handler) setAuthCookies(w http.ResponseWriter, accessToken, refreshToken string) {
	h.setAuthCookiesFor(w, accessToken, refreshToken, h.config.RefreshTokenTTL)
}

// setAuthCookiesFor is setAuthCookies with the refresh cookie's lifetime
// given, so an email session's cookie does not outlive its 7-day row.
func (h *Handler) setAuthCookiesFor(w http.ResponseWriter, accessToken, refreshToken string, refreshTTL time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     AccessTokenCookieName,
		Value:    accessToken,
		Path:     "/",
		MaxAge:   int(h.config.AccessTokenTTL.Seconds()),
		Secure:   h.config.CookieSecure,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     RefreshTokenCookieName,
		Value:    refreshToken,
		Path:     "/auth",
		MaxAge:   int(refreshTTL.Seconds()),
		Secure:   h.config.CookieSecure,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// issueSession creates a full authenticated session for the user: it mints
// an access JWT, generates a refresh token, and sets both as cookies. It
// returns the user info for inclusion in the response body. The device info
// (User-Agent) is captured from the request for session management.
func (h *Handler) issueSession(w http.ResponseWriter, r *http.Request, user *User, method string) (*userInfo, error) {
	return h.issueSessionExpiring(w, r, user, method, nil)
}

// issueSessionExpiring is issueSession for a session whose absolute expiry is
// inherited (the desktop handoff of an email session).
func (h *Handler) issueSessionExpiring(w http.ResponseWriter, r *http.Request, user *User, method string, expiresAt *time.Time) (*userInfo, error) {
	info, _, err := h.issueSessionRow(w, r, user, method, expiresAt)
	return info, err
}

func (h *Handler) issueSessionRow(w http.ResponseWriter, r *http.Request, user *User, method string, expiresAt *time.Time) (*userInfo, *RefreshSession, error) {
	method = normalizeAuthMethod(method)
	if h.store.AccountAccessRevoked(user.ID) {
		return nil, nil, ErrDeletionPending
	}
	accessToken, err := h.issueAccessJWT(user, method)
	if err != nil {
		return nil, nil, fmt.Errorf("issue access JWT: %w", err)
	}

	deviceInfo := r.UserAgent()
	refreshToken, rs, err := h.createRefreshSessionRow(user, deviceInfo, method, expiresAt)
	if err != nil {
		return nil, nil, fmt.Errorf("generate refresh token: %w", err)
	}

	h.setAuthCookiesFor(w, accessToken, refreshToken, h.refreshCookieTTL(method, expiresAt))

	return h.browserUserInfo(user), rs, nil
}

// signInSession is the sign-in endpoints' session issuer: issueSession plus
// adding the account to this browser's set. HandleDesktopRedeem calls the
// plain issuer instead, so a native handoff never mints an orphan set.
func (h *Handler) signInSession(w http.ResponseWriter, r *http.Request, user *User, method string) (*userInfo, error) {
	info, rs, err := h.issueSessionRow(w, r, user, method, nil)
	if err != nil {
		return nil, err
	}
	h.addToAccountSet(w, r, user, rs)
	return info, nil
}

// validateRefreshCookie validates the refresh token from the request cookie
// against the stored refresh session. Returns the refresh session and user if
// valid, or nil if the token is missing, invalid, or expired. It also updates
// the session's last_used_at timestamp.
func (h *Handler) validateRefreshCookie(r *http.Request) (*RefreshSession, *User, error) {
	cookie, err := r.Cookie(RefreshTokenCookieName)
	if err != nil || cookie.Value == "" {
		return nil, nil, errors.New("no refresh cookie")
	}

	hash := sha256.Sum256([]byte(cookie.Value))
	hashHex := fmt.Sprintf("%x", hash)

	rs, err := h.store.GetRefreshSessionByTokenHash(hashHex)
	if err != nil {
		return nil, nil, errors.New("refresh session not found")
	}

	if time.Now().UTC().After(rs.ExpiresAt) {
		// Expired — clean up and reject.
		_ = h.store.DeleteRefreshSessionByID(rs.ID)
		return nil, nil, errors.New("refresh session expired")
	}

	// Update last_used_at (non-fatal).
	_ = h.store.TouchRefreshSessionLastUsed(rs.ID)

	if h.store.AccountAccessRevoked(rs.UserID) {
		_ = h.store.DeleteRefreshSessionByID(rs.ID)
		return nil, nil, ErrDeletionPending
	}
	user, err := h.store.GetUserByID(rs.UserID)
	if err != nil {
		return nil, nil, errors.New("user not found for refresh session")
	}

	return rs, user, nil
}

// rotateRefreshSession replaces the current refresh session with a new one.
// The old session is deleted to prevent reuse (refresh rotation). The device
// info is carried over from the request for the new session.
func (h *Handler) rotateRefreshSession(w http.ResponseWriter, r *http.Request, oldSession *RefreshSession, user *User) error {
	h.rotateMu.Lock()
	defer h.rotateMu.Unlock()
	// A switch may have committed while this renewal waited for the lock:
	// re-run the gate under it and write no cookie on refusal.
	if refused, active := h.accountGateRefuses(r, oldSession.TokenHash); refused {
		return &accountSwitchedError{ActiveUserID: active}
	}
	// A racing rotator already did this one: hand out its session.
	if grace, ok := h.getRotatedGrace(oldSession.TokenHash); ok {
		h.setAuthCookies(w, grace.accessJWT, grace.newRefresh)
		return nil
	}
	_, _, err := h.rotateLocked(w, r, oldSession, user, "")
	return err
}

// rotateLocked replaces oldSession with a new one in one store transaction
// (which also repoints an account-set member and, when activateSet is
// non-empty, makes user the set's active member), records the rotation grace
// and sets the cookie pair. The caller holds rotateMu.
func (h *Handler) rotateLocked(w http.ResponseWriter, r *http.Request, oldSession *RefreshSession, user *User, activateSet string) (string, *RefreshSession, error) {
	// The method is copied from the old row, and an email session keeps its
	// original expiry: rotation never extends it.
	deviceInfo := r.UserAgent()
	method := normalizeAuthMethod(oldSession.AuthMethod)
	oldExpiry := oldSession.ExpiresAt
	newRefresh, ns := h.buildRefreshSession(user, deviceInfo, method, &oldExpiry)

	accessJWT, err := h.issueAccessJWT(user, method)
	if err != nil {
		return "", nil, fmt.Errorf("issue new access JWT: %w", err)
	}

	if activateSet != "" {
		err = h.store.RotateAndActivate(activateSet, user.ID, oldSession.ID, ns)
	} else {
		err = h.store.RotateRefreshSession(oldSession.ID, ns)
	}
	if err != nil {
		return "", nil, fmt.Errorf("rotate refresh session: %w", err)
	}

	// Record the rotation in the grace cache so concurrent requests within
	// the window receive this valid session instead of failing with 401.
	h.recordRotatedGrace(oldSession.TokenHash, user, accessJWT, newRefresh)

	h.setAuthCookiesFor(w, accessJWT, newRefresh, h.refreshCookieTTL(method, &oldExpiry))
	return newRefresh, ns, nil
}

// isValidEmail checks if the given string is a valid email address.
// It uses Go's standard library mail parser and additionally verifies
// that the address contains exactly one "@" and a domain with at least
// one dot (e.g., "user@example.com").
func isValidEmail(email string) bool {
	email = strings.TrimSpace(email)
	if email == "" {
		return false
	}

	// Use Go's standard mail parser for basic validation.
	addr, err := mail.ParseAddress(email)
	if err != nil {
		return false
	}

	// The parsed address should match the input (no extra names etc).
	if addr.Address != email {
		return false
	}

	// Verify there's a domain part with at least one dot.
	parts := strings.SplitN(addr.Address, "@", 2)
	if len(parts) != 2 {
		return false
	}
	domain := parts[1]
	if !strings.Contains(domain, ".") {
		return false
	}

	return true
}

// --- HTTP Handlers ---

// HandleLoginBegin handles POST /auth/login/begin.
// It looks up an existing user and their credentials, then returns
// WebAuthn assertion options for the registered passkeys.
func (h *Handler) HandleLoginBegin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}

	var req beginRequest
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	req.Email = strings.TrimSpace(req.Email)
	if req.Email == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "email is required"})
		return
	}

	if !isValidEmail(req.Email) {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "please enter a valid email address"})
		return
	}

	emailHash := hashEmail(req.Email)

	// Look up the user.
	user, err := h.store.GetUserByEmail(req.Email)
	if err != nil {
		log.Printf("[auth] operation=login_begin email_hash=%s result=not_found", emailHash)
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "user not found"})
		return
	}

	// Fetch their credentials.
	creds, err := h.store.GetCredentialsByUserID(user.ID)
	if err != nil {
		log.Printf("[auth] operation=login_begin email_hash=%s user_id=%s result=error step=get_credentials error=%q", emailHash, user.ID, err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}

	if len(creds) == 0 {
		log.Printf("[auth] operation=login_begin email_hash=%s user_id=%s result=no_credentials", emailHash, user.ID)
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "user has no registered passkeys"})
		return
	}

	// Build a WebAuthn user adapter with credentials.
	waUser, err := newWebAuthnUser(user, creds)
	if err != nil {
		log.Printf("[auth] operation=login_begin email_hash=%s user_id=%s result=error step=webauthn_adapter error=%q", emailHash, user.ID, err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}

	// Request a PRF evaluation when a registered credential is PRF-capable.
	// The authenticated credential is determined by the assertion response;
	// FinishLogin independently checks that credential before using any result.
	loginOptions := make([]webauthn.LoginOption, 0, 1)
	for _, cred := range creds {
		capable, salt, prfErr := h.store.GetCredentialPRFInfo(cred.ID)
		if prfErr != nil {
			log.Printf("[auth] operation=login_begin user_id=%s credential_id=%s result=warning step=get_prf_info error=%q", user.ID, cred.ID, prfErr)
			continue
		}
		if capable {
			loginOptions = append(loginOptions, webauthn.WithAssertionExtensions(protocol.AuthenticationExtensions{
				"prf": map[string]any{
					"eval": map[string]any{
						"first": base64.RawURLEncoding.EncodeToString(salt),
					},
				},
			}))
			break
		}
	}

	// Begin the WebAuthn login ceremony.
	assertion, session, err := h.webauthn.BeginLogin(waUser, loginOptions...)
	if err != nil {
		log.Printf("[auth] operation=login_begin email_hash=%s user_id=%s result=error step=begin_login error=%q", emailHash, user.ID, err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to begin login"})
		return
	}

	// Serialize the WebAuthn session data for the finish handler.
	sessionDataJSON, err := json.Marshal(session)
	if err != nil {
		log.Printf("[auth] operation=login_begin email_hash=%s user_id=%s result=error step=marshal_session error=%q", emailHash, user.ID, err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}

	// Persist the challenge state.
	// Serialize allowed credential IDs as JSON for the challenge_state table.
	allowedCredIDs := make([]string, 0, len(session.AllowedCredentialIDs))
	for _, id := range session.AllowedCredentialIDs {
		allowedCredIDs = append(allowedCredIDs, string(id))
	}
	allowedCredsJSON, _ := json.Marshal(allowedCredIDs)

	challengeState := &ChallengeState{
		ID:                  session.Challenge,
		UserID:              user.ID,
		Challenge:           session.Challenge,
		Type:                "login",
		AllowedCredentials:  string(allowedCredsJSON),
		WebAuthnSessionData: string(sessionDataJSON),
		CreatedAt:           time.Now().UTC(),
		ExpiresAt:           time.Now().UTC().Add(SessionChallengeTTL),
	}
	if err := h.store.SaveChallengeState(challengeState); err != nil {
		log.Printf("[auth] operation=login_begin email_hash=%s user_id=%s result=error step=save_challenge error=%q", emailHash, user.ID, err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to save challenge"})
		return
	}

	log.Printf("[auth] operation=login_begin email_hash=%s user_id=%s result=success credential_count=%d challenge_type=login", emailHash, user.ID, len(creds))
	writeJSON(w, http.StatusOK, assertion)
}

// HandleRegisterFinish handles POST /auth/register/finish.
// It validates the WebAuthn registration response against the stored challenge,
// stores the credential, deletes the challenge (replay protection), and issues
// cookie-backed auth state.
func (h *Handler) HandleRegisterFinish(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}

	// Read and buffer the request body so we can extract the challenge and
	// still let the WebAuthn library parse the full response.
	body, err := readBody(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	user, dbCred, ok := h.verifyRegistration(w, r, body)
	if !ok {
		return
	}

	// Issue cookie-backed auth state.
	userInfo, err := h.signInSession(w, r, user, AuthMethodPasskey)
	if errors.Is(err, ErrDeletionPending) {
		writeDeletionState(w, h.store, user.ID)
		return
	}
	if err != nil {
		writeIssueError(w, err, "register_finish", user.ID, "failed to create session")
		return
	}

	log.Printf("[auth] operation=register_finish user_id=%s credential_id=%s result=success step=session_issued", user.ID, dbCred.ID)
	writeJSON(w, http.StatusOK, finishResponse{OK: true, User: userInfo})
}

// verifyRegistration checks a WebAuthn registration response against its
// stored challenge and stores the result. There are two kinds of challenge and
// no other: a pending registration (the address was proved by a mailed code
// and no account exists: the account, its passkey and the proof are written
// together here) and a recovery challenge (the address's holder proved it by the
// mailed link: the passkey is added to the account, see AddRecoveryCredential).
// It answers the request itself and returns false on any refusal; on success it
// returns the user and the stored credential and the caller issues whatever the
// client gets (a cookie session on the web, a key for the phone app).
func (h *Handler) verifyRegistration(w http.ResponseWriter, r *http.Request, body []byte) (*User, *Credential, bool) {
	challengeID, err := extractChallengeFromBody(body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid webauthn response: " + err.Error()})
		return nil, nil, false
	}
	now := time.Now().UTC()

	var (
		user        *User
		pending     *PendingRegistration
		sessionJSON string
		creds       []Credential
	)
	// Take the challenge: one atomic delete-and-return, so of several finishes
	// carrying it exactly one proceeds, whether or not verification succeeds.
	pending, perr := h.store.ConsumePendingRegistration(challengeID, now)
	switch {
	case perr == nil:
		user = &User{ID: pending.UserID, Email: pending.Email, CreatedAt: now, EmailVerifiedAt: &now}
		sessionJSON = pending.SessionData
	case errors.Is(perr, sql.ErrNoRows):
		pending = nil
		cs, err := h.store.ConsumeChallengeState(challengeID)
		if err != nil {
			log.Printf("[auth] operation=register_finish result=error step=challenge_lookup error=%q", err)
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "challenge not found or already used"})
			return nil, nil, false
		}
		// The only registration challenge in the table is a recovery one: the
		// address's holder proved the inbox by the mailed link.
		if cs.Type != "registration" || cs.Source != ChallengeSourceRecovery {
			log.Printf("[auth] operation=register_finish user_id=%s result=error reason=challenge_type_mismatch type=%s source=%s", cs.UserID, cs.Type, cs.Source)
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "challenge type mismatch"})
			return nil, nil, false
		}
		if now.After(cs.ExpiresAt) {
			log.Printf("[auth] operation=register_finish user_id=%s result=error reason=challenge_expired", cs.UserID)
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "challenge expired"})
			return nil, nil, false
		}
		sessionJSON = cs.WebAuthnSessionData
		user, err = h.store.GetUserByID(cs.UserID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "user not found"})
			return nil, nil, false
		}
		// An account that asked to be deleted takes no new passkey, by any route
		// (registration, recovery, the phone's ceremony): a passkey added during
		// the 72 hours could cancel the deletion. Refused before anything is
		// written; the store refuses again in the insert itself.
		if h.store.AccountAccessRevoked(user.ID) {
			log.Printf("[auth] operation=register_finish user_id=%s result=refused reason=deletion_pending", user.ID)
			writeDeletionState(w, h.store, user.ID)
			return nil, nil, false
		}
		// Fail closed: an unreadable account is not an account with no passkeys.
		creds, err = h.store.GetCredentialsByUserID(user.ID)
		if err != nil {
			log.Printf("[auth] operation=register_finish user_id=%s result=error step=read_credentials error=%q", user.ID, err)
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal error"})
			return nil, nil, false
		}
	default:
		log.Printf("[auth] operation=register_finish result=error step=pending_lookup error=%q", perr)
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return nil, nil, false
	}

	log.Printf("[auth] operation=register_finish user_id=%s challenge_type=registration step=challenge_consumed", user.ID)
	if sessionJSON == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "challenge has no session data"})
		return nil, nil, false
	}
	var sessionData webauthn.SessionData
	if err := json.Unmarshal([]byte(sessionJSON), &sessionData); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid session data"})
		return nil, nil, false
	}
	waUser, err := newWebAuthnUser(user, creds)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "internal error"})
		return nil, nil, false
	}
	parsedResponse, err := protocol.ParseCredentialCreationResponseBody(bytes.NewReader(body))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid registration response: " + err.Error()})
		return nil, nil, false
	}
	credential, err := h.webauthn.CreateCredential(waUser, sessionData, parsedResponse)
	if err != nil {
		log.Printf("[auth] operation=register_finish user_id=%s result=error step=verify_credential error=%q", user.ID, err)
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "registration verification failed: " + err.Error()})
		return nil, nil, false
	}
	dbCred := &Credential{
		ID:              string(credential.ID),
		UserID:          user.ID,
		PublicKey:       credential.PublicKey,
		AttestationType: credential.AttestationType,
		Transport:       transportListToJSON(credential.Transport),
		SignCount:       int64(credential.Authenticator.SignCount),
		AAGUID:          credential.Authenticator.AAGUID,
		Flags:           marshalCredentialFlags(credential.Flags),
		CreatedAt:       now,
	}
	if pending != nil {
		// The account, its passkey and the proof of its address, in one transaction.
		// The room is decided in this transaction: ceremonies begun with room
		// must not all finish without it.
		if err := h.store.CreateAccountWithCredential(pending, dbCred, h.room.admit); err != nil {
			if errors.Is(err, ErrRegistrationClosed) || errors.Is(err, ErrRoomUnreadable) {
				// The ceremony is not spent: keep the pending challenge so the
				// same passkey answer is accepted when there is room.
				if rerr := h.store.SavePendingRegistration(pending); rerr != nil {
					log.Printf("[auth] operation=register_finish user_id=%s result=warning step=restore_pending error=%q", user.ID, rerr)
				}
				h.refuseRoomError(w, r, "register_finish", hashEmail(user.Email), user.Email, err)
				return nil, nil, false
			}
			if errors.Is(err, ErrAddressTaken) {
				log.Printf("[auth] operation=register_finish user_id=%s result=refused reason=address_taken", user.ID)
				writeJSON(w, http.StatusConflict, errorResponse{Error: "email already registered"})
				return nil, nil, false
			}
			log.Printf("[auth] operation=register_finish user_id=%s result=error step=create_account error=%q", user.ID, err)
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to store credential"})
			return nil, nil, false
		}
	} else if err := h.store.AddRecoveryCredential(dbCred); err != nil {
		if errors.Is(err, ErrDeletionPending) {
			writeDeletionState(w, h.store, user.ID)
			return nil, nil, false
		}
		log.Printf("[auth] operation=register_finish user_id=%s result=error step=store_credential error=%q", user.ID, err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to store credential"})
		return nil, nil, false
	} else {
		// A recovery may have replaced an old holder: no cached rotation of theirs is handed back.
		h.revokeRotatedGraceForUser(user.ID)
	}
	if pending == nil {
		if fresh, err := h.store.GetUserByID(user.ID); err == nil {
			user = fresh
		}
	}

	if passkeyPRFEnabled(parsedResponse.ClientExtensionResults) {
		salt := make([]byte, 32)
		if _, err := rand.Read(salt); err != nil {
			log.Printf("[auth] operation=register_finish user_id=%s credential_id=%s result=warning step=prf_salt_random error=%q", user.ID, dbCred.ID, err)
		} else if err := h.store.SetCredentialPRFCapable(dbCred.ID, salt); err != nil {
			log.Printf("[auth] operation=register_finish user_id=%s credential_id=%s result=warning step=store_prf_info error=%q", user.ID, dbCred.ID, err)
		} else {
			log.Printf("[auth] operation=register_finish user_id=%s credential_id=%s result=success detail=\"passkey prf capable\"", user.ID, dbCred.ID)
		}
	}

	log.Printf("[auth] operation=register_finish user_id=%s credential_id=%s sign_count=%d result=success step=credential_stored", user.ID, dbCred.ID, dbCred.SignCount)

	// The new account gets its numbered address off the request path; a
	// failure is retried by the reconcile loop and never fails registration.
	h.nudgeNumberReconcile()

	return user, dbCred, true
}

// HandleLoginFinish handles POST /auth/login/finish.
// It validates the WebAuthn login response against the stored challenge,
// updates the credential sign count, deletes the challenge (replay protection),
// and issues cookie-backed auth state.
func (h *Handler) HandleLoginFinish(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}

	// Read and buffer the request body.
	body, err := readBody(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	unwrapRoot := loginRequestsRootUnwrap(body)

	// Extract the challenge from the WebAuthn response to look up the session.
	challengeID, err := extractChallengeFromBody(body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid webauthn response: " + err.Error()})
		return
	}

	// Take the challenge atomically: one concurrent caller proceeds.
	cs, err := h.store.ConsumeChallengeState(challengeID)
	if err != nil {
		log.Printf("[auth] operation=login_finish result=error step=challenge_lookup error=%q", err)
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "challenge not found or already used"})
		return
	}

	log.Printf("[auth] operation=login_finish user_id=%s challenge_type=login step=challenge_consumed", cs.UserID)

	if cs.Type != "login" {
		log.Printf("[auth] operation=login_finish user_id=%s result=error reason=challenge_type_mismatch expected=login got=%s", cs.UserID, cs.Type)
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "challenge type mismatch"})
		return
	}

	if time.Now().UTC().After(cs.ExpiresAt) {
		log.Printf("[auth] operation=login_finish user_id=%s result=error reason=challenge_expired", cs.UserID)
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "challenge expired"})
		return
	}

	// Deserialize the WebAuthn session data.
	if cs.WebAuthnSessionData == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "challenge has no session data"})
		return
	}

	var sessionData webauthn.SessionData
	if err := json.Unmarshal([]byte(cs.WebAuthnSessionData), &sessionData); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid session data"})
		return
	}

	// Look up the user.
	user, err := h.store.GetUserByID(cs.UserID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "user not found"})
		return
	}

	// Build a WebAuthn user adapter with credentials.
	creds, err := h.store.GetCredentialsByUserID(user.ID)
	if err != nil || len(creds) == 0 {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "user has no credentials"})
		return
	}

	waUser, err := newWebAuthnUser(user, creds)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "internal error"})
		return
	}

	// Parse the WebAuthn assertion response from the buffered body.
	parsedResponse, err := protocol.ParseCredentialRequestResponseBody(bytes.NewReader(body))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid login response: " + err.Error()})
		return
	}

	// Verify the WebAuthn login.
	credential, err := h.webauthn.ValidateLogin(waUser, sessionData, parsedResponse)
	if err != nil {
		log.Printf("[auth] operation=login_finish user_id=%s result=error step=verify_login error=%q", user.ID, err)
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "login verification failed: " + err.Error()})
		return
	}

	// Update the credential sign count.
	newSignCount := int64(credential.Authenticator.SignCount)
	if err := h.store.UpdateCredentialSignCount(string(credential.ID), newSignCount); err != nil {
		log.Printf("[auth] operation=login_finish user_id=%s credential_id=%s result=warning step=update_sign_count error=%q", user.ID, string(credential.ID), err)
		// Non-fatal — the session is still valid.
	} else {
		log.Printf("[auth] operation=login_finish user_id=%s credential_id=%s sign_count=%d step=sign_count_updated", user.ID, string(credential.ID), newSignCount)
	}

	// Update last_used_at for the credential (non-fatal).
	if err := h.store.TouchCredentialLastUsed(string(credential.ID)); err != nil {
		log.Printf("[auth] operation=login_finish user_id=%s credential_id=%s result=warning step=touch_last_used error=%q", user.ID, string(credential.ID), err)
	}

	// An account that asked to be deleted signs in to nothing but the
	// cancel path: the assertion proved the person, so offer that and issue
	// no session (deletion_handlers.go).
	if h.offerDeletionCancel(w, user.ID) {
		return
	}

	// Issue cookie-backed auth state.
	userInfo, err := h.signInSession(w, r, user, AuthMethodPasskey)
	if errors.Is(err, ErrAddressUnproved) {
		log.Printf("[auth] operation=login_finish user_id=%s result=refused reason=address_unproved", user.ID)
		writeUnproved(w)
		return
	}
	if err != nil {
		writeIssueError(w, err, "login_finish", user.ID, "failed to create session")
		return
	}
	response := finishResponse{OK: true, User: userInfo}
	if unwrapRoot {
		rootKey, protector := h.unwrapOwnerRoot(user.ID, string(credential.ID), parsedResponse.ClientExtensionResults)
		response.RootKey = &rootKey
		response.Protector = protector
	}
	log.Printf("[auth] operation=login_finish user_id=%s credential_id=%s result=success step=session_issued", user.ID, string(credential.ID))
	writeJSON(w, http.StatusOK, response)
}

func loginRequestsRootUnwrap(body []byte) bool {
	var request struct {
		UnwrapRoot bool `json:"unwrap_root"`
	}
	return json.Unmarshal(body, &request) == nil && request.UnwrapRoot
}

func passkeyPRFEnabled(results protocol.AuthenticationExtensionsClientOutputs) bool {
	prf, ok := results["prf"].(map[string]any)
	if !ok {
		return false
	}
	enabled, _ := prf["enabled"].(bool)
	return enabled
}

func prfResultFirst(results protocol.AuthenticationExtensionsClientOutputs) ([]byte, error) {
	prf, ok := results["prf"].(map[string]any)
	if !ok {
		return nil, errors.New("PRF extension result missing")
	}
	prfResults, ok := prf["results"].(map[string]any)
	if !ok {
		return nil, errors.New("PRF result values missing")
	}
	first, ok := prfResults["first"].(string)
	if !ok {
		return nil, errors.New("PRF first result missing")
	}
	secret, err := base64.RawURLEncoding.DecodeString(first)
	if err != nil || len(secret) != 32 {
		return nil, errors.New("PRF first result invalid")
	}
	return secret, nil
}

// unwrapOwnerRoot performs the data-key portion of a completed PRF assertion.
// Failure is deliberately non-fatal to login: authentication has already
// succeeded, while key availability is an independent capability.
func (h *Handler) unwrapOwnerRoot(ownerID, credentialID string, results protocol.AuthenticationExtensionsClientOutputs) (string, string) {
	capable, credentialSalt, err := h.store.GetCredentialPRFInfo(credentialID)
	if err != nil {
		log.Printf("[auth] operation=login_finish user_id=%s credential_id=%s result=warning step=get_prf_info error=%q", ownerID, credentialID, err)
		return "", ""
	}
	if !capable {
		return "", ""
	}
	prfSecret, err := prfResultFirst(results)
	if err != nil {
		log.Printf("[auth] operation=login_finish user_id=%s credential_id=%s result=warning step=read_prf_result error=%q", ownerID, credentialID, err)
		return "", ""
	}
	wrapKey := keyescrow.DerivePRFWrapKey(prfSecret, ownerID)

	wrapSalt, wrappedRoot, err := h.store.GetOwnerRootWrap(ownerID, credentialID)
	if err == sql.ErrNoRows {
		root, created, ensureErr := h.store.EnsureOwnerRoot(ownerID)
		if ensureErr != nil {
			log.Printf("[auth] operation=login_finish user_id=%s credential_id=%s result=warning step=ensure_root error=%q", ownerID, credentialID, ensureErr)
			return "", ""
		}
		if !created {
			log.Printf("[auth] operation=login_finish user_id=%s credential_id=%s result=warning step=ensure_root error=%q", ownerID, credentialID, errors.New("owner ROOT exists without this credential wrap"))
			return "", ""
		}
		wrappedRoot, err = keyescrow.SealRoot(wrapKey, ownerID, root)
		if err != nil {
			log.Printf("[auth] operation=login_finish user_id=%s credential_id=%s result=warning step=seal_root error=%q", ownerID, credentialID, err)
			return "", ""
		}
		if err := h.store.PutOwnerRootWrap(ownerID, credentialID, credentialSalt, wrappedRoot); err != nil {
			log.Printf("[auth] operation=login_finish user_id=%s credential_id=%s result=warning step=store_root_wrap error=%q", ownerID, credentialID, err)
			return "", ""
		}
		return base64.RawURLEncoding.EncodeToString(root), keyescrow.ProtectorPasskeyPRF
	}
	if err != nil {
		log.Printf("[auth] operation=login_finish user_id=%s credential_id=%s result=warning step=get_root_wrap error=%q", ownerID, credentialID, err)
		return "", ""
	}
	if !bytes.Equal(credentialSalt, wrapSalt) {
		log.Printf("[auth] operation=login_finish user_id=%s credential_id=%s result=warning step=get_root_wrap error=%q", ownerID, credentialID, errors.New("PRF salt does not match credential"))
		return "", ""
	}
	root, err := keyescrow.OpenRoot(wrapKey, ownerID, wrappedRoot)
	if err != nil {
		log.Printf("[auth] operation=login_finish user_id=%s credential_id=%s result=warning step=open_root error=%q", ownerID, credentialID, err)
		return "", ""
	}
	return base64.RawURLEncoding.EncodeToString(root), keyescrow.ProtectorPasskeyPRF
}

type rootStatusResponse struct {
	HasRoot               bool `json:"has_root"`
	PRFCapableCredentials int  `json:"prf_capable_credentials"`
}

// HandleRootStatus reports the authenticated owner's ROOT and PRF readiness.
func (h *Handler) HandleRootStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	user := h.requirePasskeySession(w, r)
	if user == nil {
		return
	}
	hasRoot, err := h.store.HasOwnerRoot(user.ID)
	if err != nil {
		log.Printf("[auth] operation=root_status user_id=%s result=error step=has_root error=%q", user.ID, err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}
	prfCredentials, err := h.store.CountPRFCapableCredentials(user.ID)
	if err != nil {
		log.Printf("[auth] operation=root_status user_id=%s result=error step=count_prf_credentials error=%q", user.ID, err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}
	writeJSON(w, http.StatusOK, rootStatusResponse{
		HasRoot:               hasRoot,
		PRFCapableCredentials: prfCredentials,
	})
}

// HandleSession handles GET /auth/session.
// It returns the current session state: signed-out for missing/bogus/expired
// auth state, or authenticated user info for a valid session.
// If the access JWT is expired but a valid refresh token exists, the handler
// rotates the refresh token and issues a new access JWT automatically.
func (h *Handler) HandleSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}

	// Try to extract and validate the access JWT from the cookie.
	cookie, err := r.Cookie(AccessTokenCookieName)
	if err != nil || cookie.Value == "" {
		// No access cookie — try refresh rotation.
		h.tryRefreshRotation(w, r)
		return
	}

	// The access-token validator is the one place a token becomes a session: the
	// signature, the proof claim and the account's own proof are all checked there.
	userID, err := h.ValidateAccessToken(cookie.Value)
	if err != nil {
		// Invalid, expired or refused: try refresh rotation.
		h.tryRefreshRotation(w, r)
		return
	}

	// An account that asked to be deleted is signed out from that moment, not
	// when the access token it holds runs out.
	if h.store.AccountAccessRevoked(userID) {
		writeJSON(w, http.StatusOK, sessionResponse{Authenticated: false})
		return
	}

	// Look up the user to return non-secret info.
	user, err := h.store.GetUserByID(userID)
	if err != nil {
		// User not found — signed out.
		writeJSON(w, http.StatusOK, sessionResponse{Authenticated: false})
		return
	}

	writeJSON(w, http.StatusOK, sessionResponse{
		Authenticated: true,
		User:          h.browserUserInfo(user),
	})
}

// tryRefreshRotation attempts to renew access via a valid refresh token.
// If the refresh token is valid and not expired, it rotates the refresh
// session, issues a new access JWT, and returns authenticated user info.
// If refresh is also invalid or missing, it returns signed-out state.
func (h *Handler) tryRefreshRotation(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(RefreshTokenCookieName)
	if err != nil || cookie.Value == "" {
		writeJSON(w, http.StatusOK, sessionResponse{Authenticated: false})
		return
	}

	hash := sha256.Sum256([]byte(cookie.Value))
	hashHex := fmt.Sprintf("%x", hash)

	// The account gate runs before the grace lookup, so neither the store
	// session nor a rotated-token grace hit can flip the cookie jar back to a
	// member that is not the set's active account.
	if refused, active := h.accountGateRefuses(r, hashHex); refused {
		writeAccountSwitched(w, active)
		return
	}

	// Check if this token was recently rotated within the grace window (e.g. concurrent request).
	if grace, ok := h.getRotatedGrace(hashHex); ok && !h.store.AccountAccessRevoked(grace.user.ID) && !h.demoOff(grace.user.ID) {
		log.Printf("[auth] operation=session_refresh user_id=%s result=success step=grace_window_hit", grace.user.ID)
		h.setAuthCookies(w, grace.accessJWT, grace.newRefresh)
		writeJSON(w, http.StatusOK, sessionResponse{
			Authenticated: true,
			User:          h.browserUserInfo(grace.user),
		})
		return
	}

	rs, user, err := h.validateRefreshCookie(r)
	if err != nil {
		// Check grace window once more in case of a race where another concurrent request rotated it while validating.
		if grace, ok := h.getRotatedGrace(hashHex); ok && !h.store.AccountAccessRevoked(grace.user.ID) && !h.demoOff(grace.user.ID) {
			log.Printf("[auth] operation=session_refresh user_id=%s result=success step=grace_window_race_hit", grace.user.ID)
			h.setAuthCookies(w, grace.accessJWT, grace.newRefresh)
			writeJSON(w, http.StatusOK, sessionResponse{
				Authenticated: true,
				User:          h.browserUserInfo(grace.user),
			})
			return
		}
		// No valid refresh — signed out.
		writeJSON(w, http.StatusOK, sessionResponse{Authenticated: false})
		return
	}

	// Rotate the refresh session and issue new cookies.
	if err := h.rotateRefreshSession(w, r, rs, user); err != nil {
		if errors.Is(err, ErrRotationLost) {
			writeJSON(w, http.StatusOK, sessionResponse{Authenticated: false})
			return
		}
		var switched *accountSwitchedError
		if errors.As(err, &switched) {
			writeAccountSwitched(w, switched.ActiveUserID)
			return
		}
		writeIssueError(w, err, "session_refresh", user.ID, "failed to rotate session")
		return
	}

	log.Printf("[auth] operation=session_refresh user_id=%s result=success", user.ID)

	writeJSON(w, http.StatusOK, sessionResponse{
		Authenticated: true,
		User:          h.browserUserInfo(user),
	})
}

// HandleLogout handles POST /auth/logout.
// It invalidates the current authenticated state: deletes the refresh session
// from the store, clears both auth cookies, and returns a signed-out response.
// By default, it deletes only the current device's refresh session so other
// browser sessions remain active across concurrent devices. If ?all=true or
// ?all_devices=true is requested, it deletes all refresh sessions for the user.
// If the user is already signed out (no valid cookies), it returns a
// non-500 signed-out result so repeat logout is safe.
func (h *Handler) HandleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}

	userID := h.extractUserIDFromAuthCookies(r)
	allDevices := r.URL.Query().Get("all") == "true" || r.URL.Query().Get("all_devices") == "true"
	if allDevices && userID != "" {
		if m, ok := h.sessionMethodFromRequest(r); !ok || isEmailMethod(m) {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: passkeyRequiredMessage})
			return
		}
	}
	var loggedOutSession string
	if allDevices {
		if userID != "" {
			h.revokeRotatedGraceForUser(userID)
			if set := h.requestAccountSet(r); set != nil {
				if m, merr := h.store.GetAccountMember(set.ID, userID); merr == nil {
					loggedOutSession = m.RefreshSessionID
				}
			}
			if err := h.store.DeleteRefreshSessionsByUserID(userID); err != nil {
				log.Printf("[auth] operation=logout user_id=%s result=error step=delete_all_refresh_sessions error=%q", userID, err)
			} else {
				log.Printf("[auth] operation=logout user_id=%s result=success step=all_refresh_sessions_deleted", userID)
			}
		} else {
			log.Printf("[auth] operation=logout result=success note=no_user_id_found_cookies_cleared")
		}
	} else {
		// Single-device logout: delete only the presenting refresh session so other browsers stay logged in.
		if rs, _, err := h.validateRefreshCookie(r); err == nil && rs != nil {
			loggedOutSession = rs.ID
			h.deleteRotatedGraceByTokenHash(rs.TokenHash)
			if err := h.store.DeleteRefreshSessionByID(rs.ID); err != nil {
				log.Printf("[auth] operation=logout user_id=%s session_id=%s result=error step=delete_refresh_session error=%q", userID, rs.ID, err)
			} else {
				log.Printf("[auth] operation=logout user_id=%s session_id=%s result=success step=refresh_session_deleted", userID, rs.ID)
			}
		} else if cookie, err := r.Cookie(RefreshTokenCookieName); err == nil && cookie.Value != "" {
			hash := sha256.Sum256([]byte(cookie.Value))
			hashHex := fmt.Sprintf("%x", hash)
			h.deleteRotatedGraceByTokenHash(hashHex)
			if found, err := h.store.GetRefreshSessionByTokenHash(hashHex); err == nil && found != nil {
				loggedOutSession = found.ID
				_ = h.store.DeleteRefreshSessionByID(found.ID)
				log.Printf("[auth] operation=logout user_id=%s session_id=%s result=success step=expired_refresh_session_deleted", userID, found.ID)
			} else if userID != "" {
				log.Printf("[auth] operation=logout user_id=%s result=success note=refresh_session_not_found_cookies_cleared", userID)
			} else {
				log.Printf("[auth] operation=logout result=success note=no_user_id_found_cookies_cleared")
			}
		} else if userID != "" {
			h.revokeRotatedGraceForUser(userID)
			log.Printf("[auth] operation=logout user_id=%s result=success note=access_cookie_cleared", userID)
		} else {
			log.Printf("[auth] operation=logout result=success note=no_user_id_found_cookies_cleared")
		}
	}
	// A signed-out member leaves the browser's set; another signed-in member
	// is named so the frontend switches to it.
	next := h.afterLogoutSession(w, r, loggedOutSession)
	if allDevices && userID != "" {
		_ = h.store.DeleteAccountMembersForUser(userID)
	}
	// Clear both auth cookies by setting MaxAge=-1 with empty values.
	h.clearAuthCookies(w)

	writeJSON(w, http.StatusOK, sessionResponse{Authenticated: false, NextUserID: next})
}

// extractUserIDFromAuthCookies attempts to extract a user ID from the access
// JWT or the refresh cookie. It returns an empty string if neither cookie
// provides a valid user ID. This is used by logout to identify which user's
// refresh sessions to delete.
func (h *Handler) extractUserIDFromAuthCookies(r *http.Request) string {
	// Try the access JWT first, through the one validator: a token that would not
	// act (no proof claim, an unproved account) names no one here either.
	if cookie, err := r.Cookie(AccessTokenCookieName); err == nil && cookie.Value != "" {
		if sub, err := h.ValidateAccessToken(cookie.Value); err == nil && sub != "" {
			return sub
		}
	}

	// Fall back to the refresh cookie.
	if cookie, err := r.Cookie(RefreshTokenCookieName); err == nil && cookie.Value != "" {
		hash := sha256.Sum256([]byte(cookie.Value))
		hashHex := fmt.Sprintf("%x", hash)
		rs, err := h.store.GetRefreshSessionByTokenHash(hashHex)
		if err == nil {
			return rs.UserID
		}
	}

	return ""
}

// transportListToJSON converts a list of protocol.AuthenticatorTransport to
// a JSON-encoded string for storage in the credentials table.
func transportListToJSON(transports []protocol.AuthenticatorTransport) string {
	if len(transports) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(transports)
	return string(b)
}

// ValidateAccessToken validates an access JWT string and returns the user ID
// if valid, or an error if the token is invalid, expired, or tampered.
// This is used by the proxy to verify auth state.
func (h *Handler) ValidateAccessToken(tokenStr string) (string, error) {
	userID, _, err := h.validateAccessTokenMethod(tokenStr)
	if err == nil && h.store.AccountAccessRevoked(userID) {
		// A token signed before the deletion request is still inside its
		// five minutes; the record, not the signature, decides.
		return "", ErrDeletionPending
	}
	return userID, err
}

// validateAccessTokenMethod is ValidateAccessToken that also returns the
// session's auth method from the "am" claim (absent reads as passkey).
func (h *Handler) validateAccessTokenMethod(tokenStr string) (string, string, error) {
	token, err := jwt.Parse(tokenStr, func(t *jwt.Token) (interface{}, error) {
		if t.Method != jwt.SigningMethodEdDSA {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		// Verify the signing method is EdDSA (Ed25519).
		pub := h.signer.Public()
		if t.Method.Alg() != "EdDSA" {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Method.Alg())
		}
		return pub, nil
	})
	if err != nil {
		return "", "", fmt.Errorf("invalid access token: %w", err)
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return "", "", errors.New("invalid token claims")
	}

	userID, ok := claims["sub"].(string)
	if !ok || userID == "" {
		return "", "", errors.New("invalid token subject")
	}

	// Check scope is "access".
	scope, _ := claims["scope"].(string)
	if scope != "access" {
		return "", "", errors.New("token is not an access token")
	}

	// The proof claim: a token made before the proof rule (or for an unproved account) has none.
	if ev, _ := claims["ev"].(float64); ev <= 0 {
		return "", "", errors.New("access token carries no proof of the address")
	}
	// The one place an access token becomes authority: the account must still be proved.
	user, err := h.store.GetUserByID(userID)
	if err != nil {
		return "", "", errors.New("access token user not found")
	}
	if !mayMint(user) {
		return "", "", ErrAddressUnproved
	}
	// The reviewer account while it is off (demo_account.go): no token is read for it.
	if h.demoOff(userID) {
		return "", "", ErrAccountOff
	}

	method, _ := claims["am"].(string)
	return userID, normalizeAuthMethod(method), nil
}

// LoadPrivateKey loads the Ed25519 private key from the configured path.
func LoadPrivateKey(path string) (ed25519.PrivateKey, error) {
	data, err := loadKeyFile(path)
	if err != nil {
		return nil, fmt.Errorf("load private key %s: %w", path, err)
	}

	// ssh-keygen writes OpenSSH private key format. Parse it.
	key, err := parseSSHPrivateKey(data)
	if err != nil {
		return nil, fmt.Errorf("parse private key %s: %w", path, err)
	}

	return key, nil
}

// --- Desktop session handoff ---

// DesktopExchangeTTL is how long a one-time exchange code is valid.
const DesktopExchangeTTL = 60 * time.Second

// HandleDesktopExchangeRedirect handles GET /auth/desktop/exchange-redirect.
// It is the sole issuer for the native handoff and returns a 302 redirect to
// the choir:// custom scheme. The persisted code contains only the authenticated
// user reference; redemption mints an independent native session.
func (h *Handler) HandleDesktopExchangeRedirect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}

	accessCookie, err := r.Cookie(AccessTokenCookieName)
	if err != nil || accessCookie.Value == "" {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "no access token cookie"})
		return
	}

	userID, err := h.ValidateAccessToken(accessCookie.Value)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "invalid access token"})
		return
	}

	refreshSession, refreshUser, err := h.validateRefreshCookie(r)
	if err != nil || refreshSession == nil || refreshUser == nil || refreshSession.UserID != userID || refreshUser.ID != userID {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "invalid refresh session"})
		return
	}

	code := uuid.NewString()
	now := time.Now().UTC()
	// The handoff carries the method of the session it validated, and an
	// email session's absolute expiry, so a browser email session becomes an
	// email session in the app (never a passkey one) and cannot be extended
	// by handing it back and forth.
	exchange := &DesktopExchangeCode{
		Code:       code,
		UserID:     userID,
		CreatedAt:  now,
		ExpiresAt:  now.Add(DesktopExchangeTTL),
		AuthMethod: normalizeAuthMethod(refreshSession.AuthMethod),
	}
	if isEmailMethod(exchange.AuthMethod) {
		exp := refreshSession.ExpiresAt
		exchange.NotAfter = &exp
	}
	if err := h.store.CreateDesktopExchangeCode(exchange); err != nil {
		log.Printf("[auth] operation=desktop_exchange_redirect user_id=%s result=error step=create_code error=%q", userID, err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to create exchange code"})
		return
	}

	log.Printf("[auth] operation=desktop_exchange_redirect user_id=%s result=success", userID)
	http.Redirect(w, r, "choir://auth-complete?code="+code, http.StatusFound)
}

// HandleDesktopRedeem handles POST /auth/desktop/redeem.
// It consumes a one-time user-bound handoff, mints an independent native
// session through the canonical cookie issuer, and returns non-secret state.
func (h *Handler) HandleDesktopRedeem(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}

	var req struct {
		Code string `json:"code"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	if req.Code == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "code is required"})
		return
	}

	exchange, err := h.store.ConsumeDesktopExchangeCode(req.Code)
	if err != nil {
		log.Printf("[auth] operation=desktop_redeem result=error step=consume_code error=%q", err)
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid or expired exchange code"})
		return
	}

	user, err := h.store.GetUserByID(exchange.UserID)
	if err != nil {
		log.Printf("[auth] operation=desktop_redeem user_id=%s result=error step=load_user error=%q", exchange.UserID, err)
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid or expired exchange code"})
		return
	}
	userState, err := h.issueSessionExpiring(w, r, user, exchange.AuthMethod, exchange.NotAfter)
	if errors.Is(err, ErrDeletionPending) {
		writeDeletionState(w, h.store, user.ID)
		return
	}
	if err != nil {
		writeIssueError(w, err, "desktop_redeem", exchange.UserID, "failed to create desktop session")
		return
	}

	log.Printf("[auth] operation=desktop_redeem user_id=%s result=success", exchange.UserID)
	writeJSON(w, http.StatusOK, sessionResponse{
		Authenticated: true,
		User:          userState,
	})
}

// --- API Key Management ---
//
// API keys provide headless (non-browser) access to the platform. They are
// created by an authenticated user (via a WebAuthn session cookie), stored as
// SHA-256 hashes, and validated via Bearer token in the proxy. The secret is
// only returned once at creation time.

// validScopes is the set of scope strings accepted by the API key system.
//
// computer:self_development:propose is retired: it guarded only the deleted
// start-operation POST and no route checks it. It stays accepted so a
// computer still serving an older SettingsApp can mint its self-development
// bundle; remove it once every computer serves the form without it
// (docs/archive/problems/surface-broken-calls-2026-10-14.md, item 10).
var validScopes = map[string]bool{
	"read:texture":                       true,
	"write:texture":                      true,
	"read:base":                          true,
	"write:base":                         true,
	"read:runtime":                       true,
	"write:runtime":                      true,
	"acceptance:read":                    true,
	"precommit:read":                     true,
	"precommit:write":                    true,
	"manage:keys":                        true,
	"admin":                              true,
	"computer:self_development:read":     true,
	"computer:self_development:genesis":  true,
	"computer:self_development:propose":  true,
	"computer:self_development:approve":  true,
	"computer:self_development:rollback": true,
	"computer:self_development:mode":     true,
	"computer:lifecycle":                 true,
	// PodcastOperatorScope is the transcription worker's key: the podcast
	// operator routes and the transcript read, nothing else (proxy
	// podcastKeyRoute). A literal so cmd/choir's registry test can read it.
	"operator:podcasts": true,
	// JobsScope and BuilderScope are the builder queue's two keys
	// (docs/design/builder-service-vm-2026-12-08.md): submitters, and the
	// runner. Literals so cmd/choir's registry test can read them. The
	// proxy admits each on its own exact route table.
	"service:jobs":    true,
	"service:builder": true,
	// OwnerActsScope lets a key perform owner acts (arm, approve, restore,
	// rematerialize, bootstrap-chain). Only the owner's signed-in session may
	// grant it; no key, `admin` included, can mint or delegate it.
	"owner:acts": true, // OwnerActsScope; a literal so cmd/choir's registry test can read it
}

// OwnerActsScope is the proxy's owner-act gate scope
// (docs/problems/auth-boundary-gaps-from-surface-audit-2026-10-14.md F4).
const OwnerActsScope = "owner:acts"

// PodcastOperatorScope is the narrow scope of the transcription worker's key
// (docs/design/service-vm-worker-slice-2026-12-07.md section 6.4). It is
// delegable like any data scope; the proxy admits it on a fixed route table only.
const PodcastOperatorScope = "operator:podcasts"

// JobsScope is the submitters' key scope: submit, list, result and cancel of
// builder jobs. BuilderScope is the runner's: claim, heartbeat and result.
// BuilderScope is granted only by naming it (explicitOnlyScopes): a key made
// by omission never holds the power to claim jobs and post their results.
const (
	JobsScope    = "service:jobs"
	BuilderScope = "service:builder"
)

// explicitOnlyScopes are accepted but left out of every default set.
var explicitOnlyScopes = map[string]bool{BuilderScope: true}

// ValidScope reports whether the auth service accepts the scope string.
func ValidScope(s string) bool { return validScopes[s] }

// retiredScopeSelfDevPropose is accepted but never granted by default.
const retiredScopeSelfDevPropose = "computer:self_development:propose"

// AllScopes is every scope a full-access key carries, sorted: the registry
// (validScopes) minus the retired propose scope. A key created with scopes
// omitted gets this list (docs/design/cli-agent-onboarding-2026-11-03.md);
// it is the one definition of "all".
func AllScopes() []string {
	return registryScopes(false)
}

// sessionOnlyScopes are scopes only the owner's signed-in session (or its
// device approval) may grant. No key may mint or delegate one, and the
// delegable defaults subtract them. A new session-only scope is added here.
var sessionOnlyScopes = map[string]bool{OwnerActsScope: true}

// DelegableScopes is AllScopes minus the session-only scopes: what a key may
// hand on by omission.
func DelegableScopes() []string {
	return registryScopes(true)
}

func registryScopes(delegable bool) []string {
	out := make([]string, 0, len(validScopes))
	for s := range validScopes {
		if s != retiredScopeSelfDevPropose && !explicitOnlyScopes[s] && !(delegable && sessionOnlyScopes[s]) {
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// defaultKeyScopes is what a create that omits scopes gets: every scope for
// the owner's session, and for a Bearer caller what it may delegate (its own
// scopes, every scope for admin), never owner:acts.
func defaultKeyScopes(callerKey *APIKey) []string {
	if callerKey == nil {
		return AllScopes()
	}
	from := callerKey.Scopes
	if apiKeyHasScope(from, "admin") {
		from = DelegableScopes()
	}
	out := make([]string, 0, len(from))
	for _, s := range from {
		if !sessionOnlyScopes[s] && !explicitOnlyScopes[s] && s != retiredScopeSelfDevPropose && validScopes[s] && !apiKeyHasScope(out, s) {
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// Listing bounds for GET /auth/api-keys.
const (
	defaultAPIKeyListLimit = 100
	maxAPIKeyListLimit     = 500
)

// createAPIKeyRequest is the JSON body for POST /auth/api-keys.
type createAPIKeyRequest struct {
	Label string `json:"label"`
	// Scopes stays raw so an absent field (default: every scope) is told
	// apart from an explicit null or [] (both refused).
	Scopes     json.RawMessage `json:"scopes"`
	ComputerID string          `json:"computer_id,omitempty"`
	ExpiresAt  *time.Time      `json:"expires_at"`
}

// apiKeyResponse is the JSON response for a single API key (no secret).
type apiKeyResponse struct {
	ID         string   `json:"id"`
	Label      string   `json:"label"`
	Scopes     []string `json:"scopes"`
	ComputerID string   `json:"computer_id,omitempty"`
	CreatedAt  string   `json:"created_at"`
	ExpiresAt  *string  `json:"expires_at"`
	LastUsedAt *string  `json:"last_used_at"`
	RevokedAt  *string  `json:"revoked_at"`
}

// createAPIKeyResponse includes the secret, only returned at creation time.
type createAPIKeyResponse struct {
	apiKeyResponse
	Secret string `json:"secret"`
}

// listAPIKeysResponse is the JSON response for GET /auth/api-keys.
type listAPIKeysResponse struct {
	Keys []apiKeyResponse `json:"keys"`
}

// requireAuthUser validates the choir_access cookie and returns the
// authenticated user. It writes a 401 response and returns nil if the cookie
// is missing or invalid.
func (h *Handler) requireAuthUser(w http.ResponseWriter, r *http.Request) *User {
	cookie, err := r.Cookie(AccessTokenCookieName)
	if err != nil || cookie.Value == "" {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
		return nil
	}
	userID, err := h.ValidateAccessToken(cookie.Value)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
		return nil
	}
	user, err := h.store.GetUserByID(userID)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
		return nil
	}
	return user
}

// requireAuthUserAny validates either the choir_access cookie (browser session)
// or a Bearer API key (headless/CLI). For Bearer auth it also returns the
// validated key so callers can preserve its capability envelope instead of
// silently upgrading key authentication to full owner authority.
func (h *Handler) requireAuthUserAny(w http.ResponseWriter, r *http.Request) (*User, *APIKey) {
	// 1. Try cookie-based JWT (browser sessions).
	if cookie, err := r.Cookie(AccessTokenCookieName); err == nil && cookie.Value != "" {
		userID, err := h.ValidateAccessToken(cookie.Value)
		if err == nil && !h.demoOff(userID) {
			user, err := h.store.GetUserByID(userID)
			if err == nil {
				return user, nil
			}
		}
	}
	// 2. Try Bearer token (API key for headless access).
	authHeader := r.Header.Get("Authorization")
	if strings.HasPrefix(authHeader, "Bearer ") {
		token := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
		if token != "" {
			keyHash := hashAPIKeySecret(token)
			ak, err := h.store.GetAPIKeyByHash(r.Context(), keyHash)
			if err == nil && ak != nil && ak.RevokedAt == nil &&
				(ak.ExpiresAt == nil || ak.ExpiresAt.After(time.Now())) {
				user, err := h.store.GetUserByID(ak.UserID)
				if err == nil && !h.store.AccountAccessRevoked(ak.UserID) && !h.demoOff(ak.UserID) {
					// Update last_used_at (best-effort, ignore errors).
					_ = h.store.TouchAPIKeyLastUsed(r.Context(), ak.ID)
					return user, ak
				}
			}
		}
	}
	writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
	return nil, nil
}

func apiKeyHasScope(scopes []string, want string) bool {
	for _, scope := range scopes {
		if scope == want {
			return true
		}
	}
	return false
}

func apiKeyScopeSubset(requested, delegated []string) bool {
	if apiKeyHasScope(delegated, "admin") {
		return true
	}
	for _, scope := range requested {
		if !apiKeyHasScope(delegated, scope) {
			return false
		}
	}
	return true
}

func apiKeyMayManageKeys(key *APIKey) bool {
	return key == nil || apiKeyHasScope(key.Scopes, "admin") || apiKeyHasScope(key.Scopes, "manage:keys")
}

// formatTimePtr formats a *time.Time as RFC3339, returning nil for nil.
func formatTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

// apiKeyToResponse converts an APIKey to its JSON response form (no secret).
func apiKeyToResponse(ak *APIKey) apiKeyResponse {
	return apiKeyResponse{
		ID:         ak.ID,
		Label:      ak.Label,
		Scopes:     ak.Scopes,
		ComputerID: ak.ComputerID,
		CreatedAt:  ak.CreatedAt.UTC().Format(time.RFC3339),
		ExpiresAt:  formatTimePtr(ak.ExpiresAt),
		LastUsedAt: formatTimePtr(ak.LastUsedAt),
		RevokedAt:  formatTimePtr(ak.RevokedAt),
	}
}

// validateScopes checks that all provided scope strings are in the valid set.
// It returns an error naming the first invalid scope.
func validateScopes(scopes []string) error {
	for _, sc := range scopes {
		if !validScopes[sc] {
			return fmt.Errorf("invalid scope: %q", sc)
		}
	}
	return nil
}

// HandleCreateAPIKey handles POST /auth/api-keys.
// Omitted scopes mean every scope (defaultKeyScopes).
// Cookie-authenticated owners may create any valid key. Bearer callers require
// manage:keys or admin and may delegate only a subset of their own scopes.
// A key with computer-selecting scopes is owner-wide when computer_id is
// omitted, or attenuated to exactly one stable ComputerID when provided. The
// secret is returned once and never stored in plaintext.
func (h *Handler) HandleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}

	user, callerKey := h.requirePasskeySessionAny(w, r)
	if user == nil {
		return
	}

	var req createAPIKeyRequest
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	if req.Label == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "label is required"})
		return
	}
	// Omitted scopes (no "scopes" field) mean full access; an explicit empty
	// list is still refused below.
	var scopes []string
	if req.Scopes == nil {
		scopes = defaultKeyScopes(callerKey)
	} else if err := json.Unmarshal(req.Scopes, &scopes); err != nil || scopes == nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "scopes must be a list of scope strings"})
		return
	}

	if err := validateScopes(scopes); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	// A key with no scope can do nothing but read its siblings' metadata;
	// refuse it rather than mint a credential with no purpose.
	if len(scopes) == 0 {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "at least one scope is required"})
		return
	}
	// owner:acts comes only from the owner's session, never from a key:
	// otherwise an admin agent key could mint itself owner authority.
	if callerKey != nil && apiKeyHasScope(scopes, OwnerActsScope) {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "owner:acts can be granted only from the owner's signed-in session"})
		return
	}
	if !apiKeyMayManageKeys(callerKey) {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "api key requires manage:keys or admin to create keys"})
		return
	}
	if callerKey != nil && !apiKeyScopeSubset(scopes, callerKey.Scopes) {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "api key cannot delegate requested scopes"})
		return
	}
	if callerKey != nil && callerKey.ComputerID != "" && callerKey.ComputerID != strings.TrimSpace(req.ComputerID) {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "api key cannot delegate authority for another computer"})
		return
	}

	// Reject expiry in the past.
	if req.ExpiresAt != nil && req.ExpiresAt.Before(time.Now().UTC()) {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "expires_at must be in the future"})
		return
	}

	id, secret, err := h.store.CreateComputerScopedAPIKey(r.Context(), user.ID, req.Label, scopes, req.ComputerID, req.ExpiresAt)
	if err != nil {
		log.Printf("[auth] operation=create_api_key user_id=%s result=error error=%q", user.ID, err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to create api key"})
		return
	}

	// Look up the created key to return full metadata.
	ak, err := h.store.GetAPIKeyByHash(r.Context(), hashAPIKeySecret(secret))
	if err != nil {
		// The key was created but we can't read it back; return minimal info.
		log.Printf("[auth] operation=create_api_key user_id=%s key_id=%s result=warning step=readback error=%q", user.ID, id, err)
		writeJSON(w, http.StatusCreated, createAPIKeyResponse{
			apiKeyResponse: apiKeyResponse{
				ID:         id,
				Label:      req.Label,
				Scopes:     scopes,
				ComputerID: req.ComputerID,
				CreatedAt:  time.Now().UTC().Format(time.RFC3339),
				ExpiresAt:  formatTimePtr(req.ExpiresAt),
			},
			Secret: secret,
		})
		return
	}

	log.Printf("[auth] operation=create_api_key user_id=%s key_id=%s result=success", user.ID, id)
	writeJSON(w, http.StatusCreated, createAPIKeyResponse{
		apiKeyResponse: apiKeyToResponse(ak),
		Secret:         secret,
	})
}

// HandleListAPIKeys handles GET /auth/api-keys.
// It accepts either a choir_access cookie or a Bearer API key and returns the
// user's API keys (without secrets).
func (h *Handler) HandleListAPIKeys(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}

	user, callerKey := h.requireAuthUserAny(w, r)
	if user == nil {
		return
	}

	// A key that cannot manage keys sees only itself: its siblings' labels,
	// scopes and bindings are the owner's business, not an agent's
	// (docs/problems/auth-boundary-gaps-from-surface-audit-2026-10-14.md F3).
	if callerKey != nil && !apiKeyMayManageKeys(callerKey) {
		writeJSON(w, http.StatusOK, listAPIKeysResponse{Keys: []apiKeyResponse{apiKeyToResponse(callerKey)}})
		return
	}

	limit := defaultAPIKeyListLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > maxAPIKeyListLimit {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: fmt.Sprintf("limit must be an integer from 1 to %d", maxAPIKeyListLimit)})
			return
		}
		limit = parsed
	}

	keys, err := h.store.ListAPIKeysLimit(r.Context(), user.ID, limit)
	if err != nil {
		log.Printf("[auth] operation=list_api_keys user_id=%s result=error error=%q", user.ID, err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to list api keys"})
		return
	}

	resp := listAPIKeysResponse{Keys: make([]apiKeyResponse, 0, len(keys))}
	for i := range keys {
		resp.Keys = append(resp.Keys, apiKeyToResponse(&keys[i]))
	}

	writeJSON(w, http.StatusOK, resp)
}

// HandleRevokeAPIKey handles DELETE /auth/api-keys/{id}.
// Cookie-authenticated owners may revoke any of their keys. A Bearer key may
// always revoke itself; revoking a sibling requires manage:keys or admin, and a
// non-admin manager may revoke only a key whose scopes are a subset of its own.
func (h *Handler) HandleRevokeAPIKey(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}

	user, callerKey := h.requirePasskeySessionAny(w, r)
	if user == nil {
		return
	}

	// Extract the key ID from the path: /auth/api-keys/{id}.
	keyID := strings.TrimPrefix(r.URL.Path, "/auth/api-keys/")
	keyID = strings.Trim(keyID, "/")
	if keyID == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "key id is required"})
		return
	}
	if callerKey != nil && callerKey.ID != keyID {
		if !apiKeyMayManageKeys(callerKey) {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "api key requires manage:keys or admin to revoke sibling keys"})
			return
		}
		if !apiKeyHasScope(callerKey.Scopes, "admin") {
			keys, err := h.store.ListAPIKeys(r.Context(), user.ID)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to authorize api key revocation"})
				return
			}
			var target *APIKey
			for i := range keys {
				if keys[i].ID == keyID {
					target = &keys[i]
					break
				}
			}
			if target == nil {
				writeJSON(w, http.StatusNotFound, errorResponse{Error: "api key not found"})
				return
			}
			if !apiKeyScopeSubset(target.Scopes, callerKey.Scopes) {
				writeJSON(w, http.StatusForbidden, errorResponse{Error: "api key cannot revoke a key with broader scopes"})
				return
			}
		}
	}

	if err := h.store.RevokeAPIKey(r.Context(), user.ID, keyID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, errorResponse{Error: "api key not found"})
			return
		}
		log.Printf("[auth] operation=revoke_api_key user_id=%s key_id=%s result=error error=%q", user.ID, keyID, err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to revoke api key"})
		return
	}

	log.Printf("[auth] operation=revoke_api_key user_id=%s key_id=%s result=success", user.ID, keyID)
	w.WriteHeader(http.StatusNoContent)
}
