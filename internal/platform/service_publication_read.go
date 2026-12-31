package platform

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// GetPublicationBundleByRoute resolves a public route to one version of a
// publication (Cut 2 unit 2b). The bare link /pub/texture/<slug> serves the
// latest version in place; /pub/texture/<slug>/v<n> serves version n, and a
// number that was never published (a gap) is not found. The bundle carries
// the version's immutable payload and, beside it, the live nav and check
// overlay.
// publicationHead is what every resolve reads first: the route, the
// publication it names, and the published version the link asks for.
type publicationHead struct {
	og        *ObjectGraphStore
	routePath string
	bare      string
	revision  int
	routeMeta struct {
		State    string `json:"state"`
		TargetID string `json:"target_id"`
	}
	pubMeta struct {
		DeskSlug        string `json:"desk_slug"`
		PublicationID   string `json:"publication_id"`
		Slug            string `json:"slug"`
		Title           string `json:"title"`
		State           string `json:"state"`
		PublishMode     string `json:"publish_mode"`
		AuthorLabel     string `json:"author_label"`
		OwnerID         string `json:"owner_id"`
		MergedInto      string `json:"merged_into"`
		MergedIntoRoute string `json:"merged_into_route"`
		MergedReason    string `json:"merged_reason"`
		MergedAt        string `json:"merged_at"`
		MergedBy        string `json:"merged_by"`
		PriorState      string `json:"prior_state"`
	}
	// story is the server's record that this is an Autopaper story
	// (isAutopaperStory), set where the head is resolved.
	story    bool
	desk     *DeskTexture
	versions []publishedVersion
	ref      publishedVersion
}

// resolvePublicationHead reads a route's publication and the version its
// link names (the latest for a bare link). sql.ErrNoRows means no public
// version answers the link.
func (s *Service) resolvePublicationHead(ctx context.Context, routePath string, steps *resolveSteps) (*publicationHead, error) {
	if s == nil || s.store == nil {
		return nil, fmt.Errorf("platform service unavailable")
	}
	og := s.ogStore()
	if og == nil {
		return nil, fmt.Errorf("platform service: object graph store unavailable")
	}
	h := &publicationHead{og: og, routePath: normalizePublicationRoutePath(routePath)}
	bare, revision, ok := parsePublicationRoute(h.routePath)
	if !ok {
		return nil, sql.ErrNoRows
	}
	h.bare, h.revision = bare, revision

	// 1. The bare route names the publication.
	routeObj, err := og.GetObjectByMetadata(ctx, "choir.public_route", "$.route_path", bare)
	if err != nil {
		if err == objectgraph.ErrNotFound || err == sql.ErrNoRows {
			return nil, sql.ErrNoRows
		}
		return nil, fmt.Errorf("platform bundle: find route: %w", err)
	}
	steps.mark("route")
	if err := json.Unmarshal(routeObj.Metadata, &h.routeMeta); err != nil {
		return nil, fmt.Errorf("platform bundle: parse route metadata: %w", err)
	}
	if h.routeMeta.State != "active" {
		return nil, sql.ErrNoRows
	}
	pubObj, err := og.GetObject(ctx, h.routeMeta.TargetID)
	if err != nil {
		if err == objectgraph.ErrNotFound {
			return nil, sql.ErrNoRows
		}
		return nil, fmt.Errorf("platform bundle: get publication: %w", err)
	}
	if err := json.Unmarshal(pubObj.Metadata, &h.pubMeta); err != nil {
		return nil, fmt.Errorf("platform bundle: parse publication metadata: %w", err)
	}
	if h.pubMeta.State != "published" && h.pubMeta.State != "merged" {
		return nil, sql.ErrNoRows
	}
	h.story = s.isAutopaperStory(frontPublicationMeta{PublishMode: h.pubMeta.PublishMode, OwnerID: h.pubMeta.OwnerID})

	// 2. The version: n, or the latest when the link is bare.
	h.versions, err = publishedVersions(ctx, og, pubObj.CanonicalID)
	if err != nil {
		return nil, fmt.Errorf("platform bundle: list versions: %w", err)
	}
	steps.mark("versions")
	if len(h.versions) == 0 {
		return nil, sql.ErrNoRows
	}
	if h.revision == 0 {
		h.revision = h.versions[len(h.versions)-1].Revision
	}
	h.ref, ok = findPublishedVersion(h.versions, h.revision)
	if !ok {
		return nil, sql.ErrNoRows
	}
	if h.pubMeta.PublishMode == PublishModeDesk {
		// The HTML, export and nav reads must honor the same live revocations
		// as the desk API, including for a historical permalink, without
		// letting a single revoked/merged pin 500 the whole desk route.
		id := publicationVersionID(h.pubMeta.PublicationID, h.revision)
		mode := pinnedDesk
		if revision == 0 {
			mode = liveDesk
		}
		d, _, _, err := s.readDeskVersion(ctx, h.pubMeta.DeskSlug, &frontCursor{EditionID: id}, mode)
		if err != nil || d == nil || d.RoutePath != bare || len(d.BodyDoc) == 0 {
			return nil, sql.ErrNoRows
		}
		h.desk = d
	}
	return h, nil
}

func (h *publicationHead) route() PublicationRoute {
	return PublicationRoute{Path: h.routePath, State: h.routeMeta.State, Bare: h.bare, Permalink: versionPermalink(h.bare, h.revision)}
}

