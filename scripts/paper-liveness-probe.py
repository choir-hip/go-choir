#!/usr/bin/env python3
"""Paper health probe for Node B.

Run every 5 minutes by go-choir-paper-liveness-probe.timer. It alerts in the
journal when the paper computer made no inference call for PAPER_QUIET_MINUTES
(default 30), judged from the gateway journal line

    gateway: inference succeeded for autoputer vm-<id> (provider=...)

and runs four more read-only Paper Health checks on the same sweep:

  oom_kill        count "Out of memory: Killed process" in the paper VM's
                  console.log (and rotated console.log.1..4) after the last
                  Firecracker boot banner;
  publish_stale   age of the newest public front-page story;
  health_unhealthy  the paper VM's /health HTTP status and ready state;
  disk_critical   persistent_disk.used_percent at or over the critical line.

Each check emits an anchored structured line (only fixed character sets in
every field) so scripts/node-b-host-alerts can open and close incidents
without trusting free text:

    <3>paper-liveness-probe: PAPER-HEALTH-ALERT kind=<kind> vm=<vm> detail=<detail>
    paper-liveness-probe: PAPER-HEALTH-OK kind=<kind> vm=<vm>

The old human liveness lines are kept as well:
  paper-liveness-probe: ok ...               healthy
  <3>paper-liveness-probe: ALERT ...         no paper inference call in the window
  paper-liveness-probe: skipped ...          host booted less than the window ago
  <3>paper-liveness-probe: probe-error ...   exit 1: lookup or journal read failed

The paper is "healthy" only when its /health is ok AND its source schedules are
not overdue AND it made an inference call in the last 30 minutes. This probe
covers the third term. A healthy-but-idle paper (all schedules active, none
polled, nothing queued) passed the old health and disk check for 1h45m on
2026-10-15 (docs/archive/problems/paper-silent-since-10-56-after-host-reboot-2026-10-15.md).

The paper's VM id is looked up, not hardcoded: internal/computertiers/
computer-tiers.json lists the platform (critical_protected) computer ids, and
vmctl's ownerships.json maps a computer id to its vm_id. PAPER_VM_ID overrides.

An ALERT exits 0 (the timer keeps running and the unit is not "failed");
a probe-error exits 1 so `systemctl --failed` and verify-host-hardening show
that the probe itself is blind. The probe reads only; it restarts nothing and
sends no host-internal credential to any guest.

Environment (tests and dry runs): PAPER_TIERS_FILE, OWNERSHIPS_FILE,
PAPER_VM_ID, PAPER_QUIET_MINUTES, GATEWAY_UNIT, PROC_UPTIME,
VM_STATE_DIR, VMCTL_RECORDS_DIR, PAPER_FRONT_URL, PAPER_PUBLISH_STALE_MINUTES,
PAPER_HEALTH_URL, PAPER_DISK_CRITICAL_PCT, PAPER_HTTP_TIMEOUT_SECONDS.
"""
import datetime
import json
import os
import re
import socket
import subprocess
import sys
import time
import urllib.error
import urllib.request

NAME = "paper-liveness-probe"
DEFAULT_FRONT_URL = "http://127.0.0.1:8082/api/platform/publications/front?limit=100"
CONSOLE_ROTATIONS = 4
# Host-written Firecracker boot banner. Guests boot with loglevel=4, so
# "Linux version " does not appear in Node B console logs; Firecracker writes
# this line on every VM start (internal/vmmanager/manager.go).
BOOT_BOUNDARY_RE = re.compile(
    r"^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})? "
    r"\[vm-[A-Za-z0-9_-]+:main\] Running Firecracker v\d+"
)


def say(msg, level=None):
    prefix = f"<{level}>" if level is not None else ""
    print(f"{prefix}{NAME}: {msg}", flush=True)


def probe_error(msg):
    say(f"probe-error {msg}", level=3)
    return 1


def token(value, limit=80):
    """A detail field safe for the anchored host-alert regex (no spaces/quotes)."""
    cleaned = re.sub(r"[^A-Za-z0-9_.=-]+", "_", str(value)).strip("_")
    return cleaned[:limit] or "none"


