package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

type projectionJob struct {
	owner, computer, event, story string
	members                       []store.EventMembership
	meta                          map[string]routerCaptureMeta
}

type projectionWorker struct {
	mu      sync.Mutex
	jobs    chan projectionJob
	cancel  context.CancelFunc
	done    chan struct{}
	stopped bool
}

func (w *projectionWorker) stop() {
	w.mu.Lock()
	w.stopped = true
	if w.cancel != nil {
		w.cancel()
	}
	done := w.done
	w.mu.Unlock()
	if done != nil {
		<-done
	}
}

// The router owns its mutable metadata cache. Copy only this generation's
// entries. Quiet attaches may lack metadata, so the worker fills those gaps.
func (rt *Runtime) enqueueProjection(owner, computer string, v eventShadowView, story string, cache map[string]routerCaptureMeta) {
	if !lawL9Corroborated(v.Publishers, v.Origins) {
		return
	}
	p, ok := rt.storyPublisher().(*httpStoryPublisher)
	if !ok || p.platformURL == "" {
		return
	}
	w := &rt.projections
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return
	}
	if w.jobs == nil {
		w.jobs = make(chan projectionJob, 64)
		w.done = make(chan struct{})
		ctx, cancel := context.WithCancel(context.Background())
		w.cancel = cancel
		go rt.runProjectionWorker(ctx, p)
	}
	j := projectionJob{owner: owner, computer: computer, event: v.EventID, story: story, meta: make(map[string]routerCaptureMeta)}
	for _, m := range v.Members {
		if m.Tentative {
			continue
		}
		if len(j.members) == 64 {
			return
		}
		j.members = append(j.members, m)
		if meta, ok := cache[m.CaptureID]; ok {
			j.meta[m.CaptureID] = meta
		}
	}
	select {
	case w.jobs <- j:
	default: // Drop this generation rather than delay routing.
	}
}

func (rt *Runtime) runProjectionWorker(ctx context.Context, p *httpStoryPublisher) {
	w := &rt.projections
	defer close(w.done)
	heads := make(map[string]string)
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case j := <-w.jobs:
			call, cancel := context.WithTimeout(ctx, 30*time.Second)
			rt.exportProjection(call, p, j, heads)
			cancel()
		}
	}
}

func projectionPrivate(s string) bool {
	return strings.Contains(strings.ToLower(s), types.LabelOwnerPrivatePrefix)
}

// Derive every public field from the verified subset. The shadow headline,
// tentative members and unconfirmed story match are never public evidence.
func (rt *Runtime) buildProjection(ctx context.Context, j projectionJob, prior string) (types.EventProjection, bool) {
	e := types.EventProjection{SchemaVersion: types.EventProjectionSchemaV1, EventID: j.event, ComputerID: j.computer, PredecessorID: prior, BeatSlug: worldmachine.NewsroomRoleOffbeats, Status: "developing"}
	if j.owner == "" || strings.TrimSpace(j.owner) != j.owner || projectionPrivate(j.owner) || !types.ValidProjectionEventID(j.event) {
		return e, false
	}
	publishers, origins := map[string]bool{}, map[string]bool{}
	canonical := false
	for _, m := range j.members {
		if m.Tentative {
			continue
		}
		id := m.CaptureID
		kind, _, _, err := objectgraph.ParseCanonicalID(id)
		if err != nil || kind != "choir.web_capture" || projectionPrivate(id) || m.OwnerID != j.owner || m.ComputerID != j.computer || m.EventID != j.event || m.CapturedAt.IsZero() {
			return e, false
		}
		meta := rt.readRouterCaptureMeta(ctx, id, j.meta)
		if !meta.Verified || !meta.Public || meta.CaptureID != id || meta.Labels.OwnerPrivate() ||
			projectionPrivate(meta.Title) || projectionPrivate(meta.Lead) {
			return e, false
		}
		for _, l := range meta.Labels {
			if !types.ValidLabel(l) || projectionPrivate(l) {
				return e, false
			}
		}
		e.ProvenanceLabels = append(e.ProvenanceLabels, meta.Labels...)
		e.SourceCaptureIDs = append(e.SourceCaptureIDs, id)
		canonical = canonical || eventID(j.computer, id) == j.event
		if e.Title == "" && meta.Title != "" {
			e.Title = intakeClip(meta.Title, 255)
			e.Summary = intakeClip(meta.Lead, 4095)
		}
		if e.FirstSeenAt.IsZero() || m.CapturedAt.Before(e.FirstSeenAt) {
			e.FirstSeenAt = m.CapturedAt
		}
		if m.CapturedAt.After(e.UpdatedAt) {
			e.UpdatedAt = m.CapturedAt
		}
		if pub, origin := eventMembershipCountedOrigin(m); pub != "" {
			publishers[pub] = true
			origins[origin] = true
		}
	}
	if !canonical || !lawL9Corroborated(publishers, origins) {
		return e, false
	}
	e.OutletCount = len(publishers)
	e.ProvenanceLabels = types.NewLabelSet(e.ProvenanceLabels...)
	rt.linkProjectionStory(ctx, j, &e)
	e = types.NormalizeEventProjection(e)
	return e, types.ValidateEventProjection(e) == nil
}

