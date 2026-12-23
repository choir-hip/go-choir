# Overnight campaign closing report

This was written on the evening of December twenty-second, your time, which is already the twenty-third in universal time. It covers about six hours of continuous work, from the afternoon into the evening, and the six release trains that went out in that stretch.

Everything that was built today is now on the live system, and the paper is healthy.

Here is where things stand. The paper is publishing again, after a stretch today when news kept arriving and no stories were being routed. The new web app is served on choir dot news, beside the old desktop, which is unchanged. The ten reading voices are installed. The paper's disk is a little better, but it is still above the warning line. Two things I could not do for you: nobody has used the new web app by hand in a real browser, and nobody has heard the new voices by ear. That is your morning check. You also have two small decisions, about an old pile of unprocessed captures and about a pair of duplicate earthquake stories. I left both untouched.

## The paper stopped, and came back

In the early afternoon the paper was in trouble while looking fine. Captures kept arriving, but they were not becoming stories, and the health check said all was well. I fixed a timer that every new arrival kept pushing back, put limits on the slow loading, and made the health check notice a stall.

That was not enough. The first restart with those changes still stalled, and I had predicted it would not. The real blockage was a single lookup that read through the whole record, holding everything else up for minutes at a time. Replacing it with a direct lookup brought routing back. The lesson is that a fix which reproduces one fault in a test has not shown it is the only fault.

The disk followed a similar path. I predicted that keeping less run history would bring it down. It did not. The disk went up, close to the hard limit. It came down only after the database started handing back free space between cleanup steps, and after the lookup was fixed. It was 86.5 percent full at the first reading this evening and 86.6 a couple of minutes later, down from 88.7. Both predictions are now marked as false, with the reasons written down.

## The rest of the trains

Later in the afternoon the work moved from repair to features. Signed-out readers now get a real page for each story. The desks keep a record of their own failures. The learning engine now sets its odds on a research request from what actually happened before, not from a fixed coin flip. On the live paper, that moved the estimate from one half to about sixty-five percent, from one hundred and fifteen finished cases.

Then came two changes aimed at what you see on the front page. A second report about the same event should now join the existing story instead of opening a new one. Tiny edits should no longer push a story back to the top. Both are live. Neither has been watched long enough to say it works.

The evening was for the web app. It signs you in with the same browser session as the rest of the site. Its large files are compressed. On a wide screen it can hold several windows at once, while phones stay as they were. Choir Desk has a live status tab and a document preview with a Listen button. Settings lets you pick a reading voice.

The last train served the voice files from our own site, using only the openly licensed pieces. All of them answer correctly over the web. The voices passed an offline speech test. That is not the same as hearing them in a browser.

One more good sign. The practice computer used to get stuck during releases. It has now updated itself through at least six releases in a row with no help, which is twice what we asked for.

## Morning check-in

Start with the new web app on choir dot news, at the exact page. The address is at the end of this report. Try it on your computer first, then on your phone or in a narrow window.

Sign in, and see whether it remembers you after a reload. On the wide screen, open a few things, click between windows, and close one. In Choir Desk, look at the live tab and open a document. In Settings, pick a reading voice. Then go back to the document and tap Listen. Judge the voice by ear, and notice whether your phone's browser lets it play at all.

Then two decisions. First, about five thousand nine hundred captures from before the new routing are still waiting on the paper. I have not cleared them. Do you want them cleared, or kept? Second, the front page had two stories about the same Hokkaido earthquake. There is now a way for an operator to merge them, and it can be undone. It refuses anyone who is not signed in. I have not run it. Do you want me to?

Some things are not on your list. The Kobo reader and compute credits stay parked, as you chose. The browsing lens, the calendar and the slides app are being dropped from the new web app and will not be copied into it. The disk still needs work. The next step there is to measure what takes up the space, on a copy of the data, and then bring it under 85 percent.

The thing worth remembering is that the health check once said yes while the paper was stalled. If I were holding the phone tomorrow, I would try the web app first, and listen to one voice.

## Names and receipts

