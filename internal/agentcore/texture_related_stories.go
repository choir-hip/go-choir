package agentcore

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const textureRelatedLimit = 5

type textureStoryCorpus interface {
	researchtools.PublishedSearcher
	researchtools.PublishedStoryReader
	related(context.Context, string) []researchtools.PublishedPiece
}

type textureCorpusClient struct {
	*researchtools.CorpusdCaptureSink
}

func (c textureCorpusClient) related(ctx context.Context, route string) []researchtools.PublishedPiece {
	q := url.Values{"route": {route}, "limit": {strconv.Itoa(textureRelatedLimit)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/internal/platform/publications/related?"+q.Encode(), nil)
	if err != nil {
		return nil
	}
	client := c.Client
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	var answer struct {
		Links []struct {
			PublicationID string `json:"publication_id"`
			Route         struct{ Bare, Permalink string }
		}
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&answer) != nil {
		return nil
	}
	var hits []researchtools.PublishedPiece
	for _, link := range answer.Links[:min(len(answer.Links), textureRelatedLimit)] {
		hits = append(hits, researchtools.PublishedPiece{Kind: "story", PublicationID: link.PublicationID, RoutePath: firstNonEmpty(link.Route.Permalink, link.Route.Bare)})
	}
	return hits
}

// Only the admitted opening headline and lead can leave the computer. Never use a
// mutable document title, revision, reader request or inbox text for search.
func (rt *Runtime) textureRelatedStories(ctx context.Context, rec *types.RunRecord, doc types.Document, existing []texturewrite.FrameRelated) []texturewrite.FrameRelated {
	sink, ok := rt.publishedStoryReader().(*researchtools.CorpusdCaptureSink)
	if !ok || sink == nil || sink.BaseURL == "" || doc.TrajectoryID == "" || rec.RunID == "" {
		return existing
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ctx = withKernelReader(ctx)
	owner, computer := rec.OwnerID, rec.ComputerID
	labels, err := rt.runLabelsStrict(ctx, owner, computer, rec.RunID)
	if err != nil || !onlyPublishAutoPrivate(labels.Union(types.NewLabelSet(rec.Labels...)).Strings()) {
		return existing
	}
	trajectory, err := rt.store.GetLifecycleTrajectory(ctx, owner, computer, doc.TrajectoryID)
	if err != nil {
		return existing
	}
	opening, allowed, err := rt.storyOpeningIfOfferable(ctx, owner, computer, store.StoryDocument{Document: doc, Trajectory: trajectory})
	if err != nil || !allowed {
		return existing
	}
	if ok, _ := rt.publishAutoProvenance(ctx, owner, computer, doc.DocID); !ok {
		return existing
	}
	candidate, _ := storyCandidateOf(doc, *opening)
	query := cutBytes(safeLine(candidate.Headline+" "+candidate.Lede), 240)
	route, _ := rt.relatedStoryInfo(ctx, owner, computer, doc.DocID)
	fresh := readTextureStories(ctx, textureCorpusClient{sink}, types.StoryPublicationID(owner, doc.DocID), route, query)
	if len(fresh) == 0 {
		return existing
	}
	rt.taintRun(rec.RunID, types.NewLabelSet(types.LabelWorldUntrusted))
	return mergeTextureRelated(owner, existing, fresh)
}

func readTextureStories(ctx context.Context, c textureStoryCorpus, self, route, query string) []texturewrite.FrameRelated {
	var out []texturewrite.FrameRelated
	seen := map[string]bool{self: true, route: true}
	hydrate := func(hits []researchtools.PublishedPiece) {
		for _, hit := range hits[:min(len(hits), textureRelatedLimit)] {
			if ctx.Err() != nil {
				return
			}
			ref, ok := texturewrite.ParsePublishedStoryRef(hit.RoutePath)
			id, valid := texturewrite.ParsePublishedStoryRef(hit.PublicationID)
			if !ok || !valid || id.PublicationID != hit.PublicationID || hit.Kind != "story" ||
				!strings.HasPrefix(hit.RoutePath, "/pub/texture/") || seen[ref.Route] || seen[hit.PublicationID] {
				continue
			}
			// Snippets and deks may be clipped, stale or synthesized. Quote only
			// contiguous text from the active publication version itself.
			story, _, err := c.ReadPublishedStory(ctx, ref, 0, 2048)
			if err != nil || story == nil || story.SourceKind != "publication_version" ||
				story.PublicationID != hit.PublicationID || story.PublicationVersionID == "" ||
				story.RoutePath != ref.Route || story.Revision <= 0 ||
				(ref.Revision != 0 && ref.Revision != story.Revision) ||
				story.PermalinkPath != ref.Route+"/v"+strconv.Itoa(story.Revision) {
				continue
			}
			lead := textureStoryLead(story)
			if lead == "" {
				continue
			}
			seen[ref.Route], seen[story.PublicationID] = true, true
			out = append(out, texturewrite.FrameRelated{
				Relation: "related", Title: cutBytes(safeLine(story.Title), 140),
				Route: story.PermalinkPath, PublicationID: story.PublicationID,
				UpdatedAt: cutBytes(safeLine(story.PublishedAt), 35), Lead: lead,
				ProvenanceLabels: []string{types.LabelWorldUntrusted},
			})
		}
	}
	if route != "" {
		hydrate(c.related(ctx, route))
	}
	if len(out) == 0 && query != "" && ctx.Err() == nil {
		if ans, err := c.SearchPublished(ctx, query, textureRelatedLimit); err == nil {
			hydrate(ans.Pieces)
		}
	}
	return out
}

func textureStoryLead(story *researchtools.PublishedStoryResult) string {
	for _, block := range story.Blocks {
		text := strings.TrimSpace(block.Text)
		if block.Kind == "heading" || text == "" || text == story.Title {
			continue
		}
		// Truncate at controls rather than splice words into a fabricated quote.
		if i := strings.IndexFunc(text, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) }); i >= 0 {
			text = text[:i]
		}
		if lead := strings.TrimSpace(cutBytes(text, 300)); lead != "" {
			return lead
		}
	}
	return ""
}

// Keep WM provenance and event IDs when the corpus pins the same story.
// Put verified sources first so the frame byte budget cannot bury them.
func mergeTextureRelated(owner string, old, fresh []texturewrite.FrameRelated) []texturewrite.FrameRelated {
	var rest []texturewrite.FrameRelated
	for _, r := range old {
		matched := false
		for i, s := range fresh {
			if r.PublicationID == s.PublicationID ||
				(r.DocID != "" && types.StoryPublicationID(owner, r.DocID) == s.PublicationID) ||
				(r.Route != "" && bareStoryRouteFromPermalink(r.Route) == bareStoryRouteFromPermalink(s.Route)) {
				r.Title, r.Route, r.PublicationID, r.UpdatedAt, r.Lead = s.Title, s.Route, s.PublicationID, s.UpdatedAt, s.Lead
				r.ProvenanceLabels = types.NewLabelSet(r.ProvenanceLabels...).Union(types.NewLabelSet(types.LabelWorldUntrusted)).Strings()
				fresh[i] = r
				matched = true
				break
			}
		}
		if !matched {
			rest = append(rest, r)
		}
	}
	kept, _ := texturewrite.BoundFrameRelated(texturewrite.FrameRelatedHeader, append(fresh, rest...))
	return kept
}
