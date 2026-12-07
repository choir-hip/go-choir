package switchprog

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// Entry kinds. The journal is the operator's record and the guard of the one
// rule "durable before the first side effect": an "intent" is appended, and
// has returned, before the act it names. The program never reads a step number
// from it; what to do next is computed from the hosts' facts alone. It is read
// for three records that are not host facts: the preflight and warm-up that
// licence a start, the owner's confirmations, and the report of a half-done
// step.
const (
	KindStart     = "start"
	KindIntent    = "intent"
	KindDone      = "done"
	KindNoEffect  = "noeffect"
	KindFailed    = "failed"
	KindRefused   = "refused"
	KindWait      = "wait"
	KindAbort     = "abort-requested"
	KindPreflight = "preflight-passed"
	KindWarmup    = "warmup-done"
	KindOwner     = "owner-confirmed"
	KindOwnerWait = "owner-wait"
	KindFreeze    = "freeze"
	KindProved    = "abort-proved"
	KindComplete  = "complete"
	KindDryRun    = "dry-run"
	KindSealed    = "torn-tail-sealed"
)

// Entry is one journal line.
//
// RecordID, Epoch and Pair are the attempt's identity (the freeze record and
// the two hosts); an entry without them is the program's own housekeeping and
// licenses nothing. An entry of another record, epoch or pair is never used to
// license a start or an owner step; one of another pair is refused outright.
type Entry struct {
	Seq      int       `json:"seq"`
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	Label    string    `json:"label,omitempty"`
	Detail   string    `json:"detail,omitempty"`
	RecordID int       `json:"record,omitempty"`
	Epoch    int       `json:"epoch,omitempty"`
	Pair     string    `json:"pair,omitempty"`
}

// Journal is an append-only durable record. Append returns only when the entry
// is on stable storage.
type Journal interface {
	Append(e Entry) error
	Entries() ([]Entry, error)
}

// FileJournal is the real journal: one JSON object per line, fsync after each
// append, the directory fsynced when the file is created.
type FileJournal struct {
	mu   sync.Mutex
	path string
	seq  int
	// noSync is for tests that append thousands of entries: the bytes are
	// still written before Append returns, only the fsync is skipped.
	noSync bool
	// syncFile is the fsync of a file or directory; tests count its calls.
	syncFile func(*os.File) error
}

func (j *FileJournal) sync(f *os.File) error {
	if j.syncFile != nil {
		return j.syncFile(f)
	}
	return f.Sync()
}

// OpenFileJournal opens or creates the journal. A torn last line (the append
// that was cut by a crash before its fsync returned, so its act never began)
// is sealed with a newline and a "torn-tail-sealed" entry, never silently
// dropped and never mistaken for a middle corruption.
func OpenFileJournal(path string) (*FileJournal, error) {
	j := &FileJournal{path: path}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return j, nil
	case err != nil:
		return nil, fmt.Errorf("journal: read %s: %w", path, err)
	}
	es, torn, err := parse(data)
	if err != nil {
		return nil, err
	}
	if len(es) > 0 {
		j.seq = es[len(es)-1].Seq
	}
	if torn {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return nil, fmt.Errorf("journal: seal: %w", err)
		}
		_, werr := f.Write([]byte("\n"))
		serr := f.Sync()
		cerr := f.Close()
		if err := errors.Join(werr, serr, cerr); err != nil {
			return nil, fmt.Errorf("journal: seal: %w", err)
		}
		if err := j.Append(Entry{At: time.Now().UTC(), Kind: KindSealed, Detail: "the last line was cut before its append returned"}); err != nil {
			return nil, err
		}
	}
	return j, nil
}

func parse(data []byte) (es []Entry, tornTail bool, err error) {
	var lines [][]byte
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		lines = append(lines, append([]byte(nil), sc.Bytes()...))
	}
	if err := sc.Err(); err != nil {
		return nil, false, fmt.Errorf("journal: scan: %w", err)
	}
	endsNL := len(data) > 0 && data[len(data)-1] == '\n'
	for i, l := range lines {
		var e Entry
		if jerr := json.Unmarshal(l, &e); jerr != nil || e.Kind == "" {
			last := i == len(lines)-1
			sealedNext := false
			if !last {
				var n Entry
				sealedNext = json.Unmarshal(lines[i+1], &n) == nil && n.Kind == KindSealed
			}
			switch {
			case last:
				// a cut line: its append never returned
				tornTail = true
				continue
			case sealedNext:
				continue
			}
			return nil, false, fmt.Errorf("journal: line %d is not an entry and is not the cut tail: refusing to read past it", i+1)
		}
		es = append(es, e)
	}
	if !endsNL && len(lines) > 0 && !tornTail {
		// a complete last entry without its newline: the entry parsed, so it was
		// durable; seal the newline so the next append starts a fresh line.
		tornTail = true
	}
	return es, tornTail, nil
}

func (j *FileJournal) Append(e Entry) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.seq++
	e.Seq = j.seq
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, statErr := os.Stat(j.path)
	created := errors.Is(statErr, os.ErrNotExist)
	if statErr != nil && !created {
		return fmt.Errorf("journal: %w", statErr)
	}
	f, err := os.OpenFile(j.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("journal: open: %w", err)
	}
	_, werr := f.Write(append(b, '\n'))
	var serr error
	if !j.noSync {
		serr = j.sync(f)
	}
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		return fmt.Errorf("journal: append: %w", err)
	}
	if created {
		d, err := os.Open(filepath.Dir(j.path))
		if err != nil {
			return fmt.Errorf("journal: open dir: %w", err)
		}
		derr := j.sync(d)
		cerr := d.Close()
		if err := errors.Join(derr, cerr); err != nil {
			return fmt.Errorf("journal: sync dir: %w", err)
		}
	}
	return nil
}

func (j *FileJournal) Entries() ([]Entry, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	data, err := os.ReadFile(j.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("journal: read: %w", err)
	}
	es, _, err := parse(data)
	return es, err
}

// FlockLocker is the real local lock: flock(2) on a file under Dir, refused
// when held (LOCK_NB), released when the process dies.
type FlockLocker struct{ Dir string }

// ErrLocked is returned to the second taker of a lock.
var ErrLocked = errors.New("another home-switch program holds the lock")

func (l FlockLocker) Acquire(_ context.Context, name string) (func() error, error) {
	if err := os.MkdirAll(l.Dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(l.Dir, name+".lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%w (%s)", ErrLocked, name)
		}
		return nil, err
	}
	return func() error {
		uerr := syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		return errors.Join(uerr, f.Close())
	}, nil
}

// SystemClock is the real clock.
type SystemClock struct{}

func (SystemClock) Now() time.Time { return time.Now().UTC() }
