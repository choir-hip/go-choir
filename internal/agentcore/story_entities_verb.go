package agentcore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// choir.Relate, the research desk's record of what a published story is
// about (docs/problems/related-stories-no-entity-layer-2026-10-26.md, slice a;
// design docs/reports/related-stories-graph-design-2026-10-19.md
// §3.2, §6 and §11 slice 1). A research cell has read the story and asked
// System 1, per candidate entity, whether the story is centrally or
// incidentally about it; this host step checks each attachment against the
// System 1 answer it cites, asks the platform validate-only (which holds the
// entity rows and refuses a duplicate name, R1), writes one story.entities
// event on the computer's tape, and exports the attachments to Store B.
//
// What it guarantees, as choir.RelateStories does (story_relation_verb.go):
//   - research only, and only with the research.related_story setting on
//     (on by default since 2026-12-19; off remains the rollback);
//   - every role rests on an answered System 1 question of this run whose
//     choices include it; the probability is read from that answer;
//   - the desk decides: a role System 1 did not rank first needs a reason of
//     at least 20 characters, and the record says it overrode;
//   - a new entity's id is the host's (types.MintedEntityID, or wd:Q<n>), so
//     two calls naming it alike name one node;
//   - the platform is asked first, so the tape holds no attachment that could
//     never become an edge; the tape is then the authority (R7) and the export
//     a re-runnable projection: a repeat records nothing new and exports
//     again, carrying the description of an entity this tape minted;
//   - nothing resumes (restart rule): a crash between the record and the
//     export leaves the record and no edge until the desk repeats the call.

const storyEntitiesPhaseRecorded = "recorded"

type relateAttached struct {
	EntityID    string  `json:"entity_id"`
	Name        string  `json:"name,omitempty"`
	Role        string  `json:"role"`
	New         bool    `json:"new"`
	Probability float64 `json:"probability"`
	Top         bool    `json:"top"`
	Overrode    bool    `json:"overrode"`
	Replayed    bool    `json:"replayed"`
}

type relateResult struct {
	Story    string           `json:"story"`
	Attached []relateAttached `json:"attached"`
	Exported bool             `json:"exported"`
	// ExportPending: the desk's own story is not published yet; the record
	// is exported when it publishes.
	ExportPending bool   `json:"export_pending,omitempty"`
	ExportError   string `json:"export_error,omitempty"`
}

// storyEntityAttachment is one attachment as the tape records it.
type storyEntityAttachment struct {
	EntityID   string `json:"entity_id"`
	Name       string `json:"name,omitempty"`
	Type       string `json:"type,omitempty"`
	WikidataID string `json:"wikidata_id,omitempty"`
	New        bool   `json:"new,omitempty"`
	// Role is the entity's role in the story (central or incidental). The
	// tape name is entity_role: the store's vocabulary write guard reads a
	// leaf named "role" as a desk role and refuses central and incidental.
	Role        string  `json:"entity_role"`
	Probability float64 `json:"probability"`
	Top         bool    `json:"top"`
	Overrode    bool    `json:"overrode"`
	Reason      string  `json:"reason,omitempty"`
	JudgmentRef string  `json:"judgment_ref"`
	QuestionID  string  `json:"question_id"`
	// Source is existing, extracted or research_named when the run held
	// its story's analysis (story_entities_source.go).
	Source string `json:"source,omitempty"`
	// The type basis of an extracted mint: the analysis's type answer, its
	// top choice, and whether the desk chose another.
	TypeJudgmentRef string `json:"type_judgment_ref,omitempty"`
	TypeQuestionID  string `json:"type_question_id,omitempty"`
	TypeTop         string `json:"type_top,omitempty"`
	TypeOverrode    bool   `json:"type_overrode,omitempty"`
}

type storyEntitiesRecord struct {
	Computer    string                  `json:"computer_id"`
	Story       string                  `json:"story"`
	Attachments []storyEntityAttachment `json:"attachments"`
	Model       string                  `json:"model,omitempty"`
	// Review is the record's review when the run held its story's analysis.
	Review *types.StoryEntityReview `json:"review,omitempty"`
}

// StoryEntityPublisher is the optional third face of a StoryPublisher: it
// exports the research desk's entity attachments (choir.Relate).
// ValidateEntities runs every check the export runs and writes nothing; the
// verb calls it before the tape record. A publisher without these cannot
// check or export, and the verb records nothing.
type StoryEntityPublisher interface {
	ValidateEntities(ctx context.Context, req types.StoryEntitiesRequest) error
	PublishEntities(ctx context.Context, req types.StoryEntitiesRequest) error
}

