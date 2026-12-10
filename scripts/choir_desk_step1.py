#!/usr/bin/env python3
"""Choir desk step 1: main's CI runs as a stream of outcomes, read only.

Forms pushes from the CI workflow's runs on main (a push is the commits
between the previous run's head and this run's head), takes each run's
conclusion on its first attempt, and scores running base rates that use
earlier pushes only: unconditioned, by mutation class, by package, by both,
and by the previous push's result. It also counts commits that a later
commit cites by sha within 72 hours in a fix, repair or revert.

No model is called and nothing in the repository is written. GitHub is read
through the gh CLI; answers are cached under --data so a rerun is offline.

  scripts/choir_desk_step1.py --until 2026-12-10T01:10:23Z   the run of 2026-12-10
  scripts/choir_desk_step1.py --fails                        each failed run and its failed jobs

Approximations, stated: every path under scripts/ counts as docs-like (the
CI-read exceptions in .github/scripts/ci-docs-like-paths are not applied);
a push's package is the one with the most changed files; the 72-hour count
is a floor, since it sees only a later commit that cites the sha.
"""
import argparse
import collections
import datetime as dt
import json
import os
import re
import subprocess
import sys

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
ORDER = ["green", "yellow", "orange", "red", "black"]
CLASS = re.compile(r"\((green|yellow|orange|red|black)\b[^()]*\)\s*$")
ISO = "%Y-%m-%dT%H:%M:%SZ"


def git(*a):
    return subprocess.run(["git", "-C", REPO, *a], capture_output=True, text=True, check=True).stdout


