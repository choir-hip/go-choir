package servicecontract

import "testing"

// Failure list for I0.14 (written before the table): a row of the plan's table
// answered differently; a state the table does not name (no row matches); a
// success while liveness is unknown; a success at or below the stop floor
// other than the idempotent stop; a boot that does not raise the boot epoch; a
// start success on a `starting` record; the idempotent repeat on anything but
// running+up+same boot+same digest; a restart that leaves a floor; a stop that
// leaves none.

// base inputs: a record in phase p, liveness l, floor below E, same-epoch
// record, a later boot, matching replaces, different digest.
func inp(phase, live string, mut func(*SMInput)) SMInput {
	i := SMInput{Phase: phase, Live: live, BootHigher: true, ReplacesMatches: true, BootMatches: true, SameDigest: true}
	if mut != nil {
		mut(&i)
	}
	return i
}

type smCase struct {
	why    string
	op     string
	in     SMInput
	code   string
	effect string
}

// The plan's tables, row by row, written from the document and not from
// StateMachine.
func TestStateMachineAgainstThePlanTable(t *testing.T) {
	r := func(i *SMInput) { i.Restart = true }
	r0 := func(i *SMInput) {}
	cases := []smCase{
		// a boot in flight outranks everything, for all three operations
		{"in flight, start", SMStart, inp(PhaseStarting, LiveDown, func(i *SMInput) { i.InFlight = true; i.FloorAtOrAbove = true }), CodeStarting, ""},
		{"in flight, restart", SMRestart, inp(PhaseStarting, LiveDown, func(i *SMInput) { i.InFlight = true }), CodeStarting, ""},
		{"in flight, stop", SMStop, inp(PhaseStarting, LiveDown, func(i *SMInput) { i.InFlight = true }), CodeStarting, ""},
		// service_start
		{"F>=E, none", SMStart, inp(PhaseNone, LiveDown, func(i *SMInput) { i.FloorAtOrAbove = true }), CodeBelowStopFloor, ""},
		{"F>=E, running up", SMStart, inp(PhaseRunning, LiveUp, func(i *SMInput) { i.FloorAtOrAbove = true; i.SameBoot = true }), CodeBelowStopFloor, ""},
		{"F>=E beats unknown", SMStart, inp(PhaseRunning, LiveUnknown, func(i *SMInput) { i.FloorAtOrAbove = true }), CodeBelowStopFloor, ""},
		{"none down first boot", SMStart, inp(PhaseNone, LiveDown, r0), "", EffBootFirst},
		{"none up", SMStart, inp(PhaseNone, LiveUp, r0), CodeNotProvenDown, ""},
		{"none untracked", SMStart, inp(PhaseNone, LiveUntracked, r0), CodeNotProvenDown, ""},
		{"none down r=true", SMStart, inp(PhaseNone, LiveDown, r), CodeNothingToRestart, ""},
		{"starting untracked", SMStart, inp(PhaseStarting, LiveUntracked, r0), CodeStarting, ""},
		{"starting unknown", SMStart, inp(PhaseStarting, LiveUnknown, r0), CodeStarting, ""},
		{"starting down r=false", SMStart, inp(PhaseStarting, LiveDown, r0), CodeRestartRequired, ""},
		{"starting down r=true ok", SMStart, inp(PhaseStarting, LiveDown, r), "", EffBoot},
		{"running up repeat", SMStart, inp(PhaseRunning, LiveUp, func(i *SMInput) { i.SameBoot = true; i.BootHigher = false }), "", EffNone},
		{"running up other digest", SMStart, inp(PhaseRunning, LiveUp, func(i *SMInput) { i.SameBoot = true; i.BootHigher = false; i.SameDigest = false }), CodeLaunchDigestMismatch, ""},
		{"running up other boot", SMStart, inp(PhaseRunning, LiveUp, r0), CodeAlreadyRunning, ""},
		{"running up r=true", SMStart, inp(PhaseRunning, LiveUp, r), CodeAlreadyRunning, ""},
		{"running down r=false", SMStart, inp(PhaseRunning, LiveDown, r0), CodeRestartRequired, ""},
		{"running down r=true ok", SMStart, inp(PhaseRunning, LiveDown, r), "", EffBoot},
		{"stopped down r=false", SMStart, inp(PhaseStopped, LiveDown, r0), CodeRestartRequired, ""},
		{"stopped down r=true ok", SMStart, inp(PhaseStopped, LiveDown, r), "", EffBoot},
		{"new epoch, down, higher boot", SMStart, inp(PhaseStopped, LiveDown, func(i *SMInput) { i.NewerEpoch = true }), "", EffBoot},
		{"new epoch, running record, down", SMStart, inp(PhaseRunning, LiveDown, func(i *SMInput) { i.NewerEpoch = true }), "", EffBoot},
		{"r=true, p not the record's boot", SMStart, inp(PhaseRunning, LiveDown, func(i *SMInput) { i.Restart = true; i.ReplacesMatches = false }), CodeNothingToRestart, ""},
		{"r=true, p not the record's boot, stopped", SMStart, inp(PhaseStopped, LiveDown, func(i *SMInput) { i.Restart = true; i.ReplacesMatches = false }), CodeNothingToRestart, ""},
		{"restart boot not higher", SMStart, inp(PhaseRunning, LiveDown, func(i *SMInput) { i.Restart = true; i.BootHigher = false }), CodeBootEpochHeld, ""},
		{"new epoch boot not higher", SMStart, inp(PhaseStopped, LiveDown, func(i *SMInput) { i.NewerEpoch = true; i.BootHigher = false }), CodeBootEpochHeld, ""},
		{"unknown, none", SMStart, inp(PhaseNone, LiveUnknown, r0), CodeNotProvenDown, ""},
		{"unknown, running", SMStart, inp(PhaseRunning, LiveUnknown, r0), CodeNotProvenDown, ""},
		{"running up, newer epoch, same boot and digest", SMStart, inp(PhaseRunning, LiveUp, func(i *SMInput) { i.NewerEpoch = true; i.SameBoot = true; i.BootHigher = false }), CodeAlreadyRunning, ""},
		{"running up, newer epoch, other digest", SMStart, inp(PhaseRunning, LiveUp, func(i *SMInput) { i.NewerEpoch = true; i.SameBoot = true; i.BootHigher = false; i.SameDigest = false }), CodeAlreadyRunning, ""},
		{"restart start at a newer epoch than the record", SMStart, inp(PhaseRunning, LiveDown, func(i *SMInput) { i.NewerEpoch = true; i.Restart = true }), CodeNothingToRestart, ""},
		// service_stop
		{"stop up", SMStop, inp(PhaseRunning, LiveUp, nil), "", EffStopFloor},
		{"stop untracked", SMStop, inp(PhaseNone, LiveUntracked, nil), "", EffStopFloor},
		{"stop up, floor already", SMStop, inp(PhaseRunning, LiveUp, func(i *SMInput) { i.FloorAtOrAbove = true }), "", EffStopFloor},
		{"stop down, F>=E idempotent", SMStop, inp(PhaseStopped, LiveDown, func(i *SMInput) { i.FloorAtOrAbove = true }), "", EffNone},
		{"stop none down", SMStop, inp(PhaseNone, LiveDown, nil), "", EffFloorOnly},
		{"stop down F<E", SMStop, inp(PhaseRunning, LiveDown, nil), "", EffRecordStoppedFlr},
		{"stop starting down F<E", SMStop, inp(PhaseStarting, LiveDown, nil), "", EffRecordStoppedFlr},
		{"stop unknown", SMStop, inp(PhaseRunning, LiveUnknown, nil), CodeNotProvenDown, ""},
		{"stop unknown, F>=E", SMStop, inp(PhaseRunning, LiveUnknown, func(i *SMInput) { i.FloorAtOrAbove = true }), CodeNotProvenDown, ""},
		// service_restart
		{"restart F>=E", SMRestart, inp(PhaseRunning, LiveUp, func(i *SMInput) { i.FloorAtOrAbove = true }), CodeBelowStopFloor, ""},
		{"restart none", SMRestart, inp(PhaseNone, LiveDown, nil), CodeNothingToRestart, ""},
		{"restart none unknown", SMRestart, inp(PhaseNone, LiveUnknown, nil), CodeNothingToRestart, ""},
		{"restart running up b", SMRestart, inp(PhaseRunning, LiveUp, nil), "", EffStopNoFloor},
		{"restart starting untracked b", SMRestart, inp(PhaseStarting, LiveUntracked, nil), "", EffStopNoFloor},
		{"restart running up other boot", SMRestart, inp(PhaseRunning, LiveUp, func(i *SMInput) { i.BootMatches = false }), CodeStaleEpoch, ""},
		{"restart running down", SMRestart, inp(PhaseRunning, LiveDown, nil), "", EffRecordEpoch},
		{"restart starting down (F8 recovery)", SMRestart, inp(PhaseStarting, LiveDown, nil), "", EffRecordEpoch},
		{"restart stopped down", SMRestart, inp(PhaseStopped, LiveDown, nil), "", EffRecordEpoch},
		{"restart stopped untracked b: the reap, no floor", SMRestart, inp(PhaseStopped, LiveUntracked, nil), "", EffStopNoFloor},
		{"restart stopped up b: the reap, no floor", SMRestart, inp(PhaseStopped, LiveUp, nil), "", EffStopNoFloor},
		{"restart stopped untracked other boot", SMRestart, inp(PhaseStopped, LiveUntracked, func(i *SMInput) { i.BootMatches = false }), CodeNotProvenDown, ""},
		{"restart unknown", SMRestart, inp(PhaseRunning, LiveUnknown, nil), CodeNotProvenDown, ""},
	}
	for _, c := range cases {
		got := Decide(c.op, c.in)
		if got.Code != c.code || got.Effect != c.effect || got.Row < 0 {
			t.Errorf("%s: %s %+v = {%q %q row %d}, want {%q %q}", c.why, c.op, c.in, got.Code, got.Effect, got.Row, c.code, c.effect)
		}
	}
}

