package speechcache

// K17 S2 failure list, written before the code:
//
//	F1  a private (owner-scoped) key collides with another owner's key or with
//	    the public key for the same text, or its audio is reachable from a
//	    public or another owner's lookup (the K20 privacy wall);
//	F2  a public key can carry an owner, or a private key can be built without
//	    one, or the zero Key is accepted;
//	F3  an identical text, voice and format is synthesised twice (a cache miss
//	    after a hit), or N concurrent identical requests run N syntheses;
//	F4  an unconfigured synthesiser fakes audio, writes a cache file, or panics;
//	F5  text over the bound is synthesised; empty text is;
//	F6  a synthesiser that fails, or returns bytes that are not audio, leaves a
//	    cache file or a temp file behind;
//	F7  the cache grows without bound (eviction), or evicts the entry it has
//	    just written, or one owner's writes evict another owner's audio;
//	F8  a command synthesiser goes through a shell, runs past its timeout,
//	    returns more than its output bound, or hands the child the parent's
//	    environment;
//	F9  a restart (a fresh Cache over the same directory) misses a stored
//	    entry, or serves a half-written one.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// wavBytes is a minimal RIFF/WAVE header plus n payload bytes: what the
// magic-number check accepts as wav.
func wavBytes(tag string, n int) []byte {
	b := []byte("RIFF\x00\x00\x00\x00WAVEfmt ")
	b = append(b, []byte(tag)...)
	for len(b) < 16+n {
		b = append(b, 0)
	}
	return b
}

type stubSynth struct {
	calls   atomic.Int64
	delay   time.Duration
	err     error
	payload func(Request) []byte
	engine  string
}

