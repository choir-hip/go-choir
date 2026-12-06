package platform

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/keyescrow"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Review round 1 of station P2. The failure list, before the code:
//
//  A. every way to obtain a credential after the placement moved to epoch N+1
//     on another site is refused, typed, with nothing minted: the issuance
//     route (stale admission, wrong site, no admission, a replay, a removed or
//     recovering computer, no row), exchange of an envelope issued before the
//     move, renewal, and the tokens of a key request; the token is bound to the
//     epoch the issuer ADMITTED;
//  C. the key release is one transaction that reads the placement FOR SHARE;
//     a mover on either side of it loses or waits, and the transparency entry
//     exists only for a delivery that happened;
//  D. a database outage is a retriable 503 on the tape, key and renewal paths,
//     never a 403, and a verifier that cannot report an epoch is refused;
//  G. the refusal body names no epoch and no computer.

const (
	issuerToken   = "fedcba9876543210fedcba9876543210fedcba9876543210"
	internalToken = "0123456789abcdef0123456789abcdef0123456789abcdef"
)

func (f *fenceFixture) addSite(t *testing.T, id string) {
	t.Helper()
	if _, err := f.store.db.Exec(`INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES (?, 'platform-server', 'site', 'active', 1, now()) ON CONFLICT DO NOTHING`, id); err != nil {
		t.Fatal(err)
	}
}

// moveTo is the placer: epoch+1 on another site.
func (f *fenceFixture) moveTo(t *testing.T, site, state string) placement.Placement {
	t.Helper()
	f.addSite(t, site)
	p, err := f.places.Get(f.ctx, f.computerID)
	if err != nil {
		t.Fatal(err)
	}
	if state == placement.StateRecovering {
		// Only the mover writes recovering; the test makes the row by hand.
		next, err := f.places.Move(f.ctx, f.computerID, p.Epoch, site, placement.StatePlaced, "", "test")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.db.ExecContext(f.ctx, `UPDATE placements SET state='recovering', stuck='abandoning@test' WHERE computer_id=?`, f.computerID); err != nil {
			t.Fatal(err)
		}
		next.State = placement.StateRecovering
		return next
	}
	next, err := f.places.Move(f.ctx, f.computerID, p.Epoch, site, state, "", "test")
	if err != nil {
		t.Fatal(err)
	}
	return next
}

