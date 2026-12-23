package platform

// Wikidata P18 editorial fallback: when Wikimedia Commons CirrusSearch is busy
// (or returns fewer than a few vetted candidates), the same editorial search
// asks Wikidata wbsearchentities for the subject's items, reads their P18
// image statements in one wbgetentities call, and validates every named
// Commons file through the exact same wikimedia.fileInfo +
// acceptWikimediaCandidateChecked gates the keyword search uses. Every
// candidate still carries a normal commons:File:... id that
// SelectPublicationImage revalidates. Wikidata does not use CirrusSearch, so
// this path keeps editorial image search alive while Commons search sheds load.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

const (
	// Bounds on what one editorial request can ask Wikidata and read from
	// Commons: the query plus two subject entities, top five item matches per
	// phrase, and at most eight P18 file reads per fallback.
	wikidataEditorialMaxPhrases  = 3
	wikidataEditorialSearchLimit = 5
	wikidataEditorialMaxEntities = 5
	wikidataEditorialMaxFiles    = 8
)

type wikidataEditorialHit struct {
	QID   string
	Label string
}

func wikidataEditorialPhrases(query string, entities []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(raw string) {
		phrase := clipEditorialRunes(strings.Join(strings.Fields(raw), " "), 160)
		key := strings.ToLower(phrase)
		if phrase == "" || seen[key] || len(out) >= wikidataEditorialMaxPhrases {
			return
		}
		seen[key] = true
		out = append(out, phrase)
	}
	add(query)
	for _, e := range entities {
		add(e)
	}
	return out
}

// searchWikidataEntities returns the top item matches for one search phrase.
func (c *wikimediaClient) searchWikidataEntities(ctx context.Context, wikidataBase, phrase string, limit int) ([]wikidataEditorialHit, error) {
	q := url.Values{}
	q.Set("action", "wbsearchentities")
	q.Set("search", phrase)
	q.Set("language", "en")
	q.Set("uselang", "en")
	q.Set("type", "item")
	q.Set("limit", strconv.Itoa(limit))
	body, err := c.wikidataGet(ctx, wikidataBase, q)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Search []struct {
			ID    string `json:"id"`
			Label string `json:"label"`
		} `json:"search"`
		Error *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("wikidata search response: %w", err)
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("wikidata refused: %s", resp.Error.Code)
	}
	hits := make([]wikidataEditorialHit, 0, len(resp.Search))
	for _, hit := range resp.Search {
		qid, ok := NormalizeWikidataID(hit.ID)
		if !ok {
			continue
		}
		hits = append(hits, wikidataEditorialHit{QID: qid, Label: hit.Label})
	}
	return hits, nil
}

// wikidataEditorialP18 reads every qid's P18 image file names in one
// wbgetentities call, preferred rank first and deprecated or empty statements
// dropped. It returns file names keyed by qid in the order qids were given.
func (c *wikimediaClient) wikidataEditorialP18(ctx context.Context, wikidataBase string, qids []string) (map[string][]string, error) {
	out := map[string][]string{}
	if len(qids) == 0 {
		return out, nil
	}
	q := url.Values{}
	q.Set("action", "wbgetentities")
	q.Set("ids", strings.Join(qids, "|"))
	q.Set("props", "claims")
	body, err := c.wikidataGet(ctx, wikidataBase, q)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Entities map[string]struct {
			Claims map[string][]struct {
				Rank     string `json:"rank"`
				Mainsnak struct {
					Snaktype  string `json:"snaktype"`
					Datavalue struct {
						Value json.RawMessage `json:"value"`
					} `json:"datavalue"`
				} `json:"mainsnak"`
			} `json:"claims"`
		} `json:"entities"`
		Error *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("wikidata response: %w", err)
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("wikidata refused: %s", resp.Error.Code)
	}
	for _, qid := range qids {
		entity := resp.Entities[qid]
		type ranked struct {
			name string
			pref int
		}
		var files []ranked
		for _, st := range entity.Claims["P18"] {
			if st.Rank == "deprecated" || st.Mainsnak.Snaktype != "value" {
				continue
			}
			var name string
			if json.Unmarshal(st.Mainsnak.Datavalue.Value, &name) != nil || !validCommonsFileName(name) {
				continue
			}
			pref := 1
			if st.Rank == "preferred" {
				pref = 0
			}
			files = append(files, ranked{name: name, pref: pref})
		}
		sort.SliceStable(files, func(i, j int) bool { return files[i].pref < files[j].pref })
		for _, f := range files {
			out[qid] = append(out[qid], f.name)
		}
	}
	return out, nil
}

