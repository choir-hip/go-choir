package proxy

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/auth"
	"github.com/yusefmosiah/go-choir/internal/distribution"
	"github.com/yusefmosiah/go-choir/internal/owneract"
)

// Failure list for the public distribution proxy routes (Track 4b C4):
//  1. an unauthenticated caller reaches a distribution route;
//  2. approve accepts a plain agent/admin API key or a computer-bound guest
//     key without OwnerActsScope;
//  3. an owner session or owner:acts API key is refused;
//  4. the minted owneract.ActDistributionPublish receipt does not bind the
//     exact draft id, version hash and sorted platform list (or resolves
//     platforms wrong when the body omits them);
//  5. a stale version_hash is forwarded/approved instead of refused;
//  6. the public card route does not verify the digest and immutable headers;
//  7. the Seam 3 draft JSON relay drops fields Track 1 one-tap approve reads.

const testDistributionVersionHash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func distributionSubjectPlatforms(verified *owneract.Verified) []string {
	if verified == nil {
		return nil
	}
	switch list := verified.Subject["platforms"].(type) {
	case []any:
		out := make([]string, 0, len(list))
		for _, item := range list {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return list
	}
	return nil
}

type distributionProxyEnv struct {
	t        *testing.T
	handler  *Handler
	store    *auth.Store
	user     *auth.User
	userPriv ed25519.PrivateKey
	signer   *owneract.Signer
	verifier *owneract.Verifier
	corpusd  *distributionFakeCorpusd
}

type distributionFakeCorpusd struct {
	mu             sync.Mutex
	draftHash      string
	draft          distribution.DistributionDraft
	approveCalls   int
	approveHeaders []string
	approveBodies  []map[string]any
	cardBytes      []byte
	lastPath       string
	server         *httptest.Server
}

func newDistributionFakeCorpusd(t *testing.T, ownerID string) *distributionFakeCorpusd {
	t.Helper()
	fc := &distributionFakeCorpusd{draftHash: testDistributionVersionHash}
	fc.draft = distribution.DistributionDraft{
		DraftID: "draft-0123456789abcdef0123456789abcdef", OwnerID: ownerID,
		Source: distribution.DistributionSource{Kind: distribution.SourceTextureStory, ID: "pub-1", Title: "Harbor reopens",
			Excerpt: "The harbor reopened at dawn.", DeepLink: "https://choir.news/pub/texture/harbor/v1"},
		Cuts: []distribution.DistributionCut{
			{Platform: distribution.PlatformBluesky, CutID: "cut-0000000000000001", Headline: "Harbor reopens",
				BodyText: "The harbor reopened at dawn.", LinkURL: "https://choir.news/pub/texture/harbor/v1",
				Bounds: distribution.CutBounds{MaxChars: 300, CharsUsed: 27, OK: true}},
			{Platform: distribution.PlatformNewsletter, CutID: "cut-0000000000000002", Headline: "Harbor reopens",
				BodyText: "The harbor reopened at dawn.", Bounds: distribution.CutBounds{MaxChars: 20000, CharsUsed: 27, OK: true}},
			{Platform: distribution.PlatformX, CutID: "cut-0000000000000003", Headline: "Harbor reopens",
				BodyText: "The harbor reopened at dawn.", Bounds: distribution.CutBounds{MaxChars: 280, CharsUsed: 27, OK: true}},
		},
		State: distribution.StatePendingApproval, Version: 2, VersionHash: fc.draftHash,
		ForecastClaims: []distribution.ForecastClaim{{ClaimID: "calib:distribution-media-team:abc", Metric: "engagement_rate", Platform: "bluesky", Threshold: 0.015, P: 0.6}},

		CreatedAt: "2026-12-19T12:00:00Z", UpdatedAt: "2026-12-19T12:00:00Z",
	}
	fc.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fc.mu.Lock()
		defer fc.mu.Unlock()
		fc.lastPath = r.URL.Path
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/internal/platform/distribution/drafts/"):
			_ = json.NewEncoder(w).Encode(fc.draft)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/approve"):
			fc.approveCalls++
			fc.approveHeaders = append(fc.approveHeaders, r.Header.Get(owneract.Header))
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			fc.approveBodies = append(fc.approveBodies, body)
			draft := fc.draft
			draft.State = distribution.StatePublished
			_ = json.NewEncoder(w).Encode(draft)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/internal/platform/distribution/cards/"):
			if len(fc.cardBytes) == 0 {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(fc.cardBytes)
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"method": r.Method, "path": r.URL.Path, "user": r.Header.Get("X-Authenticated-User")})
		}
	}))
	t.Cleanup(fc.server.Close)
	return fc
}

