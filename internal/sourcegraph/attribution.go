package sourcegraph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/outlet"
	"github.com/yusefmosiah/go-choir/internal/sources"
)

// Attribution is the writer of G2a (docs/design/graph-attribution-edges-2026-12-09.md).
// On each NEW capture the corpus service writes, from the capture's own item
// and the registry row alone (no model, no page text), a write-once
// resolution object that records what the host computed from the address and
// the source id the guest supplied; owner-scoped source and publisher nodes;
// and the relayed_by and published_by edges from the capture to them.
// Nothing written here counts toward any score (the basis is
// host_computed_from_guest_address: the guest chose the address).
//
// The writer can never fail or slow a capture: every error is logged and
// counted (AttributionFailureCounts) and the capture is written as it would be
// without the writer. The work is bounded: at most 8 statements (a retry after a
// crash past the resolution: resolution insert and read, two node inserts and
// reads, two edges; 5 for a fresh resolved capture of a registered source, 7
// when both nodes exist), no retry, and one 2 second deadline of its own
// (attributionDeadline), after which the capture is written on the parent
// context. A panic is recovered. A deadline is not a limit on calls.

const (
	// AttributionObjectKind is the resolution of one capture.
	AttributionObjectKind objectgraph.ObjectKind = "choir.attribution"
	// AttributionNodeObjectKind is a source or publisher node of one owner.
	AttributionNodeObjectKind objectgraph.ObjectKind = "choir.attribution_node"
	// EdgeRelayedBy runs from a capture to the node of the registered source that carried it.
	EdgeRelayedBy objectgraph.EdgeKind = "relayed_by"
	// EdgePublishedBy runs from a capture to the node of the publisher its address resolves to.
	EdgePublishedBy objectgraph.EdgeKind = "published_by"
)

// AttributionBasis says how the key was decided: by the host, from an address
// the guest supplied.
const AttributionBasis = "host_computed_from_guest_address"

// AttributionRollbackSQL are the statements a person runs to remove every row
// the writer wrote (after a revert, if the rows are unwanted). They touch only
// the two edge kinds and the two object kinds, for every owner. Nothing a
// capture needs is in them.
var AttributionRollbackSQL = []string{
	`DELETE FROM og_edges WHERE kind IN ('relayed_by','published_by')`,
	`DELETE FROM og_objects WHERE object_kind IN ('choir.attribution','choir.attribution_node')`,
}

// CountNotAttributedSQL is the read-only count of an owner's captures with no
// resolution (the argument is the owner id): the honest count of "no attribution
// yet", which includes every capture written before the writer and every
// capture a batch skipped after a failure or a spent budget; a capture deleted
// in place (tombstoned) is not counted. Nothing backfills them.
const CountNotAttributedSQL = `SELECT COUNT(*) FROM og_objects c WHERE c.object_kind = 'choir.web_capture' AND c.owner_id = ? AND NOT c.tombstone
	AND NOT EXISTS (SELECT 1 FROM og_objects a WHERE a.object_kind = 'choir.attribution' AND a.owner_id = c.owner_id
		AND (a.metadata::jsonb)->>'capture_id' = c.canonical_id)`

// Source status values.
const (
	SourceRegistered   = "registered"
	SourceOwnerClaimed = "owner_claimed"
	SourceRead         = "read"
	SourceUnregistered = "unregistered"
	SourceMalformed    = "malformed"
)

// Resolution values and the unknown reasons the registry adds to the key
// function's own (outlet.Reason*).
const (
	ResolutionResolved = "resolved"
	ResolutionUnknown  = "unknown"
	ReasonHostMismatch = "host_mismatch"
	ReasonRelayOwnHost = "relay_own_host"
	// ReasonRelayKindMissing: a looked-up row with no relay_kind (an owner-added
	// feed): the key cannot be judged against it, so it is unknown, never resolved.
	ReasonRelayKindMissing = "relay_kind_missing"
)

// Reading statuses.
const (
	StatusNotAttributed = "not_attributed"
	StatusUnknown       = "unknown"
	StatusResolved      = "resolved"
	StatusOwn           = "own"
)

const maxClaimedSourceID = 128

var claimedSourceShape = regexp.MustCompile(`^[A-Za-z0-9:._-]+$`)

