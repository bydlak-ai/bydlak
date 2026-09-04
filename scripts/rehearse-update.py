"""Run from the checkout with Go, cached dependencies, Node 24, and embedded web assets."""
import hashlib
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import socket
import subprocess as sp
import sys
import tarfile
import tempfile
import threading
import time
import urllib.request as http

OLD, NEW = 'v0.0.1', 'v0.0.2'
started, release = threading.Event(), threading.Event()


class Fixture(SimpleHTTPRequestHandler):
    def do_POST(self):
        if self.path != '/v1/chat/completions':
            return self.send_error(404)
        self.rfile.read(int(self.headers['Content-Length']))
        started.set()
        if not release.wait(50):
            return self.send_error(504)
        self.send_response(200)
        self.send_header('Content-Type', 'text/event-stream')
        self.end_headers()
        self.wfile.write(b'data: {"choices":[{"delta":{"content":"fixture answered"},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n')


def until(fn):
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline:
        if fn():
            return
        time.sleep(.1)
    raise RuntimeError(f'timed out: {fn}')


def mapped(pid, inode):
    if sys.platform.startswith('linux'):
        return Path(f'/proc/{pid}/exe').stat().st_ino == inode
    fields = sp.check_output(['lsof', '-a', '-p', str(pid), '-d', 'txt', '-Fi'], text=True)
    return f'i{inode}' in fields.splitlines()


def rehearse(root):
    exe, candidate = root/'bydlak', root/'candidate'
    for path, version in [(exe, OLD), (candidate, NEW)]:
        sp.run(['go', 'build', '-mod=readonly', '-ldflags', f'-X main.releaseVersion={version}', '-o', path, './cmd/bydlak'], env={**os.environ, 'GOPROXY':'off', 'GOTOOLCHAIN':'local'}, check=True)
    goos, arch = sp.check_output(['go','env','GOOS','GOARCH'], text=True).split()
    public = root/'public'
    assets = public/NEW
    assets.mkdir(parents=True)
    archive = assets/f'bydlak_{goos}_{arch}.tar.gz'
    with tarfile.open(archive, 'w:gz') as tar:
        tar.add(candidate, arcname='bydlak')
    (assets/'checksums.txt').write_text(f'{hashlib.sha256(archive.read_bytes()).hexdigest()}  {archive.name}\n')
    (public/'releases').mkdir()
    (public/'releases/latest').write_text(json.dumps({'tag_name':NEW}))
    server = ThreadingHTTPServer(('127.0.0.1',0), lambda *args: Fixture(*args, directory=public))
    threading.Thread(target=server.serve_forever, daemon=True).start()
    base = f'http://127.0.0.1:{server.server_port}'
    home, work = root/'home', root/'workspace'
    home.mkdir(); work.mkdir()
    env = dict(PATH=os.environ['PATH'], HOME=str(home), XDG_CONFIG_HOME=str(home), BYDLAK_RELEASE_API=base, BYDLAK_RELEASE_BASE=base, BYDLAK_PROVIDER='openai', BYDLAK_MODEL='fixture', BYDLAK_OPENAI_BASE_URL=base+'/v1', BYDLAK_OPENAI_API_KEY='fixture')
    with socket.socket() as sock:
        sock.bind(('127.0.0.1',0)); addr = '127.0.0.1:'+str(sock.getsockname()[1])
    origin = 'http://'+addr
    log = root/'host.log'
    with log.open('wb') as out:
        host = sp.Popen([exe,'web',addr], env=env, cwd=work, stderr=out, stdout=out)
    client = None
    try:
        until(lambda: origin in log.read_text())
        ws = origin+'/api/workspace'
        key = http.urlopen(ws).headers['X-Workspace-Key']
        layout = b'{"version":1,"layout":{"marker":"r11-workspace"}}'
        http.urlopen(http.Request(ws, data=layout, method='PUT', headers={'X-Workspace-Key':key})).close()
        js = '''const s=new WebSocket(process.argv[1]);
          s.onopen=()=>s.send(JSON.stringify({type:'open',session_id:'r11-fixture'}));
          s.onmessage=({data})=>{let f=JSON.parse(data);console.log(data);
            if(f.type==='opened')s.send(JSON.stringify({type:'intent',intent:{kind:'prompt',data:{text:'rehearsal'}}}));};'''
        client = sp.Popen(['node','-e',js,'ws://'+addr+'/api/ws'], stdout=sp.PIPE, env=env, cwd=work, text=True)
        assert started.wait(12), 'fixture provider never received the turn'
        old = exe.stat().st_ino
        def update():
            return sp.check_output([exe,'update'], env=env, cwd=work, text=True, timeout=20)
        update()
        new = exe.stat().st_ino
        assert old != new and exe.read_bytes() == candidate.read_bytes()
        time.sleep(3.5)  # longer than restart watcher's poll + settle interval
        assert mapped(host.pid,old), 'host activated before turn completed'
        release.set()
        until(lambda: mapped(host.pid,new) and log.read_text().count(origin)>=2)
        frames = client.communicate(timeout=5)[0]
        assert 'fixture answered' in frames and 'turn_complete' in frames, frames
        with http.urlopen(ws) as response:
            assert response.headers['X-Workspace-Key']==key and response.read()==layout
        assert 'already current' in update() and exe.stat().st_ino==new
        print(f'PASS {OLD} -> {NEW}, pid {host.pid}, mapped inode {old} -> {new}; turn completed, workspace retained, repeat no-op')
    except BaseException:
        print(log.read_text(), file=sys.stderr)
        raise
    finally:
        release.set()
        if client and client.poll() is None:
            client.kill(); client.wait()
        host.terminate(); host.wait(timeout=10)
        server.shutdown(); server.server_close()


if __name__ == '__main__':
    with tempfile.TemporaryDirectory() as tmp:
        rehearse(Path(tmp))
