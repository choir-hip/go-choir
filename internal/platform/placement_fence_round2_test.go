package platform

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Review round 2 of station P2. Invariants and their tests, written before
// the code:
//
//  1. No credential is minted without an admission checked against the
//     placement: the one mint function takes the admission as a required
//     argument and no other function reaches the token primitives
//     (TestNoMintIsReachableWithoutAnAdmission, a source scan);
//  2. a purge of one computer removes exactly its own bindings and leaves
//     every other computer's (a lost binding would read as epoch 1 and strand
//     a healthy computer after a bump), and the placement tombstone stays
//     (TestPurgeOfOneComputerKeepsEveryOtherComputersBindings);
//  3. exchange, renew and the tape verifier follow the epoch rule in every
//     placement state, and only a removed computer is refused outright
//     (TestEveryPlacementStateAcrossExchangeRenewAndTape);
//  4. no route creates a token for a computer without a placement row, and
//     removing a computer tombstones its row so its tokens are refused
//     (TestNoRouteMintsATokenForAComputerWithoutARow);
//  5. a database that fails during issuance is a retriable 503, not a final
//     409 (TestIssueDatabaseFailureIsRetriable);
//  6. a relayed request cannot reach the issuance route
//     (TestIssueRouteRefusesARelayedRequest).

func TestNoMintIsReachableWithoutAnAdmission(t *testing.T) {
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	// callee -> the only functions that may call it
	allowed := map[string][]string{
		"buildCredentialEnvelope":         {"mintEnvelope"},
		"MintComputerCapability":          {"exchangeComputerCredentialEnvelope", "RenewComputerCapabilityAt"},
		"bindPlacementEpoch":              {"mintEnvelope", "RenewComputerCapabilityAt", "bindEpochTo"},
		"bindEpochTo":                     {"exchangeComputerCredentialEnvelope"},
		"mintEnvelope":                    {"IssueComputerCredentialEnvelope"},
		"IssueComputerCredentialEnvelope": {"HandleComputerCredentialIssue"},
		"RenewComputerCapabilityAt":       {"HandleComputerCredentialRenew"},
	}
	var found = map[string]bool{}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				var callee string
				switch f := call.Fun.(type) {
				case *ast.SelectorExpr:
					callee = f.Sel.Name
				case *ast.Ident:
					callee = f.Name
				}
				who, guarded := allowed[callee]
				if !guarded {
					return true
				}
				found[callee] = true
				ok = false
				for _, w := range who {
					if w == fn.Name.Name {
						ok = true
					}
				}
				if !ok {
					t.Errorf("%s: %s calls %s, which only %v may call: a credential would be minted without an admission", name, fn.Name.Name, callee, who)
				}
				return true
			})
			// The mint function takes the admission, and checks it.
			if fn.Name.Name == "mintEnvelope" {
				var admissionParam bool
				for _, f := range fn.Type.Params.List {
					if sel, ok := f.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Admission" {
						admissionParam = true
					}
				}
				if !admissionParam {
					t.Errorf("mintEnvelope takes no placement.Admission")
				}
				if !strings.Contains(sourceOf(t, name, fn, fset), "admitMint(") {
					t.Errorf("mintEnvelope does not check the admission")
				}
			}
			if fn.Name.Name == "admitMint" && !strings.Contains(sourceOf(t, name, fn, fset), "placement.CheckAdmission(") {
				t.Errorf("admitMint does not call placement.CheckAdmission")
			}
			// No exported un-admitted mint or host-side renewal exists.
			if fn.Recv != nil && fn.Name.IsExported() && (strings.HasPrefix(fn.Name.Name, "Mint") || fn.Name.Name == "RenewComputerCapability") {
				t.Errorf("%s: %s is an exported mint that takes no admission", name, fn.Name.Name)
			}
		}
	}
	var missing []string
	for callee := range allowed {
		if !found[callee] {
			missing = append(missing, callee)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("the scan found no call of %v: the allow-list is stale", missing)
	}
	// The head compare-and-swap that takes no epoch is for in-process tests;
	// nothing in production calls it.
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, _ := os.ReadFile(name)
		if strings.Contains(string(raw), "eventCAS.CompareAndSwap(") {
			t.Errorf("%s calls the head compare-and-swap without an epoch", name)
		}
	}
}

