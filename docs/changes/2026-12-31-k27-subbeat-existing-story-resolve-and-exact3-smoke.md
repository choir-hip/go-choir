---
date: 2026-12-31
title: Resolve publication_id and route story targets for Research action existing
class: orange
---
What: Added Runtime.resolveLiveStoryTarget in internal/agentcore/research_subbeat.go so a Research subbeat's final recommendation with action "existing" accepts a live story doc_id (fast path), a pub-... publication id from the tri-modal Related stories digest, or a /pub/texture/... route. Publication ids and routes resolve through the bounded local story index and, when the story is outside the 168h window or only named by route, through the published-story reader with a 2s timeout; the reader response now exposes source_doc_id (internal/platform/published_story.go, internal/researchtools/published_story.go) so older live local stories resolve. Every resolved candidate is still verified fail-closed by verifyLiveStoryTarget (same owner/computer scope, unarchived, TrajectoryKindStory) before the normalized recommendation is committed and fed. bindResearchSubbeatReply and feedStoryFromSubbeatResearch both use the resolver, and the subbeat inbox prompt plus digest instruction now state that story_id accepts doc_id (preferred), publication_id, or /pub/texture/... route.

Why: Live Paper traces at 2026-12-31 14:34:44Z showed subbeat Research holding because action "existing" rejected a pub-... publication id from the Related stories digest that choir.ReadStory confirmed covers the same incident, forcing duplicate/hold outcomes.

Proof: Local uncached race-enabled tests `nix develop -c go test -race -count=1 ./internal/agentcore -run 'TestSubbeatResearchExisting|TestSubbeatResearch|TestResearchSubbeat|TestRelatedStories|TestPublishedStory'` (covering pub-id normalization/feed, route resolution through PublishedStoryReader for a story older than the 168h index, and fail-closed archived/foreign/unknown/non-story publication targets) and `nix develop -c go test -count=1 ./internal/researchtools ./internal/platform -run PublishedStory`. Staging deploy proof remains open until the lane lands and deploys.

Replaced: verifyLiveStoryTarget called directly on recommendation.StoryID / rec.StoryID, which only accepted raw doc_id UUIDs.

Undo: Revert the commit; no schema or data migration is involved.