Web app: `https://choir.news/exact/` and `https://choir.news/exact/p/choir-desk:root`. Old desktop: `https://choir.news/`.

Live head for `origin/main`, Node B, Node A, the Paper VM and the ring-walk baseline: `6d7410ff03a8` (`/var/lib/go-choir/vm-state/ring-walk.json`, `walk_status: complete`, `r0_outcome: clean`).

Health, `scripts/check-live-paper-health` at 2026-12-23T01:28Z: OK, HTTP 200 ready, 0 OOM kills, 0 open alerts, RSS 0.11 GiB, MemAvailable 6.88 GiB, disk 86.5% (warning at 85%), newest story 19.9 minutes old. A rerun at about 01:30Z: OK, disk 86.6%, newest story 21.2 minutes. Boot at 00:54Z on `b1dca877def9`, 21 minutes up: 19 routing progress lines, 14 intake polls, RSS 2.71 GiB, disk 86.8%, newest story 10.9 minutes.

Train 1: `207fb20c0` flush timer and health gate; `256391c14` incremental vacuum; `e2f03a868` primary-key membership read; `580e78663` stale intake prompts and capture queues; `4aefd1d72` derived-key query plan; `ce9123163` `/exact/` route and `/pub/texture/` pages; `aaca5015e` CI path classifier.

Train 2: `192c603e9` desk cell summaries; `c1f787bf0` voice choice and browser speech adapter; `72550ebd4` Choir Desk Live tab and graph. Main run `51184095607`.

Train 3: `3a58683a4` `choir.telemetry.v0`; `9ce406f95` Research-gap posteriors (115 settled: 75 supported, 14 wasted, 266 new claims, 320 new independent origins; 0.50 to 0.647); `03df5b9bb` doc preview and desk stage. Lane run `51189588368`, main run `51194031296`.

Train 4: `df56acf26` story matching; `f46629506` cookie sessions and compression (red); `23c71437b` minor updates and merge or unmerge. Lane run `51194488573`, main run `51203298857`. `POST /api/platform/publications/{merge,unmerge}` answered 401 unsigned.

Train 5: `207aa25b3` multi-window stage at 840 px and wider; `166953685` voice picker, Listen and `choir:desk:<path>` reference; `b1dca877d` `scripts/deploy-exact-web` (40 offline checks). Lane run `51201894853`, main run `51206295377`. Exact Web deployed 00:18Z: 63 files, 13.57 MB; `/exact/` and `/exact/p/choir-desk:root` 200 with zstd; `sqlite3.wasm`, `markdown-*.wasm`, `app.plan` 200 with `content-encoding: zstd`; `/` 200.

Wave 5A: `6d7410ff0` `/mesm-tts/` route and `scripts/deploy-mesm-tts` (39 offline checks). Lane run `51212809482`, main run `51215791539`. Deployed 01:27Z: 27 files, 55,177,395 bytes, revision `40a3b2aa25ac9f1eea64b7ecb1da39891590820e`; `LICENSE`, `v3/paradee.mjs`, `v3/engine/pdn.wasm`, `v3/models/v3.pdn` answered 200; `espeak.mjs` answered 404.

Practice computer (`d@e`) unaided refreshes: `bcca62ac9`, `d0ae2c171`, then six in a row, `aaca5015e`, `72550ebd4`, `03df5b9bb`, `23c71437b`, `b1dca877d`, `6d7410ff0`. The separate deploys of `207fb20c0` and `256391c14` are not in that list.

Claims settled false: `20261222T0756Z-paper-disk-relief-7d-carry-reclaims-run-memory` (Brier 0.64) and `20261222T1832Z-paper-flush-completes-after-flush-stall-fix` (Brier 0.49). Still open: `20261222T0732Z` and `20261222T1844Z`.

Goal files: `docs/definitions/choir-campaign.md`, `docs/definitions/choir-delivery-and-paper-substrate-2026-12-22.md`. Rollback for every landing: revert the commit; `63ff976ce` keeps security epoch 129.
