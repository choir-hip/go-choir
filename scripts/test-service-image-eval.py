#!/usr/bin/env python3
# Station S4: what the service images and the choirSite.services options
# change in the evaluated systems, and what they must not. Evaluation only;
# nothing is built (an Apple silicon Mac cannot build x86_64-linux).
#
#   scripts/test-service-image-eval.py [BASE_REF]      (BASE_REF is no longer used by any check; kept so callers may pass one)
#
# Failure list (S4 of docs/design/service-vm-build-plan-2026-12-06.md),
# written before the nix:
#   E1, E2 (deleted 2026-12-07: they compared with BASE_REF, the proof of the landing that
#       introduced the module, and failed for every later Go or flake change). E1 (the guest
#       derivations move) is test-state-paths-eval.py S5, which also covers .#guest-image.
#       E2 (flake.nix or flake.lock edited) had no absolute form; E4 below still proves two
#       host nixpkgs give one image id, and a flake edit is read in the diff.
#   E3  the service image's drvPath moves with a docs-only change or with an
#       unrelated Go change (an unrelated commit would give a new release id)
#   E4  two evaluations with different HOST nixpkgs give two image ids (Node A
#       and Node B would disagree about one commit)
#   E5  (absolute, about HEAD) the host go-choir-b lacks the service-releases tmpfiles rule
#       exactly once, vmctl's read-only path for it, the catalog etc file, or carries
#       a site-only activation snippet or retention unit
#   E6  the rendered catalog or ceiling does not carry what the Go decoders
#       require (internal/servicecontract), or home's image id is not the one
#       the site's ceiling names
#   E7  the image is not what the launch checks: the kernel of nix/kernel-security-floor, erofs store
#       disk, no interface, no launch-owned or choir.* kernel argument, a
#       service.json naming the service, the health unit bound to the workload
#   E10 home's toplevel references a service image it never runs (the catalog names its id), or the site's does not
#   E9  a service on a home host, a size above its ceiling, a bad name or a missing image file is not refused; the
#       checked-in fixtures the Go tests read differ from what nix renders
#   E11 (K6 S1, 2026-12-08) the host modules declare the probe: go-choir-b's catalog names it, a
#       site stand-in's ceiling names it with the same image id, home's vmctl is told where its catalog
#       is (VMCTL_SERVICE_CATALOG, which nothing set, so home read an empty catalog) and a site's is not
#   E11r (revision 7, station R7) a declaration with a reach and a secret renders the reach into
#       both home's catalog row and the site's ceiling (sorted, unique, only what is asked) and the
#       secret NAME into the ceiling only; a declaration with neither renders no reach and no secrets
#       key in the ceiling (byte for byte the file it was) and `reach: {}` in the catalog
#   E12 (W2) the host carries the 0700 service-secrets directory and vmctl reads it read-only; a service
#       that names secrets mounts CHOIR_SVCSEC read-only (nodev,nosuid,noexec) at /run/choir-secrets mode
#       0700 and its health responder is given the names; one that names none mounts and is told nothing
#   W3-1 (station W3, design 8) the worker image's OUTPUT path (never its .drv: the vendor derivation is
#       a fixed-output input, so the .drv moves with every Go commit) is equal across a docs-only change and
#       across a Go change outside the listed directories, and DIFFERS across a change inside one (the test
#       can fail); two host nixpkgs cannot matter (service-images.nix reads no host input) and E4 shows it
#   W3-2 the gate scripts/check-service-worker-image-inputs (its own --selftest in scripts/gates)
#   W3-3 flake.nix, nix/podcast-worker.nix and the autoputer guest are unchanged: the guest content digest
#       (scripts/guest-content-digest, compared in the change entry) and test-state-paths-eval.py S5
#   W3-4 evaluation of the worker guest: feeds has LoadCredential from /run/choir-secrets and decode has none
#       and no network, /var/lib is the bind mount of the data disk, public nameservers and no resolved,
#       every assertion holds, the secrets mount and the health responder's names are those of probe's
#       option, the workload is the decode unit, the users have fixed ids
#   W3-5, W3-6 deployed proof only (boot with loop and nf_tables and the CPU flags; a kill during an
#       episode): scripts/proofs/service-worker.sh of station W4. Not covered here.
#   E14 (K6 W4 part 2) the host modules declare the podcast worker beside the probe, from the one declaration:
#       (a) home's catalog and Node A's ceiling (the three-file stand-in, which imports no host module) each name
#           podcast-worker exactly once with ONE image id, the one nix/service-images.nix computes for it;
#       (b) the sizes are the design's (6 vCPU max 6, 4608 MiB max 5120, 8 GiB max 8; scaled 2026-12-17 for 5 tstt jobs
#           and 200+ feeds, from owner ruling R16's 4 vCPU / 3072 MiB), the reach is dns and
#           public tcp 80 and 443 in both files, cache, running, port 8085;
#       (c) the secret NAME podcast-api-key is in the ceiling only and no value, path or key-shaped text is in
#           either file; the probe's row and entry are byte for byte what they were (no reach, no secrets);
#       (d) a third host (a site that is not node-a) renders a ceiling with no service, and home's catalog
#           names the worker with the site node-a;
#       (e) Node A materializes exactly the probe and the worker images, once each, and its summed charges
#           (MiB plus the VMM overhead, GiB of disk) fit the budget it renders;
#       (f) home's toplevel does not reference the worker image's derivation; the site's does.
#   B-1..B-7 (station BV3, re-aimed at a GitHub Actions JIT runner; docs/design/builder-jit-runner-2026-12-09.md):
#       B-1 the builder image's output path and id are equal across a docs-only change and an unrelated Go change
#           and differ across a change in nix/services/builder.nix (the control that can fail)
#       B-2 every assertion of the guest holds; the secrets list is exactly [jit-config]; the guest's text
#           names no App key path (the key is a host secret)
#       B-3 the runner unit: not root, the one credential jit-config by LoadCredential, powers the guest off on
#           success and on failure, never restarts, bounded in time, NoNewPrivileges, the secrets drive hidden,
#           no EnvironmentFile, an environment that names no key or credential
#       B-4 the writable nix store: an overlay on /nix/store over the read-only one with its upper layer on
#           the data disk (mounted in the initrd), the nix daemon on, root the only trusted user, the sandbox on
#       B-5 the job's PATH has Go, git, nix and PostgreSQL 17
#       B-6 the host module (nix/builder-jit.nix), evaluated: the one directory 0700 root, the key path only in
#           the minting command, the output file under that directory, --if-absent, the group id and labels as
#           given, root with no capability, writes only that directory, a path unit on that directory and a timer
#       B-7 the builder is NOT declared (no catalog row, no ceiling entry) and the host module is imported by no
#           host: both wait for the one-shot service contract (the design's section 4)
#   E8  a site declares nothing and still gets an activation snippet; a site
#       that declares a service does not get one
import json, os, re, shutil, subprocess, sys, tempfile, tomllib

repo = subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip()
os.chdir(repo)
base = sys.argv[1] if len(sys.argv) > 1 else "origin/main"
def activation_ok(text, image_ids):
    """Every materialize line names one of these images and ends in the service directory, each image
    is named exactly once, and none names another."""
    ids = [image_ids] if isinstance(image_ids, str) else list(image_ids)
    lines = [l for l in text.splitlines() if l.strip()]
    pat = "(%s)" % "|".join(re.escape(i) for i in ids)
    found = [re.fullmatch(r'\S*go-choir-guest-release-materialize "/nix/store/%s-choir-service-image-[a-z0-9-]+" /var/lib/go-choir/service-releases \|\| true' % pat, l.strip()) for l in lines]
    return bool(lines) and all(found) and sorted(m.group(1) for m in found) == sorted(ids) and "guest-releases" not in text

RULE = "d /var/lib/go-choir/service-releases 0755 root root -"
RO = "-/var/lib/go-choir/service-releases"
def host_ok(tmpfiles, ro, etc, services, activation, expect_home_activation=True):
    """Problems with the home host's service-image surface, as a list (empty is good)."""
    bad = []
    if list(tmpfiles).count(RULE) != 1: bad.append("the service-releases tmpfiles rule is not present exactly once: %d" % list(tmpfiles).count(RULE))
    if list(ro or []).count(RO) != 1: bad.append("vmctl's ReadOnlyPaths lacks %s" % RO)
    if "choir/service-catalog.json" not in etc: bad.append("no catalog etc file")
    if "choir/service-ceiling.json" not in etc: bad.append("home lacks its own ceiling etc file (S5b)")
    has_act = "go-choir-service-release" in activation
    if expect_home_activation and not has_act: bad.append("home lacks an activation snippet when a service is placed on home")
    if not expect_home_activation and has_act: bad.append("home has an activation snippet when no service is placed on home")
    if "go-choir-service-release-retention" not in services: bad.append("home lacks the service-release retention unit (S5b)")
    return bad

CATALOG_ENV = "VMCTL_SERVICE_CATALOG=/etc/choir/service-catalog.json"
PROBE_SHAPE = {"sizes": (1, 256, 1), "maxes": (1, 256, 1), "reach": {}, "secrets": None, "guest_port": 8085, "http_ingress": None}
WORKER_SHAPE = {"sizes": (8, 6144, 8), "maxes": (8, 6656, 8), "reach": {"dns": True, "public_tcp": [80, 443]}, "secrets": ["podcast-api-key"], "guest_port": 8085, "http_ingress": None}
WORKER_B_SHAPE = {"sizes": (6, 4608, 8), "maxes": (6, 5120, 8), "reach": {"dns": True, "public_tcp": [80, 443], "host_tcp": [8082]}, "secrets": ["podcast-api-key"], "guest_port": 8085, "http_ingress": None}
TUWUNEL_SHAPE = {"sizes": (2, 512, 4), "maxes": (2, 512, 4), "reach": {"dns": True, "public_tcp": [80, 443]}, "secrets": ["login-jwt-pub", "registration-shared-secret"], "guest_port": 8090, "http_ingress": {"guest_port": 8008, "host_port": 18008}}
SYNAPSE_SHAPE = {"sizes": (2, 1024, 8), "maxes": (2, 1024, 8), "reach": {"dns": True, "public_tcp": [80, 443]}, "secrets": ["login-jwt-pub", "registration-shared-secret"], "guest_port": 8091, "http_ingress": {"guest_port": 8008, "host_port": 18009}}
def declared_ok(catalog, ceiling, home_env, site_env, services="probe", site="node-a", shape=PROBE_SHAPE):
    """Problems with what the host modules declare (empty is good): home's catalog and the site's ceiling
    name the service with one image id and every shared fact, and only home's vmctl is told where its
    catalog is. A key either file lost is named, never a KeyError."""
    bad = []
    rows = [r for r in json.loads(catalog).get("services", []) if r.get("name") == services]
    cs = json.loads(ceiling).get("services", {}).get(services)
    if len(rows) != 1: bad.append("home's catalog does not name %s exactly once" % services)
    if cs is None: bad.append("the site's ceiling does not name %s" % services)
    if len(rows) == 1 and cs is not None:
        r = rows[0]
        lost = [("catalog", k) for k in ("image", "site", "vcpu", "mem_mib", "disk_gib", "guest_port", "persistence", "desired", "reach") if k not in r] \
             + [("ceiling", k) for k in ("image", "max_vcpu", "max_mem_mib", "max_disk_gib") if k not in cs]
        if lost: bad.append("schema drift: " + ", ".join("the %s lost %s" % x for x in lost))
        else:
            if r["image"] != cs["image"]: bad.append("the catalog and the ceiling name different images")
            # every fact the two files share: the sizes the catalog asks for are the ceiling's maxima
            # (the default), and the rest of the row is the slice-1 shape
            if (cs["max_vcpu"], cs["max_mem_mib"], cs["max_disk_gib"]) != shape["maxes"]: bad.append("the ceiling's maxima are not %s" % (shape["maxes"],))
            if (r["vcpu"], r["mem_mib"], r["disk_gib"]) != shape["sizes"]: bad.append("the catalog's sizes are not %s" % (shape["sizes"],))
            if r["site"] != site: bad.append("the catalog row names site %s, not %s" % (r["site"], site))
            if (r["persistence"], r["desired"], r["reach"]) != ("cache", "running", shape["reach"]): bad.append("the row is not cache, running, reach %s" % (shape["reach"],))
            if cs.get("reach") != (shape["reach"] or None): bad.append("the ceiling's reach is not the catalog's")
            if cs.get("secrets") != shape["secrets"]: bad.append("the ceiling's secret names are not %s" % (shape["secrets"],))
            if "secrets" in r: bad.append("home's catalog row carries secrets")
            want_port = shape.get("guest_port", 8085)
            if r["guest_port"] != want_port: bad.append("the guest port is not %d" % want_port)
            want_ing = shape.get("http_ingress")
            if r.get("http_ingress") != want_ing: bad.append("the catalog http_ingress is not %s" % (want_ing,))
            if cs.get("http_ingress") != want_ing: bad.append("the ceiling http_ingress is not %s" % (want_ing,))
    if home_env.count(CATALOG_ENV) != 1: bad.append("home's vmctl is not told where its catalog is")
    if site_env is not None and any(e.startswith("VMCTL_SERVICE_CATALOG=") for e in site_env): bad.append("a site's vmctl is told a catalog path")
    return bad

