---
date: 2026-12-22
title: WM12 Slice A2, story pictures for central entities that have no Wikidata id
class: orange
---
What: story media now also looks up, by exact label on Wikidata, a central
person, organization or place that has no Wikidata id, when the headline or
first paragraph names it by a proper name (a person needs two words; generic
nouns are refused before any request). The item's "instance of" must fit: a
person is a human; an organization or place is on a fixed list of
organization or place kinds, so an item with no kind, a novel or a taxon is
refused (so is a rarer subclass not yet listed, and any class). An acronym is
matched in its own case in the story and, up to five letters, on Wikidata
("who" is not "WHO"); two-letter ones are not looked up. A cached "none" from a
name lookup does not block a Wikidata id given later. Entities with a Wikidata id rank first
within each picture class. The candidate records the resolved id. Direct
EntityVisual calls with no entity type are unchanged, and so are the license
gate and the no-AI rule.

Why: Slice A served no picture on staging (2026-12-22 12:48Z: 0 of 30 front
stories; 7 of 13,029 entities carry a Wikidata id).

Proof: not proved on staging yet (local -race tests pass). Not measured: how
many front entities resolve. An entity whose picture the research desk already
attached by name, with no kind check, is reused as it is.

Replaced: the rule that story media never looked an entity up by name.

Undo: revert the commit. Attachments and candidate rows already written stay
until removed.
