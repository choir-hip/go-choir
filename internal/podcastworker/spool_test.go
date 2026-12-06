package podcastworker

// The split of the podcast worker (2026-12-06, after two send-backs for the
// same fault: the native decoders ran in the process that held the operator
// key). The feeds process (cmd/podcast-feeds) holds the key, downloads and
// posts, and can start no decoder; the decode process (cmd/podcast-decode) runs
// ffmpeg and parakeet-cli with no key and no network; they meet in a spool
// directory, files only. The failure list, written before spool.go:
//   D1. a result larger than the cap is read as far as the cap and refused;
//   D2. a malformed result is refused;
//   D3. a result with a field the schema does not have (a path, an address,
//       anything) is refused: nothing the decode side writes names a file;
//   D4. a result for another job, or one nobody awaits (it came late, after the
//       job was dropped), is refused or deleted unread;
//   D5. a result that is a symlink, a directory or any non-regular file is
//       refused without being opened;
//   D6. values out of range are refused: negative or reversed times, absurd
//       seconds, too many words, a word too long, a track too big, an error
//       text too long, the wrong number of spans;
//   D7. a full spool is a back-off, not the episode's failure: the free-space
//       check and an ENOSPC both end as ErrLowDisk, and nothing is left behind;
//   D8. one job through both halves gives the transcript the single process
//       gave, and leaves nothing in the spool;
//   D9. the decode half ignores a job whose name is not an id, one whose file
//       is too big or malformed, and answers a missing audio file with an error
//       result instead of dying;
//   D10. a job the feeds side abandons (its context ends) leaves no file of its
//        own in the spool; a result that arrives afterwards is swept;
//   E1. the feeds binary's import graph has no os/exec, and neither has this
//       package's: it cannot start a decoder.

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func newSpool(t *testing.T) SpoolDirs {
	t.Helper()
	d := SpoolDirs{Root: t.TempDir()}
	if err := d.Ensure(); err != nil {
		t.Fatal(err)
	}
	return d
}

const goodID = "0123456789abcdef0123456789abcdef"

