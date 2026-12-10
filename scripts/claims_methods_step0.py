#!/usr/bin/env python3
"""Methods step 0: a reduction over the hand-written claim files.

Reads docs/calibration/claims/*.md and answers two questions about the
claims settled true or false, in the order they were recorded:

  A. Does the stated probability beat a running base rate? The base rate
     for a claim is (1 + true) / (2 + n) over claims of the same kind that
     were SETTLED strictly before this claim was RECORDED. No later
     information reaches it.
  B. Is the later half better than the earlier half? The split is at
     floor(N/2) in recorded order (ties by id).

Brier is (p - outcome)^2, outcome 1 for true and 0 for false. Partial and
lapsed claims are counted and left out, as the claims README leaves them
unscored. No model is called and nothing is written.

  scripts/claims_methods_step0.py            the result
  scripts/claims_methods_step0.py --counts   sample sizes only
  scripts/claims_methods_step0.py --misses   the false claims, one per line
"""
import glob
import os
import random
import re
import sys

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def read_claims():
    out = []
    for path in sorted(glob.glob(os.path.join(REPO, "docs/calibration/claims/*.md"))):
        if path.endswith("README.md"):
            continue
        parts = open(path, encoding="utf-8").read().split("---", 2)
        if len(parts) < 3:
            continue
        head = {}
        for line in parts[1].splitlines():
            m = re.match(r"^([a-z_]+):\s*(.*)$", line)
            if m:
                head[m.group(1)] = m.group(2).strip()
        head["text"] = parts[2].strip()
        out.append(head)
    return out


def mean(xs):
    return sum(xs) / len(xs) if xs else float("nan")


def main():
    claims = read_claims()
    scored = [c for c in claims if c.get("status") == "settled" and c.get("outcome") in ("true", "false")]
    scored.sort(key=lambda c: (c["recorded"], c["id"]))
    left_out = [c for c in claims if c.get("status") == "settled" and c.get("outcome") not in ("true", "false")]
    n = len(scored)
    if "--counts" in sys.argv:
        print(f"files {len(claims)} scored {n} settled-unscored {len(left_out)} open {len(claims) - n - len(left_out)}")
        print(f"split: first {n // 2}, later {n - n // 2}; boundary recorded {scored[n // 2]['recorded']}")
        return
    if "--misses" in sys.argv:
        for c in scored:
            if c["outcome"] == "false":
                print(f"{c['id']}\t{c['kind']}\tp={c['p']}\t{c.get('evidence', '')}")
        return

    rows = []
    for c in scored:
        o = 1.0 if c["outcome"] == "true" else 0.0
        p = float(c["p"])
        prior = [d for d in scored if d["kind"] == c["kind"] and d.get("settled", "9") < c["recorded"]]
        q = (1 + sum(1 for d in prior if d["outcome"] == "true")) / (2 + len(prior))
        rows.append({"id": c["id"], "kind": c["kind"], "o": o, "stated": (p - o) ** 2, "base": (q - o) ** 2, "prior": len(prior)})

    stated, base = mean([r["stated"] for r in rows]), mean([r["base"] for r in rows])
    print(f"scored {n} (true {sum(1 for r in rows if r['o'])}, false {sum(1 for r in rows if not r['o'])}); left out {len(left_out)}")
    print(f"A  stated {stated:.4f}  running base rate {base:.4f}  difference {base - stated:+.4f}  -> {'TRUE' if stated < base else 'FALSE'}")
    rng = random.Random(0)
    diffs = []
    for _ in range(10000):
        s = [rows[rng.randrange(n)] for _ in range(n)]
        diffs.append(mean([r["base"] - r["stated"] for r in s]))
    diffs.sort()
    print(f"   paired bootstrap of the difference, 95%: [{diffs[250]:+.4f}, {diffs[9749]:+.4f}]")
    warm = [r for r in rows if r["prior"] >= 5]
    print(f"   with at least 5 prior of the kind (n {len(warm)}): stated {mean([r['stated'] for r in warm]):.4f}  base {mean([r['base'] for r in warm]):.4f}")
    first, later = rows[: n // 2], rows[n // 2 :]
    f, l = mean([r["stated"] for r in first]), mean([r["stated"] for r in later])
    print(f"B  first {len(first)}: {f:.4f}  later {len(later)}: {l:.4f}  boundary {scored[n // 2]['recorded']}  -> {'TRUE' if l < f else 'FALSE'}")
    print(f"   base rate over the same halves: first {mean([r['base'] for r in first]):.4f}  later {mean([r['base'] for r in later]):.4f}")
    print("by kind:")
    for k in sorted({r["kind"] for r in rows}):
        ks = [r for r in rows if r["kind"] == k]
        print(f"   {k:18s} n {len(ks):3d}  true {sum(1 for r in ks if r['o']):3d}  stated {mean([r['stated'] for r in ks]):.4f}  base {mean([r['base'] for r in ks]):.4f}")


if __name__ == "__main__":
    main()
