#!/usr/bin/env python3
# The hardware profile (nix/choir-site-profile.nix): a server states what it is
# made of and its host knobs are computed from that, never written per host
# name. Evaluation only; nothing is built or run.
#
#   python3 -I scripts/test-site-profile-eval.py
#
# Owner ruling R13 (2026-12-09): "we should be converging towards Node A and
# Node B are identical"; adding a server takes its hardware lines and nothing
# else. Design: docs/design/heterogeneous-hosts-and-edge-2026-12-10.md.
#
# FAILURE LIST (written before the module):
#   P1 Node B's derived knobs differ from the literals node-b.nix carried
#      before the profile (max-jobs 2, cores 6, nix-daemon MemoryHigh 6G and
#      MemoryMax 7G, pressure 4096 / 32768 MiB, cake at 900 Mbit)
#   P2 node-b.nix states a build or pressure number again as a literal, so the
#      profile and the host drift apart
#   P3 a site that states no hardware (Node A until its private configuration
#      adds the lines) gains a vmctl line or a budget it did not have
#   P4 stand-in Node C (4 cores / 8 threads, 32 GiB, 2x4 TB SATA mirror) does
#      not evaluate from its hardware lines alone, or a spinning disk gets more
#      than one build at a time, no per-guest write bound, or no site floors
#   P5 stand-in Node D (32 cores, 512 GiB, NVMe) does not evaluate from the
#      same lines, or its knobs do not scale (more jobs, a larger build bound,
#      no spinning-disk write bound)
#   P6 a profile whose system is not the host's evaluates without an assertion
#   P7 the site's ceiling file does not carry the budget derived from the
#      hardware (Node C)
#   P8 a spinning disk keeps the kernel's mq-deadline, which ignores every
#      io.weight (no BFQ rule on Node C), or an NVMe host gains the rule
# Exit 0 only when every check ran and passed; a missing nix is a failure.
import json, os, re, shutil, subprocess, sys

repo = subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip()
os.chdir(repo)
if shutil.which("nix") is None:
    print("FAIL: nix is not installed; no check ran"); sys.exit(1)

def ev(expr):
    out = subprocess.run(["nix", "eval", "--impure", "--json", "--expr", expr.replace("ROOT", repo)], capture_output=True, text=True)
    if out.returncode != 0:
        print(out.stderr[-3000:]); sys.exit(2)
    return json.loads(out.stdout)

fail = []
def check(name, ok, detail=""):
    print(("ok   " if ok else "FAIL ") + name + ("" if ok else ": " + str(detail)[:700]))
    if not ok: fail.append(name)

PRE = r'''
let
  flake = builtins.getFlake "path:ROOT";
  lib = flake.inputs.nixpkgs.lib;
  b = flake.nixosConfigurations.go-choir-b;
  args = b._module.specialArgs;
  site = hardware: system: lib.nixosSystem {
    inherit system;
    specialArgs = { inherit (args) goChoirPackages choirGo; guestImage = null; guestImageLayered = null; };
    modules = [ ROOT/nix/choir-site.nix ROOT/nix/choir-site-seam.nix ({ lib, ... }: {
      boot.loader.grub.devices = [ "nodev" ]; fileSystems."/" = { device = "none"; fsType = "tmpfs"; };
      system.stateVersion = "25.11";
      choirSite = { isHome = false; siteId = "node-x"; vmctl = { exec = "/bin/true"; environmentHead = [ ]; environmentTail = [ "VMCTL_PORT=8093" ]; }; snapshotReleaseRetain = false; guestLayeredComputers = [ ]; guestToolProfile = "x"; jailerOnly = "class:test"; };
    } // lib.optionalAttrs (hardware != null) { choirHostProfile.hardware = hardware; }) ];
  };
  # The minimal configuration of a new server: these lines and nothing else.
  nodeC = { system = "x86_64-linux"; cpu = { cores = 4; threads = 8; }; memoryMiB = 32768; storage = { tier = "hdd"; usableGiB = 3725; }; bandwidthMbps = 500; };
  nodeD = { system = "x86_64-linux"; cpu = { cores = 32; threads = 64; }; memoryMiB = 524288; storage = { tier = "nvme"; usableGiB = 7600; }; bandwidthMbps = 10000; };
  view = c: {
    derived = c.choirHostProfile.derived;
    maxJobs = c.nix.settings.max-jobs or null;
    cores = c.nix.settings.cores or null;
    memHigh = c.systemd.services.nix-daemon.serviceConfig.MemoryHigh or null;
    memMax = c.systemd.services.nix-daemon.serviceConfig.MemoryMax or null;
    vmctlEnv = c.systemd.services.go-choir-vmctl.serviceConfig.Environment;
    ceiling = c.environment.etc."choir/service-ceiling.json".text or null;
    udev = c.services.udev.extraRules;
    kmods = c.boot.kernelModules;
    failed = map (a: a.message) (lib.filter (a: !a.assertion) c.assertions);
  };
'''

nb = ev(PRE + "in view b.config // { pressure = b.config.choirHome.pressure; }")
d = nb["derived"]
check("P1 Node B: max-jobs 2, cores 6", (nb["maxJobs"], nb["cores"]) == (2, 6), (nb["maxJobs"], nb["cores"]))
check("P1 Node B: nix-daemon MemoryHigh 6G, MemoryMax 7G", (nb["memHigh"], nb["memMax"]) == ("6G", "7G"), (nb["memHigh"], nb["memMax"]))
check("P1 Node B: pressure floors 4096 / 32768 MiB", nb["pressure"] == {"minMemoryAvailableMiB": 4096, "minStateDirAvailableMiB": 32768}, nb["pressure"])
check("P1 Node B: cake shapes the uplink at 900 Mbit", d["uplink"]["shapeMbps"] == 900, d["uplink"])
check("P1 Node B: no spinning-disk write bound (the code default stands)", d["guestWriteMiBps"] is None and not any(e.startswith("VMCTL_JAILER_IO_WRITE_MIBPS=") for e in nb["vmctlEnv"]), d["guestWriteMiBps"])
check("P1 Node B: no assertion fails", nb["failed"] == [], nb["failed"])

