---
id: 20261225T1720Z-podcast-matcher-v4-raises-clips-per-story
recorded: 2026-12-25T17:20Z
who: performance orchestrator (Gemini 4 Neon)
kind: deployed-proof
p: 0.75
settle_by: 2026-12-26T18:00Z
evidence_source: read-only SQL/status-podcast-density query on live choir.news 24 hours after podcast-worker deploys full-segment-v4 (and Slice 1 raised caps), measuring public 72h front max clips per story and share of stories with >3 clips plus clipped episodes published >6h after story update
status: open
---
After deploying `podcast-slice-2-matcher-vectors` (`full-segment-v4`, `PerStory: 6`,
`After: 48h`, `TopK: 24`) alongside Slice 1's raised server/programme caps to
live `podcast-worker` and waiting 24 hours, a read-only check on `choir.news`
shows at least one front story carrying `>= 4` clips (`max clips per story >= 4`,
up from the hard cap of `3` on 2026-12-25), at least one accepted front clip
from an episode published `> 6 h` after its story's last update (isolating
`After: 48h`), and total public 72 h clips above the 2026-12-25 baseline of
`42` clips (`160.1 min`).
