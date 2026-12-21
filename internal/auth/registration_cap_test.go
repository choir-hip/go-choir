package auth

import (
	"fmt"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostroom"
)

// The host's room (internal/hostroom) no longer bounds sign-up: a public
// sign-up is the free tier and holds no computer (computer_entitlement.go).
// The room bounds entitling an account to a cloud computer instead, because a
// computer is what takes disk. The room arithmetic keeps its guards, written
// before the code:
//  1. a missing, stale or unreadable reading admitting a computer (closed,
//     never open);
//  2. an account with no computer holding room, or a computer that exists
//     not holding the gap to a footprint;
//  3. the promise released when a computer appears, while its disk is a
//     fraction of the footprint it grows to (the room then grows as computers
//     open);
//  4. no room plan configured, or a partial one, admitting anyone;
//  5. the waitlist keyed by a spelling (two spellings, two rows), unbounded
//     for a stranger (a whole IPv6 /64 is one source), or kept past its TTL;
// and, new with K21 O1:
//  6. a free sign-up waiting on the room, or left without a recorded tier.

const gib = uint64(1) << 30

type roomFixture struct {
	mu     sync.Mutex
	free   uint64
	path   string
	broken bool
}

func (f *roomFixture) freeBytes(string) (uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.broken {
		return 0, fmt.Errorf("statfs: no such device")
	}
	return f.free, nil
}

func (f *roomFixture) setFree(g uint64) { f.mu.Lock(); f.free = g * gib; f.mu.Unlock() }

// owners writes the file vmctl writes: these users have a computer that holds
// a whole footprint already.
func (f *roomFixture) owners(t *testing.T, at time.Time, ids ...string) {
	t.Helper()
	var os []hostroom.Owner
	for _, id := range ids {
		os = append(os, hostroom.Owner{UserID: id, DiskBytes: 9 * gib})
	}
	f.ownersWith(t, at, os...)
}

// ownersWith writes the file with the disk each computer holds.
func (f *roomFixture) ownersWith(t *testing.T, at time.Time, os ...hostroom.Owner) {
	t.Helper()
	if err := hostroom.WriteOwners(f.path, at, os); err != nil {
		t.Fatal(err)
	}
}

// withRoom gives h a bound of reserve 100 GiB and a footprint of 9 GiB, with
// freeGiB free, and a fresh owners file that lists owners (each holding a
// whole footprint).
func withRoom(t *testing.T, h *Handler, freeGiB uint64, owners ...string) *roomFixture {
	t.Helper()
	f := &roomFixture{free: freeGiB * gib, path: filepath.Join(t.TempDir(), "computer-owners.json")}
	f.owners(t, time.Now(), owners...)
	h.room = &hostRoom{
		plan:       hostroom.Plan{ReserveBytes: 100 * gib, FootprintBytes: 9 * gib},
		ownersPath: f.path,
		statPath:   t.TempDir(),
		free:       f.freeBytes,
		now:        time.Now,
	}
	return f
}

// openRoomForTests is the plan a test server runs with: a petabyte free, so
// the room never decides a test that is about something else.
func openRoomForTests(t *testing.T, h *Handler) {
	t.Helper()
	withRoom(t, h, 1<<20)
}

