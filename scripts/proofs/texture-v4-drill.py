#!/usr/bin/env python3
"""Slice V4-3 drill on d@e: custodian v4 writes, refusals, and pinned transclusion.

Runs strictly against the disposable drill computer d@e
(computer-59c902c5d46caecc0a180a8557164e72) — never Paper or the owner's
computer. Drill publications use access_policy {"visibility":"unlisted"} so
they never appear on the public Autopaper front page.

Checks:
  --selftest : pure local payload, ref-resolution, and tamper-detection checks.
  live run   :
    1a. Authorized v4 write on docA (r1) persists choir.texture_doc.v4 body_doc
        and publishes unlisted v1 (route_path, permalink_path .../v1).
    1b. Unauthenticated (401) and foreign-computer (403) writes to docA are
        refused and leave current_revision_id == r1.
    1c. Malformed v4 payloads (dangling scene target_block_id, missing
        derived_from, presentation field "color") are refused at publish
        (400/422) without publishing a new version, and draft-vs-publish
        behavior is reported explicitly.
    5.  docB pins docA r1 / pubVer1 graph block (g_drill, "r1 initial
        architecture") via a choir.texture_doc.v4 transclusion block; docA then
        advances to r2 ("r2 updated architecture", adds node "beta") and
        publishes unlisted v2. Asserts docA head is r2 with beta, while r1 and
        docB's pinned r1_b transclusion still show "r1 initial architecture" with
        zero "beta". Also confirms no drill route appears on /front?limit=50.

The API key is read from --api-key-file or --env-file (CHOIR_TEST_D_E_API_KEY),
sent only in Authorization: Bearer, and never printed.
"""
import argparse
import http.client
import json
import os
import re
import sys
import urllib.parse
import uuid

DRILL_COMPUTER = "computer-59c902c5d46caecc0a180a8557164e72"
FOREIGN_COMPUTER = "computer-00000000000000000000000000000000"
V4_SCHEMA = "choir.texture_doc.v4"


def src_entity(sid, uri, title, target_kind="web_url", target_id=None, metadata=None):
    target = {"kind": target_kind, "uri": uri}
    if target_id:
        target["id"] = target_id
    if metadata:
        target["metadata"] = metadata
    return {
        "source_entity_id": sid,
        "target": target,
        "selectors": [{"kind": "whole_resource"}],
        "display": {"mode": "numbered_ref", "title": title},
        "evidence": {"state": "available", "open_surface": "source"},
        "provenance": {"created_by": "texture-v4-drill"},
    }


def make_doc_a_v4(doc_id, detail_text, include_beta=False):
    ref = {"source_entity_id": "src_drill"}
    nodes = [
        {"id": "alpha", "label": "Alpha", "status": "ok", "detail": detail_text},
    ]
    edges = []
    if include_beta:
        nodes.append({"id": "beta", "label": "Beta", "status": "neutral", "detail": "r2 added node"})
        edges.append({"from": "alpha", "to": "beta", "kind": "flows", "label": "feeds"})
    body_doc = {
        "schema": V4_SCHEMA,
        "doc": {
            "type": "doc",
            "attrs": {"id": doc_id},
            "content": [
                {
                    "type": "claims",
                    "id": "cl_drill",
                    "rows": [
                        {
                            "id": "r_drill",
                            "claim": detail_text,
                            "refs": [ref],
                            "verdict": "supported",
                            "as_of": "2026-12-26",
                        }
                    ],
                    "derived_from": [ref],
                },
                {
                    "type": "chart",
                    "id": "ch_drill",
                    "kind": "bar",
                    "x_mode": "category",
                    "caption": "Drill sample metric",
                    "series": [
                        {
                            "id": "s_drill",
                            "label": "Nodes",
                            "tone": "primary",
                            "points": [{"x": "Count", "y": len(nodes), "label": str(len(nodes))}],
                        }
                    ],
                    "derived_from": [ref],
                },
                {
                    "type": "graph",
                    "id": "g_drill",
                    "layout": "flow",
                    "caption": "Drill architecture graph",
                    "nodes": nodes,
                    "edges": edges,
                    "derived_from": [ref],
                },
                {
                    "type": "scene",
                    "id": "sc_drill",
                    "caption": "Drill scene",
                    "fps": 10,
                    "duration_frames": 30,
                    "cues": [
                        {
                            "id": "q_drill",
                            "start_frame": 0,
                            "end_frame": 30,
                            "target_block_id": "g_drill",
                            "focus_ids": ["alpha"],
                            "spoken_text": detail_text,
                            "refs": [ref],
                        }
                    ],
                    "derived_from": [ref],
                },
            ],
        },
    }
    entities = [src_entity("src_drill", "https://choir.news/docs/current-architecture", "Drill architecture source")]
    return body_doc, entities