func writeResult(t *testing.T, d SpoolDirs, id string, body string) string {
	t.Helper()
	p := d.ResultPath(id)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func goodResult(id string) string {
	return fmt.Sprintf(`{"id":%q,"seconds":10,"file_seconds":65.5,"words":[{"w":"Hello","start":0.1,"end":0.4},{"w":"world.","start":0.5,"end":0.9}],"track":"AAEC"}`, id)
}

func TestD1_AnOversizeResultIsRefused(t *testing.T) {
	d := newSpool(t)
	writeResult(t, d, goodID, goodResult(goodID)+strings.Repeat(" ", MaxResultBytes))
	if _, err := ReadResult(d, Job{ID: goodID, Kind: KindTranscribe}); !errors.Is(err, ErrResultTooBig) {
		t.Fatalf("D1: %v", err)
	}
}

func TestD2_AMalformedResultIsRefused(t *testing.T) {
	d := newSpool(t)
	for _, body := range []string{"{not json", "", "[]", `{"id":"` + goodID + `"} trailing`, "null"} {
		writeResult(t, d, goodID, body)
		if _, err := ReadResult(d, Job{ID: goodID, Kind: KindTranscribe}); err == nil {
			t.Fatalf("D2: %q was accepted", body)
		}
	}
}

func TestD3_AFieldTheSchemaLacksIsRefused(t *testing.T) {
	d := newSpool(t)
	for _, extra := range []string{`"engine":"a different engine"`, `"path":"/etc/passwd"`, `"audio":"../x"`, `"url":"http://10.0.0.1/"`, `"cmd":"x"`} {
		body := strings.Replace(goodResult(goodID), `"seconds":10`, extra+`,"seconds":10`, 1)
		writeResult(t, d, goodID, body)
		_, err := ReadResult(d, Job{ID: goodID, Kind: KindTranscribe})
		if err == nil || !strings.Contains(err.Error(), "unknown field") {
			t.Fatalf("D3: %s: %v", extra, err)
		}
	}
}

func TestD4_AResultForAnotherJobIsRefusedAndOrphansAreSweptByTheDecodeSide(t *testing.T) {
	d := newSpool(t)
	other := "ffffffffffffffffffffffffffffffff"
	writeResult(t, d, goodID, goodResult(other))
	if _, err := ReadResult(d, Job{ID: goodID, Kind: KindTranscribe}); !errors.Is(err, ErrResultMismatch) {
		t.Fatalf("D4: %v", err)
	}
	// The feeds side cannot delete in out/ (the decode side owns it, mode 2750), so
	// results nobody awaits are swept by the decode side: a result whose job file is
	// gone, a .part of one, and anything that is not a result.
	writeResult(t, d, other, goodResult(other))
	if err := os.WriteFile(d.ResultPath(other)+".part", []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.Out(), "junk.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.JobPath(goodID), []byte("{}"), 0o600); err != nil { // goodID still has its job
		t.Fatal(err)
	}
	if n := d.SweepOrphanResults(); n != 3 {
		t.Fatalf("D4: swept %d, want 3 (the late result, its .part, the junk)", n)
	}
	if left, _ := os.ReadDir(d.Out()); len(left) != 1 || left[0].Name() != goodID+".result.json" {
		t.Fatalf("D4: left %v", left)
	}
	_ = os.Remove(d.JobPath(goodID))
	if n := d.SweepOrphanResults(); n != 1 {
		t.Fatalf("D4: the result of a job that is gone was not swept (%d)", n)
	}
}

func TestD5_ANonRegularResultIsRefusedUnopened(t *testing.T) {
	d := newSpool(t)
	secret := filepath.Join(t.TempDir(), "secret")
	_ = os.WriteFile(secret, []byte(goodResult(goodID)), 0o600)
	if err := os.Symlink(secret, d.ResultPath(goodID)); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadResult(d, Job{ID: goodID, Kind: KindTranscribe}); !errors.Is(err, ErrResultNotRegular) {
		t.Fatalf("D5 symlink: %v", err)
	}
	_ = os.Remove(d.ResultPath(goodID))
	if err := os.Mkdir(d.ResultPath(goodID), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadResult(d, Job{ID: goodID, Kind: KindTranscribe}); !errors.Is(err, ErrResultNotRegular) {
		t.Fatalf("D5 directory: %v", err)
	}
}

func TestD6_ValuesOutOfRangeAreRefused(t *testing.T) {
	d := newSpool(t)
	words := func(n int) string {
		w := make([]string, n)
		for i := range w {
			w[i] = `{"w":"a","start":1,"end":2}`
		}
		return "[" + strings.Join(w, ",") + "]"
	}
	cases := map[string]string{
		"negative start":       `{"id":"ID","seconds":10,"words":[{"w":"a","start":-1,"end":2}]}`,
		"reversed":             `{"id":"ID","seconds":10,"words":[{"w":"a","start":3,"end":2}]}`,
		"absurd time":          `{"id":"ID","seconds":10,"words":[{"w":"a","start":1,"end":1e12}]}`,
		"negative secs":        `{"id":"ID","seconds":-1,"words":[]}`,
		"absurd secs":          `{"id":"ID","seconds":1e9,"words":[]}`,
		"too many words":       `{"id":"ID","seconds":10,"words":` + words(MaxWords+1) + `}`,
		"long word":            `{"id":"ID","seconds":10,"words":[{"w":"` + strings.Repeat("a", MaxWordBytes+1) + `","start":1,"end":2}]}`,
		"error too long":       `{"id":"ID","error":"` + strings.Repeat("e", MaxErrorBytes+1) + `"}`,
		"error with a newline": `{"id":"ID","error":"a\nb"}`,
		"track too big":        `{"id":"ID","seconds":10,"words":[],"track":"` + strings.Repeat("A", MaxTrackBytes*4/3+8) + `"}`,
		"spans in a text":      `{"id":"ID","seconds":10,"words":[],"spans":[{"t0":0,"words":[]}]}`,
	}
	for name, body := range cases {
		writeResult(t, d, goodID, strings.ReplaceAll(body, "ID", goodID))
		if _, err := ReadResult(d, Job{ID: goodID, Kind: KindTranscribe}); err == nil {
			t.Fatalf("D6: %s was accepted", name)
		}
	}
	// windows: one span answered for two asked
	job := Job{ID: goodID, Kind: KindWindows, Spans: []Span{{0, 10}, {20, 30}}}
	writeResult(t, d, goodID, `{"id":"`+goodID+`","file_seconds":60,"spans":[{"t0":0,"words":[],"track":"AAEC"}]}`)
	if _, err := ReadResult(d, job); err == nil {
		t.Fatal("D6: the wrong number of spans was accepted")
	}
	// a good one is accepted
	writeResult(t, d, goodID, goodResult(goodID))
	res, err := ReadResult(d, Job{ID: goodID, Kind: KindTranscribe})
	if err != nil || len(res.Words) != 2 || res.FileSeconds != 65.5 {
		t.Fatalf("D6: the good result: %+v, %v", res, err)
	}
}

// beatOnce writes a fresh heartbeat, as a running decode side does.
func beatOnce(t *testing.T, d SpoolDirs) {
	t.Helper()
	if err := os.WriteFile(d.AlivePath(), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestD7_AFullSpoolIsABackOffNotAnEpisodeFailure(t *testing.T) {
	d := newSpool(t)
	beatOnce(t, d)
	e := &SpoolEngine{Dir: d, MinFreeBytes: 1 << 30, FreeBytes: func(string) (uint64, error) { return 1 << 20, nil }}
	_, err := e.Transcribe(context.Background(), "http://example.invalid/a.mp3")
	if !errors.Is(err, ErrLowDisk) {
		t.Fatalf("D7 free space: %v", err)
	}
	if !errors.Is(spoolWriteErr(syscall.ENOSPC), ErrLowDisk) || errors.Is(spoolWriteErr(errors.New("boom")), ErrLowDisk) {
		t.Fatal("D7: ENOSPC must map to ErrLowDisk and nothing else may")
	}
	if left, _ := os.ReadDir(d.In()); len(left) != 0 {
		t.Fatalf("D7: %d files left in in/", len(left))
	}
}

// fakeDecoders makes ffmpeg and parakeet stubs like TestD3 does.
func fakeDecoders(t *testing.T) (ffmpeg, parakeet string) {
	t.Helper()
	bin := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(bin, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// a real 10 s, 16 kHz mono WAV (the cuts are fingerprinted)
	wav := make([]byte, 44+320000)
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1)
	binary.LittleEndian.PutUint16(wav[22:], 1)
	binary.LittleEndian.PutUint32(wav[24:], 16000)
	binary.LittleEndian.PutUint32(wav[28:], 32000)
	binary.LittleEndian.PutUint16(wav[32:], 2)
	binary.LittleEndian.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], 320000)
	for i := 44; i < len(wav); i += 2 { // not silence
		binary.LittleEndian.PutUint16(wav[i:], uint16(int16((i*7919)%20000-10000)))
	}
	tpl := filepath.Join(bin, "tpl.wav")
	if err := os.WriteFile(tpl, wav, 0o600); err != nil {
		t.Fatal(err)
	}
	ffmpeg = write("ffmpeg", `for last; do :; done
case "$last" in *.wav) cp `+tpl+` "$last" ;; *) echo "  Duration: 00:01:05.50, start: 0.0" >&2; exit 1 ;; esac`)
	parakeet = write("parakeet", `echo '{"text":"x","words":[{"w":"Hello","start":0.1,"end":0.4},{"w":"world.","start":0.5,"end":0.9}]}'`)
	return
}

func audioServer(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			w.Header().Set("Content-Range", "bytes 0-0/4096")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte{0})
			return
		}
		_, _ = w.Write(make([]byte, 4096))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestD8_OneJobThroughBothHalves(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stubs")
	}
	srv := audioServer(t)
	d := newSpool(t)
	ffmpeg, parakeet := fakeDecoders(t)
	dec := &SpoolDecoder{Dir: d, T: &Transcriber{FFmpeg: ffmpeg, Parakeet: parakeet, Model: "m/tdt_ctc-110m-q8_0.gguf", VAD: "v", MinFreeBytes: -1}, Poll: 20 * time.Millisecond, Logf: t.Logf}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	startDecoder(t, ctx, d, dec)
	e := &SpoolEngine{Dir: d, HTTP: srv.Client(), Label: "parakeet.cpp tdt_ctc-110m-q8_0", MinFreeBytes: -1, Poll: 20 * time.Millisecond, Logf: t.Logf}
	res, err := e.Transcribe(ctx, srv.URL+"/a.mp3")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Segments) != 1 || res.Segments[0].Text != "Hello world." || res.Seconds < 9.9 || res.Seconds > 10.1 || res.FileSeconds != 65.5 {
		t.Fatalf("D8: result = %+v", res)
	}
	if res.StableFile == nil || !*res.StableFile {
		t.Fatalf("D8: StableFile = %v", res.StableFile)
	}
	if e.Engine() != "parakeet.cpp tdt_ctc-110m-q8_0" {
		t.Fatalf("D8: engine %q", e.Engine())
	}
	// windows through both halves
	file, spans, err := e.Windows(ctx, srv.URL+"/a.mp3", []Span{{T0: 0, T1: 5}, {T0: 10, T1: 15}})
	if err != nil || len(spans) != 2 || file.Seconds != 65.5 || len(spans[1].Words) != 2 || spans[1].Words[0].Start != 10.1 {
		t.Fatalf("D8 windows: %+v %+v %v", file, spans, err)
	}
	// the feeds side removes its own files; the decode side sweeps the orphaned results
	for i := 0; i < 100; i++ {
		n := 0
		for _, dir := range []string{d.In(), d.Out(), d.Work()} {
			left, _ := os.ReadDir(dir)
			for _, f := range left {
				if f.Name() != "alive" { // the decode side's heartbeat
					n += 1
				}
			}
		}
		if n == 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	for _, dir := range []string{d.In(), d.Out(), d.Work()} {
		left, _ := os.ReadDir(dir)
		for _, f := range left {
			if f.Name() != "alive" {
				t.Fatalf("D8: %s left in %s", f.Name(), dir)
			}
		}
	}
}

