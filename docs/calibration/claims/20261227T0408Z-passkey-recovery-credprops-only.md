---
id: 20261227T0408Z-passkey-recovery-credprops-only
recorded: 2026-12-27T04:08Z
who: builder (Claude Sonnet 5.6)
kind: landing
p: 0.85
settle_by: 2026-12-30T00:00Z
evidence_source: the whole internal/auth suite's log from GitHub Actions or the lead's locked test run, on the commit carrying the credProps-only recovery fix
status: settled
settled: 2026-12-27T04:21Z
outcome: partial
evidence: First locked attempt on fc80879894 stopped at vet on a bad format at line 399 before tests ran. After test-only ab32ff1294 the locked Go 1.27.5 internal/auth suite passed in 16.923s including TestRecoveryKeepsOriginalPRFSaltAndOwnerRoot. The prior recovery implementation failed the extension tests under overlay. First-attempt success was not demonstrated. Lane evidence preceded main.
---
With recovery verify requesting only `credProps`, normal registration still
requesting `credProps` and the bare PRF probe, and go-webauthn v0.18.2's
reject-unsolicited default kept: an account with a PRF-capable passkey that
recovers with an Apple-shaped `credProps`-only none-attestation response holds
two credentials; the original's salt is byte-identical, the recovered one is
not PRF-capable, login begin lists both and evaluates the original salt, the
original still unwraps the same owner root and the recovered one signs in
without changing it. Recovery refuses an unsolicited PRF output and a wrong
origin and writes no credential. The whole `internal/auth` package passes on
the first run of that commit; any failing auth test there makes this false.
