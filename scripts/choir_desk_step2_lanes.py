#!/usr/bin/env python3
"""Choir desk step 2: a lane's first CI run and the jobs that fail, read only.

Step 1 (scripts/choir_desk_step1.py) read main's CI and found 7 new code
breaks in 14 days, too few to tell a desk from a base rate. The checkpoint
(docs/design/world-machine-checkpoint-2026-12-10.md, section 5) left lane runs
unmeasured: how many first runs there are, how often they fail, which jobs
fail, and whether the failing job is one the lane could have run first.

A lane is a branch `lane/<name>` (never `lane/land-*`, which CI does not run).
Its runs are the CI workflow's `push` runs on that branch. `land-verify/*`
runs are landing candidates, not lanes; they are counted apart and never
mixed in. The window is --days days ending at --until; the same number of days
before it is read only to know whether a lane is new and what its previous run
was.

  scripts/choir_desk_step2_lanes.py --until 2026-12-10T01:10:23Z   the run of 2026-12-10
  scripts/choir_desk_step2_lanes.py --until ... --fails            each failed first-attempt lane run, its jobs and handles

Definitions (each is one way to read the question, stated so it can be argued):
  outcome   the run's conclusion on its FIRST attempt (attempts/1 when a run was
            re-run); cancelled, skipped and unfinished runs are not scored.
  first     a lane's first run: its earliest run of any status, with no run of
            the same branch in the lead-in. It is scored only if that run
            finished success or failure.
  push      the commits between the lane's previous run and this run's head
            (git; every lane head is in the local clone). A first run, or one
            after a rebase, spans the lane's commits since main as main stood
            at the run's time. "Code-changing" is Step 1's test: a changed path
            outside docs/, top-level *.md, skills/ (except Go files) and scripts/.
  root job  a failed job other than the aggregate "Go Vet + Test + Build", which
            fails whenever a job it needs fails.
  category  G a job whose check is a `run` line of scripts/gates (a lane can run
              scripts/gates; the Nix Evaluation job needs nix);
            T a job that is a local go vet, go build, go test, bun test, pnpm
              build or a script runnable by hand (doccheck, receipts swap);
            C a job that needs the runner, root, a CI merge base or GitHub state;
            A the aggregate; R report-only;
            I an infrastructure failure: the failed step is an install, set up,
              checkout, cache, download, upload or prune step, or no step failed
              (runner lost). The failed step, not the job, decides I.
  A run is "local" if at least one root failure is G or T and not I (an upper
  bound on what a lane could have caught, since a lane may have run the gate
  and the failure may have been of the runner's making); "only local" if every
  root failure is.

No model is called and nothing is written to GitHub or the repository. GitHub
is read through the gh CLI; answers are cached under --data so a rerun is
offline. Failed jobs' logs are read for gate names (`FAIL: <gate>` lines of
scripts/gates), failing tests and packages (`go test -json` "fail" events, and
`--- FAIL:` and `FAIL <package>` lines) and build packages; only that extract is
cached. (The json reading was added after the first run, which read none of the
Go tests; no claim line depends on it.)

Approximations, stated:
  - Step 1's: every path under scripts/ is docs-like; a push's package is the
    one with the most changed files in the code paths (else in all paths).
  - A lane head missing from the local clone has no paths and is left out of
    code splits ("missing" is counted).
  - A rebased push spans all the lane's commits since main, so a later push
    after a rebase can look code-changing for an earlier push's content.
  - A first run whose head is already an ancestor of main at the run's time
    (a lane started at main's head, no new commit) uses its head commit alone.
  - The category table is hand-written below from .github/workflows/ci.yml,
    scripts/gates and scripts/gates-ci-exemptions.txt; the infra test reads step
    names only, so an infrastructure failure inside a test step is not seen.
  - "Could have run" is not "did run": the lane's local record is not read.
  - The window is [until - days, until] on the run's created_at; Step 1's ends at
    its last main push, so the two windows differ by minutes.
  - The Laplace running base rate (1 + failed) / (2 + n) over earlier pushes is
    Step 1's, so the Brier scores compare with it; the job-level rate is over
    (push, job) pairs and counts every job that ran, failure or success.
"""
import argparse
import collections
import datetime as dt
import json
import math
import os
import re
import subprocess
import sys

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
ORDER = ["green", "yellow", "orange", "red", "black"]
CLASS = re.compile(r"\((green|yellow|orange|red|black)\b[^()]*\)\s*$")
ISO = "%Y-%m-%dT%H:%M:%SZ"
CHUNK_DAYS = 3  # the API returns at most 1000 runs for a created range; a chunk that hits it is an error

