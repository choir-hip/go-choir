#!/usr/bin/env python3
"""App Store Connect release tool for Autoradio 1 (stdlib only; ES256 signing by /usr/bin/openssl).

The twice-a-week release runs these in order (docs/ship/release-workflow.md):

  asc-release.py validate [--store-dir mobile/store] [--media-dir DIR]
  asc-release.py status   [--store-dir mobile/store]
  asc-release.py prepare  --version X.Y [--build N] [--release-type AFTER_APPROVAL|MANUAL] [--dry-run | --apply]
  asc-release.py upload-media --version X.Y --screenshots DIR [--preview FILE.mp4] [--replace] [--dry-run | --apply]
  asc-release.py submit   --version X.Y --confirm

Safety:
  * `prepare` and `upload-media` are dry runs unless `--apply` is given; a dry run makes GET requests only.
  * `submit` refuses without `--confirm`, runs `validate`, checks the attached build and that the stored
    metadata already matches the files, and only then creates the review submission.
  * Credentials come from ASC_KEY_ID, ASC_ISSUER_ID and ASC_KEY_FILE (the .p8 path), falling back to
    ~/.config/choir-ship/contact.env. Keys, tokens, review contacts and demo credentials are never printed.
  * The tests (test_asc_release.py) use a fake transport; nothing there touches the network.

Store files (mobile/store/en-US/): subtitle.txt promotional_text.txt keywords.txt description.txt
whats_new.txt review_notes.txt urls.json. Media layout (mobile/store/media/ output): screenshots/<size>/NN-name.png
and video/autoradio-app-preview-886x1920.mp4.
"""
import argparse
import base64
import hashlib
import json
import os
import re
import shutil
import struct
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

API = "https://api.appstoreconnect.apple.com"
OPENSSL = "/usr/bin/openssl"
CONTACT_ENV = os.path.join("~", ".config", "choir-ship", "contact.env")
LOCALE = "en-US"

# Apple's limits (characters unless noted).
LIMITS = {
    "subtitle": ("chars", 30),
    "promotional_text": ("chars", 170),
    "description": ("chars", 4000),
    "whats_new": ("chars", 4000),
    "keywords": ("bytes", 100),
    "review_notes": ("bytes", 4000),
}
TEXT_FILES = {
    "subtitle": "subtitle.txt",
    "promotional_text": "promotional_text.txt",
    "keywords": "keywords.txt",
    "description": "description.txt",
    "whats_new": "whats_new.txt",
    "review_notes": "review_notes.txt",
}
URL_FIELDS = ("app_id", "bundle_id", "locale", "support_url", "marketing_url", "privacy_policy_url", "copyright")
BANNED = (
    ("android", re.compile(r"android", re.I)),
    ("a price sign ($)", re.compile(r"\$")),
    ("PLACEHOLDER", re.compile(r"PLACEHOLDER", re.I)),
    ("TODO", re.compile(r"\bTODO\b")),
    ("TBD", re.compile(r"\bTBD\b")),
)

# Screenshot size directories -> App Store Connect display types, and the pixel sizes Apple takes for each.
# Confirmed live on App Store Connect v1 for Autoradio 1 (2026-12-21):
#   APP_IPHONE_67 holds 6.9in (1320x2868) and 6.7in, APP_IPHONE_65 holds 6.5in (1242x2688),
#   APP_IPHONE_61 holds 6.3in (1206x2622), APP_IPHONE_58 holds 6.1in (1170x2532) and 5.8in,
#   APP_IPHONE_47 holds 4.7in (750x1334).
DISPLAY_TYPES = {
    "6.9in": "APP_IPHONE_67",
    "6.7in": "APP_IPHONE_67",
    "6.5in": "APP_IPHONE_65",
    "6.3in": "APP_IPHONE_61",
    "6.1in": "APP_IPHONE_58",
    "5.8in": "APP_IPHONE_58",
    "4.7in": "APP_IPHONE_47",
}
DISPLAY_SIZES = {
    "6.9in": {(1320, 2868), (1290, 2796), (1260, 2736)},
    "6.7in": {(1290, 2796), (1284, 2778)},
    "6.5in": {(1242, 2688), (1284, 2778)},
    "6.3in": {(1206, 2622), (1179, 2556)},
    "6.1in": {(1170, 2532), (1179, 2556)},
    "5.8in": {(1125, 2436)},
    "4.7in": {(750, 1334)},
}
PREVIEW_TYPES = ("IPHONE_67", "IPHONE_69")
EDITABLE_STATES = {"PREPARE_FOR_SUBMISSION", "DEVELOPER_REJECTED", "REJECTED", "METADATA_REJECTED", "INVALID_BINARY"}


class AscError(Exception):
    """An App Store Connect or local failure; the message never carries credentials."""


class Fail(Exception):
    """A user-facing refusal (exit code 1)."""


# ---------------------------------------------------------------------------------------------------------------------
# credentials and the JWT


def der_to_raw(der, size=32):
    """Turn an ASN.1 DER ECDSA signature (SEQUENCE of two INTEGERs) into the raw r||s JWS form, `size` bytes each."""
    b = bytes(der)
    if len(b) < 8 or b[0] != 0x30:
        raise AscError("signature is not a DER sequence")
    i = 2
    if b[1] & 0x80:
        n = b[1] & 0x7F
        if n not in (1, 2) or len(b) < 2 + n:
            raise AscError("bad DER length")
        i = 2 + n
        total = int.from_bytes(b[2:i], "big")
    else:
        total = b[1]
    if total != len(b) - i:
        raise AscError("DER length does not match the signature")
    parts = []
    for _ in range(2):
        if i + 2 > len(b) or b[i] != 0x02:
            raise AscError("DER integer expected")
        ln = b[i + 1]
        i += 2
        if ln == 0 or i + ln > len(b):
            raise AscError("bad DER integer")
        v = b[i:i + ln]
        i += ln
        v = v.lstrip(b"\x00")  # drop the sign-padding zero(s)
        if len(v) > size:
            raise AscError("DER integer too long for the curve")
        parts.append(v.rjust(size, b"\x00"))  # restore leading zeros a short integer lost
    if i != len(b):
        raise AscError("trailing bytes after the signature")
    return parts[0] + parts[1]


