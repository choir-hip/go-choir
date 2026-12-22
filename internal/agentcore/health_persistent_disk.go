package agentcore

import (
	"context"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/persistentdisk"
)

// /health reports the persistent disk's usage from statfs. The syscall takes
// no context and can stall under guest I/O pressure, so /health reads it
// through one flight at a time that every probe joins, waits no longer than
// its own budget, and reuses an answer for a few seconds. A probe that does
// not get an answer omits persistent_disk, as it does on a statfs error.

const persistentDiskHealthTTL = 5 * time.Second

type persistentDiskCache struct {
	// statfsFn is a test seam; persistentdisk.Statfs when nil.
	statfsFn func(dir string) (persistentdisk.Usage, error)

	mu     sync.Mutex
	value  persistentdisk.Usage
	at     time.Time
	flight *persistentDiskFlight
}

type persistentDiskFlight struct {
	done  chan struct{}
	value persistentdisk.Usage
	err   error
}

// persistentDiskForHealth returns dir's usage, or false when statfs failed or
// had not answered when ctx ended. A call that never returns holds one
// goroutine, not one per probe.
func (rt *Runtime) persistentDiskForHealth(ctx context.Context, dir string) (persistentdisk.Usage, bool) {
	c := &rt.persistentDisk
	c.mu.Lock()
	if !c.at.IsZero() && time.Since(c.at) < persistentDiskHealthTTL {
		value := c.value
		c.mu.Unlock()
		return value, true
	}
	flight := c.flight
	if flight == nil {
		flight = &persistentDiskFlight{done: make(chan struct{})}
		c.flight = flight
		statfs := c.statfsFn
		if statfs == nil {
			statfs = persistentdisk.Statfs
		}
		go func() {
			flight.value, flight.err = statfs(dir)
			c.mu.Lock()
			if flight.err == nil {
				c.value, c.at = flight.value, time.Now()
			}
			c.flight = nil
			c.mu.Unlock()
			close(flight.done)
		}()
	}
	c.mu.Unlock()
	select {
	case <-flight.done:
	case <-ctx.Done():
		// An answer that arrived together with the deadline still counts.
		select {
		case <-flight.done:
		default:
			return persistentdisk.Usage{}, false
		}
	}
	return flight.value, flight.err == nil
}