def budget_bad(mem_charge, mem_budget, disk, disk_budget):
    """Problems with the summed charges against the rendered budget (empty is good)."""
    bad = []
    if mem_charge > mem_budget: bad.append("memory %d MiB with overhead is over the budget %d MiB" % (mem_charge, mem_budget))
    if disk > disk_budget: bad.append("disk %d GiB is over the budget %d GiB" % (disk, disk_budget))
    return bad

if "--selftest" in sys.argv:
    ok = ([RULE], [RO], ["choir/service-catalog.json", "choir/service-ceiling.json"], ["go-choir-service-release-retention"], ["go-choir-service-release"])
    assert host_ok(*ok) == [], "the good host was refused"
    assert host_ok([], [RO], ok[2], ok[3], ok[4]), "a missing rule passed"
    assert host_ok([RULE, RULE], [RO], ok[2], ok[3], ok[4]), "a doubled rule passed"
    assert host_ok([RULE], [], ok[2], ok[3], ok[4]), "a missing read-only path passed"
    assert host_ok([RULE], [RO], ["choir/service-ceiling.json"], ok[3], ok[4]), "a missing catalog file passed"
    assert host_ok([RULE], [RO], ["choir/service-catalog.json"], ok[3], ok[4]), "a missing ceiling file passed"
    assert host_ok([RULE], [RO], ok[2], [], ok[4]), "a missing retention unit passed"
    assert host_ok([RULE], [RO], ok[2], ok[3], []), "a missing activation snippet on home passed"
    assert host_ok([RULE], [RO], ok[2], ok[3], [], expect_home_activation=False) == [], "a home with no services was refused"
    assert host_ok([RULE], [RO], ok[2], ok[3], ["go-choir-service-release"], expect_home_activation=False), "an unexpected activation snippet on home passed"
    good = '/nix/store/x-go-choir-guest-release-materialize "/nix/store/%s-choir-service-image-probe" /var/lib/go-choir/service-releases || true\n' % ("a" * 32)
    bad_dir = good.replace("service-releases", "guest-releases")
    other = good.replace("probe", "other").replace("a" * 32, "b" * 32)
    assert activation_ok(good, "a" * 32), "the good activation was refused"
    assert not activation_ok(bad_dir, "a" * 32), "a wrong directory passed"
    assert not activation_ok(other, "a" * 32), "another image passed"
    assert not activation_ok("", "a" * 32), "an empty activation passed"
    row = {"name": "probe", "image": "a" * 32, "site": "node-a", "vcpu": 1, "mem_mib": 256, "disk_gib": 1, "guest_port": 8085, "persistence": "cache", "reach": {}, "desired": "running"}
    cat = json.dumps({"services": [row]}); cei = json.dumps({"services": {"probe": {"image": "a" * 32, "max_vcpu": 1, "max_mem_mib": 256, "max_disk_gib": 1}}})
    def with_(**kw): return json.dumps({"services": [dict(row, **kw)]})
    nokey = {k: v for k, v in row.items() if k != "guest_port"}
    assert any("schema drift" in b for b in declared_ok(json.dumps({"services": [nokey]}), cei, [CATALOG_ENV], [])), "a lost key was not named"
    assert any("schema drift" in b for b in declared_ok(cat, json.dumps({"services": {"probe": {"image": "a" * 32}}}), [CATALOG_ENV], [])), "a lost ceiling key was not named"
    assert declared_ok(with_(site="node-b"), cei, [CATALOG_ENV], []), "another site passed"
    assert declared_ok(with_(mem_mib=512), cei, [CATALOG_ENV], []), "another size passed"
    assert declared_ok(with_(mem_mib=512), json.dumps({"services": {"probe": {"image": "a" * 32, "max_vcpu": 1, "max_mem_mib": 512, "max_disk_gib": 1}}}), [CATALOG_ENV], []), "a bigger probe passed"
    assert declared_ok(with_(desired="stopped"), cei, [CATALOG_ENV], []), "desired stopped passed"
    assert declared_ok(with_(guest_port=9000), cei, [CATALOG_ENV], []), "another port passed"
    assert declared_ok(cat, cei, [CATALOG_ENV], []) == [], "the good declaration was refused"
    assert declared_ok(json.dumps({"services": []}), cei, [CATALOG_ENV], []), "an empty catalog passed"
    assert declared_ok(cat, json.dumps({"services": {}}), [CATALOG_ENV], []), "an empty ceiling passed"
    assert declared_ok(cat, json.dumps({"services": {"probe": {"image": "b" * 32, "max_vcpu": 1, "max_mem_mib": 256, "max_disk_gib": 1}}}), [CATALOG_ENV], []), "two images passed"
    assert declared_ok(cat, cei, [], []), "home with no catalog path passed"
    assert declared_ok(cat, cei, [CATALOG_ENV], [CATALOG_ENV]), "a site with a catalog path passed"
    # the worker's shape: sizes, maxima, reach in both files, the secret name in the ceiling only
    wrow = {"name": "podcast-worker", "image": "c" * 32, "site": "node-a", "vcpu": 8, "mem_mib": 6144, "disk_gib": 8, "guest_port": 8085, "persistence": "cache",
            "reach": {"dns": True, "public_tcp": [80, 443]}, "desired": "running"}
    wcei = {"image": "c" * 32, "max_vcpu": 8, "max_mem_mib": 6656, "max_disk_gib": 8, "reach": {"dns": True, "public_tcp": [80, 443]}, "secrets": ["podcast-api-key"]}
    def wd(row=wrow, cei=wcei, **kw):
        return declared_ok(json.dumps({"services": [row]}), json.dumps({"services": {"podcast-worker": cei}}), [CATALOG_ENV], [], services="podcast-worker", shape=WORKER_SHAPE, **kw)
    assert wd() == [], "the good worker declaration was refused"
    assert wd(cei=dict(wcei, secrets=[])), "a worker with no secret name passed"
    assert wd(cei={k: v for k, v in wcei.items() if k != "secrets"}), "a worker whose ceiling lost its secrets passed"
    assert wd(cei=dict(wcei, secrets=["podcast-api-key", "other-key"])), "a second secret passed"
    assert wd(row=dict(wrow, secrets=["podcast-api-key"])), "a catalog row carrying secrets passed"
    assert wd(cei={k: v for k, v in wcei.items() if k != "reach"}), "a ceiling with no reach passed"
    assert wd(cei=dict(wcei, reach={"dns": True, "public_tcp": [443]})), "a narrower ceiling reach passed"
    assert wd(row=dict(wrow, reach={})), "a catalog row with no reach passed"
    assert wd(cei=dict(wcei, image="d" * 32)), "two images passed"
    assert wd(row=dict(wrow, vcpu=1)), "a smaller worker passed"
    assert wd(cei=dict(wcei, max_mem_mib=8192)), "a bigger ceiling passed"
    assert wd(cei=dict(wcei, max_disk_gib=9)), "a disk ceiling above the design passed"
    assert declared_ok(json.dumps({"services": [wrow]}), json.dumps({"services": {"podcast-worker": wcei}}), [CATALOG_ENV], [], services="podcast-worker"), "the worker passed as a probe"
    assert not budget_bad(7104, 8192, 13, 64) and budget_bad(8193, 8192, 13, 64) and budget_bad(7104, 8192, 65, 64), "the budget check cannot fail"
    print("selftest: ok (a wrong directory, another image, an empty snippet, and a host missing or doubling the rule, the read-only path or the catalog are each refused)"); sys.exit(0)

if shutil.which("nix") is None:
    # neighbours skip off CI; on CI a check that did not run proves nothing
    if os.environ.get("CI"):
        print("FAIL: nix is not installed and this is CI"); sys.exit(1)
    print("skip: nix is not installed"); sys.exit(0)

tmp = tempfile.mkdtemp(prefix="service-image-eval.")
fail = []
def check(name, ok, detail=""):
    print(("ok   " if ok else "FAIL ") + name + ("" if ok else ": " + str(detail)))
    if not ok: fail.append(name)
def short(p): return os.path.basename(p)[:12]
def rowof(catalog_text, name):
    """The one catalog row of this name (a missing or doubled row fails the caller's check, never an IndexError)."""
    rows = [r for r in json.loads(catalog_text)["services"] if r["name"] == name]
    return rows[0] if len(rows) == 1 else {"image": None}

def copy_tree(dst):
    os.makedirs(dst)
    files = [f for f in subprocess.check_output(["git", "ls-files", "-z", "-co", "--exclude-standard"]).split(b"\0") if f and not f.startswith(b"mobile/")]
    p = subprocess.Popen(["rsync", "-a", "--from0", "--files-from=-", "./", dst + "/"], stdin=subprocess.PIPE)
    p.communicate(b"\0".join(files) + b"\0"); assert p.returncode == 0
def nix(*args):
    out = subprocess.run(["nix", *args], capture_output=True, text=True)
    if out.returncode != 0:
        print(out.stderr[-3000:]); sys.exit(2)
    return out.stdout
def drv(root, attr): return nix("eval", "--raw", f"path:{root}#{attr}").strip()
def ev(root, body):
    expr = 'let f = builtins.getFlake "path:%s"; lib = f.inputs.nixpkgs.lib; in %s' % (root, body)
    return json.loads(nix("eval", "--impure", "--json", "--expr", expr))

head = f"{tmp}/head"
copy_tree(head)

# --- the host, evaluated once for E5 ---------------------------------------------------------
TREE = r'''
let f = builtins.getFlake "path:ROOT"; c = f.nixosConfigurations.go-choir-b.config; in {
  b = c.system.build.toplevel.drvPath;
  etc = builtins.attrNames c.environment.etc;
  services = builtins.attrNames c.systemd.services;
  activation = builtins.attrNames c.system.activationScripts;
  tmpfiles = c.systemd.tmpfiles.rules;
  vmctlReadOnly = c.systemd.services.go-choir-vmctl.serviceConfig.ReadOnlyPaths;
}'''
def ev2(root, expr): return json.loads(nix("eval", "--impure", "--json", "--expr", expr.replace("ROOT", root)))
hh = ev2(head, TREE)

