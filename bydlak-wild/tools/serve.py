"""Local preview server that never caches, so every reload shows the latest files.
   python3 bydlak-wild/tools/serve.py    then open http://127.0.0.1:8765/bydlak-wild/screens/new-session.html"""
import http.server, os, functools
ROOT = os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', '..')
class NoCache(http.server.SimpleHTTPRequestHandler):
    def end_headers(self):
        self.send_header('Cache-Control', 'no-store')
        super().end_headers()
    def log_message(self, *a): pass
http.server.ThreadingHTTPServer(('127.0.0.1', 8765), functools.partial(NoCache, directory=ROOT)).serve_forever()
