---
date: 2026-12-24
title: the capture router searches for untitled posts
class: orange
---
What: An event whose public captures have no title is searched with the opening
words of a post: at most 160 characters, without hashtags, up to the first
link that follows them; a link that comes first is skipped. A title is still used first. The text passes the same verified-public
check as a title. An event with neither title nor words is parked for its
current membership; a new member is routed again.

Why: such events were never searched and were queued again on every flush
([record](../problems/untitled-posts-are-never-searched-and-retried-for-ever-2026-12-24.md)).

Proof: on the Paper, in the two hours from 13:31Z on 2026-12-24, no event was
refused for want of a title and 66 searches finished. Local tests
(`internal/agentcore/capture_router_untitled_test.go`) fail on the old
behaviour. The live measure is claim
`20261224T1035Z-paper-stops-retrying-untitled-searches`.

Limits: only a link that starts with http:// or https:// is recognised. Text
with no letters, such as digits or emoji, counts as no words. The prior still counts an event without a headline as less promising.
An event whose members are all tentative is still retried. More searches are
made, one per event as before.

Replaced: the retry of an event that has no title.

Undo: `git revert`. Parked events stay parked until their membership changes.
