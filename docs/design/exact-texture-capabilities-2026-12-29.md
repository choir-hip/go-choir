# One authority model for desk work and Exact software

Standing: undecided | kind: wanted | settled-by: owner decision on Exact Texture execution after architectural review

Read-only architecture study, 29 December 2026. Source checkout e04ee8bb94. This supplements [the execution comparison](exact-texture-execution-and-learning-2026-12-29.md). The owner left containment technology open. No runtime, grants or governing docs changed.

## Finding

The existing [desk manifest](../../internal/deskmanifest/manifest.go#L83) distinguishes ordinary desk workers from Engineering capsules. Preserve this. A gVisor sandbox can hold several disposable processes. A desk can maintain durable commitments without maintaining an OS process. A file, an iframe, a worker, an Engineering workspace and an RLM are different units. Avoid an assumption that each Texture or each revision needs its own resident process.

## What the checkout supports

- The [Linux guest image](../../nix/autoputer-vm.nix#L1107) selects required confinement and pins runsc. [Worker planning](../../internal/yaegikernel/desk_cell_confinement_linux.go#L58) admits the normal gVisor plan, permits a narrower process-only fallback for first-party desks if unavailable, refuses other publishers in that case and does not bypass capacity refusals. [Readiness](../../internal/agentcore/desk_sandbox_platform.go#L11) is evaluated on each computer. This is source evidence, not a current observation of the Paper VM.
- [Sharing classes](../../internal/yaegikernel/desk_trust_class.go#L10) separate first-party custodians, first-party desks exposed to untrusted material and external packages. Class C currently keys by desk name. Assignment is an isolation policy independent of a performance score. Do not treat an arbitrary module as first-party because the Front Desk found it useful.
- The [desk worker](../../internal/yaegikernel/desk_gvisor.go#L16) uses a broker connection and a restricted filesystem. [runsc settings](../../internal/yaegikernel/desk_gvisor_linux.go#L242) specify systrap and no external network. The [host-derived import set](../../internal/yaegikernel/import_set.go#L13) shapes what the model can express. [Host dispatch](../../internal/agentcore/tools_desk.go#L1520) mediates actions and records reads.
- The [Mail custodian](../../internal/maildesk/maildesk.go#L97) illustrates the object boundary. The run requests one message by reference. Mail decides, the reader checks the lease, and the returned message is labeled. [Run identity](../../internal/agentcore/leases.go#L82) comes from trusted state. Trust already informs lease duration and breakers within policy. A new authorization must still come from the custodian.
- The [disclosure gate](../../internal/agentcore/disclosure_gate.go#L446) uses run labels and destination policy. [Current mode](../../internal/disclosure/rules.go#L376) defaults to enforce despite an older introductory comment. Coverage of future Exact operations has not been demonstrated. Existing model calls have a distinct policy. Explicitly decide provider eligibility for private context before using a model to transform it.
- The [package UI host](../../frontend/src/lib/apps/package-sandbox.ts#L1) and [untrusted stubs](../../frontend/src/lib/apps/frame-runtime.js#L1) already separate the privileged shell from another publisher's program via a per-frame channel. Reuse the protocol principle. Existing package admission and its iframe flag do not prove equivalent isolation for a new Exact renderer. [Exact Web settings](../../mobile/Autoradio3/app.json#L9) use [trusted app sources](https://exact.expo.dev/docs/learn/data-on-the-web.md#trusted-browser-sources).

## Proposed capability rules

The platform chooses a principal, computer, audience, task, immutable program closure and lifetime for each activation. For shared computers also bind the current member and workspace. The REPL, compiler and renderer are separate activations. The principal that authors code, the one that publishes it and the one that views it can all differ.

1. Start with explicit values and no ambient effects. A requested operation must fit the platform policy, owner or workspace delegation, calling subject's grants, current custodian decision, and target object. A child may receive a narrower subset. The publisher's rights never join the reader's.
2. Use references to identify data, scoped handles to authorize operations on it. Resolve a handle at the broker for the current activation. Keep the real credentials and grant records there. Do not persist handles in source, prompt, edition, fork or export. A host action may recheck approval independently of the request.
3. Code in one ordinary TypeScript module graph shares a protection domain. If every author can be trusted with every input and effect in that domain, a normal import suffices. Otherwise isolate the component, pass reduced values or consume checked output. A new dependency revision is a new admission decision. An unchanged permission list cannot by itself authorize new code to see previously granted sensitive data.
4. Track information flow independently of action permission. An activation's outputs inherit restrictions of all observed inputs, including data-dependent ordering and control flow. Preserve restrictions across asynchronous tasks, durable caches, revision lineage, model context, receipts and lessons. Narrowing or releasing a result requires explicit custodian policy. Expiring a lease stops future reads. It cannot erase knowledge already copied.
5. Keep public and private computations separate. The private computation can refer to the public result. The public result must have a public-only derivation. Separate activations avoid needing the model to forget what it saw. Revocation stops new work and rejects delayed outputs for an obsolete audience. Retain exact history subject to current access and deletion rules.

## Where to run the work

| Operation | Preferred implementation | Engineering needed? |
|---|---|---|
| Front Desk revises its three casts and story | Existing confined Yaegi worker with subject-specific operations | No |
| Compile a pinned Exact application | Dedicated compiler worker, fixed toolchain and resolved source snapshot, no author-specified build process, credentials or network | No, contingent on toolchain support |
| Render a public edition | Precomputed view, or a segregated interactive Web context with public-only inputs | No |
| Personalized page with mail-derived information | Authorized private computation, trusted presentation or isolated evaluator with controlled outputs | No in principle. Do not deliver raw private data to arbitrary browser code |
| Analyze a database with arbitrary Python libraries or build a new toolchain | Engineering workspace with separately authorized inputs, processes, scratch state and artifact return | Yes |

A fixed compiler worker can use a separate gVisor domain with no inherited desk powers. Compilation that needs user-defined tools, plugin execution or arbitrary installation belongs with Engineering until it can meet a narrower contract. Reuse compiled output when inputs, program, toolchain and policy match. Keep private caches scoped. Reader rendering never silently commissions a model or an Engineering job.

## The case for gVisor

Keep it for existing worker isolation. [Upstream platform guidance](https://gvisor.dev/docs/architecture_guide/platforms/) favors systrap inside VMs. Its [security model](https://gvisor.dev/docs/architecture_guide/security/) still relies on resource controls and policy for network and exposed inputs. A shared sandbox is a shared failure domain. Separate processes alone are not equivalent to separate sandboxes. Do not mix mutually untrusted private workloads merely to amortize startup.

For Engineering, treat runsc as an alternative implementation of the workspace boundary. [Earlier measurements](../evidence/gvisor-desk-capsule-x86-2026-11-04.md) showed useful sharing for workers and substantial filesystem costs for builds. [R41](modular-architecture-plan-2026-11-04.md#L107) proposed a pilot. Neither establishes present performance for Exact or an Engineering cutover. Decide based on whether it can replace privileged setup while preserving resource accounting, process cleanup, tool compatibility, controlled data release and receipt integrity.

## Consequence for continual learning

Each revision can change the theory, ordering, layout or code. Freeze the forecast and the evidence cutoff independently of the candidate. Let the host preserve effects and the independent judgment. A lesson may change prompt context or code. Its information restrictions travel with it. Autocapital can alter resource allocation within existing authority. Neither the RLM nor its new code can rewrite its own supervision rules.

The question to ask of any proposed implementation is whether changing only the program bytes can increase the data audience, operations, or delegated resources without a separate authorized decision. A design that permits that cannot support free revision safely.
