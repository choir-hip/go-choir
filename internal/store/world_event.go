package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/outlet"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// The event layer's V1 (docs/reports/event-layer-at-ingestion-design-
// 2026-10-16.md). A world event is a real-world occurrence the computer's
// captures report; a membership is Jev's judgment that one capture reports
// one event. Both are immutable objects on the computer, written once: an
// event's identity is its opening capture, a membership's is its capture,
// so a retried resolution writes nothing new. What an event currently
// holds (outlets, members, corroboration) is a projection rebuilt from the
// memberships, never stored as authority. Events are named
// choir.world_event because choir.event is the runtime's event log.
const (
	ogKindWorldEvent      = objectgraph.ObjectKind("choir.world_event")
	ogKindEventMembership = objectgraph.ObjectKind("choir.event_membership")
)

// WorldEvent is one real-world occurrence.
type WorldEvent struct {
	OwnerID      string    `json:"owner_id"`
	ComputerID   string    `json:"computer_id"`
	EventID      string    `json:"event_id"`
	Headline     string    `json:"headline"`
	OpenedBy     string    `json:"opened_by"` // the capture that minted it
	OpenedOutlet string    `json:"opened_outlet,omitempty"`
	FirstSeen    time.Time `json:"first_seen"`
	// Follows is the earlier event this one is a later development of
	// (owner ruling 2026-10-20: one event is one incident; a later
	// development is a new event linked to the earlier one). It is
	// evidence for the reader: it never lends outlets or corroboration in
	// either direction. Optional and additive; older readers ignore it.
	Follows string `json:"follows,omitempty"`
	// MatchedStoryDoc is the held story Jev judged to report this event's
	// incident already, when the event was minted. The router re-verifies it
	// before acting. Optional and additive.
	MatchedStoryDoc string `json:"matched_story_doc,omitempty"`
}

// EventMembership is Jev's judgment that a capture reports an event. A
// tentative member matched with less than the join confidence: it is shown
// with the event but never counts toward its outlets.
type EventMembership struct {
	OwnerID    string  `json:"owner_id"`
	ComputerID string  `json:"computer_id"`
	CaptureID  string  `json:"capture_id"`
	EventID    string  `json:"event_id"`
	Opened     bool    `json:"opened,omitempty"` // this capture minted the event
	Tentative  bool    `json:"tentative,omitempty"`
	P          float64 `json:"p"`
	// Outlet is the publisher's key (internal/outlet); Origin, when set,
	// is the wire service the capture carries ("wire:reuters"), which
	// counts once however many outlets carry it.
	Outlet     string    `json:"outlet,omitempty"`
	Origin     string    `json:"origin,omitempty"`
	URL        string    `json:"url,omitempty"`
	Title      string    `json:"title,omitempty"`
	SourceID   string    `json:"source_id,omitempty"`
	CapturedAt time.Time `json:"captured_at"`
	// ArrivalRecordID is the capture arrival record that committed this
	// capture (a source schedule's poll). Optional and additive: empty for a
	// research read or an unmapped neighbour capture adopted by a join.
	ArrivalRecordID string `json:"arrival_record_id,omitempty"`
	// Research marks a capture a research desk read (choir.Read) or polled,
	// not one a source schedule captured; SourceDocID names the story that
	// research served when known. Optional and additive.
	Research    bool   `json:"research,omitempty"`
	SourceDocID string `json:"source_doc_id,omitempty"`
	// MatchedStoryDoc is the held story Jev judged this capture's incident to
	// be already, so an event this capture joins keeps the match. Optional and
	// additive.
	MatchedStoryDoc string `json:"matched_story_doc,omitempty"`
	// NoStoryProbability is Jev's probability for the held-story choice
	// "none". Nil means no such forecast was observed.
	NoStoryProbability *float64 `json:"no_story_probability,omitempty"`
	// SearchLineageID stamps a capture discovered by the Capture Router's
	// single-source host corroboration search. SearchDiscovered separates it
	// from natural corroboration in learning outcomes; any membership holding
	// a lineage can never trigger another corroboration search (loop-proof
	// across merges and splits).
	SearchLineageID  string    `json:"search_lineage_id,omitempty"`
	SearchDiscovered bool      `json:"search_discovered,omitempty"`
	Model            string    `json:"model,omitempty"`
	InputTokens      int       `json:"input_tokens,omitempty"`
	CostUSD          float64   `json:"cost_usd,omitempty"`
	ResolvedAt       time.Time `json:"resolved_at"`
}

