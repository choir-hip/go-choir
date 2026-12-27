# go-webauthn v0.18.2 rejects pinned Exact Apple passkey registration credProps output (2026-12-27)

Status: blocker found after the Go module upgrade integrated; recovery narrowed to `credProps` after review; test proof owed.

## Problem

The integrated Go module update moved `github.com/go-webauthn/webauthn` from
v0.16.4 to v0.18.2. v0.18.2 defaults to rejecting any client extension output
the relying party did not explicitly request. Pinned Exact's Apple passkey
implementation always returns `clientExtensionResults.credProps.rk = true` on
registration, while `internal/auth` normal registration only requested the bare
PRF probe and recovery requested no extensions. Every Apple passkey account
creation and recovery finish therefore fails verification under the new
library even though the passkey response is valid.

## Evidence

Read in the pinned Exact checkout at
`69f7664971408e43c69ccf5613ce195e65bc3f61` (`mobile/exact.pin`):

- `packages/passkeys/apple/Passkeys.swift:449-470` builds every platform
  registration answer's `clientExtensionResults` as
  `["credProps": ["rk": true]]` unconditionally (`:456`), then adds
  `largeBlob.supported` only when `largeBlob` was requested (`:461`) and
  `prf.enabled` only when `prf` was requested (`:462`).
- `packages/passkeys/android/Passkeys.kt:292-296` passes Credential Manager's
  `registrationResponseJson` through and removes only
  `clientExtensionResults.prf.results`; it invents no other output.
- `packages/passkeys/web/index.js:77-103` returns the browser's
  `getClientExtensionResults()`/`toJSON()` results and removes only
  `prf.results`; it invents no other output.

Read in upstream `go-webauthn/webauthn` v0.18.2:

- `webauthn/registration.go:217` calls
  `parsedResponse.ClientExtensionResults.Verify(session.Extensions, CreateCeremony,
  Config.ExtensionsUnsolicitedOutputPolicy)`.
- `protocol/extensions_session.go:123-132` rejects every output in
  `AuthenticationExtensionsClientOutputs.Present()` that is absent from
  `session.Requested` unless the policy is `UnsolicitedOutputPolicyIgnore`.
- `protocol/extensions_inputs.go:175-195` lists `credProps` in `Requested` only
  when the registration input sets `credProps: true`, and lists `prf` when the
  PRF input pointer is non-nil (the bare probe `prf:{}`).
- `webauthn/extensions_opt.go:198-204` provides
  `WithExtensionCredProps()` for the former and `WithExtensionPRFSupport()` for
  the bare PRF probe.
- `cmd/auth/main.go:52-56` constructs `webauthn.New` without setting
  `ExtensionsUnsolicitedOutputPolicy`, so production uses the zero-value
  `UnsolicitedOutputPolicyReject`.
- Before the fix, `internal/auth/register_proof.go:317-324` requested only
  `WithExtensionPRFSupport()` and `internal/auth/recovery.go:283-289` requested
  no extensions.

The package `webauthn` was not downgraded; v0.18.2 remains pinned. Apple is the
one durable client that emits `credProps` without it being requested; Android
and Web forward provider results. Third-party providers may add unexpected outputs, which have not been tested on device. `largeBlob` is not requested
by the server, so an unsolicited `largeBlob` (or an unmodelled extension)
remains unrelated and rejected.

## Old ceremony retry

v0.16.4 serialized `webauthn.SessionData.Extensions` as the map
`protocol.AuthenticationExtensions` (for example `{"prf":{}}`); v0.18.2
serializes the same JSON field as the `protocol.SessionExtensions` struct
(`{"requested":[...],...}`). A challenge begun before the deploy and finished
after it decodes with an empty `Requested` list, so a reply carrying any
extension output (PRF or Apple `credProps`) fails the unsolicited check and is
refused. Challenges live five minutes (`SessionChallengeTTL`). The failed
finish has consumed the challenge, so calling `begin` again is not enough for
registration: a new account needs a fresh mailed code, and a recovery needs a
fresh mailed recovery link. A login needs only a new `begin`. No stored
credential, PRF capability, owner root or session format changes.

## Belief

Normal registration begin requests `WithExtensionCredProps()` with
`WithExtensionPRFSupport()`. Recovery verify requests `credProps` alone
(`docs/problems/passkey-recovery-prf-probe-splits-login-salt-2026-12-27.md`
says why the probe this record first added there was removed). Both keep the
strict rejection of unsolicited outputs and all existing origin, user-handle,
user-verification, address-proof and owner checks. Omitting `credProps` or all
extension outputs remains valid because go-webauthn checks present outputs
rather than requiring every requested output. No dependency change or broad
`ExtensionsUnsolicitedOutputPolicyIgnore` policy is needed.

## Red surfaces and rollback

Red protected surfaces: auth passkey registration and recovery challenge
creation/finish, PRF capability recording and session issuance for those
ceremonies (`internal/auth/register_proof.go`, `internal/auth/recovery.go`).
No schema, stored credential, owner root, challenge TTL, RP origin, app list or
dependency pin changes. Rollback: revert the fix commit and its tests/docs;
normal and recovery begin return to requesting only PRF/no extensions, which
restores the Apple registration failure under v0.18.2 and requires reverting
the module upgrade too if that library remains deployed. No data migration is
needed.

## Remaining error

No Go test has been run for the final code. The tests from `536d972ba9`
compared stored credential ids with the base64url wire form and could not
pass; they are corrected. Lane or integration CI must run the whole
`internal/auth` package green before landing. Claims
`20261227T0358Z-passkey-credprops-registration` and
`20261227T0408Z-passkey-recovery-credprops-only` stay open until then.
