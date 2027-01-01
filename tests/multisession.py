"""Direct tmux test. Use --fixture to exercise metadata alone without native sockets."""
import argparse, json, math, os, shutil, socket, subprocess as sp, tempfile, time
from pathlib import Path
from urllib.request import urlopen
from contextlib import ExitStack

ap=argparse.ArgumentParser()
ap.add_argument('--fixture',action='store_true')
ap.add_argument('--slow-batch',action='store_true')
ap.add_argument('--interval-ms',type=int,choices=(1000,2000,6000),default=1000)
ap.add_argument('--poll',action='store_true')
ap.add_argument('--collector-history',action='store_true')
ap.add_argument('--standalone',action='store_true')
ap.add_argument('--rounds',type=int,default=30)
a=ap.parse_args()
if (a.slow_batch and not a.fixture) or a.rounds<1 or (a.fixture and a.poll):ap.error('invalid workload')
exe=str(Path(os.environ['HD']).resolve())
count=74
clock=time.monotonic
canary='HD-PRIVATE-TERMINAL-CANARY'
from runner_cpu import cpu

# The fixture never emits %output. Only server-wide metadata can wake the collector.
fixture=r'''#!/usr/bin/env python3
import sys
from pathlib import Path
def epoch():return int(Path('epoch').read_text())
def screen(i):
 if Path('sparse').exists():
  with open('captures','a') as log:print(i,file=log)
 return 'Would you like to run this command?' if (epoch()+int(i==73 and Path('sparse').exists()))%2 else 'Working…'
def listing():
 for i in range(74):print(f'%{i}\t0\t{999000+i}\t{epoch()}\t1\t1.1\ts{i}\t/private/test')
if sys.argv[1]=='list-panes':listing()
elif sys.argv[1]=='source-file':
 for line in sys.stdin:
  if line.startswith('display-message'): print(line.split()[-1].strip("'"))
  else:print(screen(0))
elif sys.argv[1]=='-C':
 assert '-N' in sys.argv and '-r' in sys.argv and '-E' in sys.argv and 'ignore-size' in sys.argv
 with open('clients','a') as log:print('named' if '-t' in sys.argv else 'auto',file=log)
 if '-t' in sys.argv:
  assert sys.argv[-1]=='=missing'
  sys.exit(1)
 print('%begin 1 1 0\n%end 1 1 0\n%session-changed $1 s0',flush=True)
 for n,line in enumerate(sys.stdin,2):
  print('%begin 1',n,1)
  if '#{window_id}' in line:
   assert '#{history_size}' in line and '#{history_bytes}' not in line and '#{cursor_x}' in line
   t=epoch()
   sparse=Path('sparse').exists()
   for i in range(74):print(f'%{i} 0 {999000+i} @{i} 0 0 0 {t+int(sparse and i==73)} 0 0')
  elif line.startswith('list-panes'):
   with open('placements','a') as log:print('list',file=log)
   listing()
  else:
   if Path('hold').exists():
    import time
    Path('hold').unlink()
    time.sleep(.75)
   print(screen(int(line.split()[-1][1:])))
  print('%end 1',n,1,flush=True)
else:sys.exit(1)
'''
def free_ports():
    # Receiver and HTTP ports, both below Linux's ephemeral range and free right now.
    for port in range(28000+os.getpid()%1000*2,31000,2):
        with socket.socket() as a_, socket.socket() as b_:
            try:
                a_.bind(('127.0.0.1',port));b_.bind(('127.0.0.1',port+1))
            except OSError:continue
        return port
    raise SystemExit('no free port pair')
def stop(p):
    if p.poll() is None:
        p.terminate()
        try:p.wait(5)
        except sp.TimeoutExpired:p.kill();p.wait()

