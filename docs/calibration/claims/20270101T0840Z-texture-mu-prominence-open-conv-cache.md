---
id: 20270101T0840Z-texture-mu-prominence-open-conv-cache
recorded: 2027-01-01T08:40Z
who: codex
kind: deployed-proof
p: 0.85
settle_by: 2027-01-02T08:40Z
evidence_source: live Paper minute-eight goroutine profile, boot console and fifteen-minute story publication count on the deployed revision
status: settled
settled: 2027-01-01T11:55Z
outcome: true
evidence: Live Paper on 894707c8fb03 (Firecracker boot 09:32:23Z, autoputer start 09:32:50Z) had 0 goroutines in LoadWMForecastsByAuthor, commitTextureTurn mutex, or captureAssignmentView at minute 8, 0 conversation_head.open.v1 backfill lines, and published auto story pub-d4fac571 at 09:47:22Z (14m59s post-boot) plus Front desk v65 at 09:45:50Z.
brier: 0.0225
---
At minute eight after boot under live traffic, zero goroutines are blocked
in LoadWMForecastsByAuthor, on the commitTextureTurn mutex or in
captureAssignmentView. The console has zero conversation_head.open.v1
backfill lines and Paper publishes at least one story within 15 minutes.
