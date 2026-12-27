# Go modules lag upstream behind breaking API migrations and a fork pin (2026-12-26)

Status: documented before the upgrade; the remaining deferrals are listed with
their upstream evidence. Read from `e3d2065996` with `GOTOOLCHAIN=go1.27.5`
on 2026-12-27T02:43Z; no build or suite was run locally (the isolated lane
avoids heavy builds).

## Problem

`go.mod` on `e3d2065996` declares `go 1.26.2` / `toolchain go1.26.10` and
pins many direct and transitive modules well behind their current stable
releases. Updating them is not a pure version bump:

- `github.com/chromedp/chromedp` v0.14.2 is several API generations behind
  v0.25.0 (typed `cdproto` v0.162.7, generic actions, typed selectors, pipe
  transport, `Listen` replacing `ListenTarget`, and the nested
  `chromedp/remote` transport; the old `github.com/gobwas/ws` dependency is
  gone).
- `github.com/go-webauthn/webauthn` v0.16.4 crosses the v0.17 and v0.18
  breaking changes: extension inputs and outputs are typed structs instead of
  maps, extension options return errors, credential attestation type and format
  split, Relying Party IDs are validated as domain strings, and session
  serialization changed.
- `github.com/jackc/pgx/v5` v5.7.5 -> v5.14.1 and
  `github.com/golang-jwt/jwt/v5` v5.3.1 -> v5.4.0 carry security and behavior
  tightening that must be reviewed against our callers.