def b64url(raw):
    return base64.urlsafe_b64encode(raw).rstrip(b"=").decode("ascii")


def openssl_sign(key_file, data):
    exe = OPENSSL if os.path.exists(OPENSSL) else shutil.which("openssl")
    if not exe:
        raise AscError("openssl not found")
    r = subprocess.run([exe, "dgst", "-sha256", "-sign", key_file], input=data, capture_output=True)
    if r.returncode != 0:
        raise AscError("openssl could not sign with the key file (stderr withheld)")
    return r.stdout


def make_jwt(key_id, issuer_id, key_file, now=None, sign=None):
    sign = sign or openssl_sign
    now = int(time.time() if now is None else now)
    header = {"alg": "ES256", "kid": key_id, "typ": "JWT"}
    payload = {"iss": issuer_id, "iat": now, "exp": now + 15 * 60, "aud": "appstoreconnect-v1"}
    signing_input = (b64url(json.dumps(header, separators=(",", ":")).encode()) + "." +
                     b64url(json.dumps(payload, separators=(",", ":")).encode()))
    sig = der_to_raw(sign(key_file, signing_input.encode("ascii")))
    return signing_input + "." + b64url(sig)


def parse_env_file(path):
    out = {}
    try:
        with open(os.path.expanduser(path), encoding="utf-8") as f:
            for line in f:
                line = line.strip()
                if not line or line.startswith("#") or "=" not in line:
                    continue
                if line.startswith("export "):
                    line = line[7:]
                k, v = line.split("=", 1)
                v = v.strip()
                if len(v) >= 2 and v[0] == v[-1] and v[0] in "'\"":
                    v = v[1:-1]
                out[k.strip()] = v
    except OSError:
        pass
    return out


def load_credentials(env=None, contact_env=CONTACT_ENV):
    env = os.environ if env is None else env
    fallback = None
    creds = {}
    for k in ("ASC_KEY_ID", "ASC_ISSUER_ID", "ASC_KEY_FILE"):
        v = env.get(k)
        if not v:
            if fallback is None:
                fallback = parse_env_file(contact_env)
            v = fallback.get(k)
        if not v:
            raise Fail("%s is not set (environment or %s)" % (k, contact_env))
        creds[k] = os.path.expanduser(v)
    if not os.path.isfile(creds["ASC_KEY_FILE"]):
        raise Fail("ASC_KEY_FILE does not name a file")
    return creds


# ---------------------------------------------------------------------------------------------------------------------
# transport and API client


def urllib_transport(method, url, headers, body):
    req = urllib.request.Request(url, data=body, method=method, headers=headers)
    try:
        with urllib.request.urlopen(req, timeout=120) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()
    except urllib.error.URLError as e:
        raise AscError("network error: %s" % getattr(e, "reason", "unknown"))


class Api:
    """JSON:API client. `apply=False` makes every non-GET a recorded no-op that returns None."""

    def __init__(self, transport, token_fn, apply=False, out=None, sleep=time.sleep):
        self.transport = transport
        self.token_fn = token_fn
        self.apply = apply
        self.out = out or sys.stdout
        self.sleep = sleep
        self.planned = []

    def say(self, msg):
        print(msg, file=self.out)

    def _headers(self, extra=None):
        h = {"Authorization": "Bearer " + self.token_fn(), "Accept": "application/json"}
        if extra:
            h.update(extra)
        return h

    def _url(self, path):
        return path if path.startswith("https://") else API + path

    def _request(self, method, path, body=None):
        data = None
        headers = self._headers()
        if body is not None:
            data = json.dumps(body).encode()
            headers["Content-Type"] = "application/json"
        tries = 3 if method == "GET" else 1
        for attempt in range(tries):
            status, raw = self.transport(method, self._url(path), headers, data)
            if status in (429, 500, 502, 503, 504) and attempt + 1 < tries:
                self.sleep(2 * (attempt + 1))
                continue
            break
        parsed = None
        if raw:
            try:
                parsed = json.loads(raw)
            except ValueError:
                parsed = None
        if status >= 400:
            errs = (parsed or {}).get("errors") or []
            detail = "; ".join("%s %s" % (e.get("code", ""), e.get("title", "")) for e in errs[:3]) or "no error body"
            raise AscError("%s %s -> HTTP %d: %s" % (method, path.split("?")[0], status, detail))
        return parsed

    def get(self, path):
        return self._request("GET", path)

    def get_all(self, path, max_pages=5):
        doc = self.get(path)
        data, included = list(doc.get("data") or []), list(doc.get("included") or [])
        pages = 1
        while (doc.get("links") or {}).get("next") and pages < max_pages:
            doc = self.get(doc["links"]["next"])
            data += doc.get("data") or []
            included += doc.get("included") or []
            pages += 1
        return {"data": data, "included": included}

    def mutate(self, method, path, body, why):
        """Do a write, or in a dry run only say what would be written. Returns the parsed response or None."""
        if not self.apply:
            self.planned.append(why)
            self.say("  [dry-run] would %s" % why)
            return None
        self.say("  [apply] %s" % why)
        return self._request(method, path, body)

    def upload_chunks(self, operations, raw):
        """PUT each of Apple's uploadOperations (offset/length slices of the file, with their own headers)."""
        for op in operations:
            hdrs = {h["name"]: h["value"] for h in op.get("requestHeaders", [])}
            chunk = raw[op["offset"]:op["offset"] + op["length"]]
            status, _ = self.transport(op["method"], op["url"], hdrs, chunk)
            if status >= 300:
                raise AscError("chunk upload at offset %d failed (HTTP %d)" % (op["offset"], status))


