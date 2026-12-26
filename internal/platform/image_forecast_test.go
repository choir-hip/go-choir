package platform

// Failure list for VIS-2 editorial image forecasts & non-author outcome settlement (written first):
//  1. Retrying POST /internal/platform/images/forecast with the same idempotency_key
//     duplicates rows instead of returning the existing forecast idempotently.
//  2. Invalid/unbounded forecast fields pass validation: expected_fit or
//     expected_multi_photo outside [0,1], NaN/Inf, invalid desk/stage/predicted_action,
//     >6 candidate_ids, >16 entities, oversized/control-char rationale or section,
//     or unknown JSON fields.
//  3. Unbound callers, foreign bound guests, or non-platform computers are admitted
//     to forecast, settle, or priors routes.
//  4. Research open forecast is NOT auto-settled by Texture's SelectPublicationImage
//     (fit_actual=true, exact Brier) or RefuseStoryImage (fit_actual=false, exact Brier).
//  5. Texture open forecast IS self-settled by Texture's own SelectPublicationImage /
//     RefuseStoryImage (Learning Engine Rule 1 violation: settled must stay false while
//     action_taken and selected_image_id are recorded).
//  6. External settle route permits self-settlement (actor_desk == forecast.desk),
//     permits author desks ("research"/"texture"), permits "texture_decision" or
//     invalid oracle_kind, or lets a bound guest settle as "engagement"/"owner".
//  7. External settle fails idempotent replay or overwrites a conflicting outcome
//     instead of returning 409 Conflict, or allows cross-owner/cross-computer settle.
//  8. Stored og_objects row lacks metadata keys queried by status-podcast-discourse
//     (object_kind='choir.image_forecast', status='open'|'settled', settled_at, settled,
//     doc_id, desk, stage, section, predicted_action, created_at).
//  9. GET /internal/platform/images/priors leaks another owner's rows, ignores desk/section
//     filters, miscomputes settled_count/open_count/hit_rate/mean_brier/multi_photo_rate,
//     or divides by zero on empty sets.

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

