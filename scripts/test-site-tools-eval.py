#!/usr/bin/env python3
# Station K6 (host tools alike): both servers carry the same operator toolset.
# Evaluation only; nothing is built or run.
#
#   python3 -I scripts/test-site-tools-eval.py
#
# Owner, 2026-12-08: "node a should have all appropriate tools in its nixos
# config"; "both nodes should be". Node A's configuration is a private flake
# that imports nix/choir-site.nix, nix/choir-site-pins.nix and
# nix/choir-site-seam.nix and nothing else of go-choir's, so the toolset is
# reachable from nix/choir-site.nix (which imports nix/choir-site-tools.nix).
# "A site" below is a stand-in: those modules plus the facts a host must say.
#
# FAILURE LIST. Seen failing: T1, T2b and T6 on the first version of the module
# (T1 and T2b before the tools were moved; T6 while node-b.nix still declared them).
# EXPECTED to fail on origin/main, not run there: T7 for Node B (node-b.nix's plain
# postgresql_17 beside the server's postgresql-and-plugins: two builds) and T7 for a site
# with no database (no PostgreSQL build at all). The others hold on origin/main too and
# stand as guards:
#   T1 a site (isHome = false, seam on, no choir-home.nix) lacks one of the
#      operator tools: jq, python3, sqlite, restic, ripgrep, psql, ...
#   T2 Node B lacks an operator tool
#   T2b Node B's operator tools differ from the site's (the same set on each)
#   T3 the role changes a tool (a stand-in home vs the site)
#   T4 a home-only tool (maildctl, demo-account, the build toolchain) is
#      present on a site
#   T5 a home-only tool is missing on Node B
#   T6 an operator tool is declared again in node-b.nix (read from its text),
#      so the lists drift apart again
#   T7 more than one PostgreSQL build in Node B's system path, or one that is
#      not the build the server runs (services.postgresql.finalPackage); the
#      same on a site with no database (the plain postgresql_17) and on a site
#      holding the standby
#   T8 two builds of one operator tool in the system path (a shadow: the buildEnv
#      would collide or hide one), on Node B and on a site
# Exit 0 only when every check ran and passed; a missing nix is a failure.
import json, os, shutil, subprocess, sys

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

# What every server carries (pnames).
OPERATOR = sorted(["bash-interactive", "btrfs-progs", "coreutils", "curl", "firecracker", "git", "gnugrep", "gnused", "htop",
                   "jq", "lsof", "postgresql", "procps", "python3", "restic", "ripgrep", "rsync", "sqlite", "strace", "vim"])
# What only home carries.
HOME_ONLY = sorted(["demo-account", "maildctl", "gcc-wrapper", "go", "gnumake", "nodejs", "pkg-config-wrapper"])

PRE = r'''
let
  flake = builtins.getFlake "path:ROOT";
  lib = flake.inputs.nixpkgs.lib;
  b = flake.nixosConfigurations.go-choir-b;
  args = b._module.specialArgs;
  names = c: map (p: let n = lib.getName p; in if lib.hasPrefix "postgresql" n then "postgresql" else n) c.system.path.paths;
  builds = c: map (p: { n = lib.getName p; o = p.outPath; }) c.system.path.paths;
'''
STANDBY = 'choirSeam.databasePeer.role = "standby";'
def stand(is_home, standby=False):
    site = "" if is_home else 'siteId = "node-x"; vmctl = { exec = "/bin/true"; environmentHead = [ ]; environmentTail = [ "VMCTL_PORT=8093" ]; }; snapshotReleaseRetain = false; guestLayeredComputers = [ ]; guestToolProfile = "x"; jailerOnly = "class:test";'
    return f'''
  sys = lib.nixosSystem {{
    system = "x86_64-linux";
    specialArgs = {{ inherit (args) goChoirPackages choirGo; guestImage = null; guestImageLayered = null; }};
    modules = [ ROOT/nix/choir-site.nix ROOT/nix/choir-site-seam.nix {("ROOT/nix/postgresql.nix" if standby else "")} ({{ lib, ... }}: {{
      boot.loader.grub.devices = [ "nodev" ]; fileSystems."/" = {{ device = "none"; fsType = "tmpfs"; }};
      system.stateVersion = "25.11";
      {STANDBY if standby else ""}
      choirSite = {{ isHome = {"true" if is_home else "false"}; {site} }};
    }}) ];
  }};
'''
node_b = sorted(ev(PRE + "in names b.config"))
site = sorted(ev(PRE + stand(False) + "in names sys.config"))
home = sorted(ev(PRE + stand(True) + "in names sys.config"))
print("     node b:", node_b); print("     site  :", site); print("     home  :", home)

