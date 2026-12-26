package agentcore

// Podcast clips attached by the computer, not the phone (owner ruling R43: "The
// autoradio desk on the server side should be able to include podcast clips").
//
// The old Swift app copied up to 3 clips per candidate from the public clips
// route; the Exact phone writer sends none, so no programme has carried a clip
// since. A programme call for candidates that arrive without clips therefore
// asks the paper once, for all their routes together, and attaches what it
// finds. It is the shape of askPaper (api_autoradio_paper.go): a public read
// from corpusd (cfg.CorpusdURL, the guest route /internal/platform/published/
// podcast-clips that the site relay carries; the public /api route is not
// reachable from a guest on a second site), its own deadline, one log line, and
// never a failed programme.
//
// No new authority: the read is of public data and read-only, and the guest sends only
// story routes it was already given by the phone.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/yusefmosiah/go-choir/internal/podcastfp"
)

const (
	// programmeClipRoutesMax is how many routes one public read takes
	// (internal/proxy/podcast_clips.go podcastPublicMaxRoutes). A request holds
	// at most programmeMaxCands (40) candidates, so it cannot be exceeded; if the
	// candidate bound ever rises past it, the first routes are asked about and the
	// rest go without clips (capClipRoutes), and the log line says so.
	programmeClipRoutesMax = 60
	// programmeClipLimit is the most clips the public route answers in one call
	// (internal/platform/podcast_read.go podcastClipsMaxLimit). Its default, 180,
	// is below 40 candidates x 6 clips (240) and 60 routes x 3 clips, so the
	// largest (300) is asked for.
	programmeClipLimit = 300
	// programmeClipBody bounds what is read of the answer: memory, not a limit on
	// calls. An answer cut by it does not parse and the programme goes without
	// clips.
	programmeClipBody = 4 << 20
	// programmeClipGUIDMax is the phone's URL bound: an item's guid is often a URL.
	programmeClipGUIDMax = 2048
)

// capClipRoutes keeps the first programmeClipRoutesMax routes.
func capClipRoutes(routes []string) []string {
	if len(routes) > programmeClipRoutesMax {
		return routes[:programmeClipRoutesMax]
	}
	return routes
}

// platformClipsAnswer is the part of the public route's answer (platform.
// PodcastClipsResponse) the programme reads.
type platformClipsAnswer struct {
	Clips []struct {
		ClipID string `json:"clip_id"`
		Story  struct {
			Route   string `json:"route"`
			Version int    `json:"version"`
			Title   string `json:"title"`
		} `json:"story"`
		Show         string                `json:"show"`
		EpisodeTitle string                `json:"episode_title"`
		Published    string                `json:"published"`
		FeedURL      string                `json:"feed_url"`
		EpisodeGUID  string                `json:"episode_guid"`
		AudioURL     string                `json:"audio_url"`
		Start        float64               `json:"start"`
		End          float64               `json:"end"`
		Quote        string                `json:"quote"`
		Fingerprint  *podcastfp.ClipRecord `json:"fingerprint"`
	} `json:"clips"`
}

// clipRelocatable is the phone's usable(fingerprint) test (clips.ts): only a
// clip it can find again in a served file may reach the desk as a clip.
func clipRelocatable(fp *podcastfp.ClipRecord) bool {
	if fp == nil || fp.Version != podcastfp.Version || !fp.SeekableByBitrate || fp.BitrateKbps <= 0 || !(fp.End > fp.Start) {
		return false
	}
	return fp.Validate() == nil
}

// clipAudioPlayable is the phone's parseClip address check: an http(s) URL on
// a named host, within the phone's 2048-byte URL bound, with no Unicode whitespace.
func clipAudioPlayable(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 || strings.IndexFunc(raw, unicode.IsSpace) >= 0 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) && u.Host != ""
}