def make_api(args, transport=None, env=None, apply=False, out=None, sleep=time.sleep):
    creds = load_credentials(env)
    state = {"tok": None, "at": 0}

    def token():
        if not state["tok"] or time.time() - state["at"] > 10 * 60:
            state["tok"] = make_jwt(creds["ASC_KEY_ID"], creds["ASC_ISSUER_ID"], creds["ASC_KEY_FILE"])
            state["at"] = time.time()
        return state["tok"]

    return Api(transport or urllib_transport, token, apply=apply, out=out, sleep=sleep)


# ---------------------------------------------------------------------------------------------------------------------
# store files and validation


def read_text(path):
    with open(path, encoding="utf-8") as f:
        return f.read().rstrip("\n")


def load_store(store_dir, locale=LOCALE):
    d = os.path.join(store_dir, locale)
    store = {"_dir": d, "_missing": []}
    for key, fn in TEXT_FILES.items():
        p = os.path.join(d, fn)
        if os.path.isfile(p):
            store[key] = read_text(p)
        else:
            store[key] = None
            store["_missing"].append(fn)
    p = os.path.join(d, "urls.json")
    store["urls"] = None
    if os.path.isfile(p):
        try:
            with open(p, encoding="utf-8") as f:
                store["urls"] = json.load(f)
        except ValueError:
            store["urls_bad"] = True
    else:
        store["_missing"].append("urls.json")
    return store


def validate_store(store):
    errs = []
    for fn in store["_missing"]:
        errs.append("missing %s" % fn)
    for key, (unit, limit) in LIMITS.items():
        text = store.get(key)
        if text is None:
            continue
        if not text.strip():
            errs.append("%s is empty" % key)
            continue
        n = len(text) if unit == "chars" else len(text.encode("utf-8"))
        if n > limit:
            errs.append("%s is %d %s, limit %d" % (key, n, unit, limit))
    for key in TEXT_FILES:
        text = store.get(key)
        if not text:
            continue
        for label, rx in BANNED:
            if rx.search(text):
                errs.append("%s contains banned %s" % (key, label))
    if store.get("whats_new") and "<" in store["whats_new"]:
        errs.append("whats_new contains '<'")
    if store.get("urls_bad"):
        errs.append("urls.json is not valid JSON")
    urls = store.get("urls")
    if isinstance(urls, dict):
        for f in URL_FIELDS:
            if not isinstance(urls.get(f), str) or not urls[f].strip():
                errs.append("urls.json missing %s" % f)
        for f in ("support_url", "marketing_url", "privacy_policy_url"):
            v = urls.get(f)
            if isinstance(v, str) and v and not v.startswith("https://"):
                errs.append("urls.json %s is not https" % f)
        for label, rx in BANNED:
            if rx.search(json.dumps(urls)):
                errs.append("urls.json contains banned %s" % label)
    elif urls is not None:
        errs.append("urls.json must be an object")
    return errs


def png_info(data):
    """(width, height, has_alpha) from PNG bytes, by reading chunks; no decoding of pixels."""
    if data[:8] != b"\x89PNG\r\n\x1a\n":
        raise AscError("not a PNG")
    pos, width, height, ctype, trns = 8, None, None, None, False
    while pos + 8 <= len(data):
        ln, typ = struct.unpack(">I4s", data[pos:pos + 8])
        body = data[pos + 8:pos + 8 + ln]
        if typ == b"IHDR":
            width, height, _depth, ctype = struct.unpack(">IIBB", body[:10])
        elif typ == b"tRNS":
            trns = True
        elif typ == b"IDAT":
            break
        pos += 12 + ln
    if width is None:
        raise AscError("PNG has no IHDR")
    return width, height, ctype in (4, 6) or trns


def check_png(path, size_key):
    errs = []
    try:
        with open(path, "rb") as f:
            w, h, alpha = png_info(f.read())
    except (OSError, AscError) as e:
        return ["%s: %s" % (os.path.basename(path), e)]
    ok = DISPLAY_SIZES.get(size_key)
    if ok and (w, h) not in ok:
        errs.append("%s: %dx%d is not a %s size (%s)" % (os.path.basename(path), w, h, size_key,
                                                          ", ".join("%dx%d" % s for s in sorted(ok))))
    if alpha:
        errs.append("%s: has an alpha channel (App Store Connect refuses it)" % os.path.basename(path))
    return errs


def screenshot_dirs(root):
    """{size_key: [files]} for <root>/<size>/*.png (or <root>/screenshots/<size>)."""
    base = os.path.join(root, "screenshots") if os.path.isdir(os.path.join(root, "screenshots")) else root
    out = {}
    for name in sorted(os.listdir(base)):
        p = os.path.join(base, name)
        if os.path.isdir(p) and name in DISPLAY_TYPES:
            files = sorted(os.path.join(p, f) for f in os.listdir(p) if f.lower().endswith((".png", ".jpg", ".jpeg")))
            if files:
                out[name] = files
    return out


def check_preview(path, probe=None):
    """Spec check of an App Preview mp4 with ffprobe. Returns (errors, notes)."""
    exe = probe or shutil.which("ffprobe")
    if not exe:
        return [], ["ffprobe not found: preview %s not checked" % os.path.basename(path)]
    r = subprocess.run([exe, "-v", "error", "-show_streams", "-show_format", "-of", "json", path], capture_output=True, text=True)
    if r.returncode != 0:
        return ["%s: ffprobe could not read it" % os.path.basename(path)], []
    return preview_errors(json.loads(r.stdout), os.path.basename(path)), []


