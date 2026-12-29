package store

// Run-memory retirement is a tape operation (L1 step 2 of
// docs/definitions/choir-lean-system-2026-10-30.md). run_memory_entries is
// 11.2 GB and 5.1M rows on the paper (2026-11-14). Every entry reached the
// working store from a ProjectionOpRunMemoryEntry on the sealed tape, so the
// tape holds it; this op takes a finished run's entries out of the working
// store only. Nothing on the tape is touched.
//
// What reads run memory after a run finishes (checked at each caller):
//   - LatestActorRunMemoryEntries (agentcore/run_memory.go carryActorConversation,
//     texture_lifecycle_api.go): a Texture run continuing the same document
//     carries the newest completed or passivated run's conversation that holds
//     entries (no other desk inherits a prior run since 2026-11-01). Only a
//     document custodian's agent (deskmanifest.IsDocumentInbox) is ever carried
//     from, and the source needs a run record. The invariant this job keeps
//     (docs/design/bounding-the-guest-store-2026-11-14.md, amended by K7 R1,
//     2026-12-08): the newest runMemoryKeepPerAgent completed or passivated
//     runs of every document custodian's agent keep their entries while they
//     finished less than runMemoryCarryMaxAge before the pass (7 days since
//     2026-12-22, 30 before; a run
//     whose record has no finished, updated or created time at all is not
//     judged old). An older slot is released by the ordinary rules, but only
//     if every older run of the agent that holds carry entries is released
//     with it or before it (keepCarrySourceSafe, written against the reader's
//     own candidates, carryCandidates): the reader falls through a run that
//     holds nothing to the next older one, so after any op the agent's carry
//     source is the same as before or none. An older run kept for any reason
//     (a passivated one, inside the window, mixed owners, no dated record,
//     not reached by the pass's bound) therefore pins the agent's newer
//     slots; a passivated run pins them indefinitely. Slots are ordered as
//     that reader orders them (FinishedAt, else UpdatedAt, else CreatedAt). A failed, cancelled or
//     record-less run takes no slot; a record that does not decode is kept.
//     No other agent's old run is read by anything.
//   - ListRunMemoryEntriesForAgent(rlm_inbox_cursor) (rlm_reduce.go:525): the
//     inbox cursor. Rows of that kind are never retired (KeepKinds).
//   - ListRunMemoryEntries(run) of a live or just-finished run (management,
//     Texture, engineering assignment, lifecycle SourceRunID resume): only a
//     run that is not terminal, or finished within the window, is read. The
//     late management report reads a producer run's memory only for a live
//     trajectory (lifecycle.go, inside !lateEvidenceOnly), where the producer
//     run must be pending, running or passivated
//     (persistentManagementRunStateAllowed, engineering_assignments.go:680);
//     none of those is ever retired, and a terminal producer run is refused or
//     read for no memory whatever retirement did
//     (TestManagementReportOutcomeDoesNotDependOnRetiredRunMemory).
//   - get_run_memory_entry by id (agentcore/tools_evidence.go:57): an entry
//     of a retired run answers not-found, a visible refusal.
//
// A run is retired only when it has not written an entry in
// runMemoryRetireWindow, is not one of the carry sources above, and either has
// a record that says it is terminal (completed, failed, cancelled; a
// passivated run can be re-warmed, a blocked one resumed) and finished more
// than the window ago, or has no record at all and its newest entry is older
// than runMemoryRetireNoRecordWindow (nothing can carry from, resume or name a
// run with no record, but absence is not proof of state, so the hold is
// longer). Dependency hold: retirement selection is live write-path authority
// (run records, carry slots and holder safety) and stays on the hot store; the
// verified archive applies recorded retirement ops for reads after the fact.
// The
// record is read by its owner-scoped id and, failing that, by its run id: a
// run the lifecycle writes lives under a computer-scoped id, which the
// owner-scoped read never finds (docs/problems/
// run-memory-retirement-keeps-nearly-everything-2026-11-14.md). The op names
// the runs explicitly, so replay removes exactly what the live apply removed.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

