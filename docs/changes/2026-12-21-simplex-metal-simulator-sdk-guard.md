---
date: 2026-12-21
title: SimplexMetalHost guards addPresentedHandler for iOS Simulator SDK 27.3
class: orange
---
What: In `mobile/AutoradioKit/Sources/AutoradioKit/SimplexMetalHost.swift`, guarded `drawable.addPresentedHandler` under `#if targetEnvironment(simulator)` to dismiss the launch curtain from `commandBuffer.addCompletedHandler` on simulator builds while preserving the exact `drawable.addPresentedHandler` + error-fallback path on physical iOS devices (`#else`).
Why: Building Autoradio 1.1 for the `iPhoneSimulator27.3.sdk` (Xcode 27.3) failed with `error: value of type 'any CAMetalDrawable' has no member 'addPresentedHandler'`, blocking slim-simulator screenshot and video captures for App Store 1.1.
Proof: Local gates (`check-autoradio-native-boundary`, `check-native-stores`, `check-entries`, `check-doc-standing`, `check-guest-security-epoch`), Swift package build/test under lock, and lane CI + simulator build on slim `iPhone 18 Pro Max` (`store11`). Device behavior is unchanged (`#else` branch is byte-for-byte identical).
Replaced: Unconditional `drawable.addPresentedHandler` call that only compiles against the device `iPhoneOS` SDK.
Undo: `git revert` this commit.
