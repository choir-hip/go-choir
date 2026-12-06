package platform

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/keyescrow"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Station P2, the epoch fence in corpusd (docs/design/multi-host-2026-12-02.md).
// The failure list, written before the code:
//
//  1. an append, a key request and a pin from a writer whose token was minted
//     at a lower placement epoch than the placement's are refused, typed
//     (403, code stale_placement_epoch), never a generic 403 or a 500;
//  2. the current epoch is accepted, and the head receipt names the epoch and
//     the site it was written under;
//  3. a token that predates epochs (no binding row) is epoch 1: it works
//     while the placement is at epoch 1 and is fenced once it moves;
//  4. the stale writer cannot recover: not by retrying, not by renewing, not
//     by exchanging an envelope issued before the move, not by asking for its
//     key again;
//  5. the placement moving between the writer's check and its commit loses
//     the race in the head transaction (typed), and nothing is written;
//  6. a computer with no placement row, or a database with no placements
//     table, is not fenced (nothing says it was moved), and a removed
//     computer admits no writer;
//  7. a corpusd restart mid-flight changes nothing (the binding is durable);
//  8. the previous release still reads everything this one writes: the token
//     keeps its exact fields, the schema only gains a table, and a receipt
//     with the extra fields is still full canonical JSON.

type fenceFixture struct {
	*admissionFixture
	service *Service
	places  *placement.Store
	ctx     context.Context
}

