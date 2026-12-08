---
date: 2026-12-08
title: Node B stops declaring choir-ip.com; the redirect lives at Cloudflare
class: orange
---
What: `nix/choir-home.nix` no longer has the Caddy virtual host `choir-ip.com` (a permanent redirect to `https://choir.news{uri}`) nor its entry in the exported edge `hosts` table; `nix/choir-host.nix` loses the `redirect` branch of `hostBlock`, which only that host used. The evaluation tests assert that Node B and the stand-in declare no virtual host and no ACME certificate for the name (`scripts/test-home-role-eval.py` F8, `scripts/test-host-module-eval.py` H4). Docs corrected: `docs/node-a-shared-host.md`, `docs/platform-os-app-state.md`.
Why: the owner had the DNS changed at Cloudflare (owner: "use the Cloudflare CLI, cf"); the name now answers with a 301 to `https://choir.news`, path and query kept, at Cloudflare, and its root record is a placeholder, so it no longer reaches Node B. Node B's certificate request for it has failed since at least 2026-12-01 (Let's Encrypt has paused the name).
Proof: the two evaluation scripts, run on the Mac (see the commit report); not proved on staging.
Replaced: the Caddy redirect virtual host for choir-ip.com. Left as written: dated history that names the domain (`docs/inbox.md`, the archived evidence JSON, an email fixture in `internal/vmctl/vmctl_test.go` that is only a string).
Undo: revert the commit. The DNS change is the owner's to roll back at Cloudflare (the lead keeps the record files).
