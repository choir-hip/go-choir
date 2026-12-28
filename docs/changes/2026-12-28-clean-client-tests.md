---
date: 2026-12-28
title: Include the clean Exact client in shared-code checks
class: yellow
---
What: Select the mobile test job on Autoradio3 and build-exact3-web
changes. Run both Bun suites in its existing shared-code step. Include
the build script in the local archive for the packaging contract.
Why: The clean reader alone produced mobile=false and the landing
fallback skipped both new inputs.
Proof: The classifier suite, all 36 fallback self-tests and the workflow
contract suite passed locally. Browser fixtures stay in preview publication.
Replaced: Shared-code checks covering the older client alone.
Undo: Revert the CI and fallback change together.


Run 52313974928 identified missing security review trailers on the gate
files. Independent review classified this as a gate change. The additional
suite changes no guest authority or epoch. The follow-up covers that SHA.

The combined local scratch check at 5708a5736e with Bun 1.4.2 reported
3,862 passes and six skips in AutoradioLab and 19 passes in Autoradio3,
with no failures in either suite.

