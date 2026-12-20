// Package speechcache is the server-side speech/audio cache of the Autoradio
// thin-client API (K17 station S2, docs/reference/autoradio-thin-client.md).
//
// It does two things and nothing else: it asks a pluggable Synthesizer for
// audio, and it keeps the answer, content-addressed, so the same words in the
// same voice are made once.
//
// # The privacy wall (K20 C2)
//
// A Key is either public or private, and the type makes the difference
// impossible to forget:
//
//   - A public key is the hash of (scope "public", engine, voice, format,
//     text). It has no owner. Its audio lives under <dir>/public and may be
//     served to anyone who can name the same text: a published Autopaper
//     story, a shared (non-personalised) programme segment. This is the
//     `tts_pub` class of docs/design/autocapital-compute-credits-and-source-matching-2026-12-20.md.
//   - A private key is the hash of (scope "private", owner, engine, voice,
//     format, text). Its audio lives under <dir>/private/<owner hash> and
//     is reachable only through a private key built with the same owner. A
//     personalised DJ line (one that uses what the desk learned about a
//     listener) is always private.
//
// A Key has unexported fields and only two constructors; the zero Key is
// refused everywhere. The cache never looks up one scope under another's
// key, never copies between them, and refuses text that does not hash to the
// key it is stored under (so private words cannot be filed under a public key
// built from other words). Eviction is per namespace, so public churn cannot
// evict a private entry and one owner's writes cannot evict another's.
//
// # Bounds
//
// Text is bounded (default MaxTextBytes). A synthesis that fails, times out,
// returns more than its output bound, or returns bytes that are not audio of
// the declared format leaves no file behind and is not remembered. Concurrent
// identical requests are one synthesis (singleflight).
package speechcache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors. ErrUnavailable's text is the wire message of the 503.
var (
	ErrUnavailable    = errors.New("speech synthesis unavailable")
	ErrTextTooLarge   = errors.New("speech text too large")
	ErrEmptyText      = errors.New("speech text is empty")
	ErrInvalidKey     = errors.New("invalid speech cache key")
	ErrKeyMismatch    = errors.New("speech text does not match its cache key")
	ErrBadAudio       = errors.New("synthesiser did not return audio")
	ErrOutputTooLarge = errors.New("synthesiser output too large")
	ErrBadVoice       = errors.New("invalid voice")
)

// Defaults. MaxTextBytes equals the run sheet's entry text bound
// (runsheet.MaxTextBytes), so every entry the desk can place can be spoken.
// The byte bounds per namespace are the disk a namespace may hold; they are
// bounds on what strangers and a long-running listener can accumulate, not a
// limit on model calls.
const (
	DefaultMaxTextBytes   = 8 * 1024
	DefaultPublicMaxBytes = 512 << 20
	// DefaultPrivateMaxBytes is per owner.
	DefaultPrivateMaxBytes = 256 << 20
)

// Scope is the namespace of a key.
type Scope string

const (
	ScopePublic  Scope = "public"
	ScopePrivate Scope = "private"
)

// Format is an audio container the cache serves.
type Format string

const (
	FormatWAV Format = "wav"
	FormatMP3 Format = "mp3"
	FormatOGG Format = "ogg"
)

// ParseFormat reads a format name.
func ParseFormat(s string) (Format, bool) {
	switch f := Format(strings.ToLower(strings.TrimSpace(s))); f {
	case FormatWAV, FormatMP3, FormatOGG:
		return f, true
	}
	return "", false
}

// ContentType is the media type of the format.
func (f Format) ContentType() string {
	switch f {
	case FormatMP3:
		return "audio/mpeg"
	case FormatOGG:
		return "audio/ogg"
	}
	return "audio/wav"
}

// magicOK is the check that the bytes are audio of the declared format and
// not, say, an error page a misconfigured engine wrote to stdout.
func (f Format) magicOK(b []byte) bool {
	switch f {
	case FormatWAV:
		return len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE"
	case FormatOGG:
		return len(b) >= 4 && string(b[:4]) == "OggS"
	case FormatMP3:
		return len(b) >= 3 && (string(b[:3]) == "ID3" || (b[0] == 0xFF && b[1]&0xE0 == 0xE0))
	}
	return false
}

