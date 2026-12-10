package platform

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/builder"
	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/hostbuild"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Station SD1, section 5 of docs/design/self-development-on-a-site-2026-12-09.md:
// the admission hook corpusd gives hostbuild.Service. The failure list,
// written before the code:
//
//  1. the owner is read from home's route ledger: a computer's id is derived
//     from each route slot (owner, desktop) and compared; a malformed slot is
//     skipped (it can only put its computer in "unknown", the strictest
//     bucket), never failing the scan; no slot is "unknown";
//  2. a platform computer is refused at submit, a terminal refusal (not a 429);
//  3. the lane is mechanical only when admitted_source_patches holds the
//     (computer, patch) AND the request's base is home's deployed base; any
//     other request is counted (an unreadable deployed base counts too);
//  4. the placement gives the site: home or no row is home-placed, a site is
//     its id; a relayed call from the placement's site is that site;
//  5. a counted start is bounded to 24 in a rolling 24 hours per owner (the
//     "unknown" bucket shares one); a mechanical start meets no bound; rows
//     older than 24 hours, other owners' rows, and rows that ended not_admitted
//     or interrupted before a build started do not count; rows older than 48
//     hours are deleted;
//  6. Commit records the row (state active); Rollback records nothing;
//  7. OnTerminal ends the row: done or failed, ended_at, reason, built_at;
//  8. under concurrency, two counted submits for one owner admit exactly one,
//     and the database holds exactly one row.

const (
	admitOwner   = "owner-sd1"
	admitPatch   = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	admitDeploy  = "5555555555555555555555555555555555555555555555555555555555555555"
	admitCommit  = "0123456789abcdef0123456789abcdef01234567"
	admitSite    = "site-a"
	admitOtherPa = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b856"
)

type admissionDBFixture struct {
	t          *testing.T
	store      *Store
	admission  *hostBuildAdmission
	places     *placement.Store
	now        time.Time
	deployFail bool
}

func newAdmissionDBFixture(t *testing.T) *admissionDBFixture {
	t.Helper()
	store, _ := openTestPlatformStore(t)
	t.Cleanup(func() { _ = store.Close() })
	ensureGCRouteTables(t, store)
	f := &admissionDBFixture{t: t, store: store, places: placement.NewStore(store.db), now: time.Now().UTC()}
	f.admission = newHostBuildAdmission(store.db, func() (string, string, error) {
		if f.deployFail {
			return "", "", errors.New("no manifest")
		}
		return admitDeploy, admitCommit, nil
	})
	f.admission.now = func() time.Time { return f.now }
	return f
}

// route writes a route slot (and the closure and program it references).
func (f *admissionDBFixture) route(slot string) {
	f.t.Helper()
	now := time.Now().UTC()
	ref := "code-" + strings.ReplaceAll(slot, ":", "-")
	if _, err := f.store.db.Exec(`INSERT INTO computer_version_code_closures (code_ref, source_commit, closure_json, created_at) VALUES (?,?,?,?) ON CONFLICT DO NOTHING`, ref, "abc", `{}`, now); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.store.db.Exec(`INSERT INTO computer_version_artifact_programs (artifact_program_ref, program_json, created_at) VALUES (?,?,?) ON CONFLICT DO NOTHING`, "prog-"+ref, `{}`, now); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.store.db.Exec(`INSERT INTO computer_version_route_slots (route_slot_id, current_code_ref, current_artifact_program_ref, generation, latest_receipt_id, updated_at) VALUES (?,?,?,?,?,?)`, slot, ref, "prog-"+ref, 1, "rcpt", now); err != nil {
		f.t.Fatal(err)
	}
}

func (f *admissionDBFixture) request(computerID, patch string) hostbuild.Request {
	return hostbuild.Request{
		ComputerID: computerID, OperationID: "op-" + computerID, BundleDigest: strings.Repeat("b", 64),
		BaseCommit: admitCommit, SourcePatchSHA256: patch, BaseImageManifestDigest: admitDeploy,
	}
}