INFRA_STEP = re.compile(r"(?i)(set up|setup|check ?out|install|put postgresql|cache|prune|download|upload|restore|"
                        r"initiali[sz]e|complete job|^post |^pre )")

# job family (the name with its shard number removed) -> (category, what a lane could have run)
JOBS = [
    (r"^Plan CI Lanes$", "C", "CI planning; its .github/scripts/*-test run in the plan job"),
    (r"^Docs Truth Check$", "T", "scripts/doccheck, by hand"),
    (r"^Landing Gates$", "G", "scripts/gates --ci"),
    (r"^Nix Evaluation Gates( \(shard \d+/4\))?$", "G", "scripts/gates --nix (needs nix)"),
    (r"^Vocabulary Gates$", "G", "the checks of scripts/gates"),
    (r"^Heresy Detector$", "G", "scripts/check-heresies.sh, a run line of scripts/gates"),
    (r"^Desk Protocol Lock$", "G", "go run ./cmd/deskprotocol-lock, a run line of scripts/gates (the fuzz step is CI's)"),
    (r"^Base Packages Are Listed$", "G", "scripts/check-base-packages, a run line of scripts/gates"),
    (r"^Boot Prune Unit Ordering$", "G", "scripts/updater-prune-unit-nix-test.sh, a nix run line of scripts/gates"),
    (r"^Go Vet \+ Build$", "T", "go vet ./..., go build ./cmd/..., lockscope (a run line of scripts/gates)"),
    (r"^Go Test \(", "T", "go test, by hand or scripts/go-test-*-shards"),
    (r"^Autoradio Shared-Code Tests$", "T", "bun test in mobile/AutoradioLab"),
    (r"^Build Frontend$", "T", "pnpm build in frontend/"),
    (r"^Receipts Index Swap Script$", "T", "scripts/receipts-index-swap-test (a throwaway PostgreSQL)"),
    (r"^Guest Floor Digest Is Commit-Free$", "T", "scripts/test-guest-floor-commit-free (nix; exempt from gates)"),
    (r"^Linux Root Proofs$", "C", "needs root, netfilter and network namespaces"),
    (r"^Package Modularity$", "C", "playwright and a CI merge base for the SDK surface"),
    (r"^Go Vet \+ Test \+ Build$", "A", "the aggregate of the jobs it needs"),
    (r"^(govulncheck|npm audit) \(report only\)$", "R", "report only"),
    (r"^(Build Differential SBOM Candidate|Accept Differential SBOMs|Publish Rolling Flake|Detect Staging Deploy Impact|"
     r"Prebuild Deploy Artifacts|Deploy to Staging)", "C", "main only; deploy and SBOM"),
    (r"^Node A follows the deploy$", "C", "main only; follows the deploy"),
]
JOBS = [(re.compile(p), c, w) for p, c, w in JOBS]


def family(name):
    return re.sub(r"shard \d+\)", "shard *)", name)


def categorize(name):
    f = family(name)
    for rx, cat, why in JOBS:
        if rx.search(f):
            return cat, why
    return "?", "not in the table"


def git(*a, check=True):
    r = subprocess.run(["git", "-C", REPO, *a], capture_output=True, text=True)
    if check and r.returncode:
        raise RuntimeError(f"git {' '.join(a)}: {r.stderr.strip()}")
    return r.stdout


def have(sha):
    return subprocess.run(["git", "-C", REPO, "cat-file", "-e", sha + "^{commit}"], capture_output=True).returncode == 0


def gh(path, cache, paginate=True, raw=False):
    if os.path.exists(cache):
        return open(cache).read() if raw else json.load(open(cache))
    cmd = ["gh", "api"] + (["--paginate", "--slurp"] if paginate else []) + (["--allow-escape-sequences"] if raw else []) + [path]
    out = subprocess.run(cmd, capture_output=True, text=True)
    if out.returncode:
        raise RuntimeError(f"gh api {path}: {out.stderr.strip()[:300]}")
    if raw:
        open(cache, "w").write(out.stdout)
        return out.stdout
    data = json.loads(out.stdout)
    json.dump(data, open(cache, "w"))
    return data


