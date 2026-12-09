package agentcore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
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
// route is closed; anything the host answers instead (a 404 for the unknown
// job, a 503 unconfigured) means the placement now reaches the host, so the
// record is deleted and work resumes. A moved computer, an opened route and an
// older relay replaced by a newer one all change that answer, so one trigger
// covers them. There is no timer: the question is asked only when work would
// start (a new base's notice fire, a new candidate), and an unanswerable
// question (no transport) keeps the refusal.

const (
	// placementRefusalSentence is what the computer says in its own record.
	placementRefusalSentence = "self-development cannot build on this placement: the site relay does not carry the host build (owner question 6)"
	placementRefusalFile     = "host-build-placement-refusal.json"
	placementProbeTimeout    = 10 * time.Second
)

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
	if rt == nil || strings.TrimSpace(rt.selfdevUpdaterRoot) == "" {
		return ""
	}
	return filepath.Join(rt.selfdevUpdaterRoot, placementRefusalFile)
}

// recordPlacementRefusal notes that this placement cannot host-build.
func (rt *Runtime) recordPlacementRefusal() {
	path := rt.placementRefusalPath()
	if path == "" {
		return
	}
	if _, err := os.Stat(path); err == nil {
		return
	}
	raw, err := json.Marshal(placementRefusalRecord{Statement: placementRefusalSentence, RecordedAt: time.Now().UTC().Format(time.RFC3339Nano)})
	if err == nil {
		err = os.WriteFile(path, raw, 0o644)
	}
	if err != nil {
		log.Printf("selfdev: record the placement refusal: %v", err)
		return
	}
	log.Printf("selfdev: %s; no new self-development work starts until the relay's answer changes", placementRefusalSentence)
}

// placementRefusal reports whether a recorded placement refusal still stands.
// With no record it is false and asks nothing. With one it asks the relay and
// deletes the record when the answer is no longer the refusal.
func (rt *Runtime) placementRefusal(ctx context.Context) (string, bool) {
	path := rt.placementRefusalPath()
	if path == "" {
		return "", false
	}
	if _, err := os.Stat(path); err != nil {
		return "", false
	}
	builder := rt.hostBuilder()
	if builder == nil {
		return placementRefusalSentence, true
	}
	probeCtx, cancel := context.WithTimeout(ctx, placementProbeTimeout)
	defer cancel()
	_, status, err := builder.Status(probeCtx, rt.standingComputerID(), placementProbeJobID)
	if (err != nil && errors.Is(err, computerevent.ErrServiceRestricted)) || (err != nil && status == 0) {
		return placementRefusalSentence, true
	}
	if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
		log.Printf("selfdev: clear the placement refusal: %v", removeErr)
		return placementRefusalSentence, true
	}
	log.Printf("selfdev: the host build route answered (status %d); the placement refusal is lifted", status)
	return "", false
}
