#!/usr/bin/env python3
"""Verify the sanitized Exact 3 carrier bundle and its recorded evidence."""
import hashlib
import pathlib
import re
import shutil
import subprocess
import sys
import tempfile

B = pathlib.Path(__file__).resolve().parent.parent
NEGATIVE = "--negative" in sys.argv
PIN = "f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8"
PINNED = {
    "sdui/apple/ExactSduiTreeView.swift": "3779c72861ac2c58d8100209e4570f1fe6dad3d87355b73227e40908a14d1b61",
    "sdui/android/ExactSduiTreeView.java": "0c1fb1e81bc81753c648dd8101e77a1351058e0f2652d9b93adc61795ea72af2",
}
PATCHED = {
    "sdui/apple/ExactSduiTreeView.swift": "9fedb47365a15cc38c386470ecc4e96152b387753516ff36390ac87d84eae416",
    "sdui/android/ExactSduiTreeView.java": "122dce1bf63f5bb461413a45181be2c3101cb822830792591db2745921b2678b",
}
EXPECTED_FILES = {
    "source/app/app.contract": "cf8d06a904b1b3b31ffcf85f9cc3a1a74fae726d012e882dbe766414c1683dff",
    "textures/frames/article-a.bin": "08f88f22bdd622d9fd95d9bf92f6e1278b734d314a0384fb7fc303b4ad7afaa5",
    "textures/frames/article-b.bin": "27ca467be13f26b0ce07fb4bc2921ad0516481777282cc85be595164a483ef1f",
    "textures/frames/comparison.bin": "6f2159885566057f8462b45418a28c73a42389ca872d5c01e692789f5ae028d5",
    "textures/frames/bad-36.bin": "c8e9ec5ec1137729c6f2e0a287b5639703504c70b98da18906bb0f0da8d4d657",
}
EXPECTED_PAYLOAD_LINES = [
    "framework 3eeabdde17756e153db1c2d98947e5157c06fdc42300c731d02e4c24c48f973f",
    "unsigned ipa e270c6912dea261594a3e06adc328873e708cebc07e89155577e127c749d4218",
    "apk d9740492414612a3e79886e0c696b6a39132ea934b33bd8e1f5661d7d52868a5",
]


def sha(p):
    return hashlib.sha256(p.read_bytes()).hexdigest()


def check_manifest():
    man = {}
    for line in (B / "manifest.sha256").read_text().splitlines():
        if not line.strip():
            continue
        digest, rel = line.split(None, 1)
        man[rel.strip()] = digest
    actual = {}
    for p in sorted(B.rglob("*")):
        if p.is_file() and p.name != "manifest.sha256":
            rel = p.relative_to(B).as_posix()
            actual[rel] = sha(p)
    if set(man) != set(actual):
        raise SystemExit(f"manifest file set mismatch: missing={sorted(set(man)-set(actual))} extra={sorted(set(actual)-set(man))}")
    for rel, digest in man.items():
        if actual[rel] != digest:
            raise SystemExit(f"hash mismatch {rel}: {actual[rel]} != {digest}")
    for rel, digest in EXPECTED_FILES.items():
        if man[rel] != digest:
            raise SystemExit(f"expected source hash mismatch {rel}: {man[rel]} != {digest}")
    print(f"manifest ok: {len(man)} files")


def check_sanitized():
    forbidden = [
        "/Users/" + "wiz", r"tmp\.LmU3X5HhYV", r"\.k26\.C503y3vL",
        r"192\.168\.\d+\.\d+", r"\b172\.(1[6-9]|2\d|3[01])\.\d+\.\d+", r"\b10\.\d+\.\d+\.\d+",
        "00008120" + "-", "00008301" + "-", "\\." + "mobileprovision", r"BEGIN (RSA |EC )?PRIVATE KEY",
    ]
    for p in sorted(B.rglob("*")):
        if not p.is_file() or p.suffix in (".bin",):
            continue
        text = p.read_text(errors="ignore")
        for pat in forbidden:
            if re.search(pat, text):
                raise SystemExit(f"sanitization violation {pat} in {p.relative_to(B)}")
    for line in EXPECTED_PAYLOAD_LINES:
        if line not in (B / "receipts/payload-hashes.txt").read_text():
            raise SystemExit(f"missing payload receipt line: {line}")
    print("sanitized scan ok")