def resolve_platform_rows(tiers_file, ownerships_file):
    """(vm_id, ownership row) for the platform computers (critical_protected)."""
    with open(tiers_file) as f:
        tiers = json.load(f)
    computers = {c["computer_id"] for c in tiers.get("platform_computers", []) if c.get("computer_id")}
    if not computers:
        raise ValueError(f"{tiers_file} lists no platform_computers")
    with open(ownerships_file) as f:
        owned = json.load(f).get("ownerships", {})
    rows = list(owned.values()) if isinstance(owned, dict) else list(owned)
    matched = [(r.get("vm_id"), r) for r in rows
               if isinstance(r, dict) and r.get("computer_id") in computers and r.get("vm_id")]
    if not matched:
        raise ValueError(f"no ownership in {ownerships_file} for platform computers {sorted(computers)}")
    return sorted(matched, key=lambda pair: pair[0])


def resolve_vm_ids(tiers_file, ownerships_file):
    """vm ids of the platform computers (the critical_protected class)."""
    return [vm for vm, _ in resolve_platform_rows(tiers_file, ownerships_file)]


def ownership_rows_by_vm(ownerships_file):
    """Best-effort vm_id -> ownership row map (for the health URL lookup)."""
    try:
        with open(ownerships_file) as f:
            owned = json.load(f).get("ownerships", {})
    except (OSError, ValueError):
        return {}
    rows = list(owned.values()) if isinstance(owned, dict) else list(owned)
    return {r.get("vm_id"): r for r in rows if isinstance(r, dict) and r.get("vm_id")}


def host_uptime_minutes():
    path = os.environ.get("PROC_UPTIME", "/proc/uptime")
    with open(path) as f:
        return float(f.read().split()[0]) / 60.0


def gateway_inference_lines(unit, vm_id, minutes):
    pattern = f"inference succeeded for autoputer {vm_id}"
    proc = subprocess.run(
        ["journalctl", "-u", unit, "--since", f"-{minutes}min", "--no-pager", "-o", "short-iso", "--grep", pattern],
        capture_output=True, text=True, check=False)
    # journalctl --grep exits 1 with no match; any other failure is a blind probe.
    if proc.returncode not in (0, 1):
        raise RuntimeError(f"journalctl exited {proc.returncode}: {proc.stderr.strip()[:200]}")
    return [line for line in proc.stdout.splitlines() if pattern in line]


def last_call_any_time(unit, vm_id):
    pattern = f"inference succeeded for autoputer {vm_id}"
    proc = subprocess.run(
        ["journalctl", "-u", unit, "--since", "-24h", "--no-pager", "-o", "short-iso", "--grep", pattern, "-n", "1", "-r"],
        capture_output=True, text=True, check=False)
    lines = [line for line in proc.stdout.splitlines() if pattern in line]
    return lines[0].split(" ")[0] if lines else "none in the last 24h"


def vm_state_dir():
    return os.environ.get("VM_STATE_DIR") or os.environ.get("VMCTL_RECORDS_DIR") or "/var/lib/go-choir/vm-state"


def console_log_path(vm_id):
    return os.path.join(vm_state_dir(), vm_id, "console.log")


def oom_kill_count(path):
    """(count, scope) of kernel OOM-kill lines since the last Firecracker boot.

    Walks console.log and rotated siblings console.log.1..4 (newest to oldest)
    until the host-written Running Firecracker banner is found. Returns
    (count, "current_boot") when the banner is found, (count, "retained_history")
    when all retained console logs predate or rotate past the banner, or
    (None, "missing") when console.log does not exist. An unreadable existing
    file raises OSError (a blind check is a probe error).
    """
    total = 0
    for idx in range(CONSOLE_ROTATIONS + 1):
        candidate = path if idx == 0 else f"{path}.{idx}"
        try:
            with open(candidate, errors="replace") as f:
                text = f.read()
        except FileNotFoundError:
            if idx == 0:
                return None, "missing"
            break
        lines = text.splitlines()
        boundary = None
        for i, line in enumerate(lines):
            if BOOT_BOUNDARY_RE.match(line):
                boundary = i
        if boundary is not None:
            total += sum(line.count("Out of memory: Killed process") for line in lines[boundary + 1:])
            return total, "current_boot"
        total += sum(line.count("Out of memory: Killed process") for line in lines)
    return total, "retained_history"


