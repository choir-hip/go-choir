#!/usr/bin/env python3
# Station P1 of docs/definitions/choir-durable-hosts-2026-12-08.md: the PostgreSQL standby on a site and the
# WAL archive on a home (nix/choir-site-pg-replication.nix). Evaluates Node B (go-choir-b, the real
# configuration, a home) and a stand-in for Node A (Node A's own configuration is private; the stand-in
# imports exactly what it imports from go-choir, nix/choir-site.nix and nix/choir-site-seam.nix, and nix/postgresql.nix
# with the standby role set as a site's host must set it: a site with no role or no such import has no database), the
# stand-in as a home and as a site. Evaluation only; nothing is built or run.
#
#   python3 -I scripts/test-pg-replication-eval.py
#
# FAILURE LIST (written before the module; each fails on a tree without it):
#   E1 a home (Node B, and the stand-in as home) has archive_mode on, an archive_command that is pgBackRest's
#      archive-push (a command whose name contains "pgbackrest": pgBackRest refuses a backup otherwise), role primary, the stanza unit, a backup unit and timer, the replication password unit, and
#      NO primary_conninfo, no restore_command, no seed
#   E2 a site (the stand-in) has role standby, wal_log_hints and archive_mode on with the home's archive_command (a promoted
#      standby archives into the same stanza), a primary_conninfo that names the home's tunnel address, the
#      replicator role and a passfile (never a password), primary_slot_name, hot_standby on, a restore_command
#      that is archive-get, no stanza or backup unit, the pgpass unit, the seed and drill commands, and
#      PostgreSQL held back until its data directory exists (standby.signal)
#   E3 both roles have the config-render unit, the check unit (with its role) and its timer, and wal_level
#      replica; the check units differ only in role; PostgreSQL wants (does not require) the config unit
#   E4 no credential reaches the store: no key id shape, no repository string, no password in any setting, unit
#      or script of either role; the check, the seed and the drill carry no value
#   E5 neither role contains a promotion command (promote, pg_ctl promote, pg_promote)
#   E7 (review of P1, B1) the config renderer retries on failure with a bounded start limit, and the stanza unit
#      WANTS it (does not require it), so a failed render never keeps the stanza unit from starting and retrying
#   E8 (review of P1, B4) the backup unit runs scripts/choir-pgbackrest-backup, which takes a full when the stanza has none
#   E6 the site's PostgreSQL is the home's package and the two roles carry the same replication settings the seam
#      already set (the standby has at least the primary's)
import json, os, re, shutil, subprocess, sys, tempfile

repo = subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip()
os.chdir(repo)
if shutil.which("nix") is None:
    print("FAIL: nix is not installed; no check ran"); sys.exit(1)
tmp = tempfile.mkdtemp(prefix="pg-repl-eval.")
os.makedirs(f"{tmp}/head")
files = [f for f in subprocess.check_output(["git", "ls-files", "-z", "-co", "--exclude-standard"]).split(b"\0") if f and not f.startswith(b"mobile/") and os.path.exists(f)]
p = subprocess.Popen(["rsync", "-a", "--from0", "--files-from=-", "./", f"{tmp}/head/"], stdin=subprocess.PIPE)
p.communicate(b"\0".join(files) + b"\0"); assert p.returncode == 0

def ev(expr):
    out = subprocess.run(["nix", "eval", "--impure", "--json", "--expr", expr.replace("ROOT", f"{tmp}/head")], capture_output=True, text=True)
    if out.returncode != 0:
        print(out.stderr[-3000:]); shutil.rmtree(tmp, ignore_errors=True); sys.exit(2)
    return json.loads(out.stdout)

fail = []
def check(name, ok, detail=""):
    print(("ok   " if ok else "FAIL ") + name + ("" if ok else ": " + str(detail)[:700]))
    if not ok: fail.append(name)