def docs_like(p):
    if p.startswith("docs/") or ("/" not in p and p.endswith(".md")):
        return True
    if p.startswith("skills/") and not p.endswith((".go", "go.mod", "go.sum")):
        return True
    return p.startswith("scripts/")


def pkg(p):
    parts = p.split("/")
    return "/".join(parts[:2]) if parts[0] in ("internal", "cmd") and len(parts) > 2 else parts[0]


def pathclass(p):
    if p.endswith((".go", "go.mod", "go.sum")):
        return "go"
    for pre, c in (("frontend/", "frontend"), ("mobile/", "mobile"), ("nix/", "nix"), (".github/", "ci"),
                   ("scripts/", "scripts"), ("docs/", "docs"), ("skills/", "docs")):
        if p.startswith(pre):
            return c
    if p.endswith((".nix", "flake.lock")):
        return "nix"
    return "docs" if p.endswith(".md") else "other"


def read_runs(a, lo, hi):
    """All CI push runs created in [lo, hi], in chunks, de-duplicated by id."""
    seen, t = {}, lo
    while t < hi:
        e = min(t + dt.timedelta(days=CHUNK_DAYS), hi)
        tag = f"runs-{t.strftime('%Y%m%dT%H%M%S')}-{e.strftime('%Y%m%dT%H%M%S')}"
        pages = gh(f"repos/{a.repo}/actions/workflows/ci.yml/runs?event=push&per_page=100"
                   f"&created={t.strftime(ISO)}..{e.strftime(ISO)}", os.path.join(a.data, tag + ".json"))
        total = pages[0]["total_count"] if pages else 0
        if total >= 1000:
            sys.exit(f"{tag}: {total} runs reaches the API's 1000 cap; lower CHUNK_DAYS")
        for p in pages:
            for r in p["workflow_runs"]:
                seen[r["id"]] = r
        t = e
    return list(seen.values())


def log_handles(a, job):
    """Gate, test, package and build-package names a failed job's log carries; only the extract is cached."""
    cache = os.path.join(a.data, f"loghandles-{job['id']}.json")
    if os.path.exists(cache):
        return json.load(open(cache))
    try:
        text = gh(f"repos/{a.repo}/actions/jobs/{job['id']}/logs", os.path.join(a.data, f"rawlog-{job['id']}.tmp"), paginate=False, raw=True)
    except RuntimeError as e:
        return {"error": str(e)[:200], "gate": [], "test": [], "pkg": [], "build": []}  # an error is not cached
    else:
        out = {"gate": [], "test": [], "pkg": [], "build": []}
        for line in text.splitlines():
            line = re.sub(r"\x1b\[[0-9;]*[A-Za-z]", "", re.sub(r"^\S+Z ", "", line))
            m = re.match(r"FAIL: (.+)$", line)
            if m:
                out["gate"].append(m.group(1).strip()[:120])
            m = re.match(r"\s*--- FAIL: (\S+)", line)
            if m:
                out["test"].append(m.group(1))
            m = re.match(r"FAIL\s+(github\.com/yusefmosiah/go-choir\S*)\s", line)
            if m:
                out["pkg"].append(m.group(1))
            m = re.search(r'"Action":"fail","Package":"([^"]+)"(?:,"Test":"([^"]+)")?', line)  # go test -json
            if m:
                out["pkg"].append(m.group(1))
                if m.group(2):
                    out["test"].append(m.group(2))
            m = re.match(r"# (github\.com/yusefmosiah/go-choir\S*|command-line-arguments)$", line)
            if m:
                out["build"].append(m.group(1))
        for k in out:
            out[k] = sorted(set(out[k]))[:12]
    try:
        os.remove(os.path.join(a.data, f"rawlog-{job['id']}.tmp"))
    except OSError:
        pass
    json.dump(out, open(cache, "w"))
    return out


def rate(n, d):
    return f"{n}/{d} ({n / d:.1%})" if d else f"{n}/0"


