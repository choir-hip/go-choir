package speechcache

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The command synthesiser runs one operator-configured program per request.
// There is no shell: the program and its arguments are an explicit argv,
// the text is written to its standard input and never to an argument, the
// child's environment is built from nothing but PATH, LANG and the two
// CHOIR_TTS_ names, and the run is bounded in time and in output size.
//
// The same contract fits Piper, Kokoro, a TinyVoca server worker or a wrapper
// script: read text on stdin; write audio of the configured format to stdout,
// or to the path given where the argv names {out}.
//
// Configuration (SynthesizerFromEnv):
//
//	CHOIR_TTS_CMD      the argv: whitespace-separated words, or a JSON array of
//	                   strings (for arguments containing spaces). The words
//	                   {voice}, {format} and {out} stand for an argument made
//	                   of that value alone ("--voice={voice}" is also expanded).
//	                   Unset: speech synthesis is unavailable (503).
//	CHOIR_TTS_VOICE    the default voice (default empty)
//	CHOIR_TTS_FORMAT   wav, mp3 or ogg: what the command emits (default wav).
//	                   The cache does not transcode; it checks the bytes begin
//	                   as that format and refuses anything else.
//	CHOIR_TTS_ENGINE   the engine and build name that is part of every cache
//	                   key (default "cmd:<program name>"); change it when the
//	                   engine or its model changes, so old audio is not served.
//	CHOIR_TTS_TIMEOUT  a Go duration, default 120s
//	CHOIR_TTS_MAX_BYTES the output bound, default 32 MiB

const (
	DefaultCommandTimeout = 120 * time.Second
	DefaultMaxOutputBytes = 32 << 20
	stderrKeep            = 2048
)

var voiceRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// CommandOptions configure a CommandSynthesizer.
type CommandOptions struct {
	Argv           []string
	Voice          string
	Format         Format
	Engine         string
	Timeout        time.Duration
	MaxOutputBytes int64
}

// CommandSynthesizer is a Synthesizer backed by an external program.
type CommandSynthesizer struct {
	o CommandOptions
}

// NewCommandSynthesizer validates the options; it does not run the program.
func NewCommandSynthesizer(o CommandOptions) (*CommandSynthesizer, error) {
	if len(o.Argv) == 0 || strings.TrimSpace(o.Argv[0]) == "" {
		return nil, errors.New("speechcache: empty command")
	}
	if _, err := exec.LookPath(o.Argv[0]); err != nil {
		return nil, fmt.Errorf("speechcache: command not found: %w", err)
	}
	if o.Format == "" {
		o.Format = FormatWAV
	}
	if _, ok := ParseFormat(string(o.Format)); !ok {
		return nil, fmt.Errorf("speechcache: format %q is not wav, mp3 or ogg", o.Format)
	}
	if o.Voice != "" && !voiceRe.MatchString(o.Voice) {
		return nil, fmt.Errorf("%w: %q", ErrBadVoice, o.Voice)
	}
	if o.Timeout <= 0 {
		o.Timeout = DefaultCommandTimeout
	}
	if o.MaxOutputBytes <= 0 {
		o.MaxOutputBytes = DefaultMaxOutputBytes
	}
	if o.Engine == "" {
		o.Engine = "cmd:" + baseName(o.Argv[0])
	}
	return &CommandSynthesizer{o: o}, nil
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		p = p[i+1:]
	}
	return p
}

func (s *CommandSynthesizer) Engine() string       { return s.o.Engine }
func (s *CommandSynthesizer) DefaultVoice() string { return s.o.Voice }
func (s *CommandSynthesizer) Format() Format       { return s.o.Format }

// limitedBuffer keeps at most max bytes and reports overflow, so a runaway
// child is killed instead of filling memory.
type limitedBuffer struct {
	buf      bytes.Buffer
	max      int64
	overflow bool
	cancel   context.CancelFunc
	// truncate keeps the first max bytes and discards the rest without error
	// (stderr: a chatty engine is not a failing one).
	truncate bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.truncate {
		if room := int(l.max) - l.buf.Len(); room > 0 {
			l.buf.Write(p[:min(room, len(p))])
		}
		return len(p), nil
	}
	if int64(l.buf.Len()+len(p)) > l.max {
		l.overflow = true
		l.cancel()
		return 0, ErrOutputTooLarge
	}
	return l.buf.Write(p)
}

func expand(arg string, repl map[string]string) string {
	for k, v := range repl {
		arg = strings.ReplaceAll(arg, k, v)
	}
	return arg
}

