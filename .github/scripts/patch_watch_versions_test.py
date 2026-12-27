#!/usr/bin/env python3
"""Fixture tests for .github/scripts/patch-watch-versions and its workflow wiring.

No network, no real Go command, no repository writes: fixtures live in a
temporary directory and a fake `go` records the exact arguments and env.
"""
import atexit
import importlib.machinery
import importlib.util
import json
import os
import shutil
import stat
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
SCRIPT = os.path.join(HERE, "patch-watch-versions")
WORKFLOW = os.path.join(HERE, "..", "workflows", "patch-watch.yml")

loader = importlib.machinery.SourceFileLoader("patch_watch_versions", SCRIPT)
mod = importlib.util.module_from_spec(importlib.util.spec_from_loader("patch_watch_versions", loader))
loader.exec_module(mod)

fails = []


def check(name, cond, detail=""):
    if not cond:
        fails.append(name + (": " + detail if detail else ""))
        print("FAIL: " + name + (": " + detail if detail else ""))
    else:
        print("ok: " + name)


def expect_raises(name, fn):
    try:
        fn()
    except Exception:
        check(name, True)
    else:
        check(name, False, "did not raise")


# ---- source contract: go.dev/dl/?mode=json ---------------------------------
releases = [
    {"version": "go1.28rc1", "stable": False},
    {"version": "go1.27.5", "stable": True},
    {"version": "go1.26.12", "stable": True},
]
check("latest stable Go ignores release candidates and picks highest stable",
      mod.latest_stable_go(releases) == "go1.27.5",
      repr(mod.latest_stable_go(releases)))
check("latest stable Go works when response order is not sorted",
      mod.latest_stable_go([
          {"version": "go1.26.12", "stable": True},
          {"version": "go1.27.5", "stable": True},
      ]) == "go1.27.5")
check("normalize Go accepts nix bare version and go prefix",
      mod.normalize_go_version("1.26.10") == (1, 26, 10)
      and mod.normalize_go_version("go1.26.10") == (1, 26, 10))
check("Go version states distinguish behind, matches, ahead",
      mod.go_version_state("1.26.10", "go1.27.5") == "behind"
      and mod.go_version_state("1.27.5", "go1.27.5") == "matches"
      and mod.go_version_state("1.28.0", "go1.27.5") == "ahead")
expect_raises("empty Go release list is an error", lambda: mod.latest_stable_go([]))
expect_raises("Go release list with only candidates is an error", lambda: mod.latest_stable_go([{"version": "go1.28rc1", "stable": False}]))
expect_raises("malformed stable Go version is an error", lambda: mod.latest_stable_go([{"version": "nightly", "stable": True}]))
expect_raises("nonnumeric declared Go version is an error", lambda: mod.normalize_go_version("1.26rc1"))

# ---- source contract: go list -m -u -json all -------------------------------
stream = "\n".join(json.dumps(x) for x in [
    {"Path": "example.com/root", "Main": True, "GoVersion": "1.26.2"},
    {"Path": "example.com/direct", "Version": "v1.0.0",
     "Update": {"Path": "example.com/direct", "Version": "v1.2.0"}},
    {"Path": "example.com/indirect", "Version": "v0.1.0", "Indirect": True,
     "Update": {"Path": "example.com/indirect", "Version": "v0.1.1"}},
    {"Path": "example.com/local", "Version": "v0.0.0-00010101000000-000000000000",
     "Replace": {"Path": "../..", "Dir": "/tmp/local"},
     "Update": {"Path": "example.com/local", "Version": "v0.0.0-20261227000000-abcdefabcdef"}},
    {"Path": "example.com/current", "Version": "v2.0.0", "Indirect": True},
])
parsed = mod.parse_go_list_json(stream)
check("go list JSON stream parses concatenated objects", len(parsed) == 5 and parsed[0].get("Main") is True)
updates, skipped = mod.available_module_updates(parsed)
check("available updates report direct and indirect newer versions",
      updates == [
          {"path": "example.com/direct", "current": "v1.0.0", "update": "v1.2.0", "kind": "direct"},
          {"path": "example.com/indirect", "current": "v0.1.0", "update": "v0.1.1", "kind": "indirect"},
      ], repr(updates))
