---
date: 2026-12-23
title: delete false and duplicated desk prompt text (Jev label correction, retired intake delegation, research and management copies)
class: orange
---
What: Removed false or duplicated lines from the desk prompts.
(1) `rlm_management_runtime.yaml` no longer says a decline reason "is
recorded as a correction Jev learns from" (the labeller and label-override
writer were deleted in `b22cb0f3f`); it also no longer teaches `choir.Delegate`
as a usable intake path, matching `c7eacfe5f`'s refusal, and says so. The
`r.Labels` text, the `IntakeLabels` template field in
`runtimeprompts.RLMManagementOverlayOptions`, and its plumbing stay: old stored
`choir.capture_label` objects still populate `r.Labels`, and `intake.labels`
still gates `choir.Feed`/`choir.Decline`/`choir.Stories` and the intake block.
(2) `research.yaml` scopes the newer claim stop rule to "For a claim (not a
survey question)", so the older survey floor (8 independent sources) and the
second-outlet claim stop rule each say when they apply.
(3) Removed duplicate prose from `rlm_research_runtime.yaml` (graph-first
policy, stop rule and `adds:`/`missing:` wording), keeping the worked cell,
because `defaults/research.yaml` reaches every research run and research child
through `systemPromptForRun`. Removed duplicated filesystem/accepted-state and
engineering answering-flow statements from `defaults/management.yaml`, keeping
its unique cancellation/runtime wording, record shape, `ReportPacket` packet
shape, report prose, receipts, dependency and end-turn rules; the overlay
reaches every management desk run.
(4) The conductor is unchanged: no production path runs it with a model (the
prompt bar's `CompletePromptBarDecision` records a completed decision run
without activation; its registry is empty and coagent reconcile refuses the
front door).

Why: `docs/changes/2026-12-23-k9-wm11-delete-legacy-intake-routers.md` left
stale Jev-label and delegation text in management's prompt; the survey 8-source
floor and the newer second-outlet stop rule contradicted each other for a
survey; and the same rules were sent twice in the research and management
system prompts. No new rule: only deletions, two scoping clauses already
implied by the two rules, and truthful retired-verb wording.

Proof: `GOFLAGS=-mod=mod go test -race -count=1 ./internal/runtimeprompts
./internal/promptstore` and targeted agentcore prompt tests with `-race` pass;
new `TestDeskPromptsNameOnlyTheReceivingDesksChoirVerbs` fails if a prompt
names a `choir.<Verb>` the receiving desk's `SurfaceNames` lacks.
`TestManagementOverlayDoesNotTeachDelegateIntake` and the extended
`TestRLMManagementOverlayRoutesFreshCapturesThroughCaptureRouter` pin the
removed false text. Rendered `systemPromptForRun` bytes before -> after:
research 33,147 -> 32,096; management (intake.labels off) 26,753 -> 26,046;
management (on) 28,490 -> 26,806; management_task 11,437 -> 11,437;
engineering 35,842 -> 35,842; texture 15,801 -> 15,801; conductor 3,694 ->
3,694. Not proved on staging: prompt text only, this lane does not deploy;
lane CI settles the claim.

Replaced: The false Jev correction sentence; stale `choir.Delegate` intake
instructions; duplicated research graph-first/stop/`adds:`/`missing:` prose in
the overlay; duplicated management filesystem/answering-flow text in the role
prompt; the old overlay test expectations.

Undo: revert the commit.

After review (Claude Sonnet 5.6, CLEAR): Management's import and bare-expression notes were not duplicates and are back, as is the statement that an early final Report is refused. A computer whose owner overrides the research prompt no longer gets the graph-first and stop rules from the overlay.

After the second review: Management no longer reads that a story it opens "asks the owner" at publication. Work marked publish-auto never does; it is refused when the disclosure rule does not clear it (`publishAutoWork`, `internal/agentcore/disclosure_gate.go`). The two lists of what it may do with an unrouted capture now agree.