def parse_iso_epoch(value):
    if not isinstance(value, str):
        return None
    s = value.strip()
    if not s:
        return None
    try:
        if s.endswith("Z"):
            s = s[:-1] + "+00:00"
        # Python's fromisoformat accepts at most microseconds; trim longer fractions.
        m = re.match(r"^(.*?\.)(\d+)(.*)$", s)
        if m:
            s = m.group(1) + m.group(2)[:6] + m.group(3)
        dt = datetime.datetime.fromisoformat(s)
        if dt.tzinfo is None:
            dt = dt.replace(tzinfo=datetime.timezone.utc)
        return dt.timestamp()
    except ValueError:
        return None


def fetch_url(url, timeout, headers=None):
    """GET url; returns (http_status_or_None, body_text_or_error_token)."""
    req = urllib.request.Request(url, headers=headers or {})
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return resp.status, resp.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as err:
        try:
            body = err.read().decode("utf-8", "replace")
        except Exception:
            body = ""
        return err.code, body
    except (TimeoutError, socket.timeout):
        return None, "timeout"
    except urllib.error.URLError as err:
        reason = err.reason
        if isinstance(reason, (TimeoutError, socket.timeout)) or "timed out" in str(reason).lower():
            return None, "timeout"
        return None, "unreachable"
    except Exception:
        return None, "unreachable"


def health_url_for(row):
    if not isinstance(row, dict):
        return ""
    for key in ("computer_url", "url", "address", "guest_ip", "ip"):
        value = row.get(key)
        if not isinstance(value, str):
            continue
        value = value.strip().rstrip("/")
        if not value:
            continue
        if value.startswith("http://") or value.startswith("https://"):
            return value
        if ":" in value:
            return "http://" + value
        return f"http://{value}:8085"
    return ""


def check_oom(vm):
    try:
        count, scope = oom_kill_count(console_log_path(vm))
    except OSError as exc:
        return probe_error(f"cannot read console.log for {vm}: {exc}")
    if count is None:
        say(f"skipped oom_kill vm={vm} (no console.log)")
    elif count > 0:
        say(f"PAPER-HEALTH-ALERT kind=oom_kill vm={vm} detail={token(f'count={count}_{scope}')}", level=3)
    else:
        say(f"PAPER-HEALTH-OK kind=oom_kill vm={vm}")
    return 0


def check_publish(vm, front_url, stale_minutes, timeout, now):
    if not front_url:
        say(f"skipped publish_stale vm={vm} (PAPER_FRONT_URL empty)")
        return
    status, body = fetch_url(front_url, timeout)
    detail = None
    if status is None:
        detail = body
    elif status != 200:
        detail = f"http_{status}"
    else:
        try:
            data = json.loads(body)
        except ValueError:
            data = None
        stories = data.get("stories") if isinstance(data, dict) else None
        if not isinstance(stories, list) or not stories:
            detail = "empty"
        elif not any(isinstance(s, dict) for s in stories):
            detail = "invalid_story"
        else:
            epochs = [
                ep for s in stories if isinstance(s, dict)
                for ep in (parse_iso_epoch(s.get("updated_at") or s.get("published_at")),)
                if ep is not None
            ]
            if not epochs:
                detail = "no_timestamp"
            else:
                age_minutes = (now - max(epochs)) / 60.0
                if age_minutes > stale_minutes:
                    detail = f"age_min={int(age_minutes)}"
    if detail is not None:
        say(f"PAPER-HEALTH-ALERT kind=publish_stale vm={vm} detail={token(detail)}", level=3)
    else:
        say(f"PAPER-HEALTH-OK kind=publish_stale vm={vm}")