def make_doc_b_transclusion_v4(doc_id, pinned_rev_id, pub_info, quoted_text):
    route_path = (pub_info or {}).get("route_path") or "/pub/texture/drill"
    permalink_path = (pub_info or {}).get("permalink_path") or (route_path + "/v1")
    pub_ver_id = (pub_info or {}).get("publication_version_id") or pinned_rev_id
    pub_id = (pub_info or {}).get("publication_id") or ""
    meta = {
        "target_kind": "story",
        "target_route": route_path,
        "target_permalink": permalink_path,
        "source_revision_id": pinned_rev_id,
        "source_block_id": "g_drill",
        "publication_version_id": pub_ver_id,
        "revision": (pub_info or {}).get("revision") or 1,
    }
    if pub_id:
        meta["publication_id"] = pub_id
    if (pub_info or {}).get("manifest_hash"):
        meta["manifest_hash"] = pub_info["manifest_hash"]
    ref = {"source_entity_id": "src_pinned_a"}
    body_doc = {
        "schema": V4_SCHEMA,
        "doc": {
            "type": "doc",
            "attrs": {"id": doc_id},
            "content": [
                {
                    "type": "transclusion",
                    "id": "tr_a_r1",
                    "ref": ref,
                    "quote": quoted_text,
                    "caption": "Pinned g_drill node alpha from r1",
                    "derived_from": [ref],
                }
            ],
        },
    }
    entities = [
        src_entity(
            "src_pinned_a",
            "pub:" + permalink_path,
            "Pinned drill graph r1",
            target_kind="publication_span",
            target_id=pub_ver_id,
            metadata=meta,
        )
    ]
    return body_doc, entities


def make_malformed_v4_cases(doc_id):
    ref = {"source_entity_id": "src_drill"}
    entities = [src_entity("src_drill", "https://choir.news/docs/current-architecture", "Drill source")]
    dangling_scene = {
        "schema": V4_SCHEMA,
        "doc": {
            "type": "doc",
            "attrs": {"id": doc_id},
            "content": [
                {
                    "type": "scene",
                    "id": "sc_bad",
                    "caption": "Bad scene",
                    "fps": 10,
                    "duration_frames": 30,
                    "cues": [
                        {
                            "id": "q_bad",
                            "start_frame": 0,
                            "end_frame": 30,
                            "target_block_id": "missing_block",
                            "spoken_text": "References nonexistent block.",
                            "refs": [ref],
                        }
                    ],
                    "derived_from": [ref],
                }
            ],
        },
    }
    missing_derived = {
        "schema": V4_SCHEMA,
        "doc": {
            "type": "doc",
            "attrs": {"id": doc_id},
            "content": [
                {
                    "type": "chart",
                    "id": "ch_bad",
                    "kind": "bar",
                    "x_mode": "category",
                    "caption": "Missing derived_from",
                    "series": [{"id": "s1", "label": "X", "tone": "primary", "points": [{"x": "A", "y": 1}]}],
                }
            ],
        },
    }
    presentation_color = {
        "schema": V4_SCHEMA,
        "doc": {
            "type": "doc",
            "attrs": {"id": doc_id},
            "content": [
                {
                    "type": "chart",
                    "id": "ch_color",
                    "kind": "bar",
                    "x_mode": "category",
                    "caption": "Forbidden color field",
                    "color": "#ff0000",
                    "series": [{"id": "s1", "label": "X", "tone": "primary", "points": [{"x": "A", "y": 1}]}],
                    "derived_from": [ref],
                }
            ],
        },
    }
    return [
        ("dangling_scene_target", dangling_scene, entities),
        ("missing_derived_from", missing_derived, entities),
        ("presentation_color_field", presentation_color, entities),
    ]


