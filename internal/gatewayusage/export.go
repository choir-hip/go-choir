// Package gatewayusage validates closed synthetic gateway journal slices offline.
// It neither opens files nor certifies the provenance of caller-supplied bounds.
package gatewayusage

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yusefmosiah/go-choir/internal/gateway"
)

// Bounds must come from an independent inventory of every participating writer.
// First and Last are inclusive. WritesOK requires affirmative evidence of no
// append or sync errors. Never derive these values from the journal under test.
type Bounds struct {
	WriterID    string
	First, Last uint64
	WritesOK    bool
}

// Guest supplies the observation time absent from the producer's join type.
type Guest struct {
	At  time.Time
	Ref gateway.GuestAttribution
}

// Window selects one authorized VM ID or host scoring label for a half-open
// interval. Computer is never resolved across VM replacements here. Guests
// may be omitted. With no matching key the outcome remains unattributed.
type Window struct {
	Computer   string
	Start, End time.Time
	Writers    []Bounds
	Guests     []Guest
}

func (w Window) contains(at time.Time) bool {
	return !at.IsZero() && !at.Before(w.Start) && at.Before(w.End)
}

// Outcome is a derived segment, never a complete newsroomfreeze.UsageLedger.
// Fingerprints support equality against a separately approved model catalog.
// RunMatched conveys context only. There is no decision or incident inference.
type Outcome struct {
	RecordID           string      `json:"record_id"`
	OccurredAt         time.Time   `json:"occurred_at"`
	Route              string      `json:"route"`
	Provider           string      `json:"provider_sha256"`
	Requested          string      `json:"requested_model_sha256,omitempty"`
	Selected           string      `json:"selected_model_sha256,omitempty"`
	Served             string      `json:"served_model_sha256,omitempty"`
	ServedProvider     string      `json:"served_provider_sha256,omitempty"`
	RunMatched         bool        `json:"run_matched"`
	Attempt            int         `json:"attempt"`
	Dispatched         bool        `json:"dispatched"`
	Status             string      `json:"status"`
	ErrorClass         string      `json:"error_class,omitempty"`
	LatencyMS          int64       `json:"latency_ms"`
	UsageSource        string      `json:"usage_source"`
	InputTokens        *int        `json:"input_tokens,omitempty"`
	OutputTokens       *int        `json:"output_tokens,omitempty"`
	CachedInputTokens  *int        `json:"cached_input_tokens,omitempty"`
	CacheWrite5mTokens *int        `json:"cache_write_5m_tokens,omitempty"`
	CacheWrite1hTokens *int        `json:"cache_write_1h_tokens,omitempty"`
	UnsplitWriteTokens *int        `json:"cache_write_unsplit_tokens,omitempty"`
	CostUSD            json.Number `json:"cost_usd,omitempty"`
}

func digest(s string) string {
	if s == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(s)))
}

// validRow verifies opaque tags before projection. Public labels still
// require one digest to match the same raw-name catalog convention.
func catalogFingerprint(name string) string {
	if sum, tagged := strings.CutPrefix(name, "sha256:"); tagged {
		return sum
	}
	return digest(name)
}

func project(r gateway.AttemptReceipt, matched bool) Outcome {
	return Outcome{
		RecordID:           digest(fmt.Sprintf("gateway/v2/%s/%d", r.CallID, r.Attempt)),
		OccurredAt:         r.OccurredAt,
		Route:              r.Stage,
		Provider:           catalogFingerprint(r.Provider),
		Requested:          catalogFingerprint(r.RequestedModel),
		Selected:           catalogFingerprint(r.SelectedModel),
		Served:             catalogFingerprint(r.ServedModel),
		ServedProvider:     catalogFingerprint(r.ServedProvider),
		RunMatched:         matched,
		Attempt:            r.Attempt,
		Dispatched:         r.Dispatched,
		Status:             r.Status,
		ErrorClass:         r.ErrorClass,
		LatencyMS:          r.LatencyMS,
		UsageSource:        r.UsageSource,
		InputTokens:        r.InputTokens,
		OutputTokens:       r.OutputTokens,
		CachedInputTokens:  r.CachedInputTokens,
		CacheWrite5mTokens: r.CacheWrite5mTokens,
		CacheWrite1hTokens: r.CacheWrite1hTokens,
		UnsplitWriteTokens: r.UnsplitWriteTokens,
		CostUSD:            r.CostUSD,
	}
}

