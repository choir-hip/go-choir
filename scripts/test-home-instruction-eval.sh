#!/usr/bin/env python3
# FAILURE LIST of the second half (written for the change that lets the tunnel
# carry home on either firewall, and a database to a peer; each fails on the
# commit before it, where a home on nftables is refused by an assertion and
# choirSeam.databasePeer does not exist):
#   F1 home on nftables evaluates; its host-firewall input rules and its own
#      table admit the site's tunnel address to home's ingress ports (the
#      five + 10000) and nothing more, the table drops those ports from every
#      other interface but loopback ahead of everything, and drops a guest's
#      packet to the tunnel network in a prerouting chain
#   F2 a site on iptables evaluates; it carries no database port, no nft table
#      and no extra firewall command
#   F3 role "none" adds nothing on any of the four forms: no 5432 anywhere, the
#      listen address stays 127.0.0.1, pg_hba unchanged, no replication settings,
#      the roles unit without the recovery guard
#   F4 role "primary" on nftables: PostgreSQL listens on 127.0.0.1 and the tunnel
#      address; one pg_hba line, for the replication pseudo-database and the role
#      "replicator" from the peer's address /32 with scram-sha-256, and no other
#      line that names the peer; the firewall rule names the interface AND the
#      source AND the destination AND 5432, in the host's input rules and in the
#      table; every other interface is dropped at 5432; the roles unit makes the
#      replication role from the password file and guards on recovery
#   F5 role "primary" on iptables: the same listen address and pg_hba line; the
#      rules unit is told 5432 among the ports the peer may reach; a unit of
#      its own, ordered before the database and the interface, drops 5432 to
#      the tunnel address from every interface but loopback and the tunnel
#      (the host firewall's own commands are not touched)
#   F6 role "standby" on either firewall: no listen address, no hba line, no
#      5432 in any rule, no replication role; the replication settings and the
#      recovery guard are there
#   F7 a primary without a password file, or a role set without PostgreSQL, is
#      refused by an assertion (the second really evaluated)
#   F8 a primary has a check unit and timer that fail loudly when nothing listens
#      on the tunnel address at 5432; listen_addresses holds no IPv6 address
#   F9 the recovery guard runs the query as a statement of its own, fails the
#      unit on an error, exits 0 only on t, continues only on f
#   F10 home with role standby, or a site with role primary, is refused
#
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
check("S1 off: no vmctl rule in the host firewall or the module's table", "8093" not in off["input"] + off["table"])
# Every site also answers home's disk status read at one port (choirSite.hostDiskStatusPort).
diskrule = 'iifname "wg-choir" ip saddr 10.66.0.1 ip daddr 10.66.0.2 tcp dport { 8095 } accept'
diskdrop = 'iifname != { "wg-choir", "lo" } ip daddr 10.66.0.2 tcp dport { 8095 } drop'
check("S2 on: VMCTL_PORT is the option's, set by the module", on["port"] == "8093", str(on["port"]))
check("S2 on: SERVER_HOST is the site's tunnel address", on["host"] == "10.66.0.2", str(on["host"]))
check("S2 on: vmctl requires and follows the interface", "wireguard-wg-choir.service" in on["after"] and "wireguard-wg-choir.service" in on["requires"])
rule = "ip saddr 10.66.0.1 ip daddr 10.66.0.2 tcp dport 8093 accept"
check("S3 on: both nft places admit home to vmctl's port", rule in on["input"] and rule in on["table"])
drop = 'iifname != { "wg-choir", "lo" } ip daddr 10.66.0.2 tcp dport 8093 drop'
check("S3 on: every other interface is dropped at the vmctl address, ahead of the host firewall", drop in on["table"] and on["table"].index(drop) < on["table"].index('iifname "wg-choir" ct state'), on["table"])
check("S3 on: the disk status port is admitted from home and dropped from every other interface first",
      diskrule in on["input"] and diskrule in on["table"] and on["table"].index(diskdrop) < on["table"].index('iifname "wg-choir" ct state'), on["table"])
