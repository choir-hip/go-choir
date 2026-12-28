# A TinyVoca archive check cannot establish a usable Mesm cast

The iOS 1.2 target requires a different voice on each successive segment
without a first-launch download. The current check-store-ipa.py checks
TinyVoca. Removing that check alone would let a missing Phonon weight or
notice pass. Verify the shared compact cast against the publisher pins.
An intact archive still needs a device playback and interruption test.

### Account reset and playback commit boundary

Three reviews found variants of the same lifetime defect. Checking when work begins cannot protect output committed after a reset. A registered continuation can schedule stale PCM after the playhead check. Serialize final validate-and-schedule with node stop, and test a reset immediately before that commit. In shared code test a pin change during enqueue and sign-out followed by reuse of the same runtime. Keep the held voice fact revision pending until its matching sync completes.

### Scheduling cluster, December 27

Review found one lifetime problem across programme buffers, streaming voice
frames and held items. A document epoch cannot express a hardware stop,
and an already issued enqueue cannot be recalled by setting a dirty flag.
Use explicit stop tokens for each output under the engine gate. Keep route
recovery separate so it can replay a frozen offset. Reconcile changed voice
facts before yielding the current pump, and filter unavailable sampler options
before both virtual and real playback. Verify late work after stop, voice
reset, and a pin change during the first enqueue. Device timing remains open.

### Producer lifetime

The previous stop check began at the audio consumer. It could miss an
answer that started synthesis in an earlier account and reached playback
only after reset. A route rebuild also replaces both output nodes without
a listener stop. Capture the account generation and transport lifetime
before synthesis, then validate both when admitting each frame. The virtual
engine must reject the same stale producers. Test delayed entry after reset,
an interruption between frames, and cancellation while a virtual line sleeps.