def preview_errors(info, name="preview"):
    errs = []
    v = next((s for s in info.get("streams", []) if s.get("codec_type") == "video"), None)
    a = next((s for s in info.get("streams", []) if s.get("codec_type") == "audio"), None)
    if not v:
        return ["%s: no video stream" % name]
    if (v.get("width"), v.get("height")) != (886, 1920):
        errs.append("%s: %sx%s, want 886x1920" % (name, v.get("width"), v.get("height")))
    if v.get("codec_name") != "h264":
        errs.append("%s: video codec %s, want h264" % (name, v.get("codec_name")))
    try:
        num, den = (v.get("r_frame_rate") or "0/1").split("/")
        fps = float(num) / float(den)
    except (ValueError, ZeroDivisionError):
        fps = 0
    if fps > 30.001 or fps <= 0:
        errs.append("%s: %.2f fps, want 30 or less" % (name, fps))
    if not a:
        errs.append("%s: no audio stream (stereo AAC wanted)" % name)
    else:
        if a.get("codec_name") != "aac":
            errs.append("%s: audio codec %s, want aac" % (name, a.get("codec_name")))
        if int(a.get("channels") or 0) != 2:
            errs.append("%s: %s audio channels, want stereo" % (name, a.get("channels")))
    try:
        dur = float((info.get("format") or {}).get("duration") or v.get("duration"))
    except (TypeError, ValueError):
        dur = 0
    if not 15 <= dur <= 30:
        errs.append("%s: %.1f s long, want 15 to 30 s" % (name, dur))
    return errs


def find_previews(media_dir):
    for sub in ("video", ""):
        d = os.path.join(media_dir, sub)
        if os.path.isdir(d):
            for f in sorted(os.listdir(d)):
                if f.endswith(".mp4") and "886x1920" in f:
                    yield os.path.join(d, f)


def validate_media(media_dir, probe=None):
    errs, notes = [], []
    if not os.path.isdir(media_dir):
        return ["media dir %s does not exist" % media_dir], notes
    shots = screenshot_dirs(media_dir)
    if not shots:
        errs.append("no screenshots under %s/<size>/ (sizes: %s)" % (media_dir, ", ".join(DISPLAY_TYPES)))
    for size_key, files in shots.items():
        if len(files) > 10:
            errs.append("%s: %d screenshots, Apple takes 10 at most" % (size_key, len(files)))
        for f in files:
            errs += check_png(f, size_key)
    for p in find_previews(media_dir):
        e, n = check_preview(p, probe)
        errs += e
        notes += n
    return errs, notes


def cmd_validate(args, **_):
    store = load_store(args.store_dir)
    errs = validate_store(store)
    notes = []
    if args.media_dir:
        e, notes = validate_media(args.media_dir)
        errs += e
    for n in notes:
        print("note: " + n)
    if errs:
        for e in errs:
            print("FAIL: " + e)
        raise Fail("%d validation failure(s)" % len(errs))
    print("validate: ok (%s%s)" % (store["_dir"], ", media " + args.media_dir if args.media_dir else ""))
    return 0


# ---------------------------------------------------------------------------------------------------------------------
# reading App Store Connect


def app_id_of(store):
    urls = store.get("urls") or {}
    if not urls.get("app_id"):
        raise Fail("urls.json has no app_id")
    return urls["app_id"]


def q(v):
    return urllib.parse.quote(str(v), safe="")


def find_version(api, app_id, version):
    d = api.get("/v1/apps/%s/appStoreVersions?filter[platform]=IOS&filter[versionString]=%s&limit=5" % (app_id, q(version)))["data"]
    return d[0] if d else None


def select_build(builds, version, build_number=None):
    """Pick a build from a /v1/builds response ({data, included}). A given number must be VALID and not expired;
    otherwise the newest VALID build whose pre-release version is `version`."""
    pre = {i["id"]: i["attributes"].get("version") for i in builds.get("included", []) if i.get("type") == "preReleaseVersions"}
    best = None
    for b in builds.get("data", []):
        at = b.get("attributes", {})
        pid = (((b.get("relationships") or {}).get("preReleaseVersion") or {}).get("data") or {}).get("id")
        if pre.get(pid) != version or at.get("processingState") != "VALID" or at.get("expired"):
            continue
        if build_number is not None:
            if str(at.get("version")) == str(build_number):
                return b
            continue
        if best is None or (at.get("uploadedDate") or "") > (best["attributes"].get("uploadedDate") or ""):
            best = b
    if build_number is not None:
        return None
    return best


def get_builds(api, app_id):
    return api.get_all("/v1/builds?filter[app]=%s&include=preReleaseVersion&sort=-uploadedDate&limit=50" % app_id)


def redact_detail(d):
    at = (d or {}).get("attributes") or {}
    return {"notes_chars": len(at.get("notes") or ""), "has_contact": bool(at.get("contactEmail") or at.get("contactPhone")),
            "has_demo_account": bool(at.get("demoAccountName")), "demo_required": at.get("demoAccountRequired")}


