#!/usr/bin/env python3
# The flake is read as git+file (the tracked files only), and the modules are taken from its
# store copy: a path: flake and a ROOT/... path would copy the whole lane, with its ignored
# files, into the store on every evaluation (minutes, and gates stalled on it).
# FAILURE LIST (written before nix/choir-state-ship.nix; every item fails on the
# commit before, where the module does not exist):
#   N1 role "none" adds nothing: the toplevel derivation of a host that imports the
#      module with role none is the toplevel of the same host without it
#   S1 a source gets the unprivileged account "stateship" with exactly three
#      authorized_keys entries, each restrict,from=<peer tunnel address>,command=
#      "sudo -n <program> -config <file> <send|confirm|manifest>" and its own key
#   S2 the sudo rules name exactly those three command lines, NOPASSWD, as root, and
#      keep SSH_ORIGINAL_COMMAND for this account only
#   S3 the reaper unit and its 15 minute timer exist; no pull, rehearsal or check unit
#   S4 the ssh port is among the peer's tunnel ports on a source (and only there)
#   S5 the snapshots directory is created root-only
#   R1 a replica has the pull timer (15 minutes after the last pass ended, never
#      OnUnitActiveSec: passes cannot overlap), the pull unit has no start timeout,
#      the rehearsal runs daily, the check unit and its timer exist
#   R2 a replica has no account, no sudo rule, no extra tunnel port
#   A1 incoherent settings are refused: two equal keys, a key that is not ed25519 or
#      carries an option or a quote, snapshots inside the state, a relative path, no
#      key directory, a stall limit not below the no-progress alert, a send alert that
#      would fire inside the pass interval
#   C1 every key of the generated configuration is one the program reads (the
#      program refuses unknown keys), and the file is in the store
#
#   scripts/test-state-ship-eval.sh        (needs nix; skips itself without it)
import json, os, re, shutil, subprocess, sys

repo = subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip()
os.chdir(repo)
if shutil.which("nix") is None:
    print("skip: nix is not installed"); sys.exit(0)

def ev(expr, raw=False):
    # Each evaluation is bounded and retried once: a nix process that stalls (it has, when several
    # checks evaluate at the same time) must fail the check or be repeated, never hold the gates
    # until their stall limit.
    last = ""
    for attempt in (1, 2):
        try:
            out = subprocess.run(["nix", "eval", "--impure", "--raw" if raw else "--json", "--expr", expr.replace("ROOT", repo)],
                                 capture_output=True, text=True, timeout=600)
        except subprocess.TimeoutExpired:
            last = "nix eval timed out after 600s (attempt %d)" % attempt
            print(last)
            continue
        if out.returncode != 0:
            print(out.stderr[-3000:]); sys.exit(2)
        return out.stdout if raw else json.loads(out.stdout)
    print(last); sys.exit(2)

K1 = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA1"
K2 = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA2"
K3 = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA3"

