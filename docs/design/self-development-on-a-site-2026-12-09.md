# Self-development on a site, and platform updates taken with no agent

Standing: undecided | kind: wanted | settled-by: nothing yet; one agent's reading of the code at origin/main 062de8d33 on 2026-12-09 and the lead's host readings of the same day; review r1 (seat 1 and seat 2) rejected the first draft and the third revision answered both; seat 1 (agy Gemini 4 Hydrogen, high) reviewed revision 3 with section 11 and raised four blocking findings, and this fourth revision (2026-12-10, re-read against origin/main 4e2890b45) answers them, not yet re-reviewed | note: section 4 holds the choice and section 9 the stations, with the defaults the work proceeds on; section 11 is the addendum of 2026-12-10 for servers that differ in hardware, now aligned with sections 5, 6 and 9; the last section says how each of seat 1's findings was closed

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
  `errHostBuildPending` (self_development_host_build.go:167-170).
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
  - a refusal from the placement fence while the computer moves. Today
    every 400 and 403 becomes the terminal `request_refused`
    (self_development_host_build.go:171-172), and the route cannot even
    tell the fence's verdicts apart: `HandleHostBuilds` answers every
    capability failure with a bare 403 (section 5, "The fence's refusals
    on this route", which SD1 fixes). After SD1 the route answers the
    fence's typed codes, and SD2b splits the 403 by them:
    `stale_placement_epoch` (already `computerevent.ErrStalePlacementEpoch`,
    internal/computerevent/http_client.go:476-478), `placement_site_mismatch`
    (a new `ErrPlacementSiteMismatch`, unwrapped beside it) and
    `service_restricted` (http_client.go:479-481) are transient; a 400 and
    an untyped 403 stay terminal. A `placement_unavailable` 503 with
    `Retry-After` already falls to the transient default branch
    (self_development_host_build.go:173-175);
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
    internal/agentcore/self_development_host_build.go:187 and 291.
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
| CPU, IO and memory bounds on builds | `max-jobs 12`, `cores 0`; nix-daemon is not Choir's to configure | the memory bounds and job count come from the hardware profile once Node A's configuration states it (section 11); the weights are SD1w; the builder's hardcoded `max-jobs 2` (internal/builder/builder.go:111-115) is removed so the profile's count holds (section 5) | 0.25 |
| Mirrors 8088/8089 | none | **not needed by the mechanical path**. Needed only when engineering runs a capsule (COLD-MOVE.md, named residual), and a separate egress question | 0.5-1, later |
| The shared-host rules | `docs/archive/node-a-shared-host.md` (owner decision 2026-10-09, its line 5): Node A is shared with another project, and Choir's use of it was "only the builder" (its line 22) for Node B's own builds. That doc does **not** carry the words "must never build guest-authored code": they are only in the code comment at internal/builder/builder.go:100-108, which governs Node B's remote builds to `node-a-builder`, and that rule stays. SD4 updates both, the doc to state Node A's site role and R13, the comment to say it is about Node B's remote builds | **A judgment for the owner to confirm:** R13 permits building Node A's own computers' patches on Node A. SD4 builds guest-authored code in a nix-daemon whose store is **shared with the other project**. Sandboxed, but a shared daemon and store. Default until the owner confirms: SD4 is not started | 0 |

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

### CPU and IO weight below the database: station SD1w, not SD1 (seat 1, blocking 4)

Revision 3 put the weights in SD1 at nix/node-b.nix:942-947. That is stale
twice over: the nix-daemon block is no longer in node-b.nix, and section 11
had already deferred the weights. Revision 4 makes one statement of it.

- **Where the block is now.** nix-daemon's memory bounds come from the
  hardware: `systemd.services.nix-daemon.serviceConfig` in
  nix/choir-site-profile.nix:149-156 (`MemoryHigh`, `MemoryMax`,
  `MemorySwapMax 0`, `OOMScoreAdjust 1000`), imported by nix/choir-site.nix,
  so Node B and every site that states its hardware share one definition.
  node-b.nix:936-952 now states only Node B's hardware. The Nix half of SD4's
  "move the block into choir-site.nix" has therefore landed.
- **The weight goes on nix-daemon.** Builds run in its cgroup, not
  corpusd's, because the daemon forks the builders.
- **SD1 adds no weight and changes no timeout.** The weights are station
  **SD1w**, which lands after section 6's measurement: two derived lines in
  the profile's block, `CPUWeight = 20`; `IOWeight = 20` on flash and 10 on a
  spinning disk (where BFQ makes it bind, section 11). PostgreSQL keeps the
  default weight of 100. SD1 keeps the 40-minute build timeout
  (internal/hostbuild/service.go:86) and the 90-minute attempt budget
  (internal/agentcore/clean_rebase.go:63) as they are.
- **Why the order** (seat 2, blocking 3 of review r1). A weight can stretch a
  build under contention, and the build timeout is terminal. So the timeout
  is set from the measurement in the same change that adds the weight, never
  before the measurement and never after the weight. See "The build
  timeout" below.
- **Corpusd's own children are not moved.** They are git and
  `nix-store --export`: light CPU, a few hundred MB of IO. A scope through
  `systemd-run --scope` would need corpusd to reach systemd over D-Bus from
  under `commonServiceHardening`, and that is not shown to work. So it is
  dropped.
- **What the weight may stretch** (SD1w reports it). Deploy builds go
  through the same daemon, so under contention they get slower:
  - `prebuild-staging` has 45 minutes (ci.yml:1663);
  - `deploy-staging` has 60 minutes (ci.yml:1727);
  - on Node A, the follow build's 14-minute bound inside CI's 22-minute step
    (ci.yml:1806-1808). The 14 minutes is stated at nix/choir-host.nix:191, a
    file Node A does not import; on Node A the follow is wired by its private
    configuration, so SD1w reads the bound there before the weight reaches
    Node A.

  A weight yields only under contention, so an idle host builds at full
  speed. The first deploy after SD1w reports its prebuild time against the
  last ten. On Node A the weight is the other project's to accept
  (shared-host rule 4); the profile's `lib.mkDefault` lets its private
  configuration say its own.
- **The builder overrides the host's job count** (seat 1, blocking 4).
  Every nix call the host builder makes carries `hostNixOptions`, which
  hardcodes `--option max-jobs 2` (internal/builder/builder.go:109-115; the
  comment at :105-106 says "2 is Node B's configured value"). Node B's
  derived value is also 2 (`buildJobs`, nix/choir-site-profile.nix:43: six
  cores over three). On any other host the literal silently overrides
  `choirHostProfile.derived.build.maxJobs`: on Node C (a spinning disk) it
  runs two jobs where the profile says one, and on a large flash host it
  runs fewer than the profile allows. It matters wherever the builder runs
  outside Node B, which is SD4 / SD4'. So SD4 (and SD4') removes the
  `max-jobs` override: the empty `builders` list and `sandbox true` stay (the
  two safety restatements the comment gives), and the job count comes from
  the daemon's `nix.settings.max-jobs`, which the profile sets. If a guard is
  wanted against a configured `max-jobs 0` (the comment's reason for a
  non-zero value), the builder reads the host's derived value from its
  config, never a literal. Under SD1 (b) the builder runs only on Node B,
  where the literal equals the derived value, so SD1 does not touch it.

