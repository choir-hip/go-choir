# A held story is rewritten without knowing it was held (2026-12-24)

**Problem.** When the publish check holds a story's version, the reason goes
into the result of the turn that wrote it (`publish_held`), and that run then
ends. The next run on the story starts from a frame that shows the document and
the citations the last Write dropped, but not that the version was held or why.
Texture's prompt says a story "publishes every revision".

**Evidence.** Paper console, 12:14Z to 15:14Z on 2026-12-24, `story publish:`
lines: 28 stories reached the check and 17 versions were held, 16 of them for
citing fewer than two outlets. A held version was followed by another version of
the same story 7 times; 1 of those 7 published. Story `76ef1271` published v2
citing two outlets; v3 dropped one citation and cited one outlet; v4 and v5, each
written by a new run, were held for the same reason within 90 seconds. All three
stories that published and were then held (`76ef1271`, `f5659efb`, `d7bc7001`)
dropped citations in the first version that was held.

**Belief.** The writer does not repair the hold because nothing tells it. From
the code: `publish_held` is set only in `commitTextureWrite`'s result, and
`texturewrite.Frame` had no field for it. The runs' own texts were not read.

**Fix.** The frame says that the publish check holds the head version, and why
(`heldHeadReason`, `internal/agentcore/texture_frame.go`).

**Remaining error.** Some stories have no second outlet to cite; for them the
frame can only ask Texture not to restate the story. Why the later version dropped a citation
in the first place, and what starts each new run on a held story, are not
explained. A version stopped at the disclosure gate or by a failed publish is not
named in the frame.