var (
	// runMemoryRetireWindow is how old a finished run's last entry must be.
	runMemoryRetireWindow = 7 * 24 * time.Hour
	// runMemoryKeepPerAgent is how many newest completed or passivated runs per
	// owner and document custodian agent keep their entries whatever their age.
	runMemoryKeepPerAgent = 2
	// runMemoryRetireNoRecordWindow is how old the newest entry of a run with no
	// record must be. It can be lowered once a census on the paper shows what
	// remains of the runs the old lookup could not see.
	runMemoryRetireNoRecordWindow = 30 * 24 * time.Hour
	// runMemoryRetireMaxOps times computerevent.RunMemoryRetireMaxRuns (100) is
	// the runs one pass names: 50 x 100 = 5,000. At runMemoryRetireRunsPerOp (10)
	// runs an op that is up to 500 ops, each at least 250 ms apart (rest of four
	// times the op's own time when longer), so a full pass takes at least two
	// minutes of rest and appends about 500 tape events.
	runMemoryRetireMaxOps = 50
	// runMemoryRetirePassBound, when positive, replaces the runs a pass names
	// (runMemoryRetireMaxOps times the runs an op may hold): a seam for tests of
	// a pass that stops early.
	runMemoryRetirePassBound = 0
	// runMemoryRetireScanFactor times the pass's bound is the most groups the
	// safety pass reads a record for beyond the first bound's worth (the pull of
	// older holders and the fill that replaces dropped slots): 20 x 5,000 is
	// 100,000 record reads a pass at most, against the paper's 121,538 runs; a
	// pass that exhausts it retires what it found.
	runMemoryRetireScanFactor = 20
	// runMemoryCarryMaxAge is how long after it finished a carry slot keeps its
	// entries: the newest runMemoryKeepPerAgent completed runs of a document
	// custodian's agent were kept whatever their age (2.1 million of the
	// paper's 4.39 million entries on 2026-12-07 were held by that rule alone),
	// then for 30 days, which still held 1,239,991 of 2,153,036 entries (58%)
	// for runs 7 to 30 days old on 2026-12-22
	// (docs/problems/paper-disk-growth-and-broken-wm-feedback-loops-2026-12-22.md).
	// A slot whose run finished this long before the pass or longer takes no
	// slot and is retired by the ordinary rules. At 7 days it equals
	// runMemoryRetireWindow, so no finished run is held for its age alone past
	// the window; what still holds an older run is keepCarrySourceSafe (an
	// older run of the same agent that stays, such as a passivated one). The
	// age is of the run's finish (runCarryFinishedAt), the carry order's own
	// key, never of its newest entry, so a retired slot is never above a kept
	// one in the carry order and the carry reader cannot fall through to an
	// older run than the one the cap retired: a dormant agent that wakes finds
	// no source and starts fresh. The judgment is made by the live pass; the
	// op it appends names the runs, so replay never judges age again.
	runMemoryCarryMaxAge = 7 * 24 * time.Hour
	// runMemoryRetireKeepKinds are the kinds that outlive their run.
	runMemoryRetireKeepKinds = []string{"rlm_inbox_cursor"}
)

// projectRunMemoryRetire applies a run-memory retire op in the batch
// transaction.
func projectRunMemoryRetire(ctx context.Context, tx *sql.Tx, body []byte) error {
	p, err := computerevent.DecodeRunMemoryRetire(body)
	if err != nil {
		return fmt.Errorf("%w: %v", computerevent.ErrProjectionBatchInvalid, err)
	}
	args := make([]any, 0, len(p.RunIDs)+len(p.KeepKinds))
	marks := make([]string, len(p.RunIDs))
	for i, id := range p.RunIDs {
		marks[i] = "?"
		args = append(args, id)
	}
	query := `DELETE FROM run_memory_entries WHERE loop_id IN (` + strings.Join(marks, ",") + `)`
	if len(p.KeepKinds) > 0 {
		kmarks := make([]string, len(p.KeepKinds))
		for i, k := range p.KeepKinds {
			kmarks[i] = "?"
			args = append(args, k)
		}
		query += ` AND kind NOT IN (` + strings.Join(kmarks, ",") + `)`
	}
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("run memory retire: delete: %w", err)
	}
	return nil
}

type runMemoryGroup struct {
	runID, ownerID, agentID string
	last                    time.Time
	retirable               int64
	// carry is the rows a carry can use (runMemoryCarryKinds).
	carry int64
	// mixedOwner is set when the run's document-agent rows name more than one owner.
	mixedOwner bool
	// entries is every row of the run, cursors included (census only).
	entries int64
}

// parseStoreTime reads a time that MAX(created_at) returns as a time.Time or
// as text in one of the layouts the driver writes.
func parseStoreTime(v any) (time.Time, bool) {
	switch x := v.(type) {
	case time.Time:
		return x.UTC(), true
	case string:
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05.999999999 -0700 MST", "2006-01-02 15:04:05.999999999", "2006-01-02T15:04:05.999999999"} {
			if t, err := time.Parse(layout, x); err == nil {
				return t.UTC(), true
			}
		}
	case []byte:
		return parseStoreTime(string(x))
	}
	return time.Time{}, false
}

// runMemoryRetireGroupQuery is the per-run summary the selection reads. It
// is served by idx_run_memory_entries_loop_retire alone: every column it
// names is in that index, so it never reads a row, whose created_at and kind
// sit after message_json (a table scan read the whole 3.8 GB table). COUNT(*)
// is the census's row count and is free in the same index. The body's size is
// not: length(message_json) is in the row, after which overflow pages hold a
// large body, so summing it would read the table; the census keeps rows only.
func runMemoryRetireGroupQuery() (string, []any) {
	marks := func(vals []string) string {
		m := make([]string, len(vals))
		for i := range vals {
			m[i] = "?"
		}
		return strings.Join(m, ",")
	}
	var args []any
	for _, k := range runMemoryRetireKeepKinds {
		args = append(args, k)
	}
	for _, k := range runMemoryCarryKinds {
		args = append(args, k)
	}
	// The document custodian's agent id and its owner are aggregated apart from
	// the plain MAX: a row of another agent (a worker's) can sort above
	// "texture:<doc>" and must not hide the run's document agent.
	prefix := deskmanifest.DocumentCustodianName() + ":"
	n := len([]rune(prefix))
	args = append(args, n, prefix, n, prefix, n, prefix)
	return `SELECT loop_id, MAX(owner_id), MAX(agent_id), MAX(created_at),
		SUM(CASE WHEN kind NOT IN (` + marks(runMemoryRetireKeepKinds) + `) THEN 1 ELSE 0 END), COUNT(*),
		SUM(CASE WHEN kind IN (` + marks(runMemoryCarryKinds) + `) THEN 1 ELSE 0 END),
		MAX(CASE WHEN substr(agent_id, 1, ?) = ? THEN agent_id END),
		MAX(CASE WHEN substr(agent_id, 1, ?) = ? THEN owner_id END),
		MIN(CASE WHEN substr(agent_id, 1, ?) = ? THEN owner_id END)
		FROM run_memory_entries GROUP BY loop_id`, args
}

