package types

import (
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	EventProjectionSchemaV1 = "choir.event_projection.v1"
	EventProjectionKind     = "choir.event_projection"
	EventProjectionPath     = "/internal/platform/event-projections"
	PublicEventsPath        = "/api/platform/events"
	InternalEventsPath      = "/internal/platform/events"
)

type EventProjectionRequest struct {
	OwnerID    string          `json:"owner_id"`
	ComputerID string          `json:"computer_id"`
	Projection EventProjection `json:"projection"`
}

type EventProjection struct {
	SchemaVersion    string    `json:"schema_version"`
	EventID          string    `json:"event_id"`
	ComputerID       string    `json:"computer_id"`
	Title            string    `json:"title"`
	Summary          string    `json:"summary"`
	BeatSlug         string    `json:"beat_slug"`
	SubbeatSlug      string    `json:"subbeat_slug,omitempty"`
	SourceCaptureIDs []string  `json:"source_capture_ids"`
	StoryDocumentIDs []string  `json:"story_document_ids,omitempty"`
	EntityIDs        []string  `json:"entity_ids,omitempty"`
	FirstSeenAt      time.Time `json:"first_seen_at"`
	UpdatedAt        time.Time `json:"updated_at"`
	OutletCount      int       `json:"outlet_count"`
	Status           string    `json:"status"`
	PredecessorID    string    `json:"predecessor_id,omitempty"`
	ProvenanceLabels []string  `json:"provenance_labels,omitempty"`
}

type EventPage struct {
	Events     []EventProjection `json:"events"`
	NextCursor string            `json:"next_cursor,omitempty"`
}

var eventIDPattern = regexp.MustCompile(`^(ev-[0-9a-f]{20}|sha256:[0-9a-f]{64}|wm:[a-zA-Z0-9._-]+:[a-zA-Z0-9:_./-]+)$`)
var eventSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
var projectionHashPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func ValidProjectionEventID(s string) bool {
	return len(s) <= 256 && eventIDPattern.MatchString(s) && !strings.Contains(strings.ToLower(s), LabelOwnerPrivatePrefix)
}
func ValidEventBeat(s string) bool { return eventSlugPattern.MatchString(s) }

func NormalizeEventProjection(e EventProjection) EventProjection {
	// Preserve control characters for validation, including leading newlines.
	e.Title = strings.Trim(e.Title, " ")
	e.Summary = strings.Trim(e.Summary, " ")
	e.FirstSeenAt = e.FirstSeenAt.UTC()
	e.UpdatedAt = e.UpdatedAt.UTC()
	return e
}

func ValidateEventProjection(e EventProjection) error {
	valid := func(s string, n int) bool {
		return utf8.ValidString(s) && utf8.RuneCountInString(s) <= n && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0 && !strings.Contains(strings.ToLower(s), LabelOwnerPrivatePrefix)
	}
	if e.SchemaVersion != EventProjectionSchemaV1 || !ValidProjectionEventID(e.EventID) ||
		e.ComputerID == "" || !valid(e.ComputerID, 128) ||
		e.Title == "" || !valid(e.Title, 256) || !valid(e.Summary, 4096) ||
		!ValidEventBeat(e.BeatSlug) || e.SubbeatSlug != "" && !ValidEventBeat(e.SubbeatSlug) ||
		e.PredecessorID != "" && !projectionHashPattern.MatchString(e.PredecessorID) {
		return errors.New("invalid event identity or text")
	}
	if e.FirstSeenAt.IsZero() || e.UpdatedAt.IsZero() || e.UpdatedAt.Before(e.FirstSeenAt) || e.OutletCount < 0 ||
		e.Status != "developing" && e.Status != "published" && e.Status != "settled" {
		return errors.New("invalid event chronology, outlet count or status")
	}
	if len(e.SourceCaptureIDs) == 0 || len(e.SourceCaptureIDs) > 64 || len(e.StoryDocumentIDs) > 32 || len(e.EntityIDs) > 64 || len(e.ProvenanceLabels) > 64 {
		return errors.New("invalid event reference count")
	}
	for _, list := range [][]string{e.SourceCaptureIDs, e.StoryDocumentIDs, e.EntityIDs, e.ProvenanceLabels} {
		seen := map[string]bool{}
		for _, s := range list {
			if s == "" || !valid(s, 256) || seen[s] {
				return errors.New("invalid event reference or label")
			}
			seen[s] = true
		}
	}
	return nil
}
