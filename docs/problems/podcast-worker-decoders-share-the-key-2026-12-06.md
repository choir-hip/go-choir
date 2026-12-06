# The podcast worker's decoders run beside its operator key on Node B

Date: 2026-12-06. Status: stated residual of `nix/podcast-worker.nix`; the destination is a service VM.

## Problem

`podcast-worker serve` downloads audio from third-party feeds and hands it to
two native decoders, ffmpeg and parakeet-cli. A decoder exploited by hostile
audio runs as the worker's user, in the worker's mount namespace, and can read
`$CREDENTIALS_DIRECTORY/podcast-api-key`, the operator API key.

## Evidence

Read from code:
- `internal/podcastworker/transcribe.go`: both run as `exec.CommandContext(ctx, binary, args...)` with no `Env`, so they inherit the worker's whole environment, `CREDENTIALS_DIRECTORY` included, and the same uid and mount view.
- `cmd/podcast-worker/main.go` reads the key once with `os.ReadFile(*keyFile)` and keeps it in memory, but the credential file stays where systemd put it: a ramfs the unit's user cannot unlink.
- `nix/podcast-worker.nix`: `CapabilityBoundingSet=` is empty and `RestrictNamespaces` is on, so the worker cannot make a user or mount namespace for its children; `setpriv`, `unshare` and a second unit are not available inside the sandbox.
- What the key opens, from `internal/proxy`: `requiredAPIKeyScope` asks `read:runtime` for a GET and `write:runtime` for any other method on every route that is not `/api/precommit/`, `/api/base/` or `/api/texture/`. `authorizePlatformOperator` (platform_operator_computers.go:121) lets an API key through when it carries that scope, is not bound to a computer, and its account is on the platform operator roster. Its callers: the podcast routes (GET and POST `.../operator/podcasts/episodes`, PUT `.../transcripts`, PUT `.../clips`, PUT `.../feeds/listed`), `HandlePlatformOperatorCapacity`, `handlePlatformOperatorStatus`, `authorizePlatformComputerAct` and `handlePlatformOperatorGuest` (the platform computers' acts), and `HandlePlatformOperatorTakeYank`. Beyond the operator routes the same key works on the account's generic `/api/*` runtime routes. I did not trace what each operator act demands further (an owner-act receipt may be required by some of them).

## Belief

On a host unit there is no separation of the key from the decoders that the sandbox can give without rewriting the worker. A decoder exploit yields a key that can write transcripts and clips on the paper and reach the other operator routes above. The network deny list and the interface restriction keep an exploited decoder from reaching home's own services, and the lack of AF_UNIX keeps it from the host's sockets, so the key is the thing it can take, not the host.

## Remaining error

Not measured: any exploit of ffmpeg or parakeet-cli on this input. The worker feeds ffmpeg only files it downloaded itself (`-protocol_whitelist file`, playlists refused), which narrows the reachable demuxers but is not a proof.

## What would settle it

The service VM form: the worker and its decoders in a guest that holds one key scoped to the podcast routes, with no host secret in reach. Until then the unit is a stopgap the owner chose (2026-12-06) so transcription runs unattended. A narrower key (a scope that carries only the podcast routes) would shrink the residual on either host; none exists today.
