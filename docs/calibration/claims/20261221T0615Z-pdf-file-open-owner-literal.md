---
id: 20261221T0615Z-pdf-file-open-owner-literal
recorded: 2026-12-21T06:15Z
who: lead
kind: landing
p: 0.90
settle_by: 2026-12-22T06:15Z
evidence_source: deployed POST /api/texture/files/open on staging for Imported documents/Overnight Campaign Briefing 2026-12-20 2.pdf returning HTTP 201/200 with a non-empty doc_id and current_revision_id after Main CI and Node A guest refresh
status: open
---
After landing the RED owner-literal Texture revision fix and refreshing the owner's computer on Node A, `POST /api/texture/files/open` for `Imported documents/Overnight Campaign Briefing 2026-12-20 2.pdf` succeeds with HTTP 201 (and HTTP 200 on immediate reopen) instead of HTTP 500 `failed to create aliased initial revision`.