func (h *publicationHead) publication() PublicationSummary {
	out := PublicationSummary{ID: h.pubMeta.PublicationID, Title: h.pubMeta.Title, Slug: h.pubMeta.Slug, State: h.pubMeta.State}
	if h.pubMeta.PublishMode == PublishModeDesk {
		out.Kind = PublishModeDesk
	} else if h.pubMeta.PublishMode == PublishModeOpinion {
		out.Kind, out.AuthorLabel = "opinion", h.pubMeta.AuthorLabel
	} else if h.story {
		out.Kind = "story"
	}
	if h.pubMeta.State == "merged" {
		out.MergedInto = h.pubMeta.MergedInto
		out.MergedIntoRoute = h.pubMeta.MergedIntoRoute
		out.CanonicalRoute = h.pubMeta.MergedIntoRoute
	}
	return out
}

// mergedFields is a merged duplicate's surviving publication and route; empty
// for an ordinary publication.
func (h *publicationHead) mergedFields() (mergedInto, mergedIntoRoute string) {
	if h.pubMeta.State != "merged" {
		return "", ""
	}
	return h.pubMeta.MergedInto, h.pubMeta.MergedIntoRoute
}

// GetPublicationNavByRoute answers a link with its route, publication and
// nav alone: the reader's poll for a newer version needs nothing else, and
// the full bundle costs about a second to build
// (docs/archive/problems/article-open-slow-store-b-scans-2026-10-16.md).
func (s *Service) GetPublicationNavByRoute(ctx context.Context, routePath string) (*PublicationBundle, error) {
	steps := newResolveSteps()
	defer steps.logIfSlow(routePath + " (nav)")
	h, err := s.resolvePublicationHead(ctx, routePath, steps)
	if err != nil {
		return nil, err
	}
	if policy := s.graphPublicationPolicy(ctx, h.og, h.ref.CanonicalID); !publicationAccessPolicyAllowsPublicRoute(policy.Access) {
		return nil, sql.ErrNoRows
	}
	mergedInto, mergedIntoRoute := h.mergedFields()
	return &PublicationBundle{
		Route: h.route(), Publication: h.publication(), Nav: navFor(h.versions, h.revision),
		MergedInto: mergedInto, MergedIntoRoute: mergedIntoRoute, CanonicalRoute: mergedIntoRoute,
	}, nil
}

