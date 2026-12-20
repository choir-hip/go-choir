package podcastworker

// K20 station C1, podcast hook. Failure list (written before the hook):
//
//  1. a stored transcript emits no meter event, or one with the wrong seconds;
//  2. a transcript the platform refused is metered as stored;
//  3. the event carries transcript text, a word, or the enclosure URL;
//  4. a failing, panicking or stalled sink fails the PutTranscript.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/shadowmeter"
)

type sinkRecorder struct {
	mu  sync.Mutex
	got []shadowmeter.Event
}

func (s *sinkRecorder) Emit(e shadowmeter.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, e)
}

type panicMeter struct{}

func (panicMeter) Emit(shadowmeter.Event) { panic("meter exploded") }

func transcriptServer(t *testing.T, status int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func sampleResult() Result {
	return Result{
		Seconds: 1800.5, FileSeconds: 1801,
		Segments: []Segment{{Start: 0, End: 2, Text: "a secret sentence about a private matter"}},
	}
}

func TestPutTranscriptEmitsOneShadowEvent(t *testing.T) {
	srv := transcriptServer(t, http.StatusOK)
	c, err := NewClient(srv.URL, "k")
	if err != nil {
		t.Fatal(err)
	}
	rec := &sinkRecorder{}
	c.Meter = rec
	c.WorkerID = "node-a"
	if err := c.PutTranscript(context.Background(), "ep-1", "tstt", sampleResult()); err != nil {
		t.Fatal(err)
	}
	if len(rec.got) != 1 {
		t.Fatalf("events = %+v", rec.got)
	}
	e := rec.got[0]
	if e.Kind != shadowmeter.KindPodcastTranscript || e.Subject != "ep-1" || e.Engine != "tstt" || e.Worker != "node-a" ||
		e.AudioSeconds != 1800.5 || e.FileSeconds != 1801 {
		t.Fatalf("event = %+v", e)
	}
	raw, _ := json.Marshal(e)
	if strings.Contains(string(raw), "secret sentence") || strings.Contains(string(raw), srv.URL) {
		t.Fatalf("event carries transcript text or a URL: %s", raw)
	}
}

func TestRefusedTranscriptIsNotMetered(t *testing.T) {
	srv := transcriptServer(t, http.StatusUnprocessableEntity)
	c, _ := NewClient(srv.URL, "k")
	rec := &sinkRecorder{}
	c.Meter = rec
	if err := c.PutTranscript(context.Background(), "ep-1", "tstt", sampleResult()); err == nil {
		t.Fatal("expected the refusal")
	}
	if len(rec.got) != 0 {
		t.Fatalf("a refused transcript was metered: %+v", rec.got)
	}
}

func TestFailingMeterNeverFailsPutTranscript(t *testing.T) {
	srv := transcriptServer(t, http.StatusOK)
	stalled := shadowmeter.NewSpool(shadowmeter.SpoolOptions{Buffer: 2, MaxPending: 2, FlushInterval: time.Millisecond, Logf: func(string, ...any) {}})
	closeCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	defer stalled.Close(closeCtx)
	for name, sink := range map[string]shadowmeter.Sink{
		"panic":                  panicMeter{},
		"no store (spool fills)": stalled,
		"default log sink":       nil,
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := NewClient(srv.URL, "k")
			c.Meter = sink
			start := time.Now()
			for i := 0; i < 100; i++ {
				if err := c.PutTranscript(context.Background(), "ep", "tstt", sampleResult()); err != nil {
					t.Fatalf("PutTranscript failed because of the meter: %v", err)
				}
			}
			if d := time.Since(start); d > 5*time.Second {
				t.Fatalf("100 stores took %s", d)
			}
		})
	}
}
