---
date: 2026-12-05
title: the placement schema step creates the site guests table on an existing database
class: red
---
What: `placement.Store.EnsureSchema` now reads the catalog for every object its schema text creates (the `site_guests` table and its index were missing from that read), so an existing control database gets the table.
Why: Node B's control database never had `site_guests`; the abandon of the stuck drill move was refused with "relation site_guests does not exist", and a move's bind step would have failed the same way. Record: docs/problems/the-site-guests-table-was-never-created-on-node-b-2026-12-05.md.
Proof: a new test drops the table and its index and runs the schema step; it failed before and passes now. Not proved on staging until the table is seen there.
Replaced: a catalog read of three of the five objects.
Undo: revert this commit; the table, once created, stays and harms nothing.
