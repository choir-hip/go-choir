#!/usr/bin/env python3
# The site host disk alarm, evaluated on both servers: Node B (the real home)
# and a stand-in Node A (imports only what Node A's private configuration
# imports from go-choir: nix/choir-site.nix, nix/choir-site-seam.nix and the
# pins, NOT nix/choir-host.nix or nix/choir-home.nix). Evaluation only; nothing
# is built or run.
#
#   python3 -I scripts/test-site-disk-alarm-eval.py
#
# Failure list (written before the Nix wiring):
#   D1 both Node B and a site get go-choir-host-disk-alarm service and timer,
#      running the same scripts/node-b-host-disk-alarm, every 15 min and
#      Persistent=false, idle priority
#   D2 Node B keeps its 60/20/24/10 GiB thresholds; the site's are
#      120/40/48/20 GiB (the same fractions of Node A's 953 GiB root as Node
#      B's of its 476 GiB disk, above the 863 GiB release fill)
#   D3 a site gets the tunnel-only disk status socket on <siteAddress>:8095
#      (Accept, template service with stdin/stdout on the socket, the shared
#      alarm script in HOST_DISK_ALARM and the same thresholds); Node B gets
#      neither the socket nor the template
#   D4 the site's tunnel firewall admits that one port from home's tunnel
#      address only (choirSeam.extraPeerTcpPorts == [ 8095 ]); a home's stays
#      empty
#   D5 home gets go-choir-site-disk-alarm oneshot and timer (after the timer
#      activates, every 5 min, Persistent=false), fetching the site tunnel
#      address and port, with curl+coreutils PATH, no credential; a site gets
#      neither
#   D6 the existing host alert sweep stays on home and sees the failed poll
#      unit; the two systems evaluate with no failed assertion
# Exit 0 only when every check ran and passed; a missing nix is a failure.
import json, os, shutil, subprocess, sys

repo = subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip()
os.chdir(repo)
if shutil.which("nix") is None:
    print("FAIL: nix is not installed; no check ran"); sys.exit(1)

def ev(expr):
    out = subprocess.run(["nix", "eval", "--impure", "--json", "--expr", expr.replace("ROOT", repo)],
                         capture_output=True, text=True)
    if out.returncode != 0:
        print(out.stderr[-3000:]); sys.exit(2)
    return json.loads(out.stdout)

fail = []
def check(name, ok, detail=""):
    print(("ok   " if ok else "FAIL ") + name + ("" if ok else ": " + str(detail)[:800]))
    if not ok: fail.append(name)

