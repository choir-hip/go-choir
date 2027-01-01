package agentcore

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func TestWMProminenceRevisionMentions(t *testing.T) {
	for _, mode := range []string{"cold", "warm", "private", "omitted"} {
		t.Run(mode, func(t *testing.T) {
			rt, s := testRuntime(t)
			ctx := wmKernelContext(t.Context())
			owner, computer := "paper", rt.TextureComputerID()
			wm := s.WorldMachine(owner, computer)
			now := time.Now().UTC()
			rev := wm6StoryRevision("rev", "doc", "East Potomac golf course reopens", "missing")
			rev.Content = ""
			specs := []types.ProminenceForecastSpec{{HorizonHours: 1, Probability: .9}, {HorizonHours: 24, Probability: .8}, {HorizonHours: 168, Probability: .6}, {HorizonHours: 720, Probability: .4}}
			var labels []string
			switch mode {
			case "cold":
				defer pauseProminenceSnapshot(t, wm)()
			case "warm":
				_, release, err := wm.AcquireSharedSnapshot(ctx)
				if err != nil {
					t.Fatal(err)
				}
				release()
			case "private":
				labels = []string{types.OwnerPrivateLabel("mail"), types.OwnerPrivateLabel("story")}
			case "omitted":
				specs = nil
			}
			if err := rt.wmRecordTextureProminence(ctx, wm, "desk:texture:doc", "doc", "rev", nil, &rev, labels, false, "", specs, now); err != nil {
				t.Fatal(err)
			}
			for _, h := range []int{1, 24, 168, 720} {
				ev, ok, err := wm.GetEvent(ctx, worldmachine.ProminenceForecastEventID("doc", "rev", h))
				if err != nil || ok != (mode != "omitted") {
					t.Fatalf("%dh forecast present=%v err=%v", h, ok, err)
				}
				if !ok {
					continue
				}
				if worldmachine.ProminenceValueProvenance(ev) != worldmachine.ProminenceValueDeclared || !slices.Contains(ev.Envelope.JoinedEntities, "entity:east_potomac") || !slices.Equal(ev.Envelope.ProvenanceLabels, labels) {
					t.Fatalf("%+v", ev.Envelope)
				}
			}
			got, err := rt.StoryRevisionProminenceScore(ctx, owner, computer, "doc", "rev", now)
			if err != nil || got.HasProminence != (mode == "cold" || mode == "warm") || got.HasProminence && (len(got.Horizons) != 4 || math.Abs(got.Score-.7) > 1e-9) {
				t.Fatalf("%+v %v", got, err)
			}
		})
	}
}

func TestWMProminenceEntityPrecedence(t *testing.T) {
	rt, s := testRuntime(t)
	wm := s.WorldMachine("paper", rt.TextureComputerID())
	ctx := wmKernelContext(t.Context())
	if err := wm.Arrive(ctx, worldmachine.Source{ID: worldmachine.CaptureSourceID("cap"), BodyRef: "body", ArrivedAt: time.Now().UTC(), Mentions: []string{"entity:cited"}}); err != nil {
		t.Fatal(err)
	}
	rev := wm6StoryRevision("rev", "doc", "East Potomac reopens", "cap")
	for _, tc := range []struct {
		rev      types.Revision
		explicit []string
		want     string
	}{
		{rev, []string{"entity:explicit"}, "entity:explicit"},
		{rev, nil, "entity:cited"},
		{types.Revision{Content: "East Potomac reopens"}, nil, "entity:east_potomac"},
		{types.Revision{SourceEntities: []byte(`[{"display":{"title":"East Potomac reopens"}}]`)}, nil, "entity:east_potomac"},
	} {
		got, err := wmProminenceTopicalEntities(ctx, wm, tc.explicit, &tc.rev)
		if err != nil || !slices.Equal(got, []string{tc.want}) {
			t.Errorf("want %s got %v err=%v", tc.want, got, err)
		}
	}
}
