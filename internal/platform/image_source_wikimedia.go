package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/yusefmosiah/go-choir/internal/imagecorpus"
	"github.com/yusefmosiah/go-choir/internal/provider"
)

// Rights-permitted real images come from Wikimedia Commons before any AI
// generation. A candidate is accepted only when its machine-readable license is
// CC0 / public domain, CC BY or CC BY-SA; everything else (fair use, NC, ND,
// GFDL-only, unknown or missing license) is refused. The Commons Action API
// reference: https://www.mediawiki.org/wiki/API:Imageinfo.
const (
	wikimediaAPIBase       = "https://commons.wikimedia.org/w/api.php"
	wikimediaUserAgent     = "ChoirAutopaperImageSourcing/1.0 (https://choir.news; rights-permitted editorial images) go-http-client"
	wikimediaTimeout       = 30 * time.Second
	wikimediaMaxBodyBytes  = 10 << 20
	wikimediaSearchLimit   = 8
	wikimediaThumbWidth    = 1280
	wikimediaMaxDownloads  = 3
	wikimediaMinWidth      = 600
	wikimediaMinHeight     = 360
	wikimediaMinAspect     = 0.5
	wikimediaMaxAspect     = 2.5
	wikimediaMaxQueryTerms = 8

	// The CirrusSearch query stays lean: four high-signal terms, and a short
	// retry of two terms without the filetype:bitmap filter after a busy
	// refusal or an empty multi-term answer. acceptWikimediaCandidate still
	// enforces JPEG/PNG and every rights/size gate.
	wikimediaSearchQueryTerms    = 4
	wikimediaFallbackQueryTerms  = 2
	wikimediaSearchMinRetryTerms = 3
)

var (
	errWikimediaNoMatch    = errors.New("no rights-permitted Wikimedia Commons image")
	errWikimediaSearchBusy = errors.New("wikimedia search too busy")
)

type wikimediaClient struct {
	baseURL string
	http    *http.Client

	// Learned pacing: after a provider refusal (HTTP 429/503) the client makes
	// no request until the provider's Retry-After (or, when it names none, a
	// backoff that doubles per consecutive refusal) has passed. The observation
	// is the provider's own refusal; there is no call quota
	// (docs/definitions/choir-learned-pacer-2026-12-09.md).
	pace struct {
		sync.Mutex
		until         time.Time
		backoff       time.Duration
		searchUntil   time.Time
		searchBackoff time.Duration
	}
}

const (
	wikimediaInitialBackoff = 30 * time.Second
	wikimediaMaxBackoff     = 15 * time.Minute

	// CirrusSearch's cirrussearch-too-busy-error is a transient load shed, not
	// an HTTP 429/503 refusal. After both the lean query and its short retry
	// are refused, the search backs off briefly (doubling per consecutive
	// refusal without a successful search) so Commons is not hammered, while
	// Commons fileInfo and Wikidata remain usable for the P18 fallback.
	wikimediaSearchBusyInitialBackoff = 15 * time.Second
	wikimediaSearchBusyMaxBackoff     = 5 * time.Minute
)

// errWikimediaBackoff marks a request refused locally, or by the provider,
// because the provider asked clients to wait. Callers release their claim and
// retry later; they never record it as "no image".
var errWikimediaBackoff = errors.New("wikimedia asked clients to back off")

// backoffLeft is how long the client must still wait, zero when it may call.
func (c *wikimediaClient) backoffLeft() time.Duration {
	c.pace.Lock()
	defer c.pace.Unlock()
	until := c.pace.until
	if c.pace.searchUntil.After(until) {
		until = c.pace.searchUntil
	}
	if left := time.Until(until); left > 0 {
		return left
	}
	return 0
}

// httpBackoffLeft is the provider's HTTP 429/503 wait only. CirrusSearch busy
// pacing gates new searches, never Commons fileInfo or Wikidata reads.
func (c *wikimediaClient) httpBackoffLeft() time.Duration {
	c.pace.Lock()
	defer c.pace.Unlock()
	if left := time.Until(c.pace.until); left > 0 {
		return left
	}
	return 0
}

