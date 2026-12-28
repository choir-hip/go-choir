---
date: 2026-12-28
title: Cited sources in the clean Exact 3 reader
class: orange
---

What: The reader now labels its own permalink Article and shows distinct cited
external HTTPS links in reference order with the actual destination host.
It rejects credentials and invalid URLs. Sources are optional, tied to the
resolved article and use a separate tab.
Why: Previously the reader only showed
its own route as Source, leaving the evidence inaccessible.

Proof: The first build broke the fixture without references. Optional reference
fields restored it. The static build emitted nine files and 123 warnings.
All 14 Bun tests and 52 offline Chromium checks passed, including opening
a fixture destination with no opener and retaining the original article.
See [the run](../evidence/exact3-clean-journey-2026-12-27/reader-sources-20261228.log).
No live navigation, device, HTTP-only citation, inline anchoring, related
story or background playback proof. No route change.
Replaced: The permalink-only footer.
Undo: Revert this change.

Follow-up review found the array order can differ from reading order.
Sources now show the API citation numbers, preserving gaps and grouping
numbers for duplicate destinations (including www, fragment and trailing
slash variants). Unnumbered entries follow in response order. Links explicitly
request noopener and noreferrer. The new numbering test failed first. All
15 Bun tests and 52 offline browser checks then passed, including a blank
referrer and no opener. Local replay of the seven pinned public responses
from front-new-pairs-20261228.md matched all 15 expected HTTPS links in order.
See citation-order-20261228.log. Internal stories, related links, excerpts and
non-HTTPS sources remain outside this change. Revert both commits to undo.