check("S3 on: nothing else from the tunnel but replies and the disk status port", len([l for l in on["table"].splitlines() if 'iifname "wg-choir"' in l and l.rstrip().endswith("accept")]) == 3, on["table"])
# ---- the second half: home on either firewall, and the database for a peer ----
def host(home, nft, role="none", pw=True, pg=True, force_onsite=False):
    return r"""
let
  flake = builtins.getFlake "path:ROOT";
  sys = flake.inputs.nixpkgs.lib.nixosSystem {
    system = "x86_64-linux";
    modules = [ ROOT/nix/choir-site.nix ROOT/nix/choir-site-seam.nix @PGMOD@ ({ ... }: {
      boot.loader.grub.devices = [ "nodev" ];
      fileSystems."/" = { device = "none"; fsType = "tmpfs"; };
      system.stateVersion = "26.11";
      choirSite = { isHome = @HOME@; siteId = @SITEID@; vmctl.exec = "/bin/true"; vmctl.environmentTail = @TAIL@; };
      choirSeam.peerPublicAddress = "192.0.2.9";
      choirSeam.databasePeer = { role = "@ROLE@"; replicationPasswordFile = @PW@; };
      networking.nftables.enable = @NFT@; networking.firewall.enable = true;
      @FORCE@
    }) ];
  };
  c = sys.config;
  failed = map (a: a.message) (builtins.filter (a: !a.assertion) c.assertions);
in {
  inherit failed;
  input = c.networking.firewall.extraInputRules;
  table = c.networking.nftables.tables.choir-tunnel.content or "";
  hasTable = c.networking.nftables.tables ? choir-tunnel;
  fwExtra = c.networking.firewall.extraCommands; fwStop = c.networking.firewall.extraStopCommands;
  ports = c.system.build.choirSeamPeerTcpPorts;
  listen = c.services.postgresql.settings.listen_addresses or null;
  settings = c.services.postgresql.settings;
  hba = c.services.postgresql.authentication;
  pgEnable = c.services.postgresql.enable;
  hasRoles = c.systemd.services ? go-choir-postgresql-roles;
  hasPgUnit = c.systemd.services ? postgresql;
  rolesScript = (c.systemd.services.go-choir-postgresql-roles or { }).script or "";
  pgAfter = (c.systemd.services.postgresql or { }).after or [ ];
  wgRequires = c.systemd.services."wireguard-wg-choir".requires;
  dbFence = if c.systemd.services ? go-choir-tunnel-db-fence then (let u = c.systemd.services.go-choir-tunnel-db-fence; in {
    up = true; before = u.before; requires = u.requires; after = u.after; wantedBy = u.wantedBy;
    type = u.serviceConfig.Type or null; remain = u.serviceConfig.RemainAfterExit or null;
    script = u.script; preStop = u.preStop; }) else { up = false; };
  listenCheck = if c.systemd.services ? go-choir-tunnel-db-listen-check then (let u = c.systemd.services.go-choir-tunnel-db-listen-check; in {
    up = true; script = u.script; type = u.serviceConfig.Type or null; caps = u.serviceConfig.CapabilityBoundingSet or null; after = u.after; timer = c.systemd.timers ? go-choir-tunnel-db-listen-check; }) else { up = false; timer = c.systemd.timers ? go-choir-tunnel-db-listen-check; };
}""".replace("@HOME@", "true" if home else "false").replace("@SITEID@", "null" if home else '"node-a"') \
    .replace("@TAIL@", "[ ]" if home else '[ "VMCTL_PORT=8093" ]').replace("@ROLE@", role) \
    .replace("@PW@", '"/run/secrets/replication-pw"' if pw else "null").replace("@NFT@", "true" if nft else "false") \
    .replace("@PGMOD@", "ROOT/nix/postgresql.nix" if pg else "").replace("@FORCE@", "choirPostgres.onSite = true;" if force_onsite else "")

