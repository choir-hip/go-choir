package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

type frontNominationItem struct {
	Ref          string `json:"nomination_ref"`
	Beat         string `json:"beat_slug"`
	Publication  string `json:"publication_id"`
	Revision     string `json:"revision_id"`
	Version      int    `json:"version_number"`
	Excerpt      string `json:"excerpt"`
	Significance string `json:"significance"`
	Uncertainty  string `json:"uncertainty"`
}

func (rt *Runtime) frontNominations(ctx context.Context, role string, exec toolregistry.ExecutionContext, cursor string) (json.RawMessage, error) {
	// Egress for other verbs can fall back to the execution that spawned
	// the worker. This read requires the evaluating cell's own identity.
	current := toolregistry.ExecutionContextFrom(ctx)
	run := current.RunRecord
	head, round := yaegikernel.DeliveredRecords(ctx, exec.RunID)
	if rt == nil || rt.store == nil || current != exec || role != deskmanifest.Front || exec.Role != role || exec.Profile != role || exec.AgentID != deskmanifest.FrontInbox ||
		exec.OwnerID == "" || exec.ComputerID == "" || exec.ComputerID != rt.cfg.ComputerID ||
		run == nil || run.RunID != exec.RunID || run.AgentID != exec.AgentID || run.AgentProfile != role ||
		run.OwnerID != exec.OwnerID || run.ComputerID != exec.ComputerID || head <= 0 || round <= 0 {
		return nil, errors.New("Front nominations require the current Front cell and its delivered records")
	}
	// The cursor can only skip results within this prefix. It never supplies
	// the query cutoff. A changed prefix can invalidate even the first pin.
	prefix := fmt.Sprintf("%d.%d.", head, round)
	offset := 0
	if cursor != "" {
		var err error
		offset, err = strconv.Atoi(strings.TrimPrefix(cursor, prefix))
		if err != nil || offset <= 0 || cursor != prefix+strconv.Itoa(offset) {
			return nil, errors.New("invalid or stale nomination cursor, restart with an empty cursor")
		}
	}
	const pageSize = 6
	page := struct {
		Items  []frontNominationItem `json:"items"`
		Next   string                `json:"next_cursor"`
		Labels []string              `json:"provenance_labels"`
	}{Items: make([]frontNominationItem, 0, pageSize)}
	labels := types.NewLabelSet(types.LabelWorldUntrusted)
	seen := 0
	err := rt.walkActiveNominations(newsKernelReader(ctx), exec.OwnerID, exec.ComputerID, deskmanifest.FrontInbox, head, round, nil, func(pin liveNomination, n types.BeatNomination, source types.LabelSet) bool {
		labels = labels.Union(source)
		if seen < offset {
			seen++
			return true
		}
		if len(page.Items) == pageSize {
			page.Next = prefix + strconv.Itoa(seen)
			return false
		}
		s := pin.story
		page.Items = append(page.Items, frontNominationItem{
			Ref: pin.ref, Beat: pin.slug, Publication: s.PublicationID,
			Revision: s.RevisionID, Version: s.VersionNumber,
			Excerpt: clipMark(s.Text, 240), Significance: clipMark(n.Significance, 160),
			Uncertainty: clipMark(n.Uncertainty, 100),
		})
		seen++
		return true
	})
	if err != nil {
		return nil, err
	}
	page.Labels = labels.Strings()
	raw, err := json.Marshal(page)
	if len(raw) > deskCastMaxResponseBytes {
		return nil, errors.New("Front nomination page exceeds cast response bound")
	}
	return raw, err
}
