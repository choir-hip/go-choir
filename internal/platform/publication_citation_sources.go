package platform

import (
	"context"
	"encoding/json"
	"net/url"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Citation enrichment for a publication bundle. The published manifest's
// source entities are the document's cited sources; this file resolves each
// source's best real headline and excerpt (from the source entity, pinned
// resolved block, capture metadata, search lead, and finally the page's own
// lead text) and recognizes a cited own-host Choir story through its public
// route, so resolution and clients render a cited story as a story rather
// than as a bare hostname.

type citationSourceInfo struct {
	index               int
	source              PublicationSourceEntity
	raw                 map[string]any
	targetID            string
	uri                 string
	captureID           string
	pubVersionID        string
	podcastClipID       string
	podcastTranscriptID string
	podcastCIDs         []string
	refDoc              string
	refCID              string
	explicitTitle       string
	metaRoute           string
	transclusions       []PublicationTransclusion
}

type citationStoryTarget struct {
	PublicationID string
	Title         string
	Dek           string
	Route         string
}

// enrichPublicationCitations builds PublicationBundle.References and returns
// the source entities backfilled with a display.title, excerpt and
// target_route for older clients. It never fails the bundle: any missing
// metadata degrades to the next source of truth.
func (s *Service) enrichPublicationCitations(
	ctx context.Context,
	og *ObjectGraphStore,
	ownerID string,
	bodyDoc json.RawMessage,
	resolved []ResolvedBlock,
	sourceEntities []PublicationSourceEntity,
	transclusions []PublicationTransclusion,
) ([]PublicationReference, []PublicationSourceEntity) {
	outEntities := append([]PublicationSourceEntity(nil), sourceEntities...)
	references := []PublicationReference{}
	if len(sourceEntities) == 0 {
		return references, outEntities
	}
	ownHost := publicBaseHost(s.publicBase())

	transByEntity := map[string][]PublicationTransclusion{}
	for _, tr := range transclusions {
		id := strings.TrimSpace(tr.SourceEntityID)
		if id == "" {
			continue
		}
		transByEntity[id] = append(transByEntity[id], tr)
	}

	infos := make([]citationSourceInfo, 0, len(sourceEntities))
	captureIDs := map[string]bool{}
	for i, se := range sourceEntities {
		info := citationSourceInfo{index: i, source: se, transclusions: transByEntity[strings.TrimSpace(se.SourceEntityID)]}
		if len(se.Entity) > 0 {
			var raw map[string]any
			if json.Unmarshal(se.Entity, &raw) == nil {
				info.raw = raw
			}
		}
		if info.raw == nil {
			info.raw = map[string]any{}
		}
		target := mapValue(info.raw["target"])
		info.targetID = firstNonEmpty(
			firstString(target, "id", "content_id", "item_id", "public_record_id", "publication_version_id", "revision_id", "doc_id", "target_id"),
			se.TargetID,
			firstString(info.raw, "target_id"),
		)
		info.uri = firstNonEmpty(
			firstString(target, "uri", "url", "source_url", "href", "canonical_url"),
			firstString(info.raw, "uri", "url", "source_url", "href"),
		)
		if info.uri == "" && (strings.HasPrefix(info.targetID, "http://") || strings.HasPrefix(info.targetID, "https://")) {
			info.uri = info.targetID
		}
		display := nestedObject(info.raw, "display")
		info.explicitTitle = firstNonEmpty(
			firstString(display, "title", "label", "name"),
			firstString(info.raw, "title", "label", "name"),
		)
		targetMeta := nestedObject(target, "metadata")
		info.metaRoute = firstString(targetMeta, "target_route")
		if info.metaRoute == "" {
			info.metaRoute = firstString(nestedObject(info.raw, "metadata"), "target_route")
		}
		captureDoc := firstNonEmpty(
			firstString(targetMeta, "capture_doc"),
			firstString(nestedObject(info.raw, "metadata"), "capture_doc"),
		)
		for _, tr := range info.transclusions {
			if tr.Ref == nil {
				continue
			}
			doc := strings.TrimSpace(tr.Ref.Doc)
			if isCaptureCanonicalID(doc) && info.captureID == "" {
				info.captureID = doc
			}
			if isPublicationVersionCanonicalID(doc) && info.pubVersionID == "" {
				info.pubVersionID = doc
			}
			if isPodcastClipCanonicalID(doc) && info.podcastClipID == "" {
				info.podcastClipID = doc
			}
			if isPodcastTranscriptCanonicalID(doc) && info.podcastTranscriptID == "" {
				info.podcastTranscriptID = doc
			}
			isPod := isPodcastClipCanonicalID(doc) || isPodcastTranscriptCanonicalID(doc)
			if info.refDoc == "" && (isCaptureCanonicalID(doc) || isPublicationVersionCanonicalID(doc) || isPod) {
				info.refDoc = doc
			}
			if cid := strings.TrimSpace(tr.Ref.CID); cid != "" {
				if info.refCID == "" {
					info.refCID = cid
				}
				if isPod {
					info.podcastCIDs = append(info.podcastCIDs, cid)
				}
			}
		}
		if info.captureID == "" {
			if isCaptureCanonicalID(info.targetID) {
				info.captureID = info.targetID
			} else if isCaptureCanonicalID(captureDoc) {
				info.captureID = captureDoc
			}
		}
		if info.refDoc == "" {
			info.refDoc = firstNonEmpty(info.pubVersionID, info.podcastClipID, info.podcastTranscriptID, info.captureID)
		}
		if info.captureID != "" {
			captureIDs[info.captureID] = true
		}
		infos = append(infos, info)
	}

	// Load capture metadata once for every cited capture.
	captures := map[string]objectgraph.Object{}
	captureMeta := map[string]objectgraph.WebCaptureMetadata{}
	if len(captureIDs) > 0 {
		ids := make([]string, 0, len(captureIDs))
		for id := range captureIDs {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		if got, err := og.GetObjects(ctx, ids); err == nil {
			for id, obj := range got {
				if obj.Tombstone {
					continue
				}
				captures[id] = obj
				if meta, merr := objectgraph.WebCaptureMetadataFromObject(obj); merr == nil {
					captureMeta[id] = meta
				}
			}
		}
	}

	// Search leads by URL key, scoped to the capture's owner and computer.
	// A missing or unready search_leads table is not an error: titles and
	// snippets simply come from the other sources.
	leadURLs := map[string]bool{}
	scopes := map[string][2]string{}
	for _, info := range infos {
		addURL := func(u string) {
			if strings.TrimSpace(u) != "" {
				leadURLs[u] = true
			}
		}
		addURL(info.uri)
		addURL(info.metaRoute)
		if meta, ok := captureMeta[info.captureID]; ok {
			addURL(meta.URL)
			addURL(meta.CanonicalURL)
		}
		if b := citationResolvedBlock(resolved, firstNonEmpty(info.refDoc, info.captureID), info.refCID, info.uri); b != nil {
			addURL(b.URL)
		}
		if obj, ok := captures[info.captureID]; ok {
			owner := firstNonEmpty(obj.OwnerID, ownerID)
			computer := obj.ComputerID
			if owner != "" && computer != "" {
				scopes[owner+"\x00"+computer] = [2]string{owner, computer}
			}
		}
	}
	leadsByKey := map[string]SearchLead{}
	if len(leadURLs) > 0 && s.store != nil && s.store.searchLeadsReady() {
		urls := make([]string, 0, len(leadURLs))
		for u := range leadURLs {
			urls = append(urls, u)
		}
		sort.Strings(urls)
		for _, scope := range scopes {
			leads, lerr := s.store.SearchLeadsByURL(ctx, scope[0], scope[1], urls, len(urls))
			if lerr != nil {
				continue
			}
			for _, lead := range leads {
				key := lead.URLKey
				if key == "" {
					key = captureURLKey(lead.URL)
				}
				if key == "" {
					continue
				}
				if _, seen := leadsByKey[key]; !seen {
					leadsByKey[key] = lead
				}
			}
		}
	}
	leadFor := func(urls ...string) (SearchLead, bool) {
		for _, u := range urls {
			u = strings.TrimSpace(u)
			if u == "" {
				continue
			}
			if lead, ok := leadsByKey[captureURLKey(u)]; ok {
				return lead, true
			}
		}
		return SearchLead{}, false
	}

	storyTargets := map[string]*citationStoryTarget{}
	storyForRoute := func(route string) *citationStoryTarget {
		if route == "" {
			return nil
		}
		if got, ok := storyTargets[route]; ok {
			return got
		}
		got := s.citationStoryTargetForRoute(ctx, og, route)
		storyTargets[route] = got
		return got
	}
	podcastClips := map[string]*canonicalPodcastClip{}
	podcastClipFor := func(id string) *canonicalPodcastClip {
		if id == "" {
			return nil
		}
		if got, ok := podcastClips[id]; ok {
			return got
		}
		got, err := s.readCanonicalPodcastClip(ctx, og, id)
		if err != nil {
			podcastClips[id] = nil
			return nil
		}
		podcastClips[id] = got
		return got
	}
	podcastTranscripts := map[string]*canonicalPodcastTranscript{}
	podcastTranscriptFor := func(id string) *canonicalPodcastTranscript {
		if id == "" {
			return nil
		}
		if got, ok := podcastTranscripts[id]; ok {
			return got
		}
		got, err := s.readCanonicalPodcastTranscript(ctx, og, id)
		if err != nil {
			podcastTranscripts[id] = nil
			return nil
		}
		podcastTranscripts[id] = got
		return got
	}
	citationNumbers := publicationReferenceNumbers(bodyDoc, sourceEntities)

	for i := range infos {
		info := &infos[i]
		var block *ResolvedBlock
		block = citationResolvedBlock(resolved, firstNonEmpty(info.refDoc, info.captureID), info.refCID, info.uri)
		meta, hasMeta := captureMeta[info.captureID]
		captureURLs := []string{}
		if hasMeta {
			captureURLs = append(captureURLs, meta.URL, meta.CanonicalURL)
		}
		if block != nil && block.URL != "" {
			captureURLs = append(captureURLs, block.URL)
		}
		urls := append([]string{info.uri}, captureURLs...)

		// Detect an own-host story citation:
		//   1. Direct corpus publication_version references come ONLY from
		//      verified transclusion anchors (tr.Ref.Doc), never untrusted
		//      target metadata or target.id, and resolve authoritatively from
		//      the object graph; if withdrawn or non-public, never fall back.
		//   2. pub:/pub/texture/... URIs resolve strictly through storyForRoute
		//      only for publication_span/publication_version entities without a
		//      web capture anchor.
		//   3. Legacy web capture citations honor stored target_route only when
		//      the URI is empty or on our own host, so an external URL with forged
		//      target_route metadata cannot adopt a public story's identity.
		var story *citationStoryTarget
		var podClip *canonicalPodcastClip
		var podTranscript *canonicalPodcastTranscript
		isPodcastAnchor := info.podcastClipID != "" || info.podcastTranscriptID != ""
		targetKind := firstString(mapValue(info.raw["target"]), "kind")
		if info.pubVersionID != "" {
			story = s.citationStoryTargetForVersion(ctx, og, info.pubVersionID)
		} else if isPodcastAnchor {
			// Corpus podcast references come ONLY from verified transclusion
			// anchors (tr.Ref.Doc), never untrusted target metadata or target.id.
			if info.podcastClipID != "" {
				podClip = podcastClipFor(info.podcastClipID)
			} else {
				podTranscript = podcastTranscriptFor(info.podcastTranscriptID)
			}
		} else if info.captureID == "" && (targetKind == "publication_span" || targetKind == "publication_version") && strings.HasPrefix(strings.TrimSpace(info.uri), "pub:") {
			if bare, _, ok := parsePublicationRoute(normalizePublicationRoutePath(strings.TrimPrefix(strings.TrimSpace(info.uri), "pub:"))); ok {
				story = storyForRoute(bare)
			}
		} else {
			var route string
			if info.metaRoute != "" {
				metaRouteAllowed := strings.TrimSpace(info.uri) == ""
				if !metaRouteAllowed {
					_, metaRouteAllowed = classifyOwnURL(info.uri, ownHost)
				}
				if metaRouteAllowed {
					if bare, _, ok := parsePublicationRoute(normalizePublicationRoutePath(info.metaRoute)); ok {
						route = bare
					}
				}
			}
			if route == "" {
				for _, rawURL := range urls {
					if r, _ := classifyOwnURL(rawURL, ownHost); r != "" {
						route = r
						break
					}
				}
			}
			if route != "" {
				story = storyForRoute(route)
			}
		}

		hadPodcastURI := isPodcastPseudoURI(info.uri)
		filteredURLs := make([]string, 0, len(urls))
		for _, u := range urls {
			if isPodcastPseudoURI(u) {
				hadPodcastURI = true
				continue
			}
			filteredURLs = append(filteredURLs, u)
		}
		host := ""
		citationURL := firstNonEmpty(filteredURLs...)
		if citationURL != "" {
			host = citationHost(citationURL)
		}
		if host == "" && ownHost != "" && !hadPodcastURI && !isPodcastAnchor {
			host = citationHost(ownHost)
		}
		sourceID := firstNonEmpty(info.source.SourceEntityID, info.source.ID)
		if host == "" && info.targetID != "" {
			// target id can be a URL when the entity carried no target.uri.
			if strings.HasPrefix(info.targetID, "http://") || strings.HasPrefix(info.targetID, "https://") {
				citationURL = info.targetID
				host = citationHost(citationURL)
			}
		}

		excerpt := citationExcerpt(citationPinnedText(info.transclusions))
		if excerpt == "" && block != nil {
			excerpt = citationExcerpt(block.Text)
		}
		if excerpt == "" && hasMeta {
			hash := strings.TrimPrefix(strings.TrimSpace(meta.ExtractedTextBlobID), "sha256:")
			if len(hash) == 64 {
				if lead, lerr := captureLeadPassage(s.captureBodies, hash); lerr == nil {
					excerpt = citationExcerpt(lead)
				}
			}
		}
		if excerpt == "" {
			if lead, ok := leadFor(urls...); ok {
				excerpt = citationExcerpt(lead.Snippet)
			}
		}
		if story != nil && story.Dek != "" {
			// A cited published story's own dek is the excerpt clients show
			// for the story reference.
			excerpt = citationExcerpt(story.Dek)
		}

		title := ""
		if ok := citationUsableTitle(info.explicitTitle, host, sourceID, citationURL, info.targetID); ok {
			title = strings.TrimSpace(info.explicitTitle)
		}
		if title == "" && block != nil && citationUsableTitle(block.Title, host, sourceID, citationURL, info.targetID) {
			title = strings.TrimSpace(block.Title)
		}
		if title == "" && hasMeta && citationUsableTitle(meta.Title, host, sourceID, citationURL, info.targetID) {
			title = strings.TrimSpace(meta.Title)
		}
		if title == "" {
			if lead, ok := leadFor(urls...); ok && citationUsableTitle(lead.Title, host, sourceID, citationURL, info.targetID) {
				title = strings.TrimSpace(lead.Title)
			}
		}
		if title == "" && excerpt != "" {
			if candidate := citationTitleFromExcerpt(excerpt); citationUsableTitle(candidate, host, sourceID, citationURL, info.targetID) {
				title = candidate
			}
		}
		if title == "" && story != nil && story.Title != "" {
			title = strings.TrimSpace(story.Title)
		}
		if title == "" {
			title = host
		}

		ref := PublicationReference{
			ID:              sourceID,
			Kind:            "cited",
			TargetKind:      "external",
			Title:           title,
			Excerpt:         excerpt,
			URL:             citationURL,
			Host:            host,
			CitationNumbers: citationNumbers[sourceID],
		}
		if story != nil {
			ref.TargetKind = "story"
			ref.Route = story.Route
			ref.PublicationID = story.PublicationID
			if story.Title != "" {
				ref.Title = story.Title
			}
			ref.Host = citationHost(ownHost)
			if ref.Host == "" {
				ref.Host = citationHost(s.publicBase())
			}
			ref.URL = strings.TrimRight(s.publicBase(), "/") + story.Route
			if story.Dek != "" {
				ref.Excerpt = citationExcerpt(story.Dek)
			}
		} else if podClip != nil {
			ref.TargetKind = "podcast_clip"
			ref.ClipID = podClip.row.ClipID
			ref.EpisodeID = podClip.ep.EpisodeID
			ref.Show = podClip.ep.Show
			ref.EpisodeTitle = podClip.ep.Title
			ref.AudioURL = podClip.ep.EnclosureURL
			ref.URL = podClip.ep.EnclosureURL
			ref.Host = citationHost(podClip.ep.EnclosureURL)
			if block == nil || block.Version == "" || block.Version == podClip.contentHash {
				ref.StartSec = floatPtr(podClip.row.Start)
				ref.EndSec = floatPtr(podClip.row.End)
				ref.Fingerprint = podClip.row.Fingerprint
			}
			if t := formatPodcastRefTitle(podClip.ep.Show, podClip.ep.Title); t != "" {
				ref.Title = t
			}
			if ref.Excerpt == "" {
				ref.Excerpt = citationExcerpt(podClip.row.Quote)
			}
		} else if podTranscript != nil {
			ref.TargetKind = "podcast_transcript"
			ref.EpisodeID = podTranscript.ep.EpisodeID
			ref.Show = podTranscript.ep.Show
			ref.EpisodeTitle = podTranscript.ep.Title
			ref.AudioURL = podTranscript.ep.EnclosureURL
			ref.URL = podTranscript.ep.EnclosureURL
			ref.Host = citationHost(podTranscript.ep.EnclosureURL)
			if t := formatPodcastRefTitle(podTranscript.ep.Show, podTranscript.ep.Title); t != "" {
				ref.Title = t
			}
			cids := info.podcastCIDs
			if len(cids) == 0 && info.refCID != "" {
				cids = []string{info.refCID}
			}
			haveSpan := false
			var minStart, maxEnd float64
			firstSegText := ""
			for _, cid := range cids {
				idx, ok := parsePodcastSegmentCID(cid)
				if !ok || idx >= len(podTranscript.tr.Segments) {
					continue
				}
				seg := podTranscript.tr.Segments[idx]
				if !haveSpan {
					minStart, maxEnd = seg.Start, seg.End
					firstSegText = seg.Text
					haveSpan = true
				} else {
					if seg.Start < minStart {
						minStart = seg.Start
					}
					if seg.End > maxEnd {
						maxEnd = seg.End
					}
				}
			}
			if haveSpan && (block == nil || block.Version == "" || block.Version == podTranscript.contentHash) {
				ref.StartSec = floatPtr(minStart)
				ref.EndSec = floatPtr(maxEnd)
				if ref.Excerpt == "" {
					ref.Excerpt = citationExcerpt(firstSegText)
				}
			}
		}
		if isPodcastPseudoURI(ref.URL) {
			ref.URL = ""
			ref.Host = ""
		}
		references = append(references, ref)

		// Backfill the SourceEntities response for older clients: fill an
		// empty display.title and expose excerpt/target_route.
		if len(outEntities) > i {
			outEntities[i].Excerpt = ref.Excerpt
			outEntities[i].TargetRoute = ref.Route
			outEntities[i].Entity = backfillSourceEntityDisplay(outEntities[i].Entity, ref.Title, ref.Excerpt, ref.Route)
		}
	}
	return references, outEntities
}

// citationPinnedText reads a source entity's pinned citation quote or
// transclusion snapshot.
func citationPinnedText(trs []PublicationTransclusion) string {
	quote, snapshot := "", ""
	for _, tr := range trs {
		if tr.Ref != nil && strings.TrimSpace(tr.Ref.Quote) != "" && quote == "" {
			quote = tr.Ref.Quote
		}
		if strings.TrimSpace(tr.SnapshotText) != "" && snapshot == "" {
			snapshot = tr.SnapshotText
		}
	}
	if quote != "" {
		return quote
	}
	return snapshot
}

// citationResolvedBlock finds the pinned block for a capture (preferring the
// ref's block cid, else the first block pinned from that capture, else a
// block whose URL matches).
func citationResolvedBlock(blocks []ResolvedBlock, captureID, cid, rawURL string) *ResolvedBlock {
	var fallback *ResolvedBlock
	for i := range blocks {
		b := &blocks[i]
		if captureID != "" && b.Doc == captureID {
			if cid != "" && b.CID == cid {
				return b
			}
			if fallback == nil {
				fallback = b
			}
			continue
		}
		if fallback == nil && captureID == "" && rawURL != "" && b.URL == rawURL {
			fallback = b
		}
	}
	return fallback
}

// citationUsableTitle rejects placeholder titles that only repeat the host,
// source entity id, target id or URL.
func citationUsableTitle(title, host, sourceEntityID, rawURL, targetID string) bool {
	title = strings.TrimSpace(title)
	if title == "" {
		return false
	}
	lower := strings.ToLower(title)
	for _, bad := range []string{host, sourceEntityID, rawURL, targetID} {
		bad = strings.ToLower(strings.TrimSpace(bad))
		if bad != "" && lower == bad {
			return false
		}
	}
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return false
	}
	return true
}

// citationHost is a cleaned display host: lower-case hostname without www.
func citationHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	return strings.TrimPrefix(host, "www.")
}