def extract_json_field_text(obj):
    return json.dumps(obj, sort_keys=True) if obj is not None else ""


def check_pinned_unchanged(r1_rev, r2_rev, b_rev, r1_phrase, r2_phrase):
    r1_text = extract_json_field_text(r1_rev.get("body_doc"))
    r2_text = extract_json_field_text(r2_rev.get("body_doc"))
    b_text = extract_json_field_text(b_rev.get("body_doc"))
    return {
        "r1_has_r1": r1_phrase in r1_text,
        "r1_has_beta": '"beta"' in r1_text,
        "r2_has_r2": r2_phrase in r2_text,
        "r2_has_beta": '"beta"' in r2_text,
        "b_has_r1": r1_phrase in b_text,
        "b_has_beta": '"beta"' in b_text and r2_phrase in b_text,
        "b_has_r2": r2_phrase in b_text,
    }


def read_key(api_key_file, env_file):
    if api_key_file:
        with open(api_key_file) as f:
            key = "".join(f.read().split())
        if not key:
            sys.exit("api key file is empty")
        return key
    if env_file:
        with open(env_file) as f:
            for line in f:
                m = re.match(r'^\s*(?:export\s+)?CHOIR_TEST_D_E_API_KEY=(.+?)\s*$', line)
                if m:
                    val = m.group(1).strip()
                    if (val.startswith('"') and val.endswith('"')) or (val.startswith("'") and val.endswith("'")):
                        val = val[1:-1]
                    if val:
                        return val
        sys.exit("CHOIR_TEST_D_E_API_KEY not found in env file")
    key = os.environ.get("CHOIR_TEST_D_E_API_KEY", "").strip()
    if not key:
        sys.exit("provide --api-key-file, --env-file, or CHOIR_TEST_D_E_API_KEY")
    return key


class Client:
    def __init__(self, host, key, computer, timeout=30.0, insecure_http=False):
        self.host = host
        self.key = key
        self.computer = computer
        self.timeout = timeout
        self.insecure_http = insecure_http

    def call(self, method, path, body=None, auth=True, computer=None, headers=None):
        h = {}
        if auth:
            h["Authorization"] = "Bearer " + self.key
        comp = self.computer if computer is None else computer
        if comp:
            h["X-Choir-Computer"] = comp
        if body is not None:
            raw = json.dumps(body).encode("utf-8")
            h["Content-Type"] = "application/json"
        else:
            raw = None
        if headers:
            h.update(headers)
        cls = http.client.HTTPConnection if self.insecure_http else http.client.HTTPSConnection
        conn = cls(self.host, timeout=self.timeout)
        try:
            conn.request(method, path, raw, h)
            resp = conn.getresponse()
            data = resp.read()
            parsed = None
            try:
                parsed = json.loads(data.decode("utf-8", "replace")) if data else None
            except ValueError:
                parsed = None
            return resp.status, parsed, data.decode("utf-8", "replace")[:400]
        finally:
            conn.close()


def run_selftest():
    r1_body, r1_ent = make_doc_a_v4("doc-a", "r1 initial architecture", include_beta=False)
    r2_body, _ = make_doc_a_v4("doc-a", "r2 updated architecture", include_beta=True)
    b_body, b_ent = make_doc_b_transclusion_v4(
        "doc-b",
        "rev-1",
        {"route_path": "/pub/texture/drill-a", "permalink_path": "/pub/texture/drill-a/v1", "publication_version_id": "pv-1", "revision": 1},
        "r1 initial architecture",
    )
    assert r1_body["schema"] == V4_SCHEMA and len(r1_ent) == 1
    assert len(b_body["doc"]["content"]) == 1 and b_body["doc"]["content"][0]["type"] == "transclusion"
    assert b_ent[0]["target"]["kind"] == "publication_span"
    assert b_ent[0]["target"]["metadata"]["source_block_id"] == "g_drill"
    assert len(make_malformed_v4_cases("doc-a")) == 3

    good = check_pinned_unchanged(
        {"body_doc": r1_body},
        {"body_doc": r2_body},
        {"body_doc": b_body},
        "r1 initial architecture",
        "r2 updated architecture",
    )
    assert good == {
        "r1_has_r1": True, "r1_has_beta": False,
        "r2_has_r2": True, "r2_has_beta": True,
        "b_has_r1": True, "b_has_beta": False, "b_has_r2": False,
    }, good
    print("selftest: OK (v4 payload, transclusion pinning, and malformed cases verified)")


