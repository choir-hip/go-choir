package placement

import "time"

// RouteLagBound is how long after a placement row changes a public proxy may
// still route by the old row (station P3, docs/design/multi-host-2026-12-02.md,
// section 4.1). The proxy reads the placements about once a second and trusts
// what it read for at most five seconds; a request that already holds a route
// is cut at the next read. The bound is the sum of both, rounded up.
//
// A writer that moves a computer (station M5) must write `moving`, wait this
// long, and only then stop the old copy. The fences of station P2 are the
// backstop for a proxy that is slower than this; they are not the mechanism.
const RouteLagBound = 8 * time.Second
