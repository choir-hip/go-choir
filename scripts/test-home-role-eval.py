#!/usr/bin/env python3
# What nix/choir-home.nix does and does not do on a host that is not home, and
# what a host must say to import it. Evaluation only; nothing is built or run.
#
#   python3 scripts/test-home-role-eval.py
#
# Exit 0 only when every check ran and passed. A missing `nix` is a failure
# (exit 1), not a skip: a check that did not run proves nothing.
#
# FAILURE LIST (written before the code; each failed on origin/main 0b38014a2,
# where the module asserted isHome and held Node B's numbers in its text):
#   F2 choirHome.edge and the host's size facts are not options
#   F3 some leaf option under choirHome (vm.*, pressure.*, ...) has a default,
#      so a second home could inherit Node B's value by leaving it out
#   F4 a home that omits one host fact evaluates (it must fail naming it)
#   F5 a host with isHome = false that imports the module defines one of home's
#      services, or changes anything else (units, tmpfiles, firewall, users),
#      or cannot read choirHome.computerPolicy / edgeUpstreams
#   F8 choirHome.edge = "external" still declares Caddy, opens 80/443 from this
#      module, or exposes a route table that is not exactly the Caddy text
#   F9 the default form of go-choir-b no longer serves its names with Caddy
#   F10 the module sets the guests' resolver's hidden paths although the resolver is
#      the machine's; a home with no guests' resolver, no bounded journal or no
#      log-age job evaluates silently (it must fail, naming what to supply)
#   F11 gatewayMemoryMax is a free string, can sit under the gateway's GOMEMLIMIT,
#      and vm.memMib may exceed vm.interactiveMemMib; a zero port is accepted
#   F12 the edge's route table is checked against a hand-picked host set and a
#      parser that skips what it does not know; the real Caddy text has more
#      (a global log block, a per-host access log) and its duties are unstated
#   F13 choirSeam.ingress is set on a site that imports the module
#   F14 a home with no logrotate (enabled, wtmp and btmp with a maxage of at most
#      30, a Persistent timer), a disabled or command-less log-age job or resolver,
#      an empty guestResolver, or cpuCount above interactiveCpuCount, evaluates
#   F15 the edge's duties omit that the services see loopback, and the table's
#      stream matcher, duty texts and error cases are not checked
import json, os, re, shutil, subprocess, sys

repo = subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip()
os.chdir(repo)
if shutil.which("nix") is None:
    print("FAIL: nix is not installed; no check ran"); sys.exit(1)

def run(expr):
    return subprocess.run(["nix", "eval", "--impure", "--json", "--expr", expr.replace("ROOT", repo)],
                          capture_output=True, text=True)
def ev(expr):
    out = run(expr)
    if out.returncode != 0:
        print(out.stderr[-3000:]); sys.exit(2)
    return json.loads(out.stdout)

fail = []
def check(name, ok, detail=""):
    print(("ok   " if ok else "FAIL ") + name + ("" if ok else ": " + str(detail)[:600]))
    if not ok: fail.append(name)

# The 29 units that exist only on a home.
HOME_ONLY = sorted([
    "caddy", "searx", "searx-init", "postgresql", "postgresql-setup",
    "go-choir-postgresql-roles", "go-choir-embedder", "go-choir-embedder-query",
    "go-choir-auth", "go-choir-proxy", "go-choir-maild", "go-choir-corpusd",
    "go-choir-gateway", "go-choir-checkpointd", "go-choir-front-importance",
    "go-choir-goproxy", "go-choir-pkgmirror", "go-choir-digest",
    "go-choir-host-alerts", "go-choir-host-alerts-test", "go-choir-cold-move-stuck", "go-choir-site-computer-unsure",
    "go-choir-paper-liveness-probe", "go-choir-growth-meter", "go-choir-disk-forecast",
    "go-choir-memory-meter", "go-choir-home-ingress",
    "go-choir-snapshot-currency", "go-choir-cold-tier",
])
assert len(HOME_ONLY) == 29
# What a home must say. Every leaf here is an option with no default.
FACTS = {"edge": "caddy", "roomReserveGiB": 100, "snapshotBudgetGiB": 48,
         "guestResolver": "my-resolver", "vm": {"cpuCount": 2, "memMib": 4096, "interactiveCpuCount": 4, "interactiveMemMib": 8192},
         "pressure": {"minMemoryAvailableMiB": 4096, "minStateDirAvailableMiB": 32768},
         "gatewayMemoryGiB": 8, "guestDnsPort": 8053}
