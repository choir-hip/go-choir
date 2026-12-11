---
id: 20261209T0120Z-a-primary-source-names-elliptic-curves
recorded: 2026-12-09T01:20Z
who: lead
kind: diagnosis
p: 0.45
settle_by: 2027-01-31T23:59Z
evidence_source: a document published by NSA, CISA, NIST, Anthropic or OpenAI on its own site, opened and read by an agent other than the lead of the post-quantum research program
status: open
---
By the settle-by time, at least one of NSA, CISA, NIST, Anthropic or OpenAI states in a document on its own site that the weaknesses the two labs disclosed on 2026-12-05 affect elliptic-curve cryptography (naming elliptic curves as a family, or a named curve such as P-256 or Curve25519). This is threat T2 of the post-quantum research report (docs/research/postquantum-2026-12-09/README.md), which the plan treats as unconfirmed and orders for anyway (decision D1 of docs/definitions/choir-postquantum-2026-12-09.md). Test: the settling agent searches the five sites and cites the page and the sentence. False if no such statement exists by then; press reports, anonymous sources, a third party's inference and an inventory list that omits a curve without saying why do not count. Partial if one of the five names a different family.