func (s *Service) GetPublicationBundleByRoute(ctx context.Context, routePath string) (*PublicationBundle, error) {
	steps := newResolveSteps()
	defer steps.logIfSlow(routePath)
	h, err := s.resolvePublicationHead(ctx, routePath, steps)
	if err != nil {
		return nil, err
	}
	og, revision, ref, versions := h.og, h.revision, h.ref, h.versions
	versionObj, err := og.GetObject(ctx, ref.CanonicalID)
	if err != nil {
		return nil, fmt.Errorf("platform bundle: get version: %w", err)
	}
	versionMeta, err := decodeVersionMetadata(versionObj)
	if err != nil {
		return nil, fmt.Errorf("platform bundle: %w", err)
	}
	publishedAt, _ := time.Parse(time.RFC3339Nano, versionMeta.PublishedAt)
	steps.mark("version")

	// 3. The payload: manifest, text blob, resolved blocks, signatures.
	manifestEdges, err := og.ListEdgesByKind(ctx, versionObj.CanonicalID, "has_manifest")
	if err != nil {
		return nil, fmt.Errorf("platform bundle: find manifest edges: %w", err)
	}
	if len(manifestEdges) == 0 {
		return nil, fmt.Errorf("platform bundle: no manifest edge for version %s", versionObj.CanonicalID)
	}
	manifestObj, err := og.GetObject(ctx, manifestEdges[0].ToID)
	if err != nil {
		return nil, fmt.Errorf("platform bundle: get manifest: %w", err)
	}
	if sha256Hex(manifestObj.Body) != versionMeta.ManifestHash {
		return nil, fmt.Errorf("platform bundle: v%d manifest does not hash to %s", revision, versionMeta.ManifestHash)
	}
	steps.mark("manifest")
	blobEdges, err := og.ListEdgesByKind(ctx, manifestObj.CanonicalID, "contains_blob")
	if err != nil {
		return nil, fmt.Errorf("platform bundle: find blob edges: %w", err)
	}
	if len(blobEdges) == 0 {
		return nil, fmt.Errorf("platform bundle: no blob edge for manifest %s", manifestObj.CanonicalID)
	}
	blobObj, err := og.GetObject(ctx, blobEdges[0].ToID)
	if err != nil {
		return nil, fmt.Errorf("platform bundle: get blob: %w", err)
	}
	var blobMeta struct {
		StorageRef string `json:"storage_ref"`
	}
	if err := json.Unmarshal(blobObj.Metadata, &blobMeta); err != nil {
		return nil, fmt.Errorf("platform bundle: parse blob metadata: %w", err)
	}
	content, err := s.readBlob(blobMeta.StorageRef)
	if err != nil {
		return nil, err
	}
	steps.mark("blob")
	resolvedBlocks, err := s.graphResolvedBlocks(ctx, og, versionObj.CanonicalID, manifestObj.Body)
	if err != nil {
		return nil, err
	}
	steps.mark("blocks")
	signatures := versionMeta.Signatures
	if signatures == nil {
		signatures = []PublicationSignature{}
	}

	// 4. Retrieval spans, citations, source entities, transclusions, policy, provenance.
	spans, sourceID := s.graphRetrievalSpans(ctx, og, versionObj.CanonicalID, string(content))
	steps.mark("spans")
	citations := s.graphCitationEdges(ctx, og, versionObj.CanonicalID, versionMeta.SourceRevisionHash)
	steps.mark("citations")
	policy := s.graphPublicationPolicy(ctx, og, versionObj.CanonicalID)
	steps.mark("policy")
	sourceEntities := s.graphSourceEntities(ctx, og, versionObj.CanonicalID)
	steps.mark("entities")
	transclusions := s.graphTransclusions(ctx, og, versionObj.CanonicalID)
	steps.mark("transclusions")
	provenance := s.graphProvenanceSummary(ctx, og, versionObj.CanonicalID)
	steps.mark("provenance")
	var references []PublicationReference
	manifestRaw := manifestObj.Body
	bodyDoc, structuredSourceEntities := structuredArtifactFieldsFromManifest(string(manifestObj.Body))
	if h.desk != nil {
		projected := string(h.desk.BodyDoc) != string(bodyDoc) || string(h.desk.SourceEntities) != string(structuredSourceEntities)
		bodyDoc, structuredSourceEntities = h.desk.BodyDoc, h.desk.SourceEntities
		parsed, err := texturedoc.ParseV2(bodyDoc)
		var ents []texturedoc.SourceEntity
		if err != nil || json.Unmarshal(structuredSourceEntities, &ents) != nil || len(ents) != len(parsed.Doc.Content) {
			return nil, errInvalidFrontEdition
		}
		if projected {
			// Never attach a stored attestation or anchors to replacement text.
			proj, err := texturedoc.ProjectV2(parsed, ents, texturedoc.ProjectOptions{Audience: texturedoc.AudiencePublic})
			if err != nil {
				return nil, err
			}
			content = []byte(proj.Text)
			signatures = nil
			manifestRaw = nil
			resolvedBlocks = nil
			spans = nil
			citations = nil
			sourceID = ""
		}
		sourceEntities = nil
		transclusions = nil
		// The verified desk document supplies links even for intact history.
		// Generic enrichment strips historical versions. Reusing graph rows
		// by ordinal could associate a removed source with its successor.
		for i, ent := range ents {
			block := parsed.Doc.Content[i].Transclusion
			if block == nil || block.Ref.SourceEntityID != ent.SourceEntityID {
				return nil, errInvalidFrontEdition
			}
			se, tr, ok, err := normalizePublicationSourceEntity(ent)
			if !ok || err != nil {
				return nil, errInvalidFrontEdition
			}
			pubID, _ := ent.Target.Metadata["publication_id"].(string)
			if pubID == "" {
				return nil, errInvalidFrontEdition
			}
			route := strings.TrimPrefix(ent.Target.URI, "https://choir.news")
			if i < len(h.desk.Entries) {
				references = append(references, PublicationReference{ID: se.SourceEntityID, Kind: "cited", TargetKind: "story", Title: block.Quote, Route: route, URL: ent.Target.URI, PublicationID: pubID, CitationNumbers: []int{i + 1}})
			}
			sourceEntities = append(sourceEntities, PublicationSourceEntity{ID: se.SourceEntityID, SourceEntityID: se.SourceEntityID, Kind: se.Kind, TargetKind: se.TargetKind, TargetID: se.TargetID, DisplayPolicy: se.DisplayPolicy, OpenSurface: se.OpenSurface, Entity: se.EntityJSON, TargetRoute: route})
			transclusions = append(transclusions, PublicationTransclusion{ID: block.ID, SourceEntityID: tr.SourceEntityID, HostSelector: tr.HostSelector, SourceSelector: tr.SourceSelector, RelationType: tr.RelationType, DefaultDisplayMode: tr.DefaultDisplayMode, SnapshotText: block.Quote})
		}
	}
	if !publicationAccessPolicyAllowsPublicRoute(policy.Access) {
		return nil, sql.ErrNoRows
	}
	var overlay PublicationCheckOverlay
	contentHash := versionObj.ContentHash
	if manifestRaw == nil {
		// Retain edition identity for navigation, never its attestation.
		contentHash = ""
		versionMeta.ManifestHash, versionMeta.ProjectionHash, versionMeta.SourceRevisionHash, versionMeta.ArtifactManifestID = "", "", "", ""
	} else {
		if h.desk == nil {
			references, sourceEntities = s.enrichPublicationCitations(ctx, og, versionObj.OwnerID, bodyDoc, resolvedBlocks, sourceEntities, transclusions)
		}
		steps.mark("references")
		overlay = s.checkOverlay(ctx, CheckOverlayVersion{OwnerID: versionObj.OwnerID, PublicationID: versionMeta.PublicationID, PublicationVersionID: versionMeta.PublicationVersionID, Revision: revision, ManifestHash: versionMeta.ManifestHash}, manifestAnchors(manifestRaw))
	}
	steps.mark("overlay")

	mergedInto, mergedIntoRoute := h.mergedFields()
	return &PublicationBundle{
		ImageFields:     s.publicationHero(ctx, versionMeta.PublicationVersionID, versionMeta.SupersedesVersionID),
		Route:           h.route(),
		MergedInto:      mergedInto,
		MergedIntoRoute: mergedIntoRoute,
		CanonicalRoute:  mergedIntoRoute,
		MediaCandidates: s.storyMediaCandidates(ctx, versionMeta.PublicationVersionID),
		Publication:     h.publication(),
		Version: PublicationVersionSummary{
			ID:                   versionMeta.PublicationVersionID,
			Revision:             revision,
			ContentHash:          contentHash,
			SourceRevisionHash:   versionMeta.SourceRevisionHash,
			ProjectionHash:       versionMeta.ProjectionHash,
			ManifestHash:         versionMeta.ManifestHash,
			PreviousManifestHash: versionMeta.PreviousManifestHash,
			SupersedesVersionID:  versionMeta.SupersedesVersionID,
			PublishedAt:          publishedAt,
		},
		Artifact: PublicationArtifact{
			ManifestID:     versionMeta.ArtifactManifestID,
			MediaType:      textMediaType,
			Content:        string(content),
			BodyDoc:        bodyDoc,
			SourceEntities: structuredSourceEntities,
			RenderModel:    renderBlocks(string(content), spans),
		},
		Retrieval: RetrievalBundle{
			SourceID: sourceID,
			Spans:    spans,
		},
		Citations:      citations,
		SourceEntities: sourceEntities,
		References:     references,
		Entities:       storyCentralEntities(ctx, h.og, h.routeMeta.TargetID),
		Transclusions:  transclusions,
		Policy:         policy,
		Proposals: PublicationProposalCapability{
			CanSubmit:           true,
			SourcePublicationID: h.pubMeta.PublicationID,
		},
		Provenance: provenance,
		Payload: PublicationVersionPayload{
			Revision:       revision,
			Text:           string(content),
			Manifest:       json.RawMessage(manifestRaw),
			ManifestHash:   versionMeta.ManifestHash,
			Signatures:     signatures,
			ResolvedBlocks: resolvedBlocks,
		},
		Nav:    navFor(versions, revision),
		Checks: overlay,
	}, nil
}