// SelectRunMemoryRetirements returns the loop ids whose entries may leave the
// working store at now. It reads only (read pool); the caller appends the op.
func (s *Store) SelectRunMemoryRetirements(ctx context.Context, now time.Time) ([]string, error) {
	ids, _, err := s.selectRunMemory(ctx, now)
	return ids, err
}

// runMemoryPlan is the runs a pass retires, by why: runs whose record says they
// are finished, and runs with no record. groups holds each planned run's group,
// for the census to say what was applied.
type runMemoryPlan struct {
	recorded, noRecord []string
	groups             map[string]runMemoryGroup
	// computer is the computer of each recorded run's record, so the safety pass
	// can walk the reader's candidates for the right computer.
	computer map[string]string
	// chain is, for a document agent's candidate run, its place in the reader's
	// order counted from the oldest (1); absent for any other run.
	chain map[string]int
	// unknown is the loop ids of groups the selection could not read (a padded
	// loop id, an unreadable time): a chain run in it may hold carry entries, so
	// the safety pass counts it as a holder (the safe side).
	unknown map[string]bool
}

// selectRunMemory is the plan's runs sorted, with the census.
func (s *Store) selectRunMemory(ctx context.Context, now time.Time) ([]string, RunMemoryCensus, error) {
	plan, census, err := s.selectRunMemoryPlan(ctx, now)
	ids := append(append([]string(nil), plan.recorded...), plan.noRecord...)
	sort.Strings(ids)
	return ids, census, err
}

// runRecordMemo reads each carry candidate's record once per pass (the slot
// pre-pass and the main loop both need it). A record of any other run is read
// once and not kept: a pass holds at most the document agents' runs. Nothing is
// kept across passes: a run's state changes while a wake runs (a passivated run
// is reactivated, a run is cancelled) and a delete is irreversible, so every
// pass reads every record fresh. The cost of that is counted (record_reads) and
// measured on the paper's first wake.
type runRecordMemo struct {
	s *Store
	m map[string]runRecordResult
}

type runRecordResult struct {
	rec types.RunRecord
	err error
	// copiesDisagree is set when the run's live copies name more than one
	// computer or more than one agent.
	copiesDisagree bool
}

// get returns the run's record result; reads counts the lookups actually made.
func (m *runRecordMemo) get(ctx context.Context, g *runMemoryGroup, keep bool, reads *int64) runRecordResult {
	key := g.ownerID + "\x00" + g.runID
	if r, ok := m.m[key]; ok {
		return r
	}
	*reads++
	rec, disagree, err := m.s.runRecordCopiesForRetirement(ctx, g.ownerID, g.runID)
	r := runRecordResult{rec, err, disagree}
	if keep {
		m.m[key] = r
	}
	return r
}

