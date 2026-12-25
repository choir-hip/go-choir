---
date: 2026-12-25
title: the Android Google Play .aab archive path (arm64-v8a and armeabi-v7a)
class: orange
---
What: `mobile/scripts/archive-android-store.sh`, the Play counterpart of `archive-store.sh`, builds the production app (`news.choir.autoradio`) as an upload-key-signed `.aab` for `arm64-v8a,armeabi-v7a`, and `check-store-aab.py` reads it back (both ABIs' libraries, manifest, signature). `exact-env.sh` passes the four `EXACT_KEY*` signing variables to an Android build only when the caller set them, on a pipe so no password is a command argument, and `HERMES_LEAN_SYS_DIR_armv7_linux_androideabi` when set. `app.json` declares no update store for Android (`deploy.store.android` "0").

Why: the Android Play release needs a signed bundle with a single guarded route, like the iOS one.

Proof: not proved as a build. `mobile/scripts/test_archive_android_store.py` covers the refusals, the versionCode claims, the environment pass-through and the bundle check, with a stub in place of Exact; no Gradle or Exact build ran. 32-bit model safety was read from the code, not run on a device: `libautoradio_models.so` is arm64 only, and on armeabi-v7a the first call's `UnsatisfiedLinkError` and later `NoClassDefFoundError` are caught in `NativeModels.nativeCall` (native-model calls answer `NATIVE_MODEL_UNAVAILABLE`); Silero is reached only from the proof, after a llama model has loaded, inside `AutoradioModule.modelWork`'s `Throwable` catch, and ONNX Runtime 1.32.0 ships armeabi-v7a libraries. No Kotlin changed.

Play Console readiness, in order; none is done by this change:

1. An armv7 Hermes bundle. The pinned Exact (`mobile/exact.pin`) publishes none, so its `--abis arm64-v8a,armeabi-v7a` build of a TypeScript app refuses until `HERMES_LEAN_SYS_DIR_armv7_linux_androideabi` names a validated one (none was found on the build Mac's usual caches). The Rust target `armv7-linux-androideabi` must also be installed for Exact's pinned toolchain.
2. The upload keystore, held outside the repo, and the four `EXACT_KEY*` variables.
3. The first release build. It is R8-minified, which no development build is: `NativeBridge.TokenCallback.onToken` is looked up by name from C++ with no keep rule (no caller passes a callback today), and ONNX Runtime's Java classes are used from JNI. Run the model proof on a device from the release bundle.
4. After the app is created in Play Console and Play App Signing is on, take the **app signing** certificate's SHA-256 (not the upload key's) and add `{Package: "news.choir.autoradio", CertSHA256: ...}` to `AndroidPasskeyApps` in `internal/appids/appids.go`; `/.well-known/assetlinks.json` is served from that list.
5. Add the matching `android:apk-key-hash:<base64url>` origin to `AUTH_RP_ORIGINS` (`nix/choir-home.nix`), then prove a passkey sign-in from a Play-installed build. Until 4 and 5 land, passkeys do not work in the Play app.
6. The check does not read the package id or versionCode back out of the bundle; Play Console's upload screen is where they are seen.

Replaced: nothing; there was no Android release path.

Undo: revert the commit.
