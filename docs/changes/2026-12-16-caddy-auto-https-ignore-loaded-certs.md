---
date: 2026-12-16
title: Caddy service-ingress hosts enable auto_https ignore_loaded_certs
class: orange
---
What: Added `services.caddy.globalConfig = lib.mkIf (!cfg.isHome) (lib.mkAfter "auto_https ignore_loaded_certs")` inside the public service-ingress Caddy block in `nix/choir-site.nix`, and asserted it in `scripts/test-service-image-eval.py` (`M-5`). Home (`node-b`, which loads no manual wildcard cert) keeps its modeled Caddy global options (`F12`) untouched.
Why: On `node-a`, `choir-ip.com` loads a manual Cloudflare Origin CA wildcard certificate (`*.choir-ip.com`). Without `auto_https ignore_loaded_certs`, Caddy reused that non-public origin cert for `matrix-a.choir-ip.com` instead of issuing a public Let's Encrypt ACME certificate, breaking direct TLS and Matrix federation to `https://matrix-a.choir-ip.com`. Explicit `tls /path/cert /path/key` directives on `choir-ip.com` and `*.choir.chat` keep their pinned `tls_connection_policies` untouched.
Proof: Validated `caddy adapt` against `node-a`'s live `/etc/caddy/caddy_config` (`RC=0`, `automatic_https.ignore_loaded_certificates: true`, `choir-ip.com` and `*.choir.chat` `tls_connection_policies` preserved), plus `scripts/test-service-image-eval.py` (`M-5`) and live `https://matrix-a.choir-ip.com` TLS verification after deploy.
Replaced: implicit default `auto_https` skipping ACME automation whenever a manual wildcard origin certificate matches the hostname.
Undo: revert.
