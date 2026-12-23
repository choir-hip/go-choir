# Paper: corroboration workers convoy on the router guard

Date: 2026-12-23. Change:
[the entry](../changes/2026-12-23-paper-corroboration-worker-convoy.md).

**Problem.** Most corroboration searches the router wants are not dispatched.

**Evidence.** Lead reading of the live Paper VM on `8771f3882`, 2.25 h: 452 of
486 `search_1source` dispatch attempts deferred (`corroboration search workers
busy`), 27 corroborations finished on 4 workers, 27 of 27 found a source.

**Belief (from the code, not from traces of each deferral).**

1. A worker kept its slot while waiting for `routerGuard`, which an event flush
   holds across vectors, Jev and routing.
2. The router wrote a visibility check and a durable forecast for each search
   candidate before finding that no slot was free, and went on to the next for
   up to 45 s.
3. A failed event-view read at completion recorded the search as terminal and
   dropped the fetched captures.
4. The search read a capture's wire origin from the page lead; event
   membership read it from the search snippet, so the two could disagree on
   whether a capture is a second origin. The publish gate also read headings
   ahead of the lead, which hides an opening "AP -".

**Remaining error.** How much of the deferral rate the guard wait explains was
not measured: the new `corroboration_guard_wait_ms` and `corroboration_net_ms`
counters are there to measure it. 3 and 4 were found by reading; no live
instance of either was counted.