func (f *fenceFixture) issue(t *testing.T, realization string, adm placement.Admission) *httptest.ResponseRecorder {
	t.Helper()
	handler := hostauth.Middleware(http.HandlerFunc(f.handler.HandleComputerCredentialIssue))
	body, _ := json.Marshal(computerCredentialIssueRequest{ComputerID: f.computerID, RealizationID: realization, IdempotencyKey: "issue-" + realization})
	r := httptest.NewRequest(http.MethodPost, "/internal/computers/credentials/issue", bytes.NewReader(body))
	r.Header.Set("X-Internal-Caller", "true")
	r.Header.Set(hostauth.Header, internalToken)
	r.Header.Set(hostauth.IssuerHeader, issuerToken)
	adm.Mark(r)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func (f *fenceFixture) bindingRows(t *testing.T) int {
	t.Helper()
	var n int
	if err := f.store.db.QueryRow(`SELECT COUNT(*) FROM computer_placement_bindings WHERE computer_id=?`, f.computerID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (f *fenceFixture) issuedRows(t *testing.T) int {
	t.Helper()
	var n int
	if err := f.store.db.QueryRow(`SELECT COUNT(*) FROM computer_lifecycle_receipts WHERE computer_id=? AND action='credential_envelope_issued'`, f.computerID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func requireCode(t *testing.T, name string, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var body placement.RefusalBody
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if w.Code != status || body.Code != code {
		t.Fatalf("%s: %d %s, want %d %s", name, w.Code, w.Body.String(), status, code)
	}
}

func TestIssueRouteBindsTheAdmittedEpochAndRefusesEveryMismatch(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, internalToken)()
	defer hostauth.SetIssuerForTesting(hostauth.ModeEnforce, issuerToken)()
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)

	// Home's own site at epoch 1, as vmctl admitted it.
	if w := f.issue(t, "r1", placement.Admission{Present: true, Epoch: 1, Site: placement.DefaultHomeSiteID}); w.Code != http.StatusCreated {
		t.Fatalf("admitted issuance: %d %s", w.Code, w.Body.String())
	}
	// The placer moves it to node-a at epoch 2. Every way the old host or the
	// old copy might still obtain a credential:
	f.moveTo(t, "node-a", placement.StatePlaced)
	issued, bound := f.issuedRows(t), f.bindingRows(t)
	for name, adm := range map[string]placement.Admission{
		"the old host's admission, epoch 1 on node-b": {Present: true, Epoch: 1, Site: placement.DefaultHomeSiteID},
		"the new epoch claimed from the old site":     {Present: true, Epoch: 2, Site: placement.DefaultHomeSiteID},
		"the new site at the old epoch":               {Present: true, Epoch: 1, Site: "node-a"},
		"an epoch that has not happened":              {Present: true, Epoch: 3, Site: "node-a"},
		"no admission at all":                         {},
	} {
		w := f.issue(t, "r-"+strings.ReplaceAll(name, " ", "-"), adm)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s: %d %s, want a typed 403", name, w.Code, w.Body.String())
		}
	}
	requireCode(t, "old epoch", f.issue(t, "r-x1", placement.Admission{Present: true, Epoch: 1, Site: placement.DefaultHomeSiteID}), http.StatusForbidden, placement.RefusalCode)
	requireCode(t, "wrong site", f.issue(t, "r-x2", placement.Admission{Present: true, Epoch: 2, Site: placement.DefaultHomeSiteID}), http.StatusForbidden, placement.RefusalCodeSite)
	// A replay of the very issuance the old host made before the move is also
	// refused: the admission is checked on every call.
	requireCode(t, "replay by the old host", f.issue(t, "r1", placement.Admission{Present: true, Epoch: 1, Site: placement.DefaultHomeSiteID}), http.StatusForbidden, placement.RefusalCode)
	if f.issuedRows(t) != issued || f.bindingRows(t) != bound {
		t.Fatalf("a refused issuance minted: receipts %d->%d, bindings %d->%d", issued, f.issuedRows(t), bound, f.bindingRows(t))
	}
	// The admitted epoch and site, and only they, are served, and the token is
	// bound to the epoch that was admitted.
	w := f.issue(t, "r-new", placement.Admission{Present: true, Epoch: 2, Site: "node-a"})
	if w.Code != http.StatusCreated {
		t.Fatalf("admitted issuance at the new epoch: %d %s", w.Code, w.Body.String())
	}
	var epoch int64
	if err := f.store.db.QueryRow(`SELECT b.placement_epoch FROM computer_placement_bindings b WHERE b.computer_id=? ORDER BY b.expires_at DESC LIMIT 1`, f.computerID).Scan(&epoch); err != nil || epoch != 2 {
		t.Fatalf("binding epoch = %d (%v), want the admitted 2", epoch, err)
	}
}

func TestIssueRouteRefusesNoRowRemovedAndRecovering(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, internalToken)()
	defer hostauth.SetIssuerForTesting(hostauth.ModeEnforce, issuerToken)()
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	adm := placement.Admission{Present: true, Epoch: 1, Site: placement.DefaultHomeSiteID}
	requireCode(t, "no row", f.issue(t, "r0", adm), http.StatusForbidden, placement.RefusalCodeMissing)
	f.place(t)
	// An issuer from before the fence sends no admission: served only while the
	// computer has never moved.
	if w := f.issue(t, "r-old-vmctl", placement.Admission{}); w.Code != http.StatusCreated {
		t.Fatalf("no admission at epoch 1: %d %s", w.Code, w.Body.String())
	}
	f.moveTo(t, "node-a", placement.StateRecovering)
	requireCode(t, "recovering", f.issue(t, "r1", placement.Admission{Present: true, Epoch: 2, Site: "node-a"}), http.StatusForbidden, placement.RefusalCodeStart)
	// A recovering row is never overwritten by the generic writers (Remove included):
	// the test ends the recovery by hand, as an operator's act would.
	if _, err := f.places.Move(f.ctx, f.computerID, 2, "node-a", placement.StatePlaced, "", "recovered"); err == nil {
		t.Fatal("Move overwrote a recovering row")
	}
	if _, err := f.store.db.ExecContext(f.ctx, `UPDATE placements SET state='placed', stuck='' WHERE computer_id=?`, f.computerID); err != nil {
		t.Fatal(err)
	}
	if err := f.places.Remove(f.ctx, f.computerID); err != nil {
		t.Fatal(err)
	}
	requireCode(t, "removed", f.issue(t, "r2", placement.Admission{Present: true, Epoch: 2, Site: "node-a"}), http.StatusForbidden, placement.RefusalCode)
	// A malformed admission is a 400, never "none".
	handler := hostauth.Middleware(http.HandlerFunc(f.handler.HandleComputerCredentialIssue))
	body, _ := json.Marshal(computerCredentialIssueRequest{ComputerID: f.computerID, RealizationID: "r3", IdempotencyKey: "k3"})
	r := httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader(body))
	r.Header.Set("X-Internal-Caller", "true")
	r.Header.Set(hostauth.Header, internalToken)
	r.Header.Set(hostauth.IssuerHeader, issuerToken)
	r.Header.Set(placement.HeaderAdmittedEpoch, "two")
	r.Header.Set(placement.HeaderAdmittedSite, "node-a")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("malformed admission: %d", w.Code)
	}
}

