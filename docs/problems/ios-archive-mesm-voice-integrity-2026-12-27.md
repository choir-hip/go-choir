# A TinyVoca archive check cannot establish a usable Mesm cast

The iOS 1.2 target requires a different voice on each successive segment
without a first-launch download. The current check-store-ipa.py checks
TinyVoca. Removing that check alone would let a missing Phonon weight or
notice pass. Verify the shared compact cast against the publisher pins.
An intact archive still needs a device playback and interruption test.

### Account reset and playback commit boundary

Three reviews found variants of the same lifetime defect. Checking when work begins cannot protect output committed after a reset. A registered continuation can schedule stale PCM after the playhead check. Serialize final validate-and-schedule with node stop, and test a reset immediately before that commit. In shared code test a pin change during enqueue and sign-out followed by reuse of the same runtime. Keep the held voice fact revision pending until its matching sync completes.
