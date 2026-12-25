# Local patches to Exact

`mobile/.exact-src` is a gitignored checkout of `expo/exact` at the pin in `mobile/exact.pin` (`69f766497`, upstream `exact2-release`, 2026-12-24 22:29 -0500, since 2026-12-25). We carry **no fork**. Anything we change in it
is a patch here, applied in file-name order by `scripts/setup-exact.sh` after it checks out the pin (a patch that is already applied is skipped;
one that does not apply stops the script, so a pin move cannot silently lose it). Each patch says what it changes and why, below and in
`docs/reference/exact/capabilities.md`; the aim is to upstream it or drop it. The numbers are kept when a patch is dropped, so 0001 is gone and
0002 and 0003 keep their names.

**2026-12-25, pin `0aaf1c792` to `69f766497` (`exact2-release`):** 0002, 0003, 0005 and 0006 are kept and re-made against the new files
(0003 by hand: upstream added a `photoLocation` argument beside its line; the others by a three-way apply). **0004 is dropped**: upstream's
`CanvasHost::adopt` (`host/painted/src/canvas/reader.rs`) now discards the value in both arms. **0007 is not carried**: it was made on the
armv7 spike branch (`c96b8ed9f`), never on this one, and upstream `754005f955` does the same (`receipt_schema::is_android_target` accepts
`-linux-android` and `-linux-androideabi` at every site it patched); `d7f43bab3a` also selects a local Android Hermes bundle by ABI. No Ibex
release publishes an armv7 bundle: build one with `scripts/hermes-armv7-ibex2.patch` applied to Ibex, install it as `.exact-src`'s
`host/android/PACKAGING.md` says (`scripts/hermes-android.mjs`), or name it in `HERMES_LEAN_SYS_DIR_armv7_linux_androideabi`, which
`scripts/exact-env.sh` passes to Android builds. Checked on a scratch clone of the pin (deleted afterwards): the four patches pass
`git apply --check`, apply in order and reverse in reverse order; `app.contract` compiles; `drag-timeline-flag.test.mjs` and `pan-release.test.mjs` pass with
the patches applied. Nothing was built for iOS or Android.

## Moving the build tree from `0aaf1c792` (the lead, once)

`setup-exact.sh` takes off only patches that match the files in this tree, so take the old ones off with the copies in git first
(`OLD=239d46bdd`, the commit before this change; not run here):

```sh
for P in 0006-web-no-timeline-search-without-a-drag-timeline 0005-web-pan-keeps-its-touch-on-ios \
         0004-android-painted-reader-match-unit 0003-media-player-for-background-playback 0002-android-package-shared-libraries; do
  git show "$OLD:mobile/exact-patches/$P.patch" | git -C mobile/.exact-src apply -R
done
git -C mobile/.exact-src status --short        # empty
```

