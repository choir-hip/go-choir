# Cold capture lag leaves new stories off Front

Standing: built | kind: happened | settled-by: live Paper publication and Front health after boot

On Paper at `89a6b77d2b9e`, the supplied Jan 1 traces show four versions
published in three minutes without a 502 after 09:32Z. The revision API
returned null prominence and scores.json lacked prominence for
`pub-6343806d` v2–4 and `pub-23680ce9` v2 despite four declared horizons.
The golf-course story v4 declared .9, .8, .6 and .4 at 1, 24, 168 and
720 hours (operator estimate 0.70). Front reported `publish_stale`.

## Cluster and belief

Cold snapshot waits affected citation lookup, publish-time scoring and now
capture ingestion. Point reads fixed the first two waits. IngestCapturesBatch
still waits for a snapshot, and the 64-job queue dropped 33 jobs in 16 minutes.
Point reads cannot recover mentions for absent rows. With no explicit entities
the writer then skips the forecast. Independently, programInputs ignores the
verified manifest until the ten-minute scorer supplies a revision match.
These two dependencies on asynchronous work can leave fresh stories unranked.

## Failure list

1. A missing capture suppresses declared forecasts or yields different warm
   and cold scores despite named entities in the revision.
2. Derived mentions displace explicit entities or recorded capture mentions.
3. A private forecast loses labels or becomes publicly scoreable.
4. A revision without declarations emits forecasts.
5. Front misses an immediate manifest score, accepts an invalid score, reuses
   a different version's score or loses the missing-score sentinel.

Remaining error includes ingestion drops, text without recognizable names
and editorial selection. Confirm recovery against new live manifests and
the health gate. Existing versions are immutable.
