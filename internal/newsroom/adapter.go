package newsroom

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// CaptureBatch is one production-shaped capture-to-desk adapter input. The
// captures use the same worldmachine.CaptureIngestInput fields production
// ingest sees; delivery-only fields travel in ExtraMetadata so no new capture
// schema is invented.
type CaptureBatch struct {
	ID                      string
	At                      time.Time
	Captures                []worldmachine.CaptureIngestInput
	Tick                    bool
	Edition                 *EditionRequest
	RedeliverLastNomination bool
}

// CaptureAdapter is the production-shaped capture -> desk adapter over a
// durable Engine. It validates and normalizes a CaptureBatch, then runs the
// same deterministic routing/wake/research/persistence boundary as scenario
// batches on the caller's disposable or persisted guest store.
type CaptureAdapter struct {
	engine *Engine
}

// Adapter returns a capture-to-desk adapter bound to this engine.
func (e *Engine) Adapter() *CaptureAdapter { return &CaptureAdapter{engine: e} }

// Submit ingests one production-shaped capture batch. The same batch ID with
// the same normalized content is an idempotent no-op; a conflicting digest is
// refused. A new batch ID with an already-seen capture is handled by the
// normal duplicate-capture policy (no wake, revision, research or match).
func (a *CaptureAdapter) Submit(ctx context.Context, cb CaptureBatch) error {
	if a == nil || a.engine == nil {
		return fmt.Errorf("newsroom capture adapter: nil engine")
	}
	e := a.engine
	if e.reopenErr != nil {
		return a.engine.reopenErr
	}
	if e.durable == nil {
		return fmt.Errorf("newsroom capture adapter requires a durable guest-store engine")
	}
	batch, err := captureBatchToBatch(cb)
	if err != nil {
		return err
	}
	// Reuse the scenario batch/delivery normalizer and validators.
	tmp := e.sc
	tmp.Batches = []Batch{batch}
	tmp.Research = nil
	norm, err := normalizeScenarioWithHistory(tmp, len(e.captures) != 0)
	if err != nil {
		return fmt.Errorf("invalid capture batch %q: %w", cb.ID, err)
	}
	batch = norm.Batches[0]
	digest := shaHex(mustJSON(batch))
	prev, found, err := e.lookupAcceptedBatchDigest(ctx, batch.ID)
	if err != nil {
		return err
	}
	if found {
		if prev != "" && prev != digest {
			return fmt.Errorf("capture batch %q conflicts with already processed batch", batch.ID)
		}
		return nil
	}
	// Compare only new arrivals. An exact retry can predate either clock.
	last := e.lastBatchAt
	if n := len(e.editions); n > 0 && e.editions[n-1].Clock.After(last) {
		last = e.editions[n-1].Clock
	}
	if !batch.At.After(last) {
		return fmt.Errorf("batch %s must follow the previous batch and its edition", batch.ID)
	}
	return e.processScenarioBatch(ctx, batch)
}

func captureBatchToBatch(cb CaptureBatch) (Batch, error) {
	id := strings.TrimSpace(cb.ID)
	if id == "" {
		return Batch{}, fmt.Errorf("capture batch id is required")
	}
	if cb.At.IsZero() {
		return Batch{}, fmt.Errorf("capture batch %s needs at", id)
	}
	b := Batch{
		ID: id, At: cb.At.UTC(), Tick: cb.Tick,
		Edition: cb.Edition, RedeliverLastNomination: cb.RedeliverLastNomination,
	}
	for i, in := range cb.Captures {
		d, err := deliveryFromCaptureIngest(in, cb.At.UTC())
		if err != nil {
			return Batch{}, fmt.Errorf("capture batch %s capture %d: %w", id, i, err)
		}
		b.Deliveries = append(b.Deliveries, d)
	}
	return b, nil
}

