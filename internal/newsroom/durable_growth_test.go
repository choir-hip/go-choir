package newsroom

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
)

// Failures: repeated reuse recopies history, replay loses rows, a corrected
// prefix becomes a blind append, or an incompatible base accepts a suffix.
func TestResearchDeltaGrowth(t *testing.T) {
	var prev, rebuilt durableEngineSnapshot
	var total, half int
	r := ResearchRun{ID: "r", QuestionKey: "q", Sufficient: true, Status: "completed"}
	for i := 1; i <= 64; i++ {
		id := fmt.Sprintf("r-%04d", i)
		r.Requests = append(r.Requests, ResearchRequest{ID: id, QuestionKey: "q", DeskID: "d"})
		r.Reuses = append(r.Reuses, ResearchReuse{RequestID: id, ResultID: "result", DeskID: "d"})
		copyRun := r
		cur := durableEngineSnapshot{PersistVersion: uint64(i), Research: map[string]*ResearchRun{"r": &copyRun}, ResearchOrder: []string{"r"}}
		d := diffEngineSnapshot(&prev, &cur, uint64(i), Batch{ID: id}, "digest", nil)
		b, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		total += len(b)
		if i == 32 {
			half = total
		}
		var wire durableEngineDelta
		if err = json.Unmarshal(b, &wire); err != nil {
			t.Fatal(err)
		}
		if err = applyEngineDelta(&rebuilt, &wire); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(rebuilt.Research, cur.Research) {
			t.Fatalf("replay %d", i)
		}
		prev = cur
	}
	t.Logf("bytes32=%d bytes64=%d ratio=%.3f", half, total, float64(total)/float64(half))
	if total > half*5/2 {
		t.Fatal("research growth exceeds linear budget")
	}
}

func TestResearchDeltaPrefix(t *testing.T) {
	base := ResearchRun{ID: "run", Requests: []ResearchRequest{{ID: "first"}}}
	next := base
	next.Requests = append(next.Requests, ResearchRequest{ID: "second"})
	next.Reuses = []ResearchReuse{{RequestID: "second"}}
	prev := durableEngineSnapshot{Research: map[string]*ResearchRun{"legacyKey": &base}}
	cur := durableEngineSnapshot{Research: map[string]*ResearchRun{"legacyKey": &next}}
	delta := diffEngineSnapshot(&prev, &cur, 1, Batch{}, "", nil)
	if len(delta.ResearchUpsert) != 0 {
		t.Fatal("unchanged prefix was copied")
	}
	base.Requests = []ResearchRequest{{ID: "different"}}
	if err := applyEngineDelta(&prev, delta); err == nil || prev.PersistVersion != 0 {
		t.Fatal("wrong base advanced")
	}
	replacement := diffEngineSnapshot(&prev, &cur, 1, Batch{}, "", nil)
	if len(replacement.ResearchUpsert) != 1 {
		t.Fatal("correction must replace")
	}
	replacement.Schema = "choir.newsroom-durable-engine-delta.v1"
	if err := applyEngineDelta(&prev, replacement); err != nil || !reflect.DeepEqual(prev.Research, cur.Research) {
		t.Fatalf("legacy replacement: %v", err)
	}
}
