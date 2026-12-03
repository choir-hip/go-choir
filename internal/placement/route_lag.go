package placement

import "time"

// RouteLagBound is the mover's contract with the public proxy (station P3,
// docs/design/multi-host-2026-12-02.md, section 4.1):
//
//	write `moving`, wait RouteLagBound, then stop the old copy.
//
// Why 10 s. The proxy reads the placements every interval (1 s), a read may take
// up to its timeout (3 s), and it trusts what it read for maxAge (5 s) counted
// from the read's completion; a request that falls back to vmctl may use a route
// cache entry up to 2 s old. For a row written at t0:
//
//   - A read already under way at t0 can finish as late as t0+3 s and show the
//     old row; the next read starts 1 s later and shows the new one by
//     t0+3+1+3 = t0+7 s. From then on no new request is routed to the old copy.
//   - If reads keep failing, the old view stops being trusted at t0+3+5 =
//     t0+8 s, requests fall back to vmctl, and a cached route is at most 2 s
//     old: t0+10 s.
//
// So 3 + max(1+3, 5) + 2 = 10 s. The proxy package pins those four numbers in a
// test that fails if their sum passes this bound.
//
// What can still reach the old copy inside the window: new requests (dials),
// until the view flips. Requests and streams already attached are pinned to
// (computer, site, epoch) and are cut when the view flips (websocket close 1012
// `computer_moving`; event stream ends with a `choir.cut` event; others get a
// typed 503 before their headers, or are aborted after). A request whose bytes
// were already delivered to the old copy cannot be recalled.
//
// What the wait does not promise. The cut happens only when a read succeeds. If
// reads fail for the whole window, established streams stay attached to the old
// copy and new requests reach it until t0+10 s; after the stop they are simply
// closed. The wait therefore bounds the proxy's routing, it does not fence the
// old copy: the fences of station P2 (head compare-and-swap, escrow, gateway)
// are required for correctness, not merely a backstop.
const RouteLagBound = 10 * time.Second
