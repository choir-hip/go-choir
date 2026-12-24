# Choir Documentation

This is the map of the docs tree, not a second doctrine and not a list of every
file. It was updated during the 2026-12-16 docs archive cleanup (pre-2026-12-16
legacy archive files live in git history prior to that commit).

Choir documentation has five lanes:

1. **Semantics** — durable terms, invariants, and authority boundaries.
2. **The plan and the campaign** — `big-picture.md` is the plan and `definitions/choir-campaign.md` lists the live missions (`ACTIVE.md` and `NOW.md` are retired in `archive/`).
3. **Semantic changelog** — [`changes.md`](changes.md) and [`changes/`](changes/README.md) (`scripts/changes`) record what was built, why, proof, rollback, and durable descriptive insights distilled from archived historical docs.
4. **Records** — dated problems, evidence receipts, reports, goal files: what
   happened and why, written first and cited by the work that follows.
5. **History** — `archive/`, opt-in, never current authority.

Do not infer current authority from a document's existence, filename, or archive
location. `choir-doctrine.md` is the apex doctrine and `AGENTS.md` (also
`CLAUDE.md`) is the operating contract.

## If you are new (people)

Read in this order, about an hour in total:

1. [`../README.md`](../README.md) — what Choir is and how to run it.
2. [`system-map.md`](system-map.md) and [`current-architecture.md`](current-architecture.md)
   — what runs today and the live component inventory. (Historical 2026-10-14
   state/vision/strategy reports live in git history prior to 2026-12-16;
   [`reports/owner-notes-2026-10-14.md`](reports/owner-notes-2026-10-14.md)
   carries owner direction.)
3. [`changes.md`](changes.md) and [`changes/`](changes/README.md) — Choir's semantic changelog (what changed, why, proof, and distilled historical lessons).
4. [`choir-vision.md`](choir-vision.md) — the automatic computer, in two pages.
5. [`learning-engine.md`](learning-engine.md) — the core mechanism, the
   four-stroke learning engine: forecast, outcome, lesson, trust.
6. [`learn/`](learn/README.md) — the teaching series, one document per substrate.

## Default reading packet (agents)

Read these eight documents before broad architecture or product work.
They are the whole default packet; everything else is on demand.

1. [`README.md`](../README.md) — human and developer entry point.
2. [`AGENTS.md`](../AGENTS.md) — operating contract and mutation/evidence
   ceremony.
3. [`choir-doctrine.md`](choir-doctrine.md) — apex doctrine.
4. [`big-picture.md`](big-picture.md) — the plan; and [the campaign](definitions/choir-campaign.md) — the live missions.
5. [`computer-ontology.md`](computer-ontology.md) — persistent computer,
   candidate, promotion, and rollback contract.
6. [`runtime-invariants.md`](runtime-invariants.md) — runtime authority and
   causality contract.
7. [`source-external-data-publication.md`](source-external-data-publication.md)
   — source, provenance, and publication contract.
8. [`changes.md`](changes.md) and [`changes/`](changes/README.md) — Choir's semantic changelog.

Views point to source authority; none can override doctrine or a domain contract.
Read the relevant contract before touching its protected surface.

## Reading by task

- **What changed lately & distilled historical insights**: [`changes.md`](changes.md) and [`changes/`](changes/README.md) (`scripts/changes --since YYYY-MM-DD`).
- **Writing or running a mission (`/goal`)**: `skills/throughline/SKILL.md`
  (the only authoring discipline), [`standing-questions.md`](standing-questions.md)
  (the pre-flight set), [`memo-problem-documentation-first.md`](memo-problem-documentation-first.md),
  and [`definitions/choir-campaign.md`](definitions/choir-campaign.md).
  (Retired lineage skills and older definitions live in git history prior to 2026-12-16.)
- **Changing agent/desk behavior**: [`agent-product-doctrine.md`](agent-product-doctrine.md),
  [`choir-prompting-invariants.md`](choir-prompting-invariants.md),
  [`design/world-machine-spec-2026-12-10.md`](design/world-machine-spec-2026-12-10.md),
  and historical cutover decisions in
  [`archive/re-engineering-decisions-2026-10-12.md`](archive/re-engineering-decisions-2026-10-12.md).
- **Architecture and state**: [`current-architecture.md`](current-architecture.md),
  [`system-map.md`](system-map.md),
  [`archive/operational-invariants-register-2026-10-08.md`](archive/operational-invariants-register-2026-10-08.md)
  (historical draft register), [`archive/restart-subsystem-design-2026-10-13.md`](archive/restart-subsystem-design-2026-10-13.md),
  [`archive/model-pools-design-2026-10-12.md`](archive/model-pools-design-2026-10-12.md),
  [`archive/texture-live-supervision-architecture.md`](archive/texture-live-supervision-architecture.md)
  (historical `platform-os-app-state.md` is in [`archive/platform-os-app-state.md`](archive/platform-os-app-state.md);
  `texture-acceptance-suite.md` and `desk-rlm-rectification-plan-2026-09-23.md` are in git history prior to 2026-12-16).
- **Current system direction (three levels, Autoradio chat/search/stream, Exact Textures, Choir Desk and repo desks)**: [`design/choir-system-definition-2026-12-24.md`](design/choir-system-definition-2026-12-24.md). Read with [`big-picture.md`](big-picture.md), the Autoradio designs it continues, and [`design/owner-rulings-2026-12-09.md`](design/owner-rulings-2026-12-09.md) R80–R82.
- **Autopaper (the automatic newspaper)**: [`design/world-machine-spec-2026-12-10.md`](design/world-machine-spec-2026-12-10.md),
  [`design/desks-and-engine-2026-11-24.md`](design/desks-and-engine-2026-11-24.md),
  the data system (host PostgreSQL control and graph databases, guest SQLite, the tape) in
  [`design/choir-data-system-frame-2026-10-30.md`](design/choir-data-system-frame-2026-10-30.md)
  (earlier draft: [`archive/autopaper-sw-design-2026-10-09.md`](archive/autopaper-sw-design-2026-10-09.md)).
