package agentcore

import (
	"encoding/json"

	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Host start on arrival (enforce flip 13.5, F6 S2a), RETIRED 2026-12-21.
//
// The Capture Desk cutover (Slice 3) stopped the host minting a management
// task per arrival: capture arrival now routes through the world machine's
// local-region router (capture_arrival.go, wm_capture.go) and wakes no
// management task. What is below is the record of how that path worked and the
// constants Delegate still shares; the minting code lives only in
// arrival_task_legacy_test.go, where fixtures use it to build the queued
// legacy tasks that SupersedeLegacyIntakeTasks and the task runtime still
// have to handle.
//
// Capture intake does not run in management's main session: that session's
// label set only grows, and a record carries its sending run's whole set, so
// a story opened from the main run would ask at publication for whatever
// management ever read. When a captures arrival is committed to management's
// inbox, the host mints the management task row and its opening Cast in the
// same CommitInboxRecords batch. The Cast is composed from the arrival alone:
//
//   - its objective is a constant, and no text a model wrote is on it;
//   - its provenance labels are labelsOfRecord of the arrival, never a run's;
//   - it is addressed to the task inbox with a non-system emitter, so the
//     store's wake predicate starts the task exactly as a Delegate Cast does.
//
// The arrival and the task are one atomic batch: there is no window between
// the record and the lease, and a replay finds the captures leased, mints
// nothing and conflicts on the command digest (announceCaptures reads that as
// "already announced"). Nothing runs at boot: a crash closes the open task
// with "interrupted by a restart" and the capture's crash budget spends one.
//
// Failure modes, written before the code (each has a test in
// arrival_task_test.go):
//
//	A1 the arrival commits and the task does not (or the reverse);
//	A2 a replay of the arrival mints a second task;
//	A3 a held arrival, or one with nothing free, mints a task;
//	A4 a disposed or leased capture is leased again, or a task exceeds
//	   MaxTaskCaptures;
//	A5 two records of one event open two tasks;
//	A6 any model-written text, or the labels of a run, reaches the Cast;
//	A7 management's main run is woken for an arrival that started a task;
//	A8 the minted task never starts (a system emitter does not wake);
//	A9 intake off (the owner's settings) still mints tasks;
//	A10 a store read failure loses the arrival (it falls back to the plain
//	    arrival, which wakes management as before).

// managementIntakeObjective is the constant objective of every intake task
// Cast, host-minted or delegated. It is a fixed string in code.
const managementIntakeObjective = "Open, feed or decline every capture these records name."

// intakeTaskCastBody is the Cast body of an intake task: the delegated
// record ids, the leased captures and their titles, all host-supplied.
func intakeTaskCastBody(records, captures, titles []string) string {
	body, _ := json.Marshal(map[string]any{"kind": yaegikernel.TaskKindIntake, "records": records, "captures": captures, "titles": titles})
	return string(body)
}