// Attribution is the body of a resolution object, kept in its metadata. It is
// the provenance record: every input of the decision and the versions that
// made it, so a later change of the registry or the key function rewrites
// nothing.
type Attribution struct {
	CaptureID string `json:"capture_id"`
	// Source side.
	SourceIDClaimed string `json:"source_id_claimed"`
	SourceStatus    string `json:"source_status"`
	SourceURL       string `json:"source_url"`
	RelayKind       string `json:"relay_kind"`
	SourceKey       string `json:"source_key"`
	// Publisher side.
	Address      string `json:"address"`
	Resolution   string `json:"resolution"`
	PublisherKey string `json:"publisher_key"`
	KeyKind      string `json:"key_kind"`
	Reason       string `json:"reason"`
	Own          bool   `json:"own"`
	// Provenance.
	RegistryHash   string `json:"registry_hash"`
	KeyFuncVersion string `json:"key_func_version"`
	PaperKey       string `json:"paper_key"`
	Basis          string `json:"basis"`
	RecordedAt     string `json:"recorded_at"`
	ValidAt        string `json:"valid_at"`
	ValidAtBasis   string `json:"valid_at_basis"`
}

// ValidAtGuestFetchedAt marks valid_at as the guest's own fetched_at claim.
const ValidAtGuestFetchedAt = "guest_fetched_at"

// attributionDeadline bounds the attribution step of one capture.
var attributionDeadline = 2 * time.Second

// RegisteredSource is the registry row's two fields the decision reads.
type RegisteredSource struct {
	URL       string
	RelayKind sources.RelayKind
}

// ResolveInput is every input of the pure decision.
type ResolveInput struct {
	CaptureID  string
	Address    string
	SourceID   string
	Registered *RegisteredSource // nil: the source id is not in the registry
	PaperKey   string
	// RegistryHash, KeyFuncVersion, RecordedAt and ValidAt are recorded, not decided on.
	RegistryHash   string
	KeyFuncVersion string
	RecordedAt     string
	ValidAt        string
	// SourceStatus is set only by Attribution.Inputs: the stored status wins, so a
	// malformed id longer than the recorded 128 bytes re-resolves to the same row.
	SourceStatus string
}

// Resolve is the pure decision (design section 4). Source and publisher are
// decided separately: a forged source id never stops the address resolving.
func Resolve(in ResolveInput) Attribution {
	a := Attribution{
		CaptureID: in.CaptureID, Address: in.Address, PaperKey: in.PaperKey,
		RegistryHash: in.RegistryHash, KeyFuncVersion: in.KeyFuncVersion,
		Basis: AttributionBasis, RecordedAt: in.RecordedAt, ValidAt: in.ValidAt,
		SourceIDClaimed: truncateClaimed(in.SourceID), ValidAtBasis: ValidAtGuestFetchedAt,
	}
	switch {
	case in.SourceStatus != "" && in.SourceStatus != SourceRegistered:
		a.SourceStatus = in.SourceStatus
	case in.Registered != nil:
		a.SourceStatus = SourceRegistered
		a.SourceURL = in.Registered.URL
		a.RelayKind = string(in.Registered.RelayKind)
		a.SourceKey, _ = outlet.PublisherKey(in.Registered.URL)
	case in.SourceID == "" || len(in.SourceID) > maxClaimedSourceID || !claimedSourceShape.MatchString(in.SourceID):
		a.SourceStatus = SourceMalformed
	case in.SourceID == ReadSourceID:
		a.SourceStatus = SourceRead
	case strings.HasPrefix(in.SourceID, "custom:"):
		a.SourceStatus = SourceOwnerClaimed
	default:
		a.SourceStatus = SourceUnregistered
	}

	key, keyKind, reason := outlet.ResolvePublisher(in.Address)
	registered := a.SourceStatus == SourceRegistered
	switch {
	case key == "":
		a.Resolution, a.Reason = ResolutionUnknown, reason
	case registered && a.RelayKind == "":
		a.Resolution, a.Reason = ResolutionUnknown, ReasonRelayKindMissing
	case registered && a.RelayKind == string(sources.RelayKindOriginal) && key != a.SourceKey:
		a.Resolution, a.Reason = ResolutionUnknown, ReasonHostMismatch
	case registered && a.RelayKind != string(sources.RelayKindOriginal) && key == a.SourceKey:
		a.Resolution, a.Reason = ResolutionUnknown, ReasonRelayOwnHost
	default:
		a.Resolution, a.PublisherKey, a.KeyKind = ResolutionResolved, key, keyKind
		a.Own = in.PaperKey != "" && key == in.PaperKey
	}
	return a
}

