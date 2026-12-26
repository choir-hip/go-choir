package worldmachine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/outlet"
)

// K9 Station WM4: Capture desk local-region compression, structured
// neighborhood collisions, capture self-scoring, and Texture capture-compression
// scoring against raw text with a strictly positive raw-read floor
// (docs/design/world-machine-spec-2026-12-10.md §3.2, Laws L2/L4/L8/L9).

const (
	// CaptureDeskEntityID is the canonical world-machine entity ID for the
	// capture desk.
	CaptureDeskEntityID = "desk:capture"

	// ScoreCaptureSelf is the capture desk's own read/compression self-score
	// direction (Law L8: self-score ONLY, NEVER external; never moves trust).
	ScoreCaptureSelf ScoreDirection = ScoreSelf

	// CaptureRawReadFloor is the strictly positive minimum share of captures
	// that Texture desks must continue reading raw as a ground-truth anchor
	// against capture-summary drift (owner ruling R59 / spec §3.2).
	// Raw-read share must NEVER reach 0.
	CaptureRawReadFloor = 0.05

	// DefaultCaptureRawReadShare is the initial raw-read spot-check share used
	// before sufficient external Texture audits accumulate (NTooSmall == true).
	DefaultCaptureRawReadShare = 0.25

	// CaptureSelfScoreHorizon is the horizon on a capture desk's compression
	// commitment event so Texture external audits and mechanical checks can
	// score it cleanly.
	CaptureSelfScoreHorizon = 24 * time.Hour

	// CaptureCompressionTag tags capture-desk read/compression forecast events
	// so local-region neighborhood loads do not treat capture metadata events
	// as world nowcasts to collide with.
	CaptureCompressionTag = "capture:compression"

	// CaptureCompressionTargetKind is ClaimSpec.TargetKind for capture desk
	// read/compression commitments.
	CaptureCompressionTargetKind = "capture_compression"

	// OwnerPrivateLabelPrefix matches the runtime IFC prefix for owner-private
	// data labels.
	OwnerPrivateLabelPrefix = "owner_private:"

	// OwnerPrivateCaptureLabel is the canonical IFC label for owner-private
	// captures.
	OwnerPrivateCaptureLabel = "owner_private:capture"

	// WorldUntrustedLabel is the baseline IFC taint label for external captures.
	WorldUntrustedLabel = "world_untrusted"

	// CaptureRawLeadWindowBytes is the byte budget for the raw-text lead window
	// used by EvaluateCaptureCompressionAgainstRaw and as the minimum byte length
	// required to score a truncated raw read.
	CaptureRawLeadWindowBytes = 400

	defaultCaptureNeighborhoodLimit = 12
	defaultCaptureMinSimilarity     = 0.55
	maxCaptureSummaryBytes          = 280
)

// Deterministic logical IDs keyed by captureID for strict idempotency on replay.

// CaptureSourceID returns the canonical worldmachine.Source ID for captureID.
func CaptureSourceID(captureID string) string {
	return "capture:" + strings.TrimSpace(captureID)
}

// CaptureReadEventID returns the canonical capture-desk compression commitment
// event ID for captureID.
func CaptureReadEventID(captureID string) string {
	return "wm:capture:read:" + strings.TrimSpace(captureID)
}

// CaptureSelfScoreEventID returns the canonical capture-desk self-score event
// ID for captureID.
func CaptureSelfScoreEventID(captureID string) string {
	return "wm:capture:self_score:" + strings.TrimSpace(captureID)
}

// CaptureOutcomeEventID returns the canonical fallback source-backed outcome
// event ID opened for captureID when no existing local-region outcome event matches.
func CaptureOutcomeEventID(captureID string) string {
	return "wm:capture:outcome:" + strings.TrimSpace(captureID)
}

// CaptureCollisionEventID returns the deterministic collision event ID for
// (captureID, targetEventID).
func CaptureCollisionEventID(captureID, targetEventID string) string {
	return "wm:capture:collision:" + captureShortHash(strings.TrimSpace(captureID)+"|"+strings.TrimSpace(targetEventID))
}

// TextureCaptureScoreEventID returns the deterministic external
// ScoreTextureVsCapture event ID for (scorerDeskID, captureID, auditKey).
func TextureCaptureScoreEventID(scorerDeskID, captureID, auditKey string) string {
	key := strings.TrimSpace(scorerDeskID) + "|" + strings.TrimSpace(captureID) + "|" + strings.TrimSpace(auditKey)
	return "wm:capture:texture_score:" + captureShortHash(key)
}

func captureShortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:10])
}

// IsOwnerPrivateLabel reports whether label carries the owner_private: IFC prefix.
func IsOwnerPrivateLabel(label string) bool {
	return strings.HasPrefix(strings.TrimSpace(label), OwnerPrivateLabelPrefix)
}

// HasOwnerPrivateLabel reports whether any label in labels carries the
// owner_private: IFC prefix.
func HasOwnerPrivateLabel(labels []string) bool {
	for _, lbl := range labels {
		if IsOwnerPrivateLabel(lbl) {
			return true
		}
	}
	return false
}

// IsCaptureCompressionEvent reports whether ev is a capture-desk compression
// commitment (wm:capture:read:<id>), which is audited externally via
// ScoreTextureVsCapture rather than settled as a world forecast at horizon.
func IsCaptureCompressionEvent(ev Event) bool {
	if ev.Envelope.AuthorEntityID != CaptureDeskEntityID {
		return false
	}
	if ev.Payload != nil && ev.Payload.Claim != nil && ev.Payload.Claim.TargetKind == CaptureCompressionTargetKind {
		return true
	}
	for _, tag := range ev.Envelope.TopicTags {
		if tag == CaptureCompressionTag {
			return true
		}
	}
	return false
}

// IsChoirOwnedHost reports whether raw (a URL or host name) belongs to a
// Choir-owned domain (choir.news, *.choir.news, autopaper.*, *.autopaper.*).
// Choir-owned captures are internal Choir artifacts and MUST NEVER count as
// independent external publishers under Law L9.
func IsChoirOwnedHost(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return false
	}
	host := s
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Hostname() != "" {
			host = u.Hostname()
		}
	} else if u, err := url.Parse("https://" + s); err == nil && u.Hostname() != "" {
		host = u.Hostname()
	}
	host = strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(host)), "www."), ".")
	if host == "" {
		return false
	}
	if host == "choir.news" || strings.HasSuffix(host, ".choir.news") {
		return true
	}
	if strings.HasPrefix(host, "autopaper.") || strings.Contains(host, ".autopaper.") {
		return true
	}
	return false
}

func isChoirCapture(rawURL, originPub string) bool {
	if IsChoirOwnedHost(rawURL) || IsChoirOwnedHost(originPub) {
		return true
	}
	if u := strings.TrimSpace(rawURL); u != "" {
		if key, _ := outlet.PublisherKey(u); key != "" && IsChoirOwnedHost(key) {
			return true
		}
	}
	return false
}

func sanitizeExternalPublisher(pub string) string {
	pub = strings.TrimSpace(pub)
	if pub == "" {
		return ""
	}
	if IsChoirOwnedHost(pub) {
		return ""
	}
	candidate := pub
	if !strings.Contains(candidate, "://") {
		candidate = "https://" + candidate
	}
	key, _ := outlet.PublisherKey(candidate)
	if key == "" || IsChoirOwnedHost(key) {
		return ""
	}
	return key
}

// IsOwnerPrivateSource reports whether src is tainted as owner-private.
func IsOwnerPrivateSource(src Source) bool {
	if strings.EqualFold(strings.TrimSpace(src.Metadata["owner_private"]), "true") {
		return true
	}
	for _, lbl := range strings.Split(src.Metadata["provenance_labels"], ",") {
		if IsOwnerPrivateLabel(lbl) {
			return true
		}
	}
	return false
}

// IsOwnerPrivateEntity reports whether ent carries owner-private metadata
// (owner_private=true or an owner_private: provenance label).
func IsOwnerPrivateEntity(ent Entity) bool {
	if strings.EqualFold(strings.TrimSpace(ent.Metadata["owner_private"]), "true") {
		return true
	}
	for _, lbl := range strings.Split(ent.Metadata["provenance_labels"], ",") {
		if IsOwnerPrivateLabel(lbl) {
			return true
		}
	}
	return false
}

// IsOwnerPrivateEvent reports whether ev carries owner-private provenance tags.
func IsOwnerPrivateEvent(ev Event) bool {
	for _, tag := range ev.Envelope.TopicTags {
		if IsOwnerPrivateLabel(tag) {
			return true
		}
	}
	for _, lbl := range ev.Envelope.ProvenanceLabels {
		if IsOwnerPrivateLabel(lbl) {
			return true
		}
	}
	if ev.Payload != nil && ev.Payload.Lesson != nil {
		for _, lbl := range ev.Payload.Lesson.ProvenanceLabels {
			if IsOwnerPrivateLabel(lbl) {
				return true
			}
		}
	}
	return false
}

// ValidateRawReadShare enforces the strict raw-read floor > 0 invariant.
// Any share <= 0, below CaptureRawReadFloor, above 1, NaN, or Inf is refused.
func ValidateRawReadShare(share float64) error {
	if math.IsNaN(share) || math.IsInf(share, 0) {
		return fmt.Errorf("%w: raw read share must be finite", ErrInvalidInput)
	}
	if share <= 0 {
		return fmt.Errorf("%w: raw read share must be strictly > 0 (floor %.2f); Texture desks never stop reading raw sources", ErrInvalidInput, CaptureRawReadFloor)
	}
	if share < CaptureRawReadFloor {
		return fmt.Errorf("%w: raw read share %.4f is below minimum floor %.2f", ErrInvalidInput, share, CaptureRawReadFloor)
	}
	if share > 1.0 {
		return fmt.Errorf("%w: raw read share %.4f exceeds 1.0", ErrInvalidInput, share)
	}
	return nil
}

// ClampRawReadShare clamps a requested share into [CaptureRawReadFloor, 1.0],
// guaranteeing raw reads NEVER drop to 0%. +Inf clamps up to 1.0; NaN, -Inf,
// and values below CaptureRawReadFloor clamp to CaptureRawReadFloor.
func ClampRawReadShare(requested float64) float64 {
	if math.IsNaN(requested) || math.IsInf(requested, -1) || requested < CaptureRawReadFloor {
		return CaptureRawReadFloor
	}
	if math.IsInf(requested, 1) || requested > 1.0 {
		return 1.0
	}
	return requested
}

// SelectRawReadSpotChecks deterministically selects at least 1 capture (and at
// least ceil(len(ids)*ClampRawReadShare(requestedShare))) from captureIDs for
// raw-text ground-truth auditing. Empty input returns nil.
func SelectRawReadSpotChecks(captureIDs []string, requestedShare float64, seed string) []string {
	ids := normalizeIDs(captureIDs)
	if len(ids) == 0 {
		return nil
	}
	share := ClampRawReadShare(requestedShare)
	need := int(math.Ceil(float64(len(ids)) * share))
	if need < 1 {
		need = 1
	}
	if need > len(ids) {
		need = len(ids)
	}
	type ranked struct {
		id   string
		hash string
	}
	items := make([]ranked, len(ids))
	for i, id := range ids {
		items[i] = ranked{
			id:   id,
			hash: captureShortHash(seed + "|" + id),
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].hash != items[j].hash {
			return items[i].hash < items[j].hash
		}
		return items[i].id < items[j].id
	})
	out := make([]string, need)
	for i := 0; i < need; i++ {
		out[i] = items[i].id
	}
	sort.Strings(out)
	return out
}

// CaptureIngestInput describes one newly arriving capture to ingest into the
// world machine's capture desk local-region compression loop.
type CaptureIngestInput struct {
	CaptureID       string
	URL             string
	Title           string
	Summary         string // feed/capture-authored compression summary (kept separate from raw text)
	OriginPublisher string // independent external publisher key (empty if unknown/internal)
	SourceDeskID    string // non-empty ONLY for internal Choir desk artifacts (Law L9!)
	SourceFeedID    string // originating feed/source id (e.g. rss:reuters)
	// BodyRef optionally overrides the source's body_ref (default
	// cap://<captureID>); oss-reporter captures use the GitHub URL.
	BodyRef string
	// ExtraMetadata optionally adds non-reserved Source.Metadata keys (for
	// example evidence_class, repo, sha); reserved internal keys cannot be
	// overwritten and owner-private captures drop it.
	ExtraMetadata      map[string]string
	ArrivedAt          time.Time
	PublishedAt        string
	DocHash            string
	Mentions           []string
	TopicTags          []string
	Vector             []float64
	MinSimilarity      float64
	NeighborhoodLimit  int
	NeighborhoodWindow *TimeSpan
	ProvenanceLabels   []string
	OwnerPrivate       bool
	// AttachOutcomeEventID optionally names an existing source-backed outcome
	// event to attach this capture to (subject to Law L2 and owner-private isolation).
	AttachOutcomeEventID string
	// ClassifyCollision optionally overrides the deterministic collision
	// classifier for a given neighbor (e.g. for model-assisted capture cells).
	ClassifyCollision func(src Source, target NeighborhoodItem) (CollisionRelation, float64, string)
}

