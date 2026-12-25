#!/usr/bin/env python3
# Station B3: the host module (nix/choir-host.nix) and the home fact
# (nix/home.nix). Evaluation only; nothing is built.
#
#   python3 -I scripts/test-host-module-eval.py [BASE_REF]      (default origin/main)
#
# Node B is the real configuration (go-choir-b). Node A's configuration is private, so
# "Node A" here is a stand-in: the shared modules plus the facts a host must say, set
# the way scripts/test-home-role-eval.py sets them. The stand-in proves what the
# repository's side does; the real Node A's is the lead's to evaluate (B8).
#
# FAILURE LIST (written before the module; each failed on origin/main, which has no
# host module and no home fact):
#   H1 with nix/home.nix naming node-b, go-choir-b's toplevel differs from the base's
#      with ONLY scripts/node-b-ci-gate replaced (the gate's freeze check is the one
#      named change): the two derivations must be equal, so moving the deploy channel
#      and the isHome fact changed nothing else
#   H2 the guest's system (go-choir-autoputer-vm) differs from the base's
#   H3 with nix/home.nix naming node-a, Node B still evaluates (every assertion), and
#      has none of home's units, no deploy user and no sudo rule for it, no Caddy and
#      no 80 or 443 in the firewall, no off-host backup unit; it has the follow user,
#      its sudo rule, siteId node-b, VMCTL_ROLE=site and the controller on the tunnel
#   H4 with home.nix naming node-a, the stand-in Node A has all of home's units, the
#      deploy user and no follow user, Caddy with the blocks, and its route text equals
#      the text choir-home.nix writes for Node B (comments aside)
#   H5 with home.nix naming node-b, the stand-in Node A is a site: follow user, no
#      deploy user, none of home's units
#   H6 a host that does not say its name, a site that omits the follow address, the
#      follow build program or the controller port, a name home.nix does not know,
#      evaluates (it must fail, naming the option)
#   H7 the seam's rule that only a home is a database primary still holds, in both
#      directions, under home.nix naming either host
#   H8 a deploy key on the follow user is the same key as on the deploy user, and each
#      user's forced command names its own program (not the other's)
#   H9 the role directory /var/lib/choir-role is made on a home and on a site
#   H10 (review 1) on a site no unit that is enabled names home's loopback controller
#      (127.0.0.1:8083, which a site's relay owns) unless it also names the URL it
#      should use; the disk sweep names the site's controller on the tunnel; the
#      release retention is told the site's host-local unix socket (never the tunnel
#      address) and the site vmctl gets that local socket path plus its own 0700
#      runtime directory; a site writes the header form of its internal token; a home's
#      disk sweep and release retention are loopback as before and home's vmctl keeps
#      its go-choir runtime directory
#   H11 the follow channel is a oneshot unit that a switch does not stop or restart,
#      with a RuntimeDirectory and a long start limit, started (not run) by the key's
#      forced command; its program has curl, gawk, coreutils, findutils, nix, git and
#      systemd on a PATH of its own; the follow key's keys are the deploy keys unless
#      the host sets its own
#   H12 a host that imports choir-host.nix alone evaluates (the module brings the
#      site, seam and home modules itself)
#   H13 (review 2) a standing record of Node B's own surface: the home system's unit names,
#      users and sudo rules equal scripts/testdata/node-b-home-surface.txt, which a
#      change updates deliberately (`--record`); it needs no base, so a later edit that
#      changes Node B fails until the list is edited
#   H14 a site must say outright whose keys may start its follow unit; a second
#      definition of the follow user's keys or sudo rule fails evaluation
#   H1 and H2 compare with a base, so they run only while the base does not yet hold
#   the host module (the landing); from then on the other checks stand alone and
#   nothing here depends on a moving base.
# Exit 0 only when every check ran and passed; a missing nix is a failure.
import json, os, re, shutil, subprocess, sys, tempfile

repo = subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip()
os.chdir(repo)
args_ = [a for a in sys.argv[1:] if not a.startswith("--")]
record = "--record" in sys.argv[1:]
base = args_[0] if args_ else "origin/main"
if shutil.which("nix") is None:
    print("FAIL: nix is not installed; no check ran"); sys.exit(1)

tmp = tempfile.mkdtemp(prefix="host-module-eval.")
def untar(ref, dest):
    os.makedirs(dest)
    tar = subprocess.Popen(["git", "archive", ref], stdout=subprocess.PIPE)
    subprocess.check_call(["tar", "-x", "-C", dest], stdin=tar.stdout); tar.wait()