EXPORTS = ["extraTmpfilesRules", "edgeUpstreams", "computerPolicy", "hostSecretPaths"]   # read-only or lists, with defaults

def without(d, path):
    d = json.loads(json.dumps(d)); cur = d
    for k in path[:-1]: cur = cur[k]
    del cur[path[-1]]; return d

PRE = r'''
let
  flake = builtins.getFlake "path:ROOT";
  lib = flake.inputs.nixpkgs.lib;
  b = flake.nixosConfigurations.go-choir-b;
  args = b._module.specialArgs;
'''
HOSTPARTS = r'''
      systemd.services.my-resolver = { wantedBy = [ "multi-user.target" ]; serviceConfig.ExecStart = "/bin/true"; };
      services.journald.settings.Journal.MaxRetentionSec = "21day";
      systemd.services.go-choir-log-age = { serviceConfig.ExecStart = "/bin/true"; };
      systemd.timers.go-choir-log-age = { wantedBy = [ "timers.target" ]; timerConfig.OnCalendar = "daily"; };
      services.logrotate.enable = true;
      services.logrotate.settings = lib.genAttrs [ "/var/log/btmp" "/var/log/wtmp" ] (_: { maxage = 21; });
      systemd.timers.logrotate.timerConfig.Persistent = true;
'''
def fresh(is_home, facts, import_home=True, hostparts=True, role=None):
    mods = "ROOT/nix/choir-site.nix ROOT/nix/choir-site-seam.nix" + (" ROOT/nix/choir-home.nix" if import_home else "")
    site = "" if is_home else 'siteId = "node-x"; vmctl = { exec = "/bin/true"; environmentHead = [ ]; environmentTail = [ "VMCTL_PORT=8093" ]; }; snapshotReleaseRetain = false; guestLayeredComputers = [ ]; guestToolProfile = "x"; jailerOnly = "class:test";'
    hp = HOSTPARTS if (hostparts and is_home) else ''
    return PRE + f'''
  sys = lib.nixosSystem {{
    system = "x86_64-linux";
    specialArgs = {{ inherit (args) goChoirPackages choirGo; guestImage = null; guestImageLayered = null; }};
    modules = [ {mods} ({{ lib, ... }}: {{
      boot.loader.grub.devices = [ "nodev" ]; fileSystems."/" = {{ device = "none"; fsType = "tmpfs"; }};
      system.stateVersion = "25.11";
      {hp}
      choirSite = {{ isHome = {"true" if is_home else "false"}; {site} }};
      {('choirSeam.databasePeer.role = "' + role + '";') if role else ""}
      {("choirHome = builtins.fromJSON ''" + json.dumps(facts) + "'';") if import_home and facts is not None else ""}
    }}) ];
  }};
  c = sys.config;
'''

# ---- F3: every leaf option under choirHome has no default -----------------
leaves = ev(PRE + '''
  walk = p: s: lib.concatLists (lib.mapAttrsToList (n: v:
    if n == "_module" then [ ]
    else if (v._type or "") == "option" then
      (if (v.type.name or "") == "submodule" then walk (p + n + ".") (v.type.getSubOptions v.loc)
       else [ { name = p + n; def = v ? default; } ])
    else walk (p + n + ".") v) s);
in walk "" b.options.choirHome''')
leafmap = {l["name"]: l["def"] for l in leaves}
check("F2 the host facts are options", {"edge", "roomReserveGiB", "snapshotBudgetGiB", "vm.cpuCount", "vm.memMib", "vm.interactiveCpuCount",
      "vm.interactiveMemMib", "pressure.minMemoryAvailableMiB", "pressure.minStateDirAvailableMiB", "gatewayMemoryGiB", "guestResolver", "guestDnsPort"} <= set(leafmap), sorted(leafmap))
check("F3 no leaf option under choirHome has a default, apart from the named exports",
      not [n for n, d in leafmap.items() if d and n not in EXPORTS], [n for n, d in leafmap.items() if d])
