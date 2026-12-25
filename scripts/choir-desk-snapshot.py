#!/usr/bin/env python3
"""choir-desk-snapshot: write the Choir Desk's shipped data, `choir.desk.snapshot.v0`.

usage: python3 -I scripts/choir-desk-snapshot.py [--live] [--owner --out FILE] [--root DIR] [--selftest]

Reads the repository (campaign, big picture, control-room HTML, learning engine,
world-machine spec, calibration claims, native ceiling, git) and writes
mobile/AutoradioLab/choir-desk-snapshot.json. With --live it also runs
scripts/check-live-paper-health (read only) and reads the public front page.
Without --live the paper is reported as not measured, never as healthy.

The default is the public tier (owner, 2026-12-22: no PII and no exact live host
or VM operations): coarse health and the newest story's age only. --owner keeps
the exact figures and must name another --out; that file is never committed.

No secrets: it reads no credential file, and it refuses to write a document that
holds an email address or a bearer token. Contract: docs/design/choir-desk-rlm-api-v0-2026-12-22.md.
Developer script: not a gate, not run by CI.
"""
import argparse
import datetime
import glob
import html
import json
import os
import re
import subprocess
import sys
import urllib.request

SCHEMA = "choir.desk.snapshot.v0"
FRONT_URL = "https://choir.news/api/platform/publications/front?limit=8"
DEFAULT_OUT = "mobile/AutoradioLab/choir-desk-snapshot.json"
CONTROL_ROOM = "docs/design/choir-campaign-big-picture-and-architecture.html"
RECENT_CLAIMS = 8
SECRET_RE = re.compile(r"[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+\.[A-Za-z]{2,}|Bearer\s+[A-Za-z0-9._~+/=-]{12,}|\bsk-[A-Za-z0-9_-]{16,}")


def read(root, rel):
    with open(os.path.join(root, rel), encoding="utf-8") as f:
        return f.read()


def plain(text):
    """Markdown or HTML fragment to one line of plain words."""
    text = re.sub(r"<[^>]+>", " ", text)
    text = html.unescape(text)
    text = re.sub(r"\[([^\]]*)\]\([^)]*\)", r"\1", text)
    text = text.replace("**", "").replace("`", "")
    return re.sub(r"\s+", " ", text).strip()


def clip(text, limit):
    text = plain(text)
    return text if len(text) <= limit else text[: limit - 1].rstrip() + "…"


def section(text, heading):
    """The body under a `## heading` line, up to the next `## `."""
    m = re.search(r"^## %s.*?$\n(.*?)(?=^## |\Z)" % re.escape(heading), text, re.M | re.S)
    return m.group(1) if m else ""


# ---- campaign ----

def parse_stations(page):
    block = page[page.find("const STATIONS = [") : page.find("function renderStations")]
    out = []
    tones = {"b-ok": "ok", "b-warn": "warn", "b-info": "info"}
    for chunk in re.split(r"\n  \{\n", block)[1:]:
        f = {k: v.replace("\\'", "'") for k, v in re.findall(r"(\w+): '((?:\\.|[^'\\])*)'", chunk)}
        if "id" not in f:
            continue
        out.append({
            "id": f["id"], "level": f.get("lvl", ""), "category": f.get("cat", ""),
            "status": f.get("status", ""), "tone": tones.get(f.get("badge", ""), "neutral"),
            "name": plain(f.get("name", "")), "summary": plain(f.get("summary", "")),
            "done": plain(f.get("done", "")), "inflight": plain(f.get("inflight", "")), "next": plain(f.get("next", "")),
        })
    return out


def parse_releases(page):
    start = page.find("10-Day Finish-Strong")
    body = page[page.find("<tbody>", start) : page.find("</tbody>", start)]
    out = []
    for row in re.findall(r"<tr>(.*?)</tr>", body, re.S):
        cells = re.findall(r"<td>(.*?)</td>", row, re.S)
        if len(cells) != 4:
            continue
        m = re.match(r"\s*<strong>(.*?)</strong>(.*)", cells[0], re.S)
        out.append({
            "version": plain(m.group(1)) if m else plain(cells[0]), "title": plain(m.group(2)) if m else "",
            "client": plain(cells[1]), "platform": plain(cells[2]), "status": plain(cells[3]),
        })
    return out


