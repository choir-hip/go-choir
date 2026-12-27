# Recovery's new PRF probe would give an account a second salt that login cannot serve (2026-12-27)

Status: found in review of `fde39d4eef`; failing tests and fix follow; test proof owed.

## Problem

`c763cabf25` made recovery verify request the bare PRF probe as well as
`credProps`. Before the module upgrade recovery requested no extensions. With
the probe, a recovered passkey can be recorded as PRF-capable with its own
random salt. Login begin sends one evaluation input: the salt of the first
PRF-capable credential it reads (`internal/auth/handlers.go`,
`HandleLoginBegin`). A person who then signs in with the other passkey
evaluates PRF over a salt that is not that credential's:

- `unwrapOwnerRoot` derives the wrap key from that output. With an existing
  root and no wrap for this credential it returns no root;
- with no root yet, it creates one and seals it under a key that only the
  other credential's salt reproduces, and records this credential's own salt
  beside it, so a later login that sends this credential's salt cannot open it.

The credential query has no `ORDER BY`, so which salt is "first" is also not
guaranteed.

## Second problem, in the tests

Finish stores the credential id as the raw bytes in a string
(`ID: string(credential.ID)`, `handlers.go`). The tests added in `536d972ba9`
compare and look up `b64(p.id)`, the base64url wire form, so they cannot pass
against the stored row. The wire stays base64url; only the tests are wrong.

## Third problem, in the documents

The old-ceremony note says a client retries `begin` after the deploy. A failed
finish has already consumed the challenge, and account creation's `begin` had
already spent the mailed code, and recovery's verify the mailed link. The
person needs a fresh mailed code (new account) or a fresh recovery link
(recovery). Login only needs a new `begin`.

## Belief

Recovery should request `credProps` alone (what Apple always answers) and no
PRF. A recovered passkey then records no PRF capability, login keeps sending
the original credential's salt, and the owner root and its wrap are untouched.
A PRF output sent to recovery anyway is unsolicited and refused. Normal
registration keeps `credProps` plus the probe. Login is not changed.

## Remaining error

- A recovered passkey cannot unwrap the owner root; it signs in without it.
  This is what recovery did before the upgrade, not a new loss. It includes an
  account whose address was never proved, where recovery deletes the old
  passkeys and root.
- Login still picks one salt from the first PRF-capable credential. An account
  that already holds two capable credentials is not addressed; per-credential
  evaluation (`evalByCredential`) would be a separate change.
- Claim `20261227T0358Z-passkey-credprops-registration` predicted that recovery
  would request both and keep PRF capability. Its text is unchanged and it
  stays open until CI evidence scores it.
- No Go test has been run for this record.
