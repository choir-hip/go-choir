package auth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const testClientRedirect = "https://scripta.example/auth/choir/callback?next=%2Fassistant"

func clientHandoffEnv(t *testing.T) (*Handler, *User, []*http.Cookie) {
	t.Helper()
	h, _ := testHandlerEnv(t)
	h.config.ClientRedirects = map[string]string{
		"scripta": testClientRedirect,
	}
	user, err := h.store.CreateUser("client-handoff-user", "handoff@example.com")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	rec := httptest.NewRecorder()
	if _, err := h.issueSession(rec, httptest.NewRequest(http.MethodGet, "/", nil), user, AuthMethodPasskey); err != nil {
		t.Fatalf("issueSession: %v", err)
	}
	return h, user, rec.Result().Cookies()
}

func authorizeWithCookies(t *testing.T, h *Handler, cookies []*http.Cookie, clientID, redirect, state, challenge string) *httptest.ResponseRecorder {
	t.Helper()
	q := url.Values{
		"client_id":             {clientID},
		"redirect_uri":          {redirect},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}
	req := httptest.NewRequest(http.MethodGet, "/auth/client/authorize?"+q.Encode(), nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.HandleClientAuthorize(rec, req)
	return rec
}

func TestClientHandoffPKCEAndIdentityOnlyRedeem(t *testing.T) {
	h, user, cookies := clientHandoffEnv(t)
	verifier := strings.Repeat("a", 64)
	challenge := pkceChallenge(verifier)
	rec := authorizeWithCookies(t, h, cookies, "scripta", testClientRedirect, "state-123", challenge)
	if rec.Code != http.StatusFound {
		t.Fatalf("authorize status = %d body=%s", rec.Code, rec.Body.String())
	}
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("location: %v", err)
	}
	if location.Scheme != "https" || location.Host != "scripta.example" || location.Path != "/auth/choir/callback" {
		t.Fatalf("redirect target = %q", location.String())
	}
	if location.Query().Get("state") != "state-123" || location.Query().Get("next") != "/assistant" {
		t.Fatalf("redirect query = %q", location.RawQuery)
	}
	code := location.Query().Get("code")
	if code == "" {
		t.Fatal("authorize omitted code")
	}

	// A wrong verifier fails closed and consumes the code.
	wrong := httptest.NewRequest(http.MethodPost, "/auth/client/redeem", strings.NewReader(
		`{"client_id":"scripta","redirect_uri":`+quoteJSON(testClientRedirect)+`,"code":`+quoteJSON(code)+`,"code_verifier":"`+strings.Repeat("b", 64)+`"}`,
	))
	wrongRec := httptest.NewRecorder()
	h.HandleClientRedeem(wrongRec, wrong)
	if wrongRec.Code != http.StatusBadRequest {
		t.Fatalf("wrong verifier status = %d body=%s", wrongRec.Code, wrongRec.Body.String())
	}

	// Fresh code redeems with the right verifier and returns identity only.
	rec2 := authorizeWithCookies(t, h, cookies, "scripta", testClientRedirect, "state-456", challenge)
	if rec2.Code != http.StatusFound {
		t.Fatalf("second authorize status = %d", rec2.Code)
	}
	loc2, _ := url.Parse(rec2.Header().Get("Location"))
	code2 := loc2.Query().Get("code")
	redeem := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/auth/client/redeem", strings.NewReader(
			`{"client_id":"scripta","redirect_uri":`+quoteJSON(testClientRedirect)+`,"code":`+quoteJSON(code2)+`,"code_verifier":"`+verifier+`"}`,
		))
		out := httptest.NewRecorder()
		h.HandleClientRedeem(out, req)
		return out
	}
	okRec := redeem()
	if okRec.Code != http.StatusOK {
		t.Fatalf("redeem status = %d body=%s", okRec.Code, okRec.Body.String())
	}
	if len(okRec.Result().Cookies()) != 0 {
		t.Fatalf("redeem set cookies: %v", okRec.Result().Cookies())
	}
	body := okRec.Body.String()
	for _, forbidden := range []string{"access_token", "refresh_token", "choir_access", "choir_refresh", code2} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("redeem body exposed %q: %s", forbidden, body)
		}
	}
	var resp clientRedeemResponse
	if err := json.Unmarshal(okRec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode redeem: %v", err)
	}
	if !resp.Authenticated || resp.ChoirUserID != user.ID || resp.Email != user.Email || !resp.EmailVerified || resp.AuthMethod != AuthMethodPasskey {
		t.Fatalf("redeem response = %+v", resp)
	}
	// Replay is refused.
	replay := redeem()
	if replay.Code != http.StatusBadRequest {
		t.Fatalf("replay status = %d body=%s", replay.Code, replay.Body.String())
	}
}

func TestClientHandoffRejectsUnregisteredRedirectAndUnsignedIn(t *testing.T) {
	h, _, cookies := clientHandoffEnv(t)
	verifier := strings.Repeat("c", 64)
	challenge := pkceChallenge(verifier)

	bad := authorizeWithCookies(t, h, cookies, "scripta", "https://evil.example/callback", "s", challenge)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("unregistered redirect status = %d", bad.Code)
	}
	var count int
	if err := h.store.DB().QueryRow("SELECT COUNT(*) FROM client_exchange_codes").Scan(&count); err != nil {
		t.Fatalf("count client codes: %v", err)
	}
	if count != 0 {
		t.Fatalf("unregistered redirect created %d codes", count)
	}

	unauth := authorizeWithCookies(t, h, nil, "scripta", testClientRedirect, "s", challenge)
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned authorize status = %d, want 401", unauth.Code)
	}
	missingChallenge := authorizeWithCookies(t, h, cookies, "scripta", testClientRedirect, "s", "")
	if missingChallenge.Code != http.StatusBadRequest {
		t.Fatalf("missing PKCE challenge status = %d, want 400", missingChallenge.Code)
	}
}

func quoteJSON(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}