func (s *stubSynth) Engine() string {
	if s.engine != "" {
		return s.engine
	}
	return "stub-v1"
}
func (s *stubSynth) DefaultVoice() string { return "v0" }
func (s *stubSynth) Format() Format       { return FormatWAV }
func (s *stubSynth) Synthesize(ctx context.Context, r Request) ([]byte, error) {
	s.calls.Add(1)
	if s.delay > 0 {
		select {
		case <-time.After(s.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if s.err != nil {
		return nil, s.err
	}
	if s.payload != nil {
		return s.payload(r), nil
	}
	return wavBytes(r.Text, 64), nil
}

func newCache(t *testing.T, s Synthesizer, mut ...func(*Options)) *Cache {
	t.Helper()
	o := Options{Dir: t.TempDir(), Synth: s}
	for _, m := range mut {
		m(&o)
	}
	c, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func mustPrivate(t *testing.T, c *Cache, owner, text string) Key {
	t.Helper()
	k, err := c.PrivateKey(owner, text)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func readAll(t *testing.T, a *Audio) []byte {
	t.Helper()
	defer a.Close()
	var b bytes.Buffer
	if _, err := b.ReadFrom(a.File); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func filesUnder(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// F1: the privacy wall.
func TestSpeechCachePrivateNeverCollidesWithPublicOrAnotherOwner(t *testing.T) {
	syn := &stubSynth{}
	c := newCache(t, syn)
	const text = "Good morning. Here is what you liked yesterday."

	pub := c.PublicKey(text)
	alice := mustPrivate(t, c, "alice", text)
	bob := mustPrivate(t, c, "bob", text)
	if pub.ID() == alice.ID() || pub.ID() == bob.ID() || alice.ID() == bob.ID() {
		t.Fatalf("ids collide: pub=%s alice=%s bob=%s", pub.ID(), alice.ID(), bob.ID())
	}

	a, err := c.Get(context.Background(), alice, text)
	if err != nil {
		t.Fatal(err)
	}
	if a.Scope != ScopePrivate {
		t.Fatalf("scope = %s", a.Scope)
	}
	a.Close()

	if got, ok := c.Lookup(pub); ok {
		got.Close()
		t.Fatal("alice's private line is readable through the public key")
	}
	if got, ok := c.Lookup(bob); ok {
		got.Close()
		t.Fatal("alice's private line is readable by bob")
	}
	// A real lookup by alice hits.
	if got, ok := c.Lookup(alice); !ok {
		t.Fatal("alice's own lookup misses")
	} else {
		got.Close()
	}
	// Bob and the public namespace synthesise their own: the cache never
	// answered one from the other.
	before := syn.calls.Load()
	for _, k := range []Key{pub, bob} {
		got, err := c.Get(context.Background(), k, text)
		if err != nil {
			t.Fatal(err)
		}
		got.Close()
	}
	if n := syn.calls.Load() - before; n != 2 {
		t.Fatalf("synth calls for bob and public = %d, want 2 (no cross-scope hit)", n)
	}

	// Physically: alice's file is under private/ only, never under public/.
	for _, f := range filesUnder(t, filepath.Join(c.dir, "public")) {
		if strings.Contains(f, alice.ID()) {
			t.Fatalf("private id %s found under the public namespace: %s", alice.ID(), f)
		}
	}
	if len(filesUnder(t, filepath.Join(c.dir, "private"))) != 2 {
		t.Fatalf("private files = %v, want alice's and bob's", filesUnder(t, filepath.Join(c.dir, "private")))
	}
	if len(filesUnder(t, filepath.Join(c.dir, "public"))) != 1 {
		t.Fatalf("public files = %v, want one", filesUnder(t, filepath.Join(c.dir, "public")))
	}
}

// F2: keys by type.
func TestSpeechCacheKeysAreTyped(t *testing.T) {
	c := newCache(t, &stubSynth{})
	if _, err := c.PrivateKey("", "x"); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("empty owner err = %v, want ErrInvalidKey", err)
	}
	if _, err := c.PrivateKey("   ", "x"); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("blank owner err = %v", err)
	}
	var zero Key
	if _, ok := c.Lookup(zero); ok {
		t.Fatal("the zero key hit")
	}
	if _, err := c.Get(context.Background(), zero, "x"); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("zero key Get err = %v", err)
	}
	// The public key carries no owner: PublicKey has no owner parameter, and
	// its scope and owner read back as such.
	pk := c.PublicKey("x")
	if pk.Scope() != ScopePublic || pk.Owner() != "" {
		t.Fatalf("public key = scope %s owner %q", pk.Scope(), pk.Owner())
	}
	// The key is the text's hash: a text that does not match the key is refused
	// (private words can never be stored under a public key built from other words).
	if _, err := c.Get(context.Background(), pk, "different words"); !errors.Is(err, ErrKeyMismatch) {
		t.Fatalf("mismatched text err = %v, want ErrKeyMismatch", err)
	}
	// Same key twice is the same id; the engine is part of it.
	if c.PublicKey("x").ID() != pk.ID() {
		t.Fatal("a key is not deterministic")
	}
	other := newCache(t, &stubSynth{engine: "other-engine"})
	if other.PublicKey("x").ID() == pk.ID() {
		t.Fatal("the engine is not part of the key")
	}
}

// F3: hit/miss and singleflight.
func TestSpeechCacheHitMissAndSingleflight(t *testing.T) {
	syn := &stubSynth{delay: 80 * time.Millisecond}
	c := newCache(t, syn)
	const text = "A public story, read once."
	pub := c.PublicKey(text)

	var wg sync.WaitGroup
	etags := make([]string, 8)
	for i := range etags {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a, err := c.Get(context.Background(), pub, text)
			if err != nil {
				t.Error(err)
				return
			}
			etags[i] = a.ETag
			a.Close()
		}()
	}
	wg.Wait()
	if n := syn.calls.Load(); n != 1 {
		t.Fatalf("8 concurrent identical requests ran %d syntheses, want 1", n)
	}
	for _, e := range etags {
		if e == "" || e != etags[0] {
			t.Fatalf("etags differ or are empty: %v", etags)
		}
	}
	a, err := c.Get(context.Background(), pub, text)
	if err != nil {
		t.Fatal(err)
	}
	if !a.Hit {
		t.Fatal("second Get was not a hit")
	}
	a.Close()
	if n := syn.calls.Load(); n != 1 {
		t.Fatalf("a hit synthesised again: %d calls", n)
	}
	if !strings.HasPrefix(a.ETag, `"`) || !strings.HasSuffix(a.ETag, `"`) || a.ContentType != "audio/wav" || a.Size <= 0 {
		t.Fatalf("audio metadata = %+v", a)
	}
}

// A waiter that leaves does not cancel the synthesis for the others.
func TestSpeechCacheWaiterCancelDoesNotCancelFlight(t *testing.T) {
	syn := &stubSynth{delay: 80 * time.Millisecond}
	c := newCache(t, syn)
	k := c.PublicKey("slow")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := c.Get(ctx, k, "slow"); done <- err }()
	time.Sleep(10 * time.Millisecond)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled waiter err = %v", err)
	}
	a, err := c.Get(context.Background(), k, "slow")
	if err != nil {
		t.Fatal(err)
	}
	a.Close()
	if n := syn.calls.Load(); n != 1 {
		t.Fatalf("synth calls = %d, want 1", n)
	}
}

// F4: unconfigured.
func TestSpeechCacheUnconfiguredIsUnavailableAndWritesNothing(t *testing.T) {
	c := newCache(t, Unavailable{})
	for _, k := range []Key{c.PublicKey("hello"), mustPrivate(t, c, "o", "hello")} {
		if _, err := c.Get(context.Background(), k, "hello"); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("err = %v, want ErrUnavailable", err)
		}
	}
	if err := ErrUnavailable; err.Error() != "speech synthesis unavailable" {
		t.Fatalf("message = %q", err.Error())
	}
	if fs := filesUnder(t, c.dir); len(fs) != 0 {
		t.Fatalf("files written while unavailable: %v", fs)
	}
	// A nil synthesiser is the same.
	n, err := New(Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.Get(context.Background(), n.PublicKey("x"), "x"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("nil synth err = %v", err)
	}
}

// F5: bounds on text.
func TestSpeechCacheRefusesOversizedAndEmptyText(t *testing.T) {
	syn := &stubSynth{}
	c := newCache(t, syn, func(o *Options) { o.MaxTextBytes = 100 })
	big := strings.Repeat("a", 101)
	if _, err := c.Get(context.Background(), c.PublicKey(big), big); !errors.Is(err, ErrTextTooLarge) {
		t.Fatalf("oversized err = %v", err)
	}
	ok := strings.Repeat("a", 100)
	a, err := c.Get(context.Background(), c.PublicKey(ok), ok)
	if err != nil {
		t.Fatalf("text at the bound: %v", err)
	}
	a.Close()
	if _, err := c.Get(context.Background(), c.PublicKey("  \n"), "  \n"); !errors.Is(err, ErrEmptyText) {
		t.Fatalf("blank err = %v", err)
	}
	if n := syn.calls.Load(); n != 1 {
		t.Fatalf("refused texts reached the synthesiser: %d calls", n)
	}
}

// F6: failure leaves nothing.
func TestSpeechCacheFailureAndNonAudioLeaveNoFiles(t *testing.T) {
	boom := errors.New("engine crashed")
	c := newCache(t, &stubSynth{err: boom})
	if _, err := c.Get(context.Background(), c.PublicKey("x"), "x"); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if fs := filesUnder(t, c.dir); len(fs) != 0 {
		t.Fatalf("files after a failed synthesis: %v", fs)
	}
	// Bytes that are not audio (an error page on stdout) are never cached.
	bad := newCache(t, &stubSynth{payload: func(Request) []byte { return []byte("Traceback (most recent call last): oops") }})
	if _, err := bad.Get(context.Background(), bad.PublicKey("x"), "x"); !errors.Is(err, ErrBadAudio) {
		t.Fatalf("non-audio err = %v, want ErrBadAudio", err)
	}
	if fs := filesUnder(t, bad.dir); len(fs) != 0 {
		t.Fatalf("files after non-audio: %v", fs)
	}
	// A failure is not remembered: the next request tries again and can succeed.
	flaky := &stubSynth{err: boom}
	f := newCache(t, flaky)
	_, _ = f.Get(context.Background(), f.PublicKey("y"), "y")
	flaky.err = nil
	a, err := f.Get(context.Background(), f.PublicKey("y"), "y")
	if err != nil {
		t.Fatalf("retry after a failure: %v", err)
	}
	a.Close()
}

// F7: eviction.
func TestSpeechCacheEvictsOldestWithinNamespaceAndKeepsNewest(t *testing.T) {
	syn := &stubSynth{payload: func(r Request) []byte { return wavBytes(r.Text, 1000) }}
	c := newCache(t, syn, func(o *Options) { o.PublicMaxBytes = 2500; o.PrivateMaxBytes = 2500 })
	get := func(k Key, text string) {
		t.Helper()
		a, err := c.Get(context.Background(), k, text)
		if err != nil {
			t.Fatal(err)
		}
		a.Close()
		time.Sleep(15 * time.Millisecond) // mtime ordering
	}
	// One private entry for bob that public churn must not evict.
	bobK := mustPrivate(t, c, "bob", "bob's line")
	get(bobK, "bob's line")

	var keys []Key
	for i := 0; i < 5; i++ {
		text := fmt.Sprintf("public story %d", i)
		k := c.PublicKey(text)
		keys = append(keys, k)
		get(k, text)
	}
	if _, ok := c.Lookup(bobK); !ok {
		t.Fatal("public churn evicted bob's private entry")
	}
	var total int64
	for _, f := range filesUnder(t, filepath.Join(c.dir, "public")) {
		st, _ := os.Stat(f)
		total += st.Size()
	}
	if total > 2500 {
		t.Fatalf("public namespace holds %d bytes, bound 2500", total)
	}
	if a, ok := c.Lookup(keys[len(keys)-1]); !ok {
		t.Fatal("the newest entry was evicted")
	} else {
		a.Close()
	}
	if a, ok := c.Lookup(keys[0]); ok {
		a.Close()
		t.Fatal("the oldest entry survived")
	}
}

// F9: restart.
func TestSpeechCacheSurvivesRestartAndIgnoresPartialFiles(t *testing.T) {
	dir := t.TempDir()
	syn := &stubSynth{}
	c, err := New(Options{Dir: dir, Synth: syn})
	if err != nil {
		t.Fatal(err)
	}
	k := c.PublicKey("kept")
	a, err := c.Get(context.Background(), k, "kept")
	if err != nil {
		t.Fatal(err)
	}
	etag := a.ETag
	a.Close()

	// A crashed write leaves a temp file; a restart removes it and never serves it.
	stale := filepath.Join(dir, "public", ".tmp-crashed")
	if err := os.MkdirAll(filepath.Dir(stale), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	syn2 := &stubSynth{}
	c2, err := New(Options{Dir: dir, Synth: syn2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("the partial temp file survived a restart")
	}
	b, err := c2.Get(context.Background(), k, "kept")
	if err != nil {
		t.Fatal(err)
	}
	if !b.Hit || b.ETag != etag || syn2.calls.Load() != 0 {
		t.Fatalf("after restart: hit=%v etag %s vs %s calls=%d", b.Hit, b.ETag, etag, syn2.calls.Load())
	}
	b.Close()
}

// ---- command synthesiser ----

// TestMain makes this test binary its own fake TTS engine: re-executed with
// "--speechcache-helper <mode>" it behaves as the command the synthesiser runs.
// (The mode travels in argv because the synthesiser scrubs the environment.)
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "--speechcache-helper" {
		mode := os.Args[2]
		os.Args = append([]string{os.Args[0]}, os.Args[3:]...)
		os.Exit(helperEngine(mode))
	}
	os.Exit(m.Run())
}

func helperEngine(mode string) int {
	in, _ := readStdin()
	switch mode {
	case "stdout":
		os.Stdout.Write(wavBytes("said:"+in, 128))
		return 0
	case "argv":
		// echo argv and env as the "audio" so the test can read them back
		os.Stdout.Write(wavBytes(strings.Join(os.Args[1:], "|")+"#"+os.Getenv("CHOIR_TTS_VOICE")+"#"+os.Getenv("CHOIR_TTS_FORMAT")+"#"+os.Getenv("SECRET_PARENT_ENV"), 8))
		return 0
	case "outfile":
		for i, a := range os.Args {
			if a == "--out" && i+1 < len(os.Args) {
				_ = os.WriteFile(os.Args[i+1], wavBytes("file:"+in, 128), 0o600)
				return 0
			}
		}
		return 2
	case "fail":
		fmt.Fprint(os.Stderr, "model not found")
		// leave a partial output file too
		for i, a := range os.Args {
			if a == "--out" && i+1 < len(os.Args) {
				_ = os.WriteFile(os.Args[i+1], []byte("RIFF-partial"), 0o600)
			}
		}
		return 3
	case "huge":
		buf := make([]byte, 1<<20)
		copy(buf, "RIFF\x00\x00\x00\x00WAVE")
		for {
			if _, err := os.Stdout.Write(buf); err != nil {
				return 0
			}
		}
	case "sleep":
		time.Sleep(30 * time.Second)
		return 0
	case "empty":
		return 0
	}
	return 9
}

func readStdin() (string, error) {
	var b bytes.Buffer
	_, err := b.ReadFrom(os.Stdin)
	return b.String(), err
}

func helperArgv(mode string, extra ...string) []string {
	exe, _ := os.Executable()
	return append([]string{exe, "--speechcache-helper", mode}, extra...)
}

func cmdSynth(t *testing.T, mode string, argExtra []string, mut ...func(*CommandOptions)) *CommandSynthesizer {
	t.Helper()
	o := CommandOptions{Argv: helperArgv(mode, argExtra...), Voice: "amy", Format: FormatWAV, Timeout: 10 * time.Second, MaxOutputBytes: 1 << 20, Engine: "helper"}
	for _, m := range mut {
		m(&o)
	}
	s, err := NewCommandSynthesizer(o)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCommandSynthesizerStdinStdout(t *testing.T) {
	s := cmdSynth(t, "stdout", nil)
	out, err := s.Synthesize(context.Background(), Request{Text: "hello there", Voice: "amy", Format: FormatWAV})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("said:hello there")) {
		t.Fatalf("stdin did not reach the engine: %q", out)
	}
}

// F8: no shell, explicit argv, placeholders, scrubbed environment.
func TestCommandSynthesizerNoShellPlaceholdersAndScrubbedEnv(t *testing.T) {
	t.Setenv("SECRET_PARENT_ENV", "leaked")
	s := cmdSynth(t, "argv", []string{"--voice", "{voice}", "--fmt", "{format}", "; touch pwned"})
	// Text with shell metacharacters travels on stdin and never in argv.
	out, err := s.Synthesize(context.Background(), Request{Text: "$(touch pwned); `id` && echo hi", Voice: "amy", Format: FormatWAV})
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	if !strings.Contains(got, "--voice|amy|--fmt|wav|; touch pwned") {
		t.Fatalf("argv = %q", got)
	}
	if strings.Contains(got, "leaked") {
		t.Fatalf("the parent's environment reached the engine: %q", got)
	}
	if !strings.Contains(got, "#amy#wav#") {
		t.Fatalf("CHOIR_TTS_VOICE/FORMAT not set: %q", got)
	}
	if _, err := os.Stat("pwned"); err == nil {
		t.Fatal("a shell ran the text")
	}
	// An unsafe voice is refused before any process starts.
	if _, err := s.Synthesize(context.Background(), Request{Text: "x", Voice: "amy; rm -rf /", Format: FormatWAV}); !errors.Is(err, ErrBadVoice) {
		t.Fatalf("unsafe voice err = %v", err)
	}
}

func TestCommandSynthesizerOutFileAndCleanup(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	s := cmdSynth(t, "outfile", []string{"--out", "{out}"})
	out, err := s.Synthesize(context.Background(), Request{Text: "to a file", Voice: "amy", Format: FormatWAV})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("file:to a file")) {
		t.Fatalf("out = %q", out)
	}
	if fs := filesUnder(t, tmp); len(fs) != 0 {
		t.Fatalf("temp files left after success: %v", fs)
	}

	// A failing command: error carries no stderr to the caller's wire, and no
	// temp file (including the partial output) survives.
	f := cmdSynth(t, "fail", []string{"--out", "{out}"})
	_, err = f.Synthesize(context.Background(), Request{Text: "x", Voice: "amy", Format: FormatWAV})
	if err == nil {
		t.Fatal("a failing command succeeded")
	}
	if errors.Is(err, ErrUnavailable) {
		t.Fatal("a failing command is not 'unavailable'")
	}
	if fs := filesUnder(t, tmp); len(fs) != 0 {
		t.Fatalf("temp files left after a failure: %v", fs)
	}
	if entries, _ := os.ReadDir(tmp); len(entries) != 0 {
		t.Fatalf("temp dirs left after a failure: %v", entries)
	}
}

func TestCommandSynthesizerBoundsOutputAndTime(t *testing.T) {
	s := cmdSynth(t, "huge", nil, func(o *CommandOptions) { o.MaxOutputBytes = 64 << 10 })
	if _, err := s.Synthesize(context.Background(), Request{Text: "x", Voice: "amy", Format: FormatWAV}); !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("huge output err = %v, want ErrOutputTooLarge", err)
	}
	slow := cmdSynth(t, "sleep", nil, func(o *CommandOptions) { o.Timeout = 300 * time.Millisecond })
	start := time.Now()
	if _, err := slow.Synthesize(context.Background(), Request{Text: "x", Voice: "amy", Format: FormatWAV}); err == nil {
		t.Fatal("a command past its timeout succeeded")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("the timeout took %s", d)
	}
	empty := cmdSynth(t, "empty", nil)
	if _, err := empty.Synthesize(context.Background(), Request{Text: "x", Voice: "amy", Format: FormatWAV}); !errors.Is(err, ErrBadAudio) {
		t.Fatalf("empty output err = %v, want ErrBadAudio", err)
	}
}

