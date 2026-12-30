// Pure deterministic StateAt evaluator for choir.texture_doc.v4 scenes.
// Matches internal/texturedoc/v4_state.go StateAt bit-for-bit against
// mobile/fixtures/texture-v2/v4-state-eval.json.

export type SceneParamOverrideInput = { name: string; value: number };
export type SceneCueInput = {
  id: string;
  start_frame: number;
  end_frame: number;
  target_block_id: string;
  focus_ids?: string[];
  param_overrides?: SceneParamOverrideInput[];
  spoken_text: string;
};
export type ResolvedScene = {
  id: string;
  fps: number;
  duration_frames: number;
  cues: SceneCueInput[];
};
export type SceneFrameState = {
  frame: number;
  clamped_frame: number;
  active_cue_id: string;
  target_block_id: string;
  focus_ids: string[];
  param_values: Record<string, number>;
  spoken_text: string;
  progress: number;
};

export function stateAt(scene: ResolvedScene, frame: number): SceneFrameState {
  const out: SceneFrameState = {
    frame,
    clamped_frame: 0,
    active_cue_id: '',
    target_block_id: '',
    focus_ids: [],
    param_values: {},
    spoken_text: '',
    progress: 0,
  };
  const duration = Number.isInteger(scene?.duration_frames) ? scene.duration_frames : 0;
  if (duration <= 0) return out;

  let clamped = Math.trunc(Number.isFinite(frame) ? frame : 0);
  if (clamped < 0) clamped = 0;
  else if (clamped > duration) clamped = duration;
  out.clamped_frame = clamped;

  let active: SceneCueInput | null = null;
  let atEnd = false;
  const cues = Array.isArray(scene?.cues) ? scene.cues : [];
  for (const c of cues) {
    if (!c || c.start_frame >= c.end_frame) continue;
    if (c.start_frame <= clamped && clamped < c.end_frame) {
      active = c;
      atEnd = false;
    }
  }
  if (!active && clamped === duration) {
    for (const c of cues) {
      if (!c || c.start_frame >= c.end_frame) continue;
      if (c.end_frame === duration) {
        active = c;
        atEnd = true;
      }
    }
  }
  if (!active) return out;

  out.active_cue_id = active.id;
  out.target_block_id = active.target_block_id;
  out.spoken_text = active.spoken_text;
  if (Array.isArray(active.focus_ids)) {
    out.focus_ids = active.focus_ids.slice();
  }
  if (Array.isArray(active.param_overrides)) {
    const values = new Map<string, number>();
    for (const ov of active.param_overrides) {
      if (!ov || typeof ov !== 'object') continue;
      if (typeof ov.name === 'string' && typeof ov.value === 'number' && Number.isFinite(ov.value)) {
        values.set(ov.name, ov.value);
      }
    }
    out.param_values = Object.fromEntries(values);
  }
  out.progress = atEnd ? 1 : (clamped - active.start_frame) / (active.end_frame - active.start_frame);
  return out;
}
