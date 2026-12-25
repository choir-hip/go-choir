package texturewrite

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
)

const (
	podcastClipCanonicalPrefix       = "obj:choir.podcast_clip:"
	podcastTranscriptCanonicalPrefix = "obj:choir.podcast_transcript:"
	podcastSpanMinMS                 = int64(5000)
	podcastSpanMaxMS                 = int64(900000)
	podcastMaxTimestampMS            = int64(86400 * 1000)
)

// PublishedPodcastRef identifies a featured-feed podcast clip or a strictly
// bounded transcript span in the corpus without creating web_capture rows.
// Unbounded episode/transcript handles are always refused.
type PublishedPodcastRef struct {
	ClipID      string
	EpisodeID   string
	StartSec    float64
	EndSec      float64
	HasSpan     bool
	CanonicalID string
}

// IsClip reports whether ref points at a podcast clip.
func (r PublishedPodcastRef) IsClip() bool {
	return r.ClipID != "" || strings.HasPrefix(r.CanonicalID, podcastClipCanonicalPrefix)
}

// IsTranscriptSpan reports whether ref points at a bounded transcript span.
func (r PublishedPodcastRef) IsTranscriptSpan() bool {
	return !r.IsClip() && r.EpisodeID != "" && r.HasSpan
}

// CanonicalURI returns the normalized podcast: URI for ReadCapture and
// SourceEntity.Target.URI.
func (r PublishedPodcastRef) CanonicalURI() string {
	if r.IsClip() {
		if r.ClipID != "" {
			return "podcast:clip:" + r.ClipID
		}
		return r.CanonicalID
	}
	if r.IsTranscriptSpan() {
		return fmt.Sprintf("podcast:ep:%s#t=%d-%d", r.EpisodeID, int64(math.Round(r.StartSec*1000)), int64(math.Round(r.EndSec*1000)))
	}
	return ""
}

// PodcastLookupKey returns the readable handle for a stored citation reference.
// For bounded podcast transcript spans whose Doc is obj:choir.podcast_transcript:...,
// it returns the normalized podcast:ep:<id>#t=<start_ms>-<end_ms> URI so readers
// never attempt to fetch an unbounded transcript; all other sources return doc.
func PodcastLookupKey(doc, uri string) string {
	doc = strings.TrimSpace(doc)
	if strings.HasPrefix(doc, podcastTranscriptCanonicalPrefix) {
		if pref, ok := ParsePublishedPodcastRef(strings.TrimSpace(uri)); ok && pref.IsTranscriptSpan() {
			return pref.CanonicalURI()
		}
	}
	return doc
}

func podcastSpanURI(c Capture) string {
	if pref, ok := ParsePublishedPodcastRef(strings.TrimSpace(c.URL)); ok && pref.IsTranscriptSpan() {
		return pref.CanonicalURI()
	}
	epID := strings.TrimSpace(c.PodcastEpisodeID)
	if epID == "" || !validPodcastFloatRange(c.PodcastStartSec, c.PodcastEndSec) {
		return ""
	}
	sm := int64(math.Round(c.PodcastStartSec * 1000))
	em := int64(math.Round(c.PodcastEndSec * 1000))
	if !validPodcastSpanMS(sm, em) {
		return ""
	}
	return fmt.Sprintf("podcast:ep:%s#t=%d-%d", epID, sm, em)
}