func newForecastTestMux(t *testing.T, f *vecFixture) *http.ServeMux {
	t.Helper()
	h := NewObjectGraphHandler(nil, f.og)
	h.ConfigureReadyList(f.svc)
	if err := h.ConfigureGuestBinding(fakeGuestLookup{
		"10.200.1.2": {Found: true, UserID: editorialTestOwner, ComputerID: editorialTestComputer},
		"10.200.1.9": {Found: true, UserID: "other-owner", ComputerID: "computer-other"},
	}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc(ImageForecastPath, h.HandleImageForecast)
	mux.HandleFunc(ImageForecastSettlePath, h.HandleImageForecastSettle)
	mux.HandleFunc(ImagePriorsPath, h.HandleImagePriors)
	return mux
}

func doForecastHTTP(mux *http.ServeMux, method, target, body, remoteAddr string, internal bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	}
	if internal {
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("X-Internal-Caller", "true")
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func boolPtr(b bool) *bool { return &b }

func TestImageForecastCreateIdempotentAndMetadataKeys(t *testing.T) { // 1, 8
	f := newEditorialFixture(t)
	ctx := context.Background()

	req := ImageForecastRequest{
		OwnerID:            editorialTestOwner,
		ComputerID:         editorialTestComputer,
		DocID:              "doc-solar-1",
		Desk:               "research",
		Stage:              "pre_view",
		Section:            "energy",
		Entities:           []string{"Harbor Authority"},
		CandidateIDs:       []string{"img-1", "img-2"},
		ExpectedFit:        0.8,
		ExpectedMultiPhoto: 0.4,
		PredictedAction:    "select",
		Rationale:          "Harbor solar array photo should fit the lead.",
		IdempotencyKey:     "idem-1",
	}
	res1, err := f.svc.RecordImageForecast(ctx, req)
	if err != nil {
		t.Fatalf("first RecordImageForecast: %v", err)
	}
	if !res1.Created || res1.ForecastID == "" || res1.Forecast.Settled || res1.Forecast.Status != "open" {
		t.Fatalf("unexpected first result: %+v", res1)
	}
	// Retry with same idempotency key and stage returns the exact same forecast without duplicating.
	res2, err := f.svc.RecordImageForecast(ctx, req)
	if err != nil {
		t.Fatalf("second RecordImageForecast: %v", err)
	}
	if res2.Created || res2.ForecastID != res1.ForecastID {
		t.Fatalf("retry not idempotent: first=%+v second=%+v", res1, res2)
	}
	// Same idempotency key across a different stage creates a distinct forecast (Seat 1 B2).
	reqPost := req
	reqPost.Stage = "post_view"
	reqPost.ExpectedFit = 0.95
	resPost, err := f.svc.RecordImageForecast(ctx, reqPost)
	if err != nil {
		t.Fatalf("post_view with same idempotency_key: %v", err)
	}
	if !resPost.Created || resPost.ForecastID == res1.ForecastID || resPost.Forecast.Stage != "post_view" {
		t.Fatalf("same key across stages collided: pre=%+v post=%+v", res1, resPost)
	}
	// Same idempotency key and stage with a different payload returns 409 Conflict.
	reqConflict := req
	reqConflict.ExpectedFit = 0.25
	if _, err := f.svc.RecordImageForecast(ctx, reqConflict); err == nil || forecastHTTPStatus(err) != http.StatusConflict {
		t.Fatalf("conflicting idempotency replay = %v, want 409 Conflict", err)
	}
	objs, err := f.og.ListObjects(ctx, objectgraph.ListFilter{Kind: ogKindImageForecast, OwnerID: editorialTestOwner, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 2 {
		t.Fatalf("got %d stored forecast rows, want 2 (pre_view + post_view)", len(objs))
	}
	preObj, err := f.og.GetObject(ctx, res1.ForecastID)
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(preObj.Metadata, &meta); err != nil {
		t.Fatalf("decode metadata: %v", err)
	}
	for _, k := range []string{"doc_id", "desk", "stage", "section", "predicted_action", "settled", "status", "created_at"} {
		if _, ok := meta[k]; !ok {
			t.Errorf("metadata missing required key %q: %v", k, meta)
		}
	}
	if meta["settled"] != false || meta["status"] != "open" || meta["doc_id"] != "doc-solar-1" || meta["desk"] != "research" || meta["stage"] != "pre_view" || meta["section"] != "energy" || meta["predicted_action"] != "select" {
		t.Fatalf("unexpected open metadata: %v", meta)
	}
	if sa, _ := meta["settled_at"].(string); sa != "" {
		t.Fatalf("open forecast must not have settled_at, got %q", sa)
	}
	// Distinct forecast without idempotency key creates a separate row.
	reqNoKey := req
	reqNoKey.IdempotencyKey = ""
	res3, err := f.svc.RecordImageForecast(ctx, reqNoKey)
	if err != nil {
		t.Fatalf("RecordImageForecast without key: %v", err)
	}
	if !res3.Created || res3.ForecastID == res1.ForecastID {
		t.Fatalf("expected distinct forecast without idempotency key: %+v vs %+v", res1, res3)
	}
}

func TestImageForecastValidationBounds(t *testing.T) { // 2
	f := newEditorialFixture(t)
	ctx := context.Background()

	base := ImageForecastRequest{
		OwnerID:            editorialTestOwner,
		ComputerID:         editorialTestComputer,
		DocID:              "doc-val",
		Desk:               "research",
		Stage:              "post_view",
		ExpectedFit:        0.5,
		ExpectedMultiPhoto: 0.2,
		PredictedAction:    "select",
	}
	cases := []struct {
		name string
		mut  func(*ImageForecastRequest)
	}{
		{"missing owner", func(r *ImageForecastRequest) { r.OwnerID = "" }},
		{"missing doc", func(r *ImageForecastRequest) { r.DocID = "" }},
		{"bad desk", func(r *ImageForecastRequest) { r.Desk = "management" }},
		{"bad stage", func(r *ImageForecastRequest) { r.Stage = "after_publish" }},
		{"bad action", func(r *ImageForecastRequest) { r.PredictedAction = "ignore" }},
		{"fit below 0", func(r *ImageForecastRequest) { r.ExpectedFit = -0.01 }},
		{"fit above 1", func(r *ImageForecastRequest) { r.ExpectedFit = 1.01 }},
		{"fit NaN", func(r *ImageForecastRequest) { r.ExpectedFit = math.NaN() }},
		{"fit Inf", func(r *ImageForecastRequest) { r.ExpectedFit = math.Inf(1) }},
		{"multi below 0", func(r *ImageForecastRequest) { r.ExpectedMultiPhoto = -0.1 }},
		{"multi above 1", func(r *ImageForecastRequest) { r.ExpectedMultiPhoto = 1.5 }},
		{"multi NaN", func(r *ImageForecastRequest) { r.ExpectedMultiPhoto = math.NaN() }},
		{"7 candidates", func(r *ImageForecastRequest) { r.CandidateIDs = []string{"a", "b", "c", "d", "e", "f", "g"} }},
		{"17 entities", func(r *ImageForecastRequest) { r.Entities = make([]string, 17) }},
		{"rationale too long", func(r *ImageForecastRequest) { r.Rationale = strings.Repeat("r", 1001) }},
		{"rationale control char", func(r *ImageForecastRequest) { r.Rationale = "bad\x00text" }},
		{"section too long", func(r *ImageForecastRequest) { r.Section = strings.Repeat("s", 129) }},
	}
	for _, tc := range cases {
		req := base
		tc.mut(&req)
		if _, err := f.svc.RecordImageForecast(ctx, req); err == nil {
			t.Errorf("%s: expected validation error, got nil", tc.name)
		}
	}
}

func TestImageForecastAutoSettlementRespectsRule1(t *testing.T) { // 4, 5, 8
	f := newEditorialFixture(t)
	ctx := context.Background()
	img := registerStoryImage(t, f, 901, commonsRights("Harbor solar.jpg"))

	// Story 1: SelectPublicationImage settles Research forecast (fit_actual=true)
	// and leaves Texture forecast OPEN (settled=false, action_taken="select").
	docSelect := "doc-auto-select"
	publishEditorialStory(t, f.svc, editorialTestOwner, editorialTestComputer, docSelect, 1, "Harbor Solar", "Harbor solar story body text.")
	rf1, err := f.svc.RecordImageForecast(ctx, ImageForecastRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: docSelect,
		Desk: "research", Stage: "post_view", Section: "energy",
		ExpectedFit: 0.7, ExpectedMultiPhoto: 0.3, PredictedAction: "select", IdempotencyKey: "rf1",
	})
	if err != nil {
		t.Fatal(err)
	}
	tf1, err := f.svc.RecordImageForecast(ctx, ImageForecastRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: docSelect,
		Desk: "texture", Stage: "post_view", Section: "energy",
		ExpectedFit: 0.9, ExpectedMultiPhoto: 0.5, PredictedAction: "select", IdempotencyKey: "tf1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SelectPublicationImage(ctx, PublicationImageRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: docSelect,
		Action: "select", CandidateID: img.Asset.ID(), AltText: "Harbor solar array",
	}); err != nil {
		t.Fatalf("SelectPublicationImage: %v", err)
	}
	gotRF1, err := f.svc.getImageForecast(ctx, rf1.ForecastID)
	if err != nil {
		t.Fatal(err)
	}
	wantBrier1 := (0.7 - 1.0) * (0.7 - 1.0)
	if !gotRF1.Settled || gotRF1.Status != "settled" || gotRF1.SettlerDesk != "texture" ||
		gotRF1.OracleKind != "texture_decision" || gotRF1.OutcomeAction != "select" ||
		gotRF1.SelectedImageID != img.Asset.ID() || gotRF1.FitActual == nil || !*gotRF1.FitActual ||
		gotRF1.SettledAt == "" || gotRF1.Brier == nil || math.Abs(*gotRF1.Brier-wantBrier1) > 1e-9 {
		t.Fatalf("research forecast not properly settled on select: %+v", gotRF1)
	}
	// Verify object metadata carries settled_at and status='settled' for status-podcast-discourse.
	objRF1, err := f.og.GetObject(ctx, rf1.ForecastID)
	if err != nil {
		t.Fatal(err)
	}
	var metaRF1 map[string]any
	if err := json.Unmarshal(objRF1.Metadata, &metaRF1); err != nil {
		t.Fatal(err)
	}
	if metaRF1["settled"] != true || metaRF1["status"] != "settled" || strings.TrimSpace(metaRF1["settled_at"].(string)) == "" {
		t.Fatalf("settled metadata missing status-podcast-discourse keys: %v", metaRF1)
	}
	// Texture forecast must NOT self-settle.
	gotTF1, err := f.svc.getImageForecast(ctx, tf1.ForecastID)
	if err != nil {
		t.Fatal(err)
	}
	if gotTF1.Settled || gotTF1.Status != "open" || gotTF1.SettledAt != "" ||
		gotTF1.ActionTaken != "select" || gotTF1.SelectedImageID != img.Asset.ID() {
		t.Fatalf("texture forecast violated Rule 1 (self-settled): %+v", gotTF1)
	}
	// A subsequent RefuseStoryImage keeps the first recorded decision without
	// overwriting action_taken or leaving a stale SelectedImageID.
	if _, err := f.svc.RefuseStoryImage(ctx, PublicationImageRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: docSelect,
		Action: "refuse", Reason: "later reconsideration",
	}); err != nil {
		t.Fatalf("follow-up RefuseStoryImage: %v", err)
	}
	gotTF1After, err := f.svc.getImageForecast(ctx, tf1.ForecastID)
	if err != nil {
		t.Fatal(err)
	}
	if gotTF1After.Settled || gotTF1After.ActionTaken != "select" || gotTF1After.SelectedImageID != img.Asset.ID() {
		t.Fatalf("later refuse rewrote first open texture decision: %+v", gotTF1After)
	}

	// Story 2: RefuseStoryImage settles Research forecast (fit_actual=false)
	// and leaves Texture forecast OPEN (action_taken="refuse").
	docRefuse := "doc-auto-refuse"
	publishEditorialStory(t, f.svc, editorialTestOwner, editorialTestComputer, docRefuse, 1, "Harbor Refuse", "Harbor refuse story body text.")
	rf2, err := f.svc.RecordImageForecast(ctx, ImageForecastRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: docRefuse,
		Desk: "research", Stage: "pre_view", Section: "policy",
		ExpectedFit: 0.6, ExpectedMultiPhoto: 0.1, PredictedAction: "select", IdempotencyKey: "rf2",
	})
	if err != nil {
		t.Fatal(err)
	}
	tf2, err := f.svc.RecordImageForecast(ctx, ImageForecastRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: docRefuse,
		Desk: "texture", Stage: "pre_view", Section: "policy",
		ExpectedFit: 0.2, ExpectedMultiPhoto: 0.0, PredictedAction: "refuse", IdempotencyKey: "tf2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.RefuseStoryImage(ctx, PublicationImageRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: docRefuse,
		Action: "refuse", Reason: "no photo honestly fits",
	}); err != nil {
		t.Fatalf("RefuseStoryImage: %v", err)
	}
	gotRF2, err := f.svc.getImageForecast(ctx, rf2.ForecastID)
	if err != nil {
		t.Fatal(err)
	}
	wantBrier2 := (0.6 - 0.0) * (0.6 - 0.0)
	if !gotRF2.Settled || gotRF2.Status != "settled" || gotRF2.SettlerDesk != "texture" ||
		gotRF2.OracleKind != "texture_decision" || gotRF2.OutcomeAction != "refuse" ||
		gotRF2.FitActual == nil || *gotRF2.FitActual || gotRF2.Brier == nil || math.Abs(*gotRF2.Brier-wantBrier2) > 1e-9 {
		t.Fatalf("research forecast not properly settled on refuse: %+v", gotRF2)
	}
	gotTF2, err := f.svc.getImageForecast(ctx, tf2.ForecastID)
	if err != nil {
		t.Fatal(err)
	}
	if gotTF2.Settled || gotTF2.Status != "open" || gotTF2.ActionTaken != "refuse" {
		t.Fatalf("texture forecast violated Rule 1 on refuse: %+v", gotTF2)
	}
}

