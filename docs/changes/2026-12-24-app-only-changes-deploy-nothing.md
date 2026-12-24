---
date: 2026-12-24
title: a change only to the phone app, Exact Web source or the gate runner deploys nothing
class: red
---
What: `.github/scripts/deploy-impact-classify` ignores `mobile/` and the gate
runner's own files (`scripts/gates`, its selftest and its lists). When the guest
digest cannot be computed, the classifier now says so in its explanations. The
two CI diffs that feed the classifiers list a moved file under its old name too.
`scripts/land-queue` stops waiting for staging when nothing from the deployed
commit to the landed one is deployed.

Why: `mobile/` was an "unknown deployed path", so every push of app code deployed
the frontend and the host system and restarted vmctl on Node B, with nothing in
them changed. On 2026-12-24 at 16:49Z such a deploy also restarted the Paper:
the deploy step skipped the refresh, but the host deploy moved the guest image
pointer and vmctl's sweep on Node B compares release ids
([record](../problems/a-deploy-with-no-guest-change-refreshed-every-node-a-computer-2026-12-08.md)).
The web build ships by `scripts/deploy-exact-web` and the phone
builds from the Mac. A digest that failed on a developer's machine looked like a
real verdict that the Paper would restart: two readers of the same lane reached
opposite answers on 2026-12-24. Without the other two parts, a file moved from
a deployed folder into `mobile/` would stay live, and the queue would wait an hour
for an app landing and report failure (both found in review).

Protected surfaces: deploy routing. Every other path keeps its class, also
in the same push. An app-only push leaves the deployed commit as it was; the next
deploy compares from there.

Evidence class: local tests, and reading every source filter in `flake.nix` and
`nix/`: each takes in named folders only, none of them `mobile/`.

Proof: `.github/scripts/deploy-impact-classify-test`; it also fails if a nix file
starts to name `mobile`. `scripts/land-queue.test.sh`, "a landing that deploys
nothing". Not proved: a landed app-only push that skips the deploy.

Replaced: the conservative rule for unknown paths, for these paths only.

Limits: many other developer scripts are still unknown paths, and a deploy
that switches the host's NixOS system still restarts the Paper, whatever changed. Most Go tests, and the frontend tests, that read files under `mobile/` are
still not run for a change only to those files, as before (`app.json` does run
the Go tests). An app landing can show as "not on staging" in `scripts/system_briefing.py` until the next deploy.

Undo: `git revert`.

Heresy delta: discovered 1 (a failed digest looked like a verdict), introduced 0,
repaired 1.
