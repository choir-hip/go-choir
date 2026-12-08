# Two hosts, one home: where the move to Node A stands

I wrote this on Monday evening, December seventh. It covers three days of work on the two-host mission, from Friday the fourth through tonight, and most closely the last twenty hours. It also says what I expect to do in the next twelve to twenty-four hours.

The paper is publishing again from home, the fault that silenced it on Node A is fixed and proved, and the one-time move of home's state into its own subvolume is in final review, not yet run.

Here is the minute version. Both hosts now run computers. Node A follows every deploy by itself. Computers move between the hosts while running, and a computer that dies on Node A is restarted from home. The service VM kind is built through its supervisor. The paper spent twenty hours on Node A publishing nothing, and nobody noticed until you did. It is back on home and published a story twelve minutes before I wrote this sentence. The relay between the hosts now carries every route a computer calls, and a test fails if one is missed. What stands between today and Node A as home is one program: the state move. It passes seven hundred and thirty-seven of seven hundred and thirty-eight checks on a real Linux host, and both reviewers are reading its final form tonight. Nothing irreversible has been done. The window on Node B is yours and already approved, and I will not use it until the program is clean, reviewed and rehearsed.

## Friday and Saturday: computers on two hosts

On Friday the work was making Node A a real place for computers to live. Your own computer moved there, on the second try. The first try failed because the mover reused a boot number home had already reserved. I fixed that and moved it again.

Then came the gaps a second host exposes. A computer on Node A received no new release and no restart, so I built both. A computer that died there stayed dead, so home now notices and restarts it, and the drill passed in ninety seconds with no call from me. A move used to stop the computer for the whole copy. It now copies the disk while the computer runs and pauses only at the end. By Friday night Node A was following each deploy on its own.

Saturday was about what a home is. Which host is home became a row in the database instead of a constant in the code. Home's services became a shared module that either host can carry. The standby design settled after three review rounds: home's state lives in one subvolume, and that subvolume is shipped to the other host as snapshots. The shipping is built and landed. The service VM kind, which is how the builder, the lander and the transcription worker will run, went from a frozen contract to a working supervisor station by station across the day.

## Saturday night: the paper went quiet

Early Saturday I moved the paper to Node A. The move reported success. From that minute the paper published nothing.

You noticed twenty hours later, from the front page saying it was last updated twenty hours ago. No probe, no check and no agent had caught it. That is the lesson of the week, and it is recorded as a problem in its own right.

It was not a model or token problem. The paper made twenty-one thousand successful model calls in that time. The cause was the relay. A computer on Node A reaches home's services through a relay that carries a list of allowed routes, and the publish route was refused by rule. The paper wrote stories and every publish came back refused.

I moved the paper home, and it began publishing again. Then I audited every route a computer calls against the relay's list, carried the missing ones, and added a test that fails when a guest calls a route the relay does not carry. Publishing from a site now works in the code path. It is not yet proved on a deployment with the real paper, and by your ruling the paper does not go back to a site until a detector, the publish path and the move's refusal rule are all proved on the drill computer.

## Sunday into Monday: trains, and the replay memory

You approved batching, even for red changes, and told me to be aggressive. So I landed changes as trains. The first train carried five landings in one.

After each deploy, a second fault showed. About three minutes after Node A's computers booted on a new release, home's relay refused a burst of their requests. The relay keeps a memory of request numbers it has seen, to refuse replays. One memory was shared by every computer, and a cold file sync from one computer filled it for all.

The fourth train fixed that. The memory is now per computer and sized from the host's memory. File sync and snapshots ask home one question about many chunks, where they used to ask one question per chunk. The relay logs what it accepts and refuses each minute. On staging, in the twenty-four minutes after the deploy, the relay accepted a thousand and fifty-three requests and refused none. Two computers restarted in that window and each completed a snapshot.

That train took six attempts to land, and I scored my own forecast false for it. Four attempts stalled in the local checks under disk load on the Mac. One failed because the lander took a stale branch two commits behind. Both are recorded as problems. Neither is fixed yet. I work around the first with a longer stall limit and the second by checking the branch before every landing.

## The last twenty hours: the state move

To make Node A home, home's state must first sit in one subvolume on Node B, so it can be shipped. Moving it there is a one-time operation on the live host, and it is the most dangerous program in this mission.

Its first design tried to prove that no process was still writing to the old directories. Three reviews in a row found holes in that proof. Under the three-rounds rule I stopped patching and changed the frame. The new design does not try to prove nobody writes. It makes the new subvolume read-only at birth, as a snapshot, so that no process can hold a way to write into it. I measured that on Node A's kernel before building on it: every kind of write is refused through every path.

