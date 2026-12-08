#!/usr/bin/env python3
# Station B1 of docs/definitions/choir-durable-hosts-2026-12-08.md: restic on both
# servers, alike. Evaluates Node B (go-choir-b, the real configuration) and a stand-in
# for Node A (Node A's own configuration is private; the stand-in imports
# exactly what Node A's private configuration imports from go-choir: nix/choir-site.nix and
# nix/choir-site-seam.nix (and the pins, which this test does not need), NOT
# nix/choir-host.nix; its site facts are set as scripts/test-home-role-eval.py sets them), each as a home and as a site, and asserts
# that the S3 backup module (nix/choir-site-s3-backup.nix) gives all four the same unit,
# timer, wrapper and restic package. Evaluation only; nothing is built or run.
#
#   python3 -I scripts/test-s3-backup-eval.py
#
# Exit 0 only when every check ran and passed; a missing nix is a failure.
#
# FAILURE LIST (written before the module; each fails on a tree without it):
#   E1 Node B has go-choir-s3-backup-check (oneshot) and its timer, the wrapper
#      choir-s3-restic and restic on the system path
#   E2 the stand-in Node A has the same, as a home and as a site
#   E3 the unit's and the timer's settings, the wrapper's and restic's store paths
#      are equal across all four (a difference needs a reason written here: none)
#   E4 the unit is a oneshot with a timeout, reads exactly repository, s3-credentials
#      and restic-password from /var/lib/go-choir/secrets/s3-backup by LoadCredential
#      (no secret in the store), runs the wrapper with --probe and nothing that
#      deletes, and carries the off-host backup unit's hardening
#   E5 the timer is wanted by timers.target, is not Persistent (a missed check is not
#      replayed) and fires on boot and every few hours
#   E6 no value of the repository, the credentials or the password can be in the
#      store: nothing under the unit or the wrapper's text names an access key id
#      shape (AKIA...) or a bucket in a repository string
#   E7 the check unit, being a failing oneshot, is seen by the host alert sweep
#      where there is one: that sweep (go-choir-host-alerts) lists failed units
#      host-wide, so it is NOT asserted per unit; what is asserted is where the sweep
#      runs today, as a NOTE (a home has it, a site does not)
import json, os, re, shutil, subprocess, sys

repo = subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip()
os.chdir(repo)
if shutil.which("nix") is None:
    print("FAIL: nix is not installed; no check ran"); sys.exit(1)

import tempfile
tmp = tempfile.mkdtemp(prefix="s3-backup-eval.")
os.makedirs(f"{tmp}/head")
files = [f for f in subprocess.check_output(["git", "ls-files", "-z", "-co", "--exclude-standard"]).split(b"\0") if f and not f.startswith(b"mobile/") and os.path.exists(f)]
p = subprocess.Popen(["rsync", "-a", "--from0", "--files-from=-", "./", f"{tmp}/head/"], stdin=subprocess.PIPE)
p.communicate(b"\0".join(files) + b"\0"); assert p.returncode == 0
shutil.copytree(f"{tmp}/head", f"{tmp}/headA", symlinks=True)
with open(f"{tmp}/headA/nix/home.nix") as f: hn = f.read()
assert 'site = "node-b";' in hn, "nix/home.nix does not name node-b; this test starts from the committed fact"
with open(f"{tmp}/headA/nix/home.nix", "w") as f: f.write(hn.replace('site = "node-b";', 'site = "node-a";'))