// selectRunMemoryPlan is the selection and the census of the groups it
// considered: each group lands in exactly one disposition, named by the first
// rule that keeps it, in the order the rules apply. The census is finished on
// every return.
func (s *Store) selectRunMemoryPlan(ctx context.Context, now time.Time) (plan runMemoryPlan, census RunMemoryCensus, err error) {
	census = newRunMemoryCensus()
	plan.groups = map[string]runMemoryGroup{}
	plan.computer = map[string]string{}
	plan.unknown = map[string]bool{}
	defer func() { census.finish() }()
	db := s.ReadDB()
	if db == nil {
		return plan, census, nil
	}
	cutoff := now.Add(-runMemoryRetireWindow).UTC()
	query, args := runMemoryRetireGroupQuery()
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return plan, census, fmt.Errorf("run memory retire: group: %w", err)
	}
	var groups []runMemoryGroup
	for rows.Next() {
		var g runMemoryGroup
		var last any
		var docAgent, docOwner, docOwnerMin sql.NullString
		if err := rows.Scan(&g.runID, &g.ownerID, &g.agentID, &last, &g.retirable, &g.entries, &g.carry, &docAgent, &docOwner, &docOwnerMin); err != nil {
			_ = rows.Close()
			return plan, census, err
		}
		// A loop id the retire op would refuse (blank or padded) cannot be named
		// in one: skip it here, never trim it (the delete is by exact loop id).
		if g.runID == "" || g.runID != strings.TrimSpace(g.runID) {
			census.add("kept_loop_id_invalid", g)
			plan.unknown[strings.TrimSpace(g.runID)] = true
			continue
		}
		// A run with document custodian rows is that agent's, whatever other
		// agent or owner ids its other rows carry.
		if docAgent.Valid && docAgent.String != "" {
			g.agentID = docAgent.String
			if docOwner.Valid && docOwner.String != "" {
				g.ownerID = docOwner.String
				g.mixedOwner = docOwnerMin.Valid && docOwnerMin.String != docOwner.String
			}
		}
		t, ok := parseStoreTime(last)
		if !ok {
			census.add("kept_unreadable_time", g) // an unreadable time is never proof of age
			plan.unknown[g.runID] = true
			continue
		}
		g.last = t
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return plan, census, err
	}
	_ = rows.Close()

	memo := &runRecordMemo{s: s, m: map[string]runRecordResult{}}

	// The carry sources: each owner's document custodian agent on one computer
	// keeps its newest runMemoryKeepPerAgent completed or passivated runs that
	// hold something a carry uses, in the order LatestActorRunMemoryEntries takes
	// them (carryRunBefore, resolveRunCopies: the one rule, run_memory_carry.go).
	// A failed, cancelled, blocked, running or record-less run takes no slot, and
	// neither does a run with only cursors or receipts; a record that does not
	// decode is protected, and so is a run whose rows and record disagree about
	// its agent.
	type slot struct {
		runID string
		at    time.Time
	}
	agents := map[string]bool{}
	perAgent := map[string]int{}
	slots := map[string][]slot{}
	protected := map[string]bool{}
	for i := range groups {
		g := &groups[i]
		if g.agentID == "" {
			continue
		}
		agents[g.ownerID+"\x00"+g.agentID] = true
		perAgent[g.ownerID+"\x00"+g.agentID]++
		if !deskmanifest.IsDocumentInbox(g.agentID) || g.carry == 0 || g.mixedOwner {
			continue
		}
		if err := ctx.Err(); err != nil {
			return plan, census, err
		}
		r := memo.get(ctx, g, true, &census.RecordReads.SlotPrePass)
		switch {
		case r.err == nil:
			if r.rec.AgentID != g.agentID || r.copiesDisagree {
				protected[g.ownerID+"\x00"+g.runID] = true // fail closed
				continue
			}
			if carrySourceState(r.rec.State) {
				key := g.ownerID + "\x00" + r.rec.ComputerID + "\x00" + g.agentID
				slots[key] = append(slots[key], slot{g.runID, runCarryFinishedAt(r.rec)})
			}
		case errors.Is(r.err, errRunRecordUnreadable):
			protected[g.ownerID+"\x00"+g.runID] = true
		case errors.Is(r.err, ErrNotFound):
		default:
			return plan, census, r.err
		}
	}
	census.Agents = int64(len(agents))
	for _, n := range perAgent {
		if n <= runMemoryKeepPerAgent {
			census.AgentsWithOneOrTwoRuns++
		}
	}
	for key, list := range slots {
		sort.Slice(list, func(i, j int) bool {
			return carryRunBefore(list[i].at, list[i].runID, list[j].at, list[j].runID)
		})
		owner, _, _ := strings.Cut(key, "\x00")
		for i := 0; i < len(list) && i < runMemoryKeepPerAgent; i++ {
			// A slot at or past the cap is released here; whether the plan may
			// release it is decided after the selection, against the reader's own
			// candidates (keepCarrySourceSafe). A run whose record carries no
			// finished, updated or created time at all is not judged old:
			// absence of a date is not proof of age.
			if !list[i].at.IsZero() && now.Sub(list[i].at) >= runMemoryCarryMaxAge {
				continue
			}
			protected[owner+"\x00"+list[i].runID] = true
		}
	}
	for _, g := range groups {
		if !protected[g.ownerID+"\x00"+g.runID] {
			continue
		}
		age := now.Sub(g.last)
		switch {
		case age < runMemoryRetireWindow:
			census.CarrySources.Within7d.add(g)
		case age < runMemoryRetireNoRecordWindow:
			census.CarrySources.From7To30d.add(g)
		default:
			census.CarrySources.Over30d.add(g)
		}
	}

	maxRuns := runMemoryRetireMaxOps * computerevent.RunMemoryRetireMaxRuns
	if runMemoryRetirePassBound > 0 {
		maxRuns = runMemoryRetirePassBound
	}
	// consider is the rest of the rules for a group that passed the cheap ones:
	// the record read and the state and age rules. It plans the run or says why
	// not. The safety pass below calls it again for a group the bound did not
	// reach, when that group is an older run an agent's newer slots wait for.
	consider := func(g *runMemoryGroup) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		r := memo.get(ctx, g, false, &census.RecordReads.Selection)
		if r.err != nil {
			switch {
			case errors.Is(r.err, ErrNotFound):
				// No record under either id: nothing can carry from, resume or
				// name this run. Absence is not proof of state, so the hold is
				// longer than for a run whose record says it finished.
				if now.Sub(g.last) < runMemoryRetireNoRecordWindow {
					census.add("kept_no_run_record_in_hold", *g)
					return nil
				}
				census.add("retired_no_run_record", *g)
				plan.noRecord = append(plan.noRecord, g.runID)
				plan.groups[g.runID] = *g
			case errors.Is(r.err, errRunRecordUnreadable):
				census.add("kept_run_record_unreadable", *g) // an unreadable record is never proof of state
			default:
				return r.err
			}
			return nil
		}
		run := r.rec
		if r.copiesDisagree {
			// Live copies of the run name more than one computer or agent; the
			// reader reads one computer's by one agent, so which copy decides is
			// not known.
			census.add("kept_run_copies_disagree", *g)
			return nil
		}
		// The rows said this run is not a document agent's and the record says it
		// is (or the other way): the carry reads records, so keep the run.
		if deskmanifest.IsDocumentInbox(run.AgentID) != deskmanifest.IsDocumentInbox(g.agentID) {
			census.add("kept_run_agent_disagrees", *g)
			return nil
		}
		switch run.State {
		case types.RunCompleted, types.RunFailed, types.RunCancelled:
		case types.RunPassivated:
			census.add("kept_state_passivated", *g)
			return nil
		case types.RunBlocked:
			census.add("kept_state_blocked", *g)
			return nil
		default:
			census.add("kept_state_other:"+string(run.State), *g)
			return nil
		}
		finished := runCarryFinishedAt(run)
		if finished.IsZero() || !finished.Before(cutoff) {
			census.add("kept_finished_in_window", *g)
			return nil
		}
		census.add("retired", *g)
		plan.recorded = append(plan.recorded, g.runID)
		plan.groups[g.runID] = *g
		plan.computer[g.runID] = run.ComputerID
		return nil
	}
	unreached := map[string]*runMemoryGroup{}
	var unreachedOrder []*runMemoryGroup
	for i := range groups {
		g := &groups[i]
		switch {
		case g.retirable == 0:
			census.add("kept_only_cursor_entries", *g)
			continue
		case !g.last.Before(cutoff):
			census.add("kept_newest_entry_in_window", *g)
			continue
		case g.mixedOwner:
			// The record cannot be read under one owner and the delete is by loop id.
			census.add("kept_mixed_owner_rows", *g)
			continue
		case protected[g.ownerID+"\x00"+g.runID]:
			if now.Sub(g.last) < runMemoryRetireNoRecordWindow {
				census.add("kept_carry_source_7_30d", *g)
			} else {
				census.add("kept_carry_source_over_30d", *g)
			}
			continue
		}
		if len(plan.recorded)+len(plan.noRecord) >= maxRuns {
			census.add("not_reached_over_cap", *g)
			unreached[g.runID] = g
			unreachedOrder = append(unreachedOrder, g)
			continue
		}
		if err := consider(g); err != nil {
			return plan, census, err
		}
	}
	if err := s.keepCarrySourceSafe(ctx, &plan, &census, groups, unreached, unreachedOrder, consider, maxRuns); err != nil {
		return plan, census, err
	}
	plan.order()
	return plan, census, nil
}

