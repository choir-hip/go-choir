---
id: 20261230T1922Z-p0-unblock-subbeat-publish
recorded: 2026-12-30T19:22Z
who: gemini-4-neon
kind: landing
p: 0.90
settle_by: 2027-01-06T23:59Z
evidence_source: GitHub Actions lane/main CI run plus live Paper scripts/check-live-paper-health exit 0 (paper:publish_stale cleared, 0 orphaned research:subbeat:news round 17 stalls, fresh stories published within 30 min of deploy)
status: open
---

After landing and deploying the P0 subbeat Research publish-unblock fix, `research:subbeat:news` reclaims its orphaned open round 17 without manual intervention, subbeat Research desks deliver valid final `ReportPacket` recommendations (with evidence-derived corpus briefs), and `scripts/check-live-paper-health` returns `LIVE PAPER HEALTH: OK` (exit 0) with `paper:publish_stale` cleared.
