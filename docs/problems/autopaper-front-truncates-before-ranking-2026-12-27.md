# Autopaper cuts candidates before comparing prominence

The signed-out Exact 2 front can omit the strongest story in a response.
At a4152a5546, [paper.ts](../../mobile/AutoradioLab/paper.ts) asks for
LIST_LIMIT (100), takes the first FRONT_LIMIT (60) in server order, then
passes that subset to compose. The server pages by update time. Neither
ranking all publications offline nor ranking the 100 returned stories
reproduces this first screen.

## Reproduce

Run in mobile/AutoradioLab with the repository's Bun test preloads.
Use parseStory and rankStories from paper-model.ts and composeFront from
paper.ts. Generate 100 stories numbered 0 through 99 with distinct routes
r0 through r99, titles Story 0 through Story 99, four sources, 900 words
and updated_at one second apart starting at 2026-12-27T00:00:00Z descending.
Set prominence to 0.05 except for one 1.0. Compose FRONT at width 390 with
that fixed clock, empty picks and live sections, null category, ready status
and empty message.

| Position of 1.0 (one-based) | Full rank leader | First rendered route | Strongest present |
|---|---|---|---|
| 60 | r59 | r59 | yes |
| 61 | r60 | r0 | no |
| 100 | r99 | r0 | no |

These local diagnostic observations used the actual shared client functions.
No production attribution or calibrated prediction follows. They say nothing
about stories outside the response, beat labeling or event identity.

## Rewrite criterion

Compare all eligible candidates in the fetched page before applying the
display limit. Test both sides of the boundary, equal scores, missing scores,
explicit zero, duplicate routes and fresh unscored input. Preserve the
separate My edition, section and Magazine paths. Compare the final rendered
route list as well as the scores. Record the server candidate window when
judging front quality. A whole-corpus ranking requires separate server work.
