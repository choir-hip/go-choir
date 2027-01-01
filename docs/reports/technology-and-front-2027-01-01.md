# How a Culture story came second on Front

I wrote this on Friday, January first, twenty twenty-seven. It covers eight hours of Autopaper work ending just after eleven in the morning, Eastern time.

Stories are reaching readers faster, but Technology gave its strongest endorsement to a story about a change of presenters.

Your screenshots caught the most useful example of what still needs work. I checked the edition you saw. The Technology desk put the story first. The reader called it Culture. Both screens faithfully showed information the paper had published about the same story. The disagreement matters beyond that one page. When I checked the front page, the same story was second.

I would keep the design where Front combines judgments from the desks and links directly to current stories. I would change what counts as a judgment. Right now the Technology desk can put an item first and give it the maximum possible score without explaining why it belongs there. The first thing I would ask an editor to do is defend that choice against the best alternative it passed over.

## What changed this morning

Early this morning a story could be ready to publish and still spend half a minute waiting for a score. The scoring code was waiting for a much larger picture of the world to load. The request could time out first. The team shortened the time spent holding a shared lock and let the publisher read the records it needed directly. The prior boot had recorded thirty-two failed requests. The next observation window had none.

That exposed a second delay. A story could go live before its supporting material had finished processing. In that gap the paper could lose the writer’s forecast of how much further reporting to expect. The latest release recovers subject names from cited material and lets Front read a score directly from the verified story. A story about Greece’s social media rules reached first place within about seventy seconds of publication during the morning check.

At my check the paper had published 196 new stories in the preceding day. The model reused about eighty-nine percent of its input from cache. Those are full-day figures. We still need to compare the work spent on the same set of incoming stories. And publication remains uneven. The newest story on Front was about twenty minutes old, yet the stale publishing alert was still open. The morning recovery was real. I cannot call it sustained.

## What the screenshots exposed

The story is about who will run a Brazilian aviation channel after its creator’s death. Near the end, the widow says the team plans to use artificial intelligence to continue his voice. That could lead to a technology story about consent or how the voice was made. This article barely explores it. I found no explanation in the desk’s published summary of why this angle deserved the lead. I cannot tell whether the mention caused the selection.

The desk gave the story a score of one. The article’s own forecast was about zero point four three. Those numbers can reasonably differ. What surprised me was the rest of the list. Every one of the thirty scores fell exactly two and a half percentage points per place. Knowing the position told me the score perfectly. Front then divided the weighted score by position. The same preference counted twice.

The desk also said it had made no nomination to Front. Front can still select a story from the category list. That independence keeps the paper moving when an editor goes quiet. It also means a weak local choice can travel very quickly.

## What I would settle next

First, can the desk explain why the central development belongs on its beat? I would allow a second beat when the article supports a distinct angle. Three of the thirty Technology selections lacked a technology tag. I would review those three before deciding whether the tags or the desk were wrong.

Second, what should a strong score predict? Keep importance as the editorial aim. Ask how much independent reporting will follow, what material updates to expect and which specific claims will resolve. Record whether another desk picked up the story separately. A desk that automatically promotes the highest ranked item cannot then use that promotion as independent proof it chose well.

Third, can an editor change the program without briefly replacing its output with a handpicked list? The morning review saw a six-story Front followed seconds later by thirty stories. Both publication paths should evaluate the same policy. Independent category updates, feedback to lower desks and the next round of work on which sources to follow still need proof. Personal editions can wait.

If you have one minute, look at the first Technology story beside the security patch in thirteenth place. Ask what each changes for a technology reader. That is the comparison I would replay before changing any weights.

## Names and receipts

- Window from 08:15 to 16:15 UTC on 2027-01-01. Main da959467b1. Staging and Paper 412e763c7d39.
- Lock and cache work 894707c8fb03. Cold revision reads 89a6b77d2b9e. Manifest scoring 412e763c7d39. Deploy runs 53118696859, 53124595028 and 53132665414.
- Technology v25, decision beat-technology-ed9d16bfc663c8119186bef6. Story pub-8e27a707e0db03fa1c7cf2a296cd3115 v6. Front pub-bfbaf3187149df5c9fcd964b96f6c25d-v139.
- Live checks used scripts/check-live-paper-health and scripts/status-paper-throughput --boot. The latter uses 24 hours for database and gateway counts.
- Code in mobile/Autoradio3/reader-nav.ts, internal/platform/desk_ranking_inputs.go and internal/deskprogram/desk.contract. Mission in docs/definitions/choir-persistent-newsroom-2026-12-27.md.