PRE = r'''
let
  flake = builtins.getFlake "path:ROOT";
  lib = flake.inputs.nixpkgs.lib;
  b = flake.nixosConfigurations.go-choir-b;
  args = b._module.specialArgs;
'''
VIEW = r'''{
  role = c.choirSeam.databasePeer.role;
  settings = c.services.postgresql.settings;
  pgPackage = toString c.services.postgresql.package;
  hba = c.services.postgresql.authentication;
  services = lib.filterAttrs (n: _: lib.hasPrefix "go-choir-pg" n || n == "postgresql" || n == "go-choir-postgresql-roles" || n == "postgresql-setup")
    (lib.mapAttrs (_: s: {
      wants = s.wants or [ ]; requires = s.requires or [ ]; after = s.after or [ ]; before = s.before or [ ];
      unitConfig = s.unitConfig or { };
      startLimit = [ ((s.unitConfig or { }).StartLimitIntervalSec or null) ((s.unitConfig or { }).StartLimitBurst or null) ];
      sc = lib.mapAttrs (_: v: if builtins.isList v then map toString v else toString v) (s.serviceConfig or { });
      script = toString (s.script or "");
      restartIfChanged = s.restartIfChanged or true;
    }) c.systemd.services);
  timers = lib.mapAttrs (_: t: { inherit (t) timerConfig wantedBy; }) (lib.filterAttrs (n: _: lib.hasPrefix "go-choir-pg" n) c.systemd.timers);
  packages = map (p: p.name or p.pname or "?") c.environment.systemPackages;
  replPw = c.choirSeam.databasePeer.replicationPasswordFile;
  tunnel = c.choirSeam.homeAddress;
}'''
def node_b():
    return ev(PRE + "  c = b.config;\nin " + VIEW)
def stand(is_home):
    site = "" if is_home else 'siteId = "node-x"; vmctl = { exec = "/bin/true"; environmentHead = [ ]; environmentTail = [ "VMCTL_PORT=8093" ]; }; snapshotReleaseRetain = false; guestLayeredComputers = [ ]; guestToolProfile = "x"; jailerOnly = "class:test";'
    return ev(PRE + f'''
  sys = lib.nixosSystem {{
    system = "x86_64-linux";
    specialArgs = {{ inherit (args) goChoirPackages choirGo; guestImage = null; guestImageLayered = null; }};
    modules = [ ROOT/nix/choir-site.nix ROOT/nix/choir-site-seam.nix ROOT/nix/postgresql.nix ({{ lib, ... }}: {{
      boot.loader.grub.devices = [ "nodev" ]; fileSystems."/" = {{ device = "none"; fsType = "tmpfs"; }};
      system.stateVersion = "25.11";
      choirSite = {{ isHome = {"true" if is_home else "false"}; {site} }};
      {"" if is_home else 'choirSeam.databasePeer.role = "standby";'}
    }}) ];
  }};
  c = sys.config;
in ''' + VIEW)

homeB, homeA, siteA = node_b(), stand(True), stand(False)
for name, h in (("Node B (home)", homeB), ("stand-in Node A as home", homeA), ("stand-in Node A as site", siteA)):
    check(f"E1 {name}: wal_log_hints on, so pg_rewind can rejoin an old primary", h["settings"].get("wal_log_hints") == "on", h["settings"].get("wal_log_hints"))