func TestD9_TheDecodeSideIgnoresWhatIsNotAJobAndAnswersAMissingFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stubs")
	}
	d := newSpool(t)
	ffmpeg, parakeet := fakeDecoders(t)
	dec := &SpoolDecoder{Dir: d, T: &Transcriber{FFmpeg: ffmpeg, Parakeet: parakeet, Model: "m", VAD: "v", MinFreeBytes: -1}, Logf: t.Logf}
	// a name that is not an id, in a dozen shapes of path trouble
	for _, name := range []string{"../x.job.json", "x.job.json", "ABC.job.json", goodID + "x.job.json", ".job.json"} {
		_ = os.WriteFile(filepath.Join(d.In(), strings.ReplaceAll(name, "/", "_")), []byte(`{"id":"x","kind":"transcribe"}`), 0o600)
	}
	// too big, and malformed
	big := "ffffffffffffffffffffffffffffffff"
	_ = os.WriteFile(d.JobPath(big), []byte(strings.Repeat(" ", MaxJobBytes+1)), 0o600)
	bad := "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	_ = os.WriteFile(d.JobPath(bad), []byte("{nope"), 0o600)
	// a job whose audio is missing
	miss := "dddddddddddddddddddddddddddddddd"
	_ = os.WriteFile(d.JobPath(miss), []byte(`{"id":"`+miss+`","kind":"transcribe"}`), 0o600)
	if _, err := dec.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	// the missing-audio job is answered with an error result, which the feeds side accepts as an error
	res, err := ReadResult(d, Job{ID: miss, Kind: KindTranscribe})
	if err != nil || res.Error == "" {
		t.Fatalf("D9: missing audio: %+v %v", res, err)
	}
	// a job too big or malformed cannot be removed from here (in/ is the feeds user's):
	// it is answered with an error result, so the feeds side fails the episode now
	// instead of waiting out its timeout
	for _, id := range []string{big, bad} {
		r, err := ReadResult(d, Job{ID: id, Kind: KindTranscribe})
		if err != nil || r.Error == "" {
			t.Fatalf("D9: a job that is too big or malformed got %+v, %v (%s)", r, err, id)
		}
	}
	if _, err := os.Stat(d.ResultPath("x")); err == nil {
		t.Fatal("D9: a name that is not an id got an answer")
	}
}

