package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

func hasEditorialIndex(r *types.CommitmentReport) bool {
	return r.BeatDecision != nil && len(r.BeatDecision.OrderedEntries) > 0 || r.FrontDecision != nil && len(r.FrontDecision.Entries) > 0
}

// The applied cursor selects an immutable edition. A withdrawal-only report
// can advance the desk's beliefs without superseding its document. Never
// follow a speculative index head or a cell-supplied document identifier.
func (rt *Runtime) editorDocument(ctx context.Context, role string, e toolregistry.ExecutionContext) (*yaegikernel.DocSnapshot, error) {
	r := e.RunRecord
	if r == nil || r.OwnerID == "" || r.OwnerID != e.OwnerID || r.ComputerID == "" || r.ComputerID != e.ComputerID || r.AgentID != e.AgentID || !deskmanifest.IsNewsroomInbox(r.AgentID) || r.AgentProfile != role {
		return nil, errEditorScope
	}
	desk := r.AgentID
	actual, slug, _ := strings.Cut(desk, ":")
	docID := BeatIndexDocPrefix + slug
	if actual != role || CheckBeatIndexWrite(role, slug, docID) != nil {
		return nil, errEditorScope
	}
	ctx = newsKernelReader(ctx)
	at, err := rt.store.ReaderCursor(ctx, r.OwnerID, r.ComputerID, newsHost(desk), newsHost(desk))
	if err != nil || at == 0 {
		return nil, err
	}
	prior, err := rt.lastNewsDecision(ctx, r.OwnerID, r.ComputerID, desk, at, true)
	if err != nil || prior == nil {
		return nil, err
	}
	doc, err := rt.store.GetTextureDocumentOG(ctx, r.OwnerID, docID)
	if err != nil {
		return nil, err
	}
	if doc.DocID != docID || doc.OwnerID != r.OwnerID || (doc.ComputerID != "" && doc.ComputerID != r.ComputerID) {
		return nil, errEditorScope
	}
	if doc.ComputerID == "" || doc.ArchivedAt != nil {
		return nil, errors.New("inactive editor document")
	}
	identity := newsDigest([]string{r.OwnerID, r.ComputerID, desk, prior.RecordID})
	revID := "rev-beat-" + shortHashHex(identity)
	legacy := revID
	if role == deskmanifest.Beat && types.CanonicalBeat(slug) == slug {
		revID = "rev-beat-" + shortHashHex("edition:"+identity)
	}
	rev, err := rt.store.GetTextureRevisionOG(ctx, r.OwnerID, revID)
	if revID != legacy && errors.Is(err, store.ErrNotFound) {
		revID = legacy
		rev, err = rt.store.GetTextureRevisionOG(ctx, r.OwnerID, revID)
	}
	if err != nil {
		return nil, err
	}
	if rev.DocID != docID || rev.RevisionID != revID || rev.OwnerID != r.OwnerID || (rev.ComputerID != "" && rev.ComputerID != r.ComputerID) {
		return nil, errEditorScope
	}
	if rev.AuthorKind != types.AuthorAppAgent || rev.AuthorLabel != role || len(rev.BodyDoc) == 0 || len(rev.SourceEntities) == 0 {
		return nil, errors.New("invalid editor revision")
	}
	content := rev.Content
	if desk == deskmanifest.FrontInbox {
		program := prior.Report.FrontDecision.Program
		if program == nil {
			program, err = rt.frontProgramAt(ctx, r.OwnerID, r.ComputerID, prior.InboxSeq-1)
			if err != nil {
				return nil, err
			}
		}
		raw, err := json.Marshal(program)
		if err != nil {
			return nil, err
		}
		content = "Front program: " + string(raw) + "\n" + content
	}
	return &yaegikernel.DocSnapshot{DocID: docID, RevisionID: revID, Content: content, BodyDoc: string(rev.BodyDoc), SourceEntities: string(rev.SourceEntities)}, nil
}

// Read only accepted history at the snapshot cutoff. Leave omitted
// parameters absent in the original decision and its replay digest.
func (rt *Runtime) frontProgramAt(ctx context.Context, o, c string, at int64) (*types.FrontProgram, error) {
	rec, err := rt.lastMatchingNewsDecision(ctx, o, c, deskmanifest.FrontInbox, at, func(r *types.CommitmentReport) bool {
		return r.FrontDecision.Program != nil
	})
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return &types.FrontProgram{}, nil
	}
	return rec.Report.FrontDecision.Program, nil
}

var errEditorScope = errors.New("invalid editor scope")

// A failed read supplies no bytes or turn base. Keep Records and reporting
// available, retry the read next cell and distinguish a genuine first edition.
func editorReadResult(d *yaegikernel.DocSnapshot, err error) (*yaegikernel.DocSnapshot, error) {
	if err == nil {
		return d, nil
	}
	if errors.Is(err, errEditorScope) {
		return nil, err
	}
	return &yaegikernel.DocSnapshot{Content: yaegikernel.EditorUnavailable}, nil
}
