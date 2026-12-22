# The sprint is closed: the paper, the world engine, and the delivery path

Standing: built | kind: happened | settled-by: GitHub Actions runs and live staging readings of 2026-12-22

Written Tuesday, December twenty-second, twenty twenty-six, shortly after noon Eastern time. It covers about sixteen hours of work, from Monday evening to midday Tuesday, across the newspaper, the world machine, the tests, and the deploy pipeline. It replaces this morning's overnight letter.

Everything that was waiting to land this morning is now on main, deployed to staging, and the live paper is healthy.

The newspaper now decides what to do with each new capture through one router instead of several competing ones. Some front-page stories show real photographs again. Landing a change takes under a minute where it took twenty-six. The rollback safety net, which had been stuck on December seventh, now points at today's release. The one number I don't like is the paper's disk, at about eighty-eight percent full, with failure at ninety. I will know by three this afternoon whether last night's cleanup is bringing it down. For you, there are two things: rotate some local API keys, and decide whether to narrow the active missions to six.

## What landed and is proved

First, the capture router. One deterministic router now chooses, for each news event, whether to attach the report quietly, add it to a story, open a new story, search once for a second source, or wait. It records its forecast before it acts. It is deployed, and in my console reading the old management intake did not run at all. I have not yet counted the router's live decisions, so I am not claiming that it chooses well.

Second, the paper's write timeouts. Every fifteen to thirty seconds, a batch of captures had been timing out. After the storage fix, that error did not appear on any of the four releases that followed.

Third, pictures and ranking. At ten past noon, four of the thirty front-page stories showed a real photograph from Wikimedia Commons, labeled as a file photo, with no machine-generated art. Twenty-two of the thirty carried a prominence score. Both were at zero not long ago.

Fourth, the deploy safety net. The release that the system falls back to moved forward four times today, ending on the newest release. The drill computer, which used to wedge itself, updated on its own across two releases in a row. That came after I cleared one stuck operation by hand, and I want three in a row before I call it fixed.

Fifth, the tests. Seventeen checks of whole-system promises are now live. One slow check moved from your Mac to the build servers, and two recurring false failures are fixed. A landing now takes about fifty seconds, against twenty-six minutes before. That speeds up landing. It has not yet made the test run itself any faster.

## What surprised us and got fixed

The capture router passed its reviews and every test, then stalled the live paper's startup for more than ten minutes. It was reading the whole world model from a cold disk before the computer could finish booting. Reading the live console caught it. The fix looks up only the few records it needs, and that startup step now takes one hundredth of a second.

This morning, the paper showed no pictures at all, even after the first picture feature shipped. Almost none of the people and places in the paper carried a reference number that led to a photo. Looking them up by name fixed that for some stories. It also produced an odd result. The DoorDash data breach story shows a cleanup crew on a race track, because that is the picture the public database holds for DoorDash. The match is correct, and the picture is still a poor one.

Then there is a finding with no fix yet. One of the paper's internal queues holds about seven hundred sixty-eight thousand rows. A startup pass reads it at about three rows a second, which would take around three days. I have written it down as an open problem, and it may be part of why the disk is full.

## What needs your decision

The first item is a chore with some urgency. During the Choir Desk work, one worker ran a process listing that printed local shell settings, including API keys, into its own log. Nothing went into git or the repository. Please rotate those keys when you can.

The decision is about focus. Opus recommends giving the active slots to six missions: delivery and paper substrate, the world machine, test speed, the Textures work, the simplified Autoradio, and imagery and media. It would park three until those settle: desk learning, the Kobo client, and the compute credits work. This is a proposal, and I have parked nothing. If you say nothing, every mission stays as it is. My advice is to adopt it, because overlapping tracks slowed every landing today.

## Two things to try

