"""Exercise signed clients, browser approval and durable device revocation."""
import json,os,subprocess as sp,tempfile,time
from pathlib import Path
from playwright.sync_api import sync_playwright
exe=Path(os.environ['HD']).resolve()
base='http://127.0.0.1:32360'
with tempfile.TemporaryDirectory() as d,sync_playwright() as pw:
 os.chdir(d)
 opts=dict(sessions=[],staleSeconds=300,loopSamples=6,alertSeconds=120,contextFraction=.85)
 Path('remote').write_text(json.dumps(opts))
 Path('config').write_text(json.dumps(dict(**opts,segmented=True,receiver=dict(port=32361,keyFile='server.key',folder='peers'))))
 sp.check_output([exe,'keygen','--key','server.key'])
 browser=pw.chromium.launch(executable_path=os.environ.get('CHROME'),args=['--no-sandbox','--disable-gpu'])
 page=browser.new_page()
 page.set_default_timeout(4500)
 def post(action,**data):
  return page.request.post(base+'/api/owner/'+action,data=data,max_retries=2,headers={'X-HD-Action':'1'})
 def launch(first=False):
  global server
  server=sp.Popen([exe,'server','--config','config','--owner','owner','--history','db','--port','32360','--interval-ms','250'],stderr=sp.PIPE,text=True)
  if first:code=server.stderr.readline().strip().split()[-1]
  line=server.stderr.readline()
  assert line.startswith('http'),line
  if first:
   assert post('pair-review',code='000000000000').status==403
   assert post('setup',code=code,user='admin',password='long-fixture-password').ok
 def stop():
  server.kill();server.wait()
 def handshake(stage,body):
  return page.request.post(base+'/api/handshake/'+stage,data=body,max_retries=2)
 def many(i):
  import base64
  from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
  from cryptography.hazmat.primitives.serialization import Encoding,PublicFormat
  key=Ed25519PrivateKey.generate()
  public=key.public_key().public_bytes(Encoding.Raw,PublicFormat.Raw).hex()
  req=handshake("start",dict(role="reader" if i%2 else "collector",public=public,id='spare'+str(i))).json()
  answer=post("pair-approve",code=req["code"],public=public).json()["code"]
  proof=key.sign(f'ac.zeo.harnessdoctor.pair.v1\n{req["request"]}\n{answer}'.encode())
  body=dict(proof=base64.b64encode(proof).decode(),request=req['request'],code=answer)
  receipt=handshake("finish",body).json()
  assert handshake("finish",body).json()==receipt
  assert handshake("finish",dict(body,proof="invalid")).status==403
  return body,receipt
 def enroll(role):
  proc=sp.Popen([exe,role,'pair','--server',base,'--id',role,'--profile',role],stdin=sp.PIPE,stdout=sp.PIPE,stderr=sp.PIPE,text=True)
  try:
   row=proc.stdout.readline()
   assert row,proc.stderr.read()
   req=json.loads(row)
   page.goto(req['url'])
   page.get_by_label('Device code').fill(req['code'])
   page.get_by_text('Review device',exact=True).click()
   page.get_by_text(req['public'],exact=True).wait_for()
   assert post('pair-approve',code=req['code'],public='wrong').status==409
   page.get_by_text('Approve device',exact=True).click()
   page.get_by_text('Done',exact=True).wait_for()
   answer=page.locator('form code').last.inner_text()
   assert post('pair-review',code=req['code']).status==404
   out,err=proc.communicate(answer+'\n',timeout=8)
   assert proc.returncode==0,err
   assert json.loads(out)['stage']=='paired'
   if role=='reader':
    # Recreate a crash after the server commit, before profile publication.
    receipt=next(e['completion'] for e in json.loads(Path('peers/paired.json').read_text()) if e['id']==role)
    profile=json.loads(Path(role).read_text())
    del profile['serverKey'],profile['port']
    Path(role).unlink()
    pending=Path(role+'.pending')
    pending.write_text(json.dumps(dict(request=receipt['request'],until=int(time.time())+200,profile=profile,public=req['public'])))
    again=sp.run([exe,role,'pair','--server',base,'--id',role,'--profile',role],input=answer+'\n',text=True,capture_output=True,timeout=8)
    assert again.returncode==0,again.stderr
    assert [json.loads(line)['stage'] for line in again.stdout.splitlines()]==['retry','paired']
    assert not pending.exists()
    print('PASS client resume after lost enrollment response')
  finally:
   proc.kill();proc.wait()
 def read():
  return sp.run([exe,'reader','board','--profile','reader'],capture_output=True,text=True)
 try:
  launch(True)
  enroll('reader');enroll('collector')
  assert 'sessions' in json.loads(read().stdout)
  sample="Reviewing the index fixtures"
  Path("trace").write_text(json.dumps(dict(type="assistant",message=dict(content=[dict(type="text",text=sample)])))+chr(10))
  fake="""#!/bin/sh
if [ "$1" = list-panes ];then printf '%%1\\t0\\t999000\\t0\\t1\\t1.2\\tseat\\t/private/test\\n';exit;fi
for word; do case "$word" in *:*) echo "$word";echo 'Would you like to run this command?';;esac;done
"""
  Path("tmux").write_text(fake)
  Path("tmux").chmod(0o700)
  opts["sessions"]=[dict(id="seat",cli="Claude Code",pane="%1",host="lab",log=str(Path("trace").resolve()))]
  Path("remote").write_text(json.dumps(opts))
  def activity():return page.request.get(base+"/api/activity").json()
  assert activity()==dict(on=False,lines={})
  page.goto(base+'/settings/security')
  page.on("dialog",lambda dialog:dialog.accept())
  page.get_by_text('Allow activity lines',exact=True).click()
  page.get_by_text('Stop sharing',exact=True).wait_for()
  def start_sender():return sp.Popen([exe,'collector','--config','remote','--profile','collector','--interval-ms','250'],stdout=sp.DEVNULL,env=dict(os.environ,PATH=d+":"+os.environ["PATH"]))
  sender=start_sender()
  try:
   for _ in range(50):
    if any(x['id']=='collector' and x['at'] for x in page.request.get(base+'/api/owner').json()['devices']):break
    time.sleep(.1)
   else:raise AssertionError('no authenticated heartbeat')
   assert activity()==dict(on=True,lines={})
   sender.kill();sender.wait()
   opts['shareActivity']=True
   Path("remote").write_text(json.dumps(opts))
   sender=start_sender()
   for _ in range(190):
    if activity()["lines"].get("collector:seat")==sample:break
    time.sleep(.1)
   else:raise AssertionError((activity(),read().stdout))
   assert sample not in read().stdout
   assert sample not in page.request.get(base+'/api/watch?cursor=0').text()
   page.goto(base+'/sessions')
   page.get_by_text(sample,exact=True).first.wait_for(timeout=9000)
   assert post("activity",on=False).ok
   assert activity()==dict(on=False,lines={})
   print("PASS dual consent, ephemeral owner UI activity, reader and history exclusion, withdrawal")
  finally:sender.kill();sender.wait()
  stop();launch()
  assert read().returncode==0
  body,reply=many(0)
  for i in range(1,25):many(i)
  stop();launch()
  assert handshake('finish',body).json()==reply
  for i in range(25,34):many(i)
  assert len(page.request.get(base+'/api/owner').json()['devices'])==36
  assert post('revoke',id='spare0').ok
  assert handshake('finish',body).status==403
  print('PASS 36 identities, repeated enrollment response before and after restart, altered proof and revoked key denied')
  assert post('revoke',id='reader').ok
  stop();launch()
  assert read().returncode!=0
  print('PASS browser-approved collector and reader, key mismatch refusal, heartbeat, restart and durable revocation')
 finally:stop();browser.close()
