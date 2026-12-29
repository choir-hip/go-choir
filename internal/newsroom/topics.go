package newsroom

import (
	"fmt"
	"time"

	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// ReportPath is a routing trace. It records no claim that a parent
// authored new prose or made a second independent judgment.
func (e *Engine) reportPath(origin string) ([]string, error) {
	var path []string
	for id := origin; id != worldmachine.NewsroomFrontEntityID; id = worldmachine.NewsroomBeatParentEntityID(id) {
		if e.desks[id] == nil {
			return nil, fmt.Errorf("missing reporting desk %q", id)
		}
		path = append(path, id)
	}
	if len(path) == 0 {
		return nil, fmt.Errorf("front cannot nominate itself")
	}
	return append(path, worldmachine.NewsroomFrontEntityID), nil
}

type TopicLoad struct {
	Started  int `json:"started"`
	Finished int `json:"finished"`
}

type TopicSplit struct {
	Parent   string                         `json:"parent"`
	Child    string                         `json:"child"`
	At       time.Time                      `json:"at"`
	Evidence worldmachine.BeatSplitEvidence `json:"evidence"`
	Previous TopicLoad                      `json:"previous"`
	Current  TopicLoad                      `json:"current"`
	Pending  int                            `json:"pending"`
}

// Only propose children. Routing, spending and promotion require separate
// decisions. Compare starts with completions over equal (start,end] windows.
func (e *Engine) topicSplits(snap *worldmachine.Snapshot, at time.Time) []TopicSplit {
	w := worldmachine.DefaultBeatWindowDays * 24 * time.Hour
	mid := at.Add(-w)
	start := mid.Add(-w)
	if start.Before(e.sc.Start) {
		return nil
	}
	var out []TopicSplit
	for _, p := range worldmachine.DetectBeatSplits(snap, at, worldmachine.BeatSplitOptions{}) {
		if e.desks[p.ParentDeskID] == nil {
			continue
		}
		s := TopicSplit{Parent: p.ParentDeskID, Child: p.ProposedEntityID, At: at, Evidence: p.Evidence}
		for _, r := range e.research {
			if r.TopicDeskID != p.ParentDeskID || len(r.Requests) == 0 || r.StartedAt.After(at) {
				continue
			}
			c := e.captures[r.Requests[0].CaptureID]
			if c == nil || len(sharedStrings(c.delivery.Entities, p.TopicEntities)) == 0 {
				continue
			}
			if r.StartedAt.After(mid) {
				s.Current.Started++
			} else if r.StartedAt.After(start) {
				s.Previous.Started++
			}
			if r.Status == "pending" {
				s.Pending++
			}
			if t := r.CompletedAt; t != nil && !t.After(at) {
				if t.After(mid) {
					s.Current.Finished++
				} else if t.After(start) {
					s.Previous.Finished++
				}
			}
		}
		if s.Pending > 0 && s.Previous.Started > s.Previous.Finished && s.Current.Started > s.Current.Finished {
			out = append(out, s)
		}
	}
	return out
}

// BeatReport groups exact selections in editorial order. The fixture
// parent retains every selected child item and its original score.
type BeatReport struct {
	DeskID     string          `json:"desk_id"`
	Selections []BeatSelection `json:"selections"`
}

type BeatSelection struct {
	OriginDeskID  string  `json:"origin_desk_id"`
	NominationID  string  `json:"nomination_id"`
	PublicationID string  `json:"publication_id"`
	RevisionID    string  `json:"revision_id"`
	Significance  float64 `json:"significance"`
}

func beatReports(candidates []editionCandidate) []BeatReport {
	var reports []BeatReport
	byCategory := map[string]int{}
	for _, c := range candidates {
		i, ok := byCategory[c.category]
		if !ok {
			i = len(reports)
			byCategory[c.category] = i
			reports = append(reports, BeatReport{DeskID: c.category})
		}
		reports[i].Selections = append(reports[i].Selections, BeatSelection{
			OriginDeskID:  c.pub.BeatID,
			NominationID:  c.nominationID,
			PublicationID: c.pub.PublicationID,
			RevisionID:    c.rev.RevisionID,
			Significance:  c.rev.Prominence,
		})
	}
	return reports
}