func newDistributionProxyEnv(t *testing.T) *distributionProxyEnv {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	autoputer := httptest.NewServer(http.NewServeMux())
	t.Cleanup(autoputer.Close)
	fc := newDistributionFakeCorpusd(t, "placeholder")
	h, err := NewHandler(&Config{AllowDirectAutoputerForTests: true, Port: "0", ComputerURL: autoputer.URL,
		AuthPublicKeyPath: "/unused", CorpusdURL: fc.server.URL, MaildURL: "http://127.0.0.1:1"}, pub)
	if err != nil {
		t.Fatal(err)
	}
	store, err := auth.OpenStore(t.TempDir() + "/auth.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h.SetAPIKeyValidator(store)
	user, err := store.CreateUser("dist-owner", "dist@example.com")
	if err != nil {
		t.Fatal(err)
	}
	fc.draft.OwnerID = user.ID
	signer, err := owneract.NewSigner(priv)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := owneract.NewVerifier(signer.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	h.ownerActSigner = signer
	return &distributionProxyEnv{t: t, handler: h, store: store, user: user, userPriv: priv, signer: signer, verifier: verifier, corpusd: fc}
}

func (e *distributionProxyEnv) sessionRequest(method, path, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "choir_access", Value: issueTestAccessJWT(e.userPriv, e.user.ID)})
	rec := httptest.NewRecorder()
	e.handler.HandleAPI(rec, req)
	return rec
}

func (e *distributionProxyEnv) keyRequest(method, path, body string, scopes []string, computerID string) *httptest.ResponseRecorder {
	e.t.Helper()
	ctx := context.Background()
	var secret string
	var err error
	if computerID == "" {
		_, secret, err = e.store.CreateAPIKey(ctx, e.user.ID, "dist-key", scopes, nil)
	} else {
		_, secret, err = e.store.CreateComputerScopedAPIKey(ctx, e.user.ID, "dist-key", scopes, computerID, nil)
	}
	if err != nil {
		e.t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+secret)
	rec := httptest.NewRecorder()
	e.handler.HandleAPI(rec, req)
	return rec
}