func sourceOf(t *testing.T, name string, fn *ast.FuncDecl, fset *token.FileSet) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Clean(name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw[fset.Position(fn.Pos()).Offset:fset.Position(fn.End()).Offset])
}

func TestPurgeOfOneComputerKeepsEveryOtherComputersBindings(t *testing.T) {
	f := newTapeFixture(t)
	ctx := f.ctx
	places := placement.NewStore(f.store.db)
	if err := places.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"dead-1", "live-1", "live-2"} {
		if _, _, err := places.Ensure(ctx, id, placement.DefaultHomeSiteID); err != nil {
			t.Fatal(err)
		}
	}
	// live-1 has moved: its tokens are bound to epoch 2; without the binding
	// they would read as epoch 1 and be refused.
	if _, err := places.Move(ctx, "live-1", 1, placement.DefaultHomeSiteID, placement.StatePlaced, "", "t"); err != nil {
		t.Fatal(err)
	}
	f.live("live-1")
	f.live("live-2")
	f.fullComputer("dead-1", 2)
	f.fullComputer("live-1", 2)
	f.fullComputer("live-2", 2)
	exp := "now() + interval '10 minutes'"
	for nonce, tc := range map[string]struct {
		id    string
		epoch int
	}{"n-dead-a": {"dead-1", 1}, "n-dead-b": {"dead-1", 1}, "n-live1-a": {"live-1", 2}, "n-live1-b": {"live-1", 2}, "n-live2": {"live-2", 1}} {
		if _, err := f.store.db.Exec(`INSERT INTO computer_placement_bindings (nonce, computer_id, placement_epoch, expires_at) VALUES (?, ?, ?, `+exp+`)`, nonce, tc.id, tc.epoch); err != nil {
			t.Fatal(err)
		}
	}
	// The computer is removed: its placement keeps a tombstone.
	if err := places.Remove(ctx, "dead-1"); err != nil {
		t.Fatal(err)
	}
	dry := f.dryRun(destroyedReq(true))
	if _, err := f.apply(dry, destroyedReq(true)); err != nil {
		t.Fatal(err)
	}
	if n := f.rowCount("computer_placement_bindings", "dead-1"); n != 0 {
		t.Fatalf("the purged computer kept %d bindings", n)
	}
	if n := f.rowCount("computer_placement_bindings", "live-1"); n != 2 {
		t.Fatalf("a purge of another computer left live-1 %d bindings, want 2", n)
	}
	if n := f.rowCount("computer_placement_bindings", "live-2"); n != 1 {
		t.Fatalf("a purge of another computer left live-2 %d bindings, want 1", n)
	}
	if n := f.rowCount("placements", "dead-1"); n != 1 {
		t.Fatalf("the purge removed the placement tombstone (%d rows)", n)
	}
	// live-1's token is still read at its epoch 2.
	if got, err := boundPlacementEpoch(ctx, f.store.db, "live-1", "n-live1-a"); err != nil || got != 2 {
		t.Fatalf("live-1's binding reads %d (%v), want 2", got, err)
	}
	// The purged computer's old token is refused: its placement is removed.
	p, _ := places.Get(ctx, "dead-1")
	if placement.CheckEpoch(p, placement.LegacyEpoch) == nil {
		t.Fatal("a token of a purged computer would be accepted")
	}
}