def system(home, role, extra="", module=True):
    ss = ""
    if role != "none":
        ss = 'choirStateShip.keyDirs.secrets = "/var/lib/go-choir/secrets/keys";'
    if role == "source":
        ss += ('choirStateShip.statePath = "/srv/state"; choirStateShip.source.snapshotsPath = "/srv/state-snapshots";'
               'choirStateShip.source.authorizedKeys.send = "%s"; choirStateShip.source.authorizedKeys.confirm = "%s"; choirStateShip.source.authorizedKeys.manifest = "%s";' % (K1, K2, K3))
        ss += "services.openssh.enable = true; choirStateShip.source.alertService = \"go-choir-host-alerts\"; systemd.services.go-choir-host-alerts.script = \"true\";"
    if role == "replica":
        ss += ('choirStateShip.replica.root = "/srv/replica"; choirStateShip.replica.pg.uid = 71; choirStateShip.replica.pg.gid = 71;'
               'choirStateShip.replica.sqliteDirs = [ "auth" "mail" ];'
               'choirStateShip.replica.alertService = "go-choir-host-alerts"; systemd.services.go-choir-host-alerts.script = "true";')
    return r'''
let
  flake = builtins.getFlake "git+file://ROOT";
  sys = flake.inputs.nixpkgs.lib.nixosSystem {
    system = "x86_64-linux";
    modules = [ "${flake.outPath}/nix/choir-site.nix" "${flake.outPath}/nix/choir-site-seam.nix" @MOD@ ({ lib, ... }: {
      boot.loader.grub.devices = [ "nodev" ];
      fileSystems."/" = { device = "none"; fsType = "tmpfs"; };
      system.stateVersion = "26.11";
      _module.args = { guestImage = null; guestImageLayered = null; };
      choirSite = { isHome = @HOME@; siteId = @SITEID@; vmctl.exec = "/bin/true"; vmctl.environmentTail = @TAIL@;
        jailerOnly = "none"; snapshotReleaseRetain = false; guestLayeredComputers = [ ]; guestToolProfile = "base"; };
      choirSeam.peerPublicAddress = "192.0.2.9";
      networking.nftables.enable = true; networking.firewall.enable = true;
      @ROLE@
    }) ({ lib, ... }: { @EXTRA@ }) ];
  };
  c = sys.config;
  failed = map (a: a.message) (builtins.filter (a: !a.assertion) c.assertions);
in {
  inherit failed;
  drv = c.system.build.toplevel.drvPath;
  role = c.choirStateShip.role;
  pkg = c.choirStateShip.package.outPath;
  conf = c.choirStateShip.configFile.outPath or (toString c.choirStateShip.configFile);
  confText = c.choirStateShip.configText;
  keys = c.users.users.stateship.openssh.authorizedKeys.keys or [ ];
  hasUser = c.users.users ? stateship;
  user = if c.users.users ? stateship then { sys = c.users.users.stateship.isSystemUser; shell = toString c.users.users.stateship.shell; } else null;
  sudoRules = map (r: { inherit (r) users runAs; commands = map (x: { inherit (x) command options; }) r.commands; })
    (builtins.filter (r: builtins.elem "stateship" (r.users or [ ])) c.security.sudo.extraRules);
  sudoExtra = c.security.sudo.extraConfig;
  svc = builtins.attrNames (lib.filterAttrs (n: _: lib.hasPrefix "stateship-" n) c.systemd.services);
  tim = builtins.attrNames (lib.filterAttrs (n: _: lib.hasPrefix "stateship-" n) c.systemd.timers);
  units = lib.mapAttrs (n: u: { onFailure = u.onFailure; stop = u.serviceConfig.TimeoutStopSec or null; mounts = u.unitConfig.RequiresMountsFor or null; exec = u.serviceConfig.ExecStart; type = u.serviceConfig.Type; timeout = u.serviceConfig.TimeoutStartSec or null; restart = u.serviceConfig.Restart or null; })
    (lib.filterAttrs (n: _: lib.hasPrefix "stateship-" n) c.systemd.services);
  timers = lib.mapAttrs (n: u: u.timerConfig) (lib.filterAttrs (n: _: lib.hasPrefix "stateship-" n) c.systemd.timers);
  ports = c.system.build.choirSeamPeerTcpPorts;
  tmpfiles = builtins.filter (r: lib.hasInfix "/srv/" r) c.systemd.tmpfiles.rules;
  extraPorts = c.choirSeam.extraPeerTcpPorts;
}''' .replace("@MOD@", '"${flake.outPath}/nix/choir-state-ship.nix"' if module else "") \
     .replace("@HOME@", "true" if home else "false").replace("@SITEID@", "null" if home else '"node-a"') \
     .replace("@TAIL@", "[ ]" if home else '[ "VMCTL_PORT=8093" ]').replace("@ROLE@", (('choirStateShip.role = "%s";' % role) + ss) if module else "").replace("@EXTRA@", extra) \
     .replace("{ lib, ... }", "{ lib, ... }").replace("in {\n  inherit failed;", "in {\n  inherit failed;") \
     .replace("let\n  flake", "let\n  lib = (builtins.getFlake \"git+file://ROOT\").inputs.nixpkgs.lib;\n  flake")

