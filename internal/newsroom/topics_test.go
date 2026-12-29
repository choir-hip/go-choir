package newsroom

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func TestCategoryReports(t *testing.T) {
	sc := mustScenario(t)
	sc.Beats = append(sc.Beats, worldmachine.NewsroomBeatSpec{Slug: "basketball", ParentBeatSlug: "sports", TopicEntities: []string{"entity:basketball"}})
	r, err := RunOffline(context.Background(), sc, RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	child := worldmachine.NewsroomBeatEntityID("sports/basketball")
	parent := worldmachine.NewsroomBeatEntityID("sports")
	run := findResearch(t, r, "arena-closure-cause")
	if run.TopicDeskID != child || len(run.Casts) != 2 || run.Casts[0].Inbox != run.Casts[1].Inbox {
		t.Fatal("wrong investigation assignment")
	}
	matched := false
	for _, ed := range r.Editions {
		for _, report := range ed.BeatReports {
			if report.DeskID != parent {
				continue
			}
			for _, pin := range report.Selections {
				if pin.OriginDeskID == child && pin.RevisionID != "" && pin.NominationID != "" {
					matched = true
				}
			}
		}
	}
	if !matched {
		t.Fatal("missing category selection from child")
	}
	for _, n := range r.Front.Nominations {
		if n.OriginDeskID == child && n.Kind == "publication_revision" {
			if n.FromDeskID != parent || len(n.ReportPath) != 3 || n.ReportPath[0] != child || n.ReportPath[1] != parent || n.ReportPath[2] != worldmachine.NewsroomFrontEntityID {
				t.Fatalf("lost parent report %+v", n)
			}
			return
		}
	}
	t.Fatal("missing child report")
}

func TestResearchPressure(t *testing.T) {
	sc := mustScenario(t)
	base := sc.Start
	w := worldmachine.DefaultBeatWindowDays * 24 * time.Hour
	sc.Batches = nil
	for i := 0; i < 10; i++ {
		id := fmt.Sprintf("source-%d", i)
		at := base.Add(w/2 + time.Duration(i/5)*w + time.Duration(i)*time.Minute)
		d := Delivery{DeliveryID: id, CaptureID: id, Title: "Swarm research", Body: "Robotics testing", Publisher: []string{"reuters.com", "apnews.com"}[i%2], URL: "https://example.invalid/" + id, Entities: []string{"entity:basketball", "entity:robotics"}, Questions: []string{id}}
		sc.Batches = append(sc.Batches, Batch{ID: id, At: at, Deliveries: []Delivery{d}})
	}
	sc.Batches = append(sc.Batches, Batch{ID: "end", At: base.Add(2 * w)})
	replay := func(want int) {
		t.Helper()
		r, err := RunOffline(context.Background(), sc, RunOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if len(r.TopicSplits) != want {
			t.Fatalf("got proposals %+v want %d", r.TopicSplits, want)
		}
	}
	replay(1)
	sc.Start = base.Add(time.Second)
	replay(0)
	sc.Start = base
	for i := 0; i < 10; i++ {
		sc.Research = append(sc.Research, ResearchFixture{QuestionKey: sc.Batches[i].ID, Question: "resolved?", Answer: "yes", Sufficient: true, EvidenceCaptureIDs: []string{sc.Batches[i].ID}, EvidenceSource: "wire"})
	}
	replay(0)
	sc.Research = nil
	for i := 0; i < 5; i++ {
		sc.Batches[i].Deliveries[0].Entities = []string{"entity:basketball", "entity:unrelated"}
	}
	replay(0)
	for i := 0; i < 5; i++ {
		sc.Batches[i].Deliveries[0].Entities = []string{"entity:basketball", "entity:robotics"}
	}
	for i := 0; i < 10; i++ {
		sc.Batches[i].Deliveries[0].Questions = []string{"single"}
	}
	replay(0)
}
