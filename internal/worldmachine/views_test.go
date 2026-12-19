package worldmachine_test

// K15 Track 3c-1 / Law L9 failure list (written before the code):
//  1. UnderlyingOutlets lower-cases the raw OriginPublisher without the
//     publisher-key sanitizer, so github.com/choir-hip/go-choir, arbitrary
//     github.com URLs, choire.news, aggregators or shorteners can count as an
//     independent external outlet. Every one must yield 0 outlets.
//  2. A Choir self-report source with non-empty SourceDeskID (oss-reporter,
//     lane-ci, or a Choir story) must never count as an external outlet, even
//     when its OriginPublisher is a real news domain.
//  3. Genuine external publishers still count and two distinct external
//     publishers corroborate (Law L9 floor >= 2 is not weakened).

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/worldmachine/laneci"
	"github.com/yusefmosiah/go-choir/internal/worldmachine/ossreporter"
)

func TestUnderlyingOutletsSanitizesPlatformAndChoirSelfReports(t *testing.T) {
	ctx := context.Background()
	wm := newMemoryWM(t)
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	// (1) Platform hosts, Choir-owned hosts, aggregators and shorteners are
	// never independent external outlets, even with SourceDeskID empty.
	attachTestSource(t, wm, worldmachine.Source{
		ID: "src:github-legacy", ArrivedAt: t0, BodyRef: "https://github.com/choir-hip/go-choir/releases/tag/v1",
		OriginPublisher: "github.com/choir-hip/go-choir", Mentions: []string{"ent:choir"},
	}, "ev:platform")
	attachTestSource(t, wm, worldmachine.Source{
		ID: "src:github-url", ArrivedAt: t0.Add(time.Second), BodyRef: "https://github.com/choir-hip/go-choir/commit/abc",
		OriginPublisher: "https://github.com/choir-hip/go-choir/commit/abc", Mentions: []string{"ent:choir"},
	}, "ev:platform")
	attachTestSource(t, wm, worldmachine.Source{
		ID: "src:choir-owned", ArrivedAt: t0.Add(2 * time.Second), BodyRef: "https://choir.news/stories/x",
		OriginPublisher: "choir.news", Mentions: []string{"ent:choir"},
	}, "ev:platform")
	attachTestSource(t, wm, worldmachine.Source{
		ID: "src:aggregator", ArrivedAt: t0.Add(3 * time.Second), BodyRef: "https://news.ycombinator.com/item?id=1",
		OriginPublisher: "news.ycombinator.com", Mentions: []string{"ent:choir"},
	}, "ev:platform")
	attachTestSource(t, wm, worldmachine.Source{
		ID: "src:shortener", ArrivedAt: t0.Add(4 * time.Second), BodyRef: "https://bit.ly/abc",
		OriginPublisher: "bit.ly", Mentions: []string{"ent:choir"},
	}, "ev:platform")

	// (2) Internal Choir desk self-reports are excluded even on a real domain.
	attachTestSource(t, wm, worldmachine.Source{
		ID: "src:oss-self", ArrivedAt: t0.Add(5 * time.Second), BodyRef: "https://github.com/choir-hip/go-choir/releases/tag/v1",
		OriginPublisher: "reuters.com", SourceDeskID: ossreporter.DeskID, Mentions: []string{"ent:choir"},
	}, "ev:platform")
	attachTestSource(t, wm, worldmachine.Source{
		ID: "src:laneci-self", ArrivedAt: t0.Add(6 * time.Second), BodyRef: "https://github.com/choir-hip/go-choir/actions/runs/1",
		OriginPublisher: laneci.OriginGitHubActions, SourceDeskID: laneci.SourceDeskID, Mentions: []string{"ent:choir"},
	}, "ev:platform")

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	uo := worldmachine.UnderlyingOutlets(snap, "ev:platform")
	if len(uo.Outlets) != 0 || uo.Corroborated(worldmachine.CorroborationMinOutlets) {
		t.Fatalf("platform/Choir self-report sources counted as outlets: %+v", uo)
	}

	// One real external publisher plus all the non-outlets stays at one outlet.
	attachTestSource(t, wm, worldmachine.Source{
		ID: "src:reuters", ArrivedAt: t0.Add(7 * time.Second), BodyRef: "https://www.reuters.com/tech/choir",
		OriginPublisher: "reuters.com", Mentions: []string{"ent:choir"},
	}, "ev:single")
	attachTestSource(t, wm, worldmachine.Source{
		ID: "src:github-extra", ArrivedAt: t0.Add(8 * time.Second), BodyRef: "https://github.com/choir-hip/go-choir/pull/1",
		OriginPublisher: "github.com/choir-hip/go-choir", Mentions: []string{"ent:choir"},
	}, "ev:single")
	snap, _ = wm.Snapshot(ctx)
	uo = worldmachine.UnderlyingOutlets(snap, "ev:single")
	if !reflect.DeepEqual(uo.Outlets, []string{"reuters.com"}) || uo.Corroborated(worldmachine.CorroborationMinOutlets) {
		t.Fatalf("single external + platform = %+v, want only [reuters.com] and uncorroborated", uo)
	}

	// (3) Two distinct real external publishers still corroborate.
	attachTestSource(t, wm, worldmachine.Source{
		ID: "src:ap", ArrivedAt: t0.Add(9 * time.Second), BodyRef: "https://apnews.com/article/choir",
		OriginPublisher: "apnews.com", Mentions: []string{"ent:choir"},
	}, "ev:single")
	snap, _ = wm.Snapshot(ctx)
	uo = worldmachine.UnderlyingOutlets(snap, "ev:single")
	if !reflect.DeepEqual(uo.Outlets, []string{"apnews.com", "reuters.com"}) || !uo.Corroborated(worldmachine.CorroborationMinOutlets) {
		t.Fatalf("two external publishers = %+v, want corroborated [apnews.com reuters.com]", uo)
	}
}
