package agentcore

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/te1"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Invariant 4, publication half: the publication gate and front prominence
// agree on every label combination. A story the gate publishes must have a
// prominence the front can rank; a story it would ask about must not have one.
//
// Failure list: the run's own publish-auto labels hide the forecast of a story
// that is published (the December 2026 0 of 4,118); a label the gate does not
// admit (mail, notebook, computers) reaches the public ranking; a story that is
// not publish-auto is declassified; the check passes because no forecast was
// ever written.
func TestTE1_PublicationGateAndProminenceAgreeOnEveryLabelSet(t *testing.T) {
	f := newPublishAutoFixture(t, "te1prom", 62993)
	ctx := context.Background()
	owner, computer := f.owner, f.computer
	p := types.OwnerPrivateLabel
	all := []string{p("capture"), p("document"), p("evidence"), p("story")}
	cases := []struct {
		name    string
		publish string
		labels  []string
	}{
		{"public labels", types.CastPublishAuto, []string{types.LabelWorldUntrusted, types.PublisherLabel("wire")}},
		{"publish-auto floor", types.CastPublishAuto, []string{p("capture")}},
		{"all publish-auto labels", types.CastPublishAuto, append([]string{types.LabelWorldUntrusted}, all...)},
		{"with mail", types.CastPublishAuto, append([]string{p("mail")}, all...)},
		{"with notebook", types.CastPublishAuto, append([]string{p("notebook")}, all...)},
		{"computers only", types.CastPublishAuto, []string{p("computers")}},
		{"story that asks", "", all},
	}
	var hidden []string
	for i, c := range cases {
		source, capture := fmt.Sprintf("rss:te1prom-%d", i), fmt.Sprintf("cap-te1prom-%d", i)
		f.putSchedule(t, source, "req-owner-"+capture)
		f.arrival(t, source, capture)
		docID := f.openStory(t, agentprofile.Management+":"+owner, c.publish, []string{capture}, nil, types.CommitmentEmitterAgent)

		admit := f.rt.publishAutoAdmission(ctx, disclosureCall{exec: toolregistry.ExecutionContext{OwnerID: owner, ComputerID: computer},
			deskRole: deskmanifest.DocumentCustodianName(), target: docID})
		published := true
		for _, label := range c.labels {
			if types.NewLabelSet(label).OwnerPrivate() && !admit(label) {
				published = false
			}
		}

		runID := fmt.Sprintf("run-te1prom-%d", i)
		rec := &types.RunRecord{RunID: runID, OwnerID: owner, ComputerID: computer, ChannelID: docID,
			AgentID: deskmanifest.DocumentCustodianName() + ":" + docID, AgentProfile: deskmanifest.DocumentCustodianName()}
		f.rt.taintRun(runID, types.NewLabelSet(c.labels...))
		write := &yaegikernel.TextureWrite{Edits: "@insert end\n# Harbor\n", Why: "w", Tense: "nowcast", Entities: []string{"ent:grid_storage"},
			ProminenceHorizons: []types.ProminenceForecastSpec{{HorizonHours: 24, Probability: 0.7, Summary: "s"}}}
		revID := fmt.Sprintf("rev-te1prom-%d", i)
		if err := f.rt.RecordTextureWriteProminence(ctx, rec, docID, revID, write); err != nil {
			t.Fatalf("%s: prominence: %v", c.name, err)
		}
		snap, err := f.rt.store.WorldMachine(owner, computer).Snapshot(wmKernelContext(ctx))
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := snap.Events[worldmachine.ProminenceForecastEventID(docID, revID, 24)]; !ok {
			t.Fatalf("%s: no prominence forecast was written", c.name)
		}
		visible := worldmachine.StoryProminenceScore(snap, docID, time.Now().UTC().Add(time.Minute)).HasProminence
		switch {
		case visible && !published:
			t.Errorf("%s: LEAK: the gate would ask, yet the front ranks its forecast", c.name)
		case !visible && published:
			hidden = append(hidden, c.name+": the gate publishes it, the front cannot rank it")
		}
	}
	te1.Verdict(t, "prominence-private-labels", hidden)
}
