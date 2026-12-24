---
date: 2026-12-24
title: site computers return freed pages through the virtio balloon
class: orange
---
What: `VM_BALLOON_FREE_PAGE_REPORTING=1` moved from `nix/choir-home.nix`'s
vmctl environment to the shared vmctl environment of `nix/choir-site.nix`,
the module both Node B and Node A import. A new default-empty
`choirSite.vmctl.environmentBeforeShared` list keeps Node B's environment
order byte-identical: Node B's memory and health entries before the balloon
line stay in that list, and its remaining tail is unchanged. Before this,
only home's vmctl had the setting, so every computer on Node A booted without
Firecracker's virtio balloon device and pages a guest freed stayed in the
host's memory. The variable is read by `internal/vmmanager/config.go` into
`ManagerConfig.BalloonFreePageReporting`, added by
`Manager.buildFirecrackerConfig` (`internal/vmmanager/manager.go`) through
`firecrackerBalloonConfig` (`internal/vmmanager/balloon.go`) as a
never-inflated balloon (`amount_mib: 0`, `deflate_on_oom: true`,
`free_page_reporting: true`) in every computer's cold-boot `fc-config.json`.
The guest releases both hosts run carry the same guest kernel with
page reporting, the memory balloon and the virtio balloon driver, which
`nix/autoputer-vm.nix` loads at boot, so no guest change is needed. Service VMs (probe, tuwunel, podcast worker) keep
their separate `buildServiceFirecrackerConfig` launch path, which
deliberately has no balloon on either host, so the setting does not change
them. Snapshot resume validates the whole Firecracker config hash first: a
snapshot taken without the balloon under a vmctl with the setting (or the
reverse) is refused as `launch_config_mismatch` and falls back to a cold
boot; it is never loaded with a mismatched device set. The existing site
computers keep running through the vmctl restart and gain the balloon at
their next cold boot; no active computer refresh is triggered because the
guest content digest excludes both edited files. A computer started before
this and hibernated after it, on a host that snapshots, saves an image that
its wake refuses: it cold boots once and loses only its memory state. On Node A
the follow job switches the host and restarts the controller; on Node B the
deploy restarts vmctl when the host-only class selects it, with
`KillMode=process` keeping the guests alive and reattached.

Why: Node A's host memory has swung between 1.0 and 4.6 GiB, and its
computers hold memory they have freed. That the second causes the first is
not shown. Home's computers have
returned freed pages since `VM_BALLOON_FREE_PAGE_REPORTING=1` was added in
`nix/choir-home.nix`; site computers never got the same setting because it
lived in the home module instead of the shared site module. The earlier
Node A OOM problem (`docs/problems/node-a-oom-killed-the-agents-build-vm-
2026-11-14.md`) named free page reporting as one of the options; no record
decides against it for a site.

Proof: Not proved on Node A yet (the change is not deployed). The new check
F20 in `scripts/test-home-role-eval.py` failed before the nix change (both
site configs had no `VM_BALLOON_FREE_PAGE_REPORTING=1`) and passes after
it: the non-home site stand-in, a site importing the home module, and Node
B each have the setting once. `scripts/test-home-role-eval.py` and
`scripts/test-site-profile-eval.py` pass. In two git-free copies (base
`origin/main`, head this tree, timestamps normalised) Node B's evaluated
toplevel is identical:
`/nix/store/pfaxkak0ashrsxmc5hnqafgphy4p4qkj-nixos-system-go-choir-b-26.11.20261015.fe13242.drv`.
The real Node A configuration is private and was not evaluated; the
stand-in imports `nix/choir-site.nix` and `nix/choir-site-seam.nix` alone.
The guest kernel config for 6.18.57 has `CONFIG_PAGE_REPORTING=y`,
`CONFIG_MEMORY_BALLOON=y` and `CONFIG_VIRTIO_BALLOON=y`. CI does not run F20 or the other checks of that file. The deployed
check and claim are
`docs/calibration/claims/20261224T0715Z-site-guests-return-freed-pages.md`.
The claim covers only freed pages returned to the host, not guest page
cache.

Replaced: the single home-only `VM_BALLOON_FREE_PAGE_REPORTING=1` line in
`nix/choir-home.nix` (no behaviour change on Node B).

Undo: revert this commit; restore `VM_BALLOON_FREE_PAGE_REPORTING=1` to
`nix/choir-home.nix` (or delete the line from `nix/choir-site.nix` to turn
it off on both hosts at their next cold boots).