// keepCarrySourceSafe makes every op of the plan, applied alone and in the order
// of plan.order, leave each document agent's carry source the same as before it,
// or none: never an older run (the reader falls through a run that holds nothing
// to the next older one). For each agent the walk is over the reader's own
// candidates (carryCandidates). A run that holds carry entries and sits among the
// newest runMemoryKeepPerAgent holders of the agent (the runs the cap may
// release) is released only if every older candidate that holds carry entries
// is released too; otherwise it stays, and its older companions go on. Older runs
// go first (plan.order), so a pass that stops or fails midway leaves each agent
// in a state this rule allows. An older run kept for any reason (passivated,
// inside the window, mixed-owner rows, no dated record, not reached by this pass's
// bound) blocks the newer slots: the check is on entries held, not on the reason.
//
// Replay is unaffected: the ops name run ids, the apply is a delete by loop id,
// and nothing here is read at apply. The entries other runs held at pass time
// decided which ids were named; the ops, in order, are the record of it.
func (s *Store) keepCarrySourceSafe(ctx context.Context, plan *runMemoryPlan, census *RunMemoryCensus, groups []runMemoryGroup,
	unreached map[string]*runMemoryGroup, order []*runMemoryGroup, consider func(*runMemoryGroup) error, pullBudget int) error {
	carry := map[string]int64{}
	for _, g := range groups {
		// Counted by loop id alone: a run whose rows name two owners holds
		// entries the reader may or may not list, so it counts as holding (the
		// safe side).
		carry[g.runID] = g.carry
	}
	type key struct{ owner, computer, agent string }
	chains := map[key][]types.RunRecord{}
	chainOf := func(k key) ([]types.RunRecord, error) {
		if c, ok := chains[k]; ok {
			return c, nil
		}
		c, err := s.carryCandidates(ctx, k.owner, k.computer, k.agent, "")
		if err != nil {
			return nil, err
		}
		chains[k] = c
		return c, nil
	}
	var unplan []string
	// What this guarantees, and what it does not. A newer slot waits for older
	// runs this pass has not planned. An older run only not reached by the bound
	// is read and planned now, oldest first, at most pullBudget runs that end up
	// planned. A slot the rule drops, or
	// a pulled run that is kept, does not count against the bound: the fill reads
	// further groups, in loop id order, until the pass holds its bound's worth of
	// runs that stay planned. The scan is capped (runMemoryRetireScanFactor): if
	// more groups than the cap sort ahead of the first retirable run, a pass
	// retires nothing until the pinned ones are fewer, which is the one remaining
	// way a pass can stall; below the cap a pass retires its bound whenever that
	// many safe runs exist. The true bound on a pass: its plan holds the first
	// bound's worth of planned runs (the main loop stops at the bound) plus the
	// groups taken here, each of which is checked against scanCap before it is
	// taken, so at most bound + 20 x bound runs; usually one to three times the
	// bound (the fill counts only runs that survive the drop, and a later pull can
	// release some dropped slots). A slot whose older holders do not all fit stays kept
	// this pass; the next pass pulls the next oldest.
	scanned := 0
	scanCap := runMemoryRetireScanFactor * pullBudget
	pulledPlanned := 0
	cursor := 0
	take := func(g *runMemoryGroup) error {
		delete(unreached, g.runID)
		census.remove("not_reached_over_cap", *g)
		scanned++
		return consider(g)
	}
	analyse := func() (keptCount int, needed []string, err error) {
		planned := map[string]bool{}
		for _, id := range plan.recorded {
			planned[id] = true
		}
		for _, id := range plan.noRecord {
			planned[id] = true
		}
		keys := map[key]bool{}
		for _, id := range plan.recorded {
			g := plan.groups[id]
			if g.agentID != "" && deskmanifest.IsDocumentInbox(g.agentID) {
				keys[key{g.ownerID, plan.computer[id], g.agentID}] = true
			}
		}
		ordered := make([]key, 0, len(keys))
		for k := range keys {
			ordered = append(ordered, k)
		}
		sort.Slice(ordered, func(i, j int) bool {
			a, b := ordered[i], ordered[j]
			return a.owner+"\x00"+a.computer+"\x00"+a.agent < b.owner+"\x00"+b.computer+"\x00"+b.agent
		})
		unplan = unplan[:0]
		for _, k := range ordered {
			if err := ctx.Err(); err != nil {
				return 0, nil, err
			}
			chain, err := chainOf(k)
			if err != nil {
				return 0, nil, err
			}
			var holders []string
			for _, rec := range chain {
				if carry[rec.RunID] > 0 || plan.unknown[rec.RunID] {
					holders = append(holders, rec.RunID)
				}
			}
			// From the oldest of the newest-N holders to the newest: a run stays
			// unless every older holder is planned.
			for i := min(len(holders), runMemoryKeepPerAgent) - 1; i >= 0; i-- {
				id := holders[i]
				if !planned[id] {
					continue
				}
				blocked := false
				for _, older := range holders[i+1:] {
					if !planned[older] {
						blocked = true
					}
				}
				if blocked {
					// The agent's oldest unreleased holders first: each pass
					// releases a suffix of the agent's history and the next
					// continues.
					for j := len(holders) - 1; j > i; j-- {
						if _, ok := unreached[holders[j]]; ok && !planned[holders[j]] {
							needed = append(needed, holders[j])
						}
					}
				}
				if blocked {
					planned[id] = false
					unplan = append(unplan, id)
				}
			}
		}
		kept := 0
		for _, ok := range planned {
			if ok {
				kept++
			}
		}
		return kept, needed, nil
	}
	// Loop: resolve what blocks newer slots (pull their older holders), then fill
	// the pass up to its bound with runs that stay planned. A slot the safety
	// rule drops does not count against the bound, and the pull spends its budget
	// only on runs that are then planned; the scan over further groups costs one
	// record read each and is capped at scanCap groups a pass.
	for round := 0; round < 100000; round++ {
		kept, needed, err := analyse()
		if err != nil {
			return err
		}
		progressed := false
		for _, id := range needed {
			if pulledPlanned >= pullBudget || scanned >= scanCap {
				break
			}
			g, ok := unreached[id]
			if !ok {
				continue
			}
			before := len(plan.recorded) + len(plan.noRecord)
			if err := take(g); err != nil {
				return err
			}
			if len(plan.recorded)+len(plan.noRecord) > before {
				pulledPlanned++
			}
			progressed = true
		}
		if !progressed && kept < pullBudget {
			room := pullBudget - kept
			for cursor < len(order) && room > 0 && scanned < scanCap {
				g := order[cursor]
				cursor++
				if _, ok := unreached[g.runID]; !ok {
					continue
				}
				before := len(plan.recorded) + len(plan.noRecord)
				if err := take(g); err != nil {
					return err
				}
				if len(plan.recorded)+len(plan.noRecord) > before {
					room--
				}
				progressed = true
			}
		}
		if !progressed {
			break
		}
	}
	// The loop's round cap is not an invariant: end on an analysis of the plan as
	// it stands, so no emitted plan is unanalysed whatever ended the loop.
	if _, _, err := analyse(); err != nil {
		return err
	}
	drop := map[string]bool{}
	for _, id := range unplan {
		drop[id] = true
		census.move("retired", "kept_carry_source_older_run_stays", plan.groups[id])
	}
	keep := func(ids []string) []string {
		out := ids[:0]
		for _, id := range ids {
			if !drop[id] {
				out = append(out, id)
			}
		}
		return out
	}
	plan.recorded = keep(plan.recorded)
	plan.noRecord = keep(plan.noRecord)
	plan.chain = map[string]int{}
	for k, chain := range chains {
		_ = k
		for i, rec := range chain {
			plan.chain[rec.RunID] = len(chain) - i // oldest = 1
		}
	}
	return nil
}