// searchBusyLeft is the learned wait after repeated cirrussearch-too-busy
// refusals.
func (c *wikimediaClient) searchBusyLeft() time.Duration {
	c.pace.Lock()
	defer c.pace.Unlock()
	if left := time.Until(c.pace.searchUntil); left > 0 {
		return left
	}
	return 0
}

// noteRefusal records a provider refusal and the wait it asks for.
func (c *wikimediaClient) noteRefusal(retryAfter string) {
	c.pace.Lock()
	defer c.pace.Unlock()
	wait := time.Duration(0)
	if secs, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && secs > 0 {
		wait = time.Duration(secs) * time.Second
	} else if at, err := http.ParseTime(retryAfter); err == nil {
		wait = time.Until(at)
	}
	if c.pace.backoff == 0 {
		c.pace.backoff = wikimediaInitialBackoff
	} else {
		c.pace.backoff = min(c.pace.backoff*2, wikimediaMaxBackoff)
	}
	if wait <= 0 {
		wait = c.pace.backoff
	}
	wait = min(wait, wikimediaMaxBackoff)
	if until := time.Now().Add(wait); until.After(c.pace.until) {
		c.pace.until = until
	}
}

func (c *wikimediaClient) noteSuccess() {
	c.pace.Lock()
	c.pace.backoff = 0
	c.pace.Unlock()
}

// noteSearchSuccess clears the learned CirrusSearch busy backoff after a
// search request succeeded.
func (c *wikimediaClient) noteSearchSuccess() {
	c.pace.Lock()
	c.pace.searchBackoff = 0
	c.pace.searchUntil = time.Time{}
	c.pace.Unlock()
}

// noteSearchBusy records a consecutively refused search after both the lean
// query and its short retry answered cirrussearch-too-busy-error.
func (c *wikimediaClient) noteSearchBusy() {
	c.pace.Lock()
	defer c.pace.Unlock()
	if c.pace.searchBackoff == 0 {
		c.pace.searchBackoff = wikimediaSearchBusyInitialBackoff
	} else {
		c.pace.searchBackoff = min(c.pace.searchBackoff*2, wikimediaSearchBusyMaxBackoff)
	}
	if until := time.Now().Add(c.pace.searchBackoff); until.After(c.pace.searchUntil) {
		c.pace.searchUntil = until
	}
}

// newWikimediaClient is the production client. Tests inject a client whose
// baseURL points at an httptest.Server (or one that always fails offline).
func newWikimediaClient() *wikimediaClient {
	return newWikimediaClientFor(wikimediaAPIBase, nil)
}

func newWikimediaClientFor(baseURL string, transport http.RoundTripper) *wikimediaClient {
	c := &wikimediaClient{baseURL: baseURL}
	c.http = &http.Client{Timeout: wikimediaTimeout, Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 || !c.allowedHost(req.URL) {
				return http.ErrUseLastResponse
			}
			return nil
		}}
	return c
}

// allowedHost keeps downloads on Wikimedia (or on the injected test server).
func (c *wikimediaClient) allowedHost(u *url.URL) bool {
	if u == nil || u.User != nil || u.Hostname() == "" {
		return false
	}
	if base, err := url.Parse(c.baseURL); err == nil && u.Scheme == base.Scheme && u.Host == base.Host {
		return true
	}
	host := strings.ToLower(u.Hostname())
	return u.Scheme == "https" && (host == "wikimedia.org" || strings.HasSuffix(host, ".wikimedia.org"))
}

type wikimediaImage struct {
	Data        []byte
	Rights      imagecorpus.Rights
	Title       string
	Description string
	Alt         string
}

type wikimediaResponse struct {
	Query struct {
		Pages []wikimediaPage `json:"pages"`
	} `json:"query"`
	Error *struct {
		Code string `json:"code"`
		Info string `json:"info"`
	} `json:"error"`
}

type wikimediaPage struct {
	Title      string              `json:"title"`
	Index      int                 `json:"index"`
	ImageInfo  []wikimediaInfo     `json:"imageinfo"`
	Categories []wikimediaCategory `json:"categories,omitempty"`
}

type wikimediaCategory struct {
	Title string `json:"title"`
}

func (p wikimediaPage) categoryTitles() []string {
	out := make([]string, 0, len(p.Categories))
	for _, c := range p.Categories {
		if title := strings.TrimSpace(c.Title); title != "" {
			out = append(out, title)
		}
	}
	return out
}