fail = []
def check(name, ok, detail=""):
    print(("ok   " if ok else "FAIL ") + name + ("" if ok else ": " + detail))
    if not ok: fail.append(name)

# Node B-like source (home, nftables here so one form is covered by the eval; the iptables form
# reads the same peer port list), and a site replica.
base_home = ev(system(True, "none", module=False).replace("drv = c.system.build.toplevel.drvPath;", "drv = c.system.build.toplevel.drvPath;").split("in {")[0] + 'in { drv = c.system.build.toplevel.drvPath; }')
none_home = ev(system(True, "none").split("in {")[0] + 'in { drv = c.system.build.toplevel.drvPath; }')
check("N1 role none on home: the toplevel derivation is the one without the module", base_home["drv"] == none_home["drv"], str((base_home, none_home)))
base_site = ev(system(False, "none", module=False).split("in {")[0] + 'in { drv = c.system.build.toplevel.drvPath; }')
none_site = ev(system(False, "none").split("in {")[0] + 'in { drv = c.system.build.toplevel.drvPath; }')
check("N1 role none on a site: the toplevel derivation is the one without the module", base_site["drv"] == none_site["drv"], str((base_site, none_site)))

s = ev(system(True, "source"))
check("S0 no assertion fails on a coherent source", s["failed"] == [], str(s["failed"]))
prog, conf = s["pkg"] + "/bin/stateship", s["conf"]
want = ['restrict,from="10.66.0.2",command="/run/wrappers/bin/sudo -n %s -config %s %s" %s' % (prog, conf, sub, k)
        for sub, k in (("send", K1), ("confirm", K2), ("manifest", K3))]
check("S1 exact authorized_keys text", s["keys"] == want, "\n" + "\n".join(s["keys"]) + "\nwant\n" + "\n".join(want))
check("S1 the account is a system account with a shell for the fixed command", s["user"] and s["user"]["sys"] and "bash" in s["user"]["shell"], str(s["user"]))
rules = s["sudoRules"]
cmds = sorted(c["command"] for r in rules for c in r["commands"])
check("S2 exactly three sudo command lines, no wildcard", cmds == sorted("%s -config %s %s" % (prog, conf, x) for x in ("send", "confirm", "manifest")), str(cmds))
check("S2 NOPASSWD and as root", all(c["options"] == ["NOPASSWD"] for r in rules for c in r["commands"]) and all(r["runAs"] == "root" for r in rules), str(rules))
check("S2 SSH_ORIGINAL_COMMAND kept for this account only", 'Defaults:stateship env_keep += "SSH_ORIGINAL_COMMAND"' in s["sudoExtra"] and s["sudoExtra"].count("SSH_ORIGINAL_COMMAND") == 1, s["sudoExtra"])
check("S3 the reaper starts the alert service on failure and needs its mounts", s["units"]["stateship-reap"]["onFailure"] == ["go-choir-host-alerts.service"] and s["units"]["stateship-reap"]["mounts"] == ["/srv/state-snapshots", "/srv/state"], str(s["units"]["stateship-reap"]))
check("S3 only the reaper service and timer", s["svc"] == ["stateship-reap"] and s["tim"] == ["stateship-reap"], str((s["svc"], s["tim"])))
check("S3 the reaper runs the program's reap, oneshot", s["units"]["stateship-reap"]["exec"] == "%s -config %s reap" % (prog, conf) and s["units"]["stateship-reap"]["type"] == "oneshot", str(s["units"]))
check("S3 the reaper timer is 15 minutes after the last end", s["timers"]["stateship-reap"].get("OnUnitInactiveSec") == "15min" and "OnUnitActiveSec" not in s["timers"]["stateship-reap"], str(s["timers"]))
check("S4 the ssh port is a peer tunnel port on a source", s["extraPorts"] == [22] and "22" in s["ports"].split(","), str((s["extraPorts"], s["ports"])))
check("S5 the snapshots directory is root-only", "d /srv/state-snapshots 0700 root root -" in s["tmpfiles"], str(s["tmpfiles"]))
none = ev(system(True, "none"))
check("S4 with role none the tunnel ports are the home's five only", none["extraPorts"] == [] and "22" not in none["ports"].split(","), none["ports"])

