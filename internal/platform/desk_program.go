package platform

import (
	"context"
	"log"
	"os"
	"reflect"
	"slices"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskprogram"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// frontEvaluation is an internal replay record. Never serialize the inputs
// into a public manifest. Category versions and editor decisions identify
// the contributing paths even when only one placement wins.
type frontEvaluation struct {
	Evaluator string
	Ranking   []deskprogram.Selection
	Program   string
	Cutoff    string
	Clock     int64
	Inputs    []DeskRankingInput
	Entries   []types.FrontEditionEntry
}

func (s *Service) evaluateFront(ctx context.Context, owner string, clock int64, policy *types.FrontProgram, omitted ...string) (*frontEvaluation, error) {
	inputs, err := s.programInputs(ctx, owner, clock)
	if err != nil {
		return nil, err
	}
	result := &frontEvaluation{Evaluator: os.Getenv("CHOIR_RANK_BINARY"), Program: deskprogram.Revision(), Clock: clock, Inputs: inputs}
	// Cutoff is an input digest. The integer sent over the Exact surface
	// correlates this invocation with the response, not a database sequence.
	snapshot := deskprogram.Snapshot{Clock: clock, Cutoff: clock}
	if policy != nil {
		snapshot.Lead = policy.LeadPublicationID
		snapshot.Until = policy.LeadUntil
	}
	byPath := make(map[[2]string]types.FrontEditionEntry)
	revisions := make(map[string]types.FrontEditionEntry)
	for _, row := range inputs {
		if rev, ok := revisions[row.PublicationID]; ok && (rev.RevisionID != row.RevisionID || rev.RoutePath != row.Entry.RoutePath || rev.VersionNumber != row.Entry.VersionNumber) {
			return nil, ErrFrontEditionConflict
		}
		if row.Rank > 0 && (row.BeatVersionID == "" || row.SourceRevision == "" || row.DecisionID == "") {
			return nil, errInvalidFrontEdition
		}
		revisions[row.PublicationID] = row.Entry
		key := [2]string{row.PublicationID, row.BeatSlug}
		if _, ok := byPath[key]; ok {
			return nil, errInvalidFrontEdition
		}
		byPath[key] = row.Entry
		weight := 1.0
		if policy != nil {
			if multiplier, ok := policy.CategoryWeights[row.BeatSlug]; ok {
				weight = multiplier
			}
		}
		snapshot.Rows = append(snapshot.Rows, deskprogram.Vote{Publication: row.PublicationID, Revision: row.RevisionID, Beat: row.BeatSlug, Rank: row.Rank, Prominence: row.Prominence, Weight: weight, Allowed: !slices.Contains(omitted, row.PublicationID)})
	}
	result.Cutoff = sha256Hex(mustJSONRaw([]any{inputs, policy, omitted}))
	snapshot.Fingerprint = result.Cutoff
	ranked, err := snapshot.Evaluate(ctx)
	if err != nil {
		return nil, err
	}
	result.Ranking = ranked
	for _, selection := range ranked {
		if !selection.Visible {
			continue
		}
		entry, ok := byPath[[2]string{selection.Publication, selection.Beat}]
		if !ok || entry.RevisionID != selection.Revision || len(result.Entries) >= types.MaxNewsroomEditorialEntries {
			return nil, errInvalidFrontEdition
		}
		entry.Rank = len(result.Entries) + 1
		entry.IsLead = entry.Rank == 1
		entry.BeatSlug = selection.Beat
		if selection.Beat == "observation" {
			entry.BeatSlug = ""
		}
		entry.FoldedUnder = ""

		result.Entries = append(result.Entries, entry)
	}
	// Refuse a moving input set. Public serving must independently check
	// current rights and heads even after both observations agreed.
	current, err := s.programInputs(ctx, owner, clock)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(current, inputs) {
		return nil, ErrFrontEditionConflict
	}
	return result, nil
}

// Stored only in internal publication version metadata. The signed public
// document contains selected stories, never the broader set of candidates.
type deskPrivate struct {
	Policy     *types.FrontProgram `json:"policy,omitempty"`
	OmittedIDs []string            `json:"omitted_ids,omitempty"`
	Receipt    *frontEvaluation    `json:"program_receipt,omitempty"`
}

// StartFrontProgram keeps the public projection moving between desk runs.
// The timer is also a reconciliation pass after process or delivery failures.
func (s *Service) StartFrontProgram(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			s.frontMu.RLock()
			var owners []string
			for owner := range s.autopaperOwners {
				owners = append(owners, owner)
			}
			s.frontMu.RUnlock()
			for _, owner := range owners {
				run, stop := context.WithTimeout(ctx, time.Minute)
				err := s.refreshFrontProgram(run, owner, time.Now().Unix())
				stop()
				if err != nil {
					log.Printf("front program evaluation failed (%T)", err)
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (s *Service) refreshFrontProgram(ctx context.Context, owner string, clock int64) error {
	heads, err := s.deskHeads(ctx)
	if err != nil {
		return err
	}
	for _, h := range heads {
		if h.Owner != owner || h.DeskSlug != "front" {
			continue
		}
		prior, err := s.deskPin(ctx, nil, owner, h.DeskLink)
		if err != nil {
			return err
		}
		// The digest of a legacy decision cannot reconstruct its omissions.
		p := prior.vm.DeskPrivate
		if p == nil {
			return nil
		}
		omitted, policy := p.OmittedIDs, p.Policy
		result, err := s.evaluateFront(ctx, owner, clock, policy, omitted...)
		if err != nil {
			return err
		}
		if len(result.Entries) == 0 {
			return nil
		}
		d := *prior.vm.DeskMetadata
		d.UnknownProminence = nil
		for _, input := range result.Inputs {
			if input.Prominence >= 0 {
				continue
			}
			for _, entry := range result.Entries {
				if entry.PublicationID == input.PublicationID && entry.BeatSlug == "" {
					if d.UnknownProminence == nil {
						d.UnknownProminence = make(map[string]bool)
					}
					d.UnknownProminence[entry.PublicationID] = true
				}
			}
		}
		if p.Receipt != nil && p.Receipt.Program == result.Program && reflect.DeepEqual(prior.vm.Entries, result.Entries) && reflect.DeepEqual(prior.vm.UnknownProminence, d.UnknownProminence) {
			return nil
		}
		d.ProgramRevision = result.Program
		d.Entries = result.Entries
		d.Children = nil
		d.ChildDeskSlugs = nil
		d.private = &deskPrivate{Policy: policy, OmittedIDs: omitted, Receipt: result}
		// Keep the editor decision ID and digest for replay and predecessor
		// checks. This revision identifies a program evaluation, never a new reply.
		source := "evaluation-" + sha256Hex(mustJSONRaw(result))
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
		current, err := s.deskHeads(ctx)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(current, heads) {
			return ErrFrontEditionConflict
		}
		return s.publishDeskDocumentLocked(ctx, owner, prior.vm.PublishedByComputerID, "front", source, h.Version+1, &d)
	}
	return nil
}