type wikimediaInfo struct {
	URL            string `json:"url"`
	ThumbURL       string `json:"thumburl"`
	ThumbMIME      string `json:"thumbmime"`
	ThumbWidth     int    `json:"thumbwidth"`
	ThumbHeight    int    `json:"thumbheight"`
	Width          int    `json:"width"`
	Height         int    `json:"height"`
	Size           int    `json:"size"`
	MIME           string `json:"mime"`
	DescriptionURL string `json:"descriptionurl"`
	ExtMetadata    map[string]struct {
		Value any `json:"value"`
	} `json:"extmetadata"`
}

func (i wikimediaInfo) meta(key string) string {
	v, ok := i.ExtMetadata[key]
	if !ok {
		return ""
	}
	switch s := v.Value.(type) {
	case string:
		return s
	case nil:
		return ""
	default:
		return fmt.Sprint(s)
	}
}

// find returns the best rights-permitted real image for the subject, or
// errWikimediaNoMatch.
func (c *wikimediaClient) find(ctx context.Context, subject ImageSubject) (*wikimediaImage, error) {
	if c == nil {
		return nil, errWikimediaNoMatch
	}
	terms := wikimediaQueryTerms(subject)
	if len(terms) == 0 {
		return nil, errWikimediaNoMatch
	}
	pages, err := c.search(ctx, terms)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(pages, func(a, b int) bool { return pages[a].Index < pages[b].Index })
	downloads := 0
	for _, page := range pages {
		if len(page.ImageInfo) == 0 {
			continue
		}
		info := page.ImageInfo[0]
		cand, ok := acceptWikimediaCandidate(page.Title, info, terms, page.categoryTitles()...)
		if !ok {
			continue
		}
		if downloads >= wikimediaMaxDownloads {
			break
		}
		downloads++
		data, err := c.download(ctx, cand.downloadURL)
		if err != nil {
			continue
		}
		if mime := provider.SniffImageType(data); mime != "image/jpeg" && mime != "image/png" {
			continue
		}
		return &wikimediaImage{Data: data, Rights: cand.rights, Title: cand.title, Description: cand.description, Alt: cand.alt}, nil
	}
	return nil, errWikimediaNoMatch
}

// wikimediaSearchOutcome is one search call's answer plus what happened on the
// way: whether CirrusSearch refused as busy and whether the short query retry
// ran.
type wikimediaSearchOutcome struct {
	pages         []wikimediaPage
	cirrusBusy    bool
	queryFallback bool
}

func (c *wikimediaClient) search(ctx context.Context, terms []string) ([]wikimediaPage, error) {
	out, err := c.searchOutcome(ctx, terms)
	return out.pages, err
}

// searchOutcome runs a lean Commons query. On cirrussearch-too-busy-error (or
// zero pages from a multi-term query) it retries once with the top two terms
// and no filetype:bitmap filter; acceptWikimediaCandidate still enforces
// JPEG/PNG and every rights and size gate. Only when both queries are refused
// as busy does it apply the learned search backoff.
func (c *wikimediaClient) searchOutcome(ctx context.Context, terms []string) (wikimediaSearchOutcome, error) {
	var out wikimediaSearchOutcome
	if c == nil {
		return out, errWikimediaNoMatch
	}
	focused := wikimediaFocusTerms(terms, wikimediaSearchQueryTerms)
	if len(focused) == 0 {
		return out, nil
	}
	if left := c.searchBusyLeft(); left > 0 {
		out.cirrusBusy = true
		return out, fmt.Errorf("%w: search backed off for %s", errWikimediaSearchBusy, left.Round(time.Second))
	}
	retryShort := func(firstBusy bool) (wikimediaSearchOutcome, error) {
		out.queryFallback = true
		short := wikimediaFocusTerms(focused, wikimediaFallbackQueryTerms)
		retry, retryErr := c.searchRaw(ctx, short, false)
		if retryErr == nil {
			out.pages = retry
			return out, nil
		}
		if errors.Is(retryErr, errWikimediaSearchBusy) {
			out.cirrusBusy = true
			if !firstBusy {
				// First query succeeded with 0 pages; a busy speculative retry
				// is simply no match and must not start the global search backoff.
				return out, nil
			}
			c.noteSearchBusy()
		}
		return out, retryErr
	}
	pages, err := c.searchRaw(ctx, focused, true)
	if err != nil {
		if errors.Is(err, errWikimediaSearchBusy) {
			out.cirrusBusy = true
			return retryShort(true)
		}
		return out, err
	}
	if len(pages) == 0 && len(focused) >= wikimediaSearchMinRetryTerms {
		return retryShort(false)
	}
	out.pages = pages
	return out, nil
}

