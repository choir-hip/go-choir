#!/usr/bin/env python3
# B2-1 of the state layout (docs/reference/HOME-STATE-LAYOUT.md): every state path is
# named by one setting and the values are written in one place (nix/choir-home-paths.nix),
# with NO change of behavior. Evaluation only; nothing is built.
#
#   python3 -I scripts/test-state-paths-eval.py [BASE_REF]     (default origin/main)
#
# FAILURE LIST (written before the nix change; each failed on origin/main, where the
# paths were literals in thirty places and four of them had no setting):
#   S1 a go-choir-b unit differs from the base in anything but ExecStart and added
#      Environment entries
#   S2 an added Environment entry is not one of the named settings, or its value is not
#      the value the code defaulted to before (the compiled-in default, the VM state
#      directory, the artifacts root)
#   S3 a setting the code reads has no entry in the evaluated unit: the vmctl records
#      directory, the corpusd key directory, the gateway's receipts and search-health
#      paths, the six backup paths, the retention and meter units' records directory
#   S4 the tmpfiles rules, the hidden secret paths or the firewall differ
#   S5 go-choir-autoputer-vm differs from the base with only the Go files of this change
#      applied (a git-free copy of each tree)
# Exit 0 only when every check ran and passed; a missing nix is a failure.
import json, os, shutil, subprocess, sys, tempfile

repo = subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip()
os.chdir(repo)
base = sys.argv[1] if len(sys.argv) > 1 else "origin/main"
if shutil.which("nix") is None:
    print("FAIL: nix is not installed; no check ran"); sys.exit(1)

tmp = tempfile.mkdtemp(prefix="state-paths-eval.")
os.makedirs(f"{tmp}/base"); os.makedirs(f"{tmp}/head"); os.makedirs(f"{tmp}/basego")
tar = subprocess.Popen(["git", "archive", base], stdout=subprocess.PIPE)
subprocess.check_call(["tar", "-x", "-C", f"{tmp}/base"], stdin=tar.stdout); tar.wait()
tar = subprocess.Popen(["git", "archive", base], stdout=subprocess.PIPE)
subprocess.check_call(["tar", "-x", "-C", f"{tmp}/basego"], stdin=tar.stdout); tar.wait()
files = [f for f in subprocess.check_output(["git", "ls-files", "-z", "-co", "--exclude-standard"]).split(b"\0") if f and not f.startswith(b"mobile/")]
p = subprocess.Popen(["rsync", "-a", "--from0", "--files-from=-", "./", f"{tmp}/head/"], stdin=subprocess.PIPE)
p.communicate(b"\0".join(files) + b"\0"); assert p.returncode == 0
# base + this change's Go files only (S5): the .go files and go.mod/go.sum of head over the base
# The guest builds its services from goServicesSrc (flake.nix), which takes every file under cmd/
# and internal/ that is not a _test.go, so a non-Go file there (an embedded asset, a testdata
# file such as cmd/vmctl/testdata/*.json) is Go source to the guest too and is allowed here.
def _go_input(f):
    return (f.endswith(b".go") or f in (b"go.mod", b"go.sum")
            or (f.startswith((b"cmd/", b"internal/")) and not f.endswith(b"_test.go")))
gofiles = [f for f in files if _go_input(f)]
p = subprocess.Popen(["rsync", "-a", "--from0", "--files-from=-", "./", f"{tmp}/basego/"], stdin=subprocess.PIPE)
p.communicate(b"\0".join(gofiles) + b"\0"); assert p.returncode == 0

def ev(expr, root):
    out = subprocess.run(["nix", "eval", "--impure", "--json", "--expr", expr.replace("ROOT", root)], capture_output=True, text=True)
    if out.returncode != 0:
        print(out.stderr[-3000:]); sys.exit(2)
    return json.loads(out.stdout)