// candidateVersion is the candidate's version as text, number or string.
func candidateVersion(c programmeCandidate) string {
	return strings.Trim(strings.TrimSpace(string(c.Version)), `"`)
}

func clipRouteKey(route string) string { return strings.TrimLeft(strings.TrimSpace(route), "/") }

// clipStats counts what happened to one call's podcast clips, for the one
// completion log line: clips the phone sent, clips attached here, the paper's
// clips refused (and why), and what the model then did with them.
type clipStats struct {
	phone, server                                     int
	filteredUnrelocatable, filteredURL, filteredCheck int
	emitted, placed, dropped                          int
	lookupFailed                                      bool
	reasons                                           []string
}

func (s *clipStats) offered() int { return s.phone + s.server }

// note keeps a drop reason once, at most three.
func (s *clipStats) note(reason string) {
	if reason = truncate(reason, 120); reason == "" || len(s.reasons) >= 3 || slices.Contains(s.reasons, reason) {
		return
	}
	s.reasons = append(s.reasons, reason)
}

// line is the structured count of the completion log line. status is the
// stretch's; a stretch that offered clips and placed none says why.
func (s *clipStats) line(status string) string {
	out := fmt.Sprintf("clips{phone=%d server=%d offered=%d filtered_unrelocatable=%d filtered_url=%d filtered_check=%d emitted=%d placed=%d dropped=%d}",
		s.phone, s.server, s.offered(), s.filteredUnrelocatable, s.filteredURL, s.filteredCheck, s.emitted, s.placed, s.dropped)
	var why []string
	if s.lookupFailed {
		why = append(why, "the paper's clips lookup failed")
	}
	if s.offered() > 0 && s.placed == 0 {
		if status != "completed" {
			why = append(why, "the stretch ended "+status)
		}
		if s.emitted == 0 {
			why = append(why, "the model wrote no podcast_clip line")
		}
		why = append(why, s.reasons...)
	}
	if len(why) > 0 {
		out += fmt.Sprintf(" clips_reason=%q", strings.Join(why, "; "))
	}
	return out
}

// clipText is the phone's clipLine: one line, no control characters, cut to the
// programme's byte bound. Without it a long episode title or a non-Latin quote
// made check refuse the whole clip.
func clipText(v string, max int) string { return strings.TrimSpace(cutBytes(safeLine(v), max)) }