def ev(expr, root):
    out = subprocess.run(["nix", "eval", "--impure", "--json", "--expr", expr.replace("ROOT", f"{tmp}/{root}")], capture_output=True, text=True)
    if out.returncode != 0:
        print(out.stderr[-3000:]); shutil.rmtree(tmp, ignore_errors=True); sys.exit(2)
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
'''
# What the test reads from a system `c`. Everything is JSON-safe: derivations are
# their store paths, lists of attribute values are strings.
VIEW = r'''{
  svc = let s = c.systemd.services.go-choir-s3-backup-check; in {
    inherit (s) description restartIfChanged stopIfChanged after wants wantedBy;
    serviceConfig = builtins.toJSON s.serviceConfig;
    sc = builtins.mapAttrs (_: v: if builtins.isList v then map toString v else toString v) s.serviceConfig;
    environment = s.environment;
  };
  timer = let t = c.systemd.timers.go-choir-s3-backup-check; in { inherit (t) description wantedBy timerConfig; };
  wrapper = let w = lib.findFirst (p: (p.pname or p.name or "") == "choir-s3-restic" || lib.hasSuffix "choir-s3-restic" (p.name or "")) null c.environment.systemPackages; in
    if w == null then null else toString w;
  resticPkgs = map toString (lib.filter (p: (p.pname or "") == "restic") c.environment.systemPackages);
  offhost = if c.systemd.services ? go-choir-offhost-backup-freshness
    then builtins.mapAttrs (_: v: if builtins.isList v then map toString v else toString v) c.systemd.services.go-choir-offhost-backup-freshness.serviceConfig
    else null;
  hasAlertSweep = c.systemd.services ? go-choir-host-alerts;
  isHome = c.choirSite.isHome;
}'''
def node_b(root):
    return ev(PRE + "  c = b.config;\nin " + VIEW, root)
def stand(root, is_home):
    site = "" if is_home else 'siteId = "node-x"; vmctl = { exec = "/bin/true"; environmentHead = [ ]; environmentTail = [ "VMCTL_PORT=8093" ]; }; snapshotReleaseRetain = false; guestLayeredComputers = [ ]; guestToolProfile = "x"; jailerOnly = "class:test";'
    return ev(PRE + f'''
  sys = lib.nixosSystem {{
    system = "x86_64-linux";
    specialArgs = {{ inherit (args) goChoirPackages choirGo; guestImage = null; guestImageLayered = null; }};
    modules = [ ROOT/nix/choir-site.nix ROOT/nix/choir-site-seam.nix ({{ lib, ... }}: {{
      boot.loader.grub.devices = [ "nodev" ]; fileSystems."/" = {{ device = "none"; fsType = "tmpfs"; }};
      system.stateVersion = "25.11";
      choirSite = {{ isHome = {"true" if is_home else "false"}; {site} }};
    }}) ];
  }};
  c = sys.config;
