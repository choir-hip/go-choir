# How Choir can learn a new verb

Standing: undecided | kind: wanted | settled-by: owner decision on Exact Texture execution after architectural review

Architecture investigation, 29 December 2026. Choir e04ee8bb94, Exact f120c7b3c7. Companion to [Capabilities](exact-texture-capabilities-2026-12-29.md) and [the execution comparison](exact-texture-execution-and-learning-2026-12-29.md). This is a design recommendation from source inspection. No code was executed in an untrusted environment and no compatibility or isolation result is claimed.

## Keep the ability to develop the platform

A new method may use powers already granted. A new primitive may change the powers the platform knows how to enforce. The useful test is whether the old broker and custodian could express the operation completely, with the intended scope, atomicity and evidence.

| Proposed operation | Where it belongs | Reason |
|---|---|---|
| Compare two already supplied edition snapshots | Pure TypeScript or Yaegi helper | Takes values and returns values. No platform verb. |
| Open the exact cited edition in the reader | Named UI action using existing authorized reads and navigation, if available | A new affordance. Recheck access to the exact revision and any private child. |
| Ask another desk for an election timeline | Addressed precommitment and report | The receiver retains its own responsibility. The request does not lend the caller the receiver's powers. |
| Publish an edition only if a specified base is still current | Existing atomic custodian operation if available, otherwise a proposed new primitive | A separate client read followed by a write cannot provide the same guarantee. |
| Read a new class of protected records | Custodian and platform change | Requires authority, denial, disclosure and receipt semantics, independent of UI. |