// Inputs are the stored inputs of a body: Resolve fed them returns the body.
func (a Attribution) Inputs() ResolveInput {
	in := ResolveInput{CaptureID: a.CaptureID, Address: a.Address, SourceID: a.SourceIDClaimed, PaperKey: a.PaperKey,
		RegistryHash: a.RegistryHash, KeyFuncVersion: a.KeyFuncVersion, RecordedAt: a.RecordedAt, ValidAt: a.ValidAt, SourceStatus: a.SourceStatus}
	if a.SourceStatus == SourceRegistered {
		in.Registered = &RegisteredSource{URL: a.SourceURL, RelayKind: sources.RelayKind(a.RelayKind)}
	}
	return in
}

// Validate is the body check at write and at read.
func (a Attribution) Validate() error {
	for name, v := range map[string]string{"capture_id": a.CaptureID, "address": a.Address, "key_func_version": a.KeyFuncVersion,
		"registry_hash": a.RegistryHash, "valid_at": a.ValidAt} {
		if strings.TrimSpace(v) == "" {
			return fmt.Errorf("attribution: %s is required", name)
		}
	}
	switch a.SourceStatus {
	case SourceRegistered, SourceOwnerClaimed, SourceRead, SourceUnregistered, SourceMalformed:
	default:
		return fmt.Errorf("attribution: source_status %q", a.SourceStatus)
	}
	switch a.Resolution {
	case ResolutionResolved:
		if a.PublisherKey == "" || a.KeyKind == "" {
			return errors.New("attribution: a resolved body needs publisher_key and key_kind")
		}
	case ResolutionUnknown:
		if a.Reason == "" {
			return errors.New("attribution: an unknown body needs a reason")
		}
	default:
		return fmt.Errorf("attribution: resolution %q", a.Resolution)
	}
	return nil
}

// truncateClaimed cuts a guest's source id to its recorded length, on a rune
// boundary, dropping invalid bytes.
func truncateClaimed(id string) string {
	id = strings.ToValidUTF8(id, "")
	if len(id) <= maxClaimedSourceID {
		return id
	}
	id = id[:maxClaimedSourceID]
	for !utf8.ValidString(id) {
		id = id[:len(id)-1]
	}
	return id
}

// ---- failures: counted, logged, never returned ----

var (
	attributionFailMu sync.Mutex
	attributionFails  = map[string]uint64{}
)

// AttributionFailureCounts returns the attribution write failures seen since
// the process started, by reason: registry, resolve, resolution_insert,
// resolution_decode, node_insert, edge_insert, panic, deadline, batch_skipped (the captures of a batch after its first failure). The same events are logged as
// "corpusd: operation=attribution_write reason=...".
func AttributionFailureCounts() map[string]uint64 {
	attributionFailMu.Lock()
	defer attributionFailMu.Unlock()
	out := make(map[string]uint64, len(attributionFails))
	for k, v := range attributionFails {
		out[k] = v
	}
	return out
}

func recordAttributionFailure(reason, captureID string, err error) {
	attributionFailMu.Lock()
	attributionFails[reason]++
	attributionFailMu.Unlock()
	log.Printf("corpusd: operation=attribution_write reason=%s capture=%s err=%v", reason, captureID, err)
}

// ---- the writer ----

var (
	embeddedRegistryOnce sync.Once
	embeddedRegistry     sources.Registry
	embeddedRegistryErr  error
)

func attributionRegistry(cfg CaptureWriteConfig) (sources.Registry, string, error) {
	if cfg.Registry != nil {
		return *cfg.Registry, cfg.Registry.Hash(), nil
	}
	embeddedRegistryOnce.Do(func() { embeddedRegistry, embeddedRegistryErr = sources.DefaultRegistry() })
	if embeddedRegistryErr != nil {
		return sources.Registry{}, "", embeddedRegistryErr
	}
	return embeddedRegistry, sources.RegistryHash(), nil
}

// attributionBatch is the state of ONE WriteCaptures call: after the first
// attribution failure (a deadline, a store error, a recovered panic; not an
// `unknown` resolution) attribution is skipped for every remaining capture of
// the batch, so the worst added delay is about one deadline per batch. The
// skipped captures are written as usual; they have no resolution, a repeat is
// deduped before the writer and so does not pick them up, and ReadAttribution
// reads them `not_attributed`. Nothing outlives the call: no process-wide
// switch, no backoff state.
type attributionBatch struct {
	reason  string // the first failure's reason; empty while attribution runs
	skipped int
	// remaining is the batch's budget of cumulative attribution time: one
	// deadline. Each capture's own deadline is the smaller of the deadline and
	// what is left; when it is spent the rest of the batch skips attribution
	// (reason `budget`), so attribution adds at most about one deadline to any
	// batch, failing or merely slow.
	remaining time.Duration
}