func TestDistributionProxyApproveOwnerActGateAndReceipt(t *testing.T) {
	env := newDistributionProxyEnv(t)
	path := "/api/distribution/drafts/" + env.corpusd.draft.DraftID + "/approve"
	body := `{"version_hash":"` + testDistributionVersionHash + `"}`

	// Unauthenticated refused.
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	env.handler.HandleAPI(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated approve = %d", rec.Code)
	}
	// Plain agent/admin key (no OwnerActsScope) refused.
	if rec := env.keyRequest(http.MethodPost, path, body, []string{"write:runtime", "admin"}, "computer-a"); rec.Code != http.StatusForbidden {
		t.Fatalf("agent/admin key approve = %d %s", rec.Code, rec.Body)
	}
	// Computer-bound guest key without OwnerActsScope refused and nothing
	// reached corpusd.
	if env.corpusd.approveCalls != 0 {
		t.Fatalf("refused approve reached corpusd %d times", env.corpusd.approveCalls)
	}
	// Owner session allowed; platforms resolved sorted from the draft when
	// omitted, and the minted receipt binds exact draft/version/platforms.
	if rec := env.sessionRequest(http.MethodPost, path, body); rec.Code != http.StatusOK {
		t.Fatalf("session approve = %d %s", rec.Code, rec.Body)
	}
	if env.corpusd.approveCalls != 1 {
		t.Fatalf("approve calls = %d", env.corpusd.approveCalls)
	}
	receipt, err := owneract.Decode(env.corpusd.approveHeaders[0])
	if err != nil {
		t.Fatalf("missing receipt header: %v", err)
	}
	verified, err := env.verifier.Verify(receipt, owneract.PlatformComputerID, owneract.ActDistributionPublish, time.Now())
	if err != nil {
		t.Fatalf("receipt does not verify: %v", err)
	}
	if verified.OwnerUserID != env.user.ID || verified.AuthMethod != owneract.AuthMethodSession {
		t.Fatalf("receipt principal = %+v", verified)
	}
	if verified.SubjectString("draft_id") != env.corpusd.draft.DraftID || verified.SubjectString("version_hash") != testDistributionVersionHash {
		t.Fatalf("receipt subject = %+v", verified.Subject)
	}
	platforms := distributionSubjectPlatforms(&verified)
	wantPlatforms := []string{distribution.PlatformBluesky, distribution.PlatformNewsletter, distribution.PlatformX}
	if len(platforms) != len(wantPlatforms) {
		t.Fatalf("receipt platforms = %v, want %v", platforms, wantPlatforms)
	}
	for i := range wantPlatforms {
		if platforms[i] != wantPlatforms[i] {
			t.Fatalf("receipt platforms = %v, want %v", platforms, wantPlatforms)
		}
	}
	gotBodyPlatforms, _ := env.corpusd.approveBodies[0]["platforms"].([]any)
	if len(gotBodyPlatforms) != 3 || gotBodyPlatforms[0] != distribution.PlatformBluesky {
		t.Fatalf("forwarded platforms = %v", env.corpusd.approveBodies[0]["platforms"])
	}
	// Owner:acts API key allowed, explicit platforms sorted and schedule
	// forwarded.
	bodyWithPlatforms := `{"version_hash":"` + testDistributionVersionHash + `","platforms":["x","bluesky"],"schedule_at":"2026-12-20T12:00:00Z"}`
	if rec := env.keyRequest(http.MethodPost, path, bodyWithPlatforms, []string{"write:runtime", OwnerActsScope}, ""); rec.Code != http.StatusOK {
		t.Fatalf("owner:acts key approve = %d %s", rec.Code, rec.Body)
	}
	if env.corpusd.approveCalls != 2 {
		t.Fatalf("approve calls = %d", env.corpusd.approveCalls)
	}
	receipt2, err := owneract.Decode(env.corpusd.approveHeaders[1])
	if err != nil {
		t.Fatal(err)
	}
	verified2, err := env.verifier.Verify(receipt2, owneract.PlatformComputerID, owneract.ActDistributionPublish, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if verified2.AuthMethod != owneract.AuthMethodAPIKey {
		t.Fatalf("receipt auth method = %q", verified2.AuthMethod)
	}
	if got := distributionSubjectPlatforms(&verified2); len(got) != 2 || got[0] != distribution.PlatformBluesky || got[1] != distribution.PlatformX {
		t.Fatalf("explicit platforms receipt = %v", got)
	}
	if env.corpusd.approveBodies[1]["schedule_at"] != "2026-12-20T12:00:00Z" {
		t.Fatalf("schedule_at forwarded = %v", env.corpusd.approveBodies[1]["schedule_at"])
	}
	// Stale version hash refused before minting/forwarding.
	before := env.corpusd.approveCalls
	stale := `{"version_hash":"` + strings.Repeat("f", 64) + `"}`
	if rec := env.sessionRequest(http.MethodPost, path, stale); rec.Code != http.StatusConflict {
		t.Fatalf("stale approve = %d %s", rec.Code, rec.Body)
	}
	if env.corpusd.approveCalls != before {
		t.Fatal("stale approve reached corpusd")
	}
}

func TestDistributionProxyRelaysSeam3DraftJSON(t *testing.T) {
	env := newDistributionProxyEnv(t)
	path := "/api/distribution/drafts/" + env.corpusd.draft.DraftID
	rec := env.sessionRequest(http.MethodGet, path, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("draft get = %d %s", rec.Code, rec.Body)
	}
	raw := rec.Body.String()
	for _, want := range []string{`"draft_id"`, `"version_hash"`, `"version"`, `"state"`, `"cuts"`, `"bounds"`, `"forecast_claims"`, `"source"`} {
		if !strings.Contains(raw, want) {
			t.Errorf("relayed draft JSON lacks %s: %s", want, raw)
		}
	}
	// Create forwards with owner_id injected and keeps the corpusd answer.
	req := httptest.NewRequest(http.MethodPost, "/api/distribution/drafts", strings.NewReader(`{"source_kind":"texture_story","source_id":"pub-1"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "choir_access", Value: issueTestAccessJWT(env.userPriv, env.user.ID)})
	rec2 := httptest.NewRecorder()
	env.handler.HandleAPI(rec2, req)
	if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), `"path"`) {
		t.Fatalf("draft create relay = %d %s", rec2.Code, rec2.Body)
	}
	// Takes create names publisher from credential and injects owner_id.
	req3 := httptest.NewRequest(http.MethodPost, "/api/distribution/takes", strings.NewReader(`{}`))
	req3.Header.Set("Content-Type", "application/json")
	req3.AddCookie(&http.Cookie{Name: "choir_access", Value: issueTestAccessJWT(env.userPriv, env.user.ID)})
	rec3 := httptest.NewRecorder()
	env.handler.HandleAPI(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("take create relay = %d %s", rec3.Code, rec3.Body)
	}
}

func TestDistributionProxyPublicCardRoute(t *testing.T) {
	env := newDistributionProxyEnv(t)
	// Build a deterministic bytes blob and its digest; the proxy does not care
	// that it is not a real PNG, it verifies the SHA-256 digest and upstream
	// content-type.
	data := []byte("\x89PNG\r\n\x1a\ncard-fixture-bytes")
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	env.corpusd.mu.Lock()
	env.corpusd.cardBytes = data
	env.corpusd.mu.Unlock()
	req := httptest.NewRequest(http.MethodGet, "/api/platform/distribution/cards/"+digest+".png", nil)
	rec := httptest.NewRecorder()
	env.handler.HandleAPI(rec, req)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), data) {
		t.Fatalf("card route = %d %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		rec.Header().Get("Content-Type") != "image/png" || rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
		rec.Header().Get("ETag") != `"`+digest+`"` {
		t.Fatalf("card headers = %v", rec.Header())
	}
	// Wrong digest is refused (not served from the cached fetch).
	bad := strings.Repeat("0", 64)
	req2 := httptest.NewRequest(http.MethodGet, "/api/platform/distribution/cards/"+bad+".png", nil)
	rec2 := httptest.NewRecorder()
	env.handler.HandleAPI(rec2, req2)
	if rec2.Code != http.StatusBadGateway {
		t.Fatalf("wrong digest card = %d", rec2.Code)
	}
}