// graphResolvedBlocks reads a version's pinned blocks and checks them
// against the hash its manifest names.
func (s *Service) graphResolvedBlocks(ctx context.Context, og *ObjectGraphStore, versionID string, manifest []byte) ([]ResolvedBlock, error) {
	var envelope struct {
		ResolvedBlocksHash string `json:"resolved_blocks_hash"`
	}
	if err := json.Unmarshal(manifest, &envelope); err != nil {
		return nil, fmt.Errorf("platform bundle: parse manifest: %w", err)
	}
	edges, err := og.ListEdgesByKind(ctx, versionID, "has_resolved_blocks")
	if err != nil {
		return nil, fmt.Errorf("platform bundle: find resolved blocks: %w", err)
	}
	if len(edges) == 0 {
		return nil, fmt.Errorf("platform bundle: no resolved blocks for version %s", versionID)
	}
	obj, err := og.GetObject(ctx, edges[0].ToID)
	if err != nil {
		return nil, fmt.Errorf("platform bundle: get resolved blocks: %w", err)
	}
	if sha256Hex(obj.Body) != envelope.ResolvedBlocksHash {
		return nil, fmt.Errorf("platform bundle: resolved blocks of %s do not hash to the manifest's %s", versionID, envelope.ResolvedBlocksHash)
	}
	var doc resolvedBlocksDoc
	if err := json.Unmarshal(obj.Body, &doc); err != nil {
		return nil, fmt.Errorf("platform bundle: parse resolved blocks: %w", err)
	}
	if doc.Blocks == nil {
		doc.Blocks = []ResolvedBlock{}
	}
	return doc.Blocks, nil
}

// graphRetrievalSpans reads retrieval spans from the object graph.
func (s *Service) graphRetrievalSpans(ctx context.Context, og *ObjectGraphStore, versionID, content string) ([]RetrievalSpan, string) {
	// Find the retrieval source via has_retrieval_source edge from the version.
	sourceEdges, err := og.ListEdgesByKind(ctx, versionID, "has_retrieval_source")
	if err == nil && len(sourceEdges) > 0 {
		sourceObj, err := og.GetObject(ctx, sourceEdges[0].ToID)
		if err == nil {
			var srcMeta struct {
				SourceID string `json:"source_id"`
			}
			_ = json.Unmarshal(sourceObj.Metadata, &srcMeta)
			// Now follow contains_span edges from the source.
			spanEdges, err := og.ListEdgesByKind(ctx, sourceObj.CanonicalID, "contains_span")
			if err == nil {
				spans := []RetrievalSpan{}
				for _, edge := range spanEdges {
					spanObj, err := og.GetObject(ctx, edge.ToID)
					if err != nil {
						continue
					}
					var spanMeta struct {
						SourceVersionID string      `json:"source_version_id"`
						SelectorKind    string      `json:"selector_kind"`
						SelectorJSON    string      `json:"selector_json"`
						TextHash        string      `json:"text_hash"`
						ChunkHash       string      `json:"chunk_hash"`
						TokenCount      json.Number `json:"token_count"`
					}
					spans = append(spans, RetrievalSpan{
						SourceID:        srcMeta.SourceID,
						ID:              spanObj.CanonicalID,
						SourceVersionID: spanMeta.SourceVersionID,
						SelectorKind:    spanMeta.SelectorKind,
						Selector:        json.RawMessage(firstNonEmpty(spanMeta.SelectorJSON, "{}")),
						TextHash:        spanMeta.TextHash,
						ChunkHash:       spanMeta.ChunkHash,
						TokenCount:      jsonInt64(spanMeta.TokenCount),
						Snippet:         snippet(content, ""),
					})
				}
				if len(spans) > 0 {
					return spans, srcMeta.SourceID
				}
			}
		}
	}
	// Fallback: look for contains_span edges directly from the version.
	spanEdges, err := og.ListEdgesByKind(ctx, versionID, "contains_span")
	if err != nil {
		return []RetrievalSpan{}, ""
	}
	spans := []RetrievalSpan{}
	sourceID := ""
	for _, edge := range spanEdges {
		spanObj, err := og.GetObject(ctx, edge.ToID)
		if err != nil {
			continue
		}
		var spanMeta struct {
			SourceVersionID string      `json:"source_version_id"`
			SelectorKind    string      `json:"selector_kind"`
			SelectorJSON    string      `json:"selector_json"`
			TextHash        string      `json:"text_hash"`
			ChunkHash       string      `json:"chunk_hash"`
			TokenCount      json.Number `json:"token_count"`
		}
		if err := json.Unmarshal(spanObj.Metadata, &spanMeta); err != nil {
			continue
		}
		spans = append(spans, RetrievalSpan{
			SourceID:        sourceID,
			ID:              spanObj.CanonicalID,
			SourceVersionID: spanMeta.SourceVersionID,
			SelectorKind:    spanMeta.SelectorKind,
			Selector:        json.RawMessage(firstNonEmpty(spanMeta.SelectorJSON, "{}")),
			TextHash:        spanMeta.TextHash,
			ChunkHash:       spanMeta.ChunkHash,
			TokenCount:      jsonInt64(spanMeta.TokenCount),
			Snippet:         snippet(content, ""),
		})
	}
	return spans, sourceID
}