func allInputs(f func(SMInput)) {
	bools := []bool{false, true}
	for _, ph := range []string{PhaseNone, PhaseStarting, PhaseRunning, PhaseStopped} {
		for _, lv := range []string{LiveUp, LiveUntracked, LiveDown, LiveUnknown} {
			for _, a := range bools {
				for _, b := range bools {
					for _, c := range bools {
						for _, d := range bools {
							for _, e := range bools {
								for _, g := range bools {
									for _, h := range bools {
										for _, k := range bools {
											for _, fl := range bools {
												f(SMInput{InFlight: fl, Phase: ph, Live: lv, FloorAtOrAbove: a, NewerEpoch: b, Restart: c, ReplacesMatches: d, BootHigher: e, SameBoot: g, SameDigest: h, BootMatches: k})
											}
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}
}

// Over the whole input space (4*4*2^8 inputs per operation): the table names
// every state, and the safety properties hold.
func TestStateMachineProperties(t *testing.T) {
	known := map[string]bool{"": true}
	for _, r := range RefusalTable {
		known[r.Code] = true
	}
	for _, op := range []string{SMStart, SMStop, SMRestart} {
		op := op
		allInputs(func(i SMInput) {
			d := Decide(op, i)
			if d.Row < 0 {
				t.Fatalf("%s %+v: no row matches", op, i)
			}
			if !known[d.Code] {
				t.Fatalf("%s %+v: unknown code %q", op, i, d.Code)
			}
			ok := d.Code == ""
			if ok == (d.Effect == "") {
				t.Fatalf("%s %+v: success needs an effect and a refusal none (%+v)", op, i, d)
			}
			if i.InFlight && (ok || d.Code != CodeStarting) {
				t.Fatalf("%s %+v: a boot in flight must answer starting without effect, got %+v", op, i, d)
			}
			if i.Live == LiveUnknown && ok {
				t.Fatalf("%s %+v: success on unknown liveness", op, i)
			}
			if i.FloorAtOrAbove && ok && !(op == SMStop && (d.Effect == EffNone || d.Effect == EffStopFloor)) {
				t.Fatalf("%s %+v: success at or below the floor: %+v", op, i, d)
			}
			if i.Phase == PhaseStarting && op == SMStart && ok && !i.FloorAtOrAbove && (i.Live != LiveDown || !i.Restart) && !i.NewerEpoch {
				t.Fatalf("%s %+v: a starting record answered success without a recovery restart", op, i)
			}
			if op == SMStart && ok && d.Effect == EffNone && !(i.Phase == PhaseRunning && i.Live == LiveUp && i.SameBoot && i.SameDigest && !i.Restart) {
				t.Fatalf("%s %+v: an idempotent success outside running+up+same boot+same digest", op, i)
			}
			if op == SMStart && ok && (d.Effect == EffBoot || d.Effect == EffBootFirst) && !i.BootHigher && i.Phase != PhaseNone {
				t.Fatalf("%s %+v: a boot that does not raise the boot epoch", op, i)
			}
			if op == SMStart && ok && (d.Effect == EffBoot || d.Effect == EffBootFirst) && i.Live != LiveDown {
				t.Fatalf("%s %+v: a boot with a live process", op, i)
			}
			if op == SMStart && ok && i.Restart && !i.ReplacesMatches {
				t.Fatalf("%s %+v: a restart start that does not replace the record's boot", op, i)
			}
			if op == SMRestart && ok && d.Effect != EffStopNoFloor && d.Effect != EffRecordEpoch {
				t.Fatalf("a restart success must write the record's epoch or stop without a floor: %+v", d)
			}
			if op == SMRestart && ok && d.Effect == EffStopFloor {
				t.Fatalf("restart must leave no floor: %+v", d)
			}
			if op == SMStop && ok && d.Effect == EffStopNoFloor {
				t.Fatalf("stop must leave a floor: %+v", d)
			}
			if op == SMRestart && ok && i.Phase == PhaseNone {
				t.Fatalf("restart of nothing succeeded: %+v", i)
			}
		})
	}
}

func TestStateMachineRowsAreWellFormed(t *testing.T) {
	for n, r := range StateMachine {
		if r.Op != SMStart && r.Op != SMStop && r.Op != SMRestart {
			t.Errorf("row %d: op %q", n, r.Op)
		}
		if r.Why == "" {
			t.Errorf("row %d has no plan wording", n)
		}
		if (r.Answer == "") == (r.Effect == "") {
			t.Errorf("row %d (%s): needs exactly one of answer and effect", n, r.Why)
		}
		if r.Answer != "" && StatusOf(r.Answer) == 500 {
			t.Errorf("row %d: answer %q is not a typed code", n, r.Answer)
		}
		for _, p := range r.Phases {
			if p != PhaseNone && p != PhaseStarting && p != PhaseRunning && p != PhaseStopped {
				t.Errorf("row %d: phase %q", n, p)
			}
		}
	}
	// Every I0.3 code the state machine owns appears in some row.
	used := map[string]bool{}
	for _, r := range StateMachine {
		used[r.Answer] = true
	}
	for _, c := range []string{CodeBelowStopFloor, CodeNotProvenDown, CodeNothingToRestart, CodeStarting, CodeRestartRequired,
		CodeLaunchDigestMismatch, CodeAlreadyRunning, CodeBootEpochHeld, CodeStaleEpoch} {
		if !used[c] {
			t.Errorf("no state-machine row produces %s", c)
		}
	}
}