check("available updates skip local path replacements and name them",
      skipped == ["example.com/local"], repr(skipped))
expect_raises("truncated go list JSON is an error", lambda: mod.parse_go_list_json(stream + "\n{broken"))
expect_raises("empty go list JSON is an error", lambda: mod.parse_go_list_json(" \n"))
expect_raises("malformed Update object is an error", lambda: mod.available_module_updates([
    {"Path": "example.com/bad", "Version": "v1.0.0", "Update": {"Path": "example.com/bad"}}
]))

# ---- fixture root + fake go command -----------------------------------------
FAKE_GO = """#!/usr/bin/env python3
import os, sys
want = ["list", "-m", "-u", "-json", "all"]
if sys.argv[1:] != want:
    sys.stderr.write("unexpected args: %r\\n" % (sys.argv[1:],))
    sys.exit(9)
if os.environ.get("GOFLAGS") != "-mod=readonly":
    sys.stderr.write("GOFLAGS is not -mod=readonly: %r\\n" % os.environ.get("GOFLAGS"))
    sys.exit(9)
if os.environ.get("GOTOOLCHAIN") != "local":
    sys.stderr.write("GOTOOLCHAIN is not local: %r\\n" % os.environ.get("GOTOOLCHAIN"))
    sys.exit(9)
if os.path.exists(os.path.join(os.getcwd(), "fail")):
    sys.stderr.write("proxy unreachable for fixture\\n")
    sys.exit(7)
with open(os.path.join(os.getcwd(), "modules.json"), encoding="utf-8") as f:
    sys.stdout.write(f.read())
"""

ROOT_MODULES = "\n".join(json.dumps(x) for x in [
    {"Path": "github.com/example/root", "Main": True},
    {"Path": "example.com/direct", "Version": "v1.0.0",
     "Update": {"Path": "example.com/direct", "Version": "v1.2.0"}},
    {"Path": "example.com/current", "Version": "v2.0.0", "Indirect": True},
])
DESKTOP_MODULES = "\n".join(json.dumps(x) for x in [
    {"Path": "github.com/example/root/cmd/desktop", "Main": True},
    {"Path": "github.com/example/root", "Version": "v0.0.0-00010101000000-000000000000",
     "Replace": {"Path": "../..", "Dir": "/tmp/root"},
     "Update": {"Path": "github.com/example/root", "Version": "v0.0.0-20261227014651-e3d2065996cb"}},
    {"Path": "github.com/wailsapp/wails/v3", "Version": "v3.0.0-beta.26",
     "Update": {"Path": "github.com/wailsapp/wails/v3", "Version": "v3.2.0"}},
])


def fixture(with_desktop=True):
    d = tempfile.mkdtemp(prefix="patch-watch-versions-test-")
    atexit.register(shutil.rmtree, d, True)
    open(os.path.join(d, "go.mod"), "w").write("module github.com/example/root\n\ngo 1.26.2\n")
    open(os.path.join(d, "modules.json"), "w").write(ROOT_MODULES)
    if with_desktop:
        os.makedirs(os.path.join(d, "cmd", "desktop"))
        open(os.path.join(d, "cmd", "desktop", "go.mod"), "w").write("module github.com/example/root/cmd/desktop\n\ngo 1.26.2\n")
        open(os.path.join(d, "cmd", "desktop", "modules.json"), "w").write(DESKTOP_MODULES)
    fake = os.path.join(d, "fake-go")
    open(fake, "w").write(FAKE_GO)
    os.chmod(fake, os.stat(fake).st_mode | stat.S_IXUSR | stat.S_IXGRP | stat.S_IXOTH)
    return d, fake


