package researchtools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCorpusdCaptureSinkImageForecastAndPriors(t *testing.T) {
	var gotMethod, gotPath, gotQuery string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotBody = nil
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	t.Cleanup(srv.Close)

	sink := NewCorpusdCaptureSink(srv.URL)
	ctx := context.Background()

	if _, err := sink.ForecastImage(ctx, ImageForecastRequest{
		OwnerID: "owner-1", ComputerID: "comp-1", DocID: "doc-1", Desk: "research",
		Stage: "pre_view", Section: "energy", ExpectedFit: 0.7, ExpectedMultiPhoto: 0.3,
		PredictedAction: "select", IdempotencyKey: "k1",
	}); err != nil {
		t.Fatalf("ForecastImage: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != imageForecastPath || gotBody["desk"] != "research" || gotBody["doc_id"] != "doc-1" {
		t.Fatalf("unexpected ForecastImage call: %s %s %v", gotMethod, gotPath, gotBody)
	}

	mp := true
	if _, err := sink.SettleImageForecast(ctx, ImageForecastSettleRequest{
		OwnerID: "owner-1", ComputerID: "comp-1", ForecastID: "obj:choir.image_forecast:owner-1:abc",
		FitActual: true, MultiPhotoActual: &mp, OracleKind: "verifier", ActorDesk: "verifier",
	}); err != nil {
		t.Fatalf("SettleImageForecast: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != imageForecastSettlePath || gotBody["oracle_kind"] != "verifier" {
		t.Fatalf("unexpected SettleImageForecast call: %s %s %v", gotMethod, gotPath, gotBody)
	}

	if _, err := sink.ImagePriors(ctx, ImagePriorsRequest{
		OwnerID: "owner-1", ComputerID: "comp-1", Desk: "texture", Section: "tech", Limit: 50,
	}); err != nil {
		t.Fatalf("ImagePriors: %v", err)
	}
	if gotMethod != http.MethodGet || gotPath != imagePriorsPath ||
		gotQuery != "computer_id=comp-1&desk=texture&limit=50&owner_id=owner-1&section=tech" {
		t.Fatalf("unexpected ImagePriors call: %s %s?%s", gotMethod, gotPath, gotQuery)
	}
}
