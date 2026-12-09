---
date: 2026-12-09
title: the model catalogue knows the owner's models (Muse Ember 1.1, Flint Latest, Inkling 2 Mini)
class: red
---
What: station N15. The compiled catalogue and price table gain `openrouter` `meta/muse-ember-1.1:free`, `openrouter` `~recursive/flint-latest:free` (an alias the vendor's list gives with the tilde; today `recursive/flint-v1.1`) and `synthetic` `hf:thinkingmachines/Inkling-2-Mini` (context 1,024,000, output 65,536 from Synthetic's public models endpoint, list price $0.08 in, $0.02 cached, $0.40 out per million, an estimate on the subscription route), so a policy file can name them and `choir paper policy verify` can serve them. Two request rules follow from the listings: OpenRouter's tool choice for Muse Ember is only "auto" (both upstreams refuse required and a named function) and none for Flint (no tool_choice listed), and Synthetic's reasoning effort for Inkling 2 Mini is one of low, medium, xhigh (the only advertised values). No pool, order, cap or server setting changed; the compiled default policy text and every compiled pool hash the same as before (test). `recursive/flint-v1.0:free` stays catalogued, marked dead (404 on 495 of 495 calls), because a compiled pool still names it; a stored policy naming a removed id would be dropped from its pool with a diagnostic, or its pin remapped to the default pool. The gateway's model lists did not change: the request's model selects the model and the list only seeds the provider.

Why: the owner (2026-12-09) chose "free models first, then luna, then synthentic", Inkling 2 Mini for Synthetic, Muse Ember 1.1 and Flint Latest on OpenRouter; the policy validator refuses any model the catalogue lacks, so none could be written into the paper's policy.

Proof: catalogue only; no model call made; each model is unproved until `choir paper policy verify` runs with it in a policy. Targeted tests (modelcatalog, llmcost, modelpolicy, provider, gateway, provideriface, toolregistry, cmd/choir) pass in the lane; the provider test did not compile before the effort function existed. Unproved: that Synthetic accepts the efforts we send for Inkling, that OpenRouter's free upstreams accept `reasoning_effort` for Flint, cache reporting for Inkling, and the free tier's daily allowance against about 22,000 calls a day. See docs/reference/OPENROUTER-FREE-AND-SYNTHETIC.md.

Replaced: nothing; the three ids could not be named before.

Undo: revert this commit; a policy that names them is then refused at write and dropped at load, so remove them from any policy first.