def gh(path, cache):
    if os.path.exists(cache):
        return json.load(open(cache))
    out = subprocess.run(["gh", "api", "--paginate", "--slurp", path], capture_output=True, text=True, check=True).stdout
    data = json.loads(out)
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


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--until", default=dt.datetime.now(dt.timezone.utc).strftime(ISO))
    ap.add_argument("--days", type=int, default=14)
    ap.add_argument("--repo", default="choir-hip/go-choir")
    ap.add_argument("--data", default=os.path.expanduser("~/.cache/choir-desk-step1"))
    ap.add_argument("--fails", action="store_true")
    a = ap.parse_args()
    os.makedirs(a.data, exist_ok=True)
    until = dt.datetime.strptime(a.until, ISO)
    since = until - dt.timedelta(days=a.days + 1)  # one day of lead so the first push has a previous head
    tag = f"{since.strftime('%Y%m%dT%H%M')}-{until.strftime('%Y%m%dT%H%M%S')}"
    pages = gh(f"repos/{a.repo}/actions/workflows/ci.yml/runs?branch=main&event=push&per_page=100"
               f"&created={since.strftime(ISO)}..{until.strftime(ISO)}", os.path.join(a.data, f"runs-{tag}.json"))
    runs = []
    for page in pages:
        for r in page["workflow_runs"]:
            if r["status"] != "completed":
                continue
            first = r["conclusion"]
            if r["run_attempt"] > 1:
                first = gh(f"repos/{a.repo}/actions/runs/{r['id']}/attempts/1", os.path.join(a.data, f"attempt1-{r['id']}.json"))[0]["conclusion"]
            runs.append(dict(id=r["id"], sha=r["head_sha"], concl=first, final=r["conclusion"], t=dt.datetime.strptime(r["created_at"], ISO)))
    runs.sort(key=lambda r: r["t"])

    pushes, prev = [], None
    for r in runs:
        if prev is None:
            prev = r["sha"]
            continue
        if subprocess.run(["git", "-C", REPO, "merge-base", "--is-ancestor", prev, r["sha"]]).returncode != 0:
            prev = r["sha"]
            continue
        subs = git("log", "--format=%s", f"{prev}..{r['sha']}").splitlines()
        paths = [p for p in git("diff", "--name-only", prev, r["sha"]).splitlines() if p]
        prev_sha, prev = prev, r["sha"]
        if not subs:
            continue
        cls = [m.group(1) for s in subs for m in [CLASS.search(s)] if m]
        code = [p for p in paths if not docs_like(p)]
        cnt = collections.Counter(pkg(p) for p in (code or paths))
        r.update(n=len(subs), cls=max(cls, key=ORDER.index) if cls else "none", code=bool(code),
                 pkg=cnt.most_common(1)[0][0] if cnt else "none", base=prev_sha)
        pushes.append(r)
    end = max(r["t"] for r in pushes)
    window = [r for r in pushes if r["t"] >= end - dt.timedelta(days=a.days)]
    scored = [r for r in window if r["concl"] in ("success", "failure")]

    if a.fails:
        for r in scored:
            if r["concl"] != "failure":
                continue
            jobs = gh(f"repos/{a.repo}/actions/runs/{r['id']}/attempts/1/jobs?per_page=100", os.path.join(a.data, f"jobs-{r['id']}.json"))
            names = [j["name"] for page in jobs for j in page["jobs"] if j["conclusion"] == "failure"]
            print(f"{r['t'].strftime('%m-%d %H:%M')}\t{r['sha'][:9]}\t{r['cls']}\t{r['pkg']}\tfinal={r['final']}\t{' + '.join(names)}")
        return

    def brier(P, key):
        seen, tot = collections.defaultdict(lambda: [0, 0]), 0.0
        for r in P:
            k = key(r)
            f, n = seen[k]
            o = 1.0 if r["concl"] == "failure" else 0.0
            tot += ((1 + f) / (2 + n) - o) ** 2
            seen[k][0] += int(o)
            seen[k][1] += 1
        return tot / len(P), seen

    print(f"CI runs on main read: {len(runs)}; window of {a.days} days ends {end.strftime(ISO)}; "
          f"cancelled or skipped left out: {len(window) - len(scored)}")
    for code_only in (False, True):
        P = [r for r in scored if r["code"] or not code_only]
        fails = sum(1 for r in P if r["concl"] == "failure")
        b0, _ = brier(P, lambda r: 0)
        bc, sc = brier(P, lambda r: r["cls"])
        bp, sp = brier(P, lambda r: r["pkg"])
        bcp, _ = brier(P, lambda r: (r["cls"], r["pkg"]))
        print(f"\n== {'pushes that change code' if code_only else 'all pushes'}: {len(P)} pushes, {sum(r['n'] for r in P)} commits, "
              f"{fails} failed on the first attempt ({fails / len(P):.1%})")
        print(f"running base rate Brier: unconditioned {b0:.4f} | by class {bc:.4f} | by package {bp:.4f} | by class and package {bcp:.4f}")
        print("by class: " + "  ".join(f"{k} {v[0]}/{v[1]}" for k, v in sorted(sc.items(), key=lambda kv: (ORDER + ['none']).index(kv[0]))))
        print("by package (5 or more pushes, or any failure): " + "  ".join(
            f"{k} {v[0]}/{v[1]}" for k, v in sorted(sp.items(), key=lambda kv: -kv[1][1]) if v[1] >= 5 or v[0]))

    seen, tot, prev_o, starts, code_starts = collections.defaultdict(lambda: [0, 0]), 0.0, None, 0, 0
    for r in scored:
        o = 1.0 if r["concl"] == "failure" else 0.0
        f, n = seen[prev_o]
        tot += ((1 + f) / (2 + n) - o) ** 2
        seen[prev_o][0] += int(o)
        seen[prev_o][1] += 1
        if o and not prev_o:
            starts += 1
            code_starts += int(r["code"])
        prev_o = o
    print(f"\n== persistence, all pushes: Brier {tot / len(scored):.4f}; after a success {seen[0.0][0]}/{seen[0.0][1]}, "
          f"after a failure {seen[1.0][0]}/{seen[1.0][1]}")
    print(f"failures that follow a success (new breaks): {starts}, of which on a push that changes code: {code_starts}")

    lo = (end - dt.timedelta(days=a.days)).strftime(ISO)
    log = git("log", "--first-parent", f"--since={lo}", f"--until={end.strftime(ISO)}", "--format=%H%x1f%ct%x1f%s%x1f%b%x1e", "origin/main")
    commits = []
    for rec in log.split("\x1e"):
        f = rec.strip("\n").split("\x1f")
        if len(f) >= 4:
            commits.append(dict(sha=f[0], t=int(f[1]), s=f[2], b=f[3]))
    commits.sort(key=lambda c: c["t"])
    hit, total = collections.Counter(), collections.Counter()
    for i, c in enumerate(commits):
        m = CLASS.search(c["s"])
        k = m.group(1) if m else "none"
        total[k] += 1
        for d in commits[i + 1:]:
            if d["t"] - c["t"] > 72 * 3600:
                break
            text = d["s"] + "\n" + d["b"]
            if c["sha"][:7] in text and re.search(r"\b(revert|fix|repair|regress|broke|corrects?)", text, re.I):
                hit[k] += 1
                break
    print(f"\n== commits on main in the window: {len(commits)}; subjects starting 'Revert': {sum(1 for c in commits if c['s'].lower().startswith('revert'))}")
    print("cited by a later fix, repair or revert within 72h: " + "  ".join(f"{k} {hit[k]}/{total[k]}" for k in ORDER + ["none"] if total[k])
          + f"  | all {sum(hit.values())}/{len(commits)} ({sum(hit.values()) / max(1, len(commits)):.1%})")


if __name__ == "__main__":
    main()
