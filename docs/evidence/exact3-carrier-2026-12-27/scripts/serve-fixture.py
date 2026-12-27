import hashlib
import os
import pathlib
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

# Runtime fixture for the carrier bundle. CARRIER_DIR must contain article.bin and comparison.bin.
ROOT = pathlib.Path(os.environ["CARRIER_DIR"])


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.0"

    def log_message(self, *args):
        pass

    def do_GET(self):
        if self.path == "/health":
            self.send_response(200)
            self.send_header("Content-Length", "2")
            self.end_headers()
            self.wfile.write(b"ok")
            return
        names = {"/article": "article.bin", "/comparison": "comparison.bin"}
        name = names.get(self.path)
        if not name:
            self.send_error(404)
            return
        path = ROOT / name
        if not path.is_file():
            print(f"{self.path} missing 404", flush=True)
            self.send_error(404)
            return
        body = path.read_bytes()
        print(
            f"{self.path} bytes={len(body)} sha={hashlib.sha256(body).hexdigest()[:12]} status=200",
            flush=True,
        )
        self.send_response(200)
        self.send_header("Content-Type", "application/octet-stream")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(body)


if __name__ == "__main__":
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 18950
    srv = ThreadingHTTPServer(("0.0.0.0", port), Handler)
    (ROOT / "carrier-server.pid").write_text(str(os.getpid()))
    srv.serve_forever()