def cmd_status(args, api=None, **_):
    store = load_store(args.store_dir)
    app = app_id_of(store)
    vs = api.get("/v1/apps/%s/appStoreVersions?filter[platform]=IOS&limit=10" % app)["data"]
    print("app %s versions:" % app)
    for v in vs:
        at = v["attributes"]
        print("  %-8s %-26s release=%s" % (at.get("versionString"), at.get("appStoreState") or at.get("appVersionState"), at.get("releaseType")))
    builds = get_builds(api, app)
    pre = {i["id"]: i["attributes"].get("version") for i in builds["included"] if i.get("type") == "preReleaseVersions"}
    print("recent builds:")
    for b in builds["data"][:6]:
        at = b["attributes"]
        pid = (((b.get("relationships") or {}).get("preReleaseVersion") or {}).get("data") or {}).get("id")
        print("  %s (%s) %s%s" % (pre.get(pid, "?"), at.get("version"), at.get("processingState"), " expired" if at.get("expired") else ""))
    for v in vs[:3]:
        at = v["attributes"]
        print("version %s:" % at.get("versionString"))
        b = api.get("/v1/appStoreVersions/%s/build" % v["id"]).get("data")
        print("  attached build: %s" % (("%s %s" % (b["attributes"].get("version"), b["attributes"].get("processingState"))) if b else "none"))
        det = api.get("/v1/appStoreVersions/%s/appStoreReviewDetail" % v["id"]).get("data")
        print("  review detail: %s" % (json.dumps(redact_detail(det)) if det else "none"))
        for loc in api.get("/v1/appStoreVersions/%s/appStoreVersionLocalizations" % v["id"])["data"]:
            la = loc["attributes"]
            print("  %s: description %d chars, whatsNew %d chars, keywords %d bytes" % (
                la.get("locale"), len(la.get("description") or ""), len(la.get("whatsNew") or ""), len((la.get("keywords") or "").encode())))
            sets = api.get("/v1/appStoreVersionLocalizations/%s/appScreenshotSets?include=appScreenshots" % loc["id"])
            for s in sets["data"]:
                n = len(((s.get("relationships") or {}).get("appScreenshots") or {}).get("data") or [])
                print("    screenshots %s: %d" % (s["attributes"].get("screenshotDisplayType"), n))
            pv = api.get("/v1/appStoreVersionLocalizations/%s/appPreviewSets?include=appPreviews" % loc["id"])
            for s in pv["data"]:
                n = len(((s.get("relationships") or {}).get("appPreviews") or {}).get("data") or [])
                print("    previews %s: %d" % (s["attributes"].get("previewType"), n))
    subs = api.get("/v1/apps/%s/reviewSubmissions?filter[platform]=IOS&limit=5" % app)["data"]
    print("review submissions: %s" % (", ".join(s["attributes"].get("state", "?") for s in subs) or "none"))
    return 0


# ---------------------------------------------------------------------------------------------------------------------
# prepare


def diff_attrs(current, wanted):
    """{field: new} for every wanted field that differs from the stored one."""
    return {k: v for k, v in wanted.items() if (current.get(k) or "") != v}


def wanted_version_localization(store):
    u = store["urls"]
    return {"description": store["description"], "keywords": store["keywords"], "promotionalText": store["promotional_text"],
            "supportUrl": u["support_url"], "marketingUrl": u["marketing_url"], "whatsNew": store["whats_new"]}


def wanted_info_localization(store):
    return {"subtitle": store["subtitle"], "privacyPolicyUrl": store["urls"]["privacy_policy_url"]}


def describe_diff(changes):
    return ", ".join("%s(%d)" % (k, len(v)) for k, v in changes.items())


def patch_or_none(api, kind, rid, changes, label):
    if not changes:
        api.say("  %s: up to date" % label)
        return 0
    api.mutate("PATCH", "/v1/%s/%s" % (kind, rid), {"data": {"type": kind, "id": rid, "attributes": changes}},
               "PATCH %s %s: %s" % (kind, label, describe_diff(changes)))
    return 1


def sync_version_localization(api, store, version_id):
    locs = api.get("/v1/appStoreVersions/%s/appStoreVersionLocalizations" % version_id)["data"]
    cur = next((l for l in locs if l["attributes"].get("locale") == store["urls"]["locale"]), None)
    want = wanted_version_localization(store)
    if cur is None:
        api.mutate("POST", "/v1/appStoreVersionLocalizations", {"data": {
            "type": "appStoreVersionLocalizations", "attributes": dict(want, locale=store["urls"]["locale"]),
            "relationships": {"appStoreVersion": {"data": {"type": "appStoreVersions", "id": version_id}}}}},
            "POST appStoreVersionLocalizations %s: %s" % (store["urls"]["locale"], describe_diff(want)))
        return 1
    return patch_or_none(api, "appStoreVersionLocalizations", cur["id"], diff_attrs(cur["attributes"], want), "version localization")


def sync_info_localization(api, store, app_id):
    infos = api.get("/v1/apps/%s/appInfos" % app_id)["data"]
    info = next((i for i in infos if (i["attributes"].get("appStoreState") or i["attributes"].get("state")) in EDITABLE_STATES), None) or (infos[0] if infos else None)
    if not info:
        raise Fail("the app has no appInfo")
    locs = api.get("/v1/appInfos/%s/appInfoLocalizations" % info["id"])["data"]
    cur = next((l for l in locs if l["attributes"].get("locale") == store["urls"]["locale"]), None)
    want = wanted_info_localization(store)
    if cur is None:
        api.mutate("POST", "/v1/appInfoLocalizations", {"data": {
            "type": "appInfoLocalizations", "attributes": dict(want, locale=store["urls"]["locale"]),
            "relationships": {"appInfo": {"data": {"type": "appInfos", "id": info["id"]}}}}},
            "POST appInfoLocalizations: %s" % describe_diff(want))
        return 1
    return patch_or_none(api, "appInfoLocalizations", cur["id"], diff_attrs(cur["attributes"], want), "app info localization")


