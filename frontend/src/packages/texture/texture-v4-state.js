// Pure deterministic StateAt evaluator for choir.texture_doc.v4 scenes.
// Matches internal/texturedoc/v4_state.go StateAt bit-for-bit against
// mobile/fixtures/texture-v2/v4-state-eval.json.

export function stateAt(scene, frame) {
  const out = {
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

  const cues = Array.isArray(scene?.cues) ? scene.cues : [];
  let active = null;
  let atEnd = false;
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

  out.active_cue_id = typeof active.id === 'string' ? active.id : '';
  out.target_block_id = typeof active.target_block_id === 'string' ? active.target_block_id : '';
  out.spoken_text = typeof active.spoken_text === 'string' ? active.spoken_text : '';
  if (Array.isArray(active.focus_ids)) {
    out.focus_ids = active.focus_ids.filter((x) => typeof x === 'string');
  }
  if (Array.isArray(active.param_overrides)) {
    for (const ov of active.param_overrides) {
      if (ov && typeof ov.name === 'string' && typeof ov.value === 'number' && Number.isFinite(ov.value)) {
        out.param_values[ov.name] = ov.value;
      }
    }
  }
  out.progress = atEnd ? 1 : (clamped - active.start_frame) / (active.end_frame - active.start_frame);
  return out;
}
