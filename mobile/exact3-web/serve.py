"""Serve one local Web bake. Public GETs only, with an explicit signed-out session."""
import argparse
import http.server
import pathlib
import runpy
import urllib.parse

parser = argparse.ArgumentParser()
parser.add_argument("site", type=pathlib.Path)
parser.add_argument("--port", type=int, default=47638)
args = parser.parse_args()
site = args.site.resolve(strict=True)
if not (site / "index.html").is_file():
    parser.error("expected the Exact static output directory")

source = pathlib.Path(__file__).resolve().parents[2] / "scripts/exact-web-local"
base = runpy.run_path(str(source))["Handler"]
# Reuse the existing relay's traversal checks and no-redirect, cookieless GETs.
env = base.relay.__globals__
env["PUBLIC_PREFIXES"] += ("/mesm-tts/",)


class Web(base):
    def do_GET(self):
        url = urllib.parse.urlsplit(self.path)
        if url.path == "/auth/session":
            return self.reply(200, "application/json", b'{"authenticated":false}')
        if url.path.startswith("/mesm-tts/"):
            return self.relay(url)
        if url.path.startswith(("/p/", "/pub/")):
            self.path = "/"
        elif not env["is_api"](url.path) and url.path != "/" and not (site / url.path.lstrip("/")).is_file():
            return self.refuse(404, "not found")
        return super().do_GET()


Web.site = site
http.server.ThreadingHTTPServer.request_queue_size = 128
with http.server.ThreadingHTTPServer(("127.0.0.1", args.port), Web) as server:
    server.serve_forever()
