# A TinyVoca archive check cannot establish a usable Mesm cast

The iOS 1.2 target requires a different voice on each successive segment
without a first-launch download. The current check-store-ipa.py checks
TinyVoca. Removing that check alone would let a missing Phonon weight or
notice pass. Verify the shared compact cast against the publisher pins.
An intact archive still needs a device playback and interruption test.
