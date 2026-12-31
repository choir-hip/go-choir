# K27 desk ranking

## Failure list

- A second category boosts a weaker story, creates a second link, or a repeated row buys extra votes.
- Changing only a category weight, ordinal or cardinal score cannot move a story.
- Equal scores change order when deliveries reverse.
- Missing nominations or observations hide an eligible story, or create evidence.
- An offline correction leaves an old revision, a revoked vote survives through
  another category, or inconsistent revisions leak through.
- A manual lead freezes a revision, outlives its deadline or overrides exclusion.
- Empty input produces a placeholder or category block.

## Host contract

Evaluate one accepted `desk.contract` per desk against a complete `paper`
surface. Use a new snapshot on arrival, correction, withdrawal, permission
change, child ranking change or placement expiry, even with the editor offline.
`clock` is Unix time in seconds. The host echoes that number through
`cutoff` for invocation correlation. The `fingerprint` binds the inputs,
policy and omissions to the returned digest. Neither comes from a
reader. Each row has the fields of `Vote`. The host resolves the current
public story revision across categories at that cutoff. It validates finite
numbers, nonempty identities, globally unique revision IDs per story and
public access before use. It supplies facts only, in any order.

- For a category, send each eligible story with its measured prominence,
  rank 0 and neutral weight 1 when there is no lower desk judgment. Use
  prominence -1 for missing evidence. Missing evidence contributes zero and
  leaves the story eligible. Zero contribution does not assert zero coverage.
- For Front, send each category's individual story rows with its name in
  `beat`, one-based `rank`, editorial strength in `prominence` and
  nonnegative category `weight`. Preserve raw observation provenance
  separately. An unranked fallback can use rank 0 when no child reports.
  Do not add that fallback as another vote for a ranked story.
- Read `observed` back against cutoff. Zip `ids`, `versions`, `ranks` and
  `scores` by position. The rank is one-based after placement. The score
  remains unchanged by placement. Only publication IDs are live links.
  Versions identify what was evaluated. Recheck access on open.

The program takes the strongest weighted placement across all categories. A
contribution is the supplied cardinal value times weight times the editable
`categoryWeight` multiplier divided by ordinal rank (no discount at rank
0 or 1). Stable ties use publication ID. Any denial or revision disagreement
drops the entire publication. Set `exclude` to remove a publication, or
`lead` and `until` to place a surviving publication first. Defaults are
neutral. A missing lead leaves the ordinary order intact.

For category rows prominence is the editor’s cardinal judgment. For
observations it is revision-matched evidence about coverage. Rank, multipliers
and placement express editorial judgment. Calibrated judgment requires
independently settled forecasts and their provenance. This program claims
no such calibration, treats no score as truth or importance and consumes no
forecast of its own uptake.

## Offline checks

From this directory export `X` pointing to the prebuilt Exact checkout at
the repository pin. The CLI fixture swaps only the surface transport for
intercepted events and exercises explicit edits in a disposable copy.
The second check uses the existing K27 headless reader directly on the
surface, applying edits only to the two named policy cases.

