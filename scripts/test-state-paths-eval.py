#!/usr/bin/env python3
# B2-1 of the state layout (docs/reference/HOME-STATE-LAYOUT.md): every state path is
# named by one setting and the values are written in one place (nix/choir-home-paths.nix),
# with NO change of behavior. Evaluation only; nothing is built.
#
#   python3 -I scripts/test-state-paths-eval.py [BASE_REF]     (default origin/main)
#
# FAILURE LIST (S1-S4 were written against the base before the nix change landed; they are
# now absolute statements about HEAD, so they stay true on main. See
# docs/problems/one-shot-base-comparisons-left-as-standing-gates-2026-12-07.md):
#   S1 a unit sets a named state-path setting twice (two entries with one key)
#   S2 a setting the code reads has another value than the one the code defaulted to
#      (the VM state directory, the artifacts root, the gateway's receipts and search-health
#      paths, the six backup paths), or the gateway readers' defaults are not those values
#   S3 a setting the code reads has no entry in the evaluated unit: the vmctl records
#      directory, the corpusd key directory, the gateway's receipts and search-health
#      paths, the six backup paths, the retention and meter units' records directory
#   S4 the tmpfiles rules hold one rule twice
#   S5 go-choir-autoputer-vm's toplevel or .#guest-image differs from the base with only the
#      guest inputs of this change applied (a git-free copy of each tree): the ONE guard that a
#      change reaches the guest only through its Go source (the service image script's old E1
#      was the same rule and is deleted in favour of this)
#      (S5 applies EVERY file of the change that is guest content, not only Go: the
#      frontend bundle is embedded by the guest surface, so a frontend/ change reaches the guest
#      by a declared input. Guest content is what scripts/guest-content-digest --list lists,
#      plus all of frontend/ (the flake's frontend filter takes frontend/tests/*.js, which the
#      digest leaves out). A host-only nix file is not applied, so a host-state change that
#      reached the guest still fails S5. `--selftest` and check S5a prove the path rule without nix.)
#   S5a (--selftest) frontend/src/App.svelte, frontend/tests/*.js, a nix guest file and a guest
#      signer script are guest inputs; a host-only nix file, docs and a non-guest script are not
#   Deleted, with why: "no unit appears or goes", "every changed unit differs only by the named
#   settings", "timers/hidden paths/firewall unchanged" and the two station-S4 allowances were
#   the proof of the landing that introduced the settings; with the base now carrying them
#   they either pass trivially or forbid any later nix change to those units. What a reader
#   needs from them is S1-S4 above, stated about HEAD.
# Exit 0 only when every check ran and passed; a missing nix is a failure.
import json, os, shutil, subprocess, sys, tempfile

repo = subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip()
os.chdir(repo)

# What the guest is built from besides Go: the paths scripts/guest-content-digest lists for a
# revision (its fixed list: go.mod, flake files, frontend, skills, the guest nix files and signer
# scripts, minus the host-only nix files), and all of frontend/ because the flake's frontend
# filter takes test .js files that the digest leaves out.
def guest_digest_paths(rev="HEAD"):
    out = subprocess.run(["scripts/guest-content-digest", "--list", rev], capture_output=True, text=True)
    if out.returncode != 0:
        print("FAIL: scripts/guest-content-digest --list failed; S5 cannot tell guest content:\n" + out.stderr[-1500:]); sys.exit(2)
    paths = {l.split("\t", 1)[1].encode() for l in out.stdout.splitlines() if "\t" in l}
    if not paths:
        print("FAIL: scripts/guest-content-digest --list returned no path"); sys.exit(2)
    return paths

def guest_input(f, digest_paths):
    return (f.endswith(b".go") or f in (b"go.mod", b"go.sum")
            or (f.startswith((b"cmd/", b"internal/")) and not f.endswith(b"_test.go"))
            or f.startswith(b"frontend/") or f in digest_paths)

def guest_input_rule_failures():
    dp = guest_digest_paths()
    cases = [(b"frontend/src/App.svelte", True), (b"frontend/tests/computer-down-public-page.spec.js", True),
             (b"nix/autoputer-vm.nix", True), (b"scripts/guest-signer-state-migrate", True), (b"flake.nix", True),
             (b"internal/proxy/x.go", True), (b"nix/node-b.nix", False), (b"nix/choir-home-paths.nix", False),
             (b"docs/changes.md", False), (b"scripts/test-state-paths-eval.py", False)]
    return [(f.decode(), want) for f, want in cases if guest_input(f, dp) != want]

if "--selftest" in sys.argv:
    bad = guest_input_rule_failures()
    print("FAIL S5a guest-input rule: %s" % bad if bad else "state paths eval selftest: all checks pass")
    sys.exit(1 if bad else 0)