func worldEventKey(computerID, eventID string) string {
	return strings.TrimSpace(computerID) + "\x00" + strings.TrimSpace(eventID)
}

// PutWorldEvent writes an event once. created is false when it exists; the
// stored event is returned either way.
func (s *Store) PutWorldEvent(ctx context.Context, ev WorldEvent) (WorldEvent, bool, error) {
	if s.og == nil {
		return WorldEvent{}, false, fmt.Errorf("store: object graph not initialized")
	}
	ev.OwnerID, ev.ComputerID, ev.EventID = strings.TrimSpace(ev.OwnerID), strings.TrimSpace(ev.ComputerID), strings.TrimSpace(ev.EventID)
	if ev.OwnerID == "" || ev.ComputerID == "" || ev.EventID == "" {
		return WorldEvent{}, false, fmt.Errorf("world event: owner_id, computer_id and event_id are required")
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return WorldEvent{}, false, err
	}
	obj, created, err := s.og.CreateObjectIfAbsent(ctx, objectgraph.CreateObjectRequest{
		Kind: ogKindWorldEvent, OwnerID: ev.OwnerID, ComputerID: ev.ComputerID,
		IdentityKey: worldEventKey(ev.ComputerID, ev.EventID), Body: body,
		Metadata: map[string]any{"event_id": ev.EventID, "computer_id": ev.ComputerID},
		Now:      ev.FirstSeen,
	})
	if err != nil {
		return WorldEvent{}, false, fmt.Errorf("world event: %w", err)
	}
	if !created {
		var stored WorldEvent
		if err := ogDecode(obj, &stored); err != nil {
			return WorldEvent{}, false, err
		}
		return stored, false, nil
	}
	return ev, true, nil
}

// PutEventMembership writes a capture's membership once. created is false
// when the capture already has one; the stored membership is returned.
func (s *Store) PutEventMembership(ctx context.Context, m EventMembership) (EventMembership, bool, error) {
	if s.og == nil {
		return EventMembership{}, false, fmt.Errorf("store: object graph not initialized")
	}
	m.OwnerID, m.ComputerID, m.CaptureID, m.EventID = strings.TrimSpace(m.OwnerID), strings.TrimSpace(m.ComputerID), strings.TrimSpace(m.CaptureID), strings.TrimSpace(m.EventID)
	if m.OwnerID == "" || m.ComputerID == "" || m.CaptureID == "" || m.EventID == "" {
		return EventMembership{}, false, fmt.Errorf("event membership: owner_id, computer_id, capture_id and event_id are required")
	}
	if m.ResolvedAt.IsZero() {
		m.ResolvedAt = time.Now().UTC()
	}
	body, err := json.Marshal(m)
	if err != nil {
		return EventMembership{}, false, err
	}
	obj, created, err := s.og.CreateObjectIfAbsent(ctx, objectgraph.CreateObjectRequest{
		Kind: ogKindEventMembership, OwnerID: m.OwnerID, ComputerID: m.ComputerID,
		IdentityKey: worldEventKey(m.ComputerID, m.CaptureID), Body: body,
		Metadata: map[string]any{"capture_id": m.CaptureID, "event_id": m.EventID, "computer_id": m.ComputerID},
		Now:      m.ResolvedAt,
	})
	if err != nil {
		return EventMembership{}, false, fmt.Errorf("event membership: %w", err)
	}
	if !created {
		var stored EventMembership
		if err := ogDecode(obj, &stored); err != nil {
			return EventMembership{}, false, err
		}
		return stored, false, nil
	}
	return m, true, nil
}

// EventMembershipOf returns a capture's membership. PutEventMembership has
// always keyed each membership worldEventKey(computer, capture), so the read
// is a primary-key get instead of scanning every event membership's
// $.capture_id metadata (an O(N) JSON scan that held the router guard for
// minutes on the paper's state.db).
func (s *Store) EventMembershipOf(ctx context.Context, ownerID, computerID, captureID string) (EventMembership, bool, error) {
	ownerID, computerID, captureID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(captureID)
	if ownerID == "" || computerID == "" || captureID == "" {
		return EventMembership{}, false, nil
	}
	// The key already names the computer, and the membership was created
	// with that key unscoped, so the get passes no lifecycle scope.
	obj, err := s.ogGetByIdentityKey(ctx, ogKindEventMembership, ownerID, "", worldEventKey(computerID, captureID))
	if errors.Is(err, objectgraph.ErrNotFound) {
		return EventMembership{}, false, nil
	}
	if err != nil {
		return EventMembership{}, false, err
	}
	if obj.Tombstone {
		return EventMembership{}, false, nil
	}
	var m EventMembership
	if err := ogDecode(obj, &m); err != nil {
		return EventMembership{}, false, err
	}
	if m.OwnerID != ownerID || m.ComputerID != computerID {
		return EventMembership{}, false, nil
	}
	return m, true, nil
}