r = ev(system(False, "replica"))
check("R0 no assertion fails on a coherent replica", r["failed"] == [], str(r["failed"]))
check("R1 services pull, rehearse, check", sorted(r["svc"]) == ["stateship-check", "stateship-pull", "stateship-rehearse"], str(r["svc"]))
check("R1 pull has no start timeout and does not restart itself", r["units"]["stateship-pull"]["timeout"] == "infinity" and r["units"]["stateship-pull"]["restart"] is None, str(r["units"]["stateship-pull"]))
pt = r["timers"]["stateship-pull"]
check("R1 pull timer: 15 minutes after the last pass ended, no active-time repeat", pt.get("OnUnitInactiveSec") == "15min" and "OnUnitActiveSec" not in pt and "OnCalendar" not in pt, str(pt))
check("R1 rehearsal daily", r["timers"]["stateship-rehearse"].get("OnCalendar") == "*-*-* 04:30:00", str(r["timers"]["stateship-rehearse"]))
check("R1 check every minute", r["timers"]["stateship-check"].get("OnUnitActiveSec") == "1min", str(r["timers"]["stateship-check"]))
check("R1 units run the program's subcommands", all(r["units"]["stateship-" + x]["exec"] == "%s -config %s %s" % (r["pkg"] + "/bin/stateship", r["conf"], x) for x in ("pull", "rehearse", "check")), str(r["units"]))
check("R3 pull, rehearsal and check start the alert service on failure", all(r["units"]["stateship-" + x]["onFailure"] == ["go-choir-host-alerts.service"] for x in ("pull", "rehearse", "check")), str(r["units"]))
check("R3 the pull and the rehearsal need the replica's mount", r["units"]["stateship-pull"]["mounts"] == ["/srv/replica"] and r["units"]["stateship-rehearse"]["mounts"] == ["/srv/replica"], str(r["units"]))
check("R3 the rehearsal has time to clean up on SIGTERM", r["units"]["stateship-rehearse"]["stop"] == "10min", str(r["units"]["stateship-rehearse"]))
check("R2 no account, no sudo rule, no extra tunnel port", not r["hasUser"] and r["sudoRules"] == [] and r["extraPorts"] == [], str((r["hasUser"], r["sudoRules"], r["extraPorts"])))

check("L1 no host configuration link is allowed unless named", json.loads(s["confText"])["allowed_store_links"] == [], s["confText"])
s2 = ev(system(True, "source", extra='choirStateShip.source.hostConfigLinks = [ "postgresql/17/postgresql.conf" ];'))
check("L1 a named host configuration link reaches the program", s2["failed"] == [] and json.loads(s2["confText"])["allowed_store_links"] == ["postgresql/17/postgresql.conf"], str(s2["failed"]))
check("F1 the freeze file is configured", json.loads(s["confText"])["freeze_file"] == "/var/lib/go-choir/stateship.freeze" and json.loads(r["confText"])["freeze_file"] == "/var/lib/go-choir/stateship.freeze", "")
check("P1 the replica dials its own option, the source's own port is not in its file", json.loads(r["confText"])["ssh_port"] == 22 and "ssh_port" not in json.loads(s["confText"]), "")
r2 = ev(system(False, "replica", extra='choirStateShip.replica.peerSshPort = 2200; services.openssh.ports = [ 2022 ];'))
check("P1 the replica's dialled port is replica.peerSshPort, not its own sshd's", json.loads(r2["confText"])["ssh_port"] == 2200, r2["confText"])
# C1: the program refuses unknown keys
tags = set(re.findall(r'json:"([a-z_]+)"', open("internal/stateship/config.go").read()))
for name, text in (("source", s["confText"]), ("replica", r["confText"])):
    keys = set(json.loads(text))
    check("C1 %s configuration keys are all read by the program" % name, keys <= tags, str(keys - tags))