To play with Choir Desk, open a terminal in an up-to-date copy of the repository and run the local web script. Then open the desk page in your browser. The exact command and address are at the end. It shows the live front page and a shipped snapshot of the campaign. It has not been seen on a phone or on the public site, and the play button does nothing on the web.

Your command line tool can now remember which computer you mean. One new command lists your computers, and another picks the default, so you no longer paste a long identifier. It passed local tests but has not been tried against the live system. The copy installed on your Mac may be older, so rebuild it first.

## Next steps

At three this afternoon I would read the disk and score that prediction. If it is not under eighty-five percent, I would measure what is filling it, starting with the big queue. Then I would let the router run for a while and count its decisions. After that, delete the old routers, watch the drill computer through one more release, and go back to picture quality and test speed.

The thing worth remembering is that the tests and the reviews passed, and the live console still found a ten-minute stall. Read the running system after every deploy.

## Names and receipts

- Landed on main, in order: `63ff976ce` (K23 Slice A, red, security epoch 128 to 129), `03bb7ec31` (WM12 A2, orange), `4d98d0f51` (K22 TE2b, yellow), `e67d355b4` (K22 TE2a, red), `526415f21` (K23 Slice B, red), `bcca62ac9` (WM10 and TE1, red), `d0ae2c171` (boot stall fix, orange). Rollback for each is a revert. Slice A keeps epoch 129 on revert.
- Protected surfaces: object graph write conditions, capture intake and world machine routing, site forward and route projection, self-development materialization, CI and deploy routing.
- CI, all success, job totals include jobs skipped by design. First train: lane run `51074747056` (second attempt), main run `51086414212`. Slice B: `51087604302`, `51097842140`. WM10: `51100144232`, `51104235029`. Boot fix: `51110825054`, `51114791023`.
- Expedited releases among these: `63ff976ce`, `4d98d0f51`, `e67d355b4`, `526415f21`, `d0ae2c171`. Earlier the same day: `e5b97601c`, `0253e6a3d`, `ae6e46e72`, `78d8d7bd1`, `54937272d`, `e1d4d29e8`.
- Staging and Paper VM: `d0ae2c171aad`. `scripts/check-live-paper-health` at 17:10Z: OK, HTTP 200, 0 OOM kills, RSS 2.65 GiB, disk 87.9% (warning), 0 open alerts, newest story 54 minutes old.
- Ring walk `walk-cak5s3ax1spg-1797958880` complete at 17:12:27Z, baseline `d0ae2c171aad`. Baselines today: `8bc99ebd7491`, `e1d4d29e8f6b`, `526415f21781`, `bcca62ac9b85`, `d0ae2c171aad`.
- Front page read at 17:10Z: `https://choir.news/api/platform/publications/front?limit=30`, 4 with images (CC BY-SA 3.0, CC BY-SA 4.0 and public domain), 22 with prominence.
- Lead readings not re-run for this letter: capture timeout counts, legacy intake count, boot phase timing, landing times (1,568 s before, 56 s and 48 s after), outbox and retirement rates (768,306 rows, 3 rows a second, 118 batches an hour).
- Claims: `20261222T0810Z` true (Brier 0.0225), `20261222T0745Z` true (0.04). Open: `20261222T0756Z` (disk, due 20:00Z), `20261222T0732Z` (test efficacy, due December 29).
- Choir Desk: from the repository root (`/Users/wiz/Dev/go-choir`), run `./scripts/exact-web-local`, then open `http://127.0.0.1:8765/p/choir-desk`. It needs an Exact checkout; set `EXACT2` if the default is gone.
- CLI: `choir computers`, then `choir use <id|primary|personal|name>`. Rebuild with `go build -o ~/.local/bin/choir ./cmd/choir`.
- Records: `docs/definitions/choir-delivery-and-paper-substrate-2026-12-22.md`, `docs/definitions/choir-campaign.md` (decision D3), `docs/problems/paper-actor-wake-outbox-backlog-and-slow-projection-scan-2026-12-22.md`.
