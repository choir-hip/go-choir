package agentcore

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// Bound the whole story lookup independently of capture RPCs. A cache
// miss must never queue behind a shared snapshot rebuild.
const storyCitationTimeout = 3 * time.Second

type citationStoryRef struct{ url, hint string }

type citationReads struct {
	wm        *worldmachine.Store
	warm      *worldmachine.Snapshot
	revisions *worldmachine.Snapshot
	loaded    bool
}

func openCitationReads(wm *worldmachine.Store) (*citationReads, func()) {
	if snap, release, ok := wm.TryAcquireSharedSnapshot(); ok {
		return &citationReads{wm: wm, warm: snap}, release
	}
	return &citationReads{wm: wm}, func() {}
}

func (r *citationReads) storyID(ctx context.Context, rt *Runtime, owner, computer string, ref citationStoryRef, exclude string) string {
	if err := ctx.Err(); err != nil {
		return ""
	}
	if r.warm != nil {
		return rt.resolveChoirStoryRevEventID(ctx, r.warm, owner, computer, ref.url, ref.hint, exclude)
	}
	// A direct revision reference needs no publication candidate discovery.
	// URL references must still bind any explicit revision to the named doc.
	if !r.loaded && !strings.Contains(ref.url, "://") {
		if id := directStoryRevision(ref.hint, exclude, func(id string) worldmachine.Event { return r.event(ctx, id) }); id != "" {
			return id
		}
	}
	if !r.loaded {
		r.loaded = true
		var err error
		r.revisions, err = r.wm.TextureRevisionEvents(ctx)
		if err != nil {
			log.Printf("worldmachine: read Texture revision candidates: %v", err)
		}
	}
	return rt.resolveChoirStoryRevEventID(ctx, r.revisions, owner, computer, ref.url, ref.hint, exclude)
}

func directStoryRevision(hint, exclude string, event func(string) worldmachine.Event) string {
	hint = strings.TrimSpace(hint)
	if hint == "" {
		return ""
	}
	for _, id := range []string{hint, wmTextureRevEventID(hint)} {
		if !strings.HasPrefix(id, "wm:texture_rev:") {
			continue
		}
		ev := event(id)
		if _, valid := isResolvableChoirStoryRevEvent(ev, exclude); valid && ev.Envelope.ID == id {
			return id
		}
	}
	return ""
}

func (r *citationReads) event(ctx context.Context, id string) worldmachine.Event {
	if r.warm != nil {
		return r.warm.Events[id]
	}
	ev, _, err := r.wm.GetEvent(ctx, id)
	if err != nil {
		log.Printf("worldmachine: read citation event %s: %v", id, err)
	}
	return ev
}

func (r *citationReads) captureTarget(ctx context.Context, captureID string) string {
	id := worldmachine.CaptureSourceID(captureID)
	var backing worldmachine.Backing
	var ok bool
	if r.warm != nil {
		backing, ok = r.warm.Backings[id]
	} else {
		var err error
		backing, ok, err = r.wm.GetBacking(ctx, id)
		if err != nil {
			log.Printf("worldmachine: read citation backing %s: %v", id, err)
			ok = false
		}
	}
	if ok && strings.TrimSpace(backing.EventID) != "" {
		return backing.EventID
	}
	if candidate := worldmachine.CaptureOutcomeEventID(captureID); r.event(ctx, candidate).Envelope.ID == candidate {
		return candidate
	}
	return ""
}
