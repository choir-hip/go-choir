"""Tests for asc-release.py. No network: every HTTP call goes through FakeAsc, a recording fake transport.
Run: python3 -m unittest mobile/scripts/test_asc_release.py   (from the repo root)
"""
import base64
import contextlib
import hashlib
import importlib.util
import io
import json
import os
import re
import shutil
import struct
import subprocess
import tempfile
import unittest
import zlib

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(HERE))
_spec = importlib.util.spec_from_file_location("asc_release", os.path.join(HERE, "asc-release.py"))
asc = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(asc)

FAKE_DER = bytes([0x30, 0x44, 0x02, 0x20] + [0x11] * 32 + [0x02, 0x20] + [0x22] * 32)


def der(r, s):
    def enc(v):
        v = v.lstrip(b"\x00") or b"\x00"
        if v[0] & 0x80:
            v = b"\x00" + v
        return bytes([0x02, len(v)]) + v
    body = enc(r) + enc(s)
    head = bytes([0x30, len(body)]) if len(body) < 128 else bytes([0x30, 0x81, len(body)])
    return head + body


def png(w, h, ctype=2, trns=False, depth=8):
    def chunk(t, d):
        return struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d) & 0xFFFFFFFF)
    out = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, depth, ctype, 0, 0, 0))
    if trns:
        out += chunk(b"tRNS", b"\x00")
    return out + chunk(b"IDAT", zlib.compress(b"\x00" * 4)) + chunk(b"IEND", b"")


class FakeAsc:
    """Recording transport. routes: list of (method, regex on the path+query, status, body|callable)."""

    def __init__(self):
        self.routes = []
        self.calls = []

    def on(self, method, pattern, body, status=200):
        self.routes.insert(0, (method, re.compile(pattern), status, body))  # the latest registration wins

    def __call__(self, method, url, headers, data):
        path = url.replace(asc.API, "")
        self.calls.append((method, url, dict(headers), data))
        for m, rx, status, body in self.routes:
            if m == method and rx.search(path):
                b = body(path, data) if callable(body) else body
                return status, json.dumps(b).encode() if b is not None else b""
        return 404, json.dumps({"errors": [{"code": "NOT_FOUND", "title": "no fake route for %s %s" % (method, path)}]}).encode()

    def writes(self):
        return [c for c in self.calls if c[0] != "GET" and asc.API in c[1]]

    def of(self, method):
        return [c for c in self.calls if c[0] == method]


def item(kind, id_, **attrs):
    return {"type": kind, "id": id_, "attributes": attrs}


class Env:
    """A temporary directory with a store, a fake key file and an environment pointing at them."""

    def __init__(self, tc):
        self.dir = tempfile.mkdtemp(prefix="asc-test-")
        tc.addCleanup(shutil.rmtree, self.dir, True)
        self.store = os.path.join(self.dir, "store")
        shutil.copytree(os.path.join(REPO, "mobile", "store", "en-US"), os.path.join(self.store, "en-US"))
        self.key = os.path.join(self.dir, "AuthKey_TESTKEY.p8")
        with open(self.key, "w") as f:
            f.write("-----BEGIN PRIVATE KEY-----\nTHIS-IS-NOT-A-REAL-KEY\n-----END PRIVATE KEY-----\n")
        self.env = {"ASC_KEY_ID": "KEYID12345", "ASC_ISSUER_ID": "00000000-1111-2222-3333-ISSUERSECRET", "ASC_KEY_FILE": self.key}
        self.orig = asc.openssl_sign
        asc.openssl_sign = lambda key_file, data: FAKE_DER
        tc.addCleanup(setattr, asc, "openssl_sign", self.orig)

    def run(self, argv, transport):
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            rc = asc.main(argv, transport=transport, env=self.env, out=out, sleep=lambda s: None)
        return rc, out.getvalue(), err.getvalue()


def editable_world(fake, with_version=True, build_state="VALID", other_detail=False):
    fake.on("PATCH", r"^/v1/", {"data": {}})  # catch-alls first: a later registration wins
    fake.on("POST", r"^/v1/", {"data": {"type": "x", "id": "new1"}}, 201)
    versions = [item("appStoreVersions", "v10", versionString="1.0", appStoreState="READY_FOR_SALE", releaseType="AFTER_APPROVAL")]
    if with_version:
        versions.append(item("appStoreVersions", "v11", versionString="1.1", appStoreState="PREPARE_FOR_SUBMISSION", releaseType="AFTER_APPROVAL", copyright=""))
    fake.on("GET", r"^/v1/apps/6838500877/appStoreVersions", {"data": versions})
    fake.on("GET", r"^/v1/apps/6838500877/appInfos", {"data": [item("appInfos", "ai1", appStoreState="PREPARE_FOR_SUBMISSION")]})
    fake.on("GET", r"^/v1/appInfos/ai1/appInfoLocalizations", {"data": [item("appInfoLocalizations", "ail1", locale="en-US", subtitle="old")]})
    fake.on("GET", r"^/v1/appStoreVersions/v11/appStoreVersionLocalizations",
            {"data": [item("appStoreVersionLocalizations", "l11", locale="en-US", description="old")]})
    fake.on("GET", r"^/v1/builds", {
        "data": [
            {"type": "builds", "id": "b2", "attributes": {"version": "20", "processingState": build_state, "expired": False, "uploadedDate": "2026-12-20T10:00:00Z"},
             "relationships": {"preReleaseVersion": {"data": {"type": "preReleaseVersions", "id": "p11"}}}},
            {"type": "builds", "id": "b1", "attributes": {"version": "19", "processingState": "VALID", "expired": False, "uploadedDate": "2026-12-18T10:00:00Z"},
             "relationships": {"preReleaseVersion": {"data": {"type": "preReleaseVersions", "id": "p11"}}}},
            {"type": "builds", "id": "b0", "attributes": {"version": "5", "processingState": "VALID", "expired": False, "uploadedDate": "2026-11-25T10:00:00Z"},
             "relationships": {"preReleaseVersion": {"data": {"type": "preReleaseVersions", "id": "p10"}}}},
        ],
        "included": [item("preReleaseVersions", "p11", version="1.1"), item("preReleaseVersions", "p10", version="1.0")]})
    fake.on("GET", r"^/v1/appStoreVersions/v11/build", {"data": None})
    detail = item("appStoreReviewDetails", "rd1", notes="old notes", contactEmail="x@example.invalid", demoAccountName="reviewer", demoAccountPassword="SECRET-PW")
    fake.on("GET", r"^/v1/appStoreVersions/v11/appStoreReviewDetail", {"data": None})
    fake.on("GET", r"^/v1/appStoreVersions/v10/appStoreReviewDetail", {"data": detail if other_detail else None})
    fake.on("POST", r"^/v1/appStoreVersions$", {"data": {"type": "appStoreVersions", "id": "v11"}}, 201)


