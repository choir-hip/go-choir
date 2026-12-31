---
date: 2026-12-31
title: Native Reader and Settings fields
class: orange
---
Why: Paper loaded but the native Reader called a browser-only fetch. Settings preview ink appeared against the current background because only the web host painted the palette. A blank Radio was also reported with the dock ready.

What: Bind the native Reader to Exact public reads and draw palette previews with shared Exact fields.

Replaced: Browser assumptions in the standalone client.

Proof: Pending simulator verification.

Undo: Revert the client change and ship a replacement build.