hs = ev(PRE + 'in { p = b.config.choirHome.hostSecretPaths; t = b.options.choirHome.hostSecretPaths.type.name; }')
check("F3 hostSecretPaths is a non-empty set of strings, typed", len(hs["p"]) > 0 and all(isinstance(v, str) for v in hs["p"].values()) and hs["t"].startswith("attrsOf"), hs)
check("F3 the exports are the ones named and have defaults (read-only or a list)", all(leafmap.get(n) for n in EXPORTS), leafmap)

# ---- F4: a home that omits one fact fails evaluation, naming it ----------
ctl = run(fresh(True, FACTS) + "in c.system.build.toplevel.drvPath")
check("F4 control: a home that sets every fact evaluates", ctl.returncode == 0, ctl.stderr[-800:])
for path in (["edge"], ["vm", "cpuCount"], ["pressure", "minStateDirAvailableMiB"], ["gatewayMemoryGiB"], ["guestDnsPort"], ["guestResolver"],
             ["roomReserveGiB"], ["snapshotBudgetGiB"], ["vm", "interactiveMemMib"], ["pressure", "minMemoryAvailableMiB"],
             ["vm", "memMib"], ["vm", "interactiveCpuCount"]):
    r = run(fresh(True, without(FACTS, path)) + "in c.system.build.toplevel.drvPath")
    name = "choirHome." + ".".join(path)
    check(f"F4 a home that omits {name} fails evaluation and names it", r.returncode != 0 and name in r.stderr, r.stderr[-400:] or "it evaluated")

for whole in (["vm"], ["pressure"]):
    r = run(fresh(True, without(FACTS, whole)) + "in c.system.build.toplevel.drvPath")
    name = "choirHome." + whole[0]
    check(f"F4 a home that omits the whole of {name} fails evaluation and names it", r.returncode != 0 and name in r.stderr, r.stderr[-400:] or "it evaluated")

def must_fail(label, expr, needle):
    r = run(expr + "in c.system.build.toplevel.drvPath")
    check(label, r.returncode != 0 and needle in r.stderr, r.stderr[-500:] or "it evaluated")
# F10: what the host supplies
no_res = HOSTPARTS.replace("my-resolver", "someone-else")
def with_parts(parts, facts=FACTS):
    e = fresh(True, facts, hostparts=False)
    return e.replace("      choirSite = {", parts + "\n      choirSite = {", 1)