func (b *attributionBatch) spend(d time.Duration) {
	b.remaining -= d
	if b.remaining <= 0 {
		b.stop("budget")
	}
}

func (b *attributionBatch) stopped() bool { return b.reason != "" }

func (b *attributionBatch) stop(reason string) {
	if b.reason == "" {
		b.reason = reason
	}
}

// finish counts and logs the skipped captures once for the batch.
func (b *attributionBatch) finish() {
	if b.skipped == 0 {
		return
	}
	attributionFailMu.Lock()
	attributionFails["batch_skipped"] += uint64(b.skipped)
	attributionFailMu.Unlock()
	log.Printf("corpusd: operation=attribution_write reason=batch_skipped skipped=%d first_failure=%s", b.skipped, b.reason)
}

// writeAttribution writes the rows of one NEW capture, before the capture
// itself (design section 3). It returns nothing: a failure is counted and the
// caller writes the capture as it would without this step. A capture the
// metadata check refuses gets no row, and the caller's capture write fails as
// it always did.
func writeAttribution(parent context.Context, batch *attributionBatch, graph *objectgraph.Service, req objectgraph.CreateWebCaptureRequest, captureID string, cfg CaptureWriteConfig, now time.Time) {
	if batch.stopped() {
		batch.skipped++
		return
	}
	started := time.Now()
	defer func() { batch.spend(time.Since(started)) }()
	defer func() {
		if r := recover(); r != nil {
			batch.stop("panic")
			recordAttributionFailure("panic", captureID, fmt.Errorf("recovered: %v", r))
		}
	}()
	ctx, cancel := context.WithTimeout(parent, min(attributionDeadline, batch.remaining))
	defer cancel()
	// A failure that is the writer's own deadline (the parent still live) is
	// counted as `deadline`, whichever statement it stopped.
	attributionFailed := func(reason, captureID string, err error) {
		if parent.Err() == nil && ctx.Err() != nil && errors.Is(err, context.DeadlineExceeded) {
			reason = "deadline"
		}
		batch.stop(reason)
		recordAttributionFailure(reason, captureID, err)
	}
	meta, err := objectgraph.BuildWebCaptureMetadata(req)
	if err != nil {
		return // step 1: nothing is written for a capture that will be refused
	}
	reg, regHash, err := attributionRegistry(cfg)
	if err != nil {
		attributionFailed("registry", captureID, err)
		return
	}
	version := strings.TrimSpace(cfg.KeyFuncVersion)
	if version == "" {
		version = outlet.KeyFuncVersion
	}
	in := ResolveInput{CaptureID: captureID, Address: meta.CanonicalURL, SourceID: meta.SourceID, PaperKey: cfg.PaperKey,
		RegistryHash: regHash, KeyFuncVersion: version, RecordedAt: now.UTC().Format(time.RFC3339Nano), ValidAt: meta.FetchedAt}
	if row, ok := reg.Lookup(meta.SourceID); ok && row.ID == meta.SourceID {
		in.Registered = &RegisteredSource{URL: row.URL, RelayKind: row.RelayKind}
	}
	body := Resolve(in)
	if err := body.Validate(); err != nil {
		attributionFailed("resolve", captureID, err)
		return
	}
	// Step 2 and 3: insert the resolution if absent and use the body that is
	// stored, whether or not this call inserted it (the first inserter wins;
	// a later writer, from another source or after a key-function change,
	// finds that body). When the insert wins, the stored body is the one just
	// built; when it loses, the service reads the stored object back.
	owner := strings.TrimSpace(req.OwnerID)
	obj, _, err := graph.CreateObjectIfAbsent(ctx, objectgraph.CreateObjectRequest{
		Kind: AttributionObjectKind, OwnerID: owner, ComputerID: req.ComputerID,
		IdentityKey: "attribution:" + captureID, Metadata: body, Now: now,
	})
	if err != nil {
		attributionFailed("resolution_insert", captureID, err)
		return
	}
	var stored Attribution
	if err := json.Unmarshal(obj.Metadata, &stored); err != nil {
		attributionFailed("resolution_decode", captureID, err)
		return
	}
	if err := stored.Validate(); err != nil || stored.CaptureID != captureID {
		if err == nil {
			err = fmt.Errorf("stored body names capture %q", stored.CaptureID)
		}
		attributionFailed("resolution_decode", captureID, err)
		return
	}
	// Step 4: the nodes and edges the STORED body names, never recomputed.
	type target struct {
		key  string
		node string
		edge objectgraph.EdgeKind
	}
	var targets []target
	if stored.SourceStatus == SourceRegistered {
		targets = append(targets, target{"source:" + stored.SourceIDClaimed, "source", EdgeRelayedBy})
	}
	if stored.Resolution == ResolutionResolved {
		targets = append(targets, target{"publisher:" + stored.PublisherKey, "publisher", EdgePublishedBy})
	}
	for _, t := range targets {
		nodeObj, _, err := graph.CreateObjectIfAbsent(ctx, objectgraph.CreateObjectRequest{
			Kind: AttributionNodeObjectKind, OwnerID: owner, ComputerID: req.ComputerID,
			IdentityKey: t.key, Metadata: map[string]string{"node_kind": t.node, "key": t.key[strings.Index(t.key, ":")+1:]}, Now: now,
		})
		if err != nil {
			attributionFailed("node_insert", captureID, err)
			return
		}
		if err := graph.PutEdgeUnchecked(ctx, captureID, nodeObj.CanonicalID, t.edge, now); err != nil {
			attributionFailed("edge_insert", captureID, err)
			return
		}
	}
}

