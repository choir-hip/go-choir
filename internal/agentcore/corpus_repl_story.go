package agentcore

// Research REPL egress for the two tri-modal published-story verbs
// (yaegikernel/corpus_repl.go): choir.RelatedStories and choir.ReadStory.
// Both belong to grant corpus.read: only a desk holding that grant is served,
// and the host re-checks it (defense in depth beside the frame table).

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

var (
	relatedStoriesEgressTimeout = 8 * time.Second
	readStoryEgressTimeout      = 10 * time.Second
)

func looksLikePublicationID(s string) bool {
	rest, ok := strings.CutPrefix(strings.TrimSpace(s), "pub-")
	if !ok || len(rest) != 32 {
		return false
	}
	return strings.Trim(rest, "0123456789abcdef") == ""
}

func (rt *Runtime) relatedStoriesEgress(ctx context.Context, deskRole string, exec toolregistry.ExecutionContext, payload json.RawMessage) (json.RawMessage, error) {
	if !deskmanifest.Holds(deskRole, "corpus.read") {
		return nil, fmt.Errorf("choir.RelatedStories requires corpus.read; desk %q may not call it", deskRole)
	}
	var req yaegikernel.RelatedStoriesPayload
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("choir.RelatedStories: decode arguments: %w", err)
		}
	}
	ownerID, computerID := strings.TrimSpace(exec.OwnerID), strings.TrimSpace(exec.ComputerID)
	if ownerID == "" || computerID == "" {
		return nil, fmt.Errorf("choir.RelatedStories: the run names no owner and computer")
	}
	q := relatedStoryQuery{Query: strings.TrimSpace(req.Query), Limit: req.Limit}
	if len(q.Query) > 8192 {
		q.Query = q.Query[:8192]
	}
	seeds := req.SeedRefs
	if len(seeds) > 16 {
		seeds = seeds[:16]
	}
	seedCount := 0
	for _, raw := range seeds {
		ref := strings.TrimSpace(raw)
		if ref == "" {
			continue
		}
		seedCount++
		switch {
		case strings.HasPrefix(ref, "obj:choir.web_capture:"):
			q.CaptureIDs = append(q.CaptureIDs, ref)
		case looksLikePublicationID(ref):
			q.SeedPublications = append(q.SeedPublications, ref)
		default:
			if parsed, ok := texturewrite.ParsePublishedStoryRef(ref); ok {
				if parsed.PublicationID != "" {
					q.SeedPublications = append(q.SeedPublications, parsed.PublicationID)
				}
				if parsed.Route != "" {
					q.SeedRoutes = append(q.SeedRoutes, parsed.Route)
				}
				break
			}
			if strings.HasPrefix(ref, "/") {
				q.SeedRoutes = append(q.SeedRoutes, ref)
				break
			}
			// A local live story doc id resolves to its publication id.
			if rt != nil && rt.store != nil {
				if doc, ok, err := rt.store.LiveStoryDocument(withKernelReader(ctx), ownerID, computerID, ref); err == nil && ok && strings.TrimSpace(doc.Document.DocID) != "" {
					q.SeedPublications = append(q.SeedPublications, types.StoryPublicationID(ownerID, doc.Document.DocID))
					break
				}
			}
			return nil, fmt.Errorf("choir.RelatedStories: seed ref %q is not a publication id, capture id, story doc_id or /pub/texture/... route", clipRunes(ref, 80))
		}
	}
	if q.Query == "" && seedCount == 0 {
		return nil, fmt.Errorf("choir.RelatedStories: name a query or at least one seed ref")
	}
	rctx, cancel := context.WithTimeout(ctx, relatedStoriesEgressTimeout)
	defer cancel()
	res := rt.retrieveRelatedStories(rctx, ownerID, computerID, q)
	out := yaegikernel.RelatedStoriesResult{
		Stories: make([]yaegikernel.RelatedStoryHit, 0, len(res.Stories)),
		Partial: res.Partial,
		Notes:   res.Notes,
	}
	for _, h := range res.Stories {
		out.Stories = append(out.Stories, yaegikernel.RelatedStoryHit{
			PublicationID: h.PublicationID, DocID: h.DocID, Route: h.Route, Title: h.Title,
			Dek: h.Dek, UpdatedAt: h.UpdatedAt, Signals: h.Signals, Score: h.Score,
		})
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("choir.RelatedStories: encode answer: %w", err)
	}
	return raw, nil
}

func (rt *Runtime) readStoryEgress(ctx context.Context, deskRole string, exec toolregistry.ExecutionContext, payload json.RawMessage) (json.RawMessage, error) {
	if !deskmanifest.Holds(deskRole, "corpus.read") {
		return nil, fmt.Errorf("choir.ReadStory requires corpus.read; desk %q may not call it", deskRole)
	}
	var req yaegikernel.ReadStoryPayload
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil, fmt.Errorf("choir.ReadStory: decode arguments: %w", err)
	}
	ownerID, computerID := strings.TrimSpace(exec.OwnerID), strings.TrimSpace(exec.ComputerID)
	if ownerID == "" || computerID == "" {
		return nil, fmt.Errorf("choir.ReadStory: the run names no owner and computer")
	}
	rctx, cancel := context.WithTimeout(ctx, readStoryEgressTimeout)
	defer cancel()
	story, err := rt.readPublishedStoryFull(rctx, ownerID, computerID, req.Ref, req.MaxChars)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(story)
	if err != nil {
		return nil, fmt.Errorf("choir.ReadStory: encode answer: %w", err)
	}
	return raw, nil
}