The [release desk mapper](../../internal/agentcore/desk_release.go#L37) maps known grants into existing verbs. [App desk validation](../../internal/deskmanifest/manifest.go#L936) constructs the permitted desk. A package manifest cannot implement a new broker primitive by naming one.

Follow a real verb through [ReadMail in the REPL](../../internal/yaegikernel/choir.go#L779), [the wire action](../../internal/yaegikernel/broker_protocol.go#L99), [input shape](../../internal/yaegikernel/broker_bounds.go#L104), [host dispatch](../../internal/agentcore/tools_desk.go#L1576), [trusted context](../../internal/agentcore/leases.go#L211) and [the custodian](../../internal/maildesk/maildesk.go#L97). Several interfaces implement one decision. The frontend should not expose the entire desk broker. A user gesture, a desk request and an automated replay have different principals and intent, even if the final custodian is the same.

For a real primitive, have Engineering propose the smallest typed operation, predicted benefit, prior alternative, input and result definitions, eligible callers, object scope, label propagation, lifecycle, refusal semantics, revocation and receipt. Require an independently checked example of permitted use and refusal. Keep the platform gate in control of accepting a power that might affect its own verifier. A program cannot edit the rules that authorize its own proposal.

### Which self-development work survives?

Keep the capsule, source freeze, base identity, independent verification, approval, comparison evidence, receipt and rollback design. The [source-only decision](source-only-freeze-and-candidate-shots-2026-11-06.md#L10) already separated candidate authorship from the trusted build. [Release witness bindings](../../internal/agentcore/selfdev_release_witness.go#L535) suggest a way to show which candidate was actually evaluated and applied. For a verb, an operation trace is more informative than a screenshot.

Preserve the distinct destinations. Texture adoption changes a revision. Package adoption installs a verified release. [Computer-local self-development](../computer-ontology.md#L239) targets one computer and can affect its effective release, checkpoint and routing. Shared platform work ships through the repository's independent release process. A local candidate does not update main. Keep the old apply machinery available for existing obligations and recovery. Expanding it to every new verb would recreate per-computer platform skew. [The architecture record](../current-architecture.md#L111) marks the older flow unexercised on the newer architecture.

## What the current frame does

1. [PackageAppFrame](../../frontend/src/lib/apps/PackageAppFrame.svelte#L134) chooses shell or frame from installation state. The framed branch requires a list of SDK uses, rejects unsupported names and fetches a verified module.
2. [The old builder](../../internal/pkgruntime/build-module.mjs#L1) targets a single Svelte-based ES module exporting a versioned interface, SDK uses and a mount function. [The Go builder](../../internal/pkgruntime/pkgruntime.go#L129) materializes a verified release and supplies its own build process.
3. [The parent](../../frontend/src/lib/apps/package-sandbox.ts#L165) creates a restricted browser document, hands it a dedicated message port and supplies selected initial data. The parent owns the window identity, SDK checks and authenticated service calls.
4. [The child](../../frontend/src/lib/apps/frame-runtime.js#L205) imports the code from a blob and calls mount with an SDK proxy. Calls are messages. The child's own checks are conveniences. The [parent dispatch](../../frontend/src/lib/apps/package-sandbox.ts#L284) checks the operation against its bridge and the recorded uses. Destruction closes the channel and subscriptions.

## Exact 3 has two roles

**As host.** A trusted Exact Web shell can own a browser frame. [Autoradio3 already does this for video](../../mobile/Autoradio3/surface-web.ts#L219). The implementation is specific to video. Extract the window lifecycle and message policy from Svelte dependencies. Keep only host-managed adapters for navigation, theme and actions. Never equate an installed owner's track with trusted platform code for a generated Texture.

**As guest.** [Our Exact Web build](../../mobile/Autoradio3/build-web.sh#L9) produces a publication. The old child expects one module with a mount function. Replacing its code argument with raw Exact output is not compatible. Preserve the publication's document, modules, assets and routing. Host it in an isolated context separate from account origins with no account cookies or credentials. Verify the entire file manifest, including entry point and asset revisions. Check MIME types, relative paths, module loading under opaque-origin constraints, CSP, navigation and asset access as one unit. Keep private data out of general web artifacts.

**As caller.** The [pinned Exact app-owned module interface](https://github.com/expo/exact/blob/f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8/modules/AUTHORING.md) allows named operations from Contract and TypeScript. A proposed platform-supplied local/choir module could send a request such as openCitation(partID). The host resolves the target from the pinned edition and checks the current reader. The provider inside the child has no secrets or independent trust. No universal call-by-name RPC into the computer. A typed API reduces mistakes. Runtime authorization remains mandatory. Pinning or replacing a module source must never confer privileges.

### Alternatives

- Preserve the old module ABI by writing a new bundler. Useful only if a complete Exact app can be mounted and disposed without assuming document ownership. No such proof found. It would bind us to compiler output details.
- Preserve the Exact publication and adapt the channel. Preferred for independent Web applications. Requires a new artifact loader and host lifecycle. A [MessageChannel](https://developer.mozilla.org/en-US/docs/Web/API/MessageChannel) is a browser transport. Authenticate the intended instance and bind the channel to its lifetime. Replace the channel on navigation, revision, consent or account changes. Never infer identity from an opaque origin string.
- Use [Exact's artifact demo](https://github.com/expo/exact/blob/f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8/docs/site/pages/sdui.md) for an embedded public interaction. The demo uses a separate server and client attachments. Static compilation alone does not supply the host. Its dimensions and event vocabulary are those of a card.
- For private inputs, run the calculation in an authorized environment and deliver approved values to a trusted presenter. Reuse the same operation contracts on mobile with platform-supplied providers. A browser port does not establish independent native program loading or release eligibility.

## A front page that exercises the boundary

Let the Front RLM's ordinary REPL construct the three casts and an ordered set of exact article references. Its Exact program renders those references. Opening a citation is an example of a small action that can teach us about the boundary. The program names a part. The shell supplies the current reader and the custodian resolves it. A historical replay can show the original reference without repeating any write.

Forecast an improvement from a new way of grouping citations. Compare baseline and candidate on the same evidence with a blinded as-of test for understanding, record omissions and assess later predictions separately. Keep the host's refusal and access rules fixed. A lesson that improves grouping can travel as code if disclosure permits. A lesson requiring a new atomic operation goes to Engineering with evidence of the missing guarantee. This is how repeated application work should inform development of the shared platform.
