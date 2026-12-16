# Proposal: close the host-deploy rollback gap (2026-12-05)

Standing: undecided | kind: wanted | settled-by: the owner choosing a design, or a landing that builds one

Companion to `docs/problems/a-failed-host-deploy-is-never-rolled-back-2026-12-05.md` (read it first for the evidence). Marks: "code" is read from the lane tree (`.github/scripts/node-b-ci-deploy` unless another path is given), "log" from run 47134944583, "inferred" is mine. Nothing here was built, run or changed.

## 1. The deploy's stages, in order

| # | Stage | Where | Detects | On failure | Rolls back? |
|---|---|---|---|---|---|
| 0 | Stale-target guard | `ci.yml:1631` (code) | target commit is behind or diverged from the live commit | skips the deploy, job succeeds | not applicable, nothing changed |
| 1 | Gate: commit on main, guest-security epoch trailers | `scripts/node-b-ci-gate`; log shows "guest-security-epoch: PASS" | missing or unreviewed security-effect trailer, commit not on main | refuses before the program runs | not applicable |
| 2 | Disk preflight | `:248-257` | free space under the floor (log: `min_required_kib=52428800` on 12-03 after the bridge change) | stops, nothing changed | not applicable |
| 3 | Nix build of closure, frontend, services | `:323` | build failure | exit with record | not applicable, nothing activated |
| 4 | System switch (`nix-env --set`, `switch-to-configuration`) | `:335-360` | switch exit status; one retry after a logind check | exit with record; a half-applied switch is left as is | no. After the retry fails it exits (`:353-356`) |
| 5 | Frontend install | `:365-393` | bundle lacks `index.html` | exit | no. Moves current to `frontend-previous` (`:376-379`) |
| 6 | Service pointer install | `:405-463` | package lacks its executable | exit | no. Moves current to `<service>-previous` (`:417-420`) |
| 7 | Service restart and activation | `:464-497` | `systemctl restart` exit status | `set -e` exit | no |
| 8 | Operator accounts, settle | `:499-543` | corpusd not active after restart | exit | no |
| 9 | vmctl restart and health wait | `:563-576` | vmctl health not ready in 180 s | diagnostics, exit | no |
| 10 | **Refresh active computers** (Ring-Expedite post, then one refresh per computer, one at a time) | `:618-903` | per computer: refresh refused, guest does not answer, served commit not the target; vmctl may defer a busy one | a failed refresh ends only its own subshell (`:799-803`), the loop goes on (`:842-848`), the script exits non-zero after all are tried and dumps diagnostics (`:853-856`); deferred computers are retried by vmctl every minute | **no** (the ring walk in vmctl returns a bad guest release on its own, see below) |
| 11 | Host smoke: ports 8081 to 8087, build identity of each service, proxy and vmctl status | `:905-995` | a host service not answering or on the wrong commit | exit | no. Not reached on 12-03 |
| 12 | Frontend asset graph | `:997-1045` | served asset missing or lacking the commit | exit | no |
| 13 | Receipt, previous-receipt copy, platform release manifest | `:1150-1183` | the manifest step has `|| true` | the receipt is written only here; `deploy_completed=true` at `:1185` | not applicable |
| exit | EXIT trap `record_incomplete_deploy` | `:24-56` | any non-zero exit before `:1185` | writes an "incomplete" record naming the manual way back (`:44`) | **records only** |

Outside the deploy job: vmctl's ring walk (`internal/vmctl/ring_walk.go`) samples computers from vmctl's own retry loop, not from the deploy. It breaches on a boot-failed record (`:976`), an appender wedge (`:120`), three readiness strikes after five minutes (`:118-119`), and under expedite watches ten minutes (`:848`). Its rollback (`:1084`) pins and returns the guest release only.

## 2. Answer to question 2: what automatic rollback covers

Covered: the guest release only, by the ring walk in vmctl, and only for computers the walk watches (R0 and the enrolled rings). The rollback pins every computer to the last good guest release and enrols a planned, marker-backed return refresh for each computer already on the target (code, `ring_walk.go:1084-1130`; stepReturn at `:1134` "cannot loop"). State and tape are not touched.

