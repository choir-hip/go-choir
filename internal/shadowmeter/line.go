package shadowmeter

import (
	"encoding/json"
	"log"
	"regexp"
	"strconv"
	"strings"
)

// LinePrefix starts every journal line a worker without a database writes. The
// podcast worker has no control database, so its meter is its journal: one
// line per transcript stored, which the report reads back.
const LinePrefix = "autocapital-shadow: "

// FormatLine renders an event as one journal line (no newline inside).
func FormatLine(e Event) string {
	raw, _ := json.Marshal(e.Sanitized())
	return LinePrefix + string(raw)
}

// ParseLine reads an event back from a journal line that holds LinePrefix
// anywhere in it (a log timestamp or a systemd prefix may precede it).
func ParseLine(line string) (Event, bool) {
	i := strings.Index(line, LinePrefix)
	if i < 0 {
		return Event{}, false
	}
	var e Event
	dec := json.NewDecoder(strings.NewReader(strings.TrimSpace(line[i+len(LinePrefix):])))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil {
		return Event{}, false
	}
	if !ValidKind(e.Kind) || strings.TrimSpace(e.EventID) == "" || e.At.IsZero() {
		return Event{}, false
	}
	return e.Sanitized(), true
}

// LogSink writes each event as one journal line. It is the sink of a process
// with no database (the podcast worker) and never fails.
type LogSink struct {
	// Logf defaults to log.Print.
	Logf func(string, ...any)
}

// Emit writes the event's line.
func (l LogSink) Emit(e Event) {
	defer func() { _ = recover() }()
	if !ValidKind(e.Kind) {
		return
	}
	logf := l.Logf
	if logf == nil {
		logf = func(f string, a ...any) { log.Printf(f, a...) }
	}
	logf("%s", FormatLine(e))
}

// LogCall is one finished gateway model call read from the gateway's own
// inference log (the reconciliation's second witness).
type LogCall struct {
	Subject      string
	Provider     string
	Model        string
	InputTokens  int64
	OutputTokens int64
	CachedTokens int64
}

var inferenceLine = regexp.MustCompile(`(?:streaming )?inference succeeded for autoputer (\S+) \(provider=(\S+) tokens=(\d+)\+(\d+) cached=(\d+) .*?model=(\S+?)\)\s*$`)

// ParseInferenceLine reads one gateway success line (handlers.go
// inferenceSuccessLine). The line's prefix through text_len is parsed by
// scripts and must stay byte-identical, so this parser is safe against the
// fields appended after it.
func ParseInferenceLine(line string) (LogCall, bool) {
	m := inferenceLine.FindStringSubmatch(line)
	if m == nil {
		return LogCall{}, false
	}
	in, err1 := strconv.ParseInt(m[3], 10, 64)
	out, err2 := strconv.ParseInt(m[4], 10, 64)
	cached, err3 := strconv.ParseInt(m[5], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return LogCall{}, false
	}
	return LogCall{Subject: m[1], Provider: m[2], Model: m[6], InputTokens: in, OutputTokens: out, CachedTokens: cached}, true
}