// Request is one synthesis.
type Request struct {
	Text   string
	Voice  string
	Format Format
}

// Synthesizer makes audio from text. Implementations: CommandSynthesizer (a
// configured local engine), Unavailable (none configured), and later a
// tts_pub pool worker or a Piper/Kokoro service, behind the same interface.
type Synthesizer interface {
	// Engine names the engine and its build; it is part of every key, so a
	// new engine never answers from an old one's audio.
	Engine() string
	DefaultVoice() string
	Format() Format
	Synthesize(ctx context.Context, r Request) ([]byte, error)
}

// Unavailable is the synthesiser of a host with none configured. It never
// returns audio.
type Unavailable struct{}

func (Unavailable) Engine() string       { return "unavailable" }
func (Unavailable) DefaultVoice() string { return "" }
func (Unavailable) Format() Format       { return FormatWAV }
func (Unavailable) Synthesize(context.Context, Request) ([]byte, error) {
	return nil, ErrUnavailable
}

// Key addresses one stored audio. The zero Key is invalid.
type Key struct {
	scope   Scope
	owner   string
	engine  string
	voice   string
	format  Format
	textSHA string
	id      string
}

func textHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func (k Key) valid() bool {
	switch k.scope {
	case ScopePublic:
		return k.owner == "" && k.id != ""
	case ScopePrivate:
		return k.owner != "" && k.id != ""
	}
	return false
}

// Scope is public or private.
func (k Key) Scope() Scope { return k.scope }

// Owner is the owner of a private key; empty for a public one.
func (k Key) Owner() string { return k.owner }

// ID is the content address: a hex SHA-256 of the scope, the owner (private
// only), the engine, the voice, the format and the hash of the text.
func (k Key) ID() string { return k.id }

func newKey(scope Scope, owner, engine, voice string, format Format, text string) Key {
	k := Key{scope: scope, owner: owner, engine: engine, voice: voice, format: format, textSHA: textHash(text)}
	h := sha256.New()
	// Length-prefixed fields: no two different tuples share an encoding.
	for _, f := range []string{"choir-speech-v1", string(scope), owner, engine, voice, string(format), k.textSHA} {
		fmt.Fprintf(h, "%d:%s;", len(f), f)
	}
	k.id = hex.EncodeToString(h.Sum(nil))
	return k
}

// Options configure a Cache.
type Options struct {
	Dir   string
	Synth Synthesizer // nil is Unavailable
	// MaxTextBytes bounds one request's text (default DefaultMaxTextBytes).
	MaxTextBytes int
	// PublicMaxBytes bounds the public namespace; PrivateMaxBytes bounds each
	// owner's. Zero means the defaults.
	PublicMaxBytes  int64
	PrivateMaxBytes int64
}

// Cache is the content-addressed store.
type Cache struct {
	dir      string
	synth    Synthesizer
	maxText  int
	pubMax   int64
	privMax  int64
	mu       sync.Mutex
	inflight map[string]*flight
	evictMu  sync.Mutex
}

type flight struct {
	done chan struct{}
	err  error
}

// New opens (and creates) the cache directory, and removes the temp files a
// crash left behind.
func New(o Options) (*Cache, error) {
	if strings.TrimSpace(o.Dir) == "" {
		return nil, errors.New("speechcache: Dir is required")
	}
	c := &Cache{dir: o.Dir, synth: o.Synth, maxText: o.MaxTextBytes, pubMax: o.PublicMaxBytes, privMax: o.PrivateMaxBytes, inflight: map[string]*flight{}}
	if c.synth == nil {
		c.synth = Unavailable{}
	}
	if c.maxText <= 0 {
		c.maxText = DefaultMaxTextBytes
	}
	if c.pubMax <= 0 {
		c.pubMax = DefaultPublicMaxBytes
	}
	if c.privMax <= 0 {
		c.privMax = DefaultPrivateMaxBytes
	}
	for _, d := range []string{filepath.Join(o.Dir, "public"), filepath.Join(o.Dir, "private")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, fmt.Errorf("speechcache: %w", err)
		}
	}
	// A restart starts no work: temp files of an earlier process are
	// partial writes and are removed, never served.
	_ = filepath.Walk(o.Dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasPrefix(info.Name(), ".tmp-") {
			_ = os.Remove(p)
		}
		return nil
	})
	return c, nil
}