The design went through two review seats and a model check of two point six million states before any code. Then two pieces were built.

The first is the handoff file and its tool. It records which layout holds authority and which step the move has reached, in three copies, written under the host's lock. It landed this afternoon, on the first attempt.

The second is the move program itself, with its gate, which mounts the subvolume for the services at boot. I test it on Node A in scratch space, against a real file system and the real tool. Its latest finished round there is the fifteenth. Round twelve was the first clean one. Then both reviewers read it as a red change and found real defects. An interrupted check after the commit could skip an interval and miss a stray write. The gate trusted whatever was already mounted. Maintenance timers were stopped and never started again. A stray environment variable could redirect the whole move. All are fixed. Fixing them broke other things, which the host rounds caught, including a parsing slip that made the copy check ignore file attributes. The last round passed all but one check, and that one was the test's own expectation.

Along the way the race detector caught a real data race in the site controller, about once in five hundred runs. A status read looked at a record after letting go of its lock. I recorded it, fixed it tests first, put it through both reviewers twice, and landed it this evening, also on the first attempt.

## What I got wrong

Twice I started a root run on Node A in the same command that printed the change I was about to run, so I read the change seconds after launch instead of before. Nothing went wrong either time. It is still the wrong order, and I now read first as its own step.

I also reported a commit's review trailer as passing its gate when I had read only the last line of the gate's output, which is not the verdict. I caught it on the next push and fixed the commit.

## The next twelve to twenty-four hours

Tonight: round sixteen and then seventeen on Node A, and the second verdicts from both reviewers on the move program. If they accept, the program lands with its change entry and a forecast.

Then three things before the window. The gate has to be wired into Node B's system configuration, with an alert when the handoff file is unhealthy. The move has to be rehearsed end to end on a copy. And the copy check has to be timed at home's real size, about one point three million files, because the fifteen to twenty minute estimate rests on a small sample.

Then the window on Node B. You approved about fifteen minutes of home being down, outside half past two to three in the morning, universal time. I will tell you before it starts and report the moment it ends.

After that comes the standby on Node A receiving home's state, and only then the question of switching home, which stays yours.

Four things wait on you and block nothing tonight: the memory option for Node A, the two questions about the switch and the worker slice, when the paper may go back to a site, and the key rotation.

## The one thing to remember

The paper was silent for twenty hours and the system did not know. Every proof I ran that day said the move had worked, because every proof asked whether the computer had arrived and none asked whether it could still do its job. If I were holding the phone, I would ask for the publish detector to be built and proved before anything else moves.

## Names and receipts

- Main is at `d76280574`. Staging and Node A both serve `8bc99ebd7`.
- Handoff tool: landed as `346121a91`, CI run 47927552174, claim `20261207T2112Z-the-handoff-tool-lands-within-two-attempts` settled true.
- Data race fix: `ec3ad39ec` and `8bc99ebd7`, lane run 47929419364, main run 47933982186, claim `20261207T2210Z-the-status-race-fix-lands-within-two-attempts` settled true. Record: `docs/problems/a-data-race-in-the-site-controllers-host-ops-2026-12-07.md`.
- Fourth train: `2880394d7`, claim `20261207T1142Z-the-fourth-train-ends-the-replay-memory-refusals` settled false.
- Paper outage: `docs/problems/the-paper-published-nothing-for-twenty-hours-on-a-site-2026-12-07.md`.
- State move design: `docs/design/home-switch-program-structural-assessment-2026-12-07.md` and `docs/problems/the-quiet-check-cannot-prove-nobody-writes-2026-12-07.md`, in lane `state-move`, head `bc0e3affe`, not pushed.
- State move files: `scripts/home-state-move`, `scripts/choir-state-gate`, `scripts/test-home-state-move.sh`, `docs/reference/HOME-STATE-LAYOUT.md`.
- Lander problems: `docs/problems/a-landing-took-a-stale-branch-for-the-lane-2026-12-07.md` and `docs/problems/the-nix-evaluation-checks-stall-the-gates-under-disk-load-2026-12-07.md`.
- Mission: `docs/definitions/choir-multi-host-2026-12-06.md`, station K5 of `docs/definitions/choir-campaign-2026-11-27.md`.
- Expedites today: the fourth train, the handoff tool, the data race fix. Host acts: the lander's retention pass on Node B at each landing; the test rounds as root in scratch space on Node A, each cleaned up.
