# The tape's append receipts are two thirds of the control database (2026-12-06)

Standing: governing | kind: happened | settled-by: a decision on whether the paper's tape receipts are kept whole, compacted or moved, with the growth read again a month on

## Problem

One table in home's control database, `computer_event_append_receipts`, is
29 GiB of the database's 32 GiB (20 GiB of rows, 9.5 GiB of indexes). It was
seen when the state-move rehearsal listed the largest tables, and was not
explained at the time.

## Evidence

Read on Node B on 2026-12-06, read-only:

- The table has one row for each event appended to a computer's tape:
  computer, idempotency key, sequence, kind, digests and the head receipt as
  JSON. About 16.4 million rows by the planner's estimate; about 1.2 kB of
  row and 0.6 kB of index each.
- One computer holds 16,309,377 of them (its sequence runs to the same
  number). The next holds 767,206, then 207,980 and 126,013; the rest are
  under 50,000 each. The first is taken to be the paper; the identity was
  not read.
- 162,088 rows were written in the last day and 1,386,966 in the last
  seven: about 200,000 a day, which at 1.8 kB is about 0.35 GiB a day, or
  10 GiB a month, nearly all from the one computer.
- `pg_amcheck` of the table on a copy was clean in the same rehearsal.

## Belief

Nothing is broken: this is the tape's index doing what it was built to do,
and the paper appends far more than any other computer. The cost is real
all the same. The table sets the size of every database backup, of every
shipped snapshot increment's database part and of the two-host byte model
in the planned switch, and at 10 GiB a month it is the main term in home's
database growth.

## Remaining error

Whether each row must keep the whole head receipt as JSON, whether old
`projection_batch_recorded` rows (the kind the partial index leaves out)
are most of the count, and what reads rows older than the last checkpoint,
were not looked at. No change is proposed until those are read.