func addPasskey(t *testing.T, h *Handler, userID, email string) {
	t.Helper()
	if _, err := h.store.CreateUser(userID, email); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := h.store.CreateCredential(&Credential{
		ID: "cred-" + userID, UserID: userID, PublicKey: []byte("k"), AttestationType: "none",
		Transport: `["internal"]`, AAGUID: make([]byte, 16), Flags: "{}", CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("CreateCredential: %v", err)
	}
}

// Failure 6: a free sign-up does not read the room at all. With no plan, a
// partial plan, no owners file, a stale one, an unreadable disk or no place
// left, the mail, the begin and the finish all succeed and the account is
// written free (computer_entitled = 0).
func TestFreeSignUpDoesNotWaitOnTheHostsRoom(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T, h *Handler){
		"no plan": func(t *testing.T, h *Handler) { h.room = newHostRoom(nil, "/x/auth.db") },
		"partial plan": func(t *testing.T, h *Handler) {
			h.room = newHostRoom(&RoomConfig{Err: "AUTH_ROOM_OWNERS_PATH is missing"}, "/x/auth.db")
		},
		"nil room": func(t *testing.T, h *Handler) { h.room = nil },
		"no owners file": func(t *testing.T, h *Handler) {
			withRoom(t, h, 300)
			h.room.ownersPath = filepath.Join(t.TempDir(), "absent.json")
		},
		"stale owners file": func(t *testing.T, h *Handler) {
			f := withRoom(t, h, 300)
			f.owners(t, time.Now().Add(-10*time.Minute))
		},
		"disk unreadable": func(t *testing.T, h *Handler) { withRoom(t, h, 300).broken = true },
		"no place left":   func(t *testing.T, h *Handler) { withRoom(t, h, 100) },
	} {
		t.Run(name, func(t *testing.T) {
			h := appEnv(t)
			setup(t, h)
			email := "free-" + hashEmail(name)[:8] + "@example.com"
			if rec := createAccount(t, h, email, newSoftPasskey(t), testOrigin); rec.Code != http.StatusOK {
				t.Fatalf("free sign-up with %s = %d %s, want 200", name, rec.Code, rec.Body.String())
			}
			u, err := h.store.GetUserByEmail(email)
			if err != nil {
				t.Fatal(err)
			}
			if u.ComputerEntitled || u.ComputerEntitlementSource != EntitlementSourceFree {
				t.Fatalf("a public sign-up is entitled=%t source=%q, want free", u.ComputerEntitled, u.ComputerEntitlementSource)
			}
		})
	}
}

// Failures 1 and 4: a grant asks the room, and an unreadable room refuses it.
func TestGrantRoomRefusesWithoutAReading(t *testing.T) {
	t.Setenv("AUTH_ROOM_RESERVE_GIB", "")
	t.Setenv("AUTH_ROOM_FOOTPRINT_GIB", "")
	t.Setenv("AUTH_ROOM_OWNERS_PATH", "")
	if err := RoomAdmitFromEnv(filepath.Join(t.TempDir(), "auth.db")); err == nil {
		t.Fatal("a grant was admitted with no room plan")
	}
	t.Setenv("AUTH_ROOM_RESERVE_GIB", "100")
	t.Setenv("AUTH_ROOM_FOOTPRINT_GIB", "15")
	t.Setenv("AUTH_ROOM_OWNERS_PATH", filepath.Join(t.TempDir(), "absent.json"))
	if err := RoomAdmitFromEnv(filepath.Join(t.TempDir(), "auth.db")); err == nil {
		t.Fatal("a grant was admitted with no owners file")
	}
}

// An account that has an account still signs in with the host full.
func TestSignInStillWorksWithTheRoomGone(t *testing.T) {
	h := appEnv(t)
	f := withRoom(t, h, 160)
	first := newSoftPasskey(t)
	if rec := createAccount(t, h, "first@example.com", first, testOrigin); rec.Code != 200 {
		t.Fatalf("first = %d: %s", rec.Code, rec.Body.String())
	}
	f.setFree(100)
	opts := decodeMap(t, postJSON(h.HandleAppLoginBegin, map[string]string{}))
	if rec := postJSON(h.HandleAppLoginFinish, appFinishBody(testApp, first.assert(t, opts, testOrigin))); rec.Code != 200 {
		t.Fatalf("sign-in with the room gone = %d", rec.Code)
	}
}

