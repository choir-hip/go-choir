package computerevent

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A stale-placement-epoch refusal reaches the guest as itself: a typed,
// definite refusal (the append is not on the tape) that a caller can tell from
// a lost CAS race, an expired capability and an outage. It is the same on
// every call the client makes, so a stale computer sees it on its next head
// read, pin or key request too, and retrying cannot clear it.
func TestHTTPClientStaleEpochIsTyped(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"stale placement epoch","code":"stale_placement_epoch","computer_id":"c","presented_epoch":1,"current_epoch":2}`))
	}))
	defer server.Close()
	client, err := NewHTTPClient(server.URL, server.Client(), func(context.Context) (string, error) { return "t", nil }, true)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.CompareAndSwap(context.Background(), CASRequest{})
	if !errors.Is(err, ErrStalePlacementEpoch) {
		t.Fatalf("append error = %v, want ErrStalePlacementEpoch", err)
	}
	if !CASRefusedDefinitely(err) {
		t.Fatal("a stale-epoch refusal must be a definite refusal: the append is not on the tape")
	}
	if errors.Is(err, ErrCASConflict) {
		t.Fatal("a stale-epoch refusal must not read as a lost race: the appender would rebase and retry")
	}
	if _, err := client.Head(context.Background(), "c"); !errors.Is(err, ErrStalePlacementEpoch) {
		t.Fatalf("head error = %v, want ErrStalePlacementEpoch", err)
	}
	// An ordinary 403 is not it.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"computer event capability refused"}`))
	}))
	defer other.Close()
	client, _ = NewHTTPClient(other.URL, other.Client(), func(context.Context) (string, error) { return "t", nil }, true)
	if _, err := client.CompareAndSwap(context.Background(), CASRequest{}); errors.Is(err, ErrStalePlacementEpoch) {
		t.Fatal("an ordinary 403 read as a stale epoch")
	}
}
