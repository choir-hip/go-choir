---
id: 20261227T0101Z-asked-capture-order-regression-red-then-green
recorded: 2026-12-27T01:01Z
who: deepseek
kind: runtime
p: 0.9
settle_by: 2026-12-28T12:00Z
evidence_source: lane CI runs on the test-only checkpoint and on the follow-up source-fix commit
status: open
---
On pinned base e3ad8eaa150976e6e31dcc363f9c119b289c5e2f the deterministic
asked-capture regression tests fail in lane CI with no runtime edit: the first
event flush between `choir.Read`'s `OnCaptured` callback and the
corroboration worker completion resolves a found page unasked (minting a rival
event because the asked event is outside the recent slot), and a terminal/
settled asked generation does not stop the early callback from queuing the
page. Ordinary research still queues and ingests, and world-machine ingest is
observed on the early callback in both tests. After the follow-up fix that
preserves ingest and defers only asked event-layer routing until completion
revalidation (plus the reviewed ready-list producer handling), both tests pass
and ordinary research remains queued/ingested.