// order sorts the plan for emission: the runs of one document agent oldest first
// in the reader's order (so a newer slot goes only after the older runs it waits
// for), everything else by run id.
func (p *runMemoryPlan) order() {
	sortIDs := func(ids []string) {
		sort.SliceStable(ids, func(i, j int) bool {
			a, b := ids[i], ids[j]
			ca, cb := p.chain[a], p.chain[b]
			if (ca == 0) != (cb == 0) {
				return ca == 0
			}
			if ca == 0 {
				return a < b
			}
			ga, gb := p.groups[a], p.groups[b]
			ka := ga.ownerID + "\x00" + p.computer[a] + "\x00" + ga.agentID
			kb := gb.ownerID + "\x00" + p.computer[b] + "\x00" + gb.agentID
			if ka != kb {
				return ka < kb
			}
			return ca < cb
		})
	}
	sortIDs(p.recorded)
	sortIDs(p.noRecord)
}

// errRunRecordUnreadable is a run record that exists and does not decode.
var errRunRecordUnreadable = errors.New("run record unreadable")

// runRecordForRetirement is the run's record as the selection needs it, read
// through the read pool (never the single write connection): the owner-scoped
// id, and every copy the run id in the record's metadata (an indexed column)
// names, which finds the computer-scoped lifecycle records. Only the owner's
// live copies whose own run id matches count. When more than one exists
// resolveRunCopies picks (the carry reader picks the same way): a copy that is
// not terminal keeps the run, else the newest finish.
// A copy that does not decode makes the record unreadable.
func (s *Store) runRecordForRetirement(ctx context.Context, ownerID, runID string) (types.RunRecord, error) {
	rec, _, err := s.runRecordCopiesForRetirement(ctx, ownerID, runID)
	return rec, err
}