untar(base, f"{tmp}/base")
os.makedirs(f"{tmp}/head")
files = [f for f in subprocess.check_output(["git", "ls-files", "-z", "-co", "--exclude-standard"]).split(b"\0") if f and not f.startswith(b"mobile/") and os.path.exists(f)]
p = subprocess.Popen(["rsync", "-a", "--from0", "--files-from=-", "./", f"{tmp}/head/"], stdin=subprocess.PIPE)
p.communicate(b"\0".join(files) + b"\0"); assert p.returncode == 0
# base plus the gate's one named change
shutil.copytree(f"{tmp}/base", f"{tmp}/basegate", symlinks=True)
shutil.copy2(f"{tmp}/head/scripts/node-b-ci-gate", f"{tmp}/basegate/scripts/node-b-ci-gate")
# head with home moved
shutil.copytree(f"{tmp}/head", f"{tmp}/headA", symlinks=True)
with open(f"{tmp}/headA/nix/home.nix") as f: hn = f.read()
assert 'site = "node-b";' in hn, "nix/home.nix does not name node-b; this test starts from the committed fact"
with open(f"{tmp}/headA/nix/home.nix", "w") as f: f.write(hn.replace('site = "node-b";', 'site = "node-a";'))

def run(expr, root):
    return subprocess.run(["nix", "eval", "--impure", "--json", "--expr", expr.replace("ROOT", f"{tmp}/{root}")], capture_output=True, text=True)
def ev(expr, root):
    out = run(expr, root)
    if out.returncode != 0:
        print(out.stderr[-3000:]); sys.exit(2)
    return json.loads(out.stdout)

fail = []
def check(name, ok, detail=""):
    print(("ok   " if ok else "FAIL ") + name + ("" if ok else ": " + str(detail)[:700]))
    if not ok: fail.append(name)

HOME_ONLY = sorted([
    "searx", "searx-init", "postgresql", "postgresql-setup",
    "go-choir-postgresql-roles", "go-choir-embedder", "go-choir-embedder-query",
    "go-choir-auth", "go-choir-proxy", "go-choir-maild", "go-choir-corpusd",
    "go-choir-gateway", "go-choir-checkpointd", "go-choir-front-importance",
    "go-choir-goproxy", "go-choir-pkgmirror", "go-choir-digest",
    "go-choir-host-alerts", "go-choir-host-alerts-test", "go-choir-cold-move-stuck", "go-choir-site-computer-unsure",
    "go-choir-paper-liveness-probe", "go-choir-growth-meter", "go-choir-disk-forecast",
    "go-choir-memory-meter", "go-choir-home-ingress",
    "go-choir-snapshot-currency", "go-choir-cold-tier",
])
BACKUP = ["go-choir-offhost-backup", "go-choir-offhost-backup-verify", "go-choir-offhost-backup-prune", "go-choir-offhost-backup-freshness"]

PRE = r'''
let
  flake = builtins.getFlake "path:ROOT";
  lib = flake.inputs.nixpkgs.lib;
  b = flake.nixosConfigurations.go-choir-b;
  args = b._module.specialArgs;
'''

# ---- H1, H2: nothing moved while the fact says node-b -----------------------
# The landing proof: while the base has no host module, go-choir-b at the head equals the
# base with only the gate's freeze check and the role directory's tmpfiles rule added, and
# the guest system equals the base's. Once the base holds the module this has been proved
# and the comparison is meaningless (the base moves); the checks below stand alone.
drv = lambda root: ev(PRE + "in b.config.system.build.toplevel.drvPath", root)
guest = lambda root: ev(PRE + "in flake.nixosConfigurations.go-choir-autoputer-vm.config.system.build.toplevel.drvPath", root)
short = lambda p: os.path.basename(p)[:12]
if not os.path.exists(f"{tmp}/base/nix/home.nix"):
    nbp = f"{tmp}/basegate/nix/node-b.nix"
    with open(nbp) as f: nb_text = f.read()
    marker = '"f+ /var/lib/go-choir/ci-gate-epoch-mode 0644 root root - ${ciGateEpochCheck}"'
    assert nb_text.count(marker) == 1
    with open(nbp, "w") as f: f.write(nb_text.replace(marker, marker + '\n    "d /var/lib/choir-role 0755 root root -"'))
    d_base, d_basegate, d_head = drv("base"), drv("basegate"), drv("head")
    print(f"     go-choir-b toplevel: base {short(d_base)}  base+gate+role dir {short(d_basegate)}  head {short(d_head)}")
    check("H1 the head's go-choir-b equals the base's with only the gate and the role directory's rule added", d_basegate == d_head, f"{d_basegate} != {d_head}")
    check("H1 the change is real: the base's and the head's differ", d_base != d_head)
    g_base, g_head = guest("base"), guest("head")
    print(f"     go-choir-autoputer-vm toplevel: base {short(g_base)}  head {short(g_head)}")
    check("H2 the guest system's derivation is unchanged", g_base == g_head, f"{g_base} != {g_head}")
