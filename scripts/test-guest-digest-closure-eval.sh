#!/usr/bin/env python3
# The guest content digest leaves out host-only nix files (scripts/guest-content-digest,
# the `excluded` lists). A file left out must be read by NO computer-guest closure, or a
# change to it would leave a computer on old code while the deploy says nothing moved.
# This proves it by evaluation, not by grep: a dynamic import is invisible to grep.
#
#   scripts/test-guest-digest-closure-eval.sh [REV]       (default HEAD; needs nix and git)
#   scripts/test-guest-digest-closure-eval.sh --selftest   the test must be able to fail
#
# It fails (exit 1) without nix, like scripts/test-home-role-eval.py: a check that did not
# run proves nothing. (test-home-instruction-eval.sh and test-site-seam-eval.sh still skip.)
#
# The guest set is DERIVED from the flake, never listed here:
#   - every nixosConfigurations.* that is not in HOSTS is a computer guest, so a new
#     configuration is a guest by default and must be classified here to leave the proof;
#   - every packages.<system>.guest-* output (images, store layers, kernel, release.json).
# HOSTS and SERVICE_GUESTS are asserted against the flake (a name that is gone fails).
# A SERVICE guest is a service VM configuration: it imports the excluded service files BY
# DESIGN, and its refresh is NOT the computer digest's job (the site's ceiling names its
# image and home's service supervisor restarts it, plan I0.6/I0.7; neither exists yet).
# There is none today.
#
# FAILURE LIST (written before the change; each failed on origin/main):
#   F1 the digest script does not exclude nix/services/ (any depth), nix/service-guest.nix,
#      nix/service-images.nix, nix/choir-site*.nix or nix/site-tunnel-rules.sh
#   F3 a file the digest excludes is read by a computer guest: every excluded file under nix/
#      (tracked ones, and fixtures for the service files) is replaced by one that throws
#      (.nix) or by other bytes, and separately REMOVED; the drvPath of each guest output
#      must not move. This covers conditional and pathExists reads on the paths evaluated.
#   F4 a computer guest configuration imports an excluded path (its module graph, from
#      the evaluation).
#   F5 the derivation closure of each guest output (nix path-info -r --derivation) holds
#      no store path copied from an excluded file (a path interpolation copies a file under
#      its own name). Narrower than F3 (renamed copies and plain inputSrcs are not seen);
#      F3 is the real check.
#   S  --selftest: inject paths the guests really read; the run must then show, with zero
#      errors in the base and graph evaluations, an F3 failure naming the injected path on
#      every guest output and an F4 failure naming the injected module.
import json, os, re, shutil, subprocess, sys, tempfile

selftest = "--selftest" in sys.argv
args = [a for a in sys.argv[1:] if not a.startswith("--")]
rev = args[0] if args else "HEAD"
repo = subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip()
os.chdir(repo)
if shutil.which("nix") is None:
    print("FAIL: nix is not installed; no check ran"); sys.exit(1)

HOSTS = ["go-choir-b"]          # nixosConfigurations that are hosts, not computer guests
SERVICE_GUESTS = []             # service VM configurations (none yet); see the header
# The path a selftest injects into the excluded set: every guest output evaluates it.
INJECT = ["nix/autoputer-vm.nix"]

tmp = tempfile.mkdtemp(prefix="guest-digest-closure.")
failures = []   # (code, text)
def fail(code, msg):
    failures.append((code, msg)); print(f"FAIL {code}: {msg}")

def extract(dst):
    os.makedirs(dst)
    tar = subprocess.Popen(["git", "archive", rev], stdout=subprocess.PIPE)
    subprocess.check_call(["tar", "-x", "-C", dst], stdin=tar.stdout); tar.wait()
    assert tar.returncode == 0

# Fixtures for what does not exist yet: the service definition directory and its files.
FIXTURES = ["nix/services/fixture.nix", "nix/services/sub/deeper.nix", "nix/service-images.nix", "nix/service-guest.nix", "nix/choir-site-fixture.nix"]
REQUIRED = FIXTURES + ["nix/choir-site.nix", "nix/choir-site-seam.nix", "nix/choir-site-pins.nix", "nix/choir-site-tools.nix", "nix/site-tunnel-rules.sh", "nix/tunnel-handshake-check.sh", "nix/builder-jit.nix", "nix/builder-jit-package.nix"]

