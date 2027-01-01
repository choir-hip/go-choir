# Cold Paper publishes time out reading revision prominence

Standing: built | kind: happened | settled-by: live Paper cold-boot publish proof

On Paper at `894707c8fb03`, Texture authored revisions
`491c52e4-7840-5d2c-91a5-43c16dd33a65` and
`46b2e40a-aeaf-55dc-b616-ad22d6cb111d` within six minutes of boot.
The supplied proxy traces show all three attempts timing out on
`GET /api/texture/revisions/<revID>` with `platform publish fetch revision:
call autoputer: ... context deadline exceeded`. The guest received HTTP 502
from `/internal/platform/texture/publications` with `failed to load private texture revision`.

The handler waits for StoryRevisionProminenceScore to acquire the entire
world-machine snapshot. The reported cold scan of the 60 GiB database takes
about 15 minutes. Bound that wait and look up forecast and settlement IDs
for the requested revision while the scan continues.

## Failure list before implementation

- A blocked scan holds the GET past one second or drops declared prominence.
- Cold reads scan the scope, miss canonical or custom horizons, lose a
  settlement, or mistake an explicit 0.5 for a default.
- A private, sealed, synthetic or earlier forecast contributes to the reply.
- Missing revision metadata prevents canonical lookups or cancellation is lost.

A cold read cannot observe source arrivals or calibration from other
revisions. Live recovery awaits the first ten minutes after a deployed boot.
