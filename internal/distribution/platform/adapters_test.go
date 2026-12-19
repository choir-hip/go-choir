package distplatform

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/distribution"
)

// Failure list for the platform adapters (Track 4b, C5):
//  1. an unconfigured adapter reports success or sends a request instead of a
//     typed 503 platform-not-configured error;
//  2. configured adapters send the wrong path, auth header, body or
//     platform character bound;
//  3. a successful response does not become a published_ref with a platform
//     post id and URL;
//  4. an HTTP error, oversize response or redirect leaks the response body,
//     token or follows the redirect;
//  5. the newsletter adapter creates a maild draft without SourceKind
//     distribution_draft/SourceRef draft id, or sends without the maild
//     version_hash.

func sampleCut(platform string) distribution.DistributionCut {
	return distribution.DistributionCut{
		Platform: platform,
		CutID:    "cut-0123456789abcdef",
		Headline: "Harbor reopens",
		BodyText: "The harbor reopened at dawn after a week of storms.",
		LinkURL:  "https://choir.news/pub/texture/harbor/v1",
	}
}

func sampleRequest(platform string) distribution.PublishRequest {
	cut := sampleCut(platform)
	draft := distribution.DistributionDraft{
		DraftID: "draft-0123456789abcdef0123456789abcdef", OwnerID: "owner-1",
		Source: distribution.DistributionSource{Kind: distribution.SourceTextureStory, ID: "pub-1", Title: "Harbor reopens"},
		Cuts:   []distribution.DistributionCut{cut},
	}
	return distribution.PublishRequest{
		OwnerID: "owner-1", DraftID: draft.DraftID, VersionHash: strings.Repeat("a", 64),
		Platform: platform, Cut: cut, Draft: draft,
	}
}

func TestUnconfiguredAdaptersReturnTyped503(t *testing.T) {
	ctx := context.Background()
	for name, p := range map[string]distribution.CutPublisher{
		"bluesky":  NewBlueskyPublisher(BlueskyConfig{}),
		"mastodon": NewMastodonPublisher(MastodonConfig{}),
		"x":        NewXPublisher(XConfig{}),
		"linkedin": NewLinkedInPublisher(LinkedInConfig{}),
		"mail":     NewMailPublisher(MailConfig{}),
	} {
		t.Run(name, func(t *testing.T) {
			if p.Configured() {
				t.Fatal("empty config reports configured")
			}
			_, err := p.Publish(ctx, sampleRequest(p.Platform()))
			if err == nil || !distribution.IsNotConfigured(err) || !strings.Contains(err.Error(), "platform not configured") {
				t.Fatalf("unconfigured %s: %v", name, err)
			}
			var nce *distribution.NotConfiguredError
			if !errors.As(err, &nce) || nce.Platform != p.Platform() {
				t.Fatalf("unconfigured %s error type/platform: %#v %v", name, nce, err)
			}
		})
	}
}

