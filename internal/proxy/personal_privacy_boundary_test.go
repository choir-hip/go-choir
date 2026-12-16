package proxy

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computertiers"
	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/owneract"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/sources"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// K9 Station WM8 falsifiable probe:
// A guest bound to a non-platform (personal) computer posting to
// types.StoryPublishPath MUST be refused (403) unless an explicit, valid,
// single-use owneract.ActTexturePublish receipt binds the exact
// (owner_id, computer_id, doc_id, revision_id). A platform computer succeeds
// automatically (PublishModeAuto), while an unreadable tier file fails closed.
func TestPersonalComputerPublishBoundaryRequiresExplicitOwnerAct(t *testing.T) {
	tiers, err := computertiers.Load()
	if err != nil || len(tiers.PlatformComputerIDs()) == 0 {
		t.Fatalf("load tiers: %v", err)
	}
	platformCompID := tiers.PlatformComputerIDs()[0]
	personalCompID := "computer-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if tiers.PlatformComputer(personalCompID) {
		t.Fatalf("test setup error: %s unexpectedly in platform tier", personalCompID)
	}

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := owneract.NewSigner(priv)
	if err != nil {
		t.Fatal(err)
	}
	_, otherPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	forgedSigner, err := owneract.NewSigner(otherPriv)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var published []platform.PublishTextureRequest
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req platform.PublishTextureRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		published = append(published, req)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(platform.PublishTextureResponse{
			PublicationID: "pub-1",
			RoutePath:     "/pub/texture/test-pub1",
			PermalinkPath: "/pub/texture/test-pub1/v1",
			Revision:      req.RevisionNumber,
			State:         "published",
		})
	}))
	defer corpusd.Close()

	makeAutoputer := func(owner string) (*httptest.Server, *int) {
		reads := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			reads++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/texture/documents/doc-1":
				_ = json.NewEncoder(w).Encode(autoputerTextureDocument{DocID: "doc-1", OwnerID: owner, Title: "Personal Note", CurrentRevisionID: "rev-1"})
			case "/api/texture/revisions/rev-1":
				_ = json.NewEncoder(w).Encode(autoputerTextureRevision{RevisionID: "rev-1", DocID: "doc-1", OwnerID: owner, VersionNumber: 1, RevisionHash: "h1", Content: "Personal content."})
			default:
				http.NotFound(w, r)
			}
		}))
		return srv, &reads
	}
	personalAP, personalReads := makeAutoputer("alice")
	defer personalAP.Close()
	platformAP, _ := makeAutoputer("paper-owner")
	defer platformAP.Close()

	guests := map[string]vmctl.GuestOwnership{
		"10.200.1.10": {Found: true, UserID: "alice", ComputerID: personalCompID, ComputerURL: personalAP.URL},
		"10.200.1.20": {Found: true, UserID: "paper-owner", ComputerID: platformCompID, ComputerURL: platformAP.URL},
	}
	vmctlServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			RemoteAddr string `json:"remote_addr"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(guests[strings.Split(req.RemoteAddr, ":")[0]])
	}))
	defer vmctlServer.Close()

	handler, _, _ := testProxyEnv(t)
	handler.cfg.CorpusdURL = corpusd.URL
	handler.vmctlClient = vmctl.NewClient(vmctlServer.URL)
	handler.ownerActSigner = signer
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	handler.ownerActNow = func() time.Time { return now }

	srv := server.NewServer("proxy-test", "0")
	RegisterRoutes(srv, handler)

	postPublish := func(from string, body types.StoryPublishRequest, receiptHeader string) *httptest.ResponseRecorder {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, types.StoryPublishPath, bytes.NewReader(raw))
		req.RemoteAddr = from + ":40000"
		req.Header.Set("Content-Type", "application/json")
		if receiptHeader != "" {
			req.Header.Set(owneract.Header, receiptHeader)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}
	mintReceipt := func(s *owneract.Signer, act owneract.Act, issuedAt time.Time) string {
		t.Helper()
		r, err := s.Mint(act, issuedAt)
		if err != nil {
			t.Fatalf("mint receipt: %v", err)
		}
		enc, err := owneract.Encode(r)
		if err != nil {
			t.Fatalf("encode receipt: %v", err)
		}
		return enc
	}

	// 1. Personal computer WITHOUT explicit owner publish act MUST be refused (403)
	// and MUST NOT even read the personal computer or call corpusd.
	rec := postPublish("10.200.1.10", types.StoryPublishRequest{DocID: "doc-1", RevisionID: "rev-1"}, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("personal computer without owner act = %d %s, want 403", rec.Code, rec.Body)
	}
	mu.Lock()
	if *personalReads != 0 || len(published) != 0 {
		mu.Unlock()
		t.Fatalf("refused personal publish touched computer (%d reads) or corpusd (%d posts)", *personalReads, len(published))
	}
	mu.Unlock()

	// 2. Wrong doc, wrong rev, wrong owner, wrong computer, wrong act kind, forged key, expired -> ALL 403.
	badReceipts := map[string]string{
		"wrong doc": mintReceipt(signer, owneract.Act{
			Kind: owneract.ActTexturePublish, OwnerUserID: "alice", AuthMethod: owneract.AuthMethodSession,
			CredentialRef: "session-jwt-sha256:1", ComputerID: personalCompID, Subject: owneract.TexturePublishSubject("doc-other", "rev-1"),
		}, now),
		"wrong revision": mintReceipt(signer, owneract.Act{
			Kind: owneract.ActTexturePublish, OwnerUserID: "alice", AuthMethod: owneract.AuthMethodSession,
			CredentialRef: "session-jwt-sha256:2", ComputerID: personalCompID, Subject: owneract.TexturePublishSubject("doc-1", "rev-2"),
		}, now),
		"wrong owner": mintReceipt(signer, owneract.Act{
			Kind: owneract.ActTexturePublish, OwnerUserID: "mallory", AuthMethod: owneract.AuthMethodSession,
			CredentialRef: "session-jwt-sha256:3", ComputerID: personalCompID, Subject: owneract.TexturePublishSubject("doc-1", "rev-1"),
		}, now),
		"wrong computer": mintReceipt(signer, owneract.Act{
			Kind: owneract.ActTexturePublish, OwnerUserID: "alice", AuthMethod: owneract.AuthMethodSession,
			CredentialRef: "session-jwt-sha256:4", ComputerID: "computer-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Subject: owneract.TexturePublishSubject("doc-1", "rev-1"),
		}, now),
		"wrong act kind": mintReceipt(signer, owneract.Act{
			Kind: owneract.ActSelfDevModeSet, OwnerUserID: "alice", AuthMethod: owneract.AuthMethodSession,
			CredentialRef: "session-jwt-sha256:5", ComputerID: personalCompID, Subject: owneract.TexturePublishSubject("doc-1", "rev-1"),
		}, now),
		"forged signer": mintReceipt(forgedSigner, owneract.Act{
			Kind: owneract.ActTexturePublish, OwnerUserID: "alice", AuthMethod: owneract.AuthMethodSession,
			CredentialRef: "session-jwt-sha256:6", ComputerID: personalCompID, Subject: owneract.TexturePublishSubject("doc-1", "rev-1"),
		}, now),
		"expired": mintReceipt(signer, owneract.Act{
			Kind: owneract.ActTexturePublish, OwnerUserID: "alice", AuthMethod: owneract.AuthMethodSession,
			CredentialRef: "session-jwt-sha256:7", ComputerID: personalCompID, Subject: owneract.TexturePublishSubject("doc-1", "rev-1"),
		}, now.Add(-owneract.TTL-time.Second)),
	}
	for name, hdr := range badReceipts {
		if rec := postPublish("10.200.1.10", types.StoryPublishRequest{DocID: "doc-1", RevisionID: "rev-1"}, hdr); rec.Code != http.StatusForbidden {
			t.Fatalf("personal publish with %s = %d %s, want 403", name, rec.Code, rec.Body)
		}
	}

	// 3. Personal computer WITH valid owner act for EXACT (alice, personalCompID, doc-1, rev-1) succeeds (201, PublishModeOwner).
	validReceipt := mintReceipt(signer, owneract.Act{
		Kind: owneract.ActTexturePublish, OwnerUserID: "alice", AuthMethod: owneract.AuthMethodSession,
		CredentialRef: "session-jwt-sha256:ok", ComputerID: personalCompID, Subject: owneract.TexturePublishSubject("doc-1", "rev-1"),
	}, now)
	if rec := postPublish("10.200.1.10", types.StoryPublishRequest{DocID: "doc-1", RevisionID: "rev-1"}, validReceipt); rec.Code != http.StatusCreated {
		t.Fatalf("personal publish with valid owner act = %d %s, want 201", rec.Code, rec.Body)
	}
	mu.Lock()
	if len(published) != 1 || published[0].OwnerID != "alice" || published[0].PublishMode != platform.PublishModeOwner {
		mu.Unlock()
		t.Fatalf("personal published = %+v, want PublishModeOwner for alice", published)
	}
	mu.Unlock()

	// 4. Replaying the same owner-act receipt MUST be refused (403).
	if rec := postPublish("10.200.1.10", types.StoryPublishRequest{DocID: "doc-1", RevisionID: "rev-1"}, validReceipt); rec.Code != http.StatusForbidden {
		t.Fatalf("replayed personal owner act = %d %s, want 403", rec.Code, rec.Body)
	}

	// 5. Platform computer succeeds automatically without owner act (PublishModeAuto).
	if rec := postPublish("10.200.1.20", types.StoryPublishRequest{DocID: "doc-1", RevisionID: "rev-1"}, ""); rec.Code != http.StatusCreated {
		t.Fatalf("platform computer publish = %d %s, want 201", rec.Code, rec.Body)
	}
	mu.Lock()
	if len(published) != 2 || published[1].OwnerID != "paper-owner" || published[1].PublishMode != platform.PublishModeAuto {
		mu.Unlock()
		t.Fatalf("platform published = %+v, want PublishModeAuto for paper-owner", published)
	}
	mu.Unlock()

	// 6. Unreadable tier file MUST FAIL CLOSED (refuse even the real platform computer without owner act!).
	origRoster := platformRoster
	platformRoster = func() (computertiers.Tiers, error) { return computertiers.Tiers{}, errors.New("corrupt tier file") }
	t.Cleanup(func() { platformRoster = origRoster })
	if rec := postPublish("10.200.1.20", types.StoryPublishRequest{DocID: "doc-1", RevisionID: "rev-1"}, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("unreadable tier file admitted platform publish: %d %s, want 403", rec.Code, rec.Body)
	}
}

// K9 Station WM8: cross-owner private capture body isolation end-to-end through
// proxy -> corpusd.
func TestProxyPrivateCaptureBodyIsolatedCrossOwner(t *testing.T) {
	mem := objectgraph.NewMemoryStore()
	svc := objectgraph.NewService(objectgraph.Config{Memory: mem, Durable: mem})
	defer svc.Close()
	og := platform.NewObjectGraphHandler(svc, mem)
	og.ConfigureCaptureBodies(t.TempDir())
	corpusMux := http.NewServeMux()
	corpusMux.HandleFunc("/internal/platform/captures", og.HandleCaptures)
	corpusMux.HandleFunc("/internal/platform/captures/bodies/", og.HandleCaptureBody)
	corpusMux.HandleFunc("/internal/platform/captures/", og.HandleCaptureRead)
	corpusd := httptest.NewServer(corpusMux)
	defer corpusd.Close()

	guests := map[string]vmctl.GuestOwnership{
		"10.200.1.2": {Found: true, UserID: "alice", ComputerID: "computer-alice"},
		"10.200.9.2": {Found: true, UserID: "bob", ComputerID: "computer-bob"},
	}
	vmctlServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			RemoteAddr string `json:"remote_addr"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(guests[strings.Split(req.RemoteAddr, ":")[0]])
	}))
	defer vmctlServer.Close()

	handler, _, _ := testProxyEnv(t)
	handler.cfg.CorpusdURL = corpusd.URL
	handler.vmctlClient = vmctl.NewClient(vmctlServer.URL)
	srv := server.NewServer("proxy-test", "0")
	RegisterRoutes(srv, handler)

	items := []sourcegraph.CaptureItem{{Item: sources.Item{
		ID: "priv-1", SourceID: "rss:private", SourceType: sources.SourceTypeRSS,
		Title: "Private Note", Body: "ALICE-PRIVATE-CAPTURE-BODY-CANARY-771",
		URL: "https://private.example/note", FetchedAt: time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC),
	}}}
	raw, _ := json.Marshal(platform.CaptureWriteRequest{OwnerID: "alice", ComputerID: "computer-alice", Items: items})
	postReq := httptest.NewRequest(http.MethodPost, "/internal/platform/captures", bytes.NewReader(raw))
	postReq.RemoteAddr = "10.200.1.2:40000"
	postRec := httptest.NewRecorder()
	srv.ServeHTTP(postRec, postReq)
	var wrote platform.CaptureWriteResponse
	if postRec.Code != http.StatusOK || json.Unmarshal(postRec.Body.Bytes(), &wrote) != nil || wrote.New != 1 {
		t.Fatalf("write capture = %d %s", postRec.Code, postRec.Body)
	}
	obj, err := svc.GetObject(t.Context(), wrote.Captured[0].CaptureID)
	if err != nil {
		t.Fatal(err)
	}
	obj.Metadata = types.StampMetadataLabels(obj.Metadata, types.NewLabelSet(types.OwnerPrivateLabel("capture")))
	if err := mem.PutObject(t.Context(), obj); err != nil {
		t.Fatal(err)
	}
	meta, err := objectgraph.WebCaptureMetadataFromObject(obj)
	if err != nil {
		t.Fatal(err)
	}

	bodyPath := "/internal/platform/captures/bodies/" + strings.TrimPrefix(meta.ContentBlobID, "sha256:")
	// Bob through proxy MUST get 404.
	bobReq := httptest.NewRequest(http.MethodGet, bodyPath, nil)
	bobReq.RemoteAddr = "10.200.9.2:40000"
	bobRec := httptest.NewRecorder()
	srv.ServeHTTP(bobRec, bobReq)
	if bobRec.Code != http.StatusNotFound {
		t.Fatalf("bob read alice private capture body via proxy: %d %q, want 404", bobRec.Code, bobRec.Body)
	}
	// Alice through proxy MUST get 200.
	aliceReq := httptest.NewRequest(http.MethodGet, bodyPath, nil)
	aliceReq.RemoteAddr = "10.200.1.2:40000"
	aliceRec := httptest.NewRecorder()
	srv.ServeHTTP(aliceRec, aliceReq)
	if aliceRec.Code != http.StatusOK || !strings.Contains(aliceRec.Body.String(), "ALICE-PRIVATE-CAPTURE-BODY-CANARY-771") {
		t.Fatalf("alice read own private capture body via proxy: %d %q", aliceRec.Code, aliceRec.Body)
	}
}