// Synthesize runs the program once.
func (s *CommandSynthesizer) Synthesize(ctx context.Context, r Request) ([]byte, error) {
	voice := r.Voice
	if voice == "" {
		voice = s.o.Voice
	}
	if voice != "" && !voiceRe.MatchString(voice) {
		return nil, fmt.Errorf("%w: %q", ErrBadVoice, voice)
	}
	format := r.Format
	if format == "" {
		format = s.o.Format
	}

	ctx, cancel := context.WithTimeout(ctx, s.o.Timeout)
	defer cancel()

	// A private working directory: holds {out} and is the child's cwd, and is
	// removed on every path, so a failing engine leaves nothing.
	work, err := os.MkdirTemp("", "choir-tts-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	outPath := work + string(os.PathSeparator) + "out." + string(format)

	repl := map[string]string{"{voice}": voice, "{format}": string(format), "{out}": outPath}
	usesOut := false
	argv := make([]string, len(s.o.Argv)-1)
	for i, a := range s.o.Argv[1:] {
		if strings.Contains(a, "{out}") {
			usesOut = true
		}
		argv[i] = expand(a, repl)
	}

	cmd := exec.CommandContext(ctx, s.o.Argv[0], argv...)
	cmd.Dir = work
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"LANG=C.UTF-8",
		"CHOIR_TTS_VOICE=" + voice,
		"CHOIR_TTS_FORMAT=" + string(format),
	}
	if v := os.Getenv("TMPDIR"); v != "" {
		cmd.Env = append(cmd.Env, "TMPDIR="+v)
	}
	// Some engines read their own model paths from HOME; none is given.
	cmd.Stdin = strings.NewReader(r.Text)
	var stdout limitedBuffer
	stdout.max, stdout.cancel = s.o.MaxOutputBytes, cancel
	var stderr limitedBuffer
	stderr.max, stderr.truncate = stderrKeep, true
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = 2 * time.Second

	runErr := cmd.Run()
	if stdout.overflow {
		return nil, ErrOutputTooLarge
	}
	if runErr != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("speech synthesis command: %w", ctx.Err())
		}
		// The engine's own words stay in the server log; they never reach the wire.
		log.Printf("speechcache: engine %s failed: %v: %s", s.o.Engine, runErr, strings.TrimSpace(stderr.buf.String()))
		return nil, fmt.Errorf("speech synthesis command failed: %w", runErr)
	}

	var audio []byte
	if usesOut {
		f, err := os.Open(outPath)
		if err != nil {
			return nil, fmt.Errorf("%w: the command wrote no output file", ErrBadAudio)
		}
		defer f.Close()
		audio, err = io.ReadAll(io.LimitReader(f, s.o.MaxOutputBytes+1))
		if err != nil {
			return nil, err
		}
		if int64(len(audio)) > s.o.MaxOutputBytes {
			return nil, ErrOutputTooLarge
		}
	} else {
		audio = stdout.buf.Bytes()
	}
	if len(audio) == 0 || !format.magicOK(audio) {
		return nil, ErrBadAudio
	}
	return audio, nil
}

// SynthesizerFromEnv builds the host's synthesiser from CHOIR_TTS_*. With no
// command it returns Unavailable and no error. With a bad configuration it
// returns Unavailable and the error, so the caller can log why every speech
// request is a 503 rather than serve anything fake.
func SynthesizerFromEnv(getenv func(string) string) (Synthesizer, error) {
	raw := strings.TrimSpace(getenv("CHOIR_TTS_CMD"))
	if raw == "" {
		return Unavailable{}, nil
	}
	var argv []string
	if strings.HasPrefix(raw, "[") {
		if err := json.Unmarshal([]byte(raw), &argv); err != nil {
			return Unavailable{}, fmt.Errorf("CHOIR_TTS_CMD is not a JSON array of strings: %w", err)
		}
	} else {
		argv = strings.Fields(raw)
	}
	o := CommandOptions{Argv: argv, Voice: strings.TrimSpace(getenv("CHOIR_TTS_VOICE")), Engine: strings.TrimSpace(getenv("CHOIR_TTS_ENGINE"))}
	if f := strings.TrimSpace(getenv("CHOIR_TTS_FORMAT")); f != "" {
		format, ok := ParseFormat(f)
		if !ok {
			return Unavailable{}, fmt.Errorf("CHOIR_TTS_FORMAT %q is not wav, mp3 or ogg", f)
		}
		o.Format = format
	}
	if t := strings.TrimSpace(getenv("CHOIR_TTS_TIMEOUT")); t != "" {
		d, err := time.ParseDuration(t)
		if err != nil || d <= 0 {
			return Unavailable{}, fmt.Errorf("CHOIR_TTS_TIMEOUT %q is not a positive duration", t)
		}
		o.Timeout = d
	}
	if m := strings.TrimSpace(getenv("CHOIR_TTS_MAX_BYTES")); m != "" {
		n, err := strconv.ParseInt(m, 10, 64)
		if err != nil || n <= 0 {
			return Unavailable{}, fmt.Errorf("CHOIR_TTS_MAX_BYTES %q is not a positive integer", m)
		}
		o.MaxOutputBytes = n
	}
	s, err := NewCommandSynthesizer(o)
	if err != nil {
		return Unavailable{}, err
	}
	return s, nil
}