in ''' + VIEW, root)

systems = {
    "Node B (home, node-b)": node_b("head"),
    "Node B (a site, node-a home)": node_b("headA"),
    "stand-in Node A (a site: choir-site.nix and the seam only)": stand("head", False),
    "stand-in Node A (home: choir-site.nix and the seam only)": stand("head", True),
}
ref_name, ref = next(iter(systems.items()))
for name, s in systems.items():
    check(f"E1/E2 {name}: go-choir-s3-backup-check and its timer exist", s["svc"] is not None and s["timer"] is not None)
    check(f"E1/E2 {name}: the wrapper choir-s3-restic and restic are on the system path", bool(s["wrapper"]) and len(s["resticPkgs"]) >= 1, (s["wrapper"], s["resticPkgs"]))
    check(f"E3 {name}: the unit, the timer, the wrapper and restic equal {ref_name}'s",
          (s["svc"], s["timer"], s["wrapper"], sorted(set(s["resticPkgs"]))) == (ref["svc"], ref["timer"], ref["wrapper"], sorted(set(ref["resticPkgs"]))),
          [k for k in ("svc", "timer", "wrapper", "resticPkgs") if s[k] != ref[k]])

u = ref["svc"]; sc = u["sc"]
D = "/var/lib/go-choir/secrets/s3-backup"
check("E4 a oneshot, with a start timeout and a deploy that does not kill a run", sc["Type"] == "oneshot" and sc.get("TimeoutStartSec") not in (None, "", "0", "infinity") and u["restartIfChanged"] is False and u["stopIfChanged"] is False, sc)
check("E4 the three files are loaded as credentials from the secrets directory, and no other",
      sorted(sc["LoadCredential"]) == sorted([f"repository:{D}/repository", f"s3-credentials:{D}/s3-credentials", f"restic-password:{D}/restic-password"]), sc["LoadCredential"])
exec_ = sc["ExecStart"]
modsrc = "\n".join(l for l in open("nix/choir-site-s3-backup.nix").read().splitlines() if not l.lstrip().startswith("#"))
check("E4 it runs a store script that execs the wrapper with --probe and nothing else, and the module (comments aside) names no deleting command",
      isinstance(exec_, str) and exec_.startswith("/nix/store/") and exec_.endswith("-go-choir-s3-backup-check")
      and "exec ${wrapper}/bin/choir-s3-restic --probe\n" in modsrc and not re.search(r"forget|prune|rewrite", modsrc), exec_)
check("E4 hardening of the off-host backup unit: no new privileges, strict system, private tmp, hidden home, kernel and cgroup protection",
      all(sc.get(k) == v for k, v in {"NoNewPrivileges": "1", "ProtectSystem": "strict", "PrivateTmp": "1", "ProtectHome": "tmpfs",
                                    "ProtectKernelModules": "1", "ProtectKernelTunables": "1", "ProtectControlGroups": "1",
                                    "PrivateDevices": "1", "ProtectKernelLogs": "1", "CapabilityBoundingSet": "", "LockPersonality": "1", "RestrictNamespaces": "1"}.items()), sc)
off = ref["offhost"]
check("E4 the hardening claim, proved: every protection the off-host backup unit sets that this unit also names is the same value here, and the extras are ones that unit does not set",
      off is not None and all(sc.get(k) == off[k] for k in ("PrivateTmp", "NoNewPrivileges", "ProtectHome", "ProtectSystem", "ProtectKernelModules", "ProtectKernelTunables", "ProtectControlGroups", "Nice", "IOSchedulingClass", "CPUWeight"))
      and not any(k in off for k in ("PrivateDevices", "ProtectKernelLogs", "CapabilityBoundingSet", "RestrictAddressFamilies", "LockPersonality", "RestrictNamespaces", "SystemCallFilter")), (off or {}).keys())
check("E4 it waits for the network", "network-online.target" in u["after"] and "network-online.target" in u["wants"], (u["after"], u["wants"]))
check("E4 it has a memory ceiling and idle priority", sc.get("MemoryMax") and sc.get("Nice") == "19", sc)
t = ref["timer"]; tc = t["timerConfig"]
check("E5 wanted by timers.target, not persistent, on boot and every few hours", t["wantedBy"] == ["timers.target"] and tc.get("Persistent") is False and "OnBootSec" in tc and "OnUnitActiveSec" in tc, t)
blob = json.dumps([u, t])
check("E6 nothing in the unit or timer looks like a key id or a repository string", not re.search(r"AKIA|ASIA|s3:[^\"]+/|s3\.amazonaws|\.amazonaws\.com", blob), blob[:300])
# the wrapper's text, from the repository (it is read into the store by builtins.readFile)
text = open("scripts/choir-s3-restic").read()
check("E6 the wrapper script holds no key id or repository string", not re.search(r"AKIA[0-9A-Z]{8}|s3\.amazonaws|s3:[a-z0-9.-]+/[a-z0-9-]+", text.split("set -u", 1)[1]))
for name, s in systems.items():
    print(f"NOTE {name}: the host alert sweep (go-choir-host-alerts) is {'present' if s['hasAlertSweep'] else 'ABSENT: a failed go-choir-s3-backup-check here is seen by nobody (named residual, station A2 owns a site alert)'}")
check("E7 the sweep runs on Node B as home", systems["Node B (home, node-b)"]["hasAlertSweep"])

shutil.rmtree(tmp, ignore_errors=True)
if fail:
    print(f"\n{len(fail)} FAILED"); sys.exit(1)
print("\nall checks passed")
