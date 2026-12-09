---
date: 2026-12-09
title: podcast clips reach a programme on a second-site computer through corpusd
class: red
---
What: a new GET route on corpusd, `/internal/platform/published/podcast-clips`, beside `/internal/platform/published/ask`. It is admitted by `admitPublishedRead` (a host-internal caller, or a guest vmctl binds to a live computer; a POST, an unbound guest and an outside caller are refused as the ask refuses them) and served by the same `ListPodcastClips` with the public route's parameters (repeated `route=`, `limit`), caps (60 routes, limit 200) and answer. The programme route's clip lookup now calls `cfg.CorpusdURL` + that path instead of `cfg.ProxyURL` + `/api/platform/podcast-clips`; one call, the deadline, and the single log line on failure are unchanged. The site relay's existing `/internal/platform/published` GET prefix already carries it, so no relay row was added; the relay parity table and the allow-list test now name the path (open at 8086, refused at 8082 and by POST). The public `/api` route is unchanged.
Why: the first lookup (entry 2026-12-09-the-programme-route-attaches-podcast-clips) failed on staging: on a second-site computer port 8082 is the site relay, which carries one route, and answered 403. See docs/problems/programme-podcast-clips-lookup-refused-on-second-site-2026-12-09.md.
Proof: local only. `TestPublishedPodcastClipsAdmitsABoundGuestAndRefusesTheRest` (internal/platform) and the S-tests of the lookup with the fake now serving corpusd's path failed before the change and pass after; the siterelay route and parity tests pass. Not proved on staging; precommitted as claim 20261209T2100Z-clips-lookup-reaches-corpusd.
Replaced: the lookup through the host proxy's public route from a guest.
Undo: revert the commit; the lookup returns to the proxy route, which a second-site computer cannot reach, so programmes there go without clips again.
