# Autoradio's data module needs a new runtime boundary on Exact 3

Standing: governing | kind: happened | settled-by: Exact 956bacbae hostless named-source probe and iOS admission, 2026-12-19

Track 1b assumed a pin and interface migration after the Contract work in
`eb99eafcf`. AutoradioLab's dispatcher is also the owner of the shared
radio runtime, the account generation and sign-out reconciliation, and
request coalescing. Exact 2 supplies secret, file, SQLite and native handles
to each answer. Callers depend on one process-wide state machine across
answers and on negotiated HTTP requests.

On Exact `956bacbaeced0a8b035e2dbd16f0b9acf733a774`, the following probe
uses two successive resource calls with different arguments.

```contract
type Report = { count: number, fetchType: string, injected: bool }
component App:
  state current = 0
  resource facts = probe(current) as shape Report
  action increment:
    current = current + 1
  view:
    column:
      button "Increment" press=increment testId="increment"
      text facts.fetchType testId="fetch"
      text (facts.injected ? "injected" : "absent") testId="store"
```

```ts
let count = 0;
export function probe(_current: number, ...injected: unknown[]) {
  return { count: ++count, fetchType: typeof fetch, injected: injected.length !== 0 };
}
```

```contract
test "native named source boundary":
  clock settle
  expect state facts.count == 1
  expect text "fetch" == "undefined"
  expect text "store" == "absent"
  tap "increment"
  clock settle
  expect state facts.count == 1
```

With these files in an app whose manifest declares only its ID and name,
`exact test` reported `1 tests, 0 failed` and exit 0. Adding
``export const grants = `sqlite.open app:/data/content.db`;`` to `app.ts`
made `exact check ios app.contract` return exit 1 with
`contract-ts-grants`. The compiler said named TypeScript sources receive
only their Contract arguments and have no SQLite provider. Claim
`20261219T1057Z-exact3-named-sources-cannot-carry-exact2-runtime` settled true.

The pinned `docs/site/pages/typescript.md` specifies fresh invocation state
in ibex3 and Contract-declared HTTP. Trusted browser sources have a separate
web-only mode. An app-owned operation can await a native request or contain a
SQLite transaction, but cannot give the next named source call the previous
call's TypeScript state. A port needs an explicit owner for the shared
run sheet and account state, a transport and storage boundary, and proof
that sign-out fences in-flight work and removes account data.

The remaining uncertainty is which supported state and capability boundaries
carry those invariants without duplicating app logic in Swift. The pin stays
at Exact 2 while those are designed. Native device and Web publication proof
remain pending.

## Web emitter boundary, 2026-12-25

At f120c7b3 the trusted browser module passed the bundler after the isolated
Slate rewrite. The static emitter then refused 9,970 expanded sites in one
build. Of these, 8,740 require finite style alternatives (including 1,150
uses of the muted text colour), 1,154 tint ordinary images, 49 use Apple-only
symbols, 17 lack alternative text, and 10 concern host events, links, status
bar or transform targets. Reproduce with the separate Web stage described
in the Exact reference and run exact --static-web build . --out dist there.

The shared cause is the boundary between a runtime theme, whose validated
values are still arbitrary strings to the compiler, and the finite CSS
alternatives accepted by web/src/expr_finite.rs. Fix the projection once at
staging, preserving geometry and typed data. Editing thousands of expanded
sites or pretending an empty shell is the application cannot prove the
cutover. Residual risks include loss of theme fidelity, browser-only frame
navigation restrictions, and a large retained scene. A successful bake
still needs real browser and runner recovery proof.

### Static Web visual inspection, 2026-12-25

The first successful bake responded to clicks and restored frames while an
opaque launch mark still covered the desk. A retained data-exact-leaving
node contained the full-screen loading column. Hiding it in the inspector
revealed black brush masks where the native tint had been removed. A DOM
click alone therefore cannot prove a usable desk. Remove the loading exit
in the Web copy and attenuate untinted masks. Check a fresh render as well
as the frame assertions. Exact theme fidelity remains a separate risk.

### Desktop sync Round 8 boundary, 2026-12-26

The shared desktop sync ownership/ordering/deletion clustering and its local
proof are recorded in
`docs/problems/exact3-desktop-sync-round8-clustering-2026-12-26.md`.
A-owned visible page ops are fenced from B deltas, remote snapshots have a
monotonic commit order with caller revision checks, and close deletions are
recorded and cache-pruned without letting partial views delete unrelated
windows. Staged `pages.ts` no longer reopens closed saved frames. Live staging
and independent review remain open.

## 2026-12-27 — Preview regressions and decision

**Problem.** The preview lost visual and interaction fidelity. A source lifetime
change also complicates the shared radio runtime. Treat these as separate issues.

**Evidence.** On the owner's iPhone, IMG_1010–1017 show repeated blue swatches,
dark labels over dark backgrounds and controls over article text. At Choir
`821f577786`, `mobile/exact3-web/styles.ts` maps paint roles to two palettes
and substitutes literal fonts. `prepare.ts` inserts the Reading mode button
in place of a surface tap. These are preview transforms, separate from the
earlier hostless probe. See [the reference](../reference/EXACT.md).

**Belief.** The paint mapping explains the repeated swatches. It cannot
represent the existing themes. The layer overlap needs its own rendering trace.
There is no evidence here that compilation speed motivated those compromises.

**Remaining error.** Exact 3 is parked. Preserve the reproduction and keep
security maintenance for the reachable route. If retiring it, coordinate
the proxy route, deployment tooling, preview assets, pin and adapter tests.
Keep shared account sync, API and Exact 2 fixes. Verify the existing hosts
and links independently before removing the route. No retirement was performed.

## 2026-12-27 — A separate state problem inside a live widget

The [local X3WD fixture](../evidence/exact3-port-texture.md) found a different
lifetime problem. A same-ID Rust remount retained the reader's duration and
a stale reported arrival rate. A fresh Web graph used the new rate but reset
the duration. Neither default knows which cells belong to the reader. The
owner resolved authored changes at the Texture level. Preserve a fork at its
base and merge explicitly. Cell migration alone cannot implement this.
Real device mounts, concurrent edits and account isolation remain unproved.
