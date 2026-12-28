---
date: 2026-12-28
title: Source context in the clean reader
class: orange
---

Why: A citation with only a domain for a title offered little
reason to open it.

What: Both readers now use the same pure text formatter. The
clean Web reader shows the published excerpt under a real title or uses
its opening as the title and shows the remainder once.

Proof: Before extraction the fixture returned news.example as the title.
Afterwards 129 Exact 2 reader tests, 16 clean client tests and 53 offline
Chromium checks passed. See [the run](../evidence/exact3-clean-journey-2026-12-27/source-context-20261228.log).
Static build warnings remain. Device accessibility and live routing are unproved.

Replaced: The domain fallback and title-only card. Citation ordering and
destination filtering stay in the client. No production route changes.

Undo: Revert the change.