for name, h in (("Node B (home)", homeB), ("stand-in Node A as home", homeA)):
    s = h["settings"]; sv = h["services"]
    check(f"E1 {name}: role primary, archive_mode on, archive-push whose command names pgbackrest (pgBackRest 2.58 src/command/check/common.c:30 refuses a backup otherwise)", h["role"] == "primary" and s.get("archive_mode") == "on" and s.get("archive_command", "").endswith("-choir-pgbackrest-archive-push %p") and "pgbackrest" in s["archive_command"].split("/")[-1] and s["archive_command"].startswith("/nix/store/"), (h["role"], s.get("archive_mode"), s.get("archive_command")))
    check(f"E1 {name}: archive_timeout bounds the loss window", isinstance(s.get("archive_timeout"), int) and 0 < s["archive_timeout"] <= 600, s.get("archive_timeout"))
    check(f"E1 {name}: no standby settings", not any(k in s for k in ("primary_conninfo", "restore_command", "primary_slot_name")), [k for k in s if k.startswith(("primary", "restore"))])
    check(f"E1 {name}: stanza, backup, password units and the backup timer", all(u in sv for u in ("go-choir-pgbackrest-stanza", "go-choir-pgbackrest-backup", "go-choir-pg-replication-password")) and "go-choir-pgbackrest-backup" in h["timers"], list(sv))
    check(f"E1 {name}: the latency probe is installed on the primary", "choir-pg-latency-probe" in h["packages"], h["packages"])
    check(f"E1 {name}: no seed command and no pgpass unit", "choir-pg-standby-seed" not in " ".join(h["packages"]) and "go-choir-pg-replication-pgpass" not in sv)
    check(f"E1 {name}: the password file is the host's own path, generated on the host", h["replPw"] == "/var/lib/go-choir/secrets/pg-replication-password" and "openssl rand" in sv["go-choir-pg-replication-password"]["script"], h["replPw"])
    st = sv["go-choir-pgbackrest-stanza"]
    check(f"E1 {name}: the stanza unit retries on failure, with a delay, and the retry is bounded", st["sc"].get("Restart") == "on-failure" and st["sc"].get("RestartSec") not in (None, "", "0") and [str(x) for x in st.get("startLimit")] == ["3600", "10"], st.get("startLimit"))
    cf = sv["go-choir-pgbackrest-conf"]
    check(f"E7 {name}: the config renderer retries on failure, with a delay, bounded", cf["sc"].get("Restart") == "on-failure" and cf["sc"].get("RestartSec") not in (None, "", "0") and [str(x) for x in cf.get("startLimit")] == ["3600", "30"], (cf["sc"].get("Restart"), cf.get("startLimit")))
    check(f"E7 {name}: the stanza unit wants the config unit and does not require it (a failed render must not stop the stanza unit's own retry)", "go-choir-pgbackrest-conf.service" in st["wants"] and "go-choir-pgbackrest-conf.service" not in st["requires"] and "go-choir-pgbackrest-conf.service" in st["after"], (st["wants"], st["requires"]))
    bu = sv["go-choir-pgbackrest-backup"]
    check(f"E8 {name}: the backup unit runs the backup script, not an inline type", bu["sc"]["ExecStart"].endswith("-go-choir-pgbackrest-backup") and "t=incr" not in open("nix/choir-site-pg-replication.nix").read(), bu["sc"]["ExecStart"])
    check(f"E1 {name}: the config unit names a lock path, and PostgreSQL may write the lock directory and the gap latch's directory", any("CHOIR_PGB_LOCK_PATH=" in e for e in cf["sc"]["Environment"]) and any("choir-pgbackrest-lock" in x for x in sv["postgresql"]["sc"].get("ReadWritePaths", [])) and any("/var/lib/choir-pgbackrest" in x for x in sv["postgresql"]["sc"].get("ReadWritePaths", [])), (cf["sc"].get("Environment"), sv["postgresql"]["sc"].get("ReadWritePaths")))
    check(f"E1 {name}: THE PRIMARY'S CHECK RUNS: no condition on its unit (a standby.signal there would silence the alarm)", sv["go-choir-pg-replication-check"]["unitConfig"].get("ConditionPathExists") is None, sv["go-choir-pg-replication-check"]["unitConfig"])
    check(f"E1 {name}: the roles unit follows the password unit", "go-choir-pg-replication-password.service" in sv["go-choir-postgresql-roles"]["after"], sv["go-choir-postgresql-roles"]["after"])
    check(f"E1 {name}: PostgreSQL is not held back by a data-directory condition", "ConditionPathExists" not in sv["postgresql"]["unitConfig"], sv["postgresql"]["unitConfig"])
    check(f"E1 {name}: pg_hba admits the replicator from the peer's tunnel address only", re.search(r"host\s+replication\s+replicator\s+10\.66\.0\.2/32\s+scram-sha-256", h["hba"]) is not None, h["hba"])
