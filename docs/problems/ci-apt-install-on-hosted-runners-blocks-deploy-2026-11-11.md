# CI jobs that install tools with apt fail when the runner cannot reach the Ubuntu mirrors, and that blocks the deploy

Date: 2026-11-11. Status: fix in review (options 1 and 2); cause outside the repo.

## Problem

Two CI jobs install a tool at run time on a GitHub-hosted runner:
Heresy Detector installs ripgrep with `apt-get install`, and Package
Modularity installs Playwright's browsers with their system packages. When
the runner cannot resolve `security.ubuntu.com`, `archive.ubuntu.com` and
`azure.archive.ubuntu.com`, both jobs fail before they read a line of our
code. "Go Vet + Test + Build" then fails as the aggregate, and "Deploy to
Staging" is skipped.

## Evidence

CI run 43033568565 on main at 42d54ab43 (the web default themes), started
13:55Z: five attempts between 13:55Z and 14:46Z, each failing in the same two
jobs with `Temporary failure resolving 'security.ubuntu.com'` and
`E: Failed to fetch ...`. Every other job passed, among them Build Frontend
and the Go tests. githubstatus.com reported no incident at 14:55Z. The
docs-only run before it (43033191350, 13:53Z) passed; it runs neither job.

## Belief

The failure is the runner's network or the Ubuntu mirrors, not the change:
the failing step is the tool install and the error is a DNS failure. Confidence
high for "not our code", low for where the outage sits.

## Cost

An owner-requested visible fix (the default theme) and the Autoradio desk
slice (6f0c773ed) sat on main undeployed for over an hour.

## Remaining error and options

Not yet known how often this happens; this is the first record. Options: have the heresy job use the runner's own grep or a pinned ripgrep
binary fetched from our own release cache; cache Playwright's browsers and
system packages between runs; move both jobs to the Node B runner, which has
the tools from the Nix shell. Each touches `.github/workflows/ci.yml`, a gate
file, so it needs the gate-change trailers and a review.

## Option taken

Neither job installs from the Ubuntu mirrors on the path that must succeed.
Heresy Detector fetches the pinned ripgrep 15.2.0 musl binary from GitHub
releases and checks its SHA-256 (the digest matches the release's published
`.sha256` asset). Package Modularity installs Chromium from Playwright's CDN
(`playwright install chromium`), tries `install-deps chromium` three times as a
best-effort step that warns on failure, then a launch check fails the job
loudly if Chromium cannot start. No checking step was changed or relaxed.
Not yet shown: that Chromium launches on ubuntu-24.04 without the apt step; the
first CI run with the mirrors down is that proof.

## Recurrence, 2026-12-08 and 2026-12-09

The step that installs PostgreSQL on the runner (`.github/actions/install-postgres`, `apt-get install postgresql` when the image lacks it) failed with exit 100 in these lane runs. In each, the failing step read no line of the change:

- 47981988804 (snapshot-alarm, 12-08 03:50Z);
- 48032535354 and 48049476578 (s6-proof-fit, 12-08 09:44Z and 11:24Z);
- 48141146857 (r7-contract, 12-08 19:21Z);
- 48249342635 (k7-train5, 12-09 07:07Z);
- 48334918886 (tstt-worker, 12-09 15:19Z);
- 48337320970 (k7-alert-flood, 12-09 15:31Z);
- 48379821076 (k7-alert-cut, 12-09, beside a vmctl test flake).
- 48618826759 (pacing-out, 12-10 18:39Z, race shard 7, beside a yaegikernel test whose clock check is wrong). The fix below is built and pushed as `lane/ci-pin-2404` and has not landed; main still asks for `ubuntu-latest` in 28 places.

That is 7 of the 80 most recent failed runs, found by grepping each run's failed log for exit code 100 and apt errors. Two landings on 12-09 were delayed by it.

Cause, found on run 48337320970: this is not a network flake. The failing job ran on `Image: ubuntu-26.04` (runner-images ubuntu26/20261207.23) and failed with `E: Unable to locate package postgresql-18-pgvector`. Twenty-six jobs in `.github/workflows/ci.yml` ask for `ubuntu-latest`, which GitHub is moving to 26.04 job by job. 26.04 ships PostgreSQL 18, and its own archive has no `postgresql-18-pgvector` (that package comes from PGDG). `install-postgres` finds the binaries, sees pgvector missing, and `apt-get install` fails. Jobs still on 24.04 pass, which is why it looks intermittent. It will become every job as the rollout completes.

Fix, not yet made (yellow, CI only), two options:
1. pin `runs-on: ubuntu-24.04` on the jobs that use `install-postgres`, as two jobs already do; or
2. have `install-postgres` add the PGDG apt source before installing pgvector.

Option 1 is the smaller change and keeps PostgreSQL at the version tested today. Option 2 keeps up with the image. Either way the version the tests run on should be stated, since home runs PostgreSQL 17.

## 2026-12-10: the pin to ubuntu-24.04 is wrong now, and was dropped

Option 1 was built (lane `ci-pin-2404`) and its own lane run, 48438308166 (00:17Z), failed 19 jobs. Each failure was in `install-postgres` on `Image: ubuntu-24.04` (image version 20261111.635). That image now carries no PostgreSQL server, so the action installed Ubuntu's PostgreSQL 16 with Ubuntu's pgvector 0.6.0. The action then refused with "pgvector 0.8.0 or later is not installed for PostgreSQL 16 (found: 0.6.0)". In the same hour, ubuntu-26.04 runs passed the step: lane runs 48432989501 (23:45Z) and 48435693408 (00:00Z) installed `postgresql-18-pgvector` 0.8.1-2ubuntu0.1 from the 26.04 archive. The package whose absence caused the exit 100 is in that archive now.

So the pin was dropped, and no CI file changed. Neither image is a stable choice, because each depends on what the runner image ships that week. Option 2 (`install-postgres` installs a named major version from PGDG, with its pgvector) remains the durable fix. The version it names should match home's major version (17 today; Node A's standby is also 17). Not built. Belief: the 26.04 failures stop as long as the 26.04 archive keeps `postgresql-18-pgvector`. Remaining error: the tests run on PostgreSQL 18 and production runs 17.