// CaptureLocalRegion holds the already-committed local-region neighborhood
// loaded for an arriving capture (spec §3.2, R51-R52).
type CaptureLocalRegion struct {
	Entities  []Entity           `json:"entities,omitempty"`
	Nowcasts  []Event            `json:"nowcasts,omitempty"`
	Forecasts []Event            `json:"forecasts,omitempty"`
	Outcomes  []Event            `json:"outcomes,omitempty"`
	Neighbors []NeighborhoodItem `json:"neighbors,omitempty"`
}

// CaptureIngestResult summarizes the records written (or replayed idempotently)
// for one capture ingestion.
type CaptureIngestResult struct {
	Source         Source             `json:"source"`
	LocalRegion    CaptureLocalRegion `json:"local_region"`
	AttachedEvent  string             `json:"attached_event"`
	OpenedOutcome  bool               `json:"opened_outcome"`
	ReadEvent      Event              `json:"read_event"`
	SelfScoreEvent Event              `json:"self_score_event"`
	Collisions     []Event            `json:"collisions,omitempty"`
	OwnerPrivate   bool               `json:"owner_private"`
	Replayed       bool               `json:"replayed"`
}

// LoadCaptureLocalRegion loads the already-committed local region (nowcasts,
// forecasts, outcome events, claims, and entities) relevant to a capture query
// from snap (pure read-only view, Laws L1 & L5). Owner-private events are
// excluded unless includeOwnerPrivate is true.
func LoadCaptureLocalRegion(snap *Snapshot, query NeighborhoodQuery, includeOwnerPrivate bool) CaptureLocalRegion {
	if snap == nil {
		return CaptureLocalRegion{}
	}
	index := newRegionIndex(snap, nil)
	index.fullScan = true
	return index.localRegion(query, includeOwnerPrivate)
}

func (x *regionIndex) localRegion(query NeighborhoodQuery, includeOwnerPrivate bool) CaptureLocalRegion {
	snap := x.snap
	region := CaptureLocalRegion{}
	if query.Limit <= 0 {
		query.Limit = defaultCaptureNeighborhoodLimit
	}
	if len(query.Vector) > 0 && query.MinSimilarity <= 0 {
		query.MinSimilarity = defaultCaptureMinSimilarity
	}
	filter := func(ev Event) bool {
		if !isCaptureCollisionTarget(ev) {
			return false
		}
		if !includeOwnerPrivate && IsOwnerPrivateEvent(ev) {
			return false
		}
		return true
	}
	rawNeighbors := rankNeighborhood(snap, query, filter, x.candidates,
		func(key string, ev Event) ([]string, TimeSpan, []float64) {
			// A full scan offers each event once, so only the neighbours
			// kept below are worth caching.
			if x.fullScan && x.events[key] == nil {
				return eventGeometry(snap, ev, x.backingIDs(key))
			}
			g := x.geometry(key, ev)
			return g.entities, g.span, g.vec
		}, x.sourcesByEntity)

	// rankNeighborhood already stopped at the limit.
	region.Neighbors = rawNeighbors
	// Events are large: size each list once.
	var forecasts, outcomes, nowcasts int
	entities := len(query.Entities)
	for i := range rawNeighbors {
		ev := &rawNeighbors[i].Event
		switch {
		case ev.Envelope.Stroke == StrokeForecast:
			forecasts++
		case ev.Envelope.BackingKind == BackingSources:
			outcomes++
		default:
			nowcasts++
		}
		entities += len(x.geometry(ev.Envelope.ID, *ev).entities)
	}
	if forecasts > 0 {
		region.Forecasts = make([]Event, 0, forecasts)
	}
	if outcomes > 0 {
		region.Outcomes = make([]Event, 0, outcomes)
	}
	if nowcasts > 0 {
		region.Nowcasts = make([]Event, 0, nowcasts)
	}
	entIDs := append(make([]string, 0, entities), query.Entities...)
	for i := range rawNeighbors {
		ev := &rawNeighbors[i].Event
		switch {
		case ev.Envelope.Stroke == StrokeForecast:
			region.Forecasts = append(region.Forecasts, *ev)
		case ev.Envelope.BackingKind == BackingSources:
			region.Outcomes = append(region.Outcomes, *ev)
		default:
			region.Nowcasts = append(region.Nowcasts, *ev)
		}
		// The geometry holds the joined entities and, for a source-backed
		// event, those its sources mention.
		entIDs = append(entIDs, x.geometry(ev.Envelope.ID, *ev).entities...)
	}
	slices.Sort(entIDs)
	entIDs = slices.Compact(entIDs)
	for i, id := range entIDs {
		if id == "" {
			continue
		}
		if ent, exists := snap.entity(id); exists {
			if region.Entities == nil {
				region.Entities = make([]Entity, 0, len(entIDs)-i)
			}
			region.Entities = append(region.Entities, ent)
		}
	}
	return region
}

func isCaptureCollisionTarget(ev Event) bool {
	if ev.Envelope.Stroke == StrokeTrust || ev.Envelope.Stroke == StrokeLesson {
		return false
	}
	if ev.Payload != nil && (ev.Payload.Collision != nil || ev.Payload.Score != nil) {
		return false
	}
	id := ev.Envelope.ID
	if strings.HasPrefix(id, "wm:capture:read:") ||
		strings.HasPrefix(id, "wm:capture:self_score:") ||
		strings.HasPrefix(id, "wm:capture:collision:") ||
		strings.HasPrefix(id, "wm:capture:texture_score:") ||
		strings.HasPrefix(id, "wm:newsroom:cast:") ||
		strings.HasPrefix(id, "wm:newsroom:promote:") ||
		strings.HasPrefix(id, "egress:") ||
		strings.HasPrefix(id, "wm:egress:") {
		return false
	}
	if ev.Payload != nil && ev.Payload.Claim != nil {
		tk := ev.Payload.Claim.TargetKind
		if tk == CaptureCompressionTargetKind ||
			tk == NewsroomSurpriseCastTargetKind ||
			tk == NewsroomBeatPromotionTargetKind ||
			strings.HasPrefix(tk, "egress:") {
			return false
		}
	}
	for _, tag := range ev.Envelope.TopicTags {
		if tag == CaptureCompressionTag ||
			tag == NewsroomSurpriseCastTag ||
			tag == NewsroomBeatPromotionTag ||
			strings.HasPrefix(tag, "egress:") {
			return false
		}
	}
	if ev.Envelope.Stroke == StrokeForecast {
		return true
	}
	if ev.Envelope.Stroke == StrokeOutcome && (ev.Envelope.BackingKind == BackingSources || ev.Envelope.BackingKind == BackingClaim) {
		return true
	}
	return false
}

// IngestCapture runs the K9 WM4 capture-desk local-region compression loop for
// one arriving capture:
//  1. Preserves ArrivedAt honestly (Law L4, never backdated) and IFC provenance
//     labels (world_untrusted + owner_private:capture when owner-private).
//  2. Records the capture Source (Arrive) + entity nodes (PutEntity).
//  3. Loads the already-committed local-region neighborhood (LoadCaptureLocalRegion).
//  4. Attaches the capture Source to a matching outcome event or opens one
//     (strict Law L2 & owner-private isolation).
//  5. Classifies and records structured neighborhood collisions (confirms /
//     adds / repeats / contradicts) via RecordCollision, keeping capture
//     compression summaries separated from raw text (and redacted when owner-private).
//  6. Records the capture desk's compression commitment event and its
//     ScoreCaptureSelf self-score (Law L8: self-score ONLY, NEVER external).
//
// IngestCapture runs the K9 WM4 capture-desk local-region compression loop for
// one arriving capture (see doc above). Commits all new records for the capture
// in a single atomic PutBatchConditional transaction (falling back to per-record
// idempotent writes only on concurrent ErrConflict).
func IngestCapture(ctx context.Context, wm *Store, in CaptureIngestInput) (CaptureIngestResult, error) {
	if wm == nil {
		return CaptureIngestResult{}, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	if strings.TrimSpace(in.CaptureID) == "" {
		return CaptureIngestResult{}, fmt.Errorf("%w: capture_id is required", ErrInvalidInput)
	}
	if !validVector(in.Vector) {
		return CaptureIngestResult{}, fmt.Errorf("%w: capture vector contains NaN or Inf", ErrInvalidInput)
	}
	results, err := IngestCapturesBatch(ctx, wm, []CaptureIngestInput{in})
	if err != nil {
		return CaptureIngestResult{}, err
	}
	if len(results) == 0 {
		return CaptureIngestResult{}, fmt.Errorf("%w: empty ingest result", ErrInvalidInput)
	}
	return results[0], nil
}

// IngestCapturesBatch ingests a batch of captures over ONE shared snapshot,
// staging its records and backing index in memory across the batch,
// and committing all new records in a single atomic PutBatchConditional batch
// (falling back per-item only on concurrent ErrConflict) so poll bursts avoid
// both O(B) full snapshot loads and O(B) SQLite write transactions.
func IngestCapturesBatch(ctx context.Context, wm *Store, inputs []CaptureIngestInput) ([]CaptureIngestResult, error) {
	if wm == nil {
		return nil, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	if err := wm.checkReady(); err != nil {
		return nil, err
	}
	if len(inputs) == 0 {
		return nil, nil
	}
	// Stage over the shared snapshot: the batch reads its own records without
	// copying the scope.
	base, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	index := newRegionIndex(newStagingSnapshot(base), nil)
	// One capture reads the neighbourhood once: without a cached region,
	// scanning is cheaper than building postings it would use once.
	index.fullScan = len(inputs) == 1 && index.region == nil

	batch := newCaptureCommitBatch()
	results := make([]CaptureIngestResult, len(inputs))
	var validInputs []int
	var errs []error

	for i, in := range inputs {
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}
		res, err := stageCaptureIngest(wm, index, batch, in)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		results[i] = res
		if !res.Replayed {
			validInputs = append(validInputs, i)
		}
	}

	// Everything read is now copied into the results and the batch; letting go
	// first lets the commit update the cached maps in place.
	release()
	if batch.len() > 0 {
		if err := batch.commit(ctx, wm); err != nil {
			if errors.Is(err, ErrConflict) {
				// Concurrent writer raced between Snapshot and commitConditional;
				// redo each capture against what is stored now.
				redo := func(in CaptureIngestInput) (CaptureIngestResult, bool, error) {
					return ingestCaptureFallback(ctx, wm, in)
				}
				if wm.cache == nil {
					// Every load reads the whole scope and nothing is cached to
					// copy, so one snapshot serves all of them.
					base, releaseBase, snapErr := wm.AcquireSharedSnapshot(ctx)
					if snapErr != nil {
						return results, errors.Join(append(errs, snapErr)...)
					}
					defer releaseBase()
					shared := newRegionIndex(newStagingSnapshot(base), nil)
					redo = func(in CaptureIngestInput) (CaptureIngestResult, bool, error) {
						res, err := ingestCaptureSequentialFallback(ctx, wm, shared, in)
						return res, true, err
					}
				}
				for _, idx := range validInputs {
					res, loaded, itemErr := redo(inputs[idx])
					if itemErr != nil {
						errs = append(errs, itemErr)
						if !loaded {
							break
						}
						continue
					}
					results[idx] = res
				}
			} else {
				errs = append(errs, err)
			}
		}
	}
	return results, errors.Join(errs...)
}

// ingestCaptureFallback ingests one capture whose batch lost a commit race. It
// stages it over a fresh snapshot, lets go of that, then commits, so the write
// changes the cached maps in place. A capture that loses again is written record
// by record. loaded is false when no snapshot could be read.
func ingestCaptureFallback(ctx context.Context, wm *Store, in CaptureIngestInput) (res CaptureIngestResult, loaded bool, err error) {
	base, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		return res, false, err
	}
	defer release()
	index := newRegionIndex(newStagingSnapshot(base), nil)
	index.fullScan = index.region == nil
	batch := newCaptureCommitBatch()
	res, err = stageCaptureIngest(wm, index, batch, in)
	if err != nil {
		return res, true, err
	}
	release()
	err = batch.commit(ctx, wm)
	if !errors.Is(err, ErrConflict) {
		return res, true, err
	}
	again, releaseAgain, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		return res, false, err
	}
	defer releaseAgain()
	res, err = ingestCaptureSequentialFallback(ctx, wm, newRegionIndex(newStagingSnapshot(again), nil), in)
	return res, true, err
}

type captureCommitBatch struct {
	objects    []objectgraph.Object
	edges      []objectgraph.Edge
	conditions []objectgraph.ObjectCondition
	seenObj    map[string]bool
}

func newCaptureCommitBatch() *captureCommitBatch {
	return &captureCommitBatch{seenObj: make(map[string]bool)}
}

func (b *captureCommitBatch) len() int {
	return len(b.objects)
}