else:
    print("     H1, H2: not run: the base already holds nix/home.nix (they are the landing proof)")

# ---- H3: Node B when node-a is home ------------------------------------------
NODEB = PRE + r'''
  c = b.config;
in {
  drv = c.system.build.toplevel.drvPath;
  names = builtins.attrNames c.systemd.services;
  tcp = c.networking.firewall.allowedTCPPorts;
  users = builtins.attrNames c.users.users;
  isHome = c.choirSite.isHome; siteId = c.choirSite.siteId; caddy = c.services.caddy.enable;
  caddyVhosts = builtins.attrNames c.services.caddy.virtualHosts;
  serviceIngressHosts = builtins.attrNames c.choirSite.serviceIngressHosts;
  sudoUsers = lib.concatMap (r: r.users or []) c.security.sudo.extraRules;
  vmctlEnv = c.systemd.services.go-choir-vmctl.serviceConfig.Environment;
  vmctlAfter = c.systemd.services.go-choir-vmctl.after;
  follow = c.users.users.choir-follow.openssh.authorizedKeys.keys;
  seam = { overTunnel = c.choirSeam.vmctlOverTunnel; port = c.choirSeam.vmctlPort; };
  tmpfiles = c.systemd.tmpfiles.rules;
}'''
nb = ev(NODEB, "headA")
check("H3 Node B evaluates with node-a home, and is not home", nb["isHome"] is False and nb["siteId"] == "node-b", nb["siteId"])
check("H3 none of home's units, and Caddy serves only this site's own serviceIngressHosts (no choir.news/choir-ip.com)",
      not (set(nb["names"]) & set(HOME_ONLY))
      and set(nb["caddyVhosts"]) == set(nb["serviceIngressHosts"])
      and "choir.news" not in nb["caddyVhosts"] and "choir-ip.com" not in nb["caddyVhosts"]
      and nb["caddy"] is bool(nb["serviceIngressHosts"]),
      (sorted(set(nb["names"]) & set(HOME_ONLY)), nb["caddy"], nb["caddyVhosts"], nb["serviceIngressHosts"]))
check("H3 no off-host backup unit", not (set(nb["names"]) & set(BACKUP)), sorted(set(nb["names"]) & set(BACKUP)))
check("H3 no deploy user, no sudo rule for it; the follow user and its rule", "choir-deploy" not in nb["users"] and "choir-deploy" not in nb["sudoUsers"]
      and "choir-follow" in nb["users"] and nb["sudoUsers"].count("choir-follow") == 1, (nb["users"], nb["sudoUsers"]))
check("H3 no 80 or 443 in the firewall", nb["tcp"] == [22], nb["tcp"])
check("H3 vmctl runs as a site on the tunnel", "VMCTL_ROLE=site" in nb["vmctlEnv"] and "VMCTL_SITE_ID=node-b" in nb["vmctlEnv"]
      and nb["seam"] == {"overTunnel": True, "port": 8093}, (nb["vmctlEnv"], nb["seam"]))
check("H3 the units Node B still has are all machine units: go-choir-vmctl and the seam are there",
      {"go-choir-vmctl", "go-choir-site-key", "go-choir-home-relay", "unbound"} <= set(nb["names"]), sorted(nb["names"]))