class DerTests(unittest.TestCase):
    def test_plain_64_byte_result(self):
        self.assertEqual(asc.der_to_raw(FAKE_DER), b"\x11" * 32 + b"\x22" * 32)

    def test_strips_sign_padding_zero(self):
        r = b"\x80" + b"\x01" * 31  # high bit set: DER prefixes 0x00, 33 bytes
        d = der(r, b"\x7f" + b"\x02" * 31)
        self.assertIn(b"\x02\x21\x00\x80", d)
        raw = asc.der_to_raw(d)
        self.assertEqual(len(raw), 64)
        self.assertEqual(raw[:32], r)

    def test_pads_short_integers_on_the_left(self):
        r = b"\x00" + b"\x05" * 30  # leading zero byte lost in DER: 30 significant bytes
        s = b"\x00\x00" + b"\x09" * 30
        raw = asc.der_to_raw(der(r, s))
        self.assertEqual(raw[:32], b"\x00\x00" + b"\x05" * 30)
        self.assertEqual(raw[32:], b"\x00\x00" + b"\x09" * 30)

    def test_long_form_sequence_length(self):
        d = der(b"\xff" * 32, b"\xfe" * 32)  # both 33 bytes with padding: body 70 < 128, so force 0x81 by hand
        body = d[2:]
        d2 = bytes([0x30, 0x81, len(body)]) + body
        self.assertEqual(asc.der_to_raw(d2), b"\xff" * 32 + b"\xfe" * 32)

    def test_rejects_garbage(self):
        for bad in (b"", b"\x31\x00", FAKE_DER[:-3], FAKE_DER + b"\x00", der(b"\x01" * 33, b"\x02" * 32)[:-1]):
            with self.assertRaises(asc.AscError):
                asc.der_to_raw(bad)
        with self.assertRaises(asc.AscError):  # integer too long for P-256 even after stripping zeros
            asc.der_to_raw(bytes([0x30, 0x45, 0x02, 0x21] + [0x01] * 33 + [0x02, 0x20] + [0x22] * 32))

    def test_jwt_shape(self):
        tok = asc.make_jwt("KEYID12345", "ISS", "/nonexistent", now=1000, sign=lambda k, d: FAKE_DER)
        h, p, s = tok.split(".")
        pad = lambda x: x + "=" * (-len(x) % 4)
        self.assertEqual(json.loads(base64.urlsafe_b64decode(pad(h))), {"alg": "ES256", "kid": "KEYID12345", "typ": "JWT"})
        pl = json.loads(base64.urlsafe_b64decode(pad(p)))
        self.assertEqual((pl["iss"], pl["iat"], pl["exp"], pl["aud"]), ("ISS", 1000, 1900, "appstoreconnect-v1"))
        self.assertEqual(len(base64.urlsafe_b64decode(pad(s))), 64)

    @unittest.skipUnless(os.path.exists("/usr/bin/openssl"), "no /usr/bin/openssl")
    def test_real_openssl_signature_verifies(self):
        d = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, d, True)
        key, pub = os.path.join(d, "k.p8"), os.path.join(d, "k.pub")
        subprocess.run(["/usr/bin/openssl", "ecparam", "-name", "prime256v1", "-genkey", "-noout", "-out", key + ".ec"], check=True, capture_output=True)
        subprocess.run(["/usr/bin/openssl", "pkcs8", "-topk8", "-nocrypt", "-in", key + ".ec", "-out", key], check=True, capture_output=True)
        subprocess.run(["/usr/bin/openssl", "ec", "-in", key, "-pubout", "-out", pub], check=True, capture_output=True)
        tok = asc.make_jwt("K", "I", key, now=5)
        h, p, s = tok.split(".")
        raw = base64.urlsafe_b64decode(s + "=" * (-len(s) % 4))
        self.assertEqual(len(raw), 64)
        sigfile, datafile = os.path.join(d, "sig"), os.path.join(d, "data")
        with open(sigfile, "wb") as f:
            f.write(der(raw[:32], raw[32:]))
        with open(datafile, "wb") as f:
            f.write((h + "." + p).encode())
        r = subprocess.run(["/usr/bin/openssl", "dgst", "-sha256", "-verify", pub, "-signature", sigfile, datafile], capture_output=True)
        self.assertEqual(r.returncode, 0, r.stderr)