// graphCitationEdges reads citation edges from the object graph.
func (s *Service) graphCitationEdges(ctx context.Context, og *ObjectGraphStore, versionID, sourceRevisionHash string) []CitationEdge {
	edges, err := og.ListEdgesFrom(ctx, versionID)
	if err != nil {
		return []CitationEdge{}
	}
	citations := []CitationEdge{}
	for _, edge := range edges {
		// Citation edges are any edge that's not a structural edge.
		switch string(edge.Kind) {
		case "has_version", "has_manifest", "routes_to", "has_policy",
			"references_entity", "transcludes", "has_retrieval_manifest",
			"contains_span", "contains_blob", "has_resolved_blocks", "supersedes",
			string(edgeCitesCapture):
			continue
		}
		var meta struct {
			FromSelectorJSON string `json:"from_selector_json"`
			ToSelectorJSON   string `json:"to_selector_json"`
			State            string `json:"state"`
			ProposedBy       string `json:"proposed_by"`
			EvidenceRef      string `json:"evidence_ref"`
			Confidence       string `json:"confidence"`
		}
		_ = json.Unmarshal(edge.Metadata, &meta)
		confidence := 0.5
		fmt.Sscanf(meta.Confidence, "%f", &confidence)
		toKind := "external_reference"
		toID := edge.ToID
		if edge.Kind == "is_version_of" {
			toKind = "source_revision_hash"
			toID = sourceRevisionHash
			if strings.HasPrefix(meta.EvidenceRef, "source_revision_hash:") {
				toID = strings.TrimPrefix(meta.EvidenceRef, "source_revision_hash:")
			}
		}
		citations = append(citations, CitationEdge{
			ID:           edge.EdgeID,
			FromKind:     "publication_version",
			FromID:       versionID,
			FromSelector: json.RawMessage(firstNonEmpty(meta.FromSelectorJSON, "{}")),
			ToKind:       toKind,
			ToID:         toID,
			ToSelector:   json.RawMessage(firstNonEmpty(meta.ToSelectorJSON, "{}")),
			RelationType: string(edge.Kind),
			State:        meta.State,
			ProposedBy:   meta.ProposedBy,
			EvidenceRef:  meta.EvidenceRef,
			Confidence:   confidence,
		})
	}
	return citations
}

// graphPublicationPolicy reads the publication policy from the object graph.
func (s *Service) graphPublicationPolicy(ctx context.Context, og *ObjectGraphStore, versionID string) PublicationPolicy {
	edges, err := og.ListEdgesByKind(ctx, versionID, "has_policy")
	if err != nil || len(edges) == 0 {
		return PublicationPolicy{Access: defaultPublicationAccessPolicy(), Export: defaultPublicationExportPolicy()}
	}
	policyObj, err := og.GetObject(ctx, edges[0].ToID)
	if err != nil {
		return PublicationPolicy{Access: defaultPublicationAccessPolicy(), Export: defaultPublicationExportPolicy()}
	}
	var meta struct {
		AccessPolicyJSON string `json:"access_policy_json"`
		ExportPolicyJSON string `json:"export_policy_json"`
	}
	_ = json.Unmarshal(policyObj.Metadata, &meta)
	return PublicationPolicy{
		Access: json.RawMessage(firstNonEmpty(meta.AccessPolicyJSON, "{}")),
		Export: json.RawMessage(firstNonEmpty(meta.ExportPolicyJSON, "{}")),
	}
}

// graphSourceEntities reads publication source entities from the object graph.
func (s *Service) graphSourceEntities(ctx context.Context, og *ObjectGraphStore, versionID string) []PublicationSourceEntity {
	edges, err := og.ListEdgesByKind(ctx, versionID, "references_entity")
	if err != nil {
		return []PublicationSourceEntity{}
	}
	entities := []PublicationSourceEntity{}
	for _, edge := range edges {
		obj, err := og.GetObject(ctx, edge.ToID)
		if err != nil {
			continue
		}
		var meta struct {
			SourceEntityID string `json:"source_entity_id"`
			Kind           string `json:"kind"`
			TargetKind     string `json:"target_kind"`
			TargetID       string `json:"target_id"`
			DisplayPolicy  string `json:"display_policy"`
			OpenSurface    string `json:"open_surface"`
		}
		_ = json.Unmarshal(obj.Metadata, &meta)
		entities = append(entities, PublicationSourceEntity{
			ID:             obj.CanonicalID,
			SourceEntityID: meta.SourceEntityID,
			Kind:           meta.Kind,
			TargetKind:     meta.TargetKind,
			TargetID:       meta.TargetID,
			DisplayPolicy:  meta.DisplayPolicy,
			OpenSurface:    meta.OpenSurface,
			Entity:         json.RawMessage(firstNonEmpty(string(obj.Body), "{}")),
		})
	}
	return entities
}

