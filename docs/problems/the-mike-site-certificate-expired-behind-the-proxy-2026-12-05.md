# The Mike site's certificate expired behind the proxy, and the load balancer in front of it is a leftover (2026-12-05)

Standing: governing | kind: happened | settled-by: the public health address answering 200 through the proxy after the origin certificate was installed

## Problem

The Mike staging site on Node A was unreachable at its public name: the
proxy in front of it answered 526 (the origin's certificate is not valid).
The services had also been left stopped since the Node A work began.

## Evidence

- The origin's Let's Encrypt certificate ran out on 2026-12-03. Caddy had
  been retrying renewal and failing every time.
- The name is proxied, and the proxy answers the ACME HTTP challenge path
  itself, so the origin's own answer never reaches the certificate
  authority. The TLS challenge cannot pass a proxy either. Renewal could
  never have succeeded; the first certificate was issued before the name was
  proxied.
- The DNS record does not point at Node A. It points at a hosting-provider
  load balancer left from the earlier system, which passes port 443 straight
  through to Node A with the proxy-protocol header. Its port 80 goes to a
  port nothing listens on (both backends marked down), its own certificate
  for the name expired on 2026-12-01 and is unused, Node B is listed and
  switched off, and it has no health check on 443 and no failover.

## What was done

- The Mike units, workstation VMs, gate and timers were started and are
  enabled at boot again in Node A's configuration.
- A proxy-vendor origin certificate for the name and its one-level wildcard,
  valid to 2041, was issued through the vendor's command line tool after the
  owner signed it in. The key was generated on Node A and never left it.
  Caddy serves the site with it; ACME is no longer used for this name.
- "Always use HTTPS" was turned on for the zone, so plain HTTP is redirected
  at the edge and never reaches the load balancer's dead port 80.
- Proof: the public health addresses answer 200, the front page answers 401
  (the shared password gate), plain HTTP answers 301 to HTTPS.

## Remaining error

- Only the proxy trusts the origin certificate. If the name is ever taken
  off the proxy, the site needs a public certificate again.
- The load balancer balances nothing: it is one pipe to Node A. Whether to
  point the name straight at Node A and cancel it, or to give it a second
  backend and a health check, is the owner's decision. Nothing on it was
  changed.
- No alert watches a certificate's remaining life on Node A. This one ran
  out unseen for two days.