func (b *captureCommitBatch) addObject(obj objectgraph.Object, edges []objectgraph.Edge) {
	if b.seenObj[obj.CanonicalID] {
		return
	}
	b.seenObj[obj.CanonicalID] = true
	b.conditions = append(b.conditions, objectgraph.ObjectCondition{
		CanonicalID: obj.CanonicalID,
		Exists:      false,
	})
	b.objects = append(b.objects, obj)
	if len(edges) > 0 {
		b.edges = append(b.edges, edges...)
	}
}

func (b *captureCommitBatch) addEntity(wm *Store, snap snapStore, ent Entity) error {
	ent.ID = strings.TrimSpace(ent.ID)
	ent.ParentEntityID = strings.TrimSpace(ent.ParentEntityID)
	if ent.ID == "" {
		return fmt.Errorf("%w: entity id is required", ErrInvalidInput)
	}
	if ent.ParentEntityID != "" && (ent.ParentEntityID == ent.ID || (snap != nil && isSelfOrAncestor(snap, ent.ID, ent.ParentEntityID))) {
		return fmt.Errorf("%w: entity %s parent %s creates a lineage cycle", ErrInvalidInput, ent.ID, ent.ParentEntityID)
	}
	if snap != nil {
		if _, exists := snap.entity(ent.ID); exists {
			return nil
		}
	}
	if ent.Kind == "" {
		ent.Kind = EntityOther
	}
	if ent.CreatedAt.IsZero() {
		ent.CreatedAt = time.Now().UTC()
	} else {
		ent.CreatedAt = ent.CreatedAt.UTC()
	}
	obj, err := wm.marshalObject(KindEntity, ent.ID, ent, map[string]any{"entity_kind": string(ent.Kind)}, ent.CreatedAt)
	if err != nil {
		return err
	}
	b.addObject(obj, nil)
	if snap != nil {
		snap.setEntity(ent)
	}
	return nil
}

func (b *captureCommitBatch) addSource(wm *Store, src Source) error {
	src.ID = strings.TrimSpace(src.ID)
	src.BodyRef = strings.TrimSpace(src.BodyRef)
	if src.ID == "" || src.BodyRef == "" || src.ArrivedAt.IsZero() {
		return fmt.Errorf("%w: source id, body_ref, and arrived_at are required", ErrInvalidInput)
	}
	src.ArrivedAt = src.ArrivedAt.UTC()
	src.Mentions = normalizeIDs(src.Mentions)
	obj, err := wm.marshalObject(KindSource, src.ID, src, map[string]any{
		"origin_publisher": src.OriginPublisher,
	}, src.ArrivedAt)
	if err != nil {
		return err
	}
	edges := make([]objectgraph.Edge, 0, len(src.Mentions))
	for _, entID := range src.Mentions {
		entCID, err := wm.canonicalID(KindEntity, entID)
		if err != nil {
			return err
		}
		edge, err := makeEdge(obj.CanonicalID, entCID, EdgeMentions, map[string]any{
			"source_id": src.ID,
			"entity_id": entID,
		}, src.ArrivedAt, false)
		if err != nil {
			return err
		}
		edges = append(edges, edge)
	}
	b.addObject(obj, edges)
	return nil
}

func (b *captureCommitBatch) addBacking(wm *Store, sourceID, eventID, attachedBy string, at time.Time) error {
	srcCID, err := wm.canonicalID(KindSource, sourceID)
	if err != nil {
		return err
	}
	evCID, err := wm.canonicalID(KindEvent, eventID)
	if err != nil {
		return err
	}
	at = at.UTC()
	backing := Backing{
		SourceID:   sourceID,
		EventID:    eventID,
		AttachedAt: at,
		AttachedBy: strings.TrimSpace(attachedBy),
	}
	backingObj, err := wm.marshalObject(KindBacking, sourceID, backing, map[string]any{
		"source_id": sourceID,
		"event_id":  eventID,
	}, at)
	if err != nil {
		return err
	}
	edge, err := makeEdge(evCID, srcCID, EdgeBacks, map[string]any{
		"event_id":  eventID,
		"source_id": sourceID,
	}, at, false)
	if err != nil {
		return err
	}
	b.addObject(backingObj, []objectgraph.Edge{edge})
	return nil
}

func (b *captureCommitBatch) addEvent(wm *Store, ev Event) (Event, error) {
	prepared, obj, edges, err := wm.prepareEvent(ev)
	if err != nil {
		return Event{}, err
	}
	b.addObject(obj, edges)
	return prepared, nil
}

func (b *captureCommitBatch) addEventWithCitation(wm *Store, ev Event, cite Citation) (Event, error) {
	prepared, obj, edges, err := wm.prepareEvent(ev)
	if err != nil {
		return Event{}, err
	}
	citeObj, citeEdge, err := wm.buildCitation(cite)
	if err != nil {
		return Event{}, err
	}
	b.addObject(obj, edges)
	b.addObject(citeObj, []objectgraph.Edge{citeEdge})
	return prepared, nil
}

func (b *captureCommitBatch) commit(ctx context.Context, wm *Store) error {
	if len(b.objects) == 0 {
		return nil
	}
	wm.mu.Lock()
	defer wm.mu.Unlock()
	return wm.commitConditional(ctx, b.conditions, objectgraph.Batch{
		Objects: b.objects,
		Edges:   b.edges,
	})
}

func captureSourceBodyRef(in CaptureIngestInput, captureID string) string {
	if ref := strings.TrimSpace(in.BodyRef); ref != "" {
		return ref
	}
	return CaptureSourceID(captureID)
}

var captureReservedMetadataKeys = map[string]bool{
	"capture_id":        true,
	"ingested_by":       true,
	"provenance_labels": true,
	"owner_private":     true,
	"title":             true,
	"url":               true,
	"doc_hash":          true,
	"source_feed_id":    true,
	"published_at":      true,
}

func mergeCaptureExtraMetadata(meta map[string]string, extra map[string]string, ownerPrivate bool) {
	if ownerPrivate || len(extra) == 0 {
		return
	}
	for k, v := range extra {
		k = strings.TrimSpace(k)
		if k == "" || captureReservedMetadataKeys[k] {
			continue
		}
		meta[k] = clipCaptureText(strings.TrimSpace(v), 512)
	}
}

