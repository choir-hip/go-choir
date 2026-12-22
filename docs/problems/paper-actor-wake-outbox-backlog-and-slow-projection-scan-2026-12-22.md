# Paper VM: actor_wake_outbox backlog and a projection scan that cannot finish

2026-12-22. Mission K23. Open; no fix yet.

**Problem.** The Paper VM's `actor_wake_outbox` holds 768,306 rows, and the
derived-keys pass `actor_wake_outbox.projected` scans them at about 3 rows/s.

**Evidence.** The lead's live trace readings on the Paper VM around 17:09Z.
768,306 rows at 3 rows/s is about 71 hours, longer than the time between
boots. The persistent disk read 87.9% at 17:10Z (warn 85%, fail 90%).

**Belief.** A pass that restarts at each boot and needs about 71 hours never
completes, and the table is one contributor to disk use.

**Remaining error.** Neither the table's share of the disk nor whether the pass
keeps a cursor across boots has been measured or read from code.
