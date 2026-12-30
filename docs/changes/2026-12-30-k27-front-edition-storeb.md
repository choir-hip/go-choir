---
date: 2026-12-30
title: Store B commits and serves immutable Autopaper Front editions
class: red
---
What: The bound Paper computer can POST a Front edition to corpusd directly,
through the proxy or through the site relay. Store B checks the predecessor
and the public versions (including active route, manifest access policy, and
`has_policy` edges), then commits the edition and head together in
og_objects. The public global Front follows that edition across pages and
rechecks route, version, manifest, and policy access on every read. The Choir
Desk architecture graph includes the Store B FrontEdition stage in the live
pipeline.

Why: A chronological query can reorder editorial choices, restore deliberately
omitted stories and change revisions between pages. A delayed export must
never displace a later decision. The protected surfaces are guest identity,
the public publication graph and Front projection. The existing platform
tier and configured Paper owner both have to match. No new desk authority,
SQL schema, setting or client behavior is required.

Proof: Not proved on staging. Local PostgreSQL coverage in TestFrontEdition
exercises concurrent first commits, replay, conflicts, pinned pagination,
withdrawal and guest authority. The CI forecast is 20261230T1002Z-k27-front-edition-storeb.

Replaced: The global list uses chronological order until the first edition.
Section, opinion and internal manifest-only reads keep their existing paths.
A pre-edition chronological cursor must restart after the first commit.

Undo: Revert the change to restore chronological serving and close the export
route. The stored editions remain in Store B.
