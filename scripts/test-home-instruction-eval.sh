#!/usr/bin/env python3
# What lets home move a computer to a site, and what must stay as it was, on the
# evaluated systems. Evaluation only; nothing is built or started.
#
#   scripts/test-home-instruction-eval.sh
#
# Node B (go-choir-b), with no site configured anywhere:
#   H1 vmctl is the home (VMCTL_ROLE=home) and its environment names no site
#      endpoint and no key path: endpoints are rows of `sites`, the key is a credential
#   H2 vmctl's credentials are the three it had plus choir-instruction-key, and the
#      host secrets directory is still hidden from it
#   H3 a unit generates the key at activation (root, never in the store)
#   H5 the proxy gets the forwarding key (choir-site-forward-key) as a credential and
#      NOT the instruction key; its environment names no site endpoint, learns the
#      same tunnel network as vmctl, and the secrets directory stays hidden from it
#   H6 a unit generates the forwarding key at activation, in its own file, apart from
#      the instruction key (root, never in the store)
#   H4 the seam units are inert until the operator enrols a peer: the peer unit is the
#      rules script's peer-up, no unit is gated on a file that could fail it
# A site (choir-site.nix and the seam, built here by hand), vmctlOverTunnel on and off:
#   S1 off: vmctl's environment has no SERVER_HOST (it binds loopback)
#   S2 on: SERVER_HOST is the site's tunnel address, and vmctl requires and follows the
#      tunnel interface
#   S3 on, nftables: the host firewall's input rules and the module's own table both
#      admit home's tunnel address to the site's tunnel address at vmctl's port only
import json, os, shutil, subprocess, sys

repo = subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip()
os.chdir(repo)
if shutil.which("nix") is None:
    print("skip: nix is not installed"); sys.exit(0)

def ev(expr, raw=False):
    out = subprocess.run(["nix", "eval", "--impure", "--raw" if raw else "--json", "--expr", expr.replace("ROOT", repo)],
                         capture_output=True, text=True)
    if out.returncode != 0:
        print(out.stderr[-3000:]); sys.exit(2)
    return out.stdout if raw else json.loads(out.stdout)

B = r'''
let c = (builtins.getFlake "path:ROOT").nixosConfigurations.go-choir-b.config; v = c.systemd.services.go-choir-vmctl; in {
  env = v.serviceConfig.Environment; cred = v.serviceConfig.LoadCredential; hidden = v.serviceConfig.InaccessiblePaths;
  tun = v.environment.VMCTL_TUNNEL_NET or null; homeip = v.environment.CHOIR_RELAY_INGRESS_IP or null;
  act = c.system.activationScripts.go-choir-instruction-key;
  pcred = c.systemd.services.go-choir-proxy.serviceConfig.LoadCredential; penv = c.systemd.services.go-choir-proxy.serviceConfig.Environment;
  phidden = c.systemd.services.go-choir-proxy.serviceConfig.InaccessiblePaths;
  ptun = c.systemd.services.go-choir-proxy.environment.VMCTL_TUNNEL_NET or null;
  pact = c.system.activationScripts.go-choir-forward-key;
  peerStart = c.systemd.services.go-choir-tunnel-peer.serviceConfig.ExecStart;
  gated = builtins.filter (n: (c.systemd.services.${n}.unitConfig or {}) ? ConditionPathExists || (c.systemd.services.${n}.unitConfig or {}) ? AssertPathExists)
    [ "go-choir-tunnel-peer" "go-choir-tunnel-fence" "go-choir-tunnel-key" "go-choir-home-ingress" "wireguard-wg-choir" ];
}'''
def site(on):
    return r'''
let
  flake = builtins.getFlake "path:ROOT";
  sys = flake.inputs.nixpkgs.lib.nixosSystem {
    system = "x86_64-linux";
    modules = [ ROOT/nix/choir-site.nix ROOT/nix/choir-site-seam.nix ({ ... }: {
      boot.loader.grub.devices = [ "nodev" ];
      fileSystems."/" = { device = "none"; fsType = "tmpfs"; };
      system.stateVersion = "26.11";
      choirSite = { isHome = false; siteId = "node-a"; vmctl.exec = "/bin/true"; vmctl.environmentTail = @TAIL@; };
      choirSeam.vmctlOverTunnel = @ON@; choirSeam.vmctlPort = @PORT@; choirSeam.peerPublicAddress = "192.0.2.9";
      networking.nftables.enable = true; networking.firewall.enable = true;
    }) ];
  };
  v = sys.config.systemd.services.go-choir-vmctl;
in {
  host = v.environment.SERVER_HOST or null; port = v.environment.VMCTL_PORT or null; after = v.after; requires = v.requires;
  input = sys.config.networking.firewall.extraInputRules; table = sys.config.networking.nftables.tables.choir-tunnel.content;
}'''.replace("@ON@", "true" if on else "false").replace("@TAIL@", "[ ]" if on else '[ "VMCTL_PORT=8093" ]').replace("@PORT@", "8093" if on else "null")

