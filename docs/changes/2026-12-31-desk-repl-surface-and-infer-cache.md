---
date: 2026-12-31
title: Newsroom REPL cards and Infer cache keys
class: orange
---
What: Give Beat, Front and Capture generated cards, refresh Research and Texture guidance and key text Infer requests by desk and system prefix.

Why: The supplied Paper trace review (1,129 calls, January 1 02:21–04:22 UTC) reported wrong result counts for ReadDoc and Help and wrong argument types for image calls. Missing signatures may contribute to extra turns. Infer sent no cache key.

Proof: Uncached local race suites passed for yaegikernel, toolregistry,
runtimeprompts and targeted agentcore tests. TestMethodEvalPure skipped
its release evaluator step because CHOIR_RANK_BINARY was unset. The desk
protocol check passed without a lock change. Changes in live turn counts
and provider cache hits remain unmeasured.

Replaced: Empty newsroom surfaces, older card selections and unkeyed text inference.

Undo: Revert this change.

## Failure list

- A card is missing, names an unavailable verb or loses Texture's edit grammar.
- Result counts or image argument types remain unclear and independent reads still take separate turns.
- Generated prefixes vary across runs or exceed prompt budgets.
- Infer keys vary by invocation, collide across desks or schemas, or disclose raw identifiers.
- The desk protocol changes despite unchanged callable methods.

## Scope

The cards use the worker's existing exports. Research has ReadStory and
RelatedStories. SearchStories, SaveMethod and ReadMethod have no export.
Beat and Front lack broker methods and corpus reads. Capture has Records
and ReportPacket but lacks ReadDeskCast and broker methods. Texture has
Write for stories. WriteV2 belongs to Beat and Front. The story edit
grammar remains in the prompt and detailed async search help stays in
Research's Help.

Text Infer keeps its invocation conversation ID. The cache scope hashes
owner, computer and execution agent, falling back to the run record's
agent when needed. Without either agent it sends no key. The prefix hash
covers the system text including any schema. This changes no grants,
provider selection, System 1 routing or canonical writes.

## Default system prompt bytes

Measured with the same test runtime and run records against 4cefe53621
and this change. These exclude the separate assignment and context turns.

| Desk | Before | After |
| --- | ---: | ---: |
| Beat | 1,369 | 2,422 |
| Front | 1,381 | 2,544 |
| Capture | 1,575 | 2,215 |
| Research | 31,859 | 20,909 |
| Texture | 15,562 | 15,418 |
| Management (default labels) | 26,161 | 25,951 |
| Management task | 11,375 | 11,165 |
| Engineering | 35,842 | 35,632 |
