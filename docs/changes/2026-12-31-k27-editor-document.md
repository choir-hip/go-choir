---
date: 2026-12-31
title: Bind Front and Beat REPLs to their accepted edition
class: red
---
What: A newsroom editor reads its accepted local index with choir.ReadDoc().
BodyDoc and SourceEntities are immutable JSON strings. The existing worker
retains the document while each cell closes its own access. The runtime checks
the applied decision and document scope on each cell, sending the full
document to the worker only on first use or revision change. A fresh worker
recovers the edition from the applied decision. Owner and computer partition
editor sessions. Story turn bases remain separate.

Why: The warm Front worker kept a variable but lost its page. See
[the failure list](../problems/k27-editor-workspace-2026-12-31.md).

Proof: TestLiveNewsroom reproduced the missing revision, then passed on Front
and Technology across two runs and replacement workers. TestEditorDocumentContinuity
checks body omission on warm transport, changed revisions and clearing.
No staging proof yet. The local index contains story pins. Platform-added
child links, independent three-cast writes and direct edition editing remain
open. The guest still reads the accepted revision from storage on each cell.

Replaced: An empty ReadDoc binding on the records path for these editors.
Undo: Revert the change. No persisted format or publication changes.

Desk protocol 32.1.0 adds the two optional DocSnapshot strings. The
extractor classified exactly these additions as minor. Lock comparison
against origin/main and the deskprotocol package tests passed locally.

Recovery after review. A failed storage read, an archived or unscoped document,
a missing cached revision or an oversized edition now yields an explicit
unavailable notice in ReadDoc with no revision, body or turn base. The
desk can still use Records and retry on a later cell. Store read failures
set editor_document to unavailable on the cell event. Identity conflicts
remain hard errors. A genuinely new edition returns an empty snapshot.
The stale-reference and oversized-document tests failed before this fix.
The public Front version 5 incident is recorded in the linked problem.
This change alone cannot expose other Beats' outstanding nomination refs.

Editor stdout now uses the accumulated untrusted labels even when the
cell prints only ReadDoc or retained values. The existing exact Help text
exception remains. A cold Front ReadDoc-only cell reproduced the absent
data envelope before the change.

The ReadDoc-only regressions passed on both workers. A document in the
64 KiB transport reserve also displaced a repair record in the first
implementation. Use the fitting limit when deciding to omit that document.
