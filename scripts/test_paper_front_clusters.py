#!/usr/bin/env python3
"""Behavioural tests for scripts/paper-front-clusters.py.

  python3 -I scripts/test_paper_front_clusters.py

Failure list written first:
- rank-slot cost counts duplicate/update excess but never collapses related
  stories or false lexical controls;
- a labelled group may not reuse a publication or name one missing from the
  snapshot;
- duplicate lowercase titles are reported even when cosine misses them;
- the CLI writes deterministic JSON with page hashes.
"""
import hashlib
import importlib.util
import json
import os
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
SCRIPT = os.path.join(HERE, "paper-front-clusters.py")
spec = importlib.util.spec_from_file_location("paper_front_clusters", SCRIPT)
pfc = importlib.util.module_from_spec(spec)
spec.loader.exec_module(pfc)


def story(pid, title, dek, updated, rank):
    return {
        "publication_id": pid,
        "title": title,
        "dek": dek,
        "updated_at": updated,
        "version_count": 1 + (rank % 2),
        "latest_revision": 2 + rank,
        "route": {
            "bare": f"/pub/texture/{pid}",
            "permalink": f"/pub/texture/{pid}/v{2 + rank}",
        },
        "prominence": 0.5 if rank != 4 else 0.475,
        "section": "world" if rank < 6 else "culture",
        "source_count": 2,
        "words": 120 + rank,
    }


ROWS = [
    story("pub-a", "Harbour ferry line opens today",
          "New harbour ferry line begins service with two boats.",
          "2026-12-28T09:09:00Z", 0),
    story("pub-b", "Storm warning issued for northern coast",
          "Forecasters warn of heavy rain and strong winds along northern coast.",
          "2026-12-28T09:08:00Z", 1),
    story("pub-c", "Harbour ferry line opens today",
          "New harbour ferry line begins service with two boats and a third next week.",
          "2026-12-28T09:07:00Z", 2),
    story("pub-d", "Storm warning upgraded to red for northern coast",
          "Forecasters upgrade warning to red with heavy rain and strong winds.",
          "2026-12-28T09:06:00Z", 3),
    story("pub-e", "Court hears election petition",
          "Court begins hearing petition against parliamentary election result.",
          "2026-12-28T09:05:00Z", 4),
    story("pub-f", "Election petition hearing continues",
          "Second day of hearing on petition against parliamentary election result.",
          "2026-12-28T09:04:00Z", 5),
    story("pub-g", "Quake strikes coast of Washington",
          "Magnitude 2.8 earthquake recorded near Queets at shallow depth.",
          "2026-12-28T09:03:00Z", 6),
    story("pub-h", "Quake strikes near Luzhou, China",
          "Magnitude 5.1 earthquake struck near Luzhou at shallow depth.",
          "2026-12-28T09:02:00Z", 7),
    story("pub-i", "Band announces retirement from live shows",
          "Brazilian band announces retirement after fifty years on stage.",
          "2026-12-28T09:01:00Z", 8),
    story("pub-j", "Band announces retirement from live shows",
          "Brazilian band will stop live performances after fifty years.",
          "2026-12-28T09:00:00Z", 9),
]

LABELS = {
    "selection": "fixture",
    "groups": [
        {"id": "g1", "label": "repeat", "members": ["pub-a", "pub-c"],
         "reason": "same ferry opening"},
        {"id": "g2", "label": "update", "members": ["pub-b", "pub-d"],
         "reason": "warning upgraded"},
        {"id": "g3", "label": "related", "members": ["pub-e", "pub-f"],
         "reason": "same election, separate hearings"},
        {"id": "g4", "label": "control", "members": ["pub-g", "pub-h"],
         "reason": "different earthquakes with template deks"},
        {"id": "g5", "label": "repeat", "members": ["pub-i", "pub-j"],
         "reason": "same band retirement"},
    ],
}


