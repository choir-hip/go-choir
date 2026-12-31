---
date: 2026-12-31
title: Front editor controls the continuing program through accepted decisions
class: red
---
What: Extend the guest decision and platform request with optional Front program parameters.
Why: The editor can currently submit pins and forecasts but has no way to maintain category weights or a temporary lead.
Proof: TestLiveNewsroom passed with an HTTP replay against a local test server
and warm and replacement worker reads. TestFrontProgramHistory passed across
an inbox page, rejection and reset. TestFrontProgram and the publisher receipt
and editor continuity tests passed with Go 1.26.10. No staging proof.
Failure cases include invalid multipliers, noncanonical sections, an unselected or unbounded lead, Beat authority, lost policy on export or retry, mutable aliases, and rejected or pending decisions leaking into warm or cold reads. Omitting the field must preserve policy without rewriting history. An explicit empty object must reset it.
Replaced: Entry-only editorial control. Entries and existing nomination checks remain required.
Undo: Revert the guest change together with the protocol and server change. Preserve recorded decisions.

The guest sends only the submitted program. A missing program leaves the
decision digest and legacy JSON unchanged. The existing revision-bound
ReadDoc view adds a Front-only first line with the accepted parameters.
When the latest decision omits them, the guest searches earlier reports
through the applied cursor, skipping rejections. This can scan all Front
history on each cell until the first explicit policy. The stored Texture
and the cell's authority are unchanged. Expiry belongs to the Exact clock.
The server must inherit omitted parameters and enforce selection at runtime.

Platform integration. Store the editor's effective policy with each
internal version. Exact receives the category multipliers and absolute
lead deadline. The host binds the effective policy and omissions to the
input digest. The protocol lock moves to 32.3.0. TestFrontProgramControls
passed locally through PostgreSQL and the Rust evaluator, including
lead expiry, inheritance and explicit reset. No live proof.
