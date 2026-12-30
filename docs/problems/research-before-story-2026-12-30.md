# Capture decides before Research can investigate (K27 live Research-first network)

Standing: undecided | kind: happened | settled-by: live Paper deploy proving Capture routes to subbeat Research desks and Texture opens/updates only after sourced Research recommendations

## Problem

On `origin/main` (`5c8c463eac`), `internal/agentcore/capture_router.go`
directly opens new Texture stories (`captureRouteOpen` → `openStoryFromRouter`)
and directly feeds existing story inboxes (`captureRouteFeed` →
`feedStoryFromRouter`) as soon as Law L9 corroboration (`>=2` origins) is
observed. Research never investigates before a story exists or changes, there
is no live host consumer applying `research:subbeat:<slug>` recommendations,
subbeat Research desks carry no persistent pastcast/nowcast/forecast across
rounds, and `ResolveAddress` / `commitRecordsRoute` forbid peer subbeat
Research desks from coordinating through the four-stroke protocol.

## Failure list (written before implementation)

1. **No open or feed before Research:** Neither a new corroborated event nor a
   material delta may open a Texture document or advance an existing story's
   inbox directly from Capture Router. Both must commit a typed
   `ResearchSubbeatAssignment` to `research:subbeat:<slug>` (falling back to
   `research:subbeat:offbeats`), minting an `inbox_record` wake, and deferring
   cleanly if that subbeat desk already has an open host round.
2. **Verified host decision application only:** Only a committed, sourced final
   `Report` from `research:subbeat:<slug>` to its scoped `research-host:<slug>`
   carrying a valid `ResearchSubbeatRecommendation` matched to the exact host
   assignment may trigger a Texture open (`action: "new"`), update
   (`action: "existing"` to a verified existing story in the same scope), or
   terminal hold (`action: "hold"`). Replay is idempotent; mismatched,
   non-final, or invalid-target reports never mutate Texture.
3. **Persistent subbeat pastcast / nowcast / forecast:** A subbeat Research
   desk's latest `WorldState` (`pastcast`, `nowcast`, `forecast`) and recent
   completed decisions must survive inbox cursor advancement and be surfaced in
   its opening brief on subsequent wakes.
4. **Cross-subbeat four-stroke coordination without privilege widening:**
   `research:subbeat:<A>` may send a forecast-bearing four-stroke `Cast` to
   peer `research:subbeat:<B>` (`B != A`) and receive a sourced `ReportPacket`
   back, waking the peer with the question in its opening brief, while
   remaining strictly unable to address `texture:*`, `management:*`,
   `research:<doc>`, itself, or another subbeat's `research-host:<B>`.
5. **No silent regression of auto-publish admission or legacy story research:**
   Stories opened from verified subbeat Research recommendations resolve their
   verified capture sources for auto-publish admission; legacy `research:<doc>`
   story research remains intact.