# ---- H10, H11: the sweep of units on a site, the follow channel ---------------
UNITVIEW = r'''
  svcs = c.systemd.services;
  txt = n: let s = svcs.${n}; sc = s.serviceConfig or {}; es = sc.ExecStart or "";
    envs = s.environment or {}; envl = sc.Environment or [];
  in (if builtins.isAttrs es then (es.text or "") else if builtins.isString es then es else "")
     + (s.script or "") + lib.concatStringsSep " " (lib.mapAttrsToList (k: v: "${k}=${toString v}") envs)
     + lib.concatStringsSep " " (if builtins.isList envl then envl else [ envl ]);
  names = builtins.attrNames svcs;
  names8083 = lib.filter (n: lib.hasInfix "8083" (txt n)) names;
'''
SWEEP = PRE + r'''
  c = b.config;
''' + UNITVIEW + r'''
in {
  names = builtins.attrNames svcs;
  loopbackNoOverride = lib.filter (n: !(lib.hasInfix "VMCTL_URL" (txt n)) && (lib.hasInfix "127.0.0.1:8083" (txt n) || lib.hasInfix "localhost:8083" (txt n))) names;
  any8083NoOverride = lib.filter (n: !(lib.hasInfix "VMCTL_URL" (txt n))) names8083;
  diskGc = txt "go-choir-disk-gc"; retention = txt "go-choir-guest-release-retention";
  vmctlLocalEnv = svcs.go-choir-vmctl.serviceConfig.Environment;
  vmctlRuntimeDir = svcs.go-choir-vmctl.serviceConfig.RuntimeDirectory;
  vmctlRuntimeMode = svcs.go-choir-vmctl.serviceConfig.RuntimeDirectoryMode;
  retentionEnv = svcs.go-choir-guest-release-retention.serviceConfig.Environment;
  timers = builtins.attrNames c.systemd.timers;
  activation = builtins.attrNames c.system.activationScripts;
  retentionAfter = svcs.go-choir-guest-release-retention.after;
  retentionWants = svcs.go-choir-guest-release-retention.wants;
  nixGcEnv = svcs.go-choir-nix-gc.serviceConfig.Environment;
  secrets = txt "go-choir-site-secrets"; secretsCred = svcs.go-choir-disk-gc.serviceConfig.LoadCredential or [];
  retentionCred = svcs.go-choir-guest-release-retention.serviceConfig.LoadCredential or [];
  follow = let f = svcs.choir-follow-home; in {
    rIC = f.restartIfChanged; sIC = f.stopIfChanged; xs = f.unitConfig."X-StopOnRemoval"; rd = f.serviceConfig.RuntimeDirectory;
    to = f.serviceConfig.TimeoutStartSec; type = f.serviceConfig.Type; text = f.serviceConfig.ExecStart.text; env = f.environment;
  };
  sudo = lib.concatMap (r: map (x: x.command) (lib.optionals (builtins.elem "choir-follow" (r.users or [])) r.commands)) c.security.sudo.extraRules;
  followKeys = c.users.users.choir-follow.openssh.authorizedKeys.keys; deployKeys = [];
}'''
sw = ev(SWEEP, "headA")
check("H10 on a site (not on a home; a textual check of each unit's own text and environment, not of scripts it calls) no unit names home's loopback controller without the URL it should use", sw["loopbackNoOverride"] == [], sw["loopbackNoOverride"])
check("H10 ... and no unit names 8083 at all without it", sw["any8083NoOverride"] == [], sw["any8083NoOverride"])
check("H10 the disk sweep calls the site's controller on the tunnel", "http://10.66.0.2:8093/internal/vmctl/reclaim" in sw["diskGc"] and "127.0.0.1:8083" not in sw["diskGc"], sw["diskGc"][-300:])
check("H10 the release retention uses vmctl's host-local unix socket, never the tunnel controller URL",
      'GO_CHOIR_VMCTL_UNIX_SOCKET="/run/go-choir-vmctl/local.sock"' in sw["retention"]
      and "export GO_CHOIR_VMCTL_URL=" not in sw["retention"], sw["retention"][-500:])
check("H10 a site's vmctl serves the local socket from its own 0700 runtime directory and enforces internal auth",
      "VMCTL_LOCAL_SOCKET=/run/go-choir-vmctl/local.sock" in sw["vmctlLocalEnv"]
      and "CHOIR_INTERNAL_AUTH_MODE=enforce" in sw["vmctlLocalEnv"]
      and sw["vmctlRuntimeDir"] == "go-choir-vmctl" and sw["vmctlRuntimeMode"] == "0700",
      (sw["vmctlLocalEnv"], sw["vmctlRuntimeDir"], sw["vmctlRuntimeMode"]))
check("H15 on a site guest-release retention and Nix retention exist with their timers and post-deploy activation",
      {"go-choir-guest-release-retention", "go-choir-nix-gc"} <= set(sw["names"])
      and {"go-choir-guest-release-retention", "go-choir-nix-gc"} <= set(sw["timers"])
      and "go-choir-nix-gc-after-deploy" in sw["activation"],
      (sorted(set(["go-choir-guest-release-retention", "go-choir-nix-gc"]) - set(sw["names"])), sorted(sw["timers"]), sorted(sw["activation"])))
check("H15 on a site retention waits for the token header and Nix retention enforces",
      "go-choir-site-secrets.service" in sw["retentionAfter"] and "go-choir-site-secrets.service" in sw["retentionWants"]
      and "GO_CHOIR_NIX_RETENTION_MODE=enforce" in sw["nixGcEnv"],
      (sw["retentionAfter"], sw["retentionWants"], sw["nixGcEnv"]))
