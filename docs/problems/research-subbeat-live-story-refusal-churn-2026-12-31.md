# Subbeat reports stall on read-only stories and packet errors

Standing: undecided | kind: happened | settled-by: pending live Paper replay

## Evidence
The supplied Paper trace for boot `0752987996ef` counted 9/15 runs ending
without a final Report and 18 `reduce_refused` events. Ten had signature
`d2c65ab` (existing story), five hit `address_resolver.go:237` (wrong
destination), and three failed claims/sources validation. There were also
17 syntax errors. Refusals can repeat within one run.

## Problem and belief
A readable historical publication can outlive its writable document.
The brief and full read fail to distinguish these identities, the two-second
lookup loses backend errors on reported 2.7–8 second reads, and merged reads
lack a survivor. The brief also omits the host address and packet structure.
Retries consume the 15-cell budget and occupy the 12 shared actor slots.

## Remaining error
Measure final Reports, refusal breakdown and slot occupancy on a later boot.
These counts alone cannot attribute every aborted round to a specific refusal.
