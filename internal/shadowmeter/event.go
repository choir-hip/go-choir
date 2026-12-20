// Package shadowmeter is station C1 of K20 (Autocapital): a shadow meter.
//
// It observes the shared work Choir already does (a gateway model call, a
// podcast transcription) and writes what each unit cost in tokens or audio
// seconds into a table that no decision reads. It is not a ledger: there is no
// account, no balance, no entry, no allowance, no currency field and no
// contributor anywhere in this package. Slice 1 exists to turn the design's
// guesses into measurements (docs/design/autocapital-compute-credits-and-source-matching-2026-12-20.md
// section 10.1) before any credit exists.
//
// Every hook here is observation. Emit never blocks, never returns an error and
// never panics its caller: a full spool, a down database or a panicking store
// drops events and counts them, and the call being observed goes on exactly as
// it would have (CLAUDE.md "no limits on our own model calls"; the design's
// section 3.4).
//
// The privacy wall is typed, not promised: an Event has no free-text field. Each
// string is an identifier (a computer id, a provider, a model, an engine, an
// episode id) cleaned to a short charset by Sanitized; no prompt, transcript,
// voice audio, URL or secret has a field to land in.
package shadowmeter

import (
	"crypto/rand"
	"encoding/hex"
	"math"
	"strings"
	"time"
)

// Kind names which hook produced an event. Closed set: ParseLine and Sanitized
// refuse any other.
type Kind string

const (
	// KindGatewayTokens is one finished model call through the gateway.
	KindGatewayTokens Kind = "gateway_tokens"
	// KindPodcastTranscript is one transcript stored by the podcast worker.
	KindPodcastTranscript Kind = "podcast_transcript_seconds"
)

// ValidKind reports whether k is one of the hook kinds.
func ValidKind(k Kind) bool { return k == KindGatewayTokens || k == KindPodcastTranscript }

// MaxFieldLen bounds every string field of an event.
const MaxFieldLen = 128

// Event is one metered unit of shared work. It carries identifiers and counts
// only.
type Event struct {
	// EventID is the idempotency key: a retried flush never double-counts.
	EventID string    `json:"event_id"`
	Kind    Kind      `json:"kind"`
	At      time.Time `json:"at"`
	// Subject is the computer id (gateway) or the episode id (podcast): an
	// identifier, never text.
	Subject  string `json:"subject,omitempty"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	Engine   string `json:"engine,omitempty"`
	Worker   string `json:"worker,omitempty"`

	// InputTokens is the whole prompt (cached tokens are a subset), as the
	// gateway's success log line reports it.
	InputTokens  int64 `json:"input_tokens,omitempty"`
	OutputTokens int64 `json:"output_tokens,omitempty"`
	CachedTokens int64 `json:"cached_tokens,omitempty"`

	AudioSeconds float64 `json:"audio_seconds,omitempty"`
	FileSeconds  float64 `json:"file_seconds,omitempty"`
}

// Sink receives events. Emit must not block, return an error or panic.
type Sink interface {
	Emit(Event)
}

// NewEventID returns a fresh random event id.
func NewEventID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// The clock is the fallback: the id only has to be unique enough to
		// dedupe a retry, and a collision merely drops one shadow row.
		return hex.EncodeToString([]byte(time.Now().UTC().Format(time.RFC3339Nano)))
	}
	return hex.EncodeToString(b[:])
}

// Sanitized returns a copy fit for storage: identifiers cleaned and bounded,
// counts non-negative and finite, the id and time filled in.
func (e Event) Sanitized() Event {
	if strings.TrimSpace(e.EventID) == "" {
		e.EventID = NewEventID()
	} else {
		e.EventID = cleanID(e.EventID)
	}
	if e.At.IsZero() {
		e.At = time.Now()
	}
	e.At = e.At.UTC()
	e.Subject = cleanID(e.Subject)
	e.Provider = cleanID(e.Provider)
	e.Model = cleanID(e.Model)
	e.Engine = cleanID(e.Engine)
	e.Worker = cleanID(e.Worker)
	e.InputTokens = nonNegative(e.InputTokens)
	e.OutputTokens = nonNegative(e.OutputTokens)
	e.CachedTokens = nonNegative(e.CachedTokens)
	e.AudioSeconds = cleanSeconds(e.AudioSeconds)
	e.FileSeconds = cleanSeconds(e.FileSeconds)
	return e
}

func nonNegative(n int64) int64 {
	if n < 0 {
		return 0
	}
	return n
}

func cleanSeconds(s float64) float64 {
	if math.IsNaN(s) || math.IsInf(s, 0) || s < 0 {
		return 0
	}
	return s
}

// cleanID keeps the characters a provider, model, engine, computer or episode
// id is made of and turns anything else into "_", so no sentence, newline or
// quoted value survives. It is then bounded to MaxFieldLen.
func cleanID(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n >= MaxFieldLen {
			break
		}
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '.', r == '_', r == '-', r == ':', r == '/', r == '+', r == '=', r == '@':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
		n++
	}
	return b.String()
}
