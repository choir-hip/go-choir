---
date: 2027-01-01
title: Shorter Texture edit lock, cold prominence point reads and cached open conversations
class: orange
---
What: Texture releases the edit lock after emitting the committed revision.
Cold prominence checks use the latest 50 scoped revisions, the current head
and the turn key. They verify settlement and supersession slots and any
external superseding event. Capture waits up to 250 ms for optional concepts.
Open-round readers share one decoded load per owner and computer, then track
committed head changes in memory.

Why: Paper profiles on d48e5ca5215c showed workers waiting minutes for
historical data. The open-head index matched all 4,661 compressed rows
checked. See the [problem record](../problems/texture-edit-mu-prominence-scan-and-compressed-conv-heads-2027-01-01.md).

Proof: Not proved on Paper. Claim 20270101T0840Z-texture-mu-prominence-open-conv-cache
requires live profiles, boot logs and a publication within fifteen minutes.

Replaced: Removed conversation_head.open.v1 validation and lookup. New heads
stay plain. Existing compressed bodies remain readable. The author query
remains a fallback when scoped history is unavailable. A cold first read
still materializes all heads in the scope.

Undo: Revert the commit. The cache is disposable and no canonical rows
or schema need conversion.