func TestD10_AnAbandonedJobLeavesNothingAndItsLateResultIsSwept(t *testing.T) {
	srv := audioServer(t)
	d := newSpool(t)
	beatOnce(t, d)
	e := &SpoolEngine{Dir: d, HTTP: srv.Client(), MinFreeBytes: -1, Poll: 10 * time.Millisecond, Logf: t.Logf}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(200 * time.Millisecond); cancel() }()
	if _, err := e.Transcribe(ctx, srv.URL+"/a.mp3"); err == nil {
		t.Fatal("D10: nobody decoded it, yet it returned")
	}
	if left, _ := os.ReadDir(d.In()); len(left) != 0 {
		t.Fatalf("D10: %d files left in in/", len(left))
	}
	// a late result for the dropped job
	writeResult(t, d, goodID, goodResult(goodID))
	if n := d.SweepOrphanResults(); n != 1 {
		t.Fatalf("D10: the late result was not swept (%d)", n)
	}
}

func TestD11_NoResultOrJobPathCanBlockOrBeFollowed(t *testing.T) {
	d := newSpool(t)
	secret := filepath.Join(t.TempDir(), "secret")
	_ = os.WriteFile(secret, []byte(goodResult(goodID)), 0o600)
	mk := map[string]func(p string) error{
		"fifo":      func(p string) error { return syscall.Mkfifo(p, 0o600) },
		"symlink":   func(p string) error { return os.Symlink(secret, p) },
		"directory": func(p string) error { return os.Mkdir(p, 0o700) },
	}
	for name, mkf := range mk {
		_ = os.RemoveAll(d.ResultPath(goodID))
		if err := mkf(d.ResultPath(goodID)); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { _, err := ReadResult(d, Job{ID: goodID, Kind: KindTranscribe}); done <- err }()
		select {
		case err := <-done:
			if !errors.Is(err, ErrResultNotRegular) {
				t.Fatalf("D11 %s: %v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("D11 %s: ReadResult blocked", name)
		}
	}
	// the job file the decode side reads gets the same treatment
	_ = os.RemoveAll(d.JobPath(goodID))
	if err := syscall.Mkfifo(d.JobPath(goodID), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := readJob(d, goodID); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("D11: a FIFO was read as a job")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("D11: readJob blocked on a FIFO")
	}
	// oversize at the result path, by size and by growth: refused unread
	_ = os.RemoveAll(d.ResultPath(goodID))
	writeResult(t, d, goodID, strings.Repeat(" ", MaxResultBytes+1))
	if _, err := ReadResult(d, Job{ID: goodID, Kind: KindTranscribe}); !errors.Is(err, ErrResultTooBig) {
		t.Fatalf("D11 oversize: %v", err)
	}
}

func TestD12_ADecoderThatDiesOnAJobTwiceIsNotRunAgain(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stubs")
	}
	d := newSpool(t)
	ffmpeg, parakeet := fakeDecoders(t)
	ran := filepath.Join(t.TempDir(), "ran")
	script := "#!/bin/sh\ntouch " + ran + "\nexec " + ffmpeg + " \"$@\"\n"
	wrapped := filepath.Join(t.TempDir(), "ffmpeg")
	_ = os.WriteFile(wrapped, []byte(script), 0o755)
	dec := &SpoolDecoder{Dir: d, T: &Transcriber{FFmpeg: wrapped, Parakeet: parakeet, Model: "m", VAD: "v", MinFreeBytes: -1}, Logf: t.Logf}
	id := "cccccccccccccccccccccccccccccccc"
	_ = os.WriteFile(d.AudioPath(id), make([]byte, 100), 0o600)
	_ = os.WriteFile(d.JobPath(id), []byte(`{"id":"`+id+`","kind":"transcribe"}`), 0o600)
	// two earlier runs died on it (the kernel's out-of-memory kill leaves this count)
	_ = os.WriteFile(d.AttemptPath(id), []byte("2"), 0o600)
	if _, err := dec.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("D12: the decoder was run a third time on a job that killed it twice")
	}
	res, err := ReadResult(d, Job{ID: id, Kind: KindTranscribe})
	if err != nil || !strings.Contains(res.Error, "died") {
		t.Fatalf("D12: %+v %v", res, err)
	}
	// a graceful stop in the middle of a job is not a death
	id2 := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	_ = os.WriteFile(d.AudioPath(id2), make([]byte, 100), 0o600)
	_ = os.WriteFile(d.JobPath(id2), []byte(`{"id":"`+id2+`","kind":"transcribe"}`), 0o600)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = dec.RunOnce(ctx)
	if _, err := os.Stat(d.AttemptPath(id2)); err == nil {
		t.Fatal("D12: a graceful stop left an attempt count")
	}
}

