#!/usr/bin/env python3
# Stations B1/B2/B3 of docs/definitions/choir-durable-hosts-2026-12-08.md and K11 D2b:
# restic, encrypted S3 backup, weekly verification, and timed restore drill on both
# servers, alike. Evaluates Node B (go-choir-b, the real configuration) and a stand-in
# for Node A (Node A's own configuration is private; the stand-in imports
# exactly what Node A's private configuration imports from go-choir: nix/choir-site.nix and
# nix/choir-site-seam.nix (and the pins, which this test does not need), NOT
# nix/choir-host.nix; its site facts are set as scripts/test-home-role-eval.py sets them),
# each as a home and as a site, and asserts that the S3 backup module
# (nix/choir-site-s3-backup.nix) gives all four the same units, timers, wrappers,
# tools and restic package. Evaluation only; nothing is built or run.
#
#   python3 -I scripts/test-s3-backup-eval.py
#
# Exit 0 only when every check ran and passed; a missing nix is a failure.
#
# FAILURE LIST (written before the module; each fails on a tree without it):
#   E1 Node B has go-choir-s3-backup-check, go-choir-s3-backup,
#      go-choir-s3-backup-verify and go-choir-s3-backup-freshness (oneshots) and
#      their timers, plus choir-s3-restic, choir-s3-backup, choir-s3-restore-drill,
#      and restic on PATH
#   E2 the stand-in Node A has the same, as a home and as a site
#   E3 the units' and timers' settings, the tools' and restic's store paths
#      are equal across all four (a difference needs a reason written here: none)
#   E4 each unit is a oneshot with a start timeout and a deploy that does not kill a run,
#      reads exactly repository, s3-credentials and restic-password from
#      /var/lib/go-choir/secrets/s3-backup by LoadCredential (no secret in the store),
#      and carries the off-host backup unit's hardening; backup/verify set
#      StateDirectory, ReadWritePaths, Nice=19, IOSchedulingClass=idle, CPUWeight=10,
#      IOWeight=10, MemoryHigh=8G, MemoryMax=10G, MemorySwapMax=0, TimeoutStartSec=8h;
#      freshness runs `choir-s3-backup freshness`, sets StateDirectory and the idle
#      scheduling bounds
#   E5 every timer is wanted by timers.target and is not Persistent; freshness
#      starts 20 min after boot and repeats every 6 h
#   E6 no value of the repository, the credentials or the password can be in the
#      store: nothing under the units or scripts names an access key id shape
#      (AKIA...) or a bucket in a repository string
#   E7 the units, being failing oneshots, are seen by the host alert sweep
#      where there is one (a home has it, a site does not)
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
VIEW = r'''let
  svcView = name: if c.systemd.services ? ${name} then
    let s = c.systemd.services.${name}; in {
      inherit (s) description restartIfChanged stopIfChanged after wants wantedBy;
      serviceConfig = builtins.toJSON s.serviceConfig;
      sc = builtins.mapAttrs (_: v: if builtins.isList v then map toString v else toString v) s.serviceConfig;
      environment = s.environment;
    } else null;
  timerView = name: if c.systemd.timers ? ${name} then
    let t = c.systemd.timers.${name}; in { inherit (t) description wantedBy timerConfig; }
    else null;
  findPkg = pkgName:
    let w = lib.findFirst (p: (p.pname or p.name or "") == pkgName || lib.hasSuffix pkgName (p.name or "")) null c.environment.systemPackages; in
    if w == null then null else toString w;
in {
  svc = svcView "go-choir-s3-backup-check";
  timer = timerView "go-choir-s3-backup-check";
  backupSvc = svcView "go-choir-s3-backup";
  backupTimer = timerView "go-choir-s3-backup";
  verifySvc = svcView "go-choir-s3-backup-verify";
  verifyTimer = timerView "go-choir-s3-backup-verify";
  freshnessSvc = svcView "go-choir-s3-backup-freshness";
  freshnessTimer = timerView "go-choir-s3-backup-freshness";
  wrapper = findPkg "choir-s3-restic";
  backupTool = findPkg "choir-s3-backup";
  drillTool = findPkg "choir-s3-restore-drill";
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
    check(f"E1/E2 {name}: check, backup, verify, and freshness services and timers exist",
          all(s[k] is not None for k in ("svc", "timer", "backupSvc", "backupTimer", "verifySvc", "verifyTimer", "freshnessSvc", "freshnessTimer")))
    check(f"E1/E2 {name}: choir-s3-restic, choir-s3-backup, choir-s3-restore-drill, and restic are on the system path",
          all(bool(s[k]) for k in ("wrapper", "backupTool", "drillTool")) and len(s["resticPkgs"]) >= 1,
          (s["wrapper"], s["backupTool"], s["drillTool"], s["resticPkgs"]))
    check(f"E3 {name}: units, timers, wrappers, tools and restic equal {ref_name}'s",
          (s["svc"], s["timer"], s["backupSvc"], s["backupTimer"], s["verifySvc"], s["verifyTimer"],
           s["freshnessSvc"], s["freshnessTimer"],
           s["wrapper"], s["backupTool"], s["drillTool"], sorted(set(s["resticPkgs"])))
          == (ref["svc"], ref["timer"], ref["backupSvc"], ref["backupTimer"], ref["verifySvc"], ref["verifyTimer"],
              ref["freshnessSvc"], ref["freshnessTimer"],
              ref["wrapper"], ref["backupTool"], ref["drillTool"], sorted(set(ref["resticPkgs"]))),
          [k for k in ("svc", "timer", "backupSvc", "backupTimer", "verifySvc", "verifyTimer", "freshnessSvc", "freshnessTimer", "wrapper", "backupTool", "drillTool", "resticPkgs") if s[k] != ref[k]])

D = "/var/lib/go-choir/secrets/s3-backup"
HARDENING = {
    "NoNewPrivileges": "1", "ProtectSystem": "strict", "PrivateTmp": "1", "ProtectHome": "tmpfs",
    "ProtectKernelModules": "1", "ProtectKernelTunables": "1", "ProtectControlGroups": "1",
    "PrivateDevices": "1", "ProtectKernelLogs": "1", "CapabilityBoundingSet": "",
    "LockPersonality": "1", "RestrictNamespaces": "1",
}
off = ref["offhost"]

for label, key in (("check", "svc"), ("backup", "backupSvc"), ("verify", "verifySvc"), ("freshness", "freshnessSvc")):
    u = ref[key]; sc = u["sc"]
    check(f"E4 {label}: oneshot with timeout and deploy does not kill a run",
          sc["Type"] == "oneshot" and sc.get("TimeoutStartSec") not in (None, "", "0", "infinity")
          and u["restartIfChanged"] is False and u["stopIfChanged"] is False, sc)
    if label == "freshness":
        check("E4 freshness: least privilege (no S3 LoadCredential; reads local status.json only)",
              (sc.get("LoadCredential") or []) == [], sc.get("LoadCredential"))
    else:
        check(f"E4 {label}: LoadCredential reads repository, s3-credentials, restic-password only",
              sorted(sc["LoadCredential"]) == sorted([f"repository:{D}/repository", f"s3-credentials:{D}/s3-credentials", f"restic-password:{D}/restic-password"]),
              sc["LoadCredential"])
    check(f"E4 {label}: explicit hardening (and legacy offhost-backup parity while that unit exists)",
          all(sc.get(k) == v for k, v in HARDENING.items() if k != "CapabilityBoundingSet")
          and (sorted(sc.get("CapabilityBoundingSet") or []) == ["CAP_DAC_OVERRIDE", "CAP_DAC_READ_SEARCH"] if label == "backup"
               else sc.get("CapabilityBoundingSet") == "")
          and sc.get("Nice") == "19" and sc.get("IOSchedulingClass") == "idle" and sc.get("CPUWeight") == "10"
          # While the legacy off-host unit exists, also match it; retired 2026-12-17 (K11 D2b) so off is None.
          and (off is None or all(sc.get(k) == off[k] for k in ("PrivateTmp", "NoNewPrivileges", "ProtectHome", "ProtectSystem", "ProtectKernelModules", "ProtectKernelTunables", "ProtectControlGroups", "Nice", "IOSchedulingClass", "CPUWeight"))),
          sc)
    check(f"E4 {label}: waits for network-online.target",
          "network-online.target" in u["after"] and "network-online.target" in u["wants"], (u["after"], u["wants"]))

u = ref["svc"]; sc = u["sc"]
exec_ = sc["ExecStart"]
modsrc = "\n".join(l for l in open("nix/choir-site-s3-backup.nix").read().splitlines() if not l.lstrip().startswith("#"))
check("E4 check runs store script exec'ing choir-s3-restic --probe and module names no deleting verb",
      isinstance(exec_, str) and exec_.startswith("/nix/store/") and exec_.endswith("-go-choir-s3-backup-check")
      and "exec ${wrapper}/bin/choir-s3-restic --probe\n" in modsrc and not re.search(r"forget|prune|rewrite", modsrc), exec_)
check("E4 check has MemoryMax and Nice=19", sc.get("MemoryMax") and sc.get("Nice") == "19", sc)

for label, key, expected_cmd in (("backup", "backupSvc", "/bin/choir-s3-backup backup"),
                                 ("verify", "verifySvc", "/bin/choir-s3-backup verify"),
                                 ("freshness", "freshnessSvc", "/bin/choir-s3-backup freshness")):
    bs = ref[key]["sc"]
    check(f"E4 {label}: StateDirectory, ReadWritePaths, IO/CPU/memory/timeout bounds",
          bs.get("StateDirectory") == "go-choir/s3-backup"
          and "-/var/lib/go-choir/s3-backup" in (bs.get("ReadWritePaths") or [])
          and bs.get("Nice") == "19" and bs.get("IOSchedulingClass") == "idle"
          and bs.get("CPUWeight") == "10"
          and (label == "freshness" or (bs.get("IOWeight") == "10"
              and bs.get("MemoryHigh") == "8G" and bs.get("MemoryMax") == "10G"
              and bs.get("MemorySwapMax") == "0"))
          and (label == "freshness" or bs.get("TimeoutStartSec") == "8h")
          and expected_cmd in bs.get("ExecStart", ""), bs)

for label, tkey in (("check", "timer"), ("backup", "backupTimer"), ("verify", "verifyTimer"), ("freshness", "freshnessTimer")):
    t = ref[tkey]; tc = t["timerConfig"]
    check(f"E5 {label} timer: wanted by timers.target and Persistent=false",
          t["wantedBy"] == ["timers.target"] and tc.get("Persistent") is False, t)
check("E5 check timer has OnBootSec and OnUnitActiveSec",
      "OnBootSec" in ref["timer"]["timerConfig"] and "OnUnitActiveSec" in ref["timer"]["timerConfig"], ref["timer"])
check("E5 freshness timer starts at 20min and repeats every 6h",
      ref["freshnessTimer"]["timerConfig"].get("OnBootSec") == "20min"
      and ref["freshnessTimer"]["timerConfig"].get("OnUnitActiveSec") == "6h", ref["freshnessTimer"])
check("E5 backup timer is daily and verify timer is weekly",
      "OnCalendar" in ref["backupTimer"]["timerConfig"] and "Sun" in ref["verifyTimer"]["timerConfig"].get("OnCalendar", ""),
      (ref["backupTimer"], ref["verifyTimer"]))

blob = json.dumps([ref["svc"], ref["timer"], ref["backupSvc"], ref["backupTimer"], ref["verifySvc"], ref["verifyTimer"], ref["freshnessSvc"], ref["freshnessTimer"]])
check("E6 nothing in the units or timers looks like a key id or a repository string",
      not re.search(r"AKIA|ASIA|s3:[^\"]+/|s3\.amazonaws|\.amazonaws\.com", blob), blob[:300])
for spath in ("scripts/choir-s3-restic", "scripts/choir-s3-backup", "scripts/choir-s3-restore-drill"):
    text = open(spath).read()
    body = text.split("set -u", 1)[1] if "set -u" in text else text
    check(f"E6 {spath} holds no key id or repository string",
          not re.search(r"AKIA[0-9A-Z]{8}|s3\.amazonaws|s3:[a-z0-9.-]+/[a-z0-9-]+", body))

for name, s in systems.items():
    print(f"NOTE {name}: the host alert sweep (go-choir-host-alerts) is {'present' if s['hasAlertSweep'] else 'ABSENT: a failed go-choir-s3-backup-check here is seen by nobody (named residual, station A2 owns a site alert)'}")
check("E7 the sweep runs on Node B as home", systems["Node B (home, node-b)"]["hasAlertSweep"])

shutil.rmtree(tmp, ignore_errors=True)
if fail:
    print(f"\n{len(fail)} FAILED"); sys.exit(1)
print("\nall checks passed")