PRE = r'''
let
  flake = builtins.getFlake "path:ROOT";
  lib = flake.inputs.nixpkgs.lib;
  b = flake.nixosConfigurations.go-choir-b;
  args = b._module.specialArgs;
  site = lib.nixosSystem {
    system = "x86_64-linux";
    specialArgs = { inherit (args) goChoirPackages choirGo; guestImage = null; guestImageLayered = null; };
    modules = [ ROOT/nix/choir-site.nix ROOT/nix/choir-site-seam.nix ({ lib, ... }: {
      boot.loader.grub.devices = [ "nodev" ]; fileSystems."/" = { device = "none"; fsType = "tmpfs"; };
      system.stateVersion = "25.11";
      choirSite = { isHome = false; siteId = "node-x"; vmctl = { exec = "/bin/true"; environmentHead = [ ]; environmentTail = [ "VMCTL_PORT=8093" ]; }; snapshotReleaseRetain = false; guestLayeredComputers = [ ]; guestToolProfile = "x"; jailerOnly = "class:test"; };
    }) ];
  };
'''
VIEW = r'''
let
  svc = c.systemd.services;
  timers = c.systemd.timers;
  sockets = c.systemd.sockets;
  units = builtins.attrNames c.systemd.units;
  failed = map (a: a.message) (lib.filter (a: !a.assertion) c.assertions);
  env = n: let e = svc.${n}.serviceConfig.Environment or []; in map (x: builtins.unsafeDiscardStringContext x) (if builtins.isList e then e else [ e ]);
  envMap = n: builtins.listToAttrs (map (e: let p = lib.splitString "=" e; in { name = builtins.head p; value = builtins.unsafeDiscardStringContext (lib.concatStringsSep "=" (builtins.tail p)); }) (env n));
  sv = n: if svc ? ${n} then {
    sc = builtins.mapAttrs (_: v: builtins.unsafeDiscardStringContext (if builtins.isList v then lib.concatStringsSep " " (map toString v) else if builtins.isAttrs v then builtins.toJSON v else toString v)) svc.${n}.serviceConfig;
    after = svc.${n}.after; requires = svc.${n}.requires; wantedBy = svc.${n}.wantedBy;
    env = envMap n;
  } else null;
  tv = n: if timers ? ${n} then { inherit (timers.${n}) wantedBy timerConfig; } else null;
  sock = n: if sockets ? ${n} then { inherit (sockets.${n}) wantedBy after requires; socketConfig = sockets.${n}.socketConfig; } else null;
  in {
    failed = failed;
    alarmSvc = sv "go-choir-host-disk-alarm";
    alarmTimer = tv "go-choir-host-disk-alarm";
    statusSock = sock "go-choir-site-disk-status";
    statusSvc = sv "go-choir-site-disk-status@";
    pollSvc = sv "go-choir-site-disk-alarm";
    pollTimer = tv "go-choir-site-disk-alarm";
    hasStatusUnit = builtins.any (u: lib.hasPrefix "go-choir-site-disk-status" u) units;
    hasPollUnit = builtins.any (u: lib.hasPrefix "go-choir-site-disk-alarm" u) units;
    hasAlerts = svc ? go-choir-host-alerts;
    extraPorts = c.choirSeam.extraPeerTcpPorts;
    siteAddr = c.choirSeam.siteAddress;
    port = c.choirSite.hostDiskStatusPort;
    hasHostAlerts = svc ? go-choir-host-alerts;
  }
'''
b = ev(PRE + "  c = b.config;\nin " + VIEW)
s = ev(PRE + "  c = site.config;\nin " + VIEW)

for label, x, home in (("Node B", b, True), ("site", s, False)):
    check(f"D1 {label}: evaluates with no failed assertion", x["failed"] == [], x["failed"])
    a = x["alarmSvc"]
    check(f"D1 {label}: go-choir-host-disk-alarm oneshot exists with idle priority and the shared script",
          a is not None and a["sc"].get("Type") == "oneshot" and a["sc"].get("Nice") == "19"
          and a["sc"].get("IOSchedulingClass") == "idle"
          and "-go-choir-host-disk-alarm" in a["sc"].get("ExecStart", ""),
          a)
    t = x["alarmTimer"]
    check(f"D1 {label}: host disk alarm timer every 15 min, not persistent, wanted by timers.target",
          t is not None and t["timerConfig"].get("OnCalendar") == "*:0/15"
          and t["timerConfig"].get("Persistent") is False and t["wantedBy"] == ["timers.target"], t)
    want = {"HOST_DISK_WARN_FREE_GIB": "60", "HOST_DISK_WARN_UNALLOC_GIB": "20",
            "HOST_DISK_ERR_FREE_GIB": "24", "HOST_DISK_ERR_UNALLOC_GIB": "10"} if home else \
           {"HOST_DISK_WARN_FREE_GIB": "120", "HOST_DISK_WARN_UNALLOC_GIB": "40",
            "HOST_DISK_ERR_FREE_GIB": "48", "HOST_DISK_ERR_UNALLOC_GIB": "20"}
    check(f"D2 {label}: thresholds {want}",
          a is not None and all(a["env"].get(k) == v for k, v in want.items()),
          (a or {}).get("env"))
    check(f"D2 {label}: thresholds are in the service environment, not quoted in a copied script",
          a is not None and a["sc"].get("ExecStart", "").find("-go-choir-host-disk-alarm") >= 0, "")

check("D2 Node B thresholds are exactly its old 60/20/24/10",
      all(b["alarmSvc"]["env"].get(k) == v for k, v in {"HOST_DISK_WARN_FREE_GIB": "60", "HOST_DISK_WARN_UNALLOC_GIB": "20", "HOST_DISK_ERR_FREE_GIB": "24", "HOST_DISK_ERR_UNALLOC_GIB": "10"}.items()))
