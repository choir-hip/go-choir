# Files opens a PDF or an EPUB to a skeleton that never ends, and imported EPUBs lose their pictures

Standing: built | kind: happened | settled-by: `scripts/proofs/exact-files-documents.mjs` passes in Chromium and WebKit at 1440 and 390 on the local Exact Web build, and the Shared-Code Tests suite is green

## 1. A PDF or EPUB clicked in Files stays on the loading skeleton

**Evidence.** The D1 row of [the WIMP lens design](../design/choir-news-exact-wimp-lens-2026-12-21.md) recorded that a PDF and EPUB opened from Files show "a loading skeleton that never ends (`files.contract`, `FileWaiting`)". Read at base `5eb81c647`: `FilePage` sends `pdf` and `epub` (and `markdown`, `text`, `code`) to `FileWaiting`, a static skeleton that no later state replaces. `files-model.ts` `opensElsewhere` sends `pdf` and `epub` through `files.ts` `resolveEntry`, which asks `POST /api/texture/files/open` for a Texture document and returns a `texture:` target; `FilePage` ignores that target and keeps the skeleton. `openFileInfo` does not copy a PDF's or EPUB's bytes to `app:/cache/files`, so the page has nothing local to draw. `NoPreview` (an unsupported file, a failed read) has no Download, Share or Try again actions, and `openFileInfo` returns `other` files without fetching their bytes, so Download and Share cannot be offered either.

**Belief.** The one shared document reader already in the app (`DocPage` in `imported-docs.contract`, `imported.ts`, `imported-model.ts`) draws a PDF frame and an EPUB's chapters for `doc:<id>` addresses in the Imported documents folder. Files needed a second way in to that same reader, keyed by `file:/path`, and a local read of the file's own bytes; it is not a second reader.

## 2. Imported EPUBs are text without pictures, and a text-less PDF has no page

**Evidence.** The same D1 row: "Imported documents do show a PDF, and an EPUB as text without its pictures". At base, `imported.ts` asked the computer for the text (`POST /api/texture/files/open` and the revision from `internal/content/extract.go`; `pandoc` for an EPUB, `pdftotext` for a PDF), so an EPUB's `<img>` never became a block and `DocPage` printed "Pictures in the document are not shown yet." A PDF whose extraction returned no text ended as `empty` with no page to show.

**Belief.** The server's text extraction is the only source for PDFs, and it is enough for the text. An EPUB is a ZIP of XHTML and images: shared TypeScript can parse its container, package, spine and navigation, refuse scripts, remote loads and malformed or encrypted entries, and write its local raster pictures under the app cache so both the Imported documents folder and Files show them. A PDF's original copy is enough to show its pages even when the computer has no text.

## Fixed

The shared reader now takes both `doc:<id>` and `file:/path`, and Files delegates `pdf`, `epub`, `markdown`, `text` and `code` to it (`files.contract`; `FileWaiting` is gone from that branch). `imported.ts` parses an EPUB from its bytes with `epub.ts` (ZIP central directory and `DecompressionStream('deflate-raw')`, CRC and size checks, encrypted-entry refusal, font obfuscation allowed, path-traversal refusal, no script, style, SVG, MathML or remote loads, bounded sizes and images, raster signatures checked) and writes local pictures to `app:/cache/files/<key>/epub-N.<ext>`; picture blocks carry `image` and `DocBlockView` draws them. A PDF copies its original to the cache and opens ready even with no extracted text (a synthetic `Page 1` and the sentence that it has no text to read). Reading places are keyed by `doc:<id>` or `file:/path`, so they survive a reload; a failed file says so in one sentence with Try again, and an unsupported file says there is no viewer for this kind of file yet, with Download and Share.

The PDF frame always offers Open, Download and Share with the sentence "If the PDF does not appear here, open it in your browser.", because `navigator.pdfViewerEnabled` is not visible to Exact app code. Caps are 100 MB for a PDF, 32 MB for an EPUB and 100 MB for an unsupported file (`files-model.ts`).

**Proof.** `mobile/AutoradioLab/file-documents.test.ts` (D1–D7), `epub.test.ts`, and the updated `imported.test.ts`, `files.test.ts` and `files.test.contract` pass. `bun exact.mjs contract build app.contract --json --errors-only` returns `[]`. `bun exact.mjs test web files.test.contract` passes. `node scripts/proofs/exact-files-documents.mjs` builds and serves Exact Web locally and passes in Chromium and WebKit at 1440 and 390 with signed-in Files API stubs: PDF and EPUB from Files, picture loaded, TOC, saved place across reload, unsupported file with Download/Share, failing PDF then Try again, and two desk windows showing two different documents. See [the change entry](../changes/2026-12-25-files-open-pdfs-and-epubs-in-the-shared-document-reader.md).

## Remaining error

Not proved on a phone device or on deployed staging; the proof is the local built Exact Web app under Playwright with the Files API stubbed. An encrypted EPUB is refused rather than opened, and non-raster pictures or complex fixed layout are not reproduced. A browser whose PDF frame renders nothing has only the Open, Download and Share row. Exact Web hides `navigator` from app code, so the app cannot know whether the frame can show a PDF.
