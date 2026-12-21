---
id: 20261221T0630Z-image-corpus-gpt6-luna-live
recorded: 2026-12-21T06:30Z
who: lead
kind: landing
p: 0.90
settle_by: 2026-12-22T06:30Z
evidence_source: Node B graph DB query showing image_corpus_items count > 0 and image_attachments status = 'ready' for newly published stories served by chatgpt/gpt-6-luna after staging deploy, with 0 new distribution_draft rows in image_attachments for texture-story publishes
status: settled
settled: 2026-12-21T07:20Z
outcome: true
evidence: Main CI 50747615662 deployed 7a8b55388 to Node B (gateway logged image generation pool active: [chatgpt/gpt-6-luna]); Node B graph DB recorded image_corpus_items=1 (img-90730fbb296f8d326e3a9bd81ec676ec3d37fbafd6763ed60b431f051fe7a03f, provider=chatgpt, model=gpt-6-luna, 1536x1024, 3156558 bytes, duration_ms=40801) and image_attachments status=ready publication_version=1 with 0 distribution_draft rows and 0 failures
brier: 0.01
---
After deploying the multi-provider image pool configured to `chatgpt/gpt-6-luna` (medium) and the `corpusd` publish-draft coordination and carryover fix, Node B generates and stores real `ready` images in `image_corpus_items` and `image_attachments` without generating duplicate `distribution_draft` images for published Autopaper stories.
