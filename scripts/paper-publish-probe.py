#!/usr/bin/env python3
"""Paper publication probe for Node B.

Run every 5 minutes by go-choir-paper-publish-probe.timer. It alerts when the
newest publication on the front page is older than PAPER_PUBLISH_QUIET_MINUTES
(default 45). The liveness probe (paper-liveness-probe.py) measures activity,
not outcome: on 2026-12-06 the paper made 520 model calls an hour for twenty
hours while every publish was refused, and nothing noticed
(docs/problems/the-paper-published-nothing-for-twenty-hours-on-a-site-2026-12-07.md;
design: docs/design/the-paper-on-a-site-2026-12-07.md section 3.2). This probe
reads the outcome.

The default of 45 minutes is the design's: a default chosen to meet "within
the hour" (the paper published dozens of stories an hour before the incident),
not a measurement. The right value should be re-read from a week of
publications.

The read is the public front route on the local proxy,
http://127.0.0.1:8082/api/platform/publications/front. 8082 is the proxy
Caddy forwards /api/* to (nix/choir-home.nix). The route needs no secret and
no session, and corpusd answers it from Store B alone (internal/proxy
HandlePlatformFrontStories), so it is what a reader sees, without the paper
computer being up.

What the field means (read from the code, 2026-12-07): a story's updated_at on
this route is the latest version's published_at, the instant that version was
published (internal/platform/publication_front.go, frontStory:
`time.Parse(RFC3339Nano, versionMeta.PublishedAt)`; the version's PublishedAt
is set once, when the version is published, internal/platform/service.go:584).
It is NOT the publication row's og_objects.updated_at, which orders and pages
the list (publication_front.go frontPublicationWindowSQL) and which any write
to the publication object can move; the row's value is used only if the
version's published_at does not parse. TestFrontUpdatedAtIsThePublishTimeNot
TheRowsWriteTime pins this. The newest publication is the maximum updated_at
over the stories returned (limit=100, the route's largest page, not the
design's limit=1: the list is paged by the row's time, so a few rows bumped by
other writes could push the newest publication off a page of one).

How the owner is told. Only a unit that ends FAILED reaches the owner with no
session open: scripts/node-b-host-alerts (go-choir-host-alerts, nix/
choir-home.nix) mails a failed unit. Since 2026-12-07 that sweep holds ONE
incident per unit: it opens at the unit's first failure, stays open while the
unit keeps failing on every timer tick (no new mail; a reminder per 24 h) and
closes, with one "recovered" mail, only when a run succeeds. So this probe
keeps no state: it exits non-zero on every tick while the condition holds and
0 when it does not.

Output (all to the journal; every line carries age_minutes and newest):
  paper-publish-probe: ok ...               a publication inside the window
  <3>paper-publish-probe: ALERT ...         nothing published for the window
  paper-publish-probe: skipped ...          host booted less than the window ago
  <3>paper-publish-probe: probe-error ...   exit 1: the reading failed

Exit codes: 0 ok or skipped; 2 an ALERT (quiet publication; the unit fails);
1 a probe-error (blind; the unit fails too, with the other status). The timer
keeps firing after a failed oneshot. An unreadable route, a non-200, malformed
JSON, no stories, a story without a parseable updated_at, or a timestamp in
the future beyond a 5 minute skew is a probe-error, never ok and never quiet:
an error is not a value. (The design says an unreachable route keeps the
previous result; this probe fails instead, as the brief asks: it is blind
then, and one incident, one mail, says so.) The probe only reads.

The alert also says which kind of silence it is, from the gateway journal line
the liveness probe reads over the same window (its lookup of the paper's vm id
is copied here, because both scripts run under `python3 -I` and import nothing
of each other): "the paper made N model calls in the last M min" (working and
not publishing: read its console for refused publishes) or "and made no model
call" (stopped: look at its schedules). If that reading fails the alert still
stands and says the activity reading failed.

Environment (tests and dry runs): PAPER_PUBLISH_URL, PAPER_PUBLISH_NOW (clock,
RFC3339), PAPER_PUBLISH_QUIET_MINUTES, PAPER_ACTIVITY_MINUTES (default: the
quiet window), PAPER_TIERS_FILE, OWNERSHIPS_FILE,
VMCTL_RECORDS_DIR, PAPER_VM_ID, GATEWAY_UNIT, PROC_UPTIME.
"""
import datetime
import json
import os
import re
import subprocess
import sys
import urllib.request

NAME = "paper-publish-probe"
DEFAULT_URL = "http://127.0.0.1:8082/api/platform/publications/front?limit=100"
FUTURE_SKEW_MINUTES = 5.0
TS = re.compile(r"^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d+))?(Z|[+-]\d\d:\d\d)$")


def say(msg, level=None):
    prefix = f"<{level}>" if level is not None else ""
    print(f"{prefix}{NAME}: {msg}", flush=True)


def probe_error(msg):
    say(f"probe-error {msg}", level=3)
    return 1