// wikimediaFocusTerms keeps the first max distinct usable terms so a query
// stays light for CirrusSearch. wikimediaQueryTerms still builds the full
// relevance list separately.
func wikimediaFocusTerms(terms []string, max int) []string {
	if max <= 0 || len(terms) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(terms), max))
	seen := map[string]bool{}
	for _, raw := range terms {
		term := strings.TrimSpace(raw)
		key := strings.ToLower(term)
		if term == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, term)
		if len(out) >= max {
			break
		}
	}
	return out
}

func (c *wikimediaClient) searchRaw(ctx context.Context, terms []string, filetype bool) ([]wikimediaPage, error) {
	if len(terms) == 0 {
		return nil, nil
	}
	q := url.Values{}
	q.Set("action", "query")
	q.Set("format", "json")
	q.Set("formatversion", "2")
	q.Set("generator", "search")
	q.Set("gsrnamespace", "6")
	q.Set("gsrlimit", strconv.Itoa(wikimediaSearchLimit))
	gsrsearch := strings.Join(terms, " ")
	if filetype {
		gsrsearch = "filetype:bitmap " + gsrsearch
	}
	q.Set("gsrsearch", gsrsearch)
	q.Set("prop", "imageinfo")
	q.Set("iiprop", "url|size|mime|extmetadata")
	q.Set("iiurlwidth", strconv.Itoa(wikimediaThumbWidth))
	endpoint := c.baseURL + "?" + q.Encode()
	body, err := c.get(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	pages, err := decodeWikimediaPages(body)
	if err != nil {
		return nil, err
	}
	c.noteSuccess()
	c.noteSearchSuccess()
	return pages, nil
}

// fileInfo reads one Commons file's imageinfo by title. Editorial selection
// revalidates a candidate through this read before ingesting, so a license
// change or withdrawal after a search is refused, never trusted from the
// earlier answer.
func (c *wikimediaClient) fileInfo(ctx context.Context, title string) (wikimediaPage, error) {
	if c == nil {
		return wikimediaPage{}, errWikimediaNoMatch
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return wikimediaPage{}, errors.New("wikimedia file title is required")
	}
	if !strings.HasPrefix(title, "File:") {
		title = "File:" + title
	}
	q := url.Values{}
	q.Set("action", "query")
	q.Set("format", "json")
	q.Set("formatversion", "2")
	q.Set("titles", title)
	q.Set("prop", "imageinfo")
	q.Set("iiprop", "url|size|mime|extmetadata")
	q.Set("iiurlwidth", strconv.Itoa(wikimediaThumbWidth))
	body, err := c.get(ctx, c.baseURL+"?"+q.Encode())
	if err != nil {
		return wikimediaPage{}, err
	}
	pages, err := decodeWikimediaPages(body)
	if err != nil {
		return wikimediaPage{}, err
	}
	c.noteSuccess()
	for _, page := range pages {
		if page.Title == "" || len(page.ImageInfo) == 0 {
			continue
		}
		return page, nil
	}
	return wikimediaPage{}, errWikimediaNoMatch
}

// wikimediaSearchBusyCode matches the MediaWiki API error codes a busy search
// backend returns: CirrusSearch's own load shed, a search error and maxlag.
func wikimediaSearchBusyCode(code string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "cirrussearch-too-busy-error", "search-error", "maxlag", "maxlag-error":
		return true
	}
	return false
}

func decodeWikimediaPages(body []byte) ([]wikimediaPage, error) {
	var resp wikimediaResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("wikimedia search response: %w", err)
	}
	if resp.Error != nil {
		if wikimediaSearchBusyCode(resp.Error.Code) {
			return nil, fmt.Errorf("wikimedia search refused: %s: %w", resp.Error.Code, errWikimediaSearchBusy)
		}
		return nil, fmt.Errorf("wikimedia search refused: %s", resp.Error.Code)
	}
	return resp.Query.Pages, nil
}

