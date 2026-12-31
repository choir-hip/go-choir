---
id: 20261231T0612Z-wal-maintenance-bounded-starvation-relief
recorded: 2026-12-31T06:12Z
who: gemini-4-neon
kind: landing
p: 0.8
settle_by: 2027-01-02T06:12Z
evidence_source: GitHub Actions CI + live Paper /api/runtime/observability showing wal.maintenance.resets >= 1 and wal_bytes <= 256 MiB after deployment and during K23 cold-pack retirement, with scripts/check-live-paper-health exit 0
status: open
---
CI will pass and the deployed worker will reset Paper's WAL at least once
during K23 cold-pack retirement. Verify the reset count and WAL size in the
same observation and confirm live Paper health.
