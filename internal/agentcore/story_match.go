package agentcore

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// Story matching. The router used to know a story only through the captures it
// had itself disposed of, so a second event about one incident, sharing no
// capture with the story, opened a second story. The event layer now offers the
// paper's recent live stories in the SAME Jev call that resolves the captures
// (one extra choice question per capture), keeps the match on the event and the
// membership, and the Capture Router feeds or quietly attaches to that story.
//
// Only a story the paper may publish to anyone is offered or matched: this
// owner's and computer's, live, publish-auto, opened by the admitter, with no
// owner-private label on its opening Cast beyond the ones a publish-auto story
// carries by construction. What Jev is shown of a story comes from that
// opening Cast alone, which does not change. The document's title and its
// revisions are never read for it, so a later revision (private, unrecorded or
// tainted) cannot reach the call, and each candidate costs the same however
// long the story's history is.

var (
	// eventStoryListTimeout bounds the candidate-story read of a flush; the
	// flush keeps only candidates checked before the deadline.
	eventStoryListTimeout = 10 * time.Second
	// storyKnownOriginsTimeout bounds all the reads of one matched story's
	// origins together, so they never stall a flush.
	storyKnownOriginsTimeout = 15 * time.Second
)

const (
	// eventStoryHorizon is how recently a story must have been written to be
	// offered; eventStoryCandidates how many are offered; eventStoryScan the
	// first page of newest documents read to find them.
	eventStoryHorizon       = 72 * time.Hour
	eventStoryCandidates    = 60
	eventStoryScan          = 240
	eventStoryHeadlineRunes = 200
	eventStoryTextRunes     = 240
)

// storyCandidate is one held story as a flush offers it to Jev.
type storyCandidate struct {
	DocID string
	// Headline, MainPoint and Lede are the opening Cast's own words.
	Headline, MainPoint, Lede string
	Updated                   time.Time
}

// storyOpeningIfOfferable returns a live story's opening Cast when the story
// may be offered to Jev and matched by the router.
func (rt *Runtime) storyOpeningIfOfferable(ctx context.Context, ownerID, computerID string, story store.StoryDocument) (*types.CommitmentRecord, bool, error) {
	trajectory := story.Trajectory
	if !types.StoryPublishesAuto(trajectory) || trajectory.SubjectRefs[types.StoryRefOriginDesk] != deskmanifest.AdmitterName() {
		return nil, false, nil
	}
	openingID := strings.TrimSpace(trajectory.SubjectRefs[types.StoryRefOpeningRecord])
	if openingID == "" {
		return nil, false, nil
	}
	opening, err := rt.store.GetCommitmentRecord(ctx, ownerID, computerID, openingID)
	if err != nil {
		return nil, false, err
	}
	if opening == nil || opening.Cast == nil || opening.Cast.Publish != types.CastPublishAuto || !castFromAdmitter(*opening, ownerID) {
		return nil, false, nil
	}
	if !onlyPublishAutoPrivate(opening.Provenance.Labels) {
		return nil, false, nil
	}
	return opening, true, nil
}

// onlyPublishAutoPrivate reports whether every owner-private label is one a
// publish-auto story carries by construction.
func onlyPublishAutoPrivate(labels []string) bool {
	for _, label := range labels {
		if worldmachine.IsOwnerPrivateLabel(label) && !publishAutoLabels[strings.TrimSpace(label)] {
			return false
		}
	}
	return true
}

// storyCandidateOf describes a story by its opening Cast. ok is false when the
// Cast names no headline: there is nothing to offer.
func storyCandidateOf(doc types.Document, opening types.CommitmentRecord) (storyCandidate, bool) {
	var packet types.EvidencePacket
	if opening.Cast.EvidencePacket != nil {
		packet = *opening.Cast.EvidencePacket
	}
	var first types.EvidenceCapture
	if len(packet.Captures) > 0 {
		first = packet.Captures[0]
	}
	// The router's own objective and main point say nothing about the incident.
	objective := ""
	if opening.Directive != nil {
		objective = strings.TrimSpace(opening.Directive.Objective)
	}
	if objective == captureRouterOpenObjective {
		objective = ""
	}
	point := strings.TrimSpace(opening.Cast.MainPoint)
	if point == captureRouterMainPoint {
		point = ""
	}
	lead := ""
	if len(packet.LeadSummaries) > 0 {
		lead = packet.LeadSummaries[0]
	}
	c := storyCandidate{
		DocID:     doc.DocID,
		Headline:  firstNonEmpty(strings.TrimSpace(packet.Headline), objective, strings.TrimSpace(first.Title)),
		MainPoint: point,
		Lede:      intakeClip(firstNonEmpty(strings.TrimSpace(lead), strings.TrimSpace(first.Lead), strings.TrimSpace(first.Passage)), eventStoryTextRunes),
		Updated:   doc.UpdatedAt,
	}
	return c, c.Headline != ""
}