func TestImageForecastSettleAuthRule1IdempotenceAndConflict(t *testing.T) { // 3, 6, 7
	f := newEditorialFixture(t)
	mux := newForecastTestMux(t, f)
	ctx := context.Background()

	tf, err := f.svc.RecordImageForecast(ctx, ImageForecastRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: "doc-ext",
		Desk: "texture", Stage: "post_view", Section: "tech",
		ExpectedFit: 0.8, ExpectedMultiPhoto: 0.7, PredictedAction: "multi_figure", IdempotencyKey: "tf-ext",
	})
	if err != nil {
		t.Fatal(err)
	}

	post := func(path string, payload map[string]any, remote string, internal bool) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(payload)
		return doForecastHTTP(mux, http.MethodPost, path, string(raw), remote, internal)
	}

	// Auth / tier refusals on forecast create.
	if rec := post(ImageForecastPath, map[string]any{
		"owner_id": editorialTestOwner, "computer_id": editorialTestComputer, "doc_id": "d",
		"desk": "research", "stage": "pre_view", "expected_fit": 0.5, "expected_multi_photo": 0.1, "predicted_action": "select",
	}, "10.200.9.9:1234", false); rec.Code != http.StatusForbidden {
		t.Fatalf("unbound caller on forecast = %d, want 403", rec.Code)
	}
	if rec := post(ImageForecastPath, map[string]any{
		"owner_id": "other-owner", "computer_id": "computer-other", "doc_id": "d",
		"desk": "research", "stage": "pre_view", "expected_fit": 0.5, "expected_multi_photo": 0.1, "predicted_action": "select",
	}, "10.200.1.9:1234", false); rec.Code != http.StatusForbidden {
		t.Fatalf("non-platform guest on forecast = %d, want 403", rec.Code)
	}

	// Rule 1 refusals on settle.
	for _, tc := range []struct {
		name     string
		body     map[string]any
		remote   string
		internal bool
		want     int
	}{
		{"self desk texture", map[string]any{"owner_id": editorialTestOwner, "computer_id": editorialTestComputer, "forecast_id": tf.ForecastID, "fit_actual": true, "oracle_kind": "verifier", "actor_desk": "texture"}, "", true, http.StatusForbidden},
		{"author desk case insensitive", map[string]any{"owner_id": editorialTestOwner, "computer_id": editorialTestComputer, "forecast_id": tf.ForecastID, "fit_actual": true, "oracle_kind": "management", "actor_desk": "TEXTURE"}, "", true, http.StatusForbidden},
		{"spoofed texture sub-address", map[string]any{"owner_id": editorialTestOwner, "computer_id": editorialTestComputer, "forecast_id": tf.ForecastID, "fit_actual": true, "oracle_kind": "verifier", "actor_desk": "texture:doc-ext"}, "10.200.1.2:4444", false, http.StatusForbidden},
		{"spoofed desk prefix", map[string]any{"owner_id": editorialTestOwner, "computer_id": editorialTestComputer, "forecast_id": tf.ForecastID, "fit_actual": true, "oracle_kind": "verifier", "actor_desk": "desk:texture"}, "10.200.1.2:4444", false, http.StatusForbidden},
		{"spoofed arbitrary actor", map[string]any{"owner_id": editorialTestOwner, "computer_id": editorialTestComputer, "forecast_id": tf.ForecastID, "fit_actual": true, "oracle_kind": "verifier", "actor_desk": "anything-at-all"}, "10.200.1.2:4444", false, http.StatusForbidden},
		{"spoofed research sub-address", map[string]any{"owner_id": editorialTestOwner, "computer_id": editorialTestComputer, "forecast_id": tf.ForecastID, "fit_actual": true, "oracle_kind": "verifier", "actor_desk": "research:doc-ext"}, "10.200.1.2:4444", false, http.StatusForbidden},
		{"spoofed research-web actor", map[string]any{"owner_id": editorialTestOwner, "computer_id": editorialTestComputer, "forecast_id": tf.ForecastID, "fit_actual": true, "oracle_kind": "verifier", "actor_desk": "research-web"}, "10.200.1.2:4444", false, http.StatusForbidden},
		{"bound guest verifier spoofing owner actor_desk", map[string]any{"owner_id": editorialTestOwner, "computer_id": editorialTestComputer, "forecast_id": tf.ForecastID, "fit_actual": true, "oracle_kind": "verifier", "actor_desk": "owner"}, "10.200.1.2:4444", false, http.StatusForbidden},
		{"research desk disallowed on external settle", map[string]any{"owner_id": editorialTestOwner, "computer_id": editorialTestComputer, "forecast_id": tf.ForecastID, "fit_actual": true, "oracle_kind": "verifier", "actor_desk": "research"}, "", true, http.StatusForbidden},
		{"texture_decision rejected on external settle", map[string]any{"owner_id": editorialTestOwner, "computer_id": editorialTestComputer, "forecast_id": tf.ForecastID, "fit_actual": true, "oracle_kind": "texture_decision", "actor_desk": "verifier"}, "", true, http.StatusForbidden},
		{"invalid oracle_kind", map[string]any{"owner_id": editorialTestOwner, "computer_id": editorialTestComputer, "forecast_id": tf.ForecastID, "fit_actual": true, "oracle_kind": "self", "actor_desk": "verifier"}, "", true, http.StatusForbidden},
		{"guest cannot settle as owner", map[string]any{"owner_id": editorialTestOwner, "computer_id": editorialTestComputer, "forecast_id": tf.ForecastID, "fit_actual": true, "oracle_kind": "owner", "actor_desk": "owner"}, "10.200.1.2:4444", false, http.StatusForbidden},
		{"guest cannot settle as engagement", map[string]any{"owner_id": editorialTestOwner, "computer_id": editorialTestComputer, "forecast_id": tf.ForecastID, "fit_actual": true, "oracle_kind": "engagement", "actor_desk": "engagement"}, "10.200.1.2:4444", false, http.StatusForbidden},
		{"foreign owner rejected", map[string]any{"owner_id": "other-owner", "computer_id": editorialTestComputer, "forecast_id": tf.ForecastID, "fit_actual": true, "oracle_kind": "verifier", "actor_desk": "verifier"}, "", true, http.StatusForbidden},
		{"missing fit_actual", map[string]any{"owner_id": editorialTestOwner, "computer_id": editorialTestComputer, "forecast_id": tf.ForecastID, "oracle_kind": "verifier", "actor_desk": "verifier"}, "", true, http.StatusBadRequest},
	} {
		rec := post(ImageForecastSettlePath, tc.body, tc.remote, tc.internal)
		if rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d: %s", tc.name, rec.Code, tc.want, rec.Body.String())
		}
	}

	// Valid bound-guest management/verifier settlement succeeds with exact Brier and MultiBrier.
	settleBody := map[string]any{
		"owner_id": editorialTestOwner, "computer_id": editorialTestComputer, "forecast_id": tf.ForecastID,
		"fit_actual": true, "multi_photo_actual": true,
		"oracle_kind": "verifier", "actor_desk": "verifier", "evidence_ref": "verify-123",
	}
	rec1 := post(ImageForecastSettlePath, settleBody, "10.200.1.2:4444", false)
	if rec1.Code != http.StatusOK {
		t.Fatalf("valid settle = %d: %s", rec1.Code, rec1.Body.String())
	}
	var out1 ImageForecastResult
	if err := json.NewDecoder(bytes.NewReader(rec1.Body.Bytes())).Decode(&out1); err != nil {
		t.Fatal(err)
	}
	wantBrier := (0.8 - 1.0) * (0.8 - 1.0)
	wantMultiBrier := (0.7 - 1.0) * (0.7 - 1.0)
	if !out1.Forecast.Settled || out1.Forecast.Status != "settled" || out1.Forecast.OracleKind != "verifier" ||
		out1.Forecast.Brier == nil || math.Abs(*out1.Forecast.Brier-wantBrier) > 1e-9 ||
		out1.Forecast.MultiBrier == nil || math.Abs(*out1.Forecast.MultiBrier-wantMultiBrier) > 1e-9 {
		t.Fatalf("unexpected settled result: %+v", out1)
	}

	// Idempotent replay returns 200 OK with same settled_at.
	rec2 := post(ImageForecastSettlePath, settleBody, "10.200.1.2:4444", false)
	if rec2.Code != http.StatusOK {
		t.Fatalf("idempotent replay = %d: %s", rec2.Code, rec2.Body.String())
	}
	var out2 ImageForecastResult
	_ = json.NewDecoder(bytes.NewReader(rec2.Body.Bytes())).Decode(&out2)
	if out2.Forecast.SettledAt != out1.Forecast.SettledAt || out2.Created {
		t.Fatalf("replay mutated settlement: %+v vs %+v", out1, out2)
	}

	// Conflicting double-settlement returns 409 Conflict.
	conflictBody := map[string]any{
		"owner_id": editorialTestOwner, "computer_id": editorialTestComputer, "forecast_id": tf.ForecastID,
		"fit_actual": false, "multi_photo_actual": true,
		"oracle_kind": "verifier", "actor_desk": "verifier",
	}
	if rec3 := post(ImageForecastSettlePath, conflictBody, "", true); rec3.Code != http.StatusConflict {
		t.Fatalf("conflicting settle = %d, want 409: %s", rec3.Code, rec3.Body.String())
	}

	// Internal caller can settle another forecast as owner/engagement.
	tfOwner, err := f.svc.RecordImageForecast(ctx, ImageForecastRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: "doc-own",
		Desk: "texture", Stage: "post_view", Section: "tech",
		ExpectedFit: 0.3, ExpectedMultiPhoto: 0.2, PredictedAction: "refuse", IdempotencyKey: "tf-own",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec := post(ImageForecastSettlePath, map[string]any{
		"owner_id": editorialTestOwner, "computer_id": editorialTestComputer, "forecast_id": tfOwner.ForecastID,
		"fit_actual": false, "oracle_kind": "owner", "actor_desk": "owner",
	}, "", true); rec.Code != http.StatusOK {
		t.Fatalf("internal owner settle = %d: %s", rec.Code, rec.Body.String())
	}
	// Ensure fakeGuestLookup matches vmctl import usage.
	var _ = vmctl.GuestOwnership{}
}