def campaign_focus(campaign):
    m = re.search(r"^  slice: '(.*?)(?<!')'$", campaign, re.M)
    if not m:
        return ""
    first = m.group(1).replace("''", "'").split(". Landed")[0]
    return clip(first, 240)


def parse_levels(campaign):
    out = []
    for m in re.finditer(r"^- \*\*(Level \d), (.*?)\.\*\*(.*?)(?=^- \*\*Level|^K16 |\Z)", section(campaign, "Abstraction levels"), re.M | re.S):
        out.append({"level": m.group(1), "name": plain(m.group(2)), "detail": clip(m.group(3), 320)})
    return out


def parse_ontology(big):
    out = []
    for m in re.finditer(r"^\| (Computer|Host|Service|Client) \| (.*?) \| (.*?) \|$", section(big, "The system in four words"), re.M):
        out.append({"word": m.group(1), "today": clip(m.group(2), 220), "wanted": clip(m.group(3), 180)})
    return out


SEQUENCE = [
    ("Autoputer", "The persistent computer: tape, desks, supervised self-development."),
    ("Autopaper", "The object graph of published, cited stories."),
    ("Autoradio", "The shared Exact client that speaks and listens; getting it solid is the proof."),
    ("Autocapital", "Compute credits matched to the sources cited."),
]


# ---- learning ----

LAW_NAMES = {
    "L1": "Views are pure", "L2": "Split and merge keep rows", "L3": "Settle once, after grace",
    "L4": "No witness before the call", "L5": "Scoring changes nothing else", "L6": "A crash never resumes",
    "L7": "Every wake has a cause", "L8": "No self-delivery", "L9": "Two independent publishers",
}

STROKE_INVARIANTS = {
    "Forecast": "A probability stated before the read, the act or the delegation.",
    "Outcome": "Self-score is encouraged, never sole authority; the gap to external scores is the signal.",
    "Lesson": "A lesson updates how the desk models the world, and carries its own forecast.",
    "Trust": "Trust is about sources; it is earned before it grants anything.",
}


def parse_strokes(engine):
    out = []
    for m in re.finditer(r"^\| \*\*(Forecast|Outcome|Lesson|Trust)\*\* \| (.*?) \| (.*?) \|$", engine, re.M):
        out.append({"name": m.group(1), "rule": clip(m.group(2), 300), "wiring": clip(m.group(3), 120),
                    "invariant": STROKE_INVARIANTS[m.group(1)]})
    return out


def parse_laws(spec):
    out = []
    for m in re.finditer(r"^- \*\*(L\d)\b(.*?)\*\*(.*?)(?=^- \*\*L\d|^---|\Z)", section_from(spec, "### 4.5"), re.M | re.S):
        note, body = m.group(2), m.group(3)
        out.append({"id": m.group(1), "name": LAW_NAMES.get(m.group(1), m.group(1)), "rule": clip(body, 320),
                    "status": "ratified" if "ratified" in note else "checked in TLC"})
    return out


def section_from(text, heading):
    i = text.find(heading)
    return "" if i < 0 else text[i + len(heading):]


def parse_claim(path):
    with open(path, encoding="utf-8") as f:
        text = f.read()
    m = re.match(r"^---\n(.*?)\n---\n(.*)$", text, re.S)
    if not m:
        return None
    front = dict(re.findall(r"^([a-z_]+): (.*)$", m.group(1), re.M))
    try:
        p = float(front["p"])
    except (KeyError, ValueError):
        return None
    try:
        brier = float(front["brier"])
    except (KeyError, ValueError):
        brier = -1
    return {"id": front.get("id", os.path.basename(path)[:-3]), "p": p, "status": front.get("status", "open"),
            "outcome": front.get("outcome", ""), "brier": brier, "summary": clip(m.group(2), 220)}


def calibration(root):
    claims = []
    for path in sorted(glob.glob(os.path.join(root, "docs/calibration/claims/*.md"))):
        if os.path.basename(path) == "README.md":
            continue
        c = parse_claim(path)
        if c:
            claims.append(c)
    scored = [c["brier"] for c in claims if c["status"] == "settled" and c["brier"] >= 0]
    return {
        "settledCount": sum(1 for c in claims if c["status"] == "settled"),
        "openCount": sum(1 for c in claims if c["status"] != "settled"),
        "meanBrier": round(sum(scored) / len(scored), 4) if scored else -1,
        "recentClaims": list(reversed(claims[-RECENT_CLAIMS:])),
    }