// Exchange, renew and the tape verifier follow the epoch rule in every
// state; only removed is refused outright. A start (credentials issued) is
// the narrower predicate placement.CheckStart.
func TestEveryPlacementStateAcrossExchangeRenewAndTape(t *testing.T) {
	for _, state := range []string{placement.StatePlaced, placement.StateMoving, placement.StateRecovering, placement.StateRemoved} {
		t.Run(state, func(t *testing.T) {
			f := newFenceFixture(t)
			f.seedHead(t, f.computerID)
			f.place(t)
			pendingEnv, token := f.realize(t, "r1")
			pending, _, err := f.service.IssueComputerCredentialEnvelope(f.ctx, f.computerID, "r2", "issue-r2", 4*60*1e9, placement.Admission{Present: true, Epoch: 1, Site: placement.DefaultHomeSiteID})
			if err != nil {
				t.Fatal(err)
			}
			_ = pendingEnv
			// The state changes with no epoch change.
			if _, err := f.store.db.Exec(`UPDATE placements SET state=?, stuck=? WHERE computer_id=?`, state, map[bool]string{true: "abandoning@test"}[state == placement.StateRecovering], f.computerID); err != nil {
				t.Fatal(err)
			}
			verifier := SignedCapabilityVerifier{Store: f.store, PublicKey: f.service.signingKey.Public}
			tapeErr := verifier.Authorize(authorizedRequest(token), f.computerID, "event:append")
			_, renewErr := f.service.RenewComputerCapabilityAt(f.ctx, f.computerID, 1)
			raw, _ := computerEnvelopeJSON(pending)
			_, exchangeErr := f.service.exchangeComputerCredentialEnvelope(f.ctx, raw)
			wantRefused := state == placement.StateRemoved
			for name, err := range map[string]error{"tape": tapeErr, "renew": renewErr, "exchange": exchangeErr} {
				if wantRefused != (err != nil) {
					t.Errorf("%s in %s: err = %v, want refused=%v", name, state, err, wantRefused)
				}
				if err != nil && !isStale(err) {
					t.Errorf("%s in %s: %v is not the typed refusal", name, state, err)
				}
			}
			// Issuing a new credential is the narrower start predicate.
			_, _, issueErr := f.service.IssueComputerCredentialEnvelope(f.ctx, f.computerID, "r3", "issue-r3", 4*60*1e9, placement.Admission{Present: true, Epoch: 1, Site: placement.DefaultHomeSiteID})
			// A moving row with no target admits no start on its own site (station
			// M5: only the move's target starts at the moving epoch).
			startAllowed := state == placement.StatePlaced
			if startAllowed != (issueErr == nil) {
				t.Errorf("issue in %s: err = %v, want allowed=%v", state, issueErr, startAllowed)
			}
		})
	}
}

func TestNoRouteMintsATokenForAComputerWithoutARow(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, internalToken)()
	defer hostauth.SetIssuerForTesting(hostauth.ModeEnforce, issuerToken)()
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	// issuance, with and without an admission
	requireCode(t, "issue", f.issue(t, "r1", placement.Admission{Present: true, Epoch: 1, Site: placement.DefaultHomeSiteID}), http.StatusForbidden, placement.RefusalCodeMissing)
	requireCode(t, "issue without an admission", f.issue(t, "r2", placement.Admission{}), http.StatusForbidden, placement.RefusalCodeMissing)
	// renewal
	if _, err := f.service.RenewComputerCapabilityAt(f.ctx, f.computerID, 1); err == nil || placement.RefusalWire(err).Code != placement.RefusalCodeMissing {
		t.Fatalf("renewal with no row: %v", err)
	}
	if f.bindingRows(t) != 0 || f.issuedRows(t) != 0 {
		t.Fatal("a route minted for a computer with no placement row")
	}
	// Removing a computer tombstones its row (never deletes it), so every
	// token it held is refused from then on.
	f.place(t)
	_, token := f.realize(t, "r3")
	if err := f.places.Remove(f.ctx, f.computerID); err != nil {
		t.Fatal(err)
	}
	if p, err := f.places.Get(f.ctx, f.computerID); err != nil || p.State != placement.StateRemoved {
		t.Fatalf("removal left %+v (%v), want a tombstone", p, err)
	}
	verifier := SignedCapabilityVerifier{Store: f.store, PublicKey: f.service.signingKey.Public}
	if err := verifier.Authorize(authorizedRequest(token), f.computerID, "event:append"); !isStale(err) {
		t.Fatalf("a removed computer's token: %v", err)
	}
}

func TestIssueDatabaseFailureIsRetriable(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, internalToken)()
	defer hostauth.SetIssuerForTesting(hostauth.ModeEnforce, issuerToken)()
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)
	_ = f.store.db.Close()
	w := f.issue(t, "r1", placement.Admission{Present: true, Epoch: 1, Site: placement.DefaultHomeSiteID})
	requireCode(t, "issue with the database down", w, http.StatusServiceUnavailable, placement.RefusalCodeUnavailable)
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("a retriable 503 carries Retry-After")
	}
}