// graphTransclusions reads publication transclusions from the object graph.
func (s *Service) graphTransclusions(ctx context.Context, og *ObjectGraphStore, versionID string) []PublicationTransclusion {
	edges, err := og.ListEdgesByKind(ctx, versionID, "transcludes")
	if err != nil {
		return []PublicationTransclusion{}
	}
	transclusions := []PublicationTransclusion{}
	for _, edge := range edges {
		obj, err := og.GetObject(ctx, edge.ToID)
		if err != nil {
			continue
		}
		var meta struct {
			SourceEntityID     string     `json:"source_entity_id"`
			AnchorID           string     `json:"anchor_id"`
			Ref                *types.Ref `json:"ref"`
			HostSelectorJSON   string     `json:"host_selector_json"`
			SourceSelectorJSON string     `json:"source_selector_json"`
			RelationType       string     `json:"relation_type"`
			DefaultDisplayMode string     `json:"default_display_mode"`
			AccessPolicyJSON   string     `json:"access_policy_json"`
			ExportPolicyJSON   string     `json:"export_policy_json"`
		}
		_ = json.Unmarshal(obj.Metadata, &meta)
		transclusions = append(transclusions, PublicationTransclusion{
			ID:                 obj.CanonicalID,
			SourceEntityID:     meta.SourceEntityID,
			AnchorID:           meta.AnchorID,
			Ref:                meta.Ref,
			HostSelector:       json.RawMessage(firstNonEmpty(meta.HostSelectorJSON, "{}")),
			SourceSelector:     json.RawMessage(firstNonEmpty(meta.SourceSelectorJSON, "{}")),
			RelationType:       meta.RelationType,
			DefaultDisplayMode: meta.DefaultDisplayMode,
			SnapshotText:       string(obj.Body),
			ContentHash:        obj.ContentHash,
			AccessPolicy:       json.RawMessage(firstNonEmpty(meta.AccessPolicyJSON, "{}")),
			ExportPolicy:       json.RawMessage(firstNonEmpty(meta.ExportPolicyJSON, "{}")),
		})
	}
	return transclusions
}

// provenanceEdgesSQL reads a version's consent, review and attestation
// edges: a seek on (to_id, kind). The plan tests explain this text.
const provenanceEdgesSQL = `SELECT edge_id, from_id, to_id, kind, metadata, created_at, tombstone
		 FROM og_edges WHERE to_id = ? AND kind IN ('consent_for', 'reviews', 'attests_to') AND tombstone = FALSE ORDER BY created_at`

// graphProvenanceSummary reads provenance summary from the object graph.
func (s *Service) graphProvenanceSummary(ctx context.Context, og *ObjectGraphStore, versionID string) PublicationProvenanceSummary {
	var out PublicationProvenanceSummary
	done := og.store.retrievalTimer(retrievalListEdgesTo)
	rowCount := 0
	var readErr error
	defer func() { done("", rowCount, readErr) }()
	// Find consent, review, and attestation objects via edges to this
	// version: a seek on (to_id, kind) for the three kinds read below.
	rows, err := og.store.corpus().QueryContext(ctx, provenanceEdgesSQL, versionID)
	if err != nil {
		readErr = err
		return out
	}
	defer rows.Close()
	for rows.Next() {
		edge, err := scanObjectGraphEdge(rows)
		if err != nil {
			continue
		}
		rowCount++
		switch string(edge.Kind) {
		case "consent_for":
			out.ConsentIDs = append(out.ConsentIDs, edge.FromID)
		case "reviews":
			out.ReviewIDs = append(out.ReviewIDs, edge.FromID)
		case "attests_to":
			out.AttestationIDs = append(out.AttestationIDs, edge.FromID)
		}
	}
	return out
}

func (s *Service) ExportPublicationByRoute(ctx context.Context, routePath, format string) (*PublicationExport, error) {
	bundle, err := s.GetPublicationBundleByRoute(ctx, routePath)
	if err != nil {
		return nil, err
	}
	format = normalizeExportFormat(format)
	if format == "" {
		return nil, fmt.Errorf("unsupported export format")
	}
	if !publicationExportAllowed(bundle.Policy.Export, format) {
		return nil, fmt.Errorf("export format %s is not allowed by publication policy", format)
	}
	exported, err := buildPublicationExportBytes(bundle, format, s.publicBase())
	if err != nil {
		return nil, err
	}
	mediaType := exportMediaType(format)
	filename := publicationExportFilename(bundle.Publication.Slug, bundle.Publication.Title, format)
	content := string(exported.content)
	contentBase64 := ""
	if exportFormatIsBinary(format) {
		content = ""
		contentBase64 = base64.StdEncoding.EncodeToString(exported.content)
	}
	return &PublicationExport{
		RoutePath:            bundle.Route.Path,
		PublicationID:        bundle.Publication.ID,
		PublicationVersionID: bundle.Version.ID,
		Format:               format,
		MediaType:            mediaType,
		Filename:             filename,
		Content:              content,
		ContentBase64:        contentBase64,
		ContentHash:          sha256Hex(exported.content),
		Metadata:             exported.metadata,
	}, nil
}

// searchPublishedSemanticMin is the minimum cosine similarity required for a
// semantic-only hit (no exact substring/title match) in SearchPublished.
const searchPublishedSemanticMin = 0.50

