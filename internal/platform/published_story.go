package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/quotematch"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
)

const (
	publishedStoryDefaultMaxChars = 8000
	publishedStoryCapMaxChars     = 65536
)

// PublishedStoryBlock is one deterministic, quotable block of an active public
// published story.
type PublishedStoryBlock struct {
	ID   string `json:"id"`
	Kind string `json:"kind,omitempty"`
	Text string `json:"text"`
}

// PublishedStoryQuery selects one active public published story version by
// canonical version id (or metadata publication_version_id), route, or
// publication id (+ optional revision).
type PublishedStoryQuery struct {
	VersionID     string
	Route         string
	PublicationID string
	Revision      int
	FromBlock     int
	MaxChars      int
}

// PublishedStoryBlocksResponse is the corpus-native block read of an active
// public published story served at GET /internal/platform/published/story.
type PublishedStoryBlocksResponse struct {
	SourceKind           string                `json:"source_kind"`
	PublicationID        string                `json:"publication_id"`
	PublicationVersionID string                `json:"publication_version_id"`
	SourceDocID          string                `json:"source_doc_id,omitempty"`
	MergedInto           string                `json:"merged_into,omitempty"`
	ManifestHash         string                `json:"manifest_hash"`
	Revision             int                   `json:"revision"`
	RoutePath            string                `json:"route_path"`
	PermalinkPath        string                `json:"permalink_path"`
	URL                  string                `json:"url"`
	Title                string                `json:"title"`
	PublishedAt          string                `json:"published_at,omitempty"`
	BlockCount           int                   `json:"block_count"`
	FromBlock            int                   `json:"from_block"`
	NextBlock            int                   `json:"next_block,omitempty"`
	Blocks               []PublishedStoryBlock `json:"blocks"`
}

type canonicalPublishedStory struct {
	versionCanonicalID string
	pubCanonicalID     string
	ownerID            string
	meta               versionMetadata
	pubTitle           string
	mergedInto         string
	routePath          string
	permalinkPath      string
	content            string
	bodyDoc            json.RawMessage
	blocks             []quotematch.Block
}

func isPublicationVersionCanonicalID(id string) bool {
	kind, _, _, err := objectgraph.ParseCanonicalID(strings.TrimSpace(id))
	return err == nil && kind == "choir.publication_version"
}

// readCanonicalPublicationVersion loads one immutable, active, public
// choir.publication_version object and projects its quotable blocks using
// texturewrite.PublicationBlocks (v2/v4 bodies strictly via PublicViewV4).
func (s *Service) readCanonicalPublicationVersion(ctx context.Context, versionID string) (*canonicalPublishedStory, error) {
	og := s.ogStore()
	if og == nil {
		return nil, fmt.Errorf("platform service: object graph store unavailable")
	}
	id := strings.TrimSpace(versionID)
	if id == "" {
		return nil, errVersionNotReadable
	}
	var versionObj objectgraph.Object
	if isPublicationVersionCanonicalID(id) {
		var err error
		versionObj, err = og.GetObject(ctx, id)
		if err != nil {
			if errors.Is(err, objectgraph.ErrNotFound) {
				return nil, errVersionNotReadable
			}
			return nil, err
		}
	} else {
		found, err := og.ListObjectsByMetadata(ctx, "choir.publication_version", "$.publication_version_id", id, 1)
		if err != nil {
			return nil, err
		}
		if len(found) == 0 {
			return nil, errVersionNotReadable
		}
		versionObj = found[0]
	}
	return s.canonicalStoryFromVersionObject(ctx, og, versionObj)
}

