package platform

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/hostbuild"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// The host build admission (station SD1 of
// docs/design/self-development-on-a-site-2026-12-09.md, section 5). Corpusd
// gives hostbuild.Service an Admit hook; the hostbuild package keeps no
// database. The hook runs inside Service.Submit, after the idempotency check,
// validation and the immediate refusals, under the service's admission lock,
// and in one transaction:
//
//   - refuses a platform computer (it does not self-develop, owner ruling
//     2026-11-06), a terminal refusal;
//   - finds the owner (home's route ledger: neither a guest nor a site writes
//     it) and the placement (home or a site);
//   - classifies the lane. A build is MECHANICAL when corpusd can show from its
//     own records that it rebuilds an already-admitted patch of this computer
//     onto the base home has deployed: platform updates (R14) meet no stranger
//     bound. Every other build is COUNTED;
//   - for a counted build, reads the owner's counted starts in the last 24
//     hours and refuses at 24;
//   - inserts this job's host_build_starts row, uncommitted. Submit commits
//     only after the job is stored, and rolls back on any later refusal, so a
//     refusal never spends quota and a retry is never counted twice.

const hostBuildUnknownOwner = "unknown"

// hostBuildCountedPerDay is the number of counted builds one owner may start
// in a rolling 24 hours: the room for new changes, each of which comes from an
// engineering run. A bound on what strangers can cause, not a limit on our own
// model calls. Mechanical starts do not count.
const (
	hostBuildCountedPerDay = 24
	hostBuildCountWindow   = 24 * time.Hour
	hostBuildRowKeep       = 48 * time.Hour
)

const hostBuildAdmissionDDL = `
CREATE TABLE IF NOT EXISTS admitted_source_patches (
  computer_id VARCHAR(128) NOT NULL,
  source_patch_sha256 CHAR(64) NOT NULL,
  admitted_event_digest CHAR(64) NOT NULL,
  authority_kind VARCHAR(32) NOT NULL,
  admitted_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (computer_id, source_patch_sha256)
);
CREATE TABLE IF NOT EXISTS host_build_starts (
  start_id BIGSERIAL PRIMARY KEY,
  job_id CHAR(64) NOT NULL,
  owner_id VARCHAR(255) NOT NULL,
  computer_id VARCHAR(128) NOT NULL,
  site_id VARCHAR(128) NOT NULL DEFAULT '',
  lane VARCHAR(16) NOT NULL,
  started_at TIMESTAMPTZ NOT NULL,
  state VARCHAR(16) NOT NULL,
  ended_at TIMESTAMPTZ NULL,
  reason VARCHAR(255) NOT NULL DEFAULT '',
  built_at TIMESTAMPTZ NULL
);
CREATE INDEX IF NOT EXISTS host_build_starts_job_idx ON host_build_starts (job_id);
CREATE INDEX IF NOT EXISTS host_build_starts_owner_idx ON host_build_starts (owner_id, started_at);
CREATE INDEX IF NOT EXISTS host_build_starts_started_idx ON host_build_starts (started_at);`

// The authority that admitted a patch, as admitted_source_patches records it.
// There is no owner-act writer: an external-owner acceptance is refused
// outright (owner_acts.go), so no new owner act is ever admitted.
const (
	admittedPatchByConsensus   = "consensus"
	admittedPatchByCleanRebase = "clean_rebase"
)

