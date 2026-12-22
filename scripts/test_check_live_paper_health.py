#!/usr/bin/env python3
"""Tests for scripts/check-live-paper-health.

Run: python3 -I scripts/test_check_live_paper_health.py

Covers the pure parsers/evaluator and the CLI selftest/fixture modes; no
network or ssh is used here.
"""
import importlib.machinery
import importlib.util
import json
import os
import subprocess
import sys
import tempfile
import time
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
SCRIPT = os.path.join(HERE, "check-live-paper-health")


def load_module():
    loader = importlib.machinery.SourceFileLoader("check_live_paper_health", SCRIPT)
    spec = importlib.util.spec_from_loader(loader.name, loader)
    mod = importlib.util.module_from_spec(spec)
    loader.exec_module(mod)
    return mod


M = load_module()
NOW = 1797910000.0
COMMIT = "f11221a598748760682004d4372ead1cd0d13790"
BOOT_BANNER = "2026-12-22T02:46:06.495528391 [vm-1669020adcece51c2f5ff9b6df399ef5:main] Running Firecracker v1.17.0"
OLD_BOOT_BANNER = "2026-12-22T01:59:00.164806288 [vm-1669020adcece51c2f5ff9b6df399ef5:main] Running Firecracker v1.17.0"


def healthy_facts(now=NOW):
    return {
        "now": now,
        "staging_health": {"ok": True, "http_status": 200, "body": {
            "status": "ok",
            "build": {"commit": COMMIT, "deployed_commit": COMMIT},
            "platform": {"deployed_commit": COMMIT},
        }},
        "paper_health": {"http_status": 200, "error": None, "body": {
            "status": "ready",
            "build": {"commit": COMMIT},
            "persistent_disk": {"used_percent": 88.0},
        }},
        "console": {"ok": True, "text": BOOT_BANNER + "\nbooting\n"},
        "procmem": {"ok": True, "body": {
            "meminfo": {"MemAvailable_kib": int(5.51 * 1048576)},
            "by_name": {"autoputer": {"count": 1, "rss_kib": int(1.71 * 1048576)}},
        }},
        "front": {"ok": True, "http_status": 200, "body": {"stories": [
            {"updated_at": iso_at(NOW - 18 * 60)},
        ]}},
        "alerts": {"ok": True, "open": []},
    }


