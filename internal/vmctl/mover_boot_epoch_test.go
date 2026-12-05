package vmctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Home reserves a boot epoch for every start it tries, and a start that is then
// refused (a computer held for a move, tried by the always-on policy) leaves the
// reservation behind without moving the ownership's epoch. The mover adds one to
// the highest epoch either host reports, so home's status must report the
// highest epoch ever RESERVED for the VM. On 2026-12-05 it reported the last
// booted one, the mover picked a number home had already issued a credential
// for, and the guest was handed that credential, bound to the placement before
// the move.
func TestHomesStatusReportsTheHighestBootEpochEverReserved(t *testing.T) {
	f, hc, c, user, _ := homeHostFixture(t)
	e := NewLocalEndpoint(placement.HomeSiteID, f.reg, hc)
	own := f.reg.GetOwnership(user)
	st, err := e.Status(context.Background(), c, 1)
	if err != nil {
		t.Fatal(err)
	}
	before := st.BootEpoch
	if before < own.Epoch {
		t.Fatalf("status reports boot epoch %d below the ownership's %d", before, own.Epoch)
	}
	// Five starts that reserve and never boot, as the always-on policy made.
	var last int64
	for i := 0; i < 5; i++ {
		if last, err = f.reg.vmManager.ReserveBootEpoch(c.VMID, own.Epoch+1); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.reg.GetOwnership(user).Epoch; got != own.Epoch {
		t.Fatalf("a reservation moved the ownership's epoch to %d", got)
	}
	st, err = e.Status(context.Background(), c, 1)
	if err != nil {
		t.Fatal(err)
	}
	if st.BootEpoch < last {
		t.Fatalf("status reports boot epoch %d; the manager has reserved up to %d, so the mover would reuse %d", st.BootEpoch, last, st.BootEpoch+1)
	}
}

// A credential the mover mints for a start under one placement epoch is never a
// replay of one issued under another: the issuer replays a same-key request, so
// the key carries the placement epoch.
func TestTheMoversCredentialKeyCarriesThePlacementEpoch(t *testing.T) {
	var mu sync.Mutex
	var keys []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/provider/v1/credentials/issue":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"computer_id":"computer-x","raw_token":"bearer","expires_at":"2099-01-01T00:00:00Z"}`))
		case "/internal/computers/credentials/issue":
			var req map[string]string
			_ = json.Unmarshal(body, &req)
			mu.Lock()
			keys = append(keys, req["idempotency_key"])
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"envelope":{"v":1}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	f := newPlacementFixture(t)
	f.reg.SetGatewayURL(srv.URL)
	f.reg.SetCorpusdURL(srv.URL)
	m := RegistryMinter{Registry: f.reg}
	c := MoveComputer{ComputerID: "computer-x", VMID: "vm-x"}
	for _, epoch := range []int64{2, 4} {
		if _, _, err := m.Mint(context.Background(), c, 2058, placement.Admission{Present: true, Epoch: epoch, Site: "node-a"}); err != nil {
			t.Fatalf("mint at placement epoch %d: %v", epoch, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"guest-credential:vm-x-epoch-2058:2058:placement-2", "guest-credential:vm-x-epoch-2058:2058:placement-4"}
	if len(keys) != 2 || keys[0] != want[0] || keys[1] != want[1] {
		t.Fatalf("idempotency keys %q, want %q: the same boot epoch under two placement epochs must not share a key", keys, want)
	}
	// The key home's own start uses for that boot epoch is a third one.
	if own := fmt.Sprintf("guest-credential:%s:%d", realizationIDFor("vm-x", 2058), 2058); own == keys[0] || own == keys[1] {
		t.Fatalf("the mover's key equals the key of home's own start, %q", own)
	}
}

// The mover's start on another host uses a boot epoch reserved at home, above
// everything home reserved, whatever the statuses said.
func TestTheMoverReservesItsBootEpochAtHome(t *testing.T) {
	w := newMoveWorld(t)
	rm := &reservingMinter{taken: 2062}
	w.minter = &rm.recordingMinter
	m := w.newMover()
	m.Minter = rm
	rc, err := m.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: 1})
	if err != nil {
		t.Fatal(err)
	}
	if rc.Outcome != "moved" {
		t.Fatalf("receipt = %+v", rc)
	}
	rm.mu.Lock()
	minted := append([]int64(nil), rm.boots...)
	rm.mu.Unlock()
	if len(minted) != 1 || minted[0] != 2063 {
		t.Fatalf("credentials were minted for boot epochs %v, want [2063] (home had reserved up to 2062)", minted)
	}
	w.siteH.mu.Lock()
	defer w.siteH.mu.Unlock()
	if len(w.siteH.boots) != 1 || w.siteH.boots[0].Epoch != 2063 || w.siteH.boots[0].RealizationID != realizationIDFor(testVM, 2063) {
		t.Fatalf("the site booted %+v, want boot epoch 2063 and its realization id", w.siteH.boots)
	}
}

// A manager that cannot say what it reserved makes home's status an error: a
// guess could repeat a number.
type noEpochReader struct{ VMManager }

func TestHomesStatusIsAnErrorWhenTheReservedEpochsCannotBeRead(t *testing.T) {
	f, hc, c, _, pc := homeHostFixture(t)
	e := NewLocalEndpoint(placement.HomeSiteID, f.reg, hc)
	f.reg.SetVMManager(noEpochReader{pc})
	if st, err := e.Status(context.Background(), c, 1); err == nil {
		t.Fatalf("status = %+v with a manager that cannot report reserved boot epochs", st)
	}
}

type failingEpochReader struct {
	VMManager
	err error
}

func (f failingEpochReader) StoredBootEpoch(string) (int64, error) { return 0, f.err }

func TestHomesStatusIsAnErrorWhenTheReservedEpochReadFails(t *testing.T) {
	f, hc, c, _, pc := homeHostFixture(t)
	e := NewLocalEndpoint(placement.HomeSiteID, f.reg, hc)
	f.reg.SetVMManager(failingEpochReader{VMManager: pc, err: errors.New("the disk said no")})
	if st, err := e.Status(context.Background(), c, 1); err == nil || !strings.Contains(err.Error(), "the disk said no") {
		t.Fatalf("status = %+v, %v: a failed read of the reserved epochs must be the error", st, err)
	}
}

// The production minter reserves in home's own VM manager: the number it
// answers is above everything reserved there, and home's next own start is
// above it in turn.
func TestRegistryMinterReservesInHomesManager(t *testing.T) {
	f, hc, c, user, _ := homeHostFixture(t)
	m := RegistryMinter{Registry: f.reg}
	own := *f.reg.GetOwnership(user)
	for i := 0; i < 5; i++ { // five refused starts, as the always-on policy made
		if _, err := f.reg.vmManager.ReserveBootEpoch(c.VMID, own.Epoch+1); err != nil {
			t.Fatal(err)
		}
	}
	st, err := NewLocalEndpoint(placement.HomeSiteID, f.reg, hc).Status(context.Background(), c, 1)
	if err != nil {
		t.Fatal(err)
	}
	// The mover asks for one above the status; a reservation that slipped in
	// between must still not be handed out twice.
	slipped, err := f.reg.vmManager.ReserveBootEpoch(c.VMID, own.Epoch+1)
	if err != nil {
		t.Fatal(err)
	}
	got, err := m.ReserveBoot(context.Background(), c, st.BootEpoch+1)
	if err != nil {
		t.Fatal(err)
	}
	if got <= slipped || got <= st.BootEpoch {
		t.Fatalf("the mover was given boot epoch %d; home had reserved up to %d (status said %d)", got, slipped, st.BootEpoch)
	}
	next, err := f.reg.reserveFreshVMConfig(&own, "", f.reg.vmManager)
	if err != nil {
		t.Fatal(err)
	}
	if next.Epoch <= got {
		t.Fatalf("home's next own start reserved %d, not above the mover's %d", next.Epoch, got)
	}
	f.reg.SetVMManager(nil)
	if _, err := m.ReserveBoot(context.Background(), c, 1); err == nil {
		t.Fatal("a reservation with no manager was answered")
	}
}