def run_fixture(with_desktop=True):
    d, fake = fixture(with_desktop)
    report = os.path.join(d, "report.md")
    open(report, "w").write("# Existing report\n\n")
    out = os.path.join(d, "github-output")
    info = mod.run_report(
        root=d,
        declared_go="1.26.10",
        report_path=report,
        github_output=out,
        go_bin=fake,
        releases_fetcher=lambda url, timeout: releases,
    )
    return d, info, open(report, encoding="utf-8").read(), open(out, encoding="utf-8").read()


d, info, report, out = run_fixture(True)
check("report keeps the existing report text", report.startswith("# Existing report\n\n"))
check("report names a section distinct from vulnerability status",
      "## Go toolchain and module updates (not vulnerability status)" in report)
check("report names latest stable Go and declared production Go",
      "go1.27.5" in report and "1.26.10" in report and "behind latest stable" in report)
check("report includes root module updates with read-only note",
      "repository root" in report
      and "example.com/direct v1.0.0 -> v1.2.0 (direct)" in report
      and "read-only" in report)
check("report includes cmd/desktop module updates when present",
      "cmd/desktop" in report
      and "github.com/wailsapp/wails/v3 v3.0.0-beta.26 -> v3.2.0 (direct)" in report)
check("report excludes local replace pseudo-version as an update and says it skipped it",
      "v0.0.0-20261227014651-e3d2065996cb" not in report
      and "skipped local replacement: github.com/example/root" in report)
check("complete fixture reports incomplete=0", "incomplete=0" in out and info["incomplete"] is False, out)
check("script did not modify go.mod fixtures",
      open(os.path.join(d, "go.mod"), encoding="utf-8").read() == "module github.com/example/root\n\ngo 1.26.2\n"
      and open(os.path.join(d, "cmd", "desktop", "go.mod"), encoding="utf-8").read() == "module github.com/example/root/cmd/desktop\n\ngo 1.26.2\n")

d2, info2, report2, out2 = run_fixture(False)
check("missing cmd/desktop module is reported not applicable, not an error",
      "not applicable" in report2 and "cmd/desktop/go.mod" in report2
      and info2["incomplete"] is False and "incomplete=0" in out2)

# ---- incomplete/error paths ------------------------------------------------
d3, fake3 = fixture(True)
report3 = os.path.join(d3, "report.md")
open(report3, "w").write("")
open(os.path.join(d3, "cmd", "desktop", "fail"), "w").write("1")
info3 = mod.run_report(
    root=d3, declared_go="1.26.10", report_path=report3,
    github_output=os.path.join(d3, "out"), go_bin=fake3,
    releases_fetcher=lambda url, timeout: releases,
)
text3 = open(report3, encoding="utf-8").read()
out3 = open(os.path.join(d3, "out"), encoding="utf-8").read()
check("failing go list in one module is explicit INCOMPLETE and exit incomplete=1",
      info3["incomplete"] is True and "INCOMPLETE" in text3
      and "proxy unreachable for fixture" in text3 and "incomplete=1" in out3, text3)
check("failing desktop query still reports root updates and does not say no updates for desktop",
      "example.com/direct v1.0.0 -> v1.2.0 (direct)" in text3
      and "no updates available" not in text3)

d4, fake4 = fixture(True)
report4 = os.path.join(d4, "report.md")
open(report4, "w").write("")
info4 = mod.run_report(
    root=d4, declared_go="1.26.10", report_path=report4,
    github_output=os.path.join(d4, "out"), go_bin=fake4,
    releases_fetcher=lambda url, timeout: (_ for _ in ()).throw(RuntimeError("go.dev unreachable")),
)
text4 = open(report4, encoding="utf-8").read()
out4 = open(os.path.join(d4, "out"), encoding="utf-8").read()
check("failing go.dev fetch is explicit INCOMPLETE and still checks modules",
      info4["incomplete"] is True and "INCOMPLETE" in text4
      and "go.dev unreachable" in text4 and "incomplete=1" in out4
      and "example.com/direct v1.0.0 -> v1.2.0 (direct)" in text4, text4)

