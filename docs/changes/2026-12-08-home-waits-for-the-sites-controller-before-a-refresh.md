---
date: 2026-12-08
title: Home waits for a site's controller to take the release before it refreshes a computer there
class: red
---
What: the site's status carries `controller_commit`, the commit stamped into its vmctl binary (`SiteConfig.ControllerCommit`, `cmd/vmctl/site_mode.go`). `Mover.RefreshInPlace` (home's watcher and the operator's call both) refuses with `ErrSiteFollowing` (409, nothing stopped) when home can name its own stamped build (`Mover.HomeCommit`, `buildinfo.Commit`; unset or `local` compares nothing) and the site's controller reports another build or none. The watcher logs "refresh waits" once and asks again each tick. Restarts of a computer the site proves down never wait, so a site that never follows still gets every restart and no refresh; the refresh was already refused for a site that does not boot home's guest release. Tests: `site_follow_test.go` (failure list in its header).
Why: `docs/problems/a-deploy-left-a-computer-on-a-site-down-and-nothing-brought-it-back-2026-12-08.md`. The site holds a release before its controller restarts onto it (its own follow of the deploy); home's refresh came between the two and the restart cut the start. The guest release id cannot tell them apart, the controller's own build can.
Proof: not proved on a site. Local: the new tests (they fail on the old code: the refresh went ahead) and the whole `internal/vmctl` suite. Deployed proof owed: a deploy that reaches both hosts leaves the site's refreshes to after its controller restarts (the watcher's "refresh waits" line, then "refreshed"), with no refresh in the window between the site holding the release and its controller restarting. The first deploy that carries this finds a site controller that reports nothing, so its refreshes wait until the site follows once.
Replaced: a refresh that went ahead as soon as the site held home's guest release.
Undo: revert. The refresh no longer waits for the site's controller.