class StoreTests(unittest.TestCase):
    def setUp(self):
        self.env = Env(self)

    def load(self):
        return asc.load_store(self.env.store)

    def write(self, name, text):
        with open(os.path.join(self.env.store, "en-US", name), "w", encoding="utf-8") as f:
            f.write(text)

    def test_the_committed_v11_copy_validates(self):
        self.assertEqual(asc.validate_store(self.load()), [])

    def test_committed_copy_is_the_owner_approved_text(self):
        s = self.load()
        self.assertEqual(s["subtitle"], "News read aloud, with sources")
        self.assertTrue(s["promotional_text"].startswith("Autoradio 1 reads the day's news aloud from cited web sources"))
        self.assertEqual(s["urls"]["app_id"], "6838500877")
        self.assertEqual(s["urls"]["bundle_id"], "news.choir.autoradio")

    def test_limits(self):
        for name, text, word in (("subtitle.txt", "x" * 31, "subtitle"), ("promotional_text.txt", "x" * 171, "promotional_text"),
                                 ("description.txt", "x" * 4001, "description"), ("whats_new.txt", "x" * 4001, "whats_new"),
                                 ("keywords.txt", "a," * 51, "keywords"), ("review_notes.txt", "x" * 4001, "review_notes")):
            self.setUp()
            self.write(name, text)
            errs = asc.validate_store(self.load())
            self.assertTrue(any(word in e and "limit" in e for e in errs), (word, errs))

    def test_limits_at_the_edge_pass(self):
        self.write("subtitle.txt", "x" * 30 + "\n")
        self.write("promotional_text.txt", "x" * 170)
        self.write("keywords.txt", "k" * 100)
        self.assertEqual(asc.validate_store(self.load()), [])

    def test_keywords_and_notes_count_utf8_bytes_not_characters(self):
        self.write("keywords.txt", "é" * 60)  # 60 characters, 120 bytes
        self.assertTrue(any("keywords" in e for e in asc.validate_store(self.load())))
        self.setUp()
        self.write("review_notes.txt", "é" * 2001)  # 2001 chars, 4002 bytes
        self.assertTrue(any("review_notes" in e for e in asc.validate_store(self.load())))
        self.setUp()
        self.write("subtitle.txt", "é" * 30)  # characters count for the subtitle
        self.assertEqual(asc.validate_store(self.load()), [])

    def test_banned_strings(self):
        for text, label in (("Works on Android", "android"), ("Only $5", "$"), ("PLACEHOLDER here", "PLACEHOLDER"), ("TODO later", "TODO"), ("TBD", "TBD")):
            self.setUp()
            self.write("description.txt", text)
            self.assertTrue(any(label in e for e in asc.validate_store(self.load())), (text, asc.validate_store(self.load())))

    def test_less_than_banned_only_in_whats_new(self):
        self.write("whats_new.txt", "a <b> thing")
        self.assertTrue(any("whats_new contains '<'" in e for e in asc.validate_store(self.load())))
        self.setUp()
        self.write("description.txt", "2 < 3 is fine in a description")
        self.assertEqual(asc.validate_store(self.load()), [])

    def test_urls_required_fields(self):
        u = self.load()["urls"]
        del u["support_url"]
        u["marketing_url"] = "http://choir.news"
        self.write("urls.json", json.dumps(u))
        errs = asc.validate_store(self.load())
        self.assertIn("urls.json missing support_url", errs)
        self.assertIn("urls.json marketing_url is not https", errs)

    def test_missing_and_empty_files(self):
        os.remove(os.path.join(self.env.store, "en-US", "keywords.txt"))
        self.write("subtitle.txt", "\n")
        errs = asc.validate_store(self.load())
        self.assertIn("missing keywords.txt", errs)
        self.assertIn("subtitle is empty", errs)

    def test_cli_validate_exit_codes(self):
        rc, out, err = self.env.run(["validate", "--store-dir", self.env.store], FakeAsc())
        self.assertEqual(rc, 0, out + err)
        self.write("description.txt", "android")
        rc, out, err = self.env.run(["validate", "--store-dir", self.env.store], FakeAsc())
        self.assertEqual(rc, 1)
        self.assertIn("FAIL", out)


class MediaTests(unittest.TestCase):
    def test_png_info(self):
        self.assertEqual(asc.png_info(png(1320, 2868)), (1320, 2868, False))
        self.assertEqual(asc.png_info(png(10, 20, ctype=6)), (10, 20, True))
        self.assertEqual(asc.png_info(png(10, 20, ctype=4)), (10, 20, True))
        self.assertEqual(asc.png_info(png(10, 20, ctype=3, trns=True)), (10, 20, True))
        with self.assertRaises(asc.AscError):
            asc.png_info(b"GIF89a")

    def make_media(self, spec):
        d = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, d, True)
        for rel, data in spec.items():
            p = os.path.join(d, rel)
            os.makedirs(os.path.dirname(p), exist_ok=True)
            with open(p, "wb") as f:
                f.write(data)
        return d

    def test_screenshots_checked_for_size_and_alpha(self):
        d = self.make_media({"screenshots/6.9in/01-ok.png": png(1320, 2868), "screenshots/6.9in/02-alpha.png": png(1320, 2868, ctype=6),
                             "screenshots/6.9in/03-small.png": png(750, 1334), "screenshots/4.7in/01-ok.png": png(750, 1334)})
        errs, _ = asc.validate_media(d)
        self.assertEqual(len(errs), 2, errs)
        self.assertTrue(any("02-alpha.png" in e and "alpha" in e for e in errs))
        self.assertTrue(any("03-small.png" in e and "750x1334" in e for e in errs))

    def test_clean_set_and_flat_layout(self):
        d = self.make_media({"6.5in/01.png": png(1242, 2688), "6.1in/01.png": png(1170, 2532), "6.3in/01.png": png(1206, 2622)})
        self.assertEqual(asc.validate_media(d)[0], [])

    def test_missing_media(self):
        self.assertTrue(asc.validate_media("/nonexistent-dir-xyz")[0])
        self.assertTrue(asc.validate_media(self.make_media({"README": b"x"}))[0])

    def test_too_many_screenshots(self):
        d = self.make_media({"6.9in/%02d.png" % i: png(1320, 2868) for i in range(11)})
        self.assertTrue(any("10 at most" in e for e in asc.validate_media(d)[0]))

    def test_preview_spec(self):
        good = {"streams": [{"codec_type": "video", "width": 886, "height": 1920, "codec_name": "h264", "r_frame_rate": "30/1"},
                            {"codec_type": "audio", "codec_name": "aac", "channels": 2}], "format": {"duration": "29.5"}}
        self.assertEqual(asc.preview_errors(good), [])
        bad = json.loads(json.dumps(good))
        bad["streams"][0].update(width=1080, codec_name="hevc", r_frame_rate="60/1")
        bad["streams"][1].update(channels=1, codec_name="mp3")
        bad["format"]["duration"] = "40"
        self.assertEqual(len(asc.preview_errors(bad)), 6)
        short = json.loads(json.dumps(good))
        short["format"]["duration"] = "10"
        self.assertTrue(asc.preview_errors(short))
        noaudio = {"streams": [good["streams"][0]], "format": good["format"]}
        self.assertTrue(any("no audio" in e for e in asc.preview_errors(noaudio)))

    def test_cli_validate_with_media_dir(self):
        env = Env(self)
        d = self.make_media({"screenshots/6.9in/01.png": png(1320, 2868, ctype=6)})
        rc, out, _ = env.run(["validate", "--store-dir", env.store, "--media-dir", d], FakeAsc())
        self.assertEqual(rc, 1)
        self.assertIn("alpha", out)


