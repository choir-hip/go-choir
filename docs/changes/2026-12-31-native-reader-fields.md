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

The first simulator pass displayed the reported version 4 body on iPhone
and iPad, but audio advanced after about 18 seconds. The speech lookup
had a separate browser fetch and silently fell back to the summary.
The deck now requests the same pinned resource as Reader and uses shared
paragraph extraction for the current item and two successors. Reject an
unrelated route, revision or withdrawn publication. Accept missing optional
span metadata and legacy documents. Open-ended diagram projections use a
ticketed send for the exact version and projection. Keep Web Settings type
unchanged and size mobile paint with the controls. Full audio proof pending.

The Web staging pass removed the existing reading class from three
account deletion paragraphs. The original palette labels used system
type. Check both cases against the generated Web and mobile contracts.

Exact Web refused the whole nested Reader document as a narration list
argument at depth 33. Pass only the fields speech consumes. The iPhone
simulator played the reported story for 91 seconds and advanced to the
next after the first full text fetch.
