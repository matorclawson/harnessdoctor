"""Exercise only the public executable, with a private fake home and no real service activation."""
import os,subprocess as sp,tempfile,json,shutil
from pathlib import Path
exe=Path(os.getenv('HD','bin/harnessdoctor')).resolve()
with tempfile.TemporaryDirectory() as tmp:
 home=Path(tmp)/'operator home'
 home.mkdir()
 env=dict(os.environ,HOME=str(home))
 def call(*args,code=0):
  p=sp.run([exe,*args],cwd=tmp,env=env,capture_output=True,text=True,timeout=8)
  assert p.returncode==code,(args,p.stderr,p.stdout[:200])
  return json.loads(p.stderr if code else p.stdout)
 assert call('discover')['schema']==2
 first=call('install','--dry-run')
 assert first['activation']=='blocked' and not list(home.iterdir())
 assert call('install',code=2)['code']=='invalid_request'
 assert call('upgrade','--bundle',tmp,code=1)['code']=='runtime'
 assert call('server','--bind','0.0.0.0','--demo',code=2)['code']=='invalid_request'
 assert 'unsupported option' in call('server','--outbox-bytes','1',code=2)['error']
 assert call('collector','--outbox-bytes','0',code=2)['error']=='invalid outbox bytes'
 assert 'option' not in call('collector','--outbox-bytes','1073741824','--config',str(Path(tmp)/'absent'),code=1)['error']
 assert call('paths','--system')['binary']=='/opt/ac.zeo/bin/harnessdoctor'
 prefix='/etc/ac.zeo/apps/ac.zeo.harnessdoctor' if os.uname().sysname=='Linux' else '/Library/Application Support/ac.zeo/harnessdoctor'
 assert call('paths','--system')['config']==prefix+'/ac.zeo.harnessdoctor.server/sessions.json'
 assert first['service']=='ac.zeo.harnessdoctor.server'
 assert call('paths','--service','collector')['binary']==first['binary']
 assert not Path(first['binary']).exists()
 print("Canonical paths, missing trust, unsafe bind refusal and blocked activation passed")
 old=home/('.local/share' if os.uname().sysname=='Linux' else 'Library/Application Support')/'ac.zeo.harnessdoctor.cli'/first['service']
 old.mkdir(parents=True)
 sample=json.dumps(dict(sessions=[],staleSeconds=300,loopSamples=6,alertSeconds=120,contextFraction=.85))
 (old/'sessions.json').write_text(sample)
 (old/'service.log').write_text('original log')
 assert call('once')['sessions']==[]
 assert call('migrate-paths','--dry-run')['state']=='planned'
 assert call('migrate-paths')['state']=='copied'
 assert call('migrate-paths')['state']=='already_migrated'
 assert (Path(first['backups'])/'alpha3'/'sessions.json').read_text()==sample
 assert (Path(first['logs'])/'service.log').read_text()=='original log'
 (old/'sessions.json').write_text('broken legacy data')
 assert call('once')['sessions']==[]
 print("Dual read, canonical precedence, backups and idempotent migration passed")
 assert call('register','--pane','%3','--id','station','--harness','none')['state']=='registered'
 assert call('paths')['activation']=='blocked'
 assert call('register','--pane','%3','--id','station','--harness','none')['state']=='already_registered'
 port=['--port','30879']
 def start(*args):
  s=sp.Popen([exe,'serve',*args,*port],cwd=tmp,env=env,stderr=sp.PIPE)
  line=s.stderr.readline()
  assert line.startswith(b'http:'),line
  return s
 s=start('--demo')
 try:
  brief=call('brief',*port,'--limit','2')
  assert brief['sessions']==24 and brief['repositories']==3 and len(brief['attention'])==2,brief
  assert len(call('attention',*port)['sessions'])==brief['attentionCount']
  assert call('watch','--once','--id','api-refactor',*port)['type']=='snapshot'
  assert call('watch','--cursor','0','--once',*port)['type']=='delta'
  assert call('watch','--cursor','999999','--once',*port,code=5)['code']=='cursor_ahead'
  assert call('sessions','--id','missing',*port,code=4)['code']=='not_found'
  assert call('sessions','--limit','1',*port)==call('status','--limit','1',*port)
  assert call('doctor',*port)['reachable']
 finally:s.terminate();s.wait()
 assert call('health',*port,code=6)['retryable']
 print('Brief, focus list, snapshot, cursor resume, aliases and recovery errors passed')
 s=start()
 try:assert call('health',*port)['database']=='dostoevsky-core'
 finally:s.terminate();s.wait()
 store=Path(first['history'])
 assert call('storage','inspect','--history',store)['frames']>=2
 assert call('storage','inspect','--history',store/'repositories')['frames']>=1
 original=store/'journal.v1'
 buf=original.read_bytes()
 assert call('storage','migrate','--from',original,'--history','migrated')['next']>=1
 assert original.read_bytes()==buf
 s=start('--history','migrated')
 try:assert call('sessions',*port)['sessions'][0]['ID']=='station'
 finally:s.terminate();s.wait()
 print('Dostoevsky integrity check, migration and restart passed')