// withServerClips attaches clips to the candidates that came without any. It
// returns the request unchanged when there is nothing to ask or the paper does
// not answer.
func (rt *Runtime) withServerClips(ctx context.Context, req programmeRequest) (programmeRequest, clipStats) {
	var stats clipStats
	for _, c := range req.Candidates {
		stats.phone += len(c.Clips)
	}
	var routes []string
	seenRoute := map[string]bool{}
	for _, c := range req.Candidates {
		if c.isTake() || len(c.Clips) > 0 || c.Route == "" || seenRoute[clipRouteKey(c.Route)] {
			continue
		}
		seenRoute[clipRouteKey(c.Route)] = true
		routes = append(routes, c.Route)
	}
	if len(routes) == 0 {
		return req, stats
	}
	if len(routes) > programmeClipRoutesMax {
		log.Printf("autoradio programme: request %s: podcast clips asked for %d of %d routes (the public route's bound)", req.RequestID, programmeClipRoutesMax, len(routes))
		routes = capClipRoutes(routes)
	}
	start := time.Now()
	ans, err := askPodcastClips(ctx, strings.TrimSpace(rt.cfg.CorpusdURL), routes)
	if err != nil {
		log.Printf("autoradio programme: request %s: podcast clips skipped after %d ms: %v", req.RequestID, time.Since(start).Milliseconds(), err)
		stats.lookupFailed = true
		return req, stats
	}
	wanted := map[string]bool{}
	for _, r := range routes {
		wanted[clipRouteKey(r)] = true
	}
	// Clip ids the request already holds are not attached twice.
	held := map[string]bool{}
	arrivedClipless := make([]bool, len(req.Candidates))
	for i, c := range req.Candidates {
		arrivedClipless[i] = !c.isTake() && len(c.Clips) == 0
		for _, k := range c.Clips {
			held[k.ClipID] = true
		}
	}
	for _, a := range ans.Clips {
		key := clipRouteKey(a.Story.Route)
		if !wanted[key] || held[a.ClipID] {
			continue
		}
		// The phone would drop a clip it cannot find in a served file or cannot stream.
		if !clipRelocatable(a.Fingerprint) {
			stats.filteredUnrelocatable++
			continue
		}
		if !clipAudioPlayable(a.AudioURL) {
			stats.filteredURL++
			continue
		}
		// Only a candidate that arrived with no clips takes one, the one of the
		// clip's own story version when the route has several, else the first.
		target := -1
		for i := range req.Candidates {
			c := req.Candidates[i]
			if !arrivedClipless[i] || clipRouteKey(c.Route) != key || len(c.Clips) >= programmeMaxClipsPerCand {
				continue
			}
			if candidateVersion(c) == fmt.Sprint(a.Story.Version) {
				target = i
				break
			}
			if target < 0 {
				target = i
			}
		}
		if target < 0 {
			continue
		}
		c := &req.Candidates[target]
		k := programmeClip{
			ClipID: a.ClipID, Show: clipText(a.Show, programmeClipLineMax), EpisodeTitle: clipText(a.EpisodeTitle, programmeClipLineMax), Published: a.Published, Seconds: a.End - a.Start, Quote: clipText(a.Quote, programmeClipQuoteMax),
			AudioURL: a.AudioURL, Start: a.Start, End: a.End, StoryTitle: a.Story.Title, Route: clipRouteKey(a.Story.Route), Version: a.Story.Version, Relocatable: true,
		}
		// The episode's identity, so the phone can open its page. A feed address
		// it could not fetch is left out; the clip still plays.
		if clipAudioPlayable(a.FeedURL) {
			k.FeedURL = strings.TrimSpace(a.FeedURL)
		}
		k.EpisodeGUID = clipText(a.EpisodeGUID, programmeClipGUIDMax)
		if _, err := time.Parse(time.RFC3339, k.Published); err != nil {
			k.Published = "" // left out, as the phone does
		}
		if err := k.check(target, len(c.Clips)); err != nil {
			stats.filteredCheck++
			continue // the programme's own check: a clip it would refuse is not attached
		}
		c.Clips = append(c.Clips, k)
		held[k.ClipID] = true
		stats.server++
	}
	log.Printf("autoradio programme: request %s: podcast clips phone_supplied=%d server_attached=%d offered=%d for %d routes in %d ms", req.RequestID, stats.phone, stats.server, stats.offered(), len(routes), time.Since(start).Milliseconds())
	return req, stats
}

// askPodcastClips is the one public read for all the routes. The deadline is
// the paper search's (autoradioPaperDeadline): the same kind of read, on the
// same path to the same host, with the first segment waiting on it.
func askPodcastClips(ctx context.Context, base string, routes []string) (platformClipsAnswer, error) {
	var ans platformClipsAnswer
	if base == "" {
		return ans, fmt.Errorf("this computer has no paper to ask")
	}
	ctx, cancel := context.WithTimeout(ctx, autoradioPaperDeadline)
	defer cancel()
	q := url.Values{"route": routes, "limit": {fmt.Sprint(programmeClipLimit)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/internal/platform/published/podcast-clips?"+q.Encode(), nil)
	if err != nil {
		return ans, err
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return ans, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, programmeClipBody))
	if err != nil {
		return ans, err
	}
	if resp.StatusCode != http.StatusOK {
		return ans, fmt.Errorf("the paper answered %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return ans, fmt.Errorf("the clips answer is not readable: %v", err)
	}
	return ans, nil
}
