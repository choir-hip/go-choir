package platform

// Characterization of the merge contract as it stands, for a public duplicate
// D merged into a survivor S that later stops being public. These pin current
// behavior and state no new policy. Record:
// docs/problems/web-podcast-clip-merged-history-discovery-2026-12-27.md.
//
// Failure list, written before the tests:
//
//  M1. Merging D, or later hiding S, loses or rewrites one of D's immutable
//      versions (bundle, permalink, nav, version read, story blocks).
//  M2. Merged D stays in story discovery: front list, piece search, Ask story
//      rows, freshly computed Related links, or the unfiltered clips read.
//  M3. A read that names D (named clips read, direct clip read) stops serving
//      D's clip while D is public, including after S is hidden.
//  M4. Ask or Related clips change for merged D. Today they still carry D's
//      clip: clip discovery does not follow story discovery.
//  M5. A response carries S's title, dek, body, clip quote or clip audio after
//      S is hidden. The known exception is merged_into_route, whose slug holds
//      S's title words.
//  M6. S's clip stays public after S is hidden, on a cold or warm read.
//  M7. A Related answer cached before the merge changes. Today it is served
//      unchanged, link to S included (recorded gap,
//      web-related-cache-stale-nonclip-links-2026-12-26.md).

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

const (
	mergeProbeSurvivorDoc   = "doc-web-merge-survivor"
	mergeProbeSurvivorTitle = "Zyxqsurvivor headline"
	mergeProbeSurvivorSlug  = "zyxqsurvivor-headline"
	mergeProbeSurvivorBody  = "Survivorbody sentinel words for the merge probe."
	mergeProbeSurvivorQuote = "Zyxqclipquote only the survivor clip says these words."
	mergeProbeSurvivorAudio = "https://cdn.podcasts.example/web-merge/survivor.mp3"
	mergeProbeDupV1         = "Port target story body for the parity fixture."
	mergeProbeDupV2         = "Port target story revised body for the parity fixture."
	mergeProbeDupTitle      = "Port target story revised"
)

type mergeProbe struct {
	*webParityFixture
	survivor       *PublishTextureResponse
	survivorClipID string
	dupV1          *PublicationVersionRead
}

func newMergeProbe(t *testing.T) *mergeProbe {
	t.Helper()
	p := &mergeProbe{webParityFixture: newWebParityFixture(t)}
	s := p.f.svc
	ctx := context.Background()

	// D gets a second immutable version before the merge.
	republishWebParityStory(t, p.f, "doc-web-parity-target", 2, json.RawMessage(`{"visibility":"public","route":"public"}`))

	p.survivor = publishAs(t, s, "paper-owner", PublishModeAuto, mergeProbeSurvivorDoc, 1, mergeProbeSurvivorTitle, mergeProbeSurvivorBody, nil)
	ep := putWebParityEpisode(t, s, "https://podcasts.example/web-merge/survivor.xml", "survivor-ep", "Merge Probe Show", "Merge Probe Episode", mergeProbeSurvivorAudio)
	putTestTranscriptSegments(t, s, ep, []PodcastSegment{
		{Start: 0, End: 30, Text: strings.Repeat("filler words about the lagoon ", 30) + mergeProbeSurvivorQuote},
	}, false)
	if _, err := s.PutPodcastClips(ctx, []PodcastClipIn{
		{StoryRoute: p.survivor.RoutePath, EpisodeID: ep.EpisodeID, Start: 0, End: 30, Quote: mergeProbeSurvivorQuote, Support: 0.9},
	}); err != nil {
		t.Fatalf("PutPodcastClips: %v", err)
	}
	p.survivorClipID = podcastClipID(p.survivor.RoutePath, ep.EpisodeID, 0)

	base := p.f.emb.Override
	p.f.emb.Override = func(input string) []float32 {
		switch {
		case strings.Count(input, mergeProbeSurvivorQuote) >= 2,
			strings.Contains(input, mergeProbeSurvivorTitle),
			strings.Contains(input, "Survivorbody"):
			return basisVec(3)
		case strings.Contains(input, "filler words about the lagoon"):
			return basisVec(7)
		}
		return base(input)
	}
	if _, err := s.RunVectorPass(ctx); err != nil {
		t.Fatalf("RunVectorPass: %v", err)
	}

	v1, err := s.ReadPublicationVersion(ctx, p.target.PublicationVersionID)
	if err != nil {
		t.Fatalf("read D v1 before merge: %v", err)
	}
	p.dupV1 = v1
	return p
}

