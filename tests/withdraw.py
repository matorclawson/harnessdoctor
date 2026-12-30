"""Retained inventory must be removed on replay after opting out."""
import base64, json, os, pathlib, subprocess as sp, tempfile, time, urllib.request
from pathlib import Path
binary=Path(os.getenv('HD','bin/harnessdoctor')).resolve()
with tempfile.TemporaryDirectory() as tmp:
 root=Path(tmp)
 def call(*args):
  return sp.check_output(args,cwd=root,text=True).strip()
 def key(name):return call(binary,'keygen','--key',name)
 def run(role,name):return sp.Popen([binary,role,'--config',name,'--history',name+'.wal','--port','31950','--interval-ms','250'],cwd=root)
 def wait(fn):
  for _ in range(120):
   try:
    if fn(): return
   except OSError: pass
   time.sleep(.1)
  raise RuntimeError('deadline exceeded')
 def snapshot():return json.load(urllib.request.urlopen('http://127.0.0.1:31950/api/snapshot',timeout=3))
 def write(name,data): (root/name).write_text(json.dumps(dict(staleSeconds=300,loopSamples=6,alertSeconds=120,contextFraction=.85,**data)))
 call('git','init','-q','-b','main')
 call('git','-c','user.email=test@example.org','-c','user.name=Fixture','commit','--allow-empty','-qm','sample')
 client=key('client-key');server=key('server-key')
 write('central',dict(sessions=[],receiver=dict(keyFile='server-key',folder='inbox',port=31951,collectors={'station':client})))
 write('remote',dict(sessions=[],scanRepositories=True,sharePaths=True,repositories=[tmp],relay=dict(keyFile='client-key',outbox='queue',port=31951,serverKey=server)))
 def raw(path):
  # DOST0002 frames contain base64 payloads. Checking raw WAL bytes alone can miss path leaks.
  import re
  return b''.join(base64.b64decode(v) for v in re.findall(rb'"Value":"([^"]+)"',path.read_bytes()))
 sender=run('collector','remote')
 host=None
 try:
  wait(lambda:tmp.encode() in raw(root/'queue/journal.v1'))
  sender.terminate();sender.wait()
  call(binary,'repositories','off','--config','remote')
  host=run('serve','central')
  sender=run('collector','remote')
  wait(lambda:b'Inventory' in raw(root/'inbox'/client/'journal.v1'))
  assert not (root/'queue.ack').exists()
  received=raw(root/'inbox'/client/'journal.v1')
  assert b'Inventory' in received and tmp.encode() not in received,received
  assert snapshot()['repositories']==[]
  print('Consent withdrawal passed on replay of previously shared paths')
 finally:
  for p in (host,sender):
   if p and p.poll()==None:p.terminate();p.wait()