func (rt *Runtime) relateEgress(ctx context.Context, deskRole string, exec toolregistry.ExecutionContext, payload json.RawMessage) (json.RawMessage, error) {
	if !deskmanifest.SpawnsResearch(deskRole) {
		return nil, fmt.Errorf("choir.Relate belongs to the research desk; this session is %q", deskRole)
	}
	if rt == nil || rt.store == nil {
		return nil, fmt.Errorf("choir.Relate host unavailable")
	}
	owner, computer, runID := strings.TrimSpace(exec.OwnerID), strings.TrimSpace(exec.ComputerID), strings.TrimSpace(exec.RunID)
	if owner == "" || computer == "" || runID == "" {
		return nil, fmt.Errorf("choir.Relate needs a run with an owner and a computer")
	}
	if !rt.computerSettingOn(ctx, owner, computer, store.SettingResearchRelatedStory) {
		return nil, fmt.Errorf("choir.Relate is off on this computer: the owner turns on the %s setting", store.SettingResearchRelatedStory)
	}
	var req yaegikernel.RelatePayload
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return nil, fmt.Errorf("choir.Relate: decode the call: %w", err)
	}
	req, err := yaegikernel.ValidateRelate(req)
	if err != nil {
		return nil, err
	}
	ownStory := rt.ownStoryOf(ctx, exec.AgentID, owner, computer)
	if req.Story == yaegikernel.RelateOwnStory {
		if _, err := rt.researchDeskDoc(ctx, exec.AgentID, owner, computer); err != nil {
			return nil, err
		}
		req.Story = ownStory
	}
	own := ownStory != "" && req.Story == ownStory

	// relationMu covers the tape read, the platform's check and the record,
	// so a concurrent call cannot record the same attachment meanwhile; it
	// is released before the export, as choir.RelateStories does.
	rt.relationMu.Lock()
	locked := true
	defer func() {
		if locked {
			rt.relationMu.Unlock()
		}
	}()
	tape, err := rt.system1ChannelTape(ctx, owner, computer)
	if err != nil {
		return nil, fmt.Errorf("choir.Relate: read the tape: %w", err)
	}
	answered := map[string]types.EventRecord{}
	// noCandidates: this run's analysis of the story was built and found no
	// candidate (review 324 F1), the basis of an empty list.
	noCandidates := false
	latest := map[string]string{}                // story, entity -> the latest recorded role
	minted := map[string]storyEntityAttachment{} // entities this tape minted
	for _, ev := range tape {
		switch {
		case ev.Kind == types.EventSystem1Judgment && ev.Phase == system1PhaseAnswered && ev.RunID == runID:
			answered[ev.EventID] = ev
		case ev.Kind == types.EventStoryEntities && ev.Phase == storyEntitiesPhaseAnalysisUnanswered && ev.RunID == runID:
			var marker analysisUnanswered
			if json.Unmarshal(ev.Payload, &marker) == nil && marker.Story == req.Story && marker.Candidates == 0 && marker.Error == "" {
				noCandidates = true
			}
		case ev.Kind == types.EventStoryEntities && ev.Phase == storyEntitiesPhaseRecorded:
			var rec storyEntitiesRecord
			if json.Unmarshal(ev.Payload, &rec) != nil || (rec.Computer != "" && rec.Computer != computer) {
				continue
			}
			for _, a := range rec.Attachments {
				// The tape is read oldest first, so the last record wins.
				latest[entityAttachmentKey(rec.Story, a.EntityID)] = a.Role
				// The tape is read oldest first: the first record of a
				// minted id is the description its row was minted with.
				if _, seen := minted[a.EntityID]; a.New && !seen {
					minted[a.EntityID] = a
				}
			}
		}
	}

	// Check every attachment before recording any.
	var attachments []storyEntityAttachment
	result := relateResult{Story: req.Story}
	model := ""
	analysed := readAnalysisBasis(answered, req.Story)
	if len(req.Entities) == 0 && !analysed.present && !noCandidates {
		return nil, fmt.Errorf("choir.Relate needs at least one entity: an empty list records that your story is about none of its candidates, and it needs this run's choir.StoryAnalysis() of the story")
	}
	var counts types.StoryEntityCounts
	var gaps []string
	for i, e := range req.Entities {
		basis, err := system1ChoiceBasis(e.JudgmentRef, e.QuestionID, e.Role, answered, computer)
		if err != nil {
			return nil, fmt.Errorf("choir.Relate: entity %d: %w; ask with the choices %s, %s and not_about", i+1, err, types.EntityRoleCentral, types.EntityRoleIncidental)
		}
		if !basis.top && utf8.RuneCountInString(e.Reason) < yaegikernel.RelateStoriesMinOverrideReasonRunes {
			return nil, fmt.Errorf("choir.Relate: entity %d: System 1 did not rank %s first (it gave %.2f); you decide, so give a reason of at least %d characters", i+1, e.Role, basis.probability, yaegikernel.RelateStoriesMinOverrideReasonRunes)
		}
		if model == "" {
			model = basis.model
		}
		a := storyEntityAttachment{EntityID: e.ResolvedID(), Role: e.Role, Probability: basis.probability, Top: basis.top, Overrode: !basis.top,
			Reason: e.Reason, JudgmentRef: e.JudgmentRef, QuestionID: e.QuestionID}
		if e.EntityID == "" {
			a.Name, a.Type, a.WikidataID, a.New = e.Name, e.Type, e.WikidataID, true
		}
		if analysed.present {
			if err := analysed.applySource(i+1, e, &a, &counts, &gaps); err != nil {
				return nil, err
			}
			if a.Overrode || a.TypeOverrode {
				counts.Overridden++
			}
		}
		attachments = append(attachments, a)
		result.Attached = append(result.Attached, relateAttached{EntityID: a.EntityID, Name: a.Name, Role: a.Role, New: a.New,
			Probability: a.Probability, Top: a.Top, Overrode: a.Overrode, Replayed: latest[entityAttachmentKey(req.Story, a.EntityID)] == a.Role})
	}

	export := types.StoryEntitiesRequest{OwnerID: owner, ComputerID: computer, Story: req.Story}
	for _, a := range attachments {
		e := types.StoryEntity{EntityID: a.EntityID, Role: a.Role}
		switch {
		case a.New:
			e.Name, e.Type, e.WikidataID, e.New = a.Name, a.Type, a.WikidataID, true
		default:
			// An entity this tape minted carries its description, so a repeat
			// after a failed export can still write its row.
			if m, ok := minted[a.EntityID]; ok {
				e.Name, e.Type, e.WikidataID, e.New = m.Name, m.Type, m.WikidataID, true
			}
		}
		export.Entities = append(export.Entities, e)
	}

	// The record's review, under the id the record will take.
	recordID := uuid.New().String()
	if analysed.present || noCandidates {
		export.Review = analysed.buildReview(recordID, counts, gaps, attachments, rt.analyses.built(runID+"\x00"+deskDocOf(exec.AgentID)))
	}

	publisher, ok := rt.storyPublisher().(StoryEntityPublisher)
	if !ok || publisher == nil {
		return nil, rt.relatePlatformFailed(ctx, exec, owner, computer, runID, req.Story,
			fmt.Errorf("no platform to check the entities with (choir.platform_url is not set on this computer)"))
	}
	// Ask the platform before anything is recorded.
	// The desk's own story may not be published yet: the check is pending,
	// every entity check without the published-story check (slice c).
	check := export
	check.ValidateOnly, check.Pending = true, own
	vctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storyRelationExportTimeout)
	err = publisher.ValidateEntities(vctx, check)
	cancel()
	if err != nil {
		log.Printf("story entities: the platform did not take %d attachments of %s on run %s: %v", len(export.Entities), req.Story, runID, err)
		if platformRefused(err) {
			// The platform judged the call: the desk can fix it.
			return nil, fmt.Errorf("choir.Relate: nothing was recorded, the platform did not take the entities: %w", err)
		}
		return nil, rt.relatePlatformFailed(ctx, exec, owner, computer, runID, req.Story, err)
	}

	// Record: the tape first, only what it does not hold yet.
	var fresh []storyEntityAttachment
	for i, a := range attachments {
		if result.Attached[i].Replayed {
			continue
		}
		fresh = append(fresh, a)
	}
	// An empty call records its review alone: the story is about none of
	// its candidates.
	if len(fresh) > 0 || len(attachments) == 0 {
		if err := rt.appendStoryEntitiesEvent(ctx, exec, owner, computer, runID, recordID, storyEntitiesRecord{Computer: computer, Story: req.Story, Attachments: fresh, Model: model, Review: export.Review}); err != nil {
			log.Printf("story entities: record %s on run %s: %v", req.Story, runID, err)
			return nil, fmt.Errorf("choir.Relate: the attachments could not be recorded on the tape, so they are not exported: %w", err)
		}
	}

	rt.relationMu.Unlock()
	locked = false

	// Export: a projection of the tape; a failure leaves the record.
	ectx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storyRelationExportTimeout)
	err = publisher.PublishEntities(ectx, export)
	cancel()
	switch {
	case err != nil && own && platformNotPublished(err):
		// Checked pending, refused on write: the story is not published
		// yet. The record goes out when it publishes (publishStoryVersion).
		result.ExportPending = true
	case err != nil:
		result.ExportError = err.Error()
		log.Printf("story entities: export of %d attachments of %s on run %s failed: %v", len(export.Entities), req.Story, runID, err)
	default:
		result.Exported = true
	}
	return json.Marshal(result)
}

