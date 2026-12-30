"""Local bridge records a successful delivery but loses the response. Kill and retry."""
import json,os,subprocess as sp,tempfile,threading,queue,time
from pathlib import Path
from http.server import BaseHTTPRequestHandler,ThreadingHTTPServer
from urllib.request import urlopen
from urllib.error import HTTPError
exe=Path(os.environ['HD']).resolve()
received=queue.Queue()
release=threading.Event()
class Bridge(BaseHTTPRequestHandler):
 def do_POST(self):
  assert self.path=='/alerts'
  body=self.rfile.read(int(self.headers['Content-Length']))
  received.put((self.headers['Idempotency-Key'],body))
  if not release.wait(8):return
  self.send_response(204);self.end_headers()
with tempfile.TemporaryDirectory() as d,ThreadingHTTPServer(('127.0.0.1',0),Bridge) as sink:
 root=Path(d)
 threading.Thread(target=sink.serve_forever,daemon=True).start()
 (root/'cfg').write_text(json.dumps(dict(segmented=True,alertSink=dict(source='lab',recipient='ops',port=sink.server_port),sessions=[dict(id='seat',pane='%1',host='lab',cli='none')],alertSeconds=1,staleSeconds=300,loopSamples=6,contextFraction=.85)))
 (root/'tmux').write_text("""#!/bin/sh
if [ "$1" = list-panes ];then printf '%%1\\t0\\t999000\\t0\\t1\\t1.2\\tseat\\t/private/test\\n';exit;fi
for word; do case "$word" in *:*) echo "$word";echo 'Would you like to run this command?';;esac;done
""")
 (root/'tmux').chmod(0o700)
 def run():
  p=sp.Popen([exe,'server','--config','cfg','--history','db','--interval-ms','250','--port','32239'],cwd=d,env=dict(os.environ,PATH=d+':'+os.environ['PATH']),stderr=sp.PIPE)
  msg=p.stderr.readline()
  assert msg.startswith(b'http:'),msg
  return p
 p=run()
 try:
  first=received.get(timeout=8)
  assert json.loads(first[1])['id']==first[0]
  assert b'/private/' not in first[1]
  p.kill();p.wait();release.set()
  p=run()
  assert received.get(timeout=5)==first
  try:urlopen('http://127.0.0.1:32239/api/watch?cursor=999999',timeout=3);raise AssertionError('missing cursor error')
  except HTTPError as e:
   result=json.load(e);assert e.code==409 and result['code']=='cursor_ahead' and result['requested']==999999
  with urlopen('http://127.0.0.1:32239/api/stream?cursor=999999',timeout=4) as response:
   s=response.read();assert b'discontinuity' in s and b'cursor_ahead' in s
  assert json.load(urlopen('http://127.0.0.1:32239/api/health'))['discontinuities']>=2
  print('Bridge retry preserved header and payload after SIGKILL. HTTP and SSE typed errors and health counter passed.')
 finally:
  p.terminate();p.wait();sink.shutdown()
