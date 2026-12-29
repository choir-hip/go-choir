package newsroom

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/editorial"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

const textureAuthorEntityID = "desk:texture"

func (e *Engine) prominenceFor(inc *incidentState, cited []string, revNum int) float64 {
	outlets := map[string]bool{}
	for _, cid := range cited {
		if c := e.captures[cid]; c != nil {
			outlets[c.delivery.Publisher] = true
		}
	}
	n := len(outlets)
	if n > 3 {
		n = 3
	}
	base := 0.30 + 0.15*float64(n)
	var p float64
	if inc.currentAngle == "watch_guide" {
		p = base * 0.65
	} else {
		p = base
		if len(inc.researchIDs) > 0 {
			p += 0.08
		}
		if revNum > 1 {
			p += 0.15
		}
	}
	if p > 0.99 {
		p = 0.99
	}
	if p < 0.01 {
		p = 0.01
	}
	return math.Round(p*100) / 100
}

func (e *Engine) publishRevision(
	ctx context.Context,
	desk *deskState,
	inc *incidentState,
	existing *PublicationRecord,
	at time.Time,
	reason string,
) (*PublicationRecord, RevisionRecord, error) {
	if inc.accounted == nil {
		inc.accounted = map[string]bool{}
	}
	var pub *PublicationRecord
	revNum := 1
	var prev *RevisionRecord
	if existing != nil {
		pub = existing
		revNum = len(pub.Revisions) + 1
		if len(pub.Revisions) > 0 {
			p := pub.Revisions[len(pub.Revisions)-1]
			prev = &p
		}
	} else {
		docID := "doc-" + desk.slug + "-" + shortHash(inc.id)
		pubID := "pub-" + desk.slug + "-" + shortHash(inc.id)
		pub = &PublicationRecord{
			PublicationID: pubID,
			DocID:         docID,
			RoutePath:     "/pub/texture/" + slugify(inc.title) + "-" + shortHash(pubID),
			Title:         inc.title,
			BeatID:        desk.id,
			BeatSlug:      desk.slug,
			IncidentID:    inc.id,
			Angle:         inc.currentAngle,
			Relationship:  "new_publication",
			Reason:        reason,
		}
		if pub.Angle == "" {
			pub.Angle = "report"
		}
		// A second account in the same beat overlapping entities is a sibling
		// only with a recorded reason; same-incident corrections never land here.
		for _, otherID := range e.publicationOrder {
			other := e.publications[otherID]
			if other == nil || other.BeatSlug != desk.slug || other.IncidentID == inc.id {
				continue
			}
			otherInc := e.incidents[other.IncidentID]
			if otherInc == nil || len(sharedStrings(inc.entities, otherInc.entities)) == 0 {
				continue
			}
			pub.SiblingOf = other.PublicationID
			if other.Angle == "watch_guide" || pub.Angle == "watch_guide" {
				pub.Relationship = "sibling_distinct_angle"
				pub.Reason = "distinct angle: game result vs watch guide; shared teams do not merge accounts"
			} else {
				pub.Relationship = "sibling_distinct_event"
				pub.Reason = "separate event: distinct places or incidents share only broad topic entities"
			}
			break
		}
	}

	// Citation lineage for this revision.
	citations := []string{}
	additions := []string{}
	removals := []CitationRemoval{}
	if prev != nil {
		cited := append([]string(nil), prev.Citations...)
		for _, cid := range inc.captures {
			if inc.accounted[cid] {
				continue
			}
			c := e.captures[cid]
			if c == nil {
				continue
			}
			if isCorrectionDelivery(c.delivery) {
				// Replace the corrected capture from the same publisher with the
				// correction capture; keep all other independent publishers.
				kept := cited[:0]
				for _, old := range cited {
					oldCap := e.captures[old]
					if oldCap != nil && oldCap.delivery.Publisher == c.delivery.Publisher {
						removals = append(removals, CitationRemoval{
							CaptureID: old, Publisher: oldCap.delivery.Publisher,
							Reason: "superseded by publisher correction " + cid,
						})
						continue
					}
					kept = append(kept, old)
				}
				cited = kept
			}
			if !containsString(cited, cid) {
				cited = append(cited, cid)
				additions = append(additions, cid)
			}
		}
		sort.Strings(cited)
		citations = cited
	} else {
		citations = append(citations, inc.captures...)
		sort.Strings(citations)
		additions = append(additions, citations...)
	}
	for _, cid := range inc.captures {
		inc.accounted[cid] = true
	}

	revID := fmt.Sprintf("%s-v%d", pub.PublicationID, revNum)
	revEventID := "wm:texture_rev:" + revID
	if pub.DocID == "" {
		return nil, RevisionRecord{}, fmt.Errorf("publication %s has no doc id", pub.PublicationID)
	}
	storyEntityID := worldmachine.NewsroomStoryEntityID(pub.DocID)
	// The private projection has one writer. A story can be reused only
	// after this engine has published its first revision.
	if _, found, err := e.wm.GetEntity(ctx, storyEntityID); err != nil {
		return nil, RevisionRecord{}, err
	} else if !found && prev != nil {
		return nil, RevisionRecord{}, fmt.Errorf("missing story registration %s: %w", storyEntityID, worldmachine.ErrNotFound)
	} else if found && prev == nil {
		return nil, RevisionRecord{}, fmt.Errorf("unexpected story registration %s: %w", storyEntityID, worldmachine.ErrAlreadyExists)
	}
	if prev == nil {
		if _, err := worldmachine.RegisterNewsroomStory(ctx, e.wm, pub.DocID, desk.slug, pub.Title, at); err != nil {
			return nil, RevisionRecord{}, fmt.Errorf("register story entity: %w", err)
		}

	}
	title := inc.title
	body := inc.currentBody
	if prev != nil {
		lastCapID := inc.captures[len(inc.captures)-1]
		if c := e.captures[lastCapID]; c != nil {
			title = c.delivery.Title
			body = c.delivery.Body
		}
	} else if len(citations) > 0 {
		// Prefer the opening capture's title as the story account title.
		if c := e.captures[citations[0]]; c != nil && title == "" {
			title = c.delivery.Title
		}
	}
	if strings.TrimSpace(body) == "" {
		body = title
	}

	// Real world-machine Texture revision event.
	joined := []string{storyEntityID, "doc:" + pub.DocID}
	for _, ent := range inc.entities {
		if !containsString(joined, ent) {
			joined = append(joined, ent)
		}
	}
	revEv := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               revEventID,
			AuthorEntityID:   textureAuthorEntityID,
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        at,
			JoinedEntities:   joined,
			TopicTags: []string{
				"document:write", "tense:nowcast", "doc:" + pub.DocID,
				fmt.Sprintf("version:v%d", revNum), "beat:" + desk.slug,
			},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
			Probability: 1.0, TargetKind: "texture_revision", Summary: reason,
		}},
	}
	if err := e.wm.Call(ctx, revEv); err != nil {
		return nil, RevisionRecord{}, fmt.Errorf("call revision event: %w", err)
	}

	wmCiteIDs := []string{}
	wmCitations := []worldmachine.Citation{}
	for _, cid := range citations {
		c := e.captures[cid]
		if c == nil {
			continue
		}
		cite := worldmachine.Citation{
			FromEventID: revEventID, ToEventID: c.outcomeEventID,
			Kind: worldmachine.CiteSupports, CreatedAt: at, AuthorEntityID: textureAuthorEntityID,
		}
		if err := e.evidenceSink().Cite(ctx, cite); err != nil {
			return nil, RevisionRecord{}, fmt.Errorf("cite support %s: %w", cid, err)
		}
		wmCitations = append(wmCitations, cite)
		wmCiteIDs = append(wmCiteIDs, cite.FromEventID+"->"+cite.ToEventID+":"+cite.Kind)
	}
	predictionCitations := []string{}
	if prev == nil {
		for _, pid := range desk.forecastIDs {
			pred := e.predictions[pid]
			if pred == nil || pred.IncidentID != inc.id || pred.Kind != "corroboration" {
				continue
			}
			cite := worldmachine.Citation{
				FromEventID: revEventID, ToEventID: pred.EventID,
				Kind: worldmachine.CitePrediction, CreatedAt: at, AuthorEntityID: textureAuthorEntityID,
			}
			if err := e.evidenceSink().Cite(ctx, cite); err != nil {
				return nil, RevisionRecord{}, fmt.Errorf("cite %s %s: %w", cite.Kind, cite.ToEventID, err)
			}
			predictionCitations = append(predictionCitations, pred.EventID)
			wmCitations = append(wmCitations, cite)
			wmCiteIDs = append(wmCiteIDs, cite.FromEventID+"->"+cite.ToEventID+":"+cite.Kind)
			break
		}
	}
	transcluded := []string{}
	if prev == nil {
		for _, otherID := range e.publicationOrder {
			other := e.publications[otherID]
			if other == nil || other.BeatSlug != desk.slug || other.IncidentID == inc.id || len(other.Revisions) == 0 {
				continue
			}
			otherInc := e.incidents[other.IncidentID]
			if otherInc == nil || len(sharedStrings(inc.entities, otherInc.entities)) == 0 {
				continue
			}
			targetRev := other.Revisions[len(other.Revisions)-1]
			cite := worldmachine.Citation{
				FromEventID: revEventID, ToEventID: targetRev.RevisionEventID,
				Kind: worldmachine.CiteTranscludes, CreatedAt: at, AuthorEntityID: textureAuthorEntityID,
			}
			if err := e.evidenceSink().Cite(ctx, cite); err != nil {
				return nil, RevisionRecord{}, fmt.Errorf("cite %s %s: %w", cite.Kind, cite.ToEventID, err)
			}
			transcluded = append(transcluded, targetRev.RevisionID)
			wmCitations = append(wmCitations, cite)
			wmCiteIDs = append(wmCiteIDs, cite.FromEventID+"->"+cite.ToEventID+":"+cite.Kind)
		}
	}

	// Multi-horizon prominence commitment from the beat's editorial prior.
	prominence := e.prominenceFor(inc, citations, revNum)
	grace := time.Duration(e.sc.ProminenceGraceSeconds) * time.Second
	promItems := make([]worldmachine.ProminenceForecastItem, 0, len(worldmachine.ProminenceHorizonsHours))
	for _, h := range worldmachine.ProminenceHorizonsHours {
		id := worldmachine.ProminenceForecastEventID(pub.DocID, revID, h)
		if err := e.requireNewEvent(ctx, id); err != nil {
			return nil, RevisionRecord{}, err
		}
		promItems = append(promItems, worldmachine.ProminenceForecastItem{
			HorizonHours: h,
			Probability:  prominence,
			Tense:        worldmachine.TenseForecast,
			Summary:      "beat editorial precommitment for " + pub.DocID + " " + revID,
		})
	}
	promEvents, err := worldmachine.RecordStoryProminenceForecasts(ctx, e.wm, worldmachine.StoryProminenceInput{
		StoryDocID:        pub.DocID,
		RevisionKey:       revID,
		AuthorEntityID:    textureAuthorEntityID,
		TopicalEntities:   append([]string(nil), inc.entities...),
		TopicTags:         []string{"beat:" + desk.slug, "newsroom:prominence"},
		CreatedAt:         at,
		GraceBuffer:       grace,
		Items:             promItems,
		SupersedePrevious: revNum > 1,
		ValueProvenance:   worldmachine.ProminenceValueDeclared,
	})
	if err != nil {
		return nil, RevisionRecord{}, fmt.Errorf("record prominence: %w", err)
	}
	promIDs := make([]string, 0, len(promEvents))
	for _, pe := range promEvents {
		promIDs = append(promIDs, pe.Envelope.ID)
		e.prominenceByEvent[pe.Envelope.ID] = prominenceEntry{
			eventID: pe.Envelope.ID, docID: pub.DocID, publicationID: pub.PublicationID,
			revisionID: revID, horizonHours: prominenceHorizonOf(pe), createdAt: at,
		}
	}

	// Build the production publication/version/manifest objects and append
	// them, the manifest edges, revision event, prominence forecasts and
	// citations as one projection batch.
	pubObj := worldmachinePublicationObject(e.sc.OwnerID, e.sc.ComputerID, pub, title, at)
	verObj, manObj := e.worldmachineVersionObjects(pub, revID, revNum, title, body, citations, prominence, at, prev)
	hasVersion := objectgraph.Edge{
		EdgeID:    mustEdgeID(pubObj.CanonicalID, verObj.CanonicalID, "has_version", map[string]any{"revision": revNum}),
		FromID:    pubObj.CanonicalID,
		ToID:      verObj.CanonicalID,
		Kind:      objectgraph.EdgeKind("has_version"),
		Metadata:  json.RawMessage(mustJSON(map[string]any{"revision": revNum})),
		CreatedAt: at,
	}
	hasManifest := objectgraph.Edge{
		EdgeID:    mustEdgeID(verObj.CanonicalID, manObj.CanonicalID, "has_manifest", map[string]any{}),
		FromID:    verObj.CanonicalID,
		ToID:      manObj.CanonicalID,
		Kind:      objectgraph.EdgeKind("has_manifest"),
		Metadata:  json.RawMessage(`{}`),
		CreatedAt: at,
	}
	objs := []objectgraph.Object{pubObj, verObj, manObj, revisionEventProjectionObject(e.sc.OwnerID, e.sc.ComputerID, revEv, pub.DocID, at)}
	// Project prominence forecast objects, citations and the revision event.
	for _, pe := range promEvents {
		objs = append(objs, worldmachineEventProjectionObject(e.sc.OwnerID, e.sc.ComputerID, pe, pub.DocID, at))
	}
	for _, c := range wmCitations {
		objs = append(objs, citationProjectionObject(e.sc.OwnerID, e.sc.ComputerID, c))
	}
	if err := e.emitProjection(ctx, at, objs, []objectgraph.Edge{hasVersion, hasManifest}); err != nil {
		return nil, RevisionRecord{}, err
	}

	anchors := make([]string, 0, len(citations))
	for _, cid := range citations {
		anchors = append(anchors, "a:"+cid)
	}
	rec := RevisionRecord{
		RevisionID:                   revID,
		RevisionNumber:               revNum,
		Title:                        title,
		Body:                         body,
		PublishedAt:                  at,
		CitationAdditions:            additions,
		CitationRemovals:             removals,
		Citations:                    citations,
		WorldMachineCitationEventIDs: wmCiteIDs,
		WorldMachineCiteSupports:     len(citations) > 0,
		// CitationRemovals is local evidence. No removal event is emitted.
		PredictionCitationIDs:  predictionCitations,
		TranscludedRevisionIDs: transcluded,
		ManifestAnchorIDs:      anchors,
		ProminenceForecastIDs:  promIDs,
		Prominence:             prominence,
		PublisherCount:         len(inc.publishers),
		Reason:                 reason,
		RevisionEventID:        revEventID,
	}
	if prev != nil {
		rec.SupersedesRevisionID = prev.RevisionID
	}
	pub.Revisions = append(pub.Revisions, rec)
	if existing == nil {
		e.publications[pub.PublicationID] = pub
		e.publicationOrder = append(e.publicationOrder, pub.PublicationID)
		e.storiesByDoc[pub.DocID] = pub
		e.storyByIncident[inc.id] = pub
		inc.publicationIDs = append(inc.publicationIDs, pub.PublicationID)
	}
	inc.revisionIDs = append(inc.revisionIDs, revID)
	inc.lastRevisionID = revID
	inc.lastRevisionEv = revEventID

	nom := NominationRecord{
		NominationID:    walkID("nom", desk.slug, pub.PublicationID, "v", fmt.Sprintf("%d", revNum)),
		FromDeskID:      desk.id,
		Kind:            "publication_revision",
		IncidentID:      inc.id,
		PublicationID:   pub.PublicationID,
		RevisionID:      revID,
		RevisionNumber:  revNum,
		Title:           title,
		Changes:         revisionChangeSummary(rec),
		Significance:    prominence,
		Uncertainty:     math.Round((0.35-0.05*float64(minInt(revNum, 3)))*100) / 100,
		SourceCount:     len(inc.publishers),
		Publishers:      append([]string(nil), inc.publishers...),
		Entities:        append([]string(nil), inc.entities...),
		HorizonForecast: fmt.Sprintf("24h prominence p=%.2f", prominence),
		RecordedAt:      at,
	}
	if err := e.emitNomination(ctx, desk, nom); err != nil {
		return nil, RevisionRecord{}, err
	}
	dec := DecisionRecord{At: at, DeskID: desk.id, IncidentID: inc.id,
		Action: "publish_revision", Reason: reason,
		Refs: []string{pub.PublicationID, revID}}
	desk.decisions = append(desk.decisions, dec)
	inc.decisions = append(inc.decisions, dec)
	inc.priorDecisions = append(inc.priorDecisions, dec)
	return pub, rec, nil
}

