package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
)

// These are diagnostic storage budgets only. At capacity keep existing
// evidence and invalidate coverage. Never wait for storage on a model call.
const (
	journalQueueRows = 2048
	journalBatchRows = 128
	journalBytes     = 512 << 20
	inventoryBytes   = 8 << 20
)

var errJournalIncomplete = errors.New("incomplete gateway attempt journal")

// JournalBounds is independent of the receipt stream. Last counts every
// offered row, even if the queue was full. First=1, Last=0 means empty.
// Closed refers only to the frozen interval, never to later attempts.
type JournalBounds struct {
	Provisional   bool       `json:"provisional,omitempty"`
	WriterID      string     `json:"writer_id"`
	Opened        time.Time  `json:"opened_at"`
	Sealed        *time.Time `json:"sealed_at,omitempty"`
	First         uint64     `json:"first"`
	Last          uint64     `json:"last"`
	Synced        uint64     `json:"synced"`
	Lost          uint64     `json:"lost"`
	AfterClose    uint64     `json:"after_close"`
	Outstanding   int64      `json:"outstanding"`
	StorageErrors uint64     `json:"storage_errors"`
	Closed        bool       `json:"closed"`
	WritesOK      bool       `json:"writes_ok"`
}

type journalAppend func(string, []byte, int64) error

type attemptJournal struct {
	path  string
	rows  chan AttemptReceipt
	done  chan struct{}
	mu    sync.Mutex // offer, snapshot and seal only. Never held during I/O.
	stats JournalBounds
}

func newAttemptJournal(legacy string) *attemptJournal {
	return startJournal(legacy, journalQueueRows, appendBounded)
}

func startJournal(legacy string, capacity int, appendFile journalAppend) *attemptJournal {
	j := &attemptJournal{
		path: filepath.Join(filepath.Dir(legacy), "inference-attempts.jsonl"),
		rows: make(chan AttemptReceipt, capacity), done: make(chan struct{}),
		stats: JournalBounds{WriterID: uuid.NewString(), Opened: time.Now().UTC(), First: 1},
	}
	go j.run(appendFile, j.stats)
	return j
}

func (j *attemptJournal) snapshot() JournalBounds {
	j.mu.Lock()
	defer j.mu.Unlock()
	s := j.stats
	if s.Sealed != nil {
		s.Sealed = new(*s.Sealed)
	}
	return s
}

// InferenceJournalBounds returns local writer status. It is evidence only
// when sampled independently after all producers and the writer drained.
func (h *Handler) InferenceJournalBounds() JournalBounds {
	if h.attempts == nil {
		return JournalBounds{}
	}
	return h.attempts.snapshot()
}

func (j *attemptJournal) write(r AttemptReceipt) {
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	s := &j.stats
	if s.Sealed != nil {
		s.AfterClose++
		s.WritesOK = false
		return
	}
	s.Last++
	if r.Status == "admitted" {
		s.Outstanding++
	} else if r.Final {
		s.Outstanding--
	}
	r.WriterID, r.Sequence = s.WriterID, s.Last
	select {
	case j.rows <- r:
	default:
		s.Lost++
	}
}

// CloseInferenceJournal seals this writer after HTTP drain. Repeated callers
// can wait again after a timeout. A cancelled wait never certifies a segment.
func (h *Handler) CloseInferenceJournal(ctx context.Context) error {
	if h.attempts == nil {
		return errJournalIncomplete
	}
	return h.attempts.close(ctx)
}

func (j *attemptJournal) close(ctx context.Context) error {
	j.mu.Lock()
	if j.stats.Sealed == nil {
		j.stats.Sealed = new(time.Now().UTC())
		close(j.rows)
	}
	j.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-j.done:
		if err := ctx.Err(); err != nil {
			return err
		}
		s := j.snapshot()
		if !s.WritesOK || s.AfterClose != 0 {
			return errJournalIncomplete
		}
		return nil
	}
}

func (j *attemptJournal) run(appendFile journalAppend, opening JournalBounds) {
	defer close(j.done)
	inventory := func(s JournalBounds) error {
		data, err := json.Marshal(s)
		if err != nil {
			return err
		}
		return appendFile(j.path+".writers", append(data, '\n'), inventoryBytes)
	}
	if inventory(opening) != nil {
		j.mu.Lock()
		j.stats.StorageErrors++
		j.mu.Unlock()
		log.Printf("gateway: attempt writer opening failed id=%s", opening.WriterID)
	} else {
		log.Printf("gateway: attempt writer opened id=%s", opening.WriterID)
	}
	var batch bytes.Buffer
	count := 0
	flush := func() {
		if count == 0 {
			return
		}
		err := appendFile(j.path, batch.Bytes(), journalBytes)
		j.mu.Lock()
		if err != nil {
			j.stats.StorageErrors++
			j.stats.Lost += uint64(count)
		} else {
			j.stats.Synced += uint64(count)
		}
		j.mu.Unlock()
		if err != nil {
			log.Printf("gateway: attempt batch unconfirmed id=%s rows=%d", opening.WriterID, count)
		}
		count = 0
		batch.Reset()
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case row, ok := <-j.rows:
			if !ok {
				flush()
				s := j.snapshot()
				s.Closed = true
				// The bytes can be observed before sync or while a late offer
				// is invalidating the seal. They never acknowledge themselves.
				s.Provisional = true
				err := inventory(s)
				j.mu.Lock()
				if err != nil {
					j.stats.StorageErrors++
				}
				j.stats.Closed = true
				current := j.stats
				j.stats.WritesOK = current.StorageErrors == 0 && current.Synced == current.Last && current.Lost == 0 && current.Outstanding == 0 && current.AfterClose == 0
				j.mu.Unlock()
				if err != nil {
					log.Printf("gateway: attempt inventory unconfirmed id=%s", opening.WriterID)
				}
				return
			}
			data, err := json.Marshal(row)
			if err != nil {
				j.mu.Lock()
				j.stats.Lost++
				j.stats.StorageErrors++
				j.mu.Unlock()
				continue
			}
			batch.Write(data)
			batch.WriteByte('\n')
			count++
			if count == journalBatchRows {
				flush()
			}
		case <-tick.C:
			flush()
		}
	}
}

// Both gateway processes share the directory. Serialize the size check
// with each append across processes, but never hold that lock for fsync.
func appendBounded(path string, data []byte, limit int64) (err error) {
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() > limit-int64(len(data)) {
		return errJournalIncomplete
	}
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); err != nil {
		return err
	}
	return f.Sync()
}