var projectionEntityID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._-]{0,127}$`)

// Only the host's publication assignment pins a specific live revision.
// Store B checks policy on the canonical publication version, not the bare
// document name or the newsroom's short publication ID.
func (rt *Runtime) linkProjectionStory(ctx context.Context, j projectionJob, e *types.EventProjection) {
	if rt.store == nil || j.story == "" || projectionPrivate(j.story) {
		return
	}
	ctx = withKernelReader(ctx)
	o, c := j.owner, j.computer
	d, err := rt.store.GetLifecycleDocument(ctx, o, c, j.story)
	if err != nil || d.CurrentRevisionID == "" {
		return
	}
	rev, err := rt.store.GetLifecycleRevision(ctx, o, c, d.CurrentRevisionID)
	if err != nil || types.LabelsFromMetadata(rev.Metadata).OwnerPrivate() {
		return
	}
	ent, _, err := rt.store.WorldMachine(o, c).GetEntity(wmKernelContext(ctx), worldmachine.NewsroomStoryEntityID(j.story))
	if err != nil {
		return
	}
	beat := firstNonEmpty(worldmachine.NewsroomBeatSlug(ent.ParentEntityID), worldmachine.NewsroomRoleOffbeats)
	pin := types.NewsroomEntry{PublicationID: types.StoryPublicationID(o, j.story), RevisionID: rev.RevisionID, VersionNumber: types.RevisionNumber(rev.VersionNumber)}
	story, err := rt.publishedPin(ctx, o, c, beat, pin)
	if err != nil || story.DocID != j.story {
		return
	}
	version := pin.PublicationID + "-v" + strconv.Itoa(pin.VersionNumber)
	id, err := objectgraph.BuildCanonicalID("choir.publication_version", o, objectgraph.StableSuffixFromKey(version))
	if err != nil {
		return
	}
	e.StoryDocumentIDs = []string{id}
	e.BeatSlug, e.Status = beat, "published"
	var meta struct {
		Entities []string `json:"topical_entities"`
	}
	if json.Unmarshal(rev.Metadata, &meta) != nil {
		return
	}
	seen := map[string]bool{}
	for _, id := range meta.Entities {
		if !seen[id] && projectionEntityID.MatchString(id) && !projectionPrivate(id) {
			seen[id] = true
			e.EntityIDs = append(e.EntityIDs, id)
			if len(e.EntityIDs) == 64 {
				break
			}
		}
	}
}

func (rt *Runtime) exportProjection(ctx context.Context, p *httpStoryPublisher, j projectionJob, heads map[string]string) {
	key := eventKey(j.owner, j.computer) + "\x00" + j.event
	e, ok := rt.buildProjection(ctx, j, heads[key])
	if !ok {
		return
	}
	req := types.EventProjectionRequest{OwnerID: j.owner, ComputerID: j.computer, Projection: e}
	for attempt := 0; attempt < 3 && ctx.Err() == nil; attempt++ {
		var ack struct {
			Event string `json:"event_id"`
			ID    string `json:"projection_id"`
		}
		call, cancel := context.WithTimeout(ctx, 6*time.Second)
		err := p.post(call, p.platformURL, types.EventProjectionPath, req, &ack)
		cancel()
		if err == nil {
			if ack.Event != e.EventID || !strings.HasPrefix(ack.ID, "sha256:") || !types.ValidProjectionEventID(ack.ID) {
				log.Printf("event projection: invalid acknowledgement event=%s", e.EventID)
				return
			}
			heads[key] = ack.ID
			return
		}
		var status *platformStatusError
		code := 0
		if errors.As(err, &status) {
			code = status.Status
		}
		// A conflict gives no head. Never guess a predecessor or replay a
		// stale payload. A subsequent generation is a separate submission.
		if attempt == 2 || code != 0 && code < 500 && code != http.StatusRequestTimeout && code != http.StatusTooManyRequests {
			log.Printf("event projection: export failed event=%s status=%d attempts=%d", e.EventID, code, attempt+1)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After((100 * time.Millisecond) << attempt):
		}
	}
}