Not covered: the system generation, host services, the frontend, and everything the deploy program does (stages 4 to 12). The end of coverage is not a deliberate exclusion of this stage: it is the host half of slice S6, which `docs/design/progressive-delivery-2026-10-26.md:578,646` named and sequenced last, and `docs/problems/ring-rollback-host-deploy-has-none-2026-11-10.md` recorded as absent and "a separate mission". No commit I found built it. `docs/system-map.md:178` states the truth; CLAUDE.md:197 and `docs/operating-contract-rationale.md:424` state the opposite for the whole deploy. I could not run `git log` here (the shell's git shim fails), so "no commit built it" rests on grep of the current tree, not on history.

## 3. What the run saw at the refresh, in its own words

Log, attempt 1 (15:29 UTC): `Refresh failed for candidate-fleet-... : 409`, response `computer recovery blocked (guest_startup_failed): autoputer: reconstruct computer event authority: computer event appender: replay receipt sequence 757013: receipt: kind field count mismatch`. Then the paper's computer: `Deferred ... guest did not answer the planned-restart request ... context deadline exceeded`, then `Deploy service diagnostics: active computer refresh or identity verification failed`, `Recorded incomplete deployment evidence`, `Process completed with exit code 1`.

Log, attempt 2 (15:32 UTC): the proof computer's refresh answered the same refusal (sequence 197402); the paper's computer was refreshed next and did not answer; its health probe `curl: (28) Operation timed out after 5001 milliseconds`.

Did a health guard see that computers could not append or boot? The refusal text was printed twice and nothing read it. No guard existed that could act on it: stage 11 tests host services and was never reached; the ring walk watches guest releases and its rollback would have returned the guest to the same old release that refused the receipts (inferred, the old guests report build 14066c053 in the log).

The guards that would have had to exist, each testable:
1. A host-contract proof: what the new corpusd returns for an append, checked by the oldest live guest verifier. Before the switch this is a test or a staged run; after the switch it is a live probe.
2. A refusal reader: any refresh answer whose `outcome` is `failed` with `guest_startup_failed` or `kind field count mismatch` stops the deploy at once and says why, instead of trying the next computer.

## 4. Why a rollback after the refresh step is unsafe, and what it would have to do

Read from `docs/computer-ontology.md:112-136,165-180` (code/doc) and CLAUDE.md "Restarts":
- The tape is forward-only. Each computer's events are appended to the host and finalised after the host receipt verifies; a restore addresses an event head and restores the release pointer plus guest-local state. It never rewrites the tape. A receipt already written under the new host stays on the tape after any rollback. On 12-03 that is exactly what stranded three computers: no older guest can read them (earlier record).
- A computer already refreshed has restarted on the new guest release. To undo that, vmctl needs a planned return refresh per computer, with a marker the guest writes at vmctl's request (system-map: the guest writes it, not the host). The marker is consumed at the next boot. A computer that crashed or was refused has no marker, so its open work is closed as "interrupted by a restart" and the rollback cannot resume it. A busy computer defers the return; a computer in a self-development apply or with a live capsule refuses it.
- Host and guest ride one contract. After a refresh, a guest on the new release may expect a new host behaviour (a skew refusal exists); rolling the host back under it can break that guest, and rolling the guest back under a new host can too. The order matters: guests first, then host, with each step proved.
- A rollback target can be gone. The previous system generation is only as durable as the host's garbage collection; Node B was under its deploy floor that day (`docs/problems/node-b-disk-below-the-deploy-floor-2026-12-03.md`), the pressure that deletes old generations. Guest releases are kept four deep (design, `progressive-delivery-2026-10-26.md:117`; code not read). The `-previous` service and frontend directories are one deep and a re-run of the same deploy overwrites them (problem record, evidence).
- A rollback can loop: a failing probe after the rollback, a retry of the same commit, or a deploy that re-applies the new release on the next push. The ring walk avoids this by evaluating nothing while returning (`stepReturn`, `ring_walk.go:1131-1134`) and by refusing the same release id after a rollback (record of 2026-11-10); a host rollback needs the same two rules.

What a rollback at that stage would have to do for each already-refreshed computer: return it to the previous guest release by a planned refresh (or leave it where it is if it never booted), keep its tape as it is, report which computers hold a tape the previous guest cannot read, and mark them blocked rather than "restored". Only then restore the host's system generation, service pointers and frontend. On 12-03 that would have changed nothing for the three computers already written to; it would only have stopped further appends from producing the same receipt.

## 5. Candidate designs, smallest first

### Design A: stop at the first refusal and keep the way back (no new actions on the host)

What it changes: (1) in the refresh loop, a `failed` outcome ends the loop (`break`), so a refusal on one computer does not go on to the next, and the paper's computer is not asked to restart after a proof computer has failed. (2) The pointer installs keep `-previous` when the current pointer already holds the target (`:376-379`, `:417-420`), so a re-run does not overwrite the way back. (3) The incomplete record gains the refusal text and the list of computers refreshed and not. (4) CLAUDE.md line 197 and the rationale line are corrected to say what is true: automatic rollback covers the guest release.
On 2026-12-03: attempt 1 would have stopped after the first refusal (it did, in effect, but went on to the paper), attempt 2 would not have refreshed the paper after the proof computer failed. It would not have repaired anything and would not have avoided the first damage (written at the host switch, before any refresh). A human would have had a clean `-previous` to roll back by hand.
New failure it could cause: a refusal that is really a busy or slow computer (`failed` versus `deferred` must be told apart) stops a deploy that would have completed; the stop is then a correctness refusal, not a switch, but must be tested.
Class: orange for the script's failure path (it changes deploy routing only on failure, so a reviewer could call it red; I would take red if the loop change goes beyond `break`); green for the contract text.

### Design B: a canary probe after host activation and before any refresh, with one bounded host rollback

What it changes: after stage 9 (vmctl healthy) and before stage 10, the program asks vmctl to make one append through the new host for a canary computer, and checks the receipt with the guest's own verifier (the same code a guest runs). Pass: go on. Fail: roll back the host: `nix-env --rollback` on the system profile and `switch-to-configuration switch`, restore `frontend-previous` and each `<service>-previous` pointer (kept by Design A), restart the services, check vmctl health, and exit non-zero with a record saying "rolled back" and why. No guest has been refreshed yet, so no guest return is needed. One attempt, never repeated in the same run; a second failure records and stops.
Which computer is the canary: this is the question the brief asked. A canary in the deploy does not exist today (read: no deploy step picks a computer to try first). The nearest things are (a) the ring walk's R0, the proof computer (d@e, `ring_walk.go:45`), which the refresh step refreshes in the same loop, not first and not as a gate; on 12-03 attempt 1's list started with another computer and the proof computer appears only in attempt 2 (log); (b) ring R1 for test-class computers (`ring_walk.go:60-62`; `TestComputerIDs`, `warmness_policy.go:37-40`), whether a live test-account computer runs on staging I did not determine; (c) the "canary" divergence status in vmctl, which is a pin that stops refresh (`pre-2026-12-16 archive `problems/owner-computer-pinned-as-canary-2026-10-13.md` (in git history)`), not a deploy canary. Use the test account's computer, never the paper, d@e or an owner computer: a probe that fails writes the bad receipt to the canary's own forward-only tape, so the canary is harmed by design. A dedicated disposable test computer is the only honest choice; one probe append on a computer that exists for this is the price.
On 2026-12-03: the probe would have run at about 15:28, after corpusd restarted at 15:24:07. By then two of the three bad receipts were already written (15:24:08 and 15:24:22, per the earlier record), so the rollback would have fired on a clean test computer's first append and restored the old corpusd. It would have prevented the third (15:29:51) and any later append by others, and it would have stopped the refresh from running into blocked computers. The first two computers' tapes would have stayed unreadable to old guests. The deploy time between switch and probe (257 s of service activation on attempt 1, log) is the window in which running computers append through the new host; the design shortens, not removes, that exposure.
New failures it could cause: the canary is down or not warm, so the probe fails for a reason that is not the release, and the host is rolled back for nothing; a probe that passes because the canary's tape was written under a placement the real computers do not have (the very hole on 12-03, where fixtures had no placement row); the rollback target missing (see section 4), which must refuse, not half switch; a rollback loop if a later push re-applies the same release (rules: one attempt per release id, and the stale-target guard already skips a target behind live); a host rollback that strands a computer already refreshed onto a new guest release, which this design avoids by running the probe before any refresh and refusing to roll back once any computer has been refreshed.
Class: red. It touches deploy routing, and a host rollback is an irreversible-looking act in production: conjecture delta, protected surfaces (deploy routing, vmctl), evidence class, rollback (revert), heresy delta; two review seats (a silent defect here would be a deploy that rolls back on every run, or never).

### Design C: prove the host contract before activation, then B

What it changes: B plus a pre-switch stage: build the new corpusd, run it as a throwaway instance against a scratch database on a scratch port, drive an append with a placement row at epochs 1, 2 and 3, and verify each receipt with the oldest guest verifier among the live guests (named from vmctl's release list, so "oldest live" is read, not assumed). Fail: stop before the switch, nothing to roll back. The existing test of the guest verifier over host output with a placement row (reported in the earlier record as living on lane mh-stack-b) is the CI half; this is the deploy half, run against the real binary that will be installed.
On 2026-12-03: the new corpusd would have returned a 14-field receipt to the verifier of guest 14066c053; the stage would have refused before the switch at 15:23:56; no computer would have been harmed; no rollback needed.
New failures it could cause: a second corpusd instance that needs the host's credentials and a scratch database (a new protected surface, with a risk of reading production keys); the oldest-live-guest set growing to include releases that cannot be exercised; a proof that drifts from the real append path (the scratch run is not the production append, and 12-03 was exactly a path the fixtures did not exercise); more time and disk on a host that was below its deploy floor the same day.
Class: red (deploy routing, gateway and provider calls are not involved; corpusd canonical write path is: tape and evidence). Largest build, and the only one that removes the first damage.

## 6. Preference

Design A first, then B with a disposable test-account canary, then C as the deploy half of the verifier-over-host-output test that already exists in CI. Reason: A is cheap, honest and removes two real defects (the loop keeps going after a refusal, a re-run destroys the way back) and fixes a contract line that says something false; none of it needs a new capability. B is the smallest design that makes "automatic rollback" true for a host change, and its scope is bounded so the unsafe cases of section 4 cannot arise: it rolls back only while no computer has been refreshed, and otherwise it stops and holds. C is where the first damage would have been stopped, but it needs a scratch corpusd and a source of "the oldest live guest verifier", which are real new surface; the CI test of the same property is cheaper and should land first (it is already built on another lane).

Order of work: A (orange/green), the CI verifier test (yellow), then B (red), then decide on C.

## 7. Failure list for B (with A's tests), written before the code

Script tests, in the style of `.github/scripts/node-b-ci-gate-test` and `test-node-b-deploy-disk-preflight.sh`, with stubbed `curl`, `systemctl`, `nix-env`, `switch-to-configuration` and `jq`:
1. `refresh_stops_after_first_failed_outcome`: stub vmctl answers the first candidate `outcome=failed` (409); asserts the second candidate is never asked, exit status is non-zero and the stage name appears in the record.
2. `refresh_continues_after_deferred`: first candidate `deferred`; asserts the second is still asked (a busy computer is not a refusal).
3. `rerun_keeps_the_previous_pointers`: install the same service pointer twice; asserts `<service>-previous` still holds the first run's old pointer, likewise `frontend-previous`.
4. `probe_failure_before_any_refresh_rolls_the_host_back`: stub probe refuses; asserts `nix-env --rollback` then `switch-to-configuration switch` run, pointers and frontend are restored, vmctl health is waited for, no refresh call is made, the record says `rolled_back` with the reason, exit is non-zero.
5. `probe_failure_after_a_refresh_does_not_roll_the_host_back`: one refresh already succeeded; asserts no switch runs, the record names the refreshed and unrefreshed computers and says "held", exit is non-zero.
6. `host_rollback_runs_once`: probe fails again after the rollback; asserts no second rollback and no loop.
7. `rollback_refuses_when_the_previous_generation_is_missing`: previous system path absent from the store; asserts no switch is attempted, the record says why.
8. `probe_never_targets_a_real_computer`: with the canary absent, asserts the paper, the proof computer and an owner computer are never appended to, and the deploy ends as "host unproven" (stop, record) rather than passing.
9. `probe_passes_on_a_good_release`: asserts the refresh stage runs as before and the receipt is written.
10. `incomplete_record_names_what_was_done`: asserts the record carries the refusal text and the rollback taken or not taken.
Go tests, in the packages that own the probe (vmctl route, corpusd append):
11. `ProbeAppendReceiptIsVerifiedByGuestVerifier`: the probe's receipt passes the guest verifier of the oldest supported guest release with a placement row at epochs 1, 2 and 3 (the test the earlier record says exists on the mover's lane; it must be on main before B).
12. `ProbeRefusesOnAReceiptWithTwoExtraFields`: a receipt with fourteen fields returns a refusal, not an append recorded as good.
13. `ProbeRoutesOnlyToATestComputer`: the route refuses any computer that is not in the test class.
Doc gate:
14. `ContractLineMatchesTheProgram`: a docs check that fails if CLAUDE.md claims automatic rollback for the deploy while the program has no rollback step, and passes when the claim names the guest release or the host rollback exists.

## 8. What I could not determine

- Whether a test-account computer is live on staging (no ssh, no vmctl list).
- Whether the ring walk saw a breach on 12-03 and rolled the guest back; and whether the guest release id changed in that deploy.
- What `scripts/node-b-ci-gate` does beyond what the log prints.
- Whether the 15:40 run failed at the deploy stage.
- How many computers were running at 15:24.
- The retention of old system generations on the host (the profile keeps them, but the garbage collector's rule I did not read).
