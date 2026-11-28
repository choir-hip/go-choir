# Two days on the move to Exact, and what the plan says comes next

Written on Saturday, November twenty-eighth, 2026. It covers about two days of work, from Thursday the twenty-sixth to Saturday afternoon, in one long session of mine and the builders I briefed. One landing was still in flight when I wrote this, and I say which.

The move to Exact is nearly at the floor it can reach without you, and the plan as written does not yet put the infrastructure work where you just said you want it.

Here is the standing state. The phone app's shared code now carries almost everything that is not voice. What is left in Swift and Kotlin outside voice is about twenty-seven hundred lines in thirty files. A survey reads eighteen hundred of those as really voice, nine hundred as blocked on two decisions of yours, and fifteen lines as movable today. So the remaining work on Exact is mostly yours to unblock, not mine to build. Meanwhile the test that drives the real app against real data is signed in again, and it found three defects in its first runs. Two are fixed and landed. The third has a fix that both reviewers accepted and that is landing as I write. On order: your new instruction puts Node A and the service machines right after Exact. The written plan says "soon" in one place and "version one point four" in another. I will record your words and move the row, and I have five questions about it at the end.

## Thursday: Android caught up, and the plan became a campaign

The Android session landed its large pieces on Thursday. The phone plays the station in the background through the platform's media player. The on-device model runtime builds from source. Passkey sign-in has its server half deployed. That last one still waits on you, because the test phone has no fingerprint or face enrolled.

That night and into Friday morning the docs transform did its two real jobs. A landing is now timed step by step, the checks run in parallel, and several lanes land as one batch with one push. And a document is now found by its first line, which says whether it governs, records something that happened, or is only wanted. Twenty-four superseded plans moved to the archive. Your sentence about getting the big picture into a campaign file became that file. It lists the missions and does not end.

## Friday: the move to Exact, one page at a time

Friday was the long day. The pattern was the same each time. Find a thing a page asked Swift for. Move the logic into shared code. Delete the Swift. Prove it with tests, and review it.

The Activity page's clock now comes from Exact. The mail approval page and the imported page ask Swift for nothing. A player helper that only tests used was removed, and fields that crossed the boundary and that nothing read were deleted. Later in the day the same was done for a web address typed into the bar, the reader's aim, the highlight that follows the spoken sentence, and what the bar shows of what is playing. Each of those now works on Android for free, which is the point of the whole move.

Sign-out was the hard one. On main, sign-out deleted the account key while the microphone could still be open. The fix went three review rounds without converging. Every finding was the same defect in a new place: a latch that one piece of code set and another was trusted to clear. Twice I added requirements during review, and each produced the next finding. So I stopped, wrote that down, and changed the approach. "A sign-out is running" became the fact that the sign-out task exists. Nothing sets a flag and nothing clears one. That version passed both reviewers and landed. The lesson I took is that when findings rhyme, the design is wrong, and that I should not grow a change while it is under review.

Two more things from Friday matter later. The Exact version we build on moved to the current upstream. And a landing now compiles both phone apps and runs the shared tests, because an iPhone build break had reached main unnoticed.

## Friday night into Saturday: the proof signs in, and finds three defects

The real-data proof is a script that launches the app on a simulator and walks about thirty journeys against staging. I found it had been running signed out for five days. The account key had moved into shared code, the script still planted it in the old place, and nothing checked. So thirty journeys were passing on empty pages.

I rebuilt its sign-in. It now mints a disposable key, plants it where Exact reads, asserts the app is signed in, and revokes the key when it ends, even if it is killed. My first run was killed by my own time limit and left a live key behind. I revoked it by hand and then made that impossible.

The first signed-in runs paid for themselves at once.

First, the Activity page asked the server for the change log about forty times a second. A value that changed every frame was an input to the request. That is fixed. A run that made six thousand six hundred requests now makes none while the page is closed.

Second, when Exact refused a read of the key, the app treated that as "no key" and showed sign-in. A locked phone could look signed out. Shared code now says "could not read" and every page treats it as try again. One part I cut out after four review rounds: the sign-in sheet itself can still be offered in that state. It is recorded as an open problem with a proposed rule, and a question for you.

Third, Exact gives each step of shared code a tenth of a second of processor time, and drops the step if it runs over. The radio's bookkeeping was dropped in eight of twenty-nine journeys. Sign-out was dropped once, and when that happens the account's data stays on the phone until the next launch.

## Saturday: a fix that did nothing, and what I learned from it

I briefed a builder to break the long steps into smaller ones. It did, carefully, and it reported honestly that it could not make the old code fail its test on this Mac. I wrote down a forty percent chance that the change would stop the drops, and ran the proof. It stopped nothing. Seven steps were still dropped.

The reason the builder's own meter showed nothing is worth remembering. During a scripted run, Exact holds the app's clock still. I confirmed it: a loop of two million steps moved both clocks by zero. So shared code cannot time itself in that setting, and the silence of that meter was never evidence.

Exact documents a setting for exactly this: a longer allowance for a named step. I gave the three dropped steps four tenths of a second and ran again. Nothing was dropped in twenty-nine journeys, and sign-out left nothing behind. A reviewer then caught that this run had also carried the builder's unlanded changes. It was right. I ran the proof once more on the exact code to land, and it held. Sign-out now has the full second that Exact allows, because a dropped sign-out is the costly one.

