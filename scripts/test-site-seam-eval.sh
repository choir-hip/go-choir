#!/usr/bin/env python3
# Station N2: what the home seam (nix/choir-site-seam.nix) changes in Node B's
# evaluated system, and what it must not. Evaluation only; nothing is built.
#
#   scripts/test-site-seam-eval.sh [BASE_REF]      (default origin/main)
#
# BASE_REF is the commit before the seam; Node B is evaluated there and in
# this worktree (tracked and untracked files). Asserted, for the guests' sake:
#   A1 the NixOS firewall is unchanged: TCP 22, 80, 443; no UDP; no per-interface
#      rule; no extra commands
#   A2 every service that existed before has the same unit definition, apart from
#      its ExecStart (a new binary changes that store path on any Go change)
#   A3 the only new services are the tunnel key generator, the tunnel rules unit,
#      its reload helper and the ingress; there is no relay on Node B
#   A4 the interface has no peer in the configuration, and its key is a file
#      under the hidden secrets directory
#   A5 the sysctls, kernel parameters and NAT are unchanged
#   A6 the ingress binds the tunnel address only, and may reach only loopback
#      and the tunnel
import json, os, subprocess, sys, tempfile, shutil

repo = subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip()
os.chdir(repo)
base = sys.argv[1] if len(sys.argv) > 1 else "origin/main"
if shutil.which("nix") is None:
    print("skip: nix is not installed"); sys.exit(0)

tmp = tempfile.mkdtemp(prefix="seam-eval.")
def sh(*a, **k): return subprocess.check_output(a, text=True, **k)

# base tree
os.makedirs(f"{tmp}/base")
tar = subprocess.Popen(["git", "archive", base], stdout=subprocess.PIPE)
subprocess.check_call(["tar", "-x", "-C", f"{tmp}/base"], stdin=tar.stdout); tar.wait()
# head tree
os.makedirs(f"{tmp}/head")
files = [f for f in subprocess.check_output(["git", "ls-files", "-z", "-co", "--exclude-standard"]).split(b"\0") if f and not f.startswith(b"mobile/")]
p = subprocess.Popen(["rsync", "-a", "--from0", "--files-from=-", "./", f"{tmp}/head/"], stdin=subprocess.PIPE)
p.communicate(b"\0".join(files) + b"\0"); assert p.returncode == 0

COMMON = r'''
let
  c = (builtins.getFlake "path:ROOT").nixosConfigurations.go-choir-b.config;
  svc = c.systemd.services;
  strip = s: builtins.removeAttrs s [ "ExecStart" ];
  plain = n: let s = svc.${n}; in {
    serviceConfig = strip s.serviceConfig; after = s.after; requires = s.requires; wants = s.wants;
    wantedBy = s.wantedBy; partOf = s.partOf; before = s.before; environment = s.environment;
    path = map toString s.path; restartIfChanged = s.restartIfChanged;
  };
in {
  firewall = {
    tcp = c.networking.firewall.allowedTCPPorts; udp = c.networking.firewall.allowedUDPPorts;
    tcpRanges = c.networking.firewall.allowedTCPPortRanges; udpRanges = c.networking.firewall.allowedUDPPortRanges;
    interfaces = c.networking.firewall.interfaces; trusted = c.networking.firewall.trustedInterfaces;
    extra = c.networking.firewall.extraCommands; extraStop = c.networking.firewall.extraStopCommands;
  };
  sysctl = c.boot.kernel.sysctl; kernelParams = c.boot.kernelParams; nat = c.networking.nat;
  services = builtins.listToAttrs (map (n: { name = n; value = plain n; }) (builtins.attrNames svc));
}'''
HEAD = r'''
let c = (builtins.getFlake "path:ROOT").nixosConfigurations.go-choir-b.config; svc = c.systemd.services; in {
  wg = builtins.mapAttrs (n: v: { inherit (v) ips listenPort privateKeyFile peers; }) c.networking.wireguard.interfaces;
  ingressExec = svc.go-choir-home-ingress.serviceConfig.ExecStart;
  ingressConfig = builtins.removeAttrs svc.go-choir-home-ingress.serviceConfig [ "ExecStart" ];
  hasRelay = svc ? go-choir-home-relay;
  wgUnit = { inherit (svc."wireguard-wg-choir") after requires partOf; };
  fenceUnit = { before = svc.go-choir-tunnel-fence.before; stop = svc.go-choir-tunnel-fence.serviceConfig.ExecStop; };
  peerUnit = { inherit (svc.go-choir-tunnel-peer) after requires partOf; stop = svc.go-choir-tunnel-peer.serviceConfig.ExecStop; };
}'''
def ev(expr, root):
    out = subprocess.run(["nix", "eval", "--impure", "--json", "--expr", expr.replace("ROOT", root)],
                         capture_output=True, text=True)
    if out.returncode != 0:
        print(out.stderr[-3000:]); sys.exit(2)
    return json.loads(out.stdout)