def sync_review_detail(api, store, version_id, other_version_ids):
    """Set the notes. An existing detail keeps its contact and demo fields (only `notes` is sent). A version with none
    gets one that carries the contact and demo fields of the newest earlier version that has one (never printed)."""
    det = api.get("/v1/appStoreVersions/%s/appStoreReviewDetail" % version_id).get("data") if version_id else None
    notes = store["review_notes"]
    if det:
        return patch_or_none(api, "appStoreReviewDetails", det["id"], diff_attrs(det["attributes"], {"notes": notes}), "review notes")
    attrs = {"notes": notes}
    copied = False
    for vid in other_version_ids:
        prev = api.get("/v1/appStoreVersions/%s/appStoreReviewDetail" % vid).get("data")
        if prev:
            for k in ("contactFirstName", "contactLastName", "contactPhone", "contactEmail", "demoAccountName", "demoAccountPassword", "demoAccountRequired"):
                if prev["attributes"].get(k) not in (None, ""):
                    attrs[k] = prev["attributes"][k]
            copied = True
            break
    api.mutate("POST", "/v1/appStoreReviewDetails", {"data": {
        "type": "appStoreReviewDetails", "attributes": attrs,
        "relationships": {"appStoreVersion": {"data": {"type": "appStoreVersions", "id": version_id or "NEW"}}}}},
        "POST appStoreReviewDetails (notes%s)" % (" + contact and demo fields copied from an earlier version" if copied else "; contact and demo fields are not set, add them in App Store Connect"))
    return 1


def cmd_prepare(args, api=None, **_):
    store = load_store(args.store_dir)
    errs = validate_store(store)
    if errs:
        for e in errs:
            print("FAIL: " + e)
        raise Fail("store files do not validate; fix them first")
    app = app_id_of(store)
    api.say("prepare %s (%s)" % (args.version, "APPLY" if api.apply else "dry run: no writes"))
    versions = api.get("/v1/apps/%s/appStoreVersions?filter[platform]=IOS&limit=20" % app)["data"]
    ver = next((v for v in versions if v["attributes"].get("versionString") == args.version), None)
    changed = 0
    version_id = None
    if ver is None:
        attrs = {"platform": "IOS", "versionString": args.version, "releaseType": args.release_type or "AFTER_APPROVAL",
                 "copyright": store["urls"]["copyright"]}
        resp = api.mutate("POST", "/v1/appStoreVersions", {"data": {
            "type": "appStoreVersions", "attributes": attrs,
            "relationships": {"app": {"data": {"type": "apps", "id": app}}}}},
            "POST appStoreVersions %s (releaseType %s)" % (args.version, attrs["releaseType"]))
        changed += 1
        version_id = ((resp or {}).get("data") or {}).get("id")
    else:
        state = ver["attributes"].get("appStoreState") or ver["attributes"].get("appVersionState")
        if state not in EDITABLE_STATES:
            raise Fail("version %s is %s, not editable" % (args.version, state))
        version_id = ver["id"]
        want = {"copyright": store["urls"]["copyright"]}
        if args.release_type:
            want["releaseType"] = args.release_type
        changed += patch_or_none(api, "appStoreVersions", version_id, diff_attrs(ver["attributes"], want), "version attributes")
    others = [v["id"] for v in versions if v["id"] != version_id]
    if version_id:
        changed += sync_version_localization(api, store, version_id)
    else:
        api.say("  [dry-run] would write the version localization, build and review notes once the version exists")
    changed += sync_info_localization(api, store, app)
    # the build
    builds = get_builds(api, app)
    build = select_build(builds, args.version, args.build)
    if build is None:
        raise Fail("no VALID build %s for version %s (upload one with upload-store.sh and wait for processing)" % (
            "number " + str(args.build) if args.build else "", args.version))
    bn = build["attributes"].get("version")
    api.say("  build: %s (%s)" % (bn, build["attributes"].get("processingState")))
    attached = api.get("/v1/appStoreVersions/%s/build" % version_id).get("data") if version_id else None
    if attached and attached["id"] == build["id"]:
        api.say("  build: already attached")
    else:
        api.mutate("PATCH", "/v1/appStoreVersions/%s/relationships/build" % (version_id or "NEW"),
                   {"data": {"type": "builds", "id": build["id"]}}, "attach build %s" % bn)
        changed += 1
    changed += sync_review_detail(api, store, version_id, others)
    if api.apply:
        api.say("prepare: %d change(s) applied" % changed)
    else:
        api.say("prepare: dry run, %d change(s) planned; rerun with --apply to make them" % changed)
    return 0


# ---------------------------------------------------------------------------------------------------------------------
# upload-media


def md5_hex(raw):
    return hashlib.md5(raw).hexdigest()


def reserve_and_commit(api, kind, set_kind, set_id, attrs, raw, label, poll=True):
    """Apple's three steps for a screenshot (kind appScreenshots) or a preview (appPreviews): reserve, PUT, commit."""
    resp = api.mutate("POST", "/v1/%s" % kind, {"data": {
        "type": kind, "attributes": dict(attrs, fileSize=len(raw)),
        "relationships": {set_kind: {"data": {"type": set_kind + "s", "id": set_id}}}}},
        "reserve %s %s (%d bytes)" % (kind, label, len(raw)))
    if resp is None:
        return None
    asset = resp["data"]
    ops = asset["attributes"].get("uploadOperations") or []
    if not ops:
        raise AscError("no uploadOperations for %s" % label)
    api.upload_chunks(ops, raw)
    body = {"data": {"type": kind, "id": asset["id"], "attributes": {"uploaded": True, "sourceFileChecksum": md5_hex(raw)}}}
    api._request("PATCH", "/v1/%s/%s" % (kind, asset["id"]), body)
    api.say("  [apply] committed %s %s (%d chunk(s), md5 sent)" % (kind, label, len(ops)))
    if poll:
        for _ in range(15):
            st = api.get("/v1/%s/%s" % (kind, asset["id"]))["data"]["attributes"]
            state = (st.get("assetDeliveryState") or {}).get("state")
            if state == "COMPLETE":
                break
            if state == "FAILED":
                raise AscError("Apple failed to process %s %s" % (kind, label))
            api.sleep(2)
    return asset["id"]


