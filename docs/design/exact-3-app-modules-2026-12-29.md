# What an Exact 3 App Module should own

Standing: undecided | kind: wanted | settled-by: owner review of the execution boundary and K26 evidence on Web, iOS and Android

**Owner direction, December 29.** Delete Svelte and Exact 2 once Exact 3 works excellently across their responsibilities. There is no Svelte compatibility requirement. This note proposes how to reach that destination. It records source research at [Choir’s Exact pin](https://github.com/expo/exact/tree/f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8), with no new runtime proof.

## The same front page, two authors

Imagine exactly the same front page program, first written by us and then by the front page RLM. Give both the same immutable public inputs, the same execution environment and the same callable operations. They have the same effective authority. Authorship matters to review and provenance. **The consequential difference is who can change the next instruction while retaining that authority.** A desk that can publish hourly into the signed-in shell would become a continuous author of the client.

The Paper computer can be completely separate from Mail and still deliver a page to a reader who is signed in to both. The account VM separates computers. It cannot, by itself, separate programs inside that reader’s browser. On the reader’s own computer, even a legitimate private input to Autoradio needs a separate decision about where the result may go.

Inspect [our app manifest](../../mobile/Autoradio3/app.json) alongside [Exact’s Web source rules](https://github.com/expo/exact/blob/f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8/web/DATA.md#trusted-browser-sources). Choir enables `app-sources`. Browser sources there have the privileges of the page. [Account handling](../../mobile/Autoradio3/account-web.ts) illustrates why that matters. The label “module” alone tells us very little about authority.

## Follow a module from source to release

1. **Describe a host feature.** A [local package](https://exact.expo.dev/docs/modules.md) has a public Contract interface and target providers. [Contract](https://github.com/expo/exact/blob/f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8/modules/AUTHORING.md#choose-the-public-interface) distinguishes repeatable reads, asynchronous operations, foreground presentation, streams, values and views. A view receives props, emits events and handles commands. A repeated read must be safe to repeat. A user gesture can open a trusted chooser. It cannot establish who may publish.
2. **Choose what ships.** A workspace dependency shares implementation between builds. Listing a package makes selection possible. Runtime use selects it, type-only use does not, and explicit linking can reserve it. Selection links **every public member**. Put public navigation and private account operations in different packages even if they share record types. Avoid prelinking speculative powers. [Selection and updates](https://github.com/expo/exact/blob/f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8/modules/AUTHORING.md#check-an-update).
3. **Supply the provider.** [Async TypeScript](https://github.com/expo/exact/blob/f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8/docs/site/pages/typescript.md) can call local operations across our three targets. A [host view](https://github.com/expo/exact/blob/f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8/modules/AUTHORING.md#build-a-widget) needs a browser implementation and native bindings. Keep the layout, calculations and editorial logic shared. Only the host-specific work earns a provider. Treat provider code as trusted platform code.
4. **Check access at three levels.** Exact checks declared requirements against app grants. The device can still refuse access. Choir’s custodian must independently authorize the current principal, object, revision, operation and destination. [Device access](https://github.com/expo/exact/blob/f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8/modules/AUTHORING.md#ask-for-access) cannot express “this reader may fork this passage today.”
5. **Review the release.** Keep the signed artifact’s `ExactModules.json`. Compare per-target inspection receipts using the pinned update checker. It checks compatibility locally. Provenance and authorization are separate. A previously unused linked sibling can become reachable in an update. Changing the native provider, interface or adding a grant requires a native release at this pin. Publish Web assets as a unit. Keep old hashed assets for open pages.

The design implication is to keep three histories independent. The platform releases providers. A Texture pins source, dependencies and its three casts. A reader owns private state such as a draft or fork. A revision of any one should explain exactly which other history it references.

## Where does the program execute?

| Option | What can evolve between client releases | Boundary and cost |
| --- | --- | --- |
| Trusted Exact app with local modules | App logic within the installed surface | Excellent for the shell and reviewed verbs. Treat accepting new trusted logic as a client release decision. |
| Desk evaluates versioned code and publishes a rendering | Arbitrary computation within the desk’s permitted environment, with output constrained by the renderer | Strong fit for ranking and layout computed once for many readers. Interaction needs local logic or a round trip. A general Exact compiler for this path remains unproved. |
| Host view mounting Exact server-driven content | Screen composition through X3RS, local calculations and interactions through X3WD | Reuse the installed host. Measure what the programs can actually express. A widget demonstration cannot establish general Exact execution. |
| Separate Exact Web publication | Independent app logic and richer interactive layouts | Requires an isolated context, constrained communication and separate native hosting evidence. Costs include accessibility, scrolling, focus, offline assets and lifecycle. |

The [upstream demo](https://github.com/expo/exact/blob/f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8/docs/site/pages/sdui.md) distinguishes these payloads. The [Choir port experiment](../evidence/exact3-port-texture.md) found stock mobile mounts displaying fallback, while custom bindings worked. Two calculations even displayed the same 180 with different inputs. Preserve the program, inputs and revision behind a visible answer.

**Recommendation.** Use App Modules for the trusted ends of an interaction. Keep arbitrary Texture source first-class. A constrained projection is useful when it faithfully expresses the source. When it cannot, expose that gap. Do not turn the available widgets into the authoring language again. Leave general on-device execution open. Neither an Engineering capsule per page nor arbitrary downloaded provider code follows from choosing Exact.

## One edition through the whole system

- India publishes a revision that transcludes a Mumbai story. World imports India’s layout technique at a pinned revision. The front page pins World and chooses a different ordering. A code import shares a technique. A transclusion preserves a distinct work and its provenance. Forking on edit gives the importer an independent history. No import conveys access to the source desk’s data.
- The front page RLM uses its REPL to revise the pastcast, nowcast, forecast and the ordered story. Ship the resolved dependency graph with stable part IDs. Reuse the existing design first so a changed ranking can be judged separately from a changed visual treatment.
- A proposed host view receives a resolved public rendition and scoped part handles. An event such as “ask about this part” identifies a handle. The shell resolves the mounted revision and opens the reader’s private conversation. The guest gets no chat text, session or generic verb dispatcher. A fork or a revision of the original is a separate authorized action.
- On replacement, retire outstanding calls and subscriptions. Discard late replies. On account change or revocation, remove inaccessible material. Retain an earlier rendition after a failed update only while access remains valid. Keep transient reading position separate from authored inputs and durable reader edits.
- If a technique needs a new device capability, Engineering can investigate it in isolation. Promote a reviewed provider through platform release. Ordinary editorial improvements remain Texture revisions.

## What would count as learning?

For the first front page, attach the editor’s own comparative forecast to
the edition before publication. Pin the ordered story revisions, competing
omissions, pastcast, nowcast and layout source. Preserve each contributor’s
forecast by reference. The [four port forecasts](../learning-engine.md#one-port-closure-at-four-scales)
illustrate why a story’s accuracy and the editor’s judgment of importance
need independent settlement. The following test concerns presentation.

The [three casts and four strokes](../learning-engine.md) answer different questions. The pastcast explains prior editorial judgments and what later evidence changed. The nowcast identifies today’s stakes. The forecast states what the editor expects to matter next. The story makes that judgment visible.

For example, a desk believes that an ongoing port closure deserves the lead ahead of a newly announced tariff. **Forecast** before publication which placement will better prepare readers to explain the consequential change by the following edition, with a probability, horizon and comparison. Freeze both orders against identical available stories and design. **Outcome** uses later independent reporting and blind assessment of what each edition equipped the reader to understand. Preserve unresolved cases. **Lesson** records which supply constraints mattered and proposes one reusable change. **Trust** adjusts how much compute or editorial weight to invest in that desk’s next judgment. A higher score gives no additional access to Mail or publication rights.

## Deletion and the decisive research question

[Exact 3 staging](../../mobile/Autoradio3/stage-app.sh) still copies brush assets and TypeScript from AutoradioLab, including Texture v2/v4 readers. Move remaining useful logic into independently owned shared source. Retire old readers as their responsibilities are replaced. Inventory release jobs, entry points and package builders before removing their trees. Do not design a Svelte mount adapter. Preserve durable user work and stable references through the new client.

Apply [K26 release evidence](../definitions/choir-exact-mobile-and-release-2026-12-27.md) on each replacement surface. Require clean builds without the retired tree, real signed-in and public journeys, accessible navigation, playback continuity, acceptable latency and a rehearsed rollback to a known good artifact. A Web cutover alone cannot retire the mobile build.

**Can a desk invent a layout and an interaction that nobody encoded in a host provider, then can another desk import and alter that technique without a client release?** Require replay of the older edition, denial after revocation, and parity of meaning on all three hosts. If only ranking data changes, we have proved editorial control. If every invention requires a new native view, we have proved a component library. Neither alone settles programmatic Textures.