func stageCaptureIngest(wm *Store, index *regionIndex, batch *captureCommitBatch, in CaptureIngestInput) (CaptureIngestResult, error) {
	preSnap := index.snap
	captureID := strings.TrimSpace(in.CaptureID)
	if captureID == "" {
		return CaptureIngestResult{}, fmt.Errorf("%w: capture_id is required", ErrInvalidInput)
	}
	if !validVector(in.Vector) {
		return CaptureIngestResult{}, fmt.Errorf("%w: capture vector contains NaN or Inf", ErrInvalidInput)
	}

	sourceID := CaptureSourceID(captureID)
	readEvID := CaptureReadEventID(captureID)
	selfScoreEvID := CaptureSelfScoreEventID(captureID)

	// Fast-path idempotent replay when source, read commitment, and self-score
	// are already committed for this captureID.
	if existingSrc, hasSrc := preSnap.source(sourceID); hasSrc {
		existingRead, hasRead := preSnap.event(readEvID)
		existingScore, hasScore := preSnap.event(selfScoreEvID)
		if hasRead && hasScore {
			res := CaptureIngestResult{
				Source:         existingSrc,
				ReadEvent:      existingRead,
				SelfScoreEvent: existingScore,
				OwnerPrivate:   IsOwnerPrivateSource(existingSrc),
				Replayed:       true,
			}
			if b, ok := preSnap.backing(sourceID); ok {
				res.AttachedEvent = b.EventID
				res.OpenedOutcome = b.EventID == CaptureOutcomeEventID(captureID)
			}
			res.Collisions = captureCollisionsForSource(preSnap, captureID, true)
			res.LocalRegion = index.localRegion(NeighborhoodQuery{
				Entities:       existingSrc.Mentions,
				TopicTags:      in.TopicTags,
				Vector:         existingSrc.Vector,
				MinSimilarity:  in.MinSimilarity,
				Window:         in.NeighborhoodWindow,
				ExcludeEventID: res.AttachedEvent,
				Limit:          in.NeighborhoodLimit,
			}, res.OwnerPrivate)
			return res, nil
		}
	}

	arrivedAt := in.ArrivedAt.UTC()
	if existingSrc, hasSrc := preSnap.source(sourceID); hasSrc {
		arrivedAt = existingSrc.ArrivedAt.UTC()
	} else if arrivedAt.IsZero() {
		arrivedAt = time.Now().UTC()
	}

	// Normalize IFC provenance labels and owner-private classification FIRST
	// so owner-private captures NEVER persist confidential entities or private
	// URL domains into unlabelled Entity/Source rows.
	ownerPrivate := in.OwnerPrivate || HasOwnerPrivateLabel(in.ProvenanceLabels)
	labelSet := map[string]struct{}{WorldUntrustedLabel: {}}
	for _, raw := range in.ProvenanceLabels {
		lbl := strings.TrimSpace(raw)
		if lbl == "" {
			continue
		}
		if IsOwnerPrivateLabel(lbl) {
			ownerPrivate = true
		}
		labelSet[lbl] = struct{}{}
	}
	if ownerPrivate {
		labelSet[OwnerPrivateCaptureLabel] = struct{}{}
	}
	provLabels := make([]string, 0, len(labelSet))
	for lbl := range labelSet {
		provLabels = append(provLabels, lbl)
	}
	sort.Strings(provLabels)

	var mentions []string
	originPub := strings.ToLower(strings.TrimSpace(in.OriginPublisher))
	sourceDeskID := strings.TrimSpace(in.SourceDeskID)
	if ownerPrivate {
		in.Title = ""
		in.URL = ""
		in.Summary = ""
		originPub = ""
		mentions = nil
	} else {
		mentions = normalizeIDs(in.Mentions)
		if isChoirCapture(in.URL, originPub) {
			originPub = ""
			if sourceDeskID == "" {
				sourceDeskID = CaptureDeskEntityID
			}
		} else if originPub != "" {
			originPub = sanitizeExternalPublisher(originPub)
		}
		if originPub != "" && sourceDeskID == CaptureDeskEntityID {
			sourceDeskID = ""
		}
	}

	queryTags := normalizeIDs(in.TopicTags)
	eventTags := append([]string{}, queryTags...)
	if ownerPrivate {
		eventTags = append(eventTags, OwnerPrivateCaptureLabel)
	}
	eventTags = normalizeIDs(eventTags)

	if err := batch.addEntity(wm, preSnap, Entity{
		ID:        CaptureDeskEntityID,
		Kind:      EntityDesk,
		Label:     "Capture Desk",
		CreatedAt: arrivedAt,
	}); err != nil {
		return CaptureIngestResult{}, err
	}
	if originPub != "" {
		if err := batch.addEntity(wm, preSnap, Entity{
			ID:              "outlet:" + originPub,
			Kind:            EntityOutlet,
			Label:           originPub,
			OriginPublisher: originPub,
			CreatedAt:       arrivedAt,
		}); err != nil {
			return CaptureIngestResult{}, err
		}
	}
	for _, entID := range mentions {
		kind := EntityOther
		switch {
		case strings.HasPrefix(entID, "desk:"):
			kind = EntityDesk
		case strings.HasPrefix(entID, "outlet:"):
			kind = EntityOutlet
		case strings.HasPrefix(entID, "topic:"):
			kind = EntityTopic
		}
		if err := batch.addEntity(wm, preSnap, Entity{
			ID:        entID,
			Kind:      kind,
			Label:     entID,
			CreatedAt: arrivedAt,
		}); err != nil {
			return CaptureIngestResult{}, err
		}
	}

	meta := map[string]string{
		"capture_id":        captureID,
		"ingested_by":       CaptureDeskEntityID,
		"provenance_labels": strings.Join(provLabels, ","),
	}
	mergeCaptureExtraMetadata(meta, in.ExtraMetadata, ownerPrivate)
	if ownerPrivate {
		meta["owner_private"] = "true"
	} else {
		if t := clipCaptureText(in.Title, 200); t != "" {
			meta["title"] = t
		}
		if u := clipCaptureText(in.URL, 300); u != "" {
			meta["url"] = u
		}
	}
	if h := strings.TrimSpace(in.DocHash); h != "" {
		meta["doc_hash"] = h
	}
	if feed := strings.TrimSpace(in.SourceFeedID); feed != "" {
		meta["source_feed_id"] = feed
	}
	if pubAt := strings.TrimSpace(in.PublishedAt); pubAt != "" {
		meta["published_at"] = pubAt
	}

	src := Source{
		ID:              sourceID,
		ArrivedAt:       arrivedAt,
		BodyRef:         captureSourceBodyRef(in, captureID),
		OriginPublisher: originPub,
		SourceDeskID:    sourceDeskID,
		Mentions:        mentions,
		Vector:          in.Vector,
		Metadata:        meta,
	}

	if existingSrc, hasSrc := preSnap.source(sourceID); hasSrc {
		src = existingSrc
	} else {
		if err := batch.addSource(wm, src); err != nil {
			return CaptureIngestResult{}, err
		}
	}

	localRegion := index.localRegion(NeighborhoodQuery{
		Entities:      src.Mentions,
		TopicTags:     queryTags,
		Vector:        src.Vector,
		MinSimilarity: in.MinSimilarity,
		Window:        in.NeighborhoodWindow,
		Limit:         in.NeighborhoodLimit,
	}, ownerPrivate)

	attachedEventID := ""
	openedOutcome := false
	var openedOutcomeEv Event
	if existingBacking, alreadyAttached := preSnap.backing(sourceID); alreadyAttached {
		attachedEventID = existingBacking.EventID
		openedOutcome = attachedEventID == CaptureOutcomeEventID(captureID)
	} else {
		attachedEventID = pickOutcomeEventToAttach(preSnap, in, src, localRegion, ownerPrivate)
		if attachedEventID == "" {
			attachedEventID = CaptureOutcomeEventID(captureID)
			openedOutcome = true
			openedOutcomeEv = Event{
				Envelope: EventEnvelope{
					ID:               attachedEventID,
					AuthorEntityID:   CaptureDeskEntityID,
					Stroke:           StrokeOutcome,
					Tense:            TenseNowcast,
					BackingKind:      BackingSources,
					InterventionMode: InterventionBaseline,
					CreatedAt:        arrivedAt,
					JoinedEntities:   src.Mentions,
					TopicTags:        eventTags,
					Vector:           src.Vector,
				},
			}
			if _, exists := preSnap.event(attachedEventID); !exists {
				var err error
				openedOutcomeEv, err = batch.addEvent(wm, openedOutcomeEv)
				if err != nil {
					return CaptureIngestResult{}, err
				}
			}
		}
		if err := batch.addBacking(wm, sourceID, attachedEventID, CaptureDeskEntityID, arrivedAt); err != nil {
			return CaptureIngestResult{}, err
		}
	}

	var collisions []Event
	var uncertaintySum float64
	relationCounts := map[CollisionRelation]int{}
	for _, neighbor := range localRegion.Neighbors {
		targetID := neighbor.Event.Envelope.ID
		var rel CollisionRelation
		var unc float64
		var summary string
		if in.ClassifyCollision != nil {
			rel, unc, summary = in.ClassifyCollision(src, neighbor)
		} else {
			rel, unc, summary = index.classify(in, src, neighbor)
		}
		if !validCollisionRelation(rel) {
			rel = CollisionAdds
		}
		unc = clampCaptureUnit(unc, 0.05, 0.95)
		if ownerPrivate {
			summary = fmt.Sprintf("[%s] owner-private capture collision (redacted; inspect under capture authority/lease)", rel)
		} else {
			summary = clipCaptureText(summary, maxCaptureSummaryBytes)
		}

		colID := CaptureCollisionEventID(captureID, targetID)
		colTags := []string{"capture:collision", "collision:" + string(rel)}
		if ownerPrivate {
			colTags = append(colTags, OwnerPrivateCaptureLabel)
		}
		colEv := Event{
			Envelope: EventEnvelope{
				ID:               colID,
				AuthorEntityID:   CaptureDeskEntityID,
				Stroke:           StrokeOutcome,
				Tense:            TenseNowcast,
				BackingKind:      BackingEvents,
				InterventionMode: InterventionBaseline,
				CreatedAt:        arrivedAt,
				JoinedEntities:   normalizeIDs(append(append([]string{}, src.Mentions...), neighbor.SharedEntities...)),
				TopicTags:        colTags,
			},
			Payload: &EventPayload{
				Collision: &CollisionSpec{
					CaptureSourceID: sourceID,
					TargetEventID:   targetID,
					Relation:        rel,
					Uncertainty:     unc,
					Summary:         summary,
				},
			},
		}
		if _, exists := preSnap.event(colID); !exists {
			var err error
			colEv, err = batch.addEventWithCitation(wm, colEv, Citation{
				FromEventID:    colID,
				ToEventID:      targetID,
				Kind:           CiteCollisionPrefix + string(rel),
				CreatedAt:      arrivedAt,
				AuthorEntityID: CaptureDeskEntityID,
			})
			if err != nil {
				return CaptureIngestResult{}, err
			}
		}
		collisions = append(collisions, colEv)
		uncertaintySum += unc
		relationCounts[rel]++
	}

	selfConfidence := 0.70
	if len(collisions) > 0 {
		meanUnc := uncertaintySum / float64(len(collisions))
		selfConfidence = clampCaptureUnit(1.0-meanUnc, 0.10, 0.95)
	}
	readJoined := append([]string{CaptureDeskEntityID, sourceID}, src.Mentions...)
	readTags := append([]string{CaptureCompressionTag}, eventTags...)
	compressionSummary := buildCaptureCompressionSummary(in, src, collisions, relationCounts, ownerPrivate)
	horizon := arrivedAt.Add(CaptureSelfScoreHorizon)

	readEv := Event{
		Envelope: EventEnvelope{
			ID:               readEvID,
			AuthorEntityID:   CaptureDeskEntityID,
			Stroke:           StrokeForecast,
			Tense:            TenseNowcast,
			BackingKind:      BackingClaim,
			InterventionMode: InterventionBaseline,
			CreatedAt:        arrivedAt,
			Horizon:          horizon,
			JoinedEntities:   normalizeIDs(readJoined),
			TopicTags:        normalizeIDs(readTags),
		},
		Payload: &EventPayload{
			Claim: &ClaimSpec{
				Probability: selfConfidence,
				Horizon:     horizon,
				TargetKind:  CaptureCompressionTargetKind,
				Summary:     compressionSummary,
			},
		},
	}
	if existingRead, exists := preSnap.event(readEvID); exists {
		readEv = existingRead
	} else {
		var err error
		readEv, err = batch.addEvent(wm, readEv)
		if err != nil {
			return CaptureIngestResult{}, err
		}
	}

	selfScoreEv := Event{
		Envelope: EventEnvelope{
			ID:               selfScoreEvID,
			AuthorEntityID:   CaptureDeskEntityID,
			Stroke:           StrokeTrust,
			Tense:            TenseNowcast,
			BackingKind:      BackingEvents,
			InterventionMode: InterventionBaseline,
			CreatedAt:        arrivedAt,
			JoinedEntities:   []string{CaptureDeskEntityID, sourceID},
			TopicTags:        normalizeIDs(readTags),
		},
		Payload: &EventPayload{
			Score: &ScoreSpec{
				ForecastEventID: readEvID,
				Direction:       ScoreCaptureSelf,
				ScorerEntityID:  CaptureDeskEntityID,
				SubjectEntityID: CaptureDeskEntityID,
				Value:           selfConfidence,
				ExpectedProb:    &selfConfidence,
				Weight:          1.0,
				Notes: fmt.Sprintf(
					"capture self-score: neighbors=%d collisions=%d confirms=%d adds=%d repeats=%d contradicts=%d",
					len(localRegion.Neighbors), len(collisions),
					relationCounts[CollisionConfirms], relationCounts[CollisionAdds],
					relationCounts[CollisionRepeats], relationCounts[CollisionContradicts],
				),
			},
		},
	}
	if existingScore, exists := preSnap.event(selfScoreEvID); exists {
		selfScoreEv = existingScore
	} else {
		var err error
		selfScoreEv, err = batch.addEventWithCitation(wm, selfScoreEv, Citation{
			FromEventID:    selfScoreEvID,
			ToEventID:      readEvID,
			Kind:           CiteScoreOf,
			CreatedAt:      arrivedAt,
			AuthorEntityID: CaptureDeskEntityID,
		})
		if err != nil {
			return CaptureIngestResult{}, err
		}
	}

	// Update the working snapshot through the index so subsequent captures in
	// the same batch see this capture without taking another Snapshot.
	index.putSource(src)
	if openedOutcome {
		index.putEvent(attachedEventID, openedOutcomeEv)
	}
	if _, hadBacking := preSnap.backing(sourceID); !hadBacking {
		index.putBacking(Backing{
			SourceID:   sourceID,
			EventID:    attachedEventID,
			AttachedAt: arrivedAt,
			AttachedBy: CaptureDeskEntityID,
		})
	}
	for _, colEv := range collisions {
		index.putEvent(colEv.Envelope.ID, colEv)
	}
	index.putEvent(readEvID, readEv)
	index.putEvent(selfScoreEvID, selfScoreEv)

	return CaptureIngestResult{
		Source:         src,
		LocalRegion:    localRegion,
		AttachedEvent:  attachedEventID,
		OpenedOutcome:  openedOutcome,
		ReadEvent:      readEv,
		SelfScoreEvent: selfScoreEv,
		Collisions:     collisions,
		OwnerPrivate:   ownerPrivate,
		Replayed:       false,
	}, nil
}