def preview_mime(path):
    return "video/mp4" if path.lower().endswith(".mp4") else "video/quicktime"


def cmd_upload_media(args, api=None, **_):
    store = load_store(args.store_dir)
    app = app_id_of(store)
    shots = screenshot_dirs(args.screenshots)
    if not shots and not args.preview:
        raise Fail("no screenshots under %s and no --preview" % args.screenshots)
    errs = []
    seen_dtypes = {}
    for size_key, files in shots.items():
        dtype = DISPLAY_TYPES[size_key]
        if dtype in seen_dtypes:
            errs.append("%s and %s both map to %s; keep one folder per display type" % (seen_dtypes[dtype], size_key, dtype))
        seen_dtypes[dtype] = size_key
        if len(files) > 10:
            errs.append("%s: %d screenshots, 10 at most" % (size_key, len(files)))
        for f in files:
            errs += check_png(f, size_key)
    if args.preview:
        if args.preview_type not in PREVIEW_TYPES:
            errs.append("--preview-type must be one of %s" % ", ".join(PREVIEW_TYPES))
        if not os.path.isfile(args.preview):
            errs.append("preview file does not exist")
        else:
            e, notes = check_preview(args.preview)
            errs += e
            for n in notes:
                print("note: " + n)
    if errs:
        for e in errs:
            print("FAIL: " + e)
        raise Fail("media does not validate")
    ver = find_version(api, app, args.version)
    if ver is None:
        raise Fail("version %s does not exist yet; run prepare --apply first" % args.version)
    locs = api.get("/v1/appStoreVersions/%s/appStoreVersionLocalizations" % ver["id"])["data"]
    loc = next((l for l in locs if l["attributes"].get("locale") == store["urls"]["locale"]), None)
    if loc is None:
        raise Fail("no %s localization on version %s; run prepare --apply first" % (store["urls"]["locale"], args.version))
    api.say("upload-media %s (%s)" % (args.version, "APPLY" if api.apply else "dry run: no writes"))
    sets = api.get("/v1/appStoreVersionLocalizations/%s/appScreenshotSets?include=appScreenshots" % loc["id"])
    by_type = {s["attributes"]["screenshotDisplayType"]: s for s in sets["data"]}
    for size_key, files in shots.items():
        dtype = DISPLAY_TYPES[size_key]
        s = by_type.get(dtype)
        existing = []
        if s:
            existing = [x["id"] for x in ((s.get("relationships") or {}).get("appScreenshots") or {}).get("data") or []]
        if existing and not args.replace:
            raise Fail("%s already holds %d screenshot(s); pass --replace to swap them" % (dtype, len(existing)))
        set_id = s["id"] if s else None
        if set_id is None:
            resp = api.mutate("POST", "/v1/appScreenshotSets", {"data": {
                "type": "appScreenshotSets", "attributes": {"screenshotDisplayType": dtype},
                "relationships": {"appStoreVersionLocalization": {"data": {"type": "appStoreVersionLocalizations", "id": loc["id"]}}}}},
                "create screenshot set %s" % dtype)
            set_id = ((resp or {}).get("data") or {}).get("id")
        for sid in existing:
            api.mutate("DELETE", "/v1/appScreenshots/%s" % sid, None, "delete old screenshot in %s" % dtype)
        for f in files:
            with open(f, "rb") as fh:
                raw = fh.read()
            reserve_and_commit(api, "appScreenshots", "appScreenshotSet", set_id or "NEW", {"fileName": os.path.basename(f)}, raw,
                               "%s/%s" % (dtype, os.path.basename(f)))
    if args.preview:
        ps = api.get("/v1/appStoreVersionLocalizations/%s/appPreviewSets?include=appPreviews" % loc["id"])
        cur = next((s for s in ps["data"] if s["attributes"].get("previewType") == args.preview_type), None)
        existing = [x["id"] for x in (((cur or {}).get("relationships") or {}).get("appPreviews") or {}).get("data") or []]
        if existing and not args.replace:
            raise Fail("%s already holds %d preview(s); pass --replace to swap them" % (args.preview_type, len(existing)))
        set_id = cur["id"] if cur else None
        if set_id is None:
            resp = api.mutate("POST", "/v1/appPreviewSets", {"data": {
                "type": "appPreviewSets", "attributes": {"previewType": args.preview_type},
                "relationships": {"appStoreVersionLocalization": {"data": {"type": "appStoreVersionLocalizations", "id": loc["id"]}}}}},
                "create preview set %s" % args.preview_type)
            set_id = ((resp or {}).get("data") or {}).get("id")
        for pid in existing:
            api.mutate("DELETE", "/v1/appPreviews/%s" % pid, None, "delete old preview in %s" % args.preview_type)
        with open(args.preview, "rb") as fh:
            raw = fh.read()
        pid = reserve_and_commit(api, "appPreviews", "appPreviewSet", set_id or "NEW",
                                 {"fileName": os.path.basename(args.preview), "mimeType": preview_mime(args.preview)}, raw,
                                 os.path.basename(args.preview))
        if pid and args.poster_time is not None:
            api.mutate("PATCH", "/v1/appPreviews/%s" % pid, {"data": {"type": "appPreviews", "id": pid, "attributes": {
                "previewFrameTimeCode": "00:00:%02d:00" % int(args.poster_time)}}}, "set preview poster frame at %ds" % int(args.poster_time))
    if not api.apply:
        api.say("upload-media: dry run, %d write(s) planned; rerun with --apply" % len(api.planned))
    return 0


# ---------------------------------------------------------------------------------------------------------------------
# submit