func (p *mergeProbe) merge(t *testing.T) {
	t.Helper()
	if _, err := p.f.svc.MergeDuplicatePublication(context.Background(), MergeDuplicateRequest{
		DuplicatePublicationID: p.target.PublicationID,
		SurvivorPublicationID:  p.survivor.PublicationID,
		Reason:                 "merge probe",
		ActorID:                "merge-probe",
	}); err != nil {
		t.Fatalf("merge D into S: %v", err)
	}
}

func mergeProbeJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// assertNoSurvivorContent refuses every S field other than the merge pointer.
func assertNoSurvivorContent(t *testing.T, label, raw string) {
	t.Helper()
	for _, sentinel := range []string{
		mergeProbeSurvivorTitle, "Survivorbody", mergeProbeSurvivorQuote, mergeProbeSurvivorAudio,
	} {
		if strings.Contains(raw, sentinel) {
			t.Fatalf("%s carries survivor content %q: %s", label, sentinel, raw)
		}
	}
}

func (p *mergeProbe) assertDuplicateHistory(t *testing.T) {
	t.Helper()
	s := p.f.svc
	ctx := context.Background()
	route := p.survivor.RoutePath

	bundle, err := s.GetPublicationBundleByRoute(ctx, p.target.RoutePath)
	if err != nil {
		t.Fatalf("D bundle: %v", err)
	}
	if bundle.Publication.State != "merged" || bundle.Version.Revision != 2 || bundle.Artifact.Content != mergeProbeDupV2 {
		t.Fatalf("D bundle = state %q rev %d content %q", bundle.Publication.State, bundle.Version.Revision, bundle.Artifact.Content)
	}
	permalink, err := s.GetPublicationBundleByRoute(ctx, p.target.RoutePath+"/v1")
	if err != nil || permalink.Artifact.Content != mergeProbeDupV1 {
		t.Fatalf("D v1 permalink = %+v err=%v", permalink, err)
	}
	nav, err := s.GetPublicationNavByRoute(ctx, p.target.RoutePath)
	if err != nil || nav.Nav.Latest != 2 {
		t.Fatalf("D nav = %+v err=%v", nav, err)
	}
	v1, err := s.ReadPublicationVersion(ctx, p.target.PublicationVersionID)
	if err != nil {
		t.Fatalf("D v1 version read: %v", err)
	}
	if v1.Content != p.dupV1.Content || v1.ManifestHash != p.dupV1.ManifestHash {
		t.Fatalf("D v1 changed: before %+v after %+v", p.dupV1, v1)
	}
	blocks, err := s.ReadPublishedStoryBlocks(ctx, PublishedStoryQuery{Route: p.target.RoutePath})
	if err != nil || blocks.Revision != 2 {
		t.Fatalf("D story blocks = %+v err=%v", blocks, err)
	}

	// The pointer is the one survivor-derived value, and its slug holds S's
	// title words.
	for label, got := range map[string]string{
		"bundle": bundle.MergedIntoRoute, "permalink": permalink.MergedIntoRoute,
		"nav": nav.MergedIntoRoute, "version read": v1.MergedIntoRoute,
	} {
		if got != route || !strings.Contains(got, mergeProbeSurvivorSlug) {
			t.Fatalf("D %s merged_into_route = %q, want %q", label, got, route)
		}
	}
	for label, v := range map[string]any{
		"D bundle": bundle, "D permalink": permalink, "D nav": nav, "D version read": v1, "D story blocks": blocks,
	} {
		assertNoSurvivorContent(t, label, mergeProbeJSON(t, v))
	}
}

