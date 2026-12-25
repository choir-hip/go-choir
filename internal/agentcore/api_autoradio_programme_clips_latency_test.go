package agentcore

// Failure list for the 2026-12-17 programme fixes, written before the code:
//
//   L1. the programme prompt still says podcasts are not in the programme and
//       forbids podcast_clip, or the clips section still leaves clips
//       optional ("zero is fine") so no clip is ever emitted;
//   L2. the programme call still sends reasoning=low (hidden reasoning on
//       River takes 30-48s) instead of reasoning_off for the default policy,
//       or ignores an owner's explicit reasoning override;
//   L3. a stretch whose segment cap ends the call logs tokens_in=0 and
//       tokens_out=0 because its usage is dropped;
//   L4. the server clips log line says "attached 0" when the phone already
//       supplied the clips, hiding how many clips the prompt carried.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/appdesk"
	"github.com/yusefmosiah/go-choir/internal/modelpolicy"
)

func TestL1_PromptAllowsPodcastClipsWithoutContradiction(t *testing.T) {
	base, ok := appdesk.ProgrammePrompt()
	if !ok {
		t.Fatal("L1: no programme prompt shipped")
	}
	if strings.Contains(base, "Mail and podcasts are not in this programme yet") ||
		strings.Contains(base, "podcasts are not in this programme") {
		t.Fatal("L1: the base prompt still prohibits podcasts")
	}
	if !strings.Contains(base, "Mail is not in this programme yet.") {
		t.Errorf("L1: the base prompt lost the Mail exclusion")
	}
	for _, kind := range []string{"opening", "transition", "story", "update", "headlines"} {
		if !strings.Contains(base, kind) {
			t.Errorf("L1: the base prompt kind list lacks %q", kind)
		}
	}
	if !strings.Contains(base, "podcast_clip") {
		t.Errorf("L1: the base prompt does not allow podcast_clip for requests with clips")
	}

	section, ok := appdesk.ProgrammeClipsPrompt()
	if !ok {
		t.Fatal("L1: no clips prompt shipped")
	}
	lower := strings.ToLower(section)
	for _, weak := range []string{"you may also write one more kind", "zero is fine"} {
		if strings.Contains(lower, weak) {
			t.Errorf("L1: the clips prompt keeps the weak phrase %q", weak)
		}
	}
	for _, want := range []string{"podcast_clip", "directly after", "half", "varied shows", "never force an irrelevant clip", `"kind":"podcast_clip"`, "at most once in the stretch"} {
		if !strings.Contains(section, want) {
			t.Errorf("L1: the clips prompt lacks %q:\n%s", want, section)
		}
	}
	if strings.Contains(section, "one or two clips") {
		t.Errorf("L1: the clips prompt still limits a stretch to one or two clips:\n%s", section)
	}

	combined := strings.TrimRight(base, "\n") + "\n\n" + strings.TrimSpace(section) + "\n"
	if strings.Contains(combined, "Mail and podcasts") || strings.Contains(combined, "do not pretend to have them") {
		t.Fatal("L1: the combined prompt keeps the podcast contradiction")
	}
	if !strings.Contains(combined, "podcast_clip") || !strings.Contains(combined, "directly after") {
		t.Fatal("L1: the combined prompt does not instruct placing a podcast_clip after a clipped story")
	}
}

func TestL2_ProgrammeCallSendsReasoningOffAndHonorsOwnerOverride(t *testing.T) {
	// The default policy resolves the programme role to reasoning off, sent as
	// ReasoningOff with an empty effort string so the gateway asks the
	// provider for none.
	rt, fake := radioRuntime(t, twoStoryScript())
	progRun(t, rt, progBody())
	if fake.callCount() == 0 {
		t.Fatal("L2: the programme call reached no model")
	}
	got := fake.calls[0].req
	if !got.ReasoningOff || got.ReasoningEffort != "" {
		t.Errorf("L2: default call ReasoningOff=%v ReasoningEffort=%q, want true and empty", got.ReasoningOff, got.ReasoningEffort)
	}

	// An owner's explicit reasoning line in the role section is still theirs.
	path := filepath.Join(t.TempDir(), "model-policy.toml")
	policy := "# owner-edited\n[defaults]\nmodel = \"pool:default\"\nreasoning = \"low\"\n\n[roles.autoradio_programme]\nmodel = \"pool:autoradio\"\nreasoning = \"medium\"\n"
	if err := os.WriteFile(path, []byte(policy), 0o644); err != nil {
		t.Fatal(err)
	}
	rt2, fake2 := radioRuntime(t, twoStoryScript())
	rt2.modelPolicy = modelpolicy.NewManager(modelpolicy.ManagerConfig{PolicyPath: path})
	progRun(t, rt2, progBody())
	if fake2.callCount() == 0 {
		t.Fatal("L2: the overridden programme call reached no model")
	}
	over := fake2.calls[0].req
	if over.ReasoningOff || over.ReasoningEffort != "medium" {
		t.Errorf("L2: owner override sent ReasoningOff=%v ReasoningEffort=%q, want false and medium", over.ReasoningOff, over.ReasoningEffort)
	}
}

func TestL3_CappedProgrammeStreamStillRecordsUsage(t *testing.T) {
	lines := make([]string, 0, programmeMaxSegments+1)
	for i := 0; i < programmeMaxSegments+1; i++ {
		lines = append(lines, progLine(map[string]any{
			"title": fmt.Sprintf("Story %d", i+1),
			"text":  fmt.Sprintf("The harbour reopened today %d.\n\nThe ferries run again.", i+1),
		}))
	}
	rt, _ := radioRuntime(t, linesScript(lines...))
	_, evs := progRun(t, rt, progBody())
	done := eventsNamed(evs, "done")
	if len(done) != 1 {
		t.Fatalf("L3: got %d done events, want 1: %+v", len(done), evs)
	}
	usage, _ := done[0].Data["usage"].(map[string]any)
	in, _ := usage["input_tokens"].(float64)
	out, _ := usage["output_tokens"].(float64)
	if in == 0 || out == 0 {
		t.Fatalf("L3: capped stretch logged usage %v, want non-zero tokens_in and tokens_out", usage)
	}
}

func TestL4_ClipLogReportsPhoneAndServerCounts(t *testing.T) {
	p := newClipProxy(t, clipReply(platformClip(srvClipC, "/harbour-2", 10, 66)))
	rt, _ := clipRuntime(t, p)
	phone := []map[string]any{clipFixture(clipA), clipFixture(clipB)}
	var phoneList []any
	for _, k := range phone {
		phoneList = append(phoneList, k)
	}
	body := progBody(func(m map[string]any) {
		c := progCandidates()
		c[0]["clips"] = phoneList
		m["candidates"] = c
	})
	buf := clipCaptureLog(t)
	progRun(t, rt, body)
	var line string
	for _, l := range strings.Split(buf.String(), "\n") {
		if strings.Contains(l, "podcast clips") && strings.Contains(l, "request") {
			line = l
			break
		}
	}
	if line == "" {
		t.Fatalf("L4: no podcast clips log line:\n%s", buf.String())
	}
	for _, want := range []string{"phone_supplied=2", "server_attached=1", "offered=3"} {
		if !strings.Contains(line, want) {
			t.Errorf("L4: log line %q lacks %q", line, want)
		}
	}
}
