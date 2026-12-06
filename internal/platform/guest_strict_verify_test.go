package platform_test

import (
	"context"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/selfdev"
)

// The lesson of the head-receipt incident, as a test. The epoch fence added two
// fields to the signed EventHeadReceipt and every guest, which verifies that receipt
// with an exact field count at append and at boot replay, could neither append nor
// boot: no test ran the GUEST's verifier over what the host produced under a
// placement row. This one does, through the guest's own code (selfdev's credential
// exchange and consumption, the guest HTTP client, computerevent's head receipt
// verifier) against the real handlers and PostgreSQL, in the three states a computer
// is in: placed on home at epoch 1 (all six production computers), moved to a site
// through the relay and the ingress, and moved back.

func guestBoots(t *testing.T, rig *platform.GuestRig, baseURL string, epoch int64, site, realization string) {
	t.Helper()
	ctx := context.Background()
	id := rig.ComputerID()
	creds, err := selfdev.ExchangeGuestCredential(ctx, baseURL, rig.Envelope(epoch, site, realization), id, realization)
	if err != nil {
		t.Fatalf("the guest's credential exchange (epoch %d on %s): %v", epoch, site, err)
	}
	if err := creds.CompleteCredentialExchange(ctx); err != nil {
		t.Fatalf("the guest's credential consumption (epoch %d on %s): %v", epoch, site, err)
	}
	client, err := computerevent.NewGuestHTTPClient(baseURL, creds.Capability)
	if err != nil {
		t.Fatal(err)
	}
	verifier := computerevent.EventHeadReceiptVerifier{Keys: rig.ReceiptKeys()}

	head, err := client.Head(ctx, id)
	if err != nil || head == nil {
		t.Fatalf("the guest's head read: %v %v", head, err)
	}
	// Boot replay: the whole tape, each event projected and its receipt verified by
	// the guest's own verifier (the exact field set).
	events, err := client.Events(ctx, id, 1)
	if err != nil {
		t.Fatalf("the guest's replay: %v", err)
	}
	for _, e := range events {
		if err := verifier.VerifyEventHeadReceipt(ctx, e.Receipt, e.Request); err != nil {
			t.Fatalf("the guest refuses the host's receipt at replay of sequence %d (epoch %d on %s): %v", e.Request.Event.Sequence, epoch, site, err)
		}
	}
	// An append whose receipt the guest verifies.
	req := rig.NextAppend(*head)
	// As the guest's appender does: pin the event, then compare-and-swap with the pin.
	body, err := req.Event.CanonicalBytes()
	if err != nil {
		t.Fatal(err)
	}
	pin, err := client.PinEvent(ctx, id, body, req.Event.RequestCommitment)
	if err != nil {
		t.Fatalf("the guest's event pin (epoch %d on %s): %v", epoch, site, err)
	}
	pinBytes, err := pin.Receipt.CanonicalBytes()
	if err != nil {
		t.Fatal(err)
	}
	req.EventArtifactDigest, req.EventPinReceiptDigest = pin.ArtifactDigest, computerevent.DigestBytes(pinBytes)
	receipt, err := client.CompareAndSwap(ctx, req)
	if err != nil {
		t.Fatalf("the guest's append (epoch %d on %s): %v", epoch, site, err)
	}
	if err := verifier.VerifyEventHeadReceipt(ctx, receipt, req); err != nil {
		t.Fatalf("the guest refuses the host's append receipt (epoch %d on %s): %v", epoch, site, err)
	}
}

func TestAGuestVerifiesWhatTheHostReturnsUnderAPlacementRowAtEveryEpoch(t *testing.T) {
	rig := platform.NewGuestRig(t, "site-a")
	rig.PlaceHome()
	ctx := context.Background()
	store := rig.Store()
	id := rig.ComputerID()

	// Placed on home at epoch 1: the state of every production computer.
	restore := rig.AsHomeGuest()
	guestBoots(t, rig, rig.HomeURL(), 1, placement.DefaultHomeSiteID, "boot-1")
	restore()

	// Moved to a site: the guest reaches home through the relay and the ingress.
	moving, err := store.BeginMove(ctx, id, 1, placement.DefaultHomeSiteID, "site-a", "move:t head:h sha:s")
	if err != nil {
		t.Fatal(err)
	}
	guestBoots(t, rig, rig.SiteURL("site-a"), moving.Epoch, "site-a", "boot-2")
	if _, err := store.CompleteMove(ctx, id, moving.Epoch, "site-a", "move:t done", ""); err != nil {
		t.Fatal(err)
	}

	// Moved back to home.
	back, err := store.BeginMove(ctx, id, moving.Epoch, "site-a", placement.DefaultHomeSiteID, "move:u head:h sha:s")
	if err != nil {
		t.Fatal(err)
	}
	restore = rig.AsHomeGuest()
	defer restore()
	guestBoots(t, rig, rig.HomeURL(), back.Epoch, placement.DefaultHomeSiteID, "boot-3")
}
