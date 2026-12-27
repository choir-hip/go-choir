#!/usr/bin/env python3
"""Offline, aggregate-only audit for the Paper's asked-capture order question.

Reads saved console log text supplied by the caller (files or stdin), never the
network, and prints one JSON document of counts. It emits no event ids, capture
ids, query text, titles, URLs, file paths, or private data.

The primary ("strict") cohort follows the lead audit method:

  * a search-done line's event is linked to a corroboration pick whose attempt
    key is sha256(purpose NUL "event:" + event NUL)[:16] for purpose
    "corroborate" or "lead" (lead wins if both link);
  * enough fetched pages means new_origins >= 2 for a lead search, or >= 1 for
    a corroborate search;
  * an event in the final --censor-seconds of the window is censored;
  * success is any later open/feed/attach_quiet or corroboration line for that
    event from t - net_ms/1000 through the window end (inclusive).

The original cohort is unchanged by the breakdown: `followup_events` includes
attach_quiet, and attach_quiet is reported separately beside open/feed and
corroboration. Fixed-horizon (default 600 s) metrics are reported separately
and never replace the strict follow-through-window-end result.

Usage:
  audit-paper-asked-capture-order.py --start 2026-12-26T20:23:00Z \
      --end 2026-12-27T00:53:00Z [--input LOG]... [--censor-seconds 600]
      [--fixed-horizon-seconds 600]
  audit-paper-asked-capture-order.py --selftest
"""
import argparse
import bisect
import collections
import datetime as dt
import hashlib
import json
import re
import sys

LINE_RE = re.compile(r"(\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2}) (.*)")
PICK_RE = re.compile(
    r"capture router: corroboration pick (\S+) results=(\d+) answered=(\d+) "
    r"same=(\d+) copies=(\d+) best=([0-9.]+)"
)
ACT_RE = re.compile(r"capture router: event=(\S+) action=(\S+) origins=(\d+)")
CORR_RE = re.compile(r"event layer: (\S+) corroborated by (\d+) origins")
BEGIN_RE = re.compile(r"event layer: flush begin queued=(\d+)")

FOLLOWUP_ACTIONS = ("open", "feed", "attach_quiet")
KIND_ORDER = ("open", "feed", "attach_quiet", "corroboration")


def parse_time(text):
    return dt.datetime.strptime(text, "%Y/%m/%d %H:%M:%S").replace(tzinfo=dt.timezone.utc).timestamp()


def parse_iso(text):
    return dt.datetime.fromisoformat(text.replace("Z", "+00:00")).timestamp()