check("H10 a site writes the header form of its internal token, from the token, every start", "internal-service-token.header" in sw["secrets"] and "X-Choir-Internal-Token" in sw["secrets"], sw["secrets"])
check("H10 the sweep's credential file is the one the site writes", any(c.endswith("/internal-service-token.header") for c in sw["secretsCred"] + sw["retentionCred"]), (sw["secretsCred"], sw["retentionCred"]))
fo = sw["follow"]
check("H11 the follow unit is a oneshot a switch does not stop or restart, with its own runtime directory and a long limit",
      fo["rIC"] is False and fo["sIC"] is False and fo["xs"] is False and fo["rd"] == "choir-follow-home" and fo["to"] == "60min" and fo["type"] == "oneshot", fo)
check("H11 its program has the tools it calls on a PATH of its own", all(f"-{t}-" in fo["text"] for t in ("curl", "gawk", "coreutils", "findutils", "nix", "git", "systemd")), fo["text"][:400])
check("H11 its facts are in the unit's environment", fo["env"]["CHOIR_FOLLOW_HOME_URL"] == "https://choir.news" and fo["env"]["CHOIR_FOLLOW_RESTART"] == "go-choir-vmctl.service"
      and fo["env"]["CHOIR_FOLLOW_STATE"] == "/var/lib/go-choir/site-follows-commit" and fo["env"]["CHOIR_FOLLOW_BUILD"].startswith("/nix/store/"), fo["env"])
check("H11 the follow user's sudo rules are two exact commands, no wildcard: start the unit, and the journal reader that takes no argument",
      len(sw["sudo"]) == 2 and any(c.endswith("systemctl start choir-follow-home.service") for c in sw["sudo"])
      and any(re.fullmatch(r"/nix/store/[0-9a-z]{32}-choir-follow-journal", c) for c in sw["sudo"]) and not any("*" in c for c in sw["sudo"]), sw["sudo"])
check("H11 the follow keys carry the forced command that starts the unit", len(sw["followKeys"]) == 1 and all("choir-follow-forced-command" in k for k in sw["followKeys"]), sw["followKeys"])
home_sweep = ev(PRE + r'''
  c = b.config;
''' + UNITVIEW + r'''
in { diskGc = txt "go-choir-disk-gc"; retention = txt "go-choir-guest-release-retention"; hasFollow = svcs ? choir-follow-home; hasSiteSecrets = svcs ? go-choir-site-secrets; tmp = c.systemd.tmpfiles.rules;
  vmctlLocalEnv = svcs.go-choir-vmctl.serviceConfig.Environment; vmctlRuntimeDir = svcs.go-choir-vmctl.serviceConfig.RuntimeDirectory; }''', "head")
check("H10 control: a home's disk sweep is loopback, its release retention sets no URL or socket, and its vmctl keeps the go-choir runtime directory",
      "127.0.0.1:8083/internal/vmctl/reclaim" in home_sweep["diskGc"] and "export GO_CHOIR_VMCTL_URL" not in home_sweep["retention"]
      and "export GO_CHOIR_VMCTL_UNIX_SOCKET=" not in home_sweep["retention"]
      and "VMCTL_LOCAL_SOCKET" not in " ".join(home_sweep["vmctlLocalEnv"])
      and home_sweep["vmctlRuntimeDir"] == "go-choir",
      (home_sweep["diskGc"][-200:], home_sweep["retention"][-200:], home_sweep["vmctlLocalEnv"], home_sweep["vmctlRuntimeDir"]))
check("H11 a home has no follow unit", home_sweep["hasFollow"] is False)
check("H10 the header-form token is written by the site-only secrets unit: a home has none, so a home never writes it", home_sweep["hasSiteSecrets"] is False)
ROLE = "d /var/lib/choir-role 0755 root root -"
check("H9 the role directory is made on a home", ROLE in home_sweep["tmp"], home_sweep["tmp"][-5:])
check("H9 the role directory is made on a site", ROLE in nb["tmpfiles"], nb["tmpfiles"][-5:])

# ---- H4, H5, H6, H7: a stand-in for Node A -----------------------------------
FACTS = {"edge": "external", "roomReserveGiB": 100, "snapshotBudgetGiB": 48,
         "guestResolver": "my-resolver", "vm": {"cpuCount": 2, "memMib": 4096, "interactiveCpuCount": 4, "interactiveMemMib": 8192},
         "pressure": {"minMemoryAvailableMiB": 4096, "minStateDirAvailableMiB": 32768},
         "gatewayMemoryGiB": 8, "guestDnsPort": 8053}