// K9 Station WM8 rev2: proxy anonymous aggregate ingress enforces:
//   - 16 KiB cap (413),
//   - DisallowUnknownFields + ValidateAnonAggregateReportAt (400, including
//     out-of-window dates, off-grid covert floats, count > 100k),
//   - host-authoritative owneract.ActAnonAggregateSubmit receipt for personal
//     computers (zero guest self-attestation; 403 when missing/wrong/forged/replayed),
//   - at-most-1 submission per (computer_id, day_bucket) (409 Conflict even with
//     a second valid receipt),
//   - strips ALL caller identity headers before forwarding to corpusd.
func TestProxyAnonAggregateIngressStripsIdentityAndEnforcesSchema(t *testing.T) {
	personalCompID := "computer-cccccccccccccccccccccccccccccccc"

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := owneract.NewSigner(priv)
	if err != nil {
		t.Fatal(err)
	}
	_, otherPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	forgedSigner, err := owneract.NewSigner(otherPriv)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var gotHeaders http.Header
	var gotBody []byte
	corpusdCalls := 0
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		corpusdCalls++
		gotHeaders = r.Header.Clone()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r.Body)
		gotBody = buf.Bytes()
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"accepted":true}`))
	}))
	defer corpusd.Close()

	// Guest VM server MUST NEVER be consulted for opt-in consent!
	guestConsentCalls := 0
	personalAP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		guestConsentCalls++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"opted_in": true})
	}))
	defer personalAP.Close()

	guests := map[string]vmctl.GuestOwnership{
		"10.200.1.30": {Found: true, UserID: "alice-secret-owner", ComputerID: personalCompID, ComputerURL: personalAP.URL},
	}
	vmctlServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			RemoteAddr string `json:"remote_addr"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(guests[strings.Split(req.RemoteAddr, ":")[0]])
	}))
	defer vmctlServer.Close()

	handler, _, _ := testProxyEnv(t)
	handler.cfg.CorpusdURL = corpusd.URL
	handler.vmctlClient = vmctl.NewClient(vmctlServer.URL)
	handler.ownerActSigner = signer
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	handler.ownerActNow = func() time.Time { return now }
	srv := server.NewServer("proxy-test", "0")
	RegisterRoutes(srv, handler)

	send := func(from string, raw []byte, receiptHeader string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, types.WorldMachineAnonAggregatesPath, bytes.NewReader(raw))
		req.RemoteAddr = from + ":40000"
		req.Header.Set("Content-Type", "application/json")
		if receiptHeader != "" {
			req.Header.Set(owneract.Header, receiptHeader)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}
	mintReceipt := func(s *owneract.Signer, act owneract.Act, issuedAt time.Time) string {
		t.Helper()
		r, err := s.Mint(act, issuedAt)
		if err != nil {
			t.Fatalf("mint receipt: %v", err)
		}
		enc, err := owneract.Encode(r)
		if err != nil {
			t.Fatalf("encode receipt: %v", err)
		}
		return enc
	}

	makeValid := func(day string) []byte {
		rep := worldmachine.AnonAggregateReport{
			SchemaVersion:     worldmachine.AnonAggregateSchemaVersion,
			DayBucket:         day,
			MinK:              5,
			TotalSettledCount: 6,
			DeskClasses: []worldmachine.AnonDeskClassBucket{{
				DeskClass:     worldmachine.AnonDeskClassCI,
				SettledCount:  6,
				MeanBrier:     0.12,
				BaseRate:      0.50,
				BaseRateBrier: 0.25,
				SkillOverBase: 0.13,
			}},
		}
		b, _ := json.Marshal(rep)
		return b
	}
	validBytes := makeValid("2026-12-16")

	// 1. Unknown JSON field MUST return HTTP 400.
	withUnknown := `{"schema_version":1,"day_bucket":"2026-12-16","min_k":5,"total_settled_count":6,"owner_id":"alice","desk_classes":[{"desk_class":"ci","settled_count":6,"mean_brier":0.12,"base_rate":0.5,"base_rate_brier":0.25,"skill_over_base":0.13}]}`
	if rec := send("10.200.1.30", []byte(withUnknown), ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d %s, want 400", rec.Code, rec.Body)
	}

	// 2. Schema, bounds, grid quantization, and date-window violations -> HTTP 400.
	for name, bad := range map[string]string{
		"min_k<5":    `{"schema_version":1,"day_bucket":"2026-12-16","min_k":4,"total_settled_count":5,"desk_classes":[{"desk_class":"ci","settled_count":5,"mean_brier":0.1,"base_rate":0.5,"base_rate_brier":0.25,"skill_over_base":0.15}]}`,
		"sub_k":      `{"schema_version":1,"day_bucket":"2026-12-16","min_k":5,"total_settled_count":4,"desk_classes":[{"desk_class":"ci","settled_count":4,"mean_brier":0.1,"base_rate":0.5,"base_rate_brier":0.25,"skill_over_base":0.15}]}`,
		"count>100k": `{"schema_version":1,"day_bucket":"2026-12-16","min_k":5,"total_settled_count":100001,"desk_classes":[{"desk_class":"ci","settled_count":100001,"mean_brier":0.1,"base_rate":0.5,"base_rate_brier":0.25,"skill_over_base":0.15}]}`,
		"off_grid":   `{"schema_version":1,"day_bucket":"2026-12-16","min_k":5,"total_settled_count":5,"desk_classes":[{"desk_class":"ci","settled_count":5,"mean_brier":0.1234,"base_rate":0.5,"base_rate_brier":0.25,"skill_over_base":0.15}]}`,
		"sub_day":    `{"schema_version":1,"day_bucket":"2026-12-16T10:00:00Z","min_k":5,"total_settled_count":5,"desk_classes":[{"desk_class":"ci","settled_count":5,"mean_brier":0.1,"base_rate":0.5,"base_rate_brier":0.25,"skill_over_base":0.15}]}`,
		"date_0001":  `{"schema_version":1,"day_bucket":"0001-01-01","min_k":5,"total_settled_count":5,"desk_classes":[{"desk_class":"ci","settled_count":5,"mean_brier":0.1,"base_rate":0.5,"base_rate_brier":0.25,"skill_over_base":0.15}]}`,
		"date_9999":  `{"schema_version":1,"day_bucket":"9999-12-31","min_k":5,"total_settled_count":5,"desk_classes":[{"desk_class":"ci","settled_count":5,"mean_brier":0.1,"base_rate":0.5,"base_rate_brier":0.25,"skill_over_base":0.15}]}`,
		"date_1850":  `{"schema_version":1,"day_bucket":"1850-06-01","min_k":5,"total_settled_count":5,"desk_classes":[{"desk_class":"ci","settled_count":5,"mean_brier":0.1,"base_rate":0.5,"base_rate_brier":0.25,"skill_over_base":0.15}]}`,
		"bad_enum":   `{"schema_version":1,"day_bucket":"2026-12-16","min_k":5,"total_settled_count":5,"desk_classes":[{"desk_class":"desk:story-secret","settled_count":5,"mean_brier":0.1,"base_rate":0.5,"base_rate_brier":0.25,"skill_over_base":0.15}]}`,
	} {
		if rec := send("10.200.1.30", []byte(bad), ""); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s, want 400", name, rec.Code, rec.Body)
		}
	}

	// 3. Oversize (> 16 KiB) MUST return HTTP 413.
	oversize := bytes.Repeat([]byte(" "), (16<<10)+10)
	if rec := send("10.200.1.30", oversize, ""); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize = %d %s, want 413", rec.Code, rec.Body)
	}

	// 4. Personal computer WITHOUT host-signed owneract receipt -> HTTP 403
	// (even though the guest VM would falsely return opted_in: true!).
	if rec := send("10.200.1.30", validBytes, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("missing owneract receipt = %d %s, want 403", rec.Code, rec.Body)
	}

	// 5. Wrong day_bucket, wrong owner, wrong computer, wrong act kind, forged signer, expired -> ALL 403.
	badReceipts := map[string]string{
		"wrong day": mintReceipt(signer, owneract.Act{
			Kind: owneract.ActAnonAggregateSubmit, OwnerUserID: "alice-secret-owner", AuthMethod: owneract.AuthMethodSession,
			CredentialRef: "sess:1", ComputerID: personalCompID, Subject: owneract.AnonAggregateSubmitSubject("2026-12-15"),
		}, now),
		"wrong owner": mintReceipt(signer, owneract.Act{
			Kind: owneract.ActAnonAggregateSubmit, OwnerUserID: "mallory", AuthMethod: owneract.AuthMethodSession,
			CredentialRef: "sess:2", ComputerID: personalCompID, Subject: owneract.AnonAggregateSubmitSubject("2026-12-16"),
		}, now),
		"wrong computer": mintReceipt(signer, owneract.Act{
			Kind: owneract.ActAnonAggregateSubmit, OwnerUserID: "alice-secret-owner", AuthMethod: owneract.AuthMethodSession,
			CredentialRef: "sess:3", ComputerID: "computer-dddddddddddddddddddddddddddddddd", Subject: owneract.AnonAggregateSubmitSubject("2026-12-16"),
		}, now),
		"wrong act kind": mintReceipt(signer, owneract.Act{
			Kind: owneract.ActTexturePublish, OwnerUserID: "alice-secret-owner", AuthMethod: owneract.AuthMethodSession,
			CredentialRef: "sess:4", ComputerID: personalCompID, Subject: owneract.AnonAggregateSubmitSubject("2026-12-16"),
		}, now),
		"forged signer": mintReceipt(forgedSigner, owneract.Act{
			Kind: owneract.ActAnonAggregateSubmit, OwnerUserID: "alice-secret-owner", AuthMethod: owneract.AuthMethodSession,
			CredentialRef: "sess:5", ComputerID: personalCompID, Subject: owneract.AnonAggregateSubmitSubject("2026-12-16"),
		}, now),
		"expired": mintReceipt(signer, owneract.Act{
			Kind: owneract.ActAnonAggregateSubmit, OwnerUserID: "alice-secret-owner", AuthMethod: owneract.AuthMethodSession,
			CredentialRef: "sess:6", ComputerID: personalCompID, Subject: owneract.AnonAggregateSubmitSubject("2026-12-16"),
		}, now.Add(-owneract.TTL-time.Second)),
	}
	for name, hdr := range badReceipts {
		if rec := send("10.200.1.30", validBytes, hdr); rec.Code != http.StatusForbidden {
			t.Fatalf("bad receipt (%s) = %d %s, want 403", name, rec.Code, rec.Body)
		}
	}

	// 6. Valid host-signed ActAnonAggregateSubmit receipt succeeds (200) and
	// corpusd sees ZERO identity and guest VM was NEVER consulted!
	validReceipt := mintReceipt(signer, owneract.Act{
		Kind: owneract.ActAnonAggregateSubmit, OwnerUserID: "alice-secret-owner", AuthMethod: owneract.AuthMethodSession,
		CredentialRef: "sess:ok-1", ComputerID: personalCompID, Subject: owneract.AnonAggregateSubmitSubject("2026-12-16"),
	}, now)
	if rec := send("10.200.1.30", validBytes, validReceipt); rec.Code != http.StatusOK {
		t.Fatalf("valid host-signed receipt = %d %s, want 200", rec.Code, rec.Body)
	}
	mu.Lock()
	if guestConsentCalls != 0 {
		mu.Unlock()
		t.Fatalf("proxy queried guest VM %d times for opt-in consent, want 0 (host-authoritative only!)", guestConsentCalls)
	}
	if gotHeaders.Get(guestident.HeaderBoundOwner) != "" {
		mu.Unlock()
		t.Fatalf("proxy leaked %s=%q to corpusd", guestident.HeaderBoundOwner, gotHeaders.Get(guestident.HeaderBoundOwner))
	}
	if strings.Contains(string(gotBody), "alice") || strings.Contains(string(gotBody), personalCompID) {
		mu.Unlock()
		t.Fatalf("proxy leaked identity in corpusd body: %s", gotBody)
	}
	mu.Unlock()

	// 7. Replaying the same receipt MUST return 403.
	if rec := send("10.200.1.30", validBytes, validReceipt); rec.Code != http.StatusForbidden {
		t.Fatalf("replayed receipt = %d %s, want 403", rec.Code, rec.Body)
	}

	// 8. A SECOND distinct valid receipt for the SAME (computer_id, day_bucket)
	// MUST return 409 Conflict (at-most-1 submission per computer per UTC day!).
	secondSameDayReceipt := mintReceipt(signer, owneract.Act{
		Kind: owneract.ActAnonAggregateSubmit, OwnerUserID: "alice-secret-owner", AuthMethod: owneract.AuthMethodSession,
		CredentialRef: "sess:ok-2", ComputerID: personalCompID, Subject: owneract.AnonAggregateSubmitSubject("2026-12-16"),
	}, now)
	if rec := send("10.200.1.30", validBytes, secondSameDayReceipt); rec.Code != http.StatusConflict {
		t.Fatalf("second same-day submission = %d %s, want 409", rec.Code, rec.Body)
	}

	// 9. Submitting for a different valid in-window day (2026-12-15) with its own receipt succeeds (200).
	prevDayReceipt := mintReceipt(signer, owneract.Act{
		Kind: owneract.ActAnonAggregateSubmit, OwnerUserID: "alice-secret-owner", AuthMethod: owneract.AuthMethodSession,
		CredentialRef: "sess:ok-3", ComputerID: personalCompID, Subject: owneract.AnonAggregateSubmitSubject("2026-12-15"),
	}, now)
	if rec := send("10.200.1.30", makeValid("2026-12-15"), prevDayReceipt); rec.Code != http.StatusOK {
		t.Fatalf("previous-day submission = %d %s, want 200", rec.Code, rec.Body)
	}
	mu.Lock()
	if corpusdCalls != 2 {
		mu.Unlock()
		t.Fatalf("corpusd received %d calls, want 2", corpusdCalls)
	}
	mu.Unlock()
}

