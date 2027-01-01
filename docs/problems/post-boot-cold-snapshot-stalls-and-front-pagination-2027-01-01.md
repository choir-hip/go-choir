# Paper routing and Texture stall after boot

On Paper at 01968f1dd24b, 2027-01-01 06:16–06:31 UTC, the supplied pprof
dump showed openStoryFromSubbeatResearch holding routerGuardFor across
RegisterNewsroomStory → AcquireSharedSnapshot for over ten minutes.
event_layer.go lines 523 and 1618 waited behind it. Routing stalled for
14.5 minutes while loadSnapshot scanned 1.57 million rows in a roughly
60 GiB state.db. buildTextureFrame → worldMachineFrameContext waited on
the same cold load. Child lessons and inferred beats share this dependency.
Prominence reads the scope both to resolve mentions and to find and
validate prior forecasts.

Front traces show 81 calls in two runs (40.5 per run), with runs reaching
64 turns. The prompt and example demonstrate one six-item page. The traces
show one page per cell. Whether clearer guidance changes live behavior
remains unproved.

Failure list before implementation

- Story registration scans the scope on nested, missing or duplicate beats,
  accepts cyclic ancestry, or holds the router guard after the inbox commit.
- Optional enrichment waits on a slow scan or loses warm lessons, related
  stories, predictions or beat resolution.
- A missing or tombstoned source supplies mentions. Explicit entities,
  cited captures or omitted horizons trigger a full load. A cold revision
  loses supersession or bypasses settlement checks.
- Front spends one model turn per page or Beat receives Front-only guidance.
