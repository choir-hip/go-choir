#!/usr/bin/env python3
# FAILURE LIST (written before nix/podcast-worker.nix; each fails on origin/main,
# where the module, the unit and the options do not exist; the second round,
# after review, added A1-A3, P2b, P9-P11 and tightened P1, P4, P5, P7). Evaluation only;
# nothing is built or started, and the worker and parakeet-cli are NOT compiled
# here (no Linux builder).
#
#   scripts/test-podcast-worker-eval.py            (BASE=<ref> to compare against another base)
#
# On Node B (go-choir-b):
#   P1 the unit go-choir-podcast-worker exists, wanted by multi-user.target, and its
#      WHOLE serviceConfig is the expected one (every key and value, ExecStart aside)
#   A1 activation: a deploy's switch waits for start jobs and fails on a failed job.
#      The unit is Type=simple with no ExecStartPre, ExecStartPost, ExecCondition or
#      TimeoutStartSec, so its start job is done when the process exists; the key
#      file's absence is a ConditionPathExists (a skipped job, not a failed one) with
#      a path unit that starts it when the file appears; there is no start limit and
#      the restart is 300 s; a CPU check exits 78, which is not restarted
#   A2 the model fetch lives in the start script (not in a pre-start job) with curl's
#      connect, speed and overall limits, and removes a partial file on any exit
#   A3 no AF_UNIX on Node B (no systemd-resolved there), the deny list holds no host
#      address, and the uplink is the only interface (RestrictNetworkInterfaces)
#   P2 ExecStart is `podcast-worker serve` with the server, the credential path (%d/...),
#      the feeds, ffmpeg, parakeet-cli, both model files, threads 4, min-free 60 and a
#      work directory that is a SUBDIRECTORY of the state directory (match state and
#      fingerprint tracks are in the parent: the state directory itself)
#   P3 the key is a LoadCredential of the host file; no secret path is in the store;
#      the unit hides the host secrets directory from itself (the credential is read
#      by systemd before the sandbox)
#   P4 the pre-start step fetches both models by SHA-256 from one pinned Hub revision
#      and deletes a mismatch (checked in the script text)
#   P5 Node B's other units are unchanged: the unit names differ by exactly the new
#      service and its path unit, and every pre-existing unit's text (or, where it has
#      none, its derivation) is the same as on the base; every etc entry's text or
#      source and every user's fields are the same; every assertion of go-choir-b holds
#      and its system derivation evaluates
# On a minimal NixOS configuration of its own (not Node B, not home):
#   P6 the module evaluates, gives the same unit, and dnsAddresses becomes IPAddressAllow
#   P7 an apiKeyFile in the Nix store is refused by the assertion whose message names
#      apiKeyFile (and a good one passes it); no apiKeyFile fails evaluation naming the
#      option
# The guests:
#   P8 go-choir-autoputer-vm's system derivation is IDENTICAL to the base's (git-free
#      copies of both trees), and it has no choirPodcastWorker option and no such unit
#      (the narrow proof that the digest-excluded files are not in the guest; the
#      general closure check is lane svc-digest's and supersedes it)
# The packages:
#   P9 vendorHashFrom: exactly one assignment, first attribute of commonGoArgs; none,
#      two, a moved one and a comment-only mention each stop evaluation with a message;
#      and the real flake.nix yields the hash it holds
#   P10 the x86 instruction flags are on x86_64 only and absent on aarch64
#   P11 every external package a service command imports is imported by the worker's
#      source set (internal/ and cmd/podcast-worker), so the vendor tree is the same
#      (needs go; a missing go is a failure, not a skip)
import json, os, re, shlex, shutil, subprocess, sys, tempfile

repo = subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip()
os.chdir(repo)
if shutil.which("nix") is None:
    # The same as scripts/test-home-instruction-eval.sh and the other nix
    # gates: a visible skip with status 0 (scripts/gates names them "needs nix").
    print("SKIP: nix is not installed; the podcast worker evaluation test did NOT run", file=sys.stderr); sys.exit(0)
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
# "without": this tree with the change's nix removed (node-b.nix as on the base, the
# three new files gone). Go source changes of the same commit alter every Go-built
# unit and the guest image's derivation (the services build from all of internal/),
# so the nix change is compared against the SAME tree without it, not against the base.
without = os.path.join(tmp, "without")
shutil.copytree(head, without)
for f in ("podcast-worker.nix", "podcast-worker-packages.nix", "podcast-worker-build.nix"):
    os.remove(os.path.join(without, "nix", f))
