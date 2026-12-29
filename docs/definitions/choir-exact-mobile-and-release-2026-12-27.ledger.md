# K26 decision history

2026-12-27 — Owner made K26 primary at base 06e317d800. M0 and M1 selected.
No device result or release yet. The old adapter cutover remains parked.

2026-12-27 — Owner inserted M3.5 immediately after parity. Replace both
legacy Web clients with clean Exact 3 at the root and polish there. No deploy yet.

2026-12-29 — Share a two-revision front page example during N0. Keep live integration at N8 and preserve release gates. No runtime proof.

2026-12-29 — M3 global front control at 60eda84ab5. Scripted Web replay
in Chromium and WebKit with the packaged layout unchanged. Use the
`mobile/Autoradio3/desktop-check.mjs` revisionCheck resolver and intercept
the front feed. These are test identifiers.

1. Return A with `/pub/texture/compare/v2`, `/pub/texture/other/v1`, then
   a duplicate compare at v1. Give each story a title, dek, latest_revision,
   route.bare and route.permalink. Both engines showed compare 2 then other 1.
2. Keep A on screen. Make the bare compare route resolve to the correction
   before the first click. Clicking A's lead requested `/pub/texture/compare`
   and opened Edition 4 (publication.id edition, version.id ver-4).
   **Mismatch** — A's target should remain ver-2.
3. Enter `/exact3/read?page=%2Fpub%2Ftexture%2Fcompare%2Fv2` directly.
   Both engines requested the pinned route and opened Edition 2 (ver-2).
   A new Paper load with B ordered other v1 then compare v4 displayed that order.

Trace in `mobile/Autoradio3/app.contract` and `app.ts`. The global page reads
`publicFront` (GET /api/platform/publications/front?limit=100). A Radio
refill can retain the visible feed in memory during a Paper visit.
`displayedFront → paperStories → prepareQueue` uses empty clips, preserves
response order and keeps the first titled row per nonempty bare route.
It stores latest_revision as articleRevision but drops the permalink.
Global listings use these rows regardless of sign-in. My edition can rank
separately. Playback choices decorate rows. The first row gets lead styling.

`paper-read-N → readFront(story.route) → openReader(page, 0)` carries only
the bare route. Zero is the clip version. Reader sends page to
`/api/platform/publications/resolve?route=…`. A matching bare route passes
identityOk regardless of revision. A pinned request must match the returned
permalink and bare + /v + positive version.revision. Share validates the
resolved permalink. No front revision or stable part is present in FrontFeed.

For the joint fixture compare ordered front and story pins independently
of queue membership, including publication ID, version ID, revision,
permalink and stable part. Use distinct hashes for the correction.
Cold edition replay, withdrawal, private reorder and native clients
remain unproved. No API, layout or deployment change.

2026-12-29 — [Shared K27 replay](../evidence/k26-front-replay-2026-12-29.md) reproduced the unpinned open in both Web engines. The second row of edition-2 opened the corrected edition-3 lead.