func (s *Service) canonicalStoryFromVersionObject(ctx context.Context, og *ObjectGraphStore, versionObj objectgraph.Object) (*canonicalPublishedStory, error) {
	if string(versionObj.ObjectKind) != "choir.publication_version" || versionObj.Tombstone {
		return nil, errVersionNotReadable
	}
	meta, err := decodeVersionMetadata(versionObj)
	if err != nil {
		return nil, err
	}
	identity, err := publicationIdentityFor(versionObj.OwnerID, meta.SourceDocID)
	if err != nil {
		return nil, err
	}
	pubObj, err := og.GetObject(ctx, identity.CanonicalID)
	if err != nil {
		if errors.Is(err, objectgraph.ErrNotFound) {
			return nil, errVersionNotReadable
		}
		return nil, err
	}
	var pub struct {
		Title      string `json:"title"`
		State      string `json:"state"`
		MergedInto string `json:"merged_into"`
	}
	if pubObj.Tombstone || json.Unmarshal(pubObj.Metadata, &pub) != nil || (pub.State != "published" && pub.State != "merged") {
		return nil, errVersionNotReadable
	}
	versions, err := publishedVersions(ctx, og, pubObj.CanonicalID)
	if err != nil {
		return nil, err
	}
	if ref, ok := findPublishedVersion(versions, meta.Revision); !ok || ref.CanonicalID != versionObj.CanonicalID {
		return nil, errVersionNotReadable
	}
	if policy := s.graphPublicationPolicy(ctx, og, versionObj.CanonicalID); !publicationAccessPolicyAllowsPublicRoute(policy.Access) {
		return nil, errVersionNotReadable
	}
	manifestEdges, err := og.ListEdgesByKind(ctx, versionObj.CanonicalID, "has_manifest")
	if err != nil || len(manifestEdges) == 0 {
		return nil, fmt.Errorf("publication version %s: no manifest", versionObj.CanonicalID)
	}
	manifestObj, err := og.GetObject(ctx, manifestEdges[0].ToID)
	if err != nil {
		return nil, err
	}
	if sha256Hex(manifestObj.Body) != meta.ManifestHash {
		return nil, fmt.Errorf("publication version %s: manifest does not hash to %s", versionObj.CanonicalID, meta.ManifestHash)
	}
	blobEdges, err := og.ListEdgesByKind(ctx, manifestObj.CanonicalID, "contains_blob")
	if err != nil || len(blobEdges) == 0 {
		return nil, fmt.Errorf("publication version %s: no blob", versionObj.CanonicalID)
	}
	blobObj, err := og.GetObject(ctx, blobEdges[0].ToID)
	if err != nil {
		return nil, err
	}
	var blobMeta struct {
		StorageRef string `json:"storage_ref"`
	}
	if err := json.Unmarshal(blobObj.Metadata, &blobMeta); err != nil {
		return nil, err
	}
	content, err := s.readBlob(blobMeta.StorageRef)
	if err != nil {
		return nil, err
	}
	bodyDoc, _ := structuredArtifactFieldsFromManifest(string(manifestObj.Body))
	bareRoute := strings.TrimSpace(meta.RoutePath)
	if parsed, ok := texturewrite.ParsePublishedStoryRef(firstNonEmptyString(meta.RoutePath, meta.PermalinkPath)); ok && parsed.Route != "" {
		bareRoute = parsed.Route
	}
	if bareRoute != "" {
		routeObj, rerr := og.GetObjectByMetadata(ctx, "choir.public_route", "$.route_path", bareRoute)
		if rerr != nil || routeObj.Tombstone || routeTarget(routeObj.Metadata) != pubObj.CanonicalID {
			return nil, errVersionNotReadable
		}
	}
	permalink := strings.TrimSpace(meta.PermalinkPath)
	if permalink == "" && bareRoute != "" && meta.Revision > 0 {
		permalink = fmt.Sprintf("%s/v%d", bareRoute, meta.Revision)
	}
	if permalink == "" {
		permalink = bareRoute
	}
	if pub.State != "merged" {
		pub.MergedInto = ""
	}
	return &canonicalPublishedStory{
		versionCanonicalID: versionObj.CanonicalID,
		pubCanonicalID:     pubObj.CanonicalID,
		ownerID:            versionObj.OwnerID,
		meta:               meta,
		pubTitle:           pub.Title,
		mergedInto:         strings.TrimSpace(pub.MergedInto),
		routePath:          bareRoute,
		permalinkPath:      permalink,
		content:            string(content),
		bodyDoc:            bodyDoc,
		blocks:             texturewrite.PublicationBlocks(bodyDoc, string(content)),
	}, nil
}

