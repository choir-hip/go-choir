---
date: 2026-12-27
title: Refuse missing App Store media captures
class: yellow
---
What: Capture checks each drive, still, frame extraction and fresh audio take. ScreenCaptureKit selects the launched app PID. Cleanup revokes the key and shuts down the simulator on failure too.
Why: A missing screenshot returned success and the old audio filter included unrelated applications.
Proof: The stub drive failed before the fix and passed afterward with negative cases and a successful three-theme control. The recorder passed macOS SDK type checking. Real simulator captures, audio isolation and visual review remain unproved.
Replaced: Best-effort output and unrestricted system audio capture.
Undo: Revert this tooling change and manually verify each take before use.

The December 28 reset also clears Exact’s saved page selection in the disposable simulator to remove one source of stale navigation. The fixture failed before the change and passed afterward for both Exact data layouts with unrelated files preserved. The simulator still opened a reader after this reset. The drives now explicitly open radio before using its controls. The ordering fixture failed before that change and passed after it. Exact activation captured a playing radio with eleven upcoming entries on the slim simulator. Platform tap reliability remains unproved. Undo by reverting the reset change.

The reading panel now shows the full-screen reader alone. An on-air story without artwork exposed no Picture in Picture action. The panel test rejected the old dependency and all 13 checks passed after its removal. Undo by reverting the reading panel change.

The December 28 review of all 40 rendered panels removed fixed enlargement rectangles that clipped the new text and narrowed the file and account claims. All 14 panel checks and local media validation passed. App Store review remains outstanding. Undo by reverting the panel and film edits.
