---
date: 2026-12-31
title: K23 C4 expands historical guest packs and corrects Paper freshness
class: red
---
Standing: built | kind: happened | settled-by: local regression tests, live Paper proof pending

Failure list before implementation

- A row cutoff or pack boundary separates immutable label versions, hiding
  later versions from the reader that stops at the first gap.
- A pending check disappears, or a judged replay refuses after check retirement.
- A short CLI cutoff expires active receipts, or the last story hides a newer middle story.
- Export or tape validation rejects an audited historical kind, or accepts a guarded kind.
- A verified pack fails to restore the same logical object offline.
- Retirement leaves objects, bodies or keys behind, differs on replay or
  invalidates a warm WorldMachine cache for unrelated rows.
- A pinned three-hour-old lead hides a two-minute-old publication when
  Choir Desk requests only the first story.

What: Guest export and tape validation share the list of eligible kinds.
`choir-cold-tier guest-packs` enforces `--min-age >= 168h` for the five
additions below. The default remains 720 hours. Keep the cutoff beyond
both the retry window and the calibration history still needed.

- `choir.capture_label` has had zero live writers since WM11. Readers start
  at v1 and stop at the first gap. Export requires a nonempty string
  `capture_id` and `MAX(updated_at) < cutoff` per owner, computer and capture.
  Each chain stays in one pack and one retirement batch (256 objects at most).
  A chain too large for the object or byte budget fails export.
- Retire `choir.citation_check` **before** `choir.support_verdict`. A check
  must be old and have a verdict for the same owner, computer and pair
  with `updated_at < cutoff`. Pending checks and recently judged pairs stay
  live. During the interval between retirements, `planSupportVerdicts`
  reads the verdict first so a replay remains a memo hit. New judgements
  still require a listed check.
- Retiring `choir.inbox_command` and `choir.decision_record` removes the
  corresponding replay deduplication evidence. Late retries can repeat work.

Why: Choir Desk takes the newest update across the first 50 stories because a
pinned lead can predate the latest publication.

Proof: Local tests cover scope rejection, verified export, offline restore,
tape replay, key and body cleanup, cache retention, chain boundaries,
memo replay, the CLI age floor and a fresh story between two older ones.
Live C4 savings remain unproved under claim
20261231T0550Z-k23-c4-pure-age-cold-pack-kinds.

Replaced: Two five-kind lists and a front request limited to one story.

Undo: Stop submissions and revert before the first new-kind retirement.
After an append, preserve replay validation for recorded kinds, restrict
new exports and submissions, and recover archived objects offline.
