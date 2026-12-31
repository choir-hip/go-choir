package coldpack

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/editiondoc"
	og "github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// A computer may contain more than one owner's graph. Never rank runs
// together or resolve a head through another owner's revision.
type ref struct{ owner, id string }
type guardFunc func(og.Object) (bool, error)
type snapshot struct {
	ctx      context.Context
	tx       *sql.Tx
	computer string
}

func buildGuard(ctx context.Context, tx *sql.Tx, opt ExportOptions) (guardFunc, error) {
	s := snapshot{ctx, tx, opt.Computer}
	switch opt.Kind {
	case "choir.management_task":
		return func(o og.Object) (bool, error) {
			var task types.ManagementTask
			if err := decode(o, &task); err != nil {
				return false, err
			}
			if task.State != types.ManagementTaskClosed {
				return false, errors.New("closed task metadata disagrees with body")
			}
			return true, match(o, required("task_id", task.TaskID), required("state", string(task.State)))
		}, nil
	case "choir.run":
		return s.runGuard()
	case "choir.lifecycle_command":
		return s.commandGuard()
	case "choir.texture_revision":
		return s.revisionGuard()
	}
	return nil, nil
}

// Read every protecting row, including recent rows and missing-body errors.
// Body bytes are decoded by scan just as for the pack stream.
func (s snapshot) visit(kind, extra string, visit func(og.Object) error, args ...any) error {
	rows, err := s.tx.QueryContext(s.ctx, logicalSelect+"WHERE h.computer_id=? AND h.object_kind=? "+extra, append([]any{s.computer, kind}, args...)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		o, err := scan(rows)
		if err != nil {
			return err
		}
		if err := visit(o); err != nil {
			return fmt.Errorf("cold pack reference %s: %w", o.CanonicalID, err)
		}
	}
	return rows.Err()
}

func decode(o og.Object, v any) error {
	if !utf8.Valid(o.Body) || !utf8.Valid(o.Metadata) {
		return errors.New("invalid UTF-8")
	}
	return json.Unmarshal(o.Body, v)
}

type field struct {
	key, value string
	optional   bool
}

func required(key, value string) field { return field{key, value, false} }
func optional(key, value string) field { return field{key, value, true} }

// Check the metadata indexes against the decoded object. Some writers
// omit references from the index (e.g. an idle agent's active run).
func match(o og.Object, fields ...field) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(o.Metadata, &m); err != nil {
		return err
	}
	for _, f := range fields {
		if strings.TrimSpace(f.value) != f.value || (!f.optional && f.value == "") {
			return fmt.Errorf("invalid %s", f.key)
		}
		raw, present := m[f.key]
		if !present && f.optional {
			continue
		}
		var indexed *string
		if json.Unmarshal(raw, &indexed) != nil || indexed == nil || *indexed != f.value {
			return fmt.Errorf("missing or inconsistent %s", f.key)
		}
	}
	return nil
}

func readRun(o og.Object) (types.RunRecord, error) {
	var r types.RunRecord
	if err := decode(o, &r); err != nil {
		return r, err
	}
	return r, match(o, required("run_id", r.RunID), required("agent_id", r.AgentID),
		required("state", string(r.State)), optional("trajectory_id", r.TrajectoryID))
}