class PaperFrontClusters(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.pages = os.path.join(self.tmp.name, "pages")
        os.makedirs(self.pages)
        self.page_bytes = []
        for i in range(2):
            body = json.dumps({"stories": ROWS[i * 5:(i + 1) * 5]}).encode()
            self.page_bytes.append(body)
            with open(os.path.join(self.pages, f"page{i}"), "wb") as f:
                f.write(body)
        self.labels_path = os.path.join(self.tmp.name, "labels.json")
        with open(self.labels_path, "w") as f:
            json.dump(LABELS, f)

    def tearDown(self):
        self.tmp.cleanup()

    def test_snapshot_and_exact_title_duplicates(self):
        rows = pfc.load_pages(self.pages)
        snap = pfc.snapshot_summary(rows, self.page_bytes)
        self.assertEqual(snap["rows"], 10)
        self.assertEqual(snap["unique_publications"], 10)
        self.assertEqual(snap["unique_routes"], 10)
        self.assertTrue(snap["order_matches_updated_at_desc"])
        self.assertEqual(snap["prominence"]["values"], {"0.475": 1, "0.5": 9})
        dup = snap["exact_duplicate_titles"]
        self.assertEqual(len(dup), 2)
        self.assertEqual(dup[0]["ranks"], [0, 2])
        self.assertEqual(dup[1]["ranks"], [8, 9])

    def test_reviewed_slot_cost_never_collapses_related_or_control(self):
        rows = pfc.load_pages(self.pages)
        out = pfc.summarize_review(rows, LABELS)
        by = out["by_label"]
        self.assertEqual(by["repeat"]["groups"], 2)
        self.assertEqual(by["repeat"]["publications"], 4)
        self.assertEqual(by["repeat"]["avoidable_slots_total"], 2)
        self.assertEqual(by["update"]["avoidable_slots_total"], 1)
        self.assertEqual(by["related"]["avoidable_slots_total"], 0)
        self.assertEqual(by["control"]["avoidable_slots_total"], 0)
        self.assertEqual(by["related"]["windows"]["10"]["publications"], 2)
        self.assertEqual(by["related"]["windows"]["10"]["avoidable_slots"], 0)
        self.assertEqual(out["ranked_slot_cost"]["avoidable_slots_total"], 3)

    def test_invalid_labels_fail(self):
        rows = pfc.load_pages(self.pages)
        cases = [
            {"groups": [
                {"id": "a", "label": "repeat", "members": ["pub-a", "pub-c"], "reason": "x"},
                {"id": "b", "label": "repeat", "members": ["pub-c", "pub-i"], "reason": "y"},
            ]},
            {"groups": [
                {"id": "a", "label": "repeat", "members": ["pub-a", "pub-missing"], "reason": "x"},
            ]},
            {"groups": [
                {"id": "a", "label": "mystery", "members": ["pub-a", "pub-b"], "reason": "x"},
            ]},
            {"groups": [
                {"id": "a", "label": "repeat", "members": ["pub-a"], "reason": "x"},
            ]},
        ]
        for bad in cases:
            with self.assertRaises(ValueError):
                pfc.validate_labels(rows, bad)

    def test_lexical_scan_reports_thresholds_and_chaining(self):
        rows = pfc.load_pages(self.pages)
        scan = pfc.lexical_scan(rows)
        self.assertIn("0.45", scan["thresholds"])
        self.assertIn("0.30", scan["thresholds"])
        self.assertGreaterEqual(scan["thresholds"]["0.30"]["clusters"], 1)
        self.assertIn("largest", scan["thresholds"]["0.30"])
        self.assertIn("windows", scan["thresholds"]["0.30"])

    def test_cli_is_deterministic_and_hashes_pages(self):
        cmd = [sys.executable, "-I", SCRIPT, self.pages, self.labels_path]
        first = subprocess.run(cmd, capture_output=True, text=True, check=True)
        second = subprocess.run(cmd, capture_output=True, text=True, check=True)
        self.assertEqual(first.stdout, second.stdout)
        out = json.loads(first.stdout)
        self.assertEqual(
            out["page_sha256"],
            [hashlib.sha256(b).hexdigest() for b in self.page_bytes],
        )
        self.assertEqual(len(out["reviewed"]["groups"]), 5)


if __name__ == "__main__":
    unittest.main()
