"""Managed qualification only. Local source reviews do not impersonate this gate."""
import fcntl,os,subprocess as sp,sys,pwd,shutil
from pathlib import Path
mac=sys.platform=='darwin'
who=pwd.getpwuid(os.geteuid()).pw_name
if who!=('ac-zeo-gate' if mac else 'ac-zeo-runner') or os.getuid()==0 or os.geteuid()==0:
 raise SystemExit('Requires unprivileged managed gate account')
root=Path.cwd().resolve()
allowed=['/Users/Shared/ac.zeo','/Volumes/ZeoWorkCS/ac.zeo'] if mac else ['/srv/ac.zeo/runners']
base=next((Path(p) for p in allowed if root.is_relative_to(p)),None)
if base is None:raise SystemExit('Checkout outside runner')
with (base/'host.lock').open('a') as lease:
 fcntl.flock(lease,fcntl.LOCK_EX|fcntl.LOCK_NB)
 scratch=base/'ac.zeo.harnessdoctor'
 for d in ['tmp','target','npm','cargo','home']:
  path=scratch/d
  if not path.resolve().is_relative_to(base):raise SystemExit('Unexpected scratch target')
  path.mkdir(parents=True,exist_ok=True,mode=0o700)
 for tool in ['cargo','rustc','node','npm']:
  if not Path(shutil.which(tool) or '/').resolve().is_relative_to('/opt/ac.zeo/toolchains'):raise SystemExit('Unpinned toolchain '+tool)
 env=dict(os.environ,HOME=str(scratch/'home'),CARGO_TARGET_DIR=str(scratch/'target'),CARGO_HOME=str(scratch/'cargo'),npm_config_cache=str(scratch/'npm'),NEXT_TELEMETRY_DISABLED='1',TMPDIR=str(scratch/'tmp'),TMP=str(scratch/'tmp'),TEMP=str(scratch/'tmp'),HD=str(scratch/'target/release/harnessdoctor'))
 import tempfile,atexit
 home=tempfile.TemporaryDirectory(dir=scratch/"home")
 env["HOME"]=home.name
 def run(*args,cwd=root):sp.run(args,cwd=cwd,env=env,check=True)
 run(sys.executable,'scripts/policy.py')
 run('npm','ci','--ignore-scripts',cwd=root/'web')
 run('npm','run','build',cwd=root/'web')
 run('npm','run','typecheck',cwd=root/'web')
 run('node','--experimental-strip-types','--test',*sorted(str(p) for p in (root/'web/app').glob('*.test.ts')))
 run('node','scripts/check-zeo-tokens.mjs','.','--ui-dir','web/app')
 run('cargo','build','--locked','--release','--workspace',cwd=root/'rust')
 failures=[]
 def check(*args,cwd=root):
  try:run(*args,cwd=cwd)
  except sp.CalledProcessError:failures.append(' '.join(args))
 for flags in [[],['--test-threads=1']]:
  check('cargo','test','--locked','--release','--workspace','--no-fail-fast','--','--nocapture',*flags,cwd=root/'rust')
 if not mac:check('cargo','test','--locked','--release','-p','harnessdoctor','--bin','harnessdoctor','diag_live_socket','--','--ignored',cwd=root/'rust')
 check(sys.executable,'scripts/contracts.py','--require-mapping')
 for name in ['live','relay','scale']:check('node','tests/'+name+'.mjs')
 for name in ['operator_cli','tls','withdraw','browser','owner','live_ui','crash_replay','oidc_flow','alerts','pairing','import_go','cutover','release_key']:check(sys.executable,'tests/'+name+'.py')
 check(sys.executable,'tests/multisession.py','--fixture','--rounds','6')
 check(sys.executable,'tests/multisession.py','--fixture','--standalone','--rounds','6')
 check(sys.executable,'tests/multisession.py','--fixture','--collector-history','--slow-batch','--rounds','3')
 env.update(HD_CONTROL='1',HD_SEGMENTED='1',HD_OUTAGE='300',HD_REQUIRE_CPU='1',HD_COLLECTOR_HISTORY='0')
 check(sys.executable,'tests/outage.py')
 env['HD_COLLECTOR_HISTORY']='1'
 check(sys.executable,'tests/outage.py')
 if env.get('HD_NATIVE_TMUX')=='1':
  check(sys.executable,'tests/real_scale.py')
  check(sys.executable,'tests/multisession.py','--standalone','--rounds','30')
  for interval in ['1000','2000','6000']:
   check(sys.executable,'tests/multisession.py','--poll','--interval-ms',interval)
  check(sys.executable,'tests/multisession.py')
 if failures:raise SystemExit('Qualification failed '+repr(failures))
