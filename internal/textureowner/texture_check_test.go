package textureowner

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/agentcore"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Parity between the cell's read-only CheckWrite and the reducer's commit
// (K19 T2, design slice 1b and failure #12): the in-cell verb must produce
// the exact accept/refuse verdict of the commit for every refusal class the
// 2026-12-20 audit observed, a dropped citation, a publish hold and a valid
// write. Ways it can fail:
//   - the in-cell Check accepts a Write the commit refuses (two validators
//     drifting, failure #12);
//   - the in-cell Check refuses a Write the commit accepts;
//   - Check mutates the document head or store;
//   - Check reports dropped citations or a publish hold that differs from
//     what the commit actually records/publicises.

type checkResult struct {
	check      yaegikernel.TextureCheckResult
	headBefore types.Revision
	receipt    string
	commitErr  error
	headAfter  types.Revision
}

// checkThenCommit runs CheckWrite in the cell (read-only) and then the
// reducer's real commit for the same script against a fresh head.
func checkThenCommit(t *testing.T, core *agentcore.Runtime, h *Handler, s *store.Store, rec types.RunRecord, edits, identity string) checkResult {
	t.Helper()
	ctx := context.Background()
	before := headOf(t, s, rec)
	check, err := core.CheckTextureWrite(ctx, &rec, nil, edits)
	if err != nil {
		t.Fatalf("CheckTextureWrite: %v", err)
	}
	afterCheck := headOf(t, s, rec)
	if afterCheck.RevisionID != before.RevisionID {
		t.Fatalf("Check mutated the document head: %s -> %s", before.RevisionID, afterCheck.RevisionID)
	}
	turn := turnBody(t, yaegikernel.TextureTurn{BaseRevisionID: before.RevisionID, Wait: "checking the revision", Write: &yaegikernel.TextureWrite{
		Edits: edits, Why: "check parity",
	}})
	receipt, commitErr := h.CommitCellTextureAuthor(ctx, &rec, turn, identity)
	return checkResult{check: check, headBefore: before, receipt: receipt, commitErr: commitErr, headAfter: headOf(t, s, rec)}
}

// checkThenCommitWriteOnly is checkThenCommit for a story document whose
// Write-only turn already has a next actor (a publish/story document), so
// successive revisions stay open.
func checkThenCommitWriteOnly(t *testing.T, core *agentcore.Runtime, h *Handler, s *store.Store, rec types.RunRecord, edits, identity string) checkResult {
	t.Helper()
	ctx := context.Background()
	before := headOf(t, s, rec)
	check, err := core.CheckTextureWrite(ctx, &rec, nil, edits)
	if err != nil {
		t.Fatalf("CheckTextureWrite: %v", err)
	}
	if afterCheck := headOf(t, s, rec); afterCheck.RevisionID != before.RevisionID {
		t.Fatalf("Check mutated the document head: %s -> %s", before.RevisionID, afterCheck.RevisionID)
	}
	turn := turnBody(t, yaegikernel.TextureTurn{BaseRevisionID: before.RevisionID, Write: &yaegikernel.TextureWrite{
		Edits: edits, Why: "check parity",
	}})
	receipt, commitErr := h.CommitCellTextureAuthor(ctx, &rec, turn, identity)
	return checkResult{check: check, headBefore: before, receipt: receipt, commitErr: commitErr, headAfter: headOf(t, s, rec)}
}

func assertVerdictParity(t *testing.T, res checkResult) {
	t.Helper()
	if res.check.Refused != (res.commitErr != nil) {
		t.Fatalf("parity drift: Check refused=%v (%v), commit err=%v", res.check.Refused, res.check.Refusals, res.commitErr)
	}
	if res.check.Refused != (len(res.check.Refusals) > 0) {
		t.Fatalf("Check.Refused=%v with Refusals=%v", res.check.Refused, res.check.Refusals)
	}
	if res.commitErr != nil {
		if len(res.check.Refusals) == 0 || !strings.Contains(res.commitErr.Error(), res.check.Refusals[0]) {
			t.Fatalf("parity drift: Check refusal %q is not the commit's refusal %q", res.check.Refusals, res.commitErr.Error())
		}
		if res.headAfter.RevisionID != res.headBefore.RevisionID {
			t.Fatalf("a refused commit left revision %s", res.headAfter.RevisionID)
		}
	}
}

