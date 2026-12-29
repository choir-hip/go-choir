# Paper reports degraded on a healthy expanded volume

At 21:00 UTC on December 27 the public telemetry route reported degraded with a fresh guest reading and a 1.4-minute front. The guest reported ready, 105665146880 of 134951424000 bytes used, warning true and critical false. The live health script passed at 78.3 percent. The fixed seven GiB warning is appropriate only for the original eight GiB allocation. Check expanded volumes against the existing 85 percent operational warning and keep critical checks independent.

Publication cadence is a separate question. No restart coincided with the gap. A recount of completed searches in the retained guest console corrected the original 89-search figure. The three intervals below answer different questions. Times are UTC on December 27.

- From the publication at 20:30:03 through the next at 20:49:01, 17 searches finished. Twelve fetched nothing, three fetched one capture and two fetched two. Four stories opened in the final five minutes.
- Strictly between the openings at 20:28:07 and 20:44:59, seven searches finished. Five returned nothing. One single capture joined tentatively and another preceded the next opening.
- The wider cluster from 20:25:32 to 20:52:19 contained 89 searches. Of the twenty with two captures, nine events opened, five parked with one counted origin and six had no later observed action. Absence of a logged action does not establish why a match failed.

Source polls preceded the one-minute event flushes. Nineteen flushes corresponded to nineteen routing passes in the wider cluster. The recovery sweep is separate. In 212 of 304 samples the recovery page reported no progress. Inspect the cursor and unsettled records before attributing any delay to the sweep. Per-capture membership probabilities were unavailable. Preserve the independent sourcing requirement.

## December 29, 22:11 UTC — current warning is real

The guest health reading on be11389edeeb reported 116,507,176,960 bytes
used of 134,951,424,000, or 86.33%. The live Paper health check also
reported the 85% warning. The volume had 17.18 GiB available and only
4.61 GiB of headroom to the 90% intervention threshold. Compared with
December 27 at 21:00 UTC, usage rose by 10.10 GiB on the same capacity.
These are two point readings. They cannot establish a steady growth rate,
a cause, or a deadline.

Measure guest bytes separately from SQLite reusable pages, host snapshots
and archive occupancy. Record a sealed table and index breakdown before
attributing the increase. Require a deployed reduction, preserved historical
reads, recovery parity and follow-up measurements through normal ingestion
before closing K23. The offline recovery candidate has no such receipt.
