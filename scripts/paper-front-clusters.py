"""Offline public-front cluster and rank-slot diagnostic.

Input directory holds page0 ... pageN. The labels file records a manual
review sample; its members must exist in the snapshot exactly once. No
network access, production write or model call is made.
"""

from collections import Counter, defaultdict
from datetime import datetime
import hashlib
import json
import math
from pathlib import Path
import re
import sys


STOPWORDS = frozenset(
    "this and the from over after that with which has are was his her into for says".split()
)
THRESHOLDS = (0.30, 0.35, 0.40, 0.45, 0.50)
WINDOWS = (10, 25, 60, 100, 300)
LABELS = ("repeat", "update", "related", "control")
COLLAPSIBLE = frozenset(("repeat", "update"))


def load_pages(directory):
    directory = Path(directory)
    paths = []
    for path in directory.iterdir():
        match = re.fullmatch(r"page(\d+)", path.name)
        if match and path.is_file():
            paths.append((int(match.group(1)), path))
    paths.sort()
    if not paths or [number for number, _ in paths] != list(range(len(paths))):
        raise ValueError("page directory must hold contiguous page0 ... pageN")
    rows = []
    page_bytes = []
    seen_publications = set()
    seen_routes = set()
    for page_index, (_, path) in enumerate(paths):
        body = path.read_bytes()
        page_bytes.append(body)
        try:
            payload = json.loads(body)
        except json.JSONDecodeError as error:
            raise ValueError(f"{path.name}: invalid JSON: {error}") from error
        stories = payload.get("stories")
        if not isinstance(stories, list):
            raise ValueError(f"{path.name}: missing stories list")
        for position, story in enumerate(stories):
            publication = story.get("publication_id")
            route = (story.get("route") or {}).get("permalink")
            if not publication or not route:
                raise ValueError(f"{path.name}: row {position} lacks publication or route")
            if publication in seen_publications:
                raise ValueError(f"duplicate publication {publication}")
            if route in seen_routes:
                raise ValueError(f"duplicate route {route}")
            seen_publications.add(publication)
            seen_routes.add(route)
            row = dict(story)
            row["_rank"] = len(rows)
            row["_page"] = page_index
            row["_position"] = position
            rows.append(row)
    return rows


def updated_at(row):
    text = row["updated_at"]
    if text.endswith("Z"):
        text = text[:-1] + "+00:00"
    value = datetime.fromisoformat(text)
    if value.tzinfo is None:
        raise ValueError("updated_at needs a timezone")
    return value


def prominence_key(value):
    return str(round(float(value), 3))


def snapshot_summary(rows, page_bytes):
    titles = defaultdict(list)
    for row in rows:
        titles[row["title"].strip().lower()].append(row)
    exact = [
        {
            "title": group[0]["title"],
            "ranks": [row["_rank"] for row in group],
            "publications": [row["publication_id"] for row in group],
        }
        for group in titles.values()
        if len(group) > 1
    ]
    exact.sort(key=lambda item: item["ranks"][0])
    present = []
    absent_or_negative = 0
    for row in rows:
        value = row.get("prominence")
        if isinstance(value, (int, float)) and value >= 0:
            present.append(value)
        else:
            absent_or_negative += 1
    prominence_values = Counter(prominence_key(value) for value in present)
    order_ok = all(
        updated_at(left) >= updated_at(right)
        for left, right in zip(rows, rows[1:])
    )
    return {
        "pages": len(page_bytes),
        "rows": len(rows),
        "unique_publications": len({row["publication_id"] for row in rows}),
        "unique_routes": len({row["route"]["permalink"] for row in rows}),
        "first_updated_at": rows[0]["updated_at"] if rows else None,
        "last_updated_at": rows[-1]["updated_at"] if rows else None,
        "order_matches_updated_at_desc": order_ok,
        "sections": dict(sorted(Counter(row.get("section") for row in rows).items())),
        "prominence": {
            "absent_or_negative": absent_or_negative,
            "values": dict(sorted(prominence_values.items())),
        },
        "exact_duplicate_titles": exact,
    }