def brier(P, key):
    seen, tot = collections.defaultdict(lambda: [0, 0]), 0.0
    for r in P:
        k = key(r)
        f, n = seen[k]
        o = 1.0 if r["concl"] == "failure" else 0.0
        tot += ((1 + f) / (2 + n) - o) ** 2
        seen[k][0] += int(o)
        seen[k][1] += 1
    return (tot / len(P) if P else float("nan")), seen


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--until", default=dt.datetime.now(dt.timezone.utc).strftime(ISO))
    ap.add_argument("--days", type=int, default=14)
    ap.add_argument("--repo", default="choir-hip/go-choir")
    ap.add_argument("--data", default=os.path.expanduser("~/.cache/choir-desk-step2-lanes"))
    ap.add_argument("--fails", action="store_true")
    a = ap.parse_args()
    os.makedirs(a.data, exist_ok=True)
    until = dt.datetime.strptime(a.until, ISO)
    wstart = until - dt.timedelta(days=a.days)
    lead = wstart - dt.timedelta(days=a.days)

    raw = read_runs(a, lead, until)
    lanes, lv, mainruns = [], [], 0
    for r in raw:
        b = r["head_branch"]
        if r["status"] != "completed":
            continue
        first = r["conclusion"]
        if r["run_attempt"] > 1:
            first = gh(f"repos/{a.repo}/actions/runs/{r['id']}/attempts/1", os.path.join(a.data, f"attempt1-{r['id']}.json"), paginate=False)["conclusion"]
        row = dict(id=r["id"], branch=b, sha=r["head_sha"], concl=first, final=r["conclusion"], attempt=r["run_attempt"],
                   t=dt.datetime.strptime(r["created_at"], ISO))
        if b.startswith("lane/") and not b.startswith("lane/land-"):
            lanes.append(row)
        elif b.startswith("land-verify/"):
            lv.append(row)
        elif b == "main":
            mainruns += 1
    lanes.sort(key=lambda r: (r["t"], r["id"]))
    unfinished = sum(1 for r in raw if r["status"] != "completed" and r["head_branch"].startswith("lane/"))

    # per lane: the previous run (any status) and the lane's first run
    prev_by_lane, order_by_lane = {}, collections.defaultdict(list)
    for r in lanes:
        r["prev"] = prev_by_lane.get(r["branch"])
        r["is_first"] = r["prev"] is None
        prev_by_lane[r["branch"]] = r
        order_by_lane[r["branch"]].append(r)
    win = [r for r in lanes if r["t"] >= wstart]
    # the previous scored result on the same lane, for persistence
    last_scored = {}
    for r in lanes:
        r["prev_state"] = last_scored.get(r["branch"], "none")
        if r["concl"] in ("success", "failure"):
            last_scored[r["branch"]] = "F" if r["concl"] == "failure" else "S"

    # what each push changed
    for r in win:
        r.update(n=0, cls="none", code=None, pkg="none", pc="none", kind="missing", paths=0)
        if not have(r["sha"]):
            continue
        p = r["prev"]
        if p and p["sha"] == r["sha"]:
            r.update(kind="same-sha", code=False, n=0)
            continue
        if p and have(p["sha"]) and subprocess.run(["git", "-C", REPO, "merge-base", "--is-ancestor", p["sha"], r["sha"]]).returncode == 0:
            base, kind = p["sha"], "append"
        else:
            then = git("rev-list", "-1", "--first-parent", f"--before={r['t'].strftime(ISO)}", "origin/main").strip()
            base = git("merge-base", then, r["sha"], check=False).strip() if then else ""
            kind = "first" if p is None else "rebased"
            if not base or base == r["sha"]:
                base, kind = r["sha"] + "^", "head-only" if base == r["sha"] else "no-base"
        if kind == "no-base":
            continue
        subs = git("log", "--format=%s", f"{base}..{r['sha']}", check=False).splitlines() or git("log", "-1", "--format=%s", r["sha"]).splitlines()
        paths = [x for x in git("diff", "--name-only", base, r["sha"], check=False).splitlines() if x]
        cls = [m.group(1) for s in subs for m in [CLASS.search(s)] if m]
        code = [x for x in paths if not docs_like(x)]
        cnt = collections.Counter(pkg(x) for x in (code or paths))
        r.update(kind=kind, n=len(subs), cls=max(cls, key=ORDER.index) if cls else "none", code=bool(code), paths=len(paths),
                 pkg=cnt.most_common(1)[0][0] if cnt else "none",
                 pc="+".join(sorted({pathclass(x) for x in paths})) or "none")

    scored = [r for r in win if r["concl"] in ("success", "failure")]
    for r in scored:
        r["jobs"] = gh(f"repos/{a.repo}/actions/runs/{r['id']}/attempts/1/jobs?per_page=100", os.path.join(a.data, f"jobs-{r['id']}.json"))
        r["jobs"] = [j for page in r["jobs"] for j in page["jobs"]]

    def root_failures(r):
        out = []
        for j in r["jobs"]:
            if j["conclusion"] != "failure":
                continue
            cat, why = categorize(j["name"])
            if cat == "A":
                continue
            step = next((s["name"] for s in j.get("steps", []) if s["conclusion"] == "failure"), None)
            if cat in ("G", "T", "C", "?", "R") and (step is None or INFRA_STEP.search(step)):
                cat = "I"
            out.append(dict(job=j, name=family(j["name"]), cat=cat, step=step or "(no step failed)"))
        return out

    for r in scored:
        r["roots"] = root_failures(r) if r["concl"] == "failure" else []

    if a.fails:
        for r in scored:
            if r["concl"] != "failure":
                continue
            parts = []
            for f in r["roots"]:
                h = log_handles(a, f["job"]) if f["cat"] in ("G", "T") else {}
                tag = "; ".join(f"{k}:{','.join(v[:4])}" for k, v in h.items() if v and k != "error")
                parts.append(f"[{f['cat']}] {f['name']} @ {f['step']}" + (f" ({tag})" if tag else ""))
            print(f"{r['t'].strftime('%m-%d %H:%M')}\t{r['branch']}\t{r['sha'][:9]}\t{'first' if r['is_first'] else 'later'}\t{r['kind']}\t"
                  f"{r['cls']}\t{r['pkg']}\tcode={r['code']}\tprev={r['prev_state']}\tfinal={r['final']}\t" + " | ".join(parts or ["(aggregate only)"]))
        return

    firsts = [r for r in win if r["is_first"]]
    if not scored:
        print(f"no scored lane runs in the window {wstart.strftime(ISO)} .. {until.strftime(ISO)} (lane runs read {len(lanes)})")
        return
    sfirst = [r for r in scored if r["is_first"]]
    lane_names = {r["branch"] for r in win}
    lane_scored = {r["branch"] for r in scored}
    print(f"window {wstart.strftime(ISO)} .. {until.strftime(ISO)} ({a.days} days); lead-in of {a.days} days before it read for each lane's earlier runs")
    print(f"CI push runs read: {len(raw)}; main {mainruns}; land-verify {len(lv)}; lane {len(lanes)} (lead-in {len(lanes) - len(win)}, window {len(win)}); "
          f"lane runs not finished: {unfinished}")
    print(f"\n== volume (lane runs in the window; land-verify left out)")
    print(f"lane runs {len(win)}; scored (success or failure on attempt 1) {len(scored)}; cancelled, skipped or other {len(win) - len(scored)}")
    print(f"distinct lanes with a run {len(lane_names)}; with a scored run {len(lane_scored)}; new in the window (no run in the lead-in) {len(firsts)}; "
          f"new with a scored first run {len(sfirst)}")
    print(f"scored runs by push kind: " + "  ".join(f"{k} {v}" for k, v in collections.Counter(r["kind"] for r in scored).most_common()))
    print(f"land-verify runs in the window: {sum(1 for r in lv if r['t'] >= wstart)}; scored "
          f"{sum(1 for r in lv if r['t'] >= wstart and r['concl'] in ('success', 'failure'))}; failed on the first attempt "
          f"{sum(1 for r in lv if r['t'] >= wstart and r['concl'] == 'failure')}")

    def fails(P):
        return sum(1 for r in P if r["concl"] == "failure")

    code_known = [r for r in scored if r["code"] is not None]
    print(f"\n== first-attempt failure rate")
    L = [("R", "lane first runs", sfirst), ("all", "all lane runs", scored), ("later", "later lane runs (not a lane's first)", [r for r in scored if not r["is_first"]]),
         ("code", "code-changing lane runs", [r for r in code_known if r["code"]]),
         ("code1", "code-changing lane first runs", [r for r in code_known if r["code"] and r["is_first"]]),
         ("nocode", "lane runs that change no code", [r for r in code_known if not r["code"]])]
    rates = {}
    for k, name, P in L:
        rates[k] = (fails(P), len(P))
        print(f"{name}: {rate(fails(P), len(P))}")
    print(f"scored runs with no paths read (head not in the clone): {len(scored) - len(code_known)}")
    print("by mutation class (all lane runs): " + "  ".join(
        f"{k} {fails(v)}/{len(v)}" for k in ORDER + ["none"] for v in [[r for r in scored if r["cls"] == k]] if v))
    print("main, Step 1, same 14 days: all pushes 33/420 (7.9%); code-changing 14/124 (11.3%); new breaks 11, 7 on code")

    print(f"\n== running base-rate Brier (Laplace over earlier runs only; lower is better)")
    for name, P in (("all lane runs", scored), ("lane first runs", sfirst), ("code-changing lane runs", [r for r in code_known if r["code"]])):
        if len(P) < 2:
            continue
        b0, _ = brier(P, lambda r: 0)
        bc, sc = brier(P, lambda r: r["cls"])
        bp, sp = brier(P, lambda r: r["pkg"])
        bcp, _ = brier(P, lambda r: (r["cls"], r["pkg"]))
        bpc, _ = brier(P, lambda r: r["pc"])
        bl, sl = brier(P, lambda r: r["prev_state"])
        bf, _ = brier(P, lambda r: r["is_first"])
        print(f"{name} ({len(P)}): unconditioned {b0:.4f} | class {bc:.4f} | package {bp:.4f} | class and package {bcp:.4f} | "
              f"path class {bpc:.4f} | first-or-later {bf:.4f} | previous run on the same lane {bl:.4f}")
        if name == "all lane runs":
            persist_b0, persist_bl = b0, bl
            print("  previous run on the same lane: " + "  ".join(f"{ {'none': 'none', 'S': 'success', 'F': 'failure'}[k]} {v[0]}/{v[1]}" for k, v in sorted(sl.items())))
            print("  by package (5 or more runs, or any failure): " + "  ".join(
                f"{k} {v[0]}/{v[1]}" for k, v in sorted(sp.items(), key=lambda kv: -kv[1][1]) if v[1] >= 5 or v[0]))
    seen, tot = collections.defaultdict(lambda: [0, 0]), 0.0
    pv = None
    for r in scored:
        o = 1.0 if r["concl"] == "failure" else 0.0
        f, n = seen[pv]
        tot += ((1 + f) / (2 + n) - o) ** 2
        seen[pv][0] += int(o)
        seen[pv][1] += 1
        pv = o
    print(f"previous lane run in time order (any lane), all lane runs: Brier {tot / len(scored):.4f}; after a success {seen[0.0][0]}/{seen[0.0][1]}, after a failure {seen[1.0][0]}/{seen[1.0][1]}")

    # jobs
    print(f"\n== jobs: failed first-attempt lane runs")
    F = [r for r in scored if r["concl"] == "failure"]
    F1 = [r for r in F if r["is_first"]]
    for name, P in (("all lane runs", F), ("lane first runs", F1)):
        cats = collections.Counter()
        runlab = collections.Counter()
        for r in P:
            rc = {f["cat"] for f in r["roots"]}
            for f in r["roots"]:
                cats[f["cat"]] += 1
            if not rc:
                runlab["only the aggregate failed"] += 1
            elif rc <= {"G", "T"}:
                runlab["only local (G or T)"] += 1
            elif rc <= {"I"}:
                runlab["only infrastructure"] += 1
            elif rc <= {"C"}:
                runlab["only CI-only"] += 1
            else:
                runlab["mixed"] += 1
            if rc & {"G", "T"}:
                runlab["at least one local (G or T)"] += 1
        print(f"{name}: {len(P)} failed runs; failed root jobs by category: " + "  ".join(f"{k} {v}" for k, v in sorted(cats.items())))
        print("  runs: " + "  ".join(f"{k} {v}" for k, v in sorted(runlab.items())))
    loc = sum(1 for r in F if {f["cat"] for f in r["roots"]} & {"G", "T"})
    only_inf = sum(1 for r in F if r["roots"] and {f["cat"] for f in r["roots"]} <= {"I"})
    print(f"failed runs: {len(F)}; with at least one local (G or T, not infrastructure) root failure {loc} ({loc / max(1, len(F)):.1%}); only infrastructure {only_inf}")

    ran = collections.Counter()
    fell = collections.Counter()
    fell_first = collections.Counter()
    steps = collections.Counter()
    for r in scored:
        for j in r["jobs"]:
            if j["conclusion"] in ("success", "failure"):
                ran[family(j["name"])] += 1
        for f in r["roots"]:
            fell[(f["name"], f["cat"])] += 1
            steps[(f["name"], f["step"], f["cat"])] += 1
            if r["is_first"]:
                fell_first[(f["name"], f["cat"])] += 1
    print("\nfailed root jobs on attempt 1, all lane runs, job family (category): failed / ran (first runs: failed)")
    for (n, c), v in sorted(fell.items(), key=lambda kv: -kv[1]):
        print(f"  {n} ({c}): {v}/{ran[n]}   first {fell_first.get((n, c), 0)}")
    print("failed steps: " + "  ".join(f"{n} @ {s} [{c}] {v}" for (n, s, c), v in sorted(steps.items(), key=lambda kv: -kv[1])))
    unk = [n for n in ran if categorize(n)[0] == "?"]
    print("job families the category table does not know: " + (", ".join(sorted(unk)) or "none"))

    # job-level running rate: does `job:` carry information
    seen_j, seen_p, tot_j, tot_p, tot_0, seen_0, nobs = collections.defaultdict(lambda: [0, 0]), collections.defaultdict(lambda: [0, 0]), 0.0, 0.0, 0.0, [0, 0], 0
    last_job = {}
    for r in scored:
        for j in r["jobs"]:
            if j["conclusion"] not in ("success", "failure"):
                continue
            fam, o = family(j["name"]), 1.0 if j["conclusion"] == "failure" else 0.0
            f0, n0 = seen_0
            tot_0 += ((1 + f0) / (2 + n0) - o) ** 2
            f1, n1 = seen_j[fam]
            tot_j += ((1 + f1) / (2 + n1) - o) ** 2
            kp = (fam, last_job.get((r["branch"], fam), "none"))
            f2, n2 = seen_p[kp]
            tot_p += ((1 + f2) / (2 + n2) - o) ** 2
            seen_0[0] += int(o); seen_0[1] += 1
            seen_j[fam][0] += int(o); seen_j[fam][1] += 1
            seen_p[kp][0] += int(o); seen_p[kp][1] += 1
            nobs += 1
        for j in r["jobs"]:
            if j["conclusion"] in ("success", "failure"):
                last_job[(r["branch"], family(j["name"]))] = "F" if j["conclusion"] == "failure" else "S"
    print(f"\n(push, job) pairs that ran {nobs}: running Brier of a job failing: unconditioned {tot_0 / nobs:.4f} | by job {tot_j / nobs:.4f} | "
          f"by job and the same job's previous result on the lane {tot_p / nobs:.4f}")

    # handles
    print("\n== handles the misses name (failed local G or T root jobs; gate and test names are read from the job logs)")
    gates, tests, pkgs, builds, stepsG = collections.Counter(), collections.Counter(), collections.Counter(), collections.Counter(), collections.Counter()
    runners, infra_steps = collections.Counter(), collections.Counter()
    logerr = 0
    for r in F:
        for f in r["roots"]:
            if f["cat"] == "I":
                infra_steps[f["step"]] += 1
                runners[",".join(f["job"].get("labels", []))] += 1
            if f["cat"] not in ("G", "T"):
                continue
            h = log_handles(a, f["job"])
            logerr += 1 if "error" in h else 0
            for g in h["gate"]:
                gates[g] += 1
            for t in h["test"]:
                tests[t] += 1
            for p in h["pkg"]:
                pkgs[p] += 1
            for b in h["build"]:
                builds[b] += 1
            if f["name"] in ("Vocabulary Gates", "Heresy Detector", "Desk Protocol Lock"):
                stepsG[f"{f['name']} @ {f['step']}"] += 1
    top = lambda c, n=15: "  ".join(f"{k} {v}" for k, v in c.most_common(n)) or "none"
    print(f"gate: (FAIL lines of scripts/gates in Landing and Nix jobs): {len(gates)} distinct; {top(gates)}")
    print(f"gate: (the failed step of Vocabulary Gates, Heresy Detector and Desk Protocol Lock): {top(stepsG)}")
    print(f"test: {len(tests)} distinct failing tests; {top(tests)}")
    print(f"package (go test FAIL lines): {len(pkgs)} distinct; {top(pkgs)}")
    print(f"package (go build or vet, '# pkg' lines): {len(builds)} distinct; {top(builds)}")
    print(f"infrastructure failed steps: {top(infra_steps)}")
    print(f"runner labels of infrastructure failures: {top(runners)}")
    if logerr:
        print(f"jobs whose log could not be read: {logerr}")
    pcs = collections.Counter(r["pc"] for r in F)
    pca = collections.Counter(r["pc"] for r in scored)
    print("path-class of failed runs: " + "  ".join(f"{k} {v}/{pca[k]}" for k, v in pcs.most_common(10)))
    distinct_roots = {(f["name"], f["step"]) for r in F for f in r["roots"]}
    print(f"distinct (job, step) roots among failed runs: {len(distinct_roots)}; failed lane first runs: {len(F1)}; lanes with a failed first-attempt run: {len({r['branch'] for r in F})}")

    # added after the first run, descriptive only (no claim line reads it): which gate each failed run names
    def gate_handle(text):
        t = text.lower()
        if "guest security epoch" in t or "check-guest-security-epoch" in t:
            return "check-guest-security-epoch"
        return re.sub(r"^(python3 -I |bash )", "", text.strip())[:70]
    hs_run, hs_first = {}, {}
    for r in F:
        hs = set()
        for f in r["roots"]:
            if f["cat"] in ("G", "T"):
                for g in log_handles(a, f["job"])["gate"]:
                    hs.add(gate_handle(g))
                if f["name"] in ("Vocabulary Gates", "Heresy Detector", "Desk Protocol Lock"):
                    hs.add(gate_handle(f["step"]))
                if f["cat"] == "T":
                    hs.add("job:" + f["name"])
        hs_run[r["id"]] = hs
    ge = "check-guest-security-epoch"
    with_ge = [r for r in F if ge in hs_run[r["id"]]]
    only_ge = [r for r in F if hs_run[r["id"]] == {ge}]
    with_inf = [r for r in F if any(f["cat"] == "I" for f in r["roots"])]
    print(f"\n== after the first run (descriptive, in no claim): gate and infrastructure shares of the {len(F)} failed lane runs ({len(F1)} first runs)")
    print(f"runs naming {ge}: {len(with_ge)} ({len(with_ge) / max(1, len(F)):.1%}), first runs {sum(1 for r in with_ge if r['is_first'])}; "
          f"runs whose only handle is it: {len(only_ge)}")
    print(f"runs with at least one infrastructure root failure: {len(with_inf)} ({len(with_inf) / max(1, len(F)):.1%}), first runs {sum(1 for r in with_inf if r['is_first'])}; "
          f"of them with a local (G or T, not I) failure too: {sum(1 for r in with_inf if {f['cat'] for f in r['roots']} & {'G', 'T'})}")
    nog = [r for r in F if not (hs_run[r["id"]] - {ge})]
    print(f"runs that name no gate or test handle other than {ge}: {len(nog)}")
    allh = collections.Counter(h for r in F for h in hs_run[r["id"]])
    print("handles by failed runs naming them: " + "  ".join(f"{k} {v}" for k, v in allh.most_common(12)))
    print(f"distinct gate or job handles: {len(allh)}; among first runs: {len({h for r in F1 for h in hs_run[r['id']]})}")
    sens = sum(1 for r in F if {f["cat"] for f in r["roots"]} & {"G", "T", "?"})
    print(f"G claim if the three families the table does not know counted as local: {sens}/{len(F)} = {sens / max(1, len(F)):.3f}")
    cancelled = collections.Counter(r["final"] if r["concl"] not in ("success", "failure") else "x" for r in win)
    print("lane runs not scored, by conclusion: " + "  ".join(f"{k} {v}" for k, v in cancelled.items() if k != "x"))

    # mechanical verdicts of the precommitted claims
    fr, fn = rates["R"]
    print("\n== claim lines (docs/calibration/claims/20261210T*-lane-*.md)")
    print(f"R lane first-run failure rate {fr}/{fn} = {fr / max(1, fn):.3f} against 0.20: {'TRUE' if fn and fr / fn >= 0.20 else 'FALSE'}")
    print(f"G failed lane runs with a local (G or T, not infrastructure) root failure {loc}/{len(F)} = {loc / max(1, len(F)):.3f} against 0.50: "
          f"{'TRUE' if F and loc / len(F) >= 0.5 else 'FALSE'}")
    print(f"P previous-run-on-same-lane Brier {persist_bl:.4f} against unconditioned {persist_b0:.4f}: {'TRUE' if persist_bl < persist_b0 else 'FALSE'}")


if __name__ == "__main__":
    main()
