---
date: 2026-12-27
title: Constrain restore journal cleanup and preserve installed state on rollback refusal
class: red
---
What: Separate verification of the current swap from boot recovery. Refuse orphan backups without live state. Validate existing catalog markers before DDL and initialize fresh schema and markers in one transaction. Boot and recovery derive staging paths from the selected store. Reject alternate staging, backup and live paths or unknown journal phases before mutation. Verify the original main file before replacing the staged database with one rename.
Why: Reopening the live handle rolled back a successful installation and catalog startup rewrote unknown schemas. A malformed journal redirected cleanup to an unrelated test file. A missing original backup also caused rollback to remove the installed state before refusing.
Proof: Verified the live restored row and sequence 7, orphan backup refusal, and byte preservation on four incompatible catalog fixtures. Full historycatalog and historyread packages passed locally. Journal path and missing backup failures reproduced on disposable local stores before correction. Focused store and autoputer restore, boot crash matrix and projection base tests passed after both fixes. No live activation, power-cut proof or independent acceptance. The protected boundary is guest snapshot installation and recovery. No change to tape authority or sourcing policy.
Replaced: Partial path checks and unlink-before-rename rollback in the unpublished storage branch.
Undo: Revert this change with the unpublished branch before any activation. No production migration occurred.

The yellow receipt-order test now follows Open through restore recovery into the receipt helper. The focused guard and full uncached internal/store suite passed locally (173 seconds for the package). This test-only change leaves runtime behavior unchanged.