- **Security and the VM boundary**: [`archive/vmctl-360-review-2026-10-10.md`](archive/vmctl-360-review-2026-10-10.md)
  (`computer-isolation-security-review-2026-10-14.md` lives in git history prior to 2026-12-16).
- **Why and lineage (archived; distilled in semantic changelog)**: [`archive/signal-is-sparse-not-the-learner-2026-08-01.md`](archive/signal-is-sparse-not-the-learner-2026-08-01.md)
  (the foundational argument), [`archive/why-texture-2026-06-15.md`](archive/why-texture-2026-06-15.md),
  [`archive/texture-agentic-invariants-2026-06-13.md`](archive/texture-agentic-invariants-2026-06-13.md),
  [`archive/memo-per-computer-frontend-2026-08-13.md`](archive/memo-per-computer-frontend-2026-08-13.md),
  [`archive/desk-system-harness-architecture-2026-10-01.md`](archive/desk-system-harness-architecture-2026-10-01.md),
  [`archive/node-a-shared-host.md`](archive/node-a-shared-host.md),
  [`archive/mission-residues.md`](archive/mission-residues.md),
  [`archive/memo-diagonal-media-strategy-2026-09-17.md`](archive/memo-diagonal-media-strategy-2026-09-17.md)
  (business origin), and the retired `world-wire-mission-stack-2026-09-22.md` (in git history prior to 2026-12-16).
- **Enforcement artifacts**: [`heresy-detectors.md`](heresy-detectors.md)
  (detector manifest read by `scripts/check-heresies.sh`),
  [`archive/conjecture-assertion-ledger-2026-06.md`](archive/conjecture-assertion-ledger-2026-06.md)
  (historical ancestor; live ledger is [`calibration/claude-ledger.md`](calibration/claude-ledger.md)).

## Authority map

- `choir-doctrine.md` is apex doctrine; `choir-vision.md` is the product
  north star and defers to doctrine.
- `changes.md` and `changes/` are Choir's semantic changelog (built landings plus distilled insights from archived historical docs).
- `archive/semantic-registry.md` is a historical derived map (archived 2026-12-16; live semantics reside directly in `choir-doctrine.md`). Domain contracts govern only their stated scope and cannot override doctrine.
- `NOW.md` is retired; it routes deployment-health questions to direct observation
  and work-state questions to the campaign.
- `big-picture.md` is the plan (owner, 2026-12-01) and the campaign is the list
  of live missions. A goal file owns its own state; completed goals remain evidence.
- `ACTIVE.md` and the mission graph were retired on 2026-12-01 (`archive/ACTIVE.md`; the pre-2026-12-16 mission graph snapshot is in git history).
- `archive/` holds superseded, retired, and historical planning/review documents moved from `docs/` starting 2026-12-16; it is never current doctrine or executable mission authority. Pre-2026-12-16 archived files live in git history.
- `doc-authority-manifest.yaml` is navigation metadata, not doctrine or a
  historical catalog.

## Directory lanes

| directory | what it holds | rule of thumb |
|---|---|---|
| `definitions/` | throughline goal files (in flight and recent) | the goal file owns its state; superseded ones move to `archive/definitions/` |
| `problems/` | dated problem records, written before the fix | keep while open or recent; delete old resolved ones |
| `evidence/` | acceptance receipts and probe outputs | keep only what a kept doc, script or goal file cites |
| `reports/` | design reports, station letters, owner direction | the 10-13/14 set is current; older ones are pruned when closed |
| `research/` | dated research bundles | kept while they inform an open decision |
| `learn/` | teaching series | current |
| `briefings/` | read-aloud system briefings for the owner ([how](briefings/README.md)) | keep; each settles the previous one's predicted questions |
| `runbooks/` | operational procedures | keep working procedures only |
| `deck/`, `design/`, `legal/` | pitch, showreel, policies | latest variants only |
| `archive/` | superseded/retired docs (since 2026-12-16) | opt-in; see `archive/README.md` |

## Operational helper: gateway ChatGPT OAuth

The gateway's ChatGPT OAuth file is refreshed locally and copied to Node B by
[`nix/deploy-provider-creds.sh`](../nix/deploy-provider-creds.sh). The helper
does not refresh OAuth itself. Refresh/login with the local Codex/ChatGPT client
first, then run:

```sh
./nix/deploy-provider-creds.sh node-b
```

The default source is `~/.codex/auth.json`; override it with
`CODEX_AUTH_PATH`. The helper copies the JSON to
`/var/lib/go-choir/codex-auth.json`, sets `CHATGPT_AUTH_PATH`, regenerates the
gateway provider environment from the configured credential sources, and
restarts `go-choir-gateway`. It is therefore a broad credential deployment,
not a ChatGPT-only operation. Never print or commit the auth JSON.

Verify without exposing secrets:

```sh
sha256sum ~/.codex/auth.json
ssh node-b sha256sum /var/lib/go-choir/codex-auth.json
ssh node-b systemctl is-active go-choir-gateway
ssh node-b journalctl -u go-choir-gateway -n 50 --no-pager
```

When a semantic, current-state, or active-work claim changes, update its source
authority and this compact view together. Do not add another orientation page.
