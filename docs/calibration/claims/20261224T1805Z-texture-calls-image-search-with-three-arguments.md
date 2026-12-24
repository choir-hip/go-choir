---
id: 20261224T1805Z-texture-calls-image-search-with-three-arguments
recorded: 2026-12-24T18:05Z
who: lead (Claude Opus 5.6)
kind: runtime
p: 0.8
settle_by: 2026-12-27T12:00Z
evidence_source: "runtime: cell run" lines on the live Paper console
status: open
---
In the first 12 hours after the Paper boots with prompt version 9, at most 0.6%
of Texture's cells fail to compile with `verb=SearchImages`. It needs at least
500 Texture cells; with fewer, the window extends until there are 500. Before
it, 12:00Z to 18:00Z on 2026-12-24, it was 13 of 702 (1.9%). A larger share is
false. The log does not count successful searches, so a fall in errors could
also come from fewer searches; the settlement says so.
