---
id: 20261227T0358Z-passkey-credprops-registration
recorded: 2026-12-27T03:58Z
who: builder (DeepSeek v4.1 Flash via OpenCode)
kind: landing
p: 0.85
settle_by: 2026-12-30T00:00Z
evidence_source: the GitHub Actions lane or integration CI auth test run for the commit carrying the credProps/PRF registration and recovery fix, read from the job log
status: settled
settled: 2026-12-27T04:21Z
outcome: false
evidence: Superseded by 20261227T0408Z-passkey-recovery-credprops-only. CI 52054098852 gave no passing auth receipt. The locked auth suite on the corrected tree 004b6bddc9 rejects unsolicited recovery PRF and preserves the original salt. The predicted recovery capability was intentionally rejected. Lane evidence preceded main.
brier: 0.7225
---
Explicitly requesting `credProps` and the bare PRF probe in both normal
registration begin and recovery verify, while keeping go-webauthn v0.18.2's
default reject-unsolicited policy, makes signed Apple-shaped
registration/recovery responses (`credProps.rk=true` with `prf.enabled=true`)
finish successfully, keeps omitted `credProps`/empty extension results
accepted, rejects unrelated modelled/unmodelled extension outputs without
creating accounts or credentials, preserves PRF capability and owner-salt
login evaluation, and keeps wrong-origin/owner checks. All targeted auth tests
named in change entry `2026-12-27-passkey-credprops-registration` must pass in
CI; needing a broad ignore policy or leaving `largeBlob`/vendor outputs
accepted makes this false or partial.
