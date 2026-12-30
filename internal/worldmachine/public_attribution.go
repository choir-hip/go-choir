package worldmachine

import (
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// PublicAttribution rechecks the current graph, including the subject and
// source backings. A previously public link may since have become private.
func PublicAttribution(snap *Snapshot, id string, at time.Time) (AttributedClaimInput, bool) {
	if snap == nil {
		return AttributedClaimInput{}, false
	}
	return (&attributionReader{snap: snap}).publicAttribution(id, at)
}

// ProjectedAttribution decodes a claim event from PublicSpeakerClaims.
func ProjectedAttribution(ev Event) (AttributedClaimInput, bool) {
	var a AttributedClaimInput
	ok := readAttribution(ev, &a)
	return a, ok
}

func (r *attributionReader) publicAttribution(id string, at time.Time) (AttributedClaimInput, bool) {
	snap := r.snap
	var a AttributedClaimInput
	ev := snap.Events[id]
	if !readAttribution(ev, &a) || a.StatedAt.After(at) || !capturesAvailable(snap, a.SourceCaptureIDs, at) ||
		strings.Contains(strings.ToLower(ev.Payload.Claim.Summary), "owner_private:") || !types.ValidSubbeatClaimID(a.SpeakerEntityID) {
		return AttributedClaimInput{}, false
	}
	if _, _, err := r.claimLinks(a); err != nil {
		return AttributedClaimInput{}, false
	}
	return a, true
}

// PublicSpeakerClaims partitions the visible attribution events in one pass.
// Each projection contains only the sources referenced by visible events.
func PublicSpeakerClaims(snap *Snapshot, speaker string, at time.Time) map[string]*Snapshot {
	if snap == nil {
		return nil
	}
	reader := attributionReader{snap: snap}
	out := make(map[string]*Snapshot)
	for id, ev := range snap.Events {
		if !strings.HasPrefix(id, claimPrefix) || speaker != "" && ev.Envelope.AuthorEntityID != speaker {
			continue
		}
		a, ok := reader.publicAttribution(id, at)
		if !ok {
			continue
		}
		part := out[a.SpeakerEntityID]
		if part == nil {
			part = &Snapshot{Sources: map[string]Source{}, Events: map[string]Event{}}
			out[a.SpeakerEntityID] = part
		}
		part.Events[id] = ev
		for _, src := range a.SourceCaptureIDs {
			part.Sources[src] = snap.Sources[src]
		}
		if st, ok := claimVerdict(snap, id, at); ok {
			verdict := snap.Events[settlementID(id)]
			if _, err := reader.captureLinks(st.EvidenceCaptureIDs); err == nil && !strings.Contains(strings.ToLower(verdict.Payload.Claim.Summary), "owner_private:") {
				part.Events[settlementID(id)] = verdict
				for _, src := range st.EvidenceCaptureIDs {
					part.Sources[src] = snap.Sources[src]
				}
			}
		}
	}
	return out
}
