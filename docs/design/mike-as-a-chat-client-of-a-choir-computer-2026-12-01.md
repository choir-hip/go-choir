# Mike as a chat client of a Choir computer: what it entails

Standing: undecided | kind: wanted | settled-by: nothing; one agent's reading of both repositories on 2026-12-01, not run and not checked by a second reader | note: a scoping, not a design

The owner, 2026-12-01: "Mike as service machine vs chat client of choir
computer? Hmm, I want the latter but the former seems easier. Scope out the
latter and what it entails. I think it'll be the former now and the latter
later." So Mike returns first as a service machine
([infrastructure after Exact](../definitions/choir-infrastructure-after-exact-2026-11-28.md),
station I9). This page is the later shape: Mike's front end and backend stay
a thin host-side service, and each person's Choir computer takes the place of
their Mike workstation.

**Corrected the same day.** The owner, after reading this: "The long term
Mike design is as an appagent inside a choir computer." So the later shape
is not the one this page scoped (a host-side Mike backend driving the
computer from outside). It is Mike as an app and its agent inside the
computer, registered like the other package desks. What changes in the list
below, as the lead reads it and has not designed it:

- The agent loop and its Python kernel run inside the computer. Items 2 and
  3 (a command and a two-way stream from outside) are no longer needed for
  Mike; item 2 is still wanted for the command, MCP and Choir in Choir.
- Item 10 becomes a rewrite of Mike's agent as a desk in the in-cell module
  surface, not an adapter in Mike's backend. That is the largest item and is
  not sized.
- Item 9 goes away: the person is already signed in to their computer.
- Items 7 and 8 (both vaults) and item 11 (moving each home folder) stand.
- The front end (owner, the same day): "The Mike app will become a choir
  frontend then will get published on App Store. The ui will be embedded
  into choir.news and also pop out into its own full screen web app. But
  this is probably a month away."

The facts below about what Mike uses today still hold.

Paths beginning `mike:` are in the Mike repository, read only.

## What Mike asks of a workstation today

Mike's agent loop runs on the host; the workstation only executes
(`mike:backend/src/lib/workstation/exec.ts:1-11`). Everything goes over ssh
as one user, through a per-VM relay socket.

| Operation | What it is | Where |
| --- | --- | --- |
| A persistent Python kernel | the real workload: one long-lived process per conversation, speaking JSON lines both ways, whose cells call back to the host for tools | `mike:backend/src/lib/codemode/kernel/manager.ts`, `kernel/mike_kernel/PROTOCOL.md` |
| One-shot command | `bash -lc` with a working folder, a time limit up to 30 minutes, capped output; one caller | `mike:backend/src/lib/workstation/exec.ts:56-139` |
| Files | manifest, batched write, single read, tree read, under the agent's home | `mike:backend/src/lib/workstation/files.ts` |
| Snapshot and wipe | one snapshot per turn before the first cell; btrfs on the host | `mike:backend/src/lib/workstation/snapshot.ts`, `mike:infra/node-a/workstations.nix` |
| Vault | reached inside the guest at a local port relayed to the host | `mike:infra/workstation/guest.nix:223-243` |

No port forwarding was found. `computer-helper` is not part of this: it
drives a person's own desktop.

## What a Choir computer serves from outside today

| Needed | Today | Evidence |
| --- | --- | --- |
| Read and write a file | exists | `cmd/choir/commands.go` (`files put`, `get`, `mkdir`), `internal/autoputer/files.go` |
| A home-rooted tree, a manifest, batched writes | partly: single files under the files root only; `/api/files/sync` exists and was not read | `internal/provideriface/config.go:74-82` |
| Run a command | **not built**: no command in the CLI and no route; shell runs only as a desk's capsule job | `internal/apihandler/routes.go`, `internal/yaegikernel/jobs.go` |
| A long-lived two-way process | **not built** | nothing found |
| A snapshot taken on request | partly: checkpoints and restore exist; no "snapshot now", and what a checkpoint covers of arbitrary files was not determined | `cmd/choir/commands.go:445,462` |

This answers an open line of the plan: `choir mcp` cannot run a command in a
computer today.

## The vault

Mike's vault is about 1,960 lines of TypeScript with no dependencies, plus
about 785 lines on the backend side. A VM calls it with a lease; the vault
attaches the secret, forwards only to public addresses and scrubs the reply.
A person's browser seals a secret before it is stored. Approval of a write
lease is done by the backend, not the vault.

Three things make the Go port more than a port:

- **OAuth refresh is not in Mike's vault** (`mike:docs/vault.md:132`). The
  plan asks for it, so it is new work.
- **It knows which VM is calling by a Cloud Hypervisor socket.** Choir's
  computers are Firecracker and no such channel was found in Choir's Go, so
  the port needs its own way to identify the caller.
- **Nothing like it exists in Choir.** The only "vault" in the Go code is the
  encrypted memory-snapshot volume, and the platform's own secrets vault is a
  proposal of 2026-10-22.

## Identity

Mike signs people in with an email and password; Choir with passkeys. No
link between the two exists. The later shape needs a mapping from a Mike
user to a Choir account and computer, and a scoped Choir key per person held
by Mike's backend.

## What is in a workstation

One home disk per workstation (64 GiB for the owner's, 32 GiB for the
others). The Mike workspace and skills folders are copies and can be
regenerated. Kernel variable snapshots, fetched Nix layers and anything the
agent wrote itself live only there. What is inside `ws-03` and `ws-04` was
not looked at.

## The work, in dependency order

1. The service kind, for Mike now: not built.
2. Running a command in a computer from outside (route, scope, CLI and MCP):
   not built. The plan already lists it as "driving a computer from outside";
   the command, MCP and Choir in Choir need it too.
3. A two-way stream for the kernel, or the kernel moved inside the computer:
   not built. This is the main design choice of the later shape.
4. Files: a home-rooted tree with manifest and batch. Partly there.
5. A snapshot per turn. Partly there.
6. A guest image with Python and Mike's layers: not determined.
7. People's credentials vault in Go, with caller identity and OAuth refresh:
   not built.
8. The platform's secrets vault: not built.
9. Identity mapping and per-person keys: not built.
10. A Mike backend adapter in place of its workstation library (about 1,270
    lines) and its ssh kernel launcher: not built.
11. Moving each home folder into a computer: not built.

Items 2, 7 and 8 are wanted by Choir whether or not Mike moves.

## Not determined

Whether a 4 GiB computer fits Mike's workload; what a Choir checkpoint
covers; what `/api/files/sync` does; how a hibernated computer wakes on an
outside call; how a computer's network reach compares with a workstation's,
which is proxy-only.