b = ev(COMMON, f"{tmp}/base"); h = ev(COMMON, f"{tmp}/head"); x = ev(HEAD, f"{tmp}/head")
fail = []
def check(name, ok, detail=""):
    print(("ok   " if ok else "FAIL ") + name + ("" if ok else ": " + detail))
    if not ok: fail.append(name)

check("A1 firewall unchanged", b["firewall"] == h["firewall"], f"{b['firewall']} -> {h['firewall']}")
check("A1 TCP 22 80 443 only, no UDP", sorted(h["firewall"]["tcp"]) == [22, 80, 443] and h["firewall"]["udp"] == [], str(h["firewall"]))
new = sorted(set(h["services"]) - set(b["services"]))
gone = sorted(set(b["services"]) - set(h["services"]))
want = sorted(["go-choir-home-ingress", "go-choir-tunnel-key", "go-choir-tunnel-fence", "go-choir-tunnel-peer", "go-choir-tunnel-peer-reload", "wireguard-wg-choir"])
check("A3 only the seam's services are new", new == want and not gone, f"new={new} gone={gone}")
check("A3 no relay on Node B", x["hasRelay"] is False)
changed = [n for n in b["services"] if n in h["services"] and b["services"][n] != h["services"][n]]
check(f"A2 {len(b['services'])} existing services' definitions unchanged", bool(b["services"]) and not changed, str(changed))
for k in ("sysctl", "kernelParams", "nat"):
    check(f"A5 {k} unchanged", b[k] == h[k])
wg = x["wg"]
check("A4 one interface, no peer, key under the hidden secrets directory",
      list(wg) == ["wg-choir"] and wg["wg-choir"]["peers"] == [] and wg["wg-choir"]["privateKeyFile"] == "/var/lib/go-choir/secrets/tunnel/private-key", str(wg))
check("A6 ingress binds the tunnel address only, pinned to the tunnel subnet", x["ingressExec"].endswith("siterelay ingress -bind 10.66.0.1 -subnet 10.66.0.1/30"), x["ingressExec"])
ic = x["ingressConfig"]
check("A6 ingress may reach loopback and the tunnel only",
      ic["IPAddressDeny"] == "any" and sorted(ic["IPAddressAllow"]) == ["10.66.0.1/30", "127.0.0.0/8"], str({k: ic.get(k) for k in ("IPAddressDeny", "IPAddressAllow")}))
check("A7 the interface requires and follows the fence, and the fence starts before it",
      "go-choir-tunnel-fence.service" in x["wgUnit"]["requires"] and "go-choir-tunnel-fence.service" in x["wgUnit"]["after"]
      and "wireguard-wg-choir.service" in x["fenceUnit"]["before"], str(x))
check("A7 a stopped fence closes (fence-closed), a stopped peer unit removes the peer, and the peer follows the interface",
      x["fenceUnit"]["stop"].endswith("fence-closed") and x["peerUnit"]["stop"].endswith("peer-down")
      and "wireguard-wg-choir.service" in x["peerUnit"]["partOf"] and "wireguard-wg-choir.service" in x["peerUnit"]["requires"], str(x))
shutil.rmtree(tmp, ignore_errors=True)
if fail:
    print("FAILED: " + ", ".join(fail)); sys.exit(1)
print("site seam eval: all checks pass")
