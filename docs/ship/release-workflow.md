# Autoradio 1 release workflow: App Store Connect metadata, media and submission

Standing: built | kind: exists | settled-by: mobile/scripts/asc-release.py, mobile/scripts/test_asc_release.py, mobile/store/ and mobile/store/media/test-panels.mjs, 2026-12-21 | note: an operational runbook for the twice-a-week release; not yet run against live App Store Connect, and capture-sim.sh not yet run on a simulator

The twice-a-week release is one checklist. The text lives in files, the screenshots and videos are rebuilt from a simulator run, and one tool reads
and writes App Store Connect. Uploading the build and pressing Submit stay the lead's or the owner's acts
([docs/definitions/choir-shipping-the-app-2026-11-23.md](../definitions/choir-shipping-the-app-2026-11-23.md)); nothing here runs unattended.

## What is where

| Path | What |
|---|---|
| `mobile/store/en-US/` | The listing, versioned: `subtitle.txt`, `promotional_text.txt`, `keywords.txt`, `description.txt`, `whats_new.txt`, `review_notes.txt`, `urls.json` (app id, bundle id, URLs, copyright). Edit these, never App Store Connect by hand. Holds no credentials. |
| `mobile/scripts/asc-release.py` | `validate`, `status`, `prepare`, `upload-media`, `submit`. Python 3 standard library; signs the ES256 token with `/usr/bin/openssl`. |
| `mobile/store/media/` | The Rothko Triad, Rothko Daylight and Gzhel screenshot panels (`panels.mjs`), the film and app preview (`film.html`, `render-film.mjs`, `compose-video.sh`), and the simulator capture (`capture-sim.sh`). No image, video or font is in the repository. |

Limits `validate` enforces: subtitle 30 characters, promotional text 170, description 4,000, what's new 4,000, keywords 100 bytes, review notes 4,000
bytes; no "android", no "$", no `PLACEHOLDER`, `TODO` or `TBD`, no `<` in what's new; every field of `urls.json` present and the URLs https.

Credentials: `ASC_KEY_ID`, `ASC_ISSUER_ID` and `ASC_KEY_FILE` (the `.p8` path) from the environment, else from `~/.config/choir-ship/contact.env`. The tool
never prints a key, token, review contact or demo credential. The reviewer's user name and password are typed in App Store Connect's Sign-in fields, not in a file here.

## The checklist

1. **Bump the version** in `mobile/AutoradioLab/app.json` (`version`), edit the files in `mobile/store/en-US/` for this release (`whats_new.txt` always), land them.
2. **Archive and upload the build** (the lead; outside the Nix shell): `mobile/scripts/archive-store.sh`, then `ASC_KEY_ID=... ASC_ISSUER_ID=... ASC_KEY_FILE=... mobile/scripts/upload-store.sh <ipa>`. Wait for the build to show `VALID` (`asc-release.py status`).
3. **Capture** (the lead; one Mac build at a time): `AR_SIM_NAME=<your name> mobile/store/media/capture-sim.sh --cap-dir ~/.cache/autoradio-store-media/<X.Y>/cap`. It drives the new build on a slim simulator signed in with a disposable key and writes the stills, the three looks, the clip frames and one voice take. Listen to the take once.
4. **Render** the panels and the videos (any machine with Node, Chromium through Playwright, and ffmpeg):
   `node mobile/store/media/panels.mjs render [6.9in 6.5in ...] [--fonts-dir D]` writes `screenshots/<size>/NN-name.png`;
   `mobile/store/media/compose-video.sh [--voice-preview cap/audio/live.wav]` writes `video/autoradio-app-preview-886x1920.mp4` (29.5 s) and `video/autoradio-film-1080x1920.mp4` (40 s).
   Output is under `~/.cache/autoradio-store-media/<X.Y>/` by default. Look at every panel and watch both videos.
5. **Validate**: `python3 mobile/scripts/asc-release.py validate --media-dir ~/.cache/autoradio-store-media/<X.Y>`. Every limit, banned string, PNG size, alpha channel and the preview's codec, size, frame rate, audio and length.
6. **Prepare** (dry run first): `asc-release.py prepare --version <X.Y>` lists the changes it would make; read them; then `asc-release.py prepare --version <X.Y> --apply`. It creates the version if absent, patches the version and app-info localizations and the copyright, attaches the newest `VALID` build for that version (or `--build N`), and sets the review notes keeping the review contact and demo fields.
7. **Upload media** (dry run, then apply): `asc-release.py upload-media --version <X.Y> --screenshots <dir>/screenshots --preview <dir>/video/autoradio-app-preview-886x1920.mp4 --replace [--apply]`. Without `--replace` a set that already holds screenshots is refused.
8. **Submit**: `asc-release.py status`, then `asc-release.py submit --version <X.Y> --confirm`. It refuses without `--confirm`, runs `validate`, checks the attached build is `VALID`, that App Store Connect's text equals the files and that screenshots are there, then creates the review submission.

`status` is read-only and shows versions, recent builds, the attached build, the screenshot and preview sets and the review submission's state; review contacts
and demo credentials appear only as present or absent.

## Things to know

- `prepare` and `upload-media` make GET requests only unless `--apply` is given. The `--dry-run` flag exists for clarity and is the default.
- Screenshot directories are named by size and map to App Store Connect display types: `6.9in` APP_IPHONE_69, `6.7in` APP_IPHONE_67, `6.5in` APP_IPHONE_65, `6.3in` and `6.1in` APP_IPHONE_61, `5.8in` APP_IPHONE_58, `4.7in` APP_IPHONE_47. If Apple's API refuses `APP_IPHONE_69` for an account, put the 6.9 inch images under `6.7in` (1290 x 2796) instead.
- App previews are `IPHONE_67` by default (`--preview-type IPHONE_69` for the larger set); 886 x 1920, 15 to 30 seconds. `--poster-time <seconds>` sets the poster frame (about 6 s, the radio page with the first caption).
- A version's `whatsNew` cannot be set on an app's first version; every later one takes it.
- The first release that uses this tool should be watched end to end: it has been run only against a fake transport (`python3 -m unittest mobile/scripts/test_asc_release.py`) and `capture-sim.sh` has never been run. Fix a wrong step id in `capture-sim.sh` (the `STEPS` block names each one and the contract that defines it) rather than working around it.
- Gates for this directory: `python3 -m unittest mobile/scripts/test_asc_release.py` and `node mobile/store/media/test-panels.mjs`.