// The tokens of an old copy, by every route, after the move.
func TestNoRouteLetsTheOldCopyObtainACredentialThatPassesTheFence(t *testing.T) {
	f := newFenceFixture(t)
	head := f.seedHead(t, f.computerID)
	f.place(t)
	envelope, token := f.realize(t, "old")
	pending, _, err := f.service.IssueComputerCredentialEnvelope(f.ctx, f.computerID, "pending", "issue-pending", 5*time.Minute, placement.Admission{Present: true, Epoch: 1, Site: placement.DefaultHomeSiteID})
	if err != nil {
		t.Fatal(err)
	}
	f.moveTo(t, "node-a", placement.StatePlaced)

	// tape capability: append, pin (read scope shares the check)
	requireStaleRefusal(t, f.post(t, token, accepted(t, head, AuthorityPlatformUpdate, "", digestOf('c'), nil, digestOf('0'))), 1, 2)
	if err := (SignedCapabilityVerifier{Store: f.store, PublicKey: f.service.signingKey.Public}).Authorize(authorizedRequest(token), f.computerID, "event:pin"); !isStale(err) {
		t.Fatalf("pin: %v", err)
	}
	// key-delivery token
	_ = envelope
	// credential envelope exchange (issued before the move)
	raw, _ := computerevent.CanonicalJSON(pending)
	if _, err := f.service.exchangeComputerCredentialEnvelope(f.ctx, raw); !isStale(err) {
		t.Fatalf("exchange: %v", err)
	}
	// renewal by the old token
	body, _ := json.Marshal(map[string]string{"computer_id": f.computerID})
	r := httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	f.handler.HandleComputerCredentialRenew(w, r)
	requireStaleRefusal(t, w, 1, 2)
	// there is no host-side renewal that reads the epoch from the placement
	if _, err := f.service.RenewComputerCapabilityAt(f.ctx, f.computerID, 1); !isStale(err) {
		t.Fatalf("a renewal at the old epoch: %v", err)
	}
	// issuance with the old admission
	// (covered by TestIssueRouteBindsTheAdmittedEpochAndRefusesEveryMismatch)
}

func isStale(err error) bool {
	return err != nil && placement.RefusalWire(err).Code == placement.RefusalCode
}

// The token's nonce is the envelope's nonce, so the binding written at issue
// is the one the verifier reads after the exchange.
func TestExchangedTokenIsBoundUnderTheEnvelopeNonce(t *testing.T) {
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)
	envelope, token := f.realize(t, "r1")
	capability, err := presentedCapability(authorizedRequest(token))
	if err != nil || capability.Nonce != envelope.Nonce {
		t.Fatalf("token nonce %q, envelope nonce %q (%v)", capability.Nonce, envelope.Nonce, err)
	}
	var n int
	if err := f.store.db.QueryRow(`SELECT COUNT(*) FROM computer_placement_bindings WHERE nonce IN (?, ?)`, envelope.Nonce, envelope.Nonce+":revoked").Scan(&n); err != nil || n != 2 {
		t.Fatalf("bindings under the envelope nonce = %d (%v), want the token and the post-revocation token", n, err)
	}
}