src = open("nix/node-b.nix").read()
code = "\n".join(l.split("#")[0] for l in src.splitlines())
# The hardware block names cores; that is the hardware, not a knob. Judge the rest.
start = code.index("choirHostProfile.hardware = {")
code = code[:start] + code[code.index("\n  };", start):]
lits = [m for m in (r"max-jobs\s*=\s*\d", r"\bcores\s*=\s*\d", r'MemoryHigh\s*=\s*"6G"', r'MemoryMax\s*=\s*"7G"',
                    r"minMemoryAvailableMiB\s*=\s*\d", r"minStateDirAvailableMiB\s*=\s*\d", r"bandwidth 900mbit") if re.search(m, code)]
check("P2 node-b.nix states no derived knob as a literal", not lits, lits)

na = ev(PRE + "in view (site null \"x86_64-linux\").config")
check("P3 a site with no hardware: derived is null", na["derived"] is None, na["derived"])
check("P3 a site with no hardware: no profile line in vmctl's environment",
      not any(e.startswith(("VMCTL_JAILER_IO_WRITE_MIBPS=", "VMCTL_PRESSURE_MIN_")) for e in na["vmctlEnv"]), na["vmctlEnv"])
check("P3 a site with no hardware: the default budget", json.loads(na["ceiling"])["budget"] == {"mem_mib": 4096, "disk_gib": 64, "min_free_disk_gib": 20, "min_free_mem_mib": 4096}, na["ceiling"])

nc = ev(PRE + "in view (site nodeC \"x86_64-linux\").config")
check("P4 Node C evaluates with no failed assertion", nc["failed"] == [], nc["failed"])
check("P4 Node C: one build at a time on a spinning disk, 4 cores", (nc["maxJobs"], nc["cores"]) == (1, 4), (nc["maxJobs"], nc["cores"]))
check("P4 Node C: build bound 6G / 7G on 32 GiB", (nc["memHigh"], nc["memMax"]) == ("6G", "7G"), (nc["memHigh"], nc["memMax"]))
check("P4 Node C: a per-guest write bound of 40 MiB/s", "VMCTL_JAILER_IO_WRITE_MIBPS=40" in nc["vmctlEnv"], nc["vmctlEnv"])
check("P4 Node C: the site's admission floors from its hardware",
      "VMCTL_PRESSURE_MIN_MEMORY_AVAILABLE_MIB=4096" in nc["vmctlEnv"] and "VMCTL_PRESSURE_MIN_STATE_DIR_AVAILABLE_MIB=38144" in nc["vmctlEnv"], nc["vmctlEnv"])
check("P4 Node C: the host's own tail still comes last", nc["vmctlEnv"][-1] == "VMCTL_PORT=8093", nc["vmctlEnv"][-3:])
check("P7 Node C's ceiling file carries the derived budget", json.loads(nc["ceiling"])["budget"] == {"mem_mib": 4096, "disk_gib": 232, "min_free_disk_gib": 20, "min_free_mem_mib": 4096}, nc["ceiling"])

bfq = 'ATTR{queue/rotational}=="1", ATTR{queue/scheduler}="bfq"'
check("P8 Node C: BFQ on its rotational disks, the module loaded", bfq in nc["udev"] and "bfq" in nc["kmods"], (nc["udev"], nc["kmods"]))
check("P8 Node B: no scheduler rule (iocost stays)", bfq not in nb["udev"] and "bfq" not in nb["kmods"])

ndd = ev(PRE + "in view (site nodeD \"x86_64-linux\").config")
check("P5 Node D evaluates with no failed assertion", ndd["failed"] == [], ndd["failed"])
check("P5 Node D: ten builds, 32 cores each", (ndd["maxJobs"], ndd["cores"]) == (10, 32), (ndd["maxJobs"], ndd["cores"]))
check("P5 Node D: build bound 111G / 112G on 512 GiB", (ndd["memHigh"], ndd["memMax"]) == ("111G", "112G"), (ndd["memHigh"], ndd["memMax"]))
check("P8 Node D: no scheduler rule", bfq not in ndd["udev"] and "bfq" not in ndd["kmods"])
check("P5 Node D: no spinning-disk write bound", not any(e.startswith("VMCTL_JAILER_IO_WRITE_MIBPS=") for e in ndd["vmctlEnv"]), ndd["vmctlEnv"])
check("P5 Node D: floors and budget scale with it",
      "VMCTL_PRESSURE_MIN_MEMORY_AVAILABLE_MIB=65536" in ndd["vmctlEnv"] and json.loads(ndd["ceiling"])["budget"]["mem_mib"] == 65536, ndd["vmctlEnv"])

wrong = ev(PRE + "in view (site (nodeC // { system = \"aarch64-linux\"; }) \"x86_64-linux\").config")
check("P6 a profile for another system fails its assertion", any("aarch64-linux" in m for m in wrong["failed"]), wrong["failed"])

print(f"\n{len(fail)} failed" if fail else "\nall checks passed")
sys.exit(1 if fail else 0)
