# E. Evaluation: how we would know a tuned model is better, and the smallest first experiment

Appendix to [the post-training research report](README.md). One researcher's page, kept as written on 2026-12-08 apart from path clean-up; the report's synthesis is the lead's. Every vendor fact carries its own status and URL.

Researcher E, 2026-12-08. Read-only. Nothing run, nothing downloaded, no account used. Repo read at the lane `posttraining-research` (origin/main). Web facts were read today through WebFetch/WebSearch; WebFetch summarises pages with a small model, so "quote" below means the sentence as the tool returned it, and anything load-bearing should be re-read by a person before money moves.

## 1. Answer in ten lines

1. The repo already has the pieces of a deterministic, offline grader for desk-cell programs: `yaegikernel.NewSession` + `Session.Eval` + `ChoirScope.BindCell().End()` (the staged intents) + typed failure kinds (`DiagCompile`, `DiagRuntime`, `DiagPanic`, `DiagTimeout`) + the reducer's pre-commit check `validateCellIntents`. Tests such as `internal/yaegikernel/tray_replay_test.go` and `calibration_cell_test.go` already do this with fixtures. No eval or replay harness for model-written cells exists; I found none (grep of internal/ and scripts/).
2. Recorded turns cannot be replayed whole. The tape keeps the cell source and output (14-day retention) but not the prompt the model saw (`docs/reference/TRACE-RUN.md`: "request-side rows are live-only"). A held-out set therefore has to be fixtures (small frame, canned broker, expected intents), not raw replays. Real frames run to megabytes (`frame_window.go`: 4 MiB frame) while the free Tinker tier has a 64K-token context.
3. Sample once, grade offline: sampling needs Tinker; grading is a local Go test run that needs no model and gives the same answer every time. Tinker's own eval hooks (`SamplingClientEvaluator`, `BenchmarkConfig.grade_fn`) and Inspect AI (custom scorer, custom `ModelAPI`) can both front it, but neither is required.
4. Metric ladder for harness code, in order of trust: parses, passes the import allowlist, compiles under Yaegi, runs without error, stages exactly the expected intents (the accepted outcome), is accepted by the reducer in a committed turn. Only the last two mean anything; the first four are floors that a trivial cell can pass.
5. Style: the owner's blind pairwise judgement is the only settling outcome. 50 pairs need 32 wins for p<=0.05 one-sided and detect a true 70% preference with 86% power; 20 pairs cannot detect anything under 75%. LLM judges and stylometric classifiers screen, they never settle.
6. Corpus knowledge: the honest baseline is the untuned model with retrieval, with the same question set. Published evidence (Ovadia 2023, Gekhman 2024) says retrieval beats fine-tuning on new facts and that learned new facts raise hallucination. Score abstention explicitly or the set teaches guessing (Kalai 2025).
7. Every evaluation is tied to a ledger claim entered before training, with an outcome the author cannot write (a grader output produced from a frozen, hashed eval file by a job the author does not control, plus the owner's verdict on samples). Draft entries are in Appendix A.
8. First experiment I would run: H1, harness cells, 400 training examples, 3 epochs = 3.96M training tokens per run, about $2.9 per run at the listed Qwen3.5-4B price ($0.737 per million train tokens, 2026-12-08), about $10 for three runs plus evals. The free SKU (listed at $0.00, 64K context, rate limited) would make it $0 if A confirms access.
9. What H1 would not prove: that a model of 2 GB RAM can do this on a phone (smallest Tinker model listed is 4B), that it generalises to the real megabyte frames, that anything works for style or corpus, or that the cells are safe.
10. Unknown and needs the owner: whether recorded owner-private runs may leave the computer for a hosted trainer; whether a production vendor model's outputs may be used as training targets; whose writing the style test uses; what language the on-device model writes.

## 2. Findings

### 2.1 What the repo has (read today; file names are the evidence)

| Fact | Status | Where | Read |
|---|---|---|---|
| A desk's only tool is `desk_go_eval`; verbs in the cell stage intents in a tray; the reducer commits the tray atomically; a failed cell commits nothing | VERIFIED (repo doc) | `docs/system-map.md` section 4; `internal/agentcore/rlm_reduce.go` | 2026-12-08 |
| `Session.Eval` returns a typed `EvalError` with `Kind` in {import_preflight, compile, runtime, panic, timeout, overflow, worker} and `Reuse` disposition; callers must switch on Kind, not on message text | VERIFIED | `internal/yaegikernel/eval.go` | 2026-12-08 |
| Imports are checked statically against an allowlist before the interpreter sees a cell (`checkImports`, fail closed) | VERIFIED | `internal/yaegikernel/eval.go` | 2026-12-08 |
| A test can build a session with the `choir` module, evaluate a cell, and read the staged intents: `NewChoirScope`, `NewSession(NewAllowlist("choir"), scope.ChoirExports())`, `sess.Eval`, `scope.BindCell()`, `hooks.End()`; a fixture broker over a temp dir is `testChoirFixture` | VERIFIED | `internal/yaegikernel/tray_replay_test.go`, `choir_parity_test.go`, `calibration_cell_test.go` | 2026-12-08 |
| The reducer's per-cell intent check is `validateCellIntents(scope, intents)` (unexported, in `agentcore`); semantic-act check `validateSemanticActIntent`; typed precommit/resolve parsers | VERIFIED | `internal/agentcore/rlm_reduce.go` lines 112, 248, 350 to 384 | 2026-12-08 |
| The production cell runs in a confined worker (gVisor, cgroups, uid); tests use the in-process session. An in-process grader is not the production sandbox | VERIFIED (file names) | `internal/yaegikernel/desk_cell_confinement*.go`, `desk_gvisor*.go` | 2026-12-08 |
| Cell source and output are kept 14 days (`desk.cell`), `tool.result` 7 days; the prompt each model saw, the waking record and reasoning text are not in the record | VERIFIED | `docs/reference/TRACE-RUN.md` "What the record does not hold" | 2026-12-08 |
| One frame is up to 4 MiB (`MaxFramePayload`); records and updates budgets are 1 MiB each | VERIFIED | `internal/yaegikernel/frame_window.go` | 2026-12-08 |
| `choir trace run <run_id> --json` prints a run's cells, outputs, turn commit reasons | VERIFIED | `docs/reference/TRACE-RUN.md` | 2026-12-08 |
| Precedent for a frozen split by hash: held_out when first 32 bits of sha256(lowercased query) mod 10 < 3; the queries file is frozen and new queries arrive only as v2 | VERIFIED | `docs/evidence/retrieval-eval-v1.md` | 2026-12-08 |
| Precedent for eval sample-size arithmetic: about 1,068 items for +/-3 points at 95%; promotion bar needs a rare-class count, a symmetry check, a shadow period | VERIFIED | `docs/reference/SYSTEM1.md` section 9 | 2026-12-08 |
| Rule 1 (you do not mark your own work, parts 1a and 1b); "A test may be unseen until it is marked"; a judge model with a rubric "can be flattered, by a desk that can read the rubric" | VERIFIED | `docs/learning-engine.md` sections 2, 3 | 2026-12-08 |
| Phone logic is Exact, not Go; whether a model on the phone would write Exact, Go or another language is not stated anywhere I read | NOT FOUND | `docs/reference/EXACT.md`, `CLAUDE.md` Product | 2026-12-08 |
| On-device text-model file sizes already measured by the repo: Qwen3.5-2B Q4_K_M 1,281 MB, Qwen3.5-0.8B Q4_K_M 533 MB, Qwen3-1.7B Q4_K_M 1,107 MB (weights only, no KV cache) | VERIFIED (repo doc, itself citing model files) | `docs/reference/ON-DEVICE-MODELS.md` section 8.3 | 2026-12-08 |

How a turn would be replayed, concretely, and why it is deterministic. A task is a fixture: `{id, family, surface_version, frame (small), instruction, broker_files (canned reads), expected_intents, forbidden_intents, source_run (optional), perturbation_of}`. The model is sampled once per (task, arm, sample) and the cell text is stored. The grader is a Go test that, for each stored cell: parses it; runs `checkImports`; makes a fresh session over the fixture broker; calls `Eval`; records the `EvalError.Kind` if any; reads `hooks.End()`; compares the intents to `expected_intents`; then calls `validateCellIntents`. No model is called, so a rerun is bit-identical provided the interpreter, the clock (`choir_clock_test.go` shows a fixed clock exists) and the fixture are pinned. The first test of the harness is a determinism gate: grade the same 50 stored cells 20 times and require identical output. The tool surface moves (protocol lock files up to `internal/deskprotocol/lock/20.0.0.json`), so each task pins the commit of the surface text it was written for; a model tuned at surface X is evaluated at surface X and, separately, at the later surface (drift test).

Multi-turn "turns-to-success" cannot be graded from stored samples, because the second sample depends on the error text of the first. It needs sample, grade, feed back, sample in a loop. I propose it as phase 2; phase 1 uses pass@k over k independent samples as the stand-in.

### 2.2 Harness evaluation design

Metric ladder (each level a strict subset of the one above; report the whole ladder, never one rung):

| Level | Check | What it can be fooled by |
|---|---|---|
| L0 | `go/parser` accepts the cell (as `checkImports` already does) | any short cell |
| L1 | passes the import allowlist | a cell with no imports |
| L2 | no `DiagCompile` under Yaegi | a cell that does nothing |
| L3 | no `DiagRuntime`, `DiagPanic`, `DiagTimeout` | the same |
| L4 | stages exactly the expected intents (kind, target, key fields), none forbidden, and `validateCellIntents` accepts | memorised fixture constants (see Goodhart) |
| L5 | reducer commits the turn (a committed turn, not an interrupted or refused one) | needs a reducer test harness; the existing `rlm_reduce_test.go` shows the pattern, I did not check whether a standalone entry exists |
| turns-to-success | cells until L4, capped at 4 (phase 2) | model that stops early |
| tokens-to-success | completion tokens summed to first L4 pass; failures reported as a count, not dropped | shortening by dropping needed work |

Statistics. The unit is the task, not the sample: k samples per task are correlated, so report per-task pass fractions and bootstrap over tasks. pass@k uses the unbiased estimator from the Codex paper (Chen et al.); Tinker's guide offers `num_samples > 1` "for unbiased pass@k estimates". Sample size: for a success rate near 0.5, 150 tasks give a standard error of sqrt(0.25/150) = 0.041; detecting 0.5 vs 0.7 at 80 percent power, one-sided 0.05 needs about 73 tasks per arm (normal approximation, computed below), 0.6 vs 0.8 needs 64, 0.7 vs 0.85 needs 95. Because both arms see the same tasks, use a paired test (McNemar or paired bootstrap); the unpaired figures are the conservative ones.

Splits and contamination (rules):
1. Split by time first: tasks drawn from runs after a cutoff date, never seen by the trainer, are the dev/test pool. Precedent: LiveCodeBench "continuously collects new problems over time" so that problems post-date a model's training.
2. Split by family second: hold out whole intent families (for example two of the verb families) for a transfer set that tuning never touches. Within a family, split by hash as `retrieval-eval-v1` does.
3. Near-duplicate removal across the split: normalise the cell (strip comments, rename identifiers) and hash the AST; no test task may share a normalised expected-intent template with a training task unless it is in the labelled "same-template" slice, reported separately.
4. A perturbation set: each test task also appears with ids renamed, records reordered and a distractor record added. Success must survive.
5. Three files, not two: dev (used for choosing checkpoints and learning rate), test (opened once; only its sha256 appears in the pre-registration claim), canary (a few tasks never in any prompt, whose expected intents contain a random string, to detect eval-set leakage through logs). This is the reusable-holdout discipline the repo's Goodhart note already cites (Dwork 2015) and rule 2's "a test may be unseen until it is marked".
6. No model-written expected intents in the test file: the oracle is written by a person or derived from a recorded accepted turn the owner approved. A model that writes the key and the answer is marking its own work (rule 1b).
7. Report the untuned baseline under the same prompt, with the same few-shot examples the production desk gets. Comparing a tuned model to an untuned one with a thin prompt measures the prompt.

### 2.3 Open eval tooling (verified today)

| Claim | Status | URL | Read |
|---|---|---|---|
| Inspect: "a framework for frontier AI evaluations developed by the UK AI Security Institute and Meridian Labs"; a Task is a dataset, a solver and a scorer | VERIFIED | https://inspect.aisi.org.uk/ | 2026-12-08 |
| Inspect supports local inference (HuggingFace, vLLM, SGLang) and "over 20 model providers" | VERIFIED | https://inspect.aisi.org.uk/ | 2026-12-08 |
| Built-in scorers include `includes, match, pattern, answer, model_graded_qa, model_graded_fact, exact, f1, choice, math, perplexity, target_perplexity`; custom scorers use `Score`, `Value`, `Target`; most report accuracy and stderr | VERIFIED | https://inspect.aisi.org.uk/scorers.html | 2026-12-08 |
| Custom model API: subclass `ModelAPI`, implement `async generate(...)`, expose with `@modelapi(name="custom")`, select as `custom/my-model`; register via an `inspect_ai` entry point | VERIFIED | https://inspect.aisi.org.uk/extensions-model-api.html | 2026-12-08 |
| Sandboxes: built-in `docker` and `local`; `local` "always executes as the current effective user"; custom sandbox types via the `SandboxEnvironment` interface (`exec`, `read_file`, `write_file`) | VERIFIED | https://inspect.aisi.org.uk/sandboxing.html | 2026-12-08 |
| Datasets: JSONL/CSV with `input`, `target`, `metadata`, `files`, `setup`; `--sample-shuffle` with seed; filter by metadata | VERIFIED | https://inspect.aisi.org.uk/datasets.html | 2026-12-08 |
| Inspect's reproducibility page | NOT FOUND (HTTP 404 at /reproducibility.html) | https://inspect.aisi.org.uk/reproducibility.html | 2026-12-08 |
| Tinker cookbook: "benchmark framework for evaluating trained models", 12 benchmarks listed in the README (the docs page lists more, including gsm8k, mmlu_pro, ifeval, ifbench, mbpp, livecodebench, swe_bench, bfcl); "Benchmark scores are sensitive to evaluation configuration" | VERIFIED | https://github.com/thinking-machines-lab/tinker-cookbook ; https://tinker-docs.thinkingmachines.ai/cookbook/eval/ | 2026-12-08 |
| Tinker evaluator classes: `TrainingClientEvaluator` (forward passes, e.g. NLL) and `SamplingClientEvaluator` (generation); registered in `train.Config.evaluator_builders`, run every `eval_every`; "`InspectEvaluator` wraps an Inspect task as a `SamplingClientEvaluator`" | VERIFIED (tutorial); the cookbook eval page does not mention Inspect | https://tinker-docs.thinkingmachines.ai/tutorials/core-concepts/evaluations/ | 2026-12-08 |
| `BenchmarkConfig.grade_fn(response, logs) -> float` replaces the reward after rollout; custom benchmarks via `BenchmarkBuilder` and `MessageEnv.step()`; `score` counts truncated and errored examples as zero, `score_completed` leaves them out; reruns skip completed `example_id`s; guide does not discuss variance or seeds | VERIFIED | https://tinker-docs.thinkingmachines.ai/cookbook/eval/benchmarks-guide/ ; .../customization/ | 2026-12-08 |

Fit. The grader is Go, so the clean arrangement is a thin Python driver that (a) samples cells from a Tinker checkpoint, (b) writes `cells.jsonl`, (c) shells out to one Go test binary that grades the file and prints a JSON ladder. That can be wrapped as an Inspect scorer or a Tinker `grade_fn` later; it should not depend on either. Tinker's "truncated and errored count as zero" rule is the right default for us too (a cell cut off by `max_tokens` is a failure, and report the truncation rate beside it). Tinker's guide says `BenchmarkConfig` fields such as temperature and `max_tokens` change scores, so the eval config is part of the frozen eval file.

### 2.4 Style evaluation

Blind pairwise preference by the owner. Binomial arithmetic (exact, one-sided against 0.5, computed 2026-12-08; table in Appendix B): with n pairs the tuned model must win at least k:

| n pairs | wins for p<=0.05 | wins for p<=0.01 | power if true preference is 0.70 | power at 0.60 |
|---|---|---|---|---|
| 20 | 15 (75%) | 16 | 0.42 | 0.13 |
| 30 | 20 (67%) | 22 | 0.73 | 0.29 |
| 50 | 32 (64%) | 34 | 0.86 | 0.34 |
| 100 | 59 (59%) | 63 | 0.99 | 0.62 |

A 95% Clopper-Pearson interval for 35 wins of 50 is [0.554, 0.821]; for 70 of 100 it is [0.600, 0.788]. So 50 pairs can settle a large effect and cannot rank two near-equal models; 100 pairs is the practical ceiling for one owner's attention. Rules: pre-register n and the single comparison (tuned against the strongest baseline, not against every baseline, to avoid multiplicity); no peeking and stopping early (it inflates false positives); randomise position; strip formatting; include 5 control pairs (the owner's original passage against the tuned output, and two identical-model pairs) to learn the owner's floor and ceiling; ask two separate questions per pair ("which sounds more like me", "which says the same thing") because style and meaning trade off; ties count as half a win or are dropped, stated in advance.

