# A guest's capture reads were not bound to its own computer through the proxy (2026-12-09)

## Problem

A guest computer can reach corpusd through the proxy, and corpusd sees every
request the proxy relays as a host-internal caller. For the capture routes the
proxy let any bound guest's GET under `/internal/platform/captures/` through
without looking at the query. Two things followed.

1. `GET /internal/platform/captures/by-url` takes `owner`, `computer` and `url`
   from the query. Through the proxy corpusd did not bind them to the caller,
   so a bound guest could ask whether, and when, another owner's computer
   captured a URL, and learn the capture id.
2. `GET /internal/platform/captures/<capture id>` has no owner check and
   returned the capture's labels but never refused an owner-private one, so a
   private capture's text was readable by anyone who held its id (ids embed the
   owner id). The corpus list and text routes refuse a capture whose metadata
   holds the text `owner_private:`, a tombstoned one and a superseded one
   (`vecCaptureEligibleSQL`, `internal/platform/vector_worker.go:1122-1126`);
   the full-text route refuses an owner-private one. The earlier record
   [capture-read-serves-any-capture-id-to-any-guest-2026-11-24](capture-read-serves-any-capture-id-to-any-guest-2026-11-24.md)
   already named the by-id route; this record closes its "Remaining error" for
   owner-private captures and leaves the rest open (below).

## Evidence

Found by code reading during an unrelated investigation, at main
`8754cc096`. Never demonstrated live; nothing was sent to any computer.

- `internal/proxy/guest_authority.go:99-101`: a bound guest's GET under the
  captures prefix returned `nil`, with no query check; the object list just
  below (`/internal/platform/objects`) compares owner and computer with the
  binding.
- `internal/proxy/guest_reach.go:57`: the relayed request is marked internal.
  `internal/platform/authority.go:69` (`trustedInternalCaller`) then lets
  `requireInternalOrBoundGuest` pass whatever owner and computer the query
  names (`internal/platform/capture_search_http.go:92-122`, by-url).
- `internal/platform/captures.go:295-381` (`HandleCaptureRead`): no label
  check.
- No proxy test covered the route: `internal/proxy/capture_route_test.go:34-36`
  registers only the write, body and by-id routes on its corpusd mux.
- A guest that reaches corpusd directly is bound to its own owner and computer
  on by-url; only the proxy path was open.
- A read-only count on staging at 2026-12-09 15:28Z found 0 live captures
  with an owner-private label.

What could be learnt: whether and when another computer captured a URL, and
that capture's id (a public web page's existence, fetch time and id; not other
desk state, files or mail). Latent: the text of an owner-private capture by
id, if one existed.

Does anything stamp an owner-private label on a stored capture? Nothing in
production code. A capture record's metadata is built by
`internal/objectgraph/web_capture.go:116-160` (`BuildWebCaptureMetadata`),
which has no labels field, and the capture write path
(`internal/platform/captures.go:252`, `sourcegraph.WriteCaptures`) sets none.
`types.StampMetadataLabels` (`internal/types/labels.go:160`) has two production
callers, and neither writes a capture: `internal/agentcore/tools_evidence.go:133`
stamps an agent-evidence object and `internal/store/desk_objects.go:52` a desk
object. No `UPDATE og_objects` relabels a capture
(`internal/store/vocab_migrate_og.go:914` is the vocabulary migration). The
comments that speak of a capture "that became owner-private"
(`internal/platform/vector_store.go:17`, `capture_fulltext.go:425`) describe a
record relabelled by some future or manual writer. The run labels in
`internal/agentcore/run_labels.go:168` (`captureReadLabels`) label a run that
read a capture, not the stored capture. That is why the count is 0, and it
means the by-id refusal guards a feature that does not exist yet: this record
claims no exposure of private text, only that the route lacked the check the
other capture routes have.

## Belief

The by-url gap was real on the proxy path and is closed by one rule for the
whole captures prefix: a guest's GET naming `owner`, `computer`, `owner_id` or
`computer_id` (any value of any of them) names only its own. By-id and by-hash
reads, which name neither, are not restricted by this proxy rule; the by-id
private check below still applies. A by-url read naming neither
passes the proxy and corpusd answers 400.

The by-id read now answers 404, the answer for a missing id (same status,
same body, and the same single binding lookup), for an owner-private capture
unless the caller is host-internal or a guest of the capture's owner. "Private"
is the union of the parsed labels and the substring `owner_private:` in the
record's metadata, the test the corpus routes use, so a label the parser drops
still hides the capture; the union can also hide a capture whose title holds
that text, as the corpus routes do. Because corpusd cannot tell a guest the proxy relays from the host,
the proxy names the owner it bound in a header (`X-Choir-Bound-Owner`) that
corpusd reads only from a host-internal caller. `GET captures/bodies/<hash>` is
unchanged: the hash is returned only in the by-id response
(`internal/platform/captures.go:56`) and in the owner's own scoped list, so it
is not learnt anywhere else a guest can read; identical bytes share one blob
across owners, so a hash is not secret from someone who holds the bytes.

## Remaining error

- Not proved on staging; a deployed check is still owed.
- Shipping order: absence of `X-Choir-Bound-Owner` reads as the host, so a
  proxy older than corpusd fails open for the by-id private check. Both ship in
  one release on one host; the proxy must never be older than corpusd. A
  positive marker on the host's own calls is the alternative that would not
  depend on order.
- The guarantee depends on hostauth running in `enforce` (the
  `internalAuthMode` and `PROXY_OBJECT_GRAPH_INTERNAL_AUTH` settings,
  `nix/choir-home.nix:275` and `:1006`): under `off` or `observe` a loopback
  caller presenting only the marker is admitted as the host and carries no
  header.
- Left open: a tombstoned or superseded capture is still served by id. That
  concerns world captures, which any bound guest reads by design, and the
  owner's own private ones; another owner's private capture reads as not found
  whether or not it is tombstoned or superseded (open since the 2026-11-24 record; the scope is the owner's call,
  asked). `GET captures/by-url` also lists none of those filters, but answers
  only found, id and time for the caller's own scope.
- A guest feed request already makes a second vmctl lookup in the proxy
  (`scopeGuestFeedRequest`); that is older than this change and unchanged.
- Leases: a desk lease is requested inside one computer, with the owner taken
  from the run record (`internal/agentcore/leases.go:91-92`, `:223`), and the
  lease service compares owners (`internal/lease/lease.go:643`, `:657`, `:739`).
  No cross-owner lease is granted. The one thing not checked is a lease scope's
  capture ids (`internal/lease/lease.go:682`, `internal/agentcore/leases.go:188`):
  they are not compared with the owner, so a lease may name another owner's
  capture id and the agentcore gate would admit the read
  (`internal/agentcore/capture_read_gate.go`); corpusd now answers 404 for an
  owner-private one, which removes nothing intended.
- Callers outside Go were grepped by the orchestrator on `8754cc096`: only two
  proof scripts touch the prefix, and neither uses by-url or by-id.
- A header set by the proxy is the only carrier of the guest's owner; a new
  proxy path to the by-id read that forgets it would read as host-internal.
- Whether a computer acting for another owner than its vmctl binding exists was
  not found; such a caller would now be refused on by-url through the proxy.
- The read by body hash has no label check and relies on the hash being learnt
  only from the by-id read and the owner's own list; that matters only once
  something stamps private labels on a stored capture.
