---
date: 2026-12-08
title: A computer on a site that is neither up nor proven down for five looks fails a unit
class: red
---
What: home's `SiteWatcher` counts, per computer placed on a site, the consecutive looks at which the site neither says it runs nor proves it down (status unknown, the site not answering, no endpoint); one up or proven-down look clears it. At `SiteUnsureLooks` = 5 (the watcher acts on two looks; a site controller's restart for a deploy takes about one) vmctl's `/health` carries `site_computers_unsure`, `GET /internal/vmctl/site-computers/unsure` lists them (computer, site, epoch, looks, why), and the watcher logs `SITE-COMPUTER-UNSURE` once. New in `nix/choir-home.nix`: `go-choir-site-computer-unsure.service`, a oneshot on a one-minute timer that runs `scripts/node-b-site-computer-unsure` and fails while the count is above zero, naming the computers; the host alert sweep mails a failed unit, as for `go-choir-cold-move-stuck`. Tests: `internal/vmctl/site_unsure_test.go` and `scripts/test-node-b-site-computer-unsure.sh` (in `scripts/gates`), failure lists in their headers.
Why: `docs/problems/a-deploy-left-a-computer-on-a-site-down-and-nothing-brought-it-back-2026-12-08.md`: a computer was in this state for two and a half hours and no unit failed, nothing was mailed; home logged a refused resume every two minutes.
Proof: not proved on a host. The script test (19 checks) and the Go tests pass locally; the nix evaluation of both systems is the lead's to run. Deployed proof owed: on the drill computer, an untracked VM process left on the site shows `site_computers_unsure` of 1 after five minutes, the unit fails and the sweep mails, and it recovers when the process is ended.
Replaced: nothing; only a log line and a refused resume said so.
Undo: revert. The unit, the route and the health field go away.