func validID(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id != uuid.Nil && id.String() == s
}

var invalid = errors.New("invalid or incomplete gateway usage segment")

// Export requires the producer's exact newline-terminated json.Marshal bytes.
// All failures discard the whole segment and never echo input or reader errors.
func Export(src io.Reader, w Window) ([]Outcome, error) {
	return exportRows(src, w, nil)
}

// ClosedWriter holds separately collected opening, provisional seal and
// post-drain acknowledgement records. Callers must independently establish
// their provenance and account for every writer, including idle processes.
type ClosedWriter struct {
	Open, Proposal, Ack gateway.JournalBounds
}

// ExportClosedHost verifies the full interleaved journal and returns only
// outcomes for w.Computer in [Start,End). Call only inside host custody.
// The caller supplies whole closed writers instead of prefiltered bounds.
// A selected call straddling a boundary invalidates the result.
func ExportClosedHost(src io.Reader, w Window, writers []ClosedWriter) ([]Outcome, error) {
	if len(w.Writers) != 0 || len(writers) == 0 {
		return nil, invalid
	}
	w.Writers = make([]Bounds, 0, len(writers))
	spans := make(map[string]gateway.JournalBounds, len(writers))
	for _, writer := range writers {
		b, err := ClosedBounds(writer.Open, writer.Proposal, writer.Ack)
		if err != nil {
			return nil, invalid
		}
		if _, dup := spans[b.WriterID]; dup {
			return nil, invalid
		}
		spans[b.WriterID] = writer.Ack
		w.Writers = append(w.Writers, b)
	}
	sort.Slice(w.Writers, func(i, j int) bool {
		return spans[w.Writers[i].WriterID].Opened.Before(spans[w.Writers[j].WriterID].Opened)
	})
	covered := w.Start
	for _, b := range w.Writers {
		span := spans[b.WriterID]
		if span.Opened.After(covered) {
			break
		}
		if span.Sealed.After(covered) {
			covered = *span.Sealed
		}
	}
	if covered.Before(w.End) {
		return nil, invalid
	}
	return exportRows(src, w, spans)
}

func exportRows(src io.Reader, w Window, spans map[string]gateway.JournalBounds) ([]Outcome, error) {
	if src == nil || strings.TrimSpace(w.Computer) == "" || w.Start.IsZero() || !w.Start.Before(w.End) || len(w.Writers) == 0 {
		return nil, invalid
	}
	pending := map[string]Bounds{}
	seenWriters := map[string]bool{}
	for _, b := range w.Writers {
		if !validID(b.WriterID) || !b.WritesOK || b.First == 0 || seenWriters[b.WriterID] {
			return nil, invalid
		}
		seenWriters[b.WriterID] = true
		if b.First == 1 && b.Last == 0 {
			continue
		}
		if b.Last < b.First {
			return nil, invalid
		}
		pending[b.WriterID] = b
	}
	refs := make([]gateway.GuestAttribution, 0, len(w.Guests))
	keys := map[string]gateway.GuestAttribution{}
	for _, g := range w.Guests {
		if !w.contains(g.At) || g.Ref.ComputerID != w.Computer || g.Ref.Run == "" || g.Ref.Run == "-" || g.Ref.Desk == "" {
			return nil, invalid
		}
		key := digest(g.Ref.Run)
		if prev, found := keys[key]; found && prev != g.Ref {
			return nil, invalid
		}
		keys[key] = g.Ref
		refs = append(refs, g.Ref)
	}
	idx := gateway.IndexGuestRuns(refs)
	calls := map[string]gateway.AttemptReceipt{}
	out := []Outcome{}
	reader := bufio.NewReader(src)
	for {
		line, err := reader.ReadBytes('\n')
		if err == io.EOF && len(line) == 0 {
			break
		}
		if err != nil {
			return nil, invalid
		}
		var r gateway.AttemptReceipt
		if json.Unmarshal(line, &r) != nil {
			return nil, invalid
		}
		// Round-trip also rejects duplicate keys, unknown fields, nulls and
		// omitted mandatory fields whose Go zero value looks valid.
		canonical, err := json.Marshal(r)
		if err != nil || !bytes.Equal(line[:len(line)-1], canonical) {
			return nil, invalid
		}
		b, ok := pending[r.WriterID]
		if !ok || b.First != r.Sequence || strings.TrimSpace(r.ComputerID) == "" || !validRow(r) {
			return nil, invalid
		}
		selected := r.ComputerID == w.Computer && w.contains(r.OccurredAt)
		if spans == nil {
			if !selected {
				return nil, invalid
			}
		} else if span := spans[r.WriterID]; r.OccurredAt.Before(span.Opened) || r.OccurredAt.After(*span.Sealed) {
			return nil, invalid
		}
		if b.First == b.Last {
			delete(pending, r.WriterID)
		} else {
			b.First++
			pending[r.WriterID] = b
		}
		prev, seen := calls[r.CallID]
		if r.Status == "admitted" {
			if seen {
				return nil, invalid
			}
		} else {
			if !seen || !follows(prev, r) || (r.ComputerID == w.Computer && w.contains(prev.OccurredAt) != selected) {
				return nil, invalid
			}
			if selected {
				_, matched := idx.MatchRun(r)
				if _, known := keys[r.RunHash]; known && !matched {
					return nil, invalid
				}
				out = append(out, project(r, matched))
			}
		}
		calls[r.CallID] = r
	}
	if len(pending) != 0 {
		return nil, invalid
	}
	for _, last := range calls {
		if !last.Final {
			return nil, invalid
		}
	}
	return out, nil
}