// runRecordCopiesForRetirement is runRecordForRetirement and whether the run's
// live copies name more than one computer or more than one agent (the reader
// reads by both, so which copy decides is not known).
func (s *Store) runRecordCopiesForRetirement(ctx context.Context, ownerID, runID string) (types.RunRecord, bool, error) {
	if hook := runRecordLookupHook; hook != nil {
		if err := hook(ownerID, runID); err != nil {
			return types.RunRecord{}, false, err
		}
	}
	graph := s.ogReadStore
	if graph == nil {
		graph = s.ogStore
	}
	if graph == nil {
		return types.RunRecord{}, false, fmt.Errorf("store: object graph not initialized")
	}
	var copies []objectgraph.Object
	if id, err := objectgraph.BuildCanonicalID(ogKindRun, ownerID, objectgraph.StableSuffixFromKey(runID)); err == nil {
		obj, err := graph.GetObject(ctx, id)
		switch {
		case err == nil:
			copies = append(copies, obj)
		case !errors.Is(err, objectgraph.ErrNotFound):
			// A read that failed (context, I/O) says nothing about the record.
			return types.RunRecord{}, false, err
		}
	}
	// A run id has a few copies at most: one page, and a second only when the
	// first was full (the usual run costs one read, not two).
	after := ""
	for {
		page, err := graph.ListObjectsByMetadataPage(ctx, string(ogKindRun), "$.run_id", runID, after, ogMetadataPageSize)
		if err != nil {
			return types.RunRecord{}, false, err
		}
		copies = append(copies, page...)
		if len(page) < ogMetadataPageSize {
			break
		}
		if page[len(page)-1].CanonicalID <= after {
			return types.RunRecord{}, false, fmt.Errorf("run record lookup: metadata page did not advance")
		}
		after = page[len(page)-1].CanonicalID
	}
	seen := map[string]bool{}
	var best types.RunRecord
	found, disagree := false, false
	computer, agent := "", ""
	for _, obj := range copies {
		if seen[obj.CanonicalID] {
			continue
		}
		seen[obj.CanonicalID] = true
		if obj.Tombstone || obj.OwnerID != ownerID {
			continue
		}
		var r types.RunRecord
		if err := ogDecode(obj, &r); err != nil {
			return types.RunRecord{}, false, fmt.Errorf("%w: %v", errRunRecordUnreadable, err)
		}
		if r.RunID != runID {
			continue
		}
		if found && (r.ComputerID != computer || r.AgentID != agent) {
			disagree = true
		}
		computer, agent = r.ComputerID, r.AgentID
		best, found = resolveRunCopies(best, found, r), true
	}
	if !found {
		return types.RunRecord{}, false, ErrNotFound
	}
	return best, disagree, nil
}

// runMemoryRetireRunsPerOp is the runs one op names when this store writes
// it (at most computerevent.RunMemoryRetireMaxRuns): one op is one
// transaction under the event lock, and a run of the paper's can hold
// thousands of entries.
var runMemoryRetireRunsPerOp = 10

// runMemoryReclaimEveryOps is how many committed run-memory retire ops
// between bounded interim incremental_vacuum calls. A single pass can take
// hours on a large backlog and a deploy can interrupt it, so waiting for the
// wake's final reclaim would pin freed pages inside state.db indefinitely.
var runMemoryReclaimEveryOps = 25

// runMemoryInterimVacuumMaxPages bounds the pages one interim reclaim (or a
// reclaim between backlog passes) returns, about 256 MiB at 4 KiB pages. The
// per-chunk pause keeps writer latency smooth; the next interim call returns
// more if the freelist still holds pages.
var runMemoryInterimVacuumMaxPages = 65536

// reclaimRunMemoryInterim runs one bounded incremental reclaim and logs what
// it returned. It never starts or waits when ctx is already done, so a
// cancelled shutdown exits promptly instead of sitting in vacuum pacing.
func (s *Store) reclaimRunMemoryInterim(ctx context.Context) {
	if s == nil || ctx.Err() != nil {
		return
	}
	freed, err := s.reclaimFreePagesBounded(ctx, runMemoryInterimVacuumMaxPages)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("store: incremental vacuum (interim): after %d pages: %v", freed, err)
		}
		return
	}
	if freed > 0 {
		log.Printf("store: incremental vacuum (interim): %d pages returned", freed)
	}
}

const (
	runMemoryRetireReason         = "run memory retirement: finished runs older than the window"
	runMemoryRetireNoRecordReason = "run memory retirement: runs with no run record, newest entry older than the no-record hold"
)