// citationAbbreviations are abbreviations whose trailing period does not
// end a sentence. Lower-case, without the dot; dotted initialisms (U.S.,
// e.g., i.e.) are recognized separately from their shape.
var citationAbbreviations = map[string]struct{}{
	"dr": {}, "mr": {}, "ms": {}, "mrs": {}, "mx": {}, "prof": {},
	"st": {}, "inc": {}, "ltd": {}, "corp": {}, "co": {}, "no": {},
	"vs": {}, "v": {}, "etc": {}, "jr": {}, "sr": {}, "fig": {},
	"dept": {}, "est": {}, "approx": {}, "al": {}, "eg": {}, "ie": {},
}

// citationAbbreviationBefore reports whether the period at dot follows an
// abbreviation, an initial, or a dotted initialism rather than ending a
// sentence.
func citationAbbreviationBefore(runes []rune, dot int) bool {
	if dot <= 0 {
		return false
	}
	j := dot - 1
	for j >= 0 && (unicode.IsLetter(runes[j]) || runes[j] == '.') {
		j--
	}
	token := string(runes[j+1 : dot])
	if token == "" {
		return false
	}
	if _, ok := citationAbbreviations[strings.ToLower(token)]; ok {
		return true
	}
	parts := strings.Split(token, ".")
	if len(parts) == 1 {
		r := []rune(token)
		return len(r) == 1 && unicode.IsLetter(r[0])
	}
	letters := 0
	for _, part := range parts {
		r := []rune(part)
		if len(r) == 0 || len(r) > 2 {
			return false
		}
		for _, ch := range r {
			if !unicode.IsLetter(ch) {
				return false
			}
			letters++
		}
	}
	return letters > 0
}

