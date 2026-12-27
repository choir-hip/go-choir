# M2 Studio fixture source (disposable spike)

This directory preserves the throwaway M2 article-authoring mock used for
the [Port Studio experiment](../../../../exact3-port-texture.md#port-studio--disposable-authoring-spike-m2-article-experiment).
It is fixture material for one capability question, not a product Texture
model, fork protocol, Autoradio 1 screen or app-shell design. The mock
five-field article document, `client` query/body owner string, fixture
`X-Studio-Author` header and JSON-file branch/proposal endpoints are
deliberate mocks that deviate from Choir's canonical Texture model and
must not be carried into product design.

- `shared/app.contract`, `shared/module.contract`: shared Exact contract and
  module events. All visible editor controls, layout flags, status/version
  texts and edit/discard/merge state transitions live here.
- `ios/`, `android/`, `web/`: per-platform providers that transport the
  fixture API, keep local snapshots and bridge the existing bounded plot.
  Web helper modules are copied from the pinned sdui host at
  `f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8`.
- `fixture/studio-server.py`: local mock server for `/frame`,
  `/studio/state`, `/studio/branch`, `/studio/proposal` and
  `/studio/author/*`; not a Choir service or auth implementation.

Receipts and exact payload hashes are in `receipts/m2/` in the parent
bundle. The browser journey runner is `scripts/m2-web-run.mjs`; set
`PLAYWRIGHT_PATH` to a Playwright package to run it against a fresh state
directory and static `exact --static-web build` served with `STUDIO_STATIC`.
Phone journeys used device-control scratch harnesses whose sanitized
outcomes are recorded in `receipts/m2/ios-journey.txt` and
`receipts/m2/moto-journey.txt`. No product work should expand this fixture.
