# Self-development on a site, and platform updates taken with no agent

Standing: undecided | kind: wanted | settled-by: nothing yet; one agent's reading of the code at origin/main 062de8d33 on 2026-12-09 and the lead's host readings of the same day; review r1 (seat 1 and seat 2) rejected the first draft, and this third revision answers both, not yet re-reviewed | note: section 4 holds the choice and section 9 the stations, with the defaults the work proceeds on; section 11 is an unreviewed addendum of 2026-12-10 for servers that differ in hardware

Class of this file: green (a design). Nothing in it is built. Owner rulings
it serves, 2026-12-09:

- **R13**: "computers on Node A should be able to do self-development. It
  should be totally identical ... we should be converging towards Node A and
  Node B are identical." Read: what a computer can do must not depend on the
  server that carries it.
- **R14** (about 13:50Z): "I don't think we should need to have to rebuild
  the user's computer's patch with every platform update ... it should be
  able to just take the new updates automatically." Read: a platform update
  is taken mechanically, with no desk and no model call, while the applied
  changes still apply.
- **R15** (about 13:55Z): "it can become an ordinary computer, but we should
  see if we can keep it divergent. I think it's good to have a divergent test
  computer as well." Read: the drill computer (59c902c5) is not reverted. It
  stays the standing divergent test computer and is the acceptance case for
  R13 and R14. Reverting it is a fallback only, and the owner is told first.

## 1. Platform updates with no agent (R14)