// deskDocOf is the doc named by a research desk's agent id, normalised as
// researchDeskDoc does, so the analysis memo key matches.
func deskDocOf(agentID string) string {
	doc, _ := strings.CutPrefix(strings.TrimSpace(agentID), deskmanifest.ResearcherName()+":")
	return strings.TrimSpace(doc)
}

// storyRuleDoc is the doc of a research desk bound to a publish-auto story:
// the story-entity finish/prompt rules and analysis apply only to a desk
// whose story publishes to the paper, never to every research:<doc> desk on
// an owner computer (docs/problems/default-off-switches-audit-2026-11-03.md,
// keying the story rules on publication so the setting can default on).
func (rt *Runtime) storyRuleDoc(ctx context.Context, agentID, owner, computer string) (string, bool) {
	if rt == nil || rt.store == nil {
		return "", false
	}
	// Routing reads the story's document to key the rules; as the wake
	// test pins, that is the host reading on the custodian's behalf, not
	// the research desk reading Texture's data.
	ctx = objectgraph.WithCustodianReader(ctx, "choir.texture_document")
	doc, err := rt.researchDeskDoc(ctx, agentID, owner, computer)
	if err != nil {
		return "", false
	}
	record, err := rt.store.GetLifecycleDocument(ctx, owner, computer, doc)
	if err != nil || strings.TrimSpace(record.TrajectoryID) == "" {
		return "", false
	}
	trajectory, err := rt.store.GetLifecycleTrajectory(ctx, owner, computer, record.TrajectoryID)
	if err != nil || !types.StoryPublishesAuto(trajectory) {
		return "", false
	}
	return doc, true
}