# --- the module under test, in one expression -------------------------------------------
MODS = '{ choirSite.services.probe = { site = "node-a"; }; }'
# a host that is not home: home's own module defines none of the ring values then, so they are given
SITE = '{ choirSite.isHome = lib.mkForce false; choirSite.siteId = lib.mkForce "node-a"; choirSite.snapshotReleaseRetain = false; choirSite.guestLayeredComputers = [ ]; choirSite.guestToolProfile = "x"; choirSite.jailerOnly = "class:test"; choirSite.vmctl = { exec = "/bin/true"; environmentHead = [ ]; environmentTail = [ "VMCTL_PORT=8093" ]; }; }'
# Split across small nix eval processes so each process releases its heap before
# the next runs (keeping peak RSS well below GitHub Actions' 7 GiB RAM).
FACTS_IMAGES = r'''
let
  im = import (f.outPath + "/nix/service-images.nix") { };
  p = im.probe; wk = im."podcast-worker"; wkb = im."podcast-worker-b";
in {
  workerId = wk.id; workerImageDrv = wk.image.drvPath;
  workerBId = wkb.id; workerBImageDrv = wkb.image.drvPath;
  imageDrv = p.image.drvPath; id = p.id; toplevelDrv = p.toplevel.drvPath; facts = p.facts // { healthUnit = null; };
  healthScript = p.facts.healthUnit;
  hostNixpkgs = lib.version;
  hostPkgsPath = toString f.inputs.nixpkgs.outPath;
}
'''
FACTS_BASE_HOME = r'''
let
  base = f.nixosConfigurations.go-choir-b.config;
  home = f.nixosConfigurations.go-choir-b.extendModules { modules = [ MODS ]; };
  hc = home.config;
in {
  headCatalog = base.environment.etc."choir/service-catalog.json".text;
  headHomeEnv = base.systemd.services.go-choir-vmctl.serviceConfig.Environment;
  catalog = hc.environment.etc."choir/service-catalog.json".text;
  homeHasCeiling = hc.environment.etc ? "choir/service-ceiling.json";
  homeCeiling = hc.environment.etc."choir/service-ceiling.json".text;
  homeActivation = hc.system.activationScripts.go-choir-service-release;
  homeVhosts = builtins.attrNames hc.services.caddy.virtualHosts;
  homeEdgeHosts = builtins.attrNames hc.choirHome.edgeUpstreams.hosts;
  homeMatrixVhost = hc.services.caddy.virtualHosts."matrix-b.choir-ip.com".extraConfig or "";
  homeTop = hc.system.build.toplevel.drvPath;
}
'''.replace("MODS", MODS)
FACTS_SITE = r'''
let
  site = f.nixosConfigurations.go-choir-b.extendModules { modules = [ MODS SITE ]; };
  empty = f.nixosConfigurations.go-choir-b.extendModules { modules = [ SITE { choirSite.services = lib.mkForce { }; } ]; };
  headSite = f.nixosConfigurations.go-choir-b.extendModules { modules = [ SITE ]; };
  sc = site.config;
in {
  ceiling = sc.environment.etc."choir/service-ceiling.json".text;
  emptyCeiling = empty.config.environment.etc."choir/service-ceiling.json".text;
  siteActivation = sc.system.activationScripts.go-choir-service-release;
  emptyHasActivation = empty.config.system.activationScripts ? go-choir-service-release;
  siteHasCatalog = sc.environment.etc ? "choir/service-catalog.json";
  retentionUnit = sc.systemd.services.go-choir-service-release-retention.serviceConfig.ExecStart;
  siteTop = sc.system.build.toplevel.drvPath;
  headCeiling = headSite.config.environment.etc."choir/service-ceiling.json".text;
  headSiteEnv = headSite.config.systemd.services.go-choir-vmctl.serviceConfig.Environment;
}
'''.replace("MODS", MODS).replace("SITE", SITE)
ING_MOD_A = r'''{
  choirSite.services.probe = lib.mkForce {
    site = "node-a";
    httpIngress = {
      guestPort = 8008;
      hostPort = 18099;
      publicHost = "ing-a.choir-ip.com";
      denyPaths = [ "/_synapse/admin/*" ];
      wellKnown = { "matrix/server" = ''{"m.server":"ing-a.choir-ip.com:443"}''; };
    };
  };
}'''
ING_MOD_B = r'''{
  choirSite.services.probe = lib.mkForce {
    site = "node-b";
    httpIngress = {
      guestPort = 8008;
      hostPort = 18099;
      publicHost = "ing-b.choir-ip.com";
      denyPaths = [ "/_synapse/admin/*" ];
      wellKnown = { "matrix/server" = ''{"m.server":"ing-b.choir-ip.com:443"}''; };
    };
  };
}'''
FACTS_NODEA = r'''
let
  # Node A's real configuration is private; its follow build imports from go-choir exactly
  # nix/choir-site.nix, choir-site-pins.nix and choir-site-seam.nix (read on the host, 2026-12-08), never
  # nix/choir-host.nix. This stand-in imports those three and nothing else.
  nodeA = lib.nixosSystem {
    system = "x86_64-linux";
    specialArgs = { guestImage = null; guestImageLayered = null; choirNixpkgsKernel = f.inputs.nixpkgs-kernel; choirNixpkgsBase = f.inputs.nixpkgs; };
    modules = [ (f.outPath + "/nix/choir-site.nix") (f.outPath + "/nix/choir-site-pins.nix") (f.outPath + "/nix/choir-site-seam.nix")
      { boot.loader.grub.devices = [ "nodev" ]; fileSystems."/" = { device = "none"; fsType = "tmpfs"; }; system.stateVersion = "25.11"; } SITE ];
  };
  nodeAIng = nodeA.extendModules { modules = [ ING_MOD_A ]; };
in {
  nodeAIngCeiling = nodeAIng.config.environment.etc."choir/service-ceiling.json".text;
  nodeAIngCaddyEnable = nodeAIng.config.services.caddy.enable;
  nodeAIngVhost = nodeAIng.config.services.caddy.virtualHosts."ing-a.choir-ip.com".extraConfig or "";
  nodeACaddyEnable = nodeA.config.services.caddy.enable;
  nodeACaddyGlobal = nodeA.config.services.caddy.globalConfig;
  nodeAMatrixVhost = nodeA.config.services.caddy.virtualHosts."matrix-a.choir-ip.com".extraConfig or "";
  nodeACeiling = nodeA.config.environment.etc."choir/service-ceiling.json".text;
  nodeAActivation = nodeA.config.system.activationScripts.go-choir-service-release;
  nodeAHasHostModule = nodeA.config ? choirHost;
  nodeASiteEnv = nodeA.config.systemd.services.go-choir-vmctl.serviceConfig.Environment;
  nodeASiteId = nodeA.config.choirSite.siteId;
  nodeBCeiling = (nodeA.extendModules { modules = [ { choirSite.siteId = lib.mkOverride 40 "node-b"; } ]; }).config.environment.etc."choir/service-ceiling.json".text;
  nodeXCeiling = (nodeA.extendModules { modules = [ { choirSite.siteId = lib.mkOverride 40 "node-x"; } ]; }).config.environment.etc."choir/service-ceiling.json".text;
  nodeAHasCatalog = nodeA.config.environment.etc ? "choir/service-catalog.json";
}
'''.replace("SITE", SITE).replace("ING_MOD_A", ING_MOD_A)
FACTS_HOME_PLACED = r'''
let
  homePlaced = f.nixosConfigurations.go-choir-b.extendModules { modules = [ { choirSite.services.probe = lib.mkForce { site = "node-b"; }; } ]; };
in {
  homePlacedCeiling = homePlaced.config.environment.etc."choir/service-ceiling.json".text;
  homePlacedActivation = homePlaced.config.system.activationScripts.go-choir-service-release;
  homePlacedTop = homePlaced.config.system.build.toplevel.drvPath;
  homePlacedFailed = map (a: a.message) (lib.filter (a: !a.assertion) homePlaced.config.assertions);
}
'''
FACTS_HOME_ING = r'''
let
  homeIng = f.nixosConfigurations.go-choir-b.extendModules { modules = [ ING_MOD_B ]; };
in {
  nodeAIngCatalog = (f.nixosConfigurations.go-choir-b.extendModules { modules = [ ING_MOD_A ]; }).config.environment.etc."choir/service-catalog.json".text;
  homeIngCeiling = homeIng.config.environment.etc."choir/service-ceiling.json".text;
  homeIngVhosts = builtins.attrNames homeIng.config.services.caddy.virtualHosts;
  homeIngEdgeHosts = builtins.attrNames homeIng.config.choirHome.edgeUpstreams.hosts;
  homeIngVhost = homeIng.config.services.caddy.virtualHosts."ing-b.choir-ip.com".extraConfig or "";
}
'''.replace("ING_MOD_A", ING_MOD_A).replace("ING_MOD_B", ING_MOD_B)
FACTS_TUWUNEL = r'''
let
  im = import (f.outPath + "/nix/service-images.nix") { };
  t = im."matrix-tuwunel";
  tc = t.config;
  tu = tc.systemd.services.matrix-tuwunel;
in {
  tuwunelId = t.id;
  tuwunelImageDrv = t.image.drvPath;
  tuwunelOut = t.image.outPath;
  tuwunelCfg = {
    failed = map (a: a.message) (builtins.filter (a: !a.assertion) tc.assertions);
    workload = tc.choirService.workloadUnit;
    httpPort = tc.choirService.httpPort;
    secrets = tc.choirService.secrets;
    healthEnv = tc.systemd.services.choir-service-health.environment;
    loadCred = tu.serviceConfig.LoadCredential or null;
    mounts = map (m: { inherit (m) what where type options; }) tc.systemd.mounts;
    nameservers = tc.networking.nameservers;
    resolved = tc.services.resolved.enable;
    uid = tc.users.users.tuwunel.uid;
    gid = tc.users.groups.tuwunel.gid;
    serverName = tc.scripta.matrixTuwunel.serverName;
    port = tc.scripta.matrixTuwunel.port;
    jwtPub = tc.scripta.matrixTuwunel.jwtPublicKeyFile;
    regSecret = tc.scripta.matrixTuwunel.registrationSharedSecretFile;
    baseConfigDrv = tc.system.build.tuwunelBaseConfig.drvPath;
    jwtConfigDrv = tc.system.build.tuwunelJwtConfig.drvPath;
    execStartPre = tu.serviceConfig.ExecStartPre;
  };
}
'''
FACTS_SYNAPSE = r'''
let
  im = import (f.outPath + "/nix/service-images.nix") { };
  s = im."matrix-synapse";
  sc = s.config;
  su = sc.systemd.services.matrix-synapse;
in {
  synapseId = s.id;
  synapseImageDrv = s.image.drvPath;
  synapseOut = s.image.outPath;
  synapseCfg = {
    failed = map (a: a.message) (builtins.filter (a: !a.assertion) sc.assertions);
    workload = sc.choirService.workloadUnit;
    httpPort = sc.choirService.httpPort;
    secrets = sc.choirService.secrets;
    healthEnv = sc.systemd.services.choir-service-health.environment;
    loadCred = su.serviceConfig.LoadCredential or null;
    mounts = map (m: { inherit (m) what where type options; }) sc.systemd.mounts;
    tmpfiles = sc.systemd.tmpfiles.rules;
    nameservers = sc.networking.nameservers;
    resolved = sc.services.resolved.enable;
    pgEnable = sc.services.postgresql.enable;
    pgPkg = sc.services.postgresql.package.version;
    synUid = sc.users.users.matrix-synapse.uid;
    synGid = sc.users.groups.matrix-synapse.gid;
    pgUid = sc.users.users.postgres.uid;
    pgGid = sc.users.groups.postgres.gid;
    synExtras = sc.services.matrix-synapse.extras;
    synSettings = {
      server_name = sc.services.matrix-synapse.settings.server_name;
      enable_registration = sc.services.matrix-synapse.settings.enable_registration;
      password_enabled = sc.services.matrix-synapse.settings.password_config.enabled;
      url_preview_enabled = sc.services.matrix-synapse.settings.url_preview_enabled;
      presence_enabled = sc.services.matrix-synapse.settings.presence.enabled;
      enable_metrics = sc.services.matrix-synapse.settings.enable_metrics;
      trusted_key_servers = sc.services.matrix-synapse.settings.trusted_key_servers;
    };
    jwtPub = sc.scripta.matrixSynapse.jwtPublicKeyFile;
    regSecret = sc.scripta.matrixSynapse.registrationSharedSecretFile;
  };
}
'''
h = {
    **ev(head, FACTS_IMAGES),
    **ev(head, FACTS_TUWUNEL),
    **ev(head, FACTS_SYNAPSE),
    **ev(head, FACTS_BASE_HOME),
    **ev(head, FACTS_SITE),
    **ev(head, FACTS_NODEA),
    **ev(head, FACTS_HOME_PLACED),
    **ev(head, FACTS_HOME_ING),
}

