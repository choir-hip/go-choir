package platform

// The Shows "Connect YouTube" grant, server side (red: auth/session-adjacent
// credential custody and provider calls). See internal/youtubeoauth for the
// Google client and docs/changes/2026-12-19-shows-youtube-oauth-server.md.
//
// Boundaries kept here:
//   - the grant is separate from Choir sign-in: no Choir token is ever a Google
//     token or the reverse;
//   - a connect transaction is bound to the owner and to a session binding (a
//     server-issued secret only the starting client holds; the access JWT
//     carries no stable session id, because refresh rotates it), with a PKCE
//     S256 verifier and a single-use state;
//   - the callback stages a single-use completion handle; redemption needs the
//     same owner and the same binding, and any mismatch burns the handle;
//   - the refresh token is sealed per owner and epoch; access tokens live only
//     in this process's memory and in no response, log or error;
//   - every cached provider row is scoped to (owner, grant_epoch) with a hard
//     expires_at = fetched_at + 30 days that no read, view or failed refresh
//     moves.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/youtubeoauth"
)

const (
	// YouTubePathPrefix is the corpusd prefix the proxy forwards to. Every route
	// requires the trusted internal caller; all but the callback also require
	// the proxy's X-Authenticated-User.
	YouTubePathPrefix = "/internal/platform/youtube/"

	youtubeMaxBody          = 4096
	youtubeMaxOpenStates    = 5
	youtubeSweepInterval    = time.Hour
	youtubeReceiptRetention = 30 * 24 * time.Hour
	youtubeAccessSkew       = 60 * time.Second
	youtubeRevokeDeadline   = 15 * time.Second
	youtubeLatestFreshTTL   = 15 * time.Minute
	youtubeSearchFreshTTL   = 10 * time.Minute
)

// ytError is an answer the handler returns to the proxy: a status and a code.
type ytError struct {
	Status int
	Code   string
}

func (e *ytError) Error() string { return e.Code }

func ytErr(status int, code string) *ytError { return &ytError{Status: status, Code: code} }

type ytAccessToken struct {
	epoch   int64
	token   string
	expires time.Time
}

// YouTubeService holds the grant logic. cfg is nil when the server has no
// client credentials: every route then answers not_configured.
type YouTubeService struct {
	store *Store
	cfg   *youtubeoauth.Config
	now   func() time.Time

	mu     sync.Mutex
	tokens map[string]ytAccessToken // owner -> access token (memory only)
}

// NewYouTubeService makes the service. cfg may be nil.
func NewYouTubeService(store *Store, cfg *youtubeoauth.Config) (*YouTubeService, error) {
	if cfg != nil {
		if err := cfg.Validate(); err != nil {
			return nil, err
		}
	}
	return &YouTubeService{store: store, cfg: cfg, now: func() time.Time { return time.Now().UTC() }, tokens: map[string]ytAccessToken{}}, nil
}

// Configured reports whether client credentials are present.
func (s *YouTubeService) Configured() bool { return s != nil && s.cfg != nil }

func (s *YouTubeService) db() *sql.DB { return s.store.corpus() }

// ytGrant is one owner's grant row.
type ytGrant struct {
	Owner        string
	Epoch        int64
	Active       bool
	Nonce        []byte
	Cipher       []byte
	ChannelID    string
	ChannelTitle string
	ConnectedAt  *time.Time
	LastRead     *time.Time
	ExpiresAt    *time.Time
}

func ytNullTime(n sql.NullTime) *time.Time {
	if !n.Valid {
		return nil
	}
	t := n.Time.UTC()
	return &t
}