# A1: refusals
def refused_expr(extra, role="source", home=True):
    return system(home, role, extra=extra).split("in {")[0] + "in { failed = failed; }"
cases = [
    ("two equal keys", 'choirStateShip.source.authorizedKeys.confirm = lib.mkForce "%s";' % K1, "source", True, "must differ"),
    ("a key with an option in front", 'choirStateShip.source.authorizedKeys.send = lib.mkForce "command=\\"x\\" %s";' % K1, "source", True, "ed25519"),
    ("a key with a quote in its comment", 'choirStateShip.source.authorizedKeys.send = lib.mkForce "%s a\\"b";' % K1, "source", True, "ed25519"),
    ("an rsa key", 'choirStateShip.source.authorizedKeys.send = lib.mkForce "ssh-rsa AAAAB3NzaC1yc2E";', "source", True, "ed25519"),
    ("snapshots inside state", 'choirStateShip.source.snapshotsPath = lib.mkForce "/srv/state/snaps";', "source", True, "outside the state"),
    ("state inside snapshots", 'choirStateShip.source.snapshotsPath = lib.mkForce "/srv";', "source", True, "outside the state"),
    ("a host config link with a parent reference", 'choirStateShip.source.hostConfigLinks = [ "../etc/postgresql.conf" ];', "source", True, "hostConfigLinks"),
    ("an absolute host config link", 'choirStateShip.source.hostConfigLinks = [ "/etc/postgresql.conf" ];', "source", True, "hostConfigLinks"),
    ("a relative state path", 'choirStateShip.statePath = lib.mkForce "state";', "source", True, "absolute"),
    ("no key directory", 'choirStateShip.keyDirs = lib.mkForce { };', "source", True, "key directory"),
    ("stall limit above the no-progress alert", 'choirStateShip.replica.stallMinutes = 40;', "replica", False, "stall detector"),
    ("a stale limit inside the pass interval", 'choirStateShip.replica.staleMinutes = 10;', "replica", False, "15-minute"),
    ("no alert service", 'choirStateShip.replica.alertService = lib.mkForce null;', "replica", False, "alertService"),
    ("an alert service that does not exist", 'choirStateShip.replica.alertService = lib.mkForce "nonexistent-sweep";', "replica", False, "alertService"),
    ("no source alert service", 'choirStateShip.source.alertService = lib.mkForce null;', "source", True, "alertService"),
    ("sshd with PAM off", 'services.openssh.settings.UsePAM = lib.mkForce false;', "source", True, "UsePAM"),
    ("a source account that is root", 'choirStateShip.source.account = lib.mkForce "root";', "source", True, "root"),
    ("a database uid of 0", 'choirStateShip.replica.pg.uid = lib.mkForce 0;', "replica", False, "pg.uid"),
    ("no sqlite directories", 'choirStateShip.replica.sqliteDirs = lib.mkForce [ ];', "replica", False, "sqliteDirs"),
    ("an ssh port sshd does not listen on", 'choirStateShip.sshPort = lib.mkForce 2222;', "source", True, "sshPort"),
    ("equal key files", 'choirStateShip.replica.confirmKeyFile = lib.mkForce "/var/lib/go-choir/secrets/stateship/send";', "replica", False, "differ"),
]
# all the refusal cases in ONE evaluation: one process, one flake load
batch = "{ " + " ".join("c%d = (%s);" % (i, refused_expr(c[1], c[2], c[3])) for i, c in enumerate(cases)) + " }"
results = ev(batch)
for i, (name, extra, role, home, needle) in enumerate(cases):
    msgs = results["c%d" % i]["failed"]
    check("A1 refused: " + name, any(needle in m for m in msgs), str(msgs))

print("\n%d failed" % len(fail) if fail else "\nall ok")
sys.exit(1 if fail else 0)
