// Package podcastworker is the operator's podcast worker: it polls feeds,
// transcribes episodes with tstt and posts timed transcripts to the
// platform (docs/design/podcast-clips-2026-11-15.md section 3). It holds the
// logic; cmd/podcast-worker is its command line.
package podcastworker

import (
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Episode is one feed item as the platform's episode route takes it.
type Episode struct {
	FeedURL         string  `json:"feed_url"`
	GUID            string  `json:"guid"`
	Show            string  `json:"show"`
	Title           string  `json:"title"`
	Published       string  `json:"published"`
	DurationSeconds float64 `json:"duration_seconds"`
	EnclosureURL    string  `json:"enclosure_url"`
	Notes           string  `json:"notes,omitempty"`
}

const (
	// maxFeedBytes bounds one feed document read: a podcast feed is XML text
	// and 4 MiB is far larger than any real feed. A hostile or broken feed
	// cannot make the worker hold more than this or dozens of parsed items.
	maxFeedBytes = 4 << 20
	// feedParseDefaultMax bounds how many valid episodes ParseFeed keeps when
	// the caller does not pass a per-feed cap.
	feedParseDefaultMax = 50
)

type rssItem struct {
	Title     string `xml:"title"`
	GUID      string `xml:"guid"`
	PubDate   string `xml:"pubDate"`
	Desc      string `xml:"description"`
	Duration  string `xml:"duration"`
	Enclosure struct {
		URL  string `xml:"url,attr"`
		Type string `xml:"type,attr"`
	} `xml:"enclosure"`
}

var tagRe = regexp.MustCompile(`<[^>]*>`)

// ParseFeed streams an RSS 2.0 podcast feed and returns its newest valid audio
// items, newest first, retaining at most perFeed episodes in memory (the
// default cap is 50 when perFeed is absent or <= 0). It reads at most
// maxFeedBytes and decodes one item at a time with xml.Decoder.Token, so a
// multi-MB feed with thousands of items cannot make the worker hold all of
// them. showHint names the show when the feed has no title.
func ParseFeed(feedURL string, r io.Reader, showHint string, perFeed ...int) ([]Episode, error) {
	eps, _, err := ParseFeedWithMeta(feedURL, r, showHint, perFeed...)
	return eps, err
}

// ParseFeedWithMeta is ParseFeed plus channel-level RSS metadata collected
// inside the same streaming xml.Decoder pass for DetectSyntheticAIPodcast.
func ParseFeedWithMeta(feedURL string, r io.Reader, showHint string, perFeed ...int) ([]Episode, FeedChannelMeta, error) {
	limit := feedParseDefaultMax
	if len(perFeed) > 0 && perFeed[0] > 0 {
		limit = perFeed[0]
	}
	type keptEpisode struct {
		ep  Episode
		pub time.Time
	}
	type rssOwner struct {
		Name  string `xml:"name"`
		Email string `xml:"email"`
	}
	kept := make([]keptEpisode, 0, min(limit, 32))
	add := func(it rssItem) {
		enc := strings.TrimSpace(it.Enclosure.URL)
		if enc == "" || (it.Enclosure.Type != "" && !strings.HasPrefix(strings.ToLower(it.Enclosure.Type), "audio")) {
			return
		}
		pub, ok := parsePubDate(it.PubDate)
		if !ok {
			return
		}
		guid := strings.TrimSpace(it.GUID)
		if guid == "" {
			guid = enc
		}
		k := keptEpisode{
			pub: pub,
			ep: Episode{
				FeedURL: feedURL, GUID: guid, Title: oneLine(it.Title), Published: pub.UTC().Format(time.RFC3339),
				DurationSeconds: parseDuration(it.Duration), EnclosureURL: enc, Notes: plainNotes(it.Desc),
			},
		}
		if len(kept) < limit {
			kept = append(kept, k)
			return
		}
		worst := 0
		for i := 1; i < len(kept); i++ {
			if kept[i].pub.Before(kept[worst].pub) {
				worst = i
			}
		}
		// A tie keeps the earlier-listed item, so a feed's own order breaks it.
		if k.pub.After(kept[worst].pub) {
			kept[worst] = k
		}
	}
	lr := &io.LimitedReader{R: r, N: maxFeedBytes}
	dec := xml.NewDecoder(lr)
	dec.Strict = false
	var meta FeedChannelMeta
	decodeText := func(target *string, t *xml.StartElement) (stop, hasErr bool, err error) {
		var s string
		if derr := dec.DecodeElement(&s, t); derr != nil {
			if lr.N == 0 && len(kept) > 0 {
				return true, false, nil
			}
			return false, true, fmt.Errorf("parse feed %s: %w", feedURL, derr)
		}
		if *target == "" {
			*target = plainNotes(s)
		}
		return false, false, nil
	}
	depth := 0
	channelOpen := false
	channelLevel := 0
parseLoop:
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			// Reaching the 4 MiB read cap mid-stream is an expected bound on a
			// large feed, not a malformed feed: keep the newest items already
			// parsed instead of discarding the whole feed.
			if lr.N == 0 && len(kept) > 0 {
				break
			}
			return nil, meta, fmt.Errorf("parse feed %s: %w", feedURL, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if !channelOpen {
				if t.Name.Local == "channel" {
					channelOpen = true
					channelLevel = depth
					depth++
					continue
				}
				depth++
				continue
			}
			if depth == channelLevel+1 {
				switch t.Name.Local {
				case "title":
					var title string
					if err := dec.DecodeElement(&title, &t); err != nil {
						if lr.N == 0 && len(kept) > 0 {
							break parseLoop
						}
						return nil, meta, fmt.Errorf("parse feed %s: %w", feedURL, err)
					}
					if strings.TrimSpace(meta.Title) == "" {
						meta.Title = strings.TrimSpace(title)
					}
					continue
				case "generator":
					if stop, bad, derr := decodeText(&meta.Generator, &t); stop {
						break parseLoop
					} else if bad {
						return nil, meta, derr
					}
					continue
				case "description":
					if stop, bad, derr := decodeText(&meta.Description, &t); stop {
						break parseLoop
					} else if bad {
						return nil, meta, derr
					}
					continue
				case "summary":
					if stop, bad, derr := decodeText(&meta.ItunesSummary, &t); stop {
						break parseLoop
					} else if bad {
						return nil, meta, derr
					}
					continue
				case "author":
					if stop, bad, derr := decodeText(&meta.ItunesAuthor, &t); stop {
						break parseLoop
					} else if bad {
						return nil, meta, derr
					}
					continue
				case "link":
					var link string
					if err := dec.DecodeElement(&link, &t); err != nil {
						if lr.N == 0 && len(kept) > 0 {
							break parseLoop
						}
						return nil, meta, fmt.Errorf("parse feed %s: %w", feedURL, err)
					}
					if meta.Link == "" {
						meta.Link = strings.TrimSpace(link)
					}
					continue
				case "owner":
					var ow rssOwner
					if err := dec.DecodeElement(&ow, &t); err != nil {
						if lr.N == 0 && len(kept) > 0 {
							break parseLoop
						}
						return nil, meta, fmt.Errorf("parse feed %s: %w", feedURL, err)
					}
					if meta.ItunesOwnerName == "" {
						meta.ItunesOwnerName = oneLine(ow.Name)
					}
					if meta.ItunesOwnerEmail == "" {
						meta.ItunesOwnerEmail = strings.TrimSpace(ow.Email)
					}
					continue
				case "item":
					var it rssItem
					if err := dec.DecodeElement(&it, &t); err != nil {
						if lr.N == 0 && len(kept) > 0 {
							break parseLoop
						}
						return nil, meta, fmt.Errorf("parse feed %s: %w", feedURL, err)
					}
					add(it)
					continue
				}
			}
			depth++
		case xml.EndElement:
			if depth > 0 {
				depth--
			}
			if channelOpen && t.Name.Local == "channel" && depth == channelLevel {
				channelOpen = false
			}
		}
	}
	show := meta.Title
	if showHint != "" {
		show = showHint
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].pub.After(kept[j].pub) })
	out := make([]Episode, len(kept))
	for i := range kept {
		out[i] = kept[i].ep
		out[i].Show = show
	}
	return out, meta, nil
}

