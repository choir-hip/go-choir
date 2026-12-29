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
	if run.DeskID != fixtureResearchActor || run.BeatSlug != "sports/basketball" || len(run.Casts) != 3 || run.Casts[0].Inbox != run.Casts[1].Inbox {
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
	for i := 0; i < 10; i++ {
		d := sc.Batches[i].Deliveries[0]
		d.CaptureID = "geo-" + d.CaptureID
		d.DeliveryID = d.CaptureID
		d.URL += "/geo"
		d.Entities = []string{"entity:weather"}
		sc.Batches[i].Deliveries = append([]Delivery{d}, sc.Batches[i].Deliveries...)
	}
	replay(1)
	// The same document arrived through geography first. Sports still
	// sees the independent documents tagged for its own investigation.
	for i := 0; i < 10; i++ {
		ds := sc.Batches[i].Deliveries
		ds[0].URL, ds[0].Questions = ds[1].URL, nil
	}
	replay(1)
	// Move the first window's sports tags past the boundary. They
	// cannot supply the previous cluster after the fact.
	original := sc.Batches[0].Deliveries[1]
	original.DeliveredAt = sc.Batches[0].At // later batch, old delivery stamp
	sc.Batches[0].Deliveries = sc.Batches[0].Deliveries[:1]
	sc.Batches[5].Deliveries = append(sc.Batches[5].Deliveries, original)
	replay(0)
	sc.Batches[5].Deliveries = sc.Batches[5].Deliveries[:2]
	sc.Batches[0].Deliveries = append(sc.Batches[0].Deliveries, original)
	for i := 0; i < 10; i++ {
		sc.Batches[i].Deliveries = sc.Batches[i].Deliveries[1:]
	}
	// The original supplies density. Only a later annotation asks a question.
	for i := 0; i < 10; i++ {
		d := sc.Batches[i].Deliveries[0]
		d.CaptureID = "zz-" + d.CaptureID
		d.DeliveryID = d.CaptureID
		d.Entities = append(d.Entities, "entity:retag")
		sc.Batches[i].Deliveries[0].Questions = nil
		sc.Batches[i].Deliveries = append(sc.Batches[i].Deliveries, d)
	}
	replay(1)
	for i := 0; i < 10; i++ {
		sc.Batches[i].Deliveries[0].Questions = sc.Batches[i].Deliveries[1].Questions
		sc.Batches[i].Deliveries = sc.Batches[i].Deliveries[:1]
	}
	// Retag one of four documents as an apparent fifth arrival.
	saved := sc.Batches[9].Deliveries[0]
	copy := sc.Batches[7].Deliveries[0]
	copy.CaptureID, copy.DeliveryID, copy.Questions = saved.CaptureID, saved.DeliveryID, saved.Questions
	copy.URL += "/"
	copy.Entities = append(copy.Entities, "entity:extra")
	sc.Batches[9].Deliveries[0] = copy
	replay(0)
	sc.Batches[9].Deliveries[0] = saved
	sc.Start = base.Add(time.Second)
	replay(0)
	sc.Start = base
	for i := 0; i < 10; i++ {
		sc.Research = append(sc.Research, ResearchFixture{QuestionKey: sc.Batches[i].ID, Question: "resolved?", Answer: "yes", Sufficient: true, EvidenceCaptureIDs: []string{sc.Batches[i].ID}, EvidenceSource: "wire"})
	}
	replay(0)
	for i := range sc.Research {
		sc.Research[i].Sufficient = false
	}
	replay(1)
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

func TestContextDoesNotCorroborate(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	e, err := Open(ctx, sc, RunOptions{ProjectionPath: t.TempDir() + "/db"})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	for i := range sc.Batches {
		if err := e.ProcessBatch(ctx, i); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := e.wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range e.publications {
		for _, r := range p.Revisions {
			if len(r.ContextRevisionIDs) == 0 {
				continue
			}
			outlets := worldmachine.UnderlyingOutlets(snap, r.RevisionEventID)
			for _, id := range r.ContextRevisionIDs {
				for _, other := range e.publications {
					for _, v := range other.Revisions {
						if v.RevisionID == id && containsString(outlets.VisitedEvents, v.RevisionEventID) {
							t.Fatal("unrelated context counted as corroboration", id)
						}
					}
				}
			}
		}
	}
}

func TestNewSharedQuestionReadsBothHistories(t *testing.T) {
	sc := mustScenario(t)
	sc.Batches[1].Deliveries[0].Questions = nil
	sc.Batches[1].Deliveries[1].Questions = nil
	sc.Batches[7].Deliveries[0].Questions = nil
	for i, d := range sc.Batches[1].Deliveries[:2] {
		d.DeliveryID = fmt.Sprintf("shared-%d", i)
		d.Questions = []string{"shared-new"}
		sc.Batches[9].Deliveries = append(sc.Batches[9].Deliveries, d)
	}
	r, err := RunOffline(context.Background(), sc, RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	run := findResearch(t, r, "shared-new")
	if len(run.Requests) != 2 {
		t.Fatal("missing subscriber")
	}
	for _, req := range run.Requests {
		for _, pub := range r.Publications {
			if pub.IncidentID == run.Requests[0].IncidentID || pub.IncidentID == run.Requests[1].IncidentID {
				if !containsString(req.PriorRevisionIDs, pub.Revisions[0].RevisionID) {
					t.Fatal("missing shared context", req.PriorRevisionIDs)
				}
			}
		}
	}
}

func TestMissingParentRefused(t *testing.T) {
	sc := mustScenario(t)
	sc.Beats = append(sc.Beats, worldmachine.NewsroomBeatSpec{Slug: "missing/child", TopicEntities: []string{"entity:child"}})
	if _, err := normalizeScenario(sc); err == nil {
		t.Fatal("missing parent accepted")
	}
}

func TestCachedReplyHasDistinctCredit(t *testing.T) {
	run := findResearch(t, mustReceipt(t), "arena-closure-cause")
	for i, report := range run.Reports {
		cached := run.Casts[i].Precommit.ForecastKind == "research_reuse"
		if run.Attributions[i].ResultUse != report.SubjectRefs["result_use"] || (report.SubjectRefs["result_use"] == "reuse") != cached {
			t.Fatal("ambiguous report")
		}
	}
}
