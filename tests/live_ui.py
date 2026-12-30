"""Confirm a real rendered state transition while keeping the original page mounted."""
import json, os, subprocess as sp, tempfile, time
from pathlib import Path
from playwright.sync_api import sync_playwright
exe=Path(os.getenv('HD','bin/harnessdoctor')).resolve()
with tempfile.TemporaryDirectory() as d,sync_playwright() as pw:
 root=Path(d)
 (root/'cfg').write_text(json.dumps(dict(sessions=[dict(id='example',host='lab',cli='none',pane='%3')],contextFraction=.85,staleSeconds=300,loopSamples=6,alertSeconds=120)))
 (root/'tmux').write_text("""#!/bin/sh
case "$1" in
list-panes) printf '%%3\\t0\\t987654\\t0\\t1\\t23.12\\tfixture\\t/tmp\\n';;
display-message) echo "$3";cat screen;;
capture-pane) cat screen;;
*) exit 1;;
esac
""")
 (root/'tmux').chmod(0o700)
 (root/'screen').write_text('Would you like to run this command?\\n'.replace('\\n','\n'))
 b=pw.chromium.launch(executable_path=os.environ.get('CHROME'),args=['--no-sandbox','--disable-gpu'])
 proc=sp.Popen([exe,'serve','--config','cfg','--port','31583','--interval-ms','250'],cwd=d,env=dict(os.environ,PATH=d+':'+os.environ['PATH']),stderr=sp.PIPE)
 try:
  print(proc.stderr.readline())
  p=b.new_page()
  requests=[]
  p.on('request',lambda r:requests.append(r.url))
  p.goto('http://127.0.0.1:31583/sessions')
  p.locator('tbody').get_by_text('Awaiting approval',exact=False).first.wait_for(timeout=4500)
  p.evaluate('window.fixedDocument=true')
  start=time.monotonic()
  (root/'screen').write_text('Working…\n')
  p.locator('tbody').get_by_text('Working',exact=True).first.wait_for(timeout=4500)
  assert p.evaluate('window.fixedDocument') and any('/api/stream' in url for url in requests)
  assert not any('/api/sessions' in url for url in requests)
  print('Live table updated without reload or session refetch in',round(1000*(time.monotonic()-start)),'ms')
  p.locator('.event-button').click()
  p.locator('.event-log li').first.wait_for(timeout=3000)
  assert 'Working' in p.locator('.event-log li').first.inner_text()
  p.get_by_text('Pause view',exact=True).click()
  p.get_by_text('Resume',exact=True).click()
  p.screenshot(path=tempfile.gettempdir()+'/changes.png')
  p.keyboard.press('Escape')
  print('PASS live transition history and pause/resume')
 finally:
  proc.terminate();proc.wait();b.close()