func TestD13_TheFeedsSideSweepsItsOwnStaleFilesAndMapsAFailingDisk(t *testing.T) {
	d := newSpool(t)
	for _, n := range []string{goodID + ".audio", goodID + ".job.json", goodID + ".audio.part"} {
		_ = os.WriteFile(filepath.Join(d.In(), n), []byte("x"), 0o600)
	}
	if n := d.SweepIn(); n != 3 {
		t.Fatalf("D13: swept %d", n)
	}
	for _, e := range []error{syscall.ENOSPC, syscall.EIO} {
		if !errors.Is(spoolWriteErr(e), ErrLowDisk) {
			t.Fatalf("D13: %v must be a back-off", e)
		}
	}
}

func TestD14_TextFromTheDecodeSideIsPlainText(t *testing.T) {
	d := newSpool(t)
	for name, w := range map[string]string{"bell": `a\u0007b`, "newline": `a\nb`, "nul": `a\u0000b`, "tab": `a\tb`} {
		body := `{"id":"` + goodID + `","seconds":1,"words":[{"w":"` + w + `","start":1,"end":2}]}`
		writeResult(t, d, goodID, body)
		if _, err := ReadResult(d, Job{ID: goodID, Kind: KindTranscribe}); err == nil {
			t.Fatalf("D14: %s accepted", name)
		}
	}
}

