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

The live front and category responses use no-store. Use those responses only
to discover versioned routes during the session. Build saved headlines and
summaries from public, cacheable version responses. Keep the previous index
on a temporary article failure. Reject wildcard variance, cookies and zero
freshness. Reload saved resources on retry while connectivity is absent.
Stage stock storage sources from the checked pin at build time.

A live in-memory run read 49 responses across the front, ten sections and
38 unique articles. All 38 produced narration longer than their summaries.
On a Moto test build a cold launch with Wi-Fi off and airplane mode on
showed the correct offline lead and the player reached ten seconds with
73 seconds remaining. The subsequent retry and cache directive changes
still require verification on the combined build.

A second disconnected Moto launch showed 0:26 elapsed with 0:57 remaining
on the same story. Reader showed the article paragraphs. Saved paper showed
a different second story on World from the front. Wi-Fi was restored.

Review found that interruption after one rejected response could leave a
broken reference in the old index. Keep article bodies in the same alternate
slot as section pages. Retire the old slot only after publishing the new
index. An interrupted save therefore leaves the previous offline snapshot,
including any since-withdrawn version, until a complete refresh. Treat 408
and 425 as temporary. Preserve advertised labels and encode nested section
keys. Skip live clip discovery offline. Failed saves can be retried from
Radio or by refreshing Paper. Ten cache tests pass.

Review identified a second interruption case. A step can complete while
Paper refreshes, temporarily clearing the front key. Keep the cursor on the
single in-flight job. Resume only if the front matches, otherwise begin a
fresh plan. The unversioned article keys were confined to development
builds and never distributed. No migration from the prototype.