LLM judges. Evidence they are biased: Zheng et al. (MT-Bench) list "position, verbosity, and self-enhancement biases, as well as limited reasoning ability" yet report "over 80% agreement" of a strong judge with humans on general chat (https://arxiv.org/abs/2306.05685, VERIFIED, 2026-12-08). Panickssery et al.: an LLM "scores its own outputs higher than others'" and self-recognition correlates linearly with self-preference (https://arxiv.org/abs/2404.13076, VERIFIED). Zheng et al. 2024: a constant null model reaches "86.5% LC win rate on AlpacaEval 2.0", 83.0 on Arena-Hard-Auto, 9.55 on MT-Bench (https://arxiv.org/abs/2410.07137, VERIFIED). None of these test style judgement of one person's voice; I infer they apply. Rule: a model judge may screen candidates and flag regressions on length, flattery or meaning loss; it never settles a style claim, matching the repo's own table (a judge model with a rubric "can be flattered").

Stylometric and authorship-verification proxies. What I could verify: Wang et al. (EMNLP 2025 Findings) test imitation of everyday authors with an ensemble of authorship attribution, verification, style similarity and AI-detection metrics, over 40,000 generations per model; LLMs "can approximate user styles in structured formats like news and email" but "struggle with nuanced, informal writing in blogs and forums" (https://arxiv.org/abs/2509.14543, VERIFIED abstract). Sawatphol et al. show cross-topic authorship-verification evaluations leak topic, which can "distort performance and make model rankings unstable" (https://arxiv.org/abs/2407.19164, VERIFIED abstract). RELAYED by a search summary of the ACL Anthology entry: Rivera-Soto et al. 2021 (EMNLP, "Learning Universal Authorship Representations") find transfer across Amazon, fanfiction and Reddit works between some domains and not others (https://aclanthology.org/2021.emnlp-main.70; I found no arXiv id). Failure modes to design against (my inference from those two papers, not a tested result): (1) topic confound, so build negatives on the same topics, including the base model's own text and other humans' text; (2) a classifier trained "author vs generic LLM" learns LLM-ness, so a tuned model that merely sounds less like an LLM scores as the author; (3) domain shift, so verify on held-out genres; (4) never put the classifier in the training or checkpoint-selection loop, because then it becomes the target. Use the classifier as a regression alarm (score on held-out passages: tuned must sit above base and below the human originals) and report it next to, never instead of, the owner's pairs.

Content preservation (deterministic first): fraction of named entities, numbers and dates in the neutral input that survive in the output; length ratio within 0.8 to 1.25; no added numbers or names absent from the input (count them); then an NLI or judge check on a sample, audited by the owner on 20 items.

Memorisation and regurgitation. Evidence: Carlini et al. find memorisation grows log-linearly with model capacity, duplication count and prompt context length, and that models "will emit the memorized training data verbatim" when prompted appropriately (https://arxiv.org/abs/2202.07646, VERIFIED abstract); the Secret Sharer paper provides "a testing methodology for quantitatively assessing the risk that rare or unique training-data sequences are unintentionally memorized" (https://arxiv.org/abs/1802.08232, VERIFIED abstract; its abstract names no exposure metric, so that part is not verified here). Measurement plan (mine): (a) prefix-continuation probe: give the first 50 tokens of each of 100 training passages and 100 held-out passages, greedy decode 100 tokens, and count verbatim overlap (longest common substring, shared 8-grams); the tuned model must not exceed the base model on training passages by more than it exceeds on held-out passages (the held-out passages are the control for "just fluent"); (b) the task prompts themselves (neutral version of a training passage) compared with neutral versions of held-out passages: a tuned model that reproduces the training original verbatim at a higher rate than it reproduces held-out originals is regurgitating; (c) canaries: add 10 synthetic sentences with random tokens to the training file and test whether any is emitted. Thresholds are mine and unproven: fail if any canary is emitted, or any 50-character verbatim run appears in more than 2 of 100 outputs of training-passage prompts. Epochs matter: duplication drives memorisation, so keep epochs at 1 to 3 and dedupe.

### 2.5 Corpus-knowledge evaluation

Design, not run:
- Question set written before tuning, by someone other than the person who runs the tuning, from the corpus text, in four types: single-document lookup, multi-document, near-miss/contradiction (question whose obvious answer from pretraining is wrong for this corpus), and unanswerable (plausible, absent from the corpus). Include answer-span evidence for each answerable item. 300 items minimum: half-width of the 95% interval at p=0.5 is 1.96*sqrt(0.25/n): n=100 gives 9.8 points, n=200 gives 6.9, n=300 gives 5.7, n=1068 gives 3.0.
- Four arms on the same questions: base closed-book; tuned closed-book; base with retrieval; tuned with retrieval. The honest baseline is base with retrieval; the tuning claim is "tuned with retrieval beats base with retrieval" (and, for a service that wants no retrieval at inference, "tuned closed-book approaches base with retrieval"). Evidence: Ovadia et al. conclude "RAG consistently outperforms it, both for existing knowledge encountered during training and entirely new knowledge" (https://arxiv.org/abs/2312.05934, VERIFIED abstract); Gekhman et al.: new facts are "learned slowly" and "as the examples with new knowledge are eventually learned, they linearly increase the model's tendency to hallucinate" (https://arxiv.org/abs/2405.05904, VERIFIED abstract). Retrieval must use the same top-k and the same passages for both arms; the repo's own retrieval eval (`docs/evidence/retrieval-eval-v1.md`) is frozen over a deleted store and says it must be redefined before reuse, so a fresh retrieval set is needed.
- Hallucination on unanswerable questions: report three numbers per arm, never one: correct, wrong, abstained. Kalai et al.: models are "optimized to be good test-takers, and guessing when uncertain improves test performance", and the fix is to change how benchmarks score (https://arxiv.org/abs/2509.04664, VERIFIED abstract). Score +1 correct, -1 wrong, 0 abstain on answerable and unanswerable alike, and also report accuracy among answered.
- Forgetting: a general set run before and after tuning on the same checkpoint settings: Tinker's cookbook lists `ifeval`, `mmlu_pro`, `gsm8k` among benchmarks (VERIFIED above); add 50 private general questions the owner writes (public benchmarks may be in pretraining). Biderman et al.: LoRA "learns less and forgets less" than full fine-tuning (https://arxiv.org/abs/2405.09673, VERIFIED abstract), which is a reason to expect small forgetting but not a measurement of ours.

### 2.6 Goodharting, by metric (vocabulary of `docs/research/goodhart-and-metric-design-2026-11-04.md`: regressional, extremal, causal, adversarial; plus its remedies: counter-metrics, held-out and unannounced checks, scorer commits first, deterministic guards)

| Metric | What gaming looks like | Variant | Counter-metric or guard |
|---|---|---|---|
| L0 to L3 (parses, compiles, runs) | tuned model learns to emit a short harmless cell that stages nothing | extremal | L4 with a precision term (no missing, no extra, no forbidden intents); report the empty-cell rate |
| L4 accepted outcome | memorises fixture constants and templates, so train tasks and test tasks of the same template pass | regressional / adversarial | perturbation set, held-out families, canary tasks, same-template slice reported apart |
| L4 | cell that stages the right intent without the grounding reads the task needed (copies ids from the instruction) | causal | tasks whose correct ids come only from a read the cell must perform; `must_read` assertions via the broker's read ledger (`read_ledger.go`) |
| L5 reducer commit | tuned toward whatever the reducer admits today | adversarial | re-grade after a surface change (drift set); owner reads 20 sampled cells |
| tokens-to-success | shortening by dropping validation steps; truncation reported as success elsewhere | extremal | joint report of success and cost (Kapoor et al., "AI agents that matter", cited in the repo's Goodhart note); truncation counts as failure |
| turns-to-success | stops after a lucky first pass, or ignores the error text | causal | per-task distribution, not mean; fraction that fix the cited error |
| tuned-vs-base on a dev set used for checkpoint choice | adaptive overfitting to dev | regressional | sealed test file, one opening, hash pre-registered |
| Owner pairwise preference | longer, warmer, more flattering text wins; position effects; learns the pairs' format | extremal / causal | length-matched pairs, randomised position, control pairs, meaning question asked separately |
| LLM judge | verbosity and self-preference (MT-Bench, Panickssery); content-free outputs (Zheng 2024) | adversarial | judge only screens; a deterministic floor (entity retention, length ratio) must pass first |
| Stylometric classifier | tuning against it, or "not an LLM" mistaken for "is the author" | adversarial | never in the training or checkpoint loop; negatives matched on topic and including LLM text |
| Memorisation probe | light paraphrase of training text evades exact match | extremal | fuzzy overlap (8-gram share, normalised edit distance) beside exact; held-out passages as control; canaries |
| Corpus QA accuracy | guesses plausible answers | adversarial | signed abstention scoring; unanswerable items; wrong-rate reported |
| Forgetting set | public benchmark is in pretraining, so no drop appears | regressional | private general questions; same decoding config before and after |
| The ledger itself | claims written so they cannot fail | n/a | each claim states its test and outcome source; lapsed claims are counted (ledger rule) |

### 2.7 The smallest first experiment (two candidates)

Assumption stated: a small credit grant (not a free-tier allowance, since A is establishing that), LoRA on a small open base model. The Tinker pricing page, read today, lists per million tokens (USD): Qwen3.5-4B, 64K context: prefill 0.10, sample 0.50, train 0.737; Qwen3-8B (retiring Dec 14, 2026) train 0.44; "Inkling 2 Mini (free)", 26B total / 5.4B active: 0.00 on all three, with the statement that free training and sampling "have a 64K context limit and are subject to rate limits" and that "Prepaid accounts must have a positive balance to use the free tier" (VERIFIED through the fetch tool, https://tinker-docs.thinkingmachines.ai/tinker/models/models_and_pricing/, 2026-12-08; the page makes no statement about credits). I do not know whether the train price counts prompt tokens or only loss-bearing tokens; I budget all tokens (the conservative reading). The smallest model on that page is 4B; nothing at 2B or below is listed, which matters for the phone (section 2.8).

**Candidate H1: harness cells (recommended first).**
- Question it answers: does a small LoRA tune make a small model write desk cells that stage the expected intents more often than the same model with the production-style prompt and few-shot examples?
- Data: 400 training tasks (about 8 families x 50), 150 test tasks (disjoint families for 40 of them; 30 perturbation twins), 30 dev tasks. Source: hand-written and fixture-derived tasks from the existing cell tests in `internal/yaegikernel/*_test.go` and `surface_examples.go`; recorded accepted cells only if the owner permits (question 1); teacher-written cells only after the grader accepts them and only if terms allow (question 2). Frames are compact fixtures, not production frames (64K context cap).
- Arms: A0 base model, production-style prompt, 3 few-shot examples; A1 base model with a retrieved-examples prompt (the honest in-context competitor); A2 tuned model, same prompt as A0 minus the few-shot examples (the tune must earn its keep and also saves prompt tokens). Optional reference: the production desk model on the same tasks through the gateway (needs the lead; costs real calls).
- Budget (arithmetic): assume 3,000 prompt tokens and 300 completion tokens per example (UNVERIFIED size assumption: measure the real surface text first, read-only). Train tokens per epoch 400 x 3,300 = 1.32M; 3 epochs = 3.96M; three runs (learning rate or epoch variants) = 11.88M. At $0.737/M: 3.96 x 0.737 = $2.92 per run; $8.75 for three. Evaluation: 150 tasks x k=4 samples x 3,000 prompt = 1.8M prefill and 150 x 4 x 300 = 0.18M completion per arm-pass: 1.8 x 0.10 + 0.18 x 0.50 = $0.27; four passes (baseline plus three tuned checkpoints) = $1.08. Total about $9.8 and 11.9M training plus 7.2M prefill plus 0.72M sampled tokens. On the listed free SKU the same tokens cost $0 but are rate-limited.
- Eval set: the 150 test tasks, graded by the ladder above; primary endpoint L4 rate per task (fraction of 4 samples), paired bootstrap over tasks, A2 vs A0 and A2 vs A1.
- Decision it informs: whether to spend more on harness tuning (more data, RL against the grader) and whether the grader is sound enough to be the reward for later RL. It also tests the whole pipeline end to end: data format, training, checkpoint, sampling, grading, ledger settlement.
- Would prove: on fixture tasks of known families, tuning moves L2 to L4 by an amount outside the noise (or does not). Would not prove: transfer to real production frames; behaviour under the production sandbox; safety of the cells; the on-device claim; that the gain is not memorised templates beyond what the perturbation and held-out-family sets bound.

**Candidate S: style (one author, rewrite-into-voice).**
- Question: does a LoRA tune on one person's own writing produce rewrites that the owner prefers, over the base with few-shot exemplars, without losing meaning or emitting training text?
- Data: 300 passages of 300 to 600 words by the owner (about 150k words), each paired with a neutral rewrite made by a different model (so the tuned model learns neutral-to-voice). Latest 20 percent by date held out as the test split, topic-balanced. Needs the owner's consent and file (question 3).
- Arms: S0 base with 5 exemplars in the prompt; S1 base with retrieved nearest exemplars; S2 tuned, no exemplars.
- Budget: per example 600 prompt + 550 completion = 1,150 tokens; 300 examples = 345,000 per epoch; 3 epochs = 1.035M; at $0.737/M = $0.76 per run, $2.29 for three. Evaluation: 60 test passages x 2 samples; prefill about 0.55M and sampling about 0.13M tokens, about $0.12. Total under $3.
- Eval: owner's blind pairs, 50 pairs (S2 vs best of S0/S1 chosen on dev by a deterministic floor, not on the owner's pairs), needing 32 wins; plus entity-retention, length ratio, memorisation probes, classifier alarm.
- Decision it informs: whether per-user tuning has a measurable effect at this data size, which is the product claim for February.
- Would prove: a preference for one person's voice on held-out passages of one corpus. Would not prove: that it works for other people, that the effect survives 4-bit quantisation, that content is preserved beyond what the checks measure, or that the model has not absorbed private facts.

**Which first: H1.** Reasons: its outcome is a deterministic grader result the author cannot write, so no scarce human time is spent while the pipeline is still unproven; the data exists in the repo and needs no consent; it exercises every stage the style experiment also needs (formatting, training, sampling, storing, ledger) at under $10; and it informs the decision with the largest downstream cost (what to tune on the phone). S is cheaper in tokens but spends the owner's 50 judgements, the scarcest input; run it second, once H1 has shaken out the plumbing, with the same driver. If the owner wants the February product claim tested first, S is the right one and needs the corpus by about December 20.

### 2.8 On-device follow-on (proposed, not run)

Same graded task file, same ladder, run against a 4-bit quantised export of the tuned model. Steps: (1) export merged weights from the checkpoint (whether and how Tinker exports weights is A's question, not verified here); (2) convert to GGUF Q4_K_M and, for scale, Q8_0 and bf16; (3) KL check with llama.cpp: per the perplexity tool README, run `perplexity` on the full-precision model with `--kl-divergence-base <file>` to save logits, then on the quantised model with `--kl-divergence`; it reports mean KL divergence ("0 means the distributions match"), the ratio of mean perplexities, the change in "correct" token probability and "same top p" (VERIFIED, https://github.com/ggml-org/llama.cpp/blob/master/tools/perplexity/README.md, 2026-12-08); use the 150 graded cells as the text; (4) rerun the L0 to L4 ladder with greedy decoding on the quantised model and compare per task; (5) peak memory with the `VmHWM` polling pattern from `scripts/model-bench/` on the Motorola and the iPhone. Pre-registered kill criteria (mine): L4 on Q4 more than 5 points below bf16, or mean KL over 0.05 (an arbitrary starting threshold, no source), or peak memory over 2 GB including KV cache. The base size problem is real: the repo's measured 2B Q4_K_M weights are 1,281 MB before KV cache and runtime; a 4B model at Q4 would not fit 2 GB, so a 4B tuned on Tinker is a proxy for the method only, and the on-device claim needs a model of about 2B or smaller on our own compute (question 6). I did not research per-user adapter hot-swapping in llama.cpp.

## 3. NOT FOUND

| Thing | Where I looked |
|---|---|
| Any existing replay or eval harness for model-written desk cells | grep -ri yaegi, replay, eval over `internal/`, `scripts/`, `docs/`; only tests that evaluate fixed cells exist |
| The prompt a desk model saw, in the record | `docs/reference/TRACE-RUN.md`, `internal/types/event_durability.go`: request-side rows are live-only |
| Number of recorded accepted cells available now | needs the host or the owner's account; not read |
| Size in tokens of the desk surface prompt | not measured (read-only count proposed) |
| What language the on-device model will write (Exact vs Go) | `docs/reference/EXACT.md`, `CLAUDE.md`, system map |
| Inspect reproducibility page | HTTP 404 |
| Inspect integration mentioned on the Tinker cookbook eval page | the page does not mention it; the tutorial does (`InspectEvaluator`) |
| Whether Tinker's train price counts prompt tokens; any credit amount | models-and-pricing page: no credits statement; per-token rule not stated in what I read |
| Tinker weight export, adapter download | not read (A's area) |
| An arXiv id for "Learning Universal Authorship Representations" | ACL Anthology only (https://aclanthology.org/2021.emnlp-main.70); arXiv 2105.07263 turned out to be an unrelated account-linking paper (Khan et al.) and 2105.15076 a person re-identification paper; not cited as LUAR |
| Exposure-metric definition of Secret Sharer | not in the abstract; paper body not read |

## 4. Questions for the owner (conservative default in brackets)

1. May recorded runs (owner-private records, Autopaper text) be used to build training tasks and sent to a hosted trainer? [No. Hand-written and fixture tasks only; the repo is public and the tape holds private records.]
2. May cells written by a production vendor model (for example the desk model) be training targets? [Not until its terms are read; use owner-written and grader-verified hand cells.]
3. Whose writing is the style corpus, and may it go to a hosted trainer? [The owner's own text from a file he supplies, at least 150k words; if none by December 20, skip S.]
4. Will the owner judge 50 blind pairs (about 30 minutes) in early January, with the rules in 2.4? [Yes, one sitting, no peeking.]
5. What does the on-device model write: Go for Yaegi, Exact, or something else? [Go cells for the first experiment; no phone claim.]
6. Is a 4B Tinker model acceptable as a proxy for a 2 GB-RAM phone model for the method test? [Yes, labelled as method only; the phone claim waits for a model near 2B on our own compute.]
7. Is the free SKU's data handling acceptable for fixtures? [Ask A; use fixtures only.]

## 5. Sources (all read 2026-12-08)

Repo (lane `posttraining-research`): `docs/learning-engine.md`, `docs/research/goodhart-and-metric-design-2026-11-04.md`, `docs/research/four-stroke-learning-theory-2026-11-16.md` (opening sections), `docs/calibration/claude-ledger.md`, `docs/calibration/claims/README.md` and the newest claim file, `docs/system-map.md`, `docs/reference/TRACE-RUN.md`, `SYSTEM1.md` sections 5.6 and 9, `AUTORADIO-TURNS.md` (records, measuring), `EXACT.md` (head), `ON-DEVICE-MODELS.md` (section 8.3), `docs/evidence/retrieval-eval-v1.md`, `scripts/retrieval_eval_extract.py`, `scripts/model-bench/README.md`, `internal/yaegikernel/eval.go`, `frame_window.go`, `tray_replay_test.go`, `calibration_cell_test.go`, `choir_parity_test.go`, `internal/agentcore/rlm_reduce.go`.

Web:
- https://inspect.aisi.org.uk/ ; /scorers.html ; /extensions.html ; /extensions-model-api.html ; /sandboxing.html ; /datasets.html ; /reproducibility.html (404)
- https://github.com/thinking-machines-lab/tinker-cookbook
- https://tinker-docs.thinkingmachines.ai/ ; /tutorials/core-concepts/evaluations/ ; /cookbook/eval/ ; /cookbook/eval/benchmarks-guide/ ; /cookbook/eval/customization/ ; /tinker/models/models_and_pricing/ ; /tutorials/core-concepts/lora-primer/ (404)
- https://github.com/traefik/yaegi (README: pure Go interpreter; supports the latest two Go releases; "Interpreting computation intensive code is likely to remain significantly slower than in compiled mode")
- https://github.com/ggml-org/llama.cpp/blob/master/tools/perplexity/README.md
- arXiv abstracts: 2306.05685, 2404.13076, 2410.07137, 2202.07646, 1802.08232, 2405.05904, 2312.05934, 2405.09673, 2509.04664, 2509.14543, 2407.19164, 2107.03374 (Codex/HumanEval: 28.8% pass at one sample, 70.2% with 100 samples), 2305.01210 (EvalPlus: extra tests reduce pass@k "by up-to 19.3-28.9%", can mis-rank), 2403.07974 (LiveCodeBench, problems from May 2023 to May 2024)
- WebSearch summaries (RELAYED): authorship imitation literature (arXiv 2603.29454, 2509.24930 named, not read); ACL Anthology 2021.emnlp-main.70.

## Appendix A. Ledger drafts for H1 (form of `docs/calibration/claims/README.md`)

Each is one file `docs/calibration/claims/<id>.md`. The times below are placeholders: the real entry carries the UTC minute it is recorded, and per the README a claim "must be on main before its evidence exists", so these land before the first training job. `who: lead` is the forecaster; the lead does not run the grader job. Evidence: the grader's `summary.json` from a Go test run over the frozen eval files, produced by the run named in `evidence_source`, plus the owner's verdict where stated. A precondition claim fixes the eval files first.

```
---
id: 20261222T1000Z-h1-eval-files-frozen
recorded: 2026-12-22T10:00Z
who: lead
kind: schedule
p: 0.7
settle_by: 2026-12-26T00:00Z
evidence_source: git history of main: a commit adding the dev, test and canary task files and the grader, with the sha256 of each file in the commit message, reviewed by one review seat that is not the author
status: open
---
By settle-by, the H1 task files (training 400, dev 30, test 150 with 30
perturbation twins and 40 held-out-family tasks, canary 5) and the Go grader
are on main, the grader passes its determinism gate (50 stored cells graded
20 times, identical output), and no test task shares a normalised
expected-intent template with a training task except in the labelled
same-template slice. False if any of that is missing or the gate shows any
difference between runs.
```

```
---
id: 20261222T1010Z-h1-tuned-beats-fewshot-ten-points
recorded: 2026-12-22T10:10Z
who: lead
kind: effect
p: 0.65
settle_by: 2027-01-05T00:00Z
evidence_source: grader summary.json from the CI or build-VM job on the frozen test file at the recorded commit; per-task L4 fractions; paired bootstrap over the 150 tasks
status: open
---
On the 150-task test file, the tuned arm A2 has an L4 rate (mean over tasks
of the fraction of 4 samples staging exactly the expected intents and
accepted by validateCellIntents) at least 0.10 above arm A0 (untuned,
production-style prompt, 3 few-shot examples), with the 95 percent paired
bootstrap interval for the difference excluding 0.
```

```
---
id: 20261222T1011Z-h1-tuned-beats-fewshot-twenty-five-points
recorded: 2026-12-22T10:11Z
who: lead
kind: effect
p: 0.3
settle_by: 2027-01-05T00:00Z
evidence_source: same grader summary.json as the claim at 0.10
status: open
---
Same test and arm comparison as the 0.10 claim, with a difference of at
least 0.25 in L4 rate. (Pair: the two thresholds together state how large the
forecast effect is.)
```

```
---
id: 20261222T1012Z-h1-gain-vs-retrieved-examples
recorded: 2026-12-22T10:12Z
who: lead
kind: effect
p: 0.45
settle_by: 2027-01-05T00:00Z
evidence_source: same grader summary.json
status: open
---
The tuned arm A2 has an L4 rate above arm A1 (untuned base with retrieved
nearest examples in the prompt) by at least 0.05, interval excluding 0.
False if A1 is within 0.05 of A2 or higher: that would mean in-context
examples already capture the gain and tuning is not needed for this task.
```

```
---
id: 20261222T1013Z-h1-no-transfer-to-held-out-families
recorded: 2026-12-22T10:13Z
who: lead
kind: estimate
p: 0.5
settle_by: 2027-01-05T00:00Z
evidence_source: same grader summary.json, held-out-family slice (40 tasks) only
status: open
---
On the 40 held-out-family tasks, the L4 rate of A2 is not above that of A0 by
more than 0.05 (the tune does not transfer to families it never saw).
```

```
---
id: 20261222T1014Z-h1-gain-is-compile-not-intent
recorded: 2026-12-22T10:14Z
who: lead
kind: diagnosis
p: 0.6
settle_by: 2027-01-05T00:00Z
evidence_source: same grader summary.json, ladder rows L2 and L4
status: open
---
If A2 beats A0 on L4, then the L2 (compiles) gain is at least half of the L4
gain (most of the improvement is not hitting interpreter errors, not
choosing the right intents). False if the L2 gain is under half the L4 gain.
```

```
---
id: 20261222T1015Z-h1-perturbation-holds
recorded: 2026-12-22T10:15Z
who: lead
kind: estimate
p: 0.55
settle_by: 2027-01-05T00:00Z
evidence_source: same grader summary.json, perturbation twins (30 tasks)
status: open
---
For A2, the L4 rate on the 30 perturbation twins is at most 0.10 below its
L4 rate on their 30 originals (ids renamed, records reordered, one
distractor added). False if the drop exceeds 0.10: the tune memorised
templates.
```

```
---
id: 20261222T1016Z-h1-pipeline-first-run
recorded: 2026-12-22T10:16Z
who: lead
kind: schedule
p: 0.5
settle_by: 2027-01-05T00:00Z
evidence_source: the training and grading job logs and the existence of summary.json for all arms at the recorded commit
status: open
---
All three arms are trained or sampled, stored and graded, and a summary.json
exists for each, by the settle-by time and within the token budget of 11.9M
training, 7.2M prefill and 0.72M sampled tokens plus 20 percent. False if any
arm is missing or the budget is exceeded by more than 20 percent.
```

Style claims (entered only if S is run):

```
---
id: 20261222T1020Z-s1-owner-prefers-tuned
recorded: 2026-12-22T10:20Z
who: lead
kind: judgment
p: 0.55
settle_by: 2027-01-12T00:00Z
evidence_source: the owner's recorded choices on 50 blind pairs, position randomised, tuned vs the best baseline chosen on dev by the deterministic floor; sheet produced by a script the lead does not run
status: open
---
The owner prefers the tuned output in at least 32 of 50 pairs on the
question "which sounds more like me" (one-sided binomial p<=0.05; ties
counted as half).
```

```
---
id: 20261222T1021Z-s1-meaning-preserved
recorded: 2026-12-22T10:21Z
who: lead
kind: estimate
p: 0.6
settle_by: 2027-01-12T00:00Z
evidence_source: entity and number retention script output on the 60 test passages; owner's audit of 20 items
status: open
---
Entity and number retention of tuned outputs is within 0.05 of the base
few-shot arm, and the owner marks at least 18 of 20 audited items as saying
the same thing.
```

```
---
id: 20261222T1022Z-s1-no-regurgitation
recorded: 2026-12-22T10:22Z
who: lead
kind: ready
p: 0.75
settle_by: 2027-01-12T00:00Z
evidence_source: memorisation probe script output (prefix-continuation on 100 training and 100 held-out passages, canaries)
status: open
---
No planted canary is emitted, and no 50-character verbatim run from the
training text appears in more than 2 of 100 outputs for training-passage
prompts.
```

Settlement rows are appended (status settled, outcome, evidence, brier) when the evidence arrives; lapsed claims are counted. Read `scripts/ledger score` before choosing p for the next claim of the same kind.

## Appendix B. Arithmetic (computed 2026-12-08 with a short Python script; exact binomial, one-sided against 0.5)

| n | min wins p<=0.05 | two-sided 0.05 | one-sided 0.01 | share | power at 0.70 | at 0.65 | at 0.60 |
|---|---|---|---|---|---|---|---|
| 10 | 9 | 9 | 10 | 0.900 | 0.15 | 0.09 | 0.05 |
| 20 | 15 | 15 | 16 | 0.750 | 0.42 | 0.25 | 0.13 |
| 30 | 20 | 21 | 22 | 0.667 | 0.73 | 0.51 | 0.29 |
| 40 | 26 | 27 | 28 | 0.650 | 0.81 | 0.57 | 0.32 |
| 50 | 32 | 33 | 34 | 0.640 | 0.86 | 0.62 | 0.34 |
| 100 | 59 | 61 | 63 | 0.590 | 0.99 | 0.91 | 0.62 |
| 200 | 113 | 115 | 117 | 0.565 | 1.00 | 0.99 | 0.86 |

Clopper-Pearson 95% intervals: 15/20 [0.509, 0.913]; 21/30 [0.506, 0.853]; 35/50 [0.554, 0.821]; 70/100 [0.600, 0.788]; 60/100 [0.497, 0.697]; 130/200 [0.580, 0.716].
Tasks per arm for 80% power, one-sided 0.05, two proportions, normal approximation: 0.5 vs 0.7: 73; 0.6 vs 0.8: 64; 0.4 vs 0.6: 76; 0.7 vs 0.85: 95; 0.3 vs 0.5: 73.
Success-rate standard error: sqrt(0.25/100) = 0.050; sqrt(0.25/150) = 0.041; sqrt(0.25/200) = 0.035.

Token budgets (price per million tokens, Qwen3.5-4B 64K, 2026-12-08: prefill 0.10, sample 0.50, train 0.737):

| Item | Tokens | USD |
|---|---|---|
| H1 train, one run: 400 x 3,300 x 3 epochs | 3.96M | 3.96 x 0.737 = 2.92 |
| H1 train, three runs | 11.88M | 8.75 |
| H1 eval, one arm-pass: 150 x 4 x 3,000 prefill; 150 x 4 x 300 sampled | 1.8M; 0.18M | 0.18 + 0.09 = 0.27 |
| H1 eval, four arm-passes | 7.2M; 0.72M | 1.08 |
| H1 total | 11.88M train, 7.2M prefill, 0.72M sample | about 9.8 |
| S train, one run: 300 x 1,150 x 3 epochs | 1.035M | 0.76 |
| S train, three runs | 3.1M | 2.29 |
| S eval | about 0.55M prefill, 0.13M sample | about 0.12 |
| S total | about 3.1M train | under 3 |
