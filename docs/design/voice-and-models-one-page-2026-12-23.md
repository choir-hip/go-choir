# Voice and models on one page

Standing: undecided | kind: wanted | settled-by: the owner's look at the built page; the owner asked for the fix on 2026-12-23 ("the settings for models downloading and config is very convoluted")

## Why it is confusing now

Read at `2f0d5de96`, `mobile/AutoradioLab`.

- Settings has two entries for one job: "Voice setup" (`onboarding:setup`) and
  "Voice and models" (`settings:voice`).
- "Voice and models" opens on "Hearing", the first of up to six tabs, which
  hold up to eight internal jobs. Each option shows its size, source, state,
  note, licence and up to four buttons.
- Nothing on the page says whether voice is ready, what is missing, or how much
  space the models use. The first-run setup knows the total; this page does not
  show it.
- Voices are on the second tab, in a list below the voice models.

## The page

One entry, "Voice and models". From the top:

1. **Status.** One sentence: "Voice is ready on this phone.", "Voice needs 3
   more downloads.", or "Downloading 2 of 3." A failure says what failed.
2. **One button**, only when something is missing: "Download everything, 1.2 GB".
   The models it covers are listed above it with their sizes, so the press is
   the agreement to exactly those files, as in the first run. On mobile data
   the button says so. A failure turns it into "Try again", which fetches only
   what is missing.
3. **The voice.** The voices, one tap to choose and hear.
4. **Storage.** "Models use 1.4 GB. 45 GB free." When models that are not in
   use can be removed: "Remove unused models, 400 MB", with a confirmation that
   lists them.
5. **All models**, closed at first. One list with the jobs as headings and no
   tabs. Every model keeps Download, Use, Test and Remove, with its licence.
   This keeps the owner's rule of 2026-11-24 that every model is accessible and
   testable on this page.

"Voice setup" leaves Settings. The first run keeps its own address, and the
microphone check is reached from this page.

## How

- Shared Exact code only: `models.ts`, `models-types.contract`,
  `models.contract`, `settings.contract`. No Swift or Kotlin.
- Selection, sizes and free-space checks reuse `offers.ts` (`selectForDevice`,
  `setupBytes`, `storageHeadroom`). The download reuses `obSetupBegin` with the
  same picks the first run sends.
- Removal uses `obRemoveModel` once per model, and only for models that are
  removable, on the phone and not in use.
- The browser page keeps its voice list.

## What could go wrong

1. The button starts a file that was not listed, or that was not agreed to.
2. "Ready" shows while a needed model is missing, failed or only downloaded.
3. One file that serves two jobs is counted twice in the total, or removed as
   unused while the other job uses it.
4. A Wi-Fi press starts a download after the phone moved to mobile data.
5. A second press while downloading starts a second run.
6. Unknown memory or free space blocks the button or shows a false number.
7. A withheld model is included in "everything".
8. Removing unused models deletes the only copy a job falls back on.
9. A failed agreement write still starts the download.

Each gets a test before the code. Class: orange, one review seat. A look on a
phone or slim simulator is still needed: web tests cannot show the native state.
