package agentcore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/hostbuild"
)

// A placement refusal: the site relay does not carry the host build route, on
// purpose (403 service_restricted; owner question 6 of
// docs/design/the-paper-on-a-site-2026-12-07.md, default: self-development
// stays closed on a site). It is a fact about where the computer is placed, not
// about the owner's change: every build asked of this placement is refused the
// same way, on every base and for every candidate.
//
// The computer learns it from a real refusal (selfDevelopmentHostBuild records
// it) and then starts no new self-development work for it: no clean rebase and
// no rebase notice at a new base (so no management or engineering run), and no
// new candidate (selfDevelopmentProposalAuthorized). The applied release stays.
//
// What lifts it is the condition that refused changing, read from the relay
// itself: placementRefusal asks the host build route one cheap question (the
// status of a job that cannot exist; no model call, nothing queued) at the
// moment work would start. The relay answers 403 service_restricted while the
// route is closed; a real answer from a host build service (a 2xx, the host's 404 for the
// unknown job, a 503 naming host_builder_unconfigured) means the placement now reaches the host, so the
// record is deleted and work resumes (owner ruling R13, 2026-12-09: computers on
// a site will self-develop, so this stopgap must clear itself when the route is
// served). A lifted refusal does not re-arm the base that was skipped; the next
// notice fire (the next deploy) does. A moved computer, an opened route and an
// older relay replaced by a newer one all change that answer, so one trigger
// covers them. There is no timer: the question is asked only when work would
// start (a new base's notice fire, a new candidate), and an unanswerable
// question (no transport) keeps the refusal.

const (
	// placementRefusalSentence is what the computer says in its own record.
	placementRefusalSentence = "self-development cannot build on this placement: the site relay does not carry the host build (owner question 6)"
	placementRefusalFile     = "host-build-placement-refusal.json"
	// routeProjectionRefusalSentence is the refusal of the ComputerVersion
	// route-projection control routes (apply-self-development,
	// apply-platform-follow, computer-version-inputs/resolve). They are not
	// relayed to home on purpose: vmctl keeps route authority at home
	// (internal/siterelay/routes.go, internal/siterelay/routes_parity_test.go).
	// A site computer therefore cannot finish a self-development materialization
	// whose release already installed: its tail (checkpoint/route promotion)
	// is never promoted on the route ledger. It records the placement fact and
	// starts no new self-development work until the relay's answer changes.
	routeProjectionRefusalSentence = "self-development cannot finish on this placement: the site relay does not carry ComputerVersion route projection (owner question 6)"
	routeProjectionRefusalFile     = "route-projection-placement-refusal.json"
	placementProbeTimeout          = 10 * time.Second
)

// errRouteProjectionPlacementRefused holds an operation whose route-promotion
// tail was refused by the site relay. It is a permanent placement refusal:
// retrying only spends guest apply starts and pins the computer busy.
var errRouteProjectionPlacementRefused = errors.New("self-development held: the site relay does not carry ComputerVersion route projection")

// placementProbeJobID is a well-formed job id no host has: the probe reads it.
var placementProbeJobID = func() string {
	sum := sha256.Sum256([]byte("choir-host-build-placement-probe"))
	return hex.EncodeToString(sum[:])
}()

// placementRefusalRecord is the durable note the refusal leaves under the
// updater root, so it survives a restart and a reader can open it.
type placementRefusalRecord struct {
	Statement  string `json:"statement"`
	RecordedAt string `json:"recorded_at"`
}

func (rt *Runtime) placementRefusalPath() string {
	return rt.placementRefusalPathFor(placementRefusalFile)
}

func (rt *Runtime) routeProjectionRefusalPath() string {
	return rt.placementRefusalPathFor(routeProjectionRefusalFile)
}

func (rt *Runtime) placementRefusalPathFor(name string) string {
	if rt == nil || strings.TrimSpace(rt.selfdevUpdaterRoot) == "" {
		return ""
	}
	return filepath.Join(rt.selfdevUpdaterRoot, name)
}

// recordPlacementRefusal notes that this placement cannot host-build.
func (rt *Runtime) recordPlacementRefusal() {
	rt.writePlacementRefusal(rt.placementRefusalPath(), placementRefusalSentence)
}

// recordRouteProjectionPlacementRefusal notes that this placement's relay does
// not carry ComputerVersion route projection, so no self-development operation
// can finish its route-promotion tail here.
func (rt *Runtime) recordRouteProjectionPlacementRefusal() {
	rt.writePlacementRefusal(rt.routeProjectionRefusalPath(), routeProjectionRefusalSentence)
}