// Dir is the cache's directory.
func (c *Cache) Dir() string { return c.dir }

// Synth is the cache's synthesiser.
func (c *Cache) Synth() Synthesizer { return c.synth }

// MaxTextBytes is the bound on one request's text.
func (c *Cache) MaxTextBytes() int { return c.maxText }

// PublicKey is the key of text in the shared namespace. Only text that is
// itself public (a published story, a shared segment) may be given to it.
func (c *Cache) PublicKey(text string) Key {
	return newKey(ScopePublic, "", c.synth.Engine(), c.synth.DefaultVoice(), c.synth.Format(), text)
}

// PrivateKey is the key of text in one owner's namespace.
func (c *Cache) PrivateKey(ownerID, text string) (Key, error) {
	if strings.TrimSpace(ownerID) == "" {
		return Key{}, fmt.Errorf("%w: a private key needs an owner", ErrInvalidKey)
	}
	return newKey(ScopePrivate, ownerID, c.synth.Engine(), c.synth.DefaultVoice(), c.synth.Format(), text), nil
}

// namespace is the directory a key's scope lives in.
func (c *Cache) namespace(k Key) string {
	if k.scope == ScopePrivate {
		sum := sha256.Sum256([]byte(k.owner))
		return filepath.Join(c.dir, "private", hex.EncodeToString(sum[:16]))
	}
	return filepath.Join(c.dir, "public")
}

func (c *Cache) shard(k Key) string { return filepath.Join(c.namespace(k), k.id[:2]) }

// Audio is an open cached audio. The caller closes it.
type Audio struct {
	File        *os.File
	Size        int64
	ModTime     time.Time
	ETag        string // strong, quoted; the hash of the stored bytes
	ContentType string
	Scope       Scope
	// Hit is true when the audio was already stored.
	Hit bool
}

// Close closes the file.
func (a *Audio) Close() error { return a.File.Close() }

func (c *Cache) maxFor(k Key) int64 {
	if k.scope == ScopePrivate {
		return c.privMax
	}
	return c.pubMax
}

// stored file name: <id>.<content hash, 32 hex>.<format>
func parseStored(name, id string) (contentHash string, f Format, ok bool) {
	rest, found := strings.CutPrefix(name, id+".")
	if !found {
		return "", "", false
	}
	h, ext, found := strings.Cut(rest, ".")
	if !found || len(h) != 32 {
		return "", "", false
	}
	f, ok = ParseFormat(ext)
	return h, f, ok
}

// Lookup opens the stored audio of a key. It never synthesises and never
// consults another scope.
func (c *Cache) Lookup(k Key) (*Audio, bool) {
	if !k.valid() {
		return nil, false
	}
	entries, err := os.ReadDir(c.shard(k))
	if err != nil {
		return nil, false
	}
	var best *Audio
	for _, e := range entries {
		hash, f, ok := parseStored(e.Name(), k.id)
		if !ok {
			continue
		}
		file, err := os.Open(filepath.Join(c.shard(k), e.Name()))
		if err != nil {
			continue
		}
		st, err := file.Stat()
		if err != nil || st.Size() == 0 {
			file.Close()
			continue
		}
		a := &Audio{File: file, Size: st.Size(), ModTime: st.ModTime(), ETag: `"` + hash + `"`, ContentType: f.ContentType(), Scope: k.scope, Hit: true}
		if best == nil || a.ModTime.After(best.ModTime) {
			if best != nil {
				best.Close()
			}
			best = a
		} else {
			file.Close()
		}
	}
	if best == nil {
		return nil, false
	}
	// A hit is a use: the file's mtime is its recency for eviction. The Audio
	// keeps the mtime it had, so Last-Modified does not move with every read.
	now := time.Now()
	_ = os.Chtimes(best.File.Name(), now, now)
	return best, true
}

