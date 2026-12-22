#!/usr/bin/env python3
# FAILURE LIST (written before nix/podcast-worker.nix; each fails on origin/main,
# where the module, the unit and the options do not exist; the second round,
# after review, added A1-A3, P2b, P9-P11 and tightened P1, P4, P5, P7). Evaluation only;
# nothing is built or started, and the worker and tstt are NOT compiled
# here (no Linux builder).
#
#   scripts/test-podcast-worker-eval.py            (BASE=<ref> to compare against another base)
#
# THE SPLIT (third round, after two send-backs for the same fault: the native
# decoders ran in the process that held the operator key). Failure list for the
# evaluated units, written before the module was rewritten; each fails on the
# one-process module of the previous round:
#   S1 the feeds unit (go-choir-podcast-worker) and the decode unit
#      (go-choir-podcast-decode) each have exactly the expected serviceConfig
#   S2 decode can read no key by any path: no LoadCredential, no key path or
#      CREDENTIALS_DIRECTORY in its script, PrivateNetwork, a deny list for every
#      socket family (no AF_INET, no AF_UNIX), the feeds unit's state and the host
#      secrets unreachable, another fixed user that shares only the spool group
#   S3 the feeds unit starts no decoder: its script names no ffmpeg, tstt or
#      model, it execs podcast-feeds, it needs a mounted spool and the fence's flag
#   S4 the decode unit waits for the models by SHA-256, needs no CPU check (tstt dispatches its kernels at run time)
#      with status 78, and execs podcast-decode on the spool
#   S5 nothing in the environment can fail a deploy's switch: feeds and decode are
#      Type=simple with no pre-start, post-start or condition command; the spool and
#      fence oneshots end in `exit 0` whatever happened and the models unit is a
#      retry loop
#   S6 the fence's rules are exactly the expected default-deny for the feeds user,
#      written only when the table loaded, with a timer that stops the feeds unit
#      when the table is gone, and the module refuses a host whose nftables manager is on
#   S7 the spool is a fixed-size loop image mounted noexec, nosuid, nodev, group-writable
#   S8 the key reaches the feeds unit only; a missing key skips the start
#   The fourth round (third send-back; the rule: a boundary is a property that systemd
#   or the filesystem enforces for the life of the process, never a check made once):
#   R1 feeds BindsTo, PartOf and After the fence and the spool, decode BindsTo and
#      PartOf the spool: a stop or restart of either stops the process that needs it;
#      the watch is the second line (stops feeds whenever the table is absent, whatever
#      the flag says, every 5 s with 1 s accuracy) and heals a transient failure of the
#      spool or fence oneshot without a human (and starts feeds again when it is inactive)
#   R2 in/ is the feeds user's (mode 2750: decode reads, cannot create, rename or delete),
#      out/ and work/ are decode's (2750 and 2700); the spool is preallocated with
#      fallocate, never sparse, and refused when the backing filesystem would be left
#      under the floor
#   R3 /tmp and /var/tmp are capped tmpfs mounts on both units (no PrivateTmp, no
#      unbounded host tmp); the deny string also names AF_VSOCK, AF_BLUETOOTH, AF_ALG,
#      AF_KEY; files are group-readable only (UMask 0027)
#   R4 the models are fetched by an unprivileged fixed user, the owner of a directory
#      decode can only read; re-verified every 15 minutes, a damaged file is fetched
#      again (the generated script is RUN here against fakes); decode's wait for them is
#      bounded and visible
#   R5 (fourth send-back) /dev/shm and SysV IPC are private to each unit (PrivateIPC), a
#      unit over its memory limit is killed rather than swapped (MemorySwapMax=0); the
#      spool creation cleans up its half-made image, asks for no copy-on-write and
#      compares in MiB (the host-only claim of this round is replaced by I2)
# The fifth round (K6 station S1: the module is one a service VM's guest configuration imports
# unchanged, and no host imports it; every unit below is read from a minimal NixOS configuration that
# imports the module, not from Node B):
#   I1 Node B has no podcast option or unit, its units, etc, users and system derivation are the
#      same with and without this change, and no host module or the flake names the module (P5)
#   I2 the module's header no longer says host-only or names Node B's import
#   I3 (P12) the host proof script, kept as a tool and run by no gate, undoes what it did on EXIT,
#      INT, TERM and HUP, uses a unit name unique to its run, never changes the mode of a caller's
#      file, gives every refusal a control, and its own selftest passes; PrivateIPC and the swap cap
#      are in both units
#   P6 a minimal NixOS configuration gets the same units; P7 apiKeyFile is checked
#      (store path refused by the assertion that names it, none fails evaluation)
#   P8 go-choir-autoputer-vm's derivation is identical with and without the nix
#      change, its guest content digest is unchanged, and it has neither option nor units
#   P9 vendorHashFrom (none, two, moved, comment-only) and a vendorHash passed in
#   P10 the x86 instruction flags are on x86_64 only
#   P11 every external package a service command imports is imported by the worker's
#      source set (the three commands and internal/), so the vendor tree is the same
import json, os, re, shlex, shutil, subprocess, sys, tempfile

repo = subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip()
os.chdir(repo)
if shutil.which("nix") is None:
    # Tagged `gate_tag nix` in scripts/gates: the lane's nix job has nix, a runner without it
    # does not run this check, and a missing nix is a failure here, never a pass.
    print("FAIL: nix is not installed; the podcast worker evaluation test could not run (a nix check never passes by skipping)", file=sys.stderr); sys.exit(1)
base_ref = os.environ.get("BASE", "origin/main")
tmp = tempfile.mkdtemp(prefix="podcast-worker-eval-")
fails = []

def check(name, ok, detail=""):
    print(("ok   " if ok else "FAIL ") + name + ("" if ok else ("  " + str(detail)[:600])))
    if not ok: fails.append(name)

def nix(args, expect_ok=True):
    out = subprocess.run(["nix"] + args, capture_output=True, text=True)
    if expect_ok and out.returncode != 0:
        print(out.stderr[-3000:]); sys.exit(2)
    return out

def ev(root, expr, raw=False):
    out = nix(["eval", "--impure", "--raw" if raw else "--json", "--expr", expr.replace("ROOT", root)])
    return out.stdout if raw else json.loads(out.stdout)

