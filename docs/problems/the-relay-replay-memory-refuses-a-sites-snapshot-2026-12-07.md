# The relay's replay memory fills in the minutes after a deploy and refuses everything a site sends to the tape (2026-12-07)

Standing: governing | kind: happened | settled-by: the drill computer's snapshot completing on the site after a deploy with no "filled its replay memory" line at home through the following ten minutes, and the chosen repair landing with its cap derived from a stated sender-side bound

## Problem

Home's relay ingress for the corpus service (port 8086) refuses requests from
the site with 503 `relay_busy` ("has filled its replay memory"). It is not
an occasional event: 558 refusals since 2026-12-05 22:30 UTC, all on 8086,
all for the one site, in bursts that start within a few minutes of each
deploy. While the replay memory is full, **every** request the site's guests
send to the corpus service is refused, not only the one that filled it: tape
appends and pins, file-sync uploads, snapshot chunk uploads. A computer on
the site that was mid-snapshot or mid-append at that moment fails and backs
off for twenty minutes or more.

## Evidence

Counts are from home's `siterelay` journal and the site guests' console logs
(UTC). The consoles begin 2026-12-06 18:5x, so nothing earlier on the site is
measured.

- **Refusals by burst on 2026-12-07** (all `ingress 8086`, all the one
  site): 03:27:06 to 03:27:14, 5; 06:05:43 to 06:09:09, 15; 07:26:48 to
  07:29:49, 15. None since 07:30 (checked at 07:45). The 2026-12-06 bursts
  are larger (about 130 around 12:41, about 100 within ten seconds at 13:58).
  Between bursts there are none: the steady state does not fill the memory.
- **Each burst begins about three minutes after the guests boot** (a deploy
  restarts them): the drill computer's runtime started 06:03:00 and its
  first file sync failed 06:05:43; the 07:2x burst follows a boot at 07:23:57
  with a first failure at 07:26:48. All three guests then fail at the same
  second (3 refusals at 06:05:43, 3 at 06:08:26, 3 at 06:08:27, 3 at
  07:26:48), which is a restart in lock step, not three independent faults.
  The home ingress process had been up since 05:56:17 for the 06:05 burst, so
  the queue did not start full.
- **What the guests saw in the same window.** File sync: "periodic file sync
  failed: ... upload chunk ...: status 503" on all three live guests, at
  06:05:43, 06:08:26, 06:09:09, 07:26:48, 07:29:24. Tape: a platform poll's
  event pin got "corpusd returned 503: this site has used its share of replay
  memory" at 06:06:05; a computer's `snapshot_recorded` append got the same
  at 07:27:22, after a re-send. Snapshot chunk upload: status 502 at 06:06:15
  and 07:27:23 for the drill computer; home logged no "unreachable" line at
  either time, so the 502 is not explained here.
- **Code.** `internal/siterelay/nonce.go:29`: `DefaultNonceCap = 1<<15`,
  refusing when full (`Add`, line 66 and 76). The window is `2 * skew`
  (`internal/siterelay/ingress.go:78`), with skew `DefaultSkew = time.Minute`
  (`proto.go:108`): two minutes counted from local receipt. The memory is one
  cache per ingress handler (one per port) and per site
  (`siteNonces.forSite`, `nonce.go:113`): all guests of the site share one
  32,768-nonce cache per port, with no per-guest share. A request costs a nonce
  only after its site, key, state and route have passed
  (`ingress.go:152` is the log line). Nothing else can make `Add` return
  full: expiry runs at the head on every `Add`, the queue is in receipt
  order, and the only constructor is `siteNonces.forSite` (the other is a
  test hook, `IngressConfig.Nonces`). So the memory is full of live nonces:
  at least 32,768 accepted requests inside two minutes, about 270 a second.
