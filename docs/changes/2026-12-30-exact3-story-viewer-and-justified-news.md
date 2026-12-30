---
date: 2026-12-30
title: Exact 3 Story Viewer parity (swipe, related stories, editorial design) and justified news typography
class: orange
---

What: Upgraded the Exact 3 Story Viewer (`mobile/Autoradio3/app.contract`, new pure helper `mobile/Autoradio3/reader-nav.ts`, `mobile/Autoradio3/app.ts`, `mobile/Autoradio3/stage-app.sh`, and `mobile/Autoradio3/package-web.mjs`) to match Exact 2's Story Viewer design and reading ergonomics, and switched news typography to justified alignment across both full articles and Autopaper headlines/snippets:
- Added `reader-nav.ts` (with unit tests in `reader-nav.test.ts`) porting Exact 2's `radio-related.ts` topical related-stories ranking (server `kind: "related"` story references + local edition scoring by section, shared entities, and content-word overlap, with podcast clip annotations and verified artwork) and ordered edition/queue neighbor resolution (`storyNavigation`) + swipe geometry helpers.
- Added horizontal touch swipe (`ReaderSwipeHost` with `pan`/`panrelease`/`pancancel` and `touch-action="pan-y"` on mobile/narrow viewports, leaving desktop Web mouse text selection undisturbed), Exact 2's `GzhelAxis` ornament seam (`reader-axis`, `reader-axis-prev`, `reader-axis-next`) with live drag response and edge swipe peek cues, a bottom prev/next pager (`reader-pager`), and Web keyboard `ArrowLeft`/`ArrowRight` story navigation.
- Redesigned the Story Viewer header/body/footer with section eyebrow (`reader-section`), standfirst/dek (`reader-dek`), human date + `Listen` control (`reader-meta`, `reader-listen`), left-accented blockquotes, hanging-indent list items, centered fleuron rules, refined Sources rows, and a bottom `Related stories` section (`reader-related`, `reader-related-*`) whose rows open directly in the Story Viewer — while preserving Wave 5's bracketless, clickable, non-wrapping superscript inline citations (`reader-cite-*`, `typed-citation`).
- Applied `text-align="justify"` to Story Viewer headlines, deks, paragraphs, blockquotes, list items, typed prose (`DocumentBlock`), source/related cards, and Autopaper headlines & deks (`story-layout-*`), plus Web CSS hyphenation (`hyphens: auto`) with `hyphens: none` on superscript citations.

Why: Owner requested porting Exact 2's superior Story Viewer design, left/right swipe between previous/next stories, and bottom related stories into Exact 3, and using justified news typography for both full articles and Autopaper headlines/snippets.

Proof: `bun test mobile/Autoradio3/` passes (including new `reader-nav.test.ts` and `package-web.test.ts` keyboard arrow tests); `EXACT3=<pinned f8b8fc9bf6> bash mobile/Autoradio3/check-mobile.sh` admits `web`, `ios`, and `android` with zero errors; static Web `regressions.mjs` (including new justified typography, horizontal swipe, keyboard arrow, and related-stories tests + preserved Wave 5 superscript glue sweep) and `theme-check.mjs` pass on both Chromium and WebKit; repo gates (`check-autoradio-native-boundary`, `check-entries`, `check-doc-standing`) pass.

Replaced: Left-aligned news typography in Autopaper and Story Viewer, and Exact 3's bare single-story reader without swipe navigation, editorial header/dek/axis polish, or bottom related stories.

Undo: `git revert` this commit.