func TestIssueRouteRefusesARelayedRequest(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, internalToken)()
	defer hostauth.SetIssuerForTesting(hostauth.ModeEnforce, issuerToken)()
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)
	handler := hostauth.Middleware(http.HandlerFunc(f.handler.HandleComputerCredentialIssue))
	for _, header := range []string{"X-Choir-Relayed-Site", "X-Choir-Relayed-Guest", "X-Choir-Relay-Anything"} {
		body, _ := json.Marshal(computerCredentialIssueRequest{ComputerID: f.computerID, RealizationID: "rx", IdempotencyKey: "kx"})
		r := httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader(body))
		r.Header.Set("X-Internal-Caller", "true")
		r.Header.Set(hostauth.Header, internalToken)
		r.Header.Set(hostauth.IssuerHeader, issuerToken)
		placement.Admission{Present: true, Epoch: 1, Site: placement.DefaultHomeSiteID}.Mark(r)
		r.Header.Set(header, "node-a")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("a request carrying %s: %d, want 403", header, w.Code)
		}
	}
	if f.issuedRows(t) != 0 {
		t.Fatal("a relayed request minted")
	}
}

func computerEnvelopeJSON(e ComputerCredentialEnvelope) ([]byte, error) {
	return computerevent.CanonicalJSON(e)
}

// A zero-value admission binds nothing at a moved epoch, whatever its callee
// does: admitMint itself requires epoch 1 and binds the legacy epoch.
func TestAZeroValueAdmissionIsRefusedAtAMovedEpochAndBindsOneAtEpochOne(t *testing.T) {
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)
	if epoch, err := f.service.admitMint(f.ctx, f.computerID, placement.Admission{}); err != nil || epoch != placement.LegacyEpoch {
		t.Fatalf("zero admission at epoch 1 = %d, %v, want the legacy epoch", epoch, err)
	}
	f.bump(t)
	if _, err := f.service.admitMint(f.ctx, f.computerID, placement.Admission{}); !isStale(err) {
		t.Fatalf("zero admission at epoch 2: %v, want the typed stale refusal", err)
	}
	_, _, err := f.service.IssueComputerCredentialEnvelope(f.ctx, f.computerID, "r1", "k1", 4*60*1e9, placement.Admission{})
	if !isStale(err) || f.bindingRows(t) != 0 || f.issuedRows(t) != 0 {
		t.Fatalf("issue with a zero admission at epoch 2: %v, bindings %d, issued %d", err, f.bindingRows(t), f.issuedRows(t))
	}
}

// A purge that read a computer destroyed must not delete the bindings of the
// same id recreated at a higher epoch, whether the recreation lands between
// its dry run and its delete or just before its transaction.
func TestPurgeDoesNotDeleteTheBindingsOfARecreatedComputer(t *testing.T) {
	f := newTapeFixture(t)
	ctx := f.ctx
	places := placement.NewStore(ctx2(f))
	if _, _, err := places.Ensure(ctx, "dead-1", placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	f.fullComputer("dead-1", 2)
	if _, err := f.store.db.Exec(`INSERT INTO computer_placement_bindings (nonce, computer_id, placement_epoch, expires_at) VALUES ('old', 'dead-1', 1, now() + interval '10 minutes')`); err != nil {
		t.Fatal(err)
	}
	if err := places.Remove(ctx, "dead-1"); err != nil {
		t.Fatal(err)
	}
	dry := f.dryRun(destroyedReq(true))
	// The computer is created again under the same id, at the next epoch, with
	// new tokens, after the purge decided and before it deletes.
	f.svc.tapeSweep.beforeRowsDelete = func(id string) error {
		p, _, err := places.Ensure(ctx, id, placement.DefaultHomeSiteID)
		if err != nil || p.Epoch != 3 || p.State != placement.StatePlaced {
			t.Errorf("recreation = %+v, %v, want epoch 3 placed (the removal took 2)", p, err)
		}
		_, err = f.store.db.Exec(`INSERT INTO computer_placement_bindings (nonce, computer_id, placement_epoch, expires_at) VALUES ('new', ?, 3, now() + interval '10 minutes')`, id)
		return err
	}
	_, _ = f.apply(dry, destroyedReq(true))
	var n int
	if err := f.store.db.QueryRow(`SELECT COUNT(*) FROM computer_placement_bindings WHERE nonce='new'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the recreated computer's binding was deleted by a stale purge (%d, %v)", n, err)
	}
	if got, err := boundPlacementEpoch(ctx, f.store.db, "dead-1", "new"); err != nil || got != 3 {
		t.Fatalf("the recreated computer's token reads epoch %d (%v), want 3", got, err)
	}
}

func ctx2(f *tapeFixture) *sql.DB { return f.store.db }
