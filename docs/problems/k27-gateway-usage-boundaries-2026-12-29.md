# A contiguous gateway journal can omit whole calls

At 84479a0d60 gateway.attemptJournal.write advances sequence before append
and logs write or sync failures. Dropping a complete trailing call or an
entire process leaves an internally consistent prefix. At 39704e2c38
newsroomfreeze.UsageRecord has integer totals and AccountUsage rejects
attempt zero. Direct conversion would lose unknowns and local refusals.

Test the hypothesis that independent inclusive writer bounds, confirmed
write health and a closed computer/time scope suffice to detect structural
loss in synthetic input. Require failures for absent bounds, missing writers,
lost tails, gaps, repeats, torn or ambiguous JSON, invalid lifecycles, mixed
scope, conflicting guest evidence and impossible usage. Never emit partial
results, raw identifiers, arbitrary labels or inferred zeros.

Remaining error includes dishonest or incomplete bounds, missing guest
evidence, source truth, editorial attribution and all production coverage.
A window cutting a call must fail. No live exporter is authorized here.

At a6edccdaab the producer also records relay outcomes, circuit and quota
refusals and protected desk identifiers. The original verifier's fixed
vocabulary and raw desk fixture disagree with that contract. Check the
producer's route and usage source together, including failed Jev responses.

At 75f4a7df62 a request can finish before the diagnostic file exists.
The earlier round trip failed on that race. Require the independent close
acknowledgement and matching opening and closing records, including clean
drain, before deriving a nonempty writer interval.

Public health and operator evidence serve different callers. The writer
snapshot introduced in 9ca4d75203 publishes workload counters, identity
and timing to anonymous health readers. Regression requirement: a blocked
writer with known losses must keep that evidence in its operator snapshot
while GET /health omits the entire writer object. No budget, credential,
drain or dispatch semantics should change.

### Combined release review

Helium reviewed 4c813631ee through bc46088390 as a single candidate.
The review supports retaining epoch 129. The guest changes reject incomplete
results and add a drain hook without changing credentials, isolation or
egress. Host accounting includes reported failed usage under the existing
cap. This assessment depends on a6edccdaab protecting diagnostic names
and bc46088390 removing anonymous writer details. Do not ship the
intermediate commits alone. Production drain evidence remains outstanding.

### Registry drift in attempt labels

Landing Gates in CI 52624535722 found four copied desk names in attempt.go.
The static list predates the front desk and beat role. Check every built-in
system and role name against the manifest. Never promote installed app names
or arbitrary request labels to public vocabulary. This is a red gateway
accounting change. No new authority or exceptions. Revert to undo it.

### Whole-writer verification, scoped results

The sequence belongs to a process. The result belongs to one computer.
Filtering input rows before validation loses sequence continuity. Requiring
every row to belong to one computer rejects interleaved calls. Starting at
an arbitrary nonzero sequence also accepts an omitted prefix. Test whole
writer bounds from one, dropped foreign rows, changed call scope, other
computers sharing run labels and complete calls outside the time window.
Keep cross-window target calls unexportable until their accounting rule is
defined. Validate all lifecycles and only join guest references in scope.
Red offline evidence change. The trusted caller still supplies access,
writer inventory and drain proof. No grants or switches. Revert to undo.

Receipt time is admission or dispatch, never estimated completion.
Distinguish a retry starting outside the requested interval from a slow
response to an in-window dispatch. Check a shared journal with a failed
or omitted prior writer. There is no safe basis for ignoring that writer
inside Export. A production intake still needs independently delimited
closed writer segments, retention and rotation with accountable gaps.
This prevents claiming production coverage from a synthetic window.
