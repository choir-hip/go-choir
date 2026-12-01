# The nine older missions, audited

Standing: governing | kind: happened | settled-by: one agent's read-only audit at origin/main a7fb9d699 on 2026-12-01, ordered by the owner that day; each line cites a commit or a file | note: nothing was run and no host was looked at; "landed" means on main, not deployed or proved, unless it says so

The owner, 2026-12-01: "For the open missions, we have done much of them
already. They should be audited, updated with current status, superseded,
and cleared from campaign so they go into changelog."

A goal file's own claim was not counted as evidence. A commit on main, a
change-log entry with a proof, or a row of `current-architecture.md` was.
The earlier pass,
[mission-closing-verdicts-2026-11-27.md](mission-closing-verdicts-2026-11-27.md),
called all nine working; this one agrees with its facts and differs in
verdict because the Exact and infrastructure missions now carry part of the
work and the owner asked for the list to be cleared.

| Mission | Verdict | Landed (commit) | Not built, and where it goes |
| --- | --- | --- | --- |
| M1 Exact cutover and ontology | superseded by the Exact mission | pin 0e940f7ac, b32112d53; takes 358afba01; About row fc3ef9176; run sheet 877b8b17d, 4eebdd26d; mail and files 55239d254; reader, onboarding and the Texture editor through ed89268fa, not proved on a device | X9 the device probe and X10 to X15 the conversation logic: the Exact mission, as later stations. P1's label carry and R1: not determined |
| M2 first design | checkpoint | G1 spacer removed 36ef46900; G2 corpus in the cell f35902963. Claims C244 and C249 are still open in the ledger | G3 to G6: the learning-system work |
| M3 storage | checkpoint | S0 0f4421aae; S1 06c49c1b8; S2 9e3e2060f; S10 report fbb3cc4ce, 88448bf70; S11 sweep 884df9328, a2a0fc592, aae777bd6, not shown applied | S3 to S9 and S10's collector: a store-budget row. 9ba9998b6 records the disk refusing deploys again on 2026-11-27, so the problem is live |
| M4 Android | still live; stays in the campaign | A0 51865b3be, d228f19ba, proved on the phone; A1 774e87d2f, the owner's biometric proof owed; A2 ce79438a8, proved on the phone; A3 partly 5394124a2, 2fadf6a20; A5 partly 0d7e6d7b0, 02a9a1daf, 4db4fa6b6; A6 runtime only 91baf9752 | A4 mail secrecy (owes a Kotlin copy of the mail seal by the owner's ruling of 2026-12-01) and A7 the parity proof |
| M5 records and measurement | checkpoint | decision record 6a0cb4298; front render record 5ccb97789, deploy not shown; E1 to E3 29472d829 | R1 to R3: the learning-system work. E4 and E5 exist only on lane offline-experiments (8 commits, last 01d97eb99); lane decision-record holds 13 more unmerged commits |
| M6 voice pipeline | checkpoint | Fluid Speech Mini 165c0883e, claim C245 true; enrolment c06faebe0, 1aa1eef24, never run with microphone frames; Pro and the larger answering model on main, no phone proof found | V3 to V6 and V10: the app work. V11 is M1's X10 to X15 |
| M7 shipping the app | checkpoint; the app was approved 2026-11-25 | P1 to P6 through ed89268fa, caf05a3cc, 9671dea9f; P10 ab5a89564, 6f75635af; P12 45e1a28ea, a0c9e0147; P14 log retention a565d3065, ae79ae288; P13 purge 32820afa4 | P7 testers and P9 a release an agent runs: the app work. Whether the retention job or the purge ever ran: not determined |
| M8 podcasts and providers | checkpoint; nothing built | none | O0 the podcast worker: the service work. O3 "after the free month" is dated 2026-12-04 |
| M9 Autoradio in the desktop | superseded by the plan's desktop work | none | the plan, 1.5 |

## Found on the way, and not acted on

- **Results that exist only on a lane.** The offline experiments E4 and E5,
  which include the recommended context recipe for the capture desk, are on
  `origin/lane/offline-experiments` and not on main.
- **Two claims never settled.** C244 and C249 in the old ledger, for G1 and
  G2, are past their settle-by dates.
- **A date.** M8's O3 says to revisit provider cost "after the free month",
  2026-12-04.
- **The architecture page lags** on the decision record ("built, not
  deployed") and was stale on account deletion, corrected the same day.

## Not determined

Deployed proof for G1, G2, the decision record, log retention and the
removed-computers sweep; whether the sweep, the purge or the log job were
ever run on Node B; M1's P1 label carry and R1; which commit delivered the
Pro speech model and the larger answering model; whether the owner's
passkey proof for Android has been done.