s = siteA["settings"]; sv = siteA["services"]
check("E2 site: role standby", siteA["role"] == "standby", siteA["role"])
ci = s.get("primary_conninfo", "")
check("E2 site: primary_conninfo names the home's tunnel address, the replicator and a passfile, never a password", f"host={siteA['tunnel']} " in ci and "user=replicator" in ci and "passfile=/run/choir-pg/pgpass" in ci and "password=" not in ci.replace("passfile=", ""), ci)
check("E2 site: slot, hot_standby, restore_command archive-get", s.get("primary_slot_name") == "choir_standby" and s.get("hot_standby") == "on" and "archive-get %f" in s.get("restore_command", ""), {k: s.get(k) for k in ("primary_slot_name", "hot_standby", "restore_command")})
check("E2 site: archive_mode on with the home's archive_command (PostgreSQL archives only outside recovery, so a promoted standby archives into the same stanza at once)", s.get("archive_mode") == "on" and s.get("archive_command") == homeA["settings"]["archive_command"] and s.get("archive_timeout") == 300, (s.get("archive_mode"), s.get("archive_command")))
check("E2 site: no stanza, backup or password-generating unit; no backup timer", not any(u in sv for u in ("go-choir-pgbackrest-stanza", "go-choir-pgbackrest-backup", "go-choir-pg-replication-password")) and "go-choir-pgbackrest-backup" not in siteA["timers"], list(sv))
check("E2 site: the pgpass unit exists and renders from the copied file", "go-choir-pg-replication-pgpass" in sv and "pg-replication-password" in sv["go-choir-pg-replication-pgpass"]["script"])
check("E2 site: no latency probe (it writes a scratch database; primary only)", "choir-pg-latency-probe" not in siteA["packages"])
check("E2 site: the seed and drill commands are installed", "choir-pg-standby-seed" in siteA["packages"] and "choir-pg-restore-drill" in siteA["packages"], siteA["packages"])
cond = f"/var/lib/postgresql/{re.search(r'postgresql-(\d+)', siteA['pgPackage']).group(1)}/standby.signal" if re.search(r"postgresql-(\d+)", siteA["pgPackage"]) else None
check("E2 site: the seed condition is standby.signal, never PG_VERSION (a half copy has PG_VERSION)", cond is not None and cond.endswith("/standby.signal") and "PG_VERSION" not in json.dumps({u: sv[u]["unitConfig"] for u in sv}), cond)
check("E2 site: PostgreSQL, its roles unit and its setup wait for the seed to finish (standby.signal, not PG_VERSION)", cond is not None and all(sv[u]["unitConfig"].get("ConditionPathExists") == cond for u in ("postgresql", "go-choir-postgresql-roles")), (cond, {u: sv[u]["unitConfig"] for u in ("postgresql", "go-choir-postgresql-roles")}))
check("E2 site: the check unit waits for the seed too, so an unseeded host is quiet", sv["go-choir-pg-replication-check"]["unitConfig"].get("ConditionPathExists") == cond, sv["go-choir-pg-replication-check"]["unitConfig"])
for k in ("max_connections", "max_worker_processes", "max_prepared_transactions", "max_locks_per_transaction"):
    check(f"E6 hot standby needs {k} at least the primary's: equal on both roles", homeA["settings"].get(k) == siteA["settings"].get(k) == homeB["settings"].get(k), (homeA["settings"].get(k), siteA["settings"].get(k)))
