---
id: 20261224T1710Z-a-host-only-deploy-leaves-the-paper-running
recorded: 2026-12-24T17:10Z
who: claude-opus-5-6
kind: deployed-proof
p: 0.85
settle_by: 2026-12-31T17:10Z
evidence_source: the Paper's fc-config.json time and ring-walk-history.jsonl on Node B, and scripts/check-live-paper-health
status: open
---
The first deploy after vmctl compares guest content is live (not that change's own
deploy, whose content differs) that moves the guest image link while the
release's `content_digest` stays the same leaves the Paper's VM boot time where
it was for 30 minutes after the deploy ends, its ring walk completes, and
`scripts/check-live-paper-health` exits 0. False if any of the three fails; an
unrelated crash or operator restart in the window moves the test to the next
such deploy.