# --- E3: docs-only and unrelated changes -----------------------------------------------
def variant(name, rel, text):
    d = f"{tmp}/{name}"; shutil.copytree(head, d, symlinks=True)
    with open(f"{d}/{rel}", "a") as fh: fh.write(text)
    # the image alone: the host is not involved in its id, and three more host evaluations cost minutes
    return ev(d, 'let im = (import (f.outPath + "/nix/service-images.nix") { }).probe; in { imageDrv = im.image.drvPath; id = im.id; }')
docs = variant("docs", "docs/system-map.md", "\nA docs-only change.\n")
go = variant("go", "cmd/vmctl/main.go", "\n// An unrelated change.\n")
check("E3 the image drvPath and id are equal across a docs-only change", docs["imageDrv"] == h["imageDrv"] and docs["id"] == h["id"], f"{short(h['imageDrv'])} {short(docs['imageDrv'])}")
check("E3 the image drvPath and id are equal across an unrelated Go change", go["imageDrv"] == h["imageDrv"] and go["id"] == h["id"], f"{short(h['imageDrv'])} {short(go['imageDrv'])}")
print(f"     service image probe: id {h['id'][:12]} drv {short(h['imageDrv'])} toplevel {short(h['toplevelDrv'])}")

# --- E4: a different host nixpkgs -------------------------------------------------------
lock = json.load(open("flake.lock"))
kern = lock["nodes"][lock["nodes"]["root"]["inputs"]["nixpkgs-kernel"]]["locked"]
wrap = f"{tmp}/wrap"; os.makedirs(wrap)
open(f"{wrap}/flake.nix", "w").write('''{
  inputs.go-choir.url = "path:%s";
  outputs = { go-choir, ... }: { facts = let
    c = go-choir.nixosConfigurations.go-choir-b.extendModules { modules = [ %s ]; };
  in { catalog = c.config.environment.etc."choir/service-catalog.json".text; hostNixpkgs = go-choir.inputs.nixpkgs.lib.version; hostRev = go-choir.inputs.nixpkgs.rev; }; };
}''' % (head, MODS))
def wrapped(*extra):
    return json.loads(nix("eval", "--json", "--no-write-lock-file", *extra, f"path:{wrap}#facts"))
w1 = wrapped()
w2 = wrapped("--override-input", "go-choir/nixpkgs", f"github:{kern['owner']}/{kern['repo']}/{kern['rev']}")
check("E4 the two evaluations really had different host nixpkgs", w1["hostRev"] != w2["hostRev"], w1["hostRev"])
check("E4 two host nixpkgs give one image id (home's catalog names it)", rowof(w1["catalog"], "probe")["image"] == rowof(w2["catalog"], "probe")["image"] == h["id"] and rowof(w1["catalog"], "podcast-worker")["image"] == rowof(w2["catalog"], "podcast-worker")["image"] == h["workerId"] and rowof(w1["catalog"], "podcast-worker-b")["image"] == rowof(w2["catalog"], "podcast-worker-b")["image"] == h["workerBId"] and rowof(w1["catalog"], "matrix-tuwunel")["image"] == rowof(w2["catalog"], "matrix-tuwunel")["image"] == h["tuwunelId"] and rowof(w1["catalog"], "matrix-synapse")["image"] == rowof(w2["catalog"], "matrix-synapse")["image"] == h["synapseId"], f"{w1['catalog']} / {w2['catalog']}")
print(f"     host nixpkgs {w1['hostRev'][:8]} vs {w2['hostRev'][:8]}: one id {h['id'][:12]}")

# --- E5: what the host carries (absolute; the predicate is host_ok, mutated in --selftest) ----
print(f"     go-choir-b toplevel {short(hh['b'])}")
bad = host_ok(hh["tmpfiles"], hh["vmctlReadOnly"], hh["etc"], hh["services"], hh["activation"], expect_home_activation=True)
check("E5 home has the catalog file, its own ceiling file (S5b), the one service-releases rule, vmctl's read-only path, the retention unit, and the activation snippet for home-placed services", not bad, bad)

# --- E6: the rendered files -------------------------------------------------------------
cat, ceil = json.loads(h["catalog"]), json.loads(h["ceiling"])
CATALOG_KEYS = {"name", "image", "site", "vcpu", "mem_mib", "disk_gib", "guest_port", "persistence", "reach", "desired"}
RID = re.compile(r"^[0-9a-df-np-sv-z]{32}$")
row = rowof(h["catalog"], "probe")
check("E6 the catalog has schema 1 and exactly the required keys", cat["schema"] == 1 and set(row) == CATALOG_KEYS, row)
check("E6 the catalog row: image is the release id, cache, running, zero reach", RID.match(row["image"]) and row["persistence"] == "cache" and row["desired"] == "running" and row["reach"] == {}, row)
check("E6 the catalog row is in the Go bounds", 1 <= row["vcpu"] <= 8 and 128 <= row["mem_mib"] <= 8192 and 1 <= row["disk_gib"] <= 256 and 1024 <= row["guest_port"] <= 65535, row)
c = ceil["services"]["probe"]
check("E6 the ceiling has schema 1, a positive budget and the same keys as the Go type", ceil["schema"] == 1 and set(ceil) == {"schema", "budget", "services"}
      and set(ceil["budget"]) == {"mem_mib", "disk_gib", "min_free_disk_gib", "min_free_mem_mib"} and set(c) == {"image", "max_vcpu", "max_mem_mib", "max_disk_gib"}, ceil)
check("E6 home's catalog and the site's ceiling name the same image id", c["image"] == row["image"] == h["id"], (c["image"], row["image"], h["id"]))
check("E6 the ceiling's maxima equal the declared sizes by default", (c["max_vcpu"], c["max_mem_mib"], c["max_disk_gib"]) == (row["vcpu"], row["mem_mib"], row["disk_gib"]), c)
check("E6 only home renders the catalog, and both home and a site render their own ceiling (S5b)", h["homeHasCeiling"] and not h["siteHasCatalog"] and sorted(json.loads(h["homeCeiling"])["services"]) == ["matrix-synapse", "podcast-worker-b"])
e = json.loads(h["emptyCeiling"])
check("E6 a site that declares nothing still renders a valid, empty ceiling", e["schema"] == 1 and e["services"] == {}, e)

# --- E11: the host modules declare the probe, both sides from the one declaration -----------
bad = declared_ok(h["headCatalog"], h["headCeiling"], h["headHomeEnv"], h["headSiteEnv"])
check("E11 the host modules (no extra module) declare the probe: catalog, ceiling and the catalog path agree", not bad, bad)
check("E11 that image id is the one the image expression computes", rowof(h["headCatalog"], "probe")["image"] == h["id"], h["headCatalog"][:200])

bad = declared_ok(h["headCatalog"], h["nodeACeiling"], h["headHomeEnv"], h["nodeASiteEnv"], site=h["nodeASiteId"])
check("E11 home's catalog row and Node A's ceiling (the three-file stand-in) agree on every shared fact: image, site, sizes, port, cache, running", not bad, bad)
check("E11 a site that is not named in any declaration renders an empty ceiling (why the host check reads /etc/choir/site-id)", json.loads(h["nodeXCeiling"])["services"] == {}, h["nodeXCeiling"])
nceil = json.loads(h["nodeACeiling"])["services"]
check("E11 a Node A that imports only choir-site.nix, the pins and the seam (not choir-host.nix) has a ceiling that names matrix-tuwunel, podcast-worker and probe, with home's image ids",
      h["nodeAHasHostModule"] is False and not h["nodeAHasCatalog"] and sorted(nceil) == ["matrix-tuwunel", "podcast-worker", "probe"] and nceil["probe"]["image"] == rowof(h["headCatalog"], "probe")["image"] == h["id"], (h["nodeAHasHostModule"], nceil))
check("E11 and it materializes exactly the probe, worker and matrix-tuwunel images into service-releases, once each", activation_ok(h["nodeAActivation"], [h["id"], h["workerId"], h["tuwunelId"]]), h["nodeAActivation"])

# --- E14: the podcast worker is declared beside the probe -------------------------------------------
bad = declared_ok(h["headCatalog"], h["nodeACeiling"], h["headHomeEnv"], h["nodeASiteEnv"], services="podcast-worker", site=h["nodeASiteId"], shape=WORKER_SHAPE)
check("E14 home's catalog row and Node A's ceiling name podcast-worker with every shared fact (sizes, maxima, reach, secret name, port, cache, running)", not bad, bad)
wrow = rowof(h["headCatalog"], "podcast-worker")
check("E14 one image id: the catalog, Node A's ceiling and the image expression agree for the worker, and it is not the probe's",
      wrow["image"] == nceil["podcast-worker"]["image"] == h["workerId"] and h["workerId"] != h["id"] and RID.match(h["workerId"]), (wrow["image"], nceil["podcast-worker"]["image"], h["workerId"]))
check("E14 the probe's ceiling entry has no reach and no secrets (what it always was) and the worker's secret is a name, never a value or a path",
      set(nceil["probe"]) == {"image", "max_vcpu", "max_mem_mib", "max_disk_gib"} and nceil["podcast-worker"]["secrets"] == ["podcast-api-key"]
      and "podcast-api-key" not in h["headCatalog"] and "/" not in "".join(nceil["podcast-worker"]["secrets"]) and h["headCatalog"].count("secret") == 0, (nceil, h["headCatalog"][:300]))
check("E14 a third host (a site that is not node-a or node-b) renders a ceiling with no service, and home's row names site node-a", json.loads(h["nodeXCeiling"])["services"] == {} and wrow.get("site") == "node-a", (h["nodeXCeiling"], wrow))
bud = json.loads(h["nodeACeiling"])["budget"]
charge = sum(rowof(h["headCatalog"], n)["mem_mib"] + 64 for n in nceil); disk = sum(rowof(h["headCatalog"], n)["disk_gib"] for n in nceil)
bad = budget_bad(charge, bud["mem_mib"], disk, bud["disk_gib"])
check("E14 the declared services' summed charges (MiB plus 64 VMM overhead, GiB of disk) fit the budget Node A renders", not bad, (bad, charge, disk, bud))
check("E14 Node A's service budget is 8192 MiB (min free 4096) and the summed charges are 7104 MiB (probe 320 + matrix-tuwunel 576 + podcast-worker 6208) and 13 GiB of 64",
      bud["mem_mib"] == 8192 and bud["min_free_mem_mib"] == 4096 and charge == 7104 and disk == 13 and not bad, (bud, charge, disk, bad))