# ---- architecture (authored here from the campaign's Next list; presence is read from the tree) ----

PIPELINE = [
    ("after", "webxtract html2+", "Pure-Go main-text extraction before any model sees a page (planned, Slice 5)."),
    ("after", "Store B (PG17)", "One corpus: vectors, BM25, entity text; capture_ready.go is the sole intake."),
    ("after", "event_layer.go + 1-source host search", "One batched Jev call a minute, strict Law L9; a lone outlet gets one corroborating search with no model session."),
    ("after", "capture_router.go", "Deterministic: two independent outlets open a story; no management turns."),
    ("after", "Texture / Beat RLM", "The widened Texture lane writes v2 Exact Textures and beats."),
    ("after", "Cinéma Vérité", "Visual radio: real footage and real photographs, never invented images."),
    ("before", "Raw html1+", "About half of each page was navigation, cookie and promo text."),
    ("before", "intake_labels.go + intake_job.go", "A second Jev batch and uncached story-index scans."),
    ("before", "arrival_task + management_task", "Deadline timeouts outnumbered completions and held model slots."),
    ("before", "event_layer.go without a router", "Corroboration was counted and then dropped."),
]

SLICES = [
    ("1a", "Indexed trajectory runs and write-gen story-index cache", "landed", "b427430de. Proved in WM9."),
    ("1b", "Detached write-through SnapshotCache", "landed", "In WM9 (a8a9dd8f1). No snapshot load timeouts past minute 13 on the live paper."),
    ("2", "Event-layer recall, strict L9, shadow router", "landed", "In WM9 (a8a9dd8f1). Single-batch wm_bundle commits; shadow-router lines seen live."),
    ("3", "One capture router and one-source corroboration (WM10)", "building", "Red: two review seats, proved on d@e before the flip."),
    ("4", "Deletion sweep of the legacy routers (WM11)", "queued", "Keeps cold-replay decoders."),
    ("5", "Pure-Go webxtract and v2 story Textures (WM12)", "queued", "Embeds the MIT tiny.bin model."),
]

DELETIONS = [
    ("intake_labels.go", "event_layer.go"), ("intake_job.go", "capture_router.go"), ("intake_shadow.go", "capture_router.go"),
    ("intake_overrides.go", "capture_router.go"), ("arrival_task.go", "capture_ready.go"),
    ("management_opening_page.go", "capture_router.go"), ("management_candidates.go", "capture_router.go"),
]


def deletions(root):
    present = {}
    for base, _dirs, files in os.walk(os.path.join(root, "internal")):
        for name in files:
            present.setdefault(name, os.path.relpath(os.path.join(base, name), root))
    return [{"path": present.get(name, name), "replacement": repl, "status": "still in tree" if name in present else "deleted"}
            for name, repl in DELETIONS]


# ---- docs atlas ----

ATLAS = [
    ("AGENTS.md", "contract", "Operating contract and the P0 paper gate."),
    ("docs/definitions/choir-campaign.md", "missions", "The live missions; /goal runs it."),
    ("docs/big-picture.md", "plan", "The plan and its principles."),
    ("docs/system-map.md", "map", "One page of the parts; read first."),
    ("docs/current-architecture.md", "what exists", "What is actually built."),
    ("docs/choir-doctrine.md", "doctrine", "Normative architecture."),
    ("docs/learning-engine.md", "learning", "The four-stroke learning rules."),
    ("docs/design/world-machine-spec-2026-12-10.md", "spec", "The hypergraph and Laws L1 to L9."),
    ("docs/design/world-machine-and-four-stroke-learning-engine.html", "diagram", "Interactive map of the World Machine and the four strokes."),
    ("docs/definitions/choir-test-efficacy-and-speed-2026-12-22.md", "mission", "K22: test efficacy and speed, three slices."),
    ("docs/design/test-efficacy-and-speed-redesign-2026-12-22.md", "testing", "The audit and the six live escapes."),
    ("docs/design/choir-desk-rlm-api-v0-2026-12-22.md", "api", "The shape this desk reads."),
]