def tokenize(row):
    text = (row.get("title") or "") + " " + (row.get("dek") or "")
    return set(re.findall("[a-z0-9]{3,}", text.lower())) - STOPWORDS


def similarity_pairs(rows, minimum=min(THRESHOLDS)):
    token_sets = [tokenize(row) for row in rows]
    count = len(token_sets)
    document_frequency = Counter(token for tokens in token_sets for token in tokens)
    vectors = []
    inverted = defaultdict(list)
    for index, tokens in enumerate(token_sets):
        weighted = {
            token: math.log((count + 1) / (document_frequency[token] + 1))
            for token in tokens
        }
        norm = math.sqrt(sum(value * value for value in weighted.values())) or 1.0
        vector = {token: value / norm for token, value in weighted.items()}
        vectors.append(vector)
        for token, value in vector.items():
            inverted[token].append((index, value))
    dots = defaultdict(float)
    for postings in inverted.values():
        for first in range(len(postings)):
            left_index, left_value = postings[first]
            for second in range(first + 1, len(postings)):
                right_index, right_value = postings[second]
                dots[(left_index, right_index)] += left_value * right_value
    pairs = [
        (score, left, right)
        for (left, right), score in dots.items()
        if score >= minimum
    ]
    pairs.sort(key=lambda item: (-item[0], item[1], item[2]))
    return pairs


def lexical_groups(count, pairs, threshold):
    parent = list(range(count))

    def find(node):
        while parent[node] != node:
            parent[node] = parent[parent[node]]
            node = parent[node]
        return node

    for score, left, right in pairs:
        if score < threshold:
            continue
        a, b = find(left), find(right)
        if a != b:
            parent[b] = a
    groups = defaultdict(list)
    for index in range(count):
        groups[find(index)].append(index)
    return [sorted(members) for members in groups.values() if len(members) > 1]


def window_keys(total):
    return [str(limit) for limit in WINDOWS if limit < total] + [str(total)]


def lexical_scan(rows):
    pairs = similarity_pairs(rows)
    count = len(rows)
    result = {}
    for threshold in THRESHOLDS:
        groups = lexical_groups(count, pairs, threshold)
        ranks = sorted(index for group in groups for index in group)
        largest = max(groups, key=lambda group: (len(group), -min(group))) if groups else []
        windows = {}
        for key in window_keys(count):
            limit = count if key == str(count) and count not in WINDOWS else int(key)
            in_window = sum(1 for index in ranks if index < limit)
            excess = sum(
                max(0, sum(1 for index in group if index < limit) - 1)
                for group in groups
            )
            windows[key] = {
                "rows_in_clusters": in_window,
                "excess_slots": excess,
            }
        if str(count) not in windows:
            windows[str(count)] = {
                "rows_in_clusters": len(ranks),
                "excess_slots": sum(len(group) - 1 for group in groups),
            }
        result[f"{threshold:.2f}"] = {
            "clusters": len(groups),
            "rows_in_clusters": len(ranks),
            "excess_publications": sum(len(group) - 1 for group in groups),
            "sizes": dict(sorted(Counter(len(group) for group in groups).items())),
            "windows": windows,
            "largest": {
                "size": len(largest),
                "ranks": largest,
                "publications": [rows[index]["publication_id"] for index in largest],
                "titles": [rows[index]["title"] for index in largest],
            }
            if largest
            else None,
        }
    return {
        "tokenization": "set of [a-z0-9]{3,} tokens in lowercased title + dek, fixed stopwords removed",
        "weighting": "tf-idf idf=ln((N+1)/(df+1)) on token sets, cosine similarity",
        "thresholds": result,
    }