// startDecoder runs a decode loop for the test and waits until its heartbeat is there.
func startDecoder(t *testing.T, ctx context.Context, d SpoolDirs, dec *SpoolDecoder) {
	t.Helper()
	go func() { _ = dec.Serve(ctx) }()
	for i := 0; i < 200; i++ {
		if _, err := os.Lstat(d.AlivePath()); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the decoder wrote no heartbeat")
}

func TestD15_AFullSpoolIsAFastBackOffAndTheResultCanAlwaysBeWritten(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stubs")
	}
	srv := audioServer(t)
	d := newSpool(t)
	bin := t.TempDir()
	ff := filepath.Join(bin, "ffmpeg")
	_ = os.WriteFile(ff, []byte("#!/bin/sh\nfor last; do :; done\ncase \"$last\" in *.wav) echo 'Error writing trailer: No space left on device' >&2; exit 1 ;; *) echo '  Duration: 00:01:05.50' >&2; exit 1 ;; esac\n"), 0o755)
	_, parakeet := fakeDecoders(t)
	dec := &SpoolDecoder{Dir: d, T: &Transcriber{FFmpeg: ff, Parakeet: parakeet, Model: "m", VAD: "v", MinFreeBytes: -1}, Poll: 20 * time.Millisecond, Logf: t.Logf}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	startDecoder(t, ctx, d, dec)
	e := &SpoolEngine{Dir: d, HTTP: srv.Client(), MinFreeBytes: -1, Poll: 20 * time.Millisecond, Logf: t.Logf}
	t0 := time.Now()
	_, err := e.Transcribe(ctx, srv.URL+"/a.mp3")
	if !errors.Is(err, ErrLowDisk) {
		t.Fatalf("D15: a decoder that found the spool full gave %v, not ErrLowDisk", err)
	}
	if time.Since(t0) > 5*time.Second {
		t.Fatalf("D15: the back-off took %s", time.Since(t0))
	}
	// the result is written even when the spool is full: a reserve file is freed first
	d2 := newSpool(t)
	dec2 := &SpoolDecoder{Dir: d2, T: dec.T, ReserveBytes: 4096, Logf: t.Logf}
	dec2.ensureReserve()
	if fi, err := os.Stat(d2.ReservePath()); err != nil || fi.Size() != 4096 {
		t.Fatalf("D15: the reserve was not made: %v", err)
	}
	old := spoolWriteFile
	spoolWriteFile = func(path string, data []byte, perm os.FileMode) error {
		if _, err := os.Stat(d2.ReservePath()); err == nil {
			return syscall.ENOSPC // full until the reserve is released
		}
		return os.WriteFile(path, data, perm)
	}
	defer func() { spoolWriteFile = old }()
	id := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	_ = os.WriteFile(d2.JobPath(id), []byte(`{"id":"`+id+`","kind":"transcribe"}`), 0o600)
	if _, err := dec2.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	spoolWriteFile = old
	r, err := ReadResult(d2, Job{ID: id, Kind: KindTranscribe})
	if err != nil || r.Error == "" {
		t.Fatalf("D15: with the spool full the result was not written: %+v %v", r, err)
	}
}

