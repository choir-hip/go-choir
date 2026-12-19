package platform

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/distribution"
	distplatform "github.com/yusefmosiah/go-choir/internal/distribution/platform"
	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/imagecorpus"
	"github.com/yusefmosiah/go-choir/internal/owneract"
	"github.com/yusefmosiah/go-choir/internal/server"
)

// Failure list for corpusd distribution persistence/routes (Track 4b, C2/C4/C6):
//  1. an internal distribution route is reachable without the trusted internal
//     caller credential;
//  2. a draft from texture_story/spoken_take/autoradio_segment loses the Seam 2
//     image fields or audio clip, or choir_beat_release is not an explicit 422;
//  3. an edit after creation does not bump version/version_hash, or a stale
//     version still approves;
//  4. approve accepts a missing/wrong-subject owner-act receipt, or a replay of
//     the same receipt, or reposts on duplicate approval of the same version;
//  5. an unconfigured social platform returns false success or marks the draft
//     published instead of 503 platform not configured + approved-not-published;
//  6. a configured social fake (httptest) does not record published_ref;
//  7. newsletter does not create a maild draft with SourceKind
//     distribution_draft/SourceRef draftID and send with maild version_hash
//     only after approval;
//  8. the card cut does not store a 1080x1080 PNG served back by the card route;
//  9. boot does not mark in-flight publishing rows failed: interrupted by a
//     restart, or loses a standing scheduled_at approved intent;
//  10. external metrics do not settle a forecast once with a lesson and
//     calibration digest, or self-reported metrics settle.

type distributionTestFixture struct {
	t        *testing.T
	svc      *Service
	store    *Store
	srv      *server.Server
	signer   *owneract.Signer
	verifier *owneract.Verifier
	token    string
	owner    string
}

func newDistributionTestFixture(t *testing.T) *distributionTestFixture {
	t.Helper()
	f := newVecFixture(t)
	ctx := context.Background()
	if err := f.svc.StartImageCorpus(ctx, ""); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("d", 32)
	t.Cleanup(hostauth.SetForTesting(hostauth.ModeEnforce, token))
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_ = pub
	signer, err := owneract.NewSigner(priv)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := owneract.NewVerifier(signer.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(f.svc)
	handler.ConfigureDistributionOwnerActs(NewOwnerActAuthority(OwnerActEnforce, verifier))
	srv := server.NewServer("platform-test", "0")
	RegisterRoutes(srv, handler)
	return &distributionTestFixture{t: t, svc: f.svc, store: f.store, srv: srv, signer: signer, verifier: verifier, token: token, owner: "owner-dist"}
}

func (f *distributionTestFixture) request(method, path string, body any, receipt string, trusted bool) *httptest.ResponseRecorder {
	f.t.Helper()
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			f.t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.RemoteAddr = "127.0.0.1:1234"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if trusted {
		req.Header.Set("X-Internal-Caller", "true")
		req.Header.Set(hostauth.Header, f.token)
	}
	if receipt != "" {
		req.Header.Set(owneract.Header, receipt)
	}
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
}

func (f *distributionTestFixture) mintReceipt(draftID, versionHash string, platforms []string) string {
	f.t.Helper()
	receipt, err := f.signer.Mint(owneract.Act{
		Kind: owneract.ActDistributionPublish, OwnerUserID: f.owner,
		AuthMethod: owneract.AuthMethodSession, CredentialRef: "session:test",
		ComputerID: owneract.PlatformComputerID,
		Subject:    owneract.DistributionPublishSubject(draftID, versionHash, platforms),
	}, time.Now().UTC())
	if err != nil {
		f.t.Fatal(err)
	}
	encoded, err := owneract.Encode(receipt)
	if err != nil {
		f.t.Fatal(err)
	}
	return encoded
}

func (f *distributionTestFixture) createDraft(body distributionCreateDraftRequest) distribution.DistributionDraft {
	f.t.Helper()
	rec := f.request(http.MethodPost, DistributionPath+"/drafts?owner_id="+f.owner, body, "", true)
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		f.t.Fatalf("create draft = %d %s", rec.Code, rec.Body.String())
	}
	var draft distribution.DistributionDraft
	if err := json.Unmarshal(rec.Body.Bytes(), &draft); err != nil {
		f.t.Fatal(err)
	}
	return draft
}

type fakeMaildServer struct {
	mu         sync.Mutex
	paths      []string
	createBody map[string]any
	sendBody   map[string]string
	server     *httptest.Server
}