HOSTPARTS = r'''
      systemd.services.my-resolver = { wantedBy = [ "multi-user.target" ]; serviceConfig.ExecStart = "/bin/true"; };
      services.journald.settings.Journal.MaxRetentionSec = "21day";
      systemd.services.go-choir-log-age = { serviceConfig.ExecStart = "/bin/true"; };
      systemd.timers.go-choir-log-age = { wantedBy = [ "timers.target" ]; timerConfig.OnCalendar = "daily"; };
      services.logrotate.enable = true;
      services.logrotate.settings = lib.genAttrs [ "/var/log/btmp" "/var/log/wtmp" ] (_: { maxage = 21; });
      systemd.timers.logrotate.timerConfig.Persistent = true;
'''
def stand(name="node-a", facts=FACTS, follow=True, port=True, build=True, role=None, keys=True, extra="", view="c.system.build.toplevel.drvPath"):
    f = extra
    if keys: f += 'choirHost.follow.authorizedKeys = config.choirHost.ciKeys;\n'
    if name: f += f'choirHost.name = "{name}";\n'
    if follow: f += 'choirHost.follow.homeUrl = "https://home.example";\n'
    if build: f += 'choirHost.follow.build = "/bin/true";\n'
    if port: f += 'choirHost.site.vmctlPort = 8093;\n'
    f += 'choirHost.site.vmctlPackage = args.goChoirPackages.vmctl;\n'
    return PRE + f'''
  sys = lib.nixosSystem {{
    system = "x86_64-linux";
    specialArgs = {{ inherit (args) goChoirPackages choirGo; guestImage = null; guestImageLayered = null; }};
    modules = [ ROOT/nix/choir-host.nix ({{ lib, config, pkgs, ... }}: {{
      boot.loader.grub.devices = [ "nodev" ]; fileSystems."/" = {{ device = "none"; fsType = "tmpfs"; }};
      system.stateVersion = "25.11";
      {HOSTPARTS}
      {f}
      {('choirSeam.databasePeer.role = "' + role[0] + '";' + (' choirSeam.databasePeer.replicationPasswordFile = "/run/x";' if role[0] == "primary" else "")) if role else ""}
      choirHome = builtins.fromJSON ''{json.dumps(facts)}'';
    }}) ];
  }};
  c = sys.config;
in {view}'''.replace("ROOT/nix", "ROOT/nix")
# the unit-names / users view
SA = r'''{ drv = c.system.build.toplevel.drvPath; names = builtins.attrNames c.systemd.services; users = builtins.attrNames c.users.users;
  sudoUsers = lib.concatMap (r: r.users or []) c.security.sudo.extraRules; isHome = c.choirSite.isHome;
  caddyText = (c.services.caddy.virtualHosts."choir.news".extraConfig or ""); redirText = (c.services.caddy.virtualHosts."choir-ip.com".extraConfig or "");
  caddyOn = c.services.caddy.enable; caddyVhosts = builtins.attrNames c.services.caddy.virtualHosts;
  serviceIngressHosts = builtins.attrNames c.choirSite.serviceIngressHosts;
  deployKeys = c.users.users.choir-deploy.openssh.authorizedKeys.keys or [];
  followKeys = c.users.users.choir-follow.openssh.authorizedKeys.keys or []; }'''
sa_home = ev(stand(view=SA), "headA")
check("H4 the stand-in is home and has all of home's units", sa_home["isHome"] is True and set(HOME_ONLY) <= set(sa_home["names"]), sorted(set(HOME_ONLY) - set(sa_home["names"])))
check("H4 the stand-in has the deploy user and its rule, and no follow user", "choir-deploy" in sa_home["users"] and [u for u in sa_home["sudoUsers"] if u != "root"] == ["choir-deploy"] and "choir-follow" not in sa_home["users"], (sa_home["users"], sa_home["sudoUsers"]))
check("H4 the stand-in has a Caddy", sa_home["caddyOn"] and "caddy" in sa_home["names"])
def norm(t): return re.sub(r"\s+", " ", "\n".join(l for l in t.splitlines() if not l.strip().startswith("#"))).strip()
nb_home = ev(PRE + 'in { t = b.config.services.caddy.virtualHosts."choir.news".extraConfig; r = b.config.services.caddy.virtualHosts."choir-ip.com".extraConfig; }', "head")
check("H4 the stand-in's route text equals the text choir-home.nix writes for Node B (comments aside)", norm(sa_home["caddyText"]) == norm(nb_home["t"]),
      f"\n--- stand-in\n{norm(sa_home['caddyText'])}\n--- node b\n{norm(nb_home['t'])}")
