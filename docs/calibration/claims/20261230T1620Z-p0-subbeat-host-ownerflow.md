---
id: 20261230T1620Z-p0-subbeat-host-ownerflow
recorded: 2026-12-30T16:20Z
who: gemini-4-neon
kind: landing
p: 0.90
settle_by: 2026-12-30T22:00Z
evidence_source: GitHub Actions CI run plus live Paper console log showing subbeat ReportPacket accepted by research-host:<slug> without disclosure_refused, fresh story published, and scripts/check-live-paper-health exit 0
status: open
---
Extending OwnerFlow to matching research:subbeat:<slug> -> research-host:<slug>
eliminates disclosure_refused on subbeat Research reports on live Paper,
restores story publishing within 15 minutes of deploy, and clears P0 alert
paper:publish_stale (scripts/check-live-paper-health exit 0).
