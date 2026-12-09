# A guest's capture reads were not bound to its own computer through the proxy (2026-12-09)

## Problem

A guest computer reaches corpusd through the proxy, and corpusd sees every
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
   owner id). The list, text and full-text routes already refuse such captures.

## Evidence

Found by code reading during an unrelated investigation, at main
`8754cc096`. Never demonstrated live; nothing was sent to any computer.

- `internal/proxy/guest_authority.go:99-101`: a bound guest's GET under the
  captures prefix returned `nil`, with no query check; the object list just
  below (`/internal/platform/objects`) compares owner and computer with the
  binding.
- `internal/proxy/guest_reach.go:57`: the relayed request is marked internal.
  `internal/platform/authority.go:81-83` (`trustedInternalCaller`) then lets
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
which has no labels field; the capture write path
(`internal/platform/captures.go:252`, `sourcegraph.WriteCaptures`) sets none;
`types.StampMetadataLabels` (`internal/types/labels.go:160`) is called only
from tests; no `UPDATE og_objects` relabels a capture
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
reads, which name neither, stay shared by design. A by-url read naming neither
passes the proxy and corpusd answers 400.

The by-id read now answers 404, the answer for a missing id, for an
owner-private capture unless the caller is host-internal or a guest of the
capture's owner. Because corpusd cannot tell a relayed guest from the host,
the proxy names the owner it bound in a header (`X-Choir-Bound-Owner`) that
corpusd reads only from a host-internal caller. `GET captures/bodies/<hash>` is
unchanged: the hash is returned only in the by-id response
(`internal/platform/captures.go:56`) and in the owner's own scoped list, so it
is not learnt anywhere else a guest can read; identical bytes share one blob
across owners, so a hash is not secret from someone who holds the bytes.

## Remaining error

- Not proved on staging; the proxy and corpusd changes ship together and a
  deployed check is still owed.
- Callers outside Go were grepped by the orchestrator on `8754cc096`: only two
  proof scripts touch the prefix, and neither uses by-url or by-id.
- A header set by the proxy is the only carrier of the guest's owner; a new
  proxy path to the by-id read that forgets it would read as host-internal.
- Whether a computer acting for another owner than its vmctl binding exists was
  not found; such a caller would now be refused on by-url through the proxy.
- The read by body hash has no label check and relies on the hash being learnt
  only from the by-id read and the owner's own list; that matters only once
  something stamps private labels on a stored capture.
