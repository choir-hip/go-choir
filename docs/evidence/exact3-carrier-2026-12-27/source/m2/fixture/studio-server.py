import json
import os
import pathlib
import sys
import threading
import time
import mimetypes
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlparse, parse_qs

STATE_DIR = pathlib.Path(os.environ["STUDIO_DIR"])
STATIC_DIR = pathlib.Path(os.environ["STUDIO_STATIC"]) if os.environ.get("STUDIO_STATIC") else None
LOCK = threading.Lock()
AUTHOR = "fixture-author"
DEFAULT_DOC = {
    "title": "Port closure",
    "lede": "How much cargo waits if a port closes? Illustrative data.",
    "caption": "The original route treats every arrival as waiting. The bounded plot below is one interactive figure.",
    "chartFirst": False,
    "compact": False,
}


def paths():
    STATE_DIR.mkdir(parents=True, exist_ok=True)
    return (
        STATE_DIR / "upstream.json",
        STATE_DIR / "branches.json",
        STATE_DIR / "proposals.json",
        STATE_DIR / "article.bin",
    )


def load(p, default):
    return json.loads(p.read_text()) if p.exists() else default


def save(p, value):
    tmp = p.with_suffix(p.suffix + ".tmp")
    tmp.write_text(json.dumps(value, separators=(",", ":")))
    tmp.replace(p)


def ensure_state():
    upstream, branches, proposals, art = paths()
    if not upstream.exists():
        save(upstream, {"version": 1, "doc": DEFAULT_DOC})
    if not branches.exists():
        save(branches, {})
    if not proposals.exists():
        save(proposals, [])
    if not art.exists():
        src = pathlib.Path(__file__).resolve().parent / "flow-correction.bin"
        # Overwritten by the harness with article B; only a fallback for manual use.
        if src.exists():
            art.write_bytes(src.read_bytes())


def state_for(client):
    upstream, branches, proposals, _ = paths()
    u = load(upstream, {"version": 1, "doc": DEFAULT_DOC})
    b = load(branches, {}).get(client)
    props = [p for p in load(proposals, []) if p.get("owner") == client]
    return {
        "client": client,
        "upstream": u,
        "branch": b,
        "proposal": props[-1] if props else None,
    }