func TestD16_AFeedsSideWithNoDecoderBacksOffAtOnce(t *testing.T) {
	d := newSpool(t)
	e := &SpoolEngine{Dir: d, MinFreeBytes: -1, Logf: t.Logf}
	_, err := e.Transcribe(context.Background(), "http://example.invalid/a.mp3")
	if !errors.Is(err, ErrDecoderDown) {
		t.Fatalf("D16: no heartbeat gave %v", err)
	}
	// a heartbeat that is old is none
	_ = os.WriteFile(d.AlivePath(), []byte("x"), 0o600)
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(d.AlivePath(), old, old)
	if _, err := e.Transcribe(context.Background(), "http://example.invalid/a.mp3"); !errors.Is(err, ErrDecoderDown) {
		t.Fatalf("D16: a stale heartbeat gave %v", err)
	}
	if left, _ := os.ReadDir(d.In()); len(left) != 0 {
		t.Fatalf("D16: %d files left in in/ (nothing is downloaded for a decoder that is not there)", len(left))
	}
	// the heartbeat is the decode side's, not a result: its sweep leaves it
	_ = os.Chtimes(d.AlivePath(), time.Now(), time.Now())
	d.SweepOrphanResults()
	if _, err := os.Lstat(d.AlivePath()); err != nil {
		t.Fatal("D16: the sweep removed the heartbeat")
	}
}

func TestD17_TheKeyFileIsTrimmedAndAnEmptyOneRefused(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	for _, raw := range []string{"choir_sk_abc\r\n", "choir_sk_abc\n", "  choir_sk_abc  \r\n\r\n", "choir_sk_abc"} {
		c, err := NewClient(srv.URL, raw)
		if err != nil {
			t.Fatalf("D17: %q: %v", raw, err)
		}
		_ = c.do(context.Background(), http.MethodGet, "/x", nil, nil)
		if got != "Bearer choir_sk_abc" {
			t.Fatalf("D17: %q sent %q", raw, got)
		}
	}
	for _, raw := range []string{"", "\r\n", "  \n"} {
		if _, err := NewClient(srv.URL, raw); err == nil || !strings.Contains(err.Error(), "empty") {
			t.Fatalf("D17: %q gave %v", raw, err)
		}
	}
}

func TestE1_TheFeedsBinaryCannotStartADecoder(t *testing.T) {
	root := "../.."
	deps := func(pkg string) string {
		out, err := exec.Command("go", "list", "-mod=mod", "-deps", "-f", "{{.ImportPath}}", pkg).CombinedOutput()
		if err != nil {
			t.Fatalf("go list %s: %v\n%s", pkg, err, out)
		}
		return string(out)
	}
	cwd, _ := os.Getwd()
	defer os.Chdir(cwd)
	_ = os.Chdir(root)
	feeds := deps("./cmd/podcast-feeds")
	for _, banned := range []string{"\nos/exec\n", "internal/podcastexec"} {
		if strings.Contains("\n"+feeds, banned) {
			t.Fatalf("E1: the feeds binary's import graph has %q", strings.TrimSpace(banned))
		}
	}
	if !strings.Contains(feeds, "internal/podcastworker") {
		t.Fatal("E1: the check does not see the worker package (wrong package path?)")
	}
	// the sources of the feeds side start no process by any other name either
	for _, dir := range []string{"cmd/podcast-feeds", "internal/podcastworker"} {
		entries, _ := os.ReadDir(dir)
		for _, f := range entries {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
				continue
			}
			raw, _ := os.ReadFile(filepath.Join(dir, f.Name()))
			for _, banned := range []string{"os.StartProcess", "syscall.ForkExec", "syscall.Exec(", "exec.Command", "\"os/exec\""} {
				if strings.Contains(string(raw), banned) {
					t.Fatalf("E1: %s/%s contains %s", dir, f.Name(), banned)
				}
			}
		}
	}
	// the decode binary does carry the hook, so the test can fail
	if !strings.Contains(deps("./cmd/podcast-decode"), "\nos/exec\n") {
		t.Fatal("E1: the decode binary has no os/exec: the check proves nothing")
	}
}

var _ = json.Marshal