ING = "{ 18082,18083,18084,18086,18087 }"
ING_DB = "{ 18082,18083,18084,18086,18087,5432 }"
RULE_H = 'iifname "wg-choir" ip saddr 10.66.0.2 ip daddr 10.66.0.1 tcp dport '       # home's side
RULE_S = 'iifname "wg-choir" ip saddr 10.66.0.1 ip daddr 10.66.0.2 tcp dport '       # a site's side
SETS = ["wal_level", "max_wal_senders", "max_replication_slots", "wal_keep_size", "max_slot_wal_keep_size", "hot_standby"]
HBA = "host    replication  replicator  10.66.0.%s/32  scram-sha-256"
def nodb(h, name):
    check(name + ": no 5432 in any rule", "5432" not in h["input"] + h["table"] + h["fwExtra"] and "5432" not in h["ports"])
    check(name + ": PostgreSQL listens on loopback only, no replication line, settings or guard",
          h["listen"] == "127.0.0.1" and "replicat" not in h["hba"] and not any(k in h["settings"] for k in SETS)
          and "pg_is_in_recovery" not in h["rolesScript"] and "replicator" not in h["rolesScript"], str((h["listen"], h["hba"])))

def nodb_site(h, name):
    # A site with no standby role has no database at all, though it imports nix/postgresql.nix.
    check(name + ": PostgreSQL is not enabled, no server unit, no roles unit", h["pgEnable"] is False and h["hasPgUnit"] is False and h["hasRoles"] is False, str((h["pgEnable"], h["hasPgUnit"], h["hasRoles"])))
    check(name + ": no 5432 in any rule, no listen address, no replication line or setting, no guard",
          "5432" not in h["input"] + h["table"] + h["fwExtra"] and "5432" not in h["ports"] and h["listen"] is None
          and "replicat" not in h["hba"] and not any(k in h["settings"] for k in SETS) and h["rolesScript"] == "", str((h["listen"], h["hba"])))

# F1 home on nftables, role none
hn = ev(host(True, True))
check("F1 home on nftables evaluates (no assertion refuses it)", hn["failed"] == [], str(hn["failed"]))
check("F1 home nft: the host firewall admits the site's address to the ingress ports at home's address",
      RULE_H + ING + " accept" in hn["input"], hn["input"])
check("F1 home nft: the module's table admits the same, after replies, before the final tunnel drop",
      RULE_H + ING + " accept" in hn["table"] and hn["table"].index('ct state established,related accept') < hn["table"].index(RULE_H + ING + " accept") < hn["table"].index('iifname "wg-choir" drop'), hn["table"])
dropH = 'iifname != { "wg-choir", "lo" } ip daddr 10.66.0.1 tcp dport ' + ING + ' drop'
check("F1 home nft: every other interface is dropped at the ingress ports, ahead of everything", dropH in hn["table"] and hn["table"].index(dropH) < hn["table"].index('ct state established,related accept'), hn["table"])
check("F1 home nft: a guest's packet to the tunnel network is dropped before routing",
      'hook prerouting priority raw' in hn["table"] and 'iifname "vm-*" ip daddr { 10.66.0.1, 10.66.0.2 } drop' in hn["table"], hn["table"])
check("F1 home nft: nothing is forwarded to or from the tunnel", 'iifname "wg-choir" drop' in hn["table"] and 'oifname "wg-choir" drop' in hn["table"])
check("F1 home nft: the ports the peer may reach are the five ingress ports", hn["ports"] == "18082,18083,18084,18086,18087", hn["ports"])
nodb(hn, "F3 home nft none")
# a site on nftables, no database peer: no home rule; the peer reaches the disk status
# port only, and the guest guard is there because the site now has a listener on the tunnel
sn = ev(host(False, True))
check("F3 site nft none: no ingress rule, the disk status port alone, and the guest guard", sn["failed"] == [] and 'iifname "vm-*" ip daddr { 10.66.0.1, 10.66.0.2 } drop' in sn["table"] and "18082" not in sn["input"] + sn["table"] and sn["ports"] == "8095", str((sn["failed"], sn["ports"], sn["table"])))
nodb_site(sn, "F3 site nft none")
# F2 / F3 on iptables
si = ev(host(False, False))
check("F2 a site on iptables evaluates", si["failed"] == [], str(si["failed"]))
check("F2 site iptables: no nft table, no extra firewall command, only the disk status port for the peer to reach", si["hasTable"] is False and "go-choir-tunnel" not in si["fwExtra"] and si["ports"] == "8095", str((si["hasTable"], si["ports"])))
nodb_site(si, "F3 site iptables none")
hi = ev(host(True, False))
check("F3 home iptables none: ingress ports for the rules unit, no extra firewall command, no table",
      hi["failed"] == [] and hi["ports"] == "18082,18083,18084,18086,18087" and "go-choir-tunnel" not in hi["fwExtra"] and hi["hasTable"] is False, str(hi["ports"]))
