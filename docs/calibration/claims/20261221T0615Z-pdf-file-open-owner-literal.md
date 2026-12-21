---
id: 20261221T0615Z-pdf-file-open-owner-literal
recorded: 2026-12-21T06:15Z
who: lead
kind: landing
p: 0.90
settle_by: 2026-12-22T06:15Z
evidence_source: deployed POST /api/texture/files/open on staging for Imported documents/Overnight Campaign Briefing 2026-12-20 2.pdf returning HTTP 201/200 with a non-empty doc_id and current_revision_id after Main CI and Node A guest refresh
status: settled
settled: 2026-12-21T07:00Z
outcome: true
evidence: Main CI 50744024136 deployed dd75ac0e3 to Node B and Node A refreshed computer-03335285269bdba4f94377e56879f9e6 to release vvmvwx6b5lmjj2y7pnh1rhnz6qamf93c; live POST /api/texture/files/open for Imported documents/Overnight Campaign Briefing 2026-12-20 2.pdf returned HTTP 201 (created=true, doc_id=164f6e6e-a013-4d6f-8e6a-82711dd83a56, current_revision_id=123efb58-28ee-4e82-b212-84b2801c5907) on attempt 1 and HTTP 200 (created=false) on immediate reopen
brier: 0.01
---
After landing the RED owner-literal Texture revision fix and refreshing the owner's computer on Node A, `POST /api/texture/files/open` for `Imported documents/Overnight Campaign Briefing 2026-12-20 2.pdf` succeeds with HTTP 201 (and HTTP 200 on immediate reopen) instead of HTTP 500 `failed to create aliased initial revision`.