def atlas(root):
    out = []
    for path, role, summary in ATLAS:
        try:
            text = read(root, path)
        except OSError:
            continue
        title = re.search(r"<title>(.*?)</title>", text, re.S) if path.endswith(".html") else re.search(r"^# (.+)$", text, re.M)
        standing = re.search(r"^Standing: (\w+)", text, re.M)
        out.append({"path": path, "title": plain(title.group(1)) if title else os.path.basename(path),
                    "standing": standing.group(1) if standing else "", "role": role, "summary": summary})
    return out


# ---- live facts ----

def parse_health(output, code):
    """check-live-paper-health's printed summary to the paper fields."""
    def num(pattern, cast=float):
        m = re.search(pattern, output)
        return cast(m.group(1)) if m else -1
    broken = re.search(r"^P0 BROKEN: (.*)$", output, re.M)
    warned = re.search(r"^WARNINGS: (.*)$", output, re.M)
    alerts = re.search(r"open paper alert\(s\): (.*)$", output, re.M)
    deploy = re.search(r"deploy: staging (\w+) (?:==|!=)? ?paper (\w+)", output)
    return {
        "paper": {
            "measured": True,
            "healthStatus": "broken" if broken or code != 0 else ("degraded" if warned else "ok"),
            "httpStatus": num(r"health: HTTP (\d+)", int),
            "oomKills": num(r"oom: (\d+) kill", int),
            "rssGiB": num(r"autoputer RSS ([\d.]+) GiB"),
            "memAvailGiB": num(r"MemAvailable ([\d.]+) GiB"),
            "newestStoryMin": num(r"newest story ([\d.]+) min old"),
            "readPoolWaitMs": -1,
            "openAlerts": [a.strip() for a in alerts.group(1).split(",")] if alerts else [],
            "reasons": [r.strip() for r in (broken or warned).group(1).split("; ")] if (broken or warned) else [],
        },
        "deploySha": deploy.group(1) if deploy else "",
        "paperSha": deploy.group(2) if deploy else "",
    }


UNMEASURED = {"measured": False, "healthStatus": "unknown", "httpStatus": -1, "oomKills": -1, "rssGiB": -1,
              "memAvailGiB": -1, "newestStoryMin": -1, "readPoolWaitMs": -1, "openAlerts": [], "reasons": []}


def live_health(root):
    proc = subprocess.run([sys.executable, "-I", os.path.join(root, "scripts/check-live-paper-health")],
                          capture_output=True, text=True, timeout=120)
    if "LIVE PAPER HEALTH" not in proc.stdout:
        return None
    return parse_health(proc.stdout, proc.returncode)


def front_stories(body):
    out = []
    for s in body.get("stories") or []:
        route = (s.get("route") or {}).get("bare", "")
        if not s.get("title") or not route.startswith("/pub/"):
            continue
        out.append({"title": s["title"], "dek": clip(s.get("dek", ""), 200), "section": s.get("section", ""),
                    "updatedAt": s.get("updated_at", ""), "sources": int(s.get("source_count", 0)), "route": route})
    return out[:8]


def live_front():
    req = urllib.request.Request(FRONT_URL, headers={"User-Agent": "choir-desk-snapshot/0", "accept": "application/json"})
    with urllib.request.urlopen(req, timeout=15) as resp:
        return front_stories(json.load(resp))


BOTTLENECKS = [
    ("Guest SQLite scan storms", "addressed", "1a", "Full-table run lookups and story-index rescans held the read pool past 60 s."),
    ("Snapshot load outlives its deadline", "addressed", "1b", "A 15 s context against a 27 s load; the load is now detached and written through."),
    ("/health queued on the write connection", "addressed", "", "Reads moved to the read pool and two full scans indexed (bd1c196da). Its live claim was still open when written."),
    ("Most corroboration is dropped", "open", "3", "Recall landed in slice 2; no router acts on an event until slice 3."),
]


def public_tier(paper):
    """Coarse health only: no exact host or VM figures, alerts or reasons."""
    return dict(paper, httpStatus=-1, oomKills=-1, rssGiB=-1, memAvailGiB=-1, readPoolWaitMs=-1, openAlerts=[], reasons=[])