The ontology's rule ([computer-ontology](../computer-ontology.md), "Platform
Updates To Divergent Computers") is that an update rebases the platform delta
into the user's delta. The mechanical path for that **already exists**:
`internal/agentcore/clean_rebase.go` (owner ruling 2026-11-04, "clean
rebases without approval"). It runs:

1. **Apply with no model.** `sourceproj.Reapply` runs `git apply` of the
   applied change's own patch onto the booted base (clean_rebase.go:183-189).
2. **Build.** The host build (`cleanRebaseHostBuild`, clean_rebase.go:465).
3. **Verify.** A platform verdict records the mechanical fact. Corpusd admits
   the acceptance only if the receipt, both bundles on the tape, the prior
   decision, the deployed base and the host build agree
   (internal/platform/clean_rebase.go:72-145).
4. **Switch.** The materializer applies it with the planned restart.

A rebase notice is minted whenever `cleanRebaseBeforeNotice` returns
`hold = false` (clean_rebase.go:137-211). That is **not** only a conflict or
a failed build or step (review r1, seat 2): it is also no operation store
(:138-140), an operation it cannot read as applied (:172-175) or whose patch
it cannot read (:176-179), a mode that does not authorize a proposal
(:169-171), the applied change's base not being the stack base (:180-182),
an ended or wedged clean rebase for the pair (:216-256), and a pair past the
32-deep chain (below). A package operation returns `false` too (:149-150),
but it is outside the source stack. The list of what can fall through at
home follows. The notice goes to Texture. Texture casts management with `rebase_notice`
(internal/agentcore/texture_rebase_notice_cast.go). Management casts an
engineering assignment that claims the pair (operation, booted base)
(engineering_assignment_runtime.go:407-434 and
internal/store/rebase_notice_claim.go). Its capsule gets the old patch as a
rebase offer (rebase_offer.go), **even when the patch applies cleanly**.
That is the path that turns a rebase notice into a management to
engineering run. The drill computer's own document puts it at about 500
model calls a base (the lead's reading of that document).

**Why it did not keep the drill computer off the model route:**

- **On the site, the build is refused.** The relay closes host builds
  (internal/siterelay/routes.go:20-26 names "host builds" as closed on
  purpose). `cleanRebaseHostBuild` gets a 403. `runCleanRebase` fails, and
  the pair's operation is closed failed. The next timer fire finds the ended
  operation and mints the notice (the ended branch, clean_rebase.go:250-255).
- **The bound is one attempt per (operation, booted base) pair**
  (clean_rebase.go:41-47). Once a notice exists, the model route owns the
  pair (clean_rebase.go:141-145). So every deploy that moves the base costs
  one model round, up to `RebaseNoticeMaxAttempts = 3` notices per pair
  (internal/types/commitment_rebase_notice.go:34). A deploy retry on the same
  base mints no new pair. "Once per base, not once per retry" already holds.

**At home it can also fall through to the notice**, each with its line:

- the patch does not apply (clean_rebase.go:188);
- the applied change's base is not the stack base (clean_rebase.go:180);
- the mode is off (clean_rebase.go:169);
- the host build fails or times out (40 min), or is not admitted within
  20 min, under the 6 GiB memory floor;
- a deploy lands during the 90-minute attempt budget. Admission then refuses
  because the receipt's base is not home's deployed image
  (internal/platform/clean_rebase.go:125);
- **after 32 chained clean rebases** (`cleanRebaseMaxChain`,
  internal/platform/clean_rebase.go:38 and 231). The 32nd clean rebase in a
  row with no owner or consensus decision between is refused, and that base
  goes to engineering. The engineering run's acceptance is a consensus
  decision, a new root, so the next 32 bases are mechanical again. The cost
  is **one model round per 32 base moves** (corrected after review r1, seat
  2; the earlier text said every base thereafter, which is wrong). At
  several deploys a day that is a model round every week or so. R14 forbids
  even that. Station SD2 removes the depth walk.

Holds such as a live capsule, a streaming snapshot or another open operation
do **not** spend the pair. The timer rechecks (clean_rebase.go:160-167, 190-193).

### What spends the pair today, and SD2b (review r1, blocking 1b)

Today **any** failure after the operation opens spends the pair:
`runCleanRebase` closes it failed, and `cleanRebaseExisting` sends an ended
operation to the notice (clean_rebase.go:250-256).

- **Transient refusals spend it too.** A 429 (`queue_full`,
  `computer_busy`, and the owner budget of section 5) becomes
  `errHostBuildPending` (self_development_host_build.go:158-161).
  `cleanRebaseHostBuild` polls it until the 90-minute budget ends
  (clean_rebase.go:465-480), and then the pair is failed.
- **So R14 does not hold today** against queue pressure, a host restart, a
  skew window or a 403. Section 7 cannot be met until SD2b lands.

**SD2b: only a terminal cause spends the pair.**

- **Terminal (spends the pair, then the notice):**
  - the patch does not apply;
  - `build_failed`, `build_timeout`, a recipe or tree refusal;
  - `receipt_refused`;
  - a verification failure;
  - a decision refused by corpusd for a reason other than those listed under
    transient.
- **Transient (does not spend the pair, and mints no notice):**
  - a 429 of any reason;
  - `not_admitted` (memory);
  - `interrupted_by_host_restart`;
  - a 403 or 409 from the placement fence while the computer moves. Today
    every 400 and 403 becomes the terminal `request_refused`
    (self_development_host_build.go:162-163); SD2b splits it by the reason
    code (`placement_site_mismatch`, a stale epoch, `service_restricted`
    are transient; a malformed request stays terminal);
  - `host_builder_unconfigured` and the relay's `service_restricted` (until
    SD1);
  - `base_moved` when home's deployed base is newer than the booted one;
  - the admission refusal "the receipt's booted base ... is not the host's
    deployed guest image" (internal/platform/clean_rebase.go:125), and the
    image refusal at :139;
  - transport errors;
  - the attempt budget ending while only transient causes were seen.
- **How, under the no-resumer rule.**
  - The operation is closed failed with `TerminalError` prefixed
    `transient:` and the cause.
  - The idempotency key gains a generation:
    `clean-rebase:<op>:<base>:<n>` (clean_rebase.go:69). `cleanRebaseExisting`
    reads an operation that ended `transient:` as "open generation n+1 on
    this fire". It never resumes the old operation.
  - An operation found open with no live driver at boot is still closed
    "interrupted by a restart" (clean_rebase.go:239-249). That close counts
    as transient.
  - The next generation is opened only by the live timer, after the stay-up
    interval. That is the rule the notice's re-mint already follows
    (rebase_notice.go:32-38): a new occurrence under a new id, never a
    resumption.
  - Generations are not bounded by count. A transient cause costs a build at
    most, and no model call. A pair whose base is no longer home's deployed
    base becomes moot when the computer refreshes to a new base, which makes a
    new pair.
  - Log volume: every transient close is logged with its cause, so a loop is
    seen.

### Is the base Node A boots the base home builds on? (review r1, blocking 1a)

- **Home's checks.** Admission compares the receipt with **home's**
  `DeployedBase()` (internal/hostbuild/service.go:803; clean_rebase.go:121-139).
  The build resolves the booted manifest digest against home's deployed image
  or home's retained releases (`resolveBase`, service.go:399-440).
  Under (b) that is right: the build runs at home. Under (a) it is not, and
  section 2 says what replaces it (review r1, seat 2, blocking 2).
- **The manifest is a text file of store paths and the commit**
  (`guestImageManifest`, nix/autoputer-vm.nix:78-90). Store paths are
  input-addressed, so two hosts that build the guest image from the same
  go-choir commit with the same flake lock write byte-identical manifests.
  COLD-MOVE.md already requires the same store path on both hosts.
  **Not yet shown on the hosts.** Check, read-only, on each host:
  `sha256sum /var/lib/go-choir/guest/guest-image-manifest` (the two must be
  equal).
- **If they differ, the build cannot run.** Every site build is refused
  `base_moved` (the booted digest is in neither of home's lists). Under SD2b
  that is transient and holds with no notice. SD1 adds the detector: vmctl's
  health counts site computers whose booted manifest digest home does not
  hold, so a lasting mismatch is seen and not silently held.
- **The order of deploys.** Home deploys first. Then CI's step "Node A
  follows the deploy" rebuilds Node A on home's deployed commit
  (ci.yml:1797-1806, `continue-on-error`, 22 minutes). Home's vmctl gives a
  site computer a new release only once the site holds home's release
  (the same comment, and the release equality in COLD-MOVE.md).
  So a site computer never boots a base ahead of home.
- **The windows that remain:**
  - **Node A's follow fails.** Its computers stay on the old base, so no new
    pair arises and nothing happens. The cost is staleness, not a model run.
  - **Home deploys again during an attempt.** The build may still run on
    the retained release, but admission refuses because the receipt is not on
    home's deployed base. Under SD2b that is transient. The computer's
    refresh to the newest base opens a new pair.
  - **Residual R5.** Home's release retention must keep the release a
    **site** computer booted. The retention rule keeps "every release a
    running computer needs" (service.go:54-62). Whether it counts computers
    on a site is not read here.

### Precondition: does the drill computer's patch apply to 062de8d33?

Not shown. The lead runs this read-only check before SD1.

- **Inputs:**
  - the drill computer's id;
  - the drill account's key, used through the public staging address. The
    guest's API is `/api/computers/<id>/self-development/...`
    (api_self_development.go:77);
  - a go-choir checkout holding both commits.
- **Steps:**
  1. `GET /api/computers/<id>/self-development/operations` lists the
     operations. Take the applied top: its `operation_id` and its bundle's
     `source_patch_base_commit`, which is the stack base.
  2. `GET /api/computers/<id>/self-development/operations/<op>/source-patch`
     returns the patch bytes, bound to the bundle's sha256.
  3. In a scratch clone: `git -C <clone> checkout -q 062de8d33 && git -C
     <clone> apply --check <patch>`.
- **What it shows.** That is `sourceproj.Reapply`'s test
  (internal/sourceproj/reapply.go:32-52, the same `git apply` onto the
  booted commit). Exit 0 means clean. Anything else means the pair goes to
  engineering by right, and R15's proof needs a base the patch applies to.

**The dates.**

- **Clean rebases write no `consensus_decisions` row.** Only the standing
  poster inserts there (standing_consensus.go:485). A clean rebase is
  admitted under `platform-clean-rebase:` authority by the owner-act gate
  (internal/platform/clean_rebase.go). So "last decision 11-29" does not date
  the stack.
- **The base f7c88b97d in the document is most likely the projection's
  base, not a build.** A base change that leaves the patch's paths untouched
  is `stack_rematerialized` (sourceproj.go:68-73). It moves the projection to
  the booted base with no decision and no build, while the **served** build
  stays on the old base. That fits the facts: the site refuses every build
  since 12-07, and the document still names a 12-08 base. **INFERENCE,
  unread on the tape.** The tape's clean-rebase operations after 11-29 would
  settle it.

**A computer with no applied operation does nothing beyond the refresh.**
An empty stack reconciles to `StateBase` (internal/sourceproj/sourceproj.go:54).
`rebaseStackBase` acts only on `stack_base_moved` or on a
`stack_rematerialized` stack served on an older base
(internal/agentcore/rebase_notice.go:122-132). `armRebaseNotice` returns
before arming (rebase_notice.go:142-144). The timer, if armed, mints nothing
(rebase_notice.go:249-251). A `genesis-` operation is skipped too
(rebase_notice.go:253).

**Why `computer_self_development_modes` reads `propose_only` while the drill
computer applies.** It is a legacy stored value. `CanonicalSelfDevelopmentMode`
reads `propose_only`, `accept_once`, `qualified_consensus`,
`standing_consensus` and no row as **apply**
(internal/platform/self_development_modes.go:26-48: "never written again;
rows that carry them stay as they are"). The table is not stale, and apply is
not recorded elsewhere. A raw read of the column misleads; read it through
the normaliser.

**Can the rebuild be avoided, or made cheap?**

- **It cannot be avoided.** The applied patch is Go source compiled into the
  one binary `bin/autoputer` together with the base, so a new base needs a
  compile. What R14 forbids is the agent, and the mechanical path has none.
- **It can be made cheaper.** `.#autoputer` is `mkGoService` over
  `goServicesAll` (flake.nix:345-370, 478). That is **one derivation that
  compiles all ~22 commands** (corpusd, vmctl, gateway ...) to produce
  autoputer and desk-worker.
- **Nothing survives a base change except the fixed-output dependencies.**
  The Go vendor set (`vendorHash`) and the npm deps (`npmDepsHash`) are
  reused: a patch cannot touch go.mod or package-lock (types.go
  recipeFiles). Everything else is stamped with the commit: Go `ldflags`
  Commit and BuiltAt (flake.nix:233-237), and the frontend's
  `VITE_CHOIR_BUILD_SHA` (flake.nix:285). So every new commit recompiles the
  Go services and rebuilds the frontend in full. Nix keeps no Go build cache
  across derivations.
- **Same base and same patch reuse the store output.** The synthetic commit
  is reproducible (util.go, H12), so a second computer with the same
  (base, patch) pair, or a retry, is a nix store hit even though its job id
  differs.
- Station SD3 (orange, after the measurement in section 6) adds a host-build
  installable that compiles only `cmd/autoputer` and `cmd/desk-worker`.

### Facts from the hosts

Quoted from the lead's read-only reading, 2026-12-09 about 14:00Z. Sources:
home's control database (tables placements, consensus_decisions and
computer_self_development_modes); Node A's `vm-state/*/guest-release.json`
and its site-follows-commit. Ids are shortened.

- **Placements.**
  - Node A holds 5 computers (03335285, 44332a88, 59c902c5 the drill
    computer, 648295f0, 6c50d6e5) and the two services.
  - Home holds 1 computer (1355b83b).
- **Running on Node A.**
  - 44332a88, 59c902c5 and 648295f0 run release x3s756a1…, launched 10:53 to
    11:01Z after the train 6 deploy (Node A follows 062de8d33).
  - 03335285 and 6c50d6e5 have data images and no current launch record.
  - A stale record for 1355b83b (12-06) is still on Node A.
- **Consensus decisions per computer** (all time):
  - 59c902c5: platform 51 (last 2026-11-29 00:56Z), package 12 (last 11-09);
  - 6c50d6e5: package 9 (last 11-09);
  - e80d229b: platform 1 (11-03), and it has no placement today;
  - no other computer has a decision.
  - **INFERENCE:** only the drill computer carries applied platform changes.
    6c50d6e5 carries package installs, which need no host build. The count is
    an upper bound on applied changes.
- **Modes.** Every row reads propose_only (last updated 11-02 to 11-04).
  **Settled above:** that value reads as apply.
- **The drill computer's base.**
  - Its document names platform base f7c88b97d (2026-12-08 07:03Z), after the
    move to Node A (2026-12-07 about 05:35Z).
  - Rebase attempts onto each later base, up to 062de8d33, failed at the host
    build.
  - It boots the same platform release as the others. **INFERENCE:** its
    applied app layer is what lags.
- **Computers with no applied changes** take the refresh and nothing else.
  **Confirmed in code above.**

## 2. What the route lets a site computer make home do, and the trust chain

- **Today.** A done build's `Result` is signed once, under the
  **platform-control** key (`Signer`, internal/hostbuild/service.go:38 and 577; `NewAuthorityReceipt` requires the signer domain
  `platform-control`, internal/selfdevprotocol/control.go:363, and
  `Verify` requires it again, control.go:376).
- **Three readers.**
  - The guest verifies with the platform-control public key: `VerifyJob` at
    internal/agentcore/self_development_host_build.go:178 and 282.
  - Corpusd's consensus poster verifies with the **same** platform-control
    key, the private key it holds itself (standing_consensus.go:580;
    event_runtime.go:62 says the poster signs "with the same platform-control
    key as mode receipts, event heads and host builds"). There is one key,
    not two.
  - The clean-rebase admission reads the job from the **in-process** service
    and checks state, operation, bundle, base, patch and image, with no
    signature check (internal/platform/clean_rebase.go:128-139).

For option (a):

- **The platform-control key does not move to Node A.** That would be a red
  owner act, and nothing needs it.
- **A site key signs.** Node A already has its site signing key
  (`/var/lib/go-choir/site/site-signing-key`), the key its relay signs with.
- **Where the site's public key lives, and how home gets it** (review r1,
  seat 2, blocking 1). Home's `sites` table does **not** hold the public key.
  It holds `host_key_id` only (internal/placement/store.go:94-96), which is
  `"ed25519:"` and the hex SHA-256 of the raw public key
  (`siterelay.KeyID`, internal/siterelay/proto.go:128-133). The relay today
  carries the public key in every signed request (proto.go:206-219), the
  verifier derives its id (proto.go:282), and home's ingress refuses unless
  that id equals the column (internal/siterelay/ingress.go:135; the column is
  read at registry.go:33-41). SD4 does the
  same for a build, with no new column:
  - the site-signed receipt carries the site's raw public key;
  - corpusd recomputes `siterelay.KeyID(pub)` and requires it to equal the
    receipt's `Signer.KeyID` **and** the `host_key_id` of the site that the
    computer's placement names at its current epoch, with that site
    `active`. The placement is read in the admitting transaction;
  - then it verifies the signature with that key.

  The key is trusted because its hash was enrolled, which is the trust the
  relay already rests on. Re-keying a site (a new `host_key_id`) invalidates
  its earlier signatures for new admissions, which is intended.
- **The receipt domain.** `AuthorityReceipt` hardcodes `platform-control`
  in **both** the constructor and the check: `NewAuthorityReceipt`
  (internal/selfdevprotocol/control.go:363) and `Verify` (control.go:376).
  `Verify` also takes one key and checks only that `Signer.KeyID` is
  non-empty, not that it names that key. SD4 changes `Verify` to take a
  resolver, select by (domain, key id), and accept `site-build` only with a
  key the resolver returns for that id. Corpusd already has the shape:
  `ControlKeyResolver` resolves (domain, key id) for platform-control
  (internal/platform/event_runtime.go:54-59). The `site-build` resolver is a
  second entry backed by the placement and `sites` reads above.
  `hostbuild.VerifyJob` takes one `ed25519.PublicKey`
  (internal/hostbuild/service.go:686) and gets the same resolver.
- **Accepted only for its own computers.** Corpusd accepts a site-signed job
  **only for a computer whose placement names that site at its current
  epoch** (`placement.ServesRelayed`, internal/placement/relayed.go:33, the
  same rule the fence applies through placement_fence.go:127-141).
- **The base a site build is checked against** (review r1, seat 2,
  blocking 2). Today the admission takes **home's** deployed base: the
  receipt's booted base must equal home's deployed commit
  (internal/platform/clean_rebase.go:121-125), and the job's image digest
  home's deployed digest (:139). A site-built job on the site's base would be
  refused whenever the site's release is not home's current one. SD4
  replaces `CleanRebaseHost.DeployedBase()` with
  `DeployedBaseFor(ctx, computerID)`:
  - **placed at home:** as today, home's manifest file;
  - **placed on a site:** the release the site reports for that computer
    and as its own current release (the site's status answer,
    internal/vmctl/site_mode.go:299-321, `RunningRelease` and
    `GuestRelease`), read by home's vmctl and recorded with the placement.
    The **digest** is never the site's word: it is the digest of **home's**
    copy of that release's manifest, from home's current or retained
    releases (the list `resolveBase` reads, service.go:399-440). A site may
    boot only a release home holds (COLD-MOVE.md:213-231, the release
    equality), so home has that copy unless retention dropped it (R5). A
    missing copy refuses as transient (SD2b), never by a guess;
  - the guest's own report (`effective-release`,
    internal/vmctl/reported_release.go) is not used: its own comment calls
    it "a report, not an authority".

  Under (b) none of this is needed: the build runs at home, and a pair
  arises only after the site boots home's release (section 1, the order of
  deploys).