- **History.** `git log -S DefaultNonceCap` finds one commit, `d8370c71f`
  (2026-12-03), which introduced the cap with the comment "about 270 requests
  a second held for the 2-minute window". That is the cap divided by the
  window, not a rate derived from a sender. `docs/design/multi-host-2026-12-02.md`
  says nothing about the replay memory. The project rule "a hardening cap must
  be derived from a sender-side bound or be no lower than before" was not met
  and no earlier cap existed.
- **The sender-side bound that does exist is concurrency, not rate.** The
  site's relay allows 256 calls in flight per port and 32 per guest
  (`relay.go:54`, `:213`), over a tunnel of about 0.3 ms
  (`relay.go:189`), with no connection reuse. One guest can therefore send far
  more than 270 a second.
- **Who can send that many (code).**
  - File sync (`internal/autoputer/file_sync.go:632-658`) sends one `PUT` per
    4 MiB chunk of every file, one at a time, with no existence check. Its
    cache is emptied at process start and on every failed pass (`:543-549`),
    so the pass after a boot, and every pass after a refused one, resends the
    whole tree. A refused pass aborts at the first 503, which puts the next
    pass back at zero. The drill computer's tree is about 4,000 files and
    210 MB (the capsule spawn lines, 06:13:41), so one cold pass is at least
    4,000 requests; three guests together, plus boot traffic, is a plausible
    but unmeasured route to 32,768.
  - Snapshots (`internal/snapshot/snapshot.go:87`, `:94`, `:551`) cut the
    runtime's SQLite store at 4 MiB, probe each distinct chunk with a `HEAD`
    and upload the missing ones, with 4 workers. The captured stores are
    tiny: the one completed snapshot is 1 chunk (1.1 MB); the failed one on
    the other computer failed "after 1 of 1 chunks". So today's snapshots are
    victims, not the cause. One computer on the site
    (`computer-1355b83bced1613eb048ee28d66688a8`) has an 85 GB store, about
    20,300 chunks; it is refusing to capture for lack of free space, but if it
    captured, its probes alone would be about 60 percent of the cap, at
    thousands a second.
  - Retries: file sync does not retry in the pass. The tape client re-sends an
    append once. Snapshots back off 20 minutes, then longer.
- **Consequence for snapshots.** One snapshot from the site has completed
  since the consoles begin: `computer-44332a882155756a73aef7fd5e52df00` at
  07:26:58, 1 chunk. Before the 07:23 deploy the failures were status 403
  "register snapshot root ... not relayed" (the route landed in that deploy),
  not replay memory. After it: the drill computer
  (`computer-59c902c5d46caecc0a180a8557164e72`) failed at a chunk upload with 502
  at 07:27:23, and `computer-648295f0b4805605b0f359919b844951` failed its
  `snapshot_recorded` append with the replay-memory 503 at 07:27:22. Both back
  off to 07:47. Whether the next attempt completes was not yet visible at
  07:45. The model gateway (8084) has its own cache, so a full corpus cache
  does not refuse model calls; whether paper publishing (8082 and 8086 routes)
  is refused depends on which port it uses: the story routes on 8086 are.

## Belief

The refusals are the replay memory really full of live nonces (code reading,
over 90 percent): nothing else in the code can produce the log line. The
driver is a burst of 32,768 or more requests in two minutes from the site's
guests after they boot, most likely the cold file-sync pass of the guests
(about 55 percent), with boot and tape traffic adding to it. The cap is not
derived from anything and is too low for the burst a restart of several
computers can send. The snapshot failure is a consequence, not a cause.

Update (home side, 2026-12-07, `docs/changes/2026-12-07-the-relay-replay-memory-is-per-guest.md`):
the entry cost was measured at about 72 bytes with a 16-byte digest, not the
60 to 130 estimated above, and the memory is now per guest (65,536 each) with a
site total of 262,144. No sender-side bound exists for a rate (the relay
bounds calls in flight, not calls per second), so the caps are set from memory
and are no lower than before for any one guest; that is a stated exception to
"derive from a sender bound", not a derivation. The signature covers the guest
but a site picks its own nonces, so the replay lookup stays site-wide and only
the quota is per guest. The ingress now logs a per-minute count by (site, guest,
route), which turns the 32,768 inference into a reading after the next deploy.
This does not settle the record: option (a), the sender-side repair, is open.

