package agentcore

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/runtimeprompts"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// A desk's prompt names only choir verbs the desk can call. The
// TestPromptTaughtVerbsMatchExports parity check in yaegikernel only compares
// against the kernel's global export map, so a prompt can name a verb another
// desk has and this desk does not. Ways it can fail: a role prompt or overlay
// names a verb outside the receiving desk's SurfaceNames; the intake verbs
// leak into management's prompt while intake.labels is off; a management task
// prompt names the parent's authority verbs; the conductor prompt names a
// choir verb at all (it has no cell carrier and an empty registry).
func TestDeskPromptsNameOnlyTheReceivingDesksChoirVerbs(t *testing.T) {
	ctx := context.Background()
	rt, s := testRuntime(t)
	owner, computer := "owner-prompt-verbs", rt.cfg.ComputerID
	run := func(profile, role, agentID string, meta map[string]any) *types.RunRecord {
		return &types.RunRecord{
			RunID: "run-" + agentID, AgentID: agentID, OwnerID: owner, ComputerID: computer,
			AgentProfile: profile, AgentRole: role, Metadata: meta,
		}
	}
	setLabels := func(on bool) {
		t.Helper()
		if err := s.PutComputerSetting(ctx, store.ComputerSetting{OwnerID: owner, ComputerID: computer, Key: store.SettingIntakeLabels, Value: on}); err != nil {
			t.Fatal(err)
		}
	}
	allowed := func(desk, slot string, readOnly bool, hidden ...string) map[string]bool {
		out := map[string]bool{}
		for _, name := range yaegikernel.SurfaceNames(desk, slot, readOnly, hidden...) {
			out[name] = true
		}
		return out
	}
	type c struct {
		name    string
		rec     *types.RunRecord
		allowed map[string]bool
		labels  bool
	}
	cases := []c{
		{"management.labels-off", run(agentprofile.Management, agentprofile.Management, "management:"+owner, nil),
			allowed(deskmanifest.AdmitterName(), "", false, yaegikernel.IntakeVerbs...), false},
		{"management.labels-on", run(agentprofile.Management, agentprofile.Management, "management:"+owner, nil),
			allowed(deskmanifest.AdmitterName(), "", false), true},
		{"management_task", run(agentprofile.ManagementTask, deskmanifest.TaskRoleName(), types.ManagementTaskInbox("task-a"), nil),
			allowed(deskmanifest.TaskRoleName(), "", true), true},
		{"research", run(agentprofile.Research, agentprofile.Research, "research:doc-a", nil),
			allowed(deskmanifest.ResearcherName(), "", true), true},
		{"engineering", run(agentprofile.Engineering, agentprofile.Engineering, "engineering:asg", nil),
			allowed(deskmanifest.PerformerName(), "", false), true},
		{"texture", run(agentprofile.Texture, agentprofile.Texture, "texture:doc-a", nil),
			allowed(deskmanifest.DocumentCustodianName(), "", false), true},
		{"conductor", run(deskmanifest.FrontDoorName(), deskmanifest.FrontDoorName(), "conductor:"+owner, nil), map[string]bool{}, true},
	}
	verbRE := regexp.MustCompile(`choir\.([A-Z][A-Za-z0-9_]*)`)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setLabels(tc.labels)
			prompt, err := rt.systemPromptForRun(tc.rec)
			if err != nil {
				t.Fatal(err)
			}
			// The scan proves nothing about a prompt that did not load, or an
			// intake block that did not follow its setting.
			if tc.name != "conductor" && len(verbRE.FindAllString(prompt, -1)) < 10 {
				t.Fatalf("%s prompt names almost no choir verb; its role prompt or overlay did not load", tc.name)
			}
			if strings.HasPrefix(tc.name, "management.") && strings.Contains(prompt, "Intake tasks are retired") != tc.labels {
				t.Fatalf("%s: the intake block does not follow intake.labels=%v", tc.name, tc.labels)
			}
			seen := map[string]bool{}
			for _, m := range verbRE.FindAllStringSubmatch(prompt, -1) {
				name := m[1]
				if tc.allowed[name] || seen[name] {
					continue
				}
				seen[name] = true
				t.Errorf("%s prompt names choir.%s, which the desk does not have", tc.name, name)
			}
		})
	}
}

// The management overlay must not teach retired intake delegation as a
// usable call (intake tasks are retired; choir.Delegate refuses intake).
func TestManagementOverlayDoesNotTeachDelegateIntake(t *testing.T) {
	overlay := runtimeprompts.RLMManagementOverlay(runtimeprompts.RLMManagementOverlayOptions{IntakeLabels: true})
	for _, stale := range []string{
		"Keep choir.Delegate (below)",
		"Delegate unrouted or residual capture intake",
		`choir.Delegate("intake", ids, "per_record")`,
	} {
		if strings.Contains(overlay, stale) {
			t.Errorf("management overlay still teaches retired intake delegation %q", stale)
		}
	}
}
