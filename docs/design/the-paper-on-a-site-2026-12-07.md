# The paper on a site: what a computer on a site cannot reach, and a paper that stops publishing is noticed

Standing: undecided | kind: wanted | settled-by: nothing yet; one agent's reading of the code at origin/main b81949781 on 2026-12-06 and the lead's host readings of the same day; not reviewed by a panel | note: section 6 holds the owner's questions with the defaults the work proceeds on

Class of this file: green (a design). Nothing in it is built. It builds on
[the multi-host design](multi-host-2026-12-02.md), the
[cold move runbook](../reference/COLD-MOVE.md) and the change entry
[relayed guest identity](../changes/2026-12-03-relayed-guest-identity.md),
and it replaces that entry's design note on publication (the guest pushes
the bytes) with a smaller fix that became possible on 2026-12-05.

Marks used below. **V\***: read in this lane by the author, caller and
handler. **V**: read by one of three read-only surveys run for this
document (the caller's code was read; file and line given). **I**:
inferred, not read end to end. Nothing was run; no host was touched.

## The incident

On 2026-12-06, between 06:31 and 06:39 UTC, the paper (the platform
computer; class `critical_protected`) was cold-moved from home to the
site. The move's verify step passed: the guest ran and its `/health` was
ok. From then on, for more than 20 hours, it published nothing. The
public front page's newest story is dated 06:30 UTC. The paper kept
working: about 520 model calls an hour through the gateway, none failing;
captures, research and story writing went on. Its console repeated three
refusals from the relay's door: the publication route at the proxy
(`relayed_publication_unsupported`), and `service_restricted` for
`/internal/platform/support-verdicts` and
`/internal/platform/story-entities/candidates`. No check noticed.

No problem record exists for this yet (`docs/problems/` has none dated
after 2026-12-06 that names it). The contract wants one before or with
the first fix; this lane writes one document only, so the record is the
lead's to land, or the first station's.

Two frame changes, before the detail.

1. **The refusal was correct and the move was not.** The door was built
   closed for publication on purpose and said so. What was missing is
   that nothing connects "what this computer does" to "what its
   destination can do". The move asks only for disk, memory and the
   guest release. Section 3 puts that question into the move.
2. **"Alive" was measured, "useful" was not.** Every check that exists
   measures an input or a process (a model call, a health answer, a unit
   that did not fail). The paper's only product is a publication, and
   nothing reads publications. Section 3 adds one check that does.

## 1. The audit

### 1.1 What a computer calls at home

A guest reaches five home services by the URLs in its kernel arguments
(`internal/vmmanager/manager.go:2253-2259`): proxy 8082, vmctl 8083,
gateway 8084, corpusd 8086, maild 8087. A capsule also uses two mirrors,
8088 and 8089. On a site the relay forwards only the allowlist of
`internal/siterelay/routes.go` (`relayedRoutes`; an `exact` entry matches
only that path, a `prefix` entry only longer paths, each for the listed
methods). The guest calls nothing on the auth service.

The table is from the guest side: every place guest code builds a
request to one of those services (found by listing every
`http.NewRequest` outside the host packages and every route constant in
`internal/types`). "Paper" says whether the Autopaper pipeline on the
platform computer exercises the call. "Identity" says how the home
handler decides who is calling: **bearer** (an epoch-bound credential,
site-fenced against the placement), **pair** (the address alone, bound by
vmctl from the relay's attested (site, address) pair to a computer placed
on that site), **dial-back** (home opens a connection to the caller's own
address).

| # | Method and route | Port | Caller, and what for | Paper | Relayed today | Effect of the refusal | Identity at home | Mark |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | POST `/provider/v1/inference` | 8084 | `gatewayruntime/provider.go:361`; every model call | yes | yes | none | bearer, pinned to the pair | V |
| 2 | POST `/provider/v1/judgments` | 8084 | `gatewayruntime/jev.go:89`; Jev | yes | yes | none | bearer | V |
| 3 | POST `/provider/v1/search` | 8084 | `search/search.go:185`; web search | yes | yes | none | bearer | V |
| 4 | POST `/provider/v1/source-api` | 8084 | `search/source_api.go:59`; keyed source APIs | yes | yes | none | bearer | V |
| 5 | POST `/provider/v1/fetch` | 8084 | `hostfetch/transport.go:61`; web fetch for polls and reads | yes | yes | none | bearer | V |
| 6 | GET `/provider/anthropic/grant` | 8084 | `capsule/claude_delegate.go:195`; delegate grant | no | yes | none | bearer, already pinned | V |
| 7 | POST `/provider/anthropic/v1/messages`, `.../count_tokens`, GET `.../v1/models` | 8084 | `capsule/egress_model_relay.go:173`; capsule model relay | no | yes | none | bearer, already pinned | V |
| 8 | POST `/internal/computers/credentials/exchange` | 8086 | `selfdev/credentials.go:109`; boot | yes | yes | none | envelope in the body, site-fenced | V |
| 9 | POST `/internal/computers/credentials/consume` | 8086 | `selfdev/credentials.go:216`; boot | yes | yes | none | bearer | V |
| 10 | POST `/internal/computers/credentials/renew` | 8086 | `selfdev/credentials.go:288`; running | yes | yes | none | bearer | V |
| 11 | POST `/internal/computers/keys/realization-delivery` | 8086 | `autoputer/key_delivery.go:48`; disk key at boot | yes | yes | none | bearer at the admitted epoch | V |
| 12 | GET `/internal/computers/events/head` | 8086 | `computerevent/http_client.go:130`; tape head | yes | yes | none | bearer | V |
| 13 | POST `/internal/computers/events/append` | 8086 | `computerevent/http_client.go:239`; tape append | yes | yes | none | bearer | V |
| 14 | POST `/internal/computers/events/pin` | 8086 | `computerevent/http_client.go:153`; payload pin | yes | yes | none | bearer | V |
| 15 | GET `/internal/computers/events/payload` | 8086 | `computerevent/http_client.go:268` | yes | yes | none | bearer | V |
| 16 | GET `/internal/computers/events/replay` | 8086 | `computerevent/http_client.go:341`; boot and rebuild | yes | yes | none | bearer | V |
| 17 | GET `/internal/computers/keys/escrow/status` | 8086 | `autoputer/key_escrow.go:113` | yes | yes | none | bearer | V |
| 18 | GET `/internal/computers/keys/escrow-public-key` | 8086 | `autoputer/key_escrow.go:130` | yes | yes | none | bearer | V |
| 19 | **PUT** `/internal/computers/keys/escrow` | 8086 | `autoputer/key_escrow.go:102`; upload the wrapped disk key, once per computer | only a new computer | **no: method mismatch.** The list says `GET POST`; the guest sends PUT and the handler takes only PUT (`platform/key_escrow_http.go:87`) | a computer that has never escrowed its key cannot do it from a site: before genesis the boot restarts in a loop (`custodian key escrow before genesis ... (transient; restarting)`); after genesis it is deferred to every next boot. The paper escrowed long ago and is unaffected | bearer | V\* |
| 20 | GET, PUT `/internal/computers/files/root`; GET `.../files/roots` | 8086 | `autoputer/file_sync.go:259,365,687`; the owner's files | yes | yes | none | bearer | V |
| 21 | GET, PUT `/internal/computers/files/chunks/<digest>` | 8086 | `autoputer/file_sync.go:431,661`, `snapshot/http_chunks.go:56,150`; file and snapshot chunks | yes | yes | none | bearer | V |
| 22 | **HEAD** `/internal/computers/files/chunks/<digest>` | 8086 | `snapshot/http_chunks.go:78`; "is this chunk already held" | yes | **no: method mismatch** (`GET POST PUT`) | harmless and wasteful: the probe error is counted and the chunk is uploaded again | bearer | V |
| 23 | **PUT** `/internal/computers/files/snapshot-root` | 8086 | `snapshot/http_chunks.go:105`, called at `snapshot/snapshot.go:440`; declare a snapshot's chunks | yes | **no: not listed** | **no computer on a site ever completes a snapshot** (`snapshot: register snapshot root: status 403`; the producer logs `runtime: snapshot failed` once per change of reason). The replay a rebuild needs grows without bound. This holds for all six computers on the site, not only the paper | bearer (`authorizeFileCAS`, `platform/snapshot_roots.go:618`) | V\* |
| 24 | GET, POST `/internal/computers/checkpoints`; GET `.../checkpoints/list` | 8086 | `selfdev/credentials.go:541,641,864,896` | yes | yes | none | bearer | V |
| 25 | POST `/internal/computers/verifier-key/preflight`; POST `.../route-projection-certificates` | 8086 | `selfdev/credentials.go:606,681`; self-development | no | yes | none | bearer | V |
| 26 | GET, POST `/internal/computers/self-development/mode`; POST `.../consensus`, `.../package-publish` | 8086 | `selfdev/credentials.go:374,411,492` | no | yes | none | bearer | V |
| 27 | GET `/internal/computers/platform-updates/blob/<digest>` | 8086 | `computerevent/http_client.go:300`; update blobs | no | yes | none | bearer | V |
| 28 | **POST** `/internal/computers/selfdev-builds`, **GET** `.../selfdev-builds/<job>` | 8086 | `hostbuild/client.go:36,49`; host build of a candidate | no | **no: not listed** | a self-development operation ends `request_refused`. The paper is refused self-development by rule anyway | bearer | V |
| 29 | POST `/internal/platform/captures` | 8086 | `researchtools/capture_sink.go:108`; every source poll and research read | yes | yes | none | pair; owner and computer in the body must be the binding's | V |
| 30 | GET `/internal/platform/captures/<id>`, `.../bodies/<sha>`, `.../by-url` | 8086 | `researchtools/capture_sink.go:147,169`, `capture_search.go:180` | yes | yes | none | pair | V |
| 31 | POST `/internal/platform/captures/search`, `.../neighbours`, `.../page`, `.../near`, `.../edges`, `.../texts` | 8086 | `researchtools/capture_search.go:160`, `capture_neighbours.go:57`, `corpus_repl.go:47` | yes | yes | none | pair | V |
| 32 | GET `/internal/platform/objects` | 8086 | `researchtools/capture_sink.go:195`; list own captures | yes | yes | none | pair, scoped to the binding | V |
| 33 | POST `/internal/platform/search-leads`, `.../by-capture`, `.../by-conversation`, `.../tried` | 8086 | `researchtools/search_leads.go:52,91,134,156` | yes | yes | none | pair | V |
| 34 | GET `/internal/platform/published/search` | 8086 | `researchtools/published_search.go:49` | yes | yes | none | pair | V |
| 35 | GET `/internal/platform/published/ask` | 8086 | `agentcore/api_autoradio_paper.go:203`; a listener's question | no | yes | none | pair | V |
| 36 | GET `/internal/platform/publications/versions/<id>` | 8086 | `textureowner/revise_sources.go:53`, `agentcore/platform_feed.go:181` | yes | yes | none | pair | V |
| 37 | GET `/internal/platform/opeds`, GET `/internal/platform/notices` | 8086 | `agentcore/platform_feed.go:171,176` | I: no | yes | none | pair | V |
| 38 | POST `/internal/platform/oped-verdicts` | 8086 | `agentcore/platform_feed.go:187`; the op-ed gate's verdict | I: yes | yes | none | pair | V |
| 39 | **POST** `/internal/platform/support-verdicts` | 8086 | `agentcore/story_publish.go:574`; citation verdicts for the published check overlay | yes | **no: not listed** | `story verdicts: N verdicts not published; their citations stay pending in the overlay`. Never retried | pair with owner and computer match (`requireInternalOrBoundGuestWrite`, `platform/authority.go:81`); nothing to change in the handler | V\* |
| 40 | **POST** `/internal/platform/story-relations` | 8086 | `agentcore/story_publish.go:532,542`; validate, then export, a story pair's relation | yes | **no: not listed** | the validate call fails, so nothing is recorded on the tape and nothing is exported | the same rule (`platform/publication_related_story.go:366`) | V |
| 41 | **POST** `/internal/platform/story-entities` | 8086 | `agentcore/story_publish.go:552,562`; validate, then export, a story's entities | yes | **no: not listed** | the validate refusal goes back to the model as a tool error; nothing recorded | the same rule (`platform/publication_story_entities.go:341`) | V |
| 42 | **POST** `/internal/platform/story-entities/candidates` | 8086 | `agentcore/story_publish.go:569`, from `story_analysis.go:246`; the candidate entities a story is analysed against | yes | **no: not listed** | `story analysis: ... candidates: ...`; the analysis runs with no candidates | the same rule (`platform/publication_entity_candidates.go:599`) | V |
| 43 | **POST** `/internal/platform/texture/publications` | 8082 | `agentcore/story_publish.go:515`; publish one committed revision of a story | yes | **no: refused by rule**, at the door (`siterelay/routes.go:184`) and again in the handler (`proxy/guest_reach.go:151`) | **the paper publishes nothing.** A 403 is not retried: `story publish: <doc> vN (revision <id>) failed and stays a gap after 1 attempt(s)` | pair, then **dial-back**: the proxy reads the document and the revision from the computer's own URL (`proxy/platform_publish.go:233-349`) | V\* |
| 44 | POST `/internal/vmctl/computers/capsule-reservations` | 8083 | `autoputer/capsule_host_memory.go:63` | no | yes | none | pair | V |
| 45 | GET `/internal/vmctl/computer-version-routes/resolve` | 8083 | `vmctl/route_client.go`, from `agentcore/platform_update.go:513` | no | yes | none | pair | V |
| 46 | **POST** `/internal/vmctl/computers/effective-release` | 8083 | `vmctl/reported_release.go:121`, at every boot (`agentcore/runtime.go:1353`); "this is the release I run" | yes | **no: not listed** | three tries 30 s apart, then it gives up; home's record of what the computer runs goes stale | pair (`bindRequestToGuestComputer`, `vmctl/reported_release.go:95`) | V\* |
| 47 | **POST** `/internal/vmctl/computer-version-routes/apply-self-development`, `.../apply-platform-follow`, `/internal/vmctl/computer-version-inputs/resolve` | 8083 | `vmctl/route_client.go:113,123,140`; route projection | I: no | **no: not listed** | `materializer: route projection failed`; the operation fails | I: pair | V (caller) |
| 48 | GET `/api/email/messages/<ref>` | 8087 | `maildesk/http.go:38`; the mail desk reads one message | no | yes | none | pair, the bound owner's mail | V |
| 49 | GET on 8088 (Go module proxy) and 8089 (package mirror) | 8088, 8089 | `capsule/egress.go:61`, `capsule/mirror.go:24`; a capsule's fetches | no | **no: ports not relayed** (a named residual of the runbook) | a capsule build that needs a module or a package fails | none (unauthenticated mirrors) | I |

Counted as distinct (method, route) pairs: 75 audited, 59 relayed, 16 not
(rows 19, 22, 23, 28, 39 to 43, 46, 47 and 49; the two mirrors counted as
one each).

Not in the table because no guest code reaches them: the generic
object and edge writes (`objectgraph/http_store.go` has no caller
outside tests), `platform-updates/offer` (only a host-triggered
diagnostic sends it), `files/watermark`, the tape bundle, the vector,
retrieval, podcast, take, package and listing routes, and every gateway
route outside rows 1 to 7.

**What broke the paper**, in order of what a reader sees:

- row 43: nothing is published;
- rows 39 to 42: no citation verdict reaches the overlay, no story is
  analysed against candidate entities, no entity or relation is recorded;
- row 23: no snapshot completes (the paper's also met a second refusal of
  its own: free space on its data volume, an older record,
  `docs/problems/the-paper-refuses-its-snapshot-store-over-half-its-volume-2026-12-05.md`);
- row 46: home's record of the paper's release is not refreshed.

Rows 19, 22, 28, 47 and 49 did not touch the paper and do break other
computers on a site.

### 1.2 Home handlers that assume they can reach the caller, or key by its address

Every handler that decides who a guest is now does it through
`guestident.Resolve` and a lookup by the (site, address) pair: the
proxy's `boundProxyGuest`, corpusd's `bindTapCaller`, the gateway's
`peerKey` and `isAuthorizedRuntimePeer`, vmctl's `callerGuest` and
`guestOwnership`, maild's owner binding (V; the survey found no handler
that still keys guest state by a bare address; `auth/recovery.go:71`
uses the address for a rate limit and is not a guest identity).