class BuildSelectionTests(unittest.TestCase):
    def setUp(self):
        fake = FakeAsc()
        editable_world(fake)
        self.builds = json.loads(fake(("GET"), asc.API + "/v1/builds", {}, None)[1])

    def test_newest_valid_for_the_version(self):
        self.assertEqual(asc.select_build(self.builds, "1.1")["id"], "b2")

    def test_other_version_not_chosen(self):
        self.assertEqual(asc.select_build(self.builds, "1.0")["id"], "b0")
        self.assertIsNone(asc.select_build(self.builds, "1.2"))

    def test_explicit_number(self):
        self.assertEqual(asc.select_build(self.builds, "1.1", 19)["id"], "b1")
        self.assertIsNone(asc.select_build(self.builds, "1.1", 99))
        self.assertIsNone(asc.select_build(self.builds, "1.1", 5))  # a build of another version

    def test_processing_and_expired_are_skipped(self):
        for b in self.builds["data"]:
            if b["id"] == "b2":
                b["attributes"]["processingState"] = "PROCESSING"
            if b["id"] == "b1":
                b["attributes"]["expired"] = True
        self.assertIsNone(asc.select_build(self.builds, "1.1"))


class PrepareTests(unittest.TestCase):
    def setUp(self):
        self.env = Env(self)

    def test_default_is_a_dry_run_with_no_writes(self):
        fake = FakeAsc()
        editable_world(fake)
        rc, out, err = self.env.run(["prepare", "--version", "1.1", "--store-dir", self.env.store], fake)
        self.assertEqual(rc, 0, out + err)
        self.assertEqual(fake.writes(), [])
        self.assertIn("dry run", out)
        self.assertIn("would PATCH appStoreVersionLocalizations", out)
        self.assertIn("would attach build 20", out)

    def test_explicit_dry_run_flag_also_writes_nothing(self):
        fake = FakeAsc()
        editable_world(fake)
        rc, *_ = self.env.run(["prepare", "--version", "1.1", "--dry-run", "--store-dir", self.env.store], fake)
        self.assertEqual((rc, fake.writes()), (0, []))

    def test_apply_patches_localizations_build_and_creates_review_detail(self):
        fake = FakeAsc()
        editable_world(fake, other_detail=True)
        rc, out, err = self.env.run(["prepare", "--version", "1.1", "--apply", "--store-dir", self.env.store], fake)
        self.assertEqual(rc, 0, out + err)
        w = {(c[0], re.sub(r"^.*?/v1", "/v1", c[1])): json.loads(c[3]) for c in fake.writes()}
        loc = w[("PATCH", "/v1/appStoreVersionLocalizations/l11")]["data"]["attributes"]
        self.assertEqual(loc["whatsNew"], asc.read_text(os.path.join(self.env.store, "en-US", "whats_new.txt")))
        self.assertEqual(loc["supportUrl"], "https://choir.news/support")
        info = w[("PATCH", "/v1/appInfoLocalizations/ail1")]["data"]["attributes"]
        self.assertEqual(info, {"subtitle": "News read aloud, with sources", "privacyPolicyUrl": "https://choir.news/privacy"})
        ver = w[("PATCH", "/v1/appStoreVersions/v11")]["data"]["attributes"]
        self.assertEqual(ver, {"copyright": "2026 Choir Harmonic Intelligence Platform, Inc."})
        self.assertEqual(w[("PATCH", "/v1/appStoreVersions/v11/relationships/build")]["data"], {"type": "builds", "id": "b2"})
        rd = w[("POST", "/v1/appStoreReviewDetails")]["data"]["attributes"]
        self.assertEqual(rd["demoAccountName"], "reviewer")  # carried over from the earlier version's detail
        self.assertIn("WHAT THE APP IS", rd["notes"])
        # the carried credentials are never printed
        self.assertNotIn("SECRET-PW", out + err)
        self.assertNotIn("x@example.invalid", out + err)

    def test_existing_review_detail_only_patches_notes(self):
        fake = FakeAsc()
        editable_world(fake)
        fake.routes.insert(0, ("GET", re.compile(r"^/v1/appStoreVersions/v11/appStoreReviewDetail"), 200,
                               {"data": item("appStoreReviewDetails", "rd9", notes="old", contactPhone="555", demoAccountPassword="pw")}))
        rc, out, _ = self.env.run(["prepare", "--version", "1.1", "--apply", "--store-dir", self.env.store], fake)
        self.assertEqual(rc, 0)
        body = [json.loads(c[3]) for c in fake.of("PATCH") if "appStoreReviewDetails/rd9" in c[1]]
        self.assertEqual(list(body[0]["data"]["attributes"]), ["notes"])
        self.assertEqual(body[0]["data"]["id"], "rd9")

    def test_creates_the_version_when_absent_dry_run_and_apply(self):
        fake = FakeAsc()
        editable_world(fake, with_version=False)
        rc, out, err = self.env.run(["prepare", "--version", "1.1", "--store-dir", self.env.store], fake)
        self.assertEqual(rc, 0, out + err)
        self.assertEqual(fake.writes(), [])
        self.assertIn("would POST appStoreVersions 1.1", out)
        fake2 = FakeAsc()
        editable_world(fake2, with_version=False)
        fake2.routes.insert(0, ("GET", re.compile(r"^/v1/appStoreVersions/v11/appStoreVersionLocalizations"), 200,
                                {"data": [item("appStoreVersionLocalizations", "l11", locale="en-US")]}))
        rc, out, err = self.env.run(["prepare", "--version", "1.1", "--release-type", "MANUAL", "--apply", "--store-dir", self.env.store], fake2)
        self.assertEqual(rc, 0, out + err)
        post = [json.loads(c[3]) for c in fake2.of("POST") if c[1].endswith("/v1/appStoreVersions")][0]["data"]
        self.assertEqual(post["attributes"]["versionString"], "1.1")
        self.assertEqual(post["attributes"]["releaseType"], "MANUAL")
        self.assertEqual(post["relationships"]["app"]["data"]["id"], "6838500877")

    def test_up_to_date_makes_no_writes(self):
        fake = FakeAsc()
        editable_world(fake)
        st = asc.load_store(self.env.store)
        fake.routes.insert(0, ("GET", re.compile(r"^/v1/appStoreVersions/v11/appStoreVersionLocalizations"), 200,
                               {"data": [item("appStoreVersionLocalizations", "l11", locale="en-US", **asc.wanted_version_localization(st))]}))
        fake.routes.insert(0, ("GET", re.compile(r"^/v1/appInfos/ai1/appInfoLocalizations"), 200,
                               {"data": [item("appInfoLocalizations", "ail1", locale="en-US", **asc.wanted_info_localization(st))]}))
        fake.routes.insert(0, ("GET", re.compile(r"^/v1/appStoreVersions/v11$|^/v1/appStoreVersions\?"), 200, None))
        fake.routes.insert(0, ("GET", re.compile(r"^/v1/apps/6838500877/appStoreVersions"), 200, {"data": [
            item("appStoreVersions", "v11", versionString="1.1", appStoreState="PREPARE_FOR_SUBMISSION", copyright=st["urls"]["copyright"])]}))
        fake.routes.insert(0, ("GET", re.compile(r"^/v1/appStoreVersions/v11/build"), 200, {"data": {"type": "builds", "id": "b2"}}))
        fake.routes.insert(0, ("GET", re.compile(r"^/v1/appStoreVersions/v11/appStoreReviewDetail"), 200,
                               {"data": item("appStoreReviewDetails", "rd9", notes=st["review_notes"])}))
        rc, out, _ = self.env.run(["prepare", "--version", "1.1", "--apply", "--store-dir", self.env.store], fake)
        self.assertEqual(rc, 0, out)
        self.assertEqual(fake.writes(), [])

    def test_refuses_a_version_that_is_not_editable(self):
        fake = FakeAsc()
        editable_world(fake)
        rc, _, err = self.env.run(["prepare", "--version", "1.0", "--apply", "--store-dir", self.env.store], fake)
        self.assertEqual(rc, 1)
        self.assertIn("not editable", err)
        self.assertEqual(fake.writes(), [])

    def test_refuses_when_no_valid_build(self):
        fake = FakeAsc()
        editable_world(fake, build_state="PROCESSING")
        rc, _, err = self.env.run(["prepare", "--version", "1.1", "--build", "20", "--apply", "--store-dir", self.env.store], fake)
        self.assertEqual(rc, 1)
        self.assertIn("no VALID build", err)

    def test_invalid_store_stops_before_the_network(self):
        with open(os.path.join(self.env.store, "en-US", "whats_new.txt"), "w") as f:
            f.write("<b>x</b>")
        fake = FakeAsc()
        rc, out, _ = self.env.run(["prepare", "--version", "1.1", "--apply", "--store-dir", self.env.store], fake)
        self.assertEqual(rc, 1)
        self.assertEqual(fake.calls, [])

    def test_dry_run_and_apply_are_exclusive(self):
        with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
            asc.build_parser().parse_args(["prepare", "--version", "1.1", "--dry-run", "--apply"])

    def test_no_secret_reaches_output_or_urls(self):
        fake = FakeAsc()
        editable_world(fake)
        rc, out, err = self.env.run(["prepare", "--version", "1.1", "--apply", "--store-dir", self.env.store], fake)
        everything = out + err + "".join(c[1] for c in fake.calls) + "".join((c[3] or b"").decode() for c in fake.calls)
        for secret in ("ISSUERSECRET", "KEYID12345", "NOT-A-REAL-KEY"):
            self.assertNotIn(secret, everything)
        self.assertTrue(all(c[2]["Authorization"].startswith("Bearer ") for c in fake.calls))