// RetireRunMemory appends the retire ops for the runs the selection names,
// runMemoryRetireRunsPerOp to an op, each op with the reason its runs are
// retired. It returns the ops appended. An unbound store retires nothing.
func (s *Store) RetireRunMemory(ctx context.Context, now time.Time) (int, error) {
	if s == nil || s.projectionTape == nil {
		return 0, nil
	}
	started := time.Now().UTC()
	plan, census, err := s.selectRunMemoryPlan(ctx, now)
	if err != nil {
		s.recordRunMemoryCensus(census, started)
		return 0, err
	}
	// The census is of what this pass applied: runs it planned and did not reach
	// (an append failed, the context ended) are moved out of "retired" before it
	// is recorded, so the wake's totals count applied runs only.
	applied := map[string]bool{}
	defer func() {
		for _, id := range plan.recorded {
			if !applied[id] {
				census.unretire("retired", plan.groups[id])
			}
		}
		for _, id := range plan.noRecord {
			if !applied[id] {
				census.unretire("retired_no_run_record", plan.groups[id])
			}
		}
		s.recordRunMemoryCensus(census, started)
	}()
	appended := 0
	appendRuns := func(ids []string, reason string) error {
		for start := 0; start < len(ids); start += runMemoryRetireRunsPerOp {
			chunk := ids[start:min(start+runMemoryRetireRunsPerOp, len(ids))]
			body, err := marshalJSON(computerevent.RunMemoryRetireProjection{
				RunIDs: chunk, KeepKinds: runMemoryRetireKeepKinds, Reason: reason,
			})
			if err != nil {
				return err
			}
			// The floor first, durably: an older binary does not know the op.
			if err := s.ensureProjectionBatchTrimFloor(); err != nil {
				return err
			}
			opStart := time.Now()
			if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpRunMemoryRetire, Body: body}}); err != nil {
				return err
			}
			appended++
			for _, id := range chunk {
				applied[id] = true
			}
			// Return freed pages during the pass, not only after the wake:
			// a deploy can interrupt a long backlog before it finishes.
			if ctx.Err() == nil && runMemoryReclaimEveryOps > 0 && appended%runMemoryReclaimEveryOps == 0 {
				s.reclaimRunMemoryInterim(ctx)
			}
			// The same duty-cycle bound as the telemetry ops (telemetry_retire.go).
			rest := max(telemetryRetireChunkPause, time.Duration(telemetryRetireRest*float64(time.Since(opStart))))
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(rest):
			}
		}
		return nil
	}
	if err := appendRuns(plan.recorded, runMemoryRetireReason); err != nil {
		return appended, err
	}
	if err := appendRuns(plan.noRecord, runMemoryRetireNoRecordReason); err != nil {
		return appended, err
	}
	if appended > 0 {
		log.Printf("store: run memory retirement: %d runs in %d ops", len(plan.recorded)+len(plan.noRecord), appended)
	}
	return appended, nil
}

// runMemoryCatchUpGap is the rest between back-to-back passes of a backlog.
// Each pass already rests after every op (a duty cycle of one in five at
// most); the gap lets a pass's group read and the desks' work through.
var runMemoryCatchUpGap = time.Minute

// runMemoryWakeMaxPasses bounds the passes of one wake. The paper's backlog is
// 107,711 runs, 22 passes of 5,000; 32 passes is 160,000 runs, half as many
// again, and what is left waits for the next day's wake.
var runMemoryWakeMaxPasses = 32

// RetireRunMemoryBacklog runs passes until one leaves no run over the per-pass
// cap, retires nothing, ready says no, or the wake has run
// runMemoryWakeMaxPasses, resting gap between them. A backlog the size of the
// paper's drains in one wake, not one pass a day. now is the start; a pass that
// runs long judges age by that start, which only keeps more. It returns the ops
// and passes done. The census keeps the wake's first pass and its totals.
func (s *Store) RetireRunMemoryBacklog(ctx context.Context, now time.Time, gap time.Duration, ready func() bool) (ops, passes int, err error) {
	if s == nil {
		return 0, 0, nil
	}
	s.runMemoryCensus.beginWake()
	wakeStarted := time.Now()
	defer func() {
		s.runMemoryCensus.endWake()
		// One census in the log per wake: the last pass's, and the wake's totals
		// (a catch-up of 22 passes would log 300 lines otherwise).
		c := s.RunMemoryRetirementCensus()
		c.logLines()
		if c.Wake != nil {
			for _, d := range c.Wake.Retired {
				log.Printf("store: run memory census: wake of %d passes: %s: %d runs, %d entries", c.Wake.Passes, d.Disposition, d.Runs, d.Entries)
			}
			log.Printf("store: run memory census: wake of %d passes took %s; record reads: %d in the slot pre-pass, %d in the selection",
				c.Wake.Passes, time.Since(wakeStarted).Round(time.Millisecond), c.Wake.RecordReads.SlotPrePass, c.Wake.RecordReads.Selection)
		}
	}()
	for {
		n, err := s.RetireRunMemory(ctx, now)
		passes++
		ops += n
		if err != nil {
			// A partial pass that freed pages still returns them; never enter
			// vacuum pacing when the context is already cancelled.
			if ctx.Err() == nil {
				s.reclaimRunMemoryInterim(ctx)
			}
			return ops, passes, err
		}
		// Return the pass's freed pages between passes, not only at the end
		// of a backlog that may run for hours across a deploy.
		if ctx.Err() == nil && n > 0 {
			s.reclaimRunMemoryInterim(ctx)
		}
		if n == 0 || s.runMemoryOverCap() == 0 || passes >= runMemoryWakeMaxPasses {
			return ops, passes, nil
		}
		if ready != nil && !ready() {
			return ops, passes, nil
		}
		select {
		case <-ctx.Done():
			return ops, passes, ctx.Err()
		case <-time.After(gap):
		}
	}
}

// runMemoryOverCap is the runs the last pass left unreached because of the cap.
func (s *Store) runMemoryOverCap() int64 {
	for _, d := range s.RunMemoryRetirementCensus().Dispositions {
		if d.Disposition == "not_reached_over_cap" {
			return d.Runs
		}
	}
	return 0
}

// runRecordLookupHook, when set, is consulted at the start of every record
// lookup; an error it returns is the lookup's error (a seam for the test that a
// read error aborts the pass, in the slot pre-pass and in the selection).
var runRecordLookupHook func(ownerID, runID string) error