def valid_doc(doc):
    if not isinstance(doc, dict):
        return None
    out = {}
    for k in ("title", "lede", "caption"):
        v = doc.get(k)
        if not isinstance(v, str) or len(v) > 4000:
            return None
        out[k] = v
    for k in ("chartFirst", "compact"):
        v = doc.get(k)
        if not isinstance(v, bool):
            return None
        out[k] = v
    return out


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.0"

    def log_message(self, *args):
        pass

    def cors(self):
        self.send_header("Access-Control-Allow-Origin", "*")
        self.send_header("Access-Control-Allow-Headers", "Content-Type, X-Studio-Author")
        self.send_header("Access-Control-Allow-Methods", "GET, POST, OPTIONS")

    def reply(self, status, obj):
        body = json.dumps(obj, separators=(",", ":")).encode()
        self.send_response(status)
        self.cors()
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(body)

    def body(self):
        n = int(self.headers.get("Content-Length", "0"))
        raw = self.rfile.read(n) if n else b"{}"
        try:
            return json.loads(raw)
        except Exception:
            return None

    def do_OPTIONS(self):
        self.send_response(204)
        self.cors()
        self.send_header("Content-Length", "0")
        self.end_headers()

    def do_GET(self):
        u = urlparse(self.path)
        if u.path == "/health":
            self.reply(200, {"ok": True})
            return
        if u.path == "/frame":
            _, _, _, art = paths()
            if not art.exists():
                self.reply(404, {"error": "no_frame"})
                return
            data = art.read_bytes()
            print(f"GET /frame bytes={len(data)} sha={__import__('hashlib').sha256(data).hexdigest()[:12]}", flush=True)
            self.send_response(200)
            self.cors()
            self.send_header("Content-Type", "application/octet-stream")
            self.send_header("Content-Length", str(len(data)))
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            self.wfile.write(data)
            return
        if u.path == "/studio/state":
            client = parse_qs(u.query).get("client", ["unknown"])[0]
            with LOCK:
                st = state_for(client)
            print(f"GET state client={client} upstream={st['upstream']['version']} branch={st['branch']['baseVersion'] if st['branch'] else 0}", flush=True)
            self.reply(200, st)
            return
        if STATIC_DIR is not None:
            rel = u.path.lstrip("/") or "index.html"
            if ".." in rel:
                self.reply(404, {"error": "not_found"})
                return
            p = STATIC_DIR / rel
            if not p.is_file():
                p = STATIC_DIR / "index.html"
            if p.is_file():
                data = p.read_bytes()
                ctype = mimetypes.guess_type(str(p))[0] or "application/octet-stream"
                self.send_response(200)
                self.cors()
                self.send_header("Content-Type", ctype)
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data)
                return
        self.reply(404, {"error": "not_found"})

    def do_POST(self):
        u = urlparse(self.path)
        body = self.body()
        if body is None:
            self.reply(400, {"error": "bad_json"})
            return
        if u.path == "/studio/branch":
            client = body.get("client")
            doc = valid_doc(body.get("doc"))
            if not isinstance(client, str) or not client or doc is None:
                self.reply(400, {"error": "bad_branch_request"})
                return
            owner = body.get("owner")
            if owner is not None and owner != client:
                print(f"POST branch client={client} owner={owner} 403 owner_mismatch", flush=True)
                self.reply(403, {"error": "owner_mismatch", "message": "branch is owned by another computer"})
                return
            rebase = bool(body.get("rebase"))
            base_hint = body.get("baseHint")
            try:
                base_int = int(base_hint) if base_hint not in (None, "") else None
            except Exception:
                base_int = None
            with LOCK:
                upstream_p, branches_p, _, _ = paths()
                upstream = load(upstream_p, {"version": 1, "doc": DEFAULT_DOC})
                branches = load(branches_p, {})
                existing = branches.get(client)
                if existing is None:
                    if base_int is not None and base_int != upstream["version"]:
                        st = state_for(client)
                        print(f"POST branch client={client} 409 stale_base {base_int}!={upstream['version']}", flush=True)
                        self.reply(409, {"error": "stale_base", "message": f"upstream is v{upstream['version']}", "branchBase": base_int, "upstreamVersion": upstream["version"], "state": st})
                        return
                    base = base_int if base_int is not None else upstream["version"]
                    branches[client] = {"owner": client, "version": 1, "baseVersion": base, "doc": doc}
                else:
                    if rebase:
                        if base_int != upstream["version"]:
                            st = state_for(client)
                            print(f"POST branch client={client} rebase 409 stale_base {base_int}!={upstream['version']}", flush=True)
                            self.reply(409, {"error": "stale_base", "message": f"upstream is v{upstream['version']}", "branchBase": existing["baseVersion"], "upstreamVersion": upstream["version"], "state": st})
                            return
                        existing["baseVersion"] = upstream["version"]
                    existing["version"] += 1
                    existing["doc"] = doc
                save(branches_p, branches)
                st = state_for(client)
            print(f"POST branch client={client} fork=1 base={st['branch']['baseVersion']} rev={st['branch']['version']}", flush=True)
            self.reply(200, st)
            return
        if u.path == "/studio/proposal":
            client = body.get("client")
            if not isinstance(client, str) or not client:
                self.reply(400, {"error": "bad_proposal_request"})
                return
            with LOCK:
                upstream_p, branches_p, proposals_p, _ = paths()
                upstream = load(upstream_p, {"version": 1, "doc": DEFAULT_DOC})
                branches = load(branches_p, {})
                branches_list = load(proposals_p, [])
                branch = branches.get(client)
                if branch is None:
                    self.reply(400, {"error": "no_branch"})
                    return
                if branch["baseVersion"] != upstream["version"]:
                    st = state_for(client)
                    print(f"POST proposal client={client} 409 stale_base", flush=True)
                    self.reply(409, {"error": "stale_base", "message": f"fork base v{branch['baseVersion']} but upstream v{upstream['version']}", "branchBase": branch["baseVersion"], "upstreamVersion": upstream["version"], "state": st})
                    return
                pid = (max((p.get("id", 0) for p in branches_list), default=0) + 1)
                prop = {"id": pid, "owner": client, "status": "pending", "baseVersion": branch["baseVersion"], "doc": branch["doc"], "message": ""}
                branches_list.append(prop)
                save(proposals_p, branches_list)
                st = state_for(client)
            print(f"POST proposal client={client} id={pid} base={branch['baseVersion']} pending", flush=True)
            self.reply(200, st)
            return
        if u.path.startswith("/studio/author/"):
            if self.headers.get("X-Studio-Author") != AUTHOR:
                self.reply(403, {"error": "author_required"})
                return
            with LOCK:
                upstream_p, branches_p, proposals_p, _ = paths()
                upstream = load(upstream_p, {"version": 1, "doc": DEFAULT_DOC})
                branches = load(branches_p, {})
                proposals = load(proposals_p, [])
                if u.path == "/studio/author/publish":
                    doc = dict(upstream["doc"])
                    for k in ("title", "lede", "caption"):
                        if k in body and isinstance(body[k], str):
                            doc[k] = body[k]
                    for k in ("chartFirst", "compact"):
                        if k in body and isinstance(body[k], bool):
                            doc[k] = body[k]
                    upstream = {"version": upstream["version"] + 1, "doc": doc}
                    save(upstream_p, upstream)
                    print(f"POST author publish v{upstream['version']}", flush=True)
                    self.reply(200, {"upstream": upstream})
                    return
                client = body.get("client")
                pending = [p for p in proposals if p.get("status") == "pending" and (client is None or p.get("owner") == client)]
                if not pending:
                    self.reply(409, {"error": "no_pending_proposal"})
                    return
                prop = pending[-1]
                if u.path == "/studio/author/reject":
                    prop["status"] = "rejected"
                    prop["message"] = str(body.get("message", "Rejected by author"))
                    save(proposals_p, proposals)
                    print(f"POST author reject owner={prop['owner']} id={prop['id']}", flush=True)
                    self.reply(200, {"proposal": prop})
                    return
                if u.path == "/studio/author/approve":
                    if prop["baseVersion"] != upstream["version"]:
                        self.reply(409, {"error": "stale_base", "message": f"proposal base v{prop['baseVersion']} but upstream v{upstream['version']}", "branchBase": prop["baseVersion"], "upstreamVersion": upstream["version"]})
                        return
                    doc = prop["doc"]
                    upstream = {"version": upstream["version"] + 1, "doc": doc}
                    prop["status"] = "approved"
                    prop["message"] = f"Published as upstream v{upstream['version']}"
                    save(upstream_p, upstream)
                    save(proposals_p, proposals)
                    print(f"POST author approve owner={prop['owner']} id={prop['id']} v{upstream['version']}", flush=True)
                    self.reply(200, {"upstream": upstream, "proposal": prop})
                    return
        self.reply(404, {"error": "not_found"})


if __name__ == "__main__":
    ensure_state()
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 18950
    srv = ThreadingHTTPServer(("0.0.0.0", port), Handler)
    (STATE_DIR / "studio-server.pid").write_text(str(os.getpid()))
    srv.serve_forever()
