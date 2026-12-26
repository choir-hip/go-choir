package podcastworker

// tstt, one thread per episode, N episodes at once (docs/reference/tstt.md;
// owner ruling R16, 2026-12-09). Failure list, written before split.go, the
// tstt call in transcribe.go and the concurrency in spool.go and serve.go; each
// item fails on origin/main (which has none of it):
//
//	T1. audio over tstt's real limit (one hour: TSTT_MAX_SAMPLES in src/tstt.h,
//	    checked on the chunked path too) is given to tstt whole and the
//	    episode fails (the fake enforces the limit as the real binary does);
//	T2. a long episode is cut where it is not quiet, or a piece is longer than
//	    MaxPieceSeconds;
//	T3. the stitched words are doubled or lost at a cut, or are off the
//	    episode's clock, also when the cut falls inside speech;
//	T4. tstt is started with more than one thread, with a VAD, or without --json;
//	T5. a word both pieces heard at the cut survives twice;
//	T6. the decode side runs one job at a time whatever Workers says, or runs
//	    more than Workers, or two jobs share a work directory, or a job's
//	    work directory is readable by others;
//	T7. the feeds loop runs one episode at a time whatever Concurrency says, runs
//	    one twice, or loses the in-flight marker of the others;
//	T8. one engine's second submit sweeps the files of a job still in flight;
//	T9. real tstt JSON (a fixture) does not go through the decode side, the
//	    feeds side's parse and the matcher to a clip;
//	T10. an engine built with no HTTP client, used by several episodes at once
//	    (the production feeds process), races on building the client.

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---- a fake tstt: this test binary, run as `tstt`

func TestMain2FakeTSTT(t *testing.T) {
	if os.Getenv("GO_FAKE_TSTT") == "" {
		t.Skip("helper process")
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	wav := args[len(args)-1]
	w, err := openWAV(wav)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot read", wav)
		os.Exit(1)
	}
	if log := os.Getenv("TSTT_LOG"); log != "" {
		f, _ := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		fmt.Fprintf(f, "%d %s\n", w.samples, strings.Join(args[:len(args)-1], " "))
		f.Close()
	}
	// the real limit (src/tstt.h: n_samples > TSTT_MAX_SAMPLES fails, chunked or not)
	if w.samples > 16000*3600 {
		fmt.Fprintf(os.Stderr, "%s: transcription failed (invalid samples or out of memory)\n", wav)
		os.Exit(1)
	}
	// Compute the same 20 ms frame energies in large chunks to avoid per-frame
	// io.ReadFull overhead under -race in the helper subprocess.
	f, err := os.Open(w.path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot open", wav, err)
		os.Exit(1)
	}
	if _, err := f.Seek(w.off, io.SeekStart); err != nil {
		fmt.Fprintln(os.Stderr, "cannot seek", wav, err)
		os.Exit(1)
	}
	const frameBytes = frameSamples * 2
	const chunkFrames = 2048
	buf := make([]byte, chunkFrames*frameBytes)
	en := make([]float32, 0, w.samples/frameSamples+1)
	remBytes := w.samples * 2
	for remBytes > 0 {
		want := int64(len(buf))
		if want > remBytes {
			want = remBytes
		}
		n, rerr := io.ReadFull(f, buf[:want])
		if n > 0 {
			for off := 0; off < n; off += frameBytes {
				end := off + frameBytes
				if end > n {
					end = n
				}
				cnt := (end - off) / 2
				if cnt == 0 {
					break
				}
				var sum float64
				for k := 0; k < cnt; k++ {
					p := off + 2*k
					v := float64(int16(uint16(buf[p]) | uint16(buf[p+1])<<8))
					sum += v * v
				}
				en = append(en, float32(sum/float64(cnt)))
			}
			remBytes -= int64(n)
		}
		if rerr != nil {
			break
		}
	}
	f.Close()
	var words []string
	for i := 0; i < len(en); i++ {
		if en[i] < 1e6 {
			continue
		}
		j := i
		for j+1 < len(en) && en[j+1] >= 1e6 {
			j++
		}
		words = append(words, fmt.Sprintf(`{"w":"t%d","start":%.3f,"end":%.3f}`, i, float64(i)*frameSeconds, float64(j+1)*frameSeconds))
		i = j
	}
	fmt.Printf(`{"text":"x","words":[%s]}`+"\n", strings.Join(words, ","))
	os.Exit(0)
}