// citationTerminatorEndsSentence reports whether the punctuation rune at i is
// a sentence terminator rather than part of a decimal number, ellipsis or
// abbreviation.
func citationTerminatorEndsSentence(runes []rune, i int) bool {
	if runes[i] != '.' {
		return true
	}
	if (i > 0 && runes[i-1] == '.') || (i+1 < len(runes) && runes[i+1] == '.') {
		return false
	}
	if i > 0 && i+1 < len(runes) && unicode.IsDigit(runes[i-1]) && unicode.IsDigit(runes[i+1]) {
		return false
	}
	return !citationAbbreviationBefore(runes, i)
}

func citationClosingRune(r rune) bool {
	switch r {
	case '"', '\'', '”', '’', ')', ']':
		return true
	}
	return false
}

func citationSentenceStartRune(r rune) bool {
	if unicode.IsUpper(r) || unicode.IsDigit(r) {
		return true
	}
	switch r {
	case '"', '\'', '“', '‘', '«', '(', '[':
		return true
	}
	return false
}

// citationSplitSentences splits normalized text at real sentence boundaries.
// A boundary needs a terminator that is not part of a decimal, domain,
// ellipsis or abbreviation, and the next non-space rune must be upper-case,
// a quote/opening bracket, a digit, or end of text.
func citationSplitSentences(text string) []string {
	runes := []rune(text)
	var sentences []string
	start := 0
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r != '.' && r != '!' && r != '?' {
			continue
		}
		if !citationTerminatorEndsSentence(runes, i) {
			continue
		}
		end := i
		for end+1 < len(runes) && citationClosingRune(runes[end+1]) {
			end++
		}
		if end+1 < len(runes) && !unicode.IsSpace(runes[end+1]) {
			continue
		}
		next := end + 1
		for next < len(runes) && unicode.IsSpace(runes[next]) {
			next++
		}
		if next < len(runes) && !citationSentenceStartRune(runes[next]) {
			continue
		}
		if s := strings.TrimSpace(string(runes[start : end+1])); s != "" {
			sentences = append(sentences, s)
		}
		start = end + 1
		i = end
	}
	if start < len(runes) {
		if tail := strings.TrimSpace(string(runes[start:])); tail != "" {
			sentences = append(sentences, tail)
		}
	}
	return sentences
}