// A database that does not answer is never a verdict on the writer.
func TestDatabaseOutageIsARetriable503OnEveryGuestPath(t *testing.T) {
	f := newFenceFixture(t)
	head := f.seedHead(t, f.computerID)
	f.place(t)
	envelope, token := f.realize(t, "r1")
	escrowPrivate, escrowPublic, _ := keyescrow.GenerateKeyPair()
	if err := f.handler.ConfigureKeyEscrow(escrowPrivate, ""); err != nil {
		t.Fatal(err)
	}
	_, recipientPublic, _ := keyescrow.GenerateKeyPair()
	wrapped, _ := keyescrow.SealDEK(escrowPublic, f.computerID, bytes.Repeat([]byte{1}, 32))
	wrappedJSON, _ := json.Marshal(wrapped)
	if err := f.store.UpsertKeyEscrow(f.ctx, f.computerID, keyescrow.ProtectorCustodian, wrappedJSON, wrapped.KeyDigest); err != nil {
		t.Fatal(err)
	}
	request := accepted(t, head, AuthorityPlatformUpdate, "", digestOf('c'), nil, digestOf('0'))
	_ = f.store.db.Close() // the outage

	want := func(name string, w *httptest.ResponseRecorder) {
		t.Helper()
		requireCode(t, name, w, http.StatusServiceUnavailable, placement.RefusalCodeUnavailable)
		if w.Header().Get("Retry-After") == "" {
			t.Fatalf("%s: a retriable 503 carries Retry-After", name)
		}
	}
	want("append", f.post(t, token, request))
	rb, _ := json.Marshal(map[string]string{"computer_id": f.computerID})
	r := httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader(rb))
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	f.handler.HandleComputerCredentialRenew(w, r)
	want("renew", w)
	db, _ := json.Marshal(realizationKeyDeliveryRequest{ComputerID: f.computerID, RequestCommitment: envelope.RequestCommitment, RecipientPublicKey: base64.RawStdEncoding.EncodeToString(recipientPublic[:])})
	want("key delivery", callKeyEscrowHandler(t, f.handler.HandleRealizationKeyDelivery, http.MethodPost, "/x", db, map[string]string{"Authorization": "Bearer " + token}))
	// And the key route that reads the status of its own escrow.
	w = callKeyEscrowHandler(t, f.handler.HandleKeyEscrowStatus, http.MethodGet, "/x?computer_id="+f.computerID, nil, map[string]string{"Authorization": "Bearer " + token})
	want("escrow status", w)
}

func TestAVerifierThatCannotSayWhichEpochItCheckedIsRefused(t *testing.T) {
	f := newFenceFixture(t)
	head := f.seedHead(t, f.computerID)
	f.place(t)
	_, token := f.realize(t, "r1")
	f.handler.eventAuth = plainAuthorizer{}
	escrowPrivate, _, _ := keyescrow.GenerateKeyPair()
	if err := f.handler.ConfigureKeyEscrow(escrowPrivate, ""); err != nil {
		t.Fatal(err)
	}
	if w := f.post(t, token, accepted(t, head, AuthorityPlatformUpdate, "", digestOf('c'), nil, digestOf('0'))); w.Code != http.StatusForbidden {
		t.Fatalf("append through a verifier with no epoch: %d, want a refusal, never an unfenced write", w.Code)
	}
	body, _ := json.Marshal(map[string]string{"computer_id": f.computerID})
	r := httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader(body))
	w := httptest.NewRecorder()
	f.handler.HandleComputerCredentialRenew(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("renew through a verifier with no epoch: %d", w.Code)
	}
	if w := callKeyEscrowHandler(t, f.handler.HandleKeyEscrowStatus, http.MethodGet, "/x?computer_id="+f.computerID, nil, nil); w.Code != http.StatusForbidden {
		t.Fatalf("escrow status through a verifier with no epoch: %d", w.Code)
	}
}

type plainAuthorizer struct{}

func (plainAuthorizer) Authorize(*http.Request, string, string) error { return nil }
func (plainAuthorizer) AuthorizeRenewal(*http.Request, string) error  { return nil }