If the spike's 0007 is still applied there, take it off too: `git show c96b8ed9f:mobile/exact-patches/0007-android-armv7-hermes-bundle.patch |
git -C mobile/.exact-src apply -R`. The pin also moves `androidx.core` to 1.17.0, so `AutoradioLab/gradle.lockfile` and
`gradle-verification.xml` must be regenerated (`--write-locks`) and reviewed before the first Android build.

**2026-12-10, pin `8552d20f9` to `0aaf1c792` (2,494 upstream commits):** 0001 dropped (upstream hides Markdown syntax on Apple now, below);
0002 re-made (its anchors in `scripts/agent-android.mjs` and `host/android/app/build.gradle.kts` moved); 0003 unchanged; 0004 added after the
first Android build hit a type mismatch in upstream `host/painted/src/canvas/reader.rs:68`. Checked on `qa-mac` at `0aaf1c792`: `0002`, `0003`
and `0004` apply cleanly, `contract build app.contract --errors-only` passes, iOS `lab-one` builds and runs on `autoradio-slim`, and Android
`lab-one` builds the release APK cleanly.

## 0006 (added 2026-12-24): no timeline search in an app without a drag timeline

`host/web-js/motion.js` called `followTimelines` after every commit. It searches the whole document four times for inline styles that name a
timeline, and a browser writes out each changed `style` attribute to answer. In an app without a drag timeline it can find nothing to do: every
timeline there is the browser's own (`host/web-js/src/timelines.rs`). In ours it was 480 ms of the Autopaper front page's start and 360 ms of
opening the menu, on a Mac at a sixth of its speed. The build now sets `DRAG_TIMELINES` false when the plan writes no `--exact-drag-timeline`, as
it does for the runtime's other unused parts, and the calls go. `host/web-js/drag-timeline-flag.test.mjs` builds an app with one and an app
without. Not reported upstream yet; drop it when upstream has the rule.

## 0005 (added 2026-12-24): a web `pan` keeps its touch on iPhone and iPad

`host/web/input-glue.js`, `outside`: a `pointerout` with no `relatedTarget` ends a pan, as the pointer leaving the page. Safari on iOS and
iPadOS also sends one to the pressed child when the pan's own node takes the capture from it, so every pan that began on a child of its node
stopped after about 5 points (window title bars, story swipes). The patch ignores it when it is sent to another element and the pan's
node holds the capture. `pointer.js` and its copy in `input-glue.js` have the same fault for a node with its own pointer handlers on, inside or around a
pan; no page of ours has one, so they are not patched. A case in `host/web/tests/pan-release.test.mjs` sends that event. Record:
`docs/problems/exact-web-window-drag-stops-on-ios-2026-12-24.md`. Not reported upstream yet; drop it when upstream has the rule.

## 0004 (added 2026-12-10, dropped 2026-12-25): match arm unit type in `host/painted/src/canvas/reader.rs`

`0aaf1c792` did not compile for `aarch64-linux-android` (`E0308`). Fixed upstream at `69f766497`.

## 0001 (dropped 2026-12-10): the Markdown editor hid all syntax on iOS

Owner, 2026-11-16: formatting controls appear "rather than the markdown formatting being manually written". The patch asked the styler with
no selection to reveal, marked every hidden range zero-width, drew a bullet's `-` as a glyph, hid a link's `[`, and made Backspace after a
block's hidden prefix remove it. **Upstream `d356da1f8` (2026-12-08, "Apple's Markdown editor hides syntax outside touched blocks and measures
as drawn") does most of it**: on macOS and iOS the syntax the shared styler hides takes no space, except in the blocks the selection touches,
which show their marks dimmed; a field without focus shows none; a link's `](destination)` is always hidden; task prefixes are checkboxes. That
is the web editor's rule ("hidden away from the caret"). What upstream does not do: hide the marks inside the block being edited, draw a
bullet as a glyph (fence lines, bullets, dividers and ordered numbers stay as source), or hide a link's `[`.

Why it was dropped rather than re-made: the two files it edited were rewritten (`MarkupEditor.swift` +441, `MarkupHidden.swift` +589), and
the hidden text is now measured as drawn (`MarkupRuns.editor` lays out the same zero-width fillers TextKit 2 draws). A bullet glyph would
break that agreement, and hiding the touched block's marks would make a heading's `# ` uneditable without re-writing the Backspace rule into
upstream's new `rewrite(_:with:selection:intent:in:)`, none of which we could compile here. The residual (dimmed marks in the block being
edited) is named in `docs/reference/exact/markdown-editor-and-textflow.md`; if the owner wants it gone, the route is an upstream request or
a new, smaller patch against `d356da1f8`'s code. Its Kit tests (`MarkupSyntaxHidingTests` and the linked `MarkupSyntaxHiding.swift`) went
with it.

## 0003 Media3 and the playback service for an app that plays in the background

**Unchanged on 2026-12-10; applies to `0aaf1c792` as it is.** Upstream still links Media3 (`-Pvideo=1`) only for a plan that makes a `video`
node or a development build (`androidLibraryArgs` in `scripts/android-manifest.mjs`), and `host/android/app/build.gradle.kts:49` still adds
the playback service only when `video && audio_session == "playback"`. So an app whose only background sound is its own deck still needs it.

**Re-made against `8552d20f9` on 2026-11-27.** Upstream moved the decision that links Media3 out of `scripts/agent-android.mjs` (`assembleApk`) into `androidLibraryArgs` in `scripts/android-manifest.mjs`; the patch's one change sits there, which `assembleApk` and `app-cli.mjs` both call.

