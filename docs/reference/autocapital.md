# Autocapital, station C1: the shadow meter and shadow attribution

What exists (2026-12-20, branch `t3/autocapital-shadow-attribution`, not deployed): a measurement stage of K20
([goal file](../definitions/choir-autocapital-compute-source-credits-2026-12-20.md), [design](../design/autocapital-compute-credits-and-source-matching-2026-12-20.md) section 10.1).
**There is no credit, ledger, account, balance, allowance, contributor, claim, payout or currency field, and no
decision reads the shadow table.** Read this before touching any of it; update it in the same change.

## The meter (`internal/shadowmeter`)

- `Event`: kind (`gateway_tokens` or `podcast_transcript_seconds`), time, an idempotency id, and identifiers and
  counts: `Subject` (computer id or episode id), `Provider`, `Model`, `Engine`, `Worker`, `InputTokens` (the whole
  prompt; cached is a subset), `OutputTokens`, `CachedTokens`, `AudioSeconds`, `FileSeconds`. Every string is cleaned
  to `[A-Za-z0-9._:/+=@-]` and 128 bytes (`Sanitized`); there is no field for a prompt, an answer, a transcript, a URL or a secret.
- `Spool`: `Emit` never blocks, returns nothing and cannot panic its caller. Buffer 4096, pending bound 16384, flush
  every 2 s in batches of 256, a write times out at 10 s. A full buffer or a failing store drops (oldest first beyond
  the bound) and counts; a store not yet open holds events. The gateway logs `shadow meter: emitted= written= dropped= failed_writes=` hourly while counters move.
  These sizes are starting values, not learned limits; they bound only the meter's own memory and never a call.
- `PGStore`: table `autocapital_shadow_meter` in the control database (`CHOIR_PG_CONTROL_DSN`, the database the
  gateway already opens for the placement fence). `EnsureSchema` is idempotent and runs no DDL at steady state.
  `WriteBatch` is `ON CONFLICT (event_id) DO NOTHING`. A test fails if a column name suggests money, balance, account or credit.

## The hooks

| Hook | Where | Emits |
| --- | --- | --- |
| Gateway model call | `Handler.meterServed`, beside both `h.calls.Served` calls in `internal/gateway/handlers.go` (`shadow_meter.go`) | provider that served, model, input/output/cached tokens, computer id; only for a served call |
| Podcast transcript | `Client.PutTranscript` in `internal/podcastworker/client.go` (`shadow_meter.go`), after a successful store | episode id, engine, worker (WorkerID, else hostname), audio and file seconds |

A worker has no database, so its default sink writes one journal line, `autocapital-shadow: {json}`
(`shadowmeter.LogSink`); the report reads those lines back with `--journal`. The gateway is in
`nix/guest-security-surfaces.txt` (`host:internal/gateway/`), so a change there needs the security trailers.

## Attribution (`internal/worldmachine/attribution.go`)

`Attribute(snapshot, window, inputs, params)` is a pure function of the K9 hypergraph: stories are `wm:texture_rev:`
events created in `[Start, End)`; their corroborating citations (L9's rule) are weighted 1.0 for a transclusion and
0.5 otherwise; `UnderlyingOutlets` resolves each target to external outlets (a cited Choir story expands, Choir is never credited);
near-duplicate sources of one story collapse to the **earliest capture's** publisher; a story resting on one
provider is multiplied by `Kappa` (0.5); attention counts only from 5 or more listeners and is damped by `ln(1+A/3600)`;
reputation is clamped to [0.5, 1.5] and defaults to 1.0. Starting values are guesses, `DefaultAttributionParams`.
Output: shares, `Concentration` (providers, Gini, top 1/5/20), diagnostics, and a digest binding window, params and result.
Golden file: `internal/worldmachine/testdata/attribution_golden.json` (rewrite with `-update-attribution-golden` and read the diff).

## The report (`cmd/autocapital-shadow-report`)

Read-only. On staging, after deploy:

```sh
# the paper's world-machine snapshot (owner-authenticated, computer-bound; 413 above 16 MiB)
curl -sS -H "Authorization: Bearer $(cat ~/key)" -H "X-Choir-Computer: <paper-computer-id>" \
  https://choir.news/api/worldmachine/replay > replay.json
# the gateway journal for the same window (Node B)
ssh node-b 'journalctl -u gateway --since "2026-12-14 00:00" --until "2026-12-21 00:00" -o cat' > gateway.log
# build on the Mac (not deployed by flake.nix), then run; the control database DSN comes from the environment
go build -o autocapital-shadow-report ./cmd/autocapital-shadow-report
CHOIR_PG_CONTROL_DSN=... ./autocapital-shadow-report --snapshot replay.json \
  --from 2026-12-14T00:00:00Z --to 2026-12-21T00:00:00Z \
  --gateway-log gateway.log --journal podcast-worker.log --tolerance 0.01
```

It prints the top-20 list, Gini, top-1/5/20 shares, how many citation sets held near-duplicate or mirrored sources and
how earliest capture resolved them, a kappa and origin-rule sensitivity table, shadow totals and podcast seconds, and the
reconciliation (exit 3 on a mismatch). The shadow table holds only events since the deploy: for a window that starts before it,
the reconciliation will name the gap; use a window that begins after the first shadow row.

## The reference measurement (`scripts/measure-autocapital-ref`)

`run` measures one reference STT job (tstt, one thread, `--chunk --json`) and one reference TTS command on one host:
CPU seconds and wall seconds per audio-second, peak memory, a host fingerprint, and output hashes; `compare a.json b.json ...`
reports cross-host bit-identity and word error rate. The same input files must be used on every host. The repository
pins no server-side TTS engine yet (K17 station S2), so the TTS engine is a command the owner names, recorded as a label.
Nothing has been measured; the real-time factor, the divergence and the share distribution are still unknown ([N]).
