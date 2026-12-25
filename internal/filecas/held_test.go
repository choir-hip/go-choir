package filecas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Ways the batch held-chunk client could fail, written before the code:
//
//  1. it asks about more digests than the host accepts in one request, or
//     sends one request per digest;
//  2. it loses the answer's meaning: a digest the host did not list as held is
//     reported held (a chunk would be skipped and the root refused later), or
//     the reverse;
//  3. a host without the route (404, 405, or the older relay's typed 403
//     service_restricted) is treated as a failure instead of "unsupported", or the
//     fallback signal is not distinguishable from a refusal such as 503;
//  4. a refusal (503, or any other 403) is reported as an answer of "nothing held" (it would
//     send every chunk, which is the load being removed);
//  5. an empty list sends a request.
func digestN(i int) string { return fmt.Sprintf("%064x", i) }

func TestHeldChunksBatchesAndReportsOnlyWhatTheHostListed(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		var in struct {
			ComputerID string   `json:"computer_id"`
			Digests    []string `json:"digests"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.ComputerID != "c1" || len(in.Digests) == 0 || len(in.Digests) > HeldChunksBatch {
			t.Errorf("bad request: %v %q %d", err, in.ComputerID, len(in.Digests))
		}
		if r.Header.Get("Authorization") != "Bearer tok" || r.Method != http.MethodPost || r.URL.Path != "/internal/computers/files/held-chunks" {
			t.Errorf("bad call: %s %s %q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
		}
		held := []string{}
		for _, d := range in.Digests {
			var n int
			fmt.Sscanf(strings.TrimLeft(d, "0"), "%x", &n)
			if n%3 == 0 {
				held = append(held, d)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string][]string{"held": held})
	}))
	defer server.Close()
	n := 2*HeldChunksBatch + 5
	digests := make([]string, n)
	for i := range digests {
		digests[i] = digestN(i + 1)
	}
	held, err := HeldChunks(context.Background(), server.Client(), server.URL+"/", "c1", "tok", digests)
	if err != nil {
		t.Fatal(err)
	}
	if requests != 3 {
		t.Fatalf("%d requests for %d digests, want 3", requests, n)
	}
	for i, d := range digests {
		if want := (i+1)%3 == 0; held[d] != want {
			t.Fatalf("digest %d held=%v, want %v", i+1, held[d], want)
		}
	}
	if got, err := HeldChunks(context.Background(), server.Client(), server.URL, "c1", "tok", nil); err != nil || len(got) != 0 || requests != 3 {
		t.Fatalf("an empty list sent a request: %v %v %d", got, err, requests)
	}
}

func TestHeldChunksSaysUnsupportedOnlyForAHostThatLacksTheRoute(t *testing.T) {
	for _, code := range []int{http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusForbidden} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
			if code == http.StatusForbidden { // what an older relay answers for a route it does not carry
				_, _ = w.Write([]byte(`{"error":"this route is not relayed to home","code":"service_restricted"}`))
			}
		}))
		_, err := HeldChunks(context.Background(), server.Client(), server.URL, "c1", "tok", []string{digestN(1)})
		server.Close()
		if !errors.Is(err, ErrHeldChunksUnsupported) {
			t.Fatalf("%d: err = %v, want unsupported", code, err)
		}
	}
	// A 403 that is not the relay's typed refusal is a refused guest, not an old host.
	for _, code := range []int{http.StatusServiceUnavailable, http.StatusBadGateway, http.StatusInternalServerError, http.StatusForbidden} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
			if code == http.StatusForbidden {
				_, _ = w.Write([]byte(`{"error":"computer capability required"}`))
			}
		}))
		held, err := HeldChunks(context.Background(), server.Client(), server.URL, "c1", "tok", []string{digestN(1)})
		server.Close()
		if err == nil || errors.Is(err, ErrHeldChunksUnsupported) || held != nil {
			t.Fatalf("%d: %v %v, want a plain error and no answer", code, held, err)
		}
	}
}

func TestHeldChunksIgnoresDigestsTheHostListsThatWereNotAsked(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string][]string{"held": {digestN(1), digestN(99)}})
	}))
	defer server.Close()
	held, err := HeldChunks(context.Background(), server.Client(), server.URL, "c1", "tok", []string{digestN(1), digestN(2)})
	if err != nil || !held[digestN(1)] || held[digestN(2)] || held[digestN(99)] {
		t.Fatalf("%v %v: want only the asked and listed digest", held, err)
	}
}

// A restore counts what the host can read back from S3; an upload never does,
// and an older host that ignores the question still answers what it holds.
func TestOnlyARestoreCountsArchivedChunks(t *testing.T) {
	newHost := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out := map[string][]string{"held": {digestN(1)}}
		if newHost && r.URL.Query().Get("cold") == "1" {
			out["cold"] = []string{digestN(2), digestN(9)}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer server.Close()
	ask := []string{digestN(1), digestN(2), digestN(3)}
	if got, err := HeldChunks(context.Background(), server.Client(), server.URL, "c1", "", ask); err != nil || len(got) != 1 || !got[digestN(1)] {
		t.Fatalf("held: %v %v", got, err)
	}
	if got, err := RestorableChunks(context.Background(), server.Client(), server.URL, "c1", "", ask); err != nil || len(got) != 2 || !got[digestN(2)] {
		t.Fatalf("restorable: %v %v", got, err)
	}
	newHost = false
	if got, err := RestorableChunks(context.Background(), server.Client(), server.URL, "c1", "", ask); err != nil || len(got) != 1 {
		t.Fatalf("older host: %v %v", got, err)
	}
}