bad_wb = declared_ok(h["headCatalog"], h["homeCeiling"], h["headHomeEnv"], None, services="podcast-worker-b", site="node-b", shape=WORKER_B_SHAPE)
check("E14b home's catalog row and Node B's ceiling name podcast-worker-b with every shared fact (6 vCPU, 4608 MiB, 8 GiB, reach dns+80/443, secret name in ceiling only)", not bad_wb, bad_wb)
wbrow = rowof(h["headCatalog"], "podcast-worker-b")
hceil = json.loads(h["homeCeiling"])["services"]
check("E14b podcast-worker-b has its own valid image id distinct from podcast-worker and probe",
      wbrow["image"] == hceil["podcast-worker-b"]["image"] == h["workerBId"] and h["workerBId"] != h["workerId"] and h["workerBId"] != h["id"] and RID.match(h["workerBId"]),
      (wbrow["image"], hceil["podcast-worker-b"]["image"], h["workerBId"], h["workerId"]))

# --- E7: the image ---------------------------------------------------------------------
f = h["facts"]
LAUNCH_OWNED = {"vm_id", "epoch", "guest_port", "ip", "persistent"}
keys = {t.split("=")[0] for t in f["kernelParams"].split()}
check("E7 the kernel is the security floor (nix/kernel-security-floor)", f["kernelVersion"] == open("nix/kernel-security-floor").read().strip(), (f["kernelVersion"], open("nix/kernel-security-floor").read().strip()))
check("E7 erofs store disk, no interface", f["storeDiskType"] == "erofs" and f["interfaces"] == [], f)
check("E7 the image's kernel-params set no launch-owned and no choir.* argument", not (keys & LAUNCH_OWNED) and not any(k.startswith("choir.") for k in keys), keys)
check("E7 the workload unit is probe-workload and the responder starts the handler on that unit", f["workloadUnit"] == "probe-workload.service" and "probe-workload.service" in h["healthScript"] and "guest_port=" in h["healthScript"], h["healthScript"][-300:])
check("E7 the responder is the handler with the reach program", "choir-service-health-handler" in h["healthScript"] and "probe-reach" in h["healthScript"])

# --- E8: activation and retention on a site ----------------------------------------------
check("E8 a site that declares services materializes exactly those images into service-releases and nothing into guest-releases", activation_ok(h["siteActivation"], [h["id"], h["workerId"], h["tuwunelId"]]), h["siteActivation"])
check("E8 a site that declares nothing has no activation snippet", h["emptyHasActivation"] is False)
check("E8 a site has the retention unit", "go-choir-service-release-retention" in h["retentionUnit"])

# --- E10: home does not build-depend on an image it never runs; the site that runs it does ------
def closure(d):
    r = subprocess.run(["nix-store", "-qR", d], capture_output=True, text=True)
    if r.returncode != 0:
        print(r.stderr[-1500:]); sys.exit(2)
    return set(r.stdout.split())
home_cl, site_cl, home_placed_cl = closure(h["homeTop"]), closure(h["siteTop"]), closure(h["homePlacedTop"])
print(f"     image drv {short(h['imageDrv'])}: home toplevel {short(h['homeTop'])} closure has it: {h['imageDrv'] in home_cl}; site toplevel {short(h['siteTop'])} closure has it: {h['imageDrv'] in site_cl}; home-placed toplevel has it: {h['imageDrv'] in home_placed_cl}")
check("E10 home's toplevel derivation does not reference a service image placed only on a remote site", h["imageDrv"] not in home_cl and h["tuwunelImageDrv"] not in home_cl)
check("E10 the site's toplevel derivation does reference its placed service images and not home-only ones", h["imageDrv"] in site_cl and h["tuwunelImageDrv"] in site_cl and h["synapseImageDrv"] not in site_cl)
check("E10b (S5b) services placed on home (node-b) pass assertions, render into home's ceiling, materialize on home, and enter home's toplevel closure",
      h["homePlacedFailed"] == [] and sorted(json.loads(h["homePlacedCeiling"])["services"]) == ["matrix-synapse", "podcast-worker-b", "probe"]
      and activation_ok(h["homePlacedActivation"], [h["id"], h["synapseId"], h["workerBId"]]) and h["imageDrv"] in home_placed_cl and h["synapseImageDrv"] in home_cl and h["workerBImageDrv"] in home_cl,
      (h["homePlacedFailed"], h["homePlacedCeiling"][:200], h["homePlacedActivation"][:200]))
check("E14 home's toplevel derivation does not reference the Node A worker image's derivation, and the site's does; Node B worker image is on home and not on Node A",
      h["workerImageDrv"] not in home_cl and h["workerImageDrv"] in site_cl and h["workerBImageDrv"] in home_cl and h["workerBImageDrv"] not in site_cl,
      (h["workerImageDrv"] in home_cl, h["workerImageDrv"] in site_cl, h["workerBImageDrv"] in home_cl, h["workerBImageDrv"] in site_cl))

# --- E15 (S7): generic service HTTP ingress + automatic Caddy vhost on node-a and node-b -----
ing_cat = rowof(h["nodeAIngCatalog"], "probe")
ing_ceil = json.loads(h["nodeAIngCeiling"])["services"]["probe"]
check("E15 httpIngress renders guest_port and host_port into catalog and ceiling, and stays omitted on services without it",
      ing_cat.get("http_ingress") == {"guest_port": 8008, "host_port": 18099}
      and ing_ceil.get("http_ingress") == {"guest_port": 8008, "host_port": 18099}
      and "http_ingress" not in row and "http_ingress" not in c,
      (ing_cat.get("http_ingress"), ing_ceil.get("http_ingress")))
check("E15 Node A stand-in (3-file import) automatically enables Caddy and emits virtualHosts.<publicHost> with denyPaths, wellKnown, and 127.0.0.1:<hostPort>",
      h["nodeAIngCaddyEnable"] is True
      and "reverse_proxy 127.0.0.1:18099" in h["nodeAIngVhost"]
      and "handle /_synapse/admin/*" in h["nodeAIngVhost"]
      and "handle /.well-known/matrix/server" in h["nodeAIngVhost"],
      (h["nodeAIngCaddyEnable"], h["nodeAIngVhost"]))
check("E15 home (node-b) with a home-placed httpIngress service emits its Caddy vhost and keeps edgeUpstreams.hosts equal to virtualHosts",
      set(h["homeIngVhosts"]) == set(h["homeIngEdgeHosts"]) and "ing-b.choir-ip.com" in h["homeIngVhosts"]
      and "reverse_proxy 127.0.0.1:18099" in h["homeIngVhost"]
      and json.loads(h["homeIngCeiling"])["services"]["probe"].get("http_ingress") == {"guest_port": 8008, "host_port": 18099},
      (h["homeIngVhosts"], h["homeIngEdgeHosts"], h["homeIngVhost"]))

# --- E9: refused declarations (assertions), and the fixtures the Go tests read -------------
HOMEREL = '{ choirSite.siteId = lib.mkForce "node-a"; }'
SCEN = {
    "home": MODS + " " + HOMEREL,
    "size": '{ choirSite.services.probe = { site = "node-a"; vcpu = 2; maxVcpu = 1; }; }',
    "name": '{ choirSite.services.x = { site = "node-a"; }; }',
    "nosuch": '{ choirSite.services.nosuch = { site = "node-a"; }; }',
    "badsite": '{ choirSite.services.probe = lib.mkForce { site = "node-z"; }; }',
    "inghealth": '{ choirSite.services.probe = lib.mkForce { site = "node-a"; httpIngress = { guestPort = 8085; hostPort = 18096; }; }; }',
    "ingdup": '{ choirSite.services.probe = lib.mkForce { site = "node-a"; httpIngress = { guestPort = 8008; hostPort = 18098; }; }; choirSite.services."podcast-worker" = lib.mkForce { site = "node-a"; httpIngress = { guestPort = 8009; hostPort = 18098; }; }; }',
    "ingreserved": '{ choirSite.services.probe = lib.mkForce { site = "node-a"; httpIngress = { guestPort = 8008; hostPort = 18095; publicHost = "choir.news"; }; }; }',
    "ingbacktick": '{ choirSite.services.probe = lib.mkForce { site = "node-a"; httpIngress = { guestPort = 8008; hostPort = 18097; publicHost = "bad-wk.choir-ip.com"; wellKnown = { "matrix/server" = "`bad`"; }; }; }; }',
    "control": MODS,
}
body = "{ " + " ".join(
    '%s = let c = f.nixosConfigurations.go-choir-b.extendModules { modules = [ %s ]; }; in map (a: a.message) (lib.filter (a: !a.assertion) c.config.assertions);' % (k, v)
    for k, v in SCEN.items()) + " }"
fl = ev(head, body)
check("E9 (S5b) a service whose site is the home host's own site id passes evaluation assertions", fl["home"] == [], fl["home"])
check("E9 a size above its ceiling is an evaluation error", any("at most the matching max" in x for x in fl["size"]), fl["size"])
check("E9 a one-character service name (ServiceNameRE needs 2 to 31) is refused", any("2 to 31 characters" in x for x in fl["name"]), fl["name"])
check("E9 a service with no nix/services file is refused", any("no nix/services/nosuch.nix" in x for x in fl["nosuch"]), fl["nosuch"])
check("E9 a service at a site that is not node-a or node-b is refused, naming the site", any("site node-z is not a known site" in x for x in fl["badsite"]), fl["badsite"])
check("E9 httpIngress.guestPort colliding with health guestPort is refused", any("must differ from health guestPort" in x for x in fl["inghealth"]), fl["inghealth"])
check("E9 duplicate httpIngress.hostPort on the same site is refused", any("hostPort values must be unique per site" in x for x in fl["ingdup"]), fl["ingdup"])
check("E9 httpIngress.publicHost colliding with choir.news is refused", any("reserved hosts" in x for x in fl["ingreserved"]), fl["ingreserved"])
check("E9 httpIngress.wellKnown body with a backtick is refused", any("backtick" in x for x in fl["ingbacktick"]), fl["ingbacktick"])
check("E9 the control declaration passes every assertion", fl["control"] == [], fl["control"])
r = subprocess.run([sys.executable, "-I", "scripts/render-service-fixtures", "--check", "--root", head], capture_output=True, text=True)
check("E9 the fixtures the Go tests read are what nix renders", r.returncode == 0, (r.stdout + r.stderr)[-600:])

# --- E11r: reach and secrets (the fixtures were just checked equal to what nix renders) -----------
def fixture(rel): return json.load(open(f"{head}/scripts/fixtures/service-nix/{rel}"))
rc, rk = fixture("catalog-ceiling-reach/service-catalog.json"), fixture("catalog-ceiling-reach/service-ceiling.json")
check("E11r the catalog row carries the declared reach, sorted, and no secret", rc["services"][0]["reach"] == {"dns": True, "public_tcp": [80, 443]} and "secrets" not in rc["services"][0], rc)
check("E11r the ceiling carries the same reach and the secret's name, nothing else new", rk["services"]["probe"]["reach"] == {"dns": True, "public_tcp": [80, 443]} and rk["services"]["probe"]["secrets"] == ["podcast-api-key"]
      and set(rk["services"]["probe"]) == {"image", "max_vcpu", "max_mem_mib", "max_disk_gib", "reach", "secrets"}, rk)
check("E11r a declaration with no reach and no secret renders neither key in the ceiling and an empty reach in the catalog", "reach" not in c and "secrets" not in c and row["reach"] == {}, (c, row))

# --- E12 (W2): the secrets drive in the guest and on the host ------------------------------------
SECROOT = "/var/lib/go-choir/service-secrets"
check("E12 the host has the service-secrets directory rule (0700 root) exactly once and vmctl reads it read-only",
      list(hh["tmpfiles"]).count("d %s 0700 root root -" % SECROOT) == 1 and list(hh["vmctlReadOnly"]).count("-" + SECROOT) == 1, [t for t in hh["tmpfiles"] if "secrets" in t])
