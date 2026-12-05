---
date: 2026-12-05
title: home restarts a computer that died on a site
class: red
---
What: home's vmctl looks once a minute at every computer simply placed on another site. One the site proves down on two looks in a row, at the same placement epoch, is restarted in place by the same act the operator calls. A marked or moving row, a site that does not answer and a site that cannot say are left alone. After three restarts of one computer in an hour the watcher stops for it and logs SITE-COMPUTER-DOWN each minute.
Why: a site acts only on home's instructions, so a computer whose guest crashed or whose site rebooted stayed down until an operator called the restart. Record: docs/problems/a-computer-on-a-site-gets-no-releases-and-no-restart-2026-12-05.md.
Proof: unit tests; on staging, the drill account's computer was killed on Node A with no call made and answered again 90 seconds later, restarted by the watcher at an unchanged placement (claim 20261205T2105Z-the-watcher-restarts-the-drill-computer-with-no-operator-call, settled true).
Replaced: nothing restarted a computer on a site without an operator.
Undo: revert.