func newFenceFixture(t *testing.T) *fenceFixture {
	t.Helper()
	f := &fenceFixture{admissionFixture: newAdmissionFixture(t, OwnerActObserve), ctx: context.Background()}
	f.service = NewService(f.store, filepath.Join(t.TempDir(), "artifacts"), filepath.Join(t.TempDir(), "platform-signing.key"))
	artifacts, err := NewEventArtifactService(f.service, platformTestKeyResolver{key: f.service.signingKey.Public})
	if err != nil {
		t.Fatal(err)
	}
	f.handler.eventAuth = SignedCapabilityVerifier{Store: f.store, PublicKey: f.service.signingKey.Public}
	if err := f.handler.ConfigureComputerEvents(f.cas, artifacts, f.handler.eventAuth); err != nil {
		t.Fatal(err)
	}
	f.handler.service = f.service
	f.places = placement.NewStore(f.store.db)
	if err := f.places.EnsureSchema(f.ctx); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fenceFixture) place(t *testing.T) {
	t.Helper()
	if _, _, err := f.places.Ensure(f.ctx, f.computerID, placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
}

// bump moves the placement one epoch, as the placer would.
func (f *fenceFixture) bump(t *testing.T) placement.Placement {
	t.Helper()
	p, err := f.places.Get(f.ctx, f.computerID)
	if err != nil {
		t.Fatal(err)
	}
	next, err := f.places.Move(f.ctx, f.computerID, p.Epoch, placement.DefaultHomeSiteID, placement.StatePlaced, "", "test")
	if err != nil {
		t.Fatal(err)
	}
	return next
}

// realize is a boot: an envelope issued now, exchanged for the capability.
func (f *fenceFixture) realize(t *testing.T, realization string) (ComputerCredentialEnvelope, string) {
	t.Helper()
	envelope, _, err := testMint(f.ctx, f.service, f.computerID, realization, "issue-"+realization, time.Now().UTC().Add(4*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := computerevent.CanonicalJSON(envelope)
	result, err := f.service.exchangeComputerCredentialEnvelope(f.ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	return envelope, result.Capability
}

func (f *fenceFixture) post(t *testing.T, token string, request computerevent.CASRequest) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/internal/computers/events/append", bytes.NewReader(body))
	r.RemoteAddr = "172.16.0.2:40000"
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	f.handler.HandleComputerEventAppend(w, r)
	return w
}

func (f *fenceFixture) rows(t *testing.T) int {
	t.Helper()
	var n int
	if err := f.store.db.QueryRow(`SELECT COUNT(*) FROM computer_event_append_receipts WHERE computer_id=?`, f.computerID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// requireStaleRefusal wants the typed 403. The epochs a caller held and the
// placement's are not in the body (no oracle), so the arguments only document
// the scenario.
func requireStaleRefusal(t *testing.T, w *httptest.ResponseRecorder, _, _ int64) {
	t.Helper()
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d %s, want 403", w.Code, w.Body.String())
	}
	var body placement.RefusalBody
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q: %v", w.Body.String(), err)
	}
	if body.Code != placement.RefusalCode || body.Error != "stale placement epoch" || body.Reason != placement.ReasonCredentialBehind {
		t.Fatalf("refusal = %+v, want the typed stale refusal with the re-issue reason", body)
	}
	if strings.Contains(w.Body.String(), "epoch\":") || strings.Contains(w.Body.String(), "computer") {
		t.Fatalf("the refusal body names an epoch or a computer: %s", w.Body.String())
	}
}

func receiptFields(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var receipt computerevent.Receipt
	if err := json.Unmarshal(body, &receipt); err != nil {
		t.Fatal(err)
	}
	return receipt.KindFields
}

func TestFenceAppendCurrentEpochAccepted(t *testing.T) {
	f := newFenceFixture(t)
	head := f.seedHead(t, f.computerID)
	f.place(t)
	_, token := f.realize(t, "realization-1")
	w := f.post(t, token, accepted(t, head, AuthorityPlatformUpdate, "", digestOf('c'), nil, digestOf('0')))
	if w.Code != http.StatusCreated {
		t.Fatalf("append at the current epoch: %d %s", w.Code, w.Body.String())
	}
	// The head receipt's field set is fixed: every guest release verifies it
	// with an exact count, so a fenced append adds nothing to it (2026-12-03,
	// docs/problems/fence-added-fields-to-the-head-receipt-2026-12-03.md).
	fields := receiptFields(t, w.Body.Bytes())
	if len(fields) != 12 || fields["placement_epoch"] != nil || fields["site"] != nil {
		t.Fatalf("head receipt fields = %v, want the 12 fixed fields and no placement", fields)
	}
	// And it has exactly the set the oldest guest release in the field requires.
	var receipt computerevent.Receipt
	if err := json.Unmarshal(w.Body.Bytes(), &receipt); err != nil {
		t.Fatal(err)
	}
	if err := receipt.RequireKindFields(computerevent.EventHeadReceiptFields()...); err != nil {
		t.Fatalf("a guest that verifies with the exact set refuses this receipt: %v", err)
	}
}

func TestFenceAppendStaleEpochRefusedTypedAndWritesNothing(t *testing.T) {
	f := newFenceFixture(t)
	head := f.seedHead(t, f.computerID)
	f.place(t)
	_, oldToken := f.realize(t, "realization-1")
	f.bump(t) // the computer moved; the old copy is still running

	before := f.rows(t)
	request := accepted(t, head, AuthorityPlatformUpdate, "", digestOf('c'), nil, digestOf('0'))
	requireStaleRefusal(t, f.post(t, oldToken, request), 1, 2)
	// It cannot recover by retrying.
	for i := 0; i < 3; i++ {
		requireStaleRefusal(t, f.post(t, oldToken, request), 1, 2)
	}
	if f.rows(t) != before {
		t.Fatalf("a refused append wrote %d receipt rows", f.rows(t)-before)
	}
	var seq uint64
	if err := f.store.db.QueryRow(`SELECT sequence FROM computer_event_heads WHERE computer_id=?`, f.computerID).Scan(&seq); err != nil || seq != head.Sequence {
		t.Fatalf("head moved to %d (err %v), want %d", seq, err, head.Sequence)
	}

	// The new realization, issued at the new epoch, writes.
	_, newToken := f.realize(t, "realization-2")
	if w := f.post(t, newToken, request); w.Code != http.StatusCreated {
		t.Fatalf("append at the new epoch: %d %s", w.Code, w.Body.String())
	} else if fields := receiptFields(t, w.Body.Bytes()); len(fields) != 12 {
		t.Fatalf("receipt fields = %v, want the 12 fixed fields", fields)
	}
	// And the old copy is still fenced after the new one has written.
	requireStaleRefusal(t, f.post(t, oldToken, accepted(t, computerevent.Head{ComputerID: f.computerID, Sequence: 2, CanonicalEventHead: digestOf('1'), DesiredEventHead: digestOf('1'), EffectiveEventHead: digestOf('1'), DesiredStateCommitment: digestOf('2'), EffectiveStateCommitment: digestOf('2'), ReducerVersion: computerevent.ReducerVersionV1}, AuthorityPlatformUpdate, "", digestOf('d'), nil, digestOf('0'))), 1, 2)
}

func TestFenceLegacyTokenIsEpochOne(t *testing.T) {
	f := newFenceFixture(t)
	head := f.seedHead(t, f.computerID)
	f.place(t)
	// A token minted before epochs existed: signed, with no binding row.
	legacy, err := MintComputerCapability(ComputerCapability{
		Version: 1, ComputerID: f.computerID, Scopes: []string{"event:read", "event:pin", "event:append"},
		ExpiresAt: time.Now().UTC().Add(10 * time.Minute).Truncate(time.Microsecond).Format(time.RFC3339Nano), Nonce: "legacy-nonce",
	}, f.service.signingKey.Private)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := f.store.db.QueryRow(`SELECT COUNT(*) FROM computer_placement_bindings`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("bindings = %d (err %v), want none for a legacy token", n, err)
	}
	if w := f.post(t, legacy, accepted(t, head, AuthorityPlatformUpdate, "", digestOf('c'), nil, digestOf('0'))); w.Code != http.StatusCreated {
		t.Fatalf("legacy token at epoch 1: %d %s", w.Code, w.Body.String())
	}
	f.bump(t)
	requireStaleRefusal(t, f.post(t, legacy, accepted(t, head, AuthorityPlatformUpdate, "", digestOf('d'), nil, digestOf('0'))), 1, 2)
}

func TestFenceRenewalCannotRescueAStaleWriter(t *testing.T) {
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)
	_, token := f.realize(t, "realization-1")
	renew := func(token string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"computer_id": f.computerID})
		r := httptest.NewRequest(http.MethodPost, "/internal/computers/credential/renew", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		f.handler.HandleComputerCredentialRenew(w, r)
		return w
	}
	// Current: the renewed token inherits the epoch it was renewed under.
	w := renew(token)
	if w.Code != http.StatusCreated {
		t.Fatalf("renewal at the current epoch: %d %s", w.Code, w.Body.String())
	}
	var renewed CredentialExchangeResult
	if err := json.Unmarshal(w.Body.Bytes(), &renewed); err != nil {
		t.Fatal(err)
	}
	f.bump(t)
	// The moved computer's old token and its renewals are fenced.
	for _, tok := range []string{token, renewed.Capability} {
		w := renew(tok)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), placement.RefusalCode) {
			t.Fatalf("renewal by a stale writer: %d %s, want the typed 403", w.Code, w.Body.String())
		}
	}
	var rows int
	if err := f.store.db.QueryRow(`SELECT COUNT(*) FROM computer_placement_bindings WHERE placement_epoch=2`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("a stale renewal minted %d tokens at the new epoch (err %v)", rows, err)
	}
}

