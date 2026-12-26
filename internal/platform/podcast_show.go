package platform

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/sourcecontract"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

// A page is read through the published admission boundary. No feed URL,
// enclosure, private subscription or transcript dump is part of the catalog.
type podcastShowPage struct {
	Body     texturedoc.DocV2          `json:"body_doc"`
	Sources  []texturedoc.SourceEntity `json:"source_entities"`
	Review   TakeRespondsTo            `json:"review"`
	Clips    []podcastShowItem         `json:"latest_clips"`
	Episodes []podcastShowItem         `json:"episodes"`
	Next     string                    `json:"next,omitempty"`
}
type podcastShowItem struct {
	canonical      string
	startMS, endMS int
	Title          string                   `json:"title"`
	Published      time.Time                `json:"published"`
	Review         TakeRespondsTo           `json:"review"`
	URI            string                   `json:"uri,omitempty"`
	Version        string                   `json:"version,omitempty"`
	Excerpt        *texturedoc.Transclusion `json:"excerpt,omitempty"`
}

func (s *Service) publicShow(ctx context.Context, id string) (*podcastFeedRow, error) {
	og, err := s.podcastStore()
	if err != nil {
		return nil, err
	}
	feeds, err := s.featuredFeedSet(ctx, og)
	if err != nil {
		return nil, err
	}
	for norm, listed := range feeds {
		if listed && podcastFeedID(norm) == id {
			row, err := s.getPodcastFeed(ctx, og, norm)
			if err != nil {
				return nil, err
			}
			if row != nil && row.Norm == norm {
				return row, nil
			}
			break
		}
	}
	return nil, errPodcastNotReadable
}

func (s *Service) podcastReviewTarget(ctx context.Context, route string) (TakeRespondsTo, error) {
	var zero TakeRespondsTo
	if id, ok := strings.CutPrefix(route, "podcast:show:"); ok {
		row, err := s.publicShow(ctx, id)
		if err != nil {
			return zero, err
		}
		title := row.Show
		if title == "" {
			title = row.Title
		}
		return TakeRespondsTo{Route: route, Title: title}, nil
	}
	id, ok := strings.CutPrefix(route, "podcast:ep:")
	if !ok || len(id) != 27 || !strings.HasPrefix(id, "ep-") {
		return zero, errPodcastNotReadable
	}
	og, err := s.podcastStore()
	if err != nil {
		return zero, err
	}
	ep, err := s.getPodcastEpisode(ctx, og, id)
	if err != nil {
		return zero, err
	}
	if ep == nil || ep.EpisodeID != id {
		return zero, errPodcastNotReadable
	}
	norm, err := NormalizeFeedURL(ep.FeedURL)
	if err != nil {
		return zero, errPodcastNotReadable
	}
	if _, err = s.publicShow(ctx, podcastFeedID(norm)); err != nil {
		return zero, err
	}
	return TakeRespondsTo{Route: route, Title: ep.Title}, nil
}

func (item *podcastShowItem) cite(r *PublishedPodcastResponse, id string) {
	ref := texturedoc.Ref{SourceEntityID: id}
	item.URI, item.Version, item.canonical = r.URL, r.VersionHash, r.CanonicalID
	item.startMS, item.endMS = int(math.Round(r.StartSec*1000)), int(math.Round(r.EndSec*1000))
	for _, block := range r.Blocks {
		if r.ClipID != "" && block.Kind != "podcast_clip" {
			continue
		}
		// The shared read includes overlapping segments. Only quote a
		// complete segment contained in the evidence interval.
		if (block.StartSec != nil && *block.StartSec < r.StartSec) || (block.EndSec != nil && *block.EndSec > r.EndSec) {
			continue
		}
		quote := block.Text
		if strings.TrimSpace(quote) == "" || len([]rune(quote)) > texturedoc.MaxTransclusionRunes {
			continue
		}
		candidate := &texturedoc.Transclusion{ID: "quote-" + id, Type: texturedoc.BlockTransclusion, Ref: ref, Quote: quote, DerivedFrom: []texturedoc.Ref{ref}}
		doc := texturedoc.DocV2{Schema: texturedoc.SchemaV2, Doc: texturedoc.RootV2{Type: "doc", Attrs: texturedoc.RootAttrs{ID: "excerpt"}, Content: []texturedoc.BlockV2{{Transclusion: candidate}}}}
		if texturedoc.ValidateV2(doc, []texturedoc.SourceEntity{item.source(id)}) == nil {
			item.Excerpt = candidate
			return
		}
	}
}