One guest-initiated route dials back to the caller: the publication
route (row 43). The dial-back is not one request. `publishTextureRevision`
makes up to six kinds of call to the computer (V\*): GET the document,
GET the revision, GET the document's models, GET content items and POST
`/api/content/import-url` for source snapshots
(`enrichTexturePublicationSourceEntities`), reads for the revision's
links (`publishLinksFor`), and, after the answer, POST the `published`
notice (`tellComputerPublished`).

No route is restricted to the platform computer by who calls it (V). The
paper's standing is decided when the front page is read, not when it is
written: a publication reaches the front only if its mode is `auto` and
its owner is in corpusd's configured list of Autopaper owners
(`platform/publication_front.go:209`; with no list configured every
owner passes). `IsPlatformComputer` exists and is used to refuse the
paper self-development and to pick the paper for the liveness probe and
the ring walk; no caller check uses it.

### 1.3 What home initiates toward a computer

Home reaches a computer on a site in two ways only: the proxy's signed
forward (`proxy/placement_route.go:481-527`, verified on the site by
`vmctl/site_forward.go`) and vmctl's signed instructions to the site's
controller.

| What home does | Where | Works for a computer on a site | Mark |
| --- | --- | --- | --- |
| A browser's requests, pages, streams | `proxy/handlers.go:829,954`, `computer_surface.go:71` | yes, the signed forward | V |
| The websocket | `proxy/handlers.go:1276` | yes, the signed forward | V |
| The health wait at start, the boot timeline | the manager on the host that boots the VM | yes: the site's own manager does it, on a signed start | V |
| A planned restart for a new release | `vmctl/cold_move.go:842` (`RefreshInPlace`), `site_watch.go:285` | yes, a signed instruction; only for an idle computer unless the operator overrides. The paper is never idle | V |
| Restart of a computer that died | `vmctl/site_watch.go` | yes, once a minute, three times an hour | V |
| **The publication fetch, guest-initiated** | `proxy/guest_reach.go:142` | **no: refused** | V\* |
| **The publication fetch, owner-initiated** (publish, opinion) | `proxy/platform_publish.go:141,211` | **no**: the resolver ends in `urlOnly` and answers "this action is not available for it yet". An owner whose computer is on the site cannot publish by hand either | V |
| Publication proposal and export reads | `proxy/platform_public.go:311` | no, the same refusal | V |
| Paper expansion (reads of the paper's documents and research) | `proxy/platform_expand.go:365-399` | no, the same refusal, when the paper is on a site | V |
| Checkpoint, restore, replace-workspace, rematerialize, producer reports, self-development, packages, verifier repin, operator acts, execution identity | `proxy/computer_lifecycle.go:420,656`, `self_development.go`, `host_calls.go:22`, `platform_operator_computers.go:402`, `execution_identity.go:416` | no: a key-authenticated call gets the same refusal; a browser session falls back to home's own record of the computer, which is not active (I for the record's state) | V |
| The read that must not wake a computer | `proxy/handlers.go:951` | no, the same refusal | V |
| The runtime block of compute status | `proxy/compute_status.go:661` | not probed; it is silently absent | V |
| Deploy refresh, the ring walk's four guards, cache return and balloon, wedge detection, host stop | `vmctl/deploy_refresh.go`, `ring_walk_handler.go:115`, `guest_cache_return.go`, `ownership.go:4189` | no: each walks home's own registry, where a moved computer is not active. **The paper is ring R5; while it is on a site no guard watches it** (I for the registry state) | V |
| Cold recovery's verifier | `cmd/vmctl/main.go:278` | no: it dials home's stale record | V |
| A mail-sent trace event into a computer | `maild/trace_events.go:76` | no: the resolve answers `placed_elsewhere`, the event is logged and dropped; the mail is sent | V |
| Account suspend and purge | `accountpurge/host.go`, `vmctl/account_deletion.go:341` | **I: no.** No instruction to a site was found, so a deleted account's computer on a site would keep running. Not traced end to end; this needs its own problem record | I |
| Operator scripts that read `computer_url` from home's list | `scripts/*.py`, `.github/scripts/node-b-ci-deploy` | no, home's computers only | V |

