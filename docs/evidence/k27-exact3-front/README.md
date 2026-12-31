# One continuing Front in Exact 3

## Failure cases written before the component

- A new urgent report cannot move up without an editor, or a correction leaves the old part on screen.
- A withdrawal survives, or the highest scoring excluded publication leaks through.
- A corrected story loses its manual placement or a withdrawn story keeps it.
- A placement persists past its deadline, or age never changes the order.
- Equal scores depend on delivery order, a future row appears early, or empty input invents a story.

## What ran on December 31

The prebuilt CLI in the Exact 3 checkout at
`f8b8fc9bf6c00d2e971b358615c5aef7e4431920` ran three hostless tests with zero
failures, first run and again with the corrected part's provenance assertion.
The edited replay below also passed all three. No build, network or RLM was
involved. The checkout HEAD was checked, the binary was not rebuilt or attested.

`app.contract` is the only Front. Its event handler replaces the input,
never a stored order. Each event is one complete synthetic snapshot at a
sequence cutoff, with one resolved part per publication. The input hour is
the evaluation clock. Test milliseconds only schedule deliveries.
The harness supplies facts and expected answers separately. The component
cannot read the assertions. It sorts by publication first, then stably by
impact plus two points for reports under three hours old. River goes first until
hour 12. Its placement follows the current public revision, including a
correction with lower impact. Withdrawal still removes it.
The synthetic `impact` field only exercises sorting. It does not establish
a production forecast, an importance scale or a settlement rule.
Rumor is always excluded. The first surviving row gets lead typography.

With no editor action, River and Rail become River, Fire r1, Rail. Fire r2
drops below Rail and the withdrawal removes it. Tests read rendered text
including the corrected body and category, publication, revision and part.
The third case reverses delivery order and ages the same candidates.
Removing the bonus in the source moves Air ahead of Bus and Rail at hour
10. Only the two affected expected strings change. Nothing changes at hour 13.

## Lead replay from the repository root

Use the prebuilt CLI with the matching checkout. The second pass makes
a disposable source edit and leaves the original fixture untouched.

```bash
set -eu
X=/Users/wiz/Dev/go-choir/.lane/trees/qa-mac/mobile/.exact3-src
test "$(git -C "$X" rev-parse HEAD)" = "$(cat mobile/exact3-web.pin)"
test "$(cat mobile/exact3-web.pin)" = f8b8fc9bf6c00d2e971b358615c5aef7e4431920
cd docs/evidence/k27-exact3-front
run_front_check() {
  /usr/bin/lockf -k -t 7200 "$HOME/.cache/autoradio-mac-build.lock" "$X/target/release/exact" "$@"
}
run_front_check check app.contract
run_front_check check app.test.contract
run_front_check test
(
  D=$(mktemp -d)
  trap 'rm -f "$D/app.contract" "$D/app.json" "$D/app.test.contract"; rmdir "$D"' EXIT
  cp app.json "$D/"
  sed 's/< 3 ? 2 : 0/< 3 ? 0 : 0/' app.contract > "$D/app.contract"
  sed 's/bus@r1 rail@r1 air@r1/air@r1 bus@r1 rail@r1/g' app.test.contract > "$D/app.test.contract"
  cd "$D"
  run_front_check test
)
```

## Boundary

The pinned examples are `semantics/corpus/lists/sort-by.contract`,
`web/tests/fixtures/live-replies` and `docs/site/pages/testing.md` in Exact.
The CLI supplies a hostless test session. The invalid URL is answered by
`answer events` only. Exact needs no additional ranking primitive here.

The fixture assumes ordered, validated snapshots. Its allowed bit models
revocation and confers no authority. It renders supplied excerpts, with no
reader open or independent resolution. Choir still needs a trusted evaluator
binding for accepted source, public snapshot delivery, authorization and
exact part resolution, revision checks on edits, durable render receipts
and recovery. No server evaluator, category cascade or staging proof is
claimed. The checker passed with a `lower-termination-bound` warning at
roughly 9,300 rows each in event and snapshot on native targets. This is
a static warning, not a measured capacity. No input was truncated.

## Headless replay

The lead ran this on December 31 with the same pinned checkout.

```bash
export EXACT3=/Users/wiz/Dev/go-choir/.lane/trees/qa-mac/mobile/.exact3-src
/usr/bin/lockf -k -t 7200 "$HOME/.cache/autoradio-mac-build.lock" bash docs/evidence/k27-exact3-front/headless/run.sh
```

All twelve input snapshots produced the expected ordered publication and
revision pairs. The replay adapts the event transport to an Exact surface
in a temporary directory. It adds two projections of the same ordered list
the view uses, and checks the cutoff. The Rust reader boots a fresh Exact
session for each snapshot. The hash of an accepted production source and
its public input contract still need binding. This fixture trusts its
test source and complete records. Never use it to admit guest programs
or as evidence of production availability. Local Cargo dependencies must
already be cached.

## Live comparison before programmable ranking

At 19:29 UTC on December 31, staging and Paper still ran a509758a013f.
Front version 7 contained three story transclusions and nine child desk
transclusions. Four children had published since the linked revision.

| Desk | Version linked by Front | Current version |
| --- | ---: | ---: |
| Business | 1 | 3 |
| Culture | 1 | 4 |
| US | 5 | 6 |
| World | 5 | 7 |

For Front and each child slug, read `/api/platform/desks/texture?slug=…`.
Follow each body transclusion through its source entity. Check the
publication ID, revision ID and versioned path against the ordered entries
followed by the listed children. Compare the entries alone to the ordered
publication ID and latest revision pairs at
`/api/platform/publications/front?limit=100&section=…` (empty section for
Front). All ten comparisons matched. The reads were successive public
snapshots. They do not reveal nomination eligibility or editorial intent.

Keep v7 reproducible. A new child output should trigger evaluation of the
current program with a new cutoff, preserving the historical receipt.
A change of child prediction alone should also reach the parent even if
the child's visible pins remain the same. These are acceptance cases for
the future evaluator. The local fixture above has no live subscription.
