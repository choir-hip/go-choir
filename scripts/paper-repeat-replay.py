"""Offline public-front diagnostic. Input directory holds page0 ... page11."""

from collections import Counter
from datetime import datetime
from itertools import combinations
from pathlib import Path
import hashlib
import json
import math
import re
import sys


def words(row):
    return Counter(
        re.findall("[a-z0-9]+", (row["title"] + " " + (row.get("dek") or "")).lower())
    )


def rank(rows, i):
    history = rows[:i]
    if not history:
        return []
    docs = [words(r) for r in history]
    avg = sum(sum(doc.values()) for doc in docs) / len(docs) or 1
    df = Counter(t for doc in docs for t in doc)
    query = sorted(words(rows[i]))

    def score(doc):
        norm = 1.2 * (0.25 + 0.75 * sum(doc.values()) / avg)
        return sum(
            math.log1p((i - df[t] + 0.5) / (df[t] + 0.5))
            * doc[t]
            * 2.2
            / (doc[t] + norm)
            for t in query
            if t in doc
        )

    scores = [(score(doc), r["publication_id"]) for doc, r in zip(docs, history)]
    return [
        key for s, key in sorted(scores, key=lambda pair: (-pair[0], pair[1])) if s > 0
    ]


def pairs(rows, examples):
    pos = {r["route"]["permalink"]: i for i, r in enumerate(rows)}
    results = []
    for group in examples:
        for a, b in combinations(group["versions"], 2):
            if a not in pos or b not in pos:
                raise ValueError(
                    "missing pinned version " + str([x for x in (a, b) if x not in pos])
                )
            i, j = sorted([pos[a], pos[b]])
            ids = rank(rows, j)
            key = rows[i]["publication_id"]
            results.append(
                dict(
                    label=group["suggested_action"],
                    older=key,
                    newer=rows[j]["publication_id"],
                    gap=j - i,
                    rank=ids.index(key) + 1 if key in ids else None,
                )
            )
    return results


if __name__ == "__main__":
    if len(sys.argv) != 3:
        raise SystemExit("usage: paper-repeat-replay.py PAGE_DIRECTORY EXAMPLES_JSON")
    pages = [(Path(sys.argv[1]) / f"page{i}").read_bytes() for i in range(12)]
    rows = [r for page in pages for r in json.loads(page)["stories"]]
    if (
        len(rows) != 1200
        or len({r["publication_id"] for r in rows}) != 1200
        or len({r["route"]["permalink"] for r in rows}) != 1200
    ):
        raise ValueError("expected 1200 distinct publications and pinned routes")
    rows.sort(
        key=lambda r: (
            datetime.fromisoformat(r["updated_at"].replace("Z", "+00:00")),
            r["publication_id"],
        )
    )
    cases = json.loads(Path(sys.argv[2]).read_bytes())["examples"]
    print(
        json.dumps(
            dict(
                page_sha256=[hashlib.sha256(p).hexdigest() for p in pages],
                pairs=pairs(rows, cases),
            ),
            indent=2,
        )
    )
