---
date: 2026-12-19
title: The Autoradio landing gate reports the Android build hold
class: yellow
---
What: The landing compile gate reports Android ON HOLD when a change touches Android build inputs. Its active compile target is iPhone. The full shared-code suite still runs.
Why: The owner paused Android until marketing readiness on 2026-12-19. The gate must distinguish that pause from a passing Android build.
Proof: The compile-gate selftest passed 52 cases, including Android-only changes and shared inputs. The shared-code gate selftest passed 20 cases. Native device proof is pending.
Replaced: Automatic Android compilation when the landing diff touches Android build inputs.
Undo: Revert this commit when Android compilation resumes.
