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
# FAILURE LIST (each failed on origin/main, where the tools were declared in
# nix/node-b.nix alone and a site had none from go-choir):
#   T1 a site (isHome = false, seam on, no choir-home.nix) lacks one of the
#      operator tools: jq, python3, sqlite, restic, rsync, ripgrep, psql, ...
#   T2 Node B lacks an operator tool, or its operator tools differ from the
#      site's (the same set on each server)
#   T3 a stand-in home that imports only the site modules differs from the
#      site's toolset (the role changes no tool)
#   T4 a home-only tool (maildctl, demo-account, the build toolchain) is
#      present on a site
#   T5 a home-only tool is missing on Node B
#   T6 an operator tool is declared again in node-b.nix (read from its text), so the lists drift apart again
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
# What the seam adds on every server that imports it (not an operator choice).
SEAM = ["wireguard-tools"]

PRE = r'''
let
  flake = builtins.getFlake "path:ROOT";
  lib = flake.inputs.nixpkgs.lib;
  b = flake.nixosConfigurations.go-choir-b;
  args = b._module.specialArgs;
  names = c: map lib.getName c.environment.systemPackages;
'''
def stand(is_home):
    site = "" if is_home else 'siteId = "node-x"; vmctl = { exec = "/bin/true"; environmentHead = [ ]; environmentTail = [ "VMCTL_PORT=8093" ]; }; snapshotReleaseRetain = false; guestLayeredComputers = [ ]; guestToolProfile = "x"; jailerOnly = "class:test";'
    return f'''
  sys = lib.nixosSystem {{
    system = "x86_64-linux";
    specialArgs = {{ inherit (args) goChoirPackages choirGo; guestImage = null; guestImageLayered = null; }};
    modules = [ ROOT/nix/choir-site.nix ROOT/nix/choir-site-seam.nix ({{ lib, ... }}: {{
      boot.loader.grub.devices = [ "nodev" ]; fileSystems."/" = {{ device = "none"; fsType = "tmpfs"; }};
      system.stateVersion = "25.11";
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

print(f"\n{len(fail)} failed" if fail else "\nall checks passed")
sys.exit(1 if fail else 0)
