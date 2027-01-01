# Texture publish waits on the whole World Machine

Standing: governing | kind: happened | settled-by: cold-cache citation tests and post-deploy Paper traces

## Failure list

- A new partial index in objectIndexes runs synchronously at open, scanning the Paper header table before the listener starts. Use existing online key validation instead.
- Unvalidated or stale keys must never supply partial provenance. Malformed metadata and tombstones must not qualify. A backing for a different source must not redirect a capture.

- An own-host story consumes the 20-second capture deadline. Later external captures fail immediately.
- Cold revision emission waits for unrelated WM records. A failed load drops support, transclusion and prediction citations.
- A shortcut that trusts URLs or edges could count self or private stories, lose wire origins, or miss provenance after edge retirement.

## Evidence and belief

The supplied Paper traces on 1ad5a084eee6 (2027-01-01 04:14–04:22 UTC)
show an unresolved story followed by capture deadline errors and Texture cells
taking 61,738 and 70,392 ms. Both paths synchronously acquire a scope snapshot.
We expect scoped revision discovery and canonical provenance reads to remove
that dependency. Remaining error includes capture RPC time, the size of the
revision set and the reachable citation graph. Live timings remain unproved.