- **It adds no trust a site does not already hold.** The site runs the
  computer's memory and disk and can alter its process at will. The one new
  thing is that a site's build **outlives the placement** once its
  acceptance is on home's tape.
- **Re-verified by digest on every move off the signing site** (review r1,
  seat 2). The move route takes any active target site, not only home
  (internal/vmctl/cold_move.go:184, 206). So the check runs on **every**
  move whose target is not the site that signed the computer's applied
  build, home or another site. The target's builder (home's under (b) or
  for home; the target site's under (a)) rebuilds the same (base, patch) and
  compares the closure NAR digest; a mismatch refuses the move. The Go build
  is reproducible; the frontend bundle must be checked; residual R2. With
  only home and Node A today the two rules are the same; the general form
  costs nothing now.
- **Code that changes:**
  - `hostbuild.Signer` and `VerifyJob`: one key becomes a resolver (the
    platform-control key, or the placed site's enrolled key);
  - `selfdevprotocol` control.go:363 **and** :376, and platform_update.go:
    the `site-build` domain, and `Verify` binding the key id to the key;
  - `platform.HostBuildJobs` and `CleanRebaseHost`: a reader that takes the
    site-signed job from the tape. The guest writes it as an input artifact,
    next to the clean rebase receipt and the consensus request;
    `DeployedBase()` becomes `DeployedBaseFor`;
  - `standing_consensus.go:534-600` and `platform/clean_rebase.go:121-145`:
    verify the site signature, the key id against `sites.host_key_id`, the
    placement, and the placement's base;
  - home's vmctl: record the site's reported release per site computer
    where corpusd can read it (one column on the placement, written only by
    vmctl, the table's writer);
  - the guest learns its host's build key the way it learns its other host
    facts. The host already fully controls the guest, so the guest's check
    of a site signature is integrity, not trust; the trust check is home's.
- **Convergence is staged.** Even after (a), a site-signed build and a
  platform-signed build are two trust chains:
  - **(a) makes the builders alike, not the signatures.** Home's builds are
    still signed by platform-control.
  - **Full identity is a later step.** Home would sign its builds with its
    own site key through the same `site-build` domain, and platform-control
    would stop signing builds. Until then, what differs is named rather than
    hidden.

## 3. What Node A lacks for (a), and the effort

| Need | Node A today | Work | Days |
| --- | --- | --- | --- |
| A git checkout holding every retained base commit (`clone --local` then `checkout <base>`, util.go) | none. It has the flake input as a store path, with no history | a site unit that keeps a checkout fetched at each site follow | 0.5 |
| The build service | none (no corpusd) | run `hostbuild.Service` in a small site unit, or in site vmctl, with a site signer and a local blob dir. Bases come from its own `guest-releases` (already there) | 0.5 |
| The guest's route to it | the relay forwards everything to home, and host builds are closed | the relay answers `selfdev-builds` and `platform-updates/blob/<digest>` **locally on the site** (blob: local first, then home). The guest code is unchanged | 0.5 |
| Admission at home of a site-signed job | none | section 2: the key by enrolled id, the `site-build` domain at control.go:363 and :376, the placement, `DeployedBaseFor` and vmctl's record of the site's release | 1.5 |
| The guest's key set | platform-control only | section 2 | 0.5 |
| CPU, IO and memory bounds on builds | `max-jobs 12`, `cores 0`; nix-daemon is not Choir's to configure | section 5 | 0.25 |
| Mirrors 8088/8089 | none | **not needed by the mechanical path**. Needed only when engineering runs a capsule (COLD-MOVE.md, named residual), and a separate egress question | 0.5-1, later |
| The shared-host rules | `docs/node-a-shared-host.md` (owner decision 2026-10-09, its line 5): Node A is shared with another project, and Choir's use of it was "only the builder" (its line 22) for Node B's own builds. That doc does **not** carry the words "must never build guest-authored code": they are only in the code comment at internal/builder/builder.go:100-108, which governs Node B's remote builds to `node-a-builder`, and that rule stays. SD4 updates both, the doc to state Node A's site role and R13, the comment to say it is about Node B's remote builds | **A judgment for the owner to confirm:** R13 permits building Node A's own computers' patches on Node A. SD4 builds guest-authored code in a nix-daemon whose store is **shared with the other project**. Sandboxed, but a shared daemon and store. Default until the owner confirms: SD4 is not started | 0 |

**Estimate: about 4.5 days of building**, plus two red review rounds, so 6
to 8 calendar days. Option (b) is **about 1 day**, plus section 5's
mechanical lane and SD2b, which R14 needs whichever option builds.

## 4. The choice: (b) first, then (a)

(a) is more than a day, and Node A cannot carry the builder with what it has:
no checkout, no build signer, no admission of a site's build, and a written
rule against guest-authored builds there. By the brief's own rule, (b) goes
first, then (a). Reasons:

- **R13 is about abilities, and (b) delivers them now.** A site computer
  gets the same self-development and the same mechanical update as a home
  computer, through the same route.
- **(b) adds no new class of code on the database host.** Home already
  builds patch-supplied code for its own computers. (b) widens **who**, by
  placement, may ask. The bounds of section 5 cover that.
- **The paper is not refused at the build route** (corrected after review
  r1, seat 2). `HandleHostBuilds` checks only the capability
  (internal/platform/host_build.go:90-121) and never calls
  `platformComputer`. The paper is refused later, at the decision
  (standing_consensus.go:254-255) and at the clean rebase admission
  (internal/platform/clean_rebase.go:76-77). So a platform computer's guest
  can ask home for a build today; nothing it builds can be applied. That is
  true before and after (b), and the paper is at home, so (b) does not
  change it. SD1 adds the same refusal at submit, so a platform computer
  spends no build: it is a correctness refusal, one line.
- **(a) is still where it converges** (R13 "converging"): each host builds
  for the computers it carries, and the database host stops building site
  patches.
- **(b)'s relay entry is temporary.** SD4 takes it back out, because the
  route then terminates on the site.

## 5. The bounds on what a stranger can cause (part of SD1)

They bound what a stranger can cause. They are not limits on our own model
calls.

### CPU and IO weight below the database

- **The weight goes on nix-daemon.** Builds run in its cgroup, not
  corpusd's, because the daemon forks the builders.
- **Home.** Add `CPUWeight = 20` and `IOWeight = 20` to the existing block
  `systemd.services.nix-daemon.serviceConfig` (nix/node-b.nix:942-947, which
  holds `MemoryHigh 6G`, `MemoryMax 7G`, `MemorySwapMax 0` and
  `OOMScoreAdjust 1000`). PostgreSQL keeps the default weight of 100.
- **Not in nix/choir-host.nix** (corrected after review r1, seat 2). Node A
  does not import that file: its private configuration imports only
  nix/choir-site.nix, nix/choir-site-pins.nix and nix/choir-site-seam.nix
  (nix/choir-host.nix:5-8). The file both hosts import is
  nix/choir-site.nix (its line 7 says both import it). So SD1 sets the weights in node-b.nix, and
  SD4 moves the whole block, memory bounds and weights, into
  nix/choir-site.nix so the two hosts share one definition.
- **Corpusd's own children are not moved.** They are git and
  `nix-store --export`: light CPU, a few hundred MB of IO. A scope through
  `systemd-run --scope` would need corpusd to reach systemd over D-Bus from
  under `commonServiceHardening`, and that is not shown to work. So it is
  dropped.
- **What the weight may stretch.** Deploy builds go through the same
  daemon, so under contention they get slower:
  - `prebuild-staging` has 45 minutes (ci.yml:1663);
  - `deploy-staging` has 60 minutes (ci.yml:1727);
  - on Node A (SD4), the follow build's 14-minute bound inside CI's
    22-minute step (ci.yml:1806-1808). The 14 minutes is stated at
    nix/choir-host.nix:191, a file Node A does not import; on Node A the
    follow is wired by its private configuration, so SD4 reads the bound
    there before it adds a weight.

  A weight yields only under contention, so an idle host builds at full
  speed. The first deploy after SD1 reports its prebuild time against the
  last ten.
- **Node A (SD4).** The same lines go in nix/choir-site.nix. Shared-host
  rule 4 makes this the other project's to accept.

### Who the owner is, and why it cannot be forged (review r1, blocking 2a)

- **What the request carries.** `HandleHostBuilds` has a computer id, and a
  capability verified for it (file_cas_http.go:300-301). For a relayed call
  that capability is fenced to the placement and the site
  (event_capability.go:162; placement_fence.go:129-141). The capability
  carries no owner (`ComputerCapability`, event_capability.go:23-30).
- **Where the owner comes from: home's route ledger.**
  - `computer_version_route_slots.route_slot_id` is
    `computer:<owner>:<desktop>` (table at
    internal/routeledger/sql_ledger.go:28). Its only writer is
    `routeledger.SQLLedger` (the insert and update at sql_ledger.go:225 and
    241), which only home's vmctl constructs (cmd/vmctl/main.go:309).
  - The computer id is `computer-` plus `sha256(owner \0 desktop)[:32]`
    (internal/vmctl/ownership.go:4764). corpusd already derives it this way
    (`computerIDForRouteSlot`, internal/platform/tape_sweep.go:1758-1768).
  - SD1 adds `hostBuildOwner(computerID)`: scan the route slots and return
    the owner whose derived id equals the computer id.
- **It cannot be forged.** Neither a guest nor a site writes the route
  ledger.
- **Why not `site_guests.user_id`** (review r1, seat 2 asked which).
  It would not be forged either: home's vmctl's mover is its only writer
  (internal/placement/relayed.go:71-75). But it exists only for a computer
  on a site, and the bound must hold at home too. One source for every
  placement is simpler, so SD1 uses the route ledger alone and does not read
  `site_guests`. a placement has no owner (the `Placement` row, store.go:164-180), and
  `HandleHostBuilds` binds no tap caller, so neither is a source.
- **No owner found means the strictest bucket.** That covers a computer whose
  id is a kept legacy id (ownership.go:4760-4762) or that has no slot. All
  such computers share one bucket, `unknown`, with one build at a time.
- **N computers.** An account can provision only its primary desktop
  (vmctl/handlers.go:506), so N computers means N accounts. Accounts are
  bounded by sign-up, not here. The per-site and reserved-slot bounds below
  hold the aggregate whatever N is.

### Two lanes: the mechanical lane is not counted (review r1, seat 2, blocking 3)

R14's platform updates must never meet a stranger bound, or an owner with
several divergent computers, all refreshed by one deploy, could see a clean
rebase refused by the bound. Under SD2b that refusal would be transient and
mint no notice, but it would still delay the update by a generation each
time. So the bound below applies to one lane only.

- **The mechanical lane.** A submit is mechanical when corpusd can show,
  from its own records and not the guest's word, that it rebuilds an
  already-admitted patch onto the base the computer now boots:
  - its `source_patch_sha256` equals the patch of a change corpusd has
    admitted for this computer under owner, consensus or clean rebase
    authority. SD1 adds a corpusd table
    `admitted_source_patches (computer_id, source_patch_sha256,
    admitted_event_digest, PRIMARY KEY (computer_id, source_patch_sha256))`,
    written only by corpusd, in the transaction that admits the
    `effect_accepted`. For a consensus decision the patch comes from the
    decision's host build, which the poster verified
    (standing_consensus.go:565-590) and whose job id the `consensus_decisions`
    row holds (the insert at :485); the poster also writes the job's
    `source_patch_sha256` on that row, so the admission need not read a job
    the service may have pruned. For a clean rebase it is
    `receipt.SourcePatchSHA256`, already checked against the job
    (internal/platform/clean_rebase.go:137). For an owner act, the bundle's
    patch digest.
    A computer whose applied change predates the table finds no row and
    takes the counted lane once; that is a transient refusal at worst;
  - its `base_commit` and `base_image_manifest_digest` are home's deployed
    base (under (a), `DeployedBaseFor` of section 2).
- **What a stranger can cause in it.** Builds of patches already admitted,
  each onto the one base the platform deployed. The number of distinct
  (base, patch) pairs is (admitted patches) times (our deploys); a stranger
  raises neither without passing the counted lane or the owner. A repeat of
  the same pair, such as an SD2b generation, is the reproducible commit and
  a nix store hit (section 1).
- **Its bounds.** One build per computer at a time (service.go:335-337, as
  today), the reserved slot and home's priority below. Not the owner bound,
  not the per-site bound.
- **The counted lane** is everything else: a new patch (the consensus path),
  or a base that is not the deployed one.

### The bound on the counted lane, and a durable count

- **Where:** `HandleHostBuilds` (internal/platform/host_build.go:90), before
  `Submit`, in one transaction.
- **What:**
  - one queued or running counted build per owner;
  - at most 24 counted builds started per owner in a rolling 24 hours.
- **The count is durable.** A new corpusd table `host_build_starts (job_id
  PRIMARY KEY, owner_id, computer_id, site_id, started_at)` gets one row per
  recorded job. Its rows are deleted only when older than 48 hours, never by
  the job prune (service.go:201), so the 24-hour window is exact.
- A refusal is a 429 `owner_build_budget`, which is transient under SD2b.
- **R14 does not draw on it.** R14's builds are in the mechanical lane.
  24 counted builds a day is the room for new changes, which each come from
  an engineering run. Section 7 checks that the proof computer's builds were
  all classed mechanical.

### A site cannot starve home (review r1, blocking 2b)

`MaxQueue` is 4 for the whole host (service.go:85, 339), and one worker runs
one build at a time.

- **Per site (counted lane).** At most **one** queued or running counted
  build for all computers placed on any one site. The placement is read
  from the same database as the fence. Mechanical builds are not held to it:
  their number is set by our deploys, not by the site.
- **A reserved slot.** Site-placed jobs may hold at most `MaxQueue - 1`
  slots, so a home-placed computer always finds one.
- **Priority.** `nextQueued` (service.go:490) takes home-placed jobs
  before site-placed ones, then the oldest. A running build is not stopped.
- **The worst wait is acceptable.**
  - A home rebase waits behind at most one site build: 40 minutes.
  - Waiting does not fail it. `admit` admits whenever memory allows, and
    the 20-minute queue deadline is checked only after memory refuses
    (service.go:513-545, the deadline at :539). Review r1, seat 2, said a
    queue behind serialised builds would exhaust it; it does not, because
    the deadline is not a wait limit while memory is free.
  - The 90-minute attempt budget covers 40 + 40. Past it, SD2b treats the
    expiry as transient.
- **The build timeout is set from the measurement** (seat 2, blocking 3).
  The 40-minute build timeout (service.go:86) is terminal, and the weights
  above may stretch a build under contention. So section 6's measurement is
  run **before** SD1 lands. If the measured wall time on an idle host is
  more than 13 minutes (a third of 40), SD1 raises `BuildTimeout` to three
  times the measurement and the attempt budget (clean_rebase.go:63) to the
  timeout plus 50 minutes, in the same change. Both are deadlines, which
  CLAUDE.md keeps.
- **Platform tier.** It does not self-develop (owner ruling 2026-11-06,
  internal/platform/clean_rebase.go:76), so it needs no build slot. Today
  it could still submit (section 4); SD1's refusal at submit closes that.

## 6. Measuring one build (run before SD3; the result goes in the claims)

This is the build `builder.Build` makes: one clone, the patch applied,
`add -A`, and a commit with the builder's pinned identity, message and dates
(util.go:116-138). The same (base, patch) then gives the same commit and the
same output, and the second run shows the store hit.

- **The unit.** The build runs in a transient unit with the daemon's memory
  bounds restated. `NIX_REMOTE=local` makes the builders the unit's children,
  so their CPU and memory are counted. That also **bypasses nix-daemon's own
  MemoryHigh and MemoryMax**, which is why the unit sets them.
- **Where.** Run it as root on home. On Node A, use a clone of the public
  repository in place of `/opt/go-choir`. Never run it during a deploy.

```
B=$(sed -n 's/^build_commit=//p' /var/lib/go-choir/guest/guest-image-manifest)   # the base
W=$(mktemp -d /var/tmp/sd-measure.XXXXXX)
git -c safe.directory=/opt/go-choir clone -q --local /opt/go-choir "$W/src"
git -C "$W/src" checkout -q "$B"
printf '\n// sd-measure\n' >> "$W/src/internal/buildinfo/buildinfo.go"
git -C "$W/src" diff > "$W/p" && git -C "$W/src" checkout -q -- .   # the patch; a clean tree again
P=$(sha256sum "$W/p" | cut -c1-64)
git -C "$W/src" apply "$W/p" && git -C "$W/src" add -A
D=$(git -C "$W/src" show -s --format=%cI "$B")
GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null \
GIT_AUTHOR_NAME=choir-builder GIT_AUTHOR_EMAIL=builder@choir.local GIT_AUTHOR_DATE="$D" \
GIT_COMMITTER_NAME=choir-builder GIT_COMMITTER_EMAIL=builder@choir.local GIT_COMMITTER_DATE="$D" \
  git -C "$W/src" -c commit.gpgsign=false commit -q --no-verify -m "choir-builder source patch ${P:0:12}"
for run in 1 2; do
  systemd-run --wait --pipe --collect --unit=sd-measure-$run \
    -p MemoryAccounting=yes -p CPUAccounting=yes -p MemoryHigh=6G -p MemoryMax=7G -p MemorySwapMax=0 \
    -E NIX_REMOTE=local -- \
    nix --option builders '' --option max-jobs 2 --option sandbox true \
        build "git+file://$W/src#autoputer" -o "$W/result"
done
# Each run prints "Service runtime", "CPU time consumed" and "Memory peak".
rm -rf "$W"   # drops the GC root; the outputs go at the host's next scheduled store GC
```

- **Inputs:**
  - the base commit from the deployed manifest;
  - the source checkout;
  - a small Go patch outside the refused paths (types.go `refusePath`);
  - root, because the `--option` overrides need a trusted user.
- **Reading it.**
  - Run 1 is the cost of one host build.
  - Run 2 is the store hit for the same (base, patch).
  - For "same patch, new base", repeat with a second base `B`. Only the Go
    vendor and npm dependency outputs should be reused.
- **Record:** wall time, CPU seconds and peak memory. Precommit the guess
  first as one file in `docs/calibration/claims/`.

## 7. The acceptance proof (the deployed proof of SD1, SD2 and SD2b)

- **Before.** The precondition of section 1 passes (the patch applies to the
  base), and the manifest digests of the two hosts are equal.
- **Setup.** 59c902c5 stays on Node A with its applied changes. Land any
  base-moving commit, and let the deploy refresh Node A.
- **Pass:**
  - **(i)** its tape shows a `clean-rebase-*` operation for (its top
    operation, the new base), accepted under `platform-clean-rebase:`
    authority and applied;
  - **(ii)** `sourceproj` reports `projected` on the new base, with the
    applied patch's after-image byte-equal;
  - **(iii)** no rebase notice for that pair: `StackRebaseNoticeID(op,
    base, 1)` is absent;
  - **(iv)** **zero model calls on the rebase's account** from the refresh
    until the apply. Read the gateway's per-computer call log for 59c902c5
    over that window, and exclude by run id:
    - the computer's own scheduled runs;
    - runs the owner starts.

    The count is of everything left: it must be 0, and no run in the window
    has a rebase notice or a pair claim as its trigger;
  - **(v)** the host build jobs for the pair are counted. Any transient
    generations are listed with their causes. Every job was classed
    mechanical (section 5), and no owner-budget or per-site refusal
    appears.
- **Repeat** over two consecutive deploys.
- **Fail:** any notice, or any engineering assignment that claims the pair.

## 8. A second, ordinary drill computer (proposal only, an owner-visible act)

- **Why:** for drills that must not be busy with a rebase (the A4 bind
  drill).
- **A second desktop on the drill account cannot be made.** `resolve` "can
  provision only the primary desktop" (internal/vmctl/handlers.go:506). So it
  is **a sibling drill account**, with its primary desktop.
- **Placement:** it is created at home, then cold-moved to Node A with
  the move route (docs/reference/COLD-MOVE.md).
- **Cost on Node A** at today's shape (4 vCPU, 4-8 GiB):
  - memory: 4-8 GiB, guarded by vmctl host admission;
  - disk: one sparse data image, which grows with use (host_admission.go:675);
  - Node A had 18 of 31 GiB free with five computers running (2026-12-06),
    and three run now.
  - A build on Node A under (a) needs its 6 GiB floor on top.
- **The owner decides.** CLAUDE.md keeps adversarial drills on the drill
  account. A sibling account is for non-adversarial drills only, unless the
  owner extends that rule.

## 9. Stations, classes and review

| # | Station | Class | Seats |
| --- | --- | --- | --- |
| SD1 | (b): relay entries `POST /internal/computers/selfdev-builds` and `GET .../selfdev-builds/<job>` in routes.go, and its closed-list comment (routes.go:19-29) updated. The two pins that hold the route closed change with it: the `limits` row "a self-development host build is refused" (internal/siterelay/needs.go:54) is removed, and the parity test's two `closedCall` rows (internal/siterelay/routes_parity_test.go:101-102) become `relayedCall`. No explicit fence is added: `authorizeFileCAS` already reaches `fencePlacement` and `ServesRelayed` (event_capability.go:162; placement_fence.go:127-141), so SD1 adds the test that a mismatched site and a moving placement get 403. Also: the platform-computer refusal at submit (section 4); section 5's two lanes, `admitted_source_patches`, the owner lookup, the durable count, the per-site bound, the reserved slot and priority; the build timeout from section 6; the home weights; the manifest-mismatch counter. Security-Effect trailers (siterelay is a guest-security surface) | red | two: seat 1 (agy Gemini 4 Hydrogen, or Sonnet on a rate limit), seat 2 DeepSeek v4.1 flash reading the tree |
| SD2 | the clean-rebase chain root (spec below) | red (run acceptance) | two, as SD1 |
| SD2b | transient causes do not spend the pair (section 1) | red (run acceptance; internal/agentcore) | two |
| SD3 | the host-build installable: only autoputer and desk-worker, after section 6's measurement | orange | one, seat 2 |
| SD4 | (a): site build service, relay terminating locally, `site-build` receipts carrying the site's public key, checked against `sites.host_key_id` (section 2), `Verify` at control.go:363 and :376 taking a resolver, `DeployedBaseFor` with vmctl's record of the site's release, the digest re-check on every move off the signing site, the nix-daemon block moved to nix/choir-site.nix, and the updates to node-a-shared-host.md and the builder.go:100-108 comment. Waits on the owner's confirmation (section 3) | red | two, then re-review on a blocking finding |
| SD5 | mirrors on Node A for capsules | orange, egress | one |

**The SD2 spec.**

- **Today.** The 32-deep recursive walk
  (internal/platform/clean_rebase.go:231) re-proves each link on every
  admission.
- **The change.** The proof of each link is kept instead. A corpusd table:

  ```
  clean_rebase_chain (
    computer_id,
    operation_id PRIMARY KEY,   -- the clean-rebase operation admitted
    admitted_event_digest,      -- the effect_accepted event admitted
    receipt_digest,
    root_operation_id,
    root_decision_event_digest, -- the consensus or owner-act acceptance at the bottom
    root_kind,                  -- consensus | owner_act
    created_at)
  ```

- **Written** only by corpusd, inside the transaction that admits the clean
  rebase. Never by a guest or a site.
- **Checked.** When a clean rebase's prior is itself a clean rebase:
  - the prior's row must exist;
  - its `admitted_event_digest` must equal the receipt's
    `PriorDecisionEvent`;
  - its root must still be the computer's applied lineage. The existing
    `cleanRebaseAppliedChange` check still runs.

  The new row copies the root. That is O(1), with no depth bound.
- **Replay resistance:**
  - a row binds the exact admitted event digest, so a receipt naming a prior
    that corpusd never admitted finds no row and refuses;
  - a replay of the same receipt admits the same content, by today's rule
    of content equality (internal/platform/clean_rebase.go:28-30), and the
    primary key makes the insert idempotent;
  - a revert of the root closes the lineage, because
    `cleanRebaseAppliedChange` no longer finds the prior applied.
- **Existing chains with no rows:** the first admission walks today's chain
  once (at most 32) and writes the row in the same transaction.

**Proof, rollback and expedites.**

- **Proof:** SD1, SD2 and SD2b together are proved by section 7 on staging.
- **Rollback:** SD1 to SD3 are reverts. The SD2 table is left in place,
  unused, on a revert. SD4 is a revert, plus Node A's unit removal.
- **Expedites:** every station carries `Ring-Expedite: the drill
  computer cannot take a platform base on a site`.

## 10. The brief's five questions

1. **Is the bearer capability enough for a relayed caller?** It is already
   fenced. `authorizeFileCAS` reaches the capability verifier, whose
   `fencePlacement` runs `checkRelayedSite`, then `placement.ServesRelayed`,
   for a relayed call (event_capability.go:162; placement_fence.go:127-141).
   So the first draft's "No" was wrong (review r1, both seats). SD1 adds the
   route entry, removes the two pins that hold it closed, and adds a test
   that proves the fence on this route.
2. **Should submit require consensus first?** No. The build **is** the
   capsule-verifier ballot of the decision (standing_consensus.go:534-600),
   so requiring a decision first would be circular. The clean rebase is
   build-first by design. The stranger bounds are section 5's, not an
   upstream gate.
3. **Weights and a per-owner bound?** Yes, both. Section 5 sets them: the
   owner from the route ledger, a durable count, a per-site bound and a
   reserved slot, all on the counted lane. R14's mechanical rebuilds take
   their own lane, which no stranger bound touches.
4. **Is patch-run code acceptable on the database host?** It is acceptable
   as a step:
   - it runs in the nix sandbox (no network, nixbld user), at a lower
     weight, under MemoryMax 7G;
   - it is the same class home already builds for its own computers;
   - it moves off home for site computers in SD4, once the owner confirms
     the shared-host judgment;
   - home's own computers keep building at home until a builder service VM
     exists (multi-host design 9.4).
5. **The capsule mirrors?** They are not on the mechanical path. They are
   needed only when engineering runs on a site. SD5 runs them locally on
   Node A rather than relaying them, which avoids a home egress path driven
   by a site.

## 11. Servers that differ (addendum, 2026-12-10, not reviewed)

Added after both reviews, by another author, and outside them: nothing above
changed. [Servers of any size, and a Mac as a host](heterogeneous-hosts-and-edge-2026-12-10.md)
(section 4) carries the detail. Here is what it changes for this design:

- **Section 5's nix-daemon block is now shared.** Its memory bounds come from
  `nix/choir-site-profile.nix`, imported by `nix/choir-site.nix`. They are
  computed from each server's stated hardware, and Node B's evaluated system
  is unchanged. That is the Nix half of SD4's move. **The CPU and IO weights
  did not land.** They wait for section 6's measurement, as seat 2's blocking
  finding 3 requires, and then they are two derived lines: CPU 20; IO 20 on
  flash and 10 on a spinning disk.
- **A spinning disk gets BFQ.** Without it, no io.weight binds on a SATA
  disk.
- **Node C (4 cores / 8 threads, 32 GB, two SATA HDDs) favours (b).** Its
  disk and cores make it the slowest place to build. So SD4 is limited to
  sites whose profile qualifies (flash, at least 8 cores): station SD4' there.
  Node C keeps relaying to a builder site.
- **Station BV** puts each site's hardware in its `sites` row, so home can read
  that rule. Until then the rule is applied by hand.

- **R1**: computers with legacy ids share the `unknown` owner bucket
  (section 5).
- **R2**: frontend reproducibility for home's digest re-check (section 2).
- **R3**: SD4 touches Node A's nix-daemon, which is under the other
  project's config, and builds in a store shared with it. This is the
  owner's to confirm.
- **R4**: the ~500-calls-a-base figure is the lead's reading of the drill
  document, not a count from the gateway. Section 7 makes the count.
- **R5**: whether home's release retention keeps the release a site computer
  booted (section 1).
- **R6**: the equality of the hosts' manifests and the drill patch's
  application to 062de8d33 are unread. Section 1 gives both checks.
- **R7**: a computer whose applied change was admitted before
  `admitted_source_patches` exists has no row, so its first platform update
  after SD1 takes the counted lane once (section 5). For the drill computer
  that is one counted build, well inside the bound. SD1 may instead fill the
  table once from `consensus_decisions` and the tape; not designed here.
- **R8**: whether an owner-act acceptance's bundle names its source patch
  digest in a form corpusd can read at admission is not read here. If not,
  owner-act changes take the counted lane for their first update, as R7.

## Review r1, seat 2 (on c952a0855): how each finding was closed

- **B1** (no public key in `sites`): section 2, the key carried in the
  receipt and checked by its enrolled id.
- **B2** (home's deployed base): section 2, `DeployedBaseFor`; needed for
  (a) only.
- **B3** (the owner bound against R14): section 5, the mechanical lane, and
  the build timeout from the measurement. **Disputed in part:** the
  20-minute queue deadline is not exhausted by waiting while memory is free
  (internal/hostbuild/service.go:539).
- **Non-blocking:** the 32-chain wording (section 1); the citations
  (clean_rebase.go:250-255, :125, :139); `choir-host.nix` not reaching
  Node A (section 5); the measurement's synthetic commit (already closed in
  186d12e6e: section 6 uses the builder's identity, message and base date,
  util.go:123-138, and runs the build twice before cleanup); the redundant
  fence (SD1 adds none); control.go:376 (section 2); the key id and the one
  platform-control key (section 2); the paper refusal location (section 4);
  the "only on a conflict" absolute (section 1); site-to-site moves
  (section 2); needs.go:54 and the parity test (SD1); the owner lookup
  (section 5, route ledger, with why not `site_guests`); where the
  2026-10-09 words live (section 3: builder.go:100-108, not the doc).