func TestBlueskyAdapterPublishesAndRecordsRef(t *testing.T) {
	var login, create int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/xrpc/com.atproto.server.createSession":
			login++
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["identifier"] != "choir.bsky.social" || body["password"] != "app-password" {
				t.Errorf("login body = %v", body)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"accessJwt": "jwt-1", "did": "did:plc:test"})
		case "/xrpc/com.atproto.repo.createRecord":
			create++
			if r.Header.Get("Authorization") != "Bearer jwt-1" {
				t.Errorf("authorization = %q", r.Header.Get("Authorization"))
			}
			var body struct {
				Repo       string `json:"repo"`
				Collection string `json:"collection"`
				Record     struct {
					Text string `json:"text"`
				} `json:"record"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Repo != "did:plc:test" || body.Collection != "app.bsky.feed.post" ||
				!strings.Contains(body.Record.Text, "harbor reopened") || !strings.Contains(body.Record.Text, "choir.news") {
				t.Errorf("create record body = %+v", body)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"uri": "at://did:plc:test/app.bsky.feed.post/3abc", "cid": "cid-1"})
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	p := NewBlueskyPublisher(BlueskyConfig{Handle: "choir.bsky.social", AppPassword: "app-password", PDSURL: srv.URL})
	res, err := p.Publish(context.Background(), sampleRequest(distribution.PlatformBluesky))
	if err != nil || login != 1 || create != 1 {
		t.Fatalf("bluesky publish: res=%+v login=%d create=%d err=%v", res, login, create, err)
	}
	if res.PublishedRef.PlatformPostID != "at://did:plc:test/app.bsky.feed.post/3abc" ||
		res.PublishedRef.URL != "https://bsky.app/profile/did:plc:test/post/3abc" || res.PublishedRef.PublishedAt == "" {
		t.Fatalf("published ref = %+v", res.PublishedRef)
	}
}

func TestMastodonXLinkedInAdaptersPublishAndRecordRef(t *testing.T) {
	masto := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/statuses" || r.Header.Get("Authorization") != "Bearer masto-token" {
			t.Errorf("mastodon request %s %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id": "m-1", "url": "https://mastodon.example/@choir/1"})
	}))
	defer masto.Close()
	mres, err := NewMastodonPublisher(MastodonConfig{Instance: masto.URL, Token: "masto-token"}).Publish(context.Background(), sampleRequest(distribution.PlatformMastodon))
	if err != nil || mres.PublishedRef.PlatformPostID != "m-1" || mres.PublishedRef.URL != "https://mastodon.example/@choir/1" {
		t.Fatalf("mastodon = %+v %v", mres, err)
	}

	x := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/2/tweets" || r.Header.Get("Authorization") != "Bearer x-token" {
			t.Errorf("x request %s %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]string{"id": "x-99", "text": "ok"}})
	}))
	defer x.Close()
	xres, err := NewXPublisher(XConfig{BearerToken: "x-token", APIBase: x.URL}).Publish(context.Background(), sampleRequest(distribution.PlatformX))
	if err != nil || xres.PublishedRef.PlatformPostID != "x-99" || xres.PublishedRef.URL != "https://x.com/i/web/status/x-99" {
		t.Fatalf("x = %+v %v", xres, err)
	}

	li := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/posts" || r.Header.Get("Authorization") != "Bearer li-token" {
			t.Errorf("linkedin request %s %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["author"] != "urn:li:person:test" || body["lifecycleState"] != "PUBLISHED" {
			t.Errorf("linkedin body = %v", body)
		}
		w.Header().Set("x-restli-id", "urn:li:share:123")
		w.WriteHeader(http.StatusCreated)
	}))
	defer li.Close()
	lires, err := NewLinkedInPublisher(LinkedInConfig{Token: "li-token", AuthorURN: "urn:li:person:test", APIBase: li.URL}).Publish(context.Background(), sampleRequest(distribution.PlatformLinkedIn))
	if err != nil || lires.PublishedRef.PlatformPostID != "urn:li:share:123" || !strings.Contains(lires.PublishedRef.URL, "urn:li:share:123") {
		t.Fatalf("linkedin = %+v %v", lires, err)
	}
}

func TestMailAdapterCreatesDistributionDraftAndSendsWithVersionHash(t *testing.T) {
	var created, sent atomic.Int32
	maild := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Authenticated-User") != "owner-1" || r.Header.Get("X-Internal-Caller") != "true" {
			t.Errorf("maild headers: user=%q internal=%q", r.Header.Get("X-Authenticated-User"), r.Header.Get("X-Internal-Caller"))
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/email/drafts":
			created.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["source_kind"] != "distribution_draft" || body["source_ref"] != "draft-0123456789abcdef0123456789abcdef" {
				t.Errorf("create draft body = %v", body)
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "email-draft-1", "status": "draft_pending_owner_approval", "version_hash": "mailhash-1"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/email/drafts/email-draft-1/send":
			sent.Add(1)
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["version_hash"] != "mailhash-1" {
				t.Errorf("send body = %v", body)
			}
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "sent", "message_id": "msg-1", "provider_message_id": "prov-1"})
		default:
			t.Errorf("unexpected maild call %s %s", r.Method, r.URL.Path)
		}
	}))
	defer maild.Close()
	req := sampleRequest(distribution.PlatformNewsletter)
	req.Cut.ToAddresses = []string{"reader@example.com"}
	res, err := NewMailPublisher(MailConfig{MaildURL: maild.URL}).Publish(context.Background(), req)
	if err != nil || created.Load() != 1 || sent.Load() != 1 {
		t.Fatalf("mail publish: res=%+v created=%d sent=%d err=%v", res, created.Load(), sent.Load(), err)
	}
	if res.MailDraftID != "email-draft-1" || res.PublishedRef.PlatformPostID != "prov-1" {
		t.Fatalf("mail result = %+v", res)
	}
}

func TestAdaptersCapErrorsSanitizeAndNeverFollowRedirects(t *testing.T) {
	// HTTP error body/secret never appears in the sanitized error.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("secret-token-should-not-leak"))
	}))
	defer bad.Close()
	_, err := NewXPublisher(XConfig{BearerToken: "super-secret", APIBase: bad.URL}).Publish(context.Background(), sampleRequest(distribution.PlatformX))
	if err == nil || strings.Contains(err.Error(), "secret-token-should-not-leak") || strings.Contains(err.Error(), "super-secret") {
		t.Fatalf("sanitized error leaks: %v", err)
	}
	// Oversize response refused.
	huge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", distribution.MaxAdapterResponseBytes+16)))
	}))
	defer huge.Close()
	_, err = NewXPublisher(XConfig{BearerToken: "t", APIBase: huge.URL}).Publish(context.Background(), sampleRequest(distribution.PlatformX))
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("oversize response = %v", err)
	}
	// Redirect is never followed (the bearer token must not reach another host).
	var followed atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		followed.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/2/tweets", http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	_, err = NewXPublisher(XConfig{BearerToken: "t", APIBase: redirect.URL}).Publish(context.Background(), sampleRequest(distribution.PlatformX))
	if err == nil || followed.Load() != 0 {
		t.Fatalf("redirect followed=%d err=%v", followed.Load(), err)
	}
}