### The fence's refusals on this route (seat 1, blocking 1)

- **Today the route hides the fence's verdicts.** `HandleHostBuilds` checks
  the capability through `authorizeFileCAS`
  (internal/platform/host_build.go:101 for submit, :124 for read).
  `authorizeFileCAS` (internal/platform/file_cas_http.go:300-302) returns a
  bool: `h.eventAuth.Authorize(...) == nil`. The error is discarded, and the
  route answers a bare `403 "computer capability required"`.
- **What is discarded.** `SignedCapabilityVerifier.Authorize`
  (internal/platform/event_capability.go:58-61) runs the epoch fence and the
  relayed-site check (`fencePlacement`, event_capability.go:162-164;
  `checkRelayedSite`, placement_fence.go:133-137). Its errors are typed:
  `*placement.StaleEpochError`, `*placement.SiteMismatchError`,
  `*placement.MissingError`, and `placement.ErrUnavailable` for a placement
  that could not be read (internal/placement/admission.go:34-36).
  `placement.RefusalStatus` makes the last a 503, "never a 403: a database
  blip is not a verdict" (admission.go:199-207).
- **So a database blip is a terminal refusal today.** The bare 403 reaches
  the guest's `case status == http.StatusBadRequest || status ==
  http.StatusForbidden` (internal/agentcore/self_development_host_build.go:171-172)
  as `request_refused`, a terminal build failure, and SD2b cannot split
  what the route never sends.
- **SD1's change.** `HandleHostBuilds` stops calling `authorizeFileCAS` and
  verifies directly, the way `authorizeComputerEventEpoch` does
  (internal/platform/event_handlers.go:412-419):
  - a trusted internal caller passes, as in `authorizeFileCAS` today;
  - otherwise `err := h.eventAuth.Authorize(r, computerID, scope)`;
  - on an error, `if writeFenceRefusal(w, err) { return }`
    (placement_fence.go:168-183): `ErrUnavailable` answers **503 with
    `Retry-After: 1`**, and a verdict answers 403 with its typed body and
    `X-Choir-Refusal`: `stale_placement_epoch`, `placement_site_mismatch`,
    `placement_missing`, `placement_start_not_allowed`
    (admission.go:26-31);
  - any other error stays the bare 403 `computer capability required`.

  It calls `Authorize`, not `AuthorizeEpoch`, and does not go through
  `authorizeComputerEventEpoch`: that function first requires the event
  CAS and artifact store (event_handlers.go:389-392) and an
  `EpochCapabilityAuthorizer`, neither of which the build route needs.
  `Authorize` and `AuthorizeEpoch` run the same `authorize` and return the
  same typed errors (event_capability.go:58-73).
- **The guest's reading** (`computerevent.HTTPClient.doWithResponseLimit`,
  internal/computerevent/http_client.go:467-482). It already decodes
  `{error, code}` and unwraps `stale_placement_epoch` to
  `ErrStalePlacementEpoch` (:476-478) and `service_restricted` to
  `ErrServiceRestricted` (:479-481). SD1 adds a third: a 403 with code
  `placement_site_mismatch` wraps a new
  `computerevent.ErrPlacementSiteMismatch` (the constant beside
  `StalePlacementEpochCode` at :30; the code is copied, not imported, as the
  others are, because the guest does not link the placement package). The
  host build client reaches this through `DoJSON`
  (internal/hostbuild/client.go:36 and 49). SD2b's switch then reads
  `errors.Is(err, ErrStalePlacementEpoch)` and
  `errors.Is(err, ErrPlacementSiteMismatch)` as transient, before the
  terminal 400/403 case. A 503 with `placement_unavailable` needs no client
  change: it is not 403 and not `host_builder_unconfigured`, so it reaches
  the transient default branch (self_development_host_build.go:173-175)
  already.
- **The test doubles.** `hostBuildAuth` (internal/platform/host_build_test.go:26-34)
  returns `fmt.Errorf("refused")`, which `placement.RefusalWire` maps to no
  code, so under SD1 it still yields the bare 403 and the existing
  `TestHostBuildRoutes` and `package_decision_test.go:446` keep passing
  unchanged. SD1 adds a double whose `Authorize` returns a configured
  error, and a table test on both the POST and the GET:
  `placement.Unavailable(err)` gives 503 with `Retry-After: 1` and code
  `placement_unavailable` and never 403; a `*placement.SiteMismatchError`
  gives 403 with code `placement_site_mismatch`; a `*placement.StaleEpochError`
  gives 403 with `stale_placement_epoch`. A client test drives
  `doWithResponseLimit` against a server that answers the site mismatch and
  asserts `errors.Is(err, ErrPlacementSiteMismatch)`.

### Who the owner is, and why it cannot be forged (review r1, blocking 2a)

- **What the request carries.** `HandleHostBuilds` has a computer id, and a
  capability verified for it (the subsection above). For a relayed call
  that capability is fenced to the placement and the site
  (event_capability.go:162; placement_fence.go:127-137). The capability
  carries no owner (`ComputerCapability`, event_capability.go:23-30).
- **Where the owner comes from: home's route ledger.**
  - `computer_version_route_slots.route_slot_id` is
    `computer:<owner>:<desktop>` (table at
    internal/routeledger/sql_ledger.go:28). Its only writer is
    `routeledger.SQLLedger` (the insert and update at sql_ledger.go:225 and
    241), which only home's vmctl constructs (cmd/vmctl/main.go:309).
  - `routeledger.RouteSlotID` refuses an owner or desktop that contains `:`
    (internal/routeledger/ledger.go:100-101), so a well-formed slot splits
    into exactly three parts.
  - The computer id is `computer-` plus `sha256(owner \0 desktop)[:32]`
    (internal/vmctl/ownership.go:4764). corpusd already derives it this way
    (`computerIDForRouteSlot`, internal/platform/tape_sweep.go:1763-1769).
  - SD1 adds `hostBuildOwner(computerID)`: scan the route slots and return
    the owner whose derived id equals the computer id. It reuses
    `computerIDForRouteSlot` but **not** `tapeRoutedComputers`'
    error rule: that guard fails the whole scan on one unparseable slot
    (tape_sweep.go:1773-1783), which here would refuse every build on the
    host. `hostBuildOwner` skips and logs an unparseable slot. Skipping can
    only put that slot's computer in `unknown`, the strictest bucket, so
    it fails toward the bound.
- **It cannot be forged.** Neither a guest nor a site writes the route
  ledger.
- **Why not `site_guests.user_id`** (review r1, seat 2 asked which).
  It would not be forged either: home's vmctl's mover is its only writer
  (internal/placement/relayed.go:71-75). But it exists only for a computer
  on a site, and the bound must hold at home too. One source for every
  placement is simpler, so SD1 uses the route ledger alone and does not read
  `site_guests`. A placement has no owner (the `Placement` row,
  store.go:164-180), and `HandleHostBuilds` binds no tap caller, so neither
  is a source.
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
  - its `source_patch_sha256` has a row in a new corpusd table
    `admitted_source_patches (computer_id, source_patch_sha256,
    admitted_event_digest, authority_kind, admitted_at, PRIMARY KEY
    (computer_id, source_patch_sha256))`, written only by corpusd, by the
    `mark` closure of the admitting authority, inside the transaction that
    admits the `effect_accepted` (owner_acts.go:318 takes the refusal and
    the mark; :342-348 runs the mark in that transaction, and every
    authority but the platform update enforces, so a failed mark refuses
    the admission, :327 and :343-345). The insert is
    `ON CONFLICT DO NOTHING`: a replay admits the same content. Its two
    writers (seat 1, blocking 3):
    - **Consensus.** Today `consensus_decisions` holds the patch digest only
      for a package decision (`package_source_patch_sha256`,
      internal/platform/standing_consensus.go:95); a platform decision's
      insert (:485) passes NULL for it. SD1 adds a column
      `ALTER TABLE consensus_decisions ADD COLUMN IF NOT EXISTS
      source_patch_sha256 CHAR(64) NULL` beside :95, and the poster writes
      `hostVote.job.SourcePatchSHA256` there for a platform decision. That
      job was just verified against the build request derived from the
      bundle (`hostbuild.VerifyJob`, standing_consensus.go:580), so the
      admission never needs a job the service may have pruned. The mark
      `consensusDecisionRefusal` already returns (standing_consensus.go:708-711,
      which sets `admitted_event_digest`) also inserts the row from the
      decision's `source_patch_sha256`. A package decision writes none: a
      package install is outside the source stack and needs no host build.
      A decision row made before the column has NULL and writes none (R7).
    - **Clean rebase.** `cleanRebaseRefusal` returns `"", nil, nil` on
      admission today (internal/platform/clean_rebase.go:149) and ignores
      the event digest (its last parameter is `_ string`, :72). SD1 names
      that parameter `eventDigest` and returns a mark that inserts
      `(event.ComputerID, receipt.SourcePatchSHA256, eventDigest)`. The
      receipt's patch digest is already checked against the done job
      (:137). The fixture's `judge` asserts the opposite today
      (internal/platform/clean_rebase_test.go:296-298, "the clean rebase
      branch returned a mark"); SD1 changes it to assert a mark on every
      admission and none on a refusal, to run the mark in the fixture's
      transaction, and to read the row back.
    - **No owner-act writer.** An `external-owner:` acceptance is refused
      outright (internal/platform/owner_acts.go:360-363, "owner approval is
      retired"), so no new owner act is ever admitted and none writes a
      row. A historic owner-act acceptance still roots a clean-rebase chain
      (clean_rebase.go:214); its patch enters the table with the first
      clean rebase admitted after SD1, which is R7's one counted build.
  - its `base_commit` and `base_image_manifest_digest` are home's deployed
    base (under (a), `DeployedBaseFor` of section 2).
- **What a stranger can cause in it.** Builds of patches already admitted,
  each onto the one base the platform deployed. The number of distinct
  (base, patch) pairs is (admitted patches) times (our deploys); a stranger
  raises neither without passing the counted lane and a consensus decision.
  A repeat of the same pair, such as an SD2b generation, is the reproducible
  commit and a nix store hit (section 1).
- **Its bounds.** One build per computer at a time (service.go:333-337, as
  today), the reserved slot and home's priority below. Not the owner bound,
  not the per-site bound.
- **The counted lane** is everything else: a new patch (the consensus path),
  or a base that is not the deployed one.

### The bound on the counted lane, and admission in one step (seat 1, blocking 2)

- **What:**
  - one queued or running counted build per owner;
  - at most 24 counted builds started per owner in a rolling 24 hours;
  - at most one queued or running counted build for all computers placed
    on any one site;
  - site-placed jobs of either lane hold at most `MaxQueue - 1` slots.
- **Why revision 3's order was wrong.** It checked a database count in
  `HandleHostBuilds` (internal/platform/host_build.go:90-121) **before**
  `hostbuild.Service.Submit`, while the service keeps its queued and running
  jobs in memory under `s.mu` (internal/hostbuild/service.go:284-360).
  Three faults followed:
  - **a race:** two concurrent requests for one owner or one site both read
    the count before either is recorded, and both pass;
  - **quota burned on a refusal:** `Submit` can still refuse after the
    count was taken: `computer_busy` (:335-337), `queue_full` (:339-341),
    and an invalid request such as a patch that does not decode or hash
    (:300-307) record no job, and a `base_moved` or refused path records a
    failed job that never builds (`refuse`, :316-318);
  - **idempotent retries counted twice:** a `POST` retry of a job already
    queued returns the existing job (:292-298), but the handler would have
    counted it again first.
- **The admission seam.** The bound moves inside `Submit`, at the one point
  where the job is known to be new, valid and buildable. `hostbuild.Config`
  gains an `Admit` hook, implemented in internal/platform (the hostbuild
  package keeps no database):

  ```
  type Classification struct {
      Lane       string // "mechanical" | "counted"
      OwnerID    string // the route-ledger owner, or "unknown"
      SiteID     string // the placement's site; "" when placed at home
      HomePlaced bool
  }
  type Admit func(ctx context.Context, req Request, jobID string) (Classification, AdmitTx, error)
  type AdmitTx interface { Commit() error; Rollback() }
  ```

  `Submit` takes a context and runs, in this order:
  1. `Validate` and `JobID`, as today (:285-291);
  2. **a new `s.admitMu`**, held to the end of `Submit`. Only `Submit`
     takes it; the worker and `Get` never do, so a slow admission never
     stalls a build or a status read;
  3. the idempotency check under `s.mu` (:292-298): an existing job id
     returns that job and calls no hook, so a retry is never counted;
  4. decode and hash the patch, and `refuse` (:299-318). A terminal job
     (`base_moved`, a refused path, a patch too large) is recorded as today
     and calls no hook: it never builds, so it is never counted;
  5. for a buildable job, `Admit`. It opens one transaction and in it:
     classifies the lane (section 5, two lanes), finds the owner
     (`hostBuildOwner`) and the placement (site, home), refuses a platform
     computer (section 4), reads the owner's counted starts in the last 24
     hours from `host_build_starts`, and inserts this job's row. It does
     not commit. A refusal here (`owner_build_budget`, `platform_computer`)
     rolls back and returns a 429 `RefusalError` (the platform refusal is a
     terminal 400);
  6. under `s.mu`, the in-memory bounds over the non-terminal jobs, which
     now carry their classification: `computer_busy`, `queue_full`, and new
     `owner_busy` (another counted job of this owner), `site_busy` (another
     counted job on this site) and `site_slots_full` (`MaxQueue - 1`
     site-placed jobs). Any refusal rolls back: nothing is counted and
     nothing recorded;
  7. write the patch and `persist` the job (:343-350), then `Commit`. A
     failed persist rolls back; a failed commit removes the job file and the
     patch and answers 503 (retriable);
  8. insert into `s.jobs` and wake the worker (:351-358).

  Every increase of a count happens inside `s.admitMu`, and the worker can
  only lower one, so the checks in steps 5 and 6 cannot be raced. corpusd is
  the only process that runs the service, so the in-process lock is the
  lock. A crash after step 7's persist and before the commit leaves a job
  with no row; at boot every non-terminal job is closed
  `interrupted_by_host_restart` (service.go:177-184), so it never builds
  uncounted.
- **The durable count.** `host_build_starts (job_id PRIMARY KEY, owner_id,
  computer_id, site_id, lane, started_at, state, ended_at, reason)`:
  - `lane` is `mechanical` or `counted`. Mechanical rows are recorded too,
    so section 7(v) reads the lane of every build from corpusd and not from
    the guest;
  - `state` is `active` from the commit until the job is terminal, then
    `done` or `failed`, with `ended_at` and the reason. The service gains an
    `OnTerminal(job)` callback, called by the worker after it releases
    `s.mu` (never under it), that updates the row; the boot pass that closes
    non-terminal jobs (service.go:177-184) calls it too, so no row stays
    `active` past a restart;
  - **what is authoritative for "active":** the in-memory jobs, under
    `s.mu` (step 6), because no non-terminal job survives a restart. The
    row's `state` is the record of it, for the proof and for an operator.
    The 24-hour bound reads only the rows;
  - **what counts toward 24 hours:** counted rows whose job built or tried
    to: every row except those that ended `not_admitted` or
    `interrupted_by_host_restart` before `started_at` of a build. A refusal
    never makes a row (steps 4-6);
  - rows are deleted only when older than 48 hours, never by the job prune
    (service.go:201), so the window is exact.
- **The job carries its inputs.** `hostbuild.Job` (types.go:163-181) gains
  `Lane`, `SiteID` and `HomePlaced`, set from the classification, persisted
  and on the wire (the guest learns how its build was classed; section 7
  reads it). The owner is not put on the wire; the job keeps it in an
  unexported field, which is enough because a restart ends every
  non-terminal job. `Request` does not change: the guest cannot claim a
  lane or a site.
- A refusal is a 429 with the reason leading the error, which is transient
  under SD2b.
- **R14 does not draw on it.** R14's builds are in the mechanical lane.
  24 counted builds a day is the room for new changes, which each come from
  an engineering run. Section 7 checks that the proof computer's builds were
  all classed mechanical.

### A site cannot starve home (review r1, blocking 2b)

`MaxQueue` is 4 for the whole host (service.go:85, 339), and one worker runs
one build at a time.

- **Per site (counted lane).** At most one queued or running counted build
  for all computers placed on any one site, checked at step 6 above from
  the jobs' `SiteID`. The placement is read in the admission transaction, from
  the same database as the fence. Mechanical builds are not held to it:
  their number is set by our deploys, not by the site.
- **A reserved slot.** Site-placed jobs (`HomePlaced == false`) may hold at
  most `MaxQueue - 1` slots, so a home-placed computer always finds one.
- **Priority.** `nextQueued` (service.go:490-509) sorts by `HomePlaced`
  first, then `CreatedAt`, then `JobID`. A running build is not stopped.
- **The queue deadline is measured from the head of the queue** (seat 1,
  blocking 2). Today `QueueDeadline` is set at submit, `CreatedAt +
  QueueTimeout` (service.go:314), and `admit` fails the job `not_admitted`
  as soon as memory refuses after that time (service.go:539-544). A job that
  waits 40 minutes behind another build with memory free is past its
  20-minute deadline when it reaches the head, so one sample of momentary
  memory pressure fails it at once. Revision 3 said waiting does not fail
  it; in that case it does. SD1 changes `admit` to set
  `QueueDeadline = now + QueueTimeout` when it first takes the job (the
  first pass of its loop), so the 20 minutes is the time a job at the head
  may wait for memory, which is what the deadline was for. Waiting in the
  queue is bounded by the queue's depth instead (at most `MaxQueue - 1`
  builds ahead, each under the build timeout). `not_admitted` remains
  transient under SD2b.
- **The worst wait is acceptable.**
  - A home rebase waits behind at most the one running build, because
    home-placed jobs take priority over every queued site job: 40 minutes.
  - The 90-minute attempt budget covers 40 + 40. Past it, SD2b treats the
    expiry as transient.
- **The build timeout is set from the measurement, in SD1w** (seat 2,
  blocking 3 of review r1; seat 1, blocking 4). The 40-minute build timeout
  (service.go:86) is terminal, and a weight may stretch a build under
  contention. Section 6's measurement runs before SD1w. If the measured wall
  time on an idle host is more than 13 minutes (a third of 40), SD1w raises
  `BuildTimeout` to three times the measurement and the attempt budget
  (clean_rebase.go:63) to the timeout plus 50 minutes, in the same change
  as the weights. Both are deadlines, which CLAUDE.md keeps. SD1 changes
  neither: with no weight, SD1 does not stretch a build.
- **Platform tier.** It does not self-develop (owner ruling 2026-11-06,
  internal/platform/clean_rebase.go:76), so it needs no build slot. Today
  it could still submit (section 4); SD1's refusal in `Admit` closes that.

## 6. Measuring one build (run before SD1w and SD3; the result goes in the claims)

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
    mechanical: its `host_build_starts` row reads `lane = mechanical`
    (section 5), and the job's `Lane` says the same. No `owner_build_budget`,
    `owner_busy`, `site_busy` or `site_slots_full` refusal appears in
    corpusd's log for the computer.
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
| SD1 | (b): relay entries `POST /internal/computers/selfdev-builds` and `GET .../selfdev-builds/<job>` in routes.go, and its closed-list comment (routes.go:19-29) updated. The two pins that hold the route closed change with it: the `limits` row "a self-development host build is refused" (internal/siterelay/needs.go:54) is removed, and the parity test's two `closedCall` rows (internal/siterelay/routes_parity_test.go:101-102) become `relayedCall`. No new fence is added: the capability verifier already reaches `fencePlacement` and `ServesRelayed` (event_capability.go:162-164; placement_fence.go:127-137). What SD1 changes is that `HandleHostBuilds` stops discarding the verdict: direct verification and `writeFenceRefusal` in place of `authorizeFileCAS` (host_build.go:101, :124), so an unreadable placement is a 503 with `Retry-After: 1` and a mismatched site or stale epoch a typed 403, plus `computerevent.ErrPlacementSiteMismatch` in the guest's client and the tests (section 5, "The fence's refusals on this route"). Also: the platform-computer refusal in `Admit` (section 4); section 5's two lanes, `admitted_source_patches` with its two writers (the consensus poster's new `source_patch_sha256` column and the clean rebase's mark), the owner lookup, the admission seam inside `Service.Submit` with `host_build_starts`, the per-owner, per-site and reserved-slot bounds, home-first priority, and the queue deadline taken at the head of the queue; the manifest-mismatch counter. **No weight and no timeout change** (SD1w). Security-Effect trailers (siterelay is a guest-security surface) | red | two: seat 1 (agy Gemini 4 Hydrogen, or Sonnet on a rate limit), seat 2 DeepSeek v4.1 flash reading the tree |
| SD1w | nix-daemon `CPUWeight` 20 and `IOWeight` 20 on flash, 10 on a spinning disk, as two derived lines in nix/choir-site-profile.nix:149-156, and, in the same change, `BuildTimeout` and the attempt budget from section 6's measurement (section 5). After section 6; reports the next deploy's prebuild time against the last ten | red (nix host config; run acceptance timing) | two, as SD1 |
| SD2 | the clean-rebase chain root (spec below) | red (run acceptance) | two, as SD1 |
| SD2b | transient causes do not spend the pair (section 1) | red (run acceptance; internal/agentcore) | two |
| SD3 | the host-build installable: only autoputer and desk-worker, after section 6's measurement | orange | one, seat 2 |
| SD4 | (a): site build service, relay terminating locally, `site-build` receipts carrying the site's public key, checked against `sites.host_key_id` (section 2), `Verify` at control.go:363 and :376 taking a resolver, `DeployedBaseFor` with vmctl's record of the site's release, the digest re-check on every move off the signing site, the removal of the builder's hardcoded `--option max-jobs 2` (internal/builder/builder.go:111-115) so a site builds with its profile's `maxJobs` (section 5), and the updates to node-a-shared-host.md and the builder.go:100-108 comment. The nix-daemon block is already shared (nix/choir-site-profile.nix, section 11). Limited to sites whose profile qualifies (SD4', section 11). Waits on the owner's confirmation (section 3) | red | two, then re-review on a blocking finding |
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
  SD1w is proved by section 6's measurement before it and the first
  deploy's prebuild time after it.
- **Rollback:** SD1 to SD3 and SD1w are reverts. The SD1 tables
  (`admitted_source_patches`, `host_build_starts`) and column
  (`consensus_decisions.source_patch_sha256`) and the SD2 table are left in
  place, unused, on a revert. SD4 is a revert, plus Node A's unit removal.
- **Expedites:** every station carries `Ring-Expedite: the drill
  computer cannot take a platform base on a site`.

## 10. The brief's five questions

1. **Is the bearer capability enough for a relayed caller?** It is already
   fenced. `authorizeFileCAS` reaches the capability verifier, whose
   `fencePlacement` runs `checkRelayedSite`, then `placement.ServesRelayed`,
   for a relayed call (event_capability.go:162-164; placement_fence.go:127-137).
   So the first draft's "No" was wrong (review r1, both seats). But the route
   throws the verdict away (file_cas_http.go:300-302), so an unreadable
   placement is a terminal 403 today (seat 1, blocking 1). SD1 adds the
   route entry, removes the two pins that hold it closed, answers the fence's
   typed refusals on this route, and adds the tests that prove them.
2. **Should submit require consensus first?** No. The build **is** the
   capsule-verifier ballot of the decision (standing_consensus.go:534-600),
   so requiring a decision first would be circular. The clean rebase is
   build-first by design. The stranger bounds are section 5's, not an
   upstream gate.
3. **Weights and a per-owner bound?** Yes, both, in two stations. SD1
   sets the bounds: the owner from the route ledger, a durable count, a
   per-site bound and a reserved slot, all on the counted lane and all
   checked in one admission step inside `Service.Submit`. R14's mechanical
   rebuilds take their own lane, which no stranger bound touches. SD1w sets
   the weights after section 6's measurement, with the timeout.
4. **Is patch-run code acceptable on the database host?** It is acceptable
   as a step:
   - it runs in the nix sandbox (no network, nixbld user), under
     nix-daemon's MemoryMax (7G on Node B, derived from the hardware), and
     at a lower weight from SD1w;
   - it is the same class home already builds for its own computers;
   - it moves off home for site computers in SD4, once the owner confirms
     the shared-host judgment;
   - home's own computers keep building at home until a builder service VM
     exists (multi-host design 9.4).
5. **The capsule mirrors?** They are not on the mechanical path. They are
   needed only when engineering runs on a site. SD5 runs them locally on
   Node A rather than relaying them, which avoids a home egress path driven
   by a site.

## 11. Servers that differ (addendum, 2026-12-10)

Added after review r1, by another author. Seat 1 reviewed it with revision 3
and found it contradicted section 5 (blocking 4); revision 4 aligns sections
5, 6 and 9 with it, and this section with them. [Servers of any size, and a Mac as a host](heterogeneous-hosts-and-edge-2026-12-10.md)
(section 4) carries the detail. Here is what it changes for this design:

- **Section 5's nix-daemon block is now shared.** Its memory bounds come from
  `nix/choir-site-profile.nix`, imported by `nix/choir-site.nix`. They are
  computed from each server's stated hardware, and Node B's evaluated system
  is unchanged. That is the Nix half of SD4's move. **The CPU and IO weights
  did not land.** They are station SD1w (section 9), after section 6's
  measurement, as seat 2's blocking finding 3 of review r1 requires, and
  with the timeout change: two derived lines, CPU 20; IO 20 on flash and 10
  on a spinning disk. SD1 keeps 40 and 90 minutes.
- **The builder's own `max-jobs 2` ignores the profile**
  (internal/builder/builder.go:111-115 against nix/choir-site-profile.nix:43).
  Equal on Node B; wrong elsewhere. SD4 and SD4' remove it (section 5).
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
- **R8** (retired in revision 4): owner-act acceptances are refused
  outright (owner_acts.go:360-363), so there is no owner-act writer to
  design. A historic owner-act root is covered by R7.
- **R9**: `host_build_starts.state` is a record, not the authority for
  "active" (the in-memory jobs are, section 5). If `OnTerminal`'s update
  fails, a row can read `active` after its job ended; it is logged, and the
  boot pass closes it. Nothing reads it to admit.

## Review r1, seat 2 (on c952a0855): how each finding was closed

- **B1** (no public key in `sites`): section 2, the key carried in the
  receipt and checked by its enrolled id.
- **B2** (home's deployed base): section 2, `DeployedBaseFor`; needed for
  (a) only.
- **B3** (the owner bound against R14): section 5, the mechanical lane, and
  the build timeout from the measurement (now station SD1w). Revision 3
  disputed part of it: the 20-minute queue deadline is not exhausted by
  waiting while memory is free (internal/hostbuild/service.go:539). Seat 1
  showed the dispute holds only while memory stays free: a job that waited
  past its deadline fails on the first sample of pressure. Revision 4
  withdraws the dispute and moves the deadline to the head of the queue
  (section 5).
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

## Seat 1 (agy Gemini 4 Hydrogen, high) on revision 3 with section 11: how each blocking finding was closed

Revision 4, 2026-12-10. Every file and line below was read at origin/main
4e2890b45.

- **1. `HandleHostBuilds` discards the fence's verdict.** True:
  `authorizeFileCAS` (internal/platform/file_cas_http.go:300-302) reduces
  `Authorize`'s error to a bool, and the route answers a bare 403 at
  host_build.go:101-103 and :124-126, so `placement.ErrUnavailable` is a
  terminal `request_refused` in the guest. Closed in section 5, "The fence's
  refusals on this route": direct `Authorize` plus `writeFenceRefusal`
  (placement_fence.go:168-183), as `authorizeComputerEventEpoch` does at
  event_handlers.go:412-419; `ErrPlacementSiteMismatch` unwrapped in
  `doWithResponseLimit` beside the two at http_client.go:476-481; SD2b reads
  it as transient (section 1); `hostBuildAuth` (host_build_test.go:26-34)
  keeps the bare 403 and a new double tests the typed answers.
- **2. The counted-lane check raced `Submit` and lacked its inputs.** True:
  the check sat before `Submit` (host_build.go:109) while the queue lives in
  memory (hostbuild/service.go:284-360), so concurrent requests raced, a
  refused or terminal submit still spent quota, and an idempotent retry was
  counted twice. Closed in section 5, "The bound on the counted lane, and
  admission in one step": an `Admit` hook inside `Submit` after the
  idempotency check, validation and `refuse`, serialised by `s.admitMu`,
  with the in-memory bounds checked after classification and the database
  row committed only after the job persists. `host_build_starts` gains
  `lane`, `state`, `ended_at` and `reason`; `hostbuild.Job`
  (types.go:163-181) gains `Lane`, `SiteID` and `HomePlaced`, which the
  `MaxQueue - 1` site cap and `nextQueued`'s home-first order
  (service.go:490-509) read. The queue deadline (set at :314, enforced at
  :539) now starts at the head of the queue. The owner lookup skips an
  unparseable slot instead of failing every build the way
  `tapeRoutedComputers` does (tape_sweep.go:1773-1783); `RouteSlotID`
  already forbids `:` in an owner (routeledger/ledger.go:100-101).
- **3. `admitted_source_patches` had no real writers.** True: the clean
  rebase returns no mark (clean_rebase.go:149) and its test requires none
  (clean_rebase_test.go:296-298); a platform consensus decision stores no
  patch digest (only `package_source_patch_sha256`,
  standing_consensus.go:95, written by the insert at :485). Closed in
  section 5, "Two lanes": `cleanRebaseRefusal` returns a mark and the test
  asserts it; `consensus_decisions` gains `source_patch_sha256`, written by
  the poster from the verified job and copied into the table by the
  decision's existing mark (:708-711). The owner-act writer and R8 are
  removed: `external-owner:` is refused at owner_acts.go:360-363.
- **4. SD1 and section 11 disagreed on the weights, and the builder
  overrides `max-jobs`.** True: SD1 still named nix/node-b.nix:942-947,
  which no longer holds the nix-daemon block (it is
  nix/choir-site-profile.nix:149-156), while section 11 deferred the
  weights. Closed: the weights and any timeout change are station SD1w
  after section 6's measurement; SD1 keeps 40 and 90 minutes (sections 5, 6,
  9 and 11 now say the same). `hostNixOptions`' `max-jobs 2`
  (internal/builder/builder.go:111-115) overrides the profile's
  `buildJobs` (nix/choir-site-profile.nix:43) on every host but Node B;
  its removal is in SD4 and SD4' (sections 3, 5 and 9).