func (item podcastShowItem) source(key string) texturedoc.SourceEntity {
	kind, surface := sourcecontract.SourceKindTranscript, sourcecontract.OpenSurfaceTranscript
	if strings.HasPrefix(item.URI, "podcast:clip:") {
		kind, surface = sourcecontract.SourceKindAudio, sourcecontract.OpenSurfaceAudio
	}
	return texturedoc.SourceEntity{SourceEntityID: key, Target: texturedoc.SourceTarget{Kind: kind, URI: item.URI, ID: item.canonical, Metadata: map[string]any{"version_hash": item.Version, "episode_id": strings.TrimPrefix(item.Review.Route, "podcast:ep:")}},
		Selectors: []texturedoc.SourceSelector{{Kind: sourcecontract.SelectorKindTimestampRange, Data: map[string]any{"start_ms": item.startMS, "end_ms": item.endMS}}},
		Display:   texturedoc.SourceDisplay{Mode: "numbered_ref", Title: item.Title}, Evidence: texturedoc.SourceEvidence{State: sourcecontract.EvidenceStateAvailable, OpenSurface: surface}, Provenance: texturedoc.SourceEntityProvenance{CreatedBy: "podcast_show"}}
}

func (s *Service) podcastShow(ctx context.Context, id, query, after string) (podcastShowPage, error) {
	var page podcastShowPage
	row, err := s.publicShow(ctx, id)
	if err != nil {
		return page, err
	}
	page.Review = TakeRespondsTo{Route: "podcast:show:" + id, Title: row.Show}
	if page.Review.Title == "" {
		page.Review.Title = row.Title
	}
	episodes, clips, err := s.showCatalog.read(ctx, s.ogStore(), row.Norm)
	if err != nil {
		return page, err
	}
	if query = strings.ToLower(strings.TrimSpace(query)); query != "" {
		var matches []PodcastEpisode
		for _, ep := range episodes {
			if strings.Contains(strings.ToLower(ep.Title), query) {
				matches = append(matches, ep)
			}
		}
		episodes = matches
	}
	if after != "" {
		for len(episodes) > 0 && episodes[0].EpisodeID != after {
			episodes = episodes[1:]
		}
		if len(episodes) == 0 {
			return page, podcastInvalid("invalid episode cursor")
		}
		episodes = episodes[1:]
	}
	// Reserve half the document's transclusions for the latest clips.
	const half = texturedoc.MaxTransclusions / 2
	if after == "" && query == "" {
		active := map[string]map[string]bool{}
		for _, c := range clips {
			key := "clips:" + c.Story.Route
			if _, ok := active[key]; !ok {
				doc, e := s.getPodcastIndex(ctx, s.ogStore(), key)
				if e != nil {
					return page, e
				}
				active[key] = podcastSet(doc.Clips)
			}
			if !active[key][c.ClipID] {
				continue
			}
			r, e := s.ReadPublishedPodcast(ctx, PublishedPodcastQuery{ClipID: c.ClipID})
			if errors.Is(e, errPodcastNotReadable) {
				continue
			}
			if e != nil {
				return page, e
			}
			item := podcastShowItem{Title: r.EpisodeTitle, Published: c.Published, Review: TakeRespondsTo{Route: "podcast:ep:" + r.EpisodeID, Title: r.EpisodeTitle}}
			item.cite(r, c.ClipID)
			if item.Excerpt != nil {
				page.Clips = append(page.Clips, item)
			}
			if len(page.Clips) == half {
				break
			}
		}
	}
	const limit = 50
	remaining := texturedoc.MaxTransclusions - len(page.Clips)
	if len(episodes) > limit {
		page.Next = episodes[limit-1].EpisodeID
		episodes = episodes[:limit]
	}
	for _, ep := range episodes {
		item := podcastShowItem{Title: ep.Title, Published: ep.Published, Review: TakeRespondsTo{Route: "podcast:ep:" + ep.EpisodeID, Title: ep.Title}}
		if remaining > 0 && ep.HasTranscript && ep.DurationSeconds >= 5 {
			start, end := 0.0, min(ep.DurationSeconds, 60.0)
			r, e := s.ReadPublishedPodcast(ctx, PublishedPodcastQuery{EpisodeID: ep.EpisodeID, Start: &start, End: &end})
			if e == nil {
				item.cite(r, ep.EpisodeID)
				if item.Excerpt != nil {
					remaining--
				}
			} else if !errors.Is(e, errPodcastNotReadable) && !errors.Is(e, ErrPodcastInvalid) {
				return page, e
			}
		}
		page.Episodes = append(page.Episodes, item)
	}
	err = page.buildDocument(id)
	return page, err
}