def iso(ts):
    return dt.datetime.fromtimestamp(ts, dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def attempt_hash(purpose, event):
    h = hashlib.sha256()
    for part in (purpose, "event:" + event):
        h.update(part.encode() + b"\0")
    return h.hexdigest()[:16]


def parse_events(text):
    events = []
    for line in text.replace("\x00", "").splitlines():
        m = LINE_RE.search(line)
        if not m:
            continue
        try:
            t = parse_time(m.group(1))
        except ValueError:
            continue
        s = m.group(2)
        if s.startswith("capture router: search done event=") and "net_ms" in s:
            kv = dict(re.findall(r"(\w+)=(\S+)", s))
            try:
                events.append((t, "done", {
                    "event": kv["event"],
                    "net_ms": int(kv.get("net_ms", "0")),
                    "captures": int(kv.get("captures", "0")),
                    "new_origins": int(kv.get("new_origins", "0")),
                }))
            except (KeyError, ValueError):
                continue
        elif s.startswith("capture router: corroboration pick "):
            m2 = PICK_RE.match(s)
            if m2:
                events.append((t, "pick", {
                    "attempt": m2.group(1),
                    "results": int(m2.group(2)),
                    "same": int(m2.group(4)),
                }))
        elif s.startswith("capture router: event="):
            m2 = ACT_RE.match(s)
            if m2:
                events.append((t, "act", {
                    "event": m2.group(1),
                    "action": m2.group(2),
                    "origins": int(m2.group(3)),
                }))
        elif s.startswith("event layer: flush begin"):
            m2 = BEGIN_RE.search(s)
            if m2:
                events.append((t, "begin", {"queued": int(m2.group(1))}))
        elif s.startswith("event layer: resolved "):
            events.append((t, "res", {
                k: int(v) for k, v in re.findall(r"(\w+)=(\d+)(?![\d.])", s)
            }))
        else:
            m2 = CORR_RE.match(s)
            if m2:
                events.append((t, "corr", {"event": m2.group(1), "origins": int(m2.group(2))}))
    events.sort(key=lambda x: x[0])
    return events


def analyze(text, start_ts, end_ts, censor_seconds=600, fixed_horizon_seconds=600):
    events = parse_events(text)
    picks = {}
    later = collections.defaultdict(list)
    begins = []
    for t, kind, value in events:
        if kind == "pick":
            picks[value["attempt"]] = (t, value)
        elif kind == "act" and value["action"] in FOLLOWUP_ACTIONS:
            later[value["event"]].append((t, value["action"]))
        elif kind == "corr":
            later[value["event"]].append((t, "corroboration"))
        elif kind == "begin" and value["queued"] > 0:
            begins.append(t)

    counts = collections.Counter()
    eligible = {}
    for t, kind, value in events:
        if kind != "done" or t < start_ts or t > end_ts:
            continue
        counts["completed"] += 1
        event = value["event"]
        pick = None
        purpose = None
        for candidate in ("corroborate", "lead"):
            attempt = "search:attempt:" + attempt_hash(candidate, event)
            if attempt in picks:
                pick, purpose = picks[attempt], candidate
        if pick is None:
            counts["unlinked"] += 1
            continue
        counts["linked"] += 1
        counts["linked_" + purpose] += 1
        need = 2 if purpose == "lead" else 1
        if value["new_origins"] < need:
            counts["below_need"] += 1
            continue
        if t > end_ts - censor_seconds:
            counts["near_end_censored"] += 1
            continue
        counts["enough_done"] += 1
        row = eligible.setdefault(event, {
            "kinds": set(), "strict_ok": False, "fixed_ok": False,
        })
        lower = t - value["net_ms"] / 1000.0
        fixed_upper = min(t + fixed_horizon_seconds, end_ts)
        for follow_t, follow_kind in later.get(event, []):
            if follow_t < lower or follow_t > end_ts:
                continue
            row["strict_ok"] = True
            row["kinds"].add(follow_kind)
            if follow_t <= fixed_upper:
                row["fixed_ok"] = True

    followup_events = sum(1 for row in eligible.values() if row["strict_ok"])
    no_followup_events = len(eligible) - followup_events
    by_kind = {
        kind: sum(1 for row in eligible.values() if kind in row["kinds"])
        for kind in KIND_ORDER
    }
    only_attach_quiet = sum(
        1 for row in eligible.values()
        if row["kinds"] == {"attach_quiet"}
    )
    without_attach_quiet = sum(
        1 for row in eligible.values()
        if row["strict_ok"] and "attach_quiet" not in row["kinds"]
    )
    fixed_followup = sum(1 for row in eligible.values() if row["fixed_ok"])
    fixed_no_followup = len(eligible) - fixed_followup

    return {
        "window": {"start": iso(start_ts), "end": iso(end_ts)},
        "censoring_seconds": censor_seconds,
        "strict": {
            "completed": counts["completed"],
            "linked": counts["linked"],
            "linked_corroborate": counts["linked_corroborate"],
            "linked_lead": counts["linked_lead"],
            "unlinked": counts["unlinked"],
            "below_need": counts["below_need"],
            "near_end_censored": counts["near_end_censored"],
            "enough_done": counts["enough_done"],
            "distinct_events_enough": len(eligible),
            "followup_events": followup_events,
            "no_followup_events": no_followup_events,
            "followup_includes_attach_quiet": True,
            "followup_breakdown": {
                "events_with_open": by_kind["open"],
                "events_with_feed": by_kind["feed"],
                "events_with_attach_quiet": by_kind["attach_quiet"],
                "events_with_corroboration": by_kind["corroboration"],
                "events_only_attach_quiet": only_attach_quiet,
                "events_without_attach_quiet": without_attach_quiet,
            },
        },
        "fixed_horizon": {
            "seconds": fixed_horizon_seconds,
            "lower_bound": "t-net_ms/1000",
            "upper_bound": "min(t+fixed_horizon_seconds,end)",
            "same_censored_cohort": True,
            "distinct_events_enough": len(eligible),
            "followup_events": fixed_followup,
            "no_followup_events": fixed_no_followup,
        },
    }


def synthetic_log():
    def line(ts, msg):
        return ts + " " + msg

    def pick(ts, purpose, event, same):
        return line(ts, "capture router: corroboration pick search:attempt:%s results=5 answered=5 same=%d copies=0 best=0.90"
                    % (attempt_hash(purpose, event), same))

    def done(ts, event, net_ms, captures, new_origins):
        return line(ts, "capture router: search done event=%s net_ms=%d guard_wait_ms=0 captures=%d new_origins=%d pending=0"
                    % (event, net_ms, captures, new_origins))

    def act(ts, event, action):
        return line(ts, "capture router: event=%s action=%s origins=1" % (event, action))

    def corr(ts, event):
        return line(ts, "event layer: %s corroborated by 2 origins" % event)

    rows = [
        # outside the window: ignored
        pick("2025/12/31 23:59:58", "corroborate", "ev0", 1),
        done("2025/12/31 23:59:59", "ev0", 1000, 1, 1),
        # lead, open follow-up
        pick("2026/01/01 00:03:00", "lead", "evA", 2),
        line("2026/01/01 00:04:00", "event layer: flush begin queued=1"),
        done("2026/01/01 00:05:00", "evA", 4000, 2, 2),
        act("2026/01/01 00:05:02", "evA", "open"),
        # corroborate, no follow-up
        pick("2026/01/01 00:08:00", "corroborate", "evB", 1),
        done("2026/01/01 00:10:00", "evB", 2000, 1, 1),
        # corroborate, attach_quiet only (included in strict, broken out)
        pick("2026/01/01 00:12:00", "corroborate", "evC", 1),
        done("2026/01/01 00:15:00", "evC", 1000, 2, 1),
        act("2026/01/01 00:15:01", "evC", "attach_quiet"),
        # below need: corroborate 0 new origins
        pick("2026/01/01 00:18:00", "corroborate", "evD", 1),
        done("2026/01/01 00:20:00", "evD", 1000, 1, 0),
        # below need: lead 1 new origin
        pick("2026/01/01 00:21:00", "lead", "evE", 2),
        done("2026/01/01 00:22:00", "evE", 500, 2, 1),
        # unlinked
        done("2026/01/01 00:25:00", "evF", 100, 1, 2),
        # near end censored
        pick("2026/01/01 00:55:00", "corroborate", "evG", 1),
        done("2026/01/01 00:58:00", "evG", 1000, 1, 1),
        corr("2026/01/01 00:59:00", "evG"),
        # strict follow-up beyond 10 minutes; fixed horizon misses it
        pick("2026/01/01 00:30:00", "corroborate", "evH", 1),
        done("2026/01/01 00:31:00", "evH", 1000, 1, 1),
        act("2026/01/01 00:45:00", "evH", "feed"),
        # follow-up after the window end
        pick("2026/01/01 00:33:00", "corroborate", "evI", 1),
        done("2026/01/01 00:35:00", "evI", 1000, 1, 1),
        act("2026/01/01 01:05:00", "evI", "open"),
        # corroboration follow-up within both horizons
        pick("2026/01/01 00:38:00", "corroborate", "evK", 1),
        done("2026/01/01 00:40:00", "evK", 1000, 1, 1),
        corr("2026/01/01 00:40:01", "evK"),
    ]
    return "\n".join(rows) + "\n"


def selftest():
    start = parse_iso("2026-01-01T00:00:00Z")
    end = parse_iso("2026-01-01T01:00:00Z")
    got = analyze(synthetic_log(), start, end)
    s = got["strict"]
    expect = {
        "completed": 10, "linked": 9, "linked_corroborate": 7, "linked_lead": 2,
        "unlinked": 1, "below_need": 2, "near_end_censored": 1, "enough_done": 6,
        "distinct_events_enough": 6, "followup_events": 4, "no_followup_events": 2,
    }
    for key, want in expect.items():
        if s[key] != want:
            raise AssertionError("strict %s = %r, want %r" % (key, s[key], want))
    fb = s["followup_breakdown"]
    for key, want in {
        "events_with_open": 1, "events_with_feed": 1,
        "events_with_attach_quiet": 1, "events_with_corroboration": 1,
        "events_only_attach_quiet": 1, "events_without_attach_quiet": 3,
    }.items():
        if fb[key] != want:
            raise AssertionError("breakdown %s = %r, want %r" % (key, fb[key], want))
    fixed = got["fixed_horizon"]
    if fixed["followup_events"] != 3 or fixed["no_followup_events"] != 3:
        raise AssertionError("fixed horizon = %r, want 3 follow-up / 3 none" % fixed)
    encoded = json.dumps(got, sort_keys=True)
    for forbidden in ("evA", "search:", "http", "attempt"):
        if forbidden in encoded:
            raise AssertionError("aggregate output leaked %r" % forbidden)
    return got


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--input", action="append", default=[], help="saved console log file (repeatable; default stdin)")
    ap.add_argument("--start", help="window start UTC, e.g. 2026-12-26T20:23:00Z")
    ap.add_argument("--end", help="window end UTC, e.g. 2026-12-27T00:53:00Z")
    ap.add_argument("--censor-seconds", type=int, default=600)
    ap.add_argument("--fixed-horizon-seconds", type=int, default=600)
    ap.add_argument("--selftest", action="store_true")
    args = ap.parse_args()
    if args.selftest:
        selftest()
        print("audit-paper-asked-capture-order selftest ok")
        return 0
    if not args.start or not args.end:
        ap.error("--start and --end are required unless --selftest")
    start, end = parse_iso(args.start), parse_iso(args.end)
    if end < start:
        ap.error("--end is earlier than --start")
    if args.censor_seconds < 0 or args.fixed_horizon_seconds < 0:
        ap.error("censoring and horizon seconds must be non-negative")
    chunks = []
    if args.input:
        for path in args.input:
            with open(path, "r", encoding="utf-8", errors="replace") as fh:
                chunks.append(fh.read())
    else:
        chunks.append(sys.stdin.read())
    out = analyze("\n".join(chunks), start, end, args.censor_seconds, args.fixed_horizon_seconds)
    print(json.dumps(out, indent=1, sort_keys=True))
    return 0


if __name__ == "__main__":
    sys.exit(main())
