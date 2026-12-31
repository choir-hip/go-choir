#!/usr/bin/env python3
"""Behavioural test for scripts/paper-liveness-probe.py.

It runs the real script with a fake `journalctl` first on PATH and temp tiers,
ownerships and uptime files. Run: python3 scripts/test_paper_liveness_probe.py
"""
import datetime
import http.server
import json
import os
import stat
import subprocess
import sys
import tempfile
import threading
import time
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
PROBE = os.path.join(HERE, "paper-liveness-probe.py")
VM = "vm-1669020adcece51c2f5ff9b6df399ef5"
COMPUTER = "computer-1355b83bced1613eb048ee28d66688a8"

FAKE_JOURNALCTL = """#!/bin/sh
# Fake journalctl: prints $FAKE_JOURNAL_FILE lines containing the --grep pattern,
# or fails with $FAKE_JOURNAL_RC when set.
if [ -n "$FAKE_JOURNAL_RC" ]; then echo "boom" >&2; exit "$FAKE_JOURNAL_RC"; fi
pattern=""
while [ $# -gt 0 ]; do
  if [ "$1" = "--grep" ]; then pattern="$2"; fi
  shift
done
grep -F -- "$pattern" "$FAKE_JOURNAL_FILE" || exit 1
"""


class PaperLivenessProbe(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        d = self.dir.name
        self.write("tiers.json", json.dumps({"platform_computers": [{"computer_id": COMPUTER, "note": "paper"}]}))
        self.write("ownerships.json", json.dumps({"ownerships": {
            "1": {"vm_id": "vm-other", "computer_id": "computer-other"},
            "2": {"vm_id": VM, "computer_id": COMPUTER}}}))
        self.write("uptime", "36000.00 1.0\n")
        self.write("journal", "")
        os.makedirs(os.path.join(d, "bin"))
        fake = os.path.join(d, "bin", "journalctl")
        with open(fake, "w") as f:
            f.write(FAKE_JOURNALCTL)
        os.chmod(fake, os.stat(fake).st_mode | stat.S_IEXEC)

    def tearDown(self):
        self.dir.cleanup()

    def write(self, name, text):
        with open(os.path.join(self.dir.name, name), "w") as f:
            f.write(text)

    def run_probe(self, **extra):
        d = self.dir.name
        env = {
            "PATH": os.path.join(d, "bin") + os.pathsep + os.environ["PATH"],
            "PAPER_TIERS_FILE": os.path.join(d, "tiers.json"),
            "OWNERSHIPS_FILE": os.path.join(d, "ownerships.json"),
            "PROC_UPTIME": os.path.join(d, "uptime"),
            "FAKE_JOURNAL_FILE": os.path.join(d, "journal"),
            # The original liveness tests do not exercise the HTTP or console
            # checks: keep them offline and without a console file.
            "PAPER_FRONT_URL": "",
            "VMCTL_RECORDS_DIR": os.path.join(d, "vmstate"),
        }
        env.update(extra)
        proc = subprocess.run([sys.executable, "-I", PROBE], env=env, capture_output=True, text=True)
        return proc.returncode, proc.stdout + proc.stderr

    def test_recent_inference_is_ok(self):
        self.write("journal", f"2026-10-15T13:00:03 gateway: inference succeeded for autoputer {VM} (provider=chatgpt)\n")
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn("ok ", out)
        self.assertIn(VM, out)
        self.assertNotIn("ALERT", out)

    def test_no_paper_inference_alerts_at_error_priority_and_names_the_vm(self):
        # Other computers' calls do not count as the paper's.
        self.write("journal", "2026-10-15T13:00:03 gateway: inference succeeded for autoputer vm-other (provider=x)\n")
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn("<3>paper-liveness-probe: ALERT", out)
        self.assertIn(VM, out)

    def test_vm_is_looked_up_from_the_platform_computer_not_hardcoded(self):
        self.write("ownerships.json", json.dumps({"ownerships": [{"vm_id": "vm-reminted", "computer_id": COMPUTER}]}))
        self.write("journal", "2026-10-15T13:00:03 gateway: inference succeeded for autoputer vm-reminted (p)\n")
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn("vm=vm-reminted", out)
        self.assertNotIn("ALERT", out)

    def test_fresh_boot_is_skipped_not_alerted(self):
        self.write("uptime", "600.00 1.0\n")
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn("skipped", out)
        self.assertNotIn("ALERT", out)

    def test_unresolvable_vm_is_a_probe_error_that_fails_the_unit(self):
        self.write("ownerships.json", json.dumps({"ownerships": {}}))
        rc, out = self.run_probe()
        self.assertEqual(rc, 1, out)
        self.assertIn("probe-error", out)

    def test_unreadable_journal_is_a_probe_error_not_an_alert(self):
        rc, out = self.run_probe(FAKE_JOURNAL_RC="2")
        self.assertEqual(rc, 1, out)
        self.assertIn("probe-error", out)
        self.assertNotIn("ALERT", out)

    def test_override_vm_id(self):
        self.write("journal", "2026-10-15T13:00:03 gateway: inference succeeded for autoputer vm-x (p)\n")
        rc, out = self.run_probe(PAPER_VM_ID="vm-x")
        self.assertEqual(rc, 0, out)
        self.assertIn("vm=vm-x", out)

    # --- new paper health checks (failure-first) ---

    def write_console(self, text, vm=VM, suffix=""):
        d = os.path.join(self.dir.name, "vmstate", vm)
        os.makedirs(d, exist_ok=True)
        name = "console.log" if not suffix else f"console.log.{suffix}"
        with open(os.path.join(d, name), "w") as f:
            f.write(text)

    @staticmethod
    def boot_banner(ts="2026-12-22T02:46:06.495528391", vm=VM):
        return f"{ts} [{vm}:main] Running Firecracker v1.17.0"

    def set_ownership_url(self, url):
        self.write("ownerships.json", json.dumps({"ownerships": {
            "1": {"vm_id": "vm-other", "computer_id": "computer-other"},
            "2": {"vm_id": VM, "computer_id": COMPUTER, "computer_url": url}}}))

    def start_server(self, routes):
        """Start a local HTTP server routing path -> (status, body[, delay])."""
        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                route = routes.get(self.path.split("?")[0])
                if route is None:
                    self.send_response(404)
                    self.end_headers()
                    return
                status, body = route[0], route[1]
                delay = route[2] if len(route) > 2 else 0
                if delay:
                    time.sleep(delay)
                try:
                    payload = body.encode() if isinstance(body, str) else json.dumps(body).encode()
                    self.send_response(status)
                    self.send_header("Content-Type", "application/json")
                    self.send_header("Content-Length", str(len(payload)))
                    self.end_headers()
                    self.wfile.write(payload)
                except (BrokenPipeError, ConnectionResetError):
                    pass

            def log_message(self, *args):
                pass

        srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        srv.daemon_threads = True
        t = threading.Thread(target=srv.serve_forever, daemon=True)
        t.start()
        self.addCleanup(srv.shutdown)
        self.addCleanup(srv.server_close)
        return f"http://127.0.0.1:{srv.server_address[1]}"

    @staticmethod
    def iso_ago(minutes):
        t = datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(minutes=minutes)
        return t.strftime("%Y-%m-%dT%H:%M:%SZ")

    def test_inference_ok_emits_health_ok_line(self):
        self.write("journal", f"2026-10-15T13:00:03 gateway: inference succeeded for autoputer {VM} (p)\n")
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn(f"paper-liveness-probe: PAPER-HEALTH-OK kind=inference_quiet vm={VM}", out)
        self.assertNotIn("kind=inference_quiet vm=" + VM + " detail", out)

    def test_inference_alert_emits_health_alert_line_and_exits_zero(self):
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn(f"<3>paper-liveness-probe: PAPER-HEALTH-ALERT kind=inference_quiet vm={VM}", out)
        self.assertIn("<3>paper-liveness-probe: ALERT", out)

    def test_oom_kill_after_boot_banner_alerts(self):
        self.write_console(
            "Out of memory: Killed process 1 (old boot)\n"
            + self.boot_banner("2026-12-22T01:59:00.164806288") + "\n"
            "Out of memory: Killed process 2 (between boots)\n"
            + self.boot_banner("2026-12-22T02:46:06.495528391") + "\n"
            "booting\n"
            "[ 4704.671721] Out of memory: Killed process 721 (anon-rss:7689932kB)\r\n"
            "[ 6587.819352] Out of memory: Killed process 800 (anon-rss:7689932kB)\r\n")
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn(
            f"<3>paper-liveness-probe: PAPER-HEALTH-ALERT kind=oom_kill vm={VM} detail=count=2_current_boot",
            out,
        )

    def test_oom_kill_before_last_boot_banner_is_ignored(self):
        # Older rotated .1 has OOMs from previous boot; console.log has current Firecracker banner and 0 OOMs after it.
        self.write_console(
            "[ 9495.586360] Out of memory: Killed process 4316 (anon-rss:7716528kB)\r\n"
            + self.boot_banner("2026-12-22T01:59:00.164806288") + "\n",
            suffix="1",
        )
        self.write_console(
            "[ 9999.000000] Out of memory: Killed process 721 (anon-rss:7689932kB)\r\n"
            + self.boot_banner("2026-12-22T02:46:06.495528391") + "\n"
            "booting clean\n")
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn(f"paper-liveness-probe: PAPER-HEALTH-OK kind=oom_kill vm={VM}", out)
        self.assertNotIn("kind=oom_kill vm=" + VM + " detail", out)

    def test_oom_kill_in_rotated_console_after_current_boot_banner_alerts(self):
        # Current boot started in console.log.2; console.log rotated cleanly, but .1 and .2 after boot have OOMs.
        self.write_console("quiet current slice\n")
        self.write_console("[ 4704.671721] Out of memory: Killed process 2569 (autoputer)\r\n", suffix="1")
        self.write_console(
            "[ 100.000000] Out of memory: Killed process 111 (prior boot)\r\n"
            + self.boot_banner("2026-12-22T02:46:06.495528391") + "\n"
            "[ 954.949028] Out of memory: Killed process 721 (autoputer)\r\n",
            suffix="2",
        )
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn(
            f"<3>paper-liveness-probe: PAPER-HEALTH-ALERT kind=oom_kill vm={VM} detail=count=2_current_boot",
            out,
        )

    def test_oom_without_boot_banner_scans_retained_history(self):
        self.write_console("quiet current log\n")
        self.write_console("[ 721.0] Out of memory: Killed process 721 (anon-rss:7689932kB)\r\n", suffix="1")
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn(
            f"<3>paper-liveness-probe: PAPER-HEALTH-ALERT kind=oom_kill vm={VM} detail=count=1_retained_history",
            out,
        )

    def test_guest_text_cannot_spoof_boot_banner(self):
        # "Linux version " or unanchored "Running Firecracker v" inside guest text must not hide an OOM kill.
        self.write_console(
            self.boot_banner("2026-12-22T02:46:06.495528391") + "\n"
            "[ 500.0] Out of memory: Killed process 721 (autoputer)\r\n"
            "Linux version 6.18.57 (spoofed guest output)\n"
            "story headline: Running Firecracker v1.17.0 in production\n"
        )
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn(
            f"<3>paper-liveness-probe: PAPER-HEALTH-ALERT kind=oom_kill vm={VM} detail=count=1_current_boot",
            out,
        )

    def test_unreadable_console_still_runs_publish_and_health_checks(self):
        # Nit 3: a console.log probe error sets rc=1 but must not skip publish/health checks.
        d = os.path.join(self.dir.name, "vmstate", VM, "console.log")
        os.makedirs(d, exist_ok=True)  # directory at console.log triggers IsADirectoryError (OSError)
        base = self.start_server({
            "/front": (200, {"stories": [{"updated_at": self.iso_ago(120)}]}),
            "/health": (503, {"status": "store_stalled"}),
        })
        self.set_ownership_url(base)
        rc, out = self.run_probe(PAPER_FRONT_URL=base + "/front")
        self.assertEqual(rc, 1, out)
        self.assertIn("probe-error cannot read console.log", out)
        self.assertIn(f"<3>paper-liveness-probe: PAPER-HEALTH-ALERT kind=publish_stale vm={VM}", out)
        self.assertIn(f"<3>paper-liveness-probe: PAPER-HEALTH-ALERT kind=health_unhealthy vm={VM} detail=503_store_stalled", out)

    def test_missing_console_skips_oom_cleanly(self):
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertNotIn("kind=oom_kill vm=" + VM + " detail", out)
        self.assertIn("oom_kill", out)

    def test_publish_fresh_emits_ok(self):
        base = self.start_server({"/front": (200, {"stories": [{"updated_at": self.iso_ago(5)}]})})
        rc, out = self.run_probe(PAPER_FRONT_URL=base + "/front")
        self.assertEqual(rc, 0, out)
        self.assertIn(f"paper-liveness-probe: PAPER-HEALTH-OK kind=publish_stale vm={VM}", out)
        self.assertNotIn("PAPER-HEALTH-ALERT kind=publish_stale", out)

    def test_publish_stale_alerts_with_age(self):
        base = self.start_server({"/front": (200, {"stories": [{"updated_at": self.iso_ago(120)}]})})
        rc, out = self.run_probe(PAPER_FRONT_URL=base + "/front")
        self.assertEqual(rc, 0, out)
        self.assertIn(f"<3>paper-liveness-probe: PAPER-HEALTH-ALERT kind=publish_stale vm={VM} detail=age_min=", out)

    def test_publish_ranked_lead_older_than_backfilled_story_emits_ok(self):
        base = self.start_server({"/front": (200, {"stories": [
            {"updated_at": self.iso_ago(150)},
            {"updated_at": self.iso_ago(120)},
            {"updated_at": self.iso_ago(8)},
        ]})})
        rc, out = self.run_probe(PAPER_FRONT_URL=base + "/front")
        self.assertEqual(rc, 0, out)
        self.assertIn(f"paper-liveness-probe: PAPER-HEALTH-OK kind=publish_stale vm={VM}", out)
        self.assertNotIn("PAPER-HEALTH-ALERT kind=publish_stale", out)

    def test_publish_uses_published_at_fallback(self):
        base = self.start_server({"/front": (200, {"stories": [{"published_at": self.iso_ago(3)}]})})
        rc, out = self.run_probe(PAPER_FRONT_URL=base + "/front")
        self.assertEqual(rc, 0, out)
        self.assertIn(f"paper-liveness-probe: PAPER-HEALTH-OK kind=publish_stale vm={VM}", out)

    def test_publish_endpoint_error_or_empty_alerts(self):
        for status, body in ((500, {"error": "boom"}), (200, {"stories": []}), (200, {"stories": [{}]})):
            with self.subTest(status=status, body=body):
                base = self.start_server({"/front": (status, body)})
                rc, out = self.run_probe(PAPER_FRONT_URL=base + "/front")
                self.assertEqual(rc, 0, out)
                self.assertIn(f"<3>paper-liveness-probe: PAPER-HEALTH-ALERT kind=publish_stale vm={VM} detail=", out)

    def test_publish_skipped_when_url_empty(self):
        rc, out = self.run_probe(PAPER_FRONT_URL="")
        self.assertEqual(rc, 0, out)
        self.assertNotIn("kind=publish_stale", out)

    def test_publish_skipped_when_host_uptime_under_threshold(self):
        # 60 min uptime: past the 30 min inference window, under the 90 min publish window.
        self.write("uptime", "3600.00 1.0\n")
        self.write("journal", f"2026-10-15T13:00:03 gateway: inference succeeded for autoputer {VM} (p)\n")
        base = self.start_server({"/front": (200, {"stories": [{"updated_at": self.iso_ago(500)}]})})
        rc, out = self.run_probe(PAPER_FRONT_URL=base + "/front")
        self.assertEqual(rc, 0, out)
        self.assertNotIn("kind=publish_stale", out)

    def test_health_ready_and_disk_ok(self):
        base = self.start_server({"/health": (200, {
            "status": "ready",
            "persistent_disk": {"used_percent": 50.0},
        })})
        self.set_ownership_url(base)
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn(f"paper-liveness-probe: PAPER-HEALTH-OK kind=health_unhealthy vm={VM}", out)
        self.assertIn(f"paper-liveness-probe: PAPER-HEALTH-OK kind=disk_critical vm={VM}", out)

    def test_health_store_stalled_503_alerts(self):
        base = self.start_server({"/health": (503, {"status": "store_stalled"})})
        self.set_ownership_url(base)
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn(f"<3>paper-liveness-probe: PAPER-HEALTH-ALERT kind=health_unhealthy vm={VM} detail=503_store_stalled", out)

    def test_health_bad_status_200_alerts(self):
        base = self.start_server({"/health": (200, {"status": "degraded", "persistent_disk": {"used_percent": 40}})},
        )
        self.set_ownership_url(base)
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn(f"<3>paper-liveness-probe: PAPER-HEALTH-ALERT kind=health_unhealthy vm={VM} detail=200_degraded", out)

    def test_health_timeout_alerts_and_exits_zero(self):
        base = self.start_server({"/health": (200, {"status": "ready"}, 1.0)})
        self.set_ownership_url(base)
        rc, out = self.run_probe(PAPER_HTTP_TIMEOUT_SECONDS="0.2")
        self.assertEqual(rc, 0, out)
        self.assertIn(f"<3>paper-liveness-probe: PAPER-HEALTH-ALERT kind=health_unhealthy vm={VM} detail=timeout", out)

    def test_health_override_url(self):
        base = self.start_server({"/health": (200, {"status": "ready", "persistent_disk": {"used_percent": 10}})})
        rc, out = self.run_probe(PAPER_HEALTH_URL=base)
        self.assertEqual(rc, 0, out)
        self.assertIn(f"paper-liveness-probe: PAPER-HEALTH-OK kind=health_unhealthy vm={VM}", out)

    def test_health_missing_url_skips_cleanly(self):
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertNotIn("kind=health_unhealthy", out)
        self.assertNotIn("kind=disk_critical", out)

    def test_disk_critical_at_90_percent_alerts_and_below_is_ok(self):
        base = self.start_server({"/health": (200, {"status": "ready", "persistent_disk": {"used_percent": 90.0}})})
        self.set_ownership_url(base)
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn(f"<3>paper-liveness-probe: PAPER-HEALTH-ALERT kind=disk_critical vm={VM} detail=used_pct=90", out)
        base2 = self.start_server({"/health": (200, {"status": "ready", "persistent_disk": {"used_percent": 89.9}})})
        self.set_ownership_url(base2)
        rc, out = self.run_probe()
        self.assertEqual(rc, 0, out)
        self.assertIn(f"paper-liveness-probe: PAPER-HEALTH-OK kind=disk_critical vm={VM}", out)
        self.assertNotIn("PAPER-HEALTH-ALERT kind=disk_critical", out)

    def test_all_checks_report_ok_recovery_lines_together(self):
        self.write_console(self.boot_banner() + "\nclean\n")
        self.write("journal", f"2026-10-15T13:00:03 gateway: inference succeeded for autoputer {VM} (p)\n")
        base = self.start_server({
            "/front": (200, {"stories": [{"updated_at": self.iso_ago(2)}]}),
            "/health": (200, {"status": "ready", "persistent_disk": {"used_percent": 42}}),
        })
        self.set_ownership_url(base)
        rc, out = self.run_probe(PAPER_FRONT_URL=base + "/front")
        self.assertEqual(rc, 0, out)
        for kind in ("oom_kill", "publish_stale", "health_unhealthy", "disk_critical", "inference_quiet"):
            self.assertIn(f"paper-liveness-probe: PAPER-HEALTH-OK kind={kind} vm={VM}", out)
        self.assertNotIn("PAPER-HEALTH-ALERT", out)


if __name__ == "__main__":
    unittest.main()