func TestSynthesizerFromEnv(t *testing.T) {
	// Unconfigured: unavailable, never fake audio.
	s, err := SynthesizerFromEnv(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.(Unavailable); !ok {
		t.Fatalf("unconfigured synthesiser = %T", s)
	}
	exe, _ := os.Executable()
	env := map[string]string{"CHOIR_TTS_CMD": exe + " --voice {voice}", "CHOIR_TTS_VOICE": "kokoro-af", "CHOIR_TTS_FORMAT": "mp3", "CHOIR_TTS_ENGINE": "kokoro-1"}
	s, err = SynthesizerFromEnv(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if s.Engine() != "kokoro-1" || s.DefaultVoice() != "kokoro-af" || s.Format() != FormatMP3 {
		t.Fatalf("engine %q voice %q format %q", s.Engine(), s.DefaultVoice(), s.Format())
	}
	// JSON array form keeps an argument with spaces whole.
	env["CHOIR_TTS_CMD"] = `["` + exe + `","a b"]`
	if _, err := SynthesizerFromEnv(func(k string) string { return env[k] }); err != nil {
		t.Fatal(err)
	}
	// Bad configuration is an error (the caller logs it and serves 503), not a fake.
	for _, bad := range []map[string]string{
		{"CHOIR_TTS_CMD": exe, "CHOIR_TTS_FORMAT": "flac"},
		{"CHOIR_TTS_CMD": exe, "CHOIR_TTS_VOICE": "a b;c"},
		{"CHOIR_TTS_CMD": "/definitely/not/a/binary"},
		{"CHOIR_TTS_CMD": exe, "CHOIR_TTS_TIMEOUT": "forever"},
	} {
		bad := bad
		got, err := SynthesizerFromEnv(func(k string) string { return bad[k] })
		if err == nil {
			t.Fatalf("config %v accepted", bad)
		}
		if _, ok := got.(Unavailable); !ok {
			t.Fatalf("bad config yielded %T, want Unavailable", got)
		}
	}
	if _, err := exec.LookPath(exe); err != nil {
		t.Fatal(err)
	}
}
