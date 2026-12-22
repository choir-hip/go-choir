---
date: 2026-12-22
title: a script deploys, checks and rolls back the Exact Web site
class: yellow
---
What: `scripts/deploy-exact-web` installs a `scripts/build-exact-web` output as `/var/www/go-choir/exact-current` over ssh, keeping the build it replaced as `exact-previous`; `--rollback` exchanges the two. It refuses a build with a missing page, a bad `routes.json`, no `.wasm` or `.plan`, any symlink or a `--local` base, and an upload whose file count, size or hashes differ. After a swap it reads `/exact/`, a page address, a `.wasm`, a `.plan` and `/` and compares the two pages with the build. No service restarts and `frontend-current` is not touched.

Why: The proxy already serves `/exact/` from that directory, and nothing installed a build there.

Proof: `scripts/deploy-exact-web --selftest`, offline, against temporary directories, a stand-in `ssh` and a local HTTP server. Not proved: a run against Node B or choir.news.

Replaced: Nothing.

Undo: `git revert` the landing commit. An installed build is undone with `--rollback`; a first install has no previous build and is undone by removing `exact-current`.
