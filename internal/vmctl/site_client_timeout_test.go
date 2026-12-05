package vmctl

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A site hashes a whole image inside one call (the checksum, and the finish
// of a copy): minutes for a large image. Those two calls wait for the hash;
// every other call keeps the short bound that catches a dead site.
func TestTheSiteClientWaitsForAHashButNotForAnOrdinaryCall(t *testing.T) {
	const slow = 300 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(slow)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sha256":"abc"}`))
	}))
	defer srv.Close()
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &SiteClient{Site: "node-a", BaseURL: srv.URL, Signer: NewInstructionSigner(priv), Timeout: 50 * time.Millisecond, HashTimeout: 5 * time.Second}
	mc := MoveComputer{ComputerID: "computer-x", VMID: "vm-x"}
	ctx := context.Background()

	if sum, err := c.Checksum(ctx, mc, 3); err != nil || sum != "abc" {
		t.Fatalf("checksum = %q, %v: the call must wait for the site's hash", sum, err)
	}
	if err := c.FinishImage(ctx, mc, 3, 1<<20, "abc"); err != nil {
		t.Fatalf("finish = %v: the call must wait for the site's hash", err)
	}
	start := time.Now()
	err = c.Stop(ctx, mc, 3)
	if err == nil {
		t.Fatal("a stop the site did not answer inside the ordinary bound returned no error")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stop = %v: want the ordinary bound's deadline", err)
	}
	if time.Since(start) >= slow {
		t.Fatalf("the stop waited %s: the ordinary bound is 50ms", time.Since(start))
	}
	// The hash bound is the field's, and it does end a call: a client-wide
	// timeout on a supplied client does not shorten it either.
	c.HTTP = &http.Client{Timeout: 20 * time.Millisecond}
	if _, err := c.Checksum(ctx, mc, 3); err != nil {
		t.Fatalf("checksum through a supplied client with its own timeout = %v", err)
	}
	c.HashTimeout = 50 * time.Millisecond
	if _, err := c.Checksum(ctx, mc, 3); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("checksum past the hash bound = %v: want its deadline", err)
	}
}

// With nothing set the bounds are the production ones.
func TestTheSiteClientsDefaultBounds(t *testing.T) {
	c := &SiteClient{}
	if got := c.timeoutFor("stop"); got != 2*time.Minute {
		t.Fatalf("ordinary bound = %s", got)
	}
	for _, op := range []string{"checksum", "image_finish"} {
		if got := c.timeoutFor(op); got != siteHashTimeout {
			t.Fatalf("%s bound = %s, want %s", op, got, siteHashTimeout)
		}
	}
	// 128 GiB at 64 MiB/s, the slowest disk this is sized for, with room.
	if need := time.Duration(128<<30/(64<<20)) * time.Second; siteHashTimeout < need {
		t.Fatalf("the hash bound %s is under the %s a 128 GiB image needs at 64 MiB/s", siteHashTimeout, need)
	}
}
