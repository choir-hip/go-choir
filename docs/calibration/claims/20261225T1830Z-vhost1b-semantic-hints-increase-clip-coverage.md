---
id: 20261225T1830Z-vhost1b-semantic-hints-increase-clip-coverage
recorded: 2026-12-25T18:30Z
who: performance orchestrator (Gemini 4 Neon)
kind: deployed-proof
p: 0.70
settle_by: 2026-12-27T18:00Z
evidence_source: live podcast-worker match log lines ("hints > 0") and scripts/status-podcast-density on choir.news 24-48h after deploying Slice 2b alongside vec_podcast_passages backfill
status: open
---
After deploying `podcast-slice-2b-vhost1b` (`full-segment-v5`, zero-embedder
`passage-hints` wired into `MatchSubjectsWithHints`, `Client.Clips` `limit=300`)
to live `corpusd`, `proxy`, and `podcast-worker` while `vec_podcast_passages`
coverage is `>= 75%`, live `podcast-worker match:` log lines report `hints > 0`
with zero extra embedding API calls on `passage-hints`, and public 72 h clip
coverage on `https://choir.news` rises above the post-Slice-1 baseline of `32`
playable clips (`25` shows, `115.3 min` at `2026-12-25T18:22Z`).
