#!/usr/bin/env python3
# Station C1: the witness's system (nix/choir-witness.nix, flake attribute
# nixosConfigurations.choir-witness). Evaluation only; nothing is built.
#
#   python3 -I scripts/test-choir-witness-eval.py [BASE_REF]      (default: the merge base of origin/main and HEAD)
#
# FAILURE LIST (written before the module; each failed while it did not exist):
#   E1 the witness (witness/flake.nix, its own flake, read as a subdirectory flake of a
#      git checkout) evaluates for aarch64-linux
#   E2 it HAS the prober (a oneshot as its own unprivileged user, with a timer, naming
#      the targets file path), the append-only record's directory, key-only ssh with
#      only root allowed and the operator's keys a file path
#   E3 it has NOT any go-choir-* unit or user, any web server or proxy, an open port
#      other than tcp 22 (ranges included), IP forwarding, the instance command agent
#      or the boot-time rebuild from user data, a restic or AWS program or credential,
#      a LoadCredential or EnvironmentFile on any unit, any path of a signing key, an
#      SFTP receiver (not built: owner decision D9), or a key literal in the system
#   E4 no input of the guest digests moved: none of the paths scripts/guest-content-digest
#      hashes (go.mod, go.sum, flake.nix, flake.lock, frontend, skills, nix, the signer
#      scripts, cmd and internal) differs between the base and the head
# Exit 0 only when every check ran and passed; a missing nix is a failure.
import json, os, shutil, subprocess, sys, tempfile

repo = subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip()
os.chdir(repo)
given = [a for a in sys.argv[1:] if not a.startswith("--")]
# The base is the commit this work sits on, not the moving origin/main: another lane's
# landing changes the Go sources both systems are built from (seen 2026-12-08: a
# comparison against a moved origin/main failed on source it had nothing to do with).
base = given[0] if given else subprocess.check_output(["git", "merge-base", "origin/main", "HEAD"], text=True).strip()
if shutil.which("nix") is None:
    print("FAIL: nix is not installed; no check ran"); sys.exit(1)