// citationExcerpt normalizes whitespace and keeps one or two clean sentences
// up to 220 runes.
func citationExcerpt(raw string) string {
	text := strings.Join(strings.Fields(raw), " ")
	if text == "" {
		return ""
	}
	const maxRunes = 220
	sentences := citationSplitSentences(text)
	var out string
	kept := 0
	for _, sent := range sentences {
		if sent == "" {
			continue
		}
		candidate := sent
		if out != "" {
			candidate = out + " " + sent
		}
		if utf8.RuneCountInString(candidate) <= maxRunes {
			out = candidate
			kept++
			if kept >= 2 {
				break
			}
			continue
		}
		if out == "" {
			return clipCitationText(sent, maxRunes)
		}
		break
	}
	if out == "" {
		return clipCitationText(text, maxRunes)
	}
	return out
}

// citationTitleFromExcerpt uses the first clean sentence or headline fragment
// of an excerpt as a fallback title for pages with no HTML title.
func citationTitleFromExcerpt(excerpt string) string {
	text := strings.Join(strings.Fields(excerpt), " ")
	if text == "" {
		return ""
	}
	if sentences := citationSplitSentences(text); len(sentences) > 0 {
		text = trimCitationSentenceEnd(sentences[0])
	}
	if text == "" {
		return ""
	}
	return clipCitationText(text, 90)
}

