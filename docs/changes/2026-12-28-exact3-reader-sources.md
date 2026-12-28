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

Replay from the repository root on the retained offline sample. The probe
checks the seven version permalinks and response byte hashes before comparing
the browser destinations with the published reading order. Set STATIC_WEB to
the static output of mobile/Autoradio3/build-web.sh and FRONTEND to the
installed frontend directory. The raw responses stay outside Git. Refreshing
from the public API may change response bytes even for a pinned article.

```sh
export SAMPLE="$HOME/.local/share/choir/observations/paper28-1055"
node --input-type=module < docs/evidence/exact3-clean-journey-2026-12-27/pinned-sources.mjs.txt
```

### Headline identity

For an empty or whitespace-only publication title the reader takes a
same-route headline from the listing or queue, then “Untitled story”.
Previously the on-air title could identify unrelated text. The empty-title
row 14 case failed against the previous build and passed in the full offline
Chromium suite. All 19 Bun tests passed. Public incidence is unknown.
Revert this client change to undo.

### Open the published revision

The article footer now provides a browser link to the displayed version
instead of only printing a path. A single public Texture slug, a positive
integer revision and the corresponding exact permalink must agree. Open in
a separate tab with opener and referrer isolation. The link can also be
copied using browser controls. No clipboard permission or native share API.
Other slug forms stay plain text.

All 20 Bun tests and 105 offline Chromium checks passed. A public front
permalink returned HTML with HTTP 200 at the same address. The public
browser check compares the link with the displayed path and requested
story. Revert this client change to remove the link.

The first version omitted Unicode letters and numbers that the platform
slugifier permits. A mixed-script slug failed before the correction. The
revised helper passes 20 Bun tests and the 106 offline Chromium checks
include a mismatched revision with no link.

At 14:56 UTC the isolated /exact3/ preview served 22ea306756. Both
Chromium and WebKit matched the link to the public story path and
revision. [Selected release output](../evidence/exact3-clean-journey-2026-12-27/live-vl-20261228.log).
This does not verify every slug or device. Roll back the preview with
`scripts/deploy-exact-web --site exact3 --rollback`.

The reader now links to the previous published version when the server
identifies one for this revision. A missing revision can return 404, so the
reader follows the published sequence and never guesses by subtracting one.
Previously only the current version had a link. All 21 Bun tests and 107
offline Chromium checks passed, including a jump from version 4 to 2.
Live history navigation remains unverified. Revert the history change and
republish the preceding preview to undo it.

At 15:12 UTC the [isolated preview](../evidence/exact3-clean-journey-2026-12-27/live-ph-20261228.log)
served 3004579070. The Paper health checks passed before and after publication.
On one [public article](../evidence/exact3-clean-journey-2026-12-27/live-history-20261228.log)
Chromium and WebKit followed version 13 to the server's previous version 12.
The original reader stayed visible. The new tab had no opener or referrer
and a separate GET returned HTTP 200. The nonconsecutive case remains
fixture-only. Simplex took 28–123 ms from click to two frames across ten
samples. No physical phone timing was measured.

### Cited Autopaper stories

The Exact 3 reader now includes cited stories alongside external sources when
the canonical public address and bare story route agree. It skips the open
story and opens other publications in isolated tabs with their original
citation marks. The external-only filter failed the mixed Unicode fixture.
All 25 Bun tests passed after the change. Browser and live proof pending.
Revert the reader change and republish the prior preview to undo.

Published and verified 5684c7aa32 with scripts/publish-exact3-web. The 129
offline Chromium checks passed. Public Chromium and WebKit passed the theme
and navigation checks. No matching citation appeared in a sample of 25 live
resolves. The public probe substituted references in a real resolve, then
followed the link to the second public story in both engines. This leaves
naturally occurring citation coverage open. See live-cite-20261228.log and
cite-probe-20261228.* in docs/evidence/exact3-clean-journey-2026-12-27.
Run the saved script with Node, FRONTEND pointing to the installed frontend
and the full deployed SHA as its first argument. Roll back the preview with
`scripts/deploy-exact-web --site exact3 --rollback`.
