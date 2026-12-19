package calibration

import (
	"context"
	"net/http"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list for the reserved distribution namespace (Track 4b C6):
//   - a generic claim route creates a claim whose agent slug begins
//     "distribution" or whose tags begin "distribution";
//   - a generic claim route reads or settles a stored distribution claim or
//     settlement;
//   - list or calibration summary returns or counts a reserved distribution
//     record;
//   - an ordinary agent merely containing "distribution" is refused.
func TestGenericRoutesRefuseDistributionNamespace(t *testing.T) {
	s := openStore(t)
	now := mustTime(t, testNow)
	h := testHandler(t, s, now)
	for _, body := range []string{
		claimBody("distribution-media-team", ""),
		claimBody(" Distribution-Media-Team", ""),
		claimBody("claude-code/lead", `"distribution","draft:d"`),
	} {
		if rec := call(t, h, http.MethodPost, "/api/precommit/claims", body, true); rec.Code != http.StatusForbidden {
			t.Fatalf("generic create reserved distribution = %d %s", rec.Code, rec.Body)
		}
	}
	if rec := call(t, h, http.MethodPost, "/api/precommit/claims",
		claimBody("my-distribution", `"ordinary"`), true); rec.Code != http.StatusCreated {
		t.Fatalf("ordinary claim refused: %d %s", rec.Code, rec.Body)
	}
	p := 0.6
	rec, err := NewClaimRecord(ClaimRequest{
		Agent: AgentIdentity{Name: "distribution-media-team", Model: "distribution-template-v1"},
		Claim: "The bluesky cut reaches engagement_rate >= 0.015 within 24h.", Type: types.CalibrationClaimForecast,
		P: &p, Criterion: "engagement_rate >= 0.015 within 24h", Project: "distribution",
		Tags:           []string{"distribution", "platform:bluesky", "metric:engagement_rate", "cut:cut-0123456789abcdef"},
		IdempotencyKey: "draft/test/cut/metric", SourceRef: "distribution:draft/cut/metric",
	}, now, "")
	if err != nil {
		t.Fatal(err)
	}
	rec.ComputerID = testComputer
	if !IsReservedClaim(&rec) || !IsReservedAgent(rec.Calibration.Agent) || !IsReservedTag("distribution") {
		t.Fatal("distribution claim is not reserved")
	}
	if _, err := s.AppendCommitmentRecord(context.Background(), testOwner, testComputer, rec); err != nil {
		t.Fatal(err)
	}
	if got := call(t, h, http.MethodGet, "/api/precommit/claims/"+rec.RecordID, "", true); got.Code != http.StatusForbidden {
		t.Fatalf("get distribution claim = %d %s", got.Code, got.Body)
	}
	settle := `{"outcome":"true","evidence":["metric:m1"],"scorer":{"method":"rule","name":"distribution_metric_rule"}}`
	if got := call(t, h, http.MethodPost, "/api/precommit/claims/"+rec.RecordID+"/settlements", settle, true); got.Code != http.StatusForbidden {
		t.Fatalf("settle distribution claim = %d %s", got.Code, got.Body)
	}
	list := decode[ListResponse](t, call(t, h, http.MethodGet, "/api/precommit/claims", "", true))
	for _, c := range list.Claims {
		if c.Agent == "distribution-media-team" {
			t.Fatal("reserved distribution claim listed")
		}
	}
	sum := decode[Summary](t, call(t, h, http.MethodGet, "/api/precommit/calibration", "", true))
	if sum.Overall.Claims != 1 {
		t.Fatalf("summary claims = %d, want only the ordinary claim", sum.Overall.Claims)
	}
}
