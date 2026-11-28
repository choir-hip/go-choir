---
date: 2026-11-28
title: The Files client asks a refused read again before the page shows an error
class: orange
---
What: a read through the Files client (`mobile/AutoradioLab/files.ts`: a folder list, a file fetch for opening, and `fileEntries` that the imported documents use) that fails with 502, 503 or 504, or with a transport failure (api.ts reports one as an Error whose message starts "network: " or "timeout: "), is asked again, twice at most, after 1 s and then 3 s, before the error is shown. A write (upload, new folder, delete, rename) is never asked again; a download to disk is not asked again; 401, 403, 404, 409, 500 and every other 4xx, a sign-out error and the client's own `FilesError` are final. The wait is `retry.sleep` (a timer: not CPU, so the Exact turn's 100 ms budget is not spent), a field so the tests wait for nothing. The request function `net.json` is shared with the mail and Texture clients and does not tell a read from a write, so the change is in the Files client's reads, not in the shared seam.

Why: in the 2026-11-28 proof run one `GET /api/files` got a 0 ms 503 and the page showed "Could not read your files." for as long as it stayed open; it asked again only after the person left and came back. A one-second fault became an error the person had to clear.

Proof: `files-retry.test.ts` (new) failed on the old code (all 8 cases: `F.retry` did not exist) and passes: a 503 then a 200 shows the list; three 503s show the error after exactly three tries with waits of 1000 and 3000; a 404 is one try; 401, 403, 409 and 500 are one try; an upload, a new folder and a delete that get a 503 are one try each; a network error is asked again and a sign-out is not; a 502 and a 504 are asked again; `fileEntries` is asked again. Not run on a simulator: the lead runs the proof.

Replaced: the single try of every Files read.

After review: the retry ends with the first error if the account changed during a wait (a sign-out, or another account signed in), and sends nothing under another account; an error without a status that is not a transport failure (a body that is not JSON, an abort, an answer let go because the person moved to another folder) is one try. A late answer is the old folder's own listing (it carries its `path`); the Exact host lets go of a resource answer whose inputs changed, and the let-go answer's next fetch is refused, which now ends its retry. Not proved on a device: that the timer inside a resource answer behaves under the host.

Undo: revert the commit. A refused read is shown as an error at once again.