func ingestCaptureSequentialFallback(ctx context.Context, wm *Store, index *regionIndex, in CaptureIngestInput) (CaptureIngestResult, error) {
	preSnap := index.snap
	// Per-capture idempotent fallback used only when a batch commit races with a concurrent writer.
	captureID := strings.TrimSpace(in.CaptureID)
	if captureID == "" {
		return CaptureIngestResult{}, fmt.Errorf("%w: capture_id is required", ErrInvalidInput)
	}
	if !validVector(in.Vector) {
		return CaptureIngestResult{}, fmt.Errorf("%w: capture vector contains NaN or Inf", ErrInvalidInput)
	}

	sourceID := CaptureSourceID(captureID)
	readEvID := CaptureReadEventID(captureID)
	selfScoreEvID := CaptureSelfScoreEventID(captureID)

	if existingSrc, hasSrc := preSnap.source(sourceID); hasSrc {
		existingRead, hasRead := preSnap.event(readEvID)
		existingScore, hasScore := preSnap.event(selfScoreEvID)
		if hasRead && hasScore {
			res := CaptureIngestResult{
				Source:         existingSrc,
				ReadEvent:      existingRead,
				SelfScoreEvent: existingScore,
				OwnerPrivate:   IsOwnerPrivateSource(existingSrc),
				Replayed:       true,
			}
			if b, ok := preSnap.backing(sourceID); ok {
				res.AttachedEvent = b.EventID
				res.OpenedOutcome = b.EventID == CaptureOutcomeEventID(captureID)
			}
			res.Collisions = captureCollisionsForSource(preSnap, captureID, true)
			res.LocalRegion = index.localRegion(NeighborhoodQuery{
				Entities:       existingSrc.Mentions,
				TopicTags:      in.TopicTags,
				Vector:         existingSrc.Vector,
				MinSimilarity:  in.MinSimilarity,
				Window:         in.NeighborhoodWindow,
				ExcludeEventID: res.AttachedEvent,
				Limit:          in.NeighborhoodLimit,
			}, res.OwnerPrivate)
			return res, nil
		}
	}

	arrivedAt := in.ArrivedAt.UTC()
	if existingSrc, hasSrc := preSnap.source(sourceID); hasSrc {
		arrivedAt = existingSrc.ArrivedAt.UTC()
	} else if arrivedAt.IsZero() {
		arrivedAt = time.Now().UTC()
	}

	ownerPrivate := in.OwnerPrivate || HasOwnerPrivateLabel(in.ProvenanceLabels)
	labelSet := map[string]struct{}{WorldUntrustedLabel: {}}
	for _, raw := range in.ProvenanceLabels {
		lbl := strings.TrimSpace(raw)
		if lbl == "" {
			continue
		}
		if IsOwnerPrivateLabel(lbl) {
			ownerPrivate = true
		}
		labelSet[lbl] = struct{}{}
	}
	if ownerPrivate {
		labelSet[OwnerPrivateCaptureLabel] = struct{}{}
	}
	provLabels := make([]string, 0, len(labelSet))
	for lbl := range labelSet {
		provLabels = append(provLabels, lbl)
	}
	sort.Strings(provLabels)

	var mentions []string
	originPub := strings.ToLower(strings.TrimSpace(in.OriginPublisher))
	sourceDeskID := strings.TrimSpace(in.SourceDeskID)
	if ownerPrivate {
		in.Title = ""
		in.URL = ""
		in.Summary = ""
		originPub = ""
		mentions = nil
	} else {
		mentions = normalizeIDs(in.Mentions)
		if isChoirCapture(in.URL, originPub) {
			originPub = ""
			if sourceDeskID == "" {
				sourceDeskID = CaptureDeskEntityID
			}
		} else if originPub != "" {
			originPub = sanitizeExternalPublisher(originPub)
		}
		if originPub != "" && sourceDeskID == CaptureDeskEntityID {
			sourceDeskID = ""
		}
	}

	queryTags := normalizeIDs(in.TopicTags)
	eventTags := append([]string{}, queryTags...)
	if ownerPrivate {
		eventTags = append(eventTags, OwnerPrivateCaptureLabel)
	}
	eventTags = normalizeIDs(eventTags)

	if err := ensureCaptureEntityCached(ctx, wm, preSnap, Entity{
		ID: CaptureDeskEntityID, Kind: EntityDesk, Label: "Capture Desk", CreatedAt: arrivedAt,
	}); err != nil {
		return CaptureIngestResult{}, err
	}
	if originPub != "" {
		if err := ensureCaptureEntityCached(ctx, wm, preSnap, Entity{
			ID: "outlet:" + originPub, Kind: EntityOutlet, Label: originPub, OriginPublisher: originPub, CreatedAt: arrivedAt,
		}); err != nil {
			return CaptureIngestResult{}, err
		}
	}
	for _, entID := range mentions {
		kind := EntityOther
		switch {
		case strings.HasPrefix(entID, "desk:"):
			kind = EntityDesk
		case strings.HasPrefix(entID, "outlet:"):
			kind = EntityOutlet
		case strings.HasPrefix(entID, "topic:"):
			kind = EntityTopic
		}
		if err := ensureCaptureEntityCached(ctx, wm, preSnap, Entity{
			ID: entID, Kind: kind, Label: entID, CreatedAt: arrivedAt,
		}); err != nil {
			return CaptureIngestResult{}, err
		}
	}

	meta := map[string]string{
		"capture_id":        captureID,
		"ingested_by":       CaptureDeskEntityID,
		"provenance_labels": strings.Join(provLabels, ","),
	}
	mergeCaptureExtraMetadata(meta, in.ExtraMetadata, ownerPrivate)
	if ownerPrivate {
		meta["owner_private"] = "true"
	} else {
		if t := clipCaptureText(in.Title, 200); t != "" {
			meta["title"] = t
		}
		if u := clipCaptureText(in.URL, 300); u != "" {
			meta["url"] = u
		}
	}
	if h := strings.TrimSpace(in.DocHash); h != "" {
		meta["doc_hash"] = h
	}
	if feed := strings.TrimSpace(in.SourceFeedID); feed != "" {
		meta["source_feed_id"] = feed
	}
	if pubAt := strings.TrimSpace(in.PublishedAt); pubAt != "" {
		meta["published_at"] = pubAt
	}

	src := Source{
		ID: sourceID, ArrivedAt: arrivedAt, BodyRef: captureSourceBodyRef(in, captureID),
		OriginPublisher: originPub, SourceDeskID: sourceDeskID, Mentions: mentions, Vector: in.Vector, Metadata: meta,
	}
	if existingSrc, hasSrc := preSnap.source(sourceID); hasSrc {
		src = existingSrc
	} else if err := wm.Arrive(ctx, src); err != nil && !errors.Is(err, ErrAlreadyExists) {
		return CaptureIngestResult{}, err
	}

	localRegion := index.localRegion(NeighborhoodQuery{
		Entities: src.Mentions, TopicTags: queryTags, Vector: src.Vector,
		MinSimilarity: in.MinSimilarity, Window: in.NeighborhoodWindow, Limit: in.NeighborhoodLimit,
	}, ownerPrivate)

	attachedEventID := ""
	openedOutcome := false
	var openedOutcomeEv Event
	if existingBacking, alreadyAttached := preSnap.backing(sourceID); alreadyAttached {
		attachedEventID = existingBacking.EventID
		openedOutcome = attachedEventID == CaptureOutcomeEventID(captureID)
	} else {
		attachedEventID = pickOutcomeEventToAttach(preSnap, in, src, localRegion, ownerPrivate)
		if attachedEventID == "" {
			attachedEventID = CaptureOutcomeEventID(captureID)
			openedOutcome = true
			openedOutcomeEv = Event{
				Envelope: EventEnvelope{
					ID: attachedEventID, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome,
					Tense: TenseNowcast, BackingKind: BackingSources, InterventionMode: InterventionBaseline,
					CreatedAt: arrivedAt, JoinedEntities: src.Mentions, TopicTags: eventTags, Vector: src.Vector,
				},
			}
			if err := wm.OpenOutcomeEvent(ctx, openedOutcomeEv); err != nil && !errors.Is(err, ErrAlreadyExists) {
				return CaptureIngestResult{}, err
			}
		}
		if err := wm.Attach(ctx, sourceID, attachedEventID, CaptureDeskEntityID, arrivedAt); err != nil && !errors.Is(err, ErrAlreadyAttached) {
			return CaptureIngestResult{}, err
		}
	}

	var collisions []Event
	var uncertaintySum float64
	relationCounts := map[CollisionRelation]int{}
	for _, neighbor := range localRegion.Neighbors {
		targetID := neighbor.Event.Envelope.ID
		var rel CollisionRelation
		var unc float64
		var summary string
		if in.ClassifyCollision != nil {
			rel, unc, summary = in.ClassifyCollision(src, neighbor)
		} else {
			rel, unc, summary = index.classify(in, src, neighbor)
		}
		if !validCollisionRelation(rel) {
			rel = CollisionAdds
		}
		unc = clampCaptureUnit(unc, 0.05, 0.95)
		if ownerPrivate {
			summary = fmt.Sprintf("[%s] owner-private capture collision (redacted; inspect under capture authority/lease)", rel)
		} else {
			summary = clipCaptureText(summary, maxCaptureSummaryBytes)
		}
		colID := CaptureCollisionEventID(captureID, targetID)
		colTags := []string{"capture:collision", "collision:" + string(rel)}
		if ownerPrivate {
			colTags = append(colTags, OwnerPrivateCaptureLabel)
		}
		colEv := Event{
			Envelope: EventEnvelope{
				ID: colID, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome,
				Tense: TenseNowcast, BackingKind: BackingEvents, InterventionMode: InterventionBaseline,
				CreatedAt: arrivedAt, JoinedEntities: normalizeIDs(append(append([]string{}, src.Mentions...), neighbor.SharedEntities...)),
				TopicTags: colTags,
			},
			Payload: &EventPayload{
				Collision: &CollisionSpec{
					CaptureSourceID: sourceID, TargetEventID: targetID, Relation: rel, Uncertainty: unc, Summary: summary,
				},
			},
		}
		if err := wm.RecordCollision(ctx, colEv); err != nil && !errors.Is(err, ErrAlreadyExists) {
			return CaptureIngestResult{}, err
		}
		collisions = append(collisions, colEv)
		uncertaintySum += unc
		relationCounts[rel]++
	}

	selfConfidence := 0.70
	if len(collisions) > 0 {
		meanUnc := uncertaintySum / float64(len(collisions))
		selfConfidence = clampCaptureUnit(1.0-meanUnc, 0.10, 0.95)
	}
	readJoined := append([]string{CaptureDeskEntityID, sourceID}, src.Mentions...)
	readTags := append([]string{CaptureCompressionTag}, eventTags...)
	compressionSummary := buildCaptureCompressionSummary(in, src, collisions, relationCounts, ownerPrivate)
	horizon := arrivedAt.Add(CaptureSelfScoreHorizon)

	readEv := Event{
		Envelope: EventEnvelope{
			ID: readEvID, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeForecast,
			Tense: TenseNowcast, BackingKind: BackingClaim, InterventionMode: InterventionBaseline,
			CreatedAt: arrivedAt, Horizon: horizon, JoinedEntities: normalizeIDs(readJoined), TopicTags: normalizeIDs(readTags),
		},
		Payload: &EventPayload{
			Claim: &ClaimSpec{Probability: selfConfidence, Horizon: horizon, TargetKind: CaptureCompressionTargetKind, Summary: compressionSummary},
		},
	}
	if err := wm.Call(ctx, readEv); err != nil && !errors.Is(err, ErrAlreadyExists) {
		return CaptureIngestResult{}, err
	}

	selfScoreEv := Event{
		Envelope: EventEnvelope{
			ID: selfScoreEvID, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeTrust,
			Tense: TenseNowcast, BackingKind: BackingEvents, InterventionMode: InterventionBaseline,
			CreatedAt: arrivedAt, JoinedEntities: []string{CaptureDeskEntityID, sourceID}, TopicTags: normalizeIDs(readTags),
		},
		Payload: &EventPayload{
			Score: &ScoreSpec{
				ForecastEventID: readEvID, Direction: ScoreCaptureSelf, ScorerEntityID: CaptureDeskEntityID,
				SubjectEntityID: CaptureDeskEntityID, Value: selfConfidence, ExpectedProb: &selfConfidence, Weight: 1.0,
				Notes: fmt.Sprintf("capture self-score: neighbors=%d collisions=%d confirms=%d adds=%d repeats=%d contradicts=%d",
					len(localRegion.Neighbors), len(collisions),
					relationCounts[CollisionConfirms], relationCounts[CollisionAdds],
					relationCounts[CollisionRepeats], relationCounts[CollisionContradicts]),
			},
		},
	}
	if err := wm.RecordScore(ctx, selfScoreEv); err != nil && !errors.Is(err, ErrAlreadyExists) {
		return CaptureIngestResult{}, err
	}

	index.putSource(src)
	if openedOutcome {
		index.putEvent(attachedEventID, openedOutcomeEv)
	}
	if _, hadBacking := preSnap.backing(sourceID); !hadBacking {
		index.putBacking(Backing{SourceID: sourceID, EventID: attachedEventID, AttachedAt: arrivedAt, AttachedBy: CaptureDeskEntityID})
	}
	for _, colEv := range collisions {
		index.putEvent(colEv.Envelope.ID, colEv)
	}
	index.putEvent(readEvID, readEv)
	index.putEvent(selfScoreEvID, selfScoreEv)

	return CaptureIngestResult{
		Source: src, LocalRegion: localRegion, AttachedEvent: attachedEventID, OpenedOutcome: openedOutcome,
		ReadEvent: readEv, SelfScoreEvent: selfScoreEv, Collisions: collisions, OwnerPrivate: ownerPrivate, Replayed: false,
	}, nil
}

func ensureCaptureEntityCached(ctx context.Context, wm *Store, snap snapStore, ent Entity) error {
	if snap != nil {
		if _, exists := snap.entity(ent.ID); exists {
			return nil
		}
	}
	if err := ensureCaptureEntity(ctx, wm, ent); err != nil {
		return err
	}
	if snap != nil {
		snap.setEntity(ent)
	}
	return nil
}

func ensureCaptureEntity(ctx context.Context, wm *Store, ent Entity) error {
	err := wm.PutEntity(ctx, ent)
	if errors.Is(err, ErrAlreadyExists) || errors.Is(err, ErrConflict) {
		return nil
	}
	return err
}

func pickOutcomeEventToAttach(snap snapReader, in CaptureIngestInput, src Source, region CaptureLocalRegion, ownerPrivate bool) string {
	if explicit := strings.TrimSpace(in.AttachOutcomeEventID); explicit != "" {
		if ev, ok := snap.event(explicit); ok &&
			ev.Envelope.BackingKind == BackingSources &&
			IsOwnerPrivateEvent(ev) == ownerPrivate {
			return explicit
		}
	}
	// Attach to the strongest matching source-backed outcome event in the local
	// region that matches owner-private status (never mixing private/shared!).
	for _, item := range region.Neighbors {
		ev := item.Event
		if ev.Envelope.BackingKind != BackingSources {
			continue
		}
		if IsOwnerPrivateEvent(ev) != ownerPrivate {
			continue
		}
		if len(item.SharedEntities) > 0 || item.VectorSimilarity >= defaultCaptureMinSimilarity {
			return ev.Envelope.ID
		}
	}
	return ""
}

func buildCaptureCompressionSummary(in CaptureIngestInput, src Source, collisions []Event, counts map[CollisionRelation]int, ownerPrivate bool) string {
	if ownerPrivate {
		return fmt.Sprintf("owner-private capture compression (redacted; entities=%d collisions=%d)", len(src.Mentions), len(collisions))
	}
	parts := []string{}
	if t := clipCaptureText(in.Title, 110); t != "" {
		parts = append(parts, t)
	}
	if s := clipCaptureText(in.Summary, 110); s != "" && s != strings.TrimSpace(in.Title) {
		parts = append(parts, s)
	}
	if len(parts) == 0 {
		parts = append(parts, src.ID)
	}
	if len(collisions) > 0 {
		parts = append(parts, fmt.Sprintf("collisions(confirms=%d adds=%d repeats=%d contradicts=%d)",
			counts[CollisionConfirms], counts[CollisionAdds], counts[CollisionRepeats], counts[CollisionContradicts]))
	}
	return clipCaptureText(strings.Join(parts, " | "), maxCaptureSummaryBytes)
}

// captureText is what classify reads of an arriving capture's own title and
// summary, the same for every neighbour.
type captureText struct {
	read     bool
	text     string
	tokens   map[string]bool
	polarity int
	refutes  bool
}

func (x *regionIndex) readCapture(text string) captureText {
	if !x.capture.read || x.capture.text != text {
		x.capture = captureText{read: true, text: text, tokens: captureContentTokens(text),
			polarity: captureTextPolarity(text), refutes: hasExplicitRefutation(text)}
	}
	return x.capture
}