g0 = ev(head, 'let p = (import (f.outPath + "/nix/service-images.nix") { }).probe; in p.guest')
g1 = ev(head, 'let p = (import (f.outPath + "/nix/service-images.nix") { extraModules = [ { choirService.secrets = [ "alpha-key" "beta-key" ]; } ]; }).probe; in p.guest')
check("E12 a service with no secret mounts nothing and the health responder is told no name", [m for m in g0["mounts"] if m["where"] == "/run/choir-secrets"] == [] and "CHOIR_SERVICE_SECRETS" not in g0["healthEnvironment"], g0)
mnt = [m for m in g1["mounts"] if m["where"] == "/run/choir-secrets"]
check("E12 choirService.secrets mounts the CHOIR_SVCSEC label read-only, nodev,nosuid,noexec, at /run/choir-secrets, mode 0700",
      len(mnt) == 1 and mnt[0]["what"] == "/dev/disk/by-label/CHOIR_SVCSEC" and mnt[0]["where"] == "/run/choir-secrets" and mnt[0]["type"] == "ext4"
      and mnt[0]["options"] == "ro,nodev,nosuid,noexec" and mnt[0]["mountConfig"].get("DirectoryMode") == "0700", mnt)
g2 = ev(head, 'let p = (import (f.outPath + "/nix/service-images.nix") { extraModules = [ { choirService.secrets = [ "alpha-key" ]; systemd.services.probe-workload.serviceConfig.User = "nobody"; } ]; }).probe; in p.guest')
g3 = ev(head, 'let p = (import (f.outPath + "/nix/service-images.nix") { extraModules = [ { choirService.secrets = [ "alpha-key" ]; systemd.services.probe-workload.serviceConfig = { User = "nobody"; LoadCredential = "k:/run/choir-secrets/alpha-key"; }; } ]; }).probe; in p.guest')
check("E12 the consumer: a root workload with secrets passes, a non-root workload without LoadCredential is refused at evaluation, one with LoadCredential passes",
      g1["failedAssertions"] == [] and len(g2["failedAssertions"]) == 1 and "cannot read /run/choir-secrets" in g2["failedAssertions"][0] and g3["failedAssertions"] == [],
      (g1["failedAssertions"], g2["failedAssertions"], g3["failedAssertions"]))
hs = g1["healthServiceConfig"]
check("E12 the health responder runs as root (no User, no DynamicUser): the secrets root is 0700 root, so a check as anyone else would be 503 for ever",
      "User" not in hs and "Group" not in hs and not hs.get("DynamicUser", False), hs)
check("E12 the health responder is given exactly the names", g1["healthEnvironment"].get("CHOIR_SERVICE_SECRETS") == "alpha-key beta-key", g1["healthEnvironment"])

# --- W3: the podcast worker's image --------------------------------------------------------------
WIMG = 'let w = (import (f.outPath + "/nix/service-images.nix") { })."podcast-worker"; in { out = w.image.outPath; drv = w.image.drvPath; id = w.id; }'
w0 = ev(head, WIMG)
def wvariant(name, rel, text):
    d = f"{tmp}/{name}"; shutil.copytree(head, d, symlinks=True)
    with open(f"{d}/{rel}", "a") as fh: fh.write(text)
    return ev(d, WIMG)
wd, wg, wl = wvariant("wdocs2", "docs/system-map.md", "\nA docs-only change.\n"), wvariant("wgo", "internal/proxy/handlers.go", "\n// An unrelated change.\n"), wvariant("wlisted", "internal/podcastmatch/" + sorted(f for f in os.listdir("internal/podcastmatch") if f.endswith(".go") and not f.endswith("_test.go"))[0], "\n// A change inside a listed directory.\n")
check("W3-1 the worker image's output path and id are equal across a docs-only change", wd["out"] == w0["out"] and wd["id"] == w0["id"], (short(w0["out"]), short(wd["out"])))
check("W3-1 the worker image's output path and id are equal across a Go change outside the listed directories", wg["out"] == w0["out"] and wg["id"] == w0["id"], (short(w0["out"]), short(wg["out"])))
check("W3-1 control: a change inside a listed directory moves the worker image's output path (the check can fail)", wl["out"] != w0["out"], short(wl["out"]))
check("W3-1 the .drv does move with the unrelated Go change (why the gate reads the output path)", wg["drv"] != w0["drv"], short(wg["drv"]))
print(f"     service image podcast-worker: id {w0['id'][:12]} out {short(w0['out'])}")

WCFG = r'''
let
  c = (import (f.outPath + "/nix/service-images.nix") { })."podcast-worker".config;
  s = c.systemd.services;
  feeds = s.go-choir-podcast-worker.serviceConfig; decode = s.go-choir-podcast-decode.serviceConfig;
in {
  feedsCred = feeds.LoadCredential or null;
  decodeCred = decode.LoadCredential or null;
  decodeNet = decode.PrivateNetwork or null;
  decodeScriptNamesKey = builtins.match ".*(podcast-api-key|CREDENTIALS_DIRECTORY|choir-secrets).*" s.go-choir-podcast-decode.script != null;
  failed = map (a: a.message) (builtins.filter (a: !a.assertion) c.assertions);
  mounts = map (m: { inherit (m) what where type options; }) c.systemd.mounts;
  nameservers = c.networking.nameservers; resolved = c.services.resolved.enable;
  nftables = c.networking.nftables.enable;
  fence = c.choirPodcastWorker.fenceRules; ports = c.choirPodcastWorker.ownAddressTcpPorts;
  workload = c.choirService.workloadUnit; secrets = c.choirService.secrets;
  jobs = c.choirPodcastWorker.jobs; spool = c.choirPodcastWorker.spoolGiB; floor = c.choirPodcastWorker.spoolFloorGiB;
  workerId = c.choirPodcastWorker.workerId; maxEpisodes = c.choirPodcastWorker.maxEpisodes;
  enableIntake = c.choirPodcastWorker.enableIntake; localTracksOnly = c.choirPodcastWorker.localTracksOnly; enableRepair = c.choirPodcastWorker.enableRepair;
  server = c.choirPodcastWorker.server; homeProxyPort = c.choirPodcastWorker.homeProxyPort;
  hasApiProxy = s ? "go-choir-podcast-api-proxy";
  apiProxyDynUser = if s ? "go-choir-podcast-api-proxy" then s.go-choir-podcast-api-proxy.serviceConfig.DynamicUser or false else false;
  apiProxyCred = if s ? "go-choir-podcast-api-proxy" then s.go-choir-podcast-api-proxy.serviceConfig.LoadCredential or null else null;
  apiProxyInaccessible = if s ? "go-choir-podcast-api-proxy" then s.go-choir-podcast-api-proxy.serviceConfig.InaccessiblePaths or [] else [];
  apiProxyListen = if c.systemd.sockets ? "go-choir-podcast-api-proxy" then c.systemd.sockets.go-choir-podcast-api-proxy.socketConfig.ListenStream or null else null;
  feedsIpAllow = feeds.IPAddressAllow or [];
  uids = map (n: c.users.users.${n}.uid) [ "go-choir-podcast-worker" "go-choir-podcast-decode" "go-choir-podcast-models" ];
  sourceDirs = c.system.build.podcastWorkerSourceDirs;
  health = c.systemd.services.choir-service-health.environment;
}
'''
wc = ev(head, WCFG)
wcb = ev(head, WCFG.replace('"podcast-worker"', '"podcast-worker-b"'))
check("W3-4 the feeds unit loads the key from /run/choir-secrets and the decode unit has no credential, no key path and no network",
      wc["feedsCred"] == "podcast-api-key:/run/choir-secrets/podcast-api-key" and wc["decodeCred"] is None and wc["decodeNet"] is True and wc["decodeScriptNamesKey"] is False, wc)
check("W3-4 every assertion of the guest holds and there is no nftables manager", wc["failed"] == [] and wc["nftables"] is False, wc["failed"])
vl = [m for m in wc["mounts"] if m["where"] == "/var/lib"]
check("W3-4 /var/lib is the bind mount of /mnt/persistent/var-lib", len(vl) == 1 and vl[0]["what"] == "/mnt/persistent/var-lib" and vl[0]["options"] == "bind", wc["mounts"])
check("W3-4 the image has no own-address port and its fence has no empty set (an empty `tcp dport {  }` fails to load and feeds never starts)", wc["ports"] == [] and re.search(r"\{\s*\}", wc["fence"]) is None and 'oifname "lo" reject' in wc["fence"], (wc["ports"], wc["fence"]))
check("W3-4 the secrets drive is mounted for the key's name and the health responder is given it", any(m["where"] == "/run/choir-secrets" and m["options"].startswith("ro,") for m in wc["mounts"]) and wc["secrets"] == ["podcast-api-key"] and wc["health"].get("CHOIR_SERVICE_SECRETS") == "podcast-api-key", (wc["mounts"], wc["health"]))
check("W3-4 two public nameservers and no resolved", len(wc["nameservers"]) == 2 and wc["resolved"] is False, wc["nameservers"])
check("W3-4 the workload is the decode unit; seven tstt jobs, workerId podcast-worker, maxEpisodes 150, localTracksOnly true, a 4 GiB spool, a 1 GiB floor",
      wc["workload"] == "go-choir-podcast-decode.service" and wc["hasApiProxy"] is False and wc["feedsIpAllow"] == []
      and (wc["jobs"], wc["spool"], wc["floor"], wc["workerId"], wc["maxEpisodes"], wc["enableIntake"], wc["localTracksOnly"], wc["enableRepair"]) == (7, 4, 1, "podcast-worker", 150, True, True, True), wc)
check("W3-4b podcast-worker-b (Node B secondary) evaluates cleanly with 5 tstt jobs, workerId podcast-worker-b, intake=false, localTracksOnly=true, repair=false, and zero-credential loopback home proxy to :8082",
      wcb["failed"] == [] and wcb["workload"] == "go-choir-podcast-decode.service" and wcb["feedsCred"] == "podcast-api-key:/run/choir-secrets/podcast-api-key"
      and wcb["decodeCred"] is None and wcb["decodeNet"] is True
      and wcb["server"] == "http://127.0.0.1:18082" and wcb["homeProxyPort"] == 18082 and wcb["ports"] == [18082]
      and wcb["feedsIpAllow"] == ["127.0.0.1/32"] and 'oifname "lo" tcp dport { 18082 } accept' in wcb["fence"]
      and wcb["hasApiProxy"] is True and wcb["apiProxyDynUser"] is True and wcb["apiProxyCred"] is None
      and wcb["apiProxyListen"] == "127.0.0.1:18082" and "-/run/choir-secrets" in wcb["apiProxyInaccessible"]
      and (wcb["jobs"], wcb["spool"], wcb["floor"], wcb["workerId"], wcb["maxEpisodes"], wcb["enableIntake"], wcb["localTracksOnly"], wcb["enableRepair"]) == (5, 4, 1, "podcast-worker-b", 150, False, True, False), wcb)
check("W3-4 the module's users have fixed ids", all(isinstance(u, int) for u in wc["uids"]) and len(set(wc["uids"])) == 3, wc["uids"])
check("W3-4 the package set carries the listed source directories (that the narrow source is used is W3-1's control)", wc["sourceDirs"] == [l.split("#")[0].strip() for l in open("nix/services/podcast-worker-go-dirs.txt") if l.split("#")[0].strip()], wc["sourceDirs"])


# --- BV3: the builder image and the host's minting unit ---------------------------------------------
BIMG = 'let w = (import (f.outPath + "/nix/service-images.nix") { }).builder; in { out = w.image.outPath; drv = w.image.drvPath; id = w.id; }'
b0 = ev(head, BIMG)
def bvariant(name, rel, text):
    d = f"{tmp}/{name}"; shutil.copytree(head, d, symlinks=True)
    with open(f"{d}/{rel}", "a") as fh: fh.write(text)
    return ev(d, BIMG)