func follows(p, r gateway.AttemptReceipt) bool {
	return !p.Final && p.ComputerID == r.ComputerID && p.WriterID == r.WriterID && p.Stage == r.Stage && p.Provider == r.Provider &&
		p.RequestedModel == r.RequestedModel && p.RunHash == r.RunHash && p.Desk == r.Desk && p.Site == r.Site &&
		!r.OccurredAt.Before(p.OccurredAt) && (r.Dispatched && r.Attempt == p.Attempt+1 || !r.Dispatched && p.Status == "admitted")
}

func validRow(r gateway.AttemptReceipt) bool {
	for _, name := range []string{r.Provider, r.RequestedModel, r.SelectedModel, r.ServedModel, r.ServedProvider} {
		if sum, tagged := strings.CutPrefix(name, "sha256:"); tagged {
			if len(sum) != sha256.Size*2 || strings.ToLower(sum) != sum {
				return false
			}
			if _, err := hex.DecodeString(sum); err != nil {
				return false
			}
		}
	}
	if r.Stage != "jev" && (r.QueuedMS != nil || r.ErrorClass == "receipt" || r.ErrorClass == "held" || r.ErrorClass == "limited") {
		return false
	}
	if r.Schema != "choir.gateway_attempt.v2" || !validID(r.CallID) ||
		r.OccurredAt.Location() != time.UTC || strings.TrimSpace(r.Provider) == "" ||
		r.LatencyMS < 0 || r.QueuedMS != nil && *r.QueuedMS < 0 || r.UpstreamMS != nil && *r.UpstreamMS < 0 {
		return false
	}
	if r.RunHash != "" {
		_, err := hex.DecodeString(r.RunHash)
		if err != nil || len(r.RunHash) != 64 || strings.ToLower(r.RunHash) != r.RunHash {
			return false
		}
	}
	switch r.Stage {
	case "jev":
		if r.Provider != "openrouter" {
			return false
		}
	case "anthropic_relay":
		if r.Provider != "anthropic" {
			return false
		}
	case "inference", "openai_chat":
	default:
		return false
	}
	if !validUsage(r) {
		return false
	}
	if !r.Dispatched && (r.SelectedModel != "" || r.Attempt != 0 || r.HTTPStatus != 0 || r.UpstreamMS != nil ||
		r.UsageSource != "unknown" || r.ServedModel != "" || r.ServedProvider != "") {
		return false
	}
	if r.Dispatched && (r.Attempt < 1 || r.HTTPStatus != 0 && (r.HTTPStatus < 100 || r.HTTPStatus > 599)) {
		return false
	}
	switch r.Status {
	case "admitted":
		return !r.Dispatched && !r.Final && r.ErrorClass == "" && r.LatencyMS == 0 && r.QueuedMS == nil && r.SelectedModel == ""
	case "succeeded":
		return r.Dispatched && r.Final && r.ErrorClass == "" && r.HTTPStatus >= 200 && r.HTTPStatus < 300
	case "refused":
		return !r.Dispatched && r.Final && (r.ErrorClass == "local" || r.ErrorClass == "quota" || r.ErrorClass == "circuit_open" || r.ErrorClass == "held" || r.ErrorClass == "limited" || r.ErrorClass == "timeout" || r.ErrorClass == "cancelled")
	case "failed":
		if !r.Dispatched {
			return false
		}
		switch r.ErrorClass {
		case "http":
			return r.HTTPStatus >= 300
		case "transport", "response", "receipt", "timeout", "cancelled":
			return true
		}
	}
	return false
}

