package historyread

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/store"
)

func TestWritesCannotBypassCatchUpBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		w := &CatchUpWorker{wake: make(chan struct{}, 1), logf: func(string, ...any) {}, head: func(context.Context) (*computerevent.Head, error) {
			calls.Add(1)
			return nil, errors.New("offline")
		}}
		if err := w.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		synctest.Wait()
		for i := 0; i < 3; i++ {
			w.NotifyProjectionHistory(store.ProjectionHistoryRecord{})
			time.Sleep((catchUpInitialBackoff << i) - time.Nanosecond)
			synctest.Wait()
			if calls := int(calls.Load()); calls != i+1 {
				t.Fatalf("attempt %d before retry deadline, want %d calls", calls, i+1)
			}
			time.Sleep(time.Nanosecond)
			synctest.Wait()
			if calls := int(calls.Load()); calls != i+2 {
				t.Fatalf("missed retry: %d", calls)
			}
		}
	})
}