COMMON = r'''
let
  c = (builtins.getFlake "path:ROOT").nixosConfigurations.go-choir-b.config;
  svc = c.systemd.services;
  env = s: let e = s.serviceConfig.Environment or []; in if builtins.isList e then e else [ e ];
  strip = s: builtins.removeAttrs s [ "ExecStart" "Environment" ];
  plain = n: let s = svc.${n}; in {
    serviceConfig = strip s.serviceConfig; env = env s; after = s.after; requires = s.requires; wants = s.wants;
    wantedBy = s.wantedBy; partOf = s.partOf; before = s.before; environment = s.environment;
    path = map toString s.path; restartIfChanged = s.restartIfChanged;
  };
in {
  services = builtins.listToAttrs (map (n: { name = n; value = plain n; }) (builtins.attrNames svc));
  timers = builtins.mapAttrs (n: t: t.timerConfig) c.systemd.timers;
  tmpfiles = c.systemd.tmpfiles.rules;
  hidden = c.choirHome.hostSecretPaths;
  fw = { tcp = c.networking.firewall.allowedTCPPorts; udp = c.networking.firewall.allowedUDPPorts; };
}'''
b = ev(COMMON, f"{tmp}/base"); h = ev(COMMON, f"{tmp}/head")
fail = []
def check(name, ok, detail=""):
    print(("ok   " if ok else "FAIL ") + name + ("" if ok else ": " + str(detail)[:700]))
    if not ok: fail.append(name)

D = "/var/lib/go-choir"
# S2/S3: the entries a unit gains, each equal to what the code did before
def envmap(lst):
    out = {}
    for e in lst:
        if isinstance(e, str) and "=" in e:
            k, v = e.split("=", 1); out[k] = v
    return out
backup = {"OFFHOST_ARTIFACTS_DIR": f"{D}/platform-artifacts", "OFFHOST_KEY_DIR": f"{D}/platform-artifacts",
          "OFFHOST_AUTH_DIR": f"{D}/auth", "OFFHOST_MAIL_DIR": f"{D}/mail", "OFFHOST_GATEWAY_FILES_DIR": D,
          "OFFHOST_RECORDS_DIR": f"{D}/vm-state"}
want = {
    "go-choir-vmctl": {"VMCTL_RECORDS_DIR": f"{D}/vm-state"},
    "go-choir-corpusd": {"CORPUSD_KEY_DIR": f"{D}/platform-artifacts"},
    "go-choir-gateway": {"GATEWAY_JEV_RECEIPT_PATH": f"{D}/gateway/jev-transport-receipts.jsonl",
                         "CHOIR_SEARCH_HEALTH_PATH": f"{D}/gateway/search-health.db"},
    "go-choir-growth-meter": {"VMCTL_RECORDS_DIR": f"{D}/vm-state"},
    "go-choir-disk-forecast": {"VMCTL_RECORDS_DIR": f"{D}/vm-state"},
    "go-choir-memory-meter": {"VMCTL_RECORDS_DIR": f"{D}/vm-state"},
    "go-choir-guest-release-retention": {"VMCTL_RECORDS_DIR": f"{D}/vm-state"},
}
for u in ("go-choir-offhost-backup", "go-choir-offhost-backup-verify", "go-choir-offhost-backup-prune", "go-choir-offhost-backup-freshness"):
    want[u] = backup

# Station S4 (service images) adds, on purpose, the service-releases directory: its tmpfiles
# rule, and vmctl's read-only path for it. Both are removed from the head before comparing,
# and only those two exact values (scripts/test-service-image-eval.py lists the host's changes).
S4_RULE = "d /var/lib/go-choir/service-releases 0755 root root -"
S4_PATH = "-/var/lib/go-choir/service-releases"
h["tmpfiles"] = [r for r in h["tmpfiles"] if r != S4_RULE]
_ro = h["services"]["go-choir-vmctl"]["serviceConfig"].get("ReadOnlyPaths")
if isinstance(_ro, list):
    h["services"]["go-choir-vmctl"]["serviceConfig"]["ReadOnlyPaths"] = [x for x in _ro if x != S4_PATH]