def parse_rfc3339(text):
    """RFC3339 with up to nanosecond digits (Go's format) to an aware datetime."""
    m = TS.match(text) if isinstance(text, str) else None
    if not m:
        raise ValueError(f"not an RFC3339 timestamp: {text!r}")
    base, frac, zone = m.groups()
    micro = (frac or "")[:6].ljust(6, "0")
    zone = "+00:00" if zone == "Z" else zone
    return datetime.datetime.fromisoformat(f"{base}.{micro}{zone}")


def read_front(url):
    req = urllib.request.Request(url, headers={"Accept": "application/json"})
    with urllib.request.urlopen(req, timeout=20) as resp:
        if resp.status != 200:
            raise RuntimeError(f"front route answered {resp.status}")
        return json.loads(resp.read().decode("utf-8"))


def newest_publication(page):
    """(raw text, datetime) of the newest updated_at over the stories."""
    if not isinstance(page, dict) or not isinstance(page.get("stories"), list):
        raise ValueError("front answer has no stories list")
    if not page["stories"]:
        raise ValueError("front answer lists no stories")
    best = None
    for story in page["stories"]:
        raw = story.get("updated_at") if isinstance(story, dict) else None
        when = parse_rfc3339(raw)
        if best is None or when > best[1]:
            best = (raw, when)
    return best


def host_uptime_minutes():
    path = os.environ.get("PROC_UPTIME", "/proc/uptime")
    with open(path) as f:
        return float(f.read().split()[0]) / 60.0


# Copied from paper-liveness-probe.py (see the docstring).
def resolve_vm_ids(tiers_file, ownerships_file):
    with open(tiers_file) as f:
        tiers = json.load(f)
    computers = {c["computer_id"] for c in tiers.get("platform_computers", []) if c.get("computer_id")}
    if not computers:
        raise ValueError(f"{tiers_file} lists no platform_computers")
    with open(ownerships_file) as f:
        owned = json.load(f).get("ownerships", {})
    rows = owned.values() if isinstance(owned, dict) else owned
    vms = sorted({r["vm_id"] for r in rows if r.get("computer_id") in computers and r.get("vm_id")})
    if not vms:
        raise ValueError(f"no ownership in {ownerships_file} for platform computers {sorted(computers)}")
    return vms


def gateway_inference_count(unit, vm_id, minutes):
    pattern = f"inference succeeded for autoputer {vm_id}"
    proc = subprocess.run(
        ["journalctl", "-u", unit, "--since", f"-{minutes}min", "--no-pager", "-o", "short-iso", "--grep", pattern],
        capture_output=True, text=True, check=False)
    if proc.returncode not in (0, 1):
        raise RuntimeError(f"journalctl exited {proc.returncode}: {proc.stderr.strip()[:200]}")
    return len([line for line in proc.stdout.splitlines() if pattern in line])


def activity_text(minutes):
    unit = os.environ.get("GATEWAY_UNIT", "go-choir-gateway")
    try:
        override = os.environ.get("PAPER_VM_ID", "").strip()
        vms = [override] if override else resolve_vm_ids(
            os.environ.get("PAPER_TIERS_FILE", "/etc/go-choir/computer-tiers.json"),
            os.environ.get("OWNERSHIPS_FILE", os.path.join(os.environ.get("VMCTL_RECORDS_DIR") or "/var/lib/go-choir/vm-state", "ownerships.json")))
        n = sum(gateway_inference_count(unit, vm, minutes) for vm in vms)
    except (OSError, ValueError, KeyError, RuntimeError) as exc:
        return f"activity reading failed ({exc})"
    if n:
        return f"the paper made {n} model calls in the last {minutes} min: working and not publishing, read its console for refused publishes"
    return f"and made no model call in the last {minutes} min: stopped, look at its schedules"


def main():
    try:
        quiet = int(os.environ.get("PAPER_PUBLISH_QUIET_MINUTES", "45"))
        act_minutes = int(os.environ.get("PAPER_ACTIVITY_MINUTES", str(quiet)))
        now_text = os.environ.get("PAPER_PUBLISH_NOW", "")
        now = parse_rfc3339(now_text) if now_text else datetime.datetime.now(datetime.timezone.utc)
    except ValueError as exc:
        return probe_error(f"bad setting: {exc}")
    try:
        up = host_uptime_minutes()
    except (OSError, ValueError, IndexError) as exc:
        return probe_error(f"cannot read host uptime: {exc}")
    if up < quiet:
        say(f"skipped: host up {up:.0f} min, less than the {quiet} min window")
        return 0
    url = os.environ.get("PAPER_PUBLISH_URL", DEFAULT_URL)
    try:
        raw, when = newest_publication(read_front(url))
    except Exception as exc:  # any failure to read is a blind probe, never "quiet"
        return probe_error(f"cannot read the front route: {exc}")
    age = (now - when).total_seconds() / 60.0
    if age < -FUTURE_SKEW_MINUTES:
        return probe_error(f"newest publication {raw} is {-age:.0f} min in the future (age_minutes={age:.0f} newest={raw})")
    detail = f"age_minutes={age:.0f} newest={raw} window={quiet}"
    if age <= quiet:
        say(f"ok {detail}")
        return 0
    say(f"ALERT the paper published nothing for {age:.0f} min ({detail}); {activity_text(act_minutes)}", level=3)
    return 2


if __name__ == "__main__":
    sys.exit(main())