## Remaining error

- **Accepted requests before the first refusal cannot be counted.** The
  ingress logs refusals only; the corpus service logs no access lines; the
  guest consoles do not log successful calls. The 32,768 is inferred.
- The routes and guests that made up the burst are unmeasured; the file-sync
  attribution is from the code and the timing (first failure about three
  minutes after boot, in lock step), not a count.
- The drill computer's file count is from the capsule spawn lines (4,004
  linked), which may not be the whole files root.
- The 502 on the chunk upload has no home-side log; it may come from the
  site's relay (its limits or tunnel) rather than home.
- Consoles before 2026-12-06 18:5x are not there; "no snapshot since" is only
  for that span.

## Options

- **(a) One request asks about many chunks.** A batch "which of these digests
  are held" route used by file sync and by snapshots, then upload only the
  missing ones. A cold pass becomes tens of requests plus the uploads that are
  truly missing. It fixes the cause for both senders, keeps the cap and the
  window as they are, and is also what the project rule asks (fix the caller).
  Costs: a new relayed route (red), a change in two senders, and keeping the
  file-sync cache across a failed pass (the comment at `file_sync.go:535`
  gives the reason it is dropped: chunks no root names are collected after a
  grace; the batch check refreshes held chunks, so the reason goes away).
  Leaves: the cap is still arbitrary and one guest can still fill the site's
  share with other routes.
- **(b) Cheaper entries and a per-guest share.** An entry costs about 110 to
  130 bytes (queue slot 40, map slot about 35, the 22-byte nonce string 24
  plus header), about 4 MB per full cache. A 16-byte array key and an integer
  time would be about 60 bytes. Home has 31 GB of memory with about 20 GB
  available and the ingress process about 23 MB, so a cap of 2^20 (about
  70 MB per site and port when full, 350 MB for five ports) is affordable.
  Keying the count per guest (`Verified.Guest` is known at the check) with a
  quarter of the cap each means one computer cannot starve the others.
  Leaves: a cap with no sender behind it, only a bigger one; and the senders
  still send tens of thousands of requests.
- **(c) A sender-side pace.** Not recommended: the project's rule is that a
  limit on our own calls is a code problem to fix in the caller; a pace here
  would only hide (a)'s cause. If it were ever added, it would be derived from
  cap divided by window, with its reason beside it.
- **(d) A shorter window.** Two minutes is twice the skew bound; the skew
  (one minute) is what the verify allows between the site's clock and
  home's. Halving it halves the memory and doubles the rate the cap allows.
  It does not remove a burst that comes in seconds, and it lowers the
  replay protection's margin. Not needed.

## Recommendation

(a) first, as the repair: a batched held-chunk check for file sync and
snapshots, with file sync keeping its cache across a failed pass. Then (b) in
the same line of work, because the cap has no derivation: derive it from the
sender bound that exists (the relay's 32 calls per guest and its measured
round trip), key it per guest, and make the entry cheaper so the number can be
that large. Do (c) and (d) not at all.

Deployed proof: after a deploy that restarts the site's guests, a snapshot of
`computer-59c902c5d46caecc0a180a8557164e72` completes (a `snapshot taken` line
in its console and a `snapshot_recorded` event), with a count of zero for
"filled its replay memory" in home's `siterelay` journal from the deploy
through the next ten minutes, and file-sync passes after the boot that succeed
(no "upload chunk ... status 503"). The count of accepted requests per route
should be added to the ingress log (a counter line each minute) in the same
landing, so the next such number is read and not inferred.