func (h *Handler) servePodcastShow(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	for key := range q {
		if key != "show_id" && key != "q" && key != "after" {
			writeJSON(w, 400, apiError{Error: "mixed podcast selectors"})
			return
		}
	}
	page, err := h.service.podcastShow(r.Context(), q.Get("show_id"), q.Get("q"), q.Get("after"))
	if errors.Is(err, errPodcastNotReadable) {
		writeJSON(w, 404, apiError{Error: "show unavailable"})
		return
	}
	if err != nil {
		podcastFail(w, "read show", err)
		return
	}
	writeJSON(w, 200, page)
}

// Build a current read projection. Published reviews pin the returned version
// independently, so a feed update cannot rewrite their quoted evidence.
func (p *podcastShowPage) buildDocument(id string) error {
	root := texturedoc.RootV2{Type: "doc", Attrs: texturedoc.RootAttrs{ID: id}}
	valid := func(b texturedoc.BlockV2, entities []texturedoc.SourceEntity) bool {
		return texturedoc.ValidateV2(texturedoc.DocV2{Schema: texturedoc.SchemaV2, Doc: texturedoc.RootV2{Type: "doc", Attrs: root.Attrs, Content: []texturedoc.BlockV2{b}}}, entities) == nil
	}
	paragraph := func(key, title string) {
		if strings.TrimSpace(title) == "" {
			return
		}
		block := texturedoc.BlockV2{Prose: &texturedoc.Node{Type: "paragraph", Attrs: map[string]any{"id": key}, Content: []texturedoc.Node{{Type: "text", Text: title}}}}
		if valid(block, nil) {
			root.Content = append(root.Content, block)
		}
	}
	paragraph("show-title", p.Review.Title)
	for _, group := range []struct {
		label, key string
		items      []podcastShowItem
	}{{"Latest clips", "clips", p.Clips}, {"Episodes", "episodes", p.Episodes}} {
		if len(group.items) == 0 {
			continue
		}
		paragraph(group.key, group.label)
		for i := range group.items {
			item := &group.items[i]
			key := strings.TrimPrefix(item.Review.Route, "podcast:ep:")
			if item.Excerpt != nil {
				key = item.Excerpt.Ref.SourceEntityID
			}
			paragraph("title-"+key, item.Title)
			if item.Excerpt == nil {
				continue
			}
			p.Sources = append(p.Sources, item.source(key))
			block := texturedoc.BlockV2{Transclusion: item.Excerpt}
			root.Content = append(root.Content, block)
		}
	}
	if len(root.Content) == 0 {
		paragraph("empty", "No episodes yet")
	}
	p.Body = texturedoc.DocV2{Schema: texturedoc.SchemaV2, Doc: root}
	return texturedoc.ValidateV2(p.Body, p.Sources)
}