for name, h in (("Node B (home)", homeB), ("stand-in Node A as home", homeA), ("stand-in Node A as site", siteA)):
    sv = h["services"]; t = h["timers"]
    check(f"E3 {name}: config-render unit, wanted by PostgreSQL but not required", "go-choir-pgbackrest-conf" in sv and "go-choir-pgbackrest-conf.service" in sv["postgresql"]["wants"] and "go-choir-pgbackrest-conf.service" not in sv["postgresql"]["requires"], (sv["postgresql"]["wants"], sv["postgresql"]["requires"]))
    ck = sv.get("go-choir-pg-replication-check")
    check(f"E3 {name}: check unit is a postgres-user oneshot with a timer on timers.target", ck is not None and ck["sc"].get("Type") == "oneshot" and ck["sc"].get("User") == "postgres" and t["go-choir-pg-replication-check"]["wantedBy"] == ["timers.target"] and "OnUnitInactiveSec" in t["go-choir-pg-replication-check"]["timerConfig"], ck)
    check(f"E3 {name}: wal_level replica", h["settings"].get("wal_level") == "replica", h["settings"].get("wal_level"))
    check(f"E3 {name}: the config is rendered by root and group-readable by postgres only (the unit's command)", sv["go-choir-pgbackrest-conf"]["sc"]["User"] == "root" and sv["go-choir-pgbackrest-conf"]["sc"]["ExecStart"].rstrip().endswith(" postgres"), sv["go-choir-pgbackrest-conf"]["sc"]["ExecStart"])
    blob = json.dumps({"s": h["settings"], "sv": sv, "t": t})
    check(f"E4 {name}: no key id, repository string or password in any setting, unit or script", not re.search(r"AKIA[0-9A-Z]{8}|ASIA[0-9A-Z]{8}|s3:https?://|RESTIC_REPOSITORY=s3|amazonaws\.com|password=[A-Za-z0-9]{8}", blob), re.findall(r".{20}(?:AKIA|s3:http|amazonaws).{20}", blob)[:2])
    check(f"E5 {name}: nothing promotes", not re.search(r"pg_ctl\s+promote|pg_promote|--promote|touch .*promote", blob) and not any("promot" in u for u in sv), "")
a = {k: v for k, v in homeB["services"]["go-choir-pg-replication-check"]["sc"].items() if k != "ExecStart"}
check("E3 the check unit has the same settings on every host (only the script differs by role)",
      all({k: v for k, v in h["services"]["go-choir-pg-replication-check"]["sc"].items() if k != "ExecStart"} == a for h in (homeA, siteA)), "")
for name, h in (("home", homeA), ("site", siteA)):
    s = h["settings"]
    check(f"E6 {name}: the seam's replication settings are in place", all(k in s for k in ("max_wal_senders", "max_replication_slots", "wal_keep_size", "max_slot_wal_keep_size")) and s.get("hot_standby") == "on", s)
check("E6 both roles run the same PostgreSQL package", homeA["pgPackage"] == siteA["pgPackage"] == homeB["pgPackage"], (homeA["pgPackage"], siteA["pgPackage"]))
print("NOTE pgBackRest package in the pinned nixpkgs:", [n for n in homeA["packages"] if "pgbackrest" in n])
# the scripts' own text: nothing in the repository promotes or holds a credential
for f in ("scripts/choir-archive-push", "scripts/choir-pg-latency-probe", "scripts/choir-pgbackrest-conf", "scripts/choir-pg-replication-check", "scripts/choir-pg-standby-seed", "scripts/choir-pg-restore-drill", "scripts/choir-pgbackrest-backup", "nix/choir-site-pg-replication.nix"):
    body = "\n".join(l for l in open(f).read().splitlines() if not l.lstrip().startswith("#"))
    check(f"E5 {f}: no promotion command", not re.search(r"pg_ctl[^\n]*promote|pg_promote\(", body.replace("--target-action=promote", "")), f)
    check(f"E4 {f}: no key id shape, repository string or host name", not re.search(r"AKIA[0-9A-Z]{12}|s3:https?://[a-z0-9.-]+\.[a-z]|\.amazonaws\.com", body), f)

shutil.rmtree(tmp, ignore_errors=True)
if fail:
    print(f"\n{len(fail)} FAILED"); sys.exit(1)
print("\nall checks passed")