fail = []
def check(name, ok, detail=""):
    print(("ok   " if ok else "FAIL ") + name + ("" if ok else ": " + detail))
    if not ok: fail.append(name)

b = ev(B)
env = b["env"]
check("H1 VMCTL_ROLE=home", "VMCTL_ROLE=home" in env)
check("H1 no site endpoints or key path in vmctl's environment",
      not any(e.startswith(("VMCTL_SITE_ENDPOINTS", "VMCTL_INSTRUCTION_KEY_FILE")) for e in env), str([e for e in env if "SITE" in e or "INSTRUCTION" in e]))
names = sorted(c.split(":")[0] for c in b["cred"])
check("H2 vmctl's credentials", names == ["choir-instruction-key", "choir-internal-token", "choir-issuer-token", "choir-pg-password"], str(names))
check("H2 the secrets directory stays hidden from vmctl", "-/var/lib/go-choir/secrets" in b["hidden"], str(b["hidden"]))
check("H1 vmctl is told the tunnel network (the only network a site endpoint may be in)", b["tun"] == "10.66.0.1/30", str(b["tun"]))
check("H1 vmctl's unit gets exactly what TunnelFromEnv reads: the net and home's address", b["tun"] == "10.66.0.1/30" and b["homeip"] == "10.66.0.1", str((b["tun"], b["homeip"])))
check("H3 the key is generated at activation, root-only, from the host's openssl", "genpkey -algorithm ed25519" in b["act"] and "umask 077" in b["act"] and "home-instruction-key" in b["act"])
pnames = sorted(c.split(":")[0] for c in b["pcred"])
check("H5 the proxy holds the forwarding key and not the instruction key", "choir-site-forward-key" in pnames and "choir-instruction-key" not in pnames, str(pnames))
check("H5 the proxy's environment names no site endpoint", not any(e.startswith("PROXY_SITE_ENDPOINTS") for e in b["penv"]), str([e for e in b["penv"] if "SITE" in e]))
check("H5 the proxy learns the tunnel network vmctl learns", b["ptun"] == b["tun"] == "10.66.0.1/30", str((b["ptun"], b["tun"])))
check("H5 the secrets directory stays hidden from the proxy", "-/var/lib/go-choir/secrets" in b["phidden"], str(b["phidden"]))
check("H6 the forwarding key is generated at activation in its own file", "genpkey -algorithm ed25519" in b["pact"] and "umask 077" in b["pact"] and "home-forward-key" in b["pact"] and "home-instruction-key" not in b["pact"])
check("H4 the peer unit is peer-up and nothing is gated on a file", b["peerStart"].endswith("peer-up") and b["gated"] == [], str(b["gated"]))

off = ev(site(False)); on = ev(site(True))
check("S1 off: vmctl binds loopback (no SERVER_HOST)", off["host"] is None, str(off["host"]))
check("S1 off: no vmctl rule in the host firewall or the module's table", "10.66.0.2" not in off["input"] and "tcp dport 8093" not in off["table"])
check("S2 on: VMCTL_PORT is the option's, set by the module", on["port"] == "8093", str(on["port"]))
check("S2 on: SERVER_HOST is the site's tunnel address", on["host"] == "10.66.0.2", str(on["host"]))
check("S2 on: vmctl requires and follows the interface", "wireguard-wg-choir.service" in on["after"] and "wireguard-wg-choir.service" in on["requires"])
rule = "ip saddr 10.66.0.1 ip daddr 10.66.0.2 tcp dport 8093 accept"
check("S3 on: both nft places admit home to vmctl's port", rule in on["input"] and rule in on["table"])
drop = 'iifname != { "wg-choir", "lo" } ip daddr 10.66.0.2 tcp dport 8093 drop'
check("S3 on: every other interface is dropped at the vmctl address, ahead of the host firewall", drop in on["table"] and on["table"].index(drop) < on["table"].index('iifname "wg-choir" ct state'), on["table"])
check("S3 on: nothing else from the tunnel but replies", len([l for l in on["table"].splitlines() if 'iifname "wg-choir"' in l and l.rstrip().endswith("accept")]) == 2, on["table"])
if fail:
    print("FAILED: " + ", ".join(fail)); sys.exit(1)
print("home instruction eval: all checks pass")