check("H4 the redirect block equals too", norm(sa_home["redirText"]) == norm(nb_home["r"]), (sa_home["redirText"], nb_home["r"]))
ACTIVE_CI_KEY = "AAAAC3NzaC1lZDI1NTE5AAAAIE7iua6bFECMzTk6SP6Xg+rgkqJtJQ+arx+2dlUV0MKJ"
check("H8 the deploy user takes the active CI key with its deploy forced command",
      len(sa_home["deployKeys"]) == 1 and all("ci-deploy-forced-command" in k and ACTIVE_CI_KEY in k for k in sa_home["deployKeys"]), sa_home["deployKeys"])

sa_site = ev(stand(view=SA), "head")
sa_site_no_svc = ev(stand(extra="choirSite.services = lib.mkForce { };\n", view=SA), "head")
check("H5 the stand-in under node-b home is a site: follow user and rule, no deploy user, none of home's units, Caddy serves only its serviceIngressHosts (and is off when none)",
      sa_site["isHome"] is False and "choir-follow" in sa_site["users"] and "choir-deploy" not in sa_site["users"] and [u for u in sa_site["sudoUsers"] if u != "root"] == ["choir-follow"]
      and not (set(sa_site["names"]) & set(HOME_ONLY))
      and set(sa_site["caddyVhosts"]) == set(sa_site["serviceIngressHosts"])
      and "choir.news" not in sa_site["caddyVhosts"] and "choir-ip.com" not in sa_site["caddyVhosts"]
      and sa_site["caddyOn"] is bool(sa_site["serviceIngressHosts"])
      and sa_site_no_svc["caddyOn"] is False and "caddy" not in sa_site_no_svc["names"],
      (sa_site["sudoUsers"], sorted(set(sa_site["names"]) & set(HOME_ONLY)), sa_site["caddyVhosts"], sa_site_no_svc["caddyOn"]))
check("H8 the follow keys carry the exact same active CI key with the follow forced command, not the deploy gate's",
      len(sa_site["followKeys"]) == 1
      and all("follow-forced-command" in k and "ci-deploy" not in k and ACTIVE_CI_KEY in k for k in sa_site["followKeys"])
      and sa_home["deployKeys"][0].split("ssh-ed25519 ", 1)[1] == sa_site["followKeys"][0].split("ssh-ed25519 ", 1)[1],
      (sa_home["deployKeys"], sa_site["followKeys"]))

def must_fail(label, expr, needle, root):
    r = run(expr, root)
    check(label, r.returncode != 0 and needle in r.stderr, r.stderr[-600:] or "it evaluated")
must_fail("H6 a host that does not say its name fails, naming choirHost.name", stand(name=None), "choirHost.name", "head")
must_fail("H6 a site without the follow address fails, naming choirHost.follow.homeUrl", stand(follow=False), "choirHost.follow.homeUrl", "head")
must_fail("H6 a site without the follow build program fails, naming choirHost.follow.build", stand(build=False), "choirHost.follow.build", "head")
must_fail("H6 a site without the controller port fails, naming choirHost.site.vmctlPort", stand(port=False), "choirHost.site.vmctlPort", "head")
must_fail("H6 a home without the controller port needs nothing: control (it evaluates)" if False else "H6 an unknown host name is refused by type", stand(name="node-c"), "choirHost.name", "head")
must_fail("H14 a site must say whose keys may follow: no authorizedKeys fails, naming choirHost.follow.authorizedKeys", stand(keys=False), "choirHost.follow.authorizedKeys", "head")
must_fail("H14 a second definition of the follow user's keys fails evaluation, naming users.users.choir-follow",
          stand(extra='users.users.choir-follow.openssh.authorizedKeys.keys = [ "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOwnerOwnerOwnerOwnerOwnerOwnerOwnerOwnerOwner own" ];\n'), "users.users.choir-follow", "head")
for label, field in (
    ("keyFiles", 'users.users.choir-follow.openssh.authorizedKeys.keyFiles = [ "/etc/x.pub" ];'),
    ("extraGroups", 'users.users.choir-follow.extraGroups = [ "wheel" ];'),
    ("shell", 'users.users.choir-follow.shell = lib.mkForce pkgs.zsh;'),
    ("home", 'users.users.choir-follow.home = lib.mkForce "/home/f";'),
    ("a password", 'users.users.choir-follow.hashedPassword = "!";'),
):
    must_fail(f"H14 a second definition of the follow user's {label} fails evaluation, naming users.users.choir-follow", stand(extra=field + "\n"), "users.users.choir-follow", "head")
