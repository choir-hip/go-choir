package agentcore

// The thin-client Autoradio API (K17 station S2; reference page
// docs/reference/autoradio-thin-client.md).
//
//	GET       /api/autoradio/thin/programme       what is on air, what is next, what just played
//	GET       /api/autoradio/thin/queue           the queue, paged
//	GET, HEAD /api/autoradio/thin/speech/{entry}  the entry's words as audio
//
// A thin client (the Kobo, a 512 MB e-ink device) does no selection, no DJ
// writing, no learning and no synthesis. All of that stays in the Autoradio
// desk on the listener's Choir computer; these routes are read-only views of
// the one run sheet the desk already writes (api_autoradio_programme_place.go)
// and the phone already plays (api_autoradio_sheet.go), made small enough for
// a device with little memory:
//
//   - the desk's order is the programme's order (fresh-first is the desk's
//     rule, S0), never re-sorted here; each story entry carries the story's
//     updated_at so its true age is visible;
//   - a podcast clip entry keeps its clip_id and its source (url, start, end),
//     so the device can fetch it from the listener's own address and relocate
//     the cut by fingerprint; nothing is stripped, and nothing is skipped;
//   - every JSON response is at most thinMaxBytes, however large the sheet:
//     entries are bounded field by field and the queue is cut to fit, with the
//     cut stated (truncated, queue_total, next_after);
//   - speech is synthesised by the pluggable speechcache.Synthesizer, kept in a
//     content-addressed cache, and served with ETag, If-None-Match, Range and
//     Cache-Control so a thin player can seek and resume without re-fetching.
//
// The cache's privacy wall (internal/speechcache): a line the desk wrote for
// this listener is private, keyed by the owner, in a namespace no other owner
// and no public lookup can reach. Only text that carries no listener data (the
// programme's fallback line) is public and shared.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/runsheet"
	"github.com/yusefmosiah/go-choir/internal/speechcache"
)

// Bounds. These are bounds on a response and on what a device must hold, not on
// our model calls: the thin client's whole budget is 512 MB of RAM shared with
// the stock reader.
const (
	thinMaxBytes     = 32 * 1024 // the cap of every JSON response of this API
	thinAheadDefault = 12
	thinAheadMax     = 30
	thinRecentMax    = 3
	thinCitesMax     = 3
	thinTitleBytes   = 200
	thinCaptionBytes = 160
	thinRefBytes     = 512
	thinLabelBytes   = 160

	thinProgrammePath = "/api/autoradio/thin/programme"
	thinQueuePath     = "/api/autoradio/thin/queue"
	thinSpeechPrefix  = "/api/autoradio/thin/speech/"
	// thinClipLookup is where a client finds a clip's fingerprint by clip_id
	// (internal/proxy/podcast_clips.go).
	thinClipLookup = "/api/platform/podcast-clips"
)

var thinEntryIDRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

// ThinProgramme is the body of GET /api/autoradio/thin/programme.
type ThinProgramme struct {
	Version         int64       `json:"version"`
	SheetEpoch      int64       `json:"sheet_epoch,omitempty"`
	GeneratedAt     string      `json:"generated_at"`
	PositionSeconds float64     `json:"position_seconds"`
	OnAir           *ThinEntry  `json:"on_air"`
	Queue           []ThinEntry `json:"queue"`
	QueueTotal      int         `json:"queue_total"`
	NextAfter       string      `json:"next_after,omitempty"`
	Recent          []ThinEntry `json:"recent"`
	Truncated       bool        `json:"truncated"`
	Speech          ThinSpeech  `json:"speech"`
	Limits          ThinLimits  `json:"limits"`
}

// ThinSpeech says whether this host can make speech, and in what format.
type ThinSpeech struct {
	Available   bool   `json:"available"`
	Format      string `json:"format,omitempty"`
	ContentType string `json:"content_type,omitempty"`
}

// ThinLimits are the bounds the response was made under.
type ThinLimits struct {
	MaxBytes           int `json:"max_bytes"`
	MaxAhead           int `json:"max_ahead"`
	MaxRecent          int `json:"max_recent"`
	SpeechTextMaxBytes int `json:"speech_text_max_bytes"`
}