def check_pin():
    raw = __import__("os").environ.get("EXACT_SRC")
    if not raw:
        print("EXACT_SRC unset: skipped pin/patch reproduction")
        return
    X = pathlib.Path(raw)
    head = subprocess.check_output(["git", "-C", str(X), "rev-parse", "HEAD"], text=True).strip()
    if head != PIN:
        raise SystemExit(f"wrong Exact pin {head}")
    for rel, want in PINNED.items():
        got = sha(X / rel)
        if got != want:
            raise SystemExit(f"pinned file hash mismatch {rel}: {got} != {want}")
    with tempfile.TemporaryDirectory() as td:
        td = pathlib.Path(td)
        for rel, patch_rel, want in [
            ("sdui/apple/ExactSduiTreeView.swift", "source/renderer/apple-ExactSduiTreeView.patch", PATCHED["sdui/apple/ExactSduiTreeView.swift"]),
            ("sdui/android/ExactSduiTreeView.java", "source/renderer/android-ExactSduiTreeView.patch", PATCHED["sdui/android/ExactSduiTreeView.java"]),
        ]:
            dst = td / rel
            dst.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(X / rel, dst)
            subprocess.run(["patch", "-p1", "-d", str(td)], input=(B / patch_rel).read_bytes(), check=True, stdout=subprocess.DEVNULL)
            got = sha(dst)
            if got != want:
                raise SystemExit(f"patched file hash mismatch {rel}: {got} != {want}")
    print("pin and isolated renderer diffs reproduce recorded hashes")


def check_negative_controls():
    bad = (B / "textures/frames/bad-36.bin").read_bytes()
    b = (B / "textures/frames/article-b.bin").read_bytes()
    if len(bad) != 36 or b[:36] != bad:
        raise SystemExit("bad frame is not the 36-byte prefix of article B")
    logs = B / "receipts/logs"
    ios2 = (logs / "ios-2-offline-edit-article.txt").read_text()
    tail = ios2.split("control command=move:7", 1)[1]
    for needle in ["saved days=7 bytes=215", "Original: 840 containers waiting"]:
        if needle not in tail:
            raise SystemExit(f"missing iOS offline edit marker: {needle}")
    if "fetch start reason=" in tail:
        raise SystemExit("iOS offline edit unexpectedly made a fetch request")
    ios4 = (logs / "ios-4-bad-article.txt").read_text()
    for needle in [
        "rejected reason=tick 2 rc=-4 bytes=36 kept=rev 239B 27ca467b total=630",
        "text=Original: 630 containers waiting",
        "Article status: Rejected rc -4 · kept revision",
    ]:
        if needle not in ios4:
            raise SystemExit(f"missing iOS rejection marker: {needle}")
    ios6 = (logs / "ios-6-restart-article.txt").read_text()
    for needle in [
        "restored label=rev 239B 27ca467b bytes=239 days=8 total=720",
        "fetch error reason=auto code=-1001",
        "text=Original: 720 containers waiting",
        "status reason=offline text=Offline · no new revision",
    ]:
        if needle not in ios6:
            raise SystemExit(f"missing iOS restart marker: {needle}")
    ios7 = (logs / "ios-7-restart-move-article.txt").read_text()
    for needle in [
        "Article status: Offline · no new revision",
        "text=Original: 810 containers waiting",
        "Article status: Edited 9 days · saved",
    ]:
        if needle not in ios7:
            raise SystemExit(f"missing iOS offline-restart interaction marker: {needle}")
    moto2 = (logs / "moto-2-offline-edit-log.txt").read_text()
    tail = moto2.split("saved days=7 bytes=215", 1)[1]
    if "fetch start" in tail or "slider days=7 total=840" not in tail:
        raise SystemExit("Moto offline edit negative control failed")
    moto4 = (logs / "moto-4-bad-log.txt").read_text()
    for needle in ["mount bytes=36 rc=-4 days=7", "rejected reason=tick 2 rc=-4 bytes=36 kept=rev 239B 27ca467b total=630"]:
        if needle not in moto4:
            raise SystemExit(f"missing Moto rejection marker: {needle}")
    moto7 = (logs / "moto-7-restart-log.txt").read_text()
    for needle in [
        "restored label=rev 239B 27ca467b bytes=239 days=8 total=720",
        "ECONNREFUSED",
        "status reason=offline",
    ]:
        if needle not in moto7:
            raise SystemExit(f"missing Moto restart marker: {needle}")
    server = (logs / "moto-server.log").read_text()
    if server.count("/article") + server.count("/comparison") < 6:
        raise SystemExit("Moto server receipt lacks the six online requests")
    print("negative controls ok: bad prefix, offline no-fetch, reject rc=-4, offline restore")


if __name__ == "__main__":
    check_manifest()
    check_sanitized()
    if NEGATIVE:
        check_pin()
        check_negative_controls()
    else:
        check_pin()
    print("OK")