check("S4 no unit appears or goes", sorted(b["services"]) == sorted(h["services"]), set(b["services"]) ^ set(h["services"]))
bad = []
for n, bs in b["services"].items():
    hs = h["services"].get(n)
    if hs is None: continue
    if {k: v for k, v in bs.items() if k != "env"} != {k: v for k, v in hs.items() if k != "env"}:
        bad.append(n + " (not its environment)")
        continue
    be, he = envmap(bs["env"]), envmap(hs["env"])
    nonkv_b = [e for e in bs["env"] if not (isinstance(e, str) and "=" in e)]
    nonkv_h = [e for e in hs["env"] if not (isinstance(e, str) and "=" in e)]
    if nonkv_b != nonkv_h or any(he.get(k) != v for k, v in be.items()):
        bad.append(n + " (an existing entry changed)"); continue
    added = {k: v for k, v in he.items() if k not in be}
    # the base may already carry the settings (after this change landed): then nothing is added
    if added not in (want.get(n, {}), {}):
        bad.append(f"{n} added {added} want {want.get(n, {})}")
check("S1 S2 every changed unit differs only by the named settings, at their old values", not bad, bad)
gained = sorted(n for n in want if envmap(h["services"][n]["env"]).keys() - envmap(b["services"][n]["env"]).keys())
check("S3 the units that gain a setting are exactly the ones named, or the base has them all", gained in (sorted(want), []), gained)
check("S3 every named setting is in the head's unit", all(envmap(h["services"][n]["env"]).get(k) == v for n, kv in want.items() for k, v in kv.items()), "")
check("S4 timers unchanged", b["timers"] == h["timers"])
check("S4 tmpfiles rules unchanged", b["tmpfiles"] == h["tmpfiles"], "")
check("S4 hidden secret paths unchanged", b["hidden"] == h["hidden"], "")
check("S4 firewall unchanged", b["fw"] == h["fw"])

# the old values are what the code did: the compiled-in defaults, quoted from the source
src = lambda p: open(os.path.join(repo, p)).read()
def code_lines(path):  # source lines that are not comments
    return [l for l in src(path).splitlines() if not l.strip().startswith("//")]
jev, sh = code_lines("internal/gateway/jev.go"), code_lines("internal/gateway/searchplane/sqlite_health.go")
check("S2 the gateway's readers name the settings the unit now sets, and their defaults are the values it sets",
      any('Getenv("GATEWAY_JEV_RECEIPT_PATH")' in l for l in jev) and any(f'"{D}/gateway/jev-transport-receipts.jsonl"' in l for l in jev)
      and any('Getenv("CHOIR_SEARCH_HEALTH_PATH")' in l for l in sh) and any(f'"{D}/gateway/search-health.db"' in l for l in sh))
vm_env = envmap(h["services"]["go-choir-vmctl"]["env"]); co_env = envmap(h["services"]["go-choir-corpusd"]["env"])
check("S2 VMCTL_RECORDS_DIR is set and equals VM_STATE_DIR (the records never had another place)",
      vm_env.get("VMCTL_RECORDS_DIR") == f"{D}/vm-state" and vm_env.get("VM_STATE_DIR") == f"{D}/vm-state", vm_env)
check("S2 CORPUSD_KEY_DIR is set and equals CORPUSD_ARTIFACTS_ROOT",
      co_env.get("CORPUSD_KEY_DIR") == f"{D}/platform-artifacts" and co_env.get("CORPUSD_ARTIFACTS_ROOT") == f"{D}/platform-artifacts", co_env)

# S5
DRV = 'in (builtins.getFlake "path:ROOT").nixosConfigurations.go-choir-autoputer-vm.config.system.build.toplevel.drvPath'
dg = ev("let _ = 0; " + DRV.replace("in ", "in "), f"{tmp}/basego") if False else None
def drv(root):
    out = subprocess.run(["nix", "eval", "--impure", "--raw", "--expr", '(builtins.getFlake "path:%s").nixosConfigurations.go-choir-autoputer-vm.config.system.build.toplevel.drvPath' % root], capture_output=True, text=True)
    if out.returncode != 0:
        print(out.stderr[-1500:]); sys.exit(2)
    return out.stdout.strip()
d_basego, d_head = drv(f"{tmp}/basego"), drv(f"{tmp}/head")
check("S5 go-choir-autoputer-vm is the base's with this change's Go files, nothing else", d_basego == d_head, f"{d_basego} vs {d_head}")
shutil.rmtree(tmp, ignore_errors=True)
if fail:
    print("FAILED: " + ", ".join(fail)); sys.exit(1)
print("state paths eval: all checks pass")
