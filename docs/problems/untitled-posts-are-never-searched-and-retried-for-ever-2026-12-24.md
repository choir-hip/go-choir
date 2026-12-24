# Untitled posts are never searched and are retried for ever (2026-12-24)

Status: fix deployed (`14985165c`, 13:11Z on 2026-12-24); its effect is not measured yet.
Mutation class: orange.

## Problem

The capture router searches for a second outlet with the event's headline or a
member's title. A Mastodon or Bluesky post has text and no title, so there was
no query. The router treated that as a passing failure and queued the event
again on every flush.

## Evidence

The Paper's two newest console logs, 2026-12-24 09:28Z to 10:18Z: 360 lines
"not dispatched: no verified public capture title for corroboration search
query", from 14 events, up to 28 lines each. The logs name a capture for 11 of
the 14; corpusd returned all 11 as public social posts with text and a null
title. Among them were posts of the Kyiv Independent and Ukrainska Pravda about
the Christmas ceasefire. The other three were not read.

The stored text of a post can hold a link with spaces inside it
("https://www. standard.co.uk/..."), so the text is not a usable query as it is.

## Belief

These events were the kind the search exists for: the Paper's learned rate of a
search finding another outlet was 0.93 at the time. How often a post's opening
words find one is not known.

## Fix

A query from the post's opening words, behind the same public check, and a park
for the current membership when there are no words.
