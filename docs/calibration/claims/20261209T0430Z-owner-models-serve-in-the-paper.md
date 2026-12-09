---
id: 20261209T0430Z-owner-models-serve-in-the-paper
recorded: 2026-12-09T04:30Z
who: builder-n15
kind: deployed-proof
p: 0.575
settle_by: 2026-12-12T00:00Z
evidence_source: after deploy, the output of choir paper policy verify for a role whose pool leads with each new model, read from the command and the gateway journal
status: open
---
After the catalogue entries deploy, and the paper's policy file names each new
model as the lead of a role's pool, `choir paper policy verify` returns that
model as the SERVING model (not a fallback member) for that role. Per model:
`openrouter/meta/muse-ember-1.1:free` 0.65 (listed free, tools and
tool_choice auto, a gateway key present and working per M9; risk: the daily
free allowance and the data-policy toggle); `openrouter/~recursive/flint-latest:free`
0.55 (alias, no tool_choice or reasoning_effort listed and neither sent; risk: the
alias target changing under us); `synthetic/hf:thinkingmachines/Inkling-2-Mini`
0.6 (listed always on and included; risk: the effort values, the Beta status,
a credential check); `opencode-go/subq-savant-1.4-free` 0.5 (listed free and in the public Go list, but the Responses wire and its tool loop are untried here, and the account terms may refuse). The claim's p is the mean of the four, 0.575.

False if any of the three is not the serving model on its verify run.