# git-free copies: the working tree (tracked and untracked, not ignored) and the base
head = os.path.join(tmp, "head"); base = os.path.join(tmp, "base")
os.makedirs(head); os.makedirs(base)
files = subprocess.check_output(["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard"])
files = b"\0".join(f for f in files.split(b"\0") if f and os.path.lexists(f.decode()))
subprocess.run(["tar", "--null", "-T", "-", "-cf", os.path.join(tmp, "head.tar")], input=files, check=True)
subprocess.run(["tar", "-xf", os.path.join(tmp, "head.tar"), "-C", head], check=True)
arc = subprocess.run(["git", "archive", base_ref], capture_output=True, check=True).stdout
subprocess.run(["tar", "-x", "-C", base], input=arc, check=True)
# "without": this tree with the podcast worker's nix files and service declaration
# removed. Go source changes or unrelated nix/node-b.nix changes of a commit
# legitimately move Node B's derivations, so the podcast worker nix is compared
# against the SAME tree without it (node-b.nix is checked separately below to
# never import any podcast-worker*.nix).
without = os.path.join(tmp, "without")
shutil.copytree(head, without)
for f in ("podcast-worker.nix", "podcast-worker-packages.nix", "podcast-worker-build.nix"):
    os.remove(os.path.join(without, "nix", f))
# the declaration of the worker as a service (nix/choir-site.nix, W4) names the image that imports the module, so
# the tree without the module is also without the declaration
cs = os.path.join(without, "nix", "choir-site.nix")
src = open(cs).read()
a = src.index("    # The podcast worker (station W4")
b = src.index("    {\n      assertions = [{", a)
open(cs, "w").write(src[:a] + src[b:])

# A service VM's guest configuration stands in as a minimal NixOS configuration that imports the module
# and sets only the key's path (and, for the checks that say so, more): the module is imported by no host.
MIN = r"""
let f = builtins.getFlake "path:ROOT"; nixpkgs = f.inputs.nixpkgs;
  mk = extra: nixpkgs.lib.nixosSystem { system = "x86_64-linux";
    specialArgs = { choirGo = f.packages.x86_64-linux.choir-go; };
    modules = [ ROOT_MODULE { boot.loader.grub.enable = false; fileSystems."/" = { device = "x"; fsType = "ext4"; }; system.stateVersion = "25.05"; } extra ]; };
in EXPR"""
def minimal(expr, root=head):
    return MIN.replace("ROOT_MODULE", root + "/nix/podcast-worker.nix").replace("EXPR", expr)

FEEDS = "go-choir-podcast-worker"
DECODE = "go-choir-podcast-decode"
SPOOLG = "go-choir-podcast-spool"
STATE = "/var/lib/go-choir-podcast-worker"
SPOOL = "/var/lib/go-choir-podcast-spool"
MODELS = "/var/lib/go-choir-podcast-models"
KEY = "/var/lib/go-choir/secrets/podcast-worker-api-key"
FLAG = "/run/go-choir-podcast-fence.ok"
UNITS_EXPR = r"""
let c = (mk { choirPodcastWorker.apiKeyFile = "/var/lib/go-choir/secrets/podcast-worker-api-key"; }).config; s = c.systemd.services;
  one = n: let v = s.${n}; in {
    sc = builtins.removeAttrs v.serviceConfig [ "ExecStart" "ExecStop" ];
    exec = v.serviceConfig.ExecStart; stop = v.serviceConfig.ExecStop or null;
    script = if builtins.isAttrs v.serviceConfig.ExecStart && v.serviceConfig.ExecStart ? text then v.serviceConfig.ExecStart.text else null;
    cond = v.unitConfig; wb = v.wantedBy; after = v.after; wants = v.wants; sl = v.unitConfig.StartLimitIntervalSec or null; path = map toString v.path;
  };
in {
  feeds = one "go-choir-podcast-worker"; decode = one "go-choir-podcast-decode"; spool = one "go-choir-podcast-spool";
  fence = one "go-choir-podcast-worker-fence"; watch = one "go-choir-podcast-worker-fence-watch"; models = one "go-choir-podcast-models";
  timer = c.systemd.timers.go-choir-podcast-worker-fence-watch.timerConfig; timerWb = c.systemd.timers.go-choir-podcast-worker-fence-watch.wantedBy;
  pathUnit = { w = c.systemd.paths.go-choir-podcast-worker.wantedBy; p = c.systemd.paths.go-choir-podcast-worker.pathConfig; };
  rules = c.choirPodcastWorker.fenceRules; ec = c.choirPodcastWorker;
  users = { feeds = c.users.users.go-choir-podcast-worker; decode = c.users.users.go-choir-podcast-decode; models = c.users.users.go-choir-podcast-models; };
}"""
raw = ev(head, minimal(UNITS_EXPR))
for k in ("feeds", "decode", "models"):
    u = raw["users"][k]
    raw["users"][k] = {x: u[x] for x in ("group", "extraGroups", "isSystemUser")}
U = raw

def script_of(name):
    # the start scripts are derivations: read their text through a second evaluation
    e = 'let c = (mk { choirPodcastWorker.apiKeyFile = "%s"; }).config; in c.systemd.services.%s.serviceConfig.ExecStart.text' % (KEY, name)
    return ev(head, minimal(e))

