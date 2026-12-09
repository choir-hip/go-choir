//go:build papercontract

package types

// Proposed records of the paper redesign, cluster C3 (the tree). Nothing here
// is wired: no verb, no validator, no field on CommitmentRecord. The test
// file internal/store/papercontract_c3_test.go pushes values of these types
// through the existing store path and records what it does today.

// OpenSpec is the one body SPINE 1 (cast to texture:new) and SPINE 9.2(a)
// (cast to beat:new) both name. SPINE 1 calls it OpenSpec{CollisionIDs,
// ChildForecast, HandDown} and SPINE 9 calls it Open{Slug, Name, TopicKeys,
// SeedStories, ChildForecast, HandDown}. One struct carries both: a story
// open fills CollisionIDs, a beat open fills Slug..SeedStories.
type OpenSpec struct {
	// Beat opens only.
	Slug        string   `json:"slug,omitempty"`
	Name        string   `json:"name,omitempty"`
	TopicKeys   []string `json:"topic_keys,omitempty"`
	SeedStories []string `json:"seed_stories,omitempty"`
	// Story opens only: the collisions the planner turns into Cast.Captures.
	CollisionIDs []string `json:"collision_ids,omitempty"`
	// Both: the record id of the child forecast staged in the same command,
	// and whether the parent's HandDown lessons load at the first wake.
	ChildForecast string `json:"child_forecast,omitempty"`
	HandDown      bool   `json:"hand_down,omitempty"`
}

// ReparentBody is SPINE 9.2(b): Reparent{From, To}, one per seed story.
type ReparentBody struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// RouteBody is the SPINE 1 route body: Disposition{Kind: routed, Captures}
// plus CollisionIDs. Disposition itself is the existing type.
type RouteBody struct {
	CollisionIDs []string               `json:"collision_ids"`
	Disposition  *CommitmentDisposition `json:"disposition"`
}

// CaptureRoute is one route appended to the capture's disposition object
// (SPINE 7): Routes []CaptureRoute{Story, CollisionID, RecordID, Sender, At}.
type CaptureRoute struct {
	Story       string `json:"story"`
	CollisionID string `json:"collision_id"`
	RecordID    string `json:"record_id"`
	Sender      string `json:"sender"`
	At          string `json:"at"`
}

// CaptureDispositionWithRoutes is CaptureDisposition plus the proposed
// Routes field. Embedding flattens the JSON, as adding the field in place
// would.
type CaptureDispositionWithRoutes struct {
	CaptureDisposition
	Routes []CaptureRoute `json:"routes,omitempty"`
}

// DeliveryItem and Delivery are the SPINE 1 delivery body (T3 owns them). Only
// the part route admission reads is named here.
type DeliveryItem struct {
	CollisionID string `json:"collision_id"`
	CaptureID   string `json:"capture_id"`
}

type Delivery struct {
	Reason string         `json:"reason"`
	Wake   bool           `json:"wake"`
	Items  []DeliveryItem `json:"items"`
}
