---
id: 20261225T1301Z-logged-out-autoradio-no-repeats
recorded: 2026-12-25T13:01Z
who: exact-textures-rlm-orchestrator
kind: landing
p: 0.85
settle_by: 2026-12-26T18:00Z
evidence_source: CI run on lane/autoradio-logged-out-learning and staging /exact/ check showing >= 50 consecutive logged-out segments with 0 repeated canonical routes and persisted app:/data/radio-taste.json score shift after skip/play
status: open
---
After `lane/autoradio-logged-out-learning` lands and `/exact/` is rebuilt from it, logged-out Autoradio listening advances past 50 consecutive segments via `next_cursor` and Magazine deepening with zero repeated canonical routes (including across reload), and skipping/playing segments updates `app:/data/radio-taste.json` and reorders subsequent unseen stories.