// researchDeskDoc is the doc a research desk is bound to: its agent id is
// research:<doc> (the inbox id the desks use) and the doc is a lifecycle
// document of the owner on this computer. A desk bound to no doc has no own
// story to name.
func (rt *Runtime) researchDeskDoc(ctx context.Context, agentID, owner, computer string) (string, error) {
	// An existence check the host makes on the desk's behalf: Texture's
	// document, read as its custodian even on the research desk's context
	// (S3 review B3, texture_document|desk:research).
	ctx = objectgraph.WithCustodianReader(ctx, "choir.texture_document")
	doc, ok := strings.CutPrefix(strings.TrimSpace(agentID), deskmanifest.ResearcherName()+":")
	doc = strings.TrimSpace(doc)
	if !ok || doc == "" {
		return "", fmt.Errorf("choir.Relate: this research desk is bound to no story, so it has no own story to name; name the story's publication_id")
	}
	if deskmanifest.IsResearchSubbeatInbox(agentID) {
		return "", fmt.Errorf("choir.Relate: this subbeat research desk is bound to no story, so it has no own story to name; name the story's publication_id")
	}
	if _, err := rt.store.GetLifecycleDocument(ctx, owner, computer, doc); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return "", fmt.Errorf("choir.Relate: this research desk is bound to no story on this computer (no document %q), so it has no own story to name; name the story's publication_id", doc)
		}
		return "", fmt.Errorf("choir.Relate: read the desk's story: %w", err)
	}
	return doc, nil
}

// storyEntitiesPhasePlatformFailed marks a Relate call of a run that the
// platform could not answer (no platform, a transport error, a 5xx). It
// frees that run's final Report from the finish rule (review 304 item 2);
// it attaches nothing.
const storyEntitiesPhasePlatformFailed = "platform_failed"