```sh
test "$(git -C "$X" rev-parse HEAD)" = "$(cat ../../mobile/exact3-web.pin)" || exit 1
"$X/target/release/exact" check desk.contract || exit 1
set -eu
D=$(mktemp -d)
trap 'rm -rf "$D"' EXIT
cp ../../docs/evidence/k27-exact3-front/app.json "$D/"
cp desk.test.contract "$D/app.test.contract"
sed -e 's/^  1$/  beat == "science" ? 2 : 1/' -e 's/let lead = ""/let lead = "lead"/' \
    -e 's/let exclude = ""/let exclude = "blocked"/' \
    -e 's/let until = 0/let until = 12/' \
    -e '/^component Desk:/i\
source changes() -> Snapshot:\
  url "https://front.invalid/snapshots"\

' -e '/^  resource snapshot =/c\
  resource event = changes() as shape Snapshot\
  state snapshot = Snapshot(cutoff=0, clock=0, fingerprint="fixture", lead="", until=0, rows=[])\
  action receive:\
    snapshot = event
' desk.contract > "$D/app.contract"
(cd "$D" && "$X/target/release/exact" test)
python3 - <<'PY'
import pathlib, json, re, subprocess, os, tempfile
source=pathlib.Path('desk.contract').read_text()
tests=pathlib.Path('desk.test.contract').read_text()
with tempfile.TemporaryDirectory() as d:
 for n,case in enumerate(tests.split('test "')[1:]):
  s=source
  if 'Edited policy' in case:
   s=s.replace('\n  1\n','\n  beat == "science" ? 2 : 1\n').replace('let exclude = ""','let exclude = "blocked"')
  pathlib.Path(d,'desk.contract').write_text(s)
  rows=re.findall(r'at \d+ (\{.*?\]\})',case)
  wants=re.findall('expect text "order" == "([^"]*)"',case)
  p=subprocess.run([os.environ['X']+'/target/choir-rank/debug/choir-rank'],cwd=d,input='\n'.join(rows)+'\n',text=True,capture_output=True)
  assert rows and p.returncode == 0 and wants == p.stdout.splitlines(), (n,p.stderr,p.stdout,wants)
  print(n,len(rows),'snapshots matched')
PY
```

At pin `f8b8fc9bf6c00d2e971b358615c5aef7e4431920`, six hostless tests
and 19 headless snapshots passed. The initial per-story rescan hit the
reader's iteration limit at 300 distinct publications. Contiguous groups
returned all 2,000 in a 220,704-byte probe. The checker still warns of a
possible native list-step limit around 96 rows. This probe establishes
neither a capacity guarantee nor staging acceptance. Refuse an incomplete
evaluation. Never truncate the input or substitute a host ranking.

## Evaluator boundary failure list

Reject a mismatched cutoff, missing arrays, duplicate results, reordered
rank numbers, negative or nonfinite scores, and references outside the
permitted revision set. A denied path or revision conflict excludes the
whole publication. Keep the origins of the winners, including weaker
placements. Fail the evaluation on a broken process or incomplete JSON.

## Platform integration failure list

An evaluation must not mix two revisions of a story, discard category
version and decision identities, silently truncate the ranking in Go,
reuse the previous cutoff, publish a category as a story, or return a
stale title after a correction. Check category changes while Front stays
idle. The Exact layout chooses at most 30 story slots, the editorial
limit in internal/types/newsroom.go, from the full ordered list.

The release reader in evaluator/main.rs accepts a JSON pair of strings
(the embedded contract and serialized surface) and returns JSON arrays.
Run the integration tests with CHOIR_RANK_TEST_BIN set to the absolute
path of the built evaluator. The older hostless
reader in docs/evidence is only for replay.py and the fixture above.

The program returns the complete ranking. It also emits the winning
beat and the ordered slots selected for the public layout. Rank zero
observations are eligible only in the absence of ranked placements.
The platform calls them observation, sends a neutral weight of 1 and
uses -1 for unknown prominence. The evaluator checks the returned
identities against all allowed, consistent inputs. A denial belongs in
the input when validating this release. Changing the hardcoded exclusion
in a future program requires exposing the exclusion separately to the
completeness check.

## Automatic edition failure list

Reject a racing Front predecessor, broken reader or changed input. Do not
mint an editor reply, move the guest predecessor, publish private evaluation
inputs or omission reasons, rewrite an earlier signed version, or issue a
new edition every timer tick. Revoked stories may never return through a
different path. No evaluation may create a desk before its first edition.

If a category multiplier takes the peak above 1, Exact divides every
strength by that peak. This preserves relative strengths within the
edition. Scores stay in the private evaluation record. It is not calibration
across desks or time. A timed lead only changes position.

## Editor control failure list

A newer decision without a program must preserve its parameters. An
explicit empty program resets them. A category cannot set Front weights.
A lead expires at its exact deadline, even when its editor is asleep.
Every published automatic version carries the originating editor's
parameters privately, including explicit zero weights.