// Get returns the audio of text under key, synthesising it when it is not
// stored. Concurrent calls for one key run one synthesis. text must hash to
// the key's text hash.
func (c *Cache) Get(ctx context.Context, k Key, text string) (*Audio, error) {
	if !k.valid() {
		return nil, ErrInvalidKey
	}
	if k.textSHA != textHash(text) {
		return nil, ErrKeyMismatch
	}
	if strings.TrimSpace(text) == "" {
		return nil, ErrEmptyText
	}
	if len(text) > c.maxText {
		return nil, fmt.Errorf("%w: %d bytes, the bound is %d", ErrTextTooLarge, len(text), c.maxText)
	}
	if a, ok := c.Lookup(k); ok {
		return a, nil
	}
	if _, unavailable := c.synth.(Unavailable); unavailable {
		return nil, ErrUnavailable
	}

	c.mu.Lock()
	f, running := c.inflight[k.id]
	if !running {
		f = &flight{done: make(chan struct{})}
		c.inflight[k.id] = f
		// The synthesis outlives the caller that started it: others wait on it.
		go func() {
			f.err = c.synthesize(context.WithoutCancel(ctx), k, text)
			c.mu.Lock()
			delete(c.inflight, k.id)
			c.mu.Unlock()
			close(f.done)
		}()
	}
	c.mu.Unlock()

	select {
	case <-f.done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if f.err != nil {
		return nil, f.err
	}
	a, ok := c.Lookup(k)
	if !ok {
		return nil, errors.New("speechcache: stored audio vanished (evicted while serving)")
	}
	a.Hit = false
	return a, nil
}

func (c *Cache) synthesize(ctx context.Context, k Key, text string) error {
	format := c.synth.Format()
	// A second look under the flight: a request that missed just before another
	// flight finished must not synthesise again.
	if a, ok := c.Lookup(k); ok {
		a.Close()
		return nil
	}
	audio, err := c.synth.Synthesize(ctx, Request{Text: text, Voice: c.synth.DefaultVoice(), Format: format})
	if err != nil {
		return err
	}
	if len(audio) == 0 || !format.magicOK(audio) {
		return ErrBadAudio
	}
	sum := sha256.Sum256(audio)
	contentHash := hex.EncodeToString(sum[:16])
	shard := c.shard(k)
	if err := os.MkdirAll(shard, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(shard, ".tmp-")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_, werr := io.Copy(tmp, bytes.NewReader(audio))
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmpName)
		return errors.Join(werr, cerr)
	}
	final := filepath.Join(shard, k.id+"."+contentHash+"."+string(format))
	if err := os.Rename(tmpName, final); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	c.evict(k, final)
	return nil
}

// evict removes the oldest-used files of the key's namespace until it fits its
// bound; the file just written is never removed.
func (c *Cache) evict(k Key, keep string) {
	c.evictMu.Lock()
	defer c.evictMu.Unlock()
	type item struct {
		path string
		size int64
		at   time.Time
	}
	var items []item
	var total int64
	_ = filepath.Walk(c.namespace(k), func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || strings.HasPrefix(info.Name(), ".tmp-") {
			return nil
		}
		items = append(items, item{p, info.Size(), info.ModTime()})
		total += info.Size()
		return nil
	})
	max := c.maxFor(k)
	if total <= max {
		return
	}
	sort.Slice(items, func(i, j int) bool { return items[i].at.Before(items[j].at) })
	for _, it := range items {
		if total <= max {
			break
		}
		if it.path == keep {
			continue
		}
		if os.Remove(it.path) == nil {
			total -= it.size
		}
	}
}
