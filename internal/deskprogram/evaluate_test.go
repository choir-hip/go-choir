package deskprogram

import (
	"context"
	"fmt"
	"os"
	"testing"
)

func TestRankBoundary(t *testing.T) {
	s := Snapshot{Cutoff: 7, Clock: 10, Rows: []Vote{
		{"a", "r", "science", 1, .8, 1, true},
		{"a", "r", "world", 2, .9, 1, true},
		{"b", "q", "world", 1, .6, 1, true},
	}}
	good := []byte(`{"observed":7,"beats":["science","world"],"slots":["a","b"],"ids":["a","b"],"versions":["r","q"],"ranks":[1,2],"scores":[0.8,0.6]}`)
	got, err := s.validate(good)
	if err != nil || len(got) != 2 || len(got[0].Origins) != 2 {
		t.Fatal(got, err)
	}
	for _, raw := range []string{
		`{"observed":7}`,
		`{"observed":6,"ids":[],"versions":[],"ranks":[],"scores":[]}`,
		`{"observed":7,"ids":["a"],"versions":["x"],"ranks":[1],"scores":[1]}`,
		`{"observed":7,"ids":["a"],"versions":["r"],"ranks":[2],"scores":[1]}`,
		`{"observed":7,"ids":["a"],"versions":["r"],"ranks":[1],"scores":[-1]}`,
		`{"observed":7,"ids":["a","a"],"versions":["r","r"],"ranks":[1,2],"scores":[1,1]}`,
	} {
		if _, err := s.validate([]byte(raw)); err == nil {
			t.Fatal(raw)
		}
	}
	if bin := os.Getenv("CHOIR_RANK_TEST_BIN"); bin != "" {
		out, err := evaluate(context.Background(), bin, s)
		if err != nil || len(out) != 2 || out[0].Score != .8 || out[1].Publication != "b" {
			t.Fatal(out, err)
		}
	}
	s.Rows[1].Revision = "stale"
	if _, err := s.validate(good); err == nil {
		t.Fatal("conflicting paths")
	}
	s.Rows[1].Revision = "r"
	s.Rows[1].Allowed = false
	if _, err := s.validate(good); err == nil {
		t.Fatal("denied")
	}
}

func TestAllCategoryPlacements(t *testing.T) {
	bin := os.Getenv("CHOIR_RANK_TEST_BIN")
	if bin == "" {
		t.Skip("requires pinned Exact binary")
	}
	var s Snapshot
	for i := 0; i < 300; i++ {
		s.Rows = append(s.Rows, Vote{fmt.Sprintf("p%03d", i), "r", fmt.Sprintf("beat%d", i/30), i%30 + 1, .8, 1, true})
	}
	out, err := evaluate(t.Context(), bin, s)
	if err != nil || len(out) != 300 || out[0].Publication != "p000" || out[299].Publication != "p299" || !out[29].Visible || out[30].Visible {
		t.Fatal(len(out), err)
	}
	for _, test := range []struct {
		rank             int
		strength, weight float64
		want             string
	}{
		{1, .9, 1, "b"}, {2, .9, 1, "a"}, {1, .2, 1, "a"}, {1, .9, .5, "a"},
	} {
		s.Rows = []Vote{{"a", "r", "us", 1, .6, 1, true}, {"b", "s", "world", test.rank, test.strength, test.weight, true}, {"a", "r", "fallback", 0, 1, 1, true}, {"c", "t", "fallback", 0, .1, 1, true}}
		got, err := evaluate(t.Context(), bin, s)
		if err != nil || len(got) != 3 || got[0].Publication != test.want || got[2].Publication != "c" {
			t.Fatal(test, got, err)
		}
	}
}

func TestTimedPlacement(t *testing.T) {
	bin := os.Getenv("CHOIR_RANK_TEST_BIN")
	if bin == "" {
		t.Skip("requires pinned Exact")
	}
	s := Snapshot{Clock: 10, Lead: "b", Until: 11, Rows: []Vote{{"a", "r", "world", 1, .8, 1, true}, {"b", "s", "us", 2, .5, 1, true}}}
	for i, want := range []string{"b", "a"} {
		s.Clock = int64(10 + i)
		got, err := evaluate(t.Context(), bin, s)
		if err != nil || len(got) != 2 || got[0].Publication != want {
			t.Fatal(got, err)
		}
	}
}

func TestWeightPreservesRelativeStrength(t *testing.T) {
	bin := os.Getenv("CHOIR_RANK_TEST_BIN")
	if bin == "" {
		t.Skip("requires pinned Exact")
	}
	s := Snapshot{Clock: 10, Lead: "a", Until: 11, Rows: []Vote{{"a", "r", "world", 1, .8, 1, true}, {"b", "s", "us", 1, .8, 2, true}}}
	got, err := evaluate(t.Context(), bin, s)
	if err != nil || len(got) != 2 || got[0].Publication != "a" || got[0].Score != .5 || got[1].Score != 1 {
		t.Fatal(got, err)
	}
}

func TestTruncatedSlots(t *testing.T) {
	s := Snapshot{Rows: []Vote{{"a", "r", "world", 1, .8, 1, true}}}
	if _, err := s.validate([]byte(`{"observed":0,"beats":["world"],"slots":[],"ids":["a"],"versions":["r"],"ranks":[1],"scores":[0.8]}`)); err == nil {
		t.Fatal("truncated slots accepted")
	}
}