# The NixOS base and other modules add packages of their own; the toolset is
# judged on the names this station owns (the operator set and home's own).
OWNED = set(OPERATOR) | set(HOME_ONLY)
own = lambda s: sorted(n for n in s if n in OWNED)
count = lambda s, n: s.count(n)
has = lambda s, n: n in s
check("T1 a site carries every operator tool", all(has(site, n) for n in OPERATOR), [n for n in OPERATOR if not has(site, n)])
check("T2 Node B carries every operator tool", all(has(node_b, n) for n in OPERATOR), [n for n in OPERATOR if not has(node_b, n)])
check("T2b Node B's operator tools equal the site's, name for name", [n for n in OPERATOR if has(node_b, n)] == [n for n in OPERATOR if has(site, n)])
check("T3 a stand-in home built from the site modules carries the site's owned set", own(set(home)) == own(set(site)), sorted(set(own(home)) ^ set(own(site))))
check("T4 no home-only tool on a site", not (set(site) & set(HOME_ONLY)), sorted(set(site) & set(HOME_ONLY)))
check("T5 every home-only tool is on Node B", all(has(node_b, n) for n in HOME_ONLY), [n for n in HOME_ONLY if not has(node_b, n)])
import re
nb = open("nix/node-b.nix").read()
blk = nb[nb.index("environment.systemPackages = with pkgs; ["):]
blk = blk[:blk.index("];")]
words = set(re.findall(r"[A-Za-z][A-Za-z0-9_.-]*", "\n".join(l.split("#")[0] for l in blk.splitlines())))
SRC = {"bash-interactive": "bash", "postgresql": "postgresql_17"}
again = sorted(n for n in OPERATOR if SRC.get(n, n) in words)
check("T6 node-b.nix's systemPackages names no operator tool (declared once, in the shared module)", not again, again)

# T7, T8: the system path holds one build of PostgreSQL and no operator tool twice.
BUILDS = lambda expr: ev(PRE + expr)
pg_of = lambda bs: sorted({b["o"] for b in bs if b["n"].startswith("postgresql")})
b_builds = BUILDS("in builds b.config")
b_final = ev(PRE + "in b.config.services.postgresql.finalPackage.outPath")
check("T7 Node B's system path holds one PostgreSQL build, the one the server runs", pg_of(b_builds) == [b_final], (pg_of(b_builds), b_final))
s_builds = BUILDS(stand(False) + "in builds sys.config")
check("T7 a site with no database holds exactly one PostgreSQL build for its psql", len(pg_of(s_builds)) == 1, pg_of(s_builds))
try:
    st_builds = BUILDS(stand(False, standby=True) + "in builds sys.config")
    st_final = ev(PRE + stand(False, standby=True) + "in sys.config.services.postgresql.finalPackage.outPath")
    check("T7 a site holding the standby has one PostgreSQL build, the server's", pg_of(st_builds) == [st_final], (pg_of(st_builds), st_final))
except SystemExit:
    check("T7 a site holding the standby evaluates in the stand-in", False, "the stand-in did not evaluate")
for label, bs in (("Node B", b_builds), ("a site", s_builds)):
    clash = sorted({b["n"] for b in bs if b["n"] in OPERATOR and len({x["o"] for x in bs if x["n"] == b["n"]}) > 1})
    check(f"T8 {label}: no operator tool has two builds in the system path", not clash, clash)

print(f"\n{len(fail)} failed" if fail else "\nall checks passed")
sys.exit(1 if fail else 0)