// K9 Station WM8 rev2: Owner-authenticated host mint endpoints on proxy
// mint single-use ActTexturePublish and ActAnonAggregateSubmit receipts ONLY
// for browser sessions or API keys carrying owner:acts (never admin alone!).
func TestProxyOwnerActMintEndpoints(t *testing.T) {
	signer := testOwnerActSigner(t)
	env := newOwnerActEnv(t)
	env.handler.ownerActSigner = signer
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	env.handler.ownerActNow = func() time.Time { return now }

	// 1. Unauthenticated -> 401.
	srv := server.NewServer("proxy-mint-test", "0")
	RegisterRoutes(srv, env.handler)
	unauthReq := httptest.NewRequest(http.MethodPost, "/api/platform/owner-acts/anon-aggregate-submit", strings.NewReader(`{"day_bucket":"2026-12-16"}`))
	unauthRec := httptest.NewRecorder()
	srv.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated mint = %d, want 401", unauthRec.Code)
	}

	// 2. API key with admin (NO owner:acts) -> 403!
	adminOnlyKey := env.key(t, "admin")
	for _, path := range []string{"/api/platform/owner-acts/texture-publish", "/api/platform/owner-acts/anon-aggregate-submit"} {
		body := `{"doc_id":"doc-1","revision_id":"rev-1"}`
		if strings.HasSuffix(path, "anon-aggregate-submit") {
			body = `{"day_bucket":"2026-12-16"}`
		}
		if rec := env.send(t, http.MethodPost, path, body, adminOnlyKey); rec.Code != http.StatusForbidden {
			t.Fatalf("admin-only key on %s = %d %s, want 403", path, rec.Code, rec.Body)
		}
	}

	// 3. Out-of-window day_bucket -> 400.
	if rec := env.send(t, http.MethodPost, "/api/platform/owner-acts/anon-aggregate-submit", `{"day_bucket":"1850-06-01"}`, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("out-of-window mint = %d %s, want 400", rec.Code, rec.Body)
	}

	// 4. Owner browser session mints valid verifiable receipts for both acts.
	verifier, err := owneract.NewVerifier(signer.PublicKey())
	if err != nil {
		t.Fatal(err)
	}

	pubRec := env.send(t, http.MethodPost, "/api/platform/owner-acts/texture-publish", `{"doc_id":"doc-1","revision_id":"rev-1"}`, "")
	if pubRec.Code != http.StatusOK {
		t.Fatalf("owner session mint texture-publish = %d %s, want 200", pubRec.Code, pubRec.Body)
	}
	var pubOut struct {
		Receipt    string `json:"receipt"`
		ComputerID string `json:"computer_id"`
	}
	if err := json.Unmarshal(pubRec.Body.Bytes(), &pubOut); err != nil || pubOut.Receipt == "" {
		t.Fatalf("decode pub mint: %v %s", err, pubRec.Body)
	}
	rPub, err := owneract.Decode(pubOut.Receipt)
	if err != nil {
		t.Fatalf("decode pub receipt: %v", err)
	}
	vPub, err := verifier.Verify(rPub, "computer-a", owneract.ActTexturePublish, now)
	if err != nil {
		t.Fatalf("verify minted pub receipt: %v", err)
	}
	if vPub.OwnerUserID != env.user.ID || vPub.Subject["doc_id"] != "doc-1" || vPub.Subject["revision_id"] != "rev-1" {
		t.Fatalf("minted pub receipt mismatch: %+v", vPub)
	}

	aggRec := env.send(t, http.MethodPost, "/api/platform/owner-acts/anon-aggregate-submit", `{"day_bucket":"2026-12-16"}`, "")
	if aggRec.Code != http.StatusOK {
		t.Fatalf("owner session mint anon-aggregate-submit = %d %s, want 200", aggRec.Code, aggRec.Body)
	}
	var aggOut struct {
		Receipt string `json:"receipt"`
	}
	if err := json.Unmarshal(aggRec.Body.Bytes(), &aggOut); err != nil || aggOut.Receipt == "" {
		t.Fatalf("decode agg mint: %v %s", err, aggRec.Body)
	}
	rAgg, err := owneract.Decode(aggOut.Receipt)
	if err != nil {
		t.Fatalf("decode agg receipt: %v", err)
	}
	vAgg, err := verifier.Verify(rAgg, "computer-a", owneract.ActAnonAggregateSubmit, now)
	if err != nil {
		t.Fatalf("verify minted agg receipt: %v", err)
	}
	if vAgg.OwnerUserID != env.user.ID || vAgg.Subject["day_bucket"] != "2026-12-16" {
		t.Fatalf("minted agg receipt mismatch: %+v", vAgg)
	}

	// 5. API key with write:runtime + owner:acts also succeeds.
	ownerKey := env.key(t, "write:runtime", OwnerActsScope)
	if rec := env.send(t, http.MethodPost, "/api/platform/owner-acts/anon-aggregate-submit", `{"day_bucket":"2026-12-16"}`, ownerKey); rec.Code != http.StatusOK {
		t.Fatalf("owner:acts key mint = %d %s, want 200", rec.Code, rec.Body)
	}
}
