package newsroom

import (
	"fmt"
	"slices"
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
	if snap == nil {
		return nil
	}
	// ResolveBeat chooses one terminal. Combine tags within that terminal
	// only. A report can inform multiple verticals, but cannot be refreshed
	// by another delivery or gain tags from beyond a window's cutoff.
	type route struct{ report, beat string }

	reportBySource := map[string]string{}
	for _, c := range e.captures {
		src, ok := snap.Sources[c.sourceID]
		if !ok {
			continue
		}
		reportBySource[src.ID] = reportIdentity(c.delivery)
	}
	window := func(end time.Time) *worldmachine.Snapshot {
		view := *snap
		view.Sources = make(map[string]worldmachine.Source)
		first := map[string]time.Time{}
		byRoute := map[route]worldmachine.Source{}
		for _, c := range e.captures {
			src, ok := snap.Sources[c.sourceID]
			if !ok || c.observedAt.After(end) || src.ArrivedAt.After(end) {
				continue
			}
			key := route{reportBySource[src.ID], c.beatID}
			if t, ok := first[key.report]; !ok || src.ArrivedAt.Before(t) {
				first[key.report] = src.ArrivedAt
			}
			if prior, ok := byRoute[key]; ok {
				if prior.ArrivedAt.Before(src.ArrivedAt) || (prior.ArrivedAt.Equal(src.ArrivedAt) && prior.ID < src.ID) {
					src, prior = prior, src
				}
				src.Mentions = normalizeStrings(append(slices.Clone(src.Mentions), prior.Mentions...))
				slices.Sort(src.Mentions)
			}
			byRoute[key] = src
		}
		for key, src := range byRoute {
			if !first[key.report].After(end.Add(-w)) {
				continue
			}
			view.Sources[src.ID] = src
		}
		return &view
	}
	previous := map[string]worldmachine.BeatSplitProposal{}
	for _, p := range worldmachine.DetectBeatSplits(window(mid), mid, worldmachine.BeatSplitOptions{}) {
		previous[p.ProposedEntityID] = p
	}
	var out []TopicSplit
	for _, p := range worldmachine.DetectBeatSplits(window(at), at, worldmachine.BeatSplitOptions{}) {
		prior, ok := previous[p.ProposedEntityID]
		if !ok || prior.ParentDeskID != p.ParentDeskID || e.desks[p.ParentDeskID] == nil {
			continue
		}
		// Count the work on the actual reports supporting this proposal,
		// rather than incidental mentions of a co-occurring entity.
		supporting := map[string]bool{}
		for _, id := range prior.SourceIDs {
			supporting[reportBySource[id]] = true
		}
		for _, id := range p.SourceIDs {
			supporting[reportBySource[id]] = true
		}
		s := TopicSplit{Parent: p.ParentDeskID, Child: p.ProposedEntityID, At: at, Evidence: p.Evidence}
		for _, r := range e.research {
			// Each subscribing vertical sees one dependency. The run still
			// incurs cost only once, including when two desks ask together.
			if r.Status == "interrupted_by_restart" {
				continue
			}
			var joined time.Time
			for _, req := range r.Requests {
				if req.DeskID != p.ParentDeskID || req.At.After(at) {
					continue
				}
				if r.CompletedAt != nil && req.At.After(*r.CompletedAt) {
					continue
				}
				c := e.captures[req.CaptureID]
				if c != nil && supporting[reportBySource[c.sourceID]] {
					joined = req.At
					break
				}
			}
			if !joined.After(start) {
				continue
			}
			if joined.After(mid) {
				s.Current.Started++
			} else {
				s.Previous.Started++
			}
			if r.Status == "pending" || (r.Status == "completed" && !r.Sufficient) {
				s.Pending++
			}
			if t := r.CompletedAt; r.Sufficient && t != nil && !t.After(at) {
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

// BeatReport groups nominations before the front ranks or omits them. The fixture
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
