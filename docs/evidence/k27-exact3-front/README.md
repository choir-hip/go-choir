# One continuing Front in Exact 3

## Failure cases written before the component

- A new urgent report cannot move up without an editor, or a correction leaves the old part on screen.
- A withdrawal survives, or the highest scoring excluded publication leaks through.
- A replacement revision takes the reserved lead while the exact target is missing or revoked.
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
impact plus two points for reports under three hours old. River r1 goes
first until hour 12. No other River revision can fill that reservation.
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
