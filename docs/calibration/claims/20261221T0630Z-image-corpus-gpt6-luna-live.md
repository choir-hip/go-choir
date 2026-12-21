---
id: 20261221T0630Z-image-corpus-gpt6-luna-live
recorded: 2026-12-21T06:30Z
who: lead
kind: landing
p: 0.90
settle_by: 2026-12-22T06:30Z
evidence_source: Node B graph DB query showing image_corpus_items count > 0 and image_attachments status = 'ready' for newly published stories served by chatgpt/gpt-6-luna after staging deploy, with 0 new distribution_draft rows in image_attachments for texture-story publishes
status: open
---
After deploying the multi-provider image pool configured to `chatgpt/gpt-6-luna` (medium) and the `corpusd` publish-draft coordination and carryover fix, Node B generates and stores real `ready` images in `image_corpus_items` and `image_attachments` without generating duplicate `distribution_draft` images for published Autopaper stories.
