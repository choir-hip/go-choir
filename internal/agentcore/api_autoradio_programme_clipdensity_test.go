package agentcore

// Podcast clip density raise. Failure list, written before the code:
//   D1. a candidate with six clips is refused, or seven clips are accepted;
//   D2. the director prompt still caps the stretch at "one or two clips in
//       all" or does not guide toward about half podcast airtime with varied
//       shows/voices when relevant verified clips are present.

import (
	"fmt"
	"strings"
	"testing"
)

func TestProgrammeAcceptsSixClipsPerCandidateAndRefusesSeven(t *testing.T) {
	if programmeMaxClipsPerCand != 6 {
		t.Fatalf("programmeMaxClipsPerCand = %d, want 6", programmeMaxClipsPerCand)
	}
	clips := func(n int) []map[string]any {
		out := make([]map[string]any, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, clipFixture(fmt.Sprintf("clip-%024x", i+1)))
		}
		return out
	}
	if _, err := parseProgrammeRequest([]byte(progBody(withClips(clips(6)...)))); err != nil {
		t.Fatalf("six clips refused: %v", err)
	}
	_, err := parseProgrammeRequest([]byte(progBody(withClips(clips(7)...))))
	if err == nil || !strings.Contains(err.Error(), "at most 6") {
		t.Fatalf("seven clips: err=%v, want a refusal naming at most 6", err)
	}
}

func TestDirectorPromptGuidesHalfPodcastAirtimeWithRelevantClips(t *testing.T) {
	p := newClipProxy(t, clipReply(platformClip(srvClipA, "/harbour-1", 10, 66.5)))
	rt, fake := clipRuntime(t, p)
	progRun(t, rt, progBody())
	user := fake.calls[0].req.User
	if !strings.Contains(user, "half") {
		t.Fatalf("director prompt does not guide toward about half podcast airtime:\n%s", user)
	}
	if strings.Contains(user, "one or two clips") {
		t.Fatalf("director prompt still says one or two clips:\n%s", user)
	}
	if !strings.Contains(user, "varied shows") || !strings.Contains(user, "never force an irrelevant clip") {
		t.Fatalf("director prompt does not ask for varied shows/voices and no irrelevant filler:\n%s", user)
	}
}
