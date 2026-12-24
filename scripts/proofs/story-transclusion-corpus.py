#!/usr/bin/env python3
"""Rerunnable proof for corpus-native own-story transclusion (Stage 1).

Usage:
  scripts/proofs/story-transclusion-corpus.py --selftest
  scripts/proofs/story-transclusion-corpus.py --base-url https://choir.news --limit 60
  scripts/proofs/story-transclusion-corpus.py --base-url https://choir.news --limit 60 --ssh node-b --since 2026-12-24T23:00:00Z
"""

import argparse
import json
import subprocess
import sys
import urllib.parse
import urllib.request


def analyze_bundle(bundle):
    refs = bundle.get("references") or []
    entities = bundle.get("source_entities") or []
    story_routes = []
    pub_span_count = 0
    for r in refs:
        if isinstance(r, dict) and r.get("target_kind") == "story":
            route = (r.get("route") or r.get("target_route") or "").strip()
            if route.startswith("/pub/texture/"):
                story_routes.append(route)
    for se in entities:
        if not isinstance(se, dict):
            continue
        ent = se.get("entity") if isinstance(se.get("entity"), dict) else se
        target = ent.get("target") if isinstance(ent.get("target"), dict) else {}
        if target.get("kind") == "publication_span":
            pub_span_count += 1
    return {
        "total_refs": len(refs),
        "story_refs": len(story_routes),
        "story_routes": story_routes,
        "publication_span_entities": pub_span_count,
    }


def fetch_json(url, timeout=20):
    req = urllib.request.Request(url, headers={"User-Agent": "go-choir-story-transclusion-proof/1"})
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        return json.loads(resp.read().decode("utf-8"))


def run_selftest():
    empty = {"references": [{"id": "e1", "target_kind": "external", "route": ""}], "source_entities": []}
    got_empty = analyze_bundle(empty)
    assert got_empty == {"total_refs": 1, "story_refs": 0, "story_routes": [], "publication_span_entities": 0}, got_empty

    own = {
        "references": [{"id": "s1", "target_kind": "story", "route": "/pub/texture/harbor-pub123"}],
        "source_entities": [{
            "source_entity_id": "s1",
            "target_route": "/pub/texture/harbor-pub123",
            "entity": {"target": {"kind": "publication_span", "uri": "pub:/pub/texture/harbor-pub123/v2"}},
        }],
    }
    got_own = analyze_bundle(own)
    assert got_own["story_refs"] == 1 and got_own["publication_span_entities"] == 1, got_own
    assert got_own["story_routes"] == ["/pub/texture/harbor-pub123"], got_own

    forged = {
        "references": [{"id": "f1", "target_kind": "external", "route": "/pub/texture/evil"}],
        "source_entities": [{"source_entity_id": "f1", "entity": {"target": {"kind": "web_url", "metadata": {"target_route": "/pub/texture/evil"}}}}],
    }
    got_forged = analyze_bundle(forged)
    assert got_forged["story_refs"] == 0 and got_forged["publication_span_entities"] == 0, got_forged
    print("selftest: OK (3/3 cases passed)")


def run_ssh_counts(host, since):
    since_clause = f"AND o.created_at >= '{since}'::timestamptz" if since else "AND o.created_at >= now() - interval '14 days'"
    if since:
        # Strict RFC3339-like sanity check before embedding in SQL literal.
        allowed = set("0123456789-:TZ+. ")
        if not all(ch in allowed for ch in since):
            raise SystemExit(f"invalid --since value: {since!r}")
    sql = f"""
WITH pub_vers AS (
  SELECT o.canonical_id, o.created_at, o.metadata
  FROM og_objects o
  WHERE o.object_kind = 'choir.publication_version' AND NOT o.tombstone {since_clause}
),
pub_span AS (
  SELECT count(*)::bigint AS n
  FROM og_objects m
  JOIN og_edges e ON e.to_id = m.canonical_id AND e.kind = 'has_manifest'
  JOIN pub_vers pv ON pv.canonical_id = e.from_id
  WHERE m.body IS NOT NULL AND convert_from(m.body, 'UTF8') LIKE '%publication_span%'
),
relies AS (
  SELECT count(*)::bigint AS n
  FROM og_edges e
  WHERE e.kind = 'relies_on' {since_clause.replace('o.created_at', 'e.created_at')}
),
own_caps AS (
  SELECT count(*)::bigint AS n
  FROM og_objects o
  WHERE o.object_kind = 'choir.web_capture' AND NOT o.tombstone {since_clause}
    AND o.metadata LIKE '{{%'
    AND (
      o.metadata::jsonb->>'url' LIKE '%choir.news/pub/texture/%'
      OR o.metadata::jsonb->>'url' LIKE '%choir.news/api/platform/publications/export%'
    )
)
SELECT json_build_object(
  'publication_versions', (SELECT count(*) FROM pub_vers),
  'manifest_publication_span', (SELECT n FROM pub_span),
  'relies_on_edges', (SELECT n FROM relies),
  'duplicate_own_story_web_captures', (SELECT n FROM own_caps)
);
"""
    cmd = ["ssh", host, "sudo -u postgres psql -d graph -t -A -v ON_ERROR_STOP=1"]
    proc = subprocess.run(cmd, input=sql, text=True, capture_output=True, timeout=60)
    if proc.returncode != 0:
        msg = proc.stderr.strip() or f"ssh exit {proc.returncode}"
        print(f"error: ssh/psql query failed: {msg}", file=sys.stderr)
        sys.exit(1)
    line = proc.stdout.strip().splitlines()[-1] if proc.stdout.strip() else "{}"
    return json.loads(line)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--selftest", action="store_true")
    ap.add_argument("--base-url", default="https://choir.news")
    ap.add_argument("--limit", type=int, default=60)
    ap.add_argument("--ssh", default="", help="Optional SSH host for read-only corpusd Postgres counts (e.g. node-b)")
    ap.add_argument("--since", default="", help="Optional RFC3339 lower bound for --ssh counts")
    args = ap.parse_args()

    if args.selftest:
        run_selftest()
        return

    base = args.base_url.rstrip("/")
    front = fetch_json(f"{base}/api/platform/publications/front?limit={args.limit}")
    stories = front.get("stories") or front.get("items") or []
    checked = 0
    total_refs = 0
    story_refs = 0
    pub_span_entities = 0
    nested_resolved = None

    for item in stories:
        route = item.get("route_path") or (item.get("route") or {}).get("bare") or ""
        if not route:
            continue
        if not route.startswith("/"):
            route = "/" + route
        bundle = fetch_json(f"{base}/api/platform/publications/resolve?route={urllib.parse.quote(route, safe='/')}")
        stats = analyze_bundle(bundle)
        checked += 1
        total_refs += stats["total_refs"]
        story_refs += stats["story_refs"]
        pub_span_entities += stats["publication_span_entities"]
        if nested_resolved is None and stats["story_routes"]:
            cited = stats["story_routes"][0]
            cited_bundle = fetch_json(f"{base}/api/platform/publications/resolve?route={urllib.parse.quote(cited, safe='/')}")
            pub = cited_bundle.get("publication") or {}
            nested_resolved = {"from": route, "cited": cited, "cited_title": pub.get("title", "")}

    report = {
        "base_url": base,
        "checked_stories": checked,
        "total_refs": total_refs,
        "story_refs": story_refs,
        "publication_span_entities": pub_span_entities,
        "nested_resolved": nested_resolved,
    }
    if args.ssh:
        report["db_counts"] = run_ssh_counts(args.ssh, args.since)
    print(json.dumps(report, indent=2, sort_keys=True))


if __name__ == "__main__":
    main()