nodb(hi, "F3 home iptables none")
# F4 primary on nftables (home), F6 standby on nftables (site)
pn = ev(host(True, True, "primary"))
check("F4 primary nft evaluates", pn["failed"] == [], str(pn["failed"]))
check("F4 primary nft: PostgreSQL listens on loopback and the tunnel address", pn["listen"] == "127.0.0.1,10.66.0.1", str(pn["listen"]))
lines = [l.split() for l in pn["hba"].splitlines() if l.strip() and not l.startswith("#")]
repl = [l for l in lines if l[1] == "replication"]
check("F4 primary nft: one replication line, for replicator, from the peer's /32, scram-sha-256",
      repl == [HBA.replace("%s", "2").split()] and len([l for l in lines if "10.66.0.2/32" in l]) == 1, pn["hba"])
check("F4 primary nft: the original application lines are still there and no other line admits a non-loopback address",
      len([l for l in lines if l[1] == "all" and l[2] == "choir"]) == 2 and not [l for l in lines if l[0] == "host" and l[-2] not in ("127.0.0.1/32", "::1/128", "10.66.0.2/32")], pn["hba"])
check("F4 primary nft: the host firewall's rule names interface, source, destination and port",
      RULE_H + ING_DB + " accept" in pn["input"], pn["input"])
check("F4 primary nft: the table admits the same and drops every other interface at 5432",
      RULE_H + ING_DB + " accept" in pn["table"] and 'iifname != { "wg-choir", "lo" } ip daddr 10.66.0.1 tcp dport ' + ING_DB + " drop" in pn["table"], pn["table"])
check("F4 primary: the settings a primary needs", pn["settings"].get("wal_level") == "replica" and pn["settings"].get("hot_standby") == "on"
      and pn["settings"].get("max_wal_senders") == 4 and pn["settings"].get("max_replication_slots") == 2
      and pn["settings"].get("wal_keep_size") == "8GB" and pn["settings"].get("max_slot_wal_keep_size") == "32GB", str(pn["settings"]))
check("F4 primary: the server starts after the tunnel interface", "wireguard-wg-choir.service" in pn["pgAfter"], str(pn["pgAfter"]))
rs = pn["rolesScript"]
import re
def guard_ok(rs):
    pre = rs.split("install -d", 1)[0]
    code = "\n".join(l for l in pre.splitlines() if not l.lstrip().startswith("#"))
    return (re.search(r'^state="\$\(runuser -u postgres -- psql [^\n]*pg_is_in_recovery\(\)[^\n]*\)"$', code, re.M) is not None
            and not re.search(r'(\bif\b|\[|\|\|)[^\n]*pg_is_in_recovery', code)
            and re.search(r'case "\$state" in', code) is not None
            and re.search(r'^\s*t\).*exit 0 ;;$', code, re.M) is not None
            and re.search(r'^\s*f\) ;;$', code, re.M) is not None
            and re.search(r'^\s*\*\).*exit 1 ;;$', code, re.M) is not None
            and "standby.signal" not in code)
check("F9 primary: the recovery query is a statement of its own under set -e (a failure fails the unit), t exits 0, f continues, anything else fails, and the file alone never skips",
      guard_ok(pn["rolesScript"]), pn["rolesScript"][:900])
check("F4 primary: the roles unit guards on recovery first, then makes the replication role from the file",
      "pg_is_in_recovery" in rs and rs.index("pg_is_in_recovery") < rs.index("ALTER ROLE choir")
      and "CREATE ROLE replicator LOGIN REPLICATION" in rs and "rpw_file=/run/secrets/replication-pw" in rs and rs.index("ALTER ROLE choir") < rs.index("ALTER ROLE replicator"), rs)