// ThinEntry is one run sheet entry, compact.
type ThinEntry struct {
	ID         string  `json:"id"`
	Kind       string  `json:"kind"`
	State      string  `json:"state"`
	Title      string  `json:"title,omitempty"`
	Caption    string  `json:"caption,omitempty"`
	EstSeconds float64 `json:"est_seconds"`
	// UpdatedAt is when the story this entry tells was last published: its
	// true age. Empty when the desk had none.
	UpdatedAt string `json:"updated_at,omitempty"`
	// SpeechURL is where the entry's words are audio; absent when the entry
	// has no words or this host cannot synthesise.
	SpeechURL string      `json:"speech_url,omitempty"`
	Source    *ThinSource `json:"source,omitempty"`
	Clip      *ThinClip   `json:"clip,omitempty"`
	Cites     []ThinCite  `json:"cites,omitempty"`
	Ended     string      `json:"ended,omitempty"`
}

// ThinSource is the story an entry tells.
type ThinSource struct {
	Ref   string `json:"ref"`
	Label string `json:"label,omitempty"`
}

// ThinClip is a podcast clip entry's attribution and cut. The audio address is
// the listener's own to fetch (dynamic ad insertion differs per request);
// start and end are the cut as the desk knew it, and clip_id names the clip
// whose fingerprint (at Lookup) relocates the exact bytes.
type ThinClip struct {
	ClipID string   `json:"clip_id"`
	URL    string   `json:"url,omitempty"`
	Start  *float64 `json:"start,omitempty"`
	End    *float64 `json:"end,omitempty"`
	Lookup string   `json:"lookup"`
}

// ThinCite is one cited source.
type ThinCite struct {
	Ref   string `json:"ref"`
	Role  string `json:"role"`
	Label string `json:"label,omitempty"`
}

// thinQueue is the body of GET /api/autoradio/thin/queue.
type thinQueue struct {
	Version    int64       `json:"version"`
	SheetEpoch int64       `json:"sheet_epoch,omitempty"`
	Queue      []ThinEntry `json:"queue"`
	QueueTotal int         `json:"queue_total"`
	NextAfter  string      `json:"next_after,omitempty"`
	Truncated  bool        `json:"truncated"`
}

// thinCaption is the first words of an entry, cut on a rune boundary.
func thinCaption(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) <= thinCaptionBytes {
		return text
	}
	return cutBytes(text, thinCaptionBytes) + "…"
}

// thinSpeechPublic is the one rule of which entries' audio is shared: text that
// carries no listener data. Everything the desk writes for a listener is
// private (K20: a personalised DJ line never enters a shared cache). Today the
// only text the desk writes that is the same for everyone is its fallback line.
func thinSpeechPublic(e runsheet.Entry) bool {
	return strings.TrimSpace(e.Text) == programmeFallbackLine
}

func thinEntryOf(e runsheet.Entry, speech bool) ThinEntry {
	te := ThinEntry{
		ID: e.ID, Kind: string(e.Kind), State: string(e.State),
		Title: cutBytes(e.Title, thinTitleBytes), Caption: thinCaption(e.Text),
		EstSeconds: e.EstSeconds, UpdatedAt: e.UpdatedAt,
	}
	if e.Ended != nil {
		te.Ended = string(e.Ended.Outcome)
	}
	if speech && strings.TrimSpace(e.Text) != "" && thinEntryIDRe.MatchString(e.ID) {
		te.SpeechURL = thinSpeechPrefix + e.ID
	}
	if s := e.Source; s != nil {
		if e.Kind == runsheet.KindClip && s.ClipID != "" {
			te.Clip = &ThinClip{ClipID: s.ClipID, URL: s.URL, Start: s.Start, End: s.End, Lookup: thinClipLookup}
		} else {
			te.Source = &ThinSource{Ref: cutBytes(s.Ref, thinRefBytes), Label: cutBytes(s.Label, thinLabelBytes)}
		}
	}
	for _, c := range e.Cites {
		if len(te.Cites) >= thinCitesMax {
			break
		}
		te.Cites = append(te.Cites, ThinCite{Ref: cutBytes(c.Ref, thinRefBytes), Role: string(c.Role), Label: cutBytes(c.Label, thinLabelBytes)})
	}
	return te
}

// ---- the speech cache of this computer ----

var errThinNoCache = errors.New("the speech cache could not be opened")

