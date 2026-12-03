# The epoch fence added fields to the head receipt and computers could not boot

Standing: governing | kind: happened | settled-by: the hotfix's deployed proof (the three computers boot and append)

## Problem

On 2026-12-03 the epoch fence (ff7412d4e) reached staging with the deploy
floor change (4e5c4f625), about 15:24 UTC. It made corpusd add two fields,
`placement_epoch` and `site`, to every EventHeadReceipt. A guest verifies a
head receipt with an exact field count (twelve) when it appends and again for
every receipt when it replays its tape at boot. So the first append each
computer made after the deploy returned a receipt the computer refused, and
that receipt is on its tape.

## Evidence

- The deploy's own health check of the paper's computer timed out; the deploy
  job failed after the switch (main run 47134944583), and the switch was not
  rolled back.
- vmctl: thirteen `recovery refusal recorded ... replay receipt sequence N:
  receipt: kind field count mismatch` in the first minutes, none in the six
  hours before.
- The control database: exactly three receipts carry the two fields, one per
  computer (sequences 757013, 15812832 and 197402), at 15:24:08, 15:24:22 and
  15:29:51 UTC. No computer appended after its own.
- `internal/computerevent/event_receipt.go` required exactly twelve fields;
  `internal/platform/computer_events.go` added two when a placement row
  existed.

## Why it was not caught

Belief, not yet checked line by line: the fence's tests asserted that the
receipt CARRIED the two fields and never ran the guest's verifier over a
receipt signed under a placement; the fixtures that do run a guest have no
placement row, where nothing was added. Two review seats over four rounds
read the fence for the stale-epoch refusal and did not ask what verifies the
receipt. The lead wrote the review prompts and did not ask it either.

## Fix

corpusd stops writing the two fields. Verifiers accept the twelve, or the
twelve plus exactly those two, so the three signed receipts stay untouched.
The field set is one list with the rule beside it: it is fixed, and a new
fact about an append goes in a new receipt kind or beside the receipt.

## Remaining error

- Not proved until the hotfix is deployed and the three computers boot.
- A guest release older than the hotfix can never read those three tapes, so
  a rollback of a guest below it strands them.
- What else in a host change is verified strictly by guests already in the
  field is not listed anywhere; a host change that alters a signed or hashed
  structure needs a test that runs the oldest live guest verifier over it.
- The deploy's automatic rollback did not fire although a protected
  computer's health check failed. Not yet investigated.

## 2026-12-03 16:10 UTC: restored

The hotfix deployed at 16:04 UTC (staging 7b7b37792). The three computers
append again and the paper answers its health check; no refusal since. The
computers could not append for about 41 minutes (15:24 to 16:05 UTC). A
test that runs the guest's own verifiers over what the host returns, with a
placement row, at epochs 1, 2 and 3, now exists on the mover's stack
(lane mh-stack-b) and reproduces the incident without the fix.
