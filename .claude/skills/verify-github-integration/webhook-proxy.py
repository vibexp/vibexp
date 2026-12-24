"""Loopback proxy: only POST on the exact GitHub webhook path reaches VibeXP, everything else is 404.

Usage: python3 -I webhook-proxy.py LISTEN_PORT API_PORT
"""
import http.client, re, sys, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
PATH = re.compile(r'/api/v1/webhooks/github/[A-Za-z0-9_-]{16,200}\Z')
MAX = 25 * 1024 * 1024
LISTEN_PORT, API_PORT = int(sys.argv[1]), int(sys.argv[2])
PASS = ('content-type', 'user-agent', 'accept')
class H(BaseHTTPRequestHandler):
    timeout = 30
    def answer(self, code, body=b'', ctype='text/plain'):
        self.send_response(code); self.send_header('Content-Type', ctype)
        self.send_header('Content-Length', str(len(body))); self.send_header('Connection', 'close')
        self.end_headers(); self.close_connection = True
        if self.command != 'HEAD': self.wfile.write(body)
    def note(self, code):
        h = self.headers
        print(time.strftime('%H:%M:%S'), self.command, 'webhook' if PATH.match(self.path) else 'blocked', code,
              'event=' + repr(h.get('X-GitHub-Event')), 'delivery=' + repr(h.get('X-GitHub-Delivery')),
              'signed=%s' % bool(h.get('X-Hub-Signature-256')), flush=True)
    def deny(self): self.answer(404); self.note(404)
    do_GET = do_HEAD = do_PUT = do_DELETE = do_PATCH = do_OPTIONS = deny
    def do_POST(self):
        if not PATH.match(self.path): return self.deny()
        try: n = int(self.headers.get('Content-Length', ''))
        except ValueError: n = -1
        if not 0 <= n <= MAX: self.answer(413); return self.note(413)
        body = self.rfile.read(n)
        hs = {k: v for k, v in self.headers.items() if k.lower() in PASS or k.lower().startswith(('x-github-', 'x-hub-'))}
        c = http.client.HTTPConnection('127.0.0.1', API_PORT, timeout=30)
        try:
            c.request('POST', self.path, body, hs); r = c.getresponse()
            self.answer(r.status, r.read(), r.getheader('Content-Type', 'text/plain')); self.note(r.status)
        except OSError: self.answer(502); self.note(502)
        finally: c.close()
    def log_message(self, *a): pass
ThreadingHTTPServer(('127.0.0.1', LISTEN_PORT), H).serve_forever()