def git_head(root):
    """The commit on origin/main this tree stands on (the snapshot's own commit cannot name itself), else HEAD."""
    for args in (["merge-base", "HEAD", "origin/main"], ["rev-parse", "HEAD"]):
        proc = subprocess.run(["git", "-C", root] + args, capture_output=True, text=True)
        if proc.returncode == 0:
            return proc.stdout.strip()[:9]
    return ""


def load_preserved_front(path):
    if not path or not os.path.isfile(path):
        return []
    try:
        with open(path, encoding="utf-8") as f:
            data = json.load(f)
    except (OSError, ValueError):
        return []
    rows = (data.get("liveFront") or {}).get("stories")
    if not isinstance(rows, list):
        return []
    out = []
    for s in rows:
        if not isinstance(s, dict):
            continue
        title, route = s.get("title"), s.get("route")
        if isinstance(title, str) and title and isinstance(route, str) and route.startswith("/pub/"):
            out.append({
                "title": title,
                "dek": s.get("dek", "") if isinstance(s.get("dek"), str) else "",
                "section": s.get("section", "") if isinstance(s.get("section"), str) else "",
                "updatedAt": s.get("updatedAt", "") if isinstance(s.get("updatedAt"), str) else "",
                "sources": int(s.get("sources", 0)) if isinstance(s.get("sources"), (int, float)) else 0,
                "route": route,
            })
    return out[:8]


def build(root, live=False, now=None, owner=False, preserve_front_from=""):
    campaign = read(root, "docs/definitions/choir-campaign.md")
    page = read(root, CONTROL_ROOM)
    ceiling = dict(re.findall(r"^(files|lines|names) (\d+)$", read(root, "scripts/autoradio-native-ceiling.txt"), re.M))
    version = re.search(r"Autoradio 1 v(\d+\.\d+)", campaign)
    paper = dict(UNMEASURED)
    deploy_sha = paper_sha = ""
    stories = []
    if live:
        h = live_health(root)
        if h:
            paper, deploy_sha, paper_sha = dict(h["paper"]), h["deploySha"], h["paperSha"]
        try:
            stories = live_front()
        except Exception as exc:  # offline is a normal answer, never a failed snapshot
            print("choir-desk-snapshot: front unavailable: %s" % type(exc).__name__, file=sys.stderr)
    elif preserve_front_from:
        stories = load_preserved_front(preserve_front_from)
    if not owner:
        paper, deploy_sha, paper_sha = public_tier(paper), "", ""
    paper["bottlenecks"] = [{"title": t, "status": s, "slice": n, "detail": d} for t, s, n, d in BOTTLENECKS]
    now = now or datetime.datetime.now(datetime.timezone.utc)
    return {
        "schemaVersion": SCHEMA,
        "meta": {
            "generatedAt": now.strftime("%Y-%m-%dT%H:%M:%SZ"), "repoHead": git_head(root), "deploySha": deploy_sha,
            "paperSha": paper_sha, "appStoreVersion": version.group(1) if version else "",
            "nativeCeiling": "%s files / %s lines / %s names" % (ceiling.get("files", "?"), "{:,}".format(int(ceiling.get("lines", 0))), ceiling.get("names", "?")),
        },
        "paper": paper,
        "campaign": {"focus": campaign_focus(campaign), "stations": parse_stations(page), "releases": parse_releases(page)},
        "learning": {
            "strokes": parse_strokes(read(root, "docs/learning-engine.md")),
            "worldMachineLaws": parse_laws(read(root, "docs/design/world-machine-spec-2026-12-10.md")),
            "calibration": calibration(root),
        },
        "architecture": {
            "pipelineStages": [{"phase": p, "name": n, "detail": d} for p, n, d in PIPELINE],
            "slices": [{"id": i, "title": t, "status": s, "detail": d} for i, t, s, d in SLICES],
            "deletions": deletions(root),
        },
        "docs": {"items": atlas(root)},
        "bigPicture": {
            "ontology": parse_ontology(read(root, "docs/big-picture.md")),
            "sequence": [{"name": n, "detail": d} for n, d in SEQUENCE],
            "levels": parse_levels(campaign),
        },
        "liveFront": {"source": "snapshot" if stories else "empty", "status": "", "stories": stories},
    }