def nix_json(root, attr, apply=None):
    cmd = ["nix", "eval", "--json", f"path:{root}#{attr}"] + (["--apply", apply] if apply else [])
    r = subprocess.run(cmd, capture_output=True, text=True)
    if r.returncode != 0:
        raise RuntimeError(f"{attr}: {r.stderr.strip()[-200:]}")
    return json.loads(r.stdout)

try:
    # 1. the paths the REAL digest script (as of REV) leaves out: run it in a scratch repo
    #    holding every tracked nix/ file of REV plus the fixtures
    tracked = [p for p in subprocess.check_output(["git", "ls-tree", "-r", "--name-only", rev, "nix"], text=True).split("\n") if p]
    cand = sorted(set(tracked) | set(FIXTURES))
    scratch = f"{tmp}/digest-repo"
    os.makedirs(f"{scratch}/scripts")
    with open(f"{scratch}/scripts/guest-content-digest", "w") as f:
        f.write(subprocess.check_output(["git", "show", f"{rev}:scripts/guest-content-digest"], text=True))
    os.chmod(f"{scratch}/scripts/guest-content-digest", 0o755)
    for p in cand:
        os.makedirs(os.path.dirname(f"{scratch}/{p}"), exist_ok=True)
        open(f"{scratch}/{p}", "w").write("x\n")
    for p in ("go.mod", "go.sum", "flake.nix", "flake.lock"):
        open(f"{scratch}/{p}", "w").write("x\n")
    g = lambda *a: subprocess.check_output(["git", "-c", "user.name=t", "-c", "user.email=t@t", *a], cwd=scratch, text=True, stderr=subprocess.DEVNULL)
    g("init", "-q"); g("add", "-A"); g("commit", "-q", "-m", "t")
    listed = subprocess.check_output(["scripts/guest-content-digest", "--list", "HEAD"], cwd=scratch, env=dict(os.environ, GUEST_DIGEST_DIRS="go.mod"), text=True)
    included = {l.split("\t", 1)[1] for l in listed.split("\n") if "\t" in l}
    excluded = [p for p in cand if p not in included]
    for p in REQUIRED:
        if p not in excluded:
            fail("F1", f"the digest does not leave out {p}")
    injected = INJECT if selftest else []
    excluded += [p for p in injected if p not in excluded]
    print(f"excluded from the digest ({len(excluded)} nix paths): " + " ".join(excluded))
    poisoned = sorted(set(excluded) | set(REQUIRED))

    # 2. three git-free copies: the revision; every excluded path poisoned (a throw or other
    #    bytes); every excluded path removed
    base, mut, rm = f"{tmp}/base", f"{tmp}/mutated", f"{tmp}/removed"
    for d in (base, mut, rm):
        extract(d)
    for p in poisoned:
        f = f"{mut}/{p}"
        os.makedirs(os.path.dirname(f), exist_ok=True)
        open(f, "w").write(('throw "excluded-file-imported: %s"\n' % p) if p.endswith(".nix") else "poisoned by test-guest-digest-closure-eval\n")
        if os.path.exists(f"{rm}/{p}"):
            os.remove(f"{rm}/{p}")

    # 3. the guest set, from the flake
    configs = nix_json(base, "nixosConfigurations", "builtins.attrNames")
    pk = nix_json(base, "packages", 'p: builtins.mapAttrs (s: v: builtins.filter (n: builtins.substring 0 6 n == "guest-") (builtins.attrNames v)) p')
    for n in HOSTS + SERVICE_GUESTS:
        if n not in configs:
            fail("CLASS", f"{n} is classified here but is not a nixosConfiguration of the flake")
    guest_cfgs = [c for c in configs if c not in HOSTS and c not in SERVICE_GUESTS]
    print("hosts: " + " ".join(HOSTS) + " | service guests: " + (" ".join(SERVICE_GUESTS) or "(none)") + " | computer guests: " + " ".join(guest_cfgs))
    targets = {}
    for c in guest_cfgs:
        targets[c] = f"nixosConfigurations.{c}.config.system.build.toplevel.drvPath"
    for s, names in pk.items():
        for n in names:
            targets[f"{s}.{n}"] = f"packages.{s}.{n}.drvPath"
    if not guest_cfgs:
        fail("CLASS", "no computer guest configuration found in the flake")

    def drv(root, attr):
        r = subprocess.run(["nix", "eval", "--raw", f"path:{root}#{attr}"], capture_output=True, text=True)
        return ("OK", r.stdout.strip()) if r.returncode == 0 else ("ERR", r.stderr)

    hint = ("; if this is a service VM guest, add it to SERVICE_GUESTS in scripts/test-guest-digest-closure-eval.sh "
            "(its refresh is then the service supervisor's job, not the computer digest's)")
    def check(item):
        name, attr = item
        out = []   # (code or "ok", text)
        k, a = drv(base, attr)
        if k == "ERR":
            return [("BASE", f"{name}: the unmodified tree does not evaluate: {a.strip()[-160:]}")]
        hits = []
        for label, root in (("mutated", mut), ("removed", rm)):
            k2, b = drv(root, attr)
            if k2 == "ERR":
                named = sorted(set(re.findall(r"excluded-file-imported: (\S+?)\"?\s", b + " ")))
                hits.append(f"{label}: eval error" + (f" naming {named}" if named else f" ({b.strip()[-120:]})"))
            elif b != a:
                hits.append(f"{label}: drvPath moved")
        if hits:
            return [("F3", f"{name}: a poisoned or removed excluded file reaches this guest ({'; '.join(hits)}){hint}")]
        out.append(("ok", f"F3 {name}: drvPath identical with every excluded file mutated and removed"))
        names = {os.path.basename(p) for p in poisoned} | {"services"}
        r = subprocess.run(["nix", "path-info", "--derivation", "-r", a], capture_output=True, text=True)
        hit = [l for l in r.stdout.split() if re.sub(r"^/nix/store/[0-9a-z]{32}-", "", l) in names]
        if r.returncode != 0:
            out.append(("F5", f"{name}: the derivation closure cannot be listed"))
        elif hit:
            out.append(("F5", f"{name}: the derivation closure holds a copy of an excluded file: {hit}{hint}"))
        return out

    from concurrent.futures import ThreadPoolExecutor
    with ThreadPoolExecutor(max_workers=8) as pool:
        for res in pool.map(check, targets.items()):
            for code, text in res:
                if code == "ok":
                    print("ok " + text)
                else:
                    fail(code, text)

    # 4. the module files each computer guest configuration imports, from its own graph
    for c in guest_cfgs:
        try:
            graph = nix_json(base, f"nixosConfigurations.{c}.graph")
        except RuntimeError as e:
            fail("GRAPH", f"{c}: the module graph does not evaluate: {e}"); continue
        seen = set()
        def walk(nodes):
            for n in nodes:
                seen.add(n["file"]); walk(n.get("imports", []))
        walk(graph)
        # a repository module sits at <store>-source/nix/<file> and the file exists in our copy
        mine = sorted({m.group(1) for f in seen for m in [re.match(r"/nix/store/[^/]+-source/(nix/.+)$", f)]
                       if m and os.path.exists(f"{base}/{m.group(1)}")})
        print(f"repository modules imported by {c}: " + " ".join(mine))
        if not mine:
            fail("GRAPH", f"{c}: the module graph lists no repository module (the listing is broken)")
        for p in mine:
            if p in excluded:
                fail("F4", f"{c} imports {p}, which the digest leaves out{hint}")
        if not [1 for code, _ in failures if code == "F4"]:
            print(f"ok F4 {c}: no excluded path is in its module graph")
finally:
    shutil.rmtree(tmp, ignore_errors=True)

if selftest:
    errs = [m for c, m in failures if c in ("BASE", "GRAPH", "CLASS", "F1")]
    problems = [f"unexpected error: {m}" for m in errs]
    f3 = [m for c, m in failures if c == "F3"]
    f4 = [m for c, m in failures if c == "F4"]
    for name in targets:
        if not [m for m in f3 if m.startswith(name + ":") and any(p in m for p in INJECT)]:
            problems.append(f"no F3 failure on {name} naming an injected path")
    if not [m for m in f4 if "nix/autoputer-vm.nix" in m]:
        problems.append("no F4 failure naming nix/autoputer-vm.nix")
    if problems:
        print("SELFTEST FAILED: " + "; ".join(problems)); sys.exit(1)
    print("selftest ok: F3 failed naming the injected path on every guest output, and F4 failed naming the injected module"); sys.exit(0)
if failures:
    sys.exit(1)
print("test-guest-digest-closure-eval: ok")
