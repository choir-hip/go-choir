package gateway

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAttemptBlockedWriter(t *testing.T) {
	now := time.Now()
	stub := &payStub{status: 200, body: `{"ok":true}`}
	tr, req := payTransport(t, stub, &now)
	gate := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(gate) })
	defer unblock()
	j := startJournal(tr.receipts.path, 2, func(_ string, _ []byte, _ int64) error { <-gate; return nil })
	tr.attempts = j
	done := make(chan error, 1)
	go func() {
		for range 3 {
			if _, err := tr.Decide(context.Background(), "fixture", req); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("diagnostics stalled provider")
	}
	h := NewMultiHandlerWithRateLimit(NewIdentityRegistry(time.Hour), nil, nil)
	h.attempts = j
	w := httptest.NewRecorder()
	h.HandleHealth(w, httptest.NewRequest("GET", "/health", nil))
	var health map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &health); err != nil || w.Code != 200 || health["status"] == nil || health["attempt_writer"] != nil {
		t.Fatal("invalid public health or disclosed writer diagnostics", err)
	}
	s := j.snapshot()
	if stub.calls != 3 || s.Last != 6 || s.Lost == 0 || s.WritesOK || s.Closed {
		t.Fatal(stub.calls, s)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if j.close(ctx) != context.Canceled {
		t.Fatal("close must respect deadline")
	}
	unblock()
	if j.close(t.Context()) == nil {
		t.Fatal("overflow certified")
	}
	if s = j.snapshot(); !s.Closed || s.WritesOK || s.Last != s.Lost+s.Synced {
		t.Fatal(s)
	}
}

func TestAttemptCloseRace(t *testing.T) {
	j := newAttemptJournal(filepath.Join(t.TempDir(), "legacy"))
	var wg sync.WaitGroup
	c := j.start("inference", "c", "d", "r", "", "p", "m")
	for range 32 {
		wg.Go(func() { _ = j.close(t.Context()) })
		wg.Go(func() { j.start("inference", "c", "d", "r", "", "p", "m").finish(nil, context.Canceled) })
	}
	wg.Wait()
	c.finish(nil, context.Canceled)
	s := j.snapshot()
	if !s.Closed || s.WritesOK || s.AfterClose == 0 || j.close(t.Context()) == nil {
		t.Fatal(s)
	}
}

func TestAttemptBoundedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal")
	if err := appendBounded(path, []byte("prior\n"), 6); err != nil {
		t.Fatal(err)
	}
	if appendBounded(path, []byte("new\n"), 6) == nil {
		t.Fatal("over limit")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "prior\n" {
		t.Fatal(err, string(data))
	}
}

func TestAttemptIndependentBounds(t *testing.T) {
	h := new(Handler)
	h.SetInferenceJournal(&JevTransport{receipts: newJevReceiptWriter(filepath.Join(t.TempDir(), "legacy"))})
	j := h.attempts
	j.start("inference", "c", "d", "r", "", "p", "m").finish(nil, context.Canceled)
	if err := h.CloseInferenceJournal(t.Context()); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(j.path + ".writers")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	var start, end JournalBounds
	if dec.Decode(&start) != nil || dec.Decode(&end) != nil || start.Closed || !end.Closed || end.WritesOK || !end.Provisional || end.WriterID != start.WriterID || end.First != 1 || end.Last != 2 || end.Synced != 2 {
		t.Fatal(start, end)
	}
}

func TestAttemptInventoryFailure(t *testing.T) {
	for _, fail := range []int{1, 2} {
		n := 0
		j := startJournal(filepath.Join(t.TempDir(), "legacy"), 8, func(path string, data []byte, limit int64) error {
			if strings.HasSuffix(path, ".writers") {
				n++
				if n == fail {
					return os.ErrPermission
				}
			}
			return appendBounded(path, data, limit)
		})
		j.start("inference", "c", "d", "r", "", "p", "m").finish(nil, context.Canceled)
		if j.close(t.Context()) == nil {
			t.Fatal("missing bounds accepted")
		}
		s := j.snapshot()
		if s.StorageErrors != 1 || s.Synced != 2 || s.WritesOK {
			t.Fatal(s)
		}
	}
}

func TestAttemptSharedFileCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { _ = appendBounded(path, []byte("row\n"), 12) })
	}
	wg.Wait()
	if data, err := os.ReadFile(path); err != nil || string(data) != "row\nrow\nrow\n" {
		t.Fatal(err, string(data))
	}
}

func TestAttemptLateOfferInvalidatesHealth(t *testing.T) {
	for _, during := range []bool{true, false} {
		gate, started := make(chan struct{}), make(chan struct{})
		j := startJournal(filepath.Join(t.TempDir(), "legacy"), 8, func(path string, data []byte, limit int64) error {
			if strings.HasSuffix(path, ".writers") && strings.Contains(string(data), `"closed":true`) {
				close(started)
				<-gate
			}
			return appendBounded(path, data, limit)
		})
		done := make(chan error, 1)
		go func() { done <- j.close(t.Context()) }()
		<-started
		if during {
			returned := make(chan struct{})
			go func() { j.write(AttemptReceipt{}); close(returned) }()
			select {
			case <-returned:
			case <-time.After(time.Second):
				close(gate)
				t.Fatal("disk holds offer lock")
			}
		}
		close(gate)
		err := <-done
		if during && err == nil {
			t.Fatal("late offer certified")
		}
		raw, readErr := os.ReadFile(j.path + ".writers")
		if readErr != nil || !strings.Contains(string(raw), `"provisional":true`) || strings.Contains(string(raw), `"writes_ok":true`) {
			t.Fatal("sidecar not provisional", readErr, string(raw))
		}
		if !during {
			if err != nil {
				t.Fatal(err)
			}
			j.write(AttemptReceipt{})
		}
		if s := j.snapshot(); s.WritesOK || s.AfterClose != 1 {
			t.Errorf("during=%t inconsistent late offer %+v", during, s)
		}
	}
}

func TestAttemptVisibleCloseWithoutSync(t *testing.T) {
	j := startJournal(filepath.Join(t.TempDir(), "legacy"), 8, func(path string, data []byte, limit int64) error {
		if err := appendBounded(path, data, limit); err != nil {
			return err
		}
		if strings.HasSuffix(path, ".writers") && strings.Contains(string(data), `"closed":true`) {
			return os.ErrInvalid
		}
		return nil
	})
	if err := j.close(t.Context()); err == nil {
		t.Fatal("visible bytes certified after failed acknowledgement")
	}
	if s := j.snapshot(); s.WritesOK || s.StorageErrors != 1 {
		t.Fatal(s)
	}
	data, err := os.ReadFile(j.path + ".writers")
	if err != nil || !strings.Contains(string(data), `"provisional":true`) || strings.Contains(string(data), `"writes_ok":true`) {
		t.Fatal(err, string(data))
	}
}

func TestAttemptEncodingFailureIsolated(t *testing.T) {
	j := newAttemptJournal(filepath.Join(t.TempDir(), "legacy"))
	j.write(AttemptReceipt{CostUSD: json.Number("bad")})
	j.write(AttemptReceipt{CallID: "second"})
	if j.close(t.Context()) == nil {
		t.Fatal("accepted encoding failure")
	}
	if s := j.snapshot(); s.Lost != 1 || s.StorageErrors != 1 || s.Synced != 1 {
		t.Fatal(s)
	}
	data, err := os.ReadFile(j.path)
	var row AttemptReceipt
	if err != nil || json.Unmarshal(data, &row) != nil || row.Sequence != 2 || row.CallID != "second" {
		t.Fatal(err, string(data))
	}
}