// trimCitationSentenceEnd removes a sentence-ending punctuation run (but not
// a terminal abbreviation or ellipsis) from a title fragment.
func trimCitationSentenceEnd(s string) string {
	r := []rune(strings.TrimSpace(s))
	for len(r) > 0 {
		last := r[len(r)-1]
		if last != '.' && last != '!' && last != '?' {
			break
		}
		if last == '.' {
			if len(r) >= 2 && r[len(r)-2] == '.' {
				break
			}
			if citationAbbreviationBefore(r, len(r)-1) {
				break
			}
		}
		r = r[:len(r)-1]
	}
	return strings.TrimSpace(string(r))
}

// clipCitationText cuts to max runes at a word boundary and marks the cut.
func clipCitationText(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	cut := string(runes[:max])
	if i := strings.LastIndex(cut, " "); i > max/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:.-") + "…"
}

// publicationReferenceNumbers assigns citation numbers in body reading order
// to each cited source entity, with any remaining source entities numbered
// after in source-list order.
func publicationReferenceNumbers(bodyDoc json.RawMessage, entities []PublicationSourceEntity) map[string][]int {
	out := map[string][]int{}
	if len(entities) == 0 {
		return out
	}
	next := 0
	seen := map[string]int{}
	var walk func(any)
	walk = func(v any) {
		m, ok := v.(map[string]any)
		if !ok {
			return
		}
		if typ, _ := m["type"].(string); typ == "source_ref" {
			attrs := mapValue(m["attrs"])
			id := firstString(attrs, "source_entity_id")
			if id != "" {
				if _, ok := seen[id]; !ok {
					next++
					seen[id] = next
					out[id] = []int{next}
				}
			}
		}
		if doc := mapValue(m["doc"]); doc != nil {
			walk(doc)
		}
		if content, ok := m["content"].([]any); ok {
			for _, child := range content {
				walk(child)
			}
		}
	}
	if len(bodyDoc) > 0 {
		var doc map[string]any
		if json.Unmarshal(bodyDoc, &doc) == nil {
			walk(doc)
		}
	}
	for _, e := range entities {
		id := firstNonEmpty(e.SourceEntityID, e.ID)
		if id == "" {
			continue
		}
		if _, ok := out[id]; ok {
			continue
		}
		next++
		seen[id] = next
		out[id] = []int{next}
	}
	return out
}