func deliveryFromCaptureIngest(in worldmachine.CaptureIngestInput, at time.Time) (Delivery, error) {
	meta := in.ExtraMetadata
	// This adapter counts external publishers as independent evidence. It
	// has no private research or internal desk publication path.
	if in.OwnerPrivate || worldmachine.HasOwnerPrivateLabel(in.ProvenanceLabels) ||
		worldmachine.IsOwnerPrivateSource(worldmachine.Source{Metadata: meta}) {
		return Delivery{}, fmt.Errorf("owner-private capture refused")
	}
	if strings.TrimSpace(in.SourceDeskID) != "" || strings.TrimSpace(meta["source_desk_id"]) != "" {
		return Delivery{}, fmt.Errorf("internal desk capture refused")
	}
	captureID := strings.TrimSpace(in.CaptureID)
	if captureID == "" {
		return Delivery{}, fmt.Errorf("capture_id is required")
	}
	deliveryID := strings.TrimSpace(meta["delivery_id"])
	if deliveryID == "" {
		deliveryID = "delivery:" + captureID
	}
	publisher := strings.TrimSpace(in.OriginPublisher)
	if publisher == "" {
		publisher = strings.TrimSpace(meta["publisher"])
	}
	url := strings.TrimSpace(in.URL)
	if worldmachine.IsChoirOwnedHost(url) || worldmachine.IsChoirOwnedHost(publisher) {
		return Delivery{}, fmt.Errorf("Choir capture is not independent evidence")
	}
	title := strings.TrimSpace(in.Title)
	if url == "" || title == "" || publisher == "" {
		return Delivery{}, fmt.Errorf("capture %s needs publisher, url and title", captureID)
	}
	body := strings.TrimSpace(meta["body"])
	if body == "" {
		body = strings.TrimSpace(in.Summary)
	}
	kind := strings.TrimSpace(meta["kind"])
	if kind == "" {
		kind = strings.TrimSpace(meta["capture_kind"])
	}
	questions := parseCaptureQuestions(meta["questions"])
	deliveredAt := in.ArrivedAt.UTC()
	if raw, ok := meta["delivered_at"]; ok {
		ts, err := parseCaptureTime(raw)
		if err != nil || ts.Before(in.ArrivedAt) {
			return Delivery{}, fmt.Errorf("invalid delivered_at or delivery before arrival")
		}
		deliveredAt = ts
	}
	if deliveredAt.IsZero() {
		deliveredAt = at
	}
	availableAt := deliveredAt
	published := ""
	if in.PublishedAt != "" {
		ts, err := parseCaptureTime(in.PublishedAt)
		if err != nil {
			return Delivery{}, fmt.Errorf("invalid published_at")
		}
		published = ts.Format(time.RFC3339Nano)
		availableAt = ts
	}
	if raw, ok := meta["available_at"]; ok {
		ts, err := parseCaptureTime(raw)
		if err != nil {
			return Delivery{}, fmt.Errorf("invalid available_at")
		}
		availableAt = ts
	}
	return Delivery{
		BodyRef: strings.TrimSpace(in.BodyRef), DocHash: strings.TrimSpace(in.DocHash), SourceFeedID: strings.TrimSpace(in.SourceFeedID),
		PublishedAt: published, ProvenanceLabels: append(strings.Split(meta["provenance_labels"], ","), in.ProvenanceLabels...),
		DeliveryID: deliveryID, CaptureID: captureID, Publisher: publisher, URL: url,
		Title: title, Body: body, Entities: append([]string(nil), in.Mentions...),
		Kind: kind, AvailableAt: availableAt, DeliveredAt: deliveredAt, Questions: questions,
	}, nil
}

func parseCaptureQuestions(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var out []string
	if strings.HasPrefix(raw, "[") {
		if json.Unmarshal([]byte(raw), &out) == nil {
			return out
		}
	}
	for _, part := range strings.Split(raw, ",") {
		if v := strings.TrimSpace(part); v != "" {
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

func parseCaptureTime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, fmt.Errorf("empty time")
	}
	ts, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil || ts.IsZero() {
		return time.Time{}, fmt.Errorf("invalid capture time")
	}
	return ts.UTC(), nil
}
