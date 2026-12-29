# Autoradio 1 — working product spec

**Draft for editing before the Exact 3 rewrite · 27 December 2026**

Start listening, open what you hear, ask about it, and keep working without
losing your place. A reader who never opens chat should still have a complete
radio, newspaper and notebook. A listener should be able to do the same work
by voice when the phone is in a pocket.

This is the editable target for [K26](../definitions/choir-exact-mobile-and-release-2026-12-27.md).
Edit a journey here before implementing its screen. Keep the [Exact 2
observations](../evidence/exact3-port-texture.md#exact-2-baseline-walk-on-the-moto)
as history. Compare outcomes on matched devices. An intentional difference
needs a reason and a way to verify the useful action still exists.

**Owner decisions.** One Playing Next list. Remove the “Play the public
paper” panel above the player. Redesign chat and desktop window behavior.
Keep the good mobile layouts and themes. Make Textures the unit of work.
The interaction details below are proposals unless identified as existing
requirements. The experiments can continue while we edit this draft.

## What to preserve and where to invent

**Owner clarification, 28 December.** Preserve the Exact 2 Simplex launcher,
its three-blade animation and the Rothko fields. Compare moving views as
well as stills. Chat, Shows, Mail and Files may be redesigned as Exact
Textures where possible. Keep the surrounding design language consistent.

**Owner direction, 27 December.** Autoradio and Autopaper set the visual
standard. Keep their layout, typography, theme materials and motion. Give
the other surfaces a coherent first design before owner QA. Exact Textures
are the common way to build these surfaces. The proposed interactions below
are editable, and the existing workflows in the release inventory still apply.

Start with Play → Playing Next → open the source article → return. Compare
the same segment, queue and article in both clients at matched sizes. Capture
short recordings alongside stills so we can judge how the player contracts,
how the article enters and how Back restores the previous place. Check that
the selected material follows the transition without flashing a default
background. Check reduced motion separately. Preserve the queue, playback
position and reading position throughout. Fix clipping and empty gaps even
when the old client has them.

Build from the canonical Texture and its revision. Keep controls, layout and
actions in shared Exact wherever possible. For each surface identify the
source Texture, the state the reader keeps locally and the API that performs
each authorized action. If a capability is missing, record the specific gap
and how to test removing any temporary special case. A mock document or a
screen with a Texture label does not establish this.

| Surface | First design to try | What a reviewer should be able to do |
|---|---|---|
| Texture writing | Open directly into a quiet writing surface. Keep title and save state visible. Keep Markdown source and the reading preview in the same window. Show the host beside references and leave images unloaded until chosen. Reveal history and publishing when needed. | Type offline, leave immediately, reopen the same draft and return to the caret. Show local durability separately from sync and publication. |
| Chat | Open beside the article or selection with the subject visible. Expand into a thread without replacing the draft. | Change tracks while a reply arrives and still know which passage it answers. Retry a failed send once without duplicating it. |
| Settings | Group by the task a person wants to do. Show current values in the list and give every nested page a visible Back action. | Open a deep setting, change it and return to the same row. A direct link with no history returns to its logical parent. |
| Onboarding and models | Let a visitor listen first. Ask for setup at the action that needs it. Show the current model, what it does and whether it is usable before advanced options. | Skip setup, resume it later and recover from an unavailable model without losing choices or exposing credentials. |
| Shows | Lead with unfinished listening and followed shows. Put discovery and search together. Keep episode actions beside the episode. | Resume a show or queue a different episode without replacing the current programme. |
| Files | Keep a visible location, a short path back and a preview that preserves the file list. | Inspect a file, return to the same folder and selection, then attach it without navigating again. |
| Mail | Use a readable thread with a nearby reply composer. On wide screens keep the inbox visible when space permits. | Switch threads and return to a saved reply with attachments intact. A layout change must never send it. |

For owner QA, deliver runnable journeys with a short list of intentional
differences and known gaps. Include a narrow phone, a wide window and a
large-type pass. Check Back, dismissal, keyboard focus and reachable controls
on every nested route. Use owner notes to refine the first design.

## First pass to edit

| Question | Proposed default | What to try before settling it |
|---|---|---|
| What opens first? | Return to the last activity. On first use open Autoradio ready to play, with the current selection first. | A signed-out reader arriving by article link lands on the article. Returning listeners resume deliberately. |
| Where does a question live? | Attach the conversation to the thing the person asked about. Keep an explicit conversation with Autoradio for questions about the whole programme. | Ask about an article while a different segment plays, then change both page and track before the reply. |
| How much space does chat take? | A short exchange at the point of use. Expand to a full thread on phones or a docked pane on wide Web. | Compare one quick question with a long exchange that needs sources and two documents. |
| When does a second window open? | Follow links in place by default. Offer Open beside for comparison and focus an existing matching window when requested again. | Compare two versions, switch to Mail, then return to the same pair. |

For Autopaper, [compare the full fetched page before trimming the display](../problems/autopaper-front-truncates-before-ranking-2026-12-27.md).
A story moving from position 60 to 61 in update order should still lead
when its score remains highest. Verify the actual rendered routes.

## Exact 2 starting points

| Existing behavior | Rewrite decision |
|---|---|
| The [main player](../../mobile/AutoradioLab/radio.contract) exposes radio-play. The duplicate public-paper card has been removed. | When signed out with no current item or saved queue, the main Play action should do that job once. Never overwrite an existing queue on entry. Keep individual Play and Add in Paper. |
| The [bar](../../mobile/AutoradioLab/bar.contract) grows on focus and [Expand](../../mobile/AutoradioLab/members-chat.contract) opens the thread. Drafts are keyed by recipient. | Preserve quick entry and explicit expansion. Redesign context, reply placement and recovery together. |
| The launcher exposes Autoradio, My notebook, Paper, Textures, Files, Mail, Imported documents, Shows and Settings. Wide Web can open multiple resources. | Keep all destinations reachable. On desktop make the relationship between windows and their documents visible. |
| The Moto showed distinct theme materials. At large type the Default label collided with its contrast badge. | Reuse the palettes and materials. Reflow the labels. Inspect every preview under Light, Dark and System. |

## The everyday loop

1. **Play.** Show the selected item, its source, playback state, position,
   duration when known, and the primary play or resume action together.
   Make speed, seek, previous, next and the source reachable. No second
   start panel. Signed-out listening works before account setup.
2. **Choose what follows.** Playing Next is the only upcoming list. Keep
   Heard one gesture or labelled action away. Preserve Play now, Add,
   queue editing and the route to the public Paper. Use Play now on a
   headline to start there. A listener can find another story without
   replacing the current track. If the queue is empty, offer Browse Paper
   once in the empty space. Remove the queue heading when there are no
   rows and no useful action.
3. **Read.** Open the exact story or Texture behind the segment. Keep the
   player available without covering the last line. Follow citations,
   compare revisions, unfold a linked document, and return to the same
   paragraph. Follow along while listening until the reader scrolls away.
   Offer Resume following. A new segment never steals manual focus.
4. **Ask or save.** Ask about the selection or put a passage with its
   source in Notebook. Keep audio running unless the person pauses it or
   voice capture requires a transition. Return to the same place after
   dismissing the keyboard, a sheet or a source.
5. **Leave and return.** Preserve the current item, position, queue and
   unsent work within the right account. Distinguish loading, playing,
   paused, failed and finished. A queued selection alone cannot light up
   Playing. End the last item cleanly. Offer retry on a failed start.

**Acceptance scene.** During A, move C ahead of B. Open B and ask about a
sentence. A finishes. C starts once. B stays open at that sentence. The
answer refers to B. Close the answer and find the same sentence. When the
queue finishes there is no stale playing indicator or placeholder track.

## Chat rewrite

Exact 2 has a compact bar, expanded thread, per-target drafts, macros,
attachments, dictation and live voice. Its client lists Autoradio as the
wired desk. The server has additional routes. A route alone gives no proof
that a reply reaches this client. See [current architecture](../current-architecture.md#7-autoradio-phone-web-desks-and-chat-checked-2026-12-25)
and [the client target list](../../mobile/AutoradioLab/chat.ts).

**What changes at Send.** The [compact bar](../../mobile/AutoradioLab/spine.contract#L179)
opens a bare URL before considering the chat layer. Plain questions can
bypass [expanded Send](../../mobile/AutoradioLab/members-chat.contract#L151).
Both paths pass the current page to choirAsk and clear the draft at dispatch.
Expanded Send clears attachments too. The upload folder uses a sequence
starting at zero. These are source observations. Delivery after an interrupted
send still needs a live test.

Use one send decision in both presentations. Proposed cases for review:

| Input and intention | Expected result |
|---|---|
| Paste a URL into the navigation bar | Offer Open. Keep a separate Ask draft intact. |
| Paste that URL into a question | Keep it in the text. Send asks about the link without navigating. |
| Start on article A, expand while B is playing | Both composers show A and the same attachment. Only an explicit context change can select B. |
| Send A, immediately type B, then lose the connection | A stays recoverable with its file and delivery state. A late acknowledgement never clears B. |
| Restart with delivery uncertain | Reconcile A by a durable turn identifier. An upload folder name cannot establish delivery. If the service cannot reconcile, show uncertainty and preserve the text for copying. |

**Proposed interaction.** Open Ask from the current object or selection.
Keep the object visible. Show a short, removable context line such as
“About · Port closure · version 2” and a separate recipient, initially
Autoradio. A tap on the context returns to its source. A tap on the
recipient offers only destinations with a working reply path. Focusing
the field never sends, starts recording or moves the reader to another page.

| Moment | What the person sees and controls |
|---|---|
| Compose | One field and Send. Reveal attachments, skills, Dictate and Live voice on demand. Show upload progress inline. A failed file can be retried or removed without erasing the draft. |
| Send | Freeze the recipient, source revision, selection and attachments for this turn. Show the submitted text immediately with an honest pending state. Keep any new draft separate. |
| Receive | Show the answer beside its question, with useful source links and explicit actions. Let a long reply expand. If the person has moved away, mark the conversation updated without opening it or scrolling the current page. |
| Continue | Expand the same thread. Preserve draft, selection, attachments and keyboard through expansion and collapse. Back returns first to the source. A later visit can reopen the thread. |
| Recover | Distinguish unsent, waiting for a reply and delivery unknown. Reconcile before retrying an uncertain send. Never post twice on reconnect. Changing account hides the prior account’s drafts, files and replies. |

**Context is deliberate.** A question about what is playing captures that
segment when Ask opens. A question about a document captures that document.
Changing tracks cannot silently retarget a draft. Show the choice to update
context if a newer revision appears. Removing context returns to a general
question. Check that the server actually supports the proposed binding and
thread identity before promising it. Existing per-target draft keys alone
cannot separate two documents addressed to the same desk.

**Voice.** Dictate edits text for review. Live voice is an explicit session
with visible listening, thinking, speaking and stop states. Keep the current
playback interruption and return rules observable. Denied permission leaves
typing available. Show a learned suggestion only as a hint. It contributes
no text to Send until chosen. Keep attachments and skill expansion inspectable.
An answer proposing a mail send or publication still requires the existing
approval flow. New desks, interpersonal messaging and federation are outside
this release.

**Failure rehearsal.** Draft different questions in two windows for the
same recipient. Attach a file to one. Change the active window during upload.
Send, lose connectivity, reconnect and receive the reply while reading the
other document. Verify the two drafts, one delivered turn, the attachment
and the reply belong to the right conversation. Repeat with voice interrupted
by a call, large type, keyboard-only navigation and a screen reader.

## Phone, Web and windows

Keep the [existing platform decision](choir-news-exact-wimp-lens-2026-12-21.md).
Phone apps and narrow Web use one foreground stack. Wide Web starts at
840 CSS pixels. Keep search, the launcher, recent work and a reliable Back
path. A gesture always has a visible or keyboard equivalent.

- Each window owns its address, pinned revision, history, scroll anchor,
  selection, draft and focus. One playback session spans the workspace.
  Opening a second document cannot replace the first window’s contents.
- Resize against the window’s own width. Aim for 65–75 characters per
  line where space permits. Make every edge and close action reachable
  after rotation, zoom or monitor changes. Dragging a window must neither
  turn a document page nor accidentally select its contents.
- Bring a window forward without resetting it. Closing returns focus to
  the prior window. Protect unsaved work. In a narrow viewport keep the
  active window as the front page and preserve the others for return.
  Widen again without duplicating windows or restarting audio.
- A sheet needs an opaque readable surface, one focus owner and a clear
  dismissal path. No text visible through menus, launcher or player.
  Scroll the final control above the keyboard and safe area. Verify the
  bottom of charts and long messages in pixels.

**Owner decisions for the live client and rewrite.** Put Play radio at the
top of the landing page. Let the first action demonstrate the product.
Remove the three-product explanation. On the wide Autopaper front, keep
Play and Queue close to each story even when a neighboring story has a
photo. A tall In Brief column must not force an empty band under the leads.

In window mode, Simplex opens the app tray on demand. A closed tray
reserves no window space. Remove automatic tiling and its command.
Every window has a working close control, including the last window.
Closing Autoradio pauses playback and minimizes the window. Reopen it
from Simplex with the queue and position intact. Verify that closing
another app leaves playback alone and closing the last window leaves
Simplex reachable.

**Window decisions to test.** Exact 2 [uses the address as window identity](../../mobile/AutoradioLab/desk-stage.ts#L186).
Its [focus and close actions](../../mobile/AutoradioLab/members-deskstage.contract#L191)
track a foreground address, and the [background cover](../../mobile/AutoradioLab/desk-stage.contract#L130)
intercepts the first press. Keep the protection against accidental actions.
Test the following separately from frame geometry.

| Situation | Proposed result |
|---|---|
| Reopen the same pinned revision from search | Reveal its existing window and restore its reading position. A different pinned revision can open beside it. |
| Press a background window over Send or Play | First press raises only. Indicate focus clearly. The next deliberate press can act. Keyboard focus cannot remain on the covered control. |
| Close a background window while typing | Keep the active field, caret and unsent text. Closing the front window returns to the last visible one, skipping minimized windows. |
| Shrink from 840 to 839 CSS pixels while resizing, then widen | Cancel the unfinished drag. Preserve the last committed frame, clamp it to the available space and remove any resize outline. |
| Switch accounts while a workspace restore is pending | Never apply the prior account’s windows, drafts or focus to the new workspace. |

**Acceptance scene.** Open two revisions side by side. Scroll and ask in
one, resize the other, then narrow and widen the browser. Close the front
window. Check both addresses, scroll positions, draft placement and focus
at each transition. Repeat with pointer, touch and keyboard.

## Release inventory

Use this as a checklist against [the shared app](../../mobile/AutoradioLab/)
and the [Web cutover inventory](choir-news-exact-wimp-lens-2026-12-21.md).
A row describes a job to preserve. Mark missing or unverified behavior
explicitly during the baseline walk.

| Surface | Keep and test |
|---|---|
| Autopaper and reader | Front page, My edition, topics, section and article navigation, version history, sources, links, share, Listen, Add, reading position and return from nested Textures. |
| Shows and podcasts | Browse, search, follow, open a show and episode, enqueue, resume, and handle unavailable media. Preserve existing account and video controls where supported. |
| Takes and recording | Permission, record, review, discard, submit, report, block and moderation paths. Recover from interruption without accidental submission. |
| Notebook and Textures | Find, create, edit, save, reopen, preview Markdown, follow references, inspect history, publish with deliberate visibility and recover an interrupted draft. |
| Files and imports | Browse, upload, attach, import, open PDF and EPUB, resume reading and show actionable failures. Keep the source file reachable. |
| Mail | Inbox, thread, reply, compose, attachments, drafts, explicit send approval and delivery status. Preserve a draft through a layout refresh. |
| Library and computer | Keep package management and existing computer controls. Preserve Activity, Computers, Health and Live with their current access boundaries. Verify each legacy destination before retiring its route. |
| Account and setup | Public listening, onboarding, passkeys, recovery, sync, account switch, sign-out and offline return. Verify existing installations upgrade without crossing account boundaries. |
| Appearance and voice | Light, Dark, System, typography, all bundled themes, voice and model settings, playback speed and voice previews. Keep the actual materials, legible preview cards and selection state. |
| Public Web | Landing page, browser sessions, passkeys, deep links and back/forward history. Latest and pinned public articles still render as HTML with scripts disabled. |

## What belongs in a Texture

Start with an article, its interactive chart and the queue. The same
model should carry Autopaper, Notebook and Mail. The Texture describes
layout, data bindings and available actions. Shared Exact renders it.
Choir APIs enforce access, revision history and side effects. The host owns
platform audio, protected storage and the smallest necessary renderer
binding. A one-off integration needs a named missing capability and a test
for removing it. Never grant a user fork the privileges of a first-party
surface.

Local interactions such as dragging a chart are reader state. An authored
change forks the Texture on that person’s computer. Each branch has one
owner. A submission goes to the upstream author for approval. Team ownership
and a new submission product are outside this release. Retain source so a
renderer upgrade cannot strand a document.

The throwaway Studio and inbox fixture probes are disposable spikes for
isolated engineering capability questions, not a model for this spec. Their
flat mock documents, client-string ownership, fixture merge rule, mock
layout JSON and local endpoints are not Choir's canonical Texture model or a
proposed fork/inbox protocol. Do not carry them into Autoradio. Use only the
engineering lessons in [EXACT.md](../reference/EXACT.md#exact-3-experiments-for-autoradio-1);
actual product design and implementation start separately from the canonical
Texture model and this revised spec.

## Appearance and reading

The [Exact 2 theme files](../../mobile/AutoradioLab/themes/) define nine
themes. Default clears an explicit selection. It is the tenth card.
[Both defaults](../../mobile/AutoradioLab/themes.ts#L57) currently resolve
to Rothko Triad, even on a light system, as the
[tests](../../mobile/AutoradioLab/themes.test.ts#L49) require. The card
advertises both schemes. Decide which default to offer separately from
whether each palette renders correctly.

| Theme choices | Preview and selection check |
| --- | --- |
| Depth, Gzhel, Lantern, Newsprint, Signal | Switch Light, Dark and System. Change the OS appearance with System selected. Check both palettes. |
| Chrome Pastel, Rothko Daylight | Keep the light palette in a dark picker. Explain the fixed appearance. |
| Liquid Metal, Rothko Triad | Keep the dark palette in a light picker. Explain the fixed appearance. |
| Default | Show the effective theme and scheme by name. Show one selection mark. Restore the same choice on reopen. |

Render each card's background, lettering, material and swatches together
from its own resolved theme. Change the surrounding theme while looking at
a fixed-scheme card. Its contrast should survive. At large type, let badges
wrap below the name. Open the launcher, player and article menu over body
text. No underlying words should show through their controls.

The retired preview conversion at 583eee8e72 inserted
“Reading mode” above the reader and Paper. The [shared action](../../mobile/AutoradioLab/members-reading.contract#L18)
requires a non-browser reading surface. Omit the injected button on Web.
Keep ordinary clicks, text selection and links. On phone preserve the
reading position when hiding or restoring the controls. Tapping a source
must follow it without also toggling the controls. Verify a screen-reader
user can exit full screen and return to the same passage.

## When a live page changes

Labels, captions, units and computed totals that a reader must read belong in shared Exact text around a bounded plot, not only in the X3WD widget. On the physical iPhone and Moto, shared named-font text followed the reader's text size and reflowed while the 280 by 336 plot slots stayed bounded ([Port Flow](../evidence/exact3-port-texture.md#port-flow--effective-trait-and-shared-labels-around-bounded-plots)). The pinned X3WD renderer kept its internal caption and value at 11 and 22 points under a local accessibility XXXL override. Widget-emitted totals can update shared text. Before M3, add explicit accessible names and scalable text to the chosen chart binding and verify VoiceOver and TalkBack traversal, not just view frames. Do not treat a local trait override as a device-wide text test.

The integrated carrier kept the same shared Refresh/status pattern across two bounded plots and a real HTTP revision cycle on both phones ([Port Carrier](../evidence/exact3-port-texture.md#port-carrier--one-integrated-release-journey-on-both-phones)): a corrected revision mounted at the reader's saved days, a truncated frame was rejected without breaking interaction, and offline relaunch restored the saved revision and days. Treat accepted bytes, days and the revision's own sheet/control identity as one saved unit; never replace a usable revision with an unverified candidate.

Open an article beside a comparison. Set different inputs in each. While
the first control has focus, publish an extra result above the comparison.
The reader should see the new result and still be able to scroll to the
whole comparison, operate it and return to the first control. Repeat with
larger text and with the player visible. Check the bottom of each chart,
the control names and the spoken values. A correct number hidden behind
another view fails this journey.

**When the underlying data changes.** Show units, scale and a readable
summary. If the rate drops from 120 to 90 containers a day, a reader at
seven days should understand why 840 became 630 even if the line keeps
the same shape. Preserve the seven-day selection. A later offline edit
must survive reopening without a manual refresh.

**If the control itself changes.** While adjusting “Days closed”, let the
author insert a new field before it. Keep the reader's value and focus on
“Days closed” if the same field survives. Verify its spoken name, value and
range. If the author removes it, cancel the unfinished gesture and move
focus to the nearest surviving section heading. A new control in the same
position starts from its own state. It must never receive the old gesture
or announce the removed field's name. Repeat with the same article open
in another window and verify the other window keeps its place.

Use the same test for a long reply arriving above a draft in chat. Keep
the draft, selection and keyboard. Follow new text only when the reader
was already at the end. Otherwise preserve the visible passage and offer
a way to jump to the reply.

## Editing and proof loop

For each surface, record the current journey, the proposed change, what
must survive, and a failure example. Review the rough flow before writing
its replacement. Try the smallest visible change on fixture data. Compare
the same state on phone and Web, then edit this spec while the difference
is visible. Keep the [device record](../evidence/exact3-port-texture.md)
separate from design intent.

The signed-out Moto walk covers only a subset. Capture iPhone, Web and
signed-in journeys, including failed sends and account changes. Exercise
all nine bundled themes and Default at larger type. Record real touches, keyboard and
screen-reader traversal, cold restore, audio continuity, latency and memory.
K26 still requires M1 and M2 evidence and M3 acceptance before the M3.5
public switch. Polish on choir.news, then ship iOS 1.2 and Android.

### Earlier decisions to consult

- [Gzhel navigation, prompt bar and Scripta plan](autoradio-gzhel-swipe-chat-and-scripta-unification-2026-12-20.md), especially sections 3 and 4.
- [Compact composer correction](../changes/2026-12-21-autoradio-compact-chat-bar.md) supersedes opening full-screen chat on focus.
- [Unfolding documents and chat modes](../changes/2026-12-21-autoradio-unfolding-transclusion-and-chat-modes.md) and [learned reprompts](../changes/2026-12-21-k18-g2b-server-learned-reprompt.md).
- [Desktop activation and address-scoped resources](../changes/2026-12-22-exact-wimp-multi-window-activation.md) and [the wrong-window failure](../problems/exact-web-windows-slide-to-the-wrong-page-2026-12-24.md).

### Public front journey in the clean Web preview

Keep radio at the landing address. Simplex offers the front while the
listener stays signed out. Browse the latest publication order independently
of the append-only listening queue. Reading a row must keep the same player
and return to the same front position. Keep the standard article address,
and give the front its own address for reload. Use a compact player below
the front. This first step tests reading without changing radio selection.
Section navigation, ordering the queue and the desktop window model remain
separate checks against the release inventory above.

### Sections in the signed-out paper

Offer the sections in the order supplied by the front. Give each its own
reloadable address. Request the selected section from the publication API.
A section can contain stories absent from the front. Keep the front and
programme independent of this response. Back from reading restores the
section, and switching back to Front page clears the filter.

### Reader type controls

Keep the open article and player mounted when the reader changes type.
Offer smaller, default and larger text beside the article metadata. Keep
the choice across reload and appearance changes. Scale the title, body,
fallback text, quotations, list items and source excerpts together. Leave
transport and navigation controls at touch size.

Keep the selected radio speed across reload on the same device. The
preference alone must never trigger playback or an episode request.

### Choosing the next story

On each upcoming row after the first, offer Play next beside Play now.
Move only that story to the head of Playing Next. Preserve the current
audio, other rows in order, and Heard. Refresh appends behind this choice.

### From Paper to Playing Next

Let the listener choose what follows without leaving a section. Offer
Play next on an upcoming story, keeping its verified clip choice when
present. For stories outside the radio feed, identify the new item as a
summary or headline. Show the current and next positions in place.
Do not change playing or paused intent. Preserve queue order otherwise.

A missing article title may use a front or queue headline only for the
same route. Otherwise show “Untitled story”. A change on air must never
supply another story’s headline to the open reader.

Offer the same Play next action in the open article when a matching Paper
row is available. Keep the reader open, preserve the queue and radio intent
as for Paper, and return focus to Back after success. Label summaries
and headlines explicitly. This does not read the full article.

Expose a normal link to the exact public article revision. Readers can
copy it with the browser or open a separate tab without leaving radio.
Require the same route and revision, and keep unverified addresses inert.

The article footer should link to the previous published version when
the publication service supplies one. Show its number. Never infer that
every earlier version number exists. Keep the current article and player
in place when opening a published version in a separate tab.

Playing Next offers Remove for each upcoming story. Keep the remaining
order, current playback and Heard unchanged. A feed refresh in this
session must respect removal by story route even if the clip changes.
A listener may explicitly add that story again from Paper. After removal
focus the following Play now button, the preceding one at the end, or
Browse Paper when empty. Replace an empty queue heading with Browse Paper.

### Web bookmark inventory before M3.5

The December 28 audit used the Exact 2 [address reader](../../mobile/AutoradioLab/web-route.ts),
[page codec](../../mobile/AutoradioLab/desk-layout.ts), [Svelte entry](../../frontend/src/App.svelte)
and the three declared [Exact 3 routes](../../mobile/Autoradio3/app.contract).
These are acceptance cases for the future root change. No redirect or
account handoff ships with this inventory.

| Incoming address | Required destination and check |
| --- | --- |
| `/exact/`, `/exact/p/radio`, `/exact3/` | Radio. Restore the correct listener's queue without starting audio. |
| `/exact/p/paper`, `/exact3/paper` | Paper front. Preserve Exact 3 section and cursor through reload, including an empty page with a next cursor. |
| `/exact3/read?page=%2Fpub%2Ftexture%2Fstory` | Resolve that bare publication and refuse another identity. Back must return to the correct paper entry or player. |
| `/exact/pub/texture/story/v4`, `/exact/?page=/pub/texture/story/v4`, `/exact/#/pub/texture/story/v4` | Preserve version 4 even after a newer version appears. A latest-only reader cannot satisfy this case. |
| `/exact/p/mailbox`, `/exact/p/file`, `/exact/p/settings` | Inbox, root folder and settings root respectively. Verify nested paths with the intended account. No radio fallback. |
| `/exact/p/textures`, `/exact/p/shows`, `/exact/p/notebook`, `/exact/p/imported`, `/exact/p/choir-desk` | Keep each page and its nested address. These destinations are absent from the three-route client. |
| `/autopaper`, `/autopaper/story/v4` | Preserve the legacy home and versioned publication redirects, including query and fragment. |
| `/recover`, `/signin/email`, `/device`, `/account/delete` | Keep dedicated entry handling with and without trailing slash. Never forward recovery fragments to the story reader or log them. Test with disposable identities. |
| `/privacy`, `/terms`, `/support` | Open directly without a computer, with and without trailing slash. |
| `/pub/texture/…`, embeds, API and media paths | Keep the server responses and content types. A successful HTML shell response alone fails this check. |

Parse by incoming base first. Under Exact 2, a recognized fragment prefix
wins over the page query, which wins over the path. Test all ten page kinds
as paths, queries and fragments. Under Exact 3 the reader's page query is
a story route. Stripping the prefix first loses that distinction. Check
malformed escapes, history traversal, unrelated query preservation and
reload. The old codec recognizes takes and reader as kinds but its Web
address reader explicitly refuses those windows. Neither counts as a
working legacy page.

Reproduce the codec checks from mobile/AutoradioLab with
`bun test web-route.test.ts desk-layout.test.ts` (37 passed). This confirms
the old behavior only. Root desktop layout, package-contributed deep links,
authentication callbacks, media and embed responses still require live
acceptance before removing either Web client.

Read a story directly from its title in Playing Next or Heard. Keep Play
now a separate action. If the audio advances, leave the open article and
its scroll position alone. On Back, return focus to the same story by
identity even when its row moved. If the story is now on air, use the
on-air Read story button. Never substitute a different row at the old index.

In Simplex, Next narration shows the saved voice. Open it to choose from
the shared catalogue. A new selection, retry or replay takes the saved voice.
Keep an already requested briefing intact, including while loading or paused.
Changing voices never starts playback or downloads a model by itself.
Podcast excerpts keep their recorded speakers.

On Paper and in an open article with a matching Paper row, offer immediate
playback beside Play next. Name the excerpt, summary or headline. Promote
the chosen story before starting it so no intervening upcoming item is
lost. Stay on the same page and use the same focus handoff as Play next.

Match the Simplex phone tray to the Exact 2 launcher at 390 by 844.
Keep the small grab handle as an accessible dismissal control. Show the
desktop link and palette details inside Settings. Follow the first nine
destinations with the Choir Desk page, horizontal swipe and two 44-point
page controls. Preserve search and the quick strip across page turns.

For the three public shortcuts, match the Exact 2 dock tiles by address
and display title. Use the same 52-point paint height, active stripe, side
scroll and tinted brush clip. Keep 48-point mark and captioned play controls
in the persistent bar. A private page stack awaits the Texture work.

Rothko parity requires the same calculations and source masks at the same
measured size. Use PageField's ground wash and the launcher and bar Veil
seeds and rooms from AutoradioLab. Check ink coverage separately from mask
size. A square tint inside a wide or tall stamp creates a straight seam.

Exact 3 keeps Simplex at the same screen position through a tray toggle.
Use Exact 2's 10 point stack insets, bottom safe-area calculation,
12 point gap and 62 percent tray. Hide the signed-out notice when the
tray opens. Keep the mark and player usable above the scrim. Compare the actual SVG bounds as well
as paths. The viewBox uses quantized dimensions, the visible box does not.

For Rothko, use one measured radio-queue-card beneath Up next and Heard.
Paper and the article read over the page wash. Keep covered pages invisible
and inert while retaining their positions and the playing element.