// backfillSourceEntityDisplay fills display.title in a response source
// entity's JSON when it was empty and adds the optional excerpt/target_route
// response metadata, preserving every other field.
func backfillSourceEntityDisplay(raw json.RawMessage, title, excerpt, route string) json.RawMessage {
	if len(raw) == 0 || (strings.TrimSpace(title) == "" && strings.TrimSpace(excerpt) == "" && strings.TrimSpace(route) == "") {
		return raw
	}
	var obj map[string]any
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		return raw
	}
	changed := false
	if strings.TrimSpace(title) != "" {
		display := nestedObject(obj, "display")
		if display == nil || strings.TrimSpace(firstString(display, "title")) == "" {
			if display == nil {
				display = map[string]any{}
				obj["display"] = display
			}
			display["title"] = title
			changed = true
		}
	}
	if excerpt = strings.TrimSpace(excerpt); excerpt != "" && strings.TrimSpace(firstString(obj, "excerpt")) == "" {
		obj["excerpt"] = excerpt
		changed = true
	}
	if route = strings.TrimSpace(route); route != "" {
		if strings.TrimSpace(firstString(obj, "target_route")) == "" {
			obj["target_route"] = route
			changed = true
		}
		target := nestedObject(obj, "target")
		if target != nil {
			meta := nestedObject(target, "metadata")
			if meta == nil {
				meta = map[string]any{}
				target["metadata"] = meta
			}
			if strings.TrimSpace(firstString(meta, "target_route")) == "" {
				meta["target_route"] = route
				changed = true
			}
		}
	}
	if !changed {
		return raw
	}
	updated, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return json.RawMessage(updated)
}