// markSourcePatchAdmitted records that corpusd admitted this computer's patch.
// It runs in the transaction that admits the effect_accepted, so a failed
// insert refuses the admission, and the insert is idempotent (a replay admits
// the same content).
func markSourcePatchAdmitted(ctx context.Context, tx *sql.Tx, computerID, patchSHA, eventDigest, authorityKind string, at time.Time) error {
	if strings.TrimSpace(patchSHA) == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO admitted_source_patches (computer_id, source_patch_sha256, admitted_event_digest, authority_kind, admitted_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT (computer_id, source_patch_sha256) DO NOTHING`,
		computerID, patchSHA, eventDigest, authorityKind, at.UTC())
	return err
}

// hostBuildAdmission is corpusd's side of hostbuild.Admit.
type hostBuildAdmission struct {
	db     *sql.DB
	places *placement.Store
	// deployed is home's deployed guest image: its manifest digest and the
	// commit it was built from (hostbuild.Service.DeployedBase).
	deployed func() (manifestDigest, buildCommit string, err error)
	now      func() time.Time
}

func newHostBuildAdmission(db *sql.DB, deployed func() (string, string, error)) *hostBuildAdmission {
	return &hostBuildAdmission{
		db:       db,
		places:   placement.NewControlStore(db),
		deployed: deployed,
		now:      func() time.Time { return time.Now().UTC() },
	}
}

type hostBuildAdmitTx struct{ tx *sql.Tx }

func (t hostBuildAdmitTx) Commit() error { return t.tx.Commit() }
func (t hostBuildAdmitTx) Rollback()     { _ = t.tx.Rollback() }

// admit is hostbuild.Admit. A returned transaction is open, with this job's
// row inserted; the caller commits or rolls it back.
func (a *hostBuildAdmission) admit(ctx context.Context, req hostbuild.Request, jobID string) (hostbuild.Classification, hostbuild.AdmitTx, error) {
	var none hostbuild.Classification
	// A platform computer does not self-develop (owner ruling 2026-11-06),
	// from corpusd's own tier file (an unreadable file refuses). A
	// correctness refusal, terminal: nothing it builds could be applied.
	if platform, err := platformComputer(req.ComputerID); platform || err != nil {
		return none, nil, &hostbuild.RefusalError{Reason: hostbuild.ReasonPlatformComputer, Detail: "a platform computer does not self-develop (owner ruling 2026-11-06); no host build is made for it"}
	}
	// Rows are deleted only when older than 48 hours, never by the job prune,
	// so the 24-hour window is exact. Outside the transaction, so a refusal
	// that rolls it back does not undo the pruning; a failure is harmless.
	if _, err := a.db.ExecContext(ctx, `DELETE FROM host_build_starts WHERE started_at < ?`, a.now().Add(-hostBuildRowKeep)); err != nil {
		log.Printf("host build admission: prune old rows: %v", err)
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return none, nil, err
	}
	done := false
	defer func() {
		if !done {
			_ = tx.Rollback()
		}
	}()

	owner, err := a.hostBuildOwner(ctx, tx, req.ComputerID)
	if err != nil {
		return none, nil, err
	}
	// The placement is read in this transaction, from the database the fence
	// reads, and held FOR SHARE until it ends, so the placer cannot move the
	// computer between this read and the commit. Re-check the relayed site
	// under FOR SHARE so a move between authorizeHostBuild and admit cannot
	// slip through. Home identity comes from the sites table's home role
	// (never a hardcoded site ID).
	site := ""
	p, found, err := readPlacement(ctx, tx, req.ComputerID, true)
	if err != nil {
		return none, nil, err
	}
	if !found {
		if err := requirePlacementForRelayed(ctx, req.ComputerID); err != nil {
			return none, nil, err
		}
	} else {
		if err := checkRelayedSite(ctx, p); err != nil {
			return none, nil, err
		}
		homeSite, err := a.places.HomeSite(ctx)
		if err != nil && !errors.Is(err, placement.ErrNoHome) {
			return none, nil, placement.Unavailable(err)
		}
		if err != nil || p.SiteID != homeSite {
			site = p.SiteID
		}
	}
	if id, ok := guestident.FromContext(ctx); ok && id.Relayed() {
		site = id.Site
	}
	class := hostbuild.Classification{Lane: hostbuild.LaneCounted, OwnerID: owner, SiteID: site, HomePlaced: site == ""}

	mechanical, err := a.mechanical(ctx, tx, req)
	if err != nil {
		return none, nil, err
	}
	now := a.now()
	if mechanical {
		class.Lane = hostbuild.LaneMechanical
	} else {
		var used int
		// Counted rows that built or tried to: every row except one that ended
		// not_admitted or interrupted before a build started (built_at null).
		err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM host_build_starts WHERE owner_id=? AND lane=? AND started_at > ? AND NOT (state='failed' AND built_at IS NULL AND reason IN (?, ?))`,
			owner, hostbuild.LaneCounted, now.Add(-hostBuildCountWindow), hostbuild.ReasonNotAdmitted, hostbuild.ReasonInterruptedByRestart).Scan(&used)
		if err != nil {
			return none, nil, err
		}
		if used >= hostBuildCountedPerDay {
			return none, nil, &hostbuild.RefusalError{Reason: hostbuild.ReasonOwnerBuildBudget, Retry: true,
				Detail: fmt.Sprintf("this owner has started %d counted host builds in the last 24 hours; the room for new changes is %d a day (a platform update of an applied change is not counted)", used, hostBuildCountedPerDay)}
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO host_build_starts (job_id, owner_id, computer_id, site_id, lane, started_at, state) VALUES (?, ?, ?, ?, ?, ?, 'active')`,
		jobID, owner, req.ComputerID, site, class.Lane, now); err != nil {
		return none, nil, err
	}
	done = true
	return class, hostBuildAdmitTx{tx: tx}, nil
}

// mechanical reports a request corpusd can show rebuilds an already-admitted
// patch of this computer onto the base home has deployed. An unreadable
// deployed base is not mechanical: it fails toward the bound.
func (a *hostBuildAdmission) mechanical(ctx context.Context, tx *sql.Tx, req hostbuild.Request) (bool, error) {
	digest, commit, err := a.deployed()
	if err != nil || digest == "" || req.BaseImageManifestDigest != digest || !strings.EqualFold(req.BaseCommit, commit) {
		return false, nil
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM admitted_source_patches WHERE computer_id=? AND source_patch_sha256=?`, req.ComputerID, req.SourcePatchSHA256).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// hostBuildOwner is the owner of a computer, from home's route ledger:
// computer_version_route_slots.route_slot_id is computer:<owner>:<desktop>,
// written only by routeledger.SQLLedger, which only home's vmctl constructs, so
// neither a guest nor a site can forge it. The computer id is made from the
// pair (computerIDForRouteSlot), so the scan compares the derived id. An
// unparseable slot is skipped and logged: tapeRoutedComputers fails the whole
// scan on one, which here would refuse every build on the host, and skipping can
// only put that slot's computer in the unknown bucket, the strictest one. No
// owner (a legacy id, or no slot) is the unknown bucket, shared by all such
// computers.
func (a *hostBuildAdmission) hostBuildOwner(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, computerID string) (string, error) {
	var reg sql.NullString
	if err := q.QueryRowContext(ctx, `SELECT to_regclass('public.computer_version_route_slots')::text`).Scan(&reg); err != nil {
		return "", err
	}
	if !reg.Valid {
		// corpusd started before vmctl created the ledger: nothing is routed.
		return hostBuildUnknownOwner, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT route_slot_id FROM computer_version_route_slots`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	owner := hostBuildUnknownOwner
	for rows.Next() {
		var slot string
		if err := rows.Scan(&slot); err != nil {
			return "", err
		}
		parts := strings.Split(slot, ":")
		if len(parts) != 3 || parts[0] != "computer" || strings.TrimSpace(parts[1]) == "" || strings.TrimSpace(parts[2]) == "" {
			log.Printf("host build admission: skipped unparseable route slot %q", slot)
			continue
		}
		if computerIDForRouteSlot(parts[1], parts[2]) == computerID {
			owner = parts[1]
		}
	}
	return owner, rows.Err()
}

// onTerminal ends the job's row (hostbuild.Config.OnTerminal): done or failed,
// with ended_at, the reason, and built_at when a build had started. A job with
// no row (one that never reached the hook, or whose commit failed) updates
// nothing. A failure is logged and never stops the service: the row's state is
// the record of a job's end, not the authority for "active" (the in-memory jobs
// are), and the boot pass closes any row left active.
func (a *hostBuildAdmission) onTerminal(job hostbuild.Job) {
	state := "failed"
	if job.State == hostbuild.StateDone {
		state = "done"
	}
	ended := a.now()
	if job.FinishedAt != nil {
		ended = job.FinishedAt.UTC()
	}
	var built any
	if job.StartedAt != nil {
		built = job.StartedAt.UTC()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := a.db.ExecContext(ctx, `UPDATE host_build_starts SET state=?, ended_at=?, reason=?, built_at=? WHERE job_id=? AND state='active'`,
		state, ended, truncateReason(job.Reason), built, job.JobID); err != nil {
		log.Printf("host build admission: end row for job %s: %v (the row reads active until the next restart closes it)", job.JobID, err)
	}
}

func truncateReason(reason string) string {
	if len(reason) > 255 {
		return reason[:255]
	}
	return reason
}

// closeActive ends every row still active. It runs once at boot, after the
// service has closed each job it found non-terminal (and called onTerminal for
// it): no job survives a restart, so a row that is still active belongs to a job
// whose record is gone or whose end was never recorded (R9 of the design: an
// onTerminal update that failed). It ends them as interrupted with built_at
// left as it was, so a row that never built counts toward nothing.
func (a *hostBuildAdmission) closeActive(ctx context.Context) error {
	_, err := a.db.ExecContext(ctx, `UPDATE host_build_starts SET state='failed', ended_at=?, reason=? WHERE state='active'`, a.now(), hostbuild.ReasonInterruptedByRestart)
	return err
}

// siteBaseMismatches is the manifest-mismatch counter (station SD1, section 1
// of the design): the site computers whose last host build was refused
// base_moved, that is, whose booted manifest digest home holds neither as its
// deployed image nor as a retained release. Every such build is refused, which
// SD2b treats as transient and holds with no notice; so a lasting mismatch
// (the two hosts' guest-image manifests are not byte-identical, or retention
// dropped a release a site booted) would be silently held. The counter is in
// memory and keyed by computer: a computer that is still refused is counted
// again by its next attempt, and one whose next build is not refused for it is
// cleared. A home computer's refusal is not a site's and is not counted.
type siteBaseMismatches struct {
	mu     sync.Mutex
	byComp map[string]siteBaseMismatch
}

type siteBaseMismatch struct {
	Site   string
	Base   string
	SeenAt time.Time
}

// siteBaseMismatchKeep drops a computer that has not tried again, so a moved
// or removed computer does not hold the count up forever.
const siteBaseMismatchKeep = 7 * 24 * time.Hour

func (m *siteBaseMismatches) observe(ctx context.Context, job hostbuild.Job) {
	id, ok := guestident.FromContext(ctx)
	if !ok || !id.Relayed() || job.ComputerID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if job.State == hostbuild.StateFailed && job.Reason == hostbuild.ReasonBaseMoved {
		if m.byComp == nil {
			m.byComp = map[string]siteBaseMismatch{}
		}
		if _, seen := m.byComp[job.ComputerID]; !seen {
			log.Printf("host build: site %s computer %s booted base %s, which home does not hold (%s); every build of it is refused until it boots a base home holds", id.Site, job.ComputerID, job.BaseImageManifestDigest, job.Detail)
		}
		m.byComp[job.ComputerID] = siteBaseMismatch{Site: id.Site, Base: job.BaseImageManifestDigest, SeenAt: time.Now().UTC()}
		return
	}
	delete(m.byComp, job.ComputerID)
}

func (m *siteBaseMismatches) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	cutoff := time.Now().UTC().Add(-siteBaseMismatchKeep)
	for id, entry := range m.byComp {
		if entry.SeenAt.Before(cutoff) {
			delete(m.byComp, id)
		}
	}
	return len(m.byComp)
}

// HostBuildHealth is corpusd's /health "host_build".
type HostBuildHealth struct {
	// SiteBaseUnheld counts site computers whose last build was refused
	// because home holds no image with their booted manifest digest.
	SiteBaseUnheld int `json:"site_base_unheld"`
}
