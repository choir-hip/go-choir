---
id: 20270101T1050Z-prominence-front-recovery
recorded: 2027-01-01T10:50Z
who: codex
kind: landing
p: 0.82
settle_by: 2027-01-02T10:50Z
evidence_source: live Paper boot timestamp, published manifests, revision declarations, Front placements and scripts/check-live-paper-health exit status
status: open
---
During the first 20 minutes after the deployed Paper boot, every newly
auto-published story version with declared prominence_horizons will have
non-null manifest prominence. At least one such story will rank on Front
and scripts/check-live-paper-health will exit 0 within those 20 minutes.
Compare every qualifying revision with its publication version.