Autoradio's deck plays spoken and remote audio under a media session. Exact linked Media3 and its `PlaybackService` only when the
plan made a `video` node, or for a development build without Maven libraries; an app whose `audio_session` is `playback` had no
service and nothing kept the sound alive with the activity gone. The patch:
- `androidLibraryArgs`: `-Pvideo=1` also when `app.json`'s `audio_session` is `"playback"`, so the app links the `:video` project
  (Media3) and the `backgroundPlayback` blocks in `host/android/app/build.gradle.kts` add the playback service, its permissions and its
  manifest entry. Nothing changes for an app that neither plays in the background nor makes media nodes.
- Verified by building the Autoradio lab-one APK and driving it on the Motorola: the service starts (`Background started FGS`), the
  media session reports our metadata and position, and playback survives Home (`docs/evidence/android-a2-deck-2026-11-26/`).

At `0aaf1c792` the service's claim API changed (`PlaybackService.claim(context, player, artwork, lost)`, upstream `5962837cb` and
`3f1b2ba7a`): a dropped claim calls `lost` instead of pausing the player. `mobile/exact-package/android/DeckMediaEngine.kt` was adapted in the
same change (`playbackLost`).

## 0002 a bound package's shared libraries reach the APK

**Re-made against `0aaf1c792` on 2026-12-10; applies by `git apply --check`; not compiled or run.** Upstream still stages only its own
libraries (`stageGpuLibraries`, the sound library and the bake into the app's `rust/jniLibs`) and passes no bound package's `jniLibs`, so the
patch is still needed. Same two files and the same checks; re-anchored: in `extensionArgs` the return line now ends with
`backupExcludeArgs`, `assetStatementsArgs` and `androidLocaleFilterArgs`, and `-PextensionJniLibs` follows them; in `build.gradle.kts`
`extensionDirs` is now a `val` read once, and the `jniLibs` line follows its `forEach`. It reuses upstream's exported `loadAlignment`
(`scripts/agent-android.mjs:794`). The Gradle comment no longer says "uncompressed": `packaging.jniLibs.useLegacyPackaging` is upstream's
(true when the app has GPU modules).

Autoradio's Android models are native code (`libautoradio_models.so` plus llama.cpp and ONNX Runtime), and the package's
`android` directory is where its Kotlin lives. Exact passed only a package's Kotlin to Gradle, so a package could not ship a
`.so`. The patch:
- `scripts/agent-android.mjs` (`extensionArgs`, new `extensionLibraries`): each bound package's `jniLibs/<abi>/` directory, when it
  exists, is checked (it must resolve inside its package; only `.so` files; each file starts with the ELF magic and has a LOAD
  segment at least 16 KiB aligned, so a zero-LOAD or non-ELF file cannot slip through) and passed as
  `-PextensionJniLibs`; `mobile/scripts/check-android-model-runtime.py` independently refuses a missing, stale or
  foreign staged runtime before an Android build;
- `host/android/app/build.gradle.kts`: that property adds each directory to `sourceSets["main"].jniLibs`, so the libraries
  are packaged where `System.loadLibrary` finds them.
- The check refuses a 4 KiB library by name before Gradle runs, so a package cannot ship an APK that fails on a 16 KiB-page
  device. Not changed: the app's own Rust libraries, GPU modules and assets, which keep their existing staging.
- Verified at `f53347503` and `8552d20f9` by building the Autoradio lab-one APK, whose `lib/arm64-v8a` carries the package's five
  libraries, all 16 KiB aligned, and by running that APK's JNI runtime on the Motorola
  (`docs/evidence/android-a6-model-runtime-2026-11-26/`).

## Moving the build tree from `8552d20f9` (the lead, once)

`setup-exact.sh` takes off only patches that match the files in this tree, so it cannot take off the old 0001 (deleted) or the old 0002
(re-made), and `git checkout` of the new pin then refuses the old checkout's local changes. Before running it in the build tree, take the
old patches off with the copies in git (`OLD` is the commit before this change):

```sh
for P in 0003-media-player-for-background-playback 0002-android-package-shared-libraries 0001-markdown-editor-hides-all-syntax; do
  git show "$OLD:mobile/exact-patches/$P.patch" | git -C mobile/.exact-src apply -R
done
git -C mobile/.exact-src status --short        # empty
```
