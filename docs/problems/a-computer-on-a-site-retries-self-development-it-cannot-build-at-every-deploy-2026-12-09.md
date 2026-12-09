# A computer on a site retries self-development it cannot build, at every deploy (2026-12-09)

Standing: governing | kind: happened | settled-by: the drill computer on Node A makes no engineering run for a rebase it cannot build after the next platform deploy, and the relay's log names every route it refuses

## Problem

The drill computer (on Node A since 2026-12-07) ran two engineering capsules today. Home admitted them at 10:31:43Z and 11:12:06Z, and they made about 1,160 model calls. Neither could succeed: the computer's self-development candidate needs the host build, and the site relay refuses the host build route. Each time a deploy moves the platform base, the computer asks engineering to rebase its applied changes onto the new base. Each attempt then fails at the host build with a 403. Nobody was signed in to the drill account.

## Evidence

- **The computer's own document** (screenshots from the owner, signed in to the drill account) says:
  - "Relay 403: d9b2cc79, 5be6969f, 27f32634, d9312396, 11345476, 6ba04aa4 and 1c8f4c06 failed/not applied; existing release remains".
  - "Rebase of applied 2444c1fa requested onto base 062de8d3; new candidate failed at consensus host build (403 not relayed). No application; work remains open pending platform relay resolution."
- **The relay closes the route on purpose.**
  - The host build is `POST /internal/computers/selfdev-builds` and `GET .../selfdev-builds/<job>` (`internal/hostbuild/client.go:17`; served by `internal/platform/host_build.go:90`).
  - It is not in the relay's allowlist (`internal/siterelay/routes.go:57`). The file's header names "host builds" among the routes closed on purpose.
  - The refusal is `403 service_restricted`, "this route is not relayed to home" (`routes.go:214`).
- **The parity test covers this route, as closed.** `internal/siterelay/routes_parity_test.go:101-102` lists both host build calls as closed with the reason `whySelfDev` (`:58`): "self-development from a site is a named residual of docs/reference/COLD-MOVE.md (owner question 6 of the paper-on-a-site design)". So this is not the paper's missing-route defect: the route audit saw this route and recorded it as closed.
- **The default was written down.** Question 6 of `docs/design/the-paper-on-a-site-2026-12-07.md` (`:625-628`) says: "Default: stays closed and named; a computer whose owner uses self-development is not moved to a site, and G1's need table can say so when the owner wants it enforced." COLD-MOVE (`:242`) also says that a computer on a site cannot run self-development or package work. The capsule mirrors (ports 8088 and 8089) are not relayed either.
- **The move warned and went ahead.** The lead moved the drill computer to Node A on 2026-12-07 at about 05:35Z for the durable-hosts drills. The move's answer was `accepted`, with a warning that began "on a site this computer cannot do the following today: POST /internal/computers/selfd…" (the lead's move log). The computer's self-development mode stayed `apply`.
- **The relay counted the refusals but did not name them.** Home's site relay journal on port 8086, site node-a, shows 30 one-minute windows with `refused 1` since 2026-12-08T05:51Z, the earliest the journal holds. Today's are at 01:12, 01:40, 03:52, 04:48, 05:36, 07:43, 08:34, 09:38, 10:10, 10:25, 10:57, 11:06 and 11:22Z. The summary line prints only the five busiest routes (`internal/siterelay/ingress_stats.go:150-175`), so none of these lines names the refused route. That they are the host build is inferred from the code and the computer's document, not read from the relay.
- **The rebase on each new base is by design.** `internal/agentcore/clean_rebase.go:1-45` (owner ruling 2026-11-04, "clean rebases without approval") makes one attempt per (operation, booted base) pair and never retries that pair. A failed attempt mints the rebase notice, and the model route (management, then engineering) takes it from there. That model route is where the calls went.

## Belief

Each part behaves as written, and together they spend money on runs that cannot succeed:

- the relay refuses a route that was closed on purpose and named;
- the move warned but did not refuse, and nothing enforces the owner's default;
- the clean rebase tries once per new base, as ruled;
- management then sends engineering to rebuild on every new base, although the reason for the failure (a platform refusal of the route) is the same on every base.

The computer cannot tell "my change does not build" from "this placement cannot build anything". It gets a 403 and retries on the next base.

## Remaining error

- The refused route is inferred, not read. The relay does not log refused routes by name. A refused route should always appear in the summary line.
- The figure of 1,160 model calls is from the interface's reading of the gateway. I have not recounted it.
- Other computers on Node A with self-development in `apply` mode would do the same. That is not checked.
- The fix is a choice between two things:
  - enforce the default, so a computer on a site does not attempt self-development and says so;
  - or answer question 6 with yes, and relay the host build and the capsule mirrors.
  The second widens what a site may ask of home and adds an egress path through the mirrors. The default stands until the owner answers.
