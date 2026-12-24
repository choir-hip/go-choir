---
id: 20261224T2250Z-own-story-corpus-transclusion-lands-zero-captures
recorded: 2026-12-24T22:50Z
who: exact-textures-orchestrator
kind: deployed-behavior
p: 0.7
settle_by: 2026-12-26T00:00Z
evidence_source: scripts/proofs/story-transclusion-corpus.py --base-url https://choir.news --limit 60 --ssh node-b --since <deploy_ts>
status: open
---
Within 24 hours of deploying Stage 1 of corpus-native own-story transclusion on
the Paper, at least 1 published story carries a `publication_span` own-story
citation (`references[].target_kind == "story"` and a `relies_on` edge to the
cited publication), AND `duplicate_own_story_web_captures` created since the
deploy timestamp is 0.