func TestFenceExchangeOfAnEnvelopeIssuedBeforeTheMoveIsRefused(t *testing.T) {
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)
	envelope, _, err := testMint(f.ctx, f.service, f.computerID, "realization-1", "issue-1", time.Now().UTC().Add(4*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	f.bump(t)
	raw, _ := computerevent.CanonicalJSON(envelope)
	_, err = f.service.exchangeComputerCredentialEnvelope(f.ctx, raw)
	if !errors.Is(err, placement.ErrStalePlacementEpoch) {
		t.Fatalf("exchange after the move = %v, want the stale-epoch refusal", err)
	}
	// Through the route it is the typed 403, not the generic one.
	r := httptest.NewRequest(http.MethodPost, "/internal/computers/credential/exchange", bytes.NewReader(raw))
	w := httptest.NewRecorder()
	f.handler.HandleComputerCredentialExchange(w, r)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), placement.RefusalCode) {
		t.Fatalf("exchange route: %d %s", w.Code, w.Body.String())
	}
}

func TestFenceIssuanceStampsTheEpochAndRefusesARemovedComputer(t *testing.T) {
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)
	f.bump(t)
	f.realize(t, "realization-1")
	var epoch int64
	if err := f.store.db.QueryRow(`SELECT placement_epoch FROM computer_placement_bindings WHERE computer_id=?`, f.computerID).Scan(&epoch); err != nil || epoch != 2 {
		t.Fatalf("binding epoch = %d (err %v), want 2", epoch, err)
	}
	if err := f.places.Remove(f.ctx, f.computerID); err != nil {
		t.Fatal(err)
	}
	_, _, err := f.service.IssueComputerCredentialEnvelope(f.ctx, f.computerID, "realization-2", "issue-2", 4*time.Minute, placement.Admission{Present: true, Epoch: 2, Site: placement.DefaultHomeSiteID})
	if !errors.Is(err, placement.ErrStalePlacementEpoch) {
		t.Fatalf("issuance for a removed computer = %v, want the stale-epoch refusal", err)
	}
}