def main():
    ap = argparse.ArgumentParser(description="Slice V4-3 drill on d@e only.")
    ap.add_argument("--selftest", action="store_true")
    ap.add_argument("--dry-run", action="store_true")
    ap.add_argument("--host", default="choir.news")
    ap.add_argument("--computer", default=DRILL_COMPUTER)
    ap.add_argument("--api-key-file", default="")
    ap.add_argument("--env-file", default="/Users/wiz/Dev/go-choir/.env")
    ap.add_argument("--timeout", type=float, default=30.0)
    ap.add_argument("--insecure-http", action="store_true")
    args = ap.parse_args()

    if args.selftest:
        run_selftest()
        return 0

    if args.computer != DRILL_COMPUTER:
        ap.error("this drill runs strictly on d@e (%s), refusing %s" % (DRILL_COMPUTER, args.computer))

    key = read_key(args.api_key_file, args.env_file)
    if args.dry_run:
        print("dry-run: ok (host=%s computer=%s key=loaded-not-printed)" % (args.host, args.computer))
        return 0

    client = Client(args.host, key, args.computer, timeout=args.timeout, insecure_http=args.insecure_http)
    run_tag = uuid.uuid4().hex[:8]
    failures = []
    report = {"host": args.host, "computer": args.computer, "run_tag": run_tag, "checks": {}}

    def check(name, cond, detail=""):
        status = "PASS" if cond else "FAIL"
        print("%s %s%s" % (status, name, (" -- " + detail) if detail else ""))
        report["checks"][name] = {"ok": bool(cond), "detail": detail}
        if not cond:
            failures.append(name)
        return cond

    # 1a. Create docA & write valid v4 r1
    st, doc_a, raw = client.call("POST", "/api/texture/documents", {"title": "V4-3 Drill A " + run_tag})
    if not check("1a_create_docA", st == 201 and doc_a and doc_a.get("doc_id"), "HTTP %d %s" % (st, raw[:200])):
        return 1
    doc_a_id = doc_a["doc_id"]
    report["doc_a_id"] = doc_a_id

    r1_phrase = "r1 initial architecture " + run_tag
    r2_phrase = "r2 updated architecture " + run_tag
    r1_body, r1_entities = make_doc_a_v4(doc_a_id, r1_phrase, include_beta=False)
    st, r1, raw = client.call("POST", "/api/texture/documents/%s/revisions" % doc_a_id, {
        "content": "",
        "body_doc": r1_body,
        "source_entities": r1_entities,
        "idempotency_key": "v4-drill-a-r1-" + run_tag,
    })
    if not check("1a_write_docA_r1", st == 201 and r1 and r1.get("revision_id"), "HTTP %d %s" % (st, raw[:240])):
        return 1
    r1_id = r1["revision_id"]
    report["r1_id"] = r1_id

    st, r1_read, raw = client.call("GET", "/api/texture/revisions/" + r1_id)
    r1_persisted_ok = st == 200 and r1_read and (r1_read.get("body_doc") or {}).get("schema") == V4_SCHEMA
    check("1a_read_docA_r1_v4", r1_persisted_ok, "HTTP %d schema=%s" % (st, ((r1_read or {}).get("body_doc") or {}).get("schema")))

    # Publish docA r1 as unlisted
    st, pub1, raw = client.call("POST", "/api/platform/texture/publications", {
        "doc_id": doc_a_id,
        "revision_id": r1_id,
        "access_policy": {"visibility": "unlisted"},
    })
    check("1a_publish_docA_r1_unlisted", 200 <= st < 300 and pub1 and bool(pub1.get("permalink_path")),
          "HTTP %d rev=%s permalink=%s %s" % (st, (pub1 or {}).get("revision"), (pub1 or {}).get("permalink_path"), raw[:200] if st >= 300 else ""))
    if pub1:
        report["pub1"] = {k: pub1.get(k) for k in ("publication_id", "publication_version_id", "route_path", "permalink_path", "revision", "manifest_hash")}

    # 1b. Unauthenticated (401) and foreign-computer (403) writes refused without moving head
    st_unauth, _, raw_unauth = client.call("POST", "/api/texture/documents/%s/revisions" % doc_a_id, {
        "content": "unauthorized overwrite",
        "parent_revision_id": r1_id,
    }, auth=False)
    check("1b_unauth_write_401", st_unauth == 401, "HTTP %d %s" % (st_unauth, raw_unauth[:120]))

    st_foreign, _, raw_foreign = client.call("POST", "/api/texture/documents/%s/revisions" % doc_a_id, {
        "content": "foreign computer overwrite",
        "parent_revision_id": r1_id,
    }, computer=FOREIGN_COMPUTER)
    check("1b_foreign_computer_write_403", st_foreign == 403, "HTTP %d %s" % (st_foreign, raw_foreign[:120]))

    st, doc_a_head, _ = client.call("GET", "/api/texture/documents/" + doc_a_id)
    check("1b_head_unchanged_after_auth_refusals", st == 200 and (doc_a_head or {}).get("current_revision_id") == r1_id,
          "HTTP %d head=%s want=%s" % (st, (doc_a_head or {}).get("current_revision_id"), r1_id))

    # 1c. Malformed v4 payloads refused at publish (also record draft revision status explicitly)
    st_bad_doc, bad_doc, raw_bd = client.call("POST", "/api/texture/documents", {"title": "V4-3 Drill Bad " + run_tag})
    check("1c_create_bad_doc", st_bad_doc == 201 and bad_doc and bad_doc.get("doc_id"), "HTTP %d" % st_bad_doc)
    bad_doc_id = (bad_doc or {}).get("doc_id", "")
    prev_bad_head = ""
    for case_name, bad_body, bad_ent in make_malformed_v4_cases(bad_doc_id):
        st_rev, bad_rev, raw_rev = client.call("POST", "/api/texture/documents/%s/revisions" % bad_doc_id, {
            "content": "",
            "body_doc": bad_body,
            "source_entities": bad_ent,
            "parent_revision_id": prev_bad_head,
            "idempotency_key": "v4-drill-bad-%s-%s" % (case_name, run_tag),
        })
        if st_rev == 201 and bad_rev and bad_rev.get("revision_id"):
            bad_rev_id = bad_rev["revision_id"]
            st_pub, _, raw_pub = client.call("POST", "/api/platform/texture/publications", {
                "doc_id": bad_doc_id,
                "revision_id": bad_rev_id,
                "access_policy": {"visibility": "unlisted"},
            })
            check("1c_malformed_%s_refused_at_publish" % case_name, st_pub in (400, 422),
                  "draft_rev=HTTP %d (stored, unpublished) publish=HTTP %d %s" % (st_rev, st_pub, raw_pub[:180]))
            prev_bad_head = bad_rev_id
        else:
            check("1c_malformed_%s_refused_at_write" % case_name, 400 <= st_rev < 500,
                  "write=HTTP %d %s" % (st_rev, raw_rev[:180]))

    # 5. Pinned v4 transclusion across docA r1 -> r2
    st, doc_b, raw = client.call("POST", "/api/texture/documents", {"title": "V4-3 Drill B Pin " + run_tag})
    if not check("5_create_docB", st == 201 and doc_b and doc_b.get("doc_id"), "HTTP %d %s" % (st, raw[:180])):
        return 1
    doc_b_id = doc_b["doc_id"]
    report["doc_b_id"] = doc_b_id

    b_body, b_entities = make_doc_b_transclusion_v4(doc_b_id, r1_id, pub1 or {}, r1_phrase)
    st, r1_b, raw = client.call("POST", "/api/texture/documents/%s/revisions" % doc_b_id, {
        "content": "",
        "body_doc": b_body,
        "source_entities": b_entities,
        "idempotency_key": "v4-drill-b-r1-" + run_tag,
    })
    if not check("5_write_docB_pinned_transclusion", st == 201 and r1_b and r1_b.get("revision_id"), "HTTP %d %s" % (st, raw[:200])):
        return 1
    r1_b_id = r1_b["revision_id"]
    report["r1_b_id"] = r1_b_id

    st, pub_b, raw_pb = client.call("POST", "/api/platform/texture/publications", {
        "doc_id": doc_b_id,
        "revision_id": r1_b_id,
        "access_policy": {"visibility": "unlisted"},
    })
    check("5_publish_docB_unlisted", 200 <= st < 300 and pub_b and bool(pub_b.get("permalink_path")),
          "HTTP %d permalink=%s %s" % (st, (pub_b or {}).get("permalink_path"), raw_pb[:180] if st >= 300 else ""))

    # Advance docA to r2 with updated alpha and new beta node
    r2_body, r2_entities = make_doc_a_v4(doc_a_id, r2_phrase, include_beta=True)
    st, r2, raw = client.call("POST", "/api/texture/documents/%s/revisions" % doc_a_id, {
        "content": "",
        "body_doc": r2_body,
        "source_entities": r2_entities,
        "parent_revision_id": r1_id,
        "idempotency_key": "v4-drill-a-r2-" + run_tag,
    })
    if not check("5_write_docA_r2", st == 201 and r2 and r2.get("revision_id"), "HTTP %d %s" % (st, raw[:200])):
        return 1
    r2_id = r2["revision_id"]
    report["r2_id"] = r2_id

    st, pub2, raw_p2 = client.call("POST", "/api/platform/texture/publications", {
        "doc_id": doc_a_id,
        "revision_id": r2_id,
        "access_policy": {"visibility": "unlisted"},
    })
    check("5_publish_docA_r2_unlisted", 200 <= st < 300 and pub2 and bool(pub2.get("permalink_path")),
          "HTTP %d rev=%s permalink=%s %s" % (st, (pub2 or {}).get("revision"), (pub2 or {}).get("permalink_path"), raw_p2[:180] if st >= 300 else ""))
    if pub2:
        report["pub2"] = {k: pub2.get(k) for k in ("publication_id", "publication_version_id", "route_path", "permalink_path", "revision", "manifest_hash")}

    # Verify head moved to r2, while r1 and docB remain pinned to r1 without beta
    st_h, doc_a_after, _ = client.call("GET", "/api/texture/documents/" + doc_a_id)
    st_1, r1_after, _ = client.call("GET", "/api/texture/revisions/" + r1_id)
    st_2, r2_after, _ = client.call("GET", "/api/texture/revisions/" + r2_id)
    st_b, b_after, _ = client.call("GET", "/api/texture/revisions/" + r1_b_id)
    pin_check = check_pinned_unchanged(r1_after or {}, r2_after or {}, b_after or {}, r1_phrase, r2_phrase)
    check(
        "5_docA_head_r2_and_pin_preserved",
        st_h == 200 and (doc_a_after or {}).get("current_revision_id") == r2_id
        and st_1 == 200 and st_2 == 200 and st_b == 200
        and pin_check["r1_has_r1"] and not pin_check["r1_has_beta"]
        and pin_check["r2_has_r2"] and pin_check["r2_has_beta"]
        and pin_check["b_has_r1"] and not pin_check["b_has_beta"] and not pin_check["b_has_r2"],
        "head=%s checks=%s" % ((doc_a_after or {}).get("current_revision_id"), json.dumps(pin_check)),
    )

    # Confirm unlisted drill routes are NOT on the public front page or public resolve route
    st_f, front, _ = client.call("GET", "/api/platform/publications/front?limit=50", auth=False, computer="")
    front_routes = [((s.get("route") or {}).get("bare") or "") for s in ((front or {}).get("stories") or [])]
    drill_routes = [r for r in ((pub1 or {}).get("route_path"), (pub_b or {}).get("route_path")) if r]
    check("5_unlisted_not_on_public_front", st_f == 200 and not any(r in front_routes for r in drill_routes),
          "front_HTTP=%d front_count=%d leaked=%s" % (st_f, len(front_routes), [r for r in drill_routes if r in front_routes]))

    if pub1 and pub1.get("permalink_path"):
        q = urllib.parse.quote(pub1["permalink_path"], safe="/")
        st_res, _, _ = client.call("GET", "/api/platform/publications/resolve?route=" + q, auth=False, computer="")
        check("5_unlisted_not_publicly_resolvable", st_res == 404, "resolve_HTTP=%d" % st_res)

    print("REPORT_JSON " + json.dumps(report, sort_keys=True))
    print("RESULT %s" % ("PASS" if not failures else "FAIL: " + "; ".join(failures)))
    return 0 if not failures else 1


if __name__ == "__main__":
    sys.exit(main())
