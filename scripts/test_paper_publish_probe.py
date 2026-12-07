#!/usr/bin/env python3
"""Behavioural test for scripts/paper-publish-probe.py.

It runs the real script against a real local HTTP server that plays the front
route, with a fake `journalctl` first on PATH and temp tiers, ownerships and
uptime files. The clock is pinned with PAPER_PUBLISH_NOW. Run:
    python3 -I scripts/test_paper_publish_probe.py
"""
import http.server
import json
import os
import stat
import subprocess
import sys
import tempfile
import threading
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
PROBE = os.path.join(HERE, "paper-publish-probe.py")
VM = "vm-1669020adcece51c2f5ff9b6df399ef5"
COMPUTER = "computer-1355b83bced1613eb048ee28d66688a8"
NOW = "2026-12-06T12:00:00Z"

FAKE_JOURNALCTL = """#!/bin/sh
if [ -n "$FAKE_JOURNAL_RC" ]; then echo "boom" >&2; exit "$FAKE_JOURNAL_RC"; fi
pattern=""
while [ $# -gt 0 ]; do
  if [ "$1" = "--grep" ]; then pattern="$2"; fi
  shift
done
grep -F -- "$pattern" "$FAKE_JOURNAL_FILE" || exit 1
"""


class FrontServer:
    """Serves one canned (status, body) on every GET."""

    def __init__(self):
        outer = self
        self.status = 200
        self.body = b"{}"

        class H(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                outer.path = self.path
                self.send_response(outer.status)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(outer.body)

            def log_message(self, *a):
                pass

        self.srv = http.server.HTTPServer(("127.0.0.1", 0), H)
        self.url = f"http://127.0.0.1:{self.srv.server_port}/api/platform/publications/front?limit=50"
        threading.Thread(target=self.srv.serve_forever, daemon=True).start()

    def stop(self):
        self.srv.shutdown()
        self.srv.server_close()


def front(*stamps):
    return json.dumps({"stories": [{"id": f"s{i}", "updated_at": s} for i, s in enumerate(stamps)],
                       "next_cursor": "", "sections": []}).encode()


class PaperPublishProbe(unittest.TestCase):
    def setUp(self):
        self.server = FrontServer()
        self.dir = tempfile.TemporaryDirectory()
        d = self.dir.name
        self.write("tiers.json", json.dumps({"platform_computers": [{"computer_id": COMPUTER}]}))
        self.write("ownerships.json", json.dumps({"ownerships": {"2": {"vm_id": VM, "computer_id": COMPUTER}}}))
        self.write("uptime", "36000.00 1.0\n")
        self.write("journal", "")
        os.makedirs(os.path.join(d, "bin"))
        fake = os.path.join(d, "bin", "journalctl")
        with open(fake, "w") as f:
            f.write(FAKE_JOURNALCTL)
        os.chmod(fake, os.stat(fake).st_mode | stat.S_IEXEC)

    def tearDown(self):
        self.server.stop()
        self.dir.cleanup()

    def write(self, name, text):
        with open(os.path.join(self.dir.name, name), "w") as f:
            f.write(text)

    def run_probe(self, **extra):
        d = self.dir.name
        env = {
            "PATH": os.path.join(d, "bin") + os.pathsep + os.environ["PATH"],
            "PAPER_PUBLISH_URL": self.server.url,
            "PAPER_PUBLISH_NOW": NOW,
            "PAPER_TIERS_FILE": os.path.join(d, "tiers.json"),
            "OWNERSHIPS_FILE": os.path.join(d, "ownerships.json"),
            "PROC_UPTIME": os.path.join(d, "uptime"),
            "FAKE_JOURNAL_FILE": os.path.join(d, "journal"),
        }
        env.update(extra)
        proc = subprocess.run([sys.executable, "-I", PROBE], env=env, capture_output=True, text=True, timeout=60)
        return proc.returncode, proc.stdout + proc.stderr

    def serve(self, body, status=200):
        self.server.body = body
        self.server.status = status

    def calls(self):
        self.write("journal", f"2026-12-06T11:59:00 gateway: inference succeeded for autoputer {VM} (provider=x)\n")

    def test_fresh_publication_is_ok_and_reports_age_and_newest(self):
        self.serve(front("2026-12-06T11:50:00.5Z", "2026-12-06T11:30:00Z"))
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn("ok ", out)
        self.assertIn("age_minutes=10", out)
        self.assertIn("newest=2026-12-06T11:50:00.5Z", out)
        self.assertNotIn("<3>", out)

    def test_quiet_publication_alerts_at_error_priority_and_fails_the_unit_with_2(self):
        self.serve(front("2026-12-06T06:30:18.996963132Z", "2026-12-06T05:00:00Z"))
        rc, out = self.run_probe()
        self.assertEqual(rc, 2, out)
        self.assertIn("<3>paper-publish-probe: ALERT", out)
        self.assertIn("age_minutes=330", out)
        self.assertIn("newest=2026-12-06T06:30:18.996963132Z", out)

    def test_quiet_with_model_calls_says_calls_but_no_publishing(self):
        self.serve(front("2026-12-06T06:30:18Z"))
        self.calls()
        rc, out = self.run_probe()
        self.assertEqual(rc, 2, out)
        self.assertIn("ALERT", out)
        self.assertIn("the paper made 1 model calls in the last 45 min", out)
        self.assertIn("working and not publishing", out)

    def test_quiet_without_model_calls_does_not_claim_calls(self):
        self.serve(front("2026-12-06T06:30:18Z"))
        rc, out = self.run_probe()
        self.assertEqual(rc, 2, out)
        self.assertIn("ALERT", out)
        self.assertNotIn("the paper made", out)
        self.assertIn("and made no model call in the last 45 min", out)

    def test_activity_read_failure_still_alerts_and_says_so(self):
        self.serve(front("2026-12-06T06:30:18Z"))
        rc, out = self.run_probe(FAKE_JOURNAL_RC="2")
        self.assertEqual(rc, 2, out)
        self.assertIn("<3>paper-publish-probe: ALERT", out)
        self.assertIn("activity reading failed", out)
        self.assertNotIn("the paper made", out)

    def test_activity_lookup_failure_still_alerts_and_says_so(self):
        self.serve(front("2026-12-06T06:30:18Z"))
        rc, out = self.run_probe(PAPER_TIERS_FILE=os.path.join(self.dir.name, "missing.json"))
        self.assertEqual(rc, 2, out)
        self.assertIn("ALERT", out)
        self.assertIn("activity reading failed", out)

    def test_quiet_minutes_is_settable(self):
        self.serve(front("2026-12-06T11:00:00Z"))
        rc, out = self.run_probe(PAPER_PUBLISH_QUIET_MINUTES="30")
        self.assertEqual(rc, 2, out)
        self.assertIn("ALERT", out)
        rc, out = self.run_probe(PAPER_PUBLISH_QUIET_MINUTES="120")
        self.assertEqual(rc, 0, out)
        self.assertIn("ok ", out)

    def test_the_probe_keeps_no_state_and_fails_on_every_quiet_tick(self):
        self.serve(front("2026-12-06T06:30:00Z"))
        for now in ("2026-12-06T12:00:00Z", "2026-12-06T12:05:00Z", "2026-12-06T18:00:00Z"):
            rc, out = self.run_probe(PAPER_PUBLISH_NOW=now)
            self.assertEqual(rc, 2, out)
            self.assertIn("<3>paper-publish-probe: ALERT", out)
        self.serve(front("2026-12-06T18:04:00Z"))
        rc, out = self.run_probe(PAPER_PUBLISH_NOW="2026-12-06T18:10:00Z")
        self.assertEqual(rc, 0, out)
        self.assertIn("ok ", out)
        self.assertNotIn("<3>", out)
        self.assertEqual(os.listdir(self.dir.name).count("state"), 0)

    def test_a_blind_probe_fails_with_status_1_on_every_tick(self):
        self.serve(b"junk")
        for now in ("2026-12-06T12:00:00Z", "2026-12-06T12:05:00Z"):
            rc, out = self.run_probe(PAPER_PUBLISH_NOW=now)
            self.assertEqual(rc, 1, out)

    def test_route_unreachable_is_probe_error(self):
        self.server.stop()
        self.server = FrontServer()  # a fresh port, then close it so nothing listens
        url = self.server.url
        self.server.stop()
        rc, out = self.run_probe(PAPER_PUBLISH_URL=url)
        self.assertEqual(rc, 1, out)
        self.assertIn("<3>paper-publish-probe: probe-error", out)
        self.assertNotIn("ok ", out)

    def test_non_200_is_probe_error(self):
        self.serve(front("2026-12-06T11:50:00Z"), status=502)
        rc, out = self.run_probe()
        self.assertEqual(rc, 1, out)
        self.assertIn("probe-error", out)
        self.assertIn("502", out)

    def test_malformed_json_is_probe_error(self):
        self.serve(b"<html>not json")
        rc, out = self.run_probe()
        self.assertEqual(rc, 1, out)
        self.assertIn("probe-error", out)

    def test_wrong_shape_is_probe_error(self):
        self.serve(b'["stories"]')
        rc, out = self.run_probe()
        self.assertEqual(rc, 1, out)
        self.assertIn("probe-error", out)

    def test_empty_stories_is_probe_error_not_quiet(self):
        self.serve(front())
        rc, out = self.run_probe()
        self.assertEqual(rc, 1, out)
        self.assertIn("probe-error", out)
        self.assertNotIn("ALERT", out)

    def test_unparseable_or_missing_timestamps_are_probe_errors(self):
        for body in (front("yesterday"), front(""),
                     json.dumps({"stories": [{"id": "x"}]}).encode(),
                     front("2026-12-06T11:50:00Z", "garbage")):
            self.serve(body)
            rc, out = self.run_probe()
            self.assertEqual(rc, 1, out)
            self.assertIn("probe-error", out)
            self.assertNotIn("ok ", out)

    def test_future_timestamp_beyond_skew_is_probe_error(self):
        self.serve(front("2026-12-06T12:30:00Z"))
        rc, out = self.run_probe()
        self.assertEqual(rc, 1, out)
        self.assertIn("probe-error", out)
        self.assertIn("future", out)

    def test_small_future_skew_is_tolerated(self):
        self.serve(front("2026-12-06T12:01:00Z"))
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn("ok ", out)

    def test_nanosecond_rfc3339_with_z_and_offsets_parse(self):
        self.serve(front("2026-12-06T11:59:59.996963132Z"))
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn("ok ", out)
        self.serve(front("2026-12-06T13:50:00+02:00"))  # 11:50Z
        rc, out = self.run_probe()
        self.assertIn("age_minutes=10", out)

    def test_recent_boot_is_skipped_even_when_route_is_down(self):
        self.write("uptime", "600.00 1.0\n")
        self.serve(b"nope", status=500)
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn("skipped", out)
        self.assertNotIn("<3>", out)

    def test_unreadable_uptime_is_probe_error(self):
        rc, out = self.run_probe(PROC_UPTIME=os.path.join(self.dir.name, "nope"))
        self.assertEqual(rc, 1, out)
        self.assertIn("probe-error", out)


if __name__ == "__main__":
    unittest.main()