// SetSpeechCache binds the speech cache (a test seam, and the seat a platform
// worker's synthesiser plugs into). Without it the cache is opened lazily from
// the environment: CHOIR_TTS_CMD and friends (speechcache.SynthesizerFromEnv).
func (h *APIHandler) SetSpeechCache(c *speechcache.Cache) {
	h.thinMu.Lock()
	defer h.thinMu.Unlock()
	h.thinCache, h.thinCacheErr = c, nil
}

func (h *APIHandler) speechCache() (*speechcache.Cache, error) {
	h.thinMu.Lock()
	defer h.thinMu.Unlock()
	if h.thinCache != nil || h.thinCacheErr != nil {
		return h.thinCache, h.thinCacheErr
	}
	synth, err := speechcache.SynthesizerFromEnv(os.Getenv)
	if err != nil {
		// Every speech request is a 503 until the host is fixed; say why once.
		log.Printf("autoradio thin: speech synthesis is not configured correctly: %v", err)
	}
	dir := filepath.Join(os.TempDir(), "choir-autoradio-speech")
	if h.rt != nil {
		if p := h.rt.cfg.StorePath; p != "" {
			dir = filepath.Join(filepath.Dir(p), "autoradio-speech")
		} else if id := h.rt.cfg.ComputerID; id != "" {
			dir = filepath.Join(os.TempDir(), "choir-autoradio-speech-"+id)
		}
	}
	c, cerr := speechcache.New(speechcache.Options{Dir: dir, Synth: synth, MaxTextBytes: runsheet.MaxTextBytes})
	if cerr != nil {
		log.Printf("autoradio thin: opening the speech cache %s: %v", dir, cerr)
		h.thinCacheErr = errors.Join(errThinNoCache, cerr)
		return nil, h.thinCacheErr
	}
	h.thinCache = c
	return c, nil
}

// speechAvailable is whether this host can make speech now. A cache that cannot
// open, or a synthesiser that is unavailable, cannot.
func (h *APIHandler) speechInfo() ThinSpeech {
	c, err := h.speechCache()
	if err != nil {
		return ThinSpeech{}
	}
	if _, none := c.Synth().(speechcache.Unavailable); none {
		return ThinSpeech{}
	}
	f := c.Synth().Format()
	return ThinSpeech{Available: true, Format: string(f), ContentType: f.ContentType()}
}

// ---- the sheet ----

// thinSheet reads the owner's sheet for a thin route: the method and sign-in
// are checked first, so a stranger learns nothing about what exists.
func (h *APIHandler) thinSheet(w http.ResponseWriter, r *http.Request) (ownerID string, s runsheet.RunSheet, ok bool) {
	ownerID, ok = h.sheetOwner(w, r, http.MethodGet)
	if !ok {
		return "", s, false
	}
	return h.thinSheetOf(w, r, ownerID)
}

func (h *APIHandler) thinSheetOf(w http.ResponseWriter, r *http.Request, ownerID string) (string, runsheet.RunSheet, bool) {
	for attempt := 0; attempt < 3; attempt++ {
		ls, ok := h.sheetServe(w, r.Context(), ownerID)
		if !ok {
			return "", runsheet.RunSheet{}, false
		}
		ls.mu.Lock()
		gone := ls.evicted
		s := wireSheet(ls.sheet)
		ls.mu.Unlock()
		if !gone {
			return ownerID, s, true
		}
	}
	writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: "the run sheet is being rebuilt; try again"})
	return "", runsheet.RunSheet{}, false
}

