# The builder service VM as a GitHub Actions JIT runner (BV3, re-aimed)

Standing: undecided | kind: wanted | settled-by: the one-shot service contract (section 4) landing, then a deployed proof that a workflow job labelled `choir-builder` runs on Node A and the guest powers off

The first BV3 was written for a queue-claim model (BV2, dropped): a runner polled the platform for jobs. It is
replaced by a GitHub Actions just-in-time (JIT) ephemeral self-hosted runner. GitHub holds the queue; the
guest only runs the runner program once.

## 1. What GitHub says (read 2026-12-09, docs.github.com REST reference)

- `POST /orgs/{org}/actions/runners/generate-jitconfig` with `name` (required), `runner_group_id`
  (required, integer), `labels` (required, 1 to 100), `work_folder` (optional, default `_work`). It returns
  201 with `runner` and `encoded_jit_config`; 404, 409 and 422 refuse. The runner is ephemeral: it takes one job.
- A GitHub App authenticates as itself with a JWT signed RS256 by its private key: `iss` is the client id or
  app id, `iat` 60 s in the past, `exp` at most 10 minutes ahead. The JWT buys an installation access token
  (`GET /orgs/{org}/installation`, then `POST /app/installations/{id}/access_tokens`); the token calls the
  endpoint above. The App's one permission is organization self-hosted runners, write.
- The runner starts with `Runner.Listener run --jitconfig <encoded>` (what `run.sh --jitconfig` does) and
  exits after its one job.
- NOT documented: how long an unused JIT registration lives. The design therefore never relies on it: the
  host keeps at most one unused config (section 3), and a boot that gets no job is bounded by the unit's
  `RuntimeMaxSec`; an abandoned registration is GitHub's to remove.

## 2. The parts

| Part | Where | Holds |
| --- | --- | --- |
| `cmd/builder-jit`, `internal/builderjit` | Node A host, unit `choir-builder-jit` (`nix/builder-jit.nix`) | reads the App key; writes the config |
| the App key | Node A host only: `/var/lib/go-choir/secrets/github-runner-app/app-key.pem`, root:root 0400 in a 0700 directory | never in a guest, the Nix store or a log |
| the config | `/var/lib/go-choir/service-secrets/builder/jit-config`, root 0400 in a 0700 directory; the site copies it to the guest's secrets disk | one single-use registration |
| the builder guest | `nix/services/builder.nix`, service `builder` | `/run/choir-secrets/jit-config`, read-only, as the unit's credential |

The guest unit `choir-builder-runner` runs `Runner.Listener run --jitconfig` as user `runner` with the config
from its credentials directory, the secrets drive hidden from it, `Restart=no`, `RuntimeMaxSec` of 6.5 h, and
`SuccessAction=poweroff` and `FailureAction=poweroff`: a boot is one job. The work folder, home, `/tmp` and
the Go caches are wiped at the start of every boot; only the nix store outlives a boot, written through the
daemon by an untrusted user with the sandbox on. The job's code is the adversary; the guest holds no key and
no other registration. The image is evaluated by the service-image test; it is not built or booted yet.

The minter refuses loudly on any error (a non-zero exit, one line with the step and the HTTP status, never a
body), never prints or logs the token, the JWT, the key or the config, requires the key file to be a regular
file with no group or other bits, and writes the config through a 0600 temporary, a sync, a 0400 mode and a
rename in the same directory: a reader sees the old file or the whole new one, and a refusal leaves the old
file alone.

## 3. How a boot gets an unused config

The decision: the unit runs `builder-jit --if-absent` (no file, one mint; a file, nothing and no API call). It is
started at host boot, by a path unit on the directory (`PathChanged`) and by a one-minute timer that is also the
retry after a refusal. A mint before the supervisor's start is not possible from the host alone, because the
start is a remote call that vmmanager answers by copying the source file to the secrets disk at that moment;
a timer alone would mint on a clock, not on a need. Absence is the signal, and the file is consumed by the
boot (section 4), so every boot finds a config that no boot has used, and a start with no config is refused
as the existing uncharged wait (`secret_missing`) until the unit has minted one. Until section 4 lands the
file is not consumed, so a second boot would present the same config and GitHub would refuse it; that is why
the builder is not started yet.

## 4. The supervisor's hold: a contract change that is written, not built

`internal/vmctl/service_supervisor.go` charges every restart of a stopped service (two looks, then
`restart(..., charge=true)`) and holds the service after `sc.ServiceMaxRestarts` (3) in `sc.ServiceRestartWindow`
(one hour). A one-job runner powers off after each job, so it would be held after three jobs an hour. The
contract (`internal/servicecontract`, `nix/service-guest.nix`) has no notion of a service that exits after
each unit of work: the catalog row, the launch, the ceiling and the status have no such field, and the site
does not say why a guest stopped. It is not hacked around here (no raised bound, no extra restart class).

The smallest correct change, which spans the catalog, the ceiling, the status and the supervisor and so is not
small enough to build without a design review:

1. A service kind `one_shot` in the catalog row and the ceiling entry (rendered from the one nix declaration,
   `choirSite.services.<name>.oneShot = true`), outside the launch digest, so changing it relaunches nothing.
2. The site's status says how the last boot ended: `exit` is `clean` when the guest powered itself off and the
   VMM exited 0, and `crash` for anything else (a signal, a non-zero status, a lost process).