func (rt *Runtime) writePlacementRefusal(path, sentence string) {
	if path == "" {
		return
	}
	if _, err := os.Stat(path); err == nil {
		return
	}
	raw, err := json.Marshal(placementRefusalRecord{Statement: sentence, RecordedAt: time.Now().UTC().Format(time.RFC3339Nano)})
	if err == nil {
		// Whole or not at all: a temp file in the same directory, then a rename.
		var tmp *os.File
		if tmp, err = os.CreateTemp(filepath.Dir(path), ".placement-refusal-"); err == nil {
			_, err = tmp.Write(raw)
			if closeErr := tmp.Close(); err == nil {
				err = closeErr
			}
			if err == nil {
				err = os.Chmod(tmp.Name(), 0o644)
			}
			if err == nil {
				err = os.Rename(tmp.Name(), path)
			}
			if err != nil {
				_ = os.Remove(tmp.Name())
			}
		}
	}
	if err != nil {
		log.Printf("selfdev: record the placement refusal: %v", err)
		return
	}
	log.Printf("selfdev: %s; no new self-development work starts until the relay's answer changes", sentence)
}

// hostBuildJobNotFound is the body corpusd answers for a job it does not hold.
const hostBuildJobNotFound = "host build job not found"

// hostServesBuildRoute reads the probe's answer. Only a real answer from a host
// build service lifts the refusal: a 2xx, a 404 whose body is the host's "host build job not found", or a 503 that
// names host_builder_unconfigured. A relay's typed refusal, any other 403, a
// 429, any other 5xx, a timeout and a transport error say nothing about the
// host and keep it.
func hostServesBuildRoute(status int, err error) bool {
	switch {
	case err == nil:
		return status >= 200 && status < 300
	case errors.Is(err, computerevent.ErrServiceRestricted):
		return false
	case status == http.StatusNotFound:
		// The host's own answer ("host build job not found",
		// internal/platform/host_build.go), not any 404 a proxy or a replaced
		// relay might send.
		return strings.Contains(err.Error(), hostBuildJobNotFound)
	case status == http.StatusServiceUnavailable:
		return strings.Contains(err.Error(), hostbuild.ReasonHostBuilderUnconfigured)
	}
	return false
}

// placementRefusalRecorded is the read-only check: a record exists. It asks
// nothing and deletes nothing, so the prompt builder can use it.
func (rt *Runtime) placementRefusalRecorded() bool {
	return rt.placementRefusalRecordExists(rt.placementRefusalPath()) || rt.placementRefusalRecordExists(rt.routeProjectionRefusalPath())
}

func (rt *Runtime) placementRefusalRecordExists(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

// placementRefusal reports whether a recorded placement refusal still stands.
// With no record it is false and asks nothing. With one it asks the relay and
// deletes the record when the answer is no longer the refusal.
func (rt *Runtime) placementRefusal(ctx context.Context) (string, bool) {
	if msg, refused := rt.hostBuildPlacementRefusal(ctx); refused {
		return msg, refused
	}
	return rt.routeProjectionPlacementRefusal(ctx)
}

// hostBuildPlacementRefusal is the host build route's recorded refusal.
func (rt *Runtime) hostBuildPlacementRefusal(ctx context.Context) (string, bool) {
	path := rt.placementRefusalPath()
	if !rt.placementRefusalRecordExists(path) {
		return "", false
	}
	builder := rt.hostBuilder()
	if builder == nil {
		return placementRefusalSentence, true
	}
	probeCtx, cancel := context.WithTimeout(ctx, placementProbeTimeout)
	defer cancel()
	_, status, err := builder.Status(probeCtx, rt.standingComputerID(), placementProbeJobID)
	if !hostServesBuildRoute(status, err) {
		return placementRefusalSentence, true
	}
	if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
		log.Printf("selfdev: clear the placement refusal: %v", removeErr)
		return placementRefusalSentence, true
	}
	log.Printf("selfdev: the host build route answered (status %d); the placement refusal is lifted", status)
	return "", false
}

// routeProjectionPlacementRefusal is the ComputerVersion route-projection
// control routes' recorded refusal. Both apply endpoints are probed with an
// invalid request; only a recognizable vmctl handler validation rejection (a
// JSON 400 or a 2xx) lifts the record. A 404, a non-JSON 403 or any other
// refusal keeps it.
func (rt *Runtime) routeProjectionPlacementRefusal(ctx context.Context) (string, bool) {
	path := rt.routeProjectionRefusalPath()
	if !rt.placementRefusalRecordExists(path) {
		return "", false
	}
	if rt.selfdevRoute == nil {
		return routeProjectionRefusalSentence, true
	}
	computerID := firstNonEmpty(strings.TrimSpace(rt.selfdevComputerID), strings.TrimSpace(rt.cfg.ComputerID))
	if computerID == "" {
		return routeProjectionRefusalSentence, true
	}
	probeCtx, cancel := context.WithTimeout(ctx, placementProbeTimeout)
	defer cancel()
	for _, platformFollow := range []bool{false, true} {
		if _, err := rt.selfdevRoute.ProbeRouteProjectionRelay(probeCtx, computerID, platformFollow); err != nil {
			return routeProjectionRefusalSentence, true
		}
	}
	if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
		log.Printf("selfdev: clear the route projection placement refusal: %v", removeErr)
		return routeProjectionRefusalSentence, true
	}
	log.Printf("selfdev: the ComputerVersion route projection routes answered; the placement refusal is lifted")
	return "", false
}