tmp = tempfile.mkdtemp(prefix="witness-eval.")
os.makedirs(f"{tmp}/head")
files = [f for f in subprocess.check_output(["git", "ls-files", "-z", "-co", "--exclude-standard"]).split(b"\0") if f and not f.startswith(b"mobile/") and os.path.exists(f)]
p = subprocess.Popen(["rsync", "-a", "--from0", "--files-from=-", "./", f"{tmp}/head/"], stdin=subprocess.PIPE)
p.communicate(b"\0".join(files) + b"\0"); assert p.returncode == 0
# a subdirectory flake reads ../scripts from the whole repository, so the copy is a git repository
for cmd in (["init", "-q"], ["add", "-A"], ["-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "head"]):
    subprocess.check_call(["git", *cmd], cwd=f"{tmp}/head", stdout=subprocess.DEVNULL)

def ev(expr, root):
    out = subprocess.run(["nix", "eval", "--impure", "--json", "--expr", expr.replace("ROOT", f"{tmp}/{root}")], capture_output=True, text=True)
    if out.returncode != 0:
        print(out.stderr[-3000:]); sys.exit(2)
    return json.loads(out.stdout)

fail = []
def check(name, ok, detail=""):
    print(("ok   " if ok else "FAIL ") + name + ("" if ok else ": " + str(detail)[:700]))
    if not ok: fail.append(name)

W = r'''
let
  flake = builtins.getFlake "git+file://ROOT?dir=witness";
  lib = flake.inputs.nixpkgs.lib;
  c = flake.nixosConfigurations.choir-witness.config;
  svcs = c.systemd.services;
  sc = n: svcs.${n}.serviceConfig;
  unitText = n: let s = svcs.${n}; es = (s.serviceConfig.ExecStart or "");
    pre = builtins.concatStringsSep " " (map toString (lib.toList (s.serviceConfig.ExecStartPre or [])));
  in toString es + " " + pre + " " + (s.script or "");
in {
  system = c.system.build.toplevel.system;
  targets = c.services.choirWitness.targetsFile;
  services = builtins.attrNames svcs;
  timers = builtins.attrNames c.systemd.timers;
  users = builtins.attrNames c.users.users;
  probe = { type = (sc "choir-witness-probe").Type; user = (sc "choir-witness-probe").User;
            timeout = (sc "choir-witness-probe").TimeoutStartSec; strict = (sc "choir-witness-probe").ProtectSystem;
            nnp = (sc "choir-witness-probe").NoNewPrivileges; text = unitText "choir-witness-probe";
            rw = (sc "choir-witness-probe").ReadWritePaths; pre = toString (sc "choir-witness-probe").ExecStartPre; caps = (sc "choir-witness-probe").CapabilityBoundingSet; };
  sshd = c.services.openssh.settings // { extra = c.services.openssh.extraConfig; keysFiles = c.services.openssh.authorizedKeysFiles; };
  rootKeys = c.users.users.root.openssh.authorizedKeys.keys;
  tmpfiles = c.systemd.tmpfiles.rules;
  af = (sc "choir-witness-probe").RestrictAddressFamilies;
  sshdFwd = { tcp = c.services.openssh.settings.AllowTcpForwarding; agent = c.services.openssh.settings.AllowAgentForwarding;
              x11 = c.services.openssh.settings.X11Forwarding; tun = c.services.openssh.settings.PermitTunnel; };
  tcp = c.networking.firewall.allowedTCPPorts; udp = c.networking.firewall.allowedUDPPorts;
  tcpR = c.networking.firewall.allowedTCPPortRanges; udpR = c.networking.firewall.allowedUDPPortRanges;
  fwOn = c.networking.firewall.enable;
  ipfwd = c.boot.kernel.sysctl."net.ipv4.ip_forward" or null;
  web = { nginx = c.services.nginx.enable; caddy = c.services.caddy.enable; haproxy = c.services.haproxy.enable;
          squid = c.services.squid.enable; tailscale = c.services.tailscale.enable; };
  ssm = c.services.amazon-ssm-agent.enable; amazonInit = c.virtualisation.amazon-init.enable;
  pkgNames = map (p: p.pname or p.name or "") c.environment.systemPackages;
  credUnits = lib.filter (n: (svcs.${n}.serviceConfig ? LoadCredential) || (svcs.${n}.serviceConfig ? EnvironmentFile)
                             || (svcs.${n}.serviceConfig ? LoadCredentialEncrypted)) (builtins.attrNames svcs);
  envText = builtins.concatStringsSep " " (map (n: builtins.toJSON (svcs.${n}.environment or {})) (builtins.attrNames svcs));
  probeEnvText = unitText "choir-witness-probe";
}'''
w = ev(W, "head")
check("E1 the witness evaluates for aarch64-linux", w["system"] == "aarch64-linux", w["system"])
P = w["probe"]
check("E2 the prober is a oneshot as its own unprivileged user with a timeout, a sandbox and no capability",
      P["type"] == "oneshot" and P["user"] == "choir-witness" and P["timeout"] and P["strict"] == "strict" and P["nnp"] is True and P["caps"] == "", P)
check("E2 it writes only the record directory", P["rw"] == ["/var/lib/choir-witness/record"], P["rw"])
check("E2 the targets file is a path on the machine, not a value", w["targets"] == "/var/lib/choir-witness/targets", w["targets"])
src = open("witness/choir-witness.nix").read()
check("E2 the record is made append-only (chattr +a, run as root before the look; a textual check of the module: the script it runs is a store path)",
      'chattr +a "$f"' in src and P["pre"].startswith("+"), P["pre"])
check("E2 the record directory is made root-owned 0755 (the prober cannot unlink or rename the record)",
      "d /var/lib/choir-witness/record 0755 root root -" in w["tmpfiles"] and not any("choir-witness choir-witness" in r and "record" in r for r in w["tmpfiles"]), w["tmpfiles"])
check("E2 the prober may use inet, inet6, a local socket and netlink (name resolution)", sorted(w["af"]) == ["AF_INET", "AF_INET6", "AF_NETLINK", "AF_UNIX"], w["af"])
check("E2 ssh forwarding, agent forwarding, tunnels and X11 are off", w["sshdFwd"] == {"tcp": False, "agent": False, "x11": False, "tun": False}, w["sshdFwd"])
check("E2 a timer for the prober", "choir-witness-probe" in w["timers"], w["timers"])
check("E2 only root may log in; no receiver account, no Match block (not built: owner decision D9)",
      w["sshd"]["AllowUsers"] == ["root"] and "choir-replica" not in w["users"] and "Match" not in w["sshd"]["extra"], (w["sshd"].get("AllowUsers"), w["sshd"]["extra"]))
check("E2 ssh is key-only and root never by password", w["sshd"]["PasswordAuthentication"] is False and w["sshd"]["PermitRootLogin"] == "prohibit-password"
      and w["sshd"]["KbdInteractiveAuthentication"] is False, w["sshd"])
check("E2 the operator's keys are a file on the machine", "/var/lib/choir-witness/keys/operator" in w["sshd"]["keysFiles"], w["sshd"]["keysFiles"])
check("E2 the only open port is tcp 22", w["fwOn"] is True and w["tcp"] == [22] and w["udp"] == [] and w["tcpR"] == [] and w["udpR"] == [], (w["tcp"], w["udp"], w["tcpR"], w["udpR"]))

check("E3 no go-choir unit or user", not [n for n in w["services"] + w["users"] if n.startswith("go-choir") or n.startswith("choir-") and n not in ("choir-witness", "choir-witness-probe")],
      [n for n in w["services"] + w["users"] if "choir" in n])
check("E3 no web server, proxy or tunnel", not any(w["web"].values()), w["web"])
check("E3 no IP forwarding", w["ipfwd"] in (None, 0, False), w["ipfwd"])
check("E3 no instance command agent and no rebuild from user data", w["ssm"] is False and w["amazonInit"] is False, (w["ssm"], w["amazonInit"]))
check("E3 no restic or AWS program", not [n for n in w["pkgNames"] if "restic" in n or "awscli" in n or "aws-" in n or "rclone" in n], w["pkgNames"])
check("E3 no unit loads a credential or an environment file", w["credUnits"] == [], w["credUnits"])
bad = ["restic", "AWS_", "aws_", "S3", "signing", "tape-key", "epoch-key", "ed25519-key", "go-choir/secrets", "RESTIC"]
check("E3 no unit environment or the witness's own units name a restic/AWS/signing path", not [b for b in bad if b in w["envText"] or b in w["probeEnvText"]], [b for b in bad if b in w["envText"] or b in w["probeEnvText"]])
check("E3 no key is written into the system: root has no literal key", w["rootKeys"] == [], w["rootKeys"])

# E4: no input of the guest digests moved. The digest (scripts/guest-content-digest) hashes the
# listed fixed paths, the Choir packages the guest commands import (all under cmd/ and internal/),
# and nothing else; the witness lives in witness/ and scripts/, which it does not hash. The
# digest itself needs go; this checks its inputs by path.
DIGEST_INPUTS = ["go.mod", "go.sum", "flake.nix", "flake.lock", "frontend", "skills", "nix", "cmd", "internal",
                 "scripts/guest-signer-state-migrate", "scripts/guest-signer-state-project"]
changed = subprocess.check_output(["git", "diff", "--name-only", base, "HEAD", "--"] + DIGEST_INPUTS, text=True).split()
untracked = subprocess.check_output(["git", "ls-files", "--others", "--exclude-standard", "--"] + DIGEST_INPUTS, text=True).split()
dirty = subprocess.check_output(["git", "diff", "--name-only", "HEAD", "--"] + DIGEST_INPUTS, text=True).split()
check("E4 no path the guest digests hash differs between the base and the head", not (changed or untracked or dirty), (changed, untracked, dirty))

# The digest itself, when go is here (it is the script's own `go list`): both with HEAD's script.
if shutil.which("go"):
    denv = dict(os.environ, GOFLAGS="-mod=mod")
    d = lambda rev: subprocess.run(["scripts/guest-content-digest", rev], capture_output=True, text=True, env=denv)
    db, dh = d(base), d("HEAD")
    check("E4 the guest content digest is the same at the base and at HEAD (HEAD's script)", db.returncode == 0 and dh.returncode == 0 and db.stdout == dh.stdout, (db.stdout, dh.stdout, db.stderr[-200:], dh.stderr[-200:]))
else:
    print("     E4: the digest itself was not computed here (no go on PATH); the path check above stands")

shutil.rmtree(tmp, ignore_errors=True)
if fail:
    print(f"FAILED: {len(fail)}"); sys.exit(1)
print("all witness evaluation checks passed")