// thinIntParam reads an optional whole number in [min, +inf); absent is def.
// The caller clamps the top.
func thinIntParam(q url.Values, name string, def, min int) (int, error) {
	v := q.Get(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < min {
		return 0, fmt.Errorf("%s must be a whole number of at least %d", name, min)
	}
	return n, nil
}

// thinETag is a weak validator of what a response is made of: the owner, the
// route and its parameters, the sheet's version and epoch, and whether speech
// can be made. It never carries across owners.
func thinETag(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return `W/"thin-` + hex.EncodeToString(sum[:12]) + `"`
}

func thinNotModified(r *http.Request, etag string) bool {
	for _, c := range strings.Split(r.Header.Get("If-None-Match"), ",") {
		c = strings.TrimSpace(c)
		if c == "*" || c == etag || strings.TrimPrefix(c, "W/") == strings.TrimPrefix(etag, "W/") {
			return true
		}
	}
	return false
}

// thinWriteJSON writes the response build(keep) makes, with the most queue
// entries (at most keep) that fit thinMaxBytes. build is the one place that
// says the cut (truncated, next_after).
func thinWriteJSON(w http.ResponseWriter, etag string, keep int, build func(keep int) any) {
	var body []byte
	for {
		b, err := json.Marshal(build(keep))
		if err != nil {
			writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "could not encode the response"})
			return
		}
		body = b
		if len(body) <= thinMaxBytes || keep == 0 {
			break
		}
		keep--
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("ETag", etag)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// ---- GET /api/autoradio/thin/programme ----

// HandleAutoradioThinProgramme is GET /api/autoradio/thin/programme.
func (h *APIHandler) HandleAutoradioThinProgramme(w http.ResponseWriter, r *http.Request) {
	ownerID, s, ok := h.thinSheet(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	ahead, err := thinIntParam(q, "ahead", thinAheadDefault, 1)
	if err != nil {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	recent, err := thinIntParam(q, "recent", thinRecentMax, 0)
	if err != nil {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	ahead, recent = min(ahead, thinAheadMax), min(recent, thinRecentMax)

	speech := h.speechInfo()
	etag := thinETag("programme", ownerID, strconv.FormatInt(s.Version, 10), strconv.FormatInt(s.SheetEpoch, 10),
		strconv.Itoa(ahead), strconv.Itoa(recent), strconv.FormatBool(speech.Available))
	if thinNotModified(r, etag) {
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}

	var onAir *ThinEntry
	var all, heard []ThinEntry
	for _, e := range s.Entries {
		switch e.State {
		case runsheet.StateOnAir:
			te := thinEntryOf(e, speech.Available)
			onAir = &te
		case runsheet.StateAhead:
			all = append(all, thinEntryOf(e, speech.Available))
		case runsheet.StateHeard, runsheet.StateSkipped:
			heard = append(heard, thinEntryOf(e, speech.Available))
		}
	}
	if len(heard) > recent {
		heard = heard[len(heard)-recent:]
	}
	total := len(all)
	want := min(ahead, total)
	generated := time.Now().UTC().Format(time.RFC3339)

	build := func(keep int) any {
		p := ThinProgramme{
			Version: s.Version, SheetEpoch: s.SheetEpoch, GeneratedAt: generated, PositionSeconds: s.PositionSeconds,
			OnAir: onAir, Queue: all[:keep], QueueTotal: total, Recent: heard, Speech: speech,
			Limits:    ThinLimits{MaxBytes: thinMaxBytes, MaxAhead: thinAheadMax, MaxRecent: thinRecentMax, SpeechTextMaxBytes: runsheet.MaxTextBytes},
			Truncated: keep < total,
		}
		if keep < total && keep > 0 {
			p.NextAfter = all[keep-1].ID
		}
		if p.Queue == nil {
			p.Queue = []ThinEntry{}
		}
		if p.Recent == nil {
			p.Recent = []ThinEntry{}
		}
		return p
	}
	thinWriteJSON(w, etag, want, build)
}

// ---- GET /api/autoradio/thin/queue ----

// HandleAutoradioThinQueue is GET /api/autoradio/thin/queue?after=<entry>&limit=<n>.
func (h *APIHandler) HandleAutoradioThinQueue(w http.ResponseWriter, r *http.Request) {
	ownerID, s, ok := h.thinSheet(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	limit, err := thinIntParam(q, "limit", thinAheadDefault, 1)
	if err != nil {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	limit = min(limit, thinAheadMax)
	after := q.Get("after")
	if after != "" && !thinEntryIDRe.MatchString(after) {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "after must be an entry id"})
		return
	}

	speech := h.speechInfo()
	var ahead []runsheet.Entry
	for _, e := range s.Entries {
		if e.State == runsheet.StateAhead {
			ahead = append(ahead, e)
		}
	}
	start := 0
	if after != "" {
		start = -1
		for i, e := range ahead {
			if e.ID == after {
				start = i + 1
				break
			}
		}
		if start < 0 {
			// Played, removed or never there: the client takes the programme again.
			writeAPIJSON(w, http.StatusNotFound, apiError{Error: "after is not in the queue; fetch the programme again"})
			return
		}
	}
	etag := thinETag("queue", ownerID, strconv.FormatInt(s.Version, 10), strconv.FormatInt(s.SheetEpoch, 10),
		strconv.Itoa(limit), after, strconv.FormatBool(speech.Available))
	if thinNotModified(r, etag) {
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	page := ahead[start:min(start+limit, len(ahead))]
	entries := make([]ThinEntry, len(page))
	for i, e := range page {
		entries[i] = thinEntryOf(e, speech.Available)
	}
	build := func(keep int) any {
		b := thinQueue{Version: s.Version, SheetEpoch: s.SheetEpoch, Queue: entries[:keep], QueueTotal: len(ahead)}
		if start+keep < len(ahead) && keep > 0 {
			b.NextAfter = entries[keep-1].ID
		}
		b.Truncated = start+keep < len(ahead)
		return b
	}
	thinWriteJSON(w, etag, len(entries), build)
}

// ---- GET /api/autoradio/thin/speech/{entry} ----

// thinState is the handler's speech cache, opened on first use. APIHandler
// embeds it.
type thinState struct {
	thinMu       sync.Mutex
	thinCache    *speechcache.Cache
	thinCacheErr error
}

// HandleAutoradioThinSpeech is GET, HEAD /api/autoradio/thin/speech/{entry}.
func (h *APIHandler) HandleAutoradioThinSpeech(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeAPIJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	ownerID, err := authenticateUser(r)
	if err != nil {
		writeAPIJSON(w, http.StatusUnauthorized, apiError{Error: "authentication required"})
		return
	}
	if h.rt == nil {
		writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: "the runtime is not ready"})
		return
	}
	id := strings.TrimPrefix(r.URL.Path, thinSpeechPrefix)
	if !thinEntryIDRe.MatchString(id) {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "the entry id is 1 to 64 characters of letters, digits and _ . -"})
		return
	}
	_, s, ok := h.thinSheetOf(w, r, ownerID)
	if !ok {
		return
	}
	var entry *runsheet.Entry
	for i := range s.Entries {
		if s.Entries[i].ID == id {
			entry = &s.Entries[i]
			break
		}
	}
	// The sheet is this owner's: another owner's entry id is simply absent here.
	if entry == nil || strings.TrimSpace(entry.Text) == "" {
		writeAPIJSON(w, http.StatusNotFound, apiError{Error: "no spoken entry with that id"})
		return
	}

	cache, err := h.speechCache()
	if err != nil {
		writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: speechcache.ErrUnavailable.Error()})
		return
	}
	var key speechcache.Key
	if thinSpeechPublic(*entry) {
		key = cache.PublicKey(entry.Text)
	} else if key, err = cache.PrivateKey(ownerID, entry.Text); err != nil {
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "could not address the audio"})
		return
	}

	audio, err := cache.Get(r.Context(), key, entry.Text)
	switch {
	case err == nil:
	case errors.Is(err, speechcache.ErrUnavailable):
		writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: speechcache.ErrUnavailable.Error()})
		return
	case errors.Is(err, speechcache.ErrTextTooLarge):
		writeAPIJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: speechcache.ErrTextTooLarge.Error()})
		return
	case errors.Is(err, speechcache.ErrEmptyText):
		writeAPIJSON(w, http.StatusNotFound, apiError{Error: "no spoken entry with that id"})
		return
	case r.Context().Err() != nil:
		return // the client went away
	default:
		// The engine's own words are in the log, never on the wire.
		log.Printf("autoradio thin: speech for entry %s of %s: %v", id, ownerID, err)
		writeAPIJSON(w, http.StatusBadGateway, apiError{Error: "speech synthesis failed"})
		return
	}
	defer audio.Close()

	hd := w.Header()
	hd.Set("Content-Type", audio.ContentType)
	hd.Set("ETag", audio.ETag)
	hd.Set("X-Content-Type-Options", "nosniff")
	if audio.Scope == speechcache.ScopePublic {
		hd.Set("Cache-Control", "public, max-age=86400")
	} else {
		hd.Set("Cache-Control", "private, max-age=3600")
	}
	if audio.Hit {
		hd.Set("X-Speech-Cache", "hit")
	} else {
		hd.Set("X-Speech-Cache", "miss")
	}
	// ServeContent answers Range, If-Range, If-None-Match and HEAD, and sets
	// Accept-Ranges and Content-Length.
	http.ServeContent(w, r, "", audio.ModTime, audio.File)
}
