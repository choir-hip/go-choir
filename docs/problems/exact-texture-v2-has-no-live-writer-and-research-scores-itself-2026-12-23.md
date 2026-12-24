# Exact Textures have no live v2 writer, and Research scores its own work

Date: 2026-12-23. Missions: K19, K24, K9. Code read at `80a71f85e`.

## 1. Nothing in production writes `choir.texture_doc.v2`

**Problem.** K19 T5 is recorded as landed, but no beat runs, so K24 starts
with no live v2 output to build on.

**Evidence.** `ProduceBeatIndexAt` and `ProduceBeatIndex`
(`internal/agentcore/wm_beat_rlm.go`) have no caller outside tests. No
production code that starts a `front` or `beat` run was found, and the Paper
console shows no beat cells from 2026-12-23 22:45 to 2026-12-24 01:44.
`WriteV2` is held only by `front` and `beat`
(`internal/deskmanifest/manifest.go`), and its reducer refuses any document
that is not a beat index. `deskSurfacePrompt` gives those two desks no verb
list. Choir Desk is not a registered desk and has no write path.

**Belief.** A story cannot move to v2 by a prompt change. Ordinary revision
paths and publication decode v1 only.

**Remaining error.** How speech, mail, search and Kobo treat a v2 body was
not traced.

## 2. Research marks its own outcome

**Problem.** The Research-gap forecast learns from an outcome that Research
itself decides, against rule 1 of the [learning engine](../learning-engine.md).

**Evidence.** `recordResearchOutcome`
(`internal/agentcore/research_gap_learning.go`) records `supported` and
success when Research's own packet holds at least one claim. The result feeds
the next forecast and the track record shown to Texture and Research.

**Belief.** The posterior measures whether Research reported something, not
whether the story used it. A better witness is Texture's next committed
revision: does it cite a source this packet brought?

**Remaining error.** The live agreement between the two measures is unmeasured.
Citation by Texture is independent of Research but is not a reader outcome.

## 3. The most common cell failure cannot be read

**Problem.** Prompts and verbs cannot be fixed from evidence, because the
reason for a compile failure is not in any reading the lead can reach.

**Evidence.** Paper console, the same three hours, `runtime: cell` lines:

| Desk | Cells | Compile failures | Reducer refusals |
| --- | --- | --- | --- |
| Texture | 821 | 106 (13%) | 15 |
| Management | 189 | 27 (14%) | 8 |
| Research | 65 | 11 (17%) | 0 |

The line carries the class only. The text is in the owner-scoped run ledger.

**Belief.** A small set of fixed reason codes on the line would separate a
wrong verb or argument from an ordinary Go mistake, with no cell source leaked.

**Remaining error.** The mix of reasons is unknown until such a line is live.

## 4. v2 cannot hold a citation Write has checked

**Problem.** `ValidateV2` refuses `quote_tier` and `ref.span` on a `source_ref`,
and v1 Write sets them on the citations it checks.

**Evidence.** `proseAttrs` and `checkProseAttrValue`
(`internal/texturedoc/v2_validate.go`), `citation`
(`internal/texturewrite/apply.go`), and
`TestV2NewCitationIsRefusedForTierAndSpan`.

**Belief.** The v2 attribute list was copied from fixtures that lack both.

**Repair (2026-12-23, in a lane, not yet landed or proved on staging).** Lock
2.1.0 accepts both, typed and bounded, and `texturewrite.Base` refuses a v2
body. The web and phone readers were checked: they show the quoted words and
take no verdict from the tier. The evidence above is of the code before the
repair; its test is now `TestV2NewCitationCarriesTierAndSpan`.

**Remaining error.** No count of stored revisions that carry them.

## Order of work

1. Reason codes on the cell line.
2. Remove prompt text that names retired intake labels, and repeated or
   conflicting Research rules.
3. Typed v2 builders and block edits.
4. A private v2 note through the Texture custodian.
5. Research outcomes scored by Texture's citations.
6. v2 story readers and publication, after 4.

Starting beats is not needed for K24 S1 and waits.
