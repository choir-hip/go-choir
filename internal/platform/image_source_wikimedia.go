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
)

var errWikimediaNoMatch = errors.New("no rights-permitted Wikimedia Commons image")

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
		until   time.Time
		backoff time.Duration
	}
}

const (
	wikimediaInitialBackoff = 30 * time.Second
	wikimediaMaxBackoff     = 15 * time.Minute
)

// errWikimediaBackoff marks a request refused locally, or by the provider,
// because the provider asked clients to wait. Callers release their claim and
// retry later; they never record it as "no image".
var errWikimediaBackoff = errors.New("wikimedia asked clients to back off")

// backoffLeft is how long the client must still wait, zero when it may call.
func (c *wikimediaClient) backoffLeft() time.Duration {
	c.pace.Lock()
	defer c.pace.Unlock()
	if left := time.Until(c.pace.until); left > 0 {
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
	Title     string          `json:"title"`
	Index     int             `json:"index"`
	ImageInfo []wikimediaInfo `json:"imageinfo"`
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
		cand, ok := acceptWikimediaCandidate(page.Title, info, terms)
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

func (c *wikimediaClient) search(ctx context.Context, terms []string) ([]wikimediaPage, error) {
	q := url.Values{}
	q.Set("action", "query")
	q.Set("format", "json")
	q.Set("formatversion", "2")
	q.Set("generator", "search")
	q.Set("gsrnamespace", "6")
	q.Set("gsrlimit", strconv.Itoa(wikimediaSearchLimit))
	q.Set("gsrsearch", "filetype:bitmap "+strings.Join(terms, " "))
	q.Set("prop", "imageinfo")
	q.Set("iiprop", "url|size|mime|extmetadata")
	q.Set("iiurlwidth", strconv.Itoa(wikimediaThumbWidth))
	endpoint := c.baseURL + "?" + q.Encode()
	body, err := c.get(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	var resp wikimediaResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("wikimedia search response: %w", err)
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("wikimedia search refused: %s", resp.Error.Code)
	}
	return resp.Query.Pages, nil
}

func (c *wikimediaClient) download(ctx context.Context, address string) ([]byte, error) {
	u, err := url.Parse(address)
	if err != nil || !c.allowedHost(u) {
		return nil, errors.New("wikimedia image URL is not on an allowed host")
	}
	return c.get(ctx, address)
}

func (c *wikimediaClient) get(ctx context.Context, address string) ([]byte, error) {
	if left := c.backoffLeft(); left > 0 {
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
	c.noteSuccess()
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
func acceptWikimediaCandidate(pageTitle string, info wikimediaInfo, terms []string) (wikimediaCandidate, bool) {
	return acceptWikimediaCandidateOpts(pageTitle, info, terms, false)
}

// acceptWikimediaCandidateOpts is acceptWikimediaCandidate with one relaxation
// for a file a Wikidata statement names for the subject (P18 image, P154 logo,
// P242 map; image_source_entity.go): the statement, not keyword overlap, ties
// the file to the subject, so relevance is not required, and a vector original
// (SVG) is taken through the PNG rendition Commons serves. The license,
// attribution, NonFree and Restrictions checks are identical and never relaxed.
func acceptWikimediaCandidateOpts(pageTitle string, info wikimediaInfo, terms []string, linked bool) (wikimediaCandidate, bool) {
	var cand wikimediaCandidate
	width, height := info.Width, info.Height
	switch info.MIME {
	// WebP is not decodable by the corpus store's image decoders.
	case "image/jpeg", "image/png":
	case "image/svg+xml":
		if !linked || info.ThumbMIME != "image/png" || info.ThumbURL == "" {
			return cand, false
		}
		width, height = info.ThumbWidth, info.ThumbHeight
	default:
		return cand, false
	}
	if width < wikimediaMinWidth || height < wikimediaMinHeight {
		return cand, false
	}
	aspect := float64(width) / float64(height)
	if aspect < wikimediaMinAspect || aspect > wikimediaMaxAspect {
		return cand, false
	}
	if wikimediaIsNonFree(info.meta("NonFree")) || strings.TrimSpace(info.meta("Restrictions")) != "" {
		return cand, false
	}
	kind, licenseName, licenseURL, ok := wikimediaRights(info)
	if !ok {
		return cand, false
	}
	creator := wikimediaPlain(info.meta("Artist"))
	if wikimediaUnknownCreator(creator) {
		creator = ""
	}
	if kind != "cc0" && creator == "" {
		return cand, false
	}
	sourceURL := strings.TrimSpace(info.DescriptionURL)
	if u, err := url.Parse(sourceURL); err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return cand, false
	}
	description := wikimediaPlain(info.meta("ImageDescription"))
	fileTitle := strings.TrimSpace(strings.TrimPrefix(pageTitle, "File:"))
	if !linked && !wikimediaRelevant(terms, fileTitle+" "+description+" "+wikimediaPlain(info.meta("Categories"))) {
		return cand, false
	}
	// Prefer the 1280px rendition; the original only when it is small enough.
	download := info.ThumbURL
	if download == "" {
		download = info.URL
		if info.Size > wikimediaMaxBodyBytes {
			return cand, false
		}
	}
	if download == "" {
		return cand, false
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
	return cand, true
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