// relatePlatformFailed records that this run's Relate failed on the
// platform's side and returns the cell's error. A host-side refusal is not
// one: it returns before this, and the rule still holds.
func (rt *Runtime) relatePlatformFailed(ctx context.Context, exec toolregistry.ExecutionContext, owner, computer, runID, story string, cause error) error {
	raw, err := json.Marshal(map[string]any{"computer_id": computer, "story": story, "error": cause.Error()})
	if err == nil {
		ev := types.EventRecord{EventID: uuid.New().String(), Timestamp: time.Now().UTC(), RunID: runID, OwnerID: owner, AgentID: exec.AgentID,
			ChannelID: system1Channel(computer), Kind: types.EventStoryEntities, Phase: storyEntitiesPhasePlatformFailed, Payload: raw}
		err = rt.store.AppendEvent(context.WithoutCancel(ctx), &ev)
	}
	if err != nil {
		log.Printf("story entities: record the platform failure of %s on run %s: %v", story, runID, err)
		return fmt.Errorf("choir.Relate: nothing was recorded, the platform could not be asked: %w", cause)
	}
	return fmt.Errorf("choir.Relate: nothing was recorded, the platform could not be asked (%w); this run may end with its final Report, and a later research run on the story records its entities", cause)
}

// entityAttachmentKey keys the latest recorded role of an entity in a story.
// A call equal to that role is a replay (recorded once, exported again); a
// call with another role is a role change and is recorded, even when an
// older record holds it (review 298 F3), so the tape's latest role and
// Store B's live edge stay one.
func entityAttachmentKey(story, entity string) string {
	return story + "\x00" + entity
}

// system1ChoiceBasis finds the System 1 answer an act rests on and reads the
// probability of want from it. want must be one of the question's choices
// (spaces, hyphens and case do not matter).
func system1ChoiceBasis(judgmentRef, questionID, want string, answered map[string]types.EventRecord, computer string) (relationBasis, error) {
	id := strings.TrimPrefix(judgmentRef, "system1:")
	ev, ok := answered[id]
	if !ok {
		return relationBasis{}, fmt.Errorf("no System 1 answer with receipt %q in this run; ask choir.System1 first and cite its receipt_ref", judgmentRef)
	}
	var rec struct {
		Computer string          `json:"computer_id"`
		Model    string          `json:"model"`
		Result   json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(ev.Payload, &rec); err != nil || (rec.Computer != "" && rec.Computer != computer) {
		return relationBasis{}, fmt.Errorf("receipt %q is not an answer of this computer", judgmentRef)
	}
	var result system1Result
	if err := json.Unmarshal(rec.Result, &result); err != nil {
		return relationBasis{}, fmt.Errorf("receipt %q holds an answer that did not decode: %w", judgmentRef, err)
	}
	for _, a := range result.Answers {
		if a.ID != questionID {
			continue
		}
		if a.Error != "" {
			return relationBasis{}, fmt.Errorf("System 1 did not answer question %q: %s", questionID, a.Error)
		}
		choice := ""
		for _, c := range a.Choices {
			if normalizeRelationChoice(c) == want {
				choice = c
			}
		}
		if choice == "" {
			return relationBasis{}, fmt.Errorf("%q is not one of question %q's choices %v", want, questionID, a.Choices)
		}
		prob, ok := a.Probabilities[choice]
		if !ok {
			return relationBasis{}, fmt.Errorf("System 1 gave no probability for %q on question %q", choice, questionID)
		}
		top := true
		for c, other := range a.Probabilities {
			if c != choice && other > prob {
				top = false
			}
		}
		return relationBasis{probability: prob, top: top, model: rec.Model}, nil
	}
	return relationBasis{}, fmt.Errorf("receipt %q has no answer to question %q", judgmentRef, questionID)
}

func (rt *Runtime) appendStoryEntitiesEvent(ctx context.Context, exec toolregistry.ExecutionContext, owner, computer, runID, eventID string, rec storyEntitiesRecord) error {
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	ev := types.EventRecord{EventID: eventID, Timestamp: time.Now().UTC(), RunID: runID, OwnerID: owner, AgentID: exec.AgentID,
		ChannelID: system1Channel(computer), Kind: types.EventStoryEntities, Phase: storyEntitiesPhaseRecorded, Payload: raw}
	return rt.store.AppendEvent(ctx, &ev)
}