// searchAllPublicStoryVectors reads nearest public vec_story_passages across
// all publish modes (including public owner-mode Textures) using
// vecStoryEligibleSQL, for SearchPublished only.
func (s *Service) searchAllPublicStoryVectors(ctx context.Context, query string, limit int) ([]VectorStoryHit, error) {
	if s == nil || s.store == nil || limit <= 0 || strings.TrimSpace(query) == "" {
		return nil, nil
	}
	if why := s.store.vec.unsupportedReason(); why != "" {
		return nil, nil
	}
	if !s.store.VectorsReady() {
		present, err := s.store.vectorTablesPresent(ctx)
		if err != nil || !present {
			return nil, nil
		}
		s.store.vec.ready.Store(true)
	}
	emb := s.store.searchEmbedder()
	if emb == nil {
		return nil, nil
	}
	vs, err := emb.Embed(ctx, []string{embedder.QueryInput(query)})
	if err != nil || len(vs) == 0 {
		return nil, err
	}
	lit := vecLiteral(vs[0])
	ctx, cancel := withVectorDeadline(ctx)
	defer cancel()
	tx, err := s.store.beginVectorRead(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	hits, err := readNearestWidening(ctx, tx, limit, func(near int) (string, []any) {
		return `SELECT v.story_id, v.version_id, v.ordinal, to_char(v.day, 'YYYY-MM-DD'), v.text_sha, 1 - v.dist AS score, ` + vecStoryEligibleSQL + ` AS eligible
			FROM (SELECT v.story_id, v.version_id, v.ordinal, v.day, v.text_sha, v.publish_mode, v.embedding <=> ?::halfvec(256) AS dist
				FROM vec_story_passages v WHERE v.model = ? AND v.embedding IS NOT NULL
				ORDER BY v.embedding <=> ?::halfvec(256) LIMIT ?) v`, []any{lit, embedder.ModelHash, lit, near}
	}, func(rows *sql.Rows) (VectorStoryHit, bool, error) {
		var h VectorStoryHit
		var eligible bool
		err := rows.Scan(&h.PublicationID, &h.VersionID, &h.Ordinal, &h.Day, &h.TextSHA, &h.Score, &eligible)
		return h, eligible, err
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	return hits, nil
}

// SearchPublished searches published textures via the derived BM25 indexes
// (stories, opinion, and other public publications) plus bounded semantic
// vectors over all public publications (including public owner-mode Textures).
// It no longer performs an O(N) linear scan of publishedPieceScanMax rows.
func (s *Service) SearchPublished(ctx context.Context, query string) (*RetrievalSearchResponse, error) {
	if s == nil || s.store == nil {
		return nil, fmt.Errorf("platform service unavailable")
	}
	og := s.ogStore()
	if og == nil {
		return nil, fmt.Errorf("platform service: object graph store unavailable")
	}
	query = strings.TrimSpace(query)
	lowerQuery := strings.ToLower(query)

	if _, err := s.refreshPieceIndex(ctx, publishedPieceSliceBudget, false); err != nil {
		return nil, fmt.Errorf("platform retrieval: refresh index: %w", err)
	}

	const candCap = 60
	type pubCand struct {
		id       string
		bm25     float64
		vecScore float64
		updated  time.Time
		matched  bool
	}
	byID := map[string]*pubCand{}
	var order []string
	addCand := func(id string, bm25, vec float64, updated time.Time, matched bool) {
		c := byID[id]
		if c == nil {
			c = &pubCand{id: id}
			byID[id] = c
			order = append(order, id)
		}
		if bm25 > c.bm25 {
			c.bm25 = bm25
		}
		if vec > c.vecScore {
			c.vecScore = vec
		}
		if updated.After(c.updated) {
			c.updated = updated
		}
		c.matched = c.matched || matched
	}

	if lowerQuery == "" {
		r1 := s.pieces.recent(candCap)
		r2 := s.otherPublicPieces.recent(candCap)
		for _, c := range r1 {
			addCand(c.id, 0, 0, c.updated, false)
		}
		for _, c := range r2 {
			addCand(c.id, 0, 0, c.updated, false)
		}
		sort.SliceStable(order, func(i, j int) bool {
			a, b := byID[order[i]], byID[order[j]]
			if !a.updated.Equal(b.updated) {
				return a.updated.After(b.updated)
			}
			return a.id > b.id
		})
	} else {
		if terms := distinctQueryTerms(query); len(terms) > 0 {
			c1, _ := s.pieces.rank(terms, candCap)
			c2, _ := s.otherPublicPieces.rank(terms, candCap)
			for _, c := range c1 {
				addCand(c.id, c.score, 0, c.updated, true)
			}
			for _, c := range c2 {
				addCand(c.id, c.score, 0, c.updated, true)
			}
		}
		if len(query) <= askQueryMaxBytes {
			vctx, vcancel := context.WithTimeout(ctx, publishedPieceVectorDeadline)
			vecHits, _ := s.searchAllPublicStoryVectors(vctx, query, 40)
			vcancel()
			seenVec := map[string]bool{}
			for _, h := range vecHits {
				if h.PublicationID == "" || seenVec[h.PublicationID] {
					continue
				}
				seenVec[h.PublicationID] = true
				addCand(h.PublicationID, 0, h.Score, time.Time{}, true)
			}
		}
		if len(order) > 80 {
			sort.SliceStable(order, func(i, j int) bool {
				a, b := byID[order[i]], byID[order[j]]
				sa := a.bm25 + a.vecScore*10
				sb := b.bm25 + b.vecScore*10
				if sa != sb {
					return sa > sb
				}
				return a.id < b.id
			})
			order = order[:80]
		}
	}

	results := []RetrievalSearchResult{}
	for _, pubCanonID := range order {
		cand := byID[pubCanonID]
		pubObj, err := og.GetObject(ctx, pubCanonID)
		if err != nil || pubObj.Tombstone {
			continue
		}
		var pubMeta struct {
			PublicationID string `json:"publication_id"`
			Title         string `json:"title"`
			Slug          string `json:"slug"`
			State         string `json:"state"`
		}
		if err := json.Unmarshal(pubObj.Metadata, &pubMeta); err != nil {
			continue
		}
		if pubMeta.State != "published" {
			continue
		}

		// The latest published version.
		versions, err := publishedVersions(ctx, og, pubObj.CanonicalID)
		if err != nil || len(versions) == 0 {
			continue
		}
		versionObj, err := og.GetObject(ctx, versions[len(versions)-1].CanonicalID)
		if err != nil {
			continue
		}
		versionMeta, err := decodeVersionMetadata(versionObj)
		if err != nil {
			continue
		}

		// Get blob via has_manifest -> contains_blob.
		manifestEdges, err := og.ListEdgesByKind(ctx, versionObj.CanonicalID, "has_manifest")
		if err != nil || len(manifestEdges) == 0 {
			continue
		}
		blobEdges, err := og.ListEdgesByKind(ctx, manifestEdges[0].ToID, "contains_blob")
		if err != nil || len(blobEdges) == 0 {
			continue
		}
		blobObj, err := og.GetObject(ctx, blobEdges[0].ToID)
		if err != nil {
			continue
		}
		var blobMeta struct {
			StorageRef string `json:"storage_ref"`
		}
		_ = json.Unmarshal(blobObj.Metadata, &blobMeta)

		// Get route via routes_to edge (find route objects pointing to this publication).
		routeRows, err := og.store.corpus().QueryContext(ctx,
			`SELECT from_id FROM og_edges WHERE to_id = ? AND kind = 'routes_to' AND tombstone = FALSE LIMIT 1`,
			pubObj.CanonicalID)
		if err != nil {
			continue
		}
		var routeID string
		if routeRows.Next() {
			_ = routeRows.Scan(&routeID)
		}
		routeRows.Close()
		if routeID == "" {
			continue
		}
		routeObj, err := og.GetObject(ctx, routeID)
		if err != nil {
			continue
		}
		var routeMeta struct {
			RoutePath string `json:"route_path"`
			State     string `json:"state"`
		}
		_ = json.Unmarshal(routeObj.Metadata, &routeMeta)
		if routeMeta.State != "active" {
			continue
		}

		// Check policy.
		policy := s.graphPublicationPolicy(ctx, og, versionObj.CanonicalID)
		if !publicationAccessPolicyAllowsPublicRoute(policy.Access) {
			continue
		}

		// Get retrieval spans for the version.
		spans, sourceID := s.graphRetrievalSpans(ctx, og, versionObj.CanonicalID, "")
		spanID := ""
		if len(spans) > 0 {
			spanID = spans[0].ID
		}

		// Read content.
		contentBytes, err := s.readBlob(blobMeta.StorageRef)
		if err != nil {
			continue
		}
		content := string(contentBytes)
		score := 1
		if lowerQuery != "" {
			lowerContent := strings.ToLower(content)
			lowerTitle := strings.ToLower(pubMeta.Title)
			score = strings.Count(lowerContent, lowerQuery)
			if strings.Contains(lowerTitle, lowerQuery) {
				score += 3
			}
			if score == 0 {
				if cand.vecScore < searchPublishedSemanticMin {
					continue
				}
				score = max(1, int(math.Round(cand.vecScore*10)))
			}
		}
		results = append(results, RetrievalSearchResult{
			PublicationID:        pubMeta.PublicationID,
			PublicationVersionID: versionMeta.PublicationVersionID,
			Title:                pubMeta.Title,
			RoutePath:            routeMeta.RoutePath,
			SourceID:             sourceID,
			SpanID:               spanID,
			ContentHash:          versionObj.ContentHash,
			SourceRevisionHash:   versionMeta.SourceRevisionHash,
			Snippet:              snippet(content, query),
			Score:                score,
		})
		if lowerQuery == "" && len(results) >= 20 {
			break
		}
	}
	if lowerQuery != "" {
		sort.SliceStable(results, func(i, j int) bool {
			return results[i].Score > results[j].Score
		})
		if len(results) > 20 {
			results = results[:20]
		}
	}
	return &RetrievalSearchResponse{Query: query, Results: results}, nil
}

// ogStore returns the object graph store from the service, or nil.
func (s *Service) ogStore() *ObjectGraphStore {
	if s == nil || s.store == nil {
		return nil
	}
	return NewObjectGraphStore(s.store)
}

// ── Helper functions (kept from the relational version) ─────────────────────

func normalizeExportFormat(format string) string {
	switch strings.TrimPrefix(strings.TrimSpace(strings.ToLower(format)), ".") {
	case "", "txt", "text":
		return "txt"
	case "md", "markdown":
		return "md"
	case "html":
		return "html"
	case "docx":
		return "docx"
	case "pdf":
		return "pdf"
	default:
		return ""
	}
}

func publicationExportAllowed(raw json.RawMessage, format string) bool {
	if len(raw) == 0 {
		return true
	}
	var policy map[string]any
	if err := json.Unmarshal(raw, &policy); err != nil {
		return false
	}
	if value, ok := policy["download_allowed"].(bool); ok && !value {
		return false
	}
	formats, ok := policy["formats"].([]any)
	if !ok || len(formats) == 0 {
		return true
	}
	for _, value := range formats {
		if strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(fmt.Sprint(value)), "."), format) {
			return true
		}
	}
	return false
}

func publicationAccessPolicyAllowsPublicRoute(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var policy struct {
		Visibility string `json:"visibility"`
		Route      string `json:"route"`
	}
	if err := json.Unmarshal(raw, &policy); err != nil {
		return false
	}
	visibility := strings.TrimSpace(strings.ToLower(policy.Visibility))
	route := strings.TrimSpace(strings.ToLower(policy.Route))
	return visibility == "public" && (route == "" || route == "public")
}

func exportMediaType(format string) string {
	switch format {
	case "html":
		return "text/html; charset=utf-8"
	case "md":
		return "text/markdown; charset=utf-8"
	case "docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case "pdf":
		return "application/pdf"
	default:
		return textMediaType
	}
}

func exportFormatIsBinary(format string) bool {
	switch format {
	case "docx", "pdf":
		return true
	default:
		return false
	}
}

func publicationExportFilename(slug, title, format string) string {
	base := slugify(firstNonEmpty(slug, title, defaultPublishedTextureSlugBase))
	if base == "" {
		base = defaultPublishedTextureSlugBase
	}
	return base + "." + format
}
