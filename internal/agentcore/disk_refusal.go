package agentcore

import (
	"context"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/persistentdisk"
	"github.com/yusefmosiah/go-choir/internal/updater"
)

// Whether the persistent disk is read-only (internal/persistentdisk). The
// answer is found by creating a file, one flight at a time that every caller
// joins. A caller that does not need it fresh (/health) reuses it for half a
// minute, so however often health is read the guest writes at most twice a
// minute, and two looks a minute apart are two writes. A probe that does not
// return leaves one goroutine behind, and every later caller is told "unknown"
// at once until it does.

const diskRefusalHealthTTL = 30 * time.Second

type diskRefusalCache struct {
	// probeFn is a test seam; persistentdisk.ProbeWrite when nil.
	probeFn func(dir string) error

	mu     sync.Mutex
	value  string
	at     time.Time
	flight chan struct{}
	// stuck: a caller gave up on the flight; later ones do not wait for it.
	stuck bool
}

// diskWriteRefusal is "EROFS" when the persistent disk is read-only, or ""
// (it is not, or there is no store path). known is false while the write has not
// answered: unknown is never a refusal. maxAge 0 asks for a new write.
func (rt *Runtime) diskWriteRefusal(ctx context.Context, maxAge time.Duration) (errno string, known bool) {
	storePath := strings.TrimSpace(rt.cfg.StorePath)
	if storePath == "" {
		return "", true
	}
	c := &rt.diskRefusal
	c.mu.Lock()
	if maxAge > 0 && !c.at.IsZero() && time.Since(c.at) < maxAge {
		defer c.mu.Unlock()
		return c.value, true
	}
	flight := c.flight
	if flight != nil && c.stuck {
		c.mu.Unlock()
		return "", false
	}
	if flight == nil {
		flight = make(chan struct{})
		c.flight = flight
		probe := c.probeFn
		if probe == nil {
			probe = persistentdisk.ProbeWrite
		}
		go func() {
			value := persistentdisk.WriteRefusal(probe(filepath.Dir(storePath)))
			c.mu.Lock()
			c.value, c.at, c.flight, c.stuck = value, time.Now(), nil, false
			c.mu.Unlock()
			close(flight)
		}()
	}
	c.mu.Unlock()
	select {
	case <-flight:
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.value, true
	case <-ctx.Done():
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.flight == flight {
			c.stuck = true
		}
		return "", false
	}
}

type plannedRestartDiskResponse struct {
	Error  string `json:"error"`
	Reason string `json:"reason"`
	Errno  string `json:"errno"`
}

// markerNotes is when this process last wrote, cleared or consumed each marker
// (keyed by marker path). The disk is not enough: an unlink made just before
// the file system aborted can be lost, and the marker comes back.
var markerNotes sync.Map

func noteMarker(path string, at time.Time) {
	for {
		prev, loaded := markerNotes.LoadOrStore(path, at)
		if !loaded || !at.After(prev.(time.Time)) || markerNotes.CompareAndSwap(path, prev, at) {
			return
		}
	}
}

// markerCouldPlanBoot reports whether the next boot could still take a marker
// for a planned restart: one is on the disk inside its age, or this process
// touched one inside that age.
func markerCouldPlanBoot(storePath string, now time.Time) bool {
	if plannedRestartMarkerPending(storePath, now) {
		return true
	}
	at, ok := markerNotes.Load(PlannedRestartMarkerPath(storePath))
	return ok && now.Sub(at.(time.Time)) <= plannedRestartMaxAge
}

// releaseWriteLive reports whether something is writing the updater's current
// release: this runtime, or an updater still inside an apply. err says the
// updater's state cannot be read, so whether one is running is not known.
func (rt *Runtime) releaseWriteLive() (bool, error) {
	if !rt.currentReleaseMu.TryLock() {
		return true, nil
	}
	rt.currentReleaseMu.Unlock()
	if rt.selfdevUpdaterRoot == "" {
		return false, nil
	}
	return updater.ApplyInFlight(rt.selfdevUpdaterRoot)
}

// The busy reasons a read-only guest defers with.
const (
	diskRefusalMarkerPending = "disk_unwritable_marker_pending"
	diskRefusalApplyRunning  = "disk_unwritable_apply_running"
)

// diskQuestionBudget is how long the question waits for its answer. The reads
// that follow the write cannot be cancelled, only no longer waited for. It is under the host's 20s client timeout, so
// a hung disk is answered as not known rather than not at all. A var so a test
// can shorten it.
var diskQuestionBudget = 5 * time.Second

