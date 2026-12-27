---
id: 20261227T0408Z-passkey-recovery-credprops-only
recorded: 2026-12-27T04:08Z
who: builder (Claude Sonnet 5.6)
kind: landing
p: 0.85
settle_by: 2026-12-30T00:00Z
evidence_source: the whole internal/auth suite's log from GitHub Actions or the lead's locked test run, on the commit carrying the credProps-only recovery fix
status: open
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