func revisionChangeSummary(rec RevisionRecord) []string {
	out := []string{fmt.Sprintf("revision v%d on %s", rec.RevisionNumber, rec.RevisionID)}
	if len(rec.CitationAdditions) > 0 {
		out = append(out, "citations added: "+strings.Join(rec.CitationAdditions, ","))
	}
	for _, rem := range rec.CitationRemovals {
		out = append(out, "citation removed: "+rem.CaptureID+" ("+rem.Reason+")")
	}
	if rec.SupersedesRevisionID != "" {
		out = append(out, "supersedes "+rec.SupersedesRevisionID)
	}
	return out
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func prominenceHorizonOf(ev worldmachine.Event) int {
	for _, h := range worldmachine.ProminenceHorizonsHours {
		if strings.Contains(ev.Envelope.ID, fmt.Sprintf(":%dh", h)) {
			return h
		}
		for _, tag := range ev.Envelope.TopicTags {
			if tag == fmt.Sprintf("horizon:%dh", h) {
				return h
			}
		}
	}
	return 0
}

func mustEdgeID(from, to, kind string, meta map[string]any) string {
	raw, _ := json.Marshal(meta)
	id, err := objectgraph.BuildEdgeID(from, to, objectgraph.EdgeKind(kind), raw)
	if err != nil || id == "" {
		return from + "->" + to + ":" + kind
	}
	return id
}

func (e *Engine) worldmachineVersionObjects(
	pub *PublicationRecord,
	revID string,
	revNum int,
	title, body string,
	citations []string,
	prominence float64,
	at time.Time,
	prev *RevisionRecord,
) (objectgraph.Object, objectgraph.Object) {
	owner, computer := e.sc.OwnerID, e.sc.ComputerID
	verCID := canonicalObjectID("choir.publication_version", owner, revID)
	manCID := canonicalObjectID("choir.artifact_manifest", owner, revID)
	route := pub.RoutePath
	permalink := strings.TrimRight(route, "/") + fmt.Sprintf("/v%d", revNum)

	anchors := make([]map[string]any, 0, len(citations))
	for _, cid := range citations {
		anchors = append(anchors, map[string]any{
			"anchor_id": "a:" + cid, "source_entity_id": cid, "relation": "cites",
			"ref": map[string]any{"doc": cid},
		})
	}
	bodyDoc := map[string]any{
		"schema": "choir.texture_doc.v1",
		"doc": map[string]any{
			"type": "doc", "attrs": map[string]any{"id": pub.DocID},
			"content": []any{
				map[string]any{"type": "heading", "attrs": map[string]any{"id": "h1", "level": 1},
					"content": []any{map[string]any{"type": "text", "text": title}}},
				map[string]any{"type": "paragraph", "attrs": map[string]any{"id": "p1"},
					"content": []any{map[string]any{"type": "text", "text": body}}},
			},
		},
	}
	contentHash := shaHex([]byte(title + "\n" + body))
	manifest := map[string]any{
		"publication_id":         pub.PublicationID,
		"publication_version_id": revID,
		"revision":               revNum,
		"route_path":             route,
		"permalink_path":         permalink,
		"title":                  title,
		"content_hash":           contentHash,
		"body_doc":               bodyDoc,
		"access_policy":          map[string]any{"visibility": "public", "route": "public"},
		"prominence":             prominence,
		"anchors":                anchors,
	}
	manJSON := mustJSON(manifest)
	manHash := shaHex(manJSON)
	manObj := objectgraph.Object{
		CanonicalID: manCID, ObjectKind: objectgraph.ObjectKind("choir.artifact_manifest"),
		OwnerID: owner, ComputerID: computer, ContentHash: manHash, Body: manJSON,
		Metadata: json.RawMessage(mustJSON(map[string]any{
			"subject_kind": "publication_version", "subject_id": revID, "media_type": "text/plain", "manifest_hash": manHash,
		})),
		CreatedAt: at, UpdatedAt: at,
	}
	versionMeta := map[string]any{
		"edition_label":          fmt.Sprintf("v%d", revNum),
		"revision":               revNum,
		"publication_id":         pub.PublicationID,
		"publication_version_id": revID,
		"source_doc_id":          pub.DocID,
		"source_revision_id":     revID,
		"source_revision_hash":   shaHex([]byte(revID + contentHash)),
		"revision_hash":          shaHex([]byte(revID + title + body)),
		"projection_hash":        contentHash,
		"artifact_manifest_id":   manCID,
		"manifest_hash":          manHash,
		"route_path":             route,
		"permalink_path":         permalink,
		"published_at":           at.UTC().Format(time.RFC3339Nano),
		"signatures":             []any{},
	}
	if prev != nil {
		versionMeta["supersedes_version_id"] = prev.RevisionID
		versionMeta["previous_manifest_hash"] = shaHex(mustJSON(map[string]any{
			"publication_id": pub.PublicationID, "publication_version_id": prev.RevisionID,
			"revision": prev.RevisionNumber, "title": prev.Title, "content_hash": shaHex([]byte(prev.Title + "\n" + prev.Body)),
		}))
	}
	verBody := mustJSON(map[string]any{"revision": revNum})
	verObj := objectgraph.Object{
		CanonicalID: verCID, ObjectKind: objectgraph.ObjectKind("choir.publication_version"),
		OwnerID: owner, ComputerID: computer, VersionID: revID,
		ContentHash: shaHex(verBody), Body: verBody,
		Metadata:  json.RawMessage(mustJSON(versionMeta)),
		CreatedAt: at, UpdatedAt: at,
	}
	return verObj, manObj
}

func worldmachinePublicationObject(owner, computer string, pub *PublicationRecord, title string, at time.Time) objectgraph.Object {
	createdAt := at
	if len(pub.Revisions) > 0 {
		createdAt = pub.Revisions[0].PublishedAt
	}
	body := mustJSON(map[string]any{
		"slug": slugify(pub.Title), "title": title, "state": "published",
	})
	meta := map[string]any{
		"handle":           "",
		"publication_id":   pub.PublicationID,
		"source_doc_id":    pub.DocID,
		"slug":             slugify(pub.Title),
		"title":            title,
		"state":            "published",
		"route_path":       pub.RoutePath,
		"publish_mode":     "auto",
		"owner_id":         owner,
		"author_label":     "",
		"front_updated_at": at.UTC().Format(time.RFC3339Nano),
	}
	return objectgraph.Object{
		CanonicalID: canonicalObjectID("choir.publication", owner, pub.PublicationID),
		ObjectKind:  objectgraph.ObjectKind("choir.publication"),
		OwnerID:     owner, ComputerID: computer, ContentHash: shaHex(body), Body: body,
		Metadata:  json.RawMessage(mustJSON(meta)),
		CreatedAt: createdAt, UpdatedAt: at,
	}
}

func canonicalObjectID(kind, owner, key string) string {
	id, err := objectgraph.BuildCanonicalID(objectgraph.ObjectKind(kind), owner, objectgraph.StableSuffixFromKey(key))
	if err != nil {
		return "obj:" + kind + ":" + owner + ":" + key
	}
	return id
}

func revisionEventProjectionObject(owner, computer string, ev worldmachine.Event, docID string, at time.Time) objectgraph.Object {
	raw := mustJSON(ev)
	return objectgraph.Object{
		CanonicalID: "obj:choir.wm_event:" + owner + ":" + ev.Envelope.ID,
		ObjectKind:  objectgraph.ObjectKind("choir.wm_event"),
		OwnerID:     owner, ComputerID: computer, ContentHash: shaHex(raw), Body: raw,
		Metadata:  json.RawMessage(mustJSON(map[string]any{"wm_id": ev.Envelope.ID, "doc_id": docID})),
		CreatedAt: at, UpdatedAt: at,
	}
}

func worldmachineEventProjectionObject(owner, computer string, ev worldmachine.Event, docID string, at time.Time) objectgraph.Object {
	raw := mustJSON(ev)
	return objectgraph.Object{
		CanonicalID: "obj:choir.wm_event:" + owner + ":" + ev.Envelope.ID,
		ObjectKind:  objectgraph.ObjectKind("choir.wm_event"),
		OwnerID:     owner, ComputerID: computer, ContentHash: shaHex(raw), Body: raw,
		Metadata:  json.RawMessage(mustJSON(map[string]any{"wm_id": ev.Envelope.ID, "doc_id": docID})),
		CreatedAt: at, UpdatedAt: at,
	}
}

func citationProjectionObject(owner, computer string, c worldmachine.Citation) objectgraph.Object {
	raw := mustJSON(c)
	return objectgraph.Object{
		CanonicalID: "obj:choir.wm_citation:" + owner + ":" + shortHash(c.FromEventID+"|"+c.ToEventID+"|"+c.Kind) + ":" + shortHash(c.FromEventID+"->"+c.ToEventID),
		ObjectKind:  objectgraph.ObjectKind("choir.wm_citation"),
		OwnerID:     owner, ComputerID: computer, ContentHash: shaHex(raw), Body: raw,
		Metadata:  json.RawMessage(mustJSON(map[string]any{"from_event_id": c.FromEventID, "to_event_id": c.ToEventID, "kind": c.Kind})),
		CreatedAt: c.CreatedAt, UpdatedAt: c.CreatedAt,
	}
}

func (e *Engine) emitSettlementProjection(ctx context.Context, at time.Time, entry prominenceEntry, st worldmachine.HorizonSettlement) error {
	obj := worldmachineSettlementProjectionObject(e.sc.OwnerID, e.sc.ComputerID, st)
	return e.emitProjection(ctx, at, []objectgraph.Object{obj}, nil)
}

func worldmachineSettlementProjectionObject(owner, computer string, st worldmachine.HorizonSettlement) objectgraph.Object {
	raw := mustJSON(st)
	createdAt := st.SettledAt
	return objectgraph.Object{
		CanonicalID: "obj:choir.wm_settlement:" + owner + ":" + st.ForecastEventID,
		ObjectKind:  objectgraph.ObjectKind("choir.wm_settlement"),
		OwnerID:     owner, ComputerID: computer, ContentHash: shaHex(raw), Body: raw,
		Metadata:  json.RawMessage(mustJSON(map[string]any{"wm_id": st.ForecastEventID, "verdict": string(st.Verdict)})),
		CreatedAt: createdAt, UpdatedAt: createdAt,
	}
}

func (e *Engine) emitProjection(ctx context.Context, at time.Time, objs []objectgraph.Object, edges []objectgraph.Edge) error {
	var ops []computerevent.ProjectionOp
	for _, obj := range objs {
		if obj.CanonicalID == "" || obj.ObjectKind == "" {
			continue
		}
		raw := obj.Body
		if len(raw) == 0 {
			raw = json.RawMessage(`{}`)
		}
		obj.Body = raw
		headJSON := mustJSON(struct {
			ObjectKind  objectgraph.ObjectKind `json:"kind"`
			OwnerID     string                 `json:"owner"`
			ComputerID  string                 `json:"computer"`
			ContentHash string                 `json:"hash"`
			Body        json.RawMessage        `json:"body"`
			Metadata    json.RawMessage        `json:"metadata"`
			CreatedAt   time.Time              `json:"created_at"`
			UpdatedAt   time.Time              `json:"updated_at"`
			Tombstone   bool                   `json:"tombstone"`
		}{obj.ObjectKind, obj.OwnerID, obj.ComputerID, obj.ContentHash, obj.Body, obj.Metadata, obj.CreatedAt, obj.UpdatedAt, obj.Tombstone})
		key := "obj:" + obj.CanonicalID
		if e.emitted[key] == string(headJSON) {
			continue
		}
		e.emitted[key] = string(headJSON)
		ops = append(ops, computerevent.ProjectionOp{
			Kind: computerevent.ProjectionOpObject, CanonicalID: obj.CanonicalID, Body: json.RawMessage(mustJSON(obj)),
		})
	}
	for _, edge := range edges {
		if edge.EdgeID == "" || edge.FromID == "" || edge.ToID == "" {
			continue
		}
		key := "edge:" + edge.EdgeID
		full := mustJSON(edge)
		if e.emitted[key] == string(full) {
			continue
		}
		e.emitted[key] = string(full)
		ops = append(ops, computerevent.ProjectionOp{
			Kind: computerevent.ProjectionOpObjectEdge, CanonicalID: edge.EdgeID, Body: full,
		})
	}
	if len(ops) == 0 {
		return nil
	}
	sort.Slice(ops, func(i, j int) bool {
		if ops[i].Kind != ops[j].Kind {
			return ops[i].Kind < ops[j].Kind
		}
		return ops[i].CanonicalID < ops[j].CanonicalID
	})
	e.projSeq++
	eventID := fmt.Sprintf("newsroom-projection-%03d", e.projSeq)
	batch := computerevent.ProjectionBatch{
		Version: computerevent.ProjectionBatchV2, ProjectorVersion: computerevent.ProjectorVersionV2,
		ComputerID: e.sc.ComputerID, EventID: eventID, Ops: ops,
	}
	ev, err := editorial.NewEvent(e.projSeq, eventID, "", at, batch)
	if err != nil {
		return fmt.Errorf("build projection event: %w", err)
	}
	cur, err := e.proj.ApplyWithExpectation(ctx, e.projEpoch, e.projCursor.Expectation(), []editorial.Event{ev})
	if err != nil {
		return fmt.Errorf("apply projection event %s: %w", eventID, err)
	}
	e.projCursor = cur
	e.projEvents = append(e.projEvents, ev)
	return nil
}

// ProjectionEvents returns nil when history is unavailable. Use
// ReadProjectionEvents to distinguish read failure from an empty log.
func (e *Engine) ProjectionEvents() []editorial.Event {
	events, _ := e.ReadProjectionEvents(context.Background())
	return events
}

// ReadProjectionEvents returns only a complete log for this engine.
func (e *Engine) ReadProjectionEvents(ctx context.Context) ([]editorial.Event, error) {
	if e.reopenErr != nil {
		return nil, e.reopenErr
	}
	if e.durable != nil {
		return e.proj.VerifiedEvents(ctx, e.projCursor)
	}
	return append([]editorial.Event(nil), e.projEvents...), nil
}