func (f *admissionDBFixture) admit(req hostbuild.Request) (hostbuild.Classification, hostbuild.AdmitTx, error) {
	f.t.Helper()
	id, err := req.JobID()
	if err != nil {
		f.t.Fatal(err)
	}
	return f.admission.admit(context.Background(), req, id)
}

func (f *admissionDBFixture) mark(computerID, patch string) {
	f.t.Helper()
	if _, err := f.store.db.Exec(`INSERT INTO admitted_source_patches (computer_id, source_patch_sha256, admitted_event_digest, authority_kind, admitted_at) VALUES (?,?,?,?,?)`, computerID, patch, strings.Repeat("e", 64), "consensus", f.now); err != nil {
		f.t.Fatal(err)
	}
}

func (f *admissionDBFixture) startRow(jobID, owner, lane string, startedAt time.Time, state, reason string, builtAt *time.Time) {
	f.t.Helper()
	if _, err := f.store.db.Exec(`INSERT INTO host_build_starts (job_id, owner_id, computer_id, site_id, lane, started_at, state, ended_at, reason, built_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		jobID, owner, "computer-x", "", lane, startedAt, state, startedAt, reason, builtAt); err != nil {
		f.t.Fatal(err)
	}
}

func (f *admissionDBFixture) rows(where string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.store.db.QueryRow(`SELECT COUNT(*) FROM host_build_starts WHERE `+where, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func jobIDN(n int) string { return fmt.Sprintf("%064x", n) }

func TestHostBuildOwnerReadsTheRouteLedger(t *testing.T) {
	f := newAdmissionDBFixture(t)
	f.route("computer:" + admitOwner + ":primary")
	f.route("computer:owner-b:primary")
	// Malformed slots: too many parts, an empty owner, not a computer slot.
	f.route("computer:a:b:c")
	f.route("computer::primary")
	f.route("garbage")
	owner, err := f.admission.hostBuildOwner(context.Background(), f.store.db, computerIDForRouteSlot(admitOwner, "primary"))
	if err != nil || owner != admitOwner {
		t.Fatalf("owner = %q %v", owner, err)
	}
	if owner, err = f.admission.hostBuildOwner(context.Background(), f.store.db, computerIDForRouteSlot("owner-b", "primary")); err != nil || owner != "owner-b" {
		t.Fatalf("other owner = %q %v (a malformed slot must not fail the scan)", owner, err)
	}
	for _, id := range []string{"computer-" + strings.Repeat("0", 32), "computer-legacy-id", "", paperComputerID} {
		if owner, err := f.admission.hostBuildOwner(context.Background(), f.store.db, id); err != nil || owner != hostBuildUnknownOwner {
			t.Fatalf("%q = %q %v, want the unknown bucket", id, owner, err)
		}
	}
}

func TestHostBuildAdmitRefusesAPlatformComputerTerminally(t *testing.T) {
	f := newAdmissionDBFixture(t)
	_, tx, err := f.admit(f.request(paperComputerID, admitPatch))
	var refusal *hostbuild.RefusalError
	if !errors.As(err, &refusal) || refusal.Reason != hostbuild.ReasonPlatformComputer || refusal.Retry || tx != nil {
		t.Fatalf("platform computer = %v tx=%v", err, tx)
	}
	if f.rows(`1=1`) != 0 {
		t.Fatal("a refusal recorded a row")
	}
}

func TestHostBuildAdmitLane(t *testing.T) {
	f := newAdmissionDBFixture(t)
	computer := computerIDForRouteSlot(admitOwner, "primary")
	f.route("computer:" + admitOwner + ":primary")
	admit := func(req hostbuild.Request) hostbuild.Classification {
		t.Helper()
		class, tx, err := f.admit(req)
		if err != nil {
			t.Fatal(err)
		}
		tx.Rollback()
		return class
	}
	// A new patch is counted.
	class := admit(f.request(computer, admitPatch))
	if class.Lane != hostbuild.LaneCounted || class.OwnerID != admitOwner || !class.HomePlaced || class.SiteID != "" {
		t.Fatalf("new patch = %+v", class)
	}
	// An admitted patch onto the deployed base is mechanical.
	f.mark(computer, admitPatch)
	if class = admit(f.request(computer, admitPatch)); class.Lane != hostbuild.LaneMechanical {
		t.Fatalf("admitted patch on the deployed base = %+v", class)
	}
	// ... but not another patch, another computer's patch, or another base.
	if class = admit(f.request(computer, admitOtherPa)); class.Lane != hostbuild.LaneCounted {
		t.Fatalf("another patch = %+v", class)
	}
	f.mark("computer-someone-else", admitOtherPa)
	if class = admit(f.request(computer, admitOtherPa)); class.Lane != hostbuild.LaneCounted {
		t.Fatalf("another computer's admitted patch = %+v", class)
	}
	req := f.request(computer, admitPatch)
	req.BaseCommit = strings.Repeat("9", 40)
	if class = admit(req); class.Lane != hostbuild.LaneCounted {
		t.Fatalf("another base commit = %+v", class)
	}
	req = f.request(computer, admitPatch)
	req.BaseImageManifestDigest = strings.Repeat("8", 64)
	if class = admit(req); class.Lane != hostbuild.LaneCounted {
		t.Fatalf("another base image = %+v", class)
	}
	// An unreadable deployed base fails toward the bound.
	f.deployFail = true
	if class = admit(f.request(computer, admitPatch)); class.Lane != hostbuild.LaneCounted {
		t.Fatalf("unreadable deployed base = %+v", class)
	}
}

func TestHostBuildAdmitPlacement(t *testing.T) {
	f := newAdmissionDBFixture(t)
	ctx := context.Background()
	computer := "computer-placed"
	for _, site := range []string{admitSite} {
		if _, err := f.store.db.Exec(`INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES (?, 'platform-server', 'site', 'active', 1, now()) ON CONFLICT DO NOTHING`, site); err != nil {
			t.Fatal(err)
		}
	}
	admit := func() hostbuild.Classification {
		t.Helper()
		class, tx, err := f.admit(f.request(computer, admitPatch))
		if err != nil {
			t.Fatal(err)
		}
		tx.Rollback()
		return class
	}
	// No placement row: home.
	if class := admit(); !class.HomePlaced || class.SiteID != "" {
		t.Fatalf("no row = %+v", class)
	}
	if _, _, err := f.places.Ensure(ctx, computer, placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	if class := admit(); !class.HomePlaced || class.SiteID != "" {
		t.Fatalf("home = %+v", class)
	}
	p, err := f.places.Get(ctx, computer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.places.Move(ctx, computer, p.Epoch, admitSite, placement.StatePlaced, "", "test"); err != nil {
		t.Fatal(err)
	}
	if class := admit(); class.HomePlaced || class.SiteID != admitSite {
		t.Fatalf("on a site = %+v", class)
	}
}

func TestHostBuildAdmitCountsCountedStartsInARollingDay(t *testing.T) {
	f := newAdmissionDBFixture(t)
	computer := computerIDForRouteSlot(admitOwner, "primary")
	f.route("computer:" + admitOwner + ":primary")
	built := f.now.Add(-time.Hour)
	// 22 countable rows in the window...
	for i := 0; i < 22; i++ {
		f.startRow(jobIDN(i+1), admitOwner, hostbuild.LaneCounted, f.now.Add(-time.Duration(i+1)*time.Minute), "done", "", &built)
	}
	// ...and rows that do not count: older than a day, another owner's, the
	// mechanical lane's, and two that never reached a build.
	f.startRow(jobIDN(100), admitOwner, hostbuild.LaneCounted, f.now.Add(-25*time.Hour), "done", "", &built)
	f.startRow(jobIDN(101), "owner-b", hostbuild.LaneCounted, f.now.Add(-time.Minute), "done", "", &built)
	f.startRow(jobIDN(102), admitOwner, hostbuild.LaneMechanical, f.now.Add(-time.Minute), "done", "", &built)
	f.startRow(jobIDN(103), admitOwner, hostbuild.LaneCounted, f.now.Add(-time.Minute), "failed", hostbuild.ReasonNotAdmitted, nil)
	f.startRow(jobIDN(104), admitOwner, hostbuild.LaneCounted, f.now.Add(-time.Minute), "failed", hostbuild.ReasonInterruptedByRestart, nil)
	// An interrupted build that had started does count.
	f.startRow(jobIDN(105), admitOwner, hostbuild.LaneCounted, f.now.Add(-time.Minute), "failed", hostbuild.ReasonInterruptedByRestart, &built)
	// 23 counted so far: two more fit (24), the next is refused.
	for i := 0; i < 1; i++ {
		_, tx, err := f.admit(f.request(computer, admitPatch))
		if err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	req := f.request(computer, admitOtherPa)
	_, tx, err := f.admit(req)
	var refusal *hostbuild.RefusalError
	if !errors.As(err, &refusal) || refusal.Reason != hostbuild.ReasonOwnerBuildBudget || !refusal.Retry || tx != nil {
		t.Fatalf("25th counted start = %v tx=%v", err, tx)
	}
	// The refusal recorded nothing, and a mechanical start meets no bound.
	if n := f.rows(`owner_id=? AND job_id=?`, admitOwner, mustJobID(t, req)); n != 0 {
		t.Fatalf("a refusal recorded %d rows", n)
	}
	f.mark(computer, admitOtherPa)
	class, tx, err := f.admit(req)
	if err != nil || class.Lane != hostbuild.LaneMechanical {
		t.Fatalf("mechanical beside a full budget = %+v %v", class, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if n := f.rows(`lane='mechanical' AND job_id=?`, mustJobID(t, req)); n != 1 {
		t.Fatalf("a mechanical start left %d rows, want one (it is recorded too)", n)
	}
}

func TestHostBuildAdmitUnknownOwnersShareOneBucketAndOldRowsAreDeleted(t *testing.T) {
	f := newAdmissionDBFixture(t)
	built := f.now.Add(-time.Hour)
	for i := 0; i < 24; i++ {
		f.startRow(jobIDN(i+1), hostBuildUnknownOwner, hostbuild.LaneCounted, f.now.Add(-time.Minute), "done", "", &built)
	}
	f.startRow(jobIDN(200), "owner-b", hostbuild.LaneCounted, f.now.Add(-49*time.Hour), "done", "", &built)
	// Another computer with no owner: the same bucket, refused.
	_, _, err := f.admit(f.request("computer-legacy-one", admitPatch))
	var refusal *hostbuild.RefusalError
	if !errors.As(err, &refusal) || refusal.Reason != hostbuild.ReasonOwnerBuildBudget {
		t.Fatalf("unknown bucket = %v", err)
	}
	if n := f.rows(`job_id=?`, jobIDN(200)); n != 0 {
		t.Fatal("a row older than 48 hours was kept")
	}
}

func TestHostBuildAdmitRollbackRecordsNothingAndCommitRecordsTheStart(t *testing.T) {
	f := newAdmissionDBFixture(t)
	req := f.request("computer-legacy-two", admitPatch)
	_, tx, err := f.admit(req)
	if err != nil {
		t.Fatal(err)
	}
	tx.Rollback()
	if f.rows(`1=1`) != 0 {
		t.Fatal("a rolled-back admission left a row")
	}
	_, tx, err = f.admit(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var owner, lane, state string
	if err := f.store.db.QueryRow(`SELECT owner_id, lane, state FROM host_build_starts WHERE job_id=?`, mustJobID(t, req)).Scan(&owner, &lane, &state); err != nil {
		t.Fatal(err)
	}
	if owner != hostBuildUnknownOwner || lane != hostbuild.LaneCounted || state != "active" {
		t.Fatalf("row = %s %s %s", owner, lane, state)
	}
}

func TestHostBuildOnTerminalEndsTheRow(t *testing.T) {
	f := newAdmissionDBFixture(t)
	end := func(name string, job hostbuild.Job) (state, reason string, builtSet bool) {
		t.Helper()
		req := f.request("computer-"+name, admitPatch)
		_, tx, err := f.admit(req)
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		job.JobID = mustJobID(t, req)
		f.admission.onTerminal(job)
		var ended sql.NullTime
		var built sql.NullTime
		if err := f.store.db.QueryRow(`SELECT state, reason, ended_at, built_at FROM host_build_starts WHERE job_id=?`, job.JobID).Scan(&state, &reason, &ended, &built); err != nil {
			t.Fatal(err)
		}
		if !ended.Valid {
			t.Fatalf("%s: the row has no ended_at", name)
		}
		return state, reason, built.Valid
	}
	started := f.now.Add(-time.Minute)
	finished := f.now
	if state, reason, built := end("done", hostbuild.Job{State: hostbuild.StateDone, StartedAt: &started, FinishedAt: &finished}); state != "done" || reason != "" || !built {
		t.Fatalf("done = %s %q built=%v", state, reason, built)
	}
	if state, reason, built := end("failed", hostbuild.Job{State: hostbuild.StateFailed, Reason: hostbuild.ReasonBuildFailed, StartedAt: &started, FinishedAt: &finished}); state != "failed" || reason != hostbuild.ReasonBuildFailed || !built {
		t.Fatalf("failed = %s %q built=%v", state, reason, built)
	}
	if state, reason, built := end("starved", hostbuild.Job{State: hostbuild.StateFailed, Reason: hostbuild.ReasonNotAdmitted, FinishedAt: &finished}); state != "failed" || reason != hostbuild.ReasonNotAdmitted || built {
		t.Fatalf("not_admitted = %s %q built=%v (it never built)", state, reason, built)
	}
	// A job with no row (it never reached the hook) ends nothing and does not fail.
	f.admission.onTerminal(hostbuild.Job{JobID: jobIDN(999), State: hostbuild.StateFailed})
}

// A real Service with the real hook: two counted submits for one owner, run
// at once, admit exactly one; the database holds exactly one row.
func TestHostBuildAdmitConcurrentCountedSubmitsOfOneOwnerAdmitOne(t *testing.T) {
	f := newAdmissionDBFixture(t)
	dir := t.TempDir()
	const n = 8
	computers := make([]string, n)
	for i := range computers {
		desktop := fmt.Sprintf("desk%d", i)
		f.route("computer:" + admitOwner + ":" + desktop)
		computers[i] = computerIDForRouteSlot(admitOwner, desktop)
	}
	req0, manifestPath := hostBuildTestRequest(t, dir, computers[0])
	h := &Handler{service: &Service{artifactsRoot: filepath.Join(dir, "artifacts")}}
	gate := make(chan struct{})
	svc := newTestHostBuildService(t, h, dir, manifestPath, func(cfg *hostbuild.Config) {
		cfg.MaxQueue = n
		cfg.Admit = f.admission.admit
		cfg.OnTerminal = f.admission.onTerminal
		cfg.Build = func(ctx context.Context, r builder.Request) (*builder.ClosureResult, error) {
			<-gate
			return nil, errors.New("no nix here")
		}
	})
	f.admission.deployed = func() (string, string, error) { return req0.BaseImageManifestDigest, req0.BaseCommit, nil }
	ctx, cancel := context.WithCancel(context.Background())
	svc.Start(ctx)
	t.Cleanup(func() { close(gate); cancel(); svc.Wait() })

	var wg sync.WaitGroup
	results := make([]error, n)
	for i := range computers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r := req0
			r.ComputerID = computers[i]
			_, results[i] = svc.Submit(context.Background(), r)
		}(i)
	}
	wg.Wait()
	admitted := 0
	for i, err := range results {
		var refusal *hostbuild.RefusalError
		switch {
		case err == nil:
			admitted++
		case errors.As(err, &refusal) && refusal.Reason == hostbuild.ReasonOwnerBusy:
		default:
			t.Fatalf("submit %d: %v", i, err)
		}
	}
	if admitted != 1 {
		t.Fatalf("%d counted submits of one owner were admitted, want 1", admitted)
	}
	if rows := f.rows(`owner_id=?`, admitOwner); rows != 1 {
		t.Fatalf("%d rows for the owner, want 1 (a refusal counts nothing)", rows)
	}
}

// The route answers the admission's refusals: a bound is a 429 with its reason
// leading, a platform computer a terminal 400, an undecidable admission a 503
// with Retry-After, and the guest's retry of a 503 or 429 can still build.
func TestHostBuildRouteAnswersTheAdmissionsRefusals(t *testing.T) {
	dir := t.TempDir()
	req, manifestPath := hostBuildTestRequest(t, dir, "computer-a")
	var hook hostbuild.Admit
	h := &Handler{service: &Service{artifactsRoot: filepath.Join(dir, "artifacts")}, eventAuth: hostBuildAuth{computer: "computer-a"}}
	h.hostBuild = newTestHostBuildService(t, h, dir, manifestPath, func(cfg *hostbuild.Config) {
		cfg.Admit = func(ctx context.Context, r hostbuild.Request, id string) (hostbuild.Classification, hostbuild.AdmitTx, error) {
			return hook(ctx, r, id)
		}
	})
	post := func() *httptest.ResponseRecorder {
		body, _ := json.Marshal(req)
		r := httptest.NewRequest(http.MethodPost, hostbuild.Route, bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer computer-a")
		w := httptest.NewRecorder()
		h.HandleHostBuilds(w, r)
		return w
	}
	for _, tc := range []struct {
		name       string
		err        error
		status     int
		prefix     string
		retryAfter string
	}{
		{"budget", &hostbuild.RefusalError{Reason: hostbuild.ReasonOwnerBuildBudget, Detail: "24", Retry: true}, http.StatusTooManyRequests, hostbuild.ReasonOwnerBuildBudget, ""},
		{"platform", &hostbuild.RefusalError{Reason: hostbuild.ReasonPlatformComputer, Detail: "no"}, http.StatusBadRequest, hostbuild.ReasonPlatformComputer, ""},
		{"undecidable", errors.New("database is closed"), http.StatusServiceUnavailable, "host build admission unavailable", "1"},
	} {
		hook = func(context.Context, hostbuild.Request, string) (hostbuild.Classification, hostbuild.AdmitTx, error) {
			return hostbuild.Classification{}, nil, tc.err
		}
		w := post()
		var out struct{ Error string }
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if w.Code != tc.status || !strings.HasPrefix(out.Error, tc.prefix) || w.Header().Get("Retry-After") != tc.retryAfter {
			t.Fatalf("%s: %d %q Retry-After=%q", tc.name, w.Code, out.Error, w.Header().Get("Retry-After"))
		}
	}
}

// The relayed identity names the site of the call, and a relayed submit whose
// placement moved off that site before admission is refused under FOR SHARE.
func TestHostBuildAdmitRelayedCallIsThatSite(t *testing.T) {
	f := newAdmissionDBFixture(t)
	ctx := context.Background()
	for _, site := range []string{"site-r", "site-other"} {
		if _, err := f.store.db.Exec(`INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES (?, 'platform-server', 'site', 'active', 1, now()) ON CONFLICT DO NOTHING`, site); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := f.places.Ensure(ctx, "computer-relayed", placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	p, err := f.places.Get(ctx, "computer-relayed")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.places.Move(ctx, "computer-relayed", p.Epoch, "site-r", placement.StatePlaced, "", "test"); err != nil {
		t.Fatal(err)
	}
	relayedCtx := guestident.WithIdentity(ctx, guestident.Identity{Site: "site-r", Address: "10.200.0.2"})
	req := f.request("computer-relayed", admitPatch)
	id := mustJobID(t, req)
	class, tx, err := f.admission.admit(relayedCtx, req, id)
	if err != nil {
		t.Fatal(err)
	}
	tx.Rollback()
	if class.SiteID != "site-r" || class.HomePlaced {
		t.Fatalf("relayed = %+v", class)
	}
	// If the computer moved to site-other before admit takes FOR SHARE, site-r
	// is refused with SiteMismatchError (never admitted under a stale auth check).
	p2, err := f.places.Get(ctx, "computer-relayed")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.places.Move(ctx, "computer-relayed", p2.Epoch, "site-other", placement.StatePlaced, "", "test"); err != nil {
		t.Fatal(err)
	}
	var mismatch *placement.SiteMismatchError
	if _, _, err := f.admission.admit(relayedCtx, req, id); !errors.As(err, &mismatch) {
		t.Fatalf("moved off relayed site: err = %v, want SiteMismatchError", err)
	}
}

// Seat 1 finding #1: resubmitting the same deterministic jobID after a prior
// attempt ended (e.g. after the 24 h job-record prune within the 48 h row
// retention window, or after an ambiguous post-commit retry) must not collide
// on a job_id primary key, must keep the prior attempt's row intact for the
// 24 h budget, and onTerminal must update only the new active row.
func TestHostBuildAdmitAllowsResubmitOfSameJobIDAfterTerminalEnd(t *testing.T) {
	f := newAdmissionDBFixture(t)
	computer := computerIDForRouteSlot(admitOwner, "primary")
	f.route("computer:" + admitOwner + ":primary")
	req := f.request(computer, admitPatch)
	id := mustJobID(t, req)

	// First start commits and ends failed after starting a build.
	_, tx1, err := f.admission.admit(context.Background(), req, id)
	if err != nil {
		t.Fatalf("first admit: %v", err)
	}
	if err := tx1.Commit(); err != nil {
		t.Fatalf("first commit: %v", err)
	}
	started1 := f.now.Add(10 * time.Second)
	finished1 := f.now.Add(2 * time.Minute)
	f.admission.onTerminal(hostbuild.Job{
		JobID: id, State: hostbuild.StateFailed, Reason: hostbuild.ReasonBuildFailed,
		StartedAt: &started1, FinishedAt: &finished1,
	})

	// Resubmit the exact same jobID 25 minutes later (as after prune/eviction).
	f.now = f.now.Add(25 * time.Minute)
	_, tx2, err := f.admission.admit(context.Background(), req, id)
	if err != nil {
		t.Fatalf("resubmit of same jobID failed (PK collision?): %v", err)
	}
	if err := tx2.Commit(); err != nil {
		t.Fatalf("second commit: %v", err)
	}

	// End the second start as done; the first row must remain failed with its
	// original reason and built_at intact.
	started2 := f.now.Add(5 * time.Second)
	finished2 := f.now.Add(3 * time.Minute)
	f.admission.onTerminal(hostbuild.Job{
		JobID: id, State: hostbuild.StateDone, StartedAt: &started2, FinishedAt: &finished2,
	})
	rows, err := f.store.db.Query(`SELECT state, reason, built_at FROM host_build_starts WHERE job_id=? ORDER BY start_id`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type rec struct {
		state, reason string
		builtAt       sql.NullTime
	}
	var got []rec
	for rows.Next() {
		var r rec
		if err := rows.Scan(&r.state, &r.reason, &r.builtAt); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	if len(got) != 2 {
		t.Fatalf("got %d rows for resubmitted jobID, want 2: %+v", len(got), got)
	}
	if got[0].state != "failed" || got[0].reason != hostbuild.ReasonBuildFailed || !got[0].builtAt.Valid {
		t.Fatalf("first row mutated: %+v", got[0])
	}
	if got[1].state != "done" || got[1].reason != "" || !got[1].builtAt.Valid {
		t.Fatalf("second row unexpected: %+v", got[1])
	}
}

// Seat 1 finding #2: home identity is read from the sites table's home role,
// not hardcoded to DefaultHomeSiteID.
func TestHostBuildAdmitUsesSitesHomeRoleNotDefaultHomeSiteID(t *testing.T) {
	f := newAdmissionDBFixture(t)
	// Adopt a non-default home site ("node-x") in a fresh control store.
	if _, err := f.store.db.Exec(`DELETE FROM sites`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.db.Exec(`INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-x', 'server', 'edge,home,site', 'active', 1, now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.db.Exec(`INSERT INTO placements (computer_id, site_id, epoch, state, target_site_id, updated_at) VALUES ('comp-adopted-home', 'node-x', 1, 'placed', '', now())`); err != nil {
		t.Fatal(err)
	}
	class, tx, err := f.admit(f.request("comp-adopted-home", admitPatch))
	if err != nil {
		t.Fatalf("admit on adopted home: %v", err)
	}
	tx.Rollback()
	if !class.HomePlaced || class.SiteID != "" {
		t.Fatalf("adopted home = %+v, want HomePlaced=true SiteID=\"\"", class)
	}
}
