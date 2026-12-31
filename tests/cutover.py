"""Exercise budget admission, private profile lookup and precedence on disposable inputs."""
from pathlib import Path
import os, subprocess as sp, json, tempfile, time

exe=Path(os.environ['HD']).resolve()
with tempfile.TemporaryDirectory() as tmp:
    root=Path(tmp)
    compat=root/'override'
    compat.mkdir()
    env=dict(os.environ,HOME=tmp,HARNESSDOCTOR_CONFIG_DIR=str(compat))
    def call(*args,code=0):
        r=sp.run([exe,*args],cwd=root,env=env,capture_output=True,text=True,timeout=10)
        assert r.returncode==code,(args,r.returncode,r.stderr)
        return r
    for bad in ('0','-1','nonsense','9223372036854775808'):
        assert 'outbox-bytes' in call('collector','--outbox-bytes',bad,code=2).stderr
    call('once','--outbox-bytes','5000',code=2)
    cfg=dict(sessions=[],staleSeconds=300,loopSamples=6,alertSeconds=120,contextFraction=.85)
    inv=compat/'sessions.json'
    inv.write_text(json.dumps(cfg))
    assert 'HARNESSDOCTOR_CONFIG_DIR' in call('once').stderr
    canonical=Path(json.loads(call('paths').stdout)['config'])
    canonical.parent.mkdir(parents=True)
    canonical.write_text(json.dumps(cfg))
    inv.write_text('bad')
    assert 'HARNESSDOCTOR_CONFIG_DIR' not in call('once').stderr
    inv.write_text(json.dumps(cfg))
    call('keygen','--key','client.key')
    pk=call('keygen','--key','server.key').stdout.strip()
    profile=compat/'collector.json'
    profile.write_text(json.dumps(dict(role='collector',id='lab',port=1,keyFile='client.key',serverKey=pk,outbox='queue')))
    profile.chmod(0o644)
    assert 'private owned' in call('collector',code=2).stderr
    profile.chmod(0o600)
    def send(limit):
        child=sp.Popen([exe,'collector','--outbox-bytes',str(limit),'--interval-ms','250'],env=env,cwd=root,stderr=sp.PIPE,text=True)
        try:
            end=time.monotonic()+6
            while not (root/'queue/journal.v1').exists() and time.monotonic()<end and child.poll() is None:time.sleep(.05)
            time.sleep(.6)
            assert child.poll() is None,child.stderr.read()
        finally:
            child.terminate()
            _,err=child.communicate(timeout=5)
        return err
    assert 'budget exhausted' not in send(1048576)
    before=(root/'queue/journal.v1').read_bytes()
    assert 'budget exhausted' in send(1)
    assert before==(root/'queue/journal.v1').read_bytes()
    print('PASS config fallback, canonical precedence, private native profile, budget rejection and preserved backlog')