func TestCheckWriteParityWithReducerRefusals(t *testing.T) {
	t.Run("unresolved quote", func(t *testing.T) {
		core, h, s, rec := cellAuthorParitySetup(t, "check-quote")
		res := checkThenCommit(t, core, h, s, rec,
			"@insert end\nA claim {{cite https://example.org/court \"words the court never said\"}}.", "check-quote-1")
		if !res.check.Refused || !strings.Contains(res.check.Refusals[0], "was not found in the capture") {
			t.Fatalf("unresolved quote refusal = %+v", res.check)
		}
		assertVerdictParity(t, res)
	})
	t.Run("unknown capture handle", func(t *testing.T) {
		core, h, s, rec := cellAuthorParitySetup(t, "check-handle")
		res := checkThenCommit(t, core, h, s, rec,
			"@insert end\nA claim {{cite https://example.org/unknown \"the court ruled that the merger may proceed\"}}.", "check-handle-1")
		if !res.check.Refused || !strings.Contains(res.check.Refusals[0], "not captured") {
			t.Fatalf("unknown handle refusal = %+v", res.check)
		}
		assertVerdictParity(t, res)
	})
	t.Run("story size and accretion", func(t *testing.T) {
		core, h, s, rec := storyParitySetup(t, "check-mature")
		storyWrite(t, h, s, &rec, "mature-1", cited(bulkParagraphs(45)))
		edits := "@all\n# Harbor\n\n" + cited(bulkParagraphs(45)+"\n\nThe mayor announced a new ferry timetable on Tuesday.")
		res := checkThenCommit(t, core, h, s, rec, edits, "mature-2")
		if !res.check.Refused || !strings.Contains(res.check.Refusals[0], "condenses instead of growing") {
			t.Fatalf("mature story refusal = %+v", res.check)
		}
		assertVerdictParity(t, res)
	})
	t.Run("story raw cite leak", func(t *testing.T) {
		core, h, s, rec := storyParitySetup(t, "check-rawcite")
		edits := "@all\n# Harbor\n\n" + cited("The harbor reopens Monday, as in `{{cite https://example.org/court}}`.")
		res := checkThenCommit(t, core, h, s, rec, edits, "rawcite-1")
		if !res.check.Refused || !strings.Contains(res.check.Refusals[0], "unresolved citation token") {
			t.Fatalf("raw cite refusal = %+v", res.check)
		}
		assertVerdictParity(t, res)
	})
	t.Run("write changes nothing", func(t *testing.T) {
		core, h, s, rec := cellAuthorParitySetup(t, "check-noop")
		edits := `@replace b2` + "\nThe court ruled that the merger may proceed {{cite https://example.org/court \"the court ruled that the merger may proceed\"}}."
		first := checkThenCommit(t, core, h, s, rec, edits, "noop-1")
		if first.check.Refused {
			t.Fatalf("first valid write refused: %+v", first.check)
		}
		assertVerdictParity(t, first)
		second := checkThenCommit(t, core, h, s, rec, edits, "noop-2")
		if !second.check.Refused || !strings.Contains(second.check.Refusals[0], "changes nothing") {
			t.Fatalf("no-op refusal = %+v", second.check)
		}
		assertVerdictParity(t, second)
	})
}

