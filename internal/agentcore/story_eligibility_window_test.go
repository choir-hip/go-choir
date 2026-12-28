package agentcore

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// Fail on a leaked private opening, lost control, or ambiguous matchability.
// Count the actual handles after request packing without invoking a provider.
func TestStoryEligibilityWindow(t *testing.T) {
	rt, _, owner, computer := clusterRuntime(t, map[string]eventAnswer{}, map[string]string{})
	ctx := context.Background()
	open := func(i int, label string) string {
		return openRoutedStory(t, rt, owner, computer, fmt.Sprintf("window-%d", i), fmt.Sprintf("Public event %d", i), []string{types.OwnerPrivateLabel(label)})
	}
	target := open(0, "capture")
	for i := 1; i < 60; i++ {
		open(i, "capture")
	}
	private := ""
	for n := 59; n <= 61; n++ {
		if n == 60 {
			private = open(n, "mail")
		}
		if n == 61 {
			open(n, "capture")
		}
		offered := rt.eventStoryCandidates(ctx, owner, computer)
		idx := &eventIndex{events: map[string]*eventView{}, byCapture: map[string]string{}}
		_, _, a, _, split := eventPrepareChunk(idx, nil, []eventInput{capItem("repeat", "Public event 0", "https://example.org/0", "Public event 0")}, time.Now().UTC(), offered)
		if split {
			t.Fatal("unexpected split")
		}
		found := false
		for _, doc := range a.stories {
			if doc == private {
				t.Fatal("private opening disclosed")
			}
			found = found || doc == target
		}
		ok, err := rt.storyMatchable(ctx, owner, computer, target)
		if err != nil || !ok {
			t.Fatalf("direct matchability %v %v", ok, err)
		}
		fmt.Printf("window newer=%d eligible=%d packed=%d original=%v direct=%v\n", n, len(offered), len(a.stories), found, ok)
		if found != (n <= 60) || len(a.stories) != 60 {
			t.Fatalf("newer=%d original=%v packed=%d", n, found, len(a.stories))
		}
	}
}
