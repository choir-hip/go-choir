package yaegikernel

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Editorial image search and selection for the Research and Texture desks
// (docs/changes/2026-12-23-paper-editorial-image-search-and-selection.md).
// SearchImages searches the vetted non-AI image corpus and Wikimedia Commons
// for real rights-permitted photographs. Texture alone may SelectStoryImage
// or RefuseStoryImage for its own published story version.

// ImageSearchPayload defines ActionImageSearch: a topic, optional entity
// terms and the result count (0 means the host's default).
type ImageSearchPayload struct {
	Query    string   `json:"query"`
	Entities []string `json:"entities,omitempty"`
	Limit    int      `json:"limit,omitempty"`
}

// SelectStoryImagePayload defines ActionSelectStoryImage: the vetted
// candidate, honest alt text, caption and the label ("File photo" when empty).
type SelectStoryImagePayload struct {
	CandidateID string `json:"candidate_id"`
	AltText     string `json:"alt_text"`
	Caption     string `json:"caption,omitempty"`
	Label       string `json:"label,omitempty"`
}

// ViewImagePayload defines ActionViewImage: 1..6 vetted candidate IDs
// (corpus img-... or commons:File:...) to load into the desk's next turn as
// labelled image blocks.
type ViewImagePayload struct {
	CandidateIDs []string `json:"candidate_ids"`
}

// ForecastImagePayload defines ActionForecastImage: a four-stroke editorial
// image precommitment recorded before or after ViewImage. The host binds
// owner_id, computer_id, doc_id, and desk from the cell execution context.
type ForecastImagePayload struct {
	Stage              string   `json:"stage"`
	Section            string   `json:"section,omitempty"`
	Entities           []string `json:"entities,omitempty"`
	CandidateIDs       []string `json:"candidate_ids,omitempty"`
	ExpectedFit        float64  `json:"expected_fit"`
	ExpectedMultiPhoto float64  `json:"expected_multi_photo"`
	PredictedAction    string   `json:"predicted_action"`
	Rationale          string   `json:"rationale,omitempty"`
	IdempotencyKey     string   `json:"idempotency_key,omitempty"`
}

// ImagePriorsPayload defines ActionImagePriors: aggregate desk/section
// editorial image calibration priors from settled choir.image_forecast rows.
type ImagePriorsPayload struct {
	Desk    string `json:"desk,omitempty"`
	Section string `json:"section,omitempty"`
	Limit   int    `json:"limit,omitempty"`
}

// RefuseStoryImagePayload defines ActionRefuseStoryImage: Texture's explicit
// "no image" for its story version.
type RefuseStoryImagePayload struct {
	Reason string `json:"reason"`
}

// SearchImages searches the image corpus and Wikimedia Commons for real,
// rights-permitted photographs (CC0 / public domain, CC BY, CC BY-SA only) to
// illustrate a story. query is the topic or scene; entities is optional
// comma-separated entity/subject names; limit 0 means 6 (at most 12). The
// answer is JSON bytes: query, candidates (candidate_id, source, title,
// description, caption, alt, width, height, rights, license, license_url,
// attribution, creator, source_url, in_corpus, score), corpus_hits,
// commons_hits, rejected_rights, note and commons_note. A Commons refusal or
// backoff is a note beside any corpus hits, never a failed call. Use a
// candidate's candidate_id with choir.SelectStoryImage.
func (s *ChoirScope) SearchImages(query string, entities string, limit int) (JSON, error) {
	var list []string
	for _, part := range strings.FieldsFunc(entities, func(r rune) bool { return r == ',' || r == ';' }) {
		if part = strings.TrimSpace(part); part != "" {
			list = append(list, part)
		}
	}
	var out JSON
	err := s.call(ActionImageSearch, ImageSearchPayload{Query: strings.TrimSpace(query), Entities: list, Limit: limit}, &out)
	return out, err
}

// ViewImage loads 1..6 vetted editorial photographs (corpus img-... ids or
// commons:File:... titles returned by SearchImages or EntityVisual) into this
// desk's image store and queues labelled image blocks into the next turn so
// the model can visually judge relevance, framing, and quality before calling
// SelectStoryImage, placing inline Figure blocks, or calling RefuseStoryImage.
func (s *ChoirScope) ViewImage(candidateIDs ...string) (JSON, error) {
	seen := make(map[string]bool, len(candidateIDs))
	ids := make([]string, 0, len(candidateIDs))
	for _, raw := range candidateIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	var out JSON
	err := s.call(ActionViewImage, ViewImagePayload{CandidateIDs: ids}, &out)
	return out, err
}

// ForecastImage records a precommitment editorial image forecast
// (choir.image_forecast) before or after ViewImage. spec is a map matching
// {stage, section, entities, candidate_ids, expected_fit,
// expected_multi_photo, predicted_action, rationale, idempotency_key}. The
// host binds owner_id, computer_id, doc_id, and desk.
func (s *ChoirScope) ForecastImage(spec map[string]any) (JSON, error) {
	var payload ForecastImagePayload
	if len(spec) == 0 {
		return nil, fmt.Errorf("choir: ForecastImage: spec is required")
	}
	if _, ok := spec["expected_fit"]; !ok {
		return nil, fmt.Errorf("choir: ForecastImage: expected_fit is required")
	}
	raw, err := jsonCellArg(spec)
	if err != nil {
		return nil, fmt.Errorf("choir: ForecastImage: spec: %w", err)
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&payload); err != nil {
		return nil, fmt.Errorf("choir: ForecastImage: spec must be {stage, section, entities, candidate_ids, expected_fit, expected_multi_photo, predicted_action, rationale, idempotency_key}: %w", err)
	}
	var out JSON
	err = s.call(ActionForecastImage, payload, &out)
	return out, err
}