class StatusTests(unittest.TestCase):
    def test_status_is_read_only_and_redacts_the_review_detail(self):
        env = Env(self)
        fake = FakeAsc()
        editable_world(fake, other_detail=True)
        fake.routes.insert(0, ("GET", re.compile(r"^/v1/appStoreVersions/v10/appStoreReviewDetail"), 200,
                               {"data": item("appStoreReviewDetails", "rd1", notes="n", contactPhone="+1 555 0100", contactEmail="who@example.invalid",
                                             demoAccountName="reviewer", demoAccountPassword="SECRET-PW", demoAccountRequired=True)}))
        fake.on("GET", r"^/v1/appStoreVersionLocalizations/.*appScreenshotSets", {"data": [
            {"type": "appScreenshotSets", "id": "s1", "attributes": {"screenshotDisplayType": "APP_IPHONE_69"},
             "relationships": {"appScreenshots": {"data": [{"id": "a"}, {"id": "b"}]}}}]})
        fake.on("GET", r"^/v1/appStoreVersionLocalizations/.*appPreviewSets", {"data": []})
        fake.on("GET", r"^/v1/apps/6838500877/reviewSubmissions", {"data": [item("reviewSubmissions", "r1", state="COMPLETE")]})
        fake.routes.insert(0, ("GET", re.compile(r"^/v1/appStoreVersions/v10/appStoreVersionLocalizations"), 200,
                               {"data": [item("appStoreVersionLocalizations", "l10", locale="en-US", description="d", whatsNew="w", keywords="k")]}))
        fake.routes.insert(0, ("GET", re.compile(r"^/v1/appStoreVersions/v10/build"), 200, {"data": item("builds", "b0", version="5", processingState="VALID")}))
        rc, out, err = env.run(["status", "--store-dir", env.store], fake)
        self.assertEqual(rc, 0, out + err)
        self.assertEqual(fake.writes(), [])
        self.assertIn("APP_IPHONE_69: 2", out)
        self.assertIn("COMPLETE", out)
        for secret in ("SECRET-PW", "555 0100", "who@example.invalid"):
            self.assertNotIn(secret, out + err)


