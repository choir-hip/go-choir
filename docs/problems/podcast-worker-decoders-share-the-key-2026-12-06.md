# The podcast worker's decoders ran beside its operator key, and were separated

Three rounds had one fault in common: a containment that depends on something staying true at run time, with nothing forcing it (a fence on a process that held both key and parser; then a flag read once at start, a Lstat before an open, a sparse file, an unbounded private tmp).
The rule applied to every unit and file here: a boundary is a property that systemd or the filesystem enforces for the life of the process (BindsTo and PartOf, a mount option, a file mode, an O_NOFOLLOW open of the descriptor that is then read, a preallocated size, a capped tmpfs), never a check made once.
A check may remain as a second line only with its gap stated: the table watch runs every 5 s with 1 s accuracy, so a table flushed by hand leaves the feeds unit unfenced for at most about 7 s.
What the rule caught beyond the reviews is listed in docs/changes/2026-12-06-podcast-worker-service-unit.md.
Rounds: (1) fenced the process that held both; (2) fenced it better; (3) split it, with the fence and the spool still checked once; (4) enforced by manager and filesystem.

Date: 2026-12-06. Status: separated in `nix/podcast-worker.nix` (two processes); residuals below.

## Problem

`podcast-worker serve` downloaded audio from third-party feeds and handed it to two native decoders, ffmpeg and parakeet-cli, as children of the process that held the operator API key. A decoder exploited by hostile audio ran as the worker's user, in its mount namespace and with its environment, and could read `$CREDENTIALS_DIRECTORY/podcast-api-key`. Two reviews of the one-process unit returned the same blocking finding; fencing the process (a network fence, a sandbox) could not separate two things that shared a uid.

## What the key can do (the broad scope, stated exactly)

Read from `internal/proxy` (not changed by this work; changing auth is a red change of its own):
- `requiredAPIKeyScope` asks `read:runtime` for GET, HEAD and OPTIONS and `write:runtime` for any other method on every route that is not `/api/precommit/`, `/api/base/` or `/api/texture/`. The key carries those two scopes today.
- `authorizePlatformOperator` lets an API key through when it has that scope, is not bound to a computer, and its account is on the platform operator roster. Its callers: the four podcast routes (GET and POST `.../operator/podcasts/episodes`, PUT `.../transcripts`, PUT `.../clips`, PUT `.../feeds/listed`), `HandlePlatformOperatorCapacity`, `handlePlatformOperatorStatus`, `authorizePlatformComputerAct` and `handlePlatformOperatorGuest` (the platform computers' acts), and `HandlePlatformOperatorTakeYank`. The same scopes also open the account's generic `/api/*` runtime routes. I did not trace what each operator act demands further (an owner-act receipt may be required by some).
- No narrower scope exists. A scope that carries only the podcast routes would shrink every residual below.

## The fix, as built

Two processes, two fixed users, one spool (`nix/podcast-worker.nix`, header):
- **feeds** (`cmd/podcast-feeds`, user `go-choir-podcast-worker`): Go only. Its import graph has no `os/exec` and its sources no other way to start a process, and a test fails if that changes (`TestFeedsBinaryCannotStartADecoder`); the decoder start is a hook (`podcastworker.ExecRun`) that only `cmd/podcast-decode` and `cmd/podcast-worker` install. It alone holds the key (LoadCredential), polls the feeds, downloads enclosures through the guarded client into the spool and posts results. Network: its own fence (default-deny nftables chain for its uid: of the machine's own addresses only tcp 443, elsewhere tcp 80 and 443 and port 53) plus `IPAddressDeny`.
- **decode** (`cmd/podcast-decode`, user `go-choir-podcast-decode`): runs ffmpeg and parakeet-cli. `PrivateNetwork`, a deny list for every socket family, no credential, no access to the feeds unit's state or the host secrets, the models read-only (fetched and verified by a third unit, re-verified at start).
- **the hand-off** is files in a fixed-size ext4 image (`spoolGiB`, default 8) mounted noexec: `in/<id>.audio` and `in/<id>.job.json` written by feeds, `out/<id>.result.json` written by decode, polled (no path unit or socket: nothing to trigger, nothing to guard, and a restart of either side loses nothing). The feeds side makes up the id (128 random bits) and reads a result only for the job it awaits: regular file (Lstat before open, same file after), at most 64 MiB, strict JSON with no unknown field (the schema has no path, address or command), words, times, tracks, errors and the span count bounded; a result nobody awaits is deleted unread. A full spool is a back-off (`ErrLowDisk`), never the root filesystem.

## Belief

After the split a decoder exploit yields the decode user's reach: the spool (bounded), the read-only models, and a network namespace with nothing in it. It no longer yields the key. What can still yield the key is the feeds process: a bug in Go's HTTP or XML handling on what feeds and enclosures serve, or in the reading of the decode side's JSON (a small, strict, bounded schema). The key's scope is the same broad one, so that residual is large in effect and small in likelihood.

## Remaining error

- Not measured: any exploit of ffmpeg, parakeet-cli, or the feeds side's Go parsers on this input.
- Not proved on the host until the live tests in the change entry have run: that the decode unit can read no key, that the spool image mounts and fills at its bound, that the fence's default-deny works for the feeds uid.
- An RCE in the feeds process could use raw syscalls to start a process; there is no seccomp rule against `execve` (the unit's own start needs it). The graph test says the code cannot, not that the process cannot.
- The decode user can write anything within the spool and read what the spool group can (the audio, and the feeds side's results if it were to look).
- The module is written for a service VM's guest configuration to import unchanged (K6 S1); no host imports it. Its three nix files are excluded from the guest content digest, so a computer's guest closure is never refreshed by them; that no computer's guest reads them is checked by the evaluation gates (`scripts/test-guest-digest-closure-eval.sh`, `scripts/test-podcast-worker-eval.py`), which run locally and in the lane's `Nix Evaluation Gates` job (`scripts/gates --nix`), never by the deploy.