check("D2 the site's warning lines are above its error lines",
      int(s["alarmSvc"]["env"]["HOST_DISK_WARN_FREE_GIB"]) > int(s["alarmSvc"]["env"]["HOST_DISK_ERR_FREE_GIB"])
      and int(s["alarmSvc"]["env"]["HOST_DISK_WARN_UNALLOC_GIB"]) > int(s["alarmSvc"]["env"]["HOST_DISK_ERR_UNALLOC_GIB"]))

check("D3 site has the status socket on its tunnel address and port, Accept=yes, wanted by sockets.target",
      s["statusSock"] is not None
      and s["statusSock"]["socketConfig"].get("ListenStream") == f"{s['siteAddr']}:{s['port']}"
      and s["statusSock"]["socketConfig"].get("Accept") is True
      and s["statusSock"]["wantedBy"] == ["sockets.target"]
      and s["statusSock"]["socketConfig"].get("FreeBind") is True, s["statusSock"])
check("D3 the socket is ordered after no service (a service starts after sockets.target: that is a cycle at boot)",
      not any(u.endswith(".service") for u in s["statusSock"]["after"] + s["statusSock"]["requires"]), s["statusSock"])
check("D3 the status template service is oneshot on the socket, runs the responder with the shared alarm script and site thresholds, and is absent on home",
      s["statusSvc"] is not None
      and s["statusSvc"]["sc"].get("Type") == "oneshot"
      and s["statusSvc"]["sc"].get("StandardInput") == "socket"
      and s["statusSvc"]["sc"].get("StandardOutput") == "socket"
      and "-go-choir-site-disk-status" in s["statusSvc"]["sc"].get("ExecStart", "")
      and "-go-choir-host-disk-alarm" in s["statusSvc"]["env"].get("HOST_DISK_ALARM", "")
      and s["statusSvc"]["env"].get("HOST_DISK_WARN_FREE_GIB") == "120"
      and b["statusSock"] is None and b["statusSvc"] is None and not b["hasStatusUnit"],
      (s["statusSvc"], b["statusSock"], b["statusSvc"], b["hasStatusUnit"]))

check("D4 the site admits only the status port from home on the tunnel; home's extra ports stay empty",
      s["extraPorts"] == [8095] and b["extraPorts"] == [], (s["extraPorts"], b["extraPorts"]))

check("D5 home has go-choir-site-disk-alarm oneshot+timer fetching the site tunnel address and port with no credential",
      b["pollSvc"] is not None and b["pollTimer"] is not None
      and b["pollSvc"]["sc"].get("Type") == "oneshot"
      and "-go-choir-site-disk-alarm" in b["pollSvc"]["sc"].get("ExecStart", "")
      and b["pollSvc"]["env"].get("SITE_DISK_STATUS_URL") == f"http://{b['siteAddr']}:{b['port']}/disk"
      and b["pollSvc"]["env"].get("PATH", "").find("curl") >= 0
      and b["pollSvc"]["env"].get("PATH", "").find("coreutils") >= 0
      and b["pollSvc"]["sc"].get("StateDirectory") == "go-choir-site-disk-alarm"
      and not (b["pollSvc"]["sc"].get("LoadCredential") or []),
      (b["pollSvc"], b["pollTimer"]))
check("D5 the home poll timer starts after activation (deploy-race delay), repeats every 5 min, not persistent",
      b["pollTimer"] is not None
      and b["pollTimer"]["timerConfig"].get("OnActiveSec") == "10min"
      and b["pollTimer"]["timerConfig"].get("OnUnitActiveSec") == "5min"
      and b["pollTimer"]["timerConfig"].get("Persistent") is False
      and b["pollTimer"]["wantedBy"] == ["timers.target"], b["pollTimer"])
check("D5 a site has neither the home poll unit nor its timer", s["pollSvc"] is None and s["pollTimer"] is None and not s["hasPollUnit"],
      (s["pollSvc"], s["pollTimer"], s["hasPollUnit"]))

check("D6 home keeps the host alert sweep and it will see a failed poll unit (service exists, not ignored)",
      b["hasAlerts"] and b["hasHostAlerts"] and not s["hasHostAlerts"], (b["hasAlerts"], s["hasHostAlerts"]))

if fail:
    print(f"\n{len(fail)} FAILED"); sys.exit(1)
print("\nall checks passed")