bd = bvariant("bdocs", "docs/system-map.md", "\nA docs-only change.\n")
bg = bvariant("bgo", "internal/proxy/handlers.go", "\n// An unrelated change.\n")
def breplace(name, rel, old, new):
    d = f"{tmp}/{name}"; shutil.copytree(head, d, symlinks=True)
    t = open(f"{d}/{rel}").read(); assert old in t
    open(f"{d}/{rel}", "w").write(t.replace(old, new))
    return ev(d, BIMG)
bl = breplace("blisted", "nix/services/builder.nix", 'RuntimeMaxSec = "23400s"', 'RuntimeMaxSec = "23401s"')
check("B-1 the builder image's output path and id are equal across a docs-only change", bd["out"] == b0["out"] and bd["id"] == b0["id"], (short(b0["out"]), short(bd["out"])))
check("B-1 the builder image's output path and id are equal across an unrelated Go change", bg["out"] == b0["out"] and bg["id"] == b0["id"], (short(b0["out"]), short(bg["out"])))
check("B-1 control: a change in nix/services/builder.nix moves the builder image's output path (the check can fail)", bl["out"] != b0["out"], short(bl["out"]))
print(f"     service image builder: id {b0['id'][:12]} out {short(b0['out'])}")

BCFG = r"""
let
  c = (import (f.outPath + "/nix/service-images.nix") { }).builder.config;
  s = c.systemd.services;
  run = s.choir-builder-runner;
  rc = run.serviceConfig;
  asList = v: if builtins.isList v then v else [ v ];
in {
  failed = map (a: a.message) (builtins.filter (a: !a.assertion) c.assertions);
  secrets = c.choirService.secrets; workload = c.choirService.workloadUnit;
  runUser = rc.User or "root"; runCred = rc.LoadCredential or null; runStart = rc.ExecStart; runNoNewPrivs = rc.NoNewPrivileges or false;
  runEnvFile = rc.EnvironmentFile or null; runRestart = rc.Restart or null; runMax = rc.RuntimeMaxSec or null;
  runInaccessible = rc.InaccessiblePaths or [ ]; runUnit = run.unitConfig; runEnv = run.environment;
  runWanted = run.wantedBy; unitNames = builtins.attrNames s;
  overlayPath = c.microvm.writableStoreOverlay;
  fs = builtins.mapAttrs (n: v: { inherit (v) fsType neededForBoot; options = v.options; }) (lib.filterAttrs (n: _: builtins.elem n [ "/nix/store" "/nix/.ro-store" "/mnt/persistent" ]) c.fileSystems);
  daemon = c.systemd.services.nix-daemon.enable;
  nixSettings = { inherit (c.nix.settings) trusted-users sandbox; };
  jobPath = run.environment.PATH;
  nixdTmp = c.systemd.services.nix-daemon.environment.TMPDIR;
  guestJson = builtins.toJSON { inherit (c.choirService) secrets workloadUnit; runner = { inherit (run) environment unitConfig; serviceConfig = builtins.removeAttrs rc [ "ExecStart" "ExecStartPre" ]; }; };
}
"""
bc = ev(head, BCFG)
check("B-2 every assertion of the builder guest holds", bc["failed"] == [], bc["failed"])
check("B-2 the secrets list is exactly [jit-config] (no App key, deploy, AWS, restic or ssh key) and the workload is the runner",
      bc["secrets"] == ["jit-config"] and bc["workload"] == "choir-builder-runner.service", bc["secrets"])
bsrc = open("nix/services/builder.nix").read()
check("B-2 the guest never sees the key's path or name: not in the image's file, not in the runner unit's text",
      not re.search(r"(?i)app-key|github-runner-app|\.pem", bsrc) and not re.search(r"(?i)app-key|github-runner-app|\.pem|PRIVATE KEY|BEGIN [A-Z ]*KEY", bc["guestJson"]), bc["guestJson"][:300])
check("B-3 the runner is not root and loads the one credential by LoadCredential; the drive's path is only that line and the hidden path",
      bc["runUser"] == "runner" and bc["runCred"] == "jit-config:/run/choir-secrets/jit-config" and "choir-secrets" not in bc["runStart"]
      and "/run/choir-secrets" in bc["runInaccessible"] and bc["runNoNewPrivs"] is True and bc["runEnvFile"] is None, (bc["runUser"], bc["runCred"], bc["runStart"]))
check("B-3 one job per boot: the guest powers off when the runner ends, well or badly, and the unit never restarts; the time is bounded",
      bc["runUnit"].get("SuccessAction") == "poweroff" and bc["runUnit"].get("FailureAction") == "poweroff" and bc["runRestart"] == "no"
      and re.fullmatch(r"\d+s", str(bc["runMax"])) and int(bc["runMax"][:-1]) <= 6 * 3600 + 3600, (bc["runUnit"], bc["runRestart"], bc["runMax"]))
envtext = json.dumps(bc["runEnv"])
check("B-3 the runner unit's environment names no key or credential", not re.search(r"(?i)api[-_]?key|CREDENTIALS|secret|token|jitconfig|PRIVATE KEY|BEGIN [A-Z ]*KEY", envtext), envtext)
ns, ro, pers = bc["fs"]["/nix/store"], bc["fs"]["/nix/.ro-store"], bc["fs"]["/mnt/persistent"]
check("B-4 /nix/store is an overlay over the read-only erofs store with its upper layer and work directory on the data disk, mounted in the initrd",
      bc["overlayPath"] == "/mnt/persistent/nix-rw" and ns["fsType"] == "overlay" and "upperdir=/sysroot/mnt/persistent/nix-rw/store" in ns["options"] and "lowerdir=/sysroot/nix/.ro-store" in ns["options"]
      and ro["fsType"] == "erofs" and "ro" in ro["options"] and pers["neededForBoot"] is True and ns["neededForBoot"] is True, bc["fs"])
check("B-4 the nix daemon is on, root is the only trusted user, the sandbox is on, and builds use the data disk for TMPDIR",
      bc["daemon"] is True and sorted(set(bc["nixSettings"]["trusted-users"])) == ["root"] and bc["nixSettings"]["sandbox"] is True and bc["nixdTmp"] == "/var/lib/nix-build-tmp", bc["nixSettings"])
pp = bc["jobPath"]
check("B-5 the job's PATH carries Go, git, nix and PostgreSQL 17", all(re.search(x, pp) for x in (r"-go-1\.", r"-git-\d", r"-nix-\d", r"-postgresql-17\.")), pp)

BHOST = r"""
let
  pk = f.inputs.nixpkgs.legacyPackages.x86_64-linux;
  sys = import (f.inputs.nixpkgs + "/nixos/lib/eval-config.nix") {
    system = "x86_64-linux";
    modules = [
      (f.outPath + "/nix/builder-jit.nix")
      { fileSystems."/" = { device = "x"; fsType = "ext4"; }; boot.loader.grub.enable = false; system.stateVersion = "26.11";
        choirBuilderJit = { package = pk.hello; org = "an-org"; appId = 123; runnerGroupId = 3; keyFile = KEYFILE; }; }
    ];
  };
  c = sys.config; u = c.systemd.services.choir-builder-jit; sc = u.serviceConfig;
in {
  tmpfiles = c.systemd.tmpfiles.rules;
  start = sc.ExecStart; user = sc.User; type = sc.Type; caps = sc.CapabilityBoundingSet; umask = sc.UMask;
  rw = sc.ReadWritePaths; strict = sc.ProtectSystem; priv = sc.NoNewPrivileges; af = sc.RestrictAddressFamilies;
  env = u.environment; envFile = sc.EnvironmentFile or null;
  pathUnit = c.systemd.paths.choir-builder-jit.pathConfig; timer = c.systemd.timers.choir-builder-jit.timerConfig;
  failed = map (a: a.message) (builtins.filter (a: !a.assertion) c.assertions);
  noCore = sc.LimitCORE;
}
"""
bh = ev(head, BHOST.replace("KEYFILE", '"/var/lib/go-choir/secrets/github-runner-app/app-key.pem"'))
# B-6 negative: a string made from a path value carries store context and must be refused (fails without the assertion)
bhn = ev(head, BHOST.replace("KEYFILE", '"${f.outPath}/flake.nix"'))
check("B-6 negative: a key path interpolated from a store path is refused by an assertion (the key would be copied into the store)",
      len(bhn["failed"]) == 1 and "store" in bhn["failed"][0], bhn["failed"])
check("B-6 the minter has no core file (LimitCORE=0)", bh["noCore"] == 0, bh["noCore"])
JD = "/var/lib/go-choir/service-secrets/builder"
check("B-6 the host module evaluates and its assertions hold", bh["failed"] == [], bh["failed"])
check("B-6 the directory is made 0700 root and the config lands in it", f"d {JD} 0700 root root -" in bh["tmpfiles"] and f"--out {JD}/jit-config" in bh["start"], (bh["tmpfiles"], bh["start"]))
check("B-6 the command names the group id 3, the labels, --if-absent and the key path once; the key path is a string, not a store path",
      "--runner-group-id 3" in bh["start"] and "--labels self-hosted,linux,x64,choir-builder" in bh["start"] and "--if-absent" in bh["start"]
      and bh["start"].count("/var/lib/go-choir/secrets/github-runner-app/app-key.pem") == 1 and "--key-file /var/lib/go-choir/secrets/github-runner-app/app-key.pem" in bh["start"]
      and not re.search(r"/nix/store/[a-z0-9]{32}-[^ ]*app-key", bh["start"]), bh["start"])
check("B-6 root with an empty capability set, umask 0077, a strict system whose one writable path is that directory, inet only, no environment file",
      bh["user"] == "root" and bh["caps"] == "" and bh["umask"] == "0077" and bh["strict"] == "strict" and bh["rw"] == [JD] and bh["priv"] is True
      and sorted(bh["af"]) == ["AF_INET", "AF_INET6"] and bh["envFile"] is None and bh["type"] == "oneshot", bh)
check("B-6 it runs again when the directory changes (a consumed config's removal) and on a timer that is also the retry",
      bh["pathUnit"].get("PathChanged") == JD and bh["pathUnit"].get("Unit") == "choir-builder-jit.service" and bh["timer"].get("OnUnitInactiveSec") == "60s", (bh["pathUnit"], bh["timer"]))
hostimports = sorted(os.path.relpath(os.path.join(d, n), ".") for d, _, ns_ in os.walk("nix") for n in ns_ if n.endswith(".nix") and n not in ("builder-jit.nix", "builder-jit-package.nix")
                     and any("builder-jit" in l and not l.lstrip().startswith("#") for l in open(os.path.join(d, n))))
hostimports += [x for x in ("flake.nix",) if any("builder-jit" in l and not l.lstrip().startswith("#") for l in open(x))]
check("B-7 no host module imports the minting unit (nothing outside its own two files names it)", hostimports == [], hostimports)
check("B-7 the builder is not declared: home's catalog has no builder row and Node A's ceiling has no builder entry",
      "builder" not in [r["name"] for r in json.loads(h["headCatalog"])["services"]] and "builder" not in json.loads(h["headCeiling"])["services"], h["headCatalog"][:200])

# --- M-1..M-6: Matrix homeserver service VMs (matrix-tuwunel on node-a, matrix-synapse on node-b) ---
m0 = {
    "tuwunel": {"out": h["tuwunelOut"], "drv": h["tuwunelImageDrv"], "id": h["tuwunelId"]},
    "synapse": {"out": h["synapseOut"], "drv": h["synapseImageDrv"], "id": h["synapseId"]},
}
MIMG_T = 'let t = (import (f.outPath + "/nix/service-images.nix") { })."matrix-tuwunel"; in { out = t.image.outPath; drv = t.image.drvPath; id = t.id; }'
MIMG_S = 'let s = (import (f.outPath + "/nix/service-images.nix") { })."matrix-synapse"; in { out = s.image.outPath; drv = s.image.drvPath; id = s.id; }'
def mvariant(name, rel, text):
    d = f"{tmp}/{name}"; shutil.copytree(head, d, symlinks=True)
    with open(f"{d}/{rel}", "a") as fh: fh.write(text)
    return {"tuwunel": ev(d, MIMG_T), "synapse": ev(d, MIMG_S)}
