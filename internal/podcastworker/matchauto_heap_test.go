package podcastworker

// The matcher's memory at the listing bound, in a process capped at 1 GiB. It
// takes minutes, so it runs only when asked:
//
//	PODCAST_MATCH_HEAP_EPISODES=3000 go test ./internal/podcastworker -run TestMatcherHeap -v

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/podcastmatch"
)

type probeBackend struct {
	*fakeMatchBackend
	words []string
}

func (b *probeBackend) Transcript(_ context.Context, _, guid string) ([]Segment, error) {
	n, _ := strconv.Atoi(strings.TrimPrefix(guid, "p"))
	r := rand.New(rand.NewSource(int64(n)))
	z := rand.NewZipf(r, 1.07, 4, uint64(len(b.words)-1))
	var segs []Segment
	for at := 0.0; at < 45*60; at += 6 {
		var s []string
		for i := 0; i < 16; i++ {
			s = append(s, b.words[z.Uint64()])
		}
		segs = append(segs, Segment{Start: at, End: at + 5.8, Text: strings.Join(s, " ") + "."})
	}
	return segs, nil
}

func TestMatcherHeapAtTheListingBound(t *testing.T) {
	N, _ := strconv.Atoi(os.Getenv("PODCAST_MATCH_HEAP_EPISODES"))
	if N == 0 {
		t.Skip()
	}
	r := rand.New(rand.NewSource(1))
	words := make([]string, 60000)
	for i := range words {
		l := 3 + r.Intn(8)
		w := make([]byte, l)
		for j := range w {
			w[j] = byte('a' + r.Intn(26))
		}
		words[i] = string(w)
	}
	b := &probeBackend{fakeMatchBackend: newFakeMatch(), words: words}
	b.front = nil
	for i := 0; i < 100; i++ {
		var tw, dw []string
		for j := 0; j < 10; j++ {
			tw = append(tw, words[r.Intn(3000)])
			dw = append(dw, words[r.Intn(3000)], words[r.Intn(3000)])
		}
		b.front = append(b.front, frontStory(fmt.Sprintf("/s/%d", i), "The "+strings.Join(tw, " "), strings.Join(dw, " "), 1, matchNow.Add(-2*time.Hour)))
	}
	b.eps = nil
	for i := 0; i < N; i++ {
		id := fmt.Sprintf("p%d", i)
		b.eps = append(b.eps, EpisodeInfo{EpisodeID: id, FeedURL: "f", GUID: id, Show: "S", Title: id, Published: matchNow.Add(-5 * time.Hour), HasTranscript: true})
	}
	var peakInuse, peakAlloc, peakSys atomic.Uint64
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		var ms runtime.MemStats
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
			runtime.ReadMemStats(&ms)
			peakInuse.Store(max(peakInuse.Load(), ms.HeapInuse))
			peakAlloc.Store(max(peakAlloc.Load(), ms.HeapAlloc))
			peakSys.Store(max(peakSys.Load(), ms.Sys-ms.HeapReleased))
		}
	}()
	m := &Matcher{B: b, Params: podcastmatch.DefaultParams, Now: func() time.Time { return matchNow }, Logf: t.Logf}
	for run := 1; run <= 2; run++ {
		start := time.Now()
		if _, err := m.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		t.Logf("run %d: %d episodes in %s; peak HeapInuse %d MiB, HeapAlloc %d MiB, Sys-Released %d MiB", run, N, time.Since(start).Round(time.Second), peakInuse.Load()>>20, peakAlloc.Load()>>20, peakSys.Load()>>20)
		for i := range b.front {
			b.front[i].LatestRevision++
		}
	}
	close(stop)
	<-done
	if peakInuse.Load() > 400<<20 {
		t.Errorf("peak HeapInuse %d MiB, over 400 MiB", peakInuse.Load()>>20)
	}
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	t.Logf("retained after GC: %d MiB", ms.HeapAlloc>>20)
	runtime.KeepAlive(m)
}
