---
date: 2026-12-27
title: Verify the compact Mesm voice bundle
class: yellow
---
What: mobile/scripts/check-mesm-assets.py checks a dedicated Mesm directory using the existing release manifest, file verifier and compact voice list.
Why: Fresh iOS installs need the complete local rotation and license notices.
Proof: Both test_mesm_assets.py tests passed. The cached 21-file subset verified at 19,496,443 bytes. Flipping one bit of Miles in a temporary copy was refused. Signed archive integration and speech remain unproved.
Replaced: No existing gate was removed. The iOS release lane must call the checker against the extracted app.
Undo: Revert the checker and its caller together.