Nothing was found that home pushes for snapshots, checkpoints or
platform updates: the guest pulls them (rows 20 to 27).

## 2. The fixes, one station each

Order: the detector first because it protects today whatever else lands
(D1 can go in parallel with P1); then publishing (P1, P2), then the rest
of the paper's routes (P3), then the gate that makes a wrong move refuse
(G1, G2), then the other computers' gaps (P4, P5), then recovery (R1).

Each station is one builder in one lane and one review. Tests are
written first, from the failure list given. Every landing that is not
docs-only carries `Ring-Expedite:` and a change entry, and its claim is
entered in the calibration ledger before the landing. Proof is on
staging with the drill computer placed on the site, never with the paper.

### P1. Home reads a site computer's document through the signed forward (red)

The refusal message says home cannot reach a computer on another site.
Since 2026-12-05 it can: the proxy's signed forward. The change entry of
2026-12-03 recommended that the guest push the bytes instead, because
then the only other way was to open the tunnel toward a guest. That way
is now open, proved, and used for every browser request, so the smaller
fix is for the publish path to use it. No guest change, no new body
format, no guest security epoch.

- `publishTextureRevision` and the helpers it calls take a
  `computerRoute` in place of a URL string, and every request they make
  goes through the client whose transport is `siteTransport`, with the
  site route in the request context (`beginRoute`). For a local computer
  nothing changes.