def check_health(vm, url, timeout, critical_pct):
    if not url:
        say(f"skipped health_unhealthy vm={vm} (no health URL or IP)")
        return
    status, body = fetch_url(url.rstrip("/") + "/health", timeout)
    parsed = None
    detail = None
    if status is None:
        detail = body
    else:
        try:
            parsed = json.loads(body)
        except ValueError:
            parsed = None
        if status != 200:
            state = parsed.get("status") if isinstance(parsed, dict) else None
            detail = f"{status}_{token(state)}" if state else f"http_{status}"
        elif not isinstance(parsed, dict):
            detail = "invalid_json"
        else:
            state = parsed.get("status")
            if state != "ready":
                detail = f"{status}_{token(state)}" if state else "status_missing"
    if detail is not None:
        say(f"PAPER-HEALTH-ALERT kind=health_unhealthy vm={vm} detail={token(detail)}", level=3)
    else:
        say(f"PAPER-HEALTH-OK kind=health_unhealthy vm={vm}")

    disk = parsed.get("persistent_disk") if isinstance(parsed, dict) else None
    used = disk.get("used_percent") if isinstance(disk, dict) else None
    if not isinstance(used, (int, float)) or isinstance(used, bool):
        say(f"skipped disk_critical vm={vm} (no persistent_disk.used_percent)")
        return
    shown = f"{float(used):.1f}".rstrip("0").rstrip(".")
    if float(used) >= critical_pct:
        say(f"PAPER-HEALTH-ALERT kind=disk_critical vm={vm} detail={token(f'used_pct={shown}')}", level=3)
    else:
        say(f"PAPER-HEALTH-OK kind=disk_critical vm={vm}")


def main():
    minutes = int(os.environ.get("PAPER_QUIET_MINUTES", "30"))
    unit = os.environ.get("GATEWAY_UNIT", "go-choir-gateway")
    ownerships_file = os.environ.get("OWNERSHIPS_FILE", os.path.join(
        os.environ.get("VMCTL_RECORDS_DIR") or "/var/lib/go-choir/vm-state", "ownerships.json"))
    try:
        vm_override = os.environ.get("PAPER_VM_ID", "").strip()
        if vm_override:
            vms = [vm_override]
            rows = ownership_rows_by_vm(ownerships_file)
        else:
            pairs = resolve_platform_rows(
                os.environ.get("PAPER_TIERS_FILE", "/etc/go-choir/computer-tiers.json"),
                ownerships_file)
            vms = [vm for vm, _ in pairs]
            rows = {vm: row for vm, row in pairs}
    except (OSError, ValueError, KeyError, AttributeError) as exc:
        return probe_error(f"cannot resolve the paper vm: {exc}")
    try:
        up = host_uptime_minutes()
    except (OSError, ValueError) as exc:
        return probe_error(f"cannot read host uptime: {exc}")
    if up < minutes:
        say(f"skipped: host up {up:.0f} min, less than the {minutes} min window")
        return 0
    try:
        counts = {vm: len(gateway_inference_lines(unit, vm, minutes)) for vm in vms}
    except (OSError, RuntimeError) as exc:
        return probe_error(f"cannot read the {unit} journal: {exc}")

    if any(counts.values()):
        say("ok " + " ".join(f"vm={vm} inference_calls_{minutes}m={n}" for vm, n in counts.items()))
    for vm in vms:
        if counts[vm] > 0:
            say(f"PAPER-HEALTH-OK kind=inference_quiet vm={vm}")
        else:
            say(f"ALERT paper made no inference call for {minutes} min (vm={vm}, last call "
                f"{last_call_any_time(unit, vm)}); check /api/autopaper/sources/schedules for overdue "
                f"schedules and restart them with POST (owner act)", level=3)
            say(f"PAPER-HEALTH-ALERT kind=inference_quiet vm={vm} detail=minutes={minutes}", level=3)

    try:
        timeout = float(os.environ.get("PAPER_HTTP_TIMEOUT_SECONDS", "5"))
    except ValueError:
        timeout = 5.0
    now = time.time()
    try:
        stale_minutes = int(os.environ.get("PAPER_PUBLISH_STALE_MINUTES", "90"))
    except ValueError:
        stale_minutes = 90
    try:
        critical_pct = float(os.environ.get("PAPER_DISK_CRITICAL_PCT", "90"))
    except ValueError:
        critical_pct = 90.0
    front_url = os.environ.get("PAPER_FRONT_URL", DEFAULT_FRONT_URL)
    health_override = os.environ.get("PAPER_HEALTH_URL", "").strip()

    exit_rc = 0
    for vm in vms:
        rc = check_oom(vm)
        if rc:
            exit_rc = 1
        if up < stale_minutes:
            say(f"skipped publish_stale vm={vm} (host up {up:.0f} min < {stale_minutes} min)")
        else:
            check_publish(vm, front_url, stale_minutes, timeout, now)
        url = health_override or health_url_for(rows.get(vm, {}))
        check_health(vm, url, timeout, critical_pct)
    return exit_rc


if __name__ == "__main__":
    sys.exit(main())
