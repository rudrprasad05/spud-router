"""The internet for tests: /204, /who, /down?bytes=N and POST /up."""
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

name = sys.argv[1]


class H(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def send(self, code, size):
        self.send_response(code)
        self.send_header("Content-Length", str(size))
        self.end_headers()

    def do_GET(self):
        u = urlparse(self.path)
        if u.path == "/204":
            self.send_response(204)
            self.end_headers()
        elif u.path == "/down":
            left = int(parse_qs(u.query)["bytes"][0])
            self.send(200, left)
            while left > 0:
                self.wfile.write(b"\0" * min(left, 65536))
                left -= 65536
        else:
            self.send(200, len(name))
            self.wfile.write(name.encode())

    def do_POST(self):
        left = int(self.headers["Content-Length"])
        while left > 0:
            b = self.rfile.read1(65536)
            if not b:
                return
            left -= len(b)
        self.send(200, 0)


class Server(ThreadingHTTPServer):
    def handle_error(self, *a):
        pass  # clients hang up in the middle on purpose


Server(("0.0.0.0", 80), H).serve_forever()