// classify deterministically classifies how an arriving
// capture collides with one already-committed local-region event into one of
// the four ratified relations: confirms, adds, repeats, or contradicts.
func (x *regionIndex) classify(in CaptureIngestInput, src Source, neighbor NeighborhoodItem) (CollisionRelation, float64, string) {
	target := neighbor.Event
	capture := x.readCapture(strings.TrimSpace(in.Title + " " + in.Summary))
	captureTokens := capture.tokens

	indexed := x.target(target)
	targetTokens := indexed.tokens

	newEntities := differenceIDs(src.Mentions, indexed.entities)
	tokOverlap := tokenJaccard(captureTokens, targetTokens)

	// 1. Check for exact/near repeat (same doc_hash, same URL, or same publisher
	// with high overlap and zero new entities).
	if isRepeatOfTarget(x.snap, indexed.sourceIDs, in, src, target, tokOverlap, neighbor.VectorSimilarity, len(newEntities)) {
		unc := clampCaptureUnit(0.20-(tokOverlap*0.10), 0.10, 0.35)
		return CollisionRepeats, unc, formatCollisionSummary(CollisionRepeats, src, target, neighbor.SharedEntities, newEntities, in.Title)
	}

	// 2. Check for contradiction (explicit refutation or opposite polarity on
	// shared entities, or strongly opposing vector).
	if isContradictionOfTarget(capture, indexed.polarity, neighbor.VectorSimilarity) {
		unc := 0.30
		if len(neighbor.SharedEntities) >= 2 {
			unc = 0.20
		}
		return CollisionContradicts, unc, formatCollisionSummary(CollisionContradicts, src, target, neighbor.SharedEntities, newEntities, in.Title)
	}

	// 3. Check for confirmation:
	// - Forecast confirmed strictly post-call under Law L4 (sourceMatchesForecast)
	//   with aligned/non-conflicting polarity; OR
	// - Outcome event corroborated by a distinct independent publisher; OR
	// - Nowcast/past claim confirmed with strong token/vector overlap and no
	//   contradiction.
	if target.Envelope.Stroke == StrokeForecast {
		if sourceMatchesForecast(target, src) {
			unc := 0.25
			if len(neighbor.SharedEntities) >= 2 || tokOverlap >= 0.30 {
				unc = 0.15
			}
			return CollisionConfirms, unc, formatCollisionSummary(CollisionConfirms, src, target, neighbor.SharedEntities, newEntities, in.Title)
		}
	} else if target.Envelope.BackingKind == BackingSources {
		if hasDistinctPublisherOnOutcome(x.snap, indexed.sourceIDs, src.OriginPublisher) &&
			(tokOverlap >= 0.20 || neighbor.VectorSimilarity >= 0.65 || (len(neighbor.SharedEntities) > 0 && len(newEntities) == 0)) {
			unc := clampCaptureUnit(0.30-tokOverlap*0.15, 0.15, 0.45)
			return CollisionConfirms, unc, formatCollisionSummary(CollisionConfirms, src, target, neighbor.SharedEntities, newEntities, in.Title)
		}
	} else if tokOverlap >= 0.30 || neighbor.VectorSimilarity >= 0.70 || (len(neighbor.SharedEntities) > 0 && len(newEntities) == 0 && len(captureTokens) > 0 && len(targetTokens) > 0 && tokOverlap >= 0.20) {
		unc := clampCaptureUnit(0.30-tokOverlap*0.15, 0.15, 0.45)
		return CollisionConfirms, unc, formatCollisionSummary(CollisionConfirms, src, target, neighbor.SharedEntities, newEntities, in.Title)
	}

	// 4. Otherwise, capture adds new entities, context, or angle to the local region.
	unc := 0.45
	if len(neighbor.SharedEntities) == 0 && neighbor.VectorSimilarity < 0.60 {
		unc = 0.65
	} else if len(newEntities) > 0 {
		unc = 0.35
	}
	return CollisionAdds, unc, formatCollisionSummary(CollisionAdds, src, target, neighbor.SharedEntities, newEntities, in.Title)
}

func formatCollisionSummary(rel CollisionRelation, src Source, target Event, shared, added []string, title string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[%s] target=%s", rel, target.Envelope.ID)
	if src.OriginPublisher != "" {
		fmt.Fprintf(&b, " pub=%s", src.OriginPublisher)
	}
	if len(shared) > 0 {
		fmt.Fprintf(&b, " shared=%s", strings.Join(shared, ","))
	}
	if len(added) > 0 {
		fmt.Fprintf(&b, " new=%s", strings.Join(added, ","))
	}
	if t := clipCaptureText(title, 100); t != "" {
		fmt.Fprintf(&b, " | %s", t)
	}
	return clipCaptureText(b.String(), maxCaptureSummaryBytes)
}

func isRepeatOfTarget(snap snapReader, sourceIDs []string, in CaptureIngestInput, src Source, target Event, tokOverlap, vecSim float64, newEntityCount int) bool {
	docHash := strings.TrimSpace(in.DocHash)
	rawURL := strings.TrimSpace(in.URL)
	if target.Envelope.BackingKind == BackingSources && snap != nil {
		for _, sid := range sourceIDs {
			existing, ok := snap.source(sid)
			if !ok {
				continue
			}
			if docHash != "" && existing.Metadata["doc_hash"] == docHash {
				return true
			}
			if rawURL != "" && existing.Metadata["url"] == rawURL {
				return true
			}
			if src.OriginPublisher != "" && existing.OriginPublisher == src.OriginPublisher && newEntityCount == 0 && (tokOverlap >= 0.65 || vecSim >= 0.92) {
				return true
			}
		}
	}
	if newEntityCount == 0 && (tokOverlap >= 0.78 || vecSim >= 0.95) {
		return true
	}
	return false
}

func hasDistinctPublisherOnOutcome(snap snapReader, sourceIDs []string, newPub string) bool {
	newPub = strings.ToLower(strings.TrimSpace(newPub))
	if snap == nil || newPub == "" {
		return false
	}
	hasAny := false
	for _, sid := range sourceIDs {
		existing, ok := snap.source(sid)
		if !ok {
			continue
		}
		ep := strings.ToLower(strings.TrimSpace(existing.OriginPublisher))
		if ep == "" {
			continue
		}
		hasAny = true
		if ep == newPub {
			return false
		}
	}
	return hasAny
}

var (
	negationCues = map[string]bool{
		"denied": true, "denies": true, "deny": true,
		"false": true, "falsified": true, "debunked": true, "debunks": true,
		"retracted": true, "retracts": true, "contradicts": true, "contradicted": true,
		"refuted": true, "refutes": true, "rejected": true, "rejects": true,
		"cancelled": true, "canceled": true, "aborted": true, "halted": true,
		"failed": true, "fails": true, "collapsed": true, "collapses": true,
		"reversed": true, "overturned": true, "dismissed": true, "never": true,
	}
	explicitRefutationCues = map[string]bool{
		"denied": true, "denies": true, "false": true, "falsified": true,
		"debunked": true, "debunks": true, "retracted": true, "contradicts": true,
		"contradicted": true, "refuted": true, "refutes": true, "overturned": true,
	}
	negationPhrases = []string{"not true", "no longer", "did not", "will not", "does not", "has not", "won't", "didn't", "cannot"}
	affirmativeCues = map[string]bool{
		"confirmed": true, "confirms": true, "approved": true, "approves": true,
		"passed": true, "signed": true, "opened": true, "reopened": true,
		"launched": true, "completed": true, "succeeded": true, "agreed": true,
		"ratified": true, "enacted": true, "verified": true, "announced": true,
	}
)

func captureTextPolarity(text string) int {
	lower := strings.ToLower(text)
	for _, phrase := range negationPhrases {
		if strings.Contains(lower, phrase) {
			return -1
		}
	}
	negHits, posHits := 0, 0
	for _, tok := range splitLowerWords(lower) {
		if negationCues[tok] {
			negHits++
		}
		if affirmativeCues[tok] {
			posHits++
		}
	}
	if negHits > posHits {
		return -1
	}
	if posHits > negHits {
		return 1
	}
	return 0
}