// Failure 2 and 3: an account with no computer holds nothing; once its
// computer exists it holds the gap to a footprint, so opening one does not
// make room.
func TestAComputerHoldsItsGrowthGapAndAnAccountWithoutOneHoldsNothing(t *testing.T) {
	h := appEnv(t)
	f := withRoom(t, h, 109) // one place
	if rec := createAccount(t, h, "one@example.com", newSoftPasskey(t), testOrigin); rec.Code != 200 {
		t.Fatalf("the one place: %d %s", rec.Code, rec.Body.String())
	}
	if err := h.room.admit(); err != nil {
		t.Fatalf("an account with no computer held the place: %v", err)
	}
	// Its computer opens: 0.6 GiB of disk, and the free reading falls by that.
	one, _ := h.store.GetUserByEmail("one@example.com")
	const fresh = 644245094
	f.free -= fresh
	f.ownersWith(t, time.Now(), hostroom.Owner{UserID: one.ID, DiskBytes: fresh})
	if err := h.room.admit(); err != ErrRegistrationClosed {
		t.Fatalf("opening a computer made room: %v", err)
	}
	// It grows to a footprint: the free reading falls by the rest, still none.
	f.free -= 9*gib - fresh
	f.ownersWith(t, time.Now(), hostroom.Owner{UserID: one.ID, DiskBytes: 9 * gib})
	if err := h.room.admit(); err != ErrRegistrationClosed {
		t.Fatalf("a grown computer made room: %v", err)
	}
	// Somebody frees disk: now there is a place.
	f.setFree(109)
	if err := h.room.admit(); err != nil {
		t.Fatalf("room after disk was freed: %v", err)
	}
}

// Ten accounts are admitted; all ten open their computers; the room then
// closes, and does not grow as they open.
func TestTenNewComputersOpenAndTheRoomDoesNotGrow(t *testing.T) {
	h := appEnv(t)
	f := withRoom(t, h, 190) // ten places
	var ids []string
	for i := 0; i < 10; i++ {
		email := fmt.Sprintf("ten%d@example.com", i)
		if rec := createAccount(t, h, email, newSoftPasskey(t), testOrigin); rec.Code != 200 {
			t.Fatalf("account %d: %d %s", i, rec.Code, rec.Body.String())
		}
		u, _ := h.store.GetUserByEmail(email)
		ids = append(ids, u.ID)
	}
	// None has a computer yet, so none holds room: the free reading is the bound.
	if err := h.room.admit(); err != nil {
		t.Fatalf("accounts with no computer closed the room: %v", err)
	}
	const fresh = 644245094
	var os []hostroom.Owner
	for i, id := range ids {
		os = append(os, hostroom.Owner{UserID: id, DiskBytes: fresh})
		f.free -= fresh
		f.ownersWith(t, time.Now(), os...)
		// Each opening takes one place: after k computers 10-k remain, and
		// the room is closed only once the tenth has opened.
		var want error
		if i == 9 {
			want = ErrRegistrationClosed
		}
		if err := h.room.admit(); err != want {
			t.Fatalf("after %d computers opened: %v, want %v (opening must not make room)", i+1, err, want)
		}
	}
}