func (s snapshot) runGuard() (guardFunc, error) {
	pins := map[ref]bool{}
	if err := s.visit("choir.agent", "", func(o og.Object) error {
		var a types.AgentRecord
		if err := decode(o, &a); err != nil {
			return err
		}
		pins[ref{o.OwnerID, a.ActiveRunID}] = true
		return match(o, required("agent_id", a.AgentID), optional("active_run_id", a.ActiveRunID))
	}); err != nil {
		return nil, err
	}
	if err := s.visit("choir.worker_update", "", func(o og.Object) error {
		var u types.CoagentSourcePacket
		if err := decode(o, &u); err != nil {
			return err
		}
		pins[ref{o.OwnerID, u.SourceRunID}] = true
		return match(o, required("update_id", u.UpdateID), optional("source_run_id", u.SourceRunID))
	}); err != nil {
		return nil, err
	}

	agents, trajectories := map[ref]int{}, map[ref]int{}
	type activation struct {
		run     ref
		created time.Time
	}
	latest := map[ref]activation{}
	err := s.visit("choir.run", "ORDER BY h.updated_at DESC,h.canonical_id DESC", func(o og.Object) error {
		r, err := readRun(o)
		if err != nil {
			return err
		}
		id, agent, tr := ref{o.OwnerID, r.RunID}, ref{o.OwnerID, r.AgentID}, ref{o.OwnerID, r.TrajectoryID}
		agents[agent]++
		if agents[agent] <= 2 {
			pins[id] = true
		}
		if tr.id != "" {
			trajectories[tr]++
			if trajectories[tr] <= 2 {
				pins[id] = true
			}
			// assembleLifecycleSnapshot chooses by creation, even when a
			// subsequent state change has reordered older runs.
			if r.CreatedAt.After(latest[tr].created) {
				latest[tr] = activation{id, r.CreatedAt}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, a := range latest {
		pins[a.run] = true
	}
	return func(o og.Object) (bool, error) {
		r, err := readRun(o)
		return r.State.Terminal() && !pins[ref{o.OwnerID, r.RunID}], err
	}, nil
}

func readCommand(o og.Object) (types.LifecycleCommandReceipt, error) {
	var c types.LifecycleCommandReceipt
	if err := decode(o, &c); err != nil {
		return c, err
	}
	return c, match(o, required("command_id", c.CommandID), required("trajectory_id", c.TrajectoryID))
}

func (s snapshot) commandGuard() (guardFunc, error) {
	trajectories, commands, open := map[ref]bool{}, map[ref]bool{}, map[ref]bool{}
	if err := s.visit("choir.run", "", func(o og.Object) error {
		r, err := readRun(o)
		if err != nil {
			return err
		}
		if !r.State.Terminal() {
			trajectories[ref{o.OwnerID, r.TrajectoryID}] = true
			// Engineering runs are self-channeled and carry this in metadata.
			if id, ok := r.Metadata["assignment_trajectory_id"]; ok {
				tr, ok := id.(string)
				if !ok || strings.TrimSpace(tr) == "" {
					return errors.New("invalid assignment trajectory")
				}
				trajectories[ref{o.OwnerID, tr}] = true
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if err := s.visit("choir.co_super_assignment", "", func(o og.Object) error {
		var a types.EngineeringAssignment
		if err := decode(o, &a); err != nil {
			return err
		}
		if err := match(o, required("assignment_id", a.AssignmentID), required("trajectory_id", a.Binding.TrajectoryID), required("disposition", string(a.Disposition))); err != nil {
			return err
		}
		if !a.Disposition.Terminal() {
			open[ref{o.OwnerID, a.AssignmentID}] = true
			trajectories[ref{o.OwnerID, a.Binding.TrajectoryID}] = true
			return collectCommandIDs(o, commands)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if err := s.visit("choir.co_super_assignment_report", "", func(o og.Object) error {
		var r types.EngineeringAssignmentReport
		if err := decode(o, &r); err != nil {
			return err
		}
		if err := match(o, required("assignment_id", r.AssignmentID), required("report_id", r.ReportID), required("trajectory_id", r.TrajectoryID)); err != nil {
			return err
		}
		if open[ref{o.OwnerID, r.AssignmentID}] {
			trajectories[ref{o.OwnerID, r.TrajectoryID}] = true
			if r.RecordCommandID == "" {
				commands[ref{o.OwnerID, "co-super-report:" + r.AssignmentID + ":" + r.ReportID}] = true
			}
			return collectCommandIDs(o, commands)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	// record_co_super_assignment receipts, like all engineering receipts,
	// are written on the assignment's binding trajectory.
	return func(o og.Object) (bool, error) {
		c, err := readCommand(o)
		return !trajectories[ref{o.OwnerID, c.TrajectoryID}] && !commands[ref{o.OwnerID, c.CommandID}], err
	}, nil
}

// Include nested capsule fate steps, attestations and pending reports.
func collectCommandIDs(o og.Object, pins map[ref]bool) error {
	var walk func(any) error
	walk = func(v any) error {
		switch x := v.(type) {
		case map[string]any:
			for k, child := range x {
				if k == "command_id" || k == "record_command_id" || k == "bind_command_id" || k == "report_command_id" {
					id, ok := child.(string)
					if !ok || strings.TrimSpace(id) == "" {
						return fmt.Errorf("invalid %s", k)
					}
					pins[ref{o.OwnerID, id}] = true
				} else if err := walk(child); err != nil {
					return err
				}
			}
		case []any:
			for _, child := range x {
				if err := walk(child); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, raw := range [][]byte{o.Body, o.Metadata} {
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		if err := walk(v); err != nil {
			return err
		}
	}
	return nil
}

func readRevision(o og.Object) (types.Revision, error) {
	var r types.Revision
	if err := decode(o, &r); err != nil {
		return r, err
	}
	return r, match(o, required("revision_id", r.RevisionID), optional("parent_revision_id", r.ParentRevisionID))
}

// Fetch notebook histories in one pass, even for long chains of user edits.
// Keep only parent links and follow only the current branch of each notebook.
func (s snapshot) pinNotebooks(notebooks map[ref]string, pins map[ref]bool) error {
	if len(notebooks) == 0 {
		return nil
	}
	docs := make([]string, 0, len(notebooks))
	for doc := range notebooks {
		docs = append(docs, doc.id)
	}
	raw, err := json.Marshal(docs)
	if err != nil {
		return err
	}
	type link struct{ doc, parent string }
	parents := map[ref]link{}
	if err := s.visit("choir.texture_revision", `AND json_extract(h.metadata,'$.doc_id') IN (SELECT value FROM json_each(?))`, func(o og.Object) error {
		r, err := readRevision(o)
		if err != nil {
			return err
		}
		doc := ref{o.OwnerID, r.DocID}
		if _, ok := notebooks[doc]; ok {
			parents[ref{o.OwnerID, r.RevisionID}] = link{r.DocID, r.ParentRevisionID}
		}
		return nil
	}, string(raw)); err != nil {
		return err
	}
	visited := map[ref]bool{}
	for doc, head := range notebooks {
		id := ref{doc.owner, head}
		for id.id != "" {
			parent, ok := parents[id]
			if !ok || parent.doc != doc.id || visited[id] {
				return errors.New("missing or cyclic notebook ancestry")
			}
			visited[id], pins[id] = true, true
			id.id = parent.parent
		}
	}
	return nil
}

// Legacy replay reads events by canonical object ID. Stored results are
// self-contained and do not perform this lookup.
func (s snapshot) pinResultEvents(events map[ref]bool, pins map[ref]bool) error {
	if len(events) == 0 {
		return nil
	}
	ids := make([]string, 0, len(events))
	for event := range events {
		ids = append(ids, event.id)
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	if err := s.visit("choir.lifecycle_event", `AND h.canonical_id IN (SELECT value FROM json_each(?))`, func(o og.Object) error {
		key := ref{o.OwnerID, o.CanonicalID}
		if !events[key] {
			return nil
		}
		var event types.LifecycleEvent
		if err := decode(o, &event); err != nil {
			return err
		}
		delete(events, key)
		for _, id := range event.ArtifactRefs {
			pins[ref{o.OwnerID, strings.TrimSpace(id)}] = true
		}
		return match(o, required("event_id", event.EventID))
	}, string(raw)); err != nil {
		return err
	}
	if len(events) != 0 {
		return errors.New("unresolved lifecycle result event")
	}
	return nil
}

func (s snapshot) revisionGuard() (guardFunc, error) {
	pins := map[ref]bool{}
	heads := map[ref]bool{}
	notebooks := map[ref]string{}
	if err := s.visit("choir.texture_document", "", func(o og.Object) error {
		var d types.Document
		if err := decode(o, &d); err != nil {
			return err
		}
		if d.CurrentRevisionID != "" {
			heads[ref{o.OwnerID, d.CurrentRevisionID}] = true
			if editiondoc.IsEditionTitle(d.Title) {
				notebooks[ref{o.OwnerID, d.DocID}] = d.CurrentRevisionID
			}
		}
		return match(o, required("doc_id", d.DocID), optional("current_revision_id", d.CurrentRevisionID))
	}); err != nil {
		return nil, err
	}
	if err := s.visit("choir.trajectory", "", func(o og.Object) error {
		var t types.TrajectoryRecord
		if err := decode(o, &t); err != nil {
			return err
		}
		if t.TerminalArtifactHeadRef != "" {
			heads[ref{o.OwnerID, t.TerminalArtifactHeadRef}] = true
		}
		return match(o, required("trajectory_id", t.TrajectoryID), optional("terminal_artifact_head_ref", t.TerminalArtifactHeadRef))
	}); err != nil {
		return nil, err
	}
	if err := s.pinNotebooks(notebooks, pins); err != nil {
		return nil, err
	}
	// Ordinary heads, including recent ones, retain one generation of parents.
	ids := make([]string, 0, len(heads))
	for h := range heads {
		ids = append(ids, h.id)
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	if err := s.visit("choir.texture_revision", `AND json_extract(h.metadata,'$.revision_id') IN (SELECT value FROM json_each(?))`, func(o og.Object) error {
		r, err := readRevision(o)
		if err != nil {
			return err
		}
		id := ref{o.OwnerID, r.RevisionID}
		if heads[id] {
			delete(heads, id)
			pins[id] = true
			pins[ref{o.OwnerID, r.ParentRevisionID}] = true
		}
		return nil
	}, string(raw)); err != nil {
		return nil, err
	}
	if len(heads) > 0 {
		return nil, errors.New("unresolved revision head")
	}
	if err := s.visit("choir.actor_wake_outbox", "", func(o og.Object) error {
		var w store.ActorWakeOutbox
		if err := decode(o, &w); err != nil {
			return err
		}
		if strings.TrimSpace(w.Kind) == "" {
			return errors.New("missing wake kind")
		}
		if w.Kind == "owner_revision" {
			var content struct {
				RevisionID string `json:"revision_id"`
			}
			if json.Unmarshal([]byte(w.Content), &content) != nil || strings.TrimSpace(content.RevisionID) == "" {
				return errors.New("invalid owner revision wake")
			}
			pins[ref{o.OwnerID, content.RevisionID}] = true
		}
		return match(o, required("update_id", w.UpdateID))
	}); err != nil {
		return nil, err
	}
	if err := s.visit("choir.commitment_record", "", func(o og.Object) error {
		var c types.CommitmentRecord
		if err := decode(o, &c); err != nil {
			return err
		}
		pin := func(id string) {
			if id = strings.TrimSpace(id); id != "" {
				pins[ref{o.OwnerID, id}] = true
			}
		}
		pin(c.SubjectRefs["revision_id"])
		if report := c.Report; report != nil {
			if beat := report.BeatDecision; beat != nil {
				for _, entry := range beat.OrderedEntries {
					pin(entry.RevisionID)
				}
			}
			if front := report.FrontDecision; front != nil {
				for _, entry := range front.Entries {
					pin(entry.RevisionID)
				}
			}
		}
		return match(o, required("record_id", c.RecordID))
	}); err != nil {
		return nil, err
	}
	events := map[ref]bool{}
	if err := s.visit("choir.lifecycle_command", "", func(o og.Object) error {
		c, err := readCommand(o)
		if err != nil {
			return err
		}
		result := c.StoredResult
		if result == nil {
			for _, event := range c.ResultEventRefs {
				events[ref{o.OwnerID, event}] = true
			}
			return nil
		}
		pins[ref{o.OwnerID, result.RevisionID}] = true
		if result.Document != nil {
			pins[ref{o.OwnerID, result.Document.CurrentRevisionID}] = true
		}
		pins[ref{o.OwnerID, result.Trajectory.TerminalArtifactHeadRef}] = true
		if turn := result.TextureTurn; turn != nil {
			pins[ref{o.OwnerID, turn.HeadRevisionID}] = true
			pins[ref{o.OwnerID, turn.PriorHeadRevisionID}] = true
		}
		if result.Revision != nil {
			if strings.TrimSpace(result.Revision.RevisionID) == "" {
				return errors.New("embedded revision missing ID")
			}
			pins[ref{o.OwnerID, result.Revision.RevisionID}] = true
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if err := s.pinResultEvents(events, pins); err != nil {
		return nil, err
	}
	return func(o og.Object) (bool, error) {
		r, err := readRevision(o)
		return !pins[ref{o.OwnerID, r.RevisionID}], err
	}, nil
}