I want to be plain about what this is. It stops the harm. It does not explain it. I still do not know where that processor time goes, and nothing here has run on a real phone. The record says so and stays open.

One more finding came out of those runs. The proof's check that sound continues in the background failed twice, because the story on air was longer than the five-minute window. The native log has no line for sound actually heard, so the check cannot tell a long story from silence. I left it failing. It needs its own fix.

## What the order of operations says

There are three layers, and they do not fully agree.

The roadmap from October names the sequence: the data system, the Mac app and sync, the learning engine with self-development and Autopaper, voice and Autoradio, then hardening, red teaming, economics and launch.

The big picture draft from this week carries your newer rules. Two of them bear on your question. Rule two says the move from Swift to Exact is completed and dead code deleted, with no app fixes or features until it is. Rule six says Node A becomes a Choir host soon after the docs transform, and that Choir hosts run arbitrary machines, not only people's computers.

But the same draft has a table of versions, and the campaign file follows that table. There, version one point one is the app made nice, deeper on-device models, the onboarding interview and account deletion. One point two is takes, a price, the platform's secrets vault and backups in a third place. One point three is discovery and monitoring. Only at one point four do service machines and Node A as an independent host appear.

So what you asked for today is what your own words already said, and not what the table says. I read your instruction as this order: finish Exact, then the infrastructure, then back to Autoradio fixes and features. I will record today's words in the inbox and move that row in the campaign to sit right after Exact. I have not pushed that yet, only because a landing is in flight and I do not push docs under it.

The draft also names what must come before Node A changes role. The backup target moves to a third place, because Node A is where backups go today. Node A's system configuration moves out of the Mike repository. And the two workstations that hold account data are decided. Node A today is also the builder and the agents machine that landings run their tests on. So the first design question is how it changes role without the landing path going down. (Corrected the same day: an earlier text called Node A the continuous integration runner. The checks on a pushed commit run on GitHub's machines; Node A runs the tests a landing makes before it pushes.)

## What comes next

For Exact, three things remain that do not need you: the corrected rule for the sign-in sheet, a real measurement of where the processor time goes, and a fix for the background sound check. Everything else waits on your decisions or on a phone in hand.

Then I would author the infrastructure mission as a goal file, with stations in the order the draft already gives: backups to a third place, Node A's configuration out of the Mike repository, the service machine kind, then the builder and lander and Mike as the first tenants.

## Questions for you

On Exact. Which of the twenty-three files the survey reads as voice go on the voice list? Where is the account key held on the phone? Does the mail seal go, so the phone keeps mail unencrypted by the app? May the launch-time revoke of an old Swift build's key be deleted? Does the sign-in sheet fix wait for the key decision, or go now as a small change? And you said a new Android phone is coming; the device checks and the passkey test wait for it.

On the docs transform. Do you accept the closing verdicts on the old missions? Is the shortened contract file accepted? Does the campaign replace the standing metamission, the active page and the mission graph? May pushes to main be restricted to the landing identity? Which of the forty-nine expired switches are retired? And may archived files that nothing cites be deleted?

On the plan. Does the big picture replace the October roadmap? Is the version table right that payment, the vault and third-place backups come before one point two?

On the infrastructure, new today. Where is the third place for backups? May Node A be down for a stretch, or must the builder and runner move first? When you say Mike as a machine, do you mean the Mike service hosted as a service machine on a Choir host, as the draft has it? Does "after Exact" mean after the floor I can reach alone, or after your decisions have unblocked the last nine hundred lines? And does account deletion, which the App Store expects, stay ahead of the infrastructure work?

## The one thing to remember

A test that passes on empty pages teaches nothing. The most valuable hour of these two days was noticing that the proof was signed out. Everything found on Saturday came from that. If I were holding the phone, I would answer the key question and the voice list first, because those two unblock the end of Exact, and then say where backups should go.

## Names and receipts

Landed on main in this span, among about a hundred and sixty commits: the request storm fix, 954102fc7. The refused key read, be8b0dc6e. The proof's sign-in, 1572668b8. Sentence follow in shared code, 4eebdd26d. Controls offered per platform, cfc01ebdb. Dead code deletion, 9e5d2cc3c.

In flight when written: lane turn-budgets, commit 87961d9d2, the turn allowances, through the landing queue.

Not landed, kept for the record: lane turn-budget, the builder's smaller steps.

Calibration claims settled Saturday, under docs/calibration/claims: 20261128T1309Z turn yields, false. 20261128T1354Z four hundred millisecond budget, true. 20261128T1505Z budgets without yields, true.

Records: docs/problems/turns-run-over-exacts-100-ms-budget-and-are-dropped-2026-11-28.md. docs/problems/the-sign-in-sheet-is-offered-while-the-key-cannot-be-read-2026-11-28.md. docs/evidence/sign-out-gate-three-rounds-2026-11-27.md. docs/evidence/key-read-refused-three-rounds-2026-11-28.md. docs/evidence/non-voice-native-code-2026-11-28.md.

Plan files: docs/definitions/choir-campaign-2026-11-27.md. docs/definitions/choir-finish-the-move-to-exact-2026-11-27.md, decisions D1 to D7. docs/definitions/choir-docs-transform-2026-11-27.md. docs/big-picture.md, rules two and six and the version table. docs/inbox.md, "Node A and hosts". docs/roadmap-2026-10-31.md.

Expedites: every non-docs landing above carried a Ring-Expedite trailer naming its defect.