for label, field in (
    ("a second ExecStart", 'systemd.services.choir-follow-home.serviceConfig.ExecStart = [ "/bin/true" ];'),
    ("an environment variable", 'systemd.services.choir-follow-home.environment.EXTRA = "x";'),
    ("wantedBy", 'systemd.services.choir-follow-home.wantedBy = [ "multi-user.target" ];'),
    ("a script", 'systemd.services.choir-follow-home.script = "true";'),
    ("a serviceConfig field", 'systemd.services.choir-follow-home.serviceConfig.ExecStartPre = "/bin/true";'),
):
    must_fail(f"H14 a second definition of the follow unit with {label} fails evaluation, naming systemd.services.choir-follow-home", stand(extra=field + "\n"), "systemd.services.choir-follow-home", "head")
must_fail("H14 a second sudo rule for the follow user fails evaluation, naming security.sudo.extraRules",
          stand(extra='security.sudo.extraRules = [ { users = [ "choir-follow" ]; commands = [ { command = "/bin/true"; options = [ "NOPASSWD" ]; } ]; } ];\n'), "security.sudo.extraRules", "head")
# a home does not need the site's facts
r = run(stand(follow=False, build=False, port=False, keys=False), "headA")
check("H6 control: a home needs none of the site's facts", r.returncode == 0, r.stderr[-600:])
# home.nix naming a site no host has
bad = f"{tmp}/headBad"; shutil.copytree(f"{tmp}/head", bad, symlinks=True)
open(f"{bad}/nix/home.nix", "w").write(hn.replace('site = "node-b";', 'site = "node-c";'))
must_fail("H6 nix/home.nix naming an unknown site fails, naming nix/home.nix", stand(), "nix/home.nix", "headBad")
must_fail("H6 ... and on Node B too", PRE + "in b.config.system.build.toplevel.drvPath", "nix/home.nix", "headBad")

# H7: only a home is a primary, only a site a standby, under either fact
must_fail("H7 a site that is the database primary fails (home.nix node-b)", stand(role=("primary",)), "coherent pair", "head")
must_fail("H7 a home that is the database standby fails (home.nix node-a)", stand(role=("standby",)), "coherent pair", "headA")
r = run(stand(role=("primary",)), "headA")
check("H7 control: the same host as home may be the primary", r.returncode == 0, r.stderr[-600:])
r = run(stand(role=("standby",)), "head")
check("H7 control: the same host as a site may be the standby", r.returncode == 0, r.stderr[-600:])

# ---- H13: Node B's own surface, recorded ------------------------------------
SURFACE = PRE + r'''
  c = b.config;
in {
  units = builtins.attrNames c.systemd.services;
  users = builtins.attrNames c.users.users;
  sudo = map (r: { users = r.users or []; commands = map (x: x.command) (r.commands or []); }) c.security.sudo.extraRules;
}'''
sf = ev(SURFACE, "head")
hashed = lambda t: re.sub(r"/nix/store/[0-9a-z]{32}-", "/nix/store/HASH-", t)
lines = sorted([f"unit {u}" for u in sf["units"]] + [f"user {u}" for u in sf["users"]]
               + [f"sudo {','.join(r['users'])}: {' | '.join(hashed(c) for c in r['commands'])}" for r in sf["sudo"]])
rec_path = f"{repo}/scripts/testdata/node-b-home-surface.txt"
if record:
    os.makedirs(os.path.dirname(rec_path), exist_ok=True)
    with open(rec_path, "w") as f: f.write("\n".join(lines) + "\n")
    print(f"     recorded {len(lines)} lines in scripts/testdata/node-b-home-surface.txt")
try:
    recorded = open(rec_path).read().split("\n")[:-1]
except OSError as e:
    recorded = None
    check("H13 the record exists", False, e)
def surface_diff(rec, cur):
    return sorted(set(rec) - set(cur)), sorted(set(cur) - set(rec))
if recorded is not None:
    # The check can fail: one line removed from, one changed in, and one added to a copy of the list
    # (in memory; the file is never touched) each make it refuse.
    mut_removed = recorded[1:]
    mut_changed = [recorded[0] + "x"] + recorded[1:]
    mut_added = recorded + ["unit go-choir-not-a-unit"]
    check("H13 the check can fail: a copy of the list with a line removed, changed or added is refused", all(any(surface_diff(m, lines)) for m in (mut_removed, mut_changed, mut_added)), "")
    gone, new = surface_diff(recorded, lines)
    check("H13 Node B's unit names, users and sudo rules equal scripts/testdata/node-b-home-surface.txt (edit it deliberately with --record)",
          not gone and not new, f"gone: {gone[:8]} new: {new[:8]}")

shutil.rmtree(tmp, ignore_errors=True)
if fail:
    print(f"\n{len(fail)} FAILED"); sys.exit(1)
print("\nall checks passed")