sb = ev(host(False, True, "standby", pw=False))
check("F6 standby nft evaluates (no password file needed)", sb["failed"] == [], str(sb["failed"]))
check("F6 standby nft: no listen address, no hba line, no 5432 in any rule", sb["listen"] == "127.0.0.1" and "replicat" not in sb["hba"] and "5432" not in sb["input"] + sb["table"] + sb["ports"], str((sb["listen"], sb["hba"])))
check("F6 standby: the replication settings and the guard are there, the replication role is not made",
      sb["settings"].get("wal_level") == "replica" and sb["settings"].get("hot_standby") == "on" and "pg_is_in_recovery" in sb["rolesScript"] and "replicator" not in sb["rolesScript"], str(sb["settings"]))
check("F6 standby: the seam turned the database on by itself (nothing set onSite): enabled, server and roles units exist", sb["pgEnable"] is True and sb["hasPgUnit"] is True and sb["hasRoles"] is True, str((sb["pgEnable"], sb["hasRoles"])))
check("F6 standby: the server does not wait for the tunnel", "wireguard-wg-choir.service" not in sb["pgAfter"])
# F5 primary on iptables (home, as Node B is today), F6 standby on iptables
pi = ev(host(True, False, "primary"))
check("F5 primary iptables: listens on loopback and the tunnel address, one replication line",
      pi["listen"] == "127.0.0.1,10.66.0.1" and [l for l in pi["hba"].splitlines() if "replication" in l and not l.startswith("#")][0].split() == HBA.replace("%s", "2").split(), str((pi["listen"], pi["hba"])))
check("F5 primary iptables: the rules unit is told 5432 among the ports the peer may reach", pi["ports"] == "18082,18083,18084,18086,18087,5432", pi["ports"])
dbf = pi["dbFence"]
check("F5 primary iptables: the fence unit is oneshot and stays active (its stop is what removes the rule), starts before the database and the interface, and the interface requires it",
      dbf["up"] is True and dbf["type"] == "oneshot" and dbf["remain"] is True and "multi-user.target" in dbf["wantedBy"]
      and "postgresql.service" in dbf["before"] and "wireguard-wg-choir.service" in dbf["before"]
      and "wireguard-wg-choir.service" not in dbf["requires"] and "go-choir-tunnel-db-fence.service" in pi["wgRequires"], str(dbf))
CH = "go-choir-tunnel-db"
JUMP = "-d 10.66.0.1/32 -p tcp -m tcp --dport 5432"
sc, ps = dbf["script"], dbf["preStop"]
check("F5 primary iptables: the fence is a chain of its own, made in one iptables-restore transaction with three rules: RETURN for lo, RETURN for the tunnel, then DROP",
      "iptables-restore --noflush -w 5" in sc and ":" + CH + " - [0:0]" in sc
      and "-A " + CH + " -i lo -j RETURN" in sc and "-A " + CH + " -i wg-choir -j RETURN" in sc and "-A " + CH + " -j DROP" in sc
      and sc.index("-i lo -j RETURN") < sc.index("-i wg-choir -j RETURN") < sc.index("-A " + CH + " -j DROP"), sc)
check("F5 primary iptables: the jump to it is inserted once, at position 1 of INPUT (the host firewall's reload flushes only its own nixos-fw chains), for the tunnel address /32 at the port, after the chain is complete",
      "-C INPUT " + JUMP in sc and "-I INPUT 1 " + JUMP in sc and "-j " + CH in sc and "nixos-fw" not in sc
      and sc.index("iptables-restore") < sc.index("-I INPUT 1"), sc)
check("F5 primary iptables: the stop deletes every jump (loop until it fails), then flushes and deletes the chain; every iptables call waits for the lock (-w 5)",
      "while iptables -w 5 -D INPUT " + JUMP in ps and "-j " + CH in ps and "iptables -w 5 -F " + CH in ps and "iptables -w 5 -X " + CH in ps
      and ps.index("-D INPUT") < ps.index("-F " + CH) < ps.index("-X " + CH)
      and all("-w 5" in l for l in (sc + "\n" + ps).splitlines() if re.match(r"\s*(while )?iptables\b", l.strip().lstrip("while ").strip()) or "iptables " in l and "echo" not in l and not l.lstrip().startswith("#")), ps)
def multi_i(text):
    bad = []
    for l in text.splitlines():
        if l.lstrip().startswith("#"): continue
        if len(re.findall(r"(?<![\w-])-i(?![\w-])", l)) > 1: bad.append(l)
    return bad
