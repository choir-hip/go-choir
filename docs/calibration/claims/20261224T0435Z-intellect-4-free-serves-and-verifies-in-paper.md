---
id: 20261224T0435Z-intellect-4-free-serves-and-verifies-in-paper
recorded: 2026-12-24T04:35Z
who: orchestrator (gemini-4-neon)
kind: landing
p: 0.80
settle_by: 2026-12-24T12:00Z
evidence_source: after staging deploy of this commit, output of `go run -mod=mod ./cmd/choir paper policy set` + `choir paper policy verify` + Node B gateway journal showing `prime-intellect/intellect-4:free` serving (or tripping OpenRouter daily free-model quota cleanly to `chatgpt/gpt-6-luna`) and `scripts/check-live-paper-health` exiting 0
status: open
---
After deploying the catalogue/provider/pricing swap to staging and updating Paper's `System/model-policy.toml` to replace `opencode-go/subq-savant-1.4-free` with `openrouter/prime-intellect/intellect-4:free`: (1) `choir paper policy set` accepts the updated file with zero `policy_error` diagnostics and zero references to `subq-savant-1.4-free`, (2) `choir paper policy verify` succeeds with a live response (either served by `prime-intellect/intellect-4:free` or failing over cleanly to `chatgpt/gpt-6-luna` if OpenRouter's daily free quota is already spent, with zero HTTP 400 effort/tool_choice errors), and (3) `scripts/check-live-paper-health` exits 0.