def validate_labels(rows, labels):
    known = {row["publication_id"] for row in rows}
    if not isinstance(labels, dict) or not isinstance(labels.get("groups"), list):
        raise ValueError("labels file needs a groups list")
    group_ids = set()
    members_seen = set()
    for group in labels["groups"]:
        group_id = group.get("id")
        if not isinstance(group_id, str) or not group_id or group_id in group_ids:
            raise ValueError("group id must be a unique nonempty string")
        group_ids.add(group_id)
        label = group.get("label")
        if label not in LABELS:
            raise ValueError(f"unknown label {label!r}")
        members = group.get("members")
        if not isinstance(members, list) or not members:
            raise ValueError(f"{group_id}: members must be a nonempty list")
        if len(set(members)) != len(members):
            raise ValueError(f"{group_id}: duplicate member")
        if label in COLLAPSIBLE and len(members) < 2:
            raise ValueError(f"{group_id}: {label} group needs at least two members")
        reason = group.get("reason")
        if not isinstance(reason, str) or not reason.strip():
            raise ValueError(f"{group_id}: reason is required")
        for member in members:
            if member not in known:
                raise ValueError(f"{group_id}: unknown publication {member}")
            if member in members_seen:
                raise ValueError(f"publication {member} appears in two groups")
            members_seen.add(member)
    return group_ids


def summarize_review(rows, labels):
    validate_labels(rows, labels)
    by_publication = {row["publication_id"]: row for row in rows}
    count = len(rows)
    keys = window_keys(count)
    groups_out = []
    by_label = {
        label: {"groups": 0, "publications": 0, "avoidable_slots_total": 0}
        for label in LABELS
    }
    for group in labels["groups"]:
        members = sorted(group["members"], key=lambda value: by_publication[value]["_rank"])
        ranks = [by_publication[member]["_rank"] for member in members]
        label = group["label"]
        size = len(members)
        collapsible = label in COLLAPSIBLE
        avoidable = size - 1 if collapsible else 0
        item = {
            "id": group["id"],
            "label": label,
            "size": size,
            "ranks": ranks,
            "best_rank": ranks[0],
            "members": members,
            "avoidable_slots_total": avoidable,
            "reason": group["reason"],
        }
        groups_out.append(item)
        by_label[label]["groups"] += 1
        by_label[label]["publications"] += size
        by_label[label]["avoidable_slots_total"] += avoidable
    for label in LABELS:
        by_label[label]["windows"] = {}
        for key in keys:
            limit = int(key)
            publications = 0
            avoidable = 0
            for item in groups_out:
                if item["label"] != label:
                    continue
                inside = sum(1 for rank in item["ranks"] if rank < limit)
                publications += inside
                if label in COLLAPSIBLE:
                    avoidable += max(0, inside - 1)
            by_label[label]["windows"][key] = {
                "publications": publications,
                "avoidable_slots": avoidable,
            }
    ranked = {"avoidable_slots_total": 0, "publications_total": 0, "windows": {}}
    for item in groups_out:
        ranked["avoidable_slots_total"] += item["avoidable_slots_total"]
        ranked["publications_total"] += item["size"]
    for key in keys:
        limit = int(key)
        publications = 0
        avoidable = 0
        for item in groups_out:
            inside = sum(1 for rank in item["ranks"] if rank < limit)
            publications += inside
            if item["label"] in COLLAPSIBLE:
                avoidable += max(0, inside - 1)
        ranked["windows"][key] = {
            "publications": publications,
            "avoidable_slots": avoidable,
        }
    return {
        "selection": labels.get("selection", ""),
        "slot_policy": "repeat and update groups count all but one member as avoidable slots; related and control groups count zero",
        "group_count": len(groups_out),
        "publication_count": len({m for g in labels["groups"] for m in g["members"]}),
        "by_label": by_label,
        "ranked_slot_cost": ranked,
        "groups": groups_out,
    }


def main(argv):
    if len(argv) != 3:
        raise SystemExit("usage: paper-front-clusters.py PAGE_DIRECTORY LABELS_JSON")
    rows = load_pages(argv[1])
    labels = json.loads(Path(argv[2]).read_bytes())
    page_paths = sorted(
        [path for path in Path(argv[1]).iterdir() if re.fullmatch(r"page\d+", path.name)],
        key=lambda path: int(path.name[4:]),
    )
    page_bytes = [path.read_bytes() for path in page_paths]
    output = {
        "page_sha256": [hashlib.sha256(body).hexdigest() for body in page_bytes],
        "snapshot": snapshot_summary(rows, page_bytes),
        "lexical_scan": lexical_scan(rows),
        "reviewed": summarize_review(rows, labels),
    }
    print(json.dumps(output, indent=2))


if __name__ == "__main__":
    main(sys.argv)
