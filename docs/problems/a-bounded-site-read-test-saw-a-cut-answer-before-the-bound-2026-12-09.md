# A bounded site-read test saw a cut answer before the bound (2026-12-09)

Standing: governing | kind: happened | settled-by: a mechanism shown in code or a reproduction, or no recurrence in the lane and main runs to 2026-12-23

## Problem

Lane run 48404888303, attempt 1 (lane k7-clips-reach, head 26c8e1768, which does not touch `internal/proxy`), failed `TestEveryReadOfAComputerOnASiteIsBounded` in race shard 7: `publish_from_site_test.go:866: a source snapshot import: err = read autoputer response: unexpected EOF, want the bound`. The same suite passed one commit earlier. It stopped a landing.

## Evidence

- The test sets `maxSiteFetchBytes` to 64 KiB. For each site read, a fake guest (`pubGuest.serve`, `publish_from_site_test.go:131-139`) answers an endless 200 body in 8 KiB writes until its request context ends. The test expects `errSiteResponseTooLarge`.
- The failing read is the one POST, `importComputerURLContent` (`platform_publish.go:766`). Its client reads through `decodeSiteJSON` (`publish_relayed.go:175`): `io.ReadAll(io.LimitReader(body, max+1))`. A body that ends before 64 KiB + 1 bytes returns `read autoputer response: unexpected EOF`. So the fake guest's answer ended early: its handler returned, or its connection was closed, before 64 KiB had been sent.
- Frequency: of the 120 most recent failed runs (since 2026-12-01), this is the only run whose log carries "want the bound". 300 local runs of the test under `-race`, on a tree at main 97eff65c5, all passed.

## Belief

There is no safety gap in production. The bound holds either way: the read stopped before the bound, not after, and a cut answer is typed as a transport error, which the guest's queue retries (502).

What ended the fake guest's answer early is not known. Its loop runs until `r.Context().Err() != nil`. For a POST whose body the handler never reads, I have not found from the net/http source what would cancel that context, or close the connection, before the client stops reading. It is probably a test artefact (the shared fake guest, a request from the previous iteration, a connection reused under -race), but that is not shown. Confidence that it is not a production defect: high. Confidence in any mechanism: low.

## Fix

None yet. The test is not weakened, because accepting a cut answer as the bound would hide a real truncation. Next step, if it recurs: log in the fake guest why the endless writer stopped (context error, write error, bytes written) and which connection carried it, so the next failure names its own cause.

## Remaining error

The mechanism. A real race between the size bound and a connection close in the forward path is not excluded. If one exists, it would also make a large real answer look cut rather than too large.