func (c *wikimediaClient) wikidataEditorialHits(ctx context.Context, wikidataBase string, phrases []string) ([]wikidataEditorialHit, error) {
	var hits []wikidataEditorialHit
	seen := map[string]bool{}
	for _, phrase := range phrases {
		list, err := c.searchWikidataEntities(ctx, wikidataBase, phrase, wikidataEditorialSearchLimit)
		if err != nil {
			return hits, err
		}
		for _, hit := range list {
			if seen[hit.QID] {
				continue
			}
			seen[hit.QID] = true
			hits = append(hits, hit)
			if len(hits) >= wikidataEditorialMaxEntities {
				return hits, nil
			}
		}
	}
	return hits, nil
}

// wikimediaFileTitleKey normalizes a Commons File: title for deduplication
// across the keyword search (spaces) and Wikidata statements (underscores).
func wikimediaFileTitleKey(title string) string {
	t := strings.Join(strings.Fields(strings.ReplaceAll(strings.TrimSpace(title), "_", " ")), " ")
	lower := strings.ToLower(t)
	if strings.HasPrefix(lower, "file:") {
		t = t[len("file:"):]
	} else if strings.HasPrefix(lower, "commons:file:") {
		t = t[len("commons:file:"):]
	}
	return strings.ToLower(strings.Join(strings.Fields(t), " "))
}

// searchWikidataEditorialImages queries Wikidata for the subject's items and
// validates each P18 Commons file through fileInfo + the strict candidate
// gates. existing are the Commons candidates already found; their File:
// titles are deduplicated against. Returned hits have a normal
// commons:File:... candidate id and Source "commons".
func (s *Service) searchWikidataEditorialImages(ctx context.Context, query string, entities, terms []string, limit int, existing []ImageSearchCandidate) ([]ImageSearchCandidate, int, error) {
	if s.wikimedia == nil || len(terms) == 0 || limit <= 0 {
		return nil, 0, nil
	}
	phrases := wikidataEditorialPhrases(query, entities)
	if len(phrases) == 0 {
		return nil, 0, nil
	}
	wikidataBase := s.wikidataBaseURL()
	hits, err := s.wikimedia.wikidataEditorialHits(ctx, wikidataBase, phrases)
	if err != nil || len(hits) == 0 {
		return nil, 0, err
	}
	qids := make([]string, 0, len(hits))
	for _, hit := range hits {
		qids = append(qids, hit.QID)
	}
	p18, err := s.wikimedia.wikidataEditorialP18(ctx, wikidataBase, qids)
	if err != nil {
		return nil, 0, err
	}
	seen := map[string]bool{}
	for _, c := range existing {
		title := c.CommonsTitle
		if title == "" && strings.HasPrefix(c.CandidateID, "commons:") {
			title = strings.TrimPrefix(c.CandidateID, "commons:")
		}
		if key := wikimediaFileTitleKey(title); key != "" {
			seen[key] = true
		}
	}
	queried := map[string]bool{}
	var out []ImageSearchCandidate
	rejectedRights := 0
	filesRead := 0
	for _, qid := range qids {
		for _, name := range p18[qid] {
			if len(out) >= limit || filesRead >= wikidataEditorialMaxFiles {
				return out, rejectedRights, nil
			}
			key := wikimediaFileTitleKey(name)
			if key == "" || seen[key] || queried[key] {
				continue
			}
			queried[key] = true
			filesRead++
			page, err := s.wikimedia.fileInfo(ctx, "File:"+name)
			if err != nil {
				if errors.Is(err, errWikimediaNoMatch) {
					continue
				}
				return out, rejectedRights, err
			}
			if len(page.ImageInfo) == 0 {
				continue
			}
			cand, reason, ok := acceptWikimediaCandidateChecked(page.Title, page.ImageInfo[0], terms, false, page.categoryTitles()...)
			if !ok {
				if reason == "rights" {
					rejectedRights++
				}
				continue
			}
			candidate := s.commonsSearchCandidate(ctx, page, cand)
			if wikimediaFileTitleKey(candidate.CommonsTitle) == "" {
				continue
			}
			seen[wikimediaFileTitleKey(candidate.CommonsTitle)] = true
			out = append(out, candidate)
		}
	}
	return out, rejectedRights, nil
}