3. The supervisor, for a `one_shot` row whose record is stopped with `exit=clean`: restart with no wait for a
   second look and `charge=false`, as the raised-epoch path already does. A `crash` is charged as today. The
   guard against a loop is not a minimum boot time (a legitimate job can be shorter than any threshold, and a
   clean exit just past it would loop): the guest reports that it RECEIVED A JOB (the runner's own log line,
   relayed by the health responder, so the status says `job_received`), and a clean exit with no job received
   is charged as a crash. A clean exit with a job is uncharged but bounded by a rate bound of its own (a
   count of clean exits per hour, much higher than 3, which holds the service when passed), so a loop of
   instant jobs is still stopped.
4. The launch may name `consume_secrets` (a subset of the service's secret names): vmmanager unlinks each such
   source file after it is copied to the secrets disk and before the guest boots, which is what makes absence
   the signal of section 3. The start then waits uncharged (the existing `secret_missing` wait) for a new mint.
5. The declaration, added with the contract: `choirSite.services.builder = { site = "node-a"; oneShot = true;
   vcpu = 4; memMiB = 8192; diskGiB = 96; reach = { dns = true; publicTcp = [ 443 ]; };
   secrets = [ "jit-config" ]; consumeSecrets = [ "jit-config" ]; }`, with the `serviceBudget` defaults raised to
   14336 MiB and 128 GiB (the builder, the worker at its ceiling and the probe: 12736 MiB and 105 GiB) and the
   host module `nix/builder-jit.nix` imported on Node A with `package = import ./builder-jit-package.nix { ... }`.

The related record is `docs/problems/a-deploy-that-changes-a-service-image-counts-as-a-crash-restart-toward-the-hold-2026-12-09.md`
(a planned roll is also charged); both fixes belong in the same supervisor change.

## 5. How it deploys, and what the owner places

Nothing here deploys a running builder. What lands: the minter (tested against a fake API), the guest image (an
output of `nix/service-images.nix`, which builds one image per `nix/services/*.nix`), the host module and its
package (imported by no host) and the cpu.weight of 25 for any service VM's cgroup. No service declaration
exists, so no catalog row, no ceiling entry and no boot.

The owner places one file on Node A, before the builder is declared: the App's private key at
`/var/lib/go-choir/secrets/github-runner-app/app-key.pem`, root:root, mode 0400, in a directory of mode 0700. It
is not placed by this change and nothing creates it. The org name, the App id and the runner group id (3) are
options of `nix/builder-jit.nix`, given by whoever imports it, not constants of the code.

Nothing runs jobs until a workflow targets the label: no change under `.github/workflows` is made here.
The fork-pull-request approval setting (all external contributors) is an org setting the owner set and verified
on GitHub's settings page; nothing in this tree proves or enforces it. The
runner carries `self-hosted`, `linux`, `x64` and `choir-builder`; a workflow job with
`runs-on: [self-hosted, linux, x64, choir-builder]` is the owner-gated step that sends a job to it. With the setting above a
fork pull request waits for the owner's approval before its job can reach the runner.

## 6. Residuals and bounds

- The job can read the JIT config (the unit's credentials directory and the runner's argv, as the same user)
  and the runner's own `.credentials` file. The config is single-use and spent once the runner has registered;
  the runner credential is scoped to that runner and wiped with the work folder at the next boot. Neither is a
  host secret. The jobs of an unapproved fork cannot run at all (the approval setting).
- Labels: the REST reference describes `labels` as "the names of the custom labels to add to the runner" and is
  silent on whether `self-hosted`, the OS and the architecture are added for a JIT runner; its example lists
  `self-hosted` and `X64` among them. The request therefore names `self-hosted`, `linux`, `x64` and
  `choir-builder`: omitting the defaults risks a runner no `runs-on: self-hosted` job matches, while naming them
  is what the reference's own example does.
- Disk. The guest's nix store overlay (`/mnt/persistent/nix-rw`) and the nix daemon's `TMPDIR`
  (`/var/lib/nix-build-tmp`) persist across boots on the 96 GiB data disk, and nothing collects garbage: a job
  can fill the disk over many boots, and a full disk fails every later boot. Before the declaration lands there
  must be either a garbage-collection and size bound at the start of each boot (collect when the free space is
  under a floor, wipe `nix-build-tmp`) or a rule that the data disk is recreated when it is full. Not built.
- Reach. The service reach policy (`internal/vmmanager/service_tap.go`) admits `dns` and `publicTcp` by port to
  any forwarded destination, not to public addresses only, and the host's rule dropping new inbound traffic is
  on service taps, not on computer taps. A declaration with `publicTcp = [ 443 ]` for code that is the adversary
  needs a destination restriction (public addresses only, so no other guest or computer is reachable) and a test
  of it first. This is a precondition of the declaration, not built here.

## 7. Not proved

That the image builds and boots (nothing was built; the Mac has no Linux builder); that `Runner.Listener` accepts
`--jitconfig` with `--startuptype service` from the pinned nixpkgs package (2.338.0 at the pin; read from its
module, not run); that a Firecracker guest's `poweroff` ends the VMM process with status 0; the writable
nix-store overlay on the data disk; the real GitHub API (the tests use a fake built from the reference);
the path unit's firing on a consumed file (no consume exists yet).
