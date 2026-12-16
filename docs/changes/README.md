# Choir Semantic Changelog Entries (`docs/changes/`)

Together with [`docs/changes.md`](../changes.md) (the single-file record up to 2026-11-27/12-06), this directory is Choir's **semantic changelog**: the distilled record of **what** was built or settled, **why**, **proof** (or explicit unproved gaps), **what it replaced**, **how to undo it**, and **durable descriptive insights** extracted from historical planning, design, and review documents when they are archived.

One file per thing built or distilled, named `YYYY-MM-DD-<slug>.md` (lowercase letters, digits and hyphens; the date is the day you write it). Two lanes never write the same file, so they never conflict. Read all entries newest first with `scripts/changes [--since YYYY-MM-DD] [--full]`, which merges this directory with the older entries in [`docs/changes.md`](../changes.md) (kept intact, not split or migrated). Updating an entry edits its own file. `scripts/check-entries` (run by `scripts/gates`) validates every file here.

```
---
date: 2026-11-27
title: the short name of the thing, as a reader would look it up
class: green | yellow | orange | red | black
---
What: what changed.
Why: why.
Proof: the CI run, the deployed check, the count; or "not proved" and what is missing.
Replaced: what it replaced.
Undo: how to undo it.
```

Each of the five parts is a paragraph starting with its label (it may run over
several lines). The rule that every behavior-changing landing has an entry is in
[CLAUDE.md](../../CLAUDE.md) (owner, 2026-11-22: "its hard to catch up on what
claude has done since i last looked").

Front matter is single-line `key: value` scalars only. Name the slug for the thing
specifically: two lanes that choose the same slug on the same day meet in an add/add
conflict, which stops the landing, and that is the intended outcome.
