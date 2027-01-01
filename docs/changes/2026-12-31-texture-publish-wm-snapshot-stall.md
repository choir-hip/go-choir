---
date: 2026-12-31
title: Texture citation reads on a cold World Machine cache
class: orange
---
What: Texture finishes capture reads before resolving Choir stories. Both
paths borrow a warm snapshot without waiting. Cold reads use canonical IDs
for predictions and capture support, sparse keys in og_key_index for
revision candidates and event relations, and the existing Law L9 outlet rules.
There is no new DDL or boot-time index build. Writes maintain the keys inline.
Online validation backfills historical rows after the listener starts. Until
validation succeeds or if a read detects stale keys, the caller's three-second
story deadline bounds the scoped metadata query.

Why: A cold snapshot exhausted the capture deadline and delayed revision
commits. Graph edges may retire while the canonical records remain live.

Proof: Live Paper latency and online backfill time remain unproved.
TestEmitTextureColdCitations exercises a broken full loader and all three
citation kinds. TestWMProvenanceIndex checks scoped fallback, trusted
marks after reopen, indexed searches, inline updates and stale-key rejection.

Replaced: Synchronous full-scope snapshot acquisition on both citation paths.

Undo: Revert this change. The previous binary ignores the new key families.
