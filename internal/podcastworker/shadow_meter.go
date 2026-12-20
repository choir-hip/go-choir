package podcastworker

import (
	"os"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/shadowmeter"
)

// meterTranscript records one stored transcript for the K20 shadow meter
// (station C1, docs/design/autocapital-compute-credits-and-source-matching-2026-12-20.md
// section 3.4: "Podcast transcription"). It carries the episode id, the engine,
// the worker, and the audio and file seconds the platform was just told: no
// word, no segment, no URL. It runs after a successful store only, so the meter
// counts what the platform holds, and it returns nothing: a failing or
// panicking sink never fails or delays the store.
func (c *Client) meterTranscript(episodeID, engine string, r Result) {
	defer func() { _ = recover() }()
	sink := c.Meter
	if sink == nil {
		sink = shadowmeter.LogSink{}
	}
	worker := strings.TrimSpace(c.WorkerID)
	if worker == "" {
		worker, _ = os.Hostname() // a machine name tells Node A from Node B in the measurement
	}
	sink.Emit(shadowmeter.Event{
		Kind:         shadowmeter.KindPodcastTranscript,
		Subject:      episodeID,
		Engine:       engine,
		Worker:       worker,
		AudioSeconds: r.Seconds,
		FileSeconds:  r.FileSeconds,
	})
}