common = {
    "Type": "simple", "ProtectSystem": "strict", "ProtectHome": True, "PrivateIPC": True, "MemorySwapMax": "0", "PrivateDevices": True, "NoNewPrivileges": True,
    "ProtectKernelModules": True, "ProtectKernelTunables": True, "ProtectKernelLogs": True, "ProtectControlGroups": True,
    "ProtectClock": True, "ProtectHostname": True, "ProtectProc": "invisible", "LockPersonality": True, "MemoryDenyWriteExecute": True,
    "RestrictNamespaces": True, "RestrictRealtime": True, "RestrictSUIDSGID": True, "RemoveIPC": True, "UMask": "0027",
    "CapabilityBoundingSet": "", "AmbientCapabilities": "", "SystemCallArchitectures": "native",
    "SystemCallFilter": ["@system-service", "~@privileged", "~@mount", "~@debug"], "SystemCallErrorNumber": "EPERM",
    "Restart": "on-failure", "RestartSec": 300, "RestartPreventExitStatus": 78, "TimeoutStopSec": 30,
    "TemporaryFileSystem": ["/tmp:size=64M,mode=1777,nosuid,nodev,noexec", "/var/tmp:size=64M,mode=1777,nosuid,nodev,noexec"],
    "Nice": 19, "IOSchedulingClass": "idle", "CPUWeight": 1, "IOWeight": 1, "OOMScoreAdjust": 500, "LimitFSIZE": "1G", "TasksMax": 512,
    "InaccessiblePaths": ["-/var/lib/go-choir/secrets", "-/var/lib/go-choir/unit-env"],
}
DENY = ["localhost", "link-local", "multicast", "0.0.0.0/8", "::/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "fc00::/7"]
want_feeds = dict(common, User=FEEDS, Group=FEEDS, SupplementaryGroups=[SPOOLG], StateDirectory=FEEDS, StateDirectoryMode="0700",
                  WorkingDirectory=STATE, ReadWritePaths=["-" + SPOOL], LoadCredential="podcast-api-key:" + KEY,
                  MemoryHigh="800M", MemoryMax="1G", ProcSubset="pid", RestrictAddressFamilies=["AF_INET", "AF_INET6"],
                  IPAddressDeny=DENY, IPAddressAllow=[])
want_decode = dict(common, User=DECODE, Group=DECODE, SupplementaryGroups=[SPOOLG], ReadWritePaths=["-" + SPOOL],
                   MemoryHigh="1200M", MemoryMax="1550M", PrivateNetwork=True,
                   RestrictAddressFamilies="~AF_UNIX AF_INET AF_INET6 AF_NETLINK AF_PACKET AF_VSOCK AF_BLUETOOTH AF_ALG AF_KEY",
                   InaccessiblePaths=common["InaccessiblePaths"] + ["-" + STATE, "-/run/credentials"])
def diff(a, b): return {k: (a.get(k), b.get(k)) for k in set(a) | set(b) if a.get(k) != b.get(k)}
check("S1 the feeds unit's whole serviceConfig is the expected one", U["feeds"]["sc"] == want_feeds, diff(U["feeds"]["sc"], want_feeds))
check("S1 the decode unit's whole serviceConfig is the expected one", U["decode"]["sc"] == want_decode, diff(U["decode"]["sc"], want_decode))

fs, ds = script_of(FEEDS), script_of(DECODE)
dec_all = json.dumps([U["decode"], ds])
check("S2 decode has no credential, no key path, no CREDENTIALS_DIRECTORY", "LoadCredential" not in U["decode"]["sc"] and "podcast-api-key" not in dec_all and "CREDENTIALS_DIRECTORY" not in dec_all and KEY not in dec_all, "")
check("S2 decode has no network and no socket family", U["decode"]["sc"]["PrivateNetwork"] is True and U["decode"]["sc"]["RestrictAddressFamilies"].startswith("~") and all(x in U["decode"]["sc"]["RestrictAddressFamilies"] for x in ("AF_UNIX", "AF_INET", "AF_INET6", "AF_NETLINK", "AF_PACKET", "AF_VSOCK")), U["decode"]["sc"]["RestrictAddressFamilies"])
check("S2 decode cannot reach the feeds unit's state or the host secrets", "-" + STATE in U["decode"]["sc"]["InaccessiblePaths"] and "-/var/lib/go-choir/secrets" in U["decode"]["sc"]["InaccessiblePaths"] and U["decode"]["sc"]["ProtectProc"] == "invisible", U["decode"]["sc"]["InaccessiblePaths"])
check("S2 two different fixed users that share only the spool group",
      U["users"]["feeds"] == {"group": FEEDS, "extraGroups": [SPOOLG], "isSystemUser": True} and U["users"]["decode"] == {"group": DECODE, "extraGroups": [SPOOLG], "isSystemUser": True} and U["users"]["models"]["extraGroups"] == [], U["users"])

check("S3 the feeds script execs podcast-feeds with the key from the credential, the spool and the state",
      re.search(r'^exec /nix/store/[^ ]+/bin/podcast-feeds --server https://choir\.news --api-key-file "\$CREDENTIALS_DIRECTORY/podcast-api-key" --feeds /nix/store/[^ ]+podcast-feeds\.json --spool-dir ' + SPOOL + ' --state-dir ' + STATE + r' --jobs 2$', fs, re.M) is not None, fs[-500:])
check("S3 the feeds unit names no decoder, no model, no ffmpeg", not re.search(r"ffmpeg|tstt|\.gguf|podcast-decode|podcast-worker serve", fs) and not any("ffmpeg" in p for p in U["feeds"]["path"]), fs)
check("S3 the feeds script needs the spool mounted and the fence's flag", "mountpoint -q " + SPOOL in fs and "[ -f " + FLAG + " ]" in fs and fs.count("exit 1") == 2, fs)

m1 = "2a817b96d9c9e134d413fbab0d6815bc95dd320a9bafb75f8d03434f04bfbc70"
check("S4 decode waits for the model by SHA-256 and has the models directory read from the models unit's",
      all(x in ds for x in [m1, MODELS + "/accurate.q8.tstt", "until verify"]) and "tdt_ctc" not in ds and "silero" not in ds, ds)
check("S4 decode has no CPU check: tstt picks its kernels at run time, an old CPU is slower, not killed",
      "/proc/cpuinfo" not in ds and "exit 78" not in ds, ds[:700])
check("S4 decode execs podcast-decode on the spool with ffmpeg and tstt by flag, N jobs at once",
      re.search(r"exec /nix/store/[^ ]+/bin/podcast-decode \\\n\s+--spool-dir " + SPOOL + r" \\\n\s+--ffmpeg /nix/store/[^ ]+-bin/bin/ffmpeg \\\n\s+--tstt /nix/store/[^ ]+/bin/tstt \\\n\s+--model " + MODELS + r"/accurate\.q8\.tstt \\\n\s+--jobs 2", ds) is not None, ds[-600:])

forbidden = {"ExecStartPre", "ExecStartPost", "ExecCondition", "TimeoutStartSec", "TimeoutSec", "WatchdogSec"}
check("S5 feeds and decode are Type=simple with no pre-start, post-start or condition command or start timeout",
      all(not (forbidden & set(U[k]["sc"])) and U[k]["sc"]["Type"] == "simple" for k in ("feeds", "decode")), "")
check("S5 no start limit on feeds, decode or models", all(str(U[k]["sl"]) == "0" for k in ("feeds", "decode", "models")), [U[k]["sl"] for k in ("feeds", "decode", "models")])
sp, fe = script_of("go-choir-podcast-spool"), script_of("go-choir-podcast-worker-fence")
check("S5 the spool and fence oneshots end in exit 0 whatever happened (no exit 1 anywhere in them)", sp.rstrip().endswith("exit 0") and fe.rstrip().endswith("exit 0") and "set -e" not in sp and "set -e" not in fe and "exit 1" not in sp and "exit 1" not in fe, (sp[-200:], fe[-200:]))
check("R2 the spool unit runs the mount script and nothing else can fail it", re.search(r"if ! /nix/store/[^ ]+-go-choir-podcast-spool-mount; then", sp) is not None, sp)
check("S5 the models unit is a retry loop, not a one-shot fetch", U["models"]["sc"]["Type"] == "simple" and "while ! verify" in script_of("go-choir-podcast-models") and "sleep 300" in script_of("go-choir-podcast-models"), "")
ms = script_of("go-choir-podcast-models")
check("S4 the models unit has curl limits, a mismatch removed, and the hash",
      all(x in ms for x in ["--connect-timeout 30", "--speed-limit 10240", "--speed-time 60", "--max-time 3600", "sha256 mismatch", m1, "github.com/spelabs-ai/tstt/releases/download/v0.2.0"]) and "trap 'rm -f " + MODELS + "/*.part' EXIT" in ms, ms[:300])

want_models = {"Type": "simple", "RemainAfterExit": True, "User": "go-choir-podcast-models", "Group": "go-choir-podcast-models",
               "StateDirectory": "go-choir-podcast-models", "StateDirectoryMode": "0755", "UMask": "0022", "Restart": "on-failure", "RestartSec": 300,
               "Nice": 19, "IOSchedulingClass": "idle", "CPUWeight": 1, "IOWeight": 1, "ProtectSystem": "strict", "ProtectHome": True,
               "TemporaryFileSystem": ["/tmp:size=64M,mode=1777,nosuid,nodev,noexec", "/var/tmp:size=64M,mode=1777,nosuid,nodev,noexec"],
               "PrivateDevices": True, "PrivateIPC": True, "NoNewPrivileges": True, "ProtectKernelModules": True, "ProtectKernelTunables": True,
               "ProtectControlGroups": True, "CapabilityBoundingSet": "", "RestrictAddressFamilies": ["AF_INET", "AF_INET6"], "RestrictNamespaces": True,
               "LockPersonality": True, "MemoryDenyWriteExecute": True, "SystemCallFilter": ["@system-service", "~@privileged", "~@mount"],
               "IPAddressDeny": DENY, "IPAddressAllow": [], "InaccessiblePaths": ["-/var/lib/go-choir/secrets", "-/var/lib/go-choir/unit-env"]}
check("R4 the models unit's whole serviceConfig is the expected one (unprivileged, capped tmp, no root)", U["models"]["sc"] == want_models, diff(U["models"]["sc"], want_models))
check("R4 decode's wait for the models is bounded and visible", all(x in ds for x in ["if [ \"$waited\" -ge 3600 ]", "exit 1", "waiting for the models", "$waited s so far"]), ds)

# R4: RUN the models script against fakes: a damaged model is fetched again at the next verify
import tempfile as _tf, hashlib as _hl, stat as _st
def run_models_script():
    work = _tf.mkdtemp(prefix="models-test-")
    fx = {m1: b"model-one"}
    # fixtures: the script's two real hashes are replaced by the hashes of two small files
    h = {k: _hl.sha256(v).hexdigest() for k, v in fx.items()}
    text = ms
    for k in (m1,):
        text = text.replace(k, h[k])
    mdir = os.path.join(work, "models"); os.makedirs(mdir)
    text = text.replace(MODELS, mdir)
    text = re.sub(r"^export PATH=.*$", "", text, flags=re.M)
    text = re.sub(r"^#!.*$", "", text, count=1, flags=re.M)
    bindir = os.path.join(work, "bin"); os.makedirs(bindir)
    files = {"accurate.q8.tstt": fx[m1]}
    for name, data in files.items():
        open(os.path.join(work, "fixture-" + name), "wb").write(data)
    def tool(n, body):
        p = os.path.join(bindir, n); open(p, "w").write("#!/bin/bash\n" + body + "\n"); os.chmod(p, 0o755)
    tool("sha256sum", 'shasum -a 256 "$@"')
    # a fake curl: copies the fixture named by the URL to --output, and counts
    tool("curl", 'out=; url=; while [ $# -gt 0 ]; do case "$1" in --output) out=$2; shift 2;; http*) url=$1; shift;; *) shift;; esac; done; echo "$url" >> "%s/curl.log"; cp "%s/fixture-$(basename "$url")" "$out"' % (work, work))
    # a fake sleep: the first call (after the first verification) damages one model, the
    # second ends the script (kill its parent: the script's own shell)
    tool("sleep", 'n=$(cat "%s/n" 2>/dev/null || echo 0); n=$((n+1)); echo $n > "%s/n"; if [ $n = 1 ]; then echo damaged > "%s/accurate.q8.tstt"; elif [ $n -ge 2 ]; then kill -9 $PPID; fi' % (work, work, mdir))
    open(os.path.join(work, "script.sh"), "w").write("#!/bin/bash\n" + text)
    # no BASH_ENV: the dev shell's direnv hook, run by every non-interactive bash, puts the real
    # `sleep` back in front of the fakes and the run hangs for the whole timeout
    env = {k: v for k, v in os.environ.items() if k != "BASH_ENV" and not k.startswith("DIRENV")}
    env["PATH"] = bindir + ":" + os.environ["PATH"]
    subprocess.run(["bash", os.path.join(work, "script.sh")], env=env, capture_output=True, timeout=60)
    log = open(os.path.join(work, "curl.log")).read().split() if os.path.exists(os.path.join(work, "curl.log")) else []
    ok_files = all(open(os.path.join(mdir, n), "rb").read() == d for n, d in files.items())
    sleeps = int(open(os.path.join(work, "n")).read()) if os.path.exists(os.path.join(work, "n")) else 0
    shutil.rmtree(work, ignore_errors=True)
    return log, ok_files, sleeps
mlog, mok, msleeps = run_models_script()
check("R4 the models script fetches the file, then after it is damaged fetches it again (ran it against fakes)", len(mlog) == 2 and mlog[0] == mlog[1] and msleeps == 2, (mlog, mok, msleeps))

exp_rules = """table inet choir-podcast-worker
delete table inet choir-podcast-worker
table inet choir-podcast-worker {
  chain output {
    type filter hook output priority filter; policy accept;
    
    meta skuid "go-choir-podcast-worker" oifname "lo" tcp dport { 443 } accept
    meta skuid "go-choir-podcast-worker" oifname "lo" reject
    meta skuid "go-choir-podcast-worker" tcp dport { 80, 443 } accept
    meta skuid "go-choir-podcast-worker" meta l4proto { tcp, udp } th dport 53 accept
    meta skuid "go-choir-podcast-worker" reject
  }
}
"""
check("S6 the fence's rules are exactly the expected default-deny for the feeds user, with no address", U["rules"] == exp_rules, U["rules"])
check("S6 the flag is written only after the ruleset loaded, and removed first", re.search(r"rm -f " + re.escape(FLAG) + r"\nif nft -f /nix/store/[^ ]+\.nft; then\n\s+touch " + re.escape(FLAG), fe) is not None, fe)
ws = script_of("go-choir-podcast-worker-fence-watch")
check("R1 the watch stops feeds whenever the table is absent, whatever the flag says",
      "systemctl is-active --quiet go-choir-podcast-worker.service" in ws and "nft list table inet choir-podcast-worker" in ws
      and "systemctl stop go-choir-podcast-worker.service" in ws and "[ -f " + FLAG + " ] || exit 0" not in ws, ws)
check("R1 the watch heals a transient failure of the spool or the fence, and starts feeds only when it is inactive",
      all(x in ws for x in ["systemctl restart go-choir-podcast-spool.service", "systemctl restart go-choir-podcast-worker-fence.service", "systemctl start go-choir-podcast-worker.service", '"$(systemctl is-active go-choir-podcast-worker.service)" = inactive', "[ -e " + KEY + " ]"]), ws)
check("R1 the watch runs every 5 s with 1 s accuracy (the gap is a few seconds)", U["timer"] == {"OnBootSec": "10s", "OnUnitActiveSec": "5s", "AccuracySec": "1s"} and U["timerWb"] == ["timers.target"], U["timer"])
def unitset(u, k): return set(u["cond"].get(k, "").split())
FENCEU, SPOOLU = FEEDS + "-fence.service", "go-choir-podcast-spool.service"
check("R1 feeds BindsTo, PartOf and After the fence and the spool (a stop or restart of either stops it)",
      unitset(U["feeds"], "BindsTo") >= {FENCEU, SPOOLU} and unitset(U["feeds"], "PartOf") >= {FENCEU, SPOOLU} and unitset(U["feeds"], "After") >= {FENCEU, SPOOLU}, U["feeds"]["cond"])
check("R1 decode BindsTo, PartOf and After the spool", SPOOLU in unitset(U["decode"], "BindsTo") and SPOOLU in unitset(U["decode"], "PartOf") and SPOOLU in unitset(U["decode"], "After"), U["decode"]["cond"])
check("R1 the fence ExecStop removes the flag before the table (feeds is already stopped by BindsTo)", isinstance(U["fence"]["stop"], list) and U["fence"]["stop"][0].endswith("rm -f " + FLAG) and U["fence"]["stop"][1].endswith("nft delete table inet choir-podcast-worker"), U["fence"]["stop"])

spu = U["ec"]["spoolScript"]
check("S7 the spool is a loop image mounted noexec nosuid nodev, group-writable by the two users only",
      all(x in spu for x in ["mkfs.ext4", "mount -o loop,nodev,nosuid,noexec", "chmod 2750 " + SPOOL]), spu)
check("R2 the spool is preallocated (fallocate), never sparse, and refused when the backing filesystem would fall under the floor",
      "fallocate -l 8G" in spu and "truncate" not in spu and "df --output=avail" in spu and "floor" in spu, spu)
check("R2 in/ is feeds' (2750), out/ and work/ are decode's (2750, 2700): decode cannot touch feeds' files",
      all(x in spu for x in ["chown " + FEEDS + ":" + SPOOLG + " " + SPOOL + "/in", "chmod 2750 " + SPOOL + "/in", "chown " + DECODE + ":" + SPOOLG + " " + SPOOL + "/out", "chmod 2750 " + SPOOL + "/out", "chmod 2700 " + SPOOL + "/work"]), spu)
check("R4 the models are fetched by an unprivileged fixed user, not root",
      U["models"]["sc"].get("User") == "go-choir-podcast-models" and U["models"]["sc"].get("Group") == "go-choir-podcast-models" and U["users"]["models"]["isSystemUser"] is True, U["models"]["sc"].get("User"))

check("S8 the key reaches the feeds unit only; a missing key skips its start and a path unit starts it",
      U["feeds"]["cond"].get("ConditionPathExists") == KEY and U["pathUnit"] == {"w": ["multi-user.target"], "p": {"PathExists": KEY}}
      and all("LoadCredential" not in U[k]["sc"] for k in ("decode", "spool", "fence", "watch", "models")) and U["ec"]["apiKeyFile"] == KEY, (U["feeds"]["cond"], U["pathUnit"]))
check("S8 feeds and decode are wanted by multi-user.target", U["feeds"]["wb"] == ["multi-user.target"] and U["decode"]["wb"] == ["multi-user.target"], "")

# P5 (the host import is gone): Node B's system is the same with and without this change, and
# neither host names the module. The module is imported by no host: a service VM's guest configuration
# imports it (station W3); a host unit, if one existed, is removed by W4.
UNITS = r"""
let c = (builtins.getFlake "path:ROOT").nixosConfigurations.go-choir-b.config; in {
  units = builtins.mapAttrs (n: x: if x.text != null then x.text else x.unit.drvPath) c.systemd.units;
  etc = builtins.mapAttrs (n: x: if x.text != null then x.text else builtins.unsafeDiscardStringContext (toString x.source)) c.environment.etc;
  users = builtins.mapAttrs (n: x: { inherit (x) uid group isSystemUser home extraGroups description; shell = toString x.shell; }) c.users.users;
  assertions = map (x: x.assertion) c.assertions;
  toplevel = c.system.build.toplevel.drvPath;
  opt = (builtins.getFlake "path:ROOT").nixosConfigurations.go-choir-b.options ? choirPodcastWorker;
}"""
hu, bu = ev(head, UNITS), ev(without, UNITS)
check("P5 Node B has no podcast option and no podcast unit (nothing imports the module on a host)", hu["opt"] is False and not [n for n in hu["units"] if "podcast" in n], [n for n in hu["units"] if "podcast" in n])
check("P5 Node B's units, etc entries and users are the same as on this tree without the change (the service catalog and ceiling apart)", hu["units"] == bu["units"] and {k: v for k, v in hu["etc"].items() if k not in ("choir/service-catalog.json", "choir/service-ceiling.json")} == {k: v for k, v in bu["etc"].items() if k not in ("choir/service-catalog.json", "choir/service-ceiling.json")} and hu["users"] == bu["users"], sorted(n for n in set(hu["units"]) | set(bu["units"]) if hu["units"].get(n) != bu["units"].get(n)))
# the declaration (W4) adds the worker's row to Node B's service catalog, so the system derivation moves by that one etc entry
check("P5 every assertion of go-choir-b holds and its system derivation evaluates", all(hu["assertions"]) and hu["toplevel"].endswith(".drv"), hu["assertions"])
named = [f for f in ("nix/node-b.nix", "nix/home.nix", "nix/choir-host.nix", "nix/choir-home.nix", "flake.nix") if re.search(r"podcast-worker(-packages|-build)?\.nix", open(os.path.join(head, f)).read())]
check("P5 no host module or the flake imports the podcast worker's nix", not named, named)
mod = open(os.path.join(head, "nix", "podcast-worker.nix")).read()
stale = re.compile(r"HOST-ONLY\. This module|[Tt]his module is host-only|module is a host module|is a HOST module|host-only \(Node B\)|imports it \(nix/node-b\.nix\)|Node B's host system\s+#?\s*imports|imported by `?nix/node-b\.nix|unless systemd-resolved|names every family|never (talks|speaks) to (systemd-)?resolved|--selftest never reaches cleanup")
texts = {f: open(os.path.join(head, f)).read() for f in ("nix/podcast-worker.nix", "nix/podcast-worker-packages.nix", "nix/podcast-worker-build.nix", "docs/problems/podcast-worker-decoders-share-the-key-2026-12-06.md", "docs/changes/2026-12-06-podcast-worker-service-unit.md", "scripts/proofs/podcast-worker-host.sh")}
bad_texts = [f for f, t in texts.items() if stale.search(t)]
check("I2 no text of the module, its packages, the problem record, the change entry or the proof script calls the module host-only or Node B's import (a service VM imports it unchanged)", not bad_texts and "service VM" in mod.split("{ config, lib, pkgs, choirGo")[0], bad_texts)
check("I2 the header says an importing guest must set spoolFloorGiB and dnsAddresses", "MUST SET `spoolFloorGiB`" in mod and "`dnsAddresses`" in mod, "")
check("I2 the feeds unit never allows AF_UNIX (the worker is CGO_ENABLED=0), resolved or not", "services.resolved" not in mod, "")

# P12: the host proof script is a tool, not a gate, and it undoes what it does on every exit path
ph = open(os.path.join(head, "scripts", "proofs", "podcast-worker-host.sh")).read()
check("P12 the proof script cleans up on EXIT, INT, TERM and HUP, idempotently", all(x in ph for x in ["trap cleanup EXIT", "trap 'exit 130' INT", "trap 'exit 143' TERM", "trap 'exit 129' HUP", "[ \"$cleaned\" = 1 ] && return"]), "")
check("P12 the proof script's unit names are unique per run, and it never changes the mode of a caller's file (the audio is copied)",
      'RUN=proof-$$' in ph and 'name="$RUN-$unitn"' in ph and 'unit=proof-podcast' not in ph and re.search(r'chmod [0-7]+ "\$audio_in"', ph) is None and 'cp "$audio_in" "$audio"' in ph, "")
check("P12 every refusal in the proof script is a pair with a control (no bare expect_fail or fast_refusal)", "expect_fail" not in ph and "fast_refusal" not in ph and ph.count("pair_fast ") + ph.count("pair ") >= 20, "")
sh = subprocess.run(["bash", "-n", os.path.join(head, "scripts", "proofs", "podcast-worker-host.sh")], capture_output=True, text=True)
check("P12 the proof script parses (bash -n)", sh.returncode == 0, sh.stderr)
st = subprocess.run(["bash", os.path.join(head, "scripts", "proofs", "podcast-worker-host.sh"), "--selftest"], capture_output=True, text=True)
check("P12 the proof script's own selftest passes (a vacuous check fails in it)", st.returncode == 0 and "0 failed" in st.stdout, st.stdout[-300:])
fam = lambda u: U[u]["sc"]["RestrictAddressFamilies"]
check("Q1 the feeds unit's address families are exactly AF_INET and AF_INET6 (an allowlist; no AF_UNIX), also with resolved on", fam("feeds") == ["AF_INET", "AF_INET6"] and "services.resolved" not in mod, fam("feeds"))
dfam = fam("decode").split()
check("Q2 decode: PrivateNetwork is the network boundary, and the deny list is exactly the families listed (it does not name AF_TIPC, AF_XDP, AF_CAN or AF_NFC, and nothing says it does)",
      U["decode"]["sc"]["PrivateNetwork"] is True and dfam[0] == "~AF_UNIX" and sorted(dfam[1:]) == sorted(["AF_INET", "AF_INET6", "AF_NETLINK", "AF_PACKET", "AF_VSOCK", "AF_BLUETOOTH", "AF_ALG", "AF_KEY"])
      and not any(x in fam("decode") for x in ("AF_TIPC", "AF_XDP", "AF_CAN", "AF_NFC")), fam("decode"))
check("Q3 the proof script's cleanup is portable (no GNU-only rm flag), runs before the traps, and its selftest runs it: it removes the tree when the spool is unmounted and leaves it when it is still a mount point",
      "--one-file-system" not in ph and ph.index("cleanup() {") < ph.index('"--selftest"') and "cleanup removes the tree once the spool is unmounted" in st.stdout and "cleanup leaves the tree alone while the spool is still a mount point" in st.stdout, st.stdout[-400:])
check("P12 the proof script checks PrivateIPC against the host's /dev/shm and the swap cap is in both units", 'decode_off PrivateIPC' in ph and U["feeds"]["sc"].get("MemorySwapMax") == "0" and U["decode"]["sc"].get("MemorySwapMax") == "0" and U["decode"]["sc"].get("PrivateIPC") is True, "")

# P6, P7: a minimal NixOS configuration of its own
mexpr = 'let c = (mk { choirPodcastWorker.apiKeyFile = "/etc/choir/key"; choirPodcastWorker.dnsAddresses = [ "10.1.2.3/32" ]; }).config; in { sc = builtins.removeAttrs c.systemd.services.go-choir-podcast-worker.serviceConfig [ "ExecStart" ]; cond = c.systemd.services.go-choir-podcast-worker.unitConfig; }'
m = ev(head, minimal(mexpr))
exp = dict(want_feeds)
exp["LoadCredential"] = "podcast-api-key:/etc/choir/key"; exp["IPAddressAllow"] = ["10.1.2.3/32"]; pass
check("P6 a minimal configuration gets the same feeds unit (whole serviceConfig, its own key path and resolver)", m["sc"] == exp and m["cond"]["ConditionPathExists"] == "/etc/choir/key",
      {k: (m["sc"].get(k), exp.get(k)) for k in set(m["sc"]) | set(exp) if m["sc"].get(k) != exp.get(k)})
mr = ev(head, minimal('(mk { choirPodcastWorker.apiKeyFile = "/etc/choir/key"; choirPodcastWorker.dnsAddresses = [ "10.1.2.3/32" "fe80::1" ]; }).config.choirPodcastWorker.fenceRules'))
check("S6 a listed resolver is accepted for port 53 only, ahead of the first reject, and a loopback one needs it",
      mr.index('ip daddr 10.1.2.3/32 meta l4proto { tcp, udp } th dport 53 accept') < mr.index("reject") and 'ip6 daddr fe80::1 meta l4proto { tcp, udp } th dport 53 accept' in mr, mr)
# S6e: an empty own-address port list must render no empty nft set (`tcp dport {  }` is a syntax error,
# the fence then never loads and feeds never starts: the service VM's defect of 2026-12-09)
EMPTY = ev(head, minimal('(mk { choirPodcastWorker.apiKeyFile = "/etc/choir/key"; choirPodcastWorker.ownAddressTcpPorts = [ ]; }).config.choirPodcastWorker.fenceRules'))
MULTI = ev(head, minimal('(mk { choirPodcastWorker.apiKeyFile = "/etc/choir/key"; choirPodcastWorker.ownAddressTcpPorts = [ 443 8443 ]; }).config.choirPodcastWorker.fenceRules'))
check("S6e no rendered fence (default, empty, two ports, with and without resolvers) has an empty set", all(re.search(r"\{\s*\}", t) is None for t in (U["rules"], EMPTY, MULTI, mr)), (EMPTY, MULTI))
check("S6e an empty own-address port list renders no lo accept line and keeps every other rule in order",
      'oifname "lo" tcp dport' not in EMPTY and EMPTY.index('oifname "lo" reject') < EMPTY.index("tcp dport { 80, 443 } accept") < EMPTY.index("th dport 53 accept") < EMPTY.rindex("reject"), EMPTY)
check("S6e two own-address ports render one set", 'oifname "lo" tcp dport { 443, 8443 } accept' in MULTI, MULTI)
rows = ev(head, minimal('map (x: x.message) (builtins.filter (x: !x.assertion) (mk { choirPodcastWorker.apiKeyFile = "/k"; networking.nftables.enable = true; }).config.assertions)'))
check("S6 a host whose nftables manager is on is refused, by our assertion only", len(rows) == 1 and "nftables manager" in rows[0], rows)
ASSERT = 'map (x: x.message) (builtins.filter (x: !x.assertion) (mk { choirPodcastWorker.apiKeyFile = "KEY"; }).config.assertions)'
for key, expect in [("/nix/store/aaaa-key", 1), ("/etc/choir/key", 0)]:
    rows = ev(head, minimal(ASSERT.replace("KEY", key)))
    check("P7 apiKeyFile %s: %d failing assertion(s), and it names apiKeyFile" % (key, expect), len(rows) == expect and (len(rows) == 0 or all("apiKeyFile" in r for r in rows)) and (expect == 0 or len(rows) > 0), rows)
none = nix(["eval", "--impure", "--raw", "--expr", minimal('(mk { }).config.systemd.services.go-choir-podcast-worker.serviceConfig.LoadCredential').replace("ROOT", head)], expect_ok=False)
check("P7 no apiKeyFile fails evaluation naming the option", none.returncode != 0 and "apiKeyFile" in none.stderr, none.stderr[-300:])

# P8: the guest is identical
GUEST = 'path:%s#nixosConfigurations.go-choir-autoputer-vm.config.system.build.toplevel.drvPath'
gh = nix(["eval", "--raw", GUEST % head]).stdout
gb = nix(["eval", "--raw", GUEST % without]).stdout
check("P8 guest system derivation identical with and without the nix change", gh == gb, (gh, gb))
dirty = subprocess.run(["git", "status", "--porcelain"], capture_output=True, text=True).stdout.strip()
if dirty:
    print("NOTE P8 digest: the tree is not committed, the guest content digest was not compared")
else:
    # What this checks is that none of the podcast worker's nix files (or its
    # service declaration in nix/choir-site.nix) appear in any computer's guest
    # content digest. Unrelated guest nix files (for example raising
    # nix/guest-release-policy.json's security_epoch) legitimately change between
    # base and HEAD and must not break this check.
    def dg_paths(rev):
        r = subprocess.run(["scripts/guest-content-digest", "--list", rev], capture_output=True, text=True, env=dict(os.environ, GOFLAGS="-mod=mod"))
        paths = [l.split("\t", 1)[1] for l in r.stdout.split("\n") if "\t" in l and l.split("\t", 1)[1].startswith("nix/")]
        return r.returncode, paths, r.stderr[-200:]
    d1 = dg_paths("HEAD")
    forbidden = {"nix/podcast-worker.nix", "nix/podcast-worker-packages.nix", "nix/podcast-worker-build.nix", "nix/choir-site.nix"}
    leaked = sorted(forbidden.intersection(d1[1]))
    check("P8 none of the podcast worker's nix files appear in the guest content digest at HEAD", d1[0] == 0 and len(d1[1]) > 0 and not leaked, (leaked, d1[2]))
absent = ev(head, 'let c = (builtins.getFlake "path:ROOT").nixosConfigurations.go-choir-autoputer-vm; in { opt = c.options ? choirPodcastWorker; unit = c.config.systemd.services ? go-choir-podcast-worker; }')
check("P8 the guest has neither the option nor the unit", absent == {"opt": False, "unit": False}, absent)

# P9: vendorHashFrom
PK = head + "/nix/podcast-worker-packages.nix"
def vh(text):
    out = nix(["eval", "--impure", "--raw", "--expr", 'let p = import %s { pkgs = (builtins.getFlake "path:%s").inputs.nixpkgs.legacyPackages.x86_64-linux; choirGo = null; }; in p.vendorHashFrom (builtins.readFile %s)' % (PK, head, text)], expect_ok=False)
    return out
good = 'commonGoArgs = {\n        vendorHash = "sha256-%s";\n        x = 1;\n      };\n' % ("A" * 43 + "=")
tmpf = os.path.join(tmp, "case.nix")
def case(text):
    open(tmpf, "w").write(text); return vh(tmpf)
r = case("# the vendorHash is computed\n" + good + "# Go's vendorHash).\n")
check("P9 one assignment after commonGoArgs yields the hash (a comment mentioning the word is not one)", r.returncode == 0 and r.stdout == "sha256-" + "A" * 43 + "=", r.stderr[-300:])
r = case("# was: vendorHash = \"sha256-" + "C" * 43 + "=\";\n" + good)
check("P9 a comment that holds a whole assignment counts as a second one and stops evaluation, loudly", r.returncode != 0 and "found 2" in r.stderr, r.stderr[-300:])
r = case("a = 1;\n")
check("P9 none: a message", r.returncode != 0 and "exactly one vendorHash assignment, found 0" in r.stderr, r.stderr[-300:])
r = case(good + good)
check("P9 two: a message", r.returncode != 0 and "found 2" in r.stderr, r.stderr[-300:])
r = case('commonGoArgs = {\n nativeBuildInputs = [];\n vendorHash = "sha256-%s";\n};\n' % ("B" * 43 + "="))
check("P9 not first in commonGoArgs: a message", r.returncode != 0 and "no longer the first attribute" in r.stderr, r.stderr[-300:])
r = nix(["eval", "--impure", "--raw", "--expr", 'let p = import %s { pkgs = (builtins.getFlake "path:%s").inputs.nixpkgs.legacyPackages.x86_64-linux; choirGo = null; }; in p.vendorHash' % (PK, head)], expect_ok=False)
flake_hash = re.search(r'commonGoArgs = \{\s*vendorHash = "(sha256-[^"]+)"', open(os.path.join(head, "flake.nix")).read()).group(1)
check("P9 the real flake.nix yields the hash it holds", r.returncode == 0 and r.stdout == flake_hash, r.stderr[-300:])

r = nix(["eval", "--impure", "--raw", "--expr", 'let p = import %s { pkgs = (builtins.getFlake "path:%s").inputs.nixpkgs.legacyPackages.x86_64-linux; choirGo = null; vendorHash = "sha256-passedin"; }; in p.vendorHash' % (PK, head)], expect_ok=False)
check("P9 a vendorHash passed in is used, and flake.nix is not read", r.returncode == 0 and r.stdout == "sha256-passedin", r.stderr[-300:])

# P10: the tstt build: the pinned commit, our patch, no -march anywhere (the runtime dispatch is the portability)
FL = 'let f = builtins.getFlake "path:ROOT"; mk = system: let p = (import ROOT/nix/podcast-worker-packages.nix { pkgs = f.inputs.nixpkgs.legacyPackages.${system}; choirGo = null; repoRoot = ROOT; }); in { patches = map toString p.tstt.patches; makeFlags = p.tstt.makeFlags; buildFlags = p.tstt.buildFlags; rev = p.tsttRev; }; in { x = mk "x86_64-linux"; a = mk "aarch64-linux"; }'
fl = ev(head, FL)
check("P10 tstt is the pinned commit plus one patch, built by make with no -march flag", fl["x"]["rev"] == "db11cbe26a9dab8fa2aa15af8bd40fcccc312a0c"
      and len(fl["x"]["patches"]) == 1 and fl["x"]["patches"][0].endswith("tstt-word-timestamps.patch") and "native" not in json.dumps(fl) and "march" not in json.dumps(fl)
      and fl["x"]["buildFlags"] == ["build/tstt"], fl)
check("P10 the patch file is in the repo and adds the word timestamps", "tstt_transcribe_words" in open(os.path.join(head, "nix/services/patches/tstt-word-timestamps.patch")).read(), "")

# P11: the worker's source set covers the services' external imports
gocheck = shutil.which("go")
if gocheck is None:
    check("P11 go is available", False, "go is not on PATH (run in the dev shell)")
else:
    flake = open(os.path.join(head, "flake.nix")).read()
    block = re.search(r"goServiceSubPackages = \[(.*?)\];", flake, re.S).group(1)
    subs = re.findall(r'"(cmd/[A-Za-z0-9._-]+)"', block)
    env = dict(os.environ, GOOS="linux", CGO_ENABLED="0", GOFLAGS="-mod=mod", GOWORK="off")
    fmt = '{{if not .Standard}}{{if .Module}}{{if not .Module.Main}}{{.ImportPath}}{{end}}{{end}}{{end}}'
    def ext(pats):
        out = subprocess.run([gocheck, "list", "-deps", "-f", fmt] + pats, capture_output=True, text=True, cwd=head, env=env)
        if out.returncode != 0:
            print(out.stderr[-1500:]); return None
        return set(x for x in out.stdout.split() if x)
    svc = ext(["./" + x for x in subs]); wk = ext(["./cmd/podcast-worker", "./cmd/podcast-feeds", "./cmd/podcast-decode", "./cmd/podcast-spoolcheck", "./internal/..."])
    check("P11 the worker's source set imports every external package the services do (%d service commands)" % len(subs),
          svc is not None and wk is not None and len(subs) > 10 and svc <= wk, sorted((svc or set()) - (wk or set()))[:10])
    check("P11 and imports none the services do not (the vendor tree is the same)", svc is not None and wk is not None and wk <= svc, sorted((wk or set()) - (svc or set()))[:10])

shutil.rmtree(tmp, ignore_errors=True)
if fails:
    print("FAILED: " + ", ".join(fails)); sys.exit(1)
print("test-podcast-worker-eval: ok")
