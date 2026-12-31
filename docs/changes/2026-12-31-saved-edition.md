---
date: 2026-12-31
title: Public edition for offline reading and listening
class: orange
---
Why: A shared layout hid different data lifetimes. Web could reuse a resolved
article in memory. Standalone reads and speech could lose the body between
calls. A missing network path could leave the whole issue unavailable.

What: Share revision validation, saved text and the public edition manifest
between the Reader, Paper and the device deck. Include each current section
page, deduplicating identical versions across sections.

Replaced: Dependence on an online read for every device article.

Proof: Pending. Check cold start, mismatched identity, withdrawal, overlap,
reconnect and refusal to cache private responses.

Undo: Revert the client change and ship a replacement. Saved public content
has an isolated key prefix.

A full hundred-row fixture sent a 76,419-character cursor through the UI.
Move each work list to the stock KV store. Send just the page and row
position. Write new section pages into the inactive slot and publish the
new index only after visiting the issue. On interruption the last committed
edition stays readable. A denied or withdrawn article removes its old copy.

Run the staged platform inventory with check-mobile.sh. It compares mobile
TypeScript byte for byte and checks all three generated view contracts.