// citationStoryTargetForVersion resolves an active public publication_version
// canonical ID directly from the object graph into a story reference target.
func (s *Service) citationStoryTargetForVersion(ctx context.Context, og *ObjectGraphStore, versionID string) *citationStoryTarget {
	if og == nil || !isPublicationVersionCanonicalID(versionID) {
		return nil
	}
	story, err := s.readCanonicalPublicationVersion(ctx, versionID)
	if err != nil || story == nil || story.routePath == "" {
		return nil
	}
	title := story.pubTitle
	dek := ""
	for _, b := range story.blocks {
		if b.Kind == "heading" {
			continue
		}
		if t := strings.TrimSpace(b.Text); t != "" {
			dek = dekFromText(t)
			break
		}
	}
	if dek == "" {
		dek = dekFromBodyDoc(story.bodyDoc)
	}
	if title == "" && dek == "" {
		return nil
	}
	return &citationStoryTarget{
		PublicationID: story.meta.PublicationID,
		Title:         title,
		Dek:           dek,
		Route:         story.routePath,
	}
}

// citationStoryTargetForRoute resolves an active public publication route
// into a story reference target (title, dek/lead paragraph and publication id).
func (s *Service) citationStoryTargetForRoute(ctx context.Context, og *ObjectGraphStore, route string) *citationStoryTarget {
	if og == nil || route == "" {
		return nil
	}
	routeObj, err := og.GetObjectByMetadata(ctx, "choir.public_route", "$.route_path", route)
	if err != nil || routeObj.Tombstone {
		return nil
	}
	target := routeTarget(routeObj.Metadata)
	if target == "" {
		return nil
	}
	pubObj, err := og.GetObject(ctx, target)
	if err != nil || pubObj.Tombstone {
		return nil
	}
	var pub struct {
		PublicationID string `json:"publication_id"`
		Title         string `json:"title"`
		State         string `json:"state"`
	}
	if json.Unmarshal(pubObj.Metadata, &pub) != nil || (pub.State != "published" && pub.State != "merged") {
		return nil
	}
	versions, err := publishedVersions(ctx, og, pubObj.CanonicalID)
	if err != nil || len(versions) == 0 {
		return nil
	}
	latest := versions[len(versions)-1]
	manifest, err := s.frontManifest(ctx, og, latest.CanonicalID)
	if err != nil || !publicationAccessPolicyAllowsPublicRoute(manifest.AccessPolicy) {
		return nil
	}
	title := firstNonEmpty(pub.Title, manifest.Title)
	dek := dekFromBodyDoc(manifest.BodyDoc)
	if dek == "" && manifest.StorageRef != "" {
		if content, rerr := s.readBlob(manifest.StorageRef); rerr == nil {
			dek = dekFromText(string(content))
		}
	}
	if title == "" && dek == "" {
		return nil
	}
	return &citationStoryTarget{
		PublicationID: firstNonEmpty(pub.PublicationID),
		Title:         title,
		Dek:           dek,
		Route:         route,
	}
}