must_fail("F10 a home whose guestResolver names no unit fails, naming choirHome.guestResolver", with_parts(no_res), "choirHome.guestResolver")
must_fail("F10 a home with no journal retention fails, naming services.journald", with_parts(HOSTPARTS.replace('services.journald.settings.Journal.MaxRetentionSec = "21day";', "")), "journald")
must_fail("F10 a home with no log-age job fails, naming go-choir-log-age", with_parts(HOSTPARTS.replace("systemd.services.go-choir-log-age", "systemd.services.go-choir-other")), "go-choir-log-age")
must_fail("F10 a home whose resolver unit has no ExecStart fails (a stub unit is not a resolver)", with_parts(HOSTPARTS.replace('serviceConfig.ExecStart = "/bin/true"; };\n      services.journald', 'serviceConfig.Type = "simple"; };\n      services.journald')), "choirHome.guestResolver")
must_fail("F14 a home without logrotate enabled fails, naming services.logrotate", with_parts(HOSTPARTS.replace("services.logrotate.enable = true;", "services.logrotate.enable = false;")), "services.logrotate")
must_fail("F14 a home whose logrotate has no wtmp entry fails, naming it", with_parts(HOSTPARTS.replace('[ "/var/log/btmp" "/var/log/wtmp" ]', '[ "/var/log/btmp" ]')), "/var/log/wtmp")
must_fail("F14 a home whose logrotate keeps files over 30 days fails", with_parts(HOSTPARTS.replace("maxage = 21", "maxage = 45")), "maxage")
must_fail("F14 a home whose logrotate entries set no maxage fails", with_parts(HOSTPARTS.replace("(_: { maxage = 21; })", "(_: { rotate = 5; })")), "maxage")
must_fail("F14 a home whose logrotate timer is not Persistent fails", with_parts(HOSTPARTS.replace("timerConfig.Persistent = true;", "timerConfig.Persistent = false;")), "Persistent")
must_fail("F14 a log-age job with no command fails", with_parts(HOSTPARTS.replace('systemd.services.go-choir-log-age = { serviceConfig.ExecStart = "/bin/true"; };', 'systemd.services.go-choir-log-age = { serviceConfig.Type = "oneshot"; };')), "go-choir-log-age")
must_fail("F14 a disabled log-age job fails", with_parts(HOSTPARTS.replace('systemd.services.go-choir-log-age = { serviceConfig', 'systemd.services.go-choir-log-age = { enable = false; serviceConfig')), "go-choir-log-age")
must_fail("F14 a disabled resolver unit fails, naming choirHome.guestResolver", with_parts(HOSTPARTS.replace('systemd.services.my-resolver = {', 'systemd.services.my-resolver = { enable = false;')), "choirHome.guestResolver")
must_fail("F14 an empty guestResolver is refused by type", fresh(True, dict(FACTS, guestResolver="")), "guestResolver")
must_fail("F14 vm.cpuCount above vm.interactiveCpuCount fails, naming it", fresh(True, dict(FACTS, vm=dict(FACTS["vm"], cpuCount=9))), "choirHome.vm.cpuCount")
okctl = run(with_parts(HOSTPARTS) + "in { r = c.systemd.services ? unbound; i = c.systemd.services.my-resolver.serviceConfig ? InaccessiblePaths; }")
check("F10 the module sets nothing on a resolver it does not own (no unbound unit, no hidden paths on the host's)", okctl.returncode == 0 and json.loads(okctl.stdout) == {"r": False, "i": False}, okctl.stdout + okctl.stderr[-300:])
# F11
must_fail("F11 a gateway cap not above its GOMEMLIMIT (6) fails, naming choirHome.gatewayMemoryGiB", fresh(True, dict(FACTS, gatewayMemoryGiB=6)), "choirHome.gatewayMemoryGiB")
must_fail("F11 vm.memMib above vm.interactiveMemMib fails, naming it", fresh(True, dict(FACTS, vm=dict(FACTS["vm"], memMib=9000))), "choirHome.vm.memMib")
must_fail("F11 a zero guest resolver port is refused", fresh(True, dict(FACTS, guestDnsPort=0)), "guestDnsPort")
gw = run(fresh(True, FACTS) + "in { m = c.systemd.services.go-choir-gateway.serviceConfig.MemoryMax; g = builtins.filter (e: lib.hasPrefix \"GOMEMLIMIT\" e) c.systemd.services.go-choir-gateway.serviceConfig.Environment; }")
check("F11 the gateway's MemoryMax and GOMEMLIMIT text are \"8G\" and \"GOMEMLIMIT=6GiB\" byte for byte", gw.returncode == 0 and json.loads(gw.stdout) == {"m": "8G", "g": ["GOMEMLIMIT=6GiB"]}, gw.stdout + gw.stderr[-300:])

# ---- F5: a site that imports the module and sets none of the facts ---------
SITEVIEW = '''
in {
  names = builtins.attrNames c.systemd.services;
  timers = builtins.attrNames c.systemd.timers;
  activation = builtins.attrNames c.system.activationScripts;
  retentionAfter = c.systemd.services.go-choir-guest-release-retention.after;
  retentionWants = c.systemd.services.go-choir-guest-release-retention.wants;
  retentionEnv = c.systemd.services.go-choir-guest-release-retention.serviceConfig.Environment;
  retentionText = c.systemd.services.go-choir-guest-release-retention.serviceConfig.ExecStart.text or "";
  nixGcEnv = c.systemd.services.go-choir-nix-gc.serviceConfig.Environment;
  vmctlRuntimeDir = c.systemd.services.go-choir-vmctl.serviceConfig.RuntimeDirectory;
  vmctlRuntimeMode = c.systemd.services.go-choir-vmctl.serviceConfig.RuntimeDirectoryMode;
  vmctlEnv = c.systemd.services.go-choir-vmctl.serviceConfig.Environment;
  tmpfiles = c.systemd.tmpfiles.rules;
  tcp = c.networking.firewall.allowedTCPPorts;
  users = builtins.attrNames c.users.users;
  etc = builtins.attrNames c.environment.etc;
  caddy = c.services.caddy.enable; pg = c.services.postgresql.enable;
  units = builtins.mapAttrs (n: v: builtins.hashString "sha256" (v.text or "")) c.systemd.units;
'''
with_home = ev(fresh(False, None) + SITEVIEW + '''
  policy = c.choirHome.computerPolicy; up = c.choirHome.edgeUpstreams;
  ingress = c.choirSeam.ingress;
  vmctlRW = c.systemd.services.go-choir-vmctl.serviceConfig.ReadWritePaths;
}''')
without_home = ev(fresh(False, None, import_home=False) + SITEVIEW + "}")
check("F5 a site that imports the module and sets no fact evaluates, and reads computerPolicy and edgeUpstreams",
      sorted(with_home["policy"]) == ["guestDnsOnly", "guestLayeredComputers", "guestToolProfile", "jailerOnly", "snapshotReleaseRetain"]
      and "choir.news" in with_home["up"]["hosts"], with_home["policy"])
