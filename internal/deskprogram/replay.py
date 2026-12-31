"""Exercise the Exact program against public category inputs without publishing."""
import json
import os
from pathlib import Path
import subprocess
import urllib.request

HERE = Path(__file__).resolve().parent
X = Path(os.environ["X"])


def read(path):
    with urllib.request.urlopen("https://choir.news/api/platform/" + path, timeout=25) as response:
        return json.load(response)


def evaluate(rows):
    payload = dict(cutoff=1, clock=1, fingerprint="fixture", lead="", until=0, rows=rows)
    order = subprocess.check_output(
        [X / "target/choir-rank/debug/choir-rank"], cwd=HERE,
        input=json.dumps(payload) + "\n", text=True,
    ).strip().split()
    if len(order) != len(set(order)) or set(order) != {
        row["publication"] + "@" + row["revision"] for row in rows
    }:
        raise ValueError("unexpected or incomplete result")
    return order


def main():
    pin = (HERE.parents[1] / "mobile/exact3-web.pin").read_text().strip()
    if subprocess.check_output(["git", "-C", X, "rev-parse", "HEAD"], text=True).strip() != pin:
        raise ValueError("Exact source pin mismatch")
    rows = []
    sections = read("publications/front?limit=100")["sections"]
    for section in sections:
        slug = section["id"]
        if "/" in slug:
            continue
        desk = read("desks/texture?slug=" + slug)
        print(slug, desk["version"], len(desk["entries"] or []))
        for entry in desk["entries"] or []:
            rows.append(dict(publication=entry["publication_id"], revision=entry["revision_id"],
                             beat=slug, rank=entry["rank"], prominence=entry["prominence"],
                             allowed=True, weight=1))
    order = evaluate(rows)
    if not order or order != evaluate(rows[::-1]):
        raise ValueError("empty or unstable result")
    remaining = evaluate([r for r in rows if r["publication"] != order[0].split("@")[0]])
    if remaining != order[1:]:
        raise ValueError("withdrawal changed other placements")
    print(len(rows), "placements", len(order), "stories", len(remaining), "after withdrawal")


if __name__ == "__main__":
    main()
