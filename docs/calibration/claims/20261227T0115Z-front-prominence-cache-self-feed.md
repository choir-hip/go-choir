---
id: 20261227T0115Z-front-prominence-cache-self-feed
recorded: 2026-12-27T01:15Z
who: test sub-agent
kind: diagnosis
p: 0.85
settle_by: 2026-12-30T00:00Z
evidence_source: the first lane CI run of internal/platform on a commit carrying publication_front_prominence_cache_test.go, read from the GitHub Actions job log
status: settled
settled: 2026-12-27T01:44Z
outcome: true
evidence: GitHub Actions run 52036920357 job 160898245058 reproduced TestProminenceCacheAcrossRevisions/cached/distinct: revision 2 manifest 0.3 but cache and served front 0.8 after rescoring
brier: 0.0225
---
`TestProminenceCacheAcrossRevisions` compiles and fails, and its only failures
are the two assertions of the `cached/distinct` case: after the scorer has
rescored revision 2 (manifest 0.3), both the cache row and the served front
still show revision 1's 0.8. The `no-overlay/distinct` and both `no-cache`
cases report no failure. The absent-value outcomes are printed, not asserted.