// Failure 7 and 10: records of accounts with no computer (a passkey, proved or
// not, at any address) hold nothing. 898 of them, each charged a footprint,
// closed sign-up on staging for good (owner, 2026-11-24: "dont count any
// account without a computer ... we just have records of email adddresses
// where we deleted the computers for testing").
func TestAccountsWithoutAComputerHoldNothing(t *testing.T) {
	h := appEnv(t)
	withRoom(t, h, 109) // one place
	for i := 0; i < 898; i++ {
		id := fmt.Sprintf("old%d", i)
		addPasskey(t, h, id, id+"@example.com")
		if i%2 == 0 {
			if _, err := h.store.db.Exec(`UPDATE users SET email_verified_at = NULL WHERE id = ?`, id); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := h.room.admit(); err != nil {
		t.Fatalf("898 records with no computer closed sign-up: %v", err)
	}
	if rec := createAccount(t, h, "new@choir.news", newSoftPasskey(t), testOrigin); rec.Code != 200 {
		t.Fatalf("sign-up with 898 records and a free place: %d %s", rec.Code, rec.Body.String())
	}
}

// A computer that exists holds the gap to a footprint, and a free reading
// under reserve plus one footprint is closed.
func TestAnOwnerHoldsItsGapAndLessThanAFootprintOverTheReserveIsClosed(t *testing.T) {
	h := appEnv(t)
	f := withRoom(t, h, 118) // two places
	if err := h.room.admit(); err != nil {
		t.Fatal(err)
	}
	f.ownersWith(t, time.Now(), hostroom.Owner{UserID: "small", DiskBytes: 1 * gib}) // holds 8 GiB
	if err := h.room.admit(); err != nil {
		t.Fatalf("118 - 100 - 8 = 10 GiB is one place: %v", err)
	}
	f.ownersWith(t, time.Now(), hostroom.Owner{UserID: "small", DiskBytes: 1 * gib}, hostroom.Owner{UserID: "small2", DiskBytes: 1 * gib}) // 16 held
	if err := h.room.admit(); err != ErrRegistrationClosed {
		t.Fatalf("118 - 100 - 16 = 2 GiB left admitted: %v", err)
	}
	f.ownersWith(t, time.Now())
	f.setFree(108) // 8 GiB over the reserve, under the 9 GiB footprint
	if err := h.room.admit(); err != ErrRegistrationClosed {
		t.Fatalf("less than a footprint over the reserve admitted: %v", err)
	}
}

// Failure 6.
func TestWaitlistKeyIsTheNormalisedAddressAndItIsBounded(t *testing.T) {
	h, _ := testHandlerEnv(t)
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	add := func(email, src string, at time.Time) bool {
		t.Helper()
		recorded, err := h.store.AddRegistrationWaitlist(email, src, at)
		if err != nil {
			t.Fatal(err)
		}
		return recorded
	}
	if !add("Ada@Example.COM", "src-a", now) || !add(" ada@example.com ", "src-a", now.Add(time.Minute)) {
		t.Fatal("a listed address was not recorded")
	}
	entries, _ := h.store.ListRegistrationWaitlist()
	if len(entries) != 1 || entries[0].Email != "ada@example.com" || entries[0].Attempts != 2 {
		t.Fatalf("one person, two spellings: %+v", entries)
	}

	// One source cannot hold more than waitlistPerSourceMax rows, and the
	// ones it cannot hold are reported as not recorded.
	for i := 0; i < waitlistPerSourceMax+5; i++ {
		got := add(fmt.Sprintf("probe%d@x.org", i), "src-b", now)
		if want := i < waitlistPerSourceMax; got != want {
			t.Fatalf("probe %d recorded = %v, want %v", i, got, want)
		}
	}
	var fromB int
	_ = h.store.db.QueryRow("SELECT COUNT(*) FROM registration_waitlist WHERE source_hash = ?", "src-b").Scan(&fromB)
	if fromB != waitlistPerSourceMax {
		t.Fatalf("one source holds %d rows, want %d", fromB, waitlistPerSourceMax)
	}

	// The table as a whole is bounded.
	for i := 0; i < waitlistTotalMax+50; i++ {
		add(fmt.Sprintf("many%d@x.org", i), fmt.Sprintf("src-%d", i), now)
	}
	var total int
	_ = h.store.db.QueryRow("SELECT COUNT(*) FROM registration_waitlist").Scan(&total)
	if total > waitlistTotalMax {
		t.Fatalf("the waitlist holds %d rows, bound %d", total, waitlistTotalMax)
	}
	if add("one-too-many@x.org", "src-new", now) {
		t.Fatal("a new address at a full table was reported recorded")
	}

	// An address already on the list keeps counting at a full table.
	if !add("ada@example.com", "src-a", now.Add(2*time.Minute)) {
		t.Fatal("a listed address at a full table was reported not recorded")
	}
	entries, _ = h.store.ListRegistrationWaitlist()
	var ada WaitlistEntry
	for _, e := range entries {
		if e.Email == "ada@example.com" {
			ada = e
		}
	}
	if ada.Attempts != 3 {
		t.Fatalf("a listed address stopped counting at a full table: %+v", ada)
	}

	// The sweeper deletes rows past the TTL with nobody being refused: the
	// inventory says an address is deleted 30 days after its last ask.
	n, err := h.store.SweepRegistrationWaitlist(now.Add(waitlistTTL - time.Hour))
	if err != nil || n != 0 {
		t.Fatalf("a sweep inside the TTL deleted %d rows, %v", n, err)
	}
	n, err = h.store.SweepRegistrationWaitlist(now.Add(waitlistTTL + time.Minute))
	if err != nil || n == 0 {
		t.Fatalf("a sweep past the TTL deleted %d rows, %v", n, err)
	}
	entries, _ = h.store.ListRegistrationWaitlist()
	if len(entries) != 1 || entries[0].Email != "ada@example.com" {
		t.Fatalf("after the sweep the list is %d rows, want only the address asked again at +2m", len(entries))
	}
}

// A whole IPv6 /64 is one source: rotating the interface id does not make a
// fresh allowance.
func TestWaitlistSourceIsAnIPv6SlashSixtyFour(t *testing.T) {
	if waitlistSource("2001:db8:1:2::1") != waitlistSource("2001:db8:1:2:ffff::9") {
		t.Fatal("two addresses of one /64 are two sources")
	}
	if waitlistSource("2001:db8:1:2::1") == waitlistSource("2001:db8:1:3::1") {
		t.Fatal("two /64s are one source")
	}
	if waitlistSource("203.0.113.5") == waitlistSource("203.0.113.6") {
		t.Fatal("two IPv4 addresses are one source")
	}
}

// A plan that did not load whole admits no computer; the service keeps running
// (sign-in, recovery and sessions do not depend on it).
func TestRoomFromEnv(t *testing.T) {
	for _, k := range []string{"AUTH_ROOM_RESERVE_GIB", "AUTH_ROOM_FOOTPRINT_GIB", "AUTH_ROOM_OWNERS_PATH"} {
		t.Setenv(k, "")
	}
	cfg, err := LoadConfig()
	if err != nil || cfg.Room != nil {
		t.Fatalf("unset: %v, %+v", err, cfg.Room)
	}
	if newHostRoom(cfg.Room, "/x/auth.db").admit() == nil {
		t.Fatal("an unset plan admitted")
	}
	t.Setenv("AUTH_ROOM_RESERVE_GIB", "100")
	t.Setenv("AUTH_ROOM_FOOTPRINT_GIB", "2")
	t.Setenv("AUTH_ROOM_OWNERS_PATH", "/x/computer-owners.json")
	cfg, err = LoadConfig()
	if err != nil || cfg.Room == nil || cfg.Room.Err != "" || cfg.Room.ReserveGiB != 100 || cfg.Room.FootprintGiB != 2 || cfg.Room.OwnersPath != "/x/computer-owners.json" {
		t.Fatalf("set: %v, %+v", err, cfg.Room)
	}
	for name, set := range map[string]func(){
		"a part missing":                      func() { t.Setenv("AUTH_ROOM_OWNERS_PATH", "") },
		"a zero footprint":                    func() { t.Setenv("AUTH_ROOM_FOOTPRINT_GIB", "0") },
		"a footprint under a real computer's": func() { t.Setenv("AUTH_ROOM_FOOTPRINT_GIB", "1") },
		"a reserve under the deploy floor":    func() { t.Setenv("AUTH_ROOM_RESERVE_GIB", "59") },
		"no reserve":                          func() { t.Setenv("AUTH_ROOM_RESERVE_GIB", "0") },
		"a malformed number":                  func() { t.Setenv("AUTH_ROOM_RESERVE_GIB", "lots") },
	} {
		t.Setenv("AUTH_ROOM_RESERVE_GIB", "100")
		t.Setenv("AUTH_ROOM_FOOTPRINT_GIB", "15")
		t.Setenv("AUTH_ROOM_OWNERS_PATH", "/x/computer-owners.json")
		set()
		cfg, err := LoadConfig()
		if err != nil {
			t.Fatalf("%s stopped the service: %v", name, err)
		}
		if cfg.Room == nil || cfg.Room.Err == "" {
			t.Fatalf("%s loaded as a usable plan: %+v", name, cfg.Room)
		}
		if newHostRoom(cfg.Room, "/x/auth.db").admit() == nil {
			t.Fatalf("%s admitted", name)
		}
	}
}
