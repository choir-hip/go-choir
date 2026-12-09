package types

// The two routes of the graph event identity design (docs/design/
// graph-event-identity-2026-12-09.md section 4): a computer exports the events
// it minted and its counted memberships to corpusd, and reads back what the
// host holds. Both are bound to the caller's own owner and computer.
const (
	GraphEventsPath     = "/internal/platform/graph-events"
	GraphEventsReadPath = "/internal/platform/graph-events/read"
)
