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

The December 28 reset also clears Exact’s saved page selection in the disposable simulator so a retry starts on radio. The fixture failed before the change and passed afterward for both Exact data layouts with unrelated files preserved. Live platform tap reliability remains unproved. Undo by reverting the reset change.
