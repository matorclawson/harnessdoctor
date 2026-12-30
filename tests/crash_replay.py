"""Kill between receipt and projection. Use real signed HTTP against an isolated fixture."""
from pathlib import Path
import os,subprocess as sp,tempfile,time,json,base64,hashlib,urllib.request as http,urllib.error
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
from cryptography.hazmat.primitives.serialization import Encoding,PublicFormat
exe=Path(os.environ['HD']).resolve()
with tempfile.TemporaryDirectory() as d:
 root=Path(d)
 key=Ed25519PrivateKey.generate()
 pk=key.public_key().public_bytes(Encoding.Raw,PublicFormat.Raw).hex()
 sp.check_output([exe,'keygen','--key','key'],cwd=d)
 cfg=dict(segmented=os.getenv("HD_SEGMENTED","1")=="1",sessions=[],staleSeconds=300,loopSamples=6,alertSeconds=120,contextFraction=.85,receiver=dict(port=32197,keyFile='key',folder='peers',collectors={'lab':pk}))
 (root/'cfg').write_text(json.dumps(cfg))
 def run():
  p=sp.Popen([exe,'server','--port','32196','--interval-ms','60000','--config','cfg','--history','observations'],cwd=d,stderr=sp.PIPE)
  msg=p.stderr.readline()
  assert msg.startswith(b'http:'),msg
  return p
 def get(path):return json.load(http.urlopen('http://127.0.0.1:32196/api/'+path,timeout=4))
 p=run()
 try:
  states=['working','waiting-for-approval','working']
  path='/api/collector/batch'
  stamp=str(int(time.time()));nonce=os.urandom(16).hex()
  events=[dict(Session=dict(ID='sample',CLI='Codex',Rule='example',State=s,At=int(stamp),Since=int(stamp),Usage={'Tokens':1})) for s in states]
  body=json.dumps(dict(First=0,Floor=0,Dropped=0,Events=events)).encode()
  msg='\n'.join(['harnessdoctor/1',pk,'POST',path,stamp,nonce,hashlib.sha256(body).hexdigest()])
  headers={'HD-Device':pk,'HD-Nonce':nonce,'HD-Time':stamp,'HD-Signature':base64.b64encode(key.sign(msg.encode())).decode()}
  req=http.Request('http://127.0.0.1:32197'+path,data=body,headers=headers)
  assert json.load(http.urlopen(req,timeout=5))['next']==3
  assert get('sessions')['cursor']==0
  p.kill();p.wait()
  p=run()
  page=get('watch?cursor=0')
  assert [r['State'] for r in page['changes'][:3]]==states,page
  try:http.urlopen(req,timeout=3);raise AssertionError('reused nonce accepted')
  except urllib.error.HTTPError as e:assert e.code==409,e
  p.kill();p.wait()
  p=run()
  assert sum(x['State']=='waiting-for-approval' for x in get('watch?cursor=0')['changes'])==1
  print('SIGKILL after receipt, ordered recovery, nonce persistence and repeat restart passed')
 finally:
  p.terminate();p.wait()