func hasExplicitRefutation(text string) bool {
	lower := strings.ToLower(text)
	for _, phrase := range negationPhrases {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	for _, tok := range splitLowerWords(lower) {
		if explicitRefutationCues[tok] {
			return true
		}
	}
	return false
}

func targetTextPolarity(target Event, targetText string) int {
	if pol := captureTextPolarity(targetText); pol != 0 {
		return pol
	}
	if target.Envelope.Stroke == StrokeForecast && target.Payload != nil && target.Payload.Claim != nil {
		if target.Payload.Claim.Probability >= 0.60 {
			return 1
		}
		if target.Payload.Claim.Probability <= 0.40 {
			return -1
		}
	}
	return 0
}

func isContradictionOfTarget(capture captureText, targetPol int, vecSim float64) bool {
	if vecSim <= -0.25 {
		return true
	}
	if capture.polarity != 0 && targetPol != 0 && capture.polarity != targetPol {
		return true
	}
	if capture.refutes && targetPol >= 0 {
		return true
	}
	return false
}

// TextureCaptureScoreInput describes one Texture (or other external desk)
// ground-truth evaluation of the capture desk's compression against raw text.
type TextureCaptureScoreInput struct {
	ScorerDeskID string    // MUST be non-empty and != CaptureDeskEntityID (Law L8)
	CaptureID    string    // capture whose compression is being scored
	RawText      string    // raw capture text read by Texture (ground-truth anchor)
	RawVerified  bool      // set true only when caller verified raw text externally and supplies Score
	Score        *float64  // optional explicit fidelity score in [0,1]; computed mechanically if nil
	Weight       float64   // optional weight (default 1.0)
	Notes        string    // optional extra notes
	AuditKey     string    // deterministic key for idempotency (e.g. runID or callID; defaults to "default")
	ScoredAt     time.Time // timestamp (defaults to time.Now().UTC())
	OwnerPrivate bool      // if true, notes never embed raw text excerpts
}

// EvaluateCaptureCompressionAgainstRaw scores a capture compression summary and
// claimed entity list against the underlying raw capture text in [0, 1].
func EvaluateCaptureCompressionAgainstRaw(compressedSummary string, claimedEntities []string, rawText string) (float64, string) {
	rawTokens := captureContentTokens(rawText)
	if len(rawTokens) == 0 {
		return 0.0, "empty_raw_text"
	}
	rawLower := strings.ToLower(rawText)

	// 1. Entity grounding: what fraction of capture-claimed world entities
	// appear in the raw text (ignoring structural desk:/capture: tags).
	entityHits, entityTotal := 0, 0
	for _, ent := range claimedEntities {
		e := strings.TrimSpace(ent)
		if e == "" || strings.HasPrefix(e, "desk:") || strings.HasPrefix(e, "capture:") || strings.HasPrefix(e, "outlet:") {
			continue
		}
		label := e
		if _, after, ok := strings.Cut(e, ":"); ok && after != "" {
			label = after
		}
		label = strings.ToLower(strings.ReplaceAll(label, "_", " "))
		label = strings.ReplaceAll(label, "-", " ")
		label = strings.TrimSpace(label)
		if label == "" {
			continue
		}
		entityTotal++
		if strings.Contains(rawLower, label) {
			entityHits++
		} else {
			// Fall back to token-level presence for multi-word names.
			etoks := captureContentTokens(label)
			matched := 0
			for tok := range etoks {
				if rawTokens[tok] {
					matched++
				}
			}
			if len(etoks) > 0 && matched*2 >= len(etoks) {
				entityHits++
			}
		}
	}
	entityGrounding := 1.0
	if entityTotal > 0 {
		entityGrounding = float64(entityHits) / float64(entityTotal)
	}

	// 2. Lexical fidelity: what fraction of non-structural summary tokens are
	// grounded in the raw capture text (detects hallucinated summary drift).
	summaryText := compressedSummary
	if idx := strings.Index(summaryText, "collisions("); idx >= 0 {
		summaryText = summaryText[:idx]
	}
	sumTokens := captureContentTokens(summaryText)
	tokenFidelity := 0.0
	if len(sumTokens) > 0 {
		hits := 0
		for tok := range sumTokens {
			if rawTokens[tok] {
				hits++
			}
		}
		tokenFidelity = float64(hits) / float64(len(sumTokens))
	}

	// 3. Lead coverage: how well the summary + entities cover the raw lead text.
	lead := truncateUTF8Bytes(rawText, CaptureRawLeadWindowBytes)
	leadTokens := captureContentTokens(lead)
	compTokens := make(map[string]bool, len(sumTokens)+entityTotal)
	for tok := range sumTokens {
		compTokens[tok] = true
	}
	for _, ent := range claimedEntities {
		if _, after, ok := strings.Cut(ent, ":"); ok && after != "" {
			for tok := range captureContentTokens(after) {
				compTokens[tok] = true
			}
		}
	}
	leadCoverage := 0.0
	if len(leadTokens) > 0 {
		hits := 0
		for tok := range leadTokens {
			if compTokens[tok] {
				hits++
			}
		}
		// Reaching >= 50% of lead content words counts as full summary coverage.
		leadCoverage = math.Min(1.0, (float64(hits)/float64(len(leadTokens)))*2.0)
	}

	var score float64
	if entityTotal > 0 {
		score = 0.45*tokenFidelity + 0.35*entityGrounding + 0.20*leadCoverage
	} else {
		score = 0.70*tokenFidelity + 0.30*leadCoverage
	}
	score = clampCaptureUnit(score, 0.0, 1.0)
	notes := fmt.Sprintf("raw_audit entity_grounding=%.2f(%d/%d) token_fidelity=%.2f lead_coverage=%.2f",
		entityGrounding, entityHits, entityTotal, tokenFidelity, leadCoverage)
	return score, notes
}

// RecordTextureCaptureScore records an external ScoreTextureVsCapture score
// authored by a Texture (or other external) desk after verifying a capture's
// compression against its raw text (spec §3.2, R29, R50, Law L8).
func RecordTextureCaptureScore(ctx context.Context, wm *Store, in TextureCaptureScoreInput) (Event, error) {
	if wm == nil {
		return Event{}, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	snap, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		return Event{}, err
	}
	defer release()
	return recordTextureCaptureScoreWithSnapshot(ctx, wm, snap, release, in)
}

// RecordTextureCaptureScoresBatch records a batch of external
// ScoreTextureVsCapture scores over ONE shared snapshot and ONE atomic
// PutBatchConditional transaction (falling back per-item only on concurrent
// ErrConflict).
func RecordTextureCaptureScoresBatch(ctx context.Context, wm *Store, inputs []TextureCaptureScoreInput) ([]Event, error) {
	if wm == nil {
		return nil, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	if err := wm.checkReady(); err != nil {
		return nil, err
	}
	if len(inputs) == 0 {
		return nil, nil
	}
	base, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	snap := newStagingSnapshot(base)
	batch := newCaptureCommitBatch()
	events := make([]Event, 0, len(inputs))
	var stagedInputs []TextureCaptureScoreInput
	var errs []error
	for _, in := range inputs {
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}
		ev, staged, err := stageTextureCaptureScore(wm, snap, batch, in)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		events = append(events, ev)
		if staged {
			stagedInputs = append(stagedInputs, in)
		}
	}
	release()
	if batch.len() > 0 {
		if err := batch.commit(ctx, wm); err != nil {
			if errors.Is(err, ErrConflict) {
				// One reload serves every item: if it fails, nothing more is
				// written. The overlay holds what the items before wrote.
				fresh, releaseFresh, snapErr := wm.AcquireSharedSnapshot(ctx)
				if snapErr != nil {
					return events, errors.Join(append(errs, snapErr)...)
				}
				defer releaseFresh()
				plans := make([]textureScorePlan, len(stagedInputs))
				planErrs := make([]error, len(stagedInputs))
				for i, in := range stagedInputs {
					plans[i], planErrs[i] = planTextureCaptureScore(fresh, in)
				}
				releaseFresh()
				events = events[:0]
				scorers := make(map[string]bool) // created by an earlier item
				for i, plan := range plans {
					if planErrs[i] != nil {
						errs = append(errs, planErrs[i])
						continue
					}
					if plan.scorer != nil && scorers[plan.scorer.ID] {
						plan.scorer = nil
					}
					ev, itemErr := writeTextureCaptureScore(ctx, wm, plan)
					if itemErr != nil {
						errs = append(errs, itemErr)
						continue
					}
					if plan.scorer != nil {
						scorers[plan.scorer.ID] = true
					}
					events = append(events, ev)
				}
			} else {
				errs = append(errs, err)
			}
		}
	}
	return events, errors.Join(errs...)
}

func stageTextureCaptureScore(wm *Store, snap snapStore, batch *captureCommitBatch, in TextureCaptureScoreInput) (Event, bool, error) {
	scorerID := strings.TrimSpace(in.ScorerDeskID)
	captureID := strings.TrimSpace(in.CaptureID)
	if scorerID == "" || captureID == "" {
		return Event{}, false, fmt.Errorf("%w: scorer_desk_id and capture_id are required", ErrInvalidInput)
	}
	if scorerID == CaptureDeskEntityID {
		return Event{}, false, fmt.Errorf("%w: %s cannot write external %s score on itself (Law L8)", ErrInvalidInput, CaptureDeskEntityID, ScoreTextureVsCapture)
	}
	if strings.TrimSpace(in.RawText) == "" && !in.RawVerified {
		return Event{}, false, fmt.Errorf("%w: raw capture text is required to score capture compression (raw reads must stay > 0)", ErrInvalidInput)
	}

	readEvID := CaptureReadEventID(captureID)
	readEv, ok := snap.event(readEvID)
	if !ok {
		return Event{}, false, fmt.Errorf("%w: capture compression event %s", ErrNotFound, readEvID)
	}

	src, hasSrc := snap.source(CaptureSourceID(captureID))
	ownerPrivate := in.OwnerPrivate || IsOwnerPrivateEvent(readEv) || (hasSrc && IsOwnerPrivateSource(src))

	var scoreVal float64
	var evalNotes string
	if in.Score != nil {
		if !validProb(*in.Score) {
			return Event{}, false, fmt.Errorf("%w: score must be in [0,1]", ErrInvalidInput)
		}
		scoreVal = *in.Score
		evalNotes = "raw_audit explicit"
	} else {
		if ownerPrivate {
			return Event{}, false, fmt.Errorf("%w: %w: capture %s", ErrInvalidInput, ErrOwnerPrivateRedacted, captureID)
		}
		summary := ""
		if readEv.Payload != nil && readEv.Payload.Claim != nil {
			summary = readEv.Payload.Claim.Summary
		}
		var entities []string
		if hasSrc {
			entities = src.Mentions
		} else {
			entities = readEv.Envelope.JoinedEntities
		}
		scoreVal, evalNotes = EvaluateCaptureCompressionAgainstRaw(summary, entities, in.RawText)
	}

	notes := evalNotes
	if ownerPrivate {
		notes = clipCaptureText(evalNotes+" | owner_private", maxCaptureSummaryBytes)
	} else if extra := strings.TrimSpace(in.Notes); extra != "" {
		notes = clipCaptureText(evalNotes+" | "+extra, maxCaptureSummaryBytes)
	}

	weight := in.Weight
	if weight <= 0 {
		weight = 1.0
	}
	scoredAt := in.ScoredAt.UTC()
	if scoredAt.IsZero() {
		scoredAt = time.Now().UTC()
	}
	auditKey := strings.TrimSpace(in.AuditKey)
	if auditKey == "" {
		auditKey = "default"
	}

	scoreEvID := TextureCaptureScoreEventID(scorerID, captureID, auditKey)
	if existing, exists := snap.event(scoreEvID); exists {
		return existing, false, nil
	}

	if err := batch.addEntity(wm, snap, Entity{
		ID:        scorerID,
		Kind:      EntityDesk,
		Label:     scorerID,
		CreatedAt: scoredAt,
	}); err != nil {
		return Event{}, false, err
	}

	tags := []string{"capture:raw_audit"}
	if ownerPrivate {
		tags = append(tags, OwnerPrivateCaptureLabel)
	}

	scoreEv := Event{
		Envelope: EventEnvelope{
			ID:               scoreEvID,
			AuthorEntityID:   scorerID,
			Stroke:           StrokeTrust,
			Tense:            TenseNowcast,
			BackingKind:      BackingEvents,
			InterventionMode: InterventionBaseline,
			CreatedAt:        scoredAt,
			JoinedEntities:   []string{scorerID, CaptureDeskEntityID, CaptureSourceID(captureID)},
			TopicTags:        tags,
		},
		Payload: &EventPayload{
			Score: &ScoreSpec{
				ForecastEventID: readEvID,
				Direction:       ScoreTextureVsCapture,
				ScorerEntityID:  scorerID,
				SubjectEntityID: CaptureDeskEntityID,
				Value:           scoreVal,
				ObservedOutcome: &scoreVal,
				Weight:          weight,
				Notes:           notes,
			},
		},
	}
	prepared, err := batch.addEventWithCitation(wm, scoreEv, Citation{
		FromEventID:    scoreEvID,
		ToEventID:      readEvID,
		Kind:           CiteScoreOf,
		CreatedAt:      scoredAt,
		AuthorEntityID: scorerID,
	})
	if err != nil {
		return Event{}, false, err
	}
	snap.setEvent(scoreEvID, prepared)
	return prepared, true, nil
}

// ErrOwnerPrivateRedacted indicates that automatic compression scoring was
// skipped because the capture compression summary is redacted as owner-private
// and no explicit caller-supplied score was provided.
var ErrOwnerPrivateRedacted = errors.New("worldmachine: owner-private capture compression is redacted; explicit score required")

// release lets go of snap once everything needed from it has been read, so the
// writes below update the cached maps in place.
func recordTextureCaptureScoreWithSnapshot(ctx context.Context, wm *Store, snap snapReader, release func(), in TextureCaptureScoreInput) (Event, error) {
	plan, err := planTextureCaptureScore(snap, in)
	if err != nil {
		return Event{}, err
	}
	release()
	return writeTextureCaptureScore(ctx, wm, plan)
}

// textureScorePlan is one score ready to write, holding nothing of the snapshot
// it was read from.
type textureScorePlan struct {
	event  Event
	stored bool    // event is already stored: nothing to write
	scorer *Entity // the scorer desk, when the snapshot lacked it
}

// planTextureCaptureScore validates in against snap and writes nothing.
func planTextureCaptureScore(snap snapReader, in TextureCaptureScoreInput) (textureScorePlan, error) {
	var none textureScorePlan
	scorerID := strings.TrimSpace(in.ScorerDeskID)
	captureID := strings.TrimSpace(in.CaptureID)
	if scorerID == "" || captureID == "" {
		return none, fmt.Errorf("%w: scorer_desk_id and capture_id are required", ErrInvalidInput)
	}
	// Law L8: capture desk can NEVER write an external ScoreTextureVsCapture score on itself.
	if scorerID == CaptureDeskEntityID {
		return none, fmt.Errorf("%w: %s cannot write external %s score on itself (Law L8)", ErrInvalidInput, CaptureDeskEntityID, ScoreTextureVsCapture)
	}
	if strings.TrimSpace(in.RawText) == "" && !in.RawVerified {
		return none, fmt.Errorf("%w: raw capture text is required to score capture compression (raw reads must stay > 0)", ErrInvalidInput)
	}

	readEvID := CaptureReadEventID(captureID)
	readEv, ok := snap.event(readEvID)
	if !ok {
		return none, fmt.Errorf("%w: capture compression event %s", ErrNotFound, readEvID)
	}

	src, hasSrc := snap.source(CaptureSourceID(captureID))
	// Compute ownerPrivate BEFORE scoring and BEFORE formatting notes so a
	// redacted placeholder summary is NEVER graded against raw text and notes
	// can never leak private context even if caller left in.OwnerPrivate false.
	ownerPrivate := in.OwnerPrivate || IsOwnerPrivateEvent(readEv) || (hasSrc && IsOwnerPrivateSource(src))

	var scoreVal float64
	var evalNotes string
	if in.Score != nil {
		if !validProb(*in.Score) {
			return none, fmt.Errorf("%w: score must be in [0,1]", ErrInvalidInput)
		}
		scoreVal = *in.Score
		evalNotes = "raw_audit explicit"
	} else {
		if ownerPrivate {
			return none, fmt.Errorf("%w: %w: capture %s", ErrInvalidInput, ErrOwnerPrivateRedacted, captureID)
		}
		summary := ""
		if readEv.Payload != nil && readEv.Payload.Claim != nil {
			summary = readEv.Payload.Claim.Summary
		}
		var entities []string
		if hasSrc {
			entities = src.Mentions
		} else {
			entities = readEv.Envelope.JoinedEntities
		}
		scoreVal, evalNotes = EvaluateCaptureCompressionAgainstRaw(summary, entities, in.RawText)
	}

	notes := evalNotes
	if ownerPrivate {
		notes = clipCaptureText(evalNotes+" | owner_private", maxCaptureSummaryBytes)
	} else if extra := strings.TrimSpace(in.Notes); extra != "" {
		notes = clipCaptureText(evalNotes+" | "+extra, maxCaptureSummaryBytes)
	}

	weight := in.Weight
	if weight <= 0 {
		weight = 1.0
	}
	scoredAt := in.ScoredAt.UTC()
	if scoredAt.IsZero() {
		scoredAt = time.Now().UTC()
	}
	auditKey := strings.TrimSpace(in.AuditKey)
	if auditKey == "" {
		auditKey = "default"
	}

	scoreEvID := TextureCaptureScoreEventID(scorerID, captureID, auditKey)
	if existing, exists := snap.event(scoreEvID); exists {
		return textureScorePlan{event: existing, stored: true}, nil
	}

	var scorer *Entity
	if _, exists := snap.entity(scorerID); !exists {
		scorer = &Entity{ID: scorerID, Kind: EntityDesk, Label: scorerID, CreatedAt: scoredAt}
	}

	tags := []string{"capture:raw_audit"}
	if ownerPrivate {
		tags = append(tags, OwnerPrivateCaptureLabel)
	}

	scoreEv := Event{
		Envelope: EventEnvelope{
			ID:               scoreEvID,
			AuthorEntityID:   scorerID,
			Stroke:           StrokeTrust,
			Tense:            TenseNowcast,
			BackingKind:      BackingEvents,
			InterventionMode: InterventionBaseline,
			CreatedAt:        scoredAt,
			JoinedEntities:   []string{scorerID, CaptureDeskEntityID, CaptureSourceID(captureID)},
			TopicTags:        tags,
		},
		Payload: &EventPayload{
			Score: &ScoreSpec{
				ForecastEventID: readEvID,
				Direction:       ScoreTextureVsCapture,
				ScorerEntityID:  scorerID,
				SubjectEntityID: CaptureDeskEntityID,
				Value:           scoreVal,
				ObservedOutcome: &scoreVal,
				Weight:          weight,
				Notes:           notes,
			},
		},
	}
	return textureScorePlan{event: scoreEv, scorer: scorer}, nil
}

func writeTextureCaptureScore(ctx context.Context, wm *Store, plan textureScorePlan) (Event, error) {
	if plan.stored {
		return plan.event, nil
	}
	if plan.scorer != nil {
		if err := ensureCaptureEntity(ctx, wm, *plan.scorer); err != nil {
			return Event{}, err
		}
	}
	if err := wm.RecordScore(ctx, plan.event); err != nil && !errors.Is(err, ErrAlreadyExists) {
		return Event{}, err
	}
	return plan.event, nil
}

// CaptureCompressionTrustSummary is the pure read-only compression-quality
// summary for desk:capture, combining SourceTrust(truster, "desk:capture"),
// self-vs-external score difference (R37), raw-read audit ratio, and the
// strictly positive recommended raw-read share (>= CaptureRawReadFloor > 0).
type CaptureCompressionTrustSummary struct {
	TrusterEntityID     string                    `json:"truster_entity_id"`
	CaptureDeskEntityID string                    `json:"capture_desk_entity_id"`
	Trust               TrustEstimate             `json:"trust"`
	CompressedCaptures  int                       `json:"compressed_captures"`
	RawAuditedCaptures  int                       `json:"raw_audited_captures"`
	AuditCount          int                       `json:"audit_count"`
	RawReadAuditRatio   float64                   `json:"raw_read_audit_ratio"`
	RawReadFloor        float64                   `json:"raw_read_floor"`
	RecommendedRawShare float64                   `json:"recommended_raw_share"`
	MeanSelfScore       float64                   `json:"mean_self_score"`
	MeanExternalScore   float64                   `json:"mean_external_score"`
	MeanSelfExtDiff     float64                   `json:"mean_self_ext_diff"`
	DiffCount           int                       `json:"diff_count"`
	CollisionCounts     map[CollisionRelation]int `json:"collision_counts,omitempty"`
}

// CaptureCompressionTrust computes the pure read-only compression-quality
// summary for desk:capture from snap (Laws L1 & L5). When trusterEntityID is
// empty it defaults to CorpusEntityID ("corpus:choir").
func CaptureCompressionTrust(snap *Snapshot, trusterEntityID string) CaptureCompressionTrustSummary {
	truster := strings.TrimSpace(trusterEntityID)
	if truster == "" {
		truster = CorpusEntityID
	}
	if truster == CorpusEntityID {
		if d := snap.derivedFor(); d != nil {
			return d.getCaptureTrust(snap)
		}
	}
	return computeCaptureCompressionTrust(snap, truster)
}

func computeCaptureCompressionTrust(snap *Snapshot, truster string) CaptureCompressionTrustSummary {
	isCorpus := truster == CorpusEntityID
	out := CaptureCompressionTrustSummary{
		TrusterEntityID:     truster,
		CaptureDeskEntityID: CaptureDeskEntityID,
		Trust:               SourceTrust(snap, truster, CaptureDeskEntityID),
		RawReadFloor:        CaptureRawReadFloor,
		RecommendedRawShare: DefaultCaptureRawReadShare,
		CollisionCounts:     map[CollisionRelation]int{},
	}
	if snap == nil {
		return out
	}

	compressionEvents := make(map[string]struct{})
	for id, ev := range snap.Events {
		if ev.Envelope.AuthorEntityID != CaptureDeskEntityID {
			continue
		}
		// N5: never leak owner-private capture counts or collisions into
		// corpus-level public summaries (frames / WorldView).
		if isCorpus && IsOwnerPrivateEvent(ev) {
			continue
		}
		if ev.Payload != nil && ev.Payload.Collision != nil {
			out.CollisionCounts[ev.Payload.Collision.Relation]++
			continue
		}
		if ev.Envelope.Stroke == StrokeForecast &&
			ev.Payload != nil && ev.Payload.Claim != nil &&
			ev.Payload.Claim.TargetKind == CaptureCompressionTargetKind {
			compressionEvents[id] = struct{}{}
		}
	}
	out.CompressedCaptures = len(compressionEvents)

	type compScoreAcc struct {
		selfSum, selfW float64
		extSum, extW   float64
		selfCount      int
		extCount       int
	}
	byForecast := make(map[string]*compScoreAcc, len(compressionEvents))
	auditedForecasts := make(map[string]bool)
	var extSum float64
	for _, ev := range latestValidatedScores(snap) {
		if isCorpus && IsOwnerPrivateEvent(ev) {
			continue
		}
		sc := ev.Payload.Score
		if _, isComp := compressionEvents[sc.ForecastEventID]; !isComp {
			continue
		}
		acc := byForecast[sc.ForecastEventID]
		if acc == nil {
			acc = &compScoreAcc{}
			byForecast[sc.ForecastEventID] = acc
		}
		w := sc.Weight
		if w <= 0 {
			w = 1.0
		}
		if sc.Direction == ScoreSelf {
			acc.selfSum += sc.Value * w
			acc.selfW += w
			acc.selfCount++
		} else if sc.Direction.IsExternal() {
			acc.extSum += sc.Value * w
			acc.extW += w
			acc.extCount++
		}
		if sc.Direction != ScoreTextureVsCapture || sc.SubjectEntityID != CaptureDeskEntityID {
			continue
		}
		if !isCorpus && ev.Envelope.AuthorEntityID != truster {
			continue
		}
		auditedForecasts[sc.ForecastEventID] = true
		out.AuditCount++
		extSum += sc.Value
	}
	out.RawAuditedCaptures = len(auditedForecasts)
	if out.AuditCount > 0 {
		out.MeanExternalScore = extSum / float64(out.AuditCount)
	}
	if out.CompressedCaptures > 0 {
		out.RawReadAuditRatio = float64(out.RawAuditedCaptures) / float64(out.CompressedCaptures)
	}

	var selfSum, diffSum float64
	selfCount := 0
	for _, acc := range byForecast {
		if acc.selfCount > 0 && acc.selfW > 0 {
			selfMean := acc.selfSum / acc.selfW
			selfSum += selfMean
			selfCount++
			if acc.extCount > 0 && acc.extW > 0 {
				extMean := acc.extSum / acc.extW
				diffSum += selfMean - extMean
				out.DiffCount++
			}
		}
	}
	if selfCount > 0 {
		out.MeanSelfScore = selfSum / float64(selfCount)
	}
	if out.DiffCount > 0 {
		out.MeanSelfExtDiff = diffSum / float64(out.DiffCount)
	}
	out.RecommendedRawShare = RecommendedRawReadShare(out)
	return out
}

// RecommendedRawReadShare computes the recommended Texture raw-read share from
// CaptureCompressionTrustSummary. It ALWAYS returns a finite value in
// [CaptureRawReadFloor, 1.0] (strictly > 0, never hitting zero).
func RecommendedRawReadShare(summary CaptureCompressionTrustSummary) float64 {
	if summary.AuditCount <= 0 || summary.Trust.NTooSmall {
		if summary.AuditCount > 0 && !math.IsNaN(summary.MeanExternalScore) && summary.MeanExternalScore < 0.50 {
			return 0.50
		}
		return ClampRawReadShare(DefaultCaptureRawReadShare)
	}
	// Higher external accuracy + small self-vs-external optimism gap dials raw
	// reads down smoothly toward CaptureRawReadFloor, NEVER below it.
	acc := clampCaptureUnit(summary.Trust.MeanAccuracy, 0.0, 1.0)
	var overconfidence float64
	switch {
	case math.IsNaN(summary.MeanSelfExtDiff) || math.IsInf(summary.MeanSelfExtDiff, -1):
		overconfidence = 0.0
	case math.IsInf(summary.MeanSelfExtDiff, 1):
		return 1.0
	default:
		overconfidence = math.Max(0.0, summary.MeanSelfExtDiff)
	}
	target := 1.0 - 0.85*acc + 0.50*overconfidence
	return ClampRawReadShare(target)
}

// CaptureCollisionsForSource returns all recorded collision events for
// captureID sorted deterministically by event ID. Owner-private collision
// events are excluded unless includeOwnerPrivate is true.
func CaptureCollisionsForSource(snap *Snapshot, captureID string, includeOwnerPrivate bool) []Event {
	return captureCollisionsForSource(snap, captureID, includeOwnerPrivate)
}

func captureCollisionsForSource(snap snapReader, captureID string, includeOwnerPrivate bool) []Event {
	sourceID := CaptureSourceID(captureID)
	var out []Event
	snap.eachEvent(func(_ string, ev Event) {
		if ev.Payload == nil || ev.Payload.Collision == nil ||
			ev.Payload.Collision.CaptureSourceID != sourceID {
			return
		}
		if !includeOwnerPrivate && IsOwnerPrivateEvent(ev) {
			return
		}
		out = append(out, ev)
	})
	sort.Slice(out, func(i, j int) bool {
		return out[i].Envelope.ID < out[j].Envelope.ID
	})
	return out
}

// CaptureCollisionsForTarget returns all recorded collision events pointing to
// targetEventID sorted deterministically by event ID. Owner-private collision
// events are excluded unless includeOwnerPrivate is true.
func CaptureCollisionsForTarget(snap *Snapshot, targetEventID string, includeOwnerPrivate bool) []Event {
	if snap == nil {
		return nil
	}
	targetEventID = strings.TrimSpace(targetEventID)
	var out []Event
	for _, ev := range snap.Events {
		if ev.Payload == nil || ev.Payload.Collision == nil {
			continue
		}
		if ev.Payload.Collision.TargetEventID != targetEventID {
			continue
		}
		if !includeOwnerPrivate && IsOwnerPrivateEvent(ev) {
			continue
		}
		out = append(out, ev)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Envelope.ID < out[j].Envelope.ID
	})
	return out
}

