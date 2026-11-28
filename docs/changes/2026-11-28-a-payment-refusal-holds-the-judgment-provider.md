---
date: 2026-11-28
title: A payment refusal holds the judgment provider
class: red
---
What: when the model provider answers a judgment call with 402 and its message says the account has insufficient credits, the gateway now opens its existing hold on that provider (`internal/gateway/jev.go`, the status switch in `call`; `upstream_hold.go`). While the hold lasts, every judgment call is answered at once from the hold without calling out. The hold is the short kind: one minute, doubling with each further refusal, fifteen minutes at most, and one success clears it. The gateway logs one line when a refusal opens or extends the hold. Two other 402s are told apart (added after review, with the provider's error page read): one that carries Retry-After, the provider's own wait-and-retry case, gets the same shared backoff as a rate answer; one whose message names the request (too large for the credit left) or says nothing we know is returned as before and holds nothing, so one computer's large request cannot close the provider for every computer.

Why: on 2026-11-28 the credits ran out at 14:23Z and the callers sent about 3,800 more calls in the next five hours, each refused in about 20 ms, at three times the normal hourly rate ([problem record](../problems/model-credits-ran-out-and-the-callers-do-not-back-off-2026-11-28.md)). The hold already covered a refused key, a 5xx and a timeout; a 402 matched no case. The contract keeps backing off after a provider's real refusal; this is that, not a limit on our own calls.

Proof: three tests in `internal/gateway/jev_payment_hold_test.go` (P1 to P6, on a fixed clock: the first hold is exactly one minute, twelve more refusals never pass fifteen, another computer's call is held too, a success resets it); the first version of the test was seen failing before the change, and P5 and P6 were seen failing with their rules broken on purpose; the whole `internal/gateway` suite passes. Not proved on staging until the deployed gateway is seen holding: the journal should show a few probes an hour in place of hundreds of refusals.

Replaced: a 402 returned to the caller with nothing remembered.

Undo: revert the commit. This does not add credit: that is the owner's act, and until it is done every judgment still fails, only without the calls.