func (s *YouTubeService) loadGrant(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, owner string) (*ytGrant, error) {
	var g ytGrant
	var state string
	var connected, last, expires sql.NullTime
	err := q.QueryRowContext(ctx, `SELECT owner_id, grant_epoch, state, refresh_nonce, refresh_ciphertext, channel_id, channel_title, connected_at, last_provider_read_at, expires_at FROM youtube_grants WHERE owner_id = ?`, owner).
		Scan(&g.Owner, &g.Epoch, &state, &g.Nonce, &g.Cipher, &g.ChannelID, &g.ChannelTitle, &connected, &last, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	g.Active = state == "active"
	g.ConnectedAt, g.LastRead, g.ExpiresAt = ytNullTime(connected), ytNullTime(last), ytNullTime(expires)
	return &g, nil
}

// activeGrant returns the owner's live grant. A grant past its day-30 expiry
// is purged here, on the read, even before the sweep runs.
func (s *YouTubeService) activeGrant(ctx context.Context, owner string) (*ytGrant, error) {
	g, err := s.loadGrant(ctx, s.db(), owner)
	if err != nil {
		return nil, ytErr(http.StatusInternalServerError, "youtube_store_failed")
	}
	if g == nil || !g.Active {
		return nil, ytErr(http.StatusUnauthorized, "youtube_not_connected")
	}
	if g.ExpiresAt == nil || !s.now().Before(*g.ExpiresAt) {
		_ = s.revokeLocal(ctx, owner, g.Epoch, "expired", true)
		return nil, ytErr(http.StatusUnauthorized, "youtube_expired")
	}
	return g, nil
}

// --- status ---

// YouTubeStatus is the answer to GET status. It never carries a credential.
type YouTubeStatus struct {
	Configured      bool   `json:"configured"`
	Connected       bool   `json:"connected"`
	GrantEpoch      int64  `json:"grant_epoch"`
	ChannelTitle    string `json:"channel_title,omitempty"`
	ChannelID       string `json:"channel_id,omitempty"`
	ConnectedAt     string `json:"connected_at,omitempty"`
	ExpiresAt       string `json:"expires_at,omitempty"`
	LastRefreshedAt string `json:"last_refreshed_at,omitempty"`
}

func ytTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// Status reports the connection.
func (s *YouTubeService) Status(ctx context.Context, owner string) (*YouTubeStatus, error) {
	st := &YouTubeStatus{Configured: s.Configured()}
	if !st.Configured {
		return st, nil
	}
	g, err := s.loadGrant(ctx, s.db(), owner)
	if err != nil {
		return nil, ytErr(http.StatusInternalServerError, "youtube_store_failed")
	}
	if g == nil {
		return st, nil
	}
	st.GrantEpoch = g.Epoch
	if !g.Active {
		return st, nil
	}
	if g.ExpiresAt == nil || !s.now().Before(*g.ExpiresAt) {
		_ = s.revokeLocal(ctx, owner, g.Epoch, "expired", true)
		if g2, err := s.loadGrant(ctx, s.db(), owner); err == nil && g2 != nil {
			st.GrantEpoch = g2.Epoch
		}
		return st, nil
	}
	st.Connected = true
	st.ChannelID, st.ChannelTitle = g.ChannelID, g.ChannelTitle
	st.ConnectedAt, st.ExpiresAt, st.LastRefreshedAt = ytTime(g.ConnectedAt), ytTime(g.ExpiresAt), ytTime(g.LastRead)
	return st, nil
}

// --- connect: start ---

// YouTubeStartResponse is the answer to connect/start. SessionBinding is the
// secret only this client holds; it must come back with the completion handle.
type YouTubeStartResponse struct {
	AuthorizeURL   string `json:"authorize_url"`
	ExpiresAt      string `json:"expires_at"`
	SessionBinding string `json:"session_binding"`
}

// Start opens a connect transaction for the owner.
func (s *YouTubeService) Start(ctx context.Context, owner, returnTarget, clientState string) (*YouTubeStartResponse, error) {
	if !s.Configured() {
		return nil, ytErr(http.StatusServiceUnavailable, "not_configured")
	}
	if clientState != "" && !youtubeClientState.MatchString(clientState) {
		return nil, ytErr(http.StatusBadRequest, "youtube_bad_request")
	}
	if returnTarget == "" {
		returnTarget = "web"
	}
	if _, ok := s.cfg.ReturnURL(returnTarget); !ok {
		return nil, ytErr(http.StatusBadRequest, "youtube_bad_return_target")
	}
	state, err := youtubeoauth.RandomToken()
	if err != nil {
		return nil, ytErr(http.StatusInternalServerError, "youtube_random_failed")
	}
	verifier, err := youtubeoauth.NewVerifier()
	if err != nil {
		return nil, ytErr(http.StatusInternalServerError, "youtube_random_failed")
	}
	binding, err := youtubeoauth.RandomToken()
	if err != nil {
		return nil, ytErr(http.StatusInternalServerError, "youtube_random_failed")
	}
	stateHash := youtubeoauth.Hash(state)
	nonce, ct, err := youtubeoauth.Seal(s.cfg.TokenKey, owner, "pkce-verifier", stateHash, []byte(verifier))
	if err != nil {
		return nil, ytErr(http.StatusInternalServerError, "youtube_seal_failed")
	}
	now := s.now()
	expires := now.Add(youtubeoauth.StateTTL)
	db := s.db()
	if _, err := db.ExecContext(ctx, `DELETE FROM youtube_oauth_states WHERE owner_id = ? AND (expires_at <= ? OR consumed_at IS NOT NULL)`, owner, now); err != nil {
		return nil, ytErr(http.StatusInternalServerError, "youtube_store_failed")
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO youtube_oauth_states (state_hash, owner_id, session_binding_hash, return_target, client_state, verifier_nonce, verifier_ciphertext, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		stateHash, owner, youtubeoauth.Hash(binding), returnTarget, clientState, nonce, ct, now, expires); err != nil {
		return nil, ytErr(http.StatusInternalServerError, "youtube_store_failed")
	}
	// Bound what one account can leave open.
	if _, err := db.ExecContext(ctx, `DELETE FROM youtube_oauth_states WHERE state_hash IN (SELECT state_hash FROM youtube_oauth_states WHERE owner_id = ? ORDER BY created_at DESC, state_hash OFFSET ?)`, owner, youtubeMaxOpenStates); err != nil {
		return nil, ytErr(http.StatusInternalServerError, "youtube_store_failed")
	}
	return &YouTubeStartResponse{AuthorizeURL: s.cfg.AuthorizeURL(state, youtubeoauth.Challenge(verifier)), ExpiresAt: expires.Format(time.RFC3339), SessionBinding: binding}, nil
}

// The client nonce is independent of Google's one-use state and the secret binding.
var youtubeClientState = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// --- connect: callback ---

// YouTubeCallbackResponse tells the proxy where to send the browser.
type YouTubeCallbackResponse struct {
	RedirectTo string `json:"redirect_to"`
}

func validOpaque(v string, max int) bool {
	if v == "" || len(v) > max {
		return false
	}
	for _, r := range v {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.', r == '/', r == '~':
		default:
			return false
		}
	}
	return true
}

// Callback handles Google's redirect. A bad or replayed state is an error the
// proxy shows as JSON (the return target is unknown); everything after the
// state is consumed is a redirect to the allowlisted return target.
func (s *YouTubeService) Callback(ctx context.Context, q url.Values) (*YouTubeCallbackResponse, error) {
	if !s.Configured() {
		return nil, ytErr(http.StatusServiceUnavailable, "not_configured")
	}
	state := q.Get("state")
	if !validOpaque(state, 128) {
		return nil, ytErr(http.StatusBadRequest, "youtube_invalid_state")
	}
	now := s.now()
	stateHash := youtubeoauth.Hash(state)
	db := s.db()
	var owner, bindingHash, target, clientState string
	var vnonce, vct []byte
	// The single atomic consume: a replay, an expired state or an unknown
	// state matches no row.
	err := db.QueryRowContext(ctx, `UPDATE youtube_oauth_states SET consumed_at = ? WHERE state_hash = ? AND consumed_at IS NULL AND expires_at > ? RETURNING owner_id, session_binding_hash, return_target, client_state, verifier_nonce, verifier_ciphertext`,
		now, stateHash, now).Scan(&owner, &bindingHash, &target, &clientState, &vnonce, &vct)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ytErr(http.StatusBadRequest, "youtube_invalid_state")
	}
	if err != nil {
		return nil, ytErr(http.StatusInternalServerError, "youtube_store_failed")
	}
	back, ok := s.cfg.ReturnURL(target)
	if ok && clientState != "" {
		back = youtubeoauth.AppendQuery(back, "state", clientState)
	}
	if !ok {
		_, _ = db.ExecContext(ctx, `DELETE FROM youtube_oauth_states WHERE state_hash = ?`, stateHash)
		return nil, ytErr(http.StatusBadRequest, "youtube_invalid_state")
	}
	fail := func(code string) (*YouTubeCallbackResponse, error) {
		_, _ = db.ExecContext(ctx, `DELETE FROM youtube_oauth_states WHERE state_hash = ?`, stateHash)
		return &YouTubeCallbackResponse{RedirectTo: youtubeoauth.AppendQuery(back, "youtube_connect_error", code)}, nil
	}
	if q.Get("error") != "" {
		if q.Get("error") == "access_denied" {
			return fail("access_denied")
		}
		return fail("failed")
	}
	code := q.Get("code")
	if code == "" || len(code) > 2048 {
		return fail("failed")
	}
	verifier, err := youtubeoauth.Open(s.cfg.TokenKey, owner, "pkce-verifier", stateHash, vnonce, vct)
	if err != nil {
		return fail("failed")
	}
	tok, err := s.cfg.Exchange(ctx, code, string(verifier))
	if err != nil {
		return fail("exchange_failed")
	}
	// A grant that carries anything but the read-only scope is refused and
	// revoked at once.
	if !youtubeoauth.ScopeOK(tok.Scope) {
		s.revokeQuiet(ctx, tok)
		return fail("scope")
	}
	if tok.RefreshToken == "" {
		s.revokeQuiet(ctx, tok)
		return fail("no_refresh_token")
	}
	ch, err := s.cfg.Channel(ctx, tok.AccessToken)
	if err != nil {
		s.revokeQuiet(ctx, tok)
		return fail("identity_failed")
	}
	handle, err := youtubeoauth.RandomToken()
	if err != nil {
		s.revokeQuiet(ctx, tok)
		return fail("failed")
	}
	handleHash := youtubeoauth.Hash(handle)
	nonce, ct, err := youtubeoauth.Seal(s.cfg.TokenKey, owner, "staged-refresh", handleHash, []byte(tok.RefreshToken))
	if err != nil {
		s.revokeQuiet(ctx, tok)
		return fail("failed")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		s.revokeQuiet(ctx, tok)
		return fail("failed")
	}
	defer func() { _ = tx.Rollback() }()
	// One outstanding completion per owner; the state is done.
	if _, err := tx.ExecContext(ctx, `DELETE FROM youtube_completions WHERE owner_id = ?`, owner); err != nil {
		s.revokeQuiet(ctx, tok)
		return fail("failed")
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO youtube_completions (handle_hash, owner_id, session_binding_hash, refresh_nonce, refresh_ciphertext, channel_id, channel_title, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		handleHash, owner, bindingHash, nonce, ct, ch.ChannelID, ch.Title, now, now.Add(youtubeoauth.HandleTTL)); err != nil {
		s.revokeQuiet(ctx, tok)
		return fail("failed")
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM youtube_oauth_states WHERE state_hash = ?`, stateHash); err != nil {
		s.revokeQuiet(ctx, tok)
		return fail("failed")
	}
	if err := tx.Commit(); err != nil {
		s.revokeQuiet(ctx, tok)
		return fail("failed")
	}
	return &YouTubeCallbackResponse{RedirectTo: youtubeoauth.AppendQuery(back, "youtube_connect", handle)}, nil
}

// revokeQuiet revokes a token we will not keep, ignoring the outcome.
func (s *YouTubeService) revokeQuiet(ctx context.Context, tok *youtubeoauth.Token) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), youtubeRevokeDeadline)
	defer cancel()
	t := tok.RefreshToken
	if t == "" {
		t = tok.AccessToken
	}
	_ = s.cfg.Revoke(rctx, t)
}

// --- connect: inspect and redeem ---

// YouTubeCompletionRequest names a staged handle and proves the starting
// client with its session binding.
type YouTubeCompletionRequest struct {
	Handle           string `json:"handle"`
	SessionBinding   string `json:"session_binding"`
	ConfirmChannelID string `json:"confirm_channel_id,omitempty"`
}

// YouTubeInspectResponse names the channel behind a staged handle.
type YouTubeInspectResponse struct {
	ChannelID    string `json:"channel_id"`
	ChannelTitle string `json:"channel_title"`
	ExpiresAt    string `json:"expires_at"`
}

type ytCompletion struct {
	owner, bindingHash, channelID, channelTitle string
	nonce, cipher                               []byte
	expires                                     time.Time
}

// checkCompletion reads the staged row and decides. Any mismatch (unknown is
// not one) burns the handle.
func (s *YouTubeService) checkCompletion(ctx context.Context, owner string, req YouTubeCompletionRequest, consume bool) (*ytCompletion, *ytError) {
	if !validOpaque(req.Handle, 128) || !validOpaque(req.SessionBinding, 128) {
		return nil, ytErr(http.StatusBadRequest, "youtube_bad_request")
	}
	hh := youtubeoauth.Hash(req.Handle)
	db := s.db()
	var c ytCompletion
	var row *sql.Row
	if consume {
		row = db.QueryRowContext(ctx, `DELETE FROM youtube_completions WHERE handle_hash = ? RETURNING owner_id, session_binding_hash, channel_id, channel_title, refresh_nonce, refresh_ciphertext, expires_at`, hh)
	} else {
		row = db.QueryRowContext(ctx, `SELECT owner_id, session_binding_hash, channel_id, channel_title, refresh_nonce, refresh_ciphertext, expires_at FROM youtube_completions WHERE handle_hash = ?`, hh)
	}
	if err := row.Scan(&c.owner, &c.bindingHash, &c.channelID, &c.channelTitle, &c.nonce, &c.cipher, &c.expires); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ytErr(http.StatusNotFound, "youtube_handle_invalid")
		}
		return nil, ytErr(http.StatusInternalServerError, "youtube_store_failed")
	}
	burn := func() {
		if !consume {
			_, _ = db.ExecContext(ctx, `DELETE FROM youtube_completions WHERE handle_hash = ?`, hh)
		}
	}
	if !youtubeoauth.ConstantTimeEqual(c.owner, owner) || !youtubeoauth.ConstantTimeEqual(c.bindingHash, youtubeoauth.Hash(req.SessionBinding)) {
		burn()
		return nil, ytErr(http.StatusForbidden, "youtube_handle_forbidden")
	}
	if !s.now().Before(c.expires) {
		burn()
		return nil, ytErr(http.StatusGone, "youtube_handle_expired")
	}
	if req.ConfirmChannelID != "" && req.ConfirmChannelID != c.channelID {
		burn()
		return nil, ytErr(http.StatusConflict, "youtube_channel_mismatch")
	}
	return &c, nil
}

// Inspect shows which channel a handle would connect, without attaching it.
func (s *YouTubeService) Inspect(ctx context.Context, owner string, req YouTubeCompletionRequest) (*YouTubeInspectResponse, error) {
	if !s.Configured() {
		return nil, ytErr(http.StatusServiceUnavailable, "not_configured")
	}
	c, e := s.checkCompletion(ctx, owner, req, false)
	if e != nil {
		return nil, e
	}
	return &YouTubeInspectResponse{ChannelID: c.channelID, ChannelTitle: c.channelTitle, ExpiresAt: c.expires.UTC().Format(time.RFC3339)}, nil
}

// Redeem attaches the staged grant to the owner: the credential is re-sealed
// for the new epoch, older epochs' cache is purged in the same transaction.
func (s *YouTubeService) Redeem(ctx context.Context, owner string, req YouTubeCompletionRequest) (*YouTubeStatus, error) {
	if !s.Configured() {
		return nil, ytErr(http.StatusServiceUnavailable, "not_configured")
	}
	c, e := s.checkCompletion(ctx, owner, req, true)
	if e != nil {
		return nil, e
	}
	refresh, err := youtubeoauth.Open(s.cfg.TokenKey, owner, "staged-refresh", youtubeoauth.Hash(req.Handle), c.nonce, c.cipher)
	if err != nil {
		return nil, ytErr(http.StatusInternalServerError, "youtube_seal_failed")
	}
	now := s.now()
	db := s.db()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, ytErr(http.StatusInternalServerError, "youtube_store_failed")
	}
	defer func() { _ = tx.Rollback() }()
	var oldEpoch int64
	var oldState string
	var oldNonce, oldCipher []byte
	err = tx.QueryRowContext(ctx, `SELECT grant_epoch, state, refresh_nonce, refresh_ciphertext FROM youtube_grants WHERE owner_id = ? FOR UPDATE`, owner).Scan(&oldEpoch, &oldState, &oldNonce, &oldCipher)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, ytErr(http.StatusInternalServerError, "youtube_store_failed")
	}
	epoch := oldEpoch + 1
	nonce, ct, err := youtubeoauth.Seal(s.cfg.TokenKey, owner, "grant-refresh", strconv.FormatInt(epoch, 10), refresh)
	if err != nil {
		return nil, ytErr(http.StatusInternalServerError, "youtube_seal_failed")
	}
	expires := now.Add(youtubeoauth.DataTTL)
	if _, err := tx.ExecContext(ctx, `INSERT INTO youtube_grants (owner_id, grant_epoch, state, refresh_nonce, refresh_ciphertext, channel_id, channel_title, connected_at, last_provider_read_at, expires_at, updated_at)
		VALUES (?, ?, 'active', ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (owner_id) DO UPDATE SET grant_epoch = excluded.grant_epoch, state = 'active', refresh_nonce = excluded.refresh_nonce, refresh_ciphertext = excluded.refresh_ciphertext, channel_id = excluded.channel_id, channel_title = excluded.channel_title, connected_at = excluded.connected_at, last_provider_read_at = excluded.last_provider_read_at, expires_at = excluded.expires_at, updated_at = excluded.updated_at`,
		owner, epoch, nonce, ct, c.channelID, c.channelTitle, now, now, expires, now); err != nil {
		return nil, ytErr(http.StatusInternalServerError, "youtube_store_failed")
	}
	// A reconnect replaces the old grant: nothing from an older epoch survives.
	if _, err := tx.ExecContext(ctx, `DELETE FROM youtube_cache WHERE owner_id = ?`, owner); err != nil {
		return nil, ytErr(http.StatusInternalServerError, "youtube_store_failed")
	}
	if err := tx.Commit(); err != nil {
		return nil, ytErr(http.StatusInternalServerError, "youtube_store_failed")
	}
	s.dropToken(owner)
	if oldState == "active" && len(oldCipher) > 0 {
		// The replaced credential is revoked upstream, best effort.
		if old, err := youtubeoauth.Open(s.cfg.TokenKey, owner, "grant-refresh", strconv.FormatInt(oldEpoch, 10), oldNonce, oldCipher); err == nil {
			rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), youtubeRevokeDeadline)
			_ = s.cfg.Revoke(rctx, string(old))
			cancel()
		}
	}
	return s.Status(ctx, owner)
}

// --- disconnect and local revocation ---

func (s *YouTubeService) dropToken(owner string) {
	s.mu.Lock()
	delete(s.tokens, owner)
	s.mu.Unlock()
}

// Disconnect revokes upstream (best effort), bumps the epoch, deletes the
// stored credential and purges every cached provider row and every pending
// transaction of the owner at once.
func (s *YouTubeService) Disconnect(ctx context.Context, owner string) error {
	if !s.Configured() {
		return ytErr(http.StatusServiceUnavailable, "not_configured")
	}
	if err := s.revokeLocal(ctx, owner, 0, "disconnect", true); err != nil {
		return ytErr(http.StatusInternalServerError, "youtube_store_failed")
	}
	return nil
}

// revokeLocal ends the owner's grant. expectEpoch 0 means "the current grant
// and every pending transaction" (an explicit disconnect); a non-zero epoch
// ends only that grant, so a stale failure cannot kill a newer connection.
// upstream asks for a best-effort Google revoke first (the credential is gone
// afterwards, so a failed upstream revoke cannot be retried; the receipt says
// so). A cleanup receipt is written either way and verified once the rows are
// gone.
func (s *YouTubeService) revokeLocal(ctx context.Context, owner string, expectEpoch int64, reason string, upstream bool) error {
	ctx = context.WithoutCancel(ctx)
	db := s.db()
	g, err := s.loadGrant(ctx, db, owner)
	if err != nil {
		return err
	}
	upstreamDone := !upstream // an already-dead grant needs no upstream call
	if g != nil && g.Active && (expectEpoch == 0 || g.Epoch == expectEpoch) && upstream && s.cfg != nil && len(g.Cipher) > 0 {
		if rt, err := youtubeoauth.Open(s.cfg.TokenKey, owner, "grant-refresh", strconv.FormatInt(g.Epoch, 10), g.Nonce, g.Cipher); err == nil {
			rctx, cancel := context.WithTimeout(ctx, youtubeRevokeDeadline)
			upstreamDone = s.cfg.Revoke(rctx, string(rt)) == nil
			cancel()
		}
	}
	now := s.now()
	receipt, err := youtubeoauth.RandomToken()
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	epoch := expectEpoch
	if g != nil {
		if expectEpoch == 0 {
			epoch = g.Epoch
		}
		if g.Active && g.Epoch == epoch {
			if _, err := tx.ExecContext(ctx, `UPDATE youtube_grants SET state = 'revoked', grant_epoch = grant_epoch + 1, refresh_nonce = NULL, refresh_ciphertext = NULL, channel_id = '', channel_title = '', connected_at = NULL, last_provider_read_at = NULL, expires_at = NULL, updated_at = ? WHERE owner_id = ? AND state = 'active' AND grant_epoch = ?`, now, owner, epoch); err != nil {
				return err
			}
		}
	}
	if expectEpoch == 0 {
		for _, t := range []string{"youtube_cache", "youtube_oauth_states", "youtube_completions"} {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+t+` WHERE owner_id = ?`, owner); err != nil {
				return err
			}
		}
	} else if _, err := tx.ExecContext(ctx, `DELETE FROM youtube_cache WHERE owner_id = ? AND grant_epoch <= ?`, owner, epoch); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO youtube_cleanup_receipts (receipt_id, owner_id, grant_epoch, reason, upstream_revoked, created_at) VALUES (?, ?, ?, ?, ?, ?)`, receipt, owner, epoch, reason, upstreamDone, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.dropToken(owner)
	s.verifyReceipt(ctx, receipt, owner, expectEpoch, epoch)
	log.Printf("corpusd: youtube op=revoke_local reason=%s upstream_revoked=%t", reason, upstreamDone)
	return nil
}

// verifyReceipt marks a receipt verified once the owner's rows are gone.
func (s *YouTubeService) verifyReceipt(ctx context.Context, receipt, owner string, expectEpoch, epoch int64) {
	var left int64
	q, args := `SELECT COUNT(*) FROM youtube_cache WHERE owner_id = ?`, []any{owner}
	if expectEpoch != 0 {
		q, args = q+` AND grant_epoch <= ?`, append(args, epoch)
	}
	if err := s.db().QueryRowContext(ctx, q, args...).Scan(&left); err != nil || left != 0 {
		return
	}
	_, _ = s.db().ExecContext(ctx, `UPDATE youtube_cleanup_receipts SET verified_at = ? WHERE receipt_id = ?`, s.now(), receipt)
}

// --- tokens and reads ---

func (s *YouTubeService) accessToken(ctx context.Context, g *ytGrant, force bool) (string, error) {
	now := s.now()
	if !force {
		s.mu.Lock()
		c, ok := s.tokens[g.Owner]
		s.mu.Unlock()
		if ok && c.epoch == g.Epoch && now.Add(youtubeAccessSkew).Before(c.expires) {
			return c.token, nil
		}
	}
	rt, err := youtubeoauth.Open(s.cfg.TokenKey, g.Owner, "grant-refresh", strconv.FormatInt(g.Epoch, 10), g.Nonce, g.Cipher)
	if err != nil {
		return "", &youtubeoauth.UpstreamError{Kind: youtubeoauth.ErrTransient, Reason: "unsealed"}
	}
	tok, err := s.cfg.Refresh(ctx, string(rt))
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	s.tokens[g.Owner] = ytAccessToken{epoch: g.Epoch, token: tok.AccessToken, expires: now.Add(tok.ExpiresIn)}
	s.mu.Unlock()
	return tok.AccessToken, nil
}

type ytFetch func(ctx context.Context, cfg *youtubeoauth.Config, token string) (any, error)

// read runs one typed read for the owner: live from Google when it can, else
// the last cached row that has not reached its day-30 expiry.
func (s *YouTubeService) read(ctx context.Context, owner, cacheKey string, fetch ytFetch) ([]byte, error) {
	return s.readWithFreshness(ctx, owner, cacheKey, 0, fetch)
}

// readWithFreshness is read, optionally serving a fresh unexpired cached row
// without calling Google when fetched_at + freshTTL > now. It never extends
// expires_at on a cache hit.
func (s *YouTubeService) readWithFreshness(ctx context.Context, owner, cacheKey string, freshTTL time.Duration, fetch ytFetch) ([]byte, error) {
	if !s.Configured() {
		return nil, ytErr(http.StatusServiceUnavailable, "not_configured")
	}
	g, err := s.activeGrant(ctx, owner)
	if err != nil {
		return nil, err
	}
	if freshTTL > 0 {
		var cached string
		var fetched time.Time
		now := s.now()
		if err := s.db().QueryRowContext(ctx, `SELECT body, fetched_at FROM youtube_cache WHERE owner_id = ? AND grant_epoch = ? AND cache_key = ? AND expires_at > ?`,
			g.Owner, g.Epoch, cacheKey, now).Scan(&cached, &fetched); err == nil {
			if now.Sub(fetched) < freshTTL {
				return envelope([]byte(cached), fetched, false), nil
			}
		}
	}
	var result any
	var upErr error
	force := false
	for attempt := 0; attempt < 2; attempt++ {
		var tok string
		tok, upErr = s.accessToken(ctx, g, force)
		if upErr == nil {
			result, upErr = fetch(ctx, s.cfg, tok)
		}
		if upErr == nil || !errors.Is(upErr, youtubeoauth.ErrUnauthorized) || attempt == 1 {
			break
		}
		force = true // the access token was rejected: mint one more and retry once
	}
	if upErr != nil {
		return nil, s.failRead(ctx, g, cacheKey, upErr)
	}
	body, err := json.Marshal(result)
	if err != nil {
		return nil, ytErr(http.StatusInternalServerError, "youtube_encode_failed")
	}
	now := s.now()
	db := s.db()
	if _, err := db.ExecContext(ctx, `INSERT INTO youtube_cache (owner_id, grant_epoch, cache_key, body, fetched_at, expires_at)
		SELECT CAST(? AS TEXT), CAST(? AS BIGINT), CAST(? AS TEXT), CAST(? AS TEXT), CAST(? AS TIMESTAMPTZ), CAST(? AS TIMESTAMPTZ)
		WHERE EXISTS (SELECT 1 FROM youtube_grants WHERE owner_id = ? AND grant_epoch = ? AND state = 'active')
		ON CONFLICT (owner_id, grant_epoch, cache_key) DO UPDATE SET body = excluded.body, fetched_at = excluded.fetched_at, expires_at = excluded.expires_at`,
		owner, g.Epoch, cacheKey, string(body), now, now.Add(youtubeoauth.DataTTL), owner, g.Epoch); err != nil {
		log.Printf("corpusd: youtube op=cache_write err=store")
	}
	if _, err := db.ExecContext(ctx, `UPDATE youtube_grants SET last_provider_read_at = ?, expires_at = ?, updated_at = ? WHERE owner_id = ? AND grant_epoch = ? AND state = 'active'`,
		now, now.Add(youtubeoauth.DataTTL), now, owner, g.Epoch); err != nil {
		log.Printf("corpusd: youtube op=grant_touch err=store")
	}
	return envelope(body, now, false), nil
}

func envelope(body []byte, fetched time.Time, stale bool) []byte {
	var m map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil {
		m = map[string]json.RawMessage{}
	}
	m["fetched_at"], _ = json.Marshal(fetched.UTC().Format(time.RFC3339))
	m["stale"], _ = json.Marshal(stale)
	out, _ := json.Marshal(m)
	return out
}

// failRead maps an upstream failure. A revoked grant is purged; a quota or
// transient failure falls back to an unexpired cached row.
func (s *YouTubeService) failRead(ctx context.Context, g *ytGrant, cacheKey string, upErr error) error {
	switch {
	case errors.Is(upErr, youtubeoauth.ErrInvalidGrant), errors.Is(upErr, youtubeoauth.ErrUnauthorized):
		_ = s.revokeLocal(ctx, g.Owner, g.Epoch, "invalid_grant", false)
		return ytErr(http.StatusUnauthorized, "youtube_revoked")
	case errors.Is(upErr, youtubeoauth.ErrQuota), errors.Is(upErr, youtubeoauth.ErrTransient):
		var body string
		var fetched time.Time
		err := s.db().QueryRowContext(ctx, `SELECT body, fetched_at FROM youtube_cache WHERE owner_id = ? AND grant_epoch = ? AND cache_key = ? AND expires_at > ?`, g.Owner, g.Epoch, cacheKey, s.now()).Scan(&body, &fetched)
		if err == nil {
			return &ytStale{body: envelope([]byte(body), fetched, true)}
		}
		if errors.Is(upErr, youtubeoauth.ErrQuota) {
			return ytErr(http.StatusTooManyRequests, "youtube_quota")
		}
		return ytErr(http.StatusBadGateway, "youtube_unavailable")
	case errors.Is(upErr, youtubeoauth.ErrForbidden):
		return ytErr(http.StatusForbidden, "youtube_forbidden")
	case errors.Is(upErr, youtubeoauth.ErrNotFound):
		return ytErr(http.StatusNotFound, "youtube_not_found")
	case errors.Is(upErr, youtubeoauth.ErrBadRequest):
		return ytErr(http.StatusBadRequest, "youtube_bad_request")
	}
	return ytErr(http.StatusBadGateway, "youtube_unavailable")
}

// ytStale carries a cached answer served because Google could not be reached.
type ytStale struct{ body []byte }

func (e *ytStale) Error() string { return "youtube_stale" }

// Subscriptions reads one page of subscriptions with channel statistics.
func (s *YouTubeService) Subscriptions(ctx context.Context, owner, pageToken string) ([]byte, error) {
	if pageToken != "" && !youtubeoauth.ValidPageToken(pageToken) {
		return nil, ytErr(http.StatusBadRequest, "youtube_bad_request")
	}
	return s.read(ctx, owner, "subscriptions:"+pageToken, func(c context.Context, cfg *youtubeoauth.Config, t string) (any, error) {
		return cfg.Subscriptions(c, t, pageToken)
	})
}

// Playlists reads one page of the user's playlists.
func (s *YouTubeService) Playlists(ctx context.Context, owner, pageToken string) ([]byte, error) {
	if pageToken != "" && !youtubeoauth.ValidPageToken(pageToken) {
		return nil, ytErr(http.StatusBadRequest, "youtube_bad_request")
	}
	return s.read(ctx, owner, "playlists:"+pageToken, func(c context.Context, cfg *youtubeoauth.Config, t string) (any, error) {
		return cfg.Playlists(c, t, pageToken)
	})
}

// PlaylistItems reads one page of one playlist.
func (s *YouTubeService) PlaylistItems(ctx context.Context, owner, playlistID, pageToken string) ([]byte, error) {
	if !youtubeoauth.ValidPlaylistID(playlistID) || (pageToken != "" && !youtubeoauth.ValidPageToken(pageToken)) {
		return nil, ytErr(http.StatusBadRequest, "youtube_bad_request")
	}
	return s.read(ctx, owner, "playlist-items:"+playlistID+":"+pageToken, func(c context.Context, cfg *youtubeoauth.Config, t string) (any, error) {
		return cfg.PlaylistItems(c, t, playlistID, pageToken)
	})
}

// Videos reads up to 50 videos in one call. ids must be strict 11-character
// ids; repeats are dropped and the first-seen order kept.
func (s *YouTubeService) Videos(ctx context.Context, owner string, ids []string) ([]byte, error) {
	seen := map[string]bool{}
	var clean []string
	for _, id := range ids {
		if !youtubeoauth.ValidVideoID(id) {
			return nil, ytErr(http.StatusBadRequest, "youtube_bad_request")
		}
		if !seen[id] {
			seen[id] = true
			clean = append(clean, id)
		}
	}
	if len(clean) == 0 || len(clean) > youtubeoauth.MaxVideoIDs {
		return nil, ytErr(http.StatusBadRequest, "youtube_bad_request")
	}
	return s.read(ctx, owner, "videos:"+strings.Join(clean, ","), func(c context.Context, cfg *youtubeoauth.Config, t string) (any, error) {
		return cfg.Videos(c, t, clean)
	})
}

// Latest reads a merged newest-first feed of recent uploads across the user's
// subscribed YouTube channels. Cached for youtubeLatestFreshTTL unless
// forceRefresh is true; hard day-30 TTL and disconnect purge still apply.
func (s *YouTubeService) Latest(ctx context.Context, owner string, forceRefresh bool) ([]byte, error) {
	ttl := youtubeLatestFreshTTL
	if forceRefresh {
		ttl = 0
	}
	return s.readWithFreshness(ctx, owner, "latest", ttl, func(c context.Context, cfg *youtubeoauth.Config, t string) (any, error) {
		return cfg.LatestFromSubscriptions(c, t, youtubeoauth.DefaultLatestChannels)
	})
}

// Search queries YouTube search.list for embeddable videos (100 quota units
// per uncached call; cached for youtubeSearchFreshTTL under an opaque hashed
// cache key, with hard day-30 TTL and immediate purge on disconnect).
func (s *YouTubeService) Search(ctx context.Context, owner, query, pageToken string) ([]byte, error) {
	query = strings.TrimSpace(query)
	if !youtubeoauth.ValidSearchQuery(query) || (pageToken != "" && !youtubeoauth.ValidPageToken(pageToken)) {
		return nil, ytErr(http.StatusBadRequest, "youtube_bad_request")
	}
	cacheKey := "search:" + youtubeoauth.Hash(strings.ToLower(query)+"\x00"+pageToken)
	return s.readWithFreshness(ctx, owner, cacheKey, youtubeSearchFreshTTL, func(c context.Context, cfg *youtubeoauth.Config, t string) (any, error) {
		return cfg.Search(c, t, query, pageToken)
	})
}

// --- expiry sweep and account purge ---

// PurgeExpired deletes every row at or past its expiry, ends grants past day
// 30, and retries unverified cleanups. It is also what the reads enforce
// before it runs.
func (s *YouTubeService) PurgeExpired(ctx context.Context) error {
	if s == nil || s.store == nil {
		return nil
	}
	now := s.now()
	db := s.db()
	var errs []error
	for _, q := range []string{
		`DELETE FROM youtube_cache WHERE expires_at <= ?`,
		`DELETE FROM youtube_oauth_states WHERE expires_at <= ?`,
		`DELETE FROM youtube_completions WHERE expires_at <= ?`,
	} {
		if _, err := db.ExecContext(ctx, q, now); err != nil {
			errs = append(errs, err)
		}
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM youtube_cleanup_receipts WHERE verified_at IS NOT NULL AND verified_at <= ?`, now.Add(-youtubeReceiptRetention)); err != nil {
		errs = append(errs, err)
	}
	rows, err := db.QueryContext(ctx, `SELECT owner_id, grant_epoch FROM youtube_grants WHERE state = 'active' AND expires_at <= ?`, now)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	type due struct {
		owner string
		epoch int64
	}
	var dues []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.owner, &d.epoch); err == nil {
			dues = append(dues, d)
		}
	}
	_ = rows.Close()
	for _, d := range dues {
		if s.cfg != nil {
			if err := s.revokeLocal(ctx, d.owner, d.epoch, "expired", true); err != nil {
				errs = append(errs, err)
			}
		} else if _, err := db.ExecContext(ctx, `UPDATE youtube_grants SET state = 'revoked', grant_epoch = grant_epoch + 1, refresh_nonce = NULL, refresh_ciphertext = NULL, channel_id = '', channel_title = '', connected_at = NULL, last_provider_read_at = NULL, expires_at = NULL, updated_at = ? WHERE owner_id = ? AND state = 'active' AND grant_epoch = ?`, now, d.owner, d.epoch); err != nil {
			errs = append(errs, err)
		}
	}
	// Retry any cleanup that was not verified.
	pending, err := db.QueryContext(ctx, `SELECT receipt_id, owner_id, grant_epoch FROM youtube_cleanup_receipts WHERE verified_at IS NULL`)
	if err == nil {
		type pend struct {
			id, owner string
			epoch     int64
		}
		var ps []pend
		for pending.Next() {
			var p pend
			if err := pending.Scan(&p.id, &p.owner, &p.epoch); err == nil {
				ps = append(ps, p)
			}
		}
		_ = pending.Close()
		for _, p := range ps {
			if _, err := db.ExecContext(ctx, `DELETE FROM youtube_cache WHERE owner_id = ? AND grant_epoch <= ?`, p.owner, p.epoch); err != nil {
				errs = append(errs, err)
				continue
			}
			s.verifyReceipt(ctx, p.id, p.owner, p.epoch, p.epoch)
		}
	}
	return errors.Join(errs...)
}

// StartSweep runs the sweep once at boot and then hourly until ctx ends.
func (s *YouTubeService) StartSweep(ctx context.Context) {
	if s == nil || s.store == nil {
		return
	}
	go func() {
		t := time.NewTicker(youtubeSweepInterval)
		defer t.Stop()
		for {
			if err := s.PurgeExpired(ctx); err != nil {
				log.Printf("corpusd: youtube op=sweep err=store")
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// PurgeOwner is the account deletion: the credential is revoked upstream (best
// effort) and every row of every youtube table for the owner is deleted.
func (s *YouTubeService) PurgeOwner(ctx context.Context, owner string) (int64, error) {
	if s != nil && s.cfg != nil {
		if g, err := s.loadGrant(ctx, s.db(), owner); err == nil && g != nil && g.Active && len(g.Cipher) > 0 {
			if rt, err := youtubeoauth.Open(s.cfg.TokenKey, owner, "grant-refresh", strconv.FormatInt(g.Epoch, 10), g.Nonce, g.Cipher); err == nil {
				rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), youtubeRevokeDeadline)
				_ = s.cfg.Revoke(rctx, string(rt))
				cancel()
			}
		}
		s.dropToken(owner)
	}
	return purgeYouTubeRows(ctx, s.dbOrNil(), owner)
}

func (s *YouTubeService) dbOrNil() *sql.DB {
	if s == nil || s.store == nil {
		return nil
	}
	return s.db()
}

// purgeYouTubeRows deletes every youtube row naming the owner.
func purgeYouTubeRows(ctx context.Context, db *sql.DB, owner string) (int64, error) {
	if db == nil {
		return 0, nil
	}
	var total int64
	var errs []error
	for _, t := range youtubeTables {
		res, err := db.ExecContext(ctx, `DELETE FROM `+t+` WHERE owner_id = ?`, owner)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", t, err))
			continue
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, errors.Join(errs...)
}

// --- HTTP ---

// HandleYouTube serves YouTubePathPrefix. The proxy authenticates the Choir
// session and sends X-Authenticated-User; corpusd accepts only the proxy's
// host-internal credential. Every answer is no-store.
func (h *Handler) HandleYouTube(w http.ResponseWriter, r *http.Request) {
	hd := w.Header()
	hd.Set("Cache-Control", "no-store, private")
	hd.Set("Pragma", "no-cache")
	hd.Set("Referrer-Policy", "no-referrer")
	hd.Set("X-Content-Type-Options", "nosniff")
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	svc := h.youtube
	route := strings.TrimPrefix(r.URL.Path, YouTubePathPrefix)
	methods := map[string]string{
		"status": http.MethodGet, "connect/start": http.MethodPost, "connect/callback": http.MethodGet,
		"connect/inspect": http.MethodPost, "connect/redeem": http.MethodPost, "disconnect": http.MethodPost,
		"subscriptions": http.MethodGet, "playlists": http.MethodGet, "playlist-items": http.MethodGet, "videos": http.MethodGet,
		"latest": http.MethodGet, "search": http.MethodGet,
	}
	want, known := methods[route]
	if !known {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	if r.Method != want {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	reply := func(v any, err error) {
		var stale *ytStale
		var ye *ytError
		switch {
		case err == nil:
			writeJSON(w, http.StatusOK, v)
		case errors.As(err, &stale):
			hd.Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(stale.body)
		case errors.As(err, &ye):
			body := map[string]any{"error": ye.Code}
			if ye.Code == "not_configured" {
				body["configured"] = false
			}
			writeJSON(w, ye.Status, body)
		default:
			log.Printf("corpusd: youtube op=%s err=internal", route)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "youtube_failed"})
		}
	}
	rawBytes := func(b []byte, err error) {
		if err != nil {
			reply(nil, err)
			return
		}
		hd.Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(b)
	}
	if route == "status" && !svc.Configured() {
		// A client can always ask whether the feature exists.
		if strings.TrimSpace(r.Header.Get("X-Authenticated-User")) == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "sign_in_required"})
			return
		}
		writeJSON(w, http.StatusOK, YouTubeStatus{Configured: false})
		return
	}
	if !svc.Configured() {
		reply(nil, ytErr(http.StatusServiceUnavailable, "not_configured"))
		return
	}
	if route == "connect/callback" {
		resp, err := svc.Callback(r.Context(), r.URL.Query())
		reply(resp, err)
		return
	}
	owner := strings.TrimSpace(r.Header.Get("X-Authenticated-User"))
	if owner == "" || len(owner) > podcastMaxUserIDBytes {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "sign_in_required"})
		return
	}
	q := r.URL.Query()
	switch route {
	case "status":
		st, err := svc.Status(r.Context(), owner)
		reply(st, err)
	case "connect/start":
		var req struct {
			ReturnTarget string `json:"return_target"`
			ClientState  string `json:"client_state"`
		}
		if !decodeYouTubeBody(w, r, &req) {
			return
		}
		resp, err := svc.Start(r.Context(), owner, req.ReturnTarget, req.ClientState)
		reply(resp, err)
	case "connect/inspect":
		var req YouTubeCompletionRequest
		if !decodeYouTubeBody(w, r, &req) {
			return
		}
		resp, err := svc.Inspect(r.Context(), owner, req)
		reply(resp, err)
	case "connect/redeem":
		var req YouTubeCompletionRequest
		if !decodeYouTubeBody(w, r, &req) {
			return
		}
		resp, err := svc.Redeem(r.Context(), owner, req)
		reply(resp, err)
	case "disconnect":
		var req struct{}
		if !decodeYouTubeBody(w, r, &req) {
			return
		}
		if err := svc.Disconnect(r.Context(), owner); err != nil {
			reply(nil, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"disconnected": true})
	case "subscriptions":
		rawBytes(svc.Subscriptions(r.Context(), owner, q.Get("page_token")))
	case "playlists":
		rawBytes(svc.Playlists(r.Context(), owner, q.Get("page_token")))
	case "playlist-items":
		rawBytes(svc.PlaylistItems(r.Context(), owner, q.Get("playlist_id"), q.Get("page_token")))
	case "videos":
		var ids []string
		for _, id := range strings.Split(q.Get("ids"), ",") {
			ids = append(ids, strings.TrimSpace(id))
		}
		rawBytes(svc.Videos(r.Context(), owner, ids))
	case "latest":
		rawBytes(svc.Latest(r.Context(), owner, q.Get("refresh") == "1"))
	case "search":
		rawBytes(svc.Search(r.Context(), owner, q.Get("q"), q.Get("page_token")))
	}
}

func decodeYouTubeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, youtubeMaxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "youtube_bad_request"})
		return false
	}
	return true
}

// ConfigureYouTube attaches the grant service (nil cfg: not configured) and
// links it to the account purge.
func (h *Handler) ConfigureYouTube(cfg *youtubeoauth.Config) error {
	svc, err := NewYouTubeService(h.service.store, cfg)
	if err != nil {
		return err
	}
	h.youtube = svc
	h.service.youtube = svc
	return nil
}

// StartYouTubeSweep starts the expiry sweep.
func (h *Handler) StartYouTubeSweep(ctx context.Context) { h.youtube.StartSweep(ctx) }

// RegisterYouTubeRoutes registers the grant's internal routes. They are not
// guest-reachable: corpusd accepts only the proxy's host-internal credential.
func RegisterYouTubeRoutes(s *server.Server, h *Handler) {
	s.HandleFunc(YouTubePathPrefix, h.HandleYouTube)
}