def cmd_submit(args, api=None, **_):
    if not args.confirm:
        raise Fail("submit sends the version to App Review; pass --confirm to do it")
    cmd_validate(argparse.Namespace(store_dir=args.store_dir, media_dir=None))
    store = load_store(args.store_dir)
    app = app_id_of(store)
    ver = find_version(api, app, args.version)
    if ver is None:
        raise Fail("version %s does not exist" % args.version)
    state = ver["attributes"].get("appStoreState") or ver["attributes"].get("appVersionState")
    if state not in EDITABLE_STATES:
        raise Fail("version %s is %s, not submittable" % (args.version, state))
    build = api.get("/v1/appStoreVersions/%s/build" % ver["id"]).get("data")
    if not build:
        raise Fail("no build is attached to version %s; run prepare --apply" % args.version)
    if build["attributes"].get("processingState") != "VALID" or build["attributes"].get("expired"):
        raise Fail("the attached build is %s%s, not a VALID build" % (build["attributes"].get("processingState"), " and expired" if build["attributes"].get("expired") else ""))
    locs = api.get("/v1/appStoreVersions/%s/appStoreVersionLocalizations" % ver["id"])["data"]
    loc = next((l for l in locs if l["attributes"].get("locale") == store["urls"]["locale"]), None)
    if loc is None:
        raise Fail("no localization on the version; run prepare --apply")
    stale = diff_attrs(loc["attributes"], wanted_version_localization(store))
    if stale:
        raise Fail("App Store Connect text is behind the files (%s); run prepare --apply" % ", ".join(stale))
    sets = api.get("/v1/appStoreVersionLocalizations/%s/appScreenshotSets?include=appScreenshots" % loc["id"])["data"]
    if not any(((s.get("relationships") or {}).get("appScreenshots") or {}).get("data") for s in sets):
        raise Fail("the version has no screenshots; run upload-media --apply")
    subs = api.get("/v1/apps/%s/reviewSubmissions?filter[platform]=IOS&limit=10" % app)["data"]
    busy = [s for s in subs if s["attributes"].get("state") in ("WAITING_FOR_REVIEW", "IN_REVIEW")]
    if busy:
        raise Fail("a review submission is already %s" % busy[0]["attributes"]["state"])
    sub = next((s for s in subs if s["attributes"].get("state") == "READY_FOR_REVIEW"), None)
    if sub is None:
        sub = api._request("POST", "/v1/reviewSubmissions", {"data": {
            "type": "reviewSubmissions", "attributes": {"platform": "IOS"},
            "relationships": {"app": {"data": {"type": "apps", "id": app}}}}})["data"]
    api._request("POST", "/v1/reviewSubmissionItems", {"data": {
        "type": "reviewSubmissionItems",
        "relationships": {"reviewSubmission": {"data": {"type": "reviewSubmissions", "id": sub["id"]}},
                          "appStoreVersion": {"data": {"type": "appStoreVersions", "id": ver["id"]}}}}})
    api._request("PATCH", "/v1/reviewSubmissions/%s" % sub["id"], {"data": {
        "type": "reviewSubmissions", "id": sub["id"], "attributes": {"submitted": True}}})
    print("submit: version %s (build %s) sent to App Review" % (args.version, build["attributes"].get("version")))
    return 0


# ---------------------------------------------------------------------------------------------------------------------
# CLI


def build_parser():
    ap = argparse.ArgumentParser(prog="asc-release.py", description=__doc__.split("\n")[0])
    sub = ap.add_subparsers(dest="cmd", required=True)

    def common(p):
        p.add_argument("--store-dir", default="mobile/store")

    p = sub.add_parser("validate")
    common(p)
    p.add_argument("--media-dir")
    p = sub.add_parser("status")
    common(p)
    p = sub.add_parser("prepare")
    common(p)
    p.add_argument("--version", required=True)
    p.add_argument("--build")
    p.add_argument("--release-type", choices=("AFTER_APPROVAL", "MANUAL"))
    g = p.add_mutually_exclusive_group()
    g.add_argument("--dry-run", action="store_true")
    g.add_argument("--apply", action="store_true")
    p = sub.add_parser("upload-media")
    common(p)
    p.add_argument("--version", required=True)
    p.add_argument("--screenshots", required=True)
    p.add_argument("--preview")
    p.add_argument("--preview-type", default="IPHONE_67", choices=PREVIEW_TYPES)
    p.add_argument("--poster-time", type=int)
    p.add_argument("--replace", action="store_true")
    g = p.add_mutually_exclusive_group()
    g.add_argument("--dry-run", action="store_true")
    g.add_argument("--apply", action="store_true")
    p = sub.add_parser("submit")
    common(p)
    p.add_argument("--version", required=True)
    p.add_argument("--confirm", action="store_true")
    return ap


COMMANDS = {"validate": cmd_validate, "status": cmd_status, "prepare": cmd_prepare, "upload-media": cmd_upload_media, "submit": cmd_submit}


def main(argv=None, transport=None, env=None, out=None, sleep=time.sleep):
    args = build_parser().parse_args(argv)
    try:
        if args.cmd == "validate":
            return cmd_validate(args)
        if args.cmd == "submit" and not args.confirm:
            raise Fail("submit sends the version to App Review; pass --confirm to do it")
        api = make_api(args, transport=transport, env=env, apply=bool(getattr(args, "apply", False) or args.cmd == "submit"), out=out, sleep=sleep)
        return COMMANDS[args.cmd](args, api=api)
    except Fail as e:
        print("asc-release: %s" % e, file=sys.stderr)
        return 1
    except AscError as e:
        print("asc-release: %s" % e, file=sys.stderr)
        return 3


if __name__ == "__main__":
    sys.exit(main())
