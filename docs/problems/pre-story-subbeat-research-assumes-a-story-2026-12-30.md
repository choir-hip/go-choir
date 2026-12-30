# Pre-story subbeat research assumes a story already exists

Standing: undecided | kind: exists | settled-by: local pre-story research worker tests

K27 supplies verified capture evidence to persistent Research desks keyed by
subbeat before any Texture story exists. Today a Research desk is only
`research:<doc>`: its wake loads the story document for a trajectory,
`research_digest.go` builds the story digest from that document's conversation,
the first-turn prompt says the records come from Texture and tells the desk to
`ReportPacket("texture")`, and the corpus brief derives its conversation from
`texture:<channelID>`. A Capture Router assignment to research cannot start,
cannot be briefed, and would have nowhere authorized to return a recommendation.

Evidence: `internal/agentcore/inbox_records.go` (`WakeRecordsInbox`,
`researchInboxPrompt`), `research_brief.go` (`researchBriefOpeningCore`,
conversation from `DocumentInbox`), `research_digest.go`
(`researchDigestOpening`), `address_resolver.go` (no host inbox class).

Fail if a pre-story subbeat assignment does not wake a persistent subbeat
research run without a story document; if the run reads or requires a Texture
document; if the corpus brief omits the assigned question or verified capture
ids; if the prompt sends the desk to open/feed a story or report to Texture; if
a subbeat desk can address any inbox other than its scoped host reply inbox; if
a final reply is accepted without a typed recommendation matching the exact
assignment and sourced claims; or if legacy `research:<doc>` story research
changes behavior, grants, or its digest.