base = sys.argv[1] if len(sys.argv) > 1 else "origin/main"
if shutil.which("nix") is None:
    print("FAIL: nix is not installed; no check ran"); sys.exit(1)

tmp = tempfile.mkdtemp(prefix="state-paths-eval.")
os.makedirs(f"{tmp}/head"); os.makedirs(f"{tmp}/basego")
tar = subprocess.Popen(["git", "archive", base], stdout=subprocess.PIPE)
subprocess.check_call(["tar", "-x", "-C", f"{tmp}/basego"], stdin=tar.stdout); tar.wait()
files = [f for f in subprocess.check_output(["git", "ls-files", "-z", "-co", "--exclude-standard"]).split(b"\0") if f and not f.startswith(b"mobile/")]
p = subprocess.Popen(["rsync", "-a", "--from0", "--files-from=-", "./", f"{tmp}/head/"], stdin=subprocess.PIPE)
p.communicate(b"\0".join(files) + b"\0"); assert p.returncode == 0
# base + this change's guest inputs only (S5): head's Go source and every other guest input over the
# base. The guest builds its services from goServicesSrc (flake.nix), which takes every file under cmd/
# and internal/ that is not a _test.go, so a non-Go file there (an embedded asset, a testdata
# file such as cmd/vmctl/testdata/*.json) is Go source to the guest too. See guest_input above for
# the rest (frontend/, the guest nix files, flake files, signer scripts).
_digest_paths = guest_digest_paths()
def _go_input(f):
    return guest_input(f, _digest_paths)
gofiles = [f for f in files if _go_input(f)]
p = subprocess.Popen(["rsync", "-a", "--from0", "--files-from=-", "./", f"{tmp}/basego/"], stdin=subprocess.PIPE)
p.communicate(b"\0".join(gofiles) + b"\0"); assert p.returncode == 0
# A file the head deleted under cmd/, internal/ or frontend/ is deleted from the base copy too, and the
# directories that empty with it (the guest's source filter copies an empty directory): a change
# that removes a package would otherwise differ from "base plus head's Go files" by the package.
_all = set(files)
for _top in ("cmd", "internal", "frontend"):
    for _dp, _dn, _fn in os.walk(f"{tmp}/basego/{_top}", topdown=False):
        for _f in _fn:
            _rel = os.path.relpath(os.path.join(_dp, _f), f"{tmp}/basego").encode()
            if _rel not in _all:
                os.remove(os.path.join(_dp, _f))
        if not os.listdir(_dp):
            os.rmdir(_dp)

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
h = ev(COMMON, f"{tmp}/head")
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

def env_dups(n, lst):
    keys = [e.split("=", 1)[0] for e in lst if isinstance(e, str) and "=" in e]
    return sorted({k for k in keys if keys.count(k) > 1 and k in want.get(n, {})})
dups = {n: env_dups(n, u["env"]) for n, u in h["services"].items() if env_dups(n, u["env"])}
check("S1 no unit sets a named state-path setting twice", not dups, dups)
check("S2 every named setting has exactly the value the code defaulted to", all(envmap(h["services"][n]["env"]).get(k) == v for n, kv in want.items() for k, v in kv.items()), "")
check("S3 every unit that carries a named setting exists", all(n in h["services"] for n in want), [n for n in want if n not in h["services"]])
dup_rules = sorted({r for r in h["tmpfiles"] if h["tmpfiles"].count(r) > 1})
check("S4 no tmpfiles rule is written twice", not dup_rules, dup_rules)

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
check("S5a which paths are guest inputs (frontend, guest nix files, flake files yes; host-only nix, docs no)", not guest_input_rule_failures(), guest_input_rule_failures())
def drv(root, attr):
    out = subprocess.run(["nix", "eval", "--impure", "--raw", "--expr", '(builtins.getFlake "path:%s").%s.drvPath' % (root, attr)], capture_output=True, text=True)
    if out.returncode != 0:
        print(out.stderr[-1500:]); sys.exit(2)
    return out.stdout.strip()
for label, attr in (("go-choir-autoputer-vm", "nixosConfigurations.go-choir-autoputer-vm.config.system.build.toplevel"), ("guest-image", "packages.x86_64-linux.guest-image")):
    d_basego, d_head = drv(f"{tmp}/basego", attr), drv(f"{tmp}/head", attr)
    check(f"S5 {label} is the base's with this change's guest inputs, nothing else", d_basego == d_head, f"{d_basego} vs {d_head}")
shutil.rmtree(tmp, ignore_errors=True)
if fail:
    print("FAILED: " + ", ".join(fail)); sys.exit(1)
print("state paths eval: all checks pass")