// ImagePriors reads aggregate desk/section calibration priors (settled_count,
// open_count, hit_rate, mean_brier, multi_photo_rate) from recent
// choir.image_forecast rows. desk ("research" or "texture") and section may be
// empty; limit 0 uses the host default (200, max 1000).
func (s *ChoirScope) ImagePriors(desk string, section string, limit int) (JSON, error) {
	var out JSON
	err := s.call(ActionImagePriors, ImagePriorsPayload{
		Desk: strings.TrimSpace(desk), Section: strings.TrimSpace(section), Limit: limit,
	}, &out)
	return out, err
}

// SelectStoryImage attaches one vetted image to this story's latest published
// version as its hero. candidateID is a candidate_id from SearchImages (a
// corpus img-... id or commons:File:...). altText is the reader-facing alt
// text, caption the credit line/caption, and label "File photo" for an
// archival photograph (empty also means "File photo"). Returns JSON with the
// selected image_url, alt_text, label and provenance.
func (s *ChoirScope) SelectStoryImage(candidateID string, altText string, caption string, label string) (JSON, error) {
	var out JSON
	err := s.call(ActionSelectStoryImage, SelectStoryImagePayload{
		CandidateID: strings.TrimSpace(candidateID), AltText: strings.TrimSpace(altText),
		Caption: strings.TrimSpace(caption), Label: strings.TrimSpace(label),
	}, &out)
	return out, err
}

// RefuseStoryImage records Texture's explicit "no image" for this story's
// latest published version: no automatic fallback hero is served, and the
// refusal carries to later versions. reason says why no candidate honestly
// fits. Returns JSON confirming the refusal.
func (s *ChoirScope) RefuseStoryImage(reason string) (JSON, error) {
	var out JSON
	err := s.call(ActionRefuseStoryImage, RefuseStoryImagePayload{Reason: strings.TrimSpace(reason)}, &out)
	return out, err
}

func init() {
	choirFunctionDocs["SearchImages"] = FunctionDoc{Args: []string{"query", "entities", "limit"}, Summary: "Searches vetted non-AI corpus and Wikimedia Commons (CC0/CC BY/CC BY-SA) for editorial photos; entities is comma-separated, limit 0->6 (max 12). Returns JSON with candidate_id for ViewImage / SelectStoryImage.", Example: "r, err := choir.SearchImages(\"harbor solar array\", \"Harbor Authority\", 6)"}
	choirFunctionDocs["ViewImage"] = FunctionDoc{Args: []string{"candidateIDs"}, Summary: "Queues 1..6 vetted non-AI images (corpus img-... or commons:File:...) as labelled image blocks in your next turn so you can visually judge relevance, framing, and whether 2+ photos fit before choosing hero or Figure blocks.", Example: "r, err := choir.ViewImage(\"img-0123...\", \"commons:File:Harbor.jpg\")"}
	choirFunctionDocs["ForecastImage"] = FunctionDoc{Args: []string{"spec"}, Summary: "Records a precommitment editorial image forecast ({stage: \"pre_view\"|\"post_view\", section, entities, candidate_ids, expected_fit: 0..1, expected_multi_photo: 0..1, predicted_action: \"select\"|\"refuse\"|\"multi_figure\", rationale, idempotency_key}). Host binds owner, computer, doc, and desk.", Example: "r, err := choir.ForecastImage(map[string]any{\"stage\": \"pre_view\", \"section\": \"energy\", \"expected_fit\": 0.7, \"expected_multi_photo\": 0.3, \"predicted_action\": \"select\"})"}
	choirFunctionDocs["ImagePriors"] = FunctionDoc{Args: []string{"desk", "section", "limit"}, Summary: "Reads aggregate desk/section image calibration priors (settled_count, open_count, hit_rate, mean_brier, multi_photo_rate) from recent choir.image_forecast rows; limit 0 uses 200 (max 1000).", Example: "r, err := choir.ImagePriors(\"research\", \"energy\", 50)"}
	choirFunctionDocs["SelectStoryImage"] = FunctionDoc{Args: []string{"candidateID", "altText", "caption", "label"}, Summary: "Attaches a vetted SearchImages candidate_id (img-... or commons:File:...) as this story's hero with honest altText, caption and label (\"File photo\" when archival); saved pending if not yet published.", Example: "r, err := choir.SelectStoryImage(\"commons:File:Harbor.jpg\", \"Harbor solar array\", \"\", \"File photo\")"}
	choirFunctionDocs["RefuseStoryImage"] = FunctionDoc{Args: []string{"reason"}, Summary: "Records explicit \"no image\" for this story (suppressing fallback hero across publishes) with a brief reason.", Example: "r, err := choir.RefuseStoryImage(\"no candidate honestly fits\")"}
}