// eventStoryCandidates are the recent stories one flush offers, newest first.
// Keep only checked openings, even if a later lookup fails.
func (rt *Runtime) eventStoryCandidates(ctx context.Context, ownerID, computerID string) []storyCandidate {
	ctx, cancel := context.WithTimeout(withKernelReader(ctx), eventStoryListTimeout)
	defer cancel()
	out := make([]storyCandidate, 0, eventStoryCandidates)
	err := rt.store.VisitRecentStoryDocuments(ctx, ownerID, computerID, time.Now().UTC().Add(-eventStoryHorizon), eventStoryScan, eventStoryCandidates, func(story store.StoryDocument) bool {
		opening, ok, err := rt.storyOpeningIfOfferable(ctx, ownerID, computerID, story)
		if err != nil {
			log.Printf("event layer: story candidate %s not offered: %v", story.Document.DocID, err)
			return true
		}
		if !ok {
			return true
		}
		if c, ok := storyCandidateOf(story.Document, *opening); ok {
			out = append(out, c)
		}
		return len(out) < eventStoryCandidates && ctx.Err() == nil
	})
	if err != nil {
		log.Printf("event layer: story candidate scan stopped after %d eligible stories: %v", len(out), err)
	}
	return out
}

// storyMatchable reports whether a matched story may still be acted on: the
// same checks a candidate passed, read again by primary key.
func (rt *Runtime) storyMatchable(ctx context.Context, ownerID, computerID, docID string) (bool, error) {
	ctx = withKernelReader(ctx)
	story, ok, err := rt.store.LiveStoryDocument(ctx, ownerID, computerID, docID)
	if err != nil || !ok {
		return false, err
	}
	_, ok, err = rt.storyOpeningIfOfferable(ctx, ownerID, computerID, story)
	return ok, err
}

// storyKnownOrigins are the Law L9 publishers and counted origins a story
// already holds: of the captures it was opened with or fed (their
// EvidencePackets and memberships), and of the captures its head cites. The
// read is bounded by the story's newest records and its head's citations.
func (rt *Runtime) storyKnownOrigins(ctx context.Context, ownerID, computerID, docID string, metaCache map[string]routerCaptureMeta) (origins, publishers map[string]bool, err error) {
	origins, publishers = map[string]bool{}, map[string]bool{}
	add := func(publisher, origin string) {
		publisher = strings.ToLower(strings.TrimSpace(publisher))
		if publisher == "" {
			return
		}
		publishers[publisher] = true
		origins[strings.ToLower(firstNonEmpty(strings.TrimSpace(origin), publisher))] = true
	}
	ctx, cancel := context.WithTimeout(withKernelReader(ctx), storyKnownOriginsTimeout)
	defer cancel()
	recs, _, err := rt.newestInboxRecords(ctx, ownerID, computerID, deskmanifest.DocumentInbox(docID), storyMaterialMaxRecords)
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]bool{}
	for _, rec := range recs {
		var ids []string
		if rec.Disposition != nil && rec.Disposition.Kind == types.DispositionFeed {
			ids = rec.Disposition.Captures
		}
		if rec.IsCast() && rec.Cast != nil && deskmanifest.IsAdmitterInbox(rec.SenderInbox) {
			ids = rec.Cast.Captures
			if packet := rec.Cast.EvidencePacket; packet != nil {
				for _, c := range packet.Captures {
					add(c.Publisher, c.Origin)
				}
			}
		}
		for _, id := range ids {
			if id = strings.TrimSpace(id); id == "" || seen[id] {
				continue
			}
			seen[id] = true
			m, ok, err := rt.store.EventMembershipOf(ctx, ownerID, computerID, id)
			if err != nil {
				return nil, nil, err
			}
			if ok {
				// A tentative member never counted toward its event, but the
				// story holds its page all the same.
				m.Tentative = false
				add(eventMembershipCountedOrigin(m))
				continue
			}
			if meta := rt.readRouterCaptureMeta(ctx, id, metaCache); meta.Verified && meta.Public {
				prov := captureProvenanceForRecord(meta.URL, "", meta.Title, meta.Lead)
				add(prov.Publisher, prov.countedOrigin())
			}
		}
	}
	// Research may have cited outlets no router record names.
	if rt.TextureCaptures() == nil {
		return origins, publishers, nil
	}
	doc, err := rt.store.GetLifecycleDocument(ctx, ownerID, computerID, docID)
	if err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(doc.CurrentRevisionID) == "" {
		return origins, publishers, nil
	}
	rev, err := rt.store.GetLifecycleRevision(ctx, ownerID, computerID, doc.CurrentRevisionID)
	if err != nil {
		return nil, nil, err
	}
	cited, citedOrigins, _, err := rt.citedProvenanceInScope(ctx, ownerID, computerID, docID, rev)
	if err != nil {
		// Unreadable citations only make a feed more likely, never a second story.
		log.Printf("capture router: story %s citations not counted: %v", docID, err)
		return origins, publishers, nil
	}
	for _, p := range cited {
		publishers[p] = true
	}
	for _, o := range citedOrigins {
		origins[o] = true
	}
	return origins, publishers, nil
}
