import http.server, json, mimetypes, os, pathlib, sys, time
from urllib.parse import urlparse

STATE = pathlib.Path(os.environ["PROBE_DIR"])
STATIC = pathlib.Path(os.environ["PROBE_STATIC"]) if os.environ.get("PROBE_STATIC") else None
PORT = int(sys.argv[1])

class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        sys.stdout.write("%s %s\n" % (time.strftime("%H:%M:%S"), fmt % args))
        sys.stdout.flush()

    def send(self, code, body, ctype="application/json"):
        self.send_response(code)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        u = urlparse(self.path)
        if u.path == "/probe/layout":
            delay_file = STATE / "delay_ms.txt"
            if delay_file.exists():
                try:
                    ms = int(delay_file.read_text().strip() or "0")
                except Exception:
                    ms = 0
                if ms > 0:
                    self.log_message("delay %dms", ms)
                    time.sleep(ms / 1000.0)
            layout_file = STATE / "layout.txt"
            layout = layout_file.read_text().strip() if layout_file.exists() else "1"
            self.log_message("layout requested -> %s", layout)
            self.send(200, json.dumps({"layout": layout}).encode())
            return
        if STATIC is not None:
            rel = u.path.lstrip("/") or "index.html"
            if ".." in rel:
                self.send(404, b"")
                return
            p = STATIC / rel
            if not p.is_file():
                p = STATIC / "index.html"
            ctype = mimetypes.guess_type(str(p))[0] or "application/octet-stream"
            self.send(200, p.read_bytes(), ctype)
            return
        self.send(404, b"")

if __name__ == "__main__":
    STATE.mkdir(parents=True, exist_ok=True)
    if not (STATE / "layout.txt").exists():
        (STATE / "layout.txt").write_text("1\n")
    srv = http.server.ThreadingHTTPServer(("0.0.0.0", PORT), Handler)
    srv.serve_forever()
