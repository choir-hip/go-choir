---
date: 2026-12-05
title: a computer on a site gets a new release in place
class: red
---
What: a refresh in place for a computer that runs on a site. The site gains a planned stop that leaves no stop floor (the guest writes its planned-restart marker first; a busy guest is refused unless overridden), and home starts the computer again in place, which boots the release the site holds. The operator calls `POST .../move/refresh`; home's site watcher calls it for an idle computer that runs an older release than home's once the site boots home's release, once for each release. The site's status now names the release a guest runs, and the site keeps it in its own record across a controller restart.
Why: a deploy did not reach a computer on a site; it took a move away and back. Record: docs/problems/a-computer-on-a-site-gets-no-releases-and-no-restart-2026-12-05.md.
Proof: unit tests; on staging at 22:27 UTC the operator's call refreshed the drill account's computer and the watcher refreshed four more on Node A, all answering afterwards. The drill computer was refreshed twice (it boots the layered release, and "behind" compared it with home's release id); the site now reports the release a boot of each computer would use and the comparison is against that. That fix is not proved on staging until claim 20261205T2305Z-a-layered-computer-on-node-a-is-not-refreshed-again settles.
Replaced: nothing delivered a release to a running computer on a site.
Undo: revert.
