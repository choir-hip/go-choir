# A live Texture about a port closure

2026-12-27. Exploratory local experiment, uncalibrated. No shipping code changes.
Use the existing Exact 3 preview pin `f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8`.
Compared the [upstream guide](https://github.com/expo/exact/blob/06dacfbc52c086bb3b92cb9aa2b8560db1326868/docs/site/pages/server-driven-ui.md),
`sdui/host/src/runtime.rs`, `sdui/server/src/jsonl.rs` and Web
`surface-host.mjs` and `cell-graph.mjs` with upstream `06dacfbc52`.
These five files were byte-identical. Only the pin ran here.

## The editorial question

How much cargo would wait if a port closed? Illustrative values throughout.
While Autoradio discusses a port, show the article's map, then a chart.
The reader changes the closure duration. A reporter corrects the arrival rate.
An agent revises the model to include diversion through a second port.
Can we change both data and logic while the reader is still exploring?
The experiment exercises the calculator inside this proposed article.
There is no map, audio integration, published article or network service in the probe.

## Results and failure cases

The upstream JSONL compiler emitted six frames. We mounted the final skeleton,
not a progressive stream. Rust and the Web JS graph under Node consumed the
same bytes. No model, fork, app recompile or downloaded native module was needed
to change the expression. Both programs were compiled from data at run time.

| Change | Days | Arrivals/day | Waiting |
|---|---:|---:|---:|
| Open A | 3 | 120 | 360 |
| Reader explores | 7 | 120 | 840 |
| Input corrected | 7 | 90 | 630 |
| Reader explores again | 2 | 90 | 180 |
| B subtracts 10 diverted/day and sets arrivals to 100, Rust automatic migration | 2 | 90 | 160 |
| B fresh Web graph or different Rust identity | 3 | 100 | 270 |
| B with the reader's duration and the new source | 2 | 100 | 180 |

Rust [remount_preserving](https://github.com/expo/exact/blob/f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8/sdui/host/src/runtime.rs#L414)
copies matching cells by name and kind for the same message ID. It retained
an obsolete input along with the intended choice. A truncated remount left
the prior graph intact. A malformed calculation degraded to a placeholder
with count 1. Reject such a publication before activation. The upstream
[Web mount](https://github.com/expo/exact/blob/f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8/web/sdui/src/surface-host.mjs#L569)
constructs a fresh graph. We explicitly transferred only days. The two valid
180s have different bases. Test the inputs and revision as well as the result.

## Design for the first real client

- Keep source, evidence, part IDs, revision and assets in Choir. Compile a
  projection for the installed renderer. Never store X3WD as the only copy.
  Upstream makes no cross-release compatibility guarantee. Retain text and
  an accessible table for unsupported clients.
- The earlier automatic and selective cell migration tests characterize
  renderer behavior only. A durable reader edit forks A on the reader's
  computer. B arriving leaves that fork pinned to A. Incorporating B requires
  an explicit merge. Reject stale deliveries and keep the last good revision
  on failure. Keep transient focus and playback local to the session.
- Use the existing article reader for media, transcripts and citations.
  Use the playback clock and v4 cue IDs to select a part. Preserve manual
  exploration through seek and pause until the listener resumes following.
  No widget should gain raw session, file, mail or publication authority.
- [X3RS and X3WD](https://github.com/expo/exact/blob/f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8/docs/site/pages/sdui.md)
  solve different tasks. X3RS arranges a limited screen with registered
  islands and actions. X3WD handles local formulas, charts and controls.
  Start with a clean Exact 3 app. Use Exact 2 as the reference client.
  No source staging, render substitutions or compatibility adapter.
- The standard mobile remote screen shows a placeholder per upstream.
  The demo uses custom native hosts. Linking the widget bridge alone proves
  no working app integration. First verify actual Web and iOS stock widget
  mounts, input, focus and theme changes, then Android. Record any native
  glue separately. No claim of physical-device or browser proof here.
- Before porting the shell, prove one persistent account-scoped runtime for
  playback, sync, subscriptions, cancellation and logout across named calls.
  Exercise every existing theme, stacked overlays, gestures and accessibility
  without stage replacements. A widget success alone cannot clear a cutover.
  Upstream maintenance of these preview surfaces remains uncertain.

## Physical controls on 2026-12-27

At Exact 3 `f120c7b3c7`, the Android upstream showcase on a Moto g stylus
5G (2023), Android 14, rendered the port fixture in its mortgage slot.
The stock demo labels still say mortgage and quiz. A loopback fixture server
answered meta with digest 0, mortgage with A then B, and the required second
quiz slot with B throughout. The unrelated feed was unavailable by design.
The upstream build script stopped before installation so the device and port
could be selected explicitly. The Activity and renderer were unchanged.

- Connect with `adb reverse tcp:18787 tcp:18787`, pass the Activity extra
  `sdui_base_url=http://127.0.0.1:18787` and tap X3WD Widgets. A mounted
  with rc 0, a visible chart and “Containers waiting: 360”.
- Remove that reverse mapping and drag the slider from (190,1238) to
  (300,1238) over 500 ms at 1080×2400. The chart changed and the count
  became 840 with the fixture unreachable.
- Restore the mapping, serve B for mortgage and tap the widget tab again.
  B mounted with rc 0 and preserved seven days, giving 7 × (120 − 10) = 770.
  This was an explicit refetch in the same process. It proves neither push
  delivery nor survival after process death.

SHA-256 receipts for the release-mode, debug-signed showcase and wire bodies

```text
deed93cccae39e5cde44437eff3054bbc031378e5fc65dca1241baedeb944ea9  SduiDemo.apk
0b0136ab2707010f81d331a1fdf31a44a1a62f8cb0fa8674c0a6c9559f2cd17e  a.bin (198 bytes)
6746599e6ad25998bdec1719af6e2e59aa494506f4e04d99efa46a14533cf4b1  b.bin (222 bytes)
```

### Ordinary Android release

The preregistered stock claim failed on the Moto. The APK SHA-256 was
`e129231aa37ed600fec92f91a6ec12be76fb904a59ba26817f856a968a46f6d2`.
Copy the pinned demo app.json, use news.choir.k26probe for both IDs and
Port Lab for the names, and retain just the mortgage site in regions.sites.
Run `exact check --strict` then `exact build android --release --profile direct`
on this app.contract.

```text
component PortLab:
  view:
    column width="100%" height="100%" box-sizing="border-box" padding=20 gap=12:
      h1 "Port closure"
      widget-surface id="mortgage" min-height=624 testId="demo-widget-mortgage" width="100%":
        text "Waiting for port widget"
```

Both passed. Restore A. Forward both 8787 and 18787 to the same fixture.
Start exact.android.ExactActivity with the demo URL extra, force-stop,
start again and repeat the drag. Both launches showed the heading and
fallback. The server log stayed at 13 lines. Reopening the demo against
that server immediately fetched A and displayed 360 again.

The extra is a demo convention. This test found no automatic binding.
It did not feed bytes to a stock decoder and observe a rejection.
At the pin, contract/lower/src/tags.rs creates a clipped view carrying
a semantic tag. The demo Activity supplies the URL, request and native
tree mount. The private sample declaration has a Linux region resolver.
No equivalent Android consumer was found. Test one isolated mount next,
keeping the calculation, chart data and revisions in the shared program.

Exact 2 reference inventory only. The Moto has lab 1.1 build 516592.
The paired iPhone 14 Pro Max has Choir 1.1 build 510786. Neither build
was replaced. Matched journey and accessibility captures are still due.

## Which host can carry the article?

| Path | Observation | Decision for M1 |
| --- | --- | --- |
| Stock mobile widget-surface | Both phones stayed on the waiting text. Android made no fixture request. | Keep as a control. The iPhone observation alone cannot identify the failing stage. |
| Showcase | Interactive widgets worked. The feed showed rc=-3 and blank tabs. | Separate the two formats. The demo cannot establish release integration. |
| Android module view | The public bridge and tree work with a custom AAR, JNI library and demo chart view. | Test a supported chart implementation and projected control names. |
| iPhone module view | The public session and tree work with ExactVectors in a renderer framework packaged before signing. | Verify the packaged bytes on every build. |
| Web | Direct mount and a snapshot wrapper exercised the article. | Repeat in the actual client. |

Use one shared scrolling page with two independently keyed module views
for the next end-to-end run. On each fresh release install keep the same
binary through the entire mobile journey below. Capture the chart and
accessible controls after each transition. Separate runs cannot establish
that the steps compose.

## Release decision

Owner sequence, 2026-12-27. These are proposed acceptance tests. See the device observations above for partial results. Keep the current preview separate.

1. **Mobile first.** Use the same compiled fixture on iOS and Android.
   Run the upstream [iOS](https://github.com/expo/exact/blob/f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8/apps/sdui-demo/ios/SduiDemoViewController.swift#L518)
   and [Android](https://github.com/expo/exact/blob/f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8/apps/sdui-demo/android/SduiDemoMainActivity.java#L482)
   hosts as controls. The deciding run uses a fresh ordinary Exact 3 release
   build with no dev channel. Fetch A, drag offline, receive B without a
   rebuild, reject a bad frame, background, kill and reopen. Verify pixels,
   touches, chart, accessibility and state on both devices. Document any
   missing public mount API and smallest host binding. A custom demo success
   alone does not establish standard integration.
2. **Program and branch.** In a disposable fixture create a reader fork at A
   with two days and 120 arrivals (240). Publish B separately (270). Prove
   both reopen independently. Explicitly merge B into the fork (180). Submit
   a chosen revision, reject it without upstream change, then exercise a
   fresh approved proposal. Refuse stale approvals and unauthorized writes.
   This tests the design without shipping the future submission feature.
3. **Host and headroom.** Prove playback behind a locked screen, interruptions,
   subscriptions, cancellation and account changes without moving shared app
   logic into two native clients. Synchronize a cited image and chart to
   audio, seek, take manual focus and resume. Change an inbox layout and
   behavior during composition with no rebuild, draft loss or duplicate send.
   Separate stock support, small platform bindings and changes requiring an
   engine fork. Record unsupported behavior explicitly.
4. **Parity before release.** Capture the same journeys on Exact 2 and 3
   with matching data, device and appearance. Cover every bundled theme,
   typography, launcher, gestures, overlays, reader citations, audio queue,
   podcasts, takes, recording, sign-in, sync, offline recovery, notebook,
   mail, files, settings and publishing. Include Web, iPhone and Android,
   low-end hardware and existing account upgrades. Record latency, memory
   and audio continuity alongside screenshots and owner acceptance.
5. **Decide.** Stop the rewrite on a blocking mobile or program capability
   gap. If the probe passes, port incrementally and require parity before
   switching. An inconclusive or regressing port blocks adoption. After M3 ship clean
   Exact 3 as the sole choir.news client in M3.5. Polish live and verify signed builds
   through TestFlight and Play testing before adding capabilities.

## Reproduce

Run the following shell block from the Choir root on the lead Mac. It extracts
the three fenced fixtures below into a temporary directory. Cargo uses the
local pin and cached dependencies. Remove only that temporary directory after use.

```sh
set -eu
X="${EXACT3:-$PWD/.lane/trees/qa-mac/mobile/.exact3-src}"
export X RUSTUP_TOOLCHAIN=1.100.1
test "$(git -C "$X" rev-parse HEAD)" = f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8
D=$(mktemp -d)
echo "$D"
mkdir "$D/src"
cp "$X/Cargo.lock" "$D/"
python3 - "$D" <<'PY'
import pathlib, re, sys
s = pathlib.Path('docs/evidence/exact3-port-texture.md').read_text()
for lang, path in [('jsonl','news.jsonl'),('rust','src/main.rs'),('js','web.mjs')]:
    data = re.search(r'^\x60{3}'+lang+r'\n(.*?)^\x60{3}$', s, re.M|re.S).group(1)
    (pathlib.Path(sys.argv[1])/path).write_text(data)
PY
cd "$D"
cat >Cargo.toml <<EOF2
[package]
name="texture-probe"
version="0.1.0"
edition="2024"
[dependencies]
exact-core={path="$X/engine/core"}
exact-sdui-server={path="$X/sdui/server"}
exact-sdui-host={path="$X/sdui/host"}
exact-sdui-wire={path="$X/sdui/wire"}
EOF2
/usr/bin/lockf -k -t 120 ~/.cache/autoradio-mac-build.lock cargo run --offline -j 3
node web.mjs
```

```jsonl
{"op":"init","id":"port","title":"How much cargo waits if a port closes? Illustrative data"}
{"op":"cell","id":"days","kind":"number","value":3}
{"op":"cell","id":"daily","kind":"number","value":120}
{"op":"calc","id":"waiting","expr":"days * daily"}
{"op":"series","id":"queue","var":"d","from":1,"to":"days","max":30,"x":"d","y":"daily * d"}
{"op":"node","id":"duration","parent":"root","kind":"slider","cell":"days","min":1,"max":30}
{"op":"node","id":"total","parent":"root","kind":"kpi","ref":"waiting","label":"Containers waiting"}
{"op":"node","id":"history","parent":"root","kind":"chart","mark":"area","series":"queue"}
{"op":"done"}
```

```rust
use exact_core::sub_arena::{SubArenaId, SubArenaQuota};
use exact_sdui_host::{WidgetHost, WidgetRegion};
use exact_sdui_server::JsonlCompiler;
use exact_sdui_wire::ScalarValue::Number;
fn main() {
    let source = std::fs::read_to_string("news.jsonl").unwrap();
    let (frames, degraded) = JsonlCompiler::compile_document(&source).unwrap();
    assert_eq!(degraded, 0);
    let mut host = WidgetHost::new(1);
    let mut region = WidgetRegion::new(SubArenaId(1), 101, 111, "Port");
    let out = region
        .mount_skeleton_frame(
            &mut host,
            &frames[frames.len() - 2].bytes,
            SubArenaQuota::SANDBOXED_DEFAULT,
        )
        .unwrap();
    println!("{} frames, {:?}", frames.len(), out.rendered_texts);
    for (index, value, total, len) in [(0, 7., 840., 7), (1, 90., 630., 7), (0, 2., 180., 2)] {
        let next = region.set_cell(&mut host, index, Number(value)).unwrap();
        let g = region.graph.as_ref().unwrap();
        let points = g.series_points(0).unwrap();
        println!(
            "{:?} {:?} {:?}",
            g.cell_values(),
            next.rendered_texts,
            points.last()
        );
        assert_eq!(points.len(), len);
        assert_eq!(points.last().unwrap().y, total);
        assert_eq!(g.calc_value(0), Some(&Number(total)));
    }
    std::fs::write("a.bin", &frames[frames.len() - 2].bytes).unwrap();
    let revised = source
        .replace("120}", "100}")
        .replace("days * daily", "days * (daily - 10)")
        .replace("daily * d", "(daily - 10) * d");
    let (b, d) = JsonlCompiler::compile_document(&revised).unwrap();
    assert_eq!(d, 0);
    let bytes = &b[b.len() - 2].bytes;
    std::fs::write("b.bin", bytes).unwrap();
    let q = SubArenaQuota::SANDBOXED_DEFAULT;
    host.acknowledge_and_bless(101, 111);
    region
        .remount_preserving(&mut host, 101, 112, bytes, "Port", q)
        .unwrap()
        .unwrap();
    let g = region.graph.as_ref().unwrap();
    println!("same identity: {:?} {:?}", g.cell_values(), g.calc_value(0));
    assert_eq!(g.calc_value(0), Some(&Number(160.)));
    region.set_cell(&mut host, 1, Number(100.)).unwrap();
    assert_eq!(
        region.graph.as_ref().unwrap().calc_value(0),
        Some(&Number(180.))
    );
    host.acknowledge_and_bless(101, 112);
    assert!(region
        .remount_preserving(&mut host, 101, 113, &bytes[..8], "broken", q)
        .is_err());
    assert_eq!(
        region.graph.as_ref().unwrap().calc_value(0),
        Some(&Number(180.))
    );
    region
        .remount_preserving(&mut host, 102, 114, bytes, "Port", q)
        .unwrap()
        .unwrap();
    assert_eq!(
        region.graph.as_ref().unwrap().calc_value(0),
        Some(&Number(270.))
    );
    println!("refreshed 180, truncated revision retained 180, different identity 270");
    let bad = source.replace("days * daily", "missing * daily");
    let refused = match JsonlCompiler::compile_document(&bad) {
        Ok((_, d)) => {
            println!("bad formula degraded={d}");
            d > 0
        }
        Err(_) => true,
    };
    assert!(refused);
}
```

```js
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
const base=process.env.X+"/web/sdui/src/";
const {decodeFrame,MAGIC_X3WD}=await import(base+"host-core.mjs");
const {WidgetCellGraph}=await import(base+"cell-graph.mjs");
const load=file=>new WidgetCellGraph(decodeFrame(readFileSync(file),MAGIC_X3WD));
function check(g,total){
  assert.equal(g.calcVals[0].v,total);
  assert.equal(g.seriesVals[0].at(-1)[1],total);
  console.log("Web",g.vals.map(v=>v.v),total);
}
const a=load("a.bin");
check(a,360);
a.setCell(0,{k:0,v:7}); check(a,840);
a.setCell(1,{k:0,v:90}); check(a,630);
a.setCell(0,{k:0,v:2}); check(a,180);
const b=load("b.bin");
check(b,270);
b.setCell(0,a.vals[0]); check(b,180);
```

## iPhone control and next test

The iPhone 14 Pro Max on iOS 27.4 accepted a separately signed upstream
showcase. The simulator script was retargeted to iphoneos, arm64 iOS 17
and the device Rust target, with a separate bundle ID, development signing
and a local network purpose string. The Swift sources were unchanged.
Signed executable SHA-256
`f69ee09aa14b220af6736fb4e2440083f2e14a056c8213bc1e7698ebb54e5b52`.
The first attempt fetched A without completing bootstrap. Relaunch with
EXACT_SDUI_URL on the private LAN produced meta at 09:09:14 UTC and both
widget responses at 09:09:30. The second request is downstream of the first
mount call. Neither that sequence nor HTTP 200 proves pixels or touch.
The server was then stopped for the offline check.

Test the public module view mechanism at the pin, documented in
`modules/AUTHORING.md` under Build a widget, with `apps/shop/modules/item-entry`
as the host control. Require one shared contract, release builds, a native
view on each phone, no host edits and no duplication of the article formula.
Check dependency packaging before styling. A hand-written Activity or
UIViewController wrapping the whole app would just repeat the control.

### iPhone interaction and return to the article

Owner screenshots at 04:12 ET show both mounts returning zero. The top
slider moved from 1,320 to 2,280 containers (11 to 19 days at 120 per
day). The other stayed at 810 (nine days at 90 per day). After visiting
the other tabs and returning, both values were still visible. The phone
fetched both bodies at 09:12:10 and 09:12:21 UTC. This proves independent
on-screen interaction and a successful online return in the showcase.
The screenshots do not establish offline input, cold reopen or frame rate.

An earlier return with the fixture stopped left a blank page and timeout.
In the pinned SduiDemoViewController, loadWidgetsTab clears content before
requesting both widgets. A Choir reader must keep the verified revision
available during refresh, including after navigating away. Exercise offline
re-entry, invalid replacement and cold reopen separately from a mounted drag.

The original fixture served only widgets and metadata. Overview, Finance
and Study received HTML 404 responses on the screen and stream endpoints.
The demo printed “push live” alongside rc=-3 on a 330-byte response. Treat
that as a failed feed test. Require decoded content, a working action and
a retained scratchpad edit before counting remote screen support.

### Full feed and ordinary iPhone follow-up

With the pinned demo server's native endpoints restored, each of Overview,
Finance and Study returned a binary X3RS body (560, 557 and 551 bytes).
The port fixtures remained byte-identical. On the Moto, entering K26port
in the client scratchpad and pressing Server Action (+1) advanced v1 to v2
and clicks 0 to 1. The scratchpad retained K26port. This tests a local
edit surviving an online server update within the demo. It says nothing
about durable drafts or publication authority.

The ordinary iPhone build used the same contract as stock Android. Direct
release required catalogue linking. The pinned mobile_worker.py ios-payload
command on the Mac produced a device package once TMPDIR and the output were
on the same volume as the checkout (cross-device rename of dSYM failed
otherwise). SHA-256 of unsigned.ipa was
`3adbd7fad1b311b5d324eb5f2fdf542fd82b57cd2ce418813a7855a16d393dcd`.
After development signing and installation, the owner saw “Waiting for port
widget” in Port Lab. Both stock hosts displayed the fallback. The demo and
the ordinary app are separate installations.

### Android public module experiment

A clean release using the pinned shop item-entry provider accepted Seven
and changed the shared heading to Seven. A bare Kotlin import of the
upstream tree view failed with an unresolved reference. Packaging the
provider's native dependency explicitly worked.

1. Use the Android showcase's compiled Java bridge, tree and VectorChartView
   classes without the Activity. Build the pinned sdui_android example as
   a release cdylib for aarch64-linux-android. Pass the linker
   `-Wl,-z,max-page-size=16384` and `-Wl,-soname,libsdui_android.so`.
   The showcase binary alone used 4096-byte LOAD alignment.
2. Package classes.jar, AndroidManifest.xml and
   `jni/arm64-v8a/libsdui_android.so` in widget.aar under the module's
   android directory. Declare that single library under android.contributions
   for android/widget.aar. The builder refused the undeclared library.
3. In the ExactNativeInstance create the sandboxed tree, supply its chart
   factory and mount the fetched frame on the UI thread. Close the bridge
   on destroy. The test used a length-prefixed loopback fixture over adb
   reverse. There is no Choir session, arbitrary URL or production transport.
4. Keep the message ID stable across revisions. Use a separate request
   sequence to discard late responses. With the request sequence as message
   ID, B reset seven days to three (270) twice. The pinned sdui/host/src/ffi.rs
   documents live value migration by matching message ID, name and kind.
   Changing only the message ID argument to a constant for this one widget
   preserved seven days (770). A real reader must key that identity by the
   particular document and widget, with separate identities across forks.

On the physical Moto, A showed 360. Removing the reverse mapping, dragging
to seven and requesting a refresh showed 840 with the chart still visible
and “Refresh unavailable”. Restoring the mapping and tapping Refresh
mounted B at 770 in the same release process. No upstream edits, Choir
compatibility adapter or native article calculation. Cold persistence,
navigation, malformed frames and iOS parity remain open.

```text
08efe4c55e4682ae618b4c3c3cb7b032285540902458a3ce09b87004384027bd  ordinary module control APK
4c3fda01ff4dc4206e4afc737639a81dfca7c440abd6541b2327742f1714b537  request sequence APK
9ec78e866b2b8fe86b2c966b7cd8cb8bfed80fa74d000af16aa02417926a010e  stable identity APK
```

### iPhone public module experiment

The ordinary item-entry control built for a physical iPhone. Importing
ExactAppModules in the app's provider exposed the view factory but left
ExactSduiTreeView and ExactSduiSessionBridge out of scope. That is a Swift
module boundary. The next test uses the device framework location documented
in modules/AUTHORING.md at the pin.

Use the same app.contract as on the Moto. Package the pinned SduiBridge.swift,
ExactSduiTreeView.swift, ExactVectors and the arm64 release exact_sdui_host
library in PortRenderer.framework under the module's ios/Frameworks/iphoneos.
The Objective-C interface exposes a UIView and mount(Data). The sandboxed
tree uses arena 2, message 1 and widget hash 0x1210 for this single fixture.
The provider retains the view and session, fetches on first display and
explicit Refresh, and sends the result through the shared contract event.
An unavailable endpoint must leave the mounted chart interactive. No
personal network address, signing material or compiled framework belongs in git.

Port Live has a separate app identity. Check A at three days (360), disconnect
the fixture, move to seven days (840), refresh while disconnected, then
serve B and refresh at seven days (770). The two mobile frames are 198 and
222 bytes. The earlier Rust input migration table uses a different sequence.

The pinned mobile worker produced Port Live build 1, unsigned IPA SHA-256
`fc8ae583c145201b4620527b9d70bebf2cb5985e2f51925d5052d1c1138e7a8a`.
The device framework was present in the package. Development signing,
strict deep verification, installation and launch succeeded. The owner
confirmed a chart showing 360 on the iPhone. This resolves the linkage
question without an upstream patch.

The owner confirmed 840 and the chart remained after Refresh with the
iPhone fixture server stopped. Restarting it with the 222-byte B frame
and tapping Refresh without moving the slider produced 770. This supports
K26-C2 for both physical phones. The release app stayed installed throughout.

### A rejected revision blocked recovery

**Problem.** The experimental bindings used a single widget hash for all
frames. A rejected revision could disable subsequent good updates.

**Evidence.** On the Moto with B showing 770, redirect the test socket
to a one-shot server returning the first 197 bytes of A with an accurate
big-endian length of 197. Refresh showed “Refresh unavailable” and 770.
Moving the slider one day produced 880. Restore the normal socket. The
server sent valid A (198 bytes), then B (222 bytes). Both left the error
and 880 in place. Expected A at eight days was 960. The UI alone does
not identify the return code.

**Belief.** At the pin, sdui/host/src/runtime.rs remount_preserving calls
quarantine_widget on decode failure. Subsequent attempts check the pair
(message ID, widget hash). The test passed the same pair for every revision.
Preserve logical identity for state migration and compute the hash from
the actual received bytes. Keep the same quarantine for repeat bad bytes.

**Remaining error.** Test fresh valid content in the same process, then
repeat on iPhone. This experiment does not cover persistence across launch.

### Recovery and stale publisher input

The Android test APK
`39788d27686a0c58988ba00257cdeadab5ccf1ef8ec023fff43d1ac5e06e5752`
used the first eight bytes of SHA-256 of the received frame as a big-endian
widget hash. This is a quarantine key only. Message ID remained 1.
In one process fresh B showed 270, truncated A returned −4 and a repeat
returned −6. B still responded at seven days with 630. Complete A then
returned 0 but showed **700**, failing the prediction of 840.

Both transitions retained the old daily cell. A to B gave 7 × (120 − 10)
= 770 instead of 630. B to A gave 7 × 100 = 700 instead of 840. K26-C2
proved the mount and duration continuity only. K26-C3 recovered the mount
but failed its numerical criterion. Test compiling published rates directly
into the KPI and series expressions. The only live cell needed is days.
This is a choice of representation within one Texture. User-authored
changes still fork the whole Texture on the user's computer.

### Reproducing a publisher correction

Use the same crate and news.jsonl above. Save this as src/bin/published.rs
and run `cargo run --offline --bin published`. Only days remains mutable.
Both the number and graph use the published rate. These are synthetic
examples. A real authoring system should derive both from one fact.

```rust
use exact_sdui_server::JsonlCompiler;
fn main() {
    let source = std::fs::read_to_string("news.jsonl").unwrap();
    for (file, rate) in [("corrected", "(100 - 10)"), ("original", "120")] {
        let article = source
            .lines()
            .filter(|l| !l.contains("\"id\":\"daily\""))
            .collect::<Vec<_>>()
            .join("\n")
            .replace("daily", rate)
            + "\n";
        let (frames, degraded) = JsonlCompiler::compile_document(&article).unwrap();
        assert_eq!(degraded, 0);
        std::fs::write(format!("{file}.jsonl"), article).unwrap();
        std::fs::write(format!("{file}.bin"), &frames[frames.len() - 2].bytes).unwrap();
    }
}
```

| Frame | Bytes | SHA-256 |
|---|---:|---|
| corrected.bin | 220 | `7f81d904041b5cca055849f5af646c7760fd2c17ded65c476de548992facd07a` |
| original.bin | 196 | `d9366edca716476edf21e6175263c87c3b48e35b29f3e42b3e39723008d344f6` |

The Moto continued in the same process, from 700 to 630 at seven days.
Moving to eight days produced 720. Refresh with original.bin produced
960 and both mounts returned 0. No client rebuild between these steps.
A straight line on autoscaled axes cannot independently prove its values.

For a separate Web graph check, retain the imports, load and check helpers
from web.mjs above, then replace the test body with the following. Node
passed 60 totals and all 930 point pairs for the two byte-identical mobile
payloads. The harness passes days explicitly. It proves neither automatic
state transfer on Web nor browser rendering.

```js
const revised=load("corrected.bin"), initial=load("original.bin");
for(let days=1;days<=30;days++){
  revised.setCell(0,{k:0,v:days});
  initial.setCell(0,revised.vals[0]);
  check(revised,days*90);
  check(initial,days*120);
  for(const [g,rate] of [[revised,90],[initial,120]]){
    assert.equal(g.vals.length,1);
    assert.equal(g.seriesVals[0].length,days);
    g.seriesVals[0].forEach(([x,y],i)=>assert.deepEqual([x,y],[i+1,(i+1)*rate]));
  }
}
```

The iPhone fixture served the same 220 bytes and the owner observed 770
change to 630 with the slider untouched. Both phones converged despite
different prior rates. This confirms the narrow K26-C4 experiment. The
iPhone build still uses the single test hash. Do not ship that binding.
No production article, persistent fork or public route changed.

### iPhone recovery diagnostic

On 2026-12-27 the Port Live diagnostic replaced only the app-owned
framework executable in the unsigned test bundle, then signed the framework
and app again, verified both and installed on the paired iPhone. The
pre-signing framework SHA-256 was
`baf8a908487f9b6ec90dcb89831d1224e22108c8e5e4e4a237f53ecfdfa91c1c`.
The earlier single-hash warning refers to build 1 before this diagnostic.
For each frame use the first eight bytes of SHA256.hash(data:) in big-endian
order with the same message ID and arena. Fetch corrected.bin, then fetch
original.bin once and offer its prefix twice before offering it intact.
The two truncations were made on device. The diagnostic dispatched
UISlider.valueChanged at 8 after the second refusal. Read the visible
UILabel strings, slider and bridge.copyProjectedTexts() from the same
tree after each operation and retrieve Documents/recovery.txt via devicectl.

```text
bytes=220 rc=0 refreshed=true labels=["Containers waiting", "270"] slider=[3.0] projection=["3", "Containers waiting", "270"]
bytes=195 rc=-4 refreshed=false labels=["Containers waiting", "270"] slider=[3.0] projection=["3", "Containers waiting", "270"]
bytes=195 rc=-6 refreshed=false labels=["Containers waiting", "270"] slider=[3.0] projection=["3", "Containers waiting", "270"]
after slider labels=["Containers waiting", "720"] slider=[8.0] projection=["8", "Containers waiting", "720"]
bytes=196 rc=0 refreshed=true labels=["Containers waiting", "960"] slider=[8.0] projection=["8", "Containers waiting", "960"]
final labels=["Containers waiting", "960"] slider=[8.0] projection=["8", "Containers waiting", "960"]
```

This is a UIControl event and view inspection, not a finger gesture,
pixel capture or cold restart. It resolves the two-bad-frames recovery
question without changing upstream Exact. The diagnostic auto-runs on
first successful mount. It is unsuitable for a shipping app.

### Exact 2 baseline walk on the Moto

2026-12-27, signed out, news.choir.autoradio.lab.one 1.1 (516592),
1080 × 2400, density override 540 (physical 400), font scale 1.15,
System selected with Default showing Rothko Triad dark. No settings
were changed. A single hot activity launch took 111 ms per am start -W.
One dumpsys meminfo sample showed 159733 KiB PSS and 165788 KiB RSS.
These are observations, not cold-start measurements or thresholds.

1. Open Autoradio. Check public headlines with Play and Add, sign-in
   above the persistent player, and the six-item deck.
2. Open the lower-left launcher. Check search, a three-column grid
   (Autoradio, My notebook, Paper, Textures, Files, Mail, Imported
   documents, Shows, Settings), and the deck below it.
3. Choose Settings. Check Edit my edition, Light/Dark/System, Default,
   Chrome Pastel, Depth, Gzhel, Lantern, Liquid Metal, Newsprint,
   Rothko Triad, Rothko Daylight and Signal. Scroll from the Default
   preview to Signal. Distinct swatches and different card materials
   were visible. The Android accessibility tree exposed Default as
   selected and the last three cards as clickable. Return by launcher
   to Autoradio. The player remained visible. Sound was not measured.

**Existing defect.** At this density and font scale, the Default name and
AAA contrast label overlap on initial entry and after scrolling back.
The accessibility node groups the card, so a node-presence test misses
the collision. Require non-overlapping text at the same settings in M3.
The layout cause remains unverified. Full application of every theme,
other schemes, VoiceOver/TalkBack, matched iPhone and Web walks, signed-in
flows, low-end hardware and playback continuity remain open.

Local capture fingerprints in walk order (raw device images stay private).

```text
9d77b41ee90c2d2917c4d675c2b810fce068e9fd63cfd687e59e4038130213cb  labhome.png
8326056f9adc9c4144ea9cc40ed12f234df9cc6b9f3476bb688159a5e41cc9fd  lablauncher.png
bdeb7ae344e9a3af7658103579278b1dbbe4d2a3d1ca5b7813a4fe951da1604a  labsettings.png
d209ce6021981488a9d2f74dfdc78c3981bdb9253898b1e8f88fb4b23d34102f  labcards1.png
33ce5bab68a5d2f3cf7478132af8ef0f2b8d3de67e8c90555893cc63f27381f6  labcards2.png
dd5be2b6a997a3c9bf07d056eaf8031f51e331f3da3e663d8476f3dcc08a5f6a  labcards3.png
871b531869c48b385ec0b7fc110554fe1cace833e9b7c69845de83cfcae47f19  labcards4.png
8a950333d2dff8f358e42861a02bf5fd1d625c4c12661138b0b4bb579a337df5  labcards5.png
```

### Two documents after process death

Both experiments use the same original.bin (196 bytes) and corrected.bin
(220 bytes) from the recipe above. The two fixture identities each get a
bridge and private file. The first cell is days by construction. Neither
probe relies on a shared live session after termination.

| Host | Seed | Stop and reopen | Change only Original |
|---|---|---|---|
| Moto | Two item-entry instances. Drag to two and seven, then Save on each. | Remove adb reverse for 18798 and 18799 and stop the length-prefixed server. Force-stop the test package. PID 20248 to 20481, COLD, 215 ms. Both charts visible at 240 and 630. | Drag to three. 360 and 630 persisted through Home and hot return (74 ms). |
| iPhone | One item-entry hosts two trees. Download corrected via HTTP on 18793, original on 18797. Set two and seven by UIControl. | Stop both servers. Launch with --terminate-existing. Device receipt below. | Automated change to three. View labels and slider values inspected, no pixel assertion. |

Android used AtomicFile in noBackupFilesDir. The test AAR includes the demo
VectorChartView. iOS wrote protected atomic JSON into Application Support.
The outer iOS provider still attempts an initial network refresh. Restoring
the two trees succeeds independently of it. No platform-wide network setting
changed. This is local cache feasibility with explicit fixture saves, not a
single shared cold-start implementation. No account, fork, autosave or
interrupted-write guarantee follows. The transport ports are test keys only.

```text
Android APK 2107c8daee2af5ed073f0265521f608ee6333a949eac6623fac00e798a601136
iOS framework before signing a8967b73b8df4b0f56eefa6cec91ba5fd370ba52955b1a9d68d394eaad60e11d
pid=14169 waiting id=1 days=-1.0 labels=[] | id=2 days=-1.0 labels=[]
pid=14169 saved id=1 days=2.0 labels=["Containers waiting", "240"] | id=2 days=7.0 labels=["Containers waiting", "630"]
pid=14171 restored id=1 days=2.0 labels=["Containers waiting", "240"] | id=2 days=7.0 labels=["Containers waiting", "630"]
pid=14171 changed id=1 days=3.0 labels=["Containers waiting", "360"] | id=2 days=7.0 labels=["Containers waiting", "630"]
```

**Accessibility gap.** Android UI Automator exposed each total but both
SeekBars had empty text and content descriptions. The fixture lacks an
explicit accessible name. The pinned Android ExactSduiTreeView.java also
reads and discards the projected ariaLabel (line 835). The Swift tree applies
it (line 941). Verify an explicitly labelled control end to end before
choosing the binding. Actual screen-reader use remains untested.

The independent DeepSeek re-review accepted the limited cold-pair diagnostic
after the separate iOS provider, servers and Android packaging were supplied.
It reviewed source, screenshots and receipts. It did not independently run
the phones or observe server shutdown. This leaves M1 integration open.

### Autoradio live layout on Android

**Question.** Can an edit move real controls in a running screen while a
reader is writing? This was a first-party X3RS experiment in the pinned
Android showcase. It used a synthetic player and queue. No Choir account,
canonical Texture store, audio service or content authority was connected.

**Reproduce.** Use the pinned sdui/server/examples/sdui_demo_server.rs
in disposable local storage. Retain its envelope and push transport.
Compile an overview ScreenTemplate with three blocks. The player card
contains “The port at dawn” and a fixed 02:16 / 08:30 readout. The queue
column has one Playing Next heading and two numbered items, The diverted
ships and The cost of waiting. Use the registered NoteScratchpad island
with stable slot scratch and island_status text “Listening note”.
Keep the same screen name, envelope, revision 1 and note identity throughout.

Read radio.json every 20 ms in the test server. Require a permutation of
the three names and compile it before calling PushHub.attach_session on
overview. Reject invalid input without replacing the active session. Serve
on loopback 18804 via adb reverse. Start the demo Activity with the
sdui_base_url extra pointing at that port. Type K26draft, dismiss the
keyboard and leave the input focused. Atomically replace the file:

| Order | Observation |
|---|---|
| player, queue, note | Initial Android screen, PID 21990. |
| player, note, queue | New structure visible by 705 ms. Text and queue order survived. Input lost focus. |
| player, queue, queue | Refocus before this edit. Server refused it. UI Automator still showed the focused draft, both entries and unchanged bounds. |
| player, queue, note | Valid layout returned. Draft and queue survived, focus changed from true to false. Same process. |

The first replacement changed the screen skeleton to 11871560340095888793.
The return produced 9712425814446685807. Local compile and attach took 182
and 190 microseconds. The 705 ms figure is the elapsed time to receive the
first screenshot containing the edit, including adb capture and transfer.
The first screenshot returned at 349 ms still showed the old order. These
samples do not identify the exact paint time. No manual refresh, server
restart, app rebuild or client restart occurred between edits.

**Problem.** Text continuity alone misses interruption. On the return edit,
K26draft moved from y=1266–1506 to 1704–1944 and lost focus. At this pin
sdui/android/ExactSduiTreeView.java reconcileChildren removes and reattaches
children when order changes. That is a candidate cause. Trace detach and
focus events before changing it. A valid test must retain caret, selection,
keyboard and scroll anchor, respect manual focus changes, and avoid playback
commands when replaying a view. The demo hardcodes the three blocks in Rust.
Only their order is editable here. A general authored layout and continuous
playback are separate proofs.

### Android draft and playback

On the physical Moto, focus a note containing K26draft between the player
and Playing Next. Change the second title to Port reopened by slot update,
then append Weather by replacing the skeleton. Both kept focus. Move the
queue above the note and focus was lost. Refocus and append Freight inside
that earlier queue and focus was lost again. The draft survived throughout.
At the pin, ExactSduiTreeView.java reconcileChildren keys by node index and
view key and removes all children on a changed sequence. Renumbering on
insertion is a hypothesis. Detachment on reorder was directly observed.

Two disposable Android showcase builds traced refreshFromBridge with a
single muted local speech MediaPlayer outside the tree. The first (APK
SHA256 ed84e6c1312accf1c7644740c4927b72062550d78cd39b1c3bcf84b5c94cbfbf)
only restored if focus was null. In PID 23453 editor 30047193 detached at
15067 ms and returned at 15079 ms. Overview took focus. At 15582 ms the
editor was still unfocused.

The second (d619ab76fcbb65e89a9d52682dd1c8de9d2899baa95bd46f92ee2529471ceefe)
also accepted a button inside the panel. Restore synchronously only after
a successful render if the previously focused editor detached and returned
as the same attached instance, window focus remains and selection is valid.
In PID 24294 editor 57621506 detached at 10921 ms, returned at 10930 and
regained focus at 10931. Inserting Z at six yielded K26draZft. Tab to Local
Island Clicks and reverse the reorder. The editor stayed unfocused, but the
button lost focus too. Playback advanced from 27639 to 28163 ms with one
start. With the keyboard shown before and after another move, selection
five returned and inserting Q yielded K26drQaZft.

This guard could override deliberate button focus within the same render.
No production fix shipped. IME composition, accessibility focus, background
playback, audible continuity and actual queue control remain untested.

### Queue edit during playback

On the Moto, Queue Lab APK SHA256
`a827ef3e69d6a41337959d4af3975e618b578d956aa84c72c3c5be62eb2ea263`
used the first-party Android showcase and three distinct local speech
assets with player volume zero. A loopback Rust fixture held current and
two next IDs under one mutex. It projected titles into X3RS slots current,
one and two. The activity fetched the current ID and reported natural
completion with the ID. Each successful response selected a packaged
resource by ID. No text on screen dictated playback.

1. UI Automator saw The port at dawn, The diverted ships, Port reopened.
2. During the 22-second intro, POST /radio/reopening swapped the next IDs.
   POST /radio/missing returned 409 and preserved that order. The screen
   put Port reopened first while the intro was still playing.
3. MediaPlayer started the intro once and completed at 22013 ms. Elapsed
   clock 2977303006 to 2977303070 ms separates that callback and the start
   of the 14-second reopening asset. It advanced to 1612 ms. UI Automator
   saw Port reopened as current and The diverted ships next. Diversion
   subsequently started, advanced and completed.

**Problem.** Final completion returned 409 because the fixture required a
successor. The screen retained The diverted ships under Now Playing and
showed End of queue twice because both empty slots used that label.
The server also published selection before the phone confirmed playback.
Test an explicit ended state, zero remaining rows and a failed start before
using this design. The successful prediction covers the first transition.
The edit came from the Mac. No in-page action, background service, audible
gap measurement, Choir transport, release build or iPhone parity proved.

### Phone action and player events

Queue Lab APK SHA256
`1c90cb9f32378f57506226b2a4fbad42f2bc33a1cb664706c309d864f067cc56`
used the same three muted speech assets. A local Rust fixture projected a
first-party X3RS button with action ID `promote`. The Android host registered
that action and forwarded it to the fixture. The fixture accepted it only
during the intro with diversion then reopening queued. It published a new
screen on accepted events. The host sent started after MediaPlayer.start,
failed for a missing resource and finished from the completion callback.

The first fixture crashed when a queue with no rows fell through the layout
match. Adding the explicit empty case allowed both missing and ended screens
to render. UI Automator checked these six ordered observations on the Moto.

| Step | Player panel | Playing Next in order |
| --- | --- | --- |
| Separate missing resource | Playback failed, Unavailable recording | absent |
| Intro | Now playing, The port at dawn | The diverted ships, Port reopened |
| Tap Play reopening next at player position 4314 ms | Now playing, The port at dawn | Port reopened, The diverted ships |
| Second start | Now playing, Port reopened | The diverted ships |
| Third start | Now playing, The diverted ships | absent |
| Final completion | Complete, Playback ended | absent |

The missing run logged zero starts. The normal run logged exactly start port,
tap promote, complete port, start reopening, complete reopening, start
diversion, complete diversion. Each progressed beyond 1500 ms. The final
completion returned 200 and cleared the current ID. This resolves the
previous terminal defect in the diagnostic only. The fixture used unique
IDs and one foreground client. Repeated IDs need occurrence identity.
No delayed event, network loss, decoder fault, background audio, arbitrary
author action, iOS or production release host was verified here.

### Direct iPhone package

Port Live 1.0.1 build 2 at Exact f120c7b3c7 supersedes the packaging
workaround in the earlier pair test. It kept the existing diagnostic app ID
and the two saved snapshots. Start from the Port Live provider and module
described above. Compile the pair renderer with the pinned Apple bridge,
tree, ExactVectors and device static library before running the worker.
Use the same volume for the scratch directory, output and checkout.

```sh
f=PortRenderer.framework/PortRenderer
src="$app/modules/item-entry/ios/Frameworks/iphoneos/$f"
python3 toolchain/mobile_worker.py ios-payload "$app" --version 1.0.1 \
  --build-number 2 --out "$out" --rehearsal
unzip -p "$out/unsigned.ipa" "Payload/Port Live.app/Frameworks/$f" | cmp "$src" -
```

The unsigned executable matched SHA-256
`a8967b73b8df4b0f56eefa6cec91ba5fd370ba52955b1a9d68d394eaad60e11d`.
The unsigned IPA SHA-256 was
`a58a0a920d1c150b7ac178767cdbd2de88fff89f72ccdbc33e0a301477989da8`.
Checked the bundle ID and build number. Embedded the development profile,
signed frameworks then app, passed `codesign --verify --strict --deep`,
installed and launched with devicectl. No executable was replaced.
The phone receipt before installation was PID 14171. After installation
PID 14198 reported restored days 2 and 7 with labels 240 and 630, then
changed days 3 and 7 with labels 360 and 630. The first slider event was
programmatic. These checks compared labels and process IDs, not pixels.

The rehearsal used existing compiled dependencies and disposable sources.
It proves packaging and upgrade restore. It does not reproduce a clean
checkout build, a fresh install without snapshots or an App Store archive.
The provider attempts a refresh independently of restoration. No network
isolation claim follows. One item-entry still contains a native stack of
two charts. Compare two distinct Exact view instances with Android next.

### Shared two-view contract

The Moto and Port Live build 3 used byte-identical app and module contracts.
The app SHA-256 was
`e48911fbcae89d3c71f029bb3758834e6056bcdceb585396f3dd97028255aae8`.

```text
use item-entry from "local/item-entry"
component PortLab:
  state label = "Port closure"
  action enterCode(value: string):
    label = value
  view:
    column padding=20 gap=12:
      h1 label
      item-entry(prompt="Original", entered=enterCode, width="100%", height=287)
      item-entry(prompt="Correction", entered=enterCode, width="100%", height=287)
```

The module declares a string prompt and an entered event with a string
value. Each provider resolves the prompt to one saved fixture. The iPhone
build removed the native two-chart stack, network grant and refresh button.
Each renderer read one snapshot into its own bridge. Build as in the direct
package test with build number 3. Unsigned IPA SHA-256
`fb9fbcde849001298900cca6683bc9234b7f76c067a026933c87cd5431f719aa`.
After strict verification, PIDs 14203 and 14207 each reported two trees
attached to a window at (20,123,390,287) and (20,422,390,287) points.
Both runs restored 240 and 630. A programmatic slider event moved the first
from two days to three for 360 and left the other at seven for 630.
The UISlider labels remained Original days and Correction days.

The prior Moto UI Automator dump showed two unnamed SeekBars. Set each
contentDescription after mounting, build Android release profile direct
and install over the fixture. Test-key APK SHA-256
`a698ab5af7d3894e57557a63421ff0e9ba19ee11d270bcd77f169cfb92dd7209`.
PID 30189 restored 240 and 630. A tap left both unchanged. Dragging the
first slider from (145,550) to (183,550) produced 360 and 630. Without
pressing Save, force-stop and relaunch restored 240 and 630 in PID 30645.
UI Automator reported Original days and Correction days in all three dumps.

The control names came from native providers. Neither VoiceOver nor TalkBack
was exercised. The phone snapshots predated these builds. This proves
independent restore and transient input in a shared layout. It leaves fresh
download, saving edits, replacing controls and correcting bad revisions in
this same build open. Do not use display text as identity in Autoradio.

### Two-view clipping found in review

Independent DeepSeek review passed the limited two-view observation and
flagged a missed layout failure. Re-reading the original Moto hierarchy
confirmed the lower frame ended at the navigation boundary y=2238. It was
889 pixels tall against 969 for the first. The chart was 492 pixels tall
against 552. Neither total nor the presence of a control proves reachability.
The fixed-height column had no scroll host. Check viewport geometry and
pixels after scrolling. The iOS label receipts establish assigned properties
only. Screen reader exposure and the full M1 lifecycle remain open.

The original Moto build failed the same upward swipe from (536,1970)
to (536,800) over 550 ms. Wrapping the unchanged column in
`scroll width="100%" height="100%" overflow="scroll":` moved the lower
chart from (68,1746)–(993,2238) to (68,1599)–(993,2151). The full 552
pixels matched the upper chart. The screenshot showed the lower edge above
navigation. UI Automator retained both slider names and totals 240 and 630.
The native modules compared identical. Direct release APK SHA-256
`f5b0f84ad5f0043356e1c2690a8e06c0e8333c9dfd4c6b883d570c7c4e75ef75`.
This follow-up changed the Moto fixture only. Verify scrolling on iPhone,
large type and keyboard-open layouts separately.

### Fresh Moto revision cycle

The new Port Cycle package had no installed predecessor. APK SHA-256
`70acea9d37976f8084fc1baa9398b0f565fd00e2fc744d440d57ae0e059063e0`.
One direct release build, test signed. The two providers use separate
article and comparison keys. Refresh stages a new tree with the current
days. Only a successful mount and slider check replace the old tree. Save
the accepted frame and days together. No formula runs in Kotlin.

| Observation | Article | Comparison |
| --- | ---: | ---: |
| Fresh source frames A and B | 360 | 270 |
| Remove both adb reverse routes, drag to seven days, refresh fails | 840 | 270 |
| Reconnect and request B | 630 | 270 |
| Serve only the first 36 bytes of B, mount returns −4 | 630 | 270 |
| Background and return to PID 887 | 630 | 270 |
| Remove routes, stop and relaunch as PID 1786 | 630 | 270 |
| Drag to eight days disconnected | 720 | 270 |

The names survived all seven captures. Screenshots after refusal and the
last drag showed the charts. Device logs recorded a 220-byte article at
seven days on reopen. This tests loss of the fixture connection only.
The disconnected edit at eight days was not saved. Staging a fresh bridge
does not establish cross-revision quarantine or authorization.

**Unexpected duplicate reads.** The aggregate checker failed its exact
request count. Two initial 196-byte A and two initial 220-byte comparison
requests reached the fixture. There was only one initial mount log per
key. The explicit B and damaged refresh each arrived once. The provider
starts work in its constructor and suppresses late delivery after destroy.
Instance churn is a hypothesis. Trace create, attach, destroy and delivery
before changing request ownership. The claim below concerns visible state
and recovery, not request count.

A second clean installation added instance tracing under another package
ID. APK SHA-256
`4b245939b740394c9692c6811d96bbb0842c2a502d52614ff814649b2c83d5e0`.
PID 2654 showed one creation, fetch, attach, delivery and mount per key.
There was no pre-mount destroy. The repeated seven-state sequence matched
the table, including PID 3945 after stop. The first verifier invocation
filtered on the previous package and found no controls. Correcting only
the package name and replaying the saved XML passed all seven checks,
distinct PIDs, nonzero refusal, restored B at seven days and exactly four
source connections. The reads were article A, comparison B, article B
and truncated article B. Initial order is immaterial.

The extra reads remain unexplained. The source recorded connections and
frame bytes, not caller identity. The trace does not justify changing the
upstream host or assuming two instances on every launch. The first run's
count check remains failed. Both runs used loopback with adb reverse and
test-key packages. They do not demonstrate public transport, VoiceOver,
TalkBack, autosave or the iPhone lifecycle.

### iPhone revision cycle

Port Live 1.0.1 build 4 used the same scrolling app.contract as the Moto,
with a local-network declaration and an app-owned iOS module. The direct
release worker packaged the renderer before development signing. The
unsigned IPA SHA-256 was
`389fe72c657d37ee0d9ce9c223f49d146b161207b37a430d0822d66a5fa2d252`.
The packaged framework matched the input byte for byte, SHA-256
`17f455464f0697c92eb1bfd4fe343ba5c07ce7a10de90dfc96dbb5db28cc1982`.

Both keys started empty in a new storage namespace on an existing install.
Process 14403 loaded A (196 bytes) at 360 and comparison B (220 bytes) at
270. A programmatic slider event moved A to seven days and 840. Closing
the HTTP connection produced URL error -1005 and retained 840. The server
saw three drops for one requested refresh. The reason for the repeated
requests is unresolved. Count transport attempts separately from user
actions. This does not explain the earlier Moto reads.

B arrived at seven days and 630. Its first 36 bytes alone failed staging.
With the server stopped, process 14409 restored 630 and 270. The first
390 × 287 point view yielded byte-identical PNGs after rejection and on
cold restore. Another control event moved it to eight days and 720 while
the comparison stayed at 270. The receipt checker passed all label states
and distinct PIDs. Captures show the sliders and plotted areas within each
module. They do not establish visibility of the full page or chart accuracy.

This tests a fresh bridge per candidate and protected atomic snapshot
writes on acceptance. The final drag was transient. Finger input, iOS
background transitions, shared accessibility, account isolation, concurrent
revision order and distribution signing remain separate checks. The
device scripts and receipts were temporary diagnostic artifacts.

### Chromium revision cycle

The pinned Web mount rendered both SVG plots at 360/270. Four Right presses
on the first slider gave 840. A refused connection left 840. B gave 630,
then the 36-byte prefix threw Truncated and left 630. With all three binary
files removed from the HTTP directory, reload showed 630/270. Screenshots
immediately before and after reload were byte-identical. Right on the first
control yielded 720/270. The server saw four binary GETs total, A, B, B
and truncated B. The shell remained available. This was a browser reload,
not offline app launch. The wrapper owns staging and localStorage. This
does not prove app.contract integration, private storage or revision order.

**Open presentation problem.** The first plot showed 063017 after reload.
The chart emits four adjacent spans for 0, 630, 1 and 7. The bare mount
gave them no separation. Both sliders were unnamed in the accessibility
snapshot. Check the packaged shell and author-provided names before
assigning blame to the renderer. Require axis meaning and distinguishable
controls in both the visual and accessibility checks.

To repeat, put the following index.html in an empty directory with the
published original.bin and corrected.bin above. Copy surface-host.mjs,
host-core.mjs and cell-graph.mjs from the pin's web/sdui/src and chart.mjs
from web/src/sdui. Save the first 36 bytes of corrected.bin as bad.bin.
Serve this directory on loopback in a fresh Chromium profile. After the
four keypresses await loadFrame("article", url) for an unused loopback
port, then corrected.bin and bad.bin in turn. Remove the three served
copies, reload, and press Right on the first slider again.

```html
<!doctype html><style>body{max-width:420px;margin:auto;font:18px system-ui}section{margin:15px}</style>
<script type=importmap>{"imports":{"exact-sdui/host-core":"./host-core.mjs","exact-sdui/cell-graph":"./cell-graph.mjs","exact-sdui/chart":"./chart.mjs"}}</script>
<output></output><section id="article"></section><section id="comparison"></section>
<script type=module>
import {mountWidgetSurface} from './surface-host.mjs'
window.loadFrame=async(key,file)=>{
 const root=document.getElementById(key), saved=JSON.parse(localStorage.getItem(key)), el=document.createElement('div')
 try{
 let bytes
 const {graph}=await mountWidgetSurface(el,file,{arenaId:key==='article'?100:200,fetch:async url=>{
 if(!file)return new Response(new Uint8Array(saved.bytes))
 const r=await fetch(url,{cache:'no-store'})
 if(!r.ok)throw Error('http '+r.status)
 bytes=Array.from(new Uint8Array(await r.arrayBuffer()))
 return new Response(new Uint8Array(bytes))
 }})
 const input=el.querySelector('input')
 input.value=root.querySelector('input')?.value??saved?.days??3
 input.dispatchEvent(new Event('input'))
 if(bytes)localStorage.setItem(key,JSON.stringify({bytes,days:input.value}))
 root.replaceChildren(el)
 root.graph=graph
 return 'mounted'
 }catch(e){return String(e)}
}
for(const [key,file] of [['article','original.bin'],['comparison','corrected.bin']])document.querySelector('output').textContent+=await loadFrame(key,localStorage.getItem(key)?null:file)+' '
</script>
```

### Slider name control

The missing Web names above came from the fixture. In original.jsonl add
`"label":"Original days"` to duration before min. Compile and select the
penultimate frame as in published.rs. The frame grew from 196 to 215 bytes,
with zero degradation and both the name and the KPI text present. Substituting
ariaLabel or aria-label separately failed compilation. This falsifies the
prediction that none of the three names would survive authoring.

Serve the 215-byte frame as original.bin in the Chromium reproduction on a
fresh origin. The accessibility snapshot exposed slider "Original days" at
3 and the unmodified comparison slider at 3 without a name. The DOM wrapped
the first range input and span in one label. No DOM repair was needed.

**Mobile gap at f120c7b3c7, source inspection only.** jsonl.rs emits sink 1
for label. scene_project.rs maps sink 1 to label and sink 4 to aria_label.
The UISlider update in ExactSduiTreeView.swift around line 850 does not
apply label. The generic assignment at line 940 reads ariaLabel. The
SeekBar update in ExactSduiTreeView.java does not assign label as its
content description and the decoder discards ariaLabel at line 835.
Earlier native probes set names after mounting. Test the labelled frame
without those assignments on physical devices before choosing a binding.
Prefer a shared author label with a renderer fallback on the actual control.
Keep an explicit accessibility name when provided. Check updates and removal
on reused controls, including focus and spoken values.

### Native slider pair

Both physical phones received the same two embedded frames, labelled A
(SHA-256 `08f88f22bdd622d9fd95d9bf92f6e1278b734d314a0384fb7fc303b4ad7afaa5`)
and unlabelled B. Use the Chromium control above and the scrolling two-view
layout, remove both post-mount label assignments, load A under article and
B under comparison and inspect each control at three days. This isolates
rendering from transport and snapshot restore.

| Physical run | Mount evidence | Name evidence |
|---|---|---|
| Port Live build 5, PID 14455, development signed | 215 and 220 bytes, both 390 × 287 point views in window, KPIs 360 and 270 | Both attached UISliders returned nil for accessibilityLabel and accessibilityValue. |
| Moto local test-key release, PID 7757 | Both mount codes zero, 215 and 220 bytes, KPIs 360 and 270 | UI Automator found two SeekBars with empty text and content-desc. Separate Original and Correction buttons do not name the sliders. |

Unsigned iOS payload SHA-256
`623bb3c02987f6bdf248ba47fb32cbb8cb88cdfa537971b1decf44575a8283d2`.
Installed APK SHA-256
`4e302ad5d1254c55bcbd2224e81881b8b9096e17c35e9558d2b4731d57947776`.
The Android rehearsal worker produced a bundle input. The APK came from
android/hybrid/build.sh with --profile release --core --steps.

**Decision.** Keep one authored label. In the renderer's slider update,
use the explicit accessibility name if available, otherwise the visible
label. Android must retain the explicit field during decode. Clear stale
names when both fields disappear. Verify A → renamed A → unnamed B on
the same control, including a range change with focus held. Avoid walking
the view hierarchy to relabel controls by position. No upstream edits
were made. Platform defaults may still speak values. VoiceOver and
TalkBack traversal, actual speech and focus remain unverified.

### Native slider reuse

An isolated change to the two renderer files at f120c7b3c7 passed on
both phones. The pin and shipping clients are unchanged. Use the native
pair above as the negative control. Keep the original slider reference.
Compile the same duration node with Original days, Revised days, then
omit label (215, 214, 196 bytes). Revised frame SHA-256
`2619016887083400608d60cf82717956e863fa67c934c491f876179752b3824f`.

For each replacement mount the compiled bytes in a fresh sandbox bridge,
copy the full projected scene for arena 2 at revision zero and render that
binary scene into the original tree. Compare references with identity,
inspect the control's name and window attachment after every render, and
sample again after removal. Leave the comparison tree alone.

| Run | First control, same object and attached at every sample | Comparison |
|---|---|---|
| Port Live build 6, iPhone PID 14487 | Original days → Revised days → nil → nil, 360 throughout | Same unnamed slider, 270 at start and finish |
| Moto PID 8729 | Original days → Revised days → null → null, final UI Automator dump confirmed empty name and 360 | Same unnamed slider, final dump 270 |

Unsigned iOS IPA SHA-256
`50b15dd264b25ec515c3f7d067fd18eeeeabd3394225d6cbcb4a04c188d05225`.
Local Android APK SHA-256
`fc9900d753f213ad1ad1b53e387232e9203162588aab6a07b4721f9e42720fa1`.

This isolates full-scene presentation. A fresh source bridge does not
transfer event ownership. Do not use this procedure to replace a live
interactive session. Delta updates, explicit accessibility override,
focus continuity, range changes and spoken output were not exercised.
The Swift generic accessibility override still runs after slider update.
The following diagnostic diff applies only to disposable source copies.

```diff
--- a/sdui/apple/ExactSduiTreeView.swift
+++ b/sdui/apple/ExactSduiTreeView.swift
@@ -849,4 +849,5 @@
     case "slider":
       if let slider = view as? UISlider {
+        slider.accessibilityLabel = node.label?.isEmpty == false ? node.label : nil
         let minV = Float(node.min ?? 0)
         let maxV = Float(node.max ?? 100)
--- a/sdui/android/ExactSduiTreeView.java
+++ b/sdui/android/ExactSduiTreeView.java
@@ -118,5 +118,5 @@
         int style;
         String text;
-        String label;
+        String label, ariaLabel;
         String value;
         boolean hasNumberValue;
@@ -610,4 +610,6 @@
             if (!(v instanceof SeekBar)) return;
             SeekBar sb = (SeekBar) v;
+            String name = android.text.TextUtils.isEmpty(node.ariaLabel) ? node.label : node.ariaLabel;
+            sb.setContentDescription(android.text.TextUtils.isEmpty(name) ? null : name);
             final double minV = node.hasRange ? node.min : 0.0;
             final double maxV = node.hasRange ? node.max : 100.0;
@@ -833,5 +835,6 @@
             }
             if ((flags & (1 << 6)) != 0) {
-                if (readStr(bb) == null) return null; // ariaLabel
+                n.ariaLabel = readStr(bb);
+                if (n.ariaLabel == null) return null;
             }
             if ((flags & (1 << 7)) != 0) {
```

### Same-bridge event ownership

Use the isolated label diff above. Compile corrected.jsonl with Revised
days on duration. The 238-byte frame SHA-256 was
`3d6ec4e6d00d0c9a3c7d41ee312ecaab04e89602f4e12e4e3b31e7661b353296`.
Start on labelled A with an independent three-day B comparison.
Keep the first slider reference. Drive it to seven, read its current
days, mount labelled B on the **original** bridge with unchanged arena
and message ID and the new content hash. Write saved days to cell zero,
request a full projection at revision zero and render it on the original
tree. Drive the saved slider reference to eight. An obsolete handler
would give 960. Inspect the displayed KPI, name, attachment and identity.

| Physical fixture | Before | Replacement | Next input | Focus |
|---|---|---|---|---|
| Port Live build 7, PID 14503, UIControl valueChanged | Original days 840 | Revised days 630 | Revised days 720 | becomeFirstResponder returned false before replacement. No continuity inference. |
| Moto PID 10561, SeekBar ACTION_SET_PROGRESS | Original days 840 | Revised days 630 | Revised days 720 | hasFocus true at all four samples including final. |

Both original controls remained attached with identical object references
at each sample. The comparison stayed at 270. UI Automator confirmed
Revised days at 720 and an adb swipe then gave 1710 with comparison 270.
Sampled input focus cannot establish uninterrupted or screen-reader focus.

Unsigned iOS payload SHA-256
`93e0524621a23701b45cd611457d0767e7b6067edba1b0db36b9030889bb91d1`.
Local Android APK SHA-256
`ff95874489003037cbe2daa83ae731118e7425724ceba027613359a6f145d6b5`.

The frames were embedded to isolate event routing. Both had identical
cell order. This says nothing about changing cell schemas. The earlier
rejection experiment staged a fresh bridge. Before combining the paths,
check what a refused in-place mount leaves in the live bridge. A retained
picture alone cannot prove that the next input still reaches B.

### Live refusal and cell migration

**Correction to the phone recipe above.** Replaying seven into cell zero
was redundant there and can silently corrupt a different input when fields
move. Preserve the live host, arena and logical message across revisions.
Let Exact migrate matching names and scalar kinds. Resolve the next event
from the new binding. Use a new message for a different logical widget.
Cold restore on a new host still needs separately saved reader state.

The pinned Rust FFI ran locally without a phone. Arena 2 went from A at
840 to labelled B at 630 before any replay. The 36-byte prefix of B with
its own hash returned -4 and left the full JSON projection equal, including
revision. Eight days yielded 720. The same prefix returned -6 (quarantined)
on retry. Nine days yielded 810. Returning to A and entering ten gave 1200.
Arena 3 remained identical at 270. A repeat with no replay passed all
assertions. This covers truncated input on a populated host, not every
failure mode or persistence across restart.

In a second run, inserting Other before days moved days to index one.
Seven days survived with Other at 11. The old replay changed Other to
7 while the chart still showed 630. Writing eight at the new binding
yielded 720. Switching message ID reset both fields to their defaults
(three and 11). See remount_preserving in sdui/host/src/runtime.rs and
migrate_from in sdui/wire/src/cells.rs. These observations do not prove
that native event handlers update their captured cell index on reuse.

To repeat in the scratch crate above, generate label.bin from original.jsonl
with duration label Original days and event-label.bin from corrected.jsonl
with duration label Revised days. Select the penultimate frame for each.
Use the preceding recorded hashes. Save the two blocks under src/bin as
refusal.rs and shift.rs, then run cargo run --offline --bin refusal and
cargo run --offline --bin shift. The keys below are the first eight bytes
of each fixture SHA-256, big-endian. The shift.bin digest must be
`6d9855d6a28c24a5515e5cadfc396b86056d46e4d50d65a7616ac5805bab1ae0`.

```rust
use exact_sdui_host::ffi::*;
fn main() { unsafe {
 let h=exact_sdui_host_create(1,0,600.);
 assert!(!h.is_null());
 let mount=|id:u32,key:u64,data:&[u8]|exact_sdui_mount_x3wd_widget(h,id,id.into(),key,data.as_ptr(),data.len(),b"Unavailable".as_ptr(),11);
 let set=|d|exact_sdui_widget_set_number_cell(h,2,0,d);
 let scene=|id|{
  let mut out=vec![0u8;131072];let mut len=0;
  assert_eq!(exact_sdui_copy_arena_projected_scene_json(h,id,out.as_mut_ptr(),out.len(),&mut len),0);
  serde_json::from_slice::<serde_json::Value>(&out[..len]).unwrap()
 };
 let a=std::fs::read("label.bin").unwrap();
 let b=std::fs::read("event-label.bin").unwrap();
 let c=std::fs::read("corrected.bin").unwrap();
 let bad=||mount(2,0xda874d677510c80d,&b[..36]);
 assert_eq!(mount(3,0x7f81d904041b5cca,&c),0);
 let sibling=scene(3);
 assert_eq!(mount(2,0x08f88f22bdd622d9,&a),0);
 assert_eq!(set(7.),0);
 let check=|id,name:&str,value:&str|{
  let s=scene(id);
  assert_eq!(s["nodes"][0]["label"],name);
  assert_eq!(s["nodes"][1]["value"],value);
 };
 check(2,"Original days","840");
 assert_eq!(mount(2,0x3d6ec4e6d00d0c9a,&b),0);
 check(2,"Revised days","630");
 let before=scene(2);
 assert_eq!(bad(),-4);
 assert_eq!(before,scene(2));
 assert_eq!(set(8.),0);
 check(2,"Revised days","720");
 assert_eq!(bad(),-6);
 assert_eq!(set(9.),0);
 check(2,"Revised days","810");
 assert_eq!(mount(2,0x08f88f22bdd622d9,&a),0);
 assert_eq!(set(10.),0);
 check(2,"Original days","1200");
 assert_eq!(sibling,scene(3));
 assert_eq!(sibling["nodes"][1]["value"],"270");
 exact_sdui_host_destroy(h);
}}

```

```rust
use exact_sdui_host::ffi::*;
fn main() { unsafe {
 let h=exact_sdui_host_create(1,0,600.);
 assert!(!h.is_null());
 let mount=|id:u32,key:u64,data:&[u8]|exact_sdui_mount_x3wd_widget(h,id,id.into(),key,data.as_ptr(),data.len(),b"Unavailable".as_ptr(),11);
 let set=|d|exact_sdui_widget_set_number_cell(h,2,0,d);
 let scene=|id|{
  let mut out=vec![0u8;131072];let mut len=0;
  assert_eq!(exact_sdui_copy_arena_projected_scene_json(h,id,out.as_mut_ptr(),out.len(),&mut len),0);
  serde_json::from_slice::<serde_json::Value>(&out[..len]).unwrap()
 };
 let a=std::fs::read("label.bin").unwrap();

 let source=std::fs::read_to_string("corrected.jsonl").unwrap();
 let mut lines:Vec<_>=source.lines().collect();
 lines.insert(1,r#"{"op":"cell","id":"other","kind":"number","value":11}"#);
 lines.insert(lines.len()-1,r#"{"op":"node","id":"extra","parent":"root","kind":"kpi","ref":"other","label":"Other"}"#);
 let (frames,n)=exact_sdui_server::JsonlCompiler::compile_document(&(lines.join("\n")+"\n")).unwrap();
 assert_eq!(n,0);
 let b=&frames[frames.len()-2].bytes;
 std::fs::write("shift.bin",b).unwrap();
 let key=0x6d9855d6a28c24a5u64;
 assert_eq!(mount(2,0x08f88f22bdd622d9,&a),0);
 assert_eq!(set(7.),0);
 assert_eq!(mount(2,key,b),0);
 let check=|d:&str,k:&str,v:&str|{
  let s=scene(2);let nodes=&s["nodes"];
  println!("index={} days={} total={} other={}",nodes[0]["boundCell"],nodes[0]["value"],nodes[1]["value"],nodes[3]["value"]);
  assert_eq!(nodes[0]["boundCell"],1);
  assert_eq!(nodes[0]["value"],d);
  assert_eq!(nodes[1]["value"],k);
  assert_eq!(nodes[3]["value"],v);
 };
 check("7","630","11");
 assert_eq!(set(7.),0);
 check("7","630","7");
 assert_eq!(exact_sdui_widget_set_number_cell(h,2,1,8.),0);
 check("8","720","7");
 assert_eq!(exact_sdui_mount_x3wd_widget(h,2,99,key,b.as_ptr(),b.len(),b"Unavailable".as_ptr(),11),0);
 check("3","270","11");
 exact_sdui_host_destroy(h);
}}
```

### Reordered fields on both phones

Keep the labelled A slider reference from the same-bridge experiment.
Replace B with shift.bin from the migration check. Mount on the same
message with no input replay, request the full scene, submit the first
36 bytes of shift.bin with their own hash, drive the original slider to
eight, repeat the refused mount and drive it to nine. Use a separate
comparison at 270. The inputs here are embedded, with the isolated
label change above. The shifted slider intentionally has no label.

| Physical process | A, shifted B, refusal, retry | Other after insertion | Input focus |
|---|---|---|---|
| Port Live 8, PID 14525, UIControl events | 840 → 630 → 720 → 810 | 11 throughout | Initial request declined |
| Moto PID 11555, accessibility progress actions | 840 → 630 → 720 → 810 | 11 throughout | True before, false from remount |
| Moto PID 12243, same actions and append change below | 840 → 630 → 720 → 810 | 11 throughout | True at every sample, one attach and no detach logged for each slider |

All retained the original object and the comparison at 270. Other was
read from the native view hierarchy. It was absent from the Moto UI
Automator dump, so visible fit and accessibility of that row are open.
The final Moto dump did confirm 810 and 270. No screen-reader focus
claim. Unsigned IPA SHA-256
`afcd5ff78dd0eac41e07852552c35f03be66042ab42574a89ee04bf5ca665809`.
Initial and append test APKs respectively
`6fdaccf2978c5b9ad3d3401a46bf063fddb35392e36d128a7683583aee4259a5`
and `5099ec4d617a0fe95e21db060fd07c4a685857289736996c9e9ce480f4a00688`.

**Refusal code.** Both phones and a repeat in the Rust FFI returned -3
then -6. The 36-byte prefix (hash prefix 709028bee2fcc9fb) declares two
cells and ends exactly after Other. The second item charge in
sdui/wire/src/codec.rs requests one with zero bytes remaining.
engine/wire/src/budget.rs caps the item count by remaining bytes, yielding
budget exceeded. The earlier one-cell prefix returned -4. Both refused the
bad update and quarantined its retry. Inspect the actual prefix before
diagnosing a device discrepancy.

**Focus problem and diagnostic diff.** The Android child reconciliation
path removes every child when the key list changes. For a pure append,
keep the prefix only if every key and actual child reference matches.
The comparison run also added attach logging. No additional focus request
was issued. Reordering, deletion, scrolling and accessibility focus still
need tests. This isolated change is relative to the label experiment.
It is absent from the pin and the shipping app.

```diff
--- a/sdui/android/ExactSduiTreeView.java
+++ b/sdui/android/ExactSduiTreeView.java
@@ -411,7 +411,15 @@
         if (prev != null && Arrays.equals(prev, nextKeys)) return;
         childOrderByParent.put(parentKey, nextKeys);
-        container.removeAllViews();
+        int keep = 0;
+        if (prev != null && n > prev.length && container.getChildCount() == prev.length) {
+            while (keep < prev.length && prev[keep].equals(nextKeys[keep])
+                    && container.getChildAt(keep) == viewsByNode.get(children.get(keep).nodeIdx)) {
+                keep++;
+            }
+            if (keep != prev.length) keep = 0;
+        }
+        if (keep == 0) container.removeAllViews();
         int marginPx = dp(6);
-        for (int i = 0; i < n; i++) {
+        for (int i = keep; i < n; i++) {
             View child = viewsByNode.get(children.get(i).nodeIdx);
             if (child == null) continue;
```

### Two-view sizing

With the fixed 287 height the appended Other row was absent from the
Moto hierarchy. Omit height, keep min-height 1 and report intrinsicSize
at assigned width after mount and revision. Both providers on Android
reported 945 × 417 physical pixels before density conversion. The article
grew to 945 × 531 and Other 11 appeared at y=777–851. The comparison
reported 270 internally but its button occupied y=911–914 and its control
and result were absent from UI Automator. The article ended at 810.
APK SHA-256 fec3b457ed8b5fbb588a38f7ffd08b5f2188c4df599df4d7d05798b5f0482e4f.

The comparison was already three pixels high before the revision. Trace
both reports with scene revision, node and generation at delivery. Check
whether the first invalidates the second before changing the measurement
algorithm. Equal measurements alone do not establish deduplication.

On the physical iPhone, Port Live build 9 allocated both views 390 × 336
points. At y=123 the article grew to 404 high. Other 11 occupied local
y=369–396. The comparison moved from y=471 to 539 at unchanged height,
preserving the 12-point gap. Final values were 810 and 270. Native bounds
pass. The original slider's name changed from Original days to nil and the
comparison had no name at either observation. This run used programmatic
input and does not prove VoiceOver traversal or chart pixels.
Unsigned IPA SHA-256 e6195d0976fcc8ebd804e9b83436d270b3e973fc39d3308e33aade625006797a.
The packaged renderer matched the supplied framework binary byte for byte.

### Android measurement delivery

The first two calls to NativeMeasurement.report used revision 1,
generation 1 and 280 × 123.55556 dp. Node 4 returned true, node 5 false.
Only node 4 reported again on revision 2 and grew. Node 5 stayed at three
pixels. Traced APK 24c2e14f68f514cfa18018d284c42580cd5ed0ce05f7f8301231b050529dfd29.
ExactNativeViewHost remembers each size before the result. ExactActivity
drains after each acceptance. The engine can drop in-flight or stale reports,
both encoded as false. Test one drain per group without bypassing validation.

### Grouped Android measurements

On the same Moto, change only the drain boundary in the traced host.
Keep each original target and every engine check. Log the Boolean returned
by NativeMeasurement.report in NativePlacement.kt alongside revision, node,
generation and size. Fail if either initial report is declined, the later
growth fails or any expected result is missing, overlapping or collapsed
in UI Automator. The previous APK failed this check.

APK 71edcb5aa81994d3c22330898bd8adf41b009471f6ed893131cb3ca68938b991,
processes 13913 and 14043, both passed. Revision 1 accepted nodes 4 and 5,
revision 2 accepted node 4. Final heights were 531 and 417 px. The 810,
Other 11 and 270 rows occupied y=623–697, 777–851 and 1194–1268.
Both sliders were present but unnamed. This fixture tests text and inputs,
not chart pixels. The package is a disposable lab build.

This isolates a delivery problem. Grouping also changes scheduling and
cannot distinguish the engine's two refusal paths. Before adoption test
separate-turn reports while a scene is in flight, teardown and node reuse.
Re-measure only a still-bound view after settlement. Never promote an old
report to a newer revision by replacing its target. Seek upstream support.

```diff
--- a/android/hybrid/app/src/main/java/exact/android/ExactActivity.kt
+++ b/android/hybrid/app/src/main/java/exact/android/ExactActivity.kt
@@ -416,5 +416,22 @@
             )
+            val pendingSizes = mutableListOf<(Long) -> Boolean>()
+            val sizeQueue = android.os.Handler(android.os.Looper.getMainLooper())
             nativeViewHost?.observeNativeUpdates(
                 retry = { targets -> owner.post { localCalls?.refreshTargets(targets) } },
-                measure = { report -> owner.post { if (report(sessionHandle)) drainOwner() } },
+                measure = { report ->
+                    check(android.os.Looper.myLooper() == android.os.Looper.getMainLooper())
+                    pendingSizes.add(report)
+                    if (pendingSizes.size == 1) sizeQueue.post {
+                        val group = pendingSizes.toList()
+                        pendingSizes.clear()
+                        owner.post {
+                            val h = sessionHandle
+                            if (h != 0L) {
+                                var changed = false
+                                for (apply in group) if (apply(h)) changed = true
+                                if (changed) drainOwner()
+                            }
+                        }
+                    }
+                },
             )
```

### Measurement after settlement

On the Moto, use the two-view diagnostic above. When the initial pair
arrives, submit only the article, then call drainOwnerAndNotifyUi. On
settlement submit the captured comparison request unchanged on the owner
thread. After refusal ask the attached comparison to measure again on the
UI thread. For this probe a view tag locates the callback. Check that the
tree is active, attached and open. Clear the fixture's lastPair and omit
the host size equality check. Before submitting that new report send a
control with generation incremented by one. Keep all engine checks.

| Request | Revision / node / generation | Accepted |
| --- | --- | --- |
| Article | 1 / 4 / 1 | yes |
| Held comparison | 1 / 5 / 1 | no |
| Synthetic wrong generation | 2 / 5 / 2 | no |
| Measured comparison | 2 / 5 / 1 | yes |
| Article growth | 3 / 4 / 1 | yes |

APK SHA-256 85bdf00d4419dde59ed462f17ea62b6c3bd17b553c05e691d455182f78c40c69.
Processes 15337 and 15548 both returned this sequence. The held and
fresh sizes were identical at 945 × 417 px. UI Automator showed 810,
Other 11 and 270 in order at the same bounds as the grouped run. Both
sliders still lacked names. The grouped run failed this trace check as
expected because it never exercised refusal.

Track a pending measurement separately from an accepted one. On refusal
check session, binding lifetime and current tree before remeasuring at
current width. Discard work for a removed binding. The tag lookup and
disabled deduplication are lab controls. Actual removal, replacement,
bounded recovery from permanent refusal and changes during flight are
still open. This forced stale case does not identify the original refusal
as stale versus in flight.

### Actual comparison replacement

Moto process 16135, release-profile diagnostic APK SHA-256
ed1aa1fca3aa64e7224a14c06d8654f2eb5e74ab1977885341b225116e54a228.
Start with the grouped experiment. Hold the second initial report. In the
shared contract render the comparison while the heading is Port closure.
After 600 ms emit entered with Revised port, which changes the heading and
selects the other branch with keyName replacement and prompt Updated.
When the next size arrives, submit the captured report unchanged before
the fresh one. Keep engine validation intact.

The lifecycle trace destroyed comparison instance 212090141 before creating
replacement 97601217. JNI refused revision 1 node 5, accepted revision 3
node 6 and then accepted article growth on revision 4 node 4. All three
generations were 1. This tests different node IDs, leaving same-ID reuse
open. Final boxes measured 945 × 531 and 945 × 417 pixels.

For each fixture slider a native AccessibilityDelegate called super then
set the accessibility node description to the prompt followed by “days”.
UI Automator exposed Original days and Updated days even though the View
contentDescription property remained null. The lower slider occupied
[68,1093] to [993,1154]. An adb swipe from x=160 to 420 at its midpoint
over 450 ms changed 270 to 1080. Both names, 810 and Other 11 remained.
The earlier grouped trace failed the replacement checker as expected.

This is a native diagnostic using embedded frames. It proves neither
shared-label propagation nor TalkBack speech. The swipe began after
replacement. Cancellation of an active gesture and focus transfer in the
[working spec](../design/autoradio-1.md#when-a-live-page-changes) remain
untested. Include these in the integrated mobile journey.

### Offline edits across two restarts

Fresh Moto install, release profile, package news.choir.k26edit,
APK SHA-256 ae9459d3fc99e76b04481463576414fc75fcca0ebc14e397f0d78d996b4b364e.
Use the earlier scrolling two-chart contract with fixed 287 dp views.
Add the diagnostic accessibility delegate and post a save after touch-up.
Check the instance is open and still hosts that tree and slider. Write the
accepted frame and current days together through AtomicFile. The app uses
a separate staging bridge per candidate and assumes the known days slot.
It does not include the experimental sizing patch.

| Moto observation | Article | Comparison |
| --- | ---: | ---: |
| Process 17471, initial A and B | 360 | 270 |
| Remove both reverse routes, drag to seven, Refresh offline | 840 | 270 |
| Reconnect, accept B, then reject 36 bytes with code -4 | 630 | 270 |
| Stop server, drag to eight, Home and resume same process | 720 | 270 |
| Force-stop and launch process 18084, cached | 720 | 270 |
| Drag to nine without Refresh | 810 | 270 |
| Force-stop and launch process 18237, cached | 810 | 270 |

All nine hierarchy captures had Original days and Correction days.
The server logged exactly A, comparison, B and truncated B, once each.
The comparison chart crop was byte-identical throughout. The article
crop at x=68..1012, y=710..1299 changed with each new day count and
matched across each restart. Scrolling up 147 px exposed the bottom
of the second chart above system navigation.

**Scale ambiguity.** At seven days the article crop had the same RGB
SHA-256 prefix b379fc7e43e0 at 840 and 630. Both series are proportional
to day number, with different rates. Independent scaling could explain
this. The unlabeled chart cannot establish numeric series correctness.
Check projected series and expose units and scale in the reader.

This replaces the earlier unsaved-drag result for touch release in this
fixture only. Test accessibility and keyboard edits, cancellation and
termination during a write before adopting a persistence design. A posted
callback can be lost. Production should persist committed reader intent
off the UI thread, tied to the correct account, branch and field.

### iPhone offline edits and missing totals

Port Live build 10, new snapshot namespace in an existing diagnostic
installation. The packaged framework matched its supplied renderer.
Unsigned IPA SHA-256 5d045503a1c35c9cb13042a3fdd45fb8f374506f7c680811c87bfbfeea7022d0.
After accepting a frame or restoring it, attach a UIAction to valueChanged
and atomically write the frame and days with complete file protection.

Process 14557 began empty, accepted 196 bytes at 360, set seven days
programmatically to 840, retained 840 on URLSession -1005, accepted the
220-byte correction at 630 and refused its 36-byte prefix. The fixture
logged three dropped connections for one disconnect step. The local
eight-day change produced 720. Stop the fixture server before both
subsequent launches. Process 14561 restored 720 then changed to 810.
Process 14562 restored 810. The comparison stayed at 270 in the labels.
The view PNGs were byte-identical across each restart at the same input.
The first edit preceded server shutdown. The second occurred offline.

**Visual failure.** Both final 1170 × 861 subtree captures show a slider
and chart but no readable KPI. Compositing on black and white gave the
same omission. Alpha was empty across rows 126–183. Nonempty UILabel
text and an attached window were insufficient. These are drawHierarchy
captures, not a physical display screenshot. The fixed 287-point height
is below the earlier 336-point measured size. Compare actual label bounds
and pixels in the same network fixture at measured height before assigning
cause. This is a persistence pass only. Touch, VoiceOver, backgrounding
and platform storage interruption remain separate checks.

### Measured network views

Port Live 11, unsigned IPA e51528af03c39c1cf375eefb8a54f9115fe89b1d05e1fe8617d85c0ebdbe01a8.
Same network frames as build 10, new snapshot namespace, min-height 1,
systemLayoutSizeFitting at assigned width. The initial process 14572
gave the article just one point at y=123 through B and rejection.
Its title and value were zero high. The final PNG measured 1170 × 3.
The comparison reached 336 points at y=136 and visibly showed 270.

Processes 14578 and 14579 both allocated 390 × 336 points at y=123
and 471. Title and number heights were 13 and 26. The captures showed
720 then 810 and the comparison showed 270. The original pixel checker
also incorrectly required opaque title ink. Secondary label alpha peaked
at 154, while the total reached 255. Inspect actual pixels as well as
bounds. The overall prediction failed independently on first load.

At this pin apple/native-views/NativeViewHost.swift lines 122–154 cache
only accepted sizes. The diagnostic renderer cached a reported pair
before acknowledgement. The public callback returns void. On a new
tree with the same requested dimensions this can suppress another
measurement. No host verdict was captured. Test reporting each new
tree at its assigned width, retaining host nonce and generation checks.

### Structural assessment of the iPhone first load

Build 12 unsigned IPA eb824469e12bc8350b8288589b38c35d8a5fdcb50263a3caf4e6453e4c74fbc1.
On installation of each tree, and when either module changed allocated
size, ask attached peers in the same window to fit at their current width.
Report a positive size when it differs from the allocation. Keep host
validation. The test callback retains its renderer for capture, so this
run cannot establish teardown safety. Never ship the peer scan or callback.

| Process | Observed bounds and original subtree captures |
| --- | --- |
| 14586 network | At A, B, rejection and final edit the [article](exact3-layout/rtfirst-final-1.png) remained 390 × 1 pt with both label heights zero. The [comparison](exact3-layout/rtfirst-final-2.png) occupied 390 × 336 at y=136. |
| 14591 offline | [720](exact3-layout/rtsecond-cold-1.png) and 270 at y=123 and 471. The edit to 810 retained the layout. |
| 14592 offline | [810](exact3-layout/rtthird-cold-1.png) and 270 in the same positions. |

The first article PNG really is three pixels high. Each offline label
rectangle contained ink and transparent background. The two 336-point
views retained a 12-point gap. These captures cover individual subtrees,
not the entire phone screen. The unchanged visible failure disproves the
sufficiency of re-reporting on tree or allocation change.

**Change the experiment.** Build 10 constrained the content. Builds 11
and 12 could fit the same data on restore, yet failed on network load.
Separate the time at which content becomes available from the transport.
Replay the same buffered frames before attachment, after attachment in
each order, and together. Keep the contract, screen width and frames
fixed. For each binding record the fitted pair, provider callback, mount
nonce, scene revision and generation, native input result, next allocation
and label pixels. Find the first difference before changing scheduling.

At this pin NativeMount.swift queues iOS work on the main queue.
NativeViewHost.swift checks the live owner and generation and only caches
an accepted size. NativeInput.swift returns success for queued input before
the next layout is observed. A one-point view alone identifies none of
these boundaries. A wrong fit calls for a measurement fix. A dropped input
requires tracing settlement. Accepted input with no allocation requires
following scene projection. Preserve stale-target refusal in every case.
Do not add a delay, hard-code 336 or accept a restart as recovery.

### Buffered arrival order

Port Live 13, unsigned IPA 81ad32fe4ad1f233e0ef021fecf7d2b0feef789e8ea4db174ed4358798850c05.
Embed the original and corrected X3WD frames as data. Keep the same two
module views and min-height 1. Record window attachment before mount,
fit at assigned width, and capture each subtree 1.8 seconds after mount.
A scratch copy of NativeViewHost.swift compiled into the diagnostic
logged submit and nativeInput return. Both nodes reported 336 points,
nonce and generation 1, and returned true on all seven launches.

| Process | Install relative to bind | Return order | Article / comparison height in points |
| --- | --- | --- | --- |
| 14602 | Synchronous, neither attached | 5, 4 | 336 / 336 |
| 14606 | Article 0.5 s, comparison 1.5 s | 4, 5 | 336 / 336 |
| 14607 | Comparison 0.5 s, article 1.5 s | 5, 4 | 336 / 336 |
| 14605, 14610, 14611 | Both 0.5 s after respective binds | 4, 5 | 336 / 1 |
| 14608 | Both 0.5 s after respective binds | 5, 4 | 1 / 336 |

The delayed installs were attached. Both staggered runs submitted on
revisions 1 then 2. Both joint and synchronous controls submitted twice
on revision 1. The second return in every joint run corresponded to a
three-pixel PNG. All other captures were 1008 pixels high with ink inside
nonzero title and total bounds. The article was 360 and comparison 270.
No network, edit or malformed revision is needed to reproduce the loss.

The return means queued. It does not establish delivery or application.
Inspect the posted turn, delivered target and resulting scene geometry
together. Compare one drain for both valid measurements against the
existing per-input runPosted path. Keep generation checks and stale
refusal. The stagger is a control only. The diagnostic adds file writes
to the host path and cannot establish production frequency.

## Grouped iPhone measurements

Port Live 14, unsigned IPA SHA-256
`184b37ebf19e1b67f76ffe945866f83e656a795a8d58963c365ab6c4517e2cc9`.
Same buffered fixtures as build 13. A scratch Swift host posted intrinsic
sizes immediately and scheduled one pending main-queue drain per session.
It retained the nonce, view, generation and target checks. The verifier
first rejected build 13's three-pixel second capture.

| Physical launch | Drains | Final PNG heights in pixels |
| --- | --- | --- |
| Before attachment | 1 | 1008, 3 |
| Together after attachment, three launches | 1 each | 1008, 3 |
| Together after attachment, fourth launch | 2 | 1008, 3 |
| Staggered in either order | 2 each | 1008, 1008 |

Both posts returned true in every launch. Both staggered controls passed
the title and total ink checks at 360 and 270. Even the previously good
pre-attachment case lost a view. Discard this change. One pending drain
does not guarantee one engine transaction. Capture delivery verdicts next.

The structural issue is that Swift remembers a queued size while the
engine can still decline it. In engine/core-engine/src/submit.rs,
apply_native_size checks the displayed revision and generation before
setting the size. No trace here proves which check ran. Correlate each
target with its delivery verdict and the next scene bounds. A dropped
target calls for remeasurement on a fresh displayed revision. An accepted
one with missing bounds calls for tracing projection. Preserve refusal of
stale targets in either case. Avoid arbitrary delays in the product.

## iPhone engine delivery verdicts

Port Live 15, Exact f120c7b3c7, buffered pair. The regular build used
its own compiler wrapper. For this diagnostic we separately rebuilt the
Apple inputs archive with the pinned Rust 1.100.1 toolchain, traced
apply_native_size in a scratch copy, relinked the original Swift host with
enqueue logging and signed the test app. Pre-sign executable SHA-256
`bb03ec363e975adab62c70c04691120488d7388390c2b4be9311bcc497840110`.
This is an instrumented diagnostic outside the standard release process.

Match each final module capture to its engine record by process and node.
Both Swift calls returned true every time. All generations were 1.

| PID | Node 4 target/scene, result, PNG height | Node 5 target/scene, result, PNG height |
| --- | --- | --- |
| 14650 joint | 1/1 Accepted 1008 | 1/2 Dropped 3 |
| 14652 forward | 1/1 Accepted 1008 | 2/2 Accepted 1008 |
| 14653 reverse | 2/2 Accepted 1008 | 1/1 Accepted 1008 |
| 14654 before attachment | 1/1 Accepted 1008 | 1/1 Accepted 1008 |
| 14655 joint | 1/2 Dropped 3 | 1/1 Accepted 1008 |
| 14656 joint | 1/1 Accepted 1008 | 1/2 Dropped 3 |
| 14657 joint | 1/2 Dropped 3 | 1/1 Accepted 1008 |

The stale target fails the displayed revision requirement in
engine/core-engine/src/submit.rs. Swift NativeViewHost.measure remembers
the posted size on enqueue, which can suppress an identical report even
after a drop. Preserve the engine check. Test a fresh measurement on the
new displayed revision for the same live mount, rejecting replacement,
removal and superseded values. Check for redundant publication loops.
The trace does not establish production frequency or prove recovery.

### Port Live 16, waiting for layout on iPhone

At f120c7b3c7 the provider queued the latest fit per attached view in
one window. After posting a height it waited for layout within half a
point of that height or a width change. Detach released the slot.
The engine revision check stayed intact. The Swift trace counts posts,
not engine acceptance. The evidence of application is the final capture.

Four joint launches (14812, 14835, 14836, 14837), forward (14827),
reverse (14829) and before attachment (14830) passed the same check.
Each had two posts, one per view, and two 1170 × 1008 pixel captures
at y 123 and 471 points. The title and 360/270 label regions had ink.
This checks geometry and nonempty regions, not OCR or accessibility.
The previous four joint launches each lost one allocation.

These are buffered frames in a diagnostic provider. A view that stays
attached at a constrained height could block unrelated work indefinitely.
Test that boundary before adopting the queue. No release host decision.

### Constrained provider replay

A standalone Swift replay used the same FitReports and laidOut closure,
with a synthetic attached box at width 390 and height 200. Request 336,
queue the second view and deliver 20 layouts, draining the main run loop
between them. The second view ran zero times before detach and once
after. With applied height 336 or width changed to 350 it ran once before
detach and never again. This isolates a dependency in the provider logic.
It does not show that UIKit encounters this constraint in the current app.
Do not serialize unrelated widgets behind an exact height match. Look for
a host delivery result tied to mount identity and scene revision.

## Port Live 17 — process each posted size on its native view turn

Physical iPhone, 2026-12-27. Repeat the seven Port Live 15 launches with
its buffered frames, diagnostic Rust verdict trace and original independent
providers. Remove the Port Live 16 layout queue. On the scratch copy of
Exact f120c7b3c7 in apple/native-views/NativeViewHost.swift, inside the
existing queued measure closure, change only the UIKit submission.

```diff
- let accepted = owner.nativeInput(target, .intrinsicsize, value: value, reportError: false)
+ let accepted = owner.postNativeInput(target, .intrinsicsize, value: value, reportError: false)
+ if accepted { owner.runPosted(shown: true, immediately: true) }
```

Keep the nonce, view identity, current generation, target and stale
revision checks. The diagnostic executable SHA-256 before signing was
c184af7cfec8549f36486313f39dd35e4d768e41e782f495b8e25efee76e6849.
The only installed change was to the Port Live test bundle.

| Arrival | Process | Node 4 target/scene | Node 5 target/scene |
| --- | --- | --- | --- |
| Joint | 14883 | 1/1 | 2/2 |
| Article first | 14885 | 1/1 | 2/2 |
| Comparison first | 14886 | 2/2 | 1/1 |
| Before attachment | 14887 | 1/1 | 1/1 |
| Joint | 14888 | 1/1 | 2/2 |
| Joint | 14889 | 2/2 | 1/1 |
| Joint | 14890 | 2/2 | 1/1 |

All 14 engine verdicts were Accepted. Each launch had exactly two size
submissions. The two attached views were 1170 × 1008 pixels at y 123 and
471 points. Both title and KPI regions (360 and 270) had ink. In process
14883 both requests began on scene 1. The first turn advanced the scene
before the second target was obtained. Both joint orders succeeded.
The identical geometry check failed on the Port Live 15 joint control
with a 1170 × 3 second view.

NativeInput.swift returns queue status. ApplierTake.swift runs the posted
work asynchronously by default. Its optional completion reports turn
state, not an individual engine verdict. NativeMount.swift exposes a
void size callback. The public provider cannot infer delivery from it.

This is a diagnostic host edit, not stock support. Immediate work can
reenter scene application, invalidate a mount or add main-thread cost.
Test replacement during delivery, constrained height, repeated changes,
detachment and unrelated inputs before proposing an upstream correction.
Do not infer constrained-device or release parity from this buffered pair.

## Port Live 18 — repeated joint changes on iPhone

Use the Port Live 17 executable with the immediate size turn. Replace
only the test renderer. In each view retain the initial fixture, install
a new tree with the opposite X3WD program and a 44 point native diagnostic
header, then remove the header and restore the first tree. Measure each
tree at the allocated width and include the header when present. Capture
each phase after one second. The delay separates observations, not posts
between siblings. Both modules keep their original identities.

Physical processes 14894, 14907 and 14908 each submitted six measurements.
All 18 engine results were Accepted. All 18 subtree captures matched the
following geometry at 390 points wide and 3× scale. Compare text from
the view hierarchy with nonempty alpha in each expected label rectangle.

| Phase | Article / comparison | Height each | Top positions |
| --- | --- | --- | --- |
| Initial | 360 / 270 | 336 pt | 123 / 471 |
| Revised | 270 / 360 | 380 pt | 123 / 515 |
| Restored | 360 / 270 | 336 pt | 123 / 471 |

Process 14894 delivered nodes 4 and 5 alternately at matching target and
scene revisions 1 through 6, generation 1. The previous static joint
control fails the new six-delivery check with two records. This proves
growth and shrinkage with replacement of an inner tree under stable
outer views. It does not prove a change of outer generation, reentrant
removal, layout under an imposed maximum, network ordering or production
packaging. Test actual Contract removal while a report is pending next.

### Port Live 19 — delayed measurement across Contract replacement

The iPhone rehearsal used the Port Live 17 immediate delivery change
and the buffered Port Live 17 chart provider. The diagnostic intercepted
the outgoing comparison's 199 pt size closure before dispatch. After
250 ms the provider emitted entered, changing the Contract heading and
selecting a different item-entry branch. On the successor's submission
the harness invoked the saved closure with its original weak references
and guards before queuing the successor normally.

In processes 14952, 14958 and 14960 the host trace showed article 4
and outgoing 5 submitting 336 and 199. Article 4 returned accepted.
Replacement 6 submitted 336. The held callback ran without reaching
the post, then 6 returned accepted. All nodes had nonce and generation
1. The checker required distinct processes, the ordered submissions,
release markers, exactly those two successful returns, final in-window
totals 360 and 270, heights 336 at y 123 and 471 and nonblank 1170 by
1008 captures. All three passed. Unsigned executable SHA-256
`2eb3c5cd7c0e0812d994a6ac240dd8bef541b5c315f8c9e99a244a891f15668c`.

This is host trace evidence with synthetic scheduling. It cannot say
which guard stopped the callback. The test did not reuse a node ID,
test an engine rejection, or establish stock release readiness.

### Port Live 20 — returning to the original branch

The prediction of numeric ID reuse was false. On the physical iPhone
the comparison slot went from 5 generation 1 to 6 generation 1 and
back to the original Contract branch as **65537 generation 2** in all
six processes. This observation does not establish a general allocator
rule. The immediate diagnostic host logged the weak view reference
at callback entry. The unsigned binary SHA-256 was
`bb2672662931d9863d7adef1ffdb248581eb8eda04dc5e714934d8e34deca58b`.

The first comparison requested 199 points. Its callback was held until
the next 336 point submission. Each comparison emitted entered after
250 ms to switch branches, first to the 299 point variant then back.
In joint processes 14979 and 14982 the article measured first and the
return released the old callback with the old view gone. In 14983 the
article measured second, releasing 5 while still live. That valid
199 point post is a harness ordering error for this test. Count only
two joint challenges. A repeat should trigger on the returning mount
identity, since height alone also matches the article.

In a separate follow-up, stagger the article at 0.5 s and comparison
at 1.5 s after binding. Processes 14985, 14991 and 14992 all showed
posts for 4, 6 and 65537 only. Between submission and delivery for
65537 the held callback for 5 logged alive=false. Final in-window
charts showed 360 and 270 at y 123 and 471 with heights 336 and
nonblank 1170 by 1008 captures. The follow-up checker used the
observed ID. It cannot rescue the forecast or prove same-ID rejection.

For Autoradio, keep reader state keyed to the Texture and widget across
mounts. Resolve the current mount when delivering a measurement. Do
not treat a returning branch as a surviving view. The next release
question is whether an unmodified host can avoid joint size loss
using shared Exact layout with explicit bounds and scrolling.

### Port Live 21 — bounded slots with the stock Apple host

Use the same scrolling column, padding 20 and gap 12, with each
item-entry set to width 280 and height 336. Omit the provider's
intrinsicSize callback. Build the pinned unmodified iOS outer host
via ios-payload rehearsal. The inner diagnostic framework still has
the slider accessibility-label edit and buffered X3WD fixtures.
Unsigned executable SHA-256
`f53b74b5345b82ce36e46538609652edaf8a71eaa0ce088d23dc6a169861b644`.

On iPhone, process 15004 at default and 15006 with the provider's local
preferredContentSizeCategory override set to accessibility XXXL before
binding both returned 280 by 336 at y 123 and 471. Both captures showed
the slider, Containers waiting, totals 360 or 270 and the full plot.
The PNGs for each slot were byte-identical between runs. Label heights
remained 13 and 26 points. The prediction of visible enlargement failed.

At the pinned sdui/apple/ExactSduiTreeView.swift KpiCardView initializer
the value font is fixed at 22 points. The caption takes a preferred font
at construction without specifying the receiving trait collection.
The fixture did not log the effective inherited trait or alter device
settings. These results establish neither device-wide Dynamic Type
behavior nor accessible scaling. A view capture cannot establish scroll
reachability. Treat 336 as a fixture measurement only.

### Moto — same bounded Contract

Release hybrid APK SHA-256
`a6e6de93021a4d919dcfbd9f5676578cf160d5a8e50a3beb1bd5c266588bde45`,
process 10724, 1080 by 2400 at effective density 540. The two
app.contract files compared byte-equal. The Android provider used the
earlier editing fixture with refresh controls and local frame transport.
The standard outer hosts differ from the custom inner providers.

The upper plot spanned y 737 to 1454. The lower plot initially showed
only y 1911 to 2238. One upward swipe moved content 478 px and exposed
y 1433 to 2150, the same full 717 px plot height, with 88 px remaining
above navigation. UI hierarchies reported both totals 360 and 270 before
and after. Screenshots confirmed the full upper and lower plots in turn.
The previous scroll checker filtered a different package and expected both
sliders simultaneously. These measurements use leaf View bounds directly
from the k26bounds hierarchy. No Android type override or iPhone swipe
was tested. The local fixture server and both port mappings were removed.

### Port Flow — effective trait and shared labels around bounded plots

**Question.** Port Live 21 showed identical captures at default and a local
XXXL override on iPhone. Does a local trait override reach the views at all,
does a positive native control enlarge, and do shared Exact named-font
labels and totals flow around bounded plots on both phones? Does a total
computed by the widget update shared text?

**Structure.** One shared app.contract (SHA-256
`0756eb93eeaf46c439e1bc386067876900032a1179ade075a3b0822e7dccac82`)
and one module.contract (`c3fdb6ac4faf6ddc05e767e75f267196a44b7c344996792f9942e333ed5b2446`)
were byte-identical on both platforms. It contains one scroll, shared title
`-exact-title1`, body `-exact-body`, captions `-exact-caption1`, two
`item-entry` slots at width 280 and height 336, and shared totals
`Original: ${articleTotal} containers waiting` and `Correction: ${comparisonTotal} containers waiting`.
The two X3WD frames were compiled from the port JSONL with slider labels
`Original days` and `Correction days`: 215 bytes SHA-256
`08f88f22bdd622d9fd95d9bf92f6e1278b734d314a0384fb7fc303b4ad7afaa5`
and 241 bytes SHA-256
`6f2159885566057f8462b45418a28c73a42389ca872d5c01e692789f5ae028d5`.
Each provider reads the numeric KPI text after mount and slider change and
emits it as the module `entered` event; the contract stores it in shared
state. Frames were embedded for this typography probe, not fetched from a
Choir service.

iPhone build: Port Live 1.0.2 build 24 (pinned f120c7b3c7 outer host).
Diagnostic renderer framework SHA-256
`d707e7e473d988cf6a4557ac778c3551b3fd0599314582ce5077a8d9967fad9b`,
unsigned IPA SHA-256
`3eb83b2abcf1cfc65c5a5aa973f11b5943a617e575d32c75c8e993b08461d38c`.
The only renderer source change was the isolated slider-label diff; the
probe added a hidden positive-control `UILabel` and window/label logging.
Moto build: release hybrid APK SHA-256
`6a395720cb427f96029a50c3684099d1967a91df8171bf33404837510826a343`,
fresh install as `news.choir.k26flow`, process 18013, system font scale 1.15,
density 3.375, scaled density 3.88125. The Android tree contained the
isolated slider label/ariaLabel diff. The same diagnostic probe, not the
shipping binding.

**Failures before the observed run.**

- Setting `traitOverrides.preferredContentSizeCategory` on the UIWindow
  crashed on launch: `NSInternalInconsistencyException: Can't return value
  for trait PreferredContentSizeCategory that has no override`. A second
  attempt set it on the root view but first read
  `root.traitOverrides.preferredContentSizeCategory` in a comparison and
  crashed with the same exception. Writing the root-view override once,
  without reading the override property, ran. The effective label trait
  was then accessibilityExtraExtraExtraLarge.
- The paired iPhone system text size is Small, not Large. At default the
  module, root, window and view controller all reported
  `UICTContentSizeCategoryS`; the base body font was 15 pt and title1 was
  26 pt. The earlier assumption of a default 17 pt body was wrong for this
  device. This is why fixed 11/22 pt X3WD labels stayed unchanged in build 21.
- The first Moto build searched only for an all-digit TextView total.
  Android renders the KPI as `Containers waiting: 360`, so `findTotal`
  returned null, no events emitted and shared totals stayed at their
  initial values. Extending it to the numeric suffix emitted 360/270 and
  840; the corrected APK is the hash above. Bounds did not change.

**iPhone measurements.** With local override the module box and root view
reported `UICTContentSizeCategoryAccessibilityXXXL`; window and view
controller remained `UICTContentSizeCategoryS`. The positive-control
`UILabel` with `adjustsFontForContentSizeCategory=true` grew from 15 to
53 pt. Shared labels reflowed and grew; the bounded slots stayed 280 by 336
points. The X3WD internal caption/value stayed at 11/22 pt in both runs.

| Measurement | Default (S) | Local XXL (root AX XXXL) |
|---|---:|---:|
| positive control font | 15 pt | 53 pt |
| shared title font / height | 26 / 32 pt | 58 / 68 pt |
| shared body font / height | 15 / 20 pt | 53 / 248 pt |
| shared caption font / height | 11 / 26 pt | 43 / 306 pt |
| shared total font / height | 15 / 20 pt | 53 / 186 pt |
| X3WD caption / value fonts | 11 / 22 pt | 11 / 22 pt |
| scroll content height (viewport 839) | 940 pt | 2045 pt |
| article / comparison slot y | 193 / 573 pt | 737 / 1283 pt |

At default the slots occupied y 193–529 and 573–909; shared text stayed in
the 12-point gaps and no labels overlapped. At XXXL the 2045-point content
held the labels and slots with 12-point gaps; the article slot content
position was 678–1014 and the comparison 1224–1560, both inside the scroll
extent. Setting the scroll offset to 1206 exposed the comparison slot at
window y 77–413 and the bottom caption at 623–878 above the safe bottom
(898). The stores/sliders were named `Original days` and `Correction days`
in the projected accessibility entries. The article total updated from
360 to 840 in both the internal KPI and shared `Original: 840 containers
waiting` after the programmatic seven-day change; the comparison stayed
270. Captures: `flow0-flow-top.png` (SHA-256 `730bcb6a...`), `flow0-flow-bottom.png`
(`956b58a8...`), `flow1-flow-top.png` (`cc0aacc9...`), `flow1-flow-bottom.png`
(`2ddf592f...`); raw logs `flow0/1-flow-article.txt`.

**Moto measurements.** At font scale 1.15 the shared hierarchy exposed
`Port closure` `[68,178][1013,299]`, the wrapped body `[68,340][1013,512]`,
the wrapped caption `[68,552][1013,738]`, both slider names as content
descriptions (`Original days`, `Correction days`) and module KPIs
`Containers waiting: 840` and `Containers waiting: 270`. The shared
original total read `Original: 840 containers waiting`
`[68,1953][1013,2041]` after the seven-day update. One upward swipe
(540,2000 to 540,500, 600 ms) exposed the full lower chart view at
`[68,917][993,1796]` (879 px = 260 dp; module slot 336 dp tall), with the
shared correction total `[68,1857][1013,1944]`, bottom caption
`[68,1985][1013,2170]` above the 2238 navigation boundary, and the shared
original total still present at `[68,554][1013,642]`. Captures
`flow-moto-before.png` and `flow-moto-after.png` confirmed both plots in
turn. The probe did not change any device setting.

**Limits.** These are app-owned diagnostic providers with embedded frames;
no Choir account, network fetch, revision rejection or real Textures store
was exercised. iOS scrolling used `setContentOffset`, not a finger swipe;
Moto ran only at its existing 1.15 font scale. VoiceOver and TalkBack
traversal and spoken output remain untested. The slider accessible names
still depend on the isolated renderer diffs absent from the pin. X3WD
internal labels ignore dynamic type at this pin; only shared Exact text
scales. The local override is app-local, not a device setting.

**Implication.** Put accessible titles, captions, units and computed totals
in shared Exact text using named fonts around the bounded plot slot; keep
the plot itself explicitly bounded and give it a stable widget identity.
The next move is one integrated, reproducible release carrier that fetches
or loads the real shared Texture and runs the whole fetch/offline/edit/
revision journey in a single fresh build on both phones, rather than more
isolated layout probes.

### Port Carrier — one integrated release journey on both phones

**What was built.** One shared app.contract
(`cf8d06a904b1b3b31ffcf85f9cc3a1a74fae726d012e882dbe766414c1683dff`)
and module.contract
(`34fd909e75653225200512b159e57834dd783a869942f8f76895438fea6ddde7`)
on both platforms. The contract has title, body, caption, a shared
`Refresh article` button, shared article/correction totals and status texts
around two 280 by 336 `item-entry` slots. The module contract adds a
`refreshTick` prop and a `status` event. The shared Texture sources were
`port-original.jsonl` (`9ca4dd92...`) and `port-correction.jsonl`
(`b97607d3...`) compiled once with `exact-sdui-server`:
article A 215 bytes `08f88f22...`, corrected article B 239 bytes
`27ca467b...` (label `Original days` retained), comparison 241 bytes
`6f215988...` (label `Correction days`), and the bad frame is the first 36
bytes of B, `c8e9ec5e...`. A local HTTP fixture served `/article` and
`/comparison` from those files; no Choir account or production service was
involved.

Both providers stage a fetched frame in a fresh bridge/tree at the reader's
current days before replacing the visible tree, save the accepted bytes and
days atomically (`Application Support` on iPhone, `AtomicFile` on Moto),
compute the content hash from the received bytes, reject failed mounts
without touching the active tree, emit the KPI total and status to shared
state, and restore the saved revision before an auto refresh on launch. The
iPhone provider drove the shared button and slider through a test control
file (`sendActions`/UIControl events, not finger touches); Moto used real
adb swipes and taps.

**iPhone run.** Port Carrier 1.0.3 build 26, one binary throughout;
framework SHA-256
`3eeabdde17756e153db1c2d98947e5157c06fdc42300c731d02e4c24c48f973f`,
unsigned IPA SHA-256
`e270c6912dea261594a3e06adc328873e708cebc07e89155577e127c749d4218`.
It was installed over the existing `news.choir.k26live` test app (retaining
its local-network permission), with the carrier snapshot cleared through
`CARRIER_RESET=1`; PID 15195 until the planned termination and PID 15210
after relaunch.

1. Fresh launch fetched `/article` 215 bytes and `/comparison` 241 bytes;
   accepted totals 360 and 270; shared texts `Original: 360 containers
   waiting`, `Correction: 270 containers waiting`, statuses `Live 215B · 3
   days` and `Live 241B · 3 days`; slider names `Original days` and
   `Correction days`. Capture `ios-1-initial.png` `a1e891ed...`.
2. Server stopped; control `move:7` changed the article slider, saved
   `days=7 bytes=215 label=rev 215B 08f88f22`, chart points 7 -> 3,
   internal total 840 and shared `Original: 840 containers waiting`; status
   `Edited 7 days · saved`. No request reached the server. Capture
   `ios-2-offline-edit.png` `a66cbe38...`.
3. Server restarted serving article B 239 bytes; control `refresh` found
   `SceneButton` `Refresh article` and sent its action. Shared state
   propagated `refreshTick 0->1`; both providers fetched; article mounted B
   at 7 days total 630, shared `Original: 630 containers waiting`, status
   `Live 239B · 7 days`, slider name stayed `Original days`; comparison
   stayed 270. Capture `ios-3-B.png` `8a74081f...`.
4. Server served the 36-byte bad frame; refresh tick 1->2; candidate mount
   returned `rc=-4`; rejected and kept revision `rev 239B 27ca467b`,
   total 630, shared 630; status `Rejected rc -4 · kept revision`. Capture
   `ios-4-bad.png` `f00c59e0...`.
5. `move:8` after refusal saved days 8 on the retained B frame, total 720,
   shared `Original: 720 containers waiting`, status `Edited 8 days ·
   saved`. Capture `ios-5-after-reject.png` `a5b9b144...`.
6. Terminated; server stopped; relaunched PID 15210. Restored `label=rev
   239B 27ca467b bytes=239 days=8 total=720`; shared 720 and correction
   270; auto refresh timed out (`-1001`) and status became `Offline · no
   new revision`. Capture `ios-6-restart.png` `434eb10f...`.
7. Offline `move:9` saved days 9 on the restored B frame, total 810,
   shared `Original: 810 containers waiting`, status `Edited 9 days ·
   saved`. Capture `ios-7-restart-move.png` `7d947c9f...`.

**Moto run.** Release hybrid APK SHA-256
`d9740492414612a3e79886e0c696b6a39132ea934b33bd8e1f5661d7d52868a5`,
fresh install as `news.choir.k26carrier` with cleared app data; server
reached through `adb reverse tcp:18950 tcp:18950`; PID 21765 until
force-stop, PID 22414 after relaunch. Real touches via `input swipe/tap`.

1. Fresh launch fetched 215/241 bytes; shared hierarchy and pixels showed
   title/body/caption, `Refresh article`, `Original: 360 containers
   waiting`, `Live 215B · 3 days`, `Containers waiting: 360`, slider name
   `Original days`, chart view [68,1169][993,2048]. Capture
   `moto-1-initial.png` `c2d58403...`.
2. Reverse removed; real slider swipe (145,984 to 277,984) changed to days
   7; provider saved `days=7 bytes=215`, KPI 840, shared `Original: 840
   containers waiting`, status `Edited 7 days · saved`. No request reached
   the server. Capture `moto-2-offline-edit.png` `5dd152a9...`.
3. Reverse restored, article B 239 bytes served; real tap on `Refresh
   article` at (540,835) produced tick 0->1; `/article` 239 and
   `/comparison` 241 fetched; article accepted at 7 days total 630, shared
   630, status `Live 239B · 7 days`, slider name `Original days`. Capture
   `moto-3-B.png` `3d976caf...`.
4. Bad 36-byte frame served; tap Refresh tick 1->2; `/article` 36 bytes
   mount `rc=-4`, rejected; kept `rev 239B 27ca467b` total 630; status
   `Rejected rc -4 · kept revision`. Capture `moto-4-bad.png` `3d976caf...`
   (pixels identical because the status sits below the fold; hierarchy
   differs). 
5. Real swipe (277,984 to 310,984) after refusal saved days 8 on B, KPI
   720, shared `Original: 720 containers waiting`, status `Edited 8 days
   · saved`. Capture `moto-5-after-reject.png` `42899252...`.
6. Home and resume returned PID 21765 with same 720 state, no init or
   restore log; capture `moto-6-home.png` matches `moto-5-after-reject.png`.
7. Reverse removed, process force-stopped, relaunched PID 22414. Restored
   article `rev 239B 27ca467b bytes=239 days=8 total=720` and comparison
   `rev 241B 6f215988 days=3 total=270`; auto fetch failed
   `ECONNREFUSED` -> status `Offline · no new revision`; hierarchy showed
   `Original: 720 containers waiting`, `Containers waiting: 720`, slider
   names, and after a margin scroll `Correction: 270 containers waiting`
   and status `Offline · no new revision`. Capture
   `moto-7-restart.png` `2b14667b...`.
8. Offline swipe (310,984 to 343,984) saved days 9 on B, KPI 810, shared
   `Original: 810 containers waiting`, status `Edited 9 days · saved`.
   Capture `moto-8-restart-edit.png` `996a7bcf...`.

The Moto server log recorded exactly the six online requests: initial
article+comparison, B refresh article+comparison, bad refresh
article+comparison; none during offline edits, Home/resume or offline
relaunch.

**Failures and corrections during the run.**

- The first iPhone carrier build served the 241-byte comparison frame as
  article revision B. Its slider accessible name changed to `Correction
  days`, exposing that the fixtures were not distinct. A separate 239-byte
  article B frame was compiled from the correction source with the
  `Original days` label; the final build 26 run above uses it and preserves
  the name.
- The first Android Kotlin carrier failed compilation because a constructor
  parameter named `events` shadowed the superclass member; removed and
  rebuilt. The first Android launch was made while the local server process
  had exited and showed the correct Offline state; the journey above was
  then run from a cleared app data state with the server alive.
- The Moto screen slept between steps in an early attempt; waking and a
  vertical swipe on an exposed SeekBar inadvertently set a correction
  value. The recorded run used app-data clear, a fresh launch and margin
  scrolls; no device setting was changed.

**Limits.** This is still a diagnostic app-owned widget provider with the
isolated slider-label renderer diffs absent from the pin. Frames came from
a local fixture server over LAN/reverse TCP, not a real Choir computer or
authenticated API. The iPhone controls were programmatic shared control
events (no finger touches) and the app was upgraded over an existing test
install rather than a fresh container; Moto used real touches and a fresh
install. VoiceOver/TalkBack traversal, cancellation, account switching,
lock-screen playback and formal accessibility acceptance remain open.
The iPhone snapshot file used protected atomic writes; the Android store
used AtomicFile. The claim is integration of the shared contract,
transport, revision rejection, offline persistence and restart on both
physical phones, not store readiness.

**Implication.** The same shared Exact contract can carry one article
revision workflow around bounded plots on both platforms. Keep shared
refresh/status and computed totals in Exact state, keep accepted bytes and
reader days cached per widget, reject candidates before activation, and
carry the actual revision's label with its bytes. Next, use this carrier
for the M2 authoring/inbox experiments and close the named M1 residuals
rather than building more standalone probes.

### Port Studio — disposable authoring spike (M2 article experiment)

**Scope and status.** This was a disposable capability spike in the
throwaway Port Carrier app, not an Autoradio 1 design, screen or app shell
and not a definition of a Texture. The owner clarified on 2026-12-27 that
Port Carrier must never become the new Autoradio 1 app or define what a
Texture is; every experiment stays a minimal isolated fixture and its
mocks are labelled. The spike used a five-field mock article document
(`title`, `lede`, `caption`, `chartFirst`, `compact`), a client-chosen
`client` string as a stand-in for computer identity, a fixture-only
`X-Studio-Author: fixture-author` header as a stand-in for the upstream
author, and JSON files on a local fixture server as stand-ins for Choir
storage, ownership, proposals and approval. It is a mock workflow test, not
the canonical Texture model or a proposed fork protocol. Its findings go
into [EXACT.md](../reference/EXACT.md#exact-3-experiments-for-autoradio-1)
as engineering lessons only; product design starts separately from Choir's
canonical Texture model and the revised Autoradio spec.

**Deviation from Choir's Texture spec.** Doctrine C2 defines a Texture as a
versioned program whose meaning, identity, evidence and permitted operations
remain intelligible through Choir APIs where a renderer changes, and forbids
rendering or forking from conferring authority. Here the "Texture" is a
hardcoded flat form with no program/evidence semantics, no Choir APIs,
auth, ComputerID or tape, and no canonical revision or ownership record.
`Save fork` writes a local branch file keyed by the client string; merging
is a toy overlay that takes the fixture `lede`, `caption` and layout flags
from upstream while keeping the fork title; approval is an unauthenticated
fixture endpoint. None of this schema, merge rule, identity handling or
endpoint belongs in product Autoradio or Texture design.

**Shared and native split.** Shared Exact (`app.contract` +
`module.contract`) rendered every visible control and text: the article
headline/summary/caption, the bounded X3WD plot slot, the editor fields,
Chart first/Compact toggles, Save fork/Discard draft/Refresh/Submit for
approval/Merge upstream buttons, base/upstream/proposal/status lines, and
the edit/discard/merge state transitions. Native providers supplied HTTP
transport, local snapshot persistence, request completion handling and the
existing widget bridge for the plot; the fixture server held mock upstream
and branch files. The iPhone provider was driven through its control file
with programmatic shared control events, not finger touches; Moto used real
adb taps, text input and swipes.

**Web run.** Static `exact --static-web build` served same-origin in headless
Chromium at 390x844 against a fresh fixture state (article frame 239 bytes
`27ca467b...`). All 31 checks passed with 0 page errors
(`saveToVisibleMs` 113.1 ms from Save fork click to DOM title):
- Edit title/lede/caption and toggle Chart first/Compact on; Save fork made
  `web-a`'s fork at base v1 while upstream stayed v1. A second client
  `web-b` still saw upstream v1 at base v0.
- A cross-owner POST for `web-b` over `web-a`'s branch returned HTTP 403
  `owner_mismatch`. Submit then author reject kept `web-a`'s fork and showed
  `Proposal: rejected · Needs a shorter lede`; upstream stayed v1.
- Author publish made upstream v2; Refresh kept the fork pinned at base v1
  and the fork title. Unmerged submit returned `Stale base · upstream v2`
  without changing fork base or upstream.
- Explicit Merge upstream set base v2, kept the fork title and adopted
  upstream v2 lede/caption. Submit left upstream at v2 until explicit
  author approve made upstream v3; Refresh showed approval, and `web-b`
  Refresh saw the approved title.
- With fixture API routes aborted, editing to `Web offline fork` and Save
  fork updated the visible title with `Offline · fork saved locally`;
  reload while blocked restored it; unblocking and Refresh synced the
  branch to title `Web offline fork` with upstream still v3.
- Captures `m2-web-web-1-fork.png` `91e81302...`, `2-stale.png`
  `fde20fdc...`, `3-approved.png` `e904dcef...`, `4-offline.png`
  `2eca795e...`.

**iPhone run.** Port Carrier 1.0.4 build 28 (framework
`c1e14c81a5ada71a82f32eac131c478eb8e5a11e5d1fe117e717207a33273749`,
unsigned IPA `490dffe30db9815a4d2e8727fad7c85bbd379a7d71a018477d7766e6ace4e937`)
over the existing test install, one binary, snapshot reset by env flag,
programmatic shared controls, PIDs 15249 then 15250/15255.
- Edited title/lede/caption and toggled Chart first/Compact; Save fork
  logged `control tap start` at 1798393384832, `titleProp` at ...384840
  (8 ms) and server-applied state at ...385593 (761 ms): fork base v1,
  upstream v1, `Fork saved on this computer · base v1`. Cross-owner POST
  returned 403 `owner_mismatch`.
- Submit/reject kept the fork with rejected status; upstream v2 after
  publish left fork base v1 and Refresh kept its title; unmerged submit
  logged `stale_base` and `Stale base · upstream v2`; Merge upstream set
  base v2, kept fork title and changed lede/caption fields to upstream v2;
  Submit then explicit approve made upstream v3 and Refresh showed
  `Proposal: approved · Published as upstream v3`.
- **Offline failure.** After the fixture server was stopped, editing to
  `iPhone offline fork` and tapping Save fork logged request start, but the
  app was terminated 1.2 s later before any network failure callback; the
  relaunch restored the previous fork (`iPhone fork title`), not the edit.
  In a repeat that waited 6 s, the request failed `code=-1001` about 4 s
  after start, state applied and logged `Offline · fork saved locally`;
  terminate/relaunch restored `iPhone delayed offline fork` and attempted an
  offline sync; after the server returned, Refresh synced the branch to
  `iPhone delayed offline fork` at base v2 with upstream v3. Thus the
  spike saved local state in the request-failure path, not before the
  network attempt; the initial kill-during-pending run refutes claim
  `20261227T1735Z-exact3-iphone-studio-fork`, while the waited retest shows
  the rest of the workflow works. Captures include `m2-ios-s1-fork.png`
  `c510ed07...`, `2-rejected.png` `d99d9d53...`, `4-stale.png`
  `3c6dc5d3...`, `6-approved.png` `4fde854a...`, `7b-offline-waited.png`
  `bf80aab4...`, `8b-restore.png` `58298bc7...`.

**Moto run.** Release hybrid APK
`3ad6dbb74ad424a799a16af72da6ac4a804b8b6016e30649226e324b9383f70c`,
cleared app data, one install, real adb touches/text/swipes. Edited Title,
Lede and Caption (the caption kept the test-harness prefix `The original
route tr` because 80 delete key events did not clear all 93 characters;
the app accepted the edit) and toggled Chart first/Compact to on; real Save
fork tap at device ms 1798393485573 logged `titleProp` at ...485662 (89 ms
after tap start) and server-applied state at ...485716 (143 ms): fork base
v1, upstream v1. Cross-owner 403; reject kept fork; upstream v2 left fork
base v1 and submit returned `Stale base · upstream v2`; Merge set base v2
and hierarchy showed fork title with upstream v2 lede/caption; approval
made upstream v3. With adb reverse removed, editing to `Moto offline fork`
and Save fork failed `ECONNREFUSED` within 7 ms, saved locally (`Offline ·
fork saved locally`), force-stop/relaunch restored `Moto offline fork` and
logged offline sync failure; reverse restored plus Refresh synced the
branch title `Moto offline fork` at base v2 with upstream v3. A real SeekBar
swipe afterward changed `Containers waiting: 270` to `630`, showing the
plot stayed interactive. Captures include `m2-moto-s1-fork.png`
`37e4b5e5...`, `4-stale.png` `23d0f619...`, `6-approved.png`
`e603c1cf...`, `7-offline.png` `e05c3174...`, `8-offline-restore.png`
`a581fb18...`, `9-synced.png` `ada95986...`.

**Engineering lessons.** (1) A shared Exact contract can carry an editable
authoring form and state transitions across Web, iPhone and Moto with no
rebuild; the save-to-visible step was immediate in shared state (8 ms
iPhone log, 89 ms Moto tap, 113 ms Web DOM) while server-confirmed branch
state arrived under one second (761 ms iPhone, 143 ms Moto). (2) The
owner/authority checks that mattered were enforced at the boundary, not in
the client: cross-owner writes returned 403 and unmerged submissions
returned 409 stale, and only explicit approval advanced upstream. (3)
Rejection must leave the fork usable; upstream movement must not silently
overwrite a fork; explicit merge was distinguishable from Refresh. (4)
Durability must be independent of network completion timing: the iPhone
loss shows a local edit saved only after request failure is lost if the app
dies while the request is pending, whereas Moto's fast refusal and the Web
route abort saved immediately; write the local durable record before or
with the network attempt. (5) Client identity supplied as a query/header
and a shared fixture author header are mocks and prove no auth security;
real ComputerID, sessions, ownership, revision records and approval
authority belong to Choir APIs and remain unverified. The spike stops here;
no further fork-protocol or app-shell work is planned on Port Carrier.

### Port inbox layout probe — disposable fixture (M2 inbox experiment)

**Scope and status.** This was a separate disposable fixture built in its own
scratch projects (`inboxport`/`inboxapp`), not inside the Port Carrier
project. It asks one question: when an incoming layout change arrives while
a draft is being edited, are the unsent draft, focus and playback preserved?
It is not an inbox screen, app shell, persistence protocol, account model or
branch model. The shared Exact contract held a layout string, a single
unsent draft input, a few synthetic inbox rows and playback state; three
platform providers polled `/probe/layout` and played a real short tone. The
list rows and layout JSON are clearly mock fixture data. Results are
engineering lessons only ([EXACT.md](../reference/EXACT.md#exact-3-experiments-for-autoradio-1)),
not product design. Treat `20261227T1812Z-exact3-inbox-layout-probe` as a
retrospective observation only. The entry followed the experiment. The
immutable ledger includes it, so exclude it when interpreting calibration.

**Shared and native split.** Shared Exact rendered the rows, draft input,
Play/Stop buttons and status, and owned draft/focus-independent state
updates. Web provider used a Web Audio oscillator and `fetch` polling;
iPhone provider used `AVAudioPlayer` with a generated WAV and `URLSession`
polling, driven through its test control file with programmatic shared
control events (not finger touches); Moto provider used `MediaPlayer` with
a generated WAV, `Socket` polling and real adb taps/text/swipes. The iPhone
probe reused the existing test bundle ID `news.choir.k26live` (installed
over the prior test app) only to retain local-network permission; Moto used
a fresh `news.choir.k26inbox` install. No production service, account,
persistence or branch code was involved.

**Recorded observations.** Starting layout v1,
a draft was typed while the input was focused and a real tone was playing.
The fixture server layout changed v1 to v2 (inserting a row above the
composer), then to v3 after an interrupted request; all three retained the
draft and caret and reported playback active at both layout changes.
- **Web (headless Chromium 390x844, Playwright).** All 21 checks passed with
  0 page errors: AudioContext `running` (1 oscillator start, 0 destroys),
  position `1643 -> 2243` then after interruption `3893 -> 5392 ms`, input
  value `unsent draft survives v2` and `activeElement` input with caret
  24 throughout both v2 and v3, and the explicit Stop tone button stopped
  the oscillator while preserving the draft (clicking the button naturally
  moved focus to the button). Expected console resource errors from the
  deliberately killed server were recorded separately. Receipts
  `receipts/inbox-probe/web-report.json`, `web-log.txt`, `web-journey.txt`;
  captures `inbox-web-1-v2.png`, `inbox-web-2-v3.png`.
- **iPhone (separate Inbox Probe fixture project/contract, installed under
  the existing test bundle ID only to retain local-network permission,
  version 1.0.5 build 29; framework
  `c565accef52fac8ad07c907b638144c4ec132ee55825d740d7d15630c8a8f647`,
  unsigned IPA `0baad0ba32c1444cbd030620bdcb320edfb764a15e7c1ccc1f47ae3e453549bd`).**
  `AVAudioPlayer` started once (`ok=true isPlaying=true duration=0.5`) and
  ticked continuously while `poll layout=2`/`layoutProp layout=2` and later
  `poll layout=3`/`layoutProp layout=3` arrived; after each change and the
  0.45 s focus check the field remained first responder with text
  `unsent draft survives v2` and caret 24. One start and one explicit stop
  (at 198 ms) in the whole run; no restart. Capture
  `inbox-ios-7-stopped.png`; receipt `receipts/inbox-probe/ios-journey.txt`.
- **Moto (separate release APK
  `be4415e1c16f6730b1c642aca6c943ea1b457bd01470defbd9e67b0a3cd17ae3`, fresh
  install, real touches).** Real tap on Play tone started `MediaPlayer`
  (`isPlaying=true duration=4000`); the retained playback ticks bracket the
  layout changes at elapsed 57846 and 71354 ms. Both layout callbacks
  report `playing=true`. No tick is retained between them, so a brief
  interruption cannot be ruled out. Later positions 3539 → 3996 → 475 ms
  show looping resumed or continued.
  Real adb tap and text input left the draft `unsent draft survives v2` at
  selection 24; after `layoutProp layout=2`/`focusCheck layout=2` and
  `layoutProp layout=3`/`focusCheck layout=3`, focus remained
  `EditText[aria=Draft message] text=unsent draft survives v2 sel=24`.
  Captures `inbox-moto-4-v2.png`, `inbox-moto-6-v3.png`; receipt
  `receipts/inbox-probe/moto-journey.txt`.

**Interrupted request before response.** With the fixture server delay set
to 5000 ms and layout file v3, a pending `/probe/layout` request was cut off
by stopping the server before any response. Web logged a fetch failure,
iPhone logged `poll error`/timeout after 2 s, and Moto logged `poll error no
header`; all three still held the exact draft, focused input/caret and
active playback at the recorded checks. Restarting the server (no delay, layout v3) let the
next poll deliver v3; draft, focus and playback again survived. This tests
interruption while a layout request is pending, not app death: there is no
persistence protocol in this fixture and an app kill would lose the
in-memory draft by design.

**Failures and limits observed.**
- The fixture put the draft input and both buttons in one fixed-width row;
  on the narrow Moto viewport `Stop tone` was clipped beyond the right edge,
  so Moto playback was left running and ended by force-stop (explicit stop
  was exercised on Web and iPhone). This is a fixture layout flaw, not a
  renderer focus/layout failure; it is not being expanded into product UI.
- During continuous Moto playback, `uiautomator dump` returned `ERROR:
  could not get idle state` because position updates kept the UI busy; Moto
  focus/draft evidence therefore uses the provider's view-tree focus log plus
  screenshots, not raw XML hierarchy. The uiautomator idle limitation is a
  test-harness limit, not a user-visible app failure.
- The first Moto build used a 0.5 s loop and logged `MediaPlayer.currentPosition`
  sampled near loop boundaries as 0; the formal fixture used a 4 s WAV and an
  elapsed clock alongside `mpPos` so both are recorded. No audio was captured
  by a microphone; "real playback" means the platform audio engine reported
  playing/started with advancing engine clocks, not an acoustic measurement.
- iPhone controls were programmatic shared control events, not finger touches,
  and the app was installed over the existing test bundle ID rather than a
  fresh container. Layout changes were mock list-row insertions; no real
  inbox, media library, queue, accounts, cancellation or lock-screen behavior
  is claimed.

**Implication.** For this fixture, structural layout changes above a focused
input and while a native/web audio engine plays preserved draft, focus/caret
and playback on all three targets. The shared Exact renderer kept the input
identity and focus across conditional rows; playback state lived in the
provider and was not restarted by shared state updates. Keep these as
engineering observations only; the fixture is not a product inbox or
Autoradio design and stops here.

### Sanitized carrier bundle

The source, isolated renderer diffs, shared Texture sources/frames, build
and verification scripts, payload hashes, raw text receipts, observations
and negative controls are preserved in
[the Port Carrier bundle](exact3-carrier-2026-12-27/README.md). Its
verifier passed against the pinned checkout and reproduced all recorded
frame hashes; the bundle contains no device UDID, private network address,
signing identity or profile. The M2 Studio spike source and receipts are
kept under `source/m2/` and `receipts/m2/`, and the separate inbox layout
fixture source and receipts under `source/inbox-probe/` and
`receipts/inbox-probe/`, in the same bundle as disposable fixture material,
not product design.
