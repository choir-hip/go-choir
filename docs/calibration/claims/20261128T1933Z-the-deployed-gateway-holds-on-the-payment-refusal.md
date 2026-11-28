---
id: 20261128T1933Z-the-deployed-gateway-holds-on-the-payment-refusal
recorded: 2026-11-28T19:33Z
who: lead
kind: landing
p: 0.75
settle_by: 2026-11-29T04:00Z
evidence_source: scripts/land-queue --wait-staging hold-402 (exit code, CI, staging commit), then Node B's journal for the hour after the deploy: the count of gateway "jev call" lines with status=402
status: settled
settled: 2026-11-28T20:35Z
outcome: true
evidence: the lane was pushed as 39efe12cc on the first attempt, its CI passed, and the deploy receipt on Node B names it deployed at 2026-11-28T19:50:59Z; the owner added credit about 20:02Z, so the clause for that case applies: the hold line "refused payment (402, insufficient credits); held until" appeared four times (19:51, 19:52, 19:56, 20:00), four refused calls in the nine minutes before credit against about 130 in the ten minutes before the deploy, and 178 calls answered 200 after the 20:08 probe. The queue itself did not return (it waited on the proxy commit header, which a gateway-only deploy does not change; fixed in 4d9ba764c), so its exit code is not part of this evidence
brier: 0.0625
---
Lane `hold-402` lands on its first run, and in the first full hour after the deployed gateway starts, with the provider still refusing payment, the gateway makes fewer than 30 calls that are answered 402 (it made 663 to 916 an hour before). If credit is added before that hour ends, the claim is settled on the landing and on the hold's log line appearing at least once, or voided if no refusal happens at all. It fails if the production message is worded differently from the one matched, if the callers reach the provider by a path that does not pass this transport, or if the landing fails.
