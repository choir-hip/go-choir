# Carrier bundle observations (2026-12-27)

Bundle: sanitized source, payload recipe, receipts and negative controls for
[Port Carrier](../../exact3-port-texture.md#port-carrier--one-integrated-release-journey-on-both-phones).
Raw device captures are not stored in git; their SHA-256 values are in
`payload-hashes.txt`. Raw text logs are under `logs/`; no device UDID,
private network address, signing identity or profile is included.

## Basis

One byte-identical shared `app.contract` and `module.contract` on both
platforms, shared compiled X3WD frames from `textures/`, local HTTP fixture
serving `/article` and `/comparison`, diagnostic inner providers with the
isolated renderer diffs in `source/renderer/`. Not a shipping binding.

## iPhone (Port Carrier 1.0.3 build 26; PID 15195 then 15210)

1. Fresh launch fetched article A 215 bytes (`08f88f22...`) and comparison
   241 bytes (`6f215988...`); totals 360 / 270; statuses Live; slider names
   `Original days` / `Correction days`.
2. Server stopped; control `move:7` saved article A with days 7; total 840
   and shared `Original: 840 containers waiting`; no server request.
3. Server served corrected article B 239 bytes (`27ca467b...`), shared
   `Refresh article` button sent; refreshTick 0->1; article accepted at 7
   days -> 630; shared `Original: 630 containers waiting`; slider name kept
   `Original days`; comparison stayed 270.
4. Server served 36-byte prefix (`c8e9ec5e...`); refreshTick 1->2; mount
   rc=-4; rejected and retained `rev 239B 27ca467b`, total 630; shared
   `Original: 630 containers waiting`.
5. `move:8` after refusal saved days 8 on B; total 720; shared 720.
6. Terminated; server stopped; relaunch restored `rev 239B 27ca467b` days 8
   -> 720 and comparison 270 regardless of refresh timeout `-1001`; status
   `Offline · no new revision`.
7. Offline `move:9` saved days 9 on restored B; total 810; shared 810.

## Moto (release hybrid APK `d9740492...`; PID 21765 then 22414)

1. Fresh install and cleared data fetched A/B; totals 360 / 270; shared
   status `Live 215B · 3 days`; slider name `Original days`; chart view
   `[68,1169][993,2048]`.
2. Reverse removed; real swipe (145,984 -> 277,984) saved days 7; KPI 840;
   shared `Original: 840 containers waiting`; status `Edited 7 days · saved`.
3. Reverse restored and B served; real tap `Refresh article` (540,835)
   triggered refreshTick 0->1; B mounted at 7 days -> 630; shared 630; name
   `Original days`; comparison 270.
4. Bad 36-byte frame served; tap Refresh tick 1->2; mount rc=-4; rejected
   and retained 630; status `Rejected rc -4 · kept revision`.
5. Real swipe (277,984 -> 310,984) after refusal saved days 8 -> 720.
6. Home/resume same PID 21765; state retained 720; no init/restore log.
7. Reverse removed; force-stop; relaunch PID 22414 restored article B days 8
   -> 720 and comparison days 3 -> 270; auto refresh `ECONNREFUSED`; status
   `Offline · no new revision`; hierarchy showed corrected 270 after margin
   scroll.
8. Real swipe (310,984 -> 343,984) after restart saved days 9 -> 810.

The server receipt contains exactly six online requests: initial
article+comparison, B refresh article+comparison, bad refresh
article+comparison. No request occurred during offline edits, Home/resume,
or offline relaunch.

## Negative controls and failure records

- Truncated B frame (36 bytes) refused by both phones with rc=-4; old B
  stayed mounted and interactive.
- Offline moves made no request; totals and status came from local state.
- Offline relaunch restored saved bytes+days and surfaced timeout / refused
  connection without losing the verified revision.
- First carrier build incorrectly served the comparison frame as article B,
  changing the article slider name to `Correction days`; fixed by distinct
  239-byte article B retaining `Original days`, then reran from reset state.
- First Android carrier build failed Kotlin compile from a shadowed `events`
  parameter; fixed before the recorded run. One early Moto attempt was
  invalidated by screen sleep and a stopped fixture server; the recorded run
  started from cleared app data.