func (c *wikimediaClient) download(ctx context.Context, address string) ([]byte, error) {
	u, err := url.Parse(address)
	if err != nil || !c.allowedHost(u) {
		return nil, errors.New("wikimedia image URL is not on an allowed host")
	}
	data, err := c.get(ctx, address)
	if err != nil {
		return nil, err
	}
	c.noteSuccess()
	return data, nil
}

func (c *wikimediaClient) get(ctx context.Context, address string) ([]byte, error) {
	if left := c.httpBackoffLeft(); left > 0 {
		return nil, fmt.Errorf("%w: wait %s", errWikimediaBackoff, left.Round(time.Second))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", wikimediaUserAgent)
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := c.http.Do(req)
	if err != nil {
		// Unwrap *url.Error so query strings (gsrsearch=<title>) never reach logs.
		var ue *url.Error
		if errors.As(err, &ue) && ue.Err != nil {
			return nil, fmt.Errorf("wikimedia request failed: %w", ue.Err)
		}
		return nil, errors.New("wikimedia request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		c.noteRefusal(resp.Header.Get("Retry-After"))
		return nil, fmt.Errorf("%w: HTTP %d", errWikimediaBackoff, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("wikimedia returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, wikimediaMaxBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > wikimediaMaxBodyBytes {
		return nil, errors.New("wikimedia response exceeds the byte limit")
	}
	return data, nil
}

type wikimediaCandidate struct {
	rights      imagecorpus.Rights
	downloadURL string
	title       string
	description string
	alt         string
}

// acceptWikimediaCandidate applies every filter: raster type, size, aspect,
// open license, relevance and complete attribution.
func acceptWikimediaCandidate(pageTitle string, info wikimediaInfo, terms []string, categories ...string) (wikimediaCandidate, bool) {
	cand, _, ok := acceptWikimediaCandidateChecked(pageTitle, info, terms, false, categories...)
	return cand, ok
}

// acceptWikimediaCandidateOpts is acceptWikimediaCandidate with one relaxation
// for a file a Wikidata statement names for the subject (P18 image, P154 logo,
// P242 map; image_source_entity.go): the statement, not keyword overlap, ties
// the file to the subject, so relevance is not required, and a vector original
// (SVG) is taken through the PNG rendition Commons serves. The license,
// attribution, NonFree and Restrictions checks are identical and never relaxed.
func acceptWikimediaCandidateOpts(pageTitle string, info wikimediaInfo, terms []string, linked bool, categories ...string) (wikimediaCandidate, bool) {
	cand, _, ok := acceptWikimediaCandidateChecked(pageTitle, info, terms, linked, categories...)
	return cand, ok
}

// acceptWikimediaCandidateChecked is acceptWikimediaCandidateOpts with the
// rejection class ("raster", "dimensions", "rights", "relevance" or
// "download") so an editorial search can count rights refusals apart from
// unrelated or undersized files.
func acceptWikimediaCandidateChecked(pageTitle string, info wikimediaInfo, terms []string, linked bool, categories ...string) (wikimediaCandidate, string, bool) {
	var cand wikimediaCandidate
	width, height := info.Width, info.Height
	switch info.MIME {
	// WebP is not decodable by the corpus store's image decoders.
	case "image/jpeg", "image/png":
	case "image/svg+xml":
		if !linked || info.ThumbMIME != "image/png" || info.ThumbURL == "" {
			return cand, "raster", false
		}
		width, height = info.ThumbWidth, info.ThumbHeight
	default:
		return cand, "raster", false
	}
	if width < wikimediaMinWidth || height < wikimediaMinHeight {
		return cand, "dimensions", false
	}
	aspect := float64(width) / float64(height)
	if aspect < wikimediaMinAspect || aspect > wikimediaMaxAspect {
		return cand, "dimensions", false
	}
	// A Commons file marked as AI-generated is never a real photograph: refuse
	// it on both search and revalidation and count it with the rights refusals.
	if wikimediaAIGenerated(pageTitle, info, categories...) {
		return cand, "rights", false
	}
	if wikimediaIsNonFree(info.meta("NonFree")) || strings.TrimSpace(info.meta("Restrictions")) != "" {
		return cand, "rights", false
	}
	kind, licenseName, licenseURL, ok := wikimediaRights(info)
	if !ok {
		return cand, "rights", false
	}
	creator := wikimediaPlain(info.meta("Artist"))
	if wikimediaUnknownCreator(creator) {
		creator = ""
	}
	if kind != "cc0" && creator == "" {
		return cand, "rights", false
	}
	sourceURL := strings.TrimSpace(info.DescriptionURL)
	if u, err := url.Parse(sourceURL); err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return cand, "rights", false
	}
	description := wikimediaPlain(info.meta("ImageDescription"))
	fileTitle := strings.TrimSpace(strings.TrimPrefix(pageTitle, "File:"))
	if !linked && !wikimediaRelevant(terms, fileTitle+" "+description+" "+wikimediaPlain(info.meta("Categories"))) {
		return cand, "relevance", false
	}
	// Prefer the 1280px rendition; the original only when it is small enough.
	download := info.ThumbURL
	if download == "" {
		download = info.URL
		if info.Size > wikimediaMaxBodyBytes {
			return cand, "download", false
		}
	}
	if download == "" {
		return cand, "download", false
	}
	attribution := "Wikimedia Commons / " + licenseName
	if creator != "" {
		attribution = creator + " / Wikimedia Commons / " + licenseName
	}
	alt := description
	if alt == "" {
		alt = fileTitle
		if dot := strings.LastIndex(alt, "."); dot > 0 {
			alt = alt[:dot]
		}
		alt = strings.NewReplacer("_", " ").Replace(alt)
	}
	if r := []rune(alt); len(r) > 200 {
		alt = string(r[:200])
	}
	cand = wikimediaCandidate{
		rights: imagecorpus.Rights{Kind: kind, Attribution: attribution, License: licenseName,
			LicenseURL: licenseURL, SourceURL: sourceURL, Creator: creator},
		downloadURL: download, title: fileTitle, description: description, alt: alt,
	}
	return cand, "", true
}

// wikimediaAIPhrases are normalized marker phrases that identify an
// AI-generated or synthetic Commons file (license tags such as PD-AI,
// generator names and AI-generation categories/descriptions).
var wikimediaAIPhrases = func() []string {
	raw := []string{
		"ai generated", "ai created", "ai made",
		"generated by ai", "generated with ai", "generated using ai",
		"created by ai", "created with ai", "created using ai",
		"made by ai", "made with ai",
		"generated by artificial intelligence", "generated with artificial intelligence",
		"generated using artificial intelligence", "created by artificial intelligence",
		"artificial intelligence generated", "artificial intelligence image", "artificial intelligence art",
		"generative ai", "generative artificial intelligence",
		"pd ai", "midjourney", "dall e", "dalle", "stable diffusion", "stability ai",
		"adobe firefly", "firefly ai", "flux ai", "flux 1", "black forest labs",
		"synthetic image", "synthetic photo", "synthetic photograph", "synthetic portrait",
		"synthetic artwork", "synthetic illustration", "synthetic media",
		"ai art", "ai artwork", "ai image", "ai illustration", "ai photo", "ai photograph",
		"text to image", "txt2img", "img2img",
	}
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		if q := wikimediaNormalizeWords(p); q != "" {
			out = append(out, q)
		}
	}
	return out
}()

// wikimediaNormalizeWords lowercases and turns every non-letter/non-digit rune
// into one space, so marker phrases match whole words only ("ai art" never
// matches "Mumbai art").
func wikimediaNormalizeWords(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
			continue
		}
		if !space && b.Len() > 0 {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

// wikimediaAIGenerated reports whether a Commons file (title, metadata values
// or MediaWiki categories) carries an AI-generation marker.
func wikimediaAIGenerated(pageTitle string, info wikimediaInfo, categories ...string) bool {
	var b strings.Builder
	b.WriteString(pageTitle)
	b.WriteByte(' ')
	for _, c := range categories {
		b.WriteString(c)
		b.WriteByte(' ')
	}
	for _, entry := range info.ExtMetadata {
		if entry.Value == nil {
			continue
		}
		b.WriteString(wikimediaPlain(fmt.Sprint(entry.Value)))
		b.WriteByte(' ')
	}
	norm := wikimediaNormalizeWords(b.String())
	if norm == "" {
		return false
	}
	padded := " " + norm + " "
	for _, phrase := range wikimediaAIPhrases {
		if strings.Contains(padded, " "+phrase+" ") {
			return true
		}
	}
	return false
}

var (
	wikimediaTagRE  = regexp.MustCompile(`(?s)<[^>]*>`)
	wikimediaCCBYRE = regexp.MustCompile(`^cc by (2\.0|3\.0|4\.0)(?: ([a-z]{2,8}))?$`)
	wikimediaCCSARE = regexp.MustCompile(`^cc by sa (2\.0|3\.0|4\.0)(?: ([a-z]{2,8}))?$`)
	wikimediaPDRE   = regexp.MustCompile(`^(public domain|pd|cc0|cc pdm)( .*)?$`)
)

var wikimediaAllowedCCQualifiers = func() map[string]struct{} {
	m := map[string]struct{}{}
	for _, code := range strings.Fields(`ar at au be bg br ca ch cl cn cy cz de dk ee en es fi fr gr hk hr hu ie il in is it jp kr lt lu lv mt mx nl no nz pl pt ro rs se sg si sk tw uk us za generic ported unported`) {
		m[code] = struct{}{}
	}
	return m
}()

func wikimediaIsNonFree(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "false", "0", "no":
		return false
	default:
		return true
	}
}

func wikimediaHasForbiddenLicenseTerms(norm string) bool {
	padded := " " + norm + " "
	for _, phrase := range []string{
		" nc ", " nd ", " non ", " noncommercial ", " non commercial ",
		" noderivs ", " no derivatives ", " fair use ", " copyright ",
		" copyrighted ", " all rights reserved ", " gfdl ", " proprietary ",
		" restricted ", " permission ",
	} {
		if strings.Contains(padded, phrase) {
			return true
		}
	}
	return false
}

// wikimediaNormalizeLicense lowercases and collapses punctuation to spaces,
// keeping dots only between digits (e.g. "4.0") so trailing periods like
// "CC0 NC." or "Public domain." never bypass token checks or PD matching.
func wikimediaNormalizeLicense(raw string) string {
	s := strings.ToLower(raw)
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			b.WriteByte(c)
		case c == '.' && i > 0 && i+1 < len(s) && s[i-1] >= '0' && s[i-1] <= '9' && s[i+1] >= '0' && s[i+1] <= '9':
			b.WriteByte('.')
		default:
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// wikimediaRights maps the license metadata to a corpus rights kind. Only
// CC0 / public domain, CC BY and CC BY-SA 2.0-4.0 pass.
func wikimediaRights(info wikimediaInfo) (kind, name, licenseURL string, ok bool) {
	name = wikimediaPlain(info.meta("LicenseShortName"))
	if name == "" {
		return "", "", "", false
	}
	norm := wikimediaNormalizeLicense(name)
	if wikimediaHasForbiddenLicenseTerms(norm) {
		return "", "", "", false
	}
	if usage := wikimediaPlain(info.meta("UsageTerms")); usage != "" {
		if wikimediaHasForbiddenLicenseTerms(wikimediaNormalizeLicense(usage)) {
			return "", "", "", false
		}
	}
	licenseURL = strings.TrimSpace(info.meta("LicenseUrl"))
	switch {
	case wikimediaPDRE.MatchString(norm):
		kind = "cc0"
	case wikimediaCCBYRE.MatchString(norm):
		if m := wikimediaCCBYRE.FindStringSubmatch(norm); m[2] != "" {
			if _, ok := wikimediaAllowedCCQualifiers[m[2]]; !ok {
				return "", "", "", false
			}
		}
		kind = "cc-by"
	case wikimediaCCSARE.MatchString(norm):
		if m := wikimediaCCSARE.FindStringSubmatch(norm); m[2] != "" {
			if _, ok := wikimediaAllowedCCQualifiers[m[2]]; !ok {
				return "", "", "", false
			}
		}
		kind = "source-licensed"
	default:
		return "", "", "", false
	}
	// Validate LicenseUrl strictly against the claimed license family.
	if licenseURL != "" {
		u, err := url.Parse(licenseURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
			return "", "", "", false
		}
		host := strings.ToLower(u.Hostname())
		isCC := host == "creativecommons.org" || strings.HasSuffix(host, ".creativecommons.org")
		path := strings.ToLower(u.Path)
		switch kind {
		case "cc-by":
			if !isCC || !strings.HasPrefix(path, "/licenses/by/") {
				return "", "", "", false
			}
		case "source-licensed":
			if !isCC || !strings.HasPrefix(path, "/licenses/by-sa/") {
				return "", "", "", false
			}
		case "cc0":
			if !isCC || !strings.HasPrefix(path, "/publicdomain/") {
				return "", "", "", false
			}
		}
	}
	if kind != "cc0" && licenseURL == "" {
		return "", "", "", false
	}
	return kind, name, licenseURL, true
}

func wikimediaPlain(s string) string {
	// Unescape then strip twice so entity-encoded tags (&lt;script&gt;) are removed too.
	for range 2 {
		s = wikimediaTagRE.ReplaceAllString(s, " ")
		s = html.UnescapeString(s)
	}
	s = wikimediaTagRE.ReplaceAllString(s, " ")
	return strings.Join(strings.Fields(s), " ")
}

func wikimediaUnknownCreator(s string) bool {
	switch strings.ToLower(strings.Trim(s, " .")) {
	case "", "unknown", "unknown author", "unknown photographer", "anonymous", "n/a", "see below", "not stated":
		return true
	}
	return false
}

var wikimediaStopwords = func() map[string]struct{} {
	m := map[string]struct{}{}
	for _, w := range strings.Fields(`a an the and or but if of to in on at by for from with without as is are was were be been
		being it its this that these those he she they them his her their our your you we i not no new news says say said
		after before over under into out up down about amid against between during how why what when where who whom which
		will would could should may might can has have had do does did more most than then also just per via vs`) {
		m[w] = struct{}{}
	}
	return m
}()

// wikimediaQueryTerms builds a short keyword query: entities first (the
// highest-signal names), then the title, then the description, stripped of
// punctuation and boilerplate.
func wikimediaQueryTerms(subject ImageSubject) []string {
	var terms []string
	seen := map[string]struct{}{}
	add := func(text string) {
		for _, w := range strings.FieldsFunc(text, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r >= 0x80)
		}) {
			key := strings.ToLower(w)
			if _, stop := wikimediaStopwords[key]; stop || len([]rune(key)) < 3 {
				continue
			}
			if _, dup := seen[key]; dup {
				continue
			}
			if len(terms) >= wikimediaMaxQueryTerms {
				return
			}
			seen[key] = struct{}{}
			terms = append(terms, w)
		}
	}
	for _, e := range subject.Entities {
		add(e)
	}
	add(subject.Title)
	add(subject.Description)
	return terms
}

// wikimediaRelevant requires a candidate's title/description/categories to
// share at least one query keyword, a guard against search drift.
func wikimediaRelevant(terms []string, haystack string) bool {
	h := strings.ToLower(haystack)
	for _, t := range terms {
		if strings.Contains(h, strings.ToLower(t)) {
			return true
		}
	}
	return false
}

// fetchWikimediaImage looks up and stores a rights-permitted real image for
// the subject. errWikimediaNoMatch means nothing acceptable was found.
func (s *Service) fetchWikimediaImage(ctx context.Context, subject ImageSubject) (corpusImage, error) {
	img, err := s.wikimedia.find(ctx, subject)
	if err != nil {
		return corpusImage{}, err
	}
	return s.registerCorpusImage(ctx, ImageRegistration{
		Rights: img.Rights, Data: img.Data, Title: subject.Title,
		Description: imagecorpus.IndexText(subject.Description, strings.Join(subject.Entities, " "), img.Title, img.Description),
		Alt:         img.Alt,
	})
}

func logWikimediaFailure(err error) {
	if err != nil && !errors.Is(err, errWikimediaNoMatch) {
		// Subject text and provider bodies stay out of logs.
		log.Printf("corpusd: wikimedia image lookup unavailable: %v", err)
	}
}