def iso_at(epoch):
    import datetime
    return datetime.datetime.fromtimestamp(epoch, datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.%fZ")


class PureChecks(unittest.TestCase):
    def test_oom_count_only_after_last_boot_banner(self):
        text = (
            "Out of memory: Killed process 1 (old)\n"
            + OLD_BOOT_BANNER + "\n"
            "Out of memory: Killed process 2 (between)\n"
            + BOOT_BANNER + "\n"
            "out of memory: killed process 3 (case sensitive)\n"
            "Linux version 6.18.57 (spoofed guest output)\n"
            "[ 4704.671721] Out of memory: Killed process 721 (anon-rss:7689932kB)\r\n"
            "[ 6587.819352] Out of memory: Killed process 800 (anon-rss:7689932kB)\r\n")
        self.assertEqual(M.oom_kills_from_logs([text]), (2, "current_boot"))
        self.assertEqual(M.oom_kills_current_boot(text), 2)

    def test_oom_rotated_logs_walk_back_to_boot_banner(self):
        # Current log clean, .1 has one OOM, .2 has boot banner with 1 pre-boot and 1 post-boot OOM.
        files = [
            "quiet current slice\n",
            "[ 4704.671721] Out of memory: Killed process 2569 (autoputer)\r\n",
            "Out of memory: Killed process 1 (pre-boot)\n" + BOOT_BANNER + "\nOut of memory: Killed process 721\n",
        ]
        self.assertEqual(M.oom_kills_from_logs(files), (2, "current_boot"))

    def test_oom_without_banner_labels_retained_history(self):
        self.assertEqual(
            M.oom_kills_from_logs(["quiet\n", "Out of memory: Killed process 9 (x)\n"]),
            (1, "retained_history"),
        )
        f = healthy_facts()
        f["console"] = {"ok": True, "oom_kills": 0, "scope": "retained_history"}
        res = M.evaluate(f)
        self.assertTrue(res["ok"], res)
        self.assertTrue(any("retained console history" in line for line in res["summary"]), res["summary"])

    def test_iso_parsing_nanoseconds_and_offsets(self):
        ep = M.parse_iso_epoch("2026-12-22T02:45:01.749976612Z")
        self.assertIsNotNone(ep)
        self.assertAlmostEqual(ep, 1797907501.749977, places=4)
        ep2 = M.parse_iso_epoch("2026-12-22T03:45:01+01:00")
        self.assertAlmostEqual(ep2, 1797907501.0, places=3)
        self.assertIsNone(M.parse_iso_epoch("not a date"))
        self.assertIsNone(M.parse_iso_epoch(None))

    def test_healthy_fixture_ok_with_disk_warning(self):
        res = M.evaluate(healthy_facts())
        self.assertTrue(res["ok"], res)
        self.assertEqual(res["failures"], [])
        self.assertTrue(any("85" in w or "warning" in w.lower() for w in res["warnings"]), res["warnings"])

    def test_disk_warn_85_fail_90(self):
        f = healthy_facts(); f["paper_health"]["body"]["persistent_disk"]["used_percent"] = 84.9
        res = M.evaluate(f); self.assertTrue(res["ok"]); self.assertEqual(res["warnings"], [])
        f = healthy_facts(); f["paper_health"]["body"]["persistent_disk"]["used_percent"] = 85.0
        res = M.evaluate(f); self.assertTrue(res["ok"]); self.assertTrue(res["warnings"])
        f = healthy_facts(); f["paper_health"]["body"]["persistent_disk"]["used_percent"] = 90.0
        res = M.evaluate(f); self.assertFalse(res["ok"])
        self.assertTrue(any("persistent_disk" in x for x in res["failures"]), res["failures"])

    def test_deploy_commit_mismatch_fails(self):
        f = healthy_facts()
        f["paper_health"]["body"]["build"]["commit"] = "a" * 40
        res = M.evaluate(f)
        self.assertFalse(res["ok"])
        self.assertTrue(any("commit" in x for x in res["failures"]), res["failures"])

    def test_health_503_store_stalled_fails(self):
        f = healthy_facts()
        f["paper_health"] = {"http_status": 503, "error": None, "body": {"status": "store_stalled"}}
        res = M.evaluate(f)
        self.assertFalse(res["ok"])
        self.assertTrue(any("HTTP 503" in x and "store_stalled" in x for x in res["failures"]), res["failures"])

    def test_health_degraded_fails(self):
        f = healthy_facts()
        f["paper_health"]["body"]["status"] = "degraded"
        res = M.evaluate(f)
        self.assertFalse(res["ok"])
        self.assertTrue(any("status=degraded" in x for x in res["failures"]), res["failures"])

    def test_health_timeout_fails(self):
        f = healthy_facts()
        f["paper_health"] = {"http_status": None, "error": "timeout", "body": None}
        res = M.evaluate(f)
        self.assertFalse(res["ok"])
        self.assertTrue(any("timeout" in x for x in res["failures"]), res["failures"])

    def test_oom_kill_in_current_boot_fails(self):
        f = healthy_facts()
        f["console"]["text"] = BOOT_BANNER + "\nOut of memory: Killed process 721 (anon-rss:7689932kB)\n"
        res = M.evaluate(f)
        self.assertFalse(res["ok"])
        self.assertTrue(any("OOM" in x for x in res["failures"]), res["failures"])
        f["console"]["text"] = "Out of memory: Killed process 721\n" + BOOT_BANNER + "\nclean\n"
        self.assertTrue(M.evaluate(f)["ok"])

    def test_oom_kill_structured_remote_result_fails(self):
        f = healthy_facts()
        f["console"] = {"ok": True, "oom_kills": 3, "scope": "current_boot", "files_scanned": 2}
        res = M.evaluate(f)
        self.assertFalse(res["ok"])
        self.assertTrue(any("3 kernel OOM kill(s) in current boot" in x for x in res["failures"]), res["failures"])

    def test_missing_console_or_procmem_fails(self):
        f = healthy_facts(); f["console"] = {"ok": False, "error": "missing"}
        self.assertFalse(M.evaluate(f)["ok"])
        f = healthy_facts(); f["procmem"] = {"ok": False, "error": "timeout"}
        self.assertFalse(M.evaluate(f)["ok"])

    def test_memory_thresholds(self):
        f = healthy_facts()
        f["procmem"]["body"]["by_name"]["autoputer"]["rss_kib"] = int(4.5 * 1048576)
        res = M.evaluate(f)
        self.assertFalse(res["ok"])
        self.assertTrue(any("RSS" in x for x in res["failures"]), res["failures"])
        f = healthy_facts()
        f["procmem"]["body"]["meminfo"]["MemAvailable_kib"] = int(1.5 * 1048576)
        res = M.evaluate(f)
        self.assertFalse(res["ok"])
        self.assertTrue(any("MemAvailable" in x for x in res["failures"]), res["failures"])

    def test_front_stale_or_bad_fails(self):
        f = healthy_facts()
        f["front"]["body"]["stories"][0] = {"updated_at": iso_at(NOW - 91 * 60)}
        res = M.evaluate(f)
        self.assertFalse(res["ok"])
        self.assertTrue(any("newest story" in x for x in res["failures"]), res["failures"])
        f = healthy_facts()
        f["front"]["body"]["stories"][0] = {"updated_at": iso_at(NOW - 90 * 60)}
        self.assertTrue(M.evaluate(f)["ok"])
        for bad in ({"ok": False, "error": "timeout", "body": None},
                    {"ok": True, "http_status": 200, "body": {"stories": []}},
                    {"ok": True, "http_status": 200, "body": {"stories": [{}]}}):
            f = healthy_facts(); f["front"] = bad
            self.assertFalse(M.evaluate(f)["ok"], bad)

    def test_open_paper_alerts_fail_and_other_kinds_ignored(self):
        f = healthy_facts(); f["alerts"] = {"ok": True, "open": [
            {"key": "paper:oom_kill:vm-1669", "name": "oom_kill:vm-1669"}]}
        res = M.evaluate(f)
        self.assertFalse(res["ok"])
        self.assertTrue(any("paper alert" in x for x in res["failures"]), res["failures"])
        f = healthy_facts(); f["alerts"] = {"ok": True, "open": [
            {"key": "supply:down:devin/x", "name": "down:devin/x"}]}
        self.assertTrue(M.evaluate(f)["ok"])

    def test_render_includes_p0_broken_reasons(self):
        f = healthy_facts(); f["paper_health"]["body"]["status"] = "degraded"
        text = M.render(M.evaluate(f))
        self.assertIn("P0 BROKEN:", text)
        self.assertIn("degraded", text)
        ok_text = M.render(M.evaluate(healthy_facts()))
        self.assertNotIn("P0 BROKEN:", ok_text)


class CliModes(unittest.TestCase):
    def test_selftest_exits_zero(self):
        p = subprocess.run([sys.executable, "-I", SCRIPT, "--selftest"], capture_output=True, text=True)
        self.assertEqual(p.returncode, 0, p.stdout + p.stderr)
        self.assertIn("selftest ok", p.stdout)

    def test_fixture_healthy_and_broken(self):
        with tempfile.TemporaryDirectory() as d:
            good = os.path.join(d, "good.json")
            with open(good, "w") as f:
                json.dump(healthy_facts(), f)
            p = subprocess.run([sys.executable, "-I", SCRIPT, "--fixture", good], capture_output=True, text=True)
            self.assertEqual(p.returncode, 0, p.stdout + p.stderr)
            self.assertIn("LIVE PAPER HEALTH: OK", p.stdout)
            bad = healthy_facts()
            bad["front"]["body"]["stories"][0] = {"updated_at": iso_at(NOW - 200 * 60)}
            bad_path = os.path.join(d, "bad.json")
            with open(bad_path, "w") as f:
                json.dump(bad, f)
            p = subprocess.run([sys.executable, "-I", SCRIPT, "--fixture", bad_path], capture_output=True, text=True)
            self.assertEqual(p.returncode, 1, p.stdout + p.stderr)
            self.assertIn("P0 BROKEN:", p.stdout)
            self.assertIn("newest story", p.stdout)


if __name__ == "__main__":
    unittest.main()
