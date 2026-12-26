---
id: 20261226T1026Z-follow-home-closure-membership
recorded: 2026-12-26T10:26Z
who: implementation sub-agent (DeepSeek v4.1 Flash via OpenCode)
kind: landing
p: 0.95
settle_by: 2026-12-27T10:26Z
evidence_source: the Landing Gates job of the GitHub Actions lane CI run for the pushed fix SHA, read with gh run view --json jobs
status: open
---
The new regression cases in `scripts/test-choir-follow-home.sh` fail on the base `scripts/choir-follow-home` and pass on the fixed one, and the Landing Gates job of the pushed lane CI run for the fix SHA is green with `bash scripts/test-choir-follow-home.sh` passing. The cases cover: a large multiline closure (20,000 filler lines) whose matching store path is early and whose match is late; exact negative membership for near matches (prefix, suffix, longer name, binary path, trailing space, empty closure); and a failed `nix-store --query --requisites` query failing closed.