class UploadMediaTests(unittest.TestCase):
    def setUp(self):
        self.env = Env(self)
        self.shots = os.path.join(self.env.dir, "shots")
        os.makedirs(os.path.join(self.shots, "6.9in"))
        self.big = png(1320, 2868)
        # make the file large enough for two chunks without needing real pixels
        self.payload = self.big + b"\x00" * 2500
        for n in ("01-play.png", "02-sources.png"):
            with open(os.path.join(self.shots, "6.9in", n), "wb") as f:
                f.write(self.payload)

    def world(self, existing=0, ops_chunk=1500):
        fake = FakeAsc()
        editable_world(fake)
        fake.routes.insert(0, ("GET", re.compile(r"^/v1/appStoreVersions\?|^/v1/apps/6838500877/appStoreVersions"), 200, {"data": [
            item("appStoreVersions", "v11", versionString="1.1", appStoreState="PREPARE_FOR_SUBMISSION")]}))
        fake.on("GET", r"appScreenshotSets", {"data": [
            {"type": "appScreenshotSets", "id": "set69", "attributes": {"screenshotDisplayType": "APP_IPHONE_69"},
             "relationships": {"appScreenshots": {"data": [{"id": "old%d" % i} for i in range(existing)]}}}] if existing else []})
        fake.on("GET", r"appPreviewSets", {"data": []})
        counter = {"n": 0}

        def reserve(path, data):
            counter["n"] += 1
            size = json.loads(data)["data"]["attributes"]["fileSize"]
            ops, off = [], 0
            while off < size:
                ln = min(ops_chunk, size - off)
                ops.append({"method": "PUT", "url": "https://upload.example.invalid/part/%d/%d" % (counter["n"], off), "length": ln, "offset": off,
                            "requestHeaders": [{"name": "Content-Type", "value": "image/png"}, {"name": "X-Part", "value": str(off)}]})
                off += ln
            return {"data": {"type": "appScreenshots", "id": "new%d" % counter["n"], "attributes": {"uploadOperations": ops}}}
        fake.on("POST", r"^/v1/appScreenshots$", reserve, 201)
        fake.on("POST", r"^/v1/appScreenshotSets$", {"data": {"type": "appScreenshotSets", "id": "set69"}}, 201)
        fake.on("PATCH", r"^/v1/appScreenshots/", {"data": {}})
        fake.on("DELETE", r"^/v1/appScreenshots/", None, 204)
        fake.on("GET", r"^/v1/appScreenshots/", {"data": {"attributes": {"assetDeliveryState": {"state": "COMPLETE"}}}})
        fake.on("PUT", r"^https://upload", {}, 200)
        # the PUT url is absolute, so route on the full url too
        fake.on("PUT", r"upload\.example\.invalid", None)
        return fake

    def run_cmd(self, fake, *extra):
        return self.env.run(["upload-media", "--version", "1.1", "--screenshots", self.shots, "--store-dir", self.env.store, *extra], fake)

    def test_dry_run_reads_but_never_writes_or_puts(self):
        fake = self.world()
        rc, out, err = self.run_cmd(fake)
        self.assertEqual(rc, 0, out + err)
        self.assertEqual(fake.writes(), [])
        self.assertEqual([c for c in fake.calls if "upload.example" in c[1]], [])
        self.assertIn("would reserve appScreenshots", out)
        self.assertIn("dry run", out)

    def test_apply_reserves_puts_each_chunk_and_commits_with_md5(self):
        fake = self.world()
        rc, out, err = self.run_cmd(fake, "--apply")
        self.assertEqual(rc, 0, out + err)
        puts = [c for c in fake.calls if c[0] == "PUT"]
        size = len(self.payload)
        parts = -(-size // 1500)
        self.assertEqual(len(puts), 2 * parts)
        first = [c for c in puts if "/part/1/" in c[1]]
        self.assertEqual(b"".join(c[3] for c in sorted(first, key=lambda c: int(c[1].rsplit("/", 1)[1]))), self.payload)
        for c in puts:
            self.assertNotIn("Authorization", c[2])  # Apple's upload URLs are pre-signed; no bearer token goes to them
            self.assertEqual(c[2]["Content-Type"], "image/png")
        commits = [json.loads(c[3]) for c in fake.of("PATCH") if "/v1/appScreenshots/new" in c[1]]
        self.assertEqual(len(commits), 2)
        for body in commits:
            self.assertEqual(body["data"]["attributes"], {"uploaded": True, "sourceFileChecksum": hashlib.md5(self.payload).hexdigest()})
        reserves = [json.loads(c[3])["data"] for c in fake.of("POST") if c[1].endswith("/v1/appScreenshots")]
        self.assertEqual([r["attributes"]["fileName"] for r in reserves], ["01-play.png", "02-sources.png"])
        self.assertEqual(reserves[0]["attributes"]["fileSize"], size)
        self.assertEqual(reserves[0]["relationships"]["appScreenshotSet"]["data"], {"type": "appScreenshotSets", "id": "set69"})
        order = [c[0] for c in fake.calls if c[0] in ("POST", "PUT", "PATCH") and asc.API + "/v1/appScreenshots" in c[1] or c[0] == "PUT"]
        self.assertEqual(order[0], "POST")
        self.assertLess(order.index("PUT"), order.index("PATCH"))

    def test_existing_screenshots_need_replace(self):
        fake = self.world(existing=2)
        rc, _, err = self.run_cmd(fake, "--apply")
        self.assertEqual(rc, 1)
        self.assertIn("--replace", err)
        self.assertEqual(fake.writes(), [])

    def test_replace_deletes_old_ones_first_only_with_apply(self):
        fake = self.world(existing=2)
        rc, out, _ = self.run_cmd(fake, "--replace")
        self.assertEqual((rc, fake.writes()), (0, []))
        self.assertIn("would delete old screenshot", out)
        fake = self.world(existing=2)
        rc, out, err = self.run_cmd(fake, "--replace", "--apply")
        self.assertEqual(rc, 0, out + err)
        dels = [c[1] for c in fake.of("DELETE")]
        self.assertEqual(len(dels), 2)
        self.assertTrue(all("/v1/appScreenshots/old" in d for d in dels))
        first_post = next(i for i, c in enumerate(fake.calls) if c[0] == "POST")
        self.assertLess(max(i for i, c in enumerate(fake.calls) if c[0] == "DELETE"), first_post)

    def test_bad_screenshots_never_reach_the_network_writes(self):
        with open(os.path.join(self.shots, "6.9in", "03-alpha.png"), "wb") as f:
            f.write(png(1320, 2868, ctype=6))
        fake = self.world()
        rc, out, _ = self.run_cmd(fake, "--apply")
        self.assertEqual(rc, 1)
        self.assertIn("alpha", out)
        self.assertEqual(fake.calls, [])

    def test_preview_upload_uses_preview_set_and_mp4_mime(self):
        mp4 = os.path.join(self.env.dir, "p-886x1920.mp4")
        with open(mp4, "wb") as f:
            f.write(b"\x00\x00\x00\x18ftypmp42" + b"\x00" * 3000)
        saved = asc.check_preview
        asc.check_preview = lambda path, probe=None: ([], [])
        self.addCleanup(setattr, asc, "check_preview", saved)
        fake = self.world()
        os.remove(os.path.join(self.shots, "6.9in", "02-sources.png"))
        os.remove(os.path.join(self.shots, "6.9in", "01-play.png"))
        os.rmdir(os.path.join(self.shots, "6.9in"))
        fake.on("POST", r"^/v1/appPreviewSets$", {"data": {"type": "appPreviewSets", "id": "pset"}}, 201)
        fake.on("POST", r"^/v1/appPreviews$", lambda p, d: {"data": {"type": "appPreviews", "id": "pv1", "attributes": {"uploadOperations": [
            {"method": "PUT", "url": "https://upload.example.invalid/pv", "length": 3012, "offset": 0, "requestHeaders": []}]}}}, 201)
        fake.on("PATCH", r"^/v1/appPreviews/", {"data": {}})
        fake.on("GET", r"^/v1/appPreviews/", {"data": {"attributes": {"assetDeliveryState": {"state": "COMPLETE"}}}})
        rc, out, err = self.env.run(["upload-media", "--version", "1.1", "--screenshots", self.shots, "--preview", mp4, "--preview-type", "IPHONE_67",
                                     "--apply", "--store-dir", self.env.store], fake)
        self.assertEqual(rc, 0, out + err)
        res = [json.loads(c[3])["data"] for c in fake.of("POST") if c[1].endswith("/v1/appPreviews")][0]
        self.assertEqual(res["attributes"]["mimeType"], "video/mp4")
        self.assertEqual(res["relationships"]["appPreviewSet"]["data"], {"type": "appPreviewSets", "id": "pset"})
        commit = [json.loads(c[3]) for c in fake.of("PATCH") if c[1].endswith("/v1/appPreviews/pv1")][0]
        self.assertTrue(commit["data"]["attributes"]["uploaded"])
        self.assertEqual(len(commit["data"]["attributes"]["sourceFileChecksum"]), 32)

    def test_missing_version_asks_for_prepare(self):
        fake = self.world()
        fake.routes.insert(0, ("GET", re.compile(r"^/v1/apps/6838500877/appStoreVersions"), 200, {"data": []}))
        rc, _, err = self.run_cmd(fake, "--apply")
        self.assertEqual(rc, 1)
        self.assertIn("run prepare", err)


class SubmitTests(unittest.TestCase):
    def setUp(self):
        self.env = Env(self)

    def world(self, **kw):
        fake = FakeAsc()
        st = asc.load_store(self.env.store)
        ver = item("appStoreVersions", "v11", versionString="1.1", appStoreState="PREPARE_FOR_SUBMISSION")
        fake.on("GET", r"^/v1/apps/6838500877/appStoreVersions", {"data": [ver]})
        fake.on("GET", r"^/v1/appStoreVersions/v11/build", {"data": item("builds", "b2", version="20", processingState=kw.get("build_state", "VALID"), expired=False)})
        want = asc.wanted_version_localization(st)
        if kw.get("stale"):
            want = dict(want, whatsNew="old")
        fake.on("GET", r"^/v1/appStoreVersions/v11/appStoreVersionLocalizations", {"data": [item("appStoreVersionLocalizations", "l11", locale="en-US", **want)]})
        fake.on("GET", r"appScreenshotSets", {"data": [{"type": "appScreenshotSets", "id": "s", "attributes": {},
                                                          "relationships": {"appScreenshots": {"data": [{"id": "a"}] if not kw.get("no_shots") else []}}}]})
        fake.on("GET", r"reviewSubmissions", {"data": [item("reviewSubmissions", "rs0", state=kw.get("sub_state", "COMPLETE"))]})
        fake.on("POST", r"^/v1/reviewSubmissions$", {"data": {"type": "reviewSubmissions", "id": "rs1"}}, 201)
        fake.on("POST", r"^/v1/reviewSubmissionItems$", {"data": {"type": "reviewSubmissionItems", "id": "i1"}}, 201)
        fake.on("PATCH", r"^/v1/reviewSubmissions/", {"data": {}})
        return fake

    def submit(self, fake, *extra):
        return self.env.run(["submit", "--version", "1.1", "--store-dir", self.env.store, *extra], fake)

    def test_refuses_without_confirm_and_touches_nothing(self):
        fake = self.world()
        rc, _, err = self.submit(fake)
        self.assertEqual(rc, 1)
        self.assertIn("--confirm", err)
        self.assertEqual(fake.calls, [])

    def test_confirm_without_credentials_does_not_matter_for_the_guard(self):
        out = io.StringIO()
        with contextlib.redirect_stderr(out):
            rc = asc.main(["submit", "--version", "1.1"], transport=FakeAsc(), env={})
        self.assertEqual(rc, 1)
        self.assertIn("--confirm", out.getvalue())

    def test_confirm_runs_validate_first(self):
        with open(os.path.join(self.env.store, "en-US", "description.txt"), "w") as f:
            f.write("TODO write this")
        fake = self.world()
        rc, out, _ = self.submit(fake, "--confirm")
        self.assertEqual(rc, 1)
        self.assertIn("FAIL", out)
        self.assertEqual(fake.calls, [])

    def test_submits_in_three_steps(self):
        fake = self.world()
        rc, out, err = self.submit(fake, "--confirm")
        self.assertEqual(rc, 0, out + err)
        kinds = [(c[0], c[1].replace(asc.API, "")) for c in fake.writes()]
        self.assertEqual(kinds, [("POST", "/v1/reviewSubmissions"), ("POST", "/v1/reviewSubmissionItems"), ("PATCH", "/v1/reviewSubmissions/rs1")])
        item_body = json.loads(fake.writes()[1][3])["data"]["relationships"]
        self.assertEqual(item_body["appStoreVersion"]["data"]["id"], "v11")
        self.assertEqual(item_body["reviewSubmission"]["data"]["id"], "rs1")
        self.assertEqual(json.loads(fake.writes()[2][3])["data"]["attributes"], {"submitted": True})

    def test_requires_a_valid_attached_build(self):
        fake = self.world(build_state="PROCESSING")
        rc, _, err = self.submit(fake, "--confirm")
        self.assertEqual(rc, 1)
        self.assertIn("not a VALID build", err)
        self.assertEqual(fake.writes(), [])
        fake = self.world()
        fake.routes.insert(0, ("GET", re.compile(r"^/v1/appStoreVersions/v11/build"), 200, {"data": None}))
        rc, _, err = self.submit(fake, "--confirm")
        self.assertIn("no build is attached", err)

    def test_refuses_stale_text_missing_screenshots_or_a_submission_in_flight(self):
        for kw, word in (({"stale": True}, "behind the files"), ({"no_shots": True}, "no screenshots"), ({"sub_state": "WAITING_FOR_REVIEW"}, "already")):
            fake = self.world(**kw)
            rc, _, err = self.submit(fake, "--confirm")
            self.assertEqual(rc, 1, kw)
            self.assertIn(word, err)
            self.assertEqual(fake.writes(), [])


class CredentialTests(unittest.TestCase):
    def test_environment_wins_then_contact_env_fills_gaps(self):
        d = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, d, True)
        key = os.path.join(d, "k.p8")
        with open(key, "w") as f:
            f.write("x")
        ce = os.path.join(d, "contact.env")
        with open(ce, "w") as f:
            f.write("# c\nASC_KEY_ID='FROMFILE'\nexport ASC_ISSUER_ID=\"ISS-FILE\"\nASC_KEY_FILE=%s\nASC_REVIEW_PHONE=+1555\n" % key)
        c = asc.load_credentials({"ASC_KEY_ID": "FROMENV"}, contact_env=ce)
        self.assertEqual((c["ASC_KEY_ID"], c["ASC_ISSUER_ID"], c["ASC_KEY_FILE"]), ("FROMENV", "ISS-FILE", key))

    def test_missing_names_the_variable_not_a_value(self):
        with self.assertRaises(asc.Fail) as cm:
            asc.load_credentials({}, contact_env="/nonexistent/contact.env")
        self.assertIn("ASC_KEY_ID", str(cm.exception))

    def test_http_errors_carry_codes_not_bodies_or_tokens(self):
        fake = FakeAsc()
        fake.on("GET", r"^/v1/apps", {"errors": [{"code": "FORBIDDEN_ERROR", "title": "Forbidden", "detail": "leaks@example.invalid"}]}, 403)
        api = asc.Api(fake, lambda: "TOKEN123")
        with self.assertRaises(asc.AscError) as cm:
            api.get("/v1/apps/1")
        self.assertIn("HTTP 403", str(cm.exception))
        self.assertNotIn("TOKEN123", str(cm.exception))
        self.assertNotIn("leaks@", str(cm.exception))

    def test_get_retries_on_503_but_posts_do_not(self):
        calls = []

        def transport(m, u, h, d):
            calls.append(m)
            return 503, b"{}"
        api = asc.Api(transport, lambda: "t", apply=True, sleep=lambda s: None, out=io.StringIO())
        with self.assertRaises(asc.AscError):
            api.get("/v1/x")
        self.assertEqual(calls.count("GET"), 3)
        calls.clear()
        with self.assertRaises(asc.AscError):
            api.mutate("POST", "/v1/x", {}, "x")
        self.assertEqual(calls, ["POST"])

    def test_dry_run_api_refuses_every_write(self):
        calls = []
        api = asc.Api(lambda *a: calls.append(a) or (200, b"{}"), lambda: "t", apply=False, out=io.StringIO())
        for m in ("POST", "PATCH", "DELETE"):
            self.assertIsNone(api.mutate(m, "/v1/x", {}, "do " + m))
        self.assertEqual(calls, [])
        self.assertEqual(len(api.planned), 3)


if __name__ == "__main__":
    unittest.main()