// ---- the reader ----

// AttributionReading is what ReadAttribution says of one capture.
type AttributionReading struct {
	// Status is not_attributed (no resolution row: the capture predates the
	// writer or its write was missed), unknown, resolved, or own (the
	// paper's own publisher key, excluded from every count).
	Status       string
	Reason       string // for unknown
	PublisherKey string // for resolved
	Body         Attribution
	// SourceDisagrees: the stored body names another source id than the
	// capture's own (a resolution reused from a retry from another source).
	SourceDisagrees bool
}

// ReadAttribution reads the resolution of a capture. paperKey is today's
// PublisherKey of the paper's public base URL: a key equal to it, or a body
// flagged own, reads own. No resolution row is not_attributed, a state
// different from unknown; a store or validation error is returned as an
// error and is never read as absence.
func ReadAttribution(ctx context.Context, graph *objectgraph.Service, captureID, paperKey string) (AttributionReading, error) {
	_, owner, _, err := objectgraph.ParseCanonicalID(captureID)
	if err != nil {
		return AttributionReading{}, fmt.Errorf("attribution: capture id: %w", err)
	}
	id, err := objectgraph.BuildCanonicalID(AttributionObjectKind, owner, objectgraph.StableSuffixFromKey("attribution:"+captureID))
	if err != nil {
		return AttributionReading{}, err
	}
	obj, err := graph.GetObject(ctx, id)
	if errors.Is(err, objectgraph.ErrNotFound) {
		return AttributionReading{Status: StatusNotAttributed}, nil
	}
	if err != nil {
		return AttributionReading{}, fmt.Errorf("attribution: read %s: %w", id, err)
	}
	var body Attribution
	if err := json.Unmarshal(obj.Metadata, &body); err != nil {
		return AttributionReading{}, fmt.Errorf("attribution: decode %s: %w", id, err)
	}
	if err := body.Validate(); err != nil {
		return AttributionReading{}, fmt.Errorf("attribution: %s: %w", id, err)
	}
	if body.CaptureID != captureID {
		return AttributionReading{}, fmt.Errorf("attribution: %s names capture %q", id, body.CaptureID)
	}
	capObj, err := graph.GetObject(ctx, captureID)
	if err != nil {
		return AttributionReading{}, fmt.Errorf("attribution: capture %s: %w", captureID, err)
	}
	meta, err := objectgraph.WebCaptureMetadataFromObject(capObj)
	if err != nil {
		return AttributionReading{}, fmt.Errorf("attribution: capture %s: %w", captureID, err)
	}
	out := AttributionReading{Body: body, SourceDisagrees: truncateClaimed(meta.SourceID) != body.SourceIDClaimed}
	switch {
	case body.Resolution == ResolutionUnknown:
		out.Status, out.Reason = StatusUnknown, body.Reason
	case body.Own || (paperKey != "" && body.PublisherKey == paperKey):
		out.Status, out.PublisherKey = StatusOwn, body.PublisherKey
	default:
		out.Status, out.PublisherKey = StatusResolved, body.PublisherKey
	}
	return out, nil
}
