"""Direct versus shell-wrapped one-shot capture on the same private tmux server."""
import collections, json, os, resource, shutil, subprocess as sp, sys, tempfile, time
from pathlib import Path

exe=Path(os.environ['HD']).resolve()
real=shutil.which('tmux')
if not real:raise SystemExit('tmux required')
env=dict(os.environ)
env.pop('TMUX',None)
# The private tmux server holds a terminal and a file for every pane, and takes
# its open-file limit from the client that starts it.
_,hard=resource.getrlimit(resource.RLIMIT_NOFILE)
wanted=8192 if hard==resource.RLIM_INFINITY else min(hard,8192)
resource.setrlimit(resource.RLIMIT_NOFILE,(wanted,hard))
def terminals_allow(panes):
    """macOS has one fixed number of pseudo-terminals for the whole host."""
    if sys.platform!='darwin':return True
    return int(sp.check_output(['/usr/sbin/sysctl','-n','kern.tty.ptmx_max']))>=panes+64
with tempfile.TemporaryDirectory() as tmp:
    root=Path(tmp)
    sock=str(root/'t')
    if len(os.fsencode(sock))>=104:raise SystemExit('use a shorter managed TMPDIR')
    def tm(*args):
        return sp.check_output([real,'-S',sock,'-f',os.devnull,*args],text=True,cwd=root,env=env,timeout=15)
    wrapper=root/'tmux'
    wrapper.write_text('#!/bin/sh\necho "$1 $#" >> calls\nexec "$REAL_TMUX" -S "$PRIVATE_SOCKET" "$@"\n')
    wrapper.chmod(0o700)
    wrapped=dict(env,REAL_TMUX=real,PRIVATE_SOCKET=sock,PATH=tmp+':'+env['PATH'])
    command="printf 'Would you like to run this command?\\n'; exec sleep 600"
    try:
        tm('new-session','-d','-s','lab','-x','120','-y','40',command)
        existing=1
        sizes=[74,114,150,190,260]
        if env.get("HD_SCALE_1040")=="1":
            if terminals_allow(1040):sizes.append(1040)
            else:print('BLOCKED 1040 real panes: this host has too few pseudo-terminals',flush=True)
        for size in sizes:
            for _ in range(existing,size):tm('new-window','-d','-t','lab:',command)
            existing=size
            time.sleep(1)
            ids=tm('list-panes','-a','-F','#{pane_id}').split()
            assert len(set(ids))==size
            assert not tm("list-clients").strip()
            rows=[dict(id=f's{i}',cli='none',host='lab',pane=p) for i,p in enumerate(ids)]
            for mode in ['direct','wrapped']:
                cfg=dict(sessions=rows,staleSeconds=300,alertSeconds=120,contextFraction=.85,loopSamples=6)
                if mode=='direct':cfg['socket']=sock
                (root/'cfg').write_text(json.dumps(cfg))
                (root/'calls').write_text('')
                board=json.loads(sp.check_output([exe,'once','--config','cfg'],cwd=root,env=env if mode=='direct' else wrapped,timeout=12))
                states=collections.Counter(s['State'] for s in board['sessions'])
                print(mode,size,board['sampleMs'],dict(states),board['warnings'],flush=True)
                assert states=={'waiting-for-approval':size}
                assert not any('tmux.' in warning for warning in board['warnings'])
                if mode=='wrapped':
                    calls=(root/'calls').read_text().splitlines()
                    assert calls==['list-panes 4']+['source-file 2']*((size+113)//114),calls
        # Remove exactly one pane between listing and the first stdin batch.
        # The wrapper runs only on this disposable private server.
        wrapper.write_text('''#!/bin/sh
echo "$1 $#" >> calls
if [ "$1" = source-file ] && [ ! -e killed ]; then
  "$REAL_TMUX" -S "$PRIVATE_SOCKET" kill-pane -t "$VICTIM" || exit 90
  touch killed
fi
exec "$REAL_TMUX" -S "$PRIVATE_SOCKET" "$@"
''')
        (root/'calls').write_text('')
        victim=ids[42]
        board=json.loads(sp.check_output([exe,'once','--config','cfg'],cwd=root,env=dict(wrapped,VICTIM=victim),timeout=12))
        live=[s for s in board['sessions'] if s['ID']!='s42']
        assert len(live)==size-1 and all(s['State']=='waiting-for-approval' for s in live)
        assert (root/'killed').exists()
        calls=(root/'calls').read_text().splitlines()
        batches=(size+113)//114
        assert calls.count('source-file 2')==batches and len(calls)<=batches+24,calls
        print('PASS one vanished pane, survivors',len(live),'calls',len(calls),flush=True)
    finally:
        if Path(sock).exists():sp.run([real,'-S',sock,'kill-server'],env=env,timeout=8)