// ParsePublishedPodcastRef parses a corpus-native handle to a featured podcast
// clip or bounded transcript span:
//   - podcast:clip:<clip_id>
//   - obj:choir.podcast_clip:<owner>:<suffix>
//   - podcast:ep:<episode_id>#t=<start_ms>-<end_ms>
//   - podcast:transcript:<episode_id>@<start_sec>-<end_sec>
//
// It strictly rejects bare podcast:ep:<id>, bare podcast:transcript:<id>,
// bare obj:choir.podcast_transcript:..., spans outside [5s, 900s], timestamps
// past 24h (86400s), signed/hex/underscore numbers, negative, reversed, NaN/Inf,
// control chars, leading/trailing/inner whitespace, traversal, and unsafe IDs.
func ParsePublishedPodcastRef(raw string) (PublishedPodcastRef, bool) {
	if raw == "" || raw != strings.TrimSpace(raw) {
		return PublishedPodcastRef{}, false
	}
	s := raw
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] == 0x7f {
			return PublishedPodcastRef{}, false
		}
	}
	if strings.ContainsAny(s, "\\?") || strings.Contains(s, "..") {
		return PublishedPodcastRef{}, false
	}

	if strings.HasPrefix(s, podcastClipCanonicalPrefix) {
		rest := strings.TrimPrefix(s, podcastClipCanonicalPrefix)
		parts := strings.Split(rest, ":")
		if len(parts) != 2 || !isSafePodcastID(parts[0]) || !isSafePodcastID(parts[1]) {
			return PublishedPodcastRef{}, false
		}
		// Keep ClipID empty: corpusd's 4th segment is a hashed suffix, not the raw clip ID.
		return PublishedPodcastRef{CanonicalID: s}, true
	}
	if strings.HasPrefix(s, podcastTranscriptCanonicalPrefix) {
		// Unbounded full transcripts are never allowed as handles.
		return PublishedPodcastRef{}, false
	}

	if rest, ok := strings.CutPrefix(s, "podcast:clip:"); ok {
		if !isSafePodcastID(rest) {
			return PublishedPodcastRef{}, false
		}
		return PublishedPodcastRef{ClipID: rest}, true
	}
	if rest, ok := strings.CutPrefix(s, "podcast:ep:"); ok {
		epID, frag, ok := strings.Cut(rest, "#t=")
		if !ok || !isSafePodcastID(epID) {
			return PublishedPodcastRef{}, false
		}
		startMS, endMS, ok := strings.Cut(frag, "-")
		if !ok || !isASCIIDigits(startMS) || !isASCIIDigits(endMS) {
			return PublishedPodcastRef{}, false
		}
		sm, err1 := strconv.ParseInt(startMS, 10, 64)
		em, err2 := strconv.ParseInt(endMS, 10, 64)
		if err1 != nil || err2 != nil || !validPodcastSpanMS(sm, em) {
			return PublishedPodcastRef{}, false
		}
		return PublishedPodcastRef{EpisodeID: epID, StartSec: float64(sm) / 1000.0, EndSec: float64(em) / 1000.0, HasSpan: true}, true
	}
	if rest, ok := strings.CutPrefix(s, "podcast:transcript:"); ok {
		epID, span, ok := strings.Cut(rest, "@")
		if !ok || !isSafePodcastID(epID) {
			return PublishedPodcastRef{}, false
		}
		startStr, endStr, ok := strings.Cut(span, "-")
		if !ok || len(startStr) > 32 || len(endStr) > 32 || !isStrictDecimal(startStr) || !isStrictDecimal(endStr) {
			return PublishedPodcastRef{}, false
		}
		rStart, ok1 := new(big.Rat).SetString(startStr)
		rEnd, ok2 := new(big.Rat).SetString(endStr)
		if !ok1 || !ok2 || rStart.Sign() < 0 || rEnd.Cmp(rStart) <= 0 || rEnd.Cmp(big.NewRat(podcastMaxTimestampMS/1000, 1)) > 0 {
			return PublishedPodcastRef{}, false
		}
		diff := new(big.Rat).Sub(rEnd, rStart)
		if diff.Cmp(big.NewRat(podcastSpanMinMS/1000, 1)) < 0 || diff.Cmp(big.NewRat(podcastSpanMaxMS/1000, 1)) > 0 {
			return PublishedPodcastRef{}, false
		}
		startSec, err1 := strconv.ParseFloat(startStr, 64)
		endSec, err2 := strconv.ParseFloat(endStr, 64)
		if err1 != nil || err2 != nil || !validPodcastFloatRange(startSec, endSec) {
			return PublishedPodcastRef{}, false
		}
		sm := int64(math.Round(startSec * 1000))
		em := int64(math.Round(endSec * 1000))
		if !validPodcastSpanMS(sm, em) {
			return PublishedPodcastRef{}, false
		}
		return PublishedPodcastRef{EpisodeID: epID, StartSec: float64(sm) / 1000.0, EndSec: float64(em) / 1000.0, HasSpan: true}, true
	}
	return PublishedPodcastRef{}, false
}

func validPodcastSpanMS(startMS, endMS int64) bool {
	if startMS < 0 || endMS <= startMS || endMS > podcastMaxTimestampMS {
		return false
	}
	d := endMS - startMS
	return d >= podcastSpanMinMS && d <= podcastSpanMaxMS
}

func validPodcastFloatRange(start, end float64) bool {
	if math.IsNaN(start) || math.IsInf(start, 0) || math.IsNaN(end) || math.IsInf(end, 0) {
		return false
	}
	return start >= 0 && end > start && end <= float64(podcastMaxTimestampMS/1000)
}

func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isStrictDecimal(s string) bool {
	if s == "" {
		return false
	}
	intPart, fracPart, hasDot := strings.Cut(s, ".")
	if !isASCIIDigits(intPart) {
		return false
	}
	if hasDot && !isASCIIDigits(fracPart) {
		return false
	}
	return true
}

func isSafePodcastID(id string) bool {
	if id == "" || strings.HasPrefix(id, ".") || strings.HasSuffix(id, ".") || strings.Contains(id, "..") {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.'
		if !ok {
			return false
		}
	}
	return true
}