// assertDiscovery reads every clip and story surface once. survivorPublic says
// whether S is still public.
func (p *mergeProbe) assertDiscovery(t *testing.T, label string, survivorPublic bool) {
	t.Helper()
	s := p.f.svc
	ctx := context.Background()

	titles := frontTitles(t, s)
	if hasTitle(titles, mergeProbeDupTitle) || hasTitle(titles, mergeProbeSurvivorTitle) != survivorPublic {
		t.Fatalf("%s front = %v", label, titles)
	}
	pieces, err := s.SearchPublishedPieces(ctx, "Port target", 10)
	if err != nil {
		t.Fatalf("%s piece search: %v", label, err)
	}
	for _, piece := range pieces.Pieces {
		if piece.PublicationID == p.target.PublicationID {
			t.Fatalf("%s piece search lists merged D: %+v", label, piece)
		}
	}

	clipIDs := func(name string, routes []string) []string {
		t.Helper()
		got, err := s.ListPodcastClips(ctx, routes, nil, 0)
		if err != nil {
			t.Fatalf("%s %s clips: %v", label, name, err)
		}
		if !survivorPublic {
			assertNoSurvivorContent(t, label+" "+name+" clips", mergeProbeJSON(t, got))
		}
		ids := []string{}
		for _, c := range got.Clips {
			ids = append(ids, c.ClipID)
		}
		slices.Sort(ids)
		return ids
	}
	want := func(ids ...string) []string {
		out := []string{}
		for _, id := range ids {
			if id != p.survivorClipID || survivorPublic {
				out = append(out, id)
			}
		}
		slices.Sort(out)
		return out
	}
	// The first pass uses whatever the previous phase cached; the second is cold.
	for _, temp := range []string{"warm", "cold"} {
		if temp == "cold" {
			s.podcastCache.reset()
		}
		if got := clipIDs(temp+" unfiltered", nil); !slices.Equal(got, want(p.controlClipID, p.survivorClipID)) {
			t.Fatalf("%s %s unfiltered clips = %v", label, temp, got)
		}
		if got := clipIDs(temp+" named D", []string{p.target.RoutePath}); !slices.Equal(got, want(p.targetClipID)) {
			t.Fatalf("%s %s named D clips = %v", label, temp, got)
		}
		if got := clipIDs(temp+" named D and S", []string{p.target.RoutePath, p.survivor.RoutePath}); !slices.Equal(got, want(p.targetClipID, p.survivorClipID)) {
			t.Fatalf("%s %s named D and S clips = %v", label, temp, got)
		}
	}

	direct, err := s.ReadPublishedPodcast(ctx, PublishedPodcastQuery{ClipID: p.targetClipID})
	if err != nil || direct.Quote != p.targetClipQuote {
		t.Fatalf("%s direct D clip = %+v err=%v", label, direct, err)
	}
	assertNoSurvivorContent(t, label+" direct D clip", mergeProbeJSON(t, direct))
	sDirect, err := s.ReadPublishedPodcast(ctx, PublishedPodcastQuery{ClipID: p.survivorClipID})
	if survivorPublic {
		if err != nil || sDirect.Quote != mergeProbeSurvivorQuote {
			t.Fatalf("%s direct S clip = %+v err=%v", label, sDirect, err)
		}
	} else if !errors.Is(err, errPodcastNotReadable) {
		t.Fatalf("%s direct S clip = %+v err=%v, want not readable", label, sDirect, err)
	}

	s.related.reset()
	ask, rawAsk := webParityAskHTTP(t, s, "Parity witness query")
	related, rawRelated := webParityRelatedHTTP(t, s, p.control.RoutePath)
	if askByTitle(ask, mergeProbeDupTitle) != nil {
		t.Fatalf("%s Ask lists merged D as a story: %v", label, askTitles(ask))
	}
	for _, link := range related.Links {
		if link.Route.Bare == p.target.RoutePath {
			t.Fatalf("%s fresh Related links merged D: %+v", label, related.Links)
		}
	}
	for name, clips := range map[string][]AskedPodcastClip{"Ask": ask.PodcastClips, "Related": related.PodcastClips} {
		if webParityClipByID(clips, p.targetClipID) == nil {
			t.Fatalf("%s %s dropped merged D's clip: %+v", label, name, clips)
		}
		if got := webParityClipByID(clips, p.survivorClipID) != nil; got != survivorPublic {
			t.Fatalf("%s %s survivor clip present=%v: %+v", label, name, got, clips)
		}
	}
	if !survivorPublic {
		// Featured transcript passages are standalone episode reads and are
		// not story-derived; only story text and the slug are refused here.
		for name, raw := range map[string]string{"Ask": rawAsk, "Related": rawRelated} {
			for _, sentinel := range []string{mergeProbeSurvivorTitle, "Survivorbody", mergeProbeSurvivorSlug} {
				if strings.Contains(raw, sentinel) {
					t.Fatalf("%s %s carries hidden survivor %q: %s", label, name, sentinel, raw)
				}
			}
		}
	}

	s.related.reset()
	own, rawOwn := webParityRelatedHTTP(t, s, p.target.RoutePath)
	if len(own.Links) != 0 || len(own.PodcastClips) != 0 || len(own.PodcastPassages) != 0 {
		t.Fatalf("%s fresh Related for merged D = %s", label, rawOwn)
	}
}