// RecentWorldEvents returns the computer's newest limit events, oldest
// first.
func (s *Store) RecentWorldEvents(ctx context.Context, ownerID, computerID string, limit int) ([]WorldEvent, error) {
	var out []WorldEvent
	err := s.listRecentOwned(ctx, ogKindWorldEvent, ownerID, computerID, limit, func(obj objectgraph.Object) error {
		var ev WorldEvent
		if err := ogDecode(obj, &ev); err != nil {
			return err
		}
		if ev.OwnerID == strings.TrimSpace(ownerID) && ev.ComputerID == strings.TrimSpace(computerID) {
			out = append(out, ev)
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].FirstSeen.Before(out[j].FirstSeen) })
	return out, err
}

// RecentEventMemberships returns the computer's newest limit memberships,
// oldest first.
func (s *Store) RecentEventMemberships(ctx context.Context, ownerID, computerID string, limit int) ([]EventMembership, error) {
	var out []EventMembership
	err := s.listRecentOwned(ctx, ogKindEventMembership, ownerID, computerID, limit, func(obj objectgraph.Object) error {
		var m EventMembership
		if err := ogDecode(obj, &m); err != nil {
			return err
		}
		if m.OwnerID == strings.TrimSpace(ownerID) && m.ComputerID == strings.TrimSpace(computerID) {
			out = append(out, m)
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].ResolvedAt.Before(out[j].ResolvedAt) })
	return out, err
}

func (s *Store) listRecentOwned(ctx context.Context, kind objectgraph.ObjectKind, ownerID, computerID string, limit int, each func(objectgraph.Object) error) error {
	if s.og == nil {
		return fmt.Errorf("store: object graph not initialized")
	}
	if limit <= 0 {
		limit = 500
	}
	objs, err := s.ogListObjectsRead(ctx, objectgraph.ListFilter{Kind: kind, OwnerID: strings.TrimSpace(ownerID), ComputerID: strings.TrimSpace(computerID), Limit: limit})
	if err != nil {
		return err
	}
	for _, obj := range objs {
		if err := each(obj); err != nil {
			return err
		}
	}
	return nil
}

// StrictPublisherKey resolves the independent external publisher key for a
// capture strictly through outlet.PublisherKey, rejecting choir-owned hosts,
// aggregators, shorteners, proxies and platforms (Law L9). It mirrors
// agentcore's wmCapturePublisherKey.
func StrictPublisherKey(rawURL, fallbackOutlet string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL != "" {
		if worldmachine.IsChoirOwnedHost(rawURL) {
			return ""
		}
		key, _ := outlet.PublisherKey(rawURL)
		if key == "" || worldmachine.IsChoirOwnedHost(key) {
			return ""
		}
		return key
	}
	fallback := strings.TrimSpace(fallbackOutlet)
	if fallback == "" {
		return ""
	}
	candidate := fallback
	if !strings.Contains(candidate, "://") {
		candidate = "https://" + candidate
	}
	if worldmachine.IsChoirOwnedHost(candidate) {
		return ""
	}
	key, _ := outlet.PublisherKey(candidate)
	if key == "" || worldmachine.IsChoirOwnedHost(key) {
		return ""
	}
	return key
}

// CountedOrigin is what a membership adds to its event's corroboration:
// its wire origin, else its strict publisher key, and nothing for a tentative
// member or a capture naming no independent publisher (a choir-owned host,
// aggregator, shortener, proxy or platform). Corroboration is at least two
// distinct counted origins. The event index and corpus search both count by it.
func (m EventMembership) CountedOrigin() string {
	if m.Tentative {
		return ""
	}
	publisher := StrictPublisherKey(m.URL, m.Outlet)
	if publisher == "" {
		return ""
	}
	if o := strings.TrimSpace(m.Origin); o != "" {
		return o
	}
	return publisher
}

// EventMinOrigins is how many distinct counted origins corroborate an event.
const EventMinOrigins = 2
