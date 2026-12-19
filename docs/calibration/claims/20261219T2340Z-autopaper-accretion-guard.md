---
id: 20261219T2340Z-autopaper-accretion-guard
recorded: 2026-12-19T23:40Z
who: Claude Sonnet 5.5 (sub-agent)
kind: landing
p: 0.75
settle_by: 2026-12-26T00:00Z
evidence_source: staging Autopaper publish distribution + CI tests showing no new unbounded multi-thousand-word accretion or raw cite leaks
status: open
---
After the accretion guards deploy (frame oversized flags, the story Write refusals for
run-on paragraphs, restatement-only revisions and growth of a story over 1,600 words,
and the raw-cite parser fix and hold), no Autopaper story published on staging between
the deploy and the settle time gains more than 500 words in the week after it first
crosses 1,600 words, no new published version of any story carries a literal `{{cite`
or `{{ref` in its text, and the CI run for the landing commit is green for every job
`.github/ci-required-jobs` names. Read from the public publication versions of the
stories published after the deploy and from the CI run for the landing commit.
