package types

// EvidencePacket is the structured corpus-first evidence a Capture Router
// attaches to a Texture open/feed wake: the held corroborated captures,
// independent publishers, extracted entities and lead summaries. Texture sees
// the passages immediately and drafts from them; Research is cast only for an
// explicit unresolved gap.
type EvidencePacket struct {
	Version               int               `json:"version"`
	EventID               string            `json:"event_id,omitempty"`
	DecisionID            string            `json:"decision_id,omitempty"`
	Headline              string            `json:"headline,omitempty"`
	Captures              []EvidenceCapture `json:"captures,omitempty"`
	IndependentPublishers []string          `json:"independent_publishers,omitempty"`
	Entities              []string          `json:"entities,omitempty"`
	LeadSummaries         []string          `json:"lead_summaries,omitempty"`
	SearchLineageID       string            `json:"search_lineage_id,omitempty"`
	SearchDiscovered      bool              `json:"search_discovered,omitempty"`
	GeneratedAt           string            `json:"generated_at,omitempty"`
}

const EvidencePacketVersion = 1

// EvidenceCapture is one held capture in an EvidencePacket.
type EvidenceCapture struct {
	CaptureID        string `json:"capture_id"`
	Title            string `json:"title,omitempty"`
	URL              string `json:"url,omitempty"`
	Publisher        string `json:"publisher,omitempty"`
	Origin           string `json:"origin,omitempty"`
	Passage          string `json:"passage,omitempty"`
	Lead             string `json:"lead,omitempty"`
	SearchDiscovered bool   `json:"search_discovered,omitempty"`
	SearchLineageID  string `json:"search_lineage_id,omitempty"`
}
