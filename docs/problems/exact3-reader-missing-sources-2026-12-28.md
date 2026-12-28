# Exact 3 reader loses cited sources

Seven pinned public resolve responses in the December 28 front comparison
contained external references. The clean reader labels its own permalink
SOURCE and never renders the references. Readers cannot inspect the
publisher evidence or compare two apparently identical stories.

Require article identity before showing any sources. Preserve citation order,
derive host labels from the actual destination, avoid duplicate links, and
refuse unsafe or credential-bearing URLs. Missing references must leave the
article readable. Test against the browser's actual href and target. No
change to the public API, production routing or article body.

Review found that reference order follows source entities, while
PublicationReference.CitationNumbers gives the actual reading order.
Filtering internal stories before numbering can shift every later citation.
Preserve gaps, combine numbers on duplicate pages and never invent a number
for a source without one. The seven observed versions are the positions in
docs/evidence/front-new-pairs-20261228.md, pinned reference check.

### Source context

The clean ArticleReference omits PublicationReference.excerpt. A host-only
title repeats the host and loses the supporting passage. Source identity,
numbering and presentation are separate decisions. Keep the existing
destination and number checks, then reuse the shared reader formatter.
Exercise absent text, a host title, and a real headline with an excerpt.
Internal story navigation and inline marks remain separate gaps.

### Front navigation

Only the on-air story could be opened from the clean public radio.
Playing another story first changes the listener's programme. Expose
the current public front in server order independently of the listening
queue. Verify that reading another story leaves the audio element alone,
Back returns to the list and the front address survives reload. The
existing source checks still apply to every article.

Return navigation assessment. The keyed screen, browser focus and scroller
can each move the viewport. Back initially lost focus. Focusing alone
returned the row at offset zero. Adding a relative restore after focus
passed at 400 pixels but failed at 900 because native focus can scroll an
offscreen row before the relative move. Restore the new screen's position
before focus and check both on a deep row. Changed feeds can still move
rows, so preserve the publication route over its old ordinal.

Section navigation gap. The clean list has no section choices. In the
13:31 UTC front, only 16 of 100 rows had primary section tech_ai, and 12
had no primary section. Filtering just that page cannot reproduce the
dedicated section endpoint used by the existing client. Test a section-only
story, deep reload, Back and switching to the front without changing audio.
The API may fail or return an empty section. Do not present front rows
as a successful section response.

The section scan stops after a bounded search. The platform test for
rare sections permits zero stories with a continuation. A short or empty
response cannot establish exhaustion while next_cursor is present. Exercise
an empty first page, an opaque cursor with URL punctuation, the next page
and a reader round trip on that page. Keep cursor requests out of radio.

Closing Simplex on a scrolled front failed to return focus to the trigger.
Only navigating from Simplex to the front should target the Radio control.
Test Done at a deep offset and two browser Back actions. Mixing an in-app
Back followed by browser Back can revisit the same front, since Exact
maintains a separate application stack. That combination remains open.

Reading size. The clean Web reader fixes paragraphs at 19px and excerpts at
16px. Palettes change the font but provide no size control. Verify a real
paragraph, reload, a family change, readable narrow layout, smaller size
and reset. Do not infer VoiceOver or native Dynamic Type from browser CSS.

The 200% test originally compared only the page width. With 64 consecutive
W characters the title failed the 320px line-bounds check even as that
outer check passed. The rounded article hides overflow. Allow emergency
wrapping on the card so long tokens in all descendants can break without
altering copied text or link destinations. Check actual text rectangles in
the title, body and a citation at both narrow widths. Device reflow remains
unverified.

### Competing scroll owners

The same front restoration test timed out in the reader build, speed
build and publication gate. The retained front was at 1061px on click
and again on focus after browser Back. A scroll then moved it to 1066px,
sometimes followed by a return to 1061px. The app adds a relative scroll
to a retained list while the browser also restores history. A section
additionally changes to the default list behind an open reader because
its query comes from the top route. Keep one list per mounted paper entry.
Require the same deep section row behind the reader, focus and position
after Back, and no movement in the intervening frames. A longer timeout
cannot decide ownership.

### Missing article title

The reader falls back to current.title even when Paper opened another route.
This can put the on-air story's headline above unrelated text. Exercise an
empty resolved title on row 14 while another story is selected. Prefer a
matching listing, then a matching queue title, then a neutral heading.
Frequency in public data is unknown.

### Sharing a revision

The footer prints a path but offers no link. The browser address tracks
the latest story, which can change after sharing. Require the server's
versionPermalink shape and exact revision agreement. Refuse other origins,
path traversal, query strings and mismatched versions. Native sharing
remains a separate requirement.

### Prior published revision

A public front item on December 28 resolved to revision 2 with nav.prev
zero and a request for v1 returned 404. PublicationNav explicitly skips
failed publishes. Check v4 pointing back to v2, zero, missing navigation,
mismatched current revision, forward numbers, and invalid routes. The
reader lacks an in-app history stack and this link alone will not supply it.

## Read independently of the programme

At 2255530110 the upcoming and Heard titles were plain text. The acceptance
scene requires opening B while A plays and keeping B open when C starts.
The reader currently returns radio focus to the on-air action regardless
of its origin. Exercise keyboard entry, an intervening automatic advance,
return to a shifted upcoming row, and a paused Heard visit with unchanged
position. A reader reached directly has no queue origin.

### Cited Autopaper publications

The public producer supplies a story route, absolute URL, title, dek and marks
in publication_citation_sources.go. The reader drops every story target at
its external-only filter. Expect a missing citation even with a matching
canonical pair. Require mixed ordering, Unicode, duplicate marks and an
isolated tab. Reject missing, mismatched, self, noncanonical and unrelated
targets. Podcast navigation and live availability remain separate questions.