F19_REQUIRED = {"go-choir-guest-release-retention", "go-choir-nix-gc"}
check("F19 a non-home site (choir-site.nix with isHome=false) defines guest-release retention (service+timer) and Nix retention (service+timer+post-deploy activation)",
      F19_REQUIRED <= set(without_home["names"]) and F19_REQUIRED <= set(without_home["timers"])
      and "go-choir-nix-gc-after-deploy" in without_home["activation"],
      (sorted(F19_REQUIRED - set(without_home["names"])), sorted(F19_REQUIRED - set(without_home["timers"])), without_home["activation"]))
check("F19 the site's retention waits for the token header, sets VMCTL_RECORDS_DIR and enforces Nix retention",
      "go-choir-vmctl.service" in without_home["retentionAfter"]
      and "go-choir-site-secrets.service" in without_home["retentionAfter"]
      and "go-choir-site-secrets.service" in without_home["retentionWants"]
      and "VMCTL_RECORDS_DIR=/var/lib/go-choir/vm-state" in without_home["retentionEnv"]
      and "GO_CHOIR_NIX_RETENTION_MODE=enforce" in without_home["nixGcEnv"],
      (without_home["retentionAfter"], without_home["retentionWants"], without_home["retentionEnv"], without_home["nixGcEnv"]))
check("F19 a non-home site's retention reads vmctl's host-local unix socket (never the tunnel URL) and its vmctl creates the 0700 runtime directory",
      'GO_CHOIR_VMCTL_UNIX_SOCKET="/run/go-choir-vmctl/local.sock"' in without_home["retentionText"]
      and "export GO_CHOIR_VMCTL_URL=" not in without_home["retentionText"]
      and "VMCTL_LOCAL_SOCKET=/run/go-choir-vmctl/local.sock" in with_home["vmctlEnv"]
      and "CHOIR_INTERNAL_AUTH_MODE=enforce" in with_home["vmctlEnv"]
      and with_home["vmctlRuntimeDir"] == "go-choir-vmctl" and with_home["vmctlRuntimeMode"] == "0700",
      (without_home["retentionText"][-400:], with_home["vmctlEnv"], with_home["vmctlRuntimeDir"], with_home["vmctlRuntimeMode"]))
check("F20 a site without the home module gets VM_BALLOON_FREE_PAGE_REPORTING=1 in vmctl's environment, once",
      without_home["vmctlEnv"].count("VM_BALLOON_FREE_PAGE_REPORTING=1") == 1,
      [e for e in without_home["vmctlEnv"] if "BALLOON" in e])
check("F20 a site that also imports the home module has the same one setting, once",
      with_home["vmctlEnv"].count("VM_BALLOON_FREE_PAGE_REPORTING=1") == 1,
      [e for e in with_home["vmctlEnv"] if "BALLOON" in e])
check("F13 on a site the module sets no choirSeam.ingress", with_home["ingress"] == {"environment": [], "loadCredential": [], "after": [], "requires": []}, with_home["ingress"])
check("F18 a site's vmctl has no VMCTL_RECORDS_DIR (its records stay in VM_STATE_DIR) and no extra writable path",
      not [e for e in with_home["vmctlEnv"] if e.startswith("VMCTL_RECORDS_DIR")] and with_home["vmctlRW"] == ["/var/lib/go-choir", "/var/lib/go-choir/vm-state"], (with_home["vmctlEnv"], with_home["vmctlRW"]))
check("F5 none of home's 28 units exists on it", not (set(with_home["names"]) & set(HOME_ONLY)), sorted(set(with_home["names"]) & set(HOME_ONLY)))
check("F5 no Caddy, no PostgreSQL server", with_home["caddy"] is False and with_home["pg"] is False)
for k in ("names", "tmpfiles", "tcp", "users", "etc"):
    check(f"F5 importing the module changes nothing in {k}", with_home[k] == without_home[k], f"{with_home[k]} != {without_home[k]}")
