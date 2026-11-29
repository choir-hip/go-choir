# Three days on Exact and the first infrastructure work, and why I stopped

Written on Sunday, November twenty-ninth, 2026. It covers about three days of work, from Thursday evening the twenty-sixth to late Saturday night the twenty-eighth, in one long session of mine and the builders I briefed. It replaces Saturday's letter. You paused the run this morning, and nothing is in flight.

The work reached the edge of what I can do without you, and the last several hours were waiting, not building.

Here is where things stand. The phone app's shared code carries nearly everything that is not voice, and the test that drives the real app against real data now passes whole, signed in, for the first time. Everything it found on the way is fixed or recorded. The infrastructure mission you ordered after Exact is written, both hosts have been read, and the first hard question about it has an answer: last night's backup really does restore. Both databases load and count out the same as the live ones. What remains on every front is a decision of yours or a phone in your hand. I list those at the end. One caution about my own conduct: I kept the session alive for hours after the useful work ran out, because the goal command kept asking for progress. That was the right time to stop, and you stopped it.

## Thursday and Friday: the move to Exact

Saturday's letter told this part, so I will be brief. Android caught up on Thursday. The docs became a campaign file with timed, batched landings. On Friday, page after page stopped asking Swift for anything, and each of those now works on Android for free. Sign-out was the hard one. It took three review rounds to learn that the design was wrong, and one rewrite to fix it. Then I found the real-data test had been running signed out for five days, passing on empty pages. Rebuilding its sign-in is what made everything on Saturday findable.

## Saturday morning: dropped steps, and the sign-in sheet

Exact gives each step of shared code a tenth of a second, and drops the step if it runs over. The radio's bookkeeping was being dropped. A builder's fix did nothing, and I learned why its own timer had shown nothing: Exact holds the clock still during a scripted run. I then gave three named steps the longer allowance Exact documents, and nothing has been dropped since in those steps. I also added timing marks to find where the time goes. They ruled out my two best guesses. So the harm is stopped and the cause is still unknown, and the record says so.

The sign-in sheet rule also landed. The sheet is now offered only when you are truly signed out. A key that could not be read gets a try-again line instead.

## Saturday midday: the infrastructure mission, and the credits

I wrote the infrastructure mission as its own goal file, with ten stations and eight decisions for you. I read both hosts without changing them, and wrote a design for the service machine kind, which is the thing Mike and the builder would run in. That design has four questions and waits for you.

Then the model credits ran out, a little after two in the afternoon, universal time. The callers did not back off. They sped up. I landed a hold in the gateway, so a payment refusal now pauses the judgment provider instead of hammering it. It held on staging, and judgment came back when you added credits. This was the second such outage in five weeks. Neither host has any way to tell you when something breaks. That is a question in the inbox, and I think it is the most useful small thing you could decide.

## Saturday afternoon: a fix that missed, then the real cause

The proof showed the phone asking the server for one folder about a hundred and fifteen times in a run. I diagnosed it from the code, landed a fix, and wrote down that the count would fall under sixty. It did not move. I had not read a trace. When I did, the cause was one line: a page asked for the folder listing on every page change, whichever page was open. With that fixed the count is one. The proof then passed whole: twenty-nine journeys, sound continuing in the background, nothing dropped.

The lesson is the one the contract already states. Read the trace first. I paid for skipping it with one wasted landing and a false claim on my scorecard.

## Saturday night: does the backup restore

The restore drill could not tell "no account has ever been deleted" from "the deletion record was lost". The backup now writes a small marker saying no deletion has begun, taken from that same night's copy of the accounts database. Both reviewers accepted it after one send-back. The nightly run proved it.

Then I loaded both database dumps from that backup into a throwaway PostgreSQL on Node B, under tight memory and processor limits, and removed everything afterwards. Both loaded. The row counts match the live system or sit just under it. The drill now does this load by itself. What is still not shown is the platform starting against a restored database, and a person's computer booting from restored files. I did not try that on the production host.

I made one slip there. A read-only command of mine left two small side files in the backup's staging folder. I removed them within a minute, and the script now reads in a way that cannot create them.

The last thing I found is small and worth knowing. Every deploy that refreshes a person's computer makes it refuse requests for about thirteen seconds. The server says how long to wait. The phone already receives that number and nothing reads it. This was the fourth defect in a day in how the phone reads a computer, so I wrote the assessment the contract asks for instead of a fourth patch. The fix belongs once, in the shared client. I did not build it.

## What waits for you

On Exact: which files go on the voice list, where the account key lives on the phone, whether the mail seal goes, and whether the old launch-time revoke may be deleted. And a phone, for the device checks and the passkey test.

On infrastructure: where the third place for backups is, the four questions in the service machine design, and Mike's health check and backups on Node A.

Across both: how a host tells you something broke, whether the client fix for the thirteen-second refusal goes ahead now, and your verdicts on the docs transform.

## The one thing to remember

The backup restores, and the proof passes on real data. Those are the two facts that changed. If I were holding the phone, I would answer the alert question first, because twice now the system has failed quietly, and then the voice list and the key location, because those two finish Exact.

## Names and receipts

Main stands at fdfadc856. The last deployed commit is f112a5388. About two hundred commits landed in the span.

Landed Saturday: turn allowances, 7108e9194. Timing marks, c83ecf479. Sign-in sheet rule, 989af51d5. Background sound check, 7dd0bfde3. Gateway payment hold, 39efe12cc. Files retry and the imported source, 03d285d94. The folder listed only at its place, 2f3de2ca8. Backup marker, 5d6aa1b17 and 490734885. Drill database load, a52e9ce87.

Expedites: every non-docs landing above carried a Ring-Expedite trailer naming its defect.

Host service restarts on Node B: none. Scratch drills only, removed afterwards.

Proof runs: tag 1128n on 2f3de2ca8, PROOF OK. Nightly backup 20261129T024435Z, snapshot 71fafad2.

Claims settled false: turn yields end the dropped answers; the folder is listed a handful of times. Settled true: the four hundred millisecond budget; budgets without yields; the folder listed only at the place; the drill's deletions piece; the off-host backup restores, with a caveat. Still open, due November thirtieth: non-voice native code under a thousand lines.

Not re-reviewed: the tightening of the folder fix to the one place, made after seat one's accept.

Known and open: the cause of the slow steps; scripts/off-host-backup-shards-test.sh fails three checks on the Mac on main; nothing has run on a real phone.

Records: docs/problems/the-phone-lists-a-folder-on-every-index-pass-and-files-keeps-a-503-2026-11-28.md. docs/problems/model-credits-ran-out-and-the-callers-do-not-back-off-2026-11-28.md. docs/problems/turns-run-over-exacts-100-ms-budget-and-are-dropped-2026-11-28.md. docs/evidence/infrastructure-start-facts-2026-11-28.md.

Plan files: docs/definitions/choir-campaign-2026-11-27.md. docs/definitions/choir-finish-the-move-to-exact-2026-11-27.md. docs/definitions/choir-infrastructure-after-exact-2026-11-28.md. docs/inbox.md.
