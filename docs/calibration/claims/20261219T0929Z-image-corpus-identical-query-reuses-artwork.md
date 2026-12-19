---
id: 20261219T0929Z-image-corpus-identical-query-reuses-artwork
recorded: 2026-12-19T09:29Z
who: image corpus implementation lane
kind: integration
p: 0.90
settle_by: 2026-12-21T00:00Z
evidence_source: TestImageCorpusLifecycle on GitHub Actions against PostgreSQL with pgvector
status: open
---
At a starting cosine threshold of 0.80, a second subject with the
same editorial query reuses the first subject's generated image with
a score above the threshold and no second gateway call. This tests the
reuse path; it does not measure editorial relevance on unrelated stories.
