"""Actual elapsed outage with a deterministic tmux fixture. No real terminals."""
import json,os,sys,tempfile,subprocess as sp,time,pathlib,urllib.request,resource,signal
from pathlib import Path
duration=int(os.getenv('HD_OUTAGE','300'))
binary=Path(os.getenv('HD','bin/harnessdoctor')).resolve()
with tempfile.TemporaryDirectory() as tmp:
 root=Path(tmp)
 def write(name,content): (root/name).write_text(content)
 def key(name):return sp.check_output([binary,'keygen','--key',name],cwd=root,text=True).strip()
 client=key('client.key');server=key('server.key')
 port=21000+os.getpid()%8000
 base=dict(sessions=[],staleSeconds=300,loopSamples=900,alertSeconds=120,contextFraction=.85)
 write('server',json.dumps(dict(base,segmented=os.getenv('HD_SEGMENTED')=='1',receiver=dict(port=port,folder='inbox',keyFile='server.key',collectors={'lab':client}))))
 rows=[dict(id='s'+str(i),cli='none',host='lab',pane='%'+str(i)) for i in range(74)]
 events=os.getenv("HD_CONTROL","1")=="1"
 if events:
  os.mkfifo(root/'notify')
  pipe=os.open(root/'notify',os.O_RDWR|os.O_NONBLOCK)
  write('viewer',"""import os,sys,select
fd=os.open('notify',os.O_RDONLY|os.O_NONBLOCK)
print('%begin 1 1 0\\n%end 1 1 0\\n%session-changed $1 lab',flush=True)
seq=1
pending=b''
while True:
 ready=select.select([0,fd],[],[])[0]
 if 0 in ready:
  data=os.read(0,65536)
  if not data:break
  pending+=data
  while b'\\n' in pending:
   cmd,pending=pending.split(b'\\n',1)
   seq+=1
   print('%begin 1',seq,1)
   if cmd.startswith(b'list-panes '):
    with open('inband','a') as log:print('list',file=log)
    print(open('list').read(),end='')
   else:
    assert cmd.startswith(b'capture-pane -p -t %')
    print(open('screen').read())
   print('%end 1',seq,1,flush=True)
 if fd in ready:os.write(1,os.read(fd,65536))
""")
 write('client',json.dumps(dict(base,sessions=rows,controlSession='lab' if events else None,relay=dict(port=port,keyFile='client.key',serverKey=server,outbox='queue'))))
 write('list',''.join(f"%{i}\t0\t{999000+i}\t0\t1\t1.2\ts{i}\t/private/test\n" for i in range(74)))
 write('screen','Working…')
 write('tmux','''#!/bin/sh
if [ "$1" = -C ];then exec python viewer;fi
if [ "$1" = list-panes ];then echo tick >> sweeps;cat list;exit;fi
line=$(cat screen)
for word; do case "$word" in *:*) echo "$word";echo "$line";;esac;done
''')
 (root/'tmux').chmod(0o700)
 def start(role,name):return sp.Popen([binary,role,'--port',str(port+1),'--config',name,'--history',name+'.wal','--interval-ms','1000'],env=dict(os.environ,PATH=tmp+':'+os.environ['PATH']),cwd=root)
 def stop(p):p.terminate();p.wait()
 def get(path):return json.load(urllib.request.urlopen('http://127.0.0.1:'+str(port+1)+'/api/'+path,timeout=3))
 def wait(test):
  for i in range(150):
   try:
    if test():return
   except OSError:pass
   time.sleep(.2)
  raise RuntimeError('deadline')
 def cpu(pid):
  a=Path(f'/proc/{pid}/stat').read_text().split()
  return sum(map(int,a[13:17]))/os.sysconf('SC_CLK_TCK')
 host=start('serve','server');sender=start('collector','client')
 try:
  wait(lambda:len(get('sessions')['sessions'])==74)
  before=get('sessions')['cursor'];stop(host)
  start_at=time.monotonic();c=cpu(sender.pid);transitions=0
  print('outage started',before,flush=True)
  while time.monotonic()-start_at<duration:
   write('screen','Would you like to run this command?' if transitions%2==0 else 'Working…')
   if events:os.write(pipe,b''.join(f'%output %{i} delta\n'.encode() for i in range(74)))
   transitions+=1;time.sleep(min(10,max(0,duration-(time.monotonic()-start_at))))
  elapsed=time.monotonic()-start_at
  print('control',events,'list-panes total including startup',len((root/'sweeps').read_text().splitlines()),flush=True)
  if events:
   print('in-band listings',len((root/'inband').read_text().splitlines()),flush=True)
   assert len((root/'sweeps').read_text().splitlines())==1
  print('thread and child CPU ticks',[(f.read_text().split()[1],f.read_text().split()[13:17]) for f in Path(f'/proc/{sender.pid}/task').glob('*/stat')],flush=True)
  measured=100*(cpu(sender.pid)-c)/elapsed
  print('elapsed',round(elapsed,2),'collector+reaped children %CPU',round(measured,3),flush=True)
  assert b'/private/test' not in (root/'queue/journal.v1').read_bytes()
  host=start('serve','server')
  wait(lambda:len(get('sessions')['sessions'])==74 and get('sessions')['cursor']>=before+74*transitions)
  frames=[];cursor=before
  target=get('sessions')['cursor']
  while cursor<target:
   response=get('watch?cursor='+str(cursor));cursor=response['cursor'];frames.extend(response['changes'])
  for i in range(74):
   states=[f['State'] for f in frames if f['ID']=='lab:s'+str(i) and f['State']!='collector-stale']
   assert states[-transitions:]==['waiting-for-approval' if j%2==0 else 'working' for j in range(transitions)],(i,states)
  print('PASS',transitions*74,'ordered state changes recovered',flush=True)
  if os.getenv('HD_REQUIRE_CPU')=='1':assert measured<.70,measured
 finally:
  for p in [sender,host]:
   if p.poll() is None:stop(p)