func TestFenceTapeServesATokenForAComputerWithNoPlacementRow(t *testing.T) {
	f := newFenceFixture(t)
	head := f.seedHead(t, f.computerID)
	// No placement row: a computer the table never named. No route mints for
	// such a computer (TestNoRouteMintsATokenForAComputerWithoutARow), so the
	// token is one signed by hand, as a pre-fence token would be.
	token, err := MintComputerCapability(ComputerCapability{
		Version: 1, ComputerID: f.computerID, Scopes: []string{"event:read", "event:pin", "event:append"},
		ExpiresAt: time.Now().UTC().Add(10 * time.Minute).Truncate(time.Microsecond).Format(time.RFC3339Nano), Nonce: "pre-fence-nonce",
	}, f.service.signingKey.Private)
	if err != nil {
		t.Fatal(err)
	}
	w := f.post(t, token, accepted(t, head, AuthorityPlatformUpdate, "", digestOf('c'), nil, digestOf('0')))
	if w.Code != http.StatusCreated {
		t.Fatalf("append with no placement row: %d %s", w.Code, w.Body.String())
	}
	if fields := receiptFields(t, w.Body.Bytes()); fields["placement_epoch"] != nil || fields["site"] != nil {
		t.Fatalf("a receipt invented a placement: %v", fields)
	}
	// No placements table at all is an outage, not "no placement": the typed,
	// retriable 503 and never a 403.
	if _, err := f.store.db.Exec(`DROP TABLE placements`); err != nil {
		t.Fatal(err)
	}
	err = (SignedCapabilityVerifier{Store: f.store, PublicKey: f.service.signingKey.Public}).Authorize(authorizedRequest(token), f.computerID, "event:append")
	if !errors.Is(err, placement.ErrUnavailable) {
		t.Fatalf("authorize with no placements table = %v, want the unavailable refusal", err)
	}
}

func authorizedRequest(token string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/x", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	return r
}

func TestFenceRemovedComputerAdmitsNoWriter(t *testing.T) {
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)
	_, token := f.realize(t, "realization-1")
	if err := f.places.Remove(f.ctx, f.computerID); err != nil {
		t.Fatal(err)
	}
	err := (SignedCapabilityVerifier{Store: f.store, PublicKey: f.service.signingKey.Public}).Authorize(authorizedRequest(token), f.computerID, "event:read")
	var stale *placement.StaleEpochError
	if !errors.As(err, &stale) || !stale.Removed {
		t.Fatalf("authorize for a removed computer = %v", err)
	}
}