// ReadPublishedStoryBlocks reads paginated quotable blocks from an active
// public published story in the corpus without creating any web_capture row.
func (s *Service) ReadPublishedStoryBlocks(ctx context.Context, q PublishedStoryQuery) (*PublishedStoryBlocksResponse, error) {
	if s == nil || s.store == nil {
		return nil, fmt.Errorf("platform service unavailable")
	}
	og := s.ogStore()
	if og == nil {
		return nil, fmt.Errorf("platform service: object graph store unavailable")
	}
	var (
		story *canonicalPublishedStory
		err   error
	)
	switch {
	case strings.TrimSpace(q.VersionID) != "":
		story, err = s.readCanonicalPublicationVersion(ctx, q.VersionID)
	case strings.TrimSpace(q.Route) != "":
		parsed, ok := texturewrite.ParsePublishedStoryRef(q.Route)
		if !ok || parsed.Route == "" {
			return nil, errVersionNotReadable
		}
		targetRoute := parsed.Route
		rev := q.Revision
		if rev == 0 {
			rev = parsed.Revision
		}
		if rev > 0 {
			targetRoute = fmt.Sprintf("%s/v%d", parsed.Route, rev)
		}
		h, herr := s.resolvePublicationHead(ctx, targetRoute, newResolveSteps())
		if herr != nil {
			if errors.Is(herr, sql.ErrNoRows) {
				return nil, errVersionNotReadable
			}
			return nil, herr
		}
		story, err = s.readCanonicalPublicationVersion(ctx, h.ref.CanonicalID)
	case strings.TrimSpace(q.PublicationID) != "":
		pubObj, perr := og.GetObjectByMetadata(ctx, "choir.publication", "$.publication_id", strings.TrimSpace(q.PublicationID))
		if perr != nil {
			if errors.Is(perr, objectgraph.ErrNotFound) {
				return nil, errVersionNotReadable
			}
			return nil, perr
		}
		var pub struct {
			State string `json:"state"`
		}
		if pubObj.Tombstone || json.Unmarshal(pubObj.Metadata, &pub) != nil || (pub.State != "published" && pub.State != "merged") {
			return nil, errVersionNotReadable
		}
		versions, verr := publishedVersions(ctx, og, pubObj.CanonicalID)
		if verr != nil {
			return nil, verr
		}
		if len(versions) == 0 {
			return nil, errVersionNotReadable
		}
		target := versions[len(versions)-1]
		if q.Revision > 0 {
			var found bool
			target, found = findPublishedVersion(versions, q.Revision)
			if !found {
				return nil, errVersionNotReadable
			}
		}
		story, err = s.readCanonicalPublicationVersion(ctx, target.CanonicalID)
	default:
		return nil, fmt.Errorf("version_id, route, or publication_id is required")
	}
	if err != nil {
		return nil, err
	}

	from := q.FromBlock
	if from < 0 {
		from = 0
	}
	maxChars := q.MaxChars
	if maxChars <= 0 {
		maxChars = publishedStoryDefaultMaxChars
	}
	if maxChars > publishedStoryCapMaxChars {
		maxChars = publishedStoryCapMaxChars
	}

	total := len(story.blocks)
	blocks := make([]PublishedStoryBlock, 0)
	nextBlock := 0
	if from < total {
		chars := 0
		for i := from; i < total; i++ {
			b := story.blocks[i]
			if i > from && chars+len(b.Text) > maxChars {
				nextBlock = i
				break
			}
			blocks = append(blocks, PublishedStoryBlock{ID: b.ID, Kind: b.Kind, Text: b.Text})
			chars += len(b.Text)
		}
	}
	return &PublishedStoryBlocksResponse{
		SourceKind:           "publication_version",
		PublicationID:        story.meta.PublicationID,
		PublicationVersionID: story.versionCanonicalID,
		SourceDocID:          story.meta.SourceDocID,
		MergedInto:           story.mergedInto,
		ManifestHash:         story.meta.ManifestHash,
		Revision:             story.meta.Revision,
		RoutePath:            story.routePath,
		PermalinkPath:        story.permalinkPath,
		URL:                  "pub:" + story.permalinkPath,
		Title:                story.pubTitle,
		PublishedAt:          story.meta.PublishedAt,
		BlockCount:           total,
		FromBlock:            from,
		NextBlock:            nextBlock,
		Blocks:               blocks,
	}, nil
}

// HandleInternalPublishedStory serves GET /internal/platform/published/story.
// Admits a host-internal caller or any bound guest (same rule as
// published/search and published/ask); serves only active public publications.
func (h *Handler) HandleInternalPublishedStory(w http.ResponseWriter, r *http.Request) {
	if !h.admitPublishedRead(w, r) {
		return
	}
	q := r.URL.Query()
	parseInt := func(key string) (int, bool) {
		raw := strings.TrimSpace(q.Get(key))
		if raw == "" {
			return 0, true
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			writeJSON(w, http.StatusBadRequest, apiError{Error: key + " must be a non-negative integer"})
			return 0, false
		}
		return n, true
	}
	revision, ok := parseInt("revision")
	if !ok {
		return
	}
	fromBlock, ok := parseInt("from_block")
	if !ok {
		return
	}
	maxChars, ok := parseInt("max_chars")
	if !ok {
		return
	}
	query := PublishedStoryQuery{
		VersionID:     strings.TrimSpace(q.Get("version_id")),
		Route:         strings.TrimSpace(q.Get("route")),
		PublicationID: strings.TrimSpace(q.Get("publication_id")),
		Revision:      revision,
		FromBlock:     fromBlock,
		MaxChars:      maxChars,
	}
	if query.VersionID == "" && query.Route == "" && query.PublicationID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "version_id, route, or publication_id is required"})
		return
	}
	out, err := h.service.ReadPublishedStoryBlocks(r.Context(), query)
	if err != nil {
		if errors.Is(err, errVersionNotReadable) {
			writeJSON(w, http.StatusNotFound, apiError{Error: err.Error()})
			return
		}
		log.Printf("corpusd: read published story: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to read published story"})
		return
	}
	writeJSON(w, http.StatusOK, out)
}