func validUsage(r gateway.AttemptReceipt) bool {
	if r.InputTokens != nil && *r.InputTokens < 0 || r.OutputTokens != nil && *r.OutputTokens < 0 {
		return false
	}
	remaining := 0
	if r.InputTokens != nil {
		remaining = *r.InputTokens
	}
	writes := r.CacheWrite5mTokens != nil || r.CacheWrite1hTokens != nil || r.UnsplitWriteTokens != nil
	for _, v := range []*int{r.CachedInputTokens, r.CacheWrite5mTokens, r.CacheWrite1hTokens, r.UnsplitWriteTokens} {
		if v == nil {
			continue
		}
		if *v < 0 || r.InputTokens != nil && *v > remaining {
			return false
		}
		if r.InputTokens != nil {
			remaining -= *v
		}
	}
	switch r.UsageSource {
	case "unknown":
		return r.InputTokens == nil && r.OutputTokens == nil && r.CachedInputTokens == nil && !writes && r.CostUSD == ""
	case "provider_normalized":
		// Only cache reads have explicit zero presence after normalization.
		for _, v := range []*int{r.InputTokens, r.OutputTokens, r.CacheWrite5mTokens, r.CacheWrite1hTokens, r.UnsplitWriteTokens} {
			if v != nil && *v == 0 {
				return false
			}
		}
		return (r.Stage == "inference" || r.Stage == "openai_chat") && r.CostUSD == ""
	case "anthropic_relay":
		if r.Stage != "anthropic_relay" || r.CostUSD != "" || r.CacheWrite5mTokens != nil || r.CacheWrite1hTokens != nil {
			return false
		}
		// Relay counters cannot distinguish an observed zero from missing data.
		present := false
		for _, v := range []*int{r.InputTokens, r.OutputTokens, r.CachedInputTokens, r.UnsplitWriteTokens} {
			if v != nil {
				if *v == 0 {
					return false
				}
				present = true
			}
		}
		return present
	case "openrouter_decisions":
		if r.CostUSD != "" {
			if _, err := r.CostUSD.Float64(); len(r.CostUSD) > gateway.MaxAttemptCostBytes || err != nil || r.CostUSD[0] == '-' {
				return false
			}
		}
		return r.Stage == "jev" && r.HTTPStatus >= 200 && r.HTTPStatus < 300 && !writes && (r.CachedInputTokens == nil || r.InputTokens != nil) && (r.InputTokens != nil || r.OutputTokens != nil || r.CostUSD != "")
	}
	return false
}

// ClosedBounds binds the provisional sidecar to the independently collected
// post-drain acknowledgement. The caller verifies provenance and inventories
// every process, including idle writers. A matching file alone cannot suffice.
func ClosedBounds(open, proposal, ack gateway.JournalBounds) (Bounds, error) {
	if !validID(open.WriterID) || open.Opened.IsZero() ||
		open != (gateway.JournalBounds{WriterID: open.WriterID, Opened: open.Opened, First: 1}) ||
		!proposal.Provisional || proposal.WritesOK || proposal.Sealed == nil ||
		ack.Provisional || !ack.Closed || !ack.WritesOK || ack.WriterID != open.WriterID ||
		!ack.Opened.Equal(open.Opened) || ack.Sealed == nil || ack.Sealed.Before(open.Opened) ||
		ack.First != 1 || ack.Synced != ack.Last || ack.Lost != 0 || ack.AfterClose != 0 || ack.Outstanding != 0 || ack.StorageErrors != 0 {
		return Bounds{}, invalid
	}
	// Compare timestamps by instant, not pointer or time zone identity.
	if !proposal.Opened.Equal(ack.Opened) || !proposal.Sealed.Equal(*ack.Sealed) {
		return Bounds{}, invalid
	}
	proposal.Opened, proposal.Sealed = ack.Opened, ack.Sealed
	proposal.Provisional, proposal.WritesOK = false, true
	if proposal != ack {
		return Bounds{}, invalid
	}
	return Bounds{WriterID: ack.WriterID, First: 1, Last: ack.Last, WritesOK: true}, nil
}