func deliveryFixture(t *testing.T) (*fenceFixture, ComputerCredentialEnvelope, string, func() *httptest.ResponseRecorder) {
	t.Helper()
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)
	escrowPrivate, escrowPublic, _ := keyescrow.GenerateKeyPair()
	if err := f.handler.ConfigureKeyEscrow(escrowPrivate, ""); err != nil {
		t.Fatal(err)
	}
	wrapped, _ := keyescrow.SealDEK(escrowPublic, f.computerID, bytes.Repeat([]byte{0x5a}, 32))
	wrappedJSON, _ := json.Marshal(wrapped)
	if err := f.store.UpsertKeyEscrow(f.ctx, f.computerID, keyescrow.ProtectorCustodian, wrappedJSON, wrapped.KeyDigest); err != nil {
		t.Fatal(err)
	}
	_, recipientPublic, _ := keyescrow.GenerateKeyPair()
	envelope, token := f.realize(t, "r1")
	deliver := func() *httptest.ResponseRecorder {
		body, _ := json.Marshal(realizationKeyDeliveryRequest{ComputerID: f.computerID, RequestCommitment: envelope.RequestCommitment, RecipientPublicKey: base64.RawStdEncoding.EncodeToString(recipientPublic[:])})
		return callKeyEscrowHandler(t, f.handler.HandleRealizationKeyDelivery, http.MethodPost, "/x", body, map[string]string{"Authorization": "Bearer " + token})
	}
	return f, envelope, token, deliver
}

// The mover on either side of the release.
func TestKeyDeliveryIsOneTransactionWithTheMoverOnBothSides(t *testing.T) {
	// Before: the mover holds the placement and commits first; the release
	// waits, then refuses, and leaves no transparency entry.
	f, _, _, deliver := deliveryFixture(t)
	seq := func() int64 { n, _, _ := f.store.KeyEscrowTransparencyHead(f.ctx); return n }
	before := seq()
	tx, err := f.store.db.BeginTx(f.ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(f.ctx, `SELECT epoch FROM placements WHERE computer_id=? FOR UPDATE`, f.computerID); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var w *httptest.ResponseRecorder
	wg.Add(1)
	go func() { defer wg.Done(); w = deliver() }()
	time.Sleep(300 * time.Millisecond)
	if _, err := tx.ExecContext(f.ctx, `UPDATE placements SET epoch=epoch+1 WHERE computer_id=?`, f.computerID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	requireStaleRefusal(t, w, 1, 2)
	if seq() != before || strings.Contains(w.Body.String(), "wrapped_key") {
		t.Fatalf("a refused delivery recorded or released: seq %d->%d body %s", before, seq(), w.Body.String())
	}

	// After: the release holds the placement; the mover waits for it, the
	// delivery commits with its entry at the epoch it was checked at, and the
	// next delivery (the old copy asking again) is refused.
	f2, _, _, deliver2 := deliveryFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	afterDeliveryFence = func() { close(entered); <-release }
	defer func() { afterDeliveryFence = func() {} }()
	var w2 *httptest.ResponseRecorder
	wg.Add(1)
	go func() { defer wg.Done(); w2 = deliver2() }()
	<-entered
	moved := make(chan struct{})
	go func() {
		p, _ := f2.places.Get(f2.ctx, f2.computerID)
		_, _ = f2.places.Move(f2.ctx, f2.computerID, p.Epoch, placement.DefaultHomeSiteID, placement.StatePlaced, "", "test")
		close(moved)
	}()
	select {
	case <-moved:
		t.Fatal("the placer moved the computer while a key was being released under the old epoch")
	case <-time.After(400 * time.Millisecond):
	}
	afterDeliveryFence = func() {}
	close(release)
	wg.Wait()
	<-moved
	if w2.Code != http.StatusOK || !strings.Contains(w2.Body.String(), "wrapped_key") {
		t.Fatalf("delivery that held the placement: %d %s", w2.Code, w2.Body.String())
	}
	var payload string
	if err := f2.store.db.QueryRow(`SELECT payload_json FROM computer_key_escrow_transparency ORDER BY seq DESC LIMIT 1`).Scan(&payload); err != nil || !strings.Contains(payload, `"placement_epoch":1`) {
		t.Fatalf("the transparency entry = %s (%v), want one at epoch 1", payload, err)
	}
	requireStaleRefusal(t, deliver2(), 1, 2)
}

func TestKeyDeliveryRefusesAComputerWithNoPlacement(t *testing.T) {
	f, _, _, deliver := deliveryFixture(t)
	if _, err := f.store.db.Exec(`DELETE FROM placements WHERE computer_id=?`, f.computerID); err != nil {
		t.Fatal(err)
	}
	requireCode(t, "no placement", deliver(), http.StatusForbidden, placement.RefusalCodeMissing)
}

var _ = context.Background
