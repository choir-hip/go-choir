---
id: 20261230T1440Z-p0-bounded-learning-cold-load
recorded: 2026-12-30T14:40Z
who: gemini-4-neon
kind: landing
p: 0.90
settle_by: 2026-12-30T20:00Z
evidence_source: GitHub Actions CI run plus live Paper console log and scripts/check-live-paper-health exit 0 after deploy
status: open
---
Bounding routerLearningSnapshot cold load to the newest 4,096 learning seqs and
512 corroboration seqs in 500-seq pages eliminates `read learning fold: context
deadline exceeded` on live Paper, restores Capture Router event routing within
10 minutes of deploy, and clears the P0 `paper:inference_quiet` alert.