func TestImagePriorsAggregationAndFiltering(t *testing.T) { // 9
	f := newEditorialFixture(t)
	mux := newForecastTestMux(t, f)
	ctx := context.Background()

	// Empty set returns zeros without NaN/Inf.
	emptyRec := doForecastHTTP(mux, http.MethodGet, ImagePriorsPath+"?owner_id="+editorialTestOwner+"&computer_id="+editorialTestComputer, "", "", true)
	if emptyRec.Code != http.StatusOK {
		t.Fatalf("empty priors = %d: %s", emptyRec.Code, emptyRec.Body.String())
	}
	var empty ImagePriorsResult
	if err := json.Unmarshal(emptyRec.Body.Bytes(), &empty); err != nil {
		t.Fatal(err)
	}
	if empty.Total != 0 || empty.SettledCount != 0 || empty.OpenCount != 0 || empty.HitRate != 0 || empty.MeanBrier != 0 || empty.MultiPhotoRate != 0 {
		t.Fatalf("unexpected empty priors: %+v", empty)
	}

	// Seed 2 settled + 1 open for research/energy, 1 settled for texture/tech.
	r1, _ := f.svc.RecordImageForecast(ctx, ImageForecastRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: "p1",
		Desk: "research", Stage: "post_view", Section: "energy",
		ExpectedFit: 0.8, ExpectedMultiPhoto: 0.6, PredictedAction: "select", IdempotencyKey: "p1",
	})
	r2, _ := f.svc.RecordImageForecast(ctx, ImageForecastRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: "p2",
		Desk: "research", Stage: "post_view", Section: "energy",
		ExpectedFit: 0.6, ExpectedMultiPhoto: 0.2, PredictedAction: "select", IdempotencyKey: "p2",
	})
	_, _ = f.svc.RecordImageForecast(ctx, ImageForecastRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: "p3",
		Desk: "research", Stage: "pre_view", Section: "energy",
		ExpectedFit: 0.5, ExpectedMultiPhoto: 0.1, PredictedAction: "select", IdempotencyKey: "p3",
	})
	t1, _ := f.svc.RecordImageForecast(ctx, ImageForecastRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: "p4",
		Desk: "texture", Stage: "post_view", Section: "tech",
		ExpectedFit: 0.9, ExpectedMultiPhoto: 0.8, PredictedAction: "multi_figure", IdempotencyKey: "p4",
	})
	if _, err := f.svc.SettleImageForecast(ctx, ImageForecastSettleRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, ForecastID: r1.ForecastID,
		FitActual: boolPtr(true), MultiPhotoActual: boolPtr(true), OracleKind: "verifier", ActorDesk: "verifier",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SettleImageForecast(ctx, ImageForecastSettleRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, ForecastID: r2.ForecastID,
		FitActual: boolPtr(false), MultiPhotoActual: boolPtr(false), OracleKind: "verifier", ActorDesk: "verifier",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SettleImageForecast(ctx, ImageForecastSettleRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, ForecastID: t1.ForecastID,
		FitActual: boolPtr(true), MultiPhotoActual: boolPtr(true), OracleKind: "management", ActorDesk: "management",
	}); err != nil {
		t.Fatal(err)
	}

	// Unfiltered overall check: settled=3, open=1, hit=2/3, brier=(0.04+0.36+0.01)/3, multi=2/3.
	allRec := doForecastHTTP(mux, http.MethodGet, ImagePriorsPath+"?owner_id="+editorialTestOwner+"&computer_id="+editorialTestComputer, "", "10.200.1.2:4444", false)
	if allRec.Code != http.StatusOK {
		t.Fatalf("all priors = %d: %s", allRec.Code, allRec.Body.String())
	}
	var all ImagePriorsResult
	if err := json.Unmarshal(allRec.Body.Bytes(), &all); err != nil {
		t.Fatal(err)
	}
	wantMeanBrier := (0.04 + 0.36 + 0.01) / 3.0
	if all.Total != 4 || all.SettledCount != 3 || all.OpenCount != 1 ||
		math.Abs(all.HitRate-2.0/3.0) > 1e-6 || math.Abs(all.MeanBrier-wantMeanBrier) > 1e-6 ||
		all.MultiPhotoCount != 3 || math.Abs(all.MultiPhotoRate-2.0/3.0) > 1e-6 || len(all.Groups) != 2 {
		t.Fatalf("unexpected overall priors: %+v", all)
	}

	// Filtered by desk=research&section=energy.
	filtRec := doForecastHTTP(mux, http.MethodGet, ImagePriorsPath+"?owner_id="+editorialTestOwner+"&computer_id="+editorialTestComputer+"&desk=research&section=energy", "", "", true)
	if filtRec.Code != http.StatusOK {
		t.Fatalf("filtered priors = %d: %s", filtRec.Code, filtRec.Body.String())
	}
	var filt ImagePriorsResult
	if err := json.Unmarshal(filtRec.Body.Bytes(), &filt); err != nil {
		t.Fatal(err)
	}
	if filt.Total != 3 || filt.SettledCount != 2 || filt.OpenCount != 1 ||
		math.Abs(filt.HitRate-0.5) > 1e-6 || math.Abs(filt.MeanBrier-0.2) > 1e-6 ||
		len(filt.Groups) != 1 || filt.Groups[0].Desk != "research" || filt.Groups[0].Section != "energy" {
		t.Fatalf("unexpected filtered priors: %+v", filt)
	}

	// Filtered by desk=research&section=energy with limit=2 still finds matching rows
	// even when newer rows from another section fill the first limit slots.
	for i := 0; i < 4; i++ {
		_, _ = f.svc.RecordImageForecast(ctx, ImageForecastRequest{
			OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: "other-" + string(rune('a'+i)),
			Desk: "texture", Stage: "pre_view", Section: "sports",
			ExpectedFit: 0.5, ExpectedMultiPhoto: 0.1, PredictedAction: "select", IdempotencyKey: "sports-" + string(rune('a'+i)),
		})
	}
	filtLimitRec := doForecastHTTP(mux, http.MethodGet, ImagePriorsPath+"?owner_id="+editorialTestOwner+"&computer_id="+editorialTestComputer+"&desk=research&section=energy&limit=2", "", "", true)
	if filtLimitRec.Code != http.StatusOK {
		t.Fatalf("filtered limit priors = %d: %s", filtLimitRec.Code, filtLimitRec.Body.String())
	}
	var filtLimit ImagePriorsResult
	if err := json.Unmarshal(filtLimitRec.Body.Bytes(), &filtLimit); err != nil {
		t.Fatal(err)
	}
	if filtLimit.Total != 2 {
		t.Fatalf("filter-before-limit failed: got total=%d want=2: %+v", filtLimit.Total, filtLimit)
	}

	// Unbound caller refused.
	if rec := doForecastHTTP(mux, http.MethodGet, ImagePriorsPath+"?owner_id="+editorialTestOwner+"&computer_id="+editorialTestComputer, "", "10.200.9.9:1234", false); rec.Code != http.StatusForbidden {
		t.Fatalf("unbound priors = %d, want 403", rec.Code)
	}
}
