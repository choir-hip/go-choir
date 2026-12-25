package podcastworker

// The clip liveness pass. A publisher deleting an episode's audio leaves its
// clip in the public list pointing at a dead enclosure. Every LivenessEvery
// (30 minutes) this pass reads the public clips, probes each distinct
// AudioURL once through the worker's guarded HTTP client, and prunes only the
// clips whose enclosure answered a permanent 404 or 410. Transient refusals
// (403, 429, 5xx, DNS, timeout) never prune a live clip.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"
)

const (
	// livenessDefaultLimit is the public read's maximum page: up to 300 clips.
	livenessDefaultLimit = 300
	// livenessProbeTimeout bounds one enclosure probe (including redirects).
	livenessProbeTimeout = 30 * time.Second
)

// ClipPruneIn is one clip prune sent to the operator route.
type ClipPruneIn struct {
	ClipID     string `json:"clip_id"`
	StatusCode int    `json:"status_code"`
}

// ClipLivenessBackend is what the liveness pass needs of the platform client.
type ClipLivenessBackend interface {
	PublicClips(ctx context.Context, limit int) ([]HeldClip, error)
	PruneClips(ctx context.Context, clips []ClipPruneIn) (int, error)
}

// ClipLivenessChecker is one periodic liveness pass.
type ClipLivenessChecker struct {
	B ClipLivenessBackend
	// HTTP is the guarded client; nil builds SafeClient(livenessProbeTimeout).
	HTTP  *http.Client
	Limit int // public clips asked for (default 300)
	Logf  func(string, ...any)
}

// ClipLivenessReport is one pass's counts.
type ClipLivenessReport struct {
	Clips    int `json:"clips"`
	URLs     int `json:"urls"`
	Playable int `json:"playable"`
	Dead     int `json:"dead"`
	Other    int `json:"other"`
	Errors   int `json:"errors"`
	Pruned   int `json:"pruned"`
}

func (c *ClipLivenessChecker) logf(format string, args ...any) {
	if c.Logf != nil {
		c.Logf(format, args...)
		return
	}
	log.Printf(format, args...)
}

func (c *ClipLivenessChecker) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return SafeClient(livenessProbeTimeout)
}

// Run probes the public clips once and prunes permanent 404/410 enclosures.
func (c *ClipLivenessChecker) Run(ctx context.Context) (ClipLivenessReport, error) {
	var rep ClipLivenessReport
	if c == nil || c.B == nil {
		return rep, errors.New("clip liveness checker: no backend")
	}
	limit := c.Limit
	if limit <= 0 {
		limit = livenessDefaultLimit
	}
	clips, err := c.B.PublicClips(ctx, limit)
	if err != nil {
		return rep, fmt.Errorf("read public clips: %w", err)
	}
	rep.Clips = len(clips)
	byURL := map[string][]HeldClip{}
	var urls []string
	for _, clip := range clips {
		audioURL := strings.TrimSpace(clip.AudioURL)
		if clip.ClipID == "" || audioURL == "" {
			continue
		}
		if _, seen := byURL[audioURL]; !seen {
			urls = append(urls, audioURL)
		}
		byURL[audioURL] = append(byURL[audioURL], clip)
	}
	sort.Strings(urls)
	client := c.httpClient()
	var prune []ClipPruneIn
	seenClip := map[string]bool{}
	for _, audioURL := range urls {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		status, perr := probeClipAudio(ctx, client, audioURL)
		rep.URLs++
		if perr != nil {
			rep.Errors += len(byURL[audioURL])
			continue
		}
		switch {
		case status == http.StatusOK || status == http.StatusPartialContent:
			rep.Playable += len(byURL[audioURL])
		case status == http.StatusNotFound || status == http.StatusGone:
			rep.Dead += len(byURL[audioURL])
			for _, clip := range byURL[audioURL] {
				if seenClip[clip.ClipID] {
					continue
				}
				seenClip[clip.ClipID] = true
				prune = append(prune, ClipPruneIn{ClipID: clip.ClipID, StatusCode: status})
			}
		default:
			rep.Other += len(byURL[audioURL])
		}
	}
	if len(prune) > 0 {
		n, err := c.B.PruneClips(ctx, prune)
		rep.Pruned = n
		if err != nil {
			return rep, fmt.Errorf("prune dead clips: %w", err)
		}
	}
	c.logf("podcast-worker liveness: %d clips, %d urls probed, %d playable, %d dead (404/410), %d other, %d errors, %d pruned",
		rep.Clips, rep.URLs, rep.Playable, rep.Dead, rep.Other, rep.Errors, rep.Pruned)
	return rep, nil
}

// probeClipAudio probes one enclosure: HEAD, falling back to a one-byte GET
// when HEAD is 405, 501, 404, or 410 so CDNs or DAI chains that reject HEAD
// with 404 while serving GET are confirmed before pruning. Redirects are
// followed by the client.
func probeClipAudio(ctx context.Context, client *http.Client, audioURL string) (int, error) {
	status, err := probeClipOnce(ctx, client, audioURL, http.MethodHead, "")
	if err == nil && (status == http.StatusMethodNotAllowed || status == http.StatusNotImplemented ||
		status == http.StatusNotFound || status == http.StatusGone) {
		return probeClipOnce(ctx, client, audioURL, http.MethodGet, "bytes=0-0")
	}
	return status, err
}

func probeClipOnce(ctx context.Context, client *http.Client, audioURL, method, rangeHeader string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, audioURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", userAgent)
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	status := resp.StatusCode
	if resp.Body != nil {
		resp.Body.Close()
	}
	return status, nil
}
