# Cold move: runbook and requirements

Station M5 of [the multi-host design](../design/multi-host-2026-12-02.md).
What is built and what is not: [the change entry](../changes/2026-12-03-cold-move.md).
**Only the drill computer is moved with this** (owner, 2026-12-02: the drill
account, never the paper or the owner's computers). That rule is the page's, and
since station G1 the code also refuses what failed on 2026-12-06: the preflight
refuses (typed `409`, before the hold, the fence or any copy) a move to a site
whose relay is closed to a route the computer's work needs. For the platform
computer (critical_protected, public_platform) the needs are the publication
route, the support-verdicts, story-relations, story-entities and
entity-candidates routes and the snapshot-root route
(`siterelay.NeedsOf`, read against the relay's own allowlist; the refusal ends
by itself in the build that relays them, and no setting changes it). Any other
computer of a known class is admitted, and its receipt's `warnings` says what a computer on a
site cannot do today. The class set is closed: a class the need table does not
know, an empty one, or one that cannot be read refuses a move to a site (a test
fails when `warmness_policy.go` declares a class the table lacks). A move to home
is never asked (home is the endpoint that mints its own credentials; no table is
read). A `resume` of a row already `moving` toward a site that cannot carry the
work is refused (`409`, "abandon it") while an abandon is still possible, that
is while the row recorded a tape head and the tape still reads it; once the target
has appended (steps start, verify, bind, complete) or no head was recorded, only
forward remains and the resume goes on carrying the warning. The check refuses a resume ONLY when every input was read (the class, the relay, the recorded head, the tape) and says abandon is possible; an input that cannot be read means "cannot tell" and the resume goes forward with a warning naming it. A panic in a detached act is logged, the row is marked `failed@panic` and the lock released. What the check does
NOT do: a `restart` or a refresh of a computer already placed on such a site is
not refused (a refused start leaves the computer down); its answer carries the
warning, `/health` `cold_move_incapable` counts such placements, and the internal
`.../cold-moves/stuck` route lists them (`incapable`). The remedy is a move home.
The refusal is only as complete as the need table
(`siterelay/needs.go`, kept by hand) until station G2's parity test lands. The route that moves a computer is operator-only:
`isInternalCaller` (`internal/vmctl/handlers.go`) needs a loopback or unix-socket
transport and the host-internal credential, `placement.Relayed` refuses a request
that came through a relay, and the proxy does not forward `/internal/vmctl/`.

Run everything from a shell on home (Node B). `$TOKEN` is the host-internal
credential read from its file on the host; never paste it into a file or a log.

## The mover is operator-stepped

`move` runs forward only. Any failure or doubt at any step stops, writes
`<kind>@<step>` into the placement row's `stuck` column and leaves everything as it
is: the source is not restarted, the target is not stopped, the image stays aside,
nothing is retried. A crash of home's vmctl leaves the row as it was; at boot vmctl
only re-makes the image holds (the host controller does) and logs every row that
needs an operator (`COLD-MOVE-STUCK`). `/health` reports `cold_move_stuck`, the
count of rows that say stuck or are still `moving` with no process behind them.
Nothing resumes, abandons or resolves by itself. Two operator acts, each naming the
computer and the epoch of the row you read, each re-reading the row before every
step and aborting if it changed:

- `resume`: forward again from the recorded step (earlier steps are verified again);
- `abandon`: the rollback.

Kinds in `placements.stuck`: `failed@<step>` (a step failed or was in doubt),
`holding@hold` (the intent to hold the image is written; the hold may or may not
have happened), `abandoning@<step>` (an abandon is under way: run it again),
`tape_ahead@abandon` (an abandon was refused because the tape moved).

## Enrolling a site (the lead, once per site)

Home's vmctl moves a computer to a site only with (1) an instruction key it holds,
(2) the site's row in `sites` with its endpoint and its relay's key id, and (3) a
site that holds home's public key and listens for home over the tunnel. No
environment variable names a site: a site's endpoint is read from its row at the
time of every move, and a home with no site enrolled behaves as it always did.

Which site is home is not configured anywhere: the sites table says it, in the one row that holds the `home` role (a unique index allows at most one; a draining home is still home). Only a vmctl in the home role seeds that row, with its own `VMCTL_SITE_ID` (default `node-b`), on a database that has none; the gateway, corpusd and `choir-bundle` never create it. A vmctl in the home role refuses to start unless its own site id is the table's home (the error names both and says `vmctl adopt-home`); a site's vmctl has no database and is told no home. The proxy takes its own site from `PROXY_SITE_ID` if set, else from the `site_id` of the placements snapshot (the id of the home vmctl that serves it); until a snapshot has landed it does not use its view. To change home: finish or abandon every move, move every computer off the old home (`adopt-home` refuses while any placement that is not `removed` names it), stop every control service on both hosts, run `vmctl adopt-home <old> <new>` (the new home must be an enrolled, active site; the old home's row keeps `site` and is marked as a former home, so repeating the command is quiet while reversed arguments are an error; it has no host key or endpoint, so enrol it before placing anything on it), swap the hosts' configurations (`VMCTL_ROLE=home` and `VMCTL_SITE_ID=<new>` on the new home's host, `VMCTL_ROLE=site` on the old; `PROXY_SITE_ID` only where a host sets it, to its own site), then start them. The old home's vmctl in the home role will refuse to start. A home host mislabelled `VMCTL_ROLE=site` starts as a site (with a loud log line if the control database is configured); this is an accepted residual.

Placeholders: `<site>` the site id (for example `node-a`, never `node-b`);
`<site-tunnel-addr>` the site's address in the tunnel (default `10.66.0.2`);
`<vmctl-port>` the port the site's vmctl listens on (its `VMCTL_PORT`, not 8083).
`$TOKEN` is read from its file on home and never pasted anywhere.

1. **Home's key (nothing to make).** Home's activation generates the instruction
   key at its first boot of this change: private half
   `/var/lib/go-choir/secrets/home-instruction-key` (root 0600, loaded into vmctl
   as the credential `choir-instruction-key`; vmctl cannot read the directory), public
   half **`/var/lib/go-choir/secrets/home-instruction-key.pub` on Node B**; read it as
   root: `cat /var/lib/go-choir/secrets/home-instruction-key.pub`. Never in this repository.
   **Rotation:** a site holding the old public half refuses every instruction, so
   give every site the new public half first: make the new pair elsewhere
   (`openssl genpkey -algorithm ed25519`), put its public half on each site and restart
   its vmctl, and only then replace `home-instruction-key` on Node B (delete both
   files and redeploy). Do not move a computer in between.
2. **The site holds home's public half.** On the site (Node A), as root, create
   `/etc/choir/home-instruction.pub` with the text printed above (or name another
   file with `VMCTL_HOME_INSTRUCTION_PUBKEY_FILE`), then restart the site's vmctl.
   Its journal says `SITE MODE` and no longer says `no home instruction key`.
   **The forwarding key (a second, separate pair; the same step).** A person's
   browser reaches a computer on a site through home's proxy, which forwards the
   request over the tunnel to the site's vmctl, signed with a *forwarding key*. It is
   not the instruction key: the proxy never holds the instruction key (it starts and
   stops computers); the forwarding key can only reach a computer the site already
   runs, at the placement epoch the request names. Home's activation generates it
   too: private half `/var/lib/go-choir/secrets/home-forward-key` (root 0600, loaded
   into the proxy as the credential `choir-site-forward-key`), public half
   **`/var/lib/go-choir/secrets/home-forward-key.pub` on Node B**. On the site, as
   root, create `/etc/choir/home-forward.pub` with that text (or name another file
   with `VMCTL_HOME_FORWARD_PUBKEY_FILE`, in `choirSite.vmctl.environmentTail`), then
   restart the site's vmctl. Its journal then does not say `no home forwarding key`;
   until it has the file, the site starts and stops what home instructs and refuses
   every forwarded request (`403`). Rotation is the instruction key's: the new public
   half on every site first, then replace the file on Node B.
3. **The site's vmctl on the tunnel.** In the site's own configuration set
   `choirSeam.vmctlOverTunnel = true;` and `choirSeam.vmctlPort = <vmctl-port>;` (an
   integer that is none of the relay's ports 8082, 8083, 8084, 8086, 8087 or the
   ingress's +10000; `choirSite.vmctl.environmentHead` and `environmentTail` must NOT
   set `VMCTL_PORT` or `SERVER_HOST`: the module sets both and the evaluation fails
   if they do). The site's vmctl then binds the tunnel address `<site-tunnel-addr>`
   only, after the interface, and: the fence admits TCP to that one port from home's
   tunnel address; and the module's own chain drops that address and port for every
   interface but the tunnel and loopback (iptables: chain `CHOIR-TUNNEL-VMCTL`;
   nftables: a drop at the top of the module's input chain), so a guest tap's packet
   never depends on the host firewall. Because the server has one listener, vmctl no
   longer answers on `127.0.0.1` on that site: nothing in `nix/` calls a site's vmctl
   on loopback (the relay's loopback port 8083 is the relay's, not vmctl's); an
   operator on the site reaches it at `<site-tunnel-addr>:<vmctl-port>`. On the
   tunnel address `/health` is a bare `{"status":"ok"}`. The tunnel itself needs the
   two peer files on each host (`/etc/choir/tunnel/peer-public-key` and
   `peer-endpoint`; see `nix/choir-site-seam.nix`): with none, every seam unit is
   up, closed and inert, and no unit fails.
4. **The site's relay key id**, on the site: `siterelay key-id
   /var/lib/go-choir/site/site-signing-key.pub` (the binary is `system.build.siterelay`
   of the site's configuration) prints `<key-id>`; keep it.
5. **Enrol it on home** (the row starts `joining`). Set `EP` in the shell first to
   the site's endpoint (`http://` then the site's tunnel address, a colon, its vmctl
   port):
   ```
   curl -s -X POST -H "X-Choir-Internal-Token: $TOKEN" \
     -d '{"site_id":"<site>","host_key_id":"<key-id>","endpoint":"'"$EP"'","arch":"x86_64","backend":"firecracker","capacity":"{\"guests\":8}"}' \
     http://127.0.0.1:8083/internal/vmctl/sites
   curl -s -H "X-Choir-Internal-Token: $TOKEN" http://127.0.0.1:8083/internal/vmctl/sites
   ```
   `201` is a new row, `200` the same fields again (nothing changed), `400` a bad
   field (the answer says which), `409` the site holds a computer or a move is
   headed there and the fields differ, or home has no tunnel configured (no seam: no
   endpoint is valid). The home's row is never changed by this route, and a change to
   an existing site bumps its epoch. An endpoint is exactly
   `http://<IPv4 address>:<port>`: the address inside home's tunnel network
   (`VMCTL_TUNNEL_NET`, from the seam module), not home's own, not the network or
   broadcast address, not loopback, not in a guest pool; no host name, no https, a
   numeric port. The same rule is applied again when a move reads the row, so a row
   written by hand is refused too.
6. **Make it active** with the epoch the list shows:
   `POST /internal/vmctl/sites/<site>/state {"state":"active","expected_epoch":N}`.
7. **The same guest release on both hosts** (below).
8. Home reports every fence active: `GET /health` of the gateway and of corpusd
   show `placement_fence.active: true` (the move refuses otherwise, typed).
9. Not between 02:30 and 03:00 UTC.

### How a browser reaches a computer on a site

Nothing is configured per site on home beyond the row of step 5. For each request
the proxy reads the computer's placement and the site's row from the view it
already holds. A computer `placed` on this site is served as it always was. One
placed on another site is sent to `<endpoint>/internal/site/forward/<the guest's path>`
with the person's identity headers (the proxy's alone) and a signature, by the
forwarding key, over the site, the computer, the placement epoch, the time, a nonce,
the method, the path, the query and the identity. The endpoint is the row's, held at
every request to the rule of step 5 (inside the tunnel network, not home's own
address, not a guest pool, a literal address); one that fails is the typed
`site_not_configured` 503 and nothing is dialled. `PROXY_SITE_ENDPOINTS` is gone: an
environment variable naming a site is ignored with a log line. The proxy's unit
learns `VMCTL_TUNNEL_NET` from the seam module, as vmctl does; with no seam no site
is reachable and every remote placement is that same 503.

The site's vmctl (`internal/vmctl/site_forward.go`) verifies the signature, the
window (30 s each way) and the nonce (remembered in memory; a forward signed before
the site's vmctl started is refused with a retryable 503, as its instructions are),
then looks in its own record for the computer: it must be running here, at exactly
the signed epoch, above every stop floor. A computer this site never started, one at
another epoch (older or newer), or one stopped at that epoch or higher (a move back)
is `409` with `X-Choir-Site-Stale`: home re-reads its placements and the person is
told to retry. One that is recorded but not up is a retryable `503`
(`computer_unavailable`); a site never wakes a computer for a request. The guest's
address is the one the site's manager holds; nothing in the request (a header, the
Host, the path) can name it. The guest sees what a local guest sees: the person's
`X-Authenticated-*` headers, no cookie, no credential, no site headers, no
`X-Authenticated-Computer`. Streams and websockets pass; this route lifts the
server's read deadline and bounds the write at 11 minutes, a little above the
proxy's own 10m30s cut. While a row is `moving` the proxy holds the request, as before;
when the site is not active it is the typed `site_unavailable` 503, as before.

### What verifies what (the site's signing key is not on the site row)

Home signs every instruction to a site with the instruction key, and the site
verifies it with the public half it holds. What the site sends back to home (status,
preflight, the checksum, image bytes) is not signed: home trusts it because it came
over the tunnel from the one peer WireGuard authenticates (the peer key) and the
fence admits, to the one endpoint the row names. The site's own signing key
(`/var/lib/go-choir/site/site-signing-key`) is the relay's, for calls from its guests
to home's ingress; the row holds only its id (`host_key_id`) for that. No site public
key is needed for a move.

### Routes a site's vmctl serves on the tunnel address

Each is `file:line` of this lane. (A seventeenth, `/internal/site/forward/`, carries
no instruction: it is the signed forward above and starts, stops and writes nothing.) `internal/vmctl/site_mode.go:160-171`: the sixteen
`/internal/site/*` routes, each wrapped by `handle` (`site_mode.go:180-196`), which
runs the signed-instruction verifier before any work (method, then
`Verifier.Verify`); with no home key installed every one refuses.
`internal/server/server.go:169`: `/health`, reduced on a non-loopback listener to
`{"status":"ok"}` by `cmd/vmctl/site_mode.go` (`siteHealthHandler`).
`internal/server/server.go:174` and `server/debug_pprof.go:38`: `/debug/pprof/`,
which needs a host-sourced caller (loopback, a unix socket or the guest gateway:
none is the tunnel's home address) and `hostauth.Authorize`, so it is refused from
the tunnel. `hostauth.Authorize` (`internal/hostauth/hostauth.go:282-314`) accepts
only a request whose `X-Choir-Internal-Token` the middleware verified against the
loaded credential (`verdictValid` and a loaded token); a bare header or a loopback
source is not enough, and with no credential loaded in enforce mode it refuses. No
other route is registered on a site.

### The guest release is the same on both hosts, or the move is refused

A cold move boots the computer on the site on a release the move names: the
request's `guest_release` if given, else the release home cold boots on (home's
current release). The site must hold exactly that id as its current release or its
preflight refuses (typed `409`: `guest release <id> is not available on this
site`) before the hold, the fence or anything else is touched; a home that cannot
say its release refuses too (`name guest_release`). A site never boots a release of
its own choosing for a computer home recorded on another. Check equality before a
move, on each host:

```
curl -s -H "X-Choir-Internal-Token: $TOKEN" http://127.0.0.1:8083/health | jq -r .guest_release_current   # on home: the id a move names
readlink -f /var/lib/go-choir/guest                                                                         # on each host: the same store path
```
The two store paths must be equal (the same commit deployed to both). A mismatch is
safe to find by trying: the move's preflight refuses and changes nothing, and its
reasons name the id the site lacks. To boot a release other than home's current,
name it with `"guest_release":"<id>"` in the move request; the site must hold it.

### Named residual: ports 8088 and 8089 are not relayed

The Go module proxy (`cmd/goproxy`, 8088) and the package mirror (`cmd/pkgmirror`,
8089) are host services on home that engineering capsules use through the guest's
tap DNAT (`internal/vmmanager/guest_reach.go`); they are not in the guest's kernel
arguments and a guest does not need them to boot, run or reach home's five
services. The relay forwards only the five ports of the kernel arguments, so on a
site nothing listens on 8088 and 8089 and a guest's capsule that fetches Go modules
or npm, PyPI, crates or git mirrors through them gets connection refused. The user-visible
effect: a computer placed on a site cannot run self-development or package work
that needs those mirrors until they are relayed. They are unauthenticated GET
mirrors keyed by nothing, but a relay for them is more than a small change: each
fetches from the internet on home's behalf (an egress path a relayed guest could
drive, which needs its own bounds), the kernel arguments and the ingress route
table and port offset all name five ports, and `internal/vmmanager/guest_reach.go`
is on the guest-security surface. Not done here; the cold move itself does not
need them.

The host build route was closed from a site (owner question 6) until station
SD1 of `docs/design/self-development-on-a-site-2026-12-09.md` relayed it
(`POST /internal/computers/selfdev-builds` and `GET .../<job>`); the build runs
at home. A computer that met the old refusal recorded it and started no new
self-development work until the relay's answer to that route changed
(`internal/agentcore/self_development_placement.go`); that record clears
itself on the first real answer from the host build service. The ingress line
now counts the route as an ordinary accepted pair.

## Find the drill computer and look before moving

```
curl -s -H "X-Choir-Internal-Token: $TOKEN" http://127.0.0.1:8083/internal/vmctl/placements
```

Pick the drill account's computer id (`$C`). It must read `state: placed`,
`site_id: node-b`. Record the epoch.

## There: Node B to the site

```
curl -s -X POST -H "X-Choir-Internal-Token: $TOKEN" \
  -d '{"target_site":"<site>","expected_epoch":<the epoch you recorded>}' \
  http://127.0.0.1:8083/internal/vmctl/computers/$C/move
```

The answer is 202; the move runs in the background. Watch it:

```
curl -s -H "X-Choir-Internal-Token: $TOKEN" http://127.0.0.1:8083/internal/vmctl/computers/$C/move
```

`in_flight` is true while it runs; `receipt.outcome` is `in_progress`, then
`moved`, `abandoned`, `stuck` or `busy`.

**A busy computer** is read at the preflight, before the warm copy, from home's
source only (a site cannot be asked; the receipt says "not read" then). If it is
busy and the request did not carry `"allow_busy":true` (the owner's explicit act),
the 202 answer carries `"busy_now":true` and the receipt's `warnings` says so
("the hold will need allow_busy or an idle moment"). The move goes on: the warm
copy runs, and at the hold a busy computer is asked again once a minute, up to 21
asks over 20 minutes (the guest's own refresh hold keeps new engineering out for
at most 20 minutes after the host's asks, and while the last ask is under five
minutes old, so asking converges and nothing is gained past that). If none finds it
idle the move ends with the FINAL outcome `busy`: the row is `placed` on the source
with no stuck mark, the computer was never paused, its image never put aside, and
`receipt.error` says how many asks. Nothing is left for the operator to interpret;
move again when it is idle, or with `allow_busy`. The receipt shows the wait as its own step, `waiting_idle`, with the ask count. An `abandon`
sent during the wait ends it: the abandon answers `200` with the cleared receipt
(`outcome: abandoned`) only after the move has ended with its row clear (it waits for the ask in flight, at most
two minutes in all: `cancelAnswerBound`; at expiry it answers `409` and the move may still end unheld, read `GET .../move`). It is `409 a move act is running` when the hold went ahead (an abandon after the hold, or racing the
ask that succeeds), when the asks ran out meanwhile (the move ended `busy`: read `GET .../move`), or when the
move could not clear its row (a lost lock, a cancelled context: the row still says `holding@hold`). An abandon never
says the wait ended unless the row is clear. A busy refusal at a site source whose running guest then cannot be bound again ends the move
stuck at `hold` with that reason, never `busy`. A vmctl that dies during the
wait leaves `holding@hold` on a `placed` row with the computer RUNNING (see the table), resolved as that row always is. The
row's `reason` still names the hold and target of the move that ended; it is a
note, not a state.

Check (all of them):

- the placement reads `placed`, `site_id: <site>`, `epoch` = the moving epoch
  (one above the epoch you recorded; the swap does not bump it again);
- the receipt: `tape_head_before` and `tape_head_after`, `image_sha256_source`
  equal to `image_sha256_target`, `epoch_before`, `epoch_moving`, `epoch_final`,
  `steps` with a timing each, `paused_millis`, `down_millis` (see
  [the warm copy](#the-warm-copy));
- through choir.news, as the drill account: a page loads, a turn runs, a model
  call answers, the head advances with the new epoch in its receipt, no
  obligation closed as "interrupted by a restart";
- on the site the VM is running and on Node B it is not; Node B still holds the
  image as `data.img.superseded.json` with the epoch (never deleted here).

**If it stops.** The answer says which step; the row says `stuck`. Read it, then
decide (next section). Nothing here undoes anything.

## The warm copy

A move used to copy the whole image with the computer stopped: about five to six
minutes for 32 GiB, and fifteen to twenty for the largest image. Now, when both ends
can do it, the image is copied to the target **while the computer still runs** on
the source, and after the hold only the 64 KiB blocks that differ are sent.

What it does, in order:

1. Before the hold, a step `warm` copies the image from the running computer to the
   target (pass 1, in order, from where the target already is), then up to three
   passes that compare each 256 MiB of the source's image with the target's file by
   the digest of every 64 KiB block and rewrite only the blocks that differ. It
   stops early when a pass rewrote less than 1 percent of the image, or under 256 MiB.
2. After the hold (the computer stopped, the image aside), the copy step makes one
   more such pass with the source at rest, then asks the target to verify the whole
   file against the source's checksum, as for every copy.

**It can only save time.** What the warm step reads from a running computer may be
torn, so nothing it writes is believed. The target accepts an image only by
`FinishImage`, which hashes the whole incoming file against the checksum taken after
the hold. If that says the file is wrong, the target has thrown it away, and the
mover copies the whole image the old way once and finishes again; only a second
mismatch stops the move, with the same error as before. A failure inside the warm step
never fails the move: the step records why it stopped and the move goes on cold.

**When it is skipped.** First, a digest call of one block, which can have no effect, asks each end whether it knows the routes; an older end means no byte is copied early. It is not run (and no `warm` step is recorded) when either end
is on a version without it (home's own host and this version of a site both have it);
it is recorded as `skipped` when a site answers that it does not know the routes
(`ErrWarmUnsupported`), when the computer is not running on the source, or when the
target already holds an image of this move's epoch. It is never run by a resume: a
move resumed after the hold, or one that never wrote its row, goes on cold.

**What it touches.** The three routes are `GET /internal/site/image/read-live`,
`GET /internal/site/image/digests` and `PUT /internal/site/image/write-blocks`, signed
like the others. The target is instructed at the move's epoch (the row's epoch plus
one) *before* the row says moving, so its high-water mark for the computer rises to
that epoch early; the preflight therefore names the same epoch, so a try that was
refused or abandoned before the hold can be made again. While the step runs the row
reads `holding@hold` and `/health` counts it in `cold_move_stuck`; a warm step can take
as long as a cold copy used to.

**Reading it in a receipt.** The `warm` step sits between `preflight` and `hold`; its
`detail` is, per pass, the bytes copied and the seconds: `pass 1: N bytes, S s;
delta 1: N bytes, S s; ...`, or why it stopped or was skipped. The `copy` step's detail
ends with `delta pass after the hold rewrote N bytes in S s` (the work left for the time the computer is
down), and says `the warm copy did not verify, so the whole image was copied again` if
the cold repeat was needed. `down_millis` is the time from the start of the `hold`
step to the end of the `start` step: how long the computer did not run.

### A computer on a site publishes: home reads it through the signed forward

The guest's story publish (`POST /internal/platform/texture/publications` at the
proxy) names only a document and a revision. For a relayed caller home's proxy binds
the (site, address) pair to a computer (vmctl, only for a computer placed on that
site), reads that computer's placement from its view and then makes every read of the
publish path (document, revision, models, content items, the source-snapshot import
POST, the revision chain, the `published` notice) through the signed forward of the
section above, signed for that computer at the row's epoch and pinned to the
placement. It refuses with a typed 503 (retried by the guest's queue) when the row is
`moving`, `recovering` or `removed`, the site is not active or not reachable, the row
names another site than the pair's, or the site answers stale or "not up"; a read that
fails or is cut short is a 502 (retried twice); an answer that arrives whole and is
too large (over 16 MiB) or is not the JSON asked for is a 422 (never retried). Nothing
is published in any of these (the exceptions are as on home: the models, and a source
snapshot, that the computer answered with an error of its own are omitted and logged, a
snapshot's omission recorded in the version; a revision over 16 MiB publishes from home and
is a terminal 422 from a site). Only home's ingress consults the route allowlist; a site's
relay does not, so no site is rebuilt for this route. A site on a build without the forward, or one that does
not accept home's key, answers 404 or 403 and the proxy's 502 names the signed
forward. What the site sends back is not signed (see "What verifies what"): a
compromised site can publish any text as a computer placed on it, so placing the
paper on a site makes that site trusted with the front page. The owner's own publish
and opinion routes, and the publication proposal, export and expansion reads, still
refuse a computer on a site.

## The relayed identity: bind, release, and the stuck-move alert

A computer on a site reaches home as the pair (site, guest address); home knows the
pair only because the mover binds it (`placement.Store.BindSiteGuest`).
- **Bind.** The site's status reports `guest_address` once the guest runs. The mover
  binds it the moment the target's start returns, before the guest is healthy (the
  site allocates the address inside the start, so allocate, bind, boot cannot be
  split without a guest release; the guest's boot retries anyway: its bootstrap has a
  30 minute context and a transient failure restarts the boot). The `bind` step runs
  again after the start is verified (idempotent for the same computer, epoch and
  address; a different address at the same epoch replaces the old one) and before the
  completion. A move to home binds nothing. The restarted source of an abandon on a
  site is bound again after its start.
- **Refused.** `address_held` (another computer that still serves the site holds the
  address) and `address_refused` (see the table) are stuck kinds on the moving row;
  the one exit of each is `resume`.
- **Release.** A computer about to be stopped on a site is released from its address
  FIRST, then stopped (a failed release leaves it running and unbound; resume retries
  it). An abandon releases the target's binding once the target is proven down. Until
  a release succeeds a successor's bind is refused (`address_held`), never merged.
- **The alert.** `go-choir-cold-move-stuck.service` (a oneshot on a one-minute timer)
  reads vmctl's `/health` `cold_move_stuck` and fails while it is above zero, naming
  the computers and stuck kinds from `/internal/vmctl/cold-moves/stuck` in its log;
  the host alert sweep mails a failed unit. An unreachable vmctl keeps the previous
  result (state file under the unit's StateDirectory); a health answer that cannot be
  parsed fails the unit. Read it with `journalctl -u go-choir-cold-move-stuck`.

## Stuck: read the row, then resume or abandon

```
curl -s -H "X-Choir-Internal-Token: $TOKEN" http://127.0.0.1:8083/internal/vmctl/computers/$C/move
```

Note `placement.state`, `placement.epoch`, `placement.stuck`. Then, per kind. Both
acts below are `POST .../computers/$C/move/resume` or `.../move/abandon` with
`{"expected_epoch": <the epoch you read>}`; `resume` also takes `target_site` (and
`allow_busy`) when the row is still `placed`. A `409 the placement row is not what
was expected` means the row changed under you: read it again.

`resume` and `abandon` answer like `move`: the lock, the epoch, the state, the
target, the preflight and the grant of the hold (or the claim of the abandon) are
checked on the request and refused there, typed (`409`, `400`); then the answer is
`202 {"status":"accepted"}` and the act runs on its own context, so a client that
hangs up or times out does not stop it (2026-12-07: a resume called with a
60-second timeout stopped after its hold and left the paper down). Watch it with
`GET .../move` as for a move: `in_flight`, then `receipt.outcome`. A second act
while it runs is `409 a move act is running`. `?wait=1` answers when the act ends,
and the act still does not depend on the connection. A vmctl that dies mid-act
leaves the row as the table below says (`moving` with no process, or the mark of
the last step), counted in `/health` `cold_move_stuck`.

| stuck | row state | what it means | check first | the ONE exit |
| --- | --- | --- | --- | --- |
| `holding@hold`, `failed@preflight`, `failed@hold`, `failed@checksum`, `failed@mark_moving` | placed on the source | the move never wrote `moving`; the source is stopped (or may be) with its image aside. **`holding@hold` may also be a move that died while WAITING for a busy computer to be idle: then the computer is still RUNNING, its image is not aside and nothing was stopped** (check the host first; both exits below are correct from it: `resume` asks again and holds, `abandon` stops the source first, then restores) | on Node B: no VM process for the computer; the image is `data.img.moved-<epoch+1>` with `data.img` an empty directory | `resume` with `target_site` (repeats the hold, a no-op if done); to give up, `abandon` (the row goes `recovering`, the image goes back, then `placed`, then the source starts) |
| `failed@route_lag`, `failed@copy`, `failed@start`, `failed@verify`, `failed@complete` | moving | the row is fenced against the source; the target may hold part or all of the image, and may be running | the target site: the image received so far, the VM; the source stays down | `resume` goes on from that step; `abandon` only if the tape head still equals the row's `head:` |
| `failed@complete`, `failed@supersede` | placed on the target (a `move` that ends here answers 207, not 200: the move is done, the source image is not marked) | the move is complete; the source image is not marked superseded | the computer runs on the target | `resume` (finishes the supersede) |
| `abandoning@<step>` (stop, ack, tape, restore, finish, restart) | `recovering` (placed once the image is back) | an abandon claimed the row and stopped part-way | the step named; the target proven down; the image back | `abandon` again, naming the row's epoch now |
| `tape_ahead@abandon` (moving rows only) | moving | an abandon was refused: the tape head differs from the recorded one, so the target appended and the target is the copy | read the heads | `resume` (go forward: the move completes on the target). There is no abandon that discards what the target appended |
| `failed@abandon-no-head` | moving | an abandon was refused because the move recorded no tape head (nothing is known to have appended) | the row's reason | `resume` (go forward) |
| `diverged@abandon` | recovering | the target appended after it was fenced, after the claim; the source is NOT restarted | read the heads | none the mover offers. STOP: this needs the lead and the owner. Collect: `GET .../move` (the row and the receipt), the tape heads (the row's `head:` and corpusd's now), the target's image status (`/internal/site/status`) and the logs of both vmctls |
| `abandoning@unknown` | recovering | a recovering row with no mark was found at start and backfilled (nothing but the mover writes `recovering`, so this is not expected) | the row, the receipts, the log line `recovering row(s) had no mark` | none the mover offers. STOP: fetch the lead |
| `address_held@start` or `address_held@bind` | moving | the target site's guest address is bound to another computer that still holds it | `placement` site_guests (who holds the address on the target) | `resume` after the holder is stopped, moved or released (it binds and completes) |
| `address_refused@start` or `address_refused@bind` | moving | the site reported a guest address home will not bind: not canonical, loopback, unspecified, multicast, link-local, or outside the guest pools the site row declares (`capacity` `{"guest_pools": [...]}`) | the site's `/internal/site/status` `guest_address` and the site row | `resume` once the site reports a proper address |
| `abandoning@restart` | placed on the source | the image is back and the row is placed, but the source did not start (or the act died first) | the source's status | `abandon` again (a fresh `move` is refused with that instruction) |
| `moving`, no stuck mark | moving | home's vmctl died mid-move | the log of the last step | `resume` or `abandon` as above |
| `failed@panic` | whatever the act left | an act panicked (logged with its stack; the lock was released) | the vmctl log line `the act panicked`, then the row and the host as for the step before it | `resume` or `abandon` as for the row's state; report the panic |
| `failed@hold` with the reason "the hold was refused as busy and the running guest could not be bound again" | placed on a site source | a move back from a site: the busy ask released the guest's address and could not bind it again, so the guest is RUNNING and UNBOUND (its address-only calls are refused) | the site's `/internal/site/status`: running, with a `guest_address` | `abandon` (the stop-first rollback re-binds on its restart) or `resume` (asks again and holds); not "wait" |

One act at a time, by construction: every `move`, `resume` and `abandon` takes a
PostgreSQL session advisory lock on the computer (a dedicated connection, held for
the whole act, try-lock). A second act, from any process, is `409 a move act is
running for this computer`. The lock dies with the process or the connection, so a
crash frees it; an act whose LOCK connection to the database is lost stops at its
next step and writes nothing more (check the row before acting again; a lost HTTP
connection of the caller does not stop an act). A `move` answers 202 only after
the lock and the hold's grant (`holding@hold`, which also records the target, so a
`resume` needs no `target_site`; one that names an unknown site, or the source, is
`400`).

A wedged act (an HTTP call that never returns) holds the computer's lock until
that vmctl restarts: the lock is a session lock, so a restart (or the death of its
connection) frees it, and nothing else does. Every other act on the computer is
`409` meanwhile; read the row, do not retry in a loop.

`recovering` admits no start anywhere (`placement.CheckStart`): between the claim
and the restore a wake, a refresh or a recovery is refused by the gate. What a wake
does in each mark on a `placed` row: `holding@*`, `failed@preflight` .. `failed@mark_moving`
leave the row `placed` on the source, so the row admits a wake; it is the HOST that
refuses (the image is aside, `HostController.BeginOrdinaryStart`), and where the
hold never happened there is nothing to protect. `failed@supersede` admits a wake
on the target only.

## A computer that died on a site: restart it in place

A site acts only on home's instructions, so nothing starts a computer again
there when its process dies or the site reboots. The operator does:

```
POST .../computers/$C/move/restart   {"expected_epoch": <the row's epoch>}
```

The row must be simply placed on a site, with no move's mark. The site must
say the computer is down (a guest that runs is left alone and the answer is
`already running`). The placement does not change; the boot epoch is new and
reserved at home; the address is bound again. It does not stop a running
computer, so it does not deliver a release to one: that still takes a move.
Home also does this by itself: once a minute it asks each site about every
computer simply placed there, and one the site proves down on two looks in a
row is restarted in place (`internal/vmctl/site_watch.go`). It does nothing
for a marked or moving row, when the site does not answer or cannot say, or
for a computer the site was told to stop (the site reports its stop floor),
or for a computer under home's maintenance hold (`POST /internal/vmctl/hold`, or
the crash-loop hold): it is neither restarted nor refreshed, nothing is counted
toward the three restarts or `SITE-COMPUTER-DOWN`, and the watch says so once.
A bind of a running, unbound held computer still happens (it starts nothing).
The operator's own refresh and restart ignore the hold.
After three restarts of one computer in an hour it stops for that computer
and logs `SITE-COMPUTER-DOWN` each minute; the operator's call above still
works.

**A start the site's own controller restart cut.** A site's controller that
restarts between recording a start (`starting`) and the end of its boot leaves
a live VM process whose record has no VMM address. Nothing holds that address,
so the VM can never serve. At boot, before it serves, the site's reconcile ENDS
such a VM: the same path a stop instruction takes (the manager, then the reap
of that VM id's Firecracker processes, which are found by `--id` on their
command line), and it marks the record `stopped` with NO stop floor, because
home did not instruct the stop. The site's status then says down, and the
watcher (or the operator's call above) restarts the computer in place. What
reconcile still leaves alone, unproven: a record with an address (re-adopted as
before), a service's VM, a live process with no record or a `stopped` record, a
record that disagrees with itself, and any VM it cannot end (the reap fails or
the process table cannot be read). A move's start on the target is cut the same
way (its row is `moving`; the watcher does not touch it): the VM is ended and
reads down, and a `resume` of the start at the same placement epoch is still
refused ("already started ... a new epoch is needed", as it was while the
process lived); `abandon` starts the source again, or the move is run again.
What proves the end: the reap re-reads `/proc` and matches the id token-exactly
(`--id X` or `--id=X` on a firecracker argv; `vm1` never matches `vm10`) in the
same call that signals (`cleanupOrphanedFirecrackerLocked`, which works with the
manager's table empty, as after a restart), waits up to five seconds for the
pids to go, and `stopVM` reads the process table again (`provenDown`) before
the record is marked `stopped`; a process that survives leaves the record
`starting` and the VM unproven. The cost, named: the VM that is ended may
already have consumed its planned-restart marker, so the boot after the kill is a
crash boot, and that boot's in-flight work is closed as interrupted.

**The alert for a computer the site cannot settle.** The watcher counts, for
each computer simply placed on a site, the looks in a row at which the site
neither says it runs nor proves it down (the site says "unknown", or does not
answer, or home has no endpoint for it). One look that says up or proven down
clears the count. At five looks (`SiteUnsureLooks`: the watcher acts on two, a
site's controller restart takes about one) the computer is counted in home's
vmctl `/health` as `site_computers_unsure`, the watcher logs
`SITE-COMPUTER-UNSURE` once, and `go-choir-site-computer-unsure.service`
(a oneshot on a one-minute timer, `scripts/node-b-site-computer-unsure`, the
same shape as the stuck-move unit) fails while the count is above zero, naming
the computers, sites, epochs, looks and reasons from
`GET /internal/vmctl/site-computers/unsure`; the host alert sweep mails a failed
unit. An unreachable vmctl keeps the previous result. It reports a computer
that is not proven down: a computer proven down is the restart rule's, and
`SITE-COMPUTER-DOWN` is logged when the watcher gives up on it. A computer proven down that
the watcher has given up on (three restarts in an hour) is counted at once with
that reason. The whole site silent for five minutes counts every computer on it. Read it with
`journalctl -u go-choir-site-computer-unsure`. The reason says which case it
is: the process table cannot be read, a process runs that the site's controller
does not own, or the process is up and its health probe fails (a hung guest).
Limits: the count is in home's vmctl memory, so a home vmctl restart (a deploy)
resets it, the unit passes ("recovered") and the same computer fires again five
looks later; it is not pre-seeded after a restart because a deploy legitimately
overlaps the site's own restart. A tick that runs a restart can take minutes, so
five looks may be more than five minutes.

## A new release for a computer that runs on a site: refresh it in place

A site boots the release it holds now, so a restart there delivers it. The
act is a planned stop on the site (the guest writes its planned-restart
marker; the site leaves no stop floor) and a start in place:

```
curl -X POST -H "X-Choir-Internal-Token: $T" -d '{"expected_epoch":N}' \
  http://127.0.0.1:8083/internal/vmctl/computers/$C/move/refresh
```

`refreshed`, or `already current` (the guest already runs the release a
boot of that computer would use on the site, which for a computer in the
layered ring is not the site's current release id). It refuses, with nothing stopped, when
the site does not boot home's release yet (re-pin the site first), when the
guest is busy (`"allow_busy":true` overrides), or when the computer does
not run there. A refusal leaves the guest running and reachable. The stop
names the one boot it is for, so a repeated instruction does not stop the
computer the restart started. If the start fails after the stop, the computer is down with
no floor and the restart in place (or the watcher) starts it.

Home's watcher calls it too, with no override: an idle computer that runs
an older release than home's, on a site that boots home's release, is
refreshed, once for each release. A computer started before 2026-12-05
has no release in the site's record; the watcher leaves it and the
operator's call refreshes it. The site itself takes a new release by following home: the deploy job's
last step logs in to it with a key that can only start
`choir-follow-home.service` (in the site's private configuration), which
reads home's deployed commit, rebuilds the site on it and switches if the
build differs. By hand on the site: `systemctl start choir-follow-home`,
then `journalctl -u choir-follow-home`. It does nothing between 02:25 and
03:05 UTC: the step is then marked failed, and the site follows the next
deploy or a start by hand. A switch that fails, or after which the
controller is not up in 90 seconds, is undone by the service itself.

**If it answers `already running` and the computer does not answer:** the
site still counts a dead guest as running. That was the case for a guest
the site's controller had re-adopted, until `a53430f2f` (2026-12-05); it
can still happen if the dead guest's PID was taken by another process.
Check the site has no Firecracker process for the VM, restart the site's
controller (`systemctl restart go-choir-vmctl` on the site; it re-adopts
the guests that run and forgets the dead one), and call the restart again.

Drilled on 2026-12-05 after that fix: a re-adopted guest killed on Node A
was running again 19 seconds later from one call.

## A guest whose persistent disk refuses writes

A guest whose data disk is read-only (as after its host's disk filled) cannot
write its planned-restart marker, so a refresh in place or a move of it fails.
It says so in `/health` (`persistent_disk_refuses_writes: "EROFS"`). ENOSPC
inside the guest is not this case, and neither is EIO, which can be one failed
operation.

The watcher reads that through the site at each look. On two ticks in a row at
one boot it asks the site to stop the computer. The site asks the guest with
`GET` on the planned-restart route, which writes no marker, and stops it only on
the typed answer; the restart rule above then starts it (a crash boot: open work
is closed as interrupted, a candidate awaiting a decision included), under the
same hold and the same three restarts in an hour (counted in memory, per vmctl
process, while the computer stays watched). Past the bound it logs
`SITE-COMPUTER-DISK-UNWRITABLE`, leaves the guest running and counts it with the
computers the site cannot settle. Look at the site's disk.

The guest is left running when it defers (`409`: a release apply is running, or
a planned-restart marker could still plan its boot; both end by themselves) or
cannot tell (`503`: the write has not answered, the updater's state cannot be
read, or an updater from before the per-key lock left an unfinished apply
journal). The watcher logs `the stop of ... failed` with the reason.

A guest on a release before this one says nothing: end its VM's process on the
site, and the watcher starts it. Once restarted, a computer is refreshed or
moved like any other. With home and a site on different releases, an older site
refuses the `only_unwritable` request (an unknown field), so nothing is stopped.
Home's own computers need none of this: the operator's restart in place already
proceeds for a guest that gives no usable answer.

## Back: the site to Node B

```
curl -s -X POST -H "X-Choir-Internal-Token: $TOKEN" \
  -d '{"target_site":"node-b","expected_epoch":<the epoch of the row now>}' \
  http://127.0.0.1:8083/internal/vmctl/computers/$C/move
```

Same checks. Both receipts are kept on home beside the ownership state, in
`cold-moves/<computer>.<move id>.json`; compare them: the image checksum of the
move back equals the one of the move there (nothing changed the image while the
computer slept), and each move's `tape_head_before` is the previous move's
`tape_head_after` or later. Only then, by an explicit later act, remove the
superseded images (not done by this station).

## What can go wrong, and what you see

| You see | It means | You do |
| --- | --- | --- |
| `409` busy | the guest refused its planned-restart marker | wait, or the owner's `allow_busy` |
| `409` the target cannot take the computer | preflight: site not active, no disk or memory, release missing | fix the site; nothing changed |
| `409` the placement fence is not active | a home service reports no fence | wait for the gateway to load; nothing changed |
| `502` `stuck: true`, `step` | a step failed; nothing was undone | read the row and `receipt.error`, then resume or abandon (above) |
| the proxy answers a typed 503 for the computer | the row reads `moving` longer than the hold | same as `stuck` |

## Importing home's module on a second machine

`nix/choir-home.nix` defines nothing unless `choirSite.isHome` is true, so a host
may import it and be a site. A host that is home sets, with no default to lean on,
`choirHome.edge` (`"caddy"`, or `"external"` when the host already runs a web
server on 80 and 443; then `choirHome.edgeUpstreams` says what that server must
serve), `roomReserveGiB`, `snapshotBudgetGiB`, `vm.*`, `pressure.*`,
`gatewayMemoryGiB`, `guestResolver` and `guestDnsPort`; an evaluation that omits one
fails naming it. The guests' resolver and the log retention are the machine's, not
the module's: the host supplies them, and a home asserts they are there (a resolver
unit with a command, a bounded journal, the log-age job and its timer). `choirHome.computerPolicy` (the ring values, `jailerOnly`,
`guestDnsOnly`) is readable on any host. How a host moves between the two roles is
not decided yet (docs/problems/a-host-in-its-site-form-is-flipped-back-by-the-next-deploy-2026-12-06.md).

## The tunnel carries home either way, and the database for a peer

`nix/choir-site-seam.nix` writes home's rules and a site's rules for both
firewall forms. Home on nftables (Node A once it is home) gets: the
site's tunnel address admitted to home's ingress ports (the five plus 10000),
at home's tunnel address only, in the host firewall's own input rules and in
the module's own table; every other interface but loopback dropped at those
ports on that address, ahead of everything; a guest's packet to the tunnel
network dropped in a prerouting chain at raw priority (the form of the iptables
raw drop); nothing forwarded. A site on iptables (Node B once it is a site) has
all it needs in the rules unit: only the nftables form was ever missing for
home. The iptables form of home is unchanged.

`choirSeam.databasePeer.role` says this host's part in streaming replication
of its database over the tunnel: `none` (the default: a host with no peer
database has nothing to open; with it nothing is added and the evaluated
system is what it was), `primary` or `standby`.

| | primary | standby |
| --- | --- | --- |
| PostgreSQL listens on | loopback and this host's tunnel address | loopback only |
| `pg_hba` | one line: database `replication`, role `replicator`, the peer's tunnel address /32, scram-sha-256 | none added |
| firewall, iptables | the rules unit admits TCP 5432 from the peer's address on the tunnel interface (the chain that admits home's ingress ports); a unit `go-choir-tunnel-db-fence` drops 5432 to the tunnel address from every interface but loopback and the tunnel, before the database and the interface | nothing |
| firewall, nftables | host input rule and table rule for interface, source, destination and port; the table drops 5432 to the tunnel address from every other interface but loopback | nothing |
| settings | `wal_level = replica`, `max_wal_senders = 4`, `max_replication_slots = 2`, `wal_keep_size = 8GB`, `max_slot_wal_keep_size = 32GB`, `hot_standby = on` | the same (a standby must have at least its primary's, and a promoted one is a primary) |
| the roles unit | makes the `replicator` role from `replicationPasswordFile` | does nothing while the server answers `t` to `pg_is_in_recovery()` |
| a check unit and timer | `go-choir-tunnel-db-listen-check` fails (and says why in the journal) when nothing listens on the tunnel address at the database port | none |

Coherent pairs only: home is the primary and a site is the standby. A home with
role `standby`, or a site with role `primary`, is refused by an assertion: the
switch changes a host's `isHome` and its role in the same rebuild, so no host
needs to evaluate a mixed pair. Every fence here is IPv4, because the tunnel and
the database's listeners on it are IPv4 only (an assertion refuses an IPv6
listen address).

The iptables database fence is a oneshot unit that stays active. iptables takes one
`-i` per rule, so it makes a chain `go-choir-tunnel-db` in one `iptables-restore`
transaction (RETURN for `lo`, RETURN for the tunnel, DROP) and then inserts, if
absent, one jump to it at position 1 of `INPUT` (tunnel address /32, the database
port), before the database and the interface start. Its stop deletes every jump,
then flushes and deletes the chain.
The NixOS iptables firewall (`firewall-iptables.nix`, `startScript` lines 60-70
and `reloadScript` lines 261-283 in the pinned nixpkgs) only flushes and deletes
its own chains (`nixos-fw*`, `nixos-drop`) and its own jump, which it appends
(line 242); it never flushes `INPUT`. So a firewall start, reload or restart
leaves this rule, and the seam's existing fence (position 1 of `INPUT`, its own
chain), exactly where they are; neither has that hole.

The public interface and a guest's tap cannot reach 5432 on either form: the
public interface by the fence above, a guest by the raw drop of its packets to
the tunnel network, and PostgreSQL does not listen on any other address. The
8 GB and 32 GB are judgements, not measurements (the WAL rate is not known): 8 GB
rides out a tunnel outage or a standby restart of some hours without a new
base backup of the 51 GiB databases, and 32 GB bounds what a stopped standby's
slot can hold on the primary's disk before the slot is invalidated.

The unit that sets the application role (`go-choir-postgresql-roles`) runs
`ALTER ROLE`, `CREATE DATABASE` and `CREATE EXTENSION`, which a standby cannot
take. On a host with a peer database it first asks the server `pg_is_in_recovery()` as a statement of its own (a failed query fails the unit), does nothing on `t`, continues on `f` and fails on anything else; a promoted standby answers `f`, so the unit then behaves as on a primary with no rebuild (once the operator restarts it, step 4). NixOS's own `postgresql-setup` unit
already skips on `standby.signal` (nixpkgs `postgresql.nix`, the `script` of
`postgresql-setup`), so `ensureDatabases` and `ensureUsers` do not fail a
standby's start.

What the module does not do: the base backup, creating the standby's
`standby.signal` and `primary_conninfo`, giving the standby the replication
password, and promotion are the operator's acts. The operator's order:

1. Home is the primary. Write the replication password (alphanumeric, one
   line, mode 0600, root) to a file on home, for example under the secrets
   directory, and set `choirSeam.databasePeer = { role = "primary"; replicationPasswordFile = "<that path>"; }`
   on home. Deploy. The roles unit makes the `replicator` role; check
   `\du replicator`, and that 5432 answers at home's tunnel address from the
   peer and from nowhere else.
2. Take the base backup on the other host over the tunnel as `replicator`
   (`pg_basebackup -R -X stream` into an empty data directory, with the
   password in `PGPASSWORD` or a password file), which writes `standby.signal`
   and `primary_conninfo`.
3. On that host set `choirSeam.databasePeer.role = "standby"` and deploy; the
   server starts in recovery and the roles unit does nothing.
4. To switch: stop every writer, let the standby catch up, promote it
   (`pg_ctl promote`), then in one rebuild set `isHome` and `primary` (with a
   password file) on the new home and `standby` on the old one, and rebuild the
   old primary from a base backup of the new one. A promotion does not start the
   roles unit by itself (it exited 0 while the server was a standby and stays
   active): after the promotion run `systemctl restart go-choir-postgresql-roles`
   on the new home before anything on that host expects the application password
   file (`pg-app-password`): the unit makes the `replicator` role and sets the
   application role's password from that host's own file as on a primary, so the
   file must be the one the services there will use.
5. After a deploy or a reboot of the primary, if the check unit is failed
   (`systemctl status go-choir-tunnel-db-listen-check`), the database started
   before the tunnel address existed. PostgreSQL 17 logs a WARNING for a
   listen address it cannot bind and starts on the others; it fails only if it
   binds none (the listen loop in `PostmasterMain`, `postmaster.c`; quoted from
   memory, the source was not in the store), and it never retries. The module
   deliberately does not restart home's database by itself, and does not make it
   require the tunnel (home's database must not fail to start because a tunnel is
   down). The operator brings the tunnel up and restarts `postgresql.service` in
   a window. Chosen over `net.ipv4.ip_nonlocal_bind` (a host-wide kernel change
   for every service) and over `systemd-socket-proxyd` on the tunnel address
   (the database would see the peer as loopback, so `pg_hba` could no longer
   name the peer's address and would have to admit loopback replication).

Not verified without a real host: that the nftables rules load and their
order against the host's other tables, that the PostgreSQL socket binds the
tunnel address after the interface comes up (the server starts after the
interface unit, and a bind that fails leaves the server on loopback), and a
real replication stream.

## What a site host must provide (checked by the lead before the first VM starts there, read only)

From `internal/vmmanager` and `nix/choir-site.nix`. vmctl is iptables-only: it
never calls `nft`, `tc`, `mount` or `cp`.

- Binaries on vmctl's PATH or in `/run/current-system/sw/bin`: `ip`, `iptables`,
  `ip6tables` (the nft shim is fine; none at all means no VM starts: a failure
  of any rule in `ensureGuestEgress`, `ensureTap` or `ensureNAT`,
  `internal/vmmanager/hostfirewall.go`, `guest_egress.go`, `manager.go:3862-3877`),
  `mkfs.ext4`, `resize2fs`, `git`, `debugfs`, `firecracker` (a static build) and
  `jailer`. `nix/choir-site.nix` does not add `iptables`, `ip6tables`,
  `iproute2`, `git` or `debugfs` to the unit's PATH: confirm them.
- Commands vmctl runs: `ip link show`, `ip tuntap add dev T mode tap user U group U`,
  `ip link set T up`, `ip addr add <host>/30 dev T`, `ip link del T`;
  `iptables` (`-S -N -X -F -C -A -I -D`) in filter, nat and mangle; `ip6tables
  -t mangle` (a guest IPv6 drop; failure blocks the start); `jailer --id
  --exec-file --uid --gid --chroot-base-dir --new-pid-ns --cgroup-version 2
  [--parent-cgroup --cgroup ... --resource-limit no-file]`.
- Kernel: `/dev/kvm` (0660 root:kvm), `/dev/net/tun`, modules or built-ins for
  `ip_tables`, `xt_conntrack`, `xt_connlimit`, `xt_addrtype`, `xt_multiport`,
  `xt_comment`, `xt_owner`, DNAT, MASQUERADE, `nf_conntrack`; cgroup v2 with the
  cpu, io, memory and pids controllers; `/proc/sys` writable
  (`ip_forward=1`, per tap `route_localnet=1` and `accept_local=1`: without
  `route_localnet` the DNAT to loopback is dropped silently).
- Paths: `VM_STATE_DIR` (`/var/lib/go-choir/vm-state`, root 0750) with
  `<vm>/data.img` and `.jail`, on one reflink filesystem (btrfs or XFS) for
  `.jail`, the state and the template directory; guest images under
  `/var/lib/go-choir/guest*` read-only; the unit's `system-choirvms.slice` active
  and empty, `.../vms` made by vmctl at 0755 and outside vmctl's own cgroup;
  jailer uids 900000 to 904095 free.
- Capabilities of the unit: `NET_ADMIN SYS_ADMIN MKNOD CHOWN SETUID SETGID
  DAC_OVERRIDE FOWNER KILL SETPCAP`, `ProtectKernelTunables=false`,
  `PrivateDevices=false`.
- Firewall. vmctl installs per tap, in INPUT at position 1, an accept for
  guest to `127.0.0.1` on **seven** ports (8082, 8083, 8084, 8086, 8087, 8088,
  8089; `internal/vmctl/guest_reach.go` and `internal/vmmanager/hostfirewall.go`),
  DNATed from the tap's host address. The design says five. A native nftables
  ruleset that drops tap traffic to host services applies on top of vmctl's
  rules, so it must allow `iifname "vm-*" ip daddr 127.0.0.1` to the relay's
  ports, or no guest reaches its relay. On a site nothing but the relay listens
  on them.
- Environment (`nix/choir-site.nix`): `VM_KERNEL_IMAGE`, `VM_STATE_DIR` (required by
  `Validate()`), `VM_FIRECRACKER_BIN`, `VM_JAILER_BIN`, `VM_JAILER_FIRECRACKER_BIN`,
  `VMCTL_JAILER=on`, `VMCTL_JAILER_ONLY`, `VMCTL_JAILER_CGROUP_PARENT`,
  `VMCTL_SITE_ID` (a site id that is not `node-b`: this is what puts vmctl in
  site mode), plus `VMCTL_HOME_INSTRUCTION_PUBKEY_FILE`. If the jail slice is
  missing VMs launch direct and unconfined and the log says `JAILER UNAVAILABLE`.
- Data image: an image arriving by the move is written in place, not by reflink;
  a site on a filesystem without reflink only loses the speed of the template
  clone and of `capture-data-image`.

## What home must accept from a relayed guest (requirement for station N2)

The guest on the site calls the five home services by the same kernel-argument
URLs. N2's ingress (`internal/siterelay/ingress.go`) passes `GET /health` to
vmctl and forwards the other four ports with `X-Choir-Relayed-Site` and
`X-Choir-Relayed-Guest` (`<site>/<address>`); no service reads those headers.
For a cold boot and normal running, a guest on a site calls (host side:
`internal/platform/guest_reach.go`, `internal/gateway/guest_reach.go`,
`internal/vmctl/guest_reach.go`; guest side as named):

| Service (port) | Routes | When | Needs today | Relayed today |
| --- | --- | --- | --- | --- |
| corpusd (8086) | `POST /internal/computers/credentials/exchange`, `.../consume` (guest: `internal/selfdev/credentials.go:109,203`, from `internal/autoputer/run.go:357`) | cold boot | the credential envelope in the body; bearer for consume | accepted (no source check) |
| corpusd | `POST /internal/computers/keys/realization-delivery` (`internal/autoputer/key_delivery.go:48`, `run.go:416`): the disk key | cold boot | bearer issuance token at the admitted epoch; the key release reads the placement | accepted |
| corpusd | `GET /internal/computers/events/head`, `GET .../events/replay`, `GET .../events/payload`, `POST .../events/append`, `POST .../events/pin` (`internal/computerevent/http_client.go:130,153,239,268,341`) | cold boot and running | bearer capability at the epoch | accepted |
| corpusd | `PUT .../keys/escrow`, `.../keys/escrow/status`, `.../files/root*`, `GET HEAD PUT .../files/chunks/*`, `POST .../files/held-chunks` (the batch of the HEAD; relayed 2026-12-07), `PUT .../files/snapshot-root` (relayed 2026-12-07, P4), `.../checkpoints*`, `.../credentials/renew`, `.../platform-updates/blob/*`, self-development routes | running | bearer | accepted |
| corpusd | `/internal/platform/captures*`, `objects`, `published/*`, `opeds`, `notices`, `images/search`, `images/view`, `images/forecast`, `images/forecast-settle`, `images/priors`, `publications/image` (`internal/researchtools/*`, `internal/agentcore/platform_feed.go:172-187`) | running | the guest's (site, address) pair bound to a computer (`internal/platform/authority.go:54`) | **relayed** (R1, 2026-12-03) |
| corpusd | `POST /internal/platform/support-verdicts`, `story-relations`, `story-entities`, `story-entities/candidates` (`internal/agentcore/story_publish.go:532-574`) | running | `requireInternalOrBoundGuestWrite`: the pair bound to a computer on the site, the body's owner and computer equal to the binding's; relations, entities and candidates for a platform-tier computer only | **relayed** (P3, 2026-12-07) |
| gateway (8084) | `POST /provider/v1/inference`, `/judgments`, `/search`, `/source-api`, `/fetch`, `/provider/anthropic/*` (`internal/gatewayruntime/provider.go:361`, `jev.go:89`, `search/search.go:185`) | running | bearer pinned to the peer address (`bearer_binding.go:190`, `guest_reach.go:85-114`) | **relayed** (R1, 2026-12-03) |
| vmctl (8083) | `POST /internal/vmctl/computers/capsule-reservations`, `GET /internal/vmctl/computer-version-routes/resolve` (`internal/autoputer/capsule_host_memory.go:74`, `run.go:1101`), `POST /internal/vmctl/computers/effective-release` (`internal/vmctl/reported_release.go:121`; relayed 2026-12-07, P5) | running | tap address bound to a computer (`guest_reach.go:35-48`) | **relayed** (R1, 2026-12-03; the ingress consults `siterelay/routes.go` for every service) |
| proxy (8082) | `POST /internal/platform/texture/publications` (`internal/agentcore/story_publish.go:515`) | running | `boundProxyGuest` (`guest_authority.go:55`) | **relayed** (2026-12-07): home reads the document and revision through the signed forward to the bound computer, `internal/proxy/publish_relayed.go` |
| maild (8087) | `GET /api/email/messages/{ref}` (`internal/maildesk/http.go:38`) | running | tap-bound owner (`maild/api.go:126-150`) | **relayed** (R1, 2026-12-03) |

What home needs, for N2 (not built by M5): one resolver that reads the pair
(`X-Choir-Relayed-Site`, `X-Choir-Relayed-Guest`) only when the connection comes
from the tunnel address; lookups of a guest by (site, address) in vmctl's
`lookup-guest`, corpusd's `bindTapCaller`, the gateway's bearer pin, the proxy's
`boundProxyGuest` and maild's owner binding (guest pools of two sites collide);
vmctl's ingress allowlist widened to the two guest routes only after that;
the relayed site equal to the placement's site on every relayed call (the
bearer's epoch is already checked); the issuer, fence-push and import routes
left closed to relayed requests (`placement.Relayed`). The move itself needs
only the first two rows' routes for the boot (credential exchange and key
delivery, the head and replay) plus `/health`: with those the guest boots and
reports healthy, which is what the mover waits for. The move to a site fails
safely: it stops at its health wait, stuck, until they exist.