def encode(doc):
    text = json.dumps(doc, indent=1, ensure_ascii=False) + "\n"
    hit = SECRET_RE.search(text)
    if hit:
        raise SystemExit("choir-desk-snapshot: refusing to write: an address or token is in the data (offset %d)" % hit.start())
    return text


def selftest(root):
    doc = build(root)
    assert doc["schemaVersion"] == SCHEMA
    assert doc["paper"]["measured"] is False and doc["paper"]["healthStatus"] == "unknown"
    ids = [s["id"] for s in doc["campaign"]["stations"]]
    assert "K9" in ids and len(ids) == len(set(ids)) >= 8, ids
    assert [s["name"] for s in doc["learning"]["strokes"]] == ["Forecast", "Outcome", "Lesson", "Trust"]
    assert [l["id"] for l in doc["learning"]["worldMachineLaws"]] == ["L%d" % i for i in range(1, 10)]
    assert len(doc["bigPicture"]["ontology"]) == 4 and len(doc["bigPicture"]["levels"]) == 5
    assert doc["campaign"]["releases"] and doc["campaign"]["focus"] and doc["docs"]["items"]
    assert [d["path"] for d in doc["docs"]["items"]] == [p for p, _, _ in ATLAS], "an atlas path is missing from the tree"
    broken = parse_health("LIVE PAPER HEALTH: BROKEN\n  deploy: staging aaa == paper aaa\n  health: HTTP 200 status=ready\n"
                          "  alerts: 1 open paper alert(s): paper:x\nP0 BROKEN: open paper alert(s): paper:x\n", 1)
    assert broken["paper"]["healthStatus"] == "broken" and broken["paper"]["openAlerts"] == ["paper:x"] and len(broken["paper"]["reasons"]) == 1 and broken["paperSha"] == "aaa"
    shown = public_tier(broken["paper"])
    assert shown["healthStatus"] == "broken" and shown["httpStatus"] == -1 and shown["reasons"] == shown["openAlerts"] == []
    for bad in ("someone@example.org", "Bearer abcdefghijklmnop"):
        try:
            encode({"x": bad})
        except SystemExit:
            continue
        raise AssertionError("secret not refused: " + bad.split()[0])
    import tempfile
    with tempfile.TemporaryDirectory() as td:
        seed = os.path.join(td, "seed.json")
        sample = [{"title": "Story A", "dek": "d", "section": "us", "updatedAt": "2026-12-25T07:00:00Z", "sources": 2, "route": "/pub/texture/a"}]
        with open(seed, "w", encoding="utf-8") as f:
            json.dump({"liveFront": {"stories": sample + [{"title": "Bad", "route": "https://evil.example/x"}]}}, f)
        carried = build(root, live=False, preserve_front_from=seed)
        assert carried["paper"]["measured"] is False and carried["paper"]["healthStatus"] == "unknown"
        assert carried["liveFront"]["source"] == "snapshot" and carried["liveFront"]["stories"] == sample
    encode(doc)
    print("choir-desk-snapshot selftest ok")


def main(argv=None):
    here = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    ap = argparse.ArgumentParser(description="write the Choir Desk snapshot")
    ap.add_argument("--live", action="store_true")
    ap.add_argument("--owner", action="store_true")
    ap.add_argument("--out", default="")
    ap.add_argument("--preserve-front-from", default="")
    ap.add_argument("--root", default=here)
    ap.add_argument("--selftest", action="store_true")
    a = ap.parse_args(argv)
    if a.selftest:
        selftest(a.root)
        return 0
    out = a.out or os.path.join(a.root, DEFAULT_OUT)
    if a.owner and os.path.abspath(out) == os.path.abspath(os.path.join(a.root, DEFAULT_OUT)):
        ap.error("--owner must write somewhere else than the shipped snapshot: name --out")
    text = encode(build(a.root, a.live, owner=a.owner, preserve_front_from=a.preserve_front_from))
    with open(out, "w", encoding="utf-8") as f:
        f.write(text)
    print("wrote %s (%d bytes)" % (os.path.relpath(out, a.root), len(text.encode())))
    return 0


if __name__ == "__main__":
    sys.exit(main())