check("F5 no generated iptables line in the fence unit's script or stop passes -i more than once (iptables refuses it)", not multi_i(sc + "\n" + ps), str(multi_i(sc + "\n" + ps)))
rules_sh = open("nix/site-tunnel-rules.sh").read()
check("F5 and none in nix/site-tunnel-rules.sh", not multi_i(rules_sh), str(multi_i(rules_sh)))
lc = pi["listenCheck"]
check("F8 primary iptables: a check unit and its timer fail loudly when nothing listens on the tunnel address at 5432",
      lc["up"] and lc["timer"] and lc["type"] == "oneshot" and "CAP_NET_ADMIN" not in str(lc["caps"]) and lc["caps"] in ("", [""], []) and "10.66.0.1:5432" in lc["script"] and "exit 1" in lc["script"] and ">&2" in lc["script"], str(lc))
check("F8 primary nft: the same check unit and timer", pn["listenCheck"]["up"] and pn["listenCheck"]["timer"])
check("F8 IPv4 only: a primary's listen_addresses holds no IPv6 address", ":" not in pn["listen"] and ":" not in pi["listen"], str((pn["listen"], pi["listen"])))
check("F5 primary iptables: the host firewall's own commands are untouched", "5432" not in pi["fwExtra"] and "go-choir-tunnel" not in pi["fwExtra"], pi["fwExtra"])
check("F5 primary iptables: no nft table", pi["hasTable"] is False)
sbi = ev(host(False, False, "standby", pw=False))
check("F6 standby iptables: no listen address, no hba line, no database rule, no firewall command",
      sbi["listen"] == "127.0.0.1" and "replicat" not in sbi["hba"] and sbi["ports"] == "8095" and "go-choir-tunnel" not in sbi["fwExtra"] and "5432" not in sbi["fwExtra"] and sbi["hasTable"] is False, str((sbi["listen"], sbi["hba"], sbi["ports"])))
check("F6 standby iptables: enabled by the seam, the roles unit exists", sbi["pgEnable"] is True and sbi["hasRoles"] is True)
check("F6 standby iptables: the replication settings and the guard are there", sbi["settings"].get("hot_standby") == "on" and "pg_is_in_recovery" in sbi["rolesScript"])
check("F3/F6 no database fence unit unless this host is a primary on iptables", not any(h["dbFence"]["up"] for h in (hn, sn, si, hi, sb, sbi, pn)))
check("F8 no check unit on a standby or with no peer database", not any(h["listenCheck"]["up"] or h["listenCheck"]["timer"] for h in (hn, sn, si, hi, sb, sbi)))
# F7 refusals
np_ = ev(host(True, True, "primary", pw=False))
nopg = ev(host(False, True, "standby", pw=False, pg=False))
check("F7 a role set without PostgreSQL is refused by an assertion", any("PostgreSQL is not enabled" in m for m in nopg["failed"]), str(nopg["failed"]))
hs = ev(host(True, True, "standby", pw=False))
check("F10 a home with role standby is refused", any("coherent" in m for m in hs["failed"]), str(hs["failed"]))
sp = ev(host(False, True, "primary"))
check("F10 a site with role primary is refused", any("coherent" in m for m in sp["failed"]), str(sp["failed"]))
check("F10 home primary and site standby are coherent", pn["failed"] == [] and sb["failed"] == [])
fo = ev(host(False, True, "none", force_onsite=True))
check("F11 a site with no standby role and onSite set by hand is refused, with the pinned message",
      any(m.startswith('choirPostgres.onSite is true on a host that is not home, but choirSeam.databasePeer.role is "none": only a standby site runs a database') for m in fo["failed"]), str(fo["failed"]))
fh = ev(host(True, True, "none", force_onsite=True))
check("F11 onSite on a home is harmless (a home runs the database anyway)", fh["failed"] == [], str(fh["failed"]))
check("F7 a primary with no password file is refused", any("replicationPasswordFile" in m for m in np_["failed"]), str(np_["failed"]))


if fail:
    print("FAILED: " + ", ".join(fail)); sys.exit(1)
print("home instruction eval: all checks pass")