type diskAnswer struct {
	status int
	body   any
}

// diskQuestion holds one decision at a time. Its answer goes only to the
// question that began it, and only inside the bound: an answer permits a stop,
// so none is kept for a later question, when the disk may have recovered and a
// marker or an apply may have begun. A question asked while a decision hangs is
// answered as not known at once, so a disk that hangs a read holds one goroutine
// however often the host asks again.
type diskQuestion struct {
	mu      sync.Mutex
	pending bool
}

// answerDiskQuestion answers GET on the planned-restart route: may this guest
// be stopped with no marker because its persistent disk is read-only?
func (h *APIHandler) answerDiskQuestion(w http.ResponseWriter, ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, diskQuestionBudget)
	defer cancel()
	q := &h.rt.diskQuestion
	q.mu.Lock()
	pending := q.pending
	q.pending = true
	q.mu.Unlock()
	answer := diskAnswer{http.StatusServiceUnavailable, diskNotKnown}
	if !pending {
		decided := make(chan diskAnswer, 1)
		go func() {
			got := diskAnswer{http.StatusServiceUnavailable, diskNotKnown}
			defer func() {
				// Outside net/http's own recovery, a panic would end the guest.
				if p := recover(); p != nil {
					log.Printf("runtime: whether the persistent disk is read-only: panic: %v", p)
				}
				q.mu.Lock()
				q.pending = false
				q.mu.Unlock()
				decided <- got
			}()
			got = h.rt.decideDiskQuestion(ctx)
		}()
		select {
		case got := <-decided:
			if ctx.Err() == nil {
				answer = got
			}
		case <-ctx.Done():
		}
	}
	writeAPIJSON(w, answer.status, answer.body)
}

var diskNotKnown = apiError{Error: "whether the persistent disk is read-only and may be stopped for it is not known: the disk has not answered"}

// decideDiskQuestion decides by a fresh write. The typed reason says yes; the
// next boot is then a crash boot that closes open work and resumes nothing. A
// running run or a live capsule does not hold it back: neither can record
// another step on this disk.
//
// Two things defer it with the busy refusal (409): a marker that could still
// plan the next boot, and an apply in flight, which a kill between its pointer
// swap and its health verdict would leave on the new release with no verdict.
// An updater state that cannot be read may never clear, so that one is an
// ordinary 503.
//
// Both are looked for after the write has failed with EROFS. A marker write and
// an apply each begin by creating or opening a file for writing on this disk,
// which a read-only file system refuses until the VM is restarted, so neither
// can begin between that answer and these looks, or after them.
func (rt *Runtime) decideDiskQuestion(ctx context.Context) diskAnswer {
	errno, known := rt.diskWriteRefusal(ctx, 0)
	if !known {
		return diskAnswer{http.StatusServiceUnavailable, diskNotKnown}
	}
	if errno == "" {
		return diskAnswer{http.StatusOK, map[string]string{"status": "not_read_only"}}
	}
	deferred := func(reason, why string) diskAnswer {
		log.Printf("runtime: the persistent disk is read-only; no restart may be taken yet: %s", why)
		return diskAnswer{http.StatusConflict, plannedRestartBusyResponse{
			Error:   "the persistent disk is read-only, but " + why + ": ask again later",
			Outcome: "busy", Reason: reason, RunningRuns: rt.RunningCount(),
		}}
	}
	if markerCouldPlanBoot(rt.cfg.StorePath, time.Now().UTC()) {
		return deferred(diskRefusalMarkerPending, "a planned-restart marker written or cleared in the last "+plannedRestartMaxAge.String()+" could still plan the next boot")
	}
	live, err := rt.releaseWriteLive()
	if err != nil {
		log.Printf("runtime: the persistent disk is read-only and whether an apply is running cannot be read: %v", err)
		return diskAnswer{http.StatusServiceUnavailable, apiError{Error: "the persistent disk is read-only, but whether a release apply is running cannot be read: " + err.Error()}}
	}
	if live {
		return deferred(diskRefusalApplyRunning, "a release apply is running")
	}
	log.Printf("runtime: the persistent disk is read-only; no planned-restart marker can be written")
	return diskAnswer{http.StatusServiceUnavailable, plannedRestartDiskResponse{
		Error:  "the persistent disk refuses writes: no planned-restart marker can be written",
		Reason: persistentdisk.RefusalReason, Errno: errno,
	}}
}