func TestCheckWriteParityDroppedCitationsAndPublishHold(t *testing.T) {
	t.Run("dropped citation", func(t *testing.T) {
		core, h, s, _ := storySetup(t)
		rec := openStoryForTexture(t, h, s, "check-dropped", "")
		seedEdits := "@all\n# Harbor\n\nThe court ruled that the merger may proceed {{cite https://example.org/court \"the court ruled that the merger may proceed\"}}."
		seed := checkThenCommitWriteOnly(t, core, h, s, rec, seedEdits, "dropped-1")
		if seed.check.Refused {
			t.Fatalf("seed write refused: %+v", seed.check)
		}
		edits := "@all\n# Harbor\n\nThe court ruled on the merger."
		res := checkThenCommitWriteOnly(t, core, h, s, rec, edits, "dropped-2")
		if res.check.Refused {
			t.Fatalf("dropped citation write refused: %+v", res.check)
		}
		assertVerdictParity(t, res)
		if len(res.check.Dropped) != 1 || res.check.Dropped[0].Quote == "" {
			t.Fatalf("Check dropped = %+v, want one dropped citation", res.check.Dropped)
		}
		stored := texturewrite.DroppedFrom(res.headAfter)
		if len(stored) != len(res.check.Dropped) || stored[0].BlockID != res.check.Dropped[0].BlockID ||
			stored[0].Token != res.check.Dropped[0].Token || stored[0].Quote != res.check.Dropped[0].Quote {
			t.Fatalf("Checker dropped %+v != committed dropped %+v", res.check.Dropped, stored)
		}
	})

	t.Run("publish hold fewer than two outlets", func(t *testing.T) {
		core, h, s, rec, _ := storyParitySetupWithPublisher(t, "check-outlets")
		edits := "@all\n# Harbor\n\n" + citedOnce("The harbor reopens Monday.")
		before := headOf(t, s, rec)
		check, err := core.CheckTextureWrite(context.Background(), &rec, nil, edits)
		if err != nil {
			t.Fatalf("CheckTextureWrite: %v", err)
		}
		if check.Refused || len(check.Refusals) != 0 {
			t.Fatalf("one-outlet write refused: %+v", check)
		}
		if len(check.Outlets) != 1 || check.Outlets[0] != "example.org" {
			t.Fatalf("Outlets = %v, want [example.org]", check.Outlets)
		}
		if !strings.Contains(check.PublishHold, "1 outlet") || !strings.Contains(check.PublishHold, "at least 2 distinct outlets") {
			t.Fatalf("PublishHold = %q, want the two-outlet hold", check.PublishHold)
		}
		if after := headOf(t, s, rec); after.RevisionID != before.RevisionID {
			t.Fatal("Check mutated the head")
		}
		out := writeAndResult(t, h, s, &rec, before.RevisionID, "outlets-1", edits)
		var fields map[string]any
		if err := json.Unmarshal([]byte(out), &fields); err != nil {
			t.Fatalf("receipt %q: %v", out, err)
		}
		got, _ := fields["publish_held"].(string)
		if got != "not published: "+check.PublishHold {
			t.Fatalf("committed publish_held %q != Check PublishHold %q", got, "not published: "+check.PublishHold)
		}
	})

	t.Run("valid write", func(t *testing.T) {
		core, h, s, rec := cellAuthorParitySetup(t, "check-valid")
		edits := "@insert after b2\nThe regulator appealed {{cite https://example.org/court \"appeal was filed on Monday\"}}."
		res := checkThenCommit(t, core, h, s, rec, edits, "valid-1")
		if res.check.Refused || res.commitErr != nil {
			t.Fatalf("valid write verdict Check=%+v commit=%v", res.check, res.commitErr)
		}
		if len(res.check.Dropped) != 0 || res.check.PublishHold != "" {
			t.Fatalf("valid write metrics Dropped=%+v PublishHold=%q", res.check.Dropped, res.check.PublishHold)
		}
		if res.check.NextWords <= res.check.BaseWords || res.check.WordDelta != res.check.NextWords-res.check.BaseWords {
			t.Fatalf("valid write words base=%d next=%d delta=%d", res.check.BaseWords, res.check.NextWords, res.check.WordDelta)
		}
		if res.headAfter.RevisionID == res.headBefore.RevisionID {
			t.Fatal("valid Write committed no revision")
		}
	})
}

func cellAuthorParitySetup(t *testing.T, suffix string) (*agentcore.Runtime, *Handler, *store.Store, types.RunRecord) {
	t.Helper()
	h, s, rec := cellAuthorSetup(t, suffix)
	return h.Core, h, s, rec
}

func storyParitySetup(t *testing.T, suffix string) (*agentcore.Runtime, *Handler, *store.Store, types.RunRecord) {
	t.Helper()
	core, h, s, _ := storySetup(t)
	return core, h, s, openStoryForTexture(t, h, s, suffix, types.CastPublishAuto)
}

func storyParitySetupWithPublisher(t *testing.T, suffix string) (*agentcore.Runtime, *Handler, *store.Store, types.RunRecord, *recordingStoryPublisher) {
	t.Helper()
	core, h, s, pub := storySetup(t)
	return core, h, s, openStoryForTexture(t, h, s, suffix, types.CastPublishAuto), pub
}