func TestWebMergedDuplicateHistoryAndDiscoveryAfterSurvivorHidden(t *testing.T) {
	hide := map[string]func(t *testing.T, p *mergeProbe){
		// Fixture-only state: no publication writer for it was found.
		"survivor withdrawn": func(t *testing.T, p *mergeProbe) {
			webParitySetPublicationState(t, p.f, webParityPublicationCanonical(t, mergeProbeSurvivorDoc), "withdrawn")
		},
		"survivor latest version private": func(t *testing.T, p *mergeProbe) {
			if _, err := p.f.svc.PublishTexture(context.Background(), PublishTextureRequest{
				OwnerID: "paper-owner", SourceDocID: mergeProbeSurvivorDoc,
				SourceRevisionID: mergeProbeSurvivorDoc + "-rev-2", RevisionNumber: 2,
				Title: mergeProbeSurvivorTitle, Content: "Survivorbody now private.",
				AccessPolicy: json.RawMessage(`{"visibility":"private","route":"public"}`),
				RequestedBy:  "paper-owner", PublishMode: PublishModeAuto,
			}); err != nil {
				t.Fatalf("publish private S v2: %v", err)
			}
		},
	}
	for name, mutate := range hide {
		t.Run(name, func(t *testing.T) {
			p := newMergeProbe(t)

			// Preconditions: both clips are discoverable before the merge.
			before, _ := webParityRelatedHTTP(t, p.f.svc, p.control.RoutePath)
			if webParityClipByID(before.PodcastClips, p.targetClipID) == nil || webParityClipByID(before.PodcastClips, p.survivorClipID) == nil {
				t.Fatalf("precondition: Related clips before merge = %+v", before.PodcastClips)
			}
			if !hasTitle(frontTitles(t, p.f.svc), mergeProbeDupTitle) {
				t.Fatal("precondition: D absent from front before merge")
			}

			p.merge(t)
			p.assertDuplicateHistory(t)
			p.assertDiscovery(t, "merged, survivor public", true)

			mutate(t, p)
			p.assertDuplicateHistory(t)
			p.assertDiscovery(t, "merged, "+name, false)
		})
	}
}

func TestWebMergedDuplicateRelatedCachedBeforeMergeKeepsSurvivorLink(t *testing.T) {
	p := newMergeProbe(t)
	s := p.f.svc
	linksSurvivor := func(r *RelatedStories) bool {
		return slices.ContainsFunc(r.Links, func(l RelatedLink) bool {
			return l.Route.Bare == p.survivor.RoutePath && l.Title == mergeProbeSurvivorTitle
		})
	}

	s.related.reset()
	warm, raw := webParityRelatedHTTP(t, s, p.target.RoutePath)
	if warm.Partial || !linksSurvivor(warm) {
		t.Fatalf("precondition: cached Related for D does not link S: %s", raw)
	}

	p.merge(t)
	webParitySetPublicationState(t, p.f, webParityPublicationCanonical(t, mergeProbeSurvivorDoc), "withdrawn")

	// Recorded gap, pinned as it is: the fix for it should flip this.
	cached, raw := webParityRelatedHTTP(t, s, p.target.RoutePath)
	if !linksSurvivor(cached) {
		t.Fatalf("cached Related for D no longer links hidden S: %s", raw)
	}
	if webParityClipByID(cached.PodcastClips, p.survivorClipID) != nil {
		t.Fatalf("cached Related for D served hidden S's clip: %s", raw)
	}
}