- `github.com/traefik/yaegi` is pinned by `replace` to the choir-hip fork
  (`v0.16.4-0.20261106162235-3805d15424cc`) carrying the unmerged upstream
  goroutine-closure and select race fixes (#1752, #1739); upstream v2.0.2 is a
  from-scratch, experimental, API-incompatible engine.
- `gopkg.in/yaml.v2` v2.4.0 is frozen upstream; the YAML organization now
  maintains `go.yaml.in/yaml/v2` (v2.4.5, frozen v2 API plus security fixes)
  and v4.0.0 (new major API).
- The Go 1.27.5 toolchain bump, `github.com/go-json-experiment/json` v1.27.2,
  and the Nix hashes belong to the separate compiler worker; this lane must
  leave them untouched and identify the remaining hash work.

## Evidence: module inventory (proxy.golang.org `@latest`, 2026-12-27)

Direct modules in `go.mod`:

| Module | Current | Latest stable | Decision |
| --- | --- | --- | --- |
| github.com/chromedp/cdproto | v0.0.0-20250724212937-08a3db8b4327 | v0.162.7 | update with chromedp; typed cdproto migration |
| github.com/chromedp/chromedp | v0.14.2 | v0.25.0 | update; migrate internal/shot to v0.25 API |
| github.com/containerd/cgroups/v3 | v3.1.3 | v3.1.3 | current |
| github.com/elastic/go-seccomp-bpf | v1.6.0 | v1.6.0 | current |
| github.com/go-sql-driver/mysql | v1.9.3 | v1.11.0 | update; only ParseDSN/FormatDSN used (internal/dbcred) |
| github.com/go-webauthn/webauthn | v0.16.4 | v0.18.2 | update with auth compatibility fix |
| github.com/golang-jwt/jwt/v5 | v5.3.1 | v5.4.0 | update; review parser tightening |
| github.com/google/uuid | v1.6.0 | v1.6.0 | current |
| github.com/gorilla/websocket | v1.5.3 | v1.5.3 | current |
| github.com/jackc/pgx/v5 | v5.7.5 | v5.14.1 | update; security fixes |
| github.com/klauspost/compress | v1.18.7 | v1.21.0 | update; zstd security fixes |
| github.com/landlock-lsm/go-landlock | v0.9.0 | v0.11.2 | update; V5 config API retained |
| github.com/moby/sys/capability | v0.4.0 | v0.5.0 | update |
| github.com/pmezard/go-difflib | v1.0.1-0.20181226105442-5d4384ee4fb2 | v1.0.0 (older tag) | keep current pseudo-version |
| github.com/sergi/go-diff | v1.3.1 | v1.4.5 | update; UTF-8 patch fixes |
| github.com/traefik/yaegi | v0.16.3 (replaced by choir-hip fork) | v2.0.2 (v2 path); v0.16.3 (v0 path) | defer; fork pin and v2 experimental |
| golang.org/x/crypto | v0.57.0 | v0.62.0 | update |
| golang.org/x/net | v0.60.0 | v0.65.0 | update |
| golang.org/x/sys | v0.48.0 | v0.51.0 | update |
| golang.org/x/text | v0.42.0 | v0.45.0 | update |
| gopkg.in/yaml.v2 | v2.4.0 | go.yaml.in/yaml/v2 v2.4.5 (v2 fork); go.yaml.in/yaml/v4 v4.0.0 | migrate to maintained v2 fork; defer v4 major |
| kernel.org/pub/linux/libs/security/libcap/psx | v1.2.77 | v1.2.78 | update |
| modernc.org/sqlite | v1.49.0 | v1.64.0 | update; pulls newer libc/memory pinned by its go.mod |

Direct modules are all current or updated above. Transitive modules in
`go.mod` with updates available are updated in their parent's group when
their APIs remain compatible (`filippo.io/edwards25519` v1.2.0,
`containerd/log` v0.2.0, `coreos/go-systemd/v22` v22.8.0,
`dustin/go-humanize` v1.1.0, `fxamacker/cbor/v2` v2.10.0,
`go-viper/mapstructure/v2` v2.6.0, `go-webauthn/x` v0.4.1,
`godbus/dbus/v5` v5.2.4, `jackc/puddle/v2` v2.2.4, `mattn/go-isatty`
v0.0.24, `mdlayher/socket` v0.8.0, `philhofer/fwd` v1.2.1,
`sirupsen/logrus` v1.10.2, `tinylib/msgp` v1.6.5,
`google.golang.org/protobuf` v1.36.12, `golang.org/x/sync` v0.25.0).
`gobwas/ws`, `gobwas/httphead` and `gobwas/pool` drop out when chromedp
v0.25's standard-library remote replaces them.

Deferrals and their evidence:

1. **Yaegi v2:** upstream's v2.0.0 release notes (2026-11-27) call v2
   "experimental", replace the `interp` API with a new `vm` API, and remove
   `interp`, `yaegi test` and `yaegi extract`; v2.0.2 is documentation-only.
   The v0 branch stays at v0.16.3, and upstream PRs #1752 and #1739 are still
   open (checked 2026-12-27). The `replace` to choir-hip therefore stays and
   the interpreter migration is a separate slice.
2. **YAML v4:** go-yaml v4.0.0 (2026-11-04) is a new major API (configurable
   Load/Dump, plugins, structured errors, v3-to-v4 migration guide). v2 is
   maintained by the same organization with a frozen API and security fixes,
   so this lane moves the import path to `go.yaml.in/yaml/v2` v2.4.5 and
   defers v4.
3. **Modernc transitive pinned versions:** `modernc.org/sqlite` v1.64.0's
   go.mod requires `modernc.org/libc` v1.80.1, `modernc.org/memory` v1.12.1,
   `github.com/ncruces/go-strftime` v1.1.0 and `github.com/dustin/go-humanize`
   v1.1.0. Newer releases exist (`libc` v1.83.5, `memory` v1.13.2,
   `go-strftime` v1.2.2), but Go's minimal-version selection selects the
   versions sqlite v1.64.0 was released and tested against. Those newer
   transitive versions are deferred until a sqlite release requires them.

## Compatibility risks to verify in lane CI

- `chromedp` v0.25 uses the pipe transport by default, so
  `WSURLReadTimeout` no longer bounds startup; the shot worker uses
  `StartTimeout`. `ScreencastFrame.Data` is now decoded bytes, selectors are
  typed (`CSS`), actions are generic (`Do`, `Steps`, `Func`), and `Listen`
  returns an error. The browser E2E test covers screenshots and video.
- `webauthn` v0.18.2 rejects unsolicited extension outputs by default and
  changed `SessionData.Extensions` serialization; a ceremony begun before
  deploy and finished after it can fail if it requested/received PRF output.
  Challenges live five minutes; deploy in a quiet period or expect those
  in-flight ceremonies to retry. The typed PRF output conversion must keep
  passkey PRF capability and root unwrap working. Stored credentials still
  carry the old attestation type/format field in our own schema, which we do
  not use for assertion verification.
- `jwt` v5.4.0 rejects line breaks in token segments and treats `exp: 0` as
  expired; our signer emits numeric future `exp`, and our parser must keep
  refusing tokens without `ev`/`scope`.
- `pgx` v5.14.x drops PostgreSQL 14 (hosts run 17), tightens `verify-ca`
  without a root certificate (host DSNs use `sslmode=disable` or local
  sockets), and its Go 1.27 stdlib scanner path is active under
  `GOTOOLCHAIN=go1.27.5`.
- `go-diff` v1.4.5 changes patch application on multibyte/shorter text;
  add a rebase regression test before bumping.
- `landlock` v0.11.2 keeps `landlock.V5.RestrictPaths`, and silently prefers
  `LANDLOCK_RESTRICT_SELF_NO_NEW_PRIVS` on ABI v11 kernels; capsule floor is
  unchanged.
- `go.mod` and `go.sum` are in `nix/guest-floor-paths.txt`, so every module
  change alters the guest floor digest; a new guest image is required.
- No `nix/` or workflow change is made here; `commonGoArgs.vendorHash` in
  `flake.nix` must be recomputed once both workers' `go.mod`/`go.sum` changes
  are merged, together with the compiler worker's Go 1.27.5 toolchain hash.

## Belief and remaining error

The direct modules can be upgraded in reviewable groups with two compatibility
fixes (chromedp v0.25 shot migration and webauthn v0.18 typed extensions) and
one same-API import-path move (yaml v2 fork); the remaining deferral is yaegi
v2, yaml v4 and the untested newer modernc transitive releases. This record
does not claim any suite passed locally: no heavy Go build or suite is run in
this lane, so compilation and tests are proved by lane CI and the integration
run named in the change entry and claim.