with tempfile.TemporaryDirectory() as tmp, ExitStack() as stack:
    os.chdir(tmp)
    env=dict(os.environ)
    env.pop('TMUX',None)
    env.pop('HARNESSDOCTOR_CONFIG_DIR',None)
    opt={}
    def write_round(n):
        if a.fixture:
            Path('next').write_text(str(n+2))
            os.replace('next','epoch')
        else:
            text='Would you like to run this command?' if n%2 else 'Working…'
            for _,tty,_ in panes:
                with open(tty,'w') as t:t.write('\033[2J\033[H'+canary+'\r\n'+text+'\r\n')
    if a.fixture:
        Path('tmux').write_text(fixture)
        Path('tmux').chmod(0o700)
        env['PATH']=tmp+':'+env['PATH']
        panes=[(f'%{i}',None,None) for i in range(count)]
    else:
        path=shutil.which('tmux')
        if not path:raise SystemExit('tmux required')
        sock=str(Path(tmp)/'t')
        if len(os.fsencode(sock))>=104:raise SystemExit('use a shorter managed TMPDIR')
        def tm(*args):
            return sp.check_output([path,'-S',sock,'-f',os.devnull,*args],text=True,env=env).strip()
        for i in range(count):
            tm('new-session','-d','-s',f's{i}','-x','120','-y','40',f'cat > in{i}')
            if not i:stack.callback(sp.run,[path,'-S',sock,'kill-server'],env=env)
        def listing():
            return sorted([r.split() for r in tm('list-panes','-a','-F','#{pane_id} #{pane_tty} #{pane_width}x#{pane_height}').splitlines()],key=lambda v:int(v[0][1:]))
        panes=listing()
        assert len(panes)==count
        opt['socket']=sock
        tpid=int(tm('display-message','-p','#{pid}'))
    write_round(0)
    def key(name):return sp.check_output([exe,'keygen','--key',name],text=True).strip()
    pk,sk=key('client.key'),key('server.key')
    port=free_ports()
    cfg=dict(staleSeconds=300,loopSamples=900,alertSeconds=120,contextFraction=.85)
    Path('server').write_text(json.dumps(dict(cfg,sessions=[],segmented=True,receiver=dict(port=port,folder='inbox',keyFile='server.key',collectors={'lab':pk}))))
    rows=[dict(id=f's{i}',cli='none',host='lab',pane=row[0]) for i,row in enumerate(panes)]
    Path('client').write_text(json.dumps(dict(cfg,**opt,sessions=rows,**({'controlSession':False} if a.poll else {}),relay=dict(port=port,keyFile='client.key',serverKey=sk,outbox='queue'))))
    def start(role,name):
        history=['--history',name+'.wal'] if role!='collector' or a.collector_history else []
        p=sp.Popen([exe,role,'--config',name,'--port',str(port+1),'--interval-ms',str(a.interval_ms if role=='collector' else 250),*history],env=env)
        stack.callback(stop,p)
        return p
    if a.standalone:
        Path('local').write_text(json.dumps(dict(cfg,**opt,sessions=rows,controlSession='missing')))
        host=sender=start('serve','local')
        prefix=''
    else:
        host=start('server','server')
        sender=start('collector','client')
        prefix='lab:'
    def api(path):
        with urlopen(f'http://127.0.0.1:{port+1}/api/'+path,timeout=3) as resp:b=resp.read()
        assert canary.encode() not in b
        return json.loads(b)
    until=clock()+35
    while clock()<until:
        try:
            snap=api('sessions')
            if len(snap['sessions'])==count and all(s['State']=='working' for s in snap['sessions']):break
        except OSError:pass
        time.sleep(.1)
    else:raise RuntimeError('initial board incomplete')
    if a.fixture:
        expected_clients=['named','auto'] if a.standalone else ['auto']
        limit=clock()+6
        while clock()<limit:
            if Path('clients').exists() and Path('clients').read_text().split()==expected_clients:break
            time.sleep(.05)
        else:raise AssertionError('control did not attach as expected')
    time.sleep(1)
    if not a.fixture and not a.poll:
        def client():
            return int(tm('list-clients','-F','#{client_pid}'))
        cp=client()
    pids={'standalone':sender.pid} if a.standalone else {'collector_reaped':sender.pid,'receiver':host.pid}
    if not a.fixture:
        pids['tmux_server']=tpid
        if not a.poll:pids['control_client']=cp
    baseline={k:cpu(v) for k,v in pids.items()}
    start_at=clock()
    latencies=[]
    for n in range(1,a.rounds+1):
        before=api('sessions')['cursor']
        expected='waiting-for-approval' if n%2 else 'working'
        missing={f'{prefix}s{i}' for i in range(count)}
        if a.slow_batch and n==1:Path("hold").touch()
        tic=clock()
        write_round(n)
        while missing and clock()-tic<9:
            snap=api('sessions')
            while before<snap['cursor']:
                batch=api(f'watch?cursor={before}')
                assert batch['cursor']>before
                before=batch['cursor']
                for e in batch['changes']:
                    if e['State']==expected and e['ID'] in missing:
                        missing.remove(e['ID'])
            if missing:time.sleep(.05)
        if missing:raise AssertionError((n,'missing fresh transitions',sorted(missing)))
        latencies.append(clock()-tic)
        time.sleep(max(0,start_at+n*(1 if a.fixture else 10)-clock()))
    elapsed=clock()-start_at
    usage={k:(cpu(v)-baseline[k])*100/elapsed for k,v in pids.items()}
    p95=sorted(latencies)[math.ceil(.95*len(latencies))-1]
    print(json.dumps(dict(standalone=a.standalone,audit=a.collector_history,fixture=a.fixture,poll=a.poll,interval_ms=250 if a.standalone else a.interval_ms,rounds=a.rounds,transitions=a.rounds*count,elapsed=elapsed,cpu_percent=usage,all_rows_p95_seconds=p95,seconds=latencies)),flush=True)
    if a.fixture:
        cursor=api('sessions')['cursor']
        placements=Path('placements').read_text().split()
        print('placement RPCs',len(placements),flush=True)
        assert len(placements)<=2+int(elapsed/30)
        if not a.standalone:assert Path('client.wal').exists()==a.collector_history
        Path('sparse').touch()
        limit=clock()+5
        while clock()<limit and api('sessions')['cursor']==cursor:time.sleep(.05)
        rows=api('sessions')
        assert rows['cursor']>cursor and len(rows['sessions'])==count
        newest='working' if a.rounds%2 else 'waiting-for-approval'
        assert any(r['ID']==prefix+'s73' and r['State']==newest for r in rows['sessions'])
        assert Path('captures').read_text().split()==['73']
        assert Path('clients').read_text().split()==expected_clients
        if a.slow_batch:
            assert not Path('hold').exists() and latencies[0]>=.75
            print('PASS delayed 74-frame batch without reconnect')
        print('PASS one changed window, one capture, zero output notifications')
    else:
        assert listing()==panes
        assert all(Path(f'in{i}').stat().st_size==0 for i in range(count))
        assert not any(canary.encode() in f.read_bytes() for f in Path('.').rglob('*') if f.is_file())
        if not a.poll:
            assert cp==client()
            if a.rounds>=30:
                assert p95<1
                # Gated on Linux x86-64 only. Elsewhere the printed figures are the record:
                # macOS scheduling alone varies them about fourfold.
                if not a.standalone and (os.uname().sysname,os.uname().machine)==('Linux','x86_64'):
                    assert usage['collector_reaped']<.40
