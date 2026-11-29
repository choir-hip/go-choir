# The phone lists the imported folder on every index pass, and Files keeps a 503 on the screen

Standing: governing | kind: happened | settled-by: run 1128k of mobile/scripts/proof-real.sh on main 7dd0bfde3 and Node B's access log for that run, read 2026-11-28; nothing fixed

Two defects seen in one signed-in proof run. Neither is new with the commit
the run was on.

## 1. A folder list on every index pass

### Problem

In one run of about 75 minutes the app asked the server for the folder
`/Imported documents` 113 times: 111 answers of 404 (the drill account has no
such folder), one 502 and one 503. In the stretch read closely, 18:46:45Z to
18:48:42Z, it asked twelve times, about every eight to ten seconds.

### Evidence

Node B's access log, 18:20Z to 19:40Z on 2026-11-28, by path and status:
`/api/files/Imported%20documents` 404: 111; `/api/files` 200: 25.

In code: the search index's runtime reads every document source on each pass
and on each ask (`mobile/AutoradioLab/retrieval-run.ts`, `refresh`, called
from `pass` and `serve`). The imported documents' source starts a new folder
list each time it is read unless one is already in flight
(`imported-source.ts:13-25`), and that list is a network read
(`imported-search.ts:39`, `imported.ts:113-122`). So every pass and every ask
costs a request, for as long as the app runs, whether the folder exists or
not.

### Belief

The source was written to never block an ask on the network, and it does not.
What it lacks is any memory that it just looked. A folder changes when the
person imports or removes a document on this phone, when the account changes,
or when another device changes it: none of those is "an index pass ran".

Not measured: how often a pass runs on a phone in ordinary use, and what
kicks it every few seconds in the proof.

## 2. Files shows "Could not read your files." and stays there

### Problem

At 18:46:24Z the server answered one `GET /api/files` with a 503 in 0 ms. The
Files page showed "Could not read your files." and still showed it two
minutes later in the run's screenshot; the next request for the root came at
18:49:16Z, after the page was left and opened again, and was a 200.

### Evidence

The run's screenshot `real-09-files-root.png`; the check `files: root listing`
failed; the access log has one 503 for `/api/files` and one for the imported
folder in the same second, and 25 answers of 200 for the root before and
after.

### Belief

Two things, separately. Why the server answered 503 for that second is not
known (a 0 ms answer is the proxy's own, not the computer's; not
investigated). And the page treats one refused read as final: it does not ask
again while it is open, so a one-second fault becomes an error the person
must leave the page to clear.

## Fixed

Defect 1 (folder list): the imported documents source lists the folder on the first read after launch or sign-in, after an import or removal on this phone, when the Imported documents page is read, and otherwise no more than once in five minutes; a failed list is retried no sooner than 15 s after. Nothing in the code re-kicks an index pass by itself; what made the run's cadence of 8 to 10 s is still not measured. Entry: [docs/changes/2026-11-28-imported-source-lists-the-folder-when-it-can-have-changed.md](../changes/2026-11-28-imported-source-lists-the-folder-when-it-can-have-changed.md). Not proved on a device. After review: an invalidation is never held back by the retry wait, and neither a sign-out failure nor a zero clock arms it.

Defect 2 (Files): a read through the Files client that gets 502, 503, 504 or a network error is asked again after 1 s and then 3 s, twice at most, before the page shows the error; writes, downloads to disk and every other answer are tried once. Entry: [docs/changes/2026-11-28-files-asks-a-refused-read-again.md](../changes/2026-11-28-files-asks-a-refused-read-again.md). Not proved on a device. The shared request function (mail, Texture) is unchanged, so whether other pages keep a single 5xx is still not checked.

## Remaining error

Neither is fixed. The cause of the 503 is not known. Whether other pages keep
a single 5xx the same way is not checked.

## The first fix did not move the count (2026-11-28, run 1128m)

On main 03d285d94, with the source fixed, the next proof run asked for the
folder 115 times (113 answers of 404, 2 of 200). The claim that it would fall
under 60 settled false. The title of this record names the wrong cause.

The cause, read in code after the count: the imported place's list is a root
resource asked with the address of the page on top
(`members-imported.contract`: `importedList(pg.top, acs.state)`), and the
function ignored that address. So every page change listed the folder, and the
first fix had made each of those also announce "the folder changed", which
made the search list it again at its next read. The proof changes page every
few seconds, which is the eight to ten seconds seen.

What the first fix did do stands: the search's source no longer lists on every
index pass. It was not the main cause and its claim was scored on the count.

Fixed for the page: [only the place lists](../changes/2026-11-28-only-the-imported-place-lists-its-folder.md).
The lesson is the contract's first rule: the count was explained from code
that looked guilty, and no trace was read to see what asked. One line of the
app's own request log would have named the page resource.

## After the page fix (run 1128n, main 2f3de2ca8)

One request for the folder in the whole run (a 404), against 113 and 115. The
imported documents drive passed its five checks. The same run is the first of
the day in which every check passed: 29 drives, "PROOF OK", the Files root
listed, the background window heard through, no answer over its budget.

## Why the server answered 503 (read 2026-11-29 from Node B's journal)

The account's computer was being refreshed by a deploy. At 18:46:16Z the
deploy of 7dd0bfde3 stopped the test account's computer for its planned
refresh ("destructive kill ... cause=refresh") and it was booted again at
18:46:29Z. The two Files requests at 18:46:24Z arrived in between, and the
proxy refused them: "a computer in state "booting" is not woken by a
request". So the 503 was correct, and the window was thirteen seconds.

What follows from it:

- Any request for a person's computer gets a 503 for about thirteen seconds
  on every deploy that refreshes it. With expedited deploys that is several
  times a day.
- The Files retry that landed waits one and then three seconds, four in all.
  It covers a request late in the window and not one early in it. It was
  sized before this cause was known.
- The proxy does say how long to wait: the answer is 503
  `computer_waking_failed` with `Retry-After: 5` and the computer's state
  (`internal/proxy/api_key_computer_authority.go`, `writeComputerWakeFailure`),
  and the phone's client already carries that number on its error
  (`mobile/AutoradioLab/api.ts`, `HTTPError.retryAfter`). Nothing reads it.
- So the right repair is in the client, once, for every read: wait what the
  server said, for as long as it keeps saying the computer is booting, within
  a bound of about twenty seconds. That would replace the guessed one and
  three seconds in Files and cover the pages not yet looked at.

Not built. This is the fourth defect of the day in how the phone reads a
person's computer (the folder listed per pass, the folder listed per page, a
refused read kept, and now the wait that is too short), and the contract asks
for an assessment of the cluster before the next patch. The assessment is
this section: the three earlier fixes each treated one caller, and the cause
they share is that no single place in the client decides what a refused or
repeated read means. The next change belongs in `api.ts`, not in a fourth
caller.