var pubFormats = []string{time.RFC1123Z, time.RFC1123, time.RFC822Z, time.RFC822, "Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 MST", time.RFC3339}

func parsePubDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, f := range pubFormats {
		if t, err := time.Parse(f, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// parseDuration reads itunes:duration: seconds, MM:SS or HH:MM:SS.
func parseDuration(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	total := 0.0
	for _, part := range strings.Split(s, ":") {
		v, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
		if err != nil || v < 0 {
			return 0
		}
		total = total*60 + v
	}
	return total
}

func oneLine(s string) string { return strings.Join(strings.Fields(html.UnescapeString(s)), " ") }

func plainNotes(s string) string {
	s = oneLine(tagRe.ReplaceAllString(s, " "))
	const max = 1800
	if len(s) > max {
		cut := max
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut]
	}
	return s
}

// FeedSpec is a feed to poll: a show name when the operator's list gives one.
type FeedSpec struct {
	Show string
	URL  string
}

// maxFuture is how far ahead of now the server accepts an episode's date.
const maxFuture = 24 * time.Hour

// ValidEpisodes drops the items the server would refuse (mirroring
// platform.checkPodcastEpisode: URL host/port/credential/length guards, bounded
// UTF-8 guid/show/title, RFC 3339 date within 24 h ahead, finite duration
// within 24 h, and valid UTF-8 notes) and returns the rest and how many were
// dropped, so one bad item cannot cost a request its other items or withhold
// conditional GET validators from healthy feeds sharing the batch.
func ValidEpisodes(eps []Episode, now time.Time) (good []Episode, dropped int) {
	const maxFieldBytes = 300
	for _, e := range eps {
		pub, err := time.Parse(time.RFC3339, strings.TrimSpace(e.Published))
		feedURL := strings.TrimSpace(e.FeedURL)
		encURL := strings.TrimSpace(e.EnclosureURL)
		guid := strings.TrimSpace(e.GUID)
		show := strings.TrimSpace(e.Show)
		title := strings.TrimSpace(e.Title)
		if err != nil || pub.After(now.Add(maxFuture)) ||
			guid == "" || len(guid) > feedMaxURLBytes || !utf8.ValidString(guid) ||
			show == "" || len(show) > maxFieldBytes || !utf8.ValidString(show) ||
			title == "" || len(title) > maxFieldBytes || !utf8.ValidString(title) ||
			math.IsNaN(e.DurationSeconds) || math.IsInf(e.DurationSeconds, 0) || e.DurationSeconds < 0 || e.DurationSeconds > 24*3600 ||
			!utf8.ValidString(e.Notes) ||
			checkFeedURL(feedURL) != nil || checkFeedURL(encURL) != nil {
			dropped++
			continue
		}
		good = append(good, e)
	}
	return good, dropped
}

func httpURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil
}