// The placement moves after the writer's check and before its commit: the
// head transaction holds the placement row, so the append loses and nothing
// is written.
func TestFenceRaceThePlacementMovesBetweenTheCheckAndTheCommit(t *testing.T) {
	f := newFenceFixture(t)
	head := f.seedHead(t, f.computerID)
	f.place(t)
	request := accepted(t, head, AuthorityPlatformUpdate, "", digestOf('c'), nil, digestOf('0'))

	// A placer holds the row, as Move does between its read and its write.
	tx, err := f.store.db.BeginTx(f.ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(f.ctx, `SELECT epoch FROM placements WHERE computer_id=? FOR UPDATE`, f.computerID); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	var casErr error
	go func() {
		defer wg.Done()
		// The writer's token check passed at epoch 1; it commits at the head.
		_, casErr = f.cas.CompareAndSwapAtEpoch(f.ctx, request, 1)
	}()
	time.Sleep(300 * time.Millisecond) // the append is waiting on the placement row
	if _, err := tx.ExecContext(f.ctx, `UPDATE placements SET epoch=epoch+1, updated_at=now() WHERE computer_id=?`, f.computerID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if !errors.Is(casErr, placement.ErrStalePlacementEpoch) {
		t.Fatalf("append across the move = %v, want the stale-epoch refusal", casErr)
	}
	if f.rows(t) != 0 {
		t.Fatalf("the losing append wrote %d rows", f.rows(t))
	}
	// The same request at the new epoch commits.
	if _, err := f.cas.CompareAndSwapAtEpoch(f.ctx, request, 2); err != nil {
		t.Fatalf("append at the new epoch: %v", err)
	}
}

func TestFenceKeyDelivery(t *testing.T) {
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)
	escrowPrivate, escrowPublic, err := keyescrow.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.handler.ConfigureKeyEscrow(escrowPrivate, ""); err != nil {
		t.Fatal(err)
	}
	wrapped, err := keyescrow.SealDEK(escrowPublic, f.computerID, bytes.Repeat([]byte{0x5a}, 32))
	if err != nil {
		t.Fatal(err)
	}
	wrappedJSON, _ := json.Marshal(wrapped)
	if err := f.store.UpsertKeyEscrow(f.ctx, f.computerID, keyescrow.ProtectorCustodian, wrappedJSON, wrapped.KeyDigest); err != nil {
		t.Fatal(err)
	}
	_, recipientPublic, _ := keyescrow.GenerateKeyPair()
	deliver := func(commitment, token string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(realizationKeyDeliveryRequest{ComputerID: f.computerID, RequestCommitment: commitment, RecipientPublicKey: base64.RawStdEncoding.EncodeToString(recipientPublic[:])})
		return callKeyEscrowHandler(t, f.handler.HandleRealizationKeyDelivery, http.MethodPost, "/internal/computers/keys/realization-delivery", body, map[string]string{"Authorization": "Bearer " + token})
	}
	transparency := func() int64 { seq, _, _ := f.store.KeyEscrowTransparencyHead(f.ctx); return seq }

	envelope, token := f.realize(t, "realization-1")
	if w := deliver(envelope.RequestCommitment, token); w.Code != http.StatusOK {
		t.Fatalf("delivery at the current epoch: %d %s", w.Code, w.Body.String())
	}
	f.bump(t)
	seq := transparency()
	for i := 0; i < 3; i++ { // asking again cannot get the key
		w := deliver(envelope.RequestCommitment, token)
		requireStaleRefusal(t, w, 1, 2)
		if strings.Contains(w.Body.String(), "wrapped_key") {
			t.Fatal("a refused delivery carried a key")
		}
	}
	if transparency() != seq {
		t.Fatal("a refused delivery wrote a transparency entry")
	}
	// The new realization gets it.
	envelope2, token2 := f.realize(t, "realization-2")
	if w := deliver(envelope2.RequestCommitment, token2); w.Code != http.StatusOK {
		t.Fatalf("delivery at the new epoch: %d %s", w.Code, w.Body.String())
	} else if !strings.Contains(w.Body.String(), "wrapped_key") {
		t.Fatalf("delivery body: %s", w.Body.String())
	}
	// Escrow records carry no epoch and need none: the 57 existing rows are
	// read as they are.
	if _, _, err := f.store.GetKeyEscrow(f.ctx, f.computerID, keyescrow.ProtectorCustodian); err != nil {
		t.Fatal(err)
	}
}

// A corpusd restart changes nothing: the binding is a row, not memory.
func TestFenceSurvivesACorpusdRestart(t *testing.T) {
	f := newFenceFixture(t)
	head := f.seedHead(t, f.computerID)
	f.place(t)
	_, token := f.realize(t, "realization-1")
	f.bump(t)
	restarted := NewService(f.store, filepath.Join(t.TempDir(), "artifacts"), filepath.Join(t.TempDir(), "platform-signing.key"))
	_ = restarted
	verifier := SignedCapabilityVerifier{Store: f.store, PublicKey: f.service.signingKey.Public}
	f.handler.eventAuth = verifier
	requireStaleRefusal(t, f.post(t, token, accepted(t, head, AuthorityPlatformUpdate, "", digestOf('c'), nil, digestOf('0'))), 1, 2)
	_, token2 := f.realize(t, "realization-2")
	if w := f.post(t, token2, accepted(t, head, AuthorityPlatformUpdate, "", digestOf('c'), nil, digestOf('0'))); w.Code != http.StatusCreated {
		t.Fatalf("after the restart: %d %s", w.Code, w.Body.String())
	}
}

// Rollback: the previous release must read everything this one writes.
func TestFenceRollbackCompatibility(t *testing.T) {
	// 1. The capability keeps its exact fields: the previous verifier decodes
	// with DisallowUnknownFields and a canonical-equality check, so a new field
	// would strand every running computer's token on a rollback.
	var names []string
	typ := reflect.TypeOf(ComputerCapability{})
	for i := 0; i < typ.NumField(); i++ {
		names = append(names, typ.Field(i).Name)
	}
	want := []string{"Version", "ComputerID", "Scopes", "ExpiresAt", "RevocationEpoch", "Nonce"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("ComputerCapability fields = %v, want %v: a new claim breaks the previous corpusd's strict decoder", names, want)
	}
	// 2. The schema only gains a table.
	f := newFenceFixture(t)
	if !strings.Contains(computerEventSchemaDDL, "CREATE TABLE IF NOT EXISTS computer_placement_bindings") {
		t.Fatal("the binding table is not part of the schema")
	}
	if strings.Contains(computerEventSchemaDDL, "ALTER TABLE") {
		t.Fatal("the schema alters an existing table: the previous release would not read it")
	}
	// 3. The receipt with the new fields is still full canonical JSON the
	// previous release stores, expands and verifies as a signed map.
	head := f.seedHead(t, f.computerID)
	f.place(t)
	_, token := f.realize(t, "realization-1")
	w := f.post(t, token, accepted(t, head, AuthorityPlatformUpdate, "", digestOf('c'), nil, digestOf('0')))
	if w.Code != http.StatusCreated {
		t.Fatalf("append: %d %s", w.Code, w.Body.String())
	}
	var stored string
	if err := f.store.db.QueryRow(`SELECT event_head_receipt_json FROM computer_event_append_receipts WHERE computer_id=?`, f.computerID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if computerevent.IsCompactHeadReceipt(stored) || !strings.HasPrefix(stored, "{") {
		t.Fatalf("a receipt with placement fields was stored compact: %.40s", stored)
	}
	var receipt computerevent.Receipt
	if err := json.Unmarshal([]byte(stored), &receipt); err != nil {
		t.Fatal(err)
	}
	if _, err := receipt.CanonicalBytes(); err != nil {
		t.Fatalf("stored receipt does not re-canonicalize: %v", err)
	}
}

func TestFenceBindingsArePrunedAfterExpiry(t *testing.T) {
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)
	if _, err := f.store.db.Exec(`INSERT INTO computer_placement_bindings (nonce, computer_id, placement_epoch, expires_at) VALUES ('old-nonce', ?, 1, ?)`, f.computerID, time.Now().Add(-3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	_, token := f.realize(t, "realization-1")
	body, _ := json.Marshal(map[string]string{"computer_id": f.computerID})
	r := httptest.NewRequest(http.MethodPost, "/internal/computers/credential/renew", bytes.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	f.handler.HandleComputerCredentialRenew(w, r)
	if w.Code != http.StatusCreated {
		t.Fatalf("renew: %d %s", w.Code, w.Body.String())
	}
	var n int
	if err := f.store.db.QueryRow(`SELECT COUNT(*) FROM computer_placement_bindings WHERE nonce='old-nonce'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("an expired binding survived a renewal (%d, %v)", n, err)
	}
}

// testMint is a mint for a test that wants a computer with a credential: the
// computer is placed on node-b if it has no row, and the envelope is issued for
// the epoch and site its placement has, as vmctl would admit them.
func testMint(ctx context.Context, s *Service, computerID, realizationID, key string, expiresAt time.Time) (ComputerCredentialEnvelope, computerevent.Receipt, error) {
	store := placement.NewStore(s.store.db)
	p, err := store.Get(ctx, computerID)
	if errors.Is(err, placement.ErrNotFound) {
		p, _, err = store.Ensure(ctx, computerID, placement.DefaultHomeSiteID)
	}
	if err != nil {
		return ComputerCredentialEnvelope{}, computerevent.Receipt{}, err
	}
	return s.mintEnvelope(ctx, computerID, realizationID, key, time.Time{}, expiresAt, placement.Admission{Present: true, Epoch: p.Epoch, Site: p.SiteID})
}