func newFakeMaild(t *testing.T) *fakeMaildServer {
	t.Helper()
	m := &fakeMaildServer{}
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.paths = append(m.paths, r.Method+" "+r.URL.Path)
		if r.Header.Get("X-Authenticated-User") != "owner-dist" || r.Header.Get("X-Internal-Caller") != "true" {
			t.Errorf("maild headers: user=%q internal=%q", r.Header.Get("X-Authenticated-User"), r.Header.Get("X-Internal-Caller"))
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/email/drafts":
			_ = json.NewDecoder(r.Body).Decode(&m.createBody)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "email-draft-dist", "status": "draft_pending_owner_approval", "version_hash": "mail-v1"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/email/drafts/email-draft-dist/send":
			m.sendBody = map[string]string{}
			_ = json.NewDecoder(r.Body).Decode(&m.sendBody)
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "sent", "message_id": "msg-dist-1", "provider_message_id": "prov-dist-1"})
		default:
			t.Errorf("unexpected maild call %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(m.server.Close)
	return m
}

type fakeBlueskyServer struct {
	mu      sync.Mutex
	logins  int
	creates []string
	server  *httptest.Server
}

func newFakeBluesky(t *testing.T) *fakeBlueskyServer {
	t.Helper()
	b := &fakeBlueskyServer{}
	b.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		defer b.mu.Unlock()
		switch r.URL.Path {
		case "/xrpc/com.atproto.server.createSession":
			b.logins++
			_ = json.NewEncoder(w).Encode(map[string]string{"accessJwt": "jwt-1", "did": "did:plc:choir"})
		case "/xrpc/com.atproto.repo.createRecord":
			var body struct {
				Record struct {
					Text string `json:"text"`
				} `json:"record"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			b.creates = append(b.creates, body.Record.Text)
			_ = json.NewEncoder(w).Encode(map[string]string{"uri": "at://did:plc:choir/app.bsky.feed.post/3xyz", "cid": "cid-1"})
		default:
			t.Errorf("unexpected bluesky path %s", r.URL.Path)
		}
	}))
	t.Cleanup(b.server.Close)
	return b
}

func (b *fakeBlueskyServer) createCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.creates)
}

func clearDistributionEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"DISTRIBUTION_BLUESKY_HANDLE", "DISTRIBUTION_BLUESKY_APP_PASSWORD",
		"DISTRIBUTION_MASTODON_INSTANCE", "DISTRIBUTION_MASTODON_TOKEN",
		"DISTRIBUTION_X_BEARER_TOKEN", "DISTRIBUTION_LINKEDIN_TOKEN", "DISTRIBUTION_LINKEDIN_AUTHOR_URN",
	} {
		t.Setenv(name, "")
	}
}

func manualDraftBody(platforms ...string) distributionCreateDraftRequest {
	if len(platforms) == 0 {
		platforms = []string{distribution.PlatformBluesky, distribution.PlatformNewsletter, distribution.PlatformCard}
	}
	var cuts []distribution.DistributionCut
	for _, p := range platforms {
		cut := distribution.DistributionCut{
			Platform: p, Headline: "Harbor reopens",
			BodyText: "The harbor reopened at dawn after a week of storms.",
			LinkURL:  "https://choir.news/pub/texture/harbor/v1",
		}
		if p == distribution.PlatformNewsletter {
			cut.ToAddresses = []string{"reader@example.com"}
			cut.BodyText = "The harbor reopened at dawn after a week of storms.\n\nRead it here: https://choir.news/pub/texture/harbor/v1"
		}
		cuts = append(cuts, cut)
	}
	return distributionCreateDraftRequest{
		Source: &distribution.DistributionSource{
			Kind: distribution.SourceTextureStory, ID: "manual-harbor", Route: "/pub/texture/harbor/v1",
			Title: "Harbor reopens", Excerpt: "The harbor reopened at dawn after a week of storms.",
			DeepLink: "https://choir.news/pub/texture/harbor/v1",
			Image: &distribution.ImageFields{
				ImageURL: "https://choir.news/api/platform/images/img-0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef/web",
				ImageAlt: "Harbor illustration",
				ImageProvenance: &distribution.ImageProvenance{
					Rights: "cc-by", Attribution: "Fixture author", ImageID: "img-0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
				},
			},
		},
		Cuts: cuts,
	}
}

func TestDistributionDraftFlowApprovalAndPublish(t *testing.T) {
	clearDistributionEnv(t)
	f := newDistributionTestFixture(t)
	ctx := context.Background()
	maild := newFakeMaild(t)
	bsky := newFakeBluesky(t)
	f.svc.ConfigureDistributionMaildURL(maild.server.URL)
	f.svc.ConfigureDistributionPublishers(map[string]distribution.CutPublisher{
		distribution.PlatformBluesky: distplatform.NewBlueskyPublisher(distplatform.BlueskyConfig{
			Handle: "choir.test", AppPassword: "pw", PDSURL: bsky.server.URL,
		}),
	})
	if err := f.svc.StartDistribution(ctx); err != nil {
		t.Fatal(err)
	}
	draft := f.createDraft(manualDraftBody())
	if draft.State != distribution.StatePendingApproval || draft.Version != 1 || !distribution.ValidSHA256(draft.VersionHash) {
		t.Fatalf("new draft = %+v", draft)
	}
	if len(draft.ForecastClaims) == 0 {
		t.Fatal("forecast claims not written before approval")
	}
	for _, cut := range draft.Cuts {
		if cut.Image == nil || cut.Image.ImageProvenance == nil || cut.Image.ImageProvenance.ImageID == "" {
			t.Fatalf("cut lacks Seam 2 image: %+v", cut)
		}
	}
	// Edit bumps version/hash and invalidates old approval hash.
	editedCuts := append([]distribution.DistributionCut(nil), draft.Cuts...)
	for i := range editedCuts {
		editedCuts[i].BodyText += " Updated."
	}
	editRec := f.request(http.MethodPut, DistributionPath+"/drafts/"+draft.DraftID+"?owner_id="+f.owner, distributionEditDraftRequest{Cuts: editedCuts}, "", true)
	if editRec.Code != http.StatusOK {
		t.Fatalf("edit = %d %s", editRec.Code, editRec.Body)
	}
	var edited distribution.DistributionDraft
	_ = json.Unmarshal(editRec.Body.Bytes(), &edited)
	if edited.Version != 2 || edited.VersionHash == draft.VersionHash || edited.State != distribution.StatePendingApproval {
		t.Fatalf("edit version/hash/state = %+v", edited)
	}
	// Stale version hash refused.
	oldReceipt := f.mintReceipt(draft.DraftID, draft.VersionHash, []string{distribution.PlatformBluesky})
	staleRec := f.request(http.MethodPost, DistributionPath+"/drafts/"+draft.DraftID+"/approve?owner_id="+f.owner,
		distribution.ApproveInput{VersionHash: draft.VersionHash, Platforms: []string{distribution.PlatformBluesky}}, oldReceipt, true)
	if staleRec.Code != http.StatusConflict {
		t.Fatalf("stale approve = %d %s", staleRec.Code, staleRec.Body)
	}
	platforms := []string{distribution.PlatformCard, distribution.PlatformNewsletter, distribution.PlatformBluesky}
	// Missing receipt refused.
	if rec := f.request(http.MethodPost, DistributionPath+"/drafts/"+draft.DraftID+"/approve?owner_id="+f.owner,
		distribution.ApproveInput{VersionHash: edited.VersionHash, Platforms: platforms}, "", true); rec.Code != http.StatusForbidden {
		t.Fatalf("approve without receipt = %d %s", rec.Code, rec.Body)
	}
	// Wrong subject platforms refused.
	badReceipt := f.mintReceipt(draft.DraftID, edited.VersionHash, []string{distribution.PlatformBluesky})
	if rec := f.request(http.MethodPost, DistributionPath+"/drafts/"+draft.DraftID+"/approve?owner_id="+f.owner,
		distribution.ApproveInput{VersionHash: edited.VersionHash, Platforms: platforms}, badReceipt, true); rec.Code != http.StatusForbidden {
		t.Fatalf("approve wrong subject = %d %s", rec.Code, rec.Body)
	}
	receipt := f.mintReceipt(draft.DraftID, edited.VersionHash, platforms)
	approveRec := f.request(http.MethodPost, DistributionPath+"/drafts/"+draft.DraftID+"/approve?owner_id="+f.owner,
		distribution.ApproveInput{VersionHash: edited.VersionHash, Platforms: platforms}, receipt, true)
	if approveRec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", approveRec.Code, approveRec.Body)
	}
	var published distribution.DistributionDraft
	if err := json.Unmarshal(approveRec.Body.Bytes(), &published); err != nil {
		t.Fatal(err)
	}
	if published.State != distribution.StatePublished {
		t.Fatalf("approved draft state = %s error=%q", published.State, published.Error)
	}
	if bsky.createCount() != 1 {
		t.Fatalf("bluesky posts = %d, want 1", bsky.createCount())
	}
	maild.mu.Lock()
	if maild.createBody["source_kind"] != "distribution_draft" || maild.createBody["source_ref"] != draft.DraftID || maild.sendBody["version_hash"] != "mail-v1" {
		t.Fatalf("maild create=%v send=%v", maild.createBody, maild.sendBody)
	}
	maild.mu.Unlock()
	var newsletterPublished, cardPublished bool
	var cardDigest string
	for _, cut := range published.Cuts {
		switch cut.Platform {
		case distribution.PlatformBluesky:
			if cut.PublishedRef == nil || !strings.Contains(cut.PublishedRef.PlatformPostID, "at://did:plc:choir") {
				t.Fatalf("bluesky published_ref = %+v", cut.PublishedRef)
			}
		case distribution.PlatformNewsletter:
			if cut.MailDraftID != "email-draft-dist" || cut.PublishedRef == nil || cut.PublishedRef.PlatformPostID != "prov-dist-1" {
				t.Fatalf("newsletter cut = %+v", cut)
			}
			newsletterPublished = true
		case distribution.PlatformCard:
			if cut.Card == nil || cut.Card.Width != 1080 || cut.Card.Height != 1080 || cut.PublishedRef == nil {
				t.Fatalf("card cut = %+v", cut)
			}
			cardPublished = true
			cardDigest = strings.TrimSuffix(strings.TrimPrefix(cut.Card.AssetURL, "https://choir.news/api/platform/distribution/cards/"), ".png")
		}
	}
	if !newsletterPublished || !cardPublished {
		t.Fatalf("published cut flags newsletter=%v card=%v", newsletterPublished, cardPublished)
	}
	// Card route serves back a 1080x1080 PNG.
	cardRec := f.request(http.MethodGet, DistributionPath+"/cards/"+cardDigest+".png", nil, "", true)
	if cardRec.Code != http.StatusOK || cardRec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("card route = %d %v", cardRec.Code, cardRec.Header())
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(cardRec.Body.Bytes()))
	if err != nil || cfg.Width != 1080 || cfg.Height != 1080 {
		t.Fatalf("card PNG = %+v %v", cfg, err)
	}
	// Duplicate approval same version with a new receipt is idempotent and
	// does not repost.
	dupReceipt := f.mintReceipt(draft.DraftID, edited.VersionHash, platforms)
	dupRec := f.request(http.MethodPost, DistributionPath+"/drafts/"+draft.DraftID+"/approve?owner_id="+f.owner,
		distribution.ApproveInput{VersionHash: edited.VersionHash, Platforms: platforms}, dupReceipt, true)
	if dupRec.Code != http.StatusOK || bsky.createCount() != 1 {
		t.Fatalf("duplicate approve = %d posts=%d %s", dupRec.Code, bsky.createCount(), dupRec.Body)
	}
	// Replaying the same receipt is refused.
	replayRec := f.request(http.MethodPost, DistributionPath+"/drafts/"+draft.DraftID+"/approve?owner_id="+f.owner,
		distribution.ApproveInput{VersionHash: edited.VersionHash, Platforms: platforms}, receipt, true)
	if replayRec.Code != http.StatusConflict || !strings.Contains(replayRec.Body.String(), "already used") {
		t.Fatalf("replayed receipt = %d %s", replayRec.Code, replayRec.Body)
	}
	// Metrics ingest settles once, writes a lesson and digest.
	var blueskyCutID string
	for _, cut := range published.Cuts {
		if cut.Platform == distribution.PlatformBluesky {
			blueskyCutID = cut.CutID
		}
	}
	metric := distribution.MetricSnapshot{
		OwnerID: f.owner, DraftID: draft.DraftID, CutID: blueskyCutID, Platform: distribution.PlatformBluesky,
		Metric: distribution.MetricEngagementRate, Value: 0.03,
		WindowEnd: time.Now().UTC().Add(time.Hour).Format(time.RFC3339), WindowComplete: true,
		Provenance: distribution.MetricProvenance{Source: "bluesky_api", Ref: "at://post/3xyz"},
		FetchedAt:  time.Now().UTC().Format(time.RFC3339),
	}
	selfMetric := metric
	selfMetric.Provenance = distribution.MetricProvenance{Source: "self_reported", Ref: "desk"}
	if rec := f.request(http.MethodPost, DistributionPath+"/metrics?owner_id="+f.owner, selfMetric, "", true); rec.Code != http.StatusBadRequest {
		t.Fatalf("self-reported metric = %d %s", rec.Code, rec.Body)
	}
	metricRec := f.request(http.MethodPost, DistributionPath+"/metrics?owner_id="+f.owner, metric, "", true)
	if metricRec.Code != http.StatusOK {
		t.Fatalf("metric ingest = %d %s", metricRec.Code, metricRec.Body)
	}
	var ingested struct {
		Lessons []distribution.Lesson `json:"lessons"`
	}
	_ = json.Unmarshal(metricRec.Body.Bytes(), &ingested)
	if len(ingested.Lessons) != 1 {
		t.Fatalf("lessons = %+v", ingested.Lessons)
	}
	metricsGet := f.request(http.MethodGet, DistributionPath+"/drafts/"+draft.DraftID+"/metrics?owner_id="+f.owner, nil, "", true)
	if metricsGet.Code != http.StatusOK || !strings.Contains(metricsGet.Body.String(), `"metrics"`) || !strings.Contains(metricsGet.Body.String(), `"lessons"`) {
		t.Fatalf("metrics get = %d %s", metricsGet.Code, metricsGet.Body)
	}
	calRec := f.request(http.MethodGet, DistributionPath+"/calibration?owner_id="+f.owner, nil, "", true)
	if calRec.Code != http.StatusOK || !strings.Contains(calRec.Body.String(), `"by_platform"`) || !strings.Contains(calRec.Body.String(), `"settled":1`) {
		t.Fatalf("calibration = %d %s", calRec.Code, calRec.Body)
	}
	// choir_beat_release explicit 422.
	beatRec := f.request(http.MethodPost, DistributionPath+"/drafts?owner_id="+f.owner,
		distributionCreateDraftRequest{SourceKind: distribution.SourceChoirBeatRelease, SourceID: "beat-1"}, "", true)
	if beatRec.Code != http.StatusUnprocessableEntity || !strings.Contains(beatRec.Body.String(), "source kind choir_beat_release has no configured producer") {
		t.Fatalf("choir_beat_release = %d %s", beatRec.Code, beatRec.Body)
	}
	// autoradio_segment with supplied source payload.
	segRec := f.request(http.MethodPost, DistributionPath+"/drafts?owner_id="+f.owner, distributionCreateDraftRequest{
		SourceKind: distribution.SourceAutoradioSegment,
		Source: &distribution.DistributionSource{
			Kind: distribution.SourceAutoradioSegment, ID: "st1:st1.s0", Route: "/pub/texture/harbor/v1",
			Title: "Harbor radio segment", Excerpt: "The DJ says the harbor reopened at dawn.",
			DeepLink: "https://choir.news/pub/texture/harbor/v1",
		},
		Platforms: []string{distribution.PlatformBluesky},
	}, "", true)
	if segRec.Code != http.StatusCreated && segRec.Code != http.StatusOK {
		t.Fatalf("autoradio segment draft = %d %s", segRec.Code, segRec.Body)
	}
	// Spoken take: uploaded audio, idempotent, auto draft, audio route.
	audio := takeFixtureAudio(10, 0)
	sum := sha256.Sum256(audio)
	takeReq := distributionTakeInput{
		OwnerID: f.owner, DurationSeconds: 10, SHA256: hex.EncodeToString(sum[:]),
		AudioBase64: base64.StdEncoding.EncodeToString(audio), Transcript: "I think the harbor matters more than they say.",
		Title: "Harbor take", MimeType: "audio/mp4", RecordedAt: time.Now().UTC().Format(time.RFC3339),
		Rights: distribution.TakeRights{Basis: "owner-recorded", Attribution: "Owner recording"},
	}
	takeRec := f.request(http.MethodPost, DistributionPath+"/takes?owner_id="+f.owner, takeReq, "", true)
	if takeRec.Code != http.StatusCreated {
		t.Fatalf("create take = %d %s", takeRec.Code, takeRec.Body)
	}
	var take distribution.TakeRecord
	_ = json.Unmarshal(takeRec.Body.Bytes(), &take)
	if take.TakeRecordID == "" || take.State != "live" || take.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("take record = %+v", take)
	}
	repeatTake := f.request(http.MethodPost, DistributionPath+"/takes?owner_id="+f.owner, takeReq, "", true)
	if repeatTake.Code != http.StatusOK || !strings.Contains(repeatTake.Body.String(), take.TakeRecordID) {
		t.Fatalf("idempotent take = %d %s", repeatTake.Code, repeatTake.Body)
	}
	audioRec := f.request(http.MethodGet, DistributionPath+"/takes/audio?owner_id="+f.owner+"&take_record_id="+take.TakeRecordID, nil, "", true)
	if audioRec.Code != http.StatusOK || !bytes.Equal(audioRec.Body.Bytes(), audio) {
		t.Fatalf("take audio = %d len=%d", audioRec.Code, audioRec.Body.Len())
	}
	// spoken_take draft auto-created idempotently.
	spokenDraft := f.createDraft(distributionCreateDraftRequest{SourceKind: distribution.SourceSpokenTake, SourceID: take.TakeRecordID, Platforms: []string{distribution.PlatformBluesky, distribution.PlatformMastodon}})
	if spokenDraft.Source.Kind != distribution.SourceSpokenTake || spokenDraft.Source.ID != take.TakeRecordID {
		t.Fatalf("spoken take draft source = %+v", spokenDraft.Source)
	}
	if len(spokenDraft.Cuts) == 0 || spokenDraft.Cuts[0].AudioClip == nil {
		t.Fatalf("spoken take cut lacks audio_clip: %+v", spokenDraft.Cuts)
	}
	// Texture story source attaches Seam 2 image from publication version.
	imgItem, err := f.svc.registerCorpusImage(ctx, ImageRegistration{
		Rights: imagecorpus.Rights{Kind: "cc0", Attribution: "Fixture author"}, Data: corpusTestPNG(t), Title: "Harbor body",
	})
	if err != nil {
		t.Fatal(err)
	}
	pub, err := f.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID: f.owner, SourceDocID: "doc-dist-story", SourceRevisionID: "doc-dist-story-rev-1",
		RevisionNumber: 1, Title: "Harbor story",
		Content: "The harbor reopened at dawn after a week of storms.", RequestedBy: f.owner, PublishMode: PublishModeOwner,
	})
	if err != nil {
		t.Fatal(err)
	}
	prov := imgItem.provenance("upload", nil)
	if _, err := f.store.corpus().ExecContext(ctx, `INSERT INTO image_attachments
		(subject_kind,subject_id,image_id,variant,alt_text,provenance_json,status) VALUES (?,?,?,?,?,?,'ready')`,
		publicationImageSubject, pub.PublicationVersionID, imgItem.Asset.ID(), "web", "Harbor illustration", mustJSON(prov)); err != nil {
		t.Fatal(err)
	}
	storyDraft := f.createDraft(distributionCreateDraftRequest{
		SourceKind: distribution.SourceTextureStory, SourceID: pub.PublicationVersionID,
		Platforms: []string{distribution.PlatformBluesky},
	})
	if storyDraft.Source.Image == nil || storyDraft.Source.Image.ImageURL == "" || storyDraft.Source.Image.ImageProvenance == nil ||
		storyDraft.Source.Image.ImageProvenance.Attribution != "Fixture author" {
		t.Fatalf("texture story source image = %+v", storyDraft.Source.Image)
	}
	if storyDraft.Cuts[0].Image == nil || storyDraft.Cuts[0].Image.ImageAlt != "Harbor illustration" {
		t.Fatalf("texture story cut image = %+v", storyDraft.Cuts[0].Image)
	}
}

func TestDistributionTextureStoryDraftRepairsImageWhenReady(t *testing.T) {
	clearDistributionEnv(t)
	f := newDistributionTestFixture(t)
	ctx := context.Background()
	if err := f.svc.StartDistribution(ctx); err != nil {
		t.Fatal(err)
	}
	imgItem, err := f.svc.registerCorpusImage(ctx, ImageRegistration{
		Rights: imagecorpus.Rights{Kind: "cc0", Attribution: "Fixture author"}, Data: corpusTestPNG(t), Title: "Harbor body",
	})
	if err != nil {
		t.Fatal(err)
	}
	pub, err := f.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID: f.owner, SourceDocID: "doc-dist-repair", SourceRevisionID: "doc-dist-repair-rev-1",
		RevisionNumber: 1, Title: "Harbor repair",
		Content: "The harbor reopened at dawn after a week of storms.", RequestedBy: f.owner, PublishMode: PublishModeOwner,
	})
	if err != nil {
		t.Fatal(err)
	}
	body := distributionCreateDraftRequest{
		SourceKind: distribution.SourceTextureStory, SourceID: pub.PublicationVersionID,
		Platforms: []string{distribution.PlatformBluesky},
	}
	before := f.createDraft(body)
	if before.Source.Image != nil {
		t.Fatalf("draft before ready image = %+v", before.Source.Image)
	}
	prov := imgItem.provenance("upload", nil)
	if _, err := f.store.corpus().ExecContext(ctx, `INSERT INTO image_attachments
		(subject_kind,subject_id,image_id,variant,alt_text,provenance_json,status) VALUES (?,?,?,?,?,?,'ready')`,
		publicationImageSubject, pub.PublicationVersionID, imgItem.Asset.ID(), "web", "Harbor illustration", mustJSON(prov)); err != nil {
		t.Fatal(err)
	}
	repaired := f.createDraft(body)
	if repaired.DraftID != before.DraftID {
		t.Fatalf("repaired draft id = %s, want %s", repaired.DraftID, before.DraftID)
	}
	if repaired.Source.Image == nil || repaired.Source.Image.ImageURL == "" || repaired.Source.Image.ImageProvenance == nil ||
		repaired.Source.Image.ImageProvenance.Attribution != "Fixture author" {
		t.Fatalf("repaired source image = %+v", repaired.Source.Image)
	}
	if len(repaired.Cuts) == 0 || repaired.Cuts[0].Image == nil || repaired.Cuts[0].Image.ImageAlt != "Harbor illustration" {
		t.Fatalf("repaired cut image = %+v", repaired.Cuts)
	}
}

func TestDistributionUnconfiguredSocialReturns503AndStaysApproved(t *testing.T) {
	clearDistributionEnv(t)
	f := newDistributionTestFixture(t)
	ctx := context.Background()
	if err := f.svc.StartDistribution(ctx); err != nil {
		t.Fatal(err)
	}
	draft := f.createDraft(manualDraftBody(distribution.PlatformBluesky))
	receipt := f.mintReceipt(draft.DraftID, draft.VersionHash, []string{distribution.PlatformBluesky})
	rec := f.request(http.MethodPost, DistributionPath+"/drafts/"+draft.DraftID+"/approve?owner_id="+f.owner,
		distribution.ApproveInput{VersionHash: draft.VersionHash, Platforms: []string{distribution.PlatformBluesky}}, receipt, true)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "platform not configured") {
		t.Fatalf("unconfigured approve = %d %s", rec.Code, rec.Body)
	}
	var body struct {
		Error string                          `json:"error"`
		Draft *distribution.DistributionDraft `json:"draft"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Draft == nil || body.Draft.State != distribution.StateApproved || body.Draft.Approval == nil {
		t.Fatalf("unconfigured draft = %+v", body.Draft)
	}
	for _, cut := range body.Draft.Cuts {
		if cut.PublishedRef != nil {
			t.Fatalf("unconfigured platform acquired published_ref: %+v", cut)
		}
	}
	// Re-approving the same version with a new receipt is idempotent (no
	// repost, still approved-not-published).
	receipt2 := f.mintReceipt(draft.DraftID, draft.VersionHash, []string{distribution.PlatformBluesky})
	rec2 := f.request(http.MethodPost, DistributionPath+"/drafts/"+draft.DraftID+"/approve?owner_id="+f.owner,
		distribution.ApproveInput{VersionHash: draft.VersionHash, Platforms: []string{distribution.PlatformBluesky}}, receipt2, true)
	if rec2.Code != http.StatusOK {
		t.Fatalf("duplicate approval = %d %s", rec2.Code, rec2.Body)
	}
}

func TestDistributionBootMarksPublishingFailedAndKeepsSchedule(t *testing.T) {
	clearDistributionEnv(t)
	f := newDistributionTestFixture(t)
	ctx := context.Background()
	if err := f.svc.StartDistribution(ctx); err != nil {
		t.Fatal(err)
	}
	aBody := manualDraftBody(distribution.PlatformBluesky)
	aBody.Source.ID = "manual-boot-a"
	a := f.createDraft(aBody)
	bBody := manualDraftBody(distribution.PlatformMastodon)
	bBody.Source.ID = "manual-boot-b"
	b := f.createDraft(bBody)
	if _, err := f.store.corpus().ExecContext(ctx, `UPDATE distribution_drafts SET state='publishing', error='' WHERE draft_id=?`, a.DraftID); err != nil {
		t.Fatal(err)
	}
	future := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	if _, err := f.store.corpus().ExecContext(ctx, `UPDATE distribution_drafts SET state='approved', scheduled_at=? WHERE draft_id=?`, future, b.DraftID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.StartDistribution(ctx); err != nil {
		t.Fatal(err)
	}
	gotA, err := f.svc.GetDistributionDraft(ctx, f.owner, a.DraftID)
	if err != nil || gotA.State != distribution.StateFailed || gotA.Error != "interrupted by a restart" {
		t.Fatalf("publishing row after boot = %+v %v", gotA, err)
	}
	gotB, err := f.svc.GetDistributionDraft(ctx, f.owner, b.DraftID)
	if err != nil || gotB.State != distribution.StateApproved || gotB.ScheduledAt == "" {
		t.Fatalf("scheduled intent after boot = %+v %v", gotB, err)
	}
	if n, err := f.svc.PublishScheduledDistribution(ctx); err != nil || n != 0 {
		t.Fatalf("scheduler before due: n=%d err=%v", n, err)
	}
}

func TestDistributionRoutesRefuseUntrustedCaller(t *testing.T) {
	clearDistributionEnv(t)
	f := newDistributionTestFixture(t)
	if err := f.svc.StartDistribution(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, DistributionPath + "/drafts?owner_id=" + f.owner},
		{http.MethodPost, DistributionPath + "/takes"},
		{http.MethodPost, DistributionPath + "/metrics"},
		{http.MethodGet, DistributionPath + "/calibration?owner_id=" + f.owner},
	} {
		rec := f.request(tc.method, tc.path, nil, "", false)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s untrusted = %d %s", tc.method, tc.path, rec.Code, rec.Body)
		}
	}
}

func TestDistributionNewsletterToAddressesEditInvalidatesVersionAndReceipt(t *testing.T) {
	clearDistributionEnv(t)
	f := newDistributionTestFixture(t)
	draft := f.createDraft(manualDraftBody(distribution.PlatformNewsletter))
	if len(draft.Cuts) != 1 || len(draft.Cuts[0].ToAddresses) != 1 || draft.Cuts[0].ToAddresses[0] != "reader@example.com" {
		t.Fatalf("newsletter draft cuts = %+v", draft.Cuts)
	}
	oldHash := draft.VersionHash
	oldReceipt := f.mintReceipt(draft.DraftID, oldHash, []string{distribution.PlatformNewsletter})
	editedCuts := append([]distribution.DistributionCut(nil), draft.Cuts...)
	editedCuts[0].ToAddresses = []string{"new-reader@example.com"}
	editRec := f.request(http.MethodPut, DistributionPath+"/drafts/"+draft.DraftID+"?owner_id="+f.owner,
		distributionEditDraftRequest{Cuts: editedCuts}, "", true)
	if editRec.Code != http.StatusOK {
		t.Fatalf("edit to_addresses = %d %s", editRec.Code, editRec.Body)
	}
	var edited distribution.DistributionDraft
	if err := json.Unmarshal(editRec.Body.Bytes(), &edited); err != nil {
		t.Fatal(err)
	}
	if edited.VersionHash == oldHash {
		t.Fatalf("to_addresses-only edit did not change version_hash: %s", oldHash)
	}
	staleRec := f.request(http.MethodPost, DistributionPath+"/drafts/"+draft.DraftID+"/approve?owner_id="+f.owner,
		distribution.ApproveInput{VersionHash: oldHash, Platforms: []string{distribution.PlatformNewsletter}}, oldReceipt, true)
	if staleRec.Code != http.StatusConflict {
		t.Fatalf("old version_hash approval = %d %s", staleRec.Code, staleRec.Body)
	}
	wrongReceiptRec := f.request(http.MethodPost, DistributionPath+"/drafts/"+draft.DraftID+"/approve?owner_id="+f.owner,
		distribution.ApproveInput{VersionHash: edited.VersionHash, Platforms: []string{distribution.PlatformNewsletter}}, oldReceipt, true)
	if wrongReceiptRec.Code != http.StatusForbidden {
		t.Fatalf("old receipt for edited newsletter = %d %s", wrongReceiptRec.Code, wrongReceiptRec.Body)
	}
}

func TestDistributionSpokenTakeImportRefusesAnotherOwnersPlatformTake(t *testing.T) {
	clearDistributionEnv(t)
	f := newDistributionTestFixture(t)
	ctx := context.Background()
	take, err := f.svc.PublishTake(ctx, takeIn("owner-a", takeFixtureAudio(10, 0), 10))
	if err != nil {
		t.Fatal(err)
	}
	// User B cannot import user A's live platform take as a distribution take.
	importTake := f.request(http.MethodPost, DistributionPath+"/takes?owner_id=owner-b", distributionTakeInput{
		OwnerID: "owner-b", SourceTakeID: &take.TakeID,
	}, "", true)
	if importTake.Code != http.StatusForbidden {
		t.Fatalf("cross-user CreateDistributionTake = %d %s", importTake.Code, importTake.Body)
	}
	// User B cannot draft from user A's live platform take either.
	importDraft := f.request(http.MethodPost, DistributionPath+"/drafts?owner_id=owner-b", distributionCreateDraftRequest{
		SourceKind: distribution.SourceSpokenTake, SourceID: take.TakeID,
	}, "", true)
	if importDraft.Code != http.StatusForbidden {
		t.Fatalf("cross-user spoken_take draft = %d %s", importDraft.Code, importDraft.Body)
	}
	// The take's own owner can still draft from it.
	ownDraft := f.request(http.MethodPost, DistributionPath+"/drafts?owner_id=owner-a", distributionCreateDraftRequest{
		SourceKind: distribution.SourceSpokenTake, SourceID: take.TakeID,
		Platforms: []string{distribution.PlatformBluesky},
	}, "", true)
	if ownDraft.Code != http.StatusCreated && ownDraft.Code != http.StatusOK {
		t.Fatalf("owner spoken_take draft = %d %s", ownDraft.Code, ownDraft.Body)
	}
}

func TestDistributionCardImageIDParsesURLWithoutProvenance(t *testing.T) {
	const base = "https://choir.news"
	id := "img-" + strings.Repeat("a", 64)
	for _, url := range []string{
		base + PublicImageCorpusPrefix + id + "/square",
		PublicImageCorpusPrefix + id + "/web",
	} {
		img := &distribution.ImageFields{ImageURL: url, ImageProvenance: nil}
		if got := distributionCardImageID(img, base); got != id {
			t.Fatalf("card image id from %q = %q, want %q", url, got, id)
		}
	}
}
