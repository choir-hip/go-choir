# A Go test run sent through `choir run start` returns nothing: the capsule's module download fails, and three statuses misreport (2026-12-09)

Standing: governing | kind: happened | settled-by: one `choir run start` on the drill computer that runs one package's Go tests returns the exit code and log in under 10 minutes with every status true, or a record that retires the path in favour of the builder service VM

## Problem

The owner asked whether the choir CLI could take build and test work off the Mac with no new code. One trial on the drill computer ran one package's tests from a lane branch through `choir run start`. It returned no exit code and no log in 30 minutes. Along the way, three statuses said something untrue.

## Evidence (2026-12-09, 00:12Z to 00:45Z; the drill computer only)

- **Submission and ids.** The submission is `314a7687-daf4-5f4d-9fb4-b0b96a0e4aa2`, the engineering assignment `run:assignment-2bb40b310e0219608d866d51`, and the trajectory `21039048-e3a2-5f71-8cff-aabab476d51a`.
- **What worked.** Engineering opened a capsule at 00:14:16Z. The capsule cloned the public GitHub repository, checked out `lane/train1` at 9534fa118, and had git and go1.26.10 linux/amd64.
- **The module download.** `go test ./internal/servicecontract/...` started at 00:15:00Z with a cold module cache. It showed "running" for about 14 minutes with no events. At 00:29:35Z the agent reported a 502 from the Go module proxy during the dependency download. The retry showed "running" again, and the run was cancelled at 00:43Z. No result file was written: `choir files get` on the artifact directory returned 404.
- **Statuses that misreported:**
  - The run reported "running" while `computer status` showed the computer hibernated.
  - `choir trace tail` failed with 503 reading operations on that computer.
  - The submission's status reads `completed` with error null, although the work was cancelled and produced nothing. The trajectory settled at 00:44:14Z, a minute after the cancel.
- **Cost.** About 12 model calls (11 engineering calls to DeepSeek-V4.1-Flash, at least one Texture call), counted from the trace. `choir subcalls` holds judge records only.

## Belief

- The 502 most likely comes from the capsule's egress path to the Go module proxy (`proxy.golang.org`, or the repo's own `cmd/goproxy`). This is not yet read from the capsule's egress logs.
- "running while hibernated" and the `completed` submission status suggest that the submission record and the computer's lifecycle are read from different places that do not agree.
- None of the three is diagnosed.

## Remaining error

- Which proxy answered 502, and whether a warm cache would have avoided it.
- Whether `files get` returns a result file when one exists.
- Whether the hibernated reading was the computer hibernating mid-run, or a stale status.

## Consequence

`choir run start` is not used as a build offload. The offload is lane CI now, and the builder service VM next (docs/design/builder-service-vm-2026-12-08.md, the three-day version).