func fakeTSTT(t *testing.T, log string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell stubs")
	}
	p := filepath.Join(t.TempDir(), "tstt")
	body := fmt.Sprintf("#!/bin/sh\nGO_FAKE_TSTT=1 TSTT_LOG=%q exec %q -test.run=TestMain2FakeTSTT -- \"$@\"\n", log, os.Args[0])
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// synthWAV writes a 16 kHz mono WAV of `seconds`: faint noise, and a loud 0.4 s
// tone (a "word") every `every` seconds from 1 s. It returns the tones' starts.
func synthWAV(t *testing.T, path string, seconds, every float64) []float64 {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n := int64(seconds * wavSampleRate)
	hdr := make([]byte, wavHeaderBytes)
	copy(hdr, "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:], uint32(n*2+36))
	copy(hdr[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(hdr[16:], 16)
	binary.LittleEndian.PutUint16(hdr[20:], 1)
	binary.LittleEndian.PutUint16(hdr[22:], 1)
	binary.LittleEndian.PutUint32(hdr[24:], wavSampleRate)
	binary.LittleEndian.PutUint32(hdr[28:], wavSampleRate*2)
	binary.LittleEndian.PutUint16(hdr[32:], 2)
	binary.LittleEndian.PutUint16(hdr[34:], 16)
	copy(hdr[36:], "data")
	binary.LittleEndian.PutUint32(hdr[40:], uint32(n*2))
	f.Write(hdr)
	var starts []float64
	for s := 1.0; s+0.4 <= seconds; s += every {
		starts = append(starts, s)
	}
	fillSecond := func(dst []byte, sec int64) {
		for i := 0; i < wavSampleRate; i++ {
			v := int16((i*7919)%61 - 30) // noise, mean square about 300
			ts := float64(sec) + float64(i)/wavSampleRate
			// the tone: on the 20 ms grid, 0.4 s long, at the starts
			k := math.Floor((ts - 1.0) / every)
			if k >= 0 {
				if off := ts - (1.0 + k*every); off >= 0 && off < 0.4 {
					v = int16(8000 * math.Sin(2*math.Pi*1000*ts))
				}
			}
			binary.LittleEndian.PutUint16(dst[2*i:], uint16(v))
		}
	}
	// When `every` divides a small integer number of seconds, the noise (period
	// 1 s) and 1 kHz tone (16 samples/cycle) keep the same cadence, period, and
	// onset times after sec 0, so we synthesize one period once and tile it in
	// bulk writes (per-sample float rounding can differ by up to ~25 int16 levels).
	periodSec := int64(0)
	for p := int64(1); p <= 10; p++ {
		q := float64(p) / every
		if math.Abs(q-math.Round(q)) < 1e-9 {
			periodSec = p
			break
		}
	}
	if periodSec > 0 && n > wavSampleRate {
		sec0 := make([]byte, wavSampleRate*2)
		fillSecond(sec0, 0)
		if _, err := f.Write(sec0); err != nil {
			t.Fatal(err)
		}
		periodBytes := int(periodSec) * wavSampleRate * 2
		cycle := make([]byte, periodBytes)
		for s := int64(0); s < periodSec; s++ {
			fillSecond(cycle[int(s)*wavSampleRate*2:], 1+s)
		}
		// Tile into ~1 MiB chunks to minimize write syscalls.
		reps := (1 << 20) / periodBytes
		if reps < 1 {
			reps = 1
		}
		chunk := make([]byte, reps*periodBytes)
		for r := 0; r < reps; r++ {
			copy(chunk[r*periodBytes:], cycle)
		}
		remBytes := (n - wavSampleRate) * 2
		for remBytes > 0 {
			out := chunk
			if int64(len(out)) > remBytes {
				out = chunk[:remBytes]
			}
			if _, err := f.Write(out); err != nil {
				t.Fatal(err)
			}
			remBytes -= int64(len(out))
		}
		return starts
	}
	buf := make([]byte, wavSampleRate*2) // one second
	for sec := int64(0); sec*wavSampleRate < n; sec++ {
		fillSecond(buf, sec)
		out := buf
		if rest := n - sec*wavSampleRate; rest < wavSampleRate {
			out = buf[:rest*2]
		}
		if _, err := f.Write(out); err != nil {
			t.Fatal(err)
		}
	}
	return starts
}

func logLines(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

func decodeSynthetic(t *testing.T, seconds, every float64) (res Result, starts []float64, calls []string) {
	t.Helper()
	if testing.Short() {
		t.Skip("writes a long WAV")
	}
	dir := t.TempDir()
	wav := filepath.Join(dir, "long.wav")
	starts = synthWAV(t, wav, seconds, every)
	log := filepath.Join(dir, "tstt.log")
	bin := t.TempDir()
	ffmpeg := filepath.Join(bin, "ffmpeg")
	script := fmt.Sprintf("#!/bin/sh\nfor last; do :; done\ncase \"$last\" in *.wav) ln -f %q \"$last\" 2>/dev/null || cp %q \"$last\" ;; *) echo '  Duration: 02:10:00.00, start: 0.0' >&2; exit 1 ;; esac\n", wav, wav)
	if err := os.WriteFile(ffmpeg, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(dir, "work")
	os.MkdirAll(work, 0o700)
	src := filepath.Join(work, "in.audio")
	os.WriteFile(src, make([]byte, 100), 0o600)
	tr := &Transcriber{FFmpeg: ffmpeg, TSTT: fakeTSTT(t, log), Model: "m/accurate.q8.tstt", MinFreeBytes: -1}
	res, err := tr.DecodeFile(context.Background(), src, work)
	if err != nil {
		t.Fatal(err)
	}
	return res, starts, logLines(t, log)
}

func TestT1T2T3_AnEpisodeOverTwoHoursIsCutAtQuietAndStitchedOnItsOwnClock(t *testing.T) {
	res, starts, calls := decodeSynthetic(t, 7800, 3)
	if len(calls) < 5 {
		t.Fatalf("T2: %d tstt calls for 130 minutes", len(calls))
	}
	for _, c := range calls {
		var n int64
		fmt.Sscanf(c, "%d", &n)
		if float64(n)/wavSampleRate > MaxPieceSeconds+0.01 || n > 16000*3600 {
			t.Fatalf("T2: a piece of %d samples (%.0f s): %s", n, float64(n)/wavSampleRate, c)
		}
	}
	if len(res.Words) != len(starts) {
		t.Fatalf("T3: %d words, want %d", len(res.Words), len(starts))
	}
	for i, w := range res.Words {
		if math.Abs(w.Start-starts[i]) > 0.021 || math.Abs(w.End-w.Start-0.4) > 0.021 {
			t.Fatalf("T3: word %d at %.3f-%.3f, want %.3f", i, w.Start, w.End, starts[i])
		}
	}
	if math.Abs(res.Seconds-7800) > 0.1 {
		t.Fatalf("seconds %.2f", res.Seconds)
	}
}

func TestT3_ACutInsideSpeechKeepsEveryWordOnce(t *testing.T) {
	// a tone of 0.4 s every 0.5 s: no silence longer than 0.1 s, so the quietest
	// 300 ms still holds a tone and a cut falls in or beside one. Calls
	// transcribeWAV directly (skipping DecodeFile's unused 40,000-frame FFT
	// fingerprint track; DecodeFile itself is covered by T1T2T3, T4, T6, T9).
	if testing.Short() {
		t.Skip("writes a long WAV")
	}
	dir := t.TempDir()
	wav := filepath.Join(dir, "long.wav")
	starts := synthWAV(t, wav, 4000, 0.5)
	log := filepath.Join(dir, "tstt.log")
	work := filepath.Join(dir, "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	tr := &Transcriber{TSTT: fakeTSTT(t, log), Model: "m/accurate.q8.tstt", MinFreeBytes: -1}
	words, err := tr.transcribeWAV(context.Background(), wav, work)
	if err != nil {
		t.Fatal(err)
	}
	calls := logLines(t, log)
	if len(calls) < 3 {
		t.Fatalf("%d calls", len(calls))
	}
	if len(words) != len(starts) {
		t.Fatalf("T3: %d words, want %d", len(words), len(starts))
	}
	for i, w := range words {
		if math.Abs(w.Start-starts[i]) > 0.021 {
			t.Fatalf("T3: word %d at %.3f, want %.3f", i, w.Start, starts[i])
		}
	}
}

func TestT4_OneThreadNoVADJSONAndTheModel(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	ffmpeg, _ := fakeDecoders(t)
	tr := &Transcriber{FFmpeg: ffmpeg, TSTT: fakeTSTT(t, log), Model: "/m/accurate.q8.tstt", MinFreeBytes: -1}
	src := filepath.Join(dir, "in.audio")
	os.WriteFile(src, make([]byte, 10), 0o600)
	// the stub ffmpeg's WAV is noise with no tone: no words, so the episode fails, but the call is made
	_, _ = tr.DecodeFile(context.Background(), src, dir)
	c := logLines(t, log)
	if len(c) != 1 || !strings.Contains(c[0], "-m /m/accurate.q8.tstt --chunk --json -t 1") || strings.Contains(c[0], "vad") {
		t.Fatalf("T4: %v", c)
	}
}

func TestT5_ADuplicateAtTheCutIsDropped(t *testing.T) {
	pieces := []piece{{Start: 0, End: 11, OwnFrom: 0, OwnTo: 10}, {Start: 9, End: 20, OwnFrom: 10, OwnTo: math.Inf(1)}}
	words := [][]Word{
		{{W: "so", Start: 8, End: 8.5}, {W: "Right,", Start: 9.7, End: 9.99}},
		// the second piece heard "right" a frame later, on its side of the cut
		{{W: "right", Start: 0.98, End: 1.05}, {W: "then", Start: 1.5, End: 1.9}},
	}
	got := stitchWords(pieces, words)
	var texts []string
	for _, w := range got {
		texts = append(texts, w.W)
	}
	if strings.Join(texts, " ") != "so Right, then" {
		t.Fatalf("T5: %v", texts)
	}
	if got[2].Start != 10.5 {
		t.Fatalf("then at %v", got[2].Start)
	}
	// a repeated word that is really said twice, apart in time, stays
	pieces2 := []piece{{Start: 0, End: 11, OwnFrom: 0, OwnTo: 10}, {Start: 9, End: 20, OwnFrom: 10, OwnTo: math.Inf(1)}}
	got = stitchWords(pieces2, [][]Word{{{W: "no", Start: 9.0, End: 9.3}}, {{W: "no", Start: 1.4, End: 1.7}}})
	if len(got) != 2 {
		t.Fatalf("T5: a real repeat was dropped: %v", got)
	}
}

func TestPlanPiecesTilesTheAudioAndCutsAtTheQuietest(t *testing.T) {
	total := 6000.0
	n := int(total / frameSeconds)
	en := make([]float32, n)
	for i := range en {
		en[i] = 1000
	}
	// one quiet 300 ms at 1700 s into the first piece, one at 1500+3000 s
	quiet := func(sec float64) {
		f := int(sec / frameSeconds)
		for i := f; i < f+quietFrames; i++ {
			en[i] = 1
		}
	}
	quiet(1700)
	quiet(3300)
	ps := planPieces(en, total)
	if len(ps) < 4 {
		t.Fatalf("%d pieces", len(ps))
	}
	if math.Abs(ps[0].OwnTo-(1700+0.15)) > 0.03 {
		t.Fatalf("first cut %.3f", ps[0].OwnTo)
	}
	if math.Abs(ps[1].OwnTo-(3300+0.15)) > 0.03 {
		t.Fatalf("second cut %.3f", ps[1].OwnTo)
	}
	prev := 0.0
	for i, p := range ps {
		if p.End-p.Start > MaxPieceSeconds+0.001 {
			t.Fatalf("piece %d is %.1f s", i, p.End-p.Start)
		}
		if p.OwnFrom != prev {
			t.Fatalf("piece %d owns from %.3f, the one before ended at %.3f", i, p.OwnFrom, prev)
		}
		if p.Start > p.OwnFrom || p.End < math.Min(p.OwnTo, total) {
			t.Fatalf("piece %d does not hold what it owns: %+v", i, p)
		}
		prev = p.OwnTo
	}
	if !math.IsInf(ps[len(ps)-1].OwnTo, 1) || ps[len(ps)-1].End != total {
		t.Fatalf("the last piece: %+v", ps[len(ps)-1])
	}
	// short audio is one piece
	if one := planPieces(en[:1000], 20); len(one) != 1 {
		t.Fatalf("short: %d", len(one))
	}
}

// ---- T6: the decode side, N jobs at once

// concurrencyStub records how many jobs ran at once. With want > 0 it is a
// barrier: every job marks itself started (start.PID, never removed) and holds
// until want jobs have started, so none can finish before the last one begins;
// the count it records is then the number started, reached on a real condition
// and not on a sleep. With want == 0 it holds for a fixed time and counts the
// jobs inside (used where the ceiling is the thing checked, and a count below
// the ceiling is the pass).
func concurrencyStub(t *testing.T, dir string, want int) string {
	t.Helper()
	body := fmt.Sprintf(`d=%q
want=%d
echo $$ > "$d/run.$$"
if [ "$want" -gt 0 ]; then
  : > "$d/start.$$"
  i=0
  while [ "$(ls "$d" | grep -c '^start\.')" -lt "$want" ] && [ $i -lt 600 ]; do sleep 0.05; i=$((i+1)); done
  ls "$d" | grep -c '^start\.' >> "$d/counts"
else
  sleep 0.7
  ls "$d" | grep -c '^run\.' >> "$d/counts"
fi
for last; do :; done
stat -c %%a "$(dirname "$last")" >> "$d/modes" 2>/dev/null || stat -f %%Lp "$(dirname "$last")" >> "$d/modes"
dirname "$last" >> "$d/dirs"
rm "$d/run.$$"
echo '{"text":"x","words":[{"w":"Hello","start":0.1,"end":0.4},{"w":"world.","start":0.5,"end":0.9}]}'
`, dir, want)
	p := filepath.Join(t.TempDir(), "tstt")
	os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755)
	return p
}

func runJobs(t *testing.T, workers, jobs, want int) (counts, dirs, modes []string) {
	d := newSpool(t)
	srv := audioServer(t)
	ffmpeg, _ := fakeDecoders(t)
	rec := t.TempDir()
	dec := &SpoolDecoder{Dir: d, T: &Transcriber{FFmpeg: ffmpeg, TSTT: concurrencyStub(t, rec, want), Model: "m", MinFreeBytes: -1}, Workers: workers, Poll: 20 * time.Millisecond, Logf: t.Logf}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	startDecoder(t, ctx, d, dec)
	e := &SpoolEngine{Dir: d, HTTP: srv.Client(), Label: DefaultEngineLabel, MinFreeBytes: -1, Poll: 20 * time.Millisecond, Logf: t.Logf}
	var wg sync.WaitGroup
	errs := make(chan error, jobs)
	for i := 0; i < jobs; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := e.Transcribe(ctx, srv.URL+"/a.mp3")
			if err == nil && (len(res.Segments) != 1 || res.Segments[0].Text != "Hello world.") {
				err = fmt.Errorf("wrong result %+v", res)
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func(n string) []string {
		raw, _ := os.ReadFile(filepath.Join(rec, n))
		return strings.Fields(string(raw))
	}
	return read("counts"), read("dirs"), read("modes")
}

func TestT6_TheDecodeSideRunsNJobsAtOnceEachInItsOwnPrivateDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stubs")
	}
	counts, dirs, modes := runJobs(t, 3, 3, 3)
	if len(counts) != 3 {
		t.Fatalf("T6: %d runs", len(counts))
	}
	for _, c := range counts {
		if c != "3" {
			t.Fatalf("T6: three jobs and three workers, but a job saw %s running: %v", c, counts)
		}
	}
	seen := map[string]bool{}
	for _, d := range dirs {
		if seen[d] {
			t.Fatalf("T6: two jobs in %s", d)
		}
		seen[d] = true
	}
	for _, m := range modes {
		if m != "700" {
			t.Fatalf("T6: a work directory with mode %s: %v", m, modes)
		}
	}
	// the default is one at a time, and Workers is a ceiling
	counts, _, _ = runJobs(t, 0, 3, 0)
	for _, c := range counts {
		if c != "1" {
			t.Fatalf("T6: Workers 0 ran %s at once", c)
		}
	}
	counts, _, _ = runJobs(t, 2, 4, 0)
	for _, c := range counts {
		if c == "3" || c == "4" {
			t.Fatalf("T6: Workers 2 ran %s at once", c)
		}
	}
}

// ---- T7: the feeds loop

func TestT7_TheLoopRunsNEpisodesAtOnceEachOnce(t *testing.T) {
	b := &fakeBackend{pending: []PendingEpisode{ep("a"), ep("b"), ep("c"), ep("d"), ep("e")}}
	var mu sync.Mutex
	gate := make(chan struct{})
	entered := 0
	e := &fakeEngine{onRun: func(string) {
		mu.Lock()
		entered++
		if entered == 3 {
			close(gate) // the third has started while two others are still inside
		}
		mu.Unlock()
		select {
		case <-gate:
		case <-time.After(5 * time.Second):
		}
	}}
	marker := filepath.Join(t.TempDir(), "in-flight.json")
	var markerSeen string
	e2 := tsttEngine{Engine_: e.Engine, T: func(ctx context.Context, u string) (Result, error) {
		if u == "u-c" {
			raw, _ := os.ReadFile(marker)
			markerSeen = string(raw)
		}
		return e.Transcribe(ctx, u)
	}}
	runServe(t, b, e2, 1, ServeConfig{Concurrency: 3, KillMarkerPath: marker})
	if e.maxRun != 3 {
		t.Fatalf("T7: at most %d at once, want 3", e.maxRun)
	}
	if len(b.put) != 5 {
		t.Fatalf("T7: stored %v", b.put)
	}
	seen := map[string]int{}
	for _, u := range e.order {
		seen[u]++
		if seen[u] > 1 {
			t.Fatalf("T7: %s transcribed twice: %v", u, e.order)
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("T7: a marker is left after all ended (%v)", err)
	}
	var mf killMarkerFile
	if json.Unmarshal([]byte(markerSeen), &mf) != nil || len(mf.Episodes) < 1 {
		t.Fatalf("T7: the marker while running: %q", markerSeen)
	}
}

type tsttEngine struct {
	Engine_ func() string
	T       func(ctx context.Context, u string) (Result, error)
}

func (f tsttEngine) Engine() string { return f.Engine_() }
func (f tsttEngine) Transcribe(ctx context.Context, u string) (Result, error) {
	return f.T(ctx, u)
}

func TestT7_AMarkerOfSeveralEpisodesSkipsEachOfThem(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "in-flight.json")
	os.WriteFile(marker, []byte(`{"episodes":[{"episode_id":"a","kills":0},{"episode_id":"b","kills":1}]}`), 0o600)
	b := &fakeBackend{pending: []PendingEpisode{ep("a"), ep("b"), ep("c")}}
	e := &fakeEngine{}
	runServe(t, b, e, 1, ServeConfig{KillMarkerPath: marker, FailBackoff: time.Hour})
	if strings.Join(e.order, ",") != "u-c" {
		t.Fatalf("T7: tried %v", e.order)
	}
}

// ---- T8: two jobs of one engine do not sweep each other

func TestT8_ASecondSubmitLeavesAJobInFlightAlone(t *testing.T) {
	d := newSpool(t)
	e := &SpoolEngine{Dir: d}
	live := strings.Repeat("a", 32)
	stale := strings.Repeat("b", 32)
	os.WriteFile(d.AudioPath(live), []byte("x"), 0o640)
	os.WriteFile(d.JobPath(live), []byte("{}"), 0o640)
	os.WriteFile(d.AudioPath(stale), []byte("x"), 0o640)
	e.active = map[string]bool{live: true}
	d.SweepInExcept(func(id string) bool { return e.active[id] })
	if _, err := os.Stat(d.AudioPath(live)); err != nil {
		t.Fatalf("T8: the live job's audio was swept: %v", err)
	}
	if _, err := os.Stat(d.JobPath(live)); err != nil {
		t.Fatalf("T8: the live job's file was swept: %v", err)
	}
	if _, err := os.Stat(d.AudioPath(stale)); err == nil {
		t.Fatal("T8: a leftover was kept")
	}
}

// ---- T9: real tstt output through both halves and the matcher

func TestT9_RealTSTTJSONGoesThroughTheSpoolAndTheMatcherToAClip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stubs")
	}
	fixture, err := filepath.Abs("testdata/tstt-words-150s.json")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	stub := filepath.Join(bin, "tstt")
	os.WriteFile(stub, []byte("#!/bin/sh\ncat "+fixture+"\n"), 0o755)
	srv := audioServer(t)
	d := newSpool(t)
	ffmpeg, _ := fakeDecoders(t)
	dec := &SpoolDecoder{Dir: d, T: &Transcriber{FFmpeg: ffmpeg, TSTT: stub, Model: "m/accurate.q8.tstt", MinFreeBytes: -1}, Poll: 20 * time.Millisecond, Logf: t.Logf}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	startDecoder(t, ctx, d, dec)
	e := &SpoolEngine{Dir: d, HTTP: srv.Client(), MinFreeBytes: -1, Poll: 20 * time.Millisecond, Logf: t.Logf}
	res, err := e.Transcribe(ctx, srv.URL+"/a.mp3")
	if err != nil {
		t.Fatal(err)
	}
	res, _, err = PrepareResult(res)
	if err != nil {
		t.Fatalf("the platform's rules: %v", err)
	}
	if len(res.Words) < 300 || len(res.Segments) < 10 {
		t.Fatalf("%d words, %d segments", len(res.Words), len(res.Segments))
	}
	if res.Words[0].W != "Hi," || res.Words[0].Start != 1.2 {
		t.Fatalf("first word %+v", res.Words[0])
	}
	// the matcher, on the transcript as the feeds side made it
	b := newFakeMatch()
	b.transcripts["g1"] = res.Segments
	b.front = []FrontStory{frontStory("/pub/texture/aoc", "Ocasio-Cortez declares run for US Senate in 2028, seeking Schumer's seat",
		"New York Congresswoman Alexandria Ocasio-Cortez said she will run for the Senate seat being vacated by retiring Democratic leader Chuck Schumer.", 1, matchNow.Add(-2*time.Hour))}
	var logs []string
	rep, err := newMatcher(b, &logs).Run(context.Background())
	if err != nil || rep.Written != 1 || len(b.puts) != 1 {
		t.Fatalf("T9: %+v %v puts %v logs %v", rep, err, b.puts, logs)
	}
	c := b.puts[0][0]
	if c.StoryRoute != "/pub/texture/aoc" || c.EpisodeID != "ep-1" || c.End-c.Start < 20 || !strings.Contains(strings.ToLower(c.Quote), "senate") {
		t.Fatalf("T9: clip %+v", c)
	}
}

// T10: cmd/podcast-feeds builds the engine with no HTTP client and Serve calls
// it from Concurrency goroutines; the lazily built client must be built once.
// Fails under -race (and by returning different clients) before the fix.
func TestT10_AnEngineWithNoHTTPClientBuildsOneClientForConcurrentEpisodes(t *testing.T) {
	e := &SpoolEngine{}
	const n = 16
	got := make([]*http.Client, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			got[i] = e.client()
		}(i)
	}
	close(start)
	wg.Wait()
	for i := 1; i < n; i++ {
		if got[i] == nil || got[i] != got[0] {
			t.Fatalf("goroutine %d got client %p, goroutine 0 got %p: the client was built more than once", i, got[i], got[0])
		}
	}
}