changed = sorted(u for u in with_home["units"] if with_home["units"][u] != without_home["units"].get(u))
# The one change is deliberate: the module hands the tunnel's relay the repository's Go
# lane (choirSeam.go = choirGo), so the relay's store path differs; nothing else may.
check("F5 importing the module changes no unit's text but the relay's build (choirSeam.go)",
      changed == ["go-choir-home-relay.service"] and set(with_home["units"]) == set(without_home["units"]), changed)

# A site that imports the home module AND is the database standby (seam role "standby"):
# PostgreSQL runs there, and of home's 28 units only the three nix/postgresql.nix defines.
# postgresql and postgresql-setup are the cluster; go-choir-postgresql-roles exists because
# the file defines it for every cluster, and it does nothing while the server is in recovery
# (the seam's guard), so it makes the role and databases on promotion with no rebuild.
PG3 = {"postgresql", "postgresql-setup", "go-choir-postgresql-roles"}
sbv = ev(fresh(False, None, role="standby") + SITEVIEW + "}")
check("F16 a site that imports the home module with role standby runs PostgreSQL", sbv["pg"] is True, sbv["pg"])
check("F16 and of home's 28 units only the three of nix/postgresql.nix exist there", set(sbv["names"]) & set(HOME_ONLY) == PG3, sorted(set(sbv["names"]) & set(HOME_ONLY)))
check("F16 and no Caddy", sbv["caddy"] is False)
nov = ev(fresh(False, None, role="none") + SITEVIEW + "}")
check("F16 with role none the same site has no PostgreSQL", nov["pg"] is False and not (set(nov["names"]) & set(HOME_ONLY)))

# ---- F8, F9, F12: the edge against the REAL Caddy text -------------------
home = ev(PRE + """
  # nix/choir-host.nix (station B3) turns an external edge into the host's own Caddy
  # blocks; this test is about choir-home.nix, which declares none, so the host says
  # its web server is not NixOS's Caddy.
  e = b.extendModules { modules = [ ({ lib, ... }: { choirHome.edge = lib.mkForce "external"; choirHost.edge.caddy.enable = false; }) ]; };
  cd = b.config.services.caddy;
in {
  caddy = cd.enable; global = cd.globalConfig; gextra = cd.extraConfig; email = cd.email; acmeCA = cd.acmeCA;
  vhosts = builtins.mapAttrs (n: v: { text = v.extraConfig; log = v.logFormat; aliases = v.serverAliases;
                                      listen = v.listenAddresses; acme = v.useACMEHost; }) cd.virtualHosts;
  up = b.config.choirHome.edgeUpstreams;
  userCaddy = b.config.users.users ? caddy;
  extCaddy = e.config.services.caddy.enable; extUserCaddy = e.config.users.users ? caddy; extGroupCaddy = e.config.users.groups ? caddy;
  extNames = builtins.attrNames e.config.systemd.services;
  extLogAge = e.config.systemd.services.go-choir-log-age.after;
  extLogEnv = builtins.attrNames e.config.systemd.services.go-choir-log-age.environment;
  vmctlEnv = b.config.systemd.services.go-choir-vmctl.serviceConfig.Environment;
}""")
check("F9 with edge = caddy the module enables Caddy", home["caddy"] is True)
check("F20 Node B gets VM_BALLOON_FREE_PAGE_REPORTING=1 in vmctl's environment, once",
      home["vmctlEnv"].count("VM_BALLOON_FREE_PAGE_REPORTING=1") == 1,
      [e for e in home["vmctlEnv"] if "BALLOON" in e])
check("F8 with edge = external Caddy is not enabled, has no unit, no user, no group", home["extCaddy"] is False and "caddy" not in home["extNames"]
      and home["extUserCaddy"] is False and home["extGroupCaddy"] is False, home)
check("F8 edge = external: the log-age job neither orders after Caddy nor names its log directory",
      "caddy.service" not in home["extLogAge"] and "CADDY_LOG_DIR" not in home["extLogEnv"], (home["extLogAge"], home["extLogEnv"]))

class Unmodelled(Exception): pass