shutil.copy(os.path.join(base, "nix", "node-b.nix"), os.path.join(without, "nix", "node-b.nix"))

NAME = "go-choir-podcast-worker"
STATE = "/var/lib/go-choir-podcast-worker"
UNIT = r"""
let c = (builtins.getFlake "path:ROOT").nixosConfigurations.go-choir-b.config; v = c.systemd.services.go-choir-podcast-worker; in {
  sc = builtins.removeAttrs v.serviceConfig [ "ExecStart" ]; w = v.wantedBy; sl = v.startLimitIntervalSec; path = map toString v.path;
  script = v.serviceConfig.ExecStart.text; ec = c.choirPodcastWorker; cond = v.unitConfig;
  pathUnit = { w = c.systemd.paths.go-choir-podcast-worker.wantedBy; p = c.systemd.paths.go-choir-podcast-worker.pathConfig; };
}"""
u = ev(head, UNIT)
sc = u["sc"]
want = {
    "Type": "simple", "DynamicUser": True, "StateDirectory": NAME, "StateDirectoryMode": "0700", "WorkingDirectory": STATE,
    "LoadCredential": "podcast-api-key:/var/lib/go-choir/secrets/podcast-worker-api-key",
    "Restart": "on-failure", "RestartSec": 300, "RestartPreventExitStatus": 78, "TimeoutStopSec": 30,
    "Nice": 19, "IOSchedulingClass": "idle", "CPUWeight": 1, "IOWeight": 1, "MemoryHigh": "1700M", "MemoryMax": "2G",
    "OOMScoreAdjust": 500, "LimitFSIZE": "1G", "TasksMax": 512,
    "ProtectSystem": "strict", "ProtectHome": True, "PrivateTmp": True, "PrivateDevices": True, "NoNewPrivileges": True,
    "ProtectKernelModules": True, "ProtectKernelTunables": True, "ProtectKernelLogs": True, "ProtectControlGroups": True,
    "ProtectClock": True, "ProtectHostname": True, "ProtectProc": "invisible",
    "LockPersonality": True, "RestrictNamespaces": True, "RestrictRealtime": True, "RestrictSUIDSGID": True, "RemoveIPC": True,
    "UMask": "0077", "CapabilityBoundingSet": "", "AmbientCapabilities": "", "SystemCallArchitectures": "native",
    "SystemCallFilter": ["@system-service", "~@privileged", "~@mount", "~@debug"], "SystemCallErrorNumber": "EPERM",
    "RestrictAddressFamilies": ["AF_INET", "AF_INET6"],
    "RestrictNetworkInterfaces": ["eno1"],
    "IPAddressDeny": ["localhost", "link-local", "multicast", "0.0.0.0/8", "::/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "fc00::/7"],
    "IPAddressAllow": [],
    "InaccessiblePaths": ["-/var/lib/go-choir/secrets", "-/var/lib/go-choir/unit-env"],
}
check("P1 the whole serviceConfig is the expected one", sc == want, {k: (sc.get(k), want.get(k)) for k in set(sc) | set(want) if sc.get(k) != want.get(k)})
check("P1 wanted by multi-user.target", u["w"] == ["multi-user.target"], u["w"])
check("P1 ionice is on PATH", any("util-linux" in p for p in u["path"]), u["path"])

# A1: what the start job waits for
forbidden = {"ExecStartPre", "ExecStartPost", "ExecCondition", "TimeoutStartSec", "TimeoutSec", "WatchdogSec"}
check("A1 no pre-start, post-start, condition command or start timeout (Type=simple: the job is done at exec)", not (forbidden & set(sc)) and sc["Type"] == "simple", forbidden & set(sc))
check("A1 a missing key is a skipped start, and a path unit starts it when it appears",
      u["cond"].get("ConditionPathExists") == "/var/lib/go-choir/secrets/podcast-worker-api-key"
      and u["pathUnit"] == {"w": ["multi-user.target"], "p": {"PathExists": "/var/lib/go-choir/secrets/podcast-worker-api-key"}}, (u["cond"], u["pathUnit"]))
check("A1 no start limit, so the unit never ends up failed", u["sl"] == 0, u["sl"])

script = u["script"]
m = re.search(r"^exec (.*)\Z", script, re.S | re.M)
tok = shlex.split(m.group(1).replace("\\\n", " ")) if m else []
def flag(f): return tok[tok.index(f) + 1] if f in tok else None
check("P2 serve command", bool(tok) and tok[0].endswith("/bin/podcast-worker") and tok[1] == "serve", tok[:2])
check("P2 server and credential", flag("--server") == "https://choir.news" and flag("--api-key-file") == "$CREDENTIALS_DIRECTORY/podcast-api-key", tok)
check("P2 ffmpeg and parakeet-cli by flag", flag("--ffmpeg").endswith("-bin/bin/ffmpeg") and flag("--parakeet").endswith("/bin/parakeet-cli"), tok)
check("P2 models", flag("--model") == STATE + "/models/tdt_ctc-110m-q8_0.gguf" and flag("--vad-model") == STATE + "/models/silero-vad-f16.gguf", tok)
check("P2 threads and floor", flag("--threads") == "4" and flag("--min-free-gb") == "60", tok)
wd = flag("--work-dir")
check("P2 work dir is a subdirectory of the state dir", wd == STATE + "/work" and os.path.dirname(wd) == STATE, wd)
check("P2 match state and tracks beside the work dir", flag("--match-state") == STATE + "/match-state.json" and flag("--track-dir") == STATE + "/fp-tracks", tok)
check("P2 feeds file is in the store, not a secret", flag("--feeds").startswith("/nix/store/") and flag("--feeds").endswith("podcast-feeds.json"), tok)
check("P2b the server argument is quoted in the script", "serve --server https://choir.news " in script or "serve --server 'https://choir.news'" in script, script[-600:])

check("P3 key by LoadCredential of the host file, outside the store", "/nix/store" not in sc["LoadCredential"] and u["ec"]["apiKeyFile"] == "/var/lib/go-choir/secrets/podcast-worker-api-key", u["ec"])
check("P3 the host secrets directory is hidden from the unit", "-/var/lib/go-choir/secrets" in sc["InaccessiblePaths"], sc["InaccessiblePaths"])

# P4 / A2: the fetch, precisely
hub = "https://huggingface.co/mudler/parakeet-cpp-gguf/resolve/07a08a3a405d20c5434b9a1442f6e6cf571f57ad/"
check("P4 both models by SHA-256 at the pinned revision",
      all(x in script for x in ["614feee3a990cf0e672b0314f4da0c80ae8da9094507f5ccb7c42e43b5fc5a12", "8160489282352accc0e95925c2f6bf3d76fb8f7bccdce5c7e46808cb15e8443c", hub + "tdt_ctc-110m-q8_0.gguf", hub + "silero-vad-f16.gguf"]), script[:300])
check("P4 a mismatch deletes the file and fails",
      re.search(r'if \[ "\$got" != "\$want" \]; then\n[^\n]*sha256 mismatch[^\n]*\n\s*rm -f "\$f\.part"\n\s*exit 1\n\s*fi', script) is not None, script)
check("A2 curl has connect, speed and overall limits",
      all(x in script for x in ["--connect-timeout 30", "--speed-limit 10240", "--speed-time 60", "--max-time 3600"]), script)
check("A2 a partial file is removed on any exit", "trap 'rm -f " + STATE + "/models/*.part' EXIT" in script and "exit 143" in script, script)
check("A1 the AVX2 check exits 78 with a clear line", all(x in script for x in ["for flag in avx2 fma f16c bmi2", "exit 78", "this CPU lacks"]), script[:900])
check("A3 no AF_UNIX on Node B and no host address in the deny list",
      "AF_UNIX" not in sc["RestrictAddressFamilies"] and not any(re.match(r"^\d+\.\d+\.\d+\.\d+/(?!8$|12$|16$|10$)", r) for r in sc["IPAddressDeny"]), sc)

# P5: Node B's other units, etc, users, assertions
UNITS = r"""
let c = (builtins.getFlake "path:ROOT").nixosConfigurations.go-choir-b.config; in {
  units = builtins.mapAttrs (n: x: if x.text != null then x.text else x.unit.drvPath) c.systemd.units;
  etc = builtins.mapAttrs (n: x: if x.text != null then x.text else builtins.unsafeDiscardStringContext (toString x.source)) c.environment.etc;
  users = builtins.mapAttrs (n: x: { inherit (x) uid group isSystemUser home extraGroups description; shell = toString x.shell; }) c.users.users;
  assertions = map (x: x.assertion) c.assertions;
  toplevel = c.system.build.toplevel.drvPath;
}"""
hu, bu = ev(head, UNITS), ev(without, UNITS)
added = sorted(set(hu["units"]) - set(bu["units"])); removed = sorted(set(bu["units"]) - set(hu["units"]))
changed = sorted(n for n in set(bu["units"]) & set(hu["units"]) if bu["units"][n] != hu["units"][n])
check("P5 unit names differ by exactly the new service and its path unit", added == [NAME + ".path", NAME + ".service"] and not removed, (added, removed))
check("P5 no pre-existing unit changed", not changed, changed)
# systemd/system is the directory of every unit file: it differs by the new units and nothing else (the unit comparison above)
etc_changed = sorted(n for n in set(hu["etc"]) | set(bu["etc"]) if n != "systemd/system" and hu["etc"].get(n) != bu["etc"].get(n))
check("P5 every other etc entry's content is the same", not etc_changed and "systemd/system" in hu["etc"], etc_changed)
check("P5 every user's fields are the same", hu["users"] == bu["users"], [n for n in set(hu["users"]) | set(bu["users"]) if hu["users"].get(n) != bu["users"].get(n)])
check("P5 every assertion of go-choir-b holds and its system derivation evaluates", all(hu["assertions"]) and hu["toplevel"].endswith(".drv") and hu["toplevel"] != bu["toplevel"], (hu["assertions"], hu["toplevel"]))

# P6, P7: a minimal NixOS configuration of its own
MIN = r"""
let f = builtins.getFlake "path:ROOT"; nixpkgs = f.inputs.nixpkgs;
  mk = extra: nixpkgs.lib.nixosSystem { system = "x86_64-linux";
    specialArgs = { choirGo = f.packages.x86_64-linux.choir-go; };
    modules = [ ROOT_MODULE { boot.loader.grub.enable = false; fileSystems."/" = { device = "x"; fsType = "ext4"; }; system.stateVersion = "25.05"; } extra ]; };
in EXPR"""
def minimal(expr, root=head):
    return MIN.replace("ROOT_MODULE", root + "/nix/podcast-worker.nix").replace("EXPR", expr)
mexpr = 'let c = (mk { choirPodcastWorker.apiKeyFile = "/etc/choir/key"; choirPodcastWorker.dnsAddresses = [ "10.1.2.3/32" ]; }).config; in { sc = builtins.removeAttrs c.systemd.services.go-choir-podcast-worker.serviceConfig [ "ExecStart" ]; cond = c.systemd.services.go-choir-podcast-worker.unitConfig; }'
m = ev(head, minimal(mexpr))
exp = dict(want)
exp["LoadCredential"] = "podcast-api-key:/etc/choir/key"; exp["IPAddressAllow"] = ["10.1.2.3/32"]; del exp["RestrictNetworkInterfaces"]
check("P6 a minimal configuration gets the same unit (whole serviceConfig, its own key path, its resolver, no interface restriction)", m["sc"] == exp and m["cond"]["ConditionPathExists"] == "/etc/choir/key",
      {k: (m["sc"].get(k), exp.get(k)) for k in set(m["sc"]) | set(exp) if m["sc"].get(k) != exp.get(k)})
ASSERT = 'map (x: x.message) (builtins.filter (x: !x.assertion) (mk { choirPodcastWorker.apiKeyFile = "KEY"; }).config.assertions)'
for key, expect in [("/nix/store/aaaa-key", 1), ("/etc/choir/key", 0)]:
    rows = ev(head, minimal(ASSERT.replace("KEY", key)))
    check("P7 apiKeyFile %s: %d failing assertion(s), and it names apiKeyFile" % (key, expect), len(rows) == expect and all("apiKeyFile" in r for r in rows), rows)
none = nix(["eval", "--impure", "--raw", "--expr", minimal('(mk { }).config.systemd.services.go-choir-podcast-worker.serviceConfig.LoadCredential').replace("ROOT", head)], expect_ok=False)
check("P7 no apiKeyFile fails evaluation naming the option", none.returncode != 0 and "apiKeyFile" in none.stderr, none.stderr[-300:])
rows = ev(head, minimal('map (x: x.message) (builtins.filter (x: !x.assertion) (mk { choirPodcastWorker.apiKeyFile = "/k"; choirPodcastWorker.networkInterfaces = [ "eth0" ]; choirPodcastWorker.dnsAddresses = [ "127.0.0.53/32" ]; }).config.assertions)'))
check("P7 a loopback resolver under an interface restriction without lo is refused, by our assertion only", len(rows) == 1 and "loopback resolver" in rows[0], rows)

# P8: the guest is identical
GUEST = 'path:%s#nixosConfigurations.go-choir-autoputer-vm.config.system.build.toplevel.drvPath'
gh = nix(["eval", "--raw", GUEST % head]).stdout
gb = nix(["eval", "--raw", GUEST % without]).stdout
check("P8 guest system derivation identical with and without the nix change", gh == gb, (gh, gb))
dirty = subprocess.run(["git", "status", "--porcelain"], capture_output=True, text=True).stdout.strip()
if dirty:
    print("NOTE P8 digest: the tree is not committed, the guest content digest was not compared")
else:
    dg = lambda rev: subprocess.run(["scripts/guest-content-digest", rev], capture_output=True, text=True, env=dict(os.environ, GOFLAGS="-mod=mod"))
    d1, d0 = dg("HEAD"), dg(base_ref)
    check("P8 the guest content digest of HEAD equals the base's (no computer is refreshed)", d1.returncode == 0 and d1.stdout == d0.stdout, (d1.stdout, d0.stdout, d1.stderr[-200:]))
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
r = case("a = 1;\n")
check("P9 none: a message", r.returncode != 0 and "exactly one vendorHash assignment, found 0" in r.stderr, r.stderr[-300:])
r = case(good + good)
check("P9 two: a message", r.returncode != 0 and "found 2" in r.stderr, r.stderr[-300:])
r = case('commonGoArgs = {\n nativeBuildInputs = [];\n vendorHash = "sha256-%s";\n};\n' % ("B" * 43 + "="))
check("P9 not first in commonGoArgs: a message", r.returncode != 0 and "no longer the first attribute" in r.stderr, r.stderr[-300:])
r = nix(["eval", "--impure", "--raw", "--expr", 'let p = import %s { pkgs = (builtins.getFlake "path:%s").inputs.nixpkgs.legacyPackages.x86_64-linux; choirGo = null; }; in p.vendorHash' % (PK, head)], expect_ok=False)
flake_hash = re.search(r'commonGoArgs = \{\s*vendorHash = "(sha256-[^"]+)"', open(os.path.join(head, "flake.nix")).read()).group(1)
check("P9 the real flake.nix yields the hash it holds", r.returncode == 0 and r.stdout == flake_hash, r.stderr[-300:])

# P10: the x86 flags
FL = 'let f = builtins.getFlake "path:ROOT"; mk = system: (import ROOT/nix/podcast-worker-packages.nix { pkgs = f.inputs.nixpkgs.legacyPackages.${system}; choirGo = null; repoRoot = ROOT; }).parakeet.cmakeFlags; in { x = mk "x86_64-linux"; a = mk "aarch64-linux"; }'
fl = ev(head, FL)
check("P10 AVX2 on x86_64 only, native off on both", "-DGGML_AVX2=ON" in fl["x"] and "-DGGML_AVX512=OFF" in fl["x"] and "-DGGML_NATIVE=OFF" in fl["x"]
      and not any("AVX" in x or "FMA" in x or "BMI2" in x or "F16C" in x or "SSE42" in x for x in fl["a"]) and "-DGGML_NATIVE=OFF" in fl["a"], fl)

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
    svc = ext(["./" + x for x in subs]); wk = ext(["./cmd/podcast-worker", "./internal/..."])
    check("P11 the worker's source set imports every external package the services do (%d service commands)" % len(subs),
          svc is not None and wk is not None and len(subs) > 10 and svc <= wk, sorted((svc or set()) - (wk or set()))[:10])

shutil.rmtree(tmp, ignore_errors=True)
if fails:
    print("FAILED: " + ", ".join(fails)); sys.exit(1)
print("test-podcast-worker-eval: ok")
