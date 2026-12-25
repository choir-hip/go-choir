package texturedoc

import "math"

// ResolvedScene is the pure, clock-free input to StateAt.
type ResolvedScene struct {
	ID             string     `json:"id"`
	FPS            int        `json:"fps"`
	DurationFrames int        `json:"duration_frames"`
	Cues           []SceneCue `json:"cues"`
}

// ResolveScene converts a validated Scene block into a ResolvedScene value.
func ResolveScene(s *Scene) ResolvedScene {
	if s == nil {
		return ResolvedScene{}
	}
	cues := make([]SceneCue, len(s.Cues))
	copy(cues, s.Cues)
	return ResolvedScene{
		ID:             s.ID,
		FPS:            s.FPS,
		DurationFrames: s.DurationFrames,
		Cues:           cues,
	}
}

// SceneFrameState is the deterministic state produced by StateAt for one frame.
type SceneFrameState struct {
	Frame         int                `json:"frame"`
	ClampedFrame  int                `json:"clamped_frame"`
	ActiveCueID   string             `json:"active_cue_id"`
	TargetBlockID string             `json:"target_block_id"`
	FocusIDs      []string           `json:"focus_ids"`
	ParamValues   map[string]float64 `json:"param_values"`
	SpokenText    string             `json:"spoken_text"`
	Progress      float64            `json:"progress"`
}

// StateAt computes the exact interactive/narration state of scene at frame.
// It is pure, clock-free, and shared across Go, Exact TS, and Web JS via
// mobile/fixtures/texture-v2/v4-state-eval.json.
func StateAt(scene ResolvedScene, frame int) SceneFrameState {
	out := SceneFrameState{
		Frame:       frame,
		FocusIDs:    []string{},
		ParamValues: map[string]float64{},
	}
	if scene.DurationFrames <= 0 {
		return out
	}
	clamped := frame
	if clamped < 0 {
		clamped = 0
	} else if clamped > scene.DurationFrames {
		clamped = scene.DurationFrames
	}
	out.ClampedFrame = clamped

	var active *SceneCue
	atEnd := false
	for i := range scene.Cues {
		c := &scene.Cues[i]
		if c.StartFrame >= c.EndFrame {
			continue
		}
		if c.StartFrame <= clamped && clamped < c.EndFrame {
			active = c
			atEnd = false
		}
	}
	if active == nil && clamped == scene.DurationFrames {
		for i := range scene.Cues {
			c := &scene.Cues[i]
			if c.StartFrame < c.EndFrame && c.EndFrame == scene.DurationFrames {
				active = c
				atEnd = true
			}
		}
	}
	if active == nil {
		return out
	}
	out.ActiveCueID = active.ID
	out.TargetBlockID = active.TargetBlockID
	out.SpokenText = active.SpokenText
	if len(active.FocusIDs) > 0 {
		out.FocusIDs = make([]string, len(active.FocusIDs))
		copy(out.FocusIDs, active.FocusIDs)
	}
	for _, ov := range active.ParamOverrides {
		if ov.Value != nil && !math.IsNaN(*ov.Value) && !math.IsInf(*ov.Value, 0) {
			out.ParamValues[ov.Name] = *ov.Value
		}
	}
	if atEnd {
		out.Progress = 1
	} else {
		out.Progress = float64(clamped-active.StartFrame) / float64(active.EndFrame-active.StartFrame)
	}
	return out
}