def tree(text):
    """Caddyfile text to a tree of (statement, children-or-None); comments and blanks dropped."""
    root = []; stack = [root]
    for raw in text.splitlines():
        line = raw.strip()
        if not line or line.startswith("#"): continue
        if line == "}":
            if len(stack) == 1: raise Unmodelled("unbalanced }")
            stack.pop()
        elif line.endswith("{"):
            node = (line[:-1].strip(), []); stack[-1].append(node); stack.append(node[1])
        else:
            stack[-1].append((line, None))
    if len(stack) != 1: raise Unmodelled("unbalanced {")
    return root

def need(cond, what):
    if not cond: raise Unmodelled(what)

def model_vhost(text):
    """Every statement of the home's vhost, or Unmodelled naming the first one not modelled."""
    routes, enc, matchers = [], None, set()
    for st, kids in tree(text):
        if re.fullmatch(r"@compressible not header Accept \*text/event-stream\*", st) and kids is None:
            matchers.add("@compressible")
        elif st == "encode @compressible" and kids is not None:
            need("@compressible" in matchers, "encode uses a matcher that is not defined first")
            enc = {"encodings": [], "types": []}
            for k, kk in kids:
                if k in ("zstd", "gzip") and kk is None: enc["encodings"].append(k)
                elif k == "match" and kk is not None:
                    for t, tt in kk:
                        m = re.fullmatch(r"header Content-Type (\S+)", t)
                        need(m and tt is None, "encode match: " + t)
                        enc["types"].append(m.group(1))
                else: raise Unmodelled("encode: " + k)
        elif (st == "handle" or st.startswith("handle ")) and kids is not None:
            r = {"match": st[7:] if st != "handle" else "*", "upstream": None, "respond": None, "timeouts": {}}
            for k, kk in kids:
                u = re.fullmatch(r"reverse_proxy (127\.0\.0\.1:\d+)", k)
                resp = re.fullmatch(r'respond "([^"]*)" (\d+)', k)
                if u:
                    r["upstream"] = u.group(1)
                    for t, tt in (kk or []):
                        need(t == "transport http" and tt is not None, "reverse_proxy: " + t)
                        for o, oo in tt:
                            m = re.fullmatch(r"(response_header_timeout|read_timeout|write_timeout) (\S+)", o)
                            need(m and oo is None, "transport http: " + o)
                            r["timeouts"][m.group(1)] = m.group(2)
                elif resp and kk is None: r["respond"] = (resp.group(1), int(resp.group(2)))
                else: raise Unmodelled("handle " + r["match"] + ": " + k)
            routes.append(r)
        elif st.startswith("handle_path") or st.startswith("header") or st.startswith("tls") or st.startswith("log") or st.startswith("handle_errors"):
            raise Unmodelled("a directive the edge table does not export: " + st)
        else:
            raise Unmodelled("unknown directive: " + st)
    return routes, enc

def model_redirect(text):
    t = tree(text)
    need(len(t) == 1 and t[0][1] is None, "redirect vhost: " + str(t))
    m = re.fullmatch(r"redir (\S+) permanent", t[0][0]); need(m, "redirect vhost: " + t[0][0])
    return m.group(1)

def model_log(text):
    t = tree(text); d = {}
    for st, k in t:
        m = re.fullmatch(r"(output|format) (\S+)", st); need(m and k is None, "vhost log: " + st); d[m.group(1)] = m.group(2)
    return d

def model_global(text):
    t = tree(text)
    need(len(t) == 1 and t[0][0] == "log" and t[0][1] is not None, "global options: " + str(t))
    d = {}
    for st, k in t[0][1]:
        m = re.fullmatch(r"level (\S+)", st); need(m and k is None, "global log: " + st); d["level"] = m.group(1)
    return d

up = home["up"]
try:
    vh = home["vhosts"]
    check("F12 the exported hosts are exactly the Caddy virtual hosts, as evaluated", set(up["hosts"]) == set(vh), (set(up["hosts"]), set(vh)))
    for n, v in vh.items():
        need(v["aliases"] == [] and v["listen"] == [] and v["acme"] is None, f"{n}: serverAliases, listenAddresses or useACMEHost set: {v}")
    need(home["gextra"] == "" and home["email"] is None and home["acmeCA"] is None, "global extraConfig, email or acmeCA set")
    routes, enc = model_vhost(vh["choir.news"]["text"])
    redirect = model_redirect(vh["choir-ip.com"]["text"])
    glob = model_global(home["global"])
    logs = {n: model_log(v["log"]) for n, v in vh.items()}
    modelled = True