md = mvariant("mdocs", "docs/system-map.md", "\nA docs-only change.\n")
mg = mvariant("mgo", "internal/proxy/handlers.go", "\n// An unrelated Go change.\n")
check("M-1 matrix-tuwunel and matrix-synapse image output paths and ids are equal across a docs-only change",
      md["tuwunel"] == m0["tuwunel"] and md["synapse"] == m0["synapse"], (m0, md))
check("M-1 matrix-tuwunel and matrix-synapse image output paths and ids are equal across an unrelated Go change",
      mg["tuwunel"] == m0["tuwunel"] and mg["synapse"] == m0["synapse"], (m0, mg))
print(f"     service image matrix-tuwunel: id {m0['tuwunel']['id'][:12]}  matrix-synapse: id {m0['synapse']['id'][:12]}")

mt, ms = h["tuwunelCfg"], h["synapseCfg"]
WANT_SECRETS = ["login-jwt-pub", "registration-shared-secret"]
check("M-2 matrix-tuwunel guest evaluates with zero failed assertions, httpPort 8008, fixed UID/GID 3901, /var/lib bind-mount, static resolvers, and LoadCredential secrets",
      mt["failed"] == [] and mt["workload"] == "matrix-tuwunel.service" and mt["httpPort"] == 8008
      and mt["secrets"] == WANT_SECRETS
      and mt["healthEnv"].get("CHOIR_SERVICE_SECRETS") == "login-jwt-pub registration-shared-secret"
      and mt["loadCred"] == ["login-jwt-pub:/run/choir-secrets/login-jwt-pub", "registration-shared-secret:/run/choir-secrets/registration-shared-secret"]
      and any(m["where"] == "/var/lib" and m["what"] == "/mnt/persistent/var-lib" and m["options"] == "bind" for m in mt["mounts"])
      and any(m["where"] == "/run/choir-secrets" and m["options"].startswith("ro,") for m in mt["mounts"])
      and len(mt["nameservers"]) == 2 and mt["resolved"] is False
      and (mt["uid"], mt["gid"]) == (3901, 3901)
      and mt["serverName"] == "matrix-a.choir-ip.com" and mt["port"] == 8008
      and not mt["jwtPub"].startswith("/nix/store") and not mt["regSecret"].startswith("/nix/store"), mt)

def drv_structured_value(drv_path):
    raw = json.loads(nix("derivation", "show", drv_path))
    dervs = raw.get("derivations", raw)
    entry = next(iter(dervs.values()))
    return entry["structuredAttrs"]["value"]

def render_toml_dict(d, prefix=()):
    lines = []
    scalars = [(k, v) for k, v in sorted(d.items()) if not isinstance(v, dict)]
    tables = [(k, v) for k, v in sorted(d.items()) if isinstance(v, dict)]
    if prefix and scalars:
        lines.append("[" + ".".join(prefix) + "]")
    for k, v in scalars:
        if isinstance(v, bool):
            lines.append(f"{k} = {'true' if v else 'false'}")
        elif isinstance(v, (int, float)):
            lines.append(f"{k} = {v}")
        elif isinstance(v, str):
            lines.append(f"{k} = {json.dumps(v)}")
        elif isinstance(v, list):
            lines.append(f"{k} = {json.dumps(v)}")
    for k, v in tables:
        if lines:
            lines.append("")
        lines.extend(render_toml_dict(v, prefix + (k,)))
    return lines

tuwunel_base_val = drv_structured_value(mt["baseConfigDrv"])
tuwunel_jwt_val = drv_structured_value(mt["jwtConfigDrv"])
tuwunel_base_toml = "\n".join(render_toml_dict(tuwunel_base_val)) + "\n"
tuwunel_jwt_toml = "\n".join(render_toml_dict(tuwunel_jwt_val)) + "\n"
tuwunel_runtime_toml = tuwunel_base_toml + "\n" + tuwunel_jwt_toml + 'key = """\n-----BEGIN PUBLIC KEY-----\nTEST\n-----END PUBLIC KEY-----\n"""\n'
tuwunel_parsed = tomllib.loads(tuwunel_runtime_toml)
tg = tuwunel_parsed["global"]
want_flat_lines = [
    "login_with_password = false",
    "allow_registration = false",
    "registration_shared_secret_file =",
    "allow_local_presence = false",
    "allow_incoming_presence = false",
    "allow_outgoing_presence = false",
    "allow_public_room_directory_over_federation = false",
    "error_on_unknown_config_opts = true",
]
forbid_nested_tables = [
    "[global.authentication",
    "[global.registration]",
    "[global.presence]",
    "[global.directory",
]
check("M-2b matrix-tuwunel 1.9.4 TOML uses exact flat [global] keys, sets error_on_unknown_config_opts = true, omits 2.x nested tables, and parses cleanly as single-[global.jwt] TOML 1.0",
      all(s in tuwunel_base_toml for s in want_flat_lines)
      and not any(s in tuwunel_base_toml for s in forbid_nested_tables)
      and tg["login_with_password"] is False
      and tg["allow_registration"] is False
      and tg["registration_shared_secret_file"] == "/run/credentials/matrix-tuwunel.service/registration-shared-secret"
      and tg["allow_local_presence"] is False
      and tg["allow_incoming_presence"] is False
      and tg["allow_outgoing_presence"] is False
      and tg["allow_public_room_directory_over_federation"] is False
      and tg["error_on_unknown_config_opts"] is True
      and tg["trusted_servers"] == []
      and tg["jwt"]["enable"] is True and tg["jwt"]["algorithm"] == "EdDSA" and tg["jwt"]["format"] == "EDDSA"
      and tg["jwt"]["register_user"] is False and tg["jwt"]["require_exp"] is True
      and mt["baseConfigDrv"] in closure(h["tuwunelImageDrv"]) and mt["jwtConfigDrv"] in closure(h["tuwunelImageDrv"]),
      tuwunel_base_toml)
check("M-3 matrix-synapse guest evaluates with zero failed assertions, PostgreSQL 17, httpPort 8008, fixed UIDs/GIDs, /var/lib bind-mount, tmpfiles, static resolvers, LoadCredential secrets, and Scripta invariants",
      ms["failed"] == [] and ms["workload"] == "matrix-synapse.service" and ms["httpPort"] == 8008
      and ms["secrets"] == WANT_SECRETS
      and ms["healthEnv"].get("CHOIR_SERVICE_SECRETS") == "login-jwt-pub registration-shared-secret"
      and ms["loadCred"] == ["login-jwt-pub:/run/choir-secrets/login-jwt-pub", "registration-shared-secret:/run/choir-secrets/registration-shared-secret"]
      and any(m["where"] == "/var/lib" and m["what"] == "/mnt/persistent/var-lib" and m["options"] == "bind" for m in ms["mounts"])
      and any(m["where"] == "/run/choir-secrets" and m["options"].startswith("ro,") for m in ms["mounts"])
      and "d /var/lib/matrix-synapse 0750 matrix-synapse matrix-synapse -" in ms["tmpfiles"]
      and "d /var/lib/matrix-synapse/media_store 0750 matrix-synapse matrix-synapse -" in ms["tmpfiles"]
      and len(ms["nameservers"]) == 2 and ms["resolved"] is False
      and ms["pgEnable"] is True and ms["pgPkg"].startswith("17.")
      and (ms["synUid"], ms["synGid"], ms["pgUid"], ms["pgGid"]) == (224, 224, 71, 71)
      and "jwt" in ms["synExtras"]
      and ms["synSettings"] == {
          "server_name": "matrix-b.choir-ip.com",
          "enable_registration": False,
          "password_enabled": "only_for_reauth",
          "url_preview_enabled": False,
          "presence_enabled": False,
          "enable_metrics": False,
          "trusted_key_servers": [],
      }
      and not ms["jwtPub"].startswith("/nix/store") and not ms["regSecret"].startswith("/nix/store"), ms)

bad_t = declared_ok(h["headCatalog"], h["nodeACeiling"], h["headHomeEnv"], h["nodeASiteEnv"], services="matrix-tuwunel", site="node-a", shape=TUWUNEL_SHAPE)
bad_s = declared_ok(h["headCatalog"], h["homeCeiling"], h["headHomeEnv"], None, services="matrix-synapse", site="node-b", shape=SYNAPSE_SHAPE)
check("M-4 matrix-tuwunel catalog row and Node A ceiling match every contract field (2 vCPU, 512 MiB, 4 GiB, health 8090, httpIngress 8008->18008, reach dns+80/443, secrets in ceiling only)", not bad_t, bad_t)
check("M-4 matrix-synapse catalog row and Node B (home) ceiling match every contract field (2 vCPU, 1024 MiB, 8 GiB, health 8091, httpIngress 8008->18009, reach dns+80/443, secrets in ceiling only)", not bad_s, bad_s)
check("M-4 home materializes matrix-synapse and podcast-worker-b, and Node B budget holds both (5760 <= 6144 MiB, 16 <= 64 GiB)",
      activation_ok(h["homeActivation"], [h["synapseId"], h["workerBId"]])
      and json.loads(h["homeCeiling"])["budget"]["mem_mib"] == 6144
      and not budget_bad((1024 + 64) + (4608 + 64), json.loads(h["homeCeiling"])["budget"]["mem_mib"], 8 + 8, json.loads(h["homeCeiling"])["budget"]["disk_gib"]),
      (h["homeActivation"], h["homeCeiling"]))

def matrix_vhost_ok(vhost_text, host, host_port):
    return (
        f"handle /.well-known/matrix/server" in vhost_text
        and f'"m.server":"{host}:443"' in vhost_text
        and f"handle /.well-known/matrix/client" in vhost_text
        and f'"base_url":"https://{host}"' in vhost_text
        and "header Access-Control-Allow-Origin *" in vhost_text
        and "handle /_synapse/admin/*" in vhost_text
        and 'respond "forbidden" 403' in vhost_text
        and "handle /_matrix/*" in vhost_text
        and f"reverse_proxy 127.0.0.1:{host_port}" in vhost_text
        and 'respond "not found" 404' in vhost_text
    )
check("M-5 Node A stand-in emits matrix-a.choir-ip.com Caddy vhost (.well-known with CORS, 403 /_synapse/admin/*, /_matrix/* -> 127.0.0.1:18008, 404 fallback) and auto_https ignore_loaded_certs",
      h["nodeACaddyEnable"] is True
      and "auto_https ignore_loaded_certs" in h["nodeACaddyGlobal"]
      and matrix_vhost_ok(h["nodeAMatrixVhost"], "matrix-a.choir-ip.com", 18008),
      (h["nodeACaddyGlobal"], h["nodeAMatrixVhost"]))
check("M-5 Node B (home) emits matrix-b.choir-ip.com Caddy vhost and exports it in choirHome.edgeUpstreams.hosts",
      set(h["homeVhosts"]) == set(h["homeEdgeHosts"]) and "matrix-b.choir-ip.com" in h["homeVhosts"]
      and matrix_vhost_ok(h["homeMatrixVhost"], "matrix-b.choir-ip.com", 18009),
      (h["homeVhosts"], h["homeEdgeHosts"], h["homeMatrixVhost"]))

shutil.rmtree(tmp, ignore_errors=True)
if fail:
    print("FAILED: " + ", ".join(fail)); sys.exit(1)
print("service image eval: all checks pass (evaluated, not built: the images were never built on this machine)")