- `HandleGuestTexturePublication`: for a relayed caller, bind the pair
  (`boundProxyGuest`), then take the computer's route from the placement
  view. Refuse unless the route's site is the site the pair came from
  and the binding's computer is the route's computer. The forward is
  signed for (site, computer, epoch); the site refuses it unless the
  computer runs there at that epoch.
- The owner's publish and opinion routes stop using `urlOnly` and use
  the same route, which repairs the owner-initiated row of 1.3.
- The door stays closed in this station; nothing reaches the new code
  from a site until P2.

Security. The identity of the publisher is the relay's attested pair,
bound by home to a computer placed on that site at the bound epoch; the
content is whatever the site answers to the forward (what a site sends
back is not signed; home trusts it as the tunnel's one peer). So a
compromised site can publish, as any computer placed on it, any text it
likes, in mode `auto`. For a user's computer that is a public page under
that user's name that the front page does not list (the owner list). For
the paper it is the public front page. That is not a new power in kind:
the site already runs the VM and holds its memory, its disk and its
credentials, and could make the paper write anything; but until now it
could not get it published. **Placing the paper on a site makes that
site trusted with the front page.** That is owner question 1. A site
cannot publish as a computer placed elsewhere (no binding; the forward is
refused), cannot choose the owner (the binding's), cannot choose the
mode (the route's), and cannot make a non-paper owner's story reach the
front, provided the owner list is configured: the test below pins that,
and a deploy check should fail if the list is empty on home.

Failure list (tests first): a relayed publish whose pair binds to a
computer placed on another site; whose placement moved between the bind
and the fetch (the site answers stale: the caller gets a retryable 503,
which the guest retries); whose forward returns a document owned by
another user; a site that answers the revision of a different document;
a publish while the row is `moving`; a local guest's publish unchanged
byte for byte; an owner publish for a computer on a site; a relayed
non-paper computer's `auto` story is absent from the front. Protected
surfaces: the public object graph, the guest-security surface
(`internal/proxy/guest_reach.go` is on the list, so the trailers apply).
Review: two seats. Rollback: revert; the door is still closed.

### P2. Open the door for publication (red, small)

`siterelay/routes.go`: port 8082 gains
`exact("/internal/platform/texture/publications", "POST")`; `RefusalFor`
loses its special case; `guestident.PublicationRefusalCode` and
`PublicationRefusalMessage` and the proxy's early refusal are deleted
(no switch is left behind). Failure list: every other proxy path still
refused at the door; GET on the route refused; the route with an encoded
slash refused. Deployed proof: the drill computer, placed on the site,
publishes a story revision and its version is readable at its permalink;
then it is moved back. Security: P1's. Rollback: revert (publishing from
a site is refused again; a computer on a site is back to gaps).

### P3. Relay the four story routes (red, small)

`relayedRoutes[8086]` gains POST for `support-verdicts`,
`story-relations`, `story-entities` and `story-entities/candidates`. The
handlers need no change: all four already require
`requireInternalOrBoundGuestWrite`, the rule captures use, and captures
are relayed today. Security: a compromised site can write verdicts,
relations and entities as a computer placed on it, for that computer's
owner; what those writes can touch in the shared graph (another owner's
story, a shared entity) is the local rule's question and is the same for
a guest on home. The builder reads the four service functions and states
in the change entry whether any write reaches an object the caller's
owner does not own; if one does, that route stays closed and the entry
says why. Failure list: each route through a real relay and ingress with
an unbound caller, with a body naming another computer, with a GET.
Rollback: revert.

As built (P3, lane `relay-story-routes`): the four rows are in `siterelay/routes.go`; the handlers needed no change. The four service functions write only under the bound owner (relations, entities and candidates also only for a platform-tier computer); none reaches another owner's object, so none stayed closed. The parity test of G2 is built with it (`siterelay/routes_parity_test.go`). Entry: `changes/2026-12-07-the-relay-carries-the-story-routes.md`.

### G1. The move refuses a computer whose work the destination cannot carry (red: vmctl)

Where: the preflight step of `moveRun.prepare`
(`internal/vmctl/cold_move.go:1136-1176`), on home, before the hold, the
fence or any row changes; refusals already have a shape there
(`ErrPreflight` with reasons, HTTP 409).

What: a table, `siterelay.NeedsOf(class)`, of the routes a computer of a
class must reach to do its job, next to the allowlist it is checked
against. For the platform computer (known from the tier file,
`computertiers`, as corpusd and the liveness probe already know it):
rows 39 to 43 and 23. For every computer: row 23. The preflight for a
target that is not home asks `siterelay.Allowed` for each need and
refuses with the route's name when one is closed: "the platform computer
publishes through POST /internal/platform/texture/publications, which is
not relayed from a site". This is a correctness refusal, not a switch:
no setting turns it off, and it stops refusing by itself the day the
routes are relayed. Had it existed on 2026-12-06 the move would have
answered 409 and changed nothing.

It also retires the rule of the runbook's first paragraph ("only the
drill computer is moved with this; that is the rule of this page, not an
allowlist in code"), which did not hold: the runbook is corrected in the
same change to say what the code now refuses.

Failure list: the paper to a site with the publication route closed
(refused, row unchanged); the same with the route open (passes); a user
computer unaffected by the paper's needs; a move back to home never
asks; the need table naming a route the allowlist test does not know
(test fails). Rollback: revert.

### G2. The route parity test, and a live publish check after a move (yellow, then orange)

G1 checks a table a person keeps. Two things keep the table honest.

- A test (yellow) that lists every guest call to a home service from one
  place and requires each to be either on the allowlist with its method
  or in a named "closed on purpose" list with a reason. The table of 1.1
  is its first content. It fails today on rows 19, 22, 23, 28, 46 and
  47, which is the point. To make it possible the routes move from
  string literals at the call sites into constants beside
  `types.StoryPublishPath` (a mechanical change, no behaviour).
- A live check in the move's verify step for the platform computer
  (orange). Publishing an already published revision again is defined to
  write nothing and return the version (`platform/service.go:265-268`,
  V\*). So the dry run needs no new mode: after the start on the target
  and before the move completes, home asks the paper (through the signed
  forward, an owner-authenticated guest route) to publish again the
  revision of its newest published version; the call travels guest,
  relay, ingress, proxy, forward, corpusd and must answer that version.
  A failure marks the move stuck at verify, which already mails the
  owner. This needs one small guest route and so a guest release; until
  it lands the runbook carries the same check by hand (section 3.4).

### P4, P5. The other computers' gaps (red, small each)

- P4: `files/snapshot-root` PUT (row 23), `keys/escrow` PUT in place of
  the `GET POST` that matches nothing (row 19), `files/chunks` HEAD (row
  22). All three are bearer routes behind the site fence; the question a
  reviewer asks is only whether the handler's capability check runs
  before any write (it does for snapshot-root, V\*). Deployed proof: a
  computer on the site completes a snapshot.
- P5: vmctl `effective-release` POST (row 46). Rows 28, 47 and 49 stay
  closed and move to the "closed on purpose" list with their reasons
  (self-development from a site is a named residual of the runbook),
  unless the owner wants self-development on a site now (question 6).

### R1. An owner act that publishes the heads (orange; only if question 3 says yes)

See section 4. A route on the paper, called by the operator, that for
each publish-auto story changed since a given time offers its head
revision to the normal publish path (every gate runs). It is an explicit
act with a time bound, not a boot-time resumer; nothing calls it by
itself. The same act re-sends the support verdicts committed since that
time.

### Not stations here, recorded so they are not lost

From 1.3: account suspend and purge for a computer on a site (needs a
problem record first; it is the only item that could leave a deleted
account's computer running); the ring walk's guards and deploy refresh
for a busy computer on a site (a paper on a site gets no release and no
guard); checkpoint and restore routes through the forward; cold
recovery; the mail trace event; status scripts with a fixed VM id and
host (`scripts/status-hourly:36`).

## 3. Detection

### 3.1 Why nothing noticed for 20 hours

| Check | Runs | Sees | Why it was silent | Mark |
| --- | --- | --- | --- | --- |
| Paper liveness probe (`scripts/paper-liveness-probe.py`, unit in `nix/choir-home.nix:1993`) | home, every 5 min | a gateway journal line for the paper's model calls in 30 min | the paper made 520 calls an hour. Also: its ALERT exits 0 and only writes a journal line, so even when it fires no one is told | V\* |
| Host alerts sweep (`scripts/node-b-host-alerts`) | home, every 5 min | failed units, a payment refusal, a stale backup; mails the owner | no unit failed | V |
| Stuck-move check (`scripts/node-b-cold-move-stuck`) | home, every minute | placement rows that need an operator | the move completed cleanly | V\* |
| The move's verify step (`vmctl/cold_move.go:1646-1670`) | once, in the move | the guest runs, `/health` ok, image checksum | a guest that cannot publish is healthy | V |
| vmctl's site watcher (`vmctl/site_watch.go`) | home, every minute | a computer the site says is down | it was up | V |
| Ring walk guards | during a release walk | readiness, appender wedge, boot, crash restart | they walk home's registry; and none reads output | V |
| Guest `/health` (`agentcore/api.go:663`) | on request | store stall, boot guard, projection wedge | no term for publishing | V |
| The guest's own `story publish:` lines | guest console | every gap, with its reason | console only, about two hours kept, no counter, no reader | V\* |
| `scripts/status-hourly` | the lead's machine, when run | counts model-call lines and prints "Publishing." | the label is derived from model calls, not publications; the VM id and host are fixed in the script | V |
| Front importance timer | home, every 10 min | scores the front's stories | does not look at their age | V |
| Disk alarm, forecast, memory meter, backup freshness | home | the host | not about the paper | V |

Alert paths that exist (V): mail to the owner through maild's host-alert
route, sent only by the sweep, only for a failed unit, a payment refusal
or the drive backup; journal lines at priority err, which need a reader;
the lead's status scripts, which need a session. There is no phone push
anywhere in the repository. So the only path that reaches a person with
no session open is: **a unit that ends failed**.

### 3.2 The detector: the paper's newest publication is too old

One host unit on home, `go-choir-paper-publish-probe`, a oneshot on a
5-minute timer, built like the stuck-move check.

- **Reads** home's own answer to readers: `GET
  /api/platform/publications/front?limit=1` on the proxy's loopback
  port (no sign-in; newest first by the publication's `updated_at`,
  which every version's publish rewrites, `platform/publication_front.go:218-223`).
  This is the outcome itself, the page a reader would see, and it needs
  no credential and no knowledge of where the paper runs. It is
  therefore blind to nothing a move can change.
- **Judges** `now - newest.updated_at`. Over the threshold: log one line
  at priority err naming the age and the newest story's time, and **exit
  nonzero**, so the unit is failed and the existing sweep mails the
  owner, reminds every 24 h and mails "recovered" when a publish
  arrives. No mail code in the probe.
- **Says which kind of silence it is**, in the same line, by reading the
  gateway journal as the liveness probe does: "the paper made N model
  calls in the same window" (working and not publishing: the incident's
  shape; look at the paper's console for `story publish:` refusals) or
  "and made no model call" (stopped: look at its schedules). The
  judgement does not depend on that second reading; a paper that
  publishes nothing is an alert either way.
- **Does not flap**: the proxy or corpusd unreachable keeps the previous
  result and says so (their own units are what the sweep reports), as
  the stuck-move check does; an answer that cannot be parsed fails the
  unit; a host up for less than the window is skipped.
- **The liveness probe's ALERT exits nonzero too** in the same change,
  so "no model call for 30 minutes" also reaches the owner. Today it
  reaches no one.

Threshold. The only measured cadence in the repository is of
2026-11-22: about 40 publishes an hour, 144 publishes of 70 stories in
3.6 hours (`docs/system-map.md`, section 5), which puts the usual gap
between publishes near two minutes. The default is **45 minutes**: with
a 5-minute timer and a 5-minute sweep the owner's mail leaves within 55
minutes of the last publish. That number is a default, chosen to meet
"within the hour", not a measurement. Before the station lands the lead
measures the real distribution on home's `graph` database and the
station records it; the threshold becomes the larger of 30 minutes and
twice the longest gap seen in 14 days outside known outages, and if that
exceeds 45 minutes the owner is asked (question 4), because then "within
the hour" and "no false alarm at night" cannot both hold.

```sql
-- gaps between consecutive publishes of Autopaper stories, last 14 days
-- (og_objects, graph database; column names as read in
--  internal/platform/corpus_schema.go:96-112; confirm with \d og_objects)
SELECT max(gap) AS longest, percentile_cont(0.99) WITHIN GROUP (ORDER BY gap) AS p99
FROM (SELECT created_at - lag(created_at) OVER (ORDER BY created_at) AS gap
      FROM og_objects
      WHERE object_kind = 'choir.publication_version' AND NOT tombstone
        AND owner_id = '<the paper owner id>'
        AND created_at > now() - interval '14 days') g;
```

Its own test (`scripts/test-paper-publish-probe.sh`, written first,
against a stub front answer and a stub journal): newest story 10 minutes
old passes; 50 minutes old fails with the "working" wording when the
stub journal has model calls and the "stopped" wording when it has none;
an empty front list fails; the front unreachable keeps the previous
result both ways; a garbage answer fails; host up 5 minutes is skipped;
recovery returns to exit 0. One more, against the sweep's own test
harness: a unit that fails again on every tick is one incident and one
mail, not a mail per tick (the stuck-move check relies on the same
behaviour; confirm it rather than assume it). Class yellow, plus the
unit in nix (both systems evaluate). Rollback: remove the unit and the
timer. Deployed proof: on staging, with the paper untouched, run the
unit once with the threshold set to one second in a transient
environment and see the failed unit and the mail; then the recovered
mail.

What this detector cannot see, named: a paper that publishes thin or
wrong stories on time; a front that is fresh because one story is
republished in a loop. Both are quality questions, not liveness.

### 3.3 The gate before a move

G1 (section 2) is the gate: the mover's preflight refuses to move a
computer to a site that cannot carry its work, and for the platform
computer the need is the five story routes and the snapshot route. It
belongs in the mover and not only in the runbook because the runbook's
rule was the thing that failed.

### 3.4 Until G2's live check exists: the runbook step

Added to the per-move checklist for the platform computer, after the
start on the target and before the source's clone is deleted:

1. within 15 minutes of the start, home's front shows a story newer than
   the start time (`curl` the front route on home's loopback, read
   `stories[0].updated_at`);
2. the paper's console on the site shows a `story publish: <doc>
   published vN` line and no `stays a gap` line;
3. the console shows `story verdicts: published N verdicts` and
   `runtime: snapshot` without `failed`.

If any is missing, move it back; do not wait.

## 4. The 20 hours of work

What the code does with a refused publish (all V\*, `agentcore/story_publish.go`,
`story_entities_source.go:203-241`, `platform/service.go:364-374`):

- The publish queue is in the paper's process only. A 403 is not
  retryable (only a timeout, 502, 503 and 504 are, twice, after 5 s and
  15 s). The revision is logged as a gap and dropped from the queue.
  **No timer retries it, no boot step refills the queue, and the move
  back restarts the process anyway.**
- A held revision is not lost: it is committed in the paper's own store
  and on its tape, which reached home through the relay the whole time.
- **A story publishes again when Texture commits its next revision**,
  which publishes as its own number with the story's whole current text.
  The versions in between stay gaps for good: corpusd refuses a revision
  below the latest published version, by design.
- **A story that gets no further revision is never published.** Stories
  opened during the 20 hours whose news ended in the 20 hours will not
  appear unless someone acts.
- There is no operator act that republishes gaps. The owner's publish
  route is the nearest thing and it is a trap for this purpose: it
  publishes in mode `owner`, and a publication's mode is fixed by its
  first version, so a story first published that way never reaches the
  front. For a story that already has a published version it would keep
  mode `auto`, but it fetches from the computer by the path section 1.3
  shows, and nothing drives it over a few hundred stories.
- Support verdicts: each batch was offered once and dropped. The
  verdicts themselves are committed in the paper's store. Nothing
  re-sends them (`publishStoryVerdicts` has one caller, right after the
  commit). When those stories publish later, the citations judged during
  the outage show as pending in the overlay, and stay so, unless the
  judge re-judges a pair it already holds a verdict for (I: not read;
  the lead can tell from whether new `story verdicts: published` lines
  cover old stories).
- Entities and relations: these validate at home before they are
  recorded, and the validation was refused, so for 20 hours nothing was
  recorded on the tape. That work is lost, not held; it is redone only
  if a later run analyses the story again. Entities that were recorded
  before the move are exported again at the story's next successful
  publish (the export reads the whole tape for the story).
- Captures were relayed throughout: 20 hours of captures are in home's
  store and usable.
- Snapshots: none completed on the site (row 23, and the space refusal).
  The producer starts again on home; the first one covers a longer tail.
- Spent and not recoverable: about 520 model calls an hour for 20 hours,
  roughly ten thousand calls, whose stories are unpublished or will
  publish late.

What the lead can read on home once the paper is back, to confirm each
point:

- publishing resumed: the paper's console shows `story publish: <doc>
  published vN (revision <id>)`; the front's newest `updated_at` moves;
- gaps are skipped, not filled: for a story published before and after,
  its versions on home jump (for example v7 then v12):
  `SELECT version_id, created_at FROM og_objects WHERE object_kind =
  'choir.publication_version' AND owner_id = '<the paper owner id>' AND
  created_at > '2026-12-06 00:00+00' ORDER BY created_at;` shows nothing
  between 06:31 on 2026-12-06 and the move back;
- how many stories are held: on the paper, the story documents whose
  head revision was committed inside the window (the owner's `GET
  /api/texture/documents` listing, by update time) set against the
  publications on home with a version after the move back; the
  difference is the stories waiting for a next revision;
- verdicts: `story verdicts: published N verdicts` returns, and no line
  mentions verdicts from before the move back;
- a corpusd refusal `revision N precedes the latest published version`
  in the proxy's journal would mean something is trying to fill a gap:
  none is expected.

The console keeps about two hours, so the count of gaps during the
outage cannot be read from it; it comes from the two stores as above.

## 5. Evidence class and what is not proved

Everything here is from reading code at one commit and from the lead's
host readings as reported. Not proved: that home's registry holds a
moved computer as not active (the "I" rows of 1.3); the column names in
the queries; that the sweep treats a unit failing on every tick as one
incident; the real publish cadence; that P1's fetches all pass the
site's forward as built (the forward signs method, path, query and
identity, not the body; the POSTs of the publish path carry bodies and
the site must pass them: read `vmctl/site_forward.go` first).

## 6. Questions for the owner, with the defaults the work proceeds on

1. **May a site hold the paper at all?** A site that holds the paper can
   write the public front page once P1 lands. Default: yes for a site
   the owner operates; the paper does not move again until D1, P1 to P3
   and G1 are deployed and proved with the drill computer, and G1 is
   what enforces it.
2. **Home pulls through the signed forward, or the guest pushes the
   bytes** (the 2026-12-03 recommendation)? Default: pull. It reuses the
   owner's publish path unchanged, needs no guest release and opens
   nothing that is not already open. The push remains the answer if the
   forward is ever closed.
3. **The stories held during the 20 hours: publish their heads now, or
   let each wait for its next revision?** A bulk publish puts a few
   hundred stories, up to 20 hours old, at the top of the front at once,
   and a publication is public and permanent. Default: no bulk publish;
   the lead counts the held stories (section 4) and reports the number;
   R1 is built only if the owner then asks for it.
4. **The threshold.** Default 45 minutes, replaced by the measured rule
   of 3.2; the owner is asked only if the measurement says 45 minutes
   would alarm falsely.
5. **Where the alert goes.** Mail is the only path that reaches a person
   today. Default: mail through the existing sweep. A phone push is a
   separate piece of work and is not assumed.
6. **Self-development and package work on a site** (rows 28, 47, 49).
   Default: stays closed and named; a computer whose owner uses
   self-development is not moved to a site, and G1's need table can say
   so when the owner wants it enforced.
7. **Account deletion for a computer on a site** (1.3, inferred).
   Default: the lead verifies it on the drill account and writes the
   problem record; until it is answered no account that may be deleted
   is placed on a site.

## As built: P1 and P2 (2026-12-07)

Built together in one change (`docs/changes/2026-12-07-publishing-from-a-site.md`).
Differences from the text above: the owner's publish and opinion routes, the
proposal and export reads and paper expansion were not moved to the route (P1's
bullet for them is not built; they still refuse a computer on a site), and the
route is read by a new function, `relayedComputerRoute`
(`internal/proxy/publish_relayed.go`), from the placement view with one
synchronous re-read when the view and the binding disagree. The guest's retry
statuses are as the change entry says: 503 and 502 retried, 422 for an answer
that arrived whole and is too large or invalid, 403 only for a caller or a
document that is not the caller's. Not proved on a site.

## As built: G1 (2026-12-07, lane move-preflight-work)

Built as designed, with three differences. The table lives in
`internal/siterelay/needs.go` (a new file; the allowlist's own file is other
stations'). The class is read by a `Mover.Class` function from home's registry
and the tier file, not from `MoveComputer.WarmnessClass`, because a site's start
reads that field and filling it would change what a site boots. An ordinary
computer is admitted (not refused for row 23 as the text of G1 reads) and its
receipt's `warnings` says what a computer on a site cannot do; only the platform
classes refuse. Not proved on staging.