d5, fake5 = fixture(True)
report5 = os.path.join(d5, "report.md")
open(report5, "w").write("")
open(os.path.join(d5, "modules.json"), "w").write("{not json")
info5 = mod.run_report(
    root=d5, declared_go="1.26.10", report_path=report5,
    github_output=os.path.join(d5, "out"), go_bin=fake5,
    releases_fetcher=lambda url, timeout: releases,
)
text5 = open(report5, encoding="utf-8").read()
check("malformed go list JSON is INCOMPLETE, never zero updates",
      info5["incomplete"] is True and "INCOMPLETE" in text5
      and "no updates available" not in text5 and "incomplete=1" in open(os.path.join(d5, "out"), encoding="utf-8").read())

# No-updates fixture for a clean zero message
d7, fake7 = fixture(False)
open(os.path.join(d7, "modules.json"), "w").write(json.dumps({"Path": "github.com/example/root", "Main": True}) + "\n" + json.dumps({"Path": "example.com/current", "Version": "v1.0.0"}) + "\n")
report7 = os.path.join(d7, "report.md")
open(report7, "w").write("")
info7 = mod.run_report(root=d7, declared_go="1.27.5", report_path=report7,
                       github_output=os.path.join(d7, "out"), go_bin=fake7,
                       releases_fetcher=lambda url, timeout: releases)
text7 = open(report7, encoding="utf-8").read()
check("equal Go version says matches and zero module updates says none, complete",
      "matches latest stable" in text7 and "no module updates available" in text7
      and info7["incomplete"] is False, text7)

# ---- workflow contract: preserve alerts, no auto-upgrades, okay gate -------
wf = open(WORKFLOW, encoding="utf-8").read()
for needle in [
    ".github/scripts/patch-watch-versions",
    '--declared-go "${{ steps.declared.outputs.go }}"',
    '--report "$REPORT"',
    '--github-output "$GITHUB_OUTPUT"',
    'id: versions',
    "steps.versions.outputs.incomplete == '1'",
    "status=0",
    "go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./... > \"$RUNNER_TEMP/govuln.txt\" 2>&1 || status=$?",
    'upsert "Patch SLA: known-exploited kernel CVEs affect the declared kernel" sev-S0 "$body"',
    'upsert "Patch SLA: Firecracker behind upstream ($FC_LAG)" sev-S2 "$body"',
    'upsert "Patch SLA: govulncheck reachable findings" sev-S2 "$body"',
    'upsert "Patch SLA: govulncheck tool error" sev-S2 "$body"',
    'upsert "Patch SLA: high-severity frontend runtime advisories" sev-S1 "$body"',
]:
    check("workflow contract has: " + needle, needle in wf)
check("workflow contract keeps existing scanner failure red",
      "Fail when a scanner did not run" in wf and "steps.govuln.outputs.tool_error == '1'" in wf)
check("workflow contract keeps report publishing always",
      "if: always()" in wf and "Publish summary" in wf)
for forbidden in ["go get", "go mod tidy", "go mod edit", "go install", "nix flake update", "gh pr create", "git commit", "git push", "continue-on-error"]:
    check("workflow contract forbids auto-upgrade/weakening: " + forbidden, forbidden not in wf)
script_src = open(SCRIPT, encoding="utf-8").read()
for forbidden in ["go get", "go mod tidy", "go mod edit", "go install", "nix flake update"]:
    check("version script forbids auto-upgrade command: " + forbidden, forbidden not in script_src)

if fails:
    print("\n%d FAILURE(S)" % len(fails))
    sys.exit(1)
print("\nALL PATCH-WATCH VERSION TESTS PASS")