except Unmodelled as e:
    check("F12 every directive of the real Caddy text is modelled", False, e); modelled = False
if modelled:
    check("F12 every directive of the real Caddy text is modelled", True)
    n_handles = len(re.findall(r"(?m)^\s*handle\b", vh["choir.news"]["text"]))
    check("F8 the parse found every handle block (and at least one)", len(routes) == n_handles and n_handles > 0, (len(routes), n_handles))
    exp = up["hosts"]["choir.news"]["routes"]
    check("F8 the exported route list is not empty", bool(exp))
    def norm_c(r):
        t = r["timeouts"]; return (r["match"], r["upstream"], r["respond"],
            (t.get("response_header_timeout"), t.get("read_timeout"), t.get("write_timeout")), not r["match"].endswith("*"))
    def norm_e(x):
        return (x["match"], x.get("upstream"), (x["body"], x["respond"]) if "respond" in x else None,
            (x.get("responseHeaderTimeout"), x.get("readTimeout"), x.get("writeTimeout")), bool(x.get("exact", False)))
    cr = [norm_c(r) for r in routes]; er = [norm_e(x) for x in exp]
    check("F8 the exported route table equals the Caddy text exactly: order, match, upstream, answer, per-route timeouts, exactness", cr == er, f"{cr}\n!=\n{er}")
    c = up["compression"]
    mm = re.search(r"@compressible not header Accept \*([^*]+)\*", vh["choir.news"]["text"])
    check("F15 neverWhenRequestAccepts equals the parsed stream matcher", mm is not None and mm.group(1) == c["neverWhenRequestAccepts"], (mm and mm.group(1), c))
    if enc is None:
        check("F8 the Caddy text has an encode block", False, "no encode @compressible block was parsed")
        enc = {"types": [], "encodings": []}
    check("F8 the compression content types equal the Caddy text's, as lists", enc is not None and enc["types"] == c["contentTypes"], (enc, c))
    check("F8 the encodings equal the Caddy text's", enc["encodings"] == c["encodings"], (enc, c))
    check("F8 the redirect equals the Caddy text's", up["hosts"]["choir-ip.com"] == {"redirect": redirect, "permanent": True}, (redirect, up["hosts"]))
    check("F12 the access log and Caddy's own log level are the Caddy text's", all(l == {"output": up["accessLog"]["output"], "format": up["accessLog"]["format"]} for l in logs.values())
          and glob == {"level": up["caddyLog"]["level"]}, (logs, glob, up["accessLog"], up["caddyLog"]))
    check("F12 the exported access-log text states no number of this machine's", not re.search(r"\d", json.dumps(up["accessLog"])), up["accessLog"])
    # The duties Caddy performs without a directive, and who relies on them.
    d = up["duties"]
    check("F12 the implicit duties are stated: HTTP to HTTPS, certificates, forwarded headers, loopback", all(k in d for k in ("httpToHttps", "certificates", "forwardedHeaders", "loopback")), list(d))
    def texts(x):
        return [x] if isinstance(x, str) else [t for v in x.values() for t in texts(v)] if isinstance(x, dict) else [t for v in x for t in texts(v)]
    check("F15 every duty has non-empty text", all(k in d and all(t.strip() for t in texts(d[k])) and texts(d[k]) for k in d), d)
    ra = set(subprocess.run(["git", "grep", "-l", "RemoteAddr", "--", "*.go", ":!*_test.go"], capture_output=True, text=True).stdout.split())
    lb = {r["file"] for r in d["loopback"]["readers"]}
    check("F15 the loopback readers named exist and read RemoteAddr (git grep)", bool(lb) and lb <= ra, (lb - ra))
    code_readers = set(subprocess.run(["git", "grep", "-l", r'Header.Get("X-Forwarded-', "--", "*.go", ":!*_test.go"], capture_output=True, text=True).stdout.split())
    check("F12 the forwarded-header readers exported are the code's (git grep)", {r["file"] for r in d["forwardedHeaders"]["readers"]} == code_readers, (code_readers, d["forwardedHeaders"]))

if fail:
    print("FAILED: " + ", ".join(fail)); sys.exit(1)
print("home role eval: all checks pass")
