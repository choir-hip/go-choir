# Servers of any size, and a Mac as a host (2026-12-10)

Standing: undecided | kind: wanted | settled-by: the owner's verdict on the decisions in section 6; Node C's bring-up measurements (section 3.3) replace every starting value marked so | note: sections 1 and 2 describe code in commits 5611e87e6 and 2752a4ad9 (lane t3/heterogeneous-host-profiles, not landed); the rest is design

Class of this file: green. Owner direction it serves:

- **R13** (2026-12-09): "computers on Node A should be able to do
  self-development. It should be totally identical ... we should be converging
  towards Node A and Node B are identical."
- **2026-12-10**: nodes are transparent and hardware-abstracted. A computer
  runs the same on any server, and adding a machine takes minimal declarative
  configuration. Node C is coming (an OVHcloud KS-1-B), a much larger Node D
  later, and a person's Mac after that.

Read with: [hosts as peers](hosts-as-peers-2026-12-08.md) (who holds what,
the witness, S3), [self-development on a site](self-development-on-a-site-2026-12-09.md)
(SD1 to SD5), [the resource fabric](resource-fabric-2026-10-31.md) (the site
record, the Mac leading), and the [desktop report](../reports/desktop-sync-and-local-vms-2026-10-14.md)
section 3 (local VMs).

## 1. What a server says about itself

**The rule.** A server states its hardware once. Every host knob that depends
on hardware is computed from that statement. No knob is written for a host by
name.

**The module.** `nix/choir-site-profile.nix` is imported by
`nix/choir-site.nix`, the file both servers import. Its name matches
`nix/choir-site*.nix` on purpose: the guest content digest and the deploy
classifier treat that glob as host-only. The first draft was named
`choir-host-profile.nix`, and it moved every computer's content digest, which
would have refreshed every computer. The hardware statement:

```nix
choirHostProfile.hardware = {
  system = "x86_64-linux";            # asserted equal to the evaluated system
  cpu = { cores = 4; threads = 8; };
  memoryMiB = 32768;
  storage = { tier = "hdd"; usableGiB = 3725; };   # nvme | ssd | hdd; after RAID
  bandwidthMbps = 500;
};
```

**What it derives.** `choirHostProfile.derived` is read-only:

| Knob | Rule | Node B (6c/12t, 32 GB, NVMe, 476 GiB) | Node C (4c/8t, 32 GB, HDD, 3725 GiB) | Node D (32c, 512 GiB, NVMe, 7600 GiB) |
| --- | --- | --- | --- | --- |
| nix `max-jobs` | one per 3 cores; **1 on HDD** | 2 | 1 | 10 |
| nix `cores` | physical cores | 6 | 4 | 32 |
| nix-daemon MemoryMax / High | 7 GiB of each 32, at least 2; High 1 below | 7G / 6G | 7G / 6G | 112G / 111G |
| vmctl free memory floor | memory / 8, at least 2 GiB | 4096 MiB | 4096 MiB | 65536 MiB |
| vmctl free state-disk floor | 1 % of disk, at least 32 GiB | 32768 MiB | 38144 MiB | 77824 MiB |
| service VM budget (a site's ceiling file) | memory / 8; disk / 16, at least 64 GiB | (home: not rendered) | 4096 MiB, 232 GiB | 65536 MiB, 475 GiB |
| per-guest write bound | **40 MiB/s on HDD** (starting value); code default 400 otherwise | default | 40 | default |
| block scheduler on rotational disks | **BFQ on HDD** | none (iocost stays) | bfq | none |
| cake's shaped uplink | nine tenths of the uplink | 900 Mbit | 450 Mbit | 9000 Mbit |

Node B's knobs were literals in `nix/node-b.nix`. The Node B rules above
reproduce them exactly, and the literals are gone. Node B's toplevel drvPath
is identical before and after each commit:

- `p5k60f4r…` on aa6f5cb8f-dirty;
- `f5bd6is3…` on 5611e87e6-dirty.

**What is deliberately not derived: a computer's shape.**

- `VM_CPU_COUNT`, `VM_MEM_MIB` and the interactive shape are the same on every
  server. A computer is the same computer everywhere, and a warm move needs
  the same shape on both sides.
- Hardware decides how many computers fit (the floors and budgets above). It
  never decides what one computer is.
- On a site, `nix/choir-host.nix` still copies home's shape (`choirHome.vm`),
  and that is correct.

**A server that states nothing evaluates as before.**

- Node A's configuration is a private flake. It imports `choir-site.nix`,
  `choir-site-pins.nix` and `choir-site-seam.nix` and nothing else of this
  repository.
- So `hardware = null` derives nothing, and Node A keeps evaluating until its
  configuration adds its hardware lines.
- That addition is Node A's next step, and it is the owner's (section 6, D2).
  Node A shares its nix-daemon with another project (docs/archive/node-a-shared-host.md
  rule 4).
- For that reason the build knobs are set with `mkDefault`, so a shared host
  can still state its own.

**The test.** `scripts/test-site-profile-eval.py` runs in `scripts/gates`
under the `nix` tag and checks 26 things:

- Node B's knobs equal its old literals.
- node-b.nix restates none of them.
- A site with no hardware gains no line.
- Stand-in Node C and Node D evaluate from the hardware block alone, with the
  values in the table.
- A profile for another system fails its assertion.
- BFQ is set on HDD only.

## 2. What still differs between Node A and Node B, and what closes it

The rows of `node_differences` in
[the durable-hosts definition](../definitions/choir-durable-hosts-2026-12-08.md)
remain. These are the **host-configuration** differences the audit found in
`nix/`. Each is either a hardware fact now derived or a missing module.

| Where | Today | Closed by |
| --- | --- | --- |
| nix `max-jobs`, `cores`, nix-daemon memory bounds | Node B literals; Node A's are the other project's | **profile (done)**. Node A adopts them when it states hardware, or keeps its own (mkDefault) |
| vmctl admission floors | home: `choirHome.pressure` literals; a site: whatever its private tail says | **profile (done)**. Home takes them from `derived.pressure`; a site gets them appended before its tail |
| site service budget | defaults in `choir-site.nix` (4096 MiB / 64 GiB) for every site | **profile (done)**. Derived when the site states hardware |
| uplink shaping (cake, 900 Mbit) | Node B only, and the interface `eno1` is named in node-b.nix | rate derived (done). The unit moves to the shared module with the interface as a hardware fact (next) |
| iocost on the NVMe mirror members | Node B only (`go-choir-iocost`) | the profile carries the tier. The unit moves to the shared module for `nvme`, beside BFQ for `hdd` (next) |
| disk retention, nix GC, btrfs headroom, host disk alarm, journald bounds | Node B only (node-b.nix `go-choir-disk-gc`, `-nix-gc`, `-btrfs-headroom`, `-host-disk-alarm`) | station N1 ("a server keeps itself clean") moves them to `choir-site*.nix`. Their thresholds (60 GiB warn, nix min-free 24 GiB, deploy floor 50 GiB) become functions of `usableGiB` there. `scripts/test_node_b_disk_policy.py` reads node-b.nix's text and moves with them |
| host alert sweep | home only (`scripts/node-b-host-alerts`) | N1 |
| known site ids | `choirSite.services.*.site` must be `node-a` or `node-b` (choir-site.nix assertion) | adding Node C adds `node-c` to that list and a row in home's `sites` table. Both are one line, and both are data |
| room reserve, snapshot budget, gateway memory | `choirHome` literals (home facts) | stay home facts until home is no longer one machine (hosts as peers) |

**Not hardware, so not in the profile:** jailer selectors, guest release
retention and the layered ring. They are fleet policy (`choirHome.computerPolicy`)
and are already one value for every server.

## 3. Node C: an OVHcloud KS-1-B

### 3.1 The whole configuration Choir needs from it

Node C has the same shape as Node A: a private flake that imports the three
site files from the go-choir input. Its hardware is configured as any NixOS
machine is (disks, boot, network). Choir needs these lines from it:

```nix
{
  imports = [
    "${go-choir}/nix/choir-site.nix"
    "${go-choir}/nix/choir-site-pins.nix"
    "${go-choir}/nix/choir-site-seam.nix"
  ];
  choirHostProfile.hardware = {
    system = "x86_64-linux";
    cpu = { cores = 4; threads = 8; };        # Xeon D-2123IT
    memoryMiB = 32768;                         # 32 GB DDR4 ECC
    storage = { tier = "hdd"; usableGiB = 3725; };  # 2x4 TB SATA, md RAID1
    bandwidthMbps = 500;
  };
  choirSite = {
    isHome = false;
    siteId = "node-c";
    # the controller and ring values, exactly as Node A states them today
    # (vmctl.exec, environmentTail with the shape, jailerOnly, ...)
  };
}
```

- **Hardware block: 7 lines.**
- The other lines are the site role, the same for every site. They are copies
  of Node A's today. Station N1 can fold them into one `choirSite.role = "site"`
  default when a third site exists.
- **Outside Nix:**
  - the tunnel peer files;
  - the `sites` row (`host_key_id` from `siterelay key-id`);
  - `node-c` added to the known-site list (section 2);
  - the restic secrets (station B1).

### 3.2 What a spinning disk breaks, and what answers it

The KS-1-B is the first Choir host without flash. Its weakness is random
I/O: about 100 to 200 IOPS per spindle against tens of thousands on NVMe.

| Risk | Why it bites here | Answer |
| --- | --- | --- |
| **Guest data images** (`data.img`, ext4 inside Firecracker, random 4 KiB writes) | Every computer's SQLite store sits in its image. Its writes land as random writes on the mirror | the per-guest write bound (40 MiB/s, starting value), and BFQ so the leaves' io.weight binds. **The real answer is fewer, larger writes**: the guest's SQLite runs in WAL with synchronous FULL, so each commit is an fsync that waits for a disk rotation (about 4 to 8 ms on 7200 rpm) |
| **SQLite fsync latency** | The tape store commits at up to 300 transactions a second (the durable-hosts measurement). One fsync costs about 8 ms on this disk, so one busy computer uses most of a spindle | Node C carries **ordinary computers, not the paper**. The paper's store stays on flash (Node B or D). Placement reads `storage.tier` (section 6, D1). If a computer's commit rate is too high for the disk, the alarm fires on it, and it is not tuned by hand |
| **The streaming snapshot** (87.9 GB in 11 minutes on Node B NVMe, 20,968 chunks) | It reads the whole store sequentially while the guest writes randomly. The capture is fine on HDD; the guest beside it slows | the snapshot unit already runs at idle class and IOWeight 10. With BFQ those weights bind. Snapshot time is measured on Node C, not assumed |
| **Builds** (the site follow, and later SD4) | A nix build is thousands of small files. Two at once thrash the heads | `max-jobs` 1 on HDD (derived). Whether Node C should build at all is section 4 |
| **The 32 GiB memory budget** | the same as Node B. The page cache is all that hides the disk's latency | the floors are the same as Node B. Computers are fewer than on B, because the disk, not memory, is the limit. A 4 GiB guest plus host cache: about 4 to 5 computers, a disk-bound estimate to measure |
| **Release images** (rootfs, erofs store layers, reflinked) | btrfs reflinks on HDD are fine. A cold boot reads the erofs layers once, then the cache serves them | none needed. The first boot after a deploy is slower, and the bound on it is read from Node C's boot log |
| **The PostgreSQL standby** (P1) | WAL replay is sequential and fits HDD | none. Node C is not the standby until the owner says so |

### 3.3 The bring-up measurements (before any person's computer)

These come before any value marked "starting" is trusted, and they go into
claims (docs/calibration/claims/):

1. `fio` on the mirror: sequential write, 4 KiB random write with fsync, and
   a mixed 70/30 load. The per-guest write bound becomes about a quarter of
   the measured sequential rate, and the profile's 40 is replaced.
2. The drill computer moved to Node C. Its commit rate and p99 tape-append
   latency are read under its normal desk load, against the same computer on
   Node A.
3. One streaming snapshot of the drill computer. Its time and the guest's
   p99 during it are recorded.
4. One site follow, timed against the 14-minute bound.

## 4. Self-development on Node C (SD1 to SD4)

SD1's design is
[self-development-on-a-site-2026-12-09.md](self-development-on-a-site-2026-12-09.md),
revision 3, which seat 2 reviewed. A site's computer asks home to build its
candidate through the relay. That is SD1, option (b). SD4, option (a), has
each site build for its own computers.

**Node C argues for (b), and for keeping it.**

- A build is CPU-heavy and small-file-I/O-heavy. Node C has 4 cores and a
  spinning disk. Node B or D builds the same derivation several times faster.
- The relay already carries the request. Moving the build to the site would
  put the slowest disk under the heaviest I/O.
- **So:** SD4 is "a site builds for itself **when its profile says it can**":
  - storage tier `nvme` or `ssd`;
  - at least 8 cores.
- Node A and Node D qualify. Node C relays to a builder site.
- This is a placement rule over the site record (`capacity` in the resource
  fabric's `site_record`). It is not a switch: the rule is the same for every
  site.
- The rule needs the site's hardware where home can read it. Today that is
  Nix-only. Station BV below puts it in the `sites` row.

**What landed for SD1 in this lane:** the host-side building blocks that
touch no relay route.

- nix-daemon's memory bounds now come from one shared definition
  (`choir-site-profile.nix`). That was the Nix half of SD4's "the nix-daemon
  block moved to nix/choir-site.nix".
- Spinning disks get BFQ, so build and snapshot weights bind on Node C.

**What did not land, and why:**

- **nix-daemon `CPUWeight` / `IOWeight`** (SD1 section 5). The reviewed design
  runs the build measurement (its section 6) *before* the weights land,
  because a weight can stretch a deploy build past the 40-minute build timeout
  (seat 2, blocking 3).
  - When it lands, it is two derived lines in the profile: CPU 20; IO 20 on
    flash and 10 on HDD.
  - It goes with SD1's timeout change, not ahead of it.
- **The relay rows and the fence test** (`internal/siterelay/routes.go`,
  `needs.go`, the parity test). A sibling lane holds those files. They are red
  and need two seats.
- **corpusd's per-owner and per-site bounds** (`internal/platform/host_build.go`,
  `internal/hostbuild/service.go`). These need the owner lookup and the
  durable count of SD1 section 5, a red change on run acceptance.
- `hostbuild.Service`'s `MaxQueue` and `BuildTimeout` are not made
  hardware-derived yet. Only home runs the service, and SD1 sets the timeout
  from the measurement.

**Stations** (they extend SD1's table; classes and seats as there):

| # | Station | Class | Depends on |
| --- | --- | --- | --- |
| HP1 | the hardware profile, Node B through it, the eval test (this lane, commit 5611e87e6) | orange | none |
| HP2 | BFQ on rotational disks (this lane, 2752a4ad9) | orange | HP1 |
| HP3 | Node A states its hardware in its private configuration; the deploy shows its knobs | orange, owner act (shared host) | HP1 |
| HP4 | iocost and cake move to the shared module, keyed by tier and a stated interface | red (host network and disk) | HP1 |
| BV | the `sites` row carries the hardware (the site record's `capacity`), sent by the site at enrolment and checked against its signed key | red (control database) | HP1 |
| SD1w | nix-daemon CPU and IO weights, derived, with SD1's measured timeout | red | SD1 section 6 measurement |
| SD4' | SD4, limited to sites whose profile qualifies (flash, 8 cores or more) | red | SD4, BV |
| NC1 | Node C bring-up: the configuration of 3.1, the measurements of 3.3, the drill computer moved there | red, owner act (spending, DNS) | HP1, HP2, BV |

## 5. Node D: the same lines, larger

Node D states its own hardware block (32 cores, 512 GiB, NVMe, for example).
Everything in section 1's table scales from it:

- ten build jobs;
- a 112 GiB build bound;
- 64 GiB free-memory floor;
- a 475 GiB service budget.

Nothing else changes. A computer on D is the same shape as on B, so D carries
many more of them, and SD4' lets it build for itself and for Node C.

Two derivations will want revision at D's size, once its bring-up measures
them:

- `max-jobs` by cores/3 gives 10 builds of 32 cores each. Nix's `cores` is
  per build, so that oversubscribes the CPU about tenfold under a full queue.
  Builds then yield to guests by CPUWeight (SD1w), which is the intent.
  If D's measurement shows builds starving each other, `cores` becomes
  threads / max-jobs.
- The 1 % disk floor (76 GiB) may be more than a 7.6 TB disk needs.

## 6. Decisions (defaults the work proceeds on)

- **D1. Placement reads the tier.** The paper and any computer whose measured
  commit rate exceeds the disk's are placed on flash. Default: yes, through
  the site record (BV). Until BV, placement on Node C is by hand (a `place`
  act), as Node A's was.
- **D2. Node A states its hardware.** It shares a nix-daemon with another
  project. Default: state it, with the build knobs left as Node A sets them
  today (mkDefault lets it).
- **D3. Node C is a site, not a builder and not the standby.** Default: yes.
- **D4. The starting values** (40 MiB/s, BFQ) stand until 3.3's measurement.
  Default: yes. Each is replaced by the measured value in the same change that
  records the measurement.

## 7. A Mac as a host (secondary)

### 7.1 What exists today

- **`cmd/desktop`: a Wails v3 window onto a server.**
  - It renders what the server serves, and runs passkeys through
    `ASWebAuthenticationSession`.
  - Cookies are kept in a Go jar the renderer cannot read.
  - Sync slice 1 keeps a verified read-only copy of the owner's computer.
  - It runs no computer. The earlier `CHOIR_MODE=local` was removed.
- **`nix/guest-aarch64.nix` and `aarch64Guest` in flake.nix.** An aarch64
  layered guest image for Apple Virtualization is built from the same
  `autoputer-vm.nix`. It uses the virtio console (`hvc0`), DHCP on the
  framework's NAT, PCI virtio and a stand-in boot disk. No host on main boots it.
- **Open gaps** (docs/problems/desktop-app-does-not-launch-when-signed-2026-10-14.md;
  the desktop report, section 1.4):
  - the WebSocket live channel does not pass through the Wails asset handler;
  - the session does not survive a relaunch;
  - there is no Developer ID, notarization or updater.
- **The local-VM plan** (desktop report section 3) was written before:
  - the `vmbackend` seam (b6f27ded4; it is not on main);
  - the move from Dolt to SQLite and PostgreSQL;
  - the site model of the multi-host work.

### 7.2 The Mac is a site with a profile

- The Mac runs the same site role as Node C, with the same tunnel and relay,
  and is enrolled with a `sites` row and a site key.
- Its profile states its hardware, as a server's does:
  - `system = "aarch64-linux"` for its guests;
  - cores and memory (the shares macOS leaves);
  - `storage.tier = "ssd"`.
- Two things make it unlike a server, and both are site-record fields the
  resource fabric already names (`availability`, `hypervisor = apple-vz`):
  - **Availability.** It sleeps, goes on battery and goes offline. The
    fabric's lease timer (section 2.5) governs it: a computer is checked out
    to it and handed back. The writer of a computer's tape is one site at an
    epoch, and the Mac is that site only while it holds the lease.
  - **Hypervisor.** It runs Virtualization.framework, not Firecracker. The
    profile gains `hypervisor = "firecracker" | "apple-vz"`, and vmctl's
    backend is chosen from it. That is a hardware fact, not a switch.

**What the Mac does not get from Nix.** macOS is not NixOS. The profile's
derivations that target systemd (nix-daemon, udev, cake) do not apply there.
Its knobs come from the same derivation, evaluated as JSON:

- `nix eval .#…derived` with the Mac's hardware block, shipped in the app
  bundle;
- read by the app's host supervisor;
- the same function, so the same numbers for the same hardware.

### 7.3 Stations for the Mac

These revise desktop report section 3.6 for today's main. Each is red unless
marked:

| # | Station | Proof |
| --- | --- | --- |
| M0 | the aarch64 guest boots under `vfkit` by hand on this Mac (console, health); yellow | a boot log artifact |
| M1 | an `apple-vz` backend for vmctl (vfkit subprocess per guest, no snapshot, so hibernate is a stop), behind the backend seam brought to main | `go test` against real vfkit on the Mac |
| M2 | guest identity off source addresses: vmctl, maild and the gateway know a guest by its tap address, and VZ NAT has no per-guest tap. A per-guest credential or a vsock channel instead (auth) | the relay's fence holds with no tap |
| M3 | the Mac as a site: the app supervises a site vmctl and the relay over the tunnel (one state root under `~/Library/Application Support/Choir`); checkout and handback under a lease (resource fabric 2.4) | the drill computer checked out to the Mac, a page edited there, handed back; the tape head matches |
| M4 | the WebSocket relay of desktop report 1.4(a) and a Keychain device credential (auth and session) | the terminal live on the Mac |
| M5 | **computer use**: the desktop as an actuator for a computer that runs anywhere, through the capability model (manifest, three gates, the tape; big-picture 1.5). It needs no local VM (big-picture: "computer use needs no VM work"), so it can precede M1 to M3 | a desk drives one app on the Mac under a confirmation, recorded on the tape |
| M6 | **on-device models**: the gateway gains an OpenAI-compatible local provider (llama-server, mlx_lm) reached by the Mac's own computers only; embeddings, redaction and summaries first (orange, provider routing). The phone's on-device stack (ON-DEVICE-MODELS.md) is the reference for what runs | a turn answered by a local model, its call counted |
| M7 | Developer ID, hardened runtime, notarization, updater (waits on a paid account; owner act) | a notarized build launches signed |

**The order.**

1. **M5 first.** It is the feature the owner ranks (big-picture: "the desktop
   apps return when computer use is the most asked-for feature"), and it
   needs no host work.
2. **M0 to M3 next.** They ride on the second-host work this lane begins.
   A Mac is a site whose profile says ssd, aarch64, apple-vz and sometimes
   asleep.

## Residuals

- **R1.** No Node C exists yet. Every Node C number in this file is derived
  or estimated, and none is measured.
- **R2.** The derivation rules reproduce Node B. They are not shown right for
  another machine until that machine's measurements agree (sections 3.3, 5).
- **R3.** Node A's real configuration is unread in this lane. The stand-in in
  the test is what it imports, not what it says.
- **R4.** BFQ on an md mirror of SATA disks is chosen from the kernel's
  documented behaviour. It is not measured here.
- **R5.** The Mac host's evaluated-JSON path (7.2) is a design. Nothing
  evaluates the profile outside NixOS yet.