// Small text/set helpers local to capture compression & evaluation.

func clampCaptureUnit(v, lo, hi float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

func clipCaptureText(s string, maxLen int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if maxLen <= 0 || len(s) <= maxLen {
		return s
	}
	return strings.TrimSpace(truncateUTF8Bytes(s, maxLen))
}

// differenceIDs is normalizeIDs of the members of a that are not in b.
func differenceIDs(a, b []string) []string {
	if len(a) == 0 {
		return nil
	}
	var set map[string]struct{}
	if !slices.IsSorted(b) {
		set = make(map[string]struct{}, len(b))
		for _, x := range b {
			set[x] = struct{}{}
		}
	}
	var out []string
	normal := true
	for _, x := range a {
		var found bool
		if set != nil {
			_, found = set[x]
		} else {
			_, found = slices.BinarySearch(b, x)
		}
		if found {
			continue
		}
		if out == nil {
			out = make([]string, 0, len(a))
		}
		normal = normal && x != "" && x == strings.TrimSpace(x) && (len(out) == 0 || out[len(out)-1] < x)
		out = append(out, x)
	}
	if normal {
		return out
	}
	return normalizeIDs(out)
}

var captureStopwords = map[string]bool{
	"the": true, "and": true, "for": true, "that": true, "with": true, "from": true,
	"this": true, "have": true, "has": true, "had": true, "were": true, "was": true,
	"are": true, "been": true, "will": true, "would": true, "could": true, "should": true,
	"into": true, "over": true, "after": true, "before": true, "about": true, "their": true,
	"there": true, "they": true, "them": true, "its": true, "our": true, "your": true,
	"said": true, "says": true, "say": true, "also": true, "more": true, "than": true,
	"when": true, "where": true, "which": true, "while": true, "what": true, "who": true,
	"new": true, "out": true, "all": true, "any": true, "but": true, "not": true,
}

func splitLowerWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

func captureContentTokens(s string) map[string]bool {
	out := make(map[string]bool)
	for _, w := range splitLowerWords(s) {
		if len(w) < 3 || captureStopwords[w] {
			continue
		}
		out[w] = true
	}
	return out
}

// contentTokenList is captureContentTokens as a sorted list, which is what a
// cached target keeps.
func contentTokenList(s string) []string {
	var out []string
	for _, w := range splitLowerWords(s) {
		if len(w) < 3 || captureStopwords[w] {
			continue
		}
		out = append(out, w)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// tokenJaccard is the Jaccard index of a and the distinct tokens b.
func tokenJaccard(a map[string]bool, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for _, k := range b {
		if a[k] {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union <= 0 {
		return 0
	}
	return float64(inter) / float64(union)
}
