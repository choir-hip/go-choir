package vmctl

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/storeschema"
)

// Failure list, written before the implementation:
//   - the recovery verifier publishes a route after the guest reports a store
//     floor newer than this host build can read;
//   - the verifier must still accept the current shared floor and inline
//     (floor-zero) guests.

func recoveryVerifierServer(t *testing.T, storeFloor uint64) *httptest.Server {
	t.Helper()
	const computerID = "computer-floor"
	head := strings.Repeat("a", 64)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/computers/"+computerID+"/self-development/replay-completeness", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"live_head":   map[string]any{"computer_id": computerID, "sequence": 5, "canonical_event_head": head},
			"replay_head": map[string]any{"computer_id": computerID, "sequence": 5, "canonical_event_head": head},
			"result":      map[string]any{"status": "equivalent"},
			"eligibility": map[string]any{"eligible": true},
		})
	})
	mux.HandleFunc("/api/runtime/observability", func(w http.ResponseWriter, r *http.Request) {
		body := map[string]any{"computer_id": computerID, "service": "autoputer"}
		if storeFloor > 0 {
			body["store_floor"] = storeFloor
		}
		_ = json.NewEncoder(w).Encode(body)
	})
	return httptest.NewServer(mux)
}

func TestRecoveryVerifierGuardsGuestStoreFloorBeforeRoutePublication(t *testing.T) {
	identity := ColdRecoveryIdentity{
		Token: RecoveryFencingToken{ComputerID: "computer-floor", OwnerID: "owner-floor"},
	}
	for _, tc := range []struct {
		name      string
		floor     uint64
		wantError bool
	}{
		{"inline store without floor", 0, false},
		{"current shared reader floor", storeschema.SharedReaderEpoch, false},
		{"future floor above host reader", storeschema.ReaderEpoch() + 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := recoveryVerifierServer(t, tc.floor)
			defer server.Close()
			verifier := HTTPRecoveryVerifier{
				Client:      server.Client(),
				GuestURLFor: func(string) (string, error) { return server.URL, nil },
			}
			head, err := verifier.VerifyRecovery(context.Background(), identity)
			if tc.wantError {
				if err == nil {
					t.Fatalf("guest store floor %d was accepted: head=%s", tc.floor, head)
				}
				if !strings.Contains(err.Error(), "floor") {
					t.Fatalf("refusal %q does not name the store floor", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("guest store floor %d refused: %v", tc.floor, err)
			}
			if head != strings.Repeat("a", 64) {
				t.Fatalf("final head = %q", head)
			}
		})
	}
}
